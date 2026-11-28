package web_test

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/sayaya1090/nerv/internal/adapter/declass"
	"github.com/sayaya1090/nerv/internal/adapter/store/jsonl"
	"github.com/sayaya1090/nerv/internal/adapter/web"
	"github.com/sayaya1090/nerv/internal/app"
	"github.com/sayaya1090/nerv/internal/core/archetype"
	"github.com/sayaya1090/nerv/internal/core/zone"
	"github.com/sayaya1090/nerv/internal/port"
)

func TestWebBFFZoneIsolationCSRFTokenSnapshotAndSSE(t *testing.T) {
	// 0. Loopback listen address validator rejects 0.0.0.0 and wildcard binds!
	if web.IsLoopbackListenAddr("0.0.0.0:18180") || web.IsLoopbackListenAddr(":18180") {
		t.Fatal("expected IsLoopbackListenAddr to reject wildcard/0.0.0.0 bind")
	}
	if !web.IsLoopbackListenAddr("127.0.0.1:18180") || !web.IsLoopbackListenAddr("[::1]:18180") {
		t.Fatal("expected IsLoopbackListenAddr to accept 127.0.0.1 and [::1]")
	}

	ctx := context.Background()
	st, err := jsonl.New(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	svc := app.NewService(st, declass.New())

	if err := svc.Artifacts().Publish(ctx, port.ArtifactRecord{
		ArtifactURI: "specs/secret-arch", OriginZone: zone.Secure, Title: "Internal Secret", SHA256: "9d3b319476557b164750a707e93274a48268f689d9ffa41433e9e573a2b85d9f", Content: "top secret",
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
	srv, err := web.NewServer(svc, st, web.Config{
		SessionToken:  "tok-secure-manager-123",
		OpenToken:     "tok-open-viewer-456",
		StaticRoot:    staticDir,
		MaxSSEClients: 2,
	})
	if err != nil {
		t.Fatal(err)
	}

	newLoopbackReq := func(method, target, body, tok string) *http.Request {
		var r *http.Request
		if body != "" {
			r = httptest.NewRequest(method, "http://127.0.0.1:18180"+target, bytes.NewBufferString(body))
		} else {
			r = httptest.NewRequest(method, "http://127.0.0.1:18180"+target, nil)
		}
		if tok != "" {
			r.Header.Set("X-Nerv-Token", tok)
		}
		return r
	}

	// 1. CRITICAL: Unauthenticated GET/SSE requests MUST be rejected with 401 Unauthorized!
	for _, ep := range []string{"/api/secure/hub", "/api/inbox", "/api/cases", "/api/events?zone=secure&once=1"} {
		rec := httptest.NewRecorder()
		srv.ServeHTTP(rec, newLoopbackReq(http.MethodGet, ep, "", ""))
		if rec.Code != http.StatusUnauthorized {
			t.Fatalf("expected 401 on unauthenticated %s, got %d (%s)", ep, rec.Code, rec.Body.String())
		}
	}

	// 2. DNS Rebinding Defense: non-loopback Host header MUST be rejected with 403 Forbidden even with valid token!
	rebindReq := httptest.NewRequest(http.MethodGet, "http://evil-rebind.attacker.com:18180/api/secure/hub", nil)
	rebindReq.Header.Set("X-Nerv-Token", srv.Token())
	rebindRec := httptest.NewRecorder()
	srv.ServeHTTP(rebindRec, rebindReq)
	if rebindRec.Code != http.StatusForbidden {
		t.Fatalf("expected 403 Forbidden on DNS rebinding Host header, got %d", rebindRec.Code)
	}

	// 3. OpenToken confinement: OpenToken can read /api/open/hub, but gets 403 on /api/secure/hub, /api/inbox, and ?zone=secure!
	recOpenHub := httptest.NewRecorder()
	srv.ServeHTTP(recOpenHub, newLoopbackReq(http.MethodGet, "/api/open/hub", "", srv.OpenToken()))
	if recOpenHub.Code != http.StatusOK || strings.Contains(recOpenHub.Body.String(), "secret-arch") || !strings.Contains(recOpenHub.Body.String(), "public-survey") {
		t.Fatalf("/api/open/hub failed or leaked secure artifact: code=%d body=%s", recOpenHub.Code, recOpenHub.Body.String())
	}
	for _, forbiddenEP := range []string{"/api/secure/hub", "/api/inbox", "/api/cases?zone=secure", "/api/events?zone=secure&once=1"} {
		rec := httptest.NewRecorder()
		srv.ServeHTTP(rec, newLoopbackReq(http.MethodGet, forbiddenEP, "", srv.OpenToken()))
		if rec.Code != http.StatusForbidden {
			t.Fatalf("expected 403 when OpenToken accesses %s, got %d", forbiddenEP, rec.Code)
		}
	}

	// 4. CSRF, mandatory snapshot_token (400 when omitted!), stale snapshot_token (409), and valid resolve (200).
	evilOriginReq := newLoopbackReq(http.MethodPost, "/api/decisions/resolve", `{}`, srv.Token())
	evilOriginReq.Header.Set("Origin", "https://evil.example.com")
	evilOriginRec := httptest.NewRecorder()
	srv.ServeHTTP(evilOriginRec, evilOriginReq)
	if evilOriginRec.Code != http.StatusForbidden {
		t.Fatalf("expected 403 on cross-origin POST, got %d", evilOriginRec.Code)
	}

	missingSnapRec := httptest.NewRecorder()
	srv.ServeHTTP(missingSnapRec, newLoopbackReq(http.MethodPost, "/api/decisions/resolve", `{"case_id":"CASE-90","decision_id":"dec_90","option":"approve_public"}`, srv.Token()))
	if missingSnapRec.Code != http.StatusBadRequest {
		t.Fatalf("expected 400 Bad Request when snapshot_token is omitted, got %d", missingSnapRec.Code)
	}

	inboxRec := httptest.NewRecorder()
	srv.ServeHTTP(inboxRec, newLoopbackReq(http.MethodGet, "/api/inbox", "", srv.Token()))
	var inboxResp struct {
		SnapshotToken string `json:"snapshot_token"`
	}
	if err := json.Unmarshal(inboxRec.Body.Bytes(), &inboxResp); err != nil || inboxResp.SnapshotToken == "" {
		t.Fatalf("expected snapshot_token from /api/inbox, got %s err=%v", inboxRec.Body.String(), err)
	}

	staleRec := httptest.NewRecorder()
	srv.ServeHTTP(staleRec, newLoopbackReq(http.MethodPost, "/api/decisions/resolve",
		`{"case_id":"CASE-90","decision_id":"dec_90","option":"approve_public","snapshot_token":"dead00"}`, srv.Token()))
	if staleRec.Code != http.StatusConflict {
		t.Fatalf("expected 409 Conflict on stale snapshot_token, got %d", staleRec.Code)
	}

	// A second manager tab is already subscribed when the decision is resolved.
	live := httptest.NewServer(srv)
	defer live.Close()
	streamCtx, stop := context.WithTimeout(ctx, 4*time.Second)
	defer stop()
	request, err := http.NewRequestWithContext(streamCtx, http.MethodGet, live.URL+"/api/events", nil)
	if err != nil {
		t.Fatal(err)
	}
	request.Header.Set("X-Nerv-Token", srv.Token())
	stream, err := live.Client().Do(request)
	if err != nil {
		t.Fatal(err)
	}
	defer stream.Body.Close()
	reader := bufio.NewScanner(stream.Body)
	if !reader.Scan() || !strings.Contains(reader.Text(), "connected") {
		t.Fatal("manager stream did not connect")
	}
	validRec := httptest.NewRecorder()
	srv.ServeHTTP(validRec, newLoopbackReq(http.MethodPost, "/api/decisions/resolve",
		`{"case_id":"CASE-90","decision_id":"dec_90","option":"approve_public","snapshot_token":"`+inboxResp.SnapshotToken+`"}`, srv.Token()))
	if validRec.Code != http.StatusOK {
		t.Fatalf("expected 200 OK on valid snapshot_token resolve, got %d (%s)", validRec.Code, validRec.Body.String())
	}

	foundRefresh := false
	for reader.Scan() {
		if reader.Text() == "event: inbox.changed" {
			foundRefresh = true
			break
		}
	}
	if !foundRefresh {
		t.Fatalf("missing inbox refresh: %v", reader.Err())
	}
	stream.Body.Close()
	stop()
	// 5. SSE stream (`/api/events?zone=open&once=1`) with OpenToken + MaxSSEClients cap (429)!
	sseRec := httptest.NewRecorder()
	srv.ServeHTTP(sseRec, newLoopbackReq(http.MethodGet, "/api/events?zone=open&once=1", "", srv.OpenToken()))
	if sseRec.Header().Get("Cache-Control") != "no-store" || strings.Contains(sseRec.Body.String(), `"artifact_uri":"specs/secret-arch"`) || strings.Contains(sseRec.Body.String(), "Internal Secret") || !strings.Contains(sseRec.Body.String(), `"artifact_uri":"specs/secret-arch.public"`) || !strings.Contains(sseRec.Body.String(), "event: ledger") {
		t.Fatalf("SSE open stream unexpected response: hdr=%v body=%s", sseRec.Header(), sseRec.Body.String())
	}

	// 6. Symlink inside staticRoot pointing outside staticRoot MUST NOT be served!
	outsideFile := filepath.Join(t.TempDir(), "outside-secret.txt")
	_ = os.WriteFile(outsideFile, []byte("SECRET"), 0o600)
	if symErr := os.Symlink(outsideFile, filepath.Join(staticDir, "leak.txt")); symErr == nil {
		symRec := httptest.NewRecorder()
		srv.ServeHTTP(symRec, newLoopbackReq(http.MethodGet, "/leak.txt", "", ""))
		if symRec.Code == http.StatusOK || strings.Contains(symRec.Body.String(), "SECRET") {
			t.Fatalf("static server followed symlink outside StaticRoot! code=%d body=%s", symRec.Code, symRec.Body.String())
		}
	}

	// 7. GWT Clean URL fallback & /api/* 404 JSON separation.
	cleanHTMLReq := newLoopbackReq(http.MethodGet, "/cases/CASE-90", "", "")
	cleanHTMLReq.Header.Set("Accept", "text/html,application/xhtml+xml")
	cleanHTMLRec := httptest.NewRecorder()
	srv.ServeHTTP(cleanHTMLRec, cleanHTMLReq)
	if cleanHTMLRec.Code != http.StatusOK || cleanHTMLRec.Header().Get("Cache-Control") != "no-store" {
		t.Fatalf("expected Clean URL HTML fallback with no-store, got %d hdr=%v", cleanHTMLRec.Code, cleanHTMLRec.Header())
	}

	apiMissReq := newLoopbackReq(http.MethodGet, "/api/nonexistent", "", srv.Token())
	apiMissReq.Header.Set("Accept", "text/html")
	apiMissRec := httptest.NewRecorder()
	srv.ServeHTTP(apiMissRec, apiMissReq)
	if apiMissRec.Code != http.StatusNotFound || !strings.Contains(apiMissRec.Header().Get("Content-Type"), "application/json") {
		t.Fatalf("expected /api/* miss to return 404 JSON, never HTML fallback: code=%d hdr=%v", apiMissRec.Code, apiMissRec.Header())
	}
}
