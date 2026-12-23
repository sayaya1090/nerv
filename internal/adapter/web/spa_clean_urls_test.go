package web_test

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"testing/fstest"

	"github.com/sayaya1090/nerv/internal/adapter/store/jsonl"
	"github.com/sayaya1090/nerv/internal/adapter/web"
	"github.com/sayaya1090/nerv/internal/app"
)

func TestSPACleanURLs_SubviewRoutesServeIndexHTML(t *testing.T) {
	st, err := jsonl.New(t.TempDir())
	if err != nil {
		t.Fatalf("jsonl.New: %v", err)
	}
	svc := app.NewService(st, nil)
	staticFS := fstest.MapFS{
		"index.html":            {Data: []byte("<!doctype html><html><body>NERV_SPA_SHELL</body></html>")},
		"hub/hub.nocache.js":    {Data: []byte("/* hub module */")},
		"seats/seats.nocache.js": {Data: []byte("/* seats module */")},
	}
	srv, err := web.NewServer(svc, st, web.Config{
		SessionToken: "mgr-tok",
		StaticFS:     staticFS,
	})
	if err != nil {
		t.Fatalf("NewServer: %v", err)
	}

	spaRoutes := []string{
		"/hub",
		"/hub/docs/guide.md",
		"/hub/docs%2Fguide.md?v=2",
		"/hub/report-1?v=1&ws=nerv",
		"/companions",
		"/companions/agy",
		"/companions/agy/edit",
		"/companions/Gemini%204%20Neon/edit?ws=nerv",
		"/seats/agy",
		"/seats/agy/edit",
		"/seats/Gemini%204%20Neon/edit?ws=nerv",
		"/projects",
		"/projects/new",
		"/projects/proj-1/edit",
		"/projects/proj-1/edit?ws=nerv",
		"/cases/CASE-NERV-304?tab=runs",
		"/cases/CASE-NERV-304?tab=plan",
		"/cases/CASE-NERV-304?tab=advanced",
		"/releases/REL-1?milestone=ms-1",
	}
	for _, route := range spaRoutes {
		req := httptest.NewRequest(http.MethodGet, "http://127.0.0.1"+route, nil)
		req.Header.Set("Accept", "text/html,application/xhtml+xml")
		rec := httptest.NewRecorder()
		srv.ServeHTTP(rec, req)
		if rec.Code != http.StatusOK {
			t.Fatalf("GET %s (text/html): expected 200, got %d (%s)", route, rec.Code, rec.Body.String())
		}
		if ct := rec.Header().Get("Content-Type"); !strings.Contains(ct, "text/html") {
			t.Fatalf("GET %s: expected text/html content-type, got %q", route, ct)
		}
		if cc := rec.Header().Get("Cache-Control"); cc != "no-store" {
			t.Fatalf("GET %s: expected Cache-Control no-store, got %q", route, cc)
		}
		if !strings.Contains(rec.Body.String(), "NERV_SPA_SHELL") {
			t.Fatalf("GET %s: expected SPA shell HTML, got %q", route, rec.Body.String())
		}
	}

	// Static module assets must still serve as JS, not index.html.
	assetReq := httptest.NewRequest(http.MethodGet, "http://127.0.0.1/hub/hub.nocache.js", nil)
	assetReq.Header.Set("Accept", "*/*")
	assetRec := httptest.NewRecorder()
	srv.ServeHTTP(assetRec, assetReq)
	if assetRec.Code != http.StatusOK || !strings.Contains(assetRec.Body.String(), "hub module") {
		t.Fatalf("GET /hub/hub.nocache.js: expected JS asset, got %d %q", assetRec.Code, assetRec.Body.String())
	}

	// Non-HTML JSON requests to clean URLs must return 404 (not index.html).
	jsonReq := httptest.NewRequest(http.MethodGet, "http://127.0.0.1/seats/agy/edit", nil)
	jsonReq.Header.Set("Accept", "application/json")
	jsonRec := httptest.NewRecorder()
	srv.ServeHTTP(jsonRec, jsonReq)
	if jsonRec.Code != http.StatusNotFound {
		t.Fatalf("GET /seats/agy/edit (application/json): expected 404, got %d", jsonRec.Code)
	}

	// Unknown /api/* paths must still return 404 JSON even with Accept: text/html.
	apiReq := httptest.NewRequest(http.MethodGet, "http://127.0.0.1/api/nonexistent", nil)
	apiReq.Header.Set("Accept", "text/html")
	apiReq.Header.Set("X-Nerv-Token", "mgr-tok")
	apiRec := httptest.NewRecorder()
	srv.ServeHTTP(apiRec, apiReq)
	if apiRec.Code != http.StatusNotFound {
		t.Fatalf("GET /api/nonexistent: expected 404, got %d", apiRec.Code)
	}
}

func TestSPACleanURLs_WithBasePath(t *testing.T) {
	st, err := jsonl.New(t.TempDir())
	if err != nil {
		t.Fatalf("jsonl.New: %v", err)
	}
	svc := app.NewService(st, nil)
	staticFS := fstest.MapFS{
		"index.html": {Data: []byte("<!doctype html><html><head></head><body>NERV_SPA_BASE</body></html>")},
	}
	srv, err := web.NewServer(svc, st, web.Config{
		SessionToken: "mgr-tok",
		StaticFS:     staticFS,
		BasePath:     "/nerv",
	})
	if err != nil {
		t.Fatalf("NewServer: %v", err)
	}

	for _, route := range []string{
		"/nerv/hub/doc-1?v=2",
		"/nerv/seats/agy/edit",
		"/nerv/projects/new",
		"/nerv/projects/proj-1/edit",
		"/nerv/cases/CASE-1?tab=runs",
		"/nerv/releases/REL-1?milestone=ms-1",
	} {
		req := httptest.NewRequest(http.MethodGet, "http://127.0.0.1"+route, nil)
		req.Header.Set("Accept", "text/html")
		rec := httptest.NewRecorder()
		srv.ServeHTTP(rec, req)
		if rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), "NERV_SPA_BASE") {
			t.Fatalf("GET %s: expected 200 SPA shell, got %d %q", route, rec.Code, rec.Body.String())
		}
	}
}
