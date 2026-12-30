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
	"time"

	"github.com/sayaya1090/nerv/internal/adapter/store/jsonl"
	"github.com/sayaya1090/nerv/internal/app"
	"github.com/sayaya1090/nerv/internal/core/archetype"
	"github.com/sayaya1090/nerv/internal/core/workspace"
	"github.com/sayaya1090/nerv/internal/core/zone"
	"github.com/sayaya1090/nerv/internal/port"
)

type wsSeatStubDelegate struct{ name string }

func (d wsSeatStubDelegate) Name() string        { return d.name }
func (d wsSeatStubDelegate) ModelFamily() string { return "stub" }
func (d wsSeatStubDelegate) Probe(context.Context) (port.ProbeResult, error) {
	return port.ProbeResult{}, nil
}
func (d wsSeatStubDelegate) Interrupt(context.Context, string) error { return nil }
func (d wsSeatStubDelegate) Consult(context.Context, port.ConsultRequest) (port.RunOutput, error) {
	return port.RunOutput{Text: "ok"}, nil
}
func (d wsSeatStubDelegate) Execute(context.Context, port.ExecuteRequest) (port.RunOutput, error) {
	return port.RunOutput{Text: "ok"}, nil
}
func (d wsSeatStubDelegate) Verify(context.Context, port.VerifyRequest) (port.RunOutput, error) {
	return port.RunOutput{Text: "ok"}, nil
}

func TestWorkspaceSeatsAgentsAndUsageScoping(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	store, err := jsonl.New(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	ep := zone.EndpointProfile{
		Name:              "local-gw",
		Zone:              zone.Secure,
		ApprovedForSecure: true,
		Harnesses:         []string{"codex", "claude"},
		BaseURL:           "http://127.0.0.1:11434/v1",
		FallbackModel:     "m1",
	}
	repoA := t.TempDir()
	repoB := t.TempDir()
	svc := app.NewService(store, nil).
		WithDeploymentTier("hybrid-zones").
		WithRepos(map[string]string{
			"repo-a": repoA,
			"repo-b": repoB,
		}).
		WithEndpoints([]zone.EndpointProfile{ep}).
		WithEndpointAuthAvailability(func(zone.EndpointProfile) bool { return true }).
		WithExecutionEngine(nil, nil, map[string]port.DelegateAdapter{
			"codex":  wsSeatStubDelegate{name: "codex"},
			"claude": wsSeatStubDelegate{name: "claude"},
		})

	// Provision 3 seats: exclusive-a (ws-a only), shared-seat (ws-a & ws-b), exclusive-b (ws-b only).
	for _, st := range []archetype.Seat{
		{SeatID: "exclusive-a", ArchetypeID: archetype.BackendDev, Zone: zone.Secure, RepoID: "repo-a", Delegate: "codex", EndpointProfile: "local-gw", Model: "m1", AllowedNamespaces: []string{"services/a/**"}},
		{SeatID: "shared-seat", ArchetypeID: archetype.BackendDev, Zone: zone.Secure, RepoID: "repo-a", Delegate: "codex", EndpointProfile: "local-gw", Model: "m1", AllowedNamespaces: []string{"services/shared/**"}},
		{SeatID: "exclusive-b", ArchetypeID: archetype.BackendDev, Zone: zone.Secure, RepoID: "repo-b", Delegate: "claude", EndpointProfile: "local-gw", Model: "m1", AllowedNamespaces: []string{"services/b/**"}},
	} {
		if err := svc.ProvisionSeat(ctx, st, ep); err != nil {
			t.Fatalf("ProvisionSeat(%s): %v", st.SeatID, err)
		}
	}

	if err := svc.ApplyRuntimeConfig(app.RuntimeConfigBundle{
		Repos: map[string]string{"repo-a": repoA, "repo-b": repoB},
		Workspaces: map[string]workspace.Workspace{
			"ws-a": {ID: "ws-a", Name: "Alpha", Repositories: []string{"repo-a"}, Seats: []string{"exclusive-a", "shared-seat"}},
			"ws-b": {ID: "ws-b", Name: "Beta", Repositories: []string{"repo-b"}, Seats: []string{"shared-seat", "exclusive-b"}},
		},
	}); err != nil {
		t.Fatal(err)
	}

	// Open one case in each workspace so /api/agents and /api/telemetry/usage isolation can be asserted.
	if _, err := svc.OpenCaseWithOptions(ctx, app.OpenCaseOptions{
		ID: "CASE-WS-A", Goal: "Alpha work", Zone: zone.Secure, WorkspaceID: "ws-a", AssignedSeat: "exclusive-a", MaxMinutes: 30, MaxCostUSD: 2.0,
	}); err != nil {
		t.Fatal(err)
	}
	if _, err := svc.OpenCaseWithOptions(ctx, app.OpenCaseOptions{
		ID: "CASE-WS-B", Goal: "Beta secret work", Zone: zone.Secure, WorkspaceID: "ws-b", AssignedSeat: "exclusive-b", MaxMinutes: 30, MaxCostUSD: 5.0,
	}); err != nil {
		t.Fatal(err)
	}

	s, err := NewServer(svc, store, Config{UserFile: filepath.Join(t.TempDir(), "users.json")})
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()

	issueCookie := func(subject, role string) string {
		t.Helper()
		g := userGrant{
			Issuer:         localIssuer,
			Subject:        subject,
			Role:           "member",
			Scope:          zone.Secure,
			WorkspaceRoles: map[string]string{"ws-a": role},
		}
		if err := s.users.update(g, false); err != nil {
			t.Fatal(err)
		}
		s.users.mu.Lock()
		tok, err := s.users.sessionLocked(ctx, g, time.Now().Add(time.Hour))
		s.users.mu.Unlock()
		if err != nil {
			t.Fatal(err)
		}
		return tok
	}
	viewerTok := issueCookie("ws-viewer", "viewer")
	operatorTok := issueCookie("ws-operator", "operator")
	adminTok := issueCookie("ws-admin", "admin")

	call := func(tok, method, path, body string, want int) string {
		t.Helper()
		r := httptest.NewRequest(method, "https://localhost"+path, strings.NewReader(body))
		r.Header.Set("Origin", "https://localhost")
		r.Header.Set("X-Nerv-Workspace", "ws-a")
		r.AddCookie(&http.Cookie{Name: "nerv_sso", Value: tok})
		w := httptest.NewRecorder()
		s.ServeHTTP(w, r)
		if w.Code != want {
			t.Fatalf("%s %s (want %d, got %d): %s", method, path, want, w.Code, w.Body.String())
		}
		return w.Body.String()
	}

	for _, resource := range []string{"seats", "agents"} {
		var data map[string]any
		if err := json.Unmarshal([]byte(call(viewerTok, "GET", "/api/"+resource+"?zone=secure&view=summary", "", 200)), &data); err != nil {
			t.Fatal(err)
		}
		for _, key := range []string{"inquiries", "seat_sessions", "seat_session_meta", "squad_matrix", "recent_outputs"} {
			if _, ok := data[key]; ok {
				t.Fatalf("%s summary includes %s", resource, key)
			}
		}
		if resource == "seats" && len(data["seats"].(map[string]any)) != 2 {
			t.Fatal("summary seat scope")
		}
	}
	var board map[string]any
	if err := json.Unmarshal([]byte(call(viewerTok, "GET", "/api/agents?zone=secure&view=summary&board=1", "", 200)), &board); err != nil {
		t.Fatal(err)
	}
	if len(board["seats"].([]any)) != 2 || len(board["seats"].([]any)[0].(map[string]any)) != 2 || board["recent_outputs"] == nil {
		t.Fatal("unexpected agent board")
	}
	call(viewerTok, "GET", "/api/seats/exclusive-b?zone=secure", "", 404)
	var single map[string]any
	if err := json.Unmarshal([]byte(call(viewerTok, "GET", "/api/seats/exclusive-a?zone=secure", "", 200)), &single); err != nil {
		t.Fatal(err)
	}
	if len(single["seats"].(map[string]any)) != 1 || single["seats"].(map[string]any)["exclusive-a"] == nil || single["seat_sessions"] == nil {
		t.Fatal("unexpected seat detail")
	}
	// Run/session controls must reject a viewer before looking up a run or socket.
	primary := workspace.SeatSessionID("ws-a", "shared-seat")
	prefix := "/api/seats/shared-seat/sessions/"
	for _, action := range []string{"compact", "council-mode"} {
		call(viewerTok, "POST", prefix+primary+"/"+action, `{"enabled":true}`, 403)
		for _, foreign := range []string{workspace.SeatSessionID("ws-b", "shared-seat"), "dock-u-someone-else", "default"} {
			call(operatorTok, "POST", prefix+foreign+"/"+action, `{"enabled":true}`, 404)
		}
	}
	call(operatorTok, "GET", prefix+primary+"/controls?zone=secure", "", 200)
	call(operatorTok, "GET", prefix+primary+"/controls?zone=open", "", 403)
	call(operatorTok, "GET", "/api/seats/exclusive-b/sessions/"+workspace.SeatSessionID("ws-a", "exclusive-b")+"/controls", "", 404)
	for _, action := range []string{"interrupt", "steer"} {
		call(viewerTok, "POST", "/api/runs/not-visible/"+action, `{"directive":"test"}`, 403)
	}

	// 1. Workspace menus include seats, agents, and cost.
	var menuResp struct {
		Menus []MenuEntry `json:"menus"`
	}
	if err := json.Unmarshal([]byte(call(viewerTok, "GET", "/api/menus?zone=secure", "", 200)), &menuResp); err != nil {
		t.Fatal(err)
	}
	if len(menuResp.Menus) == 0 || menuResp.Menus[0].Path != "/dashboard" {
		t.Fatalf("dashboard must be the workspace entry point: %v", menuResp.Menus)
	}
	menuIDs := make([]string, 0, len(menuResp.Menus))
	for _, m := range menuResp.Menus {
		menuIDs = append(menuIDs, m.ID)
	}
	for _, wantID := range []string{"inbox", "cases", "releases", "seats", "agents", "hub", "cost"} {
		if !slices.Contains(menuIDs, wantID) {
			t.Fatalf("workspace menu missing %q: %v", wantID, menuIDs)
		}
	}

	// 2. Viewer permissions & isolation on /api/seats.
	var viewerSeats struct {
		Repos           []string                  `json:"repos"`
		Seats           map[string]archetype.Seat `json:"seats"`
		CanManageSeats  bool                      `json:"can_manage_workspace_seats"`
		CanOperateSeats bool                      `json:"can_operate_workspace_seats"`
	}
	if err := json.Unmarshal([]byte(call(viewerTok, "GET", "/api/seats?zone=secure", "", 200)), &viewerSeats); err != nil {
		t.Fatal(err)
	}
	if viewerSeats.CanManageSeats || viewerSeats.CanOperateSeats {
		t.Fatalf("viewer should not have seat manage/operate flags: %+v", viewerSeats)
	}
	if !slices.Equal(viewerSeats.Repos, []string{"repo-a"}) {
		t.Fatalf("expected workspace repos [repo-a], got %v", viewerSeats.Repos)
	}
	if _, leaked := viewerSeats.Seats["exclusive-b"]; leaked {
		t.Fatal("other workspace seat leaked into /api/seats")
	}
	if _, ok := viewerSeats.Seats["exclusive-a"]; !ok {
		t.Fatal("missing owned seat exclusive-a")
	}
	call(viewerTok, "GET", "/api/seats/exclusive-a/sessions?zone=secure", "", 200)
	for _, tok := range []string{viewerTok, operatorTok} {
		call(tok, "POST", "/api/seats/exclusive-a/memory", `{"operation":"enable"}`, 403)
	}
	call(adminTok, "POST", "/api/seats/shared-seat/memory", `{"operation":"enable"}`, 409)
	call(adminTok, "POST", "/api/seats/exclusive-b/memory", `{"operation":"enable"}`, 404)
	var initial struct {
		Memory map[string]app.SeatMemory `json:"seat_memory"`
	}
	if err := json.Unmarshal([]byte(call(adminTok, "GET", "/api/seats?zone=secure", "", 200)), &initial); err != nil {
		t.Fatal(err)
	}
	if got := initial.Memory["exclusive-a"]; !got.Defaulted || !got.Enabled || !got.Native || got.Status != "empty" || got.Runtime != "pending" || got.Preference != "" || initial.Memory["shared-seat"].Enabled {
		t.Fatal(initial.Memory)
	}
	for _, op := range []string{"enable", "marker", "disable", "delete"} {
		call(adminTok, "POST", "/api/seats/exclusive-a/memory", `{"operation":"`+op+`"}`, 200)
		if op == "marker" {
			for _, check := range []struct{ token, want string }{{adminTok, "marker"}, {viewerTok, ""}} {
				var view struct {
					Memory map[string]app.SeatMemory `json:"seat_memory"`
				}
				if err := json.Unmarshal([]byte(call(check.token, "GET", "/api/seats?zone=secure", "", 200)), &view); err != nil {
					t.Fatal(err)
				}
				got := view.Memory["exclusive-a"]
				if got.Status != "configured" || got.Preference != check.want || got.Provider != "codex" {
					t.Fatal(got)
				}
				if _, ok := view.Memory["exclusive-b"]; ok {
					t.Fatal("foreign preference")
				}
			}
		}
	}
	call(viewerTok, "GET", "/api/seats/exclusive-b/sessions?zone=secure", "", 404)
	call(viewerTok, "POST", "/api/seats/exclusive-a/dream", `{"zone":"secure"}`, 403)
	call(viewerTok, "POST", "/api/seats/exclusive-a/switch", `{"zone":"secure","new_instructions":"nope"}`, 403)
	call(viewerTok, "POST", "/api/seats", `{"seat_id":"v-new","archetype_id":"backend-dev","zone":"secure","repo_id":"repo-a"}`, 403)
	call(viewerTok, "DELETE", "/api/seats/exclusive-a?zone=secure", "", 403)

	// 3. Operator permissions: can dream owned seat, cannot dream outside seat, cannot switch/create/delete.
	var opSeats struct {
		CanManageSeats  bool `json:"can_manage_workspace_seats"`
		CanOperateSeats bool `json:"can_operate_workspace_seats"`
	}
	if err := json.Unmarshal([]byte(call(operatorTok, "GET", "/api/seats?zone=secure", "", 200)), &opSeats); err != nil {
		t.Fatal(err)
	}
	if opSeats.CanManageSeats || !opSeats.CanOperateSeats {
		t.Fatalf("operator seat flags mismatch: %+v", opSeats)
	}
	call(operatorTok, "POST", "/api/seats/exclusive-a/dream", `{"zone":"secure"}`, 200)
	call(operatorTok, "POST", "/api/seats/exclusive-b/dream", `{"zone":"secure"}`, 404)
	call(operatorTok, "POST", "/api/seats/exclusive-a/switch", `{"zone":"secure","new_instructions":"nope"}`, 403)
	call(operatorTok, "POST", "/api/seats", `{"seat_id":"op-new","archetype_id":"backend-dev","zone":"secure","repo_id":"repo-a"}`, 403)
	call(operatorTok, "DELETE", "/api/seats/exclusive-a?zone=secure", "", 403)

	// 4. Admin permissions: create seat (auto-enrolled in ws-a), block folder bypass, switch within ws-a repos, block shared mutation/delete, allow exclusive delete.
	call(adminTok, "POST", "/api/seats", `{"seat_id":"bad-repo-seat","archetype_id":"backend-dev","zone":"secure","repo_id":"repo-b","delegate":"codex","endpoint_profile":"local-gw","model":"m1","allowed_namespaces":["services/a/**"]}`, 403)
	// P1: workspace admin cannot bypass repository scoping via host folder or dedicated folder.
	call(adminTok, "POST", "/api/seats", `{"seat_id":"folder-bypass","archetype_id":"backend-dev","zone":"secure","folder":"`+repoB+`","delegate":"codex","endpoint_profile":"local-gw","model":"m1","allowed_namespaces":["services/a/**"]}`, 403)
	call(adminTok, "POST", "/api/seats", `{"seat_id":"dedicated-bypass","archetype_id":"backend-dev","zone":"secure","folder":"","delegate":"codex","endpoint_profile":"local-gw","model":"m1","allowed_namespaces":["services/a/**"]}`, 403)
	call(adminTok, "POST", "/api/seats", `{"seat_id":"ws-a-new","archetype_id":"backend-dev","zone":"secure","repo_id":"repo-a","delegate":"codex","endpoint_profile":"local-gw","model":"m1","allowed_namespaces":["services/a/**"]}`, 201)

	// Newly created seat must be automatically enrolled in ws-a.
	wsAfterCreate, ok := svc.Workspace("ws-a")
	if !ok || !slices.Contains(wsAfterCreate.Seats, "ws-a-new") {
		t.Fatalf("expected newly created seat ws-a-new to be enrolled in ws-a, got %+v", wsAfterCreate.Seats)
	}
	call(adminTok, "POST", "/api/seats/ws-a-new/switch", `{"zone":"secure","new_repo_id":"repo-b"}`, 403)
	call(adminTok, "POST", "/api/seats/ws-a-new/switch", `{"zone":"secure","new_folder":"`+repoB+`"}`, 403)
	call(adminTok, "POST", "/api/seats/ws-a-new/switch", `{"zone":"secure","new_folder":"","new_instructions":"keep repo with empty folder"}`, 200)
	call(adminTok, "POST", "/api/seats/ws-a-new/switch", `{"zone":"secure","new_repo_id":"","new_folder":"","new_instructions":"default repo with empty folder"}`, 200)
	call(adminTok, "POST", "/api/seats/ws-a-new/switch", `{"zone":"secure","new_repo_id":"repo-a","new_folder":"","new_instructions":"updated by ws admin"}`, 200)
	call(adminTok, "POST", "/api/seats/exclusive-b/switch", `{"zone":"secure","new_instructions":"cross-ws"}`, 404)

	// P1: Shared seat mutation (switch, dossier prune) and deletion MUST all be blocked with 409 Conflict.
	call(adminTok, "POST", "/api/seats/shared-seat/switch", `{"zone":"secure","new_instructions":"hijack shared seat"}`, 409)
	call(adminTok, "DELETE", "/api/seats/shared-seat/dossier/any-entry?zone=secure", "", 409)
	call(adminTok, "DELETE", "/api/seats/shared-seat?zone=secure", "", 409)
	// Exclusive seat deletion succeeds and removes seat from ws-a.
	call(adminTok, "DELETE", "/api/seats/ws-a-new?zone=secure", "", 200)
	wsAfterDelete, _ := svc.Workspace("ws-a")
	if slices.Contains(wsAfterDelete.Seats, "ws-a-new") {
		t.Fatalf("expected deleted seat ws-a-new to be removed from ws-a, got %+v", wsAfterDelete.Seats)
	}

	// P2: Config persistence failure during workspace seat creation returns 500 and rolls back seat.
	s.configPath = t.TempDir() // directory path cannot be loaded/saved as nerv.toml
	call(adminTok, "POST", "/api/seats", `{"seat_id":"ws-a-rollback","archetype_id":"backend-dev","zone":"secure","repo_id":"repo-a","delegate":"codex","endpoint_profile":"local-gw","model":"m1","allowed_namespaces":["services/a/**"]}`, 500)
	seatsAfterFail, err := svc.ListSeats(ctx, zone.Secure)
	if err != nil {
		t.Fatal(err)
	}
	if _, leaked := seatsAfterFail["ws-a-rollback"]; leaked {
		t.Fatal("expected seat ws-a-rollback to be rolled back after workspace config save failure")
	}
	s.configPath = ""

	// 5. Workspace /api/agents isolation & role flags.
	agentsViewerBody := call(viewerTok, "GET", "/api/agents?zone=secure", "", 200)
	if strings.Contains(agentsViewerBody, "CASE-WS-B") || strings.Contains(agentsViewerBody, "Beta secret work") || strings.Contains(agentsViewerBody, "exclusive-b") {
		t.Fatalf("other workspace data leaked into /api/agents: %s", agentsViewerBody)
	}
	if !strings.Contains(agentsViewerBody, "CASE-WS-A") {
		t.Fatalf("expected ws-a case in /api/agents: %s", agentsViewerBody)
	}
	var agentsViewer struct {
		CanOperate bool `json:"can_operate_workspace_agents"`
	}
	if err := json.Unmarshal([]byte(agentsViewerBody), &agentsViewer); err != nil || agentsViewer.CanOperate {
		t.Fatalf("viewer should have can_operate_workspace_agents=false, got %+v", agentsViewer)
	}
	var agentsOp struct {
		CanOperate bool `json:"can_operate_workspace_agents"`
	}
	if err := json.Unmarshal([]byte(call(operatorTok, "GET", "/api/agents?zone=secure", "", 200)), &agentsOp); err != nil || !agentsOp.CanOperate {
		t.Fatalf("operator should have can_operate_workspace_agents=true, got %+v", agentsOp)
	}

	// 6. Workspace /api/telemetry/usage isolation.
	usageBody := call(viewerTok, "GET", "/api/telemetry/usage?zone=secure", "", 200)
	if strings.Contains(usageBody, "CASE-WS-B") || strings.Contains(usageBody, "exclusive-b") {
		t.Fatalf("other workspace data leaked into /api/telemetry/usage: %s", usageBody)
	}
	if !strings.Contains(usageBody, "CASE-WS-A") || !strings.Contains(usageBody, "exclusive-a") {
		t.Fatalf("expected ws-a usage data in /api/telemetry/usage: %s", usageBody)
	}
}
