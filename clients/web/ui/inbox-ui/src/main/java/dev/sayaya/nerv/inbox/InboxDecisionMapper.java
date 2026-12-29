package dev.sayaya.nerv.inbox;

/**
 * CASE-NERV-1275: Pure Java Mapper for Inbox decision normalization (zero DOM/GWT dependencies).
 */
public final class InboxDecisionMapper {
    private InboxDecisionMapper() {}

    public static InboxDecisionDto fromRaw(String caseId, String decisionId, String kind, String priority, boolean requiresEvidence) {
        String c = trim(caseId);
        String d = trim(decisionId);
        String k = trim(kind).toLowerCase();
        if (k.isEmpty()) k = "decision";
        String p = normalizePriority(priority);
        boolean batch = !requiresEvidence && !"deploy".equals(k) && !"declassify".equals(k);
        return new InboxDecisionDto(c, d, k, p, requiresEvidence, batch);
    }

    public static String normalizePriority(String raw) {
        String p = trim(raw).toLowerCase();
        if ("critical".equals(p) || "urgent".equals(p)) return "critical";
        if ("high".equals(p)) return "high";
        if ("low".equals(p)) return "low";
        return "normal";
    }

    private static String trim(String s) {
        return s == null ? "" : s.trim();
    }
}
