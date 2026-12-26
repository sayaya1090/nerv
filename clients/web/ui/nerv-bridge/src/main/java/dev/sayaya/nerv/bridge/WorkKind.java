package dev.sayaya.nerv.bridge;

/**
 * Shared companion workload item kind constants matching the backend API contract.
 */
public enum WorkKind {
    CASE("case"),
    ROUTINE("routine");

    private final String wire;

    WorkKind(String wire) {
        this.wire = wire;
    }

    public String wire() {
        return wire;
    }

    public boolean matches(String value) {
        return value != null && wire.equals(value.trim());
    }

    public static WorkKind fromWire(String raw) {
        if (raw != null && ROUTINE.wire.equals(raw.trim())) return ROUTINE;
        return CASE;
    }
}
