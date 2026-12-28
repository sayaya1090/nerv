package dev.sayaya.nerv.bridge;

/**
 * Shared release lifecycle state constants matching the backend NERV API wire contract.
 */
public enum ReleaseState {
    PLANNING("planning"),
    TESTING("testing"),
    READY("ready"),
    DEPLOYING("deploying"),
    BACK_MERGING("back_merging"),
    RELEASED("released"),
    ROLLING_BACK("rolling_back"),
    ROLLED_BACK("rolled_back"),
    ABORTED("aborted"),
    UNKNOWN("");

    private final String wire;

    ReleaseState(String wire) {
        this.wire = wire;
    }

    public String wire() {
        return wire;
    }

    public boolean matches(String value) {
        return value != null && wire.equals(value.trim());
    }

    public boolean isFinalized() {
        return this == RELEASED || this == ROLLED_BACK;
    }

    public boolean isInFlight() {
        return this == BACK_MERGING || this == DEPLOYING || this == ROLLING_BACK;
    }

    public static ReleaseState fromWire(String raw) {
        if (raw == null) return UNKNOWN;
        String s = raw.trim();
        for (ReleaseState st : values()) {
            if (st != UNKNOWN && st.wire.equals(s)) return st;
        }
        return UNKNOWN;
    }
}
