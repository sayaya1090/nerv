package web_test

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/sayaya1090/nerv/internal/adapter/config"
	"github.com/sayaya1090/nerv/internal/adapter/connector"
	"github.com/sayaya1090/nerv/internal/adapter/store/jsonl"
	"github.com/sayaya1090/nerv/internal/adapter/web"
	"github.com/sayaya1090/nerv/internal/app"
	"github.com/sayaya1090/nerv/internal/core/caseflow"
	"github.com/sayaya1090/nerv/internal/core/delivery"
	"github.com/sayaya1090/nerv/internal/core/ledger"
	"github.com/sayaya1090/nerv/internal/core/zone"
	"github.com/sayaya1090/nerv/internal/port"
)

func setupSlowReleaseTestServer(t *testing.T, apiDelay time.Duration) (*web.Server, *atomic.Int32, *atomic.Int32, func()) {
	t.Helper()
	ctx := context.Background()
	st, err := jsonl.New(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	svc := app.NewService(st, nil)

	var prCalls atomic.Int32
	var ciCalls atomic.Int32
	ghMock := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if apiDelay > 0 {
			time.Sleep(apiDelay)
		}
		w.Header().Set("Content-Type", "application/json")
		switch {
		case strings.Contains(r.URL.Path, "/pulls/"):
			prCalls.Add(1)
			_, _ = w.Write([]byte(`{"number":101,"title":"Test PR","html_url":"https://github.com/acme/nerv/pull/101","state":"closed","merged":true,"draft":false,"head":{"ref":"nerv/case-1","sha":"abc1234"},"base":{"ref":"main"}}`))
		case strings.Contains(r.URL.Path, "/actions/runs") || strings.Contains(r.URL.Path, "/check-runs"):
			ciCalls.Add(1)
			_, _ = w.Write([]byte(`{"workflow_runs":[{"id":555,"name":"CI","path":".github/workflows/ci.yml","status":"completed","conclusion":"success","head_sha":"deadbeef1234","html_url":"https://github.com/acme/nerv/actions/runs/555"}]}`))
		default:
			_, _ = w.Write([]byte(`{}`))
		}
	}))

	t.Setenv("TEST_GH_REL_CACHE_TOKEN", "ghs_rel_cache")
	ghConn, err := connector.NewExternalConnector(config.IntegrationProfile{
		Name:       "gh-nerv",
		Provider:   "github",
		Zone:       zone.Secure,
		APIBaseURL: ghMock.URL,
		Repo:       "acme/nerv",
		AuthEnv:    "TEST_GH_REL_CACHE_TOKEN",
	}, true)
	if err != nil {
		ghMock.Close()
		t.Fatal(err)
	}
	svc.WithConnectors(map[string]port.ExternalConnector{"gh-nerv": ghConn})

	// Create 3 cases with linked PRs for an active release, and 1 case with a PR for an already-released release.
	for _, tc := range []struct {
		cid string
		pr  int
	}{
		{"CASE-ACT-1", 101},
		{"CASE-ACT-2", 102},
		{"CASE-ACT-3", 103},
		{"CASE-DONE-1", 201},
	} {
		if _, err := svc.OpenCase(ctx, tc.cid, "Goal "+tc.cid, zone.Secure, 30, 1.0); err != nil {
			ghMock.Close()
			t.Fatal(err)
		}
		prPayload, _ := json.Marshal(caseflow.CasePullRequest{
			Connector:  "gh-nerv",
			Repo:       "acme/nerv",
			Number:     tc.pr,
			URL:        "https://github.com/acme/nerv/pull/101",
			HeadBranch: "nerv/" + tc.cid,
			BaseBranch: "main",
			HeadSHA:    "abc1234",
			Title:      "PR " + tc.cid,
		})
		if _, err := st.AppendCase(ctx, tc.cid, ledger.Event{
			Type:   ledger.CasePRLinked,
			CaseID: tc.cid,
			Zone:   zone.Secure,
			Actor:  ledger.Actor{Kind: "coordinator", ID: "auto_pr"},
			Data:   prPayload,
		}); err != nil {
			ghMock.Close()
			t.Fatal(err)
		}
	}

	// Active release (planning) with 3 included cases + candidate SHA
	if _, err := svc.PlanRelease(ctx, delivery.Release{
		ReleaseID:     "REL-ACTIVE-1",
		ReleaseBranch: "none",
		Version:       "v1.2.0",
		Title:         "Active Release",
		Zone:          zone.Secure,
		IncludedCases: []string{"CASE-ACT-1", "CASE-ACT-2", "CASE-ACT-3"},
		TestSchedule: []delivery.TestMilestone{
			{MilestoneID: "ci-unit", Title: "CI Unit", Status: delivery.MilestonePending},
		},
		Deployment: delivery.DeploymentPlan{
			Environment:  "staging",
			Strategy:     "rolling",
			RollbackRef:  "v1.0.0",
			Connector:    "gh-nerv",
			CandidateSHA: "deadbeef1234",
		},
	}); err != nil {
		ghMock.Close()
		t.Fatal(err)
	}

	// Finalized release (released) — should NOT trigger live PR/CI probes
	if _, err := svc.PlanRelease(ctx, delivery.Release{
		ReleaseID:     "REL-DONE-1",
		ReleaseBranch: "none",
		Version:       "v1.1.0",
		Title:         "Already Released",
		Zone:          zone.Secure,
		IncludedCases: []string{"CASE-DONE-1"},
		TestSchedule: []delivery.TestMilestone{
			{MilestoneID: "ci-unit", Title: "CI Unit", Status: delivery.MilestonePassed},
		},
		Deployment: delivery.DeploymentPlan{
			Environment:  "staging",
			Strategy:     "rolling",
			RollbackRef:  "v1.0.0",
			Connector:    "gh-nerv",
			CandidateSHA: "oldsha9999",
		},
	}); err != nil {
		ghMock.Close()
		t.Fatal(err)
	}
	if _, err := svc.DeployRelease(ctx, "REL-DONE-1", "oldsha9999"); err != nil {
		ghMock.Close()
		t.Fatal(err)
	}

	prCalls.Store(0)
	ciCalls.Store(0)
	srv, err := web.NewServer(svc, st, web.Config{SessionToken: "mgr-tok", OpenToken: "open-tok"})
	if err != nil {
		ghMock.Close()
		t.Fatal(err)
	}
	cleanup := func() {
		srv.Close()
		ghMock.Close()
	}
	return srv, &prCalls, &ciCalls, cleanup
}

func TestReleaseExternalCacheSkipsFinalizedAndCachesActiveReleases(t *testing.T) {
	srv, prCalls, ciCalls, cleanup := setupSlowReleaseTestServer(t, 40*time.Millisecond)
	defer cleanup()

	get := func(path string) (int, map[string]any) {
		req := httptest.NewRequest(http.MethodGet, "http://127.0.0.1"+path, nil)
		req.Header.Set("X-Nerv-Token", "mgr-tok")
		rec := httptest.NewRecorder()
		srv.ServeHTTP(rec, req)
		var body map[string]any
		_ = json.Unmarshal(rec.Body.Bytes(), &body)
		return rec.Code, body
	}

	// 1. First sync request probes ONLY the active release (3 PRs in parallel + CI), skipping REL-DONE-1!
	code, _ := get("/api/releases?zone=secure")
	if code != http.StatusOK {
		t.Fatalf("expected 200, got %d", code)
	}
	firstPR := prCalls.Load()
	firstCI := ciCalls.Load()
	if firstPR != 3 {
		t.Fatalf("expected exactly 3 PR calls for REL-ACTIVE-1 (skipping finalized REL-DONE-1), got %d", firstPR)
	}
	if firstCI < 1 {
		t.Fatalf("expected >=1 CI call for REL-ACTIVE-1, got %d", firstCI)
	}

	// 2. Second request within TTL MUST hit cache (0 additional external API calls).
	code2, _ := get("/api/releases?zone=secure")
	if code2 != http.StatusOK {
		t.Fatalf("expected 200, got %d", code2)
	}
	if prCalls.Load() != firstPR || ciCalls.Load() != firstCI {
		t.Fatalf("expected cached response with 0 new calls; PR %d->%d, CI %d->%d", firstPR, prCalls.Load(), firstCI, ciCalls.Load())
	}

	// 3. Explicit refresh=1 bypasses cache and re-fetches active release.
	code3, _ := get("/api/releases?zone=secure&refresh=1")
	if code3 != http.StatusOK {
		t.Fatalf("expected 200, got %d", code3)
	}
	if prCalls.Load() != firstPR+3 {
		t.Fatalf("expected refresh=1 to re-fetch 3 PRs, got %d (was %d)", prCalls.Load(), firstPR)
	}
}

func TestReleaseExternalCacheAsyncSWRReturnsImmediatelyAndRefreshesInBackground(t *testing.T) {
	srv, _, _, cleanup := setupSlowReleaseTestServer(t, 120*time.Millisecond)
	defer cleanup()

	get := func(path string) (int, map[string]any, time.Duration) {
		t0 := time.Now()
		req := httptest.NewRequest(http.MethodGet, "http://127.0.0.1"+path, nil)
		req.Header.Set("X-Nerv-Token", "mgr-tok")
		rec := httptest.NewRecorder()
		srv.ServeHTTP(rec, req)
		var body map[string]any
		_ = json.Unmarshal(rec.Body.Bytes(), &body)
		return rec.Code, body, time.Since(t0)
	}

	// Cold async=1 request must return immediately (< 100ms despite 120ms external API delay) with external_refreshing=true.
	code, body, elapsed := get("/api/releases?zone=secure&async=1")
	if code != http.StatusOK {
		t.Fatalf("expected 200, got %d", code)
	}
	if elapsed >= 100*time.Millisecond {
		t.Fatalf("expected immediate async response (<100ms), took %v", elapsed)
	}
	if refreshing, _ := body["external_refreshing"].(bool); !refreshing {
		t.Fatalf("expected external_refreshing=true on cold async request, got %v", body["external_refreshing"])
	}

	// Wait for background SWR refresh to populate cache and clear external_refreshing.
	var (
		code2    int
		body2    map[string]any
		elapsed2 time.Duration
	)
	deadline := time.Now().Add(3 * time.Second)
	for time.Now().Before(deadline) {
		code2, body2, elapsed2 = get("/api/releases?zone=secure&async=1")
		if refreshing, _ := body2["external_refreshing"].(bool); !refreshing {
			break
		}
		time.Sleep(25 * time.Millisecond)
	}
	if code2 != http.StatusOK {
		t.Fatalf("expected 200, got %d", code2)
	}
	if elapsed2 >= 100*time.Millisecond {
		t.Fatalf("expected cached async response (<100ms), took %v", elapsed2)
	}
	if refreshing, _ := body2["external_refreshing"].(bool); refreshing {
		t.Fatalf("expected external_refreshing=false after background refresh completed")
	}
	rels, _ := body2["releases"].([]any)
	foundPR := false
	for _, raw := range rels {
		m, _ := raw.(map[string]any)
		relObj, _ := m["release"].(map[string]any)
		if relObj["release_id"] == "REL-ACTIVE-1" && m["pr_report"] != nil {
			foundPR = true
		}
	}
	if !foundPR {
		t.Fatalf("expected REL-ACTIVE-1 to include cached pr_report after background refresh")
	}
}
