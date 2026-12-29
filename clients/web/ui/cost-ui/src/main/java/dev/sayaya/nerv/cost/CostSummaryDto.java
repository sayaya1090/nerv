package dev.sayaya.nerv.cost;

/**
 * CASE-NERV-1252: Pure immutable DTO for cost summary projection (zero GWT/DOM dependencies).
 */
public final class CostSummaryDto {
    public final String zone;
    public final double totalTokens;
    public final double totalRetryWasteTokens;
    public final double totalSpentCostUsd;
    public final double firstPassGateRate;
    public final int seatCount;
    public final int delegateCount;
    public final int activeCaseCount;
    public final int releaseCount;

    public CostSummaryDto(
            String zone,
            double totalTokens,
            double totalRetryWasteTokens,
            double totalSpentCostUsd,
            double firstPassGateRate,
            int seatCount,
            int delegateCount,
            int activeCaseCount,
            int releaseCount
    ) {
        this.zone = zone == null ? "" : zone;
        this.totalTokens = Math.max(0, totalTokens);
        this.totalRetryWasteTokens = Math.max(0, totalRetryWasteTokens);
        this.totalSpentCostUsd = Math.max(0, totalSpentCostUsd);
        this.firstPassGateRate = Math.max(0, firstPassGateRate);
        this.seatCount = Math.max(0, seatCount);
        this.delegateCount = Math.max(0, delegateCount);
        this.activeCaseCount = Math.max(0, activeCaseCount);
        this.releaseCount = Math.max(0, releaseCount);
    }

    public boolean isEmpty() {
        return seatCount == 0 && delegateCount == 0 && activeCaseCount == 0 && releaseCount == 0;
    }

    public double retryWasteRatioPct() {
        if (totalTokens <= 0) return 0.0;
        return (totalRetryWasteTokens / totalTokens) * 100.0;
    }
}
