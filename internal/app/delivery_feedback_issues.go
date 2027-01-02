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

	"github.com/sayaya1090/nerv/internal/core/delivery"
	"github.com/sayaya1090/nerv/internal/core/ledger"
	"github.com/sayaya1090/nerv/internal/core/zone"
	"github.com/sayaya1090/nerv/internal/port"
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
	return s.openIssue(ctx, iss, true)
}

func (s *Service) openIssue(ctx context.Context, iss delivery.Issue, propose bool) error {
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
	if propose && s.AutoProposeCasesEnabled() && issueEligibleForProposal(iss) {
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
	store          port.LedgerStore
	lastSeq        int64
	fileSize       int64
	hasFileSize    bool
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
	if cache == nil || cache.store != s.store {
		cache = &zoneIssueCache{
			store:          s.store,
			rawIssues:      make(map[string]delivery.Issue),
			openReleaseIDs: make(map[string]bool),
		}
		s.issueCache[targetZone] = cache
	}
	curSize, hasSize := s.globalLedgerFileSize(targetZone)
	if cache.hasFileSize && (!hasSize || curSize < cache.fileSize) {
		cache.lastSeq = 0
		cache.fileSize = 0
		cache.hasFileSize = false
		cache.rawIssues = make(map[string]delivery.Issue)
		cache.openReleaseIDs = make(map[string]bool)
	}
	evs, err := s.store.ReadGlobal(ctx, readerZone, targetZone, cache.lastSeq)
	if err != nil {
		return nil, nil, err
	}
	if cache.lastSeq > 0 && len(evs) > 0 && evs[0].Seq > 0 && evs[0].Seq <= cache.lastSeq {
		cache.lastSeq = 0
		cache.rawIssues = make(map[string]delivery.Issue)
		cache.openReleaseIDs = make(map[string]bool)
		evs, err = s.store.ReadGlobal(ctx, readerZone, targetZone, 0)
		if err != nil {
			return nil, nil, err
		}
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
			if prev, ok := cache.rawIssues[iss.IssueID]; ok {
				iss.OriginalBody = prev.OriginalBody
			} else {
				iss.OriginalBody = iss.Body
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
	if hasSize {
		cache.fileSize = curSize
		cache.hasFileSize = true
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
