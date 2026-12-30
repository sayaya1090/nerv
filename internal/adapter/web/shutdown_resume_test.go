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
	t.Parallel()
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

func TestEnqueueOrDispatchSolve_DrainsWhenActiveSeatBecomesIdle(t *testing.T) {
	t.Parallel()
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
	c, err := svc.OpenCase(ctx, "CASE-TOCTOU-1", "drain after race", zone.Secure, 15, 1)
	if err != nil {
		t.Fatal(err)
	}
	srv, err := NewServer(svc, st, Config{SessionToken: "mgr-tok", UserFile: filepath.Join(t.TempDir(), "users.json")})
	if err != nil {
		t.Fatal(err)
	}
	defer srv.Close()

	// Seed a queued case while seatRunning is empty (simulating TOCTOU where an external active run
	// just ended before notify), then verify drainIdleSeatQueues dispatches it immediately.
	srv.caseExecMu.Lock()
	srv.seatQueues["agy"] = append(srv.seatQueues["agy"], &queuedCaseSolve{
		c:         c,
		req:       app.AutonomousSolveRequest{CaseID: c.ID, SeatID: "agy", SessionID: "default"},
		seatKey:   "agy",
		requestID: "req-toctou-1",
	})
	srv.caseQueued[c.ID] = "agy"
	srv.caseExecMu.Unlock()

	srv.drainIdleSeatQueues()

	select {
	case req := <-dispatched:
		if !strings.Contains(req.DirectPrompt, c.ID) && !strings.Contains(req.DirectPrompt, "drain after race") {
			t.Fatalf("expected %s to dispatch, got prompt=%q", c.ID, req.DirectPrompt)
		}
	case <-time.After(5 * time.Second):
		t.Fatalf("timed out waiting for %s to drain from idle seat queue", c.ID)
	}
}

func TestNodeModeDockConsultIsolatesFromDefaultCaseSession(t *testing.T) {
	t.Parallel()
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

func TestClosedLiveQuestionAnswerFallsBackToNextTurnResume(t *testing.T) {
	t.Parallel()
	ctx := t.Context()
	st, err := jsonl.New(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	ep := zone.EndpointProfile{Name: "local", Zone: zone.Secure, BaseURL: "http://127.0.0.1:11434/v1", ApprovedForSecure: true}
	dispatched := make(chan port.ExecuteRequest, 2)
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

	c, err := svc.OpenCase(ctx, "CASE-Q-FALLBACK", "workflow setup", zone.Secure, 15, 1)
	if err != nil {
		t.Fatal(err)
	}
	decID := "dec_question_closed_socket"
	dec := caseflow.DecisionItem{
		DecisionID:   decID,
		Zone:         zone.Secure,
		RefID:        "agy",
		CaseID:       c.ID,
		Kind:         caseflow.KindAgentClarify,
		RiskTier:         caseflow.RiskLow,
		BlockingCase:     true,
		Headline:         "어떻게 마무리할까요?",
		BlockingImpact:   "답변 대기 중",
		TriedAndEvidence: []string{"샌드박스 정책 확인"},
		NativeQuestion: &caseflow.NativeQuestionRef{
			RunID:     "run-before-restart",
			StepID:    "case_solve",
			SessionID: "default",
			CallID:    "call-before-restart",
			NextTurn:  false,
		},
		Options: []caseflow.DecisionOption{
			{OptionID: "answer_1", Label: "옵션 1: 템플릿만 PR"},
			{OptionID: "answer_2", Label: "옵션 2: docs/templates 경로에 저장"},
			{OptionID: "resume_autonomous", Label: "질문 연결 종료 후 같은 세션에서 재개"},
		},
	}
	decRaw, _ := json.Marshal(dec)
	// Match nativeCaseQuestion: only coordinator-issued questions can supply
	// an operator answer to the resumed turn.
	if _, err := st.AppendCase(ctx, c.ID, ledger.Event{Type: ledger.DecisionRequested, CaseID: c.ID, Zone: zone.Secure, Actor: ledger.Actor{Kind: "coordinator", ID: "nerv"}, Data: decRaw}); err != nil {
		t.Fatal(err)
	}
	mvRaw, _ := json.Marshal(map[string]any{"from": caseflow.CellRunning, "to": caseflow.BlockedOnDecision, "assigned_seat": "agy", "assigned_session": "default", "resume_target": caseflow.Coordinating})
	if _, err := st.AppendCase(ctx, c.ID, ledger.Event{Type: ledger.HillMoved, CaseID: c.ID, Zone: zone.Secure, Data: mvRaw}); err != nil {
		t.Fatal(err)
	}

	srv, err := NewServer(svc, st, Config{SessionToken: "mgr-tok", UserFile: filepath.Join(t.TempDir(), "users.json")})
	if err != nil {
		t.Fatal(err)
	}
	defer srv.Close()

	reqInbox := httptest.NewRequest(http.MethodGet, "http://127.0.0.1/api/inbox?zone=secure", nil)
	reqInbox.Header.Set("X-Nerv-Token", "mgr-tok")
	wInbox := httptest.NewRecorder()
	srv.ServeHTTP(wInbox, reqInbox)
	if wInbox.Code != http.StatusOK {
		t.Fatalf("GET /api/inbox failed: %d %s", wInbox.Code, wInbox.Body.String())
	}
	var inboxResp struct {
		SnapshotToken string `json:"snapshot_token"`
	}
	if err := json.Unmarshal(wInbox.Body.Bytes(), &inboxResp); err != nil {
		t.Fatal(err)
	}

	body := `{"case_id":"` + c.ID + `","decision_id":"` + decID + `","option":"answer_2","snapshot_token":"` + inboxResp.SnapshotToken + `"}`
	req := httptest.NewRequest(http.MethodPost, "http://127.0.0.1/api/decisions/resolve", strings.NewReader(body))
	req.Header.Set("X-Nerv-Token", "mgr-tok")
	req.Header.Set("Content-Type", "application/json")
	w := httptest.NewRecorder()
	srv.ServeHTTP(w, req)
	if w.Code != http.StatusOK {
		t.Fatalf("POST /api/decisions/resolve failed: %d %s", w.Code, w.Body.String())
	}

	select {
	case execReq := <-dispatched:
		if !strings.Contains(execReq.DirectPrompt, "옵션 2: docs/templates 경로에 저장") {
			t.Fatalf("expected resumed prompt to include chosen answer label, got:\n%s", execReq.DirectPrompt)
		}
	case <-time.After(5 * time.Second):
		t.Fatalf("timed out waiting for closed-socket answer to auto-resume case")
	}
}

func TestAutonomousProtectedPathsHighRiskApprovalFlow(t *testing.T) {
	t.Parallel()
	ctx := t.Context()
	st, err := jsonl.New(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	ep := zone.EndpointProfile{Name: "local", Zone: zone.Secure, BaseURL: "http://127.0.0.1:11434/v1", ApprovedForSecure: true}
	dispatched := make(chan port.ExecuteRequest, 2)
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
	c, err := svc.OpenCase(ctx, "CASE-PROT-1", "add release-notes.yml workflow", zone.Secure, 15, 1)
	if err != nil {
		t.Fatal(err)
	}
	mvRaw, _ := json.Marshal(map[string]any{"from": caseflow.Triage, "to": caseflow.Coordinating, "assigned_seat": "agy", "assigned_session": "default"})
	if _, err := st.AppendCase(ctx, c.ID, ledger.Event{Type: ledger.HillMoved, CaseID: c.ID, Zone: zone.Secure, Data: mvRaw}); err != nil {
		t.Fatal(err)
	}

	srv, err := NewServer(svc, st, Config{SessionToken: "mgr-tok", UserFile: filepath.Join(t.TempDir(), "users.json")})
	if err != nil {
		t.Fatal(err)
	}
	defer srv.Close()

	// 1. Request protected-path approval -> creates RiskHigh decision card in Inbox.
	reqAsk := httptest.NewRequest(http.MethodPost, "http://127.0.0.1/api/cases/"+c.ID+"/protected-paths/request", strings.NewReader(`{"reason":".github/workflows/release-notes.yml 생성"}`))
	reqAsk.Header.Set("X-Nerv-Token", "mgr-tok")
	reqAsk.Header.Set("Content-Type", "application/json")
	wAsk := httptest.NewRecorder()
	srv.ServeHTTP(wAsk, reqAsk)
	if wAsk.Code != http.StatusCreated {
		t.Fatalf("POST protected-paths/request failed: %d %s", wAsk.Code, wAsk.Body.String())
	}
	var askResp struct {
		DecisionID string `json:"decision_id"`
	}
	if err := json.Unmarshal(wAsk.Body.Bytes(), &askResp); err != nil {
		t.Fatal(err)
	}

	// 2. Fetch Inbox snapshot token & mint high-risk evidence token.
	reqInbox := httptest.NewRequest(http.MethodGet, "http://127.0.0.1/api/inbox?zone=secure", nil)
	reqInbox.Header.Set("X-Nerv-Token", "mgr-tok")
	wInbox := httptest.NewRecorder()
	srv.ServeHTTP(wInbox, reqInbox)
	var inboxResp struct {
		SnapshotToken string `json:"snapshot_token"`
	}
	if err := json.Unmarshal(wInbox.Body.Bytes(), &inboxResp); err != nil {
		t.Fatal(err)
	}

	snapshot := inlineSnapshot(t, srv, c.ID, askResp.DecisionID)
	if snapshot != inboxResp.SnapshotToken {
		t.Fatal("case detail and inbox snapshot differ")
	}

	reqEv := httptest.NewRequest(http.MethodPost, "http://127.0.0.1/api/decisions/evidence",
		strings.NewReader(`{"case_id":"`+c.ID+`","decision_id":"`+askResp.DecisionID+`"}`))
	reqEv.Header.Set("X-Nerv-Token", "mgr-tok")
	reqEv.Header.Set("Content-Type", "application/json")
	wEv := httptest.NewRecorder()
	srv.ServeHTTP(wEv, reqEv)
	if wEv.Code != http.StatusOK {
		t.Fatalf("POST evidence-viewed failed: %d %s", wEv.Code, wEv.Body.String())
	}
	var evResp struct {
		EvidenceToken string `json:"evidence_token"`
	}
	if err := json.Unmarshal(wEv.Body.Bytes(), &evResp); err != nil {
		t.Fatal(err)
	}

	// 3. Approve with evidence token -> ProtectedPathsAllowed() becomes true and autonomous solve runs with AllowProtectedPaths=true.
	reqRes := httptest.NewRequest(http.MethodPost, "http://127.0.0.1/api/decisions/resolve",
		strings.NewReader(`{"case_id":"`+c.ID+`","decision_id":"`+askResp.DecisionID+`","option":"approve_protected_paths","snapshot_token":"`+snapshot+`","evidence_token":"`+evResp.EvidenceToken+`"}`))
	reqRes.Header.Set("X-Nerv-Token", "mgr-tok")
	reqRes.Header.Set("Content-Type", "application/json")
	wRes := httptest.NewRecorder()
	srv.ServeHTTP(wRes, reqRes)
	if wRes.Code != http.StatusOK {
		t.Fatalf("POST resolve failed: %d %s", wRes.Code, wRes.Body.String())
	}

	loaded, err := svc.LoadCase(ctx, c.ID)
	if err != nil || !loaded.ProtectedPathsAllowed() {
		t.Fatalf("expected ProtectedPathsAllowed=true after approval, err=%v", err)
	}
	select {
	case execReq := <-dispatched:
		if !execReq.Task.AllowProtectedPaths {
			t.Fatalf("expected dispatched autonomous task to have AllowProtectedPaths=true")
		}
	case <-time.After(5 * time.Second):
		t.Fatalf("timed out waiting for autonomous dispatch after protected-paths approval")
	}
}
