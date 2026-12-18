package web

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/sayaya1090/nerv/internal/adapter/store/jsonl"
	"github.com/sayaya1090/nerv/internal/app"
	"github.com/sayaya1090/nerv/internal/core/archetype"
	"github.com/sayaya1090/nerv/internal/core/workspace"
	"github.com/sayaya1090/nerv/internal/core/zone"
	"github.com/sayaya1090/nerv/internal/port"
)

type restartTrackingDelegate struct {
	name string

	mu            sync.Mutex
	closedHomes   []string
	oauthResets   int
	interruptedID []string
}

func (d *restartTrackingDelegate) Name() string        { return d.name }
func (d *restartTrackingDelegate) ModelFamily() string { return "stub" }
func (d *restartTrackingDelegate) Probe(context.Context) (port.ProbeResult, error) {
	return port.ProbeResult{}, nil
}
func (d *restartTrackingDelegate) Consult(context.Context, port.ConsultRequest) (port.RunOutput, error) {
	return port.RunOutput{Text: "ok"}, nil
}
func (d *restartTrackingDelegate) Execute(context.Context, port.ExecuteRequest) (port.RunOutput, error) {
	return port.RunOutput{Text: "ok"}, nil
}
func (d *restartTrackingDelegate) Verify(context.Context, port.VerifyRequest) (port.RunOutput, error) {
	return port.RunOutput{Text: "ok"}, nil
}
func (d *restartTrackingDelegate) Interrupt(_ context.Context, runID string) error {
	d.mu.Lock()
	d.interruptedID = append(d.interruptedID, runID)
	d.mu.Unlock()
	return nil
}
func (d *restartTrackingDelegate) CloseWorkersForHome(home string) int {
	if !strings.Contains(filepath.Base(home), d.name+"-") {
		return 0
	}
	d.mu.Lock()
	d.closedHomes = append(d.closedHomes, home)
	d.mu.Unlock()
	return 1
}
func (d *restartTrackingDelegate) ResetOAuthCache() {
	d.mu.Lock()
	d.oauthResets++
	d.mu.Unlock()
}

func TestSeatRestartAPI_AuthZoneSharedProtectionAndWorkerRecycle(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	stateRoot := t.TempDir()
	store, err := jsonl.New(stateRoot)
	if err != nil {
		t.Fatal(err)
	}
	ep := zone.EndpointProfile{
		Name:              "local-gw",
		Zone:              zone.Secure,
		BaseURL:           "http://127.0.0.1:11434/v1",
		ApprovedForSecure: true,
		Harnesses:         []string{"codex", "claude"},
		FallbackModel:     "m1",
	}
	repoA := t.TempDir()
	repoB := t.TempDir()
	codexDel := &restartTrackingDelegate{name: "codex"}
	claudeDel := &restartTrackingDelegate{name: "claude"}

	svc := app.NewService(store, nil).
		WithDeploymentTier("hybrid-zones").
		WithRepos(map[string]string{"repo-a": repoA, "repo-b": repoB}).
		WithEndpoints([]zone.EndpointProfile{ep}).
		WithEndpointAuthAvailability(func(zone.EndpointProfile) bool { return true }).
		WithExecutionEngine(nil, nil, map[string]port.DelegateAdapter{
			"codex":  codexDel,
			"claude": claudeDel,
		})

	for _, st := range []archetype.Seat{
		{SeatID: "exclusive-a", ArchetypeID: archetype.BackendDev, Zone: zone.Secure, RepoID: "repo-a", Delegate: "codex", EndpointProfile: "local-gw", Model: "m1", AllowedNamespaces: []string{"services/a/**"}, Instructions: "keep my instructions"},
		{SeatID: "shared-seat", ArchetypeID: archetype.BackendDev, Zone: zone.Secure, RepoID: "repo-a", Delegate: "codex", EndpointProfile: "local-gw", Model: "m1", AllowedNamespaces: []string{"services/shared/**"}},
		{SeatID: "exclusive-b", ArchetypeID: archetype.BackendDev, Zone: zone.Secure, RepoID: "repo-b", Delegate: "claude", EndpointProfile: "local-gw", Model: "m1", AllowedNamespaces: []string{"services/b/**"}},
	} {
		if err := svc.ProvisionSeat(ctx, st, ep); err != nil {
			t.Fatalf("ProvisionSeat(%s): %v", st.SeatID, err)
		}
	}

	// Stage a persisted session file under exclusive-a to verify restart preserves conversation history.
	sessionFile := filepath.Join(stateRoot, "session-homes", "secure", "codex-exclusive-a", "ws-a", ".nerv-session-binding.json")
	if err := os.MkdirAll(filepath.Dir(sessionFile), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(sessionFile, []byte(`{"native_id":"conv-keep"}`), 0o600); err != nil {
		t.Fatal(err)
	}

	if err := svc.ApplyRuntimeConfig(app.RuntimeConfigBundle{
		Repos: map[string]string{"repo-a": repoA, "repo-b": repoB},
		Workspaces: map[string]workspace.Workspace{
			"ws-a": {ID: "ws-a", Name: "Alpha", Repositories: []string{"repo-a"}, Seats: []string{"exclusive-a", "shared-seat"}},
			"ws-b": {ID: "ws-b", Name: "Beta", Repositories: []string{"repo-b"}, Seats: []string{"shared-seat", "exclusive-b"}},
		},
	}); err != nil {
		t.Fatal(err)
	}

	s, err := NewServer(svc, store, Config{
		UserFile:     filepath.Join(t.TempDir(), "users.json"),
		SessionToken: "node-admin-secret",
		OpenToken:    "open-zone-secret",
	})
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()

	issueCookie := func(subject, role string) string {
		t.Helper()
		g := userGrant{
			Issuer:         localIssuer,
			Subject:        subject,
			Role:           "member",
			Scope:          zone.Secure,
			WorkspaceRoles: map[string]string{"ws-a": role},
		}
		if err := s.users.update(g, false); err != nil {
			t.Fatal(err)
		}
		s.users.mu.Lock()
		tok, err := s.users.sessionLocked(ctx, g, time.Now().Add(time.Hour))
		s.users.mu.Unlock()
		if err != nil {
			t.Fatal(err)
		}
		return tok
	}

	viewerTok := issueCookie("viewer-a", "viewer")
	opTok := issueCookie("op-a", "operator")
	adminTok := issueCookie("admin-a", "admin")

	callCookie := func(cookie, seatID, body string) *httptest.ResponseRecorder {
		req := httptest.NewRequest(http.MethodPost, "https://localhost/api/seats/"+seatID+"/restart", strings.NewReader(body))
		req.Header.Set("Origin", "https://localhost")
		req.Header.Set("Content-Type", "application/json")
		req.Header.Set("X-Nerv-Workspace", "ws-a")
		if cookie != "" {
			req.AddCookie(&http.Cookie{Name: "nerv_sso", Value: cookie})
		}
		w := httptest.NewRecorder()
		s.ServeHTTP(w, req)
		return w
	}

	// 1. Unauthenticated -> 401
	if w := callCookie("", "exclusive-a", `{}`); w.Code != http.StatusUnauthorized {
		t.Fatalf("unauthenticated restart: got %d, want 401 (%s)", w.Code, w.Body.String())
	}

	// 2. Open-zone bearer token -> 403
	openReq := httptest.NewRequest(http.MethodPost, "https://localhost/api/seats/exclusive-a/restart", strings.NewReader(`{}`))
	openReq.Header.Set("Authorization", "Bearer open-zone-secret")
	openW := httptest.NewRecorder()
	s.ServeHTTP(openW, openReq)
	if openW.Code != http.StatusForbidden {
		t.Fatalf("open-zone restart: got %d, want 403 (%s)", openW.Code, openW.Body.String())
	}

	// 3. Workspace viewer -> 403
	if w := callCookie(viewerTok, "exclusive-a", `{}`); w.Code != http.StatusForbidden {
		t.Fatalf("viewer restart: got %d, want 403 (%s)", w.Code, w.Body.String())
	}

	// 4. Workspace operator on outside-workspace seat -> 404
	if w := callCookie(opTok, "exclusive-b", `{}`); w.Code != http.StatusNotFound {
		t.Fatalf("outside-workspace restart: got %d, want 404 (%s)", w.Code, w.Body.String())
	}

	// 5. Workspace operator & admin on shared seat -> 409 Conflict
	if w := callCookie(opTok, "shared-seat", `{}`); w.Code != http.StatusConflict {
		t.Fatalf("operator shared-seat restart: got %d, want 409 (%s)", w.Code, w.Body.String())
	}
	if w := callCookie(adminTok, "shared-seat", `{}`); w.Code != http.StatusConflict {
		t.Fatalf("workspace admin shared-seat restart: got %d, want 409 (%s)", w.Code, w.Body.String())
	}

	// 6. Workspace operator on exclusive seat -> 200 OK, recycles worker, resets OAuth cache, preserves history & instructions
	w := callCookie(opTok, "exclusive-a", `{"zone":"secure"}`)
	if w.Code != http.StatusOK {
		t.Fatalf("exclusive seat restart: got %d, want 200 (%s)", w.Code, w.Body.String())
	}
	var res app.RestartSeatResult
	if err := json.Unmarshal(w.Body.Bytes(), &res); err != nil {
		t.Fatalf("decode restart response: %v", err)
	}
	if !res.Restarted || res.SeatID != "exclusive-a" || res.StoppedWorkers != 1 {
		t.Fatalf("unexpected restart result: %+v", res)
	}
	codexDel.mu.Lock()
	closedCount := len(codexDel.closedHomes)
	closedHome := ""
	if closedCount > 0 {
		closedHome = codexDel.closedHomes[0]
	}
	oauthResets := codexDel.oauthResets
	codexDel.mu.Unlock()
	if closedCount == 0 || !strings.HasSuffix(closedHome, filepath.Join("session-homes", "secure", "codex-exclusive-a")) {
		t.Fatalf("expected CloseWorkersForHome on codex-exclusive-a, got %q (count=%d)", closedHome, closedCount)
	}
	if oauthResets != 1 {
		t.Fatalf("expected OAuth cache reset count 1, got %d", oauthResets)
	}
	if _, err := os.Stat(sessionFile); err != nil {
		t.Fatalf("expected persisted session binding to be preserved after restart: %v", err)
	}
	seatsAfter, err := svc.ListSeats(ctx, zone.Secure)
	if err != nil || seatsAfter["exclusive-a"].Instructions != "keep my instructions" {
		t.Fatalf("expected seat instructions preserved after restart, got %+v err=%v", seatsAfter["exclusive-a"], err)
	}

	// 7. Node-level secure manager can restart shared seat -> 200 OK
	nodeReq := httptest.NewRequest(http.MethodPost, "https://localhost/api/seats/shared-seat/restart", strings.NewReader(`{}`))
	nodeReq.Header.Set("Authorization", "Bearer node-admin-secret")
	nodeW := httptest.NewRecorder()
	s.ServeHTTP(nodeW, nodeReq)
	if nodeW.Code != http.StatusOK {
		t.Fatalf("node manager shared-seat restart: got %d, want 200 (%s)", nodeW.Code, nodeW.Body.String())
	}

	// 8. Non-existent seat -> 404
	missReq := httptest.NewRequest(http.MethodPost, "https://localhost/api/seats/no-such-seat/restart", strings.NewReader(`{}`))
	missReq.Header.Set("Authorization", "Bearer node-admin-secret")
	missW := httptest.NewRecorder()
	s.ServeHTTP(missW, missReq)
	if missW.Code != http.StatusNotFound {
		t.Fatalf("missing seat restart: got %d, want 404 (%s)", missW.Code, missW.Body.String())
	}
}
