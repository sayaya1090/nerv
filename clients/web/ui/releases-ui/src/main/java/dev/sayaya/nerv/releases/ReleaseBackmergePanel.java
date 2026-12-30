package dev.sayaya.nerv.releases;

import com.google.gwt.http.client.URL;
import com.google.gwt.json.client.JSONObject;
import com.google.gwt.json.client.JSONValue;
import com.google.gwt.json.client.JSONNumber;
import com.google.gwt.json.client.JSONString;
import dev.sayaya.nerv.components.EntityLinks;
import dev.sayaya.nerv.components.Icons;
import dev.sayaya.nerv.components.Labels;
import elemental2.core.JsDate;
import elemental2.dom.DomGlobal;
import elemental2.dom.Element;
import elemental2.dom.HTMLDetailsElement;
import elemental2.dom.HTMLElement;
import elemental2.dom.NodeList;

import java.util.ArrayList;
import java.util.List;

import static dev.sayaya.nerv.components.View.*;

/**
 * Dedicated MD3 back-merge tracking panel (.rel-backmerge-panel) for ReleaseDetailCard.
 * Consolidates back_merge / back_merge_milestone / back_merge_runs / merge_preview /
 * base-branch mismatch PRs into a structured, accessible tracking surface that patches
 * volatile fields in-place without unmounting the panel, <details>, focus, or scroll.
 */
final class ReleaseBackmergePanel {
    private ReleaseBackmergePanel() {}

    static String statusLabel(String status) {
        if (status != null && retryable(status)) return Labels.t("releases.backMerge.blocked", "조치 필요");
        if (status == null) status = "";
        switch (status) {
            case "merged": return Labels.t("releases.backMerge.merged", "병합 완료");
            case "ci_running": return Labels.t("releases.backMerge.ciRunning", "CI 검증 중");
            case "resolving": return Labels.t("releases.backMerge.resolving", "충돌 해소 중");
            case "blocked": return Labels.t("releases.backMerge.blocked", "조치 필요");
            case "retry": return Labels.t("releases.backMerge.retry", "재시도 예정");
            case "waiting": return Labels.t("releases.backMerge.waiting", "병합 대기");
            case "skipped": return Labels.t("releases.backMerge.skippedLabel", "역병합 생략");
            case "checking":
            default: return Labels.t("releases.backMerge.checking", "확인 중");
        }
    }

    static String statusTone(String status) {
        if (status != null && retryable(status)) return "error";
        if (status == null) status = "";
        switch (status) {
            case "merged": return "done";
            case "blocked": return "error";
            case "resolving":
            case "retry": return "warn";
            case "skipped": return "neutral";
            case "ci_running":
            case "waiting":
            case "checking":
            default: return "info";
        }
    }

    static boolean isActiveStatus(String status) {
        return "ci_running".equals(status) || "resolving".equals(status)
                || "checking".equals(status) || "waiting".equals(status);
    }

    static void appendLineageNode(HTMLElement lineage, JSONObject row) {
        JSONObject release = obj(row, "release");
        JSONObject gate = release == null ? null : obj(release, "back_merge_milestone");
        JSONObject bm = obj(row, "back_merge");
        JSONObject source = gate != null ? gate : bm;
        if (source == null) return;
        String status = str(source, "status").trim();
        String caseId = firstNonEmpty(
                release == null ? "" : str(release, "back_merge_case_id").trim(),
                bm == null ? "" : str(bm, "case_id").trim(),
                gate == null ? "" : str(gate, "case_id").trim()
        );
        if (caseId.isEmpty() && status.isEmpty()) return;
        String tone = "blocked".equals(status) ? "danger" : ("merged".equals(status) ? "done" : "active");
        Runnable nav = caseId.isEmpty() ? null : () -> Releases.currentGateway.go("/cases/" + URL.encodePathSegment(caseId));
        dev.sayaya.nerv.components.LineageBar.addNode(
                lineage,
                Icons.CODE_BRANCH,
                Labels.t("releases.backMerge.prefix", "역병합 · ") + statusLabel(status),
                tone,
                false,
                nav
        );
    }

    static void render(HTMLElement card, JSONObject row, boolean isBackMergingState) {
        Element slotEl = card.querySelector(":scope > [data-rel-slot='backmerge']");
        HTMLElement host = (slotEl instanceof HTMLElement) ? (HTMLElement) slotEl : card;

        JSONObject release = obj(row, "release");
        JSONObject gate = release == null ? null : obj(release, "back_merge_milestone");
        JSONObject bm = obj(row, "back_merge");
        JSONObject policy = release == null ? null : obj(release, "back_merge_policy");
        List<JSONObject> runs = release == null ? new ArrayList<>() : Releases.objects(release, "back_merge_runs");
        JSONObject preview = obj(row, "merge_preview");
        boolean hasPreview = preview != null && !str(preview, "files").trim().isEmpty();

        List<JSONObject> riskMismatches = new ArrayList<>();
        List<JSONObject> includedMismatches = new ArrayList<>();
        JSONObject report = obj(row, "pr_report");
        if (report != null) {
            for (JSONValue value : values(report, "pull_requests")) {
                JSONObject pr = value.isObject();
                if (pr == null || !bool(pr, "base_mismatch")) continue;
                if (pr.get("included_in_release") != null && bool(pr, "included_in_release")) {
                    includedMismatches.add(pr);
                } else {
                    riskMismatches.add(pr);
                }
            }
        }

        boolean hasActiveData = gate != null || bm != null || isBackMergingState
                || !runs.isEmpty() || hasPreview || !riskMismatches.isEmpty() || !includedMismatches.isEmpty();
        Element existingPanelEl = host.querySelector(":scope > .rel-backmerge-panel");
        if (!hasActiveData) {
            if (existingPanelEl != null) existingPanelEl.remove();
            return;
        }

        String status = firstNonEmpty(
                gate == null ? "" : str(gate, "status").trim(),
                bm == null ? "" : str(bm, "status").trim(),
                isBackMergingState ? "checking" : ""
        );
        String tone = status.isEmpty()
                ? (hasPreview || !riskMismatches.isEmpty() ? "warn" : "neutral")
                : statusTone(status);

        HTMLElement panel;
        if (existingPanelEl instanceof HTMLElement) {
            panel = (HTMLElement) existingPanelEl;
        } else {
            panel = createPanelSkeleton(host);
        }

        panel.className = "rel-backmerge-panel tone-" + tone;
        panel.setAttribute("data-milestone", "back-merge");
        panel.setAttribute("data-bm-state", status.isEmpty() ? "none" : status);
        panel.setAttribute("data-bm-tone", tone);
        panel.setAttribute("aria-label", Labels.t("releases.bm.title", "운영 배포 후 역병합"));

        // 1. Header: status badge + attempt badge + meta row
        HTMLElement statusBadge = (HTMLElement) panel.querySelector("[data-bm-slot='status-badge']");
        if (statusBadge != null) {
            if (status.isEmpty()) {
                statusBadge.setAttribute("hidden", "");
            } else {
                statusBadge.removeAttribute("hidden");
                statusBadge.className = "rel-bm-status-badge tone-" + tone;
                statusBadge.setAttribute("data-bm-status", status);
                setTextIfChanged(statusBadge, statusLabel(status));
            }
        }

        int attempt = readInt(gate, "attempt", readInt(bm, "attempt", runs.size()));
        HTMLElement attemptBadge = (HTMLElement) panel.querySelector("[data-bm-slot='attempt-badge']");
        if (attemptBadge != null) {
            if (attempt > 0) {
                attemptBadge.removeAttribute("hidden");
                setTextIfChanged(attemptBadge, Labels.t("releases.backMerge.attempt", "시도 #{0}", String.valueOf(attempt)));
            } else {
                attemptBadge.setAttribute("hidden", "");
            }
        }

        double startedSec = readEpochSeconds(gate, "started_at");
        double updatedSec = readEpochSeconds(gate, "updated_at");
        if (updatedSec <= 0) updatedSec = readEpochSeconds(bm, "updated_at");
        String updatedStr = firstNonEmpty(
                formatTimestamp(gate, "updated_at"),
                formatTimestamp(bm, "updated_at")
        );
        String retryStr = firstNonEmpty(
                formatTimestamp(gate, "retry_at"),
                formatTimestamp(bm, "retry_at")
        );
        boolean isDone = "merged".equals(status) || "skipped".equals(status);
        int elapsedMin = -1;
        if (startedSec > 0) {
            double refSec = (isDone && updatedSec > 0) ? updatedSec : (System.currentTimeMillis() / 1000.0);
            elapsedMin = (int) Math.max(0, (refSec - startedSec) / 60.0);
        }

        HTMLElement metaRow = (HTMLElement) panel.querySelector("[data-bm-slot='meta-row']");
        HTMLElement elapsedEl = (HTMLElement) panel.querySelector("[data-bm-slot='meta-elapsed']");
        HTMLElement updatedEl = (HTMLElement) panel.querySelector("[data-bm-slot='meta-updated']");
        HTMLElement retryEl = (HTMLElement) panel.querySelector("[data-bm-slot='meta-retry']");
        boolean showRetry = !retryStr.isEmpty() && !isDone;
        boolean hasMeta = elapsedMin >= 0 || !updatedStr.isEmpty() || showRetry;
        if (metaRow != null) {
            if (hasMeta) metaRow.removeAttribute("hidden");
            else metaRow.setAttribute("hidden", "");
        }
        if (elapsedEl != null) {
            if (elapsedMin >= 0) {
                elapsedEl.removeAttribute("hidden");
                setTextIfChanged(elapsedEl, elapsedMin + " " + Labels.t("releases.bm.minutes", "분 경과"));
            } else {
                elapsedEl.setAttribute("hidden", "");
            }
        }
        if (updatedEl != null) {
            if (!updatedStr.isEmpty()) {
                updatedEl.removeAttribute("hidden");
                setTextIfChanged(updatedEl, Labels.t("releases.bm.updated", "마지막 갱신") + " " + updatedStr);
            } else {
                updatedEl.setAttribute("hidden", "");
            }
        }
        if (retryEl != null) {
            if (showRetry) {
                retryEl.removeAttribute("hidden");
                setTextIfChanged(retryEl, Labels.t("releases.backMerge.nextRetry", "다음 재조회") + " " + retryStr);
            } else {
                retryEl.setAttribute("hidden", "");
            }
        }

        syncControls(panel, release, gate, status, isBackMergingState, "true".equals(card.getAttribute("data-bm-manager")));

        // Quick tracking links (only rebuild when link targets change)
        String prUrl = firstNonEmpty(str(gate, "pr_url"), str(bm, "pr_url"));
        String prNum = firstNonEmpty(str(gate, "pr_number"), str(bm, "pr_number"));
        String ciUrl = firstNonEmpty(str(gate, "ci_url"), str(bm, "ci_url"));
        String runUrl = firstNonEmpty(str(gate, "run_url"), str(bm, "run_url"));
        String jobUrl = firstNonEmpty(str(gate, "job_url"), str(bm, "job_url"));
        String caseId = firstNonEmpty(
                release == null ? "" : str(release, "back_merge_case_id").trim(),
                bm == null ? "" : str(bm, "case_id").trim(),
                gate == null ? "" : str(gate, "case_id").trim()
        );
        HTMLElement links = (HTMLElement) panel.querySelector("[data-bm-slot='links']");
        if (links != null) {
            String linksSig = prUrl + "|" + prNum + "|" + ciUrl + "|" + runUrl + "|" + jobUrl + "|" + caseId;
            if (!linksSig.equals(links.getAttribute("data-bm-sig"))) {
                links.setAttribute("data-bm-sig", linksSig);
                while (links.firstChild != null) links.removeChild(links.firstChild);
                if (prUrl.startsWith("https://")) {
                    String prLabel = prNum.isEmpty()
                            ? Labels.t("releases.backMerge.prLink", "역병합 PR")
                            : ("PR #" + prNum);
                    appendExternalLinkChip(links, prLabel, prUrl, Icons.CODE_BRANCH, "pr");
                }
                if (ciUrl.startsWith("https://")) {
                    appendExternalLinkChip(links, Labels.t("releases.backMerge.ciLink", "CI 실행"), ciUrl, Icons.SHIELD_CHECK, "ci");
                }
                if (runUrl.startsWith("https://")) {
                    appendExternalLinkChip(links, Labels.t("releases.backMerge.workflowLink", "워크플로"), runUrl, Icons.GEARS, "workflow");
                }
                if (jobUrl.startsWith("https://") && !jobUrl.equals(runUrl)) {
                    appendExternalLinkChip(links, Labels.t("releases.bm.job", "작업 로그"), jobUrl, Icons.FILE_LINES, "job");
                }
                if (!caseId.isEmpty()) {
                    HTMLElement caseBtn = add(links, "button", "");
                    caseBtn.setAttribute("type", "button");
                    caseBtn.className = "rel-bm-link-chip is-internal";
                    caseBtn.setAttribute("data-bm-link", "case");
                    Icons.inline(caseBtn, Icons.FOLDER_OPEN);
                    add(caseBtn, "span", Labels.t("releases.backMerge.caseLink", "역병합 케이스") + " " + caseId);
                    caseBtn.addEventListener("click", e -> Releases.currentGateway.go("/cases/" + URL.encodePathSegment(caseId)));
                }
            }
            if (links.childElementCount == 0) links.setAttribute("hidden", "");
            else links.removeAttribute("hidden");
        }

        // 2. Stepper & indeterminate progress bar (in-place attribute/class updates)
        HTMLElement stepper = (HTMLElement) panel.querySelector("[data-bm-slot='stepper']");
        HTMLElement progress = (HTMLElement) panel.querySelector("[data-bm-slot='progress']");
        boolean showStepper = !status.isEmpty() && !"skipped".equals(status);
        if (stepper != null) {
            if (showStepper) {
                stepper.removeAttribute("hidden");
                syncStepperInPlace(stepper, status, release == null ? "" : str(release, "base_branch").trim());
            } else {
                stepper.setAttribute("hidden", "");
            }
        }
        if (progress != null) {
            boolean showProg = showStepper && (isActiveStatus(status) || (isBackMergingState && !isDone && !retryable(status) && !"blocked".equals(status)));
            if (showProg) {
                progress.removeAttribute("hidden");
                progress.setAttribute("aria-label", statusLabel(status));
            } else {
                progress.setAttribute("hidden", "");
            }
        }

        // 3. Body: reason & next_action (in-place text updates)
        String reason = firstNonEmpty(str(gate, "reason").trim(), str(bm, "reason").trim());
        String nextAction = firstNonEmpty(str(gate, "next_action").trim(), str(bm, "next_action").trim());
        HTMLElement body = (HTMLElement) panel.querySelector("[data-bm-slot='body']");
        HTMLElement reasonBlock = (HTMLElement) panel.querySelector("[data-bm-slot='reason-block']");
        HTMLElement reasonVal = (HTMLElement) panel.querySelector("[data-bm-slot='reason-val']");
        HTMLElement nextBlock = (HTMLElement) panel.querySelector("[data-bm-slot='next-block']");
        HTMLElement nextVal = (HTMLElement) panel.querySelector("[data-bm-slot='next-val']");
        if (body != null) {
            if (!reason.isEmpty() || !nextAction.isEmpty()) {
                body.removeAttribute("hidden");
                body.className = "rel-bm-body tone-" + tone;
                if ("blocked".equals(status)) body.setAttribute("role", "alert");
                else body.removeAttribute("role");
            } else {
                body.setAttribute("hidden", "");
            }
        }
        if (reasonBlock != null && reasonVal != null) {
            if (!reason.isEmpty()) {
                reasonBlock.removeAttribute("hidden");
                if (!reason.equals(reasonVal.getAttribute("data-bm-raw-text"))) {
                    reasonVal.setAttribute("data-bm-raw-text", reason);
                    while (reasonVal.firstChild != null) reasonVal.removeChild(reasonVal.firstChild);
                    EntityLinks.appendTextWithLinks(reasonVal, reason);
                }
            } else {
                reasonBlock.setAttribute("hidden", "");
            }
        }
        if (nextBlock != null && nextVal != null) {
            if (!nextAction.isEmpty()) {
                nextBlock.removeAttribute("hidden");
                if (!nextAction.equals(nextVal.getAttribute("data-bm-raw-text"))) {
                    nextVal.setAttribute("data-bm-raw-text", nextAction);
                    while (nextVal.firstChild != null) nextVal.removeChild(nextVal.firstChild);
                    EntityLinks.appendTextWithLinks(nextVal, nextAction);
                }
            } else {
                nextBlock.setAttribute("hidden", "");
            }
        }

        HTMLElement lateEl = (HTMLElement) panel.querySelector("[data-bm-slot='late']");
        if (lateEl != null) {
            if (!isDone && elapsedMin >= 30) {
                lateEl.removeAttribute("hidden");
                lateEl.setAttribute("role", "alert");
                setTextIfChanged(lateEl, Labels.t("releases.bm.late", "장기 대기 · 실행 로그와 권한을 확인하세요"));
            } else {
                lateEl.setAttribute("hidden", "");
                lateEl.removeAttribute("role");
            }
        }

        // SHA chips (only rebuild when head/base SHA change)
        String headSha = firstNonEmpty(str(gate, "head_sha").trim(), str(bm, "head_sha").trim());
        String baseSha = firstNonEmpty(str(gate, "base_sha").trim(), str(bm, "base_sha").trim());
        HTMLElement shaRow = (HTMLElement) panel.querySelector("[data-bm-slot='sha-row']");
        if (shaRow != null) {
            String shaSig = headSha + "|" + baseSha;
            if (!shaSig.equals(shaRow.getAttribute("data-bm-sig"))) {
                shaRow.setAttribute("data-bm-sig", shaSig);
                while (shaRow.firstChild != null) shaRow.removeChild(shaRow.firstChild);
                if (!headSha.isEmpty()) {
                    String shortHead = headSha.length() > 8 ? headSha.substring(0, 8) : headSha;
                    ReleaseDetailCard.appendCopyChip(
                            shaRow,
                            "rel-bm-sha-chip",
                            Labels.t("releases.backMerge.headSha", "Head SHA"),
                            shortHead,
                            headSha,
                            Labels.t("releases.copyShaTip", "후보 커밋 SHA 복사: ") + headSha
                    );
                }
                if (!headSha.isEmpty() && !baseSha.isEmpty()) {
                    add(shaRow, "span", "→").className = "rel-bm-sha-arrow";
                }
                if (!baseSha.isEmpty()) {
                    String shortBase = baseSha.length() > 8 ? baseSha.substring(0, 8) : baseSha;
                    ReleaseDetailCard.appendCopyChip(
                            shaRow,
                            "rel-bm-sha-chip",
                            Labels.t("releases.backMerge.baseSha", "Base SHA"),
                            shortBase,
                            baseSha,
                            Labels.t("releases.copyShaTip", "후보 커밋 SHA 복사: ") + baseSha
                    );
                }
            }
            if (headSha.isEmpty() && baseSha.isEmpty()) shaRow.setAttribute("hidden", "");
            else shaRow.removeAttribute("hidden");
        }

        // 4. Merge preview & mismatch risk alerts
        HTMLElement previewAlert = (HTMLElement) panel.querySelector("[data-bm-slot='preview']");
        HTMLElement previewVal = (HTMLElement) panel.querySelector("[data-bm-slot='preview-val']");
        if (previewAlert != null && previewVal != null) {
            if (hasPreview) {
                previewAlert.removeAttribute("hidden");
                previewAlert.setAttribute("role", "alert");
                setTextIfChanged(previewVal, (str(preview, "files") + " " + str(preview, "prs")).trim());
            } else {
                previewAlert.setAttribute("hidden", "");
                previewAlert.removeAttribute("role");
            }
        }

        HTMLElement mismatchBox = (HTMLElement) panel.querySelector("[data-bm-slot='mismatch-risk']");
        if (mismatchBox != null) {
            StringBuilder msSig = new StringBuilder();
            for (JSONObject pr : riskMismatches) msSig.append(pr.toString()).append(';');
            if (!msSig.toString().equals(mismatchBox.getAttribute("data-bm-sig"))) {
                mismatchBox.setAttribute("data-bm-sig", msSig.toString());
                while (mismatchBox.firstChild != null) mismatchBox.removeChild(mismatchBox.firstChild);
                for (JSONObject pr : riskMismatches) {
                    String inclusion = pr.get("included_in_release") == null
                            ? Labels.t("releases.backMerge.unknown", "포함 여부 미확인")
                            : Labels.t("releases.backMerge.missing", "미포함");
                    add(mismatchBox, "p", "PR #" + str(pr, "number")
                            + Labels.t("releases.backMerge.mismatch", " 대상 브랜치 불일치 · ")
                            + str(pr, "base_branch") + " · " + inclusion);
                }
            }
            if (riskMismatches.isEmpty()) {
                mismatchBox.setAttribute("hidden", "");
                mismatchBox.removeAttribute("role");
            } else {
                mismatchBox.removeAttribute("hidden");
                mismatchBox.setAttribute("role", "alert");
            }
        }

        // 5. Collapsible attempt history (<details> node is preserved so open state & focus never reset!)
        HTMLDetailsElement hist = (HTMLDetailsElement) panel.querySelector("[data-bm-slot='history']");
        HTMLElement histSummary = (HTMLElement) panel.querySelector("[data-bm-slot='history-summary']");
        HTMLElement histList = (HTMLElement) panel.querySelector("[data-bm-slot='history-list']");
        if (hist != null && histSummary != null && histList != null) {
            if (runs.isEmpty()) {
                hist.setAttribute("hidden", "");
            } else {
                hist.removeAttribute("hidden");
                setTextIfChanged(histSummary, Labels.t("releases.backMerge.historySummary", "시도 이력 ({0}건)", String.valueOf(runs.size())));
                StringBuilder runsSig = new StringBuilder();
                for (JSONObject run : runs) runsSig.append(run.toString()).append(';');
                if (!runsSig.toString().equals(histList.getAttribute("data-bm-sig"))) {
                    histList.setAttribute("data-bm-sig", runsSig.toString());
                    while (histList.firstChild != null) histList.removeChild(histList.firstChild);
                    for (JSONObject run : runs) {
                        HTMLElement item = add(histList, "div", "");
                        item.className = "rel-bm-history-item";
                        String purpose = str(run, "purpose").trim();
                        if ("prepare".equals(purpose)) purpose = Labels.t("releases.bm.prepare", "PR 준비");
                        else if ("merge".equals(purpose)) purpose = Labels.t("releases.bm.merge", "병합");
                        String result = str(run, "result").trim();
                        String resTone = "merged".equals(result) || "succeeded".equals(result) || "ok".equals(result)
                                ? "done"
                                : (result.contains("fail") || result.contains("error") || result.contains("blocked") ? "error" : "warn");

                        HTMLElement itemMain = add(item, "div", "");
                        itemMain.className = "rel-bm-history-main";
                        add(itemMain, "code", "#" + str(run, "attempt")).className = "rel-bm-history-attempt";
                        if (!purpose.isEmpty()) add(itemMain, "span", purpose).className = "rel-bm-history-purpose";
                        if (!result.isEmpty()) {
                            HTMLElement resBadge = add(itemMain, "span", result);
                            resBadge.className = "rel-bm-history-result tone-" + resTone;
                        }

                        String reqAt = formatTimestamp(run, "requested_at");
                        String compAt = formatTimestamp(run, "completed_at");
                        String timeRange = !reqAt.isEmpty() && !compAt.isEmpty() ? (reqAt + " → " + compAt) : firstNonEmpty(reqAt, compAt);
                        if (!timeRange.isEmpty()) {
                            add(item, "span", timeRange).className = "rel-bm-history-time";
                        }

                        String rUrl = str(run, "run_url").trim();
                        if (rUrl.startsWith("https://")) {
                            appendExternalLinkChip(item, Labels.t("releases.bm.run", "Actions 실행"), rUrl, Icons.EXTERNAL_LINK, "history-run");
                        }
                    }
                }
            }
        }

        // 6. Collapsible already-included branch mismatch PRs (<details> preserved)
        HTMLDetailsElement incDetails = (HTMLDetailsElement) panel.querySelector("[data-bm-slot='included-mismatch']");
        HTMLElement incSummary = (HTMLElement) panel.querySelector("[data-bm-slot='included-mismatch-summary']");
        HTMLElement incList = (HTMLElement) panel.querySelector("[data-bm-slot='included-mismatch-list']");
        if (incDetails != null && incSummary != null && incList != null) {
            if (includedMismatches.isEmpty()) {
                incDetails.setAttribute("hidden", "");
            } else {
                incDetails.removeAttribute("hidden");
                setTextIfChanged(incSummary, Labels.t("releases.backMerge.includedMismatchSummary",
                        "이미 포함된 대상 브랜치 불일치 PR ({0}건)", String.valueOf(includedMismatches.size())));
                StringBuilder incSig = new StringBuilder();
                for (JSONObject pr : includedMismatches) incSig.append(pr.toString()).append(';');
                if (!incSig.toString().equals(incList.getAttribute("data-bm-sig"))) {
                    incList.setAttribute("data-bm-sig", incSig.toString());
                    while (incList.firstChild != null) incList.removeChild(incList.firstChild);
                    for (JSONObject pr : includedMismatches) {
                        add(incList, "p", "PR #" + str(pr, "number")
                                + Labels.t("releases.backMerge.mismatch", " 대상 브랜치 불일치 · ")
                                + str(pr, "base_branch") + " · " + Labels.t("releases.backMerge.included", "포함됨"));
                    }
                }
            }
        }

        // 7. Compact policy footer
        HTMLElement policyFoot = (HTMLElement) panel.querySelector("[data-bm-slot='policy-foot']");
        HTMLElement policyText = (HTMLElement) panel.querySelector("[data-bm-slot='policy-text']");
        if (policyFoot != null && policyText != null) {
            if (policy != null) {
                policyFoot.removeAttribute("hidden");
                String summary = Labels.t("releases.bm.back_merge_mode", "역병합 방식") + ": " + str(policy, "back_merge_mode")
                        + " · PR " + str(policy, "pr_usage");
                if ("actions".equals(str(policy, "back_merge_mode"))) {
                    String wf = str(policy, "back_merge_workflow").trim();
                    String method = str(policy, "back_merge_method").trim();
                    if (!wf.isEmpty()) summary += " · " + wf;
                    if (!method.isEmpty()) summary += " (" + method + ")";
                }
                String relBranch = release == null ? "" : str(release, "release_branch").trim();
                String baseBranch = release == null ? "" : str(release, "base_branch").trim();
                if (!relBranch.isEmpty() && !baseBranch.isEmpty()) {
                    summary += " · " + relBranch + " → " + baseBranch;
                }
                String verification = verificationSummary(policy);
                if (!verification.isEmpty()) summary += " · " + verification;
                setTextIfChanged(policyText, summary);
            } else {
                policyFoot.setAttribute("hidden", "");
            }
        }
    }

    private static boolean retryable(String status) {
        return status.startsWith("actor_") || "run_failed".equals(status) || "dispatch_absent".equals(status)
                || "sync_skipped".equals(status) || "report_skipped".equals(status);
    }

    private static void syncControls(HTMLElement panel, JSONObject release, JSONObject gate, String status, boolean active, boolean canManage) {
        HTMLElement slot = (HTMLElement) panel.querySelector("[data-bm-slot='controls']");
        String id = str(release, "release_id");
        String intent = str(gate, "intent");
        String candidate = str(gate, "candidate_sha");
        int attempt = readInt(gate, "attempt", -1);
        if (!active || gate == null || id.isEmpty() || intent.isEmpty() || candidate.isEmpty() || attempt < 0
                || "merged".equals(status) || "contained".equals(status) || "paused".equals(status) || "skipped".equals(status)) {
            slot.setAttribute("hidden", "");
            slot.removeAttribute("data-bm-key");
            slot.textContent = "";
            return;
        }
        boolean retry = !bool(gate, "pending") && retryable(status);
        String action = !canManage ? "" : retry ? "retry" : "observe";
        String key = id + "|" + intent + "|" + candidate + "|" + attempt + "|" + action;
        slot.removeAttribute("hidden");
        slot.setAttribute("data-bm-next", String.valueOf(readEpochSeconds(gate, "retry_at")));
        if (!key.equals(slot.getAttribute("data-bm-key"))) {
            slot.textContent = "";
            slot.setAttribute("data-bm-key", key);
            slot.setAttribute("data-bm-until", "0");
            HTMLElement wait = add(slot, "span", "");
            wait.setAttribute("data-bm-slot", "wait");
            wait.setAttribute("aria-live", "off");
            if (!action.isEmpty()) {
                HTMLElement button = add(slot, "button", "");
                button.setAttribute("type", "button");
                button.setAttribute("data-bm-action", action);
                button.setAttribute("aria-live", "off");
                HTMLElement feedback = add(slot, "span", "");
                feedback.setAttribute("data-bm-slot", "action-status");
                feedback.setAttribute("role", "status");
                button.addEventListener("click", event -> {
                    if (button.hasAttribute("disabled") || !button.isConnected || !Releases.currentGateway.canManage()) return;
                    button.setAttribute("aria-busy", "true");
                    feedback.setAttribute("role", "status");
                    setTextIfChanged(feedback, Labels.t("releases.backMerge.contacting", "GitHub에서 역병합 상태를 확인하고 있습니다."));
                    updateClock(slot);
                    JSONObject body = new JSONObject();
                    body.put("intent", new JSONString(intent));
                    body.put("candidate_sha", new JSONString(candidate));
                    body.put("attempt", new JSONNumber(attempt));
                    Releases.currentGateway.backMergeAction("/api/releases/" + URL.encodePathSegment(id) + "/back-merge/" + action, body.toString(), json -> {
                        if (!button.isConnected) return;
                        button.removeAttribute("aria-busy");
                        JSONObject result = parse(json);
                        int code = readInt(result, "http_status", 0);
                        boolean failed = !str(result, "error").isEmpty();
                        if (code == 429) {
                            extendCooldown(slot, JsDate.now() / 1000 + readInt(result, "retry_after", 8));
                        } else if (!failed && !retry) {
                            double until = readEpochSeconds(result, "observe_after");
                            extendCooldown(slot, until > 0 ? until : JsDate.now() / 1000 + 8);
                        }
                        feedback.setAttribute("role", failed ? "alert" : "status");
                        String message;
                        if (code == 429) message = Labels.t("releases.backMerge.rateLimit", "잠시 후 다시 확인하세요.");
                        else if (code == 409) message = Labels.t("releases.backMerge.stale", "요청을 처리할 수 없습니다. 최신 상태와 보류 여부를 확인하세요.");
                        else if (failed) message = Labels.t("releases.backMerge.actionError", "요청에 실패했습니다. 접근 권한과 연결을 확인하세요.");
                        else message = retry ? Labels.t("releases.backMerge.retried", "재시도 요청을 처리했습니다.")
                                : Labels.t("releases.backMerge.checked", "역병합 상태를 다시 조회했습니다.");
                        setTextIfChanged(feedback, message);
                        updateClock(slot);
                    });
                });
            }
            tick(slot, wait);
        }
        if ("observe".equals(action)) extendCooldown(slot, readEpochSeconds(gate, "observe_after"));
        updateClock(slot);
    }

    private static void extendCooldown(HTMLElement slot, double until) {
        if (until > Double.parseDouble(slot.getAttribute("data-bm-until"))) {
            slot.setAttribute("data-bm-until", String.valueOf(until));
        }
    }

    private static void tick(HTMLElement slot, HTMLElement wait) {
        DomGlobal.setTimeout(args -> {
            if (!wait.isConnected) return;
            updateClock(slot);
            tick(slot, wait);
        }, 1000);
    }

    private static void updateClock(HTMLElement slot) {
        double now = JsDate.now() / 1000;
        double next = Double.parseDouble(slot.getAttribute("data-bm-next"));
        int remaining = (int) Math.ceil(next - now);
        HTMLElement button = (HTMLElement) slot.querySelector("[data-bm-action]");
        String hint = next <= 0 ? "" : remaining > 0
                ? Labels.t("releases.backMerge.remaining", "자동 재조회까지 {0}초", String.valueOf(remaining))
                : Labels.t("releases.backMerge.due", "자동 재조회 대기 중");
        if (button != null) {
            boolean retry = "retry".equals(button.getAttribute("data-bm-action"));
            boolean busy = button.hasAttribute("aria-busy");
            int seconds = (int) Math.ceil(Double.parseDouble(slot.getAttribute("data-bm-until")) - now);
            if (busy || seconds > 0) button.setAttribute("disabled", "");
            else button.removeAttribute("disabled");
            String label = retry ? Labels.t("releases.backMerge.retryAction", "역병합 재시도")
                    : Labels.t("releases.backMerge.observe", "지금 상태 확인");
            if (busy) label = retry ? Labels.t("releases.backMerge.retrying", "재시도 중…") : Labels.t("releases.backMerge.observing", "확인 중…");
            else if (seconds > 0) label += Labels.t("releases.backMerge.cooldown", " ({0}초 후)", String.valueOf(seconds));
            else if (!retry) hint = (hint.isEmpty() ? "" : hint + " · ") + Labels.t("releases.backMerge.manual", "Webhook 알림을 기다리지 않고 확인할 수 있습니다.");
            setTextIfChanged(button, label);
        }
        setTextIfChanged(slot.querySelector("[data-bm-slot='wait']"), hint);
    }

    private static HTMLElement createPanelSkeleton(HTMLElement host) {
        HTMLElement panel = add(host, "section", "");
        panel.className = "rel-backmerge-panel";
        panel.setAttribute("data-milestone", "back-merge");
        panel.setAttribute("aria-live", "polite");

        HTMLElement header = add(panel, "div", "");
        header.className = "rel-bm-header";

        HTMLElement titleGroup = add(header, "div", "");
        titleGroup.className = "rel-bm-title-group";

        HTMLElement titleRow = add(titleGroup, "div", "");
        titleRow.className = "rel-bm-title-row";
        Icons.inline(titleRow, Icons.CODE_BRANCH);
        add(titleRow, "strong", Labels.t("releases.bm.title", "운영 배포 후 역병합")).className = "rel-bm-heading";

        HTMLElement statusBadge = add(titleRow, "span", "");
        statusBadge.className = "rel-bm-status-badge";
        statusBadge.setAttribute("data-bm-slot", "status-badge");
        statusBadge.setAttribute("hidden", "");

        HTMLElement attemptBadge = add(titleRow, "span", "");
        attemptBadge.className = "rel-bm-attempt-badge";
        attemptBadge.setAttribute("data-bm-slot", "attempt-badge");
        attemptBadge.setAttribute("hidden", "");

        HTMLElement metaRow = add(titleGroup, "div", "");
        metaRow.className = "rel-bm-meta-row";
        metaRow.setAttribute("data-bm-slot", "meta-row");
        metaRow.setAttribute("hidden", "");
        HTMLElement elapsedEl = add(metaRow, "span", "");
        elapsedEl.className = "rel-bm-meta-item";
        elapsedEl.setAttribute("data-bm-slot", "meta-elapsed");
        elapsedEl.setAttribute("hidden", "");
        HTMLElement updatedEl = add(metaRow, "span", "");
        updatedEl.className = "rel-bm-meta-item";
        updatedEl.setAttribute("data-bm-slot", "meta-updated");
        updatedEl.setAttribute("hidden", "");
        HTMLElement retryEl = add(metaRow, "span", "");
        retryEl.className = "rel-bm-meta-item is-retry";
        retryEl.setAttribute("data-bm-slot", "meta-retry");
        retryEl.setAttribute("hidden", "");

        HTMLElement links = add(header, "div", "");
        links.className = "rel-bm-links";
        links.setAttribute("data-bm-slot", "links");
        links.setAttribute("hidden", "");

        HTMLElement controls = add(panel, "div", "");
        controls.className = "rel-bm-controls";
        controls.setAttribute("data-bm-slot", "controls");
        controls.setAttribute("hidden", "");

        HTMLElement stepper = add(panel, "ol", "");
        stepper.className = "rel-bm-stepper";
        stepper.setAttribute("data-bm-slot", "stepper");
        stepper.setAttribute("aria-label", Labels.t("releases.backMerge.stepperAria", "역병합 진행 단계"));
        stepper.setAttribute("hidden", "");
        for (int i = 0; i < 4; i++) {
            HTMLElement li = add(stepper, "li", "");
            li.className = "rel-bm-step";
            HTMLElement dot = add(li, "span", String.valueOf(i + 1));
            dot.className = "rel-bm-step-dot";
            dot.setAttribute("aria-hidden", "true");
            add(li, "span", "").className = "rel-bm-step-label";
        }

        HTMLElement prog = add(panel, "md-linear-progress", "");
        prog.className = "rel-bm-progress";
        prog.setAttribute("data-bm-slot", "progress");
        prog.setAttribute("indeterminate", "");
        prog.setAttribute("hidden", "");

        HTMLElement body = add(panel, "div", "");
        body.className = "rel-bm-body";
        body.setAttribute("data-bm-slot", "body");
        body.setAttribute("hidden", "");

        HTMLElement reasonBlock = add(body, "div", "");
        reasonBlock.className = "rel-bm-reason";
        reasonBlock.setAttribute("data-bm-slot", "reason-block");
        reasonBlock.setAttribute("hidden", "");
        add(reasonBlock, "span", Labels.t("releases.backMerge.reasonLabel", "현재 상태")).className = "rel-bm-field-k";
        HTMLElement reasonVal = add(reasonBlock, "p", "");
        reasonVal.className = "rel-bm-field-v";
        reasonVal.setAttribute("data-bm-slot", "reason-val");

        HTMLElement nextBlock = add(body, "div", "");
        nextBlock.className = "rel-bm-next-action";
        nextBlock.setAttribute("data-bm-slot", "next-block");
        nextBlock.setAttribute("hidden", "");
        add(nextBlock, "span", Labels.t("releases.backMerge.nextActionLabel", "다음 조치")).className = "rel-bm-field-k";
        HTMLElement nextVal = add(nextBlock, "p", "");
        nextVal.className = "rel-bm-field-v";
        nextVal.setAttribute("data-bm-slot", "next-val");

        HTMLElement late = add(panel, "div", "");
        late.className = "rel-bm-alert is-warn";
        late.setAttribute("data-bm-slot", "late");
        late.setAttribute("hidden", "");

        HTMLElement shaRow = add(panel, "div", "");
        shaRow.className = "rel-bm-sha-row";
        shaRow.setAttribute("data-bm-slot", "sha-row");
        shaRow.setAttribute("hidden", "");

        HTMLElement previewAlert = add(panel, "div", "");
        previewAlert.className = "rel-bm-alert is-warn";
        previewAlert.setAttribute("data-bm-alert", "merge-preview");
        previewAlert.setAttribute("data-bm-slot", "preview");
        previewAlert.setAttribute("hidden", "");
        add(previewAlert, "strong", Labels.t("releases.backMerge.preview", "역병합 충돌 예상 "));
        HTMLElement previewVal = add(previewAlert, "span", "");
        previewVal.setAttribute("data-bm-slot", "preview-val");

        HTMLElement mismatchBox = add(panel, "div", "");
        mismatchBox.className = "rel-bm-alert is-warn";
        mismatchBox.setAttribute("data-bm-alert", "mismatch-risk");
        mismatchBox.setAttribute("data-bm-slot", "mismatch-risk");
        mismatchBox.setAttribute("hidden", "");

        HTMLDetailsElement hist = (HTMLDetailsElement) DomGlobal.document.createElement("details");
        hist.className = "rel-backmerge-history";
        hist.setAttribute("data-bm-slot", "history");
        hist.setAttribute("hidden", "");
        HTMLElement histSummary = add(hist, "summary", "");
        histSummary.setAttribute("data-bm-slot", "history-summary");
        HTMLElement histList = add(hist, "div", "");
        histList.className = "rel-bm-history-list";
        histList.setAttribute("data-bm-slot", "history-list");
        panel.appendChild(hist);

        HTMLDetailsElement incDetails = (HTMLDetailsElement) DomGlobal.document.createElement("details");
        incDetails.className = "rel-backmerge-included-mismatch";
        incDetails.setAttribute("data-bm-slot", "included-mismatch");
        incDetails.setAttribute("hidden", "");
        HTMLElement incSummary = add(incDetails, "summary", "");
        incSummary.setAttribute("data-bm-slot", "included-mismatch-summary");
        HTMLElement incList = add(incDetails, "div", "");
        incList.className = "rel-bm-included-list";
        incList.setAttribute("data-bm-slot", "included-mismatch-list");
        panel.appendChild(incDetails);

        HTMLElement policyFoot = add(panel, "div", "");
        policyFoot.className = "rel-bm-policy-foot";
        policyFoot.setAttribute("data-bm-slot", "policy-foot");
        policyFoot.setAttribute("hidden", "");
        HTMLElement policyText = add(policyFoot, "span", "");
        policyText.className = "rel-bm-policy-text";
        policyText.setAttribute("data-bm-slot", "policy-text");

        return panel;
    }

    static String verificationLabel(String verification) {
        return "nerv_ci".equals(verification) ? Labels.t("releases.bm.nerv", "NERV 자체 CI 검증")
                : Labels.t("releases.bm.github", "GitHub 브랜치 보호");
    }

    static String verificationWarning() {
        return Labels.t("releases.bm.warning", "브랜치 보호가 없는 비공개 저장소 전용입니다. 최신 PR 커밋의 지정 워크플로 최신 실행과 필수 검사가 모두 성공해야 합니다. NERV 밖의 직접 push, 강제 push, 수동 병합은 통제할 수 없습니다.");
    }

    static String missingVerificationSettings() {
        return Labels.t("releases.bm.missing", "검증 CI 워크플로 파일명과 필수 검사 이름을 입력하세요.");
    }

    static String verificationSummary(JSONObject policy) {
        String mode = str(policy, "back_merge_mode");
        if (!"case".equals(mode) && !"actions".equals(mode)) return "";
        String verification = str(policy, "back_merge_verification");
        String summary = verificationLabel(verification);
        if ("nerv_ci".equals(verification)) {
            String ci = str(policy, "back_merge_ci").trim();
            String check = str(policy, "back_merge_check").trim();
            summary += " · " + (ci.isEmpty() || check.isEmpty() ? missingVerificationSettings() : ci + " / " + check);
            summary += " · " + verificationWarning();
        }
        return summary;
    }

    static void renderPolicyMeta(HTMLElement container, JSONObject release) {
        if (release == null) return;
        JSONObject policy = obj(release, "back_merge_policy");
        if (policy == null) return;
        String verification = verificationSummary(policy);
        if (!verification.isEmpty()) field(container, Labels.t("releases.bm.verification", "역병합 검증 방식"), verification);
        field(container, Labels.t("releases.bm.back_merge_mode", "역병합 방식"),
                str(policy, "back_merge_mode") + " · PR " + str(policy, "pr_usage")
                        + (str(policy, "reason").isEmpty() ? "" : (" · " + str(policy, "reason"))));
        if ("actions".equals(str(policy, "back_merge_mode"))) {
            field(container, Labels.t("releases.bm.back_merge_workflow", "역병합 워크플로"),
                    str(policy, "back_merge_workflow") + " · " + str(policy, "back_merge_ci")
                            + " / " + str(policy, "back_merge_check") + " · " + str(policy, "back_merge_method"));
        }
    }

    private static void syncStepperInPlace(HTMLElement ol, String status, String baseBranch) {
        String base = baseBranch.isEmpty() ? "main" : baseBranch;
        String[] labels = {
                Labels.t("releases.backMerge.stepPrepare", "PR 준비"),
                Labels.t("releases.backMerge.stepCi", "CI 검증"),
                Labels.t("releases.backMerge.stepResolve", "충돌 해소"),
                Labels.t("releases.backMerge.stepMerged", "{0} 병합 완료", base)
        };
        String[] states = computeStepStates(status);
        NodeList<Element> items = ol.querySelectorAll(":scope > li");
        for (int i = 0; i < labels.length && i < items.length; i++) {
            HTMLElement li = (HTMLElement) items.getAt(i);
            li.className = "rel-bm-step is-" + states[i];
            li.setAttribute("data-step-state", states[i]);
            if ("active".equals(states[i])) li.setAttribute("aria-current", "step");
            else li.removeAttribute("aria-current");
            setTextIfChanged(li.querySelector(".rel-bm-step-label"), labels[i]);
        }
    }

    private static String[] computeStepStates(String status) {
        switch (status) {
            case "merged":
                return new String[]{"done", "done", "skipped", "done"};
            case "resolving":
                return new String[]{"done", "done", "active", "pending"};
            case "ci_running":
                return new String[]{"done", "active", "pending", "pending"};
            case "retry":
                return new String[]{"done", "active", "pending", "pending"};
            case "blocked":
                return new String[]{"done", "error", "pending", "pending"};
            case "waiting":
            case "checking":
            default:
                return new String[]{"active", "pending", "pending", "pending"};
        }
    }

    private static void appendExternalLinkChip(HTMLElement parent, String label, String url, Icons.Icon icon, String kind) {
        HTMLElement a = add(parent, "a", "");
        a.className = "rel-bm-link-chip is-external";
        a.setAttribute("href", url);
        a.setAttribute("target", "_blank");
        a.setAttribute("rel", "noopener noreferrer");
        a.setAttribute("data-bm-link", kind);
        Icons.inline(a, icon);
        add(a, "span", label);
    }

    private static String firstNonEmpty(String... values) {
        if (values == null) return "";
        for (String v : values) {
            if (v != null && !v.trim().isEmpty()) return v.trim();
        }
        return "";
    }

    private static int readInt(JSONObject obj, String key, int fallback) {
        if (obj == null) return fallback;
        JSONValue v = obj.get(key);
        if (v == null || v.isNull() != null) return fallback;
        if (v.isNumber() != null) return (int) v.isNumber().doubleValue();
        if (v.isString() != null) {
            try {
                return Integer.parseInt(v.isString().stringValue().trim());
            } catch (Exception ignored) {}
        }
        return fallback;
    }

    private static double readEpochSeconds(JSONObject obj, String key) {
        if (obj == null) return 0;
        JSONValue v = obj.get(key);
        if (v == null || v.isNull() != null) return 0;
        if (v.isNumber() != null) {
            double n = v.isNumber().doubleValue();
            return n > 1e12 ? (n / 1000.0) : n;
        }
        if (v.isString() != null) {
            String raw = v.isString().stringValue().trim();
            if (raw.isEmpty()) return 0;
            try {
                double n = Double.parseDouble(raw);
                return n > 1e12 ? (n / 1000.0) : n;
            } catch (Exception ignored) {
                double ms = JsDate.parse(raw);
                return Double.isNaN(ms) ? 0 : (ms / 1000.0);
            }
        }
        return 0;
    }

    private static String formatTimestamp(JSONObject obj, String key) {
        if (obj == null) return "";
        JSONValue v = obj.get(key);
        if (v == null || v.isNull() != null) return "";
        if (v.isNumber() != null) {
            double n = v.isNumber().doubleValue();
            if (n <= 0) return "";
            double ms = n > 1e12 ? n : (n * 1000.0);
            return new JsDate(ms).toISOString().replace("T", " ").replace(".000Z", "Z");
        }
        String raw = str(obj, key).trim();
        if (raw.isEmpty()) return "";
        try {
            double n = Double.parseDouble(raw);
            if (n <= 0) return "";
            double ms = n > 1e12 ? n : (n * 1000.0);
            return new JsDate(ms).toISOString().replace("T", " ").replace(".000Z", "Z");
        } catch (Exception ignored) {
            return raw.replace("T", " ");
        }
    }
}
