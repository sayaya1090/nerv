package app

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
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
	ErrWaiveApprovalRequired = errors.New("waived milestone requires a resolved approve_waive decision_id")
	ErrCrossZoneIDCollision  = errors.New("entity id already exists in a higher security zone")
	ErrReleaseFinalized      = errors.New("cannot mutate test milestones of an already released or rolled_back release")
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

// OpenIssue creates a tracked Issue in the target Zone's global ledger, preventing open->secure ID collisions.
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
	b, err := json.Marshal(iss)
	if err != nil {
		return err
	}
	_, err = s.store.AppendGlobal(ctx, iss.Zone, ledger.Event{
		Type:  ledger.IssueOpened,
		Zone:  iss.Zone,
		Actor: ledger.Actor{Kind: "manager", ID: "local"},
		Data:  b,
	})
	return err
}

// UpdateIssue updates an existing Issue without crossing Zones.
func (s *Service) UpdateIssue(ctx context.Context, iss delivery.Issue) error {
	if err := delivery.ValidateIssue(iss); err != nil {
		return err
	}
	existing, err := s.ListIssues(ctx, zone.Secure)
	if err != nil {
		return err
	}
	if prev, exists := existing[iss.IssueID]; exists && prev.Zone != iss.Zone {
		return fmt.Errorf("%w: issue %s belongs to zone %s", ErrCrossZoneIDCollision, iss.IssueID, prev.Zone)
	}
	b, err := json.Marshal(iss)
	if err != nil {
		return err
	}
	_, err = s.store.AppendGlobal(ctx, iss.Zone, ledger.Event{
		Type:  ledger.IssueUpdated,
		Zone:  iss.Zone,
		Actor: ledger.Actor{Kind: "coordinator", ID: "nerv"},
		Data:  b,
	})
	return err
}

// ListIssues reconstructs all tracked Issues visible to readerZone, ensuring open events never overwrite secure entries.
func (s *Service) ListIssues(ctx context.Context, readerZone zone.Zone) (map[string]delivery.Issue, error) {
	zones := []zone.Zone{zone.Open}
	if readerZone == zone.Secure {
		// Read Open first, then Secure, and guard against cross-zone overwrite!
		zones = []zone.Zone{zone.Open, zone.Secure}
	}
	issues := make(map[string]delivery.Issue)
	for _, z := range zones {
		evs, err := s.store.ReadGlobal(ctx, readerZone, z, 0)
		if err != nil {
			return nil, err
		}
		for _, ev := range evs {
			if ev.Type == ledger.IssueOpened || ev.Type == ledger.IssueUpdated {
				var iss delivery.Issue
				if err := json.Unmarshal(ev.Data, &iss); err != nil {
					return nil, err
				}
				if prev, exists := issues[iss.IssueID]; exists && prev.Zone == zone.Secure && z == zone.Open {
					continue
				}
				issues[iss.IssueID] = iss
			}
		}
	}
	return issues, nil
}

// PlanRelease records a Release plan & test schedule and publishes its initial Markdown deliverable to Artifact Hub.
func (s *Service) PlanRelease(ctx context.Context, rel delivery.Release) (string, error) {
	if rel.State == "" {
		rel.State = delivery.ReleasePlanning
	}
	if err := delivery.ValidateRelease(rel); err != nil {
		return "", err
	}
	existing, err := s.ListReleases(ctx, zone.Secure)
	if err != nil {
		return "", err
	}
	if prev, exists := existing[rel.ReleaseID]; exists && prev.Zone != rel.Zone {
		return "", fmt.Errorf("%w: release %s exists in zone %s", ErrCrossZoneIDCollision, rel.ReleaseID, prev.Zone)
	}
	b, err := json.Marshal(rel)
	if err != nil {
		return "", err
	}
	if _, err := s.store.AppendGlobal(ctx, rel.Zone, ledger.Event{
		Type:  ledger.ReleasePlanned,
		Zone:  rel.Zone,
		Actor: ledger.Actor{Kind: "manager", ID: "local"},
		Data:  b,
	}); err != nil {
		return "", err
	}
	return s.publishReleaseDeliverable(ctx, rel)
}

// UpdateReleaseMilestone updates a test milestone status/evidence on a non-finalized Release,
// enforcing resolved approve_waive decisions when status == waived, and publishes version N+1!
func (s *Service) UpdateReleaseMilestone(
	ctx context.Context,
	releaseID, milestoneID string,
	status delivery.MilestoneStatus,
	artifactURI, waiveDecisionID, actorID string,
) (delivery.Release, string, error) {
	rels, err := s.ListReleases(ctx, zone.Secure)
	if err != nil {
		return delivery.Release{}, "", err
	}
	rel, ok := rels[releaseID]
	if !ok {
		return delivery.Release{}, "", fmt.Errorf("release %q not found", releaseID)
	}
	if !rel.State.CanUpdateMilestones() {
		return delivery.Release{}, "", fmt.Errorf("%w: %s is %s", ErrReleaseFinalized, releaseID, rel.State)
	}
	if !status.Valid() {
		return delivery.Release{}, "", fmt.Errorf("invalid milestone status %q", status)
	}
	if status == delivery.MilestoneWaived {
		resolved, rErr := s.AllResolvedDecisions(ctx)
		if rErr != nil {
			return delivery.Release{}, "", rErr
		}
		if waiveDecisionID == "" || resolved[waiveDecisionID] != "approve_waive" {
			return delivery.Release{}, "", fmt.Errorf("%w: decision_id=%q", ErrWaiveApprovalRequired, waiveDecisionID)
		}
	}
	if strings.TrimSpace(actorID) == "" {
		actorID = "local"
	}

	found := false
	for i := range rel.TestSchedule {
		if rel.TestSchedule[i].MilestoneID == milestoneID {
			rel.TestSchedule[i].Status = status
			rel.TestSchedule[i].WaiveDecisionID = waiveDecisionID
			if artifactURI != "" {
				rel.TestSchedule[i].ArtifactURI = artifactURI
			}
			if status == delivery.MilestonePassed || status == delivery.MilestoneWaived {
				rel.TestSchedule[i].CompletedAt = time.Now().Format(time.RFC3339)
			}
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
	if _, err := s.store.AppendGlobal(ctx, rel.Zone, ledger.Event{
		Type:  ledger.ReleaseTestUpdated,
		Zone:  rel.Zone,
		Actor: ledger.Actor{Kind: "manager", ID: actorID},
		Data:  b,
	}); err != nil {
		return delivery.Release{}, "", err
	}
	uri, err := s.publishReleaseDeliverable(ctx, rel)
	return rel, uri, err
}

// DeployRelease verifies full CheckReadiness (including resolved deploy_approve decision for production)
// and emits release.deployed to the global ledger.
func (s *Service) DeployRelease(ctx context.Context, releaseID, candidateSHA string) (delivery.Release, error) {
	rels, err := s.ListReleases(ctx, zone.Secure)
	if err != nil {
		return delivery.Release{}, err
	}
	rel, ok := rels[releaseID]
	if !ok {
		return delivery.Release{}, fmt.Errorf("release %q not found", releaseID)
	}
	issues, err := s.ListIssues(ctx, rel.Zone)
	if err != nil {
		return delivery.Release{}, err
	}
	resolved, err := s.AllResolvedDecisions(ctx)
	if err != nil {
		return delivery.Release{}, err
	}
	rep := rel.CheckReadiness(issues, resolved)
	if !rep.Ready {
		return rel, fmt.Errorf("%w: %s", delivery.ErrReleaseNotReady, strings.Join(rep.Blockers, "; "))
	}
	rel.State = delivery.ReleaseReleased
	if candidateSHA != "" {
		rel.Deployment.CandidateSHA = candidateSHA
	}
	b, err := json.Marshal(rel)
	if err != nil {
		return delivery.Release{}, err
	}
	if _, err := s.store.AppendGlobal(ctx, rel.Zone, ledger.Event{
		Type:  ledger.ReleaseDeployed,
		Zone:  rel.Zone,
		Actor: ledger.Actor{Kind: "manager", ID: "local"},
		Data:  b,
	}); err != nil {
		return delivery.Release{}, err
	}
	_, _ = s.publishReleaseDeliverable(ctx, rel)
	return rel, nil
}

// RollbackRelease transitions a Release to rolled_back and records release.rolled_back.
func (s *Service) RollbackRelease(ctx context.Context, releaseID, reason string) (delivery.Release, error) {
	rels, err := s.ListReleases(ctx, zone.Secure)
	if err != nil {
		return delivery.Release{}, err
	}
	rel, ok := rels[releaseID]
	if !ok {
		return delivery.Release{}, fmt.Errorf("release %q not found", releaseID)
	}
	rel.State = delivery.ReleaseRolledBack
	b, err := json.Marshal(rel)
	if err != nil {
		return delivery.Release{}, err
	}
	_, err = s.store.AppendGlobal(ctx, rel.Zone, ledger.Event{
		Type:  ledger.ReleaseRolledBack,
		Zone:  rel.Zone,
		Actor: ledger.Actor{Kind: "manager", ID: "local"},
		Data:  b,
	})
	return rel, err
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
	md := delivery.RenderReleaseMarkdown(rel, issues, resolved)
	if err := os.MkdirAll(filepath.Dir(outPath), 0o700); err != nil {
		return delivery.ReadinessReport{}, err
	}
	if err := os.WriteFile(outPath, []byte(md), 0o600); err != nil {
		return delivery.ReadinessReport{}, err
	}
	return rel.CheckReadiness(issues, resolved), nil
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

// AllResolvedDecisions collects decision_id -> selected_option across all Case ledgers for cross-entity gates.
func (s *Service) AllResolvedDecisions(ctx context.Context) (map[string]string, error) {
	ids, err := s.store.ListCases(ctx)
	if err != nil {
		return nil, err
	}
	resolved := make(map[string]string)
	for _, cid := range ids {
		c, err := s.LoadCase(ctx, cid)
		if err != nil {
			return nil, err
		}
		for decID, d := range c.Decisions {
			if d.Resolved && d.SelectedOption != "" {
				resolved[decID] = d.SelectedOption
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
		Title:             fmt.Sprintf("%s (%s) 릴리즈·테스트·배포 계획서", rel.Version, rel.Title),
		Kind:              "markdown_deliverable",
		Canonical:         true,
		ProducerSeat:      "release-coordinator",
		ProducerArchetype: "qa-release",
		OriginZone:        rel.Zone,
		DerivedFrom:       []string{},
		Content:           md,
	}
	if err := s.artifacts.Publish(ctx, rec); err != nil {
		return "", err
	}
	latest, found, err := s.artifacts.Lookup(ctx, rel.Zone, uri)
	if err == nil && found {
		return fmt.Sprintf("%s@v%d", uri, latest.Version), nil
	}
	return uri + "@v1", nil
}
