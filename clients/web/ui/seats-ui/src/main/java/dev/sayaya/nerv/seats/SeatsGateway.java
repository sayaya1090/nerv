package dev.sayaya.nerv.seats;

import dev.sayaya.nerv.bridge.Host;

/**
 * CASE-NERV-1275: Gateway Port interface for seats-ui.
 * Decouples Companions presentation from static Host.* calls.
 */
public interface SeatsGateway {
    void register(String screen, Host.Renderer renderer);
    boolean canManage();
    void go(String path);
    void syncURL(String path, boolean replace);
    void changeSeatMemory(String seatId, String operation);
    void deleteSeat(String seatId, String zone);
    void diagnoseOrgOptimization(String bodyJson, Host.JsonCallback onDone);
    void diagnoseRoleGaps(String zone, Host.JsonCallback onDone);
    void dismissLegacyCompanionOrder(String zone, String workspaceId);
    void dreamSeat(String seatId, String zone);
    String getCompanionOrderState(String zone, String workspaceId, String knownSeatIdsJson);
    void importLegacyCompanionOrder(String zone, String workspaceId, String knownSeatIdsJson);
    void inspectSeatFolder(String path, Host.TokenCallback callback);
    void loadCompanionOrder(String zone, String workspaceId);
    void loadOrgImpact(String provisionId, int windowDays, Host.JsonCallback onDone);
    void onCompanionOrderChange(Host.CleanupCallback onChanged);
    void provisionSeat(String seatId, String archetypeId, String zone, String delegate, String endpointProfile, String model, String namespacesCsv, String instructions, String repoId, String requiredCapabilitiesCsv, String responsibility, String startDir, String folder, String consultWritablePathsCsv);
    void prune(String seatId, String seatZone, String entryId, String label);
    String reorderCompanionIds(String zone, String workspaceId, String allKnownJson, String visibleJson, String movedId, String targetIdOrDelta);
    void resetCompanionOrder(String zone, String workspaceId);
    void restartSeat(String seatId, String zone, boolean busy);
    void saveCompanionOrder(String zone, String workspaceId, String seatIdsJson, String knownSeatIdsJson);
    void saveJudge(String zone, String delegate, String model, String issueFeaturesCsv, boolean delete);
    void saveTeamRoles(String zone, double revision, String text);
    String sortCompanionIds(String zone, String workspaceId, String seatIdsJson);
    void submitOrgProposal(String bodyJson, Host.JsonCallback onDone);
    void switchSeat(String seatId, String zone, String newDelegate, String newEndpoint, String newModel, String reason, String instructions, String responsibility, String startDir, String folder, String newSeatId, String newArchetypeId, String newRepoId, String newNamespacesCsv, String newConsultWritablePathsCsv, String newRequiredCapabilitiesCsv);
    void updatePeerPublish(String peerId, String bodyJson, Host.JsonCallback onDone);
}
