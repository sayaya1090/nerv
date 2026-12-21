package web

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"sync"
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

type blockingConsultDelegate struct {
	wsAutoCaseDelegate
	mu          sync.Mutex
	blockNext   bool
	started     chan string
	interrupted []string
}

func (d *blockingConsultDelegate) Consult(ctx context.Context, req port.ConsultRequest) (port.RunOutput, error) {
	return d.run(ctx, req.RunID, req.OnOutput)
}

func (d *blockingConsultDelegate) Execute(ctx context.Context, req port.ExecuteRequest) (port.RunOutput, error) {
	return d.run(ctx, req.RunID, req.OnOutput)
}

func (d *blockingConsultDelegate) run(ctx context.Context, runID string, onOutput func(string)) (port.RunOutput, error) {
	d.mu.Lock()
	shouldBlock := d.blockNext
	d.mu.Unlock()
	if !shouldBlock {
		return port.RunOutput{Text: "정상 응답 완료"}, nil
	}
	if onOutput != nil {
		onOutput("중간 분석 출력\n")
	}
	select {
	case d.started <- runID:
	default:
	}
	<-ctx.Done()
	return port.RunOutput{Text: "중간 분석 출력"}, ctx.Err()
}

func (d *blockingConsultDelegate) Interrupt(_ context.Context, runID string) error {
	d.mu.Lock()
	d.interrupted = append(d.interrupted, runID)
	d.mu.Unlock()
	return nil
}

func (d *blockingConsultDelegate) interruptedIDs() []string {
	d.mu.Lock()
	defer d.mu.Unlock()
	out := make([]string, len(d.interrupted))
	copy(out, d.interrupted)
	return out
}

func TestDockCancelActiveConsultAndFollowUp(t *testing.T) {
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

	// Unauthenticated cancel must be rejected.
	unauthReq := httptest.NewRequest(http.MethodPost, "http://127.0.0.1/api/seats/agy/cancel", strings.NewReader(`{}`))
	unauthW := httptest.NewRecorder()
	srv.ServeHTTP(unauthW, unauthReq)
	if unauthW.Code != http.StatusUnauthorized {
		t.Fatalf("expected 401 for unauthenticated cancel, got %d (%s)", unauthW.Code, unauthW.Body.String())
	}

	// Unknown seat returns 404.
	missingReq := httptest.NewRequest(http.MethodPost, "http://127.0.0.1/api/seats/no-such-seat/cancel", strings.NewReader(`{}`))
	missingReq.Header.Set("X-Nerv-Token", "mgr-tok")
	missingW := httptest.NewRecorder()
	srv.ServeHTTP(missingW, missingReq)
	if missingW.Code != http.StatusNotFound {
		t.Fatalf("expected 404 for unknown seat, got %d (%s)", missingW.Code, missingW.Body.String())
	}

	// Start a slow dock consultation.
	askDone := make(chan *httptest.ResponseRecorder, 1)
	go func() {
		body := `{"request_id":"req-cancel-1","question":"긴 작업 실행해줘","context":{"page":"케이스","path":"/cases","zone":"secure"}}`
		req := httptest.NewRequest(http.MethodPost, "http://127.0.0.1/api/seats/agy/ask", strings.NewReader(body))
		req.Header.Set("X-Nerv-Token", "mgr-tok")
		req.Header.Set("Content-Type", "application/json")
		w := httptest.NewRecorder()
		srv.ServeHTTP(w, req)
		askDone <- w
	}()

	var runID string
	select {
	case runID = <-del.started:
	case <-time.After(5 * time.Second):
		t.Fatal("timed out waiting for dock consultation to start")
	}

	// Cancel via POST /api/seats/agy/cancel using request_id.
	cancelReq := httptest.NewRequest(http.MethodPost, "http://127.0.0.1/api/seats/agy/cancel", strings.NewReader(`{"request_id":"req-cancel-1"}`))
	cancelReq.Header.Set("X-Nerv-Token", "mgr-tok")
	cancelReq.Header.Set("Content-Type", "application/json")
	cancelW := httptest.NewRecorder()
	srv.ServeHTTP(cancelW, cancelReq)
	if cancelW.Code != http.StatusOK {
		t.Fatalf("expected 200 from cancel, got %d (%s)", cancelW.Code, cancelW.Body.String())
	}
	var cancelResp app.CancelSeatRunResult
	if err := json.Unmarshal(cancelW.Body.Bytes(), &cancelResp); err != nil {
		t.Fatalf("decode cancel response: %v", err)
	}
	if cancelResp.InterruptedCount != 1 || len(cancelResp.CancelledRunIDs) != 1 || cancelResp.CancelledRunIDs[0] != runID {
		t.Fatalf("unexpected cancel result: %+v (want runID=%q)", cancelResp, runID)
	}
	if ids := del.interruptedIDs(); len(ids) != 1 || ids[0] != runID {
		t.Fatalf("expected delegate Interrupt(%q), got %v", runID, ids)
	}

	// Original ask should finish promptly with status="cancelled", no error, and preserved partial output.
	var askW *httptest.ResponseRecorder
	select {
	case askW = <-askDone:
	case <-time.After(5 * time.Second):
		t.Fatal("timed out waiting for cancelled ask to return")
	}
	if askW.Code != http.StatusOK {
		t.Fatalf("expected 200 from cancelled ask, got %d (%s)", askW.Code, askW.Body.String())
	}
	var inq app.SeatInquiry
	if err := json.Unmarshal(askW.Body.Bytes(), &inq); err != nil {
		t.Fatalf("decode cancelled inquiry: %v", err)
	}
	if inq.Status != "cancelled" || inq.Source != "cancelled" || inq.Error != "" {
		t.Fatalf("expected clean cancelled inquiry, got status=%q source=%q err=%q", inq.Status, inq.Source, inq.Error)
	}
	if !strings.Contains(inq.Answer, "중단") || !strings.Contains(inq.Answer, "중간 분석 출력") {
		t.Fatalf("expected partial output and stop notice in answer, got %q", inq.Answer)
	}
	if active := svc.ListActiveRuns(zone.Secure); len(active) != 0 {
		t.Fatalf("expected 0 active runs after cancel, got %+v", active)
	}

	// Idempotent cancel when idle returns 200 with interrupted_count=0.
	idleReq := httptest.NewRequest(http.MethodPost, "http://127.0.0.1/api/seats/agy/cancel", strings.NewReader(`{}`))
	idleReq.Header.Set("X-Nerv-Token", "mgr-tok")
	idleW := httptest.NewRecorder()
	srv.ServeHTTP(idleW, idleReq)
	if idleW.Code != http.StatusOK {
		t.Fatalf("expected 200 on idle cancel, got %d", idleW.Code)
	}
	var idleResp app.CancelSeatRunResult
	if err := json.Unmarshal(idleW.Body.Bytes(), &idleResp); err != nil || idleResp.InterruptedCount != 0 {
		t.Fatalf("expected idle cancel interrupted_count=0, got %+v err=%v", idleResp, err)
	}

	// Follow-up dock message must succeed normally.
	del.mu.Lock()
	del.blockNext = false
	del.mu.Unlock()
	followReq := httptest.NewRequest(http.MethodPost, "http://127.0.0.1/api/seats/agy/ask", strings.NewReader(`{"request_id":"req-followup-2","question":"후속 질문","context":{"page":"케이스","path":"/cases","zone":"secure"}}`))
	followReq.Header.Set("X-Nerv-Token", "mgr-tok")
	followReq.Header.Set("Content-Type", "application/json")
	followW := httptest.NewRecorder()
	srv.ServeHTTP(followW, followReq)
	if followW.Code != http.StatusOK {
		t.Fatalf("expected follow-up ask 200, got %d (%s)", followW.Code, followW.Body.String())
	}
	var followInq app.SeatInquiry
	if err := json.Unmarshal(followW.Body.Bytes(), &followInq); err != nil {
		t.Fatalf("decode follow-up inquiry: %v", err)
	}
	if followInq.Status != "" || followInq.Source != "delegate_consult" || followInq.Answer != "정상 응답 완료" {
		t.Fatalf("unexpected follow-up inquiry: %+v", followInq)
	}
}

func TestDockCancelWorkspaceAuthorizationAndPrivateSessionIsolation(t *testing.T) {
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
	svc.WithWorkspaces(map[string]workspace.Workspace{
		"ws-one": {ID: "ws-one", Name: "One", Seats: []string{"shared"}},
	})
	for _, sid := range []string{"shared", "other"} {
		if err := svc.ProvisionSeat(ctx, archetype.Seat{
			SeatID: sid, Zone: zone.Secure, ArchetypeID: archetype.BackendDev, Delegate: "codex",
			EndpointProfile: ep.Name, AllowedNamespaces: []string{"services/**"},
		}, ep); err != nil {
			t.Fatal(err)
		}
	}
	userFile := filepath.Join(t.TempDir(), "users.json")
	srv, err := NewServer(svc, st, Config{SessionToken: "mgr-tok", UserFile: userFile})
	if err != nil {
		t.Fatal(err)
	}
	defer srv.Close()

	// Create 3 workspace users: alice (operator), bob (operator), viewer (viewer).
	createUser := func(username, role string) string {
		t.Helper()
		g := userGrant{
			Issuer:         localIssuer,
			Subject:        username,
			Role:           "member",
			Scope:          zone.Secure,
			WorkspaceRoles: map[string]string{"ws-one": role},
		}
		if err := srv.users.update(g, false); err != nil {
			t.Fatalf("update user %s: %v", username, err)
		}
		srv.users.mu.Lock()
		tok, err := srv.users.sessionLocked(ctx, g, time.Now().Add(time.Hour))
		srv.users.mu.Unlock()
		if err != nil {
			t.Fatalf("session %s: %v", username, err)
		}
		return tok
	}
	aliceToken := createUser("alice", "operator")
	bobToken := createUser("bob", "operator")
	viewerToken := createUser("carol", "viewer")

	callAs := func(tok, path, body string) *httptest.ResponseRecorder {
		req := httptest.NewRequest(http.MethodPost, "https://localhost"+path, strings.NewReader(body))
		req.Header.Set("Origin", "https://localhost")
		req.AddCookie(&http.Cookie{Name: "nerv_sso", Value: tok})
		req.Header.Set("X-Nerv-Workspace", "ws-one")
		req.Header.Set("Content-Type", "application/json")
		w := httptest.NewRecorder()
		srv.ServeHTTP(w, req)
		return w
	}

	// Viewer cannot cancel.
	if w := callAs(viewerToken, "/api/seats/shared/cancel", `{}`); w.Code != http.StatusForbidden {
		t.Fatalf("expected 403 for viewer cancel, got %d (%s)", w.Code, w.Body.String())
	}

	// Operator cannot cancel a seat outside workspace.
	if w := callAs(aliceToken, "/api/seats/other/cancel", `{}`); w.Code != http.StatusForbidden {
		t.Fatalf("expected 403 for outside-workspace seat cancel, got %d (%s)", w.Code, w.Body.String())
	}

	// Alice starts a private dock consultation on shared seat.
	aliceDone := make(chan *httptest.ResponseRecorder, 1)
	go func() {
		aliceDone <- callAs(aliceToken, "/api/seats/shared/ask", `{"request_id":"alice-priv-1","conversation":"private","question":"개인 작업","context":{"page":"Inbox","path":"/inbox","zone":"secure"}}`)
	}()
	select {
	case <-del.started:
	case <-time.After(5 * time.Second):
		t.Fatal("timed out waiting for alice private run to start")
	}

	// Bob tries to cancel on shared seat — must NOT cancel Alice's private dock-u-* run!
	bobW := callAs(bobToken, "/api/seats/shared/cancel", `{}`)
	if bobW.Code != http.StatusOK {
		t.Fatalf("expected 200 from bob cancel, got %d (%s)", bobW.Code, bobW.Body.String())
	}
	var bobRes app.CancelSeatRunResult
	if err := json.Unmarshal(bobW.Body.Bytes(), &bobRes); err != nil {
		t.Fatalf("decode bob cancel: %v", err)
	}
	if bobRes.InterruptedCount != 0 {
		t.Fatalf("SECURITY regression: bob interrupted alice's private dock run: %+v", bobRes)
	}

	// Now Alice cancels her own private run — must succeed!
	aliceCancelW := callAs(aliceToken, "/api/seats/shared/cancel", `{"request_id":"alice-priv-1"}`)
	if aliceCancelW.Code != http.StatusOK {
		t.Fatalf("expected 200 from alice cancel, got %d (%s)", aliceCancelW.Code, aliceCancelW.Body.String())
	}
	var aliceCancelRes app.CancelSeatRunResult
	if err := json.Unmarshal(aliceCancelW.Body.Bytes(), &aliceCancelRes); err != nil {
		t.Fatalf("decode alice cancel: %v", err)
	}
	if aliceCancelRes.InterruptedCount != 1 {
		t.Fatalf("expected alice to interrupt her own private run, got %+v", aliceCancelRes)
	}
	select {
	case askW := <-aliceDone:
		var inq app.SeatInquiry
		if err := json.Unmarshal(askW.Body.Bytes(), &inq); err != nil {
			t.Fatalf("decode alice cancelled ask: %v", err)
		}
		if inq.Status != "cancelled" {
			t.Fatalf("expected alice ask status=cancelled, got %+v", inq)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("timed out waiting for alice ask to return")
	}
}

type releaseableConsultDelegate struct {
	wsAutoCaseDelegate
	started chan string
	release chan struct{}
}

func (d *releaseableConsultDelegate) Consult(ctx context.Context, req port.ConsultRequest) (port.RunOutput, error) {
	select {
	case d.started <- req.RunID:
	default:
	}
	select {
	case <-d.release:
		return port.RunOutput{Text: "브라우저 연결 끊김 후에도 정상 완료된 응답"}, nil
	case <-ctx.Done():
		return port.RunOutput{}, ctx.Err()
	}
}

func TestDockAskSurvivesClientDisconnectAndRespectsExplicitCancel(t *testing.T) {
	t.Parallel()
	ctx := t.Context()
	st, err := jsonl.New(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	ep := zone.EndpointProfile{Name: "local", Zone: zone.Secure, BaseURL: "http://127.0.0.1:11434/v1", ApprovedForSecure: true}
	del := &releaseableConsultDelegate{
		started: make(chan string, 4),
		release: make(chan struct{}),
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

	// 1. Simulate a browser HTTP disconnect mid-flight by cancelling the HTTP request context.
	reqCtx, cancelClient := context.WithCancel(ctx)
	askDone := make(chan *httptest.ResponseRecorder, 1)
	go func() {
		body := `{"request_id":"req-survive-1","question":"연결 끊겨도 계속 처리해줘","context":{"page":"릴리즈","path":"/releases","zone":"secure"}}`
		req := httptest.NewRequest(http.MethodPost, "http://127.0.0.1/api/seats/agy/ask", strings.NewReader(body)).WithContext(reqCtx)
		req.Header.Set("X-Nerv-Token", "mgr-tok")
		w := httptest.NewRecorder()
		srv.ServeHTTP(w, req)
		askDone <- w
	}()

	select {
	case <-del.started:
	case <-time.After(5 * time.Second):
		t.Fatal("timed out waiting for dock consult to start")
	}

	// Browser disconnects! Server execution must NOT be cancelled.
	cancelClient()
	time.Sleep(100 * time.Millisecond)

	// Allow delegate to finish and verify inquiry is persisted with completed status & answer.
	close(del.release)
	select {
	case w := <-askDone:
		if w.Code != http.StatusOK {
			t.Fatalf("expected 200 OK after surviving client disconnect, got %d (%s)", w.Code, w.Body.String())
		}
		var inq app.SeatInquiry
		if err := json.Unmarshal(w.Body.Bytes(), &inq); err != nil {
			t.Fatalf("decode survived inquiry: %v", err)
		}
		if inq.Error != "" || inq.Status == "cancelled" || inq.Status == "interrupted" || inq.Answer != "브라우저 연결 끊김 후에도 정상 완료된 응답" {
			t.Fatalf("expected completed inquiry after client disconnect, got %+v", inq)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("timed out waiting for survived dock consult to finish")
	}

	// Verify GET /api/seats exposes the completed inquiry by request_id for frontend reconnect recovery.
	seatsReq := httptest.NewRequest(http.MethodGet, "http://127.0.0.1/api/seats?zone=secure", nil)
	seatsReq.Header.Set("X-Nerv-Token", "mgr-tok")
	seatsW := httptest.NewRecorder()
	srv.ServeHTTP(seatsW, seatsReq)
	if seatsW.Code != http.StatusOK {
		t.Fatalf("GET /api/seats: %d %s", seatsW.Code, seatsW.Body.String())
	}
	if !strings.Contains(seatsW.Body.String(), `"request_id":"req-survive-1"`) ||
		!strings.Contains(seatsW.Body.String(), "브라우저 연결 끊김 후에도 정상 완료된 응답") {
		t.Fatalf("expected persisted inquiry for req-survive-1 in /api/seats, got %s", seatsW.Body.String())
	}

	// 2. Explicit POST /api/seats/agy/cancel MUST still cancel a running turn immediately.
	del.release = make(chan struct{})
	cancelAskDone := make(chan *httptest.ResponseRecorder, 1)
	go func() {
		body := `{"request_id":"req-explicit-cancel","question":"명시적 중단 테스트","context":{"page":"릴리즈","path":"/releases","zone":"secure"}}`
		req := httptest.NewRequest(http.MethodPost, "http://127.0.0.1/api/seats/agy/ask", strings.NewReader(body))
		req.Header.Set("X-Nerv-Token", "mgr-tok")
		w := httptest.NewRecorder()
		srv.ServeHTTP(w, req)
		cancelAskDone <- w
	}()
	select {
	case <-del.started:
	case <-time.After(5 * time.Second):
		t.Fatal("timed out waiting for second dock consult to start")
	}
	cancelReq := httptest.NewRequest(http.MethodPost, "http://127.0.0.1/api/seats/agy/cancel", strings.NewReader(`{"request_id":"req-explicit-cancel"}`))
	cancelReq.Header.Set("X-Nerv-Token", "mgr-tok")
	cancelW := httptest.NewRecorder()
	srv.ServeHTTP(cancelW, cancelReq)
	if cancelW.Code != http.StatusOK {
		t.Fatalf("POST /api/seats/agy/cancel: %d %s", cancelW.Code, cancelW.Body.String())
	}
	select {
	case w := <-cancelAskDone:
		var inq app.SeatInquiry
		if err := json.Unmarshal(w.Body.Bytes(), &inq); err != nil {
			t.Fatalf("decode cancelled inquiry: %v", err)
		}
		if inq.Status != "cancelled" {
			t.Fatalf("expected explicit cancel status=cancelled, got %+v", inq)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("timed out waiting for explicitly cancelled dock consult to return")
	}
}
