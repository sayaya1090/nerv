package dev.sayaya.nerv.settings;

import dev.sayaya.nerv.bridge.Host;

/**
 * CASE-NERV-1275: Default Host adapter implementing SettingsGateway.
 */
public final class HostSettingsGateway implements SettingsGateway {
    @Override public void register(String screen, Host.Renderer renderer) { Host.register(screen, renderer); }
    @Override public void go(String path) { Host.go(path); }
    @Override public void goBack() { Host.goBack(); }
    @Override public String currentZone() { return Host.currentZone(); }
    @Override public String getLang() { return Host.getLang(); }
    @Override public void setLang(String lang) { Host.setLang(lang); }
    @Override public String getTheme() { return Host.getTheme(); }
    @Override public void toggleTheme() { Host.toggleTheme(); }
    @Override public boolean getScanline() { return Host.getScanline(); }
    @Override public void setScanline(boolean enabled) { Host.setScanline(enabled); }
    @Override public void switchZone(String targetZone) { Host.switchZone(targetZone); }
    @Override public void syncPreferenceControls() { Host.syncPreferenceControls(); }
    @Override public void configureOIDC() { Host.configureOIDC(); }
    @Override public void manageUsers() { Host.manageUsers(); }
    @Override public void saveSettings(String settingsJson) { Host.saveSettings(settingsJson); }
    @Override public void manageOpenCodex(String bodyJson, Host.JsonCallback onDone) { Host.manageOpenCodex(bodyJson, onDone); }
    @Override public void manageOpenAntigravity(String bodyJson, Host.JsonCallback onDone) { Host.manageOpenAntigravity(bodyJson, onDone); }
    @Override public void runDoctor(Host.JsonCallback onResult) { Host.runDoctor(onResult); }
    @Override public void runSchedulerJob(String job) { Host.runSchedulerJob(job); }
    @Override public void loadPeers(Host.JsonCallback onDone) { Host.loadPeers(onDone); }
    @Override public void createPeerInvite(String bodyJson, Host.JsonCallback onDone) { Host.createPeerInvite(bodyJson, onDone); }
    @Override public void registerPeerInvite(String bodyJson, Host.JsonCallback onDone) { Host.registerPeerInvite(bodyJson, onDone); }
    @Override public void updatePeerPublish(String peerId, String bodyJson, Host.JsonCallback onDone) { Host.updatePeerPublish(peerId, bodyJson, onDone); }
    @Override public void deletePeer(String peerId, Host.JsonCallback onDone) { Host.deletePeer(peerId, onDone); }
    @Override public void loadClusterUpgrade(Host.JsonCallback onDone) { Host.loadClusterUpgrade(onDone); }
    @Override public void updateClusterUpgradeConfig(String bodyJson, Host.JsonCallback onDone) { Host.updateClusterUpgradeConfig(bodyJson, onDone); }
    @Override public void checkClusterUpgradeFeed(String bodyJson, Host.JsonCallback onDone) { Host.checkClusterUpgradeFeed(bodyJson, onDone); }
    @Override public void triggerClusterUpgrade(String bodyJson, Host.JsonCallback onDone) { Host.triggerClusterUpgrade(bodyJson, onDone); }
    @Override public void actClusterUpgrade(String upgradeId, String action, Host.JsonCallback onDone) { Host.actClusterUpgrade(upgradeId, action, onDone); }
    @Override public String sortCompanionIds(String zone, String workspaceId, String seatIdsJson) { return Host.sortCompanionIds(zone, workspaceId, seatIdsJson); }
}
