package web

import (
	"encoding/json"
	"net/http/httptest"
	"path/filepath"
	"testing"
	"time"

	"github.com/sayaya1090/nerv/internal/adapter/store/jsonl"
	"github.com/sayaya1090/nerv/internal/app"
	"github.com/sayaya1090/nerv/internal/core/delivery"
	"github.com/sayaya1090/nerv/internal/core/workspace"
	"github.com/sayaya1090/nerv/internal/core/zone"
)

func TestWorkspaceReleaseSuggestions(t *testing.T) {
	st, err := jsonl.New(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	ws := workspace.Workspace{ID: "nerv", Name: "Nerv", Repositories: []string{"nerv", "other", "empty"}}
	svc := app.NewService(st, nil)
	svc.WithWorkspaces(map[string]workspace.Workspace{
		"nerv":    ws,
		"foreign": {ID: "foreign", Name: "Foreign", Repositories: []string{"nerv"}},
	})
	s, err := NewServer(svc, st, Config{SessionToken: "test-token", UserFile: filepath.Join(t.TempDir(), "users.json")})
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	base := "REL-" + time.Now().Format("2006.01.02")
	for _, row := range []struct{ ws, repo, id, version string }{
		{"nerv", "nerv", base, "v0.10.109"},
		{"foreign", "nerv", base + "-2", "v0.50.0"},
		{"nerv", "other", "OTHER", "v0.30.9"},
	} {
		r := delivery.Release{
			WorkspaceID: row.ws, TargetRepoID: row.repo, ReleaseID: row.id, Version: row.version, Zone: zone.Secure,
			TestSchedule: []delivery.TestMilestone{{MilestoneID: "check", Status: delivery.MilestonePending}},
			Deployment:   delivery.DeploymentPlan{RollbackRef: "base", CandidateSHA: "abcdef1234", Environment: delivery.EnvProduction},
		}
		if _, err := svc.PlanRelease(t.Context(), r); err != nil {
			t.Fatal(err)
		}
	}
	for _, tc := range []struct{ repo, version, id string }{
		{"", "v0.10.110", base + "-2"},
		{"nerv", "v0.10.110", base + "-2"},
		{"other", "v0.30.10", base},
		{"empty", "v0.1.0", base},
	} {
		t.Run("repo="+tc.repo, func(t *testing.T) {
			req := httptest.NewRequest("GET", "/api/releases?zone=secure&repo_id="+tc.repo, nil)
			w := httptest.NewRecorder()
			s.serveScopedReleases(w, req, zone.Secure, &ws, &workspaceRequestContext{zone: zone.Secure})
			var data struct {
				releaseSuggestion
				ByRepo map[string]releaseSuggestion `json:"release_suggestions"`
			}
			if err := json.Unmarshal(w.Body.Bytes(), &data); err != nil || w.Code != 200 {
				t.Fatalf("%v %s", err, w.Body.String())
			}
			if data.Version != tc.version || data.ID != tc.id || data.ByRepo["nerv"].Version != "v0.10.110" || data.ByRepo["other"].Version != "v0.30.10" {
				t.Fatalf("wrong scoped suggestions: %+v", data)
			}
		})
	}
}
