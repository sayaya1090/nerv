package dev.sayaya.nerv.agents;

import com.google.gwt.json.client.JSONArray;
import com.google.gwt.json.client.JSONObject;
import com.google.gwt.json.client.JSONParser;
import com.google.gwt.json.client.JSONString;
import com.google.gwt.json.client.JSONValue;
import com.google.gwt.storage.client.Storage;
import dev.sayaya.nerv.bridge.Host;
import dev.sayaya.nerv.bridge.WorkKind;
import dev.sayaya.nerv.bridge.WorkloadCol;
import dev.sayaya.nerv.bridge.WorkloadModel;
import dev.sayaya.nerv.components.Icons;
import dev.sayaya.nerv.components.Labels;
import elemental2.dom.DomGlobal;
import elemental2.dom.Element;
import elemental2.dom.HTMLElement;
import elemental2.dom.NodeList;

import java.util.ArrayList;
import java.util.Comparator;
import java.util.HashMap;
import java.util.HashSet;
import java.util.LinkedHashSet;
import java.util.List;
import java.util.Map;
import java.util.Set;

import static dev.sayaya.nerv.components.View.*;

/**
 * Companion x Status swimlane workload matrix renderer extracted from {@link Agents}.
 * Reconciles rows and cells granularly in-place so case state transitions only touch affected
 * cells/rows/counts without recreating the panel or losing scroll, expanded decks, or focus.
 * Supports user-configured companion display ordering persisted in localStorage per scope.
 */
final class AgentsWorkloadMatrix {
    private static final String ORDER_STORAGE_PREFIX = "nerv.companion_order.";

    private final Agents host;
    String workloadRange = "7d";
    String mobileStatusFilter = "all";
    boolean orderEditMode = false;
    private String draggingSeatId = null;
    private String currentScopeKey = "";
    private String currentZone = "secure";
    private String currentWorkspaceId = "";
    private List<String> allKnownSeatIds = new ArrayList<>();
    private List<String> customSeatOrder = new ArrayList<>();
    private List<String> lastRenderedSeatIds = new ArrayList<>();

    final Set<String> expandedWorkloadDecks = new LinkedHashSet<>();
    final Set<String> animatingExpandDecks = new LinkedHashSet<>();
    final Set<String> animatingRestackDecks = new LinkedHashSet<>();
    final Map<String, String> lastCellSignatures = new HashMap<>();
    final Map<String, String> lastRenderedCellSignatures = new HashMap<>();
    final Map<String, String> lastCellOutputSignatures = new HashMap<>();
    final Map<String, String> lastRowHeadSignatures = new HashMap<>();
    final Map<String, JSONObject> lastCellTopItem = new HashMap<>();
    private final Map<String, String> activeRunOutputBySeatAndId = new HashMap<>();
    private final Map<String, String> activeRunSingleOutputBySeat = new HashMap<>();

    AgentsWorkloadMatrix(Agents host) {
        this.host = host;
    }

    HTMLElement render(JSONObject payload) {
        List<JSONValue> items = values(payload, "companion_workloads");
        if (items.isEmpty()) return null;
        indexActiveRunOutputs(values(payload, "active_runs"));

        String zone = str(payload, "zone");
        String workspaceId = str(payload, "workspace_id");
        currentZone = zone.isEmpty() ? "secure" : zone;
        currentWorkspaceId = workspaceId;
        String scopeKey = (zone.isEmpty() ? "default" : zone) + "." + (workspaceId.isEmpty() ? "default" : workspaceId);
        if (!scopeKey.equals(currentScopeKey)) {
            currentScopeKey = scopeKey;
            lastRowHeadSignatures.clear();
            lastRenderedCellSignatures.clear();
        }
        allKnownSeatIds = new ArrayList<>();
        for (JSONValue iv : items) {
            JSONObject obj = iv.isObject();
            if (obj != null) {
                String sid = str(obj, "seat_id").trim();
                if (!sid.isEmpty()) allKnownSeatIds.add(sid);
            }
        }
        Agents.currentGateway.loadCompanionOrder(currentZone, currentWorkspaceId);
        customSeatOrder = loadOrderFromHost(currentZone, currentWorkspaceId, allKnownSeatIds);

        HTMLElement sec = panel("workloads", this::mountWorkloadShell, "v2");
        if (sec == null) return null;
        HTMLElement panelEl = sec.id != null && sec.id.equals("companion-workloads-panel")
                ? sec
                : (HTMLElement) sec.querySelector("#companion-workloads-panel");
        if (panelEl == null) return sec;

        renderOrderStatusBanner(panelEl);
        reconcileWorkloadMatrix(panelEl, items);
        return sec;
    }

    private void mountWorkloadShell() {
        lastRowHeadSignatures.clear();
        lastRenderedCellSignatures.clear();
        HTMLElement sec = add(root(), "section", "");
        sec.id = "companion-workloads-panel";
        sec.className = "squad-matrix companion-workloads-panel workload-matrix";
        sec.setAttribute("data-mobile-status", mobileStatusFilter);
        sec.setAttribute("data-order-edit", orderEditMode ? "true" : "false");

        HTMLElement head = add(sec, "header", "");
        head.className = "panel-head workload-panel-head";
        HTMLElement titles = add(head, "div", "");
        add(titles, "p", "COMPANION WORKLOADS").className = "eyebrow";
        HTMLElement titleEl = add(titles, "h3", Labels.t("agents.workloadTitle", "컴패니언 업무 현황"));
        titleEl.setAttribute("data-workload-title", "true");
        HTMLElement subEl = add(titles, "span", Labels.t("agents.workloadSubtitle", "각 컴패니언의 최근 활동량, 수행 중·완료 작업 및 예정된 케이스·루틴을 한눈에 확인합니다."));
        subEl.className = "panel-sub";
        subEl.setAttribute("data-workload-subtitle", "true");

        HTMLElement headControls = add(head, "div", "");
        headControls.className = "workload-head-controls";

        HTMLElement orderToolbar = add(headControls, "div", "");
        orderToolbar.className = "workload-order-toolbar";

        HTMLElement editOrderBtn = add(orderToolbar, "md-outlined-button", Labels.t("agents.workloadOrderEdit", "순서 편집"));
        editOrderBtn.id = "workload-order-edit-btn";
        editOrderBtn.className = "workload-order-edit-btn";
        editOrderBtn.setAttribute("aria-pressed", orderEditMode ? "true" : "false");
        editOrderBtn.addEventListener("click", evt -> {
            evt.preventDefault();
            orderEditMode = !orderEditMode;
            host.rerender();
        });

        HTMLElement resetOrderBtn = add(orderToolbar, "md-text-button", Labels.t("agents.workloadOrderReset", "기본 순서"));
        resetOrderBtn.id = "workload-order-reset-btn";
        resetOrderBtn.className = "workload-order-reset-btn";
        resetOrderBtn.setAttribute("hidden", "");
        resetOrderBtn.addEventListener("click", evt -> {
            evt.preventDefault();
            Agents.currentGateway.resetCompanionOrder(currentZone, currentWorkspaceId);
            customSeatOrder = new ArrayList<>();
            host.rerender();
        });
        Agents.currentGateway.onCompanionOrderChange(() -> host.rerender());

        HTMLElement rangeGroup = add(headControls, "md-chip-set", "");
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

        HTMLElement mobileFilterBar = add(sec, "md-chip-set", "");
        mobileFilterBar.className = "workload-mobile-filters";
        mobileFilterBar.setAttribute("role", "group");
        mobileFilterBar.setAttribute("aria-label", Labels.t("agents.workloadTitle", "컴패니언 업무 현황"));
        String[][] mobileFilters = new String[][]{
                {"all", Labels.t("agents.filterAll", "전체"), "neutral"},
                {"running", Labels.t("agents.workloadColRunning", "진행 중"), "active"},
                {"queued", Labels.t("agents.workloadColQueued", "대기"), "warn"},
                {"done", Labels.t("agents.workloadColDone", "완료"), "done"}
        };
        for (String[] mf : mobileFilters) {
            final String fKey = mf[0];
            HTMLElement btn = add(mobileFilterBar, "md-filter-chip", "");
            btn.setAttribute("label", mf[1] + " (0)");
            boolean isAct = fKey.equals(mobileStatusFilter);
            btn.className = "workload-mobile-filter-btn" + (isAct ? " is-active" : "");
            btn.setAttribute("data-workload-mobile-filter", fKey);
            btn.setAttribute("data-tone", mf[2]);
            if (isAct) {
                jsinterop.base.Js.asPropertyMap(btn).set("selected", true);
                btn.setAttribute("selected", "");
            }
            btn.addEventListener("click", evt -> {
                mobileStatusFilter = fKey;
                sec.setAttribute("data-mobile-status", fKey);
                syncMobileFilterChips(sec, -1, -1, -1);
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
        HTMLElement cornerSpan = add(corner, "span", Labels.t("agents.workloadMatrixCorner", "컴패니언 ╲ 상태"));
        cornerSpan.setAttribute("data-workload-corner", "true");

        appendWorkloadColHeader(headRow, WorkloadCol.QUEUED.wire(), Labels.t("agents.workloadColQueued", "대기"), "warn", 0);
        appendWorkloadColHeader(headRow, WorkloadCol.RUNNING.wire(), Labels.t("agents.workloadColRunning", "진행 중"), "active", 0);
        appendWorkloadColHeader(headRow, WorkloadCol.DONE.wire(), Labels.t("agents.workloadColDone", "완료"), "done", 0);

        add(table, "tbody", "");
    }

    private void reconcileWorkloadMatrix(HTMLElement sec, List<JSONValue> items) {
        List<JSONObject> wlRows = new ArrayList<>();
        Map<String, RowBuckets> bucketsBySeat = new HashMap<>();
        int totalQueued = 0;
        int totalRunning = 0;
        int totalDone = 0;
        for (JSONValue iv : items) {
            JSONObject wl = iv == null ? null : iv.isObject();
            if (wl == null) continue;
            wlRows.add(wl);
            RowBuckets buckets = deduplicateRowBuckets(wl);
            bucketsBySeat.put(str(wl, "seat_id"), buckets);
            totalQueued += buckets.upcomingTotal;
            totalRunning += buckets.currentItems.size();
            totalDone += buckets.recentTotal;
        }

        sortWorkloads(wlRows, customSeatOrder);

        // Sync static/i18n labels & counts in-place without recreating containers
        String lang = Agents.currentGateway.getLang();
        if (lang == null) lang = "ko";
        sec.setAttribute("data-mobile-status", mobileStatusFilter);
        sec.setAttribute("data-order-edit", orderEditMode ? "true" : "false");

        setTextIfChanged(sec.querySelector("[data-workload-title]"), Labels.t("agents.workloadTitle", "컴패니언 업무 현황"));
        setTextIfChanged(sec.querySelector("[data-workload-subtitle]"), Labels.t("agents.workloadSubtitle", "각 컴패니언의 최근 활동량, 수행 중·완료 작업 및 예정된 케이스·루틴을 한눈에 확인합니다."));
        setTextIfChanged(sec.querySelector("[data-workload-corner]"), Labels.t("agents.workloadMatrixCorner", "컴패니언 ╲ 상태"));

        Element editBtn = sec.querySelector("#workload-order-edit-btn");
        if (editBtn != null) {
            setTextIfChanged(editBtn, orderEditMode
                    ? Labels.t("agents.workloadOrderDone", "편집 완료")
                    : Labels.t("agents.workloadOrderEdit", "순서 편집"));
            editBtn.setAttribute("aria-pressed", orderEditMode ? "true" : "false");
            editBtn.classList.toggle("is-active", orderEditMode);
            if (wlRows.size() < 2) editBtn.setAttribute("hidden", "");
            else editBtn.removeAttribute("hidden");
        }

        Element resetBtn = sec.querySelector("#workload-order-reset-btn");
        if (resetBtn != null) {
            setTextIfChanged(resetBtn, Labels.t("agents.workloadOrderReset", "기본 순서"));
            if (customSeatOrder.isEmpty()) resetBtn.setAttribute("hidden", "");
            else resetBtn.removeAttribute("hidden");
        }

        syncRangeChips(sec);
        syncMobileFilterChips(sec, totalRunning, totalQueued, totalDone);
        syncColHeader(sec, WorkloadCol.QUEUED.wire(), Labels.t("agents.workloadColQueued", "대기"), totalQueued);
        syncColHeader(sec, WorkloadCol.RUNNING.wire(), Labels.t("agents.workloadColRunning", "진행 중"), totalRunning);
        syncColHeader(sec, WorkloadCol.DONE.wire(), Labels.t("agents.workloadColDone", "완료"), totalDone);

        HTMLElement tbody = (HTMLElement) sec.querySelector("table.workload-matrix-table > tbody");
        if (tbody == null) return;

        Map<String, HTMLElement> existingRows = new HashMap<>();
        NodeList<Element> currentTrs = tbody.querySelectorAll(":scope > tr[data-seat-workload]");
        for (int i = 0; i < currentTrs.length; i++) {
            HTMLElement tr = (HTMLElement) currentTrs.getAt(i);
            String sid = tr.getAttribute("data-seat-workload");
            if (sid != null && !sid.isEmpty()) existingRows.put(sid, tr);
        }

        Set<String> activeSeatIds = new HashSet<>();
        List<String> nextSeatOrder = new ArrayList<>(wlRows.size());
        for (JSONObject wl : wlRows) {
            String sid = str(wl, "seat_id");
            activeSeatIds.add(sid);
            nextSeatOrder.add(sid);
        }
        lastRenderedSeatIds = nextSeatOrder;

        // Remove rows for seats no longer present
        for (Map.Entry<String, HTMLElement> entry : existingRows.entrySet()) {
            if (!activeSeatIds.contains(entry.getKey())) {
                entry.getValue().remove();
                lastRowHeadSignatures.remove(entry.getKey());
                for (String col : new String[]{WorkloadCol.QUEUED.wire(), WorkloadCol.RUNNING.wire(), WorkloadCol.DONE.wire()}) {
                    String dk = entry.getKey() + ":" + col;
                    lastCellSignatures.remove(dk);
                    lastRenderedCellSignatures.remove(dk);
                    lastCellTopItem.remove(dk);
                }
            }
        }

        boolean is24h = "24h".equals(workloadRange);
        int totalRows = wlRows.size();
        for (int i = 0; i < totalRows; i++) {
            JSONObject wl = wlRows.get(i);
            String seatId = str(wl, "seat_id");
            RowBuckets buckets = bucketsBySeat.get(seatId);
            boolean canMoveUp = i > 0;
            boolean canMoveDown = i < totalRows - 1;
            int rankIndex = i + 1;

            HTMLElement tr = existingRows.get(seatId);
            if (tr == null) {
                tr = createWorkloadMatrixRow(seatId, wl, buckets, is24h, rankIndex, canMoveUp, canMoveDown, lang);
                elemental2.dom.Node ref = i < tbody.childNodes.length ? tbody.childNodes.getAt(i) : null;
                if (ref != null) tbody.insertBefore(tr, ref);
                else tbody.appendChild(tr);
            } else {
                elemental2.dom.Node currentAtIdx = i < tbody.childNodes.length ? tbody.childNodes.getAt(i) : null;
                if (currentAtIdx != tr) {
                    tbody.insertBefore(tr, currentAtIdx);
                }
                updateWorkloadMatrixRowInPlace(tr, seatId, wl, buckets, is24h, rankIndex, canMoveUp, canMoveDown, lang);
            }
        }
    }

    private void moveCompanionOrderTo(String seatId, String targetSeatId) {
        if (seatId == null || targetSeatId == null || seatId.equals(targetSeatId) || lastRenderedSeatIds.size() < 2) return;
        String reorderedJson = Agents.currentGateway.reorderCompanionIds(
                currentZone, currentWorkspaceId,
                toJsonArrayString(allKnownSeatIds),
                toJsonArrayString(lastRenderedSeatIds),
                seatId, targetSeatId);
        List<String> updated = parseStringArray(reorderedJson);
        if (updated.isEmpty()) return;
        customSeatOrder = updated;
        Agents.currentGateway.saveCompanionOrder(currentZone, currentWorkspaceId, reorderedJson, toJsonArrayString(allKnownSeatIds));
        host.rerender();
    }

    private void moveCompanionOrder(String seatId, int delta) {
        if (seatId == null || seatId.isEmpty() || lastRenderedSeatIds.size() < 2) return;
        String reorderedJson = Agents.currentGateway.reorderCompanionIds(
                currentZone, currentWorkspaceId,
                toJsonArrayString(allKnownSeatIds),
                toJsonArrayString(lastRenderedSeatIds),
                seatId, String.valueOf(delta));
        List<String> updated = parseStringArray(reorderedJson);
        if (updated.isEmpty()) return;
        customSeatOrder = updated;
        Agents.currentGateway.saveCompanionOrder(currentZone, currentWorkspaceId, reorderedJson, toJsonArrayString(allKnownSeatIds));

        String actionName = delta < 0 ? "up" : "down";
        host.rerender();

        Runnable restoreFocus = () -> {
            Element btn = DomGlobal.document.querySelector(
                    "tr[data-seat-workload=\"" + cssEscapeAttr(seatId) + "\"] .workload-order-btn[data-order-action=\"" + actionName + "\"]");
            if (btn instanceof HTMLElement && !btn.hasAttribute("disabled")) {
                ((HTMLElement) btn).focus();
                return;
            }
            String fallbackAction = "up".equals(actionName) ? "down" : "up";
            Element alt = DomGlobal.document.querySelector(
                    "tr[data-seat-workload=\"" + cssEscapeAttr(seatId) + "\"] .workload-order-btn[data-order-action=\"" + fallbackAction + "\"]");
            if (alt instanceof HTMLElement) {
                ((HTMLElement) alt).focus();
            }
        };
        restoreFocus.run();
        DomGlobal.requestAnimationFrame(ts -> restoreFocus.run());
    }

    private static String toJsonArrayString(List<String> items) {
        JSONArray arr = new JSONArray();
        if (items != null) {
            for (int i = 0; i < items.size(); i++) {
                arr.set(i, new JSONString(items.get(i)));
            }
        }
        return arr.toString();
    }

    private static List<String> parseStringArray(String raw) {
        List<String> out = new ArrayList<>();
        if (raw == null || raw.trim().isEmpty()) return out;
        try {
            JSONValue parsed = JSONParser.parseStrict(raw);
            JSONArray arr = parsed == null ? null : parsed.isArray();
            if (arr == null) return out;
            for (int i = 0; i < arr.size(); i++) {
                JSONValue v = arr.get(i);
                if (v != null && v.isString() != null) {
                    String s = v.isString().stringValue().trim();
                    if (!s.isEmpty()) out.add(s);
                }
            }
        } catch (Throwable ignored) {}
        return out;
    }

    private static List<String> loadOrderFromHost(String z, String ws, List<String> knownIds) {
        try {
            String raw = Agents.currentGateway.getCompanionOrderState(z, ws, toJsonArrayString(knownIds));
            JSONValue parsed = raw == null ? null : JSONParser.parseStrict(raw);
            JSONObject obj = parsed == null ? null : parsed.isObject();
            if (obj == null) return new ArrayList<>();
            JSONValue arrVal = obj.get("seat_ids");
            return arrVal == null ? new ArrayList<>() : parseStringArray(arrVal.toString());
        } catch (Throwable ignored) {
            return new ArrayList<>();
        }
    }

    private void renderOrderStatusBanner(HTMLElement panelEl) {
        Element existing = panelEl.querySelector(".companion-order-banner");
        HTMLElement banner;
        if (existing instanceof HTMLElement) {
            banner = (HTMLElement) existing;
        } else {
            banner = (HTMLElement) DomGlobal.document.createElement("div");
            banner.className = "companion-order-banner";
            Element headEl = panelEl.querySelector(".workload-panel-head");
            if (headEl != null && headEl.nextSibling != null) {
                panelEl.insertBefore(banner, headEl.nextSibling);
            } else {
                panelEl.appendChild(banner);
            }
        }
        JSONObject snap = null;
        try {
            String raw = Agents.currentGateway.getCompanionOrderState(currentZone, currentWorkspaceId, toJsonArrayString(allKnownSeatIds));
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
                Agents.currentGateway.importLegacyCompanionOrder(currentZone, currentWorkspaceId, toJsonArrayString(allKnownSeatIds));
            });
            HTMLElement disBtn = add(actions, "md-text-button", Labels.t("companionOrder.legacyDismissBtn", "무시"));
            disBtn.className = "companion-order-dismiss-btn";
            disBtn.addEventListener("click", evt -> {
                evt.preventDefault();
                Agents.currentGateway.dismissLegacyCompanionOrder(currentZone, currentWorkspaceId);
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

    private static String cssEscapeAttr(String raw) {
        return raw == null ? "" : raw.replace("\\", "\\\\").replace("\"", "\\\"");
    }

    private static void sortWorkloads(List<JSONObject> rows, List<String> customOrder) {
        if (rows == null || rows.size() <= 1) return;
        List<String> seatIds = new ArrayList<>(rows.size());
        for (JSONObject wl : rows) seatIds.add(str(wl, "seat_id"));
        List<String> orderedIds = parseStringArray(
                WorkloadModel.sortSeatIdsJson(toJsonArrayString(seatIds), toJsonArrayString(customOrder)));
        Map<String, Integer> rank = new HashMap<>(orderedIds.size());
        for (int i = 0; i < orderedIds.size(); i++) {
            rank.putIfAbsent(orderedIds.get(i), i);
        }
        rows.sort(Comparator.comparing((JSONObject wl) -> {
            Integer r = rank.get(str(wl, "seat_id"));
            return r != null ? r : Integer.MAX_VALUE;
        }).thenComparing(wl -> str(wl, "seat_id")));
    }

    private static List<String> loadCustomOrder(String scopeKey) {
        List<String> out = new ArrayList<>();
        try {
            Storage store = Storage.getLocalStorageIfSupported();
            if (store == null) return out;
            String raw = store.getItem(ORDER_STORAGE_PREFIX + scopeKey);
            if (raw == null || raw.trim().isEmpty()) return out;
            JSONValue parsed = JSONParser.parseStrict(raw);
            JSONArray arr = parsed == null ? null : parsed.isArray();
            if (arr == null) return out;
            Set<String> seen = new LinkedHashSet<>();
            for (int i = 0; i < arr.size(); i++) {
                JSONValue v = arr.get(i);
                if (v != null && v.isString() != null) {
                    String s = v.isString().stringValue().trim();
                    if (!s.isEmpty() && seen.add(s)) out.add(s);
                }
            }
        } catch (Throwable ignored) {
            // Storage unavailable or malformed; fall back to deterministic default order
        }
        return out;
    }

    private static void saveCustomOrder(String scopeKey, List<String> order) {
        try {
            Storage store = Storage.getLocalStorageIfSupported();
            if (store == null) return;
            JSONArray arr = new JSONArray();
            for (int i = 0; i < order.size(); i++) {
                arr.set(i, new JSONString(order.get(i)));
            }
            store.setItem(ORDER_STORAGE_PREFIX + scopeKey, arr.toString());
        } catch (Throwable ignored) {
            // Ignore storage quota/privacy mode errors
        }
    }

    private static void clearCustomOrder(String scopeKey) {
        try {
            Storage store = Storage.getLocalStorageIfSupported();
            if (store == null) return;
            store.removeItem(ORDER_STORAGE_PREFIX + scopeKey);
        } catch (Throwable ignored) {
            // Ignore storage errors
        }
    }

    private void syncRangeChips(HTMLElement sec) {
        NodeList<Element> chips = sec.querySelectorAll(".workload-range-btn[data-workload-range]");
        for (int i = 0; i < chips.length; i++) {
            HTMLElement btn = (HTMLElement) chips.getAt(i);
            String rKey = btn.getAttribute("data-workload-range");
            boolean isSel = workloadRange.equals(rKey);
            String lbl = "24h".equals(rKey)
                    ? Labels.t("agents.workloadRange24h", "최근 24시간")
                    : Labels.t("agents.workloadRange7d", "최근 7일");
            if (!lbl.equals(btn.getAttribute("label"))) btn.setAttribute("label", lbl);
            btn.classList.toggle("is-active", isSel);
            btn.setAttribute("aria-pressed", isSel ? "true" : "false");
            jsinterop.base.Js.asPropertyMap(btn).set("selected", isSel);
            if (isSel) btn.setAttribute("selected", "");
            else btn.removeAttribute("selected");
        }
    }

    private void syncMobileFilterChips(HTMLElement sec, int totalRunning, int totalQueued, int totalDone) {
        boolean updateCounts = totalRunning >= 0;
        int totalAll = totalRunning + totalQueued + totalDone;
        NodeList<Element> chips = sec.querySelectorAll(".workload-mobile-filter-btn[data-workload-mobile-filter]");
        for (int i = 0; i < chips.length; i++) {
            HTMLElement btn = (HTMLElement) chips.getAt(i);
            String fKey = btn.getAttribute("data-workload-mobile-filter");
            boolean sel = mobileStatusFilter.equals(fKey);
            btn.classList.toggle("is-active", sel);
            jsinterop.base.Js.asPropertyMap(btn).set("selected", sel);
            if (sel) btn.setAttribute("selected", "");
            else btn.removeAttribute("selected");
            if (updateCounts) {
                String lbl;
                if ("running".equals(fKey)) lbl = Labels.t("agents.workloadColRunning", "진행 중") + " (" + totalRunning + ")";
                else if ("queued".equals(fKey)) lbl = Labels.t("agents.workloadColQueued", "대기") + " (" + totalQueued + ")";
                else if ("done".equals(fKey)) lbl = Labels.t("agents.workloadColDone", "완료") + " (" + totalDone + ")";
                else lbl = Labels.t("agents.filterAll", "전체") + " (" + totalAll + ")";
                if (!lbl.equals(btn.getAttribute("label"))) btn.setAttribute("label", lbl);
            }
        }
    }

    private void syncColHeader(HTMLElement sec, String colKey, String label, int count) {
        Element th = sec.querySelector("th.workload-col-head[data-workload-col=\"" + colKey + "\"]");
        if (th == null) return;
        setTextIfChanged(th.querySelector(".workload-col-title"), label);
        setTextIfChanged(th.querySelector(".workload-col-count"), String.valueOf(count));
    }

    private static void setTextIfChanged(Element el, String text) {
        if (el == null) return;
        String safe = text == null ? "" : text;
        if (!safe.equals(el.textContent)) {
            el.textContent = safe;
        }
    }

    private void appendWorkloadColHeader(HTMLElement headRow, String colKey, String label, String tone, int count) {
        HTMLElement th = add(headRow, "th", "");
        th.className = "workload-col-head";
        th.setAttribute("scope", "col");
        th.setAttribute("data-workload-col", colKey);
        HTMLElement wrap = add(th, "div", "");
        wrap.className = "workload-col-head-inner";
        Icons.Icon colIcon = WorkloadCol.RUNNING.matches(colKey) ? Icons.BOLT
                : (WorkloadCol.QUEUED.matches(colKey) ? Icons.CLOCK : Icons.CIRCLE_CHECK);
        Icons.inline(wrap, colIcon, "sm");
        add(wrap, "span", label).className = "workload-col-title";
        HTMLElement badge = add(wrap, "span", String.valueOf(count));
        badge.className = "workload-col-count";
        badge.setAttribute("data-tone", tone);
    }

    private HTMLElement createWorkloadMatrixRow(
            String seatId,
            JSONObject wl,
            RowBuckets buckets,
            boolean is24h,
            int rankIndex,
            boolean canMoveUp,
            boolean canMoveDown,
            String lang
    ) {
        HTMLElement tr = (HTMLElement) DomGlobal.document.createElement("tr");
        tr.className = "workload-matrix-row";
        tr.setAttribute("data-seat-workload", seatId);
        tr.addEventListener("dragstart", evt -> {
            if (!orderEditMode) {
                evt.preventDefault();
                return;
            }
            draggingSeatId = seatId;
            tr.classList.add("is-dragging");
        });
        tr.addEventListener("dragover", evt -> {
            if (!orderEditMode || draggingSeatId == null || draggingSeatId.equals(seatId)) return;
            evt.preventDefault();
            tr.classList.add("is-drag-over");
        });
        tr.addEventListener("dragleave", evt -> tr.classList.remove("is-drag-over"));
        tr.addEventListener("drop", evt -> {
            tr.classList.remove("is-drag-over");
            if (!orderEditMode || draggingSeatId == null || draggingSeatId.equals(seatId)) return;
            evt.preventDefault();
            String dragged = draggingSeatId;
            draggingSeatId = null;
            moveCompanionOrderTo(dragged, seatId);
        });
        tr.addEventListener("dragend", evt -> {
            draggingSeatId = null;
            tr.classList.remove("is-dragging");
            NodeList<Element> overs = DomGlobal.document.querySelectorAll(".workload-matrix-row.is-drag-over");
            for (int j = 0; j < overs.length; j++) overs.getAt(j).classList.remove("is-drag-over");
        });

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
        add(seatCode, "span", "").className = "workload-seat-name";
        seatCode.addEventListener("click", evt -> {
            evt.stopPropagation();
            Agents.currentGateway.go("/companions/" + com.google.gwt.http.client.URL.encodePathSegment(seatId) + "?tab=activity");
        });

        HTMLElement rowControls = add(top, "div", "");
        rowControls.className = "workload-row-controls";
        HTMLElement stBadge = add(rowControls, "small", "");
        stBadge.className = "workload-status-badge";

        HTMLElement orderBar = add(rowHead, "div", "");
        orderBar.className = "workload-order-bar";
        HTMLElement orderMeta = add(orderBar, "span", "");
        orderMeta.className = "workload-order-meta";
        HTMLElement dragHandle = add(orderMeta, "span", "⋮⋮");
        dragHandle.className = "workload-drag-handle";
        dragHandle.setAttribute("aria-hidden", "true");
        HTMLElement rankBadge = add(orderMeta, "span", "#" + rankIndex);
        rankBadge.className = "workload-rank-badge";

        HTMLElement orderBtns = add(orderBar, "span", "");
        orderBtns.className = "workload-order-controls";
        HTMLElement upBtn = add(orderBtns, "md-icon-button", "↑");
        upBtn.className = "workload-order-btn";
        upBtn.setAttribute("data-order-action", "up");
        upBtn.setAttribute("data-seat-id", seatId);
        upBtn.addEventListener("click", evt -> {
            evt.stopPropagation();
            moveCompanionOrder(seatId, -1);
        });
        HTMLElement downBtn = add(orderBtns, "md-icon-button", "↓");
        downBtn.className = "workload-order-btn";
        downBtn.setAttribute("data-order-action", "down");
        downBtn.setAttribute("data-seat-id", seatId);
        downBtn.addEventListener("click", evt -> {
            evt.stopPropagation();
            moveCompanionOrder(seatId, 1);
        });

        HTMLElement metaEl = add(rowHead, "div", "");
        metaEl.className = "workload-card-meta";
        HTMLElement descEl = add(rowHead, "p", "");
        descEl.className = "workload-role-desc";

        HTMLElement ratioBlock = add(rowHead, "div", "");
        ratioBlock.className = "workload-ratio-block";

        HTMLElement ratioHead = add(ratioBlock, "div", "");
        ratioHead.className = "workload-ratio-head";
        add(ratioHead, "span", "").className = "workload-ratio-title";
        add(ratioHead, "span", "").className = "workload-ratio-minutes";

        HTMLElement bar = add(ratioBlock, "div", "");
        bar.className = "workload-bar";
        bar.setAttribute("role", "img");
        HTMLElement segC = add(bar, "span", "");
        segC.className = "workload-bar-cases";
        HTMLElement segR = add(bar, "span", "");
        segR.className = "workload-bar-routines";

        HTMLElement ratioLegend = add(ratioBlock, "div", "");
        ratioLegend.className = "workload-ratio-legend";
        HTMLElement caseItem = add(ratioLegend, "span", "");
        caseItem.className = "workload-ratio-item";
        caseItem.setAttribute("data-kind", "case");
        HTMLElement caseDot = add(caseItem, "span", "");
        caseDot.className = "workload-ratio-dot is-case";
        caseDot.setAttribute("aria-hidden", "true");
        add(caseItem, "span", "").className = "workload-ratio-text";

        HTMLElement routineItem = add(ratioLegend, "span", "");
        routineItem.className = "workload-ratio-item";
        routineItem.setAttribute("data-kind", "routine");
        HTMLElement routineDot = add(routineItem, "span", "");
        routineDot.className = "workload-ratio-dot is-routine";
        routineDot.setAttribute("aria-hidden", "true");
        add(routineItem, "span", "").className = "workload-ratio-text";

        HTMLElement ratioEmpty = add(ratioBlock, "div", "");
        ratioEmpty.className = "workload-ratio-empty";
        ratioEmpty.setAttribute("hidden", "");

        updateRowHeadInPlace(tr, seatId, wl, is24h, rankIndex, canMoveUp, canMoveDown, lang, true);

        createWorkloadMatrixCell(tr, seatId, WorkloadCol.QUEUED.wire(), buckets.upcomingItems, buckets.upcomingTotal, lang);
        createWorkloadMatrixCell(tr, seatId, WorkloadCol.RUNNING.wire(), buckets.currentItems, buckets.currentItems.size(), lang);
        createWorkloadMatrixCell(tr, seatId, WorkloadCol.DONE.wire(), buckets.recentItems, buckets.recentTotal, lang);
        return tr;
    }

    private void updateWorkloadMatrixRowInPlace(
            HTMLElement tr,
            String seatId,
            JSONObject wl,
            RowBuckets buckets,
            boolean is24h,
            int rankIndex,
            boolean canMoveUp,
            boolean canMoveDown,
            String lang
    ) {
        updateRowHeadInPlace(tr, seatId, wl, is24h, rankIndex, canMoveUp, canMoveDown, lang, false);
        updateWorkloadMatrixCellInPlace(tr, seatId, WorkloadCol.QUEUED.wire(), buckets.upcomingItems, buckets.upcomingTotal, lang);
        updateWorkloadMatrixCellInPlace(tr, seatId, WorkloadCol.RUNNING.wire(), buckets.currentItems, buckets.currentItems.size(), lang);
        updateWorkloadMatrixCellInPlace(tr, seatId, WorkloadCol.DONE.wire(), buckets.recentItems, buckets.recentTotal, lang);
    }

    private static String buildWorkloadDescription(JSONObject wl) {
        String resp = str(wl, "responsibility").trim();
        if (resp.isEmpty()) resp = str(wl, "description").trim();
        if (!resp.isEmpty()) return resp;
        List<JSONValue> current = values(wl, "current_work");
        if (!current.isEmpty() && current.get(0).isObject() != null) {
            String title = str(current.get(0).isObject(), "title").trim();
            if (!title.isEmpty()) {
                return Labels.t("agents.workloadContextRunning", "수행 중: {0}", title);
            }
        }
        int activeRoutines = (int) num(wl, "active_routines_count");
        if (activeRoutines > 0) {
            return Labels.t("agents.workloadContextRoutines", "활성 루틴 {0}건 담당", String.valueOf(activeRoutines));
        }
        int upcomingCount = (int) num(wl, "upcoming_total");
        if (upcomingCount <= 0) upcomingCount = values(wl, "upcoming_work").size();
        if (upcomingCount > 0) {
            return Labels.t("agents.workloadContextScheduled", "예정된 작업 {0}건 대기 중", String.valueOf(upcomingCount));
        }
        String archetype = str(wl, "archetype_id").trim();
        if (!archetype.isEmpty()) {
            return Labels.t("agents.workloadContextRole", "담당 역할: {0}", archetype);
        }
        return Labels.t("agents.workloadContextIdle", "대기 중인 작업 없음");
    }

    private void updateRowHeadInPlace(
            HTMLElement tr,
            String seatId,
            JSONObject wl,
            boolean is24h,
            int rankIndex,
            boolean canMoveUp,
            boolean canMoveDown,
            String lang,
            boolean force
    ) {
        String delegateName = str(wl, "delegate");
        String modelName = str(wl, "model");
        String status = str(wl, "status");
        int casesCount = (int) num(wl, is24h ? "cases_count_24h" : "cases_count_7d");
        int routinesCount = (int) num(wl, is24h ? "routines_count_24h" : "routines_count_7d");
        int activeMinutes = (int) num(wl, is24h ? "active_minutes_24h" : "active_minutes_7d");

        String displayName = str(wl, "display_name").isEmpty() ? seatId : str(wl, "display_name");
        String roleDesc = buildWorkloadDescription(wl);
        String headSig = displayName + "|" + status + "|" + delegateName + "|" + modelName + "|" + roleDesc + "|"
                + casesCount + "|" + routinesCount + "|" + activeMinutes + "|"
                + rankIndex + "|" + orderEditMode + "|" + canMoveUp + "|" + canMoveDown + "|" + lang;
        if (!force && headSig.equals(lastRowHeadSignatures.get(seatId))) {
            return;
        }
        lastRowHeadSignatures.put(seatId, headSig);
        setTextIfChanged(tr.querySelector(".workload-seat-name"), " " + displayName);
        if (orderEditMode) tr.setAttribute("draggable", "true");
        else tr.removeAttribute("draggable");
        Element dragHandle = tr.querySelector(".workload-drag-handle");
        if (dragHandle != null) {
            dragHandle.setAttribute("title", Labels.t("agents.workloadOrderDragHint", "드래그하거나 화살표로 순서 변경"));
        }
        setTextIfChanged(tr.querySelector(".workload-rank-badge"), "#" + rankIndex);

        tr.setAttribute("data-workload-status", status);

        String statusTone = "running".equals(status) ? "active" : ("scheduled".equals(status) ? "done" : "neutral");
        String statusText = "running".equals(status)
                ? Labels.t("agents.workloadStatusRunning", "실행 중")
                : ("scheduled".equals(status)
                        ? Labels.t("agents.workloadStatusScheduled", "예약 있음")
                        : Labels.t("agents.workloadStatusIdle", "유휴"));

        Element stBadge = tr.querySelector(".workload-status-badge");
        if (stBadge != null) {
            setTextIfChanged(stBadge, statusText);
            stBadge.setAttribute("data-tone", statusTone);
        }

        Element upBtn = tr.querySelector(".workload-order-btn[data-order-action=\"up\"]");
        if (upBtn != null) {
            upBtn.setAttribute("aria-label", Labels.t("agents.workloadOrderMoveUp", "{0} 위로 이동", displayName));
            upBtn.setAttribute("title", Labels.t("agents.workloadOrderMoveUp", "{0} 위로 이동", displayName));
            jsinterop.base.Js.asPropertyMap(upBtn).set("disabled", !canMoveUp);
            if (canMoveUp) upBtn.removeAttribute("disabled");
            else upBtn.setAttribute("disabled", "");
        }
        Element downBtn = tr.querySelector(".workload-order-btn[data-order-action=\"down\"]");
        if (downBtn != null) {
            downBtn.setAttribute("aria-label", Labels.t("agents.workloadOrderMoveDown", "{0} 아래로 이동", displayName));
            downBtn.setAttribute("title", Labels.t("agents.workloadOrderMoveDown", "{0} 아래로 이동", displayName));
            jsinterop.base.Js.asPropertyMap(downBtn).set("disabled", !canMoveDown);
            if (canMoveDown) downBtn.removeAttribute("disabled");
            else downBtn.setAttribute("disabled", "");
        }

        String metaText = delegateName + (modelName.isEmpty() ? "" : (" · " + modelName));
        Element metaEl = tr.querySelector(".workload-card-meta");
        if (metaEl != null) {
            setTextIfChanged(metaEl, metaText);
            if (metaText.isEmpty()) metaEl.setAttribute("hidden", "");
            else metaEl.removeAttribute("hidden");
        }

        Element descEl = tr.querySelector(".workload-role-desc");
        if (descEl != null) {
            setTextIfChanged(descEl, roleDesc);
            descEl.setAttribute("title", roleDesc);
            if (roleDesc.isEmpty()) descEl.setAttribute("hidden", "");
            else descEl.removeAttribute("hidden");
        }

        int totalCount = casesCount + routinesCount;
        int casePct = totalCount > 0 ? (int) Math.round((casesCount * 100.0) / totalCount) : 0;
        int routinePct = totalCount > 0 ? (100 - casePct) : 0;
        String ratioState = totalCount == 0
                ? "empty"
                : (routinesCount == 0 ? "cases-only" : (casesCount == 0 ? "routines-only" : "mixed"));

        Element ratioBlock = tr.querySelector(".workload-ratio-block");
        if (ratioBlock != null) ratioBlock.setAttribute("data-ratio-state", ratioState);
        setTextIfChanged(tr.querySelector(".workload-ratio-title"), Labels.t("agents.workloadRatioLabel", "케이스 · 루틴 비율"));
        Element minutesEl = tr.querySelector(".workload-ratio-minutes");
        if (minutesEl != null) {
            if (activeMinutes > 0) {
                setTextIfChanged(minutesEl, Labels.t("agents.workloadMinutes", "누적 {0}분", String.valueOf(activeMinutes)));
                minutesEl.removeAttribute("hidden");
            } else {
                setTextIfChanged(minutesEl, "");
                minutesEl.setAttribute("hidden", "");
            }
        }

        Element barEl = tr.querySelector(".workload-bar");
        if (barEl != null) {
            barEl.setAttribute("data-ratio-state", ratioState);
            barEl.setAttribute(
                    "aria-label",
                    totalCount > 0
                            ? Labels.t("agents.workloadRatioAria", "케이스 {0}건({1}%), 루틴 {2}건({3}%)",
                                    String.valueOf(casesCount), String.valueOf(casePct),
                                    String.valueOf(routinesCount), String.valueOf(routinePct))
                            : Labels.t("agents.workloadRatioEmpty", "선택 기간 내 활동 없음")
            );
        }
        Element segC = tr.querySelector(".workload-bar-cases");
        if (segC instanceof HTMLElement) {
            ((HTMLElement) segC).style.setProperty("width", casePct + "%");
        }
        Element segR = tr.querySelector(".workload-bar-routines");
        if (segR instanceof HTMLElement) {
            ((HTMLElement) segR).style.setProperty("width", routinePct + "%");
        }

        Element legendEl = tr.querySelector(".workload-ratio-legend");
        Element emptyEl = tr.querySelector(".workload-ratio-empty");
        if (totalCount > 0) {
            if (legendEl != null) legendEl.removeAttribute("hidden");
            if (emptyEl != null) emptyEl.setAttribute("hidden", "");
            setTextIfChanged(
                    tr.querySelector(".workload-ratio-item[data-kind=\"case\"] .workload-ratio-text"),
                    Labels.t("agents.workloadRatioCaseItem", "케이스 {0}건 ({1}%)", String.valueOf(casesCount), String.valueOf(casePct))
            );
            setTextIfChanged(
                    tr.querySelector(".workload-ratio-item[data-kind=\"routine\"] .workload-ratio-text"),
                    Labels.t("agents.workloadRatioRoutineItem", "루틴 {0}건 ({1}%)", String.valueOf(routinesCount), String.valueOf(routinePct))
            );
        } else {
            if (legendEl != null) legendEl.setAttribute("hidden", "");
            if (emptyEl != null) {
                setTextIfChanged(emptyEl, Labels.t("agents.workloadRatioEmpty", "선택 기간 내 활동 없음"));
                emptyEl.removeAttribute("hidden");
            }
        }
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
     * CASE-NERV-1251: Delegates per-row deduplication across status buckets to the single-source-of-truth
     * {@link WorkloadModel#deduplicateBucketsJson(String)} (priority: running > done > queued).
     */
    private static RowBuckets deduplicateRowBuckets(JSONObject wl) {
        String rawJson = wl != null ? wl.toString() : "{}";
        JSONValue parsed = JSONParser.parseStrict(WorkloadModel.deduplicateBucketsJson(rawJson));
        JSONObject res = parsed != null ? parsed.isObject() : null;
        if (res == null) {
            return new RowBuckets(new ArrayList<>(), new ArrayList<>(), new ArrayList<>(), 0, 0);
        }
        List<JSONObject> upcomingItems = toJsonObjects(values(res, "upcomingItems"));
        List<JSONObject> currentItems = toJsonObjects(values(res, "currentItems"));
        List<JSONObject> recentItems = toJsonObjects(values(res, "recentItems"));
        int upcomingTotal = Math.max(upcomingItems.size(), (int) num(res, "upcomingTotal"));
        int recentTotal = Math.max(recentItems.size(), (int) num(res, "recentTotal"));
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
        JSONArray arr = new JSONArray();
        for (int i = 0; i < cellItems.size(); i++) {
            arr.set(i, cellItems.get(i));
        }
        String sig = WorkloadModel.cellSignatureJson(arr.toString());
        return sig != null ? sig : "";
    }

    private static String colLabelFor(String colKey) {
        return "running".equals(colKey)
                ? Labels.t("agents.workloadColRunning", "진행 중")
                : ("queued".equals(colKey)
                        ? Labels.t("agents.workloadColQueued", "대기")
                        : Labels.t("agents.workloadColDone", "완료"));
    }

    private void createWorkloadMatrixCell(HTMLElement tr, String seatId, String colKey, List<JSONObject> cellItems, int totalCount, String lang) {
        HTMLElement td = add(tr, "td", "");
        td.className = "workload-cell is-col-" + colKey;
        td.setAttribute("data-workload-col", colKey);
        td.setAttribute("data-workload-col-label", colLabelFor(colKey));
        final String deckKey = seatId + ":" + colKey;
        String renderSig = buildRenderedCellSignature(cellItems, totalCount, expandedWorkloadDecks.contains(deckKey), lang);
        String outSig = buildCellOutputSignature(seatId, colKey, cellItems);
        lastRenderedCellSignatures.put(deckKey, renderSig);
        lastCellOutputSignatures.put(deckKey, outSig);
        populateWorkloadMatrixCell(td, seatId, colKey, cellItems, totalCount, false);
    }

    private void updateWorkloadMatrixCellInPlace(HTMLElement tr, String seatId, String colKey, List<JSONObject> cellItems, int totalCount, String lang) {
        Element cellEl = tr.querySelector(":scope > td.workload-cell[data-workload-col=\"" + colKey + "\"]");
        if (!(cellEl instanceof HTMLElement)) return;
        HTMLElement td = (HTMLElement) cellEl;
        String colLabel = colLabelFor(colKey);
        if (!colLabel.equals(td.getAttribute("data-workload-col-label"))) {
            td.setAttribute("data-workload-col-label", colLabel);
        }
        final String deckKey = seatId + ":" + colKey;
        String renderSig = buildRenderedCellSignature(cellItems, totalCount, expandedWorkloadDecks.contains(deckKey), lang);
        String outSig = buildCellOutputSignature(seatId, colKey, cellItems);
        if (renderSig.equals(lastRenderedCellSignatures.get(deckKey))) {
            if (!outSig.equals(lastCellOutputSignatures.get(deckKey))) {
                lastCellOutputSignatures.put(deckKey, outSig);
                patchWorkloadCellOutputsInPlace(td, seatId, colKey, cellItems);
            }
            return;
        }
        lastRenderedCellSignatures.put(deckKey, renderSig);
        lastCellOutputSignatures.put(deckKey, outSig);
        populateWorkloadMatrixCell(td, seatId, colKey, cellItems, totalCount, false);
    }

    private static String buildRenderedCellSignature(List<JSONObject> cellItems, int totalCount, boolean expanded, String lang) {
        int displayTotal = Math.max(cellItems == null ? 0 : cellItems.size(), totalCount);
        return workloadCellSignature(cellItems) + "|tot=" + displayTotal + "|exp=" + (expanded ? "1" : "0") + "|lang=" + lang;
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
                String lang = Agents.currentGateway.getLang();
                lastRenderedCellSignatures.put(deckKey, buildRenderedCellSignature(cellItems, totalCount, true, lang == null ? "ko" : lang));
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
                    String lang = Agents.currentGateway.getLang();
                    lastRenderedCellSignatures.put(deckKey, buildRenderedCellSignature(cellItems, totalCount, false, lang == null ? "ko" : lang));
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
                    String lang = Agents.currentGateway.getLang();
                    lastRenderedCellSignatures.put(deckKey, buildRenderedCellSignature(cellItems, totalCount, false, lang == null ? "ko" : lang));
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
        String mode = WorkloadModel.cardModeByFields(colKey, str(item, "status"), str(item, "kind"));
        return mode != null && !mode.isEmpty() ? mode : WorkloadCol.DONE.wire();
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
                Agents.currentGateway.go("/cases/" + com.google.gwt.http.client.URL.encodePathSegment(id));
            } else if (!id.isEmpty()) {
                Agents.currentGateway.go("/work/routines/" + com.google.gwt.http.client.URL.encodePathSegment(id));
            } else {
                Agents.currentGateway.go("/work/routines");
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
        HTMLElement kindBadge = add(idCluster, "span", "");
        kindBadge.className = "workload-kind-tag has-fa-icon";
        kindBadge.setAttribute("data-work-kind", workKind.wire());
        kindBadge.setAttribute("data-tone", WorkloadCol.RUNNING.matches(cardMode) ? "active" : ("error".equals(cardMode) ? "error" : (workKind == WorkKind.ROUTINE ? "done" : "neutral")));
        Icons.inline(kindBadge, workKind == WorkKind.ROUTINE ? Icons.ARROWS_ROTATE : Icons.FOLDER_OPEN, "xs");
        add(kindBadge, "span", kindLabel);
        if (!id.isEmpty()) {
            add(idCluster, "code", id).className = "workload-kcard-id";
        }

        String stateLabel;
        String stateTone;
        Icons.Icon stateIcon;
        if (WorkloadCol.RUNNING.matches(cardMode)) {
            stateLabel = Labels.t("agents.workloadStatusRunning", "실행 중");
            stateTone = "active";
            stateIcon = Icons.BOLT;
        } else if ("error".equals(cardMode)) {
            stateLabel = Labels.t("agents.workloadOutcomeError", "오류");
            stateTone = "error";
            stateIcon = Icons.TRIANGLE_EXCLAMATION;
        } else if (WorkloadCol.QUEUED.matches(cardMode)) {
            stateLabel = Labels.t("agents.workloadOutcomeQueued", "대기");
            stateTone = "warn";
            stateIcon = Icons.CLOCK;
        } else {
            stateLabel = Labels.t("agents.workloadOutcomeDone", "완료");
            stateTone = "done";
            stateIcon = Icons.CIRCLE_CHECK;
        }
        HTMLElement stTag = add(topRow, "span", "");
        stTag.className = "workload-kcard-state has-fa-icon";
        stTag.setAttribute("data-tone", stateTone);
        Icons.inline(stTag, stateIcon, "xs");
        add(stTag, "span", stateLabel);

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

        String seatId = "";
        Element rowEl = card.closest("tr[data-seat-workload]");
        if (rowEl != null) {
            String attr = rowEl.getAttribute("data-seat-workload");
            if (attr != null) seatId = attr;
        }
        String outputSnippet = WorkloadCol.RUNNING.matches(cardMode) ? resolveItemOutputSnippet(seatId, item) : "";
        card.setAttribute("data-has-output", outputSnippet.isEmpty() ? "false" : "true");
        if (!outputSnippet.isEmpty()) {
            HTMLElement outDiv = add(card, "div", outputSnippet);
            outDiv.className = "workload-kcard-output";
            outDiv.title = outputSnippet;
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

    private void indexActiveRunOutputs(List<JSONValue> activeRuns) {
        activeRunOutputBySeatAndId.clear();
        activeRunSingleOutputBySeat.clear();
        Map<String, Integer> seatCounts = new HashMap<>();
        for (JSONValue rv : activeRuns) {
            JSONObject run = rv.isObject();
            if (run == null) continue;
            String sid = str(run, "seat_id").trim();
            String rawOut = str(run, "latest_output").trim();
            if (rawOut.isEmpty()) rawOut = str(run, "output_headline").trim();
            if (sid.isEmpty() || rawOut.isEmpty()) continue;
            int cnt = seatCounts.containsKey(sid) ? seatCounts.get(sid) + 1 : 1;
            seatCounts.put(sid, cnt);
            if (cnt == 1) activeRunSingleOutputBySeat.put(sid, rawOut);
            else activeRunSingleOutputBySeat.remove(sid);
            String cid = str(run, "case_id").trim();
            String tid = str(run, "task_id").trim();
            String rid = str(run, "run_id").trim();
            if (!cid.isEmpty()) activeRunOutputBySeatAndId.put(sid + "|" + cid, rawOut);
            if (!tid.isEmpty()) {
                activeRunOutputBySeatAndId.put(sid + "|" + tid, rawOut);
                if (tid.startsWith("routine:")) {
                    activeRunOutputBySeatAndId.put(sid + "|" + tid.substring("routine:".length()), rawOut);
                }
            }
            if (!rid.isEmpty()) activeRunOutputBySeatAndId.put(sid + "|" + rid, rawOut);
        }
    }

    private String resolveItemOutputSnippet(String seatId, JSONObject item) {
        if (item == null) return "";
        String raw = str(item, "latest_output").trim();
        if (raw.isEmpty()) raw = str(item, "output_preview").trim();
        if (raw.isEmpty()) raw = str(item, "output_headline").trim();
        if (raw.isEmpty() && seatId != null && !seatId.isEmpty()) {
            String id = str(item, "id").trim();
            String matched = activeRunOutputBySeatAndId.get(seatId + "|" + id);
            if (matched == null || matched.isEmpty()) matched = activeRunSingleOutputBySeat.get(seatId);
            if (matched != null) raw = matched;
        }
        return normalizeWorkloadOutputSnippet(raw);
    }

    private String buildCellOutputSignature(String seatId, String colKey, List<JSONObject> cellItems) {
        if (!WorkloadCol.RUNNING.matches(colKey) || cellItems == null || cellItems.isEmpty()) return "";
        StringBuilder sb = new StringBuilder();
        for (int i = 0; i < cellItems.size(); i++) {
            JSONObject it = cellItems.get(i);
            if (i > 0) sb.append('|');
            sb.append(str(it, "id")).append(':').append(resolveItemOutputSnippet(seatId, it));
        }
        return sb.toString();
    }

    private void patchWorkloadCellOutputsInPlace(HTMLElement td, String seatId, String colKey, List<JSONObject> cellItems) {
        if (!WorkloadCol.RUNNING.matches(colKey) || td == null || cellItems == null || cellItems.isEmpty()) return;
        NodeList<Element> cards = td.querySelectorAll(".workload-kcard");
        for (int i = 0; i < cards.getLength() && i < cellItems.size(); i++) {
            Element cardEl = cards.getAt(i);
            if (!(cardEl instanceof HTMLElement)) continue;
            HTMLElement card = (HTMLElement) cardEl;
            String snippet = resolveItemOutputSnippet(seatId, cellItems.get(i));
            Element existing = card.querySelector(".workload-kcard-output");
            if (!snippet.isEmpty()) {
                card.setAttribute("data-has-output", "true");
                HTMLElement outEl;
                if (existing instanceof HTMLElement) {
                    outEl = (HTMLElement) existing;
                } else {
                    outEl = (HTMLElement) DomGlobal.document.createElement("div");
                    outEl.className = "workload-kcard-output";
                    Element anchor = card.querySelector(".workload-kcard-meta");
                    if (anchor == null) anchor = card.querySelector(".workload-deck-footer");
                    if (anchor != null && anchor.parentElement == card) card.insertBefore(outEl, anchor);
                    else card.appendChild(outEl);
                }
                setTextIfChanged(outEl, snippet);
                if (!snippet.equals(outEl.title)) outEl.title = snippet;
            } else {
                card.setAttribute("data-has-output", "false");
                if (existing != null) existing.remove();
            }
        }
    }

    private static String normalizeWorkloadOutputSnippet(String raw) {
        if (raw == null || raw.isEmpty()) return "";
        String res = WorkloadModel.normalizeOutputSnippet(raw);
        return res != null ? res : "";
    }

    private static String compactIsoStamp(String iso) {
        if (iso == null || iso.isEmpty()) return "";
        String res = WorkloadModel.compactIsoStamp(iso);
        return res != null ? res : "";
    }
}
