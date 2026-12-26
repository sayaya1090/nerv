package dev.sayaya.nerv.bridge;

/**
 * Shared case lifecycle state constants matching the backend NERV API wire contract.
 */
public enum CaseState {
    TRIAGE("triage"),
    INVESTIGATING("investigating"),
    COORDINATING("coordinating"),
    CELL_RUNNING("cell_running"),
    BLOCKED_ON_DECISION("blocked_on_decision"),
    AT_RISK("at_risk"),
    VERIFIED("verified"),
    CLOSED("closed"),
    UNKNOWN("");

    private final String wire;

    CaseState(String wire) {
        this.wire = wire;
    }

    public String wire() {
        return wire;
    }

    public boolean matches(String value) {
        return value != null && wire.equals(value.trim());
    }

    public boolean isTerminal() {
        return this == VERIFIED || this == CLOSED;
    }

    public boolean isAlert() {
        return this == AT_RISK || this == BLOCKED_ON_DECISION;
    }

    public static CaseState fromWire(String raw) {
        if (raw == null) return UNKNOWN;
        String s = raw.trim();
        for (CaseState st : values()) {
            if (st != UNKNOWN && st.wire.equals(s)) return st;
        }
        return UNKNOWN;
    }
}
