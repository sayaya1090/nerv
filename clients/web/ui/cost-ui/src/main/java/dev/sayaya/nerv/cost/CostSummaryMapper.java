package dev.sayaya.nerv.cost;

/**
 * CASE-NERV-1252: Pure DTO mapper for {@link CostSummaryDto} (zero GWT/DOM dependencies).
 */
public final class CostSummaryMapper {
    private CostSummaryMapper() {}

    public static CostSummaryDto fromRaw(
            String zone,
            double totalTokens,
            double retryWasteTokens,
            double totalSpentCostUsd,
            double firstPassGateRate,
            int seatCount,
            int delegateCount,
            int activeCaseCount,
            int releaseCount
    ) {
        String cleanZone = zone == null ? "" : zone.trim();
        return new CostSummaryDto(
                cleanZone,
                Double.isFinite(totalTokens) ? totalTokens : 0.0,
                Double.isFinite(retryWasteTokens) ? retryWasteTokens : 0.0,
                Double.isFinite(totalSpentCostUsd) ? totalSpentCostUsd : 0.0,
                Double.isFinite(firstPassGateRate) ? firstPassGateRate : 0.0,
                seatCount,
                delegateCount,
                activeCaseCount,
                releaseCount
        );
    }
}
