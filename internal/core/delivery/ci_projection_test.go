package delivery_test

import (
	"testing"

	"github.com/sayaya1090/nerv/internal/core/delivery"
)

func TestProjectCIMilestones_DispatchObservedAndCaseInsensitive(t *testing.T) {
	t.Parallel()
	const sha = "a1b2c3d4e5f6a1b2c3d4e5f6a1b2c3d4e5f6a1b2"
	rel := delivery.Release{
		ReleaseID: "REL-v0.43.0",
		State:     delivery.ReleaseTesting,
		TargetIDs: []string{"magi-staging", "magi-production"},
		StageUpstreams: map[string][]string{
			"magi-production": {"magi-staging"},
		},
		StageStates: map[string]delivery.ReleaseState{
			"magi-staging": delivery.ReleaseTesting,
		},
		Deployment: delivery.DeploymentPlan{
			CandidateSHA: sha,
			Connector:    "github-magi",
		},
		TestSchedule: []delivery.TestMilestone{
			{
				MilestoneID: "ms-ci",
				StageID:     "magi-staging",
				Title:       "CI",
				Workflow:    "ci.yml",
				Trigger:     "observe",
				Status:      delivery.MilestonePending,
			},
			{
				MilestoneID: "ms-goreleaser",
				StageID:     "magi-production",
				Title:       "GoReleaser",
				Workflow:    "release.yml",
				Trigger:     "dispatch",
				Status:      delivery.MilestonePending,
			},
		},
		TestDispatches: map[string]delivery.TestDispatch{
			"magi-production:release.yml": {
				State:        "observed",
				CandidateSHA: sha,
				RunID:        "48466320282",
			},
		},
	}

	report := &delivery.ReleaseCIReport{
		Connector:    "github-magi",
		Repo:         "sayaya1090/magi",
		CandidateSHA: "A1B2C3D4E5F6A1B2C3D4E5F6A1B2C3D4E5F6A1B2",
		Checks: []delivery.CIWorkflowCheck{
			{
				Provider:    "github",
				Repo:        "Sayaya1090/magi",
				Workflow:    "ci.yml",
				CommitSHA:   sha,
				Status:      delivery.CIStatusPassed,
				RunID:       "48466300001",
				RunURL:      "https://github.com/sayaya1090/magi/actions/runs/48466300001",
				CompletedAt: "2026-12-10T12:00:00Z",
			},
			{
				Provider:    "github",
				Repo:        "Sayaya1090/magi",
				Workflow:    "release.yml",
				CommitSHA:   sha,
				Status:      delivery.CIStatusPassed,
				RunID:       "48466320282",
				RunURL:      "https://github.com/sayaya1090/magi/actions/runs/48466320282",
				CompletedAt: "2026-12-10T12:05:00Z",
			},
		},
	}

	// While upstream magi-staging is not yet released, staging passes but production remains blocked/pending.
	rel.ProjectCIMilestones(report)
	if rel.TestSchedule[0].Status != delivery.MilestonePassed {
		t.Fatalf("expected staging ci.yml passed, got %s", rel.TestSchedule[0].Status)
	}
	if rel.TestSchedule[1].Status != delivery.MilestonePending {
		t.Fatalf("expected production goreleaser pending while staging unreleased, got %s", rel.TestSchedule[1].Status)
	}

	// Once magi-staging is released, production goreleaser (observed dispatch run_id=48466320282) projects as passed.
	rel.StageStates["magi-staging"] = delivery.ReleaseReleased
	rel.ProjectCIMilestones(report)
	if rel.TestSchedule[1].Status != delivery.MilestonePassed {
		t.Fatalf("expected production goreleaser passed after staging released, got %s", rel.TestSchedule[1].Status)
	}
	if rel.TestSchedule[1].ArtifactURI != "https://github.com/sayaya1090/magi/actions/runs/48466320282" {
		t.Fatalf("unexpected artifact URI: %q", rel.TestSchedule[1].ArtifactURI)
	}
}
