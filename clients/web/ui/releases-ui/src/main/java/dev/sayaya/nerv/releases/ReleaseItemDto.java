package dev.sayaya.nerv.releases;

/**
 * CASE-NERV-1275: Pure Java DTO for a Release summary item (zero DOM/GWT dependencies).
 */
public final class ReleaseItemDto {
    public final String releaseId;
    public final String version;
    public final String state;
    public final String tone;
    public final String archivedAt;

    public ReleaseItemDto(String releaseId, String version, String state, String tone, String archivedAt) {
        this.releaseId = releaseId;
        this.version = version;
        this.state = state;
        this.tone = tone;
        this.archivedAt = archivedAt;
    }

    public boolean isArchived() {
        return !archivedAt.isEmpty();
    }

    public boolean matchesQuery(String query) {
        if (query == null || query.trim().isEmpty()) return true;
        String q = query.trim().toLowerCase();
        return releaseId.toLowerCase().contains(q) || version.toLowerCase().contains(q) || state.toLowerCase().contains(q);
    }
}
