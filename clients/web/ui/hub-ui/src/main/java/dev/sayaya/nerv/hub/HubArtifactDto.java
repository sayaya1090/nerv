package dev.sayaya.nerv.hub;

/**
 * CASE-NERV-1252: Pure immutable DTO for Hub artifact metadata (zero GWT/DOM dependencies).
 */
public final class HubArtifactDto {
    public final String artifactUri;
    public final String version;
    public final int versionNumber;
    public final String originZone;
    public final boolean tainted;
    public final boolean stale;

    public HubArtifactDto(
            String artifactUri,
            String version,
            int versionNumber,
            String originZone,
            boolean tainted,
            boolean stale
    ) {
        this.artifactUri = artifactUri == null ? "" : artifactUri;
        this.version = version == null ? "" : version;
        this.versionNumber = Math.max(0, versionNumber);
        this.originZone = originZone == null ? "" : originZone;
        this.tainted = tainted;
        this.stale = stale;
    }

    public String key() {
        return artifactUri + "@v" + version + "|" + originZone;
    }

    public String bucket() {
        if (tainted) return "tainted";
        if (stale) return "stale";
        return "clean";
    }

    public String tone(boolean isLatest) {
        if (tainted) return "error";
        if (stale) return "warn";
        if (!isLatest) return "neutral";
        return "open".equals(originZone) ? "active" : "done";
    }
}
