package dev.sayaya.nerv.seats;

import dev.sayaya.nerv.bridge.Host;

/**
 * CASE-NERV-1275: Default Host adapter implementing SeatsGateway.
 */
public final class HostSeatsGateway implements SeatsGateway {
    @Override public void register(String screen, Host.Renderer renderer) { Host.register(screen, renderer); }
    @Override public boolean canManage() { return Host.canManage(); }
    @Override public void go(String path) { Host.go(path); }
    @Override public void syncURL(String path, boolean replace) { Host.syncURL(path, replace); }
    @Override public void changeSeatMemory(String seatId, String operation) { Host.changeSeatMemory(seatId, operation); }
    @Override public void deleteSeat(String seatId, String zone) { Host.deleteSeat(seatId, zone); }
    @Override public void diagnoseOrgOptimization(String bodyJson, Host.JsonCallback onDone) { Host.diagnoseOrgOptimization(bodyJson, onDone); }
    @Override public void diagnoseRoleGaps(String zone, Host.JsonCallback onDone) { Host.diagnoseRoleGaps(zone, onDone); }
    @Override public void dismissLegacyCompanionOrder(String zone, String workspaceId) { Host.dismissLegacyCompanionOrder(zone, workspaceId); }
    @Override public void dreamSeat(String seatId, String zone) { Host.dreamSeat(seatId, zone); }
    @Override public String getCompanionOrderState(String zone, String workspaceId, String knownSeatIdsJson) { return Host.getCompanionOrderState(zone, workspaceId, knownSeatIdsJson); }
    @Override public void importLegacyCompanionOrder(String zone, String workspaceId, String knownSeatIdsJson) { Host.importLegacyCompanionOrder(zone, workspaceId, knownSeatIdsJson); }
    @Override public void inspectSeatFolder(String path, Host.TokenCallback callback) { Host.inspectSeatFolder(path, callback); }
    @Override public void loadCompanionOrder(String zone, String workspaceId) { Host.loadCompanionOrder(zone, workspaceId); }
    @Override public void loadOrgImpact(String provisionId, int windowDays, Host.JsonCallback onDone) { Host.loadOrgImpact(provisionId, windowDays, onDone); }
    @Override public void onCompanionOrderChange(Host.CleanupCallback onChanged) { Host.onCompanionOrderChange(onChanged); }
    @Override public void provisionSeat(String seatId, String archetypeId, String zone, String delegate, String endpointProfile, String model, String namespacesCsv, String instructions, String repoId, String requiredCapabilitiesCsv, String responsibility, String startDir, String folder, String consultWritablePathsCsv) {
        Host.provisionSeat(seatId, archetypeId, zone, delegate, endpointProfile, model, namespacesCsv, instructions, repoId, requiredCapabilitiesCsv, responsibility, startDir, folder, consultWritablePathsCsv);
    }
    @Override public void prune(String seatId, String seatZone, String entryId, String label) { Host.prune(seatId, seatZone, entryId, label); }
    @Override public String reorderCompanionIds(String zone, String workspaceId, String allKnownJson, String visibleJson, String movedId, String targetIdOrDelta) { return Host.reorderCompanionIds(zone, workspaceId, allKnownJson, visibleJson, movedId, targetIdOrDelta); }
    @Override public void resetCompanionOrder(String zone, String workspaceId) { Host.resetCompanionOrder(zone, workspaceId); }
    @Override public void restartSeat(String seatId, String zone, boolean busy) { Host.restartSeat(seatId, zone, busy); }
    @Override public void saveCompanionOrder(String zone, String workspaceId, String seatIdsJson, String knownSeatIdsJson) { Host.saveCompanionOrder(zone, workspaceId, seatIdsJson, knownSeatIdsJson); }
    @Override public void saveJudge(String zone, String delegate, String model, String issueFeaturesCsv, boolean delete) { Host.saveJudge(zone, delegate, model, issueFeaturesCsv, delete); }
    @Override public void saveTeamRoles(String zone, double revision, String text) { Host.saveTeamRoles(zone, revision, text); }
    @Override public String sortCompanionIds(String zone, String workspaceId, String seatIdsJson) { return Host.sortCompanionIds(zone, workspaceId, seatIdsJson); }
    @Override public void submitOrgProposal(String bodyJson, Host.JsonCallback onDone) { Host.submitOrgProposal(bodyJson, onDone); }
    @Override public void switchSeat(String seatId, String zone, String newDelegate, String newEndpoint, String newModel, String reason, String instructions, String responsibility, String startDir, String folder, String newSeatId, String newArchetypeId, String newRepoId, String newNamespacesCsv, String newConsultWritablePathsCsv, String newRequiredCapabilitiesCsv) {
        Host.switchSeat(seatId, zone, newDelegate, newEndpoint, newModel, reason, instructions, responsibility, startDir, folder, newSeatId, newArchetypeId, newRepoId, newNamespacesCsv, newConsultWritablePathsCsv, newRequiredCapabilitiesCsv);
    }
    @Override public void updatePeerPublish(String peerId, String bodyJson, Host.JsonCallback onDone) { Host.updatePeerPublish(peerId, bodyJson, onDone); }
}
