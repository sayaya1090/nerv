package zone

import "strings"

// DeploymentTier declares the network/zone isolation posture enforced across a NERV node.
type DeploymentTier string

const (
	TierStandard    DeploymentTier = "standard"
	TierHybridZones DeploymentTier = "hybrid-zones"
	TierVPCPrivate  DeploymentTier = "vpc-private"
	TierAirgapped   DeploymentTier = "airgapped"
)

// NormalizeDeploymentTier trims whitespace and lowercases a raw deployment_tier value.
func NormalizeDeploymentTier(raw string) DeploymentTier {
	return DeploymentTier(strings.ToLower(strings.TrimSpace(raw)))
}

// Valid reports whether t is a recognized non-empty DeploymentTier value.
func (t DeploymentTier) Valid() bool {
	switch t {
	case TierStandard, TierHybridZones, TierVPCPrivate, TierAirgapped:
		return true
	default:
		return false
	}
}

// ForbidsOpenZone reports whether the deployment tier prohibits open-zone seats, cases, and egress.
func (t DeploymentTier) ForbidsOpenZone() bool {
	return t == TierAirgapped || t == TierVPCPrivate
}

// ForbidsExternalConnectors reports whether external network connectors are disabled under this tier.
func (t DeploymentTier) ForbidsExternalConnectors() bool {
	return t == TierAirgapped
}

// ForbidsPublicPush reports whether pushing to public external hosts is disallowed under this tier.
func (t DeploymentTier) ForbidsPublicPush() bool {
	return t == TierAirgapped || t == TierVPCPrivate
}

// Rank returns a monotonic strictness rank used to enforce non-downgrade transitions.
// Unknown or empty tiers return 0 (least restrictive).
func (t DeploymentTier) Rank() int {
	switch t {
	case TierAirgapped:
		return 3
	case TierVPCPrivate:
		return 2
	case TierHybridZones, TierStandard:
		return 1
	default:
		return 0
	}
}

// CallerRole classifies the authenticated caller's role across web sessions, workspace grants, and MCP turns.
type CallerRole string

const (
	RoleNodeAdmin CallerRole = "node_admin"
	RoleMember    CallerRole = "member"
	RoleAdmin     CallerRole = "admin"
	RoleOperator  CallerRole = "operator"
	RoleViewer    CallerRole = "viewer"
)

// NormalizeCallerRole trims whitespace and lowercases a raw role string.
func NormalizeCallerRole(raw string) CallerRole {
	return CallerRole(strings.ToLower(strings.TrimSpace(raw)))
}

// Valid reports whether r is any recognized CallerRole enum value.
func (r CallerRole) Valid() bool {
	switch r {
	case RoleNodeAdmin, RoleMember, RoleAdmin, RoleOperator, RoleViewer:
		return true
	default:
		return false
	}
}

// ValidWorkspaceRole reports whether r is a valid workspace-scoped role (admin, operator, viewer).
func (r CallerRole) ValidWorkspaceRole() bool {
	switch r {
	case RoleAdmin, RoleOperator, RoleViewer:
		return true
	default:
		return false
	}
}

// IsReadOnly reports whether r is restricted to read-only operations.
func (r CallerRole) IsReadOnly() bool {
	return r == RoleViewer
}

// CanOperate reports whether r is allowed to execute mutating operations.
func (r CallerRole) CanOperate() bool {
	switch r {
	case RoleNodeAdmin, RoleAdmin, RoleOperator:
		return true
	default:
		return false
	}
}
