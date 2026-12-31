package web_test

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/sayaya1090/nerv/internal/adapter/store/jsonl"
	"github.com/sayaya1090/nerv/internal/adapter/web"
	"github.com/sayaya1090/nerv/internal/app"
	"github.com/sayaya1090/nerv/internal/core/ledger"
	"github.com/sayaya1090/nerv/internal/core/workspace"
	"github.com/sayaya1090/nerv/internal/core/zone"
)

func TestHandleTelemetryOrgImpact_AuthValidationAndJSON(t *testing.T) {
	t.Parallel()
	store, err := jsonl.New(t.TempDir())
	if err != nil {
		t.Fatalf("jsonl.New: %v", err)
	}
	svc := app.NewService(store, nil)
	svc.WithWorkspaces(map[string]workspace.Workspace{
		"ws-nerv": {ID: "ws-nerv", Repositories: []string{"nerv"}, Seats: []string{"seat-ide"}},
	})
	srv, err := web.NewServer(svc, store, web.Config{
		SessionToken: "tok-sec-impact",
		OpenToken:    "tok-open-impact",
	})
	if err != nil {
		t.Fatalf("web.NewServer: %v", err)
	}

	appliedAt := time.Now().UTC().Add(-48 * time.Hour)
	data, _ := json.Marshal(map[string]any{
		"provision_id":  "orgprov_http_1",
		"proposal_id":   "prop_1",
		"seat_id":       "seat-ide",
		"workspace_ids": []string{"ws-nerv"},
		"repo_id":       "nerv",
		"applied_at":    appliedAt,
	})
	if _, err := store.AppendGlobal(context.Background(), zone.Secure, ledger.Event{
		Type:  ledger.Type("org.provision.completed"),
		Zone:  zone.Secure,
		TS:    appliedAt,
		Actor: ledger.Actor{Kind: "manager", ID: "admin"},
		Data:  data,
	}); err != nil {
		t.Fatalf("append provision completed: %v", err)
	}

	// 1. Unauthenticated request is rejected.
	reqUnauth := httptest.NewRequest(http.MethodGet, "http://127.0.0.1:8080/api/telemetry/org-impact?zone=secure", nil)
	recUnauth := httptest.NewRecorder()
	srv.ServeHTTP(recUnauth, reqUnauth)
	if recUnauth.Code != http.StatusUnauthorized && recUnauth.Code != http.StatusForbidden {
		t.Fatalf("expected 401/403 for unauthenticated request, got %d", recUnauth.Code)
	}

	// 2. Invalid window_days returns 400.
	reqBad := httptest.NewRequest(http.MethodGet, "http://127.0.0.1:8080/api/telemetry/org-impact?zone=secure&window_days=abc", nil)
	reqBad.Header.Set("Authorization", "Bearer tok-sec-impact")
	recBad := httptest.NewRecorder()
	srv.ServeHTTP(recBad, reqBad)
	if recBad.Code != http.StatusBadRequest {
		t.Fatalf("expected 400 for invalid window_days, got %d (%s)", recBad.Code, recBad.Body.String())
	}

	// 3. Authentication alone cannot grant access to an absent analysis provider.
	reqOK := httptest.NewRequest(http.MethodGet, "http://127.0.0.1:8080/api/telemetry/org-impact?zone=secure&workspace_id=ws-nerv&provision_id=orgprov_http_1&window_days=14", nil)
	reqOK.Header.Set("Authorization", "Bearer tok-sec-impact")
	recOK := httptest.NewRecorder()
	srv.ServeHTTP(recOK, reqOK)
	if recOK.Code != http.StatusForbidden {
		t.Fatalf("absent analysis provider: %d", recOK.Code)
	}
}
