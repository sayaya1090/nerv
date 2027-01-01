package dev.sayaya.nerv.cost;

import dev.sayaya.nerv.bridge.Host;

/**
 * CASE-NERV-1252: Gateway Port interface for cost-ui.
 * Decouples Cost screen presentation from static Host.* calls so cost-ui can be unit-tested
 * and extracted as a standalone feature plugin.
 */
public interface CostGateway {
    void registerScreen(Host.Renderer renderer);
    void navigate(String path);
    void loadOrgImpact(String workspaceId, int windowDays, Host.JsonCallback onDone);
    default String sortCompanionIds(String zone, String workspaceId, String seatIdsJson) { return seatIdsJson; }
    default void animateHeightChange(elemental2.dom.HTMLElement el, Host.CleanupCallback mutate) {
        if (mutate != null) mutate.run();
    }
}
