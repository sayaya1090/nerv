package connector

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/sayaya1090/nerv/internal/adapter/config"
	"github.com/sayaya1090/nerv/internal/core/zone"
)

func TestConfluenceConnector_SearchPagesCQLAndSameOriginURL(t *testing.T) {
	t.Setenv("TEST_CONF_SEARCH_TOKEN", "conf-super-secret-token-xyz")

	var gotCQL string
	var gotLimit string
	var failNext bool

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") != "Bearer conf-super-secret-token-xyz" {
			http.Error(w, "unauthorized", http.StatusUnauthorized)
			return
		}
		if failNext {
			http.Error(w, "boom", http.StatusInternalServerError)
			return
		}
		if r.URL.Path != "/wiki/rest/api/content/search" {
			http.Error(w, "not found", http.StatusNotFound)
			return
		}
		gotCQL = r.URL.Query().Get("cql")
		gotLimit = r.URL.Query().Get("limit")
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(map[string]any{
			"_links": map[string]any{"base": "http://" + r.Host + "/wiki"},
			"results": []map[string]any{
				{
					"id":      "1001",
					"title":   "Deployment Runbook",
					"excerpt": "<p>Step 1: verify <b>canary</b> metrics</p>",
					"space":   map[string]any{"key": "ENG"},
					"version": map[string]any{"when": "2026-12-23T01:00:00Z"},
					"_links":  map[string]any{"webui": "/spaces/ENG/pages/1001"},
				},
				{
					"id":      "1002",
					"title":   "Evil Cross-Origin Link",
					"excerpt": "Should not link off-origin",
					"space":   map[string]any{"key": "ENG"},
					"_links":  map[string]any{"base": "https://evil.example.com", "webui": "/phish"},
				},
			},
		})
	}))
	defer srv.Close()

	conn, err := NewConfluenceConnector(config.IntegrationProfile{
		Name:       "conf-eng",
		Provider:   "confluence",
		Project:    "ENG",
		APIBaseURL: srv.URL + "/wiki",
		AuthEnv:    "TEST_CONF_SEARCH_TOKEN",
		Zone:       zone.Secure,
	}, true)
	if err != nil {
		t.Fatalf("NewConfluenceConnector: %v", err)
	}

	items, err := conn.SearchPages(context.Background(), "canary deploy", "", 5)
	if err != nil {
		t.Fatalf("SearchPages failed: %v", err)
	}
	if !strings.Contains(gotCQL, `text ~ "canary deploy"`) || !strings.Contains(gotCQL, `space = "ENG"`) {
		t.Fatalf("unexpected CQL: %q", gotCQL)
	}
	if gotLimit != "5" {
		t.Fatalf("expected limit=5, got %q", gotLimit)
	}
	if len(items) != 2 {
		t.Fatalf("expected 2 results, got %d", len(items))
	}
	if items[0].ID != "1001" || items[0].SpaceKey != "ENG" || !strings.Contains(items[0].Excerpt, "verify canary metrics") {
		t.Fatalf("unexpected first item: %+v", items[0])
	}
	if !strings.HasPrefix(items[0].URL, srv.URL+"/wiki/spaces/ENG/pages/1001") {
		t.Fatalf("unexpected same-origin URL: %q", items[0].URL)
	}
	// Cross-origin _links.base must be rejected and fall back to same-origin page URL.
	if strings.Contains(items[1].URL, "evil.example.com") || !strings.HasPrefix(items[1].URL, srv.URL+"/wiki/pages/1002") {
		t.Fatalf("cross-origin URL was not blocked: %q", items[1].URL)
	}

	// Verify HTTP error never leaks auth token.
	failNext = true
	_, err = conn.SearchPages(context.Background(), "canary", "", 5)
	if err == nil || strings.Contains(err.Error(), "conf-super-secret-token-xyz") {
		t.Fatalf("expected sanitized error without token, got: %v", err)
	}
}

func TestPrometheusConnector_QueryInstantAndRangeBoundedAndSafe(t *testing.T) {
	t.Setenv("TEST_PROM_MCP_TOKEN", "prom-secret-bearer-token-999")

	var failNext bool
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") != "Bearer prom-secret-bearer-token-999" {
			http.Error(w, "unauthorized", http.StatusUnauthorized)
			return
		}
		if failNext {
			http.Error(w, "internal error", http.StatusInternalServerError)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		switch r.URL.Path {
		case "/api/v1/query":
			_ = json.NewEncoder(w).Encode(map[string]any{
				"status": "success",
				"data": map[string]any{
					"resultType": "vector",
					"result": []map[string]any{
						{
							"metric": map[string]string{"__name__": "http_requests_total", "status": "500"},
							"value":  []any{1700000000.0, "42"},
						},
					},
				},
			})
		case "/api/v1/query_range":
			// Return 60 series (> maxPromMCPSeries=50) to verify bounded truncation.
			series := make([]map[string]any, 0, 60)
			for i := 0; i < 60; i++ {
				series = append(series, map[string]any{
					"metric": map[string]string{"instance": fmt.Sprintf("node-%02d", i)},
					"values": [][]any{{1700000000.0, "0.1"}, {1700000060.0, "0.2"}},
				})
			}
			_ = json.NewEncoder(w).Encode(map[string]any{
				"status": "success",
				"data": map[string]any{
					"resultType": "matrix",
					"result":     series,
				},
			})
		default:
			http.Error(w, "not found", http.StatusNotFound)
		}
	}))
	defer srv.Close()

	conn, err := NewPrometheusConnector(config.IntegrationProfile{
		Name:       "prom-prod",
		Provider:   "prometheus",
		APIBaseURL: srv.URL,
		AuthEnv:    "TEST_PROM_MCP_TOKEN",
		Zone:       zone.Secure,
	}, true)
	if err != nil {
		t.Fatalf("NewPrometheusConnector: %v", err)
	}

	inst, err := conn.QueryInstant(context.Background(), `rate(http_requests_total{status="500"}[5m])`, "")
	if err != nil {
		t.Fatalf("QueryInstant failed: %v", err)
	}
	if inst.ResultType != "vector" || len(inst.Series) != 1 || inst.Series[0].Metric["status"] != "500" {
		t.Fatalf("unexpected instant result: %+v", inst)
	}

	rng, err := conn.QueryRange(context.Background(), `up`, "1700000000", "1700000600", "60s")
	if err != nil {
		t.Fatalf("QueryRange failed: %v", err)
	}
	if rng.ResultType != "matrix" || !rng.Truncated || len(rng.Series) != maxPromMCPSeries {
		t.Fatalf("expected truncated matrix of %d series, got len=%d truncated=%v", maxPromMCPSeries, len(rng.Series), rng.Truncated)
	}

	failNext = true
	_, err = conn.QueryInstant(context.Background(), "up", "")
	if err == nil || strings.Contains(err.Error(), "prom-secret-bearer-token-999") {
		t.Fatalf("expected sanitized error without bearer token, got: %v", err)
	}
}
