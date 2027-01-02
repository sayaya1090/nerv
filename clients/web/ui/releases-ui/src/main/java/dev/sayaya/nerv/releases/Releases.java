package dev.sayaya.nerv.releases;

import dev.sayaya.nerv.components.Icons;
import dev.sayaya.nerv.components.Labels;
import dev.sayaya.nerv.components.Live;
import dev.sayaya.nerv.components.RxHost;
import dev.sayaya.nerv.components.SubscriptionBag;
import dev.sayaya.rx.Observable;
import dev.sayaya.rx.subject.BehaviorSubject;
import jsinterop.base.JsPropertyMap;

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
    final ReleasesGateway gateway;
    static ReleasesGateway currentGateway = new HostReleasesGateway();

    public Releases() {
        this(new HostReleasesGateway());
    }

    Releases(ReleasesGateway gateway) {
        this.gateway = gateway != null ? gateway : new HostReleasesGateway();
        currentGateway = this.gateway;
    }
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
    final BehaviorSubject<String> draftRelId$ = BehaviorSubject.behavior("");
    final BehaviorSubject<String> draftRelVersion$ = BehaviorSubject.behavior("");
    final BehaviorSubject<String> draftRelTitle$ = BehaviorSubject.behavior("");
    final BehaviorSubject<String> draftRelSha$ = BehaviorSubject.behavior("");
    final BehaviorSubject<String> draftRelDate$ = BehaviorSubject.behavior("");
    final BehaviorSubject<String> draftRelRollback$ = BehaviorSubject.behavior("");
    final BehaviorSubject<String> draftRelBranch$ = BehaviorSubject.behavior("");
    String draftIssuesCsv;
    String draftCasesCsv;
    boolean draftRelBranchManual = false;
    String suggestedId = "";
    String suggestedVersion = "";
    String draftTargetRepo = "";
    final Set<String> selectedCases = new LinkedHashSet<>();

    void clearReleaseDraftInputs() {
        suggestedId = suggestedVersion = draftTargetRepo = "";
        draftRelId$.next("");
        draftRelVersion$.next("");
        draftRelTitle$.next("");
        draftRelSha$.next("");
        draftRelDate$.next("");
        draftRelRollback$.next("");
        draftRelBranch$.next("");
        draftRelBranchManual = false;
        draftIssuesCsv = null;
        draftCasesCsv = null;
    }
    String selectedRepo = "";
    String selectedGraphStage = "";
    boolean canManageBackMerge;
    String selectedGraphReleaseId = "";
    final BehaviorSubject<String> selectedStage$ = BehaviorSubject.behavior("");
    final BehaviorSubject<String> selectedRelease$ = BehaviorSubject.behavior("");
    final BehaviorSubject<String> archiveQuery$ = BehaviorSubject.behavior("");
    String handledDeepLinkReleaseId = "";
    boolean archiveReleasesOpen = false;
    String archiveReleaseQuery = "";
    String scopeArchiveQuery = "";
    boolean releaseScopeAll = false;
    boolean releaseFilterBlocked = false;
    String pendingCreatedReleaseId = "";

    static boolean isReleaseBlocked(JSONObject row) {
        if (row == null) return false;
        JSONObject r = obj(row, "release");
        if (r == null) return false;
        String st = str(r, "state").trim().toLowerCase();
        if ("deploy_failed".equals(st) || "rollback_failed".equals(st) || "failed".equals(st)
                || "blocked".equals(st) || "rolled_back".equals(st)) {
            return true;
        }
        JSONObject bm = obj(row, "back_merge");
        if (bm == null) bm = obj(r, "back_merge");
        if (bm != null) {
            String bmSt = str(bm, "status").trim().toLowerCase();
            if ("blocked".equals(bmSt) || "failed".equals(bmSt)) return true;
        }
        JSONObject readiness = obj(row, "readiness");
        if (readiness != null && !values(readiness, "blockers").isEmpty()) return true;
        JSONObject upstreams = obj(row, "blocking_upstreams");
        if (upstreams != null && !upstreams.keySet().isEmpty()) return true;
        for (JSONObject m : objects(r, "test_schedule")) {
            String ms = str(m, "status").trim().toLowerCase();
            if ("failed".equals(ms) || "blocked".equals(ms)) return true;
        }
        return false;
    }

    void setReleaseBlockedFilter(boolean blocked, boolean syncUrl) {
        releaseFilterBlocked = blocked;
        releaseScopeAll = false;
        handledDeepLinkReleaseId = "";
        if (syncUrl) {
            Releases.currentGateway.go(blocked ? "/releases?filter=blocked" : "/releases?scope=all");
            return;
        }
        if (!lastSource.isEmpty()) render(lastSource, "");
    }

    String activeScopedReleaseId() {
        return releaseScopeAll ? "" : (selectedGraphReleaseId == null ? "" : selectedGraphReleaseId.trim());
    }

    JSONObject findReleaseRowById(List<JSONObject> releases, String relId) {
        if (releases == null || relId == null || relId.trim().isEmpty()) return null;
        String target = relId.trim();
        for (JSONObject row : releases) {
            JSONObject r = obj(row, "release");
            if (r != null && target.equals(str(r, "release_id").trim())) return row;
        }
        return null;
    }

    void setReleaseScope(String relId, boolean all, boolean syncUrl) {
        if (all) {
            releaseScopeAll = true;
            handledDeepLinkReleaseId = "";
            // A direct release link loads only that release. Re-enter the board
            // to restore the complete authorized scope before rendering "all".
            if (syncUrl) {
                Releases.currentGateway.go("/releases?scope=all");
                return;
            }
            if (!lastSource.isEmpty()) render(lastSource, "");
            return;
        }
        String clean = relId == null ? "" : relId.trim();
        if (clean.isEmpty()) return;
        // Resolve the stage exactly as on direct navigation.
        handledDeepLinkReleaseId = "";
        if (syncUrl) {
            Releases.currentGateway.go("/releases/" + URL.encodePathSegment(clean));
            return;
        }
        if (!lastSource.isEmpty()) render(lastSource, clean);
    }

    void selectGraphStage(String stage) {
        String clean = stage == null ? "" : stage.trim();
        selectedGraphStage = clean;
        if (!clean.equals(selectedStage$.getValue())) {
            selectedStage$.next(clean);
        }
    }

    void selectGraphRelease(String relId) {
        String clean = relId == null ? "" : relId.trim();
        selectedGraphReleaseId = clean;
        if (!clean.equals(selectedRelease$.getValue())) {
            selectedRelease$.next(clean);
        }
    }
    final List<ReleasePlanForm.CustomGateDraft> customPlanGates = new ArrayList<>();
    final Map<String, JSONObject> soakReports = new LinkedHashMap<>();
    String lastSource = "";
    JSONObject seatNames;
    String lastDetail = "";
    final ReleaseProjects projectManager = new ReleaseProjects(
            () -> { if (!lastSource.isEmpty()) render(lastSource, lastDetail); },
            this::startReleaseForProject
    );
    final ReleasePlanForm planForm = new ReleasePlanForm(this);
    final MilestoneDetailModal milestoneModal = new MilestoneDetailModal(this);
    final MilestoneKanban milestoneKanban = new MilestoneKanban(this, milestoneModal);
    final ReleasePipelineGraph pipelineGraph = new ReleasePipelineGraph(this);
    final ReleasePRAndCIPanel prAndCIPanel = new ReleasePRAndCIPanel(this);
    final ReleaseDetailCard detailCard = new ReleaseDetailCard(this, prAndCIPanel);

    void startReleaseForProject(String projectId) {
        selectedProjectId = projectId == null ? "" : projectId.trim();
        selectedTargetIds.clear();
        if (!selectedProjectId.isEmpty()) selectedTargetIds.add(selectedProjectId);
        editingReleaseId = "";
        hydratedEditReleaseId = "";
        planOpen = true;
        Releases.currentGateway.go("/releases/new");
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
        // CASE-NERV-1580: Do not optimistically hide/mark as archived in localStorage before server confirms;
        // partial archive returns archived:false with archive_progress.pending and must stay visible.
        Releases.currentGateway.archiveRelease(clean, archived);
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
        Releases.currentGateway.archiveReleasesBatch(String.join(",", cleanIds));
    }

    private static final java.util.Set<String> VOLATILE_TIMESTAMP_KEYS = new java.util.HashSet<>(
            java.util.Arrays.asList("updated_at", "checked_at", "observed_at", "fetched_at", "last_checked_at", "refreshed_at", "at")
    );

    static JSONValue stripVolatileTimestamps(JSONValue val) {
        if (val == null || val.isNull() != null) return val;
        JSONObject obj = val.isObject();
        if (obj != null) {
            JSONObject clean = new JSONObject();
            for (String k : obj.keySet()) {
                if (VOLATILE_TIMESTAMP_KEYS.contains(k)) continue;
                clean.put(k, stripVolatileTimestamps(obj.get(k)));
            }
            return clean;
        }
        JSONArray arr = val.isArray();
        if (arr != null) {
            JSONArray clean = new JSONArray();
            for (int i = 0; i < arr.size(); i++) {
                clean.set(i, stripVolatileTimestamps(arr.get(i)));
            }
            return clean;
        }
        return val;
    }

    String repoHeadsSignature(JSONValue repoHeads) {
        JSONValue clean = stripVolatileTimestamps(repoHeads);
        return clean == null ? "" : clean.toString();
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
                        "stage_states", "stage_upstreams", "release_date", "freeze_date", "included_cases", "included_issues"}) {
                    if (r.get(k) != null) rs.put(k, r.get(k));
                }
                if (r.get("deployment") != null) {
                    rs.put("deployment", stripVolatileTimestamps(r.get("deployment")));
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
                if (row.get(k) != null) item.put(k, stripVolatileTimestamps(row.get(k)));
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

    public void onModuleLoad() { Releases.currentGateway.register("releases", this::render); }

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
        Observable<JsPropertyMap<Object>> releasesSlice$ = Live.releasesSlice();
        if (releasesSlice$ != null) {
            SubscriptionBag.forCurrentPage().add(releasesSlice$.skip(1).subscribe(slice -> {
                String key = Live.text(slice, "key");
                if (!key.isEmpty()) Live.mark("data-release-id", key, "updated");
            }));
        }
        lastSource = source;
        lastDetail = detail == null ? "" : detail;
        JSONObject payload = parse(source);
        // Workspace operators can run tests but back-merge actions require an admin.
        canManageBackMerge = Releases.currentGateway.canManage() &&
                (payload.get("can_manage_workspace_targets") == null || bool(payload, "can_manage_workspace_targets"));
        seatNames = obj(payload, "seat_names");
        List<JSONObject> releases = objects(payload, "releases");
        List<JSONObject> issues = objects(payload, "issues");
        List<JSONObject> feedbacks = objects(payload, "feedbacks");
        List<JSONObject> cases = objects(payload, "cases");
        List<JSONObject> projects = objects(payload, "projects");
        List<JSONObject> connectorCI = objects(payload, "connector_ci");
        boolean hasConnectorCI = bool(payload, "has_connector_ci");

        soakReports.clear();
        serverArchivedReleases.clear();
        Set<String> serverUnarchivedReleases = new LinkedHashSet<>();
        for (JSONObject row : releases) {
            JSONObject r = obj(row, "release");
            JSONObject soak = obj(row, "soak");
            if (r != null && soak != null) soakReports.put(str(r, "release_id"), soak);
            if (r != null) {
                String rid = str(r, "release_id").trim();
                if (!rid.isEmpty()) {
                    if (bool(row, "archived")) {
                        serverArchivedReleases.add(rid);
                    } else {
                        serverUnarchivedReleases.add(rid);
                    }
                }
            }
        }
        // Reconcile localStorage cache against authoritative server archived:false rows (CASE-NERV-1580)
        if (!serverUnarchivedReleases.isEmpty()) {
            try {
                Storage store = Storage.getLocalStorageIfSupported();
                String raw = store == null ? null : store.getItem("nerv.archivedReleases");
                if (raw != null && !raw.trim().isEmpty()) {
                    Set<String> kept = new LinkedHashSet<>();
                    boolean changed = false;
                    for (String s : raw.split(",")) {
                        String t = s.trim();
                        if (t.isEmpty()) continue;
                        if (serverUnarchivedReleases.contains(t)) {
                            changed = true;
                        } else {
                            kept.add(t);
                        }
                    }
                    if (changed && store != null) {
                        store.setItem("nerv.archivedReleases", String.join(",", kept));
                    }
                }
            } catch (Exception ignored) {}
        }
        boolean canManageTargets = Releases.currentGateway.canManage() || bool(payload, "can_manage_workspace_targets");
        boolean canPlan = Releases.currentGateway.canManage() || bool(payload, "can_plan_workspace_release");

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
                    projects, payload.get("connectors"), payload.get("repo_heads"), payload.get("seat_ids"), seatNames, payload.get("verification_seats"), canManageTargets,
                    projectManager.draftRepoId());
            return;
        }
        if (trimmedDetail.startsWith("stages/")) {
            MilestoneDetailModal.closeModalSilently();
            activeTab = "projects";
            String stageId = URL.decodePathSegment(trimmedDetail.substring(7));
            panel("stage-form", () -> projectManager.renderFormPage(payload, projects, stageId),
                    projects, payload.get("connectors"), payload.get("repo_heads"), payload.get("seat_ids"), seatNames, payload.get("verification_seats"), canManageTargets,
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
                    projects, payload.get("connectors"), payload.get("repo_heads"), payload.get("seat_ids"), seatNames, payload.get("verification_seats"), canManageTargets,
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
                panel("plan-denied", () -> empty(Labels.t("releases.planDenied", "릴리즈 계획을 작성하거나 수정할 권한이 없습니다."), Icons.LOCK));
                return;
            }
            panel("plan", () -> planForm.renderPlanReleasePanel(payload, cases, issues, projects),
                    payload.get("release_suggestions"), payload.get("empty_release_suggestion"),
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
            panel("empty", () -> empty(Labels.t("releases.s001", "등록된 릴리즈가 없습니다."), Icons.ROCKET_SOLID));
            return;
        }

        boolean workspaceTests = bool(payload, "can_operate_workspace_release");
        Releases.currentGateway.onPageCleanup(MilestoneDetailModal::closeModalSilently);
        syncGraphSelectionFromUrl(trimmedDetail, releases);
        Set<String> archivedRelIds = loadArchivedReleases();
        String scopedRelId = activeScopedReleaseId();
        JSONObject scopedRelRow = findReleaseRowById(releases, scopedRelId);
        JSONObject scopedRelease = scopedRelRow == null ? null : obj(scopedRelRow, "release");
        boolean canUnarchive = Releases.currentGateway.canManage() || canPlan;
        if (!releases.isEmpty()) {
            panel("release-scope", () -> ReleaseScopeBar.render(this, releases, archivedRelIds, canUnarchive),
                    releaseScopeAll, releaseFilterBlocked, scopedRelId, releaseGraphSignature(releases), new ArrayList<>(archivedRelIds), canUnarchive);
        }
        if (!releases.isEmpty() || !projects.isEmpty()) {
            pipelineGraph.renderReleaseGraph(payload, projects, releases, cases, Releases.currentGateway.canManage() || workspaceTests, Releases.currentGateway.canManage() || bool(payload, "can_rollback_workspace_release"));
        }
        milestoneKanban.renderOrPatchMilestoneKanban(projects, releases, cases, objects(payload, "connectors"), workspaceTests);
        syncMilestoneModalFromUrl(trimmedDetail, releases, workspaceTests);
        panel("trace", () -> pipelineGraph.renderTraceabilityGraph(feedbacks, issues, cases, releases),
                feedbacks, issues, cases, traceReleaseSignature(releases), new ArrayList<>(archivedRelIds), scopedRelId);

        List<JSONObject> archivedReleaseRows = new ArrayList<>();
        for (JSONObject row : releases) {
            JSONObject r = obj(row, "release");
            if (r == null) continue;
            if (archivedRelIds.contains(str(r, "release_id").trim())) {
                archivedReleaseRows.add(row);
            }
        }
        if (!archivedReleaseRows.isEmpty()) {
            JSONArray archivedAtInputs = new JSONArray();
            for (JSONObject row : archivedReleaseRows) {
                archivedAtInputs.set(archivedAtInputs.size(), fields(row, "archived_at"));
            }
            panel("archived-releases", () -> detailCard.renderArchivedReleasesPanel(archivedReleaseRows, canUnarchive),
                    releaseGraphSignature(archivedReleaseRows), archivedAtInputs, canUnarchive);
        }

        if (!connectorCI.isEmpty()) {
            panel("ci", () -> prAndCIPanel.renderConnectorWorkflowsPanel(connectorCI, false, scopedRelease), connectorCI, scopedRelId);
        } else if (hasConnectorCI) {
            panel("ci", () -> {
                HTMLElement asyncSection = prAndCIPanel.renderConnectorWorkflowsPanel(new ArrayList<>(), true, scopedRelease);
                SubscriptionBag.forCurrentPage().add(RxHost.loadConnectorCI().subscribe(json -> {
                    if (!asyncSection.isConnected) return;
                    JSONObject ciPayload = parse(json);
                    List<JSONObject> loaded = objects(ciPayload, "connector_ci");
                    prAndCIPanel.populateConnectorWorkflowsBody(asyncSection, loaded, false, scopedRelease);
                }));
            }, scopedRelId);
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
                    infoEl.textContent = selectedRepo.isEmpty()
                            ? Labels.t("releases.selection.count", "선택된 케이스 {0}개", selectedCases.size())
                            : Labels.t("releases.selection.countWithRepo", "선택된 케이스 {0}개 (저장소: {1})", selectedCases.size(), selectedRepo);
                }
                Element createBtn = bar.querySelector(".trace-create-rel-btn");
                if (createBtn != null) {
                    createBtn.textContent = Labels.t("releases.selection.createBtn", "선택한 {0}개 케이스로 릴리즈 만들기", selectedCases.size());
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
    }

    void renderTabBar(int releaseCount, int projectCount, boolean canPlan) {
        HTMLElement wrap = add(root(), "div", "");
        wrap.className = "rel-tabs-bar";
        HTMLElement bar = add(wrap, "md-tabs", "");
        bar.className = "rel-tabs";

        boolean isBoard = "board".equals(activeTab);
        boolean isProjects = "projects".equals(activeTab);

        HTMLElement boardTab = add(bar, "md-primary-tab", "");
        boardTab.id = "rel-tab-board";
        boardTab.setAttribute("inline-icon", "");
        boardTab.setAttribute("data-rel-tab", "board");
        boardTab.className = "rel-tab" + (isBoard ? " is-active" : "");
        if (isBoard) boardTab.setAttribute("active", "");
        Icons.slot(boardTab, "icon", Icons.ROCKET_SOLID);
        add(boardTab, "span", Labels.t("releases.tab.board", "릴리즈 보드"));
        if (releaseCount > 0) {
            HTMLElement cnt = add(boardTab, "span", String.valueOf(releaseCount));
            cnt.className = "rel-tab-count";
        }

        HTMLElement projTab = add(bar, "md-primary-tab", "");
        projTab.id = "rel-tab-projects";
        projTab.setAttribute("inline-icon", "");
        projTab.setAttribute("data-rel-tab", "projects");
        projTab.className = "rel-tab" + (isProjects ? " is-active" : "");
        if (isProjects) projTab.setAttribute("active", "");
        Icons.slot(projTab, "icon", Icons.FOLDER_OPEN);
        add(projTab, "span", Labels.t("releases.tab.projects", "배포 스테이지"));
        HTMLElement pCnt = add(projTab, "span", String.valueOf(projectCount));
        pCnt.className = "rel-tab-count";

        jsinterop.base.Js.asPropertyMap(bar).set("activeTabIndex", isProjects ? 1 : 0);
        bar.addEventListener("change", evt -> {
            Object activeTabObj = jsinterop.base.Js.asPropertyMap(bar).get("activeTab");
            if (activeTabObj instanceof elemental2.dom.Element) {
                String key = ((elemental2.dom.Element) activeTabObj).getAttribute("data-rel-tab");
                if ("board".equals(key) && !"board".equals(activeTab)) {
                    Releases.currentGateway.go("/releases");
                } else if ("projects".equals(key) && !"projects".equals(activeTab)) {
                    Releases.currentGateway.go("/releases/stages");
                }
            }
        });

        if (canPlan && isBoard) {
            HTMLElement newBtn = actionWithIcon(wrap, Labels.t("releases.s057", "새 릴리즈 계획"),
                    () -> Releases.currentGateway.go("/releases/new"), true, Icons.PLUS, false);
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
        return stageTone(rows, stageId, null);
    }

    String stageTone(List<JSONObject> rows, String stageId, JSONObject stageProj) {
        if (rows == null || rows.isEmpty()) return "neutral";
        for (JSONObject row : rows) {
            JSONObject rel = obj(row, "release");
            String st = str(rel, "state");
            if (st.endsWith("_failed") || "rolled_back".equals(st)) return "error";
        }
        JSONObject active = findFirstPendingForStage(rows, stageId, null, stageProj, selectedGraphReleaseId);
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
            Releases.currentGateway.go(route);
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
                    Releases.currentGateway.go("/cases/" + URL.encodePathSegment(id));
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

    String firstActiveStageForRelease(JSONObject rel) {
        if (rel == null) return "";
        List<String> tids = strings(rel, "target_ids");
        for (String tid : tids) {
            if (!tid.isEmpty() && !isStageReleased(rel, tid)) {
                return tid;
            }
        }
        String pid = str(rel, "project_id").trim();
        if (!pid.isEmpty() && !isStageReleased(rel, pid)) {
            return pid;
        }
        if (!pid.isEmpty()) return pid;
        return tids.isEmpty() ? "" : tids.get(0);
    }

    JSONObject findFirstPendingForStage(List<JSONObject> rows, String stageId) {
        return findFirstPendingForStage(rows, stageId, null, null, "");
    }

    JSONObject findFirstPendingForStage(List<JSONObject> rows, String stageId, Set<String> archivedIds) {
        return findFirstPendingForStage(rows, stageId, archivedIds, null, "");
    }

    JSONObject findFirstPendingForStage(List<JSONObject> rows, String stageId, Set<String> archivedIds, JSONObject stageProj, String preferredReleaseId) {
        if (rows == null) return null;
        String pref = preferredReleaseId == null ? "" : preferredReleaseId.trim();
        // 1. Honor explicitly selected release if it belongs to this stage and is still pending here.
        if (!pref.isEmpty()) {
            for (JSONObject row : rows) {
                JSONObject r = obj(row, "release");
                if (r == null) continue;
                String rid = str(r, "release_id").trim();
                if (!pref.equals(rid)) continue;
                if (archivedIds != null && archivedIds.contains(rid)) break;
                String st = str(r, "state");
                if (!"rolled_back".equals(st) && !isStageReleased(r, stageId)) return row;
                break;
            }
        }
        // 2. Prefer an unlocked pending release (upstream stages all released) over a newer upstream-blocked release.
        JSONObject firstPending = null;
        for (JSONObject row : rows) {
            JSONObject r = obj(row, "release");
            if (r == null) continue;
            String rid = str(r, "release_id").trim();
            if (archivedIds != null && archivedIds.contains(rid)) continue;
            String st = str(r, "state");
            if ("rolled_back".equals(st) || isStageReleased(r, stageId)) continue;
            if (firstPending == null) firstPending = row;
            if (stageProj == null || pendingUpstreamStages(r, stageId, stageProj).isEmpty()) {
                return row;
            }
        }
        return firstPending;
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
        detailCard.renderReleaseDetailCard(target, row, cases, stageById, canManage, canRevert, archivedIds);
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

    private void syncGraphSelectionFromUrl(String trimmedDetail, List<JSONObject> releases) {
        String routeRelId = trimmedDetail == null || trimmedDetail.isEmpty() ? "" : URL.decodePathSegment(trimmedDetail).trim();
        if (routeRelId.isEmpty()) {
            if (!handledDeepLinkReleaseId.isEmpty()) {
                selectGraphRelease("");
                showArchivedReleases = false;
            }
            handledDeepLinkReleaseId = "";
            if (!pendingCreatedReleaseId.isEmpty() && findReleaseRowById(releases, pendingCreatedReleaseId) != null) {
                releaseScopeAll = false;
                selectGraphRelease(pendingCreatedReleaseId);
                pendingCreatedReleaseId = "";
                return;
            }
            releaseFilterBlocked = "blocked".equals(readQueryParam("filter"));
            releaseScopeAll = !releaseFilterBlocked && "all".equals(readQueryParam("scope"));
            if (releaseScopeAll) {
                selectGraphRelease("");
                showArchivedReleases = false;
                return;
            }
            if (releaseFilterBlocked) {
                JSONObject curRow = findReleaseRowById(releases, selectedGraphReleaseId);
                if (curRow == null || !isReleaseBlocked(curRow)) {
                    Set<String> archivedIds = loadArchivedReleases();
                    JSONObject firstBlocked = null;
                    for (JSONObject row : releases) {
                        JSONObject r = obj(row, "release");
                        if (r == null) continue;
                        String rid = str(r, "release_id").trim();
                        if (archivedIds.contains(rid)) continue;
                        if (isReleaseBlocked(row)) {
                            firstBlocked = row;
                            break;
                        }
                    }
                    if (firstBlocked != null) {
                        JSONObject rel = obj(firstBlocked, "release");
                        selectGraphRelease(str(rel, "release_id").trim());
                        selectGraphStage(firstActiveStageForRelease(rel));
                    } else {
                        selectGraphRelease("");
                    }
                }
                return;
            }
            if (findReleaseRowById(releases, selectedGraphReleaseId) == null) {
                JSONObject first = findFirstActive(releases, loadArchivedReleases());
                if (first == null) {
                    releaseScopeAll = true;
                    selectGraphRelease("");
                    return;
                }
                JSONObject rel = obj(first, "release");
                selectGraphRelease(str(rel, "release_id").trim());
                selectGraphStage(firstActiveStageForRelease(rel));
            }
            return;
        }
        if (routeRelId.equals(handledDeepLinkReleaseId)) {
            return;
        }
        for (JSONObject row : releases) {
            JSONObject rel = obj(row, "release");
            if (rel == null) continue;
            String relId = str(rel, "release_id").trim();
            if (!routeRelId.equals(relId)) continue;
            handledDeepLinkReleaseId = routeRelId;
            releaseScopeAll = false;
            selectedGraphReleaseId = relId;
            selectGraphRelease(relId);
            showArchivedReleases = loadArchivedReleases().contains(relId);
            String stageId = firstActiveStageForRelease(rel);
            selectedGraphStage = stageId.isEmpty() ? "__unassigned__" : stageId;
            return;
        }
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
            if (existing.querySelector("[data-soak]") != null) {
                milestoneModal.updateSoak(existing, existing.getAttribute("data-release-id"));
            }
            return;
        }
        boolean canManage = Releases.currentGateway.canManage() || workspaceTests;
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
            case "back_merging": return Labels.t("releases.backMerge.inProgress", "역병합 진행 중");
            case "released": return Labels.t("releases.s053", "배포 완료");
            case "rolled_back": return Labels.t("releases.s054", "롤백됨");
            default: return state;
        }
    }
}
