package zone

import "testing"

func TestDeploymentTierEnumValidationAndPolicies(t *testing.T) {
	t.Parallel()
	for _, tier := range []DeploymentTier{TierStandard, TierHybridZones, TierVPCPrivate, TierAirgapped} {
		if !tier.Valid() {
			t.Fatalf("expected %q to be valid", tier)
		}
	}
	for _, invalid := range []DeploymentTier{"", "unknown", "AIRGAPPED", "prod"} {
		if invalid.Valid() {
			t.Fatalf("expected %q to be invalid", invalid)
		}
	}
	if NormalizeDeploymentTier("  AirGapped ") != TierAirgapped {
		t.Fatalf("NormalizeDeploymentTier failed")
	}
	if !TierAirgapped.ForbidsOpenZone() || !TierVPCPrivate.ForbidsOpenZone() {
		t.Fatalf("airgapped and vpc-private must forbid open zone")
	}
	if TierHybridZones.ForbidsOpenZone() || TierStandard.ForbidsOpenZone() {
		t.Fatalf("hybrid-zones and standard must allow open zone")
	}
	if !TierAirgapped.ForbidsExternalConnectors() || TierVPCPrivate.ForbidsExternalConnectors() {
		t.Fatalf("only airgapped should forbid external connectors")
	}
	if !(TierAirgapped.Rank() > TierVPCPrivate.Rank() && TierVPCPrivate.Rank() > TierHybridZones.Rank() && TierHybridZones.Rank() > DeploymentTier("unknown").Rank()) {
		t.Fatalf("unexpected deployment tier strictness ranks")
	}
}

func TestCallerRoleEnumValidation(t *testing.T) {
	t.Parallel()
	for _, r := range []CallerRole{RoleNodeAdmin, RoleMember, RoleAdmin, RoleOperator, RoleViewer} {
		if !r.Valid() {
			t.Fatalf("expected role %q to be valid", r)
		}
	}
	for _, invalid := range []CallerRole{"", "superuser", "VIEWER"} {
		if invalid.Valid() {
			t.Fatalf("expected role %q to be invalid", invalid)
		}
	}
	if NormalizeCallerRole("  Operator ") != RoleOperator {
		t.Fatalf("NormalizeCallerRole failed")
	}
	if !RoleAdmin.ValidWorkspaceRole() || !RoleOperator.ValidWorkspaceRole() || !RoleViewer.ValidWorkspaceRole() {
		t.Fatalf("admin/operator/viewer must be valid workspace roles")
	}
	if RoleNodeAdmin.ValidWorkspaceRole() || RoleMember.ValidWorkspaceRole() {
		t.Fatalf("node_admin/member must not be workspace roles")
	}
	if !RoleViewer.IsReadOnly() || RoleViewer.CanOperate() {
		t.Fatalf("viewer must be read-only")
	}
	if !RoleOperator.CanOperate() || !RoleAdmin.CanOperate() || !RoleNodeAdmin.CanOperate() {
		t.Fatalf("operator/admin/node_admin must be allowed to operate")
	}
}
