package dev.sayaya.nerv.bridge;

/**
 * Shared decision risk tier constants matching the backend NERV API wire contract.
 */
public enum RiskTier {
    LOW("low"),
    MEDIUM("medium"),
    HIGH("high"),
    UNKNOWN("");

    private final String wire;

    RiskTier(String wire) {
        this.wire = wire;
    }

    public String wire() {
        return wire;
    }

    public boolean matches(String value) {
        return value != null && wire.equals(value.trim());
    }

    public static RiskTier fromWire(String raw) {
        if (raw == null) return UNKNOWN;
        String s = raw.trim();
        for (RiskTier t : values()) {
            if (t != UNKNOWN && t.wire.equals(s)) return t;
        }
        return UNKNOWN;
    }
}
