package dev.sayaya.nerv.inbox.domain;

import java.util.ArrayList;
import java.util.Collections;
import java.util.List;
import java.util.Objects;

/**
 * Pure-Java immutable domain DTO representing an inbox decision card.
 */
public final class DecisionCardModel {
    private final String decisionId;
    private final String caseId;
    private final String kind;
    private final String riskTier;
    private final boolean resolved;
    private final String recommendation;
    private final List<String> optionIds;
    private final String headline;

    public DecisionCardModel(
            String decisionId,
            String caseId,
            String kind,
            String riskTier,
            boolean resolved,
            String recommendation,
            List<String> optionIds,
            String headline
    ) {
        this.decisionId = trim(decisionId);
        this.caseId = trim(caseId);
        this.kind = trim(kind);
        this.riskTier = trim(riskTier);
        this.resolved = resolved;
        this.recommendation = trim(recommendation);
        this.optionIds = optionIds == null
                ? Collections.emptyList()
                : Collections.unmodifiableList(new ArrayList<>(optionIds));
        this.headline = trim(headline);
    }

    public String decisionId() { return decisionId; }
    public String caseId() { return caseId; }
    public String cardKey() { return caseId + "/" + decisionId; }
    public String kind() { return kind; }
    public String riskTier() { return riskTier; }
    public boolean resolved() { return resolved; }
    public String recommendation() { return recommendation; }
    public List<String> optionIds() { return optionIds; }
    public String headline() { return headline; }

    private static String trim(String s) {
        return s == null ? "" : s.trim();
    }

    @Override
    public boolean equals(Object o) {
        if (this == o) return true;
        if (!(o instanceof DecisionCardModel)) return false;
        DecisionCardModel that = (DecisionCardModel) o;
        return resolved == that.resolved
                && Objects.equals(decisionId, that.decisionId)
                && Objects.equals(caseId, that.caseId)
                && Objects.equals(kind, that.kind)
                && Objects.equals(riskTier, that.riskTier)
                && Objects.equals(recommendation, that.recommendation)
                && Objects.equals(optionIds, that.optionIds)
                && Objects.equals(headline, that.headline);
    }

    @Override
    public int hashCode() {
        return Objects.hash(decisionId, caseId, kind, riskTier, resolved, recommendation, optionIds, headline);
    }
}
