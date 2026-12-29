package dev.sayaya.nerv.agents;

import dev.sayaya.nerv.bridge.Host;

/**
 * CASE-NERV-1275: Default Host adapter implementing AgentsGateway.
 */
public final class HostAgentsGateway implements AgentsGateway {
    @Override public void register(String screen, Host.Renderer renderer) { Host.register(screen, renderer); }
    @Override public boolean canManage() { return Host.canManage(); }
    @Override public String getLang() { return Host.getLang(); }
    @Override public void go(String path) { Host.go(path); }
    @Override public void dismissLegacyCompanionOrder(String zone, String workspaceId) { Host.dismissLegacyCompanionOrder(zone, workspaceId); }
    @Override public String getCompanionOrderState(String zone, String workspaceId, String knownSeatIdsJson) { return Host.getCompanionOrderState(zone, workspaceId, knownSeatIdsJson); }
    @Override public void importLegacyCompanionOrder(String zone, String workspaceId, String knownSeatIdsJson) { Host.importLegacyCompanionOrder(zone, workspaceId, knownSeatIdsJson); }
    @Override public void loadCompanionOrder(String zone, String workspaceId) { Host.loadCompanionOrder(zone, workspaceId); }
    @Override public void onCompanionOrderChange(Host.CleanupCallback onChanged) { Host.onCompanionOrderChange(onChanged); }
    @Override public void openCaseSteer(String caseId) { Host.openCaseSteer(caseId); }
    @Override public void refreshAgentQuota(String runtimeId, Host.JsonCallback onDone) { Host.refreshAgentQuota(runtimeId, onDone); }
    @Override public String reorderCompanionIds(String zone, String workspaceId, String allKnownJson, String visibleJson, String movedId, String targetIdOrDelta) { return Host.reorderCompanionIds(zone, workspaceId, allKnownJson, visibleJson, movedId, targetIdOrDelta); }
    @Override public void resetCompanionOrder(String zone, String workspaceId) { Host.resetCompanionOrder(zone, workspaceId); }
    @Override public void saveCompanionOrder(String zone, String workspaceId, String seatIdsJson, String knownSeatIdsJson) { Host.saveCompanionOrder(zone, workspaceId, seatIdsJson, knownSeatIdsJson); }
    @Override public void steerCase(String caseId, String bodyJson, Host.JsonCallback onDone) { Host.steerCase(caseId, bodyJson, onDone); }
}
