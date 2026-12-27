package web

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"

	"github.com/sayaya1090/nerv/internal/adapter/declass"
	"github.com/sayaya1090/nerv/internal/adapter/delegate"
	"github.com/sayaya1090/nerv/internal/adapter/store/jsonl"
	"github.com/sayaya1090/nerv/internal/app"
	"github.com/sayaya1090/nerv/internal/core/archetype"
	"github.com/sayaya1090/nerv/internal/core/zone"
)

type fakeMagiControlClient struct {
	mu           sync.Mutex
	readStatus   delegate.MagiControlStatus
	readErr      error
	compactErr   error
	councilErr   error
	compactCalls int
	councilCalls int
	lastEnabled  bool
	blockCompact chan struct{}
	compactHit   chan struct{}
}

func (f *fakeMagiControlClient) ReadControls(_ context.Context, _, _ string) (delegate.MagiControlStatus, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.readErr != nil {
		return delegate.MagiControlStatus{CouncilReadable: false}, f.readErr
	}
	return f.readStatus, nil
}

func (f *fakeMagiControlClient) Compact(_ context.Context, _, _ string) error {
	f.mu.Lock()
	f.compactCalls++
	block := f.blockCompact
	hit := f.compactHit
	err := f.compactErr
	f.mu.Unlock()
	if hit != nil {
		select {
		case hit <- struct{}{}:
		default:
		}
	}
	if block != nil {
		<-block
	}
	return err
}

func (f *fakeMagiControlClient) SetCouncilMode(_ context.Context, _, _ string, enabled bool) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.councilCalls++
	f.lastEnabled = enabled
	return f.councilErr
}

func setupSessionControlsTestServer(t *testing.T, client delegate.MagiControlClient) (*Server, *delegate.SessionControlRegistry) {
	t.Helper()
	ctx := context.Background()
	store, err := jsonl.New(t.TempDir())
	if err != nil {
		t.Fatalf("jsonl.New: %v", err)
	}
	svc := app.NewService(store, declass.New())
	ep := zone.EndpointProfile{Name: "local", Zone: zone.Secure, ApprovedForSecure: true}
	if err := svc.ProvisionSeat(ctx, archetype.Seat{
		SeatID:            "magi-seat",
		ArchetypeID:       archetype.BackendDev,
		Delegate:          "magi",
		Zone:              zone.Secure,
		EndpointProfile:   "local",
		AllowedNamespaces: []string{"services/**"},
	}, ep); err != nil {
		t.Fatalf("provision magi seat: %v", err)
	}
	if err := svc.ProvisionSeat(ctx, archetype.Seat{
		SeatID:            "codex-seat",
		ArchetypeID:       archetype.BackendDev,
		Delegate:          "codex",
		Zone:              zone.Secure,
		EndpointProfile:   "local",
		AllowedNamespaces: []string{"services/**"},
	}, ep); err != nil {
		t.Fatalf("provision codex seat: %v", err)
	}
	srv, err := NewServer(svc, store, Config{SessionToken: "sec-token", OpenToken: "open-token"})
	if err != nil {
		t.Fatalf("NewServer: %v", err)
	}
	reg := delegate.NewSessionControlRegistry()
	srv.magiControls = client
	srv.sessionControls = reg
	return srv, reg
}

func TestSeatSessionControls_NonMagiReturnsUnsupported(t *testing.T) {
	srv, _ := setupSessionControlsTestServer(t, &fakeMagiControlClient{})
	req := httptest.NewRequest(http.MethodGet, "http://127.0.0.1:8080/api/seats/codex-seat/sessions/sess-1/controls?zone=secure", nil)
	req.Header.Set("Authorization", "Bearer sec-token")
	rec := httptest.NewRecorder()
	srv.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("expected 200, got %d: %s", rec.Code, rec.Body.String())
	}
	var body sessionControlsResponse
	if err := json.Unmarshal(rec.Body.Bytes(), &body); err != nil {
		t.Fatalf("unmarshal: %v", err)
	}
	if body.Supported {
		t.Fatalf("expected supported=false for codex harness, got true")
	}

	postReq := httptest.NewRequest(http.MethodPost, "http://127.0.0.1:8080/api/seats/codex-seat/sessions/sess-1/compact?zone=secure", strings.NewReader(`{}`))
	postReq.Header.Set("Authorization", "Bearer sec-token")
	postRec := httptest.NewRecorder()
	srv.ServeHTTP(postRec, postReq)
	if postRec.Code != http.StatusBadRequest {
		t.Fatalf("expected 400 for non-magi compact, got %d: %s", postRec.Code, postRec.Body.String())
	}
}

func TestSeatSessionControls_UnreadableCouncilNeverReportedAsDisabled(t *testing.T) {
	fake := &fakeMagiControlClient{readErr: errors.New("socket timeout")}
	srv, reg := setupSessionControlsTestServer(t, fake)
	reg.RegisterMagiSocket("secure", "magi-seat", "/tmp/fake.sock", "sess-1", "sess-1")

	req := httptest.NewRequest(http.MethodGet, "http://127.0.0.1:8080/api/seats/magi-seat/sessions/sess-1/controls?zone=secure", nil)
	req.Header.Set("Authorization", "Bearer sec-token")
	rec := httptest.NewRecorder()
	srv.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("expected 200, got %d: %s", rec.Code, rec.Body.String())
	}
	var body sessionControlsResponse
	if err := json.Unmarshal(rec.Body.Bytes(), &body); err != nil {
		t.Fatalf("unmarshal: %v", err)
	}
	if !body.Supported || body.CouncilReadable || body.CouncilEnabled != nil {
		t.Fatalf("expected supported=true, council_readable=false, council_enabled=nil, got %+v", body)
	}
	if body.Error == "" {
		t.Fatalf("expected error message when unreadable")
	}
}

func TestSeatSessionControls_PermissionsStaleSessionAndDuplicateCompactGuard(t *testing.T) {
	enabled := true
	fake := &fakeMagiControlClient{
		readStatus: delegate.MagiControlStatus{
			SessionID:       "sess-1",
			ActiveSessionID: "sess-1",
			ContextPercent:  64,
			CouncilEnabled:  &enabled,
			CouncilReadable: true,
		},
		blockCompact: make(chan struct{}),
		compactHit:   make(chan struct{}, 1),
	}
	srv, reg := setupSessionControlsTestServer(t, fake)
	reg.RegisterMagiSocket("secure", "magi-seat", "/tmp/fake.sock", "sess-1", "sess-1")

	// 1. Unauthorized / open-token rejected on POST compact & council-mode
	unauthReq := httptest.NewRequest(http.MethodPost, "http://127.0.0.1:8080/api/seats/magi-seat/sessions/sess-1/compact?zone=secure", strings.NewReader(`{}`))
	unauthReq.Header.Set("Authorization", "Bearer open-token")
	unauthRec := httptest.NewRecorder()
	srv.ServeHTTP(unauthRec, unauthReq)
	if unauthRec.Code != http.StatusForbidden && unauthRec.Code != http.StatusUnauthorized {
		t.Fatalf("expected 401/403 for open token, got %d", unauthRec.Code)
	}

	// 2. Stale session rejected with 409 Conflict
	staleReq := httptest.NewRequest(http.MethodPost, "http://127.0.0.1:8080/api/seats/magi-seat/sessions/sess-OLD/compact?zone=secure", strings.NewReader(`{}`))
	staleReq.Header.Set("Authorization", "Bearer sec-token")
	staleRec := httptest.NewRecorder()
	srv.ServeHTTP(staleRec, staleReq)
	if staleRec.Code != http.StatusConflict {
		t.Fatalf("expected 409 for stale session compact, got %d: %s", staleRec.Code, staleRec.Body.String())
	}

	staleCouncilReq := httptest.NewRequest(http.MethodPost, "http://127.0.0.1:8080/api/seats/magi-seat/sessions/sess-OLD/council-mode?zone=secure", strings.NewReader(`{"enabled":false}`))
	staleCouncilReq.Header.Set("Authorization", "Bearer sec-token")
	staleCouncilRec := httptest.NewRecorder()
	srv.ServeHTTP(staleCouncilRec, staleCouncilReq)
	if staleCouncilRec.Code != http.StatusConflict {
		t.Fatalf("expected 409 for stale session council-mode, got %d", staleCouncilRec.Code)
	}

	// 3. Duplicate in-flight compact blocked with 409 Conflict
	var wg sync.WaitGroup
	wg.Add(1)
	var firstCode int
	go func() {
		defer wg.Done()
		r1 := httptest.NewRequest(http.MethodPost, "http://127.0.0.1:8080/api/seats/magi-seat/sessions/sess-1/compact?zone=secure", strings.NewReader(`{}`))
		r1.Header.Set("Authorization", "Bearer sec-token")
		rec1 := httptest.NewRecorder()
		srv.ServeHTTP(rec1, r1)
		firstCode = rec1.Code
	}()
	<-fake.compactHit

	r2 := httptest.NewRequest(http.MethodPost, "http://127.0.0.1:8080/api/seats/magi-seat/sessions/sess-1/compact?zone=secure", strings.NewReader(`{}`))
	r2.Header.Set("Authorization", "Bearer sec-token")
	rec2 := httptest.NewRecorder()
	srv.ServeHTTP(rec2, r2)
	if rec2.Code != http.StatusConflict {
		t.Fatalf("expected 409 for duplicate in-flight compact, got %d: %s", rec2.Code, rec2.Body.String())
	}
	close(fake.blockCompact)
	wg.Wait()
	if firstCode != http.StatusOK {
		t.Fatalf("expected first compact to return 200, got %d", firstCode)
	}

	// 4. Council mode update succeeds on matching active session
	cReq := httptest.NewRequest(http.MethodPost, "http://127.0.0.1:8080/api/seats/magi-seat/sessions/sess-1/council-mode?zone=secure", strings.NewReader(`{"enabled":false}`))
	cReq.Header.Set("Authorization", "Bearer sec-token")
	cRec := httptest.NewRecorder()
	srv.ServeHTTP(cRec, cReq)
	if cRec.Code != http.StatusOK {
		t.Fatalf("expected 200 for council-mode update, got %d: %s", cRec.Code, cRec.Body.String())
	}
	if fake.councilCalls != 1 || fake.lastEnabled != false {
		t.Fatalf("expected councilCalls=1 lastEnabled=false, got calls=%d enabled=%v", fake.councilCalls, fake.lastEnabled)
	}
}

func TestSessionControlsSocketBinding(t *testing.T) {
	reg := delegate.NewSessionControlRegistry()
	reg.RegisterMagiSocket("secure", "seat", "old", "session-a", "a")
	reg.RegisterMagiSocket("secure", "seat", "new", "session-a", "b")
	reg.RegisterMagiSocket("secure", "seat", "other", "session-b", "c")
	reg.UnregisterMagiSocket("secure", "seat", "old")
	for _, tc := range []struct{ session, path, native string }{
		{"session-a", "new", "b"}, {"session-b", "other", "c"},
	} {
		if path, native, ok := reg.LookupMagiSocket("secure", "seat", tc.session); !ok || path != tc.path || native != tc.native {
			t.Fatalf("wrong binding for %s: %s %s", tc.session, path, native)
		}
		if _, _, ok := reg.LookupMagiSocket("open", "seat", tc.session); ok {
			t.Fatal("secure socket visible to open zone")
		}
	}
}
