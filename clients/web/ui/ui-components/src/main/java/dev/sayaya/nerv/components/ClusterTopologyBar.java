package dev.sayaya.nerv.components;

import com.google.gwt.json.client.JSONObject;
import com.google.gwt.json.client.JSONValue;
import elemental2.dom.DomGlobal;
import elemental2.dom.Element;
import elemental2.dom.HTMLElement;

import java.util.ArrayList;
import java.util.List;
import java.util.function.Consumer;

import static dev.sayaya.nerv.components.View.add;
import static dev.sayaya.nerv.components.View.num;
import static dev.sayaya.nerv.components.View.str;
import static dev.sayaya.nerv.components.View.values;

/**
 * Compact 1-line Cluster & A2A Remote Handoff mini topology bar.
 * Automatically stays hidden in single-node setups (0 connected peers).
 */
public final class ClusterTopologyBar {
    private ClusterTopologyBar() {}

    public static HTMLElement render(Element parent, JSONObject topology, Consumer<String> onPeerClick, Runnable onHandoffClick) {
        if (parent == null || topology == null) return null;
        List<JSONObject> peers = new ArrayList<>();
        for (JSONValue pv : values(topology, "peers")) {
            JSONObject po = pv == null ? null : pv.isObject();
            if (po != null && !str(po, "id").trim().isEmpty()) {
                peers.add(po);
            }
        }
        // Hide completely on single-node environments (no peers configured).
        if (peers.isEmpty()) return null;

        HTMLElement nav = add(parent, "nav", "");
        nav.className = "cluster-topology-bar";
        nav.setAttribute("aria-label", Labels.t("topology.ariaLabel", "클러스터 노드 토폴로지"));

        String localNode = str(topology, "local_node").trim();
        if (localNode.isEmpty()) localNode = Labels.t("topology.localNode", "로컬 노드");
        String localVer = str(topology, "local_version").trim();
        int pubSeats = (int) num(topology, "published_seats");

        HTMLElement localPill = add(nav, "span", "");
        localPill.className = "cluster-topo-node is-local";
        localPill.setAttribute("data-local-node", localNode);
        Icons.inline(localPill, Icons.GLOBE);
        StringBuilder localText = new StringBuilder(localNode);
        if (!localVer.isEmpty()) localText.append(" · ").append(localVer);
        if (pubSeats > 0) {
            localText.append(" · ").append(Labels.t("topology.publishedSeats", "공개 컴패니언")).append(" ").append(pubSeats);
        }
        localPill.appendChild(DomGlobal.document.createTextNode(localText.toString()));

        for (JSONObject peer : peers) {
            HTMLElement link = add(nav, "span", "↔");
            link.className = "cluster-topo-link";
            link.setAttribute("aria-hidden", "true");

            String pid = str(peer, "id").trim();
            String status = str(peer, "status").trim();
            boolean online = "online".equals(status);
            int latency = (int) num(peer, "latency_ms");
            int remoteSeats = (int) num(peer, "remote_seats");

            HTMLElement peerBtn = add(nav, "button", "");
            peerBtn.setAttribute("type", "button");
            peerBtn.className = "cluster-topo-node is-peer " + (online ? "is-online" : "is-offline");
            peerBtn.setAttribute("data-peer-id", pid);
            peerBtn.setAttribute("data-peer-status", online ? "online" : "offline");
            if (onPeerClick != null) {
                peerBtn.addEventListener("click", evt -> {
                    evt.stopPropagation();
                    onPeerClick.accept(pid);
                });
            }
            HTMLElement dot = add(peerBtn, "span", "");
            dot.className = "cluster-topo-dot";
            dot.setAttribute("aria-hidden", "true");

            StringBuilder pText = new StringBuilder(pid);
            pText.append(" · ").append(online
                    ? Labels.t("topology.online", "온라인")
                    : Labels.t("topology.offline", "오프라인"));
            if (online && latency > 0) {
                pText.append(" ").append(latency).append("ms");
            }
            if (remoteSeats > 0) {
                pText.append(" · ").append(Labels.t("topology.remoteSeats", "컴패니언")).append(" ").append(remoteSeats);
            }
            peerBtn.appendChild(DomGlobal.document.createTextNode(pText.toString()));
        }

        int pendingHandoffs = (int) num(topology, "pending_handoffs");
        if (pendingHandoffs > 0) {
            HTMLElement hoBtn = add(nav, "button", "");
            hoBtn.setAttribute("type", "button");
            hoBtn.className = "cluster-topo-handoff";
            hoBtn.setAttribute("data-pending-handoffs", String.valueOf(pendingHandoffs));
            Icons.inline(hoBtn, Icons.INBOX);
            hoBtn.appendChild(DomGlobal.document.createTextNode(
                    Labels.t("topology.pendingHandoffs", "원격 핸드오프") + " " + pendingHandoffs));
            if (onHandoffClick != null) {
                hoBtn.addEventListener("click", evt -> {
                    evt.stopPropagation();
                    onHandoffClick.run();
                });
            }
        }
        return nav;
    }
}
