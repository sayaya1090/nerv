package app

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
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

// DeployRelease verifies state eligibility and full CheckReadiness (including target-bound, unconsumed
// deploy_approve decision for production) and atomically emits release.deployed via CAS (`AppendGlobalIfSeq`),
// while allowing idempotent Hub deliverable repair if a previous Hub write failed after ledger commit.
func (s *Service) DeployRelease(ctx context.Context, releaseID, candidateSHA string) (delivery.Release, error) {
	return s.deployReleaseByActor(ctx, releaseID, candidateSHA, "", "", ledger.Actor{Kind: "manager", ID: "local"})
}

// DeployReleaseStage deploys a specific stage (or the next eligible upstream-ready stage)
// of a multi-stage Release, enforcing upstream_targets completion order before downstream promotion.
func (s *Service) DeployReleaseStage(ctx context.Context, releaseID, candidateSHA, stageID string) (delivery.Release, error) {
	return s.DeployReleaseStageByActor(ctx, releaseID, candidateSHA, stageID, ledger.Actor{Kind: "manager", ID: "local"})
}

// DeployReleaseStageByActor deploys a specific stage while recording the authenticated actor
// in both the ledger event and the immutable DeploymentReceipt.
func (s *Service) DeployReleaseStageByActor(ctx context.Context, releaseID, candidateSHA, stageID string, actor ledger.Actor) (delivery.Release, error) {
	rel, err := s.deployReleaseByActor(ctx, releaseID, candidateSHA, "", strings.TrimSpace(stageID), actor)
	if err == nil && rel.State.CanDeploy() && (rel.ProjectID != "" || len(rel.TargetIDs) > 0) {
		// Trigger dispatch tests for any downstream stages newly unblocked by this stage's completion.
		_ = s.StartReleaseTests(ctx, rel.ReleaseID, false)
	}
	return rel, err
}

// AutoPromoteNonProdStages automatically deploys any non-production (dev/staging) stages
// whose upstream stages are released and whose stage-scoped verification gates have all passed.
// Production stages are never auto-promoted and always require explicit operator deployment.
func (s *Service) AutoPromoteNonProdStages(ctx context.Context, releaseID string, ciReport *delivery.ReleaseCIReport) (delivery.Release, []string, error) {
	var promoted []string
	var lastRel delivery.Release
	for pass := 0; pass < 16; pass++ {
		rels, err := s.ListReleases(ctx, zone.Secure)
		if err != nil {
			return lastRel, promoted, err
		}
		rel, ok := rels[releaseID]
		if !ok || !rel.State.CanDeploy() || s.GetReleaseArchive(rel.ReleaseID, zone.Secure, rel.Zone).Archived {
			return rel, promoted, nil
		}
		lastRel = rel
		stages := rel.TargetIDs
		if len(stages) == 0 && strings.TrimSpace(rel.ProjectID) != "" {
			stages = []string{strings.TrimSpace(rel.ProjectID)}
		}
		if len(stages) == 0 {
			return rel, promoted, nil
		}
		if ciReport != nil {
			rel.ProjectCIMilestones(ciReport)
		} else if slices.ContainsFunc(rel.TestSchedule, func(m delivery.TestMilestone) bool { return m.Workflow != "" }) {
			if rep, ciErr := s.InspectCommitCI(ctx, rel, rel.Deployment.CandidateSHA, rel.Zone); ciErr == nil && rep != nil {
				rel.ProjectCIMilestones(rep)
			}
		}
		issues, _ := s.ListIssues(ctx, zone.Secure)
		resolved, _ := s.AllResolvedDecisions(ctx)
		var prRep *delivery.ReleasePRReport
		prChecked := false
		nextStage := ""
		for _, stID := range stages {
			if rel.StageStates != nil && rel.StageStates[stID] == delivery.ReleaseReleased {
				continue
			}
			stageEnv := rel.Deployment.Environment
			var ups []string
			if proj, hasProj := s.GetProject(stID, rel.Zone); hasProj {
				if proj.DefaultEnvironment != "" {
					stageEnv = proj.DefaultEnvironment
				}
				ups = proj.UpstreamTargets
			}
			if stageEnv == delivery.EnvProduction {
				continue
			}
			if len(ups) == 0 && rel.StageUpstreams != nil {
				ups = rel.StageUpstreams[stID]
			}
			upBlocked := false
			for _, up := range ups {
				if slices.Contains(stages, up) && (rel.StageStates == nil || rel.StageStates[up] != delivery.ReleaseReleased) {
					upBlocked = true
					break
				}
			}
			if upBlocked {
				continue
			}
			rep := rel.CheckStageReadiness(stID, stageEnv, issues, resolved)
			if !rep.Ready {
				continue
			}
			if !prChecked {
				prRep = s.InspectReleasePRs(ctx, rel)
				prChecked = true
			}
			if prRep != nil {
				delivery.ApplyPRReadinessBlockers(&rep, prRep)
			}
			if !rep.Ready {
				continue
			}
			nextStage = stID
			break
		}
		if nextStage == "" {
			if updatedRel, autoReq := s.autoRequestProductionDeployApproval(ctx, lastRel, ciReport); autoReq {
				lastRel = updatedRel
				s.notifyRuntimeChange(lastRel.Zone)
			}
			_, _ = s.AutoRequestReleaseFailureTriage(ctx, lastRel.ReleaseID, ciReport)
			return lastRel, promoted, nil
		}
		updated, err := s.DeployReleaseStage(ctx, releaseID, rel.Deployment.CandidateSHA, nextStage)
		if err != nil {
			return lastRel, promoted, err
		}
		lastRel = updated
		promoted = append(promoted, nextStage)
		ciReport = nil
	}
	if updatedRel, autoReq := s.autoRequestProductionDeployApproval(ctx, lastRel, ciReport); autoReq {
		lastRel = updatedRel
		s.notifyRuntimeChange(lastRel.Zone)
	}
	_, _ = s.AutoRequestReleaseFailureTriage(ctx, lastRel.ReleaseID, ciReport)
	return lastRel, promoted, nil
}

// autoRequestProductionDeployApproval checks whether any unreleased production stage on rel
// has all upstream stages released and all stage-scoped verification milestones and PR gates
// satisfied. When ready and no deploy_approve decision has been issued for the current
// (release_id, candidate_binding) pair yet, it automatically queues a deploy_approve card in /inbox.
func (s *Service) autoRequestProductionDeployApproval(ctx context.Context, rel delivery.Release, ciReport *delivery.ReleaseCIReport) (delivery.Release, bool) {
	if !rel.State.CanDeploy() || rel.Zone != zone.Secure || s.GetReleaseArchive(rel.ReleaseID, zone.Secure, rel.Zone).Archived {
		return rel, false
	}
	stages := rel.TargetIDs
	if len(stages) == 0 && strings.TrimSpace(rel.ProjectID) != "" {
		stages = []string{strings.TrimSpace(rel.ProjectID)}
	}
	if len(stages) == 0 {
		return rel, false
	}
	candBinding := strings.TrimSpace(rel.Deployment.CandidateBindingHash())
	if candBinding == "" {
		candBinding = strings.TrimSpace(rel.Deployment.CandidateSHA)
	}
	if candBinding == "" {
		return rel, false
	}

	checkRel := rel
	if ciReport != nil {
		checkRel.ProjectCIMilestones(ciReport)
	} else if slices.ContainsFunc(checkRel.TestSchedule, func(m delivery.TestMilestone) bool { return m.Workflow != "" }) {
		if rep, ciErr := s.InspectCommitCI(ctx, checkRel, checkRel.Deployment.CandidateSHA, checkRel.Zone); ciErr == nil && rep != nil {
			checkRel.ProjectCIMilestones(rep)
		}
	}

	issues, _ := s.ListIssues(ctx, zone.Secure)
	resolved, _ := s.AllResolvedDecisions(ctx)
	var prRep *delivery.ReleasePRReport
	prChecked := false
	prodReady := false
	for _, stID := range stages {
		if checkRel.StageStates != nil && checkRel.StageStates[stID] == delivery.ReleaseReleased {
			continue
		}
		stageEnv := checkRel.Deployment.Environment
		var ups []string
		if proj, hasProj := s.GetProject(stID, checkRel.Zone); hasProj {
			if proj.DefaultEnvironment != "" {
				stageEnv = proj.DefaultEnvironment
			}
			ups = proj.UpstreamTargets
		}
		if stageEnv != delivery.EnvProduction {
			continue
		}
		if len(ups) == 0 && checkRel.StageUpstreams != nil {
			ups = checkRel.StageUpstreams[stID]
		}
		upBlocked := false
		for _, up := range ups {
			if slices.Contains(stages, up) && (checkRel.StageStates == nil || checkRel.StageStates[up] != delivery.ReleaseReleased) {
				upBlocked = true
				break
			}
		}
		if upBlocked {
			continue
		}
		// Check all production stage gates excluding deploy_approve itself (by evaluating as EnvStaging).
		rep := checkRel.CheckStageReadiness(stID, delivery.EnvStaging, issues, resolved)
		if !rep.Ready {
			continue
		}
		if !prChecked {
			prRep = s.InspectReleasePRs(ctx, checkRel)
			prChecked = true
		}
		if prRep != nil {
			delivery.ApplyPRReadinessBlockers(&rep, prRep)
		}
		if !rep.Ready {
			continue
		}
		prodReady = true
		break
	}
	if !prodReady {
		return rel, false
	}

	// Idempotency & rejection guard: never re-issue for the same (release_id, candidate_binding),
	// whether pending, approved, or previously rejected. A new candidate_sha gets a fresh card.
	globalDecs, _ := s.GlobalDecisions(ctx)
	for _, d := range globalDecs {
		if d.Kind == caseflow.KindDeployApprove && d.RefID == rel.ReleaseID && strings.TrimSpace(d.TargetSHA256) == candBinding {
			return rel, false
		}
	}
	if legacyCaseID := strings.TrimSpace(rel.Deployment.DeployCaseID); legacyCaseID != "" {
		if c, cErr := s.LoadCase(ctx, legacyCaseID); cErr == nil && c != nil {
			for _, d := range c.Decisions {
				if d.Kind == caseflow.KindDeployApprove && d.RefID == rel.ReleaseID && strings.TrimSpace(d.TargetSHA256) == candBinding {
					return rel, false
				}
			}
		}
	}
	for _, vd := range resolved {
		if vd.Kind == "deploy_approve" && vd.RefID == rel.ReleaseID && strings.TrimSpace(vd.TargetSHA) == candBinding {
			return rel, false
		}
	}

	decID := "dec_deploy_" + rel.ReleaseID
	_, usedInGlobal := globalDecs[decID]
	_, usedInResolved := resolved[decID]
	if usedInGlobal || usedInResolved {
		short := candBinding
		if len(short) > 8 {
			short = short[:8]
		}
		decID = fmt.Sprintf("dec_deploy_%s_%s", rel.ReleaseID, short)
	}

	if err := s.RequestDeployApprovalWithCandidate(ctx, "", decID, rel.ReleaseID, rel.Deployment.CandidateSHA); err != nil {
		return rel, false
	}
	if rels, lErr := s.ListReleases(ctx, zone.Secure); lErr == nil {
		if updated, ok := rels[rel.ReleaseID]; ok {
			return updated, true
		}
	}
	return rel, true
}

func (s *Service) deployRelease(ctx context.Context, releaseID, candidateSHA, observeID, stageID string) (delivery.Release, error) {
	return s.deployReleaseByActor(ctx, releaseID, candidateSHA, observeID, stageID, ledger.Actor{Kind: "manager", ID: "local"})
}

func (s *Service) deployReleaseByActor(ctx context.Context, releaseID, candidateSHA, observeID, stageID string, actor ledger.Actor) (delivery.Release, error) {
	if strings.TrimSpace(actor.Kind) == "" {
		actor.Kind = "manager"
	}
	if strings.TrimSpace(actor.ID) == "" {
		actor.ID = "local"
	}
	s.releaseMu.Lock()
	defer s.releaseMu.Unlock()

	for casAttempt := 0; casAttempt < 3; casAttempt++ {
		snap, err := s.loadConsistentDeliverySnapshot(ctx)
		if err != nil {
			return delivery.Release{}, err
		}
		rel, ok := snap.releases[releaseID]
		if !ok {
			return delivery.Release{}, fmt.Errorf("release %q not found", releaseID)
		}
		if observeID != "" && (rel.State != delivery.ReleaseDeploying || rel.Deployment.Rollout == nil || rel.Deployment.Rollout.ID != observeID) {
			return delivery.Release{}, nil
		}
		if err := s.checkZoneAllowedByTier(rel.Zone); err != nil {
			return delivery.Release{}, err
		}
		observing := rel.State == delivery.ReleaseDeploying
		if observing && observeID == "" {
			return rel, fmt.Errorf("%w: deployment is already in progress", ErrInvalidReleaseState)
		}
		if observing && stageID == "" && len(rel.TargetIDs) > 1 {
			return rel, errors.New("cannot identify stage of legacy rollout")
		}
		if (observing || rel.Deployment.Mode == "sync") && candidateSHA != "" && candidateSHA != rel.Deployment.CandidateSHA {
			return rel, delivery.ErrDeployCandidateMismatch
		}
		if observing && rel.Deployment.Rollout != nil {
			if strings.TrimSpace(rel.Deployment.CandidateSHA) != "" &&
				strings.TrimSpace(rel.Deployment.Rollout.Revision) != "" &&
				!strings.EqualFold(strings.TrimSpace(rel.Deployment.Rollout.Revision), strings.TrimSpace(rel.Deployment.CandidateSHA)) {
				return rel, fmt.Errorf("%w: rollout revision %s != current candidate %s",
					delivery.ErrStaleRollout, rel.Deployment.Rollout.Revision, rel.Deployment.CandidateSHA)
			}
		}
		if !observing && rel.State == delivery.ReleaseDeployFailed &&
			strings.TrimSpace(candidateSHA) != "" &&
			strings.TrimSpace(rel.Deployment.CandidateSHA) != "" &&
			!strings.EqualFold(strings.TrimSpace(candidateSHA), strings.TrimSpace(rel.Deployment.CandidateSHA)) {
			return rel, fmt.Errorf("%w: retry candidate %s != planned candidate %s",
				delivery.ErrStaleRollout, strings.TrimSpace(candidateSHA), rel.Deployment.CandidateSHA)
		}
		if !observing && !rel.State.CanDeploy() {
			if casAttempt == 0 && rel.State == delivery.ReleaseReleased && !s.hasMatchingReleaseDeliverable(ctx, rel) {
				if _, pubErr := s.publishReleaseDeliverable(ctx, rel); pubErr != nil {
					return delivery.Release{}, pubErr
				}
				return rel, nil
			}
			return delivery.Release{}, fmt.Errorf("%w: %s is %s", ErrReleaseFinalized, releaseID, rel.State)
		}
		expectedSeq := snap.seqByZone[rel.Zone]
		issues := snap.issuesForZone(rel.Zone)
		reqSHA := strings.TrimSpace(candidateSHA)
		if reqSHA != "" {
			if len(rel.Deployment.Candidates) > 0 && reqSHA != rel.Deployment.CandidateSHA && reqSHA != rel.Deployment.CandidateBindingHash() {
				return rel, fmt.Errorf("%w: %w (expected=%s, requested=%s)",
					delivery.ErrReleaseNotReady, delivery.ErrDeployCandidateMismatch, rel.Deployment.CandidateBindingHash(), reqSHA)
			}
			if reqSHA != rel.Deployment.CandidateSHA && slices.ContainsFunc(rel.TestSchedule, func(m delivery.TestMilestone) bool { return m.Workflow != "" }) {
				return rel, delivery.ErrDeployCandidateMismatch
			}
			if rel.Deployment.Environment == delivery.EnvProduction {
				approvedSHA := ""
				if vd, hasVD := snap.resolved[rel.Deployment.DeployDecisionID]; hasVD {
					approvedSHA = strings.TrimSpace(vd.TargetSHA)
				}
				if approvedSHA != "" && reqSHA != approvedSHA && !(len(rel.Deployment.Candidates) > 0 && rel.Deployment.CandidateBindingHash() == approvedSHA && reqSHA == rel.Deployment.CandidateSHA) {
					return rel, fmt.Errorf("%w: %w (approved=%s, requested=%s)",
						delivery.ErrReleaseNotReady, delivery.ErrDeployCandidateMismatch, approvedSHA, reqSHA)
				}
			}
			if len(rel.Deployment.Candidates) == 0 {
				rel.Deployment.CandidateSHA = reqSHA
			}
		}
		// Resolve target stage and enforce upstream stage completion order before readiness checks.
		stages := rel.TargetIDs
		if len(stages) == 0 && strings.TrimSpace(rel.ProjectID) != "" {
			stages = []string{strings.TrimSpace(rel.ProjectID)}
		}
		targetStage := strings.TrimSpace(stageID)
		if len(stages) > 1 || targetStage != "" {
			if targetStage != "" {
				if !slices.Contains(stages, targetStage) {
					return delivery.Release{}, fmt.Errorf("%w: stage %q is not included in release %s", ErrInvalidReleaseState, targetStage, releaseID)
				}
				if rel.StageStates != nil && rel.StageStates[targetStage] == delivery.ReleaseReleased {
					return delivery.Release{}, fmt.Errorf("%w: stage %q is already released for %s", ErrInvalidReleaseState, targetStage, releaseID)
				}
			} else {
				for _, cand := range stages {
					if rel.StageStates != nil && rel.StageStates[cand] == delivery.ReleaseReleased {
						continue
					}
					readyStage := true
					if proj, ok := s.GetProject(cand, rel.Zone); ok {
						for _, up := range proj.UpstreamTargets {
							if slices.Contains(stages, up) && (rel.StageStates == nil || rel.StageStates[up] != delivery.ReleaseReleased) {
								readyStage = false
								break
							}
						}
					}
					if readyStage {
						targetStage = cand
						break
					}
				}
				if targetStage == "" {
					return delivery.Release{}, fmt.Errorf("%w: no eligible stage ready to deploy for %s", ErrInvalidReleaseState, releaseID)
				}
			}
			if proj, ok := s.GetProject(targetStage, rel.Zone); ok {
				for _, up := range proj.UpstreamTargets {
					if slices.Contains(stages, up) && (rel.StageStates == nil || rel.StageStates[up] != delivery.ReleaseReleased) {
						return delivery.Release{}, fmt.Errorf("%w: 선행 스테이지(%s)가 먼저 배포 완료되어야 %s 스테이지를 진행할 수 있습니다", ErrInvalidReleaseState, up, targetStage)
					}
				}
			}
		}

		targetMode := rel.Deployment.Mode
		effectiveEnv := rel.Deployment.Environment
		if targetStage != "" {
			if proj, ok := s.GetProject(targetStage, rel.Zone); ok {
				targetMode = proj.DeploymentMode
				if proj.DefaultEnvironment != "" {
					effectiveEnv = proj.DefaultEnvironment
				}
			}
		}
		if !observing {
			if rel.PostDeploy != nil &&
				(rel.PostDeploy.Status == delivery.PostDeployDrifted || rel.PostDeploy.Status == delivery.PostDeployDegraded) &&
				(rel.PostDeploy.StageID == "" || rel.PostDeploy.StageID != targetStage) {
				return rel, fmt.Errorf("%w: %s", delivery.ErrPostDeployUnhealthy, rel.PostDeploy.AlertSummary)
			}
			if effectiveEnv == delivery.EnvProduction {
				if decID := strings.TrimSpace(rel.Deployment.DeployDecisionID); decID != "" {
					if vd, hasVD := snap.resolved[decID]; hasVD {
						if vd.ConsumedByEntity != "" {
							return rel, fmt.Errorf("%w: %w (decision=%s, consumed_by=%s)",
								delivery.ErrReleaseNotReady, delivery.ErrDeployDecisionReused, decID, vd.ConsumedByEntity)
						}
						candBinding := rel.Deployment.CandidateBindingHash()
						if strings.TrimSpace(vd.TargetSHA) != "" && candBinding != "" &&
							!strings.EqualFold(strings.TrimSpace(vd.TargetSHA), candBinding) {
							return rel, fmt.Errorf("%w: %w (approved=%s, current=%s)",
								delivery.ErrReleaseNotReady, delivery.ErrDeployCandidateMismatch, vd.TargetSHA, candBinding)
						}
					}
				}
			}
			// Re-verify that passed milestones still match the current candidate snapshot.
			for _, m := range rel.TestSchedule {
				if targetStage != "" && m.StageID != "" && m.StageID != targetStage {
					continue
				}
				if m.Status == delivery.MilestonePassed {
					if ok, reason := rel.MilestoneVerificationMatchesCandidate(m); !ok {
						return rel, fmt.Errorf("%w: %s", delivery.ErrReleaseNotReady, reason)
					}
				}
			}
			requireCI := targetMode == "sync" && len(rel.Deployment.RequiredWorkflows) > 0
			if requireCI || slices.ContainsFunc(rel.TestSchedule, func(m delivery.TestMilestone) bool { return m.Workflow != "" }) {
				report, err := s.InspectCommitCI(ctx, rel, rel.Deployment.CandidateSHA, rel.Zone)
				if err != nil {
					return rel, err
				}
				if requireCI {
					for _, workflow := range rel.Deployment.RequiredWorkflows {
						// Stage-owned workflows are checked by CheckStageReadiness using the stage's run.
						if targetStage != "" && slices.ContainsFunc(rel.TestSchedule, func(m delivery.TestMilestone) bool { return m.Workflow == workflow && m.StageID != "" }) {
							continue
						}
						if report == nil || report.Error != "" || !slices.ContainsFunc(report.Checks, func(check delivery.CIWorkflowCheck) bool {
							return check.Workflow == workflow && check.CommitSHA == rel.Deployment.CandidateSHA && check.Repo == report.Repo && check.RunID != "" && check.Status == delivery.CIStatusPassed
						}) {
							return rel, fmt.Errorf("%w: CI workflow %s has not passed for the deployment revision", delivery.ErrReleaseNotReady, workflow)
						}
					}
				}
				rel.ProjectCIMilestones(report)
			}
			effectiveIssues := s.EffectiveIssuesForReadiness(ctx, rel, issues)
			var rep delivery.ReadinessReport
			if targetStage != "" {
				stageEnv := rel.Deployment.Environment
				if proj, ok := s.GetProject(targetStage, rel.Zone); ok && proj.DefaultEnvironment != "" {
					stageEnv = proj.DefaultEnvironment
				}
				rep = rel.CheckStageReadiness(targetStage, stageEnv, effectiveIssues, snap.resolved)
			} else {
				rep = rel.CheckReadiness(effectiveIssues, snap.resolved)
			}
			if prRep := s.InspectReleasePRs(ctx, rel); prRep != nil {
				delivery.ApplyPRReadinessBlockers(&rep, prRep)
			}
			if !rep.Ready {
				return rel, fmt.Errorf("%w: %s", delivery.ErrReleaseNotReady, strings.Join(rep.Blockers, "; "))
			}
		}

		var completedRollout *delivery.Rollout
		if observing || targetMode == "sync" {
			if !observing {
				return s.beginRollout(ctx, snap, rel, targetStage, rel.Deployment.CandidateSHA, delivery.ReleaseDeploying, actor)
			}
			complete, checkErr := s.rolloutComplete(ctx, snap, &rel)
			if !complete || checkErr != nil {
				return rel, checkErr
			}
			op := rel.Deployment.Rollout
			completedRollout = op
			if op != nil && strings.TrimSpace(op.ActorID) != "" {
				actor = ledger.Actor{Kind: op.ActorKind, ID: op.ActorID}
				if strings.TrimSpace(actor.Kind) == "" {
					actor.Kind = "manager"
				}
			}
			rel.StageRollouts = append(rel.StageRollouts, delivery.StageRollout{StageID: op.StageID, Connector: op.GitOpsConnector, Application: op.GitOpsApp, CandidateSHA: op.Revision, RollbackSHA: rel.Deployment.RollbackSHA})
			rel.Deployment.Rollout = nil
		}

		nowRFC3339 := time.Now().UTC().Format(time.RFC3339)
		var verifiedMilestones []string
		for _, m := range rel.TestSchedule {
			if targetStage != "" && m.StageID != "" && m.StageID != targetStage {
				continue
			}
			if m.Status == delivery.MilestonePassed || m.Status == delivery.MilestoneWaived {
				verifiedMilestones = append(verifiedMilestones, m.MilestoneID)
			}
		}
		receiptDeployDecisionID := ""
		if effectiveEnv == delivery.EnvProduction {
			receiptDeployDecisionID = strings.TrimSpace(rel.Deployment.DeployDecisionID)
		}
		receipt := delivery.DeploymentReceipt{
			ReceiptID:          fmt.Sprintf("rcpt-%s-%d", rel.ReleaseID, len(rel.DeploymentReceipts)+1),
			StageID:            targetStage,
			Environment:        effectiveEnv,
			Version:            rel.Version,
			CandidateSHA:       strings.TrimSpace(rel.Deployment.CandidateSHA),
			ArtifactID:         strings.TrimSpace(rel.Deployment.ArtifactID),
			ArtifactURI:        strings.TrimSpace(rel.Deployment.ArtifactURI),
			ArtifactDigest:     strings.TrimSpace(rel.Deployment.ArtifactDigest),
			DeployDecisionID:   receiptDeployDecisionID,
			DeployCaseID:       strings.TrimSpace(rel.Deployment.DeployCaseID),
			VerifiedMilestones: verifiedMilestones,
			ActorKind:          actor.Kind,
			ActorID:            actor.ID,
			DeployedAt:         nowRFC3339,
		}
		if completedRollout != nil {
			receipt.RolloutID = completedRollout.ID
			receipt.GitOpsConnector = completedRollout.GitOpsConnector
			receipt.GitOpsApp = completedRollout.GitOpsApp
		}
		rel.DeploymentReceipts = append(rel.DeploymentReceipts, receipt)

		allStagesReleased := true
		if len(stages) > 0 {
			if rel.StageStates == nil {
				rel.StageStates = make(map[string]delivery.ReleaseState, len(stages))
			}
			if rel.StageDeployedSHA == nil {
				rel.StageDeployedSHA = make(map[string]string, len(stages))
			}
			if targetStage != "" {
				rel.StageStates[targetStage] = delivery.ReleaseReleased
				if strings.TrimSpace(rel.Deployment.CandidateSHA) != "" {
					rel.StageDeployedSHA[targetStage] = rel.Deployment.CandidateBindingHash()
				}
			} else {
				for _, st := range stages {
					rel.StageStates[st] = delivery.ReleaseReleased
					if strings.TrimSpace(rel.Deployment.CandidateSHA) != "" {
						rel.StageDeployedSHA[st] = rel.Deployment.CandidateBindingHash()
					}
				}
			}
			for _, st := range stages {
				if rel.StageStates[st] != delivery.ReleaseReleased {
					allStagesReleased = false
					break
				}
			}
		}
		if allStagesReleased {
			rel.State = delivery.ReleaseReleased
			if strings.TrimSpace(rel.Deployment.DeployedAt) == "" {
				rel.Deployment.DeployedAt = time.Now().UTC().Format(time.RFC3339)
			}
		} else {
			rel.State = delivery.ReleaseReadyForDeploy
		}
		b, err := json.Marshal(rel)
		if err != nil {
			return delivery.Release{}, err
		}
		appErr := s.appendGlobalIfSeq(ctx, rel.Zone, expectedSeq, ledger.Event{
			Type:  ledger.ReleaseDeployed,
			Zone:  rel.Zone,
			Actor: actor,
			Data:  b,
		})
		if errors.Is(appErr, port.ErrLedgerSeqConflict) && casAttempt < 2 {
			continue
		}
		if appErr != nil {
			return delivery.Release{}, appErr
		}
		if allStagesReleased {
			releasedSet := make(map[string]struct{}, len(rel.IncludedIssue))
			for _, iid := range rel.IncludedIssue {
				releasedSet[iid] = struct{}{}
			}
			for iid, iss := range issues {
				if _, listed := releasedSet[iid]; !listed && strings.TrimSpace(iss.ActiveCaseID) != "" && slices.Contains(rel.IncludedCases, strings.TrimSpace(iss.ActiveCaseID)) {
					releasedSet[iid] = struct{}{}
				}
			}
			for iid := range releasedSet {
				iss, hasIss := issues[iid]
				if !hasIss {
					continue
				}
				if iss.Status == delivery.IssueVerified || iss.Status == delivery.IssueScheduled || iss.Status == delivery.IssueInCase {
					iss.Status = delivery.IssueReleased
					if note, closedExt := s.closeExternalIssueOnRelease(ctx, rel, iss); closedExt && note != "" {
						iss.ResolutionKind = "released"
						iss.ResolutionNote = note
						iss.ClosedBySeat = "nerv-release"
					}
					_ = s.UpdateIssue(ctx, iss)
				}
			}
			for _, cid := range rel.IncludedCases {
				_, _ = s.SetCaseArchived(ctx, cid, true)
			}
			if _, err := s.publishReleaseDeliverable(ctx, rel); err != nil {
				return delivery.Release{}, err
			}
		}
		return rel, nil
	}
	return delivery.Release{}, port.ErrLedgerSeqConflict
}

// closeExternalIssueOnRelease posts a release completion comment and closes the linked external tracker issue
// when a release finishes, respecting outbound connector policy, zone direction, and declassification scanning.
func (s *Service) closeExternalIssueOnRelease(ctx context.Context, rel delivery.Release, iss delivery.Issue) (string, bool) {
	targetRef := strings.TrimSpace(iss.ExternalRef)
	if targetRef == "" {
		return "", false
	}
	conn, err := s.resolveConnectorForIssueClose(iss, "")
	if err != nil {
		return "", false
	}
	if err := s.checkOutboundConnectorPolicy(conn); err != nil {
		return "", false
	}
	if !zone.CanFlowDirect(iss.Zone, conn.Zone()) {
		return "", false
	}
	closer, canClose := conn.(externalIssueCloser)
	if !canClose || !closer.SupportsIssueClose(targetRef) {
		return "", false
	}
	var lines []string
	ver := strings.TrimSpace(rel.Version)
	if ver == "" {
		ver = rel.ReleaseID
	}
	lines = append(lines, fmt.Sprintf("릴리즈 `%s` (%s)에 반영되어 배포가 완료되었습니다.", ver, rel.ReleaseID))
	if title := strings.TrimSpace(rel.Title); title != "" {
		lines = append(lines, fmt.Sprintf("- 릴리즈 내용: %s", title))
	}
	if cid := strings.TrimSpace(iss.ActiveCaseID); cid != "" {
		lines = append(lines, fmt.Sprintf("- 해결 케이스: `%s`", cid))
	}
	if len(iss.ExternalPRURLs) > 0 {
		prURLs := make([]string, 0, len(iss.ExternalPRURLs))
		for _, u := range iss.ExternalPRURLs {
			if trimmed := strings.TrimSpace(u); trimmed != "" {
				prURLs = append(prURLs, trimmed)
			}
		}
		slices.Sort(prURLs)
		if len(prURLs) > 0 {
			lines = append(lines, fmt.Sprintf("- 관련 PR: %s", strings.Join(prURLs, ", ")))
		}
	}
	if sha := shortSHA(rel.Deployment.CandidateSHA); sha != "" {
		lines = append(lines, fmt.Sprintf("- 배포 커밋: `%s`", sha))
	}
	commentBody := strings.Join(lines, "\n")
	if s.declass != nil {
		if scan := s.declass.Scan(commentBody); !scan.Passed {
			return "", false
		}
	}
	if err := conn.PushGovernanceStatus(ctx, port.ExternalStatusPush{
		TargetRef:      targetRef,
		EntityKind:     "issue",
		EntityID:       iss.IssueID,
		SourceZone:     iss.Zone,
		State:          string(delivery.IssueReleased),
		Summary:        fmt.Sprintf("릴리즈 %s 반영 완료", ver),
		CommentBody:    commentBody,
		CloseIssue:     true,
		MergeCommitSHA: strings.TrimSpace(rel.Deployment.CandidateSHA),
	}); err != nil {
		return "", false
	}
	return commentBody, true
}

// VerifyReleasePostDeploy compares live GitOps sync/health and Prometheus canary telemetry
// against the deployed release candidate (or stage-deployed SHA), persists the structured
// PostDeployVerification verdict to the ledger, and refreshes the release deliverable.
func (s *Service) VerifyReleasePostDeploy(ctx context.Context, releaseID, stageID string, gitops *delivery.ReleaseGitOpsReport, canary *delivery.ReleaseCanaryReport) (delivery.Release, *delivery.PostDeployVerification, error) {
	cleanID := strings.TrimSpace(releaseID)
	if cleanID == "" {
		return delivery.Release{}, nil, errors.New("release_id is required")
	}
	s.releaseMu.Lock()
	defer s.releaseMu.Unlock()

	for casAttempt := 0; casAttempt < 3; casAttempt++ {
		snap, err := s.loadConsistentDeliverySnapshot(ctx)
		if err != nil {
			return delivery.Release{}, nil, err
		}
		rel, ok := snap.releases[cleanID]
		if !ok {
			return delivery.Release{}, nil, fmt.Errorf("release %q not found", cleanID)
		}
		if err := s.checkZoneAllowedByTier(rel.Zone); err != nil {
			return delivery.Release{}, nil, err
		}
		goRep := gitops
		if goRep == nil {
			goRep, _ = s.InspectAppGitOps(ctx, rel, rel.Zone)
		}
		canRep := canary
		if canRep == nil {
			canRep, _ = s.InspectPlanCanary(ctx, rel, rel.Zone)
		}
		ver := delivery.EvaluatePostDeployVerification(rel, stageID, goRep, canRep)
		if ver == nil {
			return rel, nil, nil
		}
		rel.PostDeploy = ver
		b, err := json.Marshal(rel)
		if err != nil {
			return delivery.Release{}, nil, err
		}
		expectedSeq := snap.seqByZone[rel.Zone]
		appErr := s.appendGlobalIfSeq(ctx, rel.Zone, expectedSeq, ledger.Event{
			Type:  ledger.ReleaseTestUpdated,
			Zone:  rel.Zone,
			Actor: ledger.Actor{Kind: "coordinator", ID: "post_deploy_verify"},
			Data:  b,
		})
		if errors.Is(appErr, port.ErrLedgerSeqConflict) && casAttempt < 2 {
			continue
		}
		if appErr != nil {
			return delivery.Release{}, nil, appErr
		}
		_, _ = s.publishReleaseDeliverable(ctx, rel)
		return rel, ver, nil
	}
	return delivery.Release{}, nil, port.ErrLedgerSeqConflict
}

// RollbackRelease transitions an active `released` Release to `rolled_back` via atomic CAS (`AppendGlobalIfSeq`),
// recording the rollback reason, timestamp, and authenticated actor in the global ledger.
func (s *Service) RollbackRelease(ctx context.Context, releaseID, reason string) (delivery.Release, error) {
	return s.RollbackReleaseByActor(ctx, releaseID, reason, ledger.Actor{Kind: "manager", ID: "cli"})
}

// RollbackReleaseByActor transitions an active `released` Release to `rolled_back` with explicit actor & reason audit fields.
func (s *Service) RollbackReleaseByActor(ctx context.Context, releaseID, reason string, actor ledger.Actor) (delivery.Release, error) {
	return s.rollbackRelease(ctx, releaseID, reason, actor, "")
}

func (s *Service) rollbackRelease(ctx context.Context, releaseID, reason string, actor ledger.Actor, observeID string) (delivery.Release, error) {
	s.releaseMu.Lock()
	defer s.releaseMu.Unlock()

	cleanReason := strings.TrimSpace(reason)
	if cleanReason == "" {
		cleanReason = "operator emergency rollback"
	}
	if strings.TrimSpace(actor.Kind) == "" {
		actor.Kind = "manager"
	}
	if strings.TrimSpace(actor.ID) == "" {
		actor.ID = "local"
	}

	for casAttempt := 0; casAttempt < 3; casAttempt++ {
		snap, err := s.loadConsistentDeliverySnapshot(ctx)
		if err != nil {
			return delivery.Release{}, err
		}
		rel, ok := snap.releases[releaseID]
		if !ok {
			return delivery.Release{}, fmt.Errorf("release %q not found", releaseID)
		}
		if observeID != "" && (rel.State != delivery.ReleaseRollingBack || rel.Deployment.Rollout == nil || rel.Deployment.Rollout.ID != observeID) {
			return delivery.Release{}, nil
		}
		if err := s.checkZoneAllowedByTier(rel.Zone); err != nil {
			return delivery.Release{}, err
		}
		if rel.State == delivery.ReleaseRollingBack && observeID == "" {
			return rel, fmt.Errorf("%w: rollback is already in progress", ErrInvalidReleaseState)
		}
		if !rel.State.CanRollback() && rel.State != delivery.ReleaseRollingBack {
			if casAttempt == 0 && rel.State == delivery.ReleaseRolledBack && !s.hasMatchingReleaseDeliverable(ctx, rel) {
				if _, pubErr := s.publishReleaseDeliverable(ctx, rel); pubErr != nil {
					return delivery.Release{}, pubErr
				}
				return rel, nil
			}
			return delivery.Release{}, fmt.Errorf("%w: cannot rollback release %s in state %s (must be released)", ErrInvalidReleaseState, releaseID, rel.State)
		}
		expectedSeq := snap.seqByZone[rel.Zone]
		if rel.State == delivery.ReleaseRollingBack {
			complete, err := s.rolloutComplete(ctx, snap, &rel)
			if !complete || err != nil {
				return rel, err
			}
			op := rel.Deployment.Rollout
			cleanReason = rel.Deployment.RollbackReason
			actor = ledger.Actor{Kind: op.ActorKind, ID: op.ActorID}
			if n := len(rel.StageRollouts); n > 0 {
				if op.StageID != "" && rel.StageStates != nil {
					rel.StageStates[op.StageID] = delivery.ReleaseRolledBack
				}
				if op.StageID != "" && rel.StageDeployedSHA != nil {
					delete(rel.StageDeployedSHA, op.StageID)
				}
				rel.StageRollouts = rel.StageRollouts[:n-1]
			}
		}
		if n := len(rel.StageRollouts); n > 0 {
			target := rel.StageRollouts[n-1]
			rel.Deployment.RollbackReason = cleanReason
			return s.beginRollout(ctx, snap, rel, target.StageID, target.RollbackSHA, delivery.ReleaseRollingBack, actor)
		}
		if rel.State != delivery.ReleaseRollingBack {
			if len(rel.TargetIDs) > 1 {
				for _, stage := range rel.TargetIDs {
					target, ok := s.GetProject(stage, rel.Zone)
					if !ok || target.DeploymentMode == "sync" || rel.Deployment.Mode == "sync" {
						return rel, errors.New("cannot identify deployed apps for legacy multi-stage rollback")
					}
				}
			}
			if rel.Deployment.Mode == "sync" {
				revision, err := s.rollbackRevision(ctx, rel)
				if err != nil {
					return rel, err
				}
				rel.Deployment.RollbackReason = cleanReason
				return s.beginRollout(ctx, snap, rel, "", revision, delivery.ReleaseRollingBack, actor)
			}
		}
		rel.Deployment.Rollout = nil
		rel.State = delivery.ReleaseRolledBack
		finalReason := cleanReason
		if rel.PostDeploy != nil &&
			(rel.PostDeploy.Status == delivery.PostDeployDrifted || rel.PostDeploy.Status == delivery.PostDeployDegraded) &&
			!strings.Contains(finalReason, "[post-deploy ") {
			target := strings.TrimSpace(rel.PostDeploy.RollbackTarget)
			if target == "" {
				target = strings.TrimSpace(rel.Deployment.RollbackSHA)
			}
			if target == "" {
				target = strings.TrimSpace(rel.Deployment.RollbackRef)
			}
			finalReason = fmt.Sprintf("%s [post-deploy %s: %s | rollback_target=%s]",
				finalReason, rel.PostDeploy.Status, rel.PostDeploy.AlertSummary, target)
		}
		rel.Deployment.RollbackReason = finalReason
		rel.Deployment.RolledBackAt = time.Now().UTC().Format(time.RFC3339)
		b, err := json.Marshal(rel)
		if err != nil {
			return delivery.Release{}, err
		}
		appErr := s.appendGlobalIfSeq(ctx, rel.Zone, expectedSeq, ledger.Event{
			Type:  ledger.ReleaseRolledBack,
			Zone:  rel.Zone,
			Actor: actor,
			Data:  b,
		})
		if errors.Is(appErr, port.ErrLedgerSeqConflict) && casAttempt < 2 {
			continue
		}
		if appErr != nil {
			return delivery.Release{}, appErr
		}
		for _, cid := range rel.IncludedCases {
			_, _ = s.SetCaseArchived(ctx, cid, false)
		}
		if _, err := s.publishReleaseDeliverable(ctx, rel); err != nil {
			return delivery.Release{}, err
		}
		return rel, nil
	}
	return delivery.Release{}, port.ErrLedgerSeqConflict
}

// ExportReleaseDeliverable writes the human-readable Markdown deliverable using strictly rel.Zone-visible
// issues (never mixing secure issue titles into an open release!) with 0600 file permissions.
func (s *Service) ExportReleaseDeliverable(ctx context.Context, releaseID, outPath string) (delivery.ReadinessReport, error) {
	rels, err := s.ListReleases(ctx, zone.Secure)
	if err != nil {
		return delivery.ReadinessReport{}, err
	}
	rel, ok := rels[releaseID]
	if !ok {
		return delivery.ReadinessReport{}, fmt.Errorf("release %q not found", releaseID)
	}
	issues, err := s.ListIssues(ctx, rel.Zone)
	if err != nil {
		return delivery.ReadinessReport{}, err
	}
	resolved, err := s.AllResolvedDecisions(ctx)
	if err != nil {
		return delivery.ReadinessReport{}, err
	}
	effectiveIssues := s.EffectiveIssuesForReadiness(ctx, rel, issues)
	md := delivery.RenderReleaseMarkdown(rel, effectiveIssues, resolved)
	if err := os.MkdirAll(filepath.Dir(outPath), 0o700); err != nil {
		return delivery.ReadinessReport{}, err
	}
	if err := os.WriteFile(outPath, []byte(md), 0o600); err != nil {
		return delivery.ReadinessReport{}, err
	}
	return rel.CheckReadiness(effectiveIssues, resolved), nil
}

// EffectiveIssuesForReadiness returns an issue map where any included issue still marked
// open/triaged/in_case whose linked ActiveCaseID is already Verified/Closed (and included in the release)
// is treated as IssueVerified so historical or race-window stale issue statuses never block deployment.
func (s *Service) EffectiveIssuesForReadiness(ctx context.Context, rel delivery.Release, issues map[string]delivery.Issue) map[string]delivery.Issue {
	if len(rel.IncludedIssue) == 0 || len(issues) == 0 {
		return issues
	}
	var cloned map[string]delivery.Issue
	for _, issID := range rel.IncludedIssue {
		iss, ok := issues[issID]
		if !ok {
			continue
		}
		if iss.Status != delivery.IssueInCase && iss.Status != delivery.IssueTriaged && iss.Status != delivery.IssueOpen {
			continue
		}
		cid := strings.TrimSpace(iss.ActiveCaseID)
		if cid == "" || !slices.Contains(rel.IncludedCases, cid) {
			continue
		}
		if !s.isCaseClosedOrVerified(ctx, cid) {
			continue
		}
		if cloned == nil {
			cloned = make(map[string]delivery.Issue, len(issues))
			for k, v := range issues {
				cloned[k] = v
			}
		}
		iss.Status = delivery.IssueVerified
		cloned[issID] = iss
	}
	if cloned != nil {
		return cloned
	}
	return issues
}

// ListReleases reconstructs all Releases visible to readerZone, protecting secure entries from open overwrites.
func (s *Service) ListReleases(ctx context.Context, readerZone zone.Zone) (map[string]delivery.Release, error) {
	zones := []zone.Zone{zone.Open}
	if readerZone == zone.Secure {
		zones = []zone.Zone{zone.Open, zone.Secure}
	}
	rels := make(map[string]delivery.Release)
	for _, z := range zones {
		evs, err := s.store.ReadGlobal(ctx, readerZone, z, 0)
		if err != nil {
			return nil, err
		}
		for _, ev := range evs {
			switch ev.Type {
			case ledger.ReleasePlanned, ledger.ReleaseTestUpdated, ledger.ReleaseDeployed, ledger.ReleaseRolledBack:
				var r delivery.Release
				if err := json.Unmarshal(ev.Data, &r); err != nil {
					return nil, err
				}
				if prev, exists := rels[r.ReleaseID]; exists && prev.Zone == zone.Secure && z == zone.Open {
					continue
				}
				rels[r.ReleaseID] = r
			}
		}
	}
	return rels, nil
}

// releaseConsumedDeployDecision reports whether a ReleaseDeployed event actually deployed a
// production stage that requires consuming the single-use DeployDecisionID. Non-production stages
// (dev, staging, post_release) never require or consume a production deploy approval.
func releaseConsumedDeployDecision(r delivery.Release) bool {
	decID := strings.TrimSpace(r.Deployment.DeployDecisionID)
	if decID == "" {
		return false
	}
	if len(r.DeploymentReceipts) > 0 {
		for _, rc := range r.DeploymentReceipts {
			env := rc.Environment
			if env == "" {
				env = r.Deployment.Environment
			}
			if env == delivery.EnvProduction {
				rcDec := strings.TrimSpace(rc.DeployDecisionID)
				if rcDec == "" || rcDec == decID {
					return true
				}
			}
		}
		return false
	}
	return r.Deployment.Environment == delivery.EnvProduction || r.Deployment.Environment == ""
}

// Consume a production approval when its external side effect is reserved. A failed
// or unconfirmed send still consumed the authorization for that attempt.
func (s *Service) consumeRolloutApproval(resolved map[string]delivery.VerifiedDecision, r delivery.Release) {
	id := r.Deployment.DeployDecisionID
	if r.State != delivery.ReleaseDeploying || r.Deployment.Rollout == nil || id == "" {
		return
	}
	env := r.Deployment.Environment
	if stID := strings.TrimSpace(r.Deployment.Rollout.StageID); stID != "" {
		if proj, ok := s.GetProject(stID, r.Zone); ok && proj.DefaultEnvironment != "" {
			env = proj.DefaultEnvironment
		}
	}
	if env != "" && env != delivery.EnvProduction {
		return
	}
	if decision, ok := resolved[id]; ok && decision.RefID == r.ReleaseID {
		decision.ConsumedByEntity = r.ReleaseID
		resolved[id] = decision
	}
}

// NextDeployDecisionID returns the first unused approval ID for this release.
func (s *Service) NextDeployDecisionID(ctx context.Context, releaseID string) (string, error) {
	resolved, err := s.AllResolvedDecisions(ctx)
	if err != nil {
		return "", err
	}
	base := "dec_deploy_" + releaseID
	id := base
	for n := 2; ; n++ {
		if _, used := resolved[id]; !used {
			break
		}
		id = fmt.Sprintf("%s_%d", base, n)
	}
	return id, nil
}

// NextDeployDecisionIDForCase picks a fresh deploy approval decision ID for (releaseID, caseID)
// using only the global release snapshot and the target case ledger, avoiding a full-case scan.
func (s *Service) NextDeployDecisionIDForCase(ctx context.Context, releaseID, caseID string) (string, error) {
	snap, err := s.loadReleaseGlobalSnapshot(ctx)
	if err != nil {
		return "", err
	}
	used := make(map[string]bool, len(snap.consumedDeploy)+len(snap.globalDecs)+4)
	for id := range snap.consumedDeploy {
		used[id] = true
	}
	for did, dec := range snap.globalDecs {
		if dec.Resolved {
			used[did] = true
		}
	}
	if rel, ok := snap.releases[releaseID]; ok && rel.Deployment.DeployDecisionID != "" {
		if prevCaseID := strings.TrimSpace(rel.Deployment.DeployCaseID); prevCaseID != "" && prevCaseID != strings.TrimSpace(caseID) {
			if prevCase, cErr := s.LoadCase(ctx, prevCaseID); cErr == nil && prevCase != nil {
				for did, dec := range prevCase.Decisions {
					if dec.Resolved {
						used[did] = true
					}
				}
			}
		}
	}
	if cleanCase := strings.TrimSpace(caseID); cleanCase != "" {
		if c, cErr := s.LoadCase(ctx, cleanCase); cErr == nil && c != nil {
			for did, dec := range c.Decisions {
				if dec.Resolved {
					used[did] = true
				}
			}
		}
	}
	base := "dec_deploy_" + releaseID
	id := base
	for n := 2; ; n++ {
		if !used[id] {
			break
		}
		id = fmt.Sprintf("%s_%d", base, n)
	}
	return id, nil
}

// collectCaseResolvedDecisions loads all resolved case decisions alongside the set of open-zone case IDs.
func (s *Service) collectCaseResolvedDecisions(ctx context.Context) (map[string]delivery.VerifiedDecision, map[string]bool, error) {
	ids, err := s.store.ListCases(ctx)
	if err != nil {
		return nil, nil, err
	}
	resolved := make(map[string]delivery.VerifiedDecision)
	openCaseIDs := make(map[string]bool)
	for _, cid := range ids {
		c, err := s.LoadCase(ctx, cid)
		if err != nil {
			return nil, nil, err
		}
		if c.Zone == zone.Open {
			openCaseIDs[c.ID] = true
		}
		for decID, d := range c.Decisions {
			if d.Resolved && d.SelectedOption != "" {
				resolved[decID] = delivery.VerifiedDecision{
					DecisionID:     decID,
					CaseID:         cid,
					Kind:           string(d.Kind),
					RefID:          d.RefID,
					TargetSHA:      strings.TrimSpace(d.TargetSHA256),
					SelectedOption: d.SelectedOption,
				}
			}
		}
	}
	return resolved, openCaseIDs, nil
}

// applyReleaseDecisionReplay updates single-use consumption/revocation state on resolved decisions
// for a single global release ledger event. Shared by AllResolvedDecisions and loadConsistentDeliverySnapshot.
func (s *Service) applyReleaseDecisionReplay(evType ledger.Type, r delivery.Release, resolved map[string]delivery.VerifiedDecision, activeWaiveByTarget map[string]string) {
	switch evType {
	case ledger.ReleasePlanned, ledger.ReleaseTestUpdated:
		s.consumeRolloutApproval(resolved, r)
		for _, ms := range r.TestSchedule {
			targetKey := r.ReleaseID + ":" + ms.MilestoneID
			if ms.Status == delivery.MilestoneWaived && ms.WaiveDecisionID != "" {
				if prevDec, hadPrev := activeWaiveByTarget[targetKey]; hadPrev && prevDec != ms.WaiveDecisionID {
					if pvd, ok := resolved[prevDec]; ok {
						pvd.ConsumedByEntity = "revoked:" + targetKey
						resolved[prevDec] = pvd
					}
				}
				if vd, ok := resolved[ms.WaiveDecisionID]; ok && !strings.HasPrefix(vd.ConsumedByEntity, "revoked:") {
					if vd.ConsumedByEntity == "" {
						vd.ConsumedByEntity = targetKey
						resolved[ms.WaiveDecisionID] = vd
					}
				}
				activeWaiveByTarget[targetKey] = ms.WaiveDecisionID
			} else if prevDec, hadPrev := activeWaiveByTarget[targetKey]; hadPrev {
				if pvd, ok := resolved[prevDec]; ok {
					pvd.ConsumedByEntity = "revoked:" + targetKey
					resolved[prevDec] = pvd
				}
				delete(activeWaiveByTarget, targetKey)
			}
		}
	case ledger.ReleaseDeployed:
		if releaseConsumedDeployDecision(r) {
			if vd, ok := resolved[r.Deployment.DeployDecisionID]; ok {
				vd.ConsumedByEntity = r.ReleaseID
				resolved[r.Deployment.DeployDecisionID] = vd
			}
		}
	case ledger.ReleaseRolledBack:
		if r.Deployment.DeployDecisionID != "" {
			if vd, ok := resolved[r.Deployment.DeployDecisionID]; ok {
				vd.ConsumedByEntity = "rolled_back:" + r.ReleaseID
				resolved[r.Deployment.DeployDecisionID] = vd
			}
		}
	}
}

func applyGlobalDecisionReplay(ev ledger.Event, pending map[string]caseflow.DecisionItem, resolved map[string]delivery.VerifiedDecision) {
	switch ev.Type {
	case ledger.DecisionRequested:
		var d caseflow.DecisionItem
		if json.Unmarshal(ev.Data, &d) == nil && d.DecisionID != "" {
			if d.Zone == "" {
				d.Zone = ev.Zone
			}
			pending[d.DecisionID] = d
		}
	case ledger.DecisionResolved:
		var p decisionResolvedPayload
		if json.Unmarshal(ev.Data, &p) == nil && p.DecisionID != "" {
			if d, ok := pending[p.DecisionID]; ok {
				d.Resolved = true
				d.SelectedOption = p.Action
				pending[p.DecisionID] = d
				resolved[p.DecisionID] = delivery.VerifiedDecision{
					DecisionID:     d.DecisionID,
					Kind:           string(d.Kind),
					RefID:          d.RefID,
					CaseID:         d.CaseID,
					TargetSHA:      d.TargetSHA256,
					SelectedOption: p.Action,
				}
			}
		}
	}
}

// AllResolvedDecisions collects target-bound VerifiedDecisions (including Kind, RefID, CaseID,
// SelectedOption, and single-use consumption tracking across global release events) so an approval
// can NEVER be replayed across Releases, Milestones, or wrong DecisionKinds!
func (s *Service) AllResolvedDecisions(ctx context.Context) (map[string]delivery.VerifiedDecision, error) {
	resolved, _, err := s.collectCaseResolvedDecisions(ctx)
	if err != nil {
		return nil, err
	}

	// Scan global ledgers to replay global release decisions and mark decisions already consumed
	// by deployed/rolled-back releases or waived milestones.
	// If a milestone that previously consumed a waive decision later transitions away from `waived`
	// (e.g. `waived -> failed`), permanently revoke that waive decision so it can NEVER be reused!
	activeWaiveByTarget := make(map[string]string)
	globalPending := make(map[string]caseflow.DecisionItem)
	for _, z := range []zone.Zone{zone.Open, zone.Secure} {
		evs, err := s.store.ReadGlobal(ctx, zone.Secure, z, 0)
		if err != nil {
			return nil, err
		}
		for _, ev := range evs {
			switch ev.Type {
			case ledger.DecisionRequested, ledger.DecisionResolved:
				if z == zone.Secure {
					applyGlobalDecisionReplay(ev, globalPending, resolved)
				}
			case ledger.ReleaseTestUpdated, ledger.ReleasePlanned, ledger.ReleaseDeployed, ledger.ReleaseRolledBack:
				var r delivery.Release
				if json.Unmarshal(ev.Data, &r) == nil {
					s.applyReleaseDecisionReplay(ev.Type, r, resolved, activeWaiveByTarget)
				}
			}
		}
	}
	return resolved, nil
}

// OrderedInbox returns pending DecisionItems sorted deterministically alongside a 6-hex snapshot token
// so CLI positional commands (`nerv decide 1 1 -snap <token>`) never hit a shifted card!
func (s *Service) OrderedInbox(ctx context.Context) ([]DashboardRow, []caseflow.DecisionItem, error) {
	rows, inbox, err := s.Dashboard(ctx)
	if err != nil {
		return nil, nil, err
	}
	slices.SortFunc(inbox, func(a, b caseflow.DecisionItem) int {
		if a.CaseID != b.CaseID {
			return strings.Compare(a.CaseID, b.CaseID)
		}
		return strings.Compare(a.DecisionID, b.DecisionID)
	})
	return rows, inbox, nil
}

// InboxSnapshotToken computes a short 6-character SHA-256 fingerprint of the current ordered inbox.
func InboxSnapshotToken(inbox []caseflow.DecisionItem) string {
	h := sha256.New()
	for _, d := range inbox {
		fmt.Fprintf(h, "%s:%s:%s\n", d.CaseID, d.DecisionID, d.Kind)
	}
	return hex.EncodeToString(h.Sum(nil))[:6]
}

func (s *Service) publishReleaseDeliverable(ctx context.Context, rel delivery.Release) (string, error) {
	if s.artifacts == nil {
		return "", nil
	}
	issues, err := s.ListIssues(ctx, rel.Zone)
	if err != nil {
		return "", err
	}
	resolved, err := s.AllResolvedDecisions(ctx)
	if err != nil {
		return "", err
	}
	md := delivery.RenderReleaseMarkdown(rel, issues, resolved)
	uri := "releases/" + rel.ReleaseID

	// Compute monotonic version = max(existing) + 1 by letting Store.Publish assign Version when 0,
	// and reading back the assigned latest version!
	rec := port.ArtifactRecord{
		ArtifactURI:       uri,
		Version:           0, // auto-incremented by Store.Publish!
		SHA256:            sha256Hex([]byte(md)),
		Title:             fmt.Sprintf("%s (%s) 릴리즈 및 테스트/배포 계획서", rel.Version, rel.Title),
		Kind:              "markdown_deliverable",
		Canonical:         true,
		ProducerSeat:      "release-coordinator",
		ProducerArchetype: "qa-release",
		WorkspaceID:       rel.WorkspaceID,
		OriginZone:        rel.Zone,
		DerivedFrom:       []string{},
		Content:           md,
	}
	if err := s.artifacts.Publish(ctx, rec); err != nil {
		return "", err
	}
	latest, found, err := s.artifacts.Lookup(ctx, rel.Zone, uri)
	if err != nil {
		return "", err
	}
	if !found {
		return "", fmt.Errorf("published deliverable %q not found in hub after publish", uri)
	}
	return fmt.Sprintf("%s@v%d", uri, latest.Version), nil
}

type consistentDeliverySnapshot struct {
	seqByZone      map[zone.Zone]int64
	releases       map[string]delivery.Release
	allIssues      map[string]delivery.Issue
	openIssue      map[string]delivery.Issue
	resolved       map[string]delivery.VerifiedDecision
	consumedDeploy map[string]bool
	globalDecs     map[string]caseflow.DecisionItem
}

func (s *Service) isRolloutApprovalConsumed(r delivery.Release) bool {
	if r.State != delivery.ReleaseDeploying || r.Deployment.Rollout == nil || r.Deployment.DeployDecisionID == "" {
		return false
	}
	env := r.Deployment.Environment
	if stID := strings.TrimSpace(r.Deployment.Rollout.StageID); stID != "" {
		if proj, ok := s.GetProject(stID, r.Zone); ok && proj.DefaultEnvironment != "" {
			env = proj.DefaultEnvironment
		}
	}
	return env == "" || env == delivery.EnvProduction
}

// loadReleaseGlobalSnapshot reads only the global Open/Secure ledger streams to derive
// release state, expected CAS sequence numbers, and consumed deploy decision IDs without
// scanning every case ledger file on disk.
func (s *Service) loadReleaseGlobalSnapshot(ctx context.Context) (consistentDeliverySnapshot, error) {
	snap := consistentDeliverySnapshot{
		seqByZone:      make(map[zone.Zone]int64, 2),
		releases:       make(map[string]delivery.Release),
		consumedDeploy: make(map[string]bool),
		globalDecs:     make(map[string]caseflow.DecisionItem),
		resolved:       make(map[string]delivery.VerifiedDecision),
	}
	for _, z := range []zone.Zone{zone.Open, zone.Secure} {
		evs, err := s.store.ReadGlobal(ctx, zone.Secure, z, 0)
		if err != nil {
			return snap, err
		}
		if len(evs) > 0 {
			snap.seqByZone[z] = evs[len(evs)-1].Seq
		}
		for _, ev := range evs {
			switch ev.Type {
			case ledger.DecisionRequested, ledger.DecisionResolved:
				if z == zone.Secure {
					applyGlobalDecisionReplay(ev, snap.globalDecs, snap.resolved)
				}
			case ledger.ReleasePlanned, ledger.ReleaseTestUpdated, ledger.ReleaseDeployed, ledger.ReleaseRolledBack:
				var r delivery.Release
				if err := json.Unmarshal(ev.Data, &r); err != nil {
					return snap, err
				}
				if !(snap.releases[r.ReleaseID].Zone == zone.Secure && z == zone.Open) {
					snap.releases[r.ReleaseID] = r
				}
				switch ev.Type {
				case ledger.ReleasePlanned, ledger.ReleaseTestUpdated:
					if s.isRolloutApprovalConsumed(r) {
						snap.consumedDeploy[r.Deployment.DeployDecisionID] = true
					}
				case ledger.ReleaseDeployed:
					if releaseConsumedDeployDecision(r) {
						snap.consumedDeploy[r.Deployment.DeployDecisionID] = true
					}
				}
			}
		}
	}
	return snap, nil
}

func (cs consistentDeliverySnapshot) issuesForZone(z zone.Zone) map[string]delivery.Issue {
	if z == zone.Open {
		return cs.openIssue
	}
	return cs.allIssues
}

// loadConsistentDeliverySnapshot reads each global ledger stream ONCE and derives expectedSeq,
// releases, issues, and single-use decision consumption from the EXACT SAME event slice,
// eliminating cross-process TOCTOU windows between state checks and AppendGlobalIfSeq!
func (s *Service) loadConsistentDeliverySnapshot(ctx context.Context) (consistentDeliverySnapshot, error) {
	snap := consistentDeliverySnapshot{
		seqByZone: make(map[zone.Zone]int64, 2),
		releases:  make(map[string]delivery.Release),
		allIssues: make(map[string]delivery.Issue),
		openIssue: make(map[string]delivery.Issue),
		resolved:  make(map[string]delivery.VerifiedDecision),
	}
	resolved, openCaseIDs, err := s.collectCaseResolvedDecisions(ctx)
	if err != nil {
		return snap, err
	}
	snap.resolved = resolved

	rawAllIssues := make(map[string]delivery.Issue)
	rawOpenIssues := make(map[string]delivery.Issue)
	openReleaseIDs := make(map[string]bool)
	activeWaiveByTarget := make(map[string]string)
	globalPending := make(map[string]caseflow.DecisionItem)
	for _, z := range []zone.Zone{zone.Open, zone.Secure} {
		evs, err := s.store.ReadGlobal(ctx, zone.Secure, z, 0)
		if err != nil {
			return snap, err
		}
		if len(evs) > 0 {
			snap.seqByZone[z] = evs[len(evs)-1].Seq
		}
		for _, ev := range evs {
			switch ev.Type {
			case ledger.DecisionRequested, ledger.DecisionResolved:
				if z == zone.Secure {
					applyGlobalDecisionReplay(ev, globalPending, snap.resolved)
				}
			case ledger.IssueHandlingSet:
				var change issueHandlingChange
				if err := json.Unmarshal(ev.Data, &change); err != nil {
					return snap, err
				}
				if iss, ok := rawAllIssues[change.IssueID]; ok && iss.Zone == z {
					iss.HandlingOverride = change.Handling
					rawAllIssues[iss.IssueID] = iss
					if z == zone.Open {
						rawOpenIssues[iss.IssueID] = iss
					}
				}
			case ledger.IssueOpened, ledger.IssueUpdated:
				var iss delivery.Issue
				if err := json.Unmarshal(ev.Data, &iss); err != nil {
					return snap, err
				}
				iss.HandlingOverride = rawAllIssues[iss.IssueID].HandlingOverride
				if z == zone.Open {
					rawOpenIssues[iss.IssueID] = iss
				}
				if prev, exists := rawAllIssues[iss.IssueID]; exists && prev.Zone == zone.Secure && z == zone.Open {
					continue
				}
				rawAllIssues[iss.IssueID] = iss

			case ledger.ReleasePlanned, ledger.ReleaseTestUpdated, ledger.ReleaseDeployed, ledger.ReleaseRolledBack:
				var r delivery.Release
				if err := json.Unmarshal(ev.Data, &r); err != nil {
					return snap, err
				}
				if !(snap.releases[r.ReleaseID].Zone == zone.Secure && z == zone.Open) {
					snap.releases[r.ReleaseID] = r
				}
				if z == zone.Open && r.Zone == zone.Open && r.ReleaseID != "" {
					openReleaseIDs[r.ReleaseID] = true
				}
				s.applyReleaseDecisionReplay(ev.Type, r, snap.resolved, activeWaiveByTarget)
			}
		}
	}
	for rid, rel := range snap.releases {
		if rel.Zone != zone.Open {
			delete(openReleaseIDs, rid)
		}
	}
	secBindings, err := s.readSecureCrossZoneIssueBindings()
	if err != nil {
		return snap, err
	}
	snap.openIssue = delivery.ProjectIssuesForZone(rawOpenIssues, zone.Open, openCaseIDs, openReleaseIDs, nil)
	snap.allIssues = delivery.ProjectIssuesForZone(rawAllIssues, zone.Secure, nil, nil, secBindings)
	return snap, nil
}

func (s *Service) appendGlobalIfSeq(ctx context.Context, z zone.Zone, expectedLastSeq int64, evs ...ledger.Event) error {
	if casStore, ok := s.store.(port.ConditionalLedgerStore); ok {
		_, err := casStore.AppendGlobalIfSeq(ctx, z, expectedLastSeq, evs...)
		return err
	}
	_, err := s.store.AppendGlobal(ctx, z, evs...)
	return err
}

func (s *Service) hasMatchingReleaseDeliverable(ctx context.Context, rel delivery.Release) bool {
	if s.artifacts == nil {
		return true
	}
	contentBytes, _, err := s.artifacts.ReadContent(ctx, rel.Zone, "releases/"+rel.ReleaseID)
	if err != nil || len(contentBytes) == 0 {
		return false
	}
	txt := string(contentBytes)
	if !strings.Contains(txt, "`"+string(rel.State)+"`") {
		return false
	}
	if rel.State == delivery.ReleaseRolledBack && rel.Deployment.RollbackReason != "" {
		return strings.Contains(txt, rel.Deployment.RollbackReason)
	}
	return true
}
