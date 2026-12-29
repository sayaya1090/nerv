package dev.sayaya.nerv.settings;

/**
 * CASE-NERV-1275: Pure Java DTO for Settings access scope (zero DOM/GWT dependencies).
 */
public final class SettingsScopeDto {
    public final String zone;
    public final String workspaceId;
    public final String workspaceRole;
    public final boolean canManage;
    public final boolean isManagerSession;

    public SettingsScopeDto(String zone, String workspaceId, String workspaceRole, boolean canManage, boolean isManagerSession) {
        this.zone = zone;
        this.workspaceId = workspaceId;
        this.workspaceRole = workspaceRole;
        this.canManage = canManage;
        this.isManagerSession = isManagerSession;
    }

    public boolean isWorkspaceScoped() {
        return !workspaceId.isEmpty();
    }

    public boolean canAdminWorkspace() {
        return canManage || "admin".equals(workspaceRole);
    }

    public String mode() {
        if (isWorkspaceScoped()) return "workspace";
        return canManage ? "node_admin" : "viewer";
    }
}
