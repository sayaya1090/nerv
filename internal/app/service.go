package app

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"github.com/sayaya1090/nerv/internal/core/archetype"
	"github.com/sayaya1090/nerv/internal/core/capability"
	"github.com/sayaya1090/nerv/internal/core/caseflow"
	"github.com/sayaya1090/nerv/internal/core/delivery"
	"github.com/sayaya1090/nerv/internal/core/ledger"
	"github.com/sayaya1090/nerv/internal/core/workspace"
	"github.com/sayaya1090/nerv/internal/core/zone"
	"github.com/sayaya1090/nerv/internal/port"
	"maps"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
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
	managedCodex        atomic.Pointer[port.ManagedCodex]
	projectSettingsLock sync.Locker
	saveProjectSettings ProjectSettingsSave
	dependencies        dependencyCache
	packageExecution    func(zone.Zone, string, port.PackageOperation) bool

	capabilities *capability.Registry
	featureNode  string

	completionLocks  sync.Map // fingerprint -> in-flight assessment barrier
	casePRPublishing sync.Map // case ID -> active PR writer
	seatMemoryMu     sync.Mutex
	peerRuntimeState
	archiveRegistryState
	caseRuntimeState
	securityAndCacheState
	connectorState
	releaseState
	seatRuntimeState

	store                     port.LedgerStore
	stateRoot                 string
	homeDir                   string
	instanceID                string
	cfgMu                     sync.RWMutex
	deploymentTier            string
	declass                   port.Declassifier
	repository                port.RepositoryPorts
	sessionStores             map[string]port.SessionCatalog
	workdirFS                 port.WorkdirFS
	cells                     port.CellProvider
	consultCells              port.CellProvider
	runners                   port.RunnerExecutor
	artifacts                 port.ArtifactStore
	dossiers                  port.DossierStore
	delegates                 map[string]port.DelegateAdapter
	judges                    map[zone.Zone]port.JudgmentProvider
	vaults                    map[string]VaultConfig
	repos                     map[string]string
	repoModuleBoundaries      map[string][]string
	orgOptPolicy              OrgOptimizationPolicy
	workspaces                map[string]workspace.Workspace
	projects                  map[string]delivery.Project
	endpoints                 []zone.EndpointProfile
	scheduler                 *Scheduler
	runnerAllow               map[string]bool
	persistedTier             string
	endpointAuthAvailable     func(zone.EndpointProfile) bool
	autoMergeConflictResolver func(ctx context.Context, releaseID string, pr delivery.ReleasePRStatus) ConflictResolvingPR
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
		archiveRegistryState:  newArchiveRegistryState(),
		caseRuntimeState:      newCaseRuntimeState(),
		securityAndCacheState: newSecurityAndCacheState(),
		store:                 store,
		instanceID:            "svc_" + hex.EncodeToString(idBuf[:]),
		declass:               declass,
		runnerAllow:           DefaultRunnerAllowlist(),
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

// WithSessionStores binds trusted native storage adapters at startup.
func (s *Service) WithSessionStores(stores map[string]port.SessionCatalog) *Service {
	s.sessionStores = maps.Clone(stores)
	return s
}

// WithRepositoryPorts installs the host's repository capabilities before service use.
func (s *Service) WithRepositoryPorts(ports port.RepositoryPorts) *Service {
	s.repository = ports
	return s
}

// WithWorkdirFS supplies checkout inspection for non-default start directories.
func (s *Service) WithWorkdirFS(fs port.WorkdirFS) *Service {
	s.workdirFS = fs
	return s
}

func (s *Service) resolveStartDir(root, relative string) (string, error) {
	return port.ResolveStartDir(s.workdirFS, root, relative)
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
	clean := zone.NormalizeDeploymentTier(tier)
	if !clean.ForbidsOpenZone() {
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
	s.connectorRevision++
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
	return zone.NormalizeDeploymentTier(tier).Rank()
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
	if tier.ForbidsOpenZone() && z == zone.Open {
		return fmt.Errorf("%w (%s)", ErrTierForbidsOpenZone, tier)
	}
	return nil
}

func (s *Service) resolveSeatEndpoint(seatZone zone.Zone, epName string) (*zone.EndpointProfile, error) {
	eps := s.endpointsSnapshot()
	if eps == nil || strings.TrimSpace(epName) == "" {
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
		if !eps[i].OpenSubscription() && zone.ValidateSeatBinding(z, eps[i]) == nil {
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
