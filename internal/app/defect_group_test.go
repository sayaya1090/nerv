package app

import (
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/sayaya1090/nerv/internal/adapter/cell"
	"github.com/sayaya1090/nerv/internal/adapter/gitrepo"
	"github.com/sayaya1090/nerv/internal/core/archetype"
	"github.com/sayaya1090/nerv/internal/core/caseflow"
	"github.com/sayaya1090/nerv/internal/core/ledger"
	"github.com/sayaya1090/nerv/internal/core/zone"
	"github.com/sayaya1090/nerv/internal/port"
)

func TestDefectSharedRecovery(t *testing.T) {
	ctx := t.Context()
	s, conn, r := newBranchGuardFixture(t, 2)
	repo := initTempGitRepo(t, t.TempDir())
	provider, e := cell.NewMultiRepoProvider(map[string]string{"repo": repo}, "repo", t.TempDir())
	if e != nil {
		t.Fatal(e)
	}
	remote := &publicationRemote{branchGuardConnector: conn}
	cells := &openIntegrationCells{publicationCells: &publicationCells{&autoPRCellProvider{MultiRepoProvider: provider, slug: "org/repo"}, remote}}
	ep := zone.EndpointProfile{Name: "local", Zone: zone.Secure, Harnesses: []string{"magi"}, BaseURL: "http://127.0.0.1:11434/v1", FallbackModel: "m1", ApprovedForSecure: true}
	s.WithEndpoints([]zone.EndpointProfile{ep}).WithEndpointAuthAvailability(func(zone.EndpointProfile) bool { return true }).WithRepos(map[string]string{"repo": repo}).WithExecutionEngine(cells, nil, map[string]port.DelegateAdapter{"magi": &recoveryReviewer{repairSpy: &repairSpy{pass: true}}})
	seat := archetype.Seat{SeatID: "owner", RepoID: "repo", ArchetypeID: archetype.CodeReadWrite, Zone: zone.Secure, Delegate: "magi", EndpointProfile: "local", Model: "m1", AllowedNamespaces: []string{"services/**"}}
	if err := s.ProvisionSeat(ctx, seat, ep); err != nil {
		t.Fatal(err)
	}
	open := func(id string) *peerGroup {
		c, err := s.OpenCaseWithOptions(ctx, OpenCaseOptions{ID: id, Goal: "verify", Zone: zone.Secure, AssignedSeat: "owner", MaxMinutes: 10, MaxCostUSD: 1, TargetReleaseID: r.ReleaseID})
		if err != nil {
			t.Fatal(err)
		}
		return &peerGroup{svc: s, c: c, owner: seat, ctx: ctx, step: "case_solve"}
	}
	a, b := open("CASE-A"), open("CASE-B")
	add := func(id string, kind ledger.Type, p any) {
		raw, _ := json.Marshal(p)
		if _, err := s.store.AppendCase(ctx, id, ledger.Event{Zone: zone.Secure, CaseID: id, Type: kind, Data: raw}); err != nil {
			t.Fatal(err)
		}
	}

	git := func(args ...string) string {
		out, e := exec.CommandContext(ctx, "git", append([]string{"-C", repo, "-c", "user.name=test", "-c", "user.email=test@example.com"}, args...)...).CombinedOutput()
		if e != nil {
			t.Fatal(e, string(out))
		}
		return strings.TrimSpace(string(out))
	}
	base := git("rev-parse", "HEAD")
	commit := func(file string) string {
		if err := os.WriteFile(filepath.Join(repo, file), []byte(file), 0600); err != nil {
			t.Fatal(err)
		}
		git("add", file)
		git("commit", "-m", file)
		return git("rev-parse", "HEAD")
	}
	for _, g := range []*peerGroup{a, b} {
		git("checkout", "--detach", base)
		head := commit(g.c.ID)
		cp := caseCheckpoint{Step: "case_solve", Seat: seat.SeatID, Session: g.c.AssignedSession, Repo: seat.RepoID, Branch: testDedicatedBranch}
		if err := cp.record(ctx, s, g.c, port.Cell{BaseSHA: base, HeadSHA: head}); err != nil {
			t.Fatal(err)
		}
	}
	git("checkout", "main")
	latest := commit("shared-fix")
	add(a.c.ID, ledger.HillMoved, hillMovedPayload{To: caseflow.CellRunning})
	f := bannerFinding("new", true)
	first := sendFinding(t, a, f)
	f.Key = "other-key"
	f.Comparison = "fc7c326d vs 124abcd fail"
	second := sendFinding(t, b, f)
	fix := first["target"].(string)
	if second["target"] != fix || first["decision_id"] == second["decision_id"] {
		t.Fatal(first, second)
	}
	resolve := func(g *peerGroup, v map[string]any, opt string) {
		if err := s.ResolveDecision(ctx, g.c.ID, v["decision_id"].(string), opt); err != nil {
			t.Fatal(err)
		}
	}
	resolve(b, second, "defer")
	resolve(a, first, acceptDefect)
	resolve(b, second, priorityDefect)
	resolve(b, second, priorityDefect)
	dst, err := s.LoadCase(ctx, fix)
	if err != nil || dst.AssignedSeat != seat.SeatID {
		t.Fatalf("missing assignee %v %+v", err, dst.SeatRecommendation)
	}
	if err != nil || dst.TargetReleaseID != "" || dst.ProtectedPathsAllowed() || !strings.Contains(dst.Details, "차단 2건") || !strings.Contains(dst.Details, f.Comparison) || !strings.Contains(dst.Details, structureReview) {
		t.Fatal(err, dst)
	}
	restart := func() { s = NewService(s.store, nil).WithConnectors(s.connectorsSnapshot()); a.svc = s; b.svc = s }
	restart()
	calls := map[string]int{}
	visit := func(c *caseflow.Case, seq int64) {
		if s.DefectPriority(ctx, c, seq) != (c.ID == fix) {
			t.Fatal("wrong queue", c.ID)
		}
		calls[c.ID]++
		d := CaseDispatch{Source: "dependencies", Request: "dispatch-" + c.ID, DependencySeq: seq}
		if err := s.ClaimDispatch(ctx, c, d); err != nil {
			t.Fatal(err)
		}
		if s.ClaimDispatch(ctx, c, d) == nil {
			t.Fatal("duplicate claim")
		}
	}
	s.VisitDependencyResumes(ctx, visit)
	if calls[fix] != 1 || len(calls) != 1 {
		t.Fatal(calls, dst.State, dst.AssignedSeat)
	}
	pr := conn.prs[2]
	pr.Merged = true
	conn.mergeSHA = latest
	pr.MergeSHA = latest
	conn.prs[2] = pr
	add(fix, ledger.CasePRLinked, caseflow.CasePullRequest{Number: 2, Repo: conn.target, Connector: "gh", BaseBranch: testDedicatedBranch, HeadSHA: pr.HeadSHA})
	add(fix, ledger.HillMoved, hillMovedPayload{To: caseflow.Verified})
	restart()
	s.VisitDependencyResumes(ctx, visit)
	if len(calls) != 1 {
		t.Fatal("not included", calls)
	}
	if _, e := s.UpdateReleasePlan(ctx, r.ReleaseID, ReleasePlanPatch{CandidateSHA: &latest}); e != nil {
		t.Fatal(e)
	}
	s.WithRepositoryPorts(gitrepo.Local()).WithConnectors(map[string]port.ExternalConnector{"gh": remote}).WithRepos(map[string]string{"repo": repo}).WithExecutionEngine(cells, nil, nil)
	for _, g := range []*peerGroup{a, b} {
		c, ev, e := s.LoadCaseWithEvents(ctx, g.c.ID)
		if e != nil || s.DependencyRemaining(ctx, c) != 0 || !s.resumableDependency(ctx, c, ev) {
			t.Fatalf("not ready %s %s %v %d %d", c.ID, c.State, e, s.DependencyRemaining(ctx, c), dependencyWait(ev))
		}
		changed := *c
		changed.AssignedSession = "changed"
		if s.resumableDependency(ctx, &changed, ev) {
			t.Fatal("assignment changed")
		}
		changed = *c
		changed.Interrupted = true
		if s.resumableDependency(ctx, &changed, ev) {
			t.Fatal("manual interruption")
		}
		if s.completionBinding(ctx, c, completionTurn{}, nil).Candidate != conn.mergeSHA {
			t.Fatal("wrong candidate")
		}
		wc, release, _, err := s.acquireCaseWorkspace(ctx, c, seat, c.AssignedSession, "case_solve", testDedicatedBranch)
		if err != nil {
			t.Fatal(err)
		}
		defer release()
		if wc.ReleaseCheckout == nil || wc.ReleaseCheckout.Tip != latest || wc.ReleaseCheckout.Checkpoint == "" {
			t.Fatal(wc)
		}
		for _, file := range []string{c.ID, "shared-fix"} {
			out, e := os.ReadFile(filepath.Join(wc.Path, file))
			if e != nil || string(out) != file {
				t.Fatal("required check", c.ID, file, e)
			}
		}
	}
	s.VisitDependencyResumes(ctx, visit)
	restart()
	s.VisitDependencyResumes(ctx, visit)
	if calls[fix] != 1 || calls[a.c.ID] != 1 || calls[b.c.ID] != 1 {
		t.Fatal(calls)
	}
	failed := sendFinding(t, b, f)
	if failed["decision_id"] == second["decision_id"] || failed["target"] == fix {
		t.Fatal("recurrence swallowed", failed)
	}
	resolve(b, failed, rejectDefect)
	s.VisitDependencyResumes(ctx, visit)
	c, _ := s.LoadCase(ctx, b.c.ID)
	if calls[c.ID] != 1 || c.State != caseflow.BlockedOnDecision {
		t.Fatal("failed recheck loop")
	}
}

func TestDefectReferenceCopies(t *testing.T) {
	s, g, c := newTestPeerGroup(t, nil)
	ctx := t.Context()
	fix, err := s.OpenCaseWithOptions(ctx, OpenCaseOptions{ID: "CASE-NERV-1600", Goal: "보호 경로 오인", Zone: c.Zone, WorkspaceID: c.WorkspaceID, AssignedSeat: c.AssignedSeat, MaxMinutes: 10, MaxCostUSD: 1})
	if err != nil {
		t.Fatal(err)
	}
	report := func(key, path, target string) defectReport {
		f := bannerFinding(target, true)
		f.Key, f.Paths, f.Actual = key, path, "protected paths: "+path
		f.Expected, f.Checks, f.Reproduction = "no changed files", "compare protected paths", "reference check"
		f.Comparison = "0360df6f baseline and copy identical"
		return f
	}
	first := sendFinding(t, g, report("base", "dist/1582/base/.github", fix.ID))
	if e := s.ResolveDecision(ctx, c.ID, first["decision_id"].(string), acceptDefect); e != nil {
		t.Fatal(e)
	}
	for i, path := range []string{"dist/fix121/ref/.github", "dist/fix123/ref/.github", ".github/workflows/ci.yml"} {
		id := []string{"CASE-6JJI", "CASE-XO7P", "CASE-REAL"}[i]
		other, e := s.OpenCaseWithOptions(ctx, OpenCaseOptions{ID: id, Goal: "other", Zone: c.Zone, WorkspaceID: c.WorkspaceID, AssignedSeat: c.AssignedSeat, MaxMinutes: 10, MaxCostUSD: 1})
		if e != nil {
			t.Fatal(e)
		}
		h := &peerGroup{svc: s, c: other, owner: g.owner, ctx: ctx, step: "case_solve"}
		v := sendFinding(t, h, report(id, path, "new"))
		if (v["target"] == fix.ID) != (i < 2) {
			t.Fatal(path, v)
		}
		current, err := s.LoadCase(ctx, id)
		if err != nil {
			t.Fatal(err)
		}
		card := current.Decisions[v["decision_id"].(string)]
		if (card.Recommendation == acceptDefect) != (i < 2) || card.IsApprovalOption(rejectDefect) {
			t.Fatal(card.Recommendation, card.ApproveOptions)
		}
		if i < 2 {
			if !strings.Contains(card.BlockingImpact, fix.ID) || !strings.Contains(strings.Join(card.TriedAndEvidence, " "), fix.ID) {
				t.Fatal("missing shared target")
			}
			for _, choice := range []string{acceptDefect, separateDefect, priorityDefect} {
				if !card.IsApprovalOption(choice) || !hasDecisionOption(card, choice) {
					t.Fatal(choice)
				}
			}
			if e := s.ResolveDecision(ctx, id, v["decision_id"].(string), acceptDefect); e != nil {
				t.Fatal(e)
			}
			src, _ := s.LoadCase(ctx, id)
			if src.ProtectedPathsAllowed() || s.DependencyRemaining(ctx, src) != 1 {
				t.Fatal(id)
			}
		}
	}
	dst, _ := s.LoadCase(ctx, fix.ID)
	if !strings.Contains(dst.Details, "차단 3건") || dst.ProtectedPathsAllowed() {
		t.Fatal(dst.Details)
	}
}

func TestDefectSeparateAndUncertain(t *testing.T) {
	s, g, c := newTestPeerGroup(t, nil)
	ctx := t.Context()
	f := bannerFinding("new", false)
	a := sendFinding(t, g, f)
	other, err := s.OpenCaseWithOptions(ctx, OpenCaseOptions{ID: "CASE-B", Goal: "other", Zone: c.Zone, WorkspaceID: c.WorkspaceID, AssignedSeat: c.AssignedSeat, MaxMinutes: 10, MaxCostUSD: 1})
	if err != nil {
		t.Fatal(err)
	}
	h := &peerGroup{svc: s, c: other, owner: g.owner, ctx: ctx, step: "case_solve"}
	unrelated := f
	unrelated.Paths = "elsewhere"
	if v := sendFinding(t, h, unrelated); v["target"] == a["target"] {
		t.Fatal("unrelated")
	}
	uncertain := f
	uncertain.Key = "uncertain"
	uncertain.Comparison = "unknown"
	if v := sendFinding(t, h, uncertain); v["target"] == a["target"] {
		t.Fatal("uncertain")
	}
	f.Key = "different"
	b := sendFinding(t, h, f)
	id := b["decision_id"].(string)
	if b["target"] != a["target"] {
		t.Fatal(b)
	}
	if err := s.ResolveDecision(ctx, other.ID, id, separateDefect); err != nil {
		t.Fatal(err)
	}
	other, _ = s.LoadCase(ctx, other.ID)
	d := other.Decisions[id].Defect
	if d.Target == a["target"] || d.Target != d.SeparateID || s.DependencyRemaining(ctx, other) != 0 {
		t.Fatal(d)
	}
	orig, _ := s.LoadCase(ctx, c.ID)
	for _, change := range []string{"zone", "workspace"} {
		copy := *other
		if change == "zone" {
			copy.Zone = zone.Open
		} else {
			copy.WorkspaceID = "different"
		}
		req := *d
		req.Group = ""
		if s.groupFinding([]DashboardRow{{Case: orig}}, &copy, &req, true) != "" || req.Group != "" {
			t.Fatal(change)
		}
	}
}
