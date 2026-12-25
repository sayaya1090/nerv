package dev.sayaya.nerv.inbox;

/**
 * Presentation strategy for rendering the unified Inbox presenter either on
 * the full `/inbox` page or inside the global slide-over `#inbox-drawer`.
 */
enum InboxSurface {
    PAGE,
    DRAWER;

    boolean isDrawer() {
        return this == DRAWER;
    }

    String cardClassName() {
        return this == DRAWER ? "inbox-card inbox-drawer-gwt-card" : "inbox-card";
    }
}
