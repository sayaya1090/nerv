package dev.sayaya.nerv.seats;

/**
 * CASE-NERV-1275: Pure Java Mapper for Companion seat normalization (zero DOM/GWT dependencies).
 */
public final class SeatSummaryMapper {
    private SeatSummaryMapper() {}

    public static SeatSummaryDto fromRaw(String seatId, String displayName, String zone, String delegate, boolean busy) {
        String id = trim(seatId);
        String name = trim(displayName);
        String z = trim(zone).toLowerCase();
        if (z.isEmpty()) z = "secure";
        String del = trim(delegate);
        return new SeatSummaryDto(id, name, z, del, busy);
    }

    private static String trim(String s) {
        return s == null ? "" : s.trim();
    }
}
