package app

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"github.com/sayaya1090/nerv/internal/core/caseflow"
	"github.com/sayaya1090/nerv/internal/core/delivery"
	"github.com/sayaya1090/nerv/internal/core/ledger"
	"github.com/sayaya1090/nerv/internal/core/zone"
	"github.com/sayaya1090/nerv/internal/port"
)

var (
	ErrWaiveApprovalRequired = errors.New("waived milestone requires a target-bound, unconsumed approve_waive decision_id")
	ErrCrossZoneIDCollision  = errors.New("entity id already exists in a higher security zone")
	ErrReleaseAlreadyExists  = errors.New("release already exists")
	ErrReleaseFinalized      = errors.New("cannot mutate or re-deploy an already released or rolled_back release")
	ErrInvalidReleaseState   = errors.New("invalid release state transition")
)

// RecordFeedback stores an inbound customer or operational feedback signal in its Zone's global ledger.
// Raw intake NEVER trusts caller-supplied UntaintedVia tokens (preventing forged human_approval receipts).
func (s *Service) RecordFeedback(ctx context.Context, fb delivery.Feedback) error {
	if !fb.OriginZone.Valid() {
		if fb.Channel.IsExternal() {
			fb.OriginZone = zone.Open
		} else {
			fb.OriginZone = zone.Secure
		}
	}
	if fb.Channel.IsExternal() {
		fb.ExternalSourced = true
	}
	fb.UntaintedVia = ""
	if fb.CreatedAt == "" {
		fb.CreatedAt = time.Now().Format(time.RFC3339)
	}
	actorKind := "manager"
	if fb.Channel.IsExternal() {
		actorKind = "external"
	}
	b, err := json.Marshal(fb)
	if err != nil {
		return err
	}
	_, err = s.store.AppendGlobal(ctx, fb.OriginZone, ledger.Event{
		Type:  ledger.FeedbackRecorded,
		Zone:  fb.OriginZone,
		Actor: ledger.Actor{Kind: actorKind, ID: fb.Reporter},
		Data:  b,
	})
	return err
}

// ListFeedback returns all feedback items visible to readerZone.
func (s *Service) ListFeedback(ctx context.Context, readerZone zone.Zone) ([]delivery.Feedback, error) {
	zones := []zone.Zone{zone.Open}
	if readerZone == zone.Secure {
		zones = []zone.Zone{zone.Secure, zone.Open}
	}
	var out []delivery.Feedback
	for _, z := range zones {
		evs, err := s.store.ReadGlobal(ctx, readerZone, z, 0)
		if err != nil {
			return nil, err
		}
		for _, ev := range evs {
			if ev.Type == ledger.FeedbackRecorded {
				var fb delivery.Feedback
				if err := json.Unmarshal(ev.Data, &fb); err != nil {
					return nil, err
				}
				out = append(out, fb)
			}
		}
	}
	return out, nil
}

// OpenIssue creates a tracked Issue in the target Zone's global ledger, preventing open->secure ID collisions
// and keeping cross-zone `open` Issue -> `secure` Case bindings strictly out of `ledger/open/global.jsonl`.
func (s *Service) OpenIssue(ctx context.Context, iss delivery.Issue) error {
	if iss.Status == "" {
		iss.Status = delivery.IssueOpen
	}
	if iss.CreatedAt == "" {
		iss.CreatedAt = time.Now().Format(time.RFC3339)
	}
	iss.UntaintedVia = ""
	if err := delivery.ValidateIssue(iss); err != nil {
		return err
	}
	existing, err := s.ListIssues(ctx, zone.Secure)
	if err != nil {
		return err
	}
	if prev, exists := existing[iss.IssueID]; exists && prev.Zone != iss.Zone {
		return fmt.Errorf("%w: issue %s exists in zone %s", ErrCrossZoneIDCollision, iss.IssueID, prev.Zone)
	}
	toPersist, secCaseBind, err := s.prepareIssueForZonePersistence(ctx, iss)
	if err != nil {
		return err
	}
	b, err := json.Marshal(toPersist)
	if err != nil {
		return err
	}
	if _, err := s.store.AppendGlobal(ctx, toPersist.Zone, ledger.Event{
		Type:  ledger.IssueOpened,
		Zone:  toPersist.Zone,
		Actor: ledger.Actor{Kind: "manager", ID: "local"},
		Data:  b,
	}); err != nil {
		return err
	}
	if secCaseBind != "" {
		return s.saveSecureCrossZoneIssueBinding(iss.IssueID, secCaseBind)
	}
	if s.AutoProposeCasesEnabled() && strings.TrimSpace(iss.ActiveCaseID) == "" &&
		(iss.Status == delivery.IssueOpen || iss.Status == delivery.IssueTriaged) {
		s.autoProposeIssueIfEligible(ctx, iss.IssueID)
	}
	return nil
}

// UpdateIssue updates an existing Issue without crossing Zones or leaking `secure` Case IDs into `open` ledgers.
func (s *Service) UpdateIssue(ctx context.Context, iss delivery.Issue) error {
	return s.UpdateIssuesBatch(ctx, []delivery.Issue{iss})
}

// UpdateIssuesBatch validates and persists one or more Issues atomically per Zone in a single AppendGlobal call,
// storing any `open` Issue -> `secure` Case bindings exclusively in `secure` storage.
func (s *Service) UpdateIssuesBatch(ctx context.Context, batch []delivery.Issue) error {
	if len(batch) == 0 {
		return nil
	}
	existing, err := s.ListIssues(ctx, zone.Secure)
	if err != nil {
		return err
	}
	evsByZone := make(map[zone.Zone][]ledger.Event)
	secBindings := make(map[string]string)
	for _, iss := range batch {
		if err := delivery.ValidateIssue(iss); err != nil {
			return err
		}
		if prev, exists := existing[iss.IssueID]; exists && prev.Zone != iss.Zone {
			return fmt.Errorf("%w: issue %s belongs to zone %s", ErrCrossZoneIDCollision, iss.IssueID, prev.Zone)
		}
		toPersist, secCaseBind, pErr := s.prepareIssueForZonePersistence(ctx, iss)
		if pErr != nil {
			return pErr
		}
		if prev, exists := existing[iss.IssueID]; exists && equalPersistedIssue(prev, toPersist) {
			if iss.Zone == zone.Open && secCaseBind != "" {
				secBindings[iss.IssueID] = secCaseBind
			}
			continue
		}
		b, mErr := json.Marshal(toPersist)
		if mErr != nil {
			return mErr
		}
		evsByZone[toPersist.Zone] = append(evsByZone[toPersist.Zone], ledger.Event{
			Type:  ledger.IssueUpdated,
			Zone:  toPersist.Zone,
			Actor: ledger.Actor{Kind: "coordinator", ID: "nerv"},
			Data:  b,
		})
		if iss.Zone == zone.Open {
			secBindings[iss.IssueID] = secCaseBind
		}
	}
	for _, z := range []zone.Zone{zone.Secure, zone.Open} {
		if len(evsByZone[z]) == 0 {
			continue
		}
		if _, err := s.store.AppendGlobal(ctx, z, evsByZone[z]...); err != nil {
			return err
		}
	}
	for issID, caseID := range secBindings {
		if err := s.saveSecureCrossZoneIssueBinding(issID, caseID); err != nil {
			return err
		}
	}
	return nil
}

func (s *Service) prepareIssueForZonePersistence(ctx context.Context, iss delivery.Issue) (delivery.Issue, string, error) {
	cleanCase := strings.TrimSpace(iss.ActiveCaseID)
	if iss.Zone != zone.Open || cleanCase == "" {
		return iss, "", nil
	}
	c, err := s.LoadCase(ctx, cleanCase)
	if err != nil || c == nil {
		// Legacy or not-yet-visible case: strip non-open-verified ID from open ledger!
		return delivery.StripHiddenCaseLink(iss), "", nil
	}
	if c.Zone == zone.Open {
		return iss, "", nil
	}
	// Cross-zone binding (`open` Issue -> `secure` Case): NEVER write `secure` Case ID into `ledger/open/global.jsonl`!
	return delivery.StripHiddenCaseLink(iss), c.ID, nil
}

// ListIssues reconstructs all tracked Issues visible to readerZone, ensuring open events never overwrite secure entries
// and open-zone views NEVER see `secure` Case IDs or `secure` Release IDs.
func (s *Service) ListIssues(ctx context.Context, readerZone zone.Zone) (map[string]delivery.Issue, error) {
	return s.ListIssuesWithOpenCases(ctx, readerZone, nil)
}

type zoneIssueCache struct {
	lastSeq        int64
	rawIssues      map[string]delivery.Issue
	openReleaseIDs map[string]bool
}

func cloneIssue(iss delivery.Issue) delivery.Issue {
	iss.FeedbackIDs = slices.Clone(iss.FeedbackIDs)
	iss.ExternalPRRefs = slices.Clone(iss.ExternalPRRefs)
	iss.ExternalPRURLs = maps.Clone(iss.ExternalPRURLs)
	iss.Comments = slices.Clone(iss.Comments)
	iss.Tags.Labels = slices.Clone(iss.Tags.Labels)
	iss.Tags.Features = slices.Clone(iss.Tags.Features)
	iss.Tags.TargetRepos = slices.Clone(iss.Tags.TargetRepos)
	iss.Tags.ErrorCodes = slices.Clone(iss.Tags.ErrorCodes)
	iss.Tags.Attachments = slices.Clone(iss.Tags.Attachments)
	return iss
}

func equalPersistedIssue(a, b delivery.Issue) bool {
	return equalIssueEnvelope(a, b) &&
		a.IssueID == b.IssueID &&
		a.Zone == b.Zone &&
		a.Kind == b.Kind &&
		a.Severity == b.Severity &&
		a.ActiveCaseID == b.ActiveCaseID &&
		a.TargetReleaseID == b.TargetReleaseID &&
		a.UntaintedVia == b.UntaintedVia &&
		a.ResolutionKind == b.ResolutionKind &&
		a.ResolutionNote == b.ResolutionNote &&
		a.ClosedBySeat == b.ClosedBySeat &&
		a.CreatedAt == b.CreatedAt &&
		slices.Equal(a.FeedbackIDs, b.FeedbackIDs)
}

func (s *Service) syncZoneIssueCache(ctx context.Context, readerZone, targetZone zone.Zone) (map[string]delivery.Issue, map[string]bool, error) {
	s.issueCacheMu.Lock()
	defer s.issueCacheMu.Unlock()

	if s.issueCache == nil {
		s.issueCache = make(map[zone.Zone]*zoneIssueCache)
	}
	cache := s.issueCache[targetZone]
	if cache == nil {
		cache = &zoneIssueCache{
			rawIssues:      make(map[string]delivery.Issue),
			openReleaseIDs: make(map[string]bool),
		}
		s.issueCache[targetZone] = cache
	}
	evs, err := s.store.ReadGlobal(ctx, readerZone, targetZone, cache.lastSeq)
	if err != nil {
		return nil, nil, err
	}
	for _, ev := range evs {
		if ev.Seq > 0 && ev.Seq <= cache.lastSeq {
			continue
		}
		switch ev.Type {
		case ledger.IssueHandlingSet:
			var change issueHandlingChange
			if err := json.Unmarshal(ev.Data, &change); err != nil {
				return nil, nil, err
			}
			if iss, ok := cache.rawIssues[change.IssueID]; ok && iss.Zone == targetZone {
				iss.HandlingOverride = change.Handling
				cache.rawIssues[iss.IssueID] = iss
			}
		case ledger.IssueOpened, ledger.IssueUpdated:
			var iss delivery.Issue
			if err := json.Unmarshal(ev.Data, &iss); err != nil {
				return nil, nil, err
			}
			iss.HandlingOverride = cache.rawIssues[iss.IssueID].HandlingOverride
			cache.rawIssues[iss.IssueID] = iss
		case ledger.ReleasePlanned, ledger.ReleaseTestUpdated, ledger.ReleaseDeployed, ledger.ReleaseRolledBack:
			if targetZone == zone.Open {
				var rel delivery.Release
				if json.Unmarshal(ev.Data, &rel) == nil && rel.Zone == zone.Open && rel.ReleaseID != "" {
					cache.openReleaseIDs[rel.ReleaseID] = true
				}
			}
		}
		if ev.Seq > cache.lastSeq {
			cache.lastSeq = ev.Seq
		}
	}
	issuesOut := make(map[string]delivery.Issue, len(cache.rawIssues))
	for id, iss := range cache.rawIssues {
		issuesOut[id] = cloneIssue(iss)
	}
	var openRelOut map[string]bool
	if len(cache.openReleaseIDs) > 0 {
		openRelOut = maps.Clone(cache.openReleaseIDs)
	}
	return issuesOut, openRelOut, nil
}

// ListIssuesWithOpenCases reconstructs all tracked Issues visible to readerZone, reusing a precomputed
// `openCases` set when non-nil to avoid re-reading every Case ledger during multi-panel BFF queries.
func (s *Service) ListIssuesWithOpenCases(ctx context.Context, readerZone zone.Zone, openCases map[string]bool) (map[string]delivery.Issue, error) {
	zones := []zone.Zone{zone.Open}
	if readerZone == zone.Secure {
		// Read Open first, then Secure, and guard against cross-zone overwrite!
		zones = []zone.Zone{zone.Open, zone.Secure}
	}
	rawIssues := make(map[string]delivery.Issue)
	openReleaseIDs := make(map[string]bool)
	for _, z := range zones {
		zIssues, zOpenRels, err := s.syncZoneIssueCache(ctx, readerZone, z)
		if err != nil {
			return nil, err
		}
		for id, iss := range zIssues {
			if prev, exists := rawIssues[id]; exists && prev.Zone == zone.Secure && z == zone.Open {
				continue
			}
			rawIssues[id] = iss
		}
		for relID := range zOpenRels {
			openReleaseIDs[relID] = true
		}
	}
	if readerZone == zone.Open {
		if openCases == nil {
			openCases = s.openZoneCaseIDSet(ctx)
		}
		return delivery.ProjectIssuesForZone(rawIssues, zone.Open, openCases, openReleaseIDs, nil), nil
	}
	secBindings, err := s.readSecureCrossZoneIssueBindings()
	if err != nil {
		return nil, err
	}
	return delivery.ProjectIssuesForZone(rawIssues, zone.Secure, nil, nil, secBindings), nil
}

func (s *Service) openZoneCaseIDSet(ctx context.Context) map[string]bool {
	out := make(map[string]bool)
	ids, err := s.store.ListCases(ctx)
	if err != nil {
		return out
	}
	for _, cid := range ids {
		if c, lErr := s.LoadCase(ctx, cid); lErr == nil && c != nil && c.Zone == zone.Open {
			out[c.ID] = true
		}
	}
	return out
}

func (s *Service) saveSecureCrossZoneIssueBinding(issueID, secureCaseID string) error {
	s.inquiryMu.Lock()
	defer s.inquiryMu.Unlock()

	cleanIss := strings.TrimSpace(issueID)
	cleanCase := strings.TrimSpace(secureCaseID)
	if cleanIss == "" {
		return nil
	}
	if s.stateRoot == "" {
		if cleanCase == "" {
			delete(s.memSecureIssueCases, cleanIss)
		} else {
			s.memSecureIssueCases[cleanIss] = cleanCase
		}
		return nil
	}
	dir := filepath.Join(s.stateRoot, "ledger", "secure")
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return err
	}
	target := filepath.Join(dir, "cross-zone-issue-cases.json")
	return withExclusiveFileLock(target+".lock", func() error {
		cur := make(map[string]string)
		raw, rErr := os.ReadFile(target)
		if rErr != nil && !errors.Is(rErr, os.ErrNotExist) {
			return fmt.Errorf("read %s: %w", target, rErr)
		}
		if rErr == nil && len(strings.TrimSpace(string(raw))) > 0 {
			if uErr := json.Unmarshal(raw, &cur); uErr != nil {
				return fmt.Errorf("parse %s: %w", target, uErr)
			}
		}
		if cleanCase == "" {
			delete(cur, cleanIss)
		} else {
			cur[cleanIss] = cleanCase
		}
		b, err := json.Marshal(cur)
		if err != nil {
			return err
		}
		tf, err := os.CreateTemp(dir, "cross-zone-issue-cases-*.tmp")
		if err != nil {
			return err
		}
		tmpPath := tf.Name()
		cleanupTmp := true
		defer func() {
			if cleanupTmp {
				_ = os.Remove(tmpPath)
			}
		}()
		if err := tf.Chmod(0o600); err != nil {
			_ = tf.Close()
			return err
		}
		if _, err := tf.Write(b); err != nil {
			_ = tf.Close()
			return err
		}
		if err := tf.Sync(); err != nil {
			_ = tf.Close()
			return err
		}
		if err := tf.Close(); err != nil {
			return err
		}
		if err := os.Rename(tmpPath, target); err != nil {
			return err
		}
		cleanupTmp = false
		return nil
	})
}

func (s *Service) readSecureCrossZoneIssueBindings() (map[string]string, error) {
	s.inquiryMu.Lock()
	defer s.inquiryMu.Unlock()

	out := make(map[string]string)
	if s.stateRoot == "" {
		for k, v := range s.memSecureIssueCases {
			out[k] = v
		}
		return out, nil
	}
	dir := filepath.Join(s.stateRoot, "ledger", "secure")
	target := filepath.Join(dir, "cross-zone-issue-cases.json")
	if _, statErr := os.Stat(target); errors.Is(statErr, os.ErrNotExist) {
		return out, nil
	}
	err := withExclusiveFileLock(target+".lock", func() error {
		raw, rErr := os.ReadFile(target)
		if rErr != nil {
			if errors.Is(rErr, os.ErrNotExist) {
				return nil
			}
			return fmt.Errorf("read %s: %w", target, rErr)
		}
		if len(strings.TrimSpace(string(raw))) > 0 {
			if uErr := json.Unmarshal(raw, &out); uErr != nil {
				return fmt.Errorf("parse %s: %w", target, uErr)
			}
		}
		return nil
	})
	if err != nil {
		return nil, err
	}
	return out, nil
}

// PlanRelease records a new Release plan & test schedule atomically via CAS and publishes its initial Markdown deliverable to Artifact Hub.
var (
	ErrVerificationCaseNotReleasable    = errors.New("verification case cannot be included in release included_cases")
	ErrVerificationMilestoneScopeDenied = errors.New("verification case may only update its own bound release milestone")
)

func (s *Service) validateIncludedCasesNotVerification(ctx context.Context, caseIDs []string) error {
	for _, rawID := range caseIDs {
		cid := strings.TrimSpace(rawID)
		if cid == "" {
			continue
		}
		c, err := s.LoadCase(ctx, cid)
		if err != nil || c == nil {
			continue
		}
		if c.VerificationTarget != nil {
			return fmt.Errorf("%w: %s (target=%s:%s)", ErrVerificationCaseNotReleasable, cid, c.VerificationTarget.ReleaseID, c.VerificationTarget.MilestoneID)
		}
		if c.RemoteHandoff != nil {
			return fmt.Errorf("%w: %s (remote_handoff=%s:%s)", ErrVerificationCaseNotReleasable, cid, c.RemoteHandoff.Node, c.RemoteHandoff.HandoffID)
		}
	}
	return nil
}

func (s *Service) PlanRelease(ctx context.Context, rel delivery.Release) (string, error) {
	if len(rel.StageRollouts) > 0 || len(rel.DeploymentReceipts) > 0 || rel.Deployment.RollbackSHA != "" || rel.Deployment.Rollout != nil || rel.State == delivery.ReleaseDeploying || rel.State == delivery.ReleaseRollingBack || rel.State == delivery.ReleaseDeployFailed || rel.State == delivery.ReleaseRollbackFailed {
		return "", errors.New("deployment operations are created by the release executor")
	}
	if rel.State == "" {
		rel.State = delivery.ReleasePlanning
	}
	rawBranch := strings.TrimSpace(rel.ReleaseBranch)
	switch {
	case strings.EqualFold(rawBranch, "none"), strings.EqualFold(rawBranch, "direct"), strings.EqualFold(rawBranch, "off"):
		rel.ReleaseBranch = ""
	case rawBranch == "", strings.EqualFold(rawBranch, "auto"):
		rel.ReleaseBranch = delivery.DefaultReleaseBranch(rel.Version, rel.ReleaseID)
	default:
		rel.ReleaseBranch = delivery.NormalizeReleaseBranch(rawBranch)
	}
	rel.BaseBranch = delivery.NormalizeReleaseBranch(rel.BaseBranch)
	if rel.BaseBranch == "" {
		if defBr := strings.TrimSpace(s.ResolveDefaultBranchForRepo(rel.TargetRepoID)); defBr != "" {
			rel.BaseBranch = delivery.NormalizeReleaseBranch(defBr)
		}
		if rel.BaseBranch == "" {
			rel.BaseBranch = "main"
		}
	}
	rel.PinnedPRs = delivery.NormalizePinnedReleasePRs(rel.PinnedPRs)
	rel.Deployment.Candidates = delivery.NormalizeReleaseCandidates(rel.Deployment.Candidates)
	if strings.TrimSpace(rel.Deployment.CandidateSHA) == "" && len(rel.Deployment.Candidates) > 0 {
		rel.Deployment.CandidateSHA = rel.Deployment.Candidates[0].CommitSHA
	}
	if err := s.validateReleaseWorkspace(ctx, rel); err != nil {
		return "", err
	}
	if err := s.validateIncludedCasesNotVerification(ctx, rel.IncludedCases); err != nil {
		return "", err
	}
	if err := delivery.ValidateRelease(rel); err != nil {
		return "", err
	}
	if err := s.checkZoneAllowedByTier(rel.Zone); err != nil {
		return "", err
	}

	s.releaseMu.Lock()
	defer s.releaseMu.Unlock()

	for casAttempt := 0; casAttempt < 3; casAttempt++ {
		snap, err := s.loadConsistentDeliverySnapshot(ctx)
		if err != nil {
			return "", err
		}
		if prev, exists := snap.releases[rel.ReleaseID]; exists {
			if prev.Zone != rel.Zone {
				return "", fmt.Errorf("%w: release %s exists in zone %s", ErrCrossZoneIDCollision, rel.ReleaseID, prev.Zone)
			}
			// If a prior PlanRelease wrote ReleasePlanned to the ledger and failed while publishing the initial
			// Hub deliverable, allow retrying the missing deliverable publish while preserving `prev` untouched!
			if s.artifacts != nil && prev.State == delivery.ReleasePlanning && prev.Version == rel.Version && prev.Title == rel.Title {
				uri := "releases/" + prev.ReleaseID
				if _, found, lErr := s.artifacts.Lookup(ctx, prev.Zone, uri); lErr == nil && !found {
					return s.publishReleaseDeliverable(ctx, prev)
				}
			}
			return "", fmt.Errorf("%w: %s (state=%s)", ErrReleaseAlreadyExists, rel.ReleaseID, prev.State)
		}
		b, err := json.Marshal(rel)
		if err != nil {
			return "", err
		}
		expectedSeq := snap.seqByZone[rel.Zone]
		appErr := s.appendGlobalIfSeq(ctx, rel.Zone, expectedSeq, ledger.Event{
			Type:  ledger.ReleasePlanned,
			Zone:  rel.Zone,
			Actor: ledger.Actor{Kind: "manager", ID: "local"},
			Data:  b,
		})
		if errors.Is(appErr, port.ErrLedgerSeqConflict) && casAttempt < 2 {
			continue
		}
		if appErr != nil {
			return "", appErr
		}
		if rb := rel.EffectiveReleaseBranch(); rb != "" {
			_ = s.ensureRemoteReleaseBranch(ctx, "", rel.TargetRepoID, rb, rel.EffectiveBaseBranch())
		}
		return s.publishReleaseDeliverable(ctx, rel)
	}
	return "", port.ErrLedgerSeqConflict
}

// ReleasePlanPatch specifies editable fields for an existing non-finalized Release plan.
type ReleasePlanPatch struct {
	expectedDeployment *delivery.DeploymentPlan
	TestPlanReview     *delivery.TestPlanReview
	TestSchedule       []delivery.TestMilestone
	Version            *string
	Title              *string
	ReleaseBranch      *string
	BaseBranch         *string
	FreezeDate         *string
	ReleaseDate        *string
	CandidateSHA       *string
	Candidates         []delivery.ReleaseCandidateTarget
	HasCandidates      bool
	RollbackRef        *string
	Connector          *string
	RequiredWorkflows  []string
	HasWorkflows       bool
	IncludedCases      []string
	HasCases           bool
	IncludedIssues     []string
	HasIssues          bool
	PinnedPRs          []delivery.PinnedReleasePR
	HasPinnedPRs       bool
	DeployCaseID       *string
	ResetFromStage     string
	ResetReason        string
}

// UpdateReleasePlan updates mutable fields (version, title, schedule dates, included cases/issues,
// candidate SHA, rollback ref, CI settings) of an existing non-finalized Release atomically via CAS.
func (s *Service) UpdateReleasePlan(ctx context.Context, releaseID string, patch ReleasePlanPatch) (delivery.Release, error) {
	cleanID := strings.TrimSpace(releaseID)
	if cleanID == "" {
		return delivery.Release{}, errors.New("release_id is required")
	}
	s.releaseMu.Lock()
	defer s.releaseMu.Unlock()

	for casAttempt := 0; casAttempt < 3; casAttempt++ {
		snap, err := s.loadConsistentDeliverySnapshot(ctx)
		if err != nil {
			return delivery.Release{}, err
		}
		cur, ok := snap.releases[cleanID]
		if !ok {
			return delivery.Release{}, fmt.Errorf("release %q not found", cleanID)
		}
		if err := s.checkZoneAllowedByTier(cur.Zone); err != nil {
			return delivery.Release{}, err
		}
		if !cur.State.CanUpdateMilestones() {
			return delivery.Release{}, fmt.Errorf("%w: release %s is already %s", ErrReleaseFinalized, cleanID, cur.State)
		}
		if expected := patch.expectedDeployment; expected != nil && (expected.CandidateSHA != cur.Deployment.CandidateSHA || expected.Connector != cur.Deployment.Connector) {
			return delivery.Release{}, errors.New("release candidate changed concurrently; retry merge reconciliation")
		}
		resetFromStage := strings.TrimSpace(patch.ResetFromStage)
		var resetStages map[string]bool
		preservedMilestones := map[string]delivery.TestMilestone{}
		origCandidateSHA := strings.TrimSpace(cur.Deployment.CandidateSHA)
		shaChanged := patch.CandidateSHA != nil && strings.TrimSpace(*patch.CandidateSHA) != origCandidateSHA
		candidatesChanged := patch.HasCandidates && !slices.Equal(
			delivery.NormalizeReleaseCandidates(patch.Candidates),
			delivery.NormalizeReleaseCandidates(cur.Deployment.Candidates),
		)
		if resetFromStage != "" {
			resetIdx := slices.Index(cur.TargetIDs, resetFromStage)
			if resetIdx < 0 {
				return delivery.Release{}, fmt.Errorf("reset_from_stage %q not found in release stages", resetFromStage)
			}
			if resetIdx > 0 {
				if shaChanged || candidatesChanged {
					return delivery.Release{}, errors.New("cannot preserve upstream stage pass state when candidate_sha changes; reset from the first stage")
				}
				resetStages = make(map[string]bool, len(cur.TargetIDs)-resetIdx)
				for _, sid := range cur.TargetIDs[resetIdx:] {
					resetStages[sid] = true
				}
				for _, m := range cur.TestSchedule {
					if m.StageID != "" && !resetStages[m.StageID] {
						preservedMilestones[m.MilestoneID] = m
					}
				}
			}
		}
		if patch.Version != nil {
			if v := strings.TrimSpace(*patch.Version); v != "" {
				cur.Version = v
			}
		}
		if patch.Title != nil {
			if t := strings.TrimSpace(*patch.Title); t != "" {
				cur.Title = t
			}
		}
		if patch.ReleaseBranch != nil {
			rawBranch := strings.TrimSpace(*patch.ReleaseBranch)
			switch {
			case rawBranch == "", strings.EqualFold(rawBranch, "none"), strings.EqualFold(rawBranch, "direct"), strings.EqualFold(rawBranch, "off"):
				cur.ReleaseBranch = ""
			case strings.EqualFold(rawBranch, "auto"):
				cur.ReleaseBranch = delivery.DefaultReleaseBranch(cur.Version, cur.ReleaseID)
			default:
				cur.ReleaseBranch = delivery.NormalizeReleaseBranch(rawBranch)
			}
		}
		if patch.BaseBranch != nil {
			cur.BaseBranch = delivery.NormalizeReleaseBranch(*patch.BaseBranch)
		}
		if patch.ReleaseDate != nil {
			if d := strings.TrimSpace(*patch.ReleaseDate); d != "" {
				cur.ReleaseDate = d
				for i := range cur.TestSchedule {
					if cur.TestSchedule[i].Status == delivery.MilestonePending {
						cur.TestSchedule[i].PlannedDate = d
					}
				}
			}
		}
		if patch.FreezeDate != nil {
			if d := strings.TrimSpace(*patch.FreezeDate); d != "" {
				cur.FreezeDate = d
			}
		}
		if patch.TestPlanReview != nil {
			if len(patch.TestSchedule) == 0 {
				return delivery.Release{}, errors.New("reviewed test schedule is empty")
			}
			for _, m := range patch.TestSchedule {
				if m.Workflow != "" || m.Trigger != "" || m.VerifiedSHA != "" || m.WaiveDecisionID != "" || m.Status != delivery.MilestonePending || len(m.Evidence) != 0 {
					return delivery.Release{}, errors.New("replacement test steps must be pending")
				}
			}
			cur.TestSchedule = slices.Clone(patch.TestSchedule)
			cur.TestPlanReview = patch.TestPlanReview
		}
		if patch.TestPlanReview != nil && patch.CandidateSHA == nil {
			patch.CandidateSHA = &cur.Deployment.CandidateSHA
		}
		if patch.CandidateSHA != nil {
			next := strings.TrimSpace(*patch.CandidateSHA)
			if (next != cur.Deployment.CandidateSHA || patch.TestPlanReview != nil) && cur.ProjectID != "" {
				cur.Deployment.CandidateSHA = next
				cur.TestSchedule = slices.DeleteFunc(cur.TestSchedule, func(m delivery.TestMilestone) bool { return m.Workflow != "" && m.VerifyWith == "" })
				if err := s.ResolveReleaseDefaultsFromProject(ctx, cur.ProjectID, &cur, cur.FreezeDate, cur.ReleaseDate); err != nil {
					return delivery.Release{}, err
				}
			}
			cur.Deployment.CandidateSHA = next
		}
		if patch.HasCandidates {
			cur.Deployment.Candidates = delivery.NormalizeReleaseCandidates(patch.Candidates)
			if patch.CandidateSHA == nil && len(cur.Deployment.Candidates) > 0 && strings.TrimSpace(cur.Deployment.CandidateSHA) == "" {
				cur.Deployment.CandidateSHA = cur.Deployment.Candidates[0].CommitSHA
			}
		}
		if patch.RollbackRef != nil {
			if rb := strings.TrimSpace(*patch.RollbackRef); rb != "" {
				cur.Deployment.RollbackRef = rb
			}
		}
		if cur.TestPlanReview != nil && patch.TestPlanReview == nil {
			if patch.CandidateSHA != nil {
				cur.TestPlanReview.CandidateSHA = cur.Deployment.CandidateSHA
			}
			if patch.RollbackRef != nil {
				cur.TestPlanReview.Baseline = cur.Deployment.RollbackRef
			}
		}
		if patch.Connector != nil {
			if *patch.Connector != cur.Deployment.Connector && slices.ContainsFunc(cur.TestSchedule, func(m delivery.TestMilestone) bool { return m.Workflow != "" }) {
				return delivery.Release{}, errors.New("CI connector is bound to automatic release tests")
			}
			cur.Deployment.Connector = strings.TrimSpace(*patch.Connector)
		}
		if patch.HasWorkflows {
			cur.Deployment.RequiredWorkflows = slices.Clone(patch.RequiredWorkflows)
			for _, m := range cur.TestSchedule {
				if m.Workflow != "" && !slices.Contains(cur.Deployment.RequiredWorkflows, m.Workflow) {
					cur.Deployment.RequiredWorkflows = append(cur.Deployment.RequiredWorkflows, m.Workflow)
				}
			}
		}
		if patch.HasCases {
			if err := s.validateIncludedCasesNotVerification(ctx, patch.IncludedCases); err != nil {
				return delivery.Release{}, err
			}
			cur.IncludedCases = slices.Clone(patch.IncludedCases)
			if len(cur.IncludedCases) > 0 && strings.TrimSpace(cur.Deployment.DeployCaseID) == "" {
				cur.Deployment.DeployCaseID = cur.IncludedCases[0]
			}
		}
		if patch.HasIssues {
			cur.IncludedIssue = slices.Clone(patch.IncludedIssues)
		}
		if patch.HasPinnedPRs {
			cur.PinnedPRs = delivery.NormalizePinnedReleasePRs(patch.PinnedPRs)
		}
		if patch.DeployCaseID != nil {
			cur.Deployment.DeployCaseID = strings.TrimSpace(*patch.DeployCaseID)
		}
		// Any plan modification resets stage deployment states, test dispatches, verification milestones,
		// and prior deploy approval. When reset_from_stage is specified for a downstream stage (e.g.,
		// deploy-script/workflow fix unrelated to upstream stages), preserve upstream stages and reset
		// only from reset_from_stage onward.
		cur.Deployment.Rollout = nil
		cur.Deployment.RollbackSHA = ""
		cur.Deployment.DeployDecisionID = ""
		cur.PostDeploy = nil
		if len(resetStages) == 0 {
			cur.State = delivery.ReleasePlanning
			cur.StageStates = nil
			cur.StageRollouts = nil
			cur.StageDeployedSHA = nil
			cur.TestDispatches = nil
			for i := range cur.TestSchedule {
				// In multi-repo candidate updates, preserve repo-scoped milestones whose bound
				// target repo SHA and artifact did not change; invalidate everything else.
				if patch.HasCandidates &&
					len(cur.Deployment.Candidates) > 0 &&
					cur.TestSchedule[i].Status == delivery.MilestonePassed &&
					strings.TrimSpace(cur.TestSchedule[i].TargetRepo) != "" {
					if ok, _ := cur.MilestoneVerificationMatchesCandidate(cur.TestSchedule[i]); ok {
						continue
					}
				}
				cur.TestSchedule[i].Status = delivery.MilestonePending
				cur.TestSchedule[i].Evidence = nil
				cur.TestSchedule[i].VerifiedSHA = ""
				cur.TestSchedule[i].VerifiedRepo = ""
				cur.TestSchedule[i].VerifiedEnvironment = ""
				cur.TestSchedule[i].VerifiedArtifactID = ""
				cur.TestSchedule[i].VerifiedArtifactDigest = ""
				cur.TestSchedule[i].CompletedAt = ""
				cur.TestSchedule[i].ArtifactURI = ""
				cur.TestSchedule[i].WaiveDecisionID = ""
				for j := range cur.TestSchedule[i].Checklist {
					cur.TestSchedule[i].Checklist[j].Checked = false
					cur.TestSchedule[i].Checklist[j].CheckedBy = ""
					cur.TestSchedule[i].Checklist[j].CheckedAt = ""
				}
				if strings.TrimSpace(cur.ReleaseDate) != "" {
					cur.TestSchedule[i].PlannedDate = cur.ReleaseDate
				}
			}
		} else {
			cur.State = delivery.ReleaseTesting
			for sid := range resetStages {
				delete(cur.StageStates, sid)
				delete(cur.StageDeployedSHA, sid)
			}
			if len(cur.StageRollouts) > 0 {
				kept := cur.StageRollouts[:0]
				for _, sr := range cur.StageRollouts {
					if !resetStages[sr.StageID] {
						kept = append(kept, sr)
					}
				}
				cur.StageRollouts = kept
			}
			resetReason := strings.TrimSpace(patch.ResetReason)
			reasonRecorded := false
			for i := range cur.TestSchedule {
				m := cur.TestSchedule[i]
				if m.StageID != "" && !resetStages[m.StageID] {
					if prev, ok := preservedMilestones[m.MilestoneID]; ok {
						cur.TestSchedule[i] = prev
					}
					continue
				}
				if m.Workflow != "" && cur.TestDispatches != nil {
					delete(cur.TestDispatches, delivery.TestDispatchKey(m.StageID, m.Workflow))
					delete(cur.TestDispatches, m.Workflow)
				}
				cur.TestSchedule[i].Status = delivery.MilestonePending
				cur.TestSchedule[i].Evidence = nil
				cur.TestSchedule[i].VerifiedSHA = ""
				cur.TestSchedule[i].CompletedAt = ""
				cur.TestSchedule[i].ArtifactURI = ""
				cur.TestSchedule[i].WaiveDecisionID = ""
				for j := range cur.TestSchedule[i].Checklist {
					cur.TestSchedule[i].Checklist[j].Checked = false
					cur.TestSchedule[i].Checklist[j].CheckedBy = ""
					cur.TestSchedule[i].Checklist[j].CheckedAt = ""
				}
				if strings.TrimSpace(cur.ReleaseDate) != "" {
					cur.TestSchedule[i].PlannedDate = cur.ReleaseDate
				}
				if resetReason != "" && !reasonRecorded && m.StageID == resetFromStage {
					cur.TestSchedule[i].Comments = append(cur.TestSchedule[i].Comments, delivery.MilestoneComment{
						ID:        fmt.Sprintf("cmt-reset-%d", time.Now().UTC().UnixNano()),
						Author:    "manager",
						Text:      fmt.Sprintf("[%s 부터 부분 재검증] %s", resetFromStage, resetReason),
						CreatedAt: time.Now().UTC().Format(time.RFC3339),
					})
					reasonRecorded = true
				}
			}
		}
		if err := s.validateReleaseWorkspace(ctx, cur); err != nil {
			return delivery.Release{}, err
		}
		if err := delivery.ValidateRelease(cur); err != nil {
			return delivery.Release{}, err
		}
		b, err := json.Marshal(cur)
		if err != nil {
			return delivery.Release{}, err
		}
		expectedSeq := snap.seqByZone[cur.Zone]
		appErr := s.appendGlobalIfSeq(ctx, cur.Zone, expectedSeq, ledger.Event{
			Type:  ledger.ReleasePlanned,
			Zone:  cur.Zone,
			Actor: ledger.Actor{Kind: "manager", ID: "local"},
			Data:  b,
		})
		if errors.Is(appErr, port.ErrLedgerSeqConflict) && casAttempt < 2 {
			continue
		}
		if appErr != nil {
			return delivery.Release{}, appErr
		}
		_, _ = s.publishReleaseDeliverable(ctx, cur)
		if shaChanged && strings.TrimSpace(cur.Deployment.CandidateSHA) != "" {
			_, _ = s.CleanupObsoleteReleaseFailureTriageCases(ctx, cur.ReleaseID, releaseCandidateBinding(cur))
		}
		return cur, nil
	}
	return delivery.Release{}, port.ErrLedgerSeqConflict
}

func (s *Service) updateExistingReleaseDeploymentCAS(ctx context.Context, releaseID string, mut func(*delivery.Release) error) (delivery.Release, error) {
	s.releaseMu.Lock()
	defer s.releaseMu.Unlock()

	for casAttempt := 0; casAttempt < 3; casAttempt++ {
		snap, err := s.loadReleaseGlobalSnapshot(ctx)
		if err != nil {
			return delivery.Release{}, err
		}
		cur, exists := snap.releases[releaseID]
		if !exists {
			return delivery.Release{}, fmt.Errorf("release %q does not exist", releaseID)
		}
		if !cur.State.CanUpdateMilestones() {
			return delivery.Release{}, fmt.Errorf("%w: %s is %s", ErrReleaseFinalized, releaseID, cur.State)
		}
		if err := mut(&cur); err != nil {
			return delivery.Release{}, err
		}
		b, err := json.Marshal(cur)
		if err != nil {
			return delivery.Release{}, err
		}
		expectedSeq := snap.seqByZone[cur.Zone]
		appErr := s.appendGlobalIfSeq(ctx, cur.Zone, expectedSeq, ledger.Event{
			Type:  ledger.ReleasePlanned,
			Zone:  cur.Zone,
			Actor: ledger.Actor{Kind: "manager", ID: "local"},
			Data:  b,
		})
		if errors.Is(appErr, port.ErrLedgerSeqConflict) && casAttempt < 2 {
			continue
		}
		if appErr != nil {
			return delivery.Release{}, appErr
		}
		_, _ = s.publishReleaseDeliverable(ctx, cur)
		return cur, nil
	}
	return delivery.Release{}, port.ErrLedgerSeqConflict
}

// UpdateReleaseMilestone updates a test milestone status/evidence on a non-finalized Release,
// enforcing resolved approve_waive decisions when status == waived, and publishes version N+1!
func (s *Service) UpdateReleaseMilestone(
	ctx context.Context,
	releaseID, milestoneID string,
	status delivery.MilestoneStatus,
	artifactURI, waiveDecisionID, actorID string,
	evidence ...delivery.TestEvidence,
) (delivery.Release, string, error) {
	return s.UpdateReleaseMilestoneWithMeta(ctx, releaseID, milestoneID, status, artifactURI, waiveDecisionID, actorID, nil, evidence...)
}

// UpdateReleaseMilestoneWithMeta atomically validates and applies both metadata (labels, comments,
// attachments, due date, owner, checklist) and status/evidence changes in a single ledger CAS write.
func (s *Service) UpdateReleaseMilestoneWithMeta(
	ctx context.Context,
	releaseID, milestoneID string,
	status delivery.MilestoneStatus,
	artifactURI, waiveDecisionID, actorID string,
	meta *MilestoneMetaPatch,
	evidence ...delivery.TestEvidence,
) (delivery.Release, string, error) {
	if !status.Valid() {
		return delivery.Release{}, "", fmt.Errorf("invalid milestone status %q", status)
	}
	for _, e := range evidence {
		if strings.TrimSpace(e.Name) == "" || strings.TrimSpace(e.Value) == "" || (e.URL != "" && delivery.SanitizeExternalHTTPURL(e.URL) == "") {
			return delivery.Release{}, "", errors.New("test evidence requires a name, value and valid optional HTTP URL")
		}
	}
	if strings.TrimSpace(actorID) == "" {
		actorID = "local"
	}
	s.releaseMu.Lock()
	defer s.releaseMu.Unlock()

	for casAttempt := 0; casAttempt < 3; casAttempt++ {
		var (
			snap    consistentDeliverySnapshot
			snapErr error
		)
		if status == delivery.MilestoneWaived {
			snap, snapErr = s.loadConsistentDeliverySnapshot(ctx)
		} else {
			snap, snapErr = s.loadReleaseGlobalSnapshot(ctx)
		}
		if snapErr != nil {
			return delivery.Release{}, "", snapErr
		}
		rel, ok := snap.releases[releaseID]
		if !ok {
			return delivery.Release{}, "", fmt.Errorf("release %q not found", releaseID)
		}
		if !rel.State.CanUpdateMilestones() {
			return delivery.Release{}, "", fmt.Errorf("%w: %s is %s", ErrReleaseFinalized, releaseID, rel.State)
		}
		expectedSeq := snap.seqByZone[rel.Zone]
		if status == delivery.MilestoneWaived {
			expectedRef := releaseID + ":" + milestoneID
			vd, exists := snap.resolved[waiveDecisionID]
			if waiveDecisionID == "" || !exists ||
				vd.Kind != string(caseflow.KindMilestoneWaive) ||
				vd.RefID != expectedRef ||
				vd.SelectedOption != "approve_waive" ||
				(vd.ConsumedByEntity != "" && vd.ConsumedByEntity != expectedRef) {
				return delivery.Release{}, "", fmt.Errorf("%w: decision_id=%q target=%s", ErrWaiveApprovalRequired, waiveDecisionID, expectedRef)
			}
		}

		found := false
		linkedVerificationCaseID := ""
		for i := range rel.TestSchedule {
			if rel.TestSchedule[i].MilestoneID == milestoneID {
				if rel.TestSchedule[i].StageID != "" && rel.StageBlockedByUpstream(rel.TestSchedule[i].StageID) {
					return delivery.Release{}, "", fmt.Errorf("%w: 선행 스테이지가 배포 완료되기 전에는 %s 스테이지 마일스톤을 변경할 수 없습니다", ErrInvalidReleaseState, rel.TestSchedule[i].StageID)
				}
				if rel.TestSchedule[i].Workflow != "" {
					return delivery.Release{}, "", errors.New("automatic test status is supplied by candidate CI")
				}
				if len(evidence) > 0 && rel.TestSchedule[i].Status != status {
					return delivery.Release{}, "", errors.New("test status changed; refresh before recording evidence")
				}
				if meta != nil {
					metaActor := strings.TrimSpace(actorID)
					if metaActor == "" {
						metaActor = "local"
					}
					if err := applyMilestoneMetaPatch(&rel, &rel.TestSchedule[i], *meta, metaActor, time.Now().UTC().Format(time.RFC3339), false); err != nil {
						return delivery.Release{}, "", err
					}
				}
				rel.TestSchedule[i].Status = status
				if evidence != nil {
					rel.TestSchedule[i].Evidence = append(rel.TestSchedule[i].Evidence, evidence...)
				}
				if status == delivery.MilestoneWaived {
					rel.TestSchedule[i].WaiveDecisionID = waiveDecisionID
				} else {
					rel.TestSchedule[i].WaiveDecisionID = ""
				}
				if artifactURI != "" {
					rel.TestSchedule[i].ArtifactURI = artifactURI
				}
				if status == delivery.MilestonePassed {
					if exp, hasExp := rel.ExpectedCandidateForMilestone(rel.TestSchedule[i]); hasExp {
						rel.TestSchedule[i].VerifiedSHA = exp.CommitSHA
						rel.TestSchedule[i].VerifiedRepo = exp.Repo
						rel.TestSchedule[i].VerifiedArtifactID = exp.ArtifactID
						rel.TestSchedule[i].VerifiedArtifactDigest = exp.ArtifactDigest
					}
					verEnv := strings.TrimSpace(rel.TestSchedule[i].Environment)
					if verEnv == "" && strings.TrimSpace(rel.TestSchedule[i].StageID) != "" {
						if proj, hasProj := s.GetProject(rel.TestSchedule[i].StageID, rel.Zone); hasProj && proj.DefaultEnvironment != "" {
							verEnv = string(proj.DefaultEnvironment)
						}
					}
					if verEnv == "" {
						verEnv = string(rel.Deployment.Environment)
					}
					rel.TestSchedule[i].VerifiedEnvironment = verEnv
				} else {
					rel.TestSchedule[i].VerifiedSHA = ""
					rel.TestSchedule[i].VerifiedRepo = ""
					rel.TestSchedule[i].VerifiedEnvironment = ""
					rel.TestSchedule[i].VerifiedArtifactID = ""
					rel.TestSchedule[i].VerifiedArtifactDigest = ""
				}
				if status == delivery.MilestonePassed || status == delivery.MilestoneWaived {
					rel.TestSchedule[i].CompletedAt = time.Now().Format(time.RFC3339)
				} else {
					rel.TestSchedule[i].CompletedAt = ""
				}
				linkedVerificationCaseID = strings.TrimSpace(rel.TestSchedule[i].VerificationCaseID)
				found = true
				break
			}
		}
		if !found {
			return delivery.Release{}, "", fmt.Errorf("milestone %q not found in release %s", milestoneID, releaseID)
		}
		rel.State = delivery.ReleaseTesting
		b, err := json.Marshal(rel)
		if err != nil {
			return delivery.Release{}, "", err
		}
		appErr := s.appendGlobalIfSeq(ctx, rel.Zone, expectedSeq, ledger.Event{
			Type:  ledger.ReleaseTestUpdated,
			Zone:  rel.Zone,
			Actor: ledger.Actor{Kind: "manager", ID: actorID},
			Data:  b,
		})
		if errors.Is(appErr, port.ErrLedgerSeqConflict) && casAttempt < 2 {
			continue
		}
		if appErr != nil {
			return delivery.Release{}, "", appErr
		}
		uri, err := s.publishReleaseDeliverable(ctx, rel)
		if err == nil && status == delivery.MilestonePassed && linkedVerificationCaseID != "" {
			if vc, vErr := s.LoadCase(ctx, linkedVerificationCaseID); vErr == nil && vc != nil && vc.VerificationTarget != nil {
				_, _ = s.persistCaseArchive(vc, true)
			}
		}
		return rel, uri, err
	}
	return delivery.Release{}, "", port.ErrLedgerSeqConflict
}

// UpdateReleaseMilestoneOwner sets or clears the free-text assignee (person or seat) on a milestone.
func (s *Service) UpdateReleaseMilestoneOwner(ctx context.Context, releaseID, milestoneID, ownerSeat, actorID string) (delivery.Release, error) {
	if strings.TrimSpace(actorID) == "" {
		actorID = "local"
	}
	s.releaseMu.Lock()
	defer s.releaseMu.Unlock()

	for casAttempt := 0; casAttempt < 3; casAttempt++ {
		snap, err := s.loadReleaseGlobalSnapshot(ctx)
		if err != nil {
			return delivery.Release{}, err
		}
		rel, ok := snap.releases[releaseID]
		if !ok {
			return delivery.Release{}, fmt.Errorf("release %q not found", releaseID)
		}
		if !rel.State.CanUpdateMilestones() {
			return delivery.Release{}, fmt.Errorf("%w: %s is %s", ErrReleaseFinalized, releaseID, rel.State)
		}
		found := false
		for i := range rel.TestSchedule {
			if rel.TestSchedule[i].MilestoneID == milestoneID {
				rel.TestSchedule[i].OwnerSeat = strings.TrimSpace(ownerSeat)
				found = true
				break
			}
		}
		if !found {
			return delivery.Release{}, fmt.Errorf("milestone %q not found in release %s", milestoneID, releaseID)
		}
		b, err := json.Marshal(rel)
		if err != nil {
			return delivery.Release{}, err
		}
		appErr := s.appendGlobalIfSeq(ctx, rel.Zone, snap.seqByZone[rel.Zone], ledger.Event{
			Type:  ledger.ReleaseTestUpdated,
			Zone:  rel.Zone,
			Actor: ledger.Actor{Kind: "manager", ID: actorID},
			Data:  b,
		})
		if errors.Is(appErr, port.ErrLedgerSeqConflict) && casAttempt < 2 {
			continue
		}
		if appErr != nil {
			return delivery.Release{}, appErr
		}
		_, _ = s.publishReleaseDeliverable(ctx, rel)
		return rel, nil
	}
	return delivery.Release{}, port.ErrLedgerSeqConflict
}

// MilestoneMetaPatch carries Trello-style metadata updates that apply to both manual and CI-auto gates.
type MilestoneMetaPatch struct {
	StageID     *string
	OwnerSeat   *string
	DueDate     *string
	Labels      *[]string
	AddComment  string
	Attachments *[]delivery.MilestoneAttachment
	Checklist   *[]delivery.ChecklistItem
}

func applyMilestoneMetaPatch(rel *delivery.Release, m *delivery.TestMilestone, patch MilestoneMetaPatch, actorID, now string, autoAdvancePending bool) error {
	if patch.StageID != nil {
		if strings.TrimSpace(m.Workflow) != "" {
			return errors.New("cannot change stage_id on CI-auto milestone")
		}
		cleanStage := strings.TrimSpace(*patch.StageID)
		if cleanStage != "" && rel != nil {
			allowed := rel.ProjectID == cleanStage || slices.Contains(rel.TargetIDs, cleanStage)
			if !allowed {
				return fmt.Errorf("stage %q is not included in release %s", cleanStage, rel.ReleaseID)
			}
		}
		m.StageID = cleanStage
	}
	if patch.OwnerSeat != nil {
		m.OwnerSeat = strings.TrimSpace(*patch.OwnerSeat)
	}
	if patch.DueDate != nil {
		m.DueDate = strings.TrimSpace(*patch.DueDate)
	}
	if patch.Labels != nil {
		seen := make(map[string]bool, len(*patch.Labels))
		clean := make([]string, 0, len(*patch.Labels))
		for _, raw := range *patch.Labels {
			lbl := strings.TrimSpace(raw)
			if lbl != "" && !seen[lbl] {
				seen[lbl] = true
				clean = append(clean, lbl)
			}
		}
		m.Labels = clean
	}
	if txt := strings.TrimSpace(patch.AddComment); txt != "" {
		m.Comments = append(m.Comments, delivery.MilestoneComment{
			ID:        fmt.Sprintf("cmt-%d", len(m.Comments)+1),
			Author:    actorID,
			Text:      txt,
			CreatedAt: now,
		})
	}
	if patch.Attachments != nil {
		cleanAtt := make([]delivery.MilestoneAttachment, 0, len(*patch.Attachments))
		for idx, att := range *patch.Attachments {
			rawURL := strings.TrimSpace(att.URL)
			u := delivery.SanitizeExternalHTTPURL(rawURL)
			if u == "" && strings.HasPrefix(rawURL, "/api/releases/") && strings.Contains(rawURL, "/attachments/") && !strings.Contains(rawURL, "..") {
				u = rawURL
			}
			if u == "" {
				return errors.New("attachment requires a valid http(s) URL or uploaded file path")
			}
			title := strings.TrimSpace(att.Title)
			if title == "" {
				title = u
			}
			id := strings.TrimSpace(att.ID)
			if id == "" {
				id = fmt.Sprintf("att-%d", idx+1)
			}
			addedBy := strings.TrimSpace(att.AddedBy)
			if addedBy == "" {
				addedBy = actorID
			}
			addedAt := strings.TrimSpace(att.AddedAt)
			if addedAt == "" {
				addedAt = now
			}
			cleanAtt = append(cleanAtt, delivery.MilestoneAttachment{
				ID: id, Title: title, URL: u, AddedBy: addedBy, AddedAt: addedAt,
			})
		}
		m.Attachments = cleanAtt
	}
	if patch.Checklist != nil {
		prevByID := make(map[string]delivery.ChecklistItem, len(m.Checklist))
		for _, prev := range m.Checklist {
			prevByID[prev.ID] = prev
		}
		cleaned := make([]delivery.ChecklistItem, 0, len(*patch.Checklist))
		anyChecked := false
		for idx, it := range *patch.Checklist {
			lbl := strings.TrimSpace(it.Label)
			if lbl == "" {
				continue
			}
			id := strings.TrimSpace(it.ID)
			if id == "" {
				id = fmt.Sprintf("chk-%d", idx+1)
			}
			item := delivery.ChecklistItem{ID: id, Label: lbl, Checked: it.Checked}
			if it.Checked {
				anyChecked = true
				if prev, existed := prevByID[id]; existed && prev.Checked {
					item.CheckedBy = prev.CheckedBy
					item.CheckedAt = prev.CheckedAt
				} else {
					item.CheckedBy = actorID
					item.CheckedAt = now
				}
			}
			cleaned = append(cleaned, item)
		}
		m.Checklist = cleaned
		if autoAdvancePending && m.Workflow == "" && anyChecked && (m.Status == "" || m.Status == delivery.MilestonePending) {
			m.Status = delivery.MilestoneRunning
		}
	}
	return nil
}

// UpdateReleaseMilestoneMeta updates non-status metadata (labels, comments, attachments, due date,
// owner, checklist) on either manual or CI-automated verification gates without mutating CI status.
func (s *Service) UpdateReleaseMilestoneMeta(ctx context.Context, releaseID, milestoneID string, patch MilestoneMetaPatch, actorID string) (delivery.Release, error) {
	if strings.TrimSpace(actorID) == "" {
		actorID = "local"
	}
	s.releaseMu.Lock()
	defer s.releaseMu.Unlock()

	for casAttempt := 0; casAttempt < 3; casAttempt++ {
		snap, err := s.loadReleaseGlobalSnapshot(ctx)
		if err != nil {
			return delivery.Release{}, err
		}
		rel, ok := snap.releases[releaseID]
		if !ok {
			return delivery.Release{}, fmt.Errorf("release %q not found", releaseID)
		}
		if !rel.State.CanUpdateMilestones() {
			return delivery.Release{}, fmt.Errorf("%w: %s is %s", ErrReleaseFinalized, releaseID, rel.State)
		}
		found := false
		now := time.Now().UTC().Format(time.RFC3339)
		for i := range rel.TestSchedule {
			if rel.TestSchedule[i].MilestoneID != milestoneID {
				continue
			}
			prevStatus := rel.TestSchedule[i].Status
			if err := applyMilestoneMetaPatch(&rel, &rel.TestSchedule[i], patch, actorID, now, true); err != nil {
				return delivery.Release{}, err
			}
			if prevStatus == delivery.MilestonePending && rel.TestSchedule[i].Status == delivery.MilestoneRunning {
				rel.State = delivery.ReleaseTesting
			}
			found = true
			break
		}
		if !found {
			return delivery.Release{}, fmt.Errorf("milestone %q not found in release %s", milestoneID, releaseID)
		}
		b, err := json.Marshal(rel)
		if err != nil {
			return delivery.Release{}, err
		}
		appErr := s.appendGlobalIfSeq(ctx, rel.Zone, snap.seqByZone[rel.Zone], ledger.Event{
			Type:  ledger.ReleaseTestUpdated,
			Zone:  rel.Zone,
			Actor: ledger.Actor{Kind: "manager", ID: actorID},
			Data:  b,
		})
		if errors.Is(appErr, port.ErrLedgerSeqConflict) && casAttempt < 2 {
			continue
		}
		if appErr != nil {
			return delivery.Release{}, appErr
		}
		_, _ = s.publishReleaseDeliverable(ctx, rel)
		return rel, nil
	}
	return delivery.Release{}, port.ErrLedgerSeqConflict
}

// UpdateReleaseMilestoneChecklist updates checklist items on a milestone.
// Checking any item while a manual milestone is pending automatically moves it to running;
// manual pass/fail remains flexible (B-mode).
func (s *Service) UpdateReleaseMilestoneChecklist(ctx context.Context, releaseID, milestoneID string, items []delivery.ChecklistItem, actorID string) (delivery.Release, error) {
	return s.UpdateReleaseMilestoneMeta(ctx, releaseID, milestoneID, MilestoneMetaPatch{Checklist: &items}, actorID)
}

// RequestDeployApproval queues a target-bound `deploy_approve` DecisionItem (`ref_id == releaseID`,
// `target_sha256 == rel.Deployment.CandidateSHA`) required to unlock production deployment for releaseID.
func (s *Service) RequestDeployApproval(ctx context.Context, caseID, decisionID, releaseID string) error {
	return s.RequestDeployApprovalWithCandidate(ctx, caseID, decisionID, releaseID, "")
}

// RequestDeployApprovalWithCandidate pins both `releaseID` and `candidateSHA` onto a `deploy_approve` DecisionItem
// stored on the secure global ledger (independent of any Case) so post-approval candidate swaps are blocked fail-closed.
func (s *Service) RequestDeployApprovalWithCandidate(ctx context.Context, _ string, decisionID, releaseID, candidateSHA string) error {
	snap, err := s.loadReleaseGlobalSnapshot(ctx)
	if err != nil {
		return err
	}
	rel, exists := snap.releases[releaseID]
	if !exists {
		return fmt.Errorf("release %q does not exist", releaseID)
	}
	if !rel.State.CanUpdateMilestones() {
		return fmt.Errorf("%w: %s is %s", ErrReleaseFinalized, releaseID, rel.State)
	}
	if !strings.HasPrefix(decisionID, "dec_") {
		decisionID = "dec_" + decisionID
	}
	if snap.consumedDeploy[decisionID] {
		return errors.New("deploy approval was already consumed; request a fresh decision")
	}
	pinnedSHA := strings.TrimSpace(candidateSHA)
	effectiveRel := rel
	if pinnedSHA != "" && len(effectiveRel.Deployment.Candidates) == 0 {
		effectiveRel.Deployment.CandidateSHA = pinnedSHA
	}
	pinnedBinding := effectiveRel.Deployment.CandidateBindingHash()
	if pinnedBinding == "" {
		pinnedBinding = pinnedSHA
	}
	if pinnedSHA == "" {
		pinnedSHA = strings.TrimSpace(rel.Deployment.CandidateSHA)
	}
	if rel.Deployment.Environment == delivery.EnvProduction && pinnedBinding == "" {
		return fmt.Errorf("%w: release %q requires candidate_sha before requesting production deploy approval", delivery.ErrCandidateSHARequired, releaseID)
	}
	// Block deploy approval requests when passed milestones belong to a stale candidate,
	// or when a multi-repo candidate snapshot has unverified milestones.
	for _, m := range effectiveRel.TestSchedule {
		if m.Status == delivery.MilestonePassed {
			if ok, reason := effectiveRel.MilestoneVerificationMatchesCandidate(m); !ok {
				return fmt.Errorf("%w: %s", delivery.ErrReleaseNotReady, reason)
			}
			continue
		}
		if len(effectiveRel.Deployment.Candidates) > 0 && m.Status != delivery.MilestoneWaived {
			return fmt.Errorf("%w: 후보 검증 미완료로 배포 승인을 요청할 수 없습니다: %s (%s)", delivery.ErrReleaseNotReady, m.Title, m.Status)
		}
	}
	needPlanUpdate := false
	if pinnedSHA != "" && len(rel.Deployment.Candidates) == 0 && rel.Deployment.CandidateSHA != pinnedSHA {
		needPlanUpdate = true
	}
	if rel.Deployment.DeployDecisionID != decisionID {
		needPlanUpdate = true
	}
	if needPlanUpdate {
		if _, err := s.updateExistingReleaseDeploymentCAS(ctx, releaseID, func(cur *delivery.Release) error {
			if len(cur.Deployment.Candidates) == 0 && pinnedSHA != cur.Deployment.CandidateSHA && (cur.ProjectID != "" || cur.TestPlanReview != nil) {
				return errors.New("update candidate in release plan before requesting approval")
			}
			if len(cur.Deployment.Candidates) == 0 && pinnedSHA != "" {
				cur.Deployment.CandidateSHA = pinnedSHA
			}
			cur.Deployment.DeployDecisionID = decisionID
			return nil
		}); err != nil {
			return err
		}
	}
	evLines := []string{fmt.Sprintf("target_release: %s", releaseID)}
	if pinnedBinding != "" {
		label := "candidate_sha"
		if strings.HasPrefix(pinnedBinding, "cand:") {
			label = "candidate_binding"
		}
		evLines = append(evLines, label+": "+pinnedBinding)
	}
	var targets []caseflow.ApprovalCandidate
	for _, c := range effectiveRel.Deployment.Candidates {
		targets = append(targets, caseflow.ApprovalCandidate{Repo: c.Repo, CommitSHA: c.CommitSHA})
		line := fmt.Sprintf("candidate_target: %s@%s", c.Repo, c.CommitSHA)
		if c.ArtifactID != "" {
			line += " (artifact=" + c.ArtifactID + ")"
		}
		evLines = append(evLines, line)
	}
	dec := caseflow.DecisionItem{
		DecisionID:       decisionID,
		Zone:             zone.Secure,
		RefID:            releaseID,
		TargetSHA256:     pinnedBinding,
		CandidateTargets: targets,
		CaseID:           "",
		Kind:             caseflow.KindDeployApprove,
		RiskTier:         caseflow.DefaultRiskTier(caseflow.KindDeployApprove),
		BlockingCase:     false,
		Headline:         fmt.Sprintf("릴리즈 %s 운영(production) 배포 승인 요청", releaseID),
		BlockingImpact:   "승인 전까지 운영 배포 잠금 유지",
		TriedAndEvidence: evLines,
		Options: []caseflow.DecisionOption{
			{OptionID: "approve_deploy", Label: "(권장) 운영 배포 승인", ExpectedOutcome: "배포 잠금 해제 (고정 후보 SHA 1회 유효)", Risk: "운영 트래픽 반영"},
			{OptionID: "reject_deploy", Label: "배포 보류/거절", ExpectedOutcome: "배포 차단 유지", Risk: "출시 일정 연기"},
		},
		ApproveOptions: []string{"approve_deploy"},
		SystemActions:  []string{"defer"},
		Recommendation: "approve_deploy",
	}
	b, err := json.Marshal(dec)
	if err != nil {
		return err
	}
	_, err = s.store.AppendGlobal(ctx, zone.Secure, ledger.Event{
		Type:  ledger.DecisionRequested,
		Zone:  zone.Secure,
		Actor: ledger.Actor{Kind: "coordinator", ID: "nerv"},
		Data:  b,
	})
	return err
}

// RequestMilestoneWaive queues a target-bound `milestone_waive` DecisionItem (`ref_id == releaseID:milestoneID`)
// on the secure global ledger (independent of any Case) required before a milestone can be marked `waived`.
func (s *Service) RequestMilestoneWaive(ctx context.Context, _ string, decisionID, releaseID, milestoneID, reason string) error {
	rels, err := s.ListReleases(ctx, zone.Secure)
	if err != nil {
		return err
	}
	rel, exists := rels[releaseID]
	if !exists {
		return fmt.Errorf("release %q does not exist", releaseID)
	}
	if !rel.State.CanUpdateMilestones() {
		return fmt.Errorf("%w: %s is %s", ErrReleaseFinalized, releaseID, rel.State)
	}
	msFound := false
	for _, ms := range rel.TestSchedule {
		if ms.MilestoneID == milestoneID {
			msFound = true
			break
		}
	}
	if !msFound {
		return fmt.Errorf("milestone %q does not exist in release %q", milestoneID, releaseID)
	}
	if !strings.HasPrefix(decisionID, "dec_") {
		decisionID = "dec_" + decisionID
	}
	targetRef := releaseID + ":" + milestoneID
	dec := caseflow.DecisionItem{
		DecisionID:       decisionID,
		Zone:             zone.Secure,
		RefID:            targetRef,
		CaseID:           "",
		Kind:             caseflow.KindMilestoneWaive,
		RiskTier:         caseflow.DefaultRiskTier(caseflow.KindMilestoneWaive),
		BlockingCase:     false,
		Headline:         fmt.Sprintf("릴리즈 %s 테스트 관문 %s 면제(waive) 승인 요청", releaseID, milestoneID),
		BlockingImpact:   "승인 전까지 waived 처리 및 배포 진행 불가",
		TriedAndEvidence: []string{fmt.Sprintf("target: %s, 사유: %s", targetRef, reason)},
		Options: []caseflow.DecisionOption{
			{OptionID: "approve_waive", Label: "해당 마일스톤 1회 면제 승인", ExpectedOutcome: "관문 예외 통과", Risk: "미검증 경로 잔존 위험"},
			{OptionID: "reject_waive", Label: "면제 거절 (정식 테스트 수행 강제)", ExpectedOutcome: "차단 유지", Risk: "일정 지연"},
		},
		ApproveOptions: []string{"approve_waive"},
		SystemActions:  []string{"defer"},
		Recommendation: "reject_waive",
	}
	b, err := json.Marshal(dec)
	if err != nil {
		return err
	}
	_, err = s.store.AppendGlobal(ctx, zone.Secure, ledger.Event{
		Type:  ledger.DecisionRequested,
		Zone:  zone.Secure,
		Actor: ledger.Actor{Kind: "coordinator", ID: "nerv"},
		Data:  b,
	})
	return err
}
