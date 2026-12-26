package dev.sayaya.nerv.bridge;

/**
 * Shared deployment environment kind constants matching the backend NERV API wire contract.
 */
public enum EnvironmentKind {
    STAGING("staging"),
    PRODUCTION("production"),
    POST_RELEASE("post_release"),
    UNKNOWN("");

    private final String wire;

    EnvironmentKind(String wire) {
        this.wire = wire;
    }

    public String wire() {
        return wire;
    }

    public boolean matches(String value) {
        if (value == null) return false;
        String s = value.trim().toLowerCase();
        if (this == PRODUCTION && "prod".equals(s)) return true;
        return wire.equals(s);
    }

    public static EnvironmentKind fromWire(String raw) {
        if (raw == null) return UNKNOWN;
        String s = raw.trim().toLowerCase();
        if ("prod".equals(s)) return PRODUCTION;
        for (EnvironmentKind env : values()) {
            if (env != UNKNOWN && env.wire.equals(s)) return env;
        }
        return UNKNOWN;
    }
}
