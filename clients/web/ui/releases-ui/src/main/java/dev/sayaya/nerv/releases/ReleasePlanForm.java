package dev.sayaya.nerv.releases;

import dev.sayaya.nerv.components.Icons;
import dev.sayaya.nerv.components.Labels;
import dev.sayaya.nerv.components.RxBindings;
import dev.sayaya.nerv.components.SubscriptionBag;
import dev.sayaya.rx.subject.BehaviorSubject;

import com.google.gwt.core.client.EntryPoint;
import com.google.gwt.http.client.URL;
import com.google.gwt.json.client.JSONObject;
import com.google.gwt.json.client.JSONArray;
import com.google.gwt.json.client.JSONValue;
import com.google.gwt.storage.client.Storage;
import dev.sayaya.nerv.bridge.CaseState;
import dev.sayaya.nerv.bridge.EnvironmentKind;
import dev.sayaya.nerv.bridge.Host;
import dev.sayaya.nerv.bridge.MilestoneMode;
import dev.sayaya.nerv.bridge.ReleaseState;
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


final class ReleasePlanForm {
    final Releases host;

    ReleasePlanForm(Releases host) {
        this.host = host;
    }

    static final class CustomGateDraft {
        String stageId = "";
        String title = "";
        String owner = "";
        String labelsCsv = "";
        String dueDate = "";
        String checklistText = "";
    }

    static String bumpSemVer(String raw, int part) {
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

    static String defaultReleaseBranchFor(String version) {
        String v = version == null ? "" : version.trim().replaceAll("\\s+", "-");
        return v.isEmpty() ? "" : ("release/" + v);
    }


    void renderPlanReleasePanel(JSONObject payload, List<JSONObject> cases, List<JSONObject> issues, List<JSONObject> projects) {
        JSONObject editingRel = null;
        if (!host.editingReleaseId.isEmpty()) {
            for (JSONObject row : host.objects(payload, "releases")) {
                JSONObject r = obj(row, "release");
                if (r == null) continue;
                String st = str(r, "state");
                if (host.editingReleaseId.equals(str(r, "release_id"))
                        && !ReleaseState.fromWire(st).isFinalized()) {
                    editingRel = r;
                    break;
                }
            }
            if (editingRel == null) {
                host.editingReleaseId = "";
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
            JSONObject verifyTarget = obj(c, "verification_target");
            boolean isVerificationCase = verifyTarget != null && !str(verifyTarget, "release_id").trim().isEmpty();
            if (isVerificationCase) continue;
            JSONObject remoteHandoff = obj(c, "remote_handoff");
            boolean isRemoteHandoffCase = remoteHandoff != null && !str(remoteHandoff, "handoff_id").trim().isEmpty();
            if (isRemoteHandoffCase) continue;
            if (editingIncludedCases.contains(cid) || (!bool(c, "released") && !bool(c, "archived"))) {
                selectableCases.add(c);
            }
        }

        // Resolve selected project (if any) when creating a new release.
        JSONObject selectedProj = null;
        if (isEditing) host.selectedProjectId = str(editingRel, "project_id");
        if (!host.selectedProjectId.isEmpty()) {
            for (JSONObject p : projects) {
                if (host.selectedProjectId.equals(str(p, "project_id").trim())) {
                    selectedProj = p;
                    break;
                }
            }
            if (selectedProj == null) host.selectedProjectId = "";
        }

        // Resolve active project repo from selected project, selected cases, editing release, or fallback to first available repo.
        String activeRepo;
        if (selectedProj != null) {
            // When a deployment stage is selected, target_repo_id MUST strictly follow the stage's repo_id
            // (never fall back to host.selectedRepo / case repo / repoHeads which can mismatch the stage).
            activeRepo = str(selectedProj, "repo_id").trim();
            host.selectedRepo = activeRepo;
        } else {
            activeRepo = host.selectedRepo;
            if (activeRepo.isEmpty() && isEditing) {
                activeRepo = str(editingRel, "target_repo_id").trim();
            }
            if (activeRepo.isEmpty() && !selectableCases.isEmpty()) {
                activeRepo = str(selectableCases.get(0), "repo_id").trim();
            }
            if (activeRepo.isEmpty() && repoHeads != null && !repoHeads.keySet().isEmpty()) {
                activeRepo = repoHeads.keySet().iterator().next();
            }
        }
        JSONObject repoDef = (repoHeads != null && !activeRepo.isEmpty()) ? obj(repoHeads, activeRepo) : null;
        JSONObject targetDefaults = selectedProj == null ? null : obj(obj(payload,"release_targets"), host.selectedProjectId);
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
            for (JSONObject ms : host.objects(selectedProj, "milestones")) {
                if (!MilestoneMode.CI_AUTO.matches(str(ms, "mode"))) continue;
                String wf = str(ms, "workflow").trim();
                if (!wf.isEmpty()) projWfs.add(wf);
            }
            repoWorkflows.addAll(projWfs);
        }
        String projRollbackRef = str(targetDefaults, "rollback_ref").trim();
        if (projRollbackRef.isEmpty()) {
            String bestAt = "";
            String bestRef = "";
            for (JSONObject row : host.objects(payload, "releases")) {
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
        List<String> initialCases = new ArrayList<>(host.selectedCases);
        if (!isEditing && initialCases.isEmpty() && !selectableCases.isEmpty()) {
            initialCases.add(str(selectableCases.get(0), "case_id"));
        }
        String initialCasesCsv = String.join(", ", initialCases);

        List<String> linkedIssues = new ArrayList<>();
        Set<String> initialCaseSet = new LinkedHashSet<>(initialCases);
        for (JSONObject iss : issues) {
            if (!ReleasePipelineGraph.isVisibleGraphIssue(iss)) continue;
            String iid = str(iss, "issue_id").trim();
            String ac = str(iss, "active_case_id").trim();
            if (!iid.isEmpty() && !ac.isEmpty() && initialCaseSet.contains(ac) && !linkedIssues.contains(iid)) {
                linkedIssues.add(iid);
            }
        }
        String initialIssuesCsv = isEditing && !editingIncludedIssues.isEmpty()
                ? String.join(", ", editingIncludedIssues)
                : String.join(", ", linkedIssues);
        if (!isEditing && initialIssuesCsv.isEmpty() && host.selectedCases.isEmpty() && !issues.isEmpty() && ReleasePipelineGraph.isVisibleGraphIssue(issues.get(0))) {
            initialIssuesCsv = str(issues.get(0), "issue_id");
        }

        // Draft title from selected cases if the user selected cases from the graph or picker.
        String draftTitle = "";
        if (!isEditing && !host.selectedCases.isEmpty()) {
            String firstGoal = "";
            for (String cid : host.selectedCases) {
                JSONObject c = caseById.get(cid);
                if (c != null && !str(c, "goal").trim().isEmpty()) {
                    firstGoal = str(c, "goal").trim();
                    break;
                }
            }
            if (!firstGoal.isEmpty()) {
                if (firstGoal.length() > 42) firstGoal = firstGoal.substring(0, 42) + "...";
                draftTitle = host.selectedCases.size() == 1
                        ? firstGoal
                        : Labels.t("releases.plan.titleMultiCase", "{0} 외 {1}건", firstGoal, host.selectedCases.size() - 1);
            }
        }

        HTMLElement pageHead = add(root(), "div", "");
        pageHead.className = "proj-manager-head";
        actionWithIcon(pageHead, Labels.t("releases.backToBoard", "릴리즈 보드"), () -> {
            host.editingReleaseId = "";
            host.hydratedEditReleaseId = "";
            host.clearReleaseDraftInputs();
            host.planOpen = false;
            Host.go("/releases");
        }, false, Icons.ARROW_LEFT, false).id = "rel-back-btn";

        HTMLElement panel = (HTMLElement) DomGlobal.document.createElement("section");
        panel.className = "flow-panel form-panel new-release-panel" + (isEditing ? " is-editing" : "");

        HTMLElement sum = add(panel, "div", "");
        sum.className = "form-summary";
        Icons.inline(sum, isEditing ? Icons.COMPASS_DRAFTING : Icons.PLUS);
        add(sum, "span", isEditing
                ? Labels.t("releases.plan.editTitle", "릴리즈 계획 수정: {0}", host.editingReleaseId)
                : Labels.t("releases.s057", "새 릴리즈 계획 수립"));
        if (isEditing) {
            HTMLElement editBadge = add(sum, "span", Labels.t("releases.plan.editingBadge", "수정 중"));
            editBadge.className = "badge warn";
            editBadge.style.setProperty("margin-left", "8px");
        }
        if (!host.selectedCases.isEmpty()) {
            HTMLElement selBadge = add(sum, "span", activeRepo.isEmpty()
                    ? Labels.t("releases.plan.casesSelected", "{0}개 케이스 선택됨", host.selectedCases.size())
                    : Labels.t("releases.plan.casesSelectedRepo", "{0}개 케이스 선택됨 ({1})", host.selectedCases.size(), activeRepo));
            selBadge.className = "badge active";
            selBadge.style.setProperty("margin-left", "8px");
        }

        String stageLockedRepo = selectedProj == null ? "" : str(selectedProj, "repo_id").trim();
        if (isEditing) {
            HTMLElement notice = add(panel, "p",
                    Labels.t("releases.plan.editResetWarning", "계획을 수정해 저장하면 '계획 및 코드 프리즈' 단계로 되돌아가며 검증 관문과 배포 승인을 다시 받아야 합니다."));
            notice.className = "inquiry-caution";
        } else if (!projects.isEmpty()) {
            Map<String, JSONObject> enabledTargets = new LinkedHashMap<>();
            for (JSONObject p : projects) {
                if (p.containsKey("enabled") && !bool(p, "enabled")) continue;
                String pid = str(p, "project_id").trim();
                if (!pid.isEmpty()) enabledTargets.put(pid, p);
            }
            host.selectedTargetIds.retainAll(enabledTargets.keySet());
            if (host.selectedTargetIds.isEmpty()) {
                if (!host.selectedProjectId.isEmpty() && enabledTargets.containsKey(host.selectedProjectId)) {
                    host.addStageWithUpstreams(host.selectedProjectId, enabledTargets, host.selectedTargetIds);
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
                            host.addStageWithUpstreams(ent.getKey(), enabledTargets, host.selectedTargetIds);
                        }
                    }
                    if (!host.selectedTargetIds.isEmpty()) {
                        host.selectedProjectId = host.selectedTargetIds.iterator().next();
                    }
                }
            } else {
                // Ensure all upstream stages of currently selected stages are included
                List<String> snapshot = new ArrayList<>(host.selectedTargetIds);
                for (String pid : snapshot) {
                    host.addStageWithUpstreams(pid, enabledTargets, host.selectedTargetIds);
                }
            }
            if (!host.selectedTargetIds.isEmpty() && !host.selectedTargetIds.contains(host.selectedProjectId)) {
                host.selectedProjectId = host.selectedTargetIds.iterator().next();
            }
            selectedProj = enabledTargets.get(host.selectedProjectId);
            String lockedRepo = selectedProj == null ? "" : str(selectedProj, "repo_id").trim();
            stageLockedRepo = lockedRepo;
            // Sync activeRepo and host.selectedRepo strictly to the resolved deployment stage.
            if (selectedProj != null) {
                activeRepo = lockedRepo;
                host.selectedRepo = lockedRepo;
                if (!lockedRepo.isEmpty() && !host.selectedCases.isEmpty()) {
                    host.selectedCases.removeIf(cid -> {
                        JSONObject cObj = caseById.get(cid);
                        if (cObj == null) return false;
                        String cr = str(cObj, "repo_id").trim();
                        return !cr.isEmpty() && !lockedRepo.equals(cr);
                    });
                }
            }

            boolean anyPlanStrategy = false;
            for (JSONObject p : enabledTargets.values()) {
                if (host.stageSupportsStrategy(p)) { anyPlanStrategy = true; break; }
            }
            HTMLElement projBar = add(panel, "div", "");
            projBar.className = "rel-case-picker";
            HTMLElement projHead = add(projBar, "div", "");
            projHead.className = "rel-picker-head";
            String pickerTitle = anyPlanStrategy
                    ? Labels.t("releases.proj.selectMulti", "배포 스테이지 및 전략 그래프 (노드를 클릭해 포함 여부와 전략을 선택)")
                    : Labels.t("releases.proj.selectStages", "배포 스테이지 선택 (노드를 클릭해 이번 릴리즈에 포함할 스테이지를 선택)");
            add(projHead, "span", Labels.t("releases.plan.targetsSelected", "{0} ({1}개 선택)", pickerTitle, host.selectedTargetIds.size())).className = "rel-picker-label";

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
                int d = host.computeStageDepth(pid, enabledTargets, new LinkedHashSet<>());
                planDepth.put(pid, d);
                if (d > maxPlanDepth) maxPlanDepth = d;
                if (!host.planStageStrategies.containsKey(pid)) {
                    String defS = str(p, "default_strategy").trim();
                    host.planStageStrategies.put(pid, defS.isEmpty() ? "rolling" : defS);
                }
                List<String> validUps = new ArrayList<>();
                for (String up : host.strings(p, "upstream_targets")) {
                    if (enabledTargets.containsKey(up) && !up.equals(pid)) validUps.add(up);
                }
                if (!validUps.isEmpty()) {
                    for (String up : validUps) planEdges.add(new String[]{"p-st:" + up, "p-st:" + pid, host.selectedTargetIds.contains(pid) ? "active" : "neutral"});
                } else if (!prepo.isEmpty()) {
                    planEdges.add(new String[]{"p-wh:" + prepo, "p-st:" + pid, host.selectedTargetIds.contains(pid) ? "active" : "neutral"});
                }
            }

            HTMLElement pGraphWrap = add(projBar, "div", "");
            pGraphWrap.className = "rel-pipe-wrap is-plan-preview";
            HTMLElement pCanvas = add(pGraphWrap, "div", "");
            pCanvas.className = "rel-pipe-canvas";
            HTMLElement pCols = add(pCanvas, "div", "");
            pCols.className = "rel-pipe-columns";

            JSONObject pRepoHeads = obj(payload, "repo_heads");
            if (!planRepos.isEmpty()) {
                HTMLElement whCol = add(pCols, "div", "");
                whCol.className = "rel-pipe-col rel-pipe-plan-col";
                add(whCol, "div", Labels.t("releases.graph.sourceCol", "소스 저장소")).className = "rel-pipe-col-head";
                for (String repo : planRepos) {
                    JSONObject rdef = pRepoHeads == null ? null : obj(pRepoHeads, repo);
                    String br = rdef == null || str(rdef, "default_branch").isEmpty() ? "main" : str(rdef, "default_branch");
                    String sha = rdef == null ? "" : str(rdef, "short_sha");
                    HTMLElement whNode = add(whCol, "div", "");
                    whNode.className = "rel-pipe-node rel-pipe-source";
                    whNode.setAttribute("data-node-id", "p-wh:" + repo);
                    HTMLElement top = add(whNode, "div", "");
                    top.className = "rel-pipe-node-top";
                    Icons.inline(top, Icons.CODE_BRANCH);
                    add(top, "strong", repo).className = "rel-pipe-node-title";
                    add(top, "span", br).className = "badge neutral";
                    if (!sha.isEmpty()) {
                        HTMLElement fl = add(whNode, "div", "");
                        fl.className = "rel-pipe-cand-line";
                        add(fl, "span", "HEAD").className = "rel-pipe-cand-k";
                        add(fl, "code", sha).className = "rel-pipe-sha";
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
                stCol.className = "rel-pipe-col rel-pipe-plan-col";
                add(stCol, "div", maxPlanDepth == 1 ? Labels.t("releases.graph.targetCol", "배포 스테이지") : Labels.t("releases.graph.stageStepCol", "{0}단계 스테이지", depth)).className = "rel-pipe-col-head";
                for (Map.Entry<String, Integer> ent : planDepth.entrySet()) {
                    if (ent.getValue() != depth) continue;
                    String pid = ent.getKey();
                    JSONObject p = enabledTargets.get(pid);
                    String pname = str(p, "name").trim();
                    String prepo = str(p, "repo_id").trim();
                    String penv = str(p, "default_environment").trim();
                    List<String> ups = host.strings(p, "upstream_targets");
                    boolean isSel = host.selectedTargetIds.contains(pid);
                    boolean repoMismatch = !lockedRepo.isEmpty() && !prepo.isEmpty() && !lockedRepo.equals(prepo);

                    HTMLElement node = add(stCol, "div", "");
                    node.className = "rel-pipe-node rel-pipe-stage rel-pipe-plan-node"
                            + (isSel ? " is-selected tone-active" : " tone-neutral")
                            + (repoMismatch ? " is-disabled" : "");
                    node.setAttribute("data-node-id", "p-st:" + pid);
                    if (!repoMismatch) {
                        node.addEventListener("click", evt -> {
                            host.planOpen = true;
                            if (host.selectedTargetIds.contains(pid)) {
                                Set<String> toRemove = new LinkedHashSet<>();
                                host.collectStageWithDownstreams(pid, enabledTargets, toRemove);
                                if (host.selectedTargetIds.size() > toRemove.size()) {
                                    host.selectedTargetIds.removeAll(toRemove);
                                    if (!host.selectedTargetIds.contains(host.selectedProjectId)) {
                                        host.selectedProjectId = host.selectedTargetIds.iterator().next();
                                    }
                                }
                            } else {
                                host.addStageWithUpstreams(pid, enabledTargets, host.selectedTargetIds);
                                if (host.selectedProjectId.isEmpty()) host.selectedProjectId = pid;
                            }
                            JSONObject nextProj = enabledTargets.get(host.selectedProjectId);
                            String nextRepo = nextProj == null ? "" : str(nextProj, "repo_id").trim();
                            host.selectedRepo = nextRepo;
                            if (!nextRepo.isEmpty() && !host.selectedCases.isEmpty()) {
                                host.selectedCases.removeIf(cid -> {
                                    JSONObject cObj = caseById.get(cid);
                                    if (cObj == null) return false;
                                    String cr = str(cObj, "repo_id").trim();
                                    return !cr.isEmpty() && !nextRepo.equals(cr);
                                });
                            }
                            if (!host.lastSource.isEmpty()) host.render(host.lastSource, host.lastDetail);
                        });
                    } else {
                        node.setAttribute("title", Labels.t("releases.plan.sameRepoTargetOnly", "같은 저장소({0})의 배포 대상만 하나의 릴리즈에 묶을 수 있습니다", lockedRepo));
                    }

                    HTMLElement top = add(node, "div", "");
                    top.className = "rel-pipe-node-top";
                    add(top, "span", isSel ? "✓" : "○").className = "rel-case-chip-check";
                    add(top, "strong", pname.isEmpty() ? pid : pname).className = "rel-pipe-node-title";
                    if (!penv.isEmpty()) {
                        boolean isProdEnv = EnvironmentKind.PRODUCTION.matches(penv);
                        boolean isPostEnv = EnvironmentKind.POST_RELEASE.matches(penv);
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

                    if (isSel && host.stageSupportsStrategy(p)) {
                        String curStrat = host.planStageStrategies.getOrDefault(pid, "rolling");
                        HTMLElement sRow = add(node, "div", "");
                        sRow.className = "rel-pipe-strat-pills";
                        for (String[] sp : stratPills) {
                            HTMLElement pill = add(sRow, "button", sp[1]);
                            pill.setAttribute("type", "button");
                            pill.className = "rel-pipe-strat-pill" + (sp[0].equals(curStrat) ? " is-active" : "");
                            pill.addEventListener("click", evt -> {
                                evt.stopPropagation();
                                host.planStageStrategies.put(pid, sp[0]);
                                host.planOpen = true;
                                if (!host.lastSource.isEmpty()) host.render(host.lastSource, host.lastDetail);
                            });
                        }
                    } else if (isSel) {
                        add(node, "span", Labels.t("releases.plan.stageIncluded", "이번 릴리즈에 포함됨")).className = "rel-pipe-node-sub";
                    } else {
                        add(node, "span", Labels.t("releases.plan.stageClickInclude", "클릭하여 이 릴리즈에 포함")).className = "rel-pipe-node-sub";
                    }
                }
            }
            final String hlPlanNode = host.selectedProjectId.isEmpty() ? "" : ("p-st:" + host.selectedProjectId);
            DomGlobal.requestAnimationFrame(ts -> host.pipelineGraph.drawPipelineEdges(pCanvas, planEdges, hlPlanNode));
        }

        // Interactive visual case picker grouped/locked by project (repo_id).
        if (!selectableCases.isEmpty()) {
            HTMLElement pickerWrap = add(panel, "div", "");
            pickerWrap.className = "rel-case-picker";
            HTMLElement pickerHead = add(pickerWrap, "div", "");
            pickerHead.className = "rel-case-picker-head";
            add(pickerHead, "span", Labels.t("releases.s101", "포함할 케이스 선택 (같은 저장소만 묶을 수 있습니다)")).className = "rel-picker-label";

            // Quick "select all unreleased in repo" buttons per distinct repo
            final String defaultRepoBucket = Labels.t("releases.plan.repoDefault", "(기본)");
            Map<String, List<String>> byRepo = new LinkedHashMap<>();
            for (JSONObject c : selectableCases) {
                String r = str(c, "repo_id").trim();
                String key = r.isEmpty() ? defaultRepoBucket : r;
                byRepo.computeIfAbsent(key, k -> new ArrayList<>()).add(str(c, "case_id"));
            }
            final String lockedStageRepoFinal = stageLockedRepo;
            final String effectiveRepoLock = !lockedStageRepoFinal.isEmpty() ? lockedStageRepoFinal : host.selectedRepo;
            HTMLElement quickBtns = add(pickerHead, "div", "");
            quickBtns.className = "rel-picker-actions";
            for (Map.Entry<String, List<String>> entry : byRepo.entrySet()) {
                final String repoKey = entry.getKey();
                final List<String> repoCaseIds = entry.getValue();
                if (!lockedStageRepoFinal.isEmpty() && !defaultRepoBucket.equals(repoKey) && !lockedStageRepoFinal.equals(repoKey)) {
                    continue;
                }
                action(quickBtns, Labels.t("releases.plan.repoSelectAll", "{0} 전체 ({1})", repoKey, repoCaseIds.size()), () -> {
                    host.selectedCases.clear();
                    host.selectedCases.addAll(repoCaseIds);
                    if (!lockedStageRepoFinal.isEmpty()) {
                        host.selectedRepo = lockedStageRepoFinal;
                    } else {
                        host.recomputeSelectedRepo(caseById);
                    }
                    host.planOpen = true;
                    if (!host.lastSource.isEmpty()) host.render(host.lastSource, host.lastDetail);
                }, false);
            }
            if (!host.selectedCases.isEmpty()) {
                action(quickBtns, Labels.t("releases.s102", "선택 해제"), () -> {
                    host.selectedCases.clear();
                    host.selectedRepo = lockedStageRepoFinal;
                    host.planOpen = true;
                    if (!host.lastSource.isEmpty()) host.render(host.lastSource, host.lastDetail);
                }, false);
            }

            HTMLElement chipGrid = add(pickerWrap, "div", "");
            chipGrid.className = "rel-case-chips";
            for (JSONObject c : selectableCases) {
                String cid = str(c, "case_id");
                String cRepo = str(c, "repo_id").trim();
                String goal = str(c, "goal").trim();
                String state = str(c, "state");
                boolean isSel = host.selectedCases.contains(cid);
                boolean disabled = !effectiveRepoLock.isEmpty() && !cRepo.isEmpty() && !effectiveRepoLock.equals(cRepo);

                HTMLElement chip = add(chipGrid, "button", "");
                chip.setAttribute("type", "button");
                chip.setAttribute("data-case-id", cid);
                chip.className = "rel-case-chip" + (isSel ? " is-selected" : "") + (disabled ? " is-disabled" : "");
                if (disabled) {
                    chip.setAttribute("disabled", "disabled");
                    chip.setAttribute("title", !lockedStageRepoFinal.isEmpty()
                            ? Labels.t("releases.plan.stageRepoLockHint", "선택한 배포 스테이지 저장소({0})와 같은 저장소의 케이스만 포함할 수 있습니다", lockedStageRepoFinal)
                            : Labels.t("releases.plan.caseRepoLockHint", "선택한 케이스({0})와 같은 저장소만 함께 묶을 수 있습니다", effectiveRepoLock));
                }
                add(chip, "span", isSel ? "✓" : "○").className = "rel-case-chip-check";
                add(chip, "strong", cid);
                if (!cRepo.isEmpty()) {
                    HTMLElement rb = add(chip, "span", cRepo);
                    rb.className = "badge neutral";
                }
                if (CaseState.fromWire(state).isTerminal()) {
                    HTMLElement sb = add(chip, "span", Labels.t("releases.plan.caseDoneShort", "완료"));
                    sb.className = "badge done";
                }
                String shortGoal = goal.length() > 36 ? goal.substring(0, 36) + "..." : goal;
                add(chip, "span", shortGoal).className = "rel-case-chip-goal";
                chip.addEventListener("click", evt -> {
                    host.planOpen = true;
                    host.toggleCaseSelection(cid, caseById);
                });
            }
        }

        // Compact primary form grid (aligned ID + Version on row 1, quick SemVer bump chips, Title, Commit SHA).
        HTMLElement grid = add(panel, "div", "");
        grid.className = "form-grid rel-primary-grid";

        String curDraftId = host.draftRelId$.getValue() == null ? "" : host.draftRelId$.getValue().trim();
        String curDraftVer = host.draftRelVersion$.getValue() == null ? "" : host.draftRelVersion$.getValue().trim();
        String curDraftTitle = host.draftRelTitle$.getValue() == null ? "" : host.draftRelTitle$.getValue().trim();
        String curDraftSha = host.draftRelSha$.getValue() == null ? "" : host.draftRelSha$.getValue().trim();
        String curDraftDate = host.draftRelDate$.getValue() == null ? "" : host.draftRelDate$.getValue().trim();
        String curDraftRb = host.draftRelRollback$.getValue() == null ? "" : host.draftRelRollback$.getValue().trim();
        String curDraftBranch = host.draftRelBranch$.getValue() == null ? "" : host.draftRelBranch$.getValue().trim();

        String initId = isEditing ? host.editingReleaseId : (!curDraftId.isEmpty() ? curDraftId : nextRelId);
        String initVer = !curDraftVer.isEmpty() ? curDraftVer : (isEditing ? str(editingRel, "version").trim() : nextVer);
        String initTitle = !curDraftTitle.isEmpty() ? curDraftTitle : (isEditing ? str(editingRel, "title").trim() : draftTitle);
        String initBranch = host.draftRelBranchManual
                ? curDraftBranch
                : (!curDraftBranch.isEmpty() ? curDraftBranch
                    : (isEditing ? str(editingRel, "release_branch").trim() : defaultReleaseBranchFor(initVer)));
        String initBaseBranch = (isEditing && !str(editingRel, "base_branch").trim().isEmpty())
                ? str(editingRel, "base_branch").trim()
                : (targetDefaults != null && !str(targetDefaults, "branch").trim().isEmpty()
                    ? str(targetDefaults, "branch").trim() : "main");
        String initSha = !curDraftSha.isEmpty() ? curDraftSha : ((isEditing && editingDep != null && !str(editingDep, "candidate_sha").trim().isEmpty())
                ? str(editingDep, "candidate_sha").trim() : defaultHeadSha);
        String initDate = !curDraftDate.isEmpty() ? curDraftDate : ((isEditing && !str(editingRel, "release_date").trim().isEmpty())
                ? str(editingRel, "release_date").trim() : todayStr);
        String initCI = (isEditing && editingDep != null && !str(editingDep, "connector").trim().isEmpty())
                ? str(editingDep, "connector").trim() : defaultRepoConn;
        String initWf = isEditing && !editingWorkflows.isEmpty()
                ? String.join(", ", editingWorkflows)
                : (repoWorkflows.isEmpty() ? "" : String.join(", ", repoWorkflows));
        String initApp = (isEditing && editingDep != null)
                ? str(editingDep, "gitops_app").trim()
                : (selectedProj != null ? str(selectedProj, "gitops_app").trim() : "");
        String initRb = !curDraftRb.isEmpty() ? curDraftRb : ((isEditing && editingDep != null && !str(editingDep, "rollback_ref").trim().isEmpty())
                ? str(editingDep, "rollback_ref").trim()
                : (!projRollbackRef.isEmpty() ? projRollbackRef : "HEAD~1"));

        SubscriptionBag planBag = SubscriptionBag.forCurrentPage();
        host.draftRelId$.next(initId);
        host.draftRelVersion$.next(initVer);
        host.draftRelTitle$.next(initTitle);
        host.draftRelSha$.next(initSha);
        host.draftRelDate$.next(initDate);
        host.draftRelRollback$.next(initRb);
        host.draftRelBranch$.next(initBranch);

        final String[] selectedBaseBranch = new String[]{ initBaseBranch };
        if (!isEditing) {
            List<JSONObject> bmWarnings = host.objects(payload, "unmerged_backmerge_warnings");
            List<JSONObject> matchedWarnings = new ArrayList<>();
            for (JSONObject w : bmWarnings) {
                String wRepo = str(w, "repo_id").trim();
                if (wRepo.isEmpty() || activeRepo.isEmpty() || wRepo.equalsIgnoreCase(activeRepo)) {
                    matchedWarnings.add(w);
                }
            }
            if (!matchedWarnings.isEmpty()) {
                HTMLElement warnBox = add(grid, "div", "");
                warnBox.id = "new-rel-backmerge-warning";
                warnBox.className = "rel-backmerge-warning form-span-full";
                warnBox.setAttribute("role", "alert");
                warnBox.setAttribute("style", "padding:10px 12px;border:1px solid var(--md-sys-color-error, #ffb4ab);background:color-mix(in srgb, var(--md-sys-color-error, #ffb4ab) 10%, transparent);display:flex;flex-direction:column;gap:8px;");
                HTMLElement warnTitle = add(warnBox, "strong",
                        Labels.t("releases.plan.backmergeWarnTitle", "직전 릴리즈 미병합 경고"));
                warnTitle.setAttribute("style", "color:var(--md-sys-color-error, #ffb4ab);font-size:0.9rem;");
                HTMLElement baseStatus = add(warnBox, "span",
                        Labels.t("releases.plan.currentBaseBranch", "현재 분기 기준 브랜치: {0}", selectedBaseBranch[0]));
                baseStatus.id = "new-rel-base-branch-status";
                baseStatus.className = "hint";
                for (JSONObject w : matchedWarnings) {
                    String msg = str(w, "message").trim();
                    String suggestedBase = str(w, "suggested_base_branch").trim();
                    if (suggestedBase.isEmpty()) suggestedBase = str(w, "release_branch").trim();
                    String bmCaseId = str(w, "backmerge_case_id").trim();
                    if (!msg.isEmpty()) {
                        add(warnBox, "p", msg).setAttribute("style", "margin:0;font-size:0.84rem;line-height:1.45;");
                    }
                    HTMLElement warnActions = add(warnBox, "div", "");
                    warnActions.setAttribute("style", "display:flex;flex-wrap:wrap;gap:8px;align-items:center;");
                    if (!suggestedBase.isEmpty()) {
                        final String targetBase = suggestedBase;
                        action(warnActions,
                                Labels.t("releases.plan.useSuggestedBase", "{0} 기준 브랜치로 사용", targetBase),
                                () -> {
                                    selectedBaseBranch[0] = targetBase;
                                    baseStatus.textContent = Labels.t("releases.plan.appliedBaseBranch",
                                            "현재 분기 기준 브랜치: {0} (적용됨)", targetBase);
                                }, false);
                    }
                    if (!bmCaseId.isEmpty()) {
                        final String targetCase = bmCaseId;
                        action(warnActions,
                                Labels.t("releases.plan.openBackmergeCase", "Back-Merge 케이스 보기 ({0})", targetCase),
                                () -> Host.go("/cases/" + targetCase), false);
                    }
                }
            }
        }

        HTMLElement idInput = relTextField(grid, "new-rel-id", Labels.t("releases.s058", "릴리즈 ID"), initId.isEmpty() ? "REL-2026.12.15" : initId, Icons.ROCKET_SOLID);
        if (isEditing) idInput.setAttribute("disabled", "disabled");
        planBag.add(RxBindings.bindTextField(idInput, host.draftRelId$));

        HTMLElement verWrap = add(grid, "div", "");
        verWrap.className = "rel-version-group";
        HTMLElement verInput = relTextField(verWrap, "new-rel-version", Labels.t("releases.s059", "버전 (SemVer)"), initVer.isEmpty() ? "v0.1.0" : initVer, Icons.CODE_BRANCH);
        planBag.add(RxBindings.bindTextField(verInput, host.draftRelVersion$));

        HTMLElement bumpRow = add(verWrap, "div", "");
        bumpRow.className = "rel-bump-row";
        add(bumpRow, "span", Labels.t("releases.plan.quickBump", "빠른 올림")).className = "rel-bump-label";
        action(bumpRow, "+Patch", () -> host.draftRelVersion$.next(bumpSemVer(host.draftRelVersion$.getValue(), 2)), false);
        action(bumpRow, "+Minor", () -> host.draftRelVersion$.next(bumpSemVer(host.draftRelVersion$.getValue(), 1)), false);
        action(bumpRow, "+Major", () -> host.draftRelVersion$.next(bumpSemVer(host.draftRelVersion$.getValue(), 0)), false);

        HTMLElement titleInput = relTextField(grid, "new-rel-title", Labels.t("releases.s060", "릴리즈 제목"),
                Labels.t("releases.plan.titlePlaceholder", "정기 기능 출시 트레인"), Icons.COMPASS_DRAFTING);
        titleInput.classList.add("form-span-full");
        planBag.add(RxBindings.bindTextField(titleInput, host.draftRelTitle$));

        String branchPlaceholder = defaultReleaseBranchFor(initVer).isEmpty() ? "release/v0.1.0" : defaultReleaseBranchFor(initVer);
        HTMLElement branchInput = relTextField(grid, "new-rel-branch",
                Labels.t("releases.plan.releaseBranch", "릴리즈 전용 브랜치 (비우면 main 직접)"),
                branchPlaceholder, Icons.CODE_BRANCH);
        branchInput.classList.add("form-span-full");
        planBag.add(RxBindings.bindTextField(branchInput, host.draftRelBranch$));
        branchInput.addEventListener("input", evt -> host.draftRelBranchManual = true);
        planBag.add(host.draftRelVersion$.subscribe(v -> {
            if (!isEditing && !host.draftRelBranchManual) {
                host.draftRelBranch$.next(defaultReleaseBranchFor(v));
            }
        }));

        HTMLElement shaWrap = add(grid, "div", "");
        shaWrap.className = "rel-sha-group form-span-full";
        HTMLElement shaInput = relTextField(shaWrap, "new-rel-sha", Labels.t("releases.s062", "배포 후보 커밋 SHA (자동: HEAD)"), initSha.isEmpty() ? "a1b2c3d4e5f60718293a4b5c6d7e8f9012345678" : initSha, Icons.SHIELD_CHECK);
        planBag.add(RxBindings.bindTextField(shaInput, host.draftRelSha$));
        if (repoDef != null) {
            List<JSONObject> commits = host.objects(repoDef, "commits");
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
                    action(commitRow, label, () -> host.draftRelSha$.next(fullSha), i == 0);
                }
            }
        }

        final HTMLElement autoMergeCb;
        if (!isEditing) {
            HTMLElement amWrap = add(grid, "label", "");
            amWrap.className = "rel-auto-merge-row form-span-full";
            amWrap.setAttribute("style", "display:flex;align-items:center;gap:8px;cursor:pointer;margin-top:4px;");
            autoMergeCb = add(amWrap, "md-checkbox", "");
            autoMergeCb.id = "new-rel-auto-merge";
            jsinterop.base.Js.asPropertyMap(autoMergeCb).set("checked", true);
            autoMergeCb.setAttribute("checked", "");
            add(amWrap, "span", Labels.t("releases.plan.autoMergePRs", "포함 케이스의 열린 PR 자동 Merge (충돌 없는 PR 병합 후 candidate_sha 자동 갱신)"));
        } else {
            autoMergeCb = null;
        }

        // Collapsible advanced settings (auto-filled, out of the way).
        HTMLDetailsElement adv = (HTMLDetailsElement) DomGlobal.document.createElement("details");
        adv.className = "rel-advanced";
        if (host.advancedOpen) adv.open = true;
        adv.addEventListener("toggle", evt -> host.advancedOpen = adv.open);
        String advSummary = Labels.t("releases.s103", "고급 설정")
                + " ("
                + (initDate.isEmpty() ? Labels.t("releases.plan.dateShort", "날짜") : initDate)
                + (initCI.isEmpty() ? "" : " | CI: " + initCI)
                + " | " + Labels.t("releases.plan.rollbackShort", "롤백") + ": " + initRb
                + (linkedIssues.isEmpty() ? "" : " | " + Labels.t("releases.plan.linkedIssuesCount", "연결 이슈 {0}건", linkedIssues.size()))
                + ")";
        add(adv, "summary", advSummary).className = "rel-advanced-summary";

        HTMLElement advGrid = add(adv, "div", "");
        advGrid.className = "form-grid";

        HTMLElement dateInput = relTextField(advGrid, "new-rel-date", Labels.t("releases.s061", "출시 목표일 (YYYY-MM-DD)"), initDate.isEmpty() ? "2026-12-15" : initDate, Icons.CLOCK);
        planBag.add(RxBindings.bindTextField(dateInput, host.draftRelDate$));
        HTMLElement ciInput = relTextField(advGrid, "new-rel-connector", Labels.t("releases.s063", "CI 커넥터 이름 (선택)"), initCI.isEmpty() ? "github" : initCI, Icons.EXTERNAL_LINK);
        if (!initCI.isEmpty()) setFieldValue(ciInput, initCI);
        HTMLElement wfInput = relTextField(advGrid, "new-rel-workflows", Labels.t("releases.s064", "필수 CI 워크플로 (쉼표 구분)"), initWf.isEmpty() ? "ci.yml" : initWf, Icons.GEARS);
        if (!initWf.isEmpty()) setFieldValue(wfInput, initWf);
        final HTMLElement appInput = (!defaultGitOps.isEmpty() || !initApp.isEmpty())
                ? relTextField(advGrid, "new-rel-gitops-app", Labels.t("releases.s065", "Argo CD 앱 이름 (선택)"), "orders-service-prod", Icons.ARROWS_ROTATE)
                : null;
        if (appInput != null && !initApp.isEmpty()) setFieldValue(appInput, initApp);
        HTMLElement rbInput = relTextField(advGrid, "new-rel-rollback", Labels.t("releases.s066", "롤백 기준 태그/커밋"), "HEAD~1", Icons.ROTATE_LEFT);
        planBag.add(RxBindings.bindTextField(rbInput, host.draftRelRollback$));
        HTMLElement casesInput = relTextField(advGrid, "new-rel-cases", Labels.t("releases.s067", "포함 케이스 ID (쉼표 구분)"), initialCasesCsv.isEmpty() ? "CASE-18" : initialCasesCsv, Icons.FOLDER_OPEN);
        if (!initialCasesCsv.isEmpty()) setFieldValue(casesInput, initialCasesCsv);
        HTMLElement issuesInput = relTextField(advGrid, "new-rel-issues", Labels.t("releases.s068", "포함 이슈 ID (쉼표 구분)"), initialIssuesCsv, Icons.FILE_LINES);
        if (!initialIssuesCsv.isEmpty()) setFieldValue(issuesInput, initialIssuesCsv);

        panel.appendChild(adv);

        // Custom one-off manual verification gates + checklists for this release
        HTMLElement customGatesBox = add(panel, "div", "");
        customGatesBox.className = "rel-custom-gates";
        HTMLElement cgHead = add(customGatesBox, "div", "");
        cgHead.className = "rel-custom-gates-head";
        add(cgHead, "strong", Labels.t("releases.plan.extraManualGates", "추가 수동 검증 항목 (선택)"));
        HTMLElement cgRows = add(customGatesBox, "div", "");
        cgRows.className = "rel-custom-gates-rows";
        List<String> availStages = new ArrayList<>();
        if (!host.selectedTargetIds.isEmpty()) {
            availStages.addAll(host.selectedTargetIds);
        } else if (!host.selectedProjectId.isEmpty()) {
            availStages.add(host.selectedProjectId);
        } else if (editingRel != null) {
            availStages.addAll(host.strings(editingRel, "target_ids"));
            if (availStages.isEmpty() && !str(editingRel, "project_id").isEmpty()) availStages.add(str(editingRel, "project_id"));
        }
        Runnable[] rebuildCustomGates = new Runnable[1];
        rebuildCustomGates[0] = () -> {
            cgRows.innerHTML = "";
            for (int ci = 0; ci < host.customPlanGates.size(); ci++) {
                final int idx = ci;
                CustomGateDraft g = host.customPlanGates.get(ci);
                if (g.stageId.isEmpty() && !availStages.isEmpty()) g.stageId = availStages.get(0);
                HTMLElement row = add(cgRows, "div", "");
                row.className = "rel-custom-gate-row";
                HTMLElement top = add(row, "div", "");
                top.className = "rel-custom-gate-top";
                if (!availStages.isEmpty()) {
                    HTMLElement stSel = add(top, "md-outlined-select", "");
                    stSel.setAttribute("label", Labels.t("releases.plan.stageLabel", "스테이지"));
                    for (String sid : availStages) {
                        HTMLElement opt = add(stSel, "md-select-option", "");
                        opt.setAttribute("value", sid);
                        if (sid.equals(g.stageId)) opt.setAttribute("selected", "");
                        add(opt, "div", sid).setAttribute("slot", "headline");
                    }
                    setFieldValue(stSel, g.stageId);
                    stSel.addEventListener("change", e -> g.stageId = fieldValue(stSel).trim());
                }
                HTMLElement ttlEl = relTextField(top, "", Labels.t("releases.proj.msTitle", "검증 항목 이름"),
                        Labels.t("releases.plan.manualTitlePlaceholder", "예: DB 마이그레이션 백업 확인"), Icons.CIRCLE_CHECK_SOLID);
                if (!g.title.isEmpty()) setFieldValue(ttlEl, g.title);
                ttlEl.addEventListener("input", e -> g.title = fieldValue(ttlEl).trim());
                HTMLElement ownEl = relTextField(top, "", Labels.t("releases.plan.ownerOptional", "담당자 (선택)"),
                        Labels.t("releases.plan.ownerPlaceholder", "이름 또는 에이전트"), Icons.USERS);
                if (!g.owner.isEmpty()) setFieldValue(ownEl, g.owner);
                ownEl.addEventListener("input", e -> g.owner = fieldValue(ownEl).trim());
                HTMLElement lblEl = relTextField(top, "", Labels.t("releases.plan.labelsCsv", "라벨 (쉼표 구분)"),
                        Labels.t("releases.plan.labelsPlaceholder", "보안, DB, QA"), Icons.SHIELD_CHECK);
                if (!g.labelsCsv.isEmpty()) setFieldValue(lblEl, g.labelsCsv);
                lblEl.addEventListener("input", e -> g.labelsCsv = fieldValue(lblEl).trim());
                HTMLElement dueEl = relTextField(top, "", Labels.t("releases.plan.dueDateLabel", "마감일 (YYYY-MM-DD)"), initDate, Icons.CLOCK);
                if (!g.dueDate.isEmpty()) setFieldValue(dueEl, g.dueDate);
                dueEl.addEventListener("input", e -> g.dueDate = fieldValue(dueEl).trim());
                action(top, Labels.t("releases.plan.deleteGate", "삭제"), () -> {
                    host.customPlanGates.remove(idx);
                    rebuildCustomGates[0].run();
                }, false);

                HTMLElement chkEl = (HTMLElement) DomGlobal.document.createElement("md-outlined-text-field");
                chkEl.setAttribute("type", "textarea");
                chkEl.setAttribute("rows", "2");
                chkEl.setAttribute("label", Labels.t("releases.plan.checklistLabel", "체크리스트 (줄바꿈으로 구분, 선택)"));
                chkEl.setAttribute("placeholder", Labels.t("releases.plan.checklistPlaceholder", "스냅샷 백업 완료 확인\n롤백 스크립트 리허설"));
                chkEl.className = "form-span-full";
                row.appendChild(chkEl);
                if (!g.checklistText.isEmpty()) setFieldValue(chkEl, g.checklistText);
                chkEl.addEventListener("input", e -> g.checklistText = fieldValue(chkEl));
            }
        };
        action(cgHead, Labels.t("releases.plan.addManualGate", "+ 수동 검증 항목 추가"), () -> {
            CustomGateDraft g = new CustomGateDraft();
            if (!availStages.isEmpty()) g.stageId = availStages.get(0);
            host.customPlanGates.add(g);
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
            host.advancedOpen = true;
            adv.open = true;
        }, () -> availStages);
        if (targetProfile != null) proposal.selectRepo(activeRepo);
        final String autoGitOps = defaultGitOps;
        final String autoCanary = defaultCanary;
        final String finalActiveRepo = activeRepo;
        final String finalBaseBranch = initBaseBranch;
        final String targetEditId = host.editingReleaseId;
        final HTMLElement[] resetStageSelHolder = new HTMLElement[1];
        final HTMLElement[] resetReasonHolder = new HTMLElement[1];
        if (isEditing && availStages.size() > 1) {
            HTMLElement resetBox = add(panel, "div", "");
            resetBox.className = "proj-ms-card";
            resetBox.style.setProperty("margin-top", "4px");
            add(resetBox, "strong", Labels.t("releases.plan.reverifyScope", "재검증 범위 (선택적 초기화)")).className = "proj-ms-label";
            add(resetBox, "p", Labels.t("releases.plan.reverifyHint", "배포 스크립트나 워크플로 수정처럼 선행 스테이지와 무관한 변경은 해당 스테이지부터만 재검증할 수 있습니다.")).className = "hint";
            HTMLElement resetGrid = add(resetBox, "div", "");
            resetGrid.className = "proj-ms-card-sub";
            HTMLElement resetSel = add(resetGrid, "md-outlined-select", "");
            resetSel.id = "edit-rel-reset-stage";
            resetSel.setAttribute("label", Labels.t("releases.plan.resetStartStage", "초기화 시작 스테이지"));
            HTMLElement optAll = add(resetSel, "md-select-option", "");
            optAll.setAttribute("value", "");
            optAll.setAttribute("selected", "");
            add(optAll, "div", Labels.t("releases.plan.resetAllStages", "전체 스테이지 초기화 (기본, 권장)")).setAttribute("slot", "headline");
            for (int si = 1; si < availStages.size(); si++) {
                String sid = availStages.get(si);
                HTMLElement optSt = add(resetSel, "md-select-option", "");
                optSt.setAttribute("value", sid);
                add(optSt, "div", Labels.t("releases.plan.resetFromStage", "{0} 부터만 재검증 (선행 스테이지 통과 이력 유지)", sid)).setAttribute("slot", "headline");
            }
            HTMLElement reasonEl = relTextField(resetGrid, "edit-rel-reset-reason", Labels.t("releases.plan.partialReverifyReason", "부분 재검증 사유 (선택)"),
                    Labels.t("releases.plan.partialReverifyPlaceholder", "예: 배포 스크립트/워크플로 수정 (선행 스테이지 무관)"), Icons.FILE_LINES);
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
                String editBranchVal = fieldValue(branchInput).trim();
                patch.put("release_branch", new JSONString(editBranchVal.isEmpty() ? "none" : editBranchVal));
                if (!finalBaseBranch.isEmpty()) {
                    patch.put("base_branch", new JSONString(finalBaseBranch));
                }
                patch.put("release_date", new JSONString(fieldValue(dateInput).trim()));
                patch.put("candidate_sha", new JSONString(fieldValue(shaInput).trim()));
                patch.put("connector", new JSONString(fieldValue(ciInput).trim()));
                patch.put("workflows_csv", new JSONString(fieldValue(wfInput).trim()));
                patch.put("rollback_ref", new JSONString(fieldValue(rbInput).trim()));
                patch.put("cases_csv", new JSONString(fieldValue(casesInput).trim()));
                patch.put("issues_csv", new JSONString(fieldValue(issuesInput).trim()));
                if (resetStageSelHolder[0] != null) {
                    String rst = fieldValue(resetStageSelHolder[0]).trim();
                    if (!rst.isEmpty()) {
                        patch.put("reset_from_stage", new JSONString(rst));
                        String rsn = resetReasonHolder[0] != null ? fieldValue(resetReasonHolder[0]).trim() : "";
                        if (!rsn.isEmpty()) patch.put("reset_reason", new JSONString(rsn));
                    }
                }
                host.editingReleaseId = "";
                host.hydratedEditReleaseId = "";
                host.planOpen = false;
                host.clearReleaseDraftInputs();
                host.selectedCases.clear();
                host.selectedRepo = "";
                if (proposal.hasReview()) proposal.addTo(patch);
                appendCustomGatesToPayload(patch, previousPlan, null, fieldValue(dateInput).trim());
                host.customPlanGates.clear();
                Host.updateReleasePlan(targetEditId, patch.toString());
                Host.go("/releases");
            }, true, Icons.CIRCLE_CHECK_SOLID, false).id = "submit-new-release";
            action(actions, Labels.t("releases.plan.cancelEdit", "수정 취소"), () -> {
                host.editingReleaseId = "";
                host.hydratedEditReleaseId = "";
                host.clearReleaseDraftInputs();
                host.planOpen = false;
                host.selectedCases.clear();
                host.selectedRepo = "";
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
                String relBranchVal = fieldValue(branchInput).trim();
                body.put("release_branch", new JSONString(relBranchVal.isEmpty() ? "none" : relBranchVal));
                String chosenBaseBranch = selectedBaseBranch[0] == null ? "" : selectedBaseBranch[0].trim();
                if (!chosenBaseBranch.isEmpty()) {
                    body.put("base_branch", new JSONString(chosenBaseBranch));
                }
                body.put("release_date", new JSONString(fieldValue(dateInput).trim()));
                String primaryStrat = host.planStageStrategies.getOrDefault(host.selectedProjectId, "rolling");
                if (!primaryStrat.isEmpty()) body.put("strategy", new JSONString(primaryStrat));
                if (!host.selectedTargetIds.isEmpty()) {
                    JSONObject stratMap = new JSONObject();
                    for (String tid : host.selectedTargetIds) {
                        stratMap.put(tid, new JSONString(host.planStageStrategies.getOrDefault(tid, "rolling")));
                    }
                    body.put("stage_strategies", stratMap);
                }
                body.put("candidate_sha", new JSONString(fieldValue(shaInput).trim()));
                body.put("connector", new JSONString(fieldValue(ciInput).trim()));
                body.put("workflows_csv", new JSONString(fieldValue(wfInput).trim()));
                if (!host.selectedProjectId.isEmpty()) {
                    body.put("project_id", new JSONString(host.selectedProjectId));
                }
                if (!host.selectedTargetIds.isEmpty()) {
                    JSONArray tArr = new JSONArray();
                    int tIdx = 0;
                    for (String tid : host.selectedTargetIds) {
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
                if (autoMergeCb != null) {
                    boolean autoMerge = Boolean.TRUE.equals(jsinterop.base.Js.asPropertyMap(autoMergeCb).get("checked"));
                    body.put("auto_merge_prs", com.google.gwt.json.client.JSONBoolean.getInstance(autoMerge));
                }
                if (proposal != null) proposal.addTo(body);
                appendCustomGatesToPayload(body, null, projects, fieldValue(dateInput).trim());
                host.customPlanGates.clear();
                host.clearReleaseDraftInputs();
                host.planOpen = false;
                host.selectedCases.clear();
                host.selectedRepo = "";
                host.selectedProjectId = "";
                Host.planRelease(body.toString());
                Host.go("/releases");
            }, true, Icons.PLUS, false).id = "submit-new-release";
            action(actions, Labels.t("releases.proj.cancel", "취소"), () -> {
                host.clearReleaseDraftInputs();
                host.planOpen = false;
                Host.go("/releases");
            }, false);
        }

        root().appendChild(panel);
    }

    JSONArray selectedReleaseItems(JSONObject payload, String list, String key, String csv) {
        JSONArray selected = new JSONArray();
        for (String raw : csv.split(",")) {
            String id = raw.trim();
            if (id.isEmpty()) continue;
            JSONObject summary = new JSONObject();
            summary.put("id", new JSONString(id));
            for (JSONObject item : host.objects(payload, list)) {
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

    static HTMLElement relTextField(HTMLElement parent, String id, String label, String placeholder, Icons.Icon icon) {
        HTMLElement tf = (HTMLElement) DomGlobal.document.createElement("md-outlined-text-field");
        if (id != null && !id.isEmpty()) tf.id = id;
        tf.setAttribute("label", label);
        tf.setAttribute("aria-label", label);
        tf.setAttribute("placeholder", placeholder == null ? "" : placeholder);
        if (icon != null) Icons.slot(tf, "leading-icon", icon);
        parent.appendChild(tf);
        return tf;
    }


    void appendCustomGatesToPayload(JSONObject target, JSONObject existingRel, List<JSONObject> projects, String relDate) {
        if (host.customPlanGates.isEmpty()) return;
        JSONArray sched = target.get("test_schedule") != null && target.get("test_schedule").isArray() != null
                ? target.get("test_schedule").isArray() : new JSONArray();
        if (sched.size() == 0 && existingRel != null) {
            for (JSONObject m : host.objects(existingRel, "test_schedule")) {
                sched.set(sched.size(), m);
            }
        } else if (sched.size() == 0 && projects != null) {
            // Preserve stage default manual milestones when adding custom gates on new release
            for (JSONObject p : projects) {
                String pid = str(p, "project_id").trim();
                if (!host.selectedTargetIds.contains(pid) && !pid.equals(host.selectedProjectId)) continue;
                for (JSONObject ms : host.objects(p, "milestones")) {
                    if (MilestoneMode.CI_AUTO.matches(str(ms, "mode"))) continue;
                    JSONObject item = new JSONObject();
                    item.put("milestone_id", new JSONString(str(ms, "milestone_id")));
                    item.put("stage_id", new JSONString(pid));
                    item.put("title", new JSONString(str(ms, "title")));
                    item.put("planned_date", new JSONString(relDate));
                    item.put("status", new JSONString("pending"));
                    List<String> chk = host.strings(ms, "checklist");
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
        for (CustomGateDraft g : host.customPlanGates) {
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


}
