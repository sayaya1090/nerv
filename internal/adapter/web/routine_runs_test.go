package web

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"testing"
	"time"

	"github.com/sayaya1090/nerv/internal/adapter/declass"
	"github.com/sayaya1090/nerv/internal/adapter/store/jsonl"
	"github.com/sayaya1090/nerv/internal/app"
	"github.com/sayaya1090/nerv/internal/core/archetype"
	"github.com/sayaya1090/nerv/internal/core/workspace"
	"github.com/sayaya1090/nerv/internal/core/zone"
	"github.com/sayaya1090/nerv/internal/port"
)

type stubRoutineWebDelegate struct{}

func (stubRoutineWebDelegate) Name() string        { return "codex" }
func (stubRoutineWebDelegate) ModelFamily() string { return "openai" }
func (stubRoutineWebDelegate) Probe(context.Context) (port.ProbeResult, error) {
	return port.ProbeResult{}, nil
}
func (stubRoutineWebDelegate) Consult(context.Context, port.ConsultRequest) (port.RunOutput, error) {
	return port.RunOutput{}, nil
}
func (stubRoutineWebDelegate) Execute(context.Context, port.ExecuteRequest) (port.RunOutput, error) {
	return port.RunOutput{}, nil
}
func (stubRoutineWebDelegate) Verify(context.Context, port.VerifyRequest) (port.RunOutput, error) {
	return port.RunOutput{}, nil
}
func (stubRoutineWebDelegate) Interrupt(context.Context, string) error { return nil }
func (stubRoutineWebDelegate) TemplateCapabilities() []archetype.Capability {
	return []archetype.Capability{archetype.CapWebEgress, archetype.CapRepoRead, archetype.CapCellWrite}
}

func TestRoutineRunsAPI_SearchDetailAndWorkspaceIsolation(t *testing.T) {
	t.Parallel()

	tmp := t.TempDir()
	st, err := jsonl.New(filepath.Join(tmp, "ledger"))
	if err != nil {
		t.Fatal(err)
	}
	svc := app.NewService(st, declass.New()).
		WithExecutionEngine(nil, nil, map[string]port.DelegateAdapter{"codex": stubRoutineWebDelegate{}})
	svc.WithWorkspaces(map[string]workspace.Workspace{
		"ws-a": {ID: "ws-a", Name: "Alpha", Seats: []string{"seat-a"}},
		"ws-b": {ID: "ws-b", Name: "Beta", Seats: []string{"seat-b"}},
	})

	ctx := context.Background()
	secEP := zone.EndpointProfile{Name: "sec-ep", Zone: zone.Secure, BaseURL: "https://internal.example.com", ApprovedForSecure: true, Harnesses: []string{"codex"}, Capabilities: []string{"repo_read", "cell_write"}}
	if err := svc.ProvisionSeat(ctx, archetype.Seat{SeatID: "seat-a", Zone: zone.Secure, ArchetypeID: archetype.CodeReadWrite, Delegate: "codex", EndpointProfile: "sec-ep", AllowedNamespaces: []string{"docs/"}}, secEP); err != nil {
		t.Fatal(err)
	}
	if err := svc.ProvisionSeat(ctx, archetype.Seat{SeatID: "seat-b", Zone: zone.Secure, ArchetypeID: archetype.CodeReadWrite, Delegate: "codex", EndpointProfile: "sec-ep", AllowedNamespaces: []string{"docs/"}}, secEP); err != nil {
		t.Fatal(err)
	}
	svc.Scheduler().SetRoutineExecutor(func(_ context.Context, req app.RoutineExecutionRequest) (app.RoutineExecutionResult, error) {
		return app.RoutineExecutionResult{
			Summary: "ran " + req.Routine.ID,
			Artifacts: []app.RoutineRunArtifactRef{
				{URI: "docs/" + req.Routine.ID, Version: 1, Title: req.Routine.Title},
			},
		}, nil
	})

	if _, err := svc.UpsertCompanionRoutine(ctx, app.CompanionRoutine{
		ID: "rt-a", SeatID: "seat-a", WorkspaceID: "ws-a", Title: "Alpha Routine", Enabled: true, Schedule: "24h", Prompt: "check alpha",
	}); err != nil {
		t.Fatal(err)
	}
	if _, err := svc.UpsertCompanionRoutine(ctx, app.CompanionRoutine{
		ID: "rt-b", SeatID: "seat-b", WorkspaceID: "ws-b", Title: "Beta Routine", Enabled: true, Schedule: "24h", Prompt: "check beta",
	}); err != nil {
		t.Fatal(err)
	}
	rtA, err := svc.TriggerRoutineNow(ctx, "rt-a")
	if err != nil {
		t.Fatal(err)
	}
	rtB, err := svc.TriggerRoutineNow(ctx, "rt-b")
	if err != nil {
		t.Fatal(err)
	}

	srv, err := NewServer(svc, st, Config{
		SessionToken: "sec-tok",
		OpenToken:    "open-tok",
		UserFile:     filepath.Join(tmp, "users.json"),
	})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(srv.Close)

	// 1. Node-level list filtered by workspace_id=ws-a & q=RRUN-...
	req := httptest.NewRequest(http.MethodGet, "http://127.0.0.1/api/routines/runs?zone=secure&workspace_id=ws-a&q="+rtA.LastRunID, nil)
	req.Header.Set("Authorization", "Bearer sec-tok")
	rec := httptest.NewRecorder()
	srv.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("GET /api/routines/runs status=%d body=%s", rec.Code, rec.Body.String())
	}
	var listResp struct {
		Runs  []app.RoutineRunRecord `json:"runs"`
		Total int                    `json:"total"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &listResp); err != nil {
		t.Fatal(err)
	}
	if listResp.Total != 1 || len(listResp.Runs) != 1 || listResp.Runs[0].RunID != rtA.LastRunID {
		t.Fatalf("unexpected list response: %+v", listResp)
	}

	// 2. Single-run detail lookup
	reqDetail := httptest.NewRequest(http.MethodGet, "http://127.0.0.1/api/routines/runs/"+rtA.LastRunID+"?zone=secure", nil)
	reqDetail.Header.Set("Authorization", "Bearer sec-tok")
	recDetail := httptest.NewRecorder()
	srv.ServeHTTP(recDetail, reqDetail)
	if recDetail.Code != http.StatusOK {
		t.Fatalf("GET /api/routines/runs/{id} status=%d body=%s", recDetail.Code, recDetail.Body.String())
	}

	// 3. Open-zone lookup cannot view secure routine runs
	reqOpen := httptest.NewRequest(http.MethodGet, "http://127.0.0.1/api/routines/runs/"+rtA.LastRunID+"?zone=open", nil)
	reqOpen.Header.Set("Authorization", "Bearer sec-tok")
	recOpen := httptest.NewRecorder()
	srv.ServeHTTP(recOpen, reqOpen)
	if recOpen.Code != http.StatusNotFound {
		t.Fatalf("expected 404 for open-zone lookup of secure run, got %d body=%s", recOpen.Code, recOpen.Body.String())
	}

	// 4. Workspace-scoped viewer for ws-a can access rtA but receives 404 for ws-b's rtB
	viewerCookie := createWorkspaceTestSession(t, srv, "viewer-a", "ws-a", "viewer")
	for _, tc := range []struct {
		zone, run string
		want      int
	}{
		{"secure", rtA.LastRunID, 1}, {"secure", rtB.LastRunID, 0}, {"open", rtA.LastRunID, 0},
	} {
		req := httptest.NewRequest(http.MethodGet, "http://127.0.0.1/api/work?zone="+tc.zone+"&run_id="+tc.run, nil)
		req.Header.Set("X-Nerv-Workspace", "ws-a")
		req.AddCookie(viewerCookie)
		rec := httptest.NewRecorder()
		srv.ServeHTTP(rec, req)
		var view app.WorkView
		if rec.Code != http.StatusOK || json.Unmarshal(rec.Body.Bytes(), &view) != nil || len(view.Runs) != tc.want {
			t.Fatalf("work scope %v: %d %s", tc, rec.Code, rec.Body.String())
		}
		if tc.zone == "secure" && (len(view.Items) != 1 || view.Items[0].ID != "rt-a" || len(view.Routines) != 1) {
			t.Fatalf("workspace leak %+v", view)
		}
		if tc.zone == "open" && (len(view.Items) != 0 || len(view.Routines) != 0) {
			t.Fatal("secure definitions in open")
		}
		if tc.want == 1 && (view.Runs[0].Delegate != "codex" || view.Runs[0].RunID != tc.run) {
			t.Fatalf("snapshot %+v", view.Runs)
		}
	}
	reqWSList := httptest.NewRequest(http.MethodGet, "http://127.0.0.1/api/routines/runs?zone=secure", nil)
	reqWSList.Header.Set("X-Nerv-Workspace", "ws-a")
	reqWSList.AddCookie(viewerCookie)
	recWSList := httptest.NewRecorder()
	srv.ServeHTTP(recWSList, reqWSList)
	if recWSList.Code != http.StatusOK {
		t.Fatalf("workspace viewer list status=%d body=%s", recWSList.Code, recWSList.Body.String())
	}
	var wsListResp struct {
		Runs []app.RoutineRunRecord `json:"runs"`
	}
	if err := json.Unmarshal(recWSList.Body.Bytes(), &wsListResp); err != nil {
		t.Fatal(err)
	}
	if len(wsListResp.Runs) != 1 || wsListResp.Runs[0].RunID != rtA.LastRunID {
		t.Fatalf("workspace viewer must only see ws-a runs, got %+v", wsListResp.Runs)
	}

	reqWSOther := httptest.NewRequest(http.MethodGet, "http://127.0.0.1/api/routines/runs/"+rtB.LastRunID+"?zone=secure", nil)
	reqWSOther.Header.Set("X-Nerv-Workspace", "ws-a")
	reqWSOther.AddCookie(viewerCookie)
	recWSOther := httptest.NewRecorder()
	srv.ServeHTTP(recWSOther, reqWSOther)
	if recWSOther.Code != http.StatusNotFound {
		t.Fatalf("expected 404 for cross-workspace run detail, got %d body=%s", recWSOther.Code, recWSOther.Body.String())
	}
}

func createWorkspaceTestSession(t *testing.T, srv *Server, username, wsID, role string) *http.Cookie {
	t.Helper()
	g := userGrant{
		Issuer:         localIssuer,
		Subject:        username,
		Role:           "member",
		Scope:          zone.Secure,
		WorkspaceRoles: map[string]string{wsID: role},
	}
	if err := srv.users.update(g, false); err != nil {
		t.Fatal(err)
	}
	srv.users.mu.Lock()
	tok, err := srv.users.sessionLocked(context.Background(), g, time.Now().Add(time.Hour))
	srv.users.mu.Unlock()
	if err != nil {
		t.Fatal(err)
	}
	return &http.Cookie{Name: "nerv_sso", Value: tok}
}
