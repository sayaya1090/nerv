package dev.sayaya.nerv.seats;

/**
 * CASE-NERV-1275: Pure Java DTO for a Companion seat summary (zero DOM/GWT dependencies).
 */
public final class SeatSummaryDto {
    public final String seatId;
    public final String displayName;
    public final String zone;
    public final String delegate;
    public final boolean busy;

    public SeatSummaryDto(String seatId, String displayName, String zone, String delegate, boolean busy) {
        this.seatId = seatId;
        this.displayName = displayName;
        this.zone = zone;
        this.delegate = delegate;
        this.busy = busy;
    }

    public String label() {
        return displayName.isEmpty() || displayName.equals(seatId) ? seatId : displayName + " (" + seatId + ")";
    }

    public boolean isSecure() {
        return "secure".equals(zone);
    }
}
