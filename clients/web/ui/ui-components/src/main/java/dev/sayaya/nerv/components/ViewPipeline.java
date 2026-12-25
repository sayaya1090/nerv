package dev.sayaya.nerv.components;

import com.google.gwt.json.client.*;
import elemental2.dom.*;
import jsinterop.base.Js;
import java.util.ArrayList;
import java.util.List;

import static dev.sayaya.nerv.components.View.*;

final class ViewPipeline {
    private ViewPipeline() {}

    static void dynamicCasePipeline(Element parent, List<CasePipelineRow> rows) {
        HTMLElement panel = add(parent, "section", "");
        panel.className = "flow-panel stage-pipeline dynamic-stage-pipeline";
        HTMLElement head = add(panel, "header", "");
        head.className = "panel-head";
        HTMLElement titles = add(head, "div", "");
        HTMLElement eb = add(titles, "p", "STAGE PIPELINE");
        eb.className = "eyebrow";
        add(titles, "h3", Labels.t("view.s002", "단계별 케이스 진행 파이프라인"));
        HTMLElement sub = add(head, "span", Labels.t("cases.dynPipeSub", "케이스별 에이전트 작업 단계 — 항목을 누르면 상세 화면으로 진입합니다"));
        sub.className = "panel-sub";

        HTMLElement grid = add(panel, "div", "");
        grid.className = "case-pipeline-rows";
        for (CasePipelineRow r : rows) {
            boolean isDone = "verified".equals(r.state) || "closed".equals(r.state);
            boolean isAlert = "at_risk".equals(r.state) || "blocked_on_decision".equals(r.state);
            HTMLElement rowEl = add(grid, "div", "");
            rowEl.className = "case-pipeline-row";
            rowEl.setAttribute("data-tone", isAlert ? "warn" : (isDone ? "done" : (r.activeRun ? "active" : "neutral")));

            HTMLElement meta = add(rowEl, "button", "");
            meta.setAttribute("type", "button");
            meta.className = "case-pipe-meta pipeline-chip";
            meta.setAttribute("data-case-id", r.caseId);
            if (r.onClick != null) {
                meta.addEventListener("click", evt -> r.onClick.run());
            }
            HTMLElement metaTop = add(meta, "div", "");
            metaTop.className = "case-pipe-meta-top";
            add(metaTop, "code", r.caseId).className = "case-pipe-id";

            int doneCnt = 0;
            for (CaseStepItem st : r.steps) {
                if ("done".equals(st.status)) doneCnt++;
            }
            String summaryBadge = !r.steps.isEmpty()
                    ? (doneCnt + " / " + r.steps.size())
                    : r.stateLabel;
            HTMLElement badge = add(metaTop, "small", summaryBadge);
            badge.setAttribute("data-tone", isAlert ? "warn" : (isDone ? "done" : (r.activeRun ? "active" : "neutral")));

            add(meta, "strong", r.goal).className = "case-pipe-goal";
            if (!r.assignedSeat.isEmpty()) {
                add(meta, "span", r.assignedSeat).className = "case-pipe-seat";
            }

            HTMLElement stepsTrack = add(rowEl, "div", "");
            stepsTrack.className = "case-pipe-steps";
            if (!r.steps.isEmpty()) {
                for (int i = 0; i < r.steps.size(); i++) {
                    CaseStepItem st = r.steps.get(i);
                    String pillState = mapCaseStepTone(st.status);
                    HTMLElement pill = add(stepsTrack, "span", "");
                    pill.className = "stepper-pill";
                    pill.setAttribute("data-step", pillState);
                    if ("done".equals(pillState)) Icons.inline(pill, Icons.CHECK);
                    else if ("alert".equals(pillState)) Icons.inline(pill, Icons.TRIANGLE_EXCLAMATION_SOLID);
                    else if ("active".equals(pillState)) Icons.inline(pill, Icons.BOLT);
                    pill.appendChild(DomGlobal.document.createTextNode((i + 1) + ". " + st.title));
                }
            } else {
                HTMLElement waitPill = add(stepsTrack, "span", "");
                waitPill.className = "stepper-pill";
                String fallbackStep = isDone ? "done" : (isAlert ? "alert" : (r.activeRun ? "active" : "pending"));
                waitPill.setAttribute("data-step", fallbackStep);
                if ("done".equals(fallbackStep)) Icons.inline(waitPill, Icons.CHECK);
                else if ("alert".equals(fallbackStep)) Icons.inline(waitPill, Icons.TRIANGLE_EXCLAMATION_SOLID);
                else if ("active".equals(fallbackStep)) Icons.inline(waitPill, Icons.BOLT);
                String msg = isDone ? r.stateLabel
                        : (isAlert ? r.stateLabel : Labels.t("cases.planWait", "컴패니언 작업 단계 수립 대기"));
                waitPill.appendChild(DomGlobal.document.createTextNode(msg));
            }
        }
    }

    static void dynamicStageStepper(HTMLElement track, List<CaseStepItem> steps, String state) {
        if (steps.isEmpty()) {
            boolean done = "verified".equals(state) || "closed".equals(state);
            boolean alert = "at_risk".equals(state) || "blocked_on_decision".equals(state);
            updateStagePill(track, "summary-empty", done ? "done" : alert ? "alert" : "pending",
                    done ? Labels.t("view.s020", "검증 통과") : Labels.t("cases.planWait", "컴패니언 작업 단계 수립 대기"));
        }
        for (int i = 0; i < steps.size(); i++) {
            CaseStepItem item = steps.get(i);
            updateStagePill(track, "summary-step-" + item.stepId, mapCaseStepTone(item.status), (i + 1) + ". " + item.title);
        }
    }

    private static void updateStagePill(HTMLElement track, String key, String tone, String label) {
        HTMLElement pill = panelAt(track, key, () -> add(root(), "span", "").className = "stepper-pill");
        if (tone.equals(pill.getAttribute("data-step")) && label.equals(pill.textContent)) return;
        pill.setAttribute("data-step", tone);
        pill.textContent = "";
        if ("done".equals(tone)) Icons.inline(pill, Icons.CHECK);
        else if ("alert".equals(tone)) Icons.inline(pill, Icons.TRIANGLE_EXCLAMATION_SOLID);
        else if ("active".equals(tone)) Icons.inline(pill, Icons.BOLT);
        pill.appendChild(DomGlobal.document.createTextNode(label));
    }

    private static String mapCaseStepTone(String status) {
        if ("done".equals(status)) return "done";
        if ("in_progress".equals(status)) return "active";
        if ("failed".equals(status)) return "alert";
        return "pending";
    }

    static void stageStepper(Element parent, String state) {
        String[] labels = new String[]{Labels.t("view.s016", "조사"), Labels.t("view.s017", "실행 계획 작성"), Labels.t("view.s018", "계획 승인 대기"), Labels.t("view.s019", "실행 및 검증"), Labels.t("view.s020", "검증 통과")};
        int active = pipelineStageIndex(state);
        boolean alert = "at_risk".equals(state) || "blocked_on_decision".equals(state);

        HTMLElement bar = add(parent, "div", "");
        bar.className = "stage-stepper";
        bar.setAttribute("role", "group");
        bar.setAttribute("aria-label", Labels.t("view.s021", "진행 단계"));
        for (int i = 0; i < labels.length; i++) {
            String stepState = i < active ? "done" : (i == active ? (alert ? "alert" : "active") : "pending");
            HTMLElement pill = add(bar, "span", "");
            pill.className = "stepper-pill";
            pill.setAttribute("data-step", stepState);
            if ("done".equals(stepState)) Icons.inline(pill, Icons.CHECK);
            else if ("alert".equals(stepState)) Icons.inline(pill, Icons.TRIANGLE_EXCLAMATION_SOLID);
            else if ("active".equals(stepState)) Icons.inline(pill, Icons.BOLT);
            pill.appendChild(DomGlobal.document.createTextNode((i + 1) + ". " + labels[i]));
        }
    }

    static int pipelineStageIndex(String state) {
        if (state == null) return 0;
        switch (state) {
            case "pact_drafted":
                return 1;
            case "crest_review":
            case "blocked_on_decision":
                return 2;
            case "cell_running":
            case "gate_checking":
            case "integrating":
                return 3;
            case "verified":
            case "closed":
                return 4;
            default:
                return 0;
        }
    }
}
