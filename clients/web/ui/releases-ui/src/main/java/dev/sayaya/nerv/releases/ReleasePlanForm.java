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

    private void suggestForRepo(JSONObject payload, String repo) {
        JSONObject suggestions = obj(payload, "release_suggestions");
        JSONObject next = suggestions == null || repo.isEmpty() ? payload : obj(suggestions, repo);
        if (next == null) next = obj(payload, "empty_release_suggestion");
        if (next == null) return;
        String id = str(next, "next_release_id").trim();
        String version = str(next, "next_version").trim();
        // Only replace values that still follow the previous automatic suggestion.
        if (host.suggestedId.equals(host.draftRelId$.getValue())) host.draftRelId$.next(id);
        if (host.suggestedVersion.equals(host.draftRelVersion$.getValue())) host.draftRelVersion$.next(version);
        host.suggestedId = id;
        host.suggestedVersion = version;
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


    static List<String> linkedIssueIds(List<JSONObject> issues, Set<String> caseIds) {
        List<String> linkedIssues = new ArrayList<>();
        for (JSONObject iss : issues) {
            if (!ReleasePipelineGraph.isVisibleGraphIssue(iss)) continue;
            String iid = str(iss, "issue_id").trim();
            String ac = str(iss, "active_case_id").trim();
            if (!iid.isEmpty() && !ac.isEmpty() && caseIds.contains(ac) && !linkedIssues.contains(iid)) {
                linkedIssues.add(iid);
            }
        }
        return linkedIssues;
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

        boolean initAutoMerge = true;
        if (!isEditing) {
            JSONObject failedDraft = readAndConsumeFailedReleaseDraft();
            if (failedDraft != null) {
                String fId = str(failedDraft, "release_id").trim();
                String fVer = str(failedDraft, "version").trim();
                String fTitle = str(failedDraft, "title").trim();
                String fBranch = str(failedDraft, "release_branch").trim();
                String fSha = str(failedDraft, "candidate_sha").trim();
                String fDate = str(failedDraft, "release_date").trim();
                String fRb = str(failedDraft, "rollback_ref").trim();
                String fProj = str(failedDraft, "project_id").trim();
                if (failedDraft.containsKey("issues_csv")) host.draftIssuesCsv = str(failedDraft, "issues_csv");
                String fCases = str(failedDraft, "cases_csv").trim();
                if (!fId.isEmpty()) host.draftRelId$.next(fId);
                if (!fVer.isEmpty()) host.draftRelVersion$.next(fVer);
                if (!fTitle.isEmpty()) host.draftRelTitle$.next(fTitle);
                if (!fBranch.isEmpty() && !"none".equals(fBranch)) {
                    host.draftRelBranch$.next(fBranch);
                    host.draftRelBranchManual = true;
                }
                if (!fSha.isEmpty()) host.draftRelSha$.next(fSha);
                if (!fDate.isEmpty()) host.draftRelDate$.next(fDate);
                if (!fRb.isEmpty()) host.draftRelRollback$.next(fRb);
                if (!fProj.isEmpty()) host.selectedProjectId = fProj;
                List<String> fTargets = new ArrayList<>();
                for (JSONValue tv : values(failedDraft, "target_ids")) {
                    if (tv.isString() != null && !tv.isString().stringValue().trim().isEmpty()) {
                        fTargets.add(tv.isString().stringValue().trim());
                    }
                }
                if (!fTargets.isEmpty()) {
                    host.selectedTargetIds.clear();
                    host.selectedTargetIds.addAll(fTargets);
                }
                if (!fCases.isEmpty()) {
                    host.selectedCases.clear();
                    for (String cid : fCases.split(",")) {
                        String trimmed = cid.trim();
                        if (!trimmed.isEmpty()) host.selectedCases.add(trimmed);
                    }
                }
                if (failedDraft.get("auto_merge_prs") != null && failedDraft.get("auto_merge_prs").isBoolean() != null) {
                    initAutoMerge = failedDraft.get("auto_merge_prs").isBoolean().booleanValue();
                }
            }
        }

        String defaultGitOps = "";
        String defaultCanary = "";
        JSONObject repoHeads = obj(payload, "repo_heads");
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

        if (host.draftCasesCsv != null) initialCasesCsv = host.draftCasesCsv;
        Set<String> initialCaseSet = new LinkedHashSet<>();
        for (String id : initialCasesCsv.split(",")) initialCaseSet.add(id.trim());
        List<String> linkedIssues = linkedIssueIds(issues, initialCaseSet);
        String initialIssuesCsv = isEditing
                ? String.join(", ", editingIncludedIssues)
                : String.join(", ", linkedIssues);
        if (host.draftIssuesCsv != null) initialIssuesCsv = host.draftIssuesCsv;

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
            Releases.currentGateway.go("/releases");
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

            JSONObject snapshotPolicy = isEditing ? obj(editingRel, "back_merge_policy") : null;
            String verification = ReleaseBackmergePanel.verificationSummary(snapshotPolicy == null ? selectedProj : snapshotPolicy);
            if (!verification.isEmpty()) {
                HTMLElement hint = add(projBar, "p", Labels.t("releases.bm.verification", "역병합 검증 방식") + " · " + verification);
                hint.id = "release-back-merge-verification";
                hint.className = "proj-form-hint";
            }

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
                    boolean switchable = planRepos.size() > 1 && !repo.equals(lockedRepo);
                    HTMLElement whNode = add(whCol, switchable ? "button" : "div", "");
                    if (switchable) {
                        whNode.setAttribute("type", "button");
                        whNode.addEventListener("click", evt -> {
                            host.selectedTargetIds.clear();
                            host.planStageStrategies.clear();
                            for (Map.Entry<String, JSONObject> entry : enabledTargets.entrySet()) {
                                if (repo.equals(str(entry.getValue(), "repo_id").trim())) {
                                    host.addStageWithUpstreams(entry.getKey(), enabledTargets, host.selectedTargetIds);
                                }
                            }
                            host.selectedProjectId = host.selectedTargetIds.iterator().next();
                            host.draftRelSha$.next("");
                            host.draftRelRollback$.next("");
                            host.draftCasesCsv = host.draftIssuesCsv = null;
                            host.selectedCases.clear();
                            host.render(host.lastSource, host.lastDetail);
                        });
                    }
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
        ReleasePlanScopeBuilder.renderCasePicker(panel, host, selectableCases, caseById, stageLockedRepo, issues);

        // Compact primary form grid (aligned ID + Version on row 1, quick SemVer bump chips, Title, Commit SHA).
        HTMLElement grid = add(panel, "div", "");
        grid.className = "form-grid rel-primary-grid";

        if (!isEditing) suggestForRepo(payload, selectedProj == null && !host.draftTargetRepo.isEmpty()
                ? host.draftTargetRepo : activeRepo);
        String curDraftId = host.draftRelId$.getValue() == null ? "" : host.draftRelId$.getValue().trim();
        String curDraftVer = host.draftRelVersion$.getValue() == null ? "" : host.draftRelVersion$.getValue().trim();
        String curDraftTitle = host.draftRelTitle$.getValue() == null ? "" : host.draftRelTitle$.getValue().trim();
        String curDraftSha = host.draftRelSha$.getValue() == null ? "" : host.draftRelSha$.getValue().trim();
        String curDraftDate = host.draftRelDate$.getValue() == null ? "" : host.draftRelDate$.getValue().trim();
        String curDraftRb = host.draftRelRollback$.getValue() == null ? "" : host.draftRelRollback$.getValue().trim();
        String curDraftBranch = host.draftRelBranch$.getValue() == null ? "" : host.draftRelBranch$.getValue().trim();

        String initId = isEditing ? host.editingReleaseId : (!curDraftId.isEmpty() ? curDraftId : host.suggestedId);
        String initVer = !curDraftVer.isEmpty() ? curDraftVer : (isEditing ? str(editingRel, "version").trim() : host.suggestedVersion);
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
            ReleasePlanBackmergeBanner.render(grid, host, payload, activeRepo, selectedBaseBranch);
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
            String autoMergeLabel = Labels.t("releases.plan.autoMergePRs", "포함 케이스의 열린 PR 자동 Merge (충돌 없는 PR 병합 후 candidate_sha 자동 갱신)");
            autoMergeCb = add(amWrap, "md-checkbox", "");
            autoMergeCb.setAttribute("aria-label", autoMergeLabel);
            autoMergeCb.id = "new-rel-auto-merge";
            jsinterop.base.Js.asPropertyMap(autoMergeCb).set("checked", initAutoMerge);
            if (initAutoMerge) {
                autoMergeCb.setAttribute("checked", "");
            } else {
                autoMergeCb.removeAttribute("checked");
            }
            add(amWrap, "span", autoMergeLabel);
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
        HTMLElement advSumEl = add(adv, "summary", "");
        advSumEl.className = "rel-advanced-summary nerv-icon-inline";
        Icons.inline(advSumEl, Icons.GEARS, "sm");
        add(advSumEl, "span", advSummary);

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

        casesInput.addEventListener("input", e -> host.draftCasesCsv = fieldValue(casesInput));
        issuesInput.addEventListener("input", e -> host.draftIssuesCsv = fieldValue(issuesInput));
        panel.appendChild(adv);
        HTMLElement issueError = add(panel, "p", "");
        issueError.id = "new-rel-issue-error";
        issueError.className = "inquiry-caution";
        issueError.setAttribute("role", "alert");
        issueError.setAttribute("hidden", "");
        issuesInput.setAttribute("aria-describedby", issueError.id);

        // Custom one-off manual verification gates + checklists for this release
        List<String> availStages = ReleasePlanScopeBuilder.renderCustomManualGates(panel, host, editingRel, initDate);

        final JSONObject targetProfile=selectedProj;
        final JSONObject previousPlan = editingRel;
        JSONObject planners = obj(payload, "release_planners");
        if (targetProfile != null) {
            planners = new JSONObject();
            planners.put(activeRepo, new JSONString(str(targetProfile, "default_planner_seat")));
        }
        ReleaseProposal proposal = new ReleaseProposal(panel, planners, obj(payload, "seat_names"), titleInput, verInput, dateInput, () -> {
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
        final String finalActiveRepo = activeRepo;
        if (targetProfile != null) proposal.selectRepo(activeRepo);
        else if (!isEditing) proposal.onRepoChange(host.draftTargetRepo, repo -> {
            host.draftTargetRepo = repo;
            suggestForRepo(payload, repo.isEmpty() ? finalActiveRepo : repo);
        });
        final String autoGitOps = defaultGitOps;
        final String autoCanary = defaultCanary;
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
        final HTMLElement[] submitBtnRef = new HTMLElement[1];
        Host.JsonCallback done = json -> {
            HTMLElement button = submitBtnRef[0];
            if (!button.isConnected) return;
            button.removeAttribute("disabled");
            button.removeAttribute("aria-busy");
            JSONObject result = com.google.gwt.json.client.JSONParser.parseStrict(json).isObject();
            if (!bool(result, "ok")) {
                String code = str(result, "code");
                if ("release_issue_unlinked".equals(code) || "release_issue_unavailable".equals(code)) {
                    List<String> ids = new ArrayList<>();
                    for (JSONValue id : values(result, "issue_ids")) {
                        if (id.isString() != null) ids.add(id.isString().stringValue());
                    }
                    issueError.textContent = "release_issue_unlinked".equals(code)
                            ? Labels.t("releases.plan.unlinkedIssues", "활성 케이스가 연결되지 않은 이슈: {0}. 케이스 생성 제안이 대기 중이면 처리 후 다시 제출하거나 포함 이슈에서 제외하세요.", String.join(", ", ids))
                            : Labels.t("releases.plan.issuesUnavailable", "포함 이슈를 확인할 수 없습니다. 이슈 ID, 워크스페이스, 구역과 조회 권한을 확인한 후 다시 제출하세요.");
                    issueError.removeAttribute("hidden");
                    issuesInput.setAttribute("aria-invalid", "true");
                    adv.open = true;
                    issuesInput.focus();
                }
                return;
            }
            host.editingReleaseId = "";
            host.hydratedEditReleaseId = "";
            host.planOpen = false;
            host.clearReleaseDraftInputs();
            host.selectedCases.clear();
            host.selectedRepo = "";
            host.customPlanGates.clear();
            if (isEditing) {
                Releases.currentGateway.go("/releases");
            } else {
                host.selectedProjectId = "";
                host.pendingCreatedReleaseId = str(result, "release_id");
                host.releaseScopeAll = false;
                host.selectGraphRelease(host.pendingCreatedReleaseId);
            }
        };
        Runnable beginSubmit = () -> {
            issuesInput.removeAttribute("aria-invalid");
            issueError.setAttribute("hidden", "");
            submitBtnRef[0].setAttribute("disabled", "");
            submitBtnRef[0].setAttribute("aria-busy", "true");
        };
        if (isEditing) {
            submitBtnRef[0] = actionWithIcon(actions, Labels.t("releases.s111", "계획 수정 저장"), () -> {
                if (submitBtnRef[0].hasAttribute("disabled")) return;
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
                if (proposal.hasReview()) proposal.addTo(patch);
                appendCustomGatesToPayload(patch, previousPlan, null, fieldValue(dateInput).trim());
                beginSubmit.run();
                Releases.currentGateway.updateReleasePlan(targetEditId, patch.toString(), host.selectedProjectId, done);
            }, true, Icons.CIRCLE_CHECK_SOLID, false);
            submitBtnRef[0].id = "submit-new-release";
            action(actions, Labels.t("releases.plan.cancelEdit", "수정 취소"), () -> {
                host.editingReleaseId = "";
                host.hydratedEditReleaseId = "";
                host.clearReleaseDraftInputs();
                host.planOpen = false;
                host.selectedCases.clear();
                host.selectedRepo = "";
                Releases.currentGateway.go("/releases");
            }, false);
        } else {
            submitBtnRef[0] = actionWithIcon(actions, Labels.t("releases.s070", "릴리즈 계획 등록"), () -> {
                if (submitBtnRef[0] != null && submitBtnRef[0].hasAttribute("disabled")) return;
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
                beginSubmit.run();
                Releases.currentGateway.planRelease(body.toString(), done);
            }, true, Icons.PLUS, false);
            submitBtnRef[0].id = "submit-new-release";
            action(actions, Labels.t("releases.proj.cancel", "취소"), () -> {
                clearFailedReleaseDraft();
                host.clearReleaseDraftInputs();
                host.planOpen = false;
                Releases.currentGateway.go("/releases");
            }, false);
        }

        root().appendChild(panel);
    }

    private static JSONObject readAndConsumeFailedReleaseDraft() {
        Object raw = jsinterop.base.Js.asPropertyMap(DomGlobal.window).get("__nervFailedReleasePlanDraft");
        if (raw == null) return null;
        clearFailedReleaseDraft();
        try {
            String json = elemental2.core.Global.JSON.stringify(raw);
            if (json == null || json.isEmpty()) return null;
            JSONValue parsed = com.google.gwt.json.client.JSONParser.parseStrict(json);
            return parsed != null ? parsed.isObject() : null;
        } catch (Exception ignored) {
            return null;
        }
    }

    private static void clearFailedReleaseDraft() {
        jsinterop.base.Js.asPropertyMap(DomGlobal.window).set("__nervFailedReleasePlanDraft", null);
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
