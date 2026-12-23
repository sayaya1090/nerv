package web

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"

	"github.com/sayaya1090/nerv/internal/adapter/declass"
	"github.com/sayaya1090/nerv/internal/adapter/store/jsonl"
	"github.com/sayaya1090/nerv/internal/app"
	"github.com/sayaya1090/nerv/internal/core/archetype"
	"github.com/sayaya1090/nerv/internal/core/zone"
	"github.com/sayaya1090/nerv/internal/port"
)

type webRoutineStubDelegate struct{}

func (webRoutineStubDelegate) Name() string        { return "agy" }
func (webRoutineStubDelegate) ModelFamily() string { return "gemini" }
func (webRoutineStubDelegate) Probe(context.Context) (port.ProbeResult, error) {
	return port.ProbeResult{}, nil
}
func (webRoutineStubDelegate) Consult(context.Context, port.ConsultRequest) (port.RunOutput, error) {
	return port.RunOutput{}, nil
}
func (webRoutineStubDelegate) Execute(context.Context, port.ExecuteRequest) (port.RunOutput, error) {
	return port.RunOutput{}, nil
}
func (webRoutineStubDelegate) Verify(context.Context, port.VerifyRequest) (port.RunOutput, error) {
	return port.RunOutput{}, nil
}
func (webRoutineStubDelegate) Interrupt(context.Context, string) error { return nil }
func (webRoutineStubDelegate) TemplateCapabilities() []archetype.Capability {
	return []archetype.Capability{archetype.CapWebEgress, archetype.CapRepoRead, archetype.CapCellWrite}
}

func TestSchedulerRoutinesAPI_CRUDToggleTriggerAndVisibility(t *testing.T) {
	t.Parallel()
	st, err := jsonl.New(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	openEP := zone.EndpointProfile{Name: "open-ep", Zone: zone.Open, BaseURL: "https://api.example.com", Harnesses: []string{"agy"}, Capabilities: []string{"web_egress"}}
	svc := app.NewService(st, declass.New()).
		WithDeploymentTier("hybrid-zones").
		WithEndpoints([]zone.EndpointProfile{openEP}).
		WithExecutionEngine(nil, nil, map[string]port.DelegateAdapter{"agy": webRoutineStubDelegate{}})

	if err := svc.ProvisionSeat(context.Background(), archetype.Seat{
		SeatID:            "researcher-1",
		ArchetypeID:       archetype.ExternalResearch,
		Zone:              zone.Open,
		Delegate:          "agy",
		EndpointProfile:   "open-ep",
		AllowedNamespaces: []string{"research/"},
	}, openEP); err != nil {
		t.Fatalf("provision seat: %v", err)
	}

	svc.Scheduler().SetRoutineExecutor(func(ctx context.Context, req app.RoutineExecutionRequest) (app.RoutineExecutionResult, error) {
		return app.RoutineExecutionResult{Summary: "Collected 3 items", ArtifactURI: req.Routine.ArtifactURI, ArtifactVersion: 1}, nil
	})

	srv, err := NewServer(svc, st, Config{SessionToken: "mgr-tok", UserFile: filepath.Join(t.TempDir(), "users.json")})
	if err != nil {
		t.Fatal(err)
	}
	defer srv.Close()

	doReq := func(method, path, body, token string) *httptest.ResponseRecorder {
		req := httptest.NewRequest(method, "http://127.0.0.1"+path, strings.NewReader(body))
		if token != "" {
			req.Header.Set("X-Nerv-Token", token)
		}
		if body != "" {
			req.Header.Set("Content-Type", "application/json")
		}
		w := httptest.NewRecorder()
		srv.ServeHTTP(w, req)
		return w
	}

	// 1. Create routine.
	createW := doReq(http.MethodPost, "/api/scheduler/routines", `{
		"id":"daily-digest",
		"seat_id":"researcher-1",
		"title":"Daily AI Digest",
		"enabled":true,
		"schedule":"24h",
		"prompt":"Summarize new agent frameworks.",
		"artifact_uri":"research/daily-digest"
	}`, "mgr-tok")
	if createW.Code != http.StatusCreated {
		t.Fatalf("create status=%d body=%s", createW.Code, createW.Body.String())
	}

	// 2. GET /api/scheduler/routines?seat_id=researcher-1 returns the routine.
	listW := doReq(http.MethodGet, "/api/scheduler/routines?zone=secure&seat_id=researcher-1", "", "mgr-tok")
	if listW.Code != http.StatusOK {
		t.Fatalf("list status=%d body=%s", listW.Code, listW.Body.String())
	}
	var listResp struct {
		Routines []app.CompanionRoutine `json:"routines"`
	}
	if err := json.Unmarshal(listW.Body.Bytes(), &listResp); err != nil {
		t.Fatal(err)
	}
	if len(listResp.Routines) != 1 || listResp.Routines[0].ID != "daily-digest" {
		t.Fatalf("unexpected routines: %+v", listResp.Routines)
	}

	// 3. Toggle disabled via PUT.
	toggleW := doReq(http.MethodPut, "/api/scheduler/routines/daily-digest", `{"enabled":false}`, "mgr-tok")
	if toggleW.Code != http.StatusOK {
		t.Fatalf("toggle status=%d body=%s", toggleW.Code, toggleW.Body.String())
	}
	var toggleResp struct {
		Routine app.CompanionRoutine `json:"routine"`
	}
	if err := json.Unmarshal(toggleW.Body.Bytes(), &toggleResp); err != nil {
		t.Fatal(err)
	}
	if toggleResp.Routine.Enabled || toggleResp.Routine.LastStatus != "disabled" {
		t.Fatalf("expected disabled routine, got %+v", toggleResp.Routine)
	}

	// 4. Trigger immediately via POST /run.
	runW := doReq(http.MethodPost, "/api/scheduler/routines/daily-digest/run", `{}`, "mgr-tok")
	if runW.Code != http.StatusOK {
		t.Fatalf("run status=%d body=%s", runW.Code, runW.Body.String())
	}
	var runResp struct {
		Routine app.CompanionRoutine `json:"routine"`
	}
	if err := json.Unmarshal(runW.Body.Bytes(), &runResp); err != nil {
		t.Fatal(err)
	}
	if runResp.Routine.LastStatus != "ok" || runResp.Routine.LastArtifactVersion != 1 {
		t.Fatalf("unexpected run result: %+v", runResp.Routine)
	}

	// 5. Delete routine.
	delW := doReq(http.MethodDelete, "/api/scheduler/routines/daily-digest", "", "mgr-tok")
	if delW.Code != http.StatusOK {
		t.Fatalf("delete status=%d body=%s", delW.Code, delW.Body.String())
	}
	afterList := doReq(http.MethodGet, "/api/scheduler/routines?zone=secure", "", "mgr-tok")
	if err := json.Unmarshal(afterList.Body.Bytes(), &listResp); err != nil {
		t.Fatal(err)
	}
	if len(listResp.Routines) != 0 {
		t.Fatalf("expected 0 routines after delete, got %d", len(listResp.Routines))
	}
}
