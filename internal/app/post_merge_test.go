package app

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"

	"github.com/sayaya1090/nerv/internal/adapter/gitrepo"
	"github.com/sayaya1090/nerv/internal/core/archetype"
	"github.com/sayaya1090/nerv/internal/core/caseflow"
	"github.com/sayaya1090/nerv/internal/core/delivery"
	"github.com/sayaya1090/nerv/internal/core/ledger"
	"github.com/sayaya1090/nerv/internal/core/zone"
	"github.com/sayaya1090/nerv/internal/port"
)

func reviewFixture(sha string) (*postMergeCheck, []port.ArtifactRecord) {
	h := sha256Hex([]byte("quota"))
	r := &HubDocLineageReview{WorkspaceID: "ws", Zone: zone.Secure, CaseID: "CASE-TEST", Version: 1, SHA256: h, ResultSHA256: strings.Repeat("b", 64), UpstreamSHA256: map[string]string{"docs/contracts@v14": sha256Hex([]byte("parent"))}}
	p := &postMergeCheck{Reviews: []HubDocManifestEntry{{ArtifactURI: "docs/quota", LineageReview: r}}}
	old := port.ArtifactRecord{WorkspaceID: "ws", OriginZone: zone.Secure, ArtifactURI: "docs/quota", Version: 1, Stale: true, Canonical: true, Kind: "markdown_deliverable", Content: "quota", SHA256: h, ProducerSeat: "nerv-pr-sync", DerivedFrom: []string{"docs/contracts@v11"}}
	current := old
	current.Stale = false
	current.Version = 2
	current.DerivedFrom = []string{"docs/contracts@v14"}
	current.LineageReviewCommit = sha
	parent := old
	parent.ArtifactURI = "docs/contracts"
	parent.Content = "parent"
	parent.SHA256 = sha256Hex([]byte(parent.Content))
	parent.Version = 14
	parent.Stale = false
	return p, []port.ArtifactRecord{old, current, parent}
}

func TestPostMergeEvidence(t *testing.T) {
	sha := strings.Repeat("c", 40)
	p, records := reviewFixture(sha)
	if _, err := p.evidence(records, sha); err != nil {
		t.Fatal(err)
	}
	for _, change := range []func([]port.ArtifactRecord){
		func(a []port.ArtifactRecord) { a[0].Version = 0 },
		func(a []port.ArtifactRecord) { a[1].Stale = true },
		func(a []port.ArtifactRecord) { a[1].Content = "tampered" },
		func(a []port.ArtifactRecord) { a[1].ProducerSeat = "other" },
		func(a []port.ArtifactRecord) { a[1].WorkspaceID = "other" },
		func(a []port.ArtifactRecord) { a[1].OriginZone = zone.Open },
		func(a []port.ArtifactRecord) { a[1].LineageReviewCommit = "other" },
		func(a []port.ArtifactRecord) { a[1].DerivedFrom = []string{"docs/contracts@v11"} },
		func(a []port.ArtifactRecord) { a[2].Version++ },
	} {
		a := append([]port.ArtifactRecord(nil), records...)
		change(a)
		if _, err := p.evidence(a, sha); err == nil {
			t.Fatal("accepted invalid evidence")
		}
	}
}

type retryCreator struct {
	*fakePRConnector
	calls int
	guard *branchGuardConnector
}

func (x *retryCreator) GetPullRequestDetail(ctx context.Context, n int) (port.GitHubPRDetail, error) {
	return x.guard.GetPullRequestDetail(ctx, n)
}

func (x *retryCreator) CreatePullRequest(ctx context.Context, req port.CreatePRRequest) (port.CreatedPR, error) {
	x.calls++
	if x.calls == 1 {
		return port.CreatedPR{}, errors.New("HTTP 403")
	}
	return x.fakePRConnector.CreatePullRequest(ctx, req)
}

type postMergeCI struct {
	*branchGuardConnector
	run delivery.CIWorkflowCheck
}

func (*postMergeCI) RequiredWorkflows() []string { return []string{"stage.yml"} }
func (p *postMergeCI) FetchCommitCIStatus(context.Context, string, []string) ([]delivery.CIWorkflowCheck, error) {
	return []delivery.CIWorkflowCheck{p.run}, nil
}

func TestPostMergeRestart(t *testing.T) {
	t.Run("legacyHub", func(t *testing.T) { testPostMergeRestart(t, false) })
	t.Run("serviceCI", func(t *testing.T) { testPostMergeRestart(t, true) })
}
func testPostMergeRestart(t *testing.T, service bool) {
	ctx := t.Context()
	s, guard, r := newBranchGuardFixture(t)
	s.stateRoot = t.TempDir()
	c, err := s.LoadCase(ctx, "CASE-TEST")
	if err != nil {
		t.Fatal(err)
	}
	seat := archetype.Seat{SeatID: "dev", RepoID: "repo", Zone: zone.Secure}
	cp := &fakePRCellProvider{slug: "org/repo"}
	s.cells = cp
	conn := &retryCreator{guard: guard, fakePRConnector: &fakePRConnector{name: "gh", target: "org/repo", allowPush: true, autoPR: true}}
	wc := port.Cell{RepoBacked: true, RepoID: "repo", HeadSHA: strings.Repeat("c", 40)}
	check, recs := reviewFixture(guard.mergeSHA)
	todo := CaseStep{Phase: "post_merge", VerificationKind: "hub_lineage", StepID: "readback", Title: "PR 병합 후 운영 Hub 재조회", Status: CaseStepPending}
	proof := "stale=false"
	ci := &postMergeCI{branchGuardConnector: guard}
	if service {
		proof = "ci:stage"
		r.Policy = &delivery.ReleasePolicy{PostMergeVerifier: proof}
		r.TargetRepoID = "repo"
		r.TestSchedule = []delivery.TestMilestone{{StageID: "staging", MilestoneID: "stage", Workflow: "stage.yml", Mode: delivery.MilestoneModeCIAuto, Status: delivery.MilestonePending}}
		data, _ := json.Marshal(r)
		if _, err = s.store.AppendGlobal(ctx, c.Zone, ledger.Event{Zone: c.Zone, Type: ledger.ReleasePlanned, Data: data}); err != nil {
			t.Fatal(err)
		}
		check, err = s.planPostMerge(ctx, c, wc, true)
		if err != nil || check == nil {
			t.Fatal(check, err)
		}
		todo.Title = "병합 후 스테이징 확인"
		todo.VerificationKind = proof
	}
	if _, err := s.SaveCaseSteps(c.ID, c.Zone, []CaseStep{todo}); err != nil {
		t.Fatal(err)
	}
	if len(check.beforePR(s.ListCaseSteps(c.ID, c.Zone, c.Zone))) != 0 {
		t.Fatal("blocked by readback")
	}
	send := func() error {
		_, err := s.deliverCasePR(ctx, c, seat, "s", "case_solve", wc, testDedicatedBranch, "ok", conn, conn, check)
		return err
	}
	if err := send(); err == nil || !strings.Contains(err.Error(), "HTTP 403") {
		t.Fatal(err)
	}
	branch := cp.pushedBranch
	guard.prs[123] = port.GitHubPRDetail{Number: 123, HeadRepo: conn.target, HeadRef: branch, BaseRef: testDedicatedBranch, HeadSHA: wc.HeadSHA, State: "open"}
	if err := send(); err != nil {
		t.Fatal(err)
	}
	if err := send(); err != nil {
		t.Fatal(err)
	}
	if conn.calls != 2 || branch == "" || cp.pushedBranch != branch {
		t.Fatal("duplicate PR or new branch")
	}
	_, err = s.store.AppendCase(ctx, c.ID, hillMoveEvent(c, c.State, caseflow.CellRunning, 0, "dev", "s", "start"))
	if err != nil {
		t.Fatal(err)
	}
	res, err := s.completeAutonomousVerified(ctx, c, "dev", "s", 1, "edited", wc.HeadSHA, "url", "done")
	if err != nil || res.ResultingHillState != caseflow.Coordinating {
		t.Fatal(res, err)
	}
	root := s.stateRoot
	s = NewService(s.store, nil).WithRepositoryPorts(gitrepo.Local()).WithConnectors(map[string]port.ExternalConnector{"gh": ci})
	s.stateRoot = root
	s.artifacts = &stubMCPArtifactStore{recs: recs}
	visit := func() {
		if err := s.VisitConsultResumes(ctx, func(*caseflow.Case, int64) { t.Error("worker dispatched") }); err != nil {
			t.Error(err)
		}
	}
	visit()
	if res, err := s.SolveCaseAutonomously(ctx, AutonomousSolveRequest{CaseID: c.ID, OperatorResume: true}); err != nil || res.ResultingHillState != caseflow.Coordinating || res.PullRequestURL == "" {
		t.Fatal(res, err)
	}
	c, evs, err := s.LoadCaseWithEvents(ctx, c.ID)
	if err != nil || len(c.PullRequests) != 1 || s.CaseProgress(ctx, c, evs).State != "waiting" {
		t.Fatal(err, s.CaseProgress(ctx, c, evs))
	}
	patch := func(sha string) {
		b, _ := json.Marshal(caseflow.CasePullRequest{Number: 123, Repo: conn.target, Connector: "gh", MergeSHA: sha})
		_, err := s.store.AppendCase(ctx, c.ID, ledger.Event{Type: ledger.CasePRLinked, CaseID: c.ID, Zone: c.Zone, Data: b})
		if err != nil {
			t.Fatal(err)
		}
	}
	merged := delivery.ReleasePRStatus{CaseID: c.ID, Number: 123, Connector: "gh", Repo: conn.target, HeadBranch: branch, HeadSHA: wc.HeadSHA, BaseBranch: testDedicatedBranch, Merged: true, MergeSHA: strings.Repeat("d", 40)}
	s.recoverReadbackMerge(ctx, r.ReleaseID, merged)
	s.recoverReadbackMerge(ctx, r.ReleaseID, merged)
	visit()
	c, evs, err = s.LoadCaseWithEvents(ctx, c.ID)
	if err != nil || c.State != caseflow.Coordinating || s.CaseProgress(ctx, c, evs).State != "blocked" {
		t.Fatal("candidate drift", err)
	}
	if c.PullRequests[0].MergeSHA != merged.MergeSHA {
		t.Fatal("lost merge event")
	}
	patch(r.Deployment.CandidateSHA)
	s.artifacts = &stubMCPArtifactStore{recs: recs[:1]}
	if service {
		s.artifacts = nil
		ci.run = delivery.CIWorkflowCheck{Repo: conn.target, Workflow: "stage.yml", CommitSHA: merged.MergeSHA, Status: delivery.CIStatusPassed, RunID: "321", CompletedAt: "2026-12-29T01:02:03Z", RunURL: "https://example.org/run/321"}
	}
	visit()
	if pending, err := s.LoadCase(ctx, c.ID); err != nil || pending.State != caseflow.Coordinating {
		t.Fatal("missing sync proof", err)
	}
	if service {
		ci.run.CommitSHA = r.Deployment.CandidateSHA
		ci.run.Status = delivery.CIStatusFailed
		visit()
		if fresh, e := s.LoadCase(ctx, c.ID); e != nil || fresh.State != caseflow.Coordinating {
			t.Fatal("failed CI accepted", e)
		}
		ci.run.Status = delivery.CIStatusPassed
	} else {
		s.artifacts = &stubMCPArtifactStore{recs: recs}
	}
	held, events, err := s.LoadCaseWithEvents(ctx, c.ID)
	if err != nil {
		t.Fatal(err)
	}
	copyCase := *held
	copyCase.Decisions = map[string]caseflow.DecisionItem{"protected": {Kind: caseflow.KindProtectedPaths}}
	s.finishPostMerge(ctx, &copyCase, events, pendingPostMerge(events))
	if fresh, e := s.LoadCase(ctx, c.ID); e != nil || fresh.State != caseflow.Coordinating {
		t.Fatal("approval bypass", e)
	}
	var wg sync.WaitGroup
	wg.Add(1)
	go func() {
		defer wg.Done()
		_, _ = s.SolveCaseAutonomously(ctx, AutonomousSolveRequest{CaseID: c.ID, OperatorResume: true})
	}()
	for range 4 {
		wg.Add(1)
		go func() { defer wg.Done(); visit() }()
	}
	wg.Wait()
	visit()
	c, evs, err = s.LoadCaseWithEvents(ctx, c.ID)
	if err != nil || c.State != caseflow.Verified {
		t.Fatal(err, c.State, s.CaseProgress(ctx, c, evs))
	}
	if rows := s.ListCaseSteps(c.ID, c.Zone, c.Zone); len(rows) != 1 || rows[0].Status != CaseStepDone || !strings.Contains(rows[0].Detail, proof) {
		t.Fatal(rows)
	}
	n := 0
	for _, e := range evs {
		var move hillMovedPayload
		if e.Type == ledger.HillMoved && json.Unmarshal(e.Data, &move) == nil && move.To == caseflow.Verified && strings.Contains(string(e.Data), proof) {
			n++
		}
	}
	if n != 1 || pendingPostMerge(evs) != nil {
		t.Fatal(n)
	}
}

func TestPostMergePhase(t *testing.T) {
	p, _ := reviewFixture("sha")
	todo := CaseStep{Phase: "post_merge", VerificationKind: "hub_lineage", Title: "병합 후 운영 Hub 재조회", Status: CaseStepPending}
	for _, title := range []string{"병합 후 운영 Hub 재조회 및 보안 승인", "독립 QA 검증", "로컬 테스트", "구현 미완료"} {
		if p.deferred(CaseStep{Phase: "post_merge", VerificationKind: "hub_lineage", Title: title, Status: CaseStepPending}) {
			t.Fatal(title)
		}
	}
	if local := p.beforePR([]CaseStep{{Status: CaseStepInProgress, Todos: []CaseStep{todo, {Title: "local", Status: CaseStepFailed}}}}); len(local[0].Todos) != 1 || unfinishedTodoReason(local[0].Todos) == "" {
		t.Fatal(local)
	}
	todo.Status = CaseStepFailed
	if p.deferred(todo) {
		t.Fatal("failed todo bypass")
	}
}

type readbackJudge struct{ calls int }

func (j *readbackJudge) Judge(_ context.Context, instruction string, _ any) (port.Judgment, error) {
	j.calls++
	if strings.Contains(instruction, "Reassess pre-merge") {
		return port.Judgment{Verdict: "complete"}, nil
	}
	return port.Judgment{Verdict: "incomplete", IDs: []string{"hub_lineage"}, Reason: "병합 후 운영 Hub 재조회 증빙 필요"}, nil
}
func TestPostMergeJudgeOnly(t *testing.T) {
	p, _ := reviewFixture("")
	p.Kind = "hub_lineage"
	for _, wf := range []completionWorkflowContext{{AutoPREnabled: true, PostMerge: p}, {AutoPREnabled: true}, {PostMerge: p}} {
		j := &readbackJudge{}
		v, err := evaluateCompletion(t.Context(), j, "goal", "request", "tested", nil, true, wf)
		allow := wf.AutoPREnabled && wf.PostMerge != nil
		if err != nil || (v.Verdict == "complete") != allow || (j.calls == 2) != allow {
			t.Fatal(v, j.calls, err)
		}
	}
}
func TestPostMergeCommittedManifest(t *testing.T) {
	dir := t.TempDir()
	runGitOrFail(t, dir, "init")
	p, _ := reviewFixture("")
	p.Reviews[0].Path = "docs/quota.md"
	p.Reviews[0].DerivedFrom = []string{"docs/contracts"}
	raw, _ := json.Marshal(HubDocManifest{Version: 1, Entries: p.Reviews})
	if err := os.Mkdir(filepath.Join(dir, "docs"), 0700); err != nil {
		t.Fatal(err)
	}
	for file, body := range map[string][]byte{hubDocManifestRelPath: raw, "docs/quota.md": []byte("quota")} {
		if err := os.WriteFile(filepath.Join(dir, file), body, 0600); err != nil {
			t.Fatal(err)
		}
	}
	runGitOrFail(t, dir, "add", "docs")
	runGitOrFail(t, dir, "-c", "user.name=test", "-c", "user.email=test@example.org", "commit", "-m", "review")
	cell := port.Cell{RepoID: "repo", RepoBacked: true, Path: dir, HeadSHA: runGitOrFail(t, dir, "rev-parse", "HEAD")}
	c := &caseflow.Case{ID: "CASE-TEST", Zone: zone.Secure, WorkspaceID: "ws"}
	rel := delivery.Release{Zone: c.Zone, WorkspaceID: c.WorkspaceID, TargetRepoID: "repo", Policy: &delivery.ReleasePolicy{PostMergeVerifier: "hub_lineage"}}
	if check, err := resolvePostMerge(t.Context(), gitrepo.Reader{}, c, cell, rel); err != nil || check == nil {
		t.Fatal(check, err)
	}
	c.WorkspaceID = "wrong"
	if _, err := resolvePostMerge(t.Context(), gitrepo.Reader{}, c, cell, rel); err == nil {
		t.Fatal("accepted another workspace")
	}
	if check, err := resolvePostMerge(t.Context(), gitrepo.Reader{}, c, cell, delivery.Release{}); err != nil || check != nil {
		t.Fatal(check, err)
	}
}

func TestPostMergePolicyAndTodoScope(t *testing.T) {
	const kind = "ci:smoke"
	stage := delivery.Project{ProjectID: "stage", RepoID: "orders", Zone: zone.Secure, WorkspaceID: "shop",
		Policy:     &delivery.ReleasePolicy{PostMergeVerifier: kind},
		Milestones: []delivery.ProjectMilestoneSpec{{MilestoneID: "smoke", Mode: delivery.MilestoneModeCIAuto, Workflow: "smoke.yml"}}}
	r := delivery.Release{ProjectID: "stage", TargetRepoID: "orders", Zone: zone.Secure, WorkspaceID: "shop", TestSchedule: []delivery.TestMilestone{{StageID: "stage", MilestoneID: "smoke", Mode: delivery.MilestoneModeCIAuto, Workflow: "smoke.yml", Status: delivery.MilestonePending}}}
	s := NewService(nil, nil)
	s.projects = map[string]delivery.Project{"stage": stage}
	if err := s.pinReleasePolicy(&r); err != nil {
		t.Fatal(err)
	}
	stage.Policy.PostMergeVerifier = "hub_lineage"
	if r.Policy.PostMergeVerifier != kind {
		t.Fatal("changed project rewrote a pinned release")
	}
	if err := s.pinReleasePolicy(&r); err == nil {
		t.Fatal("accepted caller override")
	}
	stage.Policy.PostMergeVerifier = "ci:missing"
	if err := bindStagePolicy(stage, r.TestSchedule); err == nil {
		t.Fatal("unregistered workflow")
	}
	check, err := ciPostMergeCheck(r)
	if err != nil {
		t.Fatal(err)
	}
	todo := CaseStep{StepID: "read", Title: "병합 후 스테이징 확인", Status: CaseStepPending, Phase: "post_merge", VerificationKind: kind}
	if !check.deferred(todo) {
		t.Fatal("registered check blocked")
	}
	for _, mutate := range []func(*CaseStep){
		func(t *CaseStep) { t.Phase = "pre_merge" }, func(t *CaseStep) { t.VerificationKind = "ci:other" },
		func(t *CaseStep) { t.AssignedSeat = "QA" }, func(t *CaseStep) { t.Completion = "go-test" },
		func(t *CaseStep) { t.Status = CaseStepFailed }, func(t *CaseStep) { t.Title = "병합 후 보안 승인" },
	} {
		bad := todo
		mutate(&bad)
		if check.deferred(bad) {
			t.Fatal(bad)
		}
	}
	hub, _ := reviewFixture("")
	titleOnly := CaseStep{Title: "병합 후 운영 Hub 재조회", Status: CaseStepPending}
	if hub.deferred(titleOnly) {
		t.Fatal("title deferred a required todo")
	}
	hub.Todos = []CaseStep{titleOnly}
	if !hub.tracked(titleOnly) {
		t.Fatal("lost legacy obligation")
	}
}

func TestPostMergeTodoRoundTrip(t *testing.T) {
	s := NewService(nil, nil)
	s.stateRoot = t.TempDir()
	c := &caseflow.Case{ID: "CASE-POST", Zone: zone.Secure}
	g := peerGroup{svc: s, c: c, step: "case_solve"}
	todo := mcpTodo{Title: "verify staging", Phase: "post_merge", VerificationKind: "ci:stage", Status: "pending"}
	edit := func(item mcpTodo) error {
		list, err := g.manageTodos("list_todos", nil)
		if err != nil {
			return err
		}
		raw, _ := json.Marshal(map[string]any{"revision": list.(map[string]any)["revision"], "items": []mcpTodo{item}})
		_, err = g.manageTodos("update_todos", raw)
		return err
	}
	if err := edit(todo); err != nil {
		t.Fatal(err)
	}
	rows := s.ListCaseSteps(c.ID, c.Zone, c.Zone)
	if len(rows) != 1 || rows[0].Phase != todo.Phase || rows[0].VerificationKind != todo.VerificationKind {
		t.Fatal(rows)
	}
	todo.ID = rows[0].StepID
	todo.Status = "done"
	if err := edit(todo); err == nil {
		t.Fatal("accepted agent attestation")
	}
}

func TestPostMergeManifestIsolation(t *testing.T) {
	dir := t.TempDir()
	runGitOrFail(t, dir, "init")
	if err := os.Mkdir(filepath.Join(dir, "docs"), 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, hubDocManifestRelPath), []byte("malformed"), 0600); err != nil {
		t.Fatal(err)
	}
	runGitOrFail(t, dir, "add", "docs")
	runGitOrFail(t, dir, "-c", "user.name=test", "-c", "user.email=test@example.org", "commit", "-m", "unrelated manifest")
	cell := port.Cell{RepoID: "repo", RepoBacked: true, Path: dir, HeadSHA: runGitOrFail(t, dir, "rev-parse", "HEAD")}
	c := &caseflow.Case{ID: "case"}
	r := delivery.Release{TargetRepoID: "repo", Policy: &delivery.ReleasePolicy{PostMergeVerifier: "ci:stage"}, TestSchedule: []delivery.TestMilestone{{MilestoneID: "stage", StageID: "staging", Workflow: "test.yml", Mode: delivery.MilestoneModeCIAuto}}}
	if check, err := resolvePostMerge(t.Context(), gitrepo.Reader{}, c, cell, r); err != nil || check == nil {
		t.Fatal(check, err)
	}
	r.Policy.PostMergeVerifier = "hub_lineage"
	if _, err := resolvePostMerge(t.Context(), gitrepo.Reader{}, c, cell, r); err == nil {
		t.Fatal("malformed target accepted")
	}
	unrelated := []byte(`{"entries":[{"path":"../bad","lineage_review":{"case_id":"other"}}]}`)
	if _, err := parseCaseHubManifest(unrelated, c.ID); err != nil {
		t.Fatal(err)
	}
	if _, err := parseHubDocManifest(unrelated); err == nil {
		t.Fatal("weakened full sync validation")
	}
}
