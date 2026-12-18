package app_test

import (
	"context"
	"errors"
	"testing"

	"github.com/sayaya1090/nerv/internal/adapter/declass"
	"github.com/sayaya1090/nerv/internal/adapter/store/jsonl"
	"github.com/sayaya1090/nerv/internal/app"
	"github.com/sayaya1090/nerv/internal/core/delivery"
	"github.com/sayaya1090/nerv/internal/core/zone"
)

func TestCandidateBinding_MultiRepoEndToEndInvalidatesStaleVerificationAndApproval(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	st, err := jsonl.New(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	svc := app.NewService(st, declass.New())

	if _, err := svc.OpenCase(ctx, "CASE-CAND-1", "다중 저장소 배포 후보 바인딩 회귀 검증", zone.Secure, 30, 3.0); err != nil {
		t.Fatal(err)
	}

	shaF1 := "1111111111111111111111111111111111111111"
	shaB1 := "2222222222222222222222222222222222222222"
	shaB2 := "3333333333333333333333333333333333333333"

	rel := delivery.Release{
		ReleaseID:   "REL-CAND-1",
		Version:     "v2.1.0",
		Title:       "Frontend + Backend Coordinated Release",
		Zone:        zone.Secure,
		FreezeDate:  "2026-12-07",
		ReleaseDate: "2026-12-08",
		Deployment: delivery.DeploymentPlan{
			Environment: delivery.EnvProduction,
			Strategy:    delivery.StrategyRolling,
			RollbackRef: "v2.0.0",
			Candidates: []delivery.ReleaseCandidateTarget{
				{
					Repo:           "frontend",
					CommitSHA:      shaF1,
					ArtifactID:     "fe-bundle-1.0.0",
					ArtifactURI:    "oci://registry.local/frontend:1.0.0",
					ArtifactDigest: "sha256:fe111",
				},
				{
					Repo:           "backend",
					CommitSHA:      shaB1,
					ArtifactID:     "be-image-1.0.0",
					ArtifactURI:    "oci://registry.local/backend:1.0.0",
					ArtifactDigest: "sha256:be111",
				},
			},
		},
		TestSchedule: []delivery.TestMilestone{
			{
				MilestoneID: "m-fe-stg",
				Title:       "Frontend Staging Verification",
				TargetRepo:  "frontend",
				Environment: "staging",
				PlannedDate: "2026-12-07",
				Status:      delivery.MilestonePending,
			},
			{
				MilestoneID: "m-be-stg",
				Title:       "Backend Staging Verification",
				TargetRepo:  "backend",
				Environment: "staging",
				PlannedDate: "2026-12-07",
				Status:      delivery.MilestonePending,
			},
		},
	}

	if _, err := svc.PlanRelease(ctx, rel); err != nil {
		t.Fatalf("PlanRelease failed: %v", err)
	}

	// Requesting deploy approval before milestones pass must be blocked.
	if err := svc.RequestDeployApproval(ctx, "CASE-CAND-1", "dec_dep_early", "REL-CAND-1"); !errors.Is(err, delivery.ErrReleaseNotReady) {
		t.Fatalf("expected ErrReleaseNotReady before milestones pass, got %v", err)
	}

	// Pass both repo milestones and verify candidate SHA, repo, environment, and artifact bindings are persisted.
	if _, _, err := svc.UpdateReleaseMilestone(ctx, "REL-CAND-1", "m-fe-stg", delivery.MilestonePassed, "", "", ""); err != nil {
		t.Fatalf("pass m-fe-stg failed: %v", err)
	}
	afterPass, _, err := svc.UpdateReleaseMilestone(ctx, "REL-CAND-1", "m-be-stg", delivery.MilestonePassed, "", "", "")
	if err != nil {
		t.Fatalf("pass m-be-stg failed: %v", err)
	}

	mFE := afterPass.TestSchedule[0]
	if mFE.VerifiedRepo != "frontend" || mFE.VerifiedSHA != shaF1 || mFE.VerifiedEnvironment != "staging" ||
		mFE.VerifiedArtifactID != "fe-bundle-1.0.0" || mFE.VerifiedArtifactDigest != "sha256:fe111" {
		t.Fatalf("unexpected frontend milestone binding: %+v", mFE)
	}
	mBE := afterPass.TestSchedule[1]
	if mBE.VerifiedRepo != "backend" || mBE.VerifiedSHA != shaB1 || mBE.VerifiedEnvironment != "staging" ||
		mBE.VerifiedArtifactID != "be-image-1.0.0" || mBE.VerifiedArtifactDigest != "sha256:be111" {
		t.Fatalf("unexpected backend milestone binding: %+v", mBE)
	}

	// Request and approve deploy for candidate snapshot v1.
	if err := svc.RequestDeployApproval(ctx, "CASE-CAND-1", "dec_dep_v1", "REL-CAND-1"); err != nil {
		t.Fatalf("RequestDeployApproval v1 failed: %v", err)
	}
	globalDecs, err := svc.GlobalDecisions(ctx)
	if err != nil {
		t.Fatal(err)
	}
	pinned := globalDecs["dec_dep_v1"].CandidateTargets
	if len(pinned) != 2 || pinned[0].Repo != "frontend" || pinned[0].CommitSHA != shaF1 || pinned[1].Repo != "backend" || pinned[1].CommitSHA != shaB1 {
		t.Fatalf("approval targets were not pinned to the decision: %+v", pinned)
	}
	if err := svc.ResolveDecision(ctx, "CASE-CAND-1", "dec_dep_v1", "approve_deploy"); err != nil {
		t.Fatalf("ResolveDecision v1 failed: %v", err)
	}

	// Now update ONLY backend's candidate SHA and artifact!
	updated, err := svc.UpdateReleasePlan(ctx, "REL-CAND-1", app.ReleasePlanPatch{
		HasCandidates: true,
		Candidates: []delivery.ReleaseCandidateTarget{
			{
				Repo:           "frontend",
				CommitSHA:      shaF1,
				ArtifactID:     "fe-bundle-1.0.0",
				ArtifactURI:    "oci://registry.local/frontend:1.0.0",
				ArtifactDigest: "sha256:fe111",
			},
			{
				Repo:           "backend",
				CommitSHA:      shaB2,
				ArtifactID:     "be-image-1.0.1",
				ArtifactURI:    "oci://registry.local/backend:1.0.1",
				ArtifactDigest: "sha256:be222",
			},
		},
	})
	if err != nil {
		t.Fatalf("UpdateReleasePlan failed: %v", err)
	}

	// Frontend milestone (unchanged repo/SHA/artifact) remains valid, while backend milestone is invalidated.
	if updated.TestSchedule[0].Status != delivery.MilestonePassed || updated.TestSchedule[0].VerifiedSHA != shaF1 {
		t.Fatalf("expected unchanged frontend milestone preserved, got %+v", updated.TestSchedule[0])
	}
	if updated.TestSchedule[1].Status != delivery.MilestonePending || updated.TestSchedule[1].VerifiedSHA != "" {
		t.Fatalf("expected updated backend milestone invalidated to pending, got %+v", updated.TestSchedule[1])
	}

	// Prior approval and stale backend verification MUST NOT unlock request-deploy or deploy.
	if err := svc.RequestDeployApproval(ctx, "CASE-CAND-1", "dec_dep_v2", "REL-CAND-1"); !errors.Is(err, delivery.ErrReleaseNotReady) {
		t.Fatalf("expected request-deploy blocked until backend re-verified, got %v", err)
	}
	if _, err := svc.DeployRelease(ctx, "REL-CAND-1", ""); !errors.Is(err, delivery.ErrReleaseNotReady) {
		t.Fatalf("expected deploy blocked after backend candidate update, got %v", err)
	}

	// Re-verify backend milestone on shaB2.
	reverified, _, err := svc.UpdateReleaseMilestone(ctx, "REL-CAND-1", "m-be-stg", delivery.MilestonePassed, "", "", "")
	if err != nil {
		t.Fatalf("re-verify m-be-stg failed: %v", err)
	}
	if reverified.TestSchedule[1].VerifiedSHA != shaB2 || reverified.TestSchedule[1].VerifiedArtifactID != "be-image-1.0.1" {
		t.Fatalf("expected backend milestone bound to shaB2 + be-image-1.0.1, got %+v", reverified.TestSchedule[1])
	}

	// Still blocked from deploying without a fresh approval bound to the new candidate snapshot!
	if _, err := svc.DeployRelease(ctx, "REL-CAND-1", ""); !errors.Is(err, delivery.ErrReleaseNotReady) {
		t.Fatalf("expected deploy blocked without fresh deploy_approve for new candidate, got %v", err)
	}

	// Request & resolve fresh deploy_approve for the updated candidate snapshot -> deploy succeeds!
	if err := svc.RequestDeployApproval(ctx, "CASE-CAND-1", "dec_dep_v2", "REL-CAND-1"); err != nil {
		t.Fatalf("RequestDeployApproval v2 failed: %v", err)
	}
	if err := svc.ResolveDecision(ctx, "CASE-CAND-1", "dec_dep_v2", "approve_deploy"); err != nil {
		t.Fatalf("ResolveDecision v2 failed: %v", err)
	}
	deployed, err := svc.DeployRelease(ctx, "REL-CAND-1", "")
	if err != nil {
		t.Fatalf("DeployRelease v2 failed: %v", err)
	}
	if deployed.State != delivery.ReleaseReleased {
		t.Fatalf("expected ReleaseReleased, got %s", deployed.State)
	}
}
