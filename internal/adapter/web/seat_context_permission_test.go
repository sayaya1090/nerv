package web

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/sayaya1090/nerv/internal/adapter/store/jsonl"
	"github.com/sayaya1090/nerv/internal/app"
	"github.com/sayaya1090/nerv/internal/core/archetype"
	"github.com/sayaya1090/nerv/internal/core/zone"
)

func TestSeatAskDock_InjectsLiveFocusedCasePermissionSnapshot(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	st, err := jsonl.New(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	svc := app.NewService(st, nil)
	ep := zone.EndpointProfile{
		Name:              "local",
		Zone:              zone.Secure,
		Harnesses:         []string{"codex"},
		BaseURL:           "http://127.0.0.1:11434/v1",
		FallbackModel:     "m1",
		ApprovedForSecure: true,
	}
	if err := svc.ProvisionSeat(ctx, archetype.Seat{
		SeatID:            "dock-seat",
		ArchetypeID:       archetype.BackendDev,
		Zone:              zone.Secure,
		Delegate:          "codex",
		EndpointProfile:   "local",
		Model:             "m1",
		AllowedNamespaces: []string{"services/**"},
	}, ep); err != nil {
		t.Fatalf("ProvisionSeat: %v", err)
	}
	c, err := svc.OpenCase(ctx, "CASE-DOCK-SNAP-268", "독 권한 스냅샷 실시간 반영 검증", zone.Secure, 30, 1.0)
	if err != nil {
		t.Fatalf("OpenCase: %v", err)
	}

	srv, err := NewServer(svc, st, Config{SessionToken: "mgr-tok", OpenToken: "open-tok", StaticRoot: t.TempDir()})
	if err != nil {
		t.Fatalf("NewServer: %v", err)
	}
	ask := func() app.SeatInquiry {
		t.Helper()
		body := `{"session_id":"sess-dock-268","question":"현재 권한이 뭐야?","context":{"page":"케이스","path":"/cases/CASE-DOCK-SNAP-268","zone":"secure","focused_id":"CASE-DOCK-SNAP-268","focused_kind":"case","last_change_target":"org/repo#55","last_change_summary":"GitHub 이슈 #55 생성"}}`
		req := httptest.NewRequest(http.MethodPost, "http://127.0.0.1/api/seats/dock-seat/ask", strings.NewReader(body))
		req.Header.Set("X-Nerv-Token", "mgr-tok")
		w := httptest.NewRecorder()
		srv.ServeHTTP(w, req)
		if w.Code != http.StatusOK {
			t.Fatalf("ask status=%d body=%s", w.Code, w.Body.String())
		}
		var inq app.SeatInquiry
		if err := json.Unmarshal(w.Body.Bytes(), &inq); err != nil {
			t.Fatalf("decode SeatInquiry: %v", err)
		}
		return inq
	}

	// 1. Initial triage case: consult mode, plan mode active, protected paths disallowed.
	inq1 := ask()
	for _, want := range []string{
		"직전 변경 항목: org/repo#55 (GitHub 이슈 #55 생성)",
		"작업트리와 별도 판정",
		"nerv_github_issue_update",
		"nerv_gitlab_issue_update",
		"action=create",
		"[현재 권한]",
		"모드: consult(읽기 전용)",
		"작업트리 쓰기: 불가",
		"보호 경로 쓰기: 불가",
		"케이스: " + c.ID + " (investigating)",
		"플랜 모드: 활성",
	} {
		if !strings.Contains(inq1.Question, want) {
			t.Fatalf("dock inquiry 1 missing %q: %q", want, inq1.Question)
		}
	}

	// 2. Pending protected-path approval -> reflects "승인 대기".
	dec, err := svc.RequestProtectedPathsApproval(ctx, c.ID, "ci.yml 수정")
	if err != nil {
		t.Fatalf("RequestProtectedPathsApproval: %v", err)
	}
	inq2 := ask()
	if !strings.Contains(inq2.Question, "보호 경로 쓰기: 승인 대기") {
		t.Fatalf("dock inquiry 2 should reflect pending protected paths: %q", inq2.Question)
	}

	// 3. Approved protected-path -> reflects "허용" while keeping dock consult read-only.
	if err := svc.ResolveDecision(ctx, c.ID, dec.DecisionID, "approve_protected_paths"); err != nil {
		t.Fatalf("ResolveDecision: %v", err)
	}
	inq3 := ask()
	if !strings.Contains(inq3.Question, "모드: consult(읽기 전용)") || !strings.Contains(inq3.Question, "보호 경로 쓰기: 허용") {
		t.Fatalf("dock inquiry 3 should reflect approved protected paths in consult mode: %q", inq3.Question)
	}
}
