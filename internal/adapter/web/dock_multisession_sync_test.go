package web

import (
	"context"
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
	"github.com/sayaya1090/nerv/internal/core/workspace"
	"github.com/sayaya1090/nerv/internal/core/zone"
	"github.com/sayaya1090/nerv/internal/port"
)

type controllableConsultDelegate struct {
	wsAutoCaseDelegate
	started chan string
	release chan struct{}
	answer  string
}

func (d *controllableConsultDelegate) Consult(ctx context.Context, req port.ConsultRequest) (port.RunOutput, error) {
	return d.run(ctx, req.RunID, req.OnOutput)
}

func (d *controllableConsultDelegate) Execute(ctx context.Context, req port.ExecuteRequest) (port.RunOutput, error) {
	return d.run(ctx, req.RunID, req.OnOutput)
}

func (d *controllableConsultDelegate) run(ctx context.Context, runID string, onOutput func(string)) (port.RunOutput, error) {
	if onOutput != nil {
		onOutput("first line\n" + strings.Repeat("가", 24000) + "실시간 응답 스트리밍 중...\n")
	}
	select {
	case d.started <- runID:
	default:
	}
	select {
	case <-d.release:
		return port.RunOutput{Text: d.answer}, nil
	case <-ctx.Done():
		return port.RunOutput{}, ctx.Err()
	}
}

func TestDockMultiSessionSync_ActiveRunQuestionHistoryFingerprintAndPrivateIsolation(t *testing.T) {
	t.Parallel()
	ctx := t.Context()
	stateRoot := t.TempDir()
	st, err := jsonl.New(stateRoot)
	if err != nil {
		t.Fatal(err)
	}
	ep := zone.EndpointProfile{Name: "local", Zone: zone.Secure, BaseURL: "http://127.0.0.1:11434/v1", ApprovedForSecure: true}
	del := &controllableConsultDelegate{
		started: make(chan string, 2),
		release: make(chan struct{}),
		answer:  "최종 동기화 응답입니다.",
	}
	svc := app.NewService(st, declass.New()).
		WithEndpoints([]zone.EndpointProfile{ep}).
		WithExecutionEngine(&wsNoopCellProvider{root: t.TempDir()}, nil, map[string]port.DelegateAdapter{"codex": del})
	svc.WithWorkspaces(map[string]workspace.Workspace{
		"ws-one": {ID: "ws-one", Name: "One", Seats: []string{"agy"}},
	})
	if err := svc.ProvisionSeat(ctx, archetype.Seat{
		SeatID: "agy", Zone: zone.Secure, ArchetypeID: archetype.BackendDev, Delegate: "codex",
		EndpointProfile: ep.Name, AllowedNamespaces: []string{"services/**"},
	}, ep); err != nil {
		t.Fatal(err)
	}

	userFile := filepath.Join(t.TempDir(), "users.json")
	srv, err := NewServer(svc, st, Config{SessionToken: "mgr-tok", UserFile: userFile})
	if err != nil {
		t.Fatal(err)
	}
	defer srv.Close()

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

	// Capture runtime history fingerprints before the dock turn completes.
	beforeSecureFP := svc.RuntimeHistoryFingerprint(ctx, zone.Secure)
	beforeOpenFP := svc.RuntimeHistoryFingerprint(ctx, zone.Open)

	// Browser A (alice) starts a private dock consultation.
	askDone := make(chan *httptest.ResponseRecorder, 1)
	go func() {
		body := `{"request_id":"req-sync-1","conversation":"private","question":"브라우저 A에서 보낸 질문","context":{"page":"케이스","path":"/cases","zone":"secure"}}`
		req := httptest.NewRequest(http.MethodPost, "https://localhost/api/seats/agy/ask", strings.NewReader(body))
		req.Header.Set("Origin", "https://localhost")
		req.AddCookie(&http.Cookie{Name: "nerv_sso", Value: aliceToken})
		req.Header.Set("X-Nerv-Workspace", "ws-one")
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

	// Browser B (same user alice) polls GET /api/seats and must see the in-flight run with question populated.
	fetchSeats := func(tok, suffix string) struct {
		ActiveRuns []app.ActiveRunInfo `json:"active_runs"`
	} {
		req := httptest.NewRequest(http.MethodGet, "https://localhost/api/seats?zone=secure"+suffix, nil)
		req.AddCookie(&http.Cookie{Name: "nerv_sso", Value: tok})
		req.Header.Set("X-Nerv-Workspace", "ws-one")
		w := httptest.NewRecorder()
		srv.ServeHTTP(w, req)
		if w.Code != http.StatusOK {
			t.Fatalf("GET /api/seats failed: %d %s", w.Code, w.Body.String())
		}
		var resp struct {
			ActiveRuns []app.ActiveRunInfo `json:"active_runs"`
		}
		if err := json.Unmarshal(w.Body.Bytes(), &resp); err != nil {
			t.Fatalf("decode /api/seats: %v", err)
		}
		return resp
	}

	aliceSeats := fetchSeats(aliceToken, "")
	for _, tc := range []struct {
		token string
		want  bool
	}{{aliceToken, true}, {bobToken, false}} {
		seen := false
		for _, run := range fetchSeats(tc.token, "&dock=summary").ActiveRuns {
			if run.RunID == runID {
				seen = true
			}
		}
		if seen != tc.want {
			t.Fatal("summary active run visibility", seen, tc.want)
		}
	}
	var found *app.ActiveRunInfo
	for i := range aliceSeats.ActiveRuns {
		if aliceSeats.ActiveRuns[i].RunID == runID {
			found = &aliceSeats.ActiveRuns[i]
			break
		}
	}
	if found == nil {
		t.Fatalf("expected alice Browser B to see active run %q, got %+v", runID, aliceSeats.ActiveRuns)
	}
	if !strings.Contains(found.Question, "브라우저 A에서 보낸 질문") {
		t.Fatalf("expected active run Question to include prompt text, got %q", found.Question)
	}
	if found.RequestID != "req-sync-1" {
		t.Fatalf("expected request_id=req-sync-1, got %q", found.RequestID)
	}

	// Cross-user private session isolation: bob must NOT see alice's private active run.
	bobSeats := fetchSeats(bobToken, "")
	for _, r := range bobSeats.ActiveRuns {
		if r.RunID == runID {
			t.Fatalf("bob must not see alice's private active run %+v", r)
		}
	}

	checkArchive := func() {
		t.Helper()
		for _, test := range []struct {
			token, params string
			want          int
		}{{aliceToken, "offset=0", 200}, {bobToken, "offset=0", 404}, {aliceToken, "offset=-1", 400}} {
			req := httptest.NewRequest(http.MethodGet, "https://localhost/api/seats?zone=secure&output_run="+runID+"&"+test.params, nil)
			req.AddCookie(&http.Cookie{Name: "nerv_sso", Value: test.token})
			req.Header.Set("X-Nerv-Workspace", "ws-one")
			w := httptest.NewRecorder()
			srv.ServeHTTP(w, req)
			if w.Code != test.want || strings.Contains(w.Body.String(), "first line") != (test.want == 200) {
				t.Fatalf("archive status %d want %d", w.Code, test.want)
			}
		}
	}
	checkArchive()
	before := *found
	before.ArchiveBytes = 0
	frameWithArchive := runtimeFrame(zone.Secure, []app.ActiveRunInfo{before}, []app.ActiveRunInfo{*found}, false)
	tails, ok := frameWithArchive["tails"].([]outputTail)
	if !ok || len(tails) != 1 || tails[0].ArchiveBytes <= 65536 || len(tails[0].LatestOutput) > 65536 {
		t.Fatal("archive size missing in incremental frame")
	}

	// Release delegate so the turn completes and persists seat-inquiries.
	close(del.release)
	var askW *httptest.ResponseRecorder
	select {
	case askW = <-askDone:
	case <-time.After(5 * time.Second):
		t.Fatal("timed out waiting for dock consultation to complete")
	}
	if askW.Code != http.StatusOK {
		t.Fatalf("expected 200 from ask, got %d (%s)", askW.Code, askW.Body.String())
	}

	checkArchive()
	// The compact path must use the same identity as the live request.
	dock := func(tok, query string) string {
		req := httptest.NewRequest(http.MethodGet, "https://localhost/api/seats?zone=secure&dock="+query, nil)
		req.AddCookie(&http.Cookie{Name: "nerv_sso", Value: tok})
		req.Header.Set("X-Nerv-Workspace", "ws-one")
		w := httptest.NewRecorder()
		srv.ServeHTTP(w, req)
		if w.Code != 200 {
			t.Fatal(w.Code, w.Body.String())
		}
		return w.Body.String()
	}
	summary := dock(aliceToken, "summary")
	if strings.Contains(summary, del.answer) || strings.Contains(summary, `"inquiries"`) {
		t.Fatal("summary leaked transcript")
	}
	var meta struct {
		Index map[string][]dockEntry `json:"dock_index"`
	}
	if err := json.Unmarshal([]byte(summary), &meta); err != nil || len(meta.Index["agy"]) != 2 {
		t.Fatal(err, summary)
	}
	page := "history&seat_id=agy&session_id=" + workspace.SeatSessionID("ws-one", "agy")
	if !strings.Contains(dock(aliceToken, page), del.answer) || strings.Contains(dock(bobToken, page), del.answer) || strings.Contains(dock(bobToken, "summary"), meta.Index["agy"][1].Key) {
		t.Fatal("incorrect private scope")
	}

	// RuntimeHistoryFingerprint for secure must change when seat-inquiries is written, while open remains isolated.
	afterSecureFP := svc.RuntimeHistoryFingerprint(ctx, zone.Secure)
	afterOpenFP := svc.RuntimeHistoryFingerprint(ctx, zone.Open)
	if afterSecureFP == beforeSecureFP {
		t.Fatalf("expected secure RuntimeHistoryFingerprint to change after seat inquiry persisted (remained %q)", beforeSecureFP)
	}
	if afterOpenFP != beforeOpenFP {
		t.Fatalf("expected open RuntimeHistoryFingerprint to remain unchanged for secure inquiry (%q -> %q)", beforeOpenFP, afterOpenFP)
	}

	// runtimeFrame with historyChanged=true and identical active run lists must emit a bare stream.output refresh frame.
	frame := runtimeFrame(zone.Secure, nil, nil, true)
	if frame == nil || frame["type"] != "stream.output" {
		t.Fatalf("expected stream.output refresh frame when historyChanged=true, got %#v", frame)
	}
	if _, hasTails := frame["tails"]; hasTails {
		t.Fatalf("expected bare refresh frame without tails when historyChanged=true, got %#v", frame)
	}
}

func TestDockMultiSessionSync_WatchedSeatInquiriesDirectory(t *testing.T) {
	t.Parallel()
	root := t.TempDir()
	openDir := filepath.Join(root, "seat-inquiries", "open")
	secureDir := filepath.Join(root, "seat-inquiries", "secure")
	openFile := filepath.Join(openDir, "agy.jsonl")
	secureFile := filepath.Join(secureDir, "agy.jsonl")

	if !watchedDirectory(root, openDir, zone.Open) || !watchedFile(root, openFile, zone.Open) {
		t.Fatalf("expected open zone watcher to watch seat-inquiries/open/*.jsonl")
	}
	if watchedDirectory(root, secureDir, zone.Open) || watchedFile(root, secureFile, zone.Open) {
		t.Fatalf("open zone watcher must NOT watch seat-inquiries/secure/*.jsonl")
	}
	if !watchedDirectory(root, secureDir, zone.Secure) || !watchedFile(root, secureFile, zone.Secure) {
		t.Fatalf("expected secure zone watcher to watch seat-inquiries/secure/*.jsonl")
	}
}
