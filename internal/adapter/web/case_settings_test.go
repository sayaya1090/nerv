package web_test

import (
	"bytes"
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"sync/atomic"
	"testing"

	"github.com/sayaya1090/nerv/internal/adapter/config"
	"github.com/sayaya1090/nerv/internal/adapter/store/jsonl"
	"github.com/sayaya1090/nerv/internal/adapter/web"
	"github.com/sayaya1090/nerv/internal/app"
	"github.com/sayaya1090/nerv/internal/core/delivery"
	"github.com/sayaya1090/nerv/internal/core/ledger"
	"github.com/sayaya1090/nerv/internal/core/workspace"
	"github.com/sayaya1090/nerv/internal/core/zone"
	"github.com/sayaya1090/nerv/internal/port"
)

type settingsAuditStore struct {
	*jsonl.Store
	conflict atomic.Bool
}

func (st *settingsAuditStore) AppendCaseIfSeq(ctx context.Context, id string, seq int64, events ...ledger.Event) ([]int64, error) {
	if len(events) > 0 && events[0].Type == ledger.CaseProjectSettings && st.conflict.Swap(false) {
		return nil, port.ErrLedgerSeqConflict
	}
	return st.Store.AppendCaseIfSeq(ctx, id, seq, events...)
}

func TestCaseProjectSettingsHTTP(t *testing.T) {
	root := t.TempDir()
	path := filepath.Join(root, "settings.toml")
	cfg := &config.Config{Repos: map[string]string{"repo": root}, Workspaces: map[string]workspace.Workspace{"team": {ID: "team", Name: "Team", Repositories: []string{"repo"}, Projects: map[string]workspace.Project{"app": {ID: "app", Name: "App", Repositories: []string{"repo"}, Targets: []string{"build"}}}}}, Projects: map[string]delivery.Project{"build": delivery.NormalizeProject(delivery.Project{ProjectID: "build", Name: "Build", WorkspaceID: "team", RepoID: "repo", Zone: zone.Secure})}}
	if err := config.SaveAtomic(path, cfg); err != nil {
		t.Fatal(err)
	}
	cfg, err := config.Load(path)
	if err != nil {
		t.Fatal(err)
	}
	rawStore, err := jsonl.New(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	store := &settingsAuditStore{Store: rawStore}
	svc := app.NewService(store, nil).WithRepos(cfg.Repos).WithProjects(cfg.Projects)
	svc.WithWorkspaces(cfg.Workspaces)
	c, err := svc.OpenCaseWithOptions(t.Context(), app.OpenCaseOptions{ID: "CASE-1336", Zone: zone.Secure, WorkspaceID: "team", ProjectID: "app", Goal: "test", MaxMinutes: 20, MaxCostUSD: 1})
	if err != nil {
		t.Fatal(err)
	}
	srv, err := web.NewServer(svc, store, web.Config{SessionToken: "manager", OpenToken: "viewer", ConfigPath: path})
	if err != nil {
		t.Fatal(err)
	}
	defer srv.Close()
	var state app.SettingsView
	call := func(token, ws string, cmd app.SettingsCommand, status int) {
		t.Helper()
		method := "GET"
		if cmd.Action != "" {
			method = "POST"
			cmd.Revision = state.Revision
			cmd.Reason = "reviewed"
		}
		raw, _ := json.Marshal(cmd)
		r := httptest.NewRequest(method, "http://127.0.0.1:8570/api/cases/"+c.ID+"/project-settings?zone=secure&workspace_id="+ws, bytes.NewReader(raw))
		r.Header.Set("Authorization", "Bearer "+token)
		r.Header.Set("Content-Type", "application/json")
		w := httptest.NewRecorder()
		srv.ServeHTTP(w, r)
		if w.Code != status {
			t.Fatalf("%s %d %s", cmd.Action, w.Code, w.Body.String())
		}
		if status == 200 {
			state = app.SettingsView{}
			if err := json.Unmarshal(w.Body.Bytes(), &state); err != nil {
				t.Fatal(err)
			}
		}
	}
	call("viewer", "team", app.SettingsCommand{}, 403)
	call("manager", "other", app.SettingsCommand{}, 403)
	call("manager", "team", app.SettingsCommand{}, 200)
	call("manager", "team", app.SettingsCommand{Action: "grant", Fields: []string{"stages"}}, 200)
	state.Stages[0].Name = "New build"
	call("manager", "team", app.SettingsCommand{Action: "preview", Stages: state.Stages}, 200)
	id := state.Pending.ID
	// Simulate cancellation racing the final conditional append. Both the
	// original bytes and the live catalog must survive the failed publication.
	original, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	store.conflict.Store(true)
	call("manager", "team", app.SettingsCommand{Action: "apply", Proposal: id}, 409)
	disk, err := os.ReadFile(path)
	live, _ := svc.GetProject("build", zone.Secure)
	if err != nil || !bytes.Equal(original, disk) || live.Name != "Build" {
		t.Fatal("failed audit changed configuration", err)
	}

	call("manager", "team", app.SettingsCommand{Action: "apply", Proposal: id}, 200)
	check := func(name string) {
		t.Helper()
		disk, err := config.Load(path)
		live, _ := svc.GetProject("build", zone.Secure)
		if err != nil || disk.Projects["build"].Name != name || live.Name != name {
			t.Fatal(err, live)
		}
	}
	check("New build")
	call("manager", "team", app.SettingsCommand{Action: "restore", Proposal: id}, 200)
	call("manager", "team", app.SettingsCommand{Action: "apply", Proposal: state.Pending.ID}, 200)
	check("Build")

	// Stage creation, dependency order and restoration must survive TOML reload.
	call("manager", "team", app.SettingsCommand{Action: "grant", Fields: []string{"stages", "milestones", "dependencies"}}, 200)
	extra := app.StageSetting{ID: "stage", Name: "Stage", Repo: "repo", Upstream: []string{"build"}, Checks: []app.StageCheck{{ID: "review", Title: "Review", Mode: "manual"}}}
	call("manager", "team", app.SettingsCommand{Action: "preview", Stages: append(state.Stages, extra)}, 200)
	added := state.Pending.ID
	call("manager", "team", app.SettingsCommand{Action: "apply", Proposal: added}, 200)
	updated, err := config.Load(path)
	if err != nil || len(updated.Workspaces["team"].Projects["app"].Targets) != 2 || len(updated.Projects["stage"].UpstreamTargets) != 1 {
		t.Fatal("stage not persisted", err)
	}
	call("manager", "team", app.SettingsCommand{Action: "restore", Proposal: added}, 200)
	call("manager", "team", app.SettingsCommand{Action: "apply", Proposal: state.Pending.ID}, 200)
	if _, ok := svc.GetProject("stage", zone.Secure); ok {
		t.Fatal("restore left an added stage")
	}

	// The Go-only suite does not require Node or a browser. Opt in after npm ci
	// in clients/web/ui/test to exercise the live endpoint from Chromium.
	if os.Getenv("NERV_TEST_SETTINGS_BROWSER") == "1" {
		call("manager", "team", app.SettingsCommand{Action: "grant", Fields: []string{"release_policy"}}, 200)
		state.Stages[0].Prefix = "rel/"
		call("manager", "team", app.SettingsCommand{Action: "preview", Stages: state.Stages}, 200)
		ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if r.URL.Path == "/" {
				w.Header().Set("Content-Type", "text/html")
				_, _ = w.Write([]byte("<main></main>"))
				return
			}
			srv.ServeHTTP(w, r)
		}))
		defer ts.Close()
		cmd := exec.CommandContext(t.Context(), "node", "case-project-settings-live.cjs", ts.URL)
		cmd.Dir = "../../../clients/web/ui/test"
		if out, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("%v %s", err, out)
		}
		call("manager", "team", app.SettingsCommand{}, 200)
		if state.Pending != nil || state.Stages[0].Prefix != "rel/" || len(state.Fields) != 0 {
			t.Fatal("browser changes were not committed")
		}
	}
}
