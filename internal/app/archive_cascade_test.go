package app

import (
	"context"
	"encoding/json"
	"os"
	"strings"
	"testing"

	"github.com/sayaya1090/nerv/internal/adapter/store/jsonl"
	"github.com/sayaya1090/nerv/internal/core/caseflow"
	"github.com/sayaya1090/nerv/internal/core/delivery"
	coreledger "github.com/sayaya1090/nerv/internal/core/ledger"
	"github.com/sayaya1090/nerv/internal/core/zone"
)

func mustJSONArchive(t *testing.T, v any) []byte {
	t.Helper()
	b, err := json.Marshal(v)
	if err != nil {
		t.Fatalf("json.Marshal: %v", err)
	}
	return b
}

func TestSetCaseArchivedCascadesToIssuesAndFeedbacks(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	store, err := jsonl.New(t.TempDir())
	if err != nil {
		t.Fatalf("jsonl.New: %v", err)
	}
	s := NewService(store, nil)
	s.stateRoot = t.TempDir()

	c, err := s.OpenCase(ctx, "CASE-ARCH-1", "verify cascading archive", zone.Secure, 10, 1.0)
	if err != nil {
		t.Fatalf("OpenCase: %v", err)
	}
	if _, err := store.AppendCase(ctx, c.ID, coreledger.Event{Type: coreledger.HillMoved, Zone: c.Zone, CaseID: c.ID, Data: mustJSONArchive(t, hillMovedPayload{From: c.State, To: caseflow.Verified})}); err != nil {
		t.Fatalf("mark verified: %v", err)
	}

	otherCase, err := s.OpenCase(ctx, "CASE-OTHER", "unrelated case", zone.Secure, 10, 1.0)
	if err != nil {
		t.Fatalf("OpenCase other: %v", err)
	}

	if err := s.RecordFeedback(ctx, delivery.Feedback{
		FeedbackID:    "FB-CASE-1",
		Channel:       delivery.ChannelQATesting,
		OriginZone:    zone.Secure,
		Reporter:      "tester",
		Summary:       "linked feedback",
		LinkedIssueID: "ISS-CASE-1",
	}); err != nil {
		t.Fatalf("RecordFeedback: %v", err)
	}
	if err := s.RecordFeedback(ctx, delivery.Feedback{
		FeedbackID:    "FB-OTHER",
		Channel:       delivery.ChannelQATesting,
		OriginZone:    zone.Secure,
		Reporter:      "tester",
		Summary:       "unrelated feedback",
		LinkedIssueID: "ISS-OTHER",
	}); err != nil {
		t.Fatalf("RecordFeedback other: %v", err)
	}

	if err := s.OpenIssue(ctx, delivery.Issue{
		IssueID:      "ISS-CASE-1",
		Title:        "issue linked to archived case",
		Kind:         "bug",
		Severity:     delivery.SeverityMedium,
		Status:       delivery.IssueInCase,
		Zone:         zone.Secure,
		ActiveCaseID: c.ID,
		FeedbackIDs:  []string{"FB-CASE-1"},
	}); err != nil {
		t.Fatalf("OpenIssue: %v", err)
	}
	if err := s.OpenIssue(ctx, delivery.Issue{
		IssueID:      "ISS-OTHER",
		Title:        "unrelated issue",
		Kind:         "bug",
		Severity:     delivery.SeverityLow,
		Status:       delivery.IssueInCase,
		Zone:         zone.Secure,
		ActiveCaseID: otherCase.ID,
		FeedbackIDs:  []string{"FB-OTHER"},
	}); err != nil {
		t.Fatalf("OpenIssue other: %v", err)
	}

	// Archive case -> linked issue and feedback must also be archived.
	if _, err := s.SetCaseArchived(ctx, c.ID, true); err != nil {
		t.Fatalf("SetCaseArchived(true): %v", err)
	}
	if !s.GetCaseArchive(c.ID, zone.Secure, zone.Secure).Archived {
		t.Fatalf("expected case %s to be archived", c.ID)
	}
	if !s.GetIssueArchive("ISS-CASE-1", zone.Secure, zone.Secure).Archived {
		t.Fatalf("expected linked issue ISS-CASE-1 to be archived")
	}
	if !s.GetFeedbackArchive("FB-CASE-1", zone.Secure, zone.Secure).Archived {
		t.Fatalf("expected linked feedback FB-CASE-1 to be archived")
	}
	// Strict zone isolation: open reader must not see secure archive metadata.
	if s.GetIssueArchive("ISS-CASE-1", zone.Open, zone.Secure).Archived {
		t.Fatalf("open reader must not see secure issue archive state")
	}
	if s.GetFeedbackArchive("FB-CASE-1", zone.Open, zone.Secure).Archived {
		t.Fatalf("open reader must not see secure feedback archive state")
	}
	// Unrelated items must remain unarchived.
	if s.GetIssueArchive("ISS-OTHER", zone.Secure, zone.Secure).Archived {
		t.Fatalf("unrelated issue ISS-OTHER must not be archived")
	}
	if s.GetFeedbackArchive("FB-OTHER", zone.Secure, zone.Secure).Archived {
		t.Fatalf("unrelated feedback FB-OTHER must not be archived")
	}
	// Issue status should also transition to closed.
	issues, err := s.ListIssues(ctx, zone.Secure)
	if err != nil {
		t.Fatalf("ListIssues: %v", err)
	}
	if issues["ISS-CASE-1"].Status != delivery.IssueClosed {
		t.Fatalf("expected ISS-CASE-1 status closed, got %s", issues["ISS-CASE-1"].Status)
	}

	// Unarchive case -> linked issue and feedback must also be unarchived.
	if _, err := s.SetCaseArchived(ctx, c.ID, false); err != nil {
		t.Fatalf("SetCaseArchived(false): %v", err)
	}
	if s.GetIssueArchive("ISS-CASE-1", zone.Secure, zone.Secure).Archived {
		t.Fatalf("expected ISS-CASE-1 to be unarchived")
	}
	if s.GetFeedbackArchive("FB-CASE-1", zone.Secure, zone.Secure).Archived {
		t.Fatalf("expected FB-CASE-1 to be unarchived")
	}
}

func TestSetReleaseArchivedCascadesToCasesIssuesAndFeedbacks(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	store, err := jsonl.New(t.TempDir())
	if err != nil {
		t.Fatalf("jsonl.New: %v", err)
	}
	s := NewService(store, nil)
	s.stateRoot = t.TempDir()

	// Create finalized cases linked to the release and one unrelated case.
	makeFinalizedCase := func(id string) {
		t.Helper()
		cObj, err := s.OpenCase(ctx, id, "goal "+id, zone.Secure, 10, 1.0)
		if err != nil {
			t.Fatalf("OpenCase %s: %v", id, err)
		}
		if _, err := store.AppendCase(ctx, id, coreledger.Event{Type: coreledger.HillMoved, Zone: zone.Secure, CaseID: id, Data: mustJSONArchive(t, hillMovedPayload{From: cObj.State, To: caseflow.Verified})}); err != nil {
			t.Fatalf("mark verified %s: %v", id, err)
		}
	}
	makeFinalizedCase("CASE-REL-INC")
	makeFinalizedCase("CASE-REL-DEP")
	makeFinalizedCase("CASE-REL-VIA-ISS")
	makeFinalizedCase("CASE-UNRELATED")

	// Feedbacks linked to issues.
	for _, fb := range []delivery.Feedback{
		{FeedbackID: "FB-INC", Channel: delivery.ChannelQATesting, OriginZone: zone.Secure, Reporter: "u", Summary: "inc", LinkedIssueID: "ISS-INC"},
		{FeedbackID: "FB-TGT", Channel: delivery.ChannelQATesting, OriginZone: zone.Secure, Reporter: "u", Summary: "tgt", LinkedIssueID: "ISS-TGT"},
		{FeedbackID: "FB-CASE", Channel: delivery.ChannelQATesting, OriginZone: zone.Secure, Reporter: "u", Summary: "case", LinkedIssueID: "ISS-CASE"},
		{FeedbackID: "FB-UNREL", Channel: delivery.ChannelQATesting, OriginZone: zone.Secure, Reporter: "u", Summary: "unrel", LinkedIssueID: "ISS-UNREL"},
	} {
		if err := s.RecordFeedback(ctx, fb); err != nil {
			t.Fatalf("RecordFeedback %s: %v", fb.FeedbackID, err)
		}
	}

	// Issues linked via IncludedIssue, TargetReleaseID, ActiveCaseID, and one unrelated.
	for _, iss := range []delivery.Issue{
		{IssueID: "ISS-INC", Title: "inc", Kind: "feature", Severity: delivery.SeverityMedium, Status: delivery.IssueReleased, Zone: zone.Secure, FeedbackIDs: []string{"FB-INC"}},
		{IssueID: "ISS-TGT", Title: "tgt", Kind: "bug", Severity: delivery.SeverityHigh, Status: delivery.IssueScheduled, Zone: zone.Secure, TargetReleaseID: "REL-ARCH-1", ActiveCaseID: "CASE-REL-VIA-ISS", FeedbackIDs: []string{"FB-TGT"}},
		{IssueID: "ISS-CASE", Title: "case", Kind: "bug", Severity: delivery.SeverityLow, Status: delivery.IssueVerified, Zone: zone.Secure, ActiveCaseID: "CASE-REL-INC", FeedbackIDs: []string{"FB-CASE"}},
		{IssueID: "ISS-UNREL", Title: "unrel", Kind: "bug", Severity: delivery.SeverityLow, Status: delivery.IssueOpen, Zone: zone.Secure, ActiveCaseID: "CASE-UNRELATED", FeedbackIDs: []string{"FB-UNREL"}},
	} {
		if err := s.OpenIssue(ctx, iss); err != nil {
			t.Fatalf("OpenIssue %s: %v", iss.IssueID, err)
		}
	}

	// Non-finalized (planning / testing) release CAN be archived standalone without cascading to linked cases/issues.
	if _, err := s.PlanRelease(ctx, delivery.Release{
		ReleaseID:     "REL-PLAN-1",
		Version:       "v0.9.0",
		Title:         "planning release",
		Zone:          zone.Secure,
		State:         delivery.ReleaseTesting,
		ReleaseDate:   "2026-12-06",
		IncludedCases: []string{"CASE-REL-INC"},
		IncludedIssue: []string{"ISS-INC"},
		TestSchedule:  []delivery.TestMilestone{{MilestoneID: "m1", Title: "smoke", Status: delivery.MilestonePending}},
		Deployment:    delivery.DeploymentPlan{Environment: "staging", RollbackRef: "v0.8.0"},
	}); err != nil {
		t.Fatalf("PlanRelease planning: %v", err)
	}
	planArch, err := s.SetReleaseArchived(ctx, "REL-PLAN-1", true)
	if err != nil {
		t.Fatalf("expected non-finalized release standalone archive to succeed, got: %v", err)
	}
	if !planArch.Archived || !s.GetReleaseArchive("REL-PLAN-1", zone.Secure, zone.Secure).Archived {
		t.Fatalf("expected REL-PLAN-1 archived")
	}
	if s.GetCaseArchive("CASE-REL-INC", zone.Secure, zone.Secure).Archived || s.GetIssueArchive("ISS-INC", zone.Secure, zone.Secure).Archived {
		t.Fatalf("non-finalized release archive must NOT cascade to linked cases or issues")
	}
	if _, err := s.SetReleaseArchived(ctx, "REL-PLAN-1", false); err != nil {
		t.Fatalf("unarchive REL-PLAN-1: %v", err)
	}
	if s.GetReleaseArchive("REL-PLAN-1", zone.Secure, zone.Secure).Archived {
		t.Fatalf("expected REL-PLAN-1 unarchived")
	}

	// In-flight (deploying) release MUST still reject archive.
	inFlightRel := delivery.Release{
		ReleaseID:   "REL-DEPLOYING-1",
		Version:     "v0.9.1",
		Title:       "deploying release",
		Zone:        zone.Secure,
		State:       delivery.ReleaseDeploying,
		ReleaseDate: "2026-12-06",
		Deployment:  delivery.DeploymentPlan{Environment: "production", RollbackRef: "v0.8.0"},
	}
	if _, err := store.AppendGlobal(ctx, zone.Secure, coreledger.Event{
		Type:  coreledger.ReleasePlanned,
		Zone:  zone.Secure,
		Actor: coreledger.Actor{Kind: "manager", ID: "test"},
		Data:  mustJSONArchive(t, inFlightRel),
	}); err != nil {
		t.Fatalf("AppendGlobal deploying release: %v", err)
	}
	if _, err := s.SetReleaseArchived(ctx, "REL-DEPLOYING-1", true); err == nil {
		t.Fatalf("expected error archiving in-flight deploying release")
	}

	// Finalized (released) release.
	rel := delivery.Release{
		ReleaseID:     "REL-ARCH-1",
		Version:       "v1.0.0",
		Title:         "released",
		Zone:          zone.Secure,
		State:         delivery.ReleaseReleased,
		ReleaseDate:   "2026-12-06",
		IncludedCases: []string{"CASE-REL-INC"},
		IncludedIssue: []string{"ISS-INC"},
		Deployment: delivery.DeploymentPlan{
			DeployCaseID: "CASE-REL-DEP",
		},
	}
	if _, err := store.AppendGlobal(ctx, zone.Secure, coreledger.Event{
		Type:  coreledger.ReleaseDeployed,
		Zone:  zone.Secure,
		Actor: coreledger.Actor{Kind: "manager", ID: "test"},
		Data:  mustJSONArchive(t, rel),
	}); err != nil {
		t.Fatalf("AppendGlobal ReleaseDeployed: %v", err)
	}

	// A running case must block the whole cascade before any writes.
	blocked := rel
	blocked.ReleaseID = "REL-BLOCKED"
	active, err := s.OpenCase(ctx, "CASE-ACTIVE", "working", zone.Secure, 10, 1)
	if err != nil {
		t.Fatal(err)
	}
	blocked.IncludedCases = []string{"CASE-REL-INC", active.ID}
	if _, err := store.AppendGlobal(ctx, rel.Zone, coreledger.Event{Type: coreledger.ReleaseDeployed, Zone: rel.Zone, Data: mustJSONArchive(t, blocked)}); err != nil {
		t.Fatal(err)
	}
	if _, err := s.SetReleaseArchived(ctx, blocked.ReleaseID, true); err == nil || !strings.Contains(err.Error(), active.ID) {
		t.Fatalf("expected named blocking case: %v", err)
	}
	if s.GetCaseArchive("CASE-REL-INC", rel.Zone, rel.Zone).Archived || s.GetReleaseArchive(blocked.ReleaseID, rel.Zone, rel.Zone).Archived || s.GetIssueArchive("ISS-INC", rel.Zone, rel.Zone).Archived {
		t.Fatal("blocked release partially archived")
	}
	// A failed child write must remain observable and the same request retryable.
	flagPath := s.issueArchiveFilePath(zone.Secure, "ISS-INC")
	if err := os.MkdirAll(flagPath, 0700); err != nil {
		t.Fatal(err)
	}
	if _, err := s.SetReleaseArchived(ctx, rel.ReleaseID, true); err == nil || !strings.Contains(err.Error(), "ISS-INC") {
		t.Fatalf("expected failed issue identity: %v", err)
	}
	if s.GetReleaseArchive(rel.ReleaseID, rel.Zone, rel.Zone).Archived {
		t.Fatal("release hidden after partial archive")
	}
	if err := os.Remove(flagPath); err != nil {
		t.Fatal(err)
	}
	// Archive release -> all linked cases, issues, and feedbacks must be archived.
	meta, err := s.SetReleaseArchived(ctx, "REL-ARCH-1", true)
	if err != nil {
		t.Fatalf("SetReleaseArchived(true): %v", err)
	}
	if !meta.Archived || !s.GetReleaseArchive("REL-ARCH-1", zone.Secure, zone.Secure).Archived {
		t.Fatalf("expected release REL-ARCH-1 to be archived")
	}
	if s.GetReleaseArchive("REL-ARCH-1", zone.Open, zone.Secure).Archived {
		t.Fatalf("open reader must not see secure release archive state")
	}
	for _, cid := range []string{"CASE-REL-INC", "CASE-REL-DEP", "CASE-REL-VIA-ISS"} {
		if !s.GetCaseArchive(cid, zone.Secure, zone.Secure).Archived {
			t.Fatalf("expected linked case %s to be archived", cid)
		}
	}
	for _, iid := range []string{"ISS-INC", "ISS-TGT", "ISS-CASE"} {
		if !s.GetIssueArchive(iid, zone.Secure, zone.Secure).Archived {
			t.Fatalf("expected linked issue %s to be archived", iid)
		}
	}
	for _, fid := range []string{"FB-INC", "FB-TGT", "FB-CASE"} {
		if !s.GetFeedbackArchive(fid, zone.Secure, zone.Secure).Archived {
			t.Fatalf("expected linked feedback %s to be archived", fid)
		}
	}
	// Unrelated entities must NOT be archived.
	if s.GetCaseArchive("CASE-UNRELATED", zone.Secure, zone.Secure).Archived {
		t.Fatalf("CASE-UNRELATED must not be archived")
	}
	if s.GetIssueArchive("ISS-UNREL", zone.Secure, zone.Secure).Archived {
		t.Fatalf("ISS-UNREL must not be archived")
	}
	if s.GetFeedbackArchive("FB-UNREL", zone.Secure, zone.Secure).Archived {
		t.Fatalf("FB-UNREL must not be archived")
	}

	// Unarchive release -> linked cases, issues, and feedbacks are unarchived too.
	if _, err := s.SetReleaseArchived(ctx, "REL-ARCH-1", false); err != nil {
		t.Fatalf("SetReleaseArchived(false): %v", err)
	}
	if s.GetReleaseArchive("REL-ARCH-1", zone.Secure, zone.Secure).Archived {
		t.Fatalf("expected REL-ARCH-1 to be unarchived")
	}
	for _, cid := range []string{"CASE-REL-INC", "CASE-REL-DEP", "CASE-REL-VIA-ISS"} {
		if s.GetCaseArchive(cid, zone.Secure, zone.Secure).Archived {
			t.Fatalf("expected linked case %s to be unarchived", cid)
		}
	}
	for _, iid := range []string{"ISS-INC", "ISS-TGT", "ISS-CASE"} {
		if s.GetIssueArchive(iid, zone.Secure, zone.Secure).Archived {
			t.Fatalf("expected linked issue %s to be unarchived", iid)
		}
	}
	for _, fid := range []string{"FB-INC", "FB-TGT", "FB-CASE"} {
		if s.GetFeedbackArchive(fid, zone.Secure, zone.Secure).Archived {
			t.Fatalf("expected linked feedback %s to be unarchived", fid)
		}
	}
}
