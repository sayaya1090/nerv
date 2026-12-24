package dev.sayaya.nerv.releases;

import com.google.gwt.http.client.URL;
import com.google.gwt.json.client.JSONObject;
import com.google.gwt.json.client.JSONValue;
import dev.sayaya.nerv.bridge.Host;
import dev.sayaya.nerv.components.Icons;
import dev.sayaya.nerv.components.Labels;
import elemental2.dom.Element;
import elemental2.dom.HTMLElement;

import java.util.ArrayList;
import java.util.HashMap;
import java.util.HashSet;
import java.util.List;
import java.util.Map;
import java.util.Set;

import static dev.sayaya.nerv.components.View.*;

/**
 * Release-First Value Stream Delivery Workbench (#delivery-value-stream):
 * Presents a unified left-to-right flow for the active release:
 *   [Issue Backlog] -> [Included Cases & PRs] -> [Stage & Gate Pipeline]
 */
final class ReleaseValueStream {
    private ReleaseValueStream() {}

    static void render(
            Element parent,
            Releases host,
            List<JSONObject> issues,
            List<JSONObject> cases,
            List<JSONObject> releases,
            Set<String> archivedIds
    ) {
        if (parent == null || releases == null || releases.isEmpty()) return;

        List<JSONObject> activeRels = new ArrayList<>();
        for (JSONObject row : releases) {
            JSONObject r = obj(row, "release");
            if (r == null) continue;
            String rid = str(r, "release_id").trim();
            if (rid.isEmpty() || (archivedIds != null && archivedIds.contains(rid))) continue;
            activeRels.add(row);
        }
        if (activeRels.isEmpty()) return;

        JSONObject focusedRow = activeRels.get(0);
        String wantedId = host.selectedGraphReleaseId == null ? "" : host.selectedGraphReleaseId.trim();
        if (!wantedId.isEmpty()) {
            for (JSONObject row : activeRels) {
                JSONObject r = obj(row, "release");
                if (r != null && wantedId.equals(str(r, "release_id").trim())) {
                    focusedRow = row;
                    break;
                }
            }
        }
        JSONObject rel = obj(focusedRow, "release");
        if (rel == null) return;
        String relId = str(rel, "release_id").trim();
        String relVer = str(rel, "version").trim();
        String relBranch = str(rel, "release_branch").trim();
        JSONObject dep = obj(rel, "deployment");
        String candSha = dep == null ? "" : str(dep, "candidate_sha").trim();
        String shortSha = candSha.length() > 8 ? candSha.substring(0, 8) : candSha;

        HTMLElement sec = add(parent, "section", "");
        sec.id = "delivery-value-stream";
        sec.className = "flow-panel delivery-value-stream";
        sec.setAttribute("data-vs-release", relId);

        HTMLElement head = add(sec, "header", "");
        head.className = "panel-head vs-head";
        HTMLElement titleWrap = add(head, "div", "");
        add(titleWrap, "p", "VALUE STREAM WORKBENCH").className = "eyebrow";
        String headingText = Labels.t("releases.vs.title", "딜리버리 워크벤치")
                + " · " + (relVer.isEmpty() ? relId : relVer)
                + (relBranch.isEmpty() ? "" : (" (" + relBranch + ")"));
        add(titleWrap, "h3", headingText);

        HTMLElement headMeta = add(head, "div", "");
        headMeta.className = "vs-head-meta";
        if (!shortSha.isEmpty()) {
            HTMLElement shaPill = add(headMeta, "code", "SHA " + shortSha);
            shaPill.className = "vs-sha-chip";
        }
        if (activeRels.size() > 1) {
            for (JSONObject row : activeRels) {
                JSONObject r = obj(row, "release");
                if (r == null) continue;
                String rid = str(r, "release_id").trim();
                String ver = str(r, "version").trim();
                HTMLElement chip = add(headMeta, "button", ver.isEmpty() ? rid : ver);
                chip.setAttribute("type", "button");
                chip.className = "vs-release-chip" + (rid.equals(relId) ? " is-active" : "");
                chip.setAttribute("data-vs-switch", rid);
                chip.addEventListener("click", evt -> host.selectGraphRelease(rid));
            }
        }
        actionWithIcon(headMeta, Labels.t("releases.vs.openCases", "케이스 보드"),
                () -> Host.go("/cases"), false, Icons.FOLDER_OPEN, false);

        // Build lookup maps
        Map<String, JSONObject> caseById = new HashMap<>();
        if (cases != null) {
            for (JSONObject c : cases) {
                String cid = str(c, "case_id").trim();
                if (!cid.isEmpty()) caseById.put(cid, c);
            }
        }
        Map<String, JSONObject> prByCase = new HashMap<>();
        JSONObject prRep = obj(focusedRow, "pr_report");
        for (JSONValue pv : values(prRep, "pull_requests")) {
            JSONObject po = pv == null ? null : pv.isObject();
            if (po == null) continue;
            String cid = str(po, "case_id").trim();
            if (!cid.isEmpty()) prByCase.put(cid, po);
        }

        Set<String> includedCaseSet = new HashSet<>();
        List<String> includedCaseList = new ArrayList<>();
        for (JSONValue cv : values(rel, "included_cases")) {
            if (cv != null && cv.isString() != null) {
                String cid = cv.isString().stringValue().trim();
                if (!cid.isEmpty() && includedCaseSet.add(cid)) includedCaseList.add(cid);
            }
        }
        if (cases != null) {
            for (JSONObject c : cases) {
                String cid = str(c, "case_id").trim();
                if (!cid.isEmpty() && relId.equals(str(c, "target_release_id").trim()) && includedCaseSet.add(cid)) {
                    includedCaseList.add(cid);
                }
            }
        }

        List<JSONObject> backlogIssues = new ArrayList<>();
        if (issues != null) {
            for (JSONObject iss : issues) {
                String st = str(iss, "state").trim().toLowerCase();
                if ("closed".equals(st) || "verified".equals(st) || "resolved".equals(st)) continue;
                backlogIssues.add(iss);
            }
        }
        List<JSONObject> milestones = new ArrayList<>();
        for (JSONValue mv : values(rel, "test_schedule")) {
            JSONObject mo = mv == null ? null : mv.isObject();
            if (mo != null) milestones.add(mo);
        }

        HTMLElement cols = add(sec, "div", "");
        cols.className = "vs-columns";

        // Column 1: Issue Backlog
        HTMLElement colBacklog = createColumn(cols, "vs-col-backlog",
                Labels.t("releases.vs.colBacklog", "이슈 백로그"), backlogIssues.size());
        if (backlogIssues.isEmpty()) {
            add(colBacklog, "p", Labels.t("releases.vs.emptyBacklog", "열린 백로그 이슈가 없습니다.")).className = "vs-empty";
        } else {
            int shown = 0;
            for (JSONObject iss : backlogIssues) {
                String issId = str(iss, "issue_id").trim();
                String issTitle = str(iss, "title").trim();
                String linkedCase = str(iss, "case_id").trim();
                HTMLElement item = add(colBacklog, "button", "");
                item.setAttribute("type", "button");
                item.className = "vs-item";
                add(item, "code", issId).className = "vs-item-id";
                add(item, "span", issTitle.isEmpty() ? issId : issTitle).className = "vs-item-title";
                final String dest = linkedCase.isEmpty() ? "/cases" : ("/cases/" + URL.encodePathSegment(linkedCase));
                item.addEventListener("click", evt -> Host.go(dest));
                if (++shown >= 6) break;
            }
        }

        // Column 2: Included Cases & PRs
        HTMLElement colCases = createColumn(cols, "vs-col-cases",
                Labels.t("releases.vs.colCases", "포함 케이스 & PR"), includedCaseList.size());
        if (includedCaseList.isEmpty()) {
            add(colCases, "p", Labels.t("releases.vs.emptyCases", "포함된 케이스가 없습니다.")).className = "vs-empty";
        } else {
            for (String cid : includedCaseList) {
                JSONObject cObj = caseById.get(cid);
                String goal = cObj == null ? "" : str(cObj, "goal").trim();
                String cState = cObj == null ? "" : str(cObj, "state").trim();
                JSONObject pr = prByCase.get(cid);

                HTMLElement item = add(colCases, "button", "");
                item.setAttribute("type", "button");
                item.className = "vs-item";
                item.setAttribute("data-vs-case", cid);
                HTMLElement top = add(item, "div", "");
                top.className = "vs-item-top";
                add(top, "code", cid).className = "vs-item-id";
                if (!cState.isEmpty()) {
                    HTMLElement stBadge = add(top, "span", cState);
                    stBadge.className = "badge " + ("verified".equals(cState) || "closed".equals(cState) ? "done" : "neutral");
                }
                if (pr != null) {
                    int prNum = (int) num(pr, "number");
                    boolean merged = bool(pr, "merged");
                    HTMLElement prBadge = add(top, "span", (prNum > 0 ? "PR #" + prNum : "PR") + (merged ? " ✓" : ""));
                    prBadge.className = "badge " + (merged ? "done" : "active");
                }
                if (!goal.isEmpty()) {
                    add(item, "span", goal).className = "vs-item-title";
                }
                final String destCase = "/cases/" + URL.encodePathSegment(cid);
                item.addEventListener("click", evt -> Host.go(destCase));
            }
        }

        // Column 3: Stage & Gate Pipeline
        HTMLElement colGates = createColumn(cols, "vs-col-gates",
                Labels.t("releases.vs.colGates", "스테이지 · 관문 파이프라인"), milestones.size());
        if (milestones.isEmpty()) {
            add(colGates, "p", Labels.t("releases.vs.emptyGates", "등록된 관문이 없습니다.")).className = "vs-empty";
        } else {
            for (JSONObject m : milestones) {
                String msId = str(m, "milestone_id").trim();
                String msTitle = str(m, "title").trim();
                String msStage = str(m, "stage_id").trim();
                String msStatus = str(m, "status").trim();
                String vcId = str(m, "verification_case_id").trim();
                String tone = "passed".equals(msStatus) || "waived".equals(msStatus) ? "done"
                        : ("failed".equals(msStatus) ? "error"
                        : ("running".equals(msStatus) ? "active" : "neutral"));

                HTMLElement item = add(colGates, "div", "");
                item.className = "vs-item is-gate";
                item.setAttribute("data-vs-milestone", msId);
                HTMLElement top = add(item, "div", "");
                top.className = "vs-item-top";
                if (!msStage.isEmpty()) add(top, "code", msStage).className = "vs-item-id";
                HTMLElement stBadge = add(top, "span", msStatus.isEmpty() ? "pending" : msStatus);
                stBadge.className = "badge " + tone;
                add(item, "span", msTitle.isEmpty() ? msId : msTitle).className = "vs-item-title";
                if (!vcId.isEmpty()) {
                    HTMLElement vcBtn = add(item, "button", Labels.t("releases.ms.verifyCaseLink", "검증 케이스") + " " + vcId);
                    vcBtn.setAttribute("type", "button");
                    vcBtn.className = "ms-stage-chip is-link";
                    final String vcDest = "/cases/" + URL.encodePathSegment(vcId);
                    vcBtn.addEventListener("click", evt -> {
                        evt.stopPropagation();
                        Host.go(vcDest);
                    });
                }
            }
        }
    }

    private static HTMLElement createColumn(HTMLElement parent, String colClass, String title, int count) {
        HTMLElement col = add(parent, "div", "");
        col.className = "vs-column " + colClass;
        HTMLElement head = add(col, "div", "");
        head.className = "vs-col-head";
        add(head, "strong", title);
        add(head, "span", String.valueOf(count)).className = "badge neutral";
        return col;
    }
}
