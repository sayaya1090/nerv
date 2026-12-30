package dev.sayaya.nerv.agents;

import dev.sayaya.nerv.bridge.Host;

/**
 * CASE-NERV-1275: Gateway Port interface for agents-ui.
 * Decouples Agents & Workload Matrix presentation from static Host.* calls.
 */
public interface AgentsGateway {
    void register(String screen, Host.Renderer renderer);
    boolean canManage();
    String getLang();
    void go(String path);
    void dismissLegacyCompanionOrder(String zone, String workspaceId);
    String getCompanionOrderState(String zone, String workspaceId, String knownSeatIdsJson);
    void importLegacyCompanionOrder(String zone, String workspaceId, String knownSeatIdsJson);
    void loadCompanionOrder(String zone, String workspaceId);
    void onCompanionOrderChange(Host.CleanupCallback onChanged);
    void openCaseSteer(String caseId);
    void refreshAgentQuota(String runtimeId, Host.JsonCallback onDone);
    String reorderCompanionIds(String zone, String workspaceId, String allKnownJson, String visibleJson, String movedId, String targetIdOrDelta);
    void resetCompanionOrder(String zone, String workspaceId);
    void saveCompanionOrder(String zone, String workspaceId, String seatIdsJson, String knownSeatIdsJson);
    void steerCase(String caseId, String bodyJson, Host.JsonCallback onDone);
}
