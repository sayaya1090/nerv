package app

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
	"testing"

	"github.com/sayaya1090/nerv/internal/adapter/gitrepo"
	"github.com/sayaya1090/nerv/internal/adapter/store/jsonl"
	"github.com/sayaya1090/nerv/internal/core/caseflow"
	"github.com/sayaya1090/nerv/internal/core/delivery"
	"github.com/sayaya1090/nerv/internal/core/ledger"
	"github.com/sayaya1090/nerv/internal/core/zone"
)

func TestDeployReleaseStageEnforcesUpstreamOrderAndSequentialPromotion(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	st, err := jsonl.New(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	svc := NewService(st, nil).WithDeploymentTier("hybrid-zones")

	if _, err := svc.UpsertProject(ctx, delivery.Project{
		ProjectID:          "staging",
		Name:               "Staging",
		Zone:               zone.Secure,
		RepoID:             "nerv",
		DefaultBranch:      "main",
		DefaultEnvironment: delivery.EnvStaging,
		DefaultStrategy:    delivery.StrategyRolling,
	}); err != nil {
		t.Fatalf("UpsertProject(staging): %v", err)
	}
	if _, err := svc.UpsertProject(ctx, delivery.Project{
		ProjectID:          "prod",
		Name:               "Production",
		Zone:               zone.Secure,
		RepoID:             "nerv",
		DefaultBranch:      "main",
		DefaultEnvironment: delivery.EnvStaging,
		DefaultStrategy:    delivery.StrategyCanary,
		UpstreamTargets:    []string{"staging"},
	}); err != nil {
		t.Fatalf("UpsertProject(prod): %v", err)
	}

	// Cycle detection: staging -> prod -> staging MUST fail.
	if _, err := svc.UpsertProject(ctx, delivery.Project{
		ProjectID:          "staging",
		Name:               "Staging",
		Zone:               zone.Secure,
		RepoID:             "nerv",
		DefaultBranch:      "main",
		DefaultEnvironment: delivery.EnvStaging,
		UpstreamTargets:    []string{"prod"},
	}); err == nil {
		t.Fatalf("expected cyclic upstream_targets to be rejected")
	}

	rel := delivery.Release{
		ReleaseID:       "REL-STAGE-1",
		ProjectID:       "staging",
		TargetIDs:       []string{"staging", "prod"},
		StageStrategies: map[string]delivery.DeployStrategy{"staging": delivery.StrategyRolling, "prod": delivery.StrategyCanary},
		Version:         "v1.0.0",
		Title:           "Multi-stage release",
		Zone:            zone.Secure,
		State:           delivery.ReleaseReadyForDeploy,
		ReleaseDate:     "2026-12-05",
		Deployment: delivery.DeploymentPlan{
			Environment: delivery.EnvStaging,
			Strategy:    delivery.StrategyRolling,
			RollbackRef: "HEAD~1",
		},
	}
	raw, err := json.Marshal(rel)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := svc.store.AppendGlobal(ctx, zone.Secure, ledger.Event{
		Type:  ledger.ReleasePlanned,
		Zone:  zone.Secure,
		Actor: ledger.Actor{Kind: "manager", ID: "local"},
		Data:  raw,
	}); err != nil {
		t.Fatalf("append ready release: %v", err)
	}

	// 1. Attempting to deploy prod before staging MUST be rejected.
	if _, err := svc.DeployReleaseStage(ctx, "REL-STAGE-1", "", "prod"); !errors.Is(err, ErrInvalidReleaseState) {
		t.Fatalf("expected ErrInvalidReleaseState when deploying prod before staging, got %v", err)
	}

	// 2. Deploying staging succeeds, marks stage_states[staging]=released, keeps release open for prod.
	afterStaging, err := svc.DeployReleaseStage(ctx, "REL-STAGE-1", "", "staging")
	if err != nil {
		t.Fatalf("DeployReleaseStage(staging): %v", err)
	}
	if afterStaging.StageStates["staging"] != delivery.ReleaseReleased {
		t.Fatalf("expected staging stage released, got %+v", afterStaging.StageStates)
	}
	if afterStaging.State == delivery.ReleaseReleased {
		t.Fatalf("expected overall release to remain open until prod is deployed, got %s", afterStaging.State)
	}

	// 3. Now deploying prod succeeds and finalizes the release.
	afterProd, err := svc.DeployReleaseStage(ctx, "REL-STAGE-1", "", "prod")
	if err != nil {
		t.Fatalf("DeployReleaseStage(prod): %v", err)
	}
	if afterProd.StageStates["prod"] != delivery.ReleaseReleased || afterProd.State != delivery.ReleaseReleased {
		t.Fatalf("expected prod released and overall release finalized, got state=%s stages=%+v", afterProd.State, afterProd.StageStates)
	}
}

func TestStageMilestoneGatingBlocksDownstreamCIUntilUpstreamReleased(t *testing.T) {
	t.Parallel()
	rel := delivery.Release{
		ReleaseID:      "REL-GATE-1",
		TargetIDs:      []string{"nerv-staging", "nerv-prod"},
		StageUpstreams: map[string][]string{"nerv-prod": {"nerv-staging"}},
		Deployment: delivery.DeploymentPlan{
			CandidateSHA: "1234567890abcdef1234567890abcdef12345678",
			Connector:    "github-nerv",
		},
		TestSchedule: []delivery.TestMilestone{
			{MilestoneID: "console-build", StageID: "nerv-staging", Workflow: "console-demo-pages.yml", Trigger: "dispatch", Status: delivery.MilestonePending},
			{MilestoneID: "demo-deploy", StageID: "nerv-prod", Workflow: "console-demo-pages.yml", Trigger: "dispatch", Status: delivery.MilestonePending},
		},
	}
	ciRep := &delivery.ReleaseCIReport{
		Connector:    "github-nerv",
		Repo:         "sayaya1090/nerv",
		CandidateSHA: rel.Deployment.CandidateSHA,
		Checks: []delivery.CIWorkflowCheck{
			{
				Workflow:  "console-demo-pages.yml",
				CommitSHA: rel.Deployment.CandidateSHA,
				Repo:      "sayaya1090/nerv",
				RunID:     "999",
				Status:    delivery.CIStatusRunning,
			},
		},
	}

	rel.TestDispatches = map[string]delivery.TestDispatch{"nerv-staging:console-demo-pages.yml": {CandidateSHA: rel.Deployment.CandidateSHA, RunID: "999"}}
	// While nerv-staging is not yet released, nerv-prod's milestone MUST stay pending.
	rel.ProjectCIMilestones(ciRep)
	if rel.TestSchedule[0].Status != delivery.MilestoneRunning {
		t.Fatalf("expected staging milestone running, got %s", rel.TestSchedule[0].Status)
	}
	if rel.TestSchedule[1].Status != delivery.MilestonePending {
		t.Fatalf("expected blocked prod milestone to stay pending, got %s", rel.TestSchedule[1].Status)
	}

	// Once unblocked, production still needs its own dispatch.
	rel.StageStates = map[string]delivery.ReleaseState{"nerv-staging": delivery.ReleaseReleased}
	rel.ProjectCIMilestones(ciRep)
	if rel.TestSchedule[1].Status != delivery.MilestonePending {
		t.Fatalf("expected unbound production milestone to remain pending, got %s", rel.TestSchedule[1].Status)
	}
}

func TestAutoPromoteNonProdStagesSkipsProduction(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	st, err := jsonl.New(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	svc := NewService(st, nil).WithDeploymentTier("hybrid-zones")

	if _, err := svc.UpsertProject(ctx, delivery.Project{
		ProjectID:          "nerv-staging",
		Name:               "Staging",
		Zone:               zone.Secure,
		RepoID:             "nerv",
		DefaultBranch:      "main",
		DefaultEnvironment: delivery.EnvStaging,
		DefaultStrategy:    delivery.StrategyRolling,
	}); err != nil {
		t.Fatal(err)
	}
	if _, err := svc.UpsertProject(ctx, delivery.Project{
		ProjectID:          "nerv-prod",
		Name:               "Production",
		Zone:               zone.Secure,
		RepoID:             "nerv",
		DefaultBranch:      "main",
		DefaultEnvironment: delivery.EnvProduction,
		DefaultStrategy:    delivery.StrategyCanary,
		UpstreamTargets:    []string{"nerv-staging"},
	}); err != nil {
		t.Fatal(err)
	}

	rel := delivery.Release{
		ReleaseID:      "REL-AUTO-1",
		ProjectID:      "nerv-staging",
		TargetIDs:      []string{"nerv-staging", "nerv-prod"},
		StageUpstreams: map[string][]string{"nerv-prod": {"nerv-staging"}},
		Version:        "v1.2.0",
		Title:          "Auto promote staging only",
		Zone:           zone.Secure,
		State:          delivery.ReleaseReadyForDeploy,
		ReleaseDate:    "2026-12-05",
		Deployment: delivery.DeploymentPlan{
			Environment: delivery.EnvProduction,
			Strategy:    delivery.StrategyCanary,
			RollbackRef: "HEAD~1",
		},
		TestSchedule: []delivery.TestMilestone{
			{MilestoneID: "staging-smoke", StageID: "nerv-staging", Status: delivery.MilestonePassed},
			{MilestoneID: "prod-smoke", StageID: "nerv-prod", Status: delivery.MilestonePending},
		},
	}
	raw, _ := json.Marshal(rel)
	if _, err := svc.store.AppendGlobal(ctx, zone.Secure, ledger.Event{
		Type:  ledger.ReleasePlanned,
		Zone:  zone.Secure,
		Actor: ledger.Actor{Kind: "manager", ID: "local"},
		Data:  raw,
	}); err != nil {
		t.Fatal(err)
	}

	updated, promoted, err := svc.AutoPromoteNonProdStages(ctx, "REL-AUTO-1", nil)
	if err != nil {
		t.Fatalf("AutoPromoteNonProdStages: %v", err)
	}
	if len(promoted) != 1 || promoted[0] != "nerv-staging" {
		t.Fatalf("expected only nerv-staging auto-promoted, got %v", promoted)
	}
	if updated.StageStates["nerv-staging"] != delivery.ReleaseReleased {
		t.Fatalf("expected nerv-staging released, got %+v", updated.StageStates)
	}
	if updated.StageStates["nerv-prod"] == delivery.ReleaseReleased {
		t.Fatalf("expected nerv-prod NOT auto-promoted")
	}
	if updated.State == delivery.ReleaseReleased {
		t.Fatalf("expected overall release not finalized while prod is pending")
	}

	// Editing the release plan MUST reset completed staging stage_states so staging is re-verified!
	newTitle := "Revised plan after staging"
	revised, err := svc.UpdateReleasePlan(ctx, "REL-AUTO-1", ReleasePlanPatch{Title: &newTitle})
	if err != nil {
		t.Fatalf("UpdateReleasePlan: %v", err)
	}
	if revised.State != delivery.ReleasePlanning {
		t.Fatalf("expected state planning after edit, got %s", revised.State)
	}
	if len(revised.StageStates) != 0 {
		t.Fatalf("expected stage_states reset after plan edit, got %+v", revised.StageStates)
	}

	// Checklist toggle auto-moves pending -> running while still allowing flexible manual pass.
	withChk, err := svc.UpdateReleaseMilestoneChecklist(ctx, "REL-AUTO-1", "staging-smoke", []delivery.ChecklistItem{
		{ID: "chk-1", Label: "헬스체크 확인", Checked: true},
		{ID: "chk-2", Label: "롤백 태그 확인", Checked: false},
	}, "alice")
	if err != nil {
		t.Fatalf("UpdateReleaseMilestoneChecklist: %v", err)
	}
	if withChk.TestSchedule[0].Status != delivery.MilestoneRunning || len(withChk.TestSchedule[0].Checklist) != 2 || withChk.TestSchedule[0].Checklist[0].CheckedBy != "alice" {
		t.Fatalf("unexpected checklist milestone state: %+v", withChk.TestSchedule[0])
	}
}

func newStagedRelease(t *testing.T) (*Service, delivery.Release) {
	t.Helper()
	ctx := context.Background()
	st, err := jsonl.New(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	svc := NewService(st, nil).WithRepositoryPorts(gitrepo.Local()).WithDeploymentTier("hybrid-zones")

	if _, err := svc.UpsertProject(ctx, delivery.Project{
		ProjectID: "st-stg", Name: "Staging", Zone: zone.Secure, RepoID: "repo-1",
		DefaultBranch: "main", DefaultEnvironment: delivery.EnvStaging, DefaultStrategy: delivery.StrategyRolling,
	}); err != nil {
		t.Fatalf("UpsertProject st-stg: %v", err)
	}
	if _, err := svc.UpsertProject(ctx, delivery.Project{
		ProjectID: "st-prod", Name: "Prod", Zone: zone.Secure, RepoID: "repo-1",
		DefaultBranch: "main", DefaultEnvironment: delivery.EnvProduction, DefaultStrategy: delivery.StrategyRolling,
		UpstreamTargets: []string{"st-stg"},
	}); err != nil {
		t.Fatalf("UpsertProject st-prod: %v", err)
	}

	rel := delivery.Release{
		ReleaseID: "REL-PARTIAL-1", Version: "v2.0.0", Title: "Partial Reset Test",
		Zone: zone.Secure, State: delivery.ReleasePlanning, ProjectID: "st-prod", TargetIDs: []string{"st-stg", "st-prod"},
		StageUpstreams: map[string][]string{"st-prod": {"st-stg"}},
		TargetRepoID:   "repo-1", ReleaseDate: "2026-12-10",
		Deployment: delivery.DeploymentPlan{Environment: delivery.EnvProduction, Strategy: delivery.StrategyRolling, RollbackRef: "HEAD~1", CandidateSHA: "aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa"},
		TestSchedule: []delivery.TestMilestone{
			{MilestoneID: "stg-smoke", StageID: "st-stg", Title: "Staging smoke", OwnerSeat: "qa", PlannedDate: "2026-12-10", Status: delivery.MilestonePending,
				Checklist: []delivery.ChecklistItem{{ID: "c1", Label: "check 1"}}},
			{MilestoneID: "prod-smoke", StageID: "st-prod", Title: "Prod smoke", OwnerSeat: "qa", PlannedDate: "2026-12-10", Status: delivery.MilestonePending,
				Checklist: []delivery.ChecklistItem{{ID: "c2", Label: "check 2"}}},
		},
	}
	return svc, rel
}

func TestUpdateReleasePlan_ResetFromStagePreservesUpstream(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	svc, rel := newStagedRelease(t)
	rel.TestSchedule[0].VerificationCaseID = "CASE-STAGING"
	rel.TestSchedule[1].VerificationCaseID = "CASE-PROD"
	raw, _ := json.Marshal(rel)
	if _, err := svc.store.AppendGlobal(ctx, zone.Secure, ledger.Event{
		Type:  ledger.ReleasePlanned,
		Zone:  zone.Secure,
		Actor: ledger.Actor{Kind: "manager", ID: "local"},
		Data:  raw,
	}); err != nil {
		t.Fatal(err)
	}
	if _, err := svc.UpdateReleaseMilestoneChecklist(ctx, "REL-PARTIAL-1", "stg-smoke", []delivery.ChecklistItem{{ID: "c1", Label: "check 1", Checked: true}}, "alice"); err != nil {
		t.Fatalf("checklist stg: %v", err)
	}
	if _, _, err := svc.UpdateReleaseMilestone(ctx, "REL-PARTIAL-1", "stg-smoke", delivery.MilestonePassed, "", "", ""); err != nil {
		t.Fatalf("pass stg-smoke: %v", err)
	}
	if _, _, err := svc.AutoPromoteNonProdStages(ctx, "REL-PARTIAL-1", nil); err != nil {
		t.Fatalf("AutoPromoteNonProdStages: %v", err)
	}
	if _, _, err := svc.UpdateReleaseMilestone(ctx, "REL-PARTIAL-1", "prod-smoke", delivery.MilestoneFailed, "", "", ""); err != nil {
		t.Fatalf("fail prod-smoke: %v", err)
	}

	// Changing candidate_sha while trying to preserve upstream stages MUST be rejected.
	newSHA := "bbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbb"
	if _, err := svc.UpdateReleasePlan(ctx, "REL-PARTIAL-1", ReleasePlanPatch{
		CandidateSHA:   &newSHA,
		ResetFromStage: "st-prod",
		ResetReason:    "코드 변경 시 선행 스테이지 건너뛰기 금지",
	}); err == nil {
		t.Fatalf("expected UpdateReleasePlan with changed candidate_sha + reset_from_stage to fail")
	}

	// Updating release plan on the same candidate_sha with reset_from_stage preserves upstream staging.
	newTitle := "Partial Reset Test (updated)"
	updated, err := svc.UpdateReleasePlan(ctx, "REL-PARTIAL-1", ReleasePlanPatch{
		Title:          &newTitle,
		ResetFromStage: "st-prod",
		ResetReason:    "배포 스크립트 수정 (스테이징 무관)",
	})
	if err != nil {
		t.Fatalf("UpdateReleasePlan partial reset: %v", err)
	}
	if updated.StageStates["st-stg"] != delivery.ReleaseReleased || updated.StageDeployedSHA["st-stg"] != "aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa" {
		t.Fatalf("expected st-stg to stay released with deployed SHA, got states=%+v shas=%+v", updated.StageStates, updated.StageDeployedSHA)
	}
	if _, hasProd := updated.StageStates["st-prod"]; hasProd {
		t.Fatalf("expected st-prod stage state to be cleared, got %+v", updated.StageStates)
	}
	if updated.TestSchedule[0].Status != delivery.MilestonePassed || !updated.TestSchedule[0].Checklist[0].Checked {
		t.Fatalf("expected stg-smoke milestone & checklist preserved, got %+v", updated.TestSchedule[0])
	}
	if updated.TestSchedule[1].Status != delivery.MilestonePending {
		t.Fatalf("expected prod-smoke reset to pending, got %+v", updated.TestSchedule[1])
	}
	if updated.TestSchedule[0].VerificationCaseID != "CASE-STAGING" || updated.TestSchedule[1].VerificationCaseID != "" {
		t.Fatal("partial reset must detach only the downstream verification")
	}
	if len(updated.TestSchedule[1].Comments) != 2 || !strings.Contains(updated.TestSchedule[1].Comments[1].Text, "배포 스크립트 수정") {
		t.Fatalf("expected audit comment on reset stage milestone, got %+v", updated.TestSchedule[1].Comments)
	}
}

func TestUpdateReleaseMilestoneWithMeta_AtomicRejection(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	st, err := jsonl.New(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	svc := NewService(st, nil).WithDeploymentTier("hybrid-zones")
	rel := delivery.Release{
		ReleaseID: "REL-ATOMIC-1", Version: "v1.0.0", Title: "Atomic Milestone Test",
		Zone: zone.Secure, State: delivery.ReleasePlanning, TargetRepoID: "repo-1", ReleaseDate: "2026-12-10",
		Deployment: delivery.DeploymentPlan{Environment: delivery.EnvStaging, Strategy: delivery.StrategyRolling, RollbackRef: "HEAD~1"},
		TestSchedule: []delivery.TestMilestone{
			{MilestoneID: "m1", Title: "Smoke", OwnerSeat: "qa", PlannedDate: "2026-12-10", Status: delivery.MilestonePending},
		},
	}
	raw, _ := json.Marshal(rel)
	if _, err := svc.store.AppendGlobal(ctx, zone.Secure, ledger.Event{
		Type:  ledger.ReleasePlanned,
		Zone:  zone.Secure,
		Actor: ledger.Actor{Kind: "manager", ID: "local"},
		Data:  raw,
	}); err != nil {
		t.Fatal(err)
	}

	// Invalid status alongside a valid comment must fail atomically without persisting the comment.
	if _, _, err := svc.UpdateReleaseMilestoneWithMeta(ctx, "REL-ATOMIC-1", "m1", delivery.MilestoneStatus("bogus"), "", "", "", &MilestoneMetaPatch{
		AddComment: "should not persist",
	}); err == nil {
		t.Fatalf("expected invalid status to fail")
	}
	rels, err := svc.ListReleases(ctx, zone.Secure)
	if err != nil {
		t.Fatalf("ListReleases lookup failed: %v", err)
	}
	got := rels["REL-ATOMIC-1"]
	if got.TestSchedule[0].Status != delivery.MilestonePending || len(got.TestSchedule[0].Comments) != 0 {
		t.Fatalf("expected neither status nor comment persisted on failure, got %+v", got.TestSchedule[0])
	}

	// Valid status + comment commits both in a single write.
	updated, _, err := svc.UpdateReleaseMilestoneWithMeta(ctx, "REL-ATOMIC-1", "m1", delivery.MilestonePassed, "evidence", "", "", &MilestoneMetaPatch{
		AddComment: "verified ok",
	})
	if err != nil {
		t.Fatalf("atomic update failed: %v", err)
	}
	if updated.TestSchedule[0].Status != delivery.MilestonePassed || len(updated.TestSchedule[0].Comments) != 1 {
		t.Fatalf("expected both status and comment persisted, got %+v", updated.TestSchedule[0])
	}
}

func TestUpdateReleasePlan_ClearsAndFiltersStageRollouts(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	st, err := jsonl.New(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	svc := NewService(st, nil).WithDeploymentTier("hybrid-zones")
	for _, p := range []delivery.Project{
		{ProjectID: "st-stg", Name: "Staging", Zone: zone.Secure, RepoID: "repo-1", DefaultBranch: "main", DefaultEnvironment: delivery.EnvStaging, DefaultStrategy: delivery.StrategyRolling},
		{ProjectID: "st-prod", Name: "Prod", Zone: zone.Secure, RepoID: "repo-1", DefaultBranch: "main", DefaultEnvironment: delivery.EnvProduction, DefaultStrategy: delivery.StrategyRolling, UpstreamTargets: []string{"st-stg"}},
	} {
		if _, err := svc.UpsertProject(ctx, p); err != nil {
			t.Fatal(err)
		}
	}
	shaA := "aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa"
	shaB := "bbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbb"
	rel := delivery.Release{
		ReleaseID: "REL-ROLLOUT-RESET", Version: "v1.0.0", Title: "Rollout Reset",
		Zone: zone.Secure, State: delivery.ReleaseTesting, ProjectID: "st-prod", TargetIDs: []string{"st-stg", "st-prod"},
		StageUpstreams:   map[string][]string{"st-prod": {"st-stg"}},
		StageStates:      map[string]delivery.ReleaseState{"st-stg": delivery.ReleaseReleased},
		StageDeployedSHA: map[string]string{"st-stg": shaA},
		StageRollouts: []delivery.StageRollout{
			{StageID: "st-stg", Connector: "argo", Application: "app-stg", CandidateSHA: shaA, RollbackSHA: "1111111111111111111111111111111111111111"},
			{StageID: "st-prod", Connector: "argo", Application: "app-prod", CandidateSHA: shaA, RollbackSHA: "2222222222222222222222222222222222222222"},
		},
		TargetRepoID: "repo-1", ReleaseDate: "2026-12-10",
		Deployment: delivery.DeploymentPlan{Environment: delivery.EnvProduction, Strategy: delivery.StrategyRolling, RollbackRef: "HEAD~1", CandidateSHA: shaA},
		TestSchedule: []delivery.TestMilestone{
			{MilestoneID: "m-stg", StageID: "st-stg", Title: "stg", OwnerSeat: "qa", PlannedDate: "2026-12-10", Status: delivery.MilestonePassed},
			{MilestoneID: "m-prod", StageID: "st-prod", Title: "prod", OwnerSeat: "qa", PlannedDate: "2026-12-10", Status: delivery.MilestoneFailed},
		},
	}
	raw, _ := json.Marshal(rel)
	if _, err := svc.store.AppendGlobal(ctx, zone.Secure, ledger.Event{
		Type:  ledger.ReleasePlanned,
		Zone:  zone.Secure,
		Actor: ledger.Actor{Kind: "manager", ID: "local"},
		Data:  raw,
	}); err != nil {
		t.Fatal(err)
	}

	// Partial reset from st-prod keeps st-stg rollout and drops st-prod rollout.
	title := "Partial"
	partial, err := svc.UpdateReleasePlan(ctx, "REL-ROLLOUT-RESET", ReleasePlanPatch{
		Title:          &title,
		ResetFromStage: "st-prod",
		ResetReason:    "re-verify prod",
	})
	if err != nil {
		t.Fatalf("partial reset failed: %v", err)
	}
	if len(partial.StageRollouts) != 1 || partial.StageRollouts[0].StageID != "st-stg" {
		t.Fatalf("expected only st-stg StageRollout preserved, got %+v", partial.StageRollouts)
	}

	// Full reset (candidate SHA change) clears StageRollouts completely.
	full, err := svc.UpdateReleasePlan(ctx, "REL-ROLLOUT-RESET", ReleasePlanPatch{
		CandidateSHA: &shaB,
	})
	if err != nil {
		t.Fatalf("full reset failed: %v", err)
	}
	if len(full.StageRollouts) != 0 {
		t.Fatalf("expected StageRollouts cleared on full reset, got %+v", full.StageRollouts)
	}
}

func TestRollbackRelease_RejectsDuplicateWhileRollingBack(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	st, err := jsonl.New(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	svc := NewService(st, nil).WithDeploymentTier("hybrid-zones")
	rel := delivery.Release{
		ReleaseID: "REL-RB-DUP", Version: "v1.0.0", Title: "Rollback Dup",
		Zone: zone.Secure, State: delivery.ReleaseRollingBack, TargetRepoID: "repo-1", ReleaseDate: "2026-12-10",
		Deployment: delivery.DeploymentPlan{
			Environment: delivery.EnvProduction, Strategy: delivery.StrategyRolling, RollbackRef: "HEAD~1",
			Rollout: &delivery.Rollout{ID: "op-1", Revision: "1111111111111111111111111111111111111111"},
		},
	}
	raw, _ := json.Marshal(rel)
	if _, err := svc.store.AppendGlobal(ctx, zone.Secure, ledger.Event{
		Type:  ledger.ReleasePlanned,
		Zone:  zone.Secure,
		Actor: ledger.Actor{Kind: "manager", ID: "local"},
		Data:  raw,
	}); err != nil {
		t.Fatal(err)
	}
	if _, err := svc.RollbackRelease(ctx, "REL-RB-DUP", "duplicate click"); !errors.Is(err, ErrInvalidReleaseState) {
		t.Fatalf("expected ErrInvalidReleaseState on duplicate rollback, got %v", err)
	}
}

func TestAutoPromoteNonProdStages_DoesNotConsumeProdDeployApproval(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	st, err := jsonl.New(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	svc := NewService(st, nil).WithDeploymentTier("hybrid-zones")

	if _, err := svc.UpsertProject(ctx, delivery.Project{
		ProjectID: "nerv-staging", Name: "Staging", Zone: zone.Secure, RepoID: "nerv",
		DefaultBranch: "main", DefaultEnvironment: delivery.EnvStaging, DefaultStrategy: delivery.StrategyRolling,
		DeploymentMode: "record",
	}); err != nil {
		t.Fatalf("UpsertProject staging: %v", err)
	}
	if _, err := svc.UpsertProject(ctx, delivery.Project{
		ProjectID: "nerv-prod", Name: "Prod", Zone: zone.Secure, RepoID: "nerv",
		DefaultBranch: "main", DefaultEnvironment: delivery.EnvProduction, DefaultStrategy: delivery.StrategyRolling,
		UpstreamTargets: []string{"nerv-staging"}, DeploymentMode: "record",
	}); err != nil {
		t.Fatalf("UpsertProject prod: %v", err)
	}

	if _, err := svc.OpenCase(ctx, "CASE-PRE-1", "Pre-approve deploy test", zone.Secure, 60, 5.0); err != nil {
		t.Fatalf("OpenCase: %v", err)
	}

	const sha = "181bbcedca41ca89e21a1dfdc0a6fec9c7dec93d"
	rel := delivery.Release{
		ReleaseID: "REL-PRE-APPROVE", Version: "v0.8.2", Title: "Pre-approved Prod Test",
		Zone: zone.Secure, State: delivery.ReleaseTesting, ProjectID: "nerv-staging",
		TargetIDs:      []string{"nerv-staging", "nerv-prod"},
		StageUpstreams: map[string][]string{"nerv-prod": {"nerv-staging"}},
		TargetRepoID:   "nerv", ReleaseDate: "2026-12-07",
		IncludedCases: []string{"CASE-PRE-1"},
		Deployment: delivery.DeploymentPlan{
			Environment:  delivery.EnvStaging,
			Strategy:     delivery.StrategyRolling,
			RollbackRef:  "v0.8.1",
			CandidateSHA: sha,
			DeployCaseID: "CASE-PRE-1",
		},
		TestSchedule: []delivery.TestMilestone{
			{MilestoneID: "stg-smoke", StageID: "nerv-staging", Title: "Staging smoke", OwnerSeat: "agy", PlannedDate: "2026-12-07", Status: delivery.MilestonePassed, VerifiedSHA: sha},
			{MilestoneID: "prod-smoke", StageID: "nerv-prod", Title: "Prod smoke", OwnerSeat: "agy", PlannedDate: "2026-12-07", Status: delivery.MilestonePassed, VerifiedSHA: sha},
		},
	}
	raw, _ := json.Marshal(rel)
	if _, err := svc.store.AppendGlobal(ctx, zone.Secure, ledger.Event{
		Type:  ledger.ReleasePlanned,
		Zone:  zone.Secure,
		Actor: ledger.Actor{Kind: "manager", ID: "local"},
		Data:  raw,
	}); err != nil {
		t.Fatal(err)
	}

	// Pre-approve production deployment BEFORE staging auto-promotes.
	decID := "dec_deploy_REL-PRE-APPROVE"
	if err := svc.RequestDeployApprovalWithCandidate(ctx, "CASE-PRE-1", decID, "REL-PRE-APPROVE", sha); err != nil {
		t.Fatalf("RequestDeployApprovalWithCandidate: %v", err)
	}
	if err := svc.ResolveDecision(ctx, "CASE-PRE-1", decID, "approve_deploy"); err != nil {
		t.Fatalf("ResolveDecision: %v", err)
	}

	// Auto-promote staging. This MUST NOT consume the production deploy approval!
	afterStg, promoted, err := svc.AutoPromoteNonProdStages(ctx, "REL-PRE-APPROVE", nil)
	if err != nil {
		t.Fatalf("AutoPromoteNonProdStages: %v", err)
	}
	if len(promoted) != 1 || promoted[0] != "nerv-staging" {
		t.Fatalf("expected only nerv-staging auto-promoted, got %v", promoted)
	}
	if len(afterStg.DeploymentReceipts) != 1 || afterStg.DeploymentReceipts[0].DeployDecisionID != "" {
		t.Fatalf("expected staging receipt to NOT record DeployDecisionID, got %+v", afterStg.DeploymentReceipts)
	}
	resolved, err := svc.AllResolvedDecisions(ctx)
	if err != nil {
		t.Fatalf("AllResolvedDecisions: %v", err)
	}
	if resolved[decID].ConsumedByEntity != "" {
		t.Fatalf("expected prod deploy decision unconsumed after staging deploy, got ConsumedByEntity=%q", resolved[decID].ConsumedByEntity)
	}

	// Now production deployment MUST succeed using that exact pre-approved decision.
	afterProd, err := svc.DeployReleaseStage(ctx, "REL-PRE-APPROVE", sha, "nerv-prod")
	if err != nil {
		t.Fatalf("DeployReleaseStage(nerv-prod) should succeed with pre-approved decision: %v", err)
	}
	if afterProd.StageStates["nerv-prod"] != delivery.ReleaseReleased || afterProd.State != delivery.ReleaseReleased {
		t.Fatalf("expected nerv-prod released, states=%+v state=%s", afterProd.StageStates, afterProd.State)
	}
	if len(afterProd.DeploymentReceipts) != 2 || afterProd.DeploymentReceipts[1].DeployDecisionID != decID {
		t.Fatalf("expected prod receipt to record DeployDecisionID=%q, got %+v", decID, afterProd.DeploymentReceipts)
	}
	resolvedAfterProd, err := svc.AllResolvedDecisions(ctx)
	if err != nil {
		t.Fatalf("AllResolvedDecisions after prod: %v", err)
	}
	if resolvedAfterProd[decID].ConsumedByEntity != "REL-PRE-APPROVE" {
		t.Fatalf("expected prod deploy decision consumed after prod deploy, got %+v", resolvedAfterProd[decID])
	}
}

func TestStartReleaseTests_AutoActivatesUnlockedManualMilestones(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	st, err := jsonl.New(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	svc := NewService(st, nil).WithDeploymentTier("hybrid-zones")
	for _, p := range []delivery.Project{
		{
			ProjectID: "st-stg", Name: "Staging", Zone: zone.Secure, RepoID: "repo-1",
			DefaultBranch: "main", DefaultEnvironment: delivery.EnvStaging, DefaultStrategy: delivery.StrategyRolling,
		},
		{
			ProjectID: "st-prod", Name: "Production", Zone: zone.Secure, RepoID: "repo-1",
			DefaultBranch: "main", DefaultEnvironment: delivery.EnvProduction, DefaultStrategy: delivery.StrategyRolling,
			UpstreamTargets: []string{"st-stg"},
		},
	} {
		if _, err := svc.UpsertProject(ctx, p); err != nil {
			t.Fatal(err)
		}
	}
	sha := "abcdef1234567890abcdef1234567890abcdef12"
	rel := delivery.Release{
		ReleaseID: "REL-MANUAL-AUTO", Version: "v1.0.0", Title: "Manual Milestone Auto-Activation",
		Zone: zone.Secure, State: delivery.ReleaseTesting, ProjectID: "st-prod",
		TargetIDs:      []string{"st-stg", "st-prod"},
		StageUpstreams: map[string][]string{"st-prod": {"st-stg"}},
		TargetRepoID:   "repo-1", ReleaseDate: "2026-12-10",
		Deployment: delivery.DeploymentPlan{
			Environment: delivery.EnvProduction, Strategy: delivery.StrategyRolling,
			RollbackRef: "HEAD~1", CandidateSHA: sha,
		},
		TestSchedule: []delivery.TestMilestone{
			{MilestoneID: "m-stg-manual", StageID: "st-stg", Title: "Staging Manual QA", OwnerSeat: "qa", PlannedDate: "2026-12-10", Status: delivery.MilestonePending},
			{MilestoneID: "m-prod-manual", StageID: "st-prod", Title: "Prod Manual Check", OwnerSeat: "qa", PlannedDate: "2026-12-10", Status: delivery.MilestonePending},
			{MilestoneID: "m-prod-ci", StageID: "st-prod", Title: "Prod CI", Workflow: "ci.yml", Trigger: "push", OwnerSeat: "ci", PlannedDate: "2026-12-10", Status: delivery.MilestonePending},
		},
	}
	raw, _ := json.Marshal(rel)
	if _, err := svc.store.AppendGlobal(ctx, zone.Secure, ledger.Event{
		Type:  ledger.ReleasePlanned,
		Zone:  zone.Secure,
		Actor: ledger.Actor{Kind: "manager", ID: "local"},
		Data:  raw,
	}); err != nil {
		t.Fatal(err)
	}

	// 1. StartReleaseTests should move unlocked staging manual milestone to running,
	//    while keeping upstream-blocked prod milestones in pending.
	if err := svc.StartReleaseTests(ctx, "REL-MANUAL-AUTO", false); err != nil {
		t.Fatalf("StartReleaseTests: %v", err)
	}
	rels, err := svc.ListReleases(ctx, zone.Secure)
	if err != nil {
		t.Fatalf("ListReleases: %v", err)
	}
	got := rels["REL-MANUAL-AUTO"]
	if got.TestSchedule[0].Status != delivery.MilestoneRunning {
		t.Fatalf("expected unlocked staging manual milestone to become running, got %s", got.TestSchedule[0].Status)
	}
	if got.TestSchedule[1].Status != delivery.MilestonePending {
		t.Fatalf("expected upstream-blocked prod manual milestone to remain pending, got %s", got.TestSchedule[1].Status)
	}
	if got.TestSchedule[2].Status != delivery.MilestonePending {
		t.Fatalf("expected prod CI milestone to remain pending, got %s", got.TestSchedule[2].Status)
	}

	// 2. Pass staging manual milestone and deploy staging -> prod stage unlocks and
	//    DeployReleaseStage triggers StartReleaseTests, automatically moving m-prod-manual to running
	//    while leaving non-manual m-prod-ci untouched.
	if _, _, err := svc.UpdateReleaseMilestone(ctx, "REL-MANUAL-AUTO", "m-stg-manual", delivery.MilestonePassed, "checked", "", ""); err != nil {
		t.Fatalf("UpdateReleaseMilestone(m-stg-manual): %v", err)
	}
	if _, err := svc.DeployReleaseStage(ctx, "REL-MANUAL-AUTO", sha, "st-stg"); err != nil {
		t.Fatalf("DeployReleaseStage(st-stg): %v", err)
	}
	relsAfterStg, err := svc.ListReleases(ctx, zone.Secure)
	if err != nil {
		t.Fatalf("ListReleases after st-stg deploy: %v", err)
	}
	gotAfterStg := relsAfterStg["REL-MANUAL-AUTO"]
	if gotAfterStg.TestSchedule[1].Status != delivery.MilestoneRunning {
		t.Fatalf("expected prod manual milestone to automatically move to running once st-stg deployed, got %s", gotAfterStg.TestSchedule[1].Status)
	}
	if gotAfterStg.TestSchedule[2].Status != delivery.MilestonePending {
		t.Fatalf("expected non-manual CI milestone to remain pending after st-stg deploy, got %s", gotAfterStg.TestSchedule[2].Status)
	}
}

func TestAutoPromoteNonProdStages_AutoRequestsProductionDeployApproval(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	st, err := jsonl.New(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	svc := NewService(st, nil).WithDeploymentTier("hybrid-zones")
	if _, err := svc.OpenCase(ctx, "CASE-PROD-AUTO", "운영 배포 자동 승인 요청 검증", zone.Secure, 10, 1); err != nil {
		t.Fatal(err)
	}
	if _, err := svc.UpsertProject(ctx, delivery.Project{
		ProjectID:          "nerv-staging",
		Name:               "Staging",
		Zone:               zone.Secure,
		RepoID:             "nerv",
		DefaultBranch:      "main",
		DefaultEnvironment: delivery.EnvStaging,
		DefaultStrategy:    delivery.StrategyRolling,
	}); err != nil {
		t.Fatal(err)
	}
	if _, err := svc.UpsertProject(ctx, delivery.Project{
		ProjectID:          "nerv-prod",
		Name:               "Production",
		Zone:               zone.Secure,
		RepoID:             "nerv",
		DefaultBranch:      "main",
		DefaultEnvironment: delivery.EnvProduction,
		DefaultStrategy:    delivery.StrategyCanary,
		UpstreamTargets:    []string{"nerv-staging"},
	}); err != nil {
		t.Fatal(err)
	}

	sha1 := "1111111111111111111111111111111111111111"
	sha2 := "2222222222222222222222222222222222222222"
	rel := delivery.Release{
		ReleaseID:      "REL-AUTO-APPROVE",
		ProjectID:      "nerv-staging",
		TargetIDs:      []string{"nerv-staging", "nerv-prod"},
		StageUpstreams: map[string][]string{"nerv-prod": {"nerv-staging"}},
		Version:        "v1.5.0",
		Title:          "Auto deploy approval test",
		Zone:           zone.Secure,
		State:          delivery.ReleaseTesting,
		ReleaseDate:    "2026-12-12",
		IncludedCases:  []string{"CASE-PROD-AUTO"},
		Deployment: delivery.DeploymentPlan{
			Environment:  delivery.EnvProduction,
			Strategy:     delivery.StrategyCanary,
			CandidateSHA: sha1,
			RollbackRef:  "v1.4.0",
			DeployCaseID: "CASE-PROD-AUTO",
		},
		TestSchedule: []delivery.TestMilestone{
			{MilestoneID: "stg-check", StageID: "nerv-staging", Title: "Staging check", Status: delivery.MilestonePassed},
			{MilestoneID: "prod-check", StageID: "nerv-prod", Title: "Prod check", Status: delivery.MilestonePending},
		},
	}
	raw, _ := json.Marshal(rel)
	if _, err := svc.store.AppendGlobal(ctx, zone.Secure, ledger.Event{
		Type:  ledger.ReleasePlanned,
		Zone:  zone.Secure,
		Actor: ledger.Actor{Kind: "manager", ID: "local"},
		Data:  raw,
	}); err != nil {
		t.Fatal(err)
	}

	countDeployApprove := func() []caseflow.DecisionItem {
		t.Helper()
		globalDecs, err := svc.GlobalDecisions(ctx)
		if err != nil {
			t.Fatal(err)
		}
		var out []caseflow.DecisionItem
		for _, d := range globalDecs {
			if d.Kind == caseflow.KindDeployApprove && d.RefID == "REL-AUTO-APPROVE" {
				out = append(out, d)
			}
		}
		return out
	}

	// 1. Staging passes & auto-promotes, but prod milestone is still pending -> NO deploy_approve card yet.
	updated, promoted, err := svc.AutoPromoteNonProdStages(ctx, "REL-AUTO-APPROVE", nil)
	if err != nil {
		t.Fatalf("AutoPromoteNonProdStages (prod pending): %v", err)
	}
	if len(promoted) != 1 || promoted[0] != "nerv-staging" {
		t.Fatalf("expected nerv-staging promoted, got %v", promoted)
	}
	if updated.StageStates["nerv-staging"] != delivery.ReleaseReleased {
		t.Fatalf("expected nerv-staging released, got %+v", updated.StageStates)
	}
	if decs := countDeployApprove(); len(decs) != 0 {
		t.Fatalf("expected 0 deploy_approve decisions while prod milestone pending, got %+v", decs)
	}

	// 2. Pass prod milestone -> AutoPromoteNonProdStages auto-issues exactly 1 deploy_approve card in /inbox.
	if _, _, err := svc.UpdateReleaseMilestone(ctx, "REL-AUTO-APPROVE", "prod-check", delivery.MilestonePassed, "ok", "", ""); err != nil {
		t.Fatalf("UpdateReleaseMilestone(prod-check): %v", err)
	}
	updated2, promoted2, err := svc.AutoPromoteNonProdStages(ctx, "REL-AUTO-APPROVE", nil)
	if err != nil {
		t.Fatalf("AutoPromoteNonProdStages (prod ready): %v", err)
	}
	if len(promoted2) != 0 {
		t.Fatalf("production stage must not auto-promote, got %v", promoted2)
	}
	if updated2.Deployment.DeployDecisionID != "dec_deploy_REL-AUTO-APPROVE" {
		t.Fatalf("expected deploy_decision_id set on release, got %q", updated2.Deployment.DeployDecisionID)
	}
	decs := countDeployApprove()
	if len(decs) != 1 || decs[0].TargetSHA256 != sha1 || decs[0].Resolved {
		t.Fatalf("expected 1 pending deploy_approve bound to %s, got %+v", sha1, decs)
	}

	// 3. Re-calling AutoPromoteNonProdStages is idempotent (still 1 decision).
	if _, _, err := svc.AutoPromoteNonProdStages(ctx, "REL-AUTO-APPROVE", nil); err != nil {
		t.Fatalf("AutoPromoteNonProdStages (idempotent): %v", err)
	}
	if decs := countDeployApprove(); len(decs) != 1 {
		t.Fatalf("expected idempotent 1 deploy_approve decision, got %d", len(decs))
	}

	// 4. Operator rejects deploy_approve for sha1 -> re-calling does NOT re-issue for sha1.
	if err := svc.ResolveDecision(ctx, "CASE-PROD-AUTO", "dec_deploy_REL-AUTO-APPROVE", "reject_deploy"); err != nil {
		t.Fatalf("ResolveDecision(reject_deploy): %v", err)
	}
	if _, _, err := svc.AutoPromoteNonProdStages(ctx, "REL-AUTO-APPROVE", nil); err != nil {
		t.Fatalf("AutoPromoteNonProdStages (after reject): %v", err)
	}
	if decs := countDeployApprove(); len(decs) != 1 {
		t.Fatalf("expected no re-issue for rejected sha1, got %d", len(decs))
	}

	// 5. Updating candidate_sha to sha2 and re-verifying milestones auto-issues a fresh deploy_approve bound to sha2!
	if _, err := svc.UpdateReleasePlan(ctx, "REL-AUTO-APPROVE", ReleasePlanPatch{CandidateSHA: &sha2}); err != nil {
		t.Fatalf("UpdateReleasePlan(sha2): %v", err)
	}
	if _, _, err := svc.UpdateReleaseMilestone(ctx, "REL-AUTO-APPROVE", "stg-check", delivery.MilestonePassed, "ok2", "", ""); err != nil {
		t.Fatalf("UpdateReleaseMilestone(stg-check sha2): %v", err)
	}
	if _, _, err := svc.AutoPromoteNonProdStages(ctx, "REL-AUTO-APPROVE", nil); err != nil {
		t.Fatalf("AutoPromoteNonProdStages(promote staging sha2): %v", err)
	}
	if _, _, err := svc.UpdateReleaseMilestone(ctx, "REL-AUTO-APPROVE", "prod-check", delivery.MilestonePassed, "ok2", "", ""); err != nil {
		t.Fatalf("UpdateReleaseMilestone(prod-check sha2): %v", err)
	}
	updated3, _, err := svc.AutoPromoteNonProdStages(ctx, "REL-AUTO-APPROVE", nil)
	if err != nil {
		t.Fatalf("AutoPromoteNonProdStages (sha2): %v", err)
	}
	if !strings.HasPrefix(updated3.Deployment.DeployDecisionID, "dec_deploy_REL-AUTO-APPROVE_") {
		t.Fatalf("expected fresh SHA-scoped deploy_decision_id for sha2, got %q", updated3.Deployment.DeployDecisionID)
	}
	decsAfterSha2 := countDeployApprove()
	if len(decsAfterSha2) != 2 {
		t.Fatalf("expected 2 total deploy_approve decisions (old rejected sha1 + new pending sha2), got %d", len(decsAfterSha2))
	}
	foundSha2 := false
	for _, d := range decsAfterSha2 {
		if d.TargetSHA256 == sha2 && !d.Resolved {
			foundSha2 = true
		}
	}
	if !foundSha2 {
		t.Fatalf("expected pending deploy_approve bound to sha2, got %+v", decsAfterSha2)
	}
}

func TestReleaseReplanInvalidatesVerificationAcrossReplay(t *testing.T) {
	for _, changeSHA := range []bool{false, true} {
		name := "same SHA scope change"
		if changeSHA {
			name = "new candidate"
		}
		t.Run(name, func(t *testing.T) {
			ctx := context.Background()
			svc, rel := newStagedRelease(t)
			const caseID = "CASE-337"
			sha := rel.Deployment.CandidateSHA
			rel.State = delivery.ReleaseTesting
			rel.StageStates = map[string]delivery.ReleaseState{"st-stg": delivery.ReleaseReleased}
			rel.StageDeployedSHA = map[string]string{"st-stg": sha}
			rel.DeploymentReceipts = []delivery.DeploymentReceipt{{ReceiptID: "receipt-3", StageID: "st-stg", CandidateSHA: sha}}
			m := &rel.TestSchedule[1]
			m.Mode, m.Status, m.VerificationCaseID = delivery.MilestoneModeAgentAuto, delivery.MilestoneRunning, caseID
			target := &caseflow.VerificationTarget{ReleaseID: rel.ReleaseID, MilestoneID: m.MilestoneID, StageID: m.StageID, CandidateSHA: sha}
			scoped := WithMCPCallerScope(ctx, MCPCallerScope{CaseID: caseID, VerificationTarget: target})
			appendDeployment := func(r delivery.Release) {
				t.Helper()
				raw, err := json.Marshal(r)
				if err != nil {
					t.Fatal(err)
				}
				event := ledger.Event{Type: ledger.ReleaseDeployed, Zone: zone.Secure, Data: raw}
				event.Actor = ledger.Actor{Kind: "manager", ID: "local"}
				if _, err := svc.store.AppendGlobal(ctx, zone.Secure, event); err != nil {
					t.Fatal(err)
				}
			}
			appendDeployment(rel)
			before, err := svc.ListReleases(ctx, zone.Secure)
			if err != nil || before[rel.ReleaseID].StageBlockedByUpstream(m.StageID) {
				t.Fatalf("initial deployment: %v", err)
			}

			patch := ReleasePlanPatch{HasCases: true, IncludedCases: []string{"CASE-1", "CASE-2"}}
			if changeSHA {
				next := strings.Repeat("b", 40)
				patch = ReleasePlanPatch{CandidateSHA: &next}
			}
			updated, err := svc.UpdateReleasePlan(ctx, rel.ReleaseID, patch)
			if err != nil {
				t.Fatal(err)
			}
			if (updated.Deployment.CandidateSHA != sha) != changeSHA {
				t.Fatal("unexpected candidate")
			}
			for _, reader := range []*Service{svc, NewService(svc.store, nil)} {
				rels, err := reader.ListReleases(ctx, zone.Secure)
				if err != nil {
					t.Fatal(err)
				}
				got := rels[rel.ReleaseID]
				if got.State != delivery.ReleasePlanning || len(got.StageStates) != 0 || len(got.StageDeployedSHA) != 0 || len(got.DeploymentReceipts) != 1 || got.DeploymentReceipts[0].CandidateSHA != sha {
					t.Fatalf("invalid replay of replan: %+v", got)
				}
				reset := got.TestSchedule[1]
				if reset.VerificationCaseID != "" || reset.Status != delivery.MilestonePending || len(reset.Comments) == 0 || !strings.Contains(reset.Comments[0].Text, caseID) {
					t.Fatalf("stale verification: %+v", reset)
				}
			}
			write := func(callCtx context.Context) error {
				_, _, err := svc.UpdateReleaseMilestone(callCtx, rel.ReleaseID, m.MilestoneID, delivery.MilestonePassed, "", "", "qa")
				return err
			}
			if err := write(scoped); !errors.Is(err, ErrInvalidReleaseState) || !strings.Contains(err.Error(), "st-stg") || !strings.Contains(err.Error(), "영수증") {
				t.Fatalf("expected upstream guidance: %v", err)
			}
			if err := svc.checkConsultationTarget(ctx, &caseflow.Case{ID: caseID, Zone: zone.Secure, VerificationTarget: target}, false); !errors.Is(err, ErrInvalidReleaseState) {
				t.Fatalf("stale consultation could resume: %v", err)
			}
			updated.StageStates = map[string]delivery.ReleaseState{"st-stg": delivery.ReleaseReleased}
			updated.StageDeployedSHA = map[string]string{"st-stg": strings.Repeat("c", 40)}
			appendDeployment(updated)
			if err := write(ctx); !errors.Is(err, ErrInvalidReleaseState) {
				t.Fatalf("mismatched deployment: %v", err)
			}
			updated.StageDeployedSHA["st-stg"] = updated.Deployment.CandidateBindingHash()
			updated.State = delivery.ReleaseTesting
			appendDeployment(updated)
			if err := write(scoped); !errors.Is(err, ErrVerificationMilestoneScopeDenied) {
				t.Fatalf("old case after redeploy: %v", err)
			}
			if _, err := svc.bindVerificationCaseToMilestone(ctx, updated, updated.TestSchedule[1], "CASE-NEW", "qa"); err != nil {
				t.Fatal(err)
			}
			if err := write(scoped); !errors.Is(err, ErrVerificationMilestoneScopeDenied) {
				t.Fatalf("replaced verification could still write: %v", err)
			}
			newTarget := *target
			newTarget.CandidateSHA = updated.Deployment.CandidateSHA
			if _, err := svc.OpenCaseWithOptions(ctx, OpenCaseOptions{ID: "CASE-NEW", Goal: "reverify", Zone: zone.Secure, MaxMinutes: 30, MaxCostUSD: 2, VerificationTarget: &newTarget}); err != nil {
				t.Fatal(err)
			}
			current := WithMCPCallerScope(ctx, MCPCallerScope{CaseID: "CASE-NEW", VerificationTarget: &newTarget})
			if err := write(current); err != nil {
				t.Fatalf("valid deployment: %v", err)
			}
		})
	}
}
