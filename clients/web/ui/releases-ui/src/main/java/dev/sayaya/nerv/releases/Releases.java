package dev.sayaya.nerv.releases;

import dev.sayaya.nerv.components.Icons;
import dev.sayaya.nerv.components.Labels;

import com.google.gwt.core.client.EntryPoint;
import com.google.gwt.http.client.URL;
import com.google.gwt.json.client.JSONObject;
import com.google.gwt.json.client.JSONValue;
import dev.sayaya.nerv.bridge.Host;
import dev.sayaya.nerv.components.FlowGraph;
import elemental2.dom.HTMLElement;

import java.util.ArrayList;
import java.util.LinkedHashMap;
import java.util.List;
import java.util.Map;

import static dev.sayaya.nerv.components.View.*;

public class Releases implements EntryPoint {
    public void onModuleLoad() { Host.register("releases", this::render); }

    private void render(String source, String detail) {
        JSONObject payload = parse(source);
        List<JSONObject> releases = objects(payload, "releases");
        List<JSONObject> issues = objects(payload, "issues");
        List<JSONObject> feedbacks = objects(payload, "feedbacks");
        List<JSONObject> cases = objects(payload, "cases");

        if (releases.isEmpty() && issues.isEmpty() && feedbacks.isEmpty()) {
            empty(detail.isEmpty() ? Labels.t("releases.s001", "등록된 릴리즈가 없습니다.") : Labels.t("releases.s002", "이 구역에서 해당 항목을 찾을 수 없습니다."));
            return;
        }

        renderTraceabilityGraph(feedbacks, issues, cases, releases);
        renderMilestoneKanban(releases);
        if (!releases.isEmpty()) {
            renderReleaseKanban(releases, Host.canManage());
        }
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

        for (JSONObject fb : feedbacks) {
            String fid = "fb:" + str(fb, "feedback_id");
            boolean tainted = bool(fb, "tainted");
            nodes.add(new FlowGraph.Node(
                    fid,
                    str(fb, "feedback_id"),
                    str(fb, "summary"),
                    str(fb, "channel"),
                    tainted ? Labels.t("releases.s003", "오염 격리") : Labels.t("releases.s004", "내부 신호"),
                    tainted ? "warn" : "neutral",
                    0,
                    null
            ));
            knownNodes.put(fid, true);
            String linkedIss = str(fb, "linked_issue_id");
            if (!linkedIss.isEmpty()) {
                edges.add(new FlowGraph.Edge(fid, "iss:" + linkedIss, tainted ? "dashed" : "normal", ""));
            }
        }

        for (JSONObject iss : issues) {
            String iid = str(iss, "issue_id");
            String nid = "iss:" + iid;
            boolean tainted = bool(iss, "tainted");
            String status = str(iss, "status");
            String extRef = str(iss, "external_ref");
            List<JSONValue> extPrs = values(iss, "external_pr_refs");
            String extMeta = extRef.isEmpty() ? "" : (" / " + extRef);
            if (!extPrs.isEmpty() && extPrs.get(0).isString() != null) {
                String firstPr = extPrs.get(0).isString().stringValue();
                if (!firstPr.isEmpty() && !firstPr.equals(extRef)) {
                    extMeta += " (" + firstPr + ")";
                }
            }
            String tone = tainted ? "error" : (("verified".equals(status) || "released".equals(status)) ? "done" : "active");
            nodes.add(new FlowGraph.Node(
                    nid,
                    iid + " / " + str(iss, "severity"),
                    str(iss, "title"),
                    Labels.t("releases.s005", "상태: ") + status + extMeta,
                    tainted ? Labels.t("releases.s006", "오염 주의") : issueStatusLabel(status),
                    tone,
                    1,
                    null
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
            HTMLElement graphPanel = FlowGraph.render(
                    root(),
                    "DELIVERY TRACEABILITY GRAPH",
                    Labels.t("releases.s011", "피드백 → 이슈 → 케이스 → 릴리즈 연결 흐름 그래프"),
                    Labels.t("releases.s012", "케이스 노드를 클릭하면 상세 화면으로 이동합니다"),
                    "trace-graph",
                    new String[]{Labels.t("releases.s013", "1. 피드백 수렴"), Labels.t("releases.s014", "2. 이슈 추적"), Labels.t("releases.s015", "3. 해결 케이스"), Labels.t("releases.s016", "4. 릴리즈 트레인")},
                    nodes,
                    edges
            );
            List<JSONValue> allIssueLinks = new ArrayList<>();
            Map<String, Boolean> seenRefs = new LinkedHashMap<>();
            for (JSONObject iss : issues) {
                for (JSONValue lv : values(iss, "external_links")) {
                    JSONObject lo = lv == null ? null : lv.isObject();
                    String r = str(lo, "ref");
                    if (lo != null && !r.isEmpty() && !seenRefs.containsKey(r)) {
                        seenRefs.put(r, true);
                        allIssueLinks.add(lv);
                    }
                }
            }
            if (graphPanel != null && !allIssueLinks.isEmpty()) {
                externalLinks(graphPanel, allIssueLinks);
            }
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

    private void renderMilestoneKanban(List<JSONObject> releases) {
        List<JSONObject> allMilestones = new ArrayList<>();
        List<String> owners = new ArrayList<>();
        for (JSONObject row : releases) {
            JSONObject r = obj(row, "release");
            if (r == null) continue;
            String relLabel = str(r, "release_id") + " (" + str(r, "version") + ")";
            for (JSONValue mv : values(r, "test_schedule")) {
                if (mv.isObject() != null) {
                    allMilestones.add(mv.isObject());
                    owners.add(relLabel);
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

        for (int i = 0; i < allMilestones.size(); i++) {
            JSONObject m = allMilestones.get(i);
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
            HTMLElement card = subCardIn(target, owners.get(i) + " / " + str(m, "milestone_id"),
                    str(m, "title"), badge, tone);
            field(card, Labels.t("releases.s030", "담당 에이전트"), str(m, "owner_seat"));
            field(card, Labels.t("releases.s031", "목표 일정"), str(m, "planned_date"));
            field(card, Labels.t("releases.s032", "증적 산출물"), str(m, "artifact_uri"));
        }
        finishKanban(lanes);
    }

    private void renderReleaseKanban(List<JSONObject> releases, boolean canManage) {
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
                boolean canDeploy = isReady && !"released".equals(state) && !"rolled_back".equals(state);
                boolean canRollback = "released".equals(state);
                boolean canVault = bool(row, "can_export_vault");
                boolean canWiki = bool(row, "can_publish_wiki");
                if (canDeploy || canRollback || canVault || canWiki) {
                    divider(c);
                    HTMLElement controls = add(c, "footer", "");
                    if (canDeploy) {
                        actionWithIcon(controls, Labels.t("releases.s042", "운영 배포 실행"), () -> Host.deployRelease(relId, relLabel), true, Icons.ROCKET_SOLID, false);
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
