package dev.sayaya.nerv.cases;

import dev.sayaya.nerv.components.Icons;
import dev.sayaya.nerv.components.Labels;

import com.google.gwt.core.client.EntryPoint;
import com.google.gwt.http.client.URL;
import com.google.gwt.json.client.JSONObject;
import com.google.gwt.json.client.JSONValue;
import dev.sayaya.nerv.bridge.Host;
import dev.sayaya.nerv.components.Live;
import dev.sayaya.rx.Subscription;
import dev.sayaya.nerv.components.FlowGraph;
import dev.sayaya.nerv.components.SquadMatrix;
import dev.sayaya.nerv.components.View.HillPin;
import elemental2.dom.HTMLElement;

import java.util.ArrayList;
import java.util.List;

import static dev.sayaya.nerv.components.View.*;

public class Cases implements EntryPoint {
    private Subscription live;

    public void onModuleLoad() { Host.register("cases", this::render); }

    private void render(String source, String detail) {
        Live.stop(live);
        // Flag the touched case card/chips instantly; the shell refetches the projected snapshot right after.
        live = Live.on(e -> {
            String id = Live.text(e, "case_id");
            Live.mark("data-case-id", id, "updated");
            Live.mark("data-case-detail", id, "updated");
        }, "hill.moved", "gate.evaluated", "cell.completed", "case.closed", "case.opened");
        JSONObject payload = parse(source);
        List<JSONObject> rows = new ArrayList<>();
        for (JSONValue value : values(payload, "cases")) {
            JSONObject row = value.isObject();
            if (row == null) continue;
            if (!detail.isEmpty() && !detail.equals(str(row, "case_id"))) continue;
            rows.add(row);
        }
        if (rows.isEmpty()) {
            empty(detail.isEmpty() ? Labels.t("cases.s001", "등록된 케이스가 없습니다.") : Labels.t("cases.s002", "이 구역에서 해당 항목을 찾을 수 없습니다."));
            return;
        }

        if (detail.isEmpty()) {
            renderOverview(rows, obj(payload, "squad_matrix"));
        } else {
            renderDetail(rows.get(0));
        }
    }

    private void renderOverview(List<JSONObject> rows, JSONObject squadMatrix) {
        List<HillPin> pins = new ArrayList<>(rows.size());
        for (JSONObject row : rows) {
            String id = str(row, "case_id");
            String state = str(row, "state");
            pins.add(new HillPin(id, stateLabel(state), state,
                    () -> Host.go("/cases/" + URL.encodePathSegment(id))));
        }
        stagePipeline(root(), pins);
        SquadMatrix.render(root(), squadMatrix);

        HTMLElement lanes = kanbanBoard(
                root(),
                "CASE KANBAN BOARD",
                Labels.t("cases.s003", "단계별 케이스 진행 칸반"),
                Labels.t("cases.s004", "총 ") + rows.size() + Labels.t("cases.s005", "건"),
                "case-board"
        );
        HTMLElement laneUphill = kanbanLaneWithIcon(lanes, Labels.t("cases.s006", "원인 분석 · 설계"), "active", Icons.MAGNIFYING_GLASS);
        HTMLElement laneCrest = kanbanLaneWithIcon(lanes, Labels.t("cases.s007", "계획 검토 · 승인 대기"), "warn", Icons.SHIELD_CHECK);
        HTMLElement laneDownhill = kanbanLaneWithIcon(lanes, Labels.t("cases.s008", "구현 · 자동 검증"), "active", Icons.GEARS);
        HTMLElement laneDone = kanbanLaneWithIcon(lanes, Labels.t("cases.s009", "검증 완료 · 종결"), "done", Icons.CIRCLE_CHECK_SOLID);

        for (JSONObject row : rows) {
            String id = str(row, "case_id");
            String state = str(row, "state");
            HTMLElement targetLane;
            switch (caseLane(state)) {
                case 1: targetLane = laneCrest; break;
                case 2: targetLane = laneDownhill; break;
                case 3: targetLane = laneDone; break;
                default: targetLane = laneUphill; break;
            }
            Runnable openDetail = () -> Host.go("/cases/" + URL.encodePathSegment(id));
            HTMLElement c = cardIn(targetLane, id, str(row, "goal"), stateLabel(state), stateTone(state));
            c.setAttribute("data-case-id", id);
            makeCardTitleClickable(c, openDetail);
            externalLinks(c, values(row, "external_links"));
            stageStepper(c, state);
            populateCaseMetrics(c, row);
            actionWithIcon(c, Labels.t("cases.s010", "상세 보기"), openDetail, false, Icons.ARROW_RIGHT, true);
        }
        finishKanban(lanes);
    }

    private void renderDetail(JSONObject row) {
        String id = str(row, "case_id");
        String state = str(row, "state");

        HTMLElement crumb = add(root(), "nav", "");
        crumb.className = "depth-crumb";
        crumb.setAttribute("aria-label", Labels.t("cases.s011", "계층 경로"));
        String rawBack = Labels.t("cases.s012", "← 전체 케이스 상황판");
        HTMLElement backBtn = add(crumb, "md-text-button", rawBack.startsWith("← ") ? rawBack.substring(2) : rawBack);
        backBtn.className = "crumb-back";
        Icons.slot(backBtn, "icon", Icons.ARROW_LEFT);
        backBtn.addEventListener("click", evt -> Host.go("/cases"));
        add(crumb, "span", "›").className = "crumb-sep";
        add(crumb, "strong", id + Labels.t("cases.s013", " 상세 실행 계층")).className = "crumb-current";

        HTMLElement c = card(id, str(row, "goal"), stateLabel(state));
        c.setAttribute("data-case-detail", id);
        externalLinks(c, values(row, "external_links"));
        stageStepper(c, state);
        populateCaseMetrics(c, row);
        fieldWithIcon(c, Labels.t("cases.s014", "증거 확보"), "true".equals(str(row, "evidence_secured")) ? Labels.t("cases.s015", "확보") : Labels.t("cases.s016", "대기"), Icons.FILE_LINES);
        String pactId = str(row, "pact_id");
        if (!pactId.isEmpty()) fieldWithIcon(c, Labels.t("cases.s017", "실행 헌장"), pactId, Icons.CODE_BRANCH);
        for (JSONValue gt : values(row, "gate_tasks")) {
            JSONObject task = gt.isObject();
            String ver = str(task, "producer_delegate") + " → " + str(task, "verifier_delegate");
            String status = "true".equals(str(task, "passed")) ? Labels.t("cases.s018", "통과") : Labels.t("cases.s019", "실패");
            field(c, Labels.t("cases.s020", "태스크 ") + str(task, "task_id"), status + " (" + ver + ")");
        }
        for (JSONValue item : values(row, "decisions")) {
            field(c, Labels.t("cases.s021", "관련 결정"), str(item.isObject(), "headline"));
        }
        renderDocReferences(c, values(row, "doc_refs"));
        HTMLElement detailActions = add(c, "footer", "");
        actionWithIcon(detailActions, Labels.t("cases.s022", "목록으로"), () -> Host.go("/cases"), false, Icons.ARROW_LEFT, false);
        if ("true".equals(str(row, "can_export_retro"))) {
            actionWithIcon(detailActions, Labels.t("cases.s069", "옵시디언 회고 노트 내보내기"),
                    () -> Host.exportRetro(id, id + " · " + str(row, "goal")), false, Icons.FILE_LINES, false);
        }

        List<JSONValue> dagRaw = values(row, "dag_nodes");
        if (!dagRaw.isEmpty()) {
            renderPactDagAndKanban(id, pactId, dagRaw);
        } else {
            renderLifecycleStageGraph(state);
        }
    }

    private void populateCaseMetrics(HTMLElement c, JSONObject row) {
        fieldWithIcon(c, Labels.t("cases.s023", "검증 관문"), str(row, "gates_passed") + " / " + str(row, "gates_total"), Icons.SHIELD_CHECK);
        JSONObject budget = obj(row, "appetite");
        if (budget != null) {
            fieldWithIcon(c, Labels.t("cases.s024", "사용 시간"), str(budget, "spent_minutes") + " / " + str(budget, "max_minutes") + Labels.t("cases.s025", "분"), Icons.CLOCK);
            progress(c, num(budget, "spent_minutes"), num(budget, "max_minutes"));
        }
        JSONObject fc = obj(row, "forecast");
        JSONObject eta = obj(fc, "eta");
        if (eta != null) {
            String p50 = str(eta, "p50_minutes"), p85 = str(eta, "p85_minutes");
            if (!p50.isEmpty() && !p85.isEmpty()) {
                fieldWithIcon(c, Labels.t("cases.s026", "예측 ETA"), "P50 " + p50 + Labels.t("cases.s027", "분 ~ P85 ") + p85 + Labels.t("cases.s025", "분"), Icons.BOLT);
            } else {
                fieldWithIcon(c, Labels.t("cases.s028", "예측 단계"), str(eta, "stage"), Icons.COMPASS_DRAFTING);
            }
        }
    }

    private void renderPactDagAndKanban(String caseId, String pactId, List<JSONValue> dagRaw) {
        List<FlowGraph.Node> nodes = new ArrayList<>();
        List<FlowGraph.Edge> edges = new ArrayList<>();

        HTMLElement lanes = kanbanBoard(
                root(),
                "TASK EXECUTION KANBAN",
                Labels.t("cases.s029", "헌장 태스크 · 결정 관문 칸반"),
                pactId.isEmpty() ? caseId : pactId,
                "task-board"
        );
        HTMLElement laneBlocked = kanbanLaneWithIcon(lanes, Labels.t("cases.s030", "승인 · 선행 잠금"), "warn", Icons.LOCK);
        HTMLElement lanePending = kanbanLaneWithIcon(lanes, Labels.t("cases.s031", "실행 대기"), "neutral", Icons.CLOCK);
        HTMLElement laneRunning = kanbanLaneWithIcon(lanes, Labels.t("cases.s032", "실행 · 검증 중"), "active", Icons.GEARS);
        HTMLElement laneDone = kanbanLaneWithIcon(lanes, Labels.t("cases.s033", "검증 완료 · 판정"), "done", Icons.CIRCLE_CHECK_SOLID);

        for (JSONValue val : dagRaw) {
            JSONObject n = val.isObject();
            if (n == null) continue;
            String nid = str(n, "id");
            String kind = str(n, "kind");
            String label = str(n, "label");
            String sub = str(n, "sub");
            String zone = str(n, "zone");
            String status = str(n, "status");
            boolean isDecision = "decision".equals(kind);

            String nodeCode = isDecision ? (Labels.t("cases.s034", "결정 · ") + zone) : (Labels.t("cases.s035", "태스크 · ") + zone);
            String badge = dagStatusLabel(status, isDecision);
            String tone = dagStatusTone(status);
            Runnable nav = isDecision && "blocked".equals(status) ? () -> Host.go("/inbox") : null;
            nodes.add(new FlowGraph.Node(nid, nodeCode, label, sub, badge, tone, -1, nav));

            List<String> depLabels = new ArrayList<>();
            for (JSONValue depVal : values(n, "depends_on")) {
                if (depVal.isString() == null) continue;
                String dep = depVal.isString().stringValue();
                depLabels.add(dep);
                String edgeStyle = "blocked".equals(status) ? "dashed" : ("running".equals(status) ? "active" : "normal");
                edges.add(new FlowGraph.Edge(dep, nid, edgeStyle, dep.startsWith("decision:") ? Labels.t("cases.s036", "승인") : ""));
            }

            HTMLElement targetLane;
            if ("blocked".equals(status)) targetLane = laneBlocked;
            else if ("running".equals(status)) targetLane = laneRunning;
            else if ("passed".equals(status) || "failed".equals(status)) targetLane = laneDone;
            else targetLane = lanePending;

            HTMLElement item = subCardIn(targetLane, nodeCode, label, badge, tone);
            if (!sub.isEmpty()) field(item, isDecision ? Labels.t("cases.s037", "결정 분류") : Labels.t("cases.s038", "담당 에이전트"), sub);
            if (!depLabels.isEmpty()) field(item, Labels.t("cases.s039", "선행 조건"), String.join(", ", depLabels));
        }

        finishKanban(lanes);
        FlowGraph.render(
                root(),
                "PACT DEPENDENCY GRAPH",
                Labels.t("cases.s040", "태스크 · 결정 의존성 흐름도"),
                pactId.isEmpty() ? (Labels.t("cases.s041", "케이스 ") + caseId) : (Labels.t("cases.s042", "헌장 ") + pactId),
                "dag-graph",
                null,
                nodes,
                edges
        );
    }

    private void renderLifecycleStageGraph(String currentState) {
        String[][] stages = new String[][]{
                {"s0", "STAGE 1", Labels.t("cases.s043", "접수 · 분류"), "triage"},
                {"s1", "STAGE 2", Labels.t("cases.s044", "원인 분석 · 증거 확보"), "investigating"},
                {"s2", "STAGE 3", Labels.t("cases.s045", "실행 계획 · 승인"), "crest_review"},
                {"s3", "STAGE 4", Labels.t("cases.s046", "격리 구현 · 검증"), "cell_running"},
                {"s4", "STAGE 5", Labels.t("cases.s047", "통합 병합 검증"), "integrating"},
                {"s5", "STAGE 6", Labels.t("cases.s009", "검증 완료 · 종결"), "verified"}
        };
        int activeIdx = lifecycleIndex(currentState);
        boolean alert = "at_risk".equals(currentState) || "blocked_on_decision".equals(currentState);
        List<FlowGraph.Node> nodes = new ArrayList<>();
        List<FlowGraph.Edge> edges = new ArrayList<>();
        for (int i = 0; i < stages.length; i++) {
            String tone = i < activeIdx ? "done" : (i == activeIdx ? (alert ? "error" : "active") : "neutral");
            String badge = i < activeIdx ? Labels.t("cases.s048", "완료") : (i == activeIdx ? stateLabel(currentState) : Labels.t("cases.s049", "예정"));
            nodes.add(new FlowGraph.Node(stages[i][0], stages[i][1], stages[i][2], stages[i][3], badge, tone, i, null));
            if (i > 0) {
                edges.add(new FlowGraph.Edge(stages[i - 1][0], stages[i][0], i <= activeIdx ? "active" : "normal", ""));
            }
        }
        FlowGraph.render(
                root(),
                "CASE LIFECYCLE GRAPH",
                Labels.t("cases.s050", "케이스 생명주기 진행 흐름 그래프"),
                Labels.t("cases.s051", "현재 상태: ") + stateLabel(currentState),
                "stage-graph",
                null,
                nodes,
                edges
        );
    }

    private static int caseLane(String state) {
        if (state == null) return 0;
        switch (state) {
            case "pact_drafted":
            case "crest_review":
            case "blocked_on_decision":
                return 1;
            case "cell_running":
            case "gate_checking":
            case "integrating":
                return 2;
            case "verified":
            case "closed":
                return 3;
            default:
                return 0;
        }
    }

    private static int lifecycleIndex(String state) {
        if (state == null) return 0;
        switch (state) {
            case "triage": return 0;
            case "investigating":
            case "at_risk":
            case "coordinating": return 1;
            case "pact_drafted":
            case "crest_review":
            case "blocked_on_decision": return 2;
            case "cell_running":
            case "gate_checking": return 3;
            case "integrating": return 4;
            case "verified":
            case "closed": return 5;
            default: return 1;
        }
    }

    private static String stateLabel(String state) {
        if (state == null) return Labels.t("cases.s016", "대기");
        switch (state) {
            case "triage": return Labels.t("cases.s052", "접수 분류");
            case "investigating": return Labels.t("cases.s053", "원인 분석");
            case "at_risk": return Labels.t("cases.s054", "진행 지연 주의");
            case "coordinating": return Labels.t("cases.s055", "복수 에이전트 조율");
            case "pact_drafted": return Labels.t("cases.s056", "실행 계획 초안");
            case "crest_review": return Labels.t("cases.s057", "계획 승인 대기");
            case "blocked_on_decision": return Labels.t("cases.s058", "관리자 결정 대기");
            case "cell_running": return Labels.t("cases.s059", "격리 구현 중");
            case "gate_checking": return Labels.t("cases.s060", "관문 검증 중");
            case "integrating": return Labels.t("cases.s047", "통합 병합 검증");
            case "verified": return Labels.t("cases.s061", "검증 완료");
            case "closed": return Labels.t("cases.s062", "종결");
            default: return state;
        }
    }

    private static String stateTone(String state) {
        if ("at_risk".equals(state) || "blocked_on_decision".equals(state)) return "error";
        if ("pact_drafted".equals(state) || "crest_review".equals(state)) return "warn";
        if ("verified".equals(state) || "closed".equals(state)) return "done";
        if ("triage".equals(state)) return "neutral";
        return "active";
    }

    private static String dagStatusLabel(String status, boolean isDecision) {
        if ("passed".equals(status)) return isDecision ? Labels.t("cases.s063", "승인됨") : Labels.t("cases.s018", "통과");
        if ("failed".equals(status)) return isDecision ? Labels.t("cases.s064", "거절됨") : Labels.t("cases.s019", "실패");
        if ("running".equals(status)) return Labels.t("cases.s065", "실행 중");
        if ("blocked".equals(status)) return isDecision ? Labels.t("cases.s066", "승인 대기") : Labels.t("cases.s067", "잠금 대기");
        if ("cancelled".equals(status)) return Labels.t("cases.s068", "중단됨");
        return Labels.t("cases.s016", "대기");
    }

    private static String dagStatusTone(String status) {
        if ("passed".equals(status)) return "done";
        if ("failed".equals(status)) return "error";
        if ("running".equals(status)) return "active";
        if ("blocked".equals(status)) return "warn";
        return "neutral";
    }
}
