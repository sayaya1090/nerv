package app

import (
	"context"
	"encoding/json"
	"testing"

	"github.com/sayaya1090/nerv/internal/adapter/store/jsonl"
	"github.com/sayaya1090/nerv/internal/core/archetype"
	"github.com/sayaya1090/nerv/internal/core/zone"
)

func TestUICommandTypeEnumValidationAndRejection(t *testing.T) {
	t.Parallel()
	for _, cmd := range []UICommandType{
		UICmdNavigate, UICmdHighlight, UICmdAttention,
		UICmdScroll, UICmdNotify, UICmdFill, UICmdDiagram,
	} {
		if !cmd.Valid() {
			t.Fatalf("expected UICommandType %q to be valid", cmd)
		}
	}
	for _, invalid := range []UICommandType{"", "eval", "NAVIGATE", "exec"} {
		if invalid.Valid() {
			t.Fatalf("expected UICommandType %q to be invalid", invalid)
		}
	}
	if NormalizeUICommandType("  Navigate ") != UICmdNavigate {
		t.Fatalf("NormalizeUICommandType failed")
	}

	st, err := jsonl.New(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	svc := NewService(st, nil)
	seat := archetype.Seat{SeatID: "guide", Zone: zone.Secure}
	badArgs, _ := json.Marshal(map[string]any{
		"commands": []map[string]any{{"type": "unknown_cmd", "path": "/cases"}},
	})
	if _, _, err := svc.handleSystemMCP(context.Background(), seat, "nerv_ui_guide", badArgs); err == nil {
		t.Fatalf("expected unsupported UICommandType to be rejected")
	}
}
