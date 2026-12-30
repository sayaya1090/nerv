package dev.sayaya.nerv.hub;

import dev.sayaya.nerv.bridge.Host;

/**
 * CASE-NERV-1252: Default Host-backed adapter for {@link HubGateway}.
 */
public final class HostHubGateway implements HubGateway {
    @Override
    public void registerScreen(Host.Renderer renderer) {
        Host.register("hub", renderer);
    }

    @Override
    public boolean canManage() {
        return Host.canManage();
    }

    @Override
    public String currentZone() {
        return Host.currentZone();
    }

    @Override
    public void navigate(String path) {
        Host.go(path);
    }

    @Override
    public void syncURL(String path, boolean replace) {
        Host.syncURL(path, replace);
    }

    @Override
    public void setContextFocus(String kind, String id, String label) {
        Host.setContextFocus(kind, id, label);
    }

    @Override
    public void mountHubKnowledge(elemental2.dom.HTMLElement element, String focus) {
        Host.mountHubKnowledge(element, focus);
    }

    @Override
    public void requestDeclassify(String caseId, String decisionId, String artifactKey, String summary) {
        Host.requestDeclassify(caseId, decisionId, artifactKey, summary);
    }
}
