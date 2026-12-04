package app

import (
	"context"
	"encoding/json"
	"errors"
	"testing"
	"time"

	"github.com/sayaya1090/nerv/internal/adapter/store/jsonl"
	"github.com/sayaya1090/nerv/internal/core/archetype"
	"github.com/sayaya1090/nerv/internal/core/zone"
)

func TestSystemMCPGuideAndOverview(t *testing.T) {
	ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
	defer cancel()
	store, err := jsonl.New(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	s := NewService(store, nil)
	if _, err := s.OpenCase(ctx, "CASE-MCP-1", "결제 릴리즈 차단 원인 점검", zone.Secure, 10, 1); err != nil {
		t.Fatal(err)
	}
	secSeat := archetype.Seat{SeatID: "magi", Zone: zone.Secure}
	openSeat := archetype.Seat{SeatID: "open-scout", Zone: zone.Open}

	guideRes, handled, err := s.handleSystemMCP(ctx, secSeat, "nerv_system_guide", json.RawMessage(`{"topic":"all"}`))
	if !handled || err != nil {
		t.Fatalf("nerv_system_guide failed: handled=%v err=%v", handled, err)
	}
	guideMap := guideRes.(map[string]any)
	if guideMap["guide"] == "" || len(guideMap["available_docs"].([]string)) < 5 {
		t.Fatalf("expected embedded guide and available_docs in system guide: %+v", guideMap)
	}
	docRes, handled, err := s.handleSystemMCP(ctx, secSeat, "nerv_system_guide", json.RawMessage(`{"doc":"AGENT_GUIDE.md"}`))
	if !handled || err != nil || docRes.(map[string]any)["doc"] != "AGENT_GUIDE.md" {
		t.Fatalf("nerv_system_guide doc lookup failed: handled=%v err=%v res=%+v", handled, err, docRes)
	}

	wsRes, handled, err := s.handleSystemMCP(ctx, secSeat, "nerv_workspace_overview", nil)
	if !handled || err != nil {
		t.Fatalf("nerv_workspace_overview failed: handled=%v err=%v", handled, err)
	}
	if wsRes.(map[string]any)["current_seat_id"] != "magi" {
		t.Fatalf("unexpected current_seat_id: %+v", wsRes)
	}

	caseListRes, handled, err := s.handleSystemMCP(ctx, secSeat, "nerv_case_overview", nil)
	if !handled || err != nil {
		t.Fatalf("nerv_case_overview list failed: handled=%v err=%v", handled, err)
	}
	if caseListRes.(map[string]any)["count"].(int) < 1 {
		t.Fatalf("expected at least 1 secure case, got %+v", caseListRes)
	}

	caseDetailRes, handled, err := s.handleSystemMCP(ctx, secSeat, "nerv_case_overview", json.RawMessage(`{"case_id":"CASE-MCP-1"}`))
	if !handled || err != nil {
		t.Fatalf("nerv_case_overview detail failed: handled=%v err=%v", handled, err)
	}
	if caseDetailRes.(map[string]any)["case_id"] != "CASE-MCP-1" {
		t.Fatalf("unexpected case detail: %+v", caseDetailRes)
	}

	// Open-zone seat must not read secure-zone cases.
	if _, _, err := s.handleSystemMCP(ctx, openSeat, "nerv_case_overview", json.RawMessage(`{"case_id":"CASE-MCP-1"}`)); !errors.Is(err, zone.ErrZoneWriteDownDenied) {
		t.Fatalf("expected ErrZoneWriteDownDenied for open seat reading secure case, got %v", err)
	}

	relRes, handled, err := s.handleSystemMCP(ctx, secSeat, "nerv_release_overview", nil)
	if !handled || err != nil {
		t.Fatalf("nerv_release_overview failed: handled=%v err=%v", handled, err)
	}
	if relRes.(map[string]any)["zone"] != string(zone.Secure) {
		t.Fatalf("unexpected release overview zone: %+v", relRes)
	}

	if _, handled, err := s.handleSystemMCP(ctx, openSeat, "nerv_release_update_plan", json.RawMessage(`{"release_id":"REL-1"}`)); !handled || !errors.Is(err, zone.ErrZoneWriteDownDenied) {
		t.Fatalf("expected open-zone release write denial, got handled=%v err=%v", handled, err)
	}

	var col uiCommandCollector
	guideCtx := withUICommandCollector(ctx, &col)
	uiRes, handled, err := s.handleSystemMCP(guideCtx, secSeat, "nerv_ui_guide", json.RawMessage(`{"commands":[{"type":"navigate","path":"/releases"},{"type":"attention","target_id":"REL-42","style":"spotlight","message":"여기 차단 사유를 확인하세요."}]}`))
	if !handled || err != nil {
		t.Fatalf("nerv_ui_guide failed: handled=%v err=%v", handled, err)
	}
	if uiRes.(map[string]any)["queued"] != 2 || len(col.snapshot()) != 2 {
		t.Fatalf("expected 2 queued ui commands, got res=%+v snap=%+v", uiRes, col.snapshot())
	}
	if _, _, err := s.handleSystemMCP(guideCtx, secSeat, "nerv_ui_guide", json.RawMessage(`{"commands":[{"type":"navigate","path":"https://evil.example"}]}`)); err == nil {
		t.Fatalf("expected external navigate path to be rejected")
	}

	// fill command: single selector+value and multi-field map
	fillRes, handled, err := s.handleSystemMCP(guideCtx, secSeat, "nerv_ui_guide", json.RawMessage(`{"commands":[{"type":"fill","selector":"#new-case-goal","value":"결제 API 타임아웃 재현 및 수정"},{"type":"fill","fields":{"#new-case-seat":"builder","#new-case-details":"재현 절차와 로그 첨부"}}]}`))
	if !handled || err != nil {
		t.Fatalf("nerv_ui_guide fill failed: handled=%v err=%v", handled, err)
	}
	if fillRes.(map[string]any)["queued"] != 2 {
		t.Fatalf("expected 2 queued fill commands, got %+v", fillRes)
	}
	// sensitive field must be rejected
	if _, _, err := s.handleSystemMCP(guideCtx, secSeat, "nerv_ui_guide", json.RawMessage(`{"commands":[{"type":"fill","selector":"#oidc-secret","value":"super-secret"}]}`)); err == nil {
		t.Fatalf("expected sensitive fill selector to be rejected")
	}
	if _, _, err := s.handleSystemMCP(guideCtx, secSeat, "nerv_ui_guide", json.RawMessage(`{"commands":[{"type":"fill","fields":{"#user-password":"1234"}}]}`)); err == nil {
		t.Fatalf("expected sensitive fill map entry to be rejected")
	}
	if _, _, err := s.handleSystemMCP(guideCtx, secSeat, "nerv_ui_guide", json.RawMessage(`{"commands":[{"type":"fill"}]}`)); err == nil {
		t.Fatalf("expected empty fill command to be rejected")
	}

	// nerv_runtime_overview: secure seat gets runs, scheduler, usage, vaults, and doctor
	rtSec, handled, err := s.handleSystemMCP(ctx, secSeat, "nerv_runtime_overview", nil)
	if !handled || err != nil {
		t.Fatalf("nerv_runtime_overview (secure) failed: handled=%v err=%v", handled, err)
	}
	rtSecMap := rtSec.(map[string]any)
	for _, key := range []string{"active_runs", "delegates", "scheduler", "usage", "vaults", "doctor"} {
		if _, ok := rtSecMap[key]; !ok {
			t.Fatalf("expected key %q in secure nerv_runtime_overview, got keys=%v", key, rtSecMap)
		}
	}

	// nerv_runtime_overview: open seat gets zone-scoped runtime data but NOT host doctor diagnostics
	rtOpen, handled, err := s.handleSystemMCP(ctx, openSeat, "nerv_runtime_overview", json.RawMessage(`{"section":"all"}`))
	if !handled || err != nil {
		t.Fatalf("nerv_runtime_overview (open) failed: handled=%v err=%v", handled, err)
	}
	rtOpenMap := rtOpen.(map[string]any)
	if _, hasDoctor := rtOpenMap["doctor"]; hasDoctor {
		t.Fatalf("open-zone seat must not receive host doctor diagnostics: %+v", rtOpenMap)
	}
	if _, ok := rtOpenMap["scheduler"]; !ok {
		t.Fatalf("expected scheduler in open nerv_runtime_overview: %+v", rtOpenMap)
	}
}
