package dev.sayaya.nerv.releases;

import com.google.gwt.json.client.JSONObject;
import com.google.gwt.json.client.JSONValue;
import dev.sayaya.nerv.bridge.Host;
import dev.sayaya.nerv.components.EntityLinks;
import dev.sayaya.nerv.components.Icons;
import dev.sayaya.nerv.components.Labels;
import elemental2.dom.DomGlobal;
import elemental2.dom.Element;
import elemental2.dom.HTMLDetailsElement;
import elemental2.dom.HTMLElement;

import java.util.ArrayList;
import java.util.HashMap;
import java.util.List;
import java.util.Map;
import java.util.Set;

import static dev.sayaya.nerv.components.View.*;

final class ReleasePRAndCIPanel {
    private final Releases host;

    ReleasePRAndCIPanel(Releases host) {
        this.host = host;
    }

    static boolean isPRCaseCompleted(JSONObject pr, Map<String, JSONObject> caseById) {
        if (pr == null) return false;
        if (pr.containsKey("case_completed") && pr.get("case_completed") != null && pr.get("case_completed").isBoolean() != null) {
            return pr.get("case_completed").isBoolean().booleanValue();
        }
        if (caseById == null) return false;
        String cid = str(pr, "case_id").trim();
        if (cid.isEmpty()) return false;
        JSONObject c = caseById.get(cid);
        if (c == null || bool(c, "aborted")) return false;
        String st = str(c, "state").trim().toLowerCase();
        return "verified".equals(st) || "closed".equals(st);
    }

    void renderReleasePRGate(HTMLElement card, String relId, String relState, boolean canManage, JSONObject prRep) {
        renderReleasePRGate(card, relId, relState, canManage, prRep, null);
    }

    void renderReleasePRGate(HTMLElement card, String relId, String relState, boolean canManage, JSONObject prRep, List<JSONObject> cases) {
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
        Map<String, JSONObject> caseById = new HashMap<>();
        if (cases != null) {
            for (JSONObject c : cases) {
                String cid = str(c, "case_id").trim();
                if (!cid.isEmpty()) caseById.put(cid, c);
            }
        }
        List<JSONObject> visiblePRs = new ArrayList<>();
        int visibleOpenCount = 0;
        int visibleMergedCount = 0;
        int visibleConflictCount = 0;
        for (JSONObject pr : prs) {
            if (!isPRCaseCompleted(pr, caseById)) continue;
            visiblePRs.add(pr);
            boolean merged = bool(pr, "merged");
            String prState = str(pr, "state");
            String errMsg = str(pr, "error");
            boolean hasConflict = pr.containsKey("mergeable") && pr.get("mergeable").isBoolean() != null
                    && !pr.get("mergeable").isBoolean().booleanValue();
            if (merged && errMsg.isEmpty()) {
                visibleMergedCount++;
            } else if ("open".equals(prState)) {
                visibleOpenCount++;
                if (hasConflict) visibleConflictCount++;
            }
        }
        int hiddenCount = prs.size() - visiblePRs.size();
        boolean allMerged = !visiblePRs.isEmpty() && hiddenCount == 0
                && visibleOpenCount == 0 && visibleConflictCount == 0
                && visibleMergedCount == visiblePRs.size() && bool(prRep, "all_merged");
        boolean deployable = !"released".equals(relState) && !"rolled_back".equals(relState)
                && !"deploying".equals(relState) && !"rolling_back".equals(relState);

        HTMLElement box = add(card, "details", "");
        box.className = "inquiry-box release-pr-gate-box" + (allMerged ? " is-all-merged" : "");
        if (!allMerged) {
            box.setAttribute("open", "");
        }

        HTMLElement head = add(box, "summary", "");
        head.className = "release-pr-gate-summary";

        String hiddenSuffix = hiddenCount > 0
                ? " · " + Labels.t("releases.prHiddenIncompleteCount", "미완료 숨김 {0}건", hiddenCount)
                : "";
        String summaryBadge;
        if (visiblePRs.isEmpty()) {
            summaryBadge = Labels.t("releases.prNoCompletedTargets", "병합 대상 없음") + hiddenSuffix;
        } else if (allMerged) {
            summaryBadge = "✓ " + Labels.t("releases.prAllMerged", "PR 모두 Merged") + " (" + visibleMergedCount + "/" + visiblePRs.size() + ")";
        } else if (visibleOpenCount == 0 && visibleConflictCount == 0 && visibleMergedCount == visiblePRs.size()) {
            summaryBadge = "✓ " + Labels.t("releases.prCompletedMerged", "완료 케이스 PR Merged") + " (" + visibleMergedCount + "/" + visiblePRs.size() + ")" + hiddenSuffix;
        } else {
            summaryBadge = Labels.t("releases.prOpenCountNum", "Open PR {0}건", visibleOpenCount)
                    + (visibleConflictCount > 0 ? " · " + Labels.t("releases.prConflictCountNum", "충돌 {0}건", visibleConflictCount) : "")
                    + hiddenSuffix;
        }
        HTMLElement title = add(head, "strong", Labels.t("releases.prGateTitle", "포함 케이스 PR Merge 게이트") + " — " + summaryBadge);
        title.style.setProperty("font-size", "0.84rem");

        String branchHead = str(prRep, "branch_head_sha");
        if (!branchHead.isEmpty()) {
            HTMLElement tip = add(head, "span", Labels.t("releases.prBranchHead", "릴리즈 브랜치 HEAD") + " " + branchHead.substring(0, Math.min(8, branchHead.length())));
            tip.setAttribute("title", branchHead);
            tip.className = "release-pr-head";
        }
        if (canManage && deployable && visibleOpenCount > 0 && visibleConflictCount == 0) {
            final int batchCount = visibleOpenCount;
            HTMLElement mergeAllBtn = actionWithIcon(head,
                    Labels.t("releases.prMergeAll", "Open PR 일괄 Merge + SHA 갱신"),
                    () -> Releases.currentGateway.mergeReleasePRs(relId, 0, "", "squash", Labels.t("releases.prMergeAllLabel", "{0}건 일괄 Merge", String.valueOf(batchCount))),
                    true, Icons.CODE_BRANCH, false);
            mergeAllBtn.id = "merge-all-prs-btn";
            mergeAllBtn.addEventListener("click", evt -> evt.stopPropagation());
        } else if (canManage && deployable && visibleConflictCount > 0) {
            HTMLElement hint = add(box, "p", Labels.t("releases.prConflictHint",
                    "Merge 충돌이 감지된 PR 옆의 '충돌 자동 해결'을 누르면 최신 기본 브랜치를 자동 Merge하거나 컴패니언에게 충돌 해소를 즉시 위임합니다."));
            hint.className = "inquiry-caution";
            hint.style.setProperty("margin", "6px 0 0");
            hint.style.setProperty("font-size", "0.78rem");
        }

        if (visiblePRs.isEmpty()) {
            HTMLElement emptyNote = add(box, "p", Labels.t("releases.prIncompleteHiddenHint",
                    "미완료 케이스 PR {0}건은 완료 후 이 패널에 표시됩니다. 진행 상황·CI·차단 사유는 기존 케이스 목록에서 확인할 수 있습니다.",
                    hiddenCount));
            emptyNote.className = "inquiry-caution release-pr-empty-note";
            emptyNote.style.setProperty("margin", "8px 0 0");
            emptyNote.style.setProperty("font-size", "0.78rem");
            return;
        }

        HTMLElement list = add(box, "div", "");
        list.style.setProperty("display", "flex");
        list.style.setProperty("flex-direction", "column");
        list.style.setProperty("gap", "6px");
        list.style.setProperty("margin-top", "8px");

        for (JSONObject pr : visiblePRs) {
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
                EntityLinks.link(left, cid, cid, "tone-info rel-pr-case-link", null);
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
                        () -> Releases.currentGateway.mergeReleasePRs(relId, targetNum, repo, "squash", targetLabel),
                        false, Icons.CODE_BRANCH, false);
                mergeBtn.id = "merge-pr-" + str(pr, "repo") + "-" + number + "-btn";
            } else if (canManage && deployable && !merged && "open".equals(prState) && hasConflict && !cid.isEmpty()) {
                final String conflictCaseId = cid;
                final String conflictLabel = prLabel + " (" + cid + ")";
                HTMLElement resolveBtn = actionWithIcon(rowEl,
                        Labels.t("releases.prResolveConflict", "충돌 자동 해결"),
                        () -> Releases.currentGateway.resolveCaseConflict(conflictCaseId, conflictLabel),
                        true, Icons.ARROWS_ROTATE, false);
                resolveBtn.id = "resolve-conflict-" + cid + "-btn";
            }
        }
    }

    HTMLElement renderConnectorWorkflowsPanel(List<JSONObject> connectorCI, boolean loading) {
        return renderConnectorWorkflowsPanel(connectorCI, loading, null);
    }

    HTMLElement renderConnectorWorkflowsPanel(List<JSONObject> connectorCI, boolean loading, JSONObject scopedRelease) {
        HTMLDetailsElement section = (HTMLDetailsElement) DomGlobal.document.createElement("details");
        section.className = "flow-panel connector-workflows-panel";
        root().appendChild(section);
        HTMLElement head = add(section, "summary", "");
        head.className = "panel-head form-summary";
        add(head, "p", "REPOSITORY WORKFLOWS").className = "panel-kicker";
        add(head, "h2", Labels.t("releases.s080", "연결 저장소 GitHub 워크플로 현황")).className = "panel-title";
        HTMLElement bodyWrap = add(section, "div", "");
        bodyWrap.className = "connector-workflows-body";
        populateConnectorWorkflowsBody(section, connectorCI, loading, scopedRelease);
        return section;
    }

    void populateConnectorWorkflowsBody(HTMLElement section, List<JSONObject> connectorCI, boolean loading) {
        populateConnectorWorkflowsBody(section, connectorCI, loading, null);
    }

    void populateConnectorWorkflowsBody(HTMLElement section, List<JSONObject> connectorCI, boolean loading, JSONObject scopedRelease) {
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
        List<JSONObject> displayList = connectorCI;
        boolean matchedOnly = false;
        if (scopedRelease != null) {
            String relSha = str(scopedRelease, "candidate_sha").trim().toLowerCase();
            JSONObject deployment = obj(scopedRelease, "deployment");
            if (relSha.isEmpty() && deployment != null) {
                relSha = str(deployment, "candidate_sha").trim().toLowerCase();
            }
            String relBranch = str(scopedRelease, "release_branch").trim();
            String relRepo = str(scopedRelease, "target_repo_id").trim().toLowerCase();
            List<JSONObject> matched = new ArrayList<>();
            for (JSONObject rep : connectorCI) {
                String repSha = str(rep, "candidate_sha").trim().toLowerCase();
                String repBranch = str(rep, "branch").trim();
                String repRepo = str(rep, "repo").trim().toLowerCase();
                boolean shaHit = !relSha.isEmpty() && !repSha.isEmpty()
                        && (repSha.startsWith(relSha) || relSha.startsWith(repSha));
                boolean branchHit = !relBranch.isEmpty() && !repBranch.isEmpty() && relBranch.equals(repBranch);
                boolean repoHit = !relRepo.isEmpty() && !repRepo.isEmpty()
                        && (repRepo.equals(relRepo) || repRepo.endsWith("/" + relRepo));
                if (!relRepo.isEmpty() && !repRepo.isEmpty() && !repoHit) continue;
                // Repository alone cannot distinguish parallel releases.
                boolean comparableSha = !relSha.isEmpty() && !repSha.isEmpty();
                if (comparableSha ? shaHit : branchHit) {
                    matched.add(rep);
                }
            }
            if (!matched.isEmpty()) {
                displayList = matched;
                matchedOnly = true;
            } else {
                String ver = str(scopedRelease, "version").trim();
                String rid = str(scopedRelease, "release_id").trim();
                String lbl = ver.isEmpty() ? rid : ver;
                add(bodyWrap, "p", Labels.t("releases.ci.scopeFallback",
                        "선택한 릴리즈({0})와 일치하는 워크플로 실행이 없어 전체 저장소 현황을 표시합니다.", lbl))
                        .className = "panel-sub ci-scope-fallback";
            }
        }
        HTMLElement grid = add(bodyWrap, "div", "");
        grid.className = "form-grid";
        for (JSONObject rep : displayList) {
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
            if (matchedOnly) card.classList.add("is-release-scope-match");
            renderCIReport(card, rep);
        }
    }

}
