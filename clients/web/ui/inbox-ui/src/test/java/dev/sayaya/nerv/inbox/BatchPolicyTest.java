package dev.sayaya.nerv.inbox;

import dev.sayaya.nerv.inbox.domain.BatchPolicy;
import dev.sayaya.nerv.inbox.domain.DecisionCardModel;
import org.junit.jupiter.api.Test;

import java.util.Arrays;
import java.util.Collections;

import static org.junit.jupiter.api.Assertions.*;

class BatchPolicyTest {

    @Test
    void blocksHighRiskTierAndRestrictedGovernanceKinds() {
        DecisionCardModel highRisk = new DecisionCardModel(
                "dec_1", "CASE-1", "case_propose", "high", false, "admit_case",
                Arrays.asList("admit_case", "defer"), "High risk proposal"
        );
        assertFalse(BatchPolicy.isBatchApproveEligible(highRisk));

        for (String kind : Arrays.asList(
                "declassify", "deploy_approve", "protected_paths",
                "tainted_merge_approve", "pact_ratify", "contract_retire", "untaint_approve"
        )) {
            assertTrue(BatchPolicy.isHighRiskOrRestrictedKind(kind), "expected restricted: " + kind);
            DecisionCardModel restricted = new DecisionCardModel(
                    "dec_" + kind, "CASE-2", kind, "low", false, "approve",
                    Arrays.asList("approve", "defer"), kind
            );
            assertFalse(BatchPolicy.isBatchApproveEligible(restricted), "must block batch approve for " + kind);
        }
    }

    @Test
    void excludesResolvedOrDeferOnlyDecisions() {
        DecisionCardModel resolved = new DecisionCardModel(
                "dec_r", "CASE-3", "case_propose", "low", true, "admit_case",
                Arrays.asList("admit_case", "defer"), "Already resolved"
        );
        assertFalse(BatchPolicy.isBatchApproveEligible(resolved));

        DecisionCardModel deferOnly = new DecisionCardModel(
                "dec_d", "CASE-4", "agent_clarify", "low", false, "defer",
                Arrays.asList("defer", "reject_proposal", "abort_case"), "No approval option"
        );
        assertEquals("", BatchPolicy.resolveApproveOption(deferOnly));
        assertFalse(BatchPolicy.isBatchApproveEligible(deferOnly));
    }

    @Test
    void resolvesRecommendationOrFirstValidApprovalOptionForLowRisk() {
        DecisionCardModel withRec = new DecisionCardModel(
                "dec_ok1", "CASE-5", "case_propose", "low", false, "admit_case",
                Arrays.asList("defer", "admit_case", "reject_proposal"), "Low risk proposal"
        );
        assertTrue(BatchPolicy.isBatchApproveEligible(withRec));
        assertEquals("admit_case", BatchPolicy.resolveApproveOption(withRec));

        DecisionCardModel fallbackFirst = new DecisionCardModel(
                "dec_ok2", "CASE-6", "agent_clarify", "medium", false, "",
                Arrays.asList("defer", "continue_run", "abort_case"), "Clarification"
        );
        assertTrue(BatchPolicy.isBatchApproveEligible(fallbackFirst));
        assertEquals("continue_run", BatchPolicy.resolveApproveOption(fallbackFirst));

        DecisionCardModel emptyOptionsWithRec = new DecisionCardModel(
                "dec_ok3", "CASE-7", "case_propose", "low", false, "admit_case",
                Collections.emptyList(), "Recommendation only"
        );
        assertEquals("admit_case", BatchPolicy.resolveApproveOption(emptyOptionsWithRec));
    }
}
