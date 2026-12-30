package web

import (
	"encoding/json"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/sayaya1090/nerv/internal/adapter/features"
	"github.com/sayaya1090/nerv/internal/adapter/store/jsonl"
	"github.com/sayaya1090/nerv/internal/app"
	"github.com/sayaya1090/nerv/internal/core/delivery"
	"github.com/sayaya1090/nerv/internal/core/workspace"
	"github.com/sayaya1090/nerv/internal/core/zone"
)

func TestCapabilityPreview(t *testing.T) {
	reg, err := features.Builtins()
	if err != nil {
		t.Fatal(err)
	}
	st, err := jsonl.New(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	svc := app.NewService(st, nil).WithRepos(map[string]string{"a": t.TempDir(), "b": t.TempDir(), "hidden": t.TempDir()})
	set := func(ids ...string) {
		svc.WithWorkspaces(map[string]workspace.Workspace{"team": {ID: "team", Repositories: ids}})
	}
	set()
	s, err := NewServer(svc, st, Config{Capabilities: reg, SessionToken: "manager"})
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	const path = "/api/capabilities/preview?zone=secure&workspace_id=team"
	const draft = `{"contract_version":1,"changes":{"stages":{"enabled":true}}}`
	call := func(url, body string, status int) CapabilityChange {
		t.Helper()
		req := httptest.NewRequest("POST", "http://localhost"+url, strings.NewReader(body))
		req.Header.Set("Origin", "http://localhost")
		req.Header.Set("X-Nerv-Token", "manager")
		req.Header.Set("Content-Type", "application/json")
		w := httptest.NewRecorder()
		s.ServeHTTP(w, req)
		var out CapabilityChange
		if w.Code != status || json.Unmarshal(w.Body.Bytes(), &out) != nil || out.Applied || strings.Contains(w.Body.String(), "hidden") {
			t.Fatal(w.Code, w.Body.String())
		}
		return out
	}
	call(path, `{"contract_version":1,"changes":{},"grants":["write"]}`, 400)
	call(path+"&workspace_id=another", draft, 400)
	call(strings.Replace(path, "team", "other", 1), draft, 403)
	if out := call("/api/setup/capabilities/preview?mode=workspace", draft, 200); out.Valid {
		t.Fatal("no repository")
	}
	generic := strings.Replace(draft, `"enabled":true`, `"enabled":true,"options":{"stage_kind":"generic"}`, 1)
	if !call(path, generic, 200).Valid {
		t.Fatal("generic requires no repository")
	}
	none := call(path, draft, 200)
	if none.Valid || len(none.Diagnostics) != 1 || none.Diagnostics[0].Field != "stage_kind" || none.Diagnostics[0].Message == "" || none.Features[3].EffectiveState != "blocked" {
		t.Fatal(none)
	}
	set("a")
	call(path, strings.Replace(draft, "{", `{"expected_revision":"`+none.Revision+`",`, 1), 409)
	if !call(path, draft, 200).Valid {
		t.Fatal("existing repository rejected")
	}
	pr := strings.Replace(draft, `"enabled":true`, `"enabled":true,"options":{"pr_automation":"enabled"}`, 1)
	if out := call(path, pr, 200); out.Valid || len(out.Diagnostics) == 0 || out.Diagnostics[0].Capability != "source_host.pull_request" {
		t.Fatal(out)
	}
	svc.WithProjects(map[string]delivery.Project{"stage": {WorkspaceID: "team", RepoID: "a", Zone: zone.Secure}})
	if call(path, generic, 200).Valid {
		t.Fatal("generic replaced software")
	}
	off := call(path, `{"contract_version":1,"changes":{"repo":{"enabled":false}}}`, 200)
	if off.Valid || len(off.Affected) != 2 || off.Features[3].DesiredState != "enabled" || off.Features[3].EffectiveState != "blocked" {
		t.Fatal(off)
	}
	svc.WithProjects(nil)
	set("a", "b")
	multi := call(path, draft, 200)
	if multi.Valid || len(multi.Diagnostics[0].Candidates) != 2 || multi.Diagnostics[0].Code != "provider_required" {
		t.Fatal(multi)
	}
	pinned := strings.Replace(draft, `"enabled":true`, `"enabled":true,"providers":{"repository.git":"repo:a"}`, 1)
	if !call(path, pinned, 200).Valid || call(path, draft, 200).Valid {
		t.Fatal("preview persisted selection")
	}
	svc.WithProjects(map[string]delivery.Project{
		"first":  {ProjectID: "first", WorkspaceID: "team", RepoID: "a", Zone: zone.Secure},
		"second": {ProjectID: "second", WorkspaceID: "team", RepoID: "b", Zone: zone.Secure},
	})
	if !call(path, draft, 200).Valid {
		t.Fatal("distinct saved targets require no new choice")
	}
	set("b")
	if call(path, draft, 200).Valid {
		t.Fatal("lost access to one saved target")
	}
	if call(path, strings.Replace(pinned, "repo:a", "repo:b", 1), 200).Valid {
		t.Fatal("new default hid a broken existing project binding")
	}
	svc.WithProjects(nil)
	if call(path, pinned, 200).Valid {
		t.Fatal("stale pin replaced silently")
	}
}
