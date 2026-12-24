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
    private static final Map<String, String> lastCellSignatures = new HashMap<>();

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
        add(titles, "h3", Labels.t("matrix.s001", "케이스 × 에이전트 배정 현황"));
        HTMLElement sub = add(head, "span", squads.size() + Labels.t("matrix.s002", "개 케이스 × ") + teams.size() + Labels.t("matrix.s003", "개 전담 에이전트"));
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
        table.setAttribute("aria-label", Labels.t("matrix.s004", "케이스 및 에이전트 배정 현황"));

        HTMLElement thead = add(table, "thead", "");
        HTMLElement headRow = add(thead, "tr", "");
        HTMLElement corner = add(headRow, "th", "");
        corner.className = "matrix-corner";
        corner.setAttribute("scope", "col");
        add(corner, "span", Labels.t("matrix.s005", "케이스 ╲ 에이전트"));

        for (JSONObject tm : teams) {
            String sid = str(tm, "seat_id");
            String agState = str(tm, "agent_state");
            int activeRoutines = (int) num(tm, "active_routines");
            int runningRoutines = (int) num(tm, "running_routines");
            String nextRoutineAt = str(tm, "next_routine_at");
            HTMLElement th = add(headRow, "th", "");
            th.className = "team-col";
            th.setAttribute("scope", "col");

            HTMLElement top = add(th, "div", "");
            top.className = "team-top";
            HTMLElement seatCode = add(top, "code", "");
            Icons.inline(seatCode, Icons.USERS);
            seatCode.appendChild(elemental2.dom.DomGlobal.document.createTextNode(" " + sid));
            boolean routineBusy = runningRoutines > 0 && ("idle".equals(agState) || agState.isEmpty());
            HTMLElement badge = add(top, "small", routineBusy ? Labels.t("matrix.routineBusy", "루틴 실행") : agentStateLabel(agState));
            badge.setAttribute("data-tone", routineBusy ? "active" : agentStateTone(agState));

            HTMLElement meta = add(th, "div", "");
            meta.className = "team-meta";
            meta.textContent = str(tm, "archetype_id") + " / " + str(tm, "delegate");

            int total = loadBySeat.getOrDefault(sid, 0);
            int running = runningBySeat.getOrDefault(sid, 0);
            HTMLElement load = add(th, "div", "");
            load.className = "team-load";
            load.textContent = running > 0
                    ? (Labels.t("matrix.s006", "실행 ") + running + Labels.t("matrix.s007", " / 배정 ") + total + Labels.t("matrix.s008", "건"))
                    : (Labels.t("matrix.s009", "배정 ") + total + Labels.t("matrix.s008", "건"));

            if (activeRoutines > 0 || runningRoutines > 0) {
                HTMLElement rtBadge = add(th, "button", "");
                rtBadge.setAttribute("type", "button");
                rtBadge.className = "team-routine-badge";
                rtBadge.setAttribute("data-seat-routines", sid);
                rtBadge.setAttribute("data-tone", runningRoutines > 0 ? "active" : "neutral");
                Icons.inline(rtBadge, Icons.ARROWS_ROTATE);
                String rtLabel = runningRoutines > 0
                        ? Labels.t("matrix.routineRunning", "루틴 {0} 실행 중", String.valueOf(runningRoutines))
                        : Labels.t("matrix.routineActive", "자율 루틴 {0}건", String.valueOf(activeRoutines));
                add(rtBadge, "span", rtLabel);
                if (!nextRoutineAt.isEmpty()) {
                    rtBadge.setAttribute("title", Labels.t("matrix.routineNextHint", "다음 예정: {0}", nextRoutineAt));
                }
                rtBadge.addEventListener("click", evt -> Host.go("/agents"));
            }
        }

        HTMLElement tbody = add(table, "tbody", "");
        boolean hadPriorRender = !lastCellSignatures.isEmpty();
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
            HTMLElement cidCode = add(rTop, "code", "");
            Icons.inline(cidCode, Icons.FOLDER_OPEN);
            cidCode.appendChild(elemental2.dom.DomGlobal.document.createTextNode(" " + cid));
            HTMLElement sBadge = add(rTop, "small", caseStateShort(cState));
            sBadge.setAttribute("data-tone", caseStateTone(cState));

            HTMLElement goal = add(linkBox, "div", str(sq, "goal"));
            goal.className = "squad-goal";

            HTMLElement gates = add(linkBox, "div",
                    Labels.t("matrix.s010", "관문 ") + str(sq, "gates_passed") + " / " + str(sq, "gates_total"));
            gates.className = "squad-gates";

            for (JSONObject tm : teams) {
                String sid = str(tm, "seat_id");
                HTMLElement td = add(tr, "td", "");
                td.className = "matrix-cell";
                List<JSONValue> tasks = cells == null ? new ArrayList<>() : values(cells, sid);
                StringBuilder sigBuf = new StringBuilder();
                for (JSONValue tv : tasks) {
                    JSONObject t = tv.isObject();
                    if (t == null) continue;
                    if (sigBuf.length() > 0) sigBuf.append('|');
                    sigBuf.append(str(t, "task_id")).append(':').append(str(t, "status")).append(':').append(str(t, "lock_decision_id"));
                }
                String nextSig = sigBuf.toString();
                String prevSig = lastCellSignatures.put(cid + ":" + sid, nextSig);
                boolean cellChanged = hadPriorRender && (prevSig == null || !prevSig.equals(nextSig));
                if (tasks.isEmpty()) {
                    HTMLElement idle = add(td, "span", "—");
                    idle.className = "cell-idle";
                    idle.setAttribute("aria-label", Labels.t("matrix.s011", "배정 없음"));
                    if (prevSig != null && !prevSig.isEmpty()) {
                        idle.classList.add("nerv-empty-entering");
                        elemental2.dom.DomGlobal.setTimeout(args -> idle.classList.remove("nerv-empty-entering"), 240);
                    }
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
                    if (cellChanged) {
                        pill.classList.add("nerv-card-entering");
                        elemental2.dom.DomGlobal.setTimeout(args -> pill.classList.remove("nerv-card-entering"), 240);
                    }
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

                    HTMLElement tName = add(pill, "code", taskLabel(tid));
                    tName.className = "mcell-id";

                    if (!verifier.isEmpty()) {
                        HTMLElement note = add(pill, "div", del + " → " + verifier);
                        note.className = "mcell-note";
                    } else if (!lockDec.isEmpty() && !"pending".equals(lockDec)) {
                        HTMLElement note = add(pill, "div", Labels.t("matrix.s013", "대기: ") + lockDec);
                        note.className = "mcell-note";
                    }
                }
            }
        }

        // Mobile compact view: snap carousel of Case Squad cards (eliminates 1400px+ 2D table scroll on phones).
        renderMobileCarousel(section, squads, teams);
        return section;
    }

    private static void renderMobileCarousel(HTMLElement section, List<JSONObject> squads, List<JSONObject> teams) {
        HTMLElement mobileWrap = add(section, "div", "");
        mobileWrap.className = "matrix-mobile";
        HTMLElement track = add(mobileWrap, "div", "");
        track.className = "matrix-slides";

        List<Carousel.SlideSpec> specs = new ArrayList<>(squads.size());
        for (JSONObject sq : squads) {
            String cid = str(sq, "case_id");
            String cState = str(sq, "state");
            String tone = caseStateTone(cState);
            JSONObject cells = obj(sq, "cells");

            HTMLElement slide = add(track, "div", "");
            slide.className = "matrix-slide";
            slide.setAttribute("data-tone", tone);

            Runnable openCase = () -> Host.go("/cases/" + URL.encodePathSegment(cid));
            HTMLElement sHead = add(slide, "div", "");
            sHead.className = "mslide-head";
            sHead.setAttribute("role", "link");
            sHead.setAttribute("tabindex", "0");
            sHead.addEventListener("click", evt -> openCase.run());
            sHead.addEventListener("keydown", evt -> {
                KeyboardEvent ke = Js.uncheckedCast(evt);
                if ("Enter".equals(ke.key) || " ".equals(ke.key)) {
                    evt.preventDefault();
                    openCase.run();
                }
            });

            HTMLElement sTop = add(sHead, "div", "");
            sTop.className = "squad-top";
            HTMLElement cidCode = add(sTop, "code", "");
            Icons.inline(cidCode, Icons.FOLDER_OPEN);
            cidCode.appendChild(elemental2.dom.DomGlobal.document.createTextNode(" " + cid));
            HTMLElement sBadge = add(sTop, "small", caseStateShort(cState));
            sBadge.setAttribute("data-tone", tone);

            HTMLElement goal = add(sHead, "div", str(sq, "goal"));
            goal.className = "squad-goal";
            HTMLElement gates = add(sHead, "div",
                    Labels.t("matrix.s010", "관문 ") + str(sq, "gates_passed") + " / " + str(sq, "gates_total"));
            gates.className = "squad-gates";

            HTMLElement assignments = add(slide, "div", "");
            assignments.className = "mslide-assignments";
            int assignedCount = 0;

            for (JSONObject tm : teams) {
                String sid = str(tm, "seat_id");
                List<JSONValue> tasks = cells == null ? new ArrayList<>() : values(cells, sid);
                if (tasks.isEmpty()) continue;
                for (JSONValue tv : tasks) {
                    JSONObject t = tv.isObject();
                    if (t == null) continue;
                    assignedCount++;
                    String tid = str(t, "task_id");
                    String st = str(t, "status");
                    String lockDec = str(t, "lock_decision_id");
                    String verifier = str(t, "verifier_delegate");
                    String del = str(t, "delegate");

                    HTMLElement pill = add(assignments, "div", "");
                    pill.className = "mcell-task mslide-task";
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
                    HTMLElement seatLabel = add(pTop, "code", sid);
                    seatLabel.className = "mslide-seat";
                    HTMLElement tag = add(pTop, "small", taskStatusLabel(st));
                    tag.setAttribute("data-tone", taskStatusTone(st));

                    HTMLElement tName = add(pill, "div",
                            taskLabel(tid)
                                    + (verifier.isEmpty()
                                    ? (del.isEmpty() ? "" : " (" + del + ")")
                                    : (" (" + del + " → " + verifier + ")")));
                    tName.className = "mcell-note";
                    if (!lockDec.isEmpty() && !"pending".equals(lockDec)) {
                        add(pill, "div", Labels.t("matrix.s013", "대기: ") + lockDec).className = "mcell-note";
                    }
                }
            }
            if (assignedCount == 0) {
                HTMLElement idle = add(assignments, "p", Labels.t("matrix.s011", "배정 없음"));
                idle.className = "lane-empty";
            }
            specs.add(new Carousel.SlideSpec(cid, String.valueOf(assignedCount), tone, assignedCount > 0));
        }
        Carousel.enhance(mobileWrap, track, ".matrix-slide", specs);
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
            case "healthy": return Labels.t("matrix.s014", "정상");
            case "idle": return Labels.t("matrix.s015", "대기");
            case "rate_limited": return Labels.t("matrix.s016", "429 제한");
            case "degraded": return Labels.t("matrix.s017", "지연");
            case "quota_exhausted": return Labels.t("matrix.s018", "쿼터 소진");
            case "auth_expired": return Labels.t("matrix.s019", "인증 만료");
            case "unreachable": return Labels.t("matrix.s020", "연결 불가");
            case "pending_seat": return Labels.t("matrix.s021", "배치 대기");
            default: return st.isEmpty() ? Labels.t("matrix.s015", "대기") : st;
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
            case "triage": return Labels.t("matrix.s022", "분류");
            case "investigating": return Labels.t("matrix.s023", "원인 분석");
            case "at_risk": return Labels.t("matrix.s024", "지연 주의");
            case "coordinating": return Labels.t("matrix.s025", "설계 조율");
            case "pact_drafted": return Labels.t("matrix.s026", "계획 초안");
            case "crest_review": return Labels.t("matrix.s027", "계획 승인 대기");
            case "blocked_on_decision": return Labels.t("matrix.s028", "결정 대기");
            case "cell_running": return Labels.t("matrix.s029", "격리 구현");
            case "gate_checking": return Labels.t("matrix.s030", "관문 검증");
            case "integrating": return Labels.t("matrix.s031", "통합 병합");
            case "verified": return Labels.t("matrix.s032", "검증 완료");
            case "closed": return Labels.t("matrix.s033", "종결");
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

    private static String taskLabel(String id) {
        switch (id) {
            case "uphill_consult": return Labels.t("matrix.s012", "사전 원인 분석");
            case "case_assignment": return Labels.t("matrix.caseAssignment", "케이스 담당");
            case "case_solve": return Labels.t("matrix.caseSolve", "케이스 수행");
            default: return id;
        }
    }

    private static String taskStatusLabel(String st) {
        switch (st) {
            case "closed": return Labels.t("matrix.s033", "종결");
            case "waiting_for_peers": return Labels.t("matrix.peerWait", "동료 응답 대기");
            case "running": return Labels.t("matrix.s034", "▶ 실행 중");
            case "passed": return Labels.t("matrix.s035", "✓ 통과");
            case "blocked": return Labels.t("matrix.s036", "◆ 승인 잠금");
            case "failed": return Labels.t("matrix.s037", "✕ 실패");
            case "cancelled": return Labels.t("matrix.s038", "— 중단됨");
            default: return Labels.t("matrix.s039", "- 대기");
        }
    }

    private static String taskStatusTone(String st) {
        switch (st) {
            case "running": return "active";
            case "passed": return "done";
            case "waiting_for_peers":
            case "blocked": return "warn";
            case "failed": return "error";
            default: return "neutral";
        }
    }
}
