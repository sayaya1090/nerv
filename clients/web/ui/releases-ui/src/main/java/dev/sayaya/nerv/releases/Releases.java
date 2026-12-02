package dev.sayaya.nerv.releases;

import dev.sayaya.nerv.components.Icons;
import dev.sayaya.nerv.components.Labels;

import com.google.gwt.core.client.EntryPoint;
import com.google.gwt.http.client.URL;
import com.google.gwt.json.client.JSONObject;
import com.google.gwt.json.client.JSONValue;
import dev.sayaya.nerv.bridge.Host;
import dev.sayaya.nerv.components.FlowGraph;
import com.google.gwt.json.client.JSONString;
import elemental2.dom.DomGlobal;
import elemental2.dom.HTMLDetailsElement;
import elemental2.dom.HTMLElement;

import java.util.ArrayList;
import java.util.LinkedHashMap;
import java.util.List;
import java.util.Map;

import static dev.sayaya.nerv.components.View.*;

public class Releases implements EntryPoint {
    private boolean planOpen = false;

    public void onModuleLoad() { Host.register("releases", this::render); }

    private void render(String source, String detail) {
        JSONObject payload = parse(source);
        List<JSONObject> releases = objects(payload, "releases");
        List<JSONObject> issues = objects(payload, "issues");
        List<JSONObject> feedbacks = objects(payload, "feedbacks");
        List<JSONObject> cases = objects(payload, "cases");
        List<JSONObject> connectorCI = objects(payload, "connector_ci");
        boolean hasConnectorCI = bool(payload, "has_connector_ci");

        if (Host.canManage()) {
            panel("plan", () -> renderPlanReleasePanel(payload, cases, issues), cases, issues, payload.get("connectors"), payload.get("release_planners"));
        }

        if (!connectorCI.isEmpty()) {
            panel("ci", () -> renderConnectorWorkflowsPanel(connectorCI, false), connectorCI);
        } else if (hasConnectorCI) {
            panel("ci", () -> {
                HTMLElement asyncSection = renderConnectorWorkflowsPanel(new ArrayList<>(), true);
                Host.loadConnectorCI(json -> {
                    if (!asyncSection.isConnected) return;
                    JSONObject ciPayload = parse(json);
                    List<JSONObject> loaded = objects(ciPayload, "connector_ci");
                    populateConnectorWorkflowsBody(asyncSection, loaded, false);
                });
            });
        }

        if (releases.isEmpty() && issues.isEmpty() && feedbacks.isEmpty()) {
            if (connectorCI.isEmpty() && !hasConnectorCI) {
                panel("empty", () -> empty(detail.isEmpty() ? Labels.t("releases.s001", "등록된 릴리즈가 없습니다.") : Labels.t("releases.s002", "이 보안 구역에서 해당 항목을 찾을 수 없습니다.")));
            }
            return;
        }

        panel("trace", () -> renderTraceabilityGraph(feedbacks, issues, cases, releases), feedbacks, issues, cases, releases);
        panel("milestones", () -> renderMilestoneKanban(releases, cases), releases, cases);
        if (!releases.isEmpty()) {
            panel("releases", () -> renderReleaseKanban(releases, cases, Host.canManage()), releases, cases);
        }
    }

    private void renderPlanReleasePanel(JSONObject payload, List<JSONObject> cases, List<JSONObject> issues) {
        String defaultCI = "";
        String defaultGitOps = "";
        String defaultCanary = "";
        for (JSONValue cv : values(payload, "connectors")) {
            JSONObject co = cv.isObject();
            if (co == null) continue;
            String prov = str(co, "provider");
            String name = str(co, "name");
            if (defaultCI.isEmpty() && ("github".equals(prov) || "gitlab".equals(prov))) defaultCI = name;
            else if (defaultGitOps.isEmpty() && "argocd".equals(prov)) defaultGitOps = name;
            else if (defaultCanary.isEmpty() && "prometheus".equals(prov)) defaultCanary = name;
        }
        String firstCaseId = cases.isEmpty() ? "" : str(cases.get(0), "case_id");
        String firstIssueId = issues.isEmpty() ? "" : str(issues.get(0), "issue_id");

        HTMLDetailsElement panel = (HTMLDetailsElement) DomGlobal.document.createElement("details");
        panel.className = "flow-panel form-panel new-release-panel";
        if (planOpen) panel.open = true;
        panel.addEventListener("toggle", evt -> planOpen = panel.open);

        HTMLElement sum = add(panel, "summary", "");
        sum.className = "form-summary";
        Icons.inline(sum, Icons.PLUS);
        add(sum, "span", Labels.t("releases.s057", "새 릴리즈 계획 수립"));

        HTMLElement grid = add(panel, "div", "");
        grid.className = "form-grid";

        HTMLElement idInput = relTextField(grid, "new-rel-id", Labels.t("releases.s058", "릴리즈 ID"), "REL-2026.12.15", Icons.ROCKET_SOLID);
        HTMLElement verInput = relTextField(grid, "new-rel-version", Labels.t("releases.s059", "버전 (SemVer)"), "v1.9.0", Icons.CODE_BRANCH);
        HTMLElement titleInput = relTextField(grid, "new-rel-title", Labels.t("releases.s060", "릴리즈 제목"), "정기 기능 출시 트레인", Icons.COMPASS_DRAFTING);
        titleInput.classList.add("form-span-full");
        HTMLElement dateInput = relTextField(grid, "new-rel-date", Labels.t("releases.s061", "출시 목표일 (YYYY-MM-DD)"), "2026-12-15", Icons.CLOCK);
        HTMLElement shaInput = relTextField(grid, "new-rel-sha", Labels.t("releases.s062", "배포 후보 커밋 SHA"), "a1b2c3d4e5f60718293a4b5c6d7e8f9012345678", Icons.SHIELD_CHECK);
        HTMLElement ciInput = relTextField(grid, "new-rel-connector", Labels.t("releases.s063", "CI 커넥터 이름 (선택)"), defaultCI.isEmpty() ? "github" : defaultCI, Icons.EXTERNAL_LINK);
        if (!defaultCI.isEmpty()) setFieldValue(ciInput, defaultCI);
        HTMLElement wfInput = relTextField(grid, "new-rel-workflows", Labels.t("releases.s064", "필수 CI 워크플로 (쉼표 구분)"), "ci.yml", Icons.GEARS);
        HTMLElement appInput = relTextField(grid, "new-rel-gitops-app", Labels.t("releases.s065", "Argo CD 앱 이름 (선택)"), "orders-service-prod", Icons.ARROWS_ROTATE);
        HTMLElement rbInput = relTextField(grid, "new-rel-rollback", Labels.t("releases.s066", "롤백 기준 태그/커밋"), "HEAD~1", Icons.ROTATE_LEFT);
        setFieldValue(rbInput, "HEAD~1");
        HTMLElement casesInput = relTextField(grid, "new-rel-cases", Labels.t("releases.s067", "포함 케이스 ID (쉼표 구분)"), firstCaseId.isEmpty() ? "CASE-18" : firstCaseId, Icons.FOLDER_OPEN);
        if (!firstCaseId.isEmpty()) setFieldValue(casesInput, firstCaseId);
        HTMLElement issuesInput = relTextField(grid, "new-rel-issues", Labels.t("releases.s068", "포함 이슈 ID (쉼표 구분)"), firstIssueId, Icons.FILE_LINES);
        if (!firstIssueId.isEmpty()) setFieldValue(issuesInput, firstIssueId);
        HTMLElement depCaseInput = relTextField(grid, "new-rel-deploy-case", Labels.t("releases.s069", "배포 주관 케이스 ID"), firstCaseId.isEmpty() ? "CASE-18" : firstCaseId, Icons.LOCK);
        if (!firstCaseId.isEmpty()) setFieldValue(depCaseInput, firstCaseId);

        ReleaseProposal proposal = new ReleaseProposal(panel, obj(payload, "release_planners"), titleInput, verInput, dateInput);
        final String autoGitOps = defaultGitOps;
        final String autoCanary = defaultCanary;
        HTMLElement actions = add(panel, "div", "");
        actions.className = "form-actions";
        actionWithIcon(actions, Labels.t("releases.s070", "릴리즈 계획 등록"), () -> {
            String rid = fieldValue(idInput).trim();
            String ver = fieldValue(verInput).trim();
            String ttl = fieldValue(titleInput).trim();
            if (rid.isEmpty()) { idInput.focus(); return; }
            if (ver.isEmpty()) { verInput.focus(); return; }
            if (ttl.isEmpty()) { titleInput.focus(); return; }
            JSONObject body = new JSONObject();
            body.put("release_id", new JSONString(rid));
            body.put("version", new JSONString(ver));
            body.put("title", new JSONString(ttl));
            body.put("release_date", new JSONString(fieldValue(dateInput).trim()));
            body.put("candidate_sha", new JSONString(fieldValue(shaInput).trim()));
            body.put("connector", new JSONString(fieldValue(ciInput).trim()));
            body.put("workflows_csv", new JSONString(fieldValue(wfInput).trim()));
            if (!autoGitOps.isEmpty() && !fieldValue(appInput).trim().isEmpty()) {
                body.put("gitops_connector", new JSONString(autoGitOps));
            }
            body.put("gitops_app", new JSONString(fieldValue(appInput).trim()));
            if (!autoCanary.isEmpty()) {
                body.put("canary_connector", new JSONString(autoCanary));
            }
            body.put("rollback_ref", new JSONString(fieldValue(rbInput).trim()));
            body.put("cases_csv", new JSONString(fieldValue(casesInput).trim()));
            body.put("issues_csv", new JSONString(fieldValue(issuesInput).trim()));
            body.put("deploy_case_id", new JSONString(fieldValue(depCaseInput).trim()));
            proposal.addTo(body);
            planOpen = false;
            Host.planRelease(body.toString());
        }, true, Icons.PLUS, false).id = "submit-new-release";

        root().appendChild(panel);
    }

    private static HTMLElement relTextField(HTMLElement parent, String id, String label, String placeholder, Icons.Icon icon) {
        HTMLElement tf = (HTMLElement) DomGlobal.document.createElement("md-outlined-text-field");
        if (id != null && !id.isEmpty()) tf.id = id;
        tf.setAttribute("label", label);
        tf.setAttribute("aria-label", label);
        tf.setAttribute("placeholder", placeholder == null ? "" : placeholder);
        if (icon != null) Icons.slot(tf, "leading-icon", icon);
        parent.appendChild(tf);
        return tf;
    }

    private static boolean isVisibleGraphIssue(JSONObject iss) {
        if (iss == null) return false;
        String s = str(iss, "status").trim().toLowerCase();
        if ("wontfix".equals(s) || "closed".equals(s) || "dismissed".equals(s) || "removed".equals(s)) {
            return false;
        }
        // Keep issues waiting for a case (open/triaged) or linked to a case/release.
        return "open".equals(s) || "triaged".equals(s) || "in_case".equals(s)
                || "verified".equals(s) || "scheduled".equals(s) || "released".equals(s)
                || !str(iss, "active_case_id").trim().isEmpty();
    }

    private void renderTraceabilityGraph(
            List<JSONObject> feedbacks,
            List<JSONObject> issues,
            List<JSONObject> cases,
            List<JSONObject> releases
    ) {
        List<FlowGraph.Node> nodes = new ArrayList<>();
        List<FlowGraph.Edge> edges = new ArrayList<>();
        Map<String, JSONObject> caseById = new LinkedHashMap<>();
        for (JSONObject c : cases) caseById.put(str(c, "case_id"), c);

        Map<String, Boolean> placedCases = new LinkedHashMap<>();
        Map<String, Boolean> knownNodes = new LinkedHashMap<>();
        Map<String, Boolean> hiddenIssues = new LinkedHashMap<>();
        Map<String, Boolean> hiddenFeedbacks = new LinkedHashMap<>();
        Map<String, Boolean> visibleFeedbacks = new LinkedHashMap<>();
        for (JSONObject iss : issues) {
            String iid = str(iss, "issue_id");
            boolean visible = isVisibleGraphIssue(iss);
            if (!visible) {
                hiddenIssues.put(iid, true);
            }
            for (JSONValue fref : values(iss, "feedback_ids")) {
                if (fref.isString() == null) continue;
                String fidRaw = fref.isString().stringValue().trim();
                if (fidRaw.isEmpty()) continue;
                if (visible) visibleFeedbacks.put(fidRaw, true);
                else hiddenFeedbacks.put(fidRaw, true);
            }
        }

        for (JSONObject fb : feedbacks) {
            String rawFid = str(fb, "feedback_id");
            String linkedIss = str(fb, "linked_issue_id");
            if (!linkedIss.isEmpty() && hiddenIssues.containsKey(linkedIss)) continue;
            if (hiddenFeedbacks.containsKey(rawFid) && !visibleFeedbacks.containsKey(rawFid)) continue;
            String fid = "fb:" + rawFid;
            boolean tainted = bool(fb, "tainted");
            nodes.add(new FlowGraph.Node(
                    fid,
                    rawFid,
                    str(fb, "summary"),
                    str(fb, "channel"),
                    tainted ? Labels.t("releases.s003", "오염 격리") : Labels.t("releases.s004", "내부 신호"),
                    tainted ? "warn" : "neutral",
                    0,
                    null
            ));
            knownNodes.put(fid, true);
            if (!linkedIss.isEmpty()) {
                edges.add(new FlowGraph.Edge(fid, "iss:" + linkedIss, tainted ? "dashed" : "normal", ""));
            }
        }

        for (JSONObject iss : issues) {
            String iid = str(iss, "issue_id");
            if (hiddenIssues.containsKey(iid)) continue;
            String nid = "iss:" + iid;
            boolean tainted = bool(iss, "tainted");
            String status = str(iss, "status");
            String extRef = str(iss, "external_ref");
            List<JSONValue> extPrs = values(iss, "external_pr_refs");
            String extUrl = "";
            List<String> extRefs = new ArrayList<>();
            if (!extRef.isEmpty()) extRefs.add(extRef);
            for (JSONValue lv : values(iss, "external_links")) {
                JSONObject lo = lv == null ? null : lv.isObject();
                if (lo == null) continue;
                String r = str(lo, "ref").trim();
                String u = str(lo, "url").trim();
                if (!r.isEmpty() && !extRefs.contains(r)) extRefs.add(r);
                if (extUrl.isEmpty() && (u.startsWith("https://") || u.startsWith("http://"))) {
                    extUrl = u;
                }
            }
            if (!extPrs.isEmpty() && extPrs.get(0).isString() != null) {
                String firstPr = extPrs.get(0).isString().stringValue().trim();
                if (!firstPr.isEmpty() && !extRefs.contains(firstPr)) {
                    extRefs.add(firstPr);
                }
            }
            String extMeta = extRefs.isEmpty() ? "" : (" | " + String.join(", ", extRefs));
            final String issueExtUrl = extUrl;
            Runnable openIssueExt = issueExtUrl.isEmpty() ? null : () -> DomGlobal.window.open(issueExtUrl, "_blank", "noopener,noreferrer");
            String badgeText = (tainted ? Labels.t("releases.s006", "오염 주의") : issueStatusLabel(status)) + (openIssueExt == null ? "" : " ↗");
            String tone = tainted ? "error" : (("verified".equals(status) || "released".equals(status)) ? "done" : "active");
            nodes.add(new FlowGraph.Node(
                    nid,
                    iid + " / " + str(iss, "severity"),
                    str(iss, "title"),
                    Labels.t("releases.s005", "상태: ") + status + extMeta,
                    badgeText,
                    tone,
                    1,
                    openIssueExt
            ));
            knownNodes.put(nid, true);

            for (JSONValue fref : values(iss, "feedback_ids")) {
                if (fref.isString() != null) {
                    edges.add(new FlowGraph.Edge("fb:" + fref.isString().stringValue(), nid, tainted ? "dashed" : "normal", ""));
                }
            }
            String activeCase = str(iss, "active_case_id");
            String targetRel = str(iss, "target_release_id");
            if (!activeCase.isEmpty()) {
                ensureCaseNode(activeCase, caseById, placedCases, knownNodes, nodes);
                edges.add(new FlowGraph.Edge(nid, "case:" + activeCase, "active", ""));
                if (!targetRel.isEmpty()) {
                    edges.add(new FlowGraph.Edge("case:" + activeCase, "rel:" + targetRel, "active", ""));
                }
            } else if (!targetRel.isEmpty()) {
                edges.add(new FlowGraph.Edge(nid, "rel:" + targetRel, "normal", ""));
            }
        }

        for (JSONObject row : releases) {
            JSONObject r = obj(row, "release");
            JSONObject ready = obj(row, "readiness");
            if (r == null) continue;
            String rid = str(r, "release_id");
            String nid = "rel:" + rid;
            boolean isReady = bool(ready, "ready");
            String rState = str(r, "state");
            String tone = "released".equals(rState) ? "done" : (isReady ? "active" : "warn");
            nodes.add(new FlowGraph.Node(
                    nid,
                    rid + " / " + str(r, "version"),
                    str(r, "title"),
                    Labels.t("releases.s007", "관문 ") + str(ready, "milestones_passed") + "/" + str(ready, "milestones_total") + " | " + str(r, "release_date"),
                    "released".equals(rState) ? Labels.t("releases.s008", "배포됨") : (isReady ? Labels.t("releases.s009", "준비 완료") : Labels.t("releases.s010", "관문 대기")),
                    tone,
                    3,
                    null
            ));
            knownNodes.put(nid, true);

            for (JSONValue cref : values(r, "included_cases")) {
                if (cref.isString() == null) continue;
                String cid = cref.isString().stringValue();
                ensureCaseNode(cid, caseById, placedCases, knownNodes, nodes);
                edges.add(new FlowGraph.Edge("case:" + cid, nid, "active", ""));
            }
            for (JSONValue iref : values(r, "included_issues")) {
                if (iref.isString() == null) continue;
                String iid = iref.isString().stringValue();
                if (knownNodes.containsKey("iss:" + iid)) {
                    edges.add(new FlowGraph.Edge("iss:" + iid, nid, "normal", ""));
                }
            }
        }

        if (!nodes.isEmpty()) {
            FlowGraph.render(
                    root(),
                    "DELIVERY TRACEABILITY GRAPH",
                    Labels.t("releases.s011", "피드백 → 이슈 → 케이스 → 릴리즈 연결 흐름 그래프"),
                    Labels.t("releases.s012", "이슈/케이스 노드를 클릭하면 외부 링크 또는 상세 화면으로 이동합니다"),
                    "trace-graph",
                    new String[]{Labels.t("releases.s013", "1. 피드백 수렴"), Labels.t("releases.s014", "2. 이슈 추적"), Labels.t("releases.s015", "3. 해결 케이스"), Labels.t("releases.s016", "4. 릴리즈 트레인")},
                    nodes,
                    edges
            );
        }
    }

    private void ensureCaseNode(
            String cid,
            Map<String, JSONObject> caseById,
            Map<String, Boolean> placed,
            Map<String, Boolean> known,
            List<FlowGraph.Node> nodes
    ) {
        if (Boolean.TRUE.equals(placed.get(cid))) return;
        placed.put(cid, true);
        String nid = "case:" + cid;
        known.put(nid, true);
        JSONObject c = caseById.get(cid);
        String goal = c == null ? Labels.t("releases.s017", "연결된 해결 케이스") : str(c, "goal");
        String st = c == null ? "in_case" : str(c, "state");
        String meta = c == null ? "" : (Labels.t("releases.s007", "관문 ") + str(c, "gates_passed") + "/" + str(c, "gates_total"));
        String tone = ("verified".equals(st) || "closed".equals(st)) ? "done"
                : (("at_risk".equals(st) || "blocked_on_decision".equals(st)) ? "error" : "active");
        nodes.add(new FlowGraph.Node(
                nid,
                cid,
                goal,
                meta,
                st,
                tone,
                2,
                () -> Host.go("/cases/" + URL.encodePathSegment(cid))
        ));
    }

    private void renderMilestoneKanban(List<JSONObject> releases, List<JSONObject> cases) {
        List<JSONObject> allMilestones = new ArrayList<>();
        List<String> owners = new ArrayList<>();
        List<String> relIds = new ArrayList<>();
        List<Boolean> finalizedFlags = new ArrayList<>();
        List<String> waiveDecIds = new ArrayList<>();
        List<String> defaultCaseIds = new ArrayList<>();
        String fallbackCase = cases.isEmpty() ? "" : str(cases.get(0), "case_id");
        for (JSONObject row : releases) {
            JSONObject r = obj(row, "release");
            if (r == null) continue;
            String rid = str(r, "release_id");
            String rState = str(r, "state");
            boolean fin = "released".equals(rState) || "rolled_back".equals(rState);
            JSONObject dep = obj(r, "deployment");
            String depCase = dep == null ? "" : str(dep, "deploy_case_id");
            if (depCase.isEmpty()) {
                List<JSONValue> inc = values(r, "included_cases");
                if (!inc.isEmpty() && inc.get(0).isString() != null) depCase = inc.get(0).isString().stringValue();
            }
            if (depCase.isEmpty()) depCase = fallbackCase;
            JSONObject waives = obj(row, "approved_waive_decisions");
            String relLabel = rid + " (" + str(r, "version") + ")";
            for (JSONValue mv : values(r, "test_schedule")) {
                if (mv.isObject() != null) {
                    JSONObject mObj = mv.isObject();
                    allMilestones.add(mObj);
                    owners.add(relLabel);
                    relIds.add(rid);
                    finalizedFlags.add(fin);
                    waiveDecIds.add(str(waives, str(mObj, "milestone_id")));
                    defaultCaseIds.add(depCase);
                }
            }
        }
        if (allMilestones.isEmpty()) return;

        HTMLElement lanes = kanbanBoard(
                root(),
                "TEST MILESTONE KANBAN",
                Labels.t("releases.s018", "테스트 마일스톤 검증 관문 칸반"),
                Labels.t("releases.s019", "총 ") + allMilestones.size() + Labels.t("releases.s020", "개 관문"),
                "milestone-board"
        );
        HTMLElement lanePending = kanbanLaneWithIcon(lanes, Labels.t("releases.s021", "대기 (Pending)"), "neutral", Icons.CLOCK);
        HTMLElement laneRunning = kanbanLaneWithIcon(lanes, Labels.t("releases.s022", "검증 진행 (Running)"), "active", Icons.GEARS);
        HTMLElement lanePassed = kanbanLaneWithIcon(lanes, Labels.t("releases.s023", "통과 및 면제"), "done", Icons.CIRCLE_CHECK_SOLID);
        HTMLElement laneFailed = kanbanLaneWithIcon(lanes, Labels.t("releases.s024", "실패 및 차단"), "error", Icons.BAN);

        boolean canManage = Host.canManage();
        for (int i = 0; i < allMilestones.size(); i++) {
            JSONObject m = allMilestones.get(i);
            String relId = relIds.get(i);
            String msId = str(m, "milestone_id");
            boolean relFin = finalizedFlags.get(i);
            String approvedWaiveId = waiveDecIds.get(i);
            String defCase = defaultCaseIds.get(i);
            String status = str(m, "status");
            HTMLElement target;
            String tone;
            String badge;
            switch (status) {
                case "running":
                    target = laneRunning; tone = "active"; badge = Labels.t("releases.s025", "진행 중"); break;
                case "passed":
                    target = lanePassed; tone = "done"; badge = Labels.t("releases.s026", "통과"); break;
                case "waived":
                    target = lanePassed; tone = "warn"; badge = Labels.t("releases.s027", "승인 면제"); break;
                case "failed":
                    target = laneFailed; tone = "error"; badge = Labels.t("releases.s028", "실패"); break;
                default:
                    target = lanePending; tone = "neutral"; badge = Labels.t("releases.s029", "대기"); break;
            }
            HTMLElement card = subCardIn(target, owners.get(i) + " / " + msId,
                    str(m, "title"), badge, tone);
            card.setAttribute("data-milestone-key", relId + ":" + msId);
            field(card, Labels.t("releases.s030", "담당 에이전트"), str(m, "owner_seat"));
            field(card, Labels.t("releases.s031", "목표 일정"), str(m, "planned_date"));
            field(card, Labels.t("releases.s032", "증적 산출물"), str(m, "artifact_uri"));
            if (canManage && !relFin) {
                HTMLElement foot = add(card, "footer", "");
                if (!"passed".equals(status)) {
                    HTMLElement passBtn = textActionWithIcon(foot, Labels.t("releases.s071", "통과 처리"),
                            () -> Host.updateReleaseMilestone(relId, msId, "passed", "", ""), Icons.CIRCLE_CHECK_SOLID);
                    passBtn.classList.add("ms-pass-btn");
                }
                if (!"running".equals(status) && !"passed".equals(status) && !"waived".equals(status)) {
                    textActionWithIcon(foot, Labels.t("releases.s072", "진행 기록"),
                            () -> Host.updateReleaseMilestone(relId, msId, "running", "", ""), Icons.GEARS);
                }
                if (!"failed".equals(status) && !"passed".equals(status) && !"waived".equals(status)) {
                    textActionWithIcon(foot, Labels.t("releases.s073", "실패 기록"),
                            () -> Host.updateReleaseMilestone(relId, msId, "failed", "", ""), Icons.BAN);
                }
                if (!approvedWaiveId.isEmpty() && !"waived".equals(status) && !"passed".equals(status)) {
                    textActionWithIcon(foot, Labels.t("releases.s074", "승인 면제 적용"),
                            () -> Host.updateReleaseMilestone(relId, msId, "waived", "", approvedWaiveId), Icons.SHIELD_CHECK);
                }
                if (!"passed".equals(status) && !"waived".equals(status) && approvedWaiveId.isEmpty()) {
                    HTMLElement wBox = add(card, "details", "");
                    wBox.className = "inquiry-box waive-request-box";
                    HTMLElement wSum = add(wBox, "summary", "");
                    wSum.className = "form-summary";
                    Icons.inline(wSum, Icons.SHIELD_CHECK);
                    add(wSum, "span", Labels.t("releases.s075", "면제 승인 요청"));
                    HTMLElement wGrid = add(wBox, "div", "");
                    wGrid.className = "form-grid";
                    HTMLElement wCase = relTextField(wGrid, "", Labels.t("releases.s069", "배포 주관 케이스 ID"), defCase.isEmpty() ? "CASE-18" : defCase, Icons.FOLDER_OPEN);
                    if (!defCase.isEmpty()) setFieldValue(wCase, defCase);
                    HTMLElement wReason = relTextField(wGrid, "", Labels.t("releases.s076", "면제 사유"), "긴급 보안 핫픽스 우선 배포", Icons.FILE_LINES);
                    HTMLElement wAct = add(wBox, "div", "");
                    wAct.className = "form-actions";
                    actionWithIcon(wAct, Labels.t("releases.s077", "면제 결정 상정"), () -> {
                        String cid = fieldValue(wCase).trim();
                        String rsn = fieldValue(wReason).trim();
                        if (cid.isEmpty()) { wCase.focus(); return; }
                        if (rsn.isEmpty()) { wReason.focus(); return; }
                        Host.requestMilestoneWaive(relId, msId, cid, rsn);
                    }, false, Icons.SHIELD_CHECK, false);
                }
            }
        }
        finishKanban(lanes);
    }

    private void renderReleaseKanban(List<JSONObject> releases, List<JSONObject> cases, boolean canManage) {
        HTMLElement lanes = kanbanBoard(
                root(),
                "RELEASE TRAIN KANBAN",
                Labels.t("releases.s033", "릴리즈 트레인 단계별 칸반"),
                Labels.t("releases.s019", "총 ") + releases.size() + Labels.t("releases.s034", "건"),
                "release-board"
        );
        HTMLElement lanePlan = kanbanLaneWithIcon(lanes, Labels.t("releases.s035", "계획 및 코드 프리즈"), "neutral", Icons.COMPASS_DRAFTING);
        HTMLElement laneTest = kanbanLaneWithIcon(lanes, Labels.t("releases.s036", "통합 검증 중"), "warn", Icons.SHIELD_CHECK);
        HTMLElement laneReady = kanbanLaneWithIcon(lanes, Labels.t("releases.s037", "배포 준비 완료"), "active", Icons.BOLT);
        HTMLElement laneShipped = kanbanLaneWithIcon(lanes, Labels.t("releases.s038", "배포 완료 및 롤백"), "done", Icons.ROCKET_SOLID);

        for (JSONObject row : releases) {
            JSONObject r = obj(row, "release");
            JSONObject ready = obj(row, "readiness");
            if (r == null) continue;
            String state = str(r, "state");
            boolean isReady = bool(ready, "ready");

            HTMLElement target;
            if ("testing".equals(state)) target = laneTest;
            else if ("ready_for_deploy".equals(state)) target = laneReady;
            else if ("released".equals(state) || "rolled_back".equals(state)) target = laneShipped;
            else target = lanePlan;

            String tone = "rolled_back".equals(state) ? "error"
                    : ("released".equals(state) ? "done" : (isReady ? "active" : "warn"));
            String relId = str(r, "release_id");
            String relLabel = relId + " (" + str(r, "version") + ")";
            HTMLElement c = cardIn(target, relId + " / " + str(r, "version"),
                    str(r, "title"), releaseStateLabel(state), tone);
            if (!str(r, "target_repo_id").isEmpty()) {
                field(c, Labels.t("releases.target", "대상 시스템"), str(r, "target_repo_id"));
            }
            externalLinks(c, values(row, "external_links"));
            renderCIReport(c, obj(row, "ci_report"));
            renderGitOpsReport(c, obj(row, "gitops_report"));
            renderCanaryReport(c, obj(row, "canary_report"));
            renderPublishedDocs(c, values(row, "published_docs"));
            field(c, Labels.t("releases.s039", "배포 준비"), isReady ? Labels.t("releases.s009", "준비 완료") : Labels.t("releases.s029", "대기"));
            field(c, Labels.t("releases.s040", "검증 관문"), str(ready, "milestones_passed") + " / " + str(ready, "milestones_total"));
            progress(c, num(ready, "milestones_passed"), num(ready, "milestones_total"));
            field(c, Labels.t("releases.s041", "릴리즈 일정"), str(r, "release_date"));
            for (JSONValue item : values(ready, "blockers")) {
                if (item.isString() != null) add(c, "blockquote", item.isString().stringValue());
            }
            if (canManage) {
                boolean isFinalized = "released".equals(state) || "rolled_back".equals(state);
                if (!isReady && !isFinalized) {
                    JSONObject dep = obj(r, "deployment");
                    String defCase = dep == null ? "" : str(dep, "deploy_case_id");
                    if (defCase.isEmpty()) {
                        List<JSONValue> inc = values(r, "included_cases");
                        if (!inc.isEmpty() && inc.get(0).isString() != null) defCase = inc.get(0).isString().stringValue();
                    }
                    if (defCase.isEmpty() && !cases.isEmpty()) defCase = str(cases.get(0), "case_id");
                    String defSha = dep == null ? "" : str(dep, "candidate_sha");

                    HTMLElement dBox = add(c, "details", "");
                    dBox.className = "inquiry-box deploy-request-box";
                    HTMLElement dSum = add(dBox, "summary", "");
                    dSum.className = "form-summary";
                    Icons.inline(dSum, Icons.ROCKET_SOLID);
                    add(dSum, "span", Labels.t("releases.s078", "운영 배포 승인 요청"));

                    HTMLElement dGrid = add(dBox, "div", "");
                    dGrid.className = "form-grid";
                    HTMLElement dCase = relTextField(dGrid, "", Labels.t("releases.s069", "배포 주관 케이스 ID"), defCase.isEmpty() ? "CASE-18" : defCase, Icons.FOLDER_OPEN);
                    dCase.classList.add("req-deploy-case");
                    if (!defCase.isEmpty()) setFieldValue(dCase, defCase);
                    HTMLElement dSha = relTextField(dGrid, "", Labels.t("releases.s062", "배포 후보 커밋 SHA"), defSha.isEmpty() ? "7f4e2a9c18b304d5e6f7a8b9c0d1e2f3a4b5c6d7" : defSha, Icons.SHIELD_CHECK);
                    dSha.classList.add("req-deploy-sha");
                    if (!defSha.isEmpty()) setFieldValue(dSha, defSha);

                    HTMLElement dAct = add(dBox, "div", "");
                    dAct.className = "form-actions";
                    HTMLElement reqBtn = actionWithIcon(dAct, Labels.t("releases.s079", "배포 승인 카드 상정"), () -> {
                        String cid = fieldValue(dCase).trim();
                        if (cid.isEmpty()) { dCase.focus(); return; }
                        Host.requestReleaseDeploy(relId, cid, fieldValue(dSha).trim());
                    }, true, Icons.ROCKET_SOLID, false);
                    reqBtn.classList.add("request-deploy-btn");
                }
                boolean canDeploy = isReady && !isFinalized;
                boolean canRollback = "released".equals(state);
                boolean canVault = bool(row, "can_export_vault");
                boolean canWiki = bool(row, "can_publish_wiki");
                if (canDeploy || canRollback || canVault || canWiki) {
                    divider(c);
                    HTMLElement controls = add(c, "footer", "");
                    if (canDeploy) {
                        actionWithIcon(controls, Labels.t("releases.s042", "배포 실행"), () -> Host.deployRelease(relId, relLabel), true, Icons.ROCKET_SOLID, false);
                    } else if (canRollback) {
                        actionWithIcon(controls, Labels.t("releases.s043", "긴급 롤백 실행"), () -> Host.rollbackRelease(relId, relLabel), false, Icons.ROTATE_LEFT, false);
                    }
                    if (canVault) {
                        actionWithIcon(controls, Labels.t("releases.s055", "릴리즈 노트 (Obsidian)"),
                                () -> Host.publishReleaseDoc(relId, "obsidian", ""), false, Icons.FILE_LINES, false);
                    }
                    if (canWiki) {
                        actionWithIcon(controls, Labels.t("releases.s056", "릴리즈 노트 (Confluence)"),
                                () -> Host.publishReleaseDoc(relId, "confluence", ""), false, Icons.EXTERNAL_LINK, false);
                    }
                }
            }
        }
        finishKanban(lanes);
    }

    private HTMLElement renderConnectorWorkflowsPanel(List<JSONObject> connectorCI, boolean loading) {
        HTMLElement section = add(root(), "section", "");
        section.className = "flow-panel connector-workflows-panel";
        HTMLElement head = add(section, "div", "");
        head.className = "panel-head";
        add(head, "p", "REPOSITORY WORKFLOWS").className = "panel-kicker";
        add(head, "h2", Labels.t("releases.s080", "연결 저장소 GitHub 워크플로 현황")).className = "panel-title";
        HTMLElement bodyWrap = add(section, "div", "");
        bodyWrap.className = "connector-workflows-body";
        populateConnectorWorkflowsBody(section, connectorCI, loading);
        return section;
    }

    private void populateConnectorWorkflowsBody(HTMLElement section, List<JSONObject> connectorCI, boolean loading) {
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

    private static List<JSONObject> objects(JSONObject parent, String key) {
        List<JSONObject> list = new ArrayList<>();
        for (JSONValue v : values(parent, key)) {
            if (v.isObject() != null) list.add(v.isObject());
        }
        return list;
    }

    private static String issueStatusLabel(String status) {
        switch (status) {
            case "verified": return Labels.t("releases.s044", "검증됨");
            case "scheduled": return Labels.t("releases.s045", "출시 배정");
            case "released": return Labels.t("releases.s008", "배포됨");
            case "in_case": return Labels.t("releases.s046", "케이스 진행");
            case "triaged": return Labels.t("releases.s047", "분류됨");
            default: return Labels.t("releases.s048", "접수");
        }
    }

    private static String releaseStateLabel(String state) {
        switch (state) {
            case "planning": return Labels.t("releases.s049", "출시 계획");
            case "code_freeze": return Labels.t("releases.s050", "코드 프리즈");
            case "testing": return Labels.t("releases.s051", "통합 검증");
            case "ready_for_deploy": return Labels.t("releases.s052", "배포 대기");
            case "released": return Labels.t("releases.s053", "배포 완료");
            case "rolled_back": return Labels.t("releases.s054", "롤백됨");
            default: return state;
        }
    }
}
