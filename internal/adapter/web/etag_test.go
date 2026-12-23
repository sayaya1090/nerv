package web

import (
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/sayaya1090/nerv/internal/adapter/store/jsonl"
	"github.com/sayaya1090/nerv/internal/app"
)

func TestETagMatchesHelper(t *testing.T) {
	etag := `W/"abcdef0123456789abcdef0123456789"`
	if !etagMatches(etag, etag) {
		t.Fatalf("expected exact weak ETag to match")
	}
	if !etagMatches(`"abcdef0123456789abcdef0123456789"`, etag) {
		t.Fatalf("expected strong form to weak-match weak ETag")
	}
	if !etagMatches(`"other", W/"abcdef0123456789abcdef0123456789"`, etag) {
		t.Fatalf("expected comma-separated If-None-Match to match")
	}
	if !etagMatches("*", etag) {
		t.Fatalf("expected wildcard * to match")
	}
	if etagMatches(`W/"different"`, etag) {
		t.Fatalf("expected different ETag not to match")
	}
	if etagMatches("", etag) {
		t.Fatalf("expected empty If-None-Match not to match")
	}
}

func TestWriteETagJSONReturns304OnMatch(t *testing.T) {
	payload := map[string]any{"items": []string{"a", "b"}, "count": 2}

	rec1 := httptest.NewRecorder()
	req1 := httptest.NewRequest(http.MethodGet, "/api/test", nil)
	writeETagJSON(rec1, req1, payload)
	if rec1.Code != http.StatusOK {
		t.Fatalf("first request status = %d, want 200", rec1.Code)
	}
	etag := rec1.Header().Get("ETag")
	if etag == "" {
		t.Fatalf("expected non-empty ETag header")
	}
	if cc := rec1.Header().Get("Cache-Control"); cc != "no-store" {
		t.Fatalf("Cache-Control = %q, want no-store", cc)
	}

	rec2 := httptest.NewRecorder()
	req2 := httptest.NewRequest(http.MethodGet, "/api/test", nil)
	req2.Header.Set("If-None-Match", etag)
	writeETagJSON(rec2, req2, payload)
	if rec2.Code != http.StatusNotModified {
		t.Fatalf("second request status = %d, want 304", rec2.Code)
	}
	if rec2.Body.Len() != 0 {
		t.Fatalf("expected empty body on 304, got %d bytes", rec2.Body.Len())
	}
	if rec2.Header().Get("ETag") != etag {
		t.Fatalf("expected matching ETag header on 304, got %q", rec2.Header().Get("ETag"))
	}

	// Mutated payload must yield a new ETag and 200 OK.
	rec3 := httptest.NewRecorder()
	req3 := httptest.NewRequest(http.MethodGet, "/api/test", nil)
	req3.Header.Set("If-None-Match", etag)
	writeETagJSON(rec3, req3, map[string]any{"items": []string{"a", "b", "c"}, "count": 3})
	if rec3.Code != http.StatusOK {
		t.Fatalf("mutated request status = %d, want 200", rec3.Code)
	}
	if rec3.Header().Get("ETag") == etag {
		t.Fatalf("expected new ETag after payload mutation")
	}
}

func TestListEndpointsSupportETag304(t *testing.T) {
	store, err := jsonl.New(t.TempDir())
	if err != nil {
		t.Fatalf("open store: %v", err)
	}
	svc := app.NewService(store, nil)
	srv, err := NewServer(svc, store, Config{SessionToken: "etag-test-token"})
	if err != nil {
		t.Fatalf("new server: %v", err)
	}
	t.Cleanup(srv.Close)

	endpoints := []string{
		"/api/menus?zone=secure",
		"/api/cases?zone=secure",
		"/api/releases?zone=secure",
		"/api/seats?zone=secure",
		"/api/agents?zone=secure",
		"/api/open/hub",
	}

	for _, ep := range endpoints {
		req1 := httptest.NewRequest(http.MethodGet, "http://127.0.0.1:8570"+ep, nil)
		req1.Header.Set("X-Nerv-Token", "etag-test-token")
		rec1 := httptest.NewRecorder()
		srv.ServeHTTP(rec1, req1)
		if rec1.Code != http.StatusOK {
			t.Fatalf("GET %s: status = %d, want 200 (body=%s)", ep, rec1.Code, rec1.Body.String())
		}
		etag := rec1.Header().Get("ETag")
		if etag == "" {
			t.Fatalf("GET %s: missing ETag header", ep)
		}

		req2 := httptest.NewRequest(http.MethodGet, "http://127.0.0.1:8570"+ep, nil)
		req2.Header.Set("X-Nerv-Token", "etag-test-token")
		req2.Header.Set("If-None-Match", etag)
		rec2 := httptest.NewRecorder()
		srv.ServeHTTP(rec2, req2)
		if rec2.Code != http.StatusNotModified {
			t.Fatalf("GET %s with If-None-Match=%s: status = %d, want 304", ep, etag, rec2.Code)
		}
		if rec2.Body.Len() != 0 {
			t.Fatalf("GET %s 304 should have empty body, got %d bytes", ep, rec2.Body.Len())
		}
	}
}
