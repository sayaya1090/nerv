package dev.sayaya.nerv.hub;

import com.google.gwt.http.client.URL;
import com.google.gwt.json.client.JSONArray;
import com.google.gwt.json.client.JSONObject;
import com.google.gwt.json.client.JSONValue;
import dev.sayaya.nerv.bridge.Host;
import dev.sayaya.nerv.components.FlowGraph;
import dev.sayaya.nerv.components.Icons;
import dev.sayaya.nerv.components.Labels;
import elemental2.dom.DomGlobal;
import elemental2.dom.Element;
import elemental2.dom.HTMLElement;
import elemental2.dom.HTMLInputElement;
import jsinterop.base.Js;

import java.util.ArrayList;
import java.util.Collections;
import java.util.HashSet;
import java.util.LinkedHashMap;
import java.util.List;
import java.util.Map;
import java.util.Set;

import static dev.sayaya.nerv.components.View.*;

final class HubLineagePanel {
    private final Hub hub;

    HubLineagePanel(Hub hub) {
        this.hub = hub;
    }

    private static Set<String> collectFocusedLineage(
            String focusId,
            Map<String, List<String>> parentsOf,
            Map<String, List<String>> childrenOf) {
        Set<String> out = new HashSet<>();
        if (focusId == null || focusId.isEmpty()) return out;
        out.add(focusId);

        List<String> upQueue = new ArrayList<>();
        upQueue.add(focusId);
        for (int i = 0; i < upQueue.size(); i++) {
            String cur = upQueue.get(i);
            List<String> parents = parentsOf.get(cur);
            if (parents == null) continue;
            for (String p : parents) {
                if (out.add(p)) upQueue.add(p);
            }
        }

        List<String> downQueue = new ArrayList<>();
        downQueue.add(focusId);
        for (int i = 0; i < downQueue.size(); i++) {
            String cur = downQueue.get(i);
            List<String> children = childrenOf.get(cur);
            if (children == null) continue;
            for (String c : children) {
                if (out.add(c)) downQueue.add(c);
            }
        }
        return out;
    }

    void renderLineageHost(List<JSONObject> rows, Map<String, Integer> maxVerByKey) {
        HTMLElement host = add(root(), "div", "");
        host.id = "hub-lineage-host";
        host.className = "hub-lineage-host";
        hub.refreshLineageRef = () -> renderLineageGraph(host, rows, maxVerByKey);
        hub.refreshLineageRef.run();
    }

    void renderLineageGraph(HTMLElement host, List<JSONObject> rows, Map<String, Integer> maxVerByKey) {
        host.innerHTML = "";
        Map<String, String> latestByBase = new LinkedHashMap<>();
        List<FlowGraph.Node> allNodes = new ArrayList<>();
        List<FlowGraph.Edge> allEdges = new ArrayList<>();
        Map<String, Boolean> knownIds = new LinkedHashMap<>();
        Map<String, String> keyBySelKey = new LinkedHashMap<>();

        String focusedNodeId = "";
        for (JSONObject row : rows) {
            String uri = str(row, "artifact_uri");
            String ver = str(row, "version");
            String key = uri + "@v" + ver;
            String selKey = Hub.rowKey(row);
            latestByBase.put(uri, key);
            knownIds.put(key, true);
            keyBySelKey.put(selKey, key);
            if (selKey.equals(hub.selectedKey)) {
                focusedNodeId = key;
            }
        }
        if (focusedNodeId.isEmpty() && !hub.selectedKey.isEmpty()) {
            int pipe = hub.selectedKey.indexOf('|');
            String refPart = pipe > 0 ? hub.selectedKey.substring(0, pipe) : hub.selectedKey;
            int atV = refPart.lastIndexOf("@v");
            String baseUri = atV > 0 ? refPart.substring(0, atV) : refPart;
            if (knownIds.containsKey(refPart)) {
                focusedNodeId = refPart;
            } else if (latestByBase.containsKey(baseUri)) {
                focusedNodeId = latestByBase.get(baseUri);
            }
        }
        final String activeFocusId = focusedNodeId;

        for (JSONObject row : rows) {
            String uri = str(row, "artifact_uri");
            String ver = str(row, "version");
            String key = uri + "@v" + ver;
            String selKey = Hub.rowKey(row);
            String zone = str(row, "origin_zone");
            Integer maxV = maxVerByKey.get(uri + "|" + zone);
            boolean isLatest = maxV == null || Hub.parseVer(ver) == maxV;
            String badge = key.equals(activeFocusId)
                    ? Labels.t("hub.wikiLineageCurrent", "현재 문서")
                    : Hub.rowBadge(row, isLatest);
            String tone = key.equals(activeFocusId) ? "active" : Hub.rowTone(row, isLatest);
            String caseId = str(row, "source_case_id");
            String rrunId = str(row, "source_routine_run_id");
            String rId = str(row, "source_routine_id");
            String originTag = !caseId.isEmpty() ? caseId : (!rrunId.isEmpty() ? rrunId : rId);
            String meta = str(row, "producer_seat") + (originTag.isEmpty() ? "" : " / " + originTag);
            Runnable onClick = () -> {
                hub.selectedKey = selKey;
                hub.showFullLineage = false;
                hub.gateway.syncURL(Hub.hubDocUrl(uri, ver, isLatest), false);
                if (hub.refreshWikiRef != null) hub.refreshWikiRef.run();
                Element wikiEl = DomGlobal.document.getElementById("hub-wiki-root");
                if (wikiEl != null) wikiEl.scrollIntoView();
            };
            allNodes.add(new FlowGraph.Node(key, key, str(row, "title"), meta, badge, tone, -1, onClick));
        }

        Map<String, List<String>> parentsOf = new LinkedHashMap<>();
        Map<String, List<String>> childrenOf = new LinkedHashMap<>();
        for (JSONObject row : rows) {
            String targetKey = str(row, "artifact_uri") + "@v" + str(row, "version");
            for (JSONValue item : values(row, "derived_from")) {
                if (item.isString() == null) continue;
                String rawRef = item.isString().stringValue();
                String resolved = resolveRef(rawRef, knownIds, latestByBase);
                if (!knownIds.containsKey(resolved)) {
                    knownIds.put(resolved, true);
                    allNodes.add(new FlowGraph.Node(resolved, resolved, Labels.t("hub.s007", "상위 참조 산출물"), "", Labels.t("hub.s008", "참조"), "neutral", -1, null));
                }
                allEdges.add(new FlowGraph.Edge(resolved, targetKey, "normal", Labels.t("hub.s009", "파생")));
                HubViewerPanel.addUniqueRef(parentsOf, targetKey, resolved);
                HubViewerPanel.addUniqueRef(childrenOf, resolved, targetKey);
            }
            String declassSrc = str(row, "declassified_from_uri");
            if (!declassSrc.isEmpty()) {
                String resolved = resolveRef(declassSrc, knownIds, latestByBase);
                if (!knownIds.containsKey(resolved)) {
                    knownIds.put(resolved, true);
                    allNodes.add(new FlowGraph.Node(resolved, resolved, Labels.t("hub.s010", "반출 원본 산출물"), "secure", Labels.t("hub.s011", "원본"), "done", -1, null));
                }
                allEdges.add(new FlowGraph.Edge(resolved, targetKey, "dashed", Labels.t("hub.s012", "반출 승인")));
                HubViewerPanel.addUniqueRef(parentsOf, targetKey, resolved);
                HubViewerPanel.addUniqueRef(childrenOf, resolved, targetKey);
            }
            String srcRoutineId = str(row, "source_routine_id").trim();
            String srcRoutineRunId = str(row, "source_routine_run_id").trim();
            if (!srcRoutineId.isEmpty() || !srcRoutineRunId.isEmpty()) {
                String nodeId = "routine:" + (!srcRoutineRunId.isEmpty() ? srcRoutineRunId : srcRoutineId);
                if (!knownIds.containsKey(nodeId)) {
                    knownIds.put(nodeId, true);
                    String title = !srcRoutineRunId.isEmpty() ? srcRoutineRunId : srcRoutineId;
                    String sub = !srcRoutineId.isEmpty() ? srcRoutineId : Labels.t("hub.sourceRoutine", "출처 루틴");
                    String targetPath = !srcRoutineId.isEmpty()
                            ? "/routines/" + com.google.gwt.http.client.URL.encodePathSegment(srcRoutineId)
                                + (!srcRoutineRunId.isEmpty() ? "?run=" + com.google.gwt.http.client.URL.encodeQueryString(srcRoutineRunId) : "")
                            : "/routines?run=" + com.google.gwt.http.client.URL.encodeQueryString(srcRoutineRunId);
                    allNodes.add(new FlowGraph.Node(nodeId, title, Labels.t("hub.sourceRoutine", "출처 루틴"), sub, Labels.t("hub.routineBadge", "루틴"), "info", -1, () -> hub.gateway.navigate(targetPath)));
                }
                allEdges.add(new FlowGraph.Edge(nodeId, targetKey, "dashed", Labels.t("hub.routineProduced", "루틴 발행")));
                HubViewerPanel.addUniqueRef(parentsOf, targetKey, nodeId);
                HubViewerPanel.addUniqueRef(childrenOf, nodeId, targetKey);
            }
        }

        if (allEdges.isEmpty()) {
            HTMLElement fold = add(host, "details", "");
            fold.id = "lineage-graph";
            fold.className = "flow-panel hub-lineage-empty";
            HTMLElement sum = add(fold, "summary", Labels.t("hub.s013", "산출물 저장소 파생 및 반출 계보 그래프"));
            sum.className = "form-summary";
            add(fold, "p", Labels.t("hub.wikiNoLineage", "파생(derived_from) 또는 반출 계보가 연결된 산출물이 없습니다.")).className = "panel-sub";
            return;
        }

        Map<String, Boolean> allConnectedIds = new LinkedHashMap<>();
        Map<String, Boolean> nonReleaseConnectedIds = new LinkedHashMap<>();
        int releaseOnlyEdgeCount = 0;
        for (FlowGraph.Edge e : allEdges) {
            allConnectedIds.put(e.fromId, true);
            allConnectedIds.put(e.toId, true);
            if (isReleaseOnlyEdge(e)) {
                releaseOnlyEdgeCount++;
            } else {
                nonReleaseConnectedIds.put(e.fromId, true);
                nonReleaseConnectedIds.put(e.toId, true);
            }
        }
        int totalConnectedCount = hub.showReleaseLineage ? allConnectedIds.size() : nonReleaseConnectedIds.size();
        if (totalConnectedCount == 0) {
            totalConnectedCount = allConnectedIds.size();
        }
        final int hiddenReleaseEdges = releaseOnlyEdgeCount;

        boolean focusedMode = !activeFocusId.isEmpty() && !hub.showFullLineage;
        List<FlowGraph.Node> displayNodes = new ArrayList<>();
        List<FlowGraph.Edge> displayEdges = new ArrayList<>();
        if (focusedMode) {
            Set<String> focusIds = collectFocusedLineage(activeFocusId, parentsOf, childrenOf);
            Set<String> activeConnected = new HashSet<>();
            for (FlowGraph.Edge e : allEdges) {
                if (focusIds.contains(e.fromId) && focusIds.contains(e.toId)) {
                    displayEdges.add(e);
                    activeConnected.add(e.fromId);
                    activeConnected.add(e.toId);
                }
            }
            for (FlowGraph.Node n : allNodes) {
                if (activeConnected.contains(n.id)) {
                    displayNodes.add(n);
                }
            }
        } else {
            Set<String> visibleConnected = new HashSet<>();
            for (FlowGraph.Edge e : allEdges) {
                if (!hub.showReleaseLineage && isReleaseOnlyEdge(e)) {
                    continue;
                }
                displayEdges.add(e);
                visibleConnected.add(e.fromId);
                visibleConnected.add(e.toId);
            }
            for (FlowGraph.Node n : allNodes) {
                if (visibleConnected.contains(n.id)) {
                    displayNodes.add(n);
                }
            }
        }

        if (focusedMode && displayEdges.isEmpty()) {
            HTMLElement fold = add(host, "details", "");
            fold.id = "lineage-graph";
            fold.className = "flow-panel hub-lineage-fold hub-lineage-empty";
            HTMLElement sum = add(fold, "summary", "");
            sum.className = "form-summary hub-lineage-summary";
            add(sum, "span", Labels.t("hub.wikiLineageFocusEmptyTitle", "현재 문서 계보 (연결 없음)")).className = "hub-lineage-summary-title";
            HTMLElement actions = add(sum, "div", "");
            actions.className = "hub-lineage-summary-actions";
            HTMLElement scopeBtn = add(actions, "md-outlined-button",
                    Labels.t("hub.wikiLineageShowAll", "전체 계보 보기") + " (" + totalConnectedCount + Labels.t("hub.s017", "건") + ")");
            scopeBtn.id = "hub-lineage-scope-toggle";
            scopeBtn.className = "hub-lineage-scope-btn";
            scopeBtn.addEventListener("click", evt -> {
                evt.preventDefault();
                evt.stopPropagation();
                hub.showFullLineage = true;
                hub.lineageExpandedOnce = true;
                if (hub.refreshLineageRef != null) hub.refreshLineageRef.run();
            });
            add(fold, "p", Labels.t("hub.wikiLineageFocusEmpty", "현재 선택한 문서에는 연결된 파생 또는 반출 계보가 없습니다.")).className = "panel-sub";
            return;
        }

        if (!focusedMode && displayEdges.isEmpty() && hiddenReleaseEdges > 0) {
            HTMLElement fold = add(host, "details", "");
            fold.id = "lineage-graph";
            fold.className = "flow-panel hub-lineage-fold hub-lineage-empty";
            if (hub.lineageExpandedOnce) {
                fold.setAttribute("open", "");
            }
            HTMLElement sum = add(fold, "summary", "");
            sum.className = "form-summary hub-lineage-summary";
            add(sum, "span", Labels.t("hub.s013", "산출물 저장소 파생 및 반출 계보 그래프") + " (0" + Labels.t("hub.s017", "건") + ")").className = "hub-lineage-summary-title";
            HTMLElement actions = add(sum, "div", "");
            actions.className = "hub-lineage-summary-actions";
            HTMLElement relBtn = add(actions, "md-outlined-button",
                    Labels.t("hub.wikiLineageShowReleases", "릴리즈 계보 포함") + " (" + hiddenReleaseEdges + Labels.t("hub.s017", "건") + ")");
            relBtn.id = "hub-lineage-releases-toggle";
            relBtn.className = "hub-lineage-scope-btn";
            relBtn.addEventListener("click", evt -> {
                evt.preventDefault();
                evt.stopPropagation();
                hub.showReleaseLineage = true;
                hub.lineageExpandedOnce = true;
                if (hub.refreshLineageRef != null) hub.refreshLineageRef.run();
            });
            add(fold, "p", Labels.t("hub.wikiLineageReleasesHiddenOnly", "릴리즈 자동 생성 계보만 존재합니다. 상단 버튼으로 포함해 볼 수 있습니다.")).className = "panel-sub";
            return;
        }

        HTMLElement fold = add(host, "details", "");
        fold.id = "lineage-graph";
        fold.className = "flow-panel hub-lineage-fold";
        boolean openByDefault = focusedMode || hub.showFullLineage || hub.lineageExpandedOnce;
        if (openByDefault) {
            fold.setAttribute("open", "");
        }

        HTMLElement sum = add(fold, "summary", "");
        sum.className = "form-summary hub-lineage-summary";
        String summaryLabel = focusedMode
                ? (Labels.t("hub.wikiLineageFocusTitle", "현재 문서 파생 및 반출 계보") + " (" + displayNodes.size() + Labels.t("hub.s017", "건") + ")")
                : (Labels.t("hub.s013", "산출물 저장소 파생 및 반출 계보 그래프") + " (" + displayNodes.size() + Labels.t("hub.s017", "건") + ")");
        add(sum, "span", summaryLabel).className = "hub-lineage-summary-title";

        boolean showRelToggle = !focusedMode && hiddenReleaseEdges > 0;
        if (showRelToggle || !activeFocusId.isEmpty()) {
            HTMLElement actions = add(sum, "div", "");
            actions.className = "hub-lineage-summary-actions";
            if (showRelToggle) {
                String relToggleText = hub.showReleaseLineage
                        ? Labels.t("hub.wikiLineageHideReleases", "릴리즈 계보 숨김")
                        : (Labels.t("hub.wikiLineageShowReleases", "릴리즈 계보 포함") + " (" + hiddenReleaseEdges + Labels.t("hub.s017", "건") + ")");
                HTMLElement relBtn = add(actions, "md-outlined-button", relToggleText);
                relBtn.id = "hub-lineage-releases-toggle";
                relBtn.className = "hub-lineage-scope-btn";
                relBtn.addEventListener("click", evt -> {
                    evt.preventDefault();
                    evt.stopPropagation();
                    hub.showReleaseLineage = !hub.showReleaseLineage;
                    hub.lineageExpandedOnce = true;
                    if (hub.refreshLineageRef != null) hub.refreshLineageRef.run();
                });
            }
            if (!activeFocusId.isEmpty()) {
                String toggleText = focusedMode
                        ? (Labels.t("hub.wikiLineageShowAll", "전체 계보 보기") + " (" + totalConnectedCount + Labels.t("hub.s017", "건") + ")")
                        : Labels.t("hub.wikiLineageShowFocus", "현재 문서 계보만 보기");
                HTMLElement scopeBtn = add(actions, "md-outlined-button", toggleText);
                scopeBtn.id = "hub-lineage-scope-toggle";
                scopeBtn.className = "hub-lineage-scope-btn";
                scopeBtn.addEventListener("click", evt -> {
                    evt.preventDefault();
                    evt.stopPropagation();
                    hub.showFullLineage = !hub.showFullLineage;
                    hub.lineageExpandedOnce = true;
                    if (hub.refreshLineageRef != null) hub.refreshLineageRef.run();
                });
            }
        }

        HTMLElement graphBody = add(fold, "div", "");
        graphBody.className = "hub-lineage-fold-body";
        final boolean[] rendered = new boolean[]{false};
        final List<FlowGraph.Node> finalNodes = displayNodes;
        final List<FlowGraph.Edge> finalEdges = displayEdges;
        final String graphTitle = focusedMode
                ? Labels.t("hub.wikiLineageFocusTitle", "현재 문서 파생 및 반출 계보")
                : Labels.t("hub.s013", "산출물 파생 및 반출 계보 그래프");
        Runnable mountGraph = () -> {
            if (rendered[0]) return;
            rendered[0] = true;
            FlowGraph.render(
                    graphBody,
                    "ARTIFACT LINEAGE GRAPH",
                    graphTitle,
                    Labels.t("hub.s014", "정본 파생(실선) / 비식별 공개 반출(점선)"),
                    "lineage-graph",
                    null,
                    finalNodes,
                    finalEdges
            );
        };
        if (openByDefault) {
            mountGraph.run();
        } else {
            fold.addEventListener("toggle", evt -> {
                if (fold.hasAttribute("open")) {
                    mountGraph.run();
                }
            });
        }
    }

    private static boolean isReleaseOnlyEdge(FlowGraph.Edge e) {
        return e != null
                && e.fromId.startsWith("releases/")
                && e.toId.startsWith("releases/")
                && !"dashed".equals(e.style);
    }

    static String resolveRef(String raw, Map<String, Boolean> knownIds, Map<String, String> latestByBase) {
        if (knownIds.containsKey(raw)) return raw;
        if (latestByBase.containsKey(raw)) return latestByBase.get(raw);
        return raw;
    }
}
