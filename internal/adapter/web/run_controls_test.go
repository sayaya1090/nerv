package web

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/sayaya1090/nerv/internal/adapter/declass"
	"github.com/sayaya1090/nerv/internal/adapter/store/jsonl"
	"github.com/sayaya1090/nerv/internal/app"
	"github.com/sayaya1090/nerv/internal/core/archetype"
	"github.com/sayaya1090/nerv/internal/core/zone"
	"github.com/sayaya1090/nerv/internal/port"
)

func TestRunControls_InterruptAndSteerEndpoints(t *testing.T) {
	t.Parallel()
	ctx := t.Context()
	st, err := jsonl.New(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	ep := zone.EndpointProfile{Name: "local", Zone: zone.Secure, BaseURL: "http://127.0.0.1:11434/v1", ApprovedForSecure: true}
	del := &blockingConsultDelegate{
		blockNext: true,
		started:   make(chan string, 4),
	}
	svc := app.NewService(st, declass.New()).
		WithEndpoints([]zone.EndpointProfile{ep}).
		WithExecutionEngine(&wsNoopCellProvider{root: t.TempDir()}, nil, map[string]port.DelegateAdapter{"codex": del})
	if err := svc.ProvisionSeat(ctx, archetype.Seat{
		SeatID: "agy", Zone: zone.Secure, ArchetypeID: archetype.BackendDev, Delegate: "codex",
		EndpointProfile: ep.Name, AllowedNamespaces: []string{"services/**"},
	}, ep); err != nil {
		t.Fatal(err)
	}
	srv, err := NewServer(svc, st, Config{SessionToken: "mgr-tok", UserFile: filepath.Join(t.TempDir(), "users.json")})
	if err != nil {
		t.Fatal(err)
	}
	defer srv.Close()

	// 1. Unauthenticated interrupt/steer must return 401.
	unauth := httptest.NewRequest(http.MethodPost, "http://127.0.0.1/api/runs/run-1/interrupt", strings.NewReader(`{}`))
	unauthW := httptest.NewRecorder()
	srv.ServeHTTP(unauthW, unauth)
	if unauthW.Code != http.StatusUnauthorized {
		t.Fatalf("expected 401 for unauthenticated interrupt, got %d", unauthW.Code)
	}

	// 2. Unknown run returns 404 on interrupt and 409 on steer; empty directive returns 400.
	missInt := httptest.NewRequest(http.MethodPost, "http://127.0.0.1/api/runs/no-such-run/interrupt", strings.NewReader(`{"reason":"test"}`))
	missInt.Header.Set("Authorization", "Bearer mgr-tok")
	missIntW := httptest.NewRecorder()
	srv.ServeHTTP(missIntW, missInt)
	if missIntW.Code != http.StatusNotFound {
		t.Fatalf("expected 404 for unknown run interrupt, got %d (%s)", missIntW.Code, missIntW.Body.String())
	}

	emptySteer := httptest.NewRequest(http.MethodPost, "http://127.0.0.1/api/runs/no-such-run/steer", strings.NewReader(`{"directive":"  "}`))
	emptySteer.Header.Set("Authorization", "Bearer mgr-tok")
	emptySteerW := httptest.NewRecorder()
	srv.ServeHTTP(emptySteerW, emptySteer)
	if emptySteerW.Code != http.StatusBadRequest {
		t.Fatalf("expected 400 for empty steer directive, got %d", emptySteerW.Code)
	}

	// 3. Start an active consult run in background.
	askDone := make(chan int, 1)
	go func() {
		req := httptest.NewRequest(http.MethodPost, "http://127.0.0.1/api/seats/agy/ask", strings.NewReader(`{"question":"long task","request_id":"req-run-ctrl"}`))
		req.Header.Set("Authorization", "Bearer mgr-tok")
		w := httptest.NewRecorder()
		srv.ServeHTTP(w, req)
		askDone <- w.Code
	}()

	select {
	case <-del.started:
	case <-time.After(3 * time.Second):
		t.Fatal("timed out waiting for consult run to start")
	}

	var activeRunID string
	deadline := time.Now().Add(2 * time.Second)
	for time.Now().Before(deadline) {
		runs := svc.ListActiveRuns(zone.Secure)
		if len(runs) > 0 && runs[0].RunID != "" {
			activeRunID = runs[0].RunID
			break
		}
		time.Sleep(15 * time.Millisecond)
	}
	if activeRunID == "" {
		t.Fatal("expected active run ID to be registered")
	}

	// 4. Steer active consult run -> returns queued_next_turn fallback cleanly.
	steerReq := httptest.NewRequest(http.MethodPost, "http://127.0.0.1/api/runs/"+activeRunID+"/steer", strings.NewReader(`{"directive":"focus on unit tests first"}`))
	steerReq.Header.Set("Authorization", "Bearer mgr-tok")
	steerW := httptest.NewRecorder()
	srv.ServeHTTP(steerW, steerReq)
	if steerW.Code != http.StatusOK {
		t.Fatalf("POST /api/runs/%s/steer: %d %s", activeRunID, steerW.Code, steerW.Body.String())
	}
	var steerResp map[string]any
	if err := json.Unmarshal(steerW.Body.Bytes(), &steerResp); err != nil {
		t.Fatal(err)
	}
	if steerResp["delivery_status"] != "queued_next_turn" || steerResp["fallback_queued"] != true {
		t.Fatalf("unexpected steer response: %+v", steerResp)
	}

	// 5. Interrupt active run via POST /api/runs/{runID}/interrupt.
	intReq := httptest.NewRequest(http.MethodPost, "http://127.0.0.1/api/runs/"+activeRunID+"/interrupt", strings.NewReader(`{"reason":"operator stop"}`))
	intReq.Header.Set("Authorization", "Bearer mgr-tok")
	intW := httptest.NewRecorder()
	srv.ServeHTTP(intW, intReq)
	if intW.Code != http.StatusOK {
		t.Fatalf("POST /api/runs/%s/interrupt: %d %s", activeRunID, intW.Code, intW.Body.String())
	}
	var intResp map[string]any
	if err := json.Unmarshal(intW.Body.Bytes(), &intResp); err != nil {
		t.Fatal(err)
	}
	if intResp["interrupted"] != true || intResp["run_id"] != activeRunID {
		t.Fatalf("unexpected interrupt response: %+v", intResp)
	}

	select {
	case <-askDone:
	case <-time.After(3 * time.Second):
		t.Fatal("ask handler did not finish after interrupt")
	}
}
