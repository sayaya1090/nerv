package dev.sayaya.nerv.hub;

/**
 * CASE-NERV-1252: Pure DTO mapper for {@link HubArtifactDto} (zero GWT/DOM dependencies).
 */
public final class HubArtifactMapper {
    private HubArtifactMapper() {}

    public static int parseVersion(String rawVersion) {
        if (rawVersion == null) return 0;
        String trimmed = rawVersion.trim();
        if (trimmed.isEmpty()) return 0;
        try {
            return Math.max(0, Integer.parseInt(trimmed));
        } catch (NumberFormatException ignored) {
            return 0;
        }
    }

    public static HubArtifactDto fromRaw(
            String artifactUri,
            String version,
            String originZone,
            String taintedFlag,
            String staleFlag
    ) {
        return new HubArtifactDto(
                artifactUri == null ? "" : artifactUri.trim(),
                version == null ? "" : version.trim(),
                parseVersion(version),
                originZone == null ? "" : originZone.trim(),
                "true".equalsIgnoreCase(taintedFlag == null ? "" : taintedFlag.trim()),
                "true".equalsIgnoreCase(staleFlag == null ? "" : staleFlag.trim())
        );
    }
}
