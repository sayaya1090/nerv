package dev.sayaya.nerv.seats;

import dev.sayaya.nerv.components.Icons;
import dev.sayaya.nerv.components.Labels;
import dev.sayaya.nerv.components.SessionSuggestBox;
import dev.sayaya.nerv.components.SubscriptionBag;
import dev.sayaya.rx.Observable;
import dev.sayaya.rx.subject.BehaviorSubject;

import com.google.gwt.core.client.EntryPoint;
import com.google.gwt.json.client.JSONArray;
import com.google.gwt.json.client.JSONObject;
import com.google.gwt.json.client.JSONParser;
import com.google.gwt.json.client.JSONValue;
import dev.sayaya.nerv.bridge.Host;
import elemental2.dom.DomGlobal;
import elemental2.dom.HTMLDetailsElement;
import elemental2.dom.HTMLElement;
import elemental2.dom.KeyboardEvent;
import elemental2.dom.HTMLTextAreaElement;
import elemental2.dom.Node;
import jsinterop.base.Js;
import java.util.ArrayList;
import java.util.HashMap;
import java.util.LinkedHashSet;
import java.util.List;
import java.util.Map;
import java.util.Set;
import static dev.sayaya.nerv.components.View.*;

public class Seats implements EntryPoint {
    final SeatsGateway gateway;
    static SeatsGateway currentGateway = new HostSeatsGateway();

    public Seats() {
        this(new HostSeatsGateway());
    }

    Seats(SeatsGateway gateway) {
        this.gateway = gateway != null ? gateway : new HostSeatsGateway();
        currentGateway = this.gateway;
    }
    boolean addOpen = false;
    boolean judgeOpen = false;
    boolean runtimePluginsOpen = true;
    boolean orderEditMode = false;
    String draggingSeatId = null;
    String currentZone = "secure";
    String currentWorkspaceId = "";
    List<String> allKnownSeatIds = new ArrayList<>();
    List<String> visibleSeatIds = new ArrayList<>();
    String seatStatusFilter = "all";
    String seatSearchQuery = "";
    String lastSource = "";
    String lastDetail = "";
    JSONObject lastRoleGapDiagnosis = null;
    JSONObject lastOrgOptDiagnosis = null;
    JSONObject lastOrgImpact = null;
    String lastOrgImpactKey = "";
    String lastScopeKey = "";
    boolean rolesOpen = false;
    String pendingEditSeatId = "";
    final TeamRolesPanel teamRolesPanel = new TeamRolesPanel(this);
    final JudgeModelsPanel judgeModelsPanel = new JudgeModelsPanel(this);
    final SeatEditorForm seatEditorForm = new SeatEditorForm(this);

    public void onModuleLoad() { Seats.currentGateway.register("seats", this::render); }

    private void render(String source, String detail) {
        lastSource = source == null ? "" : source;
        lastDetail = detail == null ? "" : detail;
        JSONObject payload = parse(source);
        String scopeKey = str(payload, "zone") + "|" + str(payload, "workspace_id");
        currentZone = str(payload, "zone").isEmpty() ? "secure" : str(payload, "zone");
        currentWorkspaceId = str(payload, "workspace_id");
        if (!scopeKey.equals(lastScopeKey)) {
            lastScopeKey = scopeKey;
            orderEditMode = false;
            draggingSeatId = null;
            seatStatusFilter = "all";
            seatSearchQuery = "";
            lastRoleGapDiagnosis = null;
            lastOrgOptDiagnosis = null;
            lastOrgImpact = null;
            lastOrgImpactKey = "";
            pendingEditSeatId = "";
        }
        JSONObject dossiers = obj(payload, "dossiers");
        boolean canManageNode = Seats.currentGateway.canManage();
        boolean canManageSeats = canManageNode || bool(payload, "can_manage_workspace_seats");
        boolean canOperateSeats = canManageSeats || bool(payload, "can_operate_workspace_seats");
        String seatDetail = detail == null ? "" : detail.trim();
        while (seatDetail.endsWith("/")) {
            seatDetail = seatDetail.substring(0, seatDetail.length() - 1);
        }
        boolean editRouteOpen = false;
        if (seatDetail.endsWith("/edit")) {
            editRouteOpen = true;
            seatDetail = seatDetail.substring(0, seatDetail.length() - 5);
        }
        if (!seatDetail.isEmpty()) {
            JSONObject targetRow = null;
            for (JSONValue value : values(payload, "seats")) {
                JSONObject row = value.isObject();
                if (row != null && seatDetail.equals(str(row, "seat_id"))) {
                    targetRow = row;
                    break;
                }
            }
            if (targetRow == null) {
                panel("empty", () -> empty(Labels.t("seats.s017", "이 보안 구역에서 해당 항목을 찾을 수 없습니다."), Icons.USERS), scopeKey);
                return;
            }
            final JSONObject seatRow = targetRow;
            final String seatId = str(seatRow, "seat_id");
            final String displayName = seatName(seatRow);
            final String seatZone = str(seatRow, "zone");
            final boolean openEditorOnRoute = editRouteOpen;
            String currentHubTab = SeatHubTabs.normalizeTab(SeatHubTabs.readTabFromUrl(), openEditorOnRoute);
            String seatRuntimeState = resolveSeatRuntimeState(payload, seatId, "");
            panel("crumb/" + seatId, () -> {
                HTMLElement crumb = add(root(), "nav", "");
                crumb.className = "depth-crumb";
                crumb.setAttribute("aria-label", Labels.t("seats.crumb", "계층 경로"));
                HTMLElement backBtn = add(crumb, "md-text-button", Labels.t("seats.backToList", "컴패니언"));
                backBtn.className = "crumb-back";
                Icons.slot(backBtn, "icon", Icons.ARROW_LEFT);
                backBtn.addEventListener("click", evt -> Seats.currentGateway.go("/companions"));
                add(crumb, "span", "›").className = "crumb-sep";
                add(crumb, "strong", displayName).className = "crumb-current";
                appendAgentStatusBadge(crumb, payload, seatId, "");
            }, seatId, displayName, seatRuntimeState);
            HTMLElement tabs = panel("seat-hub-tabs/" + seatId, panelRoot ->
                    SeatHubTabs.renderHubTabBar(panelRoot, seatId, currentHubTab), scopeKey, seatId);
            SeatHubTabs.selectTab(tabs, currentHubTab);

            // Keep the header and tab strip mounted. A single panel owns all nodes
            // of the selected tab (including both columns of the settings view).
            HTMLElement body = panel("seat-hub-body/" + seatId, holder -> {
                HTMLElement section = add(holder, "section", "");
                section.id = "seat-hub-body";
                section.setAttribute("role", "tabpanel");
            }, scopeKey, seatId);
            body.setAttribute("data-seat-hub-panel", currentHubTab);
            body.setAttribute("aria-labelledby", "seat-tab-" + currentHubTab);
            String contentKey = "seat-hub-content/" + seatId;
            if ("activity".equals(currentHubTab)) {
                panelAt(body, contentKey, panelRoot -> SeatHubTabs.renderActivityTab(panelRoot, payload, seatId),
                        currentHubTab, scopeKey, seatId, seatRuntimeState, stripVolatileTimestamps(payload.get("active_runs")), str(obj(obj(payload, "seat_runtime_states"), seatId), "workdir"));
            } else if ("memory".equals(currentHubTab)) {
                panelAt(body, contentKey, panelRoot -> SeatHubTabs.renderMemoryTab(panelRoot, payload, seatId, seatZone, canOperateSeats),
                        currentHubTab, scopeKey, seatId, stripVolatileTimestamps(obj(dossiers, seatId)), stripVolatileTimestamps(obj(obj(payload, "seat_memory"), seatId)), canManageSeats, canOperateSeats);
            } else if ("work".equals(currentHubTab)) {
                // The shell mounts the shared work list inside this tab panel.
                return;
            } else if ("cost".equals(currentHubTab)) {
                panelAt(body, contentKey, panelRoot -> SeatHubTabs.renderCostTab(panelRoot, payload, seatRow, seatId),
                        currentHubTab, scopeKey, seatId, stripVolatileTimestamps(seatRow), stripVolatileTimestamps(obj(dossiers, seatId)));
            } else {
                panelAt(body, contentKey, () -> renderSeatCard(payload, seatRow, dossiers, seatId, seatZone, canManageSeats, canOperateSeats, true, openEditorOnRoute),
                        currentHubTab, scopeKey, stripVolatileTimestamps(seatRow), stripVolatileTimestamps(obj(dossiers, seatId)),
                        stripVolatileTimestamps(payload.get("native_routes")), stripVolatileTimestamps(payload.get("runtime_providers")),
                        seatRuntimeState, str(obj(obj(payload,"seat_runtime_states"),seatId),"workdir"), openEditorOnRoute);
            }
            return;
        }
        List<JSONObject> rawLocalSeats = new ArrayList<>();
        Map<String, JSONObject> seatById = new HashMap<>();
        JSONArray knownArr = new JSONArray();
        allKnownSeatIds = new ArrayList<>();
        for (JSONValue value : values(payload, "seats")) {
            JSONObject row = value.isObject();
            if (row != null) {
                rawLocalSeats.add(row);
                String sid = str(row, "seat_id").trim();
                if (!sid.isEmpty() && !seatById.containsKey(sid)) {
                    seatById.put(sid, row);
                    allKnownSeatIds.add(sid);
                    knownArr.set(knownArr.size(), new com.google.gwt.json.client.JSONString(sid));
                }
            }
        }
        Seats.currentGateway.loadCompanionOrder(currentZone, currentWorkspaceId);
        List<JSONObject> allLocalSeats = new ArrayList<>();
        try {
            String sortedRaw = Seats.currentGateway.sortCompanionIds(currentZone, currentWorkspaceId, knownArr.toString());
            JSONValue parsed = sortedRaw == null ? null : JSONParser.parseStrict(sortedRaw);
            JSONArray sArr = parsed == null ? null : parsed.isArray();
            if (sArr != null && sArr.size() > 0) {
                for (int i = 0; i < sArr.size(); i++) {
                    JSONValue v = sArr.get(i);
                    if (v != null && v.isString() != null) {
                        JSONObject r = seatById.get(v.isString().stringValue());
                        if (r != null) allLocalSeats.add(r);
                    }
                }
            }
        } catch (Throwable ignored) {}
        if (allLocalSeats.isEmpty()) allLocalSeats.addAll(rawLocalSeats);

        int totalSeats = allLocalSeats.size();
        String q = seatSearchQuery == null ? "" : seatSearchQuery.trim().toLowerCase();
        int shownSeats = 0;
        visibleSeatIds = new ArrayList<>();
        if (totalSeats > 0 || canManageSeats || canManageNode) {
            final boolean showAddCta = canManageSeats;
            final boolean showJudgeCta = canManageNode;
            panel("seatFilters", () -> {
                renderSeatFilterBar(showAddCta, showJudgeCta);
                Seats.currentGateway.onCompanionOrderChange(() -> {
                    if (lastSource != null && !lastSource.isEmpty() && (lastDetail == null || lastDetail.isEmpty())) {
                        render(lastSource, lastDetail);
                    }
                });
            }, showAddCta, showJudgeCta);
        }
        String localNode=str(payload,"local_node");
        if (!localNode.isEmpty() || !values(payload,"remote_nodes").isEmpty()) {
            panel("local-node", () -> nodeHeading(Labels.t("cluster.local","이 노드"), localNode, "active"), localNode);
        }
        List<HTMLElement> orderedCardEls = new ArrayList<>();
        for (JSONObject row : allLocalSeats) {
            String seatId = str(row, "seat_id"), seatZone = str(row, "zone");
            boolean visible = matchesSeatFilter(payload, row, seatStatusFilter, q);
            if (visible) {
                shownSeats++;
                visibleSeatIds.add(seatId);
            }
            HTMLElement cardEl = panel("seat/" + seatId, () -> renderSeatCard(payload, row, dossiers, seatId, seatZone, canManageSeats, canOperateSeats, false, false),
                    scopeKey, stripVolatileTimestamps(row), stripVolatileTimestamps(obj(dossiers, seatId)),
                    stripVolatileTimestamps(payload.get("native_routes")), stripVolatileTimestamps(payload.get("runtime_providers")),
                    stripVolatileTimestamps(payload.get("runtime_plugins")),
                    resolveSeatRuntimeState(payload, seatId, ""));
            if (cardEl != null) {
                if (visible) cardEl.removeAttribute("hidden");
                else cardEl.setAttribute("hidden", "");
                orderedCardEls.add(cardEl);
            }
        }
        syncSeatCardsOrderDom(orderedCardEls);
        if (totalSeats > 0 || canManageSeats || canManageNode) {
            elemental2.dom.Element bar = DomGlobal.document.getElementById("seats-filter-bar");
            if (bar instanceof HTMLElement) {
                syncSeatFilterBar((HTMLElement) bar, shownSeats, totalSeats);
            }
        }
        if (RuntimePluginsView.hasRuntimePlugins(payload)) {
            panel("runtime-plugins", () -> RuntimePluginsView.renderRuntimePluginsPanel(this, payload),
                    stableFields(payload, "runtime_plugins", "runtime_providers"));
        }
        if (canManageSeats) {
            panel("provision", () -> seatEditorForm.renderProvisionSeatPanel(payload), stableFields(payload, "workspace_id", "repos", "templates", "native_routes", "template_routes", "runtime_providers", "runtime_plugins"));
        }
        if (canManageNode) {
            panel("judge", () -> judgeModelsPanel.renderJudgePanel(payload), stableFields(payload, "judges", "native_routes", "runtime_providers", "runtime_plugins", "deployment_tier"));
        }
        for (JSONValue value : values(payload, "remote_nodes")) {
            JSONObject node = value.isObject();
            if (node == null) continue;
            String owner = str(node, "node_id");
            boolean online=bool(node,"online");
            String project=str(node,"project"), seatZone=str(node,"zone");
            List<JSONValue> seats=values(node,"seats");
            String proto = str(node, "protocol");
            String baseSummary = !online ? Labels.t("seats.disconnected","연결 안 됨") : seats.isEmpty() ? Labels.t("cluster.empty","이 구역에 표시할 에이전트가 없습니다.") : Labels.t("seats.connected","연결됨");
            String summary = (online && !proto.isEmpty()) ? baseSummary + " · " + proto.toUpperCase() : baseSummary;
            String headingTone = !online ? "error" : (seats.isEmpty() ? "neutral" : "done");
            panel("remote-node/"+owner, () -> nodeHeading(owner, summary, headingTone), owner, summary);
            if (!online) continue;
            for(JSONValue seatValue:seats){
                JSONObject seat=seatValue.isObject(); if(seat==null)continue;
                String id=str(seat,"id");
                panel("remote-seat/"+owner+"/"+id,()->{
                    boolean busy = bool(seat, "busy");
                    HTMLElement c = cardIn(root(),
                            Labels.t("seats.remoteReadOnly", "원격 읽기 전용"),
                            id,
                            busy ? Labels.t("seats.remoteBusy", "작업 중") : Labels.t("seats.remoteIdle", "대기 중"),
                            busy ? "active" : "neutral");
                    c.setAttribute("data-remote-seat",owner+"/"+id);
                    if(!seatZone.isEmpty()) field(c, Labels.t("shell.zone", "보안 구역"), seatZone);
                    field(c,Labels.t("seats.remoteProject","공유 프로젝트"),project);
                    if(!proto.isEmpty()) field(c, Labels.t("seats.protocol", "통신 프로토콜"), proto.toUpperCase() + (bool(seat, "handoff") ? " · " + Labels.t("seats.a2aHandoffReady", "작업 위임 가능") : ""));
                    if(!str(seat,"role").isEmpty())field(c,Labels.t("seats.responsibility","담당 업무 (R&R)"),str(seat,"role"));
                    if(!str(seat,"environment").isEmpty())field(c,Labels.t("seats.remoteEnvironment","테스트 환경"),str(seat,"environment"));
                }, stripVolatileTimestamps(seat), project, seatZone);
            }
        }
        if (totalSeats == 0 && values(payload, "remote_nodes").isEmpty()) {
            panel("empty", () -> empty(Labels.t("seats.s016", "등록된 컴패니언이 없습니다."), Icons.USERS), scopeKey);
        }
    }

    private boolean matchesSeatFilter(JSONObject payload, JSONObject row, String filter, String q) {
        String seatId = str(row, "seat_id");
        String rtState = resolveSeatRuntimeState(payload, seatId, "");
        boolean isRunning = "running".equals(rtState) || "active".equals(rtState) || "busy".equals(rtState);
        if ("running".equals(filter) && !isRunning) return false;
        if ("idle".equals(filter) && isRunning) return false;
        if (q != null && !q.isEmpty()) {
            String hay = (seatId + " " + seatName(row) + " " + str(row, "responsibility") + " "
                    + str(row, "delegate") + " " + str(row, "model") + " " + str(row, "archetype")).toLowerCase();
            if (!hay.contains(q)) return false;
        }
        return true;
    }

    private void renderSeatFilterBar(boolean canManageSeats, boolean canManageNode) {
        HTMLElement bar = add(root(), "section", "");
        bar.id = "seats-filter-bar";
        bar.className = "flow-panel agents-filter-bar seats-filter-bar";
        bar.setAttribute("aria-label", Labels.t("seats.searchPlaceholder", "컴패니언, 역할, 모델 검색..."));

        HTMLElement chips = add(bar, "md-chip-set", "");
        chips.className = "agents-filter-chips agents-status-chips seats-filter-chips";
        String[][] defs = new String[][]{
                {"all", Labels.t("seats.filterAll", "전체")},
                {"running", Labels.t("seats.filterRunning", "실행 중")},
                {"idle", Labels.t("seats.filterIdle", "대기")}
        };
        for (String[] def : defs) {
            final String key = def[0];
            HTMLElement chip = add(chips, "md-filter-chip", "");
            chip.setAttribute("label", def[1]);
            chip.setAttribute("data-seat-filter", key);
            if (key.equals(seatStatusFilter)) {
                chip.setAttribute("selected", "");
                Js.asPropertyMap(chip).set("selected", true);
            }
            chip.addEventListener("click", evt -> {
                evt.preventDefault();
                if (key.equals(seatStatusFilter)) {
                    Js.asPropertyMap(chip).set("selected", true);
                    chip.setAttribute("selected", "");
                    return;
                }
                seatStatusFilter = key;
                rerenderList();
            });
        }

        HTMLElement searchField = add(bar, "md-outlined-text-field", "");
        searchField.id = "seats-search-input";
        searchField.className = "agents-filter-search seats-search-field";
        String ph = Labels.t("seats.searchPlaceholder", "컴패니언, 역할, 모델 검색...");
        searchField.setAttribute("placeholder", ph);
        searchField.setAttribute("aria-label", ph);
        searchField.setAttribute("type", "search");
        Icons.slot(searchField, "leading-icon", Icons.MAGNIFYING_GLASS);
        if (!seatSearchQuery.isEmpty()) Js.asPropertyMap(searchField).set("value", seatSearchQuery);
        searchField.addEventListener("input", evt -> {
            Object val = Js.asPropertyMap(searchField).get("value");
            seatSearchQuery = val == null ? "" : String.valueOf(val);
            rerenderList();
        });

        HTMLElement count = add(bar, "span", "");
        count.id = "seats-filter-count";
        count.className = "agents-filter-count";
        count.setAttribute("role", "status");

        HTMLElement orderToolbar = add(bar, "div", "");
        orderToolbar.className = "workload-order-toolbar seats-order-toolbar";
        HTMLElement editOrderBtn = add(orderToolbar, "md-outlined-button", Labels.t("agents.workloadOrderEdit", "순서 편집"));
        editOrderBtn.id = "seats-order-edit-btn";
        editOrderBtn.className = "workload-order-edit-btn";
        editOrderBtn.setAttribute("aria-pressed", orderEditMode ? "true" : "false");
        editOrderBtn.addEventListener("click", evt -> {
            evt.preventDefault();
            orderEditMode = !orderEditMode;
            if (lastSource != null && !lastSource.isEmpty()) render(lastSource, lastDetail);
        });
        HTMLElement resetOrderBtn = add(orderToolbar, "md-text-button", Labels.t("agents.workloadOrderReset", "기본 순서"));
        resetOrderBtn.id = "seats-order-reset-btn";
        resetOrderBtn.className = "workload-order-reset-btn";
        resetOrderBtn.setAttribute("hidden", "");
        resetOrderBtn.addEventListener("click", evt -> {
            evt.preventDefault();
            Seats.currentGateway.resetCompanionOrder(currentZone, currentWorkspaceId);
        });

        if (canManageSeats || canManageNode) {
            HTMLElement ctas = add(bar, "div", "");
            ctas.className = "seats-filter-actions";
            if (canManageSeats) {
                HTMLElement newBtn = add(ctas, "md-filled-tonal-button", Labels.t("seats.s018", "컴패니언 등록"));
                newBtn.id = "seats-new-cta-btn";
                Icons.slot(newBtn, "icon", Icons.PLUS);
                newBtn.addEventListener("click", evt -> {
                    addOpen = true;
                    elemental2.dom.Element panelEl = DomGlobal.document.querySelector("details.new-seat-panel");
                    if (panelEl instanceof HTMLDetailsElement) {
                        ((HTMLDetailsElement) panelEl).open = true;
                        panelEl.scrollIntoView();
                        DomGlobal.requestAnimationFrame(ts -> {
                            elemental2.dom.Element idField = DomGlobal.document.getElementById("new-seat-id");
                            if (idField instanceof HTMLElement) ((HTMLElement) idField).focus();
                        });
                    }
                });
            }
            if (canManageNode) {
                HTMLElement judgeBtn = add(ctas, "md-outlined-button", Labels.t("seats.judgeCta", "판정 모델"));
                judgeBtn.id = "seats-judge-cta-btn";
                Icons.slot(judgeBtn, "icon", Icons.SHIELD_CHECK);
                judgeBtn.addEventListener("click", evt -> {
                    judgeOpen = true;
                    elemental2.dom.Element panelEl = DomGlobal.document.querySelector("details.judge-agent-panel");
                    if (panelEl instanceof HTMLDetailsElement) {
                        ((HTMLDetailsElement) panelEl).open = true;
                        panelEl.scrollIntoView();
                    }
                });
            }
        }

        HTMLElement orderBanner = add(root(), "div", "");
        orderBanner.id = "seats-order-banner";
        orderBanner.className = "companion-order-banner";
        orderBanner.setAttribute("hidden", "");

        HTMLElement emptyMsg = add(root(), "p", Labels.t("seats.filterEmpty", "선택한 상태 또는 검색어에 해당하는 컴패니언이 없습니다."));
        emptyMsg.id = "seats-filter-empty";
        emptyMsg.className = "seats-filter-empty panel-sub";
        emptyMsg.setAttribute("hidden", "");
    }

    private static String toJsonStringArray(List<String> ids) {
        JSONArray arr = new JSONArray();
        if (ids != null) {
            for (int i = 0; i < ids.size(); i++) {
                arr.set(i, new com.google.gwt.json.client.JSONString(ids.get(i)));
            }
        }
        return arr.toString();
    }

    private void moveSeatOrder(String seatId, String targetOrDelta, String focusAction) {
        if (seatId == null || seatId.isEmpty() || visibleSeatIds.size() < 2) return;
        String reorderedJson = Seats.currentGateway.reorderCompanionIds(
                currentZone, currentWorkspaceId,
                toJsonStringArray(allKnownSeatIds),
                toJsonStringArray(visibleSeatIds),
                seatId, targetOrDelta);
        Seats.currentGateway.saveCompanionOrder(currentZone, currentWorkspaceId, reorderedJson, toJsonStringArray(allKnownSeatIds));
        if (focusAction != null && !focusAction.isEmpty()) {
            pendingFocusSeatId = seatId;
            pendingFocusAction = focusAction;
            Runnable restore = () -> restorePendingSeatOrderFocus();
            restore.run();
            DomGlobal.requestAnimationFrame(ts -> restore.run());
        }
    }

    private String pendingFocusSeatId = "";
    private String pendingFocusAction = "";

    private void restorePendingSeatOrderFocus() {
        if (pendingFocusSeatId == null || pendingFocusSeatId.isEmpty()) return;
        String seatId = pendingFocusSeatId;
        String focusAction = pendingFocusAction;
        String esc = seatId.replace("\\", "\\\\").replace("\"", "\\\"");
        elemental2.dom.Element btn = DomGlobal.document.querySelector(
                "[data-seat-card=\"" + esc + "\"] .seat-order-btn[data-order-action=\"" + focusAction + "\"]");
        if (btn instanceof HTMLElement && !btn.hasAttribute("disabled")) {
            ((HTMLElement) btn).focus();
            return;
        }
        String altAct = "up".equals(focusAction) ? "down" : "up";
        elemental2.dom.Element alt = DomGlobal.document.querySelector(
                "[data-seat-card=\"" + esc + "\"] .seat-order-btn[data-order-action=\"" + altAct + "\"]");
        if (alt instanceof HTMLElement && !alt.hasAttribute("disabled")) {
            ((HTMLElement) alt).focus();
        }
    }

    private void syncSeatCardsOrderDom(List<HTMLElement> orderedCardEls) {
        if (orderedCardEls == null || orderedCardEls.isEmpty()) return;
        elemental2.dom.Element prevActive = DomGlobal.document.activeElement;
        boolean activeInsideCards = false;
        if (prevActive != null) {
            for (HTMLElement c : orderedCardEls) {
                if (c != null && c.contains(prevActive)) {
                    activeInsideCards = true;
                    break;
                }
            }
        }
        Node parent = orderedCardEls.get(0).parentNode;
        if (parent != null && orderedCardEls.size() > 1) {
            Node anchor = orderedCardEls.get(0);
            for (int i = 1; i < orderedCardEls.size(); i++) {
                HTMLElement el = orderedCardEls.get(i);
                if (el.parentNode == parent && anchor.nextSibling != el) {
                    parent.insertBefore(el, anchor.nextSibling);
                }
                anchor = el;
            }
        }
        if (activeInsideCards && prevActive instanceof HTMLElement && DomGlobal.document.activeElement != prevActive) {
            ((HTMLElement) prevActive).focus();
        }
        if (pendingFocusSeatId != null && !pendingFocusSeatId.isEmpty()) {
            restorePendingSeatOrderFocus();
            pendingFocusSeatId = "";
            pendingFocusAction = "";
        }
        int visTotal = visibleSeatIds.size();
        for (HTMLElement cardEl : orderedCardEls) {
            String sid = cardEl.getAttribute("data-seat-card");
            if (sid == null || sid.isEmpty()) {
                elemental2.dom.Element inner = cardEl.querySelector("[data-seat-card]");
                if (inner != null) sid = inner.getAttribute("data-seat-card");
            }
            if (sid == null || sid.isEmpty()) continue;
            final String seatId = sid;
            int visIdx = visibleSeatIds.indexOf(seatId);
            cardEl.setAttribute("data-order-edit", orderEditMode ? "true" : "false");
            if (orderEditMode && visIdx >= 0 && visTotal >= 2) {
                cardEl.setAttribute("draggable", "true");
            } else {
                cardEl.removeAttribute("draggable");
            }
            if (!"1".equals(cardEl.getAttribute("data-seat-order-wired"))) {
                cardEl.setAttribute("data-seat-order-wired", "1");
                cardEl.addEventListener("dragstart", evt -> {
                    if (!orderEditMode) { evt.preventDefault(); return; }
                    draggingSeatId = seatId;
                    cardEl.classList.add("is-dragging");
                });
                cardEl.addEventListener("dragend", evt -> {
                    draggingSeatId = null;
                    cardEl.classList.remove("is-dragging");
                    cardEl.classList.remove("is-drag-over");
                });
                cardEl.addEventListener("dragover", evt -> {
                    if (!orderEditMode || draggingSeatId == null || draggingSeatId.equals(seatId)) return;
                    evt.preventDefault();
                    cardEl.classList.add("is-drag-over");
                });
                cardEl.addEventListener("dragleave", evt -> cardEl.classList.remove("is-drag-over"));
                cardEl.addEventListener("drop", evt -> {
                    if (!orderEditMode || draggingSeatId == null || draggingSeatId.equals(seatId)) return;
                    evt.preventDefault();
                    cardEl.classList.remove("is-drag-over");
                    String dragged = draggingSeatId;
                    draggingSeatId = null;
                    moveSeatOrder(dragged, seatId, null);
                });
                cardEl.addEventListener("keydown", evt -> {
                    if (!orderEditMode) return;
                    KeyboardEvent ke = Js.uncheckedCast(evt);
                    if (!ke.altKey) return;
                    if ("ArrowUp".equals(ke.key)) {
                        evt.preventDefault();
                        moveSeatOrder(seatId, "-1", "up");
                    } else if ("ArrowDown".equals(ke.key)) {
                        evt.preventDefault();
                        moveSeatOrder(seatId, "1", "down");
                    }
                });
            }
            elemental2.dom.Element ctrl = cardEl.querySelector(".seat-order-controls");
            if (!orderEditMode || visIdx < 0 || visTotal < 2) {
                if (ctrl != null) ctrl.setAttribute("hidden", "");
                continue;
            }
            HTMLElement ctrlEl;
            if (ctrl instanceof HTMLElement) {
                ctrlEl = (HTMLElement) ctrl;
                ctrlEl.removeAttribute("hidden");
            } else {
                ctrlEl = (HTMLElement) DomGlobal.document.createElement("div");
                ctrlEl.className = "seat-order-controls";
                HTMLElement handle = add(ctrlEl, "span", "⋮⋮");
                handle.className = "workload-drag-handle seat-order-drag-handle";
                handle.setAttribute("aria-hidden", "true");
                HTMLElement rank = add(ctrlEl, "span", "");
                rank.className = "workload-rank-badge seat-order-rank";
                HTMLElement upBtn = add(ctrlEl, "button", "▲");
                upBtn.setAttribute("type", "button");
                upBtn.className = "workload-order-btn seat-order-btn";
                upBtn.setAttribute("data-order-action", "up");
                upBtn.setAttribute("aria-label", Labels.t("agents.workloadOrderMoveUp", "{0} 위로 이동", seatId));
                upBtn.addEventListener("click", evt -> {
                    evt.preventDefault();
                    evt.stopPropagation();
                    moveSeatOrder(seatId, "-1", "up");
                });
                HTMLElement downBtn = add(ctrlEl, "button", "▼");
                downBtn.setAttribute("type", "button");
                downBtn.className = "workload-order-btn seat-order-btn";
                downBtn.setAttribute("data-order-action", "down");
                downBtn.setAttribute("aria-label", Labels.t("agents.workloadOrderMoveDown", "{0} 아래로 이동", seatId));
                downBtn.addEventListener("click", evt -> {
                    evt.preventDefault();
                    evt.stopPropagation();
                    moveSeatOrder(seatId, "1", "down");
                });
                if (cardEl.firstChild != null) cardEl.insertBefore(ctrlEl, cardEl.firstChild);
                else cardEl.appendChild(ctrlEl);
            }
            elemental2.dom.Element rankEl = ctrlEl.querySelector(".seat-order-rank");
            if (rankEl != null) rankEl.textContent = "#" + (visIdx + 1);
            elemental2.dom.Element up = ctrlEl.querySelector(".seat-order-btn[data-order-action=\"up\"]");
            if (up != null) {
                if (visIdx <= 0) up.setAttribute("disabled", "");
                else up.removeAttribute("disabled");
            }
            elemental2.dom.Element down = ctrlEl.querySelector(".seat-order-btn[data-order-action=\"down\"]");
            if (down != null) {
                if (visIdx >= visTotal - 1) down.setAttribute("disabled", "");
                else down.removeAttribute("disabled");
            }
        }
    }

    private void syncSeatOrderBanner() {
        elemental2.dom.Element el = DomGlobal.document.getElementById("seats-order-banner");
        if (!(el instanceof HTMLElement)) return;
        HTMLElement banner = (HTMLElement) el;
        JSONObject snap = null;
        try {
            String raw = Seats.currentGateway.getCompanionOrderState(currentZone, currentWorkspaceId, toJsonStringArray(allKnownSeatIds));
            JSONValue parsed = raw == null ? null : JSONParser.parseStrict(raw);
            snap = parsed == null ? null : parsed.isObject();
        } catch (Throwable ignored) {}
        if (snap == null) {
            banner.setAttribute("hidden", "");
            return;
        }
        boolean hasLegacy = bool(snap, "has_legacy");
        String mode = str(snap, "mode");
        boolean showMode = "browser_only".equals(mode) || "conflict".equals(mode) || "error".equals(mode);
        if (!hasLegacy && !showMode) {
            banner.innerHTML = "";
            banner.setAttribute("hidden", "");
            return;
        }
        banner.removeAttribute("hidden");
        banner.innerHTML = "";
        banner.className = "companion-order-banner " + (hasLegacy ? "is-legacy" : "is-" + mode);
        banner.setAttribute("data-order-banner-mode", hasLegacy ? "legacy_import" : mode);
        if (hasLegacy) {
            int cnt = values(snap, "legacy_ids").size();
            add(banner, "span", Labels.t("companionOrder.legacyPrompt",
                    "이 브라우저에 저장된 과거 컴패니언 순서({0}개)를 계정 설정으로 가져올까요?", String.valueOf(cnt)))
                    .className = "companion-order-banner-text";
            HTMLElement actions = add(banner, "div", "");
            actions.className = "companion-order-banner-actions";
            HTMLElement impBtn = add(actions, "md-filled-tonal-button", Labels.t("companionOrder.legacyImportBtn", "순서 가져오기"));
            impBtn.className = "companion-order-import-btn";
            impBtn.addEventListener("click", evt -> {
                evt.preventDefault();
                Seats.currentGateway.importLegacyCompanionOrder(currentZone, currentWorkspaceId, toJsonStringArray(allKnownSeatIds));
            });
            HTMLElement disBtn = add(actions, "md-text-button", Labels.t("companionOrder.legacyDismissBtn", "무시"));
            disBtn.className = "companion-order-dismiss-btn";
            disBtn.addEventListener("click", evt -> {
                evt.preventDefault();
                Seats.currentGateway.dismissLegacyCompanionOrder(currentZone, currentWorkspaceId);
            });
        } else if ("browser_only".equals(mode)) {
            add(banner, "span", Labels.t("companionOrder.browserOnly",
                    "공유 인증 환경입니다. 컴패니언 순서는 이 브라우저에만 저장됩니다.")).className = "companion-order-banner-text";
        } else if ("conflict".equals(mode)) {
            add(banner, "span", Labels.t("companionOrder.conflict",
                    "다른 세션에서 순서가 변경되어 최신 순서를 다시 불러왔습니다. 확인 후 다시 조정하세요.")).className = "companion-order-banner-text";
        } else {
            add(banner, "span", Labels.t("companionOrder.saveError",
                    "컴패니언 순서 저장에 실패했습니다: {0}", str(snap, "error"))).className = "companion-order-banner-text";
        }
    }

    private void syncSeatFilterBar(HTMLElement bar, int shown, int total) {
        if (bar == null) return;
        elemental2.dom.NodeList<elemental2.dom.Element> chips = bar.querySelectorAll("md-filter-chip[data-seat-filter]");
        for (int i = 0; i < chips.length; i++) {
            elemental2.dom.Element chip = chips.getAt(i);
            String key = chip.getAttribute("data-seat-filter");
            boolean sel = key != null && key.equals(seatStatusFilter);
            Js.asPropertyMap(chip).set("selected", sel);
            if (sel) chip.setAttribute("selected", "");
            else chip.removeAttribute("selected");
        }
        elemental2.dom.Element countEl = bar.querySelector("#seats-filter-count");
        if (countEl != null) {
            countEl.textContent = shown == total
                    ? Labels.t("seats.filterTotal", "총 {0}명", String.valueOf(total))
                    : Labels.t("seats.filterCount", "{0} / {1}명 표시", String.valueOf(shown), String.valueOf(total));
        }
        elemental2.dom.Element editBtn = bar.querySelector("#seats-order-edit-btn");
        if (editBtn != null) {
            editBtn.textContent = orderEditMode
                    ? Labels.t("agents.workloadOrderDone", "편집 완료")
                    : Labels.t("agents.workloadOrderEdit", "순서 편집");
            editBtn.setAttribute("aria-pressed", orderEditMode ? "true" : "false");
            if (shown < 2) editBtn.setAttribute("hidden", "");
            else editBtn.removeAttribute("hidden");
        }
        elemental2.dom.Element resetBtn = bar.querySelector("#seats-order-reset-btn");
        if (resetBtn != null) {
            boolean hasCustom = false;
            try {
                String raw = Seats.currentGateway.getCompanionOrderState(currentZone, currentWorkspaceId, toJsonStringArray(allKnownSeatIds));
                JSONValue parsed = raw == null ? null : JSONParser.parseStrict(raw);
                JSONObject snap = parsed == null ? null : parsed.isObject();
                hasCustom = snap != null && !values(snap, "seat_ids").isEmpty();
            } catch (Throwable ignored) {}
            if (!hasCustom) resetBtn.setAttribute("hidden", "");
            else resetBtn.removeAttribute("hidden");
        }
        syncSeatOrderBanner();
        elemental2.dom.Element emptyEl = DomGlobal.document.getElementById("seats-filter-empty");
        if (emptyEl != null) {
            if (total > 0 && shown == 0) emptyEl.removeAttribute("hidden");
            else emptyEl.setAttribute("hidden", "");
        }
    }

    private void rerenderList() {
        if (lastSource == null || lastSource.isEmpty()) return;
        JSONObject payload = parse(lastSource);
        String q = seatSearchQuery == null ? "" : seatSearchQuery.trim().toLowerCase();
        int total = 0;
        int shown = 0;
        for (JSONValue value : values(payload, "seats")) {
            JSONObject row = value.isObject();
            if (row == null) continue;
            total++;
            String seatId = str(row, "seat_id");
            boolean visible = matchesSeatFilter(payload, row, seatStatusFilter, q);
            if (visible) shown++;
            elemental2.dom.Element cardEl = DomGlobal.document.querySelector("[data-seat-card=\"" + seatId.replace("\\", "\\\\").replace("\"", "\\\"") + "\"]");
            if (cardEl != null) {
                if (visible) cardEl.removeAttribute("hidden");
                else cardEl.setAttribute("hidden", "");
            }
        }
        elemental2.dom.Element bar = DomGlobal.document.getElementById("seats-filter-bar");
        if (bar instanceof HTMLElement) {
            syncSeatFilterBar((HTMLElement) bar, shown, total);
        }
    }

    private void nodeHeading(String title, String subtitle, String tone){
        HTMLElement head=add(root(),"header",""); head.className="seat-node-heading";
        Icons.inline(head, Icons.SERVER);
        add(head,"h2",title);
        if(!subtitle.isEmpty()) {
            HTMLElement badge = add(head,"span",subtitle);
            badge.className = "badge " + (tone == null || tone.isEmpty() ? "neutral" : tone);
        }
    }


    static void appendSelectOpt(HTMLElement select, String value, String label, boolean selected) {
        HTMLElement opt = (HTMLElement) DomGlobal.document.createElement("md-select-option");
        opt.setAttribute("value", value);
        if (selected) opt.setAttribute("selected", "");
        add(opt, "div", label).setAttribute("slot", "headline");
        select.appendChild(opt);
    }

    static boolean shouldClampInstructions(String markdown) {
        if (markdown == null) return false;
        String trimmed = markdown.trim();
        if (trimmed.length() > 120) return true;
        int newlines = 0;
        for (int i = 0; i < trimmed.length(); i++) {
            if (trimmed.charAt(i) == '\n') {
                newlines++;
                if (newlines >= 2) return true;
            }
        }
        return false;
    }

    static void renderSeatInstructionsPreview(HTMLElement parent, String markdown) {
        if (markdown == null || markdown.trim().isEmpty()) return;
        HTMLElement row = add(parent, "div", "");
        row.className = "field field-md seat-instructions-field";
        HTMLElement lbl = add(row, "span", "");
        lbl.className = "field-label";
        lbl.appendChild(DomGlobal.document.createTextNode(Labels.t("seats.instructions", "행동 지침")));
        HTMLElement val = add(row, "div", "");
        val.className = "field-md-value seat-instructions-preview";
        renderMarkdown(val, markdown);
        if (shouldClampInstructions(markdown)) {
            val.classList.add("is-clamped");
            String expandLabel = Labels.t("seats.instructionsExpand", "지침 더 보기");
            String collapseLabel = Labels.t("seats.instructionsCollapse", "접기");
            HTMLElement toggle = add(row, "md-text-button", expandLabel);
            toggle.className = "seat-instructions-toggle";
            toggle.setAttribute("type", "button");
            toggle.setAttribute("aria-expanded", "false");
            toggle.addEventListener("click", ev -> {
                ev.stopPropagation();
                boolean clamped = val.classList.toggle("is-clamped");
                toggle.setAttribute("aria-expanded", clamped ? "false" : "true");
                toggle.textContent = clamped ? expandLabel : collapseLabel;
            });
        }
    }

    static String seatName(JSONObject row) {
        String name = str(row, "display_name").trim();
        return name.isEmpty() ? str(row, "seat_id") : name;
    }

    private void renderSeatCard(JSONObject payload, JSONObject row, JSONObject dossiers, String seatId, String seatZone, boolean canManage, boolean canOperate, boolean inDetail, boolean editRouteOpen) {
        String archId = str(row, "archetype_id");
        HTMLElement c = card(archId, seatName(row), seatZone);
        c.setAttribute("data-seat-card", seatId);
        if (inDetail) {
            c.classList.add("seat-detail-aside");
        } else {
            makeCardTitleClickable(c, () -> Seats.currentGateway.go("/companions/" + com.google.gwt.http.client.URL.encodePathSegment(seatId)));
        }
        HTMLElement headEl = (HTMLElement) c.querySelector("header");
        if (headEl != null) {
            HTMLElement rtBadge = appendAgentStatusBadge(headEl, payload, seatId, "");
            if (rtBadge != null) {
                rtBadge.classList.add("seat-live-activity-link");
                rtBadge.setAttribute("role", "link");
                rtBadge.setAttribute("tabindex", "0");
                rtBadge.setAttribute("data-seat-activity-link", seatId);
                rtBadge.title = Labels.t("seats.openRuntimeActivity", "런타임 및 활동 보기");
                rtBadge.addEventListener("click", evt -> {
                    evt.stopPropagation();
                    Seats.currentGateway.go("/agents");
                });
            }
            if (canManage) {
                HTMLElement delSeatBtn = add(headEl, "md-icon-button", "");
                delSeatBtn.className = "delete-seat-btn";
                String delLabel = Labels.t("seats.delete", "에이전트 삭제");
                delSeatBtn.setAttribute("title", delLabel);
                delSeatBtn.setAttribute("aria-label", delLabel);
                Icons.inline(delSeatBtn, Icons.TRASH_CAN);
                delSeatBtn.addEventListener("click", evt -> {
                    evt.stopPropagation();
                    Seats.currentGateway.deleteSeat(seatId, seatZone);
                });
            }
        }
        String curDel = str(row, "delegate");
        field(c, Labels.t("seats.s001", "에이전트 런타임"), curDel);
        RuntimePluginsView.appendSeatCardRuntimePluginNotice(c, payload, curDel);
        String curModel = str(row, "model");
        renderSeatProviderAndModelFields(c, curDel, curModel);
        String folder = str(row, "folder");
        String repoLabel = str(row, "repo_id");
        if (!folder.isEmpty() && repoLabel.isEmpty()) repoLabel = str(row, "repo_root");
        if (!folder.isEmpty() && repoLabel.isEmpty()) repoLabel = Labels.t("seats.noRepository", "연결된 저장소 없음");
        field(c, Labels.t("seats.s004", "저장소"), repoLabel);
        HTMLElement secondaryMetaTarget = c;
        HTMLDetailsElement seatMetaDetails = null;
        if (!inDetail) {
            seatMetaDetails = (HTMLDetailsElement) DomGlobal.document.createElement("details");
            seatMetaDetails.className = "card-meta-details";
            HTMLElement metaSum = add(seatMetaDetails, "summary", "");
            metaSum.className = "has-fa-icon";
            Icons.inline(metaSum, Icons.GEARS, "xs");
            add(metaSum, "span", Labels.t("seats.metaDetails", "세부 설정 보기"));
            secondaryMetaTarget = add(seatMetaDetails, "div", "");
            secondaryMetaTarget.className = "card-meta-details-body";
        }
        if (!folder.isEmpty()) field(secondaryMetaTarget, Labels.t("seats.folder", "시작 폴더"), folder);
        else if ("secure".equals(seatZone)) field(secondaryMetaTarget, Labels.t("seats.startDir","작업 시작 위치 (저장소 기준)"), str(row,"start_dir").isEmpty()?".":str(row,"start_dir"));
        if (inDetail) {
            String cwd=str(obj(obj(payload,"seat_runtime_states"),seatId),"workdir");
            if (!cwd.isEmpty()) field(c, Labels.t("seats.currentDir","현재 실행 경로"),cwd);
        }
        List<String> seatReqCaps = new ArrayList<>();
        List<String> seatReqCapLabels = new ArrayList<>();
        for (JSONValue cv : values(row, "required_capabilities")) {
            if (cv.isString() != null && !cv.isString().stringValue().trim().isEmpty()) {
                String ck = cv.isString().stringValue().trim();
                seatReqCaps.add(ck);
                seatReqCapLabels.add(capabilityLabel(ck));
            }
        }
        if (!seatReqCapLabels.isEmpty()) {
            field(secondaryMetaTarget, Labels.t("seats.requiredCaps", "추가 기능"), String.join(", ", seatReqCapLabels));
        }
        String curResp = str(row, "responsibility");
        if (!curResp.isEmpty()) {
            fieldMarkdown(c, Labels.t("seats.responsibility", "담당 업무 (R&R)"), curResp);
        }
        String curInst = str(row, "instructions");
        if (!curInst.isEmpty()) {
            if (inDetail) {
                fieldMarkdown(c, Labels.t("seats.instructions", "행동 지침"), curInst);
            } else {
                renderSeatInstructionsPreview(c, curInst);
            }
        }
        List<String> curNamespaces = new ArrayList<>();
        for (JSONValue item : values(row, "allowed_namespaces")) {
            if (item.isString() != null) {
                String ns = item.isString().stringValue().trim();
                if (!ns.isEmpty()) {
                    curNamespaces.add(ns);
                    field(secondaryMetaTarget, Labels.t("seats.s005", "담당 범위"), ns);
                }
            }
        }
        if (seatMetaDetails != null && secondaryMetaTarget.childElementCount > 0) {
            c.appendChild(seatMetaDetails);
        }
        List<String> curConsultWritable = new ArrayList<>();
        for (JSONValue item : values(row, "consult_writable_paths")) {
            if (item.isString() != null) {
                String wp = item.isString().stringValue().trim();
                if (!wp.isEmpty()) {
                    curConsultWritable.add(wp);
                }
            }
        }
        if (!curConsultWritable.isEmpty()) {
            field(c, Labels.t("seats.consultWritablePaths", "읽기 전용 대화 쓰기 허용 경로"), String.join(", ", curConsultWritable));
        }

        final HTMLDetailsElement[] editBoxRef = new HTMLDetailsElement[]{null};
        if (canManage) {
            List<JSONValue> cfgPeers = values(payload, "configured_peers");
            if (!cfgPeers.isEmpty()) {
                HTMLElement pubBar = add(c, "div", "");
                pubBar.className = "seat-remote-publish-bar";
                add(pubBar, "span", Labels.t("seats.remotePublishTitle", "원격 노드 공개")).className = "seat-remote-publish-label";
                HTMLElement chipSet = add(pubBar, "md-chip-set", "");
                for (JSONValue pv : cfgPeers) {
                    JSONObject p = pv == null ? null : pv.isObject();
                    if (p == null) continue;
                    String peerId = str(p, "id");
                    if (peerId.isEmpty()) continue;
                    boolean isPublished = false;
                    for (JSONValue pubV : values(p, "publish")) {
                        JSONObject pubO = pubV == null ? null : pubV.isObject();
                        if (pubO != null && seatId.equals(str(pubO, "seat"))) {
                            isPublished = true;
                            break;
                        }
                    }
                    HTMLElement chip = add(chipSet, "md-filter-chip", "");
                    chip.className = "seat-remote-publish-chip";
                    chip.setAttribute("data-peer-id", peerId);
                    chip.setAttribute("label", peerId + " · " + (isPublished
                            ? Labels.t("seats.remotePublished", "원격 공개 중")
                            : Labels.t("seats.remotePrivate", "로컬 전용 (비공개)")));
                    if (isPublished) {
                        chip.setAttribute("selected", "");
                        Js.asPropertyMap(chip).set("selected", true);
                    }
                    final boolean curPublished = isPublished;
                    final String roleForPub = curResp.isEmpty() ? seatId : curResp;
                    chip.addEventListener("click", evt -> {
                        JSONObject bodyObj = new JSONObject();
                        JSONObject tog = new JSONObject();
                        tog.put("seat", new com.google.gwt.json.client.JSONString(seatId));
                        tog.put("enabled", com.google.gwt.json.client.JSONBoolean.getInstance(!curPublished));
                        tog.put("role", new com.google.gwt.json.client.JSONString(roleForPub));
                        tog.put("handoff", com.google.gwt.json.client.JSONBoolean.getInstance(true));
                        bodyObj.put("toggle_seat", tog);
                        Seats.currentGateway.updatePeerPublish(peerId, bodyObj.toString(), rj -> {});
                    });
                }
            }
            if (inDetail) {
                boolean autoOpenEdit = editRouteOpen || seatId.equals(pendingEditSeatId);
                if (seatId.equals(pendingEditSeatId)) pendingEditSeatId = "";
                editBoxRef[0] = seatEditorForm.renderSeatSwitchBox(c, payload, seatId, seatName(row), archId, seatZone, str(row, "delegate"), str(row, "endpoint_profile"), str(row, "model"), str(row, "repo_id"), String.join(", ", curNamespaces), String.join(", ", curConsultWritable), str(row, "folder"), str(row, "start_dir"), curResp, curInst, seatReqCaps, inDetail, autoOpenEdit);
            }
        }

        JSONObject dos = obj(dossiers, seatId);
        if (dos != null) {
            HTMLElement panel = add(c, "div", "");
            panel.className = "dossier-panel";
            add(panel, "h3", Labels.t("seats.s006", "업무 지침·기록"));
            JSONObject mat = obj(dos, "maturity");
            if (mat != null) {
                field(panel, Labels.t("seats.s009", "완료 케이스"), str(mat, "completed_cases") + Labels.t("seats.s010", "건 (정리 rev ") + str(dos, "dream_revision") + ")");
            }
            List<JSONValue> episodes = values(dos, "episodic_buffer");
            if (!episodes.isEmpty()) {
                field(panel, Labels.t("seats.s011", "작업 회고 대기"), episodes.size() + Labels.t("seats.s012", "건 대기"));
            }
            List<JSONValue> corrections = values(dos, "standing_corrections");
            List<JSONValue> principles = values(dos, "semantic_principles");
            if (!corrections.isEmpty() || !principles.isEmpty()) {
                HTMLElement list = add(panel, "md-list", "");
                list.className = "dossier-list";
                boolean first = true;
                for (JSONValue cv : corrections) {
                    JSONObject cor = cv.isObject();
                    if (cor == null) continue;
                    if (!first) add(list, "md-divider", "");
                    first = false;
                    String entryId = str(cor, "id"), rule = str(cor, "rule");
                    boolean pinned = "true".equals(str(cor, "pinned"));
                    HTMLElement item = add(list, "md-list-item", "");
                    item.className = "dossier-item";
                    Icons.slot(item, "start", pinned ? Icons.THUMBTACK : Icons.COMPASS_DRAFTING);
                    HTMLElement hl = add(item, "div", "");
                    hl.className = "dossier-item-md";
                    hl.setAttribute("slot", "headline");
                    renderMarkdown(hl, (pinned ? Labels.t("seats.s013", "[고정 규칙] ") : Labels.t("seats.s014", "[교정 규칙] ")) + rule);
                    if (canManage) {
                        HTMLElement delBtn = add(item, "md-text-button", Labels.t("seats.s015", "원칙 삭제"));
                        delBtn.setAttribute("slot", "end");
                        delBtn.className = "prune-btn";
                        Icons.slot(delBtn, "icon", Icons.TRASH_CAN);
                        delBtn.addEventListener("click", evt -> Seats.currentGateway.prune(seatId, seatZone, entryId, rule));
                    }
                }
                for (JSONValue pv : principles) {
                    JSONObject prin = pv.isObject();
                    if (prin == null) continue;
                    if (!first) add(list, "md-divider", "");
                    first = false;
                    String entryId = str(prin, "id"), claim = str(prin, "claim");
                    HTMLElement item = add(list, "md-list-item", "");
                    item.className = "dossier-item";
                    Icons.slot(item, "start", Icons.LIGHTBULB);
                    HTMLElement hl = add(item, "div", "");
                    hl.className = "dossier-item-md";
                    hl.setAttribute("slot", "headline");
                    renderMarkdown(hl, "[" + str(prin, "applies_when") + "] " + claim);
                    List<JSONValue> evCases = values(prin, "evidence_cases");
                    if (!evCases.isEmpty()) {
                        StringBuilder sb = new StringBuilder();
                        for (JSONValue ev : evCases) {
                            if (ev.isString() != null) {
                                if (sb.length() > 0) sb.append(", ");
                                sb.append(ev.isString().stringValue());
                            }
                        }
                        if (sb.length() > 0) {
                            HTMLElement sup = add(item, "div", sb.toString());
                            sup.setAttribute("slot", "supporting-text");
                        }
                    }
                    if (canManage) {
                        HTMLElement delBtn = add(item, "md-text-button", Labels.t("seats.s015", "원칙 삭제"));
                        delBtn.setAttribute("slot", "end");
                        delBtn.className = "prune-btn";
                        Icons.slot(delBtn, "icon", Icons.TRASH_CAN);
                        delBtn.addEventListener("click", evt -> Seats.currentGateway.prune(seatId, seatZone, entryId, claim));
                    }
                }
            }
        }
        if (canManage || canOperate) {
            HTMLElement foot = add(c, "footer", "");
            foot.className = "seat-card-footer";
            if (canManage && !inDetail) {
                HTMLElement editSeatBtn = add(foot, "md-filled-tonal-button", Labels.t("seats.edit", "컴패니언 편집"));
                editSeatBtn.className = "edit-seat-btn";
                Icons.slot(editSeatBtn, "icon", Icons.GEARS);
                editSeatBtn.addEventListener("click", evt ->
                        Seats.currentGateway.go("/companions/" + com.google.gwt.http.client.URL.encodePathSegment(seatId) + "/edit"));
            }
            if (canOperate) {
                HTMLElement dreamBtn = actionWithIcon(foot, Labels.t("seats.s030", "업무 기록 정리"),
                        () -> Seats.currentGateway.dreamSeat(seatId, seatZone), false, Icons.LIGHTBULB, false);
                dreamBtn.classList.add("dream-seat-btn");
                String rtState = resolveSeatRuntimeState(payload, seatId, "");
                boolean seatBusy = "busy".equals(rtState) || "running".equals(rtState) || "working".equals(rtState) || "booting".equals(rtState);
                final HTMLElement[] restartBtnRef = new HTMLElement[1];
                HTMLElement restartBtn = add(foot, "md-text-button", Labels.t("seats.restart", "재부팅"));
                Icons.slot(restartBtn, "icon", Icons.ARROWS_ROTATE);
                restartBtn.addEventListener("click", evt -> {
                    if (restartBtnRef[0] != null && restartBtnRef[0].hasAttribute("disabled")) return;
                    if (!seatBusy && restartBtnRef[0] != null) {
                        restartBtnRef[0].setAttribute("disabled", "");
                        DomGlobal.setTimeout(args -> {
                            if (restartBtnRef[0] != null) restartBtnRef[0].removeAttribute("disabled");
                        }, 2000);
                    }
                    Seats.currentGateway.restartSeat(seatId, seatZone, seatBusy);
                });
                restartBtnRef[0] = restartBtn;
                restartBtn.classList.add("restart-seat-btn");
                restartBtn.setAttribute("data-seat-restart", seatId);
            }
        }
    }


    static String capabilityLabel(String capKey) {
        switch (capKey) {
            case "vision_input": return Labels.t("seats.cap.vision_input", "이미지 입력");
            case "external_publish": return Labels.t("seats.cap.external_publish", "외부 채널 게시");
            case "image_gen": return Labels.t("seats.cap.image_gen", "이미지 생성");
            default: return capKey;
        }
    }

    static boolean routeSupportsAll(JSONObject route, Set<String> requiredCaps) {
        if (requiredCaps == null || requiredCaps.isEmpty()) return true;
        Set<String> have = new LinkedHashSet<>();
        for (JSONValue cv : values(route, "capabilities")) {
            if (cv.isString() != null) have.add(cv.isString().stringValue().trim());
        }
        return have.containsAll(requiredCaps);
    }

    static String diagnoseMissingRouteReason(JSONObject payload, String targetZone, Set<String> selectedCaps) {
        if (selectedCaps.contains("external_publish")) {
            return Labels.t("seats.noPublish", "대상 채널에 게시할 수 있는 어댑터와 게시 권한이 선언된 개방 엔드포인트가 필요합니다.");
        }
        if (selectedCaps.contains("image_gen")) {
            return Labels.t("seats.noImage", "생성된 이미지를 산출물로 저장하는 어댑터와 이미지 생성 모델이 필요합니다.");
        }
        if (selectedCaps.contains("vision_input")) {
            return Labels.t("seats.noVision", "이미지 입력을 실제로 전달할 수 있는 어댑터(codex, opencode)와 멀티모달 모델 조합이 필요합니다.");
        }
        List<String> unconfiguredEps = new ArrayList<>();
        for (JSONValue ev : values(payload, "endpoint_profiles")) {
            JSONObject ep = ev.isObject();
            if (ep == null) continue;
            if (!targetZone.isEmpty() && !targetZone.equals(str(ep, "zone"))) continue;
            if (values(ep, "harnesses").isEmpty() && !str(ep, "name").isEmpty()) {
                unconfiguredEps.add(str(ep, "name"));
            }
        }
        if (!unconfiguredEps.isEmpty()) {
            return Labels.t("seats.noHarnesses", "엔드포인트에 harnesses 항목이 비어 있습니다 (nerv.toml 설정 필요): ") + String.join(", ", unconfiguredEps);
        }
        return Labels.t("seats.noRoute", "구성된 엔드포인트의 harnesses, models, 설치된 런타임과 보안 구역을 확인하세요.");
    }

    static void renderSeatProviderAndModelFields(HTMLElement cardEl, String curDel, String curModel) {
        String trimmed = curModel == null ? "" : curModel.trim();
        if (("magi".equals(curDel) || "opencode".equals(curDel)) && !trimmed.isEmpty()) {
            int slash = trimmed.indexOf('/');
            if (slash > 0) {
                String prov = trimmed.substring(0, slash).trim();
                String mod = trimmed.substring(slash + 1).trim();
                field(cardEl, Labels.t("seats.provider", "프로바이더"), prov);
                field(cardEl, Labels.t("seats.s002", "모델"), mod.isEmpty() ? Labels.t("seats.defaultModel", "기본 모델") : mod);
                return;
            }
            if ("magi".equals(curDel) && ("claudecode".equalsIgnoreCase(trimmed) || "claude".equalsIgnoreCase(trimmed)
                    || "codex".equalsIgnoreCase(trimmed) || "antigravity".equalsIgnoreCase(trimmed)
                    || "agy".equalsIgnoreCase(trimmed) || "default".equalsIgnoreCase(trimmed))) {
                field(cardEl, Labels.t("seats.provider", "프로바이더"), trimmed);
                field(cardEl, Labels.t("seats.s002", "모델"), Labels.t("seats.defaultModel", "기본 모델"));
                return;
            }
        }
        field(cardEl, Labels.t("seats.s002", "모델"), trimmed.isEmpty() ? Labels.t("seats.defaultModel", "기본 모델") : trimmed);
    }

    static final class ProviderCatalogEntry {
        final String id;
        final String label;
        final boolean prefixModel;
        final List<String> models;

        ProviderCatalogEntry(String id, String label, boolean prefixModel, List<String> models) {
            this.id = id;
            this.label = label;
            this.prefixModel = prefixModel;
            this.models = models;
        }
    }

    static final class ModelPicker {
        static final String CUSTOM_SENTINEL = "__custom__";

        private final JSONObject payload;
        private final HTMLElement providerSelect;
        private final HTMLElement modelSelect;
        private final HTMLElement customInput;
        private final List<ProviderCatalogEntry> catalogs = new ArrayList<>();
        private boolean multiOrPrefixed = false;
        private String currentProvId = "";
        private String currentModVal = "";
        private int modelSyncGen = 0;

        ModelPicker(HTMLElement grid, JSONObject payload, String idPrefix) {
            this.payload = payload;

            providerSelect = (HTMLElement) DomGlobal.document.createElement("md-outlined-select");
            if (idPrefix != null && !idPrefix.isEmpty()) providerSelect.id = idPrefix + "-provider";
            providerSelect.className = "seat-provider-select";
            providerSelect.setAttribute("label", Labels.t("seats.provider", "프로바이더"));
            providerSelect.setAttribute("aria-label", Labels.t("seats.provider", "프로바이더"));
            Icons.slot(providerSelect, "leading-icon", Icons.DIAGRAM_PROJECT);
            grid.appendChild(providerSelect);

            modelSelect = (HTMLElement) DomGlobal.document.createElement("md-outlined-select");
            if (idPrefix != null && !idPrefix.isEmpty()) modelSelect.id = idPrefix + "-model-select";
            modelSelect.className = "seat-model-select";
            modelSelect.setAttribute("label", Labels.t("seats.s002", "모델"));
            modelSelect.setAttribute("aria-label", Labels.t("seats.s002", "모델"));
            Icons.slot(modelSelect, "leading-icon", Icons.BOLT);
            grid.appendChild(modelSelect);

            String customId = (idPrefix != null && !idPrefix.isEmpty()) ? (idPrefix + "-model") : "";
            customInput = seatTextField(grid, customId, Labels.t("seats.customModelLabel", "모델 식별자 직접 입력"), Labels.t("seats.defaultModel", "기본 모델"), Icons.BOLT);
            customInput.classList.add("seat-custom-model-input");

            SubscriptionBag pickerBag = SubscriptionBag.forCurrentPage();
            BehaviorSubject<String> provider$ = BehaviorSubject.behavior("");
            BehaviorSubject<String> model$ = BehaviorSubject.behavior("");
            pickerBag.add(Observable.fromEvent(providerSelect, "change").subscribe(evt -> provider$.next(fieldValue(providerSelect).trim())));
            pickerBag.add(provider$.skip(1).subscribe(prov -> {
                currentProvId = prov == null ? "" : prov;
                ProviderCatalogEntry picked = findCatalog(currentProvId);
                String firstMod = (picked != null && !picked.models.isEmpty()) ? picked.models.get(0) : "";
                rebuildModels(currentProvId, firstMod, false);
            }));
            pickerBag.add(Observable.fromEvent(modelSelect, "change").subscribe(evt -> model$.next(fieldValue(modelSelect).trim())));
            pickerBag.add(model$.skip(1).subscribe(mod -> {
                modelSyncGen++;
                currentModVal = mod == null ? "" : mod;
                syncCustomVisibility();
                if (CUSTOM_SENTINEL.equals(currentModVal)) {
                    customInput.focus();
                }
            }));
        }

        void bindDelegate(String delegate, String initialModel) {
            catalogs.clear();
            String cleanDel = delegate == null ? "" : delegate.trim();
            JSONObject rtMap = obj(payload, "runtime_providers");
            if (rtMap != null && !cleanDel.isEmpty()) {
                for (JSONValue v : values(rtMap, cleanDel)) {
                    JSONObject row = v.isObject();
                    if (row == null) continue;
                    String pid = str(row, "id").trim();
                    if (pid.isEmpty()) continue;
                    String lbl = str(row, "label").trim();
                    boolean pfx = "true".equals(str(row, "prefix_model"));
                    List<String> mods = new ArrayList<>();
                    for (JSONValue mv : values(row, "models")) {
                        if (mv.isString() != null && !mv.isString().stringValue().trim().isEmpty()) {
                            mods.add(mv.isString().stringValue().trim());
                        }
                    }
                    catalogs.add(new ProviderCatalogEntry(pid, lbl.isEmpty() ? pid : lbl, pfx, mods));
                }
            }
            if (catalogs.isEmpty() && !cleanDel.isEmpty()) {
                RuntimePluginsView.RuntimePluginInfo pluginInfo = RuntimePluginsView.parsePlugin(payload, cleanDel);
                if (pluginInfo != null && !pluginInfo.models.isEmpty()) {
                    catalogs.add(new ProviderCatalogEntry(cleanDel, cleanDel, false, new ArrayList<>(pluginInfo.models)));
                }
            }

            String initTrimmed = initialModel == null ? "" : initialModel.trim();
            if (catalogs.isEmpty()) {
                multiOrPrefixed = false;
                providerSelect.setAttribute("hidden", "");
                modelSelect.setAttribute("hidden", "");
                customInput.removeAttribute("hidden");
                setFieldValue(customInput, initTrimmed);
                if ("magi".equals(cleanDel)) {
                    customInput.setAttribute("placeholder", Labels.t("seats.magiModelPlaceholder", "예: claudecode/opus, codex, antigravity"));
                } else {
                    customInput.setAttribute("placeholder", Labels.t("seats.defaultModel", "기본 모델"));
                }
                return;
            }

            modelSelect.removeAttribute("hidden");
            multiOrPrefixed = catalogs.size() > 1 || catalogs.get(0).prefixModel;
            if (!multiOrPrefixed) {
                providerSelect.setAttribute("hidden", "");
                currentProvId = catalogs.get(0).id;
                boolean inList = initTrimmed.isEmpty() || catalogs.get(0).models.contains(initTrimmed);
                if (!inList) {
                    setFieldValue(customInput, initTrimmed);
                    rebuildModels(currentProvId, "", true);
                } else {
                    setFieldValue(customInput, "");
                    rebuildModels(currentProvId, initTrimmed, false);
                }
                return;
            }

            providerSelect.removeAttribute("hidden");
            String parsedProv = "";
            String parsedMod = "";
            boolean forceCustom = false;
            if (!initTrimmed.isEmpty()) {
                String normalizedDirect = normalizeMagiProviderAlias(cleanDel, initTrimmed);
                if (findCatalog(normalizedDirect) != null) {
                    parsedProv = normalizedDirect;
                    parsedMod = "";
                } else if (initTrimmed.indexOf('/') > 0) {
                    int slash = initTrimmed.indexOf('/');
                    String rawP = normalizeMagiProviderAlias(cleanDel, initTrimmed.substring(0, slash).trim());
                    String rawM = initTrimmed.substring(slash + 1).trim();
                    if (findCatalog(rawP) != null) {
                        parsedProv = rawP;
                        parsedMod = rawM;
                    } else {
                        forceCustom = true;
                    }
                } else if ("magi".equals(cleanDel) && isImplicitClaudeAlias(initTrimmed) && findCatalog("claudecode") != null) {
                    parsedProv = "claudecode";
                    parsedMod = initTrimmed;
                } else {
                    forceCustom = true;
                }
            }

            while (providerSelect.firstChild != null) providerSelect.removeChild(providerSelect.firstChild);
            Icons.slot(providerSelect, "leading-icon", Icons.DIAGRAM_PROJECT);
            currentProvId = forceCustom ? "" : parsedProv;
            appendSeatOption(providerSelect, "", Labels.t("seats.autoProvider", "자동 (런타임 기본값)"), currentProvId.isEmpty());
            for (ProviderCatalogEntry cat : catalogs) {
                appendSeatOption(providerSelect, cat.id, cat.label, cat.id.equals(currentProvId));
            }
            setFieldValue(providerSelect, currentProvId);

            if (forceCustom) {
                setFieldValue(customInput, initTrimmed);
                rebuildModels("", "", true);
            } else {
                setFieldValue(customInput, "");
                rebuildModels(currentProvId, parsedMod, false);
            }
        }

        private void rebuildModels(String provId, String preferredMod, boolean forceCustom) {
            while (modelSelect.firstChild != null) modelSelect.removeChild(modelSelect.firstChild);
            Icons.slot(modelSelect, "leading-icon", Icons.BOLT);
            ProviderCatalogEntry cat = findCatalog(provId);
            String targetVal = forceCustom ? CUSTOM_SENTINEL : (preferredMod == null ? "" : preferredMod.trim());
            appendSeatOption(modelSelect, "", Labels.t("seats.defaultModel", "기본 모델"), targetVal.isEmpty());
            boolean matchedTarget = targetVal.isEmpty() || CUSTOM_SENTINEL.equals(targetVal);
            if (cat != null) {
                for (String m : cat.models) {
                    boolean sel = !forceCustom && m.equals(targetVal);
                    if (sel) matchedTarget = true;
                    appendSeatOption(modelSelect, m, m, sel);
                }
                if (!matchedTarget && !targetVal.isEmpty()) {
                    appendSeatOption(modelSelect, targetVal, targetVal, true);
                    matchedTarget = true;
                }
            } else if (!matchedTarget && !targetVal.isEmpty()) {
                targetVal = CUSTOM_SENTINEL;
                matchedTarget = true;
            }
            appendSeatOption(modelSelect, CUSTOM_SENTINEL, Labels.t("seats.customModel", "직접 입력..."), CUSTOM_SENTINEL.equals(targetVal));
            currentModVal = targetVal;
            setFieldValue(modelSelect, currentModVal);
            final int gen = ++modelSyncGen;
            final String syncVal = currentModVal;
            DomGlobal.requestAnimationFrame(ts -> {
                if (modelSyncGen == gen && syncVal.equals(currentModVal)) {
                    setFieldValue(modelSelect, syncVal);
                }
            });
            syncCustomVisibility();
        }

        private void syncCustomVisibility() {
            if (modelSelect.hasAttribute("hidden") || CUSTOM_SENTINEL.equals(currentModVal)) {
                customInput.removeAttribute("hidden");
            } else {
                customInput.setAttribute("hidden", "");
            }
        }

        String selectedModelValue() {
            if (modelSelect.hasAttribute("hidden") || CUSTOM_SENTINEL.equals(currentModVal)) {
                return fieldValue(customInput).trim();
            }
            String mod = currentModVal == null ? "" : currentModVal.trim();
            if (!multiOrPrefixed) {
                return mod;
            }
            String prov = currentProvId == null ? "" : currentProvId.trim();
            if (prov.isEmpty()) {
                return mod;
            }
            ProviderCatalogEntry cat = findCatalog(prov);
            if (mod.isEmpty()) {
                return prov;
            }
            if (cat != null && cat.prefixModel) {
                return prov + "/" + mod;
            }
            return mod;
        }

        private ProviderCatalogEntry findCatalog(String id) {
            if (id == null || id.isEmpty()) return null;
            for (ProviderCatalogEntry c : catalogs) {
                if (c.id.equals(id)) return c;
            }
            return null;
        }

        static String normalizeMagiProviderAlias(String delegate, String raw) {
            if (!"magi".equals(delegate) || raw == null) return raw == null ? "" : raw;
            String lower = raw.trim().toLowerCase();
            if ("claude".equals(lower)) return "claudecode";
            if ("agy".equals(lower)) return "antigravity";
            if ("ollama".equals(lower)) return "default";
            return lower;
        }

        static boolean isImplicitClaudeAlias(String raw) {
            String lower = raw.toLowerCase();
            return "opus".equals(lower) || "sonnet".equals(lower) || "haiku".equals(lower) || lower.startsWith("claude-");
        }
    }

    static HTMLElement seatTextField(HTMLElement parent, String id, String label, String placeholder, Icons.Icon icon) {
        HTMLElement tf = (HTMLElement) DomGlobal.document.createElement("md-outlined-text-field");
        if (id != null && !id.isEmpty()) tf.id = id;
        tf.setAttribute("label", label);
        tf.setAttribute("aria-label", label);
        tf.setAttribute("placeholder", placeholder == null ? "" : placeholder);
        if (icon != null) Icons.slot(tf, "leading-icon", icon);
        parent.appendChild(tf);
        return tf;
    }

    static int countNonResumeTurns(JSONObject inquiriesMap, String seatId, String sessionId) {
        if (inquiriesMap == null) return 0;
        int count = 0;
        for (JSONValue tv : values(inquiriesMap, seatId)) {
            JSONObject inq = tv.isObject();
            if (inq == null) continue;
            if (str(inq, "inquiry_id").startsWith("resume_") || "case_work".equals(str(inq,"source"))) continue;
            String sId = str(inq, "session_id");
            if (sId.isEmpty()) sId = "default";
            if (sId.equals(sessionId)) count++;
        }
        return count;
    }

    static void appendSeatOption(HTMLElement select, String val, String headline, boolean selected) {
        HTMLElement opt = (HTMLElement) DomGlobal.document.createElement("md-select-option");
        opt.setAttribute("value", val);
        if (selected) {
            opt.setAttribute("selected", "");
            Js.asPropertyMap(opt).set("selected", true);
        }
        add(opt, "div", headline).setAttribute("slot", "headline");
        select.appendChild(opt);
    }


    static void setChipSelected(HTMLElement chip, boolean selected) {
        if (selected) chip.setAttribute("selected", "");
        else chip.removeAttribute("selected");
        Js.asPropertyMap(chip).set("selected", selected);
    }
}
