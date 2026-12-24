package dev.sayaya.nerv.components;

import com.google.gwt.json.client.*;
import elemental2.dom.*;
import jsinterop.base.Js;
import java.util.ArrayList;
import java.util.List;

import static dev.sayaya.nerv.components.View.*;

final class ViewReports {
    private ViewReports() {}

    static void renderCIReport(Element parent, JSONObject ciReport) {
        if (parent == null || ciReport == null) return;
        String candSha = str(ciReport, "candidate_sha");
        String overall = str(ciReport, "overall_status");
        String errText = str(ciReport, "error");
        List<JSONValue> checks = values(ciReport, "checks");
        if (candSha.isEmpty() && checks.isEmpty() && errText.isEmpty() && !"ambiguous".equals(overall)) return;

        boolean queryFailed = !errText.isEmpty() && ("missing".equals(overall) || overall.isEmpty());
        HTMLElement box = add(parent, "section", "");
        box.className = "ci-status-panel";
        box.setAttribute("data-ci-status", queryFailed ? "error" : overall);

        HTMLElement head = add(box, "div", "");
        head.className = "ci-panel-head";
        HTMLElement titleWrap = add(head, "span", "");
        titleWrap.className = "ci-panel-title";
        Icons.inline(titleWrap, queryFailed ? Icons.TRIANGLE_EXCLAMATION_SOLID : ciStatusIcon(overall));
        titleWrap.appendChild(DomGlobal.document.createTextNode(Labels.t("view.s022", "후보 커밋 CI 검증")));

        HTMLElement badge = add(head, "small", queryFailed ? Labels.t("view.s053", "조회 오류") : ciStatusLabel(overall));
        badge.setAttribute("data-tone", queryFailed ? "error" : ciStatusTone(overall));

        String shortSha = candSha.length() > 10 ? candSha.substring(0, 10) : candSha;
        String repo = str(ciReport, "repo");
        String metaText = (repo.isEmpty() ? "" : repo + " @ ") + shortSha;
        if (!metaText.isEmpty()) {
            HTMLElement shaCode = add(box, "code", metaText);
            shaCode.className = "ci-sha-code";
            if (!candSha.isEmpty()) shaCode.setAttribute("title", candSha);
        }
        if (!errText.isEmpty()) {
            HTMLElement warn = add(box, "div", "");
            warn.className = "doc-drift-alert";
            Icons.inline(warn, Icons.TRIANGLE_EXCLAMATION_SOLID);
            warn.appendChild(DomGlobal.document.createTextNode(errText));
        }

        if (!checks.isEmpty()) {
            HTMLElement list = add(box, "div", "");
            list.className = "ci-check-list";
            for (JSONValue val : checks) {
                JSONObject chk = val == null ? null : val.isObject();
                if (chk == null) continue;
                String wf = str(chk, "workflow");
                String st = str(chk, "status");
                String doneAt = str(chk, "completed_at");
                String runUrl = str(chk, "run_url");
                String prov = str(chk, "provider");

                HTMLElement row = add(list, "div", "");
                row.className = "ci-check-row";
                row.setAttribute("data-status", st);

                HTMLElement wfLeft = add(row, "div", "");
                wfLeft.className = "ci-check-main";
                Icons.inline(wfLeft, ciStatusIcon(st));
                add(wfLeft, "strong", wf);
                HTMLElement stPill = add(wfLeft, "small", ciStatusLabel(st));
                stPill.setAttribute("data-tone", ciStatusTone(st));

                HTMLElement wfRight = add(row, "div", "");
                wfRight.className = "ci-check-meta";
                if (!doneAt.isEmpty()) {
                    HTMLElement ts = add(wfRight, "span", doneAt);
                    ts.className = "ci-check-time";
                }
                if (runUrl.startsWith("https://") || runUrl.startsWith("http://")) {
                    HTMLElement chip = add(wfRight, "md-assist-chip", "");
                    chip.className = "ext-link ci-run-link";
                    chip.setAttribute("label", Labels.t("view.s023", "실행 로그"));
                    chip.setAttribute("href", runUrl);
                    chip.setAttribute("target", "_blank");
                    if (!prov.isEmpty()) chip.setAttribute("data-provider", prov);
                    Icons.slot(chip, "icon", Icons.forProvider(prov));
                    chip.addEventListener("click", Event::stopPropagation);
                }
            }
        }
    }

    /** Renders read-only Argo CD GitOps sync and health verification against {@code candidate_sha}. */
    static void renderGitOpsReport(Element parent, JSONObject gitopsReport) {
        if (parent == null || gitopsReport == null) return;
        String app = str(gitopsReport, "application");
        if (app.isEmpty()) return;

        String sync = str(gitopsReport, "sync_status");
        String health = str(gitopsReport, "health_status");
        boolean revMatch = bool(gitopsReport, "revision_match");
        String syncedRev = str(gitopsReport, "synced_revision");
        String candSha = str(gitopsReport, "candidate_sha");
        String finishedAt = str(gitopsReport, "finished_at");
        String appUrl = str(gitopsReport, "app_url");

        boolean ok = "Synced".equals(sync) && "Healthy".equals(health) && (candSha.isEmpty() || revMatch);
        boolean degraded = "Degraded".equals(health) || "Missing".equals(health) || (!candSha.isEmpty() && !revMatch && !"Progressing".equals(health));
        String tone = ok ? "done" : (degraded ? "error" : "warn");

        HTMLElement box = add(parent, "section", "");
        box.className = "ci-status-panel gitops-panel";
        box.setAttribute("data-ci-status", ok ? "passed" : (degraded ? "failed" : "running"));

        HTMLElement head = add(box, "div", "");
        head.className = "ci-panel-head";
        HTMLElement titleWrap = add(head, "span", "");
        titleWrap.className = "ci-panel-title";
        Icons.inline(titleWrap, Icons.CUBES);
        titleWrap.appendChild(DomGlobal.document.createTextNode(Labels.t("view.s035", "Argo CD 운영 동기화 상태")));

        HTMLElement badge = add(head, "small", sync + " / " + health);
        badge.setAttribute("data-tone", tone);

        HTMLElement row = add(box, "div", "");
        row.className = "ci-check-row";
        HTMLElement left = add(row, "div", "");
        left.className = "ci-check-main";
        add(left, "strong", app);
        if (!syncedRev.isEmpty()) {
            String shortRev = syncedRev.length() > 10 ? syncedRev.substring(0, 10) : syncedRev;
            add(left, "code", shortRev);
        }
        if (!candSha.isEmpty()) {
            HTMLElement matchBadge = add(left, "small", revMatch
                    ? Labels.t("view.s036", "후보 SHA 일치")
                    : Labels.t("view.s037", "후보 SHA 불일치"));
            matchBadge.setAttribute("data-tone", revMatch ? "done" : "error");
        }

        HTMLElement right = add(row, "div", "");
        right.className = "ci-check-meta";
        if (!finishedAt.isEmpty()) {
            add(right, "span", finishedAt).className = "ci-check-time";
        }
        if (appUrl.startsWith("https://") || appUrl.startsWith("http://")) {
            HTMLElement chip = add(right, "md-assist-chip", "");
            chip.className = "ext-link";
            chip.setAttribute("label", "Argo CD");
            chip.setAttribute("href", appUrl);
            chip.setAttribute("target", "_blank");
            chip.setAttribute("data-provider", "argocd");
            Icons.slot(chip, "icon", Icons.CUBES);
            chip.addEventListener("click", Event::stopPropagation);
        }
    }

    /** Renders read-only Prometheus canary metric observation (Before -> After vs Threshold). */
    static void renderCanaryReport(Element parent, JSONObject canaryReport) {
        if (parent == null || canaryReport == null) return;
        String state = str(canaryReport, "state");
        List<JSONValue> metrics = values(canaryReport, "metrics");
        if (state.isEmpty() && metrics.isEmpty()) return;

        String tone = "healthy".equals(state) ? "done"
                : (("breached".equals(state) || "ambiguous".equals(state)) ? "error" : "warn");
        String stateLabel;
        if ("healthy".equals(state)) stateLabel = Labels.t("view.s039", "기준선 이내 정상");
        else if ("breached".equals(state)) stateLabel = Labels.t("view.s040", "기준선 이탈 경보");
        else if ("missing".equals(state)) stateLabel = Labels.t("view.s049", "필수 지표 누락");
        else if ("ambiguous".equals(state)) stateLabel = Labels.t("view.s050", "다중 시계열 오류");
        else stateLabel = Labels.t("view.s041", "카나리 관측 중");

        HTMLElement box = add(parent, "section", "");
        box.className = "ci-status-panel canary-panel";
        box.setAttribute("data-ci-status", "healthy".equals(state) ? "passed"
                : (("breached".equals(state) || "ambiguous".equals(state)) ? "failed" : "running"));

        HTMLElement head = add(box, "div", "");
        head.className = "ci-panel-head";
        HTMLElement titleWrap = add(head, "span", "");
        titleWrap.className = "ci-panel-title";
        Icons.inline(titleWrap, Icons.WAVE_PULSE);
        String win = str(canaryReport, "window");
        titleWrap.appendChild(DomGlobal.document.createTextNode(
                Labels.t("view.s038", "Prometheus 카나리 관측") + (win.isEmpty() ? "" : " (" + win + ")")));

        HTMLElement badge = add(head, "small", stateLabel);
        badge.setAttribute("data-tone", tone);

        if (!metrics.isEmpty()) {
            HTMLElement list = add(box, "div", "");
            list.className = "ci-check-list";
            for (JSONValue mv : metrics) {
                JSONObject m = mv == null ? null : mv.isObject();
                if (m == null) continue;
                String key = str(m, "key");
                String unit = str(m, "unit");
                String mStatus = str(m, "status");
                boolean breached = bool(m, "breached") || "breached".equals(mStatus);
                boolean ambiguous = "ambiguous".equals(mStatus);
                boolean missing = "missing".equals(mStatus) || (!bool(m, "has_after") && !ambiguous && !breached && !"ok".equals(mStatus));
                double before = num(m, "baseline");
                double current = num(m, "current");
                double threshold = num(m, "threshold");
                String dir = str(m, "direction");
                String cmp = "min".equals(dir) ? ">= " : "<= ";

                HTMLElement row = add(list, "div", "");
                row.className = "ci-check-row";
                HTMLElement left = add(row, "div", "");
                left.className = "ci-check-main";
                Icons.inline(left, (breached || ambiguous || missing) ? Icons.TRIANGLE_EXCLAMATION_SOLID : Icons.CIRCLE_CHECK_SOLID);
                add(left, "strong", key);
                String rowBadgeTxt = breached ? Labels.t("view.s042", "이탈")
                        : (ambiguous ? Labels.t("view.s052", "다중 시계열")
                        : (missing ? Labels.t("view.s051", "누락") : Labels.t("view.s043", "정상")));
                String rowTone = (breached || ambiguous) ? "error" : (missing ? "warn" : "done");
                HTMLElement stBadge = add(left, "small", rowBadgeTxt);
                stBadge.setAttribute("data-tone", rowTone);

                HTMLElement right = add(row, "div", "");
                right.className = "ci-check-meta";
                String suffix = unit.isEmpty() ? "" : unit;
                String valText = missing ? ("— (" + Labels.t("view.s044", "기준 ") + cmp + fmtNum(threshold) + suffix + ")")
                        : (fmtNum(before) + suffix + " -> " + fmtNum(current) + suffix
                        + " (" + Labels.t("view.s044", "기준 ") + cmp + fmtNum(threshold) + suffix + ")");
                add(right, "code", valText);
            }
        }
        String dashUrl = str(canaryReport, "dashboard_url");
        if (dashUrl.startsWith("https://") || dashUrl.startsWith("http://")) {
            HTMLElement row = add(box, "div", "");
            row.className = "ci-check-meta";
            HTMLElement chip = add(row, "md-assist-chip", "");
            chip.className = "ext-link";
            chip.setAttribute("label", Labels.t("view.s045", "관측 대시보드"));
            chip.setAttribute("href", dashUrl);
            chip.setAttribute("target", "_blank");
            chip.setAttribute("data-provider", "prometheus");
            Icons.slot(chip, "icon", Icons.WAVE_PULSE);
            chip.addEventListener("click", Event::stopPropagation);
        }
    }

    /** Renders outbound published Case completion reports or Release Notes (Obsidian Vault / Confluence). */
    static void renderPublishedDocs(Element parent, List<JSONValue> publishedDocs) {
        if (parent == null || publishedDocs == null || publishedDocs.isEmpty()) return;
        HTMLElement box = add(parent, "section", "");
        box.className = "doc-refs-panel published-docs-panel";

        HTMLElement head = add(box, "div", "");
        head.className = "ci-panel-head";
        HTMLElement titleWrap = add(head, "span", "");
        titleWrap.className = "ci-panel-title";
        Icons.inline(titleWrap, Icons.FILE_LINES);
        titleWrap.appendChild(DomGlobal.document.createTextNode(Labels.t("view.s046", "발행된 완료 보고서 및 릴리즈 노트")));

        for (JSONValue val : publishedDocs) {
            JSONObject doc = val == null ? null : val.isObject();
            if (doc == null) continue;
            String prov = str(doc, "provider");
            String src = str(doc, "source_name");
            String title = str(doc, "title");
            String ver = str(doc, "version");
            String relPath = str(doc, "rel_path");
            String docId = str(doc, "doc_id");
            String url = str(doc, "url");
            boolean preserved = bool(doc, "preserved_existing");

            HTMLElement row = add(box, "div", "");
            row.className = "ci-check-row";
            HTMLElement left = add(row, "div", "");
            left.className = "ci-check-main";
            Icons.inline(left, Icons.forProvider(prov));
            String display = !title.isEmpty() ? title : (!relPath.isEmpty() ? relPath : docId);
            add(left, "strong", display);
            HTMLElement provBadge = add(left, "small", prov + (ver.isEmpty() ? "" : " v" + ver));
            provBadge.setAttribute("data-tone", "done");
            if (preserved) {
                HTMLElement pBadge = add(left, "small", Labels.t("view.s047", "기존 수기 편집본 보존됨"));
                pBadge.setAttribute("data-tone", "warn");
            }

            HTMLElement right = add(row, "div", "");
            right.className = "ci-check-meta";
            String loc = !relPath.isEmpty() ? (src.isEmpty() ? relPath : src + ":" + relPath)
                    : (src.isEmpty() ? docId : src + "#" + docId);
            if (!loc.isEmpty()) add(right, "code", loc);
            if (url.startsWith("https://") || url.startsWith("http://")) {
                HTMLElement chip = add(right, "md-assist-chip", "");
                chip.className = "ext-link";
                chip.setAttribute("label", Labels.t("view.s026", "원문 열기"));
                chip.setAttribute("href", url);
                chip.setAttribute("target", "_blank");
                chip.setAttribute("data-provider", prov);
                Icons.slot(chip, "icon", Icons.EXTERNAL_LINK);
                chip.addEventListener("click", Event::stopPropagation);
            }
        }
    }

    /**
     * Renders version/hash-pinned reference documents (Confluence runbooks &amp; Obsidian Vault Markdown notes),
     * highlighting pre-approval drift and separating post-approval notes from frozen decision snapshots.
     */
    static void renderDocReferences(Element parent, List<JSONValue> docRefs) {
        if (parent == null || docRefs == null || docRefs.isEmpty()) return;
        HTMLElement box = add(parent, "section", "");
        box.className = "doc-refs-panel";

        HTMLElement head = add(box, "div", "");
        head.className = "ci-panel-head";
        HTMLElement titleWrap = add(head, "span", "");
        titleWrap.className = "ci-panel-title";
        Icons.inline(titleWrap, Icons.FILE_LINES);
        titleWrap.appendChild(DomGlobal.document.createTextNode(Labels.t("view.s024", "참조 문서 스냅샷 (미승인 · 공식 지침 아님)")));

        for (JSONValue val : docRefs) {
            JSONObject ref = val == null ? null : val.isObject();
            if (ref == null) continue;
            String prov = str(ref, "provider");
            String docId = str(ref, "doc_id");
            String title = str(ref, "title");
            String revVer = str(ref, "reviewed_version");
            String url = str(ref, "url");
            String excerpt = str(ref, "snapshot_excerpt");
            boolean drifted = bool(ref, "drifted");
            boolean postDec = bool(ref, "post_decision");
            String driftNotice = str(ref, "drift_notice");

            HTMLElement item = add(box, "div", "");
            item.className = "doc-ref-item";
            if (drifted) item.setAttribute("data-drifted", "true");

            HTMLElement top = add(item, "div", "");
            top.className = "ci-check-row";
            HTMLElement left = add(top, "div", "");
            left.className = "ci-check-main";
            Icons.inline(left, Icons.forProvider(prov));
            add(left, "strong", title.isEmpty() ? docId : title);
            HTMLElement verBadge = add(left, "small",
                    Labels.t("view.s025", "고정 버전 ") + (revVer.isEmpty() ? "—" : revVer));
            verBadge.setAttribute("data-tone", drifted ? "warn" : "done");
            if (postDec) {
                HTMLElement postBadge = add(left, "small", Labels.t("view.s048", "승인 이후 후속 첨부"));
                postBadge.setAttribute("data-tone", "neutral");
            }

            HTMLElement right = add(top, "div", "");
            right.className = "ci-check-meta";
            add(right, "code", prov + ":" + docId);
            if (url.startsWith("https://") || url.startsWith("http://")) {
                HTMLElement chip = add(right, "md-assist-chip", "");
                chip.className = "ext-link";
                chip.setAttribute("label", Labels.t("view.s026", "원문 열기"));
                chip.setAttribute("href", url);
                chip.setAttribute("target", "_blank");
                Icons.slot(chip, "icon", Icons.EXTERNAL_LINK);
                chip.addEventListener("click", Event::stopPropagation);
            }

            if (drifted && !driftNotice.isEmpty()) {
                HTMLElement warn = add(item, "div", "");
                warn.className = "doc-drift-alert";
                Icons.inline(warn, Icons.TRIANGLE_EXCLAMATION_SOLID);
                warn.appendChild(DomGlobal.document.createTextNode(
                        driftNotice + Labels.t("view.s027", " — 승인 전 원문이 변경되었습니다")));
            }
            if (!excerpt.isEmpty()) {
                renderMarkdownDocReader(item, Labels.t("view.s028", "검토 당시 고정 본문 스냅샷 열람"), null, excerpt, "doc-snapshot-reader");
            }
        }
    }

    private static String fmtNum(double v) {
        long rounded = Math.round(v * 100.0);
        if (rounded % 100 == 0) return String.valueOf(rounded / 100);
        if (rounded % 10 == 0) return (rounded / 100) + "." + Math.abs((rounded / 10) % 10);
        long absRem = Math.abs(rounded % 100);
        return (rounded / 100) + "." + (absRem < 10 ? "0" + absRem : String.valueOf(absRem));
    }

    private static Icons.Icon ciStatusIcon(String st) {
        if ("passed".equals(st)) return Icons.CIRCLE_CHECK_SOLID;
        if ("running".equals(st)) return Icons.ARROWS_ROTATE;
        if ("ambiguous".equals(st)) return Icons.TRIANGLE_EXCLAMATION_SOLID;
        if ("failed".equals(st) || "cancelled".equals(st)) return Icons.TRIANGLE_EXCLAMATION_SOLID;
        return Icons.CLOCK;
    }

    private static String ciStatusTone(String st) {
        if ("passed".equals(st)) return "done";
        if ("running".equals(st) || "ambiguous".equals(st)) return "warn";
        if ("failed".equals(st) || "cancelled".equals(st)) return "error";
        return "neutral";
    }

    private static String ciStatusLabel(String st) {
        if ("passed".equals(st)) return Labels.t("view.s029", "필수 검사 통과");
        if ("running".equals(st)) return Labels.t("view.s030", "재실행 / 진행 중");
        if ("failed".equals(st)) return Labels.t("view.s031", "검사 실패");
        if ("cancelled".equals(st)) return Labels.t("view.s032", "취소됨");
        if ("ambiguous".equals(st)) return Labels.t("view.s034", "CI 커넥터 선택 필요");
        return Labels.t("view.s033", "해당 SHA 실행 없음");
    }
}
