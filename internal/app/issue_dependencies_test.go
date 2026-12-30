package app

import (
	"context"
	"encoding/json"
	"errors"
	"slices"
	"strings"
	"testing"

	"github.com/sayaya1090/nerv/internal/core/caseflow"
	"github.com/sayaya1090/nerv/internal/core/ledger"
	"github.com/sayaya1090/nerv/internal/core/workspace"
	"github.com/sayaya1090/nerv/internal/core/zone"
	"github.com/sayaya1090/nerv/internal/port"
)

type dependencyFixture struct {
	*branchGuardConnector
	data       map[string]port.IssueDependencies
	fail       string
	listFailed bool
}

func (f *dependencyFixture) FetchOpenItems(context.Context) ([]port.ExternalIssueEnvelope, []port.ExternalPREnvelope, error) {
	if f.listFailed {
		return nil, nil, errors.New("rate limited")
	}
	return nil, nil, nil
}

func (f *dependencyFixture) FetchIssueDependencies(_ context.Context, ref string) (port.IssueDependencies, error) {
	if f.fail == ref {
		return port.IssueDependencies{}, errors.New("denied")
	}
	return f.data[ref], nil
}

func TestIssueDependencyJoin(t *testing.T) {
	ctx := t.Context()
	s, conn, _ := newBranchGuardFixture(t, 2)
	const a, b, c = "github:org/repo#1312", "github:org/repo#1313", "github:org/repo#1314"
	f := &dependencyFixture{branchGuardConnector: conn, data: map[string]port.IssueDependencies{
		c: {BlockedBy: []string{a, b}}, a: {Blocking: []string{c}}, b: {Blocking: []string{c}},
	}}
	s.WithConnectors(map[string]port.ExternalConnector{"gh": f})
	id := func(ref string) string { return "CASE-NERV-" + strings.Split(ref, "#")[1] }
	child := id(c)
	ingest := func(ref string) {
		if _, err := s.IngestExternalItems(ctx, "gh", zone.Secure, []port.ExternalIssueEnvelope{{ExternalRef: ref, Title: "see #1312 #1313", Body: "#1314"}}, nil); err != nil {
			t.Fatal(err)
		}
		if _, err := s.OpenCase(ctx, id(ref), ref, zone.Secure, 30, 1); err != nil {
			t.Fatal(err)
		}
		issues, err := s.ListIssues(ctx, zone.Secure)
		if err != nil {
			t.Fatal(err)
		}
		for _, i := range issues {
			if i.ExternalRef == ref {
				if _, err := s.AssignIssuesToCase(ctx, []string{i.IssueID}, id(ref)); err != nil {
					t.Fatal(err)
				}
				return
			}
		}
		t.Fatal("missing issue", ref)
	}
	get := func() DependencyGraph {
		g, err := s.Dependencies(ctx, zone.Secure, "", child, nil, nil)
		if err != nil {
			t.Fatal(err)
		}
		current, _ := s.LoadCase(ctx, child)
		if n, st := s.DependencySummary(ctx, current); n != g.Remaining || g.Waiting != (n > 0) {
			t.Fatal(n, st, g)
		}
		return g
	}
	sync := func() {
		if _, err := s.PullExternalConnector(ctx, "gh"); err != nil {
			t.Fatal(err)
		}
	}
	ingest(c)
	if g := get(); g.Remaining != 2 || len(g.Nodes) != 1 || g.Nodes[0].Unlinked != 2 {
		t.Fatal(g)
	}
	current, _ := s.LoadCase(ctx, child)
	if !errors.Is(s.WaitForDependencies(ctx, current), ErrDependenciesPending) {
		t.Fatal("early start")
	}
	ingest(b)
	if g := get(); g.Remaining != 2 || len(g.Edges) != 1 || g.Nodes[1].Unlinked != 1 {
		t.Fatal(g)
	}
	ingest(a)
	g := get()
	if len(g.Edges) != 2 || len(g.Parents) != 0 || g.Remaining != 2 || g.Edges[0].To != child || !slices.Equal(g.Edges[0].Sources, []string{"github"}) {
		t.Fatal(g)
	}
	sync()
	if get().Revision != g.Revision {
		t.Fatal("no-op advanced revision")
	}
	save := func(parents []string) {
		if _, err := s.Dependencies(ctx, zone.Secure, "", child, nil, &DependencyEdit{Revision: get().Revision, Prerequisites: parents}); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := s.Dependencies(ctx, zone.Secure, "", id(a), nil, &DependencyEdit{Revision: g.Revision, Prerequisites: []string{child}}); err == nil || err.Error() != "cycle" {
		t.Fatal("mixed cycle", err)
	}
	save([]string{id(a)})
	if g = get(); len(g.Edges) != 2 || !slices.Equal(g.Parents, []string{id(a)}) || !slices.Equal(g.Edges[0].Sources, []string{"manual", "github"}) {
		t.Fatal(g)
	}
	save([]string{})
	if g = get(); len(g.Parents) != 0 || len(g.Edges) != 2 || !slices.Equal(g.Edges[0].Sources, []string{"github"}) {
		t.Fatal("manual removal damaged GitHub edge", g)
	}
	save([]string{id(a)})
	f.fail = c
	sync()
	if g = get(); len(g.Edges) != 2 || g.Nodes[2].Block != "github_unknown" {
		t.Fatal(g)
	}
	f.fail = ""
	f.listFailed = true
	if _, err := s.PullExternalConnector(ctx, "gh"); err == nil {
		t.Fatal("missing connector error")
	}
	if g = get(); len(g.Edges) != 2 || g.Nodes[0].Sync != "unknown" {
		t.Fatal(g)
	}
	f.listFailed = false
	f.data[c] = port.IssueDependencies{BlockedBy: []string{b}}
	delete(f.data, a)
	sync()
	if g = get(); len(g.Edges) != 2 || !slices.Equal(g.Edges[0].Sources, []string{"manual"}) {
		t.Fatal(g)
	}
	save([]string{})
	if g = get(); len(g.Edges) != 1 || g.Remaining != 1 {
		t.Fatal(g)
	}
	// Inverse-only observations survive even without a change to the issue.
	delete(f.data, c)
	sync()
	if g = get(); len(g.Edges) != 1 || g.Edges[0].From != id(b) {
		t.Fatal(g)
	}
	delete(f.data, b)
	sync()
	if g = get(); len(g.Edges) != 0 || g.Waiting {
		t.Fatal(g)
	}
	f.data[a] = port.IssueDependencies{BlockedBy: []string{c}}
	f.data[c] = port.IssueDependencies{BlockedBy: []string{a, b}}
	sync()
	if g = get(); !g.Waiting || len(g.Edges) != 2 || g.Nodes[2].Block != "cycle" {
		t.Fatal(g)
	}
	delete(f.data, a)
	f.data[c] = port.IssueDependencies{BlockedBy: []string{a, b, "github:private/repo#7"}}
	sync()
	raw, _ := json.Marshal(get())
	if strings.Contains(string(raw), "private") || get().Remaining != 3 {
		t.Fatal(string(raw))
	}
	f.data[c] = port.IssueDependencies{BlockedBy: []string{a, b}}
	sync()
	for i, ref := range []string{a, b} {
		num := 1312 + i
		pr := conn.prs[2]
		pr.Number = num
		pr.Merged = true
		pr.MergeSHA = conn.mergeSHA
		conn.prs[num] = pr
		appendEvent := func(kind ledger.Type, p any) {
			raw, _ := json.Marshal(p)
			if _, err := s.store.AppendCase(ctx, id(ref), ledger.Event{Zone: zone.Secure, CaseID: id(ref), Type: kind, Data: raw}); err != nil {
				t.Fatal(err)
			}
		}
		appendEvent(ledger.HillMoved, hillMovedPayload{To: caseflow.Verified})
		if !get().Waiting {
			t.Fatal("missing PR")
		}
		appendEvent(ledger.CasePRLinked, caseflow.CasePullRequest{Number: num, Repo: conn.target, Connector: "gh", BaseBranch: testDedicatedBranch, HeadSHA: pr.HeadSHA})
		if g = get(); g.Remaining != 1-i {
			t.Fatal(g)
		}
	}
	s = NewService(s.store, nil).WithConnectors(s.connectorsSnapshot())
	calls := 0
	visit := func(fresh *caseflow.Case, seq int64) {
		calls++
		if err := s.ClaimDispatch(ctx, fresh, CaseDispatch{DependencySeq: seq, Request: "once", Source: "dependencies"}); err != nil {
			t.Fatal(err)
		}
	}
	s.VisitDependencyResumes(ctx, visit)
	sync()
	s.VisitDependencyResumes(ctx, visit)
	if calls != 1 {
		t.Fatal(calls, get())
	}
	const heldRef = "github:org/repo#1315"
	f.data[heldRef] = port.IssueDependencies{BlockedBy: []string{"github:org/repo#9999"}}
	ingest(heldRef)
	held := id(heldRef)
	hc, _ := s.LoadCase(ctx, held)
	if !errors.Is(s.WaitForDependencies(ctx, hc), ErrDependenciesPending) {
		t.Fatal("not waiting")
	}
	// An operator hold survives a successful refresh.
	dec := caseflow.DecisionItem{DecisionID: "dec_hold", CaseID: held, Kind: caseflow.KindAgentClarify, BlockingCase: true, Headline: "retry?", TriedAndEvidence: []string{"staging"}, Options: []caseflow.DecisionOption{{OptionID: "answer_3", Label: "보류"}}}
	raw, _ = json.Marshal(dec)
	if _, err := s.store.AppendCase(ctx, held, ledger.Event{Type: ledger.DecisionRequested, CaseID: held, Zone: zone.Secure, Data: raw}); err != nil {
		t.Fatal(err)
	}
	if err := s.ResolveDecision(ctx, held, "dec_hold", "answer_3"); err != nil {
		t.Fatal(err)
	}
	delete(f.data, heldRef)
	sync()
	if err := s.CheckDependencies(ctx, held); err != nil {
		t.Fatal(err)
	}
	hc, events, err := s.LoadCaseWithEvents(ctx, held)
	if err != nil || operatorHold(hc, events) == "" {
		t.Fatal("hold lost", err)
	}
	s.VisitDependencyResumes(ctx, func(*caseflow.Case, int64) { t.Fatal("operator hold ignored") })
	s.WithWorkspaces(map[string]workspace.Workspace{"other": {ID: "other", Connectors: []string{"gh"}}})
	if _, err := s.AssignCaseWorkspace(ctx, id(a), "other"); err != nil {
		t.Fatal(err)
	}
	g = get()
	raw, _ = json.Marshal(g)
	if !g.Waiting || strings.Contains(string(raw), id(a)) {
		t.Fatal("workspace leak", string(raw))
	}
	if _, err := s.Dependencies(ctx, zone.Open, "", child, nil, nil); !errors.Is(err, ErrDependencyScope) {
		t.Fatal("zone", err)
	}

}
