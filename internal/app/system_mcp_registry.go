package app

import (
	"context"
	"encoding/json"
	"fmt"
	"slices"

	"github.com/sayaya1090/nerv/internal/core/archetype"
	"github.com/sayaya1090/nerv/internal/core/zone"
)

// SystemMCPZoneScope declares the security zone boundary enforced by a system MCP tool.
type SystemMCPZoneScope string

const (
	// SystemMCPZoneAny allows invocation from both open and secure zones
	// (individual handlers still enforce resource-level zone boundaries).
	SystemMCPZoneAny SystemMCPZoneScope = "any"
	// SystemMCPZoneSecureOnly restricts invocation strictly to secure-zone seats.
	SystemMCPZoneSecureOnly SystemMCPZoneScope = "secure_only"
)

// Valid reports whether z is a recognized SystemMCPZoneScope enum value.
func (z SystemMCPZoneScope) Valid() bool {
	switch z {
	case SystemMCPZoneAny, SystemMCPZoneSecureOnly:
		return true
	default:
		return false
	}
}

// SystemMCPHandlerFunc executes a registered system MCP tool after registry-level
// zone and mutation-role checks have succeeded.
type SystemMCPHandlerFunc func(s *Service, ctx context.Context, st archetype.Seat, args json.RawMessage) (any, error)

// SystemMCPToolSpec declaratively registers a system MCP tool, its security zone
// boundary, whether it mutates state (denying workspace viewer callers), and its handler.
type SystemMCPToolSpec struct {
	Name      string
	ZoneScope SystemMCPZoneScope
	Mutates   bool
	Handler   SystemMCPHandlerFunc
}

var systemMCPToolSpecs = []SystemMCPToolSpec{
	// System documentation & UI guidance
	{
		Name:      "nerv_system_guide",
		ZoneScope: SystemMCPZoneAny,
		Mutates:   false,
		Handler:   func(s *Service, _ context.Context, _ archetype.Seat, args json.RawMessage) (any, error) { return s.mcpSystemGuide(args) },
	},
	{
		Name:      "nerv_ui_guide",
		ZoneScope: SystemMCPZoneAny,
		Mutates:   false,
		Handler:   func(s *Service, ctx context.Context, _ archetype.Seat, args json.RawMessage) (any, error) { return s.mcpUIGuide(ctx, args) },
	},
	{
		Name:      "nerv_render_diagram",
		ZoneScope: SystemMCPZoneAny,
		Mutates:   false,
		Handler:   func(s *Service, ctx context.Context, _ archetype.Seat, args json.RawMessage) (any, error) { return s.mcpRenderDiagram(ctx, args) },
	},

	// Workspace & runtime inspection
	{
		Name:      "nerv_workspace_overview",
		ZoneScope: SystemMCPZoneAny,
		Mutates:   false,
		Handler:   func(s *Service, ctx context.Context, st archetype.Seat, _ json.RawMessage) (any, error) { return s.mcpWorkspaceOverview(ctx, st) },
	},
	{
		Name:      "nerv_runtime_overview",
		ZoneScope: SystemMCPZoneAny,
		Mutates:   false,
		Handler:   (*Service).mcpRuntimeOverview,
	},

	// Case & issue inspection
	{
		Name:      "nerv_case_overview",
		ZoneScope: SystemMCPZoneAny,
		Mutates:   false,
		Handler:   (*Service).mcpCaseOverview,
	},

	// Release inspection & mutations
	{
		Name:      "nerv_release_overview",
		ZoneScope: SystemMCPZoneAny,
		Mutates:   false,
		Handler:   (*Service).mcpReleaseOverview,
	},
	{
		Name:      "nerv_release_update_plan",
		ZoneScope: SystemMCPZoneSecureOnly,
		Mutates:   true,
		Handler:   (*Service).mcpReleaseUpdatePlan,
	},
	{
		Name:      "nerv_release_update_milestone",
		ZoneScope: SystemMCPZoneSecureOnly,
		Mutates:   true,
		Handler:   (*Service).mcpReleaseUpdateMilestone,
	},
	{
		Name:      "nerv_release_request_deploy",
		ZoneScope: SystemMCPZoneSecureOnly,
		Mutates:   true,
		Handler:   (*Service).mcpReleaseRequestDeploy,
	},
	{
		Name:      "nerv_release_request_waive",
		ZoneScope: SystemMCPZoneSecureOnly,
		Mutates:   true,
		Handler:   (*Service).mcpReleaseRequestWaive,
	},

	// Artifact hub inspection & mutations
	{
		Name:      "nerv_hub_overview",
		ZoneScope: SystemMCPZoneAny,
		Mutates:   false,
		Handler:   (*Service).mcpHubOverview,
	},
	{
		Name:      "nerv_hub_request_declassify",
		ZoneScope: SystemMCPZoneSecureOnly,
		Mutates:   true,
		Handler:   (*Service).mcpHubRequestDeclassify,
	},
	{
		Name:      "nerv_hub_publish_artifact",
		ZoneScope: SystemMCPZoneAny,
		Mutates:   true,
		Handler:   (*Service).mcpHubPublishArtifact,
	},

	// GitHub / GitLab connectors
	{
		Name:      "nerv_github_issue_comment",
		ZoneScope: SystemMCPZoneSecureOnly,
		Mutates:   true,
		Handler:   (*Service).mcpGitHubIssueComment,
	},
	{
		Name:      "nerv_github_issue_update",
		ZoneScope: SystemMCPZoneSecureOnly,
		Mutates:   true,
		Handler:   (*Service).mcpGitHubIssueUpdate,
	},
	{
		Name:      "nerv_github_pr_inspect",
		ZoneScope: SystemMCPZoneAny,
		Mutates:   false,
		Handler:   (*Service).mcpGitHubPRInspect,
	},
	{
		Name:      "nerv_github_pr_review",
		ZoneScope: SystemMCPZoneSecureOnly,
		Mutates:   true,
		Handler:   (*Service).mcpGitHubPRReview,
	},
	{
		Name:      "nerv_gitlab_issue_comment",
		ZoneScope: SystemMCPZoneSecureOnly,
		Mutates:   true,
		Handler:   (*Service).mcpGitLabIssueComment,
	},
	{
		Name:      "nerv_gitlab_issue_update",
		ZoneScope: SystemMCPZoneSecureOnly,
		Mutates:   true,
		Handler:   (*Service).mcpGitLabIssueUpdate,
	},
	{
		Name:      "nerv_gitlab_mr_inspect",
		ZoneScope: SystemMCPZoneAny,
		Mutates:   false,
		Handler:   (*Service).mcpGitLabMRInspect,
	},
	{
		Name:      "nerv_gitlab_mr_review",
		ZoneScope: SystemMCPZoneSecureOnly,
		Mutates:   true,
		Handler:   (*Service).mcpGitLabMRReview,
	},

	// External documentation & observability connectors
	{
		Name:      "nerv_confluence_search",
		ZoneScope: SystemMCPZoneAny,
		Mutates:   false,
		Handler:   (*Service).mcpConfluenceSearch,
	},
	{
		Name:      "nerv_confluence_read",
		ZoneScope: SystemMCPZoneAny,
		Mutates:   false,
		Handler:   (*Service).mcpConfluenceRead,
	},
	{
		Name:      "nerv_confluence_publish",
		ZoneScope: SystemMCPZoneSecureOnly,
		Mutates:   true,
		Handler:   (*Service).mcpConfluencePublish,
	},
	{
		Name:      "nerv_prometheus_query",
		ZoneScope: SystemMCPZoneAny,
		Mutates:   false,
		Handler:   (*Service).mcpPrometheusQuery,
	},
}

var systemMCPToolRegistry map[string]SystemMCPToolSpec

func init() {
	systemMCPToolRegistry = make(map[string]SystemMCPToolSpec, len(systemMCPToolSpecs))
	for _, spec := range systemMCPToolSpecs {
		if spec.Name == "" {
			panic("system_mcp_registry: empty tool name")
		}
		if !spec.ZoneScope.Valid() {
			panic(fmt.Sprintf("system_mcp_registry: invalid ZoneScope %q for tool %q", spec.ZoneScope, spec.Name))
		}
		if spec.Handler == nil {
			panic(fmt.Sprintf("system_mcp_registry: nil handler for tool %q", spec.Name))
		}
		if _, dup := systemMCPToolRegistry[spec.Name]; dup {
			panic(fmt.Sprintf("system_mcp_registry: duplicate tool name %q", spec.Name))
		}
		systemMCPToolRegistry[spec.Name] = spec
	}
}

// SystemMCPToolSpecs returns a copy of all registered system MCP tool specifications.
func SystemMCPToolSpecs() []SystemMCPToolSpec {
	return slices.Clone(systemMCPToolSpecs)
}

// LookupSystemMCPToolSpec returns the registered SystemMCPToolSpec for name.
func LookupSystemMCPToolSpec(name string) (SystemMCPToolSpec, bool) {
	spec, ok := systemMCPToolRegistry[name]
	return spec, ok
}

// handleSystemMCP dispatches NERV system specification, operational inspection,
// and safe mutation tools exposed on the per-worker `nerv` MCP server via the
// declarative SystemMCPToolSpec registry. It returns (result, handled, err).
func (s *Service) handleSystemMCP(ctx context.Context, st archetype.Seat, method string, args json.RawMessage) (any, bool, error) {
	spec, ok := LookupSystemMCPToolSpec(method)
	if !ok {
		return nil, false, nil
	}
	if spec.ZoneScope == SystemMCPZoneSecureOnly && st.Zone != zone.Secure {
		return nil, true, zone.ErrZoneWriteDownDenied
	}
	if spec.Mutates {
		if _, role, scoped := s.mcpScopedWorkspace(ctx); scoped && role.IsReadOnly() {
			return nil, true, fmt.Errorf("viewer role cannot invoke mutating tool %q", spec.Name)
		}
	}
	res, err := spec.Handler(s, ctx, st, args)
	return res, true, err
}
