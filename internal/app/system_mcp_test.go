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
	if guideMap["glossary"] == nil || guideMap["workflows"] == nil || guideMap["mcp_tools"] == nil {
		t.Fatalf("expected glossary, workflows, mcp_tools in system guide: %+v", guideMap)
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
}
