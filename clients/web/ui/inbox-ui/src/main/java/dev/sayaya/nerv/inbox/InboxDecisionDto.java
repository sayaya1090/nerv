package dev.sayaya.nerv.inbox;

/**
 * CASE-NERV-1275: Pure Java DTO for an Inbox decision item (zero DOM/GWT dependencies).
 */
public final class InboxDecisionDto {
    public final String caseId;
    public final String decisionId;
    public final String kind;
    public final String priority;
    public final boolean requiresEvidence;
    public final boolean batchEligible;

    public InboxDecisionDto(String caseId, String decisionId, String kind, String priority, boolean requiresEvidence, boolean batchEligible) {
        this.caseId = caseId;
        this.decisionId = decisionId;
        this.kind = kind;
        this.priority = priority;
        this.requiresEvidence = requiresEvidence;
        this.batchEligible = batchEligible;
    }

    public String key() {
        return caseId + "/" + decisionId;
    }

    public int priorityRank() {
        if ("critical".equals(priority)) return 0;
        if ("high".equals(priority)) return 1;
        if ("normal".equals(priority)) return 2;
        return 3;
    }
}
