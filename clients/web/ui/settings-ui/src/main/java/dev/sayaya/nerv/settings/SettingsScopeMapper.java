package dev.sayaya.nerv.settings;

/**
 * CASE-NERV-1275: Pure Java Mapper for Settings scope normalization (zero DOM/GWT dependencies).
 */
public final class SettingsScopeMapper {
    private SettingsScopeMapper() {}

    public static SettingsScopeDto fromRaw(String zone, String workspaceId, String workspaceRole, boolean canManage, boolean isManagerSession) {
        String z = trim(zone).toLowerCase();
        if (z.isEmpty()) z = "open";
        String ws = trim(workspaceId);
        String role = trim(workspaceRole).toLowerCase();
        return new SettingsScopeDto(z, ws, role, canManage, isManagerSession);
    }

    private static String trim(String s) {
        return s == null ? "" : s.trim();
    }
}
