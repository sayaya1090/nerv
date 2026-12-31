package app

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/sayaya1090/nerv/internal/core/caseflow"
	"github.com/sayaya1090/nerv/internal/core/delivery"
)

func TestSelfDeploymentGatesAgentVerification(t *testing.T) {
	ctx := t.Context()
	s, _, c := runningSoakCase(t, true)
	rels, err := s.ListReleases(ctx, c.Zone)
	if err != nil {
		t.Fatal(err)
	}
	r := rels[c.VerificationTarget.ReleaseID]
	soak := r.TestSchedule[0]
	soak.Status = delivery.MilestonePending
	soak.VerificationCaseID = ""
	deploy := delivery.TestMilestone{StageID: soak.StageID, MilestoneID: "rollout-live", Mode: delivery.MilestoneModeScript, Script: "tools/rollout.sh", Detached: true, Status: delivery.MilestoneRunning}
	retro := soak
	retro.MilestoneID = "post-release-retro"
	r.Policy = &delivery.ReleasePolicy{SelfDeployID: deploy.MilestoneID, SoakID: soak.MilestoneID}
	r.TestSchedule = []delivery.TestMilestone{soak, deploy, retro}
	r.TestSchedule[1].Status = delivery.MilestoneFailed
	retryReleaseEvent(t, s, r)
	if err := s.RecoverReleaseTests(ctx); err != nil {
		t.Fatalf("automatic redeploy after failure: %v", err)
	}
	r.TestSchedule[1].Status = delivery.MilestoneRunning
	retryReleaseEvent(t, s, r)
	if err := s.StartReleaseTests(ctx, r.ReleaseID, false); err != nil {
		t.Fatal(err)
	}
	if _, _, err := s.RunReleaseAgentVerificationMilestone(ctx, r.ReleaseID, soak.MilestoneID, true); !errors.Is(err, ErrInvalidReleaseState) {
		t.Fatalf("force bypassed deployment: %v", err)
	}
	if err := s.RecoverReleaseTests(ctx); err != nil {
		t.Fatal(err)
	}
	if ids, err := s.store.ListCases(ctx); err != nil || len(ids) != 1 {
		t.Fatalf("premature case %v %v", ids, err)
	}
	receipt := s.scriptReceiptPath(r.ReleaseID, deploy.MilestoneID)
	if err := os.MkdirAll(filepath.Dir(receipt), 0700); err != nil {
		t.Fatal(err)
	}
	write := func(sha string) {
		t.Helper()
		if err := os.WriteFile(receipt, []byte(`{"status":"passed","candidate_sha":"`+sha+`"}`), 0600); err != nil {
			t.Fatal(err)
		}
	}
	write(strings.Repeat("b", 40))
	if err := s.RecoverAgentVerifications(ctx); err == nil {
		t.Fatal("accepted stale receipt")
	}
	if ids, _ := s.store.ListCases(ctx); len(ids) != 1 {
		t.Fatal(ids)
	}
	write(r.Deployment.CandidateSHA)
	for range 2 {
		if err := s.RecoverAgentVerifications(ctx); err != nil {
			t.Fatal(err)
		}
	}
	rels, err = s.ListReleases(ctx, c.Zone)
	if err != nil {
		t.Fatal(err)
	}
	ms := rels[r.ReleaseID].TestSchedule
	if ms[1].VerifiedSHA != r.Deployment.CandidateSHA || ms[0].VerificationCaseID == ms[2].VerificationCaseID {
		t.Fatal(ms)
	}
	if ms[0].Status != delivery.MilestoneRunning || ms[0].VerificationCaseID == "" || ms[2].Status != delivery.MilestonePending || ms[2].VerificationCaseID != "" {
		t.Fatal(ms)
	}
	if _, _, err := s.RunReleaseAgentVerificationMilestone(ctx, r.ReleaseID, retro.MilestoneID, true); !errors.Is(err, ErrInvalidReleaseState) {
		t.Fatalf("retro before soak: %v", err)
	}
	passed := rels[r.ReleaseID]
	passed.TestSchedule[0].Status = delivery.MilestonePassed
	passed.TestSchedule[0].VerifiedSHA = strings.Repeat("b", 40)
	if checkMilestoneUpstream(passed, retro) == nil {
		t.Fatal("stale soak")
	}
	passed.TestSchedule[0].VerifiedSHA = r.Deployment.CandidateSHA
	retryReleaseEvent(t, s, passed)
	for range 2 {
		if err := s.RecoverAgentVerifications(ctx); err != nil {
			t.Fatal(err)
		}
	}
	rels, err = s.ListReleases(ctx, c.Zone)
	if err != nil {
		t.Fatal(err)
	}
	ms = rels[r.ReleaseID].TestSchedule
	if ms[0].VerificationCaseID == ms[2].VerificationCaseID || ms[0].Status != delivery.MilestonePassed {
		t.Fatal(ms)
	}
	if ms[2].Status != delivery.MilestoneRunning || ms[2].VerificationCaseID == "" {
		t.Fatal(ms[2])
	}
	if ids, _ := s.store.ListCases(ctx); len(ids) != 3 {
		t.Fatalf("duplicate cases %v", ids)
	}
	// A reset can retain the candidate SHA. Its previous receipt cannot unlock it.
	r.TestSchedule[1].Status = delivery.MilestonePending
	retryReleaseEvent(t, s, r)
	write(r.Deployment.CandidateSHA)
	if _, ok, err := s.ReconcileScriptReceipt(ctx, r.ReleaseID, deploy.MilestoneID); ok || !errors.Is(err, ErrInvalidReleaseState) {
		t.Fatalf("reset: %v %v", ok, err)
	}
}

func TestSelfDeploymentRejectsPrematureObservation(t *testing.T) {
	ctx := t.Context()
	s, _, c := runningSoakCase(t, true)
	rels, err := s.ListReleases(ctx, c.Zone)
	if err != nil {
		t.Fatal(err)
	}
	r := rels[c.VerificationTarget.ReleaseID]
	m := r.TestSchedule[0]
	r.Policy = nil // historical plan without a policy snapshot
	r.TestSchedule = append(r.TestSchedule, delivery.TestMilestone{StageID: m.StageID, MilestoneID: "post-prod-self-deploy", Script: "scripts/nerv-self-deploy.sh", Status: delivery.MilestoneRunning})
	retryReleaseEvent(t, s, r)
	caller := WithMCPCallerScope(ctx, MCPCallerScope{CaseID: c.ID, VerificationTarget: c.VerificationTarget})
	checks := []delivery.ChecklistItem{{ID: "observe", Label: "Observe", Checked: true}}
	_, _, err = s.UpdateReleaseMilestoneWithMeta(caller, r.ReleaseID, m.MilestoneID, delivery.MilestonePassed, "", "", "agent:qa-soak", &MilestoneMetaPatch{Checklist: &checks, AddComment: "old binary"})
	if !errors.Is(err, errSelfDeployPending) {
		t.Fatal(err)
	}
	events, err := s.store.ReadCase(ctx, c.ID, 0)
	if err != nil || pendingVerification(events) != nil {
		t.Fatalf("premature result queued for replay: %v", err)
	}
}

func TestSelfDeploymentGateScope(t *testing.T) {
	r := delivery.Release{Deployment: delivery.DeploymentPlan{CandidateSHA: strings.Repeat("a", 40)}, TestSchedule: []delivery.TestMilestone{{StageID: "post", MilestoneID: "custom", Script: "scripts/nerv-self-deploy.sh", Status: delivery.MilestonePassed, VerifiedSHA: strings.Repeat("b", 40)}}}
	m := delivery.TestMilestone{StageID: "post", Mode: delivery.MilestoneModeAgentAuto}
	if err := checkMilestoneUpstream(r, m); !errors.Is(err, ErrInvalidReleaseState) {
		t.Fatal("wrong candidate unlocked verification")
	}
	m.StageID = "other"
	if err := checkMilestoneUpstream(r, m); err != nil {
		t.Fatal(err)
	}
	m.StageID = "post"
	r.TestSchedule[0].Script = "scripts/unrelated.sh"
	if err := checkMilestoneUpstream(r, m); err != nil {
		t.Fatal(err)
	}
}

func TestVerificationRecoveryIsNotACodeFailure(t *testing.T) {
	ctx := t.Context()
	s, c, r, _ := restartVerification(t, func(a *verificationAttempt) { a.Retry = maxVerificationResumes })
	if err := s.RecoverAgentVerifications(ctx); err != nil {
		t.Fatal(err)
	}
	rels, err := s.ListReleases(ctx, r.Zone)
	if err != nil {
		t.Fatal(err)
	}
	m := rels[r.ReleaseID].TestSchedule[0]
	if m.VerificationRecovery == "" || m.Status != delivery.MilestoneFailed {
		t.Fatal(m)
	}
	fresh, err := s.LoadCase(ctx, c.ID)
	if err != nil || len(fresh.Decisions) != 1 {
		t.Fatalf("missing recovery decision %v", err)
	}
	if n, err := s.AutoRequestReleaseFailureTriage(ctx, r.ReleaseID, nil); err != nil || n != 0 {
		t.Fatalf("duplicate triage %d %v", n, err)
	}
	card := caseflow.DecisionItem{Kind: caseflow.KindReleaseFailureTriage, RefID: r.ReleaseID + ":" + m.MilestoneID}
	if !s.IsReleaseFailureTriageStale(card, rels, nil) {
		t.Fatal("stale action still available")
	}
	if _, err := s.ExecuteReleaseFailureTriageAction(ctx, card, "create_fix_case"); !errors.Is(err, ErrInvalidReleaseState) {
		t.Fatal(err)
	}
	if ids, _ := s.store.ListCases(ctx); len(ids) != 1 {
		t.Fatal(ids)
	}
	// An actual failed verification still needs triage.
	r.TestSchedule[0].Status = delivery.MilestoneFailed
	retryReleaseEvent(t, s, r)
	if n, err := s.AutoRequestReleaseFailureTriage(ctx, r.ReleaseID, nil); err != nil || n != 1 {
		t.Fatalf("missing failure triage %d %v", n, err)
	}
}
