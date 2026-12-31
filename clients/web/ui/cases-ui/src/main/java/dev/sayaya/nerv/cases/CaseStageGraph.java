package dev.sayaya.nerv.cases;

import dev.sayaya.nerv.components.Icons;
import dev.sayaya.nerv.components.Labels;
import dev.sayaya.nerv.components.SessionSuggestBox;

import com.google.gwt.core.client.EntryPoint;
import com.google.gwt.http.client.URL;
import com.google.gwt.json.client.JSONArray;
import com.google.gwt.json.client.JSONBoolean;
import com.google.gwt.json.client.JSONObject;
import com.google.gwt.json.client.JSONString;
import com.google.gwt.json.client.JSONValue;
import dev.sayaya.nerv.bridge.CaseState;
import dev.sayaya.nerv.bridge.Host;
import dev.sayaya.nerv.components.FlowGraph;
import dev.sayaya.nerv.components.View.CaseStepItem;
import elemental2.dom.DomGlobal;
import elemental2.dom.HTMLDetailsElement;
import elemental2.dom.HTMLElement;
import elemental2.dom.HTMLInputElement;
import elemental2.dom.KeyboardEvent;
import jsinterop.base.Js;

import java.util.ArrayList;
import java.util.HashMap;
import java.util.LinkedHashSet;
import java.util.List;
import java.util.Map;
import java.util.Set;

import static dev.sayaya.nerv.components.View.*;


final class CaseStageGraph {
    final Cases host;

    CaseStageGraph(Cases host) {
        this.host = host;
    }

    HTMLElement renderDynamicCaseStageGraph(String caseId, String currentState, List<CaseStepItem> steps, List<JSONValue> handoffs, boolean canEditSteps) {
        CaseState stEnum = CaseState.fromWire(currentState);
        boolean isDone = stEnum.isTerminal();
        boolean alert = stEnum.isAlert();
        List<FlowGraph.Node> nodes = new ArrayList<>();
        List<FlowGraph.Edge> edges = new ArrayList<>();

        HTMLElement peerDetails = (HTMLElement) DomGlobal.document.createElement("section");
        if (!steps.isEmpty()) {
            for (int i = 0; i < steps.size(); i++) {
                CaseStepItem st = steps.get(i);
                String nid = "step_" + st.stepId;
                String code = "STEP " + (i + 1);
                String tone;
                String badge;
                if ("done".equals(st.status)) {
                    tone = "done";
                    badge = Labels.t("cases.s048", "완료");
                } else if ("in_progress".equals(st.status)) {
                    tone = "active";
                    badge = Labels.t("cases.s065", "실행 중");
                } else if ("failed".equals(st.status)) {
                    tone = "error";
                    badge = Labels.t("cases.s019", "실패");
                } else if ("skipped".equals(st.status)) {
                    tone = "neutral";
                    badge = Labels.t("cases.s068", "중단됨");
                } else {
                    tone = "neutral";
                    badge = Labels.t("cases.s049", "예정");
                }
                String subMeta = st.assignedSeat.isEmpty() ? st.detail
                        : (st.detail.isEmpty() ? ("@" + st.assignedSeat) : ("@" + st.assignedSeat + " / " + st.detail));
                if (st.todos != null) {
                    for (int n = 0; n < st.todos.size(); n++) {
                        JSONObject todo = st.todos.get(n).isObject();
                        if (todo != null) subMeta += " · " + ("done".equals(str(todo, "status")) ? "☑ " : "☐ ") + str(todo, "title");
                    }
                }
                List<JSONObject> links = new ArrayList<>();
                for (JSONValue value : handoffs) {
                    JSONObject h = value.isObject();
                    if (h != null && !str(h,"child_case").isEmpty() && (st.stepId.equals(str(h,"todo_id")) || st.stepId.equals(str(h,"step")))) links.add(h);
                }
                Runnable open = links.isEmpty() ? null : () -> {
                    if (links.size()==1) Cases.currentGateway.go("/cases/"+URL.encodePathSegment(str(links.get(0),"child_case")));
                    else {
                        peerDetails.textContent="";
                        for(JSONObject h:links) host.caseLink(peerDetails,str(h,"request"),str(h,"child_case"));
                    }
                };
                nodes.add(new FlowGraph.Node(nid, code, st.title, subMeta, badge+(open==null?"":" ↗"), tone, i, open));
                if (i > 0) {
                    boolean activeEdge = "done".equals(steps.get(i - 1).status) || "in_progress".equals(st.status) || "done".equals(st.status);
                    edges.add(new FlowGraph.Edge("step_" + steps.get(i - 1).stepId, nid, activeEdge ? "active" : "normal", ""));
                }
            }
        } else {
            nodes.add(new FlowGraph.Node("s0", "ASSIGN", Labels.t("cases.s043", "접수 및 분류"), caseId, Labels.t("cases.s048", "완료"), "done", 0, null));
            String midTone = isDone ? "done" : (alert ? "error" : "active");
            String midBadge = isDone ? Labels.t("cases.s048", "완료") : host.stateLabel(currentState);
            nodes.add(new FlowGraph.Node("s1", "AGENT TODO", Labels.t("cases.planWait", "컴패니언 작업 단계 수립 대기"), currentState, midBadge, midTone, 1, null));
            nodes.add(new FlowGraph.Node("s2", "FINISH", Labels.t("cases.s009", "검증 완료 및 종결"), "verified", isDone ? Labels.t("cases.s048", "완료") : Labels.t("cases.s049", "예정"), isDone ? "done" : "neutral", 2, null));
            edges.add(new FlowGraph.Edge("s0", "s1", "active", ""));
            edges.add(new FlowGraph.Edge("s1", "s2", isDone ? "active" : "normal", ""));
        }

        Set<String> owners = new LinkedHashSet<>();
        for (JSONValue value : handoffs) {
            JSONObject handoff = value.isObject();
            if (handoff == null) continue;
            String id = str(handoff, "id"), from = str(handoff, "from"), to = (str(handoff,"node").isEmpty() ? "" : str(handoff,"node")+"/") + str(handoff, "to");
            String sourceStep = str(handoff,"todo_id").isEmpty() ? str(handoff,"step") : str(handoff,"todo_id");
            String origin = "owner-" + from + "-" + sourceStep;
            for (JSONValue candidate : handoffs) {
                if (candidate.isObject() != null && str(candidate.isObject(),"id").equals(sourceStep)) {origin = sourceStep; break;}
            }
            for (int i = 0; i < steps.size(); i++) {
                CaseStepItem step = steps.get(i);
                if (step.stepId.equals(str(handoff,"step")) && step.todos!=null) {
                    for (int n=0;n<step.todos.size();n++) {
                        JSONObject sub=step.todos.get(n).isObject();
                        if(sub!=null && str(sub,"step_id").equals(sourceStep)) {
                            origin="todo_"+step.stepId+"_"+sourceStep;
                            if (owners.add(origin)) {
                                nodes.add(new FlowGraph.Node(origin,from,str(sub,"title"),"","","neutral",-1,null));
                                edges.add(new FlowGraph.Edge("step_"+step.stepId,origin,"normal",""));
                            }
                            break;
                        }
                    }
                }
                if (origin.startsWith("todo_")) break;
                if (step.stepId.equals(sourceStep)) {origin = "step_" + step.stepId; break;}
            }
            if (origin.startsWith("owner-")) {
                String ownerTitle = str(handoff, "step").trim();
                if (from.isEmpty() && ownerTitle.isEmpty()) {
                    origin = !steps.isEmpty() ? ("step_" + steps.get(0).stepId) : "s0";
                } else if (owners.add(origin)) {
                    nodes.add(new FlowGraph.Node(origin, from.isEmpty() ? "HANDOFF" : from, ownerTitle.isEmpty() ? from : ownerTitle, "", "", "neutral", 0, null));
                }
            }
            String status = str(handoff, "status");
            String remoteNode = str(handoff, "node");
            String a2aState = bool(handoff, "failed") ? "failed" : "delivered".equals(status) ? "completed" : "running".equals(status) ? "working" : "submitted";
            String tone = bool(handoff,"failed") ? "error" : "delivered".equals(status) ? "done" : "running".equals(status) ? "active" : "neutral";
            Runnable inspect = () -> {
                peerDetails.textContent = "";
                add(peerDetails,"h4",from + " → " + to);
                field(peerDetails, Labels.t("cases.peerProtocol", "통신 프로토콜"), remoteNode.isEmpty() ? "A2A (" + a2aState + ")" : "A2A · " + remoteNode + " (" + a2aState + ")");
                if (!id.isEmpty()) field(peerDetails, Labels.t("remote.a2aTaskId", "A2A Task ID"), id);
                if (!str(handoff,"child_case").isEmpty()) host.caseLink(peerDetails,str(handoff,"child_case"),str(handoff,"child_case"));
                renderMarkdown(peerDetails,str(handoff,"request"));
                field(peerDetails,Labels.t("cases.peerExpected","기대 결과"),str(handoff,"expected"));
                if (!str(handoff,"result").isEmpty()) renderMarkdown(peerDetails, str(handoff,"result"));
                if (!str(handoff,"revision").isEmpty()) field(peerDetails,Labels.t("cases.peerRevision","작업 기준 커밋"),str(handoff,"revision"));
                if (!str(handoff,"commit").isEmpty()) field(peerDetails,Labels.t("cases.peerCommit","결과 커밋"),str(handoff,"commit"));
            };
            String badgeText = Labels.t("cases.peer."+status,status) + (remoteNode.isEmpty() ? "" : " · A2A");
            nodes.add(new FlowGraph.Node(id, to, str(handoff,"request"), str(handoff,"expected"), badgeText, tone, -1, inspect));
            edges.add(new FlowGraph.Edge(origin, id, "normal", from + " → " + to));
            if (!str(handoff,"result").isEmpty()) {
                nodes.add(new FlowGraph.Node(id+"-reply", from, str(handoff,"result"), str(handoff,"commit").isEmpty() ? str(handoff,"revision") : str(handoff,"commit"), Labels.t("cases.peer."+status,status), tone, -1, inspect));
                edges.add(new FlowGraph.Edge(id, id+"-reply", "normal", to + " → " + from));
            }
        }
        HTMLElement panel = FlowGraph.render(
                root(),
                "CASE PROGRESS GRAPH",
                Labels.t("cases.dynGraphTitle", "에이전트 작업 단계 그래프"),
                Labels.t("cases.s051", "현재 상태: ") + host.stateLabel(currentState),
                "stage-graph",
                null,
                nodes,
                edges
        );

        if (!handoffs.isEmpty()) panel.appendChild(peerDetails);
        if (canEditSteps) {
            HTMLDetailsElement editor = (HTMLDetailsElement) DomGlobal.document.createElement("details");
            editor.className = "case-steps-editor";
            HTMLElement edSum = add(editor, "summary", "");
            edSum.className = "form-summary";
            Icons.inline(edSum, Icons.COMPASS_DRAFTING);
            add(edSum, "span", Labels.t("cases.stepsEditSummary", "작업 단계 직접 편집"));

            add(editor, "p", Labels.t("cases.stepsEditHint",
                    "한 줄에 하나씩 `- [ ] @에이전트ID 할 일`, `- [-] 진행 중`, `- [x] 완료`, `- [!] 실패` 형식으로 입력하면 단계별로 컴패니언을 배정해 실행할 수 있습니다."))
                    .className = "panel-sub";

            add(editor, "p", Labels.t("cases.completionHint", "완료 조건은 담당자 뒤에 [report], [change], [go-test], [change+go-test]로 지정합니다. 프로젝트 승인 러너는 [test:ID]로 테스트 통과를, [change+test:ID]로 변경과 테스트 통과를 요구합니다. 예시 [test:gradle-test]. 명령과 인자는 입력할 수 없습니다.")).className = "panel-sub";
            HTMLElement ta = host.textareaField(editor, Labels.t("view.s021", "진행 단계"),
                Labels.t("cases.stepsPlaceholder", "- [ ] @backend 원인 파악 및 수정\n- [ ] @frontend UI 반영\n- [ ] 통합 검증"), 4);
            ta.id = "case-steps-textarea";
            StringBuilder initLines = new StringBuilder();
            for (CaseStepItem st : steps) {
                String mark = "done".equals(st.status) ? "x" : ("in_progress".equals(st.status) ? "-" : ("failed".equals(st.status) ? "!" : ("skipped".equals(st.status) ? "/" : " ")));
                if (initLines.length() > 0) initLines.append("\n");
                initLines.append("- [").append(mark).append("] ");
                if (!st.assignedSeat.isEmpty()) initLines.append("@").append(st.assignedSeat).append(" ");
                if (!st.completion.isEmpty()) initLines.append("[").append(st.completion).append("] ");
                initLines.append(st.title).append(" {#").append(st.stepId).append("}");
            }
            if (initLines.length() > 0) {
                setFieldValue(ta, initLines.toString());
            }

            HTMLElement edActions = add(editor, "div", "");
            edActions.className = "form-actions";
            actionWithIcon(edActions, Labels.t("cases.stepsPlanBtn", "리드 에이전트로 작업 단계 초안 생성"), () -> {
                Cases.currentGateway.planCaseSteps(caseId, "", "", r -> {});
            }, false, Icons.LIGHTBULB, false).id = "plan-case-steps-btn";
            actionWithIcon(edActions, Labels.t("cases.stepsSaveBtn", "진행 단계 반영"), () -> {
                JSONArray arr = new JSONArray();
                Set<String> reused = new LinkedHashSet<>();
                String idPrefix = "step_" + System.currentTimeMillis() + "_";
                for (String rawLine : fieldValue(ta).split("\n")) {
                    String line = rawLine.trim();
                    if (line.isEmpty()) continue;
                    String status = "pending";
                    String title = line;
                    if (line.startsWith("- [") && line.length() > 5 && line.charAt(4) == ']') {
                        char cMark = line.charAt(3);
                        if (cMark == 'x' || cMark == 'X') status = "done";
                        else if (cMark == '-' || cMark == '~' || cMark == '>') status = "in_progress";
                        else if (cMark == '!') status = "failed";
                        else if (cMark == '/') status = "skipped";
                        title = line.substring(5).trim();
                    } else if (line.startsWith("[") && line.length() > 3 && line.charAt(2) == ']') {
                        char cMark = line.charAt(1);
                        if (cMark == 'x' || cMark == 'X') status = "done";
                        else if (cMark == '-' || cMark == '~' || cMark == '>') status = "in_progress";
                        else if (cMark == '!') status = "failed";
                        else if (cMark == '/') status = "skipped";
                        title = line.substring(3).trim();
                    } else if (line.startsWith("- ")) {
                        title = line.substring(2).trim();
                    }
                    String stepSeat = "";
                    if (title.startsWith("@")) {
                        int sp = title.indexOf(' ');
                        if (sp > 1 && sp < title.length() - 1) {
                            stepSeat = title.substring(1, sp).trim();
                            if (stepSeat.endsWith(":")) stepSeat = stepSeat.substring(0, stepSeat.length() - 1);
                            title = title.substring(sp + 1).trim();
                        }
                    }
                    if (title.isEmpty()) continue;
                    JSONObject item = new JSONObject();
                    String stepId = idPrefix + arr.size();
                    String explicitId = "";
                    int marker = title.lastIndexOf(" {#");
                    if (marker > 0 && title.endsWith("}")) {
                        explicitId = title.substring(marker + 3, title.length() - 1);
                        title = title.substring(0, marker).trim();
                    }
                    item.put("title", new JSONString(title));
                    item.put("status", new JSONString(status));
                    if (!stepSeat.isEmpty()) item.put("assigned_seat", new JSONString(stepSeat));
                    for (CaseStepItem prev : steps) {
                        String oldTitle = prev.completion.isEmpty() ? prev.title : "[" + prev.completion + "] " + prev.title;
                        if ((explicitId.isEmpty() ? oldTitle.equals(title) && prev.assignedSeat.equals(stepSeat) : explicitId.equals(prev.stepId)) && reused.add(prev.stepId)) {
                            stepId = prev.stepId;
                            if (prev.todos != null) item.put("todos", prev.todos);
                            if (!prev.detail.isEmpty()) item.put("detail", new JSONString(prev.detail));
                            if (prev.assignedSeat.equals(stepSeat) && !prev.session.isEmpty()) item.put("assigned_session", new JSONString(prev.session));
                            break;
                        }
                    }
                    item.put("step_id", new JSONString(stepId));
                    arr.set(arr.size(), item);
                }
                Cases.currentGateway.updateCaseSteps(caseId, arr.toString(), r -> {});
            }, false, Icons.CHECK, false).id = "save-case-steps-btn";
            panel.appendChild(editor);
        }

        return panel;
    }


}
