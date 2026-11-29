package dev.sayaya.nerv.agents;

import dev.sayaya.nerv.components.Icons;
import dev.sayaya.nerv.components.Labels;

import com.google.gwt.core.client.EntryPoint;
import com.google.gwt.json.client.JSONObject;
import com.google.gwt.json.client.JSONValue;
import dev.sayaya.nerv.bridge.Host;
import dev.sayaya.nerv.components.SquadMatrix;
import elemental2.dom.DomGlobal;
import elemental2.dom.HTMLDetailsElement;
import elemental2.dom.HTMLElement;

import java.util.ArrayList;
import java.util.List;

import static dev.sayaya.nerv.components.View.*;

public class Agents implements EntryPoint {
    public void onModuleLoad() { Host.register("agents", this::render); }

    private void render(String source, String detail) {
        JSONObject payload = parse(source);
        JSONObject matrix = obj(payload, "squad_matrix");
        SquadMatrix.render(root(), matrix);

        renderSchedulerPanel(obj(payload, "scheduler"));

        List<JSONValue> agents = values(payload, "agents");
        if (!agents.isEmpty()) {
            HTMLElement lanes = kanbanBoard(
                    root(),
                    "RUNTIME FLEET BOARD",
                    Labels.t("agents.s001", "런타임 상태별 가동 보드"),
                    Labels.t("agents.s002", "총 ") + agents.size() + Labels.t("agents.s003", "개 런타임"),
                    "agent-board"
            );
            HTMLElement laneHealthy = kanbanLaneWithIcon(lanes, stripLeadGlyph(Labels.t("agents.s004", "● 정상 가동")), "active", Icons.CIRCLE_CHECK_SOLID);
            HTMLElement laneIdle = kanbanLaneWithIcon(lanes, stripLeadGlyph(Labels.t("agents.s005", "- 유휴 대기")), "neutral", Icons.CLOCK);
            HTMLElement laneWarn = kanbanLaneWithIcon(lanes, stripLeadGlyph(Labels.t("agents.s006", "⚠ 속도 제한 및 지연")), "warn", Icons.TRIANGLE_EXCLAMATION_SOLID);
            HTMLElement laneDown = kanbanLaneWithIcon(lanes, stripLeadGlyph(Labels.t("agents.s007", "✕ 쿼터 소진 및 장애")), "error", Icons.BAN);

            for (JSONValue value : agents) {
                JSONObject row = value.isObject();
                if (row == null) continue;
                String st = str(row, "state");
                HTMLElement target;
                String tone;
                switch (st) {
                    case "healthy":
                        target = laneHealthy; tone = "active"; break;
                    case "rate_limited":
                    case "degraded":
                        target = laneWarn; tone = "warn"; break;
                    case "quota_exhausted":
                    case "auth_expired":
                    case "unreachable":
                        target = laneDown; tone = "error"; break;
                    default:
                        target = laneIdle; tone = "neutral"; break;
                }
                HTMLElement c = cardIn(target, str(row, "model_family"), str(row, "delegate"), st, tone);
                c.setAttribute("data-agent-delegate", str(row, "delegate"));
                String activeCase = str(row, "active_case_id");
                String delegateName = str(row, "delegate");
                String agentZone = str(row, "zone");
                JSONObject matchedRun = null;
                for (JSONValue arv : values(payload, "active_runs")) {
                    JSONObject ar = arv.isObject();
                    if (ar != null && delegateName.equals(str(ar, "delegate"))) {
                        matchedRun = ar;
                        if (activeCase.isEmpty()) activeCase = str(ar, "case_id");
                        break;
                    }
                }
                field(c, Labels.t("agents.s008", "모델"), str(row, "model"));
                field(c, Labels.t("agents.s009", "엔드포인트"), str(row, "endpoint"));
                field(c, Labels.t("agents.s010", "작업 중인 케이스"), activeCase);
                field(c, Labels.t("agents.s011", "최근 오류"), str(row, "last_error"));
                field(c, Labels.t("agents.s012", "복구 안내"), str(row, "recovery_hint"));
                renderAgentRecentOutput(c, delegateName, agentZone, matchedRun, obj(payload, "recent_outputs"));
                if (Host.canManage() && !activeCase.isEmpty()) {
                    final String targetCaseId = activeCase;
                    HTMLElement foot = add(c, "footer", "");
                    HTMLElement steerBtn = actionWithIcon(foot, Labels.t("agents.s027", "방향 개입"),
                            () -> Host.openCaseSteer(targetCaseId), false, Icons.COMPASS_DRAFTING, false);
                    steerBtn.classList.add("agent-steer-btn");
                    HTMLElement haltBtn = actionWithIcon(foot, Labels.t("agents.s028", "즉시 중단"),
                            () -> Host.steerCase(targetCaseId, "{\"action\":\"interrupt\"}", r -> {}), false, Icons.BAN, false);
                    haltBtn.classList.add("agent-interrupt-btn");
                }
            }
            finishKanban(lanes);
        } else if (root().childElementCount == 0) {
            empty(detail.isEmpty() ? Labels.t("agents.s013", "보고된 런타임 상태가 없습니다.") : Labels.t("agents.s014", "이 구역에서 해당 항목을 찾을 수 없습니다."));
        }
    }

    private void renderSchedulerPanel(JSONObject sched) {
        if (sched == null) return;
        List<JSONValue> jobs = values(sched, "jobs");
        if (jobs.isEmpty()) return;

        boolean enabled = bool(sched, "enabled");
        HTMLElement section = add(root(), "section", "");
        section.className = "flow-panel scheduler-panel";
        HTMLElement head = add(section, "header", "");
        head.className = "panel-head";
        HTMLElement titles = add(head, "div", "");
        add(titles, "p", "BACKGROUND SCHEDULER").className = "eyebrow";
        add(titles, "h3", Labels.t("agents.s015", "상시 백그라운드 스케줄러"));
        HTMLElement sub = add(head, "span", enabled
                ? Labels.t("agents.s016", "자동 주기 실행 활성")
                : Labels.t("agents.s017", "수동 실행 대기 (설정에서 주기 활성화 가능)"));
        sub.className = "panel-sub";

        HTMLElement grid = add(section, "div", "");
        grid.className = "scheduler-grid";
        boolean canManage = Host.canManage();

        for (JSONValue jv : jobs) {
            JSONObject job = jv.isObject();
            if (job == null) continue;
            String name = str(job, "job");
            String status = str(job, "last_status");
            String tone = "ok".equals(status) ? "done" : ("backoff".equals(status) ? "warn" : "neutral");
            HTMLElement card = subCardIn(grid, name, jobTitle(name), status, tone);
            field(card, Labels.t("agents.s018", "실행 주기"), str(job, "interval"));
            field(card, Labels.t("agents.s019", "누적 실행"), str(job, "runs_total") + Labels.t("agents.s020", "회"));
            if (!str(job, "last_run_at").isEmpty()) {
                field(card, Labels.t("agents.s021", "최근 실행"), str(job, "last_run_at"));
            }
            if (!str(job, "last_summary").isEmpty()) {
                field(card, Labels.t("agents.s022", "최근 결과"), str(job, "last_summary"));
            }
            if (canManage) {
                HTMLElement foot = add(card, "footer", "");
                actionWithIcon(foot, Labels.t("agents.s023", "즉시 실행"), () -> Host.runSchedulerJob(name), false, Icons.BOLT, false);
            }
        }
    }

    private static String jobTitle(String name) {
        switch (name) {
            case "connector_sync": return Labels.t("agents.s024", "외부 이슈 및 PR 자동 동기화");
            case "idle_dream": return Labels.t("agents.s025", "유휴 좌석 기억 공고화 (Dream)");
            case "stale_triage": return Labels.t("agents.s026", "갱신 필요 산출물(Stale) 점검");
            default: return name;
        }
    }

    private void renderAgentRecentOutput(HTMLElement cardEl, String delegateName, String zone, JSONObject liveRun, JSONObject recentMap) {
        String text = "";
        String reqSum = "";
        String reqFull = "";
        String metaLabel = "";
        boolean isLive = false;
        if (liveRun != null) {
            text = str(liveRun, "latest_output");
            if (text.isEmpty()) text = str(liveRun, "output_headline");
            reqSum = str(liveRun, "request_summary");
            reqFull = str(liveRun, "request_prompt");
            if (!text.isEmpty() || !reqSum.isEmpty()) {
                metaLabel = str(liveRun, "case_id") + " / " + str(liveRun, "seat_id");
                isLive = true;
            }
        }
        if (text.isEmpty() && reqSum.isEmpty() && recentMap != null) {
            JSONObject rec = obj(recentMap, zone + ":" + delegateName);
            if (rec == null) rec = obj(recentMap, delegateName);
            if (rec != null) {
                text = str(rec, "excerpt");
                if (text.isEmpty()) text = str(rec, "headline");
                reqSum = str(rec, "request_summary");
                reqFull = str(rec, "request_prompt");
                metaLabel = str(rec, "case_id") + " / " + str(rec, "seat_id");
            }
        }
        if (text.isEmpty() && reqSum.isEmpty()) return;

        HTMLElement box = add(cardEl, "div", "");
        box.className = "agent-recent-output";
        HTMLElement head = add(box, "div", "");
        head.className = "agent-output-meta";
        add(head, "strong", Labels.t("agents.s029", "수신 요청 및 최근 출력") + (metaLabel.isEmpty() ? "" : " (" + metaLabel + ")"));
        if (isLive) {
            add(head, "small", Labels.t("agents.s031", "실시간 출력 중")).setAttribute("data-tone", "active");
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
                add(reqExp, "pre", reqFull).className = "agent-output-full";
                reqBox.appendChild(reqExp);
            }
        }
        if (!text.isEmpty()) {
            add(box, "span", Labels.t("agents.s034", "최근 출력") + ":").className = "agent-io-kicker agent-response-label";
            String tail = tailLines(text, 3);
            add(box, "pre", tail).className = "agent-output-tail";
            if (text.length() > tail.length() + 12) {
                HTMLDetailsElement exp = (HTMLDetailsElement) DomGlobal.document.createElement("details");
                exp.className = "agent-output-expand";
                add(exp, "summary", Labels.t("agents.s030", "최근 출력 전문 펼치기"));
                add(exp, "pre", text).className = "agent-output-full";
                box.appendChild(exp);
            }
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
