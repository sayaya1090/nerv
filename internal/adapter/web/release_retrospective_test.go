package web_test

import (
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/sayaya1090/nerv/internal/adapter/config"
	"github.com/sayaya1090/nerv/internal/adapter/connector"
	"github.com/sayaya1090/nerv/internal/adapter/store/jsonl"
	"github.com/sayaya1090/nerv/internal/adapter/web"
	"github.com/sayaya1090/nerv/internal/app"
	"github.com/sayaya1090/nerv/internal/core/delivery"
	"github.com/sayaya1090/nerv/internal/core/ledger"
	"github.com/sayaya1090/nerv/internal/core/zone"
	"github.com/sayaya1090/nerv/internal/port"
)

func TestReleaseRetrospectiveHTTP(t *testing.T) {
	ctx := t.Context()
	sha := strings.Repeat("a", 40)
	api := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != "GET" {
			t.Errorf("unexpected method %s", r.Method)
		}
		switch r.URL.Path {
		case "/repos/acme/nerv/git/ref/tags/v2":
			fmt.Fprintf(w, `{"ref":"refs/tags/v2","object":{"type":"commit","sha":"%s"}}`, sha)
		case "/repos/acme/nerv/releases/tags/v2":
			json.NewEncoder(w).Encode(map[string]string{"tag_name": "v2", "body": "| **비교 범위** | `v1...aaaaaaaa` |"})
		default:
			t.Errorf("unexpected path %s", r.URL.Path)
			w.WriteHeader(400)
		}
	}))
	defer api.Close()
	gh, err := connector.NewExternalConnector(config.IntegrationProfile{Name: "read", Provider: "github", Repo: "acme/nerv", Zone: zone.Secure, APIBaseURL: api.URL}, true)
	if err != nil {
		t.Fatal(err)
	}
	st, err := jsonl.New(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	svc := app.NewService(st, nil).WithDeploymentTier("hybrid-zones").WithConnectors(map[string]port.ExternalConnector{"read": gh}).WithProjects(map[string]delivery.Project{"prod": {Zone: zone.Secure, RepoID: "nerv", DefaultEnvironment: delivery.EnvProduction, RollbackRefPolicy: "last_deployed_tag"}})
	rel := delivery.Release{ReleaseID: "REL-RETRO", TargetRepoID: "nerv", ProjectID: "prod", Version: "v2", State: delivery.ReleaseReleased, Zone: zone.Secure, Deployment: delivery.DeploymentPlan{CandidateSHA: sha, Connector: "read", RollbackRef: "v0", Environment: delivery.EnvProduction, DeployedAt: "2026-12-28T00:00:00Z"}}
	raw, _ := json.Marshal(rel)
	if _, err = st.AppendGlobal(ctx, zone.Secure, ledger.Event{Type: ledger.ReleasePlanned, Zone: zone.Secure, Data: raw}); err != nil {
		t.Fatal(err)
	}
	srv, err := web.NewServer(svc, st, web.Config{SessionToken: "test-manager"})
	if err != nil {
		t.Fatal(err)
	}
	req := httptest.NewRequest("GET", "http://127.0.0.1/api/releases?zone=secure&retrospective=REL-RETRO", nil)
	req.Header.Set("X-Nerv-Token", "test-manager")
	w := httptest.NewRecorder()
	srv.ServeHTTP(w, req)
	var got app.ReleaseRetrospective
	if w.Code != 200 || json.Unmarshal(w.Body.Bytes(), &got) != nil || got.Remote.Status != "match" || got.Remote.NotesBase != "v1" || got.PlannedRef != "v0" || len(got.Next) != 1 || got.Next[0].Ref != sha || got.Next[0].Basis.Reason != "repository_unavailable" {
		t.Fatalf("unexpected response %d %.1200s", w.Code, w.Body.String())
	}
}
