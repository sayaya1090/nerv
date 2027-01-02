package dev.sayaya.nerv.settings;

import dev.sayaya.nerv.bridge.Host;

/**
 * CASE-NERV-1275: Gateway Port interface for settings-ui.
 * Decouples Settings presentation from static Host.* calls.
 */
public interface SettingsGateway {
    void register(String screen, Host.Renderer renderer);
    void go(String path);
    void goBack();
    String currentZone();
    String getLang();
    void setLang(String lang);
    String getTheme();
    void toggleTheme();
    boolean getScanline();
    void setScanline(boolean enabled);
    void switchZone(String targetZone);
    void syncPreferenceControls();
    void configureOIDC();
    void manageUsers();
    void saveSettings(String settingsJson);
    void manageOpenCodex(String bodyJson, Host.JsonCallback onDone);
    void manageOpenAntigravity(String bodyJson, Host.JsonCallback onDone);
    void runDoctor(Host.JsonCallback onResult);
    void runSchedulerJob(String job);
    void loadPeers(Host.JsonCallback onDone);
    void createPeerInvite(String bodyJson, Host.JsonCallback onDone);
    void registerPeerInvite(String bodyJson, Host.JsonCallback onDone);
    void updatePeerPublish(String peerId, String bodyJson, Host.JsonCallback onDone);
    void deletePeer(String peerId, Host.JsonCallback onDone);
    void loadClusterUpgrade(Host.JsonCallback onDone);
    void updateClusterUpgradeConfig(String bodyJson, Host.JsonCallback onDone);
    void checkClusterUpgradeFeed(String bodyJson, Host.JsonCallback onDone);
    void triggerClusterUpgrade(String bodyJson, Host.JsonCallback onDone);
    void actClusterUpgrade(String upgradeId, String action, Host.JsonCallback onDone);
    default String sortCompanionIds(String zone, String workspaceId, String seatIdsJson) { return seatIdsJson; }
}
