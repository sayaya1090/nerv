package dev.sayaya.nerv.hub;

import dev.sayaya.nerv.bridge.Host;

/**
 * CASE-NERV-1252: Gateway Port interface for hub-ui.
 * Decouples Artifact Hub presentation from static Host.* calls to enable plugin isolation and pure unit testing.
 */
public interface HubGateway {
    void registerScreen(Host.Renderer renderer);
    boolean canManage();
    String currentZone();
    void navigate(String path);
    void syncURL(String path, boolean replace);
    void setContextFocus(String kind, String id, String label);
    void mountHubKnowledge(elemental2.dom.HTMLElement element, String focus);
    void requestDeclassify(String caseId, String decisionId, String artifactKey, String summary);
}
