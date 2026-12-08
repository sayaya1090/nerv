package web

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/sayaya1090/nerv/internal/adapter/config"
	"github.com/sayaya1090/nerv/internal/adapter/store/jsonl"
	"github.com/sayaya1090/nerv/internal/app"
	"github.com/sayaya1090/nerv/internal/core/archetype"
	"github.com/sayaya1090/nerv/internal/core/workspace"
	"github.com/sayaya1090/nerv/internal/core/zone"
)

func TestSeatRenameEditAndDeleteViaWebAPI(t *testing.T) {
	ctx := context.Background()
	st, err := jsonl.New(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	ep := zone.EndpointProfile{Name: "local-dev", Zone: zone.Secure, BaseURL: "http://127.0.0.1:11434/v1", ApprovedForSecure: true}
	svc := app.NewService(st, nil).
		WithDeploymentTier("hybrid-zones").
		WithEndpoints([]zone.EndpointProfile{ep})
	if err := svc.ApplyRuntimeConfig(app.RuntimeConfigBundle{
		Workspaces: map[string]workspace.Workspace{
			"nerv": {ID: "nerv", Name: "NERV", Seats: []string{"old-agent", "other-agent"}},
		},
	}); err != nil {
		t.Fatal(err)
	}
	for _, id := range []string{"old-agent", "other-agent"} {
		if err := svc.ProvisionSeat(ctx, archetype.Seat{
			SeatID:            id,
			Zone:              zone.Secure,
			ArchetypeID:       archetype.BackendDev,
			Delegate:          "codex",
			EndpointProfile:   ep.Name,
			AllowedNamespaces: []string{"services/**"},
		}, ep); err != nil {
			t.Fatalf("ProvisionSeat(%s): %v", id, err)
		}
	}

	cfgPath := filepath.Join(t.TempDir(), "nerv.toml")
	if err := config.SaveAtomic(cfgPath, &config.Config{
		Workspaces: map[string]workspace.Workspace{
			"nerv": {ID: "nerv", Name: "NERV", Seats: []string{"old-agent", "other-agent"}},
		},
	}); err != nil {
		t.Fatal(err)
	}
	s, err := NewServer(svc, st, Config{SessionToken: "mgr-tok", OpenToken: "open-tok", ConfigPath: cfgPath})
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()

	doReq := func(method, path, body string) *httptest.ResponseRecorder {
		t.Helper()
		r := httptest.NewRequest(method, "http://127.0.0.1:8570"+path, strings.NewReader(body))
		r.Header.Set("X-Nerv-Token", "mgr-tok")
		r.Header.Set("Origin", "http://127.0.0.1:8570")
		if body != "" {
			r.Header.Set("Content-Type", "application/json")
		}
		w := httptest.NewRecorder()
		s.ServeHTTP(w, r)
		return w
	}

	// 1. Duplicate rename must fail with 409 Conflict.
	dupW := doReq(http.MethodPost, "/api/seats/old-agent/switch", `{"zone":"secure","new_seat_id":"other-agent"}`)
	if dupW.Code != http.StatusConflict {
		t.Fatalf("expected 409 on duplicate seat rename, got %d: %s", dupW.Code, dupW.Body.String())
	}

	// 2. Rename + edit allowed_namespaces + responsibility + instructions.
	editW := doReq(http.MethodPost, "/api/seats/old-agent/switch", `{
		"zone": "secure",
		"new_seat_id": "renamed-agent",
		"new_allowed_namespaces": ["internal/**", "docs/**"],
		"new_responsibility": "아키텍처 설계 및 리뷰",
		"new_instructions": "항상 테스트를 먼저 작성하세요",
		"reason": "이름 및 담당 범위 편집"
	}`)
	if editW.Code != http.StatusOK {
		t.Fatalf("expected 200 on seat rename+edit, got %d: %s", editW.Code, editW.Body.String())
	}
	var editResp map[string]any
	if err := json.Unmarshal(editW.Body.Bytes(), &editResp); err != nil {
		t.Fatal(err)
	}
	if editResp["seat_id"] != "renamed-agent" || editResp["renamed_from"] != "old-agent" {
		t.Fatalf("unexpected rename response: %+v", editResp)
	}

	// Verify old seat is retired and new seat has updated fields.
	seats, err := svc.ListSeats(ctx, zone.Secure)
	if err != nil {
		t.Fatal(err)
	}
	if _, exists := seats["old-agent"]; exists {
		t.Fatalf("expected old-agent to be retired after rename")
	}
	renamed, ok := seats["renamed-agent"]
	if !ok {
		t.Fatalf("expected renamed-agent to exist after rename")
	}
	if !slices.Equal(renamed.AllowedNamespaces, []string{"internal/**", "docs/**"}) {
		t.Fatalf("AllowedNamespaces = %v, want [internal/** docs/**]", renamed.AllowedNamespaces)
	}
	if renamed.Responsibility != "아키텍처 설계 및 리뷰" || renamed.Instructions != "항상 테스트를 먼저 작성하세요" {
		t.Fatalf("unexpected responsibility/instructions: %q / %q", renamed.Responsibility, renamed.Instructions)
	}
	// Verify workspace seat binding followed the rename both in memory and persisted in nerv.toml.
	ws, ok := svc.Workspace("nerv")
	if !ok || !slices.Contains(ws.Seats, "renamed-agent") || slices.Contains(ws.Seats, "old-agent") {
		t.Fatalf("expected workspace nerv seats to migrate old-agent -> renamed-agent, got %v", ws.Seats)
	}
	reloadedCfg, err := config.Load(cfgPath)
	if err != nil {
		t.Fatalf("reload nerv.toml: %v", err)
	}
	diskSeats := reloadedCfg.Workspaces["nerv"].Seats
	if !slices.Contains(diskSeats, "renamed-agent") || slices.Contains(diskSeats, "old-agent") {
		t.Fatalf("expected nerv.toml [workspaces.nerv].seats to persist renamed-agent, got %v", diskSeats)
	}

	// 3. Delete renamed seat via DELETE /api/seats/{seatID}.
	delW := doReq(http.MethodDelete, "/api/seats/renamed-agent?zone=secure", "")
	if delW.Code != http.StatusOK {
		t.Fatalf("expected 200 on DELETE seat, got %d: %s", delW.Code, delW.Body.String())
	}
	seatsAfter, err := svc.ListSeats(ctx, zone.Secure)
	if err != nil {
		t.Fatal(err)
	}
	if _, exists := seatsAfter["renamed-agent"]; exists {
		t.Fatalf("expected renamed-agent to be deleted")
	}
}
