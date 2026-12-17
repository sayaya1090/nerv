package app

import (
	"context"
	"encoding/json"
	"strings"
	"testing"

	"github.com/sayaya1090/nerv/internal/adapter/store/jsonl"
	"github.com/sayaya1090/nerv/internal/core/delivery"
	"github.com/sayaya1090/nerv/internal/core/zone"
	"github.com/sayaya1090/nerv/internal/port"
)

type failingCILogConnector struct {
	port.ExternalConnector
	name       string
	repo       string
	summary    string
	logExcerpt string
}

func (c *failingCILogConnector) Name() string               { return c.name }
func (c *failingCILogConnector) Provider() string           { return "github" }
func (c *failingCILogConnector) Target() string             { return c.repo }
func (c *failingCILogConnector) Zone() zone.Zone            { return zone.Secure }
func (c *failingCILogConnector) AllowsPublicPush() bool     { return true }
func (c *failingCILogConnector) EndpointOrigin() string     { return "https://api.github.com" }
func (c *failingCILogConnector) RequiredWorkflows() []string { return []string{"ci.yml"} }
func (c *failingCILogConnector) FetchOpenItems(context.Context) ([]port.ExternalIssueEnvelope, []port.ExternalPREnvelope, error) {
	return nil, nil, nil
}
func (c *failingCILogConnector) FetchCommitCIStatus(_ context.Context, sha string, _ []string) ([]delivery.CIWorkflowCheck, error) {
	return []delivery.CIWorkflowCheck{{
		Provider:   "github",
		Repo:       c.repo,
		Workflow:   "ci.yml",
		CommitSHA:  sha,
		Status:     delivery.CIStatusFailed,
		Conclusion: "failure",
		RunID:      "99100",
		RunURL:     "https://github.com/" + c.repo + "/actions/runs/99100",
	}}, nil
}
func (c *failingCILogConnector) FetchRunFailureLog(_ context.Context, _ delivery.CIWorkflowCheck) (string, string, error) {
	return c.summary, c.logExcerpt, nil
}

func TestFetchReleaseCIStatus_ProjectsFailureLogOntoMilestoneAndJSON(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	st, err := jsonl.New(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	const sha = "9f3fee2a22abd152aa9051911be6c2c217938034"
	conn := &failingCILogConnector{
		name:       "github-nerv",
		repo:       "sayaya1090/nerv",
		summary:    "go-test-app (Run Go tests)",
		logExcerpt: "=== go-test-app (failure) ===\n--- FAIL: TestFoo\nFAIL\tgithub.com/sayaya1090/nerv/internal/app",
	}
	svc := NewService(st, nil).WithConnectors(map[string]port.ExternalConnector{
		"github-nerv": conn,
	})

	rel := delivery.Release{
		ReleaseID:   "REL-FAIL-LOG-1",
		Version:     "v0.10.52",
		Title:       "CI failure log projection test",
		Zone:        zone.Secure,
		State:       delivery.ReleaseTesting,
		ReleaseDate: "2026-12-17",
		Deployment: delivery.DeploymentPlan{
			Mode:              "record",
			Environment:       delivery.EnvStaging,
			CandidateSHA:      sha,
			RollbackRef:       "v0.10.51",
			Connector:         "github-nerv",
			RequiredWorkflows: []string{"ci.yml"},
		},
		TestSchedule: []delivery.TestMilestone{{
			MilestoneID: "console-build",
			StageID:     "nerv-staging",
			Title:       "Go 테스트 · GWT 콘솔 빌드",
			Mode:        "ci_auto",
			Workflow:    "ci.yml",
			PlannedDate: "2026-12-17",
			Status:      delivery.MilestonePending,
		}},
	}
	if _, err := svc.PlanRelease(ctx, rel); err != nil {
		t.Fatalf("PlanRelease: %v", err)
	}

	rep, err := svc.InspectReleaseCI(ctx, rel.ReleaseID, zone.Secure)
	if err != nil {
		t.Fatalf("InspectReleaseCI: %v", err)
	}
	if rep == nil || rep.OverallStatus != delivery.CIStatusFailed || len(rep.Checks) != 1 {
		t.Fatalf("unexpected CI report: %+v", rep)
	}
	if rep.Checks[0].FailureSummary != conn.summary || rep.Checks[0].FailureLog != conn.logExcerpt {
		t.Fatalf("expected failure summary/log on CI check, got %+v", rep.Checks[0])
	}

	rel.ProjectCIMilestones(rep)
	ms := rel.TestSchedule[0]
	if ms.Status != delivery.MilestoneFailed {
		t.Fatalf("expected milestone status=failed, got %s", ms.Status)
	}
	if ms.FailureSummary != conn.summary || ms.FailureLog != conn.logExcerpt {
		t.Fatalf("expected milestone failure fields populated, got summary=%q log=%q", ms.FailureSummary, ms.FailureLog)
	}

	raw, err := json.Marshal(rel)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(raw), `"failure_summary":"go-test-app (Run Go tests)"`) ||
		!strings.Contains(string(raw), `"failure_log":`) {
		t.Fatalf("expected failure_summary and failure_log serialized in release overview JSON, got:\n%s", string(raw))
	}
}
