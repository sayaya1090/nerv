package dev.sayaya.nerv.releases;

import com.google.gwt.json.client.JSONObject;
import com.google.gwt.json.client.JSONValue;
import dev.sayaya.nerv.bridge.Host;
import dev.sayaya.nerv.components.Icons;
import dev.sayaya.nerv.components.Labels;
import elemental2.dom.DomGlobal;
import elemental2.dom.Element;
import elemental2.dom.HTMLDetailsElement;
import elemental2.dom.HTMLElement;

import java.util.ArrayList;
import java.util.List;
import java.util.Map;
import java.util.Set;

import static dev.sayaya.nerv.components.View.*;

final class ReleasePRAndCIPanel {
    private final Releases host;

    ReleasePRAndCIPanel(Releases host) {
        this.host = host;
    }

    void renderReleasePRGate(HTMLElement card, String relId, String relState, boolean canManage, JSONObject prRep) {
        if (prRep == null) return;
        List<String> references = Releases.strings(prRep, "reference_urls");
        if (!references.isEmpty()) {
            HTMLElement refs = add(card, "div", Labels.t("releases.prReferences", "케이스 답변의 참고 PR"));
            for (String url : references) {
                HTMLElement link = add(refs, "a", " " + url);
                link.setAttribute("href", url);
                link.setAttribute("target", "_blank");
                link.setAttribute("rel", "noopener noreferrer");
            }
        }
        List<JSONObject> prs = Releases.objects(prRep, "pull_requests");
        if (prs.isEmpty()) return;
        int openCount = (int) num(prRep, "open_count");
        int mergedCount = (int) num(prRep, "merged_count");
        int conflictCount = (int) num(prRep, "conflict_count");
        boolean allMerged = bool(prRep, "all_merged");
        boolean deployable = !"released".equals(relState) && !"rolled_back".equals(relState)
                && !"deploying".equals(relState) && !"rolling_back".equals(relState);

        HTMLElement box = add(card, "details", "");
        box.className = "inquiry-box release-pr-gate-box" + (allMerged ? " is-all-merged" : "");
        if (!allMerged) {
            box.setAttribute("open", "");
        }

        HTMLElement head = add(box, "summary", "");
        head.className = "release-pr-gate-summary";

        String summaryBadge = allMerged
                ? "✓ " + Labels.t("releases.prAllMerged", "PR 모두 Merged") + " (" + mergedCount + "/" + prs.size() + ")"
                : Labels.t("releases.prOpenCount", "Open PR") + " " + openCount + "건"
                    + (conflictCount > 0 ? " · " + Labels.t("releases.prConflictCount", "충돌") + " " + conflictCount + "건" : "");
        HTMLElement title = add(head, "strong", Labels.t("releases.prGateTitle", "포함 케이스 PR Merge 게이트") + " — " + summaryBadge);
        title.style.setProperty("font-size", "0.84rem");

        if (canManage && deployable && openCount > 0 && conflictCount == 0) {
            HTMLElement mergeAllBtn = actionWithIcon(head,
                    Labels.t("releases.prMergeAll", "Open PR 일괄 Merge + SHA 갱신"),
                    () -> Host.mergeReleasePRs(relId, 0, "", "squash", Labels.t("releases.prMergeAllLabel", "{0}건 일괄 Merge", String.valueOf(openCount))),
                    true, Icons.CODE_BRANCH, false);
            mergeAllBtn.id = "merge-all-prs-btn";
            mergeAllBtn.addEventListener("click", evt -> evt.stopPropagation());
        } else if (canManage && deployable && conflictCount > 0) {
            HTMLElement hint = add(box, "p", Labels.t("releases.prConflictHint",
                    "Merge 충돌이 감지된 PR 옆의 '충돌 자동 해결'을 누르면 최신 기본 브랜치를 자동 Merge하거나 컴패니언에게 충돌 해소를 즉시 위임합니다."));
            hint.className = "inquiry-caution";
            hint.style.setProperty("margin", "6px 0 0");
            hint.style.setProperty("font-size", "0.78rem");
        }

        HTMLElement list = add(box, "div", "");
        list.style.setProperty("display", "flex");
        list.style.setProperty("flex-direction", "column");
        list.style.setProperty("gap", "6px");
        list.style.setProperty("margin-top", "8px");

        for (JSONObject pr : prs) {
            String cid = str(pr, "case_id");
            int number = (int) num(pr, "number");
            String repo = str(pr, "repo");
            String prLabel = repo.isEmpty() ? "PR #" + number : repo + "#" + number;
            String prUrl = str(pr, "url");
            String prState = str(pr, "state");
            boolean merged = bool(pr, "merged");
            boolean draft = bool(pr, "draft");
            boolean hasConflict = pr.containsKey("mergeable") && pr.get("mergeable").isBoolean() != null
                    && !pr.get("mergeable").isBoolean().booleanValue();
            String headBr = str(pr, "head_branch");
            String baseBr = str(pr, "base_branch");
            String ciStatus = str(pr, "ci_status");
            String ciSummary = str(pr, "ci_summary");
            String errMsg = str(pr, "error");

            HTMLElement rowEl = add(list, "div", "");
            rowEl.className = "release-pr-row";
            rowEl.style.setProperty("display", "flex");
            rowEl.style.setProperty("align-items", "center");
            rowEl.style.setProperty("justify-content", "space-between");
            rowEl.style.setProperty("gap", "8px");
            rowEl.style.setProperty("flex-wrap", "wrap");
            rowEl.style.setProperty("font-size", "0.82rem");

            HTMLElement left = add(rowEl, "div", "");
            left.style.setProperty("display", "flex");
            left.style.setProperty("align-items", "center");
            left.style.setProperty("gap", "6px");
            left.style.setProperty("flex-wrap", "wrap");

            if (!cid.isEmpty()) {
                HTMLElement cidPill = add(left, "span", cid);
                cidPill.className = "tone-info";
                cidPill.style.setProperty("padding", "2px 6px");
                cidPill.style.setProperty("border-radius", "6px");
                cidPill.style.setProperty("font-weight", "600");
            }
            if (!prUrl.isEmpty()) {
                HTMLElement link = add(left, "a", prLabel);
                link.setAttribute("href", prUrl);
                link.setAttribute("target", "_blank");
                link.setAttribute("rel", "noopener noreferrer");
                link.style.setProperty("font-weight", "600");
            } else {
                add(left, "strong", prLabel);
            }
            if (!headBr.isEmpty() && !baseBr.isEmpty()) {
                add(left, "span", headBr + " → " + baseBr).style.setProperty("opacity", "0.8");
            }

            String stateLabel;
            String stateTone;
            if (merged) {
                stateLabel = Labels.t("releases.prStateMerged", "Merged");
                stateTone = "tone-done";
            } else if (!errMsg.isEmpty()) {
                stateLabel = Labels.t("releases.prStateError", "조회 오류");
                stateTone = "tone-error";
            } else if ("open".equals(prState) && hasConflict) {
                stateLabel = Labels.t("releases.prStateConflict", "Merge 충돌");
                stateTone = "tone-error";
            } else if ("open".equals(prState) && draft) {
                stateLabel = "Draft";
                stateTone = "tone-warn";
            } else if ("open".equals(prState)) {
                stateLabel = Labels.t("releases.prStateOpen", "Open");
                stateTone = "tone-warn";
            } else if ("closed".equals(prState)) {
                stateLabel = Labels.t("releases.prStateClosed", "Closed");
                stateTone = "tone-error";
            } else {
                stateLabel = prState.isEmpty() ? Labels.t("releases.prStateUnknown", "미확인") : prState;
                stateTone = "tone-warn";
            }
            HTMLElement stPill = add(left, "span", stateLabel);
            stPill.className = stateTone;
            stPill.style.setProperty("padding", "2px 7px");
            stPill.style.setProperty("border-radius", "999px");
            stPill.style.setProperty("font-weight", "600");

            if (!merged && !ciStatus.isEmpty() && !"unknown".equals(ciStatus)) {
                String ciLabel = "CI " + ("passed".equals(ciStatus) ? Labels.t("releases.ciPassed", "통과") : ("failed".equals(ciStatus) ? Labels.t("releases.ciFailed", "실패") : Labels.t("releases.ciRunning", "진행 중")));
                if (!ciSummary.isEmpty()) ciLabel += " (" + ciSummary + ")";
                HTMLElement ciPill = add(left, "span", ciLabel);
                ciPill.className = "passed".equals(ciStatus) ? "tone-done" : ("failed".equals(ciStatus) ? "tone-error" : "tone-active");
                ciPill.style.setProperty("padding", "2px 7px");
                ciPill.style.setProperty("border-radius", "999px");
            }

            if (canManage && deployable && (merged || ("open".equals(prState) && !draft && !hasConflict))) {
                final int targetNum = number;
                final String targetLabel = merged ? Labels.t("releases.prReconcile", "Merge 결과 동기화") : cid;
                HTMLElement mergeBtn = actionWithIcon(rowEl,
                        merged ? Labels.t("releases.prReconcile", "Merge 결과 동기화") : Labels.t("releases.prMergeOne", "Squash Merge"),
                        () -> Host.mergeReleasePRs(relId, targetNum, repo, "squash", targetLabel),
                        false, Icons.CODE_BRANCH, false);
                mergeBtn.id = "merge-pr-" + str(pr, "repo") + "-" + number + "-btn";
            } else if (canManage && deployable && !merged && "open".equals(prState) && hasConflict && !cid.isEmpty()) {
                final String conflictCaseId = cid;
                final String conflictLabel = prLabel + " (" + cid + ")";
                HTMLElement resolveBtn = actionWithIcon(rowEl,
                        Labels.t("releases.prResolveConflict", "충돌 자동 해결"),
                        () -> Host.resolveCaseConflict(conflictCaseId, conflictLabel),
                        true, Icons.ARROWS_ROTATE, false);
                resolveBtn.id = "resolve-conflict-" + cid + "-btn";
            }
        }
    }

    HTMLElement renderConnectorWorkflowsPanel(List<JSONObject> connectorCI, boolean loading) {
        HTMLDetailsElement section = (HTMLDetailsElement) DomGlobal.document.createElement("details");
        section.className = "flow-panel connector-workflows-panel";
        root().appendChild(section);
        HTMLElement head = add(section, "summary", "");
        head.className = "panel-head form-summary";
        add(head, "p", "REPOSITORY WORKFLOWS").className = "panel-kicker";
        add(head, "h2", Labels.t("releases.s080", "연결 저장소 GitHub 워크플로 현황")).className = "panel-title";
        HTMLElement bodyWrap = add(section, "div", "");
        bodyWrap.className = "connector-workflows-body";
        populateConnectorWorkflowsBody(section, connectorCI, loading);
        return section;
    }

    void populateConnectorWorkflowsBody(HTMLElement section, List<JSONObject> connectorCI, boolean loading) {
        HTMLElement bodyWrap = (HTMLElement) section.querySelector(".connector-workflows-body");
        if (bodyWrap == null) return;
        while (bodyWrap.firstChild != null) bodyWrap.removeChild(bodyWrap.firstChild);
        if (loading) {
            add(bodyWrap, "p", Labels.t("releases.s081", "연결된 저장소의 최신 워크플로 상태를 불러오는 중…")).className = "inquiry-caution";
            return;
        }
        if (connectorCI.isEmpty()) {
            section.remove();
            return;
        }
        HTMLElement grid = add(bodyWrap, "div", "");
        grid.className = "form-grid";
        for (JSONObject rep : connectorCI) {
            String overall = str(rep, "overall_status");
            String errText = str(rep, "error");
            boolean hasErr = !errText.isEmpty() && ("missing".equals(overall) || overall.isEmpty());
            String tone = hasErr ? "error"
                    : ("passed".equals(overall) ? "done"
                    : ("running".equals(overall) ? "active"
                    : ("failed".equals(overall) ? "error" : "warn")));
            String badge = hasErr ? Labels.t("view.s053", "조회 오류") : (overall.isEmpty() ? "missing" : overall);
            String sha = str(rep, "candidate_sha");
            if (sha.length() > 7) sha = sha.substring(0, 7);
            String sub = str(rep, "repo") + (sha.isEmpty() ? "" : (" @ " + sha));
            HTMLElement card = cardIn(grid, str(rep, "connector"), sub, badge, tone);
            renderCIReport(card, rep);
        }
    }

}
