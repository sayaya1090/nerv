package web

import (
	"context"
	"strings"
	"testing"

	"github.com/sayaya1090/nerv/internal/app"
	"github.com/sayaya1090/nerv/internal/core/delivery"
	"github.com/sayaya1090/nerv/internal/core/workspace"
	"github.com/sayaya1090/nerv/internal/core/zone"
	"github.com/sayaya1090/nerv/internal/port"
	"github.com/sayaya1090/nerv/sdk/pluginmanifest"
)

type graphConnector struct{ ServiceConnector }

func (graphConnector) Supports(string, int, string) bool { return true }

func TestServiceGraph(t *testing.T) {
	for _, tc := range []struct {
		transport, storage, ui string
		frame, want            bool
	}{
		{"wasi-json", "", "", false, true},
		{"wasi-json", "none", "none", false, true},
		{"wasi-json", "none", "iframe", true, true},
		{"wasi-json", "", "iframe", false, false},
		{"wasi-json", "", "none", true, false},
		{"wasi-json", "", "host", false, false},
		{"wasi-json", "file", "", false, false},
		{"rest", "", "", false, false},
		{"grpc", "", "", false, false},
		{"websocket", "", "", false, false},
		{"remote", "", "", false, false},
		{"process", "", "", false, false},
		{"container", "", "", false, false},
	} {
		spec := &pluginmanifest.Services{Version: 1, Transport: tc.transport, Storage: tc.storage, UI: tc.ui}
		if supportedServiceProfile(spec, tc.frame) != tc.want {
			t.Fatalf("unexpected service profile decision for %+v", tc)
		}
	}
	t.Log("PASS service profiles")
	node := func(offer string, needs ...string) serviceNode {
		n := serviceNode{spec: &pluginmanifest.Services{}, grant: ServiceGrant{Connector: graphConnector{}, Select: map[string]string{}}}
		if offer != "" {
			n.spec.Provides = []pluginmanifest.Offer{{Name: offer, Major: 1, Operations: []string{"item.read"}}}
			n.grant.Operations = append(n.grant.Operations, offer+"/item.read")
		}
		for _, name := range needs {
			n.spec.Requires = append(n.spec.Requires, pluginmanifest.Requirement{Name: name, Min: 1, Max: 2, Operations: []string{"item.read"}})
			n.grant.Operations = append(n.grant.Operations, name+"/item.read")
		}
		return n
	}
	g := serviceGraph{"consumer": node("Deploy", "Source", "Build"), "downstream": node("", "Deploy")}
	check := func(want string) {
		t.Helper()
		st := g.resolve()
		if st["consumer"].Reason != want || st["consumer"].Active != (want == "") || st["downstream"].Active != (want == "") {
			t.Fatalf("want %q: %+v", want, st)
		}
	}
	check("missing")
	g["a"] = node("Source")
	check("missing")
	g["b"] = node("Build")
	check("")
	g["a"].spec.Provides[0].Major = 3
	check("unsupported")
	g["a"].spec.Provides[0].Major = 2
	check("")
	g["z"] = node("Source")
	check("ambiguous")
	g["consumer"].grant.Select["Source"] = "z"
	check("")
	if v := g.impact("z", g.resolve()); len(v) != 1 || v[0].Replacement != "a" {
		t.Fatal(v)
	}
	delete(g, "z")
	if v := g.impact("a", g.resolve()); len(v) != 2 {
		t.Fatal(v)
	}
	g["b"] = node("Build", "Deploy")
	check("cycle")
	g["alternative"] = node("Build")
	g["consumer"].grant.Select["Build"] = "b"
	check("")
	if b := g.resolve()["consumer"].Bindings[1]; b.Provider != "alternative" {
		t.Fatal(b)
	}
	delete(g, "alternative")
	g["consumer"].spec.Requires[1].Optional = true
	check("")
	g["a"] = node("Source")
	x := g["a"]
	x.reason = "denied"
	g["a"] = x
	check("denied")
	g["a"] = node("Source")
	check("")
}

type serviceCells struct {
	port.CellProvider
	port.WorkBranchPusher
	remote string
}

func (c serviceCells) RemoteRepoSlug(context.Context, string) (string, error) { return c.remote, nil }

type serviceSource struct {
	*stubWebCIConnector
	port.GitHubOperations
}

func (*serviceSource) AllowsPublicPush() bool { return true }
func (*serviceSource) GetPullRequestDetail(context.Context, int) (port.GitHubPRDetail, error) {
	return port.GitHubPRDetail{HeadSHA: strings.Repeat("a", 40), State: "open", Number: 7, Body: "secret"}, nil
}
func (*serviceSource) FetchOpenItems(context.Context) ([]port.ExternalIssueEnvelope, []port.ExternalPREnvelope, error) {
	return []port.ExternalIssueEnvelope{{ExternalRef: "github:team/repo#7", State: "open", Body: "secret"}}, nil, nil
}
func TestServiceSource(t *testing.T) {
	c := &serviceSource{stubWebCIConnector: &stubWebCIConnector{name: "origin", repo: "team/repo", z: zone.Secure, checks: []delivery.CIWorkflowCheck{{Repo: "team/repo", Workflow: "ci.yml", CommitSHA: strings.Repeat("a", 40), Status: delivery.CIStatusPassed}}}}
	cells := &serviceCells{remote: "team/repo"}
	svc := app.NewService(nil, nil).WithExecutionEngine(cells, nil, nil)
	svc.WithWorkspaces(map[string]workspace.Workspace{"one": {ID: "one", Repositories: []string{"repo"}, Connectors: []string{"origin"}}})
	svc.WithConnectors(map[string]port.ExternalConnector{"origin": c})
	s := &Server{svc: svc}
	a := s.SourceReader(t.Context(), "one", "repo", "origin", "team/repo", "ci.yml")
	in := ServiceCall{Workspace: "one", Repository: "repo", Interface: "SourceControl", Major: 1, Number: 7}
	for op, want := range map[string]string{"issue.read": "open", "pr.read": "open", "ci.read": "passed", "repository.read": "available"} {
		in.Operation = op
		got, err := a.Execute(t.Context(), in)
		if err != nil || got.State != want {
			t.Fatalf("%s: %v %v", op, got, err)
		}
	}
	if a.Supports("SourceControl", 1, "issue.comment") || a.AllowsPublicPush() {
		t.Fatal("unexpected write")
	}
	for _, remote := range []string{"", "team/other"} {
		cells.remote = remote
		if s.SourceReader(t.Context(), "one", "repo", "origin", "team/repo", "ci.yml") != nil {
			t.Fatalf("registered provider for mismatched remote %q", remote)
		}
		if _, ok := a.Authorize(t.Context(), in); ok {
			t.Fatal("stale provider authorization")
		}
	}
	cells.remote = "team/repo"
	if _, ok := a.Authorize(t.Context(), in); !ok {
		t.Fatal("restored remote rejected")
	}
	in.Workspace = "two"
	if _, err := a.Execute(t.Context(), in); err == nil {
		t.Fatal("foreign workspace")
	}
	c.repo = "team/else"
	if a.Supports("SourceControl", 1, "pr.read") {
		t.Fatal("changed target")
	}
}
