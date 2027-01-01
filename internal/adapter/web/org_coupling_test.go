package web

import (
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/sayaya1090/nerv/internal/adapter/declass"
	"github.com/sayaya1090/nerv/internal/adapter/store/jsonl"
	"github.com/sayaya1090/nerv/internal/app"
)

func TestHandleTelemetryOrgCoupling_AuthAndValidation(t *testing.T) {
	t.Parallel()
	st, err := jsonl.New(t.TempDir())
	if err != nil {
		t.Fatalf("open store: %v", err)
	}
	svc := app.NewService(st, declass.New())
	srv, err := NewServer(svc, st, Config{
		SessionToken: "sec-tok",
		OpenToken:    "open-tok",
		StaticRoot:   t.TempDir(),
	})
	if err != nil {
		t.Fatalf("NewServer: %v", err)
	}

	// 1. Open viewer cannot query zone=secure
	req := httptest.NewRequest(http.MethodGet, "/api/telemetry/org-coupling?zone=secure", nil)
	req.Host = "127.0.0.1:18180"
	req.Header.Set("X-Nerv-Token", "open-tok")
	rec := httptest.NewRecorder()
	srv.ServeHTTP(rec, req)
	if rec.Code != http.StatusNotFound {
		t.Fatalf("open viewer on zone=secure: got %d, want 404", rec.Code)
	}

	// 2. A valid viewer cannot use a node or open-zone fallback.
	req2 := httptest.NewRequest(http.MethodGet, "/api/telemetry/org-coupling?zone=open", nil)
	req2.Host = "127.0.0.1:18180"
	req2.Header.Set("X-Nerv-Token", "open-tok")
	rec2 := httptest.NewRecorder()
	srv.ServeHTTP(rec2, req2)
	if rec2.Code != http.StatusNotFound {
		t.Fatalf("open coupling: %d", rec2.Code)
	}
	// 3. Invalid window_days cannot revive the retired endpoint
	req3 := httptest.NewRequest(http.MethodGet, "/api/telemetry/org-coupling?zone=secure&window_days=-5", nil)
	req3.Host = "127.0.0.1:18180"
	req3.Header.Set("X-Nerv-Token", "sec-tok")
	rec3 := httptest.NewRecorder()
	srv.ServeHTTP(rec3, req3)
	if rec3.Code != http.StatusNotFound {
		t.Fatalf("invalid window_days: got %d, want 404", rec3.Code)
	}
}

func assertOrgRoutesAbsent(t *testing.T, s *Server, state string, spaces ...string) {
	t.Helper()
	for _, path := range []string{"/api/telemetry/org-coupling", "/api/telemetry/org-impact", "/api/org-optimization/diagnose"} {
		method := "GET"
		if path == "/api/org-optimization/diagnose" {
			method = "POST"
		}
		for _, spec := range append(HTTPRouteSpecs(), s.RouteSpecs()...) {
			if spec.Path == path {
				t.Fatalf("registered %s %s", spec.Method, path)
			}
		}
		for _, ws := range spaces {
			for _, header := range []bool{false, true} {
				r := httptest.NewRequest(method, "https://localhost"+path+"?zone=secure&workspace_id="+ws, nil)
				r.Header.Set("X-Nerv-Token", "mgr")
				r.Header.Set("Origin", "https://localhost")
				if header {
					r.Header.Set("X-Nerv-Workspace", ws)
				}
				_, pattern := s.mux.Handler(r)
				w := httptest.NewRecorder()
				s.ServeHTTP(w, r)
				if pattern == path || pattern == method+" "+path || w.Code != 404 {
					t.Fatalf("%s %s %s header=%t pattern=%q got=%d", state, ws, path, header, pattern, w.Code)
				}
			}
		}
		t.Logf("routes state=%s %s %s registered=[] spaces=%v query=404 header=404", state, method, path, spaces)
	}
}
