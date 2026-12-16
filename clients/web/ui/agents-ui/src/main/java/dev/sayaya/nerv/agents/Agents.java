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
import java.util.HashSet;
import java.util.LinkedHashSet;
import java.util.List;
import java.util.Set;

import static dev.sayaya.nerv.components.View.*;

public class Agents implements EntryPoint {
    public void onModuleLoad() { Host.register("agents", this::render); }

    private void render(String source, String detail) {
        JSONObject payload = parse(source);
        JSONObject matrix = obj(payload, "squad_matrix");
        HTMLElement squads = panel("squads", () -> SquadMatrix.render(root(), matrix), matrix);

        HTMLElement scheduler = panel("scheduler", () -> renderSchedulerPanel(obj(payload, "scheduler")), payload.get("scheduler"));

        List<JSONValue> agents = values(payload, "agents");
        if (!agents.isEmpty()) {
            List<JSONValue> activeRuns = values(payload, "active_runs");
            int[] counts = new int[4];
            for (JSONValue value : agents) {
                if (value.isObject() != null) counts[laneIndex(str(value.isObject(), "state"))]++;
            }
            String subtitle = Labels.t("agents.s002", "총 ") + agents.size() + Labels.t("agents.s003", "개 런타임");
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
            Set<String> delegateZonePairs = new HashSet<>();
            for (JSONValue value : agents) {
                JSONObject row = value.isObject();
                if (row == null) continue;
                delegateZonePairs.add(str(row, "zone") + ":" + str(row, "delegate"));
            }

            for (JSONValue value : agents) {
                JSONObject row = value.isObject();
                if (row == null) continue;
                String delegateName = str(row, "delegate");
                String agentZone = str(row, "zone");
                List<JSONObject> matchedRuns = new ArrayList<>();
                Set<String> liveCaseIds = new LinkedHashSet<>();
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
                }

                String key = "agent/" + agentZone + "/" + delegateName;
                JSONObject budgets = obj(payload, "case_budgets");
                JSONObject shownBudgets = new JSONObject();
                if (liveCaseIds.isEmpty() && !str(row,"active_case_id").isEmpty()) liveCaseIds.add(str(row,"active_case_id"));
                for (String cid : liveCaseIds) {
                    JSONObject budget = obj(budgets, cid);
                    if (budget != null) shownBudgets.put(cid, budget);
                }
                HTMLElement card = panelAt(lanesByState[laneIndex(str(row, "state"))], key,
                        () -> renderAgent(row, delegateName, liveCaseIds, shownBudgets), row, liveCaseIds, shownBudgets);
                HTMLElement outputs = (HTMLElement) card.querySelector(".runtime-outputs");
                renderRunPanels(outputs, key, payload, row, delegateName, agentZone, matchedRuns);
            }
        } else if (squads == null && scheduler == null) {
            panel("empty", () -> empty(detail.isEmpty() ? Labels.t("agents.s013", "보고된 런타임 상태가 없습니다.") : Labels.t("agents.s014", "이 구역에서 해당 항목을 찾을 수 없습니다.")));
        }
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
        if (isA2A) {
            field(c, Labels.t("agents.protocol", "통신 프로토콜"), "A2A (JSON-RPC / SSE)");
        }
        field(c, Labels.t("agents.s008", "모델"), str(row, "model"));
        field(c, Labels.t("agents.s009", "엔드포인트"), str(row, "endpoint"));
        field(c, Labels.t("agents.s010", "작업 중인 케이스"), activeCaseDisplay);
        JSONObject quota = obj(row, "quota");
        String unknown = Labels.t("agents.quotaUnknown", "미보고");
        String remaining = str(quota, "remaining_pct");
        field(c, Labels.t("agents.quota", "보고된 잔여 쿼터"), remaining.isEmpty() || num(quota,"remaining_pct") < 0 ? unknown : remaining + "%");
        field(c, Labels.t("agents.costLimit","런타임 비용 한도"), num(quota,"limit_usd") > 0 ? "$" + str(quota,"limit_usd") : unknown);
        if (num(quota,"used_usd") > 0) field(c,Labels.t("agents.spent","보고된 사용 금액"), "$" + str(quota,"used_usd"));
        if (num(quota,"limit_tokens") > 0) field(c,Labels.t("agents.tokenLimit","토큰 한도"), str(quota,"limit_tokens"));
        if (num(quota,"used_tokens") > 0) field(c,Labels.t("agents.tokenUsage","사용 토큰"), str(quota,"used_tokens"));
        if (!str(quota,"reset_at").isEmpty()) field(c, Labels.t("agents.reset","쿼터 갱신 시각"),str(quota,"reset_at"));
        if (!str(row,"updated_at").isEmpty()) field(c,Labels.t("agents.asOf","최근 상태 보고"),str(row,"updated_at"));
        for (String cid : liveCaseIds) {
            JSONObject budget = obj(budgets, cid);
            if (budget != null) field(c,cid+" "+Labels.t("agents.caseBudget","케이스 지출 / 예산"),"$"+str(budget,"spent")+" / $"+str(budget,"limit"));
        }
        field(c, Labels.t("agents.s011", "최근 오류"), str(row, "last_error"));
        field(c, Labels.t("agents.s012", "복구 안내"), str(row, "recovery_hint"));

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
            case "idle_dream": return Labels.t("agents.s025", "업무 기록 수동 정리");
            case "stale_triage": return Labels.t("agents.s026", "갱신 필요 산출물 점검");
            default: return name;
        }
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
