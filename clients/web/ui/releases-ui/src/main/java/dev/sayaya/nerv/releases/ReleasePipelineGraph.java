package dev.sayaya.nerv.releases;

import dev.sayaya.nerv.components.Icons;
import dev.sayaya.nerv.components.Labels;
import dev.sayaya.nerv.components.SubscriptionBag;
import dev.sayaya.rx.Observable;

import com.google.gwt.core.client.EntryPoint;
import com.google.gwt.http.client.URL;
import com.google.gwt.json.client.JSONObject;
import com.google.gwt.json.client.JSONArray;
import com.google.gwt.json.client.JSONValue;
import com.google.gwt.storage.client.Storage;
import dev.sayaya.nerv.bridge.Host;
import dev.sayaya.nerv.components.FlowGraph;
import com.google.gwt.json.client.JSONString;
import elemental2.dom.DOMRect;
import elemental2.dom.DomGlobal;
import elemental2.dom.DragEvent;
import elemental2.dom.Element;
import elemental2.dom.EventListener;
import elemental2.dom.HTMLDetailsElement;
import elemental2.dom.HTMLElement;
import elemental2.dom.HTMLInputElement;
import elemental2.dom.KeyboardEvent;
import elemental2.dom.NodeList;

import java.util.ArrayList;
import java.util.LinkedHashMap;
import java.util.LinkedHashSet;
import java.util.List;
import java.util.Map;
import java.util.Set;

import static dev.sayaya.nerv.components.View.*;


final class ReleasePipelineGraph {
    final Releases host;
    private String lastDetailStage = "";

    ReleasePipelineGraph(Releases host) {
        this.host = host;
    }

    static boolean isVisibleGraphIssue(JSONObject iss) {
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

    void renderTraceabilityGraph(
            List<JSONObject> feedbacks,
            List<JSONObject> issues,
            List<JSONObject> cases,
            List<JSONObject> releases
    ) {
        List<FlowGraph.Node> nodes = new ArrayList<>();
        List<FlowGraph.Edge> edges = new ArrayList<>();
        Map<String, JSONObject> caseById = new LinkedHashMap<>();
        Set<String> archivedCaseIds = new LinkedHashSet<>();
        for (JSONObject c : cases) {
            String cid = str(c, "case_id");
            caseById.put(cid, c);
            if (bool(c, "archived")) archivedCaseIds.add(cid);
        }
        Set<String> archivedRelIds = host.loadArchivedReleases();
        String scopedRelId = host.activeScopedReleaseId();
        Set<String> scopedCaseIds = new LinkedHashSet<>();
        Set<String> scopedIssueIds = new LinkedHashSet<>();
        Set<String> scopedFeedbackIds = new LinkedHashSet<>();
        if (!scopedRelId.isEmpty()) {
            for (JSONObject row : releases) {
                JSONObject r = obj(row, "release");
                if (r == null || !scopedRelId.equals(str(r, "release_id").trim())) continue;
                for (JSONValue cref : values(r, "included_cases")) {
                    if (cref.isString() != null && !cref.isString().stringValue().trim().isEmpty()) {
                        scopedCaseIds.add(cref.isString().stringValue().trim());
                    }
                }
                String depCid = str(obj(r, "deployment"), "deploy_case_id").trim();
                if (!depCid.isEmpty()) scopedCaseIds.add(depCid);
                for (JSONValue iref : values(r, "included_issues")) {
                    if (iref.isString() != null && !iref.isString().stringValue().trim().isEmpty()) {
                        scopedIssueIds.add(iref.isString().stringValue().trim());
                    }
                }
            }
            for (JSONObject c : cases) {
                if (scopedRelId.equals(str(c, "target_release_id").trim())) {
                    String cid = str(c, "case_id").trim();
                    if (!cid.isEmpty()) scopedCaseIds.add(cid);
                }
            }
            for (JSONObject iss : issues) {
                String iid = str(iss, "issue_id").trim();
                String tRel = str(iss, "target_release_id").trim();
                String actCase = str(iss, "active_case_id").trim();
                if (scopedIssueIds.contains(iid) || scopedRelId.equals(tRel)
                        || (!actCase.isEmpty() && scopedCaseIds.contains(actCase))) {
                    scopedIssueIds.add(iid);
                    if (!actCase.isEmpty()) scopedCaseIds.add(actCase);
                    for (JSONValue fref : values(iss, "feedback_ids")) {
                        if (fref.isString() != null && !fref.isString().stringValue().trim().isEmpty()) {
                            scopedFeedbackIds.add(fref.isString().stringValue().trim());
                        }
                    }
                }
            }
            for (JSONObject fb : feedbacks) {
                String linkedIss = str(fb, "linked_issue_id").trim();
                if (!linkedIss.isEmpty() && scopedIssueIds.contains(linkedIss)) {
                    String fidRaw = str(fb, "feedback_id").trim();
                    if (!fidRaw.isEmpty()) scopedFeedbackIds.add(fidRaw);
                }
            }
        }
        Set<String> archivedRelIssueIds = new LinkedHashSet<>();
        for (JSONObject row : releases) {
            JSONObject r = obj(row, "release");
            if (r == null) continue;
            String rid = str(r, "release_id").trim();
            if (!archivedRelIds.contains(rid) || rid.equals(scopedRelId)) continue;
            for (JSONValue cref : values(r, "included_cases")) {
                if (cref.isString() != null && !cref.isString().stringValue().trim().isEmpty()) {
                    archivedCaseIds.add(cref.isString().stringValue().trim());
                }
            }
            String depCid = str(obj(r, "deployment"), "deploy_case_id").trim();
            if (!depCid.isEmpty()) archivedCaseIds.add(depCid);
            for (JSONValue iref : values(r, "included_issues")) {
                if (iref.isString() != null && !iref.isString().stringValue().trim().isEmpty()) {
                    archivedRelIssueIds.add(iref.isString().stringValue().trim());
                }
            }
        }

        Map<String, Boolean> placedCases = new LinkedHashMap<>();
        Map<String, Boolean> knownNodes = new LinkedHashMap<>();
        Map<String, Boolean> hiddenIssues = new LinkedHashMap<>();
        Map<String, Boolean> hiddenFeedbacks = new LinkedHashMap<>();
        Map<String, Boolean> visibleFeedbacks = new LinkedHashMap<>();
        for (JSONObject iss : issues) {
            String iid = str(iss, "issue_id");
            String issTargetRel = str(iss, "target_release_id").trim();
            String issActiveCase = str(iss, "active_case_id").trim();
            boolean visible;
            if (!scopedRelId.isEmpty()) {
                visible = scopedIssueIds.contains(iid);
            } else {
                visible = isVisibleGraphIssue(iss)
                        && !bool(iss, "archived")
                        && !archivedRelIssueIds.contains(iid)
                        && (issTargetRel.isEmpty() || !archivedRelIds.contains(issTargetRel))
                        && (issActiveCase.isEmpty() || !archivedCaseIds.contains(issActiveCase));
            }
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

        Set<String> seenEdges = new LinkedHashSet<>();
        for (JSONObject fb : feedbacks) {
            String rawFid = str(fb, "feedback_id");
            String linkedIss = str(fb, "linked_issue_id");
            String fbStatus = str(fb, "status").trim().toLowerCase();
            if (!scopedRelId.isEmpty()) {
                if (!scopedFeedbackIds.contains(rawFid)) continue;
            } else {
                if (bool(fb, "archived")) continue;
                if ("closed".equals(fbStatus) || "wontfix".equals(fbStatus)) continue;
                if (!linkedIss.isEmpty() && hiddenIssues.containsKey(linkedIss)) continue;
                if (hiddenFeedbacks.containsKey(rawFid) && !visibleFeedbacks.containsKey(rawFid)) continue;
            }
            String fid = "fb:" + rawFid;
            boolean tainted = bool(fb, "tainted");
            List<FlowGraph.Chip> fbChips = new ArrayList<>();
            String ch = str(fb, "channel").trim();
            if (!ch.isEmpty()) fbChips.add(new FlowGraph.Chip(ch, "neutral", null));
            String fbStLabel = fbStatus.isEmpty() ? Labels.t("releases.s048", "접수") : host.issueStatusLabel(fbStatus);
            String fbStTone = ("verified".equals(fbStatus) || "released".equals(fbStatus)) ? "done"
                    : ("in_case".equals(fbStatus) ? "active" : "warn");
            fbChips.add(new FlowGraph.Chip(fbStLabel, fbStTone, null));
            fbChips.add(new FlowGraph.Chip(tainted ? Labels.t("releases.s003", "오염 격리") : Labels.t("releases.s004", "내부 신호"), tainted ? "warn" : "done", null));
            nodes.add(new FlowGraph.Node(
                    fid,
                    rawFid,
                    str(fb, "summary"),
                    ch,
                    fbStLabel,
                    tainted ? "warn" : fbStTone,
                    0,
                    null
            ).withChips(fbChips));
            knownNodes.put(fid, true);
            if (!linkedIss.isEmpty()) {
                addUniqueEdge(edges, seenEdges, fid, "iss:" + linkedIss, tainted ? "dashed" : "normal", "");
            }
        }

        Map<String, String> issueVisibleCase = new LinkedHashMap<>();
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
            String sev = str(iss, "severity").trim();
            String sevTone = ("critical".equalsIgnoreCase(sev) || "high".equalsIgnoreCase(sev) || "p0".equalsIgnoreCase(sev) || "p1".equalsIgnoreCase(sev))
                    ? "error" : (("medium".equalsIgnoreCase(sev) || "p2".equalsIgnoreCase(sev)) ? "warn" : "neutral");
            List<FlowGraph.Chip> issChips = new ArrayList<>();
            if (!sev.isEmpty()) issChips.add(new FlowGraph.Chip(sev, sevTone, null));
            String stTone = ("verified".equals(status) || "released".equals(status)) ? "done"
                    : ("in_case".equals(status) ? "active" : "warn");
            issChips.add(new FlowGraph.Chip(host.issueStatusLabel(status), stTone, null));
            Set<String> addedChipRefs = new LinkedHashSet<>();
            for (JSONValue lv : values(iss, "external_links")) {
                JSONObject lo = lv == null ? null : lv.isObject();
                if (lo == null) continue;
                String lbl = str(lo, "label").trim();
                String r = str(lo, "ref").trim();
                String u = str(lo, "url").trim();
                String chipLbl = !lbl.isEmpty() ? lbl : r;
                if (chipLbl.isEmpty() || addedChipRefs.contains(chipLbl)) continue;
                addedChipRefs.add(chipLbl);
                final String targetUrl = u;
                Runnable openLink = (targetUrl.startsWith("https://") || targetUrl.startsWith("http://"))
                        ? () -> DomGlobal.window.open(targetUrl, "_blank", "noopener,noreferrer")
                        : null;
                issChips.add(new FlowGraph.Chip(chipLbl + (openLink != null ? " ↗" : ""), "link", openLink));
                if (issChips.size() >= 4) break;
            }
            if (addedChipRefs.isEmpty() && !extRef.isEmpty()) {
                issChips.add(new FlowGraph.Chip(extRef, "link", null));
            }
            String badgeText = tainted ? Labels.t("releases.s006", "오염 주의") : host.issueStatusLabel(status);
            String tone = tainted ? "error" : (("verified".equals(status) || "released".equals(status)) ? "done" : "active");
            final String issueExtUrl = extUrl;
            Runnable openIssueExt = issueExtUrl.isEmpty() ? null : () -> DomGlobal.window.open(issueExtUrl, "_blank", "noopener,noreferrer");
            nodes.add(new FlowGraph.Node(
                    nid,
                    iid,
                    str(iss, "title"),
                    "",
                    badgeText,
                    tone,
                    1,
                    openIssueExt
            ).withChips(issChips));
            knownNodes.put(nid, true);

            for (JSONValue fref : values(iss, "feedback_ids")) {
                if (fref.isString() != null) {
                    addUniqueEdge(edges, seenEdges, "fb:" + fref.isString().stringValue(), nid, tainted ? "dashed" : "normal", "");
                }
            }
            String activeCase = str(iss, "active_case_id");
            String targetRel = str(iss, "target_release_id");
            boolean caseHidden = !activeCase.isEmpty() && archivedCaseIds.contains(activeCase);
            boolean relHidden = !targetRel.isEmpty() && archivedRelIds.contains(targetRel);
            if (!activeCase.isEmpty() && !caseHidden) {
                issueVisibleCase.put(iid, activeCase);
                ensureCaseNode(activeCase, caseById, placedCases, knownNodes, nodes);
                addUniqueEdge(edges, seenEdges, nid, "case:" + activeCase, "active", "");
                if (!targetRel.isEmpty() && !relHidden) {
                    addUniqueEdge(edges, seenEdges, "case:" + activeCase, "rel:" + targetRel, "active", "");
                }
            } else if (!targetRel.isEmpty() && !relHidden) {
                addUniqueEdge(edges, seenEdges, nid, "rel:" + targetRel, "normal", "");
            }
        }

        for (JSONObject row : releases) {
            JSONObject r = obj(row, "release");
            String cardStage = "__unassigned__".equals(host.selectedGraphStage) ? "" : host.selectedGraphStage;
            JSONObject ready = host.stageReadinessFor(row, cardStage);
            if (r == null) continue;
            String rid = str(r, "release_id").trim();
            if (!scopedRelId.isEmpty()) {
                if (!scopedRelId.equals(rid)) continue;
            } else if (archivedRelIds.contains(rid)) {
                continue;
            }
            String nid = "rel:" + rid;
            boolean isReady = bool(ready, "ready");
            String rState = str(r, "state");
            String tone = "released".equals(rState) ? "done" : (isReady ? "active" : "warn");
            List<FlowGraph.Chip> relChips = new ArrayList<>();
            String ver = str(r, "version").trim();
            if (!ver.isEmpty()) relChips.add(new FlowGraph.Chip(ver, "active", null));
            relChips.add(new FlowGraph.Chip(Labels.t("releases.s007", "관문 ") + str(ready, "milestones_passed") + "/" + str(ready, "milestones_total"), isReady ? "done" : "warn", null));
            String rDate = str(r, "release_date").trim();
            if (!rDate.isEmpty()) relChips.add(new FlowGraph.Chip(rDate, "neutral", null));
            nodes.add(new FlowGraph.Node(
                    nid,
                    rid,
                    str(r, "title"),
                    "",
                    "released".equals(rState) ? Labels.t("releases.s008", "배포됨") : (isReady ? Labels.t("releases.s009", "준비 완료") : Labels.t("releases.s010", "관문 대기")),
                    tone,
                    3,
                    null
            ).withChips(relChips));
            knownNodes.put(nid, true);

            for (JSONValue cref : values(r, "included_cases")) {
                if (cref.isString() == null) continue;
                String cid = cref.isString().stringValue();
                if (scopedRelId.isEmpty() && archivedCaseIds.contains(cid)) continue;
                ensureCaseNode(cid, caseById, placedCases, knownNodes, nodes);
                addUniqueEdge(edges, seenEdges, "case:" + cid, nid, "active", "");
            }
            for (JSONValue iref : values(r, "included_issues")) {
                if (iref.isString() == null) continue;
                String iid = iref.isString().stringValue();
                if (!knownNodes.containsKey("iss:" + iid)) continue;
                String viaCase = issueVisibleCase.get(iid);
                if (viaCase != null && hasEdge(seenEdges, "case:" + viaCase, nid)) {
                    continue;
                }
                addUniqueEdge(edges, seenEdges, "iss:" + iid, nid, "normal", "");
            }
        }

        // Also place unreleased, non-archived cases when viewing all active releases so operators can bundle a release.
        if (scopedRelId.isEmpty()) {
            for (JSONObject c : cases) {
                String cid = str(c, "case_id");
                if (cid.isEmpty() || bool(c, "released") || bool(c, "archived") || archivedCaseIds.contains(cid)) continue;
                ensureCaseNode(cid, caseById, placedCases, knownNodes, nodes);
            }
        }

        if (!nodes.isEmpty()) {
            HTMLElement graphPanel = FlowGraph.render(
                    root(),
                    "DELIVERY TRACEABILITY GRAPH",
                    Labels.t("releases.s011", "피드백 → 이슈 → 케이스 → 릴리즈 연결 흐름 그래프"),
                    Host.canManage()
                            ? Labels.t("releases.s104", "해결 케이스를 체크해 같은 저장소끼리 묶어 릴리즈를 만들 수 있습니다")
                            : Labels.t("releases.s012", "이슈/케이스 노드를 클릭하면 외부 링크 또는 상세 화면으로 이동합니다"),
                    "trace-graph",
                    new String[]{Labels.t("releases.s013", "1. 피드백 수렴"), Labels.t("releases.s014", "2. 이슈 추적"), Labels.t("releases.s015", "3. 해결 케이스"), Labels.t("releases.s016", "4. 릴리즈 트레인")},
                    nodes,
                    edges
            );
            if (Host.canManage() && graphPanel != null) {
                HTMLElement bar = (HTMLElement) DomGlobal.document.createElement("div");
                bar.className = "trace-select-bar";
                if (host.selectedCases.isEmpty()) bar.setAttribute("hidden", "");
                String info = host.selectedRepo.isEmpty()
                    ? Labels.t("releases.selection.count", "선택된 케이스 {0}개", host.selectedCases.size())
                    : Labels.t("releases.selection.countWithRepo", "선택된 케이스 {0}개 (저장소: {1})", host.selectedCases.size(), host.selectedRepo);
                add(bar, "span", info).className = "trace-select-info";
                HTMLElement barBtns = add(bar, "div", "");
                barBtns.className = "trace-select-actions";
                HTMLElement createBtn = actionWithIcon(barBtns, Labels.t("releases.selection.createBtn", "선택한 {0}개 케이스로 릴리즈 만들기", host.selectedCases.size()), () -> {
                    host.planOpen = true;
                    Host.go("/releases/new");
                }, true, Icons.ROCKET_SOLID, false);
                createBtn.classList.add("trace-create-rel-btn");
                action(barBtns, Labels.t("releases.s102", "선택 해제"), () -> {
                    host.selectedCases.clear();
                    host.selectedRepo = "";
                    host.syncSelectionInPlace(caseById);
                }, false);
                Element scrollEl = graphPanel.querySelector(".flow-scroll");
                if (scrollEl != null) {
                    graphPanel.insertBefore(bar, scrollEl);
                } else {
                    graphPanel.appendChild(bar);
                }
            }
        }
    }

    void ensureCaseNode(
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
        String repoId = c == null ? "" : str(c, "repo_id").trim();
        boolean isReleased = c != null && bool(c, "released");
        String gateMeta = c == null ? "" : (Labels.t("releases.s007", "관문 ") + str(c, "gates_passed") + "/" + str(c, "gates_total"));
        String meta = repoId.isEmpty() ? gateMeta : ("[" + repoId + "] " + gateMeta);
        String tone = ("verified".equals(st) || "closed".equals(st)) ? "done"
                : (("at_risk".equals(st) || "blocked_on_decision".equals(st)) ? "error" : "active");
        boolean selectable = Host.canManage() && !isReleased;
        boolean isSel = host.selectedCases.contains(cid);
        boolean disabled = selectable && !host.selectedRepo.isEmpty() && !repoId.isEmpty() && !host.selectedRepo.equals(repoId);
        String tip = disabled
                ? Labels.t("releases.selection.sameRepoOnly", "같은 저장소({0})의 케이스만 함께 릴리즈할 수 있습니다", host.selectedRepo)
                : (isSel ? Labels.t("releases.selection.deselectCase", "릴리즈 선택 해제") : Labels.t("releases.selection.selectCase", "릴리즈에 포함할 케이스로 선택"));
        List<FlowGraph.Chip> caseChips = new ArrayList<>();
        if (!repoId.isEmpty()) caseChips.add(new FlowGraph.Chip(repoId, "neutral", null));
        if (c != null) {
            caseChips.add(new FlowGraph.Chip(Labels.t("releases.s007", "관문 ") + str(c, "gates_passed") + "/" + str(c, "gates_total"), "done".equals(tone) ? "done" : "active", null));
        }
        nodes.add(new FlowGraph.Node(
                nid,
                cid,
                goal,
                meta,
                st,
                tone,
                2,
                () -> Host.go("/cases/" + URL.encodePathSegment(cid)),
                selectable,
                isSel,
                disabled,
                tip,
                () -> host.toggleCaseSelection(cid, caseById)
        ).withChips(caseChips));
    }


    void renderReleaseGraph(JSONObject payload, List<JSONObject> projects, List<JSONObject> releases, List<JSONObject> cases, boolean canManage, boolean canRevert) {
        Set<String> archivedIds = host.loadArchivedReleases();
        int archivedCount = 0;
        for (JSONObject row : releases) {
            JSONObject r = obj(row, "release");
            if (r == null) continue;
            if (archivedIds.contains(str(r, "release_id"))) {
                archivedCount++;
            }
        }

        HTMLElement section = panel("releases", () -> {
            HTMLElement sec = add(root(), "section", "");
            sec.className = "flow-panel rel-pipe-panel";
            HTMLElement graphSlotEl = add(sec, "div", "");
            graphSlotEl.className = "rel-pipe-graph-slot";
            HTMLElement detailHostEl = add(sec, "div", "");
            detailHostEl.className = "rel-pipe-detail-host";
        });
        if (section == null) return;
        HTMLElement graphSlot = (HTMLElement) section.querySelector(".rel-pipe-graph-slot");
        HTMLElement detailHost = (HTMLElement) section.querySelector(".rel-pipe-detail-host");
        if (graphSlot == null || detailHost == null) return;

        // Index deployment targets (Stages) and map each release to its stage.
        Map<String, JSONObject> stageById = new LinkedHashMap<>();
        Map<String, List<String>> targetsByRepo = new LinkedHashMap<>();
        Set<String> repoSet = new LinkedHashSet<>();
        for (JSONObject p : projects) {
            String pid = str(p, "project_id").trim();
            if (pid.isEmpty()) continue;
            stageById.put(pid, p);
            String repo = str(p, "repo_id").trim();
            if (!repo.isEmpty()) {
                repoSet.add(repo);
                targetsByRepo.computeIfAbsent(repo, k -> new ArrayList<>()).add(pid);
            }
        }

        Map<String, List<JSONObject>> stageReleases = new LinkedHashMap<>();
        for (String pid : stageById.keySet()) stageReleases.put(pid, new ArrayList<>());
        List<JSONObject> unassignedReleases = new ArrayList<>();

        for (JSONObject row : releases) {
            JSONObject r = obj(row, "release");
            if (r == null) continue;
            String state = str(r, "state");
            String relId = str(r, "release_id");
            if (archivedIds.contains(relId) && !host.showArchivedReleases) continue;

            List<String> targetIds = host.strings(r, "target_ids");
            String pid = str(r, "project_id").trim();
            if (targetIds.isEmpty() && !pid.isEmpty()) targetIds.add(pid);
            String repo = str(r, "target_repo_id").trim();
            if (!repo.isEmpty()) repoSet.add(repo);
            boolean matchedAny = false;
            for (String tid : targetIds) {
                if (stageReleases.containsKey(tid)) {
                    stageReleases.get(tid).add(row);
                    matchedAny = true;
                }
            }
            if (!matchedAny) {
                if (!repo.isEmpty() && targetsByRepo.containsKey(repo) && targetsByRepo.get(repo).size() == 1) {
                    stageReleases.get(targetsByRepo.get(repo).get(0)).add(row);
                } else {
                    unassignedReleases.add(row);
                }
            }
        }
        if (!unassignedReleases.isEmpty()) {
            stageReleases.put("__unassigned__", unassignedReleases);
        }
        // Sort every stage's releases consistently newest-first (active non-archived first, then SemVer / date / ID desc)
        // so both the top-3 chips and the history dropdown always follow a deterministic newest-first order.
        for (List<JSONObject> stageList : stageReleases.values()) {
            stageList.sort((a, b) -> host.compareReleasesNewestFirst(a, b, archivedIds));
        }

        // Compute topological depth for each Stage using upstream_targets (cycle-safe).
        Map<String, Integer> stageDepth = new LinkedHashMap<>();
        Map<String, List<String>> downstreamMap = new LinkedHashMap<>();
        int maxDepth = 1;
        for (String pid : stageReleases.keySet()) {
            int d = host.computeStageDepth(pid, stageById, new LinkedHashSet<>());
            stageDepth.put(pid, d);
            if (d > maxDepth) maxDepth = d;
            JSONObject p = stageById.get(pid);
            if (p != null) {
                for (String up : host.strings(p, "upstream_targets")) {
                    if (stageById.containsKey(up) && !up.equals(pid)) {
                        downstreamMap.computeIfAbsent(up, k -> new ArrayList<>()).add(pid);
                    }
                }
            }
        }

        // Default selected stage: keep current if valid, else first stage with an active release, else first stage.
        if (host.selectedGraphStage.isEmpty() || !stageReleases.containsKey(host.selectedGraphStage)) {
            host.selectedGraphStage = "";
            for (Map.Entry<String, List<JSONObject>> ent : stageReleases.entrySet()) {
                for (JSONObject row : ent.getValue()) {
                    String st = str(obj(row, "release"), "state");
                    if (!"released".equals(st) && !"rolled_back".equals(st)) {
                        host.selectedGraphStage = ent.getKey();
                        break;
                    }
                }
                if (!host.selectedGraphStage.isEmpty()) break;
            }
            if (host.selectedGraphStage.isEmpty() && !stageReleases.isEmpty()) {
                host.selectedGraphStage = stageReleases.keySet().iterator().next();
            }
        }

        // Build graph edges: [fromNodeId, toNodeId, edgeState]
        List<String[]> edges = new ArrayList<>();
        for (String pid : stageReleases.keySet()) {
            JSONObject p = stageById.get(pid);
            List<String> validUps = new ArrayList<>();
            if (p != null) {
                for (String up : host.strings(p, "upstream_targets")) {
                    if (stageById.containsKey(up) && !up.equals(pid)) validUps.add(up);
                }
            }
            if (!validUps.isEmpty()) {
                for (String up : validUps) {
                    edges.add(new String[]{"st:" + up, "st:" + pid, host.stageTone(stageReleases.get(pid), pid)});
                }
            } else {
                String repo = p != null ? str(p, "repo_id").trim() : "";
                if (repo.isEmpty() && !stageReleases.get(pid).isEmpty()) {
                    repo = str(obj(stageReleases.get(pid).get(0), "release"), "target_repo_id").trim();
                }
                if (!repo.isEmpty()) {
                    edges.add(new String[]{"wh:" + repo, "st:" + pid, host.stageTone(stageReleases.get(pid), pid)});
                }
            }
        }

        final int finalArchivedCount = archivedCount;
        final int finalMaxDepth = maxDepth;
        final Runnable[] refreshDetail = new Runnable[1];

        panelAt(graphSlot, "releases-graph", () -> {
            HTMLElement graphBox = add(root(), "div", "");
            graphBox.className = "rel-pipe-graph-body";
            HTMLElement head = add(graphBox, "div", "");
            head.className = "panel-head";
            add(head, "p", "RELEASE PIPELINE GRAPH").className = "panel-kicker";
            add(head, "h2", Labels.t("releases.graph.title", "릴리즈 승격 파이프라인")).className = "panel-title";
            int visibleReleases = host.showArchivedReleases ? releases.size() : Math.max(0, releases.size() - finalArchivedCount);
            String metaText = Labels.t("releases.graph.stagesCount", "배포 스테이지 {0}개", projects.size()) + " / "
                    + Labels.t("releases.s019", "릴리즈 ") + visibleReleases + Labels.t("releases.s034", "건")
                    + (finalArchivedCount > 0 && !host.showArchivedReleases ? " " + Labels.t("releases.graph.archivedHidden", "(아카이브 {0}건 숨김)", finalArchivedCount) : "");
            add(head, "span", metaText).className = "panel-meta";
            if (finalArchivedCount > 0) {
                String archBtnLabel = host.showArchivedReleases
                        ? Labels.t("releases.graph.hideArchived", "아카이브 숨기기")
                        : Labels.t("releases.graph.showArchived", "아카이브 {0}건 보기").replace("{0}", String.valueOf(finalArchivedCount));
                action(head, archBtnLabel, () -> {
                    host.showArchivedReleases = !host.showArchivedReleases;
                    if (!host.lastSource.isEmpty()) host.render(host.lastSource, host.lastDetail);
                }, false);
            }

            // Prominent Production Gate CTA banner above the pipeline graph when a prod stage is unlocked.
            HTMLElement gateCtaSlot = add(graphBox, "div", "");
            gateCtaSlot.className = "rel-pipe-gate-cta-slot";

            // Render Release pipeline horizontal DAG canvas.
            HTMLElement graphWrap = add(graphBox, "div", "");
            graphWrap.className = "rel-pipe-wrap";
            HTMLElement canvas = add(graphWrap, "div", "");
            canvas.className = "rel-pipe-canvas";
            HTMLElement cols = add(canvas, "div", "");
            cols.className = "rel-pipe-columns";

            JSONObject repoHeads = obj(payload, "repo_heads");
            if (!repoSet.isEmpty()) {
                HTMLElement whCol = add(cols, "div", "");
                whCol.className = "rel-pipe-col";
                add(whCol, "div", Labels.t("releases.graph.sourceCol", "소스 저장소")).className = "rel-pipe-col-head";
                for (String repo : repoSet) {
                    JSONObject rdef = repoHeads == null ? null : obj(repoHeads, repo);
                    String branch = rdef == null || str(rdef, "default_branch").isEmpty() ? "main" : str(rdef, "default_branch");
                    String shortSha = rdef == null ? "" : str(rdef, "short_sha");
                    HTMLElement node = add(whCol, "div", "");
                    node.className = "rel-pipe-node rel-pipe-source";
                    node.setAttribute("data-node-id", "wh:" + repo);
                    HTMLElement top = add(node, "div", "");
                    top.className = "rel-pipe-node-top";
                    Icons.inline(top, Icons.CODE_BRANCH);
                    add(top, "strong", repo).className = "rel-pipe-node-title";
                    add(top, "span", branch).className = "badge neutral";
                    if (!shortSha.isEmpty()) {
                        HTMLElement commitLine = add(node, "div", "");
                        commitLine.className = "rel-pipe-cand-line";
                        add(commitLine, "span", "HEAD").className = "rel-pipe-cand-k";
                        add(commitLine, "code", shortSha).className = "rel-pipe-sha";
                        List<JSONObject> cms = rdef == null ? new ArrayList<>() : host.objects(rdef, "commits");
                        if (!cms.isEmpty()) {
                            String subj = str(cms.get(0), "subject");
                            if (subj.length() > 34) subj = subj.substring(0, 34) + "...";
                            add(node, "p", subj).className = "rel-pipe-node-sub";
                        }
                    }
                }
            }

            Map<String, HTMLElement> stageNodes = new LinkedHashMap<>();

            for (int depth = 1; depth <= finalMaxDepth; depth++) {
                HTMLElement stCol = add(cols, "div", "");
                stCol.className = "rel-pipe-col";
                add(stCol, "div", finalMaxDepth == 1 ? Labels.t("releases.graph.targetCol", "배포 스테이지") : Labels.t("releases.graph.stageStepCol", "{0}단계 스테이지", depth)).className = "rel-pipe-col-head";
            for (Map.Entry<String, Integer> ent : stageDepth.entrySet()) {
                if (ent.getValue() != depth) continue;
                String pid = ent.getKey();
                JSONObject proj = stageById.get(pid);
                List<JSONObject> rows = stageReleases.get(pid);
                String tone = host.stageTone(rows, pid);
                boolean isSel = pid.equals(host.selectedGraphStage);

                HTMLElement node = add(stCol, "div", "");
                node.className = "rel-pipe-node rel-pipe-stage tone-" + tone + (isSel ? " is-selected" : "");
                node.setAttribute("data-node-id", "st:" + pid);
                stageNodes.put(pid, node);
                node.addEventListener("click", evt -> {
                    if (pid.equals(host.selectedGraphStage)) return;
                    host.selectGraphStage(pid);
                    host.selectGraphRelease("");
                    for (Map.Entry<String, HTMLElement> ne : stageNodes.entrySet()) {
                        if (pid.equals(ne.getKey())) ne.getValue().classList.add("is-selected");
                        else ne.getValue().classList.remove("is-selected");
                    }
                    drawPipelineEdges(canvas, edges, "st:" + pid);
                    if (refreshDetail[0] != null) refreshDetail[0].run();
                });

                HTMLElement top = add(node, "div", "");
                top.className = "rel-pipe-node-top";
                add(top, "span", "").className = "rel-pipe-status-dot tone-" + tone;
                String stageName = "__unassigned__".equals(pid)
                        ? Labels.t("releases.graph.unassignedTarget", "미지정 배포 대상")
                        : (proj != null && !str(proj, "name").isEmpty() ? str(proj, "name") : pid);
                add(top, "strong", stageName).className = "rel-pipe-node-title";
                String env = proj == null ? "" : str(proj, "default_environment").trim();
                if (!env.isEmpty()) {
                    boolean isProdEnv = "production".equals(env) || "prod".equals(env);
                    boolean isPostEnv = "post_release".equals(env);
                    HTMLElement eb = add(top, "span", isProdEnv
                            ? Labels.t("releases.env.prodBadge", "운영 (승인 배포)")
                            : (isPostEnv ? Labels.t("releases.env.postBadge", "후처리 (자동 완료)") : Labels.t("releases.env.stagingBadge", "스테이징 (자동 승격)")));
                    eb.className = "badge " + (isProdEnv ? "active" : (isPostEnv ? "warn" : "neutral"));
                    eb.setAttribute("title", isProdEnv
                            ? Labels.t("releases.env.prodTooltip", "결정 수신함의 관리자 승인 및 커밋 SHA 일치 후 수동 배포")
                            : (isPostEnv
                                ? Labels.t("releases.env.postTooltip", "선행 운영 배포 완료 후 후처리 관문 통과 시 자동 완료")
                                : Labels.t("releases.env.stagingTooltip", "검증 관문 통과 시 자동 배포 후 다음 스테이지로 승격")));
                }

                // Live released candidate & active candidate candidate (stage-aware!)
                JSONObject liveRow = host.findLatestReleasedForStage(rows, pid);
                JSONObject activeRow = host.findFirstPendingForStage(rows, pid, archivedIds);
                if (liveRow != null) {
                    JSONObject lr = obj(liveRow, "release");
                    HTMLElement fl = add(node, "div", "");
                    fl.className = "rel-pipe-cand-line is-live";
                    add(fl, "span", "✓ " + Labels.t("releases.s053", "배포 완료")).className = "badge done";
                    add(fl, "strong", str(lr, "version")).className = "rel-pipe-ver";
                    String sha = str(obj(lr, "deployment"), "candidate_sha");
                    if (sha.length() > 7) sha = sha.substring(0, 7);
                    if (!sha.isEmpty()) add(fl, "code", sha).className = "rel-pipe-sha";
                } else {
                    HTMLElement fl = add(node, "div", "");
                    fl.className = "rel-pipe-cand-line is-muted";
                    add(fl, "span", Labels.t("releases.graph.currentDeploy", "현재 배포")).className = "rel-pipe-cand-k";
                    add(fl, "span", Labels.t("releases.graph.undeployed", "미배포"));
                }

                List<String> blockingUps = new ArrayList<>();
                if (activeRow != null) {
                    JSONObject ar = obj(activeRow, "release");
                    JSONObject arReady = host.stageReadinessFor(activeRow, pid);
                    blockingUps = host.pendingUpstreamStages(ar, pid, proj);
                    HTMLElement cand = add(node, "div", "");
                    cand.className = "rel-pipe-candidate";
                    HTMLElement candHead = add(cand, "div", "");
                    candHead.className = "rel-pipe-candidate-head";
                    add(candHead, "span", str(ar, "version")).className = "rel-pipe-ver";
                    if (host.stageSupportsStrategy(proj)) {
                        JSONObject stStrats = obj(ar, "stage_strategies");
                        String stStrat = stStrats != null && !str(stStrats, pid).isEmpty() ? str(stStrats, pid) : str(obj(ar, "deployment"), "strategy");
                        if (!stStrat.isEmpty()) {
                            String sLbl = "canary".equals(stStrat)
                                    ? Labels.t("releases.strategy.canary", "카나리")
                                    : ("blue_green".equals(stStrat) ? Labels.t("releases.strategy.blueGreen", "블루-그린") : Labels.t("releases.strategy.rolling", "롤링"));
                            add(candHead, "span", sLbl).className = "badge neutral";
                        }
                    }
                    String candEnv = proj == null ? "" : str(proj, "default_environment").trim();
                    boolean isProdCand = "production".equals(candEnv) || "prod".equals(candEnv);
                    boolean candApprovalReq = bool(activeRow, "deploy_approval_requested");
                    boolean candApprovalApproved = bool(activeRow, "deploy_approval_approved");
                    if (!blockingUps.isEmpty()) {
                        add(candHead, "span", Labels.t("releases.stage.waitingUpstreamPrefix", "선행 대기: {0}", String.join(", ", blockingUps))).className = "badge warn";
                    } else if (host.stageHasFailedGate(ar, pid)) {
                        add(candHead, "span", Labels.t("releases.stage.verifyFailed", "검증 실패")).className = "badge error";
                    } else if (bool(arReady, "ready")) {
                        add(candHead, "span", Labels.t("releases.s037", "배포 준비 완료")).className = "badge done";
                    } else if (isProdCand && candApprovalApproved) {
                        add(candHead, "span", Labels.t("releases.gate.approvalApproved", "승인 완료 · 관문 대기")).className = "badge warn";
                    } else if (isProdCand && candApprovalReq) {
                        add(candHead, "span", Labels.t("releases.gate.approvalPending", "승인 대기 중")).className = "badge active";
                    } else if (isProdCand) {
                        add(candHead, "span", Labels.t("releases.gate.approvalNeeded", "승인 요청 필요")).className = "badge warn";
                    } else {
                        add(candHead, "span", host.releaseStateLabel(str(ar, "state"))).className = "badge warn";
                    }
                    int passed = (int) num(arReady, "milestones_passed");
                    int total = (int) num(arReady, "milestones_total");
                    if (total > 0) {
                        add(candHead, "span", passed + "/" + total).className = "rel-pipe-ms-ratio";
                        progress(cand, passed, total);
                    }
                }

                // Collapsible per-stage verification items directly on the stage node
                JSONObject gateRow = activeRow != null ? activeRow : liveRow;
                if (gateRow != null) {
                    JSONObject gr = obj(gateRow, "release");
                    List<JSONObject> stageGates = new ArrayList<>();
                    int gatePassed = 0;
                    for (JSONObject m : host.objects(gr, "test_schedule")) {
                        String mStage = str(m, "stage_id").trim();
                        boolean match = "__unassigned__".equals(pid)
                                ? mStage.isEmpty()
                                : (pid.equals(mStage) || (mStage.isEmpty() && pid.equals(str(gr, "project_id").trim())));
                        if (!match) continue;
                        stageGates.add(m);
                        String st = str(m, "status").trim();
                        if ("passed".equals(st) || "waived".equals(st)) gatePassed++;
                    }
                    if (!stageGates.isEmpty()) {
                        HTMLElement gateBox = add(node, "details", "");
                        gateBox.className = "rel-pipe-node-gates";
                        gateBox.addEventListener("click", evt -> evt.stopPropagation());
                        gateBox.addEventListener("toggle", evt -> DomGlobal.requestAnimationFrame(ts ->
                                drawPipelineEdges(canvas, edges, host.selectedGraphStage.isEmpty() ? "" : ("st:" + host.selectedGraphStage))));
                        HTMLElement gSum = add(gateBox, "summary", Labels.t("releases.stage.gatesSummary", "검증 항목 {0}개 ({1}/{0})", stageGates.size(), gatePassed));
                        gSum.className = "rel-pipe-node-gates-sum";
                        HTMLElement gList = add(gateBox, "ul", "");
                        gList.className = "rel-pipe-node-gate-list";
                        boolean stageLockedNode = !blockingUps.isEmpty();
                        String grState = str(gr, "state").trim();
                        boolean grFinalized = "deployed".equals(grState) || "rolled_back".equals(grState) || "aborted".equals(grState);
                        for (JSONObject gm : stageGates) {
                            HTMLElement li = add(gList, "li", "");
                            li.className = "rel-pipe-node-gate-item";
                            String gst = str(gm, "status").trim();
                            boolean gmManual = str(gm, "workflow").isEmpty() && str(gm, "script").isEmpty();
                            if (!stageLockedNode && !grFinalized && gmManual && (gst.isEmpty() || "pending".equals(gst))) {
                                gst = "running";
                            }
                            String gTone = stageLockedNode ? "locked"
                                    : (("passed".equals(gst) || "waived".equals(gst)) ? "done"
                                    : ("failed".equals(gst) ? "error"
                                    : ("running".equals(gst) ? "active" : "warn")));
                            String gLbl = stageLockedNode ? Labels.t("releases.stage.waitingUpstreamShort", "선행 대기")
                                    : ("passed".equals(gst) ? Labels.t("releases.gate.passedShort", "통과")
                                    : ("waived".equals(gst) ? Labels.t("releases.gate.waivedShort", "면제")
                                    : ("failed".equals(gst) ? Labels.t("releases.s028", "실패")
                                    : ("running".equals(gst) ? Labels.t("releases.s025", "진행 중") : Labels.t("releases.s029", "대기")))));
                            add(li, "span", "").className = "rel-pipe-gate-dot tone-" + gTone;
                            String gTitle = str(gm, "title").trim();
                            if (gTitle.isEmpty()) gTitle = str(gm, "milestone_id").trim();
                            add(li, "span", gTitle).className = "rel-pipe-gate-name";
                            add(li, "span", gLbl).className = "rel-pipe-gate-st tone-" + gTone;
                        }
                    }
                }

                // Micro action footer on stage node (deploy when ready, or quick approval CTA on unlocked prod stage)
                if (!"__unassigned__".equals(pid) && activeRow != null && blockingUps.isEmpty()) {
                    JSONObject ar = obj(activeRow, "release");
                    JSONObject arReady = host.stageReadinessFor(activeRow, pid);
                    String arId = str(ar, "release_id");
                    String arState = str(ar, "state");
                    boolean arInFlight = "deploying".equals(arState) || "rolling_back".equals(arState);
                    boolean arFinal = "released".equals(arState) || "rolled_back".equals(arState) || "rollback_failed".equals(arState) || host.isStageReleased(ar, pid);
                    boolean isProdNode = "production".equals(env) || "prod".equals(env);
                    boolean arApprovalReq = bool(activeRow, "deploy_approval_requested");
                    boolean arApprovalApproved = bool(activeRow, "deploy_approval_approved");
                    if (canManage && bool(arReady, "ready")) {
                        HTMLElement foot = add(node, "div", "");
                        foot.className = "rel-pipe-node-actions";
                        String arLabel = host.formatReleaseLabel(arId, str(ar, "version")) + " [" + stageName + "]";
                        HTMLElement depBtn = add(foot, "button", Labels.t("releases.gate.deployStageShort", "이 스테이지 배포"));
                        depBtn.setAttribute("type", "button");
                        depBtn.className = "rel-pipe-mini-btn is-promote";
                        depBtn.addEventListener("click", evt -> {
                            evt.stopPropagation();
                            Host.deployReleaseStage(arId, arLabel, pid);
                        });
                    } else if (isProdNode && !arInFlight && !arFinal && arApprovalApproved) {
                        HTMLElement foot = add(node, "div", "");
                        foot.className = "rel-pipe-node-actions";
                        HTMLElement checkBtn = add(foot, "button", Labels.t("releases.gate.checkGatesShort", "잔여 관문 확인"));
                        checkBtn.setAttribute("type", "button");
                        checkBtn.className = "rel-pipe-mini-btn";
                        checkBtn.addEventListener("click", evt -> {
                            evt.stopPropagation();
                            HTMLElement nodeEl = stageNodes.get(pid);
                            if (nodeEl != null) nodeEl.click();
                        });
                    } else if (isProdNode && !arInFlight && !arFinal && arApprovalReq) {
                        HTMLElement foot = add(node, "div", "");
                        foot.className = "rel-pipe-node-actions";
                        HTMLElement inboxBtn = add(foot, "button", Labels.t("releases.gate.goInboxShort", "수신함 승인 확인"));
                        inboxBtn.setAttribute("type", "button");
                        inboxBtn.className = "rel-pipe-mini-btn is-approval";
                        inboxBtn.addEventListener("click", evt -> {
                            evt.stopPropagation();
                            Host.go("/inbox");
                        });
                    } else if (canManage && isProdNode && !arInFlight && !arFinal && !arApprovalReq) {
                        JSONObject arDep = obj(ar, "deployment");
                        String defSha = arDep == null ? "" : str(arDep, "candidate_sha");
                        HTMLElement foot = add(node, "div", "");
                        foot.className = "rel-pipe-node-actions";
                        final String reqSha = defSha;
                        HTMLElement reqBtn = add(foot, "button", Labels.t("releases.gate.requestShort", "배포 승인 요청"));
                        reqBtn.setAttribute("type", "button");
                        reqBtn.className = "rel-pipe-mini-btn is-approval";
                        reqBtn.addEventListener("click", evt -> {
                            evt.stopPropagation();
                            Host.requestReleaseDeploy(arId, "", reqSha);
                        });
                    }
                }
            }
        }

        // Populate top-of-pipeline Production Gate CTA banner for unlocked production stages
        for (String pid : stageDepth.keySet()) {
            if ("__unassigned__".equals(pid)) continue;
            JSONObject proj = stageById.get(pid);
            if (proj == null) continue;
            String pEnv = str(proj, "default_environment").trim();
            if (!"production".equals(pEnv) && !"prod".equals(pEnv)) continue;
            List<JSONObject> pRows = stageReleases.get(pid);
            JSONObject activeRow = host.findFirstPendingForStage(pRows, pid, archivedIds);
            if (activeRow == null) continue;
            JSONObject ar = obj(activeRow, "release");
            if (ar == null) continue;
            String arState = str(ar, "state");
            if ("released".equals(arState) || "rolled_back".equals(arState) || "rollback_failed".equals(arState)
                    || "deploying".equals(arState) || "rolling_back".equals(arState) || host.isStageReleased(ar, pid)) {
                continue;
            }
            if (!host.pendingUpstreamStages(ar, pid, proj).isEmpty()) continue;

            JSONObject arReady = host.stageReadinessFor(activeRow, pid);
            String arId = str(ar, "release_id");
            String arVer = str(ar, "version");
            String stageName = !str(proj, "name").isEmpty() ? str(proj, "name") : pid;
            String relDisplay = host.formatReleaseLabel(arId, arVer);
            boolean isReady = bool(arReady, "ready");
            boolean approvalReq = bool(activeRow, "deploy_approval_requested");
            boolean approvalApproved = bool(activeRow, "deploy_approval_approved");
            boolean approvalPending = approvalReq && !approvalApproved;
            int msPassed = (int) num(arReady, "milestones_passed");
            int msTotal = (int) num(arReady, "milestones_total");

            if (!canManage && !approvalReq && !approvalApproved) continue;

            String bannerTone = isReady ? "done" : (approvalPending ? "active" : "warn");
            HTMLElement banner = add(gateCtaSlot, "div", "");
            banner.className = "rel-pipe-gate-cta tone-" + bannerTone;
            banner.setAttribute("data-gate-stage", pid);
            banner.setAttribute("data-gate-release", arId);

            HTMLElement info = add(banner, "div", "");
            info.className = "rel-pipe-gate-cta-info";
            HTMLElement headline = add(info, "div", "");
            headline.className = "rel-pipe-gate-cta-title";
            Icons.inline(headline, isReady ? Icons.ROCKET_SOLID : (approvalPending ? Icons.SHIELD_CHECK : Icons.TRIANGLE_EXCLAMATION));
            String titleKey = isReady
                    ? Labels.t("releases.gateCta.readyTitle", "운영 배포 승인 완료 · 배포 실행 가능")
                    : (approvalApproved
                            ? Labels.t("releases.gateCta.approvedBlockedTitle", "운영 배포 승인 완료 · 잔여 관문 미통과")
                            : (approvalPending
                                    ? Labels.t("releases.gateCta.pendingTitle", "운영 배포 승인 대기 중")
                                    : Labels.t("releases.gateCta.requestTitle", "운영 배포 승인 요청 필요")));
            add(headline, "strong", titleKey);
            add(headline, "span", stageName).className = "badge " + bannerTone;

            String ctaMetaText = relDisplay + (msTotal > 0 ? " · " + msPassed + "/" + msTotal : "");
            if (!isReady && approvalApproved && arReady != null) {
                List<JSONValue> blockers = values(arReady, "blockers");
                if (!blockers.isEmpty() && blockers.get(0).isString() != null) {
                    String firstBlocker = blockers.get(0).isString().stringValue().trim();
                    if (!firstBlocker.isEmpty()) {
                        ctaMetaText = ctaMetaText + " · " + firstBlocker;
                    }
                }
            }
            add(info, "p", ctaMetaText).className = "rel-pipe-gate-cta-sub";

            HTMLElement actions = add(banner, "div", "");
            actions.className = "rel-pipe-gate-cta-actions";
            if (isReady && canManage) {
                String arLabel = relDisplay + " [" + stageName + "]";
                HTMLElement btn = actionWithIcon(actions, Labels.t("releases.gateCta.deployBtn", "운영 배포 실행"), () ->
                        Host.deployReleaseStage(arId, arLabel, pid), true, Icons.ROCKET_SOLID, false);
                btn.id = "release-gate-cta-deploy";
            } else if (approvalApproved) {
                if (!pid.equals(host.selectedGraphStage)) {
                    HTMLElement btn = actionWithIcon(actions, Labels.t("releases.gate.checkGatesShort", "잔여 관문 확인"), () -> {
                        HTMLElement nodeEl = stageNodes.get(pid);
                        if (nodeEl != null) nodeEl.click();
                    }, true, Icons.ARROW_RIGHT, false);
                    btn.id = "release-gate-cta-gates";
                }
            } else if (approvalPending) {
                HTMLElement btn = actionWithIcon(actions, Labels.t("releases.gateCta.inboxBtn", "수신함에서 배포 승인 확인"), () ->
                        Host.go("/inbox"), true, Icons.SHIELD_CHECK, false);
                btn.id = "release-gate-cta-inbox";
            } else if (canManage) {
                JSONObject arDep = obj(ar, "deployment");
                String defSha = arDep == null ? "" : str(arDep, "candidate_sha");
                final String reqSha = defSha;
                HTMLElement reqBtn = actionWithIcon(actions, Labels.t("releases.gateCta.requestBtn", "운영 배포 승인 요청"), () -> {
                    Host.requestReleaseDeploy(arId, "", reqSha);
                }, true, Icons.ROCKET_SOLID, false);
                reqBtn.id = "release-gate-cta-request";
            }
            if (!pid.equals(host.selectedGraphStage) && !approvalApproved) {
                actionWithIcon(actions, Labels.t("releases.gateCta.openStageBtn", "운영 스테이지 보기"), () -> {
                    HTMLElement nodeEl = stageNodes.get(pid);
                    if (nodeEl != null) nodeEl.click();
                }, false, Icons.ARROW_RIGHT, false);
            }
            break;
        }

        final String selectedNodeId = host.selectedGraphStage.isEmpty() ? "" : ("st:" + host.selectedGraphStage);
        DomGlobal.requestAnimationFrame(ts -> drawPipelineEdges(canvas, edges, selectedNodeId));
        SubscriptionBag.forCurrentPage().add(Observable.fromEvent(DomGlobal.window, "resize")
                .debounceTime(90)
                .subscribe(evt -> {
                    if (canvas.isConnected) {
                        drawPipelineEdges(canvas, edges, host.selectedGraphStage.isEmpty() ? "" : ("st:" + host.selectedGraphStage));
                    }
                }));
        }, projects, host.releaseGraphSignature(releases), payload.get("repo_heads"), canManage, host.showArchivedReleases, host.selectedGraphStage, new ArrayList<>(archivedIds));

        // Selected Stage Detail Panel as an independent panelAt("releases-detail") so
        // unrelated releases or repo_heads updates never rebuild the active detail card.
        refreshDetail[0] = () -> {
            if (host.selectedGraphStage.isEmpty() || !stageReleases.containsKey(host.selectedGraphStage)) {
                panelAt(detailHost, "releases-detail", () -> {
                    HTMLElement emptyBox = add(root(), "div", "");
                    emptyBox.className = "rel-pipe-detail-empty-slot";
                }, "empty");
                return;
            }
            JSONObject selProj = stageById.get(host.selectedGraphStage);
            List<JSONObject> selRows = stageReleases.get(host.selectedGraphStage);
            JSONObject selectedRow = null;
            if (!selRows.isEmpty()) {
                if (!host.selectedGraphReleaseId.isEmpty()) {
                    for (JSONObject row : selRows) {
                        if (host.selectedGraphReleaseId.equals(str(obj(row, "release"), "release_id"))) {
                            selectedRow = row;
                            break;
                        }
                    }
                }
                if (selectedRow == null) {
                    selectedRow = host.findFirstActive(selRows, archivedIds);
                    if (selectedRow == null) selectedRow = selRows.get(0);
                    host.selectedGraphReleaseId = str(obj(selectedRow, "release"), "release_id");
                }
            }
            final JSONObject finalSelectedRow = selectedRow;
            String selectedRelId = finalSelectedRow == null ? "" : str(obj(finalSelectedRow, "release"), "release_id");
            JSONArray chipsSig = new JSONArray();
            for (JSONObject r : selRows) {
                JSONObject relObj = obj(r, "release");
                if (relObj != null) {
                    chipsSig.set(chipsSig.size(), fields(relObj, "release_id", "version", "state"));
                }
            }

            panelAt(detailHost, "releases-detail", () -> {
                if (selRows.isEmpty() && finalArchivedCount > 0 && !host.showArchivedReleases) {
                    HTMLElement emptyBox = add(root(), "div", "");
                    emptyBox.className = "rel-pipe-detail-empty-slot";
                    return;
                }
                HTMLElement detailBox = add(root(), "div", "");
                boolean stageChanged = !lastDetailStage.isEmpty() && !lastDetailStage.equals(host.selectedGraphStage);
                lastDetailStage = host.selectedGraphStage;
                detailBox.className = stageChanged ? "rel-pipe-detail is-entering" : "rel-pipe-detail";

                HTMLElement detailHead = add(detailBox, "div", "");
                detailHead.className = "rel-pipe-detail-head";
                String selTitle = "__unassigned__".equals(host.selectedGraphStage)
                        ? Labels.t("releases.graph.unassignedStage", "미지정 배포 스테이지")
                        : (selProj != null && !str(selProj, "name").isEmpty() ? str(selProj, "name") : host.selectedGraphStage);
                HTMLElement dhLeft = add(detailHead, "div", "");
                dhLeft.className = "rel-pipe-detail-title";
                add(dhLeft, "h3", selTitle);
                if (selProj != null) {
                    String repo = str(selProj, "repo_id");
                    String br = str(selProj, "default_branch");
                    if (!repo.isEmpty()) add(dhLeft, "span", repo + (br.isEmpty() ? "" : " / " + br)).className = "badge neutral";
                }
                if (selRows.isEmpty()) {
                    HTMLElement emptyNote = add(detailBox, "p", Labels.t("releases.stage.noReleasesHint", "이 스테이지에 등록된 릴리즈가 아직 없습니다. 상단의 새 릴리즈 계획 패널에서 릴리즈를 등록해 보세요."));
                    emptyNote.className = "rel-pipe-detail-empty";
                    return;
                }
                if ("__unassigned__".equals(host.selectedGraphStage)) {
                    List<String> finUnassigned = new ArrayList<>();
                    for (JSONObject ur : selRows) {
                        JSONObject urRel = obj(ur, "release");
                        String ust = str(urRel, "state");
                        if ("released".equals(ust) || "rolled_back".equals(ust)) {
                            finUnassigned.add(str(urRel, "release_id"));
                        }
                    }
                    if (finUnassigned.size() > 1) {
                        action(detailHead, Labels.t("releases.archive.allUnassignedFinalized", "종료된 미지정 릴리즈 {0}건 모두 아카이브", finUnassigned.size()),
                                () -> host.archiveReleasesBatch(finUnassigned), false);
                    }
                }

                if (selRows.size() > 1) {
                    final int maxChipCount = 3;
                    List<JSONObject> chipRows = new ArrayList<>();
                    List<JSONObject> dropdownRows = new ArrayList<>();
                    for (int ri = 0; ri < selRows.size(); ri++) {
                        if (ri < maxChipCount) {
                            chipRows.add(selRows.get(ri));
                        } else {
                            dropdownRows.add(selRows.get(ri));
                        }
                    }
                    HTMLElement strip = add(detailBox, "div", "");
                    strip.className = "rel-pipe-cand-strip";
                    java.util.function.Consumer<JSONObject> appendPill = row -> {
                        JSONObject r = obj(row, "release");
                        String rid = str(r, "release_id");
                        String ver = str(r, "version");
                        String st = str(r, "state");
                        String pillStage = "__unassigned__".equals(host.selectedGraphStage) ? "" : host.selectedGraphStage;
                        boolean pillStageDone = !pillStage.isEmpty() && host.isStageReleased(r, pillStage);
                        List<String> pillBlockedUps = pillStage.isEmpty() ? new ArrayList<>() : host.pendingUpstreamStages(r, pillStage, stageById.get(pillStage));
                        boolean pillReady = bool(host.stageReadinessFor(row, pillStage), "ready");
                        boolean active = rid.equals(host.selectedGraphReleaseId);
                        HTMLElement pill = add(strip, "button", "");
                        pill.setAttribute("type", "button");
                        pill.className = "rel-pipe-cand-pill" + (active ? " is-selected" : "");
                        add(pill, "strong", ver.isEmpty() ? rid : ver);
                        add(pill, "span", rid).className = "rel-pipe-cand-id";
                        String pillLabel;
                        String pillTone;
                        if ("rolled_back".equals(st) || "rollback_failed".equals(st)) {
                            pillLabel = host.releaseStateLabel(st);
                            pillTone = "error";
                        } else if (pillStageDone || "released".equals(st)) {
                            pillLabel = Labels.t("releases.s053", "배포 완료");
                            pillTone = "done";
                        } else if (!pillBlockedUps.isEmpty()) {
                            pillLabel = Labels.t("releases.stage.waitingUpstreamShort", "선행 대기");
                            pillTone = "warn";
                        } else if (host.stageHasFailedGate(r, pillStage)) {
                            pillLabel = Labels.t("releases.stage.verifyFailed", "검증 실패");
                            pillTone = "error";
                        } else if (pillReady) {
                            pillLabel = Labels.t("releases.s039", "배포 준비");
                            pillTone = "active";
                        } else {
                            pillLabel = Labels.t("releases.stage.verifyingShort", "검증 중");
                            pillTone = "warn";
                        }
                        add(pill, "span", pillLabel).className = "badge " + pillTone;
                        pill.addEventListener("click", evt -> {
                            if (rid.equals(host.selectedGraphReleaseId) && !host.releaseScopeAll) return;
                            host.selectGraphRelease(rid);
                            host.setReleaseScope(rid, false, true);
                        });
                    };
                    for (JSONObject row : chipRows) appendPill.accept(row);
                    if (!dropdownRows.isEmpty()) {
                        boolean selectedInDropdown = false;
                        for (JSONObject dr : dropdownRows) {
                            if (host.selectedGraphReleaseId.equals(str(obj(dr, "release"), "release_id"))) {
                                selectedInDropdown = true;
                                break;
                            }
                        }
                        HTMLElement histSel = add(strip, "md-outlined-select", "");
                        histSel.className = "rel-pipe-history-select" + (selectedInDropdown ? " is-selected" : "");
                        String histLbl = Labels.t("releases.graph.historySelect", "이전 릴리즈 선택");
                        histSel.setAttribute("label", histLbl);
                        histSel.setAttribute("aria-label", histLbl);
                        MilestoneDetailModal.mdSelectOption(
                                histSel,
                                "",
                                Labels.t("releases.graph.historyPlaceholder", "이전 릴리즈 ") + dropdownRows.size() + Labels.t("releases.s034", "건") + "…",
                                !selectedInDropdown
                        );
                        for (JSONObject dr : dropdownRows) {
                            JSONObject r = obj(dr, "release");
                            String rid = str(r, "release_id");
                            String ver = str(r, "version");
                            String optLabel = (ver.isEmpty() ? rid : ver + " · " + rid) + " (" + host.releaseStateLabel(str(r, "state")) + ")";
                            MilestoneDetailModal.mdSelectOption(histSel, rid, optLabel, rid.equals(host.selectedGraphReleaseId));
                        }
                        histSel.addEventListener("change", evt -> {
                            String nextId = fieldValue(histSel);
                            if (nextId != null && !nextId.isEmpty() && (!nextId.equals(host.selectedGraphReleaseId) || host.releaseScopeAll)) {
                                host.setReleaseScope(nextId, false, true);
                            }
                        });
                    }
                }

                HTMLElement cardHost = add(detailBox, "div", "");
                cardHost.className = "rel-pipe-detail-card-host";
                host.renderReleaseDetailCard(cardHost, finalSelectedRow, cases, stageById, canManage, canRevert, archivedIds);
            }, host.selectedGraphStage, selProj, finalSelectedRow, chipsSig, host.caseIdsSignature(cases), canManage, canRevert, host.showArchivedReleases, archivedIds.contains(selectedRelId));
        };
        refreshDetail[0].run();
    }


    void drawPipelineEdges(HTMLElement canvas, List<String[]> edges, String selectedNodeId) {
        if (canvas == null || !canvas.isConnected) return;
        Element oldSvg = canvas.querySelector("svg.rel-pipe-edges");
        if (oldSvg != null) oldSvg.remove();
        if (edges == null || edges.isEmpty()) return;

        DOMRect cr = canvas.getBoundingClientRect();
        double w = Math.max(canvas.scrollWidth, cr.width);
        double h = Math.max(canvas.scrollHeight, cr.height);
        String ns = "http://www.w3.org/2000/svg";
        Element svg = DomGlobal.document.createElementNS(ns, "svg");
        svg.setAttribute("class", "rel-pipe-edges");
        svg.setAttribute("width", String.valueOf((int) Math.ceil(w)));
        svg.setAttribute("height", String.valueOf((int) Math.ceil(h)));
        svg.setAttribute("viewBox", "0 0 " + (int) Math.ceil(w) + " " + (int) Math.ceil(h));

        Element defs = DomGlobal.document.createElementNS(ns, "defs");
        for (String kind : new String[]{"default", "active"}) {
            Element marker = DomGlobal.document.createElementNS(ns, "marker");
            marker.setAttribute("id", "rel-pipe-arrow-" + kind);
            marker.setAttribute("viewBox", "0 0 10 10");
            marker.setAttribute("refX", "7.5");
            marker.setAttribute("refY", "5");
            marker.setAttribute("markerWidth", "6");
            marker.setAttribute("markerHeight", "6");
            marker.setAttribute("orient", "auto");
            Element arrow = DomGlobal.document.createElementNS(ns, "path");
            arrow.setAttribute("d", "M 0 1 L 10 5 L 0 9 z");
            arrow.setAttribute("class", "rel-pipe-arrow-" + kind);
            marker.appendChild(arrow);
            defs.appendChild(marker);
        }
        svg.appendChild(defs);

        boolean verticalViewport = DomGlobal.window.innerWidth <= 768;
        int verticalBypassIdx = 0;
        for (String[] edge : edges) {
            Element fromEl = canvas.querySelector("[data-node-id=\"" + edge[0] + "\"]");
            Element toEl = canvas.querySelector("[data-node-id=\"" + edge[1] + "\"]");
            if (fromEl == null || toEl == null) continue;
            DOMRect fr = fromEl.getBoundingClientRect();
            DOMRect tr = toEl.getBoundingClientRect();
            boolean isVertical = verticalViewport || tr.top >= fr.bottom - 4;
            String d;
            if (isVertical) {
                double x1 = (fr.left - cr.left) + fr.width / 2.0 + canvas.scrollLeft;
                double y1 = (fr.bottom - cr.top) + canvas.scrollTop;
                double x2 = (tr.left - cr.left) + tr.width / 2.0 + canvas.scrollLeft;
                double y2 = (tr.top - cr.top) + canvas.scrollTop - 4;
                double gapY = y2 - y1;
                if (gapY > 96) {
                    double rx1 = (fr.right - cr.left) + canvas.scrollLeft;
                    double ry1 = (fr.top - cr.top) + fr.height / 2.0 + canvas.scrollTop;
                    double rx2 = (tr.right - cr.left) + canvas.scrollLeft + 4;
                    double ry2 = (tr.top - cr.top) + tr.height / 2.0 + canvas.scrollTop;
                    double gutterX = Math.max(rx1, rx2) + 12 + (verticalBypassIdx * 8);
                    verticalBypassIdx++;
                    d = "M " + Math.round(rx1) + " " + Math.round(ry1)
                            + " C " + Math.round(gutterX) + " " + Math.round(ry1)
                            + ", " + Math.round(gutterX) + " " + Math.round(ry2)
                            + ", " + Math.round(rx2) + " " + Math.round(ry2);
                } else {
                    double dy = Math.max(10, Math.min(28, Math.abs(gapY) * 0.45));
                    d = "M " + Math.round(x1) + " " + Math.round(y1)
                            + " C " + Math.round(x1) + " " + Math.round(y1 + dy)
                            + ", " + Math.round(x2) + " " + Math.round(y2 - dy)
                            + ", " + Math.round(x2) + " " + Math.round(y2);
                }
            } else {
                double x1 = (fr.right - cr.left) + canvas.scrollLeft;
                double y1 = (fr.top - cr.top) + fr.height / 2.0 + canvas.scrollTop;
                double x2 = (tr.left - cr.left) + canvas.scrollLeft - 4;
                double y2 = (tr.top - cr.top) + tr.height / 2.0 + canvas.scrollTop;
                double spanX = Math.max(12, Math.abs(x2 - x1));
                double spanY = y2 - y1;
                double dx = Math.min(spanX * 0.55, Math.max(14, spanX * 0.45));
                double bendY = Math.abs(spanY) > spanX * 1.1 ? spanY * 0.22 : 0;
                d = "M " + Math.round(x1) + " " + Math.round(y1)
                        + " C " + Math.round(x1 + dx) + " " + Math.round(y1 + bendY)
                        + ", " + Math.round(x2 - dx) + " " + Math.round(y2 - bendY)
                        + ", " + Math.round(x2) + " " + Math.round(y2);
            }
            boolean highlighted = !selectedNodeId.isEmpty() && (selectedNodeId.equals(edge[0]) || selectedNodeId.equals(edge[1]));
            Element path = DomGlobal.document.createElementNS(ns, "path");
            path.setAttribute("d", d);
            path.setAttribute("class", "rel-pipe-edge" + (highlighted ? " is-highlighted" : ""));
            path.setAttribute("marker-end", "url(#rel-pipe-arrow-" + (highlighted ? "active" : "default") + ")");
            svg.appendChild(path);
        }
        canvas.insertBefore(svg, canvas.firstChild);
    }

    private static boolean hasEdge(Set<String> seenEdges, String from, String to) {
        if (from == null || from.isEmpty() || to == null || to.isEmpty()) return false;
        return seenEdges.contains(from + "->" + to);
    }

    private static void addUniqueEdge(List<FlowGraph.Edge> edges, Set<String> seenEdges, String from, String to, String style, String label) {
        if (from == null || from.isEmpty() || to == null || to.isEmpty() || from.equals(to)) return;
        if (seenEdges.add(from + "->" + to)) {
            edges.add(new FlowGraph.Edge(from, to, style, label));
        }
    }
}
