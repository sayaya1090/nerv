package dev.sayaya.nerv.agents;

/**
 * CASE-NERV-1275: Pure Java Mapper for Agent runtime status & quota normalization (zero DOM/GWT dependencies).
 */
public final class AgentRuntimeMapper {
    private AgentRuntimeMapper() {}

    public static AgentRuntimeDto fromRaw(String runtimeId, String delegate, String rawStatus, String rawQuotaStatus, boolean stale) {
        String id = trim(runtimeId);
        String del = trim(delegate);
        String bucket = normalizeStatusBucket(rawStatus);
        String qStatus = trim(rawQuotaStatus).toLowerCase();
        if (qStatus.isEmpty()) qStatus = "unsupported";
        return new AgentRuntimeDto(id, del, bucket, qStatus, stale);
    }

    public static String normalizeStatusBucket(String rawStatus) {
        String s = trim(rawStatus).toLowerCase();
        if ("running".equals(s) || "busy".equals(s) || "active".equals(s)) return "running";
        if ("error".equals(s) || "failed".equals(s) || "unhealthy".equals(s)) return "error";
        return "idle";
    }

    private static String trim(String s) {
        return s == null ? "" : s.trim();
    }
}
