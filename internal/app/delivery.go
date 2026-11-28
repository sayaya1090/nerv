package app

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"time"

	"github.com/sayaya1090/nerv/internal/core/caseflow"
	"github.com/sayaya1090/nerv/internal/core/delivery"
	"github.com/sayaya1090/nerv/internal/core/ledger"
	"github.com/sayaya1090/nerv/internal/core/zone"
	"github.com/sayaya1090/nerv/internal/port"
)

// RecordFeedback stores an inbound customer or operational feedback signal in its Zone's global ledger.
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
	if fb.CreatedAt == "" {
		fb.CreatedAt = time.Now().Format(time.RFC3339)
	}
	b, err := json.Marshal(fb)
	if err != nil {
		return err
	}
	_, err = s.store.AppendGlobal(ctx, fb.OriginZone, ledger.Event{
		Type:  ledger.FeedbackRecorded,
		Zone:  fb.OriginZone,
		Actor: ledger.Actor{Kind: "manager", ID: fb.Reporter},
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

// OpenIssue creates a tracked Issue in the target Zone's global ledger.
func (s *Service) OpenIssue(ctx context.Context, iss delivery.Issue) error {
	if iss.Status == "" {
		iss.Status = delivery.IssueOpen
	}
	if iss.CreatedAt == "" {
		iss.CreatedAt = time.Now().Format(time.RFC3339)
	}
	if err := delivery.ValidateIssue(iss); err != nil {
		return err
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

// UpdateIssue updates an existing Issue (status, linked Case, linked Feedback, target Release).
func (s *Service) UpdateIssue(ctx context.Context, iss delivery.Issue) error {
	if err := delivery.ValidateIssue(iss); err != nil {
		return err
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

// ListIssues reconstructs all tracked Issues visible to readerZone.
func (s *Service) ListIssues(ctx context.Context, readerZone zone.Zone) (map[string]delivery.Issue, error) {
	zones := []zone.Zone{zone.Open}
	if readerZone == zone.Secure {
		zones = []zone.Zone{zone.Secure, zone.Open}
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
	return s.publishReleaseDeliverable(ctx, rel, 1)
}

// UpdateReleaseMilestone updates a test milestone status/evidence on a Release and refreshes its Hub deliverable.
func (s *Service) UpdateReleaseMilestone(
	ctx context.Context,
	releaseID, milestoneID string,
	status delivery.MilestoneStatus,
	artifactURI string,
) (delivery.Release, string, error) {
	rels, err := s.ListReleases(ctx, zone.Secure)
	if err != nil {
		return delivery.Release{}, "", err
	}
	rel, ok := rels[releaseID]
	if !ok {
		return delivery.Release{}, "", fmt.Errorf("release %q not found", releaseID)
	}
	if !status.Valid() {
		return delivery.Release{}, "", fmt.Errorf("invalid milestone status %q", status)
	}
	found := false
	for i := range rel.TestSchedule {
		if rel.TestSchedule[i].MilestoneID == milestoneID {
			rel.TestSchedule[i].Status = status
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
		Actor: ledger.Actor{Kind: "seat", ID: "qa-release"},
		Data:  b,
	}); err != nil {
		return delivery.Release{}, "", err
	}
	uri, err := s.publishReleaseDeliverable(ctx, rel, 2)
	return rel, uri, err
}

// ExportReleaseDeliverable writes the human-readable Markdown release & test schedule deliverable to outPath.
func (s *Service) ExportReleaseDeliverable(ctx context.Context, releaseID, outPath string) (delivery.ReadinessReport, error) {
	rels, err := s.ListReleases(ctx, zone.Secure)
	if err != nil {
		return delivery.ReadinessReport{}, err
	}
	rel, ok := rels[releaseID]
	if !ok {
		return delivery.ReadinessReport{}, fmt.Errorf("release %q not found", releaseID)
	}
	issues, err := s.ListIssues(ctx, zone.Secure)
	if err != nil {
		return delivery.ReadinessReport{}, err
	}
	md := delivery.RenderReleaseMarkdown(rel, issues)
	if err := os.MkdirAll(filepath.Dir(outPath), 0o755); err != nil {
		return delivery.ReadinessReport{}, err
	}
	if err := os.WriteFile(outPath, []byte(md), 0o644); err != nil {
		return delivery.ReadinessReport{}, err
	}
	return rel.CheckReadiness(issues), nil
}

// ListReleases reconstructs all Releases visible to readerZone.
func (s *Service) ListReleases(ctx context.Context, readerZone zone.Zone) (map[string]delivery.Release, error) {
	zones := []zone.Zone{zone.Open}
	if readerZone == zone.Secure {
		zones = []zone.Zone{zone.Secure, zone.Open}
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
				rels[r.ReleaseID] = r
			}
		}
	}
	return rels, nil
}

// OrderedInbox returns pending DecisionItems sorted deterministically by (CaseID, DecisionID)
// so human operators can act by 1-based index (#1, #2, ...) in CLI and Web UI.
func (s *Service) OrderedInbox(ctx context.Context) ([]DashboardRow, []caseflow.DecisionItem, error) {
	rows, inbox, err := s.Dashboard(ctx)
	if err != nil {
		return nil, nil, err
	}
	slices.SortFunc(inbox, func(a, b caseflow.DecisionItem) int {
		if a.CaseID != b.CaseID {
			if a.CaseID < b.CaseID {
				return -1
			}
			return 1
		}
		if a.DecisionID < b.DecisionID {
			return -1
		}
		if a.DecisionID > b.DecisionID {
			return 1
		}
		return 0
	})
	return rows, inbox, nil
}

func (s *Service) publishReleaseDeliverable(ctx context.Context, rel delivery.Release, ver int) (string, error) {
	if s.artifacts == nil {
		return "", nil
	}
	issues, err := s.ListIssues(ctx, rel.Zone)
	if err != nil {
		return "", err
	}
	md := delivery.RenderReleaseMarkdown(rel, issues)
	uri := "releases/" + rel.ReleaseID
	rec := port.ArtifactRecord{
		ArtifactURI:       uri,
		Version:           ver,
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
	return fmt.Sprintf("%s@v%d", uri, ver), nil
}
