package app

import (
	"context"
	"strings"
	"testing"

	"github.com/sayaya1090/nerv/internal/adapter/store/jsonl"
	"github.com/sayaya1090/nerv/internal/core/caseflow"
	"github.com/sayaya1090/nerv/internal/core/delivery"
	"github.com/sayaya1090/nerv/internal/core/ledger"
	"github.com/sayaya1090/nerv/internal/core/zone"
	"github.com/sayaya1090/nerv/internal/port"
)

func (f *fakeReleasePRConnector) BranchHead(context.Context, string) (string, error) {
	if len(f.mergedLog) == 0 && f.initialTip != "" {
		return f.initialTip, nil
	}
	return f.mergeSHA, nil
}

func TestReleasePRRepositoryScopeAndRecovery(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	store, err := jsonl.New(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	s := NewService(store, nil).WithDeploymentTier("hybrid-zones")
	s.stateRoot = t.TempDir()
	app := &fakeReleasePRConnector{name: "app", target: "org/app", allowPush: true, mergeSHA: strings.Repeat("a", 40), prs: map[int]port.GitHubPRDetail{
		17: {State: "open", BaseRef: "main", HeadSHA: strings.Repeat("d", 40)},
		18: {State: "open", BaseRef: "maintenance", HeadSHA: strings.Repeat("e", 40)},
	}}
	infra := &fakeReleasePRConnector{name: "infra", target: "org/infra", allowPush: true, mergeSHA: strings.Repeat("b", 40), prs: map[int]port.GitHubPRDetail{17: {State: "open", BaseRef: "main", HeadSHA: strings.Repeat("f", 40)}}}
	s.WithConnectors(map[string]port.ExternalConnector{"app": app, "infra": infra})
	c, err := s.OpenCase(ctx, "CASE-17", "changes", zone.Secure, 10, 1)
	if err != nil {
		t.Fatal(err)
	}
	ref, err := s.OpenCase(ctx, "CASE-19", "reference", zone.Secure, 10, 1)
	if err != nil {
		t.Fatal(err)
	}
	if err := s.RecordCaseAgentOutput(ref.Zone, CaseAgentOutputEntry{CaseID: ref.ID, Excerpt: "Compare https://github.com/org/app/pull/42", Mode: "assessment"}); err != nil {
		t.Fatal(err)
	}
	for _, pr := range []caseflow.CasePullRequest{{Repo: app.target, Number: 17}, {Repo: infra.target, Number: 17}, {Repo: app.target, Number: 18}} {
		if _, err := store.AppendCase(ctx, c.ID, ledger.Event{Type: ledger.CasePRLinked, CaseID: c.ID, Zone: c.Zone, Data: mustJSONArchive(t, pr)}); err != nil {
			t.Fatal(err)
		}
	}
	old := strings.Repeat("c", 40)
	rel := delivery.Release{ReleaseID: "REL-17", ReleaseBranch: "none", Version: "1.0", Title: "scoped merge", Zone: zone.Secure, IncludedCases: []string{c.ID, ref.ID}, TestSchedule: []delivery.TestMilestone{{MilestoneID: "qa", Title: "QA", Status: delivery.MilestonePassed}}, Deployment: delivery.DeploymentPlan{Environment: delivery.EnvStaging, Connector: app.name, CandidateSHA: old, RollbackRef: "v0"}}
	if _, err := s.PlanRelease(ctx, rel); err != nil {
		t.Fatal(err)
	}
	report := s.InspectReleasePRs(ctx, rel)
	if report.OpenCount != 3 || len(report.ReferenceURLs) != 1 {
		t.Fatalf("unexpected PR report %+v", report)
	}
	for _, preferred := range []string{"", "app"} {
		if _, _, ok := s.resolveGitHubOpsConnector(rel, preferred, "org/missing"); ok {
			t.Fatal("resolved unrelated repository")
		}
	}
	moveCaseState1601(t, store, c.ID, caseflow.Investigating, caseflow.Verified)
	if _, err := s.MergeReleasePRs(ctx, rel.ReleaseID, MergeReleasePRsRequest{PRNumber: 17}); err == nil {
		t.Fatal("accepted ambiguous PR")
	}
	for _, req := range []MergeReleasePRsRequest{{PRNumber: 17, Repo: infra.target}, {PRNumber: 18, Repo: app.target}} {
		r, err := s.MergeReleasePRs(ctx, rel.ReleaseID, req)
		if err != nil || len(r.Merged) != 1 || r.CandidateSHA != old {
			t.Fatalf("wrong target or candidate: %+v, %v", r, err)
		}
	}
	if len(infra.mergedLog) != 1 || len(app.mergedLog) != 1 || app.prs[17].Merged {
		t.Fatal("single selection merged unintended PR")
	}
	// Remote state after a merge whose local candidate write did not complete.
	pr := app.prs[17]
	pr.Merged = true
	pr.MergeSHA = app.mergeSHA
	app.prs[17] = pr
	for i, req := range []MergeReleasePRsRequest{{PRNumber: 17, Repo: app.target}, {}} {
		r, err := s.MergeReleasePRs(ctx, rel.ReleaseID, req)
		if err != nil || r.CandidateSHA != app.mergeSHA || r.UpdatedSHA != (i == 0) || len(app.mergedLog) != 1 {
			t.Fatalf("reconciliation: %+v, %v", r, err)
		}
	}
	app.mergeSHA = strings.Repeat("9", 40) // unrelated update on the same branch
	if _, err := s.MergeReleasePRs(ctx, rel.ReleaseID, MergeReleasePRsRequest{PRNumber: 17, Repo: app.target}); err == nil {
		t.Fatal("accepted an unrelated branch tip")
	}
	releases, err := s.ListReleases(ctx, rel.Zone)
	if err != nil || releases[rel.ReleaseID].Deployment.CandidateSHA != pr.MergeSHA {
		t.Fatalf("candidate changed: %v", err)
	}

}
