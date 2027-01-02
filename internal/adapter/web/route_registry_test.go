package web

import (
	"net/http"
	"strings"
	"testing"
)

func TestRouteRegistryInvariants(t *testing.T) {
	t.Parallel()
	specs := HTTPRouteSpecs()
	if len(specs) < 100 {
		t.Fatalf("expected at least 100 HTTP route specs, got %d", len(specs))
	}

	seen := make(map[string]bool, len(specs))
	var caseMutCount, releaseMutCount int
	for _, spec := range specs {
		pattern := spec.Pattern()
		if pattern == "" {
			t.Fatalf("empty route pattern in spec %+v", spec)
		}
		if seen[pattern] {
			t.Fatalf("duplicate route pattern %q", pattern)
		}
		seen[pattern] = true
		if !spec.ZoneScope.Valid() {
			t.Errorf("route %q has invalid ZoneScope %q", pattern, spec.ZoneScope)
		}
		if !spec.WorkspaceScope.Valid() {
			t.Errorf("route %q has invalid WorkspaceScope %q", pattern, spec.WorkspaceScope)
		}
		if strings.HasPrefix(spec.Path, "/api/") && !spec.AuthRequired {
			t.Errorf("API route %q must have AuthRequired=true", pattern)
		}
		if spec.Method != "" {
			wantMutates := spec.Method == http.MethodPost || spec.Method == http.MethodPut || spec.Method == http.MethodDelete || spec.Method == http.MethodPatch
			if spec.Mutates != wantMutates {
				t.Errorf("route %q: Mutates=%v, want %v for method %s", pattern, spec.Mutates, wantMutates, spec.Method)
			}
		}
		lookedUp, ok := LookupRouteSpec(pattern)
		if !ok {
			t.Errorf("LookupRouteSpec(%q) returned false", pattern)
		}
		if lookedUp.WorkspaceScope != spec.WorkspaceScope || lookedUp.ZoneScope != spec.ZoneScope {
			t.Errorf("LookupRouteSpec(%q) mismatch: got %+v, want %+v", pattern, lookedUp, spec)
		}
		switch spec.WorkspaceScope {
		case WorkspaceScopeCaseMutation:
			caseMutCount++
			if !isWorkspaceCaseMutationPattern(pattern) {
				t.Errorf("isWorkspaceCaseMutationPattern(%q) = false, want true", pattern)
			}
			if isWorkspaceReleaseMutationPattern(pattern) {
				t.Errorf("isWorkspaceReleaseMutationPattern(%q) = true for case mutation", pattern)
			}
		case WorkspaceScopeReleaseMutation:
			releaseMutCount++
			if !isWorkspaceReleaseMutationPattern(pattern) {
				t.Errorf("isWorkspaceReleaseMutationPattern(%q) = false, want true", pattern)
			}
			if isWorkspaceCaseMutationPattern(pattern) {
				t.Errorf("isWorkspaceCaseMutationPattern(%q) = true for release mutation", pattern)
			}
		default:
			if isWorkspaceCaseMutationPattern(pattern) {
				t.Errorf("isWorkspaceCaseMutationPattern(%q) = true for scope %q", pattern, spec.WorkspaceScope)
			}
			if isWorkspaceReleaseMutationPattern(pattern) {
				t.Errorf("isWorkspaceReleaseMutationPattern(%q) = true for scope %q", pattern, spec.WorkspaceScope)
			}
		}
	}

	if caseMutCount < 15 {
		t.Errorf("expected >= 15 case mutation routes, got %d", caseMutCount)
	}
	if releaseMutCount < 10 {
		t.Errorf("expected >= 10 release mutation routes, got %d", releaseMutCount)
	}
	if isWorkspaceCaseMutationPattern("POST /api/does-not-exist") {
		t.Errorf("unknown route should not match case mutation")
	}
	if isWorkspaceReleaseMutationPattern("POST /api/does-not-exist") {
		t.Errorf("unknown route should not match release mutation")
	}
}

func TestRouteSpecEnumValidation(t *testing.T) {
	t.Parallel()
	if ZoneScope("").Valid() || ZoneScope("invalid").Valid() {
		t.Fatalf("expected invalid ZoneScope to return false")
	}
	if WorkspaceScope("").Valid() || WorkspaceScope("invalid").Valid() {
		t.Fatalf("expected invalid WorkspaceScope to return false")
	}
	if WorkspaceRole("").Valid() || WorkspaceRole("superuser").Valid() {
		t.Fatalf("expected invalid WorkspaceRole to return false")
	}
	for _, r := range []WorkspaceRole{WorkspaceRoleViewer, WorkspaceRoleOperator, WorkspaceRoleAdmin} {
		if !r.Valid() {
			t.Fatalf("expected WorkspaceRole(%q).Valid() == true", r)
		}
	}
	if !WorkspaceRoleAdmin.Allows(WorkspaceRoleAdmin) || !WorkspaceRoleAdmin.Allows(WorkspaceRoleOperator) || !WorkspaceRoleAdmin.Allows(WorkspaceRoleViewer) {
		t.Fatalf("admin role must satisfy all workspace role levels")
	}
	if WorkspaceRoleOperator.Allows(WorkspaceRoleAdmin) || !WorkspaceRoleOperator.Allows(WorkspaceRoleOperator) || !WorkspaceRoleOperator.Allows(WorkspaceRoleViewer) {
		t.Fatalf("operator role hierarchy mismatch")
	}
	if WorkspaceRoleViewer.Allows(WorkspaceRoleOperator) || WorkspaceRoleViewer.Allows(WorkspaceRoleAdmin) || !WorkspaceRoleViewer.Allows(WorkspaceRoleViewer) {
		t.Fatalf("viewer role hierarchy mismatch")
	}
	if WorkspaceRole("unknown").Allows(WorkspaceRoleViewer) {
		t.Fatalf("unknown role must never satisfy viewer requirement")
	}
	if got := (RouteSpec{Method: "", Path: "/"}).Pattern(); got != "/" {
		t.Fatalf("Pattern() for root route = %q, want %q", got, "/")
	}
	if got := (RouteSpec{Method: http.MethodGet, Path: "/api/cases"}).Pattern(); got != "GET /api/cases" {
		t.Fatalf("Pattern() for API route = %q, want %q", got, "GET /api/cases")
	}
}

func TestRouteSpecDeclarativeWorkspacePolicy(t *testing.T) {
	t.Parallel()
	cases := []struct {
		pattern     string
		wantRole    WorkspaceRole
		wantZone    ZoneScope
		wantHandler bool
	}{
		{"GET /api/menus", WorkspaceRoleViewer, ZoneScopeZoneParam, true},
		{"GET /api/inbox", WorkspaceRoleViewer, ZoneScopeZoneParam, true},
		{"GET /api/inbox/proposal-defaults", WorkspaceRoleAdmin, ZoneScopeZoneParam, true},
		{"GET /api/workspace/config", WorkspaceRoleAdmin, ZoneScopeSecureOnly, true},
		{"PUT /api/workspaces", WorkspaceRoleAdmin, ZoneScopeSecureOnly, true},
		{"POST /api/workspace/sync-issues", WorkspaceRoleOperator, ZoneScopeZoneParam, true},
		{"POST /api/seats/{seatID}/ask", WorkspaceRoleOperator, ZoneScopeZoneParam, true},
		{"POST /api/decisions/ask", WorkspaceRoleOperator, ZoneScopeSecureOnly, true},
		{"POST /api/decisions/evidence", WorkspaceRoleAdmin, ZoneScopeSecureOnly, true},
		{"POST /api/decisions/resolve", WorkspaceRoleAdmin, ZoneScopeSecureOnly, true},
		{"POST /api/releases/{releaseID}/rollback", WorkspaceRoleAdmin, ZoneScopeSecureOnly, false},
		{"POST /api/releases/{releaseID}/tests", WorkspaceRoleOperator, ZoneScopeZoneParam, false},
	}
	for _, tc := range cases {
		spec, ok := LookupRouteSpec(tc.pattern)
		if !ok {
			t.Fatalf("LookupRouteSpec(%q) not found", tc.pattern)
		}
		if spec.MinWorkspaceRole != tc.wantRole {
			t.Errorf("%s: MinWorkspaceRole=%q, want %q", tc.pattern, spec.MinWorkspaceRole, tc.wantRole)
		}
		if spec.EffectiveWorkspaceZoneScope() != tc.wantZone {
			t.Errorf("%s: EffectiveWorkspaceZoneScope()=%q, want %q", tc.pattern, spec.EffectiveWorkspaceZoneScope(), tc.wantZone)
		}
		if (spec.WorkspaceHandler != nil) != tc.wantHandler {
			t.Errorf("%s: WorkspaceHandler!=nil is %v, want %v", tc.pattern, spec.WorkspaceHandler != nil, tc.wantHandler)
		}
	}
}
