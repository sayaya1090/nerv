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
	"github.com/sayaya1090/nerv/internal/core/delivery"
	"github.com/sayaya1090/nerv/internal/core/workspace"
	"github.com/sayaya1090/nerv/internal/core/zone"
)

func TestSeatRenameEditAndDeleteViaWebAPI(t *testing.T) {
	t.Parallel()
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

func TestSeatRenamePersistsProjectPlannerAndSaveWorkspaceOrphanCleanup(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	st, err := jsonl.New(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	repoDir := t.TempDir()
	ep := zone.EndpointProfile{Name: "local-dev", Zone: zone.Secure, BaseURL: "http://127.0.0.1:11434/v1", ApprovedForSecure: true}
	proj := delivery.Project{
		ProjectID:          "nerv-staging",
		WorkspaceID:        "nerv",
		Name:               "nerv-staging",
		Zone:               zone.Secure,
		RepoID:             "nerv",
		DefaultPlannerSeat: "old-agent",
	}
	svc := app.NewService(st, nil).
		WithDeploymentTier("hybrid-zones").
		WithEndpoints([]zone.EndpointProfile{ep}).
		WithRepos(map[string]string{"nerv": repoDir}).
		WithProjects(map[string]delivery.Project{"nerv-staging": proj})
	if err := svc.ApplyRuntimeConfig(app.RuntimeConfigBundle{
		Repos: map[string]string{"nerv": repoDir},
		Workspaces: map[string]workspace.Workspace{
			"nerv": {ID: "nerv", Name: "NERV", Repositories: []string{"nerv"}, Seats: []string{"old-agent", "other-agent"}},
		},
		Projects: map[string]delivery.Project{"nerv-staging": proj},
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
		Repos: map[string]string{"nerv": repoDir},
		Workspaces: map[string]workspace.Workspace{
			"nerv": {ID: "nerv", Name: "NERV", Repositories: []string{"nerv"}, Seats: []string{"old-agent", "other-agent"}},
		},
		Projects: map[string]delivery.Project{"nerv-staging": proj},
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

	// 1. Renaming old-agent -> renamed-agent must update both workspace seats AND project default_planner_seat in memory and nerv.toml.
	renameW := doReq(http.MethodPost, "/api/seats/old-agent/switch", `{"zone":"secure","new_seat_id":"renamed-agent","reason":"rename test"}`)
	if renameW.Code != http.StatusOK {
		t.Fatalf("expected 200 on seat rename, got %d: %s", renameW.Code, renameW.Body.String())
	}
	gotProj, ok := svc.GetProject("nerv-staging", zone.Secure)
	if !ok || gotProj.DefaultPlannerSeat != "renamed-agent" {
		t.Fatalf("expected in-memory project default_planner_seat=renamed-agent, got %+v (ok=%v)", gotProj, ok)
	}
	reloadedCfg, err := config.Load(cfgPath)
	if err != nil {
		t.Fatalf("reload nerv.toml: %v", err)
	}
	if got := reloadedCfg.Projects["nerv-staging"].DefaultPlannerSeat; got != "renamed-agent" {
		t.Fatalf("expected disk [projects.nerv-staging].default_planner_seat=renamed-agent, got %q", got)
	}
	if !slices.Contains(reloadedCfg.Workspaces["nerv"].Seats, "renamed-agent") {
		t.Fatalf("expected disk [workspaces.nerv].seats to contain renamed-agent, got %v", reloadedCfg.Workspaces["nerv"].Seats)
	}

	// 2. Removing an active seat still referenced as default_planner_seat must fail with a clear field-specific message.
	conflictW := doReq(http.MethodPut, "/api/workspaces", `{"workspace_id":"nerv","name":"NERV","repositories":["nerv"],"seats":["other-agent"]}`)
	if conflictW.Code != http.StatusBadRequest {
		t.Fatalf("expected 400 when removing active default_planner_seat, got %d: %s", conflictW.Code, conflictW.Body.String())
	}
	if !strings.Contains(conflictW.Body.String(), "nerv-staging") || !strings.Contains(conflictW.Body.String(), "default_planner_seat") {
		t.Fatalf("expected error to mention nerv-staging and default_planner_seat, got %s", conflictW.Body.String())
	}

	// 3. Removing a repository still referenced by a deployment target must fail with a clear repository message.
	repoConflictW := doReq(http.MethodPut, "/api/workspaces", `{"workspace_id":"nerv","name":"NERV","repositories":[],"seats":["renamed-agent","other-agent"]}`)
	if repoConflictW.Code != http.StatusBadRequest {
		t.Fatalf("expected 400 when removing referenced repository, got %d: %s", repoConflictW.Code, repoConflictW.Body.String())
	}
	if !strings.Contains(repoConflictW.Body.String(), "nerv-staging") || !strings.Contains(repoConflictW.Body.String(), "repository") {
		t.Fatalf("expected error to mention nerv-staging and repository, got %s", repoConflictW.Body.String())
	}

	// 4. Simulate an orphaned default_planner_seat (deleted seat) in nerv.toml and verify PUT /api/workspaces clears it instead of deadlocking.
	delW := doReq(http.MethodDelete, "/api/seats/renamed-agent?zone=secure", "")
	if delW.Code != http.StatusOK {
		t.Fatalf("expected 200 on DELETE seat, got %d: %s", delW.Code, delW.Body.String())
	}
	saveW := doReq(http.MethodPut, "/api/workspaces", `{"workspace_id":"nerv","name":"NERV","repositories":["nerv"],"seats":["other-agent"]}`)
	if saveW.Code != http.StatusOK {
		t.Fatalf("expected 200 when saving workspace with orphaned default_planner_seat, got %d: %s", saveW.Code, saveW.Body.String())
	}
	afterProj, ok := svc.GetProject("nerv-staging", zone.Secure)
	if !ok || afterProj.DefaultPlannerSeat != "" {
		t.Fatalf("expected orphaned in-memory default_planner_seat to be cleared, got %+v", afterProj)
	}
	afterCfg, err := config.Load(cfgPath)
	if err != nil {
		t.Fatalf("reload nerv.toml after orphan cleanup: %v", err)
	}
	if got := afterCfg.Projects["nerv-staging"].DefaultPlannerSeat; got != "" {
		t.Fatalf("expected orphaned disk default_planner_seat to be cleared, got %q", got)
	}
}
