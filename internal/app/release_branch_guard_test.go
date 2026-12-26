package app

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
	"testing"

	"github.com/sayaya1090/nerv/internal/adapter/store/jsonl"
	"github.com/sayaya1090/nerv/internal/core/archetype"
	"github.com/sayaya1090/nerv/internal/core/caseflow"
	"github.com/sayaya1090/nerv/internal/core/delivery"
	"github.com/sayaya1090/nerv/internal/core/ledger"
	"github.com/sayaya1090/nerv/internal/core/zone"
	"github.com/sayaya1090/nerv/internal/port"
)

const testDedicatedBranch = "release/v9.1"

type branchGuardConnector struct {
	*fakeReleasePRConnector
	included bool
}

func (f *branchGuardConnector) BranchHead(_ context.Context, branch string) (string, error) {
	if branch != testDedicatedBranch {
		return "", errors.New("unexpected branch: " + branch)
	}
	return f.mergeSHA, nil
}
func (f *branchGuardConnector) CompareRefs(_ context.Context, base, head string) (port.GitHubCompareResult, error) {
	if base == f.mergeSHA && f.included && head == strings.Repeat("b", 40) {
		return port.GitHubCompareResult{Status: "behind", BehindBy: 1}, nil
	}
	return port.GitHubCompareResult{Status: "diverged", AheadBy: 1}, nil
}
func newBranchGuardFixture(t *testing.T, order ...int) (*Service, *branchGuardConnector, delivery.Release) {
	t.Helper()
	ctx := t.Context()
	st, err := jsonl.New(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	conn := &branchGuardConnector{fakeReleasePRConnector: &fakeReleasePRConnector{name: "gh", target: "org/repo", allowPush: true, mergeSHA: strings.Repeat("a", 40), prs: map[int]port.GitHubPRDetail{}}}
	s := NewService(st, nil).WithConnectors(map[string]port.ExternalConnector{"gh": conn})
	r := delivery.Release{ReleaseID: "REL-SCOPE", Version: "9.1", ReleaseBranch: testDedicatedBranch, BaseBranch: "main", Zone: zone.Secure, Title: "dedicated", TestSchedule: []delivery.TestMilestone{{MilestoneID: "qa", Title: "qa", Status: delivery.MilestonePassed}}, Deployment: delivery.DeploymentPlan{Connector: "gh", CandidateSHA: conn.mergeSHA, Environment: delivery.EnvStaging, RollbackRef: "v9"}}
	if _, err := s.PlanRelease(ctx, r); err != nil {
		t.Fatal(err)
	}
	c, err := s.OpenCase(ctx, "CASE-TEST", "late", zone.Secure, 45, 2)
	if err != nil {
		t.Fatal(err)
	}
	for _, n := range order {
		base := "main"
		if n == 2 {
			base = testDedicatedBranch
		}
		pr := caseflow.CasePullRequest{Number: n, Connector: "gh", Repo: conn.target, HeadBranch: "nerv/case-test", BaseBranch: base}
		b, _ := json.Marshal(pr)
		if _, err := st.AppendCase(ctx, c.ID, ledger.Event{Type: ledger.CasePRLinked, CaseID: c.ID, Zone: c.Zone, Data: b}); err != nil {
			t.Fatal(err)
		}
		conn.prs[n] = port.GitHubPRDetail{Number: n, BaseRef: base, HeadRef: pr.HeadBranch, HeadSHA: strings.Repeat("d", 40), State: "open"}
	}
	updated, err := s.UpdateReleasePlan(ctx, r.ReleaseID, ReleasePlanPatch{HasCases: true, IncludedCases: []string{c.ID}})
	if err != nil {
		t.Fatal(err)
	}
	return s, conn, updated
}

func TestLateReleaseAssignmentBlocksWrongBase(t *testing.T) {
	ctx := t.Context()
	s, conn, r := newBranchGuardFixture(t, 2, 1)
	cell := &fakeConflictSyncCellProvider{}
	s.cells = cell
	c, err := s.LoadCase(ctx, "CASE-TEST")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := s.caseBranch(ctx, c, "", "main"); err == nil {
		t.Fatal("request overrode release")
	}
	if _, err := s.ResolveCasePRConflict(ctx, c.ID); err == nil || !strings.Contains(err.Error(), "branch_mismatch") {
		t.Fatal(err)
	}
	creator := &fakePRConnector{}
	if _, err := s.deliverCasePR(ctx, c, archetype.Seat{}, "", "", port.Cell{}, testDedicatedBranch, "", creator, creator); err == nil {
		t.Fatal("unexpected push")
	}
	if cell.pushedBranch != "" {
		t.Fatal(cell.pushedBranch)
	}
	for _, n := range []int{0, 1} {
		_, err := s.MergeReleasePRs(ctx, r.ReleaseID, MergeReleasePRsRequest{PRNumber: n, OnConflictResolve: func(context.Context, string, delivery.ReleasePRStatus) ConflictResolvingPR {
			t.Fatal("unexpected conflict retry")
			return ConflictResolvingPR{}
		}})
		if err == nil || !strings.Contains(err.Error(), "branch_mismatch") || len(conn.mergedLog) != 0 {
			t.Fatal(err, conn.mergedLog)
		}
	}
	pr := conn.prs[1]
	pr.BaseRef = testDedicatedBranch
	conn.prs[1] = pr
	if got, err := s.caseBranch(ctx, c, "", ""); err != nil || got != testDedicatedBranch {
		t.Fatal(got, err)
	}
	c.TargetReleaseID = "missing"
	if _, err := s.caseBranch(ctx, c, "", ""); err == nil {
		t.Fatal("missing release fell back")
	}
}

func TestDedicatedCandidateRequiresPropagationInEitherOrder(t *testing.T) {
	for _, order := range [][]int{{1, 2}, {2, 1}} {
		ctx := t.Context()
		s, conn, r := newBranchGuardFixture(t, order...)
		conn.mergeSHA = strings.Repeat("c", 40) // branch advanced since planning
		for n, p := range conn.prs {
			p.State = "closed"
			p.Merged = true
			p.MergeSHA = conn.mergeSHA
			if n == 1 {
				p.MergeSHA = strings.Repeat("b", 40)
			}
			conn.prs[n] = p
		}
		if _, err := s.MergeReleasePRs(ctx, r.ReleaseID, MergeReleasePRsRequest{}); err == nil || !strings.Contains(err.Error(), "전파") {
			t.Fatal(err)
		}
		if _, err := s.DeployRelease(ctx, r.ReleaseID, r.Deployment.CandidateSHA); !errors.Is(err, delivery.ErrReleaseNotReady) {
			t.Fatal(err)
		}
		conn.included = true
		report := s.InspectReleasePRs(ctx, r)
		if !report.AllMerged || s.checkReleaseCandidate(ctx, r, report) == nil {
			t.Fatal("wrong candidate or coverage", report)
		}
		result, err := s.MergeReleasePRs(ctx, r.ReleaseID, MergeReleasePRsRequest{})
		if err != nil || !result.UpdatedSHA || result.CandidateSHA != conn.mergeSHA || len(conn.mergedLog) != 0 {
			t.Fatal(err, result)
		}
		if err := s.checkReleaseCandidate(ctx, result.Release, report); err != nil {
			t.Fatal(err)
		}
	}
}

func TestDedicatedRejectsStaleConflictAndAutoMerge(t *testing.T) {
	ctx := t.Context()
	s, conn, r := newBranchGuardFixture(t, 1)
	s.cells = &fakeConflictSyncCellProvider{}
	res := s.AutoMergeReleasePRs(ctx, r.ReleaseID, "", "operator")
	if len(res.SkippedPRs) != 1 || res.SkippedPRs[0].Reason != "branch_mismatch" || len(conn.mergedLog) != 0 {
		t.Fatalf("unexpected auto merge: %+v", res)
	}
	_, err := s.ResolveIncludedPRConflict(ctx, r.ReleaseID, delivery.ReleasePRStatus{CaseID: "CASE-TEST", Repo: conn.target, Number: 2})
	if err == nil || !strings.Contains(err.Error(), "변경") {
		t.Fatal(err)
	}
}

type failingReleaseCell struct{ *fakePRCellProvider }

func (*failingReleaseCell) EnsureRemoteReleaseBranch(context.Context, string, string, string, string) (string, error) {
	return "", errors.New("remote denied")
}

func TestDedicatedBranchPreparationFailure(t *testing.T) {
	ctx := t.Context()
	s, _, r := newBranchGuardFixture(t)
	r.ReleaseID = "REL-STALE"
	r.Deployment.CandidateSHA = strings.Repeat("e", 40)
	if _, err := s.PlanRelease(ctx, r); err == nil || !strings.Contains(err.Error(), "미포함") {
		t.Fatal(err)
	}
	cell := &failingReleaseCell{&fakePRCellProvider{slug: "org/repo"}}
	s.cells = cell
	s.WithConnectors(map[string]port.ExternalConnector{"gh": &fakePRConnector{name: "gh", target: cell.slug, autoPR: true, allowPush: true}})
	r.ReleaseID = "REL-FAILED"
	if _, err := s.PlanRelease(ctx, r); err == nil || !strings.Contains(err.Error(), "remote denied") {
		t.Fatal(err)
	}
	rels, err := s.ListReleases(ctx, zone.Secure)
	if err != nil || rels[r.ReleaseID].ReleaseID != "" {
		t.Fatal(err, rels)
	}
}
