package web

import (
	"encoding/json"
	"fmt"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"

	"github.com/sayaya1090/nerv/internal/adapter/config"
	"github.com/sayaya1090/nerv/internal/adapter/store/jsonl"
	"github.com/sayaya1090/nerv/internal/app"
)

// No feature metadata or optional payload is needed to bootstrap a node
// and add another workspace. Exercise the actual v1 handlers and reload.
func TestOnboardingWithoutOptionalFeatures(t *testing.T) {
	state := t.TempDir()
	path := filepath.Join(t.TempDir(), "nerv.toml")
	st, err := jsonl.New(state)
	if err != nil {
		t.Fatal(err)
	}
	svc := app.NewService(st, nil).WithDeploymentTier("hybrid-zones")
	s, err := NewServer(svc, st, Config{
		SessionToken: "manager", UserFile: filepath.Join(state, "users.json"),
		ConfigPath: path, StateDir: state, EnableBootstrap: true,
	})
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	for _, step := range []struct{ route, id, header, token string }{
		{"/api/setup/apply", "first", setupTokenHeader, s.InitialSetupToken()},
		{"/api/workspaces/provision", "second", "X-Nerv-Token", "manager"},
	} {
		for _, dry := range []bool{true, false} {
			body := fmt.Sprintf(`{"onboarding_version":1,"dry_run":%t,"workspace":{"workspace_id":%q,"name":%q}}`, dry, step.id, step.id)
			req := httptest.NewRequest("POST", "http://127.0.0.1"+step.route, strings.NewReader(body))
			req.Header.Set("Content-Type", "application/json")
			req.Header.Set("Origin", "http://127.0.0.1")
			req.Header.Set(step.header, step.token)
			w := httptest.NewRecorder()
			s.ServeHTTP(w, req)
			var result struct {
				Version   int               `json:"onboarding_version"`
				Valid     bool              `json:"valid"`
				Readiness string            `json:"readiness"`
				Results   []json.RawMessage `json:"stage_results"`
			}
			if w.Code != 200 || json.Unmarshal(w.Body.Bytes(), &result) != nil ||
				result.Version != 1 || (dry && !result.Valid) ||
				result.Readiness != "not_applicable" || result.Results == nil || len(result.Results) != 0 {
				t.Fatalf("%s dry=%t status=%d result=%+v", step.route, dry, w.Code, result)
			}
		}
	}
	cfg, err := config.Load(path)
	if err != nil {
		t.Fatal(err)
	}
	for _, id := range []string{"first", "second"} {
		ws, ok := cfg.Workspaces[id]
		if !ok || len(ws.Repositories)+len(ws.Seats) != 0 {
			t.Fatalf("unexpected workspace %s", id)
		}
	}
	if len(cfg.Repos)+len(cfg.Integrations)+len(cfg.Projects)+len(cfg.Endpoints)+len(cfg.Vaults) != 0 {
		t.Fatal("unselected resources were provisioned")
	}
}
