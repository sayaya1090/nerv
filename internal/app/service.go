package app

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/sayaya1090/nerv/internal/core/archetype"
	"github.com/sayaya1090/nerv/internal/core/caseflow"
	"github.com/sayaya1090/nerv/internal/core/delivery"
	"github.com/sayaya1090/nerv/internal/core/forecast"
	"github.com/sayaya1090/nerv/internal/core/ledger"
	"github.com/sayaya1090/nerv/internal/core/pact"
	"github.com/sayaya1090/nerv/internal/core/workspace"
	"github.com/sayaya1090/nerv/internal/core/zone"
	"github.com/sayaya1090/nerv/internal/port"
)

// DefaultRunnerAllowlist returns NERV's built-in safe verification runner IDs (docs/CONTRACTS.md §4.1).
func DefaultRunnerAllowlist() map[string]bool {
	return map[string]bool{
		"nerv-check-json-schema":    true,
		"nerv-check-citations":      true,
		"nerv-check-strict-extract": true,
		"go-test":                   true,
		"gradle-test":               true,
		"cargo-test":                true,
		"buf-lint":                  true,
		"buf-breaking":              true,
		"oasdiff-breaking":          true,
	}
}

var (
	ErrEvidenceTokenRequired = errors.New("high-risk decision approval requires a valid server-issued one-time evidence_token")
	ErrTierForbidsOpenZone   = errors.New("open zone is forbidden under declared deployment_tier")
)

// EvidenceInspectionReceipt is returned when an operator explicitly inspects a decision's verification evidence,
// minting a single-use token bound to the card's immutable EvidenceDigest.
type EvidenceInspectionReceipt struct {
	EvidenceToken    string                   `json:"evidence_token"`
	CaseID           string                   `json:"case_id"`
	DecisionID       string                   `json:"decision_id"`
	Kind             caseflow.DecisionKind    `json:"kind"`
	RiskTier         caseflow.RiskTier        `json:"risk_tier"`
	TargetSHA256     string                   `json:"target_sha256,omitempty"`
	TriedAndEvidence []string                 `json:"tried_and_evidence"`
	Declassify       *caseflow.DeclassifySpec `json:"declassify,omitempty"`
	EvidenceDigest   string                   `json:"evidence_digest"`
	IssuedAt         string                   `json:"issued_at"`
}

type storedEvidenceToken struct {
	TokenSHA256    string `json:"token_sha256"`
	CaseID         string `json:"case_id"`
	DecisionID     string `json:"decision_id"`
	EvidenceDigest string `json:"evidence_digest"`
	Channel        string `json:"channel"`
	IssuedAtUnix   int64  `json:"issued_at_unix"`
	ExpiresAtUnix  int64  `json:"expires_at_unix"`
	Consumed       bool   `json:"consumed"`
}

// VaultConfig registers an operator-approved local Obsidian-compatible Markdown Vault root and its security Zone.
type VaultConfig struct {
	Name string    `json:"name"`
	Path string    `json:"path"`
	Zone zone.Zone `json:"zone"`
}

// RuntimeConfigBundle holds pre-validated runtime endpoints, connectors, vaults, configured repos,
// deployment tier, and scheduler settings ready to be swapped atomically onto Service.
type RuntimeConfigBundle struct {
	DeploymentTier string
	Endpoints      []zone.EndpointProfile
	Repos          map[string]string
	Workspaces     map[string]workspace.Workspace
	Projects       map[string]delivery.Project
	Connectors     map[string]port.ExternalConnector
	Judges         map[zone.Zone]port.JudgmentProvider
	Vaults         map[string]VaultConfig
	Scheduler      SchedulerConfig
}

// Service coordinates Case lifecycle, Decision Inbox, Declassification Gate, Seat/Artifact Hub,
// and Downhill Cell execution & topological Integration Cell merges.
type Service struct {
	remotePeers           port.RemotePeers
	remoteResumeFn        func(caseID, seatID, sessionID string)
	remoteResumeNowFn     func() time.Time
	pendingRemoteResumes  map[string]pendingRemoteResume
	remoteResumeInFlight  map[string]bool
	peerMu                sync.Mutex
	peerDependencies      map[string]map[string]int
	liveQuestions         sync.Map // decision ID -> *liveQuestion
	issueCacheMu          sync.Mutex
	issueCache            map[zone.Zone]*zoneIssueCache
	store                 port.LedgerStore
	stateRoot             string
	homeDir               string
	instanceID            string
	cfgMu                 sync.RWMutex
	deploymentTier        string
	declass               port.Declassifier
	cells                 port.CellProvider
	consultCells          port.CellProvider
	runners               port.RunnerExecutor
	artifacts             port.ArtifactStore
	dossiers              port.DossierStore
	delegates             map[string]port.DelegateAdapter
	connectors            map[string]port.ExternalConnector
	backfillMu            sync.Mutex
	backfillAfter         map[string]string
	syncingMu             sync.Mutex
	syncingConnectors     map[string]zone.Zone
	judges                map[zone.Zone]port.JudgmentProvider
	vaults                map[string]VaultConfig
	repos                 map[string]string
	repoModuleBoundaries  map[string][]string
	orgOptPolicy          OrgOptimizationPolicy
	workspaces            map[string]workspace.Workspace
	projects              map[string]delivery.Project
	endpoints             []zone.EndpointProfile
	scheduler             *Scheduler
	runnerAllow           map[string]bool
	hubPublishMu          sync.Mutex
	archiveMu             sync.Mutex
	releaseMu             sync.Mutex
	proposalMu            sync.Mutex
	inquiryMu             sync.Mutex
	inflightInquiries     map[string]int
	dockTurns             sync.Map // provisioned seat ID -> chan struct{}
	memSeatInquiries      map[string][]SeatInquiry
	memCaseSteering       map[string][]CaseSteeringEntry
	completedSteerRuns    map[string]string
	activeSteeringLoops   map[string]struct{}
	memCaseOutputs        map[string][]CaseAgentOutputEntry
	memCaseSteps          map[string][]CaseStep
	memCaseArchives       map[string]CaseArchiveMeta
	memReleaseArchives    map[string]ReleaseArchiveMeta
	memIssueArchives      map[string]IssueArchiveMeta
	memFeedbackArchives   map[string]FeedbackArchiveMeta
	consultLocksMu        sync.Mutex
	consultLocks          map[string]*sync.Mutex
	memSecureIssueCases   map[string]string
	activeRunDiskMu       sync.Mutex
	activeRunsMu          sync.Mutex
	activeRuns            map[string]activeRunEntry
	residentSessions      map[residentSessionKey]int
	residentDirs          map[residentSessionKey]string
	residentStates        map[residentSessionKey]string
	residentRevision      map[zone.Zone]uint64
	runtimeNotifyMu       sync.Mutex
	runtimeNotifyHooks    []func(zone.Zone)
	uiGuideHooks          []func(UIGuideEvent)
	evidenceMu            sync.Mutex
	memEvidenceTokens     map[string]storedEvidenceToken
	memWebhookNonces      map[string]webhookReplayEntry
	memWebhookCaseIdem    map[string]webhookCaseIdemEntry
	harnessSessMu         sync.Mutex
	harnessFileCache      map[string]cachedHarnessFileMeta
	harnessListCache      map[string]cachedHarnessSessionList
	specializedStats      port.SpecializedSessionStatsProvider
	persistedTier         string
	endpointAuthAvailable func(zone.EndpointProfile) bool
}

var (
	ErrPersistedTierConfigMissing = errors.New("state directory has a persisted deployment_tier; explicit nerv.toml with matching deployment_tier is required")
	ErrPersistedTierDowngrade     = errors.New("cannot omit or downgrade persisted deployment_tier on existing state directory")
	ErrEndpointAuthUnavailable    = errors.New("endpoint credential provider is not available on this host platform")
)

func isAntigravityKeychainEndpoint(ep zone.EndpointProfile) bool {
	if ep.Zone != zone.Secure || strings.TrimSpace(ep.AuthEnv) != "" {
		return false
	}
	if !strings.EqualFold(strings.TrimSpace(ep.AuthMode), zone.AuthModeGeminiOAuth) {
		return false
	}
	u, err := url.Parse(strings.TrimSpace(ep.BaseURL))
	if err != nil {
		return false
	}
	return strings.EqualFold(strings.TrimSpace(u.Hostname()), "daily-cloudcode-pa.googleapis.com")
}

// DefaultEndpointAuthAvailableForGOOS reports whether `ep`'s host credential provider is supported on `goos`.
// Standard Google Gemini REST OAuth endpoints (`generativelanguage.googleapis.com` using `~/.gemini/oauth_creds.json`)
// work on both Linux and macOS; only the Antigravity Keychain endpoint (`daily-cloudcode-pa.googleapis.com`) requires darwin.
func DefaultEndpointAuthAvailableForGOOS(goos string, ep zone.EndpointProfile) bool {
	if isAntigravityKeychainEndpoint(ep) {
		if goos != "darwin" {
			return false
		}
		_, err := exec.LookPath("/usr/bin/security")
		return err == nil
	}
	return true
}

// NewService constructs the core NERV application coordinator.
func NewService(store port.LedgerStore, declass port.Declassifier) *Service {
	var idBuf [8]byte
	_, _ = rand.Read(idBuf[:])
	svc := &Service{
		store:               store,
		instanceID:          "svc_" + hex.EncodeToString(idBuf[:]),
		declass:             declass,
		runnerAllow:         DefaultRunnerAllowlist(),
		inflightInquiries:   make(map[string]int),
		memSeatInquiries:    make(map[string][]SeatInquiry),
		memCaseSteering:     make(map[string][]CaseSteeringEntry),
		completedSteerRuns:  make(map[string]string),
		activeSteeringLoops: make(map[string]struct{}),
		memCaseOutputs:      make(map[string][]CaseAgentOutputEntry),
		memCaseSteps:        make(map[string][]CaseStep),
		memCaseArchives:     make(map[string]CaseArchiveMeta),
		memReleaseArchives:  make(map[string]ReleaseArchiveMeta),
		memIssueArchives:    make(map[string]IssueArchiveMeta),
		memFeedbackArchives: make(map[string]FeedbackArchiveMeta),
		consultLocks:        make(map[string]*sync.Mutex),
		memSecureIssueCases: make(map[string]string),
		activeRuns:          make(map[string]activeRunEntry),
		memEvidenceTokens:   make(map[string]storedEvidenceToken),
		memWebhookNonces:    make(map[string]webhookReplayEntry),
		memWebhookCaseIdem:  make(map[string]webhookCaseIdemEntry),
		harnessFileCache:    make(map[string]cachedHarnessFileMeta),
		harnessListCache:    make(map[string]cachedHarnessSessionList),
		endpointAuthAvailable: func(ep zone.EndpointProfile) bool {
			return DefaultEndpointAuthAvailableForGOOS(runtime.GOOS, ep)
		},
	}
	if rp, ok := store.(interface{ Root() string }); ok {
		svc.stateRoot = rp.Root()
	}
	if svc.stateRoot != "" {
		if saved := readPersistedDeploymentTier(svc.stateRoot); saved != "" {
			svc.persistedTier = saved
			svc.deploymentTier = saved
		}
	}
	if as, ok := store.(port.ArtifactStore); ok {
		svc.artifacts = as
	}
	if ds, ok := store.(port.DossierStore); ok {
		svc.dossiers = ds
	}
	svc.scheduler = newScheduler(svc, SchedulerConfig{})
	return svc
}

// WithExecutionEngine attaches isolated CellProvider, allowlisted RunnerExecutor, and DelegateAdapters.
func (s *Service) WithExecutionEngine(
	cells port.CellProvider,
	runners port.RunnerExecutor,
	delegates map[string]port.DelegateAdapter,
) *Service {
	s.cells = cells
	s.runners = runners
	s.delegates = delegates
	return s
}

type residentSessionKey struct {
	zone          zone.Zone
	seat, session string
}

// SetResidentSession tracks ready workers until exit, including temporarily overlapping harnesses.
func (s *Service) SetResidentSession(z zone.Zone, seat, session string, running bool) {
	key := residentSessionKey{z, seat, session}
	s.runtimeNotifyMu.Lock()
	if s.residentSessions == nil {
		s.residentSessions = make(map[residentSessionKey]int)
		s.residentRevision = make(map[zone.Zone]uint64)
	}
	before := s.residentSessions[key]
	if running {
		s.residentSessions[key]++
	} else if before <= 1 {
		delete(s.residentSessions, key)
	} else {
		s.residentSessions[key]--
	}
	changed := (before == 0) != (s.residentSessions[key] == 0)
	if changed {
		s.residentRevision[z]++
	}
	s.runtimeNotifyMu.Unlock()
	if changed {
		s.notifyRuntimeChange(z)
	}
}

func (s *Service) ResidentSessionRevision(reader zone.Zone) uint64 {
	s.runtimeNotifyMu.Lock()
	defer s.runtimeNotifyMu.Unlock()
	revision := s.residentRevision[zone.Open]
	if reader == zone.Secure {
		revision += s.residentRevision[zone.Secure]
	}
	return revision
}

// SeatRuntimeState summarizes the live process state of a seat and its resident sessions.
type SeatRuntimeState struct {
	Workdir    string            `json:"workdir,omitempty"`
	State      string            `json:"state"`
	Alive      bool              `json:"alive"`
	ActiveRuns int               `json:"active_runs,omitempty"`
	Sessions   map[string]string `json:"sessions,omitempty"`
}

func seatStateRank(state string) int {
	switch state {
	case "working":
		return 3
	case "booting":
		return 2
	case "idle":
		return 1
	default:
		return 0
	}
}

// SetResidentState tracks the fine-grained lifecycle ("booting" | "idle" | "working" | "stopped")
// of a resident worker process and wakes live stream subscribers on transition.
func (s *Service) SetResidentState(z zone.Zone, seat, session, state string) {
	s.SetResidentDirectoryState(z, seat, session, state, "")
}
func (s *Service) SetResidentDirectoryState(z zone.Zone, seat, session, state, cwd string) {
	key := residentSessionKey{z, seat, session}
	clean := strings.TrimSpace(state)
	s.runtimeNotifyMu.Lock()
	if s.residentStates == nil {
		s.residentStates = make(map[residentSessionKey]string)
	}
	if s.residentRevision == nil {
		s.residentRevision = make(map[zone.Zone]uint64)
	}
	prev := s.residentStates[key]
	prevDir := s.residentDirs[key]
	if s.residentDirs == nil {
		s.residentDirs = make(map[residentSessionKey]string)
	}
	if clean == "idle" || clean == "working" {
		s.residentDirs[key] = cwd
	} else {
		delete(s.residentDirs, key)
	}
	if clean == "" || clean == "stopped" {
		delete(s.residentStates, key)
		clean = ""
	} else {
		s.residentStates[key] = clean
	}
	changed := prev != clean || prevDir != s.residentDirs[key]
	if changed {
		s.residentRevision[z]++
	}
	s.runtimeNotifyMu.Unlock()
	if changed {
		s.notifyRuntimeChange(z)
	}
}

// SeatRuntimeStates merges resident worker process states and active runs per seat.
func (s *Service) SeatRuntimeStates(reader zone.Zone, activeRuns []ActiveRunInfo) map[string]SeatRuntimeState {
	return s.VisibleSeatRuntimeStates(reader, activeRuns, nil)
}

// VisibleSeatRuntimeStates applies session visibility before aggregating counts and directories.
func (s *Service) VisibleSeatRuntimeStates(reader zone.Zone, activeRuns []ActiveRunInfo, visible func(seat, session string) bool) map[string]SeatRuntimeState {
	out := make(map[string]SeatRuntimeState)
	apply := func(seat, session, state string) {
		if seat == "" || state == "" || state == "stopped" {
			return
		}
		cur := out[seat]
		if cur.Sessions == nil {
			cur.Sessions = make(map[string]string)
		}
		if session != "" && seatStateRank(state) > seatStateRank(cur.Sessions[session]) {
			cur.Sessions[session] = state
		}
		if seatStateRank(state) > seatStateRank(cur.State) {
			cur.State = state
		}
		cur.Alive = cur.State != "" && cur.State != "stopped"
		out[seat] = cur
	}
	s.runtimeNotifyMu.Lock()
	for key, state := range s.residentStates {
		if (reader == zone.Secure || reader == key.zone) && (visible == nil || visible(key.seat, key.session)) {
			apply(key.seat, key.session, state)
			if dir := s.residentDirs[key]; dir != "" && reader == zone.Secure {
				cur := out[key.seat]
				cur.Workdir = dir
				out[key.seat] = cur
			}
		}
	}
	for key := range s.residentSessions {
		if (reader == zone.Secure || reader == key.zone) && (visible == nil || visible(key.seat, key.session)) {
			apply(key.seat, key.session, "idle")
		}
	}
	s.runtimeNotifyMu.Unlock()
	for _, ar := range activeRuns {
		if ar.SeatID == "" || (visible != nil && !visible(ar.SeatID, ar.SessionID)) {
			continue
		}
		if reader != zone.Secure && ar.Zone != "" && ar.Zone != reader {
			continue
		}
		apply(ar.SeatID, ar.SessionID, "working")
		cur := out[ar.SeatID]
		cur.ActiveRuns++
		out[ar.SeatID] = cur
	}
	return out
}

func (s *Service) ResidentSessions(reader zone.Zone) map[string][]string {
	out := make(map[string][]string)
	s.runtimeNotifyMu.Lock()
	defer s.runtimeNotifyMu.Unlock()
	for key := range s.residentSessions {
		if reader == zone.Secure || reader == key.zone {
			out[key.seat] = append(out[key.seat], key.session)
		}
	}
	for _, ids := range out {
		slices.Sort(ids)
	}
	return out
}

// AddUIGuideHook registers a listener invoked immediately when an agent queues
// interactive UI guidance commands via nerv_ui_guide.
func (s *Service) AddUIGuideHook(fn func(UIGuideEvent)) {
	if fn == nil {
		return
	}
	s.runtimeNotifyMu.Lock()
	s.uiGuideHooks = append(s.uiGuideHooks, fn)
	s.runtimeNotifyMu.Unlock()
}

func (s *Service) emitUIGuide(ev UIGuideEvent) {
	if len(ev.Commands) == 0 {
		return
	}
	s.runtimeNotifyMu.Lock()
	hooks := slices.Clone(s.uiGuideHooks)
	s.runtimeNotifyMu.Unlock()
	for _, fn := range hooks {
		fn(ev)
	}
}

func (s *Service) CloseWorkers() {
	closeRetiredConnectors(s.connectorsSnapshot(), nil)
	closeRetiredJudges(s.judgesSnapshot(), nil)
	for _, d := range s.delegates {
		if closer, ok := d.(interface{ CloseWorkers() }); ok {
			closer.CloseWorkers()
		}
	}
}

// WithJudges registers per-zone LLM JudgeAgents onto Service.
func (s *Service) WithJudges(judges map[zone.Zone]port.JudgmentProvider) *Service {
	newJudges := make(map[zone.Zone]port.JudgmentProvider, len(judges))
	for z, j := range judges {
		if z.Valid() && j != nil {
			newJudges[z] = j
		}
	}
	s.cfgMu.Lock()
	oldJudges := s.judges
	s.judges = newJudges
	s.cfgMu.Unlock()
	closeRetiredJudges(oldJudges, newJudges)
	return s
}

// WithConsultCells attaches a read-only CellProvider used by AskSeatDirectly and AnswerDecisionInquiry
// when full Downhill execution (`WithExecutionEngine`) is not enabled.
func (s *Service) WithConsultCells(cells port.CellProvider) *Service {
	s.consultCells = cells
	return s
}

// WithEndpoints registers operator-configured EndpointProfiles (from nerv.toml) for failover planning.
func (s *Service) WithEndpoints(eps []zone.EndpointProfile) *Service {
	s.cfgMu.Lock()
	s.endpoints = slices.Clone(eps)
	s.cfgMu.Unlock()
	return s
}

// WithEndpointAuthAvailability overrides host credential-provider availability detection (for cross-platform testing).
func (s *Service) WithEndpointAuthAvailability(fn func(ep zone.EndpointProfile) bool) *Service {
	s.cfgMu.Lock()
	s.endpointAuthAvailable = fn
	s.cfgMu.Unlock()
	return s
}

func (s *Service) isEndpointAuthAvailable(ep zone.EndpointProfile) bool {
	s.cfgMu.RLock()
	fn := s.endpointAuthAvailable
	s.cfgMu.RUnlock()
	if fn == nil {
		return DefaultEndpointAuthAvailableForGOOS(runtime.GOOS, ep)
	}
	return fn(ep)
}

// syncCellRepos hot-reloads repository mappings onto any attached MultiRepoProvider
// (both execution cells and read-only consult cells) when runtime settings change.
func (s *Service) syncCellRepos(repos map[string]string) error {
	if len(repos) == 0 {
		return nil
	}
	type repoSyncer interface {
		SyncRepos(map[string]string) error
	}
	if syncer, ok := s.cells.(repoSyncer); ok {
		if err := syncer.SyncRepos(repos); err != nil {
			return err
		}
	}
	if s.consultCells != nil && s.consultCells != s.cells {
		if syncer, ok := s.consultCells.(repoSyncer); ok {
			if err := syncer.SyncRepos(repos); err != nil {
				return err
			}
		}
	}
	return nil
}

// WithRepos registers operator-configured repository IDs (`[repos.<id>]` in nerv.toml) for Seat validation.
// WithHomeDir overrides the host home directory used when resolving harness session
// data directories (e.g., for isolated parallel tests without mutating process HOME).
func (s *Service) WithHomeDir(dir string) *Service {
	s.homeDir = strings.TrimSpace(dir)
	return s
}

func (s *Service) userHomeDir() (string, error) {
	if s != nil && s.homeDir != "" {
		return s.homeDir, nil
	}
	return os.UserHomeDir()
}

func (s *Service) WithRepos(repos map[string]string) *Service {
	next := make(map[string]string, len(repos))
	for k, v := range repos {
		cleanK := strings.TrimSpace(k)
		cleanV := strings.TrimSpace(v)
		if cleanK != "" && cleanV != "" {
			next[cleanK] = cleanV
		}
	}
	s.cfgMu.Lock()
	s.repos = next
	s.cfgMu.Unlock()
	_ = s.syncCellRepos(next)
	return s
}

// WithRepoModuleBoundaries registers operator-declared module boundary prefixes per repository
// (`[repos.<id>].module_boundaries` in nerv.toml) for deterministic org coupling classification.
func (s *Service) WithRepoModuleBoundaries(bounds map[string][]string) *Service {
	next := make(map[string][]string, len(bounds))
	for repoID, list := range bounds {
		cleanRepo := strings.TrimSpace(repoID)
		if cleanRepo == "" || len(list) == 0 {
			continue
		}
		cleaned := make([]string, 0, len(list))
		for _, item := range list {
			b := normalizeRepoRelPath(item)
			if b != "" && b != "." {
				cleaned = append(cleaned, b)
			}
		}
		if len(cleaned) > 0 {
			next[cleanRepo] = cleaned
		}
	}
	s.cfgMu.Lock()
	s.repoModuleBoundaries = next
	s.cfgMu.Unlock()
	return s
}

// WithOrgOptimizationPolicy registers optional `[org_optimization]` policy defaults on the service.
func (s *Service) WithOrgOptimizationPolicy(policy OrgOptimizationPolicy) *Service {
	s.cfgMu.Lock()
	s.orgOptPolicy = policy
	s.cfgMu.Unlock()
	return s
}

// WithDeploymentTier enforces operator-declared deployment_tier zone constraints
// (forbidding open-zone Seats, routing switches, and Cases under airgapped or vpc-private)
// and persists non-empty tiers into `<stateRoot>/deployment-tier.json`.
func (s *Service) WithDeploymentTier(tier string) *Service {
	clean := strings.TrimSpace(tier)
	s.cfgMu.Lock()
	defer s.cfgMu.Unlock()
	if clean == "" {
		// Preserve any tier already persisted in stateRoot if caller did not pass an explicit tier.
		if s.persistedTier != "" {
			s.deploymentTier = s.persistedTier
		}
		return s
	}
	s.deploymentTier = clean
	if s.stateRoot != "" {
		_ = writePersistedDeploymentTier(s.stateRoot, clean)
		s.persistedTier = clean
	}
	return s
}

// PersistedDeploymentTier returns the deployment_tier previously persisted in stateRoot, if any.
func (s *Service) PersistedDeploymentTier() string {
	s.cfgMu.RLock()
	defer s.cfgMu.RUnlock()
	return s.persistedTier
}

// CheckDeploymentTierTransition verifies non-downgrade invariants against persistedTier WITHOUT
// mutating s.deploymentTier or writing deployment-tier.json on disk.
func (s *Service) CheckDeploymentTierTransition(configuredTier string, hasConfigFile bool) error {
	cleanCfg := strings.TrimSpace(configuredTier)
	s.cfgMu.RLock()
	persisted := s.persistedTier
	s.cfgMu.RUnlock()
	if persisted != "" {
		if !hasConfigFile {
			return fmt.Errorf("%w (persisted=%s)", ErrPersistedTierConfigMissing, persisted)
		}
		if cleanCfg == "" {
			return fmt.Errorf("%w: config omits deployment_tier while state directory is locked to %q", ErrPersistedTierDowngrade, persisted)
		}
		if deploymentTierRank(cleanCfg) < deploymentTierRank(persisted) {
			return fmt.Errorf("%w: %s -> %s", ErrPersistedTierDowngrade, persisted, cleanCfg)
		}
	}
	return nil
}

// ValidateLedgerForTier ensures switching to airgapped or vpc-private is rejected if open-zone Seats,
// Cases, or Issues already exist in the ledger.
func (s *Service) ValidateLedgerForTier(ctx context.Context, tier string) error {
	clean := strings.TrimSpace(tier)
	if clean != "airgapped" && clean != "vpc-private" {
		return nil
	}
	seats, err := s.ListSeats(ctx, zone.Secure)
	if err != nil {
		return fmt.Errorf("inspect seats for %s tier: %w", clean, err)
	}
	for _, st := range seats {
		if st.Zone == zone.Open {
			return fmt.Errorf("%w: existing seat %q uses open zone under %s tier", ErrTierForbidsOpenZone, st.SeatID, clean)
		}
	}
	caseIDs, err := s.store.ListCases(ctx)
	if err != nil {
		return fmt.Errorf("inspect cases for %s tier: %w", clean, err)
	}
	for _, cid := range caseIDs {
		c, lErr := s.LoadCase(ctx, cid)
		if lErr != nil {
			return fmt.Errorf("inspect case %q for %s tier: %w", cid, clean, lErr)
		}
		if c != nil && c.Zone == zone.Open {
			return fmt.Errorf("%w: existing case %q uses open zone under %s tier", ErrTierForbidsOpenZone, c.ID, clean)
		}
	}
	issues, err := s.ListIssues(ctx, zone.Secure)
	if err != nil {
		return fmt.Errorf("inspect issues for %s tier: %w", clean, err)
	}
	for _, iss := range issues {
		if iss.Zone == zone.Open {
			return fmt.Errorf("%w: existing issue %q uses open zone under %s tier", ErrTierForbidsOpenZone, iss.IssueID, clean)
		}
	}
	return nil
}

// ApplyRuntimeConfig atomically commits a pre-validated RuntimeConfigBundle onto Service (persisting
// deployment-tier.json and swapping endpoints, connectors, vaults, and scheduler in one synchronized step).
func (s *Service) ApplyRuntimeConfig(bundle RuntimeConfigBundle) error {
	cleanTier := strings.TrimSpace(bundle.DeploymentTier)
	newConns := make(map[string]port.ExternalConnector, len(bundle.Connectors))
	for k, v := range bundle.Connectors {
		if v != nil {
			newConns[k] = v
		}
	}
	newJudges := make(map[zone.Zone]port.JudgmentProvider, len(bundle.Judges))
	for z, j := range bundle.Judges {
		if z.Valid() && j != nil {
			newJudges[z] = j
		}
	}
	newVaults := make(map[string]VaultConfig, len(bundle.Vaults))
	for k, v := range bundle.Vaults {
		if strings.TrimSpace(v.Path) != "" {
			if v.Zone == "" {
				v.Zone = zone.Secure
			}
			newVaults[k] = v
		}
	}
	newEps := slices.Clone(bundle.Endpoints)
	newRepos := make(map[string]string, len(bundle.Repos))
	for k, v := range bundle.Repos {
		cleanK := strings.TrimSpace(k)
		cleanV := strings.TrimSpace(v)
		if cleanK != "" && cleanV != "" {
			newRepos[cleanK] = cleanV
		}
	}
	if err := s.syncCellRepos(newRepos); err != nil {
		return err
	}

	s.cfgMu.Lock()
	if cleanTier != "" {
		if s.stateRoot != "" {
			if err := writePersistedDeploymentTier(s.stateRoot, cleanTier); err != nil {
				s.cfgMu.Unlock()
				return err
			}
			s.persistedTier = cleanTier
		}
		s.deploymentTier = cleanTier
	} else if s.persistedTier != "" {
		s.deploymentTier = s.persistedTier
	}
	s.endpoints = newEps
	s.repos = newRepos
	s.workspaces = maps.Clone(bundle.Workspaces)
	if bundle.Projects != nil {
		newProjects := make(map[string]delivery.Project, len(bundle.Projects))
		for k, p := range bundle.Projects {
			if strings.TrimSpace(p.ProjectID) == "" {
				p.ProjectID = strings.TrimSpace(k)
			}
			norm := delivery.NormalizeProject(p)
			if norm.ProjectID != "" {
				newProjects[norm.ProjectID] = norm
			}
		}
		s.projects = newProjects
	}
	oldConns := s.connectors
	s.connectors = newConns
	oldJudges := s.judges
	s.judges = newJudges
	s.vaults = newVaults
	s.cfgMu.Unlock()

	closeRetiredConnectors(oldConns, newConns)
	closeRetiredJudges(oldJudges, newJudges)
	s.WithScheduler(bundle.Scheduler)
	return nil
}

// RecordRuntimeConfigChange appends a `runtime.configured` audit fact to `global:secure`.
func (s *Service) RecordRuntimeConfigChange(ctx context.Context, actorID, tier, configSHA256 string, schedulerEnabled bool, changed []string) error {
	if s.store == nil {
		return nil
	}
	if strings.TrimSpace(actorID) == "" {
		actorID = "web"
	}
	payload, err := json.Marshal(map[string]any{
		"deployment_tier":   strings.TrimSpace(tier),
		"config_sha256":     strings.TrimSpace(configSHA256),
		"scheduler_enabled": schedulerEnabled,
		"changed_sections":  changed,
	})
	if err != nil {
		return err
	}
	_, err = s.store.AppendGlobal(ctx, zone.Secure, ledger.Event{
		Type:  ledger.RuntimeConfigured,
		Zone:  zone.Secure,
		Actor: ledger.Actor{Kind: "manager", ID: actorID},
		Data:  payload,
	})
	return err
}

func (s *Service) connectorsSnapshot() map[string]port.ExternalConnector {
	s.cfgMu.RLock()
	defer s.cfgMu.RUnlock()
	out := make(map[string]port.ExternalConnector, len(s.connectors))
	for k, v := range s.connectors {
		out[k] = v
	}
	return out
}

func (s *Service) judgesSnapshot() map[zone.Zone]port.JudgmentProvider {
	s.cfgMu.RLock()
	defer s.cfgMu.RUnlock()
	out := make(map[zone.Zone]port.JudgmentProvider, len(s.judges))
	for k, v := range s.judges {
		out[k] = v
	}
	return out
}

func closeRetiredJudges(oldJudges, newJudges map[zone.Zone]port.JudgmentProvider) {
	kept := make(map[any]bool, len(newJudges))
	for _, j := range newJudges {
		if j != nil {
			kept[j] = true
		}
	}
	for _, j := range oldJudges {
		if j == nil || kept[j] {
			continue
		}
		if closer, ok := j.(interface{ CloseWorkers() }); ok {
			closer.CloseWorkers()
		}
	}
}

func (s *Service) connectorByName(name string) (port.ExternalConnector, bool) {
	s.cfgMu.RLock()
	defer s.cfgMu.RUnlock()
	c, ok := s.connectors[strings.TrimSpace(name)]
	return c, ok
}

func (s *Service) vaultsSnapshot() map[string]VaultConfig {
	s.cfgMu.RLock()
	defer s.cfgMu.RUnlock()
	out := make(map[string]VaultConfig, len(s.vaults))
	for k, v := range s.vaults {
		out[k] = v
	}
	return out
}

func (s *Service) vaultByName(name string) (VaultConfig, bool, int) {
	s.cfgMu.RLock()
	defer s.cfgMu.RUnlock()
	v, ok := s.vaults[strings.TrimSpace(name)]
	return v, ok, len(s.vaults)
}

func (s *Service) endpointsSnapshot() []zone.EndpointProfile {
	s.cfgMu.RLock()
	defer s.cfgMu.RUnlock()
	return slices.Clone(s.endpoints)
}

// EnforcePersistedDeploymentTier ensures CLI and Web entrypoints cannot bypass a previously bound
// deployment_tier by running from another directory without nerv.toml or by omitting deployment_tier.
func (s *Service) EnforcePersistedDeploymentTier(configuredTier string, hasConfigFile bool) error {
	if err := s.CheckDeploymentTierTransition(configuredTier, hasConfigFile); err != nil {
		return err
	}
	cleanCfg := strings.TrimSpace(configuredTier)
	if cleanCfg != "" {
		s.WithDeploymentTier(cleanCfg)
	}
	return nil
}

func deploymentTierRank(tier string) int {
	switch strings.TrimSpace(tier) {
	case "airgapped":
		return 3
	case "vpc-private":
		return 2
	case "hybrid-zones":
		return 1
	default:
		return 0
	}
}

func readPersistedDeploymentTier(stateRoot string) string {
	raw, err := os.ReadFile(filepath.Join(stateRoot, "deployment-tier.json"))
	if err != nil {
		return ""
	}
	var doc struct {
		DeploymentTier string `json:"deployment_tier"`
	}
	if json.Unmarshal(raw, &doc) != nil {
		return ""
	}
	return strings.TrimSpace(doc.DeploymentTier)
}

func writePersistedDeploymentTier(stateRoot, tier string) error {
	if strings.TrimSpace(stateRoot) == "" || strings.TrimSpace(tier) == "" {
		return nil
	}
	if err := os.MkdirAll(stateRoot, 0o700); err != nil {
		return err
	}
	lockPath := filepath.Join(stateRoot, "deployment-tier.json.lock")
	target := filepath.Join(stateRoot, "deployment-tier.json")
	return withExclusiveFileLock(lockPath, func() error {
		b, err := json.Marshal(map[string]string{"deployment_tier": strings.TrimSpace(tier)})
		if err != nil {
			return err
		}
		tmp := target + ".tmp"
		if err := os.WriteFile(tmp, b, 0o600); err != nil {
			return err
		}
		return os.Rename(tmp, target)
	})
}

func (s *Service) checkZoneAllowedByTier(z zone.Zone) error {
	tier := s.DeploymentTier()
	switch tier {
	case "airgapped", "vpc-private":
		if z == zone.Open {
			return fmt.Errorf("%w (%s)", ErrTierForbidsOpenZone, tier)
		}
	}
	return nil
}

func (s *Service) resolveSeatEndpoint(seatZone zone.Zone, epName string) (*zone.EndpointProfile, error) {
	eps := s.endpointsSnapshot()
	if len(eps) == 0 || strings.TrimSpace(epName) == "" {
		return nil, nil
	}
	for i := range eps {
		if eps[i].Name == epName {
			ep := eps[i]
			if err := zone.ValidateSeatBinding(seatZone, ep); err != nil {
				return nil, err
			}
			return &ep, nil
		}
	}
	return nil, fmt.Errorf("seat endpoint %q is not configured in nerv.toml", epName)
}

func (s *Service) defaultZoneEndpoint(z zone.Zone) *zone.EndpointProfile {
	eps := s.endpointsSnapshot()
	for i := range eps {
		if zone.ValidateSeatBinding(z, eps[i]) == nil {
			ep := eps[i]
			return &ep
		}
	}
	return nil
}

// Artifacts returns the bound ArtifactStore port.
func (s *Service) Artifacts() port.ArtifactStore {
	return s.artifacts
}

// Dossiers returns the bound DossierStore port.
func (s *Service) Dossiers() port.DossierStore {
	return s.dossiers
}

// HasInvestigationEngine reports whether isolated CellProvider and DelegateAdapters are wired for Uphill investigation.
func (s *Service) HasInvestigationEngine() bool {
	return s.cells != nil && len(s.delegates) > 0
}

// HasExecutionEngine reports whether isolated CellProvider, RunnerExecutor, ArtifactStore, and DelegateAdapters are wired for ExecutePact.
func (s *Service) HasExecutionEngine() bool {
	return s.cells != nil && s.runners != nil && s.artifacts != nil && len(s.delegates) > 0
}

// EndpointCapabilityView summarizes an endpoint profile's security zone, declared harnesses, default model, and inferred modalities
// without exposing internal auth_env names or private URLs to UI consumers.
type EndpointCapabilityView struct {
	Name             string    `json:"name"`
	Zone             zone.Zone `json:"zone"`
	Harnesses        []string  `json:"harnesses,omitempty"`
	FallbackModel    string    `json:"fallback_model,omitempty"`
	SupportsVision   bool      `json:"supports_vision"`
	SupportsImageGen bool      `json:"supports_image_gen"`
}

// ConfiguredEndpointNames returns sorted endpoint profile names visible to readerZone.
func (s *Service) ConfiguredEndpointNames(readerZone zone.Zone) []string {
	eps := s.endpointsSnapshot()
	names := make([]string, 0, len(eps))
	for _, ep := range eps {
		if readerZone == zone.Open && ep.Zone != zone.Open {
			continue
		}
		if strings.TrimSpace(ep.Name) != "" {
			names = append(names, ep.Name)
		}
	}
	slices.Sort(names)
	return names
}

// VisibleEndpointProfiles returns sorted capability summaries for endpoints visible to readerZone.
func (s *Service) VisibleEndpointProfiles(readerZone zone.Zone) []EndpointCapabilityView {
	eps := s.endpointsSnapshot()
	out := make([]EndpointCapabilityView, 0, len(eps))
	for _, ep := range eps {
		if readerZone == zone.Open && ep.Zone != zone.Open {
			continue
		}
		if strings.TrimSpace(ep.Name) == "" {
			continue
		}
		vis := slices.Contains(ep.ModelModalities, string(archetype.ModalityMultimodal))
		img := slices.Contains(ep.ModelModalities, string(archetype.ModalityImageGen))
		for _, m := range ep.DeclaredModels() {
			if slices.Contains(m.Modalities, string(archetype.ModalityMultimodal)) || slices.Contains(m.Capabilities, string(archetype.CapVisionInput)) {
				vis = true
			}
			if slices.Contains(m.Modalities, string(archetype.ModalityImageGen)) || slices.Contains(m.Capabilities, string(archetype.CapImageGen)) {
				img = true
			}
		}
		out = append(out, EndpointCapabilityView{
			Name:             ep.Name,
			Zone:             ep.Zone,
			Harnesses:        slices.Clone(ep.Harnesses),
			FallbackModel:    ep.FallbackModel,
			SupportsVision:   vis,
			SupportsImageGen: img,
		})
	}
	slices.SortFunc(out, func(a, b EndpointCapabilityView) int {
		return strings.Compare(a.Name, b.Name)
	})
	return out
}

// ConfiguredRepoIDs returns sorted repository IDs configured in nerv.toml (strictly hidden from open readers).
func (s *Service) ConfiguredRepoIDs(readerZone zone.Zone) []string {
	if readerZone != zone.Secure {
		return nil
	}
	s.cfgMu.RLock()
	defer s.cfgMu.RUnlock()
	if len(s.repos) == 0 {
		return nil
	}
	ids := make([]string, 0, len(s.repos))
	for id := range s.repos {
		if strings.TrimSpace(id) != "" {
			ids = append(ids, id)
		}
	}
	slices.Sort(ids)
	return ids
}

// ConfiguredRepoPath returns the local checkout path for repoID when readerZone is secure.
func (s *Service) ConfiguredRepoPath(readerZone zone.Zone, repoID string) string {
	if readerZone != zone.Secure || strings.TrimSpace(repoID) == "" {
		return ""
	}
	s.cfgMu.RLock()
	defer s.cfgMu.RUnlock()
	return strings.TrimSpace(s.repos[repoID])
}

type caseOpenedPayload struct {
	ProjectID          string                       `json:"project_id,omitempty"`
	WorkspaceID        string                       `json:"workspace_id,omitempty"`
	VerificationTarget *caseflow.VerificationTarget `json:"verification_target,omitempty"`
	RemoteHandoff      *caseflow.RemoteHandoffRef   `json:"remote_handoff,omitempty"`
	ParentCase         string                       `json:"parent_case,omitempty"`
	Goal            string            `json:"goal"`
	Details         string            `json:"details,omitempty"`
	AssignedSeat    string            `json:"assigned_seat,omitempty"`
	AssignedSession string            `json:"assigned_session,omitempty"`
	ExternalRef     string            `json:"external_ref,omitempty"`
	ExternalURL     string            `json:"external_url,omitempty"`
	ExternalPRRefs  []string          `json:"external_pr_refs,omitempty"`
	ExternalPRURLs  map[string]string `json:"external_pr_urls,omitempty"`
	Zone            zone.Zone         `json:"zone"`
	MaxMinutes      int               `json:"max_minutes"`
	MaxCostUSD      float64           `json:"max_cost_usd"`
}

type hillMovedPayload struct {
	HandoffResult   *caseflow.HandoffResult `json:"handoff_result,omitempty"`
	Interrupted     bool                    `json:"interrupted,omitempty"`
	From            caseflow.HillState      `json:"from"`
	To              caseflow.HillState      `json:"to"`
	AssignedSeat    string                  `json:"assigned_seat,omitempty"`
	AssignedSession string                  `json:"assigned_session,omitempty"`
	ResumeTarget    caseflow.HillState      `json:"resume_target,omitempty"`
	SpentMinutes    int                     `json:"spent_minutes,omitempty"`
	SpentCostUSD    float64                 `json:"spent_cost_usd,omitempty"`
	ExtendMinutes   int                     `json:"extend_minutes,omitempty"`
	Reason          string                  `json:"reason,omitempty"`
}

// MaxBudgetExtendMinutes caps a single manual or decision-driven time budget extension (24 hours).
const MaxBudgetExtendMinutes = 1440

// ParseExtendMinutesOption parses budget extension options of the form "extend_<N>m"
// (e.g., "extend_15m", "extend_30m", "extend_60m", "extend_180m", "extend_360m").
func ParseExtendMinutesOption(option string) (int, bool) {
	if !strings.HasPrefix(option, "extend_") || !strings.HasSuffix(option, "m") {
		return 0, false
	}
	numStr := strings.TrimSuffix(strings.TrimPrefix(option, "extend_"), "m")
	if numStr == "" {
		return 0, false
	}
	minutes := 0
	for _, ch := range numStr {
		if ch < '0' || ch > '9' {
			return 0, false
		}
		minutes = minutes*10 + int(ch-'0')
		if minutes > MaxBudgetExtendMinutes {
			return 0, false
		}
	}
	if minutes <= 0 {
		return 0, false
	}
	return minutes, true
}

func budgetExtensionDecisionOptions() []caseflow.DecisionOption {
	return []caseflow.DecisionOption{
		{OptionID: "extend_30m", Label: "시간 예산 30분 연장 후 재개", ExpectedOutcome: "30분 추가 후 작업을 이어갑니다", Risk: "추가 실행 시간 사용"},
		{OptionID: "extend_60m", Label: "(권장) 시간 예산 1시간(60분) 연장 후 재개", ExpectedOutcome: "1시간 추가 후 작업을 이어갑니다", Risk: "추가 실행 시간 사용"},
		{OptionID: "extend_180m", Label: "시간 예산 3시간(180분) 연장 후 재개", ExpectedOutcome: "장시간 벤치마크·검증 작업을 이어갑니다", Risk: "장시간 실행 자원 사용"},
		{OptionID: "extend_360m", Label: "시간 예산 6시간(360분) 연장 후 재개", ExpectedOutcome: "대규모 장시간 작업을 이어갑니다", Risk: "장시간 실행 자원 사용"},
	}
}

func budgetExtensionApproveOptions() []string {
	return []string{"extend_30m", "extend_60m", "extend_180m", "extend_360m"}
}

// ExtendCaseBudget proactively increases a non-terminal Case's MaxMinutes time budget
// and persists the extension to the case ledger.
func (s *Service) ExtendCaseBudget(ctx context.Context, caseID string, addMinutes int) (*caseflow.Case, error) {
	cid := strings.TrimSpace(caseID)
	if cid == "" {
		return nil, errors.New("case_id is required")
	}
	if addMinutes <= 0 || addMinutes > MaxBudgetExtendMinutes {
		return nil, fmt.Errorf("extend_minutes must be between 1 and %d", MaxBudgetExtendMinutes)
	}
	c, evs, err := s.LoadCaseWithEvents(ctx, cid)
	if err != nil {
		return nil, err
	}
	if c.Aborted || c.State == caseflow.Verified || c.State == caseflow.Closed {
		return nil, fmt.Errorf("cannot extend budget of finished case %s (%s)", cid, c.State)
	}
	payload, _ := json.Marshal(hillMovedPayload{
		From:          c.State,
		To:            c.State,
		ExtendMinutes: addMinutes,
		Reason:        fmt.Sprintf("시간 예산 +%d분 사전 연장", addMinutes),
	})
	var expectedSeq int64
	if len(evs) > 0 {
		expectedSeq = evs[len(evs)-1].Seq
	}
	if err := s.appendCaseIfSeq(ctx, cid, expectedSeq, ledger.Event{
		Type:   ledger.HillMoved,
		CaseID: cid,
		Zone:   c.Zone,
		Actor:  ledger.Actor{Kind: "operator", ID: "console"},
		Data:   payload,
	}); err != nil {
		return nil, err
	}
	c.Appetite.MaxMinutes += addMinutes
	return c, nil
}

// CaseProposalOverride carries optional operator edits applied right before admitting a `case_propose` card.
type CaseProposalOverride struct {
	Goal         string `json:"goal,omitempty"`
	Details      string `json:"details,omitempty"`
	AssignedSeat string `json:"assigned_seat,omitempty"`
	MaxMinutes   int    `json:"max_minutes,omitempty"`
	WorkspaceID  string `json:"workspace_id,omitempty"`
	TargetBranch string `json:"target_branch,omitempty"`
}

// Normalized returns a trimmed copy or nil if no override fields are set.
func (o *CaseProposalOverride) Normalized() *CaseProposalOverride {
	if o == nil {
		return nil
	}
	n := &CaseProposalOverride{
		Goal:         strings.TrimSpace(o.Goal),
		Details:      strings.TrimSpace(o.Details),
		AssignedSeat: strings.TrimSpace(o.AssignedSeat),
		MaxMinutes:   o.MaxMinutes,
		WorkspaceID:  strings.TrimSpace(o.WorkspaceID),
		TargetBranch: strings.TrimSpace(o.TargetBranch),
	}
	if n.Goal == "" && n.Details == "" && n.AssignedSeat == "" && n.MaxMinutes == 0 && n.WorkspaceID == "" && n.TargetBranch == "" {
		return nil
	}
	return n
}

type decisionResolvedPayload struct {
	DecisionID           string                `json:"decision_id"`
	Action               string                `json:"action"`
	ExtendMinutes        int                   `json:"extend_minutes,omitempty"`
	ExtendCostUSD        float64               `json:"extend_cost_usd,omitempty"`
	CorrectionNote       string                `json:"correction_note,omitempty"`
	SourceZone           zone.Zone             `json:"source_zone"`
	EvidenceVerification string                `json:"evidence_verification,omitempty"`
	EvidenceTokenSHA256  string                `json:"evidence_token_sha256,omitempty"`
	ProposalOverride     *CaseProposalOverride `json:"proposal_override,omitempty"`
}

type caseWorkspaceAssignedPayload struct {
	WorkspaceID     string `json:"workspace_id"`
	PrevWorkspaceID string `json:"prev_workspace_id,omitempty"`
	AssignedSession string `json:"assigned_session,omitempty"`
}

// OpenCaseOptions configures direct Case creation with optional multi-line Markdown details and explicit Seat/Session binding.
type OpenCaseOptions struct {
	ProjectID          string
	WorkspaceID        string
	VerificationTarget *caseflow.VerificationTarget
	RemoteHandoff      *caseflow.RemoteHandoffRef
	ID                 string
	AutoGenerateID  bool
	Goal            string
	Details         string
	AssignedSeat    string
	AssignedSession string
	ExternalRef     string
	Zone            zone.Zone
	MaxMinutes      int
	MaxCostUSD      float64
}

func (s *Service) nextSequentialCaseID(ctx context.Context) (string, error) {
	existing, err := s.store.ListCases(ctx)
	if err != nil {
		return "", err
	}
	upperSet := make(map[string]bool, len(existing))
	maxNum := 0
	for _, cid := range existing {
		up := strings.ToUpper(strings.TrimSpace(cid))
		upperSet[up] = true
		if rest, ok := strings.CutPrefix(up, "CASE-"); ok && len(rest) > 0 && len(rest) <= 6 {
			n := 0
			allDigits := true
			for _, ch := range rest {
				if ch < '0' || ch > '9' {
					allDigits = false
					break
				}
				n = n*10 + int(ch-'0')
			}
			if allDigits && n > maxNum {
				maxNum = n
			}
		}
	}
	for next := maxNum + 1; ; next++ {
		cand := fmt.Sprintf("CASE-%02d", next)
		if next >= 100 {
			cand = fmt.Sprintf("CASE-%d", next)
		}
		if !upperSet[strings.ToUpper(cand)] {
			return cand, nil
		}
	}
}

// DeriveCaseGoalFromDetails extracts a crisp single-line Case title from multi-line Markdown `details` when `goal` is omitted.
func DeriveCaseGoalFromDetails(goal, details string) string {
	if cleanGoal := compactOneLineTitle(goal, 200); cleanGoal != "" {
		return cleanGoal
	}
	for _, rawLine := range strings.Split(strings.ReplaceAll(details, "\r\n", "\n"), "\n") {
		line := strings.TrimSpace(rawLine)
		line = strings.TrimLeft(line, "#*-+> ")
		line = strings.TrimSpace(line)
		if line != "" {
			return compactOneLineTitle(line, 120)
		}
	}
	return ""
}

// OpenCase creates a new Case, admits it to Uphill Investigating, and records facts to the case ledger.
func (s *Service) OpenCase(ctx context.Context, id, goal string, z zone.Zone, maxMinutes int, maxCostUSD float64) (*caseflow.Case, error) {
	return s.OpenCaseWithOptions(ctx, OpenCaseOptions{
		ID: id, Goal: goal, Zone: z, MaxMinutes: maxMinutes, MaxCostUSD: maxCostUSD,
	})
}

// OpenCaseWithExternalRef creates a new Case with an optional external tracker reference (e.g. "github:org/repo#42").
func (s *Service) OpenCaseWithExternalRef(ctx context.Context, id, goal, externalRef string, z zone.Zone, maxMinutes int, maxCostUSD float64) (*caseflow.Case, error) {
	return s.OpenCaseWithOptions(ctx, OpenCaseOptions{
		ID: id, Goal: goal, ExternalRef: externalRef, Zone: z, MaxMinutes: maxMinutes, MaxCostUSD: maxCostUSD,
	})
}

// OpenCaseWithOptions creates a new Case with optional multi-line Markdown `Details` and explicit `AssignedSeat` / `AssignedSession`.
func (s *Service) OpenCaseWithOptions(ctx context.Context, opts OpenCaseOptions) (*caseflow.Case, error) {
	z := opts.Zone
	if err := s.checkZoneAllowedByTier(z); err != nil {
		return nil, err
	}
	if assigned := strings.TrimSpace(opts.AssignedSeat); assigned != "" && s.IsSeatProvisionIncomplete(ctx, z, assigned) {
		return nil, fmt.Errorf("%w: %s", ErrSeatProvisionIncomplete, assigned)
	}
	cleanDetails := strings.TrimSpace(strings.ReplaceAll(opts.Details, "\r\n", "\n"))
	if len(cleanDetails) > 65536 {
		var db strings.Builder
		appendBoundedUTF8Chunk(&db, cleanDetails, "", 65536)
		cleanDetails = strings.TrimSpace(db.String())
	}
	cleanGoal := DeriveCaseGoalFromDetails(opts.Goal, cleanDetails)
	s.proposalMu.Lock()
	defer s.proposalMu.Unlock()

	id := strings.TrimSpace(opts.ID)
	if id == "" && opts.AutoGenerateID {
		genID, gErr := s.nextSequentialCaseID(ctx)
		if gErr != nil {
			return nil, gErr
		}
		id = genID
	}
	c, err := caseflow.New(id, cleanGoal, z, opts.MaxMinutes, opts.MaxCostUSD)
	if err != nil {
		return nil, err
	}
	c.ProjectID = strings.TrimSpace(opts.ProjectID)
	if c.ProjectID != "" {
		ws, ok := s.Workspace(opts.WorkspaceID)
		if !ok || ws.Projects[c.ProjectID].ID == "" || z != zone.Secure {
			return nil, errors.New("project unavailable in workspace or zone")
		}
	}
	c.WorkspaceID = opts.WorkspaceID
	if c.WorkspaceID != "" {
		ws, ok := s.Workspace(c.WorkspaceID)
		if !ok {
			return nil, errors.New("unknown workspace")
		}
		if id := strings.TrimSpace(opts.AssignedSeat); id != "" && !slices.Contains(ws.Seats, id) {
			return nil, errors.New("seat outside workspace")
		}
	}
	c.Details = cleanDetails
	c.ExternalRef = strings.TrimSpace(opts.ExternalRef)
	if opts.VerificationTarget != nil {
		vt := *opts.VerificationTarget
		vt.ReleaseID = strings.TrimSpace(vt.ReleaseID)
		vt.StageID = strings.TrimSpace(vt.StageID)
		vt.MilestoneID = strings.TrimSpace(vt.MilestoneID)
		vt.CandidateSHA = strings.TrimSpace(vt.CandidateSHA)
		if vt.ReleaseID != "" && vt.MilestoneID != "" {
			c.VerificationTarget = &vt
		}
	}
	if opts.RemoteHandoff != nil {
		rh := *opts.RemoteHandoff
		rh.Node = strings.TrimSpace(rh.Node)
		rh.HandoffID = strings.TrimSpace(rh.HandoffID)
		rh.ParentCase = strings.TrimSpace(rh.ParentCase)
		rh.Project = strings.TrimSpace(rh.Project)
		if rh.HandoffID != "" {
			c.RemoteHandoff = &rh
		}
	}

	explicitSeat := strings.TrimSpace(opts.AssignedSeat)
	explicitSess, sessErr := normalizeOptionalSessionID(opts.AssignedSession)
	if sessErr != nil {
		return nil, sessErr
	}
	if explicitSeat != "" {
		seats, lErr := s.ListSeats(ctx, zone.Secure)
		if lErr != nil {
			return nil, lErr
		}
		st, exists := seats[explicitSeat]
		if !exists {
			return nil, fmt.Errorf("seat %q is not provisioned", explicitSeat)
		}
		if st.Zone != z {
			return nil, fmt.Errorf("cannot assign %s seat %q onto %s case %q", st.Zone, st.SeatID, z, id)
		}
		c.AssignedSeat = st.SeatID
		if explicitSess != "" {
			c.AssignedSession = explicitSess
		} else {
			c.AssignedSession = s.preferredCaseSession(ctx, c, st)
		}
	} else {
		if autoSeat, judgeErr := s.pickDefaultSeatForCaseInWorkspace(ctx, c.WorkspaceID, z, c.ExternalRef, cleanGoal+" "+cleanDetails); judgeErr != nil {
			return nil, judgeErr
		} else if autoSeat != "" {
			c.AssignedSeat = autoSeat
			if explicitSess != "" {
				c.AssignedSession = explicitSess
			} else {
				seats, e := s.ListSeats(ctx, z)
				if e != nil {
					return nil, e
				}
				c.AssignedSession = s.preferredCaseSession(ctx, c, seats[autoSeat])
			}
		}
	}
	openData, err := json.Marshal(caseOpenedPayload{
		WorkspaceID: c.WorkspaceID, ProjectID: c.ProjectID,
		VerificationTarget: c.VerificationTarget,
		RemoteHandoff:      c.RemoteHandoff,
		Goal:               cleanGoal,
		Details:         c.Details,
		AssignedSeat:    c.AssignedSeat,
		AssignedSession: c.AssignedSession,
		ExternalRef:     c.ExternalRef,
		Zone:            z,
		MaxMinutes:      opts.MaxMinutes,
		MaxCostUSD:      opts.MaxCostUSD,
	})
	if err != nil {
		return nil, err
	}
	moveData, err := json.Marshal(hillMovedPayload{
		From: caseflow.Triage, To: caseflow.Investigating,
		AssignedSeat: c.AssignedSeat, AssignedSession: c.AssignedSession,
		Reason: "admitted from CLI",
	})
	if err != nil {
		return nil, err
	}
	if err := s.appendCaseIfSeq(ctx, id, 0,
		ledger.Event{Type: ledger.CaseOpened, CaseID: id, Zone: z, Actor: ledger.Actor{Kind: "manager", ID: "local"}, Data: openData},
		ledger.Event{Type: ledger.HillMoved, CaseID: id, Zone: z, Actor: ledger.Actor{Kind: "coordinator", ID: "nerv"}, Data: moveData},
	); err != nil {
		return nil, err
	}
	_ = c.Admit()
	if initSteps := ExtractAgentTodoSteps(c.Details); len(initSteps) > 0 {
		_, _ = s.SaveCaseSteps(c.ID, c.Zone, initSteps)
	}
	return c, nil
}

// AssignCaseWorkspace binds an unassigned (workspace_id == "") case to a registered workspace.
// Overwriting an existing different workspace assignment is rejected to preserve workspace isolation.
func (s *Service) AssignCaseWorkspace(ctx context.Context, caseID, workspaceID string) (*caseflow.Case, error) {
	caseID = strings.TrimSpace(caseID)
	workspaceID = strings.TrimSpace(workspaceID)
	if caseID == "" {
		return nil, errors.New("case_id is required")
	}
	if workspaceID == "" {
		return nil, errors.New("workspace_id is required")
	}
	ws, ok := s.Workspace(workspaceID)
	if !ok {
		return nil, fmt.Errorf("unknown workspace %q", workspaceID)
	}

	s.proposalMu.Lock()
	defer s.proposalMu.Unlock()

	for attempt := 0; attempt < 5; attempt++ {
		c, evs, err := s.LoadCaseWithEvents(ctx, caseID)
		if err != nil {
			return nil, err
		}
		if c.WorkspaceID != "" {
			if c.WorkspaceID == workspaceID {
				return c, nil
			}
			return nil, fmt.Errorf("case %q is already assigned to workspace %q", caseID, c.WorkspaceID)
		}
		var newSession string
		if seatID := strings.TrimSpace(c.AssignedSeat); seatID != "" {
			if !slices.Contains(ws.Seats, seatID) {
				return nil, fmt.Errorf("assigned seat %q is outside workspace %q", seatID, workspaceID)
			}
			if seats, sErr := s.ListSeats(ctx, zone.Secure); sErr == nil {
				if st, exists := seats[seatID]; exists && st.Zone != c.Zone {
					return nil, fmt.Errorf("assigned seat %q zone %s is incompatible with case zone %s", seatID, st.Zone, c.Zone)
				}
			}
			primary := workspace.SeatSessionID(workspaceID, seatID)
			curSess := strings.TrimSpace(c.AssignedSession)
			if curSess == "" || (curSess != primary && !strings.HasPrefix(curSess, primary+"-")) {
				newSession = primary
			}
		}
		payload, err := json.Marshal(caseWorkspaceAssignedPayload{
			WorkspaceID:     workspaceID,
			PrevWorkspaceID: c.WorkspaceID,
			AssignedSession: newSession,
		})
		if err != nil {
			return nil, err
		}
		var lastSeq int64
		if len(evs) > 0 {
			lastSeq = evs[len(evs)-1].Seq
		}
		err = s.appendCaseIfSeq(ctx, caseID, lastSeq, ledger.Event{
			Type:   ledger.CaseWorkspaceAssigned,
			CaseID: caseID,
			Zone:   c.Zone,
			Actor:  ledger.Actor{Kind: "manager", ID: "local"},
			Data:   payload,
		})
		if errors.Is(err, port.ErrLedgerSeqConflict) {
			continue
		}
		if err != nil {
			return nil, err
		}
		c.WorkspaceID = workspaceID
		if newSession != "" {
			c.AssignedSession = newSession
		}
		return c, nil
	}
	return nil, fmt.Errorf("conflict assigning workspace %q to case %q", workspaceID, caseID)
}

func extractJSONStringField(raw []byte, key string) string {
	var m map[string]any
	if json.Unmarshal(raw, &m) != nil {
		return ""
	}
	if s, ok := m[key].(string); ok {
		return strings.TrimSpace(s)
	}
	return ""
}

// RequestDeclassification runs the deterministic scanner first; if clean, queues a DecisionItem
// (decision_id = "dec_*", ref_id = "decl_*") in the Manager Decision Inbox; if dirty, records
// artifact.declass_rejected to the secure global ledger.
func (s *Service) RequestDeclassification(ctx context.Context, caseID, decisionID, sourceURI, summary string) (port.ScanReceipt, error) {
	if err := s.checkZoneAllowedByTier(zone.Open); err != nil {
		return port.ScanReceipt{}, err
	}
	if !strings.HasPrefix(decisionID, "dec_") {
		decisionID = "dec_" + decisionID
	}
	declassID := "decl_" + strings.TrimPrefix(decisionID, "dec_")
	receipt := s.declass.Scan(summary)
	if !receipt.Passed {
		rejData, _ := json.Marshal(map[string]any{
			"declass_id":  declassID,
			"decision_id": decisionID,
			"source_uri":  sourceURI,
			"stage":       "scanner",
			"reasons":     receipt.Findings,
		})
		_, err := s.store.AppendGlobal(ctx, zone.Secure, ledger.Event{
			Type: ledger.ArtifactDeclassRejected, CaseID: caseID, Zone: zone.Secure,
			Actor: ledger.Actor{Kind: "coordinator", ID: "nerv"}, Data: rejData,
		})
		return receipt, err
	}

	c, err := s.LoadCase(ctx, caseID)
	if err != nil {
		return receipt, err
	}
	if c.Zone != zone.Secure {
		return receipt, fmt.Errorf("declassification review requires a secure case")
	}
	pubHash := sha256Hex([]byte(summary))
	targetPubURI := sourceURI
	if !strings.HasSuffix(targetPubURI, ".public") {
		targetPubURI += ".public"
	}
	var srcSHA, prodSeat, prodArch string
	if s.artifacts != nil {
		srcRec, found, lErr := s.artifacts.Lookup(ctx, zone.Secure, sourceURI)
		if lErr != nil {
			return receipt, lErr
		}
		if !found || strings.TrimSpace(srcRec.SHA256) == "" {
			return receipt, fmt.Errorf("source artifact %q with pinned sha256 not found in secure hub", sourceURI)
		}
		srcSHA = srcRec.SHA256
		prodSeat = srcRec.ProducerSeat
		prodArch = srcRec.ProducerArchetype
	}

	dec := caseflow.DecisionItem{
		DecisionID:   decisionID,
		RefID:        declassID,
		TargetSHA256: pubHash,
		Declassify: &caseflow.DeclassifySpec{
			DeclassID:           declassID,
			SourceURI:           sourceURI,
			SourceSHA256:        srcSHA,
			TargetPublicURI:     targetPubURI,
			PublicPayload:       summary,
			PublicPayloadSHA256: pubHash,
			ProducerSeat:        prodSeat,
			ProducerArchetype:   prodArch,
		},
		CaseID:         caseID,
		Kind:           caseflow.KindDeclassify,
		RiskTier:       caseflow.DefaultRiskTier(caseflow.KindDeclassify),
		BlockingCase:   false,
		Headline:       fmt.Sprintf("산출물 %s 비식별 요약본(.public) 반출 승인 요청", sourceURI),
		BlockingImpact: "반출 승인 전까지 개방 구역 후속 작업 대기",
		TriedAndEvidence: []string{
			fmt.Sprintf("자동 스캐너 규칙 %d개 통과: %s", len(receipt.CheckedRules), strings.Join(receipt.CheckedRules, ", ")),
			fmt.Sprintf("public_payload_sha256: %s", pubHash),
		},
		Options: []caseflow.DecisionOption{
			{OptionID: "approve_public", Label: "(권장) 개방 구역에 게시 승인", ExpectedOutcome: "개방 구역 산출물 저장소에 .public 파생본 게시", Risk: "문맥상 비정형 기밀 유무 최종 확인 필요"},
			{OptionID: "reject_declass", Label: "반출 거절", ExpectedOutcome: "외부 공유 차단", Risk: "개방 구역 작업 수행 불가"},
		},
		ApproveOptions: []string{"approve_public"},
		SystemActions:  []string{"defer", "abort_case"},
		Recommendation: "approve_public",
	}
	b, err := json.Marshal(dec)
	if err != nil {
		return receipt, err
	}
	_, err = s.store.AppendCase(ctx, caseID, ledger.Event{
		Type: ledger.DecisionRequested, CaseID: caseID, Zone: zone.Secure,
		Actor: ledger.Actor{Kind: "coordinator", ID: "nerv"}, Data: b,
	})
	return receipt, err
}

// GlobalDecisions replays release-scoped decisions (such as deploy_approve and milestone_waive)
// stored on the secure global ledger independently of any Case stream.
func (s *Service) GlobalDecisions(ctx context.Context) (map[string]caseflow.DecisionItem, error) {
	evs, err := s.store.ReadGlobal(ctx, zone.Secure, zone.Secure, 0)
	if err != nil {
		return nil, err
	}
	out := make(map[string]caseflow.DecisionItem)
	for _, ev := range evs {
		switch ev.Type {
		case ledger.DecisionRequested:
			var d caseflow.DecisionItem
			if err := json.Unmarshal(ev.Data, &d); err != nil {
				continue
			}
			if d.DecisionID == "" {
				continue
			}
			if d.Zone == "" {
				d.Zone = ev.Zone
			}
			out[d.DecisionID] = d
		case ledger.DecisionResolved:
			var p decisionResolvedPayload
			if err := json.Unmarshal(ev.Data, &p); err != nil {
				continue
			}
			if d, ok := out[p.DecisionID]; ok {
				d.Resolved = true
				d.SelectedOption = p.Action
				out[p.DecisionID] = d
			}
		}
	}
	return out, nil
}

// loadDecisionForAction resolves a decision from either a case stream (when caseID is provided and contains it)
// or the secure global ledger (for release-scoped decisions such as deploy_approve and milestone_waive).
func (s *Service) loadDecisionForAction(ctx context.Context, caseID, decisionID string) (*caseflow.Case, caseflow.DecisionItem, error) {
	cleanCase := strings.TrimSpace(caseID)
	if cleanCase != "" {
		if c, err := s.LoadCase(ctx, cleanCase); err == nil && c != nil {
			if dec, ok := c.Decisions[decisionID]; ok {
				return c, dec, nil
			}
		}
	}
	globalDecs, gErr := s.GlobalDecisions(ctx)
	if gErr == nil {
		if dec, ok := globalDecs[decisionID]; ok {
			return nil, dec, nil
		}
	}
	if cleanCase != "" {
		return nil, caseflow.DecisionItem{}, fmt.Errorf("decision %q not found in case %q", decisionID, cleanCase)
	}
	return nil, caseflow.DecisionItem{}, fmt.Errorf("unknown decision %q", decisionID)
}

// InspectDecisionEvidence loads the decision card, returns its full verification evidence and SHA-256 digests,
// and mints a single-use server token (`evtok_*`) bound to `(caseID, decisionID, card.EvidenceDigest())`.
// Both Web (`POST /api/decisions/evidence`) and CLI (`nerv decide inspect`) call this before approving high-risk cards.
func (s *Service) InspectDecisionEvidence(ctx context.Context, caseID, decisionID, channel string) (EvidenceInspectionReceipt, error) {
	_, dec, err := s.loadDecisionForAction(ctx, caseID, decisionID)
	if err != nil {
		return EvidenceInspectionReceipt{}, err
	}
	canonicalCaseID := strings.TrimSpace(dec.CaseID)
	retryableDeclass := dec.Resolved && dec.Kind == caseflow.KindDeclassify && dec.IsApprovalOption(dec.SelectedOption)
	if dec.Resolved && !retryableDeclass {
		return EvidenceInspectionReceipt{}, fmt.Errorf("이미 처리된 결정입니다")
	}

	var randBuf [16]byte
	if _, err := rand.Read(randBuf[:]); err != nil {
		return EvidenceInspectionReceipt{}, fmt.Errorf("mint evidence token: %w", err)
	}
	rawToken := "evtok_" + hex.EncodeToString(randBuf[:])
	tokenHash := sha256Hex([]byte(rawToken))
	evDigest := dec.EvidenceDigest()
	now := time.Now()
	if strings.TrimSpace(channel) == "" {
		channel = "operator"
	}
	entry := storedEvidenceToken{
		TokenSHA256:    tokenHash,
		CaseID:         canonicalCaseID,
		DecisionID:     decisionID,
		EvidenceDigest: evDigest,
		Channel:        channel,
		IssuedAtUnix:   now.Unix(),
		ExpiresAtUnix:  now.Add(2 * time.Hour).Unix(),
	}

	if err := s.mutateEvidenceTokens(now.Unix(), func(tokens map[string]storedEvidenceToken) error {
		tokens[tokenHash] = entry
		return nil
	}); err != nil {
		return EvidenceInspectionReceipt{}, err
	}

	return EvidenceInspectionReceipt{
		EvidenceToken:    rawToken,
		CaseID:           canonicalCaseID,
		DecisionID:       decisionID,
		Kind:             dec.Kind,
		RiskTier:         dec.EffectiveRiskTier(),
		TargetSHA256:     dec.TargetSHA256,
		TriedAndEvidence: slices.Clone(dec.TriedAndEvidence),
		Declassify:       dec.Declassify,
		EvidenceDigest:   evDigest,
		IssuedAt:         now.Format(time.RFC3339),
	}, nil
}

// ResolveDecisionVerified enforces mandatory server/coordinator-issued one-time `evidence_token` verification
// on all RiskHigh affirmative approvals (determined via DecisionItem.IsApprovalOption allow-list),
// recording the exact verification mode and token SHA-256 in the audit ledger.
func (s *Service) ResolveDecisionVerified(ctx context.Context, caseID, decisionID, option, evidenceToken, channel string) error {
	return s.ResolveDecisionVerifiedWithOverride(ctx, caseID, decisionID, option, evidenceToken, channel, nil)
}

// ResolveDecisionVerifiedWithOverride resolves a decision like ResolveDecisionVerified while optionally
// applying operator edits (`override`) onto a `case_propose` card during `admit_case` and recording them
// in the `decision.resolved` audit ledger event.
func (s *Service) ResolveDecisionVerifiedWithOverride(ctx context.Context, caseID, decisionID, option, evidenceToken, channel string, override *CaseProposalOverride) error {
	c, decItem, err := s.loadDecisionForAction(ctx, caseID, decisionID)
	if err != nil {
		return err
	}
	canonicalCaseID := strings.TrimSpace(decItem.CaseID)
	evMode := "not_required"
	var tokenHash string
	if decItem.EffectiveRiskTier() == caseflow.RiskHigh && decItem.IsApprovalOption(option) {
		if decItem.Resolved && decItem.Kind == caseflow.KindDeclassify && option == decItem.SelectedOption {
			// Decision was already durably approved under a verified token; completing interrupted Hub publish.
			evMode = "prior_resolved_retry"
		} else {
			var cErr error
			tokenHash, cErr = s.consumeEvidenceToken(canonicalCaseID, decisionID, decItem.EvidenceDigest(), evidenceToken)
			if cErr != nil {
				return cErr
			}
			if strings.TrimSpace(channel) != "" {
				evMode = "one_time_token:" + strings.TrimSpace(channel)
			} else {
				evMode = "one_time_token"
			}
		}
	}
	if c == nil {
		return s.resolveGlobalDecision(ctx, decItem, option, evMode, tokenHash)
	}
	return s.resolveDecisionWithProvenance(ctx, c, canonicalCaseID, decisionID, option, evMode, tokenHash, override)
}

// ResolveDecision appends a programmatic manager decision resolution to the case or global ledger,
// explicitly marking `evidence_verification: "self_reported_programmatic"` so audit trails
// distinguish internal programmatic calls from operator `one_time_token` approvals.
func (s *Service) ResolveDecision(ctx context.Context, caseID, decisionID, option string) error {
	c, decItem, err := s.loadDecisionForAction(ctx, caseID, decisionID)
	if err != nil {
		return err
	}
	if c == nil {
		return s.resolveGlobalDecision(ctx, decItem, option, "self_reported_programmatic", "")
	}
	return s.resolveDecisionWithProvenance(ctx, c, strings.TrimSpace(decItem.CaseID), decisionID, option, "self_reported_programmatic", "", nil)
}

func (s *Service) resolveGlobalDecision(ctx context.Context, decItem caseflow.DecisionItem, option, evVerification, tokenSHA string) error {
	opt := strings.TrimSpace(option)
	if opt == "" {
		return errors.New("option is required")
	}
	if decItem.Resolved {
		if decItem.SelectedOption == opt {
			return nil
		}
		return fmt.Errorf("decision %q is already resolved", decItem.DecisionID)
	}
	allowed := slices.ContainsFunc(decItem.Options, func(o caseflow.DecisionOption) bool { return o.OptionID == opt }) ||
		slices.Contains(decItem.SystemActions, opt)
	if !allowed {
		return fmt.Errorf("invalid option %q for decision %q", opt, decItem.DecisionID)
	}
	decZone := decItem.Zone
	if decZone == "" {
		decZone = zone.Secure
	}
	resData, err := json.Marshal(decisionResolvedPayload{
		DecisionID:           decItem.DecisionID,
		Action:               opt,
		SourceZone:           decZone,
		EvidenceVerification: evVerification,
		EvidenceTokenSHA256:  tokenSHA,
	})
	if err != nil {
		return err
	}
	_, err = s.store.AppendGlobal(ctx, decZone, ledger.Event{
		Type:  ledger.DecisionResolved,
		Zone:  decZone,
		Actor: ledger.Actor{Kind: "manager", ID: "local"},
		Data:  resData,
	})
	return err
}

func (s *Service) resolveDecisionWithProvenance(ctx context.Context, c *caseflow.Case, caseID, decisionID, option, evVerification, tokenSHA string, override *CaseProposalOverride) error {
	decItem := c.Decisions[decisionID]
	if decItem.Kind == caseflow.KindDeclassify && decItem.Declassify != nil && decItem.IsApprovalOption(option) {
		return s.ApproveDeclassification(ctx, DeclassifyApproval{
			CaseID:               caseID,
			DecisionID:           decisionID,
			DeclassID:            decItem.Declassify.DeclassID,
			ApprovalOption:       option,
			ApprovedBy:           "manager",
			SourceArtifactURI:    decItem.Declassify.SourceURI,
			ExpectedSourceSHA256: decItem.Declassify.SourceSHA256,
			TargetPublicURI:      decItem.Declassify.TargetPublicURI,
			PublicPayload:        decItem.Declassify.PublicPayload,
			ExpectedPublicSHA256: decItem.Declassify.PublicPayloadSHA256,
			ProducerSeat:         decItem.Declassify.ProducerSeat,
			ProducerArchetype:    decItem.Declassify.ProducerArchetype,
			EvidenceVerification: evVerification,
			EvidenceTokenSHA256:  tokenSHA,
		})
	}
	if option == "retry_issue_sync" && hasDecisionOption(decItem, "retry_issue_sync") {
		if err := s.syncLinkedIssuesForCaseOnly(ctx, c); err != nil {
			return err
		}
	}
	return s.resolveDecisionRecordOnly(ctx, c, caseID, decisionID, option, evVerification, tokenSHA, override)
}

func (s *Service) consumeEvidenceToken(caseID, decisionID, expectedDigest, rawToken string) (string, error) {
	tok := strings.TrimSpace(rawToken)
	if !strings.HasPrefix(tok, "evtok_") || len(tok) < 16 {
		return "", ErrEvidenceTokenRequired
	}
	tokenHash := sha256Hex([]byte(tok))
	nowUnix := time.Now().Unix()

	if err := s.mutateEvidenceTokens(nowUnix, func(tokens map[string]storedEvidenceToken) error {
		entry, ok := tokens[tokenHash]
		if !ok || entry.Consumed || entry.ExpiresAtUnix < nowUnix ||
			entry.CaseID != caseID || entry.DecisionID != decisionID || entry.EvidenceDigest != expectedDigest {
			return ErrEvidenceTokenRequired
		}
		entry.Consumed = true
		tokens[tokenHash] = entry
		return nil
	}); err != nil {
		return "", err
	}
	return tokenHash, nil
}

// mutateEvidenceTokens serializes read -> validate/mint/consume -> atomic write+rename across BOTH
// goroutines (`s.evidenceMu`) AND OS processes (`nerv-web` vs `nerv decide`, via `syscall.Flock` on
// `<stateRoot>/evidence-tokens.json.lock`), reading authoritative disk state inside the exclusive lock
// so concurrent processes can neither double-consume a single-use token nor clobber each other's mints.
func (s *Service) mutateEvidenceTokens(nowUnix int64, fn func(tokens map[string]storedEvidenceToken) error) error {
	s.evidenceMu.Lock()
	defer s.evidenceMu.Unlock()

	if s.stateRoot == "" {
		active := make(map[string]storedEvidenceToken, len(s.memEvidenceTokens))
		for k, v := range s.memEvidenceTokens {
			if v.ExpiresAtUnix >= nowUnix {
				active[k] = v
			}
		}
		if err := fn(active); err != nil {
			return err
		}
		s.memEvidenceTokens = active
		return nil
	}

	if err := os.MkdirAll(s.stateRoot, 0o700); err != nil {
		return err
	}
	lockPath := filepath.Join(s.stateRoot, "evidence-tokens.json.lock")
	target := filepath.Join(s.stateRoot, "evidence-tokens.json")

	return withExclusiveFileLock(lockPath, func() error {
		active := make(map[string]storedEvidenceToken)
		raw, rErr := os.ReadFile(target)
		if rErr == nil && len(strings.TrimSpace(string(raw))) > 0 {
			var onDisk map[string]storedEvidenceToken
			if uErr := json.Unmarshal(raw, &onDisk); uErr != nil {
				return fmt.Errorf("corrupt evidence token store %s: %w", target, uErr)
			}
			for k, v := range onDisk {
				if v.ExpiresAtUnix >= nowUnix {
					active[k] = v
				}
			}
		} else if rErr != nil && !os.IsNotExist(rErr) {
			return rErr
		}

		if err := fn(active); err != nil {
			return err
		}

		data, mErr := json.Marshal(active)
		if mErr != nil {
			return mErr
		}
		tmp := target + ".tmp"
		tf, oErr := os.OpenFile(tmp, os.O_CREATE|os.O_WRONLY|os.O_TRUNC, 0o600)
		if oErr != nil {
			return oErr
		}
		if _, wErr := tf.Write(data); wErr != nil {
			_ = tf.Close()
			return wErr
		}
		if sErr := tf.Sync(); sErr != nil {
			_ = tf.Close()
			return sErr
		}
		if cErr := tf.Close(); cErr != nil {
			return cErr
		}
		if rnErr := os.Rename(tmp, target); rnErr != nil {
			return rnErr
		}
		s.memEvidenceTokens = active
		return nil
	})
}

// AnswerNativeQuestion submits a free-form operator reply to the call bound to this card.
func (s *Service) AnswerNativeQuestion(ctx context.Context, caseID, decisionID, answer string) error {
	c, err := s.LoadCase(ctx, caseID)
	if err != nil {
		return err
	}
	d := c.Decisions[decisionID]
	if d.NativeQuestion == nil || d.Resolved || strings.TrimSpace(answer) == "" {
		return errors.New("응답 가능한 질문과 답변이 필요합니다")
	}
	if c.Zone == zone.Open && s.declass != nil && !s.declass.Scan(answer).Passed {
		return zone.ErrZoneWriteDownDenied
	}
	return s.resolveDecisionRecordOnly(ctx, c, caseID, decisionID, "answer_text", "native_question", "", nil, answer)
}

// HasLiveQuestion reports whether decisionID currently has an open in-memory MCP question channel.
func (s *Service) HasLiveQuestion(decisionID string) bool {
	_, live := s.liveQuestions.Load(decisionID)
	return live
}

func (s *Service) resolveDecisionRecordOnly(ctx context.Context, c *caseflow.Case, caseID, decisionID, option, evVerification, tokenSHA string, override *CaseProposalOverride, nativeText ...string) error {
	decItem := c.Decisions[decisionID]
	if decItem.Resolved && decItem.Kind == caseflow.KindCasePropose && decItem.CaseProposal != nil && decItem.SelectedOption == option {
		return s.applyCaseProposalResolution(ctx, c, decItem, option)
	}
	if decItem.NativeQuestion != nil && option == "answer_text" && len(nativeText) != 1 {
		return errors.New("답변을 입력하세요")
	}
	answeredLive := false
	fallbackReply := ""
	if decItem.NativeQuestion != nil && !decItem.NativeQuestion.NextTurn && option != "defer" && option != "abort_case" {
		if option == "resume_autonomous" {
			for _, run := range s.ListActiveRuns(c.Zone) {
				if run.RunID == decItem.NativeQuestion.RunID {
					return errors.New("질문을 발행한 실행이 아직 진행 중입니다")
				}
			}
			if _, live := s.liveQuestions.Load(decisionID); live {
				return errors.New("질문이 열려 있습니다. 답변을 선택하세요")
			}
		} else if strings.HasPrefix(option, "answer_") {
			value, live := s.liveQuestions.Load(decisionID)
			if !live {
				// Live MCP question socket closed (e.g. after server restart): fall back to recording
				// the chosen answer on the ledger so the next autonomous turn resumes with it.
				for _, run := range s.ListActiveRuns(c.Zone) {
					if run.RunID == decItem.NativeQuestion.RunID {
						return errors.New("질문을 발행한 실행이 아직 진행 중입니다")
					}
				}
				if option == "answer_text" && len(nativeText) == 1 {
					fallbackReply = strings.TrimSpace(nativeText[0])
				} else {
					for _, opt := range decItem.Options {
						if opt.OptionID == option && strings.TrimSpace(opt.Label) != "" {
							fallbackReply = strings.TrimSpace(opt.Label)
							break
						}
					}
					if fallbackReply == "" {
						fallbackReply = option
					}
				}
			} else {
				q := value.(*liveQuestion)
				q.mu.Lock()
				defer q.mu.Unlock()
				idx, ok := q.choices[option]
				if option == "answer_text" && len(nativeText) == 1 {
					idx, ok = nativeText[0], true
				}
				if decItem.Resolved || !ok || q.closed || q.sent {
					return errors.New("이 질문은 이미 종료되었거나 응답했습니다")
				}
				if err := q.answer(ctx, idx); err != nil {
					return err
				}
				q.sent = true
				answeredLive = true
			}
		}
	}
	if decItem.Kind == caseflow.KindAgentClarify && option == "complete_without_changes" {
		if reason := unfinishedTodoReason(s.ListCaseSteps(caseID, c.Zone, c.Zone)); reason != "" {
			return errors.New(reason)
		}
	}
	prev := c.State
	extendMinutes := 0
	if decItem.Kind == caseflow.KindBudgetTripped {
		if mins, ok := ParseExtendMinutesOption(option); ok {
			extendMinutes = mins
		}
	}
	if err := c.ResolveDecision(decisionID, option, extendMinutes, 0); err != nil {
		return err
	}
	var postAppendProposalAdmit bool
	var appliedOverride *CaseProposalOverride
	if decItem.Kind == caseflow.KindCasePropose && decItem.CaseProposal != nil && option != "defer" && option != "abort_case" {
		if option == "admit_case" {
			if _, err := s.validateCaseProposalAdmit(ctx, c, decItem); err != nil {
				return err
			}
			if norm := override.Normalized(); norm != nil {
				if norm.MaxMinutes < 0 {
					return errors.New("max_minutes must be non-negative")
				}
				if norm.WorkspaceID != "" {
					if _, ok := s.Workspace(norm.WorkspaceID); !ok {
						return fmt.Errorf("workspace %q is not configured", norm.WorkspaceID)
					}
					c.WorkspaceID = norm.WorkspaceID
				}
				if norm.AssignedSeat != "" {
					eligibleSeats, sErr := s.caseSeats(ctx, c)
					if sErr != nil {
						return sErr
					}
					st, ok := eligibleSeats[norm.AssignedSeat]
					if !ok {
						return fmt.Errorf("assigned_seat %q is not provisioned for this case", norm.AssignedSeat)
					}
					if c.Zone == zone.Open && st.Zone == zone.Secure {
						return errors.New("cannot assign a secure seat to an open-zone case")
					}
					c.AssignedSeat = norm.AssignedSeat
					c.AssignedSession = ""
				}
				if norm.Goal != "" {
					c.Goal = norm.Goal
				}
				if norm.Details != "" {
					c.Details = norm.Details
				}
				if norm.MaxMinutes > 0 {
					c.Appetite.MaxMinutes = norm.MaxMinutes
				}
				if norm.TargetBranch != "" {
					c.TargetBranch = norm.TargetBranch
				}
				appliedOverride = norm
			}
			postAppendProposalAdmit = true
		} else {
			if err := s.applyCaseProposalResolution(ctx, c, decItem, option); err != nil {
				return err
			}
		}
	}
	if decItem.Kind == caseflow.KindDelegateFailover && decItem.RefID != "" {
		if strings.HasPrefix(decItem.RefID, "verifier:") || strings.HasPrefix(decItem.RefID, "verifier2:") {
			// Task-scoped verifier failover: NEVER mutate the producer Seat's routing!
			if newVer, ok := strings.CutPrefix(option, "failover_"); ok {
				if len(s.delegates) > 0 && s.delegates[newVer] == nil {
					return fmt.Errorf("failover verifier delegate %q is not registered", newVer)
				}
			}
		} else {
			seats, sErr := s.ListSeats(ctx, zone.Secure)
			if sErr != nil {
				return sErr
			}
			st, exists := seats[decItem.RefID]
			if !exists {
				return fmt.Errorf("failover target seat %q not found", decItem.RefID)
			}
			switch {
			case strings.HasPrefix(option, "failover_"):
				newDel := strings.TrimPrefix(option, "failover_")
				if err := s.SwitchSeatRouting(ctx, st.SeatID, st.Zone, SeatRoutingUpdate{
					NewDelegate: newDel, Reason: "delegate_failover approved", DecisionID: decisionID,
				}); err != nil {
					return err
				}
			case strings.HasPrefix(option, "switch_model:"):
				newMod := strings.TrimPrefix(option, "switch_model:")
				if err := s.SwitchSeatRouting(ctx, st.SeatID, st.Zone, SeatRoutingUpdate{
					NewModel: newMod, Reason: "model failover approved", DecisionID: decisionID,
				}); err != nil {
					return err
				}
			case strings.HasPrefix(option, "switch_endpoint:"):
				epName := strings.TrimPrefix(option, "switch_endpoint:")
				eps := s.endpointsSnapshot()
				foundEP := false
				for i := range eps {
					if eps[i].Name == epName {
						foundEP = true
						epCopy := eps[i]
						if err := s.SwitchSeatRouting(ctx, st.SeatID, st.Zone, SeatRoutingUpdate{
							NewEndpoint: &epCopy, Reason: "endpoint failover approved", DecisionID: decisionID,
						}); err != nil {
							return err
						}
						break
					}
				}
				if !foundEP {
					return fmt.Errorf("failover endpoint %q is not configured", epName)
				}
			}
		}
	}
	var replyNote string
	if len(nativeText) == 1 {
		replyNote = s.redactObservabilityText(nativeText[0])
	} else if fallbackReply != "" {
		replyNote = s.redactObservabilityText(fallbackReply)
	} else if decItem.NativeQuestion != nil && decItem.NativeQuestion.NextTurn && strings.HasPrefix(option, "answer_") {
		for _, opt := range decItem.Options {
			if opt.OptionID == option && strings.TrimSpace(opt.Label) != "" {
				replyNote = s.redactObservabilityText(strings.TrimSpace(opt.Label))
				break
			}
		}
	}
	resData, _ := json.Marshal(decisionResolvedPayload{CorrectionNote: replyNote,
		DecisionID:           decisionID,
		Action:               option,
		ExtendMinutes:        extendMinutes,
		SourceZone:           c.Zone,
		EvidenceVerification: evVerification,
		EvidenceTokenSHA256:  tokenSHA,
		ProposalOverride:     appliedOverride,
	})
	evs := []ledger.Event{{
		Type: ledger.DecisionResolved, CaseID: caseID, Zone: c.Zone,
		Actor: ledger.Actor{Kind: "manager", ID: "local"}, Data: resData,
	}}
	if answeredLive && c.State == caseflow.Coordinating {
		c.State = caseflow.CellRunning
	}
	if c.State != prev {
		var moveSeat, moveSess string
		if postAppendProposalAdmit && option == "admit_case" {
			eligibleSeats, seatsErr := s.caseSeats(ctx, c)
			if seatsErr != nil {
				return seatsErr
			}
			moveSeat = strings.TrimSpace(c.AssignedSeat)
			if moveSeat == "" && decItem.CaseProposal != nil {
				moveSeat = strings.TrimSpace(decItem.CaseProposal.SuggestedSeat)
			}
			if moveSeat != "" {
				if _, ok := eligibleSeats[moveSeat]; !ok {
					moveSeat = ""
					c.AssignedSession = ""
				}
			}
			if moveSeat == "" {
				var err error
				moveSeat, err = s.pickDefaultSeatForCaseInWorkspace(ctx, c.WorkspaceID, c.Zone, c.ExternalRef, c.Goal)
				if err != nil {
					return err
				}
			}
			if moveSeat != "" {
				c.AssignedSeat = moveSeat
				if c.AssignedSession == "" {
					if st, ok := eligibleSeats[moveSeat]; ok {
						c.AssignedSession = s.preferredCaseSession(ctx, c, st)
					} else {
						seats, e := s.ListSeats(ctx, c.Zone)
						if e != nil {
							return e
						}
						c.AssignedSession = s.preferredCaseSession(ctx, c, seats[moveSeat])
					}
				}
				moveSess = c.AssignedSession
			}
		}
		mvData, _ := json.Marshal(hillMovedPayload{
			From:            prev,
			To:              c.State,
			AssignedSeat:    moveSeat,
			AssignedSession: moveSess,
			Reason:          "decision resolved",
		})
		evs = append(evs, ledger.Event{
			Type: ledger.HillMoved, CaseID: caseID, Zone: c.Zone,
			Actor: ledger.Actor{Kind: "coordinator", ID: "nerv"}, Data: mvData,
		})
	}
	if _, err := s.store.AppendCase(ctx, caseID, evs...); err != nil {
		return err
	}
	if postAppendProposalAdmit {
		return s.applyCaseProposalResolution(ctx, c, decItem, option)
	}
	return nil
}

// LoadCase reconstructs a Case deterministically by replaying its JSONL event stream.
func (s *Service) LoadCase(ctx context.Context, caseID string) (*caseflow.Case, error) {
	c, _, err := s.LoadCaseWithEvents(ctx, caseID)
	return c, err
}

// LoadCaseWithEvents reads `caseID`'s JSONL stream ONCE and returns both the replayed `*caseflow.Case`
// and the raw event slice so BFF/service callers never re-read the same ledger file multiple times per request.
func (s *Service) LoadCaseWithEvents(ctx context.Context, caseID string) (*caseflow.Case, []ledger.Event, error) {
	evs, err := s.store.ReadCase(ctx, caseID, 0)
	if err != nil {
		return nil, nil, err
	}
	if len(evs) == 0 {
		return nil, nil, fmt.Errorf("case %q not found", caseID)
	}
	var c *caseflow.Case
	passedTasks := make(map[string]bool)
	for _, ev := range evs {
		switch ev.Type {
		case ledger.CaseOpened:
			var p caseOpenedPayload
			if err := json.Unmarshal(ev.Data, &p); err != nil {
				return nil, nil, err
			}
			c, err = caseflow.New(caseID, p.Goal, p.Zone, p.MaxMinutes, p.MaxCostUSD)
			if err != nil {
				return nil, nil, err
			}
			c.WorkspaceID = p.WorkspaceID
			c.ProjectID = p.ProjectID
			c.VerificationTarget = p.VerificationTarget
			c.RemoteHandoff = p.RemoteHandoff
			c.ParentCase = p.ParentCase
			c.Details = p.Details
			c.AssignedSeat = p.AssignedSeat
			c.AssignedSession = p.AssignedSession
			c.ExternalRef = p.ExternalRef
			c.ExternalURL = p.ExternalURL
			c.ExternalPRRefs = slices.Clone(p.ExternalPRRefs)
			if len(p.ExternalPRURLs) > 0 {
				c.ExternalPRURLs = make(map[string]string, len(p.ExternalPRURLs))
				for k, v := range p.ExternalPRURLs {
					c.ExternalPRURLs[k] = v
				}
			}
		case ledger.HillMoved:
			if c == nil {
				continue
			}
			var p hillMovedPayload
			if err := json.Unmarshal(ev.Data, &p); err != nil {
				return nil, nil, err
			}
			if p.HandoffResult != nil {
				c.HandoffResult = p.HandoffResult
			}
			c.State = p.To
			c.Interrupted = p.To == caseflow.Coordinating && (p.Interrupted || ev.Actor == (ledger.Actor{Kind: "manager", ID: "steer"}) || p.Reason == stalledRunRecoveryReason)
			if p.To != caseflow.Closed {
				c.Aborted = false
			}
			if p.AssignedSeat != "" {
				c.AssignedSeat = p.AssignedSeat
			}
			if p.AssignedSession != "" {
				c.AssignedSession = p.AssignedSession
			}
			if p.ResumeTarget != "" {
				c.ResumeTarget = p.ResumeTarget
			}
			if p.SpentMinutes > 0 {
				c.Appetite.SpentMinutes += p.SpentMinutes
			}
			if p.SpentCostUSD > 0 {
				c.Appetite.SpentCostUSD += p.SpentCostUSD
			}
			if p.ExtendMinutes > 0 {
				c.Appetite.MaxMinutes += p.ExtendMinutes
			}
		case ledger.EvidenceRecorded:
			if c != nil {
				c.RecordEvidence()
			}
		case ledger.PactDrafted, ledger.PactRevised:
			if c == nil {
				continue
			}
			var p struct {
				Pact pact.Pact `json:"pact"`
			}
			if json.Unmarshal(ev.Data, &p) == nil && len(p.Pact.Tasks) > 0 {
				c.GatesTotal = len(p.Pact.Tasks)
			}
		case ledger.CellCompleted:
			if c == nil {
				continue
			}
			var p struct {
				CostUSD    float64 `json:"cost_usd"`
				DurationMS int64   `json:"duration_ms"`
			}
			if json.Unmarshal(ev.Data, &p) == nil {
				if p.CostUSD > 0 {
					c.Appetite.SpentCostUSD += p.CostUSD
				}
				if p.DurationMS > 0 {
					c.Appetite.SpentMinutes += int((p.DurationMS + 59999) / 60000)
				}
			}
		case ledger.GateEvaluated:
			if c == nil {
				continue
			}
			var p struct {
				TaskID string `json:"task_id"`
				Passed bool   `json:"passed"`
			}
			if json.Unmarshal(ev.Data, &p) == nil && strings.TrimSpace(p.TaskID) != "" {
				if p.Passed {
					passedTasks[strings.TrimSpace(p.TaskID)] = true
				} else {
					delete(passedTasks, strings.TrimSpace(p.TaskID))
				}
				c.GatesPassed = len(passedTasks)
			}
		case ledger.CaseClosed:
			if c == nil {
				continue
			}
			var p struct {
				Resolution string `json:"resolution"`
			}
			if json.Unmarshal(ev.Data, &p) == nil && p.Resolution == "aborted" {
				c.Aborted = true
			}
		case ledger.CasePRLinked:
			if c == nil {
				continue
			}
			var pr caseflow.CasePullRequest
			if json.Unmarshal(ev.Data, &pr) == nil && pr.Number > 0 {
				updated := false
				for i := range c.PullRequests {
					previous := c.PullRequests[i]
					sameRepo := pr.Repo != "" && strings.EqualFold(previous.Repo, pr.Repo)
					sameConnector := (previous.Repo == "" || pr.Repo == "") && pr.Connector != "" && previous.Connector == pr.Connector
					if previous.Number == pr.Number && (sameRepo || sameConnector) {
						merged := pr
						if merged.Connector == "" {
							merged.Connector = previous.Connector
						}
						if merged.Repo == "" {
							merged.Repo = previous.Repo
						}
						if merged.URL == "" {
							merged.URL = previous.URL
						}
						if merged.HeadBranch == "" {
							merged.HeadBranch = previous.HeadBranch
						}
						if merged.BaseBranch == "" {
							merged.BaseBranch = previous.BaseBranch
						}
						if merged.HeadSHA == "" {
							merged.HeadSHA = previous.HeadSHA
						}
						if merged.MergeSHA == "" {
							merged.MergeSHA = previous.MergeSHA
						}
						if merged.Title == "" {
							merged.Title = previous.Title
						}
						c.PullRequests[i] = merged
						updated = true
						break
					}
				}
				if !updated {
					c.PullRequests = append(c.PullRequests, pr)
				}
				if repo := strings.TrimSpace(pr.Repo); repo != "" {
					ref := fmt.Sprintf("github:%s#%d", repo, pr.Number)
					if !slices.Contains(c.ExternalPRRefs, ref) {
						c.ExternalPRRefs = append(c.ExternalPRRefs, ref)
					}
					if strings.TrimSpace(pr.URL) != "" {
						if c.ExternalPRURLs == nil {
							c.ExternalPRURLs = make(map[string]string)
						}
						c.ExternalPRURLs[ref] = strings.TrimSpace(pr.URL)
					}
				}
			}
		case ledger.DecisionRequested:
			if c == nil {
				continue
			}
			var d caseflow.DecisionItem
			if err := json.Unmarshal(ev.Data, &d); err != nil {
				return nil, nil, err
			}
			if d.Zone == "" {
				d.Zone = ev.Zone
			}
			if d.Kind == caseflow.KindCasePropose && d.CaseProposal != nil && strings.TrimSpace(d.CaseProposal.SuggestedSeat) != "" {
				if c.AssignedSeat == "" {
					c.AssignedSeat = strings.TrimSpace(d.CaseProposal.SuggestedSeat)
				}
				if c.AssignedSession == "" {
					c.AssignedSession = defaultCaseSessionID(caseID)
				}
			}
			_ = c.RequestDecision(d)
		case ledger.DecisionResolved:
			if c == nil {
				continue
			}
			var p decisionResolvedPayload
			if err := json.Unmarshal(ev.Data, &p); err != nil {
				return nil, nil, err
			}
			if p.Action == "admit_case" && p.ProposalOverride != nil {
				if g := strings.TrimSpace(p.ProposalOverride.Goal); g != "" {
					c.Goal = g
				}
				if d := strings.TrimSpace(p.ProposalOverride.Details); d != "" {
					c.Details = d
				}
				if ws := strings.TrimSpace(p.ProposalOverride.WorkspaceID); ws != "" {
					c.WorkspaceID = ws
				}
				if st := strings.TrimSpace(p.ProposalOverride.AssignedSeat); st != "" {
					c.AssignedSeat = st
				}
				if p.ProposalOverride.MaxMinutes > 0 {
					c.Appetite.MaxMinutes = p.ProposalOverride.MaxMinutes
				}
				if br := strings.TrimSpace(p.ProposalOverride.TargetBranch); br != "" {
					c.TargetBranch = br
				}
			}
			_ = c.ResolveDecision(p.DecisionID, p.Action, p.ExtendMinutes, p.ExtendCostUSD)
		case ledger.CaseWorkspaceAssigned:
			if c == nil {
				continue
			}
			var p caseWorkspaceAssignedPayload
			if err := json.Unmarshal(ev.Data, &p); err != nil {
				return nil, nil, err
			}
			if wsID := strings.TrimSpace(p.WorkspaceID); wsID != "" {
				c.WorkspaceID = wsID
			}
			if sess := strings.TrimSpace(p.AssignedSession); sess != "" {
				c.AssignedSession = sess
			}
		}
	}
	if c == nil {
		return nil, nil, fmt.Errorf("case %q not found or missing case.opened event", caseID)
	}
	return c, evs, nil
}

// DashboardRow pairs a reconstructed Case with its computed ForecastView.
type DashboardRow struct {
	Case     *caseflow.Case
	Forecast forecast.View
}

// Dashboard reconstructs all Cases and pending Decision Inbox items from the ledger.
func (s *Service) Dashboard(ctx context.Context) ([]DashboardRow, []caseflow.DecisionItem, error) {
	ids, err := s.store.ListCases(ctx)
	if err != nil {
		return nil, nil, err
	}
	rows := make([]DashboardRow, 0, len(ids))
	var inbox []caseflow.DecisionItem
	for _, id := range ids {
		c, err := s.LoadCase(ctx, id)
		if err != nil {
			return nil, nil, err
		}
		if c.IsDismissedProposal() {
			continue
		}
		fv := forecast.Compute(c, nil, nil, nil, nil, 1)
		rows = append(rows, DashboardRow{Case: c, Forecast: fv})
		for _, d := range c.Decisions {
			if !d.Resolved {
				inbox = append(inbox, d)
			}
		}
	}
	if globalDecs, gErr := s.GlobalDecisions(ctx); gErr == nil {
		for _, d := range globalDecs {
			if !d.Resolved {
				inbox = append(inbox, d)
			}
		}
	}
	return rows, inbox, nil
}

const MaxInquiriesPerDecision = 10

// DecisionInquiry records one pre-decision manager question and the responsible Seat's or coordinator's response.
type DecisionInquiry struct {
	InquiryID  string `json:"inquiry_id"`
	CaseID     string `json:"case_id"`
	DecisionID string `json:"decision_id"`
	TargetSeat string `json:"target_seat"`
	SessionID  string `json:"session_id,omitempty"`
	Delegate   string `json:"delegate,omitempty"`
	Question   string `json:"question"`
	Answer     string `json:"answer"`
	Source     string `json:"source"` // "delegate_consult" | "context_brief" | "security_alert"
	Error      string `json:"error,omitempty"`
	AskedAt    string `json:"asked_at"`
}

// DecisionAssignees returns ordered responsible Seat IDs that can answer pre-decision inquiries for dec.
func (s *Service) DecisionAssignees(ctx context.Context, caseID string, dec caseflow.DecisionItem) []string {
	seats, _ := s.ListSeats(ctx, zone.Secure)
	evs, _ := s.store.ReadCase(ctx, caseID, 0)
	return ResolveDecisionAssignees(dec, seats, evs)
}

// ResolveDecisionAssignees resolves ordered assignee Seat IDs from pre-loaded seats and case events
// so callers (such as GET /api/inbox) avoid redundant per-card ledger scans.
func ResolveDecisionAssignees(dec caseflow.DecisionItem, seats map[string]archetype.Seat, caseEvents []ledger.Event) []string {
	var order []string
	seen := make(map[string]bool)
	push := func(id string) {
		id = strings.TrimSpace(id)
		if id == "" || seen[id] {
			return
		}
		seen[id] = true
		order = append(order, id)
	}
	if dec.Declassify != nil {
		push(dec.Declassify.ProducerSeat)
	}
	if dec.CaseProposal != nil {
		push(dec.CaseProposal.SuggestedSeat)
	}
	if dec.RefID != "" {
		if _, ok := seats[dec.RefID]; ok {
			push(dec.RefID)
		}
	}
	var latestPact *pact.Pact
	for _, ev := range caseEvents {
		if ev.Type == ledger.PactDrafted || ev.Type == ledger.PactRevised {
			var pw struct {
				Pact *pact.Pact `json:"pact"`
			}
			if json.Unmarshal(ev.Data, &pw) == nil && pw.Pact != nil {
				latestPact = pw.Pact
			}
		}
	}
	if latestPact != nil {
		for _, t := range latestPact.Tasks {
			push(t.Seat)
		}
	}
	seatIDs := make([]string, 0, len(seats))
	for id := range seats {
		seatIDs = append(seatIDs, id)
	}
	slices.Sort(seatIDs)
	for _, id := range seatIDs {
		push(id)
	}
	if len(order) == 0 {
		push("coordinator")
	}
	return order
}

// ListDecisionInquiries returns all recorded pre-decision Q&A turns for caseID in chronological order.
func (s *Service) ListDecisionInquiries(ctx context.Context, caseID string) ([]DecisionInquiry, error) {
	evs, err := s.store.ReadCase(ctx, caseID, 0)
	if err != nil {
		return nil, err
	}
	return ExtractDecisionInquiries(evs), nil
}

// ExtractDecisionInquiries filters DecisionInquired events from an already-loaded Case event slice.
func ExtractDecisionInquiries(evs []ledger.Event) []DecisionInquiry {
	var out []DecisionInquiry
	for _, ev := range evs {
		if ev.Type != ledger.DecisionInquired {
			continue
		}
		var inq DecisionInquiry
		if json.Unmarshal(ev.Data, &inq) == nil && inq.DecisionID != "" {
			out = append(out, inq)
		}
	}
	return out
}

// AskDecisionOwner continues the decision owner’s existing conversation.
func (s *Service) AskDecisionOwner(ctx context.Context, caseID, decisionID, targetSeat, question string) (DecisionInquiry, error) {
	return s.AskDecisionOwnerInSession(ctx, caseID, decisionID, targetSeat, "", question)
}

// AskDecisionOwnerInSession runs a pre-decision inquiry inside an isolated disposable scratch directory (NEVER "." or RepoRoot!),
// inherits prior conversation turns for `sessionID`, records all Delegate
// errors (escalating ErrConsultMutatedTree), and separates unverified `delegate_consult` opinions from `context_brief` summaries.
func (s *Service) AskDecisionOwnerInSession(ctx context.Context, caseID, decisionID, targetSeat, sessionID, question string) (DecisionInquiry, error) {
	q := strings.TrimSpace(question)
	if q == "" {
		return DecisionInquiry{}, fmt.Errorf("질문 내용을 입력하세요")
	}
	explicitSessProvided := strings.TrimSpace(sessionID) != ""
	sessID, err := normalizeSeatSessionID(sessionID)
	if err != nil {
		return DecisionInquiry{}, err
	}
	c, err := s.LoadCase(ctx, caseID)
	if err != nil {
		return DecisionInquiry{}, err
	}
	if err := s.checkZoneAllowedByTier(c.Zone); err != nil {
		return DecisionInquiry{}, err
	}
	dec, ok := c.Decisions[decisionID]
	if !ok {
		return DecisionInquiry{}, fmt.Errorf("decision %q not found in case %q", decisionID, caseID)
	}
	if dec.Resolved {
		return DecisionInquiry{}, fmt.Errorf("이미 처리된 결정입니다")
	}

	inqKey := caseID + "/" + decisionID
	s.inquiryMu.Lock()
	caseEvs, _ := s.store.ReadCase(ctx, caseID, 0)
	existing := ExtractDecisionInquiries(caseEvs)
	decCount := 0
	for _, prev := range existing {
		if prev.DecisionID == decisionID {
			decCount++
		}
	}
	if decCount+s.inflightInquiries[inqKey] >= MaxInquiriesPerDecision {
		s.inquiryMu.Unlock()
		return DecisionInquiry{}, fmt.Errorf("결정당 최대 질의 횟수(%d회)를 초과했습니다", MaxInquiriesPerDecision)
	}
	s.inflightInquiries[inqKey]++
	s.inquiryMu.Unlock()
	inflightReleased := false
	releaseInflightLocked := func() {
		if inflightReleased {
			return
		}
		inflightReleased = true
		s.inflightInquiries[inqKey]--
		if s.inflightInquiries[inqKey] <= 0 {
			delete(s.inflightInquiries, inqKey)
		}
	}
	defer func() {
		s.inquiryMu.Lock()
		releaseInflightLocked()
		s.inquiryMu.Unlock()
	}()

	seats, _ := s.ListSeats(ctx, c.Zone)
	assignees := ResolveDecisionAssignees(dec, seats, caseEvs)
	seatID := strings.TrimSpace(targetSeat)
	if seatID == "" && len(assignees) > 0 {
		seatID = assignees[0]
	}
	st, seatExists := seats[seatID]
	if !explicitSessProvided {
		inherited := ""
		for i := len(existing) - 1; i >= 0; i-- {
			prev := existing[i]
			if prev.DecisionID == decisionID && prev.TargetSeat == seatID && strings.TrimSpace(prev.SessionID) != "" {
				inherited = strings.TrimSpace(prev.SessionID)
				break
			}
		}
		if inherited == "" && strings.TrimSpace(c.AssignedSession) != "" && (c.AssignedSeat == "" || c.AssignedSeat == seatID) {
			inherited = strings.TrimSpace(c.AssignedSession)
		}
		if inherited == "" && seatExists && st.Zone == c.Zone {
			inherited = s.preferredCaseSession(ctx, c, st)
		}
		if inherited != "" {
			if norm, nErr := normalizeSeatSessionID(inherited); nErr == nil {
				sessID = norm
			}
		}
	}

	// Build strictly zone-safe context lines.
	var contextLines []string
	if seatExists && st.Zone == c.Zone && strings.TrimSpace(st.Instructions) != "" {
		contextLines = append(contextLines, strings.TrimSpace(st.Instructions))
	}
	contextLines = append(contextLines, fmt.Sprintf("케이스 목표: %s (단계: %s)", c.Goal, c.State))
	if !(c.Zone == zone.Open && dec.Kind == caseflow.KindDeclassify) {
		contextLines = append(contextLines, fmt.Sprintf("안건 요약: %s", dec.Headline))
		if dec.BlockingImpact != "" {
			contextLines = append(contextLines, fmt.Sprintf("보류 시 영향: %s", dec.BlockingImpact))
		}
		for _, evLine := range dec.TriedAndEvidence {
			contextLines = append(contextLines, "확인된 근거: "+evLine)
		}
		for _, opt := range dec.Options {
			contextLines = append(contextLines, fmt.Sprintf("선택지 [%s]: %s → 예상 결과: %s / 위험: %s",
				opt.OptionID, opt.Label, opt.ExpectedOutcome, opt.Risk))
		}
	}
	if seatExists && st.Zone == c.Zone {
		if sessCtx := strings.TrimSpace(s.BuildSeatSessionContext(st.Zone, st.SeatID, sessID)); sessCtx != "" {
			contextLines = append(contextLines, sessCtx)
		}
	}
	var priorDecTurns []string
	for _, prev := range existing {
		prevSess := strings.TrimSpace(prev.SessionID)
		if prevSess == "" {
			prevSess = "default"
		}
		if prev.DecisionID == decisionID && prev.TargetSeat == seatID && prevSess == sessID && prev.Source != "security_alert" {
			priorDecTurns = append(priorDecTurns, fmt.Sprintf("이전 질문: %s\n이전 답변: %s", prev.Question, prev.Answer))
		}
	}
	if len(priorDecTurns) > 0 {
		if len(priorDecTurns) > 5 {
			priorDecTurns = priorDecTurns[len(priorDecTurns)-5:]
		}
		contextLines = append(contextLines, strings.Join(priorDecTurns, "\n\n"))
	}

	inqID := newRandomInquiryID(decisionID)
	var answer, consultErrStr string
	source := "context_brief"
	recordedDelegate := "coordinator"

	// SECURITY INVARIANT:
	//   1. Only invoke a live DelegateAdapter when Seat Zone == Case Zone (never sending secure context to open models).
	//   2. Secure seats execute inside an isolated disposable read-only Git worktree of their assigned repository (`st.RepoID`),
	//      while open seats execute inside an empty non-repository scratch directory under nerv-runtime-<uid>.
	if seatExists && st.Zone == c.Zone && len(s.delegates) > 0 {
		if del, hasDel := s.delegates[st.Delegate]; hasDel {
			inqCellDir, repoLabel, cleanupCell, cellErr := s.preparePersistentSeatSessionWorkspace(ctx, st, sessID, inqID)
			if cellErr == nil {
				defer cleanupCell()
				stagedHostSess, syncBackHostSess := s.StageExistingHarnessSession(ctx, st, sessID, inqCellDir)
				appendingExistingSession := stagedHostSess || s.hasPersistedNativeConsultSession(st, sessID)
				briefText := strings.Join(contextLines, "\n")
				if repoLabel == "" {
					_ = os.WriteFile(filepath.Join(inqCellDir, "brief.txt"), []byte(briefText), 0o600)
				}
				prompt := q
				if appendingExistingSession {
					if !(c.Zone == zone.Open && dec.Kind == caseflow.KindDeclassify) && strings.TrimSpace(dec.Headline) != "" {
						prompt = fmt.Sprintf("[안건: %s]\n%s", dec.Headline, q)
					}
				} else if strings.TrimSpace(briefText) != "" {
					prompt = briefText + "\n\n" + q
				}
				onboardingForTurn, markOnboardingDelivered := s.nervOnboardingForTurn(st, sessID, false)
				if onboardingForTurn != "" {
					prompt = onboardingForTurn + "\n\n" + prompt
				}
				seatEP, epErr := s.resolveSeatEndpoint(st.Zone, st.EndpointProfile)
				var out port.RunOutput
				var cErr error
				if epErr != nil {
					cErr = epErr
				} else {
					out, cErr = del.Consult(ctx, port.ConsultRequest{
						StartDir:                    st.StartDir,
						RunID:                       inqID,
						SeatID:                      st.SeatID,
						SessionID:                   sessID,
						Workdir:                     inqCellDir,
						Zone:                        st.Zone,
						Prompt:                      prompt,
						Endpoint:                    seatEP,
						Model:                       st.Model,
						SkipTreeHashWhenOSSandboxed: repoLabel != "",
					})
				}
				if cErr != nil {
					consultErrStr = cErr.Error()
					if errors.Is(cErr, port.ErrConsultMutatedTree) {
						alertInq := DecisionInquiry{
							InquiryID:  inqID,
							CaseID:     caseID,
							DecisionID: decisionID,
							TargetSeat: seatID,
							SessionID:  sessID,
							Delegate:   st.Delegate,
							Question:   q,
							Answer:     "보안 경보: 읽기 전용 질의 중 작업 디렉터리 변조가 감지되어 응답을 폐기했습니다.",
							Source:     "security_alert",
							Error:      consultErrStr,
							AskedAt:    time.Now().Format(time.RFC3339),
						}
						if alertBytes, mErr := json.Marshal(alertInq); mErr == nil {
							s.inquiryMu.Lock()
							_, _ = s.store.AppendCase(ctx, caseID, ledger.Event{
								Type: ledger.DecisionInquired, CaseID: caseID, Zone: c.Zone,
								Actor: ledger.Actor{Kind: "coordinator", ID: "nerv"}, Data: alertBytes,
							})
							releaseInflightLocked()
							s.inquiryMu.Unlock()
						}
						return DecisionInquiry{}, fmt.Errorf("%w: %v", port.ErrConsultMutatedTree, cErr)
					}
				} else if strings.TrimSpace(out.Text) != "" {
					if syncBackHostSess != nil {
						syncBackHostSess()
					}
					markOnboardingDelivered()
					answer = strings.TrimSpace(out.Text)
					source = "delegate_consult"
					recordedDelegate = st.Delegate
				}
			}
		}
	}

	if answer == "" {
		var b strings.Builder
		if consultErrStr != "" {
			fmt.Fprintf(&b, "[코디네이터 원장 요약 - 에이전트 런타임 호출 실패] 담당 에이전트(%s) 관련 원장 기록 요약입니다.\n", seatID)
		} else {
			fmt.Fprintf(&b, "[코디네이터 원장 요약 - 에이전트 런타임 미호출] 담당 에이전트(%s) 관련 원장 기록 요약입니다.\n", seatID)
		}
		fmt.Fprintf(&b, "• 안건 및 영향: %s (%s)\n", dec.Headline, dec.BlockingImpact)
		if len(dec.TriedAndEvidence) > 0 {
			fmt.Fprintf(&b, "• 원장 검증 근거: %s\n", strings.Join(dec.TriedAndEvidence, " / "))
		}
		for _, opt := range dec.Options {
			if opt.OptionID == dec.Recommendation {
				fmt.Fprintf(&b, "• 등록된 권장 선택지(%s): 예상 결과 '%s', 잔여 위험 '%s'",
					opt.Label, opt.ExpectedOutcome, opt.Risk)
				break
			}
		}
		answer = b.String()
		source = "context_brief"
		recordedDelegate = "coordinator"
	}

	inq := DecisionInquiry{
		InquiryID:  inqID,
		CaseID:     caseID,
		DecisionID: decisionID,
		TargetSeat: seatID,
		SessionID:  sessID,
		Delegate:   recordedDelegate,
		Question:   q,
		Answer:     answer,
		Source:     source,
		Error:      consultErrStr,
		AskedAt:    time.Now().Format(time.RFC3339),
	}
	payload, err := json.Marshal(inq)
	if err != nil {
		return DecisionInquiry{}, err
	}
	s.inquiryMu.Lock()
	_, appendErr := s.store.AppendCase(ctx, caseID, ledger.Event{
		Type:   ledger.DecisionInquired,
		CaseID: caseID,
		Zone:   c.Zone,
		Actor:  ledger.Actor{Kind: "manager", ID: "web"},
		Data:   payload,
	})
	releaseInflightLocked()
	s.inquiryMu.Unlock()
	if appendErr != nil {
		return DecisionInquiry{}, appendErr
	}
	if seatExists && st.Zone == c.Zone {
		_ = s.appendSeatInquiryRecord(SeatInquiry{
			InquiryID: inq.InquiryID,
			SeatID:    st.SeatID,
			SessionID: sessID,
			Zone:      st.Zone,
			Delegate:  recordedDelegate,
			Question:  q,
			Answer:    answer,
			Source:    source,
			Error:     consultErrStr,
			AskedAt:   inq.AskedAt,
		})
	}
	return inq, nil
}

func newRandomInquiryID(decisionID string) string {
	var buf [4]byte
	if _, err := rand.Read(buf[:]); err == nil {
		return fmt.Sprintf("inq_%s_%s", decisionID, hex.EncodeToString(buf[:]))
	}
	return fmt.Sprintf("inq_%s_%x", decisionID, time.Now().UnixNano())
}
