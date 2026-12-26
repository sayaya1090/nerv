package dev.sayaya.nerv.bridge;

/**
 * Shared companion workload matrix column bucket constants matching the backend API contract.
 */
public enum WorkloadCol {
    QUEUED("queued"),
    RUNNING("running"),
    DONE("done");

    private final String wire;

    WorkloadCol(String wire) {
        this.wire = wire;
    }

    public String wire() {
        return wire;
    }

    public boolean matches(String value) {
        return value != null && wire.equals(value.trim());
    }

    public static WorkloadCol fromWire(String raw) {
        if (raw == null) return DONE;
        String s = raw.trim();
        for (WorkloadCol col : values()) {
            if (col.wire.equals(s)) return col;
        }
        return DONE;
    }
}
