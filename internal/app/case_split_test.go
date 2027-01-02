package app

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
	"testing"

	"github.com/sayaya1090/nerv/internal/adapter/gitrepo"
	"github.com/sayaya1090/nerv/internal/core/caseflow"
	"github.com/sayaya1090/nerv/internal/core/delivery"
	"github.com/sayaya1090/nerv/internal/core/workspace"
	"github.com/sayaya1090/nerv/internal/port"
)

func splitFixture(t *testing.T) (*Service, *peerGroup, *caseflow.Case, *caseflow.CaseSplit) {
	t.Helper()
	s, g, c := newTestPeerGroup(t, nil)
	var steps []CaseStep
	for i, name := range []string{"설정 조회", "격리", "CI", "독립 QA", "교체", "롤백", "GitHub 이관"} {
		steps = append(steps, CaseStep{StepID: "todo_" + string(rune('a'+i)), Title: name, Status: CaseStepPending})
	}
	if _, e := s.SaveCaseSteps(c.ID, c.Zone, steps); e != nil {
		t.Fatal(e)
	}
	v, e := g.tool(t.Context(), "nerv_propose_case_split", json.RawMessage("{}"))
	if e != nil {
		t.Fatal(e)
	}
	x := v.(*caseflow.CaseSplit)
	if len(x.Original) != 7 {
		t.Fatal(x)
	}
	x.Reason = "독립 PR"
	x.Parts = []caseflow.SplitPart{
		{CaseID: c.ID, Goal: "#1433", Criteria: x.Original[:6], Seat: c.AssignedSeat, Reuse: "동일 기준만"},
		{Goal: "#1486", Criteria: x.Original[6:], Seat: c.AssignedSeat, DependsOn: []string{c.ID}, Reuse: "재검증"},
	}
	return s, g, c, x
}
func sendSplit(t *testing.T, g *peerGroup, x *caseflow.CaseSplit) caseflow.DecisionItem {
	t.Helper()
	raw, _ := json.Marshal(x)
	v, e := g.tool(t.Context(), "nerv_propose_case_split", raw)
	if e != nil {
		t.Fatal(e)
	}
	return v.(caseflow.DecisionItem)
}
func TestCaseSplitLifecycle(t *testing.T) {
	s, g, c, x := splitFixture(t)
	ctx := t.Context()
	d := sendSplit(t, g, x)
	current, e := s.LoadCase(ctx, c.ID)
	if e != nil || current.Split != nil || current.Decisions[d.DecisionID].Split == nil {
		t.Fatal(e, current)
	}
	if e = s.ResolveDecision(ctx, c.ID, d.DecisionID, "approve_split"); e == nil {
		t.Fatal("unauthenticated approval")
	}
	edited := d.Split.Clone()
	edited.Parts[1].Reuse = "후속에서 새로 검증"
	approve := func() error {
		return s.ResolveDecisionVerifiedWithOverride(ctx, c.ID, d.DecisionID, "approve_split", "", "operator", &CaseProposalOverride{Split: edited})
	}
	if e = approve(); e != nil {
		t.Fatal(e)
	}
	if e = approve(); e != nil {
		t.Fatal(e)
	}
	if e = s.ResolveDecisionVerifiedWithOverride(ctx, c.ID, d.DecisionID, "approve_split", "", "operator", nil); !errors.Is(e, ErrSplitChanged) {
		t.Fatal("different retry", e)
	}
	fresh := NewService(s.store, nil)
	parent, e := fresh.LoadCase(ctx, c.ID)
	if e != nil || parent.Split == nil || parent.Split.Approver != "operator" || parent.Split.SyncPending != "" || parent.Split.Version == parent.Split.ApprovedVersion || parent.ProtectedPathsAllowed() {
		t.Fatal(parent, e)
	}
	child, e := fresh.LoadCase(ctx, edited.Parts[1].CaseID)
	if e != nil || child.SplitPart() == nil || child.SplitPart().Reuse != edited.Parts[1].Reuse || child.ProtectedPathsAllowed() || child.AssignedSession == parent.AssignedSession && child.AssignedSession != "" {
		t.Fatal(child, e)
	}
	if s.CheckDependencies(ctx, child.ID) == nil {
		t.Fatal("dependency not enforced")
	}
	rows := s.ListCaseSteps(c.ID, c.Zone, c.Zone)
	if len(rows) != 6 || s.checkSplitCompletion(ctx, parent) == nil {
		t.Fatal(rows)
	}
	for i := range rows {
		rows[i].Status = CaseStepDone
	}
	if _, e = s.SaveCaseSteps(c.ID, c.Zone, rows); e != nil {
		t.Fatal(e)
	}
	if e = s.checkSplitCompletion(ctx, parent); e != nil {
		t.Fatal(e)
	}
	parent.State = caseflow.Verified
	if !strings.Contains(splitInstructions(parent), "독립 QA") || strings.Contains(splitInstructions(parent), "GitHub 이관") {
		t.Fatal(splitInstructions(parent))
	}
	if len(s.SplitProgress(ctx, parent).Remaining) == 0 {
		t.Fatal("premature overall completion")
	}
	ids, _ := s.store.ListCases(ctx)
	if len(ids) != 2 {
		t.Fatal(ids)
	}
}
func TestCaseSplitGuard(t *testing.T) {
	s, g, c, x := splitFixture(t)
	ctx := t.Context()
	bad := x.Clone()
	bad.Parts[0].Criteria = bad.Parts[0].Criteria[1:]
	if validatePartition(bad) == nil {
		t.Fatal("missing criterion")
	}
	bad = x.Clone()
	bad.Parts[1].DependsOn = []string{c.ID}
	bad.Parts[1].CaseID = "CASE-X"
	bad.Parts[1].Create = true
	bad.Parts[0].DependsOn = []string{"CASE-X"}
	if e := s.validateSplit(ctx, c, bad); e == nil || !strings.Contains(e.Error(), "cyclic") {
		t.Fatal(e)
	}
	d := sendSplit(t, g, x)
	rows := s.ListCaseSteps(c.ID, c.Zone, c.Zone)
	rows[0].Title = "changed"
	if _, e := s.SaveCaseSteps(c.ID, c.Zone, rows); e != nil {
		t.Fatal(e)
	}
	if e := s.commitSplitPlan(c, d.Split.PlanVersion, func() error { t.Fatal("stale plan committed"); return nil }); !errors.Is(e, ErrSplitChanged) {
		t.Fatal(e)
	}
	if e := s.ResolveDecisionVerifiedWithOverride(ctx, c.ID, d.DecisionID, "approve_split", "", "operator", nil); !errors.Is(e, ErrSplitChanged) {
		t.Fatal(e)
	}
	if e := s.ResolveDecisionVerifiedWithOverride(ctx, c.ID, d.DecisionID, "reject_split", "", "operator", nil); e != nil {
		t.Fatal(e)
	}
	p, e := s.LoadCase(ctx, c.ID)
	if e != nil || p.Split != nil || !p.Decisions[d.DecisionID].Resolved || p.State != c.State {
		t.Fatal(p, e)
	}
}

type splitGitHub struct {
	fakeGitHubOpsConnector
	source, child    port.ExternalIssueEnvelope
	creates, updates int
}

func (f *splitGitHub) FetchIssueByRef(_ context.Context, ref string) (port.ExternalIssueEnvelope, bool, error) {
	if ref == f.source.ExternalRef {
		return f.source, true, nil
	}
	return f.child, ref == f.child.ExternalRef, nil
}
func (f *splitGitHub) CreateIssue(_ context.Context, r port.GitHubIssueCreateRequest) (port.GitHubIssueResult, error) {
	f.creates++
	f.child = port.ExternalIssueEnvelope{Title: r.Title, Body: r.Body, URL: "https://github.com/a/nerv/issues/1486", ExternalRef: "github:a/nerv#1486", State: "open"}
	return port.GitHubIssueResult{}, errors.New("lost response")
}
func (f *splitGitHub) UpdateIssue(_ context.Context, n int, r port.GitHubIssueUpdateRequest) (port.GitHubIssueResult, error) {
	if n != 1433 || r.Body == nil {
		return port.GitHubIssueResult{}, errors.New("wrong issue")
	}
	f.updates++
	f.source.Body = *r.Body
	return port.GitHubIssueResult{Number: n}, nil
}
func TestCaseSplitGitHubRestart(t *testing.T) {
	ctx := t.Context()
	s, g, c, x := splitFixture(t)
	gh := &splitGitHub{fakeGitHubOpsConnector: fakeGitHubOpsConnector{name: "gh", target: "a/nerv", z: c.Zone, allowPush: true},
		source: port.ExternalIssueEnvelope{Title: "github", Body: "- [ ] 설정 조회\n- [ ] GitHub 이관", URL: "https://github.com/a/nerv/issues/1433", ExternalRef: "github:a/nerv#1433", State: "open"}}
	ws, _ := s.Workspace(c.WorkspaceID)
	ws.Connectors = []string{"gh"}
	root := t.TempDir()
	configure := func(s *Service) {
		s.WithWorkspaces(map[string]workspace.Workspace{ws.ID: ws})
		s.WithConnectors(map[string]port.ExternalConnector{"gh": gh})
		s.stateRoot = root
	}
	steps := s.ListCaseSteps(c.ID, c.Zone, c.Zone)
	configure(s)
	if _, e := s.SaveCaseSteps(c.ID, c.Zone, steps); e != nil {
		t.Fatal(e)
	}
	if _, e := s.ingestExternalItems(ctx, "gh", c.Zone, []port.ExternalIssueEnvelope{gh.source}, nil, false); e != nil {
		t.Fatal(e)
	}
	issues, e := s.ListIssues(ctx, c.Zone)
	if e != nil || len(issues) != 1 {
		t.Fatal(issues, e)
	}
	for _, iss := range issues {
		iss.ActiveCaseID = c.ID
		iss.WorkspaceID = c.WorkspaceID
		iss.Body = "- [ ] 설정 조회"
		if e = s.UpdateIssue(ctx, iss); e != nil {
			t.Fatal(e)
		}
	}
	if !strings.Contains(s.formatLinkedCaseIssueContext(ctx, c, c.Zone), "GitHub 이관") {
		t.Fatal("tracker edit removed criterion")
	}
	baseline, e := s.splitBaseline(ctx, c)
	if e != nil {
		t.Fatal(e)
	}
	x.Version = baseline.Version
	d := sendSplit(t, g, x)
	assertBlocked := func(s *Service, id string, awaitingApproval bool) {
		t.Helper()
		p, e := s.LoadCase(ctx, id)
		if e != nil {
			t.Fatal(e)
		}
		if !awaitingApproval && (p.Split == nil || p.Split.SyncPending == "") {
			t.Fatalf("%s: missing pending approval record", id)
		}
		for _, resume := range []bool{false, true} {
			_, e = s.SolveCaseAutonomously(ctx, AutonomousSolveRequest{CaseID: p.ID, SeatID: p.AssignedSeat, OperatorResume: resume})
			if !errors.Is(e, ErrDependenciesPending) {
				t.Fatalf("%s: start gate (resume=%t): %v", id, resume, e)
			}
		}
		cells := &fakePRCellProvider{slug: "a/nerv"}
		remote := &fakePRConnector{name: "gh", target: "a/nerv", autoPR: true, allowPush: true, token: "fixture"}
		s.cells = cells
		s.repository = gitrepo.Local()
		seat := g.owner
		seat.RepoID = "nerv"
		cell := port.Cell{RepoBacked: true, RepoID: seat.RepoID, HeadSHA: strings.Repeat("c", 40)}
		wf := completionWorkflowContext{AutoPREnabled: true, branch: "main", turn: completionTurn{seat.SeatID, p.AssignedSession, "case_solve", cell}}
		target, _, _, e := s.assessForDelivery(ctx, p, seat, remote, p.Goal, "verified", nil, true, wf, &port.RunOutput{})
		if target != nil || e == nil || (awaitingApproval && !isPublicationBlock(e)) || (!awaitingApproval && !strings.Contains(e.Error(), "동기화 미완료")) {
			t.Fatalf("%s: autonomous publication gate: %v", id, e)
		}
		_, e = s.deliverCasePR(ctx, p, seat, p.AssignedSession, "case_solve", cell, "main", "verified", remote, remote)
		if e == nil || (awaitingApproval && !errors.Is(e, ErrSplitChanged)) || (!awaitingApproval && !strings.Contains(e.Error(), "동기화 미완료")) {
			t.Fatalf("%s: direct publication gate: %v", id, e)
		}
		if cells.pushedSHA != "" || remote.lastReq.HeadBranch != "" {
			t.Fatalf("%s: premature push or PR", id)
		}
	}
	assertBlocked(s, c.ID, true)
	if gh.creates+gh.updates != 0 {
		t.Fatal("premature write")
	}
	e = s.ResolveDecisionVerifiedWithOverride(ctx, c.ID, d.DecisionID, "approve_split", "", "operator", nil)
	if !errors.Is(e, ErrSplitSyncPending) || gh.creates != 1 {
		t.Fatal(e, gh.creates)
	}
	assertBlocked(s, c.ID, false)
	assertBlocked(s, d.Split.Parts[1].CaseID, false)
	fresh := NewService(s.store, nil)
	configure(fresh)
	fresh.ResumeCaseSplits(ctx)
	pending, e := fresh.LoadCase(ctx, c.ID)
	if e != nil || pending.Split.SyncPending == "" || gh.creates != 1 {
		t.Fatal(pending, e)
	}
	assertBlocked(fresh, c.ID, false)
	assertBlocked(fresh, d.Split.Parts[1].CaseID, false)
	if _, e = fresh.ingestExternalItems(ctx, "gh", c.Zone, []port.ExternalIssueEnvelope{gh.child}, nil, false); e != nil {
		t.Fatal(e)
	}
	if proposed, e := fresh.ProposeCasesForUnlinkedIssues(ctx); e != nil || len(proposed) != 0 {
		t.Fatal(proposed, e)
	}
	fresh.ResumeCaseSplits(ctx)
	if e = fresh.ResolveDecisionVerifiedWithOverride(ctx, c.ID, d.DecisionID, "approve_split", "", "operator", nil); e != nil {
		t.Fatal(e)
	}
	done, e := fresh.LoadCase(ctx, c.ID)
	if e != nil || done.Split.SyncPending != "" || gh.creates != 1 || gh.updates != 1 || !strings.Contains(gh.source.Body, gh.child.URL) {
		t.Fatal(done, e, gh)
	}
}

func TestCaseSplitSelectiveEvidence(t *testing.T) {
	s, g, c, x := splitFixture(t)
	ctx := t.Context()
	s.cells = &evidenceCells{revision: "same"}
	g.step = "case_solve"
	g.cell = port.Cell{RepoID: "nerv", Path: t.TempDir()}
	turn := completionTurn{g.owner.SeatID, g.session, g.step, g.cell}
	for _, id := range []string{"todo_a", "todo_g", ""} {
		raw, _ := json.Marshal(map[string]string{"key": "proof-" + id, "todo_id": id, "report": "verified"})
		if _, e := g.submitResult(ctx, raw); e != nil {
			t.Fatal(e)
		}
	}
	d := sendSplit(t, g, x)
	if e := s.ResolveDecisionVerifiedWithOverride(ctx, c.ID, d.DecisionID, "approve_split", "", "operator", nil); e != nil {
		t.Fatal(e)
	}
	parent, ev, e := s.LoadCaseWithEvents(ctx, c.ID)
	if e != nil {
		t.Fatal(e)
	}
	h := s.completionHistory(ctx, parent, turn, ev)
	if len(h.Evidence) != 3 || h.Evidence[0].Recheck != "" || h.Evidence[1].Recheck != "criterion" || h.Evidence[2].Recheck != "scope" {
		t.Fatalf("%+v", h)
	}
	s.cells = &evidenceCells{revision: "new"}
	if s.completionHistory(ctx, parent, turn, ev).Evidence[0].Recheck != "revision" {
		t.Fatal("stale tree")
	}
}
func TestCaseSplitReleasePrerequisites(t *testing.T) {
	s, g, c, x := splitFixture(t)
	ctx := t.Context()
	dep, e := s.OpenCaseWithOptions(ctx, OpenCaseOptions{ID: "CASE-NERV-1432", Goal: "service contract", Zone: c.Zone, AssignedSeat: c.AssignedSeat, WorkspaceID: c.WorkspaceID, MaxMinutes: 30, MaxCostUSD: 2})
	if e != nil {
		t.Fatal(e)
	}
	rel := delivery.Release{ReleaseID: "REL-NEXT", WorkspaceID: c.WorkspaceID, Zone: c.Zone, Title: "next", Version: "v0.11.0", State: delivery.ReleaseTesting, ReleaseDate: "2027-02-01", TestSchedule: []delivery.TestMilestone{{MilestoneID: "smoke", Title: "smoke", Status: delivery.MilestonePending}}, Deployment: delivery.DeploymentPlan{Environment: "staging", RollbackRef: "v0.10.0"}}
	if _, e = s.PlanRelease(ctx, rel); e != nil {
		t.Fatal(e)
	}
	x.Parts[1].ReleaseID = rel.ReleaseID
	x.Parts[1].DependsOn = append(x.Parts[1].DependsOn, dep.ID)
	d := sendSplit(t, g, x)
	if e = s.ResolveDecisionVerifiedWithOverride(ctx, c.ID, d.DecisionID, "approve_split", "", "operator", nil); e != nil {
		t.Fatal(e)
	}
	child, e := s.LoadCase(ctx, d.Split.Parts[1].CaseID)
	if e != nil || child.TargetReleaseID != rel.ReleaseID || s.DependencyRemaining(ctx, child) != 2 || s.CheckDependencies(ctx, c.ID) != nil {
		t.Fatal(child, e)
	}
	graph, e := s.Dependencies(ctx, c.Zone, c.WorkspaceID, child.ID, nil, nil)
	if e != nil {
		t.Fatal(e)
	}
	if _, e = s.Dependencies(ctx, c.Zone, c.WorkspaceID, child.ID, nil, &DependencyEdit{Revision: graph.Revision, Prerequisites: []string{}}); e == nil {
		t.Fatal("required dependency removed")
	}
	rels, e := s.ListReleases(ctx, c.Zone)
	if e != nil {
		t.Fatal(e)
	}
	report := s.InspectReleasePRs(ctx, rels[rel.ReleaseID])
	if report == nil || len(report.ScopeBlockers) == 0 {
		t.Fatal(report)
	}
}

func TestCaseSplitPreservesRunnerAndExistingTarget(t *testing.T) {
	ctx := t.Context()
	s, g, c, x := splitFixture(t)
	child, e := s.OpenCaseWithOptions(ctx, OpenCaseOptions{ID: "CASE-NERV-1486", Goal: "existing", Zone: c.Zone, AssignedSeat: c.AssignedSeat, WorkspaceID: c.WorkspaceID, MaxMinutes: 30, MaxCostUSD: 2})
	if e != nil {
		t.Fatal(e)
	}
	if _, e = s.SaveCaseSteps(child.ID, c.Zone, []CaseStep{{StepID: "prev", Title: "existing requirement", Status: CaseStepPending}}); e != nil {
		t.Fatal(e)
	}
	plan := s.ListCaseSteps(c.ID, c.Zone, c.Zone)
	plan[6].Completion = "go-test"
	if _, e = s.SaveCaseSteps(c.ID, c.Zone, plan); e != nil {
		t.Fatal(e)
	}
	v, e := s.splitBaseline(ctx, c)
	if e != nil {
		t.Fatal(e)
	}
	x.Version = v.Version
	x.Parts[1].CaseID = child.ID
	x.Parts[1].DependsOn = nil
	d := sendSplit(t, g, x)
	if e = s.ResolveDecisionVerifiedWithOverride(ctx, c.ID, d.DecisionID, "approve_split", "", "operator", nil); e != nil {
		t.Fatal(e)
	}
	rows := s.ListCaseSteps(child.ID, c.Zone, c.Zone)
	if len(rows) != 2 || rows[0].StepID != "prev" || rows[1].Completion != "go-test" {
		t.Fatal(rows)
	}
	rows[1].Status = CaseStepDone
	if _, e = s.SaveCaseSteps(child.ID, c.Zone, rows); e == nil {
		t.Fatal("runner bypass")
	}
	rows[1].Completion = ""
	if _, e = s.SaveCaseSteps(child.ID, c.Zone, rows); e != nil {
		t.Fatal(e)
	}
	child, e = s.LoadCase(ctx, child.ID)
	if e != nil || s.checkSplitCompletion(ctx, child) == nil {
		t.Fatal("weakened check")
	}
}

func TestCaseSplitMockPublication(t *testing.T) {
	s, g, c, x := splitFixture(t)
	ctx := t.Context()
	cells := &fakePRCellProvider{slug: "a/nerv"}
	remote := &fakePRConnector{name: "gh", target: "a/nerv", autoPR: true, allowPush: true, token: "fixture"}
	s.repository = gitrepo.Local()
	s.cells = cells
	g.owner.RepoID = "nerv"
	publish := func(bound *caseflow.Case) error {
		_, e := s.deliverCasePR(ctx, bound, g.owner, g.session, "case_solve", port.Cell{RepoBacked: true, RepoID: "nerv", HeadSHA: strings.Repeat("c", 40)}, "main", "verified", remote, remote)
		return e
	}
	d := sendSplit(t, g, x)
	if e := publish(c); !errors.Is(e, ErrSplitChanged) {
		t.Fatal(e)
	}
	if e := s.ResolveDecisionVerifiedWithOverride(ctx, c.ID, d.DecisionID, "approve_split", "", "operator", nil); e != nil {
		t.Fatal(e)
	}
	if e := publish(c); !errors.Is(e, ErrSplitChanged) {
		t.Fatal("stale turn", e)
	}
	approved, e := s.LoadCase(ctx, c.ID)
	if e != nil {
		t.Fatal(e)
	}
	if e = publish(approved); e == nil || !strings.Contains(e.Error(), "미검증") || cells.pushedSHA != "" {
		t.Fatal("premature PR", e)
	}
	rows := s.ListCaseSteps(c.ID, c.Zone, c.Zone)
	if len(rows) != 6 {
		t.Fatal(rows)
	}
	for i := range rows {
		rows[i].Status = CaseStepDone
	}
	if _, e = s.SaveCaseSteps(c.ID, c.Zone, rows); e != nil {
		t.Fatal(e)
	}
	if e = publish(approved); e != nil {
		t.Fatal(e)
	}
	if remote.lastReq.HeadBranch == "" || cells.pushedSHA == "" {
		t.Fatal("missing publication")
	}
	parent, e := s.LoadCase(ctx, c.ID)
	if e != nil {
		t.Fatal(e)
	}
	progress := s.SplitProgress(ctx, parent)
	if len(progress.Parts[0].PRURLs) != 1 || progress.Parts[1].Completed {
		t.Fatal(progress)
	}
}
