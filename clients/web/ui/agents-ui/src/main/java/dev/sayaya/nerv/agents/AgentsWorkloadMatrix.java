package dev.sayaya.nerv.agents;

import com.google.gwt.json.client.JSONObject;
import com.google.gwt.json.client.JSONValue;
import dev.sayaya.nerv.bridge.Host;
import dev.sayaya.nerv.bridge.WorkKind;
import dev.sayaya.nerv.bridge.WorkloadCol;
import dev.sayaya.nerv.components.Icons;
import dev.sayaya.nerv.components.Labels;
import elemental2.dom.DomGlobal;
import elemental2.dom.HTMLElement;

import java.util.ArrayList;
import java.util.HashMap;
import java.util.LinkedHashSet;
import java.util.List;
import java.util.Map;
import java.util.Set;

import static dev.sayaya.nerv.components.View.*;

/**
 * Companion x Status swimlane workload matrix renderer extracted from {@link Agents}.
 */
final class AgentsWorkloadMatrix {
    private final Agents host;
    String workloadRange = "7d";
    String mobileStatusFilter = "all";
    final Set<String> expandedWorkloadDecks = new LinkedHashSet<>();
    final Set<String> animatingExpandDecks = new LinkedHashSet<>();
    final Set<String> animatingRestackDecks = new LinkedHashSet<>();
    final Map<String, String> lastCellSignatures = new HashMap<>();
    final Map<String, JSONObject> lastCellTopItem = new HashMap<>();

    AgentsWorkloadMatrix(Agents host) {
        this.host = host;
    }

    HTMLElement render(JSONObject payload) {
        List<JSONValue> items = values(payload, "companion_workloads");
        if (items.isEmpty()) return null;
        return panel("workloads", () -> {
            HTMLElement sec = add(root(), "section", "");
            sec.id = "companion-workloads-panel";
            sec.className = "squad-matrix companion-workloads-panel workload-matrix";
            sec.setAttribute("data-mobile-status", mobileStatusFilter);

            HTMLElement head = add(sec, "header", "");
            head.className = "panel-head workload-panel-head";
            HTMLElement titles = add(head, "div", "");
            add(titles, "p", "COMPANION WORKLOADS").className = "eyebrow";
            add(titles, "h3", Labels.t("agents.workloadTitle", "컴패니언 업무 현황"));
            add(titles, "span", Labels.t("agents.workloadSubtitle", "각 컴패니언의 최근 활동량, 수행 중·완료 작업 및 예정된 케이스·루틴을 한눈에 확인합니다.")).className = "panel-sub";

            HTMLElement rangeGroup = add(head, "md-chip-set", "");
            rangeGroup.className = "workload-range-toggle";
            rangeGroup.setAttribute("role", "group");
            rangeGroup.setAttribute("aria-label", Labels.t("agents.workloadRangeAria", "집계 기간 선택"));
            String[][] ranges = new String[][]{
                    {"24h", Labels.t("agents.workloadRange24h", "최근 24시간")},
                    {"7d", Labels.t("agents.workloadRange7d", "최근 7일")}
            };
            for (String[] rg : ranges) {
                final String rKey = rg[0];
                boolean isSel = rKey.equals(workloadRange);
                HTMLElement btn = add(rangeGroup, "md-filter-chip", "");
                btn.setAttribute("label", rg[1]);
                btn.className = "workload-range-btn" + (isSel ? " is-active" : "");
                btn.setAttribute("data-workload-range", rKey);
                btn.setAttribute("aria-pressed", isSel ? "true" : "false");
                if (isSel) {
                    jsinterop.base.Js.asPropertyMap(btn).set("selected", true);
                    btn.setAttribute("selected", "");
                }
                btn.addEventListener("click", evt -> {
                    evt.preventDefault();
                    if (rKey.equals(workloadRange)) {
                        jsinterop.base.Js.asPropertyMap(btn).set("selected", true);
                        btn.setAttribute("selected", "");
                        return;
                    }
                    workloadRange = rKey;
                    host.rerender();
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
                RowBuckets buckets = deduplicateRowBuckets(wl);
                totalQueued += buckets.upcomingTotal;
                totalRunning += buckets.currentItems.size();
                totalDone += buckets.recentTotal;
            }

            int totalAll = totalRunning + totalQueued + totalDone;
            HTMLElement mobileFilterBar = add(sec, "md-chip-set", "");
            mobileFilterBar.className = "workload-mobile-filters";
            mobileFilterBar.setAttribute("role", "tablist");
            mobileFilterBar.setAttribute("aria-label", Labels.t("agents.workloadTitle", "컴패니언 업무 현황"));
            String[][] mobileFilters = new String[][]{
                    {"all", Labels.t("agents.filterAll", "전체"), String.valueOf(totalAll), "neutral"},
                    {"running", Labels.t("agents.workloadColRunning", "진행 중"), String.valueOf(totalRunning), "active"},
                    {"queued", Labels.t("agents.workloadColQueued", "대기"), String.valueOf(totalQueued), "warn"},
                    {"done", Labels.t("agents.workloadColDone", "완료"), String.valueOf(totalDone), "done"}
            };
            List<HTMLElement> filterBtns = new ArrayList<>();
            for (String[] mf : mobileFilters) {
                final String fKey = mf[0];
                HTMLElement btn = add(mobileFilterBar, "md-filter-chip", "");
                btn.setAttribute("role", "tab");
                btn.setAttribute("label", mf[1] + " (" + mf[2] + ")");
                boolean isAct = fKey.equals(mobileStatusFilter);
                btn.className = "workload-mobile-filter-btn" + (isAct ? " is-active" : "");
                btn.setAttribute("data-workload-mobile-filter", fKey);
                btn.setAttribute("data-tone", mf[3]);
                btn.setAttribute("aria-selected", isAct ? "true" : "false");
                if (isAct) {
                    jsinterop.base.Js.asPropertyMap(btn).set("selected", true);
                    btn.setAttribute("selected", "");
                }
                filterBtns.add(btn);
                btn.addEventListener("click", evt -> {
                    evt.preventDefault();
                    mobileStatusFilter = fKey;
                    sec.setAttribute("data-mobile-status", fKey);
                    for (HTMLElement other : filterBtns) {
                        boolean sel = fKey.equals(other.getAttribute("data-workload-mobile-filter"));
                        other.classList.toggle("is-active", sel);
                        other.setAttribute("aria-selected", sel ? "true" : "false");
                        jsinterop.base.Js.asPropertyMap(other).set("selected", sel);
                        if (sel) other.setAttribute("selected", "");
                        else other.removeAttribute("selected");
                    }
                });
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

            appendWorkloadColHeader(headRow, WorkloadCol.QUEUED.wire(), Labels.t("agents.workloadColQueued", "대기"), "warn", totalQueued);
            appendWorkloadColHeader(headRow, WorkloadCol.RUNNING.wire(), Labels.t("agents.workloadColRunning", "진행 중"), "active", totalRunning);
            appendWorkloadColHeader(headRow, WorkloadCol.DONE.wire(), Labels.t("agents.workloadColDone", "완료"), "done", totalDone);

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

        RowBuckets buckets = deduplicateRowBuckets(wl);
        renderWorkloadMatrixCell(tr, seatId, WorkloadCol.QUEUED.wire(), buckets.upcomingItems, buckets.upcomingTotal);
        renderWorkloadMatrixCell(tr, seatId, WorkloadCol.RUNNING.wire(), buckets.currentItems, buckets.currentItems.size());
        renderWorkloadMatrixCell(tr, seatId, WorkloadCol.DONE.wire(), buckets.recentItems, buckets.recentTotal);
    }

    private static final class RowBuckets {
        final List<JSONObject> upcomingItems;
        final List<JSONObject> currentItems;
        final List<JSONObject> recentItems;
        final int upcomingTotal;
        final int recentTotal;

        RowBuckets(List<JSONObject> upcomingItems, List<JSONObject> currentItems, List<JSONObject> recentItems,
                   int upcomingTotal, int recentTotal) {
            this.upcomingItems = upcomingItems;
            this.currentItems = currentItems;
            this.recentItems = recentItems;
            this.upcomingTotal = upcomingTotal;
            this.recentTotal = recentTotal;
        }
    }

    /**
     * Defensive per-row deduplication across status buckets so the same case_id can never
     * render in multiple columns simultaneously (priority: running > done > queued).
     */
    private static RowBuckets deduplicateRowBuckets(JSONObject wl) {
        List<JSONObject> rawCurrent = toJsonObjects(values(wl, "current_work"));
        List<JSONObject> rawRecent = toJsonObjects(values(wl, "recent_work"));
        List<JSONObject> rawUpcoming = toJsonObjects(values(wl, "upcoming_work"));

        Set<String> seenCaseIds = new LinkedHashSet<>();
        List<JSONObject> currentItems = new ArrayList<>(rawCurrent.size());
        for (JSONObject item : rawCurrent) {
            if ("case".equals(str(item, "kind"))) {
                String cid = str(item, "id");
                if (!cid.isEmpty() && !seenCaseIds.add(cid)) continue;
            }
            currentItems.add(item);
        }

        int removedRecent = 0;
        List<JSONObject> recentItems = new ArrayList<>(rawRecent.size());
        for (JSONObject item : rawRecent) {
            if ("case".equals(str(item, "kind"))) {
                String cid = str(item, "id");
                if (!cid.isEmpty() && !seenCaseIds.add(cid)) {
                    removedRecent++;
                    continue;
                }
            }
            recentItems.add(item);
        }

        int removedUpcoming = 0;
        List<JSONObject> upcomingItems = new ArrayList<>(rawUpcoming.size());
        for (JSONObject item : rawUpcoming) {
            if ("case".equals(str(item, "kind"))) {
                String cid = str(item, "id");
                if (!cid.isEmpty() && !seenCaseIds.add(cid)) {
                    removedUpcoming++;
                    continue;
                }
            }
            upcomingItems.add(item);
        }

        int rawRecentTotal = Math.max(rawRecent.size(), (int) num(wl, "recent_total"));
        int rawUpcomingTotal = Math.max(rawUpcoming.size(), (int) num(wl, "upcoming_total"));
        int recentTotal = Math.max(recentItems.size(), rawRecentTotal - removedRecent);
        int upcomingTotal = Math.max(upcomingItems.size(), rawUpcomingTotal - removedUpcoming);
        return new RowBuckets(upcomingItems, currentItems, recentItems, upcomingTotal, recentTotal);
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
            int todoTotal = (int) num(it, "todo_total");
            if (todoTotal > 0) {
                sb.append('#').append((int) num(it, "todo_current_index"))
                  .append('/').append(todoTotal)
                  .append(':').append(str(it, "todo_current_title"));
            }
        }
        return sb.toString();
    }

    private void renderWorkloadMatrixCell(HTMLElement tr, String seatId, String colKey, List<JSONObject> cellItems, int totalCount) {
        HTMLElement td = add(tr, "td", "");
        td.className = "workload-cell is-col-" + colKey;
        td.setAttribute("data-workload-col", colKey);
        String colLabel = "running".equals(colKey)
                ? Labels.t("agents.workloadColRunning", "진행 중")
                : ("queued".equals(colKey)
                        ? Labels.t("agents.workloadColQueued", "대기")
                        : Labels.t("agents.workloadColDone", "완료"));
        td.setAttribute("data-workload-col-label", colLabel);
        populateWorkloadMatrixCell(td, seatId, colKey, cellItems, totalCount, false);
    }

    private void populateWorkloadMatrixCell(HTMLElement td, String seatId, String colKey, List<JSONObject> cellItems, int totalCount, boolean inPlaceToggle) {
        td.innerHTML = "";
        td.setAttribute("data-empty", cellItems.isEmpty() ? "true" : "false");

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
        WorkloadCol col = WorkloadCol.fromWire(colKey);
        if (col == WorkloadCol.RUNNING) return WorkloadCol.RUNNING.wire();
        if (col == WorkloadCol.QUEUED) return WorkloadCol.QUEUED.wire();
        return "error".equals(str(item, "status")) ? "error" : WorkloadCol.DONE.wire();
    }

    private HTMLElement appendWorkloadKCard(HTMLElement container, JSONObject item, String cardMode) {
        WorkKind workKind = WorkKind.fromWire(str(item, "kind"));
        String kind = workKind.wire();
        String id = str(item, "id");
        HTMLElement card = add(container, "button", "");
        card.setAttribute("type", "button");
        card.className = "workload-kcard is-" + cardMode;
        card.setAttribute("data-work-kind", kind);
        card.setAttribute("data-work-id", id);
        card.setAttribute("data-work-bucket", cardMode);
        populateWorkloadKCardContent(card, item, cardMode);
        card.addEventListener("click", evt -> {
            if (workKind == WorkKind.CASE && !id.isEmpty()) {
                Host.go("/cases/" + com.google.gwt.http.client.URL.encodePathSegment(id));
            } else {
                elemental2.dom.Element rtSec = DomGlobal.document.getElementById("scheduler-routines-section");
                if (rtSec != null) rtSec.scrollIntoView();
            }
        });
        return card;
    }

    private void populateWorkloadKCardContent(HTMLElement card, JSONObject item, String cardMode) {
        WorkKind workKind = WorkKind.fromWire(str(item, "kind"));
        String id = str(item, "id");
        String title = str(item, "title");
        String schedule = str(item, "schedule");
        String at = str(item, "at");

        HTMLElement topRow = add(card, "div", "");
        topRow.className = "workload-kcard-top";
        HTMLElement idCluster = add(topRow, "span", "");
        idCluster.className = "workload-kcard-id-cluster";
        String kindLabel = workKind == WorkKind.ROUTINE
                ? Labels.t("agents.workloadKindRoutine", "루틴")
                : Labels.t("agents.workloadKindCase", "케이스");
        HTMLElement kindBadge = add(idCluster, "span", kindLabel);
        kindBadge.className = "workload-kind-tag";
        kindBadge.setAttribute("data-work-kind", workKind.wire());
        kindBadge.setAttribute("data-tone", WorkloadCol.RUNNING.matches(cardMode) ? "active" : ("error".equals(cardMode) ? "error" : (workKind == WorkKind.ROUTINE ? "done" : "neutral")));
        if (!id.isEmpty()) {
            add(idCluster, "code", id).className = "workload-kcard-id";
        }

        String stateLabel;
        String stateTone;
        if (WorkloadCol.RUNNING.matches(cardMode)) {
            stateLabel = Labels.t("agents.workloadStatusRunning", "실행 중");
            stateTone = "active";
        } else if ("error".equals(cardMode)) {
            stateLabel = Labels.t("agents.workloadOutcomeError", "오류");
            stateTone = "error";
        } else if (WorkloadCol.QUEUED.matches(cardMode)) {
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

        int todoTotal = (int) num(item, "todo_total");
        card.setAttribute("data-has-todo", todoTotal > 0 ? "true" : "false");
        if (todoTotal > 0) {
            int todoCurrentIdx = (int) num(item, "todo_current_index");
            int todoCompleted = (int) num(item, "todo_completed");
            String todoCurrentTitle = str(item, "todo_current_title").trim();
            int stepNum = todoCurrentIdx > 0 ? todoCurrentIdx : Math.min(todoCompleted, todoTotal);
            String stepRatio = stepNum + "/" + todoTotal;
            HTMLElement todoRow = add(card, "div", "");
            todoRow.className = "workload-kcard-todo";
            todoRow.setAttribute("data-tone", "running".equals(cardMode) ? "active" : ("error".equals(cardMode) ? "error" : "neutral"));
            todoRow.title = todoCurrentTitle.isEmpty() ? stepRatio : (stepRatio + " · " + todoCurrentTitle);
            add(todoRow, "span", stepRatio).className = "workload-kcard-todo-step";
            if (!todoCurrentTitle.isEmpty()) {
                add(todoRow, "span", todoCurrentTitle).className = "workload-kcard-todo-title";
            }
        }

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
}
