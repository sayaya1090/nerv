package dev.sayaya.nerv.cases;

/**
 * CASE-NERV-1275: Pure Java Mapper for Case state -> lane normalization (zero DOM/GWT dependencies).
 */
public final class CaseItemMapper {
    private CaseItemMapper() {}

    public static CaseItemDto fromRaw(String caseId, String goal, String state, String archivedAt) {
        String id = trim(caseId);
        String g = trim(goal);
        String st = trim(state).toLowerCase();
        String arch = trim(archivedAt);
        return new CaseItemDto(id, g, st, laneForState(st), arch);
    }

    public static String laneForState(String state) {
        String s = trim(state).toLowerCase();
        if ("done".equals(s) || "closed".equals(s) || "aborted".equals(s) || "completed".equals(s)) return "done";
        if ("verify".equals(s) || "verifying".equals(s) || "review".equals(s) || "gate_waiting".equals(s)) return "verify";
        if ("cell_running".equals(s) || "running".equals(s) || "in_progress".equals(s) || "coordinating".equals(s)) return "running";
        return "queued";
    }

    private static String trim(String s) {
        return s == null ? "" : s.trim();
    }
}
