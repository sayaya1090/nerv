package app_test

import (
	"context"
	"encoding/json"
	"slices"
	"testing"

	"github.com/sayaya1090/nerv/internal/adapter/store/jsonl"
	"github.com/sayaya1090/nerv/internal/app"
	"github.com/sayaya1090/nerv/internal/core/caseflow"
	"github.com/sayaya1090/nerv/internal/core/delivery"
	"github.com/sayaya1090/nerv/internal/core/ledger"
	"github.com/sayaya1090/nerv/internal/core/zone"
)

func TestReleaseDecisions_CaseLessAutoDeployApproveAndDeploy(t *testing.T) {
	ctx := context.Background()
	st, err := jsonl.New(t.TempDir())
	if err != nil {
		t.Fatalf("jsonl.New: %v", err)
	}
	svc := app.NewService(st, nil)
	if _, err := svc.UpsertProject(ctx, delivery.Project{ProjectID: "stg", Name: "Staging", RepoID: "repo-1", Zone: zone.Secure, DefaultEnvironment: delivery.EnvStaging}); err != nil {
		t.Fatalf("UpsertProject(stg): %v", err)
	}
	if _, err := svc.UpsertProject(ctx, delivery.Project{ProjectID: "prod", Name: "Production", RepoID: "repo-1", Zone: zone.Secure, DefaultEnvironment: delivery.EnvProduction, UpstreamTargets: []string{"stg"}}); err != nil {
		t.Fatalf("UpsertProject(prod): %v", err)
	}

	sha := "aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa"
	rel := delivery.Release{
		ReleaseID: "REL-CASELESS-1",
		Version:   "v1.0.1",
		Title:     "Hotfix without cases",
		Zone:      zone.Secure,
		ProjectID: "stg",
		TargetIDs: []string{"stg", "prod"},
		State:     delivery.ReleaseTesting,
		TestSchedule: []delivery.TestMilestone{
			{MilestoneID: "stg-check", StageID: "stg", Title: "Staging check", Status: delivery.MilestonePassed, VerifiedSHA: sha},
			{MilestoneID: "prod-check", StageID: "prod", Title: "Prod check", Status: delivery.MilestonePassed, VerifiedSHA: sha},
		},
		Deployment: delivery.DeploymentPlan{
			Environment:  delivery.EnvProduction,
			CandidateSHA: sha,
		},
	}
	raw, _ := json.Marshal(rel)
	if _, err := st.AppendGlobal(ctx, zone.Secure, ledger.Event{
		Type:  ledger.ReleasePlanned,
		Zone:  zone.Secure,
		Actor: ledger.Actor{Kind: "manager", ID: "test"},
		Data:  raw,
	}); err != nil {
		t.Fatalf("AppendGlobal: %v", err)
	}

	// 1. AutoPromoteNonProdStages promotes staging and auto-issues deploy_approve on global ledger without any case_id.
	updated, promoted, err := svc.AutoPromoteNonProdStages(ctx, "REL-CASELESS-1", nil)
	if err != nil {
		t.Fatalf("AutoPromoteNonProdStages: %v", err)
	}
	if len(promoted) != 1 || promoted[0] != "stg" {
		t.Fatalf("expected stg auto-promoted, got %v", promoted)
	}
	decID := updated.Deployment.DeployDecisionID
	if decID == "" {
		t.Fatalf("expected deploy_decision_id set on case-less release")
	}

	// 2. Verify global decision has empty CaseID and no abort_case system action.
	_, inbox, err := svc.OrderedInbox(ctx)
	if err != nil {
		t.Fatalf("OrderedInbox: %v", err)
	}
	var found *caseflow.DecisionItem
	for i := range inbox {
		if inbox[i].DecisionID == decID {
			found = &inbox[i]
			break
		}
	}
	if found == nil {
		t.Fatalf("expected %q in OrderedInbox, got %+v", decID, inbox)
	}
	if found.CaseID != "" {
		t.Fatalf("expected empty CaseID for release deploy_approve, got %q", found.CaseID)
	}
	if slices.Contains(found.SystemActions, "abort_case") {
		t.Fatalf("deploy_approve must not expose abort_case, got %v", found.SystemActions)
	}

	// 3. Inspect evidence and resolve with one-time token using empty caseID.
	receipt, err := svc.InspectDecisionEvidence(ctx, "", decID, "web:mgr")
	if err != nil {
		t.Fatalf("InspectDecisionEvidence: %v", err)
	}
	if err := svc.ResolveDecisionVerified(ctx, "", decID, "approve_deploy", receipt.EvidenceToken, "web:mgr"); err != nil {
		t.Fatalf("ResolveDecisionVerified: %v", err)
	}

	// 4. Deploy production stage succeeds.
	deployed, err := svc.DeployReleaseStage(ctx, "REL-CASELESS-1", sha, "prod")
	if err != nil {
		t.Fatalf("DeployReleaseStage(prod): %v", err)
	}
	if deployed.StageStates["prod"] != delivery.ReleaseReleased || deployed.State != delivery.ReleaseReleased {
		t.Fatalf("expected prod & release released, got stage=%v state=%v", deployed.StageStates, deployed.State)
	}
}

func TestReleaseDecisions_CaseLessMilestoneWaive(t *testing.T) {
	ctx := context.Background()
	st, err := jsonl.New(t.TempDir())
	if err != nil {
		t.Fatalf("jsonl.New: %v", err)
	}
	svc := app.NewService(st, nil)

	sha := "bbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbb"
	rel := delivery.Release{
		ReleaseID: "REL-WAIVE-1",
		Version:   "v1.0.2",
		Title:     "Waive without case",
		Zone:      zone.Secure,
		State:     delivery.ReleaseTesting,
		TestSchedule: []delivery.TestMilestone{
			{MilestoneID: "e2e", Title: "E2E", Status: delivery.MilestoneFailed},
		},
		Deployment: delivery.DeploymentPlan{
			Environment:  delivery.EnvStaging,
			CandidateSHA: sha,
		},
	}
	raw, _ := json.Marshal(rel)
	if _, err := st.AppendGlobal(ctx, zone.Secure, ledger.Event{
		Type:  ledger.ReleasePlanned,
		Zone:  zone.Secure,
		Actor: ledger.Actor{Kind: "manager", ID: "test"},
		Data:  raw,
	}); err != nil {
		t.Fatalf("AppendGlobal: %v", err)
	}

	decID := "dec_waive_REL-WAIVE-1_e2e"
	if err := svc.RequestMilestoneWaive(ctx, "", decID, "REL-WAIVE-1", "e2e", "emergency hotfix"); err != nil {
		t.Fatalf("RequestMilestoneWaive: %v", err)
	}
	decs, err := svc.GlobalDecisions(ctx)
	if err != nil {
		t.Fatalf("GlobalDecisions: %v", err)
	}
	d, ok := decs[decID]
	if !ok || d.CaseID != "" || slices.Contains(d.SystemActions, "abort_case") {
		t.Fatalf("unexpected milestone_waive decision: %+v (ok=%v)", d, ok)
	}

	receipt, err := svc.InspectDecisionEvidence(ctx, "", decID, "web:mgr")
	if err != nil {
		t.Fatalf("InspectDecisionEvidence: %v", err)
	}
	if err := svc.ResolveDecisionVerified(ctx, "", decID, "approve_waive", receipt.EvidenceToken, "web:mgr"); err != nil {
		t.Fatalf("ResolveDecisionVerified: %v", err)
	}

	updated, _, err := svc.UpdateReleaseMilestone(ctx, "REL-WAIVE-1", "e2e", delivery.MilestoneWaived, "", decID, "manager:local")
	if err != nil {
		t.Fatalf("UpdateReleaseMilestone(waived): %v", err)
	}
	if updated.TestSchedule[0].Status != delivery.MilestoneWaived {
		t.Fatalf("expected waived status, got %q", updated.TestSchedule[0].Status)
	}
}

func TestReleaseDecisions_LegacyCaseStreamDeployApproveCompatible(t *testing.T) {
	ctx := context.Background()
	st, err := jsonl.New(t.TempDir())
	if err != nil {
		t.Fatalf("jsonl.New: %v", err)
	}
	svc := app.NewService(st, nil)

	if _, err := svc.OpenCase(ctx, "CASE-LEGACY-1", "legacy case", zone.Secure, 30, 5.0); err != nil {
		t.Fatalf("OpenCase: %v", err)
	}
	sha := "cccccccccccccccccccccccccccccccccccccccc"
	rel := delivery.Release{
		ReleaseID:     "REL-LEGACY-1",
		Version:       "v1.0.3",
		Title:         "Legacy release",
		Zone:          zone.Secure,
		IncludedCases: []string{"CASE-LEGACY-1"},
		State:         delivery.ReleaseTesting,
		TestSchedule: []delivery.TestMilestone{
			{MilestoneID: "ci", Title: "CI", Status: delivery.MilestonePassed, VerifiedSHA: sha},
		},
		Deployment: delivery.DeploymentPlan{
			Environment:      delivery.EnvProduction,
			CandidateSHA:     sha,
			DeployCaseID:     "CASE-LEGACY-1",
			DeployDecisionID: "dec_legacy_dep_1",
		},
	}
	rawRel, _ := json.Marshal(rel)
	if _, err := st.AppendGlobal(ctx, zone.Secure, ledger.Event{
		Type:  ledger.ReleasePlanned,
		Zone:  zone.Secure,
		Actor: ledger.Actor{Kind: "manager", ID: "test"},
		Data:  rawRel,
	}); err != nil {
		t.Fatalf("AppendGlobal: %v", err)
	}
	// Simulate pre-upgrade deploy_approve written directly onto the case stream.
	legacyDec := caseflow.DecisionItem{
		DecisionID:       "dec_legacy_dep_1",
		Zone:             zone.Secure,
		RefID:            "REL-LEGACY-1",
		TargetSHA256:     sha,
		CaseID:           "CASE-LEGACY-1",
		Kind:             caseflow.KindDeployApprove,
		RiskTier:         caseflow.RiskHigh,
		Headline:         "Legacy deploy approval",
		BlockingImpact:   "Production deploy locked",
		TriedAndEvidence: []string{"target_release: REL-LEGACY-1", "candidate_sha: " + sha},
		Options: []caseflow.DecisionOption{
			{OptionID: "approve_deploy", Label: "Approve", ExpectedOutcome: "Unlock", Risk: "Prod"},
			{OptionID: "reject_deploy", Label: "Reject", ExpectedOutcome: "Hold", Risk: "Delay"},
		},
		ApproveOptions: []string{"approve_deploy"},
		Recommendation: "approve_deploy",
	}
	rawDec, _ := json.Marshal(legacyDec)
	if _, err := st.AppendCase(ctx, "CASE-LEGACY-1", ledger.Event{
		Type:   ledger.DecisionRequested,
		CaseID: "CASE-LEGACY-1",
		Zone:   zone.Secure,
		Actor:  ledger.Actor{Kind: "coordinator", ID: "nerv"},
		Data:   rawDec,
	}); err != nil {
		t.Fatalf("AppendCase: %v", err)
	}

	receipt, err := svc.InspectDecisionEvidence(ctx, "CASE-LEGACY-1", "dec_legacy_dep_1", "web:mgr")
	if err != nil {
		t.Fatalf("InspectDecisionEvidence legacy: %v", err)
	}
	if err := svc.ResolveDecisionVerified(ctx, "CASE-LEGACY-1", "dec_legacy_dep_1", "approve_deploy", receipt.EvidenceToken, "web:mgr"); err != nil {
		t.Fatalf("ResolveDecisionVerified legacy: %v", err)
	}
	deployed, err := svc.DeployRelease(ctx, "REL-LEGACY-1", sha)
	if err != nil {
		t.Fatalf("DeployRelease legacy: %v", err)
	}
	if deployed.State != delivery.ReleaseReleased {
		t.Fatalf("expected released, got %q", deployed.State)
	}
}
