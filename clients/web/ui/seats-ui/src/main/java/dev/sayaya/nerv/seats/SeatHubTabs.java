package dev.sayaya.nerv.seats;

import com.google.gwt.http.client.URL;
import com.google.gwt.json.client.JSONObject;
import com.google.gwt.json.client.JSONValue;
import dev.sayaya.nerv.bridge.Host;
import dev.sayaya.nerv.components.Icons;
import dev.sayaya.nerv.components.Labels;
import elemental2.dom.DomGlobal;
import elemental2.dom.Element;
import elemental2.dom.HTMLElement;
import jsinterop.base.Js;

import java.util.ArrayList;
import java.util.List;

import static dev.sayaya.nerv.components.View.*;

/**
 * Unified 5-tab detail hub for a single Companion (Seat):
 *   1. activity — Real-time runs, runtime state, active sessions
 *   2. memory   — Long-term principles, corrections, episodes & maturity
 *   3. work     — Assigned cases, routines and runs
 *   4. config   — Profile, runtime/model, R&R, instructions, remote publish & editor
 *   5. cost     — Active memory token usage, runtime model context & cost telemetry link
 */
final class SeatHubTabs {
    private SeatHubTabs() {}

    static String normalizeTab(String raw, boolean editRouteOpen) {
        if (editRouteOpen) return "config";
        if (raw == null) return "config";
        String k = raw.trim().toLowerCase();
        switch (k) {
            case "activity":
            case "runs":
            case "runtime":
                return "activity";
            case "memory":
            case "dossier":
                return "memory";
            case "routines":
            case "work":
                return "work";
            case "cost":
            case "metrics":
                return "cost";
            case "config":
            case "settings":
            case "edit":
            default:
                return "config";
        }
    }

    static String readTabFromUrl() {
        String search = DomGlobal.window.location.search;
        if (search == null || search.length() <= 1) return "";
        String q = search.startsWith("?") ? search.substring(1) : search;
        for (String pair : q.split("&")) {
            int eq = pair.indexOf('=');
            if (eq <= 0) continue;
            String k = URL.decodeQueryString(pair.substring(0, eq));
            if ("tab".equals(k)) {
                return URL.decodeQueryString(pair.substring(eq + 1));
            }
        }
        return "";
    }

    static void renderHubTabBar(HTMLElement holder, String seatId, String activeTab) {
        HTMLElement tabs = (HTMLElement) DomGlobal.document.createElement("md-tabs");
        tabs.id = "seat-hub-tabs";
        tabs.className = "seat-hub-tabs";
        String[][] defs = new String[][]{
                {"activity", Labels.t("seats.hub.tabActivity", "실시간 활동"), Labels.t("seats.hub.tabActivityShort", "활동")},
                {"memory", Labels.t("seats.hub.tabMemory", "장기 기억"), Labels.t("seats.hub.tabMemoryShort", "기억")},
                {"work", Labels.t("seats.hub.tabWork", "업무"), Labels.t("seats.hub.tabWorkShort", "업무")},
                {"config", Labels.t("seats.hub.tabConfig", "설정"), Labels.t("seats.hub.tabConfigShort", "설정")},
                {"cost", Labels.t("seats.hub.tabCost", "비용 · 토큰"), Labels.t("seats.hub.tabCostShort", "비용")}
        };
        for (int i = 0; i < defs.length; i++) {
            String key = defs[i][0];
            String fullLabel = defs[i][1];
            String shortLabel = defs[i][2];
            HTMLElement tab = add(tabs, "md-primary-tab", "");
            add(tab, "span", shortLabel).className = "seat-tab-label";
            tab.id = "seat-tab-" + key;
            tab.setAttribute("data-seat-hub-tab", key);
            tab.setAttribute("aria-controls", "seat-hub-body");
            tab.setAttribute("aria-label", fullLabel);
            tab.title = fullLabel;
            if (key.equals(activeTab)) {
                tab.setAttribute("active", "");
            }
        }
        tabs.addEventListener("change", evt -> {
            Object active = Js.asPropertyMap(tabs).get("activeTab");
            if (!(active instanceof Element)) return;
            String picked = ((Element) active).getAttribute("data-seat-hub-tab");
            if (picked == null || picked.isEmpty() || picked.equals(normalizeTab(readTabFromUrl(), DomGlobal.window.location.pathname.endsWith("/edit")))) return;
            // MD3 restores the previous selection when its change is cancelled.
            if (DomGlobal.document.body.classList.contains("has-dirty-form")) evt.preventDefault();
            Seats.currentGateway.go("/companions/" + URL.encodePathSegment(seatId) + "?tab=" + picked);
        });
        createScrollableTabShell(holder, tabs);
    }

    static void selectTab(HTMLElement container, String key) {
        Element tabBar = "MD-TABS".equalsIgnoreCase(container.tagName) ? container : container.querySelector("#seat-hub-tabs");
        if (tabBar == null) return;
        Element selected = tabBar.querySelector("#seat-tab-" + key);
        if (selected == null) return;
        if (Js.asPropertyMap(tabBar).get("activeTab") != selected) {
            Js.asPropertyMap(tabBar).set("activeTab", selected);
        }
        syncScrollableTabs(tabBar);
    }

    static void renderActivityTab(HTMLElement holder, JSONObject payload, String seatId) {
        HTMLElement sec = add(holder, "section", "");
        sec.className = "flow-panel seat-hub-panel";
        HTMLElement head = add(sec, "header", "");
        head.className = "panel-head";
        add(head, "h3", Labels.t("seats.hub.tabActivity", "실시간 활동"));
        actionWithIcon(head, Labels.t("seats.hub.openSwimlane", "업무 스윔레인 보드"),
                () -> Seats.currentGateway.go("/agents"), false, Icons.BOLT, false);

        JSONObject rtObj = obj(obj(payload, "seat_runtime_states"), seatId);
        String rtState = resolveSeatRuntimeState(payload, seatId, "");
        field(sec, Labels.t("seats.hub.runtimeState", "현재 상태"), agentRuntimeLabel(rtState));
        if (rtObj != null && !str(rtObj, "workdir").isEmpty()) {
            field(sec, Labels.t("seats.currentDir", "현재 실행 경로"), str(rtObj, "workdir"));
        }

        List<JSONObject> seatRuns = new ArrayList<>();
        for (JSONValue rv : values(payload, "active_runs")) {
            JSONObject ro = rv == null ? null : rv.isObject();
            if (ro != null && seatId.equals(str(ro, "seat_id"))) seatRuns.add(ro);
        }
        if (seatRuns.isEmpty()) {
            add(sec, "p", Labels.t("seats.hub.noActiveRuns", "현재 진행 중인 실행 턴이 없습니다.")).className = "panel-sub";
        } else {
            HTMLElement list = add(sec, "div", "");
            list.className = "seat-hub-run-list";
            for (JSONObject run : seatRuns) {
                String cid = str(run, "case_id");
                String sess = str(run, "session_id");
                HTMLElement item = add(list, "div", "");
                item.className = "seat-hub-run-item";
                add(item, "strong", cid.isEmpty() ? Labels.t("seats.hub.interactiveTurn", "대화 세션") : cid);
                if (!sess.isEmpty()) add(item, "code", sess);
                if (!cid.isEmpty()) {
                    actionWithIcon(item, Labels.t("seats.hub.openCase", "케이스 보기"),
                            () -> Seats.currentGateway.go("/cases/" + URL.encodePathSegment(cid)), false, Icons.ARROW_RIGHT, true);
                }
            }
        }
    }

    private static String memoryText(String key) {
        return Labels.t("seats.memory." + key, key);
    }

    private static void renderPreferences(HTMLElement sec, JSONObject payload, String id) {
        JSONObject m = obj(obj(payload, "seat_memory"), id);
        String status = m == null ? "restricted" : str(m, "status");
        HTMLElement panel = add(sec, "section", "");
        panel.className = "dossier-panel";
        field(panel, memoryText("title"), memoryText(status));
        if ("unsupported".equals(status) || "restricted".equals(status)) return;
        if (bool(m, "defaulted")) add(panel, "p", memoryText("defaulted")).className = "panel-sub";
        String pref = str(m, "preference");
        if (!pref.isEmpty()) field(panel, memoryText("saved"), memoryText(pref));
        add(panel, "p", memoryText("scope")).className = "panel-sub";
        boolean codex = "codex".equals(str(m, "provider"));
        if (codex) {
            field(panel, memoryText("request"), memoryText(bool(m, "native") ? "requested" : "disabled"));
            String probe = str(m, "runtime");
            field(panel, memoryText("native"), memoryText(probe.isEmpty() ? "disabled" : probe));
            String summary = str(m, "summary");
            if (!summary.isEmpty()) field(panel, memoryText("summary"), memoryText("summary_" + summary));
            String checked = str(m, "checked_at");
            if (!checked.isEmpty()) field(panel, memoryText("checked"), checked);
        }
        add(panel, "p", memoryText(codex ? "codex" : "agy")).className = "panel-sub";
        if (!bool(payload, "can_manage_workspace_seats")) {
            add(panel, "p", memoryText("admin")).className = "panel-sub";
            return;
        }
        HTMLElement actions = add(panel, "div", "");
        actions.className = "actions";
        boolean on = bool(m, "enabled");
        memoryAction(actions, id, on ? "disable" : "enable");
        if (on) {
            for (String op : new String[]{"brief", "tests", "marker"}) memoryAction(actions, id, op);
            if (codex) memoryAction(actions, id, bool(m, "native") ? "native_off" : "native_on");
        }
        if (on || !pref.isEmpty()) memoryAction(actions, id, "delete");
    }

    private static void memoryAction(HTMLElement panel, String id, String op) {
        action(panel, memoryText(op), () -> {
            if (!"delete".equals(op) || DomGlobal.window.confirm(memoryText("confirm"))) Seats.currentGateway.changeSeatMemory(id, op);
        }, false);
    }

    static void renderMemoryTab(HTMLElement holder, JSONObject payload, String seatId, String seatZone, boolean canOperate) {
        HTMLElement sec = add(holder, "section", "");
        sec.className = "flow-panel seat-hub-panel";
        HTMLElement head = add(sec, "header", "");
        head.className = "panel-head";
        add(head, "h3", Labels.t("seats.hub.tabMemory", "장기 기억"));
        if (canOperate) {
            actionWithIcon(head, Labels.t("seats.s030", "업무 기록 정리"),
                    () -> Seats.currentGateway.dreamSeat(seatId, seatZone), false, Icons.LIGHTBULB, false);
        }

        renderPreferences(sec, payload, seatId);
        JSONObject dos = obj(obj(payload, "dossiers"), seatId);
        if (dos == null) {
            add(sec, "p", Labels.t("seats.hub.noDossier", "축적된 장기 기억(RoleDossier)이 아직 없습니다.")).className = "panel-sub";
            return;
        }
        List<JSONValue> principles = values(dos, "principles");
        List<JSONValue> corrections = values(dos, "corrections");
        List<JSONValue> episodes = values(dos, "episodes");
        String maturity = str(obj(dos, "maturity"), "level");
        field(sec, Labels.t("seats.hub.maturityLevel", "성숙도 등급"), maturity.isEmpty() ? "—" : maturity);
        field(sec, Labels.t("seats.hub.memorySummary", "기억 항목"),
                Labels.t("seats.hub.memoryCounts", "원칙 {0}건 · 교정 {1}건 · 에피소드 {2}건",
                        String.valueOf(principles.size()), String.valueOf(corrections.size()), String.valueOf(episodes.size())));
        if (!principles.isEmpty()) {
            HTMLElement ul = add(sec, "ul", "");
            ul.className = "seat-hub-memory-list";
            int shown = 0;
            for (JSONValue pv : principles) {
                JSONObject po = pv == null ? null : pv.isObject();
                if (po == null) continue;
                String text = str(po, "text");
                if (text.isEmpty()) text = str(po, "statement");
                if (!text.isEmpty()) {
                    add(ul, "li", text);
                    if (++shown >= 8) break;
                }
            }
        }
    }

    static void renderCostTab(HTMLElement holder, JSONObject payload, JSONObject seatRow, String seatId) {
        HTMLElement sec = add(holder, "section", "");
        sec.className = "flow-panel seat-hub-panel";
        HTMLElement head = add(sec, "header", "");
        head.className = "panel-head";
        add(head, "h3", Labels.t("seats.hub.tabCost", "비용 · 토큰"));
        actionWithIcon(head, Labels.t("seats.hub.openCost", "비용 · 품질 분석"),
                () -> Seats.currentGateway.go("/cost"), false, Icons.CLOCK, false);

        JSONObject dos = obj(obj(payload, "dossiers"), seatId);
        int activeTokens = dos == null ? 0 : (int) num(dos, "active_tokens");
        String delegateName = seatRow == null ? "" : str(seatRow, "delegate");
        String modelName = seatRow == null ? "" : str(seatRow, "model");
        String runtimeModel = delegateName.isEmpty()
                ? (modelName.isEmpty() ? "—" : modelName)
                : (modelName.isEmpty() ? delegateName : (delegateName + " · " + modelName));

        HTMLElement kpi = add(sec, "div", "");
        kpi.className = "seat-hub-kpi-grid";
        kpiCell(kpi, Labels.t("seats.hub.activeTokens", "활성 기억 토큰"), String.valueOf(activeTokens));
        kpiCell(kpi, Labels.t("seats.hub.runtimeModel", "런타임 · 모델"), runtimeModel);
        add(sec, "p", Labels.t("seats.hub.costGuide", "상세 기간별 토큰 사용량과 비용 추이는 비용 · 품질 분석에서 확인할 수 있습니다.")).className = "panel-sub";
    }

    private static void kpiCell(HTMLElement grid, String label, String val) {
        HTMLElement cell = add(grid, "div", "");
        cell.className = "inbox-summary-cell";
        add(cell, "span", label);
        add(cell, "strong", val);
    }
}
