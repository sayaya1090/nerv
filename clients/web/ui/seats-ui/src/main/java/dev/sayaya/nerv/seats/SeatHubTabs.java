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
 *   2. memory   — RoleDossier long-term principles, corrections, episodes
 *   3. work — Assigned cases, routines and runs
 *   4. config   — Profile, runtime/model, R&R, instructions, remote publish & editor
 *   5. cost     — Maturity progress, token usage & cost telemetry link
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

    static void renderLiveTeamStrip(HTMLElement holder, JSONObject payload) {
        List<JSONObject> seats = new ArrayList<>();
        for (JSONValue sv : values(payload, "seats")) {
            JSONObject so = sv == null ? null : sv.isObject();
            if (so != null && !str(so, "seat_id").trim().isEmpty()) {
                seats.add(so);
            }
        }
        if (seats.isEmpty()) return;

        HTMLElement strip = add(holder, "details", "");
        strip.id = "team-hub-live-strip";
        strip.className = "flow-panel team-hub-live-strip";

        HTMLElement summary = add(strip, "summary", "");
        Icons.inline(summary, Icons.USERS);
        add(summary, "strong", Labels.t("seats.hub.liveStripTitle", "컴패니언 현황 ({0})", String.valueOf(seats.size())));
        HTMLElement total = add(summary, "span", "");
        total.className = "team-hub-run-count";
        int totalRuns = 0;

        HTMLElement row = add(strip, "div", "");
        row.className = "team-hub-pill-row";
        JSONObject dossiers = obj(payload, "dossiers");
        List<JSONValue> activeRuns = values(payload, "active_runs");
        List<JSONValue> routines = values(payload, "routines");

        for (JSONObject s : seats) {
            String sid = str(s, "seat_id");
            int runCount = 0;
            for (JSONValue rv : activeRuns) {
                JSONObject ro = rv == null ? null : rv.isObject();
                if (ro != null && sid.equals(str(ro, "seat_id"))) runCount++;
            }
            int rtCount = 0;
            for (JSONValue rtv : routines) {
                JSONObject rto = rtv == null ? null : rtv.isObject();
                if (rto != null && sid.equals(str(rto, "seat_id"))) rtCount++;
            }
            JSONObject dos = dossiers == null ? null : obj(dossiers, sid);
            String maturity = dos == null ? "" : str(obj(dos, "maturity"), "level").trim();

            HTMLElement pill = add(row, "button", "");
            pill.setAttribute("type", "button");
            pill.className = "team-hub-seat-pill";
            pill.setAttribute("data-hub-seat", sid);
            final String seatDest = "/companions/" + URL.encodePathSegment(sid) + (runCount > 0 ? "?tab=activity" : "");
            pill.addEventListener("click", evt -> Host.go(seatDest));

            add(pill, "strong", Seats.seatName(s)).className = "team-hub-seat-name";
            appendAgentStatusBadge(pill, payload, sid, "");
            totalRuns += runCount;
            List<String> meta = new ArrayList<>();
            if (runCount > 0) meta.add(Labels.t("seats.hub.runningCount", "실행 {0}건", String.valueOf(runCount)));
            if (rtCount > 0) meta.add(Labels.t("seats.hub.routineCount", "루틴 {0}", String.valueOf(rtCount)));
            if (!maturity.isEmpty()) meta.add(maturity);
            if (!meta.isEmpty()) add(pill, "span", String.join(" · ", meta)).className = "team-hub-seat-meta";
        }
        total.textContent = Labels.t("seats.hub.runningCount", "실행 {0}건", String.valueOf(totalRuns));
    }

    static void renderHubTabBar(HTMLElement holder, String seatId, String activeTab) {
        HTMLElement tabs = (HTMLElement) DomGlobal.document.createElement("md-tabs");
        tabs.id = "seat-hub-tabs";
        tabs.className = "seat-hub-tabs";
        String[][] defs = new String[][]{
                {"activity", Labels.t("seats.hub.tabActivity", "실시간 활동·세션"), Labels.t("seats.hub.tabActivityShort", "활동")},
                {"memory", Labels.t("seats.hub.tabMemory", "장기 기억 (RoleDossier)"), Labels.t("seats.hub.tabMemoryShort", "기억")},
                {"work", Labels.t("seats.hub.tabWork", "업무"), Labels.t("seats.hub.tabWorkShort", "업무")},
                {"config", Labels.t("seats.hub.tabConfig", "설정·모델·원격 공개"), Labels.t("seats.hub.tabConfigShort", "설정")},
                {"cost", Labels.t("seats.hub.tabCost", "비용·성숙도"), Labels.t("seats.hub.tabCostShort", "비용")}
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
            Host.go("/companions/" + URL.encodePathSegment(seatId) + "?tab=" + picked);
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
        add(head, "h3", Labels.t("seats.hub.tabActivity", "실시간 활동·세션"));
        actionWithIcon(head, Labels.t("seats.hub.openSwimlane", "업무 스윔레인 보드"),
                () -> Host.go("/agents"), false, Icons.BOLT, false);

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
                            () -> Host.go("/cases/" + URL.encodePathSegment(cid)), false, Icons.ARROW_RIGHT, true);
                }
            }
        }
    }

    static void renderMemoryTab(HTMLElement holder, JSONObject payload, String seatId, String seatZone, boolean canOperate) {
        HTMLElement sec = add(holder, "section", "");
        sec.className = "flow-panel seat-hub-panel";
        HTMLElement head = add(sec, "header", "");
        head.className = "panel-head";
        add(head, "h3", Labels.t("seats.hub.tabMemory", "장기 기억 (RoleDossier)"));
        if (canOperate) {
            actionWithIcon(head, Labels.t("seats.s030", "업무 기록 정리"),
                    () -> Host.dreamSeat(seatId, seatZone), false, Icons.LIGHTBULB, false);
        }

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

    static void renderCostTab(HTMLElement holder, JSONObject payload, String seatId) {
        HTMLElement sec = add(holder, "section", "");
        sec.className = "flow-panel seat-hub-panel";
        HTMLElement head = add(sec, "header", "");
        head.className = "panel-head";
        add(head, "h3", Labels.t("seats.hub.tabCost", "비용·성숙도"));
        actionWithIcon(head, Labels.t("seats.hub.openCost", "비용 · 품질 분석"),
                () -> Host.go("/cost"), false, Icons.CLOCK, false);

        JSONObject dos = obj(obj(payload, "dossiers"), seatId);
        JSONObject mat = dos == null ? null : obj(dos, "maturity");
        String level = mat == null ? "" : str(mat, "level");
        int activeTokens = dos == null ? 0 : (int) num(dos, "active_tokens");
        int principles = dos == null ? 0 : values(dos, "principles").size();
        int episodes = dos == null ? 0 : values(dos, "episodes").size();

        HTMLElement kpi = add(sec, "div", "");
        kpi.className = "seat-hub-kpi-grid";
        kpiCell(kpi, Labels.t("seats.hub.maturityLevel", "성숙도 등급"), level.isEmpty() ? "—" : level);
        kpiCell(kpi, Labels.t("seats.hub.activeTokens", "활성 기억 토큰"), String.valueOf(activeTokens));
        kpiCell(kpi, Labels.t("seats.hub.principlesCount", "원칙 수"), String.valueOf(principles));
        kpiCell(kpi, Labels.t("seats.hub.episodesCount", "누적 에피소드"), String.valueOf(episodes));
    }

    private static void kpiCell(HTMLElement grid, String label, String val) {
        HTMLElement cell = add(grid, "div", "");
        cell.className = "inbox-summary-cell";
        add(cell, "span", label);
        add(cell, "strong", val);
    }
}
