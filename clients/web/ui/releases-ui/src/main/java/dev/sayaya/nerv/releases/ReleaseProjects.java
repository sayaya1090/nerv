package dev.sayaya.nerv.releases;

import com.google.gwt.json.client.JSONArray;
import com.google.gwt.json.client.JSONBoolean;
import com.google.gwt.json.client.JSONNumber;
import com.google.gwt.json.client.JSONObject;
import com.google.gwt.json.client.JSONString;
import com.google.gwt.json.client.JSONValue;
import dev.sayaya.nerv.bridge.Host;
import dev.sayaya.nerv.components.Icons;
import dev.sayaya.nerv.components.Labels;
import elemental2.dom.DomGlobal;
import elemental2.dom.HTMLElement;

import java.util.ArrayList;
import java.util.Arrays;
import java.util.Collections;
import java.util.LinkedHashMap;
import java.util.List;
import java.util.Map;
import java.util.function.Consumer;

import static dev.sayaya.nerv.components.View.*;

final class ReleaseProjects {
    static final class MilestoneDraft {
        String id;
        String title;
        String mode;
        String workflow;
        String platformsCsv;

        MilestoneDraft(String id, String title, String mode, String workflow, String platformsCsv) {
            this.id = id == null ? "" : id;
            this.title = title == null ? "" : title;
            this.mode = (mode == null || mode.isEmpty()) ? "manual" : mode;
            this.workflow = workflow == null ? "" : workflow;
            this.platformsCsv = platformsCsv == null ? "" : platformsCsv;
        }
    }

    private boolean formOpen = false;
    private String editingProjectId = "";
    private final Map<String, JSONObject> validationReports = new LinkedHashMap<>();
    private final List<MilestoneDraft> draftMilestones = new ArrayList<>();
    private String draftMilestoneSource = "inline";
    private final Runnable onRerender;
    private final Consumer<String> onReleaseWithProject;

    ReleaseProjects(Runnable onRerender, Consumer<String> onReleaseWithProject) {
        this.onRerender = onRerender;
        this.onReleaseWithProject = onReleaseWithProject;
    }

    boolean isFormOpen() { return formOpen; }
    String editingProjectId() { return editingProjectId; }
    int validationCount() { return validationReports.size(); }

    void openNewForm() {
        editingProjectId = "";
        draftMilestoneSource = "inline";
        draftMilestones.clear();
        draftMilestones.add(new MilestoneDraft("unit", "단위 테스트", "ci_auto", "ci.yml", ""));
        formOpen = true;
        onRerender.run();
    }

    private void openEditForm(JSONObject proj) {
        editingProjectId = str(proj, "project_id").trim();
        String src = str(proj, "milestone_source").trim();
        draftMilestoneSource = src.isEmpty() ? "inline" : src;
        draftMilestones.clear();
        for (JSONObject ms : objects(proj, "milestones")) {
            draftMilestones.add(new MilestoneDraft(
                    str(ms, "milestone_id"),
                    str(ms, "title"),
                    str(ms, "mode"),
                    str(ms, "workflow"),
                    formatPlatformsCsv(obj(ms, "platforms"))
            ));
        }
        formOpen = true;
        onRerender.run();
    }

    private void closeForm() {
        formOpen = false;
        editingProjectId = "";
        draftMilestones.clear();
        onRerender.run();
    }

    void render(JSONObject payload, List<JSONObject> projects) {
        HTMLElement section = add(root(), "section", "");
        section.className = "proj-manager";

        HTMLElement head = add(section, "div", "");
        head.className = "proj-manager-head";
        HTMLElement titleBox = add(head, "div", "");
        titleBox.className = "proj-manager-title";
        add(titleBox, "h2", Labels.t("releases.proj.title", "자동 릴리즈 프로젝트 관리"));
        add(titleBox, "p", Labels.t("releases.proj.subtitle",
                "저장소, CI/GitOps/카나리아 커넥터, 기본 테스트 마일스톤을 프로젝트 단위로 관리합니다. 릴리즈 생성 시 선택한 프로젝트의 설정이 자동으로 채워집니다."))
                .className = "proj-manager-desc";

        if (Host.canManage() && !formOpen) {
            actionWithIcon(head, Labels.t("releases.proj.new", "새 프로젝트 등록"),
                    this::openNewForm, true, Icons.PLUS, false).id = "proj-new-btn";
        }

        if (Host.canManage() && formOpen) {
            JSONObject editing = null;
            if (!editingProjectId.isEmpty()) {
                for (JSONObject p : projects) {
                    if (editingProjectId.equals(str(p, "project_id").trim())) {
                        editing = p;
                        break;
                    }
                }
            }
            renderProjectForm(section, payload, editing);
        }

        if (projects.isEmpty() && !formOpen) {
            HTMLElement emptyCard = add(section, "div", "");
            emptyCard.className = "proj-empty";
            Icons.inline(emptyCard, Icons.FOLDER_OPEN);
            add(emptyCard, "h3", Labels.t("releases.proj.emptyTitle", "등록된 릴리즈 프로젝트가 없습니다"));
            add(emptyCard, "p", Labels.t("releases.proj.emptyDesc",
                    "프로젝트를 등록하면 저장소·커넥터·롤백 기준·검증 마일스톤을 매번 다시 입력하지 않고 한 번에 릴리즈를 준비할 수 있습니다."));
            if (Host.canManage()) {
                actionWithIcon(emptyCard, Labels.t("releases.proj.emptyCta", "첫 프로젝트 등록하기"),
                        this::openNewForm, true, Icons.PLUS, false).id = "proj-empty-new-btn";
            }
            return;
        }

        if (!projects.isEmpty()) {
            HTMLElement grid = add(section, "div", "");
            grid.className = "proj-grid";
            for (JSONObject p : projects) {
                renderProjectCard(grid, p);
            }
        }
    }

    private void renderProjectCard(HTMLElement grid, JSONObject proj) {
        String pid = str(proj, "project_id").trim();
        String name = str(proj, "name").trim();
        if (name.isEmpty()) name = pid;
        String desc = str(proj, "description").trim();
        String repoId = str(proj, "repo_id").trim();
        String branch = str(proj, "default_branch").trim();
        if (branch.isEmpty()) branch = "main";
        String env = str(proj, "default_env").trim();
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
        String msFile = str(proj, "milestone_file").trim();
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
        HTMLElement envBadge = add(badges, "span", env.toUpperCase());
        envBadge.className = "badge " + ("prod".equalsIgnoreCase(env) ? "active" : "neutral");
        HTMLElement stratBadge = add(badges, "span", strategyLabel(strategy));
        stratBadge.className = "badge neutral";
        if (!enabled) {
            HTMLElement disBadge = add(badges, "span", Labels.t("releases.proj.disabled", "비활성"));
            disBadge.className = "badge warn";
        }

        if (!desc.isEmpty()) {
            add(card, "p", desc).className = "proj-card-desc";
        }

        HTMLElement pipe = add(card, "div", "");
        pipe.className = "proj-meta-grid";
        metaItem(pipe, Labels.t("releases.proj.repo", "저장소"), repoId + " (" + branch + ")", !repoId.isEmpty());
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
            add(msBox, "span", Labels.t("releases.proj.msEmpty", "기본 검증 마일스톤 없음 (릴리즈 생성 시 기본값 적용)"))
                    .className = "proj-ms-muted";
        } else {
            add(msBox, "span", Labels.t("releases.proj.msLabel", "검증 마일스톤")).className = "proj-ms-title";
            for (JSONObject ms : milestones) {
                String mt = str(ms, "title").trim();
                if (mt.isEmpty()) mt = str(ms, "milestone_id").trim();
                String mode = str(ms, "mode").trim();
                JSONObject platforms = obj(ms, "platforms");
                int pCount = platforms == null ? 0 : platforms.keySet().size();
                String label = mt + ("ci_auto".equals(mode) ? " · CI" : " · 수동") + (pCount > 0 ? " (" + pCount + " OS)" : "");
                HTMLElement pill = add(msBox, "span", label);
                pill.className = "badge " + ("ci_auto".equals(mode) ? "done" : "neutral");
            }
        }

        // Inline validation report (if user clicked "연결 진단")
        JSONObject report = validationReports.get(pid);
        if (report != null) {
            renderValidationReport(card, report);
        }

        if (Host.canManage()) {
            HTMLElement actions = add(card, "div", "");
            actions.className = "proj-card-actions";
            final String targetPid = pid;
            final String targetName = name;
            HTMLElement releaseBtn = actionWithIcon(actions, Labels.t("releases.proj.releaseNow", "이 프로젝트로 릴리즈"),
                    () -> onReleaseWithProject.accept(targetPid), true, Icons.ROCKET_SOLID, false);
            releaseBtn.setAttribute("data-proj-action", "release");

            HTMLElement validateBtn = actionWithIcon(actions, Labels.t("releases.proj.validate", "연결 진단"), () -> {
                Host.validateProject(targetPid, raw -> {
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
                    () -> Host.deleteProject(targetPid, targetName), false);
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

    private void renderProjectForm(HTMLElement container, JSONObject payload, JSONObject editing) {
        final boolean isUpdate = editing != null;
        HTMLElement form = add(container, "div", "");
        form.className = "proj-form-card";
        form.id = "proj-form";

        HTMLElement head = add(form, "div", "");
        head.className = "proj-form-head";
        add(head, "h3", isUpdate
                ? Labels.t("releases.proj.editTitle", "프로젝트 수정: ") + str(editing, "project_id")
                : Labels.t("releases.proj.createTitle", "새 릴리즈 프로젝트 등록"));
        add(head, "p", Labels.t("releases.proj.formHint",
                "저장소를 선택하면 프로젝트 ID와 이름이 자동으로 제안됩니다. 커넥터는 현재 설정된 목록에서 바로 고를 수 있습니다."))
                .className = "proj-form-hint";

        // Collect available repos, connectors, seats from payload
        List<String> repoIds = new ArrayList<>();
        JSONObject repoHeads = obj(payload, "repo_heads");
        if (repoHeads != null) {
            repoIds.addAll(repoHeads.keySet());
            Collections.sort(repoIds);
        }
        String initRepo = isUpdate ? str(editing, "repo_id").trim() : (repoIds.isEmpty() ? "" : repoIds.get(0));
        if (!initRepo.isEmpty() && !repoIds.contains(initRepo)) {
            repoIds.add(0, initRepo);
        }

        List<String> ciConns = new ArrayList<>();
        List<String> gitOpsConns = new ArrayList<>();
        List<String> canaryConns = new ArrayList<>();
        for (JSONValue cv : values(payload, "connectors")) {
            JSONObject co = cv.isObject();
            if (co == null) continue;
            String prov = str(co, "provider").trim();
            String cname = str(co, "name").trim();
            if (cname.isEmpty()) continue;
            if ("github".equals(prov) || "gitlab".equals(prov)) ciConns.add(cname);
            else if ("argocd".equals(prov)) gitOpsConns.add(cname);
            else if ("prometheus".equals(prov)) canaryConns.add(cname);
        }

        List<String> seatIds = new ArrayList<>();
        for (JSONValue sv : values(payload, "seat_ids")) {
            if (sv.isString() != null && !sv.isString().stringValue().trim().isEmpty()) {
                seatIds.add(sv.isString().stringValue().trim());
            }
        }

        // Section 1: Basic Info
        add(form, "div", Labels.t("releases.proj.secBasic", "1. 기본 정보")).className = "proj-form-section-title";
        HTMLElement basicGrid = add(form, "div", "");
        basicGrid.className = "form-grid proj-form-grid";

        HTMLElement repoInput;
        if (!repoIds.isEmpty()) {
            repoInput = selectField(basicGrid, "proj-repo", Labels.t("releases.proj.repoId", "대상 저장소 (repo_id)"), initRepo, repoIds, false);
        } else {
            repoInput = textField(basicGrid, "proj-repo", Labels.t("releases.proj.repoId", "대상 저장소 (repo_id)"), "my-service", initRepo);
        }

        String initId = isUpdate ? str(editing, "project_id").trim() : slugify(initRepo);
        String initName = isUpdate ? str(editing, "name").trim() : initRepo;
        HTMLElement idInput = textField(basicGrid, "proj-id", Labels.t("releases.proj.id", "프로젝트 ID"), "orders-api", initId);
        if (isUpdate) idInput.setAttribute("disabled", "disabled");
        HTMLElement nameInput = textField(basicGrid, "proj-name", Labels.t("releases.proj.name", "프로젝트 이름"), "주문 서비스", initName);

        // Smart auto-suggest ID & Name when changing repo on create
        if (!isUpdate) {
            repoInput.addEventListener("change", evt -> {
                String r = fieldValue(repoInput).trim();
                if (r.isEmpty()) return;
                if (fieldValue(idInput).trim().isEmpty()) setFieldValue(idInput, slugify(r));
                if (fieldValue(nameInput).trim().isEmpty()) setFieldValue(nameInput, r);
            });
        }

        String initBranch = isUpdate && !str(editing, "default_branch").trim().isEmpty() ? str(editing, "default_branch").trim() : "main";
        HTMLElement branchInput = textField(basicGrid, "proj-branch", Labels.t("releases.proj.branch", "기본 브랜치"), "main", initBranch);

        String initEnv = isUpdate && !str(editing, "default_env").trim().isEmpty() ? str(editing, "default_env").trim() : "prod";
        List<String> envOpts = Arrays.asList("prod", "staging", "dev");
        HTMLElement envSelect = selectField(basicGrid, "proj-env", Labels.t("releases.proj.env", "기본 환경"), initEnv, envOpts, false);

        String initStrat = isUpdate && !str(editing, "default_strategy").trim().isEmpty() ? str(editing, "default_strategy").trim() : "rolling";
        List<String> stratOpts = Arrays.asList("rolling", "canary", "blue_green");
        HTMLElement stratSelect = selectField(basicGrid, "proj-strategy", Labels.t("releases.proj.strategy", "배포 전략"), initStrat, stratOpts, false);

        HTMLElement descInput = textField(basicGrid, "proj-desc", Labels.t("releases.proj.desc", "설명 (선택)"),
                "서비스 릴리즈 범위와 주의사항을 간단히 적어두세요", isUpdate ? str(editing, "description").trim() : "");
        descInput.classList.add("form-span-full");

        // Section 2: Pipeline Connectors & Planner
        add(form, "div", Labels.t("releases.proj.secPipeline", "2. 파이프라인 커넥터 및 담당 에이전트")).className = "proj-form-section-title";
        HTMLElement pipeGrid = add(form, "div", "");
        pipeGrid.className = "form-grid proj-form-grid";

        String initCI = isUpdate ? str(editing, "ci_connector").trim() : (ciConns.isEmpty() ? "" : ciConns.get(0));
        HTMLElement ciInput = ciConns.isEmpty()
                ? textField(pipeGrid, "proj-ci", Labels.t("releases.proj.ciConn", "CI 커넥터 (선택)"), "github", initCI)
                : selectField(pipeGrid, "proj-ci", Labels.t("releases.proj.ciConn", "CI 커넥터 (선택)"), initCI, ciConns, true);

        String initGitOps = isUpdate ? str(editing, "gitops_connector").trim() : (gitOpsConns.isEmpty() ? "" : gitOpsConns.get(0));
        HTMLElement gitOpsInput = gitOpsConns.isEmpty()
                ? textField(pipeGrid, "proj-gitops", Labels.t("releases.proj.gitopsConn", "GitOps 커넥터 (선택)"), "argocd", initGitOps)
                : selectField(pipeGrid, "proj-gitops", Labels.t("releases.proj.gitopsConn", "GitOps 커넥터 (선택)"), initGitOps, gitOpsConns, true);

        HTMLElement gitOpsAppInput = textField(pipeGrid, "proj-gitops-app", Labels.t("releases.proj.gitopsApp", "Argo CD 앱 이름 (선택)"),
                "orders-prod", isUpdate ? str(editing, "gitops_app").trim() : "");

        String initCanary = isUpdate ? str(editing, "canary_connector").trim() : (canaryConns.isEmpty() ? "" : canaryConns.get(0));
        HTMLElement canaryInput = canaryConns.isEmpty()
                ? textField(pipeGrid, "proj-canary", Labels.t("releases.proj.canaryConn", "카나리아 커넥터 (선택)"), "prometheus", initCanary)
                : selectField(pipeGrid, "proj-canary", Labels.t("releases.proj.canaryConn", "카나리아 커넥터 (선택)"), initCanary, canaryConns, true);

        int initCanaryWin = isUpdate ? (int) num(editing, "canary_window_minutes") : 15;
        HTMLElement canaryWinInput = textField(pipeGrid, "proj-canary-win", Labels.t("releases.proj.canaryWin", "카나리아 관찰 시간 (분)"),
                "15", initCanaryWin > 0 ? String.valueOf(initCanaryWin) : "15");

        String initPlanner = isUpdate ? str(editing, "default_planner_seat").trim() : "";
        HTMLElement plannerInput = seatIds.isEmpty()
                ? textField(pipeGrid, "proj-planner", Labels.t("releases.proj.plannerSeat", "기본 계획 에이전트 (선택)"), "builder", initPlanner)
                : selectField(pipeGrid, "proj-planner", Labels.t("releases.proj.plannerSeat", "기본 계획 에이전트 (선택)"), initPlanner, seatIds, true);

        // Section 3: Milestones Policy
        add(form, "div", Labels.t("releases.proj.secMilestones", "3. 테스트 마일스톤 정책")).className = "proj-form-section-title";
        HTMLElement msGrid = add(form, "div", "");
        msGrid.className = "form-grid proj-form-grid";

        HTMLElement msSourceSelect = selectField(msGrid, "proj-ms-source",
                Labels.t("releases.proj.msSource", "마일스톤 정의 방식"),
                draftMilestoneSource, Arrays.asList("inline", "repo_file"), false);

        String initMsFile = isUpdate && !str(editing, "milestone_file").trim().isEmpty()
                ? str(editing, "milestone_file").trim() : ".nerv/release-milestones.toml";
        HTMLElement msFileInput = textField(msGrid, "proj-ms-file",
                Labels.t("releases.proj.msFile", "저장소 마일스톤 파일 경로"),
                ".nerv/release-milestones.toml", initMsFile);

        HTMLElement inlineWrap = add(form, "div", "");
        inlineWrap.className = "proj-ms-editor";
        HTMLElement inlineRows = add(inlineWrap, "div", "");
        inlineRows.className = "proj-ms-rows";

        Runnable syncSourceVisibility = () -> {
            boolean isRepoFile = "repo_file".equals(draftMilestoneSource);
            msFileInput.style.setProperty("display", isRepoFile ? "" : "none");
            inlineWrap.style.setProperty("display", isRepoFile ? "none" : "");
        };
        msSourceSelect.addEventListener("change", evt -> {
            String v = fieldValue(msSourceSelect).trim();
            draftMilestoneSource = "repo_file".equals(v) ? "repo_file" : "inline";
            syncSourceVisibility.run();
        });
        syncSourceVisibility.run();

        Runnable[] rebuildRows = new Runnable[1];
        rebuildRows[0] = () -> {
            inlineRows.innerHTML = "";
            for (int i = 0; i < draftMilestones.size(); i++) {
                final int idx = i;
                MilestoneDraft m = draftMilestones.get(i);
                HTMLElement row = add(inlineRows, "div", "");
                row.className = "proj-ms-row";

                HTMLElement midEl = textField(row, "", Labels.t("releases.proj.msId", "ID"), "e2e", m.id);
                midEl.addEventListener("input", e -> m.id = fieldValue(midEl).trim());

                HTMLElement mTitleEl = textField(row, "", Labels.t("releases.proj.msTitle", "마일스톤 이름"), "크로스 플랫폼 E2E", m.title);
                mTitleEl.addEventListener("input", e -> m.title = fieldValue(mTitleEl).trim());

                HTMLElement mModeEl = selectField(row, "", Labels.t("releases.proj.msMode", "방식"), m.mode, Arrays.asList("ci_auto", "manual"), false);
                HTMLElement mWfEl = textField(row, "", Labels.t("releases.proj.msWorkflow", "CI 워크플로"), "ci.yml", m.workflow);
                mWfEl.addEventListener("input", e -> m.workflow = fieldValue(mWfEl).trim());
                HTMLElement mPlatEl = textField(row, "", Labels.t("releases.proj.msPlatforms", "플랫폼 (os=wf, ...)"), "linux=e2e-linux", m.platformsCsv);
                mPlatEl.addEventListener("input", e -> m.platformsCsv = fieldValue(mPlatEl).trim());

                Runnable syncRowMode = () -> {
                    boolean auto = "ci_auto".equals(m.mode);
                    mWfEl.style.setProperty("display", auto ? "" : "none");
                    mPlatEl.style.setProperty("display", auto ? "" : "none");
                };
                mModeEl.addEventListener("change", e -> {
                    m.mode = fieldValue(mModeEl).trim();
                    syncRowMode.run();
                });
                syncRowMode.run();

                HTMLElement rmBtn = action(row, Labels.t("releases.proj.msRemove", "삭제"), () -> {
                    draftMilestones.remove(idx);
                    rebuildRows[0].run();
                }, false);
                rmBtn.classList.add("proj-ms-remove");
            }
        };
        rebuildRows[0].run();

        HTMLElement addMsRow = add(inlineWrap, "div", "");
        addMsRow.className = "proj-ms-add";
        actionWithIcon(addMsRow, Labels.t("releases.proj.msAdd", "마일스톤 추가"), () -> {
            draftMilestones.add(new MilestoneDraft("ms-" + (draftMilestones.size() + 1), "", "ci_auto", "", ""));
            rebuildRows[0].run();
        }, false, Icons.PLUS, false);

        HTMLElement formErr = add(form, "p", "");
        formErr.className = "proj-form-error";
        formErr.setAttribute("role", "alert");
        formErr.setAttribute("hidden", "");

        HTMLElement actions = add(form, "div", "");
        actions.className = "form-actions";
        actionWithIcon(actions, isUpdate
                ? Labels.t("releases.proj.saveUpdate", "변경사항 저장")
                : Labels.t("releases.proj.saveCreate", "프로젝트 등록"), () -> {
            String pid = fieldValue(idInput).trim();
            String pname = fieldValue(nameInput).trim();
            String repo = fieldValue(repoInput).trim();
            if (pid.isEmpty()) {
                showFormError(formErr, Labels.t("releases.proj.errId", "프로젝트 ID를 입력하세요."));
                idInput.focus();
                return;
            }
            if (repo.isEmpty()) {
                showFormError(formErr, Labels.t("releases.proj.errRepo", "대상 저장소(repo_id)를 선택하거나 입력하세요."));
                repoInput.focus();
                return;
            }
            formErr.setAttribute("hidden", "");

            JSONObject body = new JSONObject();
            body.put("project_id", new JSONString(pid));
            body.put("name", new JSONString(pname.isEmpty() ? pid : pname));
            body.put("description", new JSONString(fieldValue(descInput).trim()));
            body.put("repo_id", new JSONString(repo));
            body.put("default_branch", new JSONString(fieldValue(branchInput).trim()));
            body.put("default_env", new JSONString(fieldValue(envSelect).trim()));
            body.put("default_strategy", new JSONString(fieldValue(stratSelect).trim()));
            body.put("ci_connector", new JSONString(fieldValue(ciInput).trim()));
            body.put("gitops_connector", new JSONString(fieldValue(gitOpsInput).trim()));
            body.put("gitops_app", new JSONString(fieldValue(gitOpsAppInput).trim()));
            body.put("canary_connector", new JSONString(fieldValue(canaryInput).trim()));
            int cw = 15;
            try { cw = Integer.parseInt(fieldValue(canaryWinInput).trim()); } catch (Exception ignored) {}
            if (cw > 0) body.put("canary_window_minutes", new JSONNumber(cw));
            body.put("default_planner_seat", new JSONString(fieldValue(plannerInput).trim()));
            body.put("milestone_source", new JSONString(draftMilestoneSource));
            if ("repo_file".equals(draftMilestoneSource)) {
                body.put("milestone_file", new JSONString(fieldValue(msFileInput).trim()));
            } else {
                JSONArray msArr = new JSONArray();
                int idx = 0;
                for (MilestoneDraft m : draftMilestones) {
                    if (m.id.trim().isEmpty() && m.title.trim().isEmpty()) continue;
                    JSONObject mo = new JSONObject();
                    String mid = m.id.trim().isEmpty() ? ("ms-" + (idx + 1)) : m.id.trim();
                    mo.put("milestone_id", new JSONString(mid));
                    mo.put("title", new JSONString(m.title.trim().isEmpty() ? mid : m.title.trim()));
                    mo.put("mode", new JSONString(m.mode.trim().isEmpty() ? "manual" : m.mode.trim()));
                    if (!m.workflow.trim().isEmpty()) {
                        mo.put("workflow", new JSONString(m.workflow.trim()));
                    }
                    JSONObject platMap = parsePlatformsCsv(m.platformsCsv);
                    if (platMap != null) {
                        mo.put("platforms", platMap);
                    }
                    msArr.set(idx++, mo);
                }
                body.put("milestones", msArr);
            }
            body.put("enabled", JSONBoolean.getInstance(true));

            Host.saveProject(body.toString(), isUpdate, pid, raw -> {
                JSONObject res = parse(raw);
                String err = str(res, "__nerv_error");
                if (!err.isEmpty()) {
                    showFormError(formErr, err);
                    return;
                }
                validationReports.remove(pid);
                closeForm();
            });
        }, true, Icons.CIRCLE_CHECK_SOLID, false).id = "proj-submit-btn";

        action(actions, Labels.t("releases.proj.cancel", "취소"), this::closeForm, false).id = "proj-cancel-btn";
    }

    private static void showFormError(HTMLElement el, String msg) {
        el.textContent = msg;
        el.removeAttribute("hidden");
    }

    private static void metaItem(HTMLElement parent, String label, String value, boolean active) {
        HTMLElement item = add(parent, "div", "");
        item.className = "proj-meta-item" + (active ? "" : " is-muted");
        add(item, "span", label).className = "proj-meta-label";
        add(item, "strong", value).className = "proj-meta-value";
    }

    private static HTMLElement textField(HTMLElement parent, String id, String label, String placeholder, String value) {
        HTMLElement tf = (HTMLElement) DomGlobal.document.createElement("md-outlined-text-field");
        if (id != null && !id.isEmpty()) tf.id = id;
        tf.setAttribute("label", label);
        tf.setAttribute("aria-label", label);
        tf.setAttribute("placeholder", placeholder == null ? "" : placeholder);
        parent.appendChild(tf);
        if (value != null && !value.isEmpty()) setFieldValue(tf, value);
        return tf;
    }

    private static HTMLElement selectField(HTMLElement parent, String id, String label, String currentValue, List<String> options, boolean allowEmpty) {
        HTMLElement sel = add(parent, "md-outlined-select", "");
        if (id != null && !id.isEmpty()) sel.id = id;
        sel.setAttribute("label", label);
        sel.setAttribute("aria-label", label);
        if (allowEmpty) {
            HTMLElement emptyOpt = add(sel, "md-select-option", "");
            emptyOpt.setAttribute("value", "");
            if (currentValue == null || currentValue.isEmpty()) emptyOpt.setAttribute("selected", "");
            add(emptyOpt, "div", Labels.t("releases.proj.noneOpt", "선택 안 함")).setAttribute("slot", "headline");
        }
        List<String> all = new ArrayList<>(options);
        if (currentValue != null && !currentValue.isEmpty() && !all.contains(currentValue)) {
            all.add(0, currentValue);
        }
        for (String optVal : all) {
            HTMLElement opt = add(sel, "md-select-option", "");
            opt.setAttribute("value", optVal);
            if (optVal.equals(currentValue)) opt.setAttribute("selected", "");
            add(opt, "div", optionDisplayLabel(optVal)).setAttribute("slot", "headline");
        }
        if (currentValue != null) setFieldValue(sel, currentValue);
        return sel;
    }

    private static String optionDisplayLabel(String v) {
        if ("inline".equals(v)) return Labels.t("releases.proj.srcInline", "콘솔 직접 관리 (inline)");
        if ("repo_file".equals(v)) return Labels.t("releases.proj.srcRepoFile", "저장소 파일 참조 (repo_file)");
        if ("ci_auto".equals(v)) return Labels.t("releases.proj.modeAuto", "CI 자동 판정");
        if ("manual".equals(v)) return Labels.t("releases.proj.modeManual", "수동 확인");
        if ("rolling".equals(v)) return "Rolling";
        if ("canary".equals(v)) return "Canary";
        if ("blue_green".equals(v)) return "Blue / Green";
        return v;
    }

    private static String strategyLabel(String s) {
        if ("canary".equalsIgnoreCase(s)) return "Canary";
        if ("blue_green".equalsIgnoreCase(s)) return "Blue/Green";
        return "Rolling";
    }

    private static String slugify(String raw) {
        if (raw == null) return "";
        String s = raw.trim().toLowerCase().replaceAll("[^a-z0-9._-]+", "-").replaceAll("^-+|-+$", "");
        return s;
    }

    private static String formatPlatformsCsv(JSONObject platforms) {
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

    private static List<JSONObject> objects(JSONObject o, String key) {
        List<JSONObject> out = new ArrayList<>();
        for (JSONValue v : values(o, key)) {
            if (v != null && v.isObject() != null) out.add(v.isObject());
        }
        return out;
    }

    private static JSONObject parsePlatformsCsv(String csv) {
        if (csv == null || csv.trim().isEmpty()) return null;
        JSONObject out = new JSONObject();
        int count = 0;
        for (String token : csv.split(",")) {
            String t = token.trim();
            int eq = t.indexOf('=');
            if (eq <= 0 || eq >= t.length() - 1) continue;
            String k = t.substring(0, eq).trim();
            String v = t.substring(eq + 1).trim();
            if (!k.isEmpty() && !v.isEmpty()) {
                out.put(k, new JSONString(v));
                count++;
            }
        }
        return count > 0 ? out : null;
    }
}
