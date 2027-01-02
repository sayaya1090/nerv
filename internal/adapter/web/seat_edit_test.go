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
		if wsID := r.URL.Query().Get("workspace_id"); wsID != "" {
			r.Header.Set("X-Nerv-Workspace", wsID)
		}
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
	if editResp["seat_id"] != "old-agent" || editResp["display_name"] != "renamed-agent" {
		t.Fatalf("unexpected rename response: %+v", editResp)
	}

	seats, err := svc.ListSeats(ctx, zone.Secure)
	if err != nil {
		t.Fatal(err)
	}
	renamed, ok := seats["old-agent"]
	if !ok || renamed.DisplayName != "renamed-agent" || len(seats) != 2 {
		t.Fatalf("unexpected seats %+v", seats)
	}
	if !slices.Equal(renamed.AllowedNamespaces, []string{"internal/**", "docs/**"}) {
		t.Fatalf("AllowedNamespaces = %v, want [internal/** docs/**]", renamed.AllowedNamespaces)
	}
	if renamed.Responsibility != "아키텍처 설계 및 리뷰" || renamed.Instructions != "항상 테스트를 먼저 작성하세요" {
		t.Fatalf("unexpected responsibility/instructions: %q / %q", renamed.Responsibility, renamed.Instructions)
	}
	// Verify workspace seat binding remained stable both in memory and persisted in nerv.toml.
	ws, ok := svc.Workspace("nerv")
	if !ok || !slices.Contains(ws.Seats, "old-agent") || slices.Contains(ws.Seats, "renamed-agent") {
		t.Fatalf("expected workspace nerv seats to retain old-agent, got %v", ws.Seats)
	}
	reloadedCfg, err := config.Load(cfgPath)
	if err != nil {
		t.Fatalf("reload nerv.toml: %v", err)
	}
	diskSeats := reloadedCfg.Workspaces["nerv"].Seats
	if !slices.Contains(diskSeats, "old-agent") || slices.Contains(diskSeats, "renamed-agent") {
		t.Fatalf("expected nerv.toml [workspaces.nerv].seats to retain old-agent, got %v", diskSeats)
	}

	// A previous display name does not grant the original seat's ID.
	create := doReq(http.MethodPost, "/api/seats", `{"display_name":"old-agent","zone":"secure","archetype_id":"backend-dev","allowed_namespaces":["services/**"]}`)
	var created archetype.Seat
	if create.Code != http.StatusCreated || json.Unmarshal(create.Body.Bytes(), &created) != nil || created.DisplayName != "old-agent" || created.SeatID == "" || created.SeatID == "old-agent" || strings.HasPrefix(created.SeatID, "seat-") {
		t.Fatalf("create %d %s", create.Code, create.Body.String())
	}
	other := doReq(http.MethodPost, "/api/seats", `{"display_name":"조직 분석","zone":"secure","archetype_id":"backend-dev","allowed_namespaces":["services/**"]}`)
	var second archetype.Seat
	if other.Code != http.StatusCreated || json.Unmarshal(other.Body.Bytes(), &second) != nil || second.DisplayName != "조직 분석" || second.SeatID == created.SeatID || len(second.SeatID) < 26 || strings.Trim(second.SeatID, "abcdefghijklmnopqrstuvwxyz234567") != "" {
		t.Fatalf("second seat %d %s", other.Code, other.Body.String())
	}
	dup := doReq(http.MethodPost, "/api/seats", `{"display_name":"조직 분석","zone":"secure","archetype_id":"backend-dev","allowed_namespaces":["services/**"]}`)
	if dup.Code != http.StatusConflict {
		t.Fatalf("duplicate name: %d", dup.Code)
	}
	change := doReq(http.MethodPost, "/api/seats/"+created.SeatID+"/switch", `{"display_name":"UI/UX 팀","zone":"secure"}`)
	seats, err = svc.ListSeats(ctx, zone.Secure)
	if change.Code != 200 || err != nil || seats[created.SeatID].DisplayName != "UI/UX 팀" || seats["old-agent"].DisplayName != "renamed-agent" {
		t.Fatalf("display name %d %s %v", change.Code, change.Body.String(), err)
	}

	for _, endpoint := range []string{"cases", "agents", "work", "inbox", "releases"} {
		res := doReq(http.MethodGet, "/api/"+endpoint+"?zone=secure&workspace_id=nerv", "")
		var projection struct {
			Seats []archetype.Seat  `json:"seats"`
			Names map[string]string `json:"seat_names"`
		}
		if res.Code != http.StatusOK || json.Unmarshal(res.Body.Bytes(), &projection) != nil {
			t.Errorf("%s status %d", endpoint, res.Code)
			continue
		}
		if projection.Names == nil {
			projection.Names = map[string]string{}
		}
		for _, seat := range projection.Seats {
			projection.Names[seat.SeatID] = seat.DisplayName
		}
		if projection.Names["old-agent"] != "renamed-agent" || projection.Names[created.SeatID] != "" {
			t.Errorf("%s scoped seat labels: %v", endpoint, projection.Names)
		}
	}

	// 3. Delete renamed seat via DELETE /api/seats/{seatID}.
	delW := doReq(http.MethodDelete, "/api/seats/old-agent?zone=secure", "")
	if delW.Code != http.StatusOK {
		t.Fatalf("expected 200 on DELETE seat, got %d: %s", delW.Code, delW.Body.String())
	}
	seatsAfter, err := svc.ListSeats(ctx, zone.Secure)
	if err != nil {
		t.Fatal(err)
	}
	if _, exists := seatsAfter["old-agent"]; exists {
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

	// 1. Renaming old-agent -> renamed-agent must preserve both workspace seats AND project default_planner_seat in memory and nerv.toml.
	renameW := doReq(http.MethodPost, "/api/seats/old-agent/switch", `{"zone":"secure","display_name":"renamed-agent","reason":"rename test"}`)
	if renameW.Code != http.StatusOK {
		t.Fatalf("expected 200 on seat rename, got %d: %s", renameW.Code, renameW.Body.String())
	}
	gotProj, ok := svc.GetProject("nerv-staging", zone.Secure)
	if !ok || gotProj.DefaultPlannerSeat != "old-agent" {
		t.Fatalf("expected in-memory project default_planner_seat=old-agent, got %+v (ok=%v)", gotProj, ok)
	}
	reloadedCfg, err := config.Load(cfgPath)
	if err != nil {
		t.Fatalf("reload nerv.toml: %v", err)
	}
	if got := reloadedCfg.Projects["nerv-staging"].DefaultPlannerSeat; got != "old-agent" {
		t.Fatalf("expected disk [projects.nerv-staging].default_planner_seat=old-agent, got %q", got)
	}
	if !slices.Contains(reloadedCfg.Workspaces["nerv"].Seats, "old-agent") {
		t.Fatalf("expected disk [workspaces.nerv].seats to contain old-agent, got %v", reloadedCfg.Workspaces["nerv"].Seats)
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
	repoConflictW := doReq(http.MethodPut, "/api/workspaces", `{"workspace_id":"nerv","name":"NERV","repositories":[],"seats":["old-agent","other-agent"]}`)
	if repoConflictW.Code != http.StatusBadRequest {
		t.Fatalf("expected 400 when removing referenced repository, got %d: %s", repoConflictW.Code, repoConflictW.Body.String())
	}
	if !strings.Contains(repoConflictW.Body.String(), "nerv-staging") || !strings.Contains(repoConflictW.Body.String(), "repository") {
		t.Fatalf("expected error to mention nerv-staging and repository, got %s", repoConflictW.Body.String())
	}

	// 4. Simulate an orphaned default_planner_seat (deleted seat) in nerv.toml and verify PUT /api/workspaces clears it instead of deadlocking.
	delW := doReq(http.MethodDelete, "/api/seats/old-agent?zone=secure", "")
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

func TestSeatIdentityWorkspaceScope(t *testing.T) {
	st := archetype.Seat{SeatID: "current", PreviousSeatIDs: []string{"old"}}
	session := workspace.SeatSessionID("nerv", "old")
	if !previousWorkspaceSession("nerv", session, st) || !previousWorkspaceSession("nerv", session+"-extra", st) || previousWorkspaceSession("other", session, st) || previousWorkspaceSession("nerv", "dock-u-another", st) || previousWorkspaceSession("nerv", session, archetype.Seat{SeatID: "new", DisplayName: "old"}) {
		t.Fatal("legacy workspace session scope")
	}
}
