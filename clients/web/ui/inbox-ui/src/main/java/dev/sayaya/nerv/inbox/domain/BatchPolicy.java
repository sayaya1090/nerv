package dev.sayaya.nerv.inbox.domain;

import java.util.Arrays;
import java.util.Collections;
import java.util.HashSet;
import java.util.Set;

/**
 * Pure-Java low-risk batch triage eligibility and approval option resolution policy.
 * High-risk and governance-restricted decisions are strictly excluded from batch approval
 * so operators always review their evidence individually.
 */
public final class BatchPolicy {
    private static final Set<String> HIGH_RISK_OR_RESTRICTED_KINDS = Collections.unmodifiableSet(new HashSet<>(Arrays.asList(
            "declassify",
            "deploy_approve",
            "protected_paths",
            "tainted_merge_approve",
            "pact_ratify",
            "contract_retire",
            "untaint_approve"
    )));

    private BatchPolicy() {}

    public static boolean isHighRiskOrRestrictedKind(String kind) {
        return kind != null && HIGH_RISK_OR_RESTRICTED_KINDS.contains(kind.trim());
    }

    public static boolean isApprovalOption(String optionId) {
        if (optionId == null) return false;
        String id = optionId.trim();
        if (id.isEmpty()) return false;
        if ("defer".equals(id) || "abort_case".equals(id) || "answer_text".equals(id) || "custom_directive".equals(id)) {
            return false;
        }
        return !id.startsWith("reject_") && !id.startsWith("deny_") && !id.startsWith("dismiss_");
    }

    public static String resolveApproveOption(DecisionCardModel item) {
        if (item == null) return "";
        String rec = item.recommendation();
        if (isApprovalOption(rec) && (item.optionIds().isEmpty() || item.optionIds().contains(rec))) {
            return rec;
        }
        for (String optId : item.optionIds()) {
            if (isApprovalOption(optId)) {
                return optId.trim();
            }
        }
        return "";
    }

    public static boolean isBatchApproveEligible(DecisionCardModel item) {
        if (item == null) return false;
        if (item.resolved()) return false;
        if ("high".equals(item.riskTier())) return false;
        if (isHighRiskOrRestrictedKind(item.kind())) return false;
        return !resolveApproveOption(item).isEmpty();
    }
}
