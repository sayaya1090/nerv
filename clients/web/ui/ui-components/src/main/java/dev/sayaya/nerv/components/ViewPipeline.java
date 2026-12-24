package dev.sayaya.nerv.components;

import com.google.gwt.json.client.*;
import elemental2.dom.*;
import jsinterop.base.Js;
import java.util.ArrayList;
import java.util.List;

import static dev.sayaya.nerv.components.View.*;

final class ViewPipeline {
    private ViewPipeline() {}

    static void stagePipeline(Element parent, List<HillPin> pins) {
        HTMLElement panel = add(parent, "section", "");
        panel.className = "flow-panel stage-pipeline";
        HTMLElement head = add(panel, "header", "");
        head.className = "panel-head";
        HTMLElement titles = add(head, "div", "");
        HTMLElement eb = add(titles, "p", "STAGE PIPELINE");
        eb.className = "eyebrow";
        add(titles, "h3", Labels.t("view.s002", "단계별 케이스 진행 파이프라인"));
        HTMLElement sub = add(head, "span", Labels.t("view.s003", "케이스 칩을 누르면 하위 상세 계층으로 진입합니다"));
        sub.className = "panel-sub";

        String[][] defs = new String[][]{
                {"01", Labels.t("view.s004", "원인 및 해법 조사"), Labels.t("view.s005", "재현 증거 및 근본 원인 파악")},
                {"02", Labels.t("view.s006", "실행 계획 작성"), Labels.t("view.s007", "작업 및 검증 기준 구성")},
                {"03", Labels.t("view.s008", "실행 계획 승인 대기"), Labels.t("view.s009", "실행 계획 승인 / 반출 승인 / 결정 요청")},
                {"04", Labels.t("view.s010", "실행 및 검증"), Labels.t("view.s011", "격리 작업공간 실행 및 검증 확인")},
                {"05", Labels.t("view.s012", "검증 통과 및 종결"), Labels.t("view.s013", "통합 작업공간 병합 및 정본 산출물 등록")}
        };
        List<List<HillPin>> buckets = new ArrayList<>(defs.length);
        for (int i = 0; i < defs.length; i++) buckets.add(new ArrayList<>());
        for (HillPin hp : pins) {
            buckets.get(pipelineStageIndex(hp.state)).add(hp);
        }

        HTMLElement track = add(panel, "div", "");
        track.className = "pipeline-track";
        for (int i = 0; i < defs.length; i++) {
            List<HillPin> list = buckets.get(i);
            boolean hasAlert = false;
            for (HillPin hp : list) {
                if ("at_risk".equals(hp.state) || "blocked_on_decision".equals(hp.state)) {
                    hasAlert = true;
                    break;
                }
            }
            HTMLElement step = add(track, "div", "");
            step.className = "pipeline-step";
            String tone = hasAlert ? "warn" : (!list.isEmpty() ? (i == 4 ? "done" : "active") : "neutral");
            step.setAttribute("data-tone", tone);
            if (list.isEmpty()) step.setAttribute("data-empty", "true");

            HTMLElement stepTop = add(step, "div", "");
            stepTop.className = "pipeline-step-head";
            HTMLElement stepNo = add(stepTop, "code", defs[i][0]);
            stepNo.className = "pipeline-step-no";
            HTMLElement cnt = add(stepTop, "b", list.size() + Labels.t("view.s014", "건"));
            cnt.className = "lane-count";

            Icons.Icon[] stepIcons = new Icons.Icon[]{
                    Icons.MAGNIFYING_GLASS, Icons.COMPASS_DRAFTING, Icons.SHIELD_CHECK, Icons.GEARS, Icons.CIRCLE_CHECK_SOLID
            };
            HTMLElement title = add(step, "div", "");
            title.className = "pipeline-step-title";
            Icons.inline(title, stepIcons[i]);
            title.appendChild(DomGlobal.document.createTextNode(defs[i][1]));
            HTMLElement desc = add(step, "div", defs[i][2]);
            desc.className = "pipeline-step-desc";

            HTMLElement items = add(step, "div", "");
            items.className = "pipeline-items";
            if (list.isEmpty()) {
                HTMLElement none = add(items, "span", Labels.t("view.s015", "진행 건 없음"));
                none.className = "pipeline-empty";
            } else {
                for (HillPin hp : list) {
                    boolean alert = "at_risk".equals(hp.state) || "blocked_on_decision".equals(hp.state);
                    HTMLElement chip = add(items, "md-assist-chip", "");
                    chip.setAttribute("label", hp.id + (hp.label.isEmpty() ? "" : " - " + hp.label));
                    chip.className = "pipeline-chip";
                    chip.setAttribute("data-case-id", hp.id);
                    Icons.slot(chip, "icon", alert ? Icons.TRIANGLE_EXCLAMATION_SOLID : (i == 4 ? Icons.CIRCLE_CHECK : Icons.FOLDER_OPEN));
                    if (alert) chip.setAttribute("data-alert", "true");
                    if (hp.onClick != null) {
                        chip.addEventListener("click", evt -> hp.onClick.run());
                    }
                }
            }
        }
    }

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
