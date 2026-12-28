package dev.sayaya.nerv.bridge;

/**
 * Shared release milestone status constants matching the backend NERV API wire contract.
 */
public enum MilestoneStatus {
    PENDING("pending"),
    RUNNING("running"),
    PASSED("passed"),
    BLOCKED("blocked"),
    FAILED("failed"),
    WAIVED("waived"),
    UNKNOWN("");

    private final String wire;

    MilestoneStatus(String wire) {
        this.wire = wire;
    }

    public String wire() {
        return wire;
    }

    public boolean matches(String value) {
        return value != null && wire.equals(value.trim());
    }

    public boolean isDone() {
        return this == PASSED || this == WAIVED;
    }

    public static MilestoneStatus fromWire(String raw) {
        if (raw == null) return UNKNOWN;
        String s = raw.trim();
        for (MilestoneStatus st : values()) {
            if (st != UNKNOWN && st.wire.equals(s)) return st;
        }
        return UNKNOWN;
    }
}
