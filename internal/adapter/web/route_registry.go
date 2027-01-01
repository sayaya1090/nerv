package web

import (
	"fmt"
	"net/http"
)

// ZoneScope declares the security zone boundary enforced by an HTTP route.
type ZoneScope string

const (
	ZoneScopeSecureOnly ZoneScope = "secure_only"
	ZoneScopeZoneParam  ZoneScope = "zone_param"
	ZoneScopeOpenOnly   ZoneScope = "open_only"
	ZoneScopePublic     ZoneScope = "public"
)

// Valid reports whether z is a recognized ZoneScope enum value.
func (z ZoneScope) Valid() bool {
	switch z {
	case ZoneScopeSecureOnly, ZoneScopeZoneParam, ZoneScopeOpenOnly, ZoneScopePublic:
		return true
	default:
		return false
	}
}

// WorkspaceScope declares how an HTTP route participates in workspace isolation.
type WorkspaceScope string

const (
	// WorkspaceScopeNodeOnly marks node-global, bootstrap, webhook, or external routes
	// that are intentionally outside workspace-scoped dispatch.
	WorkspaceScopeNodeOnly WorkspaceScope = "node_only"
	// WorkspaceScopeRead marks read-only workspace-scoped endpoints served by workspaces*.go.
	WorkspaceScopeRead WorkspaceScope = "read"
	// WorkspaceScopeCaseMutation marks case mutation endpoints automatically delegated
	// by serveWorkspaceMuxDelegation after workspace operator verification.
	WorkspaceScopeCaseMutation WorkspaceScope = "case_mutation"
	// WorkspaceScopeReleaseMutation marks release mutation endpoints automatically delegated
	// by serveWorkspaceMuxDelegation after workspace role/ownership verification.
	WorkspaceScopeReleaseMutation WorkspaceScope = "release_mutation"
	// WorkspaceScopeCustom marks workspace-scoped endpoints with bespoke role/ownership
	// handling in workspaces*.go.
	WorkspaceScopeCustom WorkspaceScope = "custom"
)

// Valid reports whether w is a recognized WorkspaceScope enum value.
func (w WorkspaceScope) Valid() bool {
	switch w {
	case WorkspaceScopeNodeOnly, WorkspaceScopeRead, WorkspaceScopeCaseMutation, WorkspaceScopeReleaseMutation, WorkspaceScopeCustom:
		return true
	default:
		return false
	}
}

// WorkspaceRole declares the minimum workspace role required to invoke a workspace-scoped route.
type WorkspaceRole string

const (
	WorkspaceRoleNone     WorkspaceRole = ""
	WorkspaceRoleViewer   WorkspaceRole = "viewer"
	WorkspaceRoleOperator WorkspaceRole = "operator"
	WorkspaceRoleAdmin    WorkspaceRole = "admin"
)

// Valid reports whether r is a recognized non-empty WorkspaceRole enum value.
func (r WorkspaceRole) Valid() bool {
	switch r {
	case WorkspaceRoleViewer, WorkspaceRoleOperator, WorkspaceRoleAdmin:
		return true
	default:
		return false
	}
}

func (r WorkspaceRole) rank() int {
	switch r {
	case WorkspaceRoleViewer:
		return 1
	case WorkspaceRoleOperator:
		return 2
	case WorkspaceRoleAdmin:
		return 3
	default:
		return 0
	}
}

// Allows reports whether caller role r satisfies the minimum required role minRole.
func (r WorkspaceRole) Allows(minRole WorkspaceRole) bool {
	if minRole == WorkspaceRoleNone {
		return true
	}
	return r.rank() > 0 && r.rank() >= minRole.rank()
}

// WorkspaceHandlerFunc handles a workspace-scoped HTTP request after serveWorkspace
// has verified workspace membership, MinWorkspaceRole, and EffectiveWorkspaceZoneScope.
type WorkspaceHandlerFunc func(*Server, http.ResponseWriter, *http.Request, workspaceRequestContext)

// RouteSpec is the single source of truth for HTTP route registration,
// workspace isolation classification, declarative workspace role/zone enforcement,
// and surface security audits.
type RouteSpec struct {
	Method             string
	Path               string
	ZoneScope          ZoneScope
	WorkspaceZoneScope ZoneScope
	AuthRequired       bool
	Mutates            bool
	WorkspaceScope     WorkspaceScope
	MinWorkspaceRole   WorkspaceRole
	Handler            http.HandlerFunc
	WorkspaceHandler   WorkspaceHandlerFunc
}

// EffectiveWorkspaceZoneScope returns the zone boundary enforced by workspace middleware.
// When WorkspaceZoneScope is unset, it inherits ZoneScope.
func (r RouteSpec) EffectiveWorkspaceZoneScope() ZoneScope {
	if r.WorkspaceZoneScope != "" {
		return r.WorkspaceZoneScope
	}
	return r.ZoneScope
}

// Pattern returns the net/http ServeMux registration pattern (e.g. "GET /api/cases" or "/").
func (r RouteSpec) Pattern() string {
	if r.Method == "" {
		return r.Path
	}
	return r.Method + " " + r.Path
}

type routeDef struct {
	spec RouteSpec
	bind func(*Server) http.HandlerFunc
}

var httpRouteDefs = []routeDef{
	// Health & Authentication
	{
		spec: RouteSpec{Method: http.MethodGet, Path: "/healthz", ZoneScope: ZoneScopePublic, AuthRequired: false, Mutates: false, WorkspaceScope: WorkspaceScopeNodeOnly},
		bind: func(s *Server) http.HandlerFunc { return s.handleHealthz },
	},
	{
		spec: RouteSpec{Method: http.MethodGet, Path: "/auth/options", ZoneScope: ZoneScopePublic, AuthRequired: false, Mutates: false, WorkspaceScope: WorkspaceScopeNodeOnly},
		bind: func(s *Server) http.HandlerFunc { return s.handleAuthOptions },
	},
	{
		spec: RouteSpec{Method: http.MethodPost, Path: "/auth/password", ZoneScope: ZoneScopePublic, AuthRequired: false, Mutates: true, WorkspaceScope: WorkspaceScopeNodeOnly},
		bind: func(s *Server) http.HandlerFunc { return s.localPassword },
	},
	{
		spec: RouteSpec{Method: http.MethodPost, Path: "/auth/recover", ZoneScope: ZoneScopePublic, AuthRequired: false, Mutates: true, WorkspaceScope: WorkspaceScopeNodeOnly},
		bind: func(s *Server) http.HandlerFunc { return s.localPassword },
	},
	{
		spec: RouteSpec{Method: http.MethodGet, Path: "/auth/login", ZoneScope: ZoneScopePublic, AuthRequired: false, Mutates: false, WorkspaceScope: WorkspaceScopeNodeOnly},
		bind: func(s *Server) http.HandlerFunc { return s.login },
	},
	{
		spec: RouteSpec{Method: http.MethodGet, Path: "/auth/callback", ZoneScope: ZoneScopePublic, AuthRequired: false, Mutates: false, WorkspaceScope: WorkspaceScopeNodeOnly},
		bind: func(s *Server) http.HandlerFunc { return s.callback },
	},
	{
		spec: RouteSpec{Method: http.MethodPost, Path: "/api/logout", ZoneScope: ZoneScopeZoneParam, AuthRequired: true, Mutates: true, WorkspaceScope: WorkspaceScopeCustom},
		bind: func(s *Server) http.HandlerFunc { return s.logout },
	},

	// Zero-Config Setup & Workspace Provisioning
	{
		spec: RouteSpec{Method: http.MethodGet, Path: "/api/setup/status", ZoneScope: ZoneScopePublic, AuthRequired: true, Mutates: false, WorkspaceScope: WorkspaceScopeNodeOnly},
		bind: func(s *Server) http.HandlerFunc { return s.handleSetupStatus },
	},
	{
		spec: RouteSpec{Method: http.MethodPost, Path: "/api/setup/unlock", ZoneScope: ZoneScopePublic, AuthRequired: true, Mutates: true, WorkspaceScope: WorkspaceScopeNodeOnly},
		bind: func(s *Server) http.HandlerFunc { return s.handleSetupUnlock },
	},
	{
		spec: RouteSpec{Method: http.MethodGet, Path: "/api/setup/discover", ZoneScope: ZoneScopeSecureOnly, AuthRequired: true, Mutates: false, WorkspaceScope: WorkspaceScopeNodeOnly},
		bind: func(s *Server) http.HandlerFunc { return s.handleSetupDiscover },
	},
	{
		spec: RouteSpec{Method: http.MethodPost, Path: "/api/setup/analyze", ZoneScope: ZoneScopeSecureOnly, AuthRequired: true, Mutates: true, WorkspaceScope: WorkspaceScopeNodeOnly},
		bind: func(s *Server) http.HandlerFunc { return s.handleSetupAnalyze },
	},
	{
		spec: RouteSpec{Method: http.MethodPost, Path: "/api/setup/chat", ZoneScope: ZoneScopeSecureOnly, AuthRequired: true, Mutates: true, WorkspaceScope: WorkspaceScopeNodeOnly},
		bind: func(s *Server) http.HandlerFunc { return s.handleSetupChat },
	},
	{
		spec: RouteSpec{Method: http.MethodPost, Path: "/api/setup/apply", ZoneScope: ZoneScopeSecureOnly, AuthRequired: true, Mutates: true, WorkspaceScope: WorkspaceScopeNodeOnly},
		bind: func(s *Server) http.HandlerFunc { return s.handleSetupApply },
	},
	{
		spec: RouteSpec{Method: http.MethodPost, Path: "/api/workspaces/provision", ZoneScope: ZoneScopeSecureOnly, AuthRequired: true, Mutates: true, WorkspaceScope: WorkspaceScopeNodeOnly},
		bind: func(s *Server) http.HandlerFunc { return s.handleWorkspaceProvision },
	},

	{
		spec: RouteSpec{Method: http.MethodGet, Path: "/api/setup/capabilities", ZoneScope: ZoneScopeSecureOnly, AuthRequired: true, WorkspaceScope: WorkspaceScopeNodeOnly},
		bind: func(s *Server) http.HandlerFunc { return s.handleSetupCapabilities },
	},
	{
		spec: RouteSpec{Method: http.MethodGet, Path: managementPath, ZoneScope: ZoneScopeSecureOnly, AuthRequired: true, WorkspaceScope: WorkspaceScopeRead, MinWorkspaceRole: WorkspaceRoleAdmin, WorkspaceHandler: (*Server).workspaceManagement},
		bind: func(s *Server) http.HandlerFunc { return s.nodeManagement },
	}, {
		spec: RouteSpec{Method: http.MethodPost, Path: managementPath, ZoneScope: ZoneScopeSecureOnly, AuthRequired: true, Mutates: true, WorkspaceScope: WorkspaceScopeCustom, MinWorkspaceRole: WorkspaceRoleAdmin, WorkspaceHandler: (*Server).workspaceManagement},
		bind: func(s *Server) http.HandlerFunc { return s.nodeManagement },
	}, {
		spec: RouteSpec{Method: http.MethodPost, Path: packagePrefix + "{id}/command", ZoneScope: ZoneScopeSecureOnly, AuthRequired: true, Mutates: true, WorkspaceScope: WorkspaceScopeCustom, MinWorkspaceRole: WorkspaceRoleAdmin, WorkspaceHandler: (*Server).handlePackage},
		bind: func(*Server) http.HandlerFunc {
			return func(w http.ResponseWriter, r *http.Request) { writeJSONError(w, 403, "workspace required") }
		},
	}, {
		spec: RouteSpec{Method: http.MethodGet, Path: packagePrefix + "{id}/{resource}", ZoneScope: ZoneScopeSecureOnly, AuthRequired: true, WorkspaceScope: WorkspaceScopeRead, MinWorkspaceRole: WorkspaceRoleAdmin, WorkspaceHandler: (*Server).handlePackage},
		bind: func(s *Server) http.HandlerFunc {
			return func(w http.ResponseWriter, r *http.Request) {
				s.handlePackage(w, r, workspaceRequestContext{zone: "secure"})
			}
		},
	},
	{
		spec: RouteSpec{Method: http.MethodGet, Path: capabilitiesPath, ZoneScope: ZoneScopeZoneParam, AuthRequired: true, WorkspaceScope: WorkspaceScopeRead, MinWorkspaceRole: WorkspaceRoleViewer, WorkspaceHandler: (*Server).handleWorkspaceCapabilities},
		bind: func(s *Server) http.HandlerFunc {
			return func(w http.ResponseWriter, r *http.Request) { writeJSONError(w, 400, "workspace required") }
		},
	},
	{
		spec: RouteSpec{Method: http.MethodPut, Path: capabilitiesPath, ZoneScope: ZoneScopeSecureOnly, AuthRequired: true, Mutates: true, WorkspaceScope: WorkspaceScopeCustom, MinWorkspaceRole: WorkspaceRoleAdmin, WorkspaceHandler: (*Server).handleWorkspaceCapabilities},
		bind: func(s *Server) http.HandlerFunc {
			return func(w http.ResponseWriter, r *http.Request) { writeJSONError(w, 400, "workspace required") }
		},
	},
	{
		spec: RouteSpec{Method: http.MethodPost, Path: capabilityPreviewPath, ZoneScope: ZoneScopeSecureOnly, AuthRequired: true, Mutates: true, WorkspaceScope: WorkspaceScopeCustom, MinWorkspaceRole: WorkspaceRoleAdmin, WorkspaceHandler: (*Server).previewWorkspaceCapabilities},
		bind: func(s *Server) http.HandlerFunc {
			return func(w http.ResponseWriter, r *http.Request) { writeJSONError(w, 400, "workspace required") }
		},
	},
	{
		spec: RouteSpec{Method: http.MethodPost, Path: "/api/setup/capabilities/preview", ZoneScope: ZoneScopeSecureOnly, AuthRequired: true, Mutates: true, WorkspaceScope: WorkspaceScopeNodeOnly},
		bind: func(s *Server) http.HandlerFunc { return s.handleSetupCapabilities },
	},
	{
		spec: RouteSpec{Method: http.MethodGet, Path: genericStagesPath, ZoneScope: ZoneScopeSecureOnly, AuthRequired: true, WorkspaceScope: WorkspaceScopeRead, MinWorkspaceRole: WorkspaceRoleViewer, WorkspaceHandler: (*Server).genericStage},
		bind: genericStageWithoutWorkspace,
	},
	{
		spec: RouteSpec{Method: http.MethodPost, Path: genericStagesPath, ZoneScope: ZoneScopeSecureOnly, AuthRequired: true, Mutates: true, WorkspaceScope: WorkspaceScopeCustom, MinWorkspaceRole: WorkspaceRoleAdmin, WorkspaceHandler: (*Server).genericStage},
		bind: genericStageWithoutWorkspace,
	},
	// Users, Workspaces, Cluster & Remote Handoffs
	{
		spec: RouteSpec{Method: http.MethodPost, Path: "/api/users/recovery", ZoneScope: ZoneScopeSecureOnly, AuthRequired: true, Mutates: true, WorkspaceScope: WorkspaceScopeNodeOnly},
		bind: func(s *Server) http.HandlerFunc { return s.manageUsers },
	},
	{
		spec: RouteSpec{Method: http.MethodPost, Path: "/api/users/end-sessions", ZoneScope: ZoneScopeSecureOnly, AuthRequired: true, Mutates: true, WorkspaceScope: WorkspaceScopeNodeOnly},
		bind: func(s *Server) http.HandlerFunc { return s.manageUsers },
	},
	{
		spec: RouteSpec{Method: http.MethodGet, Path: "/api/users", ZoneScope: ZoneScopeSecureOnly, AuthRequired: true, Mutates: false, WorkspaceScope: WorkspaceScopeNodeOnly},
		bind: func(s *Server) http.HandlerFunc { return s.manageUsers },
	},
	{
		spec: RouteSpec{Method: http.MethodPut, Path: "/api/users", ZoneScope: ZoneScopeSecureOnly, AuthRequired: true, Mutates: true, WorkspaceScope: WorkspaceScopeNodeOnly},
		bind: func(s *Server) http.HandlerFunc { return s.manageUsers },
	},
	{
		spec: RouteSpec{Method: http.MethodDelete, Path: "/api/users", ZoneScope: ZoneScopeSecureOnly, AuthRequired: true, Mutates: true, WorkspaceScope: WorkspaceScopeNodeOnly},
		bind: func(s *Server) http.HandlerFunc { return s.manageUsers },
	},
	{
		spec: RouteSpec{
			Method: http.MethodPut, Path: "/api/workspaces",
			ZoneScope: ZoneScopeSecureOnly, AuthRequired: true, Mutates: true,
			WorkspaceScope: WorkspaceScopeCustom, MinWorkspaceRole: WorkspaceRoleAdmin,
			WorkspaceHandler: func(s *Server, w http.ResponseWriter, r *http.Request, wc workspaceRequestContext) {
				s.saveWorkspaceScoped(w, r, wc.current.ID)
			},
		},
		bind: func(s *Server) http.HandlerFunc { return s.saveWorkspace },
	},
	{
		spec: RouteSpec{
			Method: http.MethodGet, Path: "/api/workspace/projects",
			ZoneScope: ZoneScopeSecureOnly, AuthRequired: true, Mutates: false,
			WorkspaceScope: WorkspaceScopeRead, MinWorkspaceRole: WorkspaceRoleViewer,
			WorkspaceHandler: func(s *Server, w http.ResponseWriter, r *http.Request, wc workspaceRequestContext) {
				s.workspaceProjects(w, r, wc.current)
			},
		},
		bind: func(s *Server) http.HandlerFunc { return s.serveWorkspace },
	},
	{
		spec: RouteSpec{
			Method: http.MethodPost, Path: "/api/workspace/projects",
			ZoneScope: ZoneScopeSecureOnly, AuthRequired: true, Mutates: true,
			WorkspaceScope: WorkspaceScopeCustom, MinWorkspaceRole: WorkspaceRoleAdmin,
			WorkspaceHandler: func(s *Server, w http.ResponseWriter, r *http.Request, wc workspaceRequestContext) {
				s.workspaceProjects(w, r, wc.current)
			},
		},
		bind: func(s *Server) http.HandlerFunc { return s.serveWorkspace },
	},
	{
		spec: RouteSpec{
			Method: http.MethodPut, Path: "/api/workspace/projects",
			ZoneScope: ZoneScopeSecureOnly, AuthRequired: true, Mutates: true,
			WorkspaceScope: WorkspaceScopeCustom, MinWorkspaceRole: WorkspaceRoleAdmin,
			WorkspaceHandler: func(s *Server, w http.ResponseWriter, r *http.Request, wc workspaceRequestContext) {
				s.workspaceProjects(w, r, wc.current)
			},
		},
		bind: func(s *Server) http.HandlerFunc { return s.serveWorkspace },
	},
	{
		spec: RouteSpec{
			Method: http.MethodDelete, Path: "/api/workspace/projects",
			ZoneScope: ZoneScopeSecureOnly, AuthRequired: true, Mutates: true,
			WorkspaceScope: WorkspaceScopeCustom, MinWorkspaceRole: WorkspaceRoleAdmin,
			WorkspaceHandler: func(s *Server, w http.ResponseWriter, r *http.Request, wc workspaceRequestContext) {
				s.workspaceProjects(w, r, wc.current)
			},
		},
		bind: func(s *Server) http.HandlerFunc { return s.serveWorkspace },
	},
	{
		spec: RouteSpec{
			Method: http.MethodGet, Path: "/api/workspace/config",
			ZoneScope: ZoneScopeSecureOnly, AuthRequired: true, Mutates: false,
			WorkspaceScope: WorkspaceScopeRead, MinWorkspaceRole: WorkspaceRoleAdmin,
			WorkspaceHandler: (*Server).serveWorkspaceConfig,
		},
		bind: func(s *Server) http.HandlerFunc { return s.serveWorkspace },
	},
	{
		spec: RouteSpec{
			Method: http.MethodPost, Path: "/api/workspace/sync-issues",
			ZoneScope: ZoneScopeZoneParam, AuthRequired: true, Mutates: true,
			WorkspaceScope: WorkspaceScopeCustom, MinWorkspaceRole: WorkspaceRoleOperator,
			WorkspaceHandler: (*Server).serveWorkspaceSyncIssues,
		},
		bind: func(s *Server) http.HandlerFunc { return s.serveWorkspace },
	},
	{
		spec: RouteSpec{
			Method: http.MethodPut, Path: "/api/workspace/membership",
			ZoneScope: ZoneScopeZoneParam, AuthRequired: true, Mutates: true,
			WorkspaceScope: WorkspaceScopeCustom, MinWorkspaceRole: WorkspaceRoleAdmin,
			WorkspaceHandler: func(s *Server, w http.ResponseWriter, r *http.Request, wc workspaceRequestContext) {
				if s.users == nil {
					writeJSONError(w, 403, "action unavailable for this workspace role")
					return
				}
				s.serveWorkspaceMembership(w, r, wc)
			},
		},
		bind: func(s *Server) http.HandlerFunc { return s.serveWorkspace },
	},
	{
		spec: RouteSpec{Method: http.MethodGet, Path: "/api/cluster", ZoneScope: ZoneScopeZoneParam, AuthRequired: true, Mutates: false, WorkspaceScope: WorkspaceScopeNodeOnly},
		bind: func(s *Server) http.HandlerFunc { return s.cluster },
	},
	{
		spec: RouteSpec{
			Method: http.MethodGet, Path: "/api/remote-handoffs",
			ZoneScope: ZoneScopeZoneParam, AuthRequired: true, Mutates: false,
			WorkspaceScope: WorkspaceScopeRead, MinWorkspaceRole: WorkspaceRoleViewer,
			WorkspaceHandler: func(s *Server, w http.ResponseWriter, r *http.Request, wc workspaceRequestContext) {
				s.remoteInboxForWorkspace(w, r, wc.current.ID)
			},
		},
		bind: func(s *Server) http.HandlerFunc { return s.remoteInbox },
	},
	{
		spec: RouteSpec{
			Method: http.MethodPost, Path: "/api/remote-handoffs",
			ZoneScope: ZoneScopeZoneParam, AuthRequired: true, Mutates: true,
			WorkspaceScope: WorkspaceScopeCustom, MinWorkspaceRole: WorkspaceRoleViewer,
			WorkspaceHandler: func(s *Server, w http.ResponseWriter, r *http.Request, wc workspaceRequestContext) {
				s.remoteInboxForWorkspace(w, r, wc.current.ID)
			},
		},
		bind: func(s *Server) http.HandlerFunc { return s.remoteInbox },
	},

	// Peers, Gossip & Cluster Upgrades
	{
		spec: RouteSpec{Method: http.MethodGet, Path: "/api/peers", ZoneScope: ZoneScopeSecureOnly, AuthRequired: true, Mutates: false, WorkspaceScope: WorkspaceScopeNodeOnly},
		bind: func(s *Server) http.HandlerFunc { return s.handleListPeers },
	},
	{
		spec: RouteSpec{Method: http.MethodPost, Path: "/api/peers/invite", ZoneScope: ZoneScopeSecureOnly, AuthRequired: true, Mutates: true, WorkspaceScope: WorkspaceScopeNodeOnly},
		bind: func(s *Server) http.HandlerFunc { return s.handleCreatePeerInvite },
	},
	{
		spec: RouteSpec{Method: http.MethodPost, Path: "/api/peers/pair", ZoneScope: ZoneScopeZoneParam, AuthRequired: true, Mutates: true, WorkspaceScope: WorkspaceScopeNodeOnly},
		bind: func(s *Server) http.HandlerFunc { return s.handleAcceptPeerPairing },
	},
	{
		spec: RouteSpec{Method: http.MethodPost, Path: "/api/peers/register", ZoneScope: ZoneScopeSecureOnly, AuthRequired: true, Mutates: true, WorkspaceScope: WorkspaceScopeNodeOnly},
		bind: func(s *Server) http.HandlerFunc { return s.handleRegisterPeerWithInvite },
	},
	{
		spec: RouteSpec{Method: http.MethodPut, Path: "/api/peers/{peerID}/publish", ZoneScope: ZoneScopeSecureOnly, AuthRequired: true, Mutates: true, WorkspaceScope: WorkspaceScopeNodeOnly},
		bind: func(s *Server) http.HandlerFunc { return s.handleUpdatePeerPublish },
	},
	{
		spec: RouteSpec{Method: http.MethodDelete, Path: "/api/peers/{peerID}", ZoneScope: ZoneScopeSecureOnly, AuthRequired: true, Mutates: true, WorkspaceScope: WorkspaceScopeNodeOnly},
		bind: func(s *Server) http.HandlerFunc { return s.handleDeletePeer },
	},
	{
		spec: RouteSpec{Method: http.MethodPost, Path: "/api/peers/workspace-meta/gossip", ZoneScope: ZoneScopeZoneParam, AuthRequired: true, Mutates: true, WorkspaceScope: WorkspaceScopeNodeOnly},
		bind: func(s *Server) http.HandlerFunc { return s.handleWorkspaceMetaGossip },
	},
	{
		spec: RouteSpec{Method: http.MethodGet, Path: "/api/peers/workspace-meta/digest", ZoneScope: ZoneScopeZoneParam, AuthRequired: true, Mutates: false, WorkspaceScope: WorkspaceScopeNodeOnly},
		bind: func(s *Server) http.HandlerFunc { return s.handleWorkspaceMetaDigest },
	},
	{
		spec: RouteSpec{Method: http.MethodGet, Path: "/api/peers/upgrade", ZoneScope: ZoneScopeSecureOnly, AuthRequired: true, Mutates: false, WorkspaceScope: WorkspaceScopeNodeOnly},
		bind: func(s *Server) http.HandlerFunc { return s.handleGetClusterUpgradeStatus },
	},
	{
		spec: RouteSpec{Method: http.MethodPut, Path: "/api/peers/upgrade/config", ZoneScope: ZoneScopeSecureOnly, AuthRequired: true, Mutates: true, WorkspaceScope: WorkspaceScopeNodeOnly},
		bind: func(s *Server) http.HandlerFunc { return s.handleUpdateUpgradeConfig },
	},
	{
		spec: RouteSpec{Method: http.MethodPost, Path: "/api/peers/upgrade/check", ZoneScope: ZoneScopeSecureOnly, AuthRequired: true, Mutates: true, WorkspaceScope: WorkspaceScopeNodeOnly},
		bind: func(s *Server) http.HandlerFunc { return s.handleCheckReleaseFeed },
	},
	{
		spec: RouteSpec{Method: http.MethodPost, Path: "/api/peers/upgrade/detect", ZoneScope: ZoneScopeSecureOnly, AuthRequired: true, Mutates: true, WorkspaceScope: WorkspaceScopeNodeOnly},
		bind: func(s *Server) http.HandlerFunc { return s.handleDetectPeerUpgrade },
	},
	{
		spec: RouteSpec{Method: http.MethodPost, Path: "/api/peers/upgrade/trigger", ZoneScope: ZoneScopeSecureOnly, AuthRequired: true, Mutates: true, WorkspaceScope: WorkspaceScopeNodeOnly},
		bind: func(s *Server) http.HandlerFunc { return s.handleTriggerManualUpgrade },
	},
	{
		spec: RouteSpec{Method: http.MethodPost, Path: "/api/peers/upgrade/{upgradeID}/approve", ZoneScope: ZoneScopeSecureOnly, AuthRequired: true, Mutates: true, WorkspaceScope: WorkspaceScopeNodeOnly},
		bind: func(s *Server) http.HandlerFunc { return s.handleApproveClusterUpgrade },
	},
	{
		spec: RouteSpec{Method: http.MethodPost, Path: "/api/peers/upgrade/{upgradeID}/apply-local", ZoneScope: ZoneScopeSecureOnly, AuthRequired: true, Mutates: true, WorkspaceScope: WorkspaceScopeNodeOnly},
		bind: func(s *Server) http.HandlerFunc { return s.handleApplyLocalUpgrade },
	},
	{
		spec: RouteSpec{Method: http.MethodPost, Path: "/api/peers/upgrade/{upgradeID}/sync-peers", ZoneScope: ZoneScopeSecureOnly, AuthRequired: true, Mutates: true, WorkspaceScope: WorkspaceScopeNodeOnly},
		bind: func(s *Server) http.HandlerFunc { return s.handleSyncUpgradeToPeers },
	},
	{
		spec: RouteSpec{Method: http.MethodPost, Path: "/api/peers/upgrade/{upgradeID}/cancel", ZoneScope: ZoneScopeSecureOnly, AuthRequired: true, Mutates: true, WorkspaceScope: WorkspaceScopeNodeOnly},
		bind: func(s *Server) http.HandlerFunc { return s.handleCancelClusterUpgrade },
	},
	{
		spec: RouteSpec{Method: http.MethodGet, Path: "/api/peers/upgrade/{upgradeID}/artifact", ZoneScope: ZoneScopeSecureOnly, AuthRequired: true, Mutates: false, WorkspaceScope: WorkspaceScopeNodeOnly},
		bind: func(s *Server) http.HandlerFunc { return s.handleDownloadStagedUpgradeArtifact },
	},
	{
		spec: RouteSpec{Method: http.MethodPost, Path: "/api/peers/upgrade/{upgradeID}/ack", ZoneScope: ZoneScopeSecureOnly, AuthRequired: true, Mutates: true, WorkspaceScope: WorkspaceScopeNodeOnly},
		bind: func(s *Server) http.HandlerFunc { return s.handleAckPeerUpgrade },
	},
	{
		spec: RouteSpec{Method: http.MethodPost, Path: "/api/peers/upgrade/sync", ZoneScope: ZoneScopeSecureOnly, AuthRequired: true, Mutates: true, WorkspaceScope: WorkspaceScopeNodeOnly},
		bind: func(s *Server) http.HandlerFunc { return s.handleSyncPeerUpgrades },
	},

	// Menus, Inbox & Decisions
	{
		spec: RouteSpec{
			Method: http.MethodGet, Path: "/api/menus",
			ZoneScope: ZoneScopeZoneParam, AuthRequired: true, Mutates: false,
			WorkspaceScope: WorkspaceScopeRead, MinWorkspaceRole: WorkspaceRoleViewer,
			WorkspaceHandler: (*Server).serveWorkspaceMenus,
		},
		bind: func(s *Server) http.HandlerFunc { return s.handleMenus },
	},
	{
		spec: RouteSpec{
			Method: http.MethodGet, Path: "/api/inbox",
			ZoneScope: ZoneScopeSecureOnly, WorkspaceZoneScope: ZoneScopeZoneParam,
			AuthRequired: true, Mutates: false,
			WorkspaceScope: WorkspaceScopeRead, MinWorkspaceRole: WorkspaceRoleViewer,
			WorkspaceHandler: (*Server).serveWorkspaceInbox,
		},
		bind: func(s *Server) http.HandlerFunc { return s.handleInbox },
	},
	{
		spec: RouteSpec{
			Method: http.MethodGet, Path: "/api/inbox/{decisionID}",
			ZoneScope: ZoneScopeSecureOnly, WorkspaceZoneScope: ZoneScopeZoneParam,
			AuthRequired: true, Mutates: false,
			WorkspaceScope: WorkspaceScopeRead, MinWorkspaceRole: WorkspaceRoleViewer,
			WorkspaceHandler: (*Server).serveWorkspaceInbox,
		},
		bind: func(s *Server) http.HandlerFunc { return s.handleInbox },
	},
	{
		spec: RouteSpec{
			Method: http.MethodPost, Path: "/api/decisions/ask",
			ZoneScope: ZoneScopeSecureOnly, AuthRequired: true, Mutates: true,
			WorkspaceScope: WorkspaceScopeCustom, MinWorkspaceRole: WorkspaceRoleOperator,
			WorkspaceHandler: (*Server).wsMuxDelegate,
		},
		bind: func(s *Server) http.HandlerFunc { return s.handleAskDecision },
	},
	{
		spec: RouteSpec{
			Method: http.MethodPost, Path: "/api/decisions/evidence",
			ZoneScope: ZoneScopeSecureOnly, AuthRequired: true, Mutates: true,
			WorkspaceScope: WorkspaceScopeCustom, MinWorkspaceRole: WorkspaceRoleAdmin,
			WorkspaceHandler: (*Server).wsMuxDelegate,
		},
		bind: func(s *Server) http.HandlerFunc { return s.handleInspectDecisionEvidence },
	},
	{
		spec: RouteSpec{
			Method: http.MethodPost, Path: "/api/decisions/resolve",
			ZoneScope: ZoneScopeSecureOnly, AuthRequired: true, Mutates: true,
			WorkspaceScope: WorkspaceScopeCustom, MinWorkspaceRole: WorkspaceRoleAdmin,
			WorkspaceHandler: (*Server).wsMuxDelegate,
		},
		bind: func(s *Server) http.HandlerFunc { return s.handleResolveDecision },
	},

	// Cases & Issues
	{
		spec: RouteSpec{
			Method: http.MethodGet, Path: "/api/work",
			ZoneScope: ZoneScopeZoneParam, AuthRequired: true, Mutates: false,
			WorkspaceScope: WorkspaceScopeRead, MinWorkspaceRole: WorkspaceRoleViewer,
			WorkspaceHandler: (*Server).serveWorkspaceWork,
		},
		bind: func(s *Server) http.HandlerFunc { return s.handleWork },
	},
	{
		spec: RouteSpec{
			Method: http.MethodGet, Path: "/api/work-items",
			ZoneScope: ZoneScopeZoneParam, AuthRequired: true, Mutates: false,
			WorkspaceScope: WorkspaceScopeRead, MinWorkspaceRole: WorkspaceRoleViewer,
			WorkspaceHandler: (*Server).serveWorkspaceWork,
		},
		bind: func(s *Server) http.HandlerFunc { return s.handleWork },
	},
	{
		spec: RouteSpec{
			Method: http.MethodGet, Path: "/api/work-items/{id}",
			ZoneScope: ZoneScopeZoneParam, AuthRequired: true, Mutates: false,
			WorkspaceScope: WorkspaceScopeRead, MinWorkspaceRole: WorkspaceRoleViewer,
			WorkspaceHandler: (*Server).serveWorkspaceWork,
		},
		bind: func(s *Server) http.HandlerFunc { return s.handleWork },
	},
	{
		spec: RouteSpec{
			Method: http.MethodGet, Path: "/api/work-items/{id}/runs",
			ZoneScope: ZoneScopeZoneParam, AuthRequired: true, Mutates: false,
			WorkspaceScope: WorkspaceScopeRead, MinWorkspaceRole: WorkspaceRoleViewer,
			WorkspaceHandler: (*Server).serveWorkspaceWork,
		},
		bind: func(s *Server) http.HandlerFunc { return s.handleWork },
	},
	{
		spec: RouteSpec{
			Method: http.MethodGet, Path: "/api/work-runs/{id}",
			ZoneScope: ZoneScopeZoneParam, AuthRequired: true, Mutates: false,
			WorkspaceScope: WorkspaceScopeRead, MinWorkspaceRole: WorkspaceRoleViewer,
			WorkspaceHandler: (*Server).serveWorkspaceWork,
		},
		bind: func(s *Server) http.HandlerFunc { return s.handleWork },
	},
	{
		spec: RouteSpec{
			Method: http.MethodGet, Path: "/api/seats/{seatID}/work-items",
			ZoneScope: ZoneScopeZoneParam, AuthRequired: true, Mutates: false,
			WorkspaceScope: WorkspaceScopeRead, MinWorkspaceRole: WorkspaceRoleViewer,
			WorkspaceHandler: (*Server).serveWorkspaceWork,
		},
		bind: func(s *Server) http.HandlerFunc { return s.handleWork },
	},
	{
		spec: RouteSpec{
			Method: http.MethodGet, Path: "/api/cases",
			ZoneScope: ZoneScopeZoneParam, AuthRequired: true, Mutates: false,
			WorkspaceScope: WorkspaceScopeRead, MinWorkspaceRole: WorkspaceRoleViewer,
			WorkspaceHandler: (*Server).serveWorkspaceCases,
		},
		bind: func(s *Server) http.HandlerFunc { return s.handleCases },
	},
	{
		spec: RouteSpec{
			Method: http.MethodGet, Path: "/api/cases/{caseID}",
			ZoneScope: ZoneScopeZoneParam, AuthRequired: true, Mutates: false,
			WorkspaceScope: WorkspaceScopeRead, MinWorkspaceRole: WorkspaceRoleViewer,
			WorkspaceHandler: (*Server).serveWorkspaceCases,
		},
		bind: func(s *Server) http.HandlerFunc { return s.handleCases },
	},
	{
		spec: RouteSpec{Method: http.MethodPost, Path: "/api/cases", ZoneScope: ZoneScopeSecureOnly, AuthRequired: true, Mutates: true, WorkspaceScope: WorkspaceScopeCaseMutation},
		bind: func(s *Server) http.HandlerFunc { return s.handleCreateCase },
	},
	{
		spec: RouteSpec{Method: http.MethodPost, Path: "/api/cases/archive-completed", ZoneScope: ZoneScopeZoneParam, AuthRequired: true, Mutates: true, WorkspaceScope: WorkspaceScopeCaseMutation},
		bind: func(s *Server) http.HandlerFunc { return s.handleArchiveCompletedCases },
	},
	{
		spec: RouteSpec{Method: http.MethodPost, Path: "/api/cases/{caseID}/archive", ZoneScope: ZoneScopeZoneParam, AuthRequired: true, Mutates: true, WorkspaceScope: WorkspaceScopeCaseMutation},
		bind: func(s *Server) http.HandlerFunc { return s.handleArchiveCase },
	},
	{
		spec: RouteSpec{Method: http.MethodPost, Path: "/api/cases/{caseID}/extend-budget", ZoneScope: ZoneScopeZoneParam, AuthRequired: true, Mutates: true, WorkspaceScope: WorkspaceScopeCaseMutation},
		bind: func(s *Server) http.HandlerFunc { return s.handleExtendCaseBudget },
	},
	{
		spec: RouteSpec{Method: http.MethodPost, Path: "/api/cases/{caseID}/workspace", ZoneScope: ZoneScopeSecureOnly, AuthRequired: true, Mutates: true, WorkspaceScope: WorkspaceScopeNodeOnly},
		bind: func(s *Server) http.HandlerFunc { return s.handleAssignCaseWorkspace },
	},
	{
		spec: RouteSpec{Method: http.MethodPost, Path: "/api/cases/{caseID}/release-options", ZoneScope: ZoneScopeSecureOnly, AuthRequired: true, Mutates: true, WorkspaceScope: WorkspaceScopeCaseMutation},
		bind: func(s *Server) http.HandlerFunc { return s.handleUpdateCaseReleaseOptions },
	},
	{
		spec: RouteSpec{Method: http.MethodPost, Path: "/api/cases/{caseID}/protected-paths/request", ZoneScope: ZoneScopeSecureOnly, AuthRequired: true, Mutates: true, WorkspaceScope: WorkspaceScopeCaseMutation},
		bind: func(s *Server) http.HandlerFunc { return s.handleRequestProtectedPaths },
	},
	{
		spec: RouteSpec{Method: http.MethodGet, Path: "/api/cases/{caseID}/project-settings", ZoneScope: ZoneScopeSecureOnly, AuthRequired: true, WorkspaceScope: WorkspaceScopeRead, MinWorkspaceRole: WorkspaceRoleAdmin, WorkspaceHandler: (*Server).wsMuxDelegate},
		bind: func(s *Server) http.HandlerFunc { return s.handleCaseSettings },
	}, {
		spec: RouteSpec{Method: http.MethodPost, Path: "/api/cases/{caseID}/project-settings", ZoneScope: ZoneScopeSecureOnly, AuthRequired: true, Mutates: true, WorkspaceScope: WorkspaceScopeCaseMutation, MinWorkspaceRole: WorkspaceRoleAdmin},
		bind: func(s *Server) http.HandlerFunc { return s.handleCaseSettings },
	}, {
		spec: RouteSpec{Method: http.MethodGet, Path: "/api/cases/{caseID}/dependencies", ZoneScope: ZoneScopeZoneParam, AuthRequired: true, WorkspaceScope: WorkspaceScopeRead, MinWorkspaceRole: WorkspaceRoleViewer, WorkspaceHandler: (*Server).wsMuxDelegate},
		bind: func(s *Server) http.HandlerFunc { return s.handleDependencies },
	}, {
		spec: RouteSpec{Method: http.MethodGet, Path: "/api/releases/{releaseID}/dependencies", ZoneScope: ZoneScopeZoneParam, AuthRequired: true, WorkspaceScope: WorkspaceScopeRead, MinWorkspaceRole: WorkspaceRoleViewer, WorkspaceHandler: (*Server).wsMuxDelegate},
		bind: func(s *Server) http.HandlerFunc { return s.handleDependencies },
	}, {
		spec: RouteSpec{Method: http.MethodPost, Path: "/api/cases/{caseID}/dependencies", ZoneScope: ZoneScopeZoneParam, AuthRequired: true, Mutates: true, WorkspaceScope: WorkspaceScopeCaseMutation, MinWorkspaceRole: WorkspaceRoleOperator},
		bind: func(s *Server) http.HandlerFunc { return s.handleDependencies },
	}, {
		spec: RouteSpec{Method: http.MethodPost, Path: "/api/cases/{caseID}/solve", ZoneScope: ZoneScopeZoneParam, AuthRequired: true, Mutates: true, WorkspaceScope: WorkspaceScopeCaseMutation},
		bind: func(s *Server) http.HandlerFunc { return s.handleSolveCase },
	},
	{
		spec: RouteSpec{Method: http.MethodPost, Path: "/api/cases/{caseID}/resolve-conflict", ZoneScope: ZoneScopeSecureOnly, AuthRequired: true, Mutates: true, WorkspaceScope: WorkspaceScopeCaseMutation},
		bind: func(s *Server) http.HandlerFunc { return s.handleResolveCaseConflict },
	},
	{
		spec: RouteSpec{Method: http.MethodPost, Path: "/api/cases/{caseID}/steps", ZoneScope: ZoneScopeSecureOnly, AuthRequired: true, Mutates: true, WorkspaceScope: WorkspaceScopeCaseMutation},
		bind: func(s *Server) http.HandlerFunc { return s.handleUpdateCaseSteps },
	},
	{
		spec: RouteSpec{Method: http.MethodPost, Path: "/api/cases/{caseID}/plan-steps", ZoneScope: ZoneScopeSecureOnly, AuthRequired: true, Mutates: true, WorkspaceScope: WorkspaceScopeCaseMutation},
		bind: func(s *Server) http.HandlerFunc { return s.handlePlanCaseSteps },
	},
	{
		spec: RouteSpec{Method: http.MethodPost, Path: "/api/cases/{caseID}/investigate", ZoneScope: ZoneScopeSecureOnly, AuthRequired: true, Mutates: true, WorkspaceScope: WorkspaceScopeCaseMutation},
		bind: func(s *Server) http.HandlerFunc { return s.handleInvestigateCase },
	},
	{
		spec: RouteSpec{Method: http.MethodPost, Path: "/api/cases/{caseID}/pact/submit", ZoneScope: ZoneScopeSecureOnly, AuthRequired: true, Mutates: true, WorkspaceScope: WorkspaceScopeCaseMutation},
		bind: func(s *Server) http.HandlerFunc { return s.handleSubmitCasePact },
	},
	{
		spec: RouteSpec{Method: http.MethodPost, Path: "/api/cases/{caseID}/pact/ratify", ZoneScope: ZoneScopeSecureOnly, AuthRequired: true, Mutates: true, WorkspaceScope: WorkspaceScopeCaseMutation},
		bind: func(s *Server) http.HandlerFunc { return s.handleRatifyCasePact },
	},
	{
		spec: RouteSpec{Method: http.MethodPost, Path: "/api/cases/{caseID}/run", ZoneScope: ZoneScopeSecureOnly, AuthRequired: true, Mutates: true, WorkspaceScope: WorkspaceScopeCaseMutation},
		bind: func(s *Server) http.HandlerFunc { return s.handleRunCase },
	},
	{
		spec: RouteSpec{Method: http.MethodPost, Path: "/api/cases/{caseID}/steer", ZoneScope: ZoneScopeZoneParam, AuthRequired: true, Mutates: true, WorkspaceScope: WorkspaceScopeCaseMutation},
		bind: func(s *Server) http.HandlerFunc { return s.handleSteerCase },
	},
	{
		spec: RouteSpec{Method: http.MethodPost, Path: "/api/cases/{caseID}/docs", ZoneScope: ZoneScopeSecureOnly, AuthRequired: true, Mutates: true, WorkspaceScope: WorkspaceScopeCaseMutation},
		bind: func(s *Server) http.HandlerFunc { return s.handleAttachCaseDoc },
	},
	{
		spec: RouteSpec{Method: http.MethodPost, Path: "/api/cases/{caseID}/retro", ZoneScope: ZoneScopeSecureOnly, AuthRequired: true, Mutates: true, WorkspaceScope: WorkspaceScopeCaseMutation},
		bind: func(s *Server) http.HandlerFunc { return s.handleExportCaseRetro },
	},
	{
		spec: RouteSpec{Method: http.MethodPost, Path: "/api/cases/{caseID}/sync-issues", ZoneScope: ZoneScopeZoneParam, AuthRequired: true, Mutates: true, WorkspaceScope: WorkspaceScopeCaseMutation},
		bind: func(s *Server) http.HandlerFunc { return s.handleSyncCaseIssues },
	},
	{
		spec: RouteSpec{
			Method: http.MethodPost, Path: "/api/issues/triage",
			ZoneScope: ZoneScopeSecureOnly, AuthRequired: true, Mutates: true,
			WorkspaceScope: WorkspaceScopeCustom, MinWorkspaceRole: WorkspaceRoleOperator,
			WorkspaceHandler: (*Server).handleWorkspaceIssuesTriage,
		},
		bind: func(s *Server) http.HandlerFunc { return s.handleTriageIssues },
	},
	{
		spec: RouteSpec{
			Method: http.MethodPost, Path: "/api/issues/propose",
			ZoneScope: ZoneScopeSecureOnly, AuthRequired: true, Mutates: true,
			WorkspaceScope: WorkspaceScopeCustom, MinWorkspaceRole: WorkspaceRoleOperator,
			WorkspaceHandler: (*Server).handleWorkspaceIssuesPropose,
		},
		bind: func(s *Server) http.HandlerFunc { return s.handleProposeIssues },
	},
	{
		spec: RouteSpec{
			Method: http.MethodPost, Path: "/api/issues/{issueID}/close",
			ZoneScope: ZoneScopeSecureOnly, AuthRequired: true, Mutates: true,
			WorkspaceScope: WorkspaceScopeCustom, MinWorkspaceRole: WorkspaceRoleOperator,
			WorkspaceHandler: (*Server).handleWorkspaceIssueClose,
		},
		bind: func(s *Server) http.HandlerFunc { return s.handleCloseIssue },
	},

	// Hub & Declassification
	{
		spec: RouteSpec{
			Method: http.MethodGet, Path: "/api/secure/hub",
			ZoneScope: ZoneScopeSecureOnly, AuthRequired: true, Mutates: false,
			WorkspaceScope: WorkspaceScopeRead, MinWorkspaceRole: WorkspaceRoleViewer,
			WorkspaceHandler: (*Server).handleWorkspaceSecureHub,
		},
		bind: func(s *Server) http.HandlerFunc { return s.handleSecureHub },
	},
	{
		spec: RouteSpec{
			Method: http.MethodPost, Path: "/api/hub/sync-docs",
			ZoneScope: ZoneScopeSecureOnly, WorkspaceZoneScope: ZoneScopeZoneParam,
			AuthRequired: true, Mutates: true,
			WorkspaceScope: WorkspaceScopeCustom, MinWorkspaceRole: WorkspaceRoleOperator,
			WorkspaceHandler: (*Server).handleWorkspaceHubSyncDocs,
		},
		bind: func(s *Server) http.HandlerFunc { return s.handleHubSyncDocs },
	},
	{
		spec: RouteSpec{
			Method: http.MethodGet, Path: "/api/open/hub",
			ZoneScope: ZoneScopeOpenOnly, AuthRequired: true, Mutates: false,
			WorkspaceScope: WorkspaceScopeRead, MinWorkspaceRole: WorkspaceRoleViewer,
			WorkspaceHandler: (*Server).handleWorkspaceOpenHub,
		},
		bind: func(s *Server) http.HandlerFunc { return s.handleOpenHub },
	},
	{
		spec: RouteSpec{
			Method: http.MethodPost, Path: "/api/declassify",
			ZoneScope: ZoneScopeSecureOnly, AuthRequired: true, Mutates: true,
			WorkspaceScope: WorkspaceScopeCustom, MinWorkspaceRole: WorkspaceRoleOperator,
			WorkspaceHandler: (*Server).handleWorkspaceDeclassify,
		},
		bind: func(s *Server) http.HandlerFunc { return s.handleRequestDeclassify },
	},

	// Seats, Team Roles & Judges
	{
		spec: RouteSpec{
			Method: http.MethodGet, Path: companionOrderPath,
			ZoneScope: ZoneScopeZoneParam, AuthRequired: true, Mutates: false,
			WorkspaceScope: WorkspaceScopeRead, MinWorkspaceRole: WorkspaceRoleViewer,
			WorkspaceHandler: (*Server).handleWorkspaceCompanionOrder,
		},
		bind: func(s *Server) http.HandlerFunc { return s.handleCompanionOrder },
	},
	{
		spec: RouteSpec{
			Method: http.MethodPut, Path: companionOrderPath,
			ZoneScope: ZoneScopeZoneParam, AuthRequired: true, Mutates: true,
			WorkspaceScope: WorkspaceScopeCustom, MinWorkspaceRole: WorkspaceRoleViewer,
			WorkspaceHandler: (*Server).handleWorkspaceCompanionOrder,
		},
		bind: func(s *Server) http.HandlerFunc { return s.handleCompanionOrder },
	},
	{
		spec: RouteSpec{
			Method: http.MethodGet, Path: "/api/seats",
			ZoneScope: ZoneScopeZoneParam, AuthRequired: true, Mutates: false,
			WorkspaceScope: WorkspaceScopeRead, MinWorkspaceRole: WorkspaceRoleViewer,
			WorkspaceHandler: (*Server).handleWorkspaceSeats,
		},
		bind: func(s *Server) http.HandlerFunc { return s.handleSeats },
	},
	{
		spec: RouteSpec{
			Method: http.MethodGet, Path: "/api/seats/{seatID}",
			ZoneScope: ZoneScopeZoneParam, AuthRequired: true, Mutates: false,
			WorkspaceScope: WorkspaceScopeRead, MinWorkspaceRole: WorkspaceRoleViewer,
			WorkspaceHandler: (*Server).handleWorkspaceSeats,
		},
		bind: func(s *Server) http.HandlerFunc { return s.handleSeats },
	},
	{
		spec: RouteSpec{
			Method: http.MethodGet, Path: "/api/seats/{seatID}/sessions",
			ZoneScope: ZoneScopeZoneParam, AuthRequired: true, Mutates: false,
			WorkspaceScope: WorkspaceScopeRead, MinWorkspaceRole: WorkspaceRoleViewer,
			WorkspaceHandler: (*Server).handleWorkspaceSeatSessions,
		},
		bind: func(s *Server) http.HandlerFunc { return s.handleSearchSeatSessions },
	},
	{
		spec: RouteSpec{
			Method: http.MethodGet, Path: "/api/seats/{seatID}/sessions/{sessionID}",
			ZoneScope: ZoneScopeSecureOnly, AuthRequired: true, Mutates: false,
			WorkspaceScope: WorkspaceScopeRead, MinWorkspaceRole: WorkspaceRoleViewer,
			WorkspaceHandler: (*Server).handleWorkspaceSeatSessionTranscript,
		},
		bind: func(s *Server) http.HandlerFunc { return s.handleSeatSessionTranscript },
	},
	{
		spec: RouteSpec{Method: http.MethodGet, Path: "/api/seat-folder", ZoneScope: ZoneScopeSecureOnly, AuthRequired: true, Mutates: false, WorkspaceScope: WorkspaceScopeNodeOnly},
		bind: func(s *Server) http.HandlerFunc { return s.handleSeatFolder },
	},
	{
		spec: RouteSpec{
			Method: http.MethodPost, Path: "/api/seats",
			ZoneScope: ZoneScopeSecureOnly, AuthRequired: true, Mutates: true,
			WorkspaceScope: WorkspaceScopeCustom, MinWorkspaceRole: WorkspaceRoleAdmin,
			WorkspaceHandler: (*Server).handleWorkspaceProvisionSeat,
		},
		bind: func(s *Server) http.HandlerFunc { return s.handleProvisionSeat },
	},
	{
		spec: RouteSpec{Method: http.MethodPost, Path: "/api/team-roles", ZoneScope: ZoneScopeSecureOnly, AuthRequired: true, Mutates: true, WorkspaceScope: WorkspaceScopeNodeOnly},
		bind: func(s *Server) http.HandlerFunc { return s.handleTeamRoles },
	},
	{
		spec: RouteSpec{Method: http.MethodPost, Path: "/api/judges", ZoneScope: ZoneScopeSecureOnly, AuthRequired: true, Mutates: true, WorkspaceScope: WorkspaceScopeNodeOnly},
		bind: func(s *Server) http.HandlerFunc { return s.handleSaveJudge },
	},
	{
		spec: RouteSpec{Method: http.MethodPost, Path: "/api/judges/diagnose-roles", ZoneScope: ZoneScopeSecureOnly, AuthRequired: true, Mutates: true, WorkspaceScope: WorkspaceScopeNodeOnly},
		bind: func(s *Server) http.HandlerFunc { return s.handleDiagnoseRoleGaps },
	},
	{
		spec: RouteSpec{
			Method: http.MethodDelete, Path: "/api/seats/{seatID}",
			ZoneScope: ZoneScopeSecureOnly, AuthRequired: true, Mutates: true,
			WorkspaceScope: WorkspaceScopeCustom, MinWorkspaceRole: WorkspaceRoleAdmin,
			WorkspaceHandler: (*Server).handleWorkspaceDeleteSeat,
		},
		bind: func(s *Server) http.HandlerFunc { return s.handleDeleteSeat },
	},
	{
		spec: RouteSpec{
			Method: http.MethodPost, Path: "/api/seats/{seatID}/ask",
			ZoneScope: ZoneScopeSecureOnly, WorkspaceZoneScope: ZoneScopeZoneParam, AuthRequired: true, Mutates: true,
			WorkspaceScope: WorkspaceScopeCustom, MinWorkspaceRole: WorkspaceRoleOperator,
			WorkspaceHandler: (*Server).wsSeatAskDelegate,
		},
		bind: func(s *Server) http.HandlerFunc { return s.handleAskSeat },
	},
	{
		spec: RouteSpec{
			Method: http.MethodPost, Path: "/api/seats/{seatID}/cancel",
			ZoneScope: ZoneScopeSecureOnly, AuthRequired: true, Mutates: true,
			WorkspaceScope: WorkspaceScopeCustom, MinWorkspaceRole: WorkspaceRoleOperator,
			WorkspaceHandler: (*Server).wsMuxDelegate,
		},
		bind: func(s *Server) http.HandlerFunc { return s.handleCancelSeatRun },
	},
	{
		spec: RouteSpec{
			Method: http.MethodGet, Path: "/api/seats/{seatID}/sessions/{sessionID}/controls",
			ZoneScope: ZoneScopeSecureOnly, AuthRequired: true, Mutates: false,
			WorkspaceScope: WorkspaceScopeCustom, MinWorkspaceRole: WorkspaceRoleOperator,
			WorkspaceHandler: (*Server).wsMuxDelegate,
		},
		bind: func(s *Server) http.HandlerFunc { return s.handleGetSeatSessionControls },
	},
	{
		spec: RouteSpec{
			Method: http.MethodPost, Path: "/api/seats/{seatID}/sessions/{sessionID}/compact",
			ZoneScope: ZoneScopeSecureOnly, AuthRequired: true, Mutates: true,
			WorkspaceScope: WorkspaceScopeCustom, MinWorkspaceRole: WorkspaceRoleOperator,
			WorkspaceHandler: (*Server).wsMuxDelegate,
		},
		bind: func(s *Server) http.HandlerFunc { return s.handleCompactSeatSession },
	},
	{
		spec: RouteSpec{
			Method: http.MethodPost, Path: "/api/seats/{seatID}/sessions/{sessionID}/council-mode",
			ZoneScope: ZoneScopeSecureOnly, AuthRequired: true, Mutates: true,
			WorkspaceScope: WorkspaceScopeCustom, MinWorkspaceRole: WorkspaceRoleOperator,
			WorkspaceHandler: (*Server).wsMuxDelegate,
		},
		bind: func(s *Server) http.HandlerFunc { return s.handleSetSeatSessionCouncilMode },
	},
	{
		spec: RouteSpec{
			Method: http.MethodPost, Path: "/api/runs/{runID}/interrupt",
			ZoneScope: ZoneScopeSecureOnly, AuthRequired: true, Mutates: true,
			WorkspaceScope: WorkspaceScopeCustom, MinWorkspaceRole: WorkspaceRoleOperator,
			WorkspaceHandler: (*Server).wsMuxDelegate,
		},
		bind: func(s *Server) http.HandlerFunc { return s.handleInterruptRun },
	},
	{
		spec: RouteSpec{
			Method: http.MethodPost, Path: "/api/runs/{runID}/steer",
			ZoneScope: ZoneScopeSecureOnly, AuthRequired: true, Mutates: true,
			WorkspaceScope: WorkspaceScopeCustom, MinWorkspaceRole: WorkspaceRoleOperator,
			WorkspaceHandler: (*Server).wsMuxDelegate,
		},
		bind: func(s *Server) http.HandlerFunc { return s.handleSteerRun },
	},
	{
		spec: RouteSpec{
			Method: http.MethodPost, Path: "/api/seats/{seatID}/memory",
			ZoneScope: ZoneScopeSecureOnly, AuthRequired: true, Mutates: true,
			WorkspaceScope: WorkspaceScopeCustom, MinWorkspaceRole: WorkspaceRoleAdmin,
			WorkspaceHandler: (*Server).handleWorkspaceSeatMemory,
		},
		bind: func(s *Server) http.HandlerFunc {
			return func(w http.ResponseWriter, r *http.Request) {
				writeJSONError(w, http.StatusForbidden, "workspace required")
			}
		},
	},
	{
		spec: RouteSpec{
			Method: http.MethodPost, Path: "/api/seats/{seatID}/switch",
			ZoneScope: ZoneScopeSecureOnly, AuthRequired: true, Mutates: true,
			WorkspaceScope: WorkspaceScopeCustom, MinWorkspaceRole: WorkspaceRoleAdmin,
			WorkspaceHandler: (*Server).handleWorkspaceSeatSwitch,
		},
		bind: func(s *Server) http.HandlerFunc { return s.handleSwitchSeat },
	},
	{
		spec: RouteSpec{
			Method: http.MethodPost, Path: "/api/seats/{seatID}/dream",
			ZoneScope: ZoneScopeSecureOnly, AuthRequired: true, Mutates: true,
			WorkspaceScope: WorkspaceScopeCustom, MinWorkspaceRole: WorkspaceRoleOperator,
			WorkspaceHandler: (*Server).handleWorkspaceSeatDream,
		},
		bind: func(s *Server) http.HandlerFunc { return s.handleDreamSeat },
	},
	{
		spec: RouteSpec{
			Method: http.MethodPost, Path: "/api/seats/{seatID}/restart",
			ZoneScope: ZoneScopeSecureOnly, AuthRequired: true, Mutates: true,
			WorkspaceScope: WorkspaceScopeCustom, MinWorkspaceRole: WorkspaceRoleOperator,
			WorkspaceHandler: (*Server).handleWorkspaceSeatRestart,
		},
		bind: func(s *Server) http.HandlerFunc { return s.handleRestartSeat },
	},
	{
		spec: RouteSpec{
			Method: http.MethodDelete, Path: "/api/seats/{seatID}/dossier/{entryID}",
			ZoneScope: ZoneScopeZoneParam, WorkspaceZoneScope: ZoneScopeSecureOnly,
			AuthRequired: true, Mutates: true,
			WorkspaceScope: WorkspaceScopeCustom, MinWorkspaceRole: WorkspaceRoleAdmin,
			WorkspaceHandler: (*Server).handleWorkspaceSeatPruneDossier,
		},
		bind: func(s *Server) http.HandlerFunc { return s.handlePruneDossier },
	},

	// Projects
	{
		spec: RouteSpec{
			Method: http.MethodGet, Path: "/api/projects",
			ZoneScope: ZoneScopeZoneParam, AuthRequired: true, Mutates: false,
			WorkspaceScope: WorkspaceScopeRead, MinWorkspaceRole: WorkspaceRoleViewer,
			WorkspaceHandler: (*Server).handleWorkspaceListProjects,
		},
		bind: func(s *Server) http.HandlerFunc { return s.handleListProjects },
	},
	{
		spec: RouteSpec{
			Method: http.MethodPost, Path: "/api/projects",
			ZoneScope: ZoneScopeSecureOnly, AuthRequired: true, Mutates: true,
			WorkspaceScope: WorkspaceScopeCustom, MinWorkspaceRole: WorkspaceRoleAdmin,
			WorkspaceHandler: (*Server).handleWorkspaceCreateProject,
		},
		bind: func(s *Server) http.HandlerFunc { return s.handleUpsertProject },
	},
	{
		spec: RouteSpec{
			Method: http.MethodPut, Path: "/api/projects/{projectID}",
			ZoneScope: ZoneScopeSecureOnly, AuthRequired: true, Mutates: true,
			WorkspaceScope: WorkspaceScopeCustom, MinWorkspaceRole: WorkspaceRoleAdmin,
			WorkspaceHandler: (*Server).handleWorkspaceUpdateProject,
		},
		bind: func(s *Server) http.HandlerFunc { return s.handleUpsertProject },
	},
	{
		spec: RouteSpec{
			Method: http.MethodDelete, Path: "/api/projects/{projectID}",
			ZoneScope: ZoneScopeSecureOnly, AuthRequired: true, Mutates: true,
			WorkspaceScope: WorkspaceScopeCustom, MinWorkspaceRole: WorkspaceRoleAdmin,
			WorkspaceHandler: (*Server).handleWorkspaceDeleteProject,
		},
		bind: func(s *Server) http.HandlerFunc { return s.handleDeleteProject },
	},
	{
		spec: RouteSpec{
			Method: http.MethodPost, Path: "/api/projects/{projectID}/validate",
			ZoneScope: ZoneScopeSecureOnly, AuthRequired: true, Mutates: true,
			WorkspaceScope: WorkspaceScopeCustom, MinWorkspaceRole: WorkspaceRoleAdmin,
			WorkspaceHandler: (*Server).handleWorkspaceValidateProject,
		},
		bind: func(s *Server) http.HandlerFunc { return s.handleValidateProject },
	},

	// Releases
	{
		spec: RouteSpec{
			Method: http.MethodGet, Path: "/api/releases",
			ZoneScope: ZoneScopeZoneParam, AuthRequired: true, Mutates: false,
			WorkspaceScope: WorkspaceScopeRead, MinWorkspaceRole: WorkspaceRoleViewer,
			WorkspaceHandler: (*Server).serveWorkspaceReleases,
		},
		bind: func(s *Server) http.HandlerFunc { return s.handleReleases },
	},
	{
		spec: RouteSpec{
			Method: http.MethodGet, Path: "/api/releases/{releaseID}",
			ZoneScope: ZoneScopeZoneParam, AuthRequired: true, Mutates: false,
			WorkspaceScope: WorkspaceScopeRead, MinWorkspaceRole: WorkspaceRoleViewer,
			WorkspaceHandler: (*Server).serveWorkspaceReleases,
		},
		bind: func(s *Server) http.HandlerFunc { return s.handleReleases },
	},
	{
		spec: RouteSpec{
			Method: http.MethodGet, Path: "/api/releases/ci",
			ZoneScope: ZoneScopeZoneParam, AuthRequired: true, Mutates: false,
			WorkspaceScope: WorkspaceScopeRead, MinWorkspaceRole: WorkspaceRoleViewer,
			WorkspaceHandler: (*Server).serveWorkspaceReleasesCI,
		},
		bind: func(s *Server) http.HandlerFunc { return s.handleReleasesCI },
	},
	{
		spec: RouteSpec{
			Method: http.MethodPost, Path: "/api/releases/{releaseID}/tests",
			ZoneScope: ZoneScopeSecureOnly, WorkspaceZoneScope: ZoneScopeZoneParam,
			AuthRequired: true, Mutates: true,
			WorkspaceScope: WorkspaceScopeReleaseMutation, MinWorkspaceRole: WorkspaceRoleOperator,
		},
		bind: func(s *Server) http.HandlerFunc { return s.handleStartReleaseTests },
	},
	{
		spec: RouteSpec{
			Method: http.MethodPost, Path: "/api/releases/validate-issues",
			ZoneScope: ZoneScopeSecureOnly, AuthRequired: true, Mutates: true,
			WorkspaceScope: WorkspaceScopeCustom, MinWorkspaceRole: WorkspaceRoleOperator,
			WorkspaceHandler: (*Server).wsMuxDelegate,
		},
		bind: func(s *Server) http.HandlerFunc { return s.handleValidateReleaseIssues },
	},
	{
		spec: RouteSpec{
			Method: http.MethodPost, Path: "/api/releases",
			ZoneScope: ZoneScopeSecureOnly, AuthRequired: true, Mutates: true,
			WorkspaceScope: WorkspaceScopeCustom, MinWorkspaceRole: WorkspaceRoleOperator,
			WorkspaceHandler: (*Server).wsMuxDelegate,
		},
		bind: func(s *Server) http.HandlerFunc { return s.handlePlanRelease },
	},
	{
		spec: RouteSpec{Method: http.MethodPatch, Path: "/api/releases/{releaseID}", ZoneScope: ZoneScopeSecureOnly, AuthRequired: true, Mutates: true, WorkspaceScope: WorkspaceScopeReleaseMutation},
		bind: func(s *Server) http.HandlerFunc { return s.handleUpdateReleasePlan },
	},
	{
		spec: RouteSpec{Method: http.MethodPost, Path: "/api/releases/{releaseID}/milestones/{milestoneID}", ZoneScope: ZoneScopeSecureOnly, AuthRequired: true, Mutates: true, WorkspaceScope: WorkspaceScopeReleaseMutation},
		bind: func(s *Server) http.HandlerFunc { return s.handleUpdateReleaseMilestone },
	},
	{
		spec: RouteSpec{Method: http.MethodPost, Path: "/api/releases/{releaseID}/milestones/{milestoneID}/attachments", ZoneScope: ZoneScopeSecureOnly, AuthRequired: true, Mutates: true, WorkspaceScope: WorkspaceScopeReleaseMutation},
		bind: func(s *Server) http.HandlerFunc { return s.handleUploadMilestoneAttachment },
	},
	{
		spec: RouteSpec{
			Method: http.MethodGet, Path: "/api/releases/{releaseID}/milestones/{milestoneID}/attachments/{fileID}",
			ZoneScope: ZoneScopeZoneParam, AuthRequired: true, Mutates: false,
			WorkspaceScope: WorkspaceScopeRead, MinWorkspaceRole: WorkspaceRoleViewer,
			WorkspaceHandler: (*Server).wsReleaseAttachmentDelegate,
		},
		bind: func(s *Server) http.HandlerFunc { return s.handleGetMilestoneAttachment },
	},
	{
		spec: RouteSpec{Method: http.MethodPost, Path: "/api/releases/{releaseID}/request-deploy", ZoneScope: ZoneScopeSecureOnly, AuthRequired: true, Mutates: true, WorkspaceScope: WorkspaceScopeReleaseMutation},
		bind: func(s *Server) http.HandlerFunc { return s.handleRequestReleaseDeploy },
	},
	{
		spec: RouteSpec{Method: http.MethodPost, Path: "/api/releases/{releaseID}/request-waive", ZoneScope: ZoneScopeSecureOnly, AuthRequired: true, Mutates: true, WorkspaceScope: WorkspaceScopeReleaseMutation},
		bind: func(s *Server) http.HandlerFunc { return s.handleRequestMilestoneWaive },
	},
	{
		spec: RouteSpec{Method: http.MethodPost, Path: "/api/releases/{releaseID}/deploy", ZoneScope: ZoneScopeSecureOnly, AuthRequired: true, Mutates: true, WorkspaceScope: WorkspaceScopeReleaseMutation},
		bind: func(s *Server) http.HandlerFunc { return s.handleDeployRelease },
	},
	{
		spec: RouteSpec{Method: http.MethodPost, Path: "/api/releases/{releaseID}/back-merge/observe", ZoneScope: ZoneScopeSecureOnly, AuthRequired: true, Mutates: true, WorkspaceScope: WorkspaceScopeReleaseMutation, MinWorkspaceRole: WorkspaceRoleAdmin},
		bind: func(s *Server) http.HandlerFunc { return s.handleBackMergeObserve },
	},
	{
		spec: RouteSpec{Method: http.MethodPost, Path: "/api/releases/{releaseID}/back-merge/retry", ZoneScope: ZoneScopeSecureOnly, AuthRequired: true, Mutates: true, WorkspaceScope: WorkspaceScopeReleaseMutation, MinWorkspaceRole: WorkspaceRoleAdmin},
		bind: func(s *Server) http.HandlerFunc { return s.handleBackMergeRetry },
	},
	{
		spec: RouteSpec{Method: http.MethodPost, Path: "/api/releases/{releaseID}/recover-checkpoints", ZoneScope: ZoneScopeSecureOnly, AuthRequired: true, Mutates: true, WorkspaceScope: WorkspaceScopeReleaseMutation, MinWorkspaceRole: WorkspaceRoleAdmin},
		bind: func(s *Server) http.HandlerFunc { return s.handleRecoverCheckpoints },
	},
	{
		spec: RouteSpec{Method: http.MethodPost, Path: "/api/releases/{releaseID}/resync-pr", ZoneScope: ZoneScopeSecureOnly, AuthRequired: true, Mutates: true, WorkspaceScope: WorkspaceScopeReleaseMutation, MinWorkspaceRole: WorkspaceRoleAdmin},
		bind: func(s *Server) http.HandlerFunc { return s.handleResyncReleasePR },
	},
	{
		spec: RouteSpec{Method: http.MethodPost, Path: "/api/releases/{releaseID}/merge-prs", ZoneScope: ZoneScopeSecureOnly, AuthRequired: true, Mutates: true, WorkspaceScope: WorkspaceScopeReleaseMutation},
		bind: func(s *Server) http.HandlerFunc { return s.handleMergeReleasePRs },
	},
	{
		spec: RouteSpec{Method: http.MethodPost, Path: "/api/releases/{releaseID}/merge-predecessor", ZoneScope: ZoneScopeSecureOnly, AuthRequired: true, Mutates: true, WorkspaceScope: WorkspaceScopeReleaseMutation},
		bind: func(s *Server) http.HandlerFunc { return s.handleMergePredecessorRelease },
	},
	{
		spec: RouteSpec{
			Method: http.MethodPost, Path: "/api/releases/{releaseID}/rollback",
			ZoneScope: ZoneScopeSecureOnly, AuthRequired: true, Mutates: true,
			WorkspaceScope: WorkspaceScopeReleaseMutation, MinWorkspaceRole: WorkspaceRoleAdmin,
		},
		bind: func(s *Server) http.HandlerFunc { return s.handleRollbackRelease },
	},
	{
		spec: RouteSpec{Method: http.MethodPost, Path: "/api/releases/{releaseID}/archive", ZoneScope: ZoneScopeSecureOnly, AuthRequired: true, Mutates: true, WorkspaceScope: WorkspaceScopeReleaseMutation},
		bind: func(s *Server) http.HandlerFunc { return s.handleArchiveRelease },
	},
	{
		spec: RouteSpec{Method: http.MethodPost, Path: "/api/releases/{releaseID}/docs", ZoneScope: ZoneScopeSecureOnly, AuthRequired: true, Mutates: true, WorkspaceScope: WorkspaceScopeReleaseMutation},
		bind: func(s *Server) http.HandlerFunc { return s.handlePublishReleaseDocs },
	},

	// Connectors & Webhooks
	{
		spec: RouteSpec{Method: http.MethodGet, Path: "/api/connectors", ZoneScope: ZoneScopeZoneParam, AuthRequired: true, Mutates: false, WorkspaceScope: WorkspaceScopeNodeOnly},
		bind: func(s *Server) http.HandlerFunc { return s.handleConnectors },
	},
	{
		spec: RouteSpec{Method: http.MethodPost, Path: "/api/connectors/{name}/sync", ZoneScope: ZoneScopeSecureOnly, AuthRequired: true, Mutates: true, WorkspaceScope: WorkspaceScopeNodeOnly},
		bind: func(s *Server) http.HandlerFunc { return s.handleConnectorSync },
	},
	{
		spec: RouteSpec{Method: http.MethodPost, Path: "/webhooks/{name}", ZoneScope: ZoneScopeZoneParam, AuthRequired: true, Mutates: true, WorkspaceScope: WorkspaceScopeNodeOnly},
		bind: func(s *Server) http.HandlerFunc { return s.handleExternalWebhook },
	},
	{
		spec: RouteSpec{Method: http.MethodPost, Path: "/webhooks/{name}/cases", ZoneScope: ZoneScopeZoneParam, AuthRequired: true, Mutates: true, WorkspaceScope: WorkspaceScopeNodeOnly},
		bind: func(s *Server) http.HandlerFunc { return s.handleExternalCaseWebhook },
	},

	// Telemetry & Org Optimization
	{
		spec: RouteSpec{
			Method: http.MethodGet, Path: "/api/telemetry/usage",
			ZoneScope: ZoneScopeZoneParam, AuthRequired: true, Mutates: false,
			WorkspaceScope: WorkspaceScopeRead, MinWorkspaceRole: WorkspaceRoleViewer,
			WorkspaceHandler: (*Server).handleWorkspaceTelemetryUsage,
		},
		bind: func(s *Server) http.HandlerFunc { return s.handleTelemetryUsage },
	},
	{
		spec: RouteSpec{
			Method: http.MethodGet, Path: "/api/telemetry/org-coupling",
			ZoneScope: ZoneScopeZoneParam, AuthRequired: true, Mutates: false,
			WorkspaceScope: WorkspaceScopeRead, MinWorkspaceRole: WorkspaceRoleViewer,
			WorkspaceHandler: (*Server).serveWorkspaceOrgCoupling,
		},
		bind: func(s *Server) http.HandlerFunc { return s.handleTelemetryOrgCoupling },
	},
	{
		spec: RouteSpec{
			Method: http.MethodGet, Path: "/api/telemetry/org-impact",
			ZoneScope: ZoneScopeZoneParam, AuthRequired: true, Mutates: false,
			WorkspaceScope: WorkspaceScopeRead, MinWorkspaceRole: WorkspaceRoleViewer,
			WorkspaceHandler: func(s *Server, w http.ResponseWriter, r *http.Request, wc workspaceRequestContext) {
				s.serveWorkspaceOrgImpact(w, r, wc.current.ID, wc.zone)
			},
		},
		bind: func(s *Server) http.HandlerFunc { return s.handleTelemetryOrgImpact },
	},
	{
		spec: RouteSpec{
			Method: http.MethodPost, Path: "/api/org-optimization/diagnose",
			ZoneScope: ZoneScopeZoneParam, AuthRequired: true, Mutates: true,
			WorkspaceScope: WorkspaceScopeCustom, MinWorkspaceRole: WorkspaceRoleViewer,
			WorkspaceHandler: (*Server).handleWorkspaceOrgOptDiagnose,
		},
		bind: func(s *Server) http.HandlerFunc { return s.handleOrgOptDiagnose },
	},
	{
		spec: RouteSpec{
			Method: http.MethodGet, Path: "/api/org-optimization/proposals",
			ZoneScope: ZoneScopeZoneParam, AuthRequired: true, Mutates: false,
			WorkspaceScope: WorkspaceScopeRead, MinWorkspaceRole: WorkspaceRoleViewer,
			WorkspaceHandler: (*Server).handleWorkspaceOrgOptListProposals,
		},
		bind: func(s *Server) http.HandlerFunc { return s.handleOrgOptListProposals },
	},
	{
		spec: RouteSpec{
			Method: http.MethodPost, Path: "/api/org-optimization/proposals",
			ZoneScope: ZoneScopeZoneParam, AuthRequired: true, Mutates: true,
			WorkspaceScope: WorkspaceScopeCustom, MinWorkspaceRole: WorkspaceRoleOperator,
			WorkspaceHandler: (*Server).handleWorkspaceOrgOptCreateProposal,
		},
		bind: func(s *Server) http.HandlerFunc { return s.handleOrgOptCreateProposal },
	},
	{
		spec: RouteSpec{
			Method: http.MethodPost, Path: "/api/org-optimization/proposals/{proposalID}/decide",
			ZoneScope: ZoneScopeZoneParam, AuthRequired: true, Mutates: true,
			WorkspaceScope: WorkspaceScopeCustom, MinWorkspaceRole: WorkspaceRoleOperator,
			WorkspaceHandler: (*Server).handleWorkspaceOrgOptDecideProposal,
		},
		bind: func(s *Server) http.HandlerFunc { return s.handleOrgOptDecideProposal },
	},
	{
		spec: RouteSpec{
			Method: http.MethodPost, Path: "/api/org-optimization/proposals/{proposalID}/provision",
			ZoneScope: ZoneScopeSecureOnly, AuthRequired: true, Mutates: true,
			WorkspaceScope: WorkspaceScopeCustom, MinWorkspaceRole: WorkspaceRoleViewer,
			WorkspaceHandler: (*Server).handleWorkspaceOrgOptProvision,
		},
		bind: func(s *Server) http.HandlerFunc { return s.handleOrgOptProvision },
	},
	{
		spec: RouteSpec{
			Method: http.MethodGet, Path: "/api/org-optimization/provisions",
			ZoneScope: ZoneScopeZoneParam, AuthRequired: true, Mutates: false,
			WorkspaceScope: WorkspaceScopeRead, MinWorkspaceRole: WorkspaceRoleViewer,
			WorkspaceHandler: (*Server).handleWorkspaceOrgOptListProvisions,
		},
		bind: func(s *Server) http.HandlerFunc { return s.handleOrgOptListProvisions },
	},

	// Agents, Scheduler, Settings, Diagnostics, Stream & Static Assets
	{
		spec: RouteSpec{
			Method: http.MethodGet, Path: "/api/agents",
			ZoneScope: ZoneScopeZoneParam, AuthRequired: true, Mutates: false,
			WorkspaceScope: WorkspaceScopeRead, MinWorkspaceRole: WorkspaceRoleViewer,
			WorkspaceHandler: (*Server).handleWorkspaceAgents,
		},
		bind: func(s *Server) http.HandlerFunc { return s.handleAgents },
	},
	{
		spec: RouteSpec{
			Method: http.MethodPost, Path: "/api/agents/quota/refresh",
			ZoneScope: ZoneScopeSecureOnly, AuthRequired: true, Mutates: true,
			WorkspaceScope: WorkspaceScopeCustom, MinWorkspaceRole: WorkspaceRoleOperator,
			WorkspaceHandler: (*Server).handleWorkspaceQuotaRefresh,
		},
		bind: func(s *Server) http.HandlerFunc { return s.handleQuotaRefresh },
	},
	{
		spec: RouteSpec{
			Method: http.MethodPost, Path: "/api/scheduler/run",
			ZoneScope: ZoneScopeSecureOnly, AuthRequired: true, Mutates: true,
			WorkspaceScope: WorkspaceScopeCustom, MinWorkspaceRole: WorkspaceRoleOperator,
			WorkspaceHandler: (*Server).handleWorkspaceSchedulerRun,
		},
		bind: func(s *Server) http.HandlerFunc { return s.handleSchedulerRun },
	},
	{
		spec: RouteSpec{
			Method: http.MethodGet, Path: "/api/scheduler/routines",
			ZoneScope: ZoneScopeZoneParam, AuthRequired: true, Mutates: false,
			WorkspaceScope: WorkspaceScopeRead, MinWorkspaceRole: WorkspaceRoleViewer,
			WorkspaceHandler: (*Server).handleWorkspaceListSchedulerRoutines,
		},
		bind: func(s *Server) http.HandlerFunc { return s.handleListSchedulerRoutines },
	},
	{
		spec: RouteSpec{
			Method: http.MethodPost, Path: "/api/scheduler/routines",
			ZoneScope: ZoneScopeSecureOnly, AuthRequired: true, Mutates: true,
			WorkspaceScope: WorkspaceScopeCustom, MinWorkspaceRole: WorkspaceRoleOperator,
			WorkspaceHandler: (*Server).handleWorkspaceCreateSchedulerRoutine,
		},
		bind: func(s *Server) http.HandlerFunc { return s.handleCreateSchedulerRoutine },
	},
	{
		spec: RouteSpec{
			Method: http.MethodPut, Path: "/api/scheduler/routines/{routineID}",
			ZoneScope: ZoneScopeSecureOnly, AuthRequired: true, Mutates: true,
			WorkspaceScope: WorkspaceScopeCustom, MinWorkspaceRole: WorkspaceRoleOperator,
			WorkspaceHandler: (*Server).handleWorkspaceUpdateSchedulerRoutine,
		},
		bind: func(s *Server) http.HandlerFunc { return s.handleUpdateSchedulerRoutine },
	},
	{
		spec: RouteSpec{
			Method: http.MethodDelete, Path: "/api/scheduler/routines/{routineID}",
			ZoneScope: ZoneScopeSecureOnly, AuthRequired: true, Mutates: true,
			WorkspaceScope: WorkspaceScopeCustom, MinWorkspaceRole: WorkspaceRoleOperator,
			WorkspaceHandler: (*Server).handleWorkspaceDeleteSchedulerRoutine,
		},
		bind: func(s *Server) http.HandlerFunc { return s.handleDeleteSchedulerRoutine },
	},
	{
		spec: RouteSpec{
			Method: http.MethodPost, Path: "/api/scheduler/routines/{routineID}/run",
			ZoneScope: ZoneScopeSecureOnly, AuthRequired: true, Mutates: true,
			WorkspaceScope: WorkspaceScopeCustom, MinWorkspaceRole: WorkspaceRoleOperator,
			WorkspaceHandler: (*Server).handleWorkspaceRunSchedulerRoutine,
		},
		bind: func(s *Server) http.HandlerFunc { return s.handleRunSchedulerRoutine },
	},
	{
		spec: RouteSpec{
			Method: http.MethodGet, Path: "/api/routines/runs",
			ZoneScope: ZoneScopeZoneParam, AuthRequired: true, Mutates: false,
			WorkspaceScope: WorkspaceScopeRead, MinWorkspaceRole: WorkspaceRoleViewer,
			WorkspaceHandler: (*Server).serveWorkspaceRoutineRuns,
		},
		bind: func(s *Server) http.HandlerFunc { return s.handleListRoutineRuns },
	},
	{
		spec: RouteSpec{
			Method: http.MethodGet, Path: "/api/routines/runs/{runID}",
			ZoneScope: ZoneScopeZoneParam, AuthRequired: true, Mutates: false,
			WorkspaceScope: WorkspaceScopeRead, MinWorkspaceRole: WorkspaceRoleViewer,
			WorkspaceHandler: (*Server).serveWorkspaceRoutineRunDetail,
		},
		bind: func(s *Server) http.HandlerFunc { return s.handleGetRoutineRun },
	},
	{
		spec: RouteSpec{Method: http.MethodGet, Path: "/api/settings/oidc", ZoneScope: ZoneScopeSecureOnly, AuthRequired: true, Mutates: false, WorkspaceScope: WorkspaceScopeNodeOnly},
		bind: func(s *Server) http.HandlerFunc { return s.oidcSettings },
	},
	{
		spec: RouteSpec{Method: http.MethodPut, Path: "/api/settings/oidc", ZoneScope: ZoneScopeSecureOnly, AuthRequired: true, Mutates: true, WorkspaceScope: WorkspaceScopeNodeOnly},
		bind: func(s *Server) http.HandlerFunc { return s.oidcSettings },
	},
	{
		spec: RouteSpec{
			Method: http.MethodGet, Path: "/api/settings",
			ZoneScope: ZoneScopeZoneParam, AuthRequired: true, Mutates: false,
			WorkspaceScope: WorkspaceScopeRead, MinWorkspaceRole: WorkspaceRoleViewer,
			WorkspaceHandler: (*Server).serveWorkspaceSettings,
		},
		bind: func(s *Server) http.HandlerFunc { return s.handleGetSettings },
	},
	{
		spec: RouteSpec{Method: http.MethodPost, Path: "/api/settings/open-codex", ZoneScope: ZoneScopeSecureOnly, AuthRequired: true, Mutates: true, WorkspaceScope: WorkspaceScopeNodeOnly},
		bind: func(s *Server) http.HandlerFunc { return s.handleManagedCodex },
	},
	{
		spec: RouteSpec{Method: http.MethodPost, Path: "/api/settings", ZoneScope: ZoneScopeSecureOnly, AuthRequired: true, Mutates: true, WorkspaceScope: WorkspaceScopeNodeOnly},
		bind: func(s *Server) http.HandlerFunc { return s.handleSaveSettings },
	},
	{
		spec: RouteSpec{Method: http.MethodGet, Path: "/api/doctor", ZoneScope: ZoneScopeSecureOnly, AuthRequired: true, Mutates: false, WorkspaceScope: WorkspaceScopeNodeOnly},
		bind: func(s *Server) http.HandlerFunc { return s.handleDoctor },
	},
	{
		spec: RouteSpec{Method: http.MethodGet, Path: "/api/a2a/card", ZoneScope: ZoneScopeSecureOnly, AuthRequired: true, Mutates: false, WorkspaceScope: WorkspaceScopeNodeOnly},
		bind: func(s *Server) http.HandlerFunc { return s.handleGetA2ACard },
	},
	{
		spec: RouteSpec{
			Method: http.MethodPost, Path: "/api/stream/ticket",
			ZoneScope: ZoneScopeZoneParam, AuthRequired: true, Mutates: true,
			WorkspaceScope: WorkspaceScopeCustom, MinWorkspaceRole: WorkspaceRoleViewer,
			WorkspaceHandler: func(s *Server, w http.ResponseWriter, r *http.Request, wc workspaceRequestContext) {
				s.issueStreamTicket(w, r, wc.current.ID)
			},
		},
		bind: func(s *Server) http.HandlerFunc { return s.handleStreamTicket },
	},
	{
		spec: RouteSpec{Method: http.MethodGet, Path: "/api/stream", ZoneScope: ZoneScopeZoneParam, AuthRequired: true, Mutates: false, WorkspaceScope: WorkspaceScopeNodeOnly},
		bind: func(s *Server) http.HandlerFunc { return s.handleStream },
	},
	{
		spec: RouteSpec{Method: "", Path: "/", ZoneScope: ZoneScopePublic, AuthRequired: false, Mutates: false, WorkspaceScope: WorkspaceScopeNodeOnly},
		bind: func(s *Server) http.HandlerFunc { return s.handleAssetsOrCleanURL },
	},
}

var routeSpecsByPattern map[string]RouteSpec

func init() {
	routeSpecsByPattern = make(map[string]RouteSpec, len(httpRouteDefs))
	for i := range httpRouteDefs {
		def := &httpRouteDefs[i]
		pattern := def.spec.Pattern()
		if pattern == "" {
			panic("web: route spec has empty pattern")
		}
		if !def.spec.ZoneScope.Valid() {
			panic(fmt.Sprintf("web: route %q has invalid ZoneScope %q", pattern, def.spec.ZoneScope))
		}
		if def.spec.WorkspaceZoneScope != "" && !def.spec.WorkspaceZoneScope.Valid() {
			panic(fmt.Sprintf("web: route %q has invalid WorkspaceZoneScope %q", pattern, def.spec.WorkspaceZoneScope))
		}
		if !def.spec.WorkspaceScope.Valid() {
			panic(fmt.Sprintf("web: route %q has invalid WorkspaceScope %q", pattern, def.spec.WorkspaceScope))
		}
		if def.spec.WorkspaceScope != WorkspaceScopeNodeOnly && def.spec.MinWorkspaceRole == WorkspaceRoleNone {
			switch def.spec.WorkspaceScope {
			case WorkspaceScopeRead:
				def.spec.MinWorkspaceRole = WorkspaceRoleViewer
			case WorkspaceScopeCaseMutation, WorkspaceScopeReleaseMutation:
				def.spec.MinWorkspaceRole = WorkspaceRoleOperator
			case WorkspaceScopeCustom:
				def.spec.MinWorkspaceRole = WorkspaceRoleViewer
			}
		}
		if def.spec.WorkspaceScope != WorkspaceScopeNodeOnly && !def.spec.MinWorkspaceRole.Valid() {
			panic(fmt.Sprintf("web: route %q has invalid MinWorkspaceRole %q", pattern, def.spec.MinWorkspaceRole))
		}
		if def.bind == nil {
			panic(fmt.Sprintf("web: route %q has nil handler binder", pattern))
		}
		if _, dup := routeSpecsByPattern[pattern]; dup {
			panic(fmt.Sprintf("web: duplicate HTTP route registration %q", pattern))
		}
		routeSpecsByPattern[pattern] = def.spec
	}
}

// HTTPRouteSpecs returns a copy of all registered HTTP route metadata specs.
// Used by architecture security audits and workspace coverage checks as the
// single source of truth without requiring a live Server instance.
func HTTPRouteSpecs() []RouteSpec {
	out := make([]RouteSpec, len(httpRouteDefs))
	for i, def := range httpRouteDefs {
		out[i] = def.spec
	}
	return out
}

// LookupRouteSpec returns the RouteSpec registered for a ServeMux pattern.
func LookupRouteSpec(pattern string) (RouteSpec, bool) {
	spec, ok := routeSpecsByPattern[pattern]
	return spec, ok
}

// RouteSpecs returns all HTTP RouteSpecs bound to this Server instance.
func (s *Server) RouteSpecs() []RouteSpec {
	out := make([]RouteSpec, len(httpRouteDefs))
	for i, def := range httpRouteDefs {
		spec := def.spec
		spec.Handler = def.bind(s)
		out[i] = spec
	}
	return out
}
