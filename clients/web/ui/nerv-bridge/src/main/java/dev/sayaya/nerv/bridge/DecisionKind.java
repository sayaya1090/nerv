package dev.sayaya.nerv.bridge;

/**
 * Shared inbox decision kind constants matching the backend NERV API wire contract.
 */
public enum DecisionKind {
    CASE_PROPOSE("case_propose"),
    CASE_PROPOSAL("case_proposal"),
    DEPLOY_APPROVE("deploy_approve"),
    MILESTONE_WAIVE("milestone_waive"),
    RELEASE_FAILURE_TRIAGE("release_failure_triage"),
    AGENT_CLARIFY("agent_clarify"),
    DECLASSIFY("declassify"),
    PROTECTED_PATHS("protected_paths"),
    PACT_RATIFY("pact_ratify"),
    UNKNOWN("");

    private final String wire;

    DecisionKind(String wire) {
        this.wire = wire;
    }

    public String wire() {
        return wire;
    }

    public boolean matches(String value) {
        return value != null && wire.equals(value.trim());
    }

    public boolean isCaseProposal() {
        return this == CASE_PROPOSE || this == CASE_PROPOSAL;
    }

    public static DecisionKind fromWire(String raw) {
        if (raw == null) return UNKNOWN;
        String s = raw.trim();
        for (DecisionKind k : values()) {
            if (k != UNKNOWN && k.wire.equals(s)) return k;
        }
        return UNKNOWN;
    }
}
