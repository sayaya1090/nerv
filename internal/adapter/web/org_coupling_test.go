package web

import (
	"encoding/json"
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
	if rec.Code != http.StatusForbidden {
		t.Fatalf("open viewer on zone=secure: got %d, want 403", rec.Code)
	}

	// 2. Open viewer allowed on zone=open
	req2 := httptest.NewRequest(http.MethodGet, "/api/telemetry/org-coupling?zone=open", nil)
	req2.Host = "127.0.0.1:18180"
	req2.Header.Set("X-Nerv-Token", "open-tok")
	rec2 := httptest.NewRecorder()
	srv.ServeHTTP(rec2, req2)
	if rec2.Code != http.StatusOK {
		t.Fatalf("open viewer on zone=open: got %d, want 200 (%s)", rec2.Code, rec2.Body.String())
	}
	var snap app.OrgCouplingSnapshot
	if err := json.Unmarshal(rec2.Body.Bytes(), &snap); err != nil {
		t.Fatalf("decode snapshot: %v", err)
	}
	if snap.ModelCalls != 0 || snap.AggregationVersion != "org_coupling_v1" || snap.SnapshotID == "" {
		t.Fatalf("unexpected snapshot metadata: %+v", snap)
	}

	// 3. Invalid window_days returns 400
	req3 := httptest.NewRequest(http.MethodGet, "/api/telemetry/org-coupling?zone=secure&window_days=-5", nil)
	req3.Host = "127.0.0.1:18180"
	req3.Header.Set("X-Nerv-Token", "sec-tok")
	rec3 := httptest.NewRecorder()
	srv.ServeHTTP(rec3, req3)
	if rec3.Code != http.StatusBadRequest {
		t.Fatalf("invalid window_days: got %d, want 400", rec3.Code)
	}
}
