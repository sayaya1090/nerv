package dev.sayaya.nerv.cost;

import dev.sayaya.nerv.bridge.Host;

/**
 * CASE-NERV-1252: Default Host-backed adapter for {@link CostGateway}.
 */
public final class HostCostGateway implements CostGateway {
    @Override
    public void registerScreen(Host.Renderer renderer) {
        Host.register("cost", renderer);
    }

    @Override
    public void navigate(String path) {
        Host.go(path);
    }

    @Override
    public void loadOrgImpact(String workspaceId, int windowDays, Host.JsonCallback onDone) {
        Host.loadOrgImpact(workspaceId, windowDays, onDone);
    }

    @Override
    public String sortCompanionIds(String zone, String workspaceId, String seatIdsJson) {
        return Host.sortCompanionIds(zone, workspaceId, seatIdsJson);
    }

    @Override
    public void animateHeightChange(elemental2.dom.HTMLElement el, Host.CleanupCallback mutate) {
        Host.animateHeightChange(el, mutate);
    }
}
