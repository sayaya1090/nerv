package delivery_test

import (
	"strings"
	"testing"
	"time"

	"github.com/sayaya1090/nerv/internal/core/delivery"
	"github.com/sayaya1090/nerv/internal/core/zone"
)

func TestCandidateBinding_MultiRepoSnapshotAndArtifactInvalidation(t *testing.T) {
	t.Parallel()
	shaF1 := "1111111111111111111111111111111111111111"
	shaB1 := "2222222222222222222222222222222222222222"
	shaB2 := "3333333333333333333333333333333333333333"

	planA := delivery.DeploymentPlan{
		Environment: delivery.EnvProduction,
		Strategy:    delivery.StrategyRolling,
		RollbackRef: "v1.0.0",
		Candidates: []delivery.ReleaseCandidateTarget{
			{
				TargetID:       "st-prod",
				Repo:           "frontend",
				CommitSHA:      shaF1,
				ArtifactID:     "fe-dist-1.0.0",
				ArtifactURI:    "oci://registry.example/fe:1.0.0",
				ArtifactDigest: "sha256:aaa111",
			},
			{
				TargetID:       "st-prod",
				Repo:           "backend",
				CommitSHA:      shaB1,
				ArtifactID:     "be-img-1.0.0",
				ArtifactURI:    "oci://registry.example/be:1.0.0",
				ArtifactDigest: "sha256:bbb111",
			},
		},
		DeployDecisionID: "dec_deploy_multi",
	}
	// CandidateBindingHash must be order-independent across repos.
	planReordered := planA
	planReordered.Candidates = []delivery.ReleaseCandidateTarget{planA.Candidates[1], planA.Candidates[0]}
	hash1 := planA.CandidateBindingHash()
	if !strings.HasPrefix(hash1, "cand:") {
		t.Fatalf("expected cand: binding hash, got %q", hash1)
	}
	if got := planReordered.CandidateBindingHash(); got != hash1 {
		t.Fatalf("expected order-independent binding hash %q, got %q", hash1, got)
	}

	rel := delivery.Release{
		ReleaseID:   "REL-MULTI-1",
		Version:     "v2.0.0",
		Title:       "Multi-repo release",
		Zone:        zone.Secure,
		State:       delivery.ReleaseTesting,
		FreezeDate:  "2026-12-07",
		ReleaseDate: "2026-12-08",
		Deployment:  planA,
		TestSchedule: []delivery.TestMilestone{
			{
				MilestoneID:            "m-fe",
				Title:                  "Frontend Staging E2E",
				TargetRepo:             "frontend",
				Environment:            "staging",
				Status:                 delivery.MilestonePassed,
				VerifiedSHA:            shaF1,
				VerifiedRepo:           "frontend",
				VerifiedEnvironment:    "staging",
				VerifiedArtifactID:     "fe-dist-1.0.0",
				VerifiedArtifactDigest: "sha256:aaa111",
			},
			{
				MilestoneID:            "m-be",
				Title:                  "Backend Staging Integration",
				TargetRepo:             "backend",
				Environment:            "staging",
				Status:                 delivery.MilestonePassed,
				VerifiedSHA:            shaB1,
				VerifiedRepo:           "backend",
				VerifiedEnvironment:    "staging",
				VerifiedArtifactID:     "be-img-1.0.0",
				VerifiedArtifactDigest: "sha256:bbb111",
			},
		},
	}

	resolved := map[string]delivery.VerifiedDecision{
		"dec_deploy_multi": {
			DecisionID:     "dec_deploy_multi",
			Kind:           "deploy_approve",
			RefID:          "REL-MULTI-1",
			TargetSHA:      hash1,
			SelectedOption: "approve_deploy",
		},
	}

	rep := rel.CheckReadiness(nil, resolved, time.Unix(1700000000, 0))
	if !rep.Ready || rep.MilestonesPassed != 2 {
		t.Fatalf("expected multi-repo release ready with 2 passed milestones, got ready=%v passed=%d blockers=%v",
			rep.Ready, rep.MilestonesPassed, rep.Blockers)
	}

	// Update ONLY backend commit SHA -> backend milestone & deploy approval must be invalidated,
	// while frontend milestone remains valid for shaF1.
	rel.Deployment.Candidates[1].CommitSHA = shaB2
	hash2 := rel.Deployment.CandidateBindingHash()
	if hash2 == hash1 {
		t.Fatalf("expected CandidateBindingHash to change after backend SHA update")
	}

	if ok, reason := rel.MilestoneVerificationMatchesCandidate(rel.TestSchedule[0]); !ok {
		t.Fatalf("expected unchanged frontend milestone to remain valid, got %q", reason)
	}
	if ok, reason := rel.MilestoneVerificationMatchesCandidate(rel.TestSchedule[1]); ok || !strings.Contains(reason, "backend") {
		t.Fatalf("expected backend milestone invalidated with repo reason, got ok=%v reason=%q", ok, reason)
	}

	repAfter := rel.CheckReadiness(nil, resolved, time.Unix(1700000000, 0))
	if repAfter.Ready {
		t.Fatalf("expected readiness blocked after backend SHA change")
	}
	if repAfter.MilestonesPassed != 1 {
		t.Fatalf("expected only unchanged frontend milestone counted as passed (1), got %d", repAfter.MilestonesPassed)
	}
	joined := strings.Join(repAfter.Blockers, " | ")
	if !strings.Contains(joined, "후보 변경으로 재검증 필요") {
		t.Fatalf("expected candidate mismatch milestone blocker, got %v", repAfter.Blockers)
	}
	if !strings.Contains(joined, "deploy_approve 재승인 필요") {
		t.Fatalf("expected stale deploy approval blocker, got %v", repAfter.Blockers)
	}

	// Changing frontend artifact digest (even with same SHA) must also invalidate frontend milestone.
	rel.Deployment.Candidates[0].ArtifactDigest = "sha256:aaa999"
	if ok, reason := rel.MilestoneVerificationMatchesCandidate(rel.TestSchedule[0]); ok || !strings.Contains(reason, "다이제스트") {
		t.Fatalf("expected frontend milestone invalidated on artifact digest change, got ok=%v reason=%q", ok, reason)
	}
}

func TestProjectCIMilestones_RecordsRepoEnvironmentAndArtifact(t *testing.T) {
	t.Parallel()
	sha := "aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa"
	rel := delivery.Release{
		ReleaseID: "REL-CI-BIND",
		Deployment: delivery.DeploymentPlan{
			Environment:  delivery.EnvStaging,
			Connector:    "github-fe",
			CandidateSHA: sha,
			Candidates: []delivery.ReleaseCandidateTarget{
				{
					Repo:           "org/frontend",
					CommitSHA:      sha,
					ArtifactID:     "fe-dist-42",
					ArtifactDigest: "sha256:deadbeef",
				},
			},
		},
		TestSchedule: []delivery.TestMilestone{
			{
				MilestoneID: "m-ci",
				Title:       "CI Unit",
				TargetRepo:  "org/frontend",
				Workflow:    "ci.yml",
				Environment: "staging",
			},
		},
	}

	rel.ProjectCIMilestones(&delivery.ReleaseCIReport{
		Connector:    "github-fe",
		Repo:         "org/frontend",
		CandidateSHA: sha,
		Checks: []delivery.CIWorkflowCheck{
			{
				Workflow:    "ci.yml",
				Repo:        "org/frontend",
				CommitSHA:   sha,
				RunID:       "run-1",
				RunURL:      "https://github.com/org/frontend/actions/runs/1",
				Status:      delivery.CIStatusPassed,
				CompletedAt: "2026-12-07T01:00:00Z",
			},
		},
	})

	m := rel.TestSchedule[0]
	if m.Status != delivery.MilestonePassed {
		t.Fatalf("expected CI milestone passed, got %s", m.Status)
	}
	if m.VerifiedRepo != "org/frontend" || m.VerifiedSHA != sha || m.VerifiedEnvironment != "staging" ||
		m.VerifiedArtifactID != "fe-dist-42" || m.VerifiedArtifactDigest != "sha256:deadbeef" {
		t.Fatalf("unexpected milestone binding metadata: %+v", m)
	}
}
