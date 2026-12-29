package app_test

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/sayaya1090/nerv/internal/adapter/declass"
	"github.com/sayaya1090/nerv/internal/adapter/store/jsonl"
	"github.com/sayaya1090/nerv/internal/app"
	"github.com/sayaya1090/nerv/internal/core/delivery"
	"github.com/sayaya1090/nerv/internal/core/zone"
)

func TestPostDeployVerification_VerifiedDriftDegradedGateAndRollback(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	st, err := jsonl.New(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	svc := app.NewService(st, declass.New())

	if _, err := svc.OpenCase(ctx, "CASE-PD-1", "배포 후 대조 검증 및 롤백 연계 테스트", zone.Secure, 30, 3.0); err != nil {
		t.Fatal(err)
	}
	svc.WithProjects(map[string]delivery.Project{
		"st-stg": {
			BackMergeSettings: delivery.BackMergeSettings{BackMergeMode: "disabled", PRUsage: "allowed"}, ProjectID: "st-stg",
			Name:               "Staging",
			Zone:               zone.Secure,
			DefaultEnvironment: delivery.EnvStaging,
			DeploymentMode:     "manual",
		},
		"st-prod": {
			BackMergeSettings: delivery.BackMergeSettings{BackMergeMode: "disabled", PRUsage: "allowed"}, ProjectID: "st-prod",
			Name:               "Staging-2",
			Zone:               zone.Secure,
			DefaultEnvironment: delivery.EnvStaging,
			DeploymentMode:     "manual",
			UpstreamTargets:    []string{"st-stg"},
		},
	})

	const (
		shaDeployed = "1111111111111111111111111111111111111111"
		shaDrifted  = "9999999999999999999999999999999999999999"
	)

	// 1. Multi-stage release: st-stg -> st-prod
	rel := delivery.Release{
		ReleaseID:      "REL-PD-1",
		ProjectID:      "st-stg",
		TargetIDs:      []string{"st-stg", "st-prod"},
		StageUpstreams: map[string][]string{"st-prod": {"st-stg"}},
		Version:        "v4.0.0",
		Title:          "Post-deploy verification gate test",
		Zone:           zone.Secure,
		FreezeDate:     "2026-12-07",
		ReleaseDate:    "2026-12-08",
		Deployment: delivery.DeploymentPlan{
			Environment:  delivery.EnvStaging,
			Strategy:     delivery.StrategyRolling,
			RollbackRef:  "v3.9.0",
			CandidateSHA: shaDeployed,
		},
		TestSchedule: []delivery.TestMilestone{
			{MilestoneID: "m-stg", StageID: "st-stg", Title: "Staging QA", PlannedDate: "2026-12-07", Status: delivery.MilestonePassed},
			{MilestoneID: "m-prod", StageID: "st-prod", Title: "Prod QA", PlannedDate: "2026-12-08", Status: delivery.MilestonePassed},
		},
	}
	if _, err := svc.PlanRelease(ctx, rel); err != nil {
		t.Fatalf("PlanRelease failed: %v", err)
	}

	// Deploy staging stage first.
	if _, err := svc.DeployReleaseStage(ctx, "REL-PD-1", shaDeployed, "st-stg"); err != nil {
		t.Fatalf("DeployReleaseStage st-stg failed: %v", err)
	}

	// 2. Verified case: revision matches + GitOps Healthy + Canary Healthy -> verified, no rollback recommended.
	_, verOK, err := svc.VerifyReleasePostDeploy(ctx, "REL-PD-1", "st-stg",
		&delivery.ReleaseGitOpsReport{
			SyncStatus:     delivery.GitOpsSynced,
			SyncedRevision: shaDeployed,
			RevisionMatch:  true,
			HealthStatus:   delivery.GitOpsHealthy,
		},
		&delivery.ReleaseCanaryReport{
			State: delivery.CanaryHealthy,
		},
	)
	if err != nil {
		t.Fatalf("VerifyReleasePostDeploy (verified) failed: %v", err)
	}
	if verOK == nil || verOK.Status != delivery.PostDeployVerified || verOK.RollbackRecommended {
		t.Fatalf("expected verified verdict without rollback recommendation, got %+v", verOK)
	}

	// 3. Drifted case: live cluster revision != deployed SHA -> drifted, rollback recommended, downstream st-prod BLOCKED!
	driftedRel, verDrift, err := svc.VerifyReleasePostDeploy(ctx, "REL-PD-1", "st-stg",
		&delivery.ReleaseGitOpsReport{
			SyncStatus:     delivery.GitOpsSynced,
			SyncedRevision: shaDrifted,
			RevisionMatch:  false,
			HealthStatus:   delivery.GitOpsHealthy,
		},
		nil,
	)
	if err != nil {
		t.Fatalf("VerifyReleasePostDeploy (drifted) failed: %v", err)
	}
	if verDrift == nil || verDrift.Status != delivery.PostDeployDrifted || !verDrift.RollbackRecommended || verDrift.RollbackTarget != "v3.9.0" {
		t.Fatalf("expected drifted verdict with rollback_target=v3.9.0, got %+v", verDrift)
	}
	if rep := driftedRel.CheckStageReadiness("st-prod", delivery.EnvStaging, nil, nil, time.Now()); rep.Ready {
		t.Fatalf("expected st-prod readiness blocked on upstream drift, got ready=true")
	}
	if _, err := svc.DeployReleaseStage(ctx, "REL-PD-1", shaDeployed, "st-prod"); !errors.Is(err, delivery.ErrPostDeployUnhealthy) {
		t.Fatalf("expected ErrPostDeployUnhealthy blocking st-prod promotion on drift, got %v", err)
	}

	// 4. Degraded case (canary breached) -> degraded, rollback recommended, Markdown exposes alert + rollback anchor.
	degradedRel, verDeg, err := svc.VerifyReleasePostDeploy(ctx, "REL-PD-1", "st-stg",
		&delivery.ReleaseGitOpsReport{
			SyncStatus:     delivery.GitOpsSynced,
			SyncedRevision: shaDeployed,
			RevisionMatch:  true,
			HealthStatus:   delivery.GitOpsHealthy,
		},
		&delivery.ReleaseCanaryReport{
			State: delivery.CanaryBreached,
		},
	)
	if err != nil {
		t.Fatalf("VerifyReleasePostDeploy (degraded) failed: %v", err)
	}
	if verDeg == nil || verDeg.Status != delivery.PostDeployDegraded || !verDeg.RollbackRecommended {
		t.Fatalf("expected degraded verdict on canary breach, got %+v", verDeg)
	}
	md := delivery.RenderReleaseMarkdown(degradedRel, nil, nil, time.Now())
	for _, want := range []string{"배포 후 운영 상태 대조 검증 (Post-Deploy Verification)", "degraded", "롤백 권고", "v3.9.0"} {
		if !strings.Contains(md, want) {
			t.Fatalf("expected Markdown deliverable to contain %q, got:\n%s", want, md)
		}
	}

	// 5. Clear anomaly back to verified, promote st-prod to ReleaseReleased, then simulate post-deploy degradation -> RollbackRelease preserves post-deploy audit trail!
	if _, _, err := svc.VerifyReleasePostDeploy(ctx, "REL-PD-1", "st-stg",
		&delivery.ReleaseGitOpsReport{
			SyncStatus:     delivery.GitOpsSynced,
			SyncedRevision: shaDeployed,
			RevisionMatch:  true,
			HealthStatus:   delivery.GitOpsHealthy,
		},
		&delivery.ReleaseCanaryReport{State: delivery.CanaryHealthy},
	); err != nil {
		t.Fatalf("VerifyReleasePostDeploy recovery failed: %v", err)
	}
	if _, err := svc.DeployReleaseStage(ctx, "REL-PD-1", shaDeployed, "st-prod"); err != nil {
		t.Fatalf("DeployReleaseStage st-prod after recovery failed: %v", err)
	}
	if _, _, err := svc.VerifyReleasePostDeploy(ctx, "REL-PD-1", "st-prod",
		&delivery.ReleaseGitOpsReport{
			SyncStatus:     delivery.GitOpsSynced,
			SyncedRevision: shaDeployed,
			RevisionMatch:  true,
			HealthStatus:   delivery.GitOpsDegraded,
		},
		nil,
	); err != nil {
		t.Fatalf("VerifyReleasePostDeploy prod degraded failed: %v", err)
	}

	rolledBack, err := svc.RollbackRelease(ctx, "REL-PD-1", "운영 헬스 이상으로 긴급 롤백")
	if err != nil {
		t.Fatalf("RollbackRelease failed: %v", err)
	}
	if rolledBack.State != delivery.ReleaseRolledBack {
		t.Fatalf("expected ReleaseRolledBack, got %s", rolledBack.State)
	}
	if rolledBack.PostDeploy == nil || rolledBack.PostDeploy.Status != delivery.PostDeployDegraded {
		t.Fatalf("expected PostDeploy verification preserved on rolled-back release, got %+v", rolledBack.PostDeploy)
	}
	if !strings.Contains(rolledBack.Deployment.RollbackReason, "[post-deploy degraded:") ||
		!strings.Contains(rolledBack.Deployment.RollbackReason, "rollback_target=v3.9.0") {
		t.Fatalf("expected RollbackReason to preserve post-deploy verdict and rollback target, got %q", rolledBack.Deployment.RollbackReason)
	}

	// Verify persistence across ledger replay.
	rels, err := svc.ListReleases(ctx, zone.Secure)
	if err != nil {
		t.Fatal(err)
	}
	reloaded := rels["REL-PD-1"]
	if reloaded.PostDeploy == nil || reloaded.PostDeploy.Status != delivery.PostDeployDegraded || reloaded.State != delivery.ReleaseRolledBack {
		t.Fatalf("expected rolled-back PostDeploy persisted across replay, got %+v", reloaded)
	}
}
