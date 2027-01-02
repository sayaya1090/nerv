package web_test

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/gorilla/websocket"

	"github.com/sayaya1090/nerv/internal/adapter/config"
	"github.com/sayaya1090/nerv/internal/adapter/connector"
	"github.com/sayaya1090/nerv/internal/adapter/declass"
	"github.com/sayaya1090/nerv/internal/adapter/delegate"
	"github.com/sayaya1090/nerv/internal/adapter/store/jsonl"
	"github.com/sayaya1090/nerv/internal/adapter/web"
	"github.com/sayaya1090/nerv/internal/app"
	"github.com/sayaya1090/nerv/internal/core/archetype"
	"github.com/sayaya1090/nerv/internal/core/caseflow"
	"github.com/sayaya1090/nerv/internal/core/delivery"
	"github.com/sayaya1090/nerv/internal/core/dossier"
	"github.com/sayaya1090/nerv/internal/core/ledger"
	"github.com/sayaya1090/nerv/internal/core/pact"
	"github.com/sayaya1090/nerv/internal/core/telemetry"
	"github.com/sayaya1090/nerv/internal/core/workspace"
	"github.com/sayaya1090/nerv/internal/core/zone"
	"github.com/sayaya1090/nerv/internal/port"
)

func TestWebBFFZoneIsolationCSRFTokenSnapshotAndSSE(t *testing.T) {
	t.Parallel()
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

	// 1. CRITICAL: Unauthenticated GET requests MUST be rejected with 401 Unauthorized!
	for _, ep := range []string{"/api/secure/hub", "/api/inbox", "/api/cases", "/api/telemetry/usage?zone=secure", "/api/settings", "/api/doctor"} {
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
	for _, forbiddenEP := range []string{"/api/secure/hub", "/api/inbox", "/api/cases?zone=secure", "/api/telemetry/usage?zone=secure", "/api/doctor"} {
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

	// Pre-decision inquiry: OpenToken is forbidden (403), Manager succeeds (200) AND preserves snapshot_token!
	openAskRec := httptest.NewRecorder()
	srv.ServeHTTP(openAskRec, newLoopbackReq(http.MethodPost, "/api/decisions/ask",
		`{"case_id":"CASE-90","decision_id":"dec_90","question":"원가율이 포함됐나요?"}`, srv.OpenToken()))
	if openAskRec.Code != http.StatusForbidden {
		t.Fatalf("expected 403 Forbidden when OpenToken posts to /api/decisions/ask, got %d", openAskRec.Code)
	}
	askRec := httptest.NewRecorder()
	srv.ServeHTTP(askRec, newLoopbackReq(http.MethodPost, "/api/decisions/ask",
		`{"case_id":"CASE-90","decision_id":"dec_90","target_seat":"orders-api","session_id":"review-s2","question":"원가율이 포함됐나요?"}`, srv.Token()))
	if askRec.Code != http.StatusOK || !strings.Contains(askRec.Body.String(), "원가율이 포함됐나요?") || !strings.Contains(askRec.Body.String(), `"session_id":"review-s2"`) || !strings.Contains(askRec.Body.String(), `"delegate":"coordinator"`) || !strings.Contains(askRec.Body.String(), `"source":"context_brief"`) {
		t.Fatalf("expected 200 OK with session_id=review-s2 coordinator context_brief from /api/decisions/ask, got %d: %s", askRec.Code, askRec.Body.String())
	}

	// High-risk decision MUST reject omitted evidence_token AND client-only self-reported `"evidence_viewed": true`!
	noEvRec := httptest.NewRecorder()
	srv.ServeHTTP(noEvRec, newLoopbackReq(http.MethodPost, "/api/decisions/resolve",
		`{"case_id":"CASE-90","decision_id":"dec_90","option":"approve_public","snapshot_token":"`+inboxResp.SnapshotToken+`"}`, srv.Token()))
	if noEvRec.Code != http.StatusBadRequest {
		t.Fatalf("expected 400 Bad Request when evidence_token is omitted on RiskHigh approval, got %d (%s)", noEvRec.Code, noEvRec.Body.String())
	}
	selfReportRec := httptest.NewRecorder()
	srv.ServeHTTP(selfReportRec, newLoopbackReq(http.MethodPost, "/api/decisions/resolve",
		`{"case_id":"CASE-90","decision_id":"dec_90","option":"approve_public","snapshot_token":"`+inboxResp.SnapshotToken+`","evidence_viewed":true}`, srv.Token()))
	if selfReportRec.Code != http.StatusBadRequest {
		t.Fatalf("expected 400 Bad Request when client sends self-reported evidence_viewed=true without server evidence_token, got %d (%s)", selfReportRec.Code, selfReportRec.Body.String())
	}

	// Mint a server-issued one-time evidence_token via POST /api/decisions/evidence (OpenToken MUST get 403!).
	openEvRec := httptest.NewRecorder()
	srv.ServeHTTP(openEvRec, newLoopbackReq(http.MethodPost, "/api/decisions/evidence",
		`{"case_id":"CASE-90","decision_id":"dec_90"}`, srv.OpenToken()))
	if openEvRec.Code != http.StatusForbidden {
		t.Fatalf("expected 403 Forbidden when OpenToken posts to /api/decisions/evidence, got %d", openEvRec.Code)
	}
	evMintRec := httptest.NewRecorder()
	srv.ServeHTTP(evMintRec, newLoopbackReq(http.MethodPost, "/api/decisions/evidence",
		`{"case_id":"CASE-90","decision_id":"dec_90"}`, srv.Token()))
	if evMintRec.Code != http.StatusOK {
		t.Fatalf("expected 200 OK from /api/decisions/evidence, got %d (%s)", evMintRec.Code, evMintRec.Body.String())
	}
	var evMintResp struct {
		EvidenceToken string `json:"evidence_token"`
	}
	if err := json.Unmarshal(evMintRec.Body.Bytes(), &evMintResp); err != nil || !strings.HasPrefix(evMintResp.EvidenceToken, "evtok_") {
		t.Fatalf("expected evtok_* from /api/decisions/evidence, got %s err=%v", evMintRec.Body.String(), err)
	}

	validRec := httptest.NewRecorder()
	srv.ServeHTTP(validRec, newLoopbackReq(http.MethodPost, "/api/decisions/resolve",
		`{"case_id":"CASE-90","decision_id":"dec_90","option":"approve_public","snapshot_token":"`+inboxResp.SnapshotToken+`","evidence_token":"`+evMintResp.EvidenceToken+`"}`, srv.Token()))
	if validRec.Code != http.StatusOK {
		t.Fatalf("expected 200 OK on valid snapshot_token + server evidence_token resolve, got %d (%s)", validRec.Code, validRec.Body.String())
	}

	// Reusing a consumed evidence_token on another high-risk card MUST fail (400)!
	if _, err := svc.RequestDeclassification(ctx, "CASE-90", "dec_91", "specs/secret-arch@v1", "두 번째 요약본"); err != nil {
		t.Fatal(err)
	}
	inboxRec2 := httptest.NewRecorder()
	srv.ServeHTTP(inboxRec2, newLoopbackReq(http.MethodGet, "/api/inbox", "", srv.Token()))
	var inboxResp2 struct {
		SnapshotToken string `json:"snapshot_token"`
	}
	_ = json.Unmarshal(inboxRec2.Body.Bytes(), &inboxResp2)
	replayRec := httptest.NewRecorder()
	srv.ServeHTTP(replayRec, newLoopbackReq(http.MethodPost, "/api/decisions/resolve",
		`{"case_id":"CASE-90","decision_id":"dec_91","option":"approve_public","snapshot_token":"`+inboxResp2.SnapshotToken+`","evidence_token":"`+evMintResp.EvidenceToken+`"}`, srv.Token()))
	if replayRec.Code != http.StatusBadRequest {
		t.Fatalf("expected 400 Bad Request when replaying consumed/cross-card evidence_token, got %d", replayRec.Code)
	}

	// 5. Removed legacy `/api/events` SSE endpoint MUST return 404 (WebSocket `/api/stream` is sole realtime channel)!
	sseGoneRec := httptest.NewRecorder()
	srv.ServeHTTP(sseGoneRec, newLoopbackReq(http.MethodGet, "/api/events?zone=open&once=1", "", srv.OpenToken()))
	if sseGoneRec.Code != http.StatusNotFound {
		t.Fatalf("expected 404 Not Found on removed /api/events SSE route, got %d (%s)", sseGoneRec.Code, sseGoneRec.Body.String())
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

func TestWebBFFGraphAndKanbanPayloadsRespectZoneIsolation(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	st, err := jsonl.New(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	svc := app.NewService(st, declass.New())

	if err := svc.ProvisionSeat(ctx, archetype.Seat{
		SeatID: "orders-api", ArchetypeID: archetype.BackendDev, Zone: zone.Secure,
		EndpointProfile: "local", Delegate: "codex", AllowedNamespaces: []string{"services/orders/**"},
	}, zone.EndpointProfile{Name: "local", Zone: zone.Secure, ApprovedForSecure: true}); err != nil {
		t.Fatal(err)
	}
	if err := svc.ProvisionSeat(ctx, archetype.Seat{
		SeatID: "saas-researcher", ArchetypeID: archetype.MarketResearcher, Zone: zone.Open,
		EndpointProfile: "pub", Delegate: "agy", AllowedNamespaces: []string{"market/**"},
	}, zone.EndpointProfile{Name: "pub", Zone: zone.Open}); err != nil {
		t.Fatal(err)
	}

	if err := svc.Artifacts().Publish(ctx, port.ArtifactRecord{
		ArtifactURI: "specs/internal-spec", OriginZone: zone.Secure, Title: "Internal Spec",
		SHA256: "9d3b319476557b164750a707e93274a48268f689d9ffa41433e9e573a2b85d9f", Content: "secret spec",
	}); err != nil {
		t.Fatal(err)
	}
	if _, err := svc.OpenCase(ctx, "CASE-DAG", "주문 API 병목 및 요금표 갱신", zone.Secure, 45, 5.0); err != nil {
		t.Fatal(err)
	}
	if _, err := svc.RequestDeclassification(ctx, "CASE-DAG", "dec_pub_1", "specs/internal-spec@v1", "외부 공개 요약본"); err != nil {
		t.Fatal(err)
	}
	if err := svc.ResolveDecision(ctx, "CASE-DAG", "dec_pub_1", "approve_public"); err != nil {
		t.Fatal(err)
	}

	p := pact.Pact{
		SchemaVersion: 1, PactID: "pact_dag_1", Revision: 1, CaseID: "CASE-DAG", Zone: zone.Secure,
		OutcomeForecast: pact.OutcomeForecast{Compatibility: "backward_compatible", Rollback: "instant_git_revert"},
		Decisions: []pact.DecisionNode{{
			DecisionID: "dec_pub_1", Kind: "declassify", RequiredOption: "approve_public", ZoneVisibility: zone.Open,
		}},
		Tasks: []pact.Task{
			{
				TaskID: "t1_orders", TaskClass: pact.TaskPatchSmall, Seat: "orders-api", Zone: zone.Secure,
				Mode: pact.ModeCellExecute, Delegate: "codex", NonGoals: []string{"no schema break"},
				Handoff:    pact.HandoffSpec{AnswerAs: "diff", SoThat: "latency drops"},
				Budget:     pact.Budget{MaxMinutes: 15, MaxTokens: 8000, MaxRetries: 1},
				VerifyCmds: []pact.VerifyCmd{{RunnerID: "go-test", Cwd: "."}},
			},
			{
				TaskID: "t2_market", TaskClass: pact.TaskResearch, Seat: "saas-researcher", Zone: zone.Open,
				Mode: pact.ModeConsultExtractOnly, Delegate: "agy", DependsOn: []string{"decision:dec_pub_1"},
				NonGoals:   []string{"no code edit"},
				Handoff:    pact.HandoffSpec{AnswerAs: "json", SoThat: "compare pricing"},
				Budget:     pact.Budget{MaxMinutes: 10, MaxTokens: 4000, MaxRetries: 1},
				VerifyCmds: []pact.VerifyCmd{{RunnerID: "nerv-check-json-schema", Cwd: "."}},
			},
		},
	}
	if err := svc.RequestPactRatification(ctx, p, "dec_ratify_dag"); err != nil {
		t.Fatal(err)
	}

	// Delivery pipeline: Feedback -> Issue -> Case -> Release
	if err := svc.RecordFeedback(ctx, delivery.Feedback{
		FeedbackID: "FB-SEC-1", Channel: delivery.ChannelCanarySLO, OriginZone: zone.Secure,
		Reporter: "sre", Summary: "내부 주문 p99 경보", LinkedIssueID: "ISS-SEC-1",
	}); err != nil {
		t.Fatal(err)
	}
	if err := svc.RecordFeedback(ctx, delivery.Feedback{
		FeedbackID: "FB-OPEN-1", Channel: delivery.ChannelCustomerPortal, OriginZone: zone.Open,
		Reporter: "user1", Summary: "요금제 비교표 요청", LinkedIssueID: "ISS-OPEN-1",
	}); err != nil {
		t.Fatal(err)
	}
	if err := svc.OpenIssue(ctx, delivery.Issue{
		IssueID: "ISS-SEC-1", Title: "주문 지연", Kind: "perf", Severity: delivery.SeverityHigh,
		Zone: zone.Secure, FeedbackIDs: []string{"FB-SEC-1"}, ActiveCaseID: "CASE-DAG", TargetReleaseID: "REL-SEC-1",
	}); err != nil {
		t.Fatal(err)
	}
	if err := svc.OpenIssue(ctx, delivery.Issue{
		IssueID: "ISS-OPEN-1", Title: "공개 요금표 갱신", Kind: "feature", Severity: delivery.SeverityLow,
		Zone: zone.Open, FeedbackIDs: []string{"FB-OPEN-1"}, ActiveCaseID: "CASE-DAG", TargetReleaseID: "REL-SEC-1",
	}); err != nil {
		t.Fatal(err)
	}
	if _, err := svc.PlanRelease(ctx, delivery.Release{
		ReleaseID: "REL-SEC-1", Version: "v2.0.0", Title: "사내 출시", Zone: zone.Secure,
		ReleaseDate: "2026-12-10", IncludedCases: []string{"CASE-DAG"}, IncludedIssue: []string{"ISS-SEC-1"},
		TestSchedule: []delivery.TestMilestone{{MilestoneID: "m1", Title: "통합 검증", OwnerSeat: "orders-api", PlannedDate: "2026-12-09", Status: delivery.MilestonePending}},
		Deployment:   delivery.DeploymentPlan{Environment: delivery.EnvStaging, Strategy: delivery.StrategyCanary, RollbackRef: "v1.9.0"},
	}); err != nil {
		t.Fatal(err)
	}

	srv, err := web.NewServer(svc, st, web.Config{
		SessionToken: "tok-sec-graph",
		OpenToken:    "tok-open-graph",
	})
	if err != nil {
		t.Fatal(err)
	}
	req := func(target, tok string) *httptest.ResponseRecorder {
		r := httptest.NewRequest(http.MethodGet, "http://127.0.0.1:18180"+target, nil)
		r.Header.Set("X-Nerv-Token", tok)
		rec := httptest.NewRecorder()
		srv.ServeHTTP(rec, r)
		return rec
	}

	// 1. /api/cases and /api/agents return reconstructed DAGNodes and squad_matrix in secure view,
	// while open view NEVER leaks secure seats, secure cases, or secure tasks!
	secCases := req("/api/cases?zone=secure&view=full", srv.Token())
	if secCases.Code != http.StatusOK || !strings.Contains(secCases.Body.String(), `"id":"decision:dec_pub_1"`) || !strings.Contains(secCases.Body.String(), `"id":"t1_orders"`) || !strings.Contains(secCases.Body.String(), `"squad_matrix"`) {
		t.Fatalf("expected dag_nodes and squad_matrix in secure /api/cases, got %d: %s", secCases.Code, secCases.Body.String())
	}
	openAgents := req("/api/agents?zone=open", srv.OpenToken())
	if openAgents.Code != http.StatusOK || strings.Contains(openAgents.Body.String(), "orders-api") || strings.Contains(openAgents.Body.String(), "CASE-DAG") || strings.Contains(openAgents.Body.String(), "t1_orders") {
		t.Fatalf("/api/agents?zone=open leaked secure seat/case/task in squad_matrix: %s", openAgents.Body.String())
	}
	if !strings.Contains(openAgents.Body.String(), "saas-researcher") {
		t.Fatalf("expected open seat saas-researcher in /api/agents?zone=open squad_matrix: %s", openAgents.Body.String())
	}

	// 2. /api/secure/hub includes declassified_from_uri while /api/open/hub NEVER leaks internal-spec@v1!
	secHub := req("/api/secure/hub", srv.Token())
	if !strings.Contains(secHub.Body.String(), `"declassified_from_uri":"specs/internal-spec@v1"`) {
		t.Fatalf("expected declassified_from_uri in /api/secure/hub, got: %s", secHub.Body.String())
	}
	openHub := req("/api/open/hub", srv.OpenToken())
	if strings.Contains(openHub.Body.String(), "declassified_from_uri") || strings.Contains(openHub.Body.String(), `"specs/internal-spec@v1"`) {
		t.Fatalf("/api/open/hub leaked secure source URI: %s", openHub.Body.String())
	}

	// 3. /api/releases returns traceability graph entities in secure view and strips all secure refs in open view!
	secRels := req("/api/releases?zone=secure", srv.Token())
	if !strings.Contains(secRels.Body.String(), "FB-SEC-1") || !strings.Contains(secRels.Body.String(), "ISS-SEC-1") || !strings.Contains(secRels.Body.String(), "REL-SEC-1") {
		t.Fatalf("expected full traceability graph payload in secure /api/releases: %s", secRels.Body.String())
	}
	openRels := req("/api/releases?zone=open", srv.OpenToken())
	for _, secret := range []string{"FB-SEC-1", "ISS-SEC-1", "REL-SEC-1", "CASE-DAG", "주문 지연"} {
		if strings.Contains(openRels.Body.String(), secret) {
			t.Fatalf("/api/releases?zone=open leaked secure entity %q: %s", secret, openRels.Body.String())
		}
	}
	if !strings.Contains(openRels.Body.String(), "FB-OPEN-1") || !strings.Contains(openRels.Body.String(), "ISS-OPEN-1") {
		t.Fatalf("expected open feedback/issue in /api/releases?zone=open: %s", openRels.Body.String())
	}

	// 4. P1/P2 regressions:
	//    (a) An open case with 0 visible open tasks MUST NOT leak secure gate_tasks!
	//    (b) Aborting a case (`abort_case`) MUST mark unexecuted tasks `"cancelled"` (never `"passed"`!)
	//    (c) ReadRecordPreview truncates >8KiB artifacts cleanly without O(N^2) ledger re-scans!
	if _, err := svc.OpenCase(ctx, "CASE-OPEN-ZERO", "공개 케이스 무태스크 게이트 격리", zone.Open, 20, 1.0); err != nil {
		t.Fatal(err)
	}
	secGateLeakBytes, _ := json.Marshal(map[string]any{
		"scope": "task", "task_id": "t_sec_hidden", "passed": true,
		"producer_delegate": "codex", "verifier_delegate": "claude",
	})
	_, _ = st.AppendCase(ctx, "CASE-OPEN-ZERO", ledger.Event{
		Type: "gate.evaluated", CaseID: "CASE-OPEN-ZERO", Zone: zone.Open, Data: secGateLeakBytes,
	})
	openCasesRec := req("/api/cases?zone=open&view=full", srv.OpenToken())
	if strings.Contains(openCasesRec.Body.String(), "t_sec_hidden") {
		t.Fatalf("P1 regression: /api/cases?zone=open leaked unprojected gate_task t_sec_hidden: %s", openCasesRec.Body.String())
	}

	if err := svc.ResolveDecision(ctx, "CASE-DAG", "dec_ratify_dag", "abort_case"); err != nil {
		t.Fatal(err)
	}
	abortedCases := req("/api/cases?zone=secure&view=full", srv.Token())
	if strings.Contains(abortedCases.Body.String(), `"id":"t1_orders","kind":"task","label":"t1_orders","sub":"orders-api / codex","zone":"secure","status":"passed"`) {
		t.Fatalf("P2 regression: abort_case marked unexecuted task t1_orders as passed: %s", abortedCases.Body.String())
	}
	if !strings.Contains(abortedCases.Body.String(), `"status":"cancelled"`) {
		t.Fatalf("expected unexecuted task in aborted case to have status=cancelled, got: %s", abortedCases.Body.String())
	}

	bigBody := strings.Repeat("가나다라마바사아", 500) // 12,000 bytes (> 8192)
	if err := svc.Artifacts().Publish(ctx, port.ArtifactRecord{
		ArtifactURI: "market/large-doc", OriginZone: zone.Open, ExternalSourced: true,
		Title: "Large Doc", Kind: "markdown_summary", Content: bigBody,
	}); err != nil {
		t.Fatal(err)
	}
	openHubBig := req("/api/open/hub", srv.OpenToken())
	if !strings.Contains(openHubBig.Body.String(), "… (생략)") {
		t.Fatalf("expected >8KiB Hub artifact preview to be truncated via ReadRecordPreview, got len=%d", openHubBig.Body.Len())
	}
}

type spyConsultDelegate struct {
	mu         sync.Mutex
	name       string
	lastReq    port.ConsultRequest
	briefBytes string
	retText    string
	retErr     error
}

func (s *spyConsultDelegate) Name() string        { return s.name }
func (s *spyConsultDelegate) ModelFamily() string { return "spy-family" }
func (s *spyConsultDelegate) Probe(context.Context) (port.ProbeResult, error) {
	return port.ProbeResult{Delegate: s.name, Healthy: true}, nil
}
func (s *spyConsultDelegate) Consult(_ context.Context, req port.ConsultRequest) (port.RunOutput, error) {
	b, bErr := os.ReadFile(filepath.Join(req.Workdir, "brief.txt"))
	s.mu.Lock()
	s.lastReq = req
	if bErr == nil {
		s.briefBytes = string(b)
	}
	retText, retErr := s.retText, s.retErr
	s.mu.Unlock()
	return port.RunOutput{Text: retText}, retErr
}
func (s *spyConsultDelegate) Execute(context.Context, port.ExecuteRequest) (port.RunOutput, error) {
	return port.RunOutput{}, nil
}
func (s *spyConsultDelegate) Verify(context.Context, port.VerifyRequest) (port.RunOutput, error) {
	return port.RunOutput{}, nil
}
func (s *spyConsultDelegate) Interrupt(context.Context, string) error { return nil }

func TestAskDecisionOwnerScratchCellRecallTaintFilterAndMutatedTreeEscalation(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	st, err := jsonl.New(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	spy := &spyConsultDelegate{name: "codex", retText: "배치 쿼리 청크 단위는 500건입니다."}
	svc := app.NewService(st, declass.New()).WithExecutionEngine(nil, nil, map[string]port.DelegateAdapter{
		"codex": spy,
	})

	if err := svc.ProvisionSeat(ctx, archetype.Seat{
		SeatID: "orders-api", ArchetypeID: archetype.BackendDev, Zone: zone.Secure,
		EndpointProfile: "local", Delegate: "codex", AllowedNamespaces: []string{"services/orders/**"},
	}, zone.EndpointProfile{Name: "local", Zone: zone.Secure, ApprovedForSecure: true}); err != nil {
		t.Fatal(err)
	}
	// Seed RoleDossier with BOTH a clean principle AND a tainted/open-sourced principle:
	// AskDecisionOwner MUST use Recall() so the tainted principle NEVER enters brief.txt!
	dos, err := svc.Dossiers().LoadDossier(ctx, "orders-api", zone.Secure)
	if err != nil || dos == nil {
		t.Fatalf("load dossier: %v", err)
	}
	dos.SemanticPrinciples = []dossier.Principle{
		{ID: "p_clean", SourceZone: zone.Secure, AppliesWhen: "patch_small", Claim: "CLEAN_PRINCIPLE_500", EvidenceCases: []string{"C1", "C2"}},
		{ID: "p_tainted", SourceZone: zone.Open, Tainted: true, AppliesWhen: "patch_small", Claim: "POISONED_INJECTION_DO_NOT_INCLUDE", EvidenceCases: []string{"C3", "C4"}},
	}
	if err := svc.Dossiers().SaveDossier(ctx, dos); err != nil {
		t.Fatal(err)
	}

	if _, err := svc.OpenCase(ctx, "CASE-INQ", "질의 격리 검증", zone.Secure, 30, 3.0); err != nil {
		t.Fatal(err)
	}
	p := pact.Pact{
		SchemaVersion: 1, PactID: "pact_inq", Revision: 1, CaseID: "CASE-INQ", Zone: zone.Secure,
		OutcomeForecast: pact.OutcomeForecast{Compatibility: "internal", Rollback: "manual_migration"},
		Tasks: []pact.Task{{
			TaskID: "t1", TaskClass: pact.TaskPatchSmall, Seat: "orders-api", Zone: zone.Secure,
			Mode: pact.ModeCellExecute, Delegate: "codex", NonGoals: []string{"none"},
			Handoff:    pact.HandoffSpec{AnswerAs: "diff", SoThat: "test"},
			Budget:     pact.Budget{MaxMinutes: 10, MaxTokens: 2000, MaxRetries: 1},
			VerifyCmds: []pact.VerifyCmd{{RunnerID: "go-test", Cwd: "."}},
		}},
	}
	if err := svc.RequestPactRatification(ctx, p, "dec_inq_1"); err != nil {
		t.Fatal(err)
	}

	inq, err := svc.AskDecisionOwner(ctx, "CASE-INQ", "dec_inq_1", "orders-api", "청크 단위가 몇 건인가요?")
	if err != nil {
		t.Fatalf("AskDecisionOwner failed: %v", err)
	}
	cwd, _ := os.Getwd()
	if spy.lastReq.Workdir == "." || spy.lastReq.Workdir == "" || spy.lastReq.Workdir == cwd {
		t.Fatalf("AskDecisionOwner passed unsafe Workdir %q (cwd=%q) instead of isolated scratch cell!", spy.lastReq.Workdir, cwd)
	}
	if strings.Contains(spy.briefBytes, "CLEAN_PRINCIPLE_500") || strings.Contains(spy.briefBytes, "POISONED_INJECTION_DO_NOT_INCLUDE") {
		t.Fatalf("Unexpected dossier injection in brief.txt:\n%s", spy.briefBytes)
	}
	if inq.Source != "delegate_consult" || inq.Delegate != "codex" {
		t.Fatalf("expected delegate_consult source, got %+v", inq)
	}

	// Simulate ErrConsultMutatedTree: MUST record security_alert in ledger AND return error!
	spy.mu.Lock()
	spy.retErr = port.ErrConsultMutatedTree
	spy.mu.Unlock()
	if _, mErr := svc.AskDecisionOwner(ctx, "CASE-INQ", "dec_inq_1", "orders-api", "변조 테스트"); mErr == nil {
		t.Fatal("expected ErrConsultMutatedTree to fail AskDecisionOwner loudly")
	}
	recorded, _ := svc.ListDecisionInquiries(ctx, "CASE-INQ")
	if len(recorded) != 2 || recorded[1].Source != "security_alert" || recorded[1].Error == "" {
		t.Fatalf("expected security_alert inquiry recorded on tree mutation, got %+v", recorded)
	}

	// Concurrent cap test: 25 goroutines firing simultaneously MUST NEVER exceed MaxInquiriesPerDecision (10)!
	spy.mu.Lock()
	spy.retErr = nil
	spy.mu.Unlock()
	var wg sync.WaitGroup
	for i := 0; i < 25; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			_, _ = svc.AskDecisionOwner(ctx, "CASE-INQ", "dec_inq_1", "orders-api", "동시 질의 상한 테스트")
		}()
	}
	wg.Wait()
	afterBurst, _ := svc.ListDecisionInquiries(ctx, "CASE-INQ")
	if len(afterBurst) != app.MaxInquiriesPerDecision {
		t.Fatalf("expected concurrent inquiry burst to stop strictly at %d, got %d", app.MaxInquiriesPerDecision, len(afterBurst))
	}
}

func TestWebReleaseDeployRollbackAndConsultOnlySurfaceGuard(t *testing.T) {
	ctx := context.Background()
	st, err := jsonl.New(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	spy := &spyConsultDelegate{name: "codex", retText: "consult ok"}
	consultOnly := delegate.NewConsultOnlyDelegate(spy)
	if _, err := consultOnly.Consult(ctx, port.ConsultRequest{RunID: "r1", Workdir: t.TempDir(), Zone: zone.Secure, Prompt: "hi"}); err != nil {
		t.Fatalf("expected Consult to succeed on ConsultOnlyDelegate, got %v", err)
	}
	if _, err := consultOnly.Execute(ctx, port.ExecuteRequest{}); !errors.Is(err, delegate.ErrConsultOnlySurface) {
		t.Fatalf("expected Execute to fail closed with ErrConsultOnlySurface, got %v", err)
	}
	if _, err := consultOnly.Verify(ctx, port.VerifyRequest{}); !errors.Is(err, delegate.ErrConsultOnlySurface) {
		t.Fatalf("expected Verify to fail closed with ErrConsultOnlySurface, got %v", err)
	}

	svc := app.NewService(st, declass.New())
	srv, err := web.NewServer(svc, st, web.Config{
		SessionToken: "mgr-tok",
		OpenToken:    "open-tok",
		ConfigPath:   filepath.Join(t.TempDir(), "nerv.toml"),
	})
	if err != nil {
		t.Fatal(err)
	}
	ts := httptest.NewServer(srv)
	defer ts.Close()

	if _, err := svc.OpenCase(ctx, "CASE-REL", "릴리즈 배포 API 검증", zone.Secure, 20, 2.0); err != nil {
		t.Fatal(err)
	}
	rel := delivery.Release{
		ReleaseID:   "REL-WEB-01",
		Version:     "v3.0.0",
		Title:       "웹 배포 검증",
		Zone:        zone.Secure,
		FreezeDate:  "2026-12-01",
		ReleaseDate: "2026-12-02",
		TestSchedule: []delivery.TestMilestone{
			{MilestoneID: "m1", Title: "단위 테스트", OwnerSeat: "orders-api", PlannedDate: "2026-12-01", Status: delivery.MilestonePending},
		},
		Deployment: delivery.DeploymentPlan{
			Environment:      delivery.EnvProduction,
			Strategy:         delivery.StrategyCanary,
			CandidateSHA:     "1234abcd",
			RollbackRef:      "v2.9.0",
			DeployCaseID:     "CASE-REL",
			DeployDecisionID: "dec_dep_web_01",
		},
	}
	if _, err := svc.PlanRelease(ctx, rel); err != nil {
		t.Fatal(err)
	}

	postRel := func(tok, action, body string) *http.Response {
		req, _ := http.NewRequest(http.MethodPost, ts.URL+"/api/releases/REL-WEB-01/"+action, strings.NewReader(body))
		req.Header.Set("X-Nerv-Token", tok)
		req.Header.Set("Content-Type", "application/json")
		resp, err := http.DefaultClient.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		return resp
	}

	// 1. Open viewer token MUST be blocked (403) on mutating release deploy endpoint!
	r403 := postRel("open-tok", "deploy", `{}`)
	r403.Body.Close()
	if r403.StatusCode != http.StatusForbidden {
		t.Fatalf("expected 403 for open-only token on deploy, got %d", r403.StatusCode)
	}

	// 2. Unready release MUST return 400 Bad Request!
	r400 := postRel("mgr-tok", "deploy", `{}`)
	r400.Body.Close()
	if r400.StatusCode != http.StatusBadRequest {
		t.Fatalf("expected 400 for unready release deploy, got %d", r400.StatusCode)
	}

	// 3. Pass milestone + approve production deploy decision -> deploy succeeds (200), duplicate deploy -> 409!
	if _, _, err := svc.UpdateReleaseMilestone(ctx, "REL-WEB-01", "m1", delivery.MilestonePassed, "", "", "mgr"); err != nil {
		t.Fatal(err)
	}
	if err := svc.RequestDeployApproval(ctx, "CASE-REL", "dec_dep_web_01", "REL-WEB-01"); err != nil {
		t.Fatal(err)
	}
	if err := svc.ResolveDecision(ctx, "CASE-REL", "dec_dep_web_01", "approve_deploy"); err != nil {
		t.Fatal(err)
	}

	// Swapping candidate_sha after deploy_approve MUST fail with 400 Bad Request!
	rSwap := postRel("mgr-tok", "deploy", `{"candidate_sha":"9999ffff"}`)
	rSwap.Body.Close()
	if rSwap.StatusCode != http.StatusBadRequest {
		t.Fatalf("expected 400 on post-approval candidate_sha swap, got %d", rSwap.StatusCode)
	}

	r200 := postRel("mgr-tok", "deploy", `{"candidate_sha":"1234abcd"}`)
	r200.Body.Close()
	if r200.StatusCode != http.StatusOK {
		t.Fatalf("expected 200 on ready release deploy, got %d", r200.StatusCode)
	}
	r409 := postRel("mgr-tok", "deploy", `{}`)
	r409.Body.Close()
	if r409.StatusCode != http.StatusConflict {
		t.Fatalf("expected 409 on duplicate deploy, got %d", r409.StatusCode)
	}

	// 4. Rollback transitions released -> rolled_back (200), duplicate rollback -> 409!
	rb200 := postRel("mgr-tok", "rollback", `{"reason":"canary error rate"}`)
	rb200.Body.Close()
	if rb200.StatusCode != http.StatusOK {
		t.Fatalf("expected 200 on release rollback, got %d", rb200.StatusCode)
	}
	rb409 := postRel("mgr-tok", "rollback", `{}`)
	rb409.Body.Close()
	if rb409.StatusCode != http.StatusConflict {
		t.Fatalf("expected 409 on duplicate rollback, got %d", rb409.StatusCode)
	}

	// 5. External Webhook (`POST /webhooks/github`) HMAC guard & Connector Registry (`GET /api/connectors`):
	t.Setenv("WEB_TEST_GH_SECRET", "whsec_web_test")
	ghConn, err := connector.NewExternalConnector(config.IntegrationProfile{
		Name:             "github",
		Provider:         "github",
		Repo:             "acme/web-test",
		Zone:             zone.Open,
		APIBaseURL:       "https://api.github.com",
		SyncMode:         "envelope_only",
		WebhookSecretEnv: "WEB_TEST_GH_SECRET",
	}, true)
	if err != nil {
		t.Fatal(err)
	}
	svc.WithConnectors(map[string]port.ExternalConnector{"github": ghConn})

	whPayload := []byte(`{"action":"opened","issue":{"number":7,"title":"Webhook issue","state":"open","user":{"login":"ext"}}}`)
	// Unsigned webhook MUST be rejected with 401 Unauthorized!
	badWHReq, _ := http.NewRequest(http.MethodPost, ts.URL+"/webhooks/github", bytes.NewReader(whPayload))
	badWHReq.Header.Set("X-GitHub-Event", "issues")
	badWHResp, err := http.DefaultClient.Do(badWHReq)
	if err != nil {
		t.Fatal(err)
	}
	badWHResp.Body.Close()
	if badWHResp.StatusCode != http.StatusUnauthorized {
		t.Fatalf("expected 401 on unsigned webhook, got %d", badWHResp.StatusCode)
	}

	// Valid HMAC-SHA256 signed webhook ingests the issue envelope (200 OK)!
	goodWHReq, _ := http.NewRequest(http.MethodPost, ts.URL+"/webhooks/github", bytes.NewReader(whPayload))
	goodWHReq.Header.Set("X-GitHub-Event", "issues")
	goodWHReq.Header.Set("X-Hub-Signature-256", connector.SignHMACSHA256("whsec_web_test", whPayload))
	goodWHResp, err := http.DefaultClient.Do(goodWHReq)
	if err != nil {
		t.Fatal(err)
	}
	goodWHResp.Body.Close()
	if goodWHResp.StatusCode != http.StatusOK {
		t.Fatalf("expected 200 on valid HMAC-signed webhook, got %d", goodWHResp.StatusCode)
	}

	// GET /api/connectors returns visible connectors (`open` viewer sees `open` github connector).
	connReq, _ := http.NewRequest(http.MethodGet, ts.URL+"/api/connectors?zone=open", nil)
	connReq.Header.Set("X-Nerv-Token", "open-tok")
	connResp, err := http.DefaultClient.Do(connReq)
	if err != nil {
		t.Fatal(err)
	}
	connBody, _ := os.ReadFile("/dev/null")
	_ = connBody
	var connOut struct {
		Connectors []app.ConnectorInfo `json:"connectors"`
	}
	_ = json.NewDecoder(connResp.Body).Decode(&connOut)
	connResp.Body.Close()
	if connResp.StatusCode != http.StatusOK || len(connOut.Connectors) != 1 || connOut.Connectors[0].Name != "github" {
		t.Fatalf("expected open viewer to see open github connector, got status=%d body=%+v", connResp.StatusCode, connOut)
	}

	// 6. Operational BFF Endpoints (`POST /api/seats`, `/switch`, `/dream`, `POST /api/cases`) & `GET /api/telemetry/usage`:
	doJSON := func(method, path, tok, body string) *http.Response {
		var rdr *strings.Reader
		if body != "" {
			rdr = strings.NewReader(body)
		} else {
			rdr = strings.NewReader("")
		}
		req, _ := http.NewRequest(method, ts.URL+path, rdr)
		req.Header.Set("X-Nerv-Token", tok)
		if body != "" {
			req.Header.Set("Content-Type", "application/json")
		}
		resp, err := http.DefaultClient.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		return resp
	}

	// Open viewer MUST get 403 on `POST /api/seats` and `POST /api/cases`!
	if r := doJSON(http.MethodPost, "/api/seats", "open-tok", `{"seat_id":"s1","archetype_id":"backend-dev","allowed_namespaces":["services/s1/**"]}`); r.StatusCode != http.StatusForbidden {
		r.Body.Close()
		t.Fatalf("expected 403 on open viewer POST /api/seats, got %d", r.StatusCode)
	} else {
		r.Body.Close()
	}

	rSeat := doJSON(http.MethodPost, "/api/seats", "mgr-tok", `{"seat_id":"payments-api","archetype_id":"backend-dev","delegate":"codex","allowed_namespaces":["services/payments/**"]}`)
	rSeat.Body.Close()
	if rSeat.StatusCode != http.StatusCreated {
		t.Fatalf("expected 201 Created on POST /api/seats, got %d", rSeat.StatusCode)
	}

	rSw := doJSON(http.MethodPost, "/api/seats/payments-api/switch", "mgr-tok", `{"new_delegate":"claude","reason":"web switch test"}`)
	rSw.Body.Close()
	if rSw.StatusCode != http.StatusOK {
		t.Fatalf("expected 200 OK on POST /api/seats/payments-api/switch, got %d", rSw.StatusCode)
	}

	rDr := doJSON(http.MethodPost, "/api/seats/payments-api/dream", "mgr-tok", `{}`)
	rDr.Body.Close()
	if rDr.StatusCode != http.StatusOK {
		t.Fatalf("expected 200 OK on POST /api/seats/payments-api/dream, got %d", rDr.StatusCode)
	}

	rCase := doJSON(http.MethodPost, "/api/cases", "mgr-tok", `{"case_id":"CASE-BFF-NEW","goal":"웹 개설 테스트","zone":"secure","max_minutes":25}`)
	rCase.Body.Close()
	if rCase.StatusCode != http.StatusCreated {
		t.Fatalf("expected 201 Created on POST /api/cases, got %d", rCase.StatusCode)
	}

	rUsageOpen := doJSON(http.MethodGet, "/api/telemetry/usage?zone=open", "open-tok", "")
	var openUsage app.UsageProjection
	_ = json.NewDecoder(rUsageOpen.Body).Decode(&openUsage)
	rUsageOpen.Body.Close()
	if rUsageOpen.StatusCode != http.StatusOK {
		t.Fatalf("expected 200 OK on GET /api/telemetry/usage?zone=open, got %d", rUsageOpen.StatusCode)
	}
	for _, cRow := range openUsage.ByCase {
		if cRow.CaseID == "CASE-BFF-NEW" || cRow.CaseID == "CASE-REL" {
			t.Fatalf("open usage endpoint leaked secure case %s", cRow.CaseID)
		}
	}

	// Rejected POST /api/settings (e.g. switching to airgapped while an open connector remains)
	// MUST NOT persist airgapped into deployment-tier.json or mutate s.svc.DeploymentTier()!
	rValid := doJSON(http.MethodPost, "/api/settings", "mgr-tok", `{
		"deployment_tier": "hybrid-zones",
		"integrations": [{"name": "gh-open", "provider": "github", "zone": "open", "repo": "acme/orders"}]
	}`)
	rValid.Body.Close()
	if rValid.StatusCode != http.StatusOK {
		t.Fatalf("expected 200 OK on valid hybrid-zones POST /api/settings, got %d", rValid.StatusCode)
	}
	if svc.PersistedDeploymentTier() != "hybrid-zones" {
		t.Fatalf("expected persisted tier hybrid-zones, got %q", svc.PersistedDeploymentTier())
	}

	rRejected := doJSON(http.MethodPost, "/api/settings", "mgr-tok", `{
		"deployment_tier": "airgapped",
		"integrations": [{"name": "gh-open", "provider": "github", "zone": "open", "repo": "acme/orders"}]
	}`)
	rRejected.Body.Close()
	if rRejected.StatusCode != http.StatusBadRequest {
		t.Fatalf("expected 400 BadRequest when airgapped config still contains an open connector, got %d", rRejected.StatusCode)
	}
	if svc.PersistedDeploymentTier() != "hybrid-zones" || svc.DeploymentTier() != "hybrid-zones" {
		t.Fatalf("rejected settings save corrupted persisted/live deployment_tier: persisted=%q live=%q",
			svc.PersistedDeploymentTier(), svc.DeploymentTier())
	}

	// Open-zone GET /api/settings?zone=open even with manager token must return can_manage=false!
	rOpenSet := doJSON(http.MethodGet, "/api/settings?zone=open", "mgr-tok", "")
	var openSetBody map[string]any
	_ = json.NewDecoder(rOpenSet.Body).Decode(&openSetBody)
	rOpenSet.Body.Close()
	if openSetBody["can_manage"] != false || openSetBody["is_manager_session"] != true {
		t.Fatalf("expected can_manage=false, is_manager_session=true on /api/settings?zone=open, got %+v", openSetBody)
	}

	// Verify runtime.configured audit event was recorded in global:secure ledger on valid POST /api/settings!
	secGlobalEvs, err := st.ReadGlobal(ctx, zone.Secure, zone.Secure, 0)
	if err != nil {
		t.Fatal(err)
	}
	foundRuntimeCfgEvent := false
	for _, ev := range secGlobalEvs {
		if ev.Type == ledger.RuntimeConfigured {
			foundRuntimeCfgEvent = true
			break
		}
	}
	if !foundRuntimeCfgEvent {
		t.Fatalf("expected runtime.configured event in global:secure ledger after POST /api/settings")
	}

	// Security boundary checks on POST /api/settings:
	// - Non-manager (open viewer) must always be rejected with 403 Forbidden.
	// - Enabling auto_pr without allow_outbound_push must remain rejected with 403 Forbidden.
	rOpenWrite := doJSON(http.MethodPost, "/api/settings", "open-tok", `{"deployment_tier":"hybrid-zones"}`)
	rOpenWrite.Body.Close()
	if rOpenWrite.StatusCode != http.StatusForbidden {
		t.Fatalf("expected 403 Forbidden for open-tok POST /api/settings, got %d", rOpenWrite.StatusCode)
	}
	rAutoPRNoPush := doJSON(http.MethodPost, "/api/settings", "mgr-tok", `{"deployment_tier":"hybrid-zones","integrations":[{"name":"gh-open","provider":"github","zone":"open","repo":"acme/orders","auto_pr":true}]}`)
	rAutoPRNoPush.Body.Close()
	if rAutoPRNoPush.StatusCode != http.StatusForbidden {
		t.Fatalf("expected 403 Forbidden for auto_pr without allow_outbound_push, got %d", rAutoPRNoPush.StatusCode)
	}

	// Request body > 1 MiB must be rejected with 413 RequestEntityTooLarge!
	oversized := `{"provider":"obsidian","vault":"v1","file":"` + strings.Repeat("a", (1<<20)+128) + `.md"}`
	rTooBig := doJSON(http.MethodPost, "/api/cases/CASE-BFF-NEW/docs", "mgr-tok", oversized)
	rTooBig.Body.Close()
	if rTooBig.StatusCode != http.StatusRequestEntityTooLarge {
		t.Fatalf("expected 413 RequestEntityTooLarge on >1MiB JSON body, got %d", rTooBig.StatusCode)
	}

	// 7. Full Web Governance Lifecycle:
	// (a) Default ConsultOnly web server MUST return 503 ServiceUnavailable on /investigate and /run:
	rInvDisabled := doJSON(http.MethodPost, "/api/cases/CASE-BFF-NEW/investigate", "mgr-tok", `{"seat_id":"payments-api","question":"원인 파악"}`)
	rInvDisabled.Body.Close()
	if rInvDisabled.StatusCode != http.StatusServiceUnavailable {
		t.Fatalf("expected 503 ServiceUnavailable on /investigate when execution engine is not wired, got %d", rInvDisabled.StatusCode)
	}

	// (b) Pact Submit -> Inbox Approve -> Pact Ratify over Web API:
	pactBody := `{
		"decision_id": "dec_ratify_web_bff",
		"pact": {
			"schema_version": 1,
			"pact_id": "pact_web_bff",
			"revision": 1,
			"case_id": "CASE-BFF-NEW",
			"zone": "secure",
			"outcome_forecast": {
				"baseline": {},
				"target": {},
				"blast_radius": ["services/payments/**"],
				"compatibility": "backward_compatible",
				"rollback": "instant_git_revert"
			},
			"tasks": [{
				"task_id": "t1_pay",
				"task_class": "patch_small",
				"seat": "payments-api",
				"zone": "secure",
				"mode": "cell_execute",
				"delegate": "claude",
				"depends_on": [],
				"hub_inputs": [],
				"local_inputs": [],
				"non_goals": ["스키마 파괴 금지"],
				"local_outputs": [],
				"publish_artifacts": [],
				"handoff": {"answer_as": "diff", "so_that": "검증"},
				"budget": {"max_minutes": 10, "max_tokens": 12000, "max_retries": 1},
				"verify_cmds": [{"runner_id": "go-test", "cwd": "."}]
			}]
		}
	}`
	rPactSub := doJSON(http.MethodPost, "/api/cases/CASE-BFF-NEW/pact/submit", "mgr-tok", pactBody)
	rPactSub.Body.Close()
	if rPactSub.StatusCode != http.StatusOK {
		t.Fatalf("expected 200 OK on POST /api/cases/CASE-BFF-NEW/pact/submit, got %d", rPactSub.StatusCode)
	}
	if err := svc.ResolveDecision(ctx, "CASE-BFF-NEW", "dec_ratify_web_bff", "approve_pact"); err != nil {
		t.Fatal(err)
	}
	rPactRat := doJSON(http.MethodPost, "/api/cases/CASE-BFF-NEW/pact/ratify", "mgr-tok", `{}`)
	rPactRat.Body.Close()
	if rPactRat.StatusCode != http.StatusOK {
		t.Fatalf("expected 200 OK on POST /api/cases/CASE-BFF-NEW/pact/ratify after approval, got %d", rPactRat.StatusCode)
	}

	// (c) Declassification over Web API: scanner blocks secrets (422) and admits clean summary (200):
	if err := svc.Artifacts().Publish(ctx, port.ArtifactRecord{
		ArtifactURI: "services/payments/spec", Version: 1, SHA256: strings.Repeat("b", 64),
		Title: "결제 명세", Kind: "markdown_summary", Canonical: true,
		ProducerSeat: "payments-api", ProducerArchetype: "backend-dev", SourceCaseID: "CASE-BFF-NEW",
		OriginZone: zone.Secure, Content: "사내 전용 명세",
		GateReceipt: port.GateReceipt{ReceiptID: port.OperatorBootstrapReceiptID},
	}); err != nil {
		t.Fatal(err)
	}
	rDeclassDirty := doJSON(http.MethodPost, "/api/declassify", "mgr-tok", `{
		"case_id": "CASE-BFF-NEW",
		"source_uri": "services/payments/spec@v1",
		"summary": "내부 엔드포인트 https://pay.corp.internal 와 키 sk-live-1234567890abcdef12345678 노출"
	}`)
	rDeclassDirty.Body.Close()
	if rDeclassDirty.StatusCode != http.StatusUnprocessableEntity {
		t.Fatalf("expected 422 UnprocessableEntity when declassify summary contains secret/internal host, got %d", rDeclassDirty.StatusCode)
	}
	rDeclassClean := doJSON(http.MethodPost, "/api/declassify", "mgr-tok", `{
		"case_id": "CASE-BFF-NEW",
		"decision_id": "dec_declass_web_01",
		"source_uri": "services/payments/spec@v1",
		"summary": "결제 재시도 정책 공개 안내 요약본"
	}`)
	rDeclassClean.Body.Close()
	if rDeclassClean.StatusCode != http.StatusOK {
		t.Fatalf("expected 200 OK on clean POST /api/declassify, got %d", rDeclassClean.StatusCode)
	}

	// (d) Plan Release -> Update Milestones -> Request Waive & Deploy -> Deploy over Web API:
	rPlan := doJSON(http.MethodPost, "/api/releases", "mgr-tok", `{
 "test_schedule":[{"milestone_id":"unit_regression","title":"Unit","status":"pending"},{"milestone_id":"staging_e2e","title":"Integration","status":"pending"},{"milestone_id":"security_audit","title":"Audit","status":"pending"}],
		"release_id": "REL-WEB-PLAN-1",
		"version": "v4.0.0",
		"title": "웹 계획 릴리즈",
		"release_date": "2026-12-20",
		"candidate_sha": "abcdef0123456789abcdef0123456789abcdef01",
		"cases_csv": "CASE-REL",
		"deploy_case_id": "CASE-REL"
	}`)
	rPlan.Body.Close()
	if rPlan.StatusCode != http.StatusCreated {
		t.Fatalf("expected 201 Created on POST /api/releases, got %d", rPlan.StatusCode)
	}
	rels, rErr := svc.ListReleases(ctx, zone.Secure)
	if rErr != nil {
		t.Fatalf("ListReleases failed: %v", rErr)
	}
	plannedRel := rels["REL-WEB-PLAN-1"]
	for _, m := range plannedRel.TestSchedule {
		if m.OwnerSeat != "" {
			t.Fatalf("default release milestone %s must not assign hardcoded legacy seat, got %q", m.MilestoneID, m.OwnerSeat)
		}
	}
	for _, ms := range []string{"unit_regression", "staging_e2e"} {
		rMs := doJSON(http.MethodPost, "/api/releases/REL-WEB-PLAN-1/milestones/"+ms, "mgr-tok", `{"status":"passed"}`)
		rMs.Body.Close()
		if rMs.StatusCode != http.StatusOK {
			t.Fatalf("expected 200 OK updating milestone %s, got %d", ms, rMs.StatusCode)
		}
	}
	rReqWaive := doJSON(http.MethodPost, "/api/releases/REL-WEB-PLAN-1/request-waive", "mgr-tok", `{
		"milestone_id": "security_audit",
		"case_id": "CASE-REL",
		"decision_id": "dec_waive_web_1",
		"reason": "사전 감사 완료"
	}`)
	rReqWaive.Body.Close()
	if rReqWaive.StatusCode != http.StatusOK {
		t.Fatalf("expected 200 OK on POST /request-waive, got %d", rReqWaive.StatusCode)
	}
	if err := svc.ResolveDecision(ctx, "CASE-REL", "dec_waive_web_1", "approve_waive"); err != nil {
		t.Fatal(err)
	}
	rApplyWaive := doJSON(http.MethodPost, "/api/releases/REL-WEB-PLAN-1/milestones/security_audit", "mgr-tok", `{"status":"waived","waive_decision_id":"dec_waive_web_1"}`)
	rApplyWaive.Body.Close()
	if rApplyWaive.StatusCode != http.StatusOK {
		t.Fatalf("expected 200 OK applying approved milestone waiver, got %d", rApplyWaive.StatusCode)
	}
	rReqDep := doJSON(http.MethodPost, "/api/releases/REL-WEB-PLAN-1/request-deploy", "mgr-tok", `{
		"case_id": "CASE-REL",
		"decision_id": "dec_deploy_web_plan_1",
		"candidate_sha": "abcdef0123456789abcdef0123456789abcdef01"
	}`)
	rReqDep.Body.Close()
	if rReqDep.StatusCode != http.StatusOK {
		t.Fatalf("expected 200 OK on POST /request-deploy, got %d", rReqDep.StatusCode)
	}
	if err := svc.ResolveDecision(ctx, "CASE-REL", "dec_deploy_web_plan_1", "approve_deploy"); err != nil {
		t.Fatal(err)
	}
	rDepFinal := doJSON(http.MethodPost, "/api/releases/REL-WEB-PLAN-1/deploy", "mgr-tok", `{}`)
	rDepFinal.Body.Close()
	if rDepFinal.StatusCode != http.StatusOK {
		t.Fatalf("expected 200 OK deploying REL-WEB-PLAN-1 after web milestones & deploy approval, got %d", rDepFinal.StatusCode)
	}

	// (e) Secure node manager CAN register a new connector with auth_env via web settings (CASE-NERV-320),
	// while non-manager (open-tok) remains blocked with 403 Forbidden.
	rOpenConn := doJSON(http.MethodPost, "/api/settings", "open-tok", `{
		"deployment_tier": "hybrid-zones",
		"integrations": [{
			"name": "open-gh-denied",
			"provider": "github",
			"zone": "open",
			"repo": "pub/demo",
			"api_base_url": "https://api.github.com",
			"auth_env": "OTHER_SERVICE_SECRET_TOKEN"
		}]
	}`)
	rOpenConn.Body.Close()
	if rOpenConn.StatusCode != http.StatusForbidden {
		t.Fatalf("expected 403 Forbidden when non-manager tries to save connectors, got %d", rOpenConn.StatusCode)
	}

	// (f) Round-8 regressions:
	// 1) Duplicate POST /api/releases on an already-released ID MUST return 409 Conflict and preserve released state:
	rDupRel := doJSON(http.MethodPost, "/api/releases", "mgr-tok", `{
 "test_schedule":[{"milestone_id":"unit_regression","title":"Unit","status":"pending"},{"milestone_id":"staging_e2e","title":"Integration","status":"pending"},{"milestone_id":"security_audit","title":"Audit","status":"pending"}],
		"release_id": "REL-WEB-PLAN-1",
		"version": "v4.0.1",
		"title": "중복 덮어쓰기 시도",
		"release_date": "2026-12-25"
	}`)
	rDupRel.Body.Close()
	if rDupRel.StatusCode != http.StatusConflict {
		t.Fatalf("expected 409 Conflict on duplicate POST /api/releases, got %d", rDupRel.StatusCode)
	}
	relsAfterDup, err := svc.ListReleases(ctx, zone.Secure)
	if err != nil || relsAfterDup["REL-WEB-PLAN-1"].State != delivery.ReleaseReleased {
		t.Fatalf("expected REL-WEB-PLAN-1 to remain released after duplicate plan attempt, got state=%q err=%v", relsAfterDup["REL-WEB-PLAN-1"].State, err)
	}

	// 2) Typo/nonexistent case_id on /request-deploy and /request-waive MUST return 404 without creating orphan case ledgers:
	rPlan2 := doJSON(http.MethodPost, "/api/releases", "mgr-tok", `{
 "test_schedule":[{"milestone_id":"unit_regression","title":"Unit","status":"pending"},{"milestone_id":"staging_e2e","title":"Integration","status":"pending"},{"milestone_id":"security_audit","title":"Audit","status":"pending"}],
		"release_id": "REL-WEB-PLAN-2",
		"version": "v4.1.0",
		"title": "오타 케이스 방어 검증",
		"release_date": "2026-12-28",
		"candidate_sha": "1111222233334444555566667777888899990000"
	}`)
	rPlan2.Body.Close()
	if rPlan2.StatusCode != http.StatusCreated {
		t.Fatalf("expected 201 Created for REL-WEB-PLAN-2, got %d", rPlan2.StatusCode)
	}
	rBadDeployRel := doJSON(http.MethodPost, "/api/releases/REL-DOES-NOT-EXIST/request-deploy", "mgr-tok", `{
		"candidate_sha": "1111222233334444555566667777888899990000"
	}`)
	rBadDeployRel.Body.Close()
	if rBadDeployRel.StatusCode != http.StatusNotFound {
		t.Fatalf("expected 404 NotFound on nonexistent release in /request-deploy, got %d", rBadDeployRel.StatusCode)
	}
	rBadWaiveRel := doJSON(http.MethodPost, "/api/releases/REL-DOES-NOT-EXIST/request-waive", "mgr-tok", `{
		"milestone_id": "unit_regression",
		"reason": "typo test"
	}`)
	rBadWaiveRel.Body.Close()
	if rBadWaiveRel.StatusCode != http.StatusNotFound {
		t.Fatalf("expected 404 NotFound on nonexistent release in /request-waive, got %d", rBadWaiveRel.StatusCode)
	}
	// Release decisions are decoupled from case_id: requesting deploy approval without a valid case_id succeeds and keeps Dashboard healthy.
	rDecoupledDeploy := doJSON(http.MethodPost, "/api/releases/REL-WEB-PLAN-2/request-deploy", "mgr-tok", `{
		"case_id": "CASE-TYPO-DOES-NOT-EXIST",
		"candidate_sha": "1111222233334444555566667777888899990000"
	}`)
	rDecoupledDeploy.Body.Close()
	if rDecoupledDeploy.StatusCode != http.StatusOK {
		t.Fatalf("expected 200 OK on case-decoupled /request-deploy, got %d", rDecoupledDeploy.StatusCode)
	}
	if _, _, dErr := svc.Dashboard(ctx); dErr != nil {
		t.Fatalf("expected Dashboard to stay healthy after case-decoupled deploy request, got %v", dErr)
	}

	// 3) Loop 1 auto-ratifiable Pact with a pending pact_ratify decision MUST return can_ratify_pact=true and ratify_decision_id="",
	//    and POST /pact/ratify with that ratify_decision_id ("") MUST succeed 200 OK instead of 403!
	rLoop1Case := doJSON(http.MethodPost, "/api/cases", "mgr-tok", `{"case_id":"CASE-LOOP1-PENDING","goal":"Loop 1 자동 비준 검증","zone":"secure"}`)
	rLoop1Case.Body.Close()
	rLoop1Sub := doJSON(http.MethodPost, "/api/cases/CASE-LOOP1-PENDING/pact/submit", "mgr-tok", `{
		"decision_id": "dec_ratify_loop1_pending",
		"pact": {
			"schema_version": 1,
			"pact_id": "pact_loop1_pending",
			"revision": 1,
			"case_id": "CASE-LOOP1-PENDING",
			"zone": "secure",
			"goal": "Loop 1 자동 비준 검증",
			"outcome_forecast": {"compatibility": "backward_compatible", "rollback": "instant_git_revert"},
			"tasks": [{
				"task_id": "t1_loop1",
				"task_class": "patch_small",
				"zone": "secure",
				"seat": "payments-api",
				"delegate": "claude",
				"mode": "cell_execute",
				"budget": {"max_minutes": 10, "max_tokens": 8000},
				"write_paths": ["services/payments/retry.go"],
				"non_goals": ["스키마 변경 금지"],
				"handoff": {"answer_as": "패치 요약", "so_that": "통합 검증"},
				"verify_cmds": [{"runner_id": "go-test", "cwd": "."}]
			}]
		}
	}`)
	rLoop1Sub.Body.Close()
	if rLoop1Sub.StatusCode != http.StatusOK {
		t.Fatalf("expected 200 OK submitting Loop 1 Pact, got %d", rLoop1Sub.StatusCode)
	}
	rCasesRaw := doJSON(http.MethodGet, "/api/cases?zone=secure&view=full", "mgr-tok", "")
	var rawMap map[string]any
	_ = json.NewDecoder(rCasesRaw.Body).Decode(&rawMap)
	rCasesRaw.Body.Close()
	var loop1CanRatify bool
	var loop1RatifyDecID string
	for _, item := range rawMap["cases"].([]any) {
		m := item.(map[string]any)
		if m["case_id"] == "CASE-LOOP1-PENDING" {
			loop1CanRatify, _ = m["can_ratify_pact"].(bool)
			loop1RatifyDecID, _ = m["ratify_decision_id"].(string)
		}
	}
	if !loop1CanRatify || loop1RatifyDecID != "" {
		t.Fatalf("expected Loop 1 Pact with pending decision to report can_ratify_pact=true and ratify_decision_id=\"\", got can=%v dec=%q", loop1CanRatify, loop1RatifyDecID)
	}
	rLoop1Ratify := doJSON(http.MethodPost, "/api/cases/CASE-LOOP1-PENDING/pact/ratify", "mgr-tok", `{"decision_id":""}`)
	rLoop1Ratify.Body.Close()
	if rLoop1Ratify.StatusCode != http.StatusOK {
		t.Fatalf("expected 200 OK ratifying Loop 1 Pact without resolved decision, got %d", rLoop1Ratify.StatusCode)
	}

	// 4) InvestigateCase MUST reject running an open-zone Seat on a secure-zone Case (`ErrZoneWriteDownDenied`):
	if err := svc.ProvisionSeat(ctx, archetype.Seat{
		SeatID:            "open-researcher",
		ArchetypeID:       archetype.MarketResearcher,
		Zone:              zone.Open,
		EndpointProfile:   "pub",
		Delegate:          "agy",
		AllowedNamespaces: []string{"market/**"},
	}, zone.EndpointProfile{Name: "pub", Zone: zone.Open}); err != nil {
		t.Fatal(err)
	}
	if _, invErr := svc.InvestigateCase(ctx, app.InvestigateRequest{
		CaseID:   "CASE-BFF-NEW",
		SeatID:   "open-researcher",
		Question: "기밀 결제 재시도 임계치 분석",
	}); !errors.Is(invErr, zone.ErrZoneWriteDownDenied) {
		t.Fatalf("expected ErrZoneWriteDownDenied when investigating secure case with open seat, got %v", invErr)
	}

	// 5) Multi-Issue Bundling & Case Assignment + Agent Comment & External Issue Close + Multi-Session Direct Seat Ask:
	var ghClosedPayloads []string
	var ghCloseComments []string
	ghMock := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		b, _ := io.ReadAll(r.Body)
		switch {
		case r.Method == http.MethodPost && strings.HasSuffix(r.URL.Path, "/issues/160/comments"):
			ghCloseComments = append(ghCloseComments, string(b))
			w.WriteHeader(http.StatusCreated)
			_, _ = w.Write([]byte(`{"id":77}`))
		case r.Method == http.MethodPatch && strings.HasSuffix(r.URL.Path, "/issues/160"):
			ghClosedPayloads = append(ghClosedPayloads, string(b))
			w.WriteHeader(http.StatusOK)
			_, _ = w.Write([]byte(`{"number":160,"state":"closed"}`))
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	defer ghMock.Close()

	t.Setenv("TEST_GH_CLOSE_TOKEN", "ghs_close_test")
	ghOpenConn, err := connector.NewExternalConnector(config.IntegrationProfile{
		Name:       "gh-open-orders",
		Provider:   "github",
		Zone:       zone.Open,
		APIBaseURL: ghMock.URL,
		Repo:       "acme/orders",
		AuthEnv:    "TEST_GH_CLOSE_TOKEN",
	}, true)
	if err != nil {
		t.Fatal(err)
	}
	svc.WithConnectors(map[string]port.ExternalConnector{"gh-open-orders": ghOpenConn})

	for _, iss := range []delivery.Issue{
		{IssueID: "ISS-B1", Title: "주문 CSV 타임아웃", Kind: "perf", Severity: delivery.SeverityHigh, Status: delivery.IssueOpen, Zone: zone.Secure},
		{IssueID: "ISS-B2", Title: "주문 검색 풀 고갈", Kind: "perf", Severity: delivery.SeverityHigh, Status: delivery.IssueOpen, Zone: zone.Open},
		{IssueID: "ISS-B3", Title: "보조 캐시 미스 중복 쿼리", Kind: "perf", Severity: delivery.SeverityMedium, Status: delivery.IssueOpen, Zone: zone.Secure},
		{IssueID: "ISS-CLOSE-160", Title: "단순 설정 문의", Kind: "feature", Severity: delivery.SeverityLow, Status: delivery.IssueOpen, Zone: zone.Open, ExternalRef: "github:acme/orders#160"},
	} {
		if err := svc.OpenIssue(ctx, iss); err != nil {
			t.Fatal(err)
		}
	}

	// 5a) Bundling a `secure` issue (`ISS-B1`) into an `open` Case MUST fail with 403 Forbidden:
	rBadBundle := doJSON(http.MethodPost, "/api/issues/triage", "mgr-tok", `{"mode":"bundle_new_case","issue_ids":["ISS-B1","ISS-B2"],"case_id":"CASE-OPEN-LEAK","goal":"누출 시도","zone":"open"}`)
	rBadBundle.Body.Close()
	if rBadBundle.StatusCode != http.StatusForbidden {
		t.Fatalf("expected 403 Forbidden bundling secure issue into open case, got %d", rBadBundle.StatusCode)
	}

	// 5b) Bundling `ISS-B1` (secure) + `ISS-B2` (open) into a `secure` Case succeeds (`201`), AND `GET /api/cases?zone=open` hides the `secure` Case ID on `ISS-B2`!
	rOkBundle := doJSON(http.MethodPost, "/api/issues/triage", "mgr-tok", `{"mode":"bundle_new_case","issue_ids":["ISS-B1","ISS-B2"],"case_id":"CASE-BUNDLED-1","goal":"유사 지연 통합 해결","zone":"secure"}`)
	rOkBundle.Body.Close()
	if rOkBundle.StatusCode != http.StatusCreated {
		t.Fatalf("expected 201 Created bundling issues into secure case, got %d", rOkBundle.StatusCode)
	}
	rOpenCasesView, _ := http.NewRequest(http.MethodGet, "http://127.0.0.1:8570/api/cases?zone=open", nil)
	rOpenCasesView.Header.Set("X-Nerv-Token", "open-tok")
	wOpenCasesView := httptest.NewRecorder()
	srv.ServeHTTP(wOpenCasesView, rOpenCasesView)
	if strings.Contains(wOpenCasesView.Body.String(), "CASE-BUNDLED-1") {
		t.Fatalf("open viewer /api/cases leaked secure ActiveCaseID CASE-BUNDLED-1: %s", wOpenCasesView.Body.String())
	}

	// 5c) Assigning `ISS-B3` onto active `CASE-BUNDLED-1` succeeds (`200`):
	rAssign := doJSON(http.MethodPost, "/api/issues/triage", "mgr-tok", `{"mode":"assign_existing_case","issue_ids":["ISS-B3"],"case_id":"CASE-BUNDLED-1"}`)
	rAssign.Body.Close()
	if rAssign.StatusCode != http.StatusOK {
		t.Fatalf("expected 200 OK assigning issue onto existing case, got %d", rAssign.StatusCode)
	}

	// 5d) Closing `ISS-CLOSE-160` externally with a leaked secret in comment MUST be blocked (`422`) BEFORE touching GitHub or closing in ledger:
	rLeakClose := doJSON(http.MethodPost, "/api/issues/ISS-CLOSE-160/close", "mgr-tok", `{"resolution":"not_needed","comment":"내부 토큰 ghp_1234567890abcdefghijklmnopqrstuv 참고","push_external":true}`)
	rLeakClose.Body.Close()
	if rLeakClose.StatusCode != http.StatusUnprocessableEntity || len(ghCloseComments) != 0 {
		t.Fatalf("expected 422 scanner block with 0 GitHub calls, got status=%d calls=%d", rLeakClose.StatusCode, len(ghCloseComments))
	}

	// 5e) Closing `ISS-CLOSE-160` with `open-researcher` Seat auto-drafts clean comment, posts to GitHub, and PATCHes `state=closed`!
	rOkClose := doJSON(http.MethodPost, "/api/issues/ISS-CLOSE-160/close", "mgr-tok", `{"seat_id":"open-researcher","resolution":"not_needed","push_external":true}`)
	closeBody, _ := io.ReadAll(rOkClose.Body)
	rOkClose.Body.Close()
	if rOkClose.StatusCode != http.StatusOK {
		t.Fatalf("expected 200 OK closing issue with agent comment, got %d: %s", rOkClose.StatusCode, string(closeBody))
	}
	if len(ghCloseComments) != 1 || len(ghClosedPayloads) != 1 || !strings.Contains(ghClosedPayloads[0], `"state":"closed"`) || !strings.Contains(ghClosedPayloads[0], `"not_planned"`) {
		t.Fatalf("expected GitHub comment + state=closed (not_planned) PATCH, got comments=%v patches=%v", ghCloseComments, ghClosedPayloads)
	}

	// 5f) Multi-session direct Seat consultation (`default` & `arch-check`) + zone isolation on `GET /api/seats`:
	rAskMissing := doJSON(http.MethodPost, "/api/seats/nonexistent-seat/ask", "mgr-tok", `{"session_id":"default","question":"없는 좌석"}`)
	rAskMissing.Body.Close()
	if rAskMissing.StatusCode != http.StatusNotFound {
		t.Fatalf("expected 404 NotFound on nonexistent seat ask, got %d", rAskMissing.StatusCode)
	}
	rAsk1 := doJSON(http.MethodPost, "/api/seats/payments-api/ask", "mgr-tok", `{"session_id":"default","question":"결제 재시도 기본 정책은?"}`)
	rAsk1.Body.Close()
	rAsk2 := doJSON(http.MethodPost, "/api/seats/payments-api/ask", "mgr-tok", `{"session_id":"arch-check","question":"별도 세션 아키텍처 점검 질문","context":{"page":"케이스","path":"/cases"}}`)
	var dockTurn app.SeatInquiry
	if err := json.NewDecoder(rAsk2.Body).Decode(&dockTurn); err != nil {
		t.Fatal(err)
	}
	rAsk2.Body.Close()
	if want := "[콘솔 맥락]\n현재 화면: 케이스 (/cases)\n" + app.FormatTurnPermissionSnapshot(app.TurnPermissionSnapshot{Mode: "consult"}) + "\n\n[사용자 요청]\n별도 세션 아키텍처 점검 질문"; dockTurn.Question != want {
		t.Fatalf("unexpected dock question: %q", dockTurn.Question)
	}
	if rAsk1.StatusCode != http.StatusOK || rAsk2.StatusCode != http.StatusOK {
		t.Fatalf("expected 200 OK on multi-session seat ask, got %d / %d", rAsk1.StatusCode, rAsk2.StatusCode)
	}
	rSeatsSec, _ := http.NewRequest(http.MethodGet, "http://127.0.0.1:8570/api/seats?zone=secure", nil)
	rSeatsSec.Header.Set("X-Nerv-Token", "mgr-tok")
	wSeatsSec := httptest.NewRecorder()
	srv.ServeHTTP(wSeatsSec, rSeatsSec)
	if !strings.Contains(wSeatsSec.Body.String(), "arch-check") || !strings.Contains(wSeatsSec.Body.String(), "결제 재시도 기본 정책은?") {
		t.Fatalf("expected secure /api/seats to return multi-session inquiries, got %s", wSeatsSec.Body.String())
	}
	rSeatsOpen, _ := http.NewRequest(http.MethodGet, "http://127.0.0.1:8570/api/seats?zone=open", nil)
	rSeatsOpen.Header.Set("X-Nerv-Token", "open-tok")
	wSeatsOpen := httptest.NewRecorder()
	srv.ServeHTTP(wSeatsOpen, rSeatsOpen)
	if strings.Contains(wSeatsOpen.Body.String(), "결제 재시도 기본 정책은?") {
		t.Fatalf("open viewer /api/seats leaked secure seat inquiry: %s", wSeatsOpen.Body.String())
	}
}

type blockingSteerCellProvider struct {
	root string
}

func (b *blockingSteerCellProvider) CreateWorkCell(_ context.Context, caseID, taskID string, z zone.Zone, _ string) (port.Cell, error) {
	dir := filepath.Join(b.root, caseID+"-"+taskID)
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return port.Cell{}, err
	}
	return port.Cell{ID: caseID + "-" + taskID, Kind: port.CellWork, Zone: z, Path: dir}, nil
}
func (b *blockingSteerCellProvider) CommitWorkCell(_ context.Context, c port.Cell, _ string) (port.Cell, bool, error) {
	return c, false, nil
}
func (b *blockingSteerCellProvider) CreateVerifyCell(_ context.Context, c port.Cell) (port.Cell, error) {
	return c, nil
}
func (b *blockingSteerCellProvider) CreateIntegrationCell(_ context.Context, _, _ string) (port.Cell, error) {
	return port.Cell{}, nil
}
func (b *blockingSteerCellProvider) MergeIntoIntegration(_ context.Context, _ port.Cell, _, _ string) (string, error) {
	return "", nil
}
func (b *blockingSteerCellProvider) AdvanceBranch(_ context.Context, _, _ string) error { return nil }
func (b *blockingSteerCellProvider) TreeHash(_ context.Context, _ string) (string, error) {
	return "clean", nil
}
func (b *blockingSteerCellProvider) Cleanup(_ context.Context, c port.Cell) error {
	return os.RemoveAll(c.Path)
}

type blockingSteerDelegate struct {
	mu             sync.Mutex
	blockNext      bool
	startedCh      chan string
	interruptedIDs []string
	prompts        []string
}

func (d *blockingSteerDelegate) Name() string        { return "codex" }
func (d *blockingSteerDelegate) ModelFamily() string { return "openai-gpt" }
func (d *blockingSteerDelegate) Probe(_ context.Context) (port.ProbeResult, error) {
	return port.ProbeResult{Delegate: "codex", ModelFamily: "openai-gpt", Healthy: true}, nil
}
func (d *blockingSteerDelegate) Consult(ctx context.Context, req port.ConsultRequest) (port.RunOutput, error) {
	d.mu.Lock()
	d.prompts = append(d.prompts, req.Prompt)
	shouldBlock := d.blockNext && strings.Contains(req.RunID, "-uphill-")
	if shouldBlock {
		d.blockNext = false
	}
	d.mu.Unlock()
	if shouldBlock {
		if req.OnOutput != nil {
			req.OnOutput("ALTER TABLE orders ADD COLUMN legacy_migration_flag INT 검토 중...\n")
		}
		select {
		case d.startedCh <- req.RunID:
		default:
		}
		<-ctx.Done()
		return port.RunOutput{}, ctx.Err()
	}
	return port.RunOutput{Text: "조정된 방향으로 조사 완료", ModelFamily: "openai-gpt", TokensUsed: 42, DurationMS: 100}, nil
}
func (d *blockingSteerDelegate) Execute(_ context.Context, _ port.ExecuteRequest) (port.RunOutput, error) {
	return port.RunOutput{}, nil
}
func (d *blockingSteerDelegate) Verify(_ context.Context, _ port.VerifyRequest) (port.RunOutput, error) {
	return port.RunOutput{}, nil
}
func (d *blockingSteerDelegate) Interrupt(_ context.Context, runID string) error {
	d.mu.Lock()
	d.interruptedIDs = append(d.interruptedIDs, runID)
	d.mu.Unlock()
	return nil
}

func TestMidFlightSteerInterruptsLiveRunPinsDossierAndInjectsPrompt(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	st, err := jsonl.New(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	del := &blockingSteerDelegate{
		blockNext: true,
		startedCh: make(chan string, 2),
	}
	ep := zone.EndpointProfile{Name: "local-ollama", Zone: zone.Secure, BaseURL: "http://127.0.0.1:11434/v1", ApprovedForSecure: true}
	svc := app.NewService(st, declass.New()).
		WithEndpoints([]zone.EndpointProfile{ep}).
		WithExecutionEngine(&blockingSteerCellProvider{root: t.TempDir()}, nil, map[string]port.DelegateAdapter{"codex": del})

	if err := svc.ProvisionSeat(ctx, archetype.Seat{
		SeatID:            "orders-api",
		ArchetypeID:       archetype.BackendDev,
		Zone:              zone.Secure,
		EndpointProfile:   "local-ollama",
		Delegate:          "codex",
		AllowedNamespaces: []string{"services/orders/**"},
	}, ep); err != nil {
		t.Fatal(err)
	}
	// A second seat uses the same harness but is not assigned to this case.
	if err := svc.ProvisionSeat(ctx, archetype.Seat{
		SeatID: "other-codex", ArchetypeID: archetype.BackendDev, Zone: zone.Secure,
		EndpointProfile: ep.Name, Delegate: "codex", AllowedNamespaces: []string{"services/other/**"},
	}, ep); err != nil {
		t.Fatal(err)
	}
	if _, err := svc.OpenCase(ctx, "CASE-LIVE-STEER", "주문 배치 타임아웃 해결", zone.Secure, 45, 2.0); err != nil {
		t.Fatal(err)
	}

	srv, err := web.NewServer(svc, st, web.Config{SessionToken: "mgr-tok", OpenToken: "open-tok"})
	if err != nil {
		t.Fatal(err)
	}
	doJSON := func(path, body string) *http.Response {
		req, _ := http.NewRequest(http.MethodPost, "http://127.0.0.1:8570"+path, bytes.NewBufferString(body))
		req.Header.Set("X-Nerv-Token", "mgr-tok")
		req.Header.Set("Origin", "http://127.0.0.1:8570")
		req.Header.Set("Content-Type", "application/json")
		rec := httptest.NewRecorder()
		srv.ServeHTTP(rec, req)
		return rec.Result()
	}

	// 1. Start a live blocking Uphill investigation on CASE-LIVE-STEER:
	invDone := make(chan int, 1)
	go func() {
		r := doJSON("/api/cases/CASE-LIVE-STEER/investigate", `{"seat_id":"orders-api","question":"전체 테이블 마이그레이션 검토"}`)
		r.Body.Close()
		invDone <- r.StatusCode
	}()

	activeRunID := <-del.startedCh
	runsLive := svc.ListActiveRuns(zone.Secure)
	if len(runsLive) != 1 || !strings.Contains(runsLive[0].LatestOutput, "ALTER TABLE orders") {
		t.Fatalf("expected 1 active run with live streaming output on CASE-LIVE-STEER, got %+v", runsLive)
	}
	if len(svc.ListActiveRuns(zone.Open)) != 0 {
		t.Fatalf("expected open reader to see 0 secure active runs, got %+v", svc.ListActiveRuns(zone.Open))
	}
	doGET := func(path, tok string) string {
		req, _ := http.NewRequest(http.MethodGet, "http://127.0.0.1:8570"+path, nil)
		req.Header.Set("X-Nerv-Token", tok)
		rec := httptest.NewRecorder()
		srv.ServeHTTP(rec, req)
		b, _ := io.ReadAll(rec.Result().Body)
		return string(b)
	}
	for _, route := range []string{"/api/cases", "/api/agents"} {
		var response struct {
			Matrix struct {
				Squads []struct {
					ID    string `json:"case_id"`
					Cells map[string][]struct {
						Task   string `json:"task_id"`
						Status string `json:"status"`
					}
				} `json:"squads"`
			} `json:"squad_matrix"`
		}
		if err := json.Unmarshal([]byte(doGET(route+"?zone=secure&view=full", "mgr-tok")), &response); err != nil {
			t.Fatal(err)
		}
		if len(response.Matrix.Squads) != 1 {
			t.Fatalf("%s missing case row: %+v", route, response)
		}
		row := response.Matrix.Squads[0]
		tasks := row.Cells["orders-api"]
		if row.ID != "CASE-LIVE-STEER" || len(row.Cells) != 1 || len(tasks) != 1 || tasks[0].Task != runsLive[0].TaskID || tasks[0].Status != "running" {
			t.Fatalf("%s incorrect live assignment: %+v", route, row)
		}
	}
	if casesBody := doGET("/api/cases?zone=secure&view=full", "mgr-tok"); !strings.Contains(casesBody, "ALTER TABLE orders") || !strings.Contains(casesBody, "전체 테이블 마이그레이션 검토") {
		t.Fatalf("expected GET /api/cases?zone=secure to expose both request_summary/prompt and live latest_output for steering review, got:\n%s", casesBody)
	}
	if openCasesBody := doGET("/api/cases?zone=open&view=full", "open-tok"); strings.Contains(openCasesBody, "ALTER TABLE orders") || strings.Contains(openCasesBody, "전체 테이블 마이그레이션 검토") {
		t.Fatalf("expected GET /api/cases?zone=open to hide secure request & live output, got:\n%s", openCasesBody)
	}

	// 2. Manager sends mid-flight `interrupt_and_steer` with `pin_to_dossier = true` while investigation is running!
	rSteer := doJSON("/api/cases/CASE-LIVE-STEER/steer", `{
		"seat_id": "orders-api",
		"action": "interrupt_and_steer",
		"directive": "스키마 마이그레이션 절대 금지 - 기존 캐시 키 prefix 조정으로만 해결해",
		"pin_to_dossier": true
	}`)
	rSteer.Body.Close()
	if rSteer.StatusCode != http.StatusOK {
		t.Fatalf("expected 200 OK on POST /steer, got %d", rSteer.StatusCode)
	}

	invStatus := <-invDone
	if invStatus != http.StatusConflict {
		t.Fatalf("expected interrupted investigate request to exit with 409 Conflict, got %d", invStatus)
	}

	del.mu.Lock()
	gotInterrupted := append([]string(nil), del.interruptedIDs...)
	del.mu.Unlock()
	if len(gotInterrupted) != 1 || gotInterrupted[0] != activeRunID {
		t.Fatalf("expected Delegate.Interrupt(%q), got %v", activeRunID, gotInterrupted)
	}

	cAfter, err := svc.LoadCase(ctx, "CASE-LIVE-STEER")
	if err != nil || cAfter.State != caseflow.Coordinating {
		t.Fatalf("expected CASE-LIVE-STEER to transition to coordinating after interrupt, got state=%q err=%v", cAfter.State, err)
	}

	dos, err := svc.Dossiers().LoadDossier(ctx, "orders-api", zone.Secure)
	if err != nil || len(dos.StandingCorrections) != 1 || !dos.StandingCorrections[0].Pinned {
		t.Fatalf("expected pinned StandingCorrection saved in orders-api RoleDossier, got %+v (err=%v)", dos, err)
	}

	// 3. Subsequent Uphill investigation automatically receives the injected `[관리자 실시간 방향 교정 지시]`!
	rResumed := doJSON("/api/cases/CASE-LIVE-STEER/investigate", `{"seat_id":"orders-api","question":"캐시 키 구조 재점검"}`)
	rResumed.Body.Close()
	if rResumed.StatusCode != http.StatusOK {
		t.Fatalf("expected resumed investigate to succeed with 200 OK, got %d", rResumed.StatusCode)
	}
	del.mu.Lock()
	lastPrompt := del.prompts[len(del.prompts)-1]
	del.mu.Unlock()
	if !strings.Contains(lastPrompt, "[관리자 실시간 방향 교정 지시 - 최우선 준수]") ||
		!strings.Contains(lastPrompt, "스키마 마이그레이션 절대 금지") {
		t.Fatalf("expected resumed investigation prompt to include injected steering directive, got:\n%s", lastPrompt)
	}
	afterCasesBody := doGET("/api/cases?zone=secure&view=full", "mgr-tok")
	if !strings.Contains(afterCasesBody, `"status":"interrupted"`) ||
		!strings.Contains(afterCasesBody, "전체 테이블 마이그레이션 검토") ||
		!strings.Contains(afterCasesBody, "캐시 키 구조 재점검") ||
		!strings.Contains(afterCasesBody, "ALTER TABLE orders") ||
		!strings.Contains(afterCasesBody, "조정된 방향으로 조사 완료") {
		t.Fatalf("expected recent_outputs to preserve request_summary/prompt, interrupted partial output, and resumed output, got:\n%s", afterCasesBody)
	}
	if openAgentsBody := doGET("/api/agents?zone=open", "open-tok"); strings.Contains(openAgentsBody, "조정된 방향으로 조사 완료") || strings.Contains(openAgentsBody, "ALTER TABLE orders") {
		t.Fatalf("expected GET /api/agents?zone=open to hide secure recent_outputs, got:\n%s", openAgentsBody)
	}
}

type failOnceArtifactStore struct {
	port.ArtifactStore
	mu       sync.Mutex
	failNext bool
}

func (f *failOnceArtifactStore) Publish(ctx context.Context, rec port.ArtifactRecord) error {
	f.mu.Lock()
	shouldFail := f.failNext
	f.failNext = false
	f.mu.Unlock()
	if shouldFail {
		return errors.New("simulated transient artifact hub write failure")
	}
	return f.ArtifactStore.Publish(ctx, rec)
}

func TestReviewRound9_AllFiveBackendFindings(t *testing.T) {
	ctx := context.Background()
	stateDir := t.TempDir()
	st, err := jsonl.New(stateDir)
	if err != nil {
		t.Fatal(err)
	}

	// Mock GitLab & Slack endpoints for P2 #3 (MR close & unsupported close rejection before comment):
	var glCalls []string
	var slackCalls int
	extMock := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		b, _ := io.ReadAll(r.Body)
		switch {
		case strings.Contains(r.URL.Path, "/merge_requests/55/notes") && r.Method == http.MethodPost:
			glCalls = append(glCalls, "POST_MR_NOTE")
			w.WriteHeader(http.StatusCreated)
			_, _ = w.Write([]byte(`{"id":1}`))
		case strings.HasSuffix(r.URL.Path, "/merge_requests/55") && r.Method == http.MethodPut:
			glCalls = append(glCalls, "PUT_MR_CLOSE:"+string(b))
			w.WriteHeader(http.StatusOK)
			_, _ = w.Write([]byte(`{"iid":55,"state":"closed"}`))
		case strings.Contains(r.URL.Path, "/slack"):
			slackCalls++
			w.WriteHeader(http.StatusOK)
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	defer extMock.Close()

	t.Setenv("TEST_GL_R9_TOK", "glpat_r9")
	glConn, err := connector.NewGitLabConnector(config.IntegrationProfile{
		Name:       "gl-open",
		Provider:   "gitlab",
		Zone:       zone.Open,
		APIBaseURL: extMock.URL + "/api/v4",
		Repo:       "group/proj",
		AuthEnv:    "TEST_GL_R9_TOK",
	}, true)
	if err != nil {
		t.Fatal(err)
	}
	slackConn, err := connector.NewSlackConnector(config.IntegrationProfile{
		Name:       "slack-open",
		Provider:   "slack",
		Zone:       zone.Open,
		APIBaseURL: extMock.URL + "/slack",
		Project:    "#ops",
	}, true)
	if err != nil {
		t.Fatal(err)
	}

	svc := app.NewService(st, declass.New()).WithConnectors(map[string]port.ExternalConnector{
		"gl-open":    glConn,
		"slack-open": slackConn,
	})
	srv, err := web.NewServer(svc, st, web.Config{SessionToken: "mgr-tok", OpenToken: "open-tok"})
	if err != nil {
		t.Fatal(err)
	}
	doJSON := func(path, body string) *http.Response {
		req, _ := http.NewRequest(http.MethodPost, "http://127.0.0.1:8570"+path, bytes.NewBufferString(body))
		req.Header.Set("X-Nerv-Token", "mgr-tok")
		req.Header.Set("Origin", "http://127.0.0.1:8570")
		req.Header.Set("Content-Type", "application/json")
		rec := httptest.NewRecorder()
		srv.ServeHTTP(rec, req)
		return rec.Result()
	}

	// 1. P1 #1: Open issue assigned to a `secure` Case MUST NEVER leak the `secure` Case ID into
	//    `ledger/open/global.jsonl`, `ListIssues(zone.Open)`, or an `open` Release's Hub Markdown!
	if _, err := svc.OpenCase(ctx, "CASE-SEC-R9", "기밀 결제 한도 개편", zone.Secure, 45, 2.0); err != nil {
		t.Fatal(err)
	}
	if err := svc.OpenIssue(ctx, delivery.Issue{
		IssueID: "ISS-OPEN-R9", Title: "공개 포털 오류 제보", Kind: "bug",
		Severity: delivery.SeverityHigh, Status: delivery.IssueOpen, Zone: zone.Open,
	}); err != nil {
		t.Fatal(err)
	}
	if _, err := svc.AssignIssuesToCase(ctx, []string{"ISS-OPEN-R9"}, "CASE-SEC-R9"); err != nil {
		t.Fatal(err)
	}
	secIssues, _ := svc.ListIssues(ctx, zone.Secure)
	if secIssues["ISS-OPEN-R9"].ActiveCaseID != "CASE-SEC-R9" {
		t.Fatalf("expected secure reader to see ActiveCaseID=CASE-SEC-R9, got %+v", secIssues["ISS-OPEN-R9"])
	}
	openIssues, _ := svc.ListIssues(ctx, zone.Open)
	if openIssues["ISS-OPEN-R9"].ActiveCaseID != "" {
		t.Fatalf("open reader leaked secure ActiveCaseID: %+v", openIssues["ISS-OPEN-R9"])
	}
	rawOpenLedger, err := os.ReadFile(filepath.Join(stateDir, "ledger", "open", "global.jsonl"))
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(rawOpenLedger), "CASE-SEC-R9") {
		t.Fatalf("ledger/open/global.jsonl leaked secure Case ID: %s", string(rawOpenLedger))
	}
	if _, err := svc.PlanRelease(ctx, delivery.Release{
		ReleaseID:     "REL-OPEN-R9",
		Version:       "v2.0.0",
		Title:         "공개 릴리즈 계획",
		Zone:          zone.Open,
		FreezeDate:    "2026-12-01",
		ReleaseDate:   "2026-12-05",
		IncludedIssue: []string{"ISS-OPEN-R9"},
		TestSchedule: []delivery.TestMilestone{
			{MilestoneID: "m1", Title: "공개 스모크", OwnerSeat: "qa", PlannedDate: "2026-12-02", Status: delivery.MilestonePassed},
		},
		Deployment: delivery.DeploymentPlan{Environment: delivery.EnvStaging, Strategy: delivery.StrategyRolling, RollbackRef: "v1.9.0"},
	}); err != nil {
		t.Fatal(err)
	}
	openPlanBytes, _, err := svc.Artifacts().ReadContent(ctx, zone.Open, "releases/REL-OPEN-R9@v1")
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(openPlanBytes), "CASE-SEC-R9") {
		t.Fatalf("open Release Markdown leaked secure Case ID CASE-SEC-R9:\n%s", string(openPlanBytes))
	}

	// 2. P1 #2: Closing an unverified in-case issue as `completed` MUST fail with 409 Conflict (`ErrIssueVerificationRequired`)
	//    and MUST NOT mark `ExternallyVerified = true` or pass Release readiness!
	rPrematureComplete := doJSON("/api/issues/ISS-OPEN-R9/close", `{"resolution":"completed","comment":"수동 조기 완료 시도"}`)
	rPrematureComplete.Body.Close()
	if rPrematureComplete.StatusCode != http.StatusConflict {
		t.Fatalf("expected 409 Conflict when closing unverified in-case issue as completed, got %d", rPrematureComplete.StatusCode)
	}
	relsOpen, _ := svc.ListReleases(ctx, zone.Open)
	issOpenNow, _ := svc.ListIssues(ctx, zone.Open)
	if relsOpen["REL-OPEN-R9"].CheckReadiness(issOpenNow, nil, time.Now()).Ready {
		t.Fatal("expected REL-OPEN-R9 readiness to remain blocked while ISS-OPEN-R9 is unverified")
	}
	// Once CASE-SEC-R9 is verified, closing as `completed` succeeds!
	_, _ = st.AppendCase(ctx, "CASE-SEC-R9", ledger.Event{
		Type: ledger.HillMoved, CaseID: "CASE-SEC-R9", Zone: zone.Secure,
		Data: json.RawMessage(`{"from":"investigating","to":"verified"}`),
	})
	rVerifiedComplete := doJSON("/api/issues/ISS-OPEN-R9/close", `{"resolution":"completed","comment":"케이스 검증 완료 후 종결"}`)
	rVerifiedComplete.Body.Close()
	if rVerifiedComplete.StatusCode != http.StatusOK {
		t.Fatalf("expected 200 OK closing issue as completed after linked case is verified, got %d", rVerifiedComplete.StatusCode)
	}

	// 3. P2 #3: GitLab MR (`gitlab:group/proj!55`) close sends PUT /merge_requests/55 state_event=close,
	//    while unsupported close connector (`slack-open`) rejects BEFORE posting any message!
	if err := svc.OpenIssue(ctx, delivery.Issue{
		IssueID: "ISS-GL-MR-55", Title: "MR 유입 이슈", Kind: "feature",
		Severity: delivery.SeverityLow, Status: delivery.IssueOpen, Zone: zone.Open,
		ExternalRef: "gitlab:group/proj!55",
	}); err != nil {
		t.Fatal(err)
	}
	rGLClose := doJSON("/api/issues/ISS-GL-MR-55/close", `{"resolution":"not_needed","push_external":true,"connector":"gl-open"}`)
	rGLClose.Body.Close()
	if rGLClose.StatusCode != http.StatusOK || len(glCalls) != 2 || !strings.Contains(glCalls[1], `"state_event":"close"`) {
		t.Fatalf("expected GitLab MR note + PUT merge_requests/55 state_event=close, got status=%d calls=%v", rGLClose.StatusCode, glCalls)
	}
	if err := svc.OpenIssue(ctx, delivery.Issue{
		IssueID: "ISS-SLACK-NO-CLOSE", Title: "슬랙 알림 항목", Kind: "bug",
		Severity: delivery.SeverityLow, Status: delivery.IssueOpen, Zone: zone.Open,
		ExternalRef: "slack:ops#1",
	}); err != nil {
		t.Fatal(err)
	}
	rSlackClose := doJSON("/api/issues/ISS-SLACK-NO-CLOSE/close", `{"resolution":"not_needed","push_external":true,"connector":"slack-open"}`)
	rSlackClose.Body.Close()
	if rSlackClose.StatusCode != http.StatusUnprocessableEntity || slackCalls != 0 {
		t.Fatalf("expected 422 before posting to Slack when connector cannot close issues, got status=%d slackCalls=%d", rSlackClose.StatusCode, slackCalls)
	}

	// 4. P2 #4: `BundleIssuesIntoNewCase` resumes cleanly if retried after partial failure!
	for _, id := range []string{"ISS-RETRY-1", "ISS-RETRY-2"} {
		if err := svc.OpenIssue(ctx, delivery.Issue{
			IssueID: id, Title: id, Kind: "bug", Severity: delivery.SeverityMedium, Status: delivery.IssueOpen, Zone: zone.Secure,
		}); err != nil {
			t.Fatal(err)
		}
	}
	// Simulate partial state where CASE-RETRY-B1 was opened and ISS-RETRY-1 bound, while ISS-RETRY-2 was not yet bound:
	if _, err := svc.OpenCase(ctx, "CASE-RETRY-B1", "묶음 재시도 검증", zone.Secure, 45, 2.0); err != nil {
		t.Fatal(err)
	}
	if _, err := svc.AssignIssuesToCase(ctx, []string{"ISS-RETRY-1"}, "CASE-RETRY-B1"); err != nil {
		t.Fatal(err)
	}
	rBundleRetry := doJSON("/api/issues/triage", `{"mode":"bundle_new_case","issue_ids":["ISS-RETRY-1","ISS-RETRY-2"],"case_id":"CASE-RETRY-B1","goal":"묶음 재시도 검증","zone":"secure"}`)
	rBundleRetry.Body.Close()
	if rBundleRetry.StatusCode != http.StatusCreated {
		t.Fatalf("expected 201 Created resuming incomplete bundle on matching case, got %d", rBundleRetry.StatusCode)
	}
	afterRetryIss, _ := svc.ListIssues(ctx, zone.Secure)
	if afterRetryIss["ISS-RETRY-2"].ActiveCaseID != "CASE-RETRY-B1" {
		t.Fatalf("expected ISS-RETRY-2 to be bound after bundle retry, got %+v", afterRetryIss["ISS-RETRY-2"])
	}
	// Once all issues are bound, duplicate bundle call returns 409 Conflict!
	rBundleDup := doJSON("/api/issues/triage", `{"mode":"bundle_new_case","issue_ids":["ISS-RETRY-1","ISS-RETRY-2"],"case_id":"CASE-RETRY-B1","goal":"묶음 재시도 검증","zone":"secure"}`)
	rBundleDup.Body.Close()
	if rBundleDup.StatusCode != http.StatusConflict {
		t.Fatalf("expected 409 Conflict on already-completed duplicate bundle call, got %d", rBundleDup.StatusCode)
	}

	// 5. P2 #5: `PlanRelease` retries missing Hub deliverable publish if initial Hub write failed after ledger append!
	flakyArt := &failOnceArtifactStore{ArtifactStore: st, failNext: true}
	flakyStore := struct {
		port.LedgerStore
		port.ArtifactStore
	}{LedgerStore: st, ArtifactStore: flakyArt}
	svcFlaky := app.NewService(flakyStore, declass.New())
	relPlan := delivery.Release{
		ReleaseID:   "REL-RETRY-HUB",
		Version:     "v3.0.0",
		Title:       "문서 재시도 검증",
		Zone:        zone.Secure,
		FreezeDate:  "2026-12-10",
		ReleaseDate: "2026-12-12",
		TestSchedule: []delivery.TestMilestone{
			{MilestoneID: "m1", Title: "회귀", OwnerSeat: "qa", PlannedDate: "2026-12-11", Status: delivery.MilestonePending},
		},
		Deployment: delivery.DeploymentPlan{Environment: delivery.EnvStaging, Strategy: delivery.StrategyCanary, RollbackRef: "v2.9.0"},
	}
	if _, err := svcFlaky.PlanRelease(ctx, relPlan); err == nil {
		t.Fatal("expected first PlanRelease to fail on simulated Hub publish error")
	}
	uri, err := svcFlaky.PlanRelease(ctx, relPlan)
	if err != nil || uri != "releases/REL-RETRY-HUB@v1" {
		t.Fatalf("expected retry of PlanRelease to publish missing Hub deliverable, got uri=%q err=%v", uri, err)
	}
	if _, err := svcFlaky.PlanRelease(ctx, relPlan); !errors.Is(err, app.ErrReleaseAlreadyExists) {
		t.Fatalf("expected subsequent PlanRelease after Hub deliverable exists to return ErrReleaseAlreadyExists, got %v", err)
	}
}

type r10MockCellProvider struct {
	root             string
	mu               sync.Mutex
	advancedBranches []string
	onAdvanceBranch  func()
}

func (p *r10MockCellProvider) CreateWorkCell(_ context.Context, caseID, taskID string, z zone.Zone, _ string) (port.Cell, error) {
	dir := filepath.Join(p.root, fmt.Sprintf("%s-%s", caseID, taskID))
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return port.Cell{}, err
	}
	return port.Cell{
		ID: caseID + "-" + taskID, Kind: port.CellWork, Zone: z, Path: dir,
		BaseSHA: "1111111", HeadSHA: "1111111", RepoBacked: z == zone.Secure,
	}, nil
}

func (p *r10MockCellProvider) CommitWorkCell(_ context.Context, c port.Cell, _ string) (port.Cell, bool, error) {
	c.HeadSHA = "2222222"
	return c, true, nil
}

func (p *r10MockCellProvider) CreateVerifyCell(_ context.Context, c port.Cell) (port.Cell, error) {
	return port.Cell{
		ID: c.ID + "-verify", Kind: port.CellVerify, Zone: c.Zone, Path: c.Path,
		BaseSHA: c.BaseSHA, HeadSHA: c.HeadSHA, RepoBacked: c.RepoBacked,
	}, nil
}

func (p *r10MockCellProvider) CreateIntegrationCell(_ context.Context, caseID, targetBranch string) (port.Cell, error) {
	dir := filepath.Join(p.root, "integ-"+caseID)
	_ = os.MkdirAll(dir, 0o700)
	return port.Cell{
		ID: "integ-" + caseID, Kind: port.CellIntegration, Zone: zone.Secure, Path: dir,
		Branch: targetBranch, BaseSHA: "1111111", HeadSHA: "1111111", RepoBacked: true,
	}, nil
}

func (p *r10MockCellProvider) MergeIntoIntegration(_ context.Context, _ port.Cell, commitSHA, _ string) (string, error) {
	return commitSHA, nil
}

func (p *r10MockCellProvider) AdvanceBranch(_ context.Context, targetBranch, commitSHA string) error {
	p.mu.Lock()
	hook := p.onAdvanceBranch
	p.advancedBranches = append(p.advancedBranches, targetBranch+":"+commitSHA)
	p.mu.Unlock()
	if hook != nil {
		hook()
	}
	return nil
}

func (p *r10MockCellProvider) TreeHash(_ context.Context, _ string) (string, error) {
	return "clean", nil
}

func (p *r10MockCellProvider) Cleanup(_ context.Context, c port.Cell) error {
	return os.RemoveAll(c.Path)
}

type r10PassRunner struct{}

func (r *r10PassRunner) RunTaskChecks(ctx context.Context, cellPath string, task pact.Task) ([]port.RunnerResult, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	res := make([]port.RunnerResult, 0, len(task.VerifyCmds))
	for _, vc := range task.VerifyCmds {
		res = append(res, port.RunnerResult{
			RunnerID: vc.RunnerID, Cwd: cellPath, Passed: true, ExitCode: 0, Output: "latency_ms=12\n",
		})
	}
	return res, nil
}

type r10StageBlockingDelegate struct {
	name           string
	family         string
	mu             sync.Mutex
	blockExecute   bool
	blockVerify    bool
	execStarted    chan string
	verifyStarted  chan string
	interruptedIDs []string
}

func (d *r10StageBlockingDelegate) Name() string        { return d.name }
func (d *r10StageBlockingDelegate) ModelFamily() string { return d.family }
func (d *r10StageBlockingDelegate) Probe(_ context.Context) (port.ProbeResult, error) {
	return port.ProbeResult{Delegate: d.name, ModelFamily: d.family, Healthy: true}, nil
}
func (d *r10StageBlockingDelegate) Consult(ctx context.Context, req port.ConsultRequest) (port.RunOutput, error) {
	if req.OnOutput != nil {
		req.OnOutput("교차 프로세스 조사 출력 중...\n")
	}
	select {
	case d.execStarted <- req.RunID:
	default:
	}
	<-ctx.Done()
	return port.RunOutput{}, ctx.Err()
}
func (d *r10StageBlockingDelegate) Execute(ctx context.Context, req port.ExecuteRequest) (port.RunOutput, error) {
	d.mu.Lock()
	shouldBlock := d.blockExecute
	d.mu.Unlock()
	if req.OnOutput != nil {
		req.OnOutput("태스크 구현 진행 중: " + req.Task.TaskID + "\n")
	}
	if req.Task.Mode == pact.ModeCellExecute && len(req.Task.LocalOutputs) > 0 {
		outFile := filepath.Join(req.CellPath, filepath.FromSlash(req.Task.LocalOutputs[0]))
		_ = os.MkdirAll(filepath.Dir(outFile), 0o700)
		_ = os.WriteFile(outFile, []byte(`{"latency_ms":12}`), 0o600)
	}
	if shouldBlock {
		select {
		case d.execStarted <- req.RunID:
		default:
		}
		<-ctx.Done()
		return port.RunOutput{}, ctx.Err()
	}
	return port.RunOutput{Text: "done", ModelFamily: d.family, TokensUsed: 50, DurationMS: 50}, nil
}
func (d *r10StageBlockingDelegate) Verify(ctx context.Context, req port.VerifyRequest) (port.RunOutput, error) {
	d.mu.Lock()
	shouldBlock := d.blockVerify
	d.mu.Unlock()
	if req.OnOutput != nil {
		req.OnOutput("검증 관문 심사 로그 스트리밍 중...\n")
	}
	if shouldBlock {
		select {
		case d.verifyStarted <- req.RunID:
		default:
		}
		<-ctx.Done()
		return port.RunOutput{}, ctx.Err()
	}
	return port.RunOutput{
		Text:        "verified",
		ModelFamily: d.family,
		TokensUsed:  20,
		DurationMS:  20,
		Verdict:     &port.VerifyVerdict{Passed: true, Summary: "ok"},
	}, nil
}
func (d *r10StageBlockingDelegate) Interrupt(_ context.Context, runID string) error {
	d.mu.Lock()
	d.interruptedIDs = append(d.interruptedIDs, runID)
	d.mu.Unlock()
	return nil
}

func TestReviewRound10_CrossProcessInterruptFullPipelineCancelBlockingDecisionAndFlock(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	stateDir := t.TempDir()
	st, err := jsonl.New(stateDir)
	if err != nil {
		t.Fatal(err)
	}

	secEP := zone.EndpointProfile{Name: "local-ollama", Zone: zone.Secure, BaseURL: "http://127.0.0.1:11434/v1", ApprovedForSecure: true}
	openEP := zone.EndpointProfile{Name: "public-cloud", Zone: zone.Open, BaseURL: "https://api.openai.example/v1"}

	delCodex := &r10StageBlockingDelegate{
		name:          "codex",
		family:        "openai-gpt",
		execStarted:   make(chan string, 8),
		verifyStarted: make(chan string, 8),
	}
	delClaude := &r10StageBlockingDelegate{
		name:          "claude",
		family:        "anthropic-claude",
		execStarted:   make(chan string, 8),
		verifyStarted: make(chan string, 8),
	}
	delGemini := &r10StageBlockingDelegate{
		name:          "magi",
		family:        "google-gemini",
		execStarted:   make(chan string, 8),
		verifyStarted: make(chan string, 8),
	}
	cells := &r10MockCellProvider{root: t.TempDir()}
	runners := &r10PassRunner{}
	dels := map[string]port.DelegateAdapter{
		"codex":  delCodex,
		"claude": delClaude,
		"magi":   delGemini,
	}

	// svcOwner represents the long-running execution owner (e.g. nerv-web or nerv case run);
	// svcCLI represents a separate CLI invocation (`nerv case steer`) sharing only the stateDir ledger!
	svcOwner := app.NewService(st, declass.New()).
		WithEndpoints([]zone.EndpointProfile{secEP, openEP}).
		WithExecutionEngine(cells, runners, dels)
	svcCLI := app.NewService(st, declass.New()).
		WithEndpoints([]zone.EndpointProfile{secEP, openEP})

	if err := svcOwner.ProvisionSeat(ctx, archetype.Seat{
		SeatID: "sec-dev", ArchetypeID: archetype.BackendDev, Zone: zone.Secure,
		EndpointProfile: "local-ollama", Delegate: "codex", AllowedNamespaces: []string{"services/**"},
	}, secEP); err != nil {
		t.Fatal(err)
	}
	if err := svcOwner.ProvisionSeat(ctx, archetype.Seat{
		SeatID: "open-scout", ArchetypeID: archetype.MarketResearcher, Zone: zone.Open,
		EndpointProfile: "public-cloud", Delegate: "codex", AllowedNamespaces: []string{"market/**"},
	}, openEP); err != nil {
		t.Fatal(err)
	}

	srv, err := web.NewServer(svcOwner, st, web.Config{SessionToken: "mgr-tok", OpenToken: "open-tok"})
	if err != nil {
		t.Fatal(err)
	}

	// -------------------------------------------------------------------------
	// 1. P1 #1: Cross-Service / CLI interrupt signals owning Service AND waits for confirmed stop!
	// -------------------------------------------------------------------------
	if _, err := svcOwner.OpenCase(ctx, "CASE-R10-XPROC", "교차 프로세스 중단 검증", zone.Secure, 45, 2.0); err != nil {
		t.Fatal(err)
	}
	invErrCh := make(chan error, 1)
	go func() {
		_, iErr := svcOwner.InvestigateCase(ctx, app.InvestigateRequest{
			CaseID: "CASE-R10-XPROC", SeatID: "sec-dev", Question: "교차 서비스 중단 대상 조사",
		})
		invErrCh <- iErr
	}()
	xprocRunID := <-delCodex.execStarted

	// Sibling svcCLI sees the live active run + request + streaming output persisted by svcOwner:
	cliVisibleRuns := svcCLI.ListActiveRuns(zone.Secure)
	if len(cliVisibleRuns) != 1 || cliVisibleRuns[0].RunID != xprocRunID || !strings.Contains(cliVisibleRuns[0].LatestOutput, "교차 프로세스 조사 출력 중") {
		t.Fatalf("expected sibling Service to observe active run %s with live output, got %+v", xprocRunID, cliVisibleRuns)
	}

	if _, err := svcCLI.SetCaseArchived(ctx, "CASE-R10-XPROC", true); err == nil {
		t.Fatal("archived running case")
	}
	steerRes, err := svcCLI.SteerCase(ctx, app.SteerCaseRequest{
		CaseID: "CASE-R10-XPROC", Action: "interrupt",
	})
	if err != nil {
		t.Fatalf("svcCLI.SteerCase failed: %v", err)
	}
	if steerRes.InterruptedCount != 1 || steerRes.ResultingState != caseflow.Coordinating {
		t.Fatalf("expected cross-service SteerCase to interrupt 1 run and move to coordinating, got %+v", steerRes)
	}
	for _, archive := range []bool{true, false} {
		meta, err := svcOwner.SetCaseArchived(ctx, "CASE-R10-XPROC", archive)
		if err != nil || meta.Archived != archive {
			t.Fatalf("archive interrupted case (%v): %+v, %v", archive, meta, err)
		}
	}
	// Immediately upon svcCLI.SteerCase returning, svcOwner MUST have 0 remaining active runs!
	if rem := svcOwner.ListActiveRuns(zone.Secure); len(rem) != 0 {
		t.Fatalf("expected 0 active runs on svcOwner immediately after confirmed SteerCase return, got %+v", rem)
	}
	if invErr := <-invErrCh; !errors.Is(invErr, app.ErrManagerInterrupted) {
		t.Fatalf("expected svcOwner.InvestigateCase to exit with ErrManagerInterrupted, got %v", invErr)
	}

	// -------------------------------------------------------------------------
	// 2. P1 #2 & P1 #4: Whole-ExecutePact cancellation during Verifier AND during fan_out=2,
	//    plus zero secure CaseID/run_id leakage on /api/agents?zone=open for an open task inside a secure Case!
	// -------------------------------------------------------------------------
	if _, err := svcOwner.OpenCase(ctx, "CASE-R10-PIPE", "전체 파이프라인 중단 및 가시성 검증", zone.Secure, 60, 5.0); err != nil {
		t.Fatal(err)
	}

	// (2a) First verify P1 #4: running an `open` task inside `secure` CASE-R10-PIPE never leaks CASE-R10-PIPE to `open` viewers!
	pOpenTaskInSecure := pact.Pact{
		SchemaVersion: 1, PactID: "PACT-R10-VIS", Revision: 1, CaseID: "CASE-R10-PIPE", Zone: zone.Secure,
		OutcomeForecast: pact.OutcomeForecast{
			Baseline: map[string]any{"ok": 0}, Target: map[string]any{"ok": 1},
			BlastRadius: []string{"docs/scout.md"}, Compatibility: "backward_compatible", Rollback: "instant_git_revert",
		},
		Tasks: []pact.Task{{
			TaskID: "t_open_scout", Seat: "open-scout", TaskClass: pact.TaskResearch,
			Mode: pact.ModeCellExecute, Zone: zone.Open, Delegate: "codex",
			NonGoals:   []string{"비공개 코드 접근 금지"},
			Handoff:    pact.HandoffSpec{AnswerAs: "공개 문서 요약", SoThat: "비공개 케이스 참고"},
			Budget:     pact.Budget{MaxMinutes: 10, MaxTokens: 2000},
			VerifyCmds: []pact.VerifyCmd{{RunnerID: "go-test", Cwd: "."}},
		}},
	}
	if _, _, err := svcOwner.SubmitCasePact(ctx, "CASE-R10-PIPE", pOpenTaskInSecure, "dec_ratify_vis"); err != nil {
		t.Fatal(err)
	}
	if err := svcOwner.ResolveDecision(ctx, "CASE-R10-PIPE", "dec_ratify_vis", "approve_pact"); err != nil {
		t.Fatal(err)
	}
	visDigest, err := svcOwner.RatifyCasePact(ctx, "CASE-R10-PIPE", "mgr", "dec_ratify_vis", &pOpenTaskInSecure)
	if err != nil {
		t.Fatal(err)
	}

	delCodex.mu.Lock()
	delCodex.blockExecute = true
	delCodex.mu.Unlock()

	pipeVisDone := make(chan error, 1)
	go func() {
		_, pErr := svcOwner.ExecutePact(ctx, pOpenTaskInSecure, visDigest, app.ExecuteOptions{
			TargetBranch: "main", DefaultVerifier: "claude",
		})
		pipeVisDone <- pErr
	}()
	<-delCodex.execStarted

	// Query GET /api/agents?zone=open as open viewer while secure CASE-R10-PIPE is running open task `t_open_scout`:
	rOpenAgents, _ := http.NewRequest(http.MethodGet, "http://127.0.0.1:8570/api/agents?zone=open", nil)
	rOpenAgents.Header.Set("X-Nerv-Token", "open-tok")
	wOpenAgents := httptest.NewRecorder()
	srv.ServeHTTP(wOpenAgents, rOpenAgents)
	if strings.Contains(wOpenAgents.Body.String(), "CASE-R10-PIPE") {
		t.Fatalf("GET /api/agents?zone=open leaked secure CaseID CASE-R10-PIPE:\n%s", wOpenAgents.Body.String())
	}
	if openRuns := svcOwner.ListActiveRuns(zone.Open); len(openRuns) != 0 {
		t.Fatalf("ListActiveRuns(zone.Open) leaked secure-case active run: %+v", openRuns)
	}
	// Also record delegate status with ActiveCaseID="CASE-R10-PIPE" in zone.Open and confirm open viewer never sees it:
	_ = svcOwner.RecordDelegateStatus(ctx, telemetry.DelegateStatus{
		Delegate: "codex", Zone: zone.Open, State: telemetry.StateHealthy, ActiveCaseID: "CASE-R10-PIPE", ActiveTaskID: "t_open_scout",
	})
	wOpenAgents2 := httptest.NewRecorder()
	rOpenAgents2, _ := http.NewRequest(http.MethodGet, "http://127.0.0.1:8570/api/agents?zone=open", nil)
	rOpenAgents2.Header.Set("X-Nerv-Token", "open-tok")
	srv.ServeHTTP(wOpenAgents2, rOpenAgents2)
	if strings.Contains(wOpenAgents2.Body.String(), "CASE-R10-PIPE") || strings.Contains(wOpenAgents2.Body.String(), "t_open_scout") {
		t.Fatalf("GET /api/agents?zone=open leaked secure ActiveCaseID/ActiveTaskID on DelegateStatus:\n%s", wOpenAgents2.Body.String())
	}

	if _, err := svcOwner.SteerCase(ctx, app.SteerCaseRequest{CaseID: "CASE-R10-PIPE", Action: "interrupt"}); err != nil {
		t.Fatal(err)
	}
	if err := <-pipeVisDone; !errors.Is(err, app.ErrManagerInterrupted) {
		t.Fatalf("expected ErrManagerInterrupted interrupting open task in secure case, got %v", err)
	}
	delCodex.mu.Lock()
	delCodex.blockExecute = false
	delCodex.mu.Unlock()

	// (2b) P1 #2: Interrupt mid-Verify (`delClaude.Verify` blocks) cancels ExecutePact, leaves `main` unadvanced, and creates zero failover decisions!
	pVerifyBlock := pact.Pact{
		SchemaVersion: 1, PactID: "PACT-R10-VER", Revision: 2, CaseID: "CASE-R10-PIPE", Zone: zone.Secure,
		OutcomeForecast: pact.OutcomeForecast{
			Baseline: map[string]any{"ok": 0}, Target: map[string]any{"ok": 1},
			BlastRadius: []string{"services/orders/api.go"}, Compatibility: "backward_compatible", Rollback: "instant_git_revert",
		},
		Tasks: []pact.Task{{
			TaskID: "t_sec_ver", Seat: "sec-dev", TaskClass: pact.TaskPatchSmall,
			Mode: pact.ModeCellExecute, Zone: zone.Secure, Delegate: "codex",
			NonGoals:   []string{"DB 스키마 변경 금지"},
			Handoff:    pact.HandoffSpec{AnswerAs: "구현 완료", SoThat: "검증 단계 중단 확인"},
			Budget:     pact.Budget{MaxMinutes: 10, MaxTokens: 2000},
			VerifyCmds: []pact.VerifyCmd{{RunnerID: "go-test", Cwd: "."}},
		}},
	}
	if _, _, err := svcOwner.SubmitCasePact(ctx, "CASE-R10-PIPE", pVerifyBlock, "dec_ratify_ver"); err != nil {
		t.Fatal(err)
	}
	if err := svcOwner.ResolveDecision(ctx, "CASE-R10-PIPE", "dec_ratify_ver", "approve_pact"); err != nil {
		t.Fatal(err)
	}
	verDigest, err := svcOwner.RatifyCasePact(ctx, "CASE-R10-PIPE", "mgr", "dec_ratify_ver", &pVerifyBlock)
	if err != nil {
		t.Fatal(err)
	}

	delClaude.mu.Lock()
	delClaude.blockVerify = true
	delClaude.mu.Unlock()

	pipeVerDone := make(chan error, 1)
	go func() {
		_, pErr := svcOwner.ExecutePact(ctx, pVerifyBlock, verDigest, app.ExecuteOptions{
			TargetBranch: "main", DefaultVerifier: "claude",
		})
		pipeVerDone <- pErr
	}()
	verRunID := <-delClaude.verifyStarted

	// Cross-process svcCLI interrupts while ExecutePact is inside Verifier!
	verSteerRes, err := svcCLI.SteerCase(ctx, app.SteerCaseRequest{CaseID: "CASE-R10-PIPE", Action: "interrupt"})
	if err != nil {
		t.Fatalf("SteerCase during Verify failed: %v", err)
	}
	if verSteerRes.InterruptedCount != 1 {
		t.Fatalf("expected InterruptedCount=1 during Verify (%s), got %+v", verRunID, verSteerRes)
	}
	if err := <-pipeVerDone; !errors.Is(err, app.ErrManagerInterrupted) {
		t.Fatalf("expected ExecutePact interrupted during Verify to return ErrManagerInterrupted, got %v", err)
	}
	cells.mu.Lock()
	advCount := len(cells.advancedBranches)
	cells.mu.Unlock()
	if advCount != 0 {
		t.Fatalf("expected 0 branch advances after Verify interrupt, got %v", cells.advancedBranches)
	}
	delClaude.mu.Lock()
	delClaude.blockVerify = false
	delClaude.mu.Unlock()

	// (2c) P1 #2: Interrupt mid-`fan_out=2` cancels all candidates immediately without escalating failover!
	pFanOut := pact.Pact{
		SchemaVersion: 1, PactID: "PACT-R10-FAN", Revision: 3, CaseID: "CASE-R10-PIPE", Zone: zone.Secure,
		OutcomeForecast: pact.OutcomeForecast{
			Baseline: map[string]any{"latency_ms": 50}, Target: map[string]any{"latency_ms": 12},
			BlastRadius: []string{"services/orders/cache.go"}, Compatibility: "backward_compatible", Rollback: "instant_git_revert",
		},
		Tasks: []pact.Task{{
			TaskID: "t_fan", Seat: "sec-dev", TaskClass: pact.TaskPatchSmall,
			Mode: pact.ModeCellExecute, Zone: zone.Secure, Delegate: "codex",
			FanOut: 2, WinnerMetric: "runner@latency_ms:min",
			NonGoals:   []string{"외부 의존성 추가 금지"},
			Handoff:    pact.HandoffSpec{AnswerAs: "병렬 후보 최적화", SoThat: "fan_out 중단 검증"},
			Budget:     pact.Budget{MaxMinutes: 10, MaxTokens: 2000},
			VerifyCmds: []pact.VerifyCmd{{RunnerID: "go-test", Cwd: "."}},
		}},
	}
	if _, _, err := svcOwner.SubmitCasePact(ctx, "CASE-R10-PIPE", pFanOut, "dec_ratify_fan"); err != nil {
		t.Fatal(err)
	}
	if err := svcOwner.ResolveDecision(ctx, "CASE-R10-PIPE", "dec_ratify_fan", "approve_pact"); err != nil {
		t.Fatal(err)
	}
	fanDigest, err := svcOwner.RatifyCasePact(ctx, "CASE-R10-PIPE", "mgr", "dec_ratify_fan", &pFanOut)
	if err != nil {
		t.Fatal(err)
	}

	delCodex.mu.Lock()
	delCodex.blockExecute = true
	delCodex.mu.Unlock()
	delClaude.mu.Lock()
	delClaude.blockExecute = true
	delClaude.mu.Unlock()

	pipeFanDone := make(chan error, 1)
	go func() {
		_, pErr := svcOwner.ExecutePact(ctx, pFanOut, fanDigest, app.ExecuteOptions{
			TargetBranch: "main", DefaultVerifier: "magi", AutoRotateVerifier: true,
		})
		pipeFanDone <- pErr
	}()
	<-delCodex.execStarted
	<-delClaude.execStarted

	fanSteerRes, err := svcCLI.SteerCase(ctx, app.SteerCaseRequest{CaseID: "CASE-R10-PIPE", Action: "interrupt"})
	if err != nil {
		t.Fatalf("SteerCase during fan_out=2 failed: %v", err)
	}
	if fanSteerRes.InterruptedCount < 2 {
		t.Fatalf("expected InterruptedCount >= 2 during fan_out=2, got %+v", fanSteerRes)
	}
	if err := <-pipeFanDone; !errors.Is(err, app.ErrManagerInterrupted) {
		t.Fatalf("expected ExecutePact interrupted during fan_out=2 to return ErrManagerInterrupted, got %v", err)
	}
	cPipeAfter, err := svcOwner.LoadCase(ctx, "CASE-R10-PIPE")
	if err != nil {
		t.Fatal(err)
	}
	for id, dec := range cPipeAfter.Decisions {
		if !dec.Resolved {
			t.Fatalf("expected zero unresolved failover/retry decisions after interrupts, found %s (%s)", id, dec.Kind)
		}
	}
	delCodex.mu.Lock()
	delCodex.blockExecute = false
	delCodex.mu.Unlock()
	delClaude.mu.Lock()
	delClaude.blockExecute = false
	delClaude.mu.Unlock()

	// -------------------------------------------------------------------------
	// 3. P1 #3: `SteerCase` MUST NOT overwrite `blocked_on_decision` (`budget_tripped` / `pact_ratify`)
	//    with `coordinating`, and `InvestigateCase` MUST stay blocked until resolved!
	// -------------------------------------------------------------------------
	if _, err := svcOwner.OpenCase(ctx, "CASE-R10-BLOCKED", "예산 초과 승인 대기 보존", zone.Secure, 30, 1.0); err != nil {
		t.Fatal(err)
	}
	decBytes, _ := json.Marshal(caseflow.DecisionItem{
		DecisionID:   "dec_budget_r10",
		CaseID:       "CASE-R10-BLOCKED",
		Kind:         caseflow.KindBudgetTripped,
		BlockingCase: true,
		Headline:     "예산 한도 도달",
		Options:      []caseflow.DecisionOption{{OptionID: "extend_budget", Label: "증액"}},
	})
	mvBlockBytes, _ := json.Marshal(map[string]any{"from": "investigating", "to": "blocked_on_decision", "reason": "budget tripped"})
	if _, err := st.AppendCase(ctx, "CASE-R10-BLOCKED",
		ledger.Event{Type: ledger.DecisionRequested, CaseID: "CASE-R10-BLOCKED", Zone: zone.Secure, Data: decBytes},
		ledger.Event{Type: ledger.HillMoved, CaseID: "CASE-R10-BLOCKED", Zone: zone.Secure, Data: mvBlockBytes},
	); err != nil {
		t.Fatal(err)
	}

	blockedSteerRes, err := svcOwner.SteerCase(ctx, app.SteerCaseRequest{
		CaseID: "CASE-R10-BLOCKED", Action: "interrupt_and_steer", Directive: "증액 승인 전까지 조사 금지",
	})
	if err != nil {
		t.Fatal(err)
	}
	if blockedSteerRes.ResultingState != caseflow.BlockedOnDecision {
		t.Fatalf("expected SteerCase on blocked_on_decision case to preserve blocked_on_decision, got %s", blockedSteerRes.ResultingState)
	}
	cStillBlocked, _ := svcOwner.LoadCase(ctx, "CASE-R10-BLOCKED")
	if cStillBlocked.State != caseflow.BlockedOnDecision {
		t.Fatalf("expected CASE-R10-BLOCKED state to remain blocked_on_decision, got %s", cStillBlocked.State)
	}
	if _, err := svcOwner.InvestigateCase(ctx, app.InvestigateRequest{
		CaseID: "CASE-R10-BLOCKED", SeatID: "sec-dev", Question: "승인 전 우회 조사 시도",
	}); err == nil {
		t.Fatal("expected InvestigateCase to reject case with unresolved blocking decision")
	}

	// Bonus A: pre-upgrade open Hub release markdown containing secure Case ID is scrubbed on GET /api/hub?zone=open!
	if err := st.Publish(ctx, port.ArtifactRecord{
		ArtifactURI: "releases/REL-LEGACY-OPEN", Version: 1, OriginZone: zone.Open,
		Title: "구버전 릴리즈 노트", SHA256: strings.Repeat("a", 64), SourceCaseID: "CASE-R10-PIPE",
		Content: "| ISS-1 | 공개 이슈 | CASE-R10-PIPE |\n",
	}); err != nil {
		t.Fatal(err)
	}
	rOpenHub, _ := http.NewRequest(http.MethodGet, "http://127.0.0.1:8570/api/hub?zone=open", nil)
	rOpenHub.Header.Set("X-Nerv-Token", "open-tok")
	wOpenHub := httptest.NewRecorder()
	srv.ServeHTTP(wOpenHub, rOpenHub)
	if strings.Contains(wOpenHub.Body.String(), "CASE-R10-PIPE") {
		t.Fatalf("GET /api/hub?zone=open leaked pre-upgrade secure CaseID in release markdown:\n%s", wOpenHub.Body.String())
	}

	// -------------------------------------------------------------------------
	// 4. P2 #5: Cross-Service concurrent `AssignIssuesToCase` preserves 100% of `cross-zone-issue-cases.json`
	//    via OS flock without clobbering, and corrupt file returns an error instead of silently resetting!
	// -------------------------------------------------------------------------
	const totalConcurrentIssues = 16
	for i := 0; i < totalConcurrentIssues; i++ {
		id := fmt.Sprintf("ISS-FLOCK-%02d", i)
		if err := svcOwner.OpenIssue(ctx, delivery.Issue{
			IssueID: id, Title: id, Kind: "bug", Severity: delivery.SeverityMedium, Status: delivery.IssueOpen, Zone: zone.Open,
		}); err != nil {
			t.Fatal(err)
		}
	}
	var flockWG sync.WaitGroup
	flockErrs := make(chan error, totalConcurrentIssues)
	for i := 0; i < totalConcurrentIssues; i++ {
		flockWG.Add(1)
		go func(idx int) {
			defer flockWG.Done()
			id := fmt.Sprintf("ISS-FLOCK-%02d", idx)
			targetSvc := svcOwner
			if idx%2 == 1 {
				targetSvc = svcCLI
			}
			if _, aErr := targetSvc.AssignIssuesToCase(ctx, []string{id}, "CASE-R10-PIPE"); aErr != nil {
				flockErrs <- aErr
			}
		}(i)
	}
	flockWG.Wait()
	close(flockErrs)
	for fErr := range flockErrs {
		t.Fatalf("concurrent cross-service AssignIssuesToCase failed: %v", fErr)
	}
	secIssuesAfter, err := svcOwner.ListIssues(ctx, zone.Secure)
	if err != nil {
		t.Fatal(err)
	}
	for i := 0; i < totalConcurrentIssues; i++ {
		id := fmt.Sprintf("ISS-FLOCK-%02d", i)
		if secIssuesAfter[id].ActiveCaseID != "CASE-R10-PIPE" {
			t.Fatalf("expected %s to retain secure cross-zone binding to CASE-R10-PIPE, got %q", id, secIssuesAfter[id].ActiveCaseID)
		}
	}

	// Corrupt `cross-zone-issue-cases.json` MUST return an error on both read and write instead of silently wiping bindings!
	if err := svcOwner.OpenIssue(ctx, delivery.Issue{
		IssueID: "ISS-FLOCK-CORRUPT", Title: "파손 감지", Kind: "bug", Severity: delivery.SeverityLow, Status: delivery.IssueOpen, Zone: zone.Open,
	}); err != nil {
		t.Fatal(err)
	}
	bindingPath := filepath.Join(stateDir, "ledger", "secure", "cross-zone-issue-cases.json")
	if err := os.WriteFile(bindingPath, []byte("{corrupt-json"), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := svcOwner.ListIssues(ctx, zone.Secure); err == nil {
		t.Fatal("expected ListIssues(zone.Secure) to return error on corrupt cross-zone-issue-cases.json")
	}
	if _, err := svcCLI.AssignIssuesToCase(ctx, []string{"ISS-FLOCK-CORRUPT"}, "CASE-R10-PIPE"); err == nil {
		t.Fatal("expected AssignIssuesToCase to fail closed instead of overwriting corrupt cross-zone-issue-cases.json")
	}
}

type countingLedgerStore struct {
	*jsonl.Store
	mu            sync.Mutex
	readCaseCalls int
}

func (c *countingLedgerStore) ReadCase(ctx context.Context, caseID string, afterSeq int64) ([]ledger.Event, error) {
	c.mu.Lock()
	c.readCaseCalls++
	c.mu.Unlock()
	return c.Store.ReadCase(ctx, caseID, afterSeq)
}

func (c *countingLedgerStore) ReadCaseDelta(ctx context.Context, caseID string, cursor port.LedgerCursor) ([]ledger.Event, port.LedgerCursor, error) {
	c.mu.Lock()
	c.readCaseCalls++
	c.mu.Unlock()
	return c.Store.ReadCaseDelta(ctx, caseID, cursor)
}

func (c *countingLedgerStore) resetReadCaseCount() {
	c.mu.Lock()
	c.readCaseCalls = 0
	c.mu.Unlock()
}

func (c *countingLedgerStore) getReadCaseCount() int {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.readCaseCalls
}

func TestCaseAndAgentViewsSingleReadPerCaseAndAtomicRunIDHandoff(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	stateDir := t.TempDir()
	rawStore, err := jsonl.New(stateDir)
	if err != nil {
		t.Fatal(err)
	}
	counted := &countingLedgerStore{Store: rawStore}

	secEP := zone.EndpointProfile{Name: "local-ollama", Zone: zone.Secure, BaseURL: "http://127.0.0.1:11434/v1", ApprovedForSecure: true}
	openEP := zone.EndpointProfile{Name: "public-cloud", Zone: zone.Open, BaseURL: "https://api.openai.example/v1"}
	del := &r10StageBlockingDelegate{
		name:          "codex",
		family:        "openai-gpt",
		execStarted:   make(chan string, 4),
		verifyStarted: make(chan string, 4),
	}
	svc := app.NewService(counted, declass.New()).
		WithEndpoints([]zone.EndpointProfile{secEP, openEP}).
		WithExecutionEngine(&r10MockCellProvider{root: t.TempDir()}, &r10PassRunner{}, map[string]port.DelegateAdapter{"codex": del})

	if err := svc.ProvisionSeat(ctx, archetype.Seat{
		SeatID: "sec-dev", ArchetypeID: archetype.BackendDev, Zone: zone.Secure,
		EndpointProfile: "local-ollama", Delegate: "codex", AllowedNamespaces: []string{"services/**"},
	}, secEP); err != nil {
		t.Fatal(err)
	}
	if err := svc.ProvisionSeat(ctx, archetype.Seat{
		SeatID: "open-scout", ArchetypeID: archetype.MarketResearcher, Zone: zone.Open,
		EndpointProfile: "public-cloud", Delegate: "codex", AllowedNamespaces: []string{"market/**"},
	}, openEP); err != nil {
		t.Fatal(err)
	}

	// Seed 2 secure cases + 2 open cases = 4 cases total:
	for _, cid := range []string{"CASE-CNT-SEC-1", "CASE-CNT-SEC-2"} {
		if _, err := svc.OpenCase(ctx, cid, cid+" 목표", zone.Secure, 45, 2.0); err != nil {
			t.Fatal(err)
		}
		_, _ = svc.SteerCase(ctx, app.SteerCaseRequest{CaseID: cid, Action: "nudge", Directive: "중복 조회 제거 검증"})
	}
	for _, cid := range []string{"CASE-CNT-OPEN-1", "CASE-CNT-OPEN-2"} {
		if _, err := svc.OpenCase(ctx, cid, cid+" 공개 목표", zone.Open, 30, 1.0); err != nil {
			t.Fatal(err)
		}
	}

	srv, err := web.NewServer(svc, counted, web.Config{SessionToken: "mgr-tok", OpenToken: "open-tok"})
	if err != nil {
		t.Fatal(err)
	}
	doGET := func(path, tok string) string {
		req, _ := http.NewRequest(http.MethodGet, "http://127.0.0.1:8570"+path, nil)
		req.Header.Set("X-Nerv-Token", tok)
		w := httptest.NewRecorder()
		srv.ServeHTTP(w, req)
		if w.Code != http.StatusOK {
			t.Fatalf("GET %s returned %d: %s", path, w.Code, w.Body.String())
		}
		return w.Body.String()
	}

	// 1. Verify EVERY `/api/cases` and `/api/agents` query (both secure and open) reads each Case ledger AT MOST ONCE (4 cases -> 4 ReadCase calls)!
	for _, tc := range []struct {
		path string
		tok  string
	}{
		{"/api/cases?zone=secure", "mgr-tok"},
		{"/api/cases?zone=open", "open-tok"},
		{"/api/agents?zone=secure", "mgr-tok"},
		{"/api/agents?zone=open", "open-tok"},
	} {
		counted.resetReadCaseCount()
		_ = doGET(tc.path, tc.tok)
		if got := counted.getReadCaseCount(); got != 4 {
			t.Fatalf("%s made %d ReadCase calls for 4 cases (want exact single-pass 4)", tc.path, got)
		}
	}

	// 2. Verify atomic `run_id` handoff across `active_runs -> recent_outputs`:
	//    - Start a live run on CASE-CNT-SEC-1,
	//    - Simulate the overlap window where `RecordCaseAgentOutput` has already persisted the same `run_id` BEFORE `finishRun` removes it,
	//    - Assert `run_id` appears in `active_runs` and is NOT duplicated in `recent_outputs` on either `/api/cases` or `/api/agents`,
	//    - Then finish the active run and assert `run_id` immediately appears in `recent_outputs` with zero disappearance gap!
	invDone := make(chan error, 1)
	go func() {
		_, iErr := svc.InvestigateCase(ctx, app.InvestigateRequest{
			CaseID: "CASE-CNT-SEC-1", SeatID: "sec-dev", Question: "전환 경계 무결성 점검",
		})
		invDone <- iErr
	}()
	liveRunID := <-del.execStarted

	// Persist a completed output record with the EXACT SAME `liveRunID` while `liveRunID` is STILL active!
	if err := svc.RecordCaseAgentOutput(zone.Secure, app.CaseAgentOutputEntry{
		RunID:          liveRunID,
		CaseID:         "CASE-CNT-SEC-1",
		TaskID:         "uphill_consult",
		SeatID:         "sec-dev",
		Delegate:       "codex",
		Zone:           zone.Secure,
		Mode:           "investigate",
		Status:         "completed",
		RequestSummary: "전환 경계 무결성 점검",
		Excerpt:        "오버랩 구간 완료 기록",
	}); err != nil {
		t.Fatal(err)
	}

	// Steering receipts legitimately reference the run ID while it is active
	// and after it finishes. Count actual turn records in each view.
	assertHandoff := func(wantActive int) {
		t.Helper()
		type runRef struct {
			RunID string `json:"run_id"`
		}
		type caseView struct {
			Active []runRef `json:"active_runs"`
			Recent []runRef `json:"recent_outputs"`
		}
		var cases struct {
			Cases []caseView `json:"cases"`
		}
		if err := json.Unmarshal([]byte(doGET("/api/cases?zone=secure&view=full", "mgr-tok")), &cases); err != nil {
			t.Fatal(err)
		}
		var agents struct {
			Active []runRef          `json:"active_runs"`
			Recent map[string]runRef `json:"recent_outputs"`
		}
		if err := json.Unmarshal([]byte(doGET("/api/agents?zone=secure", "mgr-tok")), &agents); err != nil {
			t.Fatal(err)
		}
		count := func(runs []runRef) int {
			n := 0
			for _, r := range runs {
				if r.RunID == liveRunID {
					n++
				}
			}
			return n
		}
		var caseActive, caseRecent int
		for _, c := range cases.Cases {
			caseActive += count(c.Active)
			caseRecent += count(c.Recent)
		}
		agentActive := count(agents.Active)
		agentRecent := agents.Recent["secure:codex"].RunID == liveRunID
		if caseActive != wantActive || agentActive != wantActive || (caseRecent > 0) != (wantActive == 0) || agentRecent != (wantActive == 0) {
			t.Fatalf("run %s: want active=%d, cases active=%d recent=%d, agents active=%d recent=%t", liveRunID, wantActive, caseActive, caseRecent, agentActive, agentRecent)
		}
	}
	assertHandoff(1)

	// Interrupt to finish the live run cleanly; immediately upon return, `liveRunID` must appear in `recent_outputs` (0 active, >=1 recent)!
	if _, err := svc.SteerCase(ctx, app.SteerCaseRequest{CaseID: "CASE-CNT-SEC-1", Action: "interrupt"}); err != nil {
		t.Fatal(err)
	}
	<-invDone

	assertHandoff(0)
}

func TestReviewRound11_LiveStreamOutputClosedCaseCASExternalSandboxVerifierHistoryAndSubpathGateway(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	stateDir := t.TempDir()
	st, err := jsonl.New(stateDir)
	if err != nil {
		t.Fatal(err)
	}

	secEP := zone.EndpointProfile{Name: "local-ollama", Zone: zone.Secure, BaseURL: "http://127.0.0.1:11434/v1", ApprovedForSecure: true}
	openEP := zone.EndpointProfile{Name: "public-cloud", Zone: zone.Open, BaseURL: "https://api.openai.example/v1"}

	delCodex := &r10StageBlockingDelegate{
		name:          "codex",
		family:        "openai-gpt",
		execStarted:   make(chan string, 8),
		verifyStarted: make(chan string, 8),
	}
	delClaude := &r10StageBlockingDelegate{
		name:          "claude",
		family:        "anthropic-claude",
		execStarted:   make(chan string, 8),
		verifyStarted: make(chan string, 8),
	}
	cells := &r10MockCellProvider{root: t.TempDir()}
	dels := map[string]port.DelegateAdapter{"codex": delCodex, "claude": delClaude}

	svcWeb := app.NewService(st, declass.New()).
		WithEndpoints([]zone.EndpointProfile{secEP, openEP}).
		WithExecutionEngine(cells, &r10PassRunner{}, dels)
	svcSibling := app.NewService(st, declass.New()).
		WithEndpoints([]zone.EndpointProfile{secEP, openEP}).
		WithExecutionEngine(cells, &r10PassRunner{}, dels)

	if err := svcWeb.ProvisionSeat(ctx, archetype.Seat{
		SeatID: "sec-dev", ArchetypeID: archetype.BackendDev, Zone: zone.Secure,
		EndpointProfile: "local-ollama", Delegate: "codex", AllowedNamespaces: []string{"services/**"},
	}, secEP); err != nil {
		t.Fatal(err)
	}
	if _, err := svcWeb.OpenCase(ctx, "CASE-R11-STREAM", "실시간 에이전트 출력 알림 검증", zone.Secure, 45, 2.0); err != nil {
		t.Fatal(err)
	}

	// -------------------------------------------------------------------------
	// 1. P1 #1: Cross-process live output update emits coalesced `stream.output` over `/api/stream` within <1.2s,
	//    while an `open` WebSocket subscriber receives ZERO frames for `secure` runs!
	// -------------------------------------------------------------------------
	srv, err := web.NewServer(svcWeb, st, web.Config{SessionToken: "mgr-tok", OpenToken: "open-tok"})
	if err != nil {
		t.Fatal(err)
	}
	ts := httptest.NewServer(srv)
	defer ts.Close()

	dialStream := func(tok, z string) *websocket.Conn {
		req, _ := http.NewRequest(http.MethodPost, ts.URL+"/api/stream/ticket?zone="+z, nil)
		req.Header.Set("X-Nerv-Token", tok)
		resp, dErr := http.DefaultClient.Do(req)
		if dErr != nil {
			t.Fatal(dErr)
		}
		defer resp.Body.Close()
		var ticketBody struct {
			Ticket string `json:"ticket"`
		}
		if err := json.NewDecoder(resp.Body).Decode(&ticketBody); err != nil || ticketBody.Ticket == "" {
			t.Fatalf("failed to issue ticket for %s: %v", z, err)
		}
		wsURL := "ws" + strings.TrimPrefix(ts.URL, "http") + "/api/stream?ticket=" + ticketBody.Ticket
		hdr := http.Header{"Origin": []string{ts.URL}}
		conn, _, wErr := websocket.DefaultDialer.Dial(wsURL, hdr)
		if wErr != nil {
			t.Fatalf("websocket dial (%s) failed: %v", z, wErr)
		}
		_ = conn.WriteJSON(map[string]any{"op": "resume", "after": map[string]int64{}})
		_ = conn.SetReadDeadline(time.Now().Add(2 * time.Second))
		var ready map[string]any
		if rErr := conn.ReadJSON(&ready); rErr != nil || ready["type"] != "stream.ready" {
			t.Fatalf("expected stream.ready on %s, got %+v err=%v", z, ready, rErr)
		}
		return conn
	}

	secWS := dialStream("mgr-tok", "secure")
	defer secWS.Close()
	openWS := dialStream("open-tok", "open")
	defer openWS.Close()

	// Start InvestigateCase on `svcSibling` (different Service sharing only `stateDir`, zero ledger writes while streaming!)
	sibDone := make(chan error, 1)
	go func() {
		_, sErr := svcSibling.InvestigateCase(ctx, app.InvestigateRequest{
			CaseID: "CASE-R11-STREAM", SeatID: "sec-dev", Question: "외부 서비스 실시간 스트리밍 확인",
		})
		sibDone <- sErr
	}()
	sibRunID := <-delCodex.execStarted

	// `secWS` MUST receive `stream.output` within 1.2s (default server poll is 500ms)!
	_ = secWS.SetReadDeadline(time.Now().Add(1200 * time.Millisecond))
	gotStreamOutput := false
	for !gotStreamOutput {
		var frame map[string]any
		if rErr := secWS.ReadJSON(&frame); rErr != nil {
			t.Fatalf("expected stream.output frame on secure WebSocket within 1.2s for cross-process run %s, got err=%v", sibRunID, rErr)
		}
		if frame["type"] == "stream.output" && frame["zone"] == "secure" {
			gotStreamOutput = true
		}
	}

	// `openWS` MUST NOT receive any frame for `secure` run output!
	_ = openWS.SetReadDeadline(time.Now().Add(650 * time.Millisecond))
	var leakedOpenFrame map[string]any
	if oErr := openWS.ReadJSON(&leakedOpenFrame); oErr == nil {
		t.Fatalf("open WebSocket leaked frame for secure output activity: %+v", leakedOpenFrame)
	}

	if _, err := svcWeb.SteerCase(ctx, app.SteerCaseRequest{CaseID: "CASE-R11-STREAM", Action: "interrupt"}); err != nil {
		t.Fatal(err)
	}
	<-sibDone

	// -------------------------------------------------------------------------
	// 2. P2 #5 + P1 #2:
	//    (a) Interrupting mid-Verify persists verifier's output & `status="interrupted"` (`mode="verify"`).
	//    (b) Concurrent `SteerCase(interrupt)` while Phase-2 branch advance finishes `Verified -> Closed`
	//        NEVER reopens `closed -> coordinating` (`ResultingState == closed`, `InterruptedCount == 0`)!
	// -------------------------------------------------------------------------
	if _, err := svcWeb.OpenCase(ctx, "CASE-R11-RACE", "중단 및 종결 경합 검증", zone.Secure, 45, 2.0); err != nil {
		t.Fatal(err)
	}
	pRace := pact.Pact{
		SchemaVersion: 1, PactID: "PACT-R11-RACE", Revision: 1, CaseID: "CASE-R11-RACE", Zone: zone.Secure,
		OutcomeForecast: pact.OutcomeForecast{
			Baseline: map[string]any{"ok": 0}, Target: map[string]any{"ok": 1},
			BlastRadius: []string{"services/orders/race.go"}, Compatibility: "backward_compatible", Rollback: "instant_git_revert",
		},
		Tasks: []pact.Task{{
			TaskID: "t_race", Seat: "sec-dev", TaskClass: pact.TaskPatchSmall,
			Mode: pact.ModeCellExecute, Zone: zone.Secure, Delegate: "codex",
			NonGoals:   []string{"스키마 변경 금지"},
			Handoff:    pact.HandoffSpec{AnswerAs: "구현 완료", SoThat: "검증 이력 및 완료 경합 검증"},
			Budget:     pact.Budget{MaxMinutes: 10, MaxTokens: 2000},
			VerifyCmds: []pact.VerifyCmd{{RunnerID: "go-test", Cwd: "."}},
		}},
	}
	if _, _, err := svcWeb.SubmitCasePact(ctx, "CASE-R11-RACE", pRace, "dec_ratify_r11"); err != nil {
		t.Fatal(err)
	}
	if err := svcWeb.ResolveDecision(ctx, "CASE-R11-RACE", "dec_ratify_r11", "approve_pact"); err != nil {
		t.Fatal(err)
	}
	r11Digest, err := svcWeb.RatifyCasePact(ctx, "CASE-R11-RACE", "mgr", "dec_ratify_r11", &pRace)
	if err != nil {
		t.Fatal(err)
	}

	// (2a) Block inside `delClaude.Verify`, interrupt, and verify `ListCaseAgentOutputs` preserves verifier turn!
	delClaude.mu.Lock()
	delClaude.blockVerify = true
	delClaude.mu.Unlock()
	verIntDone := make(chan error, 1)
	go func() {
		_, pErr := svcWeb.ExecutePact(ctx, pRace, r11Digest, app.ExecuteOptions{
			TargetBranch: "main", DefaultVerifier: "claude",
		})
		verIntDone <- pErr
	}()
	interruptedVerRunID := <-delClaude.verifyStarted
	if _, err := svcSibling.SteerCase(ctx, app.SteerCaseRequest{CaseID: "CASE-R11-RACE", Action: "interrupt"}); err != nil {
		t.Fatal(err)
	}
	if err := <-verIntDone; !errors.Is(err, app.ErrManagerInterrupted) {
		t.Fatalf("expected ErrManagerInterrupted, got %v", err)
	}
	delClaude.mu.Lock()
	delClaude.blockVerify = false
	delClaude.mu.Unlock()

	outsAfterVerInt, err := svcWeb.ListCaseAgentOutputs(ctx, "CASE-R11-RACE", zone.Secure)
	if err != nil {
		t.Fatal(err)
	}
	foundInterruptedVerifier := false
	for _, o := range outsAfterVerInt {
		if o.RunID == interruptedVerRunID && o.Mode == "verify" && o.Status == "interrupted" && strings.Contains(o.Excerpt, "검증 관문 심사 로그 스트리밍 중") {
			foundInterruptedVerifier = true
			break
		}
	}
	if !foundInterruptedVerifier {
		t.Fatalf("expected interrupted verifier run %s to be persisted in ListCaseAgentOutputs, got %+v", interruptedVerRunID, outsAfterVerInt)
	}

	// (2b) Now run `ExecutePact` on `CASE-R11-CLOSE-RACE` into Phase-2 `AdvanceBranch`, trigger `SteerCase(interrupt)`
	// while `AdvanceBranch` is finishing `Verified -> Closed`, and verify `CASE-R11-CLOSE-RACE` stays `closed`!
	if _, err := svcWeb.OpenCase(ctx, "CASE-R11-CLOSE-RACE", "완료 직전 중단 경합 검증", zone.Secure, 45, 2.0); err != nil {
		t.Fatal(err)
	}
	pCloseRace := pRace
	pCloseRace.PactID = "PACT-R11-CLOSE-RACE"
	pCloseRace.CaseID = "CASE-R11-CLOSE-RACE"
	if _, _, err := svcWeb.SubmitCasePact(ctx, "CASE-R11-CLOSE-RACE", pCloseRace, "dec_ratify_r11_close"); err != nil {
		t.Fatal(err)
	}
	if err := svcWeb.ResolveDecision(ctx, "CASE-R11-CLOSE-RACE", "dec_ratify_r11_close", "approve_pact"); err != nil {
		t.Fatal(err)
	}
	r11CloseDigest, err := svcWeb.RatifyCasePact(ctx, "CASE-R11-CLOSE-RACE", "mgr", "dec_ratify_r11_close", &pCloseRace)
	if err != nil {
		t.Fatal(err)
	}

	enteredAdvance := make(chan struct{})
	releaseAdvance := make(chan struct{})
	cells.mu.Lock()
	cells.onAdvanceBranch = func() {
		close(enteredAdvance)
		<-releaseAdvance
	}
	cells.mu.Unlock()

	execCloseDone := make(chan error, 1)
	go func() {
		_, pErr := svcWeb.ExecutePact(ctx, pCloseRace, r11CloseDigest, app.ExecuteOptions{
			TargetBranch: "main", DefaultVerifier: "claude",
		})
		execCloseDone <- pErr
	}()
	<-enteredAdvance

	steerRaceCh := make(chan app.SteerCaseResult, 1)
	steerErrCh := make(chan error, 1)
	go func() {
		sr, sErr := svcSibling.SteerCase(ctx, app.SteerCaseRequest{
			CaseID: "CASE-R11-CLOSE-RACE", Action: "interrupt",
		})
		if sErr != nil {
			steerErrCh <- sErr
			return
		}
		steerRaceCh <- sr
	}()
	// Give `SteerCase` 60ms to register `targetsByID` and enter the active-run confirmation wait loop, then let `AdvanceBranch` finish closing the Case!
	time.Sleep(60 * time.Millisecond)
	close(releaseAdvance)

	if pErr := <-execCloseDone; pErr != nil {
		t.Fatalf("expected Phase-2 ExecutePact to finish cleanly, got %v", pErr)
	}
	select {
	case sErr := <-steerErrCh:
		t.Fatalf("unexpected SteerCase error when racing with Case completion: %v", sErr)
	case sr := <-steerRaceCh:
		if sr.ResultingState != caseflow.Closed || sr.InterruptedCount != 0 {
			t.Fatalf("expected racing SteerCase to report completed state=closed and InterruptedCount=0, got %+v", sr)
		}
	}
	finalRaceCase, err := svcWeb.LoadCase(ctx, "CASE-R11-CLOSE-RACE")
	if err != nil {
		t.Fatal(err)
	}
	if finalRaceCase.State != caseflow.Closed {
		t.Fatalf("CRITICAL REGRESSION: racing SteerCase reopened closed case into %q!", finalRaceCase.State)
	}
	outsAfterClose, err := svcWeb.ListCaseAgentOutputs(ctx, "CASE-R11-CLOSE-RACE", zone.Secure)
	if err != nil {
		t.Fatal(err)
	}
	foundCompletedVerifier := false
	for _, o := range outsAfterClose {
		if o.Mode == "verify" && o.Status == "completed" {
			foundCompletedVerifier = true
			break
		}
	}
	if !foundCompletedVerifier {
		t.Fatalf("expected completed verifier turn to be recorded in ListCaseAgentOutputs, got %+v", outsAfterClose)
	}
	cells.mu.Lock()
	cells.onAdvanceBranch = nil
	cells.mu.Unlock()

	// -------------------------------------------------------------------------
	// 3. P1 #3: External `StateRoot` (outside RepoRoot & $HOME) blocks `open` delegates from reading
	//    `<state>/active-runs` and `<state>/case-outputs/secure` at OS sandbox level!
	// -------------------------------------------------------------------------
	extState, err := os.MkdirTemp("", "nerv-r11-ext-state-*")
	if err != nil {
		t.Fatal(err)
	}
	defer os.RemoveAll(extState)
	extWork, err := os.MkdirTemp("", "nerv-r11-open-work-*")
	if err != nil {
		t.Fatal(err)
	}
	defer os.RemoveAll(extWork)
	deniedList := delegate.EffectiveDeniedReadPaths(extWork, zone.Open, extState, t.TempDir(), nil, nil)
	realExtState, _ := filepath.EvalSymlinks(extState)
	if realExtState == "" {
		realExtState = extState
	}
	wantDenied := []string{
		filepath.Join(realExtState, "active-runs"),
		filepath.Join(realExtState, "case-outputs", "secure"),
		filepath.Join(realExtState, "case-steering", "secure"),
		filepath.Join(realExtState, "seat-inquiries", "secure"),
	}
	for _, wd := range wantDenied {
		found := false
		for _, got := range deniedList {
			if got == wd {
				found = true
				break
			}
		}
		if !found {
			t.Fatalf("EffectiveDeniedReadPaths(zone.Open) missing %q; got %v", wd, deniedList)
		}
	}
	if _, sbErr := exec.LookPath("sandbox-exec"); sbErr == nil {
		activeSecret := filepath.Join(realExtState, "active-runs", "sec-run.json")
		outSecret := filepath.Join(realExtState, "case-outputs", "secure", "CASE-SEC.jsonl")
		_ = os.MkdirAll(filepath.Dir(activeSecret), 0o700)
		_ = os.MkdirAll(filepath.Dir(outSecret), 0o700)
		_ = os.WriteFile(activeSecret, []byte(`{"secret":"ACTIVE_RUN"}`), 0o600)
		_ = os.WriteFile(outSecret, []byte(`{"secret":"CASE_OUT"}`), 0o600)

		probeBin := filepath.Join(t.TempDir(), "probe-r11-sandbox.sh")
		probeBody := "#!/bin/sh\n" +
			"if cat \"" + activeSecret + "\" >/dev/null 2>&1; then echo LEAKED_ACTIVE_RUNS; exit 1; fi\n" +
			"if cat \"" + outSecret + "\" >/dev/null 2>&1; then echo LEAKED_CASE_OUTPUTS; exit 1; fi\n" +
			"echo '{\"passed\":true,\"summary\":\"SANDBOX_R11_OK\",\"citations\":[\"https://example.com/r11\"]}'\n"
		if err := os.WriteFile(probeBin, []byte(probeBody), 0o700); err != nil {
			t.Fatal(err)
		}
		openDel := delegate.NewCLIDelegate(delegate.Config{
			Harness:        "agy",
			BinaryOverride: probeBin,
			Zone:           zone.Open,
			RepoRoot:       t.TempDir(),
			StateRoot:      extState,
		})
		vOut, vErr := openDel.Verify(ctx, port.VerifyRequest{
			RunID: "r11-sb-probe", VerifyCellPath: extWork, Zone: zone.Open, Prompt: "verify isolation",
		})
		if vErr != nil || vOut.Verdict == nil || vOut.Verdict.Summary != "SANDBOX_R11_OK" {
			t.Fatalf("expected OS sandbox to block reading active-runs & case-outputs/secure, got out=%+v err=%v", vOut, vErr)
		}
	}

	// -------------------------------------------------------------------------
	// 4. Multi-Instance Subpath Routing (`BasePath` + `ProxyRoutes`) & AllowedHosts HTTPS Origin:
	// -------------------------------------------------------------------------
	stB, err := jsonl.New(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	svcB := app.NewService(stB, declass.New())
	srvB, err := web.NewServer(svcB, stB, web.Config{
		SessionToken: "tok-b",
		OpenToken:    "open-b",
		BasePath:     "/other",
		AllowedHosts: []string{"nerv.example.com"},
		StaticRoot:   t.TempDir(),
	})
	if err != nil {
		t.Fatal(err)
	}
	tsB := httptest.NewServer(srvB)
	defer tsB.Close()

	srvA, err := web.NewServer(svcWeb, st, web.Config{
		SessionToken: "tok-a",
		OpenToken:    "open-a",
		BasePath:     "/magi",
		AllowedHosts: []string{"nerv.example.com"},
		ProxyRoutes:  map[string]string{"/other": tsB.URL},
		StaticRoot:   t.TempDir(),
	})
	if err != nil {
		t.Fatal(err)
	}
	tsA := httptest.NewServer(srvA)
	defer tsA.Close()

	// Root `/` on front server redirects to `/magi/`:
	noFollow := &http.Client{CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
	rootResp, err := noFollow.Get(tsA.URL + "/")
	if err != nil {
		t.Fatal(err)
	}
	_ = rootResp.Body.Close()
	if rootResp.StatusCode != http.StatusFound || rootResp.Header.Get("Location") != "/magi/" {
		t.Fatalf("expected GET / to redirect to /magi/, got %d loc=%q", rootResp.StatusCode, rootResp.Header.Get("Location"))
	}

	// `/magi/` serves HTML tagged with `data-nerv-base="/magi"`, and `/other/` proxies to `srvB` with `data-nerv-base="/other"`:
	for _, tc := range []struct {
		urlPath string
		wantTag string
		tok     string
	}{
		{"/magi/", `data-nerv-base="/magi"`, "tok-a"},
		{"/other/", `data-nerv-base="/other"`, "tok-b"},
	} {
		hResp, hErr := http.Get(tsA.URL + tc.urlPath)
		if hErr != nil {
			t.Fatal(hErr)
		}
		rawHTML, _ := io.ReadAll(hResp.Body)
		_ = hResp.Body.Close()
		if hResp.StatusCode != http.StatusOK || !strings.Contains(string(rawHTML), tc.wantTag) {
			t.Fatalf("GET %s expected 200 containing %s, got %d:\n%s", tc.urlPath, tc.wantTag, hResp.StatusCode, string(rawHTML))
		}
		mReq, _ := http.NewRequest(http.MethodGet, tsA.URL+tc.urlPath+"api/menus?zone=secure", nil)
		mReq.Header.Set("X-Nerv-Token", tc.tok)
		mResp, mErr := http.DefaultClient.Do(mReq)
		if mErr != nil || mResp.StatusCode != http.StatusOK {
			t.Fatalf("GET %sapi/menus failed: resp=%v err=%v", tc.urlPath, mResp, mErr)
		}
		_ = mResp.Body.Close()
	}

	// WebSocket `/other/api/stream` tunnels cleanly through `srvA`'s subpath proxy to `srvB` AND accepts allowlisted `https://nerv.example.com` Origin!
	tkReq, _ := http.NewRequest(http.MethodPost, tsA.URL+"/other/api/stream/ticket?zone=secure", nil)
	tkReq.Header.Set("X-Nerv-Token", "tok-b")
	tkReq.Header.Set("Origin", "https://nerv.example.com")
	tkResp, err := http.DefaultClient.Do(tkReq)
	if err != nil || tkResp.StatusCode != http.StatusOK {
		t.Fatalf("POST /other/api/stream/ticket with allowlisted HTTPS Origin failed: resp=%v err=%v", tkResp, err)
	}
	var bTicket struct {
		Ticket string `json:"ticket"`
	}
	_ = json.NewDecoder(tkResp.Body).Decode(&bTicket)
	_ = tkResp.Body.Close()

	proxiedWSURL := "ws" + strings.TrimPrefix(tsA.URL, "http") + "/other/api/stream?ticket=" + bTicket.Ticket
	proxiedWS, _, err := websocket.DefaultDialer.Dial(proxiedWSURL, http.Header{"Origin": []string{"https://nerv.example.com"}})
	if err != nil {
		t.Fatalf("proxied WebSocket /other/api/stream dial failed: %v", err)
	}
	defer proxiedWS.Close()
	_ = proxiedWS.WriteJSON(map[string]any{"op": "resume", "after": map[string]int64{}})
	_ = proxiedWS.SetReadDeadline(time.Now().Add(2 * time.Second))
	var proxiedReady map[string]any
	if err := proxiedWS.ReadJSON(&proxiedReady); err != nil || proxiedReady["type"] != "stream.ready" {
		t.Fatalf("expected stream.ready over proxied /other/api/stream, got %+v err=%v", proxiedReady, err)
	}

	// Untrusted Origin (`https://evil.example.com`) MUST still be rejected with 403!
	badReq, _ := http.NewRequest(http.MethodPost, tsA.URL+"/magi/api/stream/ticket?zone=secure", nil)
	badReq.Header.Set("X-Nerv-Token", "tok-a")
	badReq.Header.Set("Origin", "https://evil.example.com")
	badResp, err := http.DefaultClient.Do(badReq)
	if err != nil || badResp.StatusCode != http.StatusForbidden {
		t.Fatalf("expected 403 for untrusted HTTPS Origin, got resp=%v err=%v", badResp, err)
	}
	_ = badResp.Body.Close()
}

type magiSecretAndFanOutDelegate struct {
	name         string
	family       string
	interruptErr error
	blockConsult chan string
}

func (d *magiSecretAndFanOutDelegate) Name() string        { return d.name }
func (d *magiSecretAndFanOutDelegate) ModelFamily() string { return d.family }
func (d *magiSecretAndFanOutDelegate) Probe(_ context.Context) (port.ProbeResult, error) {
	return port.ProbeResult{Delegate: d.name, ModelFamily: d.family, Healthy: true}, nil
}
func (d *magiSecretAndFanOutDelegate) Consult(ctx context.Context, req port.ConsultRequest) (port.RunOutput, error) {
	if d.blockConsult != nil {
		d.blockConsult <- req.RunID
		<-ctx.Done()
		return port.RunOutput{}, ctx.Err()
	}
	if req.OnOutput != nil {
		// Split a GitHub token across two separate chunks + include env secret & custom AuthEnv value!
		req.OnOutput("streaming chunk1 ghp_123456")
		req.OnOutput("7890abcdefghijklmnop and CUSTOM_API_KEY=my_raw_secret_val\n")
	}
	return port.RunOutput{
		Text:        `{"note":"auth=super_secret_ep_tok_999999 and Bearer tok_abcdefghijklmnop"}`,
		ModelFamily: d.family,
		TokensUsed:  10,
		DurationMS:  10,
	}, nil
}
func (d *magiSecretAndFanOutDelegate) Execute(_ context.Context, req port.ExecuteRequest) (port.RunOutput, error) {
	if len(req.Task.LocalOutputs) > 0 {
		outFile := filepath.Join(req.CellPath, filepath.FromSlash(req.Task.LocalOutputs[0]))
		_ = os.MkdirAll(filepath.Dir(outFile), 0o700)
		_ = os.WriteFile(outFile, []byte(`{"latency_ms":9}`), 0o600)
	}
	return port.RunOutput{
		Text:        "done",
		ModelFamily: d.family,
		TokensUsed:  40,
		DurationMS:  45000, // 45s -> rounds up to 1 minute per candidate!
	}, nil
}
func (d *magiSecretAndFanOutDelegate) Verify(_ context.Context, _ port.VerifyRequest) (port.RunOutput, error) {
	return port.RunOutput{
		Text:        "verified",
		ModelFamily: d.family,
		TokensUsed:  15,
		DurationMS:  50,
		Verdict:     &port.VerifyVerdict{Passed: true, Summary: "TAINTED_VERDICT_MARKER"},
	}, nil
}
func (d *magiSecretAndFanOutDelegate) Interrupt(_ context.Context, _ string) error {
	return d.interruptErr
}

func TestMagiReview_SecretRedactionBoundedInterruptFailClosedVisibilityFanOutAndSeatScan(t *testing.T) {
	// 1. Fail-closed EffectiveItemVisibility for unexpected zone values:
	if got := zone.EffectiveItemVisibility(zone.Open, zone.Zone("unexpected")); got != zone.Secure {
		t.Fatalf("EffectiveItemVisibility(open, unexpected) = %q, want secure (fail-closed)", got)
	}
	if zone.CanReaderSeeCaseItem(zone.Open, zone.Open, zone.Zone("unexpected")) {
		t.Fatal("CanReaderSeeCaseItem must reject unexpected item zone for open reader")
	}

	// 2. Secret redaction across AuthEnv, split chunks, runOut.Text, stderr, and request_prompt:
	t.Setenv("TEST_MAGI_EP_AUTH", "super_secret_ep_tok_999999")
	ctx := context.Background()
	stateDir := t.TempDir()
	st, err := jsonl.New(stateDir)
	if err != nil {
		t.Fatal(err)
	}
	secEP := zone.EndpointProfile{
		Name: "local-ollama", Zone: zone.Secure, BaseURL: "http://127.0.0.1:11434/v1",
		ApprovedForSecure: true, AuthEnv: "TEST_MAGI_EP_AUTH",
	}
	openEP := zone.EndpointProfile{Name: "public-cloud", Zone: zone.Open, BaseURL: "https://api.openai.example/v1"}

	delCodex := &magiSecretAndFanOutDelegate{name: "codex", family: "openai-gpt"}
	delClaude := &magiSecretAndFanOutDelegate{name: "claude", family: "anthropic-claude"}
	delGemini := &magiSecretAndFanOutDelegate{name: "magi", family: "google-gemini"}
	cells := &r10MockCellProvider{root: t.TempDir()}

	svc := app.NewService(st, declass.New()).
		WithEndpoints([]zone.EndpointProfile{secEP, openEP}).
		WithExecutionEngine(cells, &r10PassRunner{}, map[string]port.DelegateAdapter{
			"codex": delCodex, "claude": delClaude, "magi": delGemini,
		})

	if err := svc.ProvisionSeat(ctx, archetype.Seat{
		SeatID: "sec-dev", ArchetypeID: archetype.BackendDev, Zone: zone.Secure,
		EndpointProfile: "local-ollama", Delegate: "codex", AllowedNamespaces: []string{"services/**"},
	}, secEP); err != nil {
		t.Fatal(err)
	}
	if err := svc.ProvisionSeat(ctx, archetype.Seat{
		SeatID: "open-scout", ArchetypeID: archetype.MarketResearcher, Zone: zone.Open,
		EndpointProfile: "public-cloud", Delegate: "codex", AllowedNamespaces: []string{"market/**"},
	}, openEP); err != nil {
		t.Fatal(err)
	}

	if _, err := svc.OpenCase(ctx, "CASE-MAGI-REDACT", "비밀 마스킹 검증", zone.Open, 30, 1.0); err != nil {
		t.Fatal(err)
	}
	if _, err := svc.InvestigateCase(ctx, app.InvestigateRequest{
		CaseID: "CASE-MAGI-REDACT", SeatID: "open-scout",
		Question: "Check key sk-proj-1234567890abcdefghij and super_secret_ep_tok_999999",
	}); err != nil {
		t.Fatal(err)
	}
	outs, err := svc.ListCaseAgentOutputs(ctx, "CASE-MAGI-REDACT", zone.Open)
	if err != nil || len(outs) == 0 {
		t.Fatalf("expected persisted case output, got len=%d err=%v", len(outs), err)
	}
	blob, _ := json.Marshal(outs)
	for _, leak := range []string{"ghp_1234567890abcdefghijklmnop", "my_raw_secret_val", "super_secret_ep_tok_999999", "tok_abcdefghijklmnop", "sk-proj-1234567890abcdefghij"} {
		if strings.Contains(string(blob), leak) {
			t.Fatalf("persisted CaseAgentOutputEntry leaked unredacted secret %q:\n%s", leak, string(blob))
		}
	}

	// 3. `case-outputs/*.jsonl` bounded compaction (80 large writes -> <= 32 entries on disk):
	for i := 0; i < 80; i++ {
		if err := svc.RecordCaseAgentOutput(zone.Open, app.CaseAgentOutputEntry{
			RunID:          fmt.Sprintf("bulk-run-%d", i),
			CaseID:         "CASE-MAGI-REDACT",
			SeatID:         "open-scout",
			Delegate:       "codex",
			Zone:           zone.Open,
			Mode:           "investigate",
			Status:         "completed",
			RequestSummary: "대량 로그 상한 테스트",
			Excerpt:        strings.Repeat("x", 1200) + fmt.Sprintf(" #%d", i),
		}); err != nil {
			t.Fatal(err)
		}
	}
	outPath := filepath.Join(stateDir, "case-outputs", "open", "CASE-MAGI-REDACT.jsonl")
	rawOutBytes, err := os.ReadFile(outPath)
	if err != nil {
		t.Fatal(err)
	}
	lineCount := len(strings.Split(strings.TrimSpace(string(rawOutBytes)), "\n"))
	if lineCount > 32 || len(rawOutBytes) > 64*1024 {
		t.Fatalf("expected case-outputs JSONL to compact to <=32 lines and <=64KB, got lines=%d bytes=%d", lineCount, len(rawOutBytes))
	}

	// 4. CLIDelegate `cmd.WaitDelay` + bounded `Interrupt` when a child detaches pgid and holds stdout open,
	//    plus CLIDelegate stderr secret redaction:
	orphanScript := filepath.Join(t.TempDir(), "orphan-holder.sh")
	orphanBody := "#!/bin/sh\n" +
		"python3 -c 'import os,time; os.setsid() if hasattr(os,\"setsid\") else None; time.sleep(15)' &\n" +
		"echo \"stderr secret sk-live-9876543210abcdefghij\" >&2\n" +
		"sleep 15\n"
	if err := os.WriteFile(orphanScript, []byte(orphanBody), 0o700); err != nil {
		t.Fatal(err)
	}
	cliDel := delegate.NewCLIDelegate(delegate.Config{
		Harness:          "agy",
		BinaryOverride:   orphanScript,
		Zone:             zone.Secure,
		Endpoint:         secEP,
		DisableOSSandbox: true,
		InterruptGrace:   150 * time.Millisecond,
	})
	cliDone := make(chan error, 1)
	go func() {
		_, cErr := cliDel.Consult(ctx, port.ConsultRequest{
			RunID: "orphan-run-1", Workdir: t.TempDir(), Zone: zone.Secure, Prompt: "hold stdout", Endpoint: &secEP,
		})
		cliDone <- cErr
	}()
	time.Sleep(150 * time.Millisecond)
	intStart := time.Now()
	intErr := cliDel.Interrupt(ctx, "orphan-run-1")
	intElapsed := time.Since(intStart)
	if intElapsed > 5*time.Second {
		t.Fatalf("CLIDelegate.Interrupt hung for %s (want bounded <=5s); err=%v", intElapsed, intErr)
	}
	select {
	case <-cliDone:
	case <-time.After(4 * time.Second):
		t.Fatal("cmd.Wait() hung despite cmd.WaitDelay when orphan grandchild held stdout")
	}

	// Also verify CLIDelegate stderr error strings scrub secrets before returning:
	errScript := filepath.Join(t.TempDir(), "stderr-secret.sh")
	if err := os.WriteFile(errScript, []byte("#!/bin/sh\necho 'fatal: sk-live-9876543210abcdefghij and super_secret_ep_tok_999999' >&2\nexit 1\n"), 0o700); err != nil {
		t.Fatal(err)
	}
	errDel := delegate.NewCLIDelegate(delegate.Config{
		Harness: "agy", BinaryOverride: errScript, Zone: zone.Secure, Endpoint: secEP, DisableOSSandbox: true,
	})
	_, subErr := errDel.Consult(ctx, port.ConsultRequest{
		RunID: "stderr-redact-1", Workdir: t.TempDir(), Zone: zone.Secure, Prompt: "fail", Endpoint: &secEP,
	})
	if subErr == nil || strings.Contains(subErr.Error(), "sk-live-9876543210abcdefghij") || strings.Contains(subErr.Error(), "super_secret_ep_tok_999999") {
		t.Fatalf("expected stderr error to scrub secret tokens, got %v", subErr)
	}

	// Verify SteerCase propagates delegate.Interrupt error (`ErrInterruptUnconfirmed`) instead of discarding `_ =`:
	stuckDel := &magiSecretAndFanOutDelegate{
		name:         "codex",
		family:       "openai-gpt",
		interruptErr: delegate.ErrDelegateInterruptTimeout,
		blockConsult: make(chan string, 2),
	}
	svcStuck := app.NewService(st, declass.New()).
		WithEndpoints([]zone.EndpointProfile{secEP, openEP}).
		WithExecutionEngine(cells, &r10PassRunner{}, map[string]port.DelegateAdapter{"codex": stuckDel})
	if _, err := svcStuck.OpenCase(ctx, "CASE-MAGI-STUCK", "중단 미확인 반환 검증", zone.Secure, 30, 1.0); err != nil {
		t.Fatal(err)
	}
	stuckDone := make(chan error, 1)
	go func() {
		_, sErr := svcStuck.InvestigateCase(ctx, app.InvestigateRequest{
			CaseID: "CASE-MAGI-STUCK", SeatID: "sec-dev", Question: "중단 타임아웃 전파",
		})
		stuckDone <- sErr
	}()
	<-stuckDel.blockConsult
	_, steerStuckErr := svcStuck.SteerCase(ctx, app.SteerCaseRequest{CaseID: "CASE-MAGI-STUCK", Action: "interrupt"})
	<-stuckDone
	if !errors.Is(steerStuckErr, app.ErrInterruptUnconfirmed) {
		t.Fatalf("expected SteerCase to return ErrInterruptUnconfirmed when delegate.Interrupt times out, got %v", steerStuckErr)
	}

	// 5. Fan-out Appetite budget sums ALL candidates (`2 * 1 min = 2 min` > `MaxMinutes: 1` -> fails budget!)
	//    AND fan-out local input upstream taint marks winner dossier note tainted (`TAINTED_VERDICT_MARKER` omitted):
	if _, err := svc.OpenCase(ctx, "CASE-MAGI-FANBUDGET", "병렬 후보 예산 합산 검증", zone.Secure, 1, 5.0); err != nil {
		t.Fatal(err)
	}
	pFanBudget := pact.Pact{
		SchemaVersion: 1, PactID: "PACT-MAGI-FANB", Revision: 1, CaseID: "CASE-MAGI-FANBUDGET", Zone: zone.Secure,
		OutcomeForecast: pact.OutcomeForecast{
			Baseline: map[string]any{"latency_ms": 50}, Target: map[string]any{"latency_ms": 9},
			BlastRadius: []string{"services/orders/fan.go"}, Compatibility: "backward_compatible", Rollback: "instant_git_revert",
		},
		Tasks: []pact.Task{{
			TaskID: "t_fan_budget", Seat: "sec-dev", TaskClass: pact.TaskPatchSmall,
			Mode: pact.ModeCellExecute, Zone: zone.Secure, Delegate: "codex",
			FanOut: 2, WinnerMetric: "runner@latency_ms:min",
			NonGoals:   []string{"외부 패키지 금지"},
			Handoff:    pact.HandoffSpec{AnswerAs: "최적화", SoThat: "예산 합산 확인"},
			Budget:     pact.Budget{MaxMinutes: 10, MaxTokens: 2000},
			VerifyCmds: []pact.VerifyCmd{{RunnerID: "go-test", Cwd: "."}},
		}},
	}
	if _, _, err := svc.SubmitCasePact(ctx, "CASE-MAGI-FANBUDGET", pFanBudget, "dec_fanb"); err != nil {
		t.Fatal(err)
	}
	if err := svc.ResolveDecision(ctx, "CASE-MAGI-FANBUDGET", "dec_fanb", "approve_pact"); err != nil {
		t.Fatal(err)
	}
	fanBDigest, err := svc.RatifyCasePact(ctx, "CASE-MAGI-FANBUDGET", "mgr", "dec_fanb", &pFanBudget)
	if err != nil {
		t.Fatal(err)
	}
	_, fanBErr := svc.ExecutePact(ctx, pFanBudget, fanBDigest, app.ExecuteOptions{
		TargetBranch: "main", DefaultVerifier: "magi",
	})
	if fanBErr == nil || !strings.Contains(fanBErr.Error(), "exceeded appetite budget (2/1 minutes)") {
		t.Fatalf("expected fan_out=2 (2 * 45s = 2 min) to exceed 1-minute Appetite budget, got %v", fanBErr)
	}

	// 6. Direct `open` Seat inquiry outbound declassification scan + `/api/settings` audit rollback:
	cfgPath := filepath.Join(t.TempDir(), "nerv.toml")
	if err := os.WriteFile(cfgPath, []byte("deployment_tier = \"hybrid\"\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	srv, err := web.NewServer(svc, st, web.Config{SessionToken: "mgr-tok", OpenToken: "open-tok", ConfigPath: cfgPath})
	if err != nil {
		t.Fatal(err)
	}

	askReq, _ := http.NewRequest(http.MethodPost, "http://127.0.0.1:8570/api/seats/open-scout/ask",
		bytes.NewBufferString(`{"question":"Please inspect /Users/sayaya/secret.go and sk-live-secret1234567890abcdef"}`))
	askReq.Header.Set("X-Nerv-Token", "mgr-tok")
	askReq.Header.Set("Content-Type", "application/json")
	askW := httptest.NewRecorder()
	srv.ServeHTTP(askW, askReq)
	if askW.Code != http.StatusForbidden {
		t.Fatalf("expected 403 Forbidden when sending internal path/secret to open Seat via /api/seats/ask, got %d: %s", askW.Code, askW.Body.String())
	}

	// Block `ledger/secure/global.jsonl.lock` as a directory so `RecordRuntimeConfigChange` fails, and verify `nerv.toml` rolls back!
	lockPath := filepath.Join(stateDir, "ledger", "secure", "global.jsonl.lock")
	_ = os.Remove(lockPath)
	if err := os.Mkdir(lockPath, 0o700); err != nil {
		t.Fatal(err)
	}
	defer os.RemoveAll(lockPath)

	setReq, _ := http.NewRequest(http.MethodPost, "http://127.0.0.1:8570/api/settings",
		bytes.NewBufferString(`{"deployment_tier":"hybrid","scheduler":{"enabled":true,"sync_interval":"5m"}}`))
	setReq.Header.Set("X-Nerv-Token", "mgr-tok")
	setReq.Header.Set("Content-Type", "application/json")
	setW := httptest.NewRecorder()
	srv.ServeHTTP(setW, setReq)
	if setW.Code != http.StatusInternalServerError {
		t.Fatalf("expected 500 when settings audit append fails, got %d: %s", setW.Code, setW.Body.String())
	}
	restoredCfg, _ := os.ReadFile(cfgPath)
	if strings.Contains(string(restoredCfg), "enabled = true") {
		t.Fatalf("expected nerv.toml to roll back when settings audit write fails, got:\n%s", string(restoredCfg))
	}
}

func TestMenusCaseBadgeExcludesArchivedCases(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	st, err := jsonl.New(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	svc := app.NewService(st, declass.New())
	srv, err := web.NewServer(svc, st, web.Config{SessionToken: "mgr-tok", OpenToken: "open-tok"})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := svc.OpenCase(ctx, "CASE-ACTIVE-1", "진행 중 케이스", zone.Secure, 30, 1.0); err != nil {
		t.Fatal(err)
	}
	if _, err := svc.OpenCase(ctx, "CASE-DONE-1", "종결 완료 케이스", zone.Secure, 30, 1.0); err != nil {
		t.Fatal(err)
	}
	_, _ = st.AppendCase(ctx, "CASE-DONE-1", ledger.Event{
		Type: ledger.HillMoved, CaseID: "CASE-DONE-1", Zone: zone.Secure,
		Data: json.RawMessage(`{"from":"investigating","to":"closed"}`),
	})

	readCasesBadge := func() int {
		t.Helper()
		req, _ := http.NewRequest(http.MethodGet, "http://127.0.0.1:8570/api/menus?zone=secure", nil)
		req.Header.Set("X-Nerv-Token", "mgr-tok")
		w := httptest.NewRecorder()
		srv.ServeHTTP(w, req)
		if w.Code != http.StatusOK {
			t.Fatalf("GET /api/menus status=%d body=%s", w.Code, w.Body.String())
		}
		var resp struct {
			Menus []web.MenuEntry `json:"menus"`
		}
		if err := json.Unmarshal(w.Body.Bytes(), &resp); err != nil {
			t.Fatal(err)
		}
		for _, m := range resp.Menus {
			if m.ID == "cases" {
				return m.Badge
			}
		}
		t.Fatal("cases menu missing")
		return -1
	}

	readMatrixCaseIDs := func(endpoint string) []string {
		t.Helper()
		req, _ := http.NewRequest(http.MethodGet, "http://127.0.0.1:8570"+endpoint+"?zone=secure&view=full", nil)
		req.Header.Set("X-Nerv-Token", "mgr-tok")
		w := httptest.NewRecorder()
		srv.ServeHTTP(w, req)
		if w.Code != http.StatusOK {
			t.Fatalf("GET %s status=%d body=%s", endpoint, w.Code, w.Body.String())
		}
		var resp struct {
			SquadMatrix struct {
				Squads []struct {
					CaseID string `json:"case_id"`
				} `json:"squads"`
			} `json:"squad_matrix"`
		}
		if err := json.Unmarshal(w.Body.Bytes(), &resp); err != nil {
			t.Fatal(err)
		}
		out := make([]string, 0, len(resp.SquadMatrix.Squads))
		for _, sq := range resp.SquadMatrix.Squads {
			out = append(out, sq.CaseID)
		}
		return out
	}

	if got := readCasesBadge(); got != 2 {
		t.Fatalf("expected initial cases badge = 2, got %d", got)
	}
	if ids := readMatrixCaseIDs("/api/cases"); len(ids) != 2 {
		t.Fatalf("expected 2 cases in /api/cases squad_matrix before archive, got %v", ids)
	}
	if ids := readMatrixCaseIDs("/api/agents"); len(ids) != 2 {
		t.Fatalf("expected 2 cases in /api/agents squad_matrix before archive, got %v", ids)
	}

	archReq, _ := http.NewRequest(http.MethodPost, "http://127.0.0.1:8570/api/cases/CASE-DONE-1/archive", bytes.NewBufferString(`{"archived":true}`))
	archReq.Header.Set("X-Nerv-Token", "mgr-tok")
	archReq.Header.Set("Origin", "http://127.0.0.1:8570")
	archReq.Header.Set("Content-Type", "application/json")
	archW := httptest.NewRecorder()
	srv.ServeHTTP(archW, archReq)
	if archW.Code != http.StatusOK {
		t.Fatalf("archive status=%d body=%s", archW.Code, archW.Body.String())
	}
	if got := readCasesBadge(); got != 1 {
		t.Fatalf("expected cases badge = 1 after archiving CASE-DONE-1, got %d", got)
	}
	if ids := readMatrixCaseIDs("/api/cases"); len(ids) != 1 || ids[0] != "CASE-ACTIVE-1" {
		t.Fatalf("expected /api/cases squad_matrix to exclude archived CASE-DONE-1, got %v", ids)
	}
	if ids := readMatrixCaseIDs("/api/agents"); len(ids) != 1 || ids[0] != "CASE-ACTIVE-1" {
		t.Fatalf("expected /api/agents squad_matrix to exclude archived CASE-DONE-1, got %v", ids)
	}

	unarchReq, _ := http.NewRequest(http.MethodPost, "http://127.0.0.1:8570/api/cases/CASE-DONE-1/archive", bytes.NewBufferString(`{"archived":false}`))
	unarchReq.Header.Set("X-Nerv-Token", "mgr-tok")
	unarchReq.Header.Set("Origin", "http://127.0.0.1:8570")
	unarchReq.Header.Set("Content-Type", "application/json")
	unarchW := httptest.NewRecorder()
	srv.ServeHTTP(unarchW, unarchReq)
	if unarchW.Code != http.StatusOK {
		t.Fatalf("unarchive status=%d body=%s", unarchW.Code, unarchW.Body.String())
	}
	if got := readCasesBadge(); got != 2 {
		t.Fatalf("expected cases badge = 2 after unarchiving CASE-DONE-1, got %d", got)
	}
	if ids := readMatrixCaseIDs("/api/cases"); len(ids) != 2 {
		t.Fatalf("expected 2 cases in /api/cases squad_matrix after unarchive, got %v", ids)
	}
	if ids := readMatrixCaseIDs("/api/agents"); len(ids) != 2 {
		t.Fatalf("expected 2 cases in /api/agents squad_matrix after unarchive, got %v", ids)
	}
}

func TestAsyncSolveRecordsDispatchFailure(t *testing.T) {
	t.Parallel()
	st, err := jsonl.New(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	svc := app.NewService(st, declass.New()).WithExecutionEngine(&blockingSteerCellProvider{root: t.TempDir()}, nil, map[string]port.DelegateAdapter{"codex": &blockingSteerDelegate{}})
	c, err := svc.OpenCase(context.Background(), "CASE-ASYNC", "Inspect report", zone.Secure, 15, 1)
	if err != nil {
		t.Fatal(err)
	}
	srv, err := web.NewServer(svc, st, web.Config{SessionToken: "test-token"})
	if err != nil {
		t.Fatal(err)
	}
	defer srv.Close()
	req := httptest.NewRequest(http.MethodPost, "http://127.0.0.1/api/cases/CASE-ASYNC/solve", strings.NewReader(`{"seat_id":"missing-seat"}`))
	req.Header.Set("X-Nerv-Token", "test-token")
	req.Header.Set("Origin", "http://127.0.0.1")
	req.Header.Set("Content-Type", "application/json")
	w := httptest.NewRecorder()
	srv.ServeHTTP(w, req)
	var receipt map[string]any
	if err := json.Unmarshal(w.Body.Bytes(), &receipt); err != nil || w.Code != 202 || receipt["status"] != "accepted" || receipt["request_id"] == "" || receipt["resulting_hill_state"] != nil {
		t.Fatalf("receipt %d: %s", w.Code, w.Body.String())
	}
	for deadline := time.Now().Add(3 * time.Second); time.Now().Before(deadline); {
		for _, out := range svc.CaseAgentOutputsForLoaded(c, zone.Secure, nil) {
			if out.RunID == receipt["request_id"] && out.Status == "failed" && out.SeatID == "missing-seat" && strings.Contains(out.Excerpt, "no compatible seat") {
				return
			}
		}
		time.Sleep(10 * time.Millisecond)
	}
	t.Fatal("missing failure record for accepted request")
}

type nudgedSolveDelegate struct {
	blockingSteerDelegate
	turn func(port.ExecuteRequest)
}

func (d *nudgedSolveDelegate) Execute(_ context.Context, req port.ExecuteRequest) (port.RunOutput, error) {
	d.turn(req)
	return port.RunOutput{Text: "done"}, nil
}

func TestNudgeDuringAutonomousExecutionGetsAnotherTurn(t *testing.T) {
	t.Parallel()
	ctx := t.Context()
	st, err := jsonl.New(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	del := &nudgedSolveDelegate{}
	ep := zone.EndpointProfile{Name: "local", Zone: zone.Secure, BaseURL: "http://127.0.0.1:11434/v1", ApprovedForSecure: true}
	svc := app.NewService(st, declass.New()).WithEndpoints([]zone.EndpointProfile{ep}).
		WithExecutionEngine(&blockingSteerCellProvider{root: t.TempDir()}, nil, map[string]port.DelegateAdapter{"codex": del})
	if err := svc.ProvisionSeat(ctx, archetype.Seat{SeatID: "dev", Zone: zone.Secure, ArchetypeID: archetype.BackendDev, Delegate: "codex", EndpointProfile: ep.Name, AllowedNamespaces: []string{"services/**"}}, ep); err != nil {
		t.Fatal(err)
	}
	c, err := svc.OpenCase(ctx, "CASE-NUDGE", "inspect layout", zone.Secure, 30, 2)
	if err != nil {
		t.Fatal(err)
	}
	srv, err := web.NewServer(svc, st, web.Config{SessionToken: "manager"})
	if err != nil {
		t.Fatal(err)
	}
	defer srv.Close()
	post := func(req port.ExecuteRequest, session string, want int) app.SteerCaseResult {
		t.Helper()
		body, err := json.Marshal(map[string]string{"run_id": req.RunID, "seat_id": "dev", "session_id": session, "action": "nudge", "directive": "check narrow screens"})
		if err != nil {
			t.Fatal(err)
		}
		r := httptest.NewRequest("POST", "https://localhost/api/cases/"+c.ID+"/steer?zone=secure", strings.NewReader(string(body)))
		r.Header.Set("X-Nerv-Token", "manager")
		r.Header.Set("Origin", "https://localhost")
		w := httptest.NewRecorder()
		srv.ServeHTTP(w, r)
		if w.Code != want {
			t.Fatalf("steer: %d %s", w.Code, w.Body)
		}
		var result app.SteerCaseResult
		if want == 200 {
			if err := json.Unmarshal(w.Body.Bytes(), &result); err != nil {
				t.Fatal(err)
			}
		}
		return result
	}
	var turns []port.ExecuteRequest
	del.turn = func(req port.ExecuteRequest) {
		turns = append(turns, req)
		if len(turns) == 1 {
			post(req, "wrong-session", 409)
			res := post(req, req.Task.SessionID, 200)
			if res.Entry.AckSource != "queued_directive" || res.InterruptedCount != 0 {
				t.Fatalf("nudge: %+v", res)
			}
		}
	}
	result, err := svc.SolveCaseAutonomously(ctx, app.AutonomousSolveRequest{CaseID: c.ID})
	if err != nil || result.ResultingHillState != caseflow.Verified {
		t.Fatalf("solve: %+v %v", result, err)
	}
	if len(turns) != 2 || !strings.Contains(turns[1].DirectPrompt, "check narrow screens") || turns[0].CellPath != turns[1].CellPath || turns[0].Task.SessionID != turns[1].Task.SessionID {
		t.Fatalf("expected a follow-up in the same checkout; got %d turns", len(turns))
	}
	inquiries, err := svc.ListSeatInquiries(ctx, zone.Secure)
	if err != nil {
		t.Fatal(err)
	}
	applied := 0
	for _, item := range inquiries["dev"] {
		if item.Question == "check narrow screens" && item.SteeringStatus == app.SteeringStatusApplied {
			applied++
		}
	}
	if applied != 1 {
		t.Fatalf("dock history contains %d applied instructions", applied)
	}
}

func TestSaveSettingsPreservesIntegrationsAndEnforcesDigestLock(t *testing.T) {
	t.Parallel()
	stateDir := t.TempDir()
	cfgPath := filepath.Join(stateDir, "nerv.toml")
	initialTOML := `deployment_tier = "hybrid-zones"

[scheduler]
enabled = false
sync_interval = "5m"

[integrations.gh]
provider = "github"
zone = "open"
repo = "acme/payments"
api_base_url = "https://api.github.com"
sync_mode = "envelope_only"
`
	if err := os.WriteFile(cfgPath, []byte(initialTOML), 0o600); err != nil {
		t.Fatal(err)
	}
	st, err := jsonl.New(stateDir)
	if err != nil {
		t.Fatal(err)
	}
	svc := app.NewService(st, declass.New())
	srv, err := web.NewServer(svc, st, web.Config{SessionToken: "mgr-tok", ConfigPath: cfgPath})
	if err != nil {
		t.Fatal(err)
	}

	// 1. GET /api/settings returns config_digest
	getReq, _ := http.NewRequest(http.MethodGet, "http://127.0.0.1:8570/api/settings?zone=secure", nil)
	getReq.Header.Set("X-Nerv-Token", "mgr-tok")
	getW := httptest.NewRecorder()
	srv.ServeHTTP(getW, getReq)
	if getW.Code != http.StatusOK {
		t.Fatalf("GET /api/settings failed: %d %s", getW.Code, getW.Body.String())
	}
	var got struct {
		ConfigDigest string `json:"config_digest"`
	}
	if err := json.Unmarshal(getW.Body.Bytes(), &got); err != nil || got.ConfigDigest == "" {
		t.Fatalf("expected non-empty config_digest, got %q err=%v", got.ConfigDigest, err)
	}

	// 2. Stale base_digest must fail with 409 Conflict without touching [integrations.gh]
	staleReq, _ := http.NewRequest(http.MethodPost, "http://127.0.0.1:8570/api/settings",
		bytes.NewBufferString(`{"base_digest":"stale-digest","deployment_tier":"hybrid-zones","integrations":[]}`))
	staleReq.Header.Set("X-Nerv-Token", "mgr-tok")
	staleReq.Header.Set("Content-Type", "application/json")
	staleW := httptest.NewRecorder()
	srv.ServeHTTP(staleW, staleReq)
	if staleW.Code != http.StatusConflict {
		t.Fatalf("expected 409 Conflict for stale base_digest, got %d: %s", staleW.Code, staleW.Body.String())
	}

	// 3. Partial save without integrations (or empty integrations without allow_clear_integrations) must preserve [integrations.gh]
	saveReq, _ := http.NewRequest(http.MethodPost, "http://127.0.0.1:8570/api/settings",
		bytes.NewBufferString(`{"base_digest":"`+got.ConfigDigest+`","deployment_tier":"hybrid-zones","integrations":[],"scheduler":{"enabled":true,"sync_interval":"5m"}}`))
	saveReq.Header.Set("X-Nerv-Token", "mgr-tok")
	saveReq.Header.Set("Content-Type", "application/json")
	saveW := httptest.NewRecorder()
	srv.ServeHTTP(saveW, saveReq)
	if saveW.Code != http.StatusOK {
		t.Fatalf("POST /api/settings failed: %d %s", saveW.Code, saveW.Body.String())
	}
	afterBytes, _ := os.ReadFile(cfgPath)
	if !strings.Contains(string(afterBytes), "[integrations.gh]") {
		t.Fatalf("expected [integrations.gh] to be preserved when allow_clear_integrations is false, got:\n%s", string(afterBytes))
	}

	// 4. Explicit allow_clear_integrations with fresh digest clears [integrations.gh]
	getW2 := httptest.NewRecorder()
	srv.ServeHTTP(getW2, getReq)
	_ = json.Unmarshal(getW2.Body.Bytes(), &got)
	clearReq, _ := http.NewRequest(http.MethodPost, "http://127.0.0.1:8570/api/settings",
		bytes.NewBufferString(`{"base_digest":"`+got.ConfigDigest+`","allow_clear_integrations":true,"deployment_tier":"hybrid-zones","integrations":[],"scheduler":{"enabled":true,"sync_interval":"5m"}}`))
	clearReq.Header.Set("X-Nerv-Token", "mgr-tok")
	clearReq.Header.Set("Content-Type", "application/json")
	clearW := httptest.NewRecorder()
	srv.ServeHTTP(clearW, clearReq)
	if clearW.Code != http.StatusOK {
		t.Fatalf("POST /api/settings explicit clear failed: %d %s", clearW.Code, clearW.Body.String())
	}
	clearedBytes, _ := os.ReadFile(cfgPath)
	if strings.Contains(string(clearedBytes), "[integrations.gh]") {
		t.Fatalf("expected [integrations.gh] to be removed when allow_clear_integrations=true, got:\n%s", string(clearedBytes))
	}
}

func TestReleasesBadgeExcludesArchivedReleases(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	st, err := jsonl.New(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	svc := app.NewService(st, declass.New()).WithDeploymentTier("hybrid-zones")
	srv, err := web.NewServer(svc, st, web.Config{SessionToken: "mgr-tok", OpenToken: "open-tok"})
	if err != nil {
		t.Fatal(err)
	}
	rel := delivery.Release{
		ReleaseID: "REL-ARCH-BADGE", Version: "v0.8.2", Title: "Archived Testing Release",
		Zone: zone.Secure, State: delivery.ReleaseTesting, TargetRepoID: "repo-1", ReleaseDate: "2026-12-08",
		Deployment: delivery.DeploymentPlan{Environment: delivery.EnvStaging, Strategy: delivery.StrategyRolling, RollbackRef: "HEAD~1"},
	}
	raw, _ := json.Marshal(rel)
	if _, err := st.AppendGlobal(ctx, zone.Secure, ledger.Event{
		Type:  ledger.ReleasePlanned,
		Zone:  zone.Secure,
		Actor: ledger.Actor{Kind: "manager", ID: "local"},
		Data:  raw,
	}); err != nil {
		t.Fatal(err)
	}

	readReleasesBadge := func() int {
		t.Helper()
		req, _ := http.NewRequest(http.MethodGet, "http://127.0.0.1:8570/api/menus?zone=secure", nil)
		req.Header.Set("X-Nerv-Token", "mgr-tok")
		w := httptest.NewRecorder()
		srv.ServeHTTP(w, req)
		if w.Code != http.StatusOK {
			t.Fatalf("GET /api/menus status=%d body=%s", w.Code, w.Body.String())
		}
		var resp struct {
			Menus []web.MenuEntry `json:"menus"`
		}
		if err := json.Unmarshal(w.Body.Bytes(), &resp); err != nil {
			t.Fatal(err)
		}
		for _, m := range resp.Menus {
			if m.ID == "releases" {
				return m.Badge
			}
		}
		t.Fatal("releases menu missing")
		return -1
	}

	if got := readReleasesBadge(); got != 1 {
		t.Fatalf("expected initial releases badge = 1, got %d", got)
	}
	if _, err := svc.SetReleaseArchived(ctx, "REL-ARCH-BADGE", true); err != nil {
		t.Fatalf("SetReleaseArchived(true): %v", err)
	}
	if got := readReleasesBadge(); got != 0 {
		t.Fatalf("expected releases badge = 0 after archiving non-finalized release, got %d", got)
	}
	if _, err := svc.SetReleaseArchived(ctx, "REL-ARCH-BADGE", false); err != nil {
		t.Fatalf("SetReleaseArchived(false): %v", err)
	}
	if got := readReleasesBadge(); got != 1 {
		t.Fatalf("expected releases badge = 1 after unarchiving, got %d", got)
	}
}

func TestActiveReleasesExcludesArchivedAndOtherWorkspaces(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	st, err := jsonl.New(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	svc := app.NewService(st, declass.New()).WithDeploymentTier("hybrid-zones")
	svc.WithWorkspaces(map[string]workspace.Workspace{
		"ws-1": {ID: "ws-1", Name: "Workspace 1"},
		"ws-2": {ID: "ws-2", Name: "Workspace 2"},
	})
	srv, err := web.NewServer(svc, st, web.Config{SessionToken: "mgr-tok", OpenToken: "open-tok"})
	if err != nil {
		t.Fatal(err)
	}

	seedRel := func(id, ver, wsID string) {
		t.Helper()
		rel := delivery.Release{
			ReleaseID: id, Version: ver, Title: id, WorkspaceID: wsID,
			Zone: zone.Secure, State: delivery.ReleaseTesting, TargetRepoID: "repo-1", ReleaseDate: "2026-12-24",
			Deployment: delivery.DeploymentPlan{Environment: delivery.EnvStaging, Strategy: delivery.StrategyRolling, RollbackRef: "HEAD~1"},
		}
		raw, _ := json.Marshal(rel)
		if _, err := st.AppendGlobal(ctx, zone.Secure, ledger.Event{
			Type:  ledger.ReleasePlanned,
			Zone:  zone.Secure,
			Actor: ledger.Actor{Kind: "manager", ID: "local"},
			Data:  raw,
		}); err != nil {
			t.Fatal(err)
		}
	}

	seedRel("REL-WS1-ACTIVE", "v0.10.77", "ws-1")
	seedRel("REL-WS1-ARCHIVED", "v0.8.2", "ws-1")
	seedRel("REL-WS2-OTHER", "v0.10.99", "ws-2")

	if _, err := svc.SetReleaseArchived(ctx, "REL-WS1-ARCHIVED", true); err != nil {
		t.Fatalf("SetReleaseArchived(true): %v", err)
	}

	readActiveRelIDs := func(path, wsHeader string) []string {
		t.Helper()
		req, _ := http.NewRequest(http.MethodGet, "http://127.0.0.1:8570"+path, nil)
		req.Header.Set("X-Nerv-Token", "mgr-tok")
		if wsHeader != "" {
			req.Header.Set("X-Nerv-Workspace", wsHeader)
		}
		w := httptest.NewRecorder()
		srv.ServeHTTP(w, req)
		if w.Code != http.StatusOK {
			t.Fatalf("GET %s (ws=%q) status=%d body=%s", path, wsHeader, w.Code, w.Body.String())
		}
		var resp struct {
			ActiveReleases []struct {
				ReleaseID string `json:"release_id"`
			} `json:"active_releases"`
		}
		if err := json.Unmarshal(w.Body.Bytes(), &resp); err != nil {
			t.Fatal(err)
		}
		ids := make([]string, 0, len(resp.ActiveReleases))
		for _, r := range resp.ActiveReleases {
			ids = append(ids, r.ReleaseID)
		}
		return ids
	}

	for _, ep := range []string{
		"/api/inbox?zone=secure",
		"/api/cases?zone=secure",
	} {
		got := readActiveRelIDs(ep, "ws-1")
		if len(got) != 1 || got[0] != "REL-WS1-ACTIVE" {
			t.Fatalf("%s (ws=ws-1): expected active_releases=[REL-WS1-ACTIVE], got %v", ep, got)
		}
		gotGlobal := readActiveRelIDs(ep, "")
		if len(gotGlobal) != 2 || gotGlobal[0] != "REL-WS1-ACTIVE" || gotGlobal[1] != "REL-WS2-OTHER" {
			t.Fatalf("%s (global): expected archived release excluded [REL-WS1-ACTIVE REL-WS2-OTHER], got %v", ep, gotGlobal)
		}
	}

	// Unarchiving makes REL-WS1-ARCHIVED visible again in both /api/inbox and /api/cases.
	if _, err := svc.SetReleaseArchived(ctx, "REL-WS1-ARCHIVED", false); err != nil {
		t.Fatalf("SetReleaseArchived(false): %v", err)
	}
	for _, ep := range []string{
		"/api/inbox?zone=secure",
		"/api/cases?zone=secure",
	} {
		got := readActiveRelIDs(ep, "ws-1")
		if len(got) != 2 || got[0] != "REL-WS1-ACTIVE" || got[1] != "REL-WS1-ARCHIVED" {
			t.Fatalf("%s after unarchive: expected [REL-WS1-ACTIVE REL-WS1-ARCHIVED], got %v", ep, got)
		}
	}
}
