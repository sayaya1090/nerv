package dev.sayaya.nerv.shell;

/**
 * Pure state calculation for the two-column navigation rail (adapted from {@code magi/clients/web/ui/shell-ui}
 * {@code RailModes}):
 * <ul>
 *   <li>Collapsed + tools ≤ 1 → menu {@code COLLAPSE} (96dp icon+short-label rail) · tool {@code HIDE}.</li>
 *   <li>Collapsed + tools &gt; 1 (not dismissed) → menu {@code HIDE} · tool {@code EXPAND} on hover else {@code COLLAPSE}.</li>
 *   <li>Drawer open ({@code body[nav="open"]}) → menu {@code EXPAND} (full floating drawer with supporting text).</li>
 * </ul>
 */
public final class RailModes {
    public enum State { EXPAND, COLLAPSE, HIDE }

    private RailModes() {}

    public static State menu(boolean drawerOpen, int toolCount, boolean dismissed) {
        if (drawerOpen) return State.EXPAND;
        boolean toolsTakeTheRail = toolCount > 1 && !dismissed;
        return toolsTakeTheRail ? State.HIDE : State.COLLAPSE;
    }

    public static State tool(boolean drawerOpen, int toolCount, boolean hovering, boolean dismissed) {
        if (toolCount <= 1) return State.HIDE;
        if (drawerOpen) return State.EXPAND;
        if (dismissed) return State.HIDE;
        return hovering ? State.EXPAND : State.COLLAPSE;
    }

    public static String word(State s) {
        switch (s) {
            case EXPAND: return "expand";
            case COLLAPSE: return "collapse";
            default: return "hide";
        }
    }
}
