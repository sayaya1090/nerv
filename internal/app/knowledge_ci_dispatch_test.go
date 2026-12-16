package app_test

import (
	"context"
	"slices"
	"testing"

	"github.com/sayaya1090/nerv/internal/adapter/declass"
	"github.com/sayaya1090/nerv/internal/adapter/store/jsonl"
	"github.com/sayaya1090/nerv/internal/app"
	"github.com/sayaya1090/nerv/internal/core/delivery"
	"github.com/sayaya1090/nerv/internal/core/zone"
	"github.com/sayaya1090/nerv/internal/port"
)

type stubDispatchCIConnector struct {
	stubDeliverableConnector
	requestedWFs []string
	runByID      map[string]delivery.CIWorkflowCheck
}

func (s *stubDispatchCIConnector) FetchCommitCIStatus(_ context.Context, _ string, requiredWorkflows []string) ([]delivery.CIWorkflowCheck, error) {
	s.requestedWFs = slices.Clone(requiredWorkflows)
	return slices.Clone(s.checks), nil
}

func (s *stubDispatchCIConnector) DispatchReleaseRun(context.Context, string, string, string, map[string]string) (string, error) {
	return "", nil
}

func (s *stubDispatchCIConnector) FetchReleaseRun(_ context.Context, workflow, sha, runID string) (delivery.CIWorkflowCheck, error) {
	if chk, ok := s.runByID[runID]; ok {
		return chk, nil
	}
	return delivery.CIWorkflowCheck{
		Provider:  s.provider,
		Repo:      s.target,
		Workflow:  workflow,
		CommitSHA: sha,
		Status:    delivery.CIStatusMissing,
	}, nil
}

func TestInspectCommitCI_IncludesScheduleWorkflowsAndReplacesMissingDispatchRun(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	st, err := jsonl.New(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	const sha = "a1b2c3d4e5f6a1b2c3d4e5f6a1b2c3d4e5f6a1b2"
	conn := &stubDispatchCIConnector{
		stubDeliverableConnector: stubDeliverableConnector{
			name:     "github-magi",
			provider: "github",
			target:   "sayaya1090/magi",
			z:        zone.Secure,
			checks: []delivery.CIWorkflowCheck{
				{
					Provider:    "github",
					Repo:        "sayaya1090/magi",
					Workflow:    "ci.yml",
					CommitSHA:   sha,
					Status:      delivery.CIStatusPassed,
					RunID:       "48466300001",
					RunURL:      "https://github.com/sayaya1090/magi/actions/runs/48466300001",
					CompletedAt: "2026-12-10T12:00:00Z",
				},
				{
					Provider:  "github",
					Repo:      "sayaya1090/magi",
					Workflow:  "release.yml",
					CommitSHA: sha,
					Status:    delivery.CIStatusMissing,
				},
			},
		},
		runByID: map[string]delivery.CIWorkflowCheck{
			"48466320282": {
				Provider:    "github",
				Repo:        "sayaya1090/magi",
				Workflow:    "release.yml",
				CommitSHA:   sha,
				Status:      delivery.CIStatusPassed,
				RunID:       "48466320282",
				RunURL:      "https://github.com/sayaya1090/magi/actions/runs/48466320282",
				CompletedAt: "2026-12-10T12:05:00Z",
			},
		},
	}

	svc := app.NewService(st, declass.New()).
		WithConnectors(map[string]port.ExternalConnector{"github-magi": conn})

	rel := delivery.Release{
		ReleaseID: "REL-v0.43.0",
		Version:   "v0.43.0",
		Zone:      zone.Secure,
		State:     delivery.ReleaseTesting,
		TargetIDs: []string{"magi-staging", "magi-production"},
		StageStates: map[string]delivery.ReleaseState{
			"magi-staging": delivery.ReleaseReleased,
		},
		StageUpstreams: map[string][]string{
			"magi-production": {"magi-staging"},
		},
		Deployment: delivery.DeploymentPlan{
			CandidateSHA:      sha,
			Connector:         "github-magi",
			RequiredWorkflows: []string{"ci.yml"},
		},
		TestSchedule: []delivery.TestMilestone{
			{
				MilestoneID: "ms-ci",
				StageID:     "magi-staging",
				Title:       "CI",
				Workflow:    "ci.yml",
				Trigger:     "observe",
				Status:      delivery.MilestonePassed,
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

	var _ port.ReleaseRunDispatcher = conn
	rep, err := svc.InspectCommitCI(ctx, rel, sha, zone.Secure)
	if err != nil {
		t.Fatalf("InspectCommitCI: %v", err)
	}
	if !slices.Contains(conn.requestedWFs, "release.yml") {
		t.Fatalf("expected InspectCommitCI to include schedule workflow release.yml in requestedWFs, got %v", conn.requestedWFs)
	}
	if rep.OverallStatus != delivery.CIStatusPassed {
		t.Fatalf("expected OverallStatus=passed after replacing missing dispatch placeholder, got %s (checks=%+v)", rep.OverallStatus, rep.Checks)
	}
	rel.ProjectCIMilestones(rep)
	if rel.TestSchedule[1].Status != delivery.MilestonePassed {
		t.Fatalf("expected goreleaser milestone passed, got %s", rel.TestSchedule[1].Status)
	}
}
