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
import dev.sayaya.nerv.components.SquadMatrix;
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
    private String statusFilter = "all";
    private String searchQuery = "";
    private String workloadRange = "7d";
    private final Set<String> expandedWorkloadDecks = new LinkedHashSet<>();
    private final Set<String> animatingExpandDecks = new LinkedHashSet<>();
    private final Set<String> animatingRestackDecks = new LinkedHashSet<>();
    private final Map<String, String> lastCellSignatures = new HashMap<>();
    private final Map<String, JSONObject> lastCellTopItem = new HashMap<>();
    private String lastSource = "";
    private String lastDetail = "";
    private boolean routineEditorOpen = false;
    private boolean pendingRoutineScroll = false;
    private String editingRoutineId = "";
    private String prefillRoutineSeatId = "";
    private String handledRoutineQuery = "";

    public void onModuleLoad() { Host.register("agents", this::render); }

    private void syncRoutineDeepLink() {
        String search = DomGlobal.window.location.search;
        if (search == null) search = "";
        if (search.equals(handledRoutineQuery)) return;
        handledRoutineQuery = search;
        String seatParam = queryParam(search, "seat");
        String newParam = queryParam(search, "new_routine");
        String editParam = queryParam(search, "edit_routine");
        if (!editParam.isEmpty()) {
            routineEditorOpen = true;
            pendingRoutineScroll = true;
            editingRoutineId = editParam;
            prefillRoutineSeatId = seatParam;
        } else if ("1".equals(newParam) || "true".equalsIgnoreCase(newParam)) {
            routineEditorOpen = true;
            pendingRoutineScroll = true;
            editingRoutineId = "";
            prefillRoutineSeatId = seatParam;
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
        lastSource = source;
        lastDetail = detail;
        syncRoutineDeepLink();
        JSONObject payload = parse(source);
        JSONObject topo = obj(payload, "cluster_topology");
        if (topo != null) {
            panel("clusterTopology", () -> dev.sayaya.nerv.components.ClusterTopologyBar.render(
                    root(), topo, pid -> Host.go("/settings"), () -> Host.go("/inbox")), topo);
        }
        HTMLElement workloads = renderCompanionWorkloadsPanel(payload);
        JSONObject matrix = obj(payload, "squad_matrix");
        HTMLElement squads = panel("squads", () -> SquadMatrix.render(root(), matrix), matrix);

        HTMLElement scheduler = renderSchedulerPanels(payload, obj(payload, "scheduler"));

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
                    runSearchBuf.append(' ').append(str(ar, "seat_id")).append(' ').append(cid);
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
            panel("agentFilters", () -> renderFilterBar(shownAgents, totalAgents), statusFilter, shownAgents, totalAgents);

            if (filteredAgents.isEmpty()) {
                panel("filterEmpty", () -> empty(Labels.t("agents.filterEmpty", "선택한 상태 또는 검색어에 해당하는 런타임이 없습니다.")), statusFilter, q);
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

            for (int idx = 0; idx < filteredAgents.size(); idx++) {
                JSONObject row = filteredAgents.get(idx);
                List<JSONObject> matchedRuns = filteredRuns.get(idx);
                Set<String> liveCaseIds = filteredCases.get(idx);
                String delegateName = str(row, "delegate");
                String agentZone = str(row, "zone");

                String key = "agent/" + agentZone + "/" + delegateName;
                JSONObject budgets = obj(payload, "case_budgets");
                JSONObject shownBudgets = new JSONObject();
                for (String cid : liveCaseIds) {
                    JSONObject budget = obj(budgets, cid);
                    if (budget != null) shownBudgets.put(cid, budget);
                }
                HTMLElement card = panelAt(lanesByState[laneIndex(str(row, "state"))], key,
                        () -> renderAgent(row, delegateName, liveCaseIds, shownBudgets), row, liveCaseIds, shownBudgets);
                HTMLElement outputs = (HTMLElement) card.querySelector(".runtime-outputs");
                renderRunPanels(outputs, key, payload, row, delegateName, agentZone, matchedRuns);
            }
        } else if (workloads == null && squads == null && scheduler == null) {
            panel("empty", () -> empty(detail.isEmpty() ? Labels.t("agents.s013", "보고된 런타임 상태가 없습니다.") : Labels.t("agents.s014", "이 구역에서 해당 항목을 찾을 수 없습니다.")));
        }
    }

    private HTMLElement renderCompanionWorkloadsPanel(JSONObject payload) {
        List<JSONValue> items = values(payload, "companion_workloads");
        if (items.isEmpty()) return null;
        return panel("workloads", () -> {
            HTMLElement sec = add(root(), "section", "");
            sec.id = "companion-workloads-panel";
            sec.className = "squad-matrix companion-workloads-panel workload-matrix";

            HTMLElement head = add(sec, "header", "");
            head.className = "panel-head workload-panel-head";
            HTMLElement titles = add(head, "div", "");
            add(titles, "p", "COMPANION WORKLOADS").className = "eyebrow";
            add(titles, "h3", Labels.t("agents.workloadTitle", "컴패니언 업무 현황"));
            add(titles, "span", Labels.t("agents.workloadSubtitle", "각 컴패니언의 최근 활동량, 수행 중·완료 작업 및 예정된 케이스·루틴을 한눈에 확인합니다.")).className = "panel-sub";

            HTMLElement rangeGroup = add(head, "div", "");
            rangeGroup.className = "workload-range-toggle";
            rangeGroup.setAttribute("role", "group");
            rangeGroup.setAttribute("aria-label", Labels.t("agents.workloadRangeAria", "집계 기간 선택"));
            String[][] ranges = new String[][]{
                    {"24h", Labels.t("agents.workloadRange24h", "최근 24시간")},
                    {"7d", Labels.t("agents.workloadRange7d", "최근 7일")}
            };
            for (String[] rg : ranges) {
                final String rKey = rg[0];
                HTMLElement btn = add(rangeGroup, "button", rg[1]);
                btn.setAttribute("type", "button");
                btn.className = "workload-range-btn" + (rKey.equals(workloadRange) ? " is-active" : "");
                btn.setAttribute("data-workload-range", rKey);
                btn.setAttribute("aria-pressed", rKey.equals(workloadRange) ? "true" : "false");
                btn.addEventListener("click", evt -> {
                    if (rKey.equals(workloadRange)) return;
                    workloadRange = rKey;
                    if (!lastSource.isEmpty()) render(lastSource, lastDetail);
                });
            }

            List<JSONObject> wlRows = new ArrayList<>();
            int totalQueued = 0;
            int totalRunning = 0;
            int totalDone = 0;
            for (JSONValue iv : items) {
                JSONObject wl = iv == null ? null : iv.isObject();
                if (wl == null) continue;
                wlRows.add(wl);
                totalQueued += Math.max(values(wl, "upcoming_work").size(), (int) num(wl, "upcoming_total"));
                totalRunning += values(wl, "current_work").size();
                totalDone += Math.max(values(wl, "recent_work").size(), (int) num(wl, "recent_total"));
            }

            HTMLElement scroll = add(sec, "div", "");
            scroll.id = "companion-workloads-grid";
            scroll.className = "matrix-scroll workload-matrix-scroll";

            HTMLElement table = add(scroll, "table", "");
            table.className = "matrix-table workload-matrix-table";
            table.setAttribute("aria-label", Labels.t("agents.workloadTitle", "컴패니언 업무 현황"));

            HTMLElement thead = add(table, "thead", "");
            HTMLElement headRow = add(thead, "tr", "");
            HTMLElement corner = add(headRow, "th", "");
            corner.className = "matrix-corner workload-matrix-corner";
            corner.setAttribute("scope", "col");
            add(corner, "span", Labels.t("agents.workloadMatrixCorner", "컴패니언 ╲ 상태"));

            appendWorkloadColHeader(headRow, "queued", Labels.t("agents.workloadColQueued", "대기"), "warn", totalQueued);
            appendWorkloadColHeader(headRow, "running", Labels.t("agents.workloadColRunning", "진행 중"), "active", totalRunning);
            appendWorkloadColHeader(headRow, "done", Labels.t("agents.workloadColDone", "완료"), "done", totalDone);

            HTMLElement tbody = add(table, "tbody", "");
            boolean is24h = "24h".equals(workloadRange);
            for (JSONObject wl : wlRows) {
                renderWorkloadMatrixRow(tbody, wl, is24h);
            }
        }, payload.get("companion_workloads"), workloadRange);
    }

    private void appendWorkloadColHeader(HTMLElement headRow, String colKey, String label, String tone, int count) {
        HTMLElement th = add(headRow, "th", "");
        th.className = "workload-col-head";
        th.setAttribute("scope", "col");
        th.setAttribute("data-workload-col", colKey);
        HTMLElement wrap = add(th, "div", "");
        wrap.className = "workload-col-head-inner";
        add(wrap, "span", label).className = "workload-col-title";
        HTMLElement badge = add(wrap, "span", String.valueOf(count));
        badge.className = "workload-col-count";
        badge.setAttribute("data-tone", tone);
    }

    private void renderWorkloadMatrixRow(HTMLElement tbody, JSONObject wl, boolean is24h) {
        String seatId = str(wl, "seat_id");
        String delegateName = str(wl, "delegate");
        String modelName = str(wl, "model");
        String status = str(wl, "status");
        int casesCount = (int) num(wl, is24h ? "cases_count_24h" : "cases_count_7d");
        int routinesCount = (int) num(wl, is24h ? "routines_count_24h" : "routines_count_7d");
        int activeMinutes = (int) num(wl, is24h ? "active_minutes_24h" : "active_minutes_7d");

        String statusTone = "running".equals(status) ? "active" : ("scheduled".equals(status) ? "done" : "neutral");
        String statusText = "running".equals(status)
                ? Labels.t("agents.workloadStatusRunning", "실행 중")
                : ("scheduled".equals(status)
                        ? Labels.t("agents.workloadStatusScheduled", "예약 있음")
                        : Labels.t("agents.workloadStatusIdle", "유휴"));

        HTMLElement tr = add(tbody, "tr", "");
        tr.className = "workload-matrix-row";
        tr.setAttribute("data-seat-workload", seatId);
        tr.setAttribute("data-workload-status", status);

        HTMLElement rowHead = add(tr, "th", "");
        rowHead.className = "squad-row-head workload-row-head";
        rowHead.setAttribute("scope", "row");

        HTMLElement top = add(rowHead, "div", "");
        top.className = "workload-row-top";
        HTMLElement seatCode = add(top, "button", "");
        seatCode.setAttribute("type", "button");
        seatCode.className = "workload-row-name is-link";
        seatCode.setAttribute("data-seat-link", seatId);
        seatCode.setAttribute("title", Labels.t("agents.openCompanionDetail", "컴패니언 설정 및 기억 보기"));
        Icons.inline(seatCode, Icons.USERS);
        seatCode.appendChild(DomGlobal.document.createTextNode(" " + seatId));
        seatCode.addEventListener("click", evt -> {
            evt.stopPropagation();
            Host.go("/companions/" + com.google.gwt.http.client.URL.encodePathSegment(seatId) + "?tab=activity");
        });
        HTMLElement stBadge = add(top, "small", statusText);
        stBadge.className = "workload-status-badge";
        stBadge.setAttribute("data-tone", statusTone);

        String metaText = delegateName + (modelName.isEmpty() ? "" : (" · " + modelName));
        if (!metaText.isEmpty()) {
            add(rowHead, "div", metaText).className = "workload-card-meta";
        }
        String summaryLine = Labels.t("agents.workloadMetricsSummary", "케이스 {0}건 · 루틴 {1}건",
                String.valueOf(casesCount), String.valueOf(routinesCount));
        if (activeMinutes > 0) {
            summaryLine += " · " + Labels.t("agents.workloadMinutes", "누적 {0}분", String.valueOf(activeMinutes));
        }
        add(rowHead, "div", summaryLine).className = "workload-metrics-text";

        int totalCount = casesCount + routinesCount;
        HTMLElement bar = add(rowHead, "div", "");
        bar.className = "workload-bar";
        bar.setAttribute("aria-hidden", "true");
        if (totalCount > 0) {
            int casePct = (int) Math.round((casesCount * 100.0) / totalCount);
            int routinePct = 100 - casePct;
            if (casePct > 0) {
                HTMLElement segC = add(bar, "span", "");
                segC.className = "workload-bar-cases";
                segC.style.setProperty("width", casePct + "%");
            }
            if (routinePct > 0) {
                HTMLElement segR = add(bar, "span", "");
                segR.className = "workload-bar-routines";
                segR.style.setProperty("width", routinePct + "%");
            }
        }

        List<JSONObject> upcomingItems = toJsonObjects(values(wl, "upcoming_work"));
        List<JSONObject> currentItems = toJsonObjects(values(wl, "current_work"));
        List<JSONObject> recentItems = toJsonObjects(values(wl, "recent_work"));
        int upcomingTotal = Math.max(upcomingItems.size(), (int) num(wl, "upcoming_total"));
        int recentTotal = Math.max(recentItems.size(), (int) num(wl, "recent_total"));
        renderWorkloadMatrixCell(tr, seatId, "queued", upcomingItems, upcomingTotal);
        renderWorkloadMatrixCell(tr, seatId, "running", currentItems, currentItems.size());
        renderWorkloadMatrixCell(tr, seatId, "done", recentItems, recentTotal);
    }

    private static List<JSONObject> toJsonObjects(List<JSONValue> vals) {
        List<JSONObject> out = new ArrayList<>();
        for (JSONValue v : vals) {
            if (v != null && v.isObject() != null) out.add(v.isObject());
        }
        return out;
    }

    private static boolean prefersReducedMotion() {
        try {
            Object mq = DomGlobal.window.matchMedia("(prefers-reduced-motion: reduce)");
            return mq != null && Boolean.TRUE.equals(jsinterop.base.Js.asPropertyMap(mq).get("matches"));
        } catch (Throwable ignored) {
            return false;
        }
    }

    private static String workloadCellSignature(List<JSONObject> cellItems) {
        if (cellItems == null || cellItems.isEmpty()) return "";
        StringBuilder sb = new StringBuilder();
        for (int i = 0; i < cellItems.size(); i++) {
            JSONObject it = cellItems.get(i);
            if (i > 0) sb.append(',');
            sb.append(str(it, "kind")).append(':').append(str(it, "id"));
        }
        return sb.toString();
    }

    private void renderWorkloadMatrixCell(HTMLElement tr, String seatId, String colKey, List<JSONObject> cellItems, int totalCount) {
        HTMLElement td = add(tr, "td", "");
        td.className = "workload-cell is-col-" + colKey;
        td.setAttribute("data-workload-col", colKey);
        populateWorkloadMatrixCell(td, seatId, colKey, cellItems, totalCount, false);
    }

    private void populateWorkloadMatrixCell(HTMLElement td, String seatId, String colKey, List<JSONObject> cellItems, int totalCount, boolean inPlaceToggle) {
        td.innerHTML = "";

        final String deckKey = seatId + ":" + colKey;
        int displayTotal = Math.max(cellItems.size(), totalCount);
        String nextSig = workloadCellSignature(cellItems);
        JSONObject nextTop = cellItems.isEmpty() ? null : cellItems.get(0);
        String prevSig = inPlaceToggle ? nextSig : lastCellSignatures.put(deckKey, nextSig);
        JSONObject prevTop = inPlaceToggle ? nextTop : (nextTop == null ? lastCellTopItem.remove(deckKey) : lastCellTopItem.put(deckKey, nextTop));
        boolean cellChanged = !inPlaceToggle && prevSig != null && !prevSig.equals(nextSig);
        boolean becameNonEmpty = !inPlaceToggle && prevSig != null && prevSig.isEmpty() && !nextSig.isEmpty();
        boolean becameEmpty = !inPlaceToggle && prevSig != null && !prevSig.isEmpty() && nextSig.isEmpty();

        if (cellItems.isEmpty()) {
            if (becameEmpty && prevTop != null && !prefersReducedMotion()) {
                HTMLElement ghost = appendWorkloadKCard(td, prevTop, resolveCardMode(colKey, prevTop));
                ghost.classList.add("is-card-leaving");
                ghost.setAttribute("disabled", "");
                DomGlobal.setTimeout(ignore -> {
                    if (!td.isConnected) return;
                    td.innerHTML = "";
                    HTMLElement emptyEl = add(td, "span", "—");
                    emptyEl.className = "workload-cell-empty is-empty-entering";
                }, 190);
                return;
            }
            HTMLElement emptyEl = add(td, "span", "—");
            emptyEl.className = becameEmpty ? "workload-cell-empty is-empty-entering" : "workload-cell-empty";
            return;
        }
        if (cellItems.size() == 1) {
            JSONObject single = cellItems.get(0);
            HTMLElement card = appendWorkloadKCard(td, single, resolveCardMode(colKey, single));
            if (becameNonEmpty || cellChanged) {
                card.classList.add("is-card-entering");
            }
            return;
        }

        boolean expanded = expandedWorkloadDecks.contains(deckKey);
        boolean animateExpand = expanded && animatingExpandDecks.remove(deckKey);
        boolean animateRestack = !expanded && animatingRestackDecks.remove(deckKey);
        HTMLElement deck = add(td, "div", "");
        String deckCls = "workload-deck" + (expanded ? " is-expanded" : " is-stacked");
        if (animateExpand) deckCls += " is-expanding";
        if (animateRestack) deckCls += " is-restacked";
        if (becameNonEmpty && !animateExpand && !animateRestack) deckCls += " is-card-entering";
        deck.className = deckCls;
        JSONObject topItem = cellItems.get(0);
        String topMode = resolveCardMode(colKey, topItem);
        deck.setAttribute("data-deck-key", deckKey);
        deck.setAttribute("data-deck-count", String.valueOf(displayTotal));
        deck.setAttribute("data-deck-tone", topMode);

        if (!expanded) {
            HTMLElement trigger = add(deck, "button", "");
            trigger.setAttribute("type", "button");
            trigger.className = "workload-deck-trigger";
            trigger.setAttribute("aria-expanded", "false");
            if (cellItems.size() >= 3) {
                HTMLElement l3 = add(trigger, "span", "");
                l3.className = "workload-deck-layer layer-3";
                l3.setAttribute("aria-hidden", "true");
            }
            HTMLElement l2 = add(trigger, "span", "");
            l2.className = "workload-deck-layer layer-2";
            l2.setAttribute("aria-hidden", "true");

            String prevTopId = prevTop == null ? "" : (str(prevTop, "kind") + ":" + str(prevTop, "id"));
            String nextTopId = str(topItem, "kind") + ":" + str(topItem, "id");
            boolean topChanged = !inPlaceToggle && !becameNonEmpty && !animateRestack
                    && !prevTopId.isEmpty() && !prevTopId.equals(nextTopId);

            HTMLElement front = add(trigger, "div", "");
            front.className = "workload-kcard is-" + topMode + " workload-deck-top"
                    + (topChanged ? " is-deck-top-entering" : "");
            front.setAttribute("data-work-kind", str(topItem, "kind"));
            populateWorkloadKCardContent(front, topItem, topMode);
            HTMLElement deckFoot = add(front, "div", "");
            deckFoot.className = "workload-deck-footer";
            add(deckFoot, "span", Labels.t("agents.workloadDeckMoreItems", "+{0}건",
                    String.valueOf(displayTotal - 1))).className = "workload-deck-count-pill";
            add(deckFoot, "span", Labels.t("agents.workloadDeckExpand", "덱 펼치기") + " ▾").className = "workload-deck-hint";

            trigger.addEventListener("click", evt -> {
                expandedWorkloadDecks.add(deckKey);
                animatingExpandDecks.add(deckKey);
                populateWorkloadMatrixCell(td, seatId, colKey, cellItems, totalCount, true);
            });
        } else {
            HTMLElement collapseBtn = add(deck, "button", Labels.t("agents.workloadDeckCollapse",
                    "카드 덱 접기 ({0}건)", String.valueOf(displayTotal)) + " ▴");
            collapseBtn.setAttribute("type", "button");
            collapseBtn.className = "workload-deck-collapse";
            collapseBtn.setAttribute("aria-expanded", "true");
            collapseBtn.addEventListener("click", evt -> {
                if (deck.classList.contains("is-collapsing")) return;
                if (prefersReducedMotion()) {
                    expandedWorkloadDecks.remove(deckKey);
                    populateWorkloadMatrixCell(td, seatId, colKey, cellItems, totalCount, true);
                    return;
                }
                collapseBtn.setAttribute("disabled", "");
                deck.classList.remove("is-expanding");
                deck.classList.add("is-collapsing");
                DomGlobal.setTimeout(ignore -> {
                    if (!td.isConnected) return;
                    expandedWorkloadDecks.remove(deckKey);
                    animatingRestackDecks.add(deckKey);
                    populateWorkloadMatrixCell(td, seatId, colKey, cellItems, totalCount, true);
                }, 190);
            });

            HTMLElement list = add(deck, "div", "");
            list.className = "workload-deck-list";
            int total = cellItems.size();
            for (int i = 0; i < total; i++) {
                JSONObject item = cellItems.get(i);
                HTMLElement card = appendWorkloadKCard(list, item, resolveCardMode(colKey, item));
                int cappedIdx = Math.min(i, 6);
                int reverseIdx = Math.min(total - 1 - i, 6);
                card.style.setProperty("--deck-index", String.valueOf(cappedIdx));
                card.style.setProperty("--deck-reverse-index", String.valueOf(reverseIdx));
            }
        }
    }

    private static String resolveCardMode(String colKey, JSONObject item) {
        if ("running".equals(colKey)) return "running";
        if ("queued".equals(colKey)) return "queued";
        return "error".equals(str(item, "status")) ? "error" : "done";
    }

    private HTMLElement appendWorkloadKCard(HTMLElement container, JSONObject item, String cardMode) {
        String kind = str(item, "kind");
        String id = str(item, "id");
        HTMLElement card = add(container, "button", "");
        card.setAttribute("type", "button");
        card.className = "workload-kcard is-" + cardMode;
        card.setAttribute("data-work-kind", kind);
        populateWorkloadKCardContent(card, item, cardMode);
        card.addEventListener("click", evt -> {
            if ("case".equals(kind) && !id.isEmpty()) {
                Host.go("/cases/" + com.google.gwt.http.client.URL.encodePathSegment(id));
            } else {
                elemental2.dom.Element rtSec = DomGlobal.document.getElementById("scheduler-routines-section");
                if (rtSec != null) rtSec.scrollIntoView();
            }
        });
        return card;
    }

    private void populateWorkloadKCardContent(HTMLElement card, JSONObject item, String cardMode) {
        String kind = str(item, "kind");
        String id = str(item, "id");
        String title = str(item, "title");
        String schedule = str(item, "schedule");
        String at = str(item, "at");

        HTMLElement topRow = add(card, "div", "");
        topRow.className = "workload-kcard-top";
        HTMLElement idCluster = add(topRow, "span", "");
        idCluster.className = "workload-kcard-id-cluster";
        String kindLabel = "routine".equals(kind)
                ? Labels.t("agents.workloadKindRoutine", "루틴")
                : Labels.t("agents.workloadKindCase", "케이스");
        HTMLElement kindBadge = add(idCluster, "span", kindLabel);
        kindBadge.className = "workload-kind-tag";
        kindBadge.setAttribute("data-work-kind", "routine".equals(kind) ? "routine" : "case");
        kindBadge.setAttribute("data-tone", "running".equals(cardMode) ? "active" : ("error".equals(cardMode) ? "error" : ("routine".equals(kind) ? "done" : "neutral")));
        if (!id.isEmpty()) {
            add(idCluster, "code", id).className = "workload-kcard-id";
        }

        String stateLabel;
        String stateTone;
        if ("running".equals(cardMode)) {
            stateLabel = Labels.t("agents.workloadStatusRunning", "실행 중");
            stateTone = "active";
        } else if ("error".equals(cardMode)) {
            stateLabel = Labels.t("agents.workloadOutcomeError", "오류");
            stateTone = "error";
        } else if ("queued".equals(cardMode)) {
            stateLabel = Labels.t("agents.workloadOutcomeQueued", "대기");
            stateTone = "warn";
        } else {
            stateLabel = Labels.t("agents.workloadOutcomeDone", "완료");
            stateTone = "done";
        }
        HTMLElement stTag = add(topRow, "span", stateLabel);
        stTag.className = "workload-kcard-state";
        stTag.setAttribute("data-tone", stateTone);

        add(card, "div", title.isEmpty() ? id : title).className = "workload-kcard-title";

        String trail = "";
        if (!schedule.isEmpty()) {
            trail = schedule + (at.isEmpty() ? "" : (" · " + compactIsoStamp(at)));
        } else if (!at.isEmpty()) {
            trail = compactIsoStamp(at);
        }
        if (!trail.isEmpty()) {
            add(card, "div", trail).className = "workload-kcard-meta";
        }
    }

    private static String compactIsoStamp(String iso) {
        if (iso == null) return "";
        String s = iso.trim();
        if (s.length() >= 16 && s.charAt(10) == 'T') {
            return s.substring(5, 10) + " " + s.substring(11, 16);
        }
        return s;
    }

    private void renderFilterBar(int shown, int total) {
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

        HTMLElement countEl = add(bar, "span",
                Labels.t("agents.filterCount", "{0} / {1}개 표시", String.valueOf(shown), String.valueOf(total)));
        countEl.id = "agents-filter-count";
        countEl.className = "agents-filter-count panel-sub";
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
    private int laneIndex(String state) {
        switch (state) {
            case "healthy": return 0;
            case "rate_limited": case "degraded": return 2;
            case "quota_exhausted": case "auth_expired": case "unreachable": return 3;
            default: return 1;
        }
    }

    private void renderAgent(JSONObject row, String delegateName, Set<String> liveCaseIds, JSONObject budgets) {
        String st = str(row, "state");
        String tone = new String[]{"active", "neutral", "warn", "error"}[laneIndex(st)];
        String mf = str(row, "model_family");
        String ep = str(row, "endpoint");
        boolean isA2A = "a2a".equalsIgnoreCase(mf) || ep.startsWith("http://") || ep.startsWith("https://");
        HTMLElement c = cardIn(root(), isA2A ? "A2A · " + mf : mf, delegateName, st, tone);
        c.classList.add("kcard");
        c.setAttribute("data-agent-delegate", delegateName);
        String activeCaseDisplay = liveCaseIds.isEmpty()
                ? str(row, "active_case_id")
                : String.join(", ", liveCaseIds);
        field(c, Labels.t("agents.s008", "모델"), str(row, "model"));
        field(c, Labels.t("agents.s010", "작업 중인 케이스"), activeCaseDisplay);
        field(c, Labels.t("agents.s011", "최근 오류"), str(row, "last_error"));
        field(c, Labels.t("agents.s012", "복구 안내"), str(row, "recovery_hint"));

        HTMLDetailsElement metaDetails = (HTMLDetailsElement) DomGlobal.document.createElement("details");
        metaDetails.className = "card-meta-details";
        add(metaDetails, "summary", Labels.t("agents.metaDetails", "상세 진단 · 쿼터 정보"));
        HTMLElement metaBody = add(metaDetails, "div", "");
        metaBody.className = "card-meta-details-body";
        if (isA2A) {
            field(metaBody, Labels.t("agents.protocol", "통신 프로토콜"), "A2A (JSON-RPC / SSE)");
        }
        field(metaBody, Labels.t("agents.s009", "엔드포인트"), str(row, "endpoint"));
        JSONObject quota = obj(row, "quota");
        String unknown = Labels.t("agents.quotaUnknown", "미보고");
        String remaining = str(quota, "remaining_pct");
        field(metaBody, Labels.t("agents.quota", "보고된 잔여 쿼터"), remaining.isEmpty() || num(quota,"remaining_pct") < 0 ? unknown : remaining + "%");
        field(metaBody, Labels.t("agents.costLimit","런타임 비용 한도"), num(quota,"limit_usd") > 0 ? "$" + str(quota,"limit_usd") : unknown);
        if (num(quota,"used_usd") > 0) field(metaBody,Labels.t("agents.spent","보고된 사용 금액"), "$" + str(quota,"used_usd"));
        if (num(quota,"limit_tokens") > 0) field(metaBody,Labels.t("agents.tokenLimit","토큰 한도"), str(quota,"limit_tokens"));
        if (num(quota,"used_tokens") > 0) field(metaBody,Labels.t("agents.tokenUsage","사용 토큰"), str(quota,"used_tokens"));
        if (!str(quota,"reset_at").isEmpty()) field(metaBody, Labels.t("agents.reset","쿼터 갱신 시각"),str(quota,"reset_at"));
        if (!str(row,"updated_at").isEmpty()) field(metaBody,Labels.t("agents.asOf","최근 상태 보고"),str(row,"updated_at"));
        for (String cid : liveCaseIds) {
            JSONObject budget = obj(budgets, cid);
            if (budget != null) field(metaBody,cid+" "+Labels.t("agents.caseBudget","케이스 지출 / 예산"),"$"+str(budget,"spent")+" / $"+str(budget,"limit"));
        }
        c.appendChild(metaDetails);

        add(c, "div", "").className = "runtime-outputs";
    }

    private void renderRunPanels(HTMLElement parent, String key, JSONObject payload, JSONObject row,
                                 String delegate, String zone, List<JSONObject> runs) {
        boolean canOperate = Host.canManage() || bool(payload, "can_operate_workspace_agents");
        JSONObject recent = obj(payload, "recent_outputs");
        if (runs.size() <= 1) {
            JSONObject run = runs.isEmpty() ? null : runs.get(0);
            panelAt(parent, key + "/output", () -> renderAgentRecentOutput(root(), delegate, zone, run, recent, false),
                    run, obj(recent, zone + ":" + delegate), obj(recent, delegate));
            String runCase = str(run, "case_id");
            String caseId = runCase.isEmpty() ? str(row, "active_case_id") : runCase;
            if (canOperate && !caseId.isEmpty()) panelAt(parent, key + "/actions",
                    () -> appendCaseActionFooter(root(), caseId, false), caseId);
        } else {
            for (int i = 0; i < runs.size(); i++) {
                JSONObject run = runs.get(i);
                String runId = str(run, "run_id");
                panelAt(parent, key + "/run/" + (runId.isEmpty() ? i : runId),
                        () -> renderAgentRecentOutput(root(), delegate, zone, run, null, canOperate), run);
            }
        }
    }

    private HTMLElement renderSchedulerPanels(JSONObject payload, JSONObject sched) {
        if (sched == null) return null;
        List<JSONValue> routines = values(sched, "routines");
        boolean canManage = Host.canManage()
                || bool(payload, "can_manage_workspace_agents")
                || (bool(payload, "node_admin") && "secure".equalsIgnoreCase(str(payload, "zone")));
        if (routines.isEmpty() && !canManage) return null;

        HTMLElement section = panel("scheduler", () -> {
            HTMLElement sec = add(root(), "section", "");
            sec.id = "scheduler-panel";
            sec.className = "flow-panel scheduler-panel";

            // Companion Autonomous Routines section (canonical editing hub; system background scheduler lives in /settings).
            HTMLElement rtSec = add(sec, "div", "");
            rtSec.id = "scheduler-routines-section";
            rtSec.className = "scheduler-routines-section";
            HTMLElement rtHead = add(rtSec, "div", "");
            rtHead.className = "panel-head scheduler-routines-head";
            HTMLElement rtTitles = add(rtHead, "div", "");
            add(rtTitles, "p", "AUTONOMOUS ROUTINES").className = "eyebrow";
            add(rtTitles, "h3", Labels.t("agents.routinesTitle", "컴패니언 자율 루틴"));
            add(rtTitles, "span", Labels.t("agents.routinesHint", "정형 이슈·PR 동기화는 커넥터가 담당하며, 자율 루틴은 비정형 탐색 및 /hub 산출물 자동 발행에 사용합니다.")).className = "panel-sub";

            if (canManage) {
                HTMLElement addBtn = actionWithIcon(rtHead,
                        routineEditorOpen ? Labels.t("agents.routineCloseForm", "편집 닫기") : Labels.t("agents.routineAdd", "새 자율 루틴"),
                        () -> {
                            routineEditorOpen = !routineEditorOpen;
                            if (!routineEditorOpen) {
                                editingRoutineId = "";
                                prefillRoutineSeatId = "";
                            }
                            if (!lastSource.isEmpty()) render(lastSource, lastDetail);
                        },
                        !routineEditorOpen, Icons.PLUS, false);
                addBtn.id = "scheduler-add-routine-btn";
            }

            HTMLElement editorHost = add(rtSec, "div", "");
            editorHost.id = "scheduler-routine-editor-host";

            HTMLElement rtGrid = add(rtSec, "div", "");
            rtGrid.id = "scheduler-routines-grid";
            rtGrid.className = "scheduler-grid";
            if (routines.isEmpty()) {
                HTMLElement emptyNote = add(rtSec, "p", Labels.t("agents.routinesEmpty", "등록된 컴패니언 자율 루틴이 없습니다."));
                emptyNote.className = "panel-sub";
            }
        }, canManage, routineEditorOpen, routines.isEmpty());

        if (section == null) return null;
        HTMLElement editorHost = (HTMLElement) section.querySelector("#scheduler-routine-editor-host");
        HTMLElement rtGrid = (HTMLElement) section.querySelector("#scheduler-routines-grid");

        if (editorHost != null && canManage && routineEditorOpen) {
            JSONObject editingObj = null;
            if (!editingRoutineId.isEmpty()) {
                for (JSONValue rv : routines) {
                    JSONObject ro = rv.isObject();
                    if (ro != null && editingRoutineId.equals(str(ro, "id"))) {
                        editingObj = ro;
                        break;
                    }
                }
            }
            JSONArray seatIdsSig = new JSONArray();
            for (JSONValue sv : values(payload, "seats")) {
                if (sv.isObject() != null) {
                    seatIdsSig.set(seatIdsSig.size(), fields(sv.isObject(), "seat_id", "zone"));
                }
            }
            final JSONObject finalEditingObj = editingObj;
            panelAt(editorHost, "scheduler/routine-editor",
                    () -> renderRoutineEditorForm(root(), payload, finalEditingObj),
                    editingRoutineId, prefillRoutineSeatId, finalEditingObj, seatIdsSig);
            if (pendingRoutineScroll) {
                pendingRoutineScroll = false;
                DomGlobal.requestAnimationFrame(ts -> {
                    HTMLElement form = (HTMLElement) editorHost.querySelector("#routine-editor-form");
                    if (form != null) form.scrollIntoView();
                });
            }
        }

        if (rtGrid != null && !routines.isEmpty()) {
            for (JSONValue rv : routines) {
                JSONObject rt = rv.isObject();
                if (rt == null) continue;
                String id = str(rt, "id");
                panelAt(rtGrid, "scheduler/routine/" + id,
                        () -> renderRoutineCard(root(), rt, canManage),
                        rt, canManage);
            }
        }
        return section;
    }

    private void renderRoutineCard(HTMLElement parent, JSONObject rt, boolean canManage) {
        String id = str(rt, "id");
        String title = str(rt, "title");
        String seatId = str(rt, "seat_id");
        String rtZone = str(rt, "zone");
        String status = str(rt, "last_status");
        boolean rtEnabled = bool(rt, "enabled");
        String tone = "ok".equals(status) ? "done"
                : ("paused".equals(status) || "backoff".equals(status) ? "warn"
                : ("running".equals(status) ? "active" : "neutral"));
        HTMLElement card = subCardIn(parent, seatId + (rtZone.isEmpty() ? "" : " · " + rtZone),
                title.isEmpty() ? id : title, status.isEmpty() ? (rtEnabled ? "idle" : "disabled") : status, tone);
        card.setAttribute("data-routine-id", id);
        field(card, Labels.t("agents.s018", "실행 주기"), str(rt, "schedule"));
        if (!str(rt, "artifact_uri").isEmpty()) {
            String uri = str(rt, "artifact_uri");
            String ver = str(rt, "last_artifact_version");
            field(card, Labels.t("agents.routineArtifact", "발행 산출물"),
                    (!ver.isEmpty() && !"0".equals(ver)) ? uri + "@v" + ver : uri);
        }
        if (!str(rt, "next_run_at").isEmpty()) {
            field(card, Labels.t("agents.routineNextRun", "다음 예정"), str(rt, "next_run_at"));
        }
        if (!str(rt, "last_run_at").isEmpty()) {
            field(card, Labels.t("agents.s021", "최근 실행"), str(rt, "last_run_at"));
        }
        if (!str(rt, "last_summary").isEmpty()) {
            field(card, Labels.t("agents.s022", "최근 결과"), str(rt, "last_summary"));
        }
        if (canManage) {
            HTMLElement foot = add(card, "footer", "");
            actionWithIcon(foot, Labels.t("agents.s023", "즉시 실행"),
                    () -> Host.runSchedulerRoutine(id, r -> {}), false, Icons.BOLT, false);
            actionWithIcon(foot, rtEnabled ? Labels.t("agents.routinePause", "일시정지") : Labels.t("agents.routineEnable", "활성화"),
                    () -> Host.toggleSchedulerRoutine(id, !rtEnabled, r -> {}), false, rtEnabled ? Icons.BAN : Icons.CHECK, false);
            actionWithIcon(foot, Labels.t("agents.routineEdit", "편집"), () -> {
                routineEditorOpen = true;
                editingRoutineId = id;
                prefillRoutineSeatId = seatId;
                if (!lastSource.isEmpty()) render(lastSource, lastDetail);
            }, false, Icons.COMPASS_DRAFTING, false);
            actionWithIcon(foot, Labels.t("agents.routineDelete", "삭제"),
                    () -> Host.deleteSchedulerRoutine(id, r -> {}), false, Icons.TRASH_CAN, false);
        }
    }

    private void renderRoutineEditorForm(HTMLElement parent, JSONObject payload, JSONObject existing) {
        boolean isUpdate = existing != null;
        HTMLElement form = add(parent, "div", "");
        form.id = "routine-editor-form";
        form.className = "routine-editor-form";
        add(form, "h5", isUpdate
                ? Labels.t("agents.routineEditHeading", "자율 루틴 편집")
                : Labels.t("agents.routineNewHeading", "새 컴패니언 자율 루틴 등록"));

        HTMLElement row1 = add(form, "div", "");
        row1.className = "routine-form-grid";

        HTMLElement seatSelect = add(row1, "md-outlined-select", "");
        seatSelect.id = "routine-seat";
        seatSelect.setAttribute("label", Labels.t("agents.routineSeat", "대상 컴패니언"));
        String selectedSeat = isUpdate ? str(existing, "seat_id") : prefillRoutineSeatId;
        List<JSONValue> seats = values(payload, "seats");
        for (JSONValue sv : seats) {
            JSONObject sObj = sv.isObject();
            if (sObj == null) continue;
            String sid = str(sObj, "seat_id");
            String sz = str(sObj, "zone");
            HTMLElement opt = add(seatSelect, "md-select-option", "");
            opt.setAttribute("value", sid);
            if (selectedSeat.isEmpty()) selectedSeat = sid;
            if (sid.equals(selectedSeat)) opt.setAttribute("selected", "");
            HTMLElement lbl = add(opt, "div", sid + (sz.isEmpty() ? "" : " (" + sz + ")"));
            lbl.setAttribute("slot", "headline");
        }
        if (!selectedSeat.isEmpty()) setFieldValue(seatSelect, selectedSeat);

        HTMLElement titleField = add(row1, "md-outlined-text-field", "");
        titleField.id = "routine-title";
        titleField.setAttribute("label", Labels.t("agents.routineTitleField", "루틴 이름"));
        titleField.setAttribute("placeholder", "Weekly AI Agent Digest");
        if (isUpdate) setFieldValue(titleField, str(existing, "title"));

        HTMLElement schedField = add(row1, "md-outlined-text-field", "");
        schedField.id = "routine-schedule";
        schedField.setAttribute("label", Labels.t("agents.routineScheduleField", "실행 주기 (Cron 또는 24h / 7d)"));
        schedField.setAttribute("placeholder", Labels.t("agents.routineSchedulePlaceholder", "0 9 * * 1,4 또는 24h"));
        setFieldValue(schedField, isUpdate ? str(existing, "schedule") : "24h");

        HTMLElement uriField = add(row1, "md-outlined-text-field", "");
        uriField.id = "routine-artifact-uri";
        uriField.setAttribute("label", Labels.t("agents.routineArtifactField", "/hub 산출물 URI"));
        uriField.setAttribute("placeholder", "research/weekly-ai-digest");
        if (isUpdate) setFieldValue(uriField, str(existing, "artifact_uri"));

        HTMLElement costField = add(row1, "md-outlined-text-field", "");
        costField.id = "routine-max-cost";
        costField.setAttribute("type", "number");
        costField.setAttribute("label", Labels.t("agents.routineMaxCost", "1회 최대 비용 (USD)"));
        setFieldValue(costField, isUpdate && !str(existing, "max_cost_usd").isEmpty() ? str(existing, "max_cost_usd") : "2");

        HTMLElement turnsField = add(row1, "md-outlined-text-field", "");
        turnsField.id = "routine-max-turns";
        turnsField.setAttribute("type", "number");
        turnsField.setAttribute("label", Labels.t("agents.routineMaxTurns", "1회 최대 턴 수"));
        setFieldValue(turnsField, isUpdate && !str(existing, "max_turns").isEmpty() ? str(existing, "max_turns") : "12");

        HTMLElement promptField = add(form, "md-outlined-text-field", "");
        promptField.id = "routine-prompt";
        promptField.className = "routine-prompt-field";
        promptField.setAttribute("type", "textarea");
        promptField.setAttribute("rows", "3");
        promptField.setAttribute("label", Labels.t("agents.routinePromptField", "자율 탐색 지침"));
        promptField.setAttribute("placeholder", Labels.t("agents.routinePromptPlaceholder", "최신 외부 자료를 탐색하고 직전 버전 대비 변화점만 요약해 /hub 산출물로 발행하세요."));
        if (isUpdate) setFieldValue(promptField, str(existing, "prompt"));

        HTMLElement footer = add(form, "div", "");
        footer.className = "routine-form-footer";

        HTMLElement checks = add(footer, "div", "");
        checks.className = "routine-form-checks";
        HTMLElement enabledWrap = add(checks, "label", "");
        HTMLElement enabledCb = add(enabledWrap, "md-checkbox", "");
        enabledCb.id = "routine-enabled";
        boolean initEnabled = !isUpdate || bool(existing, "enabled");
        jsinterop.base.Js.asPropertyMap(enabledCb).set("checked", initEnabled);
        if (initEnabled) enabledCb.setAttribute("checked", "");
        add(enabledWrap, "span", Labels.t("agents.routineEnabledLabel", "주기 실행 활성"));

        HTMLElement notifyWrap = add(checks, "label", "");
        HTMLElement notifyCb = add(notifyWrap, "md-checkbox", "");
        notifyCb.id = "routine-notify";
        boolean initNotify = isUpdate && bool(existing, "notify_on_change");
        jsinterop.base.Js.asPropertyMap(notifyCb).set("checked", initNotify);
        if (initNotify) notifyCb.setAttribute("checked", "");
        add(notifyWrap, "span", Labels.t("agents.routineNotifyLabel", "새 산출물 발행 시 알림"));

        HTMLElement proposeWrap = add(checks, "label", "");
        HTMLElement proposeCb = add(proposeWrap, "md-checkbox", "");
        proposeCb.id = "routine-propose-on-error";
        boolean initPropose = !isUpdate || !existing.containsKey("propose_case_on_error") || bool(existing, "propose_case_on_error");
        jsinterop.base.Js.asPropertyMap(proposeCb).set("checked", initPropose);
        if (initPropose) proposeCb.setAttribute("checked", "");
        add(proposeWrap, "span", Labels.t("agents.routineProposeOnErrorLabel", "오류 시 수신함에 케이스 제안 자동 생성"));

        HTMLElement actions = add(footer, "div", "");
        actions.className = "routine-form-actions";
        final String existingId = isUpdate ? str(existing, "id") : "";
        final String wsId = str(payload, "workspace_id");
        HTMLElement cancelBtn = actionWithIcon(actions, Labels.t("agents.routineCancel", "취소"), () -> {
            routineEditorOpen = false;
            editingRoutineId = "";
            prefillRoutineSeatId = "";
            if (!lastSource.isEmpty()) render(lastSource, lastDetail);
        }, false, Icons.BAN, false);
        cancelBtn.id = "routine-cancel-btn";
        HTMLElement saveBtn = actionWithIcon(actions, Labels.t("agents.routineSave", "루틴 저장"), () -> {
            JSONObject body = new JSONObject();
            if (isUpdate) body.put("id", new com.google.gwt.json.client.JSONString(existingId));
            body.put("seat_id", new com.google.gwt.json.client.JSONString(fieldValue(seatSelect).trim()));
            if (!wsId.isEmpty()) body.put("workspace_id", new com.google.gwt.json.client.JSONString(wsId));
            body.put("title", new com.google.gwt.json.client.JSONString(fieldValue(titleField).trim()));
            body.put("schedule", new com.google.gwt.json.client.JSONString(fieldValue(schedField).trim()));
            body.put("artifact_uri", new com.google.gwt.json.client.JSONString(fieldValue(uriField).trim()));
            body.put("prompt", new com.google.gwt.json.client.JSONString(fieldValue(promptField).trim()));
            boolean en = Boolean.TRUE.equals(jsinterop.base.Js.asPropertyMap(enabledCb).get("checked"));
            boolean nf = Boolean.TRUE.equals(jsinterop.base.Js.asPropertyMap(notifyCb).get("checked"));
            boolean pe = Boolean.TRUE.equals(jsinterop.base.Js.asPropertyMap(proposeCb).get("checked"));
            body.put("enabled", com.google.gwt.json.client.JSONBoolean.getInstance(en));
            body.put("notify_on_change", com.google.gwt.json.client.JSONBoolean.getInstance(nf));
            body.put("propose_case_on_error", com.google.gwt.json.client.JSONBoolean.getInstance(pe));
            try {
                double mc = Double.parseDouble(fieldValue(costField).trim());
                if (mc > 0) body.put("max_cost_usd", new com.google.gwt.json.client.JSONNumber(mc));
            } catch (Exception ignored) {}
            try {
                int mt = Integer.parseInt(fieldValue(turnsField).trim());
                if (mt > 0) body.put("max_turns", new com.google.gwt.json.client.JSONNumber(mt));
            } catch (Exception ignored) {}
            Host.saveSchedulerRoutine(body.toString(), isUpdate, existingId, resJson -> {
                JSONObject res = parse(resJson);
                if (str(res, "error").isEmpty()) {
                    routineEditorOpen = false;
                    editingRoutineId = "";
                    prefillRoutineSeatId = "";
                }
            });
        }, true, Icons.CHECK, false);
        saveBtn.id = "routine-save-btn";
    }

    private static void appendCaseActionFooter(HTMLElement parent, String targetCaseId, boolean inlineRunScoped) {
        HTMLElement foot = add(parent, "footer", "");
        if (inlineRunScoped) foot.className = "agent-run-actions";
        String suffix = inlineRunScoped ? " (" + targetCaseId + ")" : "";
        HTMLElement steerBtn = actionWithIcon(foot, Labels.t("agents.s027", "추가 지시 보내기") + suffix,
                () -> Host.openCaseSteer(targetCaseId), false, Icons.COMPASS_DRAFTING, false);
        steerBtn.classList.add("agent-steer-btn");
        steerBtn.setAttribute("data-case-id", targetCaseId);
        HTMLElement haltBtn = actionWithIcon(foot, Labels.t("agents.s028", "실행 중단") + suffix,
                () -> Host.steerCase(targetCaseId, "{\"action\":\"interrupt\"}", r -> {}), false, Icons.BAN, false);
        haltBtn.classList.add("agent-interrupt-btn");
        haltBtn.setAttribute("data-case-id", targetCaseId);
    }

    private void renderAgentRecentOutput(HTMLElement cardEl, String delegateName, String zone, JSONObject liveRun, JSONObject recentMap, boolean inlineRunActions) {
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
            String seatPart = str(liveRun, "seat_id");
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
                String seatPart = str(rec, "seat_id");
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
