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

import static dev.sayaya.nerv.releases.ReleaseProjects.*;

final class ReleaseStageForm {
    private final ReleaseProjects owner;

    ReleaseStageForm(ReleaseProjects owner) {
        this.owner = owner;
    }

    void renderProjectForm(HTMLElement container, JSONObject payload, JSONObject editing) {
        final boolean isUpdate = editing != null;
        HTMLElement form = add(container, "div", "");
        form.className = "proj-form-card";
        form.id = "proj-form";

        HTMLElement head = add(form, "div", "");
        head.className = "proj-form-head";
        add(head, "h3", isUpdate
                ? Labels.t("releases.proj.editTitle", "배포 대상 편집: ") + str(editing, "project_id")
                : Labels.t("releases.proj.createTitle", "배포 대상 추가"));
        add(head, "p", Labels.t("releases.proj.formHint",
                "저장소만 고르면 브랜치·커넥터·CI 워크플로가 자동 추천됩니다. 세부 설정은 필요할 때만 펼쳐서 조정하세요."))
                .className = "proj-form-hint";

        // Gather available repos, connectors, seats
        List<String> repoIds = collectRepoIds(payload);
        String initRepo = isUpdate
                ? str(editing, "repo_id").trim()
                : (!owner.draftRepoId.isEmpty() ? owner.draftRepoId : (repoIds.isEmpty() ? "" : repoIds.get(0)));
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
            if (bool(co,"ci_status")) ciConns.add(cname);
            else if ("argocd".equals(prov)) gitOpsConns.add(cname);
            else if ("prometheus".equals(prov)) canaryConns.add(cname);
        }

        List<String> seatIds = new ArrayList<>();
        for (JSONValue sv : values(payload, "seat_ids")) {
            if (sv.isString() != null && !sv.isString().stringValue().trim().isEmpty()) {
                seatIds.add(sv.isString().stringValue().trim());
            }
        }
        String stageZoneInit = isUpdate && !str(editing, "zone").isEmpty() ? str(editing, "zone") : "secure";
        String initialWsForOrder = isUpdate ? str(editing, "workspace_id") : str(payload, "verification_workspace_id");
        seatIds = sortSeatIdList(stageZoneInit, initialWsForOrder, seatIds);

        JSONObject rdef = repoDefFor(payload, initRepo);
        String recBranch = rdef != null && !str(rdef, "default_branch").trim().isEmpty() ? str(rdef, "default_branch").trim() : "main";
        List<String> detectedWorkflows = rdef == null ? new ArrayList<>() : strings(rdef, "workflows");


        // === ESSENTIAL SECTION (Only 3 core fields!) ===
        HTMLElement basicGrid = add(form, "div", "");
        basicGrid.className = "proj-form-grid";

        HTMLElement repoInput;
        if (!repoIds.isEmpty()) {
            repoInput = selectField(basicGrid, "proj-repo", Labels.t("releases.proj.repoId", "릴리즈 저장소 (repo_id)"), initRepo, repoIds, false);
        } else {
            repoInput = textField(basicGrid, "proj-repo", Labels.t("releases.proj.repoId", "릴리즈 저장소 (repo_id)"), "my-service", initRepo);
        }
        repoInput.classList.add("form-span-full");

        List<String> workspaceIds = new ArrayList<>();
        for (JSONValue value : values(payload, "workspaces")) {
            if (value.isObject() != null) workspaceIds.add(str(value.isObject(), "workspace_id"));
        }
        String initialWorkspace = isUpdate ? str(editing, "workspace_id") : str(payload, "verification_workspace_id");
        String stageZone = isUpdate && !str(editing, "zone").isEmpty() ? str(editing, "zone") : "secure";
        HTMLElement workspaceInput = workspaceIds.isEmpty() ? null : selectField(basicGrid, "proj-workspace",
                Labels.t("auth.workspace", "워크스페이스"), initialWorkspace, workspaceIds, true);
        String initId = isUpdate ? str(editing, "project_id").trim() : slugify(initRepo);
        String initName = isUpdate ? str(editing, "name").trim() : initRepo;
        HTMLElement nameInput = textField(basicGrid, "proj-name", Labels.t("releases.proj.name", "스테이지 이름"),
                Labels.t("releases.proj.namePlaceholder", "예: 일본 운영"), initName);
        HTMLElement idInput = textField(basicGrid, "proj-id", Labels.t("releases.proj.id", "스테이지 ID"),
                Labels.t("releases.proj.idPlaceholder", "예: jp-prod"), initId);
        if (isUpdate) idInput.setAttribute("disabled", "disabled");

        final Set<String> selectedUpstreams = new LinkedHashSet<>();
        if (isUpdate) selectedUpstreams.addAll(strings(editing, "upstream_targets"));
        List<JSONObject> allStages = objects(payload, "projects");
        Set<String> blockedByCycle = isUpdate ? collectDescendantStages(initId, allStages) : Collections.emptySet();
        selectedUpstreams.removeAll(blockedByCycle);
        final Map<String, String> targetRepoById = new LinkedHashMap<>();
        List<JSONObject> otherTargets = new ArrayList<>();
        for (JSONObject p : allStages) {
            String otherId = str(p, "project_id").trim();
            if (otherId.isEmpty()) continue;
            targetRepoById.put(otherId, str(p, "repo_id").trim());
            if (isUpdate && (otherId.equals(initId) || blockedByCycle.contains(otherId))) continue;
            otherTargets.add(p);
        }
        final Runnable[] syncUpstreamRef = new Runnable[1];
        final Map<String, HTMLElement> upstreamChipById = new LinkedHashMap<>();
        final HTMLElement[] upstreamRepoHintRef = new HTMLElement[1];
        Runnable syncUpstreamsForRepo = () -> {
            String curRepo = fieldValue(repoInput).trim();
            int hiddenCount = 0;
            boolean changed = false;
            for (Map.Entry<String, HTMLElement> entry : upstreamChipById.entrySet()) {
                String otId = entry.getKey();
                HTMLElement chip = entry.getValue();
                String otRepo = targetRepoById.getOrDefault(otId, "");
                boolean compatible = curRepo.isEmpty() || otRepo.isEmpty() || curRepo.equals(otRepo);
                chip.style.setProperty("display", compatible ? "" : "none");
                if (!compatible) {
                    hiddenCount++;
                    if (selectedUpstreams.remove(otId)) {
                        changed = true;
                    }
                    chip.removeAttribute("selected");
                    jsinterop.base.Js.asPropertyMap(chip).set("selected", false);
                }
            }
            if (upstreamRepoHintRef[0] != null) {
                if (hiddenCount > 0 && !curRepo.isEmpty()) {
                    upstreamRepoHintRef[0].textContent = Labels.t(
                            "releases.proj.upstreamRepoExcludedHint",
                            "다른 저장소의 스테이지 {0}개는 선택한 저장소({1})와 달라 선행 스테이지에서 제외됩니다.",
                            String.valueOf(hiddenCount),
                            curRepo
                    );
                    upstreamRepoHintRef[0].removeAttribute("hidden");
                } else {
                    upstreamRepoHintRef[0].setAttribute("hidden", "");
                }
            }
            if (changed && syncUpstreamRef[0] != null) syncUpstreamRef[0].run();
        };
        if (!otherTargets.isEmpty() || !blockedByCycle.isEmpty()) {
            HTMLElement upWrap = add(basicGrid, "div", "");
            upWrap.className = "proj-field-with-chips form-span-full";
            add(upWrap, "div", Labels.t("releases.proj.upstreams", "선행 스테이지 (선택 - 지정한 스테이지가 먼저 배포 완료되어야 승격)")).className = "proj-meta-label";
            if (!otherTargets.isEmpty()) {
                HTMLElement chipSet = add(upWrap, "md-chip-set", "");
                chipSet.id = "proj-upstream-targets";
                for (JSONObject ot : otherTargets) {
                    String otId = str(ot, "project_id").trim();
                    String otName = str(ot, "name").trim();
                    String otEnv = str(ot, "default_environment").trim();
                    HTMLElement chip = add(chipSet, "md-filter-chip", "");
                    String lbl;
                    if (otName.isEmpty() || otName.equalsIgnoreCase(otId)) {
                        lbl = otId + (otEnv.isEmpty() ? "" : " (" + otEnv + ")");
                    } else {
                        lbl = otName + " (" + otId + (otEnv.isEmpty() ? "" : " / " + otEnv) + ")";
                    }
                    chip.setAttribute("label", lbl);
                    chip.setAttribute("data-value", otId);
                    chip.setAttribute("data-repo-id", str(ot, "repo_id").trim());
                    if (selectedUpstreams.contains(otId)) chip.setAttribute("selected", "");
                    chip.addEventListener("click", evt -> {
                        if (selectedUpstreams.contains(otId)) selectedUpstreams.remove(otId);
                        else selectedUpstreams.add(otId);
                        if (syncUpstreamRef[0] != null) syncUpstreamRef[0].run();
                    });
                    upstreamChipById.put(otId, chip);
                }
                HTMLElement repoHint = add(upWrap, "p", "");
                repoHint.className = "proj-form-hint";
                repoHint.setAttribute("hidden", "");
                upstreamRepoHintRef[0] = repoHint;
                syncUpstreamsForRepo.run();
            }
            if (!blockedByCycle.isEmpty()) {
                add(upWrap, "p", Labels.t("releases.proj.cycleExcludedHint", "하위 스테이지({0})는 순환 의존 방지를 위해 선행 스테이지 선택에서 제외됩니다.", String.join(", ", blockedByCycle))).className = "proj-form-hint";
            }
        }

        HTMLElement descInput = textField(basicGrid, "proj-desc", Labels.t("releases.proj.descRequired", "스테이지 설명 (필수)"),
                Labels.t("releases.proj.descPlaceholder", "서비스 릴리즈 범위, 환경 특성, 배포 절차 및 주의사항을 자유롭게 적어주세요 (에이전트 테스트 계획 제안에 활용)"), isUpdate ? str(editing, "description").trim() : "");
        descInput.setAttribute("type", "textarea");
        descInput.setAttribute("rows", "5");
        descInput.classList.add("form-span-full", "proj-desc-textarea");

        // === SMART RECOMMENDATION SUMMARY & 1-CLICK PRESETS ===
        HTMLElement recBox = add(form, "div", "");
        recBox.className = "proj-rec-box";
        HTMLElement recHead = add(recBox, "div", "");
        recHead.className = "proj-rec-head";
        add(recHead, "strong", Labels.t("releases.proj.recTitle", "자동 추천 설정"));
        HTMLElement recSummaryEl = add(recBox, "div", "");
        recSummaryEl.className = "proj-rec-pills";

        // === COLLAPSIBLE ADVANCED SETTINGS (auto-filled, out of the way) ===
        HTMLDetailsElement adv = (HTMLDetailsElement) DomGlobal.document.createElement("details");
        adv.id = "proj-advanced";
        adv.className = "proj-advanced";
        if (owner.advancedOpen) adv.open = true;
        adv.addEventListener("toggle", evt -> owner.advancedOpen = adv.open);
        HTMLElement advSummaryEl = add(adv, "summary", "");
        advSummaryEl.className = "proj-advanced-summary";
        Icons.inline(advSummaryEl, Icons.GEARS);
        HTMLElement advSummaryText = add(advSummaryEl, "span", "");

        HTMLElement advBody = add(adv, "div", "");
        advBody.className = "proj-advanced-body";

        // Sub-section A: Branch, Env, Strategy, Description
        HTMLElement secDeployTitle = add(advBody, "div", "");
        secDeployTitle.id = "proj-sec-deploy";
        secDeployTitle.className = "proj-form-section-title";
        Icons.inline(secDeployTitle, Icons.CODE_BRANCH);
        add(secDeployTitle, "span", Labels.t("releases.proj.secDeploy", "배포 환경 및 전략"));
        HTMLElement deployGrid = add(advBody, "div", "");
        deployGrid.className = "proj-form-grid";

        String initBranch = isUpdate && !str(editing, "default_branch").trim().isEmpty() ? str(editing, "default_branch").trim() : recBranch;
        HTMLElement branchInput = textField(deployGrid, "proj-branch", Labels.t("releases.proj.branch", "배포 브랜치"), "main", initBranch);

        Map<String, HTMLElement> backFields = new LinkedHashMap<>();
        backFields.put("back_merge_mode", policySelect(deployGrid, "proj-back_merge_mode", Labels.t("releases.bm.back_merge_mode", "역병합 방식"), isUpdate ? str(editing, "back_merge_mode") : "", new String[][]{{"disabled", Labels.t("releases.bm.disabled", "사용 안 함")}, {"case", Labels.t("releases.bm.case", "케이스 기반")}, {"actions", Labels.t("releases.bm.actions", "GitHub Actions")}}));
        String verification = isUpdate ? str(editing, "back_merge_verification") : "";
        HTMLElement verificationSelect = policySelect(deployGrid, "proj-back_merge_verification",
                Labels.t("releases.bm.verification", "역병합 검증 방식"), verification.isEmpty() ? "github" : verification,
                new String[][]{{"github", ReleaseBackmergePanel.verificationLabel("github")},
                               {"nerv_ci", ReleaseBackmergePanel.verificationLabel("nerv_ci")}});
        backFields.put("back_merge_verification", verificationSelect);
        backFields.put("pr_usage", policySelect(deployGrid, "proj-pr_usage", Labels.t("releases.bm.pr_usage", "프로젝트 PR 사용"), isUpdate ? str(editing, "pr_usage") : "", new String[][]{{"allowed", Labels.t("releases.bm.allowed", "허용")}, {"forbidden", Labels.t("releases.bm.forbidden", "금지")}}));
        backFields.put("back_merge_workflow", textField(deployGrid, "proj-back_merge_workflow", Labels.t("releases.bm.back_merge_workflow", "역병합 워크플로"), "sync.yml", isUpdate ? str(editing, "back_merge_workflow") : ""));
        backFields.put("back_merge_ci", textField(deployGrid, "proj-back_merge_ci", Labels.t("releases.bm.back_merge_ci", "역병합 검증 워크플로"), "verify.yml", isUpdate ? str(editing, "back_merge_ci") : ""));
        backFields.put("back_merge_check", textField(deployGrid, "proj-back_merge_check", Labels.t("releases.bm.back_merge_check", "필수 검사"), "quality-check", isUpdate ? str(editing, "back_merge_check") : ""));
        backFields.put("back_merge_method", textField(deployGrid, "proj-back_merge_method", Labels.t("releases.bm.back_merge_method", "병합 방식"), "merge", isUpdate ? str(editing, "back_merge_method") : ""));
        HTMLElement policyHint = add(advBody, "p", "");
        policyHint.className = "proj-form-hint";
        policyHint.setAttribute("role", "status");
        HTMLElement modeSelect = backFields.get("back_merge_mode");
        Runnable updateVerification = () -> {
            String mode = fieldValue(modeSelect);
            boolean actions = "actions".equals(mode);
            boolean active = actions || "case".equals(mode);
            boolean nerv = active && "nerv_ci".equals(fieldValue(verificationSelect));
            if (active) verificationSelect.removeAttribute("disabled");
            else verificationSelect.setAttribute("disabled", "");
            HTMLElement workflow = backFields.get("back_merge_workflow");
            if (nerv && !actions) workflow.setAttribute("disabled", "");
            else workflow.removeAttribute("disabled");
            String hint = nerv ? ReleaseBackmergePanel.verificationWarning() : "";
            if (actions) hint += " " + Labels.t("releases.bm.dependencies", "Actions에는 back-merge 환경과 BACK_MERGE_TOKEN 시크릿이 필요합니다. 환경을 사용할 수 없으면 케이스 방식을 선택하세요.");
            if (actions && nerv) hint += " " + Labels.t("releases.bm.variable", "NERV_BACK_MERGE_POLICY에서 verification을 nerv_ci로 설정하세요.");
            policyHint.textContent = hint;
        };
        modeSelect.addEventListener("change", e -> updateVerification.run());
        verificationSelect.addEventListener("change", e -> updateVerification.run());
        updateVerification.run();
        String initEnv = isUpdate && !str(editing, "default_environment").trim().isEmpty() ? str(editing, "default_environment").trim() : "production";
        HTMLElement envSelect = add(deployGrid, "md-outlined-select", "");
        envSelect.id = "proj-env";
        envSelect.setAttribute("label", Labels.t("releases.proj.env", "배포 승인 정책"));
        String[][] envOpts = new String[][]{
                {"production", Labels.t("releases.env.prodOpt", "운영 (승인 후 수동 배포)")},
                {"staging", Labels.t("releases.env.stagingOpt", "스테이징 (관문 통과 시 자동 승격)")},
                {"post_release", Labels.t("releases.env.postOpt", "후처리 (선행 배포 완료 후 관문 통과 시 자동 완료)")}
        };
        for (String[] eo : envOpts) {
            HTMLElement opt = add(envSelect, "md-select-option", "");
            opt.setAttribute("value", eo[0]);
            if (eo[0].equals(initEnv)) opt.setAttribute("selected", "");
            add(opt, "div", eo[1]).setAttribute("slot", "headline");
        }
        setFieldValue(envSelect, initEnv);

        String initGitOps = isUpdate ? str(editing, "gitops_connector").trim() : "";
        String initGitOpsApp = isUpdate ? str(editing, "gitops_app").trim() : "";
        String initCanary = isUpdate ? str(editing, "canary_connector").trim() : "";
        boolean hasGitOpsControl = !gitOpsConns.isEmpty() || !initGitOps.isEmpty() || !initGitOpsApp.isEmpty();
        boolean hasCanaryControl = !canaryConns.isEmpty() || !initCanary.isEmpty();
        boolean hasStrategyControl = hasGitOpsControl || hasCanaryControl;

        String initStrat = isUpdate && !str(editing, "default_strategy").trim().isEmpty() ? str(editing, "default_strategy").trim() : "rolling";
        final HTMLElement stratSelect = hasStrategyControl
                ? selectField(deployGrid, "proj-strategy", Labels.t("releases.proj.strategy", "기본 배포 전략"), initStrat, Arrays.asList("rolling", "canary", "blue_green"), false)
                : null;

        int initCanaryWin = isUpdate ? (int) num(editing, "canary_window_minutes") : 15;
        final HTMLElement canaryWinInput = hasCanaryControl
                ? textField(deployGrid, "proj-canary-win", Labels.t("releases.proj.canaryWin", "카나리 관찰 시간 (분)"),
                    "15", initCanaryWin > 0 ? String.valueOf(initCanaryWin) : "15")
                : null;

        // Sub-section B: Pipeline Connectors & Planner
        HTMLElement secPipeTitle = add(advBody, "div", "");
        secPipeTitle.id = "proj-sec-pipeline";
        secPipeTitle.className = "proj-form-section-title";
        Icons.inline(secPipeTitle, Icons.WAVE_PULSE);
        add(secPipeTitle, "span", Labels.t("releases.proj.secPipeline", "파이프라인 커넥터 및 컴패니언"));
        HTMLElement pipeGrid = add(advBody, "div", "");
        pipeGrid.className = "proj-form-grid";

        String initCI = isUpdate ? str(editing, "ci_connector").trim() : "";
        HTMLElement ciInput = ciConns.isEmpty()
                ? textField(pipeGrid, "proj-ci", Labels.t("releases.proj.ciConn", "CI 커넥터 (선택)"), "github", initCI)
                : selectField(pipeGrid, "proj-ci", Labels.t("releases.proj.ciConn", "CI 커넥터 (선택)"), initCI, ciConns, true);

        String initPlanner = isUpdate ? str(editing, "default_planner_seat").trim() : "";
        HTMLElement plannerInput = seatIds.isEmpty()
                ? textField(pipeGrid, "proj-planner", Labels.t("releases.proj.plannerSeat", "기본 계획 에이전트 (선택)"), "builder", initPlanner)
                : selectField(pipeGrid, "proj-planner", Labels.t("releases.proj.plannerSeat", "기본 계획 에이전트 (선택)"), initPlanner, seatIds, true, obj(payload, "seat_names"));

        final HTMLElement modeInput;
        final HTMLElement gitOpsInput;
        final HTMLElement gitOpsAppInput;
        if (hasGitOpsControl) {
            modeInput = selectField(pipeGrid, "proj-deployment-mode", Labels.t("releases.deployMode", "배포 실행 방식"), isUpdate && "sync".equals(str(editing,"deployment_mode")) ? "sync" : "record", Arrays.asList("record","sync"), false);
            add(pipeGrid,"small",Labels.t("releases.syncHelp","sync를 선택하면 승인된 커밋을 GitOps 앱에 배포하고 실제 반영을 확인합니다."));
            gitOpsInput = gitOpsConns.isEmpty()
                    ? textField(pipeGrid, "proj-gitops", Labels.t("releases.proj.gitopsConn", "GitOps 커넥터 (선택)"), "argocd", initGitOps)
                    : selectField(pipeGrid, "proj-gitops", Labels.t("releases.proj.gitopsConn", "GitOps 커넥터 (선택)"), initGitOps, gitOpsConns, true);

            HTMLElement gitOpsAppWrap = add(pipeGrid, "div", "");
            gitOpsAppWrap.className = "proj-field-with-chips";
            gitOpsAppInput = textField(gitOpsAppWrap, "proj-gitops-app", Labels.t("releases.proj.gitopsApp", "Argo CD 앱 이름 (선택)"),
                    "orders-prod", initGitOpsApp);
            if (!initRepo.isEmpty()) {
                HTMLElement appChips = add(gitOpsAppWrap, "div", "");
                appChips.className = "proj-mini-chips";
                for (String sug : Arrays.asList(initRepo + "-prod", initRepo + "-staging")) {
                    miniChip(appChips, sug, () -> setFieldValue(gitOpsAppInput, sug));
                }
            }
        } else {
            modeInput = null;
            gitOpsInput = null;
            gitOpsAppInput = null;
        }

        final HTMLElement canaryInput;
        if (hasCanaryControl) {
            canaryInput = canaryConns.isEmpty()
                    ? textField(pipeGrid, "proj-canary", Labels.t("releases.proj.canaryConn", "카나리 커넥터 (선택)"), "prometheus", initCanary)
                    : selectField(pipeGrid, "proj-canary", Labels.t("releases.proj.canaryConn", "카나리 커넥터 (선택)"), initCanary, canaryConns, true);
            canaryInput.classList.add("form-span-full");
        } else {
            canaryInput = null;
        }

        // Sub-section C: Verification Milestones
        HTMLElement secMsTitle = add(advBody, "div", "");
        secMsTitle.id = "proj-sec-milestones";
        secMsTitle.className = "proj-form-section-title";
        Icons.inline(secMsTitle, Icons.SHIELD_CHECK);
        add(secMsTitle, "span", Labels.t("releases.proj.secMilestones", "테스트 마일스톤 정책"));
        HTMLElement msGrid = add(advBody, "div", "");
        msGrid.className = "proj-form-grid";

        HTMLElement msSourceSelect = selectField(msGrid, "proj-ms-source",
                Labels.t("releases.proj.msSource", "마일스톤 정의 방식"),
                owner.draftMilestoneSource, Arrays.asList("inline", "repo_file", "repo_file_with_fallback", "manual"), false);

        String initMsFile = isUpdate && !str(editing, "repo_milestone_file").trim().isEmpty()
                ? str(editing, "repo_milestone_file").trim() : ".nerv/release-milestones.toml";
        HTMLElement msFileInput = textField(msGrid, "proj-ms-file",
                Labels.t("releases.proj.msFile", "저장소 마일스톤 파일 경로"),
                ".nerv/release-milestones.toml", initMsFile);

        HTMLElement inlineWrap = add(advBody, "div", "");
        inlineWrap.className = "proj-ms-editor";
        HTMLElement inlineRows = add(inlineWrap, "div", "");
        inlineRows.className = "proj-ms-rows";

        final String[] curState = new String[] { initBranch, initEnv, initStrat, initCI, initGitOps, initCanary, initPlanner, initMsFile };
        Runnable refreshSummary = () -> {
            String br = curState[0];
            String env = curState[1];
            String strat = curState[2];
            String ci = curState[3];
            String goConn = curState[4];
            String canConn = curState[5];
            String pl = curState[6];
            String msFileVal = curState[7];
            String msDesc = owner.draftMilestoneSource.startsWith("repo_file")
                    ? Labels.t("releases.proj.msRepoFileShort", "저장소 파일") + " (" + (msFileVal.isEmpty() ? ".nerv/release-milestones.toml" : msFileVal) + ")"
                    : Labels.t("releases.proj.msCount", "검증 항목 {0}개", String.valueOf(owner.draftMilestones.size()));

            recSummaryEl.innerHTML = "";
            boolean hasUpstreams = !selectedUpstreams.isEmpty();
            branchInput.style.setProperty("display", hasUpstreams ? "none" : "");
            String sourceLabel = hasUpstreams ? Labels.t("releases.proj.candidateInherit", "선행 후보 상속") + " (" + String.join(", ", selectedUpstreams) + ")" : (br.isEmpty() ? "main" : br);
            recPill(recSummaryEl, hasUpstreams ? Labels.t("releases.proj.deploySource", "배포 소스") : Labels.t("releases.proj.branchShort", "브랜치"), sourceLabel, true);
            boolean isProdSummary = EnvironmentKind.PRODUCTION.matches(env) || env.isEmpty();
            boolean isPostSummary = EnvironmentKind.POST_RELEASE.matches(env);
            String envLabel = isProdSummary ? Labels.t("releases.env.prodBadge", "운영 (승인 배포)") : (isPostSummary ? Labels.t("releases.env.postBadge", "후처리 (자동 완료)") : Labels.t("releases.env.stagingBadge", "스테이징 (자동 승격)"));
            String envShort = isProdSummary ? Labels.t("releases.env.prodShort", "운영") : (isPostSummary ? Labels.t("releases.env.postShort", "후처리") : Labels.t("releases.env.stagingShort", "스테이징"));
            recPill(recSummaryEl, Labels.t("releases.proj.policyStrategy", "승인 정책 / 전략"), envLabel + " / " + strategyLabel(strat), true);
            recPill(recSummaryEl, "CI", ci.isEmpty() ? Labels.t("releases.proj.unset", "미연결") : ci, !ci.isEmpty());
            if (!goConn.isEmpty()) recPill(recSummaryEl, "GitOps", goConn, true);
            if (!canConn.isEmpty()) recPill(recSummaryEl, "Canary", canConn, true);
            if (!pl.isEmpty()) recPill(recSummaryEl, Labels.t("releases.proj.agentShort", "에이전트"), pl, true);
            recPill(recSummaryEl, Labels.t("releases.proj.verifyShort", "검증"), msDesc, true);

            advSummaryText.textContent = Labels.t("releases.proj.advToggle", "세부 파이프라인 / 검증 관문 설정")
                    + " (" + sourceLabel
                    + " / " + envShort
                    + " / " + strategyLabel(strat)
                    + (ci.isEmpty() ? "" : " / CI: " + ci)
                    + " / " + msDesc + ")";
        };
        syncUpstreamRef[0] = refreshSummary;

        Runnable syncSourceVisibility = () -> {
            boolean isRepoFile = owner.draftMilestoneSource.startsWith("repo_file");
            msFileInput.style.setProperty("display", isRepoFile ? "" : "none");
            inlineWrap.style.setProperty("display", "repo_file".equals(owner.draftMilestoneSource) ? "none" : "");
            refreshSummary.run();
        };
        msSourceSelect.addEventListener("change", evt -> {
            String v = fieldValue(msSourceSelect).trim();
            owner.draftMilestoneSource = v;
            syncSourceVisibility.run();
        });

        Runnable[] rebuildRows = new Runnable[1];
        rebuildRows[0] = () -> {
            String workspace = workspaceInput == null ? initialWorkspace : fieldValue(workspaceInput).trim();
            List<String> verifiers = new ArrayList<>();
            for (JSONObject candidate : objects(payload, "verification_seats")) {
                if (!stageZone.equals(str(candidate, "zone"))) continue;
                if (!workspace.isEmpty() && !strings(candidate, "workspace_ids").contains(workspace)) continue;
                verifiers.add(str(candidate, "seat_id"));
            }
            verifiers = sortSeatIdList(stageZone, workspace, verifiers);
            StageMilestoneEditor.renderMilestoneCards(inlineRows, owner.draftMilestones, detectedWorkflows,
                    verifiers, obj(payload, "seat_names"), () -> rebuildRows[0].run(), refreshSummary);
        };
        if (workspaceInput != null) workspaceInput.addEventListener("change", e -> rebuildRows[0].run());

        SubscriptionBag projBag = SubscriptionBag.forCurrentPage();
        BehaviorSubject<Integer> projFormTick$ = BehaviorSubject.behavior(0);
        projBag.add(projFormTick$.skip(1).subscribe(ignore -> refreshSummary.run()));

        // Changing repo filters compatible upstream stages and (on create) re-runs auto-recommendations cleanly!
        projBag.add(Observable.fromEvent(repoInput, "change").subscribe(evt -> {
            syncUpstreamsForRepo.run();
            if (!isUpdate) {
                String r = fieldValue(repoInput).trim();
                if (r.isEmpty() || r.equals(owner.draftRepoId)) return;
                owner.draftRepoId = r;
                owner.onRerender.run();
            }
        }));
        projBag.add(Observable.fromEvent(repoInput, "input").subscribe(evt -> syncUpstreamsForRepo.run()));

        HTMLElement[] watched = new HTMLElement[] { branchInput, envSelect, stratSelect, ciInput, gitOpsInput, canaryInput, plannerInput, msFileInput };
        for (int wi = 0; wi < watched.length; wi++) {
            final int slot = wi;
            final HTMLElement el = watched[wi];
            if (el == null) continue;
            projBag.add(Observable.merge(Observable.fromEvent(el, "change"), Observable.fromEvent(el, "input")).subscribe(evt -> {
                curState[slot] = fieldValue(el).trim();
                Integer prev = projFormTick$.getValue();
                projFormTick$.next((prev == null ? 0 : prev) + 1);
            }));
        }

        StageMilestoneEditor.bindGuideFill(inlineRows, owner, msSourceSelect, syncSourceVisibility, () -> rebuildRows[0].run());

        HTMLElement addMsRow = add(inlineWrap, "div", "");
        addMsRow.className = "proj-ms-add";
        actionWithIcon(addMsRow, Labels.t("releases.proj.msAdd", "마일스톤 추가"), () -> {

            owner.draftMilestones.add(new MilestoneDraft("ms-" + (owner.draftMilestones.size() + 1), "", "manual", "", ""));
            rebuildRows[0].run();
        }, false, Icons.PLUS, false);

        syncSourceVisibility.run();
        rebuildRows[0].run();

        form.appendChild(adv);

        HTMLElement formErr = add(form, "p", "");
        formErr.className = "proj-form-error";
        formErr.setAttribute("role", "alert");
        formErr.setAttribute("hidden", "");

        HTMLElement actions = add(form, "div", "");
        actions.className = "form-actions";
        actionWithIcon(actions, isUpdate
                ? Labels.t("releases.proj.saveUpdate", "변경사항 저장")
                : Labels.t("releases.proj.saveCreate", "배포 대상 추가"), () -> {
            String pid = fieldValue(idInput).trim();
            String pname = fieldValue(nameInput).trim();
            String repo = fieldValue(repoInput).trim();
            if (pid.isEmpty()) {
                showFormError(formErr, Labels.t("releases.proj.errId", "배포 대상 ID를 입력하세요."));
                idInput.focus();
                return;
            }
            if (repo.isEmpty()) {
                showFormError(formErr, Labels.t("releases.proj.errRepo", "릴리즈 저장소(repo_id)를 선택하거나 입력하세요."));
                repoInput.focus();
                return;
            }
            formErr.setAttribute("hidden", "");

            String descVal = fieldValue(descInput).trim();
            if (descVal.isEmpty()) {
                showFormError(formErr, Labels.t("releases.proj.descRequiredErr", "배포 대상 설명을 입력해 주세요. 에이전트가 환경에 맞는 테스트 계획을 제안할 때 사용합니다."));
                descInput.focus();
                return;
            }
            JSONObject body = new JSONObject();
            body.put("project_id", new JSONString(pid));
            body.put("zone", new JSONString(stageZone));
            body.put("name", new JSONString(pname.isEmpty() ? pid : pname));
            body.put("description", new JSONString(descVal));
            body.put("repo_id", new JSONString(repo));
            body.put("workspace_id", new JSONString(workspaceInput == null ? initialWorkspace : fieldValue(workspaceInput).trim()));
            for (Map.Entry<String, HTMLElement> field : backFields.entrySet()) {
                body.put(field.getKey(), new JSONString(fieldValue(field.getValue()).trim()));
            }
            String bmMode = fieldValue(modeSelect);
            if ("disabled".equals(bmMode)) {
                body.put("back_merge_verification", null);
            } else if ("nerv_ci".equals(fieldValue(verificationSelect))) {
                if ("case".equals(bmMode)) body.put("back_merge_workflow", null);
                for (String key : new String[]{"back_merge_ci", "back_merge_check"}) {
                    if (fieldValue(backFields.get(key)).trim().isEmpty()) {
                        showFormError(formErr, ReleaseBackmergePanel.missingVerificationSettings());
                        backFields.get(key).focus();
                        return;
                    }
                }
            }
            body.put("default_branch", new JSONString(selectedUpstreams.isEmpty() ? fieldValue(branchInput).trim() : ""));
            body.put("default_environment", new JSONString(fieldValue(envSelect).trim()));
            body.put("default_strategy", new JSONString(stratSelect == null ? initStrat : fieldValue(stratSelect).trim()));
            body.put("ci_connector", new JSONString(fieldValue(ciInput).trim()));
            body.put("deployment_mode", new JSONString(modeInput == null ? "record" : fieldValue(modeInput)));
            body.put("gitops_connector", new JSONString(gitOpsInput == null ? "" : fieldValue(gitOpsInput).trim()));
            body.put("gitops_app", new JSONString(gitOpsAppInput == null ? "" : fieldValue(gitOpsAppInput).trim()));
            body.put("canary_connector", new JSONString(canaryInput == null ? "" : fieldValue(canaryInput).trim()));
            int cw = 15;
            if (canaryWinInput != null) {
                try { cw = Integer.parseInt(fieldValue(canaryWinInput).trim()); } catch (Exception ignored) {}
                if (cw > 0) body.put("canary_window", new JSONString(cw + "m"));
            }
            body.put("default_planner_seat", new JSONString(fieldValue(plannerInput).trim()));
            if (!selectedUpstreams.isEmpty()) {
                JSONArray upArr = new JSONArray();
                int upIdx = 0;
                for (String u : selectedUpstreams) {
                    String uRepo = targetRepoById.getOrDefault(u, "");
                    if (!u.isEmpty() && !u.equals(pid) && (uRepo.isEmpty() || repo.isEmpty() || repo.equals(uRepo))) {
                        upArr.set(upIdx++, new JSONString(u));
                    }
                }
                if (upIdx > 0) body.put("upstream_targets", upArr);
            }
            body.put("milestone_source", new JSONString("inline".equals(owner.draftMilestoneSource) ? "project_config" : owner.draftMilestoneSource));
            if (owner.draftMilestoneSource.startsWith("repo_file")) {
                body.put("repo_milestone_file", new JSONString(fieldValue(msFileInput).trim()));
            }
            {
                JSONArray msArr = new JSONArray();
                int idx = 0;
                for (MilestoneDraft m : owner.draftMilestones) {
                    if (m.id.trim().isEmpty() && m.title.trim().isEmpty()) continue;
                    JSONObject mo = new JSONObject();
                    String mid = m.id.trim().isEmpty() ? ("ms-" + (idx + 1)) : m.id.trim();
                    mo.put("milestone_id", new JSONString(mid));
                    mo.put("title", new JSONString(m.title.trim().isEmpty() ? mid : m.title.trim()));
                    mo.put("mode", new JSONString(m.mode.trim().isEmpty() ? "manual" : m.mode.trim()));
                    if (MilestoneMode.AGENT_AUTO.matches(m.mode) && !m.ownerSeat.isEmpty()) {
                        mo.put("owner_seat", new JSONString(m.ownerSeat));
                    }
                    if (!m.testKind.trim().isEmpty()) {
                        mo.put("test_kind", new JSONString(m.testKind.trim()));
                    } else if (MilestoneMode.AGENT_AUTO.matches(m.mode) && "out-of-band-deploy".equals(mid)) {
                        mo.put("test_kind", new JSONString("pages"));
                    }
                    if (!m.workflow.trim().isEmpty()) {
                        mo.put("workflow", new JSONString(m.workflow.trim()));
                        mo.put("environment", new JSONString(m.environment));
                        mo.put("trigger", new JSONString(m.trigger.isEmpty() ? "observe" : m.trigger));
                    }
                    if (MilestoneMode.SCRIPT.matches(m.mode) && !m.script.trim().isEmpty()) {
                        mo.put("script", new JSONString(m.script.trim()));
                        if (!m.scriptArgsCsv.trim().isEmpty()) {
                            JSONArray sa = new JSONArray();
                            int si = 0;
                            for (String part : m.scriptArgsCsv.split(",")) {
                                if (!part.trim().isEmpty()) sa.set(si++, new JSONString(part.trim()));
                            }
                            if (si > 0) mo.put("script_args", sa);
                        }
                        if (m.detached) mo.put("detached", JSONBoolean.getInstance(true));
                    }
                    if (MilestoneMode.CI_AUTO.matches(m.mode)) {
                        if (!m.report.isEmpty()) mo.put("report", new JSONString(m.report));
                        if (!m.publishArtifact.isEmpty()) mo.put("publish_artifact", new JSONString(m.publishArtifact));
                        JSONArray required = new JSONArray();
                        for (JSONObject rule : m.required) required.set(required.size(), rule);
                        if (required.size() > 0) mo.put("required", required);
                    }
                    JSONObject platMap = parsePlatformsCsv(m.platformsCsv);
                    if (platMap != null) {
                        mo.put("platforms", platMap);
                    }
                    JSONObject wfInputsMap = parsePlatformsCsv(m.workflowInputsCsv);
                    if (wfInputsMap != null) {
                        mo.put("workflow_inputs", wfInputsMap);
                    }
                    if (!m.labels.isEmpty()) {
                        JSONArray la = new JSONArray();
                        int li = 0;
                        for (String l : m.labels) {
                            if (!l.trim().isEmpty()) la.set(li++, new JSONString(l.trim()));
                        }
                        if (li > 0) mo.put("labels", la);
                    }
                    if (!m.checklist.isEmpty()) {
                        JSONArray chkArr = new JSONArray();
                        int ci = 0;
                        for (String line : m.checklist) {
                            String trimmed = line == null ? "" : line.trim();
                            if (!trimmed.isEmpty()) chkArr.set(ci++, new JSONString(trimmed));
                        }
                        if (ci > 0) mo.put("checklist", chkArr);
                    }
                    if (!m.attachments.isEmpty()) {
                        JSONArray aa = new JSONArray();
                        int ai = 0;
                        for (String[] a : m.attachments) {
                            if (a.length < 2 || a[1].trim().isEmpty()) continue;
                            JSONObject ao = new JSONObject();
                            ao.put("title", new JSONString(a[0].trim().isEmpty() ? a[1].trim() : a[0].trim()));
                            ao.put("url", new JSONString(a[1].trim()));
                            aa.set(ai++, ao);
                        }
                        if (ai > 0) mo.put("attachments", aa);
                    }
                    msArr.set(idx++, mo);
                }
                body.put("milestones", msArr);
            }


            Releases.currentGateway.saveProject(body.toString(), isUpdate, pid, raw -> {
                JSONObject res = parse(raw);
                String err = str(res, "__nerv_error");
                if (!err.isEmpty()) {
                    showFormError(formErr, err);
                    return;
                }
                owner.validationReports.remove(pid);
                owner.closeForm();
            });
        }, true, Icons.CIRCLE_CHECK_SOLID, false).id = "proj-submit-btn";

        action(actions, Labels.t("releases.proj.cancel", "취소"), owner::closeForm, false).id = "proj-cancel-btn";
    }

    private static Set<String> collectDescendantStages(String stageId, List<JSONObject> allProjects) {
        Set<String> descendants = new LinkedHashSet<>();
        if (stageId == null || stageId.isEmpty()) return descendants;
        Map<String, List<String>> downstreams = new LinkedHashMap<>();
        for (JSONObject p : allProjects) {
            String pid = str(p, "project_id").trim();
            if (pid.isEmpty()) continue;
            for (String up : strings(p, "upstream_targets")) {
                if (!up.isEmpty()) {
                    downstreams.computeIfAbsent(up, k -> new ArrayList<>()).add(pid);
                }
            }
        }
        ArrayDeque<String> queue = new ArrayDeque<>();
        queue.add(stageId);
        while (!queue.isEmpty()) {
            String cur = queue.poll();
            List<String> children = downstreams.get(cur);
            if (children == null) continue;
            for (String ch : children) {
                if (descendants.add(ch)) {
                    queue.add(ch);
                }
            }
        }
        return descendants;
    }


    private static void recPill(HTMLElement parent, String label, String value, boolean active) {
        HTMLElement pill = add(parent, "span", "");
        pill.className = "proj-rec-pill" + (active ? "" : " is-muted");
        add(pill, "span", label + ": ").className = "proj-rec-pill-k";
        add(pill, "strong", value);
    }

    static void miniChip(HTMLElement parent, String label, Runnable onClick) {
        HTMLElement btn = add(parent, "button", label);
        btn.setAttribute("type", "button");
        btn.className = "proj-mini-chip";
        btn.addEventListener("click", evt -> onClick.run());
    }

    private static void showFormError(HTMLElement el, String msg) {
        el.textContent = msg;
        el.removeAttribute("hidden");
    }


    private static HTMLElement policySelect(HTMLElement parent, String id, String label, String value, String[][] choices) {
        HTMLElement select = add(parent, "md-outlined-select", "");
        select.id = id;
        select.setAttribute("label", label);
        select.setAttribute("placeholder", Labels.t("releases.bm.unset", "선택 필요"));
        for (String[] choice : choices) {
            HTMLElement opt = add(select, "md-select-option", "");
            opt.setAttribute("value", choice[0]);
            if (choice[0].equals(value)) opt.setAttribute("selected", "");
            add(opt, "div", choice[1]).setAttribute("slot", "headline");
        }
        setFieldValue(select, value);
        return select;
    }

    static HTMLElement textField(HTMLElement parent, String id, String label, String placeholder, String value) {
        HTMLElement tf = (HTMLElement) DomGlobal.document.createElement("md-outlined-text-field");
        if (id != null && !id.isEmpty()) tf.id = id;
        tf.setAttribute("label", label);
        tf.setAttribute("aria-label", label);
        tf.setAttribute("placeholder", placeholder == null ? "" : placeholder);
        parent.appendChild(tf);
        if (value != null && !value.isEmpty()) setFieldValue(tf, value);
        return tf;
    }

    static HTMLElement selectField(HTMLElement parent, String id, String label, String currentValue, List<String> options, boolean allowEmpty) {
        return selectField(parent, id, label, currentValue, options, allowEmpty, null);
    }

    static HTMLElement selectField(HTMLElement parent, String id, String label, String currentValue, List<String> options, boolean allowEmpty, JSONObject seatNames) {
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
            String name = str(seatNames, optVal).trim();
            add(opt, "div", name.isEmpty() ? optionDisplayLabel(optVal) : name).setAttribute("slot", "headline");
        }
        if (currentValue != null) setFieldValue(sel, currentValue);
        return sel;
    }

    static void renderTestRule(HTMLElement parent, MilestoneDraft milestone, JSONObject rule) {
        HTMLElement row = add(parent, "div", "");
        row.className = "proj-form-grid";
        HTMLElement test = textField(row, "", Labels.t("releases.testID", "테스트 ID"), "", str(rule, "test_id"));
        test.addEventListener("input", e -> rule.put("test_id", new JSONString(fieldValue(test).trim())));
        List<String> names = new ArrayList<>();
        for (JSONValue value : values(rule, "platforms")) {
            if (value.isString() != null) names.add(value.isString().stringValue());
        }
        HTMLElement platforms = textField(row, "", Labels.t("releases.requiredPlatforms", "필수 플랫폼 (쉼표로 구분)"), "", String.join(", ", names));
        platforms.addEventListener("input", e -> {
            JSONArray selected = new JSONArray();
            for (String name : fieldValue(platforms).split(",")) {
                if (!name.trim().isEmpty()) selected.set(selected.size(), new JSONString(name.trim()));
            }
            rule.put("platforms", selected);
        });
        action(row, Labels.t("releases.proj.msRemove", "삭제"), () -> {
            milestone.required.remove(rule);
            row.remove();
        }, false);
    }

    private static String optionDisplayLabel(String v) {
        if ("repo_file_with_fallback".equals(v)) return Labels.t("releases.fileFallback", "저장소 파일 우선, 없으면 콘솔 설정 사용");
        if ("inline".equals(v)) return Labels.t("releases.proj.srcInline", "콘솔 직접 관리 (inline)");
        if ("repo_file".equals(v)) return Labels.t("releases.proj.srcRepoFile", "저장소 파일 참조 (repo_file)");
        if (MilestoneMode.CI_AUTO.matches(v)) return Labels.t("releases.proj.modeAuto", "CI 자동 판정");
        if (MilestoneMode.SCRIPT.matches(v)) return Labels.t("releases.proj.modeScript", "로컬 스크립트 실행");
        if (MilestoneMode.AGENT_AUTO.matches(v)) return Labels.t("releases.proj.modeAgentAuto", "에이전트 자동 검증");
        if (MilestoneMode.MANUAL.matches(v)) return Labels.t("releases.proj.modeManual", "수동 확인");
        if ("sync".equals(v)) return Labels.t("releases.proj.scriptSync", "동기 실행 (종료 코드 판정)");
        if ("detached".equals(v)) return Labels.t("releases.proj.scriptDetached", "독립 실행 (detached · 재시작 허용)");
        if ("rolling".equals(v)) return "Rolling";
        if ("canary".equals(v)) return "Canary";
        if ("blue_green".equals(v)) return "Blue / Green";
        return v;
    }


    private static List<String> sortSeatIdList(String zone, String workspace, List<String> seatIds) {
        if (seatIds == null || seatIds.size() <= 1 || Releases.currentGateway == null) return seatIds;
        JSONArray arr = new JSONArray();
        for (int i = 0; i < seatIds.size(); i++) {
            arr.set(i, new JSONString(seatIds.get(i)));
        }
        String sortedJson = Releases.currentGateway.sortCompanionIds(
                zone != null && !zone.isEmpty() ? zone : "secure",
                workspace != null ? workspace : "",
                arr.toString());
        if (sortedJson == null || sortedJson.isEmpty()) return seatIds;
        try {
            JSONValue parsed = JSONParser.parseStrict(sortedJson);
            JSONArray sortedArr = parsed == null ? null : parsed.isArray();
            if (sortedArr == null || sortedArr.size() != seatIds.size()) return seatIds;
            List<String> out = new ArrayList<>();
            for (int i = 0; i < sortedArr.size(); i++) {
                JSONValue v = sortedArr.get(i);
                if (v != null && v.isString() != null) out.add(v.isString().stringValue());
            }
            return out.size() == seatIds.size() ? out : seatIds;
        } catch (Exception ignored) {
            return seatIds;
        }
    }

    private static String slugify(String raw) {
        if (raw == null) return "";
        return raw.trim().toLowerCase().replaceAll("[^a-z0-9._-]+", "-").replaceAll("^-+|-+$", "");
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
