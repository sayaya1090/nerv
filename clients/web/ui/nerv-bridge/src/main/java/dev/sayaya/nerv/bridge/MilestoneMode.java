package dev.sayaya.nerv.bridge;

/**
 * Shared release milestone execution mode constants matching the backend NERV API wire contract.
 */
public enum MilestoneMode {
    CI_AUTO("ci_auto"),
    SCRIPT("script"),
    AGENT_AUTO("agent_auto"),
    MANUAL("manual"),
    UNKNOWN("");

    private final String wire;

    MilestoneMode(String wire) {
        this.wire = wire;
    }

    public String wire() {
        return wire;
    }

    public boolean matches(String value) {
        return value != null && wire.equals(value.trim());
    }

    public boolean isAutomated() {
        return this == CI_AUTO || this == SCRIPT || this == AGENT_AUTO;
    }

    public static MilestoneMode fromWire(String raw) {
        if (raw == null) return UNKNOWN;
        String s = raw.trim();
        for (MilestoneMode m : values()) {
            if (m != UNKNOWN && m.wire.equals(s)) return m;
        }
        return UNKNOWN;
    }
}
