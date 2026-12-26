package dev.sayaya.nerv.bridge;

/**
 * Shared autonomous routine status constants matching the backend NERV API wire contract.
 */
public enum RoutineStatus {
    IDLE("idle"),
    RUNNING("running"),
    OK("ok"),
    BACKOFF("backoff"),
    PAUSED("paused"),
    DISABLED("disabled"),
    UNKNOWN("");

    private final String wire;

    RoutineStatus(String wire) {
        this.wire = wire;
    }

    public String wire() {
        return wire;
    }

    public boolean matches(String value) {
        return value != null && wire.equals(value.trim());
    }

    public boolean isWarn() {
        return this == PAUSED || this == BACKOFF;
    }

    public static RoutineStatus fromWire(String raw) {
        if (raw == null) return UNKNOWN;
        String s = raw.trim();
        for (RoutineStatus st : values()) {
            if (st != UNKNOWN && st.wire.equals(s)) return st;
        }
        return UNKNOWN;
    }
}
