package dev.sayaya.nerv.components;

import com.google.gwt.http.client.URL;
import com.google.gwt.json.client.JSONObject;
import com.google.gwt.json.client.JSONValue;
import dev.sayaya.nerv.bridge.Host;
import elemental2.dom.Element;
import elemental2.dom.HTMLElement;
import elemental2.dom.KeyboardEvent;
import elemental2.dom.WheelEvent;
import jsinterop.base.Js;

import java.util.ArrayList;
import java.util.HashMap;
import java.util.List;
import java.util.Map;

import static dev.sayaya.nerv.components.View.*;

/**
 * Renders a 2D Squad (Case rail rows) x Team (Seat + Delegate columns) assignment matrix
 * showing which agent/seat is executing, waiting, locked, or verified on which case task rail.
 */
public final class SquadMatrix {
    private SquadMatrix() {}

    public static boolean hasData(JSONObject matrix) {
        if (matrix == null) return false;
        return !values(matrix, "teams").isEmpty() && !values(matrix, "squads").isEmpty();
    }

    public static HTMLElement render(Element parent, JSONObject matrix) {
        if (!hasData(matrix)) return null;
        List<JSONObject> teams = objects(matrix, "teams");
        List<JSONObject> squads = objects(matrix, "squads");
        if (teams.isEmpty() || squads.isEmpty()) return null;

        // Pre-count active/assigned tasks per seat column for quick load inspection.
        Map<String, Integer> loadBySeat = new HashMap<>();
        Map<String, Integer> runningBySeat = new HashMap<>();
        for (JSONObject sq : squads) {
            JSONObject cells = obj(sq, "cells");
            if (cells == null) continue;
            for (JSONObject tm : teams) {
                String sid = str(tm, "seat_id");
                List<JSONValue> tasks = values(cells, sid);
                if (!tasks.isEmpty()) {
                    loadBySeat.put(sid, loadBySeat.getOrDefault(sid, 0) + tasks.size());
                    for (JSONValue tv : tasks) {
                        JSONObject taskObj = tv.isObject();
                        if (taskObj != null && "running".equals(str(taskObj, "status"))) {
                            runningBySeat.put(sid, runningBySeat.getOrDefault(sid, 0) + 1);
                        }
                    }
                }
            }
        }

        HTMLElement section = add(parent, "section", "");
        section.className = "squad-matrix";
        HTMLElement head = add(section, "header", "");
        head.className = "panel-head";
        HTMLElement titles = add(head, "div", "");
        HTMLElement eb = add(titles, "p", "CASE × AGENT MATRIX");
        eb.className = "eyebrow";
        add(titles, "h3", "케이스 × 에이전트 배정 현황");
        HTMLElement sub = add(head, "span", squads.size() + "개 케이스 × " + teams.size() + "개 전담 에이전트");
        sub.className = "panel-sub";

        HTMLElement scroll = add(section, "div", "");
        scroll.className = "matrix-scroll";
        scroll.addEventListener("wheel", evt -> {
            WheelEvent we = Js.uncheckedCast(evt);
            if (we.deltaX != 0 || we.deltaY == 0) return;
            if (scroll.scrollWidth <= scroll.clientWidth) return;
            scroll.scrollLeft += we.deltaY;
            evt.preventDefault();
        });

        HTMLElement table = add(scroll, "table", "");
        table.className = "matrix-table";
        table.setAttribute("aria-label", "케이스 및 에이전트 배정 현황");

        HTMLElement thead = add(table, "thead", "");
        HTMLElement headRow = add(thead, "tr", "");
        HTMLElement corner = add(headRow, "th", "");
        corner.className = "matrix-corner";
        corner.setAttribute("scope", "col");
        add(corner, "span", "케이스 ╲ 에이전트");

        for (JSONObject tm : teams) {
            String sid = str(tm, "seat_id");
            String agState = str(tm, "agent_state");
            HTMLElement th = add(headRow, "th", "");
            th.className = "team-col";
            th.setAttribute("scope", "col");

            HTMLElement top = add(th, "div", "");
            top.className = "team-top";
            add(top, "code", sid);
            HTMLElement badge = add(top, "small", agentStateLabel(agState));
            badge.setAttribute("data-tone", agentStateTone(agState));

            HTMLElement meta = add(th, "div", "");
            meta.className = "team-meta";
            meta.textContent = str(tm, "archetype_id") + " · " + str(tm, "delegate");

            int total = loadBySeat.getOrDefault(sid, 0);
            int running = runningBySeat.getOrDefault(sid, 0);
            HTMLElement load = add(th, "div", "");
            load.className = "team-load";
            load.textContent = running > 0
                    ? ("실행 " + running + " · 배정 " + total + "건")
                    : ("배정 " + total + "건");
        }

        HTMLElement tbody = add(table, "tbody", "");
        for (JSONObject sq : squads) {
            String cid = str(sq, "case_id");
            String cState = str(sq, "state");
            JSONObject cells = obj(sq, "cells");

            HTMLElement tr = add(tbody, "tr", "");
            HTMLElement rowHead = add(tr, "th", "");
            rowHead.className = "squad-row-head";
            rowHead.setAttribute("scope", "row");

            HTMLElement linkBox = add(rowHead, "div", "");
            linkBox.className = "squad-link";
            linkBox.setAttribute("role", "link");
            linkBox.setAttribute("tabindex", "0");
            Runnable openCase = () -> Host.go("/cases/" + URL.encodePathSegment(cid));
            linkBox.addEventListener("click", evt -> openCase.run());
            linkBox.addEventListener("keydown", evt -> {
                KeyboardEvent ke = Js.uncheckedCast(evt);
                if ("Enter".equals(ke.key) || " ".equals(ke.key)) {
                    evt.preventDefault();
                    openCase.run();
                }
            });

            HTMLElement rTop = add(linkBox, "div", "");
            rTop.className = "squad-top";
            add(rTop, "code", cid);
            HTMLElement sBadge = add(rTop, "small", caseStateShort(cState));
            sBadge.setAttribute("data-tone", caseStateTone(cState));

            HTMLElement goal = add(linkBox, "div", str(sq, "goal"));
            goal.className = "squad-goal";

            HTMLElement gates = add(linkBox, "div",
                    "관문 " + str(sq, "gates_passed") + " / " + str(sq, "gates_total"));
            gates.className = "squad-gates";

            for (JSONObject tm : teams) {
                String sid = str(tm, "seat_id");
                HTMLElement td = add(tr, "td", "");
                td.className = "matrix-cell";
                List<JSONValue> tasks = cells == null ? new ArrayList<>() : values(cells, sid);
                if (tasks.isEmpty()) {
                    HTMLElement idle = add(td, "span", "—");
                    idle.className = "cell-idle";
                    idle.setAttribute("aria-label", "배정 없음");
                    continue;
                }
                for (JSONValue tv : tasks) {
                    JSONObject t = tv.isObject();
                    if (t == null) continue;
                    String tid = str(t, "task_id");
                    String st = str(t, "status");
                    String lockDec = str(t, "lock_decision_id");
                    String verifier = str(t, "verifier_delegate");
                    String del = str(t, "delegate");

                    HTMLElement pill = add(td, "div", "");
                    pill.className = "mcell-task";
                    pill.setAttribute("data-tone", taskStatusTone(st));
                    pill.setAttribute("role", "link");
                    pill.setAttribute("tabindex", "0");

                    Runnable targetNav = ("blocked".equals(st) && !lockDec.isEmpty() && !"pending".equals(lockDec))
                            ? () -> Host.go("/inbox")
                            : openCase;
                    pill.addEventListener("click", evt -> targetNav.run());
                    pill.addEventListener("keydown", evt -> {
                        KeyboardEvent ke = Js.uncheckedCast(evt);
                        if ("Enter".equals(ke.key) || " ".equals(ke.key)) {
                            evt.preventDefault();
                            targetNav.run();
                        }
                    });

                    HTMLElement pTop = add(pill, "div", "");
                    pTop.className = "mcell-top";
                    HTMLElement tag = add(pTop, "small", taskStatusLabel(st));
                    tag.setAttribute("data-tone", taskStatusTone(st));
                    if (!del.isEmpty()) {
                        HTMLElement dSpan = add(pTop, "span", del);
                        dSpan.className = "mcell-del";
                    }

                    HTMLElement tName = add(pill, "code", "uphill_consult".equals(tid) ? "사전 원인 분석" : tid);
                    tName.className = "mcell-id";

                    if (!verifier.isEmpty()) {
                        HTMLElement note = add(pill, "div", del + " → " + verifier);
                        note.className = "mcell-note";
                    } else if (!lockDec.isEmpty() && !"pending".equals(lockDec)) {
                        HTMLElement note = add(pill, "div", "대기: " + lockDec);
                        note.className = "mcell-note";
                    }
                }
            }
        }
        return section;
    }

    private static List<JSONObject> objects(JSONObject parent, String key) {
        List<JSONObject> out = new ArrayList<>();
        for (JSONValue v : values(parent, key)) {
            if (v.isObject() != null) out.add(v.isObject());
        }
        return out;
    }

    private static String agentStateLabel(String st) {
        switch (st) {
            case "healthy": return "정상";
            case "idle": return "대기";
            case "rate_limited": return "429 제한";
            case "degraded": return "지연";
            case "quota_exhausted": return "쿼터 소진";
            case "auth_expired": return "인증 만료";
            case "unreachable": return "연결 불가";
            case "pending_seat": return "배치 대기";
            default: return st.isEmpty() ? "대기" : st;
        }
    }

    private static String agentStateTone(String st) {
        switch (st) {
            case "healthy": return "active";
            case "rate_limited":
            case "degraded":
            case "pending_seat": return "warn";
            case "quota_exhausted":
            case "auth_expired":
            case "unreachable": return "error";
            default: return "neutral";
        }
    }

    private static String caseStateShort(String st) {
        switch (st) {
            case "triage": return "분류";
            case "investigating": return "원인 분석";
            case "at_risk": return "지연 주의";
            case "coordinating": return "설계 조율";
            case "pact_drafted": return "계획 초안";
            case "crest_review": return "계획 승인 대기";
            case "blocked_on_decision": return "결정 대기";
            case "cell_running": return "격리 구현";
            case "gate_checking": return "관문 검증";
            case "integrating": return "통합 병합";
            case "verified": return "검증 완료";
            case "closed": return "종결";
            default: return st;
        }
    }

    private static String caseStateTone(String st) {
        if ("at_risk".equals(st) || "blocked_on_decision".equals(st)) return "error";
        if ("pact_drafted".equals(st) || "crest_review".equals(st)) return "warn";
        if ("verified".equals(st) || "closed".equals(st)) return "done";
        if ("triage".equals(st)) return "neutral";
        return "active";
    }

    private static String taskStatusLabel(String st) {
        switch (st) {
            case "running": return "▶ 실행 중";
            case "passed": return "✓ 통과";
            case "blocked": return "◆ 승인 잠금";
            case "failed": return "✕ 실패";
            case "cancelled": return "— 중단됨";
            default: return "· 대기";
        }
    }

    private static String taskStatusTone(String st) {
        switch (st) {
            case "running": return "active";
            case "passed": return "done";
            case "blocked": return "warn";
            case "failed": return "error";
            default: return "neutral";
        }
    }
}
