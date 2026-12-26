package app

import (
	"context"
	"encoding/json"
	"errors"
	"testing"

	"github.com/sayaya1090/nerv/internal/core/archetype"
	"github.com/sayaya1090/nerv/internal/core/zone"
)

func TestSystemMCPRegistry_MetadataAndLookup(t *testing.T) {
	t.Parallel()

	if !SystemMCPZoneAny.Valid() || !SystemMCPZoneSecureOnly.Valid() {
		t.Fatalf("expected built-in SystemMCPZoneScope values to be valid")
	}
	if SystemMCPZoneScope("").Valid() || SystemMCPZoneScope("unknown").Valid() {
		t.Fatalf("expected invalid SystemMCPZoneScope values to fail Valid()")
	}

	specs := SystemMCPToolSpecs()
	if len(specs) != 26 {
		t.Fatalf("expected 26 registered system MCP tools, got %d", len(specs))
	}

	seen := make(map[string]bool, len(specs))
	for _, spec := range specs {
		if spec.Name == "" {
			t.Fatalf("found spec with empty Name")
		}
		if seen[spec.Name] {
			t.Fatalf("duplicate tool spec %q", spec.Name)
		}
		seen[spec.Name] = true
		if !spec.ZoneScope.Valid() {
			t.Fatalf("tool %q has invalid ZoneScope %q", spec.Name, spec.ZoneScope)
		}
		if spec.Handler == nil {
			t.Fatalf("tool %q has nil Handler", spec.Name)
		}
		got, ok := LookupSystemMCPToolSpec(spec.Name)
		if !ok || got.Name != spec.Name || got.ZoneScope != spec.ZoneScope || got.Mutates != spec.Mutates {
			t.Fatalf("LookupSystemMCPToolSpec(%q) mismatch: got=%+v ok=%v", spec.Name, got, ok)
		}
	}

	if _, ok := LookupSystemMCPToolSpec("nerv_nonexistent_tool"); ok {
		t.Fatalf("expected unknown tool lookup to return false")
	}
}

func TestSystemMCPRegistry_CentralizedZoneAndViewerEnforcement(t *testing.T) {
	t.Parallel()

	svc := &Service{}
	ctx := context.Background()
	openSeat := archetype.Seat{SeatID: "open-worker", Zone: zone.Open}
	secSeat := archetype.Seat{SeatID: "sec-worker", Zone: zone.Secure}
	viewerCtx := WithMCPCallerScope(ctx, MCPCallerScope{WorkspaceID: "ws-viewer", Role: "viewer"})

	// Unknown method must report handled=false without error.
	if res, handled, err := svc.handleSystemMCP(ctx, secSeat, "nerv_unknown_method", nil); handled || res != nil || err != nil {
		t.Fatalf("unknown method: got res=%v handled=%v err=%v", res, handled, err)
	}

	for _, spec := range SystemMCPToolSpecs() {
		if spec.ZoneScope == SystemMCPZoneSecureOnly {
			_, handled, err := svc.handleSystemMCP(ctx, openSeat, spec.Name, json.RawMessage(`{}`))
			if !handled || !errors.Is(err, zone.ErrZoneWriteDownDenied) {
				t.Fatalf("secure-only tool %q from open seat: expected ErrZoneWriteDownDenied, got handled=%v err=%v", spec.Name, handled, err)
			}
		}
		if spec.Mutates {
			_, handled, err := svc.handleSystemMCP(viewerCtx, secSeat, spec.Name, json.RawMessage(`{}`))
			if !handled || err == nil {
				t.Fatalf("mutating tool %q from workspace viewer: expected denial, got handled=%v err=%v", spec.Name, handled, err)
			}
		}
	}
}
