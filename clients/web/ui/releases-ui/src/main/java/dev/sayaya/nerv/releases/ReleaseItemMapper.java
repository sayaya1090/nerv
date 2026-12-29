package dev.sayaya.nerv.releases;

/**
 * CASE-NERV-1275: Pure Java Mapper for Release state & tone normalization (zero DOM/GWT dependencies).
 */
public final class ReleaseItemMapper {
    private ReleaseItemMapper() {}

    public static ReleaseItemDto fromRaw(String releaseId, String version, String state, String archivedAt) {
        String id = trim(releaseId);
        String ver = trim(version);
        String st = trim(state).toLowerCase();
        String arch = trim(archivedAt);
        return new ReleaseItemDto(id, ver, st, toneForState(st), arch);
    }

    public static String toneForState(String state) {
        String s = trim(state).toLowerCase();
        if ("released".equals(s) || "done".equals(s)) return "done";
        if ("failed".equals(s) || "rolled_back".equals(s)) return "failed";
        if ("blocked".equals(s) || "conflict".equals(s)) return "blocked";
        return "active";
    }

    private static String trim(String s) {
        return s == null ? "" : s.trim();
    }
}
