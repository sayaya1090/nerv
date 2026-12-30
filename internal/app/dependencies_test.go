package app

import (
	"encoding/json"
	"errors"
	"testing"

	"github.com/sayaya1090/nerv/internal/core/caseflow"
	"github.com/sayaya1090/nerv/internal/core/ledger"
	"github.com/sayaya1090/nerv/internal/core/zone"
)

func TestDependencyJoin(t *testing.T) {
	ctx := t.Context()
	s, conn, _ := newBranchGuardFixture(t, 2)
	const a = "CASE-NERV-1312"
	const b = "CASE-NERV-1313"
	const child = "CASE-NERV-1314"
	for _, id := range []string{a, b, child} {
		if _, err := s.OpenCase(ctx, id, "#1312 #1313", zone.Secure, 30, 1); err != nil {
			t.Fatal(err)
		}
	}
	get := func(id string) DependencyGraph {
		g, err := s.Dependencies(ctx, zone.Secure, "", id, nil, nil)
		if err != nil {
			t.Fatal(err)
		}
		return g
	}
	save := func(id string, ps ...string) {
		if _, err := s.Dependencies(ctx, zone.Secure, "", id, nil, &DependencyEdit{Revision: get(id).Revision, Prerequisites: ps}); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := s.OpenCase(ctx, "OTHER", "private", zone.Open, 30, 1); err != nil {
		t.Fatal(err)
	}
	if _, err := s.Dependencies(ctx, zone.Secure, "", child, nil, &DependencyEdit{Revision: get(child).Revision, Prerequisites: []string{"OTHER"}}); !errors.Is(err, ErrDependencyScope) {
		t.Fatal(err)
	}
	if get(child).Waiting {
		t.Fatal("inferred dependencies")
	}
	save(child, a, b)
	if g := get(a); len(g.Affected) != 1 || len(g.Edges) != 2 {
		t.Fatal(g)
	}
	if _, err := s.Dependencies(WithMCPCallerScope(ctx, MCPCallerScope{Role: zone.RoleViewer}), zone.Secure, "", child, nil, &DependencyEdit{Revision: get(child).Revision, Prerequisites: []string{}}); !errors.Is(err, ErrDependencyScope) {
		t.Fatal(err)
	}
	c, _ := s.LoadCase(ctx, child)
	if get(child).Remaining != 2 || !errors.Is(s.WaitForDependencies(ctx, c), ErrDependenciesPending) {
		t.Fatal(get(child))
	}
	if _, err := s.SolveCaseAutonomously(ctx, AutonomousSolveRequest{CaseID: child, OperatorResume: true}); !errors.Is(err, ErrDependenciesPending) {
		t.Fatal(err)
	}
	appendEvent := func(id string, kind ledger.Type, p any) {
		raw, _ := json.Marshal(p)
		if _, err := s.store.AppendCase(ctx, id, ledger.Event{Zone: zone.Secure, CaseID: id, Type: kind, Data: raw}); err != nil {
			t.Fatal(err)
		}
	}
	for i, id := range []string{a, b} {
		num := 1312 + i
		pr := conn.prs[2]
		pr.Number = num
		pr.Merged = true
		pr.MergeSHA = conn.mergeSHA
		conn.prs[num] = pr
		appendEvent(id, ledger.CasePRLinked, caseflow.CasePullRequest{Number: num, Repo: conn.target, Connector: "gh", BaseBranch: testDedicatedBranch, HeadSHA: pr.HeadSHA})
		appendEvent(id, ledger.HillMoved, hillMovedPayload{To: caseflow.Verified})
		if g := get(child); g.Remaining != 1-i {
			t.Fatal(g)
		}
	}
	pr := conn.prs[1313]
	delete(conn.prs, 1313)
	if !get(child).Waiting {
		t.Fatal("unconfirmed")
	}
	closed := pr
	closed.Merged = false
	closed.State = "closed"
	conn.prs[1313] = closed
	if !get(child).Waiting {
		t.Fatal("closed")
	}
	bad := pr
	bad.BaseRef = "main"
	conn.prs[1313] = bad
	if !get(child).Waiting {
		t.Fatal("retargeted")
	}
	conn.prs[1313] = pr
	appendEvent(b, ledger.HillMoved, hillMovedPayload{To: caseflow.AtRisk})
	release, err := s.Dependencies(ctx, zone.Secure, "", "", []string{child}, nil)
	if err != nil || len(release.Paths) != 1 || release.Paths[0].IDs[0] != b || len(release.Nodes) != 3 {
		t.Fatal(err, release)
	}
	if !get(child).Waiting {
		t.Fatal("failure")
	}
	appendEvent(b, ledger.HillMoved, hillMovedPayload{To: caseflow.Verified})
	s = NewService(s.store, nil).WithConnectors(s.connectorsSnapshot())
	calls := 0
	visit := func(fresh *caseflow.Case, seq int64) {
		calls++
		d := CaseDispatch{DependencySeq: seq, Request: "once", Source: "dependencies"}
		bound := WithMCPCallerScope(ctx, MCPCallerScope{Role: zone.RoleOperator, CaseID: child})
		if err := s.ClaimDispatch(bound, fresh, d); err != nil {
			t.Fatal(err)
		}
		if err := s.ClaimDispatch(ctx, fresh, d); err == nil {
			t.Fatal("duplicate claim")
		}
	}
	s.VisitDependencyResumes(ctx, visit)
	s.VisitDependencyResumes(ctx, visit)
	if calls != 1 {
		t.Fatal(calls, get(child))
	}
}

func TestDependencyConcurrentCycle(t *testing.T) {
	ctx := t.Context()
	s, _, _ := newBranchGuardFixture(t)
	for _, id := range []string{"A", "B", "C"} {
		if _, err := s.OpenCase(ctx, id, id, zone.Secure, 30, 1); err != nil {
			t.Fatal(err)
		}
	}
	get := func(id string) DependencyGraph {
		g, err := s.Dependencies(ctx, zone.Secure, "", id, nil, nil)
		if err != nil {
			t.Fatal(err)
		}
		return g
	}
	rev := get("A").Revision
	edit := func(id string, p ...string) error {
		_, err := s.Dependencies(ctx, zone.Secure, "", id, nil, &DependencyEdit{Revision: rev, Prerequisites: p})
		return err
	}
	if edit("A", "A") == nil || edit("A", "C", "C") == nil {
		t.Fatal("self/duplicate")
	}
	if err := edit("A", "B"); err != nil {
		t.Fatal(err)
	}
	rev = get("A").Revision
	ch := make(chan error, 2)
	go func() { ch <- edit("B", "C") }()
	go func() { ch <- edit("C", "A") }()
	x, y := <-ch, <-ch
	if (x == nil) == (y == nil) {
		t.Fatal(x, y)
	}
	rev = get("A").Revision
	if len(get("B").Parents) > 0 {
		x = edit("C", "A")
	} else {
		x = edit("B", "C")
	}
	if x == nil || x.Error() != "cycle" {
		t.Fatal(x)
	}
	if len(get("A").History) != 1 {
		t.Fatal("history")
	}
	if err := edit("A", []string{}...); err != nil {
		t.Fatal(err)
	}
	if get("A").Waiting {
		t.Fatal("removed")
	}
}
