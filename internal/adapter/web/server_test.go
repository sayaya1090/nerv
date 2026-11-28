package web_test

import (
	"bytes"
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/sayaya1090/nerv/internal/adapter/declass"
	"github.com/sayaya1090/nerv/internal/adapter/store/jsonl"
	"github.com/sayaya1090/nerv/internal/adapter/web"
	"github.com/sayaya1090/nerv/internal/app"
	"github.com/sayaya1090/nerv/internal/core/archetype"
	"github.com/sayaya1090/nerv/internal/core/zone"
	"github.com/sayaya1090/nerv/internal/port"
)

func TestWebBFFZoneIsolationCSRFTokenSnapshotAndSSE(t *testing.T) {
	ctx := context.Background()
	st, err := jsonl.New(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	svc := app.NewService(st, declass.New())

	// Seed a secure artifact, an open artifact, a seat, and a case with a pending decision.
	if err := svc.Artifacts().Publish(ctx, port.ArtifactRecord{
		ArtifactURI: "specs/secret-arch", OriginZone: zone.Secure, Title: "Internal Secret", Content: "top secret",
	}); err != nil {
		t.Fatal(err)
	}
	if err := svc.Artifacts().Publish(ctx, port.ArtifactRecord{
		ArtifactURI: "market/public-survey", OriginZone: zone.Open, ExternalSourced: true, Title: "Public Survey", Content: `{"ok":true}`,
	}); err != nil {
		t.Fatal(err)
	}
	if err := svc.ProvisionSeat(ctx, archetype.Seat{
		SeatID: "orders-api", ArchetypeID: archetype.BackendDev, Zone: zone.Secure,
		EndpointProfile: "local", Delegate: "codex", AllowedNamespaces: []string{"services/orders/**"},
	}, zone.EndpointProfile{Name: "local", Zone: zone.Secure, ApprovedForSecure: true}); err != nil {
		t.Fatal(err)
	}
	if _, err := svc.OpenCase(ctx, "CASE-90", "BFF 검증 케이스", zone.Secure, 30, 2.0); err != nil {
		t.Fatal(err)
	}
	if _, err := svc.RequestDeclassification(ctx, "CASE-90", "dec_90", "specs/secret-arch@v1", "공개 가능 요약본입니다."); err != nil {
		t.Fatal(err)
	}

	staticDir := t.TempDir()
	srv, err := web.NewServer(svc, st, web.Config{SessionToken: "tok-test-123456", StaticRoot: staticDir})
	if err != nil {
		t.Fatal(err)
	}

	// 1. /api/open/hub MUST NOT leak secure artifacts!
	reqOpenHub := httptest.NewRequest(http.MethodGet, "/api/open/hub", nil)
	recOpenHub := httptest.NewRecorder()
	srv.ServeHTTP(recOpenHub, reqOpenHub)
	if recOpenHub.Code != http.StatusOK || strings.Contains(recOpenHub.Body.String(), "secret-arch") {
		t.Fatalf("/api/open/hub leaked secure artifact or failed: code=%d body=%s", recOpenHub.Code, recOpenHub.Body.String())
	}
	if !strings.Contains(recOpenHub.Body.String(), "public-survey") {
		t.Fatalf("expected /api/open/hub to include open artifact, got %s", recOpenHub.Body.String())
	}

	// 2. CSRF & SessionToken enforcement on POST /api/decisions/resolve.
	noTokReq := httptest.NewRequest(http.MethodPost, "/api/decisions/resolve", bytes.NewBufferString(`{}`))
	noTokRec := httptest.NewRecorder()
	srv.ServeHTTP(noTokRec, noTokReq)
	if noTokRec.Code != http.StatusUnauthorized {
		t.Fatalf("expected 401 without X-Nerv-Token, got %d", noTokRec.Code)
	}

	evilOriginReq := httptest.NewRequest(http.MethodPost, "http://127.0.0.1:18180/api/decisions/resolve", bytes.NewBufferString(`{}`))
	evilOriginReq.Header.Set("Origin", "https://evil.example.com")
	evilOriginReq.Header.Set("X-Nerv-Token", srv.Token())
	evilOriginRec := httptest.NewRecorder()
	srv.ServeHTTP(evilOriginRec, evilOriginReq)
	if evilOriginRec.Code != http.StatusForbidden {
		t.Fatalf("expected 403 on cross-origin POST, got %d", evilOriginRec.Code)
	}

	// 3. Stale snapshot_token returns 409 Conflict; valid snapshot_token resolves 200 OK!
	inboxRec := httptest.NewRecorder()
	srv.ServeHTTP(inboxRec, httptest.NewRequest(http.MethodGet, "/api/inbox", nil))
	var inboxResp struct {
		SnapshotToken string `json:"snapshot_token"`
	}
	if err := json.Unmarshal(inboxRec.Body.Bytes(), &inboxResp); err != nil || inboxResp.SnapshotToken == "" {
		t.Fatalf("expected snapshot_token from /api/inbox, got %s err=%v", inboxRec.Body.String(), err)
	}

	staleBody := `{"case_id":"CASE-90","decision_id":"dec_90","option":"approve_public","snapshot_token":"dead00"}`
	staleReq := httptest.NewRequest(http.MethodPost, "/api/decisions/resolve", bytes.NewBufferString(staleBody))
	staleReq.Header.Set("X-Nerv-Token", srv.Token())
	staleRec := httptest.NewRecorder()
	srv.ServeHTTP(staleRec, staleReq)
	if staleRec.Code != http.StatusConflict {
		t.Fatalf("expected 409 Conflict on stale snapshot_token, got %d", staleRec.Code)
	}

	validBody := `{"case_id":"CASE-90","decision_id":"dec_90","option":"approve_public","snapshot_token":"` + inboxResp.SnapshotToken + `"}`
	validReq := httptest.NewRequest(http.MethodPost, "/api/decisions/resolve", bytes.NewBufferString(validBody))
	validReq.Header.Set("X-Nerv-Token", srv.Token())
	validRec := httptest.NewRecorder()
	srv.ServeHTTP(validRec, validReq)
	if validRec.Code != http.StatusOK {
		t.Fatalf("expected 200 OK on valid snapshot_token resolve, got %d (%s)", validRec.Code, validRec.Body.String())
	}

	// 4. SSE stream (`/api/events?zone=open&once=1`) emits only open-zone events with Cache-Control: no-store.
	sseReq := httptest.NewRequest(http.MethodGet, "/api/events?zone=open&once=1", nil)
	sseRec := httptest.NewRecorder()
	srv.ServeHTTP(sseRec, sseReq)
	if sseRec.Header().Get("Cache-Control") != "no-store" || strings.Contains(sseRec.Body.String(), "secret-arch") {
		t.Fatalf("SSE open stream leaked secure event or missed no-store: hdr=%v body=%s", sseRec.Header(), sseRec.Body.String())
	}
	if !strings.Contains(sseRec.Body.String(), "event: ledger") {
		t.Fatalf("expected SSE ledger event frame, got %s", sseRec.Body.String())
	}

	// 5. GWT cache-control & Clean URL fallback invariants (WEB_UI.md §5.2 & §5.3).
	cleanHTMLReq := httptest.NewRequest(http.MethodGet, "/cases/CASE-90", nil)
	cleanHTMLReq.Header.Set("Accept", "text/html,application/xhtml+xml")
	cleanHTMLRec := httptest.NewRecorder()
	srv.ServeHTTP(cleanHTMLRec, cleanHTMLReq)
	if cleanHTMLRec.Code != http.StatusOK || cleanHTMLRec.Header().Get("Cache-Control") != "no-store" {
		t.Fatalf("expected Clean URL HTML fallback with no-store, got %d hdr=%v", cleanHTMLRec.Code, cleanHTMLRec.Header())
	}

	apiMissReq := httptest.NewRequest(http.MethodGet, "/api/nonexistent", nil)
	apiMissReq.Header.Set("Accept", "text/html")
	apiMissRec := httptest.NewRecorder()
	srv.ServeHTTP(apiMissRec, apiMissReq)
	if apiMissRec.Code != http.StatusNotFound || !strings.Contains(apiMissRec.Header().Get("Content-Type"), "application/json") {
		t.Fatalf("expected /api/* miss to return 404 JSON, never HTML fallback: code=%d hdr=%v", apiMissRec.Code, apiMissRec.Header())
	}
}
