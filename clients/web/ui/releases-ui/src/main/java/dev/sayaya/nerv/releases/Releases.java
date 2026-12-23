package dev.sayaya.nerv.releases;

import dev.sayaya.nerv.components.Icons;
import dev.sayaya.nerv.components.Labels;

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

public class Releases implements EntryPoint {
    String activeTab = "board";
    String selectedProjectId = "";
    final Set<String> selectedTargetIds = new LinkedHashSet<>();
    final Map<String, String> planStageStrategies = new LinkedHashMap<>();
    boolean planOpen = false;
    boolean advancedOpen = false;
    boolean showArchivedReleases = false;
    final Set<String> serverArchivedReleases = new LinkedHashSet<>();
    boolean showFinalizedMilestones = false;
    String editingReleaseId = "";
    String hydratedEditReleaseId = "";
    String draftRelId = "";
    String draftRelVersion = "";
    String draftRelTitle = "";
    String draftRelSha = "";
    String draftRelDate = "";
    String draftRelRollback = "";
    final Set<String> selectedCases = new LinkedHashSet<>();

    void clearReleaseDraftInputs() {
        draftRelId = "";
        draftRelVersion = "";
        draftRelTitle = "";
        draftRelSha = "";
        draftRelDate = "";
        draftRelRollback = "";
    }
    String selectedRepo = "";
    String selectedGraphStage = "";
    String selectedGraphReleaseId = "";
    boolean archiveReleasesOpen = false;
    String archiveReleaseQuery = "";
    final List<ReleasePlanForm.CustomGateDraft> customPlanGates = new ArrayList<>();
    String lastSource = "";
    String lastDetail = "";
    final ReleaseProjects projectManager = new ReleaseProjects(
            () -> { if (!lastSource.isEmpty()) render(lastSource, lastDetail); },
            this::startReleaseForProject
    );
    final ReleasePlanForm planForm = new ReleasePlanForm(this);
    final MilestoneDetailModal milestoneModal = new MilestoneDetailModal(this);
    final MilestoneKanban milestoneKanban = new MilestoneKanban(this, milestoneModal);
    final ReleasePipelineGraph pipelineGraph = new ReleasePipelineGraph(this);

    void startReleaseForProject(String projectId) {
        selectedProjectId = projectId == null ? "" : projectId.trim();
        selectedTargetIds.clear();
        if (!selectedProjectId.isEmpty()) selectedTargetIds.add(selectedProjectId);
        editingReleaseId = "";
        hydratedEditReleaseId = "";
        planOpen = true;
        Host.go("/releases/new");
    }

    Set<String> loadArchivedReleases() {
        Set<String> out = new LinkedHashSet<>(serverArchivedReleases);
        try {
            Storage store = Storage.getLocalStorageIfSupported();
            String raw = store == null ? null : store.getItem("nerv.archivedReleases");
            if (raw != null && !raw.trim().isEmpty()) {
                for (String s : raw.split(",")) {
                    String t = s.trim();
                    if (!t.isEmpty()) out.add(t);
                }
            }
        } catch (Exception ignored) {}
        return out;
    }

    void setReleaseArchived(String relId, boolean archived) {
        if (relId == null || relId.trim().isEmpty()) return;
        String clean = relId.trim();
        Set<String> cur = loadArchivedReleases();
        if (archived) {
            cur.add(clean);
            serverArchivedReleases.add(clean);
            if (clean.equals(selectedGraphReleaseId)) selectedGraphReleaseId = "";
            showArchivedReleases = false;
        } else {
            cur.remove(clean);
            serverArchivedReleases.remove(clean);
        }
        try {
            Storage store = Storage.getLocalStorageIfSupported();
            if (store != null) store.setItem("nerv.archivedReleases", String.join(",", cur));
        } catch (Exception ignored) {}
        Host.archiveRelease(clean, archived);
        if (!lastSource.isEmpty()) render(lastSource, lastDetail);
    }

    void archiveReleasesBatch(List<String> relIdsToArchive) {
        if (relIdsToArchive == null || relIdsToArchive.isEmpty()) return;
        List<String> cleanIds = new ArrayList<>();
        for (String id : relIdsToArchive) {
            if (id != null && !id.trim().isEmpty()) {
                String clean = id.trim();
                if (!cleanIds.contains(clean)) {
                    cleanIds.add(clean);
                }
            }
        }
        if (cleanIds.isEmpty()) return;
        if (cleanIds.size() == 1) {
            setReleaseArchived(cleanIds.get(0), true);
            return;
        }
        Host.archiveReleasesBatch(String.join(",", cleanIds));
    }

    String releaseGraphSignature(List<JSONObject> releases) {
        JSONArray out = new JSONArray();
        int idx = 0;
        for (JSONObject row : releases) {
            JSONObject item = new JSONObject();
            JSONObject r = obj(row, "release");
            if (r != null) {
                JSONObject rs = new JSONObject();
                for (String k : new String[]{"release_id", "version", "title", "state", "project_id", "stages", "target_ids",
                        "stage_states", "stage_upstreams", "deployment", "release_date", "freeze_date", "included_cases", "included_issues"}) {
                    if (r.get(k) != null) rs.put(k, r.get(k));
                }
                JSONArray ms = new JSONArray();
                int mi = 0;
                for (JSONValue mv : values(r, "test_schedule")) {
                    if (mv.isObject() == null) continue;
                    JSONObject m = mv.isObject();
                    JSONObject mSig = new JSONObject();
                    for (String mk : new String[]{"milestone_id", "stage_id", "title", "status", "workflow"}) {
                        if (m.get(mk) != null) mSig.put(mk, m.get(mk));
                    }
                    ms.set(mi++, mSig);
                }
                rs.put("test_schedule", ms);
                item.put("release", rs);
            }
            for (String k : new String[]{"stage_readiness", "readiness", "deploy_approval_requested", "deploy_approval_approved", "ci_report", "pr_report", "gitops_report", "canary_report", "published_docs", "approved_waive_decisions"}) {
                if (row.get(k) != null) item.put(k, row.get(k));
            }
            out.set(idx++, item);
        }
        return out.toString();
    }

    String traceReleaseSignature(List<JSONObject> releases) {
        JSONArray out = new JSONArray();
        int idx = 0;
        for (JSONObject row : releases) {
            JSONObject r = obj(row, "release");
            if (r == null) continue;
            JSONObject rs = new JSONObject();
            for (String k : new String[]{"release_id", "version", "state", "included_cases", "included_issues"}) {
                if (r.get(k) != null) rs.put(k, r.get(k));
            }
            out.set(idx++, rs);
        }
        return out.toString();
    }

    String caseIdsSignature(List<JSONObject> cases) {
        JSONArray out = new JSONArray();
        int idx = 0;
        for (JSONObject c : cases) {
            out.set(idx++, new JSONString(str(c, "case_id")));
        }
        return out.toString();
    }

    String planCasesSignature(List<JSONObject> cases) {
        JSONArray out = new JSONArray();
        int idx = 0;
        for (JSONObject c : cases) {
            JSONObject item = new JSONObject();
            for (String k : new String[]{"case_id", "goal", "state", "repo_id", "archived", "released", "aborted"}) {
                if (c.get(k) != null) item.put(k, c.get(k));
            }
            out.set(idx++, item);
        }
        return out.toString();
    }

    String planIssuesSignature(List<JSONObject> issues) {
        JSONArray out = new JSONArray();
        int idx = 0;
        for (JSONObject iss : issues) {
            JSONObject item = new JSONObject();
            for (String k : new String[]{"issue_id", "title", "status", "severity", "active_case_id", "target_release_id"}) {
                if (iss.get(k) != null) item.put(k, iss.get(k));
            }
            out.set(idx++, item);
        }
        return out.toString();
    }

    public void onModuleLoad() { Host.register("releases", this::render); }

    int countVisibleReleases(List<JSONObject> releases) {
        if (showArchivedReleases) return releases.size();
        Set<String> archivedIds = loadArchivedReleases();
        int count = 0;
        for (JSONObject row : releases) {
            JSONObject r = obj(row, "release");
            if (r == null) continue;
            if (archivedIds.contains(str(r, "release_id"))) continue;
            count++;
        }
        return count;
    }

    void render(String source, String detail) {
        lastSource = source;
        lastDetail = detail == null ? "" : detail;
        JSONObject payload = parse(source);
        List<JSONObject> releases = objects(payload, "releases");
        List<JSONObject> issues = objects(payload, "issues");
        List<JSONObject> feedbacks = objects(payload, "feedbacks");
        List<JSONObject> cases = objects(payload, "cases");
        List<JSONObject> projects = objects(payload, "projects");
        List<JSONObject> connectorCI = objects(payload, "connector_ci");
        boolean hasConnectorCI = bool(payload, "has_connector_ci");

        serverArchivedReleases.clear();
        for (JSONObject row : releases) {
            JSONObject r = obj(row, "release");
            if (r != null && bool(row, "archived")) {
                String rid = str(r, "release_id").trim();
                if (!rid.isEmpty()) serverArchivedReleases.add(rid);
            }
        }
        boolean canManageTargets = Host.canManage() || bool(payload, "can_manage_workspace_targets");
        boolean canPlan = Host.canManage() || bool(payload, "can_plan_workspace_release");

        // Parse sub-routes under /releases:
        // "" -> board, "new" -> release_new, "<id>/edit" -> release_edit,
        // "stages" -> stages list, "stages/new" -> stage_new, "stages/<id>" -> stage_edit
        String trimmedDetail = lastDetail.trim();
        while (trimmedDetail.endsWith("/")) {
            trimmedDetail = trimmedDetail.substring(0, trimmedDetail.length() - 1);
        }

        if ("stages/new".equals(trimmedDetail)) {
            MilestoneDetailModal.closeModalSilently();
            activeTab = "projects";
            panel("stage-form", () -> projectManager.renderFormPage(payload, projects, "new"),
                    projects, payload.get("connectors"), payload.get("repo_heads"), payload.get("seat_ids"), canManageTargets,
                    projectManager.draftRepoId());
            return;
        }
        if (trimmedDetail.startsWith("stages/")) {
            MilestoneDetailModal.closeModalSilently();
            activeTab = "projects";
            String stageId = URL.decodePathSegment(trimmedDetail.substring(7));
            panel("stage-form", () -> projectManager.renderFormPage(payload, projects, stageId),
                    projects, payload.get("connectors"), payload.get("repo_heads"), payload.get("seat_ids"), canManageTargets,
                    stageId);
            return;
        }
        if ("stages".equals(trimmedDetail)) {
            MilestoneDetailModal.closeModalSilently();
            activeTab = "projects";
            int visibleRelCount = countVisibleReleases(releases);
            if (canManageTargets || !projects.isEmpty()) {
                panel("tabs", () -> renderTabBar(visibleRelCount, projects.size(), canPlan),
                        activeTab, visibleRelCount, projects.size(), canManageTargets, canPlan);
            }
            panel("projects", () -> projectManager.render(payload, projects),
                    projects, payload.get("connectors"), payload.get("repo_heads"), payload.get("seat_ids"), canManageTargets,
                    projectManager.validationCount());
            return;
        }

        // Prune selectedCases that no longer exist or are already released.
        Map<String, JSONObject> caseById = new LinkedHashMap<>();
        Set<String> archivedCaseIds = new LinkedHashSet<>();
        for (JSONObject c : cases) {
            String cid = str(c, "case_id");
            caseById.put(cid, c);
            if (bool(c, "archived")) archivedCaseIds.add(cid);
        }
        List<String> stale = new ArrayList<>();
        for (String cid : selectedCases) {
            JSONObject c = caseById.get(cid);
            if (c == null || bool(c, "released")) stale.add(cid);
        }
        selectedCases.removeAll(stale);
        recomputeSelectedRepo(caseById);

        boolean isReleaseNew = "new".equals(trimmedDetail);
        boolean isReleaseEdit = !trimmedDetail.isEmpty() && trimmedDetail.endsWith("/edit") && !trimmedDetail.startsWith("stages/");
        if (isReleaseNew || isReleaseEdit) {
            MilestoneDetailModal.closeModalSilently();
            activeTab = "board";
            if (isReleaseEdit) {
                String routeRelId = URL.decodePathSegment(trimmedDetail.substring(0, trimmedDetail.length() - 5));
                editingReleaseId = routeRelId;
                if (!routeRelId.equals(hydratedEditReleaseId)) {
                    hydratedEditReleaseId = routeRelId;
                    clearReleaseDraftInputs();
                    selectedCases.clear();
                    for (JSONObject row : releases) {
                        JSONObject r = obj(row, "release");
                        if (r != null && routeRelId.equals(str(r, "release_id"))) {
                            for (JSONValue cv : values(r, "included_cases")) {
                                if (cv.isString() != null && !cv.isString().stringValue().trim().isEmpty()) {
                                    selectedCases.add(cv.isString().stringValue().trim());
                                }
                            }
                            selectedRepo = str(r, "target_repo_id").trim();
                            if (selectedRepo.isEmpty()) recomputeSelectedRepo(caseById);
                            break;
                        }
                    }
                }
            } else {
                editingReleaseId = "";
                hydratedEditReleaseId = "";
            }
            planOpen = true;
            if (!canPlan) {
                panel("plan-denied", () -> empty(Labels.t("releases.planDenied", "릴리즈 계획을 작성하거나 수정할 권한이 없습니다.")));
                return;
            }
            panel("plan", () -> planForm.renderPlanReleasePanel(payload, cases, issues, projects),
                    planCasesSignature(cases), planIssuesSignature(issues), projects, payload.get("connectors"), payload.get("release_planners"), payload.get("repo_heads"), payload.get("release_targets"), payload.get("workspace_contexts"), payload.get("target_projects"),
                    new ArrayList<>(selectedCases), new ArrayList<>(selectedTargetIds), new ArrayList<>(planStageStrategies.entrySet()), selectedRepo, selectedProjectId, editingReleaseId);
            return;
        }

        // Default: /releases pipeline board
        activeTab = "board";
        editingReleaseId = "";
        hydratedEditReleaseId = "";
        clearReleaseDraftInputs();
        int visibleRelCount = countVisibleReleases(releases);
        if (canManageTargets || !projects.isEmpty() || canPlan) {
            panel("tabs", () -> renderTabBar(visibleRelCount, projects.size(), canPlan),
                    activeTab, visibleRelCount, projects.size(), canManageTargets, canPlan);
        }

        if (releases.isEmpty() && projects.isEmpty() && issues.isEmpty() && feedbacks.isEmpty()
                && connectorCI.isEmpty() && !hasConnectorCI) {
            panel("empty", () -> empty(Labels.t("releases.s001", "등록된 릴리즈가 없습니다.")));
            return;
        }

        boolean workspaceTests = bool(payload, "can_operate_workspace_release");
        Host.onPageCleanup(MilestoneDetailModal::closeModalSilently);
        if (!releases.isEmpty() || !projects.isEmpty()) {
            panel("releases", () -> pipelineGraph.renderReleaseGraph(payload, projects, releases, cases, Host.canManage() || workspaceTests, Host.canManage() || bool(payload, "can_rollback_workspace_release")),
                    projects, releaseGraphSignature(releases), caseIdsSignature(cases), payload.get("repo_heads"), workspaceTests, payload.get("can_rollback_workspace_release"), showArchivedReleases, selectedGraphStage, selectedGraphReleaseId, new ArrayList<>(loadArchivedReleases()));
        }
        milestoneKanban.renderOrPatchMilestoneKanban(projects, releases, cases, objects(payload, "connectors"), workspaceTests);
        syncMilestoneModalFromUrl(trimmedDetail, releases, workspaceTests);
        panel("trace", () -> pipelineGraph.renderTraceabilityGraph(feedbacks, issues, cases, releases), feedbacks, issues, cases, traceReleaseSignature(releases), new ArrayList<>(loadArchivedReleases()));

        Set<String> archivedRelIds = loadArchivedReleases();
        List<JSONObject> archivedReleaseRows = new ArrayList<>();
        for (JSONObject row : releases) {
            JSONObject r = obj(row, "release");
            if (r == null) continue;
            if (archivedRelIds.contains(str(r, "release_id").trim())) {
                archivedReleaseRows.add(row);
            }
        }
        if (!archivedReleaseRows.isEmpty()) {
            boolean canUnarchive = Host.canManage() || canPlan;
            panel("archived-releases", () -> renderArchivedReleasesPanel(archivedReleaseRows, canUnarchive),
                    releaseGraphSignature(archivedReleaseRows), canUnarchive);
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
    }

    void syncActiveTabPanels() {
        HTMLElement container = root();
        if (container == null) return;
        boolean showProjects = "projects".equals(activeTab);
        NodeList<Element> kids = container.querySelectorAll(":scope > *");
        for (int i = 0; i < kids.length; i++) {
            Element child = kids.getAt(i);
            if (child == null) continue;
            if (child.classList.contains("rel-tabs-bar")) {
                child.removeAttribute("hidden");
                continue;
            }
            boolean isProj = child.classList.contains("proj-manager");
            if (showProjects ? isProj : !isProj) {
                child.removeAttribute("hidden");
            } else {
                child.setAttribute("hidden", "");
            }
        }
    }

    void recomputeSelectedRepo(Map<String, JSONObject> caseById) {
        String found = "";
        for (String cid : selectedCases) {
            JSONObject c = caseById.get(cid);
            if (c == null) continue;
            String r = str(c, "repo_id").trim();
            if (!r.isEmpty()) {
                found = r;
                break;
            }
        }
        selectedRepo = found;
    }

    void toggleCaseSelection(String cid, Map<String, JSONObject> caseById) {
        if (cid == null || cid.isEmpty()) return;
        if (selectedCases.contains(cid)) {
            selectedCases.remove(cid);
        } else {
            JSONObject c = caseById.get(cid);
            String repo = c == null ? "" : str(c, "repo_id").trim();
            if (!selectedRepo.isEmpty() && !repo.isEmpty() && !selectedRepo.equals(repo)) {
                return;
            }
            selectedCases.add(cid);
        }
        recomputeSelectedRepo(caseById);
        syncSelectionInPlace(caseById);
    }

    void syncSelectionInPlace(Map<String, JSONObject> caseById) {
        // 1. Update SVG case node checkboxes in-place without rebuilding the SVG.
        NodeList<Element> nodes = DomGlobal.document.querySelectorAll(".trace-graph .flow-node[data-node-id^='case:']");
        for (int i = 0; i < nodes.length; i++) {
            Element g = nodes.getAt(i);
            String nid = g.getAttribute("data-node-id");
            if (nid == null || !nid.startsWith("case:")) continue;
            String cid = nid.substring(5);
            boolean isSel = selectedCases.contains(cid);
            JSONObject c = caseById.get(cid);
            String repo = c == null ? "" : str(c, "repo_id").trim();
            boolean disabled = !selectedRepo.isEmpty() && !repo.isEmpty() && !selectedRepo.equals(repo);
            if (isSel) g.classList.add("is-selected");
            else g.classList.remove("is-selected");
            Element chk = g.querySelector(".flow-node-check");
            if (chk != null) {
                if (isSel) chk.classList.add("checked");
                else chk.classList.remove("checked");
                if (disabled) chk.classList.add("disabled");
                else chk.classList.remove("disabled");
            }
        }
        // 2. Update graph selection bar in-place.
        Element bar = DomGlobal.document.querySelector(".trace-select-bar");
        if (bar != null) {
            if (selectedCases.isEmpty()) {
                bar.setAttribute("hidden", "");
            } else {
                bar.removeAttribute("hidden");
                Element infoEl = bar.querySelector(".trace-select-info");
                if (infoEl != null) {
                    infoEl.textContent = "선택된 케이스 " + selectedCases.size() + "개" + (selectedRepo.isEmpty() ? "" : " (저장소: " + selectedRepo + ")");
                }
                Element createBtn = bar.querySelector(".trace-create-rel-btn");
                if (createBtn != null) {
                    createBtn.textContent = "선택한 " + selectedCases.size() + "개 케이스로 릴리즈 만들기";
                }
            }
        }
        // 3. Update form case picker chips & inputs in-place if present.
        NodeList<Element> chips = DomGlobal.document.querySelectorAll(".new-release-panel .rel-case-chip[data-case-id]");
        for (int i = 0; i < chips.length; i++) {
            Element chip = chips.getAt(i);
            String cid = chip.getAttribute("data-case-id");
            boolean isSel = selectedCases.contains(cid);
            JSONObject c = caseById.get(cid);
            String repo = c == null ? "" : str(c, "repo_id").trim();
            boolean disabled = !selectedRepo.isEmpty() && !repo.isEmpty() && !selectedRepo.equals(repo);
            if (isSel) chip.classList.add("is-selected");
            else chip.classList.remove("is-selected");
            if (disabled) {
                chip.classList.add("is-disabled");
                chip.setAttribute("disabled", "disabled");
            } else {
                chip.classList.remove("is-disabled");
                chip.removeAttribute("disabled");
            }
            Element chk = chip.querySelector(".rel-case-chip-check");
            if (chk != null) chk.textContent = isSel ? "✓" : "○";
        }
        Element casesEl = DomGlobal.document.getElementById("new-rel-cases");
        if (casesEl != null && !selectedCases.isEmpty()) {
            setFieldValue((HTMLElement) casesEl, String.join(", ", selectedCases));
        }
    }

    void renderTabBar(int releaseCount, int projectCount, boolean canPlan) {
        HTMLElement wrap = add(root(), "div", "");
        wrap.className = "rel-tabs-bar";
        HTMLElement bar = add(wrap, "div", "");
        bar.className = "rel-tabs";
        bar.setAttribute("role", "tablist");

        HTMLElement boardTab = add(bar, "button", "");
        boardTab.id = "rel-tab-board";
        boardTab.setAttribute("type", "button");
        boardTab.setAttribute("role", "tab");
        boardTab.setAttribute("aria-selected", "board".equals(activeTab) ? "true" : "false");
        boardTab.className = "rel-tab" + ("board".equals(activeTab) ? " is-active" : "");
        Icons.inline(boardTab, Icons.ROCKET_SOLID);
        add(boardTab, "span", Labels.t("releases.tab.board", "릴리즈 보드"));
        if (releaseCount > 0) {
            HTMLElement cnt = add(boardTab, "span", String.valueOf(releaseCount));
            cnt.className = "rel-tab-count";
        }
        boardTab.addEventListener("click", evt -> {
            if (!"board".equals(activeTab)) {
                Host.go("/releases");
            }
        });

        HTMLElement projTab = add(bar, "button", "");
        projTab.id = "rel-tab-projects";
        projTab.setAttribute("type", "button");
        projTab.setAttribute("role", "tab");
        projTab.setAttribute("aria-selected", "projects".equals(activeTab) ? "true" : "false");
        projTab.className = "rel-tab" + ("projects".equals(activeTab) ? " is-active" : "");
        Icons.inline(projTab, Icons.FOLDER_OPEN);
        add(projTab, "span", Labels.t("releases.tab.projects", "배포 스테이지"));
        HTMLElement pCnt = add(projTab, "span", String.valueOf(projectCount));
        pCnt.className = "rel-tab-count";
        projTab.addEventListener("click", evt -> {
            if (!"projects".equals(activeTab)) {
                Host.go("/releases/stages");
            }
        });

        if (canPlan && "board".equals(activeTab)) {
            HTMLElement newBtn = actionWithIcon(wrap, Labels.t("releases.s057", "새 릴리즈 계획"),
                    () -> Host.go("/releases/new"), true, Icons.PLUS, false);
            newBtn.id = "rel-new-btn";
            newBtn.style.setProperty("margin-left", "auto");
        }
    }

    static List<String> strings(JSONObject o, String key) {
        List<String> out = new ArrayList<>();
        if (o == null) return out;
        for (JSONValue v : values(o, key)) {
            if (v != null && v.isString() != null) {
                String s = v.isString().stringValue().trim();
                if (!s.isEmpty()) out.add(s);
            }
        }
        return out;
    }

    void addStageWithUpstreams(String pid, Map<String, JSONObject> enabledTargets, Set<String> targetSet) {
        if (pid == null || pid.isEmpty() || !enabledTargets.containsKey(pid)) return;
        JSONObject p = enabledTargets.get(pid);
        String prepo = str(p, "repo_id").trim();
        for (String up : strings(p, "upstream_targets")) {
            JSONObject upObj = enabledTargets.get(up);
            if (upObj != null && !up.equals(pid) && !targetSet.contains(up)
                    && (prepo.isEmpty() || prepo.equals(str(upObj, "repo_id").trim()))) {
                addStageWithUpstreams(up, enabledTargets, targetSet);
            }
        }
        targetSet.add(pid);
    }

    void collectStageWithDownstreams(String pid, Map<String, JSONObject> enabledTargets, Set<String> out) {
        if (pid == null || pid.isEmpty() || !out.add(pid)) return;
        for (Map.Entry<String, JSONObject> ent : enabledTargets.entrySet()) {
            String otherId = ent.getKey();
            if (out.contains(otherId)) continue;
            if (strings(ent.getValue(), "upstream_targets").contains(pid)) {
                collectStageWithDownstreams(otherId, enabledTargets, out);
            }
        }
    }

    int computeStageDepth(String pid, Map<String, JSONObject> stageById, Set<String> visiting) {
        if (!stageById.containsKey(pid) || visiting.contains(pid)) return 1;
        visiting.add(pid);
        int maxUp = 0;
        JSONObject p = stageById.get(pid);
        for (String up : strings(p, "upstream_targets")) {
            if (stageById.containsKey(up) && !up.equals(pid)) {
                int d = computeStageDepth(up, stageById, visiting);
                if (d > maxUp) maxUp = d;
            }
        }
        visiting.remove(pid);
        return maxUp + 1;
    }

    JSONObject stageReadinessFor(JSONObject row, String stageId) {
        if (row != null && stageId != null && !stageId.isEmpty() && !"__unassigned__".equals(stageId)) {
            JSONObject srMap = obj(row, "stage_readiness");
            if (srMap != null) {
                JSONObject sr = obj(srMap, stageId);
                if (sr != null) return sr;
            }
        }
        return obj(row, "readiness");
    }

    String stageTone(List<JSONObject> rows, String stageId) {
        if (rows == null || rows.isEmpty()) return "neutral";
        for (JSONObject row : rows) {
            JSONObject rel = obj(row, "release");
            String st = str(rel, "state");
            if (st.endsWith("_failed") || "rolled_back".equals(st)) return "error";
        }
        JSONObject active = findFirstPendingForStage(rows, stageId);
        if (active != null) {
            if (stageHasFailedGate(obj(active, "release"), stageId)) return "error";
            return bool(stageReadinessFor(active, stageId), "ready") ? "active" : "warn";
        }
        if (findLatestReleasedForStage(rows, stageId) != null) return "done";
        return "neutral";
    }

    static boolean stageHasFailedGate(JSONObject rel, String stageId) {
        if (rel == null) return false;
        for (JSONObject m : objects(rel, "test_schedule")) {
            if (!"failed".equals(str(m, "status").trim())) continue;
            if (stageId == null || stageId.isEmpty() || "__unassigned__".equals(stageId)) return true;
            String mStage = str(m, "stage_id").trim();
            if (stageId.equals(mStage) || (mStage.isEmpty() && stageId.equals(str(rel, "project_id").trim()))) {
                return true;
            }
        }
        return false;
    }

    static boolean stageSupportsStrategy(JSONObject stageProj) {
        if (stageProj == null) return false;
        return !str(stageProj, "gitops_connector").trim().isEmpty()
                || !str(stageProj, "canary_connector").trim().isEmpty()
                || "sync".equals(str(stageProj, "deployment_mode").trim());
    }

    boolean isStageReleased(JSONObject rel, String stageId) {
        if (rel == null) return false;
        if ("released".equals(str(rel, "state"))) return true;
        if (stageId == null || stageId.isEmpty() || "__unassigned__".equals(stageId)) return false;
        JSONObject stMap = obj(rel, "stage_states");
        return stMap != null && "released".equals(str(stMap, stageId));
    }

    static JSONObject filterCIReportForStage(JSONObject ciReport, JSONObject rel, String stageId, boolean stageLocked) {
        if (ciReport == null || stageId == null || stageId.isEmpty() || "__unassigned__".equals(stageId)) {
            return ciReport;
        }
        if (stageLocked) return null;
        Set<String> stageWorkflows = new LinkedHashSet<>();
        for (JSONObject m : objects(rel, "test_schedule")) {
            String mStage = str(m, "stage_id").trim();
            boolean match = stageId.equals(mStage) || (mStage.isEmpty() && stageId.equals(str(rel, "project_id").trim()));
            if (!match) continue;
            String wf = str(m, "workflow").trim();
            if (!wf.isEmpty()) stageWorkflows.add(wf);
        }
        if (stageWorkflows.isEmpty()) return null;

        JSONArray filteredChecks = new JSONArray();
        boolean anyFailed = false;
        boolean anyRunning = false;
        boolean anyPassed = false;
        boolean anyMissing = false;
        for (JSONValue cv : values(ciReport, "checks")) {
            JSONObject chk = cv == null ? null : cv.isObject();
            if (chk == null) continue;
            if (!stageWorkflows.contains(str(chk, "workflow").trim())) continue;
            filteredChecks.set(filteredChecks.size(), chk);
            String st = str(chk, "status").trim();
            if ("failed".equals(st) || "cancelled".equals(st)) anyFailed = true;
            else if ("running".equals(st) || "queued".equals(st) || "pending".equals(st)) anyRunning = true;
            else if ("passed".equals(st)) anyPassed = true;
            else anyMissing = true;
        }
        if (filteredChecks.size() == 0 && str(ciReport, "error").isEmpty()) return null;

        JSONObject out = new JSONObject();
        for (String k : ciReport.keySet()) {
            out.put(k, ciReport.get(k));
        }
        out.put("checks", filteredChecks);
        String overall = anyFailed ? "failed"
                : (anyRunning ? "running"
                : (anyMissing ? "missing"
                : (anyPassed ? "passed" : "missing")));
        out.put("overall_status", new JSONString(overall));
        return out;
    }

    private static void appendCopyChip(HTMLElement strip, String kindClass, String label, String displayVal, String copyVal, String tooltip) {
        HTMLElement btn = add(strip, "button", "");
        btn.setAttribute("type", "button");
        btn.className = "rel-metric-chip rel-copy-chip " + kindClass;
        btn.setAttribute("title", tooltip);
        btn.setAttribute("aria-label", tooltip);
        add(btn, "span", label).className = "rel-metric-k";
        HTMLElement valCode = add(btn, "code", displayVal);
        valCode.className = "rel-metric-v";
        btn.addEventListener("click", evt -> {
            copyToClipboard(copyVal);
            valCode.textContent = Labels.t("releases.copied", "복사됨");
            btn.classList.add("is-copied");
            DomGlobal.setTimeout(args -> {
                valCode.textContent = displayVal;
                btn.classList.remove("is-copied");
            }, 1500);
        });
    }

    private static native void copyToClipboard(String text) /*-{
        if (!text) return;
        var fallback = function() {
            try {
                var ta = $doc.createElement("textarea");
                ta.value = text;
                ta.style.position = "fixed";
                ta.style.opacity = "0";
                $doc.body.appendChild(ta);
                ta.focus();
                ta.select();
                $doc.execCommand("copy");
                $doc.body.removeChild(ta);
            } catch (e) {}
        };
        if ($wnd.navigator && $wnd.navigator.clipboard && $wnd.navigator.clipboard.writeText) {
            $wnd.navigator.clipboard.writeText(text)["catch"](fallback);
            return;
        }
        fallback();
    }-*/;

    static String extractUrlOrigin(String raw) {
        if (!isSafeHttpUrl(raw)) return "";
        int schemeEnd = raw.indexOf("://");
        int slash = raw.indexOf('/', schemeEnd + 3);
        return slash > 0 ? raw.substring(0, slash) : raw;
    }

    static String buildWorkflowBlobUrl(JSONObject row, JSONObject rel, List<JSONObject> connectors, String workflow, String artUri) {
        if (workflow == null || workflow.trim().isEmpty()) return "";
        JSONObject dep = obj(rel, "deployment");
        String sha = dep == null ? "" : str(dep, "candidate_sha").trim();
        if (sha.isEmpty()) sha = "main";
        String connName = dep == null ? "" : str(dep, "connector").trim();
        JSONObject ciRep = obj(row, "ci_report");
        String provider = ciRep == null ? "" : str(ciRep, "provider").trim();
        String repo = ciRep == null ? "" : str(ciRep, "repo").trim();
        String webBase = extractUrlOrigin(artUri);
        if (connectors != null && !connName.isEmpty()) {
            for (JSONObject c : connectors) {
                if (connName.equals(str(c, "name").trim())) {
                    if (provider.isEmpty()) provider = str(c, "provider").trim();
                    if (repo.isEmpty()) repo = str(c, "target").trim();
                    if (webBase.isEmpty()) webBase = str(c, "web_base_url").trim();
                    break;
                }
            }
        }
        if (repo.isEmpty() && !webBase.isEmpty() && artUri != null && artUri.startsWith(webBase + "/")) {
            String rest = artUri.substring(webBase.length() + 1);
            String[] parts = rest.split("/");
            if (parts.length >= 2 && !parts[0].isEmpty() && !parts[1].isEmpty()) {
                repo = parts[0] + "/" + parts[1];
            }
        }
        if (repo.isEmpty()) return "";
        if (webBase.isEmpty()) {
            webBase = "gitlab".equalsIgnoreCase(provider) ? "https://gitlab.com" : "https://github.com";
        }
        String cleanWf = workflow.trim().replaceFirst("^/+", "");
        if ("gitlab".equalsIgnoreCase(provider)) {
            return webBase + "/" + repo + "/-/blob/" + sha + "/" + cleanWf;
        }
        String path = cleanWf.contains("/") ? cleanWf : (".github/workflows/" + cleanWf);
        return webBase + "/" + repo + "/blob/" + sha + "/" + path;
    }

    static boolean isSafeHttpUrl(String raw) {
        if (raw == null) return false;
        String s = raw.trim().toLowerCase();
        return s.startsWith("https://") || s.startsWith("http://");
    }

    static String formatExternalLinkLabel(String url) {
        if (url == null) return "";
        int runIdx = url.indexOf("/actions/runs/");
        if (runIdx >= 0) {
            String rest = url.substring(runIdx + 14);
            int slash = rest.indexOf('/');
            String id = slash > 0 ? rest.substring(0, slash) : rest;
            return "GitHub Actions #" + id;
        }
        String clean = url.replaceFirst("^https?://", "");
        return clean.length() > 42 ? clean.substring(0, 41) + "…" : clean;
    }

    static void fieldInternalLink(HTMLElement parent, String label, String text, String route) {
        if (text == null || text.trim().isEmpty()) return;
        HTMLElement p = add(parent, "p", "");
        p.className = "field";
        add(p, "span", label).className = "k";
        HTMLElement a = add(p, "a", text);
        a.className = "ms-link";
        a.setAttribute("href", "#");
        a.addEventListener("click", evt -> {
            evt.preventDefault();
            Host.go(route);
        });
    }

    static void fieldExternalLink(HTMLElement parent, String label, String text, String href) {
        if (href == null || !isSafeHttpUrl(href)) return;
        HTMLElement p = add(parent, "p", "");
        p.className = "field";
        add(p, "span", label).className = "k";
        HTMLElement a = add(p, "a", text);
        a.className = "ms-link is-external";
        a.setAttribute("href", href);
        a.setAttribute("target", "_blank");
        a.setAttribute("rel", "noopener noreferrer");
        a.setAttribute("title", href);
    }

    static void fieldCaseLinks(HTMLElement parent, String label, List<String> ids) {
        HTMLElement p = add(parent, "p", "");
        p.className = "field";
        add(p, "span", label).className = "k";
        HTMLElement span = add(p, "span", "");
        span.className = "ms-link-group";
        for (int idx = 0; idx < ids.size(); idx++) {
            String id = ids.get(idx);
            if (idx > 0) add(span, "span", ", ");
            if (id.startsWith("CASE-")) {
                HTMLElement a = add(span, "a", id);
                a.className = "ms-link";
                a.setAttribute("href", "#");
                a.addEventListener("click", evt -> {
                    evt.preventDefault();
                    Host.go("/cases/" + URL.encodePathSegment(id));
                });
            } else {
                add(span, "span", id);
            }
        }
    }

    List<String> pendingUpstreamStagesForMilestone(JSONObject rel, String stageId) {
        List<String> blocking = new ArrayList<>();
        if (rel == null || stageId == null || stageId.isEmpty()) return blocking;
        JSONObject upMap = obj(rel, "stage_upstreams");
        if (upMap == null) return blocking;
        List<String> relTargets = strings(rel, "target_ids");
        for (String up : strings(upMap, stageId)) {
            if ((relTargets.isEmpty() || relTargets.contains(up)) && !isStageReleased(rel, up)) {
                blocking.add(up);
            }
        }
        return blocking;
    }

    List<String> pendingUpstreamStages(JSONObject rel, String stageId, JSONObject stageProj) {
        List<String> blocked = new ArrayList<>();
        if (rel == null || stageProj == null) return blocked;
        List<String> relTargets = strings(rel, "target_ids");
        for (String up : strings(stageProj, "upstream_targets")) {
            if (relTargets.contains(up) && !isStageReleased(rel, up)) {
                blocked.add(up);
            }
        }
        return blocked;
    }

    JSONObject findLatestReleasedForStage(List<JSONObject> rows, String stageId) {
        if (rows == null) return null;
        for (JSONObject row : rows) {
            if (isStageReleased(obj(row, "release"), stageId)) return row;
        }
        return null;
    }

    JSONObject findFirstPendingForStage(List<JSONObject> rows, String stageId) {
        return findFirstPendingForStage(rows, stageId, null);
    }

    JSONObject findFirstPendingForStage(List<JSONObject> rows, String stageId, Set<String> archivedIds) {
        if (rows == null) return null;
        for (JSONObject row : rows) {
            JSONObject r = obj(row, "release");
            String rid = str(r, "release_id");
            if (archivedIds != null && archivedIds.contains(rid)) continue;
            String st = str(r, "state");
            if (!"rolled_back".equals(st) && !isStageReleased(r, stageId)) return row;
        }
        return null;
    }

    JSONObject findFirstActive(List<JSONObject> rows, Set<String> archivedIds) {
        if (rows == null) return null;
        for (JSONObject row : rows) {
            JSONObject r = obj(row, "release");
            String rid = str(r, "release_id");
            if (archivedIds != null && archivedIds.contains(rid)) continue;
            String st = str(r, "state");
            if (!"released".equals(st) && !"rolled_back".equals(st)) return row;
        }
        return null;
    }

    static int compareReleasesNewestFirst(JSONObject rowA, JSONObject rowB, Set<String> archivedIds) {
        JSONObject ra = obj(rowA, "release");
        JSONObject rb = obj(rowB, "release");
        String idA = str(ra, "release_id");
        String idB = str(rb, "release_id");
        String stA = str(ra, "state");
        String stB = str(rb, "state");
        boolean archA = bool(rowA, "archived") || (archivedIds != null && archivedIds.contains(idA));
        boolean archB = bool(rowB, "archived") || (archivedIds != null && archivedIds.contains(idB));
        boolean activeA = !archA && !"released".equals(stA) && !"rolled_back".equals(stA);
        boolean activeB = !archB && !"released".equals(stB) && !"rolled_back".equals(stB);
        if (activeA != activeB) {
            return activeA ? -1 : 1;
        }
        int[] verA = parseSemVerCore(str(ra, "version"));
        int[] verB = parseSemVerCore(str(rb, "version"));
        if (verA != null && verB != null) {
            for (int i = 0; i < 3; i++) {
                if (verA[i] != verB[i]) {
                    return Integer.compare(verB[i], verA[i]);
                }
            }
            // Same major.minor.patch: stable release ranks above pre-release (ver[3]: 1=stable, 0=pre-release).
            if (verA[3] != verB[3]) {
                return Integer.compare(verB[3], verA[3]);
            }
        }
        String dateA = str(ra, "release_date").trim();
        String dateB = str(rb, "release_date").trim();
        int dc = dateB.compareTo(dateA);
        if (dc != 0) return dc;
        if (archA != archB) {
            return archA ? 1 : -1;
        }
        return idB.compareTo(idA);
    }

    static int[] parseSemVerCore(String raw) {
        if (raw == null) return null;
        String s = raw.trim();
        if (s.startsWith("v") || s.startsWith("V")) s = s.substring(1);
        if (s.isEmpty()) return null;
        int stable = 1;
        int dash = s.indexOf('-');
        if (dash >= 0) {
            stable = 0;
            s = s.substring(0, dash);
        }
        int plus = s.indexOf('+');
        if (plus >= 0) {
            s = s.substring(0, plus);
        }
        String[] parts = s.split("\\.");
        if (parts.length < 2 || parts.length > 3) return null;
        int[] out = new int[]{0, 0, 0, stable};
        for (int i = 0; i < parts.length; i++) {
            String p = parts[i].trim();
            if (p.isEmpty()) return null;
            int val = 0;
            for (int j = 0; j < p.length(); j++) {
                char ch = p.charAt(j);
                if (ch < '0' || ch > '9') return null;
                val = val * 10 + (ch - '0');
            }
            out[i] = val;
        }
        return out;
    }

    JSONObject findLatestByState(List<JSONObject> rows, String state) {
        if (rows == null) return null;
        for (JSONObject row : rows) {
            if (state.equals(str(obj(row, "release"), "state"))) return row;
        }
        return null;
    }

    void renderReleaseDetailCard(HTMLElement target, JSONObject row, List<JSONObject> cases, Map<String, JSONObject> stageById, boolean canManage, boolean canRevert, Set<String> archivedIds) {
        JSONObject r = obj(row, "release");
        String cardStage = "__unassigned__".equals(selectedGraphStage) ? "" : selectedGraphStage;
        JSONObject ready = stageReadinessFor(row, cardStage);
        if (r == null) return;
        String state = str(r, "state");
        String relId = str(r, "release_id");
        boolean isArchived = archivedIds.contains(relId);
        boolean isReady = bool(ready, "ready");
        List<String> blockedUps = cardStage.isEmpty() ? new ArrayList<>() : pendingUpstreamStages(r, cardStage, stageById.get(cardStage));
        boolean stageDone = !cardStage.isEmpty() && isStageReleased(r, cardStage);
        String tone;
        String cardBadge;
        String stageAccentClass;
        if ("rolled_back".equals(state) || "rollback_failed".equals(state)) {
            tone = "error";
            cardBadge = releaseStateLabel(state);
            stageAccentClass = "card-stage-error";
        } else if (stageDone || "released".equals(state)) {
            tone = "done";
            cardBadge = stageDone ? "✓ 배포 완료" : releaseStateLabel(state);
            stageAccentClass = "card-stage-done";
        } else if (!blockedUps.isEmpty()) {
            tone = "warn";
            cardBadge = "선행 대기 (" + String.join(", ", blockedUps) + ")";
            stageAccentClass = "card-stage-locked";
        } else if (stageHasFailedGate(r, cardStage)) {
            tone = "error";
            cardBadge = "검증 실패";
            stageAccentClass = "card-stage-error";
        } else if (isReady) {
            tone = "active";
            cardBadge = "배포 준비 완료";
            stageAccentClass = "card-stage-ready";
        } else {
            tone = "warn";
            cardBadge = releaseStateLabel(state);
            stageAccentClass = "card-stage-pending";
        }
        String relLabel = formatReleaseLabel(relId, str(r, "version"));
        HTMLElement c = cardIn(target, relId + " / " + str(r, "version"),
                str(r, "title"), cardBadge, tone);
        c.classList.add(stageAccentClass, "rel-detail-card");

        // 1. Top single primary CTA bar + grouped secondary actions (zero-scroll access)
        boolean isFinalized = "released".equals(state) || "rolled_back".equals(state);
        boolean inFlight = "deploying".equals(state) || "rolling_back".equals(state);
        boolean rollbackFailed = "rollback_failed".equals(state);
        boolean canEdit = canManage && !isFinalized && !inFlight && !rollbackFailed;
        boolean canDeploy = canManage && isReady && canEdit && !stageDone && blockedUps.isEmpty();
        boolean canRollback = canManage && canRevert && ("released".equals(state) || rollbackFailed);
        boolean canVault = canManage && bool(row, "can_export_vault");
        boolean canWiki = canManage && bool(row, "can_publish_wiki");
        JSONObject topPrReport = obj(row, "pr_report");
        int openPRCount = topPrReport == null ? 0 : (int) num(topPrReport, "open_count");
        if (canEdit || canDeploy || canRollback || canVault || canWiki || (canManage && !inFlight)) {
            HTMLElement topBar = add(c, "div", "");
            topBar.id = "release-primary-cta-bar";
            topBar.className = "rel-detail-top-actions release-primary-cta-bar";
            HTMLElement primarySlot = add(topBar, "div", "");
            primarySlot.className = "rel-primary-cta-slot";
            if (canDeploy) {
                if (!cardStage.isEmpty()) {
                    actionWithIcon(primarySlot, Labels.t("releases.deployStage", "이 스테이지 배포 실행"),
                            () -> Host.deployReleaseStage(relId, relLabel + " [" + cardStage + "]", cardStage), true, Icons.ROCKET_SOLID, false);
                } else {
                    actionWithIcon(primarySlot, Labels.t("releases.s042", "배포 실행"),
                            () -> Host.deployRelease(relId, relLabel), true, Icons.ROCKET_SOLID, false);
                }
            } else if (canEdit && openPRCount > 0) {
                actionWithIcon(primarySlot, Labels.t("releases.cta.mergeOpenPRs", "열린 PR 일괄 Merge ({0}건)", String.valueOf(openPRCount)),
                        () -> Host.mergeReleasePRs(relId, 0, "", "squash", Labels.t("releases.prMergeAllScope", "포함된 모든 Open PR")),
                        true, Icons.CODE_BRANCH, false);
            } else if (canEdit && !stageDone && blockedUps.isEmpty()) {
                actionWithIcon(primarySlot, Labels.t("releases.cta.startTests", "검증 테스트 실행"),
                        () -> Host.startReleaseTests(relId), true, Icons.BOLT, false);
            } else if (canRollback) {
                actionWithIcon(primarySlot, Labels.t("releases.s043", "긴급 롤백 실행"),
                        () -> Host.rollbackRelease(relId, relLabel), false, Icons.ROTATE_LEFT, false);
            }

            HTMLElement secondarySlot = add(topBar, "div", "");
            secondarySlot.className = "rel-secondary-actions";
            if (canEdit) {
                textActionWithIcon(secondarySlot, Labels.t("releases.s110", "계획 수정"), () -> {
                    hydratedEditReleaseId = "";
                    Host.go("/releases/" + URL.encodePathSegment(relId) + "/edit");
                }, Icons.COMPASS_DRAFTING);
            }
            if (canManage && !inFlight) {
                String archLabel = isArchived
                        ? "아카이브 해제"
                        : (isFinalized ? "아카이브" : "릴리즈만 아카이브");
                HTMLElement archBtn = textAction(secondarySlot, archLabel, () -> setReleaseArchived(relId, !isArchived));
                if (!isFinalized && !isArchived) {
                    archBtn.setAttribute("title", "미종결 릴리즈만 단독 아카이브합니다 (연결된 케이스·이슈는 유지됨)");
                }
            }
            if (canVault) {
                textActionWithIcon(secondarySlot, Labels.t("releases.s055", "릴리즈 노트 (Obsidian)"),
                        () -> Host.publishReleaseDoc(relId, "obsidian", ""), Icons.FILE_LINES);
            }
            if (canWiki) {
                textActionWithIcon(secondarySlot, Labels.t("releases.s056", "릴리즈 노트 (Confluence)"),
                        () -> Host.publishReleaseDoc(relId, "confluence", ""), Icons.EXTERNAL_LINK);
            }
        }

        // 2. Single-row compact summary metric strip (repo · branch · SHA · milestones + mini bar · date)
        JSONObject dep = obj(r, "deployment");
        String targetRepo = str(r, "target_repo_id");
        String candSha = dep == null ? "" : str(dep, "candidate_sha").trim();
        String candBranch = dep == null ? "" : str(dep, "branch").trim();
        if (candBranch.isEmpty()) candBranch = str(r, "target_branch").trim();
        if (candBranch.isEmpty()) candBranch = str(r, "version").trim();
        int msPassed = (int) num(ready, "milestones_passed");
        int msTotal = (int) num(ready, "milestones_total");
        String relDate = str(r, "release_date");

        HTMLElement summaryStrip = add(c, "div", "");
        summaryStrip.className = "rel-summary-strip";
        if (!targetRepo.isEmpty()) {
            HTMLElement repoChip = add(summaryStrip, "span", "");
            repoChip.className = "rel-metric-chip";
            add(repoChip, "span", Labels.t("releases.target", "저장소")).className = "rel-metric-k";
            add(repoChip, "strong", targetRepo).className = "rel-metric-v";
        }
        if (!candBranch.isEmpty()) {
            appendCopyChip(
                    summaryStrip,
                    "rel-branch-copy",
                    Labels.t("releases.proj.branchShort", "브랜치"),
                    candBranch,
                    candBranch,
                    Labels.t("releases.copyBranchTip", "대상 브랜치/태그 복사: ") + candBranch
            );
        }
        if (!candSha.isEmpty()) {
            String shortSha = candSha.length() > 8 ? candSha.substring(0, 8) : candSha;
            appendCopyChip(
                    summaryStrip,
                    "rel-sha-copy",
                    "SHA",
                    shortSha,
                    candSha,
                    Labels.t("releases.copyShaTip", "후보 커밋 SHA 복사: ") + candSha
            );
        }
        HTMLElement msChip = add(summaryStrip, "span", "");
        msChip.className = "rel-metric-chip rel-metric-progress";
        add(msChip, "span", Labels.t("releases.s040", "검증 관문")).className = "rel-metric-k";
        add(msChip, "strong", msPassed + " / " + msTotal).className = "rel-metric-v";
        HTMLElement miniBar = add(msChip, "span", "");
        miniBar.className = "rel-mini-bar";
        HTMLElement miniFill = add(miniBar, "span", "");
        miniFill.className = "rel-mini-bar-fill";
        int pct = msTotal > 0 ? Math.min(100, Math.round((msPassed * 100f) / msTotal)) : 0;
        miniFill.style.setProperty("width", pct + "%");
        if (!relDate.isEmpty()) {
            HTMLElement dateChip = add(summaryStrip, "span", "");
            dateChip.className = "rel-metric-chip";
            add(dateChip, "span", Labels.t("releases.s041", "일정")).className = "rel-metric-k";
            add(dateChip, "strong", relDate).className = "rel-metric-v";
        }

        // Progressive disclosure for low-frequency deployment metadata
        if (dep != null) {
            String depEnv = str(dep, "environment").trim();
            String depStrat = str(dep, "strategy").trim();
            String depRollback = str(dep, "rollback_ref").trim();
            String depConn = str(dep, "connector").trim();
            String depGitOps = str(dep, "gitops_app").trim();
            if (!depEnv.isEmpty() || !depStrat.isEmpty() || !depRollback.isEmpty() || !depConn.isEmpty() || !depGitOps.isEmpty()) {
                HTMLDetailsElement relMeta = (HTMLDetailsElement) DomGlobal.document.createElement("details");
                relMeta.className = "card-meta-details";
                add(relMeta, "summary", Labels.t("releases.cardMetaDetails", "배포 세부 설정 · 메타데이터"));
                HTMLElement relMetaBody = add(relMeta, "div", "");
                relMetaBody.className = "card-meta-details-body";
                if (!depEnv.isEmpty()) field(relMetaBody, Labels.t("releases.metaEnv", "배포 환경"), depEnv);
                if (!depStrat.isEmpty()) field(relMetaBody, Labels.t("releases.metaStrategy", "배포 전략"), depStrat);
                if (!depRollback.isEmpty()) field(relMetaBody, Labels.t("releases.metaRollback", "Rollback 기준"), depRollback);
                if (!depConn.isEmpty()) field(relMetaBody, Labels.t("releases.metaConnector", "CI 커넥터"), depConn);
                if (!depGitOps.isEmpty()) field(relMetaBody, Labels.t("releases.metaGitOps", "GitOps 앱"), depGitOps);
                c.appendChild(relMeta);
            }
        }

        // 3. Deduplicated external links (omit PR/CI links already shown in PR gate & CI report)
        JSONObject prReport = obj(row, "pr_report");
        JSONObject stageCIReport = filterCIReportForStage(obj(row, "ci_report"), r, cardStage, !blockedUps.isEmpty());
        boolean hasPRGate = prReport != null && !objects(prReport, "pull_requests").isEmpty();
        boolean hasCIReport = stageCIReport != null && !objects(stageCIReport, "checks").isEmpty();
        List<JSONValue> filteredLinks = new ArrayList<>();
        for (JSONValue lv : values(row, "external_links")) {
            JSONObject lo = lv != null && lv.isObject() != null ? lv.isObject() : null;
            if (lo == null) continue;
            String kind = str(lo, "kind");
            if (hasPRGate && "pr".equals(kind)) continue;
            if (hasCIReport && "ci".equals(kind)) continue;
            filteredLinks.add(lv);
        }
        if (!filteredLinks.isEmpty()) {
            externalLinks(c, filteredLinks);
        }

        // 4. Compact blockers panel (max 3 shown + toggle; clicking jumps to matching kanban milestone)
        List<String> blockerTexts = new ArrayList<>();
        for (JSONValue item : values(ready, "blockers")) {
            if (item != null && item.isString() != null) {
                String txt = item.isString().stringValue().trim();
                if (!txt.isEmpty()) blockerTexts.add(txt);
            }
        }
        if (!blockerTexts.isEmpty()) {
            HTMLElement bPanel = add(c, "div", "");
            bPanel.className = "rel-blocker-panel";
            HTMLElement bHead = add(bPanel, "div", "");
            bHead.className = "rel-blocker-head";
            add(bHead, "strong", "차단 사유 " + blockerTexts.size() + "건").className = "rel-blocker-title";
            HTMLElement bList = add(bPanel, "div", "");
            bList.className = "rel-blocker-list";
            final int maxVisibleBlockers = 3;
            List<HTMLElement> extraItems = new ArrayList<>();
            for (int bi = 0; bi < blockerTexts.size(); bi++) {
                final String bText = blockerTexts.get(bi);
                HTMLElement bItem = add(bList, "button", "");
                bItem.setAttribute("type", "button");
                bItem.className = "rel-blocker-item";
                if (bi >= maxVisibleBlockers) {
                    bItem.setAttribute("hidden", "");
                    extraItems.add(bItem);
                }
                add(bItem, "span", "•").className = "rel-blocker-bullet";
                add(bItem, "span", bText).className = "rel-blocker-text";
                add(bItem, "span", "이동 ↗").className = "rel-blocker-jump";
                bItem.addEventListener("click", evt -> focusMilestoneFromBlocker(relId, bText));
            }
            if (!extraItems.isEmpty()) {
                HTMLElement moreBtn = add(bHead, "button", "외 " + extraItems.size() + "건 더 보기");
                moreBtn.setAttribute("type", "button");
                moreBtn.className = "rel-blocker-more-btn";
                final boolean[] expanded = {false};
                moreBtn.addEventListener("click", evt -> {
                    expanded[0] = !expanded[0];
                    for (HTMLElement ex : extraItems) {
                        if (expanded[0]) ex.removeAttribute("hidden");
                        else ex.setAttribute("hidden", "");
                    }
                    moreBtn.textContent = expanded[0] ? "접기" : ("외 " + extraItems.size() + "건 더 보기");
                });
            }
        }

        // 5. Progressive-disclosure PR gate, CI, GitOps, Canary, Published Docs
        renderReleasePRGate(c, relId, state, canManage, prReport);
        renderCIReport(c, stageCIReport);
        renderGitOpsReport(c, obj(row, "gitops_report"));
        JSONObject rollout = obj(dep, "rollout");
        if (rollout != null && !str(rollout, "error").isEmpty()) add(c, "blockquote", str(rollout, "error"));
        renderCanaryReport(c, obj(row, "canary_report"));
        renderPublishedDocs(c, values(row, "published_docs"));

        // 6. Production deploy approval request (auto-open ONLY when all stage milestones passed)
        if (canManage) {
            JSONObject cardStageObj = cardStage.isEmpty() ? null : stageById.get(cardStage);
            String cardStageEnv = cardStageObj != null ? str(cardStageObj, "default_environment").trim() : (dep == null ? "" : str(dep, "environment").trim());
            boolean isProdCardStage = cardStageEnv.isEmpty() || "production".equals(cardStageEnv) || "prod".equals(cardStageEnv);
            boolean deployApprovalRequested = bool(row, "deploy_approval_requested");
            if (isProdCardStage && !deployApprovalRequested && !canDeploy && !isReady && !stageDone && blockedUps.isEmpty() && !isFinalized && !inFlight && !rollbackFailed) {
                String defSha = dep == null ? "" : str(dep, "candidate_sha");

                HTMLElement dBox = add(c, "details", "");
                dBox.className = "inquiry-box deploy-request-box";
                boolean allStageMilestonesPassed = msTotal > 0 && msPassed >= msTotal;
                if (allStageMilestonesPassed) {
                    dBox.setAttribute("open", "");
                }
                HTMLElement dSum = add(dBox, "summary", "");
                dSum.className = "form-summary";
                Icons.inline(dSum, Icons.ROCKET_SOLID);
                add(dSum, "span", Labels.t("releases.s078", "운영 배포 승인 요청")
                        + (allStageMilestonesPassed ? "" : " (검증 관문 " + msPassed + "/" + msTotal + ")"));

                HTMLElement dGrid = add(dBox, "div", "");
                dGrid.className = "form-grid";
                HTMLElement dSha = ReleasePlanForm.relTextField(dGrid, "", Labels.t("releases.s062", "배포 후보 커밋 SHA"), defSha.isEmpty() ? "7f4e2a9c18b304d5e6f7a8b9c0d1e2f3a4b5c6d7" : defSha, Icons.SHIELD_CHECK);
                dSha.classList.add("req-deploy-sha");
                if (!defSha.isEmpty()) setFieldValue(dSha, defSha);

                HTMLElement dAct = add(dBox, "div", "");
                dAct.className = "form-actions";
                HTMLElement reqBtn = actionWithIcon(dAct, Labels.t("releases.s079", "배포 승인 카드 상정"), () -> {
                    Host.requestReleaseDeploy(relId, "", fieldValue(dSha).trim());
                }, true, Icons.ROCKET_SOLID, false);
                reqBtn.classList.add("request-deploy-btn");
            }
        }
    }

    void focusMilestoneFromBlocker(String relId, String blockerText) {
        if (blockerText == null || blockerText.isEmpty()) return;
        elemental2.dom.NodeList<Element> cards = DomGlobal.document.querySelectorAll("[data-milestone-key]");
        HTMLElement matched = null;
        for (int i = 0; i < cards.length; i++) {
            HTMLElement el = (HTMLElement) cards.getAt(i);
            String key = el.getAttribute("data-milestone-key");
            String title = el.getAttribute("data-milestone-title");
            if (key == null || !key.startsWith(relId + ":")) continue;
            String msId = key.substring(relId.length() + 1);
            if ((!title.isEmpty() && blockerText.contains(title)) || (!msId.isEmpty() && blockerText.contains(msId))) {
                matched = el;
                break;
            }
        }
        if (matched == null && blockerText.contains("PR")) {
            Element prBox = DomGlobal.document.querySelector(".release-pr-gate-box");
            if (prBox instanceof HTMLElement) matched = (HTMLElement) prBox;
        }
        if (matched == null) return;
        final HTMLElement targetEl = matched;
        targetEl.scrollIntoView();
        targetEl.classList.remove("is-blocker-focus");
        DomGlobal.setTimeout(args -> targetEl.classList.add("is-blocker-focus"), 10);
        DomGlobal.setTimeout(args -> targetEl.classList.remove("is-blocker-focus"), 1900);
    }

    void renderReleasePRGate(HTMLElement card, String relId, String relState, boolean canManage, JSONObject prRep) {
        if (prRep == null) return;
        List<String> references = strings(prRep, "reference_urls");
        if (!references.isEmpty()) {
            HTMLElement refs = add(card, "div", Labels.t("releases.prReferences", "케이스 답변의 참고 PR"));
            for (String url : references) {
                HTMLElement link = add(refs, "a", " " + url);
                link.setAttribute("href", url);
                link.setAttribute("target", "_blank");
                link.setAttribute("rel", "noopener noreferrer");
            }
        }
        List<JSONObject> prs = objects(prRep, "pull_requests");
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

    static List<JSONObject> objects(JSONObject parent, String key) {
        List<JSONObject> list = new ArrayList<>();
        for (JSONValue v : values(parent, key)) {
            if (v.isObject() != null) list.add(v.isObject());
        }
        return list;
    }

    static String issueStatusLabel(String status) {
        switch (status) {
            case "verified": return Labels.t("releases.s044", "검증됨");
            case "scheduled": return Labels.t("releases.s045", "출시 배정");
            case "released": return Labels.t("releases.s008", "배포됨");
            case "in_case": return Labels.t("releases.s046", "케이스 진행");
            case "triaged": return Labels.t("releases.s047", "분류됨");
            default: return Labels.t("releases.s048", "접수");
        }
    }

    static String formatReleaseLabel(String releaseId, String version) {
        String rid = releaseId == null ? "" : releaseId.trim();
        String ver = version == null ? "" : version.trim();
        if (rid.isEmpty()) return ver;
        if (ver.isEmpty() || rid.toLowerCase().contains(ver.toLowerCase())) return rid;
        return rid + " (" + ver + ")";
    }

    void renderArchivedReleasesPanel(List<JSONObject> archivedRows, boolean canUnarchive) {
        HTMLDetailsElement panel = (HTMLDetailsElement) DomGlobal.document.createElement("details");
        panel.id = "archived-releases-panel";
        panel.className = "flow-panel form-panel archived-cases-panel archived-releases-panel";
        if (archiveReleasesOpen || !archiveReleaseQuery.trim().isEmpty()) {
            panel.open = true;
        }
        panel.addEventListener("toggle", evt -> archiveReleasesOpen = panel.open);

        HTMLElement sum = add(panel, "summary", "");
        sum.className = "form-summary";
        Icons.inline(sum, Icons.BOX_ARCHIVE);
        add(sum, "span", Labels.t("releases.archivedPanelTitle", "아카이브된 릴리즈 (")
                + archivedRows.size() + Labels.t("releases.s034", "건") + ")");

        HTMLElement bar = add(panel, "div", "");
        bar.className = "archive-toolbar-row";

        HTMLElement searchField = (HTMLElement) DomGlobal.document.createElement("md-outlined-text-field");
        searchField.id = "archive-release-search";
        String searchLabel = Labels.t("releases.archiveSearchLabel", "아카이브된 릴리즈 검색");
        searchField.setAttribute("label", searchLabel);
        searchField.setAttribute("aria-label", searchLabel);
        searchField.setAttribute("placeholder", Labels.t("releases.archiveSearchPlaceholder", "릴리즈 ID, 버전, 제목, 스테이지, 저장소, 커밋 SHA, 포함 케이스로 검색..."));
        Icons.slot(searchField, "leading-icon", Icons.MAGNIFYING_GLASS);
        bar.appendChild(searchField);
        if (!archiveReleaseQuery.isEmpty()) {
            setFieldValue(searchField, archiveReleaseQuery);
        }

        HTMLElement countEl = add(bar, "span", "");
        countEl.className = "archive-result-count";

        HTMLElement list = add(panel, "div", "");
        list.className = "archived-case-list archived-release-list";

        Runnable redrawList = () -> {
            while (list.firstChild != null) list.removeChild(list.firstChild);
            String q = archiveReleaseQuery == null ? "" : archiveReleaseQuery.trim().toLowerCase();
            String[] tokens = q.isEmpty() ? new String[0] : q.split("\\s+");
            int shown = 0;
            for (JSONObject row : archivedRows) {
                JSONObject r = obj(row, "release");
                if (r == null) continue;
                String relId = str(r, "release_id").trim();
                String version = str(r, "version").trim();
                String title = str(r, "title").trim();
                String state = str(r, "state").trim();
                String projectId = str(r, "project_id").trim();
                String repoId = str(r, "target_repo_id").trim();
                String sha = str(r, "candidate_sha").trim();
                List<String> targetIds = strings(r, "target_ids");
                List<String> includedCases = strings(r, "included_cases");

                StringBuilder blob = new StringBuilder();
                blob.append(relId).append(' ')
                        .append(version).append(' ')
                        .append(title).append(' ')
                        .append(state).append(' ')
                        .append(releaseStateLabel(state)).append(' ')
                        .append(projectId).append(' ')
                        .append(repoId).append(' ')
                        .append(sha).append(' ')
                        .append(String.join(" ", targetIds)).append(' ')
                        .append(String.join(" ", includedCases));
                String haystack = blob.toString().toLowerCase();
                boolean match = true;
                for (String tok : tokens) {
                    if (!tok.isEmpty() && !haystack.contains(tok)) {
                        match = false;
                        break;
                    }
                }
                if (!match) continue;
                shown++;

                HTMLElement item = add(list, "div", "");
                item.className = "archived-case-item archived-release-item";
                item.setAttribute("data-archived-release", relId);

                HTMLElement main = add(item, "div", "");
                main.className = "archived-case-main";
                HTMLElement head = add(main, "div", "");
                head.className = "archived-case-head";
                add(head, "code", relId);
                if (!version.isEmpty()) {
                    add(head, "small", version).setAttribute("data-tone", "active");
                }
                String stateTone = "released".equals(state) ? "done"
                        : ("rolled_back".equals(state) || "failed".equals(state) ? "warn" : "neutral");
                add(head, "small", releaseStateLabel(state)).setAttribute("data-tone", stateTone);
                String stageLabel = !targetIds.isEmpty() ? String.join(" → ", targetIds) : projectId;
                if (!stageLabel.isEmpty()) {
                    add(head, "small", stageLabel).setAttribute("data-tone", "neutral");
                }
                if (!repoId.isEmpty()) {
                    add(head, "small", repoId).setAttribute("data-tone", "neutral");
                }
                if (!title.isEmpty()) {
                    add(main, "strong", title).className = "issue-triage-title";
                }
                if (!includedCases.isEmpty()) {
                    add(main, "span", Labels.t("releases.archiveCasesPrefix", "포함 케이스: ") + String.join(", ", includedCases))
                            .className = "panel-sub";
                }

                HTMLElement acts = add(item, "div", "");
                acts.className = "archived-case-actions";
                if (canUnarchive) {
                    HTMLElement unarchBtn = actionWithIcon(acts, Labels.t("releases.unarchive", "아카이브 해제"),
                            () -> setReleaseArchived(relId, false), false, Icons.ROTATE_LEFT, false);
                    unarchBtn.classList.add("unarchive-release-btn");
                }
                String firstStage = !targetIds.isEmpty() ? targetIds.get(0) : projectId;
                actionWithIcon(acts, Labels.t("releases.archiveInspect", "상세 보기"), () -> {
                    showArchivedReleases = true;
                    selectedGraphReleaseId = relId;
                    if (!firstStage.isEmpty()) selectedGraphStage = firstStage;
                    if (!lastSource.isEmpty()) render(lastSource, lastDetail);
                }, false, Icons.ARROW_RIGHT, true);
            }
            countEl.textContent = Labels.t("releases.archiveResultCount", "표시 ")
                    + shown + " / " + archivedRows.size() + Labels.t("releases.s034", "건");
            if (shown == 0) {
                add(list, "p", Labels.t("releases.archiveNoMatch", "검색어와 일치하는 아카이브된 릴리즈가 없습니다."))
                        .className = "agent-output-empty";
            }
        };

        searchField.addEventListener("input", evt -> {
            archiveReleaseQuery = fieldValue(searchField);
            redrawList.run();
        });
        redrawList.run();
        root().appendChild(panel);
    }

    private static String readQueryParam(String name) {
        String search = DomGlobal.window.location.search;
        if (search == null || search.length() <= 1) return "";
        String raw = search.startsWith("?") ? search.substring(1) : search;
        for (String pair : raw.split("&")) {
            int eq = pair.indexOf('=');
            if (eq <= 0) continue;
            if (name.equals(pair.substring(0, eq))) {
                try {
                    return URL.decodeQueryString(pair.substring(eq + 1)).trim();
                } catch (Exception e) {
                    return pair.substring(eq + 1).trim();
                }
            }
        }
        return "";
    }

    private void syncMilestoneModalFromUrl(String trimmedDetail, List<JSONObject> releases, boolean workspaceTests) {
        String msId = readQueryParam("milestone");
        if (msId.isEmpty()) {
            MilestoneDetailModal.closeModalSilently();
            return;
        }
        String routeRelId = trimmedDetail == null || trimmedDetail.isEmpty() ? "" : URL.decodePathSegment(trimmedDetail);
        Element existing = DomGlobal.document.getElementById("ms-detail-modal");
        if (existing != null
                && msId.equals(existing.getAttribute("data-milestone-id"))
                && (routeRelId.isEmpty() || routeRelId.equals(existing.getAttribute("data-release-id")))) {
            return;
        }
        boolean canManage = Host.canManage() || workspaceTests;
        for (JSONObject row : releases) {
            JSONObject rel = obj(row, "release");
            if (rel == null) continue;
            String relId = str(rel, "release_id").trim();
            if (!routeRelId.isEmpty() && !routeRelId.equals(relId)) continue;
            String relState = str(rel, "state").trim();
            boolean relFin = "released".equals(relState) || "rolled_back".equals(relState) || "aborted".equals(relState);
            for (JSONObject m : objects(rel, "test_schedule")) {
                if (!msId.equals(str(m, "milestone_id").trim())) continue;
                String stageId = str(m, "stage_id").trim();
                boolean stageLocked = !pendingUpstreamStagesForMilestone(rel, stageId).isEmpty();
                String status = str(m, "status").trim();
                boolean isManual = str(m, "workflow").trim().isEmpty() && str(m, "script").trim().isEmpty();
                String eff = (!stageLocked && !relFin && isManual && (status.isEmpty() || "pending".equals(status))) ? "running" : status;
                String badge;
                String tone;
                if (stageLocked) {
                    badge = Labels.t("releases.msLocked", "선행 스테이지 대기");
                    tone = "neutral";
                } else {
                    switch (eff) {
                        case "running": badge = Labels.t("releases.s025", "진행 중"); tone = "active"; break;
                        case "passed": badge = Labels.t("releases.s026", "통과"); tone = "done"; break;
                        case "waived": badge = Labels.t("releases.s027", "승인 면제"); tone = "warn"; break;
                        case "failed": badge = Labels.t("releases.s028", "실패"); tone = "error"; break;
                        default: badge = Labels.t("releases.s029", "대기"); tone = "neutral"; break;
                    }
                }
                boolean modalEditable = canManage && !relFin;
                milestoneModal.openMilestoneDetailModal(relId, msId, stageId, rel, m, badge, tone, modalEditable, false);
                return;
            }
        }
        MilestoneDetailModal.closeModalSilently();
    }

    static String releaseStateLabel(String state) {
        switch (state) {
            case "planning": return Labels.t("releases.s049", "출시 계획");
            case "code_freeze": return Labels.t("releases.s050", "코드 프리즈");
            case "testing": return Labels.t("releases.s051", "통합 검증");
            case "deploying": return Labels.t("releases.deploying","배포 반영 확인 중");
            case "rolling_back": return Labels.t("releases.rollingBack","롤백 반영 확인 중");
            case "deploy_failed": return Labels.t("releases.deployFailed","배포 실패");
            case "rollback_failed": return Labels.t("releases.rollbackFailed","롤백 실패");
            case "ready_for_deploy": return Labels.t("releases.s052", "배포 대기");
            case "released": return Labels.t("releases.s053", "배포 완료");
            case "rolled_back": return Labels.t("releases.s054", "롤백됨");
            default: return state;
        }
    }
}
