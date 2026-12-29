package web

import (
	"context"
	"encoding/json"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/sayaya1090/nerv/internal/adapter/features"
	"github.com/sayaya1090/nerv/internal/adapter/store/jsonl"
	"github.com/sayaya1090/nerv/internal/app"
	"github.com/sayaya1090/nerv/internal/core/delivery"
	"github.com/sayaya1090/nerv/internal/core/ledger"
	"github.com/sayaya1090/nerv/internal/core/workspace"
	"github.com/sayaya1090/nerv/internal/core/zone"
	"github.com/sayaya1090/nerv/internal/port"
)

// No real repository or deployment target exists. Any other Git method
// would hit the unimplemented embedded port and fail the request.
type documentEffects struct {
	port.RepositoryReader
	port.RepositoryHistory
	port.ReleaseCheckout
	git, deployments atomic.Int32
}

func (e *documentEffects) CheckoutCandidate(context.Context, string, string) (port.CandidateWorktree, error) {
	e.git.Add(1)
	return nil, port.ErrRepositoryUnavailable
}

type documentDeployProbe struct {
	port.ExternalConnector
	effects *documentEffects
}

func (documentDeployProbe) Name() string     { return "other" }
func (documentDeployProbe) Zone() zone.Zone  { return zone.Secure }
func (documentDeployProbe) Target() string   { return "other" }
func (documentDeployProbe) Provider() string { return "probe" }

func (p documentDeployProbe) DispatchGitOpsRevision(context.Context, string, string, string) error {
	p.effects.deployments.Add(1)
	return app.ErrCapabilityDenied
}

func TestGenericStageDocument(t *testing.T) {
	dir := t.TempDir()
	effects := new(documentEffects)
	reg, err := features.Builtins()
	if err != nil {
		t.Fatal(err)
	}
	start := func() *Server {
		st, err := jsonl.New(dir)
		if err != nil {
			t.Fatal(err)
		}
		svc := app.NewService(st, nil)
		svc.WithRepositoryPorts(port.RepositoryPorts{Read: effects, History: effects, Checkout: effects})
		// An unrelated target must never be selected as a fallback.
		svc.WithConnectors(map[string]port.ExternalConnector{
			"other": documentDeployProbe{effects: effects},
		})
		svc.WithCapabilities(reg)
		svc.WithWorkspaces(map[string]workspace.Workspace{"team": {ID: "team"}, "other": {ID: "other"}})
		s, err := NewServer(svc, st, Config{Capabilities: reg, SessionToken: "mgr", OpenToken: "open"})
		if err != nil {
			t.Fatal(err)
		}
		return s
	}
	s := start()
	defer func() { s.Close() }()
	call := func(ws, token, body string, code int, revision ...int) delivery.GenericStage {
		t.Helper()
		method, path := "POST", genericStagesPath+"?zone=secure&workspace_id="+ws
		if body == "" {
			method = "GET"
			path += "&id=doc-1"
		}
		req := httptest.NewRequest(method, "http://localhost"+path, strings.NewReader(body))
		req.Header.Set("Origin", "http://localhost")
		req.Header.Set("Content-Type", "application/json")
		req.Header.Set("X-Nerv-Token", token)
		w := httptest.NewRecorder()
		s.ServeHTTP(w, req)
		if w.Code != code {
			t.Fatalf("%s %d: %s", body, w.Code, w.Body.String())
		}
		if want := map[int]string{400: "invalid_generic_command", 404: "generic_stage_not_found", 409: "stage_conflict"}[code]; want != "" {
			var problem struct {
				Code    string
				Current int `json:"current_revision"`
			}
			if len(revision) > 0 {
				want = "revision_conflict"
			}
			if json.Unmarshal(w.Body.Bytes(), &problem) != nil || problem.Code != want || len(revision) > 0 && problem.Current != revision[0] {
				t.Fatal(w.Body.String())
			}
		}
		var out delivery.GenericStage
		if code == 200 && json.Unmarshal(w.Body.Bytes(), &out) != nil {
			t.Fatal(w.Body.String())
		}
		return out
	}
	const prefix = `{"contract_version":1,"stage_kind":"generic","id":"doc-1","action":`
	create := prefix + `"create","document_ref":"policy@v1"}`
	call("team", "", create, 401)
	call("team", "open", create, 403)
	for _, bad := range []string{strings.Replace(create, "generic", "software", 1), strings.Replace(create, `"stage_kind":"generic",`, "", 1), strings.Replace(create, "}", `,"target_repo_id":"r"}`, 1)} {
		call("team", "mgr", bad, 400)
	}
	if got := call("team", "mgr", create, 200); got.State != "review" || got.Revision != 1 {
		t.Fatal(got)
	}
	call("team", "mgr", create, 409, 1)
	call("other", "mgr", "", 404)
	call("team", "mgr", prefix+`"approve"}`, 400)
	call("team", "mgr", prefix+`"review","expected_revision":1,"evidence":"  "}`, 400)
	call("team", "mgr", prefix+`"approve","expected_revision":1}`, 409)
	call("team", "mgr", prefix+`"review","expected_revision":1}`, 400)
	call("team", "mgr", prefix+`"review","expected_revision":1,"evidence":"review-42"}`, 200)
	s.Close()
	s = start()
	if got := call("team", "mgr", "", 200); got.DocumentRef != "policy@v1" || got.Evidence != "review-42" || got.State != "awaiting_approval" {
		t.Fatal(got)
	}
	call("team", "mgr", prefix+`"promote","expected_revision":2}`, 409)
	call("team", "mgr", prefix+`"approve","expected_revision":1}`, 409, 2)
	if got := call("team", "mgr", prefix+`"approve","expected_revision":2}`, 200); got.State != "approved" || got.Revision != 3 {
		t.Fatal(got)
	}
	promote := prefix + `"promote","expected_revision":3}`
	if got := call("team", "mgr", promote, 200); got.State != "promoted" || got.Revision != 4 {
		t.Fatal(got)
	}
	call("team", "mgr", promote, 409, 4)
	s.Close()
	s = start()
	if got := call("team", "mgr", "", 200); got.State != "promoted" || got.Revision != 4 || got.Evidence != "review-42" || got.DocumentRef != "policy@v1" {
		t.Fatal(got)
	}
	for _, ws := range []string{"team", "other"} {
		req := httptest.NewRequest("GET", "http://localhost"+genericStagesPath+"?zone=secure&workspace_id="+ws, nil)
		req.Header.Set("X-Nerv-Token", "mgr")
		w := httptest.NewRecorder()
		s.ServeHTTP(w, req)
		var list struct {
			Version   int                     `json:"contract_version"`
			Workspace string                  `json:"workspace_id"`
			Stages    []delivery.GenericStage `json:"stages"`
		}
		if w.Code != 200 || json.Unmarshal(w.Body.Bytes(), &list) != nil || list.Version != 1 || list.Workspace != ws || list.Stages == nil {
			t.Fatal(w.Body.String())
		}
		if ws == "team" && (len(list.Stages) != 1 || list.Stages[0].Revision != 4 || list.Stages[0].ID != "doc-1") || ws == "other" && len(list.Stages) != 0 {
			t.Fatal(list)
		}
	}
	reg.Unregister("stages")
	call("other", "mgr", create, 403)
	st, err := jsonl.New(dir)
	if err != nil {
		t.Fatal(err)
	}
	events, err := st.ReadGlobal(t.Context(), zone.Secure, zone.Secure, 0)
	if err != nil || len(events) != 4 {
		t.Fatal(err, len(events))
	}
	for _, ev := range events {
		if ev.Type != ledger.GenericStageChanged || ev.Actor.ID == "" {
			t.Fatal(ev.Type)
		}
	}
	t.Logf("review -> awaiting_approval -> approved -> promoted, revision=4 events=%d checkout=%d gitops=%d", len(events), effects.git.Load(), effects.deployments.Load())
	if effects.git.Load() != 0 || effects.deployments.Load() != 0 {
		t.Fatal("document approval invoked software operations")
	}
}
