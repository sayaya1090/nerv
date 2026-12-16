package web

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"path/filepath"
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

type webWsAssignStubDelegate struct{}

func (webWsAssignStubDelegate) Name() string        { return "claude" }
func (webWsAssignStubDelegate) ModelFamily() string { return "claude" }
func (webWsAssignStubDelegate) TemplateCapabilities() []archetype.Capability {
	return []archetype.Capability{archetype.CapRepoRead, archetype.CapCellWrite}
}
func (webWsAssignStubDelegate) Probe(context.Context) (port.ProbeResult, error) {
	return port.ProbeResult{Delegate: "claude", Healthy: true}, nil
}
func (webWsAssignStubDelegate) Consult(context.Context, port.ConsultRequest) (port.RunOutput, error) {
	return port.RunOutput{}, nil
}
func (webWsAssignStubDelegate) Execute(context.Context, port.ExecuteRequest) (port.RunOutput, error) {
	return port.RunOutput{}, nil
}
func (webWsAssignStubDelegate) Verify(context.Context, port.VerifyRequest) (port.RunOutput, error) {
	return port.RunOutput{}, nil
}
func (webWsAssignStubDelegate) Interrupt(context.Context, string) error { return nil }

func TestAssignCaseWorkspaceAPI_AuthScopeAndReplay(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	store, err := jsonl.New(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	svc := app.NewService(store, nil).
		WithExecutionEngine(nil, nil, map[string]port.DelegateAdapter{"claude": webWsAssignStubDelegate{}}).
		WithEndpointAuthAvailability(func(zone.EndpointProfile) bool { return true })
	ep := zone.EndpointProfile{Name: "ep-test", BaseURL: "https://api.example.com", Zone: zone.Secure, ApprovedForSecure: true, Harnesses: []string{"claude"}, Capabilities: []string{"file_edit", "shell_exec", "test_run", "git_ops"}}
	if err := svc.ProvisionSeat(ctx, archetype.Seat{
		SeatID:          "seat-a",
		ArchetypeID:     archetype.CodeReadWrite,
		Zone:            zone.Secure,
		Delegate:          "claude",
		EndpointProfile:   ep.Name,
		AllowedNamespaces: []string{"nerv"},
	}, ep); err != nil {
		t.Fatal(err)
	}
	if err := svc.ApplyRuntimeConfig(app.RuntimeConfigBundle{
		Workspaces: map[string]workspace.Workspace{
			"nerv":  {ID: "nerv", Name: "NERV", Seats: []string{"seat-a"}},
			"other": {ID: "other", Name: "Other"},
		},
	}); err != nil {
		t.Fatal(err)
	}
	if _, err := svc.OpenCaseWithOptions(ctx, app.OpenCaseOptions{
		ID:           "CASE-1",
		Goal:         "Unassigned case via API",
		Zone:         zone.Secure,
		AssignedSeat: "seat-a",
		MaxMinutes:   30,
		MaxCostUSD:   5.0,
	}); err != nil {
		t.Fatal(err)
	}

	s, err := NewServer(svc, store, Config{
		SessionToken: "node-manager-secret",
		UserFile:     filepath.Join(t.TempDir(), "users.json"),
	})
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()

	memberGrant := userGrant{
		Issuer:         localIssuer,
		Subject:        "ws-admin",
		Role:           "member",
		Scope:          zone.Secure,
		WorkspaceRoles: map[string]string{"nerv": "admin"},
	}
	if err := s.users.update(memberGrant, false); err != nil {
		t.Fatal(err)
	}
	s.users.mu.Lock()
	memberToken, err := s.users.sessionLocked(ctx, memberGrant, time.Now().Add(time.Hour))
	s.users.mu.Unlock()
	if err != nil {
		t.Fatal(err)
	}

	// 1. Workspace member (even workspace admin) cannot assign case workspaces.
	{
		req := httptest.NewRequest("POST", "https://localhost/api/cases/CASE-1/workspace", strings.NewReader(`{"workspace_id":"nerv"}`))
		req.Header.Set("Origin", "https://localhost")
		req.Header.Set("X-Nerv-Workspace", "nerv")
		req.AddCookie(&http.Cookie{Name: "nerv_sso", Value: memberToken})
		w := httptest.NewRecorder()
		s.ServeHTTP(w, req)
		if w.Code != http.StatusForbidden && w.Code != http.StatusNotFound {
			t.Fatalf("expected member call to be blocked (403/404), got %d %s", w.Code, w.Body.String())
		}
	}

	// 2. Node-wide GET /api/cases exposes workspaces & can_assign_case_workspace for node manager.
	{
		req := httptest.NewRequest("GET", "https://localhost/api/cases?zone=secure", nil)
		req.Header.Set("Authorization", "Bearer node-manager-secret")
		w := httptest.NewRecorder()
		s.ServeHTTP(w, req)
		if w.Code != http.StatusOK {
			t.Fatalf("GET /api/cases: %d %s", w.Code, w.Body.String())
		}
		var payload struct {
			CanAssign  bool `json:"can_assign_case_workspace"`
			Workspaces []struct {
				WorkspaceID string `json:"workspace_id"`
			} `json:"workspaces"`
		}
		if err := json.Unmarshal(w.Body.Bytes(), &payload); err != nil {
			t.Fatal(err)
		}
		if !payload.CanAssign || len(payload.Workspaces) != 2 {
			t.Fatalf("expected can_assign_case_workspace=true and 2 workspaces, got %+v", payload)
		}
	}

	// 3. Node manager assigns CASE-1 to workspace "nerv" in node-wide mode.
	{
		req := httptest.NewRequest("POST", "https://localhost/api/cases/CASE-1/workspace", strings.NewReader(`{"workspace_id":"nerv"}`))
		req.Header.Set("Origin", "https://localhost")
		req.Header.Set("Authorization", "Bearer node-manager-secret")
		w := httptest.NewRecorder()
		s.ServeHTTP(w, req)
		if w.Code != http.StatusOK {
			t.Fatalf("POST /api/cases/CASE-1/workspace: %d %s", w.Code, w.Body.String())
		}
		var resp struct {
			WorkspaceID string `json:"workspace_id"`
		}
		if err := json.Unmarshal(w.Body.Bytes(), &resp); err != nil {
			t.Fatal(err)
		}
		if resp.WorkspaceID != "nerv" {
			t.Fatalf("expected workspace_id=nerv, got %q", resp.WorkspaceID)
		}
	}

	// 4. Assigned case is now visible in workspace-scoped GET /api/cases for "nerv".
	{
		req := httptest.NewRequest("GET", "https://localhost/api/cases?zone=secure", nil)
		req.Header.Set("X-Nerv-Workspace", "nerv")
		req.AddCookie(&http.Cookie{Name: "nerv_sso", Value: memberToken})
		w := httptest.NewRecorder()
		s.ServeHTTP(w, req)
		if w.Code != http.StatusOK {
			t.Fatalf("workspace GET /api/cases: %d %s", w.Code, w.Body.String())
		}
		if !strings.Contains(w.Body.String(), "CASE-1") {
			t.Fatalf("expected CASE-1 to appear in nerv workspace cases, got: %s", w.Body.String())
		}
	}

	// 5. Overwriting to another workspace is rejected with 400.
	{
		req := httptest.NewRequest("POST", "https://localhost/api/cases/CASE-1/workspace", strings.NewReader(`{"workspace_id":"other"}`))
		req.Header.Set("Origin", "https://localhost")
		req.Header.Set("Authorization", "Bearer node-manager-secret")
		w := httptest.NewRecorder()
		s.ServeHTTP(w, req)
		if w.Code != http.StatusBadRequest {
			t.Fatalf("expected 400 when overwriting existing workspace, got %d %s", w.Code, w.Body.String())
		}
	}
}
