package dev.sayaya.nerv.agents;

/**
 * CASE-NERV-1275: Pure Java DTO for an Agent runtime entry (zero DOM/GWT dependencies).
 */
public final class AgentRuntimeDto {
    public final String runtimeId;
    public final String delegate;
    public final String statusBucket;
    public final String quotaStatus;
    public final boolean stale;

    public AgentRuntimeDto(String runtimeId, String delegate, String statusBucket, String quotaStatus, boolean stale) {
        this.runtimeId = runtimeId;
        this.delegate = delegate;
        this.statusBucket = statusBucket;
        this.quotaStatus = quotaStatus;
        this.stale = stale;
    }

    public boolean matchesFilter(String filterBucket, String query) {
        if (filterBucket != null && !filterBucket.isEmpty() && !"all".equals(filterBucket) && !filterBucket.equals(statusBucket)) {
            return false;
        }
        if (query == null || query.trim().isEmpty()) return true;
        String q = query.trim().toLowerCase();
        return runtimeId.toLowerCase().contains(q) || delegate.toLowerCase().contains(q);
    }
}
