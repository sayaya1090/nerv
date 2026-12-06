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
	"github.com/sayaya1090/nerv/internal/core/caseflow"
	"github.com/sayaya1090/nerv/internal/core/ledger"
	"github.com/sayaya1090/nerv/internal/core/zone"
	"github.com/sayaya1090/nerv/internal/port"
)

func TestResumeShutdownPausedCasesOnStartup(t *testing.T) {
	ctx := t.Context()
	st, err := jsonl.New(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	ep := zone.EndpointProfile{Name: "local", Zone: zone.Secure, BaseURL: "http://127.0.0.1:11434/v1", ApprovedForSecure: true}
	dispatched := make(chan port.ExecuteRequest, 4)
	del := &wsAutoCaseDelegate{
		onExec: func(req port.ExecuteRequest) {
			dispatched <- req
		},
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

	// Case 1: paused by server shutdown -> MUST auto-resume.
	c1, err := svc.OpenCase(ctx, "CASE-RESUME-1", "resume me", zone.Secure, 15, 1)
	if err != nil {
		t.Fatal(err)
	}
	rawStart, _ := json.Marshal(map[string]any{"from": caseflow.Investigating, "to": caseflow.CellRunning, "assigned_seat": "agy", "assigned_session": "default"})
	if _, err := st.AppendCase(ctx, c1.ID, ledger.Event{Type: ledger.HillMoved, CaseID: c1.ID, Zone: zone.Secure, Data: rawStart}); err != nil {
		t.Fatal(err)
	}
	rawPause, _ := json.Marshal(map[string]any{"from": caseflow.CellRunning, "to": caseflow.Coordinating, "assigned_seat": "agy", "assigned_session": "default", "reason": app.ShutdownPauseReason})
	if _, err := st.AppendCase(ctx, c1.ID, ledger.Event{Type: ledger.HillMoved, CaseID: c1.ID, Zone: zone.Secure, Data: rawPause}); err != nil {
		t.Fatal(err)
	}

	// Case 2: paused for another reason -> MUST NOT auto-resume.
	c2, err := svc.OpenCase(ctx, "CASE-OTHER-2", "leave me", zone.Secure, 15, 1)
	if err != nil {
		t.Fatal(err)
	}
	rawOther, _ := json.Marshal(map[string]any{"from": caseflow.CellRunning, "to": caseflow.Coordinating, "assigned_seat": "agy", "assigned_session": "default", "reason": "manual pause"})
	if _, err := st.AppendCase(ctx, c2.ID, ledger.Event{Type: ledger.HillMoved, CaseID: c2.ID, Zone: zone.Secure, Data: rawOther}); err != nil {
		t.Fatal(err)
	}

	srv, err := NewServer(svc, st, Config{SessionToken: "mgr-tok", UserFile: filepath.Join(t.TempDir(), "users.json")})
	if err != nil {
		t.Fatal(err)
	}
	defer srv.Close()

	if n := srv.ResumeShutdownPausedCases(ctx); n != 1 {
		t.Fatalf("expected 1 shutdown-paused case resumed, got %d", n)
	}
	select {
	case req := <-dispatched:
		if !strings.Contains(req.DirectPrompt, c1.ID) && !strings.Contains(req.DirectPrompt, "resume me") {
			t.Fatalf("expected %s to dispatch, got prompt=%q", c1.ID, req.DirectPrompt)
		}
	case <-time.After(5 * time.Second):
		t.Fatalf("timed out waiting for %s to auto-resume", c1.ID)
	}
}

func TestNodeModeDockConsultIsolatesFromDefaultCaseSession(t *testing.T) {
	ctx := t.Context()
	st, err := jsonl.New(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	ep := zone.EndpointProfile{Name: "local", Zone: zone.Secure, BaseURL: "http://127.0.0.1:11434/v1", ApprovedForSecure: true}
	consulted := make(chan port.ExecuteRequest, 1)
	del := &wsAutoCaseDelegate{
		onExec: func(req port.ExecuteRequest) {
			consulted <- req
		},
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

	body := `{"question":"현재 상태 알려줘","session_id":"default","context":{"page":"케이스","path":"/cases","zone":"secure"}}`
	req := httptest.NewRequest(http.MethodPost, "http://127.0.0.1/api/seats/agy/ask", strings.NewReader(body))
	req.Header.Set("X-Nerv-Token", "mgr-tok")
	req.Header.Set("Content-Type", "application/json")
	w := httptest.NewRecorder()
	srv.ServeHTTP(w, req)
	if w.Code != http.StatusOK {
		t.Fatalf("POST /api/seats/agy/ask: %d %s", w.Code, w.Body.String())
	}
	var askResp struct {
		SessionID string `json:"session_id"`
	}
	if err := json.Unmarshal(w.Body.Bytes(), &askResp); err != nil {
		t.Fatalf("decode ask response: %v (%s)", err, w.Body.String())
	}
	if !strings.HasPrefix(askResp.SessionID, "dock-u-") {
		t.Fatalf("expected node-mode dock consult to use isolated dock-u-* session, got %q (body=%s)", askResp.SessionID, w.Body.String())
	}
	_ = consulted
}
