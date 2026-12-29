package dev.sayaya.nerv.releases;

import com.google.gwt.http.client.URL;
import com.google.gwt.json.client.JSONObject;
import com.google.gwt.json.client.JSONValue;
import dev.sayaya.nerv.bridge.Host;
import dev.sayaya.nerv.components.EntityLinks;
import dev.sayaya.nerv.components.Icons;
import dev.sayaya.nerv.components.Labels;
import elemental2.core.JsDate;
import elemental2.dom.DomGlobal;
import elemental2.dom.HTMLDetailsElement;
import elemental2.dom.HTMLElement;

import java.util.ArrayList;
import java.util.List;

import static dev.sayaya.nerv.components.View.*;

/**
 * Dedicated MD3 back-merge tracking panel (.rel-backmerge-panel) for ReleaseDetailCard.
 * Consolidates back_merge / back_merge_milestone / back_merge_runs / merge_preview /
 * base-branch mismatch PRs into a structured, accessible tracking surface.
 */
final class ReleaseBackmergePanel {
    private ReleaseBackmergePanel() {}

    static String statusLabel(String status) {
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
        Runnable nav = caseId.isEmpty() ? null : () -> Host.go("/cases/" + URL.encodePathSegment(caseId));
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
        if (!hasActiveData) return;

        String status = firstNonEmpty(
                gate == null ? "" : str(gate, "status").trim(),
                bm == null ? "" : str(bm, "status").trim(),
                isBackMergingState ? "checking" : ""
        );
        String tone = status.isEmpty()
                ? (hasPreview || !riskMismatches.isEmpty() ? "warn" : "neutral")
                : statusTone(status);

        HTMLElement panel = add(card, "section", "");
        panel.className = "rel-backmerge-panel tone-" + tone;
        panel.setAttribute("data-milestone", "back-merge");
        panel.setAttribute("data-bm-state", status.isEmpty() ? "none" : status);
        panel.setAttribute("data-bm-tone", tone);
        panel.setAttribute("aria-live", "polite");
        panel.setAttribute("aria-label", Labels.t("releases.bm.title", "운영 배포 후 역병합"));

        // 1. Header: title + status badge + attempt/time meta + quick tracking links
        HTMLElement header = add(panel, "div", "");
        header.className = "rel-bm-header";

        HTMLElement titleGroup = add(header, "div", "");
        titleGroup.className = "rel-bm-title-group";

        HTMLElement titleRow = add(titleGroup, "div", "");
        titleRow.className = "rel-bm-title-row";
        Icons.inline(titleRow, Icons.CODE_BRANCH);
        add(titleRow, "strong", Labels.t("releases.bm.title", "운영 배포 후 역병합")).className = "rel-bm-heading";

        if (!status.isEmpty()) {
            HTMLElement badge = add(titleRow, "span", statusLabel(status));
            badge.className = "rel-bm-status-badge tone-" + tone;
            badge.setAttribute("data-bm-status", status);
        }

        int attempt = readInt(gate, "attempt", readInt(bm, "attempt", runs.size()));
        if (attempt > 0) {
            HTMLElement attemptBadge = add(titleRow, "span",
                    Labels.t("releases.backMerge.attempt", "시도 #{0}", String.valueOf(attempt)));
            attemptBadge.className = "rel-bm-attempt-badge";
        }

        // Timestamps: elapsed, updated_at, retry_at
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

        if (elapsedMin >= 0 || !updatedStr.isEmpty() || !retryStr.isEmpty()) {
            HTMLElement metaRow = add(titleGroup, "div", "");
            metaRow.className = "rel-bm-meta-row";
            if (elapsedMin >= 0) {
                add(metaRow, "span", elapsedMin + " " + Labels.t("releases.bm.minutes", "분 경과"))
                        .className = "rel-bm-meta-item";
            }
            if (!updatedStr.isEmpty()) {
                add(metaRow, "span", Labels.t("releases.bm.updated", "마지막 갱신") + " " + updatedStr)
                        .className = "rel-bm-meta-item";
            }
            if (!retryStr.isEmpty() && !isDone) {
                add(metaRow, "span", Labels.t("releases.backMerge.nextRetry", "다음 재조회") + " " + retryStr)
                        .className = "rel-bm-meta-item is-retry";
            }
        }

        // Quick tracking links (PR, CI, Workflow, Job, Back-merge Case)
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

        HTMLElement links = add(header, "div", "");
        links.className = "rel-bm-links";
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
            caseBtn.addEventListener("click", e -> Host.go("/cases/" + URL.encodePathSegment(caseId)));
        }
        if (links.childElementCount == 0) {
            links.remove();
        }

        // 2. Stepper & Progress bar (when back-merge status is tracked)
        if (!status.isEmpty() && !"skipped".equals(status)) {
            renderStepper(panel, status, release == null ? "" : str(release, "base_branch").trim());
            if (isActiveStatus(status) || isBackMergingState && !isDone && !"blocked".equals(status)) {
                HTMLElement prog = add(panel, "md-linear-progress", "");
                prog.className = "rel-bm-progress";
                prog.setAttribute("indeterminate", "");
                prog.setAttribute("aria-label", statusLabel(status));
            }
        }

        // 3. Body: separated reason & next_action + SHA copy chips + long-wait alert
        String reason = firstNonEmpty(str(gate, "reason").trim(), str(bm, "reason").trim());
        String nextAction = firstNonEmpty(str(gate, "next_action").trim(), str(bm, "next_action").trim());
        String headSha = firstNonEmpty(str(gate, "head_sha").trim(), str(bm, "head_sha").trim());
        String baseSha = firstNonEmpty(str(gate, "base_sha").trim(), str(bm, "base_sha").trim());

        if (!reason.isEmpty() || !nextAction.isEmpty()) {
            HTMLElement body = add(panel, "div", "");
            body.className = "rel-bm-body tone-" + tone;
            if ("blocked".equals(status)) {
                body.setAttribute("role", "alert");
            }
            if (!reason.isEmpty()) {
                HTMLElement reasonBlock = add(body, "div", "");
                reasonBlock.className = "rel-bm-reason";
                add(reasonBlock, "span", Labels.t("releases.backMerge.reasonLabel", "현재 상태")).className = "rel-bm-field-k";
                HTMLElement reasonVal = add(reasonBlock, "p", "");
                reasonVal.className = "rel-bm-field-v";
                EntityLinks.appendTextWithLinks(reasonVal, reason);
            }
            if (!nextAction.isEmpty()) {
                HTMLElement nextBlock = add(body, "div", "");
                nextBlock.className = "rel-bm-next-action";
                add(nextBlock, "span", Labels.t("releases.backMerge.nextActionLabel", "다음 조치")).className = "rel-bm-field-k";
                HTMLElement nextVal = add(nextBlock, "p", "");
                nextVal.className = "rel-bm-field-v";
                EntityLinks.appendTextWithLinks(nextVal, nextAction);
            }
        }

        if (!isDone && elapsedMin >= 30) {
            HTMLElement late = add(panel, "div", Labels.t("releases.bm.late", "장기 대기 · 실행 로그와 권한을 확인하세요"));
            late.className = "rel-bm-alert is-warn";
            late.setAttribute("role", "alert");
        }

        // SHA chips (one-click copy) + concise branch/policy context
        if (!headSha.isEmpty() || !baseSha.isEmpty()) {
            HTMLElement shaRow = add(panel, "div", "");
            shaRow.className = "rel-bm-sha-row";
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

        // 4. Merge preview conflict warning & unincluded branch-mismatch PR warnings
        if (hasPreview) {
            HTMLElement previewAlert = add(panel, "div", "");
            previewAlert.className = "rel-bm-alert is-warn";
            previewAlert.setAttribute("role", "alert");
            previewAlert.setAttribute("data-bm-alert", "merge-preview");
            add(previewAlert, "strong", Labels.t("releases.backMerge.preview", "역병합 충돌 예상 "));
            add(previewAlert, "span", (str(preview, "files") + " " + str(preview, "prs")).trim());
        }

        if (!riskMismatches.isEmpty()) {
            HTMLElement mismatchBox = add(panel, "div", "");
            mismatchBox.className = "rel-bm-alert is-warn";
            mismatchBox.setAttribute("role", "alert");
            mismatchBox.setAttribute("data-bm-alert", "mismatch-risk");
            for (JSONObject pr : riskMismatches) {
                String inclusion = pr.get("included_in_release") == null
                        ? Labels.t("releases.backMerge.unknown", "포함 여부 미확인")
                        : Labels.t("releases.backMerge.missing", "미포함");
                add(mismatchBox, "p", "PR #" + str(pr, "number")
                        + Labels.t("releases.backMerge.mismatch", " 대상 브랜치 불일치 · ")
                        + str(pr, "base_branch") + " · " + inclusion);
            }
        }

        // 5. Collapsible attempt history (<details class="rel-backmerge-history">)
        if (!runs.isEmpty()) {
            HTMLDetailsElement hist = (HTMLDetailsElement) DomGlobal.document.createElement("details");
            hist.className = "rel-backmerge-history";
            add(hist, "summary", Labels.t("releases.backMerge.historySummary", "시도 이력 ({0}건)", String.valueOf(runs.size())));
            HTMLElement list = add(hist, "div", "");
            list.className = "rel-bm-history-list";
            for (JSONObject run : runs) {
                HTMLElement item = add(list, "div", "");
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
            panel.appendChild(hist);
        }

        // 6. Collapsible already-included branch mismatch PRs (noise reduction)
        if (!includedMismatches.isEmpty()) {
            HTMLDetailsElement incDetails = (HTMLDetailsElement) DomGlobal.document.createElement("details");
            incDetails.className = "rel-backmerge-included-mismatch";
            add(incDetails, "summary", Labels.t("releases.backMerge.includedMismatchSummary",
                    "이미 포함된 대상 브랜치 불일치 PR ({0}건)", String.valueOf(includedMismatches.size())));
            HTMLElement incList = add(incDetails, "div", "");
            incList.className = "rel-bm-included-list";
            for (JSONObject pr : includedMismatches) {
                add(incList, "p", "PR #" + str(pr, "number")
                        + Labels.t("releases.backMerge.mismatch", " 대상 브랜치 불일치 · ")
                        + str(pr, "base_branch") + " · " + Labels.t("releases.backMerge.included", "포함됨"));
            }
            panel.appendChild(incDetails);
        }

        // 7. Compact policy footer inside panel when policy exists
        if (policy != null) {
            renderPolicySummary(panel, release, policy);
        }
    }

    static void renderPolicyMeta(HTMLElement container, JSONObject release) {
        if (release == null) return;
        JSONObject policy = obj(release, "back_merge_policy");
        if (policy == null) return;
        field(container, Labels.t("releases.bm.back_merge_mode", "역병합 방식"),
                str(policy, "back_merge_mode") + " · PR " + str(policy, "pr_usage")
                        + (str(policy, "reason").isEmpty() ? "" : (" · " + str(policy, "reason"))));
        if ("actions".equals(str(policy, "back_merge_mode"))) {
            field(container, Labels.t("releases.bm.back_merge_workflow", "역병합 워크플로"),
                    str(policy, "back_merge_workflow") + " · " + str(policy, "back_merge_ci")
                            + " / " + str(policy, "back_merge_check") + " · " + str(policy, "back_merge_method"));
        }
    }

    private static void renderPolicySummary(HTMLElement panel, JSONObject release, JSONObject policy) {
        HTMLElement foot = add(panel, "div", "");
        foot.className = "rel-bm-policy-foot";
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
        add(foot, "span", summary).className = "rel-bm-policy-text";
    }

    private static void renderStepper(HTMLElement panel, String status, String baseBranch) {
        String base = baseBranch.isEmpty() ? "main" : baseBranch;
        String[] labels = {
                Labels.t("releases.backMerge.stepPrepare", "PR 준비"),
                Labels.t("releases.backMerge.stepCi", "CI 검증"),
                Labels.t("releases.backMerge.stepResolve", "충돌 해소"),
                Labels.t("releases.backMerge.stepMerged", "{0} 병합 완료", base)
        };
        String[] states = computeStepStates(status);
        HTMLElement ol = add(panel, "ol", "");
        ol.className = "rel-bm-stepper";
        ol.setAttribute("aria-label", Labels.t("releases.backMerge.stepperAria", "역병합 진행 단계"));
        for (int i = 0; i < labels.length; i++) {
            HTMLElement li = add(ol, "li", "");
            li.className = "rel-bm-step is-" + states[i];
            li.setAttribute("data-step-state", states[i]);
            if ("active".equals(states[i])) li.setAttribute("aria-current", "step");
            HTMLElement dot = add(li, "span", String.valueOf(i + 1));
            dot.className = "rel-bm-step-dot";
            dot.setAttribute("aria-hidden", "true");
            add(li, "span", labels[i]).className = "rel-bm-step-label";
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
        a.className = "rel-bm-link-chip";
        a.setAttribute("href", url);
        a.setAttribute("target", "_blank");
        a.setAttribute("rel", "noopener noreferrer");
        a.setAttribute("data-bm-link", kind);
        Icons.inline(a, icon);
        add(a, "span", label);
    }

    private static String firstNonEmpty(String... vals) {
        for (String v : vals) {
            if (v != null && !v.trim().isEmpty()) return v.trim();
        }
        return "";
    }

    private static int readInt(JSONObject o, String key, int fallback) {
        if (o == null) return fallback;
        JSONValue v = o.get(key);
        if (v == null || v.isNull() != null) return fallback;
        if (v.isNumber() != null) return (int) v.isNumber().doubleValue();
        try {
            return Integer.parseInt(str(o, key).trim());
        } catch (Exception e) {
            return fallback;
        }
    }

    private static double readEpochSeconds(JSONObject o, String key) {
        if (o == null) return 0;
        JSONValue v = o.get(key);
        if (v == null || v.isNull() != null) return 0;
        if (v.isNumber() != null) return v.isNumber().doubleValue();
        String s = str(o, key).trim();
        if (s.isEmpty()) return 0;
        double ms = parseIsoMillis(s);
        return ms > 0 ? (ms / 1000.0) : 0;
    }

    private static String formatTimestamp(JSONObject o, String key) {
        if (o == null) return "";
        JSONValue v = o.get(key);
        if (v == null || v.isNull() != null) return "";
        if (v.isNumber() != null) {
            double sec = v.isNumber().doubleValue();
            if (sec <= 0) return "";
            String iso = new JsDate(sec * 1000.0).toISOString();
            return iso.length() >= 19 ? iso.substring(0, 19).replace('T', ' ') + "Z" : iso;
        }
        String s = str(o, key).trim();
        if (s.length() >= 19 && s.charAt(10) == 'T') {
            return s.substring(0, 19).replace('T', ' ') + (s.endsWith("Z") ? "Z" : "");
        }
        return s;
    }
}
