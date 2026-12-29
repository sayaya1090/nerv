package dev.sayaya.nerv.releases;

import com.google.gwt.http.client.URL;
import com.google.gwt.json.client.JSONArray;
import com.google.gwt.json.client.JSONBoolean;
import com.google.gwt.json.client.JSONNumber;
import com.google.gwt.json.client.JSONObject;
import com.google.gwt.json.client.JSONParser;
import com.google.gwt.json.client.JSONString;
import com.google.gwt.json.client.JSONValue;
import dev.sayaya.nerv.components.SubscriptionBag;
import dev.sayaya.rx.Observable;
import dev.sayaya.rx.subject.BehaviorSubject;
import dev.sayaya.nerv.bridge.EnvironmentKind;
import dev.sayaya.nerv.bridge.Host;
import dev.sayaya.nerv.bridge.MilestoneMode;
import dev.sayaya.nerv.components.FlowGraph;
import dev.sayaya.nerv.components.Icons;
import dev.sayaya.nerv.components.Labels;
import elemental2.dom.DomGlobal;
import elemental2.dom.HTMLDetailsElement;
import elemental2.dom.HTMLElement;
import elemental2.dom.HTMLInputElement;
import elemental2.dom.KeyboardEvent;

import java.util.ArrayDeque;
import java.util.ArrayList;
import java.util.Arrays;
import java.util.Collections;
import java.util.LinkedHashMap;
import java.util.LinkedHashSet;
import java.util.List;
import java.util.Map;
import java.util.Set;
import java.util.function.Consumer;

import static dev.sayaya.nerv.components.View.*;

final class ReleaseProjects {
    static final class MilestoneDraft {
        String id;
        String title;
        String mode;
        String ownerSeat = "";
        String workflow;
        String script = "";
        String scriptArgsCsv = "";
        boolean detached = false;
        String platformsCsv;
        String workflowInputsCsv = "";
        final Set<String> labels = new LinkedHashSet<>();
        final List<String> checklist = new ArrayList<>();
        final List<String[]> attachments = new ArrayList<>();
        String report = "";
        String publishArtifact = "";
        final List<JSONObject> required = new ArrayList<>();
        String environment = "", testKind = "", trigger = "observe";

        MilestoneDraft(String id, String title, String mode, String workflow, String platformsCsv) {
            this.id = id == null ? "" : id;
            this.title = title == null ? "" : title;
            this.mode = (mode == null || mode.isEmpty()) ? "manual" : mode;
            this.workflow = workflow == null ? "" : workflow;
            this.platformsCsv = platformsCsv == null ? "" : platformsCsv;
        }
    }

    private boolean formOpen = false;
    boolean advancedOpen = false;
    private String editingProjectId = "";
    String draftRepoId = "";
    private String loadedFormKey = "";
    final Map<String, JSONObject> validationReports = new LinkedHashMap<>();
    final List<MilestoneDraft> draftMilestones = new ArrayList<>();
    String draftMilestoneSource = "inline";
    final Runnable onRerender;
    private final ReleaseStageForm stageForm = new ReleaseStageForm(this);
    private final Consumer<String> onReleaseWithProject;

    ReleaseProjects(Runnable onRerender, Consumer<String> onReleaseWithProject) {
        this.onRerender = onRerender;
        this.onReleaseWithProject = onReleaseWithProject;
    }

    boolean isFormOpen() { return formOpen; }
    String editingProjectId() { return editingProjectId; }
    String draftRepoId() { return draftRepoId; }
    int validationCount() { return validationReports.size(); }

    void openNewForm(JSONObject payload, String preferredRepo) {
        editingProjectId = "";
        advancedOpen = false;
        draftRepoId = preferredRepo == null ? "" : preferredRepo.trim();
        draftMilestones.clear();
        draftMilestoneSource = "inline";
        loadedFormKey = "new:" + draftRepoId;
        formOpen = true;
        Releases.currentGateway.go("/releases/stages/new");
    }

    private void openEditForm(JSONObject proj) {
        String pid = str(proj, "project_id").trim();
        loadedFormKey = "";
        Releases.currentGateway.go("/releases/stages/" + URL.encodePathSegment(pid));
    }

    private void hydrateEditDraft(JSONObject proj) {
        editingProjectId = str(proj, "project_id").trim();
        draftRepoId = str(proj, "repo_id").trim();
        advancedOpen = true;
        String src = str(proj, "milestone_source").trim();
        draftMilestoneSource = src.isEmpty() || "project_config".equals(src) ? "inline" : src;
        draftMilestones.clear();
        for (JSONObject ms : objects(proj, "milestones")) {
            draftMilestones.add(new MilestoneDraft(
                    str(ms, "milestone_id"),
                    str(ms, "title"),
                    str(ms, "mode"),
                    str(ms, "workflow"),
                    formatPlatformsCsv(obj(ms, "platforms"))
            ));
            MilestoneDraft draft = draftMilestones.get(draftMilestones.size() - 1);
            draft.ownerSeat = str(ms, "owner_seat").trim();
            draft.environment = str(ms, "environment");
            draft.testKind = str(ms, "test_kind");
            draft.trigger = str(ms, "trigger");
            draft.workflowInputsCsv = formatPlatformsCsv(obj(ms, "workflow_inputs"));
            draft.labels.addAll(strings(ms, "labels"));
            draft.checklist.addAll(strings(ms, "checklist"));
            for (JSONObject a : objects(ms, "attachments")) {
                String u = str(a, "url").trim();
                if (!u.isEmpty()) draft.attachments.add(new String[]{str(a, "title").trim(), u});
            }
            draft.report = str(ms, "report");
            draft.publishArtifact = str(ms, "publish_artifact");
            draft.script = str(ms, "script");
            draft.detached = bool(ms, "detached");
            List<String> sArgs = strings(ms, "script_args");
            if (!sArgs.isEmpty()) draft.scriptArgsCsv = String.join(", ", sArgs);
            draft.required.addAll(objects(ms, "required"));
        }
        formOpen = true;
    }

    void closeForm() {
        formOpen = false;
        advancedOpen = false;
        editingProjectId = "";
        draftRepoId = "";
        loadedFormKey = "";
        draftMilestones.clear();
        Releases.currentGateway.go("/releases/stages");
    }

    void renderFormPage(JSONObject payload, List<JSONObject> projects, String stageId) {
        boolean canManage = Releases.currentGateway.canManage() || bool(payload, "can_manage_workspace_targets");
        HTMLElement section = add(root(), "section", "");
        section.className = "proj-manager";

        HTMLElement head = add(section, "div", "");
        head.className = "proj-manager-head";
        actionWithIcon(head, Labels.t("releases.proj.backToList", "배포 스테이지 목록"),
                this::closeForm, false, Icons.ARROW_LEFT, false).id = "proj-back-btn";

        if (!canManage) {
            add(section, "p", Labels.t("releases.proj.noPerm", "배포 스테이지를 편집할 권한이 없습니다.")).className = "panel-sub";
            return;
        }

        boolean isNew = stageId == null || stageId.trim().isEmpty() || "new".equals(stageId.trim());
        JSONObject editing = null;
        if (!isNew) {
            String targetId = stageId.trim();
            for (JSONObject p : projects) {
                if (targetId.equals(str(p, "project_id").trim())) {
                    editing = p;
                    break;
                }
            }
            if (editing == null) {
                add(section, "p", Labels.t("releases.proj.notFound", "해당 배포 스테이지를 찾을 수 없습니다: ") + targetId).className = "panel-sub";
                return;
            }
            String key = "edit:" + targetId;
            if (!key.equals(loadedFormKey)) {
                hydrateEditDraft(editing);
                loadedFormKey = key;
            }
        } else {
            String key = "new:" + draftRepoId;
            if (!key.equals(loadedFormKey)) {
                editingProjectId = "";
                advancedOpen = false;
                draftMilestones.clear();
                draftMilestoneSource = "inline";
                formOpen = true;
                loadedFormKey = key;
            }
        }
        stageForm.renderProjectForm(section, payload, editing);
    }

    void render(JSONObject payload, List<JSONObject> projects) {
        formOpen = false;
        loadedFormKey = "";
        HTMLElement section = add(root(), "section", "");
        section.className = "proj-manager";

        HTMLElement head = add(section, "div", "");
        head.className = "proj-manager-head";
        HTMLElement titleBox = add(head, "div", "");
        titleBox.className = "proj-manager-title";
        add(titleBox, "h2", Labels.t("releases.proj.title", "배포 스테이지"));
        add(titleBox, "p", Labels.t("releases.proj.subtitle",
                "릴리즈 저장소, 브랜치, 환경, 커넥터 및 검증 정책을 배포 스테이지 단위로 관리합니다. 릴리즈 생성 시 선택한 배포 스테이지의 설정이 자동으로 채워집니다."))
                .className = "proj-manager-desc";

        List<String> allRepos = collectRepoIds(payload);
        Set<String> registeredRepos = new LinkedHashSet<>();
        for (JSONObject p : projects) {
            String r = str(p, "repo_id").trim();
            if (!r.isEmpty()) registeredRepos.add(r);
        }
        List<String> unregisteredRepos = new ArrayList<>();
        for (String r : allRepos) {
            if (!registeredRepos.contains(r)) unregisteredRepos.add(r);
        }

        boolean canManage = Releases.currentGateway.canManage() || bool(payload, "can_manage_workspace_targets");
        if (canManage) {
            String firstSuggestion = unregisteredRepos.isEmpty()
                    ? (allRepos.isEmpty() ? "" : allRepos.get(0))
                    : unregisteredRepos.get(0);
            actionWithIcon(head, Labels.t("releases.proj.new", "배포 스테이지 추가"),
                    () -> openNewForm(payload, firstSuggestion), true, Icons.PLUS, false).id = "proj-new-btn";
        }

        // Quick-add recommendation strip for unregistered repositories
        if (canManage && !unregisteredRepos.isEmpty()) {
            HTMLElement suggestBar = add(section, "div", "");
            suggestBar.className = "proj-suggest-bar";
            add(suggestBar, "span", Labels.t("releases.proj.unregisteredHint", "추천 - 미등록 저장소로 배포 스테이지 추가:")).className = "proj-suggest-label";
            HTMLElement chips = add(suggestBar, "div", "");
            chips.className = "proj-suggest-chips";
            for (String repo : unregisteredRepos) {
                JSONObject rdef = repoDefFor(payload, repo);
                int wfCount = rdef == null ? 0 : strings(rdef, "workflows").size();
                String chipLabel = wfCount > 0
                        ? Labels.t("releases.proj.repoCiDetected", "{0} (CI {1}개 감지)", repo, wfCount)
                        : repo;
                HTMLElement btn = actionWithIcon(chips, chipLabel, () -> openNewForm(payload, repo), false, Icons.PLUS, false);
                btn.setAttribute("data-quick-repo", repo);
            }
        }

        if (projects.isEmpty()) {
            HTMLElement emptyCard = add(section, "div", "");
            emptyCard.className = "proj-empty";
            Icons.inline(emptyCard, Icons.FOLDER_OPEN);
            add(emptyCard, "h3", Labels.t("releases.proj.emptyTitle", "등록된 배포 스테이지가 없습니다"));
            add(emptyCard, "p", Labels.t("releases.proj.emptyDesc",
                    "릴리즈 저장소를 선택하면 커넥터와 검증 관문을 자동으로 추천해 드립니다. 한 번 추가하면 릴리즈를 1클릭으로 시작할 수 있습니다."));
            if (canManage) {
                String first = allRepos.isEmpty() ? "" : allRepos.get(0);
                actionWithIcon(emptyCard, Labels.t("releases.proj.emptyCta", "배포 스테이지 추가"),
                        () -> openNewForm(payload, first), true, Icons.PLUS, false).id = "proj-empty-new-btn";
            }
            return;
        }

        List<JSONObject> orderedProjects = sortStagesByDependency(projects);
        renderStageDependencyGraph(section, orderedProjects, canManage);

        HTMLElement grid = add(section, "div", "");
        grid.className = "proj-grid";
        for (JSONObject p : orderedProjects) {
            renderProjectCard(grid, p, canManage);
        }
    }

    private List<JSONObject> sortStagesByDependency(List<JSONObject> projects) {
        if (projects == null || projects.size() <= 1) {
            return projects == null ? new ArrayList<>() : new ArrayList<>(projects);
        }
        Map<String, JSONObject> byId = new LinkedHashMap<>();
        for (JSONObject p : projects) {
            String pid = str(p, "project_id").trim();
            if (!pid.isEmpty()) byId.put(pid, p);
        }
        Map<String, Integer> depths = new LinkedHashMap<>();
        for (String pid : byId.keySet()) {
            depths.put(pid, computeStageDepth(pid, byId, new LinkedHashSet<>()));
        }
        List<JSONObject> sorted = new ArrayList<>(projects);
        sorted.sort((a, b) -> {
            String idA = str(a, "project_id").trim();
            String idB = str(b, "project_id").trim();
            int depthCmp = Integer.compare(depths.getOrDefault(idA, 1), depths.getOrDefault(idB, 1));
            if (depthCmp != 0) return depthCmp;
            int repoCmp = str(a, "repo_id").trim().compareToIgnoreCase(str(b, "repo_id").trim());
            if (repoCmp != 0) return repoCmp;
            int envCmp = Integer.compare(stageEnvSortRank(str(a, "default_environment").trim()),
                    stageEnvSortRank(str(b, "default_environment").trim()));
            if (envCmp != 0) return envCmp;
            return idA.compareToIgnoreCase(idB);
        });
        return sorted;
    }

    private static int stageEnvSortRank(String env) {
        if (EnvironmentKind.POST_RELEASE.matches(env)) return 2;
        if (EnvironmentKind.PRODUCTION.matches(env)) return 1;
        return 0;
    }

    private void renderStageDependencyGraph(HTMLElement parent, List<JSONObject> projects, boolean canManage) {
        if (projects == null || projects.isEmpty()) return;
        Map<String, JSONObject> byId = new LinkedHashMap<>();
        Set<String> repos = new LinkedHashSet<>();
        for (JSONObject p : projects) {
            String pid = str(p, "project_id").trim();
            if (pid.isEmpty()) continue;
            byId.put(pid, p);
            String repo = str(p, "repo_id").trim();
            if (!repo.isEmpty()) repos.add(repo);
        }
        if (byId.isEmpty()) return;

        Map<String, Integer> depths = new LinkedHashMap<>();
        int maxDepth = 1;
        for (String pid : byId.keySet()) {
            int d = computeStageDepth(pid, byId, new LinkedHashSet<>());
            depths.put(pid, d);
            if (d > maxDepth) maxDepth = d;
        }

        List<FlowGraph.Node> nodes = new ArrayList<>();
        List<FlowGraph.Edge> edges = new ArrayList<>();
        for (String repo : repos) {
            nodes.add(new FlowGraph.Node(
                    "repo:" + repo,
                    repo,
                    Labels.t("releases.proj.sourceRepoDesc", "릴리즈 소스 저장소"),
                    "",
                    Labels.t("releases.proj.repoBadge", "저장소"),
                    "neutral",
                    0,
                    null
            ));
        }
        for (Map.Entry<String, JSONObject> ent : byId.entrySet()) {
            String pid = ent.getKey();
            JSONObject p = ent.getValue();
            String name = str(p, "name").trim();
            if (name.isEmpty()) name = pid;
            String env = str(p, "default_environment").trim();
            boolean isProd = EnvironmentKind.PRODUCTION.matches(env);
            boolean isPost = EnvironmentKind.POST_RELEASE.matches(env);
            String badge = isProd ? Labels.t("releases.env.prodBadge", "운영 (승인 배포)") : (isPost ? Labels.t("releases.env.postBadge", "후처리 (자동 완료)") : Labels.t("releases.env.stagingBadge", "스테이징 (자동 승격)"));
            String tone = isProd ? "active" : (isPost ? "warn" : "done");
            int gates = objects(p, "milestones").size();
            String repo = str(p, "repo_id").trim();
            String branch = str(p, "default_branch").trim();
            if (branch.isEmpty()) branch = "main";
            String meta = (repo.isEmpty() ? "" : repo + " / " + branch) + (gates > 0 ? " " + Labels.t("releases.proj.gatesShortCount", "(검증 {0}개)", gates) : "");
            int col = depths.getOrDefault(pid, 1);
            Runnable onClick = canManage ? () -> openEditForm(p) : null;
            nodes.add(new FlowGraph.Node(
                    "st:" + pid,
                    pid,
                    name,
                    meta,
                    badge,
                    tone,
                    col,
                    onClick
            ));

            List<String> validUps = new ArrayList<>();
            for (String up : strings(p, "upstream_targets")) {
                String u = up.trim();
                if (!u.isEmpty() && byId.containsKey(u) && !u.equals(pid)) {
                    validUps.add(u);
                }
            }
            if (!validUps.isEmpty()) {
                for (String up : validUps) {
                    edges.add(new FlowGraph.Edge("st:" + up, "st:" + pid, isProd ? "active" : "normal", Labels.t("releases.proj.promoteEdge", "승격")));
                }
            } else if (!repo.isEmpty()) {
                edges.add(new FlowGraph.Edge("repo:" + repo, "st:" + pid, "normal", ""));
            }
        }

        String[] colHeaders = new String[maxDepth + 1];
        colHeaders[0] = Labels.t("releases.proj.sourceRepoCol", "소스 저장소");
        for (int c = 1; c <= maxDepth; c++) {
            colHeaders[c] = maxDepth == 1 ? Labels.t("releases.graph.targetCol", "배포 스테이지") : Labels.t("releases.graph.stageStepCol", "{0}단계 스테이지", c);
        }
        FlowGraph.render(
                parent,
                "STAGE DEPENDENCY GRAPH",
                Labels.t("releases.proj.depGraphTitle", "배포 스테이지 의존관계"),
                canManage
                        ? Labels.t("releases.proj.depGraphSubEdit", "스테이지 노드를 클릭하면 해당 스테이지 편집 화면으로 이동합니다")
                        : Labels.t("releases.proj.depGraphSubView", "저장소에서 각 배포 스테이지로의 승격 의존관계입니다"),
                "stage-dep-graph",
                colHeaders,
                nodes,
                edges
        );
    }

    private int computeStageDepth(String pid, Map<String, JSONObject> byId, Set<String> visiting) {
        if (visiting.contains(pid)) return 1;
        visiting.add(pid);
        JSONObject p = byId.get(pid);
        int best = 1;
        if (p != null) {
            for (String up : strings(p, "upstream_targets")) {
                String u = up.trim();
                if (!u.isEmpty() && byId.containsKey(u) && !u.equals(pid)) {
                    int d = computeStageDepth(u, byId, visiting) + 1;
                    if (d > best) best = d;
                }
            }
        }
        visiting.remove(pid);
        return best;
    }

    private void renderProjectCard(HTMLElement grid, JSONObject proj, boolean canManage) {
        String pid = str(proj, "project_id").trim();
        String name = str(proj, "name").trim();
        if (name.isEmpty()) name = pid;
        String desc = str(proj, "description").trim();
        String repoId = str(proj, "repo_id").trim();
        String branch = str(proj, "default_branch").trim();
        if (branch.isEmpty()) branch = "main";
        String env = str(proj, "default_environment").trim();
        if (env.isEmpty()) env = "prod";
        String strategy = str(proj, "default_strategy").trim();
        if (strategy.isEmpty()) strategy = "rolling";
        boolean enabled = !proj.containsKey("enabled") || bool(proj, "enabled");

        String ciConn = str(proj, "ci_connector").trim();
        String gitOpsConn = str(proj, "gitops_connector").trim();
        String gitOpsApp = str(proj, "gitops_app").trim();
        String canaryConn = str(proj, "canary_connector").trim();
        int canaryWin = (int) num(proj, "canary_window_minutes");
        String planner = str(proj, "default_planner_seat").trim();
        String msSource = str(proj, "milestone_source").trim();
        if (msSource.isEmpty()) msSource = "inline";
        String msFile = str(proj, "repo_milestone_file").trim();
        List<JSONObject> milestones = objects(proj, "milestones");

        HTMLElement card = add(grid, "article", "");
        card.className = "proj-card" + (enabled ? "" : " is-disabled");
        card.setAttribute("data-project-id", pid);

        HTMLElement cardHead = add(card, "div", "");
        cardHead.className = "proj-card-head";
        HTMLElement titleGroup = add(cardHead, "div", "");
        titleGroup.className = "proj-card-title";
        add(titleGroup, "h3", name);
        HTMLElement idChip = add(titleGroup, "span", pid);
        idChip.className = "proj-id-chip";

        HTMLElement badges = add(cardHead, "div", "");
        badges.className = "proj-card-badges";
        boolean isProdCard = EnvironmentKind.PRODUCTION.matches(env);
        boolean isPostCard = EnvironmentKind.POST_RELEASE.matches(env);
        HTMLElement envBadge = add(badges, "span", isProdCard ? Labels.t("releases.env.prodBadge", "운영 (승인 배포)") : (isPostCard ? Labels.t("releases.env.postBadge", "후처리 (자동 완료)") : Labels.t("releases.env.stagingBadge", "스테이징 (자동 승격)")));
        envBadge.className = "badge " + (isProdCard ? "active" : (isPostCard ? "warn" : "neutral"));
        HTMLElement stratBadge = add(badges, "span", strategyLabel(strategy));
        stratBadge.className = "badge neutral";
        if (!enabled) {
            HTMLElement disBadge = add(badges, "span", Labels.t("releases.proj.disabled", "비활성"));
            disBadge.className = "badge warn";
        }

        if (!desc.isEmpty()) {
            HTMLElement descEl = add(card, "div", "");
            descEl.className = "proj-card-desc";
            renderMarkdown(descEl, desc);
        }

        HTMLElement pipe = add(card, "div", "");
        pipe.className = "proj-meta-grid";
        metaItem(pipe, Labels.t("releases.proj.repo", "릴리즈 저장소"), repoId + " (" + branch + ")", !repoId.isEmpty());
        metaItem(pipe, Labels.t("releases.proj.ci", "CI"), ciConn.isEmpty() ? Labels.t("releases.proj.unset", "미연결") : ciConn, !ciConn.isEmpty());
        String gitOpsText = gitOpsConn.isEmpty()
                ? (gitOpsApp.isEmpty() ? Labels.t("releases.proj.unset", "미연결") : gitOpsApp)
                : (gitOpsApp.isEmpty() ? gitOpsConn : gitOpsConn + " / " + gitOpsApp);
        metaItem(pipe, "GitOps", gitOpsText, !gitOpsConn.isEmpty() || !gitOpsApp.isEmpty());
        String canaryText = canaryConn.isEmpty()
                ? Labels.t("releases.proj.unset", "미연결")
                : (canaryWin > 0 ? canaryConn + " (" + canaryWin + "m)" : canaryConn);
        metaItem(pipe, Labels.t("releases.proj.canary", "카나리아"), canaryText, !canaryConn.isEmpty());
        if (!planner.isEmpty()) {
            metaItem(pipe, Labels.t("releases.proj.planner", "기본 에이전트"), planner, true);
        }

        HTMLElement msBox = add(card, "div", "");
        msBox.className = "proj-ms-summary";
        if ("repo_file".equals(msSource)) {
            HTMLElement srcChip = add(msBox, "span", Labels.t("releases.proj.msRepoFile", "저장소 파일: ")
                    + (msFile.isEmpty() ? ".nerv/release-milestones.toml" : msFile));
            srcChip.className = "badge neutral";
        } else if (milestones.isEmpty()) {
            add(msBox, "span", Labels.t("releases.proj.msEmpty", "등록된 검증 관문 없음 (릴리즈 생성 시 기본값 적용)"))
                    .className = "proj-ms-muted";
        } else {
            add(msBox, "span", Labels.t("releases.proj.msLabel", "검증 관문")).className = "proj-ms-title";
            for (JSONObject ms : milestones) {
                String mt = str(ms, "title").trim();
                if (mt.isEmpty()) mt = str(ms, "milestone_id").trim();
                String mode = str(ms, "mode").trim();
                JSONObject platforms = obj(ms, "platforms");
                int pCount = platforms == null ? 0 : platforms.keySet().size();
                String modeSuffix = MilestoneMode.CI_AUTO.matches(mode)
                        ? " · CI"
                        : (MilestoneMode.SCRIPT.matches(mode)
                        ? (" · " + Labels.t("releases.proj.modeScriptShort", "스크립트"))
                        : (MilestoneMode.AGENT_AUTO.matches(mode)
                        ? (" · " + Labels.t("releases.proj.modeAgentShort", "에이전트"))
                        : (" · " + Labels.t("releases.proj.modeManualShort", "수동"))));
                String label = mt + modeSuffix + (pCount > 0 ? " (" + pCount + " OS)" : "");
                HTMLElement pill = add(msBox, "span", label);
                pill.className = "badge " + ((MilestoneMode.CI_AUTO.matches(mode) || MilestoneMode.SCRIPT.matches(mode)) ? "done" : (MilestoneMode.AGENT_AUTO.matches(mode) ? "active" : "neutral"));
            }
        }

        JSONObject report = validationReports.get(pid);
        if (report != null) {
            renderValidationReport(card, report);
        }

        if (canManage) {
            HTMLElement actions = add(card, "div", "");
            actions.className = "proj-card-actions";
            final String targetPid = pid;
            final String targetName = name;

            HTMLElement validateBtn = actionWithIcon(actions, Labels.t("releases.proj.validate", "연결 진단"), () -> {
                Releases.currentGateway.validateProject(targetPid, raw -> {
                    JSONObject parsed = parse(raw);
                    if (str(parsed, "__nerv_error").isEmpty()) {
                        validationReports.put(targetPid, parsed);
                        onRerender.run();
                    }
                });
            }, false, Icons.SHIELD_CHECK, false);
            validateBtn.setAttribute("data-proj-action", "validate");

            HTMLElement editBtn = actionWithIcon(actions, Labels.t("releases.proj.edit", "편집"),
                    () -> openEditForm(proj), false, Icons.COMPASS_DRAFTING, false);
            editBtn.setAttribute("data-proj-action", "edit");

            HTMLElement delBtn = action(actions, Labels.t("releases.proj.delete", "삭제"),
                    () -> Releases.currentGateway.deleteProject(targetPid, targetName), false);
            delBtn.classList.add("proj-btn-danger");
            delBtn.setAttribute("data-proj-action", "delete");
        }
    }

    private void renderValidationReport(HTMLElement card, JSONObject report) {
        boolean ok = bool(report, "ok");
        List<JSONObject> checks = objects(report, "checks");
        HTMLElement box = add(card, "div", "");
        box.className = "proj-validation " + (ok ? "is-ok" : "is-error");

        HTMLElement head = add(box, "div", "");
        head.className = "proj-validation-head";
        add(head, "strong", ok
                ? Labels.t("releases.proj.validOk", "연결 진단 통과")
                : Labels.t("releases.proj.validFail", "연결 진단 오류 발견"));

        HTMLElement list = add(box, "ul", "");
        list.className = "proj-validation-list";
        for (JSONObject ch : checks) {
            String st = str(ch, "status").trim();
            String msg = str(ch, "message").trim();
            HTMLElement li = add(list, "li", "");
            li.className = "proj-check-" + st;
            String sym = "ok".equals(st) ? "✓" : ("warn".equals(st) ? "!" : "✕");
            add(li, "span", sym).className = "proj-check-icon";
            add(li, "span", msg);
        }
    }


    static List<String> collectRepoIds(JSONObject payload) {
        Set<String> set = new LinkedHashSet<>();
        JSONObject repoHeads = obj(payload, "repo_heads");
        if (repoHeads != null) {
            List<String> sorted = new ArrayList<>(repoHeads.keySet());
            Collections.sort(sorted);
            set.addAll(sorted);
        }
        for (JSONObject c : objects(payload, "cases")) {
            String r = str(c, "repo_id").trim();
            if (!r.isEmpty()) set.add(r);
        }
        return new ArrayList<>(set);
    }

    static JSONObject repoDefFor(JSONObject payload, String repoId) {
        if (payload == null || repoId == null || repoId.isEmpty()) return null;
        JSONObject repoHeads = obj(payload, "repo_heads");
        return repoHeads == null ? null : obj(repoHeads, repoId);
    }


    static void metaItem(HTMLElement parent, String label, String value, boolean active) {
        HTMLElement item = add(parent, "div", "");
        item.className = "proj-meta-item" + (active ? "" : " is-muted");
        add(item, "span", label).className = "proj-meta-label";
        add(item, "strong", value).className = "proj-meta-value";
    }


    static String labelColorClass(String label) {
        if (label == null) return "tone-neutral";
        String l = label.trim().toLowerCase();
        if (l.contains("보안") || l.contains("sec") || l.contains("긴급") || l.contains("hotfix")) return "tone-error";
        if (l.contains("qa") || l.contains("테스트") || l.contains("test")) return "tone-blue";
        if (l.contains("db") || l.contains("마이그레이션") || l.contains("data")) return "tone-amber";
        if (l.contains("성능") || l.contains("perf")) return "tone-purple";
        if (l.contains("인프라") || l.contains("infra") || l.contains("ops")) return "tone-teal";
        return "tone-neutral";
    }

    static String strategyLabel(String s) {
        if ("canary".equalsIgnoreCase(s)) return "Canary";
        if ("blue_green".equalsIgnoreCase(s)) return "Blue/Green";
        return "Rolling";
    }


    static String formatPlatformsCsv(JSONObject platforms) {
        if (platforms == null || platforms.keySet().isEmpty()) return "";
        List<String> keys = new ArrayList<>(platforms.keySet());
        Collections.sort(keys);
        List<String> parts = new ArrayList<>();
        for (String k : keys) {
            String v = str(platforms, k).trim();
            if (!v.isEmpty()) parts.add(k + "=" + v);
        }
        return String.join(", ", parts);
    }

    static List<JSONObject> objects(JSONObject o, String key) {
        List<JSONObject> out = new ArrayList<>();
        for (JSONValue v : values(o, key)) {
            if (v != null && v.isObject() != null) out.add(v.isObject());
        }
        return out;
    }

    static List<String> strings(JSONObject o, String key) {
        List<String> out = new ArrayList<>();
        for (JSONValue v : values(o, key)) {
            if (v != null && v.isString() != null && !v.isString().stringValue().trim().isEmpty()) {
                out.add(v.isString().stringValue().trim());
            }
        }
        return out;
    }

}
