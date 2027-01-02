package dev.sayaya.nerv.inbox;

import dev.sayaya.nerv.components.EntityLinks;
import dev.sayaya.nerv.components.Icons;
import dev.sayaya.nerv.components.Labels;
import dev.sayaya.nerv.components.RxBindings;
import dev.sayaya.nerv.components.RxHost;
import dev.sayaya.nerv.components.SessionSuggestBox;
import dev.sayaya.nerv.components.SubscriptionBag;
import dev.sayaya.rx.Observable;
import dev.sayaya.rx.subject.BehaviorSubject;
import dev.sayaya.rx.subject.Subject;

import com.google.gwt.core.client.EntryPoint;
import com.google.gwt.http.client.URL;
import com.google.gwt.json.client.JSONObject;
import com.google.gwt.json.client.JSONValue;
import dev.sayaya.nerv.bridge.Host;
import elemental2.core.JsDate;
import elemental2.dom.DomGlobal;
import elemental2.dom.Element;
import elemental2.dom.HTMLDetailsElement;
import elemental2.dom.HTMLElement;
import elemental2.dom.KeyboardEvent;
import jsinterop.base.Js;

import java.util.ArrayList;
import java.util.HashMap;
import java.util.HashSet;
import java.util.LinkedHashSet;
import java.util.List;
import java.util.Map;
import java.util.Set;
import java.util.function.Consumer;

import static dev.sayaya.nerv.components.View.*;

import static dev.sayaya.nerv.inbox.Inbox.*;

final class InboxDecisionContextRenderer {
    private InboxDecisionContextRenderer() {}

    static String buildHighRiskConfirmLabel(String label, String refId, List<JSONValue> evItems) {
        StringBuilder sb = new StringBuilder(label != null ? label : "");
        if (refId != null && !refId.trim().isEmpty()) {
            sb.append("\n").append(Labels.t("inbox.s004", "검토 대상")).append(": ").append(refId.trim());
        }
        int shown = 0;
        if (evItems != null) {
            for (JSONValue item : evItems) {
                if (item == null || item.isString() == null) continue;
                String line = humanizeEvidenceLine(item.isString().stringValue()).trim();
                if (line.isEmpty()) continue;
                if (shown == 0) sb.append("\n");
                sb.append("\n• ").append(line);
                shown++;
                if (shown >= 4) break;
            }
        }
        return sb.toString();
    }

    static int jsonInt(JSONObject o, String key) {
        if (o == null || o.get(key) == null || o.get(key).isNumber() == null) return 0;
        return (int) Math.round(o.get(key).isNumber().doubleValue());
    }

    static void renderDecisionContextBrief(HTMLElement parent, JSONObject ctxObj, String kind) {
        if (ctxObj == null) return;
        JSONObject relObj = obj(ctxObj, "release");
        JSONObject progress = obj(ctxObj, "progress");
        String caseDetails = str(ctxObj, "case_details").trim();
        List<JSONValue> todos = values(ctxObj, "todos");
        List<JSONValue> prs = values(ctxObj, "pull_requests");
        List<JSONValue> protectedPaths = values(ctxObj, "protected_paths");
        String latestSummary = str(ctxObj, "latest_summary").trim();
        if (progress == null && relObj == null && caseDetails.isEmpty() && todos.isEmpty() && prs.isEmpty()
                && protectedPaths.isEmpty() && latestSummary.isEmpty()) {
            return;
        }

        HTMLElement brief = add(parent, "section", "");
        brief.className = "inbox-context-brief";
        HTMLElement hdr = add(brief, "div", "");
        hdr.className = "inbox-ctx-header";
        HTMLElement titleWrap = add(hdr, "span", "");
        titleWrap.className = "inbox-ctx-title";
        Icons.inline(titleWrap, Icons.COMPASS_DRAFTING);
        titleWrap.appendChild(DomGlobal.document.createTextNode(Labels.t("inbox.ctx.title", "승인 컨텍스트 브리핑")));

        if (progress != null) {
            String status = str(progress, "execution_state");
            if (status.isEmpty()) status = str(progress, "state");
            if (!status.isEmpty()) {
                add(brief, "div", Labels.t("cases.progress." + status, status));
                for (String key : new String[]{"reason", "owner", "next"}) {
                    String value = str(progress, key);
                    if (!value.isEmpty()) add(brief, "div", Labels.t("cases.progress." + key, key) + " · " + value);
                }
            }
        }
        if (!caseDetails.isEmpty() || !latestSummary.isEmpty() || !prs.isEmpty()) {
            HTMLDetailsElement preview = (HTMLDetailsElement) DomGlobal.document.createElement("details");
            preview.className = "inbox-inline-preview";
            add(preview, "summary", Labels.t("inbox.ctx.inlinePreview", "인라인 근거 미리보기 (PR · 요약 · 상세 원문)"));
            HTMLElement pBody = add(preview, "div", "");
            pBody.className = "inbox-inline-preview-body";
            if (!prs.isEmpty()) {
                HTMLElement prRow = add(pBody, "div", "");
                prRow.className = "inbox-inline-pr-list";
                for (JSONValue pv : prs) {
                    JSONObject pr = pv.isObject();
                    if (pr == null) continue;
                    String prLabel = str(pr, "repo") + "#" + str(pr, "number");
                    String prTitle = str(pr, "title");
                    HTMLElement prItem = add(prRow, "div", prTitle.isEmpty() ? prLabel : prLabel + " — " + prTitle);
                    prItem.className = "inbox-inline-pr-item";
                }
            }
            if (!latestSummary.isEmpty()) {
                HTMLElement sumBox = add(pBody, "div", "");
                sumBox.className = "inbox-inline-summary";
                renderMarkdown(sumBox, latestSummary);
            }
            if (!caseDetails.isEmpty()) {
                HTMLElement detBox = add(pBody, "div", "");
                detBox.className = "inbox-inline-details";
                String excerpt = caseDetails.length() > 1600 ? caseDetails.substring(0, 1600) + "\n…" : caseDetails;
                renderMarkdown(detBox, excerpt);
            }
            brief.appendChild(preview);
        }

        if (relObj != null) {
            String relId = str(relObj, "release_id").trim();
            final String relTargetRoute = relId.isEmpty() ? "/releases" : ("/releases/" + URL.encodePathSegment(relId));
            HTMLElement relLink = add(hdr, "md-text-button", Labels.t("inbox.ctx.viewReleases", "릴리즈 보드 보기"));
            relLink.className = "inbox-ctx-rel-link";
            Icons.slot(relLink, "icon", Icons.ROCKET_SOLID);
            relLink.addEventListener("click", evt -> Inbox.currentGateway.go(relTargetRoute));

            HTMLElement relBox = add(brief, "div", "");
            relBox.className = "inbox-ctx-release";
            String relVer = str(relObj, "version").trim();
            String relTitle = str(relObj, "title").trim();
            String candSha = str(relObj, "candidate_sha").trim();
            String rollbackRef = str(relObj, "rollback_ref").trim();

            HTMLElement relMeta = add(relBox, "div", "");
            relMeta.className = "inbox-ctx-release-meta";
            StringBuilder relLabel = new StringBuilder();
            if (!relVer.isEmpty()) relLabel.append(relVer);
            if (!relId.isEmpty() && !relId.equals(relVer)) {
                if (relLabel.length() > 0) relLabel.append(" · ");
                relLabel.append(relId);
            }
            if (!relTitle.isEmpty()) {
                if (relLabel.length() > 0) relLabel.append(" — ");
                relLabel.append(relTitle);
            }
            if (relLabel.length() > 0) {
                HTMLElement relStrong = add(relMeta, "strong", "");
                EntityLinks.appendTextWithLinks(relStrong, relLabel.toString());
            }
            if (!candSha.isEmpty()) {
                String shortSha = candSha.length() > 10 ? candSha.substring(0, 10) : candSha;
                HTMLElement shaPill = add(relMeta, "code", Labels.t("inbox.ctx.candidate", "후보 SHA") + ": " + shortSha);
                shaPill.className = "inbox-ctx-chip";
                shaPill.title = candSha;
            }
            String binding = str(relObj, "candidate_binding");
            if (!binding.isEmpty()) {
                add(relMeta, "code", Labels.t("inbox.ctx.binding", "후보 묶음 지문") + " · " + binding).className = "inbox-ctx-chip";
            }
            for (JSONValue value : values(relObj, "candidate_targets")) {
                JSONObject target = value.isObject();
                if (target != null) {
                    add(relMeta, "code", str(target, "repo") + " → " + str(target, "commit_sha")).className = "inbox-ctx-chip";
                }
            }
            if (!rollbackRef.isEmpty()) {
                HTMLElement rbPill = add(relMeta, "code", Labels.t("inbox.ctx.rollback", "Rollback 기준") + ": " + rollbackRef);
                rbPill.className = "inbox-ctx-chip";
            }

            List<JSONValue> stages = values(relObj, "stage_summaries");
            if (!stages.isEmpty()) {
                HTMLElement stageRow = add(relBox, "div", "");
                stageRow.className = "inbox-ctx-stages";
                add(stageRow, "span", Labels.t("inbox.ctx.stages", "스테이지 관문")).className = "inbox-ctx-label";
                for (JSONValue sv : stages) {
                    JSONObject st = sv.isObject();
                    if (st == null) continue;
                    String sid = str(st, "stage_id").trim();
                    int passed = jsonInt(st, "passed");
                    int total = jsonInt(st, "total");
                    HTMLElement chip = add(stageRow, "span", sid + " " + passed + "/" + total);
                    chip.className = (total > 0 && passed >= total) ? "inbox-ctx-stage-chip is-passed" : "inbox-ctx-stage-chip";
                }
            }

            List<JSONValue> incCases = values(relObj, "included_cases");
            if (!incCases.isEmpty()) {
                HTMLElement casesWrap = add(relBox, "div", "");
                casesWrap.className = "inbox-ctx-cases";
                add(casesWrap, "div", Labels.t("inbox.ctx.includedCases", "포함된 케이스") + " (" + incCases.size() + ")").className = "inbox-ctx-label";
                for (JSONValue cv : incCases) {
                    JSONObject inc = cv.isObject();
                    if (inc == null) continue;
                    String cid = str(inc, "case_id").trim();
                    String goal = str(inc, "goal").trim();
                    HTMLElement row = add(casesWrap, "div", "");
                    row.className = "inbox-ctx-case-row";
                    EntityLinks.link(row, cid, cid, "card-link-code", null);
                    if (!goal.isEmpty()) {
                        add(row, "span", goal).className = "inbox-ctx-case-goal";
                    }
                    List<JSONValue> incPrs = values(inc, "pull_requests");
                    for (JSONValue pv : incPrs) {
                        appendContextPrLink(row, pv.isObject());
                    }
                }
            }
        }

        if (!protectedPaths.isEmpty()) {
            HTMLElement pathWrap = add(brief, "div", "");
            pathWrap.className = "inbox-ctx-paths";
            add(pathWrap, "span", Labels.t("inbox.ctx.protectedPaths", "요청 보호 경로")).className = "inbox-ctx-label";
            for (JSONValue pv : protectedPaths) {
                if (pv.isString() == null) continue;
                String p = pv.isString().stringValue().trim();
                if (!p.isEmpty()) add(pathWrap, "code", p).className = "inbox-ctx-path-chip";
            }
        }

        if (!caseDetails.isEmpty()) {
            HTMLElement detWrap = add(brief, "div", "");
            detWrap.className = "inbox-ctx-details";
            add(detWrap, "div", Labels.t("inbox.ctx.background", "케이스 배경")).className = "inbox-ctx-label";
            HTMLElement mdBody = add(detWrap, "div", "");
            mdBody.className = "inbox-ctx-md";
            renderMarkdown(mdBody, caseDetails);
        }

        if (!todos.isEmpty()) {
            int doneCount = 0;
            for (JSONValue tv : todos) {
                JSONObject td = tv.isObject();
                if (td != null && "done".equals(str(td, "status"))) doneCount++;
            }
            HTMLElement todoWrap = add(brief, "div", "");
            todoWrap.className = "inbox-ctx-todos";
            add(todoWrap, "div", Labels.t("inbox.ctx.todos", "작업 진행 현황") + " (" + doneCount + "/" + todos.size() + ")").className = "inbox-ctx-label";
            HTMLElement ul = add(todoWrap, "ul", "");
            ul.className = "inbox-ctx-todo-list";
            for (JSONValue tv : todos) {
                JSONObject td = tv.isObject();
                if (td == null) continue;
                String st = str(td, "status");
                String mark = "done".equals(st) ? "✓ " : ("in_progress".equals(st) ? "▸ " : "○ ");
                HTMLElement li = add(ul, "li", mark + str(td, "title"));
                li.className = "inbox-ctx-todo-item is-" + (st.isEmpty() ? "pending" : st);
            }
        }

        if (!prs.isEmpty()) {
            HTMLElement prWrap = add(brief, "div", "");
            prWrap.className = "inbox-ctx-prs";
            add(prWrap, "span", Labels.t("inbox.ctx.prs", "연결 PR")).className = "inbox-ctx-label";
            for (JSONValue pv : prs) {
                appendContextPrLink(prWrap, pv.isObject());
            }
        }

        if (!latestSummary.isEmpty()) {
            HTMLElement latWrap = add(brief, "div", "");
            latWrap.className = "inbox-ctx-latest";
            add(latWrap, "div", Labels.t("inbox.ctx.latest", "최근 에이전트 작업 요약")).className = "inbox-ctx-label";
            add(latWrap, "p", latestSummary).className = "inbox-ctx-latest-text";
        }
    }

    private static void appendContextPrLink(HTMLElement parent, JSONObject pr) {
        if (pr == null) return;
        int num = jsonInt(pr, "number");
        String title = str(pr, "title").trim();
        String url = str(pr, "url").trim();
        String label = num > 0 ? ("PR #" + num + (title.isEmpty() ? "" : " " + title)) : title;
        if (label.isEmpty()) return;
        if (!url.isEmpty() && (url.startsWith("https://") || url.startsWith("http://"))) {
            HTMLElement a = add(parent, "a", "↗ " + label);
            a.className = "ext-link inbox-ctx-pr-link";
            a.setAttribute("href", url);
            a.setAttribute("target", "_blank");
            a.setAttribute("rel", "noopener noreferrer");
        } else {
            add(parent, "code", label).className = "inbox-ctx-chip";
        }
    }

}
