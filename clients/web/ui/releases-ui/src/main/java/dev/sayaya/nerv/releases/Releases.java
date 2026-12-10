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
    private String activeTab = "board";
    private String selectedProjectId = "";
    private final Set<String> selectedTargetIds = new LinkedHashSet<>();
    private final Map<String, String> planStageStrategies = new LinkedHashMap<>();
    private boolean planOpen = false;
    private boolean advancedOpen = false;
    private boolean showArchivedReleases = false;
    private final Set<String> serverArchivedReleases = new LinkedHashSet<>();
    private boolean showFinalizedMilestones = false;
    private String editingReleaseId = "";
    private String hydratedEditReleaseId = "";
    private String draftRelId = "";
    private String draftRelVersion = "";
    private String draftRelTitle = "";
    private String draftRelSha = "";
    private String draftRelDate = "";
    private String draftRelRollback = "";
    private final Set<String> selectedCases = new LinkedHashSet<>();

    private void clearReleaseDraftInputs() {
        draftRelId = "";
        draftRelVersion = "";
        draftRelTitle = "";
        draftRelSha = "";
        draftRelDate = "";
        draftRelRollback = "";
    }
    private String selectedRepo = "";
    private String selectedGraphStage = "";
    private String selectedGraphReleaseId = "";
    private static final class CustomGateDraft {
        String stageId = "";
        String title = "";
        String owner = "";
        String labelsCsv = "";
        String dueDate = "";
        String checklistText = "";
    }
    private final List<CustomGateDraft> customPlanGates = new ArrayList<>();
    private String draggingMsRelId = "";
    private String draggingMsId = "";
    private String draggingMsStatus = "";
    private String lastSource = "";
    private String lastDetail = "";
    private final ReleaseProjects projectManager = new ReleaseProjects(
            () -> { if (!lastSource.isEmpty()) render(lastSource, lastDetail); },
            this::startReleaseForProject
    );

    private void startReleaseForProject(String projectId) {
        selectedProjectId = projectId == null ? "" : projectId.trim();
        selectedTargetIds.clear();
        if (!selectedProjectId.isEmpty()) selectedTargetIds.add(selectedProjectId);
        editingReleaseId = "";
        hydratedEditReleaseId = "";
        planOpen = true;
        Host.go("/releases/new");
    }

    private Set<String> loadArchivedReleases() {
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

    private void setReleaseArchived(String relId, boolean archived) {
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

    private void archiveReleasesBatch(List<String> relIdsToArchive) {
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

    private HTMLElement kanbanLanesEl;
    private HTMLElement kanbanLanePending;
    private HTMLElement kanbanLaneRunning;
    private HTMLElement kanbanLanePassed;
    private HTMLElement kanbanLaneFailed;
    private final Map<String, HTMLElement> kanbanCardEls = new LinkedHashMap<>();
    private final Map<String, String> kanbanCardSigs = new LinkedHashMap<>();
    private final Map<String, String> kanbanCardLanes = new LinkedHashMap<>();

    private String releaseGraphSignature(List<JSONObject> releases) {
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

    private String traceReleaseSignature(List<JSONObject> releases) {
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

    private String caseIdsSignature(List<JSONObject> cases) {
        JSONArray out = new JSONArray();
        int idx = 0;
        for (JSONObject c : cases) {
            out.set(idx++, new JSONString(str(c, "case_id")));
        }
        return out.toString();
    }

    private String planCasesSignature(List<JSONObject> cases) {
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

    private String planIssuesSignature(List<JSONObject> issues) {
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

    private int countVisibleReleases(List<JSONObject> releases) {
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

    private void render(String source, String detail) {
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
            activeTab = "projects";
            panel("stage-form", () -> projectManager.renderFormPage(payload, projects, "new"),
                    projects, payload.get("connectors"), payload.get("repo_heads"), payload.get("seat_ids"), canManageTargets,
                    projectManager.draftRepoId());
            return;
        }
        if (trimmedDetail.startsWith("stages/")) {
            activeTab = "projects";
            String stageId = URL.decodePathSegment(trimmedDetail.substring(7));
            panel("stage-form", () -> projectManager.renderFormPage(payload, projects, stageId),
                    projects, payload.get("connectors"), payload.get("repo_heads"), payload.get("seat_ids"), canManageTargets,
                    stageId);
            return;
        }
        if ("stages".equals(trimmedDetail)) {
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
            panel("plan", () -> renderPlanReleasePanel(payload, cases, issues, projects),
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
        if (!releases.isEmpty() || !projects.isEmpty()) {
            panel("releases", () -> renderReleaseGraph(payload, projects, releases, cases, Host.canManage() || workspaceTests, Host.canManage() || bool(payload, "can_rollback_workspace_release")),
                    projects, releaseGraphSignature(releases), caseIdsSignature(cases), payload.get("repo_heads"), workspaceTests, payload.get("can_rollback_workspace_release"), showArchivedReleases, selectedGraphStage, selectedGraphReleaseId, new ArrayList<>(loadArchivedReleases()));
        }
        renderOrPatchMilestoneKanban(projects, releases, cases, objects(payload, "connectors"), workspaceTests);
        panel("trace", () -> renderTraceabilityGraph(feedbacks, issues, cases, releases), feedbacks, issues, cases, traceReleaseSignature(releases), new ArrayList<>(loadArchivedReleases()));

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

    private void syncActiveTabPanels() {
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

    private void recomputeSelectedRepo(Map<String, JSONObject> caseById) {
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

    private void toggleCaseSelection(String cid, Map<String, JSONObject> caseById) {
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

    private void syncSelectionInPlace(Map<String, JSONObject> caseById) {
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
        Element depCaseEl = DomGlobal.document.getElementById("new-rel-deploy-case");
        if (depCaseEl != null && !selectedCases.isEmpty()) {
            setFieldValue((HTMLElement) depCaseEl, selectedCases.iterator().next());
        }
    }

    private static String bumpSemVer(String raw, int part) {
        String s = raw == null ? "" : raw.trim();
        boolean hasV = s.startsWith("v") || s.startsWith("V");
        if (hasV) s = s.substring(1);
        String[] p = s.split("\\.");
        int maj = 0, min = 1, pat = 0;
        try {
            if (p.length >= 1) maj = Integer.parseInt(p[0].replaceAll("[^0-9].*", ""));
            if (p.length >= 2) min = Integer.parseInt(p[1].replaceAll("[^0-9].*", ""));
            if (p.length >= 3) pat = Integer.parseInt(p[2].replaceAll("[^0-9].*", ""));
        } catch (Exception ignored) {}
        if (part == 0) { maj++; min = 0; pat = 0; }
        else if (part == 1) { min++; pat = 0; }
        else { pat++; }
        return (hasV || raw == null || raw.trim().isEmpty() ? "v" : "") + maj + "." + min + "." + pat;
    }

    private void renderTabBar(int releaseCount, int projectCount, boolean canPlan) {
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

    private void renderPlanReleasePanel(JSONObject payload, List<JSONObject> cases, List<JSONObject> issues, List<JSONObject> projects) {
        JSONObject editingRel = null;
        if (!editingReleaseId.isEmpty()) {
            for (JSONObject row : objects(payload, "releases")) {
                JSONObject r = obj(row, "release");
                if (r == null) continue;
                String st = str(r, "state");
                if (editingReleaseId.equals(str(r, "release_id"))
                        && !"released".equals(st) && !"rolled_back".equals(st)) {
                    editingRel = r;
                    break;
                }
            }
            if (editingRel == null) {
                editingReleaseId = "";
            }
        }
        final boolean isEditing = editingRel != null;
        final JSONObject editingDep = isEditing ? obj(editingRel, "deployment") : null;
        Set<String> editingIncludedCases = new LinkedHashSet<>();
        List<String> editingIncludedIssues = new ArrayList<>();
        List<String> editingWorkflows = new ArrayList<>();
        if (isEditing) {
            for (JSONValue cv : values(editingRel, "included_cases")) {
                if (cv.isString() != null && !cv.isString().stringValue().trim().isEmpty()) {
                    editingIncludedCases.add(cv.isString().stringValue().trim());
                }
            }
            for (JSONValue iv : values(editingRel, "included_issues")) {
                if (iv.isString() != null && !iv.isString().stringValue().trim().isEmpty()) {
                    editingIncludedIssues.add(iv.isString().stringValue().trim());
                }
            }
            if (editingDep != null) {
                for (JSONValue wv : values(editingDep, "required_workflows")) {
                    if (wv.isString() != null && !wv.isString().stringValue().trim().isEmpty()) {
                        editingWorkflows.add(wv.isString().stringValue().trim());
                    }
                }
            }
        }

        String defaultGitOps = "";
        String defaultCanary = "";
        JSONObject repoHeads = obj(payload, "repo_heads");
        String nextRelId = str(payload, "next_release_id").trim();
        String nextVer = str(payload, "next_version").trim();
        String todayStr = str(payload, "today").trim();

        Map<String, JSONObject> caseById = new LinkedHashMap<>();
        List<JSONObject> selectableCases = new ArrayList<>();
        for (JSONObject c : cases) {
            String cid = str(c, "case_id");
            caseById.put(cid, c);
            if (editingIncludedCases.contains(cid) || (!bool(c, "released") && !bool(c, "archived"))) {
                selectableCases.add(c);
            }
        }

        // Resolve selected project (if any) when creating a new release.
        JSONObject selectedProj = null;
        if (isEditing) selectedProjectId = str(editingRel, "project_id");
        if (!selectedProjectId.isEmpty()) {
            for (JSONObject p : projects) {
                if (selectedProjectId.equals(str(p, "project_id").trim())) {
                    selectedProj = p;
                    break;
                }
            }
            if (selectedProj == null) selectedProjectId = "";
        }

        // Resolve active project repo from selected project, selected cases, editing release, or fallback to first available repo.
        String activeRepo = selectedProj != null ? str(selectedProj, "repo_id").trim() : "";
        if (activeRepo.isEmpty()) activeRepo = selectedRepo;
        if (activeRepo.isEmpty() && isEditing) {
            activeRepo = str(editingRel, "target_repo_id").trim();
        }
        if (activeRepo.isEmpty() && !selectableCases.isEmpty()) {
            activeRepo = str(selectableCases.get(0), "repo_id").trim();
        }
        if (activeRepo.isEmpty() && repoHeads != null && !repoHeads.keySet().isEmpty()) {
            activeRepo = repoHeads.keySet().iterator().next();
        }
        JSONObject repoDef = (repoHeads != null && !activeRepo.isEmpty()) ? obj(repoHeads, activeRepo) : null;
        JSONObject targetDefaults = selectedProj == null ? null : obj(obj(payload,"release_targets"), selectedProjectId);
        if (selectedProj != null) repoDef = targetDefaults;
        String defaultHeadSha = repoDef == null ? "" : str(repoDef, "head_sha").trim();
        String defaultRepoConn = repoDef == null ? "" : str(repoDef, "connector").trim();
        if (selectedProj != null) {
            defaultRepoConn = str(selectedProj, "ci_connector").trim();
            defaultGitOps = str(selectedProj, "gitops_connector").trim();
            defaultCanary = str(selectedProj, "canary_connector").trim();
        }
        List<String> repoWorkflows = new ArrayList<>();
        if (selectedProj != null) {
            Set<String> projWfs = new LinkedHashSet<>();
            for (JSONObject ms : objects(selectedProj, "milestones")) {
                if (!"ci_auto".equals(str(ms, "mode").trim())) continue;
                String wf = str(ms, "workflow").trim();
                if (!wf.isEmpty()) projWfs.add(wf);
            }
            repoWorkflows.addAll(projWfs);
        }
        String projRollbackRef = str(targetDefaults, "rollback_ref").trim();
        if (projRollbackRef.isEmpty()) {
            String bestAt = "";
            String bestRef = "";
            for (JSONObject row : objects(payload, "releases")) {
                JSONObject r = obj(row, "release");
                if (r == null || !"released".equals(str(r, "state").trim())) continue;
                String rRepo = str(r, "target_repo_id").trim();
                if (!activeRepo.isEmpty() && !rRepo.isEmpty() && !activeRepo.equals(rRepo)) continue;
                JSONObject dep = obj(r, "deployment");
                String depAt = dep != null ? str(dep, "deployed_at").trim() : "";
                String cand = str(r, "version").trim();
                if (cand.isEmpty() && dep != null) cand = str(dep, "candidate_sha").trim();
                if (cand.isEmpty()) continue;
                if (bestRef.isEmpty() || depAt.compareTo(bestAt) >= 0) {
                    bestAt = depAt;
                    bestRef = cand;
                }
            }
            if (!bestRef.isEmpty()) projRollbackRef = bestRef;
        }

        // Compute default included cases, deploy case, and linked active issues.
        List<String> initialCases = new ArrayList<>(selectedCases);
        if (!isEditing && initialCases.isEmpty() && !selectableCases.isEmpty()) {
            initialCases.add(str(selectableCases.get(0), "case_id"));
        }
        String initialCasesCsv = String.join(", ", initialCases);
        String initialDeployCase = (isEditing && editingDep != null && !str(editingDep, "deploy_case_id").trim().isEmpty())
                ? str(editingDep, "deploy_case_id").trim()
                : (initialCases.isEmpty() ? "" : initialCases.get(0));

        List<String> linkedIssues = new ArrayList<>();
        Set<String> initialCaseSet = new LinkedHashSet<>(initialCases);
        for (JSONObject iss : issues) {
            if (!isVisibleGraphIssue(iss)) continue;
            String iid = str(iss, "issue_id").trim();
            String ac = str(iss, "active_case_id").trim();
            if (!iid.isEmpty() && !ac.isEmpty() && initialCaseSet.contains(ac) && !linkedIssues.contains(iid)) {
                linkedIssues.add(iid);
            }
        }
        String initialIssuesCsv = isEditing && !editingIncludedIssues.isEmpty()
                ? String.join(", ", editingIncludedIssues)
                : String.join(", ", linkedIssues);
        if (!isEditing && initialIssuesCsv.isEmpty() && selectedCases.isEmpty() && !issues.isEmpty() && isVisibleGraphIssue(issues.get(0))) {
            initialIssuesCsv = str(issues.get(0), "issue_id");
        }

        // Draft title from selected cases if the user selected cases from the graph or picker.
        String draftTitle = "";
        if (!isEditing && !selectedCases.isEmpty()) {
            String firstGoal = "";
            for (String cid : selectedCases) {
                JSONObject c = caseById.get(cid);
                if (c != null && !str(c, "goal").trim().isEmpty()) {
                    firstGoal = str(c, "goal").trim();
                    break;
                }
            }
            if (!firstGoal.isEmpty()) {
                if (firstGoal.length() > 42) firstGoal = firstGoal.substring(0, 42) + "...";
                draftTitle = selectedCases.size() == 1
                        ? firstGoal
                        : (firstGoal + " 외 " + (selectedCases.size() - 1) + "건");
            }
        }

        HTMLElement pageHead = add(root(), "div", "");
        pageHead.className = "proj-manager-head";
        actionWithIcon(pageHead, Labels.t("releases.backToBoard", "릴리즈 보드"), () -> {
            editingReleaseId = "";
            hydratedEditReleaseId = "";
            clearReleaseDraftInputs();
            planOpen = false;
            Host.go("/releases");
        }, false, Icons.ARROW_LEFT, false).id = "rel-back-btn";

        HTMLElement panel = (HTMLElement) DomGlobal.document.createElement("section");
        panel.className = "flow-panel form-panel new-release-panel" + (isEditing ? " is-editing" : "");

        HTMLElement sum = add(panel, "div", "");
        sum.className = "form-summary";
        Icons.inline(sum, isEditing ? Icons.COMPASS_DRAFTING : Icons.PLUS);
        add(sum, "span", isEditing
                ? ("릴리즈 계획 수정: " + editingReleaseId)
                : Labels.t("releases.s057", "새 릴리즈 계획 수립"));
        if (isEditing) {
            HTMLElement editBadge = add(sum, "span", "수정 중");
            editBadge.className = "badge warn";
            editBadge.style.setProperty("margin-left", "8px");
        }
        if (!selectedCases.isEmpty()) {
            HTMLElement selBadge = add(sum, "span", selectedCases.size() + "개 케이스 선택됨" + (activeRepo.isEmpty() ? "" : " (" + activeRepo + ")"));
            selBadge.className = "badge active";
            selBadge.style.setProperty("margin-left", "8px");
        }

        if (isEditing) {
            HTMLElement notice = add(panel, "p",
                    "계획을 수정해 저장하면 '계획 및 코드 프리즈' 단계로 되돌아가며 검증 관문과 배포 승인을 다시 받아야 합니다.");
            notice.className = "inquiry-caution";
        } else if (!projects.isEmpty()) {
            Map<String, JSONObject> enabledTargets = new LinkedHashMap<>();
            for (JSONObject p : projects) {
                if (p.containsKey("enabled") && !bool(p, "enabled")) continue;
                String pid = str(p, "project_id").trim();
                if (!pid.isEmpty()) enabledTargets.put(pid, p);
            }
            selectedTargetIds.retainAll(enabledTargets.keySet());
            if (selectedTargetIds.isEmpty()) {
                if (!selectedProjectId.isEmpty() && enabledTargets.containsKey(selectedProjectId)) {
                    addStageWithUpstreams(selectedProjectId, enabledTargets, selectedTargetIds);
                } else if (!enabledTargets.isEmpty()) {
                    // Default to the full promotion chain of the first repo (all stages for that repo)
                    String defaultRepo = "";
                    for (JSONObject p : enabledTargets.values()) {
                        String r = str(p, "repo_id").trim();
                        if (!r.isEmpty()) { defaultRepo = r; break; }
                    }
                    for (Map.Entry<String, JSONObject> ent : enabledTargets.entrySet()) {
                        String r = str(ent.getValue(), "repo_id").trim();
                        if (defaultRepo.isEmpty() || r.isEmpty() || defaultRepo.equals(r)) {
                            addStageWithUpstreams(ent.getKey(), enabledTargets, selectedTargetIds);
                        }
                    }
                    if (!selectedTargetIds.isEmpty()) {
                        selectedProjectId = selectedTargetIds.iterator().next();
                    }
                }
            } else {
                // Ensure all upstream stages of currently selected stages are included
                List<String> snapshot = new ArrayList<>(selectedTargetIds);
                for (String pid : snapshot) {
                    addStageWithUpstreams(pid, enabledTargets, selectedTargetIds);
                }
            }
            if (!selectedTargetIds.isEmpty() && !selectedTargetIds.contains(selectedProjectId)) {
                selectedProjectId = selectedTargetIds.iterator().next();
            }
            selectedProj = enabledTargets.get(selectedProjectId);
            String lockedRepo = selectedProj == null ? "" : str(selectedProj, "repo_id").trim();

            boolean anyPlanStrategy = false;
            for (JSONObject p : enabledTargets.values()) {
                if (stageSupportsStrategy(p)) { anyPlanStrategy = true; break; }
            }
            HTMLElement projBar = add(panel, "div", "");
            projBar.className = "rel-case-picker";
            HTMLElement projHead = add(projBar, "div", "");
            projHead.className = "rel-picker-head";
            String pickerTitle = anyPlanStrategy
                    ? Labels.t("releases.proj.selectMulti", "배포 스테이지 및 전략 그래프 (노드를 클릭해 포함 여부와 전략을 선택)")
                    : Labels.t("releases.proj.selectStages", "배포 스테이지 선택 (노드를 클릭해 이번 릴리즈에 포함할 스테이지를 선택)");
            add(projHead, "span", pickerTitle + " (" + selectedTargetIds.size() + "개 선택)").className = "rel-picker-label";

            // Build topological depth & edges for interactive plan preview graph
            Map<String, Integer> planDepth = new LinkedHashMap<>();
            int maxPlanDepth = 1;
            Set<String> planRepos = new LinkedHashSet<>();
            List<String[]> planEdges = new ArrayList<>();
            for (Map.Entry<String, JSONObject> ent : enabledTargets.entrySet()) {
                String pid = ent.getKey();
                JSONObject p = ent.getValue();
                String prepo = str(p, "repo_id").trim();
                if (!prepo.isEmpty()) planRepos.add(prepo);
                int d = computeStageDepth(pid, enabledTargets, new LinkedHashSet<>());
                planDepth.put(pid, d);
                if (d > maxPlanDepth) maxPlanDepth = d;
                if (!planStageStrategies.containsKey(pid)) {
                    String defS = str(p, "default_strategy").trim();
                    planStageStrategies.put(pid, defS.isEmpty() ? "rolling" : defS);
                }
                List<String> validUps = new ArrayList<>();
                for (String up : strings(p, "upstream_targets")) {
                    if (enabledTargets.containsKey(up) && !up.equals(pid)) validUps.add(up);
                }
                if (!validUps.isEmpty()) {
                    for (String up : validUps) planEdges.add(new String[]{"p-st:" + up, "p-st:" + pid, selectedTargetIds.contains(pid) ? "active" : "neutral"});
                } else if (!prepo.isEmpty()) {
                    planEdges.add(new String[]{"p-wh:" + prepo, "p-st:" + pid, selectedTargetIds.contains(pid) ? "active" : "neutral"});
                }
            }

            HTMLElement pGraphWrap = add(projBar, "div", "");
            pGraphWrap.className = "kargo-graph-wrap is-plan-preview";
            HTMLElement pCanvas = add(pGraphWrap, "div", "");
            pCanvas.className = "kargo-graph-canvas";
            HTMLElement pCols = add(pCanvas, "div", "");
            pCols.className = "kargo-columns";

            JSONObject pRepoHeads = obj(payload, "repo_heads");
            if (!planRepos.isEmpty()) {
                HTMLElement whCol = add(pCols, "div", "");
                whCol.className = "kargo-col kargo-plan-col";
                add(whCol, "div", Labels.t("releases.graph.sourceCol", "소스 저장소")).className = "kargo-col-head";
                for (String repo : planRepos) {
                    JSONObject rdef = pRepoHeads == null ? null : obj(pRepoHeads, repo);
                    String br = rdef == null || str(rdef, "default_branch").isEmpty() ? "main" : str(rdef, "default_branch");
                    String sha = rdef == null ? "" : str(rdef, "short_sha");
                    HTMLElement whNode = add(whCol, "div", "");
                    whNode.className = "kargo-node kargo-warehouse";
                    whNode.setAttribute("data-node-id", "p-wh:" + repo);
                    HTMLElement top = add(whNode, "div", "");
                    top.className = "kargo-node-top";
                    Icons.inline(top, Icons.CODE_BRANCH);
                    add(top, "strong", repo).className = "kargo-node-title";
                    add(top, "span", br).className = "badge neutral";
                    if (!sha.isEmpty()) {
                        HTMLElement fl = add(whNode, "div", "");
                        fl.className = "kargo-freight-line";
                        add(fl, "span", "HEAD").className = "kargo-freight-k";
                        add(fl, "code", sha).className = "kargo-sha";
                    }
                }
            }

            String[][] stratPills = new String[][]{
                    {"rolling", "Rolling"},
                    {"canary", "Canary"},
                    {"blue_green", "Blue-Green"}
            };
            for (int depth = 1; depth <= maxPlanDepth; depth++) {
                HTMLElement stCol = add(pCols, "div", "");
                stCol.className = "kargo-col kargo-plan-col";
                add(stCol, "div", maxPlanDepth == 1 ? Labels.t("releases.graph.targetCol", "배포 스테이지") : (depth + "단계 스테이지")).className = "kargo-col-head";
                for (Map.Entry<String, Integer> ent : planDepth.entrySet()) {
                    if (ent.getValue() != depth) continue;
                    String pid = ent.getKey();
                    JSONObject p = enabledTargets.get(pid);
                    String pname = str(p, "name").trim();
                    String prepo = str(p, "repo_id").trim();
                    String penv = str(p, "default_environment").trim();
                    List<String> ups = strings(p, "upstream_targets");
                    boolean isSel = selectedTargetIds.contains(pid);
                    boolean repoMismatch = !lockedRepo.isEmpty() && !prepo.isEmpty() && !lockedRepo.equals(prepo);

                    HTMLElement node = add(stCol, "div", "");
                    node.className = "kargo-node kargo-stage kargo-plan-node"
                            + (isSel ? " is-selected tone-active" : " tone-neutral")
                            + (repoMismatch ? " is-disabled" : "");
                    node.setAttribute("data-node-id", "p-st:" + pid);
                    if (!repoMismatch) {
                        node.addEventListener("click", evt -> {
                            planOpen = true;
                            if (selectedTargetIds.contains(pid)) {
                                Set<String> toRemove = new LinkedHashSet<>();
                                collectStageWithDownstreams(pid, enabledTargets, toRemove);
                                if (selectedTargetIds.size() > toRemove.size()) {
                                    selectedTargetIds.removeAll(toRemove);
                                    if (!selectedTargetIds.contains(selectedProjectId)) {
                                        selectedProjectId = selectedTargetIds.iterator().next();
                                    }
                                }
                            } else {
                                addStageWithUpstreams(pid, enabledTargets, selectedTargetIds);
                                if (selectedProjectId.isEmpty()) selectedProjectId = pid;
                            }
                            if (!lastSource.isEmpty()) render(lastSource, lastDetail);
                        });
                    } else {
                        node.setAttribute("title", "같은 저장소(" + lockedRepo + ")의 배포 대상만 하나의 릴리즈에 묶을 수 있습니다");
                    }

                    HTMLElement top = add(node, "div", "");
                    top.className = "kargo-node-top";
                    add(top, "span", isSel ? "✓" : "○").className = "rel-case-chip-check";
                    add(top, "strong", pname.isEmpty() ? pid : pname).className = "kargo-node-title";
                    if (!penv.isEmpty()) {
                        boolean isProdEnv = "production".equals(penv) || "prod".equals(penv);
                        boolean isPostEnv = "post_release".equals(penv);
                        HTMLElement eb = add(top, "span", isProdEnv ? "운영 (승인 배포)" : (isPostEnv ? "후처리 (자동 완료)" : "스테이징 (자동 승격)"));
                        eb.className = "badge " + (isProdEnv ? "active" : (isPostEnv ? "warn" : "neutral"));
                        eb.setAttribute("title", isProdEnv ? "결정 수신함의 관리자 승인 및 커밋 SHA 일치 후 수동 배포" : (isPostEnv ? "선행 운영 배포 완료 후 후처리 관문 통과 시 자동 완료" : "검증 관문 통과 시 자동 배포 후 다음 스테이지로 승격"));
                    }

                    if (isSel && stageSupportsStrategy(p)) {
                        String curStrat = planStageStrategies.getOrDefault(pid, "rolling");
                        HTMLElement sRow = add(node, "div", "");
                        sRow.className = "kargo-strat-pills";
                        for (String[] sp : stratPills) {
                            HTMLElement pill = add(sRow, "button", sp[1]);
                            pill.setAttribute("type", "button");
                            pill.className = "kargo-strat-pill" + (sp[0].equals(curStrat) ? " is-active" : "");
                            pill.addEventListener("click", evt -> {
                                evt.stopPropagation();
                                planStageStrategies.put(pid, sp[0]);
                                planOpen = true;
                                if (!lastSource.isEmpty()) render(lastSource, lastDetail);
                            });
                        }
                    } else if (isSel) {
                        add(node, "span", "이번 릴리즈에 포함됨").className = "kargo-node-sub";
                    } else {
                        add(node, "span", "클릭하여 이 릴리즈에 포함").className = "kargo-node-sub";
                    }
                }
            }
            final String hlPlanNode = selectedProjectId.isEmpty() ? "" : ("p-st:" + selectedProjectId);
            DomGlobal.requestAnimationFrame(ts -> drawKargoEdges(pCanvas, planEdges, hlPlanNode));
        }

        // Interactive visual case picker grouped/locked by project (repo_id).
        if (!selectableCases.isEmpty()) {
            HTMLElement pickerWrap = add(panel, "div", "");
            pickerWrap.className = "rel-case-picker";
            HTMLElement pickerHead = add(pickerWrap, "div", "");
            pickerHead.className = "rel-case-picker-head";
            add(pickerHead, "span", Labels.t("releases.s101", "포함할 케이스 선택 (같은 저장소만 묶을 수 있습니다)")).className = "rel-picker-label";

            // Quick "select all unreleased in repo" buttons per distinct repo
            Map<String, List<String>> byRepo = new LinkedHashMap<>();
            for (JSONObject c : selectableCases) {
                String r = str(c, "repo_id").trim();
                String key = r.isEmpty() ? "(기본)" : r;
                byRepo.computeIfAbsent(key, k -> new ArrayList<>()).add(str(c, "case_id"));
            }
            HTMLElement quickBtns = add(pickerHead, "div", "");
            quickBtns.className = "rel-picker-actions";
            for (Map.Entry<String, List<String>> entry : byRepo.entrySet()) {
                final String repoKey = entry.getKey();
                final List<String> repoCaseIds = entry.getValue();
                action(quickBtns, repoKey + " 전체 (" + repoCaseIds.size() + ")", () -> {
                    selectedCases.clear();
                    selectedCases.addAll(repoCaseIds);
                    recomputeSelectedRepo(caseById);
                    planOpen = true;
                    if (!lastSource.isEmpty()) render(lastSource, lastDetail);
                }, false);
            }
            if (!selectedCases.isEmpty()) {
                action(quickBtns, Labels.t("releases.s102", "선택 해제"), () -> {
                    selectedCases.clear();
                    selectedRepo = "";
                    planOpen = true;
                    if (!lastSource.isEmpty()) render(lastSource, lastDetail);
                }, false);
            }

            HTMLElement chipGrid = add(pickerWrap, "div", "");
            chipGrid.className = "rel-case-chips";
            for (JSONObject c : selectableCases) {
                String cid = str(c, "case_id");
                String cRepo = str(c, "repo_id").trim();
                String goal = str(c, "goal").trim();
                String state = str(c, "state");
                boolean isSel = selectedCases.contains(cid);
                boolean disabled = !selectedRepo.isEmpty() && !cRepo.isEmpty() && !selectedRepo.equals(cRepo);

                HTMLElement chip = add(chipGrid, "button", "");
                chip.setAttribute("type", "button");
                chip.setAttribute("data-case-id", cid);
                chip.className = "rel-case-chip" + (isSel ? " is-selected" : "") + (disabled ? " is-disabled" : "");
                if (disabled) {
                    chip.setAttribute("disabled", "disabled");
                    chip.setAttribute("title", "선택한 케이스(" + selectedRepo + ")와 같은 저장소만 함께 묶을 수 있습니다");
                }
                add(chip, "span", isSel ? "✓" : "○").className = "rel-case-chip-check";
                add(chip, "strong", cid);
                if (!cRepo.isEmpty()) {
                    HTMLElement rb = add(chip, "span", cRepo);
                    rb.className = "badge neutral";
                }
                if ("verified".equals(state) || "closed".equals(state)) {
                    HTMLElement sb = add(chip, "span", "완료");
                    sb.className = "badge done";
                }
                String shortGoal = goal.length() > 36 ? goal.substring(0, 36) + "..." : goal;
                add(chip, "span", shortGoal).className = "rel-case-chip-goal";
                chip.addEventListener("click", evt -> {
                    planOpen = true;
                    toggleCaseSelection(cid, caseById);
                });
            }
        }

        // Compact primary form grid (aligned ID + Version on row 1, quick SemVer bump chips, Title, Commit SHA).
        HTMLElement grid = add(panel, "div", "");
        grid.className = "form-grid rel-primary-grid";

        String initId = isEditing ? editingReleaseId : (!draftRelId.isEmpty() ? draftRelId : nextRelId);
        String initVer = !draftRelVersion.isEmpty() ? draftRelVersion : (isEditing ? str(editingRel, "version").trim() : nextVer);
        String initTitle = !draftRelTitle.isEmpty() ? draftRelTitle : (isEditing ? str(editingRel, "title").trim() : draftTitle);
        String initSha = !draftRelSha.isEmpty() ? draftRelSha : ((isEditing && editingDep != null && !str(editingDep, "candidate_sha").trim().isEmpty())
                ? str(editingDep, "candidate_sha").trim() : defaultHeadSha);
        String initDate = !draftRelDate.isEmpty() ? draftRelDate : ((isEditing && !str(editingRel, "release_date").trim().isEmpty())
                ? str(editingRel, "release_date").trim() : todayStr);
        String initCI = (isEditing && editingDep != null && !str(editingDep, "connector").trim().isEmpty())
                ? str(editingDep, "connector").trim() : defaultRepoConn;
        String initWf = isEditing && !editingWorkflows.isEmpty()
                ? String.join(", ", editingWorkflows)
                : (repoWorkflows.isEmpty() ? "" : String.join(", ", repoWorkflows));
        String initApp = (isEditing && editingDep != null)
                ? str(editingDep, "gitops_app").trim()
                : (selectedProj != null ? str(selectedProj, "gitops_app").trim() : "");
        String initRb = !draftRelRollback.isEmpty() ? draftRelRollback : ((isEditing && editingDep != null && !str(editingDep, "rollback_ref").trim().isEmpty())
                ? str(editingDep, "rollback_ref").trim()
                : (!projRollbackRef.isEmpty() ? projRollbackRef : "HEAD~1"));

        HTMLElement idInput = relTextField(grid, "new-rel-id", Labels.t("releases.s058", "릴리즈 ID"), initId.isEmpty() ? "REL-2026.12.15" : initId, Icons.ROCKET_SOLID);
        if (!initId.isEmpty()) setFieldValue(idInput, initId);
        if (isEditing) idInput.setAttribute("disabled", "disabled");
        idInput.addEventListener("input", evt -> draftRelId = fieldValue(idInput).trim());
        idInput.addEventListener("change", evt -> draftRelId = fieldValue(idInput).trim());

        HTMLElement verWrap = add(grid, "div", "");
        verWrap.className = "rel-version-group";
        HTMLElement verInput = relTextField(verWrap, "new-rel-version", Labels.t("releases.s059", "버전 (SemVer)"), initVer.isEmpty() ? "v0.1.0" : initVer, Icons.CODE_BRANCH);
        if (!initVer.isEmpty()) setFieldValue(verInput, initVer);
        verInput.addEventListener("input", evt -> draftRelVersion = fieldValue(verInput).trim());
        verInput.addEventListener("change", evt -> draftRelVersion = fieldValue(verInput).trim());

        HTMLElement bumpRow = add(verWrap, "div", "");
        bumpRow.className = "rel-bump-row";
        add(bumpRow, "span", "빠른 올림").className = "rel-bump-label";
        action(bumpRow, "+Patch", () -> { String nv = bumpSemVer(fieldValue(verInput), 2); setFieldValue(verInput, nv); draftRelVersion = nv; }, false);
        action(bumpRow, "+Minor", () -> { String nv = bumpSemVer(fieldValue(verInput), 1); setFieldValue(verInput, nv); draftRelVersion = nv; }, false);
        action(bumpRow, "+Major", () -> { String nv = bumpSemVer(fieldValue(verInput), 0); setFieldValue(verInput, nv); draftRelVersion = nv; }, false);

        HTMLElement titleInput = relTextField(grid, "new-rel-title", Labels.t("releases.s060", "릴리즈 제목"), "정기 기능 출시 트레인", Icons.COMPASS_DRAFTING);
        titleInput.classList.add("form-span-full");
        if (!initTitle.isEmpty()) setFieldValue(titleInput, initTitle);
        titleInput.addEventListener("input", evt -> draftRelTitle = fieldValue(titleInput).trim());
        titleInput.addEventListener("change", evt -> draftRelTitle = fieldValue(titleInput).trim());

        HTMLElement shaWrap = add(grid, "div", "");
        shaWrap.className = "rel-sha-group form-span-full";
        HTMLElement shaInput = relTextField(shaWrap, "new-rel-sha", Labels.t("releases.s062", "배포 후보 커밋 SHA (자동: HEAD)"), initSha.isEmpty() ? "a1b2c3d4e5f60718293a4b5c6d7e8f9012345678" : initSha, Icons.SHIELD_CHECK);
        if (!initSha.isEmpty()) setFieldValue(shaInput, initSha);
        shaInput.addEventListener("input", evt -> draftRelSha = fieldValue(shaInput).trim());
        shaInput.addEventListener("change", evt -> draftRelSha = fieldValue(shaInput).trim());
        if (repoDef != null) {
            List<JSONObject> commits = objects(repoDef, "commits");
            if (!commits.isEmpty()) {
                HTMLElement commitRow = add(shaWrap, "div", "");
                commitRow.className = "rel-commit-chips";
                int limit = Math.min(4, commits.size());
                for (int i = 0; i < limit; i++) {
                    JSONObject cm = commits.get(i);
                    String fullSha = str(cm, "sha");
                    String shortSha = str(cm, "short_sha");
                    String subj = str(cm, "subject");
                    if (subj.length() > 28) subj = subj.substring(0, 28) + "...";
                    String label = (i == 0 ? (targetDefaults == null ? "HEAD " : str(targetDefaults,"branch") + " ") : "") + shortSha + " " + subj;
                    action(commitRow, label, () -> setFieldValue(shaInput, fullSha), i == 0);
                }
            }
        }

        // Collapsible advanced settings (auto-filled, out of the way).
        HTMLDetailsElement adv = (HTMLDetailsElement) DomGlobal.document.createElement("details");
        adv.className = "rel-advanced";
        if (advancedOpen) adv.open = true;
        adv.addEventListener("toggle", evt -> advancedOpen = adv.open);
        String advSummary = Labels.t("releases.s103", "고급 설정")
                + " ("
                + (initDate.isEmpty() ? "날짜" : initDate)
                + (initCI.isEmpty() ? "" : " | CI: " + initCI)
                + " | 롤백: " + initRb
                + (linkedIssues.isEmpty() ? "" : " | 연결 이슈 " + linkedIssues.size() + "건")
                + ")";
        add(adv, "summary", advSummary).className = "rel-advanced-summary";

        HTMLElement advGrid = add(adv, "div", "");
        advGrid.className = "form-grid";

        HTMLElement dateInput = relTextField(advGrid, "new-rel-date", Labels.t("releases.s061", "출시 목표일 (YYYY-MM-DD)"), initDate.isEmpty() ? "2026-12-15" : initDate, Icons.CLOCK);
        if (!initDate.isEmpty()) setFieldValue(dateInput, initDate);
        dateInput.addEventListener("input", evt -> draftRelDate = fieldValue(dateInput).trim());
        dateInput.addEventListener("change", evt -> draftRelDate = fieldValue(dateInput).trim());
        HTMLElement ciInput = relTextField(advGrid, "new-rel-connector", Labels.t("releases.s063", "CI 커넥터 이름 (선택)"), initCI.isEmpty() ? "github" : initCI, Icons.EXTERNAL_LINK);
        if (!initCI.isEmpty()) setFieldValue(ciInput, initCI);
        HTMLElement wfInput = relTextField(advGrid, "new-rel-workflows", Labels.t("releases.s064", "필수 CI 워크플로 (쉼표 구분)"), initWf.isEmpty() ? "ci.yml" : initWf, Icons.GEARS);
        if (!initWf.isEmpty()) setFieldValue(wfInput, initWf);
        final HTMLElement appInput = (!defaultGitOps.isEmpty() || !initApp.isEmpty())
                ? relTextField(advGrid, "new-rel-gitops-app", Labels.t("releases.s065", "Argo CD 앱 이름 (선택)"), "orders-service-prod", Icons.ARROWS_ROTATE)
                : null;
        if (appInput != null && !initApp.isEmpty()) setFieldValue(appInput, initApp);
        HTMLElement rbInput = relTextField(advGrid, "new-rel-rollback", Labels.t("releases.s066", "롤백 기준 태그/커밋"), "HEAD~1", Icons.ROTATE_LEFT);
        setFieldValue(rbInput, initRb);
        rbInput.addEventListener("input", evt -> draftRelRollback = fieldValue(rbInput).trim());
        rbInput.addEventListener("change", evt -> draftRelRollback = fieldValue(rbInput).trim());
        HTMLElement casesInput = relTextField(advGrid, "new-rel-cases", Labels.t("releases.s067", "포함 케이스 ID (쉼표 구분)"), initialCasesCsv.isEmpty() ? "CASE-18" : initialCasesCsv, Icons.FOLDER_OPEN);
        if (!initialCasesCsv.isEmpty()) setFieldValue(casesInput, initialCasesCsv);
        HTMLElement issuesInput = relTextField(advGrid, "new-rel-issues", Labels.t("releases.s068", "포함 이슈 ID (쉼표 구분)"), initialIssuesCsv, Icons.FILE_LINES);
        if (!initialIssuesCsv.isEmpty()) setFieldValue(issuesInput, initialIssuesCsv);
        HTMLElement depCaseInput = relTextField(advGrid, "new-rel-deploy-case", Labels.t("releases.s069", "배포 주관 케이스 ID"), initialDeployCase.isEmpty() ? "CASE-18" : initialDeployCase, Icons.LOCK);
        if (!initialDeployCase.isEmpty()) setFieldValue(depCaseInput, initialDeployCase);

        panel.appendChild(adv);

        // Custom one-off manual verification gates + checklists for this release
        HTMLElement customGatesBox = add(panel, "div", "");
        customGatesBox.className = "rel-custom-gates";
        HTMLElement cgHead = add(customGatesBox, "div", "");
        cgHead.className = "rel-custom-gates-head";
        add(cgHead, "strong", "추가 수동 검증 항목 (선택)");
        HTMLElement cgRows = add(customGatesBox, "div", "");
        cgRows.className = "rel-custom-gates-rows";
        List<String> availStages = new ArrayList<>();
        if (!selectedTargetIds.isEmpty()) {
            availStages.addAll(selectedTargetIds);
        } else if (!selectedProjectId.isEmpty()) {
            availStages.add(selectedProjectId);
        } else if (editingRel != null) {
            availStages.addAll(strings(editingRel, "target_ids"));
            if (availStages.isEmpty() && !str(editingRel, "project_id").isEmpty()) availStages.add(str(editingRel, "project_id"));
        }
        Runnable[] rebuildCustomGates = new Runnable[1];
        rebuildCustomGates[0] = () -> {
            cgRows.innerHTML = "";
            for (int ci = 0; ci < customPlanGates.size(); ci++) {
                final int idx = ci;
                CustomGateDraft g = customPlanGates.get(ci);
                if (g.stageId.isEmpty() && !availStages.isEmpty()) g.stageId = availStages.get(0);
                HTMLElement row = add(cgRows, "div", "");
                row.className = "rel-custom-gate-row";
                HTMLElement top = add(row, "div", "");
                top.className = "rel-custom-gate-top";
                if (!availStages.isEmpty()) {
                    HTMLElement stSel = add(top, "md-outlined-select", "");
                    stSel.setAttribute("label", "스테이지");
                    for (String sid : availStages) {
                        HTMLElement opt = add(stSel, "md-select-option", "");
                        opt.setAttribute("value", sid);
                        if (sid.equals(g.stageId)) opt.setAttribute("selected", "");
                        add(opt, "div", sid).setAttribute("slot", "headline");
                    }
                    setFieldValue(stSel, g.stageId);
                    stSel.addEventListener("change", e -> g.stageId = fieldValue(stSel).trim());
                }
                HTMLElement ttlEl = relTextField(top, "", "검증 항목 이름", "예: DB 마이그레이션 백업 확인", Icons.CIRCLE_CHECK_SOLID);
                if (!g.title.isEmpty()) setFieldValue(ttlEl, g.title);
                ttlEl.addEventListener("input", e -> g.title = fieldValue(ttlEl).trim());
                HTMLElement ownEl = relTextField(top, "", "담당자 (선택)", "이름 또는 에이전트", Icons.USERS);
                if (!g.owner.isEmpty()) setFieldValue(ownEl, g.owner);
                ownEl.addEventListener("input", e -> g.owner = fieldValue(ownEl).trim());
                HTMLElement lblEl = relTextField(top, "", "라벨 (쉼표 구분)", "보안, DB, QA", Icons.SHIELD_CHECK);
                if (!g.labelsCsv.isEmpty()) setFieldValue(lblEl, g.labelsCsv);
                lblEl.addEventListener("input", e -> g.labelsCsv = fieldValue(lblEl).trim());
                HTMLElement dueEl = relTextField(top, "", "마감일 (YYYY-MM-DD)", initDate, Icons.CLOCK);
                if (!g.dueDate.isEmpty()) setFieldValue(dueEl, g.dueDate);
                dueEl.addEventListener("input", e -> g.dueDate = fieldValue(dueEl).trim());
                action(top, "삭제", () -> {
                    customPlanGates.remove(idx);
                    rebuildCustomGates[0].run();
                }, false);

                HTMLElement chkEl = (HTMLElement) DomGlobal.document.createElement("md-outlined-text-field");
                chkEl.setAttribute("type", "textarea");
                chkEl.setAttribute("rows", "2");
                chkEl.setAttribute("label", "체크리스트 (줄바꿈으로 구분, 선택)");
                chkEl.setAttribute("placeholder", "스냅샷 백업 완료 확인\n롤백 스크립트 리허설");
                chkEl.className = "form-span-full";
                row.appendChild(chkEl);
                if (!g.checklistText.isEmpty()) setFieldValue(chkEl, g.checklistText);
                chkEl.addEventListener("input", e -> g.checklistText = fieldValue(chkEl));
            }
        };
        action(cgHead, "+ 수동 검증 항목 추가", () -> {
            CustomGateDraft g = new CustomGateDraft();
            if (!availStages.isEmpty()) g.stageId = availStages.get(0);
            customPlanGates.add(g);
            rebuildCustomGates[0].run();
        }, false);
        rebuildCustomGates[0].run();

        final JSONObject targetProfile=selectedProj;
        final JSONObject previousPlan = editingRel;
        JSONObject planners = obj(payload, "release_planners");
        if (targetProfile != null) {
            planners = new JSONObject();
            planners.put(activeRepo, new JSONString(str(targetProfile, "default_planner_seat")));
        }
        ReleaseProposal proposal = new ReleaseProposal(panel, planners, titleInput, verInput, dateInput, () -> {
            JSONObject scope = new JSONObject();
            scope.put("candidate", new JSONString(fieldValue(shaInput).trim()));
            scope.put("baseline", new JSONString(fieldValue(rbInput).trim()));
            if (targetProfile != null) {
                scope.put("target", targetProfile);
                JSONObject context = obj(payload,"workspace_contexts");
                if (context != null && context.get(str(targetProfile,"workspace_id")) != null)
                    scope.put("workspace",context.get(str(targetProfile,"workspace_id")));
                JSONObject owners = obj(payload,"target_projects");
                if (owners != null && owners.get(str(targetProfile,"project_id")) != null)
                    scope.put("project", owners.get(str(targetProfile,"project_id")));
            }
            if (previousPlan != null && previousPlan.get("test_schedule") != null) scope.put("previous_steps", previousPlan.get("test_schedule"));
            scope.put("cases", selectedReleaseItems(payload,"cases","case_id",fieldValue(casesInput)));
            scope.put("issues", selectedReleaseItems(payload,"issues","issue_id",fieldValue(issuesInput)));
            return scope.toString();
        }, () -> {
            advancedOpen = true;
            adv.open = true;
        }, () -> availStages);
        if (targetProfile != null) proposal.selectRepo(activeRepo);
        final String autoGitOps = defaultGitOps;
        final String autoCanary = defaultCanary;
        final String finalActiveRepo = activeRepo;
        final String targetEditId = editingReleaseId;
        final HTMLElement[] resetStageSelHolder = new HTMLElement[1];
        final HTMLElement[] resetReasonHolder = new HTMLElement[1];
        if (isEditing && availStages.size() > 1) {
            HTMLElement resetBox = add(panel, "div", "");
            resetBox.className = "proj-ms-card";
            resetBox.style.setProperty("margin-top", "4px");
            add(resetBox, "strong", "재검증 범위 (선택적 초기화)").className = "proj-ms-label";
            add(resetBox, "p", "배포 스크립트나 워크플로 수정처럼 선행 스테이지와 무관한 변경은 해당 스테이지부터만 재검증할 수 있습니다.").className = "hint";
            HTMLElement resetGrid = add(resetBox, "div", "");
            resetGrid.className = "proj-ms-card-sub";
            HTMLElement resetSel = add(resetGrid, "md-outlined-select", "");
            resetSel.id = "edit-rel-reset-stage";
            resetSel.setAttribute("label", "초기화 시작 스테이지");
            HTMLElement optAll = add(resetSel, "md-select-option", "");
            optAll.setAttribute("value", "");
            optAll.setAttribute("selected", "");
            add(optAll, "div", "전체 스테이지 초기화 (기본, 권장)").setAttribute("slot", "headline");
            for (int si = 1; si < availStages.size(); si++) {
                String sid = availStages.get(si);
                HTMLElement optSt = add(resetSel, "md-select-option", "");
                optSt.setAttribute("value", sid);
                add(optSt, "div", sid + " 부터만 재검증 (선행 스테이지 통과 이력 유지)").setAttribute("slot", "headline");
            }
            HTMLElement reasonEl = relTextField(resetGrid, "edit-rel-reset-reason", "부분 재검증 사유 (선택)",
                    "예: 배포 스크립트/워크플로 수정 (선행 스테이지 무관)", Icons.FILE_LINES);
            reasonEl.style.setProperty("display", "none");
            resetSel.addEventListener("change", evt -> {
                String v = fieldValue(resetSel).trim();
                reasonEl.style.setProperty("display", v.isEmpty() ? "none" : "");
            });
            resetStageSelHolder[0] = resetSel;
            resetReasonHolder[0] = reasonEl;
        }
        HTMLElement actions = add(panel, "div", "");
        actions.className = "form-actions";
        if (isEditing) {
            actionWithIcon(actions, Labels.t("releases.s111", "계획 수정 저장"), () -> {
                String ver = fieldValue(verInput).trim();
                String ttl = fieldValue(titleInput).trim();
                if (ver.isEmpty()) { verInput.focus(); return; }
                if (ttl.isEmpty()) { titleInput.focus(); return; }
                JSONObject patch = new JSONObject();
                patch.put("version", new JSONString(ver));
                patch.put("title", new JSONString(ttl));
                patch.put("release_date", new JSONString(fieldValue(dateInput).trim()));
                patch.put("candidate_sha", new JSONString(fieldValue(shaInput).trim()));
                patch.put("connector", new JSONString(fieldValue(ciInput).trim()));
                patch.put("workflows_csv", new JSONString(fieldValue(wfInput).trim()));
                patch.put("rollback_ref", new JSONString(fieldValue(rbInput).trim()));
                patch.put("cases_csv", new JSONString(fieldValue(casesInput).trim()));
                patch.put("issues_csv", new JSONString(fieldValue(issuesInput).trim()));
                patch.put("deploy_case_id", new JSONString(fieldValue(depCaseInput).trim()));
                if (resetStageSelHolder[0] != null) {
                    String rst = fieldValue(resetStageSelHolder[0]).trim();
                    if (!rst.isEmpty()) {
                        patch.put("reset_from_stage", new JSONString(rst));
                        String rsn = resetReasonHolder[0] != null ? fieldValue(resetReasonHolder[0]).trim() : "";
                        if (!rsn.isEmpty()) patch.put("reset_reason", new JSONString(rsn));
                    }
                }
                editingReleaseId = "";
                hydratedEditReleaseId = "";
                planOpen = false;
                clearReleaseDraftInputs();
                selectedCases.clear();
                selectedRepo = "";
                if (proposal.hasReview()) proposal.addTo(patch);
                appendCustomGatesToPayload(patch, previousPlan, null, fieldValue(dateInput).trim());
                customPlanGates.clear();
                Host.updateReleasePlan(targetEditId, patch.toString());
                Host.go("/releases");
            }, true, Icons.CIRCLE_CHECK_SOLID, false).id = "submit-new-release";
            action(actions, "수정 취소", () -> {
                editingReleaseId = "";
                hydratedEditReleaseId = "";
                clearReleaseDraftInputs();
                planOpen = false;
                selectedCases.clear();
                selectedRepo = "";
                Host.go("/releases");
            }, false);
        } else {
            actionWithIcon(actions, Labels.t("releases.s070", "릴리즈 계획 등록"), () -> {
                String rid = fieldValue(idInput).trim();
                String ver = fieldValue(verInput).trim();
                String ttl = fieldValue(titleInput).trim();
                if (rid.isEmpty()) { idInput.focus(); return; }
                if (ver.isEmpty()) { verInput.focus(); return; }
                if (ttl.isEmpty()) { titleInput.focus(); return; }
                if (targetProfile != null && fieldValue(rbInput).trim().isEmpty()) {
                    adv.open = true;
                    rbInput.focus();
                    return;
                }
                JSONObject body = new JSONObject();
                body.put("release_id", new JSONString(rid));
                body.put("version", new JSONString(ver));
                body.put("title", new JSONString(ttl));
                body.put("release_date", new JSONString(fieldValue(dateInput).trim()));
                String primaryStrat = planStageStrategies.getOrDefault(selectedProjectId, "rolling");
                if (!primaryStrat.isEmpty()) body.put("strategy", new JSONString(primaryStrat));
                if (!selectedTargetIds.isEmpty()) {
                    JSONObject stratMap = new JSONObject();
                    for (String tid : selectedTargetIds) {
                        stratMap.put(tid, new JSONString(planStageStrategies.getOrDefault(tid, "rolling")));
                    }
                    body.put("stage_strategies", stratMap);
                }
                body.put("candidate_sha", new JSONString(fieldValue(shaInput).trim()));
                body.put("connector", new JSONString(fieldValue(ciInput).trim()));
                body.put("workflows_csv", new JSONString(fieldValue(wfInput).trim()));
                if (!selectedProjectId.isEmpty()) {
                    body.put("project_id", new JSONString(selectedProjectId));
                }
                if (!selectedTargetIds.isEmpty()) {
                    JSONArray tArr = new JSONArray();
                    int tIdx = 0;
                    for (String tid : selectedTargetIds) {
                        tArr.set(tIdx++, new JSONString(tid));
                    }
                    body.put("target_ids", tArr);
                }
                if (!finalActiveRepo.isEmpty()) {
                    body.put("target_repo_id", new JSONString(finalActiveRepo));
                }
                String gitOpsAppVal = appInput == null ? "" : fieldValue(appInput).trim();
                if (!autoGitOps.isEmpty() && !gitOpsAppVal.isEmpty()) {
                    body.put("gitops_connector", new JSONString(autoGitOps));
                }
                if (!gitOpsAppVal.isEmpty()) {
                    body.put("gitops_app", new JSONString(gitOpsAppVal));
                }
                if (!autoCanary.isEmpty()) {
                    body.put("canary_connector", new JSONString(autoCanary));
                }
                body.put("rollback_ref", new JSONString(fieldValue(rbInput).trim()));
                body.put("cases_csv", new JSONString(fieldValue(casesInput).trim()));
                body.put("issues_csv", new JSONString(fieldValue(issuesInput).trim()));
                body.put("deploy_case_id", new JSONString(fieldValue(depCaseInput).trim()));
                if (proposal != null) proposal.addTo(body);
                appendCustomGatesToPayload(body, null, projects, fieldValue(dateInput).trim());
                customPlanGates.clear();
                clearReleaseDraftInputs();
                planOpen = false;
                selectedCases.clear();
                selectedRepo = "";
                selectedProjectId = "";
                Host.planRelease(body.toString());
                Host.go("/releases");
            }, true, Icons.PLUS, false).id = "submit-new-release";
            action(actions, Labels.t("releases.proj.cancel", "취소"), () -> {
                clearReleaseDraftInputs();
                planOpen = false;
                Host.go("/releases");
            }, false);
        }

        root().appendChild(panel);
    }

    private JSONArray selectedReleaseItems(JSONObject payload, String list, String key, String csv) {
        JSONArray selected = new JSONArray();
        for (String raw : csv.split(",")) {
            String id = raw.trim();
            if (id.isEmpty()) continue;
            JSONObject summary = new JSONObject();
            summary.put("id", new JSONString(id));
            for (JSONObject item : objects(payload, list)) {
                if (id.equals(str(item,key))) {
                    summary.put("description",new JSONString(str(item,"goal") + str(item,"title")));
                    summary.put("external_ref",new JSONString(str(item,"external_ref")));
                    break;
                }
            }
            selected.set(selected.size(),summary);
        }
        return selected;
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
        Set<String> archivedCaseIds = new LinkedHashSet<>();
        for (JSONObject c : cases) {
            String cid = str(c, "case_id");
            caseById.put(cid, c);
            if (bool(c, "archived")) archivedCaseIds.add(cid);
        }
        Set<String> archivedRelIds = loadArchivedReleases();
        Set<String> archivedRelIssueIds = new LinkedHashSet<>();
        for (JSONObject row : releases) {
            JSONObject r = obj(row, "release");
            if (r == null) continue;
            if (!archivedRelIds.contains(str(r, "release_id"))) continue;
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
            boolean visible = isVisibleGraphIssue(iss)
                    && !bool(iss, "archived")
                    && !archivedRelIssueIds.contains(iid)
                    && (issTargetRel.isEmpty() || !archivedRelIds.contains(issTargetRel))
                    && (issActiveCase.isEmpty() || !archivedCaseIds.contains(issActiveCase));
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
            String fbStatus = str(fb, "status").trim().toLowerCase();
            if (bool(fb, "archived")) continue;
            if ("closed".equals(fbStatus) || "wontfix".equals(fbStatus)) continue;
            if (!linkedIss.isEmpty() && hiddenIssues.containsKey(linkedIss)) continue;
            if (hiddenFeedbacks.containsKey(rawFid) && !visibleFeedbacks.containsKey(rawFid)) continue;
            String fid = "fb:" + rawFid;
            boolean tainted = bool(fb, "tainted");
            List<FlowGraph.Chip> fbChips = new ArrayList<>();
            String ch = str(fb, "channel").trim();
            if (!ch.isEmpty()) fbChips.add(new FlowGraph.Chip(ch, "neutral", null));
            String fbStLabel = fbStatus.isEmpty() ? "접수됨" : issueStatusLabel(fbStatus);
            String fbStTone = ("verified".equals(fbStatus) || "released".equals(fbStatus)) ? "done"
                    : ("in_case".equals(fbStatus) ? "active" : "warn");
            fbChips.add(new FlowGraph.Chip(fbStLabel, fbStTone, null));
            fbChips.add(new FlowGraph.Chip(tainted ? "오염 격리" : "내부 신호", tainted ? "warn" : "done", null));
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
            String sev = str(iss, "severity").trim();
            String sevTone = ("critical".equalsIgnoreCase(sev) || "high".equalsIgnoreCase(sev) || "p0".equalsIgnoreCase(sev) || "p1".equalsIgnoreCase(sev))
                    ? "error" : (("medium".equalsIgnoreCase(sev) || "p2".equalsIgnoreCase(sev)) ? "warn" : "neutral");
            List<FlowGraph.Chip> issChips = new ArrayList<>();
            if (!sev.isEmpty()) issChips.add(new FlowGraph.Chip(sev, sevTone, null));
            String stTone = ("verified".equals(status) || "released".equals(status)) ? "done"
                    : ("in_case".equals(status) ? "active" : "warn");
            issChips.add(new FlowGraph.Chip(issueStatusLabel(status), stTone, null));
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
            String badgeText = tainted ? Labels.t("releases.s006", "오염 주의") : issueStatusLabel(status);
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
                    edges.add(new FlowGraph.Edge("fb:" + fref.isString().stringValue(), nid, tainted ? "dashed" : "normal", ""));
                }
            }
            String activeCase = str(iss, "active_case_id");
            String targetRel = str(iss, "target_release_id");
            boolean caseHidden = !activeCase.isEmpty() && archivedCaseIds.contains(activeCase);
            boolean relHidden = !targetRel.isEmpty() && archivedRelIds.contains(targetRel);
            if (!activeCase.isEmpty() && !caseHidden) {
                ensureCaseNode(activeCase, caseById, placedCases, knownNodes, nodes);
                edges.add(new FlowGraph.Edge(nid, "case:" + activeCase, "active", ""));
                if (!targetRel.isEmpty() && !relHidden) {
                    edges.add(new FlowGraph.Edge("case:" + activeCase, "rel:" + targetRel, "active", ""));
                }
            } else if (!targetRel.isEmpty() && !relHidden) {
                edges.add(new FlowGraph.Edge(nid, "rel:" + targetRel, "normal", ""));
            }
        }

        for (JSONObject row : releases) {
            JSONObject r = obj(row, "release");
            String cardStage = "__unassigned__".equals(selectedGraphStage) ? "" : selectedGraphStage;
        JSONObject ready = stageReadinessFor(row, cardStage);
            if (r == null) continue;
            String rid = str(r, "release_id");
            if (archivedRelIds.contains(rid)) continue;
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
                if (archivedCaseIds.contains(cid)) continue;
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

        // Also place unreleased, non-archived cases so operators can check them directly in the graph to bundle a release.
        for (JSONObject c : cases) {
            String cid = str(c, "case_id");
            if (cid.isEmpty() || bool(c, "released") || bool(c, "archived") || archivedCaseIds.contains(cid)) continue;
            ensureCaseNode(cid, caseById, placedCases, knownNodes, nodes);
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
                if (selectedCases.isEmpty()) bar.setAttribute("hidden", "");
                String info = "선택된 케이스 " + selectedCases.size() + "개" + (selectedRepo.isEmpty() ? "" : " (저장소: " + selectedRepo + ")");
                add(bar, "span", info).className = "trace-select-info";
                HTMLElement barBtns = add(bar, "div", "");
                barBtns.className = "trace-select-actions";
                HTMLElement createBtn = actionWithIcon(barBtns, "선택한 " + selectedCases.size() + "개 케이스로 릴리즈 만들기", () -> {
                    planOpen = true;
                    Host.go("/releases/new");
                }, true, Icons.ROCKET_SOLID, false);
                createBtn.classList.add("trace-create-rel-btn");
                action(barBtns, Labels.t("releases.s102", "선택 해제"), () -> {
                    selectedCases.clear();
                    selectedRepo = "";
                    syncSelectionInPlace(caseById);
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
        String repoId = c == null ? "" : str(c, "repo_id").trim();
        boolean isReleased = c != null && bool(c, "released");
        String gateMeta = c == null ? "" : (Labels.t("releases.s007", "관문 ") + str(c, "gates_passed") + "/" + str(c, "gates_total"));
        String meta = repoId.isEmpty() ? gateMeta : ("[" + repoId + "] " + gateMeta);
        String tone = ("verified".equals(st) || "closed".equals(st)) ? "done"
                : (("at_risk".equals(st) || "blocked_on_decision".equals(st)) ? "error" : "active");
        boolean selectable = Host.canManage() && !isReleased;
        boolean isSel = selectedCases.contains(cid);
        boolean disabled = selectable && !selectedRepo.isEmpty() && !repoId.isEmpty() && !selectedRepo.equals(repoId);
        String tip = disabled
                ? ("같은 저장소(" + selectedRepo + ")의 케이스만 함께 릴리즈할 수 있습니다")
                : (isSel ? "릴리즈 선택 해제" : "릴리즈에 포함할 케이스로 선택");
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
                () -> toggleCaseSelection(cid, caseById)
        ).withChips(caseChips));
    }

    private void renderOrPatchMilestoneKanban(List<JSONObject> projects, List<JSONObject> releases, List<JSONObject> cases, List<JSONObject> connectors, boolean workspaceTests) {
        Map<String, JSONObject> projectById = new LinkedHashMap<>();
        if (projects != null) {
            for (JSONObject p : projects) {
                String pid = str(p, "project_id").trim();
                if (!pid.isEmpty()) projectById.put(pid, p);
            }
        }
        List<JSONObject> allMilestones = new ArrayList<>();
        List<JSONObject> milestoneRels = new ArrayList<>();
        List<JSONObject> milestoneRows = new ArrayList<>();
        List<String> owners = new ArrayList<>();
        List<String> relIds = new ArrayList<>();
        List<JSONObject> dispatches = new ArrayList<>();
        List<Boolean> finalizedFlags = new ArrayList<>();
        List<String> waiveDecIds = new ArrayList<>();
        List<String> defaultCaseIds = new ArrayList<>();
        String fallbackCase = cases.isEmpty() ? "" : str(cases.get(0), "case_id");
        Set<String> archivedRelIds = loadArchivedReleases();
        int hiddenFinalized = 0;
        for (JSONObject row : releases) {
            JSONObject r = obj(row, "release");
            if (r == null) continue;
            String rid = str(r, "release_id");
            String rState = str(r, "state");
            boolean fin = "released".equals(rState) || "rolled_back".equals(rState);
            if (archivedRelIds.contains(rid) || (fin && !showFinalizedMilestones)) {
                hiddenFinalized += values(r, "test_schedule").size();
                continue;
            }
            JSONObject dep = obj(r, "deployment");
            String depCase = dep == null ? "" : str(dep, "deploy_case_id");
            if (depCase.isEmpty()) {
                List<JSONValue> inc = values(r, "included_cases");
                if (!inc.isEmpty() && inc.get(0).isString() != null) depCase = inc.get(0).isString().stringValue();
            }
            if (depCase.isEmpty()) depCase = fallbackCase;
            JSONObject waives = obj(row, "approved_waive_decisions");
            String relLabel = formatReleaseLabel(rid, str(r, "version"));
            for (JSONValue mv : values(r, "test_schedule")) {
                if (mv.isObject() != null) {
                    JSONObject mObj = mv.isObject();
                    allMilestones.add(mObj);
                    milestoneRels.add(r);
                    milestoneRows.add(row);
                    JSONObject receipts = obj(r,"test_dispatches");
                    String mStageId = str(mObj, "stage_id").trim();
                    String mWf = str(mObj, "workflow").trim();
                    JSONObject dispObj = null;
                    if (receipts != null && !mWf.isEmpty()) {
                        if (!mStageId.isEmpty()) dispObj = obj(receipts, mStageId + ":" + mWf);
                        if (dispObj == null) dispObj = obj(receipts, mWf);
                    }
                    dispatches.add(dispObj);
                    owners.add(relLabel);
                    relIds.add(rid);
                    finalizedFlags.add(fin);
                    waiveDecIds.add(str(waives, str(mObj, "milestone_id")));
                    defaultCaseIds.add(depCase);
                }
            }
        }
        if (allMilestones.isEmpty() && hiddenFinalized == 0) {
            kanbanLanesEl = null;
            kanbanCardEls.clear();
            kanbanCardSigs.clear();
            kanbanCardLanes.clear();
            return;
        }

        final int finalHidden = hiddenFinalized;
        if (allMilestones.isEmpty() && hiddenFinalized > 0) {
            kanbanLanesEl = null;
            kanbanCardEls.clear();
            kanbanCardSigs.clear();
            kanbanCardLanes.clear();
            panel("milestones", () -> {
                HTMLElement bar = add(root(), "div", "");
                bar.className = "flow-panel rel-archive-bar";
                add(bar, "span", "진행 중인 검증 항목이 없습니다. (종료된 릴리즈 관문 " + finalHidden + "건 아카이브됨)");
                action(bar, "종료된 관문 보기", () -> {
                    showFinalizedMilestones = true;
                    if (!lastSource.isEmpty()) render(lastSource, lastDetail);
                }, false);
            }, "empty-archived", hiddenFinalized);
            return;
        }

        boolean canManage = Host.canManage() || workspaceTests;
        panel("milestones", () -> {
            kanbanCardEls.clear();
            kanbanCardSigs.clear();
            kanbanCardLanes.clear();
            HTMLElement lanes = kanbanBoard(
                    root(),
                    "TEST MILESTONE KANBAN",
                    Labels.t("releases.s018", "검증 관문 보드"),
                    Labels.t("releases.s019", "총 ") + allMilestones.size() + Labels.t("releases.s020", "개 관문"),
                    "milestone-board"
            );
            if (finalHidden > 0 || showFinalizedMilestones) {
                Element panelHead = lanes.parentElement == null ? null : lanes.parentElement.querySelector(".panel-head");
                if (panelHead != null) {
                    action(panelHead, showFinalizedMilestones ? "종료된 관문 숨기기" : ("종료된 관문 " + finalHidden + "건 보기"), () -> {
                        showFinalizedMilestones = !showFinalizedMilestones;
                        if (!lastSource.isEmpty()) render(lastSource, lastDetail);
                    }, false);
                }
            }
            kanbanLanesEl = lanes;
            kanbanLanePending = kanbanLaneWithIcon(lanes, Labels.t("releases.s021", "대기"), "neutral", Icons.CLOCK);
            kanbanLaneRunning = kanbanLaneWithIcon(lanes, Labels.t("releases.s022", "검증 진행 중"), "active", Icons.GEARS);
            kanbanLanePassed = kanbanLaneWithIcon(lanes, Labels.t("releases.s023", "통과 및 면제"), "done", Icons.CIRCLE_CHECK_SOLID);
            kanbanLaneFailed = kanbanLaneWithIcon(lanes, Labels.t("releases.s024", "실패 및 차단"), "error", Icons.BAN);
            if (canManage) {
                wireKanbanDropLane(kanbanLanePending, "pending");
                wireKanbanDropLane(kanbanLaneRunning, "running");
                wireKanbanDropLane(kanbanLanePassed, "passed");
                wireKanbanDropLane(kanbanLaneFailed, "failed");
            }
            finishKanban(lanes, null, 1);
        }, "board", showFinalizedMilestones, finalHidden > 0, canManage, workspaceTests);

        if (kanbanLanesEl == null) return;
        HTMLElement lanePending = kanbanLanePending;
        HTMLElement laneRunning = kanbanLaneRunning;
        HTMLElement lanePassed = kanbanLanePassed;
        HTMLElement laneFailed = kanbanLaneFailed;
        Set<String> seenKeys = new LinkedHashSet<>();
        int[] laneCounts = new int[4];
        for (int i = 0; i < allMilestones.size(); i++) {
            JSONObject m = allMilestones.get(i);
            JSONObject mRel = milestoneRels.get(i);
            String relId = relIds.get(i);
            String msId = str(m, "milestone_id");
            String stageId = str(m, "stage_id").trim();
            List<String> blockingUps = pendingUpstreamStagesForMilestone(mRel, stageId);
            boolean stageLocked = !blockingUps.isEmpty();
            boolean relFin = finalizedFlags.get(i);
            String approvedWaiveId = waiveDecIds.get(i);
            String defCase = defaultCaseIds.get(i);
            String status = str(m, "status");
            boolean isManualMilestone = str(m, "workflow").isEmpty() && str(m, "script").isEmpty();
            String effectiveStatus = (!stageLocked && !relFin && isManualMilestone && (status.isEmpty() || "pending".equals(status)))
                    ? "running" : status;
            HTMLElement target;
            String laneKey;
            String tone;
            String badge;
            if (stageLocked) {
                target = lanePending; laneKey = "pending"; laneCounts[0]++; tone = "neutral"; badge = Labels.t("releases.msLocked", "선행 스테이지 대기");
            } else {
                switch (effectiveStatus) {
                    case "running":
                        target = laneRunning; laneKey = "running"; laneCounts[1]++; tone = "active"; badge = Labels.t("releases.s025", "진행 중"); break;
                    case "passed":
                        target = lanePassed; laneKey = "passed"; laneCounts[2]++; tone = "done"; badge = Labels.t("releases.s026", "통과"); break;
                    case "waived":
                        target = lanePassed; laneKey = "passed"; laneCounts[2]++; tone = "warn"; badge = Labels.t("releases.s027", "승인 면제"); break;
                    case "failed":
                        target = laneFailed; laneKey = "failed"; laneCounts[3]++; tone = "error"; badge = Labels.t("releases.s028", "실패"); break;
                    default:
                        target = lanePending; laneKey = "pending"; laneCounts[0]++; tone = "neutral"; badge = Labels.t("releases.s029", "대기"); break;
                }
            }
            String cardKey = relId + ":" + msId;
            seenKeys.add(cardKey);
            JSONObject receiptSig = dispatches.get(i);
            String cardSig = m.toString() + "|" + laneKey + "|" + badge + "|" + stageLocked + "|" + String.join(",", blockingUps)
                    + "|" + relFin + "|" + approvedWaiveId + "|" + defCase + "|" + owners.get(i) + "|" + (receiptSig == null ? "" : receiptSig.toString());
            HTMLElement existingEl = kanbanCardEls.get(cardKey);
            if (existingEl != null && existingEl.isConnected && cardSig.equals(kanbanCardSigs.get(cardKey)) && laneKey.equals(kanbanCardLanes.get(cardKey))) {
                continue;
            }
            HTMLElement stagingHost = (HTMLElement) DomGlobal.document.createElement("div");
            HTMLElement card = subCardIn(stagingHost, owners.get(i) + " / " + msId,
                    str(m, "title"), badge, tone);
            card.setAttribute("data-milestone-key", cardKey);
            card.setAttribute("data-milestone-title", str(m, "title"));
            if (stageLocked) card.classList.add("is-stage-locked");
            boolean isManualEditable = canManage && !relFin && !stageLocked && str(m, "workflow").isEmpty();
            if (isManualEditable) {
                final String curStatus = effectiveStatus.isEmpty() ? "pending" : effectiveStatus;
                card.setAttribute("draggable", "true");
                card.classList.add("is-draggable");
                card.addEventListener("dragstart", evt -> {
                    draggingMsRelId = relId;
                    draggingMsId = msId;
                    draggingMsStatus = curStatus;
                    card.classList.add("is-dragging");
                    DragEvent de = (DragEvent) evt;
                    if (de.dataTransfer != null) {
                        de.dataTransfer.effectAllowed = "move";
                        de.dataTransfer.setData("text/plain", relId + ":" + msId);
                    }
                });
                card.addEventListener("dragend", evt -> {
                    draggingMsRelId = "";
                    draggingMsId = "";
                    draggingMsStatus = "";
                    card.classList.remove("is-dragging");
                    NodeList<Element> dropped = DomGlobal.document.querySelectorAll(".lane.is-drop-target");
                    for (int di = 0; di < dropped.length; di++) {
                        dropped.item(di).classList.remove("is-drop-target");
                    }
                });
            }
            List<String> cardLabels = strings(m, "labels");
            String dueDate = str(m, "due_date").trim();
            final boolean modalEditable = canManage && !relFin && !stageLocked;
            {
                HTMLElement stRow = add(card, "div", "");
                stRow.className = "ms-stage-row";
                if (!stageId.isEmpty()) {
                    HTMLElement stChip = add(stRow, "button", stageId);
                    stChip.setAttribute("type", "button");
                    stChip.className = "ms-stage-chip is-link";
                    stChip.setAttribute("title", "배포 스테이지 편집 화면으로 이동");
                    stChip.addEventListener("click", evt -> Host.go("/releases/stages/" + URL.encodePathSegment(stageId)));
                }
                for (String lbl : cardLabels) {
                    HTMLElement lc = add(stRow, "span", lbl);
                    lc.className = "ms-label-chip " + labelColorClass(lbl);
                }
                if (!dueDate.isEmpty()) {
                    String dueTone = dueDateUrgencyTone(dueDate, "passed".equals(status) || "waived".equals(status));
                    HTMLElement dc = add(stRow, "span", dueDate);
                    dc.className = "ms-due-chip " + dueTone;
                    dc.setAttribute("title", "마감일: " + dueDate);
                }
                HTMLElement openModalBtn = add(stRow, "button", modalEditable ? "상세 / 편집" : "상세 보기");
                openModalBtn.setAttribute("type", "button");
                openModalBtn.className = "ms-detail-open-btn ms-stage-row-action";
                openModalBtn.addEventListener("mousedown", evt -> evt.stopPropagation());
                openModalBtn.addEventListener("click", evt -> {
                    evt.stopPropagation();
                    openMilestoneDetailModal(relId, msId, stageId, mRel, m, badge, tone, modalEditable);
                });
            }
            if (stageLocked) {
                HTMLElement lockBanner = add(card, "div", "");
                lockBanner.className = "ms-lock-banner";
                Icons.inline(lockBanner, Icons.LOCK);
                add(lockBanner, "span", "선행 스테이지(" + String.join(", ", blockingUps) + ") 배포 완료 후 검증이 열립니다");
            }
            String ownerSeat = str(m, "owner_seat").trim();
            if (isManualEditable) {
                HTMLElement ownerRow = add(card, "div", "");
                ownerRow.className = "ms-owner-row";
                add(ownerRow, "span", Labels.t("releases.s030", "담당자")).className = "ms-owner-label";
                HTMLInputElement ownerInput = (HTMLInputElement) DomGlobal.document.createElement("input");
                ownerInput.type = "text";
                ownerInput.className = "ms-owner-input";
                ownerInput.value = ownerSeat;
                ownerInput.placeholder = "담당자 입력...";
                ownerInput.setAttribute("aria-label", "담당자");
                ownerInput.addEventListener("mousedown", evt -> evt.stopPropagation());
                ownerInput.addEventListener("dragstart", evt -> { evt.preventDefault(); evt.stopPropagation(); });
                final String[] savedOwner = new String[]{ownerSeat};
                Runnable commitOwner = () -> {
                    String next = ownerInput.value == null ? "" : ownerInput.value.trim();
                    if (!next.equals(savedOwner[0])) {
                        savedOwner[0] = next;
                        Host.setMilestoneOwner(relId, msId, next);
                    }
                };
                ownerInput.addEventListener("blur", evt -> commitOwner.run());
                ownerInput.addEventListener("keydown", evt -> {
                    KeyboardEvent ke = (KeyboardEvent) evt;
                    if ("Enter".equals(ke.key)) {
                        ke.preventDefault();
                        ownerInput.blur();
                    }
                });
                ownerRow.appendChild(ownerInput);
            } else if (!ownerSeat.isEmpty()) {
                fieldInternalLink(card, Labels.t("releases.s030", "담당자"), ownerSeat, "/seats/" + URL.encodePathSegment(ownerSeat));
            }
            List<JSONObject> checklist = objects(m, "checklist");
            if (!checklist.isEmpty()) {
                renderMilestoneChecklist(card, relId, msId, checklist, modalEditable);
            }
            List<JSONObject> comments = objects(m, "comments");
            List<JSONObject> attachments = objects(m, "attachments");
            if (!comments.isEmpty() || !attachments.isEmpty()) {
                HTMLElement trelloBar = add(card, "div", "");
                trelloBar.className = "ms-trello-bar";
                HTMLElement metaCounts = add(trelloBar, "div", "");
                metaCounts.className = "ms-trello-counts";
                if (!comments.isEmpty()) {
                    JSONObject lastComment = comments.get(comments.size() - 1);
                    String lastPreview = str(lastComment, "body").trim();
                    HTMLElement cBtn = add(metaCounts, "button", "💬 " + comments.size());
                    cBtn.setAttribute("type", "button");
                    cBtn.className = "ms-meta-pill ms-meta-btn";
                    cBtn.setAttribute("title", lastPreview.isEmpty() ? ("코멘트 " + comments.size() + "건 보기") : lastPreview);
                    cBtn.addEventListener("mousedown", evt -> evt.stopPropagation());
                    cBtn.addEventListener("click", evt -> {
                        evt.stopPropagation();
                        openMilestoneDetailModal(relId, msId, stageId, mRel, m, badge, tone, modalEditable);
                    });
                }
                if (!attachments.isEmpty()) {
                    int maxInlineAtts = 3;
                    int shown = Math.min(attachments.size(), maxInlineAtts);
                    for (int ai = 0; ai < shown; ai++) {
                        JSONObject att = attachments.get(ai);
                        String u = str(att, "url").trim();
                        String title = str(att, "title").trim();
                        if (title.isEmpty()) title = formatExternalLinkLabel(u);
                        if (title.isEmpty()) title = "첨부파일 " + (ai + 1);
                        boolean isLocalApi = u.startsWith("/api/releases/") && u.contains("/attachments/");
                        if (isSafeHttpUrl(u) || isLocalApi) {
                            String href = isLocalApi ? (basePathPrefix() + u) : u;
                            HTMLElement aLink = add(metaCounts, "a", "📎 " + title);
                            aLink.className = "ms-meta-pill ms-meta-link";
                            aLink.setAttribute("href", href);
                            aLink.setAttribute("target", "_blank");
                            aLink.setAttribute("rel", "noopener noreferrer");
                            aLink.setAttribute("title", title + " 열기");
                            aLink.addEventListener("mousedown", evt -> evt.stopPropagation());
                            aLink.addEventListener("click", evt -> evt.stopPropagation());
                        } else {
                            HTMLElement aBtn = add(metaCounts, "button", "📎 " + title);
                            aBtn.setAttribute("type", "button");
                            aBtn.className = "ms-meta-pill ms-meta-btn";
                            aBtn.setAttribute("title", title + " 상세 보기");
                            aBtn.addEventListener("mousedown", evt -> evt.stopPropagation());
                            aBtn.addEventListener("click", evt -> {
                                evt.stopPropagation();
                                openMilestoneDetailModal(relId, msId, stageId, mRel, m, badge, tone, modalEditable);
                            });
                        }
                    }
                    if (attachments.size() > maxInlineAtts) {
                        int extra = attachments.size() - maxInlineAtts;
                        HTMLElement moreBtn = add(metaCounts, "button", "📎 +" + extra);
                        moreBtn.setAttribute("type", "button");
                        moreBtn.className = "ms-meta-pill ms-meta-btn";
                        moreBtn.setAttribute("title", "첨부파일 " + attachments.size() + "건 전체 보기");
                        moreBtn.addEventListener("mousedown", evt -> evt.stopPropagation());
                        moreBtn.addEventListener("click", evt -> {
                            evt.stopPropagation();
                            openMilestoneDetailModal(relId, msId, stageId, mRel, m, badge, tone, modalEditable);
                        });
                    }
                }
            }
            field(card, Labels.t("releases.s031", "목표 일정"), str(m, "planned_date"));
            String artUri = str(m, "artifact_uri").trim();
            if (!artUri.isEmpty()) {
                if (isSafeHttpUrl(artUri)) {
                    fieldExternalLink(card, Labels.t("releases.s032", "증적 산출물"), formatExternalLinkLabel(artUri), artUri);
                } else {
                    field(card, Labels.t("releases.s032", "증적 산출물"), artUri);
                }
            }
            List<String> covered = new ArrayList<>();
            for (JSONValue id : values(m, "covers")) if (id.isString() != null && !id.isString().stringValue().trim().isEmpty()) covered.add(id.isString().stringValue().trim());
            if (!covered.isEmpty()) {
                fieldCaseLinks(card, Labels.t("releases.covers", "검증 대상"), covered);
            }
            for (JSONObject ev : objects(m,"evidence")) {
                field(card,str(ev,"name"),(str(ev,"value")+" "+str(ev,"unit")).trim());
                String evUrl = str(ev, "url").trim();
                if (!evUrl.isEmpty()) {
                    if (isSafeHttpUrl(evUrl)) {
                        fieldExternalLink(card, Labels.t("releases.evidenceURL", "보고서 URL"), formatExternalLinkLabel(evUrl), evUrl);
                    } else {
                        field(card, Labels.t("releases.evidenceURL", "보고서 URL"), evUrl);
                    }
                }
            }
            if (!str(m,"workflow").isEmpty()) {
                String wfName = str(m, "workflow").trim();
                String wfUrl = buildWorkflowBlobUrl(milestoneRows.get(i), mRel, connectors, wfName, artUri);
                if (isSafeHttpUrl(wfUrl)) {
                    fieldExternalLink(card, "CI", wfName, wfUrl);
                } else {
                    field(card, "CI", wfName);
                }
                JSONObject wfInputs = obj(m, "workflow_inputs");
                if (wfInputs != null && !wfInputs.keySet().isEmpty()) {
                    String mStageKey = str(m, "stage_id").trim();
                    if (mStageKey.isEmpty()) mStageKey = str(mRel, "project_id").trim();
                    JSONObject stageProj = mStageKey.isEmpty() ? null : projectById.get(mStageKey);
                    Map<String, String> inputVars = buildWorkflowInputVars(mRel, stageProj, m);
                    List<String> kvList = new ArrayList<>();
                    for (String k : wfInputs.keySet()) {
                        kvList.add(k + "=" + resolveWorkflowInputTemplate(str(wfInputs, k), inputVars));
                    }
                    field(card, Labels.t("releases.workflowInputs", "CI 파라미터"), String.join(", ", kvList));
                }
                if (!stageLocked) {
                    JSONObject receipt = dispatches.get(i);
                    if (receipt != null && !str(receipt,"state").isEmpty()) {
                        String state = str(receipt,"state");
                        field(card,Labels.t("releases.dispatchState","CI 실행 요청"),Labels.t("releases.dispatch."+state,state));
                        String runId = str(receipt, "run_id").trim();
                        if (!runId.isEmpty()) {
                            if (isSafeHttpUrl(artUri)) {
                                fieldExternalLink(card, "Run ID", "#" + runId, artUri);
                            } else {
                                field(card, "Run ID", runId);
                            }
                        }
                    }
                }
                if (!str(m,"environment").isEmpty()) field(card, Labels.t("releases.testEnvironment","테스트 환경"),str(m,"environment"));
                if (!str(m,"test_kind").isEmpty()) field(card, Labels.t("releases.testKind","테스트 종류"),str(m,"test_kind"));
                if (!stageLocked && !relFin && (canManage || workspaceTests)) {
                    HTMLElement ciFoot = add(card, "footer", "");
                    ciFoot.className = "ms-card-footer";
                    final String targetWf = str(m, "workflow");
                    final String targetSt = stageId;
                    textActionWithIcon(ciFoot, Labels.t("releases.rerunWorkflow", "이 워크플로만 재실행"),
                            () -> Host.rerunReleaseTest(relId, targetSt, targetWf, true), Icons.GEARS);
                }
            } else if (!str(m, "script").isEmpty()) {
                String scriptLabel = str(m, "script") + (bool(m, "detached") ? " (detached)" : "");
                field(card, Labels.t("releases.scriptPath", "실행 스크립트"), scriptLabel);
                if (!stageLocked && !relFin && (canManage || workspaceTests)) {
                    HTMLElement scFoot = add(card, "footer", "");
                    scFoot.className = "ms-card-footer";
                    final String targetSt = stageId;
                    final String targetMs = msId;
                    textActionWithIcon(scFoot, Labels.t("releases.rerunScript", "스크립트 실행 / 재실행"),
                            () -> Host.rerunReleaseScript(relId, targetSt, targetMs, true), Icons.GEARS);
                }
            } else if (!stageLocked && canManage && !relFin) {
                HTMLElement evidenceBox = add(card, "details", "");
                evidenceBox.className = "ms-drawer-box";
                HTMLElement evSum = add(evidenceBox, "summary", "");
                evSum.className = "ms-drawer-summary";
                Icons.inline(evSum, Icons.FILE_LINES);
                add(evSum, "span", Labels.t("releases.recordEvidence","측정 결과 기록"));
                HTMLElement evBody = add(evidenceBox, "div", "");
                evBody.className = "ms-drawer-body";
                HTMLElement name = relTextField(evBody,"",Labels.t("releases.metric","측정 항목"),"",Icons.FILE_LINES);
                HTMLElement value = relTextField(evBody,"",Labels.t("releases.value","결과값"),"",Icons.FILE_LINES);
                HTMLElement unit = relTextField(evBody,"",Labels.t("releases.unit","단위"),"",Icons.FILE_LINES);
                HTMLElement url = relTextField(evBody,"",Labels.t("releases.evidenceURL","보고서 URL"),"",Icons.FILE_LINES);
                HTMLElement evAct = add(evBody, "div", "");
                evAct.className = "ms-drawer-actions";
                action(evAct, Labels.t("releases.saveEvidence","결과 저장"), () -> {
                    if (fieldValue(name).trim().isEmpty()) {name.focus(); return;}
                    if (fieldValue(value).trim().isEmpty()) {value.focus(); return;}
                    JSONObject ev = new JSONObject();
                    ev.put("name",new JSONString(fieldValue(name).trim()));
                    ev.put("value",new JSONString(fieldValue(value).trim()));
                    ev.put("unit",new JSONString(fieldValue(unit).trim()));
                    ev.put("url",new JSONString(fieldValue(url).trim()));
                    JSONArray entries = new JSONArray();
                    entries.set(0,ev);
                    Host.recordTestEvidence(relId,msId,effectiveStatus,"",approvedWaiveId,entries.toString());
                },false);
                HTMLElement foot = add(card, "footer", "");
                foot.className = "ms-card-footer";
                if (!"passed".equals(effectiveStatus)) {
                    HTMLElement passBtn = textActionWithIcon(foot, Labels.t("releases.s071", "통과 처리"),
                            () -> Host.updateReleaseMilestone(relId, msId, "passed", "", ""), Icons.CIRCLE_CHECK_SOLID);
                    passBtn.classList.add("ms-pass-btn");
                }
                if (!"running".equals(effectiveStatus) && !"passed".equals(effectiveStatus) && !"waived".equals(effectiveStatus)) {
                    textActionWithIcon(foot, Labels.t("releases.s072", "진행 시작"),
                            () -> Host.updateReleaseMilestone(relId, msId, "running", "", ""), Icons.GEARS);
                }
                if (!"failed".equals(status) && !"passed".equals(status) && !"waived".equals(status)) {
                    HTMLElement failBtn = textActionWithIcon(foot, Labels.t("releases.s073", "실패 처리"),
                            () -> Host.updateReleaseMilestone(relId, msId, "failed", "", ""), Icons.BAN);
                    failBtn.classList.add("ms-fail-btn");
                }
                if (!approvedWaiveId.isEmpty() && !"waived".equals(status) && !"passed".equals(status)) {
                    textActionWithIcon(foot, Labels.t("releases.s074", "승인 면제 적용"),
                            () -> Host.updateReleaseMilestone(relId, msId, "waived", "", approvedWaiveId), Icons.SHIELD_CHECK);
                }
                if (!"passed".equals(status) && !"waived".equals(status) && approvedWaiveId.isEmpty()) {
                    HTMLElement wBox = add(card, "details", "");
                    wBox.className = "ms-drawer-box waive-request-box";
                    HTMLElement wSum = add(wBox, "summary", "");
                    wSum.className = "ms-drawer-summary";
                    Icons.inline(wSum, Icons.SHIELD_CHECK);
                    add(wSum, "span", Labels.t("releases.s075", "면제 승인 요청"));
                    HTMLElement wGrid = add(wBox, "div", "");
                    wGrid.className = "ms-drawer-body";
                    HTMLElement wCase = relTextField(wGrid, "", Labels.t("releases.s069", "배포 주관 케이스 ID"), defCase.isEmpty() ? "CASE-18" : defCase, Icons.FOLDER_OPEN);
                    if (!defCase.isEmpty()) setFieldValue(wCase, defCase);
                    HTMLElement wReason = relTextField(wGrid, "", Labels.t("releases.s076", "면제 사유"), "긴급 보안 핫픽스 우선 배포", Icons.FILE_LINES);
                    HTMLElement wAct = add(wGrid, "div", "");
                    wAct.className = "ms-drawer-actions";
                    actionWithIcon(wAct, Labels.t("releases.s077", "면제 결정 상정"), () -> {
                        String cid = fieldValue(wCase).trim();
                        String rsn = fieldValue(wReason).trim();
                        if (cid.isEmpty()) { wCase.focus(); return; }
                        if (rsn.isEmpty()) { wReason.focus(); return; }
                        Host.requestMilestoneWaive(relId, msId, cid, rsn);
                    }, false, Icons.SHIELD_CHECK, false);
                }
            }
            if (existingEl != null && existingEl.isConnected && laneKey.equals(kanbanCardLanes.get(cardKey)) && existingEl.parentNode != null) {
                existingEl.parentNode.replaceChild(card, existingEl);
            } else {
                if (existingEl != null && existingEl.parentNode != null) {
                    existingEl.parentNode.removeChild(existingEl);
                }
                target.appendChild(card);
            }
            kanbanCardEls.put(cardKey, card);
            kanbanCardSigs.put(cardKey, cardSig);
            kanbanCardLanes.put(cardKey, laneKey);
        }
        List<String> staleCardKeys = new ArrayList<>();
        for (String existingKey : kanbanCardEls.keySet()) {
            if (!seenKeys.contains(existingKey)) staleCardKeys.add(existingKey);
        }
        for (String staleKey : staleCardKeys) {
            HTMLElement el = kanbanCardEls.remove(staleKey);
            if (el != null && el.parentNode != null) el.parentNode.removeChild(el);
            kanbanCardSigs.remove(staleKey);
            kanbanCardLanes.remove(staleKey);
        }
        if (kanbanLanesEl.parentElement instanceof HTMLElement) {
            updateBoardCounts(
                    (HTMLElement) kanbanLanesEl.parentElement,
                    new HTMLElement[]{lanePending, laneRunning, lanePassed, laneFailed},
                    laneCounts,
                    Labels.t("releases.s019", "총 ") + allMilestones.size() + Labels.t("releases.s020", "개 관문")
            );
        }
    }

    private void appendCustomGatesToPayload(JSONObject target, JSONObject existingRel, List<JSONObject> projects, String relDate) {
        if (customPlanGates.isEmpty()) return;
        JSONArray sched = target.get("test_schedule") != null && target.get("test_schedule").isArray() != null
                ? target.get("test_schedule").isArray() : new JSONArray();
        if (sched.size() == 0 && existingRel != null) {
            for (JSONObject m : objects(existingRel, "test_schedule")) {
                sched.set(sched.size(), m);
            }
        } else if (sched.size() == 0 && projects != null) {
            // Preserve stage default manual milestones when adding custom gates on new release
            for (JSONObject p : projects) {
                String pid = str(p, "project_id").trim();
                if (!selectedTargetIds.contains(pid) && !pid.equals(selectedProjectId)) continue;
                for (JSONObject ms : objects(p, "milestones")) {
                    if ("ci_auto".equals(str(ms, "mode"))) continue;
                    JSONObject item = new JSONObject();
                    item.put("milestone_id", new JSONString(str(ms, "milestone_id")));
                    item.put("stage_id", new JSONString(pid));
                    item.put("title", new JSONString(str(ms, "title")));
                    item.put("planned_date", new JSONString(relDate));
                    item.put("status", new JSONString("pending"));
                    List<String> chk = strings(ms, "checklist");
                    if (!chk.isEmpty()) {
                        JSONArray ca = new JSONArray();
                        for (int k = 0; k < chk.size(); k++) {
                            JSONObject co = new JSONObject();
                            co.put("id", new JSONString("chk-" + (k + 1)));
                            co.put("label", new JSONString(chk.get(k)));
                            co.put("checked", com.google.gwt.json.client.JSONBoolean.getInstance(false));
                            ca.set(k, co);
                        }
                        item.put("checklist", ca);
                    }
                    sched.set(sched.size(), item);
                }
            }
        }
        int seq = sched.size() + 1;
        for (CustomGateDraft g : customPlanGates) {
            if (g.title == null || g.title.trim().isEmpty()) continue;
            JSONObject mo = new JSONObject();
            mo.put("milestone_id", new JSONString("custom-" + seq++));
            if (!g.stageId.isEmpty()) mo.put("stage_id", new JSONString(g.stageId));
            mo.put("title", new JSONString(g.title.trim()));
            if (!g.owner.isEmpty()) mo.put("owner_seat", new JSONString(g.owner.trim()));
            mo.put("planned_date", new JSONString(relDate));
            if (!g.dueDate.isEmpty()) mo.put("due_date", new JSONString(g.dueDate.trim()));
            mo.put("status", new JSONString("pending"));
            if (!g.labelsCsv.isEmpty()) {
                JSONArray la = new JSONArray();
                for (String raw : g.labelsCsv.split(",")) {
                    String t = raw.trim();
                    if (!t.isEmpty()) la.set(la.size(), new JSONString(t));
                }
                if (la.size() > 0) mo.put("labels", la);
            }
            if (!g.checklistText.trim().isEmpty()) {
                JSONArray ca = new JSONArray();
                int ci = 0;
                for (String line : g.checklistText.split("\\r?\\n")) {
                    String t = line.trim();
                    if (t.isEmpty()) continue;
                    JSONObject co = new JSONObject();
                    co.put("id", new JSONString("chk-" + (++ci)));
                    co.put("label", new JSONString(t));
                    co.put("checked", com.google.gwt.json.client.JSONBoolean.getInstance(false));
                    ca.set(ca.size(), co);
                }
                if (ca.size() > 0) mo.put("checklist", ca);
            }
            sched.set(sched.size(), mo);
        }
        if (sched.size() > 0) {
            target.put("test_schedule", sched);
        }
    }

    private static String labelColorClass(String label) {
        if (label == null) return "tone-neutral";
        String l = label.trim().toLowerCase();
        if (l.contains("보안") || l.contains("sec") || l.contains("긴급") || l.contains("hotfix")) return "tone-error";
        if (l.contains("qa") || l.contains("테스트") || l.contains("test")) return "tone-blue";
        if (l.contains("db") || l.contains("마이그레이션") || l.contains("data")) return "tone-amber";
        if (l.contains("성능") || l.contains("perf")) return "tone-purple";
        if (l.contains("인프라") || l.contains("infra") || l.contains("ops")) return "tone-teal";
        return "tone-neutral";
    }

    private static String dueDateUrgencyTone(String dueDate, boolean done) {
        if (done || dueDate == null || dueDate.length() < 10) return "is-normal";
        String today = currentIsoDate();
        int cmp = dueDate.substring(0, 10).compareTo(today);
        if (cmp < 0) return "is-overdue";
        if (cmp == 0) return "is-soon";
        return "is-normal";
    }

    private static native String basePathPrefix() /*-{
        return ($wnd.__nervBase || "");
    }-*/;

    private static native String currentIsoDate() /*-{
        var d = new Date();
        var y = d.getFullYear();
        var m = String(d.getMonth() + 1); if (m.length < 2) m = "0" + m;
        var day = String(d.getDate()); if (day.length < 2) day = "0" + day;
        return y + "-" + m + "-" + day;
    }-*/;

    private void openMilestoneDetailModal(String relId, String msId, String stageId, JSONObject mRel, JSONObject m, String badgeText, String badgeTone, boolean editable) {
        Element existing = DomGlobal.document.getElementById("ms-detail-modal");
        if (existing != null) existing.remove();

        HTMLElement backdrop = (HTMLElement) DomGlobal.document.createElement("div");
        backdrop.id = "ms-detail-modal";
        backdrop.className = "ms-modal-backdrop";
        Runnable close = () -> {
            if (backdrop.parentNode != null) backdrop.parentNode.removeChild(backdrop);
        };
        backdrop.addEventListener("click", evt -> {
            if (evt.target == backdrop) close.run();
        });

        HTMLElement modal = add(backdrop, "div", "");
        modal.className = "ms-modal";
        modal.setAttribute("role", "dialog");
        modal.setAttribute("aria-modal", "true");

        HTMLElement head = add(modal, "header", "");
        head.className = "ms-modal-head";
        HTMLElement headLeft = add(head, "div", "");
        headLeft.className = "ms-modal-title-wrap";
        HTMLElement subMeta = add(headLeft, "div", "");
        subMeta.className = "ms-modal-sub";
        if (!stageId.isEmpty()) add(subMeta, "span", stageId).className = "ms-stage-chip";
        add(subMeta, "code", relId + " / " + msId);
        add(subMeta, "span", badgeText).className = "badge " + badgeTone;
        add(headLeft, "h3", str(m, "title").isEmpty() ? msId : str(m, "title"));
        HTMLElement closeBtn = add(head, "button", "×");
        closeBtn.setAttribute("type", "button");
        closeBtn.className = "ms-modal-close";
        closeBtn.setAttribute("aria-label", "닫기");
        closeBtn.addEventListener("click", evt -> close.run());

        HTMLElement body = add(modal, "div", "");
        body.className = "ms-modal-body";

        // 1. Assignee + Due Date row
        HTMLElement metaGrid = add(body, "div", "");
        metaGrid.className = "ms-modal-meta-grid";
        HTMLElement ownerWrap = add(metaGrid, "label", "");
        ownerWrap.className = "ms-modal-field";
        add(ownerWrap, "span", "담당자");
        HTMLInputElement ownerIn = (HTMLInputElement) DomGlobal.document.createElement("input");
        ownerIn.type = "text";
        ownerIn.className = "ms-owner-input";
        ownerIn.value = str(m, "owner_seat").trim();
        ownerIn.placeholder = "담당자 이름 또는 에이전트";
        ownerIn.disabled = !editable;
        if (editable) {
            final String[] lastOwner = new String[]{ownerIn.value};
            ownerIn.addEventListener("blur", evt -> {
                String v = ownerIn.value == null ? "" : ownerIn.value.trim();
                if (!v.equals(lastOwner[0])) {
                    lastOwner[0] = v;
                    JSONObject p = new JSONObject();
                    p.put("owner_seat", new JSONString(v));
                    Host.updateMilestoneMeta(relId, msId, p.toString());
                }
            });
        }
        ownerWrap.appendChild(ownerIn);

        HTMLElement dueWrap = add(metaGrid, "label", "");
        dueWrap.className = "ms-modal-field";
        add(dueWrap, "span", "마감일");
        HTMLInputElement dueIn = (HTMLInputElement) DomGlobal.document.createElement("input");
        dueIn.type = "date";
        dueIn.className = "ms-owner-input";
        dueIn.value = str(m, "due_date").trim();
        dueIn.disabled = !editable;
        if (editable) {
            dueIn.addEventListener("change", evt -> {
                JSONObject p = new JSONObject();
                p.put("due_date", new JSONString(dueIn.value == null ? "" : dueIn.value.trim()));
                Host.updateMilestoneMeta(relId, msId, p.toString());
            });
        }
        dueWrap.appendChild(dueIn);

        // Stage assignment selector for manual milestones
        if (str(m, "workflow").trim().isEmpty() && mRel != null) {
            List<String> relStages = new ArrayList<>(strings(mRel, "target_ids"));
            String relProj = str(mRel, "project_id").trim();
            if (!relProj.isEmpty() && !relStages.contains(relProj)) relStages.add(relProj);
            if (!relStages.isEmpty()) {
                HTMLElement stWrap = add(metaGrid, "label", "");
                stWrap.className = "ms-modal-field";
                add(stWrap, "span", "소속 스테이지");
                elemental2.dom.HTMLSelectElement stSel = (elemental2.dom.HTMLSelectElement) DomGlobal.document.createElement("select");
                stSel.className = "ms-owner-input";
                stSel.disabled = !editable;
                for (String sid : relStages) {
                    elemental2.dom.HTMLOptionElement opt = (elemental2.dom.HTMLOptionElement) DomGlobal.document.createElement("option");
                    opt.value = sid;
                    opt.text = sid;
                    if (sid.equals(stageId)) opt.selected = true;
                    stSel.appendChild(opt);
                }
                elemental2.dom.HTMLOptionElement globalOpt = (elemental2.dom.HTMLOptionElement) DomGlobal.document.createElement("option");
                globalOpt.value = "";
                globalOpt.text = "공통 (전체)";
                if (stageId == null || stageId.isEmpty()) globalOpt.selected = true;
                stSel.appendChild(globalOpt);
                if (editable) {
                    stSel.addEventListener("change", evt -> {
                        JSONObject p = new JSONObject();
                        p.put("stage_id", new JSONString(stSel.value == null ? "" : stSel.value.trim()));
                        Host.updateMilestoneMeta(relId, msId, p.toString());
                    });
                }
                stWrap.appendChild(stSel);
            }
        }

        // 2. Labels section (works on BOTH manual and CI-auto!)
        HTMLElement lblSec = add(body, "section", "");
        lblSec.className = "ms-modal-section";
        add(lblSec, "h4", "라벨");
        Set<String> activeLabels = new LinkedHashSet<>(strings(m, "labels"));
        HTMLElement lblWrap = add(lblSec, "div", "");
        lblWrap.className = "ms-modal-labels";
        Runnable saveLabels = () -> {
            JSONArray la = new JSONArray();
            int idx = 0;
            for (String l : activeLabels) la.set(idx++, new JSONString(l));
            JSONObject p = new JSONObject();
            p.put("labels", la);
            Host.updateMilestoneMeta(relId, msId, p.toString());
        };
        Runnable[] rebuildLabels = new Runnable[1];
        rebuildLabels[0] = () -> {
            lblWrap.innerHTML = "";
            Set<String> allChoices = new LinkedHashSet<>(java.util.Arrays.asList("보안", "QA", "DB", "성능", "인프라", "긴급"));
            allChoices.addAll(activeLabels);
            for (String choice : allChoices) {
                boolean on = activeLabels.contains(choice);
                if (!editable && !on) continue;
                HTMLElement chip = add(lblWrap, "button", (on ? "✓ " : "+ ") + choice);
                chip.setAttribute("type", "button");
                chip.className = "ms-label-chip " + labelColorClass(choice) + (on ? " is-active" : " is-inactive");
                if (editable) {
                    chip.addEventListener("click", evt -> {
                        if (activeLabels.contains(choice)) activeLabels.remove(choice);
                        else activeLabels.add(choice);
                        rebuildLabels[0].run();
                        saveLabels.run();
                    });
                }
            }
            if (editable) {
                HTMLInputElement customLbl = (HTMLInputElement) DomGlobal.document.createElement("input");
                customLbl.type = "text";
                customLbl.className = "ms-chk-add ms-label-custom-in";
                customLbl.placeholder = "+ 커스텀 라벨 (Enter)";
                customLbl.addEventListener("keydown", evt -> {
                    KeyboardEvent ke = (KeyboardEvent) evt;
                    if ("Enter".equals(ke.key)) {
                        ke.preventDefault();
                        String v = customLbl.value == null ? "" : customLbl.value.trim();
                        if (!v.isEmpty()) {
                            activeLabels.add(v);
                            rebuildLabels[0].run();
                            saveLabels.run();
                        }
                    }
                });
                lblWrap.appendChild(customLbl);
            }
        };
        rebuildLabels[0].run();

        // 3. Checklist section (works on BOTH manual and CI-auto!)
        HTMLElement chkSec = add(body, "section", "");
        chkSec.className = "ms-modal-section";
        renderMilestoneChecklist(chkSec, relId, msId, objects(m, "checklist"), editable);

        // 4. Attachments section (external links)
        HTMLElement attSec = add(body, "section", "");
        attSec.className = "ms-modal-section";
        add(attSec, "h4", "첨부 링크");
        List<JSONObject> atts = new ArrayList<>();
        for (JSONObject a : objects(m, "attachments")) {
            JSONObject copy = new JSONObject();
            copy.put("id", new JSONString(str(a, "id")));
            copy.put("title", new JSONString(str(a, "title")));
            copy.put("url", new JSONString(str(a, "url")));
            atts.add(copy);
        }
        HTMLElement attList = add(attSec, "div", "");
        attList.className = "ms-att-list";
        Runnable saveAtts = () -> {
            JSONArray aa = new JSONArray();
            for (int i = 0; i < atts.size(); i++) aa.set(i, atts.get(i));
            JSONObject p = new JSONObject();
            p.put("attachments", aa);
            Host.updateMilestoneMeta(relId, msId, p.toString());
        };
        Runnable[] rebuildAtts = new Runnable[1];
        rebuildAtts[0] = () -> {
            attList.innerHTML = "";
            if (atts.isEmpty()) {
                add(attList, "span", "등록된 첨부 링크가 없습니다.").className = "ms-empty-muted";
            }
            for (int i = 0; i < atts.size(); i++) {
                final int pos = i;
                JSONObject a = atts.get(i);
                String u = str(a, "url");
                String t = str(a, "title").isEmpty() ? u : str(a, "title");
                HTMLElement row = add(attList, "div", "");
                row.className = "ms-att-item";
                boolean isLocalApi = u.startsWith("/api/releases/") && u.contains("/attachments/");
                String href = isLocalApi ? (basePathPrefix() + u) : u;
                if (isSafeHttpUrl(u) || isLocalApi) {
                    HTMLElement leftWrap = add(row, "div", "");
                    leftWrap.className = "ms-att-left";
                    String lowerTitle = t.toLowerCase();
                    if (isLocalApi && (lowerTitle.endsWith(".png") || lowerTitle.endsWith(".jpg") || lowerTitle.endsWith(".jpeg") || lowerTitle.endsWith(".gif") || lowerTitle.endsWith(".webp"))) {
                        HTMLElement img = add(leftWrap, "img", "");
                        img.setAttribute("src", href);
                        img.setAttribute("alt", t);
                        img.className = "ms-att-thumb";
                    }
                    HTMLElement link = add(leftWrap, "a", "📎 " + t);
                    link.setAttribute("href", href);
                    link.setAttribute("target", "_blank");
                    link.setAttribute("rel", "noopener noreferrer");
                } else {
                    add(row, "span", "📎 " + t);
                }
                if (editable) {
                    HTMLElement del = add(row, "button", "×");
                    del.setAttribute("type", "button");
                    del.className = "ms-chk-del";
                    del.addEventListener("click", evt -> {
                        atts.remove(pos);
                        rebuildAtts[0].run();
                        saveAtts.run();
                    });
                }
            }
        };
        rebuildAtts[0].run();
        if (editable) {
            HTMLElement attForm = add(attSec, "div", "");
            attForm.className = "ms-att-form";
            HTMLInputElement attTitle = (HTMLInputElement) DomGlobal.document.createElement("input");
            attTitle.type = "text";
            attTitle.className = "ms-owner-input";
            attTitle.placeholder = "링크 제목 (예: 대시보드)";
            HTMLInputElement attUrl = (HTMLInputElement) DomGlobal.document.createElement("input");
            attUrl.type = "url";
            attUrl.className = "ms-owner-input";
            attUrl.placeholder = "https://...";
            HTMLElement attBtn = add(attForm, "button", "첨부");
            attBtn.setAttribute("type", "button");
            attBtn.className = "ms-detail-open-btn";
            attBtn.addEventListener("click", evt -> {
                String u = attUrl.value == null ? "" : attUrl.value.trim();
                if (!isSafeHttpUrl(u)) { attUrl.focus(); return; }
                String t = attTitle.value == null ? "" : attTitle.value.trim();
                JSONObject na = new JSONObject();
                na.put("id", new JSONString("att-" + (atts.size() + 1) + "-" + System.currentTimeMillis()));
                na.put("title", new JSONString(t.isEmpty() ? u : t));
                na.put("url", new JSONString(u));
                atts.add(na);
                attTitle.value = "";
                attUrl.value = "";
                rebuildAtts[0].run();
                saveAtts.run();
            });
            attForm.appendChild(attTitle);
            attForm.appendChild(attUrl);
            attForm.appendChild(attBtn);

            HTMLInputElement fileIn = (HTMLInputElement) DomGlobal.document.createElement("input");
            fileIn.type = "file";
            fileIn.style.setProperty("display", "none");
            HTMLElement fileBtn = add(attForm, "button", "📁 파일 첨부");
            fileBtn.setAttribute("type", "button");
            fileBtn.className = "ms-detail-open-btn";
            fileBtn.addEventListener("click", evt -> fileIn.click());
            fileIn.addEventListener("change", evt -> {
                if (fileIn.files == null || fileIn.files.length == 0) return;
                Object f = fileIn.files.item(0);
                Host.uploadMilestoneAttachment(relId, msId, f, raw -> {
                    fileIn.value = "";
                    try {
                        JSONValue parsed = com.google.gwt.json.client.JSONParser.parseStrict(raw);
                        JSONObject res = parsed == null ? null : parsed.isObject();
                        JSONObject added = res == null ? null : obj(res, "attachment");
                        if (added != null) {
                            atts.add(added);
                            rebuildAtts[0].run();
                        }
                    } catch (Exception ignored) {}
                });
            });
            attForm.appendChild(fileIn);
        }

        // 5. Comments / Activity Log section
        HTMLElement cmtSec = add(body, "section", "");
        cmtSec.className = "ms-modal-section";
        add(cmtSec, "h4", "코멘트 / 진행 메모");
        List<JSONObject> comments = new ArrayList<>(objects(m, "comments"));
        HTMLElement cmtList = add(cmtSec, "div", "");
        cmtList.className = "ms-cmt-list";
        Runnable[] rebuildCmts = new Runnable[1];
        rebuildCmts[0] = () -> {
            cmtList.innerHTML = "";
            if (comments.isEmpty()) {
                add(cmtList, "span", "작성된 코멘트가 없습니다.").className = "ms-empty-muted";
            }
            for (JSONObject c : comments) {
                HTMLElement item = add(cmtList, "div", "");
                item.className = "ms-cmt-item";
                HTMLElement ch = add(item, "div", "");
                ch.className = "ms-cmt-head";
                add(ch, "strong", str(c, "author").isEmpty() ? "operator" : str(c, "author"));
                String ts = str(c, "created_at");
                if (ts.length() > 16) ts = ts.substring(0, 16).replace("T", " ");
                if (!ts.isEmpty()) add(ch, "span", ts).className = "ms-cmt-time";
                add(item, "p", str(c, "text")).className = "ms-cmt-text";
            }
        };
        rebuildCmts[0].run();
        if (editable) {
            HTMLElement cmtForm = add(cmtSec, "div", "");
            cmtForm.className = "ms-cmt-form";
            HTMLInputElement cmtIn = (HTMLInputElement) DomGlobal.document.createElement("input");
            cmtIn.type = "text";
            cmtIn.className = "ms-owner-input";
            cmtIn.placeholder = "코멘트 또는 진행 메모 입력 (Enter)";
            HTMLElement cmtBtn = add(cmtForm, "button", "등록");
            cmtBtn.setAttribute("type", "button");
            cmtBtn.className = "ms-detail-open-btn";
            Runnable postComment = () -> {
                String txt = cmtIn.value == null ? "" : cmtIn.value.trim();
                if (txt.isEmpty()) return;
                JSONObject nc = new JSONObject();
                nc.put("author", new JSONString("나"));
                nc.put("text", new JSONString(txt));
                nc.put("created_at", new JSONString(currentIsoDate()));
                comments.add(nc);
                cmtIn.value = "";
                rebuildCmts[0].run();
                JSONObject p = new JSONObject();
                p.put("add_comment", new JSONString(txt));
                Host.updateMilestoneMeta(relId, msId, p.toString());
            };
            cmtBtn.addEventListener("click", evt -> postComment.run());
            cmtIn.addEventListener("keydown", evt -> {
                KeyboardEvent ke = (KeyboardEvent) evt;
                if ("Enter".equals(ke.key)) { ke.preventDefault(); postComment.run(); }
            });
            cmtForm.appendChild(cmtIn);
            cmtForm.appendChild(cmtBtn);
        }

        DomGlobal.document.body.appendChild(backdrop);
    }

    private void renderMilestoneChecklist(HTMLElement card, String relId, String msId, List<JSONObject> initialItems, boolean editable) {
        HTMLElement box = add(card, "div", "");
        box.className = "ms-checklist";
        box.addEventListener("mousedown", evt -> evt.stopPropagation());
        box.addEventListener("dragstart", evt -> { evt.preventDefault(); evt.stopPropagation(); });

        List<JSONObject> items = new ArrayList<>();
        for (JSONObject it : initialItems) {
            JSONObject copy = new JSONObject();
            copy.put("id", new JSONString(str(it, "id")));
            copy.put("label", new JSONString(str(it, "label")));
            copy.put("checked", com.google.gwt.json.client.JSONBoolean.getInstance(bool(it, "checked")));
            if (!str(it, "checked_by").isEmpty()) copy.put("checked_by", new JSONString(str(it, "checked_by")));
            if (!str(it, "checked_at").isEmpty()) copy.put("checked_at", new JSONString(str(it, "checked_at")));
            items.add(copy);
        }

        Runnable saveAll = () -> {
            JSONArray arr = new JSONArray();
            for (int i = 0; i < items.size(); i++) arr.set(i, items.get(i));
            Host.saveMilestoneChecklist(relId, msId, arr.toString());
        };

        Runnable[] rebuild = new Runnable[1];
        rebuild[0] = () -> {
            box.innerHTML = "";
            int doneCount = 0;
            for (JSONObject it : items) if (bool(it, "checked")) doneCount++;
            HTMLElement head = add(box, "div", "");
            head.className = "ms-chk-head";
            add(head, "span", "체크리스트").className = "ms-chk-title";
            if (!items.isEmpty()) {
                add(head, "span", doneCount + "/" + items.size()).className = "ms-chk-ratio" + (doneCount == items.size() ? " is-done" : "");
            }
            if (!items.isEmpty()) {
                HTMLElement list = add(box, "div", "");
                list.className = "ms-chk-list";
                for (int idx = 0; idx < items.size(); idx++) {
                    final int pos = idx;
                    JSONObject it = items.get(idx);
                    boolean isChecked = bool(it, "checked");
                    HTMLElement row = add(list, "div", "");
                    row.className = "ms-chk-item" + (isChecked ? " is-checked" : "");
                    HTMLInputElement cb = (HTMLInputElement) DomGlobal.document.createElement("input");
                    cb.type = "checkbox";
                    cb.className = "ms-chk-box";
                    cb.checked = isChecked;
                    cb.disabled = !editable;
                    if (editable) {
                        cb.addEventListener("change", evt -> {
                            it.put("checked", com.google.gwt.json.client.JSONBoolean.getInstance(cb.checked));
                            rebuild[0].run();
                            saveAll.run();
                        });
                    }
                    row.appendChild(cb);
                    HTMLElement lbl = add(row, "span", str(it, "label"));
                    lbl.className = "ms-chk-label";
                    if (editable) {
                        lbl.addEventListener("click", evt -> {
                            cb.checked = !cb.checked;
                            it.put("checked", com.google.gwt.json.client.JSONBoolean.getInstance(cb.checked));
                            rebuild[0].run();
                            saveAll.run();
                        });
                    }
                    String by = str(it, "checked_by").trim();
                    if (isChecked && !by.isEmpty()) {
                        add(row, "span", by).className = "ms-chk-by";
                    }
                    if (editable) {
                        HTMLElement del = add(row, "button", "×");
                        del.setAttribute("type", "button");
                        del.className = "ms-chk-del";
                        del.setAttribute("title", "항목 삭제");
                        del.addEventListener("click", evt -> {
                            evt.stopPropagation();
                            items.remove(pos);
                            rebuild[0].run();
                            saveAll.run();
                        });
                    }
                }
            }
            if (editable) {
                HTMLInputElement addInput = (HTMLInputElement) DomGlobal.document.createElement("input");
                addInput.type = "text";
                addInput.className = "ms-chk-add";
                addInput.placeholder = "+ 체크 항목 추가 (Enter)";
                addInput.setAttribute("aria-label", "체크 항목 추가");
                addInput.addEventListener("keydown", evt -> {
                    KeyboardEvent ke = (KeyboardEvent) evt;
                    if ("Enter".equals(ke.key)) {
                        ke.preventDefault();
                        String txt = addInput.value == null ? "" : addInput.value.trim();
                        if (txt.isEmpty()) return;
                        JSONObject next = new JSONObject();
                        next.put("id", new JSONString("chk-" + (items.size() + 1) + "-" + System.currentTimeMillis()));
                        next.put("label", new JSONString(txt));
                        next.put("checked", com.google.gwt.json.client.JSONBoolean.getInstance(false));
                        items.add(next);
                        rebuild[0].run();
                        saveAll.run();
                    }
                });
                box.appendChild(addInput);
            }
        };
        rebuild[0].run();
    }

    private void wireKanbanDropLane(HTMLElement laneBody, String targetStatus) {
        if (laneBody == null) return;
        Element dropZone = laneBody.closest(".lane");
        if (dropZone == null) dropZone = laneBody;
        final Element zoneEl = dropZone;
        zoneEl.addEventListener("dragover", evt -> {
            if (draggingMsId.isEmpty() || targetStatus.equals(draggingMsStatus)) return;
            evt.preventDefault();
            DragEvent de = (DragEvent) evt;
            if (de.dataTransfer != null) de.dataTransfer.dropEffect = "move";
            zoneEl.classList.add("is-drop-target");
        });
        zoneEl.addEventListener("dragleave", evt -> {
            DragEvent de = (DragEvent) evt;
            if (de.relatedTarget instanceof elemental2.dom.Node && zoneEl.contains((elemental2.dom.Node) de.relatedTarget)) {
                return;
            }
            zoneEl.classList.remove("is-drop-target");
        });
        zoneEl.addEventListener("drop", evt -> {
            zoneEl.classList.remove("is-drop-target");
            if (draggingMsId.isEmpty() || targetStatus.equals(draggingMsStatus)) return;
            evt.preventDefault();
            String rId = draggingMsRelId;
            String mId = draggingMsId;
            draggingMsRelId = "";
            draggingMsId = "";
            draggingMsStatus = "";
            Host.updateReleaseMilestone(rId, mId, targetStatus, "", "");
        });
    }

    private static Map<String, String> buildWorkflowInputVars(JSONObject rel, JSONObject stage, JSONObject ms) {
        Map<String, String> vars = new LinkedHashMap<>();
        JSONObject dep = rel == null ? null : obj(rel, "deployment");
        String sha = dep == null ? "" : str(dep, "candidate_sha").trim();
        String shortSha = sha.length() > 7 ? sha.substring(0, 7) : sha;
        String stageId = ms == null ? "" : str(ms, "stage_id").trim();
        if (stageId.isEmpty() && stage != null) stageId = str(stage, "project_id").trim();
        String stageName = stage == null ? "" : str(stage, "name").trim();
        if (stageName.isEmpty()) stageName = stageId;
        String env = stage == null ? "" : str(stage, "default_environment").trim();
        if (env.isEmpty() && dep != null) env = str(dep, "environment").trim();
        String strategy = dep == null ? "" : str(dep, "strategy").trim();
        JSONObject stageStrats = rel == null ? null : obj(rel, "stage_strategies");
        if (stageStrats != null && !stageId.isEmpty() && !str(stageStrats, stageId).trim().isEmpty()) {
            strategy = str(stageStrats, stageId).trim();
        } else if (strategy.isEmpty() && stage != null) {
            strategy = str(stage, "default_strategy").trim();
        }
        String repoId = rel == null ? "" : str(rel, "target_repo_id").trim();
        if (repoId.isEmpty() && stage != null) repoId = str(stage, "repo_id").trim();
        String branch = stage == null ? "" : str(stage, "default_branch").trim();
        List<String> incCases = new ArrayList<>();
        if (rel != null) {
            for (JSONValue v : values(rel, "included_cases")) {
                if (v.isString() != null && !v.isString().stringValue().trim().isEmpty()) incCases.add(v.isString().stringValue().trim());
            }
        }
        List<String> incIssues = new ArrayList<>();
        if (rel != null) {
            for (JSONValue v : values(rel, "included_issues")) {
                if (v.isString() != null && !v.isString().stringValue().trim().isEmpty()) incIssues.add(v.isString().stringValue().trim());
            }
        }
        vars.put("release_id", rel == null ? "" : str(rel, "release_id").trim());
        vars.put("version", rel == null ? "" : str(rel, "version").trim());
        vars.put("title", rel == null ? "" : str(rel, "title").trim());
        vars.put("release_date", rel == null ? "" : str(rel, "release_date").trim());
        vars.put("candidate_sha", sha);
        vars.put("short_sha", shortSha);
        vars.put("previous_tag", dep == null ? "" : str(dep, "rollback_ref").trim());
        vars.put("stage_id", stageId);
        vars.put("stage_name", stageName);
        vars.put("environment", env);
        vars.put("strategy", strategy);
        vars.put("repo_id", repoId);
        vars.put("branch", branch);
        vars.put("gate_id", ms == null ? "" : str(ms, "milestone_id").trim());
        vars.put("gate_title", ms == null ? "" : str(ms, "title").trim());
        vars.put("test_environment", ms == null ? "" : str(ms, "environment").trim());
        vars.put("included_cases", String.join(",", incCases));
        vars.put("included_issues", String.join(",", incIssues));
        return vars;
    }

    private static String resolveWorkflowInputTemplate(String tmpl, Map<String, String> vars) {
        if (tmpl == null || tmpl.isEmpty() || !tmpl.contains("{")) return tmpl == null ? "" : tmpl;
        String out = tmpl;
        for (Map.Entry<String, String> e : vars.entrySet()) {
            String val = e.getValue();
            if (val != null && !val.isEmpty()) {
                out = out.replace("{" + e.getKey() + "}", val);
            }
        }
        return out;
    }

    private void renderReleaseGraph(JSONObject payload, List<JSONObject> projects, List<JSONObject> releases, List<JSONObject> cases, boolean canManage, boolean canRevert) {
        Set<String> archivedIds = loadArchivedReleases();
        int archivedCount = 0;
        for (JSONObject row : releases) {
            JSONObject r = obj(row, "release");
            if (r == null) continue;
            if (archivedIds.contains(str(r, "release_id"))) {
                archivedCount++;
            }
        }

        HTMLElement section = add(root(), "section", "");
        section.className = "flow-panel kargo-pipeline-panel";
        HTMLElement head = add(section, "div", "");
        head.className = "panel-head";
        add(head, "p", "RELEASE PIPELINE GRAPH").className = "panel-kicker";
        add(head, "h2", Labels.t("releases.graph.title", "릴리즈 승격 파이프라인")).className = "panel-title";
        int visibleReleases = showArchivedReleases ? releases.size() : Math.max(0, releases.size() - archivedCount);
        String metaText = Labels.t("releases.graph.stages", "배포 스테이지 ") + projects.size() + "개 / "
                + Labels.t("releases.s019", "릴리즈 ") + visibleReleases + Labels.t("releases.s034", "건")
                + (archivedCount > 0 && !showArchivedReleases ? (" (아카이브 " + archivedCount + "건 숨김)") : "");
        add(head, "span", metaText).className = "panel-meta";
        if (archivedCount > 0) {
            action(head, showArchivedReleases ? "아카이브 숨기기" : ("아카이브 " + archivedCount + "건 보기"), () -> {
                showArchivedReleases = !showArchivedReleases;
                if (!lastSource.isEmpty()) render(lastSource, lastDetail);
            }, false);
        }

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
            if (archivedIds.contains(relId) && !showArchivedReleases) continue;

            List<String> targetIds = strings(r, "target_ids");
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
            stageList.sort((a, b) -> compareReleasesNewestFirst(a, b, archivedIds));
        }

        // Compute topological depth for each Stage using upstream_targets (cycle-safe).
        Map<String, Integer> stageDepth = new LinkedHashMap<>();
        Map<String, List<String>> downstreamMap = new LinkedHashMap<>();
        int maxDepth = 1;
        for (String pid : stageReleases.keySet()) {
            int d = computeStageDepth(pid, stageById, new LinkedHashSet<>());
            stageDepth.put(pid, d);
            if (d > maxDepth) maxDepth = d;
            JSONObject p = stageById.get(pid);
            if (p != null) {
                for (String up : strings(p, "upstream_targets")) {
                    if (stageById.containsKey(up) && !up.equals(pid)) {
                        downstreamMap.computeIfAbsent(up, k -> new ArrayList<>()).add(pid);
                    }
                }
            }
        }

        // Default selected stage: keep current if valid, else first stage with an active release, else first stage.
        if (selectedGraphStage.isEmpty() || !stageReleases.containsKey(selectedGraphStage)) {
            selectedGraphStage = "";
            for (Map.Entry<String, List<JSONObject>> ent : stageReleases.entrySet()) {
                for (JSONObject row : ent.getValue()) {
                    String st = str(obj(row, "release"), "state");
                    if (!"released".equals(st) && !"rolled_back".equals(st)) {
                        selectedGraphStage = ent.getKey();
                        break;
                    }
                }
                if (!selectedGraphStage.isEmpty()) break;
            }
            if (selectedGraphStage.isEmpty() && !stageReleases.isEmpty()) {
                selectedGraphStage = stageReleases.keySet().iterator().next();
            }
        }

        // Build graph edges: [fromNodeId, toNodeId, edgeState]
        List<String[]> edges = new ArrayList<>();
        for (String pid : stageReleases.keySet()) {
            JSONObject p = stageById.get(pid);
            List<String> validUps = new ArrayList<>();
            if (p != null) {
                for (String up : strings(p, "upstream_targets")) {
                    if (stageById.containsKey(up) && !up.equals(pid)) validUps.add(up);
                }
            }
            if (!validUps.isEmpty()) {
                for (String up : validUps) {
                    edges.add(new String[]{"st:" + up, "st:" + pid, stageTone(stageReleases.get(pid), pid)});
                }
            } else {
                String repo = p != null ? str(p, "repo_id").trim() : "";
                if (repo.isEmpty() && !stageReleases.get(pid).isEmpty()) {
                    repo = str(obj(stageReleases.get(pid).get(0), "release"), "target_repo_id").trim();
                }
                if (!repo.isEmpty()) {
                    edges.add(new String[]{"wh:" + repo, "st:" + pid, stageTone(stageReleases.get(pid), pid)});
                }
            }
        }

        // Prominent Production Gate CTA banner above the pipeline graph when a prod stage is unlocked.
        HTMLElement gateCtaSlot = add(section, "div", "");
        gateCtaSlot.className = "kargo-gate-cta-slot";

        // Render Kargo-style horizontal DAG canvas.
        HTMLElement graphWrap = add(section, "div", "");
        graphWrap.className = "kargo-graph-wrap";
        HTMLElement canvas = add(graphWrap, "div", "");
        canvas.className = "kargo-graph-canvas";
        HTMLElement cols = add(canvas, "div", "");
        cols.className = "kargo-columns";

        JSONObject repoHeads = obj(payload, "repo_heads");
        if (!repoSet.isEmpty()) {
            HTMLElement whCol = add(cols, "div", "");
            whCol.className = "kargo-col";
            add(whCol, "div", Labels.t("releases.graph.sourceCol", "소스 저장소")).className = "kargo-col-head";
            for (String repo : repoSet) {
                JSONObject rdef = repoHeads == null ? null : obj(repoHeads, repo);
                String branch = rdef == null || str(rdef, "default_branch").isEmpty() ? "main" : str(rdef, "default_branch");
                String shortSha = rdef == null ? "" : str(rdef, "short_sha");
                HTMLElement node = add(whCol, "div", "");
                node.className = "kargo-node kargo-warehouse";
                node.setAttribute("data-node-id", "wh:" + repo);
                HTMLElement top = add(node, "div", "");
                top.className = "kargo-node-top";
                Icons.inline(top, Icons.CODE_BRANCH);
                add(top, "strong", repo).className = "kargo-node-title";
                add(top, "span", branch).className = "badge neutral";
                if (!shortSha.isEmpty()) {
                    HTMLElement commitLine = add(node, "div", "");
                    commitLine.className = "kargo-freight-line";
                    add(commitLine, "span", "HEAD").className = "kargo-freight-k";
                    add(commitLine, "code", shortSha).className = "kargo-sha";
                    List<JSONObject> cms = rdef == null ? new ArrayList<>() : objects(rdef, "commits");
                    if (!cms.isEmpty()) {
                        String subj = str(cms.get(0), "subject");
                        if (subj.length() > 34) subj = subj.substring(0, 34) + "...";
                        add(node, "p", subj).className = "kargo-node-sub";
                    }
                }
            }
        }

        Map<String, HTMLElement> stageNodes = new LinkedHashMap<>();
        HTMLElement detailHost = add(section, "div", "");
        detailHost.className = "kargo-detail-host";
        Runnable[] refreshDetail = new Runnable[1];

        for (int depth = 1; depth <= maxDepth; depth++) {
            HTMLElement stCol = add(cols, "div", "");
            stCol.className = "kargo-col";
            add(stCol, "div", maxDepth == 1 ? Labels.t("releases.graph.targetCol", "배포 스테이지") : (depth + "단계 스테이지")).className = "kargo-col-head";
            for (Map.Entry<String, Integer> ent : stageDepth.entrySet()) {
                if (ent.getValue() != depth) continue;
                String pid = ent.getKey();
                JSONObject proj = stageById.get(pid);
                List<JSONObject> rows = stageReleases.get(pid);
                String tone = stageTone(rows, pid);
                boolean isSel = pid.equals(selectedGraphStage);

                HTMLElement node = add(stCol, "div", "");
                node.className = "kargo-node kargo-stage tone-" + tone + (isSel ? " is-selected" : "");
                node.setAttribute("data-node-id", "st:" + pid);
                stageNodes.put(pid, node);
                node.addEventListener("click", evt -> {
                    if (pid.equals(selectedGraphStage)) return;
                    selectedGraphStage = pid;
                    selectedGraphReleaseId = "";
                    for (Map.Entry<String, HTMLElement> ne : stageNodes.entrySet()) {
                        if (pid.equals(ne.getKey())) ne.getValue().classList.add("is-selected");
                        else ne.getValue().classList.remove("is-selected");
                    }
                    drawKargoEdges(canvas, edges, "st:" + pid);
                    if (refreshDetail[0] != null) refreshDetail[0].run();
                });

                HTMLElement top = add(node, "div", "");
                top.className = "kargo-node-top";
                add(top, "span", "").className = "kargo-status-dot tone-" + tone;
                String stageName = "__unassigned__".equals(pid)
                        ? "미지정 배포 대상"
                        : (proj != null && !str(proj, "name").isEmpty() ? str(proj, "name") : pid);
                add(top, "strong", stageName).className = "kargo-node-title";
                String env = proj == null ? "" : str(proj, "default_environment").trim();
                if (!env.isEmpty()) {
                    boolean isProdEnv = "production".equals(env) || "prod".equals(env);
                    boolean isPostEnv = "post_release".equals(env);
                    HTMLElement eb = add(top, "span", isProdEnv ? "운영 (승인 배포)" : (isPostEnv ? "후처리 (자동 완료)" : "스테이징 (자동 승격)"));
                    eb.className = "badge " + (isProdEnv ? "active" : (isPostEnv ? "warn" : "neutral"));
                    eb.setAttribute("title", isProdEnv ? "결정 수신함의 관리자 승인 및 커밋 SHA 일치 후 수동 배포" : (isPostEnv ? "선행 운영 배포 완료 후 후처리 관문 통과 시 자동 완료" : "검증 관문 통과 시 자동 배포 후 다음 스테이지로 승격"));
                }

                // Live released freight & active candidate freight (stage-aware!)
                JSONObject liveRow = findLatestReleasedForStage(rows, pid);
                JSONObject activeRow = findFirstPendingForStage(rows, pid, archivedIds);
                if (liveRow != null) {
                    JSONObject lr = obj(liveRow, "release");
                    HTMLElement fl = add(node, "div", "");
                    fl.className = "kargo-freight-line is-live";
                    add(fl, "span", "✓ 배포 완료").className = "badge done";
                    add(fl, "strong", str(lr, "version")).className = "kargo-ver";
                    String sha = str(obj(lr, "deployment"), "candidate_sha");
                    if (sha.length() > 7) sha = sha.substring(0, 7);
                    if (!sha.isEmpty()) add(fl, "code", sha).className = "kargo-sha";
                } else {
                    HTMLElement fl = add(node, "div", "");
                    fl.className = "kargo-freight-line is-muted";
                    add(fl, "span", "현재 배포").className = "kargo-freight-k";
                    add(fl, "span", "미배포");
                }

                List<String> blockingUps = new ArrayList<>();
                if (activeRow != null) {
                    JSONObject ar = obj(activeRow, "release");
                    JSONObject arReady = stageReadinessFor(activeRow, pid);
                    blockingUps = pendingUpstreamStages(ar, pid, proj);
                    HTMLElement cand = add(node, "div", "");
                    cand.className = "kargo-candidate";
                    HTMLElement candHead = add(cand, "div", "");
                    candHead.className = "kargo-candidate-head";
                    add(candHead, "span", str(ar, "version")).className = "kargo-ver";
                    if (stageSupportsStrategy(proj)) {
                        JSONObject stStrats = obj(ar, "stage_strategies");
                        String stStrat = stStrats != null && !str(stStrats, pid).isEmpty() ? str(stStrats, pid) : str(obj(ar, "deployment"), "strategy");
                        if (!stStrat.isEmpty()) {
                            String sLbl = "canary".equals(stStrat) ? "카나리" : ("blue_green".equals(stStrat) ? "블루-그린" : "롤링");
                            add(candHead, "span", sLbl).className = "badge neutral";
                        }
                    }
                    String candEnv = proj == null ? "" : str(proj, "default_environment").trim();
                    boolean isProdCand = "production".equals(candEnv) || "prod".equals(candEnv);
                    boolean candApprovalReq = bool(activeRow, "deploy_approval_requested");
                    boolean candApprovalApproved = bool(activeRow, "deploy_approval_approved");
                    if (!blockingUps.isEmpty()) {
                        add(candHead, "span", "선행 대기: " + String.join(", ", blockingUps)).className = "badge warn";
                    } else if (stageHasFailedGate(ar, pid)) {
                        add(candHead, "span", "검증 실패").className = "badge error";
                    } else if (bool(arReady, "ready")) {
                        add(candHead, "span", "배포 준비 완료").className = "badge done";
                    } else if (isProdCand && candApprovalApproved) {
                        add(candHead, "span", Labels.t("releases.gate.approvalApproved", "승인 완료 · 관문 대기")).className = "badge warn";
                    } else if (isProdCand && candApprovalReq) {
                        add(candHead, "span", Labels.t("releases.gate.approvalPending", "승인 대기 중")).className = "badge active";
                    } else if (isProdCand) {
                        add(candHead, "span", Labels.t("releases.gate.approvalNeeded", "승인 요청 필요")).className = "badge warn";
                    } else {
                        add(candHead, "span", releaseStateLabel(str(ar, "state"))).className = "badge warn";
                    }
                    int passed = (int) num(arReady, "milestones_passed");
                    int total = (int) num(arReady, "milestones_total");
                    if (total > 0) {
                        add(candHead, "span", passed + "/" + total).className = "kargo-ms-ratio";
                        progress(cand, passed, total);
                    }
                }

                // Collapsible per-stage verification items directly on the stage node
                JSONObject gateRow = activeRow != null ? activeRow : liveRow;
                if (gateRow != null) {
                    JSONObject gr = obj(gateRow, "release");
                    List<JSONObject> stageGates = new ArrayList<>();
                    int gatePassed = 0;
                    for (JSONObject m : objects(gr, "test_schedule")) {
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
                        gateBox.className = "kargo-node-gates";
                        gateBox.addEventListener("click", evt -> evt.stopPropagation());
                        gateBox.addEventListener("toggle", evt -> DomGlobal.requestAnimationFrame(ts ->
                                drawKargoEdges(canvas, edges, selectedGraphStage.isEmpty() ? "" : ("st:" + selectedGraphStage))));
                        HTMLElement gSum = add(gateBox, "summary", "검증 항목 " + stageGates.size() + "개 (" + gatePassed + "/" + stageGates.size() + ")");
                        gSum.className = "kargo-node-gates-sum";
                        HTMLElement gList = add(gateBox, "ul", "");
                        gList.className = "kargo-node-gate-list";
                        boolean stageLockedNode = !blockingUps.isEmpty();
                        String grState = str(gr, "state").trim();
                        boolean grFinalized = "deployed".equals(grState) || "rolled_back".equals(grState) || "aborted".equals(grState);
                        for (JSONObject gm : stageGates) {
                            HTMLElement li = add(gList, "li", "");
                            li.className = "kargo-node-gate-item";
                            String gst = str(gm, "status").trim();
                            boolean gmManual = str(gm, "workflow").isEmpty() && str(gm, "script").isEmpty();
                            if (!stageLockedNode && !grFinalized && gmManual && (gst.isEmpty() || "pending".equals(gst))) {
                                gst = "running";
                            }
                            String gTone = stageLockedNode ? "locked"
                                    : (("passed".equals(gst) || "waived".equals(gst)) ? "done"
                                    : ("failed".equals(gst) ? "error"
                                    : ("running".equals(gst) ? "active" : "warn")));
                            String gLbl = stageLockedNode ? "선행 대기"
                                    : ("passed".equals(gst) ? "통과"
                                    : ("waived".equals(gst) ? "면제"
                                    : ("failed".equals(gst) ? "실패"
                                    : ("running".equals(gst) ? "진행중" : "대기"))));
                            add(li, "span", "").className = "kargo-gate-dot tone-" + gTone;
                            String gTitle = str(gm, "title").trim();
                            if (gTitle.isEmpty()) gTitle = str(gm, "milestone_id").trim();
                            add(li, "span", gTitle).className = "kargo-gate-name";
                            add(li, "span", gLbl).className = "kargo-gate-st tone-" + gTone;
                        }
                    }
                }

                // Micro action footer on stage node (deploy when ready, or quick approval CTA on unlocked prod stage)
                if (!"__unassigned__".equals(pid) && activeRow != null && blockingUps.isEmpty()) {
                    JSONObject ar = obj(activeRow, "release");
                    JSONObject arReady = stageReadinessFor(activeRow, pid);
                    String arId = str(ar, "release_id");
                    String arState = str(ar, "state");
                    boolean arInFlight = "deploying".equals(arState) || "rolling_back".equals(arState);
                    boolean arFinal = "released".equals(arState) || "rolled_back".equals(arState) || "rollback_failed".equals(arState) || isStageReleased(ar, pid);
                    boolean isProdNode = "production".equals(env) || "prod".equals(env);
                    boolean arApprovalReq = bool(activeRow, "deploy_approval_requested");
                    boolean arApprovalApproved = bool(activeRow, "deploy_approval_approved");
                    if (canManage && bool(arReady, "ready")) {
                        HTMLElement foot = add(node, "div", "");
                        foot.className = "kargo-node-actions";
                        String arLabel = formatReleaseLabel(arId, str(ar, "version")) + " [" + stageName + "]";
                        HTMLElement depBtn = add(foot, "button", Labels.t("releases.gate.deployStageShort", "이 스테이지 배포"));
                        depBtn.setAttribute("type", "button");
                        depBtn.className = "kargo-mini-btn is-promote";
                        depBtn.addEventListener("click", evt -> {
                            evt.stopPropagation();
                            Host.deployReleaseStage(arId, arLabel, pid);
                        });
                    } else if (isProdNode && !arInFlight && !arFinal && arApprovalApproved) {
                        HTMLElement foot = add(node, "div", "");
                        foot.className = "kargo-node-actions";
                        HTMLElement checkBtn = add(foot, "button", Labels.t("releases.gate.checkGatesShort", "잔여 관문 확인"));
                        checkBtn.setAttribute("type", "button");
                        checkBtn.className = "kargo-mini-btn";
                        checkBtn.addEventListener("click", evt -> {
                            evt.stopPropagation();
                            HTMLElement nodeEl = stageNodes.get(pid);
                            if (nodeEl != null) nodeEl.click();
                        });
                    } else if (isProdNode && !arInFlight && !arFinal && arApprovalReq) {
                        HTMLElement foot = add(node, "div", "");
                        foot.className = "kargo-node-actions";
                        HTMLElement inboxBtn = add(foot, "button", Labels.t("releases.gate.goInboxShort", "수신함 승인 확인"));
                        inboxBtn.setAttribute("type", "button");
                        inboxBtn.className = "kargo-mini-btn is-approval";
                        inboxBtn.addEventListener("click", evt -> {
                            evt.stopPropagation();
                            Host.go("/inbox");
                        });
                    } else if (canManage && isProdNode && !arInFlight && !arFinal && !arApprovalReq) {
                        JSONObject arDep = obj(ar, "deployment");
                        String defCase = arDep == null ? "" : str(arDep, "deploy_case_id");
                        if (defCase.isEmpty()) {
                            List<JSONValue> inc = values(ar, "included_cases");
                            if (!inc.isEmpty() && inc.get(0).isString() != null) defCase = inc.get(0).isString().stringValue();
                        }
                        if (defCase.isEmpty() && !cases.isEmpty()) defCase = str(cases.get(0), "case_id");
                        String defSha = arDep == null ? "" : str(arDep, "candidate_sha");
                        if (!defCase.isEmpty()) {
                            HTMLElement foot = add(node, "div", "");
                            foot.className = "kargo-node-actions";
                            final String reqCaseId = defCase;
                            final String reqSha = defSha;
                            HTMLElement reqBtn = add(foot, "button", Labels.t("releases.gate.requestShort", "배포 승인 요청"));
                            reqBtn.setAttribute("type", "button");
                            reqBtn.className = "kargo-mini-btn is-approval";
                            reqBtn.addEventListener("click", evt -> {
                                evt.stopPropagation();
                                Host.requestReleaseDeploy(arId, reqCaseId, reqSha);
                            });
                        }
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
            JSONObject activeRow = findFirstPendingForStage(pRows, pid, archivedIds);
            if (activeRow == null) continue;
            JSONObject ar = obj(activeRow, "release");
            if (ar == null) continue;
            String arState = str(ar, "state");
            if ("released".equals(arState) || "rolled_back".equals(arState) || "rollback_failed".equals(arState)
                    || "deploying".equals(arState) || "rolling_back".equals(arState) || isStageReleased(ar, pid)) {
                continue;
            }
            if (!pendingUpstreamStages(ar, pid, proj).isEmpty()) continue;

            JSONObject arReady = stageReadinessFor(activeRow, pid);
            String arId = str(ar, "release_id");
            String arVer = str(ar, "version");
            String stageName = !str(proj, "name").isEmpty() ? str(proj, "name") : pid;
            String relDisplay = formatReleaseLabel(arId, arVer);
            boolean isReady = bool(arReady, "ready");
            boolean approvalReq = bool(activeRow, "deploy_approval_requested");
            boolean approvalApproved = bool(activeRow, "deploy_approval_approved");
            boolean approvalPending = approvalReq && !approvalApproved;
            int msPassed = (int) num(arReady, "milestones_passed");
            int msTotal = (int) num(arReady, "milestones_total");

            if (!canManage && !approvalReq && !approvalApproved) continue;

            String bannerTone = isReady ? "done" : (approvalPending ? "active" : "warn");
            HTMLElement banner = add(gateCtaSlot, "div", "");
            banner.className = "kargo-gate-cta tone-" + bannerTone;
            banner.setAttribute("data-gate-stage", pid);
            banner.setAttribute("data-gate-release", arId);

            HTMLElement info = add(banner, "div", "");
            info.className = "kargo-gate-cta-info";
            HTMLElement headline = add(info, "div", "");
            headline.className = "kargo-gate-cta-title";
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
            add(info, "p", ctaMetaText).className = "kargo-gate-cta-sub";

            HTMLElement actions = add(banner, "div", "");
            actions.className = "kargo-gate-cta-actions";
            if (isReady && canManage) {
                String arLabel = relDisplay + " [" + stageName + "]";
                HTMLElement btn = actionWithIcon(actions, Labels.t("releases.gateCta.deployBtn", "운영 배포 실행"), () ->
                        Host.deployReleaseStage(arId, arLabel, pid), true, Icons.ROCKET_SOLID, false);
                btn.id = "release-gate-cta-deploy";
            } else if (approvalApproved) {
                if (!pid.equals(selectedGraphStage)) {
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
                String defCase = arDep == null ? "" : str(arDep, "deploy_case_id");
                if (defCase.isEmpty()) {
                    List<JSONValue> inc = values(ar, "included_cases");
                    if (!inc.isEmpty() && inc.get(0).isString() != null) defCase = inc.get(0).isString().stringValue();
                }
                if (defCase.isEmpty() && !cases.isEmpty()) defCase = str(cases.get(0), "case_id");
                String defSha = arDep == null ? "" : str(arDep, "candidate_sha");
                final String reqCaseId = defCase;
                final String reqSha = defSha;
                HTMLElement reqBtn = actionWithIcon(actions, Labels.t("releases.gateCta.requestBtn", "운영 배포 승인 요청"), () -> {
                    if (!reqCaseId.isEmpty()) {
                        Host.requestReleaseDeploy(arId, reqCaseId, reqSha);
                    } else {
                        HTMLElement nodeEl = stageNodes.get(pid);
                        if (nodeEl != null) nodeEl.click();
                    }
                }, true, Icons.ROCKET_SOLID, false);
                reqBtn.id = "release-gate-cta-request";
            }
            if (!pid.equals(selectedGraphStage) && !approvalApproved) {
                actionWithIcon(actions, Labels.t("releases.gateCta.openStageBtn", "운영 스테이지 보기"), () -> {
                    HTMLElement nodeEl = stageNodes.get(pid);
                    if (nodeEl != null) nodeEl.click();
                }, false, Icons.ARROW_RIGHT, false);
            }
            break;
        }

        final String selectedNodeId = selectedGraphStage.isEmpty() ? "" : ("st:" + selectedGraphStage);
        DomGlobal.requestAnimationFrame(ts -> drawKargoEdges(canvas, edges, selectedNodeId));

        final int finalArchivedCount = archivedCount;
        // Selected Stage Detail Panel directly below the graph (re-rendered in-place without redrawing the whole page!)
        refreshDetail[0] = () -> {
            detailHost.innerHTML = "";
            if (selectedGraphStage.isEmpty() || !stageReleases.containsKey(selectedGraphStage)) return;
            JSONObject selProj = stageById.get(selectedGraphStage);
            List<JSONObject> selRows = stageReleases.get(selectedGraphStage);
            HTMLElement detailBox = add(detailHost, "div", "");
            detailBox.className = "kargo-detail";

            HTMLElement detailHead = add(detailBox, "div", "");
            detailHead.className = "kargo-detail-head";
            String selTitle = "__unassigned__".equals(selectedGraphStage)
                    ? "미지정 배포 스테이지"
                    : (selProj != null && !str(selProj, "name").isEmpty() ? str(selProj, "name") : selectedGraphStage);
            HTMLElement dhLeft = add(detailHead, "div", "");
            dhLeft.className = "kargo-detail-title";
            add(dhLeft, "h3", selTitle);
            if (selProj != null) {
                String repo = str(selProj, "repo_id");
                String br = str(selProj, "default_branch");
                if (!repo.isEmpty()) add(dhLeft, "span", repo + (br.isEmpty() ? "" : " / " + br)).className = "badge neutral";
            }
            if (selRows.isEmpty()) {
                if (finalArchivedCount == 0 || showArchivedReleases) {
                    HTMLElement emptyNote = add(detailBox, "p", "이 스테이지에 등록된 릴리즈가 아직 없습니다. 상단의 새 릴리즈 계획 패널에서 릴리즈를 등록해 보세요.");
                    emptyNote.className = "kargo-detail-empty";
                } else {
                    detailHost.innerHTML = "";
                }
            } else {
                if ("__unassigned__".equals(selectedGraphStage)) {
                    List<String> finUnassigned = new ArrayList<>();
                    for (JSONObject ur : selRows) {
                        JSONObject urRel = obj(ur, "release");
                        String ust = str(urRel, "state");
                        if ("released".equals(ust) || "rolled_back".equals(ust)) {
                            finUnassigned.add(str(urRel, "release_id"));
                        }
                    }
                    if (finUnassigned.size() > 1) {
                        action(detailHead, "종료된 미지정 릴리즈 " + finUnassigned.size() + "건 모두 아카이브",
                                () -> archiveReleasesBatch(finUnassigned), false);
                    }
                }
                JSONObject selectedRow = null;
                if (!selectedGraphReleaseId.isEmpty()) {
                    for (JSONObject row : selRows) {
                        if (selectedGraphReleaseId.equals(str(obj(row, "release"), "release_id"))) {
                            selectedRow = row;
                            break;
                        }
                    }
                }
                if (selectedRow == null) {
                    selectedRow = findFirstActive(selRows, archivedIds);
                    if (selectedRow == null) selectedRow = selRows.get(0);
                    selectedGraphReleaseId = str(obj(selectedRow, "release"), "release_id");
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
                    strip.className = "kargo-freight-strip";
                    java.util.function.Consumer<JSONObject> appendPill = row -> {
                        JSONObject r = obj(row, "release");
                        String rid = str(r, "release_id");
                        String ver = str(r, "version");
                        String st = str(r, "state");
                        String pillStage = "__unassigned__".equals(selectedGraphStage) ? "" : selectedGraphStage;
                        boolean pillStageDone = !pillStage.isEmpty() && isStageReleased(r, pillStage);
                        List<String> pillBlockedUps = pillStage.isEmpty() ? new ArrayList<>() : pendingUpstreamStages(r, pillStage, stageById.get(pillStage));
                        boolean pillReady = bool(stageReadinessFor(row, pillStage), "ready");
                        boolean active = rid.equals(selectedGraphReleaseId);
                        HTMLElement pill = add(strip, "button", "");
                        pill.setAttribute("type", "button");
                        pill.className = "kargo-freight-pill" + (active ? " is-selected" : "");
                        add(pill, "strong", ver.isEmpty() ? rid : ver);
                        add(pill, "span", rid).className = "kargo-freight-id";
                        String pillLabel;
                        String pillTone;
                        if ("rolled_back".equals(st) || "rollback_failed".equals(st)) {
                            pillLabel = releaseStateLabel(st);
                            pillTone = "error";
                        } else if (pillStageDone || "released".equals(st)) {
                            pillLabel = "배포 완료";
                            pillTone = "done";
                        } else if (!pillBlockedUps.isEmpty()) {
                            pillLabel = "선행 대기";
                            pillTone = "warn";
                        } else if (stageHasFailedGate(r, pillStage)) {
                            pillLabel = "검증 실패";
                            pillTone = "error";
                        } else if (pillReady) {
                            pillLabel = "배포 준비";
                            pillTone = "active";
                        } else {
                            pillLabel = "검증 중";
                            pillTone = "warn";
                        }
                        add(pill, "span", pillLabel).className = "badge " + pillTone;
                        pill.addEventListener("click", evt -> {
                            if (rid.equals(selectedGraphReleaseId)) return;
                            selectedGraphReleaseId = rid;
                            refreshDetail[0].run();
                        });
                    };
                    for (JSONObject row : chipRows) appendPill.accept(row);
                    if (!dropdownRows.isEmpty()) {
                        boolean selectedInDropdown = false;
                        for (JSONObject dr : dropdownRows) {
                            if (selectedGraphReleaseId.equals(str(obj(dr, "release"), "release_id"))) {
                                selectedInDropdown = true;
                                break;
                            }
                        }
                        elemental2.dom.HTMLSelectElement histSel = (elemental2.dom.HTMLSelectElement) DomGlobal.document.createElement("select");
                        histSel.className = "kargo-history-select" + (selectedInDropdown ? " is-selected" : "");
                        histSel.setAttribute("aria-label", "이전 릴리즈 선택");
                        elemental2.dom.HTMLOptionElement ph = (elemental2.dom.HTMLOptionElement) DomGlobal.document.createElement("option");
                        ph.value = "";
                        ph.textContent = "이전 릴리즈 " + dropdownRows.size() + "건…";
                        ph.selected = !selectedInDropdown;
                        histSel.appendChild(ph);
                        for (JSONObject dr : dropdownRows) {
                            JSONObject r = obj(dr, "release");
                            String rid = str(r, "release_id");
                            String ver = str(r, "version");
                            elemental2.dom.HTMLOptionElement opt = (elemental2.dom.HTMLOptionElement) DomGlobal.document.createElement("option");
                            opt.value = rid;
                            opt.textContent = (ver.isEmpty() ? rid : ver + " · " + rid) + " (" + releaseStateLabel(str(r, "state")) + ")";
                            opt.selected = rid.equals(selectedGraphReleaseId);
                            histSel.appendChild(opt);
                        }
                        histSel.addEventListener("change", evt -> {
                            String nextId = histSel.value;
                            if (nextId != null && !nextId.isEmpty() && !nextId.equals(selectedGraphReleaseId)) {
                                selectedGraphReleaseId = nextId;
                                refreshDetail[0].run();
                            }
                        });
                        strip.appendChild(histSel);
                    }
                }

                HTMLElement cardHost = add(detailBox, "div", "");
                cardHost.className = "kargo-detail-card-host";
                renderReleaseDetailCard(cardHost, selectedRow, cases, stageById, canManage, canRevert, archivedIds);
            }
        };
        refreshDetail[0].run();
    }

    private static List<String> strings(JSONObject o, String key) {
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

    private void addStageWithUpstreams(String pid, Map<String, JSONObject> enabledTargets, Set<String> targetSet) {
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

    private void collectStageWithDownstreams(String pid, Map<String, JSONObject> enabledTargets, Set<String> out) {
        if (pid == null || pid.isEmpty() || !out.add(pid)) return;
        for (Map.Entry<String, JSONObject> ent : enabledTargets.entrySet()) {
            String otherId = ent.getKey();
            if (out.contains(otherId)) continue;
            if (strings(ent.getValue(), "upstream_targets").contains(pid)) {
                collectStageWithDownstreams(otherId, enabledTargets, out);
            }
        }
    }

    private int computeStageDepth(String pid, Map<String, JSONObject> stageById, Set<String> visiting) {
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

    private JSONObject stageReadinessFor(JSONObject row, String stageId) {
        if (row != null && stageId != null && !stageId.isEmpty() && !"__unassigned__".equals(stageId)) {
            JSONObject srMap = obj(row, "stage_readiness");
            if (srMap != null) {
                JSONObject sr = obj(srMap, stageId);
                if (sr != null) return sr;
            }
        }
        return obj(row, "readiness");
    }

    private String stageTone(List<JSONObject> rows, String stageId) {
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

    private static boolean stageHasFailedGate(JSONObject rel, String stageId) {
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

    private static boolean stageSupportsStrategy(JSONObject stageProj) {
        if (stageProj == null) return false;
        return !str(stageProj, "gitops_connector").trim().isEmpty()
                || !str(stageProj, "canary_connector").trim().isEmpty()
                || "sync".equals(str(stageProj, "deployment_mode").trim());
    }

    private boolean isStageReleased(JSONObject rel, String stageId) {
        if (rel == null) return false;
        if ("released".equals(str(rel, "state"))) return true;
        if (stageId == null || stageId.isEmpty() || "__unassigned__".equals(stageId)) return false;
        JSONObject stMap = obj(rel, "stage_states");
        return stMap != null && "released".equals(str(stMap, stageId));
    }

    private static JSONObject filterCIReportForStage(JSONObject ciReport, JSONObject rel, String stageId, boolean stageLocked) {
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

    private static String extractUrlOrigin(String raw) {
        if (!isSafeHttpUrl(raw)) return "";
        int schemeEnd = raw.indexOf("://");
        int slash = raw.indexOf('/', schemeEnd + 3);
        return slash > 0 ? raw.substring(0, slash) : raw;
    }

    private static String buildWorkflowBlobUrl(JSONObject row, JSONObject rel, List<JSONObject> connectors, String workflow, String artUri) {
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

    private static boolean isSafeHttpUrl(String raw) {
        if (raw == null) return false;
        String s = raw.trim().toLowerCase();
        return s.startsWith("https://") || s.startsWith("http://");
    }

    private static String formatExternalLinkLabel(String url) {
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

    private static void fieldInternalLink(HTMLElement parent, String label, String text, String route) {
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

    private static void fieldExternalLink(HTMLElement parent, String label, String text, String href) {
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

    private static void fieldCaseLinks(HTMLElement parent, String label, List<String> ids) {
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

    private List<String> pendingUpstreamStagesForMilestone(JSONObject rel, String stageId) {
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

    private List<String> pendingUpstreamStages(JSONObject rel, String stageId, JSONObject stageProj) {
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

    private JSONObject findLatestReleasedForStage(List<JSONObject> rows, String stageId) {
        if (rows == null) return null;
        for (JSONObject row : rows) {
            if (isStageReleased(obj(row, "release"), stageId)) return row;
        }
        return null;
    }

    private JSONObject findFirstPendingForStage(List<JSONObject> rows, String stageId) {
        return findFirstPendingForStage(rows, stageId, null);
    }

    private JSONObject findFirstPendingForStage(List<JSONObject> rows, String stageId, Set<String> archivedIds) {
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

    private JSONObject findFirstActive(List<JSONObject> rows, Set<String> archivedIds) {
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

    private static int compareReleasesNewestFirst(JSONObject rowA, JSONObject rowB, Set<String> archivedIds) {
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

    private static int[] parseSemVerCore(String raw) {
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

    private JSONObject findLatestByState(List<JSONObject> rows, String state) {
        if (rows == null) return null;
        for (JSONObject row : rows) {
            if (state.equals(str(obj(row, "release"), "state"))) return row;
        }
        return null;
    }

    private void drawKargoEdges(HTMLElement canvas, List<String[]> edges, String selectedNodeId) {
        if (canvas == null || !canvas.isConnected) return;
        Element oldSvg = canvas.querySelector("svg.kargo-edges");
        if (oldSvg != null) oldSvg.remove();
        if (edges == null || edges.isEmpty()) return;

        DOMRect cr = canvas.getBoundingClientRect();
        double w = Math.max(canvas.scrollWidth, cr.width);
        double h = Math.max(canvas.scrollHeight, cr.height);
        String ns = "http://www.w3.org/2000/svg";
        Element svg = DomGlobal.document.createElementNS(ns, "svg");
        svg.setAttribute("class", "kargo-edges");
        svg.setAttribute("width", String.valueOf((int) Math.ceil(w)));
        svg.setAttribute("height", String.valueOf((int) Math.ceil(h)));
        svg.setAttribute("viewBox", "0 0 " + (int) Math.ceil(w) + " " + (int) Math.ceil(h));

        Element defs = DomGlobal.document.createElementNS(ns, "defs");
        for (String kind : new String[]{"default", "active"}) {
            Element marker = DomGlobal.document.createElementNS(ns, "marker");
            marker.setAttribute("id", "kargo-arrow-" + kind);
            marker.setAttribute("viewBox", "0 0 10 10");
            marker.setAttribute("refX", "8");
            marker.setAttribute("refY", "5");
            marker.setAttribute("markerWidth", "6");
            marker.setAttribute("markerHeight", "6");
            marker.setAttribute("orient", "auto-start-reverse");
            Element arrow = DomGlobal.document.createElementNS(ns, "path");
            arrow.setAttribute("d", "M 0 1 L 10 5 L 0 9 z");
            arrow.setAttribute("class", "kargo-arrow-" + kind);
            marker.appendChild(arrow);
            defs.appendChild(marker);
        }
        svg.appendChild(defs);

        for (String[] edge : edges) {
            Element fromEl = canvas.querySelector("[data-node-id=\"" + edge[0] + "\"]");
            Element toEl = canvas.querySelector("[data-node-id=\"" + edge[1] + "\"]");
            if (fromEl == null || toEl == null) continue;
            DOMRect fr = fromEl.getBoundingClientRect();
            DOMRect tr = toEl.getBoundingClientRect();
            double x1 = (fr.right - cr.left) + canvas.scrollLeft;
            double y1 = (fr.top - cr.top) + fr.height / 2.0 + canvas.scrollTop;
            double x2 = (tr.left - cr.left) + canvas.scrollLeft - 4;
            double y2 = (tr.top - cr.top) + tr.height / 2.0 + canvas.scrollTop;
            double dx = Math.max(36, Math.abs(x2 - x1) * 0.45);
            String d = "M " + Math.round(x1) + " " + Math.round(y1)
                    + " C " + Math.round(x1 + dx) + " " + Math.round(y1)
                    + ", " + Math.round(x2 - dx) + " " + Math.round(y2)
                    + ", " + Math.round(x2) + " " + Math.round(y2);
            boolean highlighted = !selectedNodeId.isEmpty() && (selectedNodeId.equals(edge[0]) || selectedNodeId.equals(edge[1]));
            Element path = DomGlobal.document.createElementNS(ns, "path");
            path.setAttribute("d", d);
            path.setAttribute("class", "kargo-edge" + (highlighted ? " is-highlighted" : ""));
            path.setAttribute("marker-end", "url(#kargo-arrow-" + (highlighted ? "active" : "default") + ")");
            svg.appendChild(path);
        }
        canvas.insertBefore(svg, canvas.firstChild);
    }

    private void renderReleaseDetailCard(HTMLElement target, JSONObject row, List<JSONObject> cases, Map<String, JSONObject> stageById, boolean canManage, boolean canRevert, Set<String> archivedIds) {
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

        // 1. Primary & secondary actions at top of card (zero-scroll access)
        boolean isFinalized = "released".equals(state) || "rolled_back".equals(state);
        boolean inFlight = "deploying".equals(state) || "rolling_back".equals(state);
        boolean rollbackFailed = "rollback_failed".equals(state);
        boolean canEdit = canManage && !isFinalized && !inFlight && !rollbackFailed;
        boolean canDeploy = canManage && isReady && canEdit && !stageDone && blockedUps.isEmpty();
        boolean canRollback = canManage && canRevert && ("released".equals(state) || rollbackFailed);
        boolean canVault = canManage && bool(row, "can_export_vault");
        boolean canWiki = canManage && bool(row, "can_publish_wiki");
        if (canEdit || canDeploy || canRollback || canVault || canWiki || (canManage && !inFlight)) {
            HTMLElement topActions = add(c, "div", "");
            topActions.className = "rel-detail-top-actions";
            if (canDeploy) {
                if (!cardStage.isEmpty()) {
                    actionWithIcon(topActions, Labels.t("releases.deployStage", "이 스테이지 배포 실행"),
                            () -> Host.deployReleaseStage(relId, relLabel + " [" + cardStage + "]", cardStage), true, Icons.ROCKET_SOLID, false);
                } else {
                    actionWithIcon(topActions, Labels.t("releases.s042", "배포 실행"),
                            () -> Host.deployRelease(relId, relLabel), true, Icons.ROCKET_SOLID, false);
                }
            } else if (canRollback) {
                actionWithIcon(topActions, Labels.t("releases.s043", "긴급 롤백 실행"),
                        () -> Host.rollbackRelease(relId, relLabel), false, Icons.ROTATE_LEFT, false);
            }
            if (canEdit) {
                textActionWithIcon(topActions, Labels.t("releases.s110", "계획 수정"), () -> {
                    hydratedEditReleaseId = "";
                    Host.go("/releases/" + URL.encodePathSegment(relId) + "/edit");
                }, Icons.COMPASS_DRAFTING);
            }
            if (canManage && !inFlight) {
                String archLabel = isArchived
                        ? "아카이브 해제"
                        : (isFinalized ? "아카이브" : "릴리즈만 아카이브");
                HTMLElement archBtn = textAction(topActions, archLabel, () -> setReleaseArchived(relId, !isArchived));
                if (!isFinalized && !isArchived) {
                    archBtn.setAttribute("title", "미종결 릴리즈만 단독 아카이브합니다 (연결된 케이스·이슈는 유지됨)");
                }
            }
            if (canVault) {
                textActionWithIcon(topActions, Labels.t("releases.s055", "릴리즈 노트 (Obsidian)"),
                        () -> Host.publishReleaseDoc(relId, "obsidian", ""), Icons.FILE_LINES);
            }
            if (canWiki) {
                textActionWithIcon(topActions, Labels.t("releases.s056", "릴리즈 노트 (Confluence)"),
                        () -> Host.publishReleaseDoc(relId, "confluence", ""), Icons.EXTERNAL_LINK);
            }
        }

        // 2. Single-row compact summary metric strip (repo · SHA · milestones + mini bar · date)
        JSONObject dep = obj(r, "deployment");
        String targetRepo = str(r, "target_repo_id");
        String candSha = dep == null ? "" : str(dep, "candidate_sha").trim();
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
        if (!candSha.isEmpty()) {
            String shortSha = candSha.length() > 8 ? candSha.substring(0, 8) : candSha;
            HTMLElement shaBtn = add(summaryStrip, "button", "");
            shaBtn.setAttribute("type", "button");
            shaBtn.className = "rel-metric-chip rel-sha-copy";
            shaBtn.setAttribute("title", "후보 커밋 SHA 복사: " + candSha);
            add(shaBtn, "span", "SHA").className = "rel-metric-k";
            HTMLElement shaCode = add(shaBtn, "code", shortSha);
            shaCode.className = "rel-metric-v";
            shaBtn.addEventListener("click", evt -> {
                try {
                    DomGlobal.navigator.clipboard.writeText(candSha);
                    shaCode.textContent = "복사됨";
                    DomGlobal.setTimeout(args -> shaCode.textContent = shortSha, 1200);
                } catch (Exception ignored) { }
            });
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
                String defCase = dep == null ? "" : str(dep, "deploy_case_id");
                if (defCase.isEmpty()) {
                    List<JSONValue> inc = values(r, "included_cases");
                    if (!inc.isEmpty() && inc.get(0).isString() != null) defCase = inc.get(0).isString().stringValue();
                }
                if (defCase.isEmpty() && !cases.isEmpty()) defCase = str(cases.get(0), "case_id");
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
        }
    }

    private void focusMilestoneFromBlocker(String relId, String blockerText) {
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

    private void renderReleasePRGate(HTMLElement card, String relId, String relState, boolean canManage, JSONObject prRep) {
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
                    "Merge 충돌이 감지된 PR 옆의 '충돌 자동 해결'을 누르면 최신 기본 브랜치를 자동 Merge하거나 담당 에이전트에게 충돌 해소를 즉시 위임합니다."));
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

    private HTMLElement renderConnectorWorkflowsPanel(List<JSONObject> connectorCI, boolean loading) {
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

    private static String formatReleaseLabel(String releaseId, String version) {
        String rid = releaseId == null ? "" : releaseId.trim();
        String ver = version == null ? "" : version.trim();
        if (rid.isEmpty()) return ver;
        if (ver.isEmpty() || rid.toLowerCase().contains(ver.toLowerCase())) return rid;
        return rid + " (" + ver + ")";
    }

    private static String releaseStateLabel(String state) {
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
