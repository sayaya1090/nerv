package dev.sayaya.nerv.agents;

import dev.sayaya.nerv.components.Icons;
import dev.sayaya.nerv.components.Labels;
import dev.sayaya.nerv.components.Live;
import dev.sayaya.nerv.components.RxBindings;
import dev.sayaya.nerv.components.SubscriptionBag;
import dev.sayaya.rx.Observable;
import dev.sayaya.rx.subject.BehaviorSubject;
import jsinterop.base.JsPropertyMap;

import com.google.gwt.core.client.EntryPoint;
import com.google.gwt.json.client.JSONArray;
import com.google.gwt.json.client.JSONObject;
import com.google.gwt.json.client.JSONValue;
import dev.sayaya.nerv.bridge.Host;
import elemental2.dom.DomGlobal;
import elemental2.dom.HTMLDetailsElement;
import elemental2.dom.HTMLElement;

import java.util.ArrayList;
import java.util.HashMap;
import java.util.HashSet;
import java.util.LinkedHashSet;
import java.util.List;
import java.util.Map;
import java.util.Set;

import static dev.sayaya.nerv.components.View.*;

public class Agents implements EntryPoint {
    final AgentsGateway gateway;
    static AgentsGateway currentGateway = new HostAgentsGateway();

    public Agents() {
        this(new HostAgentsGateway());
    }

    Agents(AgentsGateway gateway) {
        this.gateway = gateway != null ? gateway : new HostAgentsGateway();
        currentGateway = this.gateway;
    }
    private String statusFilter = "all";
    private String searchQuery = "";
    private final AgentsWorkloadMatrix workloadMatrix = new AgentsWorkloadMatrix(this);
    private final AgentsSchedulerPanel schedulerPanel = new AgentsSchedulerPanel(this);
    private String lastSource = "";
    private String lastDetail = "";
    private String lastScopeKey = "";
    private final Map<String, JSONObject> quotaOverrides = new HashMap<>();
    private final Set<String> refreshingRuntimeIds = new HashSet<>();
    private final Map<String, AgentQuotaView.RefreshError> refreshErrors = new HashMap<>();
    private String handledRoutineQuery = "";

    public void onModuleLoad() { Agents.currentGateway.register("agents", this::render); }

    void rerender() { if (!lastSource.isEmpty()) render(lastSource, lastDetail); }

    private void syncRoutineDeepLink() {
        String search = DomGlobal.window.location.search;
        if (search == null) search = "";
        if (search.equals(handledRoutineQuery)) return;
        handledRoutineQuery = search;
        String seatParam = queryParam(search, "seat");
        String newParam = queryParam(search, "new_routine");
        String editParam = queryParam(search, "edit_routine");
        if (!editParam.isEmpty()) {
            StringBuilder target = new StringBuilder("/work/routines?edit_routine=")
                    .append(com.google.gwt.http.client.URL.encodeQueryString(editParam));
            if (!seatParam.isEmpty()) {
                target.append("&seat=").append(com.google.gwt.http.client.URL.encodeQueryString(seatParam));
            }
            Agents.currentGateway.go(target.toString());
        } else if ("1".equals(newParam) || "true".equalsIgnoreCase(newParam)) {
            StringBuilder target = new StringBuilder("/work/routines?new_routine=1");
            if (!seatParam.isEmpty()) {
                target.append("&seat=").append(com.google.gwt.http.client.URL.encodeQueryString(seatParam));
            }
            Agents.currentGateway.go(target.toString());
        }
    }

    private static String queryParam(String search, String key) {
        if (search == null || search.isEmpty()) return "";
        String q = search.startsWith("?") ? search.substring(1) : search;
        for (String pair : q.split("&")) {
            int eq = pair.indexOf('=');
            if (eq <= 0) continue;
            String k = com.google.gwt.http.client.URL.decodeQueryString(pair.substring(0, eq));
            if (key.equals(k)) {
                return com.google.gwt.http.client.URL.decodeQueryString(pair.substring(eq + 1));
            }
        }
        return "";
    }

    private void render(String source, String detail) {
        Observable<JsPropertyMap<Object>> agentsSlice$ = Live.agentsSlice();
        if (agentsSlice$ != null) {
            SubscriptionBag.forCurrentPage().add(agentsSlice$.skip(1).subscribe(slice -> {
                String key = Live.text(slice, "key");
                if (!key.isEmpty()) {
                    Live.mark("data-seat-workload", key, "updated");
                    Live.mark("data-agent-delegate", key, "updated");
                }
            }));
        }
        boolean sourceChanged = !source.equals(lastSource);
        lastSource = source;
        lastDetail = detail;
        syncRoutineDeepLink();
        JSONObject payload = parse(source);
        String scopeKey = str(payload, "zone") + "|" + str(payload, "workspace_id");
        if (!scopeKey.equals(lastScopeKey)) {
            lastScopeKey = scopeKey;
            quotaOverrides.clear();
            refreshingRuntimeIds.clear();
            refreshErrors.clear();
        } else if (sourceChanged) {
            quotaOverrides.clear();
            refreshErrors.clear();
        }
        JSONObject topo = obj(payload, "cluster_topology");
        if (topo != null) {
            panel("clusterTopology", () -> dev.sayaya.nerv.components.ClusterTopologyBar.render(
                    root(), topo, pid -> Agents.currentGateway.go("/settings"), () -> Agents.currentGateway.go("/inbox")), topo);
        }
        HTMLElement workloads = workloadMatrix.render(payload);

        HTMLElement scheduler = schedulerPanel.render(payload, obj(payload, "scheduler"));

        List<JSONValue> agents = values(payload, "agents");
        if (!agents.isEmpty()) {
            List<JSONValue> activeRuns = values(payload, "active_runs");
            Set<String> delegateZonePairs = new HashSet<>();
            for (JSONValue value : agents) {
                JSONObject row = value.isObject();
                if (row == null) continue;
                delegateZonePairs.add(str(row, "zone") + ":" + str(row, "delegate"));
            }

            String q = searchQuery == null ? "" : searchQuery.trim().toLowerCase();
            List<JSONObject> filteredAgents = new ArrayList<>();
            List<List<JSONObject>> filteredRuns = new ArrayList<>();
            List<Set<String>> filteredCases = new ArrayList<>();
            int[] counts = new int[4];

            for (JSONValue value : agents) {
                JSONObject row = value.isObject();
                if (row == null) continue;
                String delegateName = str(row, "delegate");
                String agentZone = str(row, "zone");
                List<JSONObject> matchedRuns = new ArrayList<>();
                Set<String> liveCaseIds = new LinkedHashSet<>();
                StringBuilder runSearchBuf = new StringBuilder();
                for (JSONValue arv : activeRuns) {
                    JSONObject ar = arv.isObject();
                    if (ar == null || !delegateName.equals(str(ar, "delegate"))) continue;
                    String arZone = str(ar, "zone");
                    boolean zoneMatches = agentZone.isEmpty() || arZone.isEmpty() || agentZone.equals(arZone)
                            || !delegateZonePairs.contains(arZone + ":" + delegateName);
                    if (!zoneMatches) continue;
                    matchedRuns.add(ar);
                    String cid = str(ar, "case_id");
                    if (!cid.isEmpty()) liveCaseIds.add(cid);
                    runSearchBuf.append(' ').append(str(ar, "seat_id")).append(' ').append(seatDisplayName(payload, str(ar, "seat_id"))).append(' ').append(cid);
                }
                if (liveCaseIds.isEmpty() && !str(row, "active_case_id").isEmpty()) {
                    liveCaseIds.add(str(row, "active_case_id"));
                }
                if (!matchesStatusFilter(statusFilter, row, matchedRuns, liveCaseIds)) continue;
                if (!matchesAgentQuery(q, delegateName, str(row, "model"), str(row, "model_family"),
                        str(row, "endpoint"), agentZone, str(row, "active_case_id"), runSearchBuf.toString())) {
                    continue;
                }
                counts[laneIndex(str(row, "state"))]++;
                filteredAgents.add(row);
                filteredRuns.add(matchedRuns);
                filteredCases.add(liveCaseIds);
            }

            int totalAgents = agents.size();
            int shownAgents = filteredAgents.size();
            HTMLElement filterBar = panel("agentFilters", this::renderFilterBar, "v1");
            updateFilterBar(filterBar, shownAgents, totalAgents);

            if (filteredAgents.isEmpty()) {
                panel("filterEmpty", () -> empty(Labels.t("agents.filterEmpty", "선택한 상태 또는 검색어에 해당하는 런타임이 없습니다."), Icons.SERVER), statusFilter, q);
                return;
            }

            String subtitle = shownAgents == totalAgents
                    ? Labels.t("agents.s002", "총 ") + totalAgents + Labels.t("agents.s003", "개 런타임")
                    : Labels.t("agents.filterCount", "{0} / {1}개 표시", String.valueOf(shownAgents), String.valueOf(totalAgents));
            HTMLElement board = panel("board", () -> {
                HTMLElement lanes = kanbanBoard(
                        root(),
                        "RUNTIME FLEET BOARD",
                        Labels.t("agents.s001", "런타임 상태별 가동 보드"),
                        subtitle,
                        "agent-board"
                );
                HTMLElement boardSection = (HTMLElement) lanes.parentElement;
                if (boardSection != null) {
                    HTMLElement collapsedStrip = (HTMLElement) DomGlobal.document.createElement("div");
                    collapsedStrip.className = "agent-board-collapsed-summary";
                    collapsedStrip.setAttribute("role", "status");
                    collapsedStrip.setAttribute("aria-label", Labels.t("agents.collapsedLanesAria", "지연 및 장애 레인 요약"));

                    HTMLElement warnPill = add(collapsedStrip, "span", "");
                    warnPill.className = "agent-collapsed-lane-pill";
                    warnPill.setAttribute("data-collapsed-lane", "warn");
                    warnPill.setAttribute("data-tone", "warn");
                    Icons.inline(warnPill, Icons.TRIANGLE_EXCLAMATION_SOLID);
                    add(warnPill, "span", stripLeadGlyph(Labels.t("agents.s006", "⚠ 속도 제한 및 지연")));
                    add(warnPill, "b", "0").className = "agent-collapsed-lane-count";

                    HTMLElement downPill = add(collapsedStrip, "span", "");
                    downPill.className = "agent-collapsed-lane-pill";
                    downPill.setAttribute("data-collapsed-lane", "down");
                    downPill.setAttribute("data-tone", "error");
                    Icons.inline(downPill, Icons.BAN);
                    add(downPill, "span", stripLeadGlyph(Labels.t("agents.s007", "✕ 쿼터 소진 및 장애")));
                    add(downPill, "b", "0").className = "agent-collapsed-lane-count";

                    boardSection.insertBefore(collapsedStrip, lanes);
                }

                HTMLElement laneHealthy = kanbanLaneWithIcon(lanes, stripLeadGlyph(Labels.t("agents.s004", "● 정상 가동")), "active", Icons.CIRCLE_CHECK_SOLID);
                HTMLElement laneIdle = kanbanLaneWithIcon(lanes, stripLeadGlyph(Labels.t("agents.s005", "- 유휴 대기")), "neutral", Icons.CLOCK);
                HTMLElement laneWarn = kanbanLaneWithIcon(lanes, stripLeadGlyph(Labels.t("agents.s006", "⚠ 속도 제한 및 지연")), "warn", Icons.TRIANGLE_EXCLAMATION_SOLID);
                HTMLElement laneDown = kanbanLaneWithIcon(lanes, stripLeadGlyph(Labels.t("agents.s007", "✕ 쿼터 소진 및 장애")), "error", Icons.BAN);

                lanesByState[0] = laneHealthy;
                lanesByState[1] = laneIdle;
                lanesByState[2] = laneWarn;
                lanesByState[3] = laneDown;
                finishKanban(lanes, counts);
            });
            updateBoardCounts(board, lanesByState, counts, subtitle);
            syncCollapsedFleetLanes(board, lanesByState, counts);

            for (int idx = 0; idx < filteredAgents.size(); idx++) {
                JSONObject row = filteredAgents.get(idx);
                List<JSONObject> matchedRuns = filteredRuns.get(idx);
                Set<String> liveCaseIds = filteredCases.get(idx);
                String delegateName = str(row, "delegate");
                String agentZone = str(row, "zone");
                String runtimeId = str(row, "runtime_id").trim();
                JSONObject effectiveProviderQuota = !runtimeId.isEmpty() && quotaOverrides.containsKey(runtimeId)
                        ? quotaOverrides.get(runtimeId)
                        : obj(row, "provider_quota");
                boolean isRefreshing = !runtimeId.isEmpty() && refreshingRuntimeIds.contains(runtimeId);
                AgentQuotaView.RefreshError refreshError = runtimeId.isEmpty() ? null : refreshErrors.get(runtimeId);

                String key = "agent/" + agentZone + "/" + (!runtimeId.isEmpty() ? runtimeId : delegateName);
                JSONObject budgets = obj(payload, "case_budgets");
                JSONObject shownBudgets = new JSONObject();
                for (String cid : liveCaseIds) {
                    JSONObject budget = obj(budgets, cid);
                    if (budget != null) shownBudgets.put(cid, budget);
                }
                HTMLElement card = panelAt(lanesByState[laneIndex(str(row, "state"))], key,
                        () -> renderAgent(row, delegateName, runtimeId, effectiveProviderQuota, isRefreshing, refreshError, liveCaseIds, shownBudgets),
                        stripVolatileTimestamps(row), stripVolatileTimestamps(effectiveProviderQuota), isRefreshing, refreshError, liveCaseIds, stripVolatileTimestamps(shownBudgets));
                HTMLElement outputs = (HTMLElement) card.querySelector(".runtime-outputs");
                renderRunPanels(outputs, key, payload, row, delegateName, agentZone, matchedRuns);
            }
        } else if (workloads == null && scheduler == null) {
            panel("empty", () -> empty(detail.isEmpty() ? Labels.t("agents.s013", "보고된 런타임 상태가 없습니다.") : Labels.t("agents.s014", "이 구역에서 해당 항목을 찾을 수 없습니다."), Icons.SERVER));
        }
    }


    private void renderFilterBar() {
        HTMLElement bar = add(root(), "section", "");
        bar.id = "agents-filter-bar";
        bar.className = "flow-panel agents-filter-bar";

        SubscriptionBag filterBag = SubscriptionBag.forCurrentPage();
        BehaviorSubject<String> statusFilter$ = BehaviorSubject.behavior(statusFilter);
        filterBag.add(statusFilter$.skip(1).distinctUntilChanged().subscribe(nextStatus -> {
            statusFilter = nextStatus == null || nextStatus.isEmpty() ? "all" : nextStatus;
            if (!lastSource.isEmpty()) render(lastSource, lastDetail);
        }));

        HTMLElement chipsWrap = add(bar, "md-chip-set", "");
        chipsWrap.id = "agents-status-chips";
        chipsWrap.className = "agents-filter-chips";
        String[][] defs = new String[][]{
                {"all", Labels.t("agents.filterAll", "전체")},
                {"running", Labels.t("agents.filterRunning", "실행 중")},
                {"error", Labels.t("agents.filterError", "오류 · 점검 필요")},
                {"idle", Labels.t("agents.filterIdle", "대기")}
        };
        for (String[] def : defs) {
            final String fKey = def[0];
            HTMLElement chip = add(chipsWrap, "md-filter-chip", "");
            chip.id = "agents-filter-" + fKey;
            chip.setAttribute("data-status-filter", fKey);
            chip.setAttribute("label", def[1]);
            boolean selected = fKey.equals(statusFilter);
            jsinterop.base.Js.asPropertyMap(chip).set("selected", selected);
            if (selected) chip.setAttribute("selected", "");
            chip.addEventListener("click", evt -> statusFilter$.next(fKey));
        }

        HTMLElement searchField = add(bar, "md-outlined-text-field", "");
        searchField.id = "agents-search-input";
        searchField.className = "agents-filter-search";
        searchField.setAttribute("type", "search");
        String searchLbl = Labels.t("agents.searchPlaceholder", "컴패니언, 하네스, 모델, 케이스 검색...");
        searchField.setAttribute("label", searchLbl);
        searchField.setAttribute("placeholder", searchLbl);
        Icons.slot(searchField, "leading-icon", Icons.MAGNIFYING_GLASS);
        if (!searchQuery.isEmpty()) setFieldValue(searchField, searchQuery);
        filterBag.add(RxBindings.searchInput(searchField, 140).subscribe(q -> {
            searchQuery = q;
            if (!lastSource.isEmpty()) render(lastSource, lastDetail);
        }));

        HTMLElement countEl = add(bar, "span", "");
        countEl.id = "agents-filter-count";
        countEl.className = "agents-filter-count panel-sub";
    }

    private void updateFilterBar(HTMLElement filterBar, int shown, int total) {
        if (filterBar == null) return;
        elemental2.dom.Element countEl = filterBar.querySelector("#agents-filter-count");
        if (countEl != null) {
            countEl.textContent = Labels.t("agents.filterCount", "{0} / {1}개 표시", String.valueOf(shown), String.valueOf(total));
        }
        elemental2.dom.NodeList<elemental2.dom.Element> chips = filterBar.querySelectorAll("#agents-status-chips md-filter-chip");
        for (int i = 0; i < chips.length; i++) {
            elemental2.dom.Element chip = chips.getAt(i);
            String key = chip.getAttribute("data-status-filter");
            boolean sel = statusFilter.equals(key);
            jsinterop.base.Js.asPropertyMap(chip).set("selected", sel);
            if (sel) chip.setAttribute("selected", "");
            else chip.removeAttribute("selected");
        }
        elemental2.dom.Element searchEl = filterBar.querySelector("#agents-search-input");
        if (searchEl instanceof HTMLElement) {
            HTMLElement searchField = (HTMLElement) searchEl;
            if (!RxBindings.isFocused(searchField) && !searchQuery.equals(fieldValue(searchField))) {
                setFieldValue(searchField, searchQuery);
            }
        }
    }

    private boolean matchesStatusFilter(String filter, JSONObject row, List<JSONObject> matchedRuns, Set<String> liveCaseIds) {
        if ("all".equals(filter) || filter == null || filter.isEmpty()) return true;
        int lane = laneIndex(str(row, "state"));
        boolean hasActiveWork = !matchedRuns.isEmpty() || !liveCaseIds.isEmpty();
        boolean hasError = lane >= 2 || !str(row, "last_error").isEmpty();
        if ("running".equals(filter)) {
            return hasActiveWork || (lane == 0 && !hasError);
        }
        if ("error".equals(filter)) {
            return hasError;
        }
        if ("idle".equals(filter)) {
            return !hasActiveWork && !hasError && lane <= 1;
        }
        return true;
    }

    private static boolean matchesAgentQuery(String q, String... fields) {
        if (q == null || q.isEmpty()) return true;
        for (String f : fields) {
            if (f != null && f.toLowerCase().contains(q)) return true;
        }
        return false;
    }

    private final HTMLElement[] lanesByState = new HTMLElement[4];

    private static void syncCollapsedFleetLanes(HTMLElement board, HTMLElement[] lanes, int[] counts) {
        if (board == null || lanes == null || counts == null || lanes.length < 4 || counts.length < 4) return;
        boolean collapseWarn = counts[2] == 0;
        boolean collapseDown = counts[3] == 0;
        int visibleLanes = 2 + (collapseWarn ? 0 : 1) + (collapseDown ? 0 : 1);

        elemental2.dom.Element boardSection = board.classList.contains("agent-board") ? board : board.querySelector(".agent-board");
        if (boardSection != null) {
            boardSection.setAttribute("data-visible-lanes", String.valueOf(visibleLanes));
        }

        boolean[] collapsed = new boolean[]{false, false, collapseWarn, collapseDown};
        elemental2.dom.NodeList<elemental2.dom.Element> carouselPills = board.querySelectorAll(".carousel-pill");
        elemental2.dom.NodeList<elemental2.dom.Element> carouselDots = board.querySelectorAll(".carousel-dot");
        boolean activePillCollapsed = false;

        for (int i = 0; i < 4; i++) {
            elemental2.dom.Element laneWrapper = lanes[i] != null ? lanes[i].parentElement : null;
            if (laneWrapper != null) {
                if (collapsed[i]) {
                    laneWrapper.setAttribute("data-lane-collapsed", "true");
                    laneWrapper.setAttribute("hidden", "");
                } else {
                    laneWrapper.removeAttribute("data-lane-collapsed");
                    laneWrapper.removeAttribute("hidden");
                }
            }
            if (i < carouselPills.getLength()) {
                elemental2.dom.Element pill = carouselPills.getAt(i);
                if (collapsed[i]) {
                    if ("true".equals(pill.getAttribute("aria-selected"))) {
                        activePillCollapsed = true;
                    }
                    pill.setAttribute("data-lane-collapsed", "true");
                    pill.setAttribute("hidden", "");
                } else {
                    pill.removeAttribute("data-lane-collapsed");
                    pill.removeAttribute("hidden");
                }
            }
            if (i < carouselDots.getLength()) {
                elemental2.dom.Element dot = carouselDots.getAt(i);
                if (collapsed[i]) {
                    dot.setAttribute("data-lane-collapsed", "true");
                    dot.setAttribute("hidden", "");
                } else {
                    dot.removeAttribute("data-lane-collapsed");
                    dot.removeAttribute("hidden");
                }
            }
        }

        if (activePillCollapsed && carouselPills.getLength() > 0 && carouselPills.getAt(0) instanceof HTMLElement) {
            ((HTMLElement) carouselPills.getAt(0)).click();
        }
        elemental2.dom.Element carouselStatus = board.querySelector(".carousel-status");
        if (carouselStatus != null && carouselStatus.textContent != null) {
            int slash = carouselStatus.textContent.indexOf('/');
            String cur = slash > 0 ? carouselStatus.textContent.substring(0, slash).trim() : "1";
            carouselStatus.textContent = cur + " / " + visibleLanes;
        }

        elemental2.dom.Element summary = board.querySelector(".agent-board-collapsed-summary");
        if (summary != null) {
            boolean anyCollapsed = collapseWarn || collapseDown;
            if (anyCollapsed) {
                summary.removeAttribute("hidden");
            } else {
                summary.setAttribute("hidden", "");
            }
            elemental2.dom.Element warnPill = summary.querySelector("[data-collapsed-lane=\"warn\"]");
            if (warnPill != null) {
                if (collapseWarn) warnPill.removeAttribute("hidden");
                else warnPill.setAttribute("hidden", "");
            }
            elemental2.dom.Element downPill = summary.querySelector("[data-collapsed-lane=\"down\"]");
            if (downPill != null) {
                if (collapseDown) downPill.removeAttribute("hidden");
                else downPill.setAttribute("hidden", "");
            }
        }
    }
    private int laneIndex(String state) {
        switch (state) {
            case "healthy": return 0;
            case "rate_limited": case "degraded": return 2;
            case "quota_exhausted": case "auth_expired": case "unreachable": return 3;
            default: return 1;
        }
    }

    private void requestQuotaRefresh(String runtimeId) {
        if (runtimeId == null || runtimeId.isEmpty() || refreshingRuntimeIds.contains(runtimeId)) return;
        final String reqScope = lastScopeKey;
        refreshingRuntimeIds.add(runtimeId);
        refreshErrors.remove(runtimeId);
        rerender();
        Agents.currentGateway.refreshAgentQuota(runtimeId, json -> {
            if (!reqScope.equals(lastScopeKey)) {
                return;
            }
            refreshingRuntimeIds.remove(runtimeId);
            JSONObject resp = null;
            try {
                resp = parse(json);
            } catch (Exception ignored) { /* handled below */ }
            if (resp != null && bool(resp, "ignored")) {
                rerender();
                return;
            }
            if (resp != null && bool(resp, "ok") && obj(resp, "provider_quota") != null) {
                quotaOverrides.put(runtimeId, obj(resp, "provider_quota"));
                refreshErrors.remove(runtimeId);
            } else {
                int code = resp != null ? (int) num(resp, "http_status") : 0;
                double retrySec = resp != null ? num(resp, "retry_after_seconds") : 0;
                double retryUntil = retrySec > 0 ? elemental2.core.JsDate.now() + (retrySec * 1000.0) : 0;
                refreshErrors.put(runtimeId, new AgentQuotaView.RefreshError(code, retryUntil));
            }
            rerender();
        });
    }

    private void renderAgent(
            JSONObject row,
            String delegateName,
            String runtimeId,
            JSONObject providerQuota,
            boolean isRefreshing,
            AgentQuotaView.RefreshError refreshError,
            Set<String> liveCaseIds,
            JSONObject budgets
    ) {
        String st = str(row, "state");
        String tone = new String[]{"active", "neutral", "warn", "error"}[laneIndex(st)];
        String mf = str(row, "model_family");
        String ep = str(row, "endpoint");
        boolean isA2A = "a2a".equalsIgnoreCase(mf) || ep.startsWith("http://") || ep.startsWith("https://");
        HTMLElement c = cardIn(root(), isA2A ? "A2A · " + mf : mf, delegateName, st, tone);
        c.classList.add("kcard");
        c.setAttribute("data-agent-delegate", delegateName);
        if (!runtimeId.isEmpty()) c.setAttribute("data-runtime-id", runtimeId);
        String activeCaseDisplay = liveCaseIds.isEmpty()
                ? str(row, "active_case_id")
                : String.join(", ", liveCaseIds);
        field(c, Labels.t("agents.s008", "모델"), str(row, "model"));
        field(c, Labels.t("agents.s010", "작업 중인 케이스"), activeCaseDisplay);
        AgentQuotaView.renderSummary(c, delegateName, runtimeId, providerQuota, isRefreshing, refreshError,
                () -> requestQuotaRefresh(runtimeId));
        field(c, Labels.t("agents.s011", "최근 오류"), str(row, "last_error"));
        field(c, Labels.t("agents.s012", "복구 안내"), str(row, "recovery_hint"));

        HTMLDetailsElement metaDetails = (HTMLDetailsElement) DomGlobal.document.createElement("details");
        metaDetails.className = "card-meta-details";
        add(metaDetails, "summary", Labels.t("agents.metaDetails", "상세 진단 · 쿼터 정보"));
        HTMLElement metaBody = add(metaDetails, "div", "");
        metaBody.className = "card-meta-details-body";
        if (providerQuota != null) {
            AgentQuotaView.renderProviderDetails(metaBody, providerQuota);
        }
        HTMLElement internalSection = add(metaBody, "div", "");
        internalSection.className = "agent-quota-detail-section";
        internalSection.setAttribute("data-quota-detail-kind", "internal");
        if (providerQuota != null) {
            add(internalSection, "h4", Labels.t("agents.internalBudgetHeading", "내부 비용 · 토큰 예산")).className = "agent-quota-detail-heading";
        }
        if (isA2A) {
            field(internalSection, Labels.t("agents.protocol", "통신 프로토콜"), "A2A (JSON-RPC / SSE)");
        }
        field(internalSection, Labels.t("agents.s009", "엔드포인트"), str(row, "endpoint"));
        JSONObject quota = obj(row, "quota");
        String unknown = Labels.t("agents.quotaUnknown", "미보고");
        String remaining = str(quota, "remaining_pct");
        field(internalSection, Labels.t("agents.quota", "보고된 잔여 쿼터"), remaining.isEmpty() || num(quota,"remaining_pct") < 0 ? unknown : remaining + "%");
        field(internalSection, Labels.t("agents.costLimit","런타임 비용 한도"), num(quota,"limit_usd") > 0 ? "$" + str(quota,"limit_usd") : unknown);
        if (num(quota,"used_usd") > 0) field(internalSection,Labels.t("agents.spent","보고된 사용 금액"), "$" + str(quota,"used_usd"));
        if (num(quota,"limit_tokens") > 0) field(internalSection,Labels.t("agents.tokenLimit","토큰 한도"), str(quota,"limit_tokens"));
        if (num(quota,"used_tokens") > 0) field(internalSection,Labels.t("agents.tokenUsage","사용 토큰"), str(quota,"used_tokens"));
        if (!str(quota,"reset_at").isEmpty()) field(internalSection, Labels.t("agents.reset","쿼터 갱신 시각"),str(quota,"reset_at"));
        if (!str(row,"updated_at").isEmpty()) field(internalSection,Labels.t("agents.asOf","최근 상태 보고"),str(row,"updated_at"));
        for (String cid : liveCaseIds) {
            JSONObject budget = obj(budgets, cid);
            if (budget != null) field(internalSection,cid+" "+Labels.t("agents.caseBudget","케이스 지출 / 예산"),"$"+str(budget,"spent")+" / $"+str(budget,"limit"));
        }
        c.appendChild(metaDetails);

        add(c, "div", "").className = "runtime-outputs";
    }

    private void renderRunPanels(HTMLElement parent, String key, JSONObject payload, JSONObject row,
                                 String delegate, String zone, List<JSONObject> runs) {
        boolean canOperate = Agents.currentGateway.canManage() || bool(payload, "can_operate_workspace_agents");
        JSONObject recent = obj(payload, "recent_outputs");
        if (runs.size() <= 1) {
            JSONObject run = runs.isEmpty() ? null : runs.get(0);
            panelAt(parent, key + "/output", () -> renderAgentRecentOutput(root(), payload, delegate, zone, run, recent, false),
                    stripVolatileTimestamps(run), stripVolatileTimestamps(payload.get("seats")),
                    stripVolatileTimestamps(obj(recent, zone + ":" + delegate)), stripVolatileTimestamps(obj(recent, delegate)));
            String runCase = str(run, "case_id");
            String caseId = runCase.isEmpty() ? str(row, "active_case_id") : runCase;
            if (canOperate && !caseId.isEmpty()) panelAt(parent, key + "/actions",
                    () -> appendCaseActionFooter(root(), caseId, false), caseId);
        } else {
            for (int i = 0; i < runs.size(); i++) {
                JSONObject run = runs.get(i);
                String runId = str(run, "run_id");
                panelAt(parent, key + "/run/" + (runId.isEmpty() ? i : runId),
                        () -> renderAgentRecentOutput(root(), payload, delegate, zone, run, null, canOperate),
                        stripVolatileTimestamps(run), seatDisplayName(payload, str(run, "seat_id")));
            }
        }
    }


    private static void appendCaseActionFooter(HTMLElement parent, String targetCaseId, boolean inlineRunScoped) {
        HTMLElement foot = add(parent, "footer", "");
        if (inlineRunScoped) foot.className = "agent-run-actions";
        String suffix = inlineRunScoped ? " (" + targetCaseId + ")" : "";
        HTMLElement steerBtn = actionWithIcon(foot, Labels.t("agents.s027", "추가 지시 보내기") + suffix,
                () -> Agents.currentGateway.openCaseSteer(targetCaseId), false, Icons.COMPASS_DRAFTING, false);
        steerBtn.classList.add("agent-steer-btn");
        steerBtn.setAttribute("data-case-id", targetCaseId);
        HTMLElement haltBtn = actionWithIcon(foot, Labels.t("agents.s028", "실행 중단") + suffix,
                () -> Agents.currentGateway.steerCase(targetCaseId, "{\"action\":\"interrupt\"}", r -> {}), false, Icons.BAN, false);
        haltBtn.classList.add("agent-interrupt-btn");
        haltBtn.setAttribute("data-case-id", targetCaseId);
    }

    private void renderAgentRecentOutput(HTMLElement cardEl, JSONObject payload, String delegateName, String zone, JSONObject liveRun, JSONObject recentMap, boolean inlineRunActions) {
        String text = "";
        String reqSum = "";
        String reqFull = "";
        String metaLabel = "";
        String taskInfo = "";
        String runCaseId = "";
        String runId = "";
        boolean isLive = false;
        if (liveRun != null) {
            runCaseId = str(liveRun, "case_id");
            runId = str(liveRun, "run_id");
            text = str(liveRun, "latest_output");
            if (text.isEmpty()) text = str(liveRun, "output_headline");
            reqSum = str(liveRun, "request_summary");
            reqFull = str(liveRun, "request_prompt");
            String taskPart = str(liveRun, "task_id");
            String seatPart = seatDisplayName(payload, str(liveRun, "seat_id"));
            if (!text.isEmpty() || !reqSum.isEmpty() || inlineRunActions) {
                metaLabel = runCaseId + (taskPart.isEmpty() ? "" : " / " + taskPart) + " / " + seatPart;
                taskInfo = (!taskPart.isEmpty() ? taskPart : runCaseId) + (seatPart.isEmpty() ? "" : " (" + seatPart + ")");
                isLive = true;
            }
        }
        if (text.isEmpty() && reqSum.isEmpty() && !inlineRunActions && recentMap != null) {
            JSONObject rec = obj(recentMap, zone + ":" + delegateName);
            if (rec == null) rec = obj(recentMap, delegateName);
            if (rec != null) {
                runCaseId = str(rec, "case_id");
                runId = str(rec, "run_id");
                text = str(rec, "excerpt");
                if (text.isEmpty()) text = str(rec, "headline");
                reqSum = str(rec, "request_summary");
                reqFull = str(rec, "request_prompt");
                String taskPart = str(rec, "task_id");
                String seatPart = seatDisplayName(payload, str(rec, "seat_id"));
                metaLabel = runCaseId + " / " + seatPart;
                taskInfo = (!taskPart.isEmpty() ? taskPart : runCaseId) + (seatPart.isEmpty() ? "" : " (" + seatPart + ")");
            }
        }
        if (text.isEmpty() && reqSum.isEmpty() && !inlineRunActions) return;

        HTMLElement box = add(cardEl, "div", "");
        box.className = "agent-recent-output";
        if (!runCaseId.isEmpty()) box.setAttribute("data-case-id", runCaseId);
        if (!runId.isEmpty()) box.setAttribute("data-run-id", runId);
        HTMLElement head = add(box, "div", "");
        head.className = "agent-output-meta";
        add(head, "strong", Labels.t("agents.s029", "실행 상세 (받은 요청 / 현재 작업 / 최근 출력)") + (metaLabel.isEmpty() ? "" : " (" + metaLabel + ")"));
        if (isLive) {
            add(head, "small", Labels.t("agents.s031", "실시간 출력 중")).setAttribute("data-tone", "active");
        }
        if (!taskInfo.isEmpty()) {
            HTMLElement taskBox = add(box, "div", "");
            taskBox.className = "agent-request-block agent-task-block";
            add(taskBox, "span", Labels.t("agents.s035", "현재 작업") + ":").className = "agent-io-kicker";
            add(taskBox, "span", taskInfo).className = "agent-request-summary";
        }
        if (!reqSum.isEmpty()) {
            HTMLElement reqBox = add(box, "div", "");
            reqBox.className = "agent-request-block";
            add(reqBox, "span", Labels.t("agents.s032", "받은 요청") + ":").className = "agent-io-kicker";
            add(reqBox, "span", reqSum).className = "agent-request-summary";
            if (!reqFull.isEmpty() && reqFull.length() > reqSum.length() + 12) {
                HTMLDetailsElement reqExp = (HTMLDetailsElement) DomGlobal.document.createElement("details");
                reqExp.className = "agent-output-expand agent-request-expand";
                add(reqExp, "summary", Labels.t("agents.s033", "전달된 요청 전문 펼치기"));
                HTMLElement reqFullBox = add(reqExp, "div", "");
                reqFullBox.className = "agent-output-full";
                renderMarkdown(reqFullBox, reqFull);
                reqBox.appendChild(reqExp);
            }
        }
        if (!text.isEmpty()) {
            add(box, "span", Labels.t("agents.s034", "최근 출력") + ":").className = "agent-io-kicker agent-response-label";
            String tail = tailLines(text, 3);
            HTMLElement tailBox = add(box, "div", "");
            tailBox.className = "agent-output-tail";
            renderMarkdown(tailBox, tail);
            if (text.length() > tail.length() + 12) {
                HTMLDetailsElement exp = (HTMLDetailsElement) DomGlobal.document.createElement("details");
                exp.className = "agent-output-expand";
                add(exp, "summary", Labels.t("agents.s030", "최근 출력 전문 펼치기"));
                HTMLElement fullBox = add(exp, "div", "");
                fullBox.className = "agent-output-full";
                renderMarkdown(fullBox, text);
                box.appendChild(exp);
            }
        }
        if (inlineRunActions && !runCaseId.isEmpty()) {
            appendCaseActionFooter(box, runCaseId, true);
        }
    }

    private static String tailLines(String text, int maxLines) {
        String trimmed = text == null ? "" : text.trim();
        if (trimmed.isEmpty()) return "";
        String[] parts = trimmed.split("\\r?\\n");
        List<String> lines = new ArrayList<>();
        for (String p : parts) {
            if (!p.trim().isEmpty()) lines.add(p);
        }
        if (lines.isEmpty()) return trimmed;
        int start = Math.max(0, lines.size() - maxLines);
        StringBuilder sb = new StringBuilder();
        for (int i = start; i < lines.size(); i++) {
            if (sb.length() > 0) sb.append('\n');
            sb.append(lines.get(i));
        }
        return sb.toString();
    }

    private static String stripLeadGlyph(String s) {
        if (s == null || s.length() < 2) return s == null ? "" : s;
        char c0 = s.charAt(0);
        return (c0 == '●' || c0 == '-' || c0 == '⚠' || c0 == '✕') && s.charAt(1) == ' ' ? s.substring(2) : s;
    }
}
