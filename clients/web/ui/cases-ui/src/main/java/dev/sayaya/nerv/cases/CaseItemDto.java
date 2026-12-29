package dev.sayaya.nerv.cases;

/**
 * CASE-NERV-1275: Pure Java DTO for a Case summary item (zero DOM/GWT dependencies).
 */
public final class CaseItemDto {
    public final String caseId;
    public final String goal;
    public final String state;
    public final String lane;
    public final String archivedAt;

    public CaseItemDto(String caseId, String goal, String state, String lane, String archivedAt) {
        this.caseId = caseId;
        this.goal = goal;
        this.state = state;
        this.lane = lane;
        this.archivedAt = archivedAt;
    }

    public boolean isArchived() {
        return !archivedAt.isEmpty();
    }

    public boolean matchesQuery(String query) {
        if (query == null || query.trim().isEmpty()) return true;
        String q = query.trim().toLowerCase();
        return caseId.toLowerCase().contains(q) || goal.toLowerCase().contains(q) || state.toLowerCase().contains(q);
    }
}
