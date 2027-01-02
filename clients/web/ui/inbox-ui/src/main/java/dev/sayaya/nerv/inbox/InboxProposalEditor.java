package dev.sayaya.nerv.inbox;

import dev.sayaya.nerv.components.Icons;
import dev.sayaya.nerv.components.Labels;
import dev.sayaya.nerv.components.RxBindings;
import dev.sayaya.nerv.components.SubscriptionBag;
import dev.sayaya.rx.subject.BehaviorSubject;

import com.google.gwt.json.client.JSONArray;
import com.google.gwt.json.client.JSONBoolean;
import com.google.gwt.json.client.JSONNumber;
import com.google.gwt.json.client.JSONObject;
import com.google.gwt.json.client.JSONParser;
import com.google.gwt.json.client.JSONString;
import com.google.gwt.json.client.JSONValue;
import elemental2.dom.DomGlobal;
import elemental2.dom.HTMLDetailsElement;
import elemental2.dom.HTMLElement;

import java.util.ArrayList;
import java.util.HashSet;
import java.util.LinkedHashMap;
import java.util.LinkedHashSet;
import java.util.List;
import java.util.Map;
import java.util.Set;

import static dev.sayaya.nerv.components.View.*;
import static dev.sayaya.nerv.inbox.Inbox.*;

final class InboxProposalEditor {
    static final class ProposalBaseline {
        String proposalMode = "case_propose"; // "case_propose" | "defect_create" | "defect_amend"
        String approvalOption = "admit_case";
        String origGoal = "";
        String origDetails = "";
        String origPaths = "";
        String origCriteria = "";
        String origChecks = "";
        String origSeat = "";
        String suggestedSeat = "";
        int origMinutes = 0;
        String origRelease = "";
        boolean origAutoMerge = false;
        String defaultRelease = "";
        boolean defaultAutoMerge = false;
        String origProject = "";
        String origWorkspace = "";
        String origBranch = "";
        String origTargetCase = "";
        String expectedSnapshot = "";
        boolean canEditRelease = true;
        boolean canEditAutoMerge = true;
        boolean targetAmbiguous = false;
        String targetInvalidReason = "";
        JSONObject currentCase = null;
        HTMLDetailsElement editDetails = null;
        HTMLElement firstInput = null;
        Runnable triggerApproveEdited = null;
        Runnable triggerApproveOriginal = null;
    }

    private final Inbox host;

    InboxProposalEditor(Inbox host) {
        this.host = host;
    }

    private Set<String> editedSet(String cardKey) {
        return host.draftProposalEditedFields.computeIfAbsent(cardKey, k -> new HashSet<>());
    }

    private void clearDrafts(String cardKey) {
        host.draftProposalGoals.remove(cardKey);
        host.draftProposalDetails.remove(cardKey);
        host.draftProposalPaths.remove(cardKey);
        host.draftProposalCriteria.remove(cardKey);
        host.draftProposalChecks.remove(cardKey);
        host.draftProposalSeats.remove(cardKey);
        host.draftProposalMinutes.remove(cardKey);
        host.draftProposalReleases.remove(cardKey);
        host.draftProposalAutoMerge.remove(cardKey);
        host.draftProposalProjects.remove(cardKey);
        host.draftProposalWorkspaces.remove(cardKey);
        host.draftProposalBranches.remove(cardKey);
        host.draftProposalTargetCases.remove(cardKey);
        host.draftProposalEditedFields.remove(cardKey);
        host.draftProposalConflicts.remove(cardKey);
        host.draftProposalErrors.remove(cardKey);
    }

    boolean hasEdits(String cardKey, ProposalBaseline base) {
        Set<String> edited = host.draftProposalEditedFields.get(cardKey);
        return edited != null && !edited.isEmpty();
    }

    ProposalBaseline render(HTMLElement c, JSONObject payload, JSONObject row, String id, String caseId, String cardKey) {
        ProposalBaseline base = new ProposalBaseline();
        JSONObject draftsMap = obj(payload, "proposal_drafts");
        JSONObject draftObj = draftsMap != null ? obj(draftsMap, id) : null;
        JSONObject propGoalsMap = obj(payload, "case_goals");
        JSONObject propSpec = obj(row, "case_proposal");
        JSONObject defectSpec = obj(row, "defect");
        boolean isDefect = defectSpec != null;
        base.approvalOption = isDefect ? "approve_defect" : "admit_case";
        String draftMode = draftObj != null ? str(draftObj, "proposal_mode").trim() : "";
        if (!draftMode.isEmpty()) {
            base.proposalMode = draftMode;
        } else if (isDefect) {
            base.proposalMode = bool(defectSpec, "create") ? "defect_create" : "defect_amend";
        } else {
            base.proposalMode = "case_propose";
        }
        boolean isDefectMode = "defect_create".equals(base.proposalMode) || "defect_amend".equals(base.proposalMode);
        boolean isAmendMode = "defect_amend".equals(base.proposalMode);

        String srcRoutineId = propSpec != null ? str(propSpec, "source_routine_id").trim() : "";
        String srcRoutineTitle = propSpec != null ? str(propSpec, "source_routine_title").trim() : "";
        if (!srcRoutineId.isEmpty()) {
            HTMLElement rtBar = add(c, "div", "");
            rtBar.className = "case-assign-chips";
            HTMLElement rtChip = add(rtBar, "small", "");
            rtChip.className = "case-seat-pill clickable-pill routine-source-badge";
            rtChip.setAttribute("data-tone", "warn");
            rtChip.setAttribute("data-source-routine-id", srcRoutineId);
            rtChip.setAttribute("role", "link");
            rtChip.setAttribute("tabindex", "0");
            Icons.inline(rtChip, Icons.ARROWS_ROTATE);
            String rtLabel = srcRoutineTitle.isEmpty() ? srcRoutineId : (srcRoutineTitle + " (" + srcRoutineId + ")");
            add(rtChip, "span", Labels.t("inbox.caseProp.sourceRoutineBadge", "자율 루틴 출처: {0}", rtLabel)).className = "pill-text";
            rtChip.addEventListener("click", evt -> Inbox.currentGateway.go("/agents"));
        }

        base.currentCase = draftObj != null ? obj(draftObj, "current_case") : null;
        base.origGoal = draftObj != null && !str(draftObj, "goal").isEmpty()
                ? str(draftObj, "goal")
                : (propGoalsMap != null ? str(propGoalsMap, caseId) : "");
        base.origDetails = draftObj != null ? str(draftObj, "details") : "";
        base.origPaths = draftObj != null && !str(draftObj, "paths").isEmpty()
                ? str(draftObj, "paths")
                : (defectSpec != null ? str(defectSpec, "paths") : "");
        base.origCriteria = draftObj != null && !str(draftObj, "criteria").isEmpty()
                ? str(draftObj, "criteria")
                : (defectSpec != null ? str(defectSpec, "criteria") : "");
        base.origChecks = draftObj != null && !str(draftObj, "checks").isEmpty()
                ? str(draftObj, "checks")
                : (defectSpec != null ? str(defectSpec, "checks") : "");
        base.suggestedSeat = draftObj != null && !str(draftObj, "suggested_seat").isEmpty()
                ? str(draftObj, "suggested_seat").trim()
                : (propSpec != null ? str(propSpec, "suggested_seat").trim() : "");
        base.origSeat = draftObj != null && !str(draftObj, "assigned_seat").isEmpty()
                ? str(draftObj, "assigned_seat").trim()
                : base.suggestedSeat;
        base.origMinutes = draftObj != null ? InboxDecisionContextRenderer.jsonInt(draftObj, "max_minutes") : 0;
        base.origRelease = draftObj != null ? str(draftObj, "target_release_id").trim() : "";
        base.origAutoMerge = draftObj != null && bool(draftObj, "auto_merge_on_verify");
        base.origProject = draftObj != null ? str(draftObj, "project_id").trim() : "";
        base.origWorkspace = draftObj != null && !str(draftObj, "workspace_id").isEmpty()
                ? str(draftObj, "workspace_id").trim()
                : str(payload, "workspace_id").trim();
        base.origBranch = draftObj != null ? str(draftObj, "target_branch").trim() : "";
        base.origTargetCase = draftObj != null && !str(draftObj, "target_case_id").isEmpty()
                ? str(draftObj, "target_case_id").trim()
                : (defectSpec != null ? str(defectSpec, "target").trim() : "");
        base.expectedSnapshot = draftObj != null && !str(draftObj, "expected_snapshot").isEmpty()
                ? str(draftObj, "expected_snapshot").trim()
                : (defectSpec != null ? str(defectSpec, "snapshot").trim() : "");
        if (host.draftProposalSnapshots.containsKey(cardKey) && !host.draftProposalSnapshots.get(cardKey).isEmpty()) {
            base.expectedSnapshot = host.draftProposalSnapshots.get(cardKey);
        }
        base.canEditRelease = draftObj == null || !draftObj.containsKey("can_edit_release") || bool(draftObj, "can_edit_release");
        base.canEditAutoMerge = draftObj == null || !draftObj.containsKey("can_edit_auto_merge") || bool(draftObj, "can_edit_auto_merge");
        base.targetAmbiguous = draftObj != null && bool(draftObj, "target_ambiguous");
        base.targetInvalidReason = draftObj != null ? str(draftObj, "target_invalid_reason").trim() : "";

        // Use server-computed proposal_drafts defaults directly (no client-side firstActiveRelId hardcoding when server provides draft).
        boolean serverProvidedRelease = draftObj != null && draftObj.containsKey("target_release_id");
        boolean serverProvidedAutoMerge = draftObj != null && draftObj.containsKey("auto_merge_on_verify");
        if (serverProvidedRelease || isDefectMode) {
            base.defaultRelease = base.origRelease;
        } else {
            String firstActiveRelId = "";
            for (JSONValue rv : values(payload, "active_releases")) {
                JSONObject relObj = rv == null ? null : rv.isObject();
                if (relObj == null) continue;
                String rid = str(relObj, "release_id").trim();
                if (!rid.isEmpty()) {
                    firstActiveRelId = rid;
                    break;
                }
            }
            base.defaultRelease = !base.origRelease.isEmpty() ? base.origRelease : firstActiveRelId;
        }
        if (serverProvidedAutoMerge || isDefectMode) {
            base.defaultAutoMerge = !base.defaultRelease.isEmpty() && base.origAutoMerge;
        } else {
            base.defaultAutoMerge = !base.defaultRelease.isEmpty() && (base.origRelease.isEmpty() || base.origAutoMerge);
        }

        String curGoal = host.draftProposalGoals.getOrDefault(cardKey, base.origGoal);
        String curDetails = host.draftProposalDetails.getOrDefault(cardKey, base.origDetails);
        String curPaths = host.draftProposalPaths.getOrDefault(cardKey, base.origPaths);
        String curCriteria = host.draftProposalCriteria.getOrDefault(cardKey, base.origCriteria);
        String curChecks = host.draftProposalChecks.getOrDefault(cardKey, base.origChecks);
        String curSeat = host.draftProposalSeats.getOrDefault(cardKey, base.origSeat);
        String curMinutes = host.draftProposalMinutes.getOrDefault(cardKey, base.origMinutes > 0 ? String.valueOf(base.origMinutes) : "");
        String curRelease = host.draftProposalReleases.containsKey(cardKey)
                ? host.draftProposalReleases.get(cardKey)
                : base.defaultRelease;
        boolean curAutoMerge = host.draftProposalAutoMerge.containsKey(cardKey)
                ? host.draftProposalAutoMerge.get(cardKey)
                : base.defaultAutoMerge;
        String curProject = host.draftProposalProjects.getOrDefault(cardKey, base.origProject);
        String curWorkspace = host.draftProposalWorkspaces.getOrDefault(cardKey, base.origWorkspace);
        String curBranch = host.draftProposalBranches.getOrDefault(cardKey, base.origBranch);
        String curTargetCase = host.draftProposalTargetCases.getOrDefault(cardKey, base.origTargetCase);

        HTMLDetailsElement editDetails = (HTMLDetailsElement) DomGlobal.document.createElement("details");
        editDetails.className = "doc-reader case-proposal-edit-details";
        editDetails.setAttribute("data-proposal-mode", base.proposalMode);
        if (host.expandedProposalEdits.contains(cardKey)
                || base.targetAmbiguous
                || !base.targetInvalidReason.isEmpty()
                || host.draftProposalConflicts.containsKey(cardKey)) {
            editDetails.open = true;
        }
        base.editDetails = editDetails;

        HTMLElement editSum = add(editDetails, "summary", "");
        Icons.inline(editSum, Icons.FILE_LINES);
        add(editSum, "span", Labels.t("inbox.caseProp.editSummary", "제안 내용 수정 후 승인"));
        HTMLElement summaryChips = add(editSum, "span", "");
        summaryChips.className = "case-proposal-summary";

        HTMLElement form = add(editDetails, "div", "");
        form.className = "case-proposal-edit-form";

        // 1. Existing case before/after preview (defect_amend)
        HTMLElement beforeAfterBox = add(form, "div", "");
        beforeAfterBox.className = "proposal-before-after";
        if (!isAmendMode || base.currentCase == null) {
            beforeAfterBox.setAttribute("hidden", "");
        }

        // 2. Ambiguous / invalid target alert + selector
        List<JSONValue> targetCandidates = draftObj != null ? values(draftObj, "target_candidates") : new ArrayList<>();
        HTMLElement targetAlert = add(form, "div", "");
        targetAlert.className = "proposal-target-alert";
        targetAlert.setAttribute("role", "alert");
        targetAlert.setAttribute("data-tone", "warn");
        if (!base.targetAmbiguous && base.targetInvalidReason.isEmpty()) {
            targetAlert.setAttribute("hidden", "");
        } else {
            targetAlert.textContent = !base.targetInvalidReason.isEmpty()
                    ? base.targetInvalidReason
                    : Labels.t("inbox.caseProp.targetAmbiguous", "대상 케이스가 모호하거나 유효하지 않습니다. 승인 전에 대상을 선택하세요.");
        }

        HTMLElement targetSel = (HTMLElement) DomGlobal.document.createElement("md-outlined-select");
        targetSel.className = "case-propose-edit-target";
        targetSel.setAttribute("label", Labels.t("inbox.caseProp.targetCase", "대상 케이스 선택"));
        Icons.slot(targetSel, "leading-icon", Icons.FOLDER_OPEN);
        HTMLElement noTargetOpt = (HTMLElement) DomGlobal.document.createElement("md-select-option");
        noTargetOpt.setAttribute("value", "");
        if (curTargetCase.isEmpty()) noTargetOpt.setAttribute("selected", "");
        add(noTargetOpt, "div", Labels.t("inbox.caseProp.targetCaseNone", "대상 케이스를 선택하세요")).setAttribute("slot", "headline");
        targetSel.appendChild(noTargetOpt);
        for (JSONValue cv : targetCandidates) {
            String cid = "";
            String clabel = "";
            if (cv != null && cv.isString() != null) {
                cid = cv.isString().stringValue().trim();
                clabel = cid;
            } else if (cv != null && cv.isObject() != null) {
                JSONObject co = cv.isObject();
                cid = str(co, "case_id").trim();
                String cg = str(co, "goal").trim();
                clabel = cg.isEmpty() ? cid : (cid + " · " + cg);
            }
            if (cid.isEmpty()) continue;
            HTMLElement opt = (HTMLElement) DomGlobal.document.createElement("md-select-option");
            opt.setAttribute("value", cid);
            if (cid.equals(curTargetCase)) opt.setAttribute("selected", "");
            add(opt, "div", clabel).setAttribute("slot", "headline");
            targetSel.appendChild(opt);
        }
        setFieldValue(targetSel, curTargetCase);
        if (targetCandidates.isEmpty() && !base.targetAmbiguous && base.targetInvalidReason.isEmpty()) {
            targetSel.setAttribute("hidden", "");
        }
        form.appendChild(targetSel);

        // 3. Auto-fill defaults bar + scope guard notice
        HTMLElement autofillBar = add(form, "div", "");
        autofillBar.className = "proposal-autofill-bar";
        HTMLElement fillDefaultsBtn = add(autofillBar, "md-outlined-button", Labels.t("inbox.caseProp.fillDefaults", "기본값 채우기"));
        fillDefaultsBtn.className = "case-propose-fill-defaults-btn";
        Icons.slot(fillDefaultsBtn, "icon", Icons.ARROWS_ROTATE);
        HTMLElement autofillStatus = add(autofillBar, "span", "");
        autofillStatus.className = "proposal-autofill-status";
        autofillStatus.setAttribute("role", "status");
        autofillStatus.setAttribute("aria-live", "polite");

        if (isDefectMode) {
            HTMLElement guardNote = add(form, "p", Labels.t("inbox.caseProp.scopeGuardNotice", "기존 승인 범위 축소, 보호 경로 변경 및 검증 면제는 별도 승인 절차가 필요합니다."));
            guardNote.className = "proposal-scope-guard-note";
        }

        // 4. Core editable fields
        HTMLElement goalIn = add(form, "md-outlined-text-field", "");
        goalIn.className = "case-propose-edit-goal";
        goalIn.setAttribute("label", Labels.t("inbox.caseProp.goal", "케이스 목표"));
        setFieldValue(goalIn, curGoal);
        base.firstInput = goalIn;

        HTMLElement detailsIn = add(form, "md-outlined-text-field", "");
        detailsIn.className = "case-propose-edit-details";
        detailsIn.setAttribute("type", "textarea");
        detailsIn.setAttribute("rows", "4");
        detailsIn.setAttribute("label", Labels.t("inbox.caseProp.details", "상세 지시사항"));
        setFieldValue(detailsIn, curDetails);

        HTMLElement pathsIn = add(form, "md-outlined-text-field", "");
        pathsIn.className = "case-propose-edit-paths";
        pathsIn.setAttribute("label", Labels.t("inbox.caseProp.paths", "추가 범위 (영향 경로)"));
        setFieldValue(pathsIn, curPaths);

        HTMLElement criteriaIn = add(form, "md-outlined-text-field", "");
        criteriaIn.className = "case-propose-edit-criteria";
        criteriaIn.setAttribute("type", "textarea");
        criteriaIn.setAttribute("rows", "2");
        criteriaIn.setAttribute("label", Labels.t("inbox.caseProp.criteria", "완료 기준"));
        setFieldValue(criteriaIn, curCriteria);

        HTMLElement checksIn = add(form, "md-outlined-text-field", "");
        checksIn.className = "case-propose-edit-checks";
        checksIn.setAttribute("type", "textarea");
        checksIn.setAttribute("rows", "2");
        checksIn.setAttribute("label", Labels.t("inbox.caseProp.checks", "검증 항목"));
        setFieldValue(checksIn, curChecks);

        if (!isDefectMode) {
            pathsIn.setAttribute("hidden", "");
            criteriaIn.setAttribute("hidden", "");
            checksIn.setAttribute("hidden", "");
        }

        HTMLElement rowGrid = add(form, "div", "");
        rowGrid.className = "case-proposal-edit-row";

        HTMLElement seatSel = (HTMLElement) DomGlobal.document.createElement("md-outlined-select");
        seatSel.className = "case-propose-edit-seat";
        seatSel.setAttribute("label", base.suggestedSeat.isEmpty()
                ? Labels.t("inbox.caseProp.seat", "컴패니언")
                : (Labels.t("inbox.caseProp.seat", "컴패니언") + " · " + Labels.t("inbox.caseProp.recommendedSeat", "추천: {0}", seatDisplayName(payload, base.suggestedSeat))));
        Icons.slot(seatSel, "leading-icon", Icons.USERS);
        Set<String> seatChoices = new LinkedHashSet<>();
        for (JSONValue sv : values(payload, "available_seats")) {
            if (sv != null && sv.isString() != null && !sv.isString().stringValue().trim().isEmpty()) {
                seatChoices.add(sv.isString().stringValue().trim());
            }
        }
        if (!curSeat.isEmpty()) seatChoices.add(curSeat);
        String inboxZone = str(payload, "zone");
        String inboxWs = str(payload, "workspace_id");
        Inbox.currentGateway.loadCompanionOrder(inboxZone, inboxWs);
        List<String> orderedChoices = new ArrayList<>();
        if (!base.origSeat.isEmpty()) {
            orderedChoices.add(base.origSeat);
            seatChoices.remove(base.origSeat);
        }
        JSONArray availArr = new JSONArray();
        for (String sId : seatChoices) {
            availArr.set(availArr.size(), new JSONString(sId));
        }
        List<String> sortedRest = new ArrayList<>(seatChoices);
        try {
            String sortedRaw = Inbox.currentGateway.sortCompanionIds(inboxZone, inboxWs, availArr.toString());
            JSONValue parsed = sortedRaw == null ? null : JSONParser.parseStrict(sortedRaw);
            JSONArray sArr = parsed == null ? null : parsed.isArray();
            if (sArr != null && sArr.size() > 0) {
                sortedRest = new ArrayList<>();
                for (int i = 0; i < sArr.size(); i++) {
                    JSONValue v = sArr.get(i);
                    if (v != null && v.isString() != null) sortedRest.add(v.isString().stringValue());
                }
            }
        } catch (Throwable ignored) {}
        orderedChoices.addAll(sortedRest);
        HTMLElement autoOpt = (HTMLElement) DomGlobal.document.createElement("md-select-option");
        autoOpt.setAttribute("value", "");
        if (curSeat.isEmpty()) autoOpt.setAttribute("selected", "");
        add(autoOpt, "div", Labels.t("inbox.caseProp.seatAuto", "자동 배정")).setAttribute("slot", "headline");
        seatSel.appendChild(autoOpt);
        for (String sId : orderedChoices) {
            HTMLElement opt = (HTMLElement) DomGlobal.document.createElement("md-select-option");
            opt.setAttribute("value", sId);
            if (sId.equals(curSeat)) opt.setAttribute("selected", "");
            String seatLabel = seatDisplayName(payload, sId);
            add(opt, "div", seatLabel).setAttribute("slot", "headline");
            if (!seatLabel.equals(sId)) opt.title = sId;
            seatSel.appendChild(opt);
        }
        setFieldValue(seatSel, curSeat);
        rowGrid.appendChild(seatSel);

        HTMLElement budgetWrap = add(rowGrid, "div", "");
        budgetWrap.className = "case-budget-field";
        HTMLElement minIn = add(budgetWrap, "md-outlined-text-field", "");
        minIn.className = "case-propose-edit-minutes";
        minIn.setAttribute("type", "number");
        minIn.setAttribute("min", "1");
        minIn.setAttribute("label", Labels.t("inbox.caseProp.maxMinutes", "실행 시간 예산 (분)"));
        setFieldValue(minIn, curMinutes);

        HTMLElement presetBar = add(budgetWrap, "div", "");
        presetBar.className = "case-budget-presets case-propose-edit-minutes-presets";

        // Workspace & Project & Target Branch row
        HTMLElement scopeRow = add(form, "div", "");
        scopeRow.className = "case-proposal-edit-row";

        HTMLElement wsIn = add(scopeRow, "md-outlined-text-field", "");
        wsIn.className = "case-propose-edit-workspace";
        wsIn.setAttribute("label", Labels.t("inbox.caseProp.workspace", "워크스페이스"));
        setFieldValue(wsIn, curWorkspace);
        if (isAmendMode) {
            wsIn.setAttribute("disabled", "");
        }

        HTMLElement projSel = (HTMLElement) DomGlobal.document.createElement("md-outlined-select");
        projSel.className = "case-propose-edit-project";
        projSel.setAttribute("label", Labels.t("inbox.caseProp.project", "프로젝트"));
        Icons.slot(projSel, "leading-icon", Icons.FOLDER_OPEN);
        HTMLElement noProjOpt = (HTMLElement) DomGlobal.document.createElement("md-select-option");
        noProjOpt.setAttribute("value", "");
        if (curProject.isEmpty()) noProjOpt.setAttribute("selected", "");
        add(noProjOpt, "div", Labels.t("inbox.caseProp.projectNone", "프로젝트 미지정")).setAttribute("slot", "headline");
        projSel.appendChild(noProjOpt);
        List<JSONValue> wsProjects = values(payload, "workspace_projects");
        Map<String, String> projectNameById = new LinkedHashMap<>();
        for (JSONValue pv : wsProjects) {
            JSONObject pr = pv.isObject();
            if (pr == null) continue;
            String pid = str(pr, "project_id").trim();
            if (pid.isEmpty()) continue;
            String pname = str(pr, "name").trim();
            projectNameById.put(pid, pname.isEmpty() ? pid : pname);
            HTMLElement opt = (HTMLElement) DomGlobal.document.createElement("md-select-option");
            opt.setAttribute("value", pid);
            if (pid.equals(curProject)) opt.setAttribute("selected", "");
            add(opt, "div", pname.isEmpty() ? pid : pname).setAttribute("slot", "headline");
            projSel.appendChild(opt);
        }
        setFieldValue(projSel, curProject);
        if (wsProjects.isEmpty() && curProject.isEmpty()) {
            projSel.setAttribute("hidden", "");
        }
        scopeRow.appendChild(projSel);

        HTMLElement branchIn = add(form, "md-outlined-text-field", "");
        branchIn.className = "case-propose-edit-branch";
        branchIn.setAttribute("label", Labels.t("inbox.caseProp.targetBranch", "대상 브랜치"));
        setFieldValue(branchIn, curBranch);

        // Release & Auto-merge group
        HTMLElement releaseGroup = add(form, "div", "");
        releaseGroup.className = "case-release-options-group";

        HTMLElement relSel = (HTMLElement) DomGlobal.document.createElement("md-outlined-select");
        relSel.className = "case-propose-edit-release";
        relSel.setAttribute("label", Labels.t("inbox.caseProp.targetRelease", "대상 릴리즈 자동 편입 (선택)"));
        Icons.slot(relSel, "leading-icon", Icons.ROCKET_SOLID);
        HTMLElement noRelOpt = (HTMLElement) DomGlobal.document.createElement("md-select-option");
        noRelOpt.setAttribute("value", "");
        if (curRelease.isEmpty()) noRelOpt.setAttribute("selected", "");
        add(noRelOpt, "div", Labels.t("inbox.caseProp.targetReleaseNone", "없음 (일반 케이스)")).setAttribute("slot", "headline");
        relSel.appendChild(noRelOpt);
        Map<String, String> releaseDisplayById = new LinkedHashMap<>();
        for (JSONValue rv : values(payload, "active_releases")) {
            JSONObject rel = rv.isObject();
            if (rel == null) continue;
            String rid = str(rel, "release_id").trim();
            if (rid.isEmpty()) continue;
            String ver = str(rel, "version").trim();
            String title = str(rel, "title").trim();
            releaseDisplayById.put(rid, ver.isEmpty() ? rid : ver);
            String label = ver.isEmpty() ? rid : (ver + " · " + (title.isEmpty() ? rid : title));
            HTMLElement opt = (HTMLElement) DomGlobal.document.createElement("md-select-option");
            opt.setAttribute("value", rid);
            if (rid.equals(curRelease)) opt.setAttribute("selected", "");
            add(opt, "div", label).setAttribute("slot", "headline");
            relSel.appendChild(opt);
        }
        setFieldValue(relSel, curRelease);
        if (!base.canEditRelease) {
            relSel.setAttribute("disabled", "");
        }
        releaseGroup.appendChild(relSel);

        HTMLElement autoMergeWrap = add(releaseGroup, "label", "");
        autoMergeWrap.className = curAutoMerge ? "case-auto-merge-toggle is-compact is-active" : "case-auto-merge-toggle is-compact";
        HTMLElement autoMergeLead = add(autoMergeWrap, "span", "");
        autoMergeLead.className = "case-auto-merge-lead";
        Icons.inline(autoMergeLead, Icons.CODE_BRANCH);
        HTMLElement autoMergeCopy = add(autoMergeLead, "span", "");
        autoMergeCopy.className = "case-auto-merge-copy";
        add(autoMergeCopy, "strong", Labels.t("inbox.caseProp.autoMergeLabel", "검증 완료 시 PR 자동 Merge"));
        HTMLElement autoMergeHint = add(autoMergeCopy, "small", Labels.t("inbox.caseProp.autoMergeRequiresReleaseHint", "대상 릴리즈를 선택하면 활성화됩니다 (미지정 시 main 직접 자동 머지 방지)."));
        HTMLElement autoMergeSwitch = add(autoMergeWrap, "md-switch", "");
        autoMergeSwitch.className = "case-propose-edit-auto-merge";
        autoMergeSwitch.setAttribute("icons", "");
        autoMergeSwitch.setAttribute("aria-label", Labels.t("inbox.caseProp.autoMergeLabel", "검증 완료 시 PR 자동 Merge"));
        if (!base.canEditAutoMerge) {
            autoMergeSwitch.setAttribute("disabled", "");
        }

        // Inline error & 409 concurrent-change conflict panel
        HTMLElement errorAlert = add(form, "p", "");
        errorAlert.className = "proposal-inline-error";
        errorAlert.setAttribute("role", "alert");
        errorAlert.setAttribute("data-tone", "error");
        String existingErr = host.draftProposalErrors.getOrDefault(cardKey, "");
        if (existingErr.isEmpty()) {
            errorAlert.setAttribute("hidden", "");
        } else {
            errorAlert.textContent = existingErr;
        }

        HTMLElement conflictBox = add(form, "div", "");
        conflictBox.className = "proposal-conflict-box";
        conflictBox.setAttribute("role", "alert");
        conflictBox.setAttribute("data-tone", "warn");
        conflictBox.setAttribute("hidden", "");

        SubscriptionBag propBag = SubscriptionBag.forCurrentPage();
        BehaviorSubject<String> goal$ = BehaviorSubject.behavior(curGoal);
        BehaviorSubject<String> details$ = BehaviorSubject.behavior(curDetails);
        BehaviorSubject<String> paths$ = BehaviorSubject.behavior(curPaths);
        BehaviorSubject<String> criteria$ = BehaviorSubject.behavior(curCriteria);
        BehaviorSubject<String> checks$ = BehaviorSubject.behavior(curChecks);
        BehaviorSubject<String> seat$ = BehaviorSubject.behavior(curSeat);
        BehaviorSubject<String> minutes$ = BehaviorSubject.behavior(curMinutes);
        BehaviorSubject<String> workspace$ = BehaviorSubject.behavior(curWorkspace);
        BehaviorSubject<String> project$ = BehaviorSubject.behavior(curProject);
        BehaviorSubject<String> branch$ = BehaviorSubject.behavior(curBranch);
        BehaviorSubject<String> targetCase$ = BehaviorSubject.behavior(curTargetCase);
        BehaviorSubject<String> release$ = BehaviorSubject.behavior(curRelease);
        BehaviorSubject<Boolean> autoMerge$ = BehaviorSubject.behavior(!curRelease.isEmpty() && curAutoMerge);

        final boolean[] programmaticUpdate = {false};

        propBag.add(RxBindings.bindTextField(goalIn, goal$));
        propBag.add(RxBindings.bindTextField(detailsIn, details$));
        propBag.add(RxBindings.bindTextField(pathsIn, paths$));
        propBag.add(RxBindings.bindTextField(criteriaIn, criteria$));
        propBag.add(RxBindings.bindTextField(checksIn, checks$));
        propBag.add(RxBindings.bindSelect(seatSel, seat$));
        propBag.add(RxBindings.bindTextField(minIn, minutes$));
        propBag.add(RxBindings.bindTextField(wsIn, workspace$));
        propBag.add(RxBindings.bindSelect(projSel, project$));
        propBag.add(RxBindings.bindTextField(branchIn, branch$));
        propBag.add(RxBindings.bindSelect(targetSel, targetCase$));
        propBag.add(RxBindings.bindReleaseAutoMergeGuard(
                relSel, autoMergeSwitch, autoMergeWrap, autoMergeHint,
                Labels.t("inbox.caseProp.autoMergeRequiresReleaseHint", "대상 릴리즈를 선택하면 활성화됩니다 (미지정 시 main 직접 자동 머지 방지)."),
                release$, autoMerge$, () -> {
                    String r = release$.getValue() == null ? "" : release$.getValue().trim();
                    boolean val = !r.isEmpty() && Boolean.TRUE.equals(autoMerge$.getValue());
                    host.draftProposalAutoMerge.put(cardKey, val);
                    if (!programmaticUpdate[0]) {
                        editedSet(cardKey).add("auto_merge_on_verify");
                    }
                }));

        HTMLElement editActions = add(form, "div", "");
        editActions.className = "case-proposal-edit-actions";
        HTMLElement resetBtn = add(editActions, "md-text-button", Labels.t("inbox.caseProp.reset", "원본으로 되돌리기"));
        resetBtn.className = "case-propose-edit-reset";
        HTMLElement cancelBtn = add(editActions, "md-outlined-button", Labels.t("inbox.caseProp.cancelEdit", "편집 취소"));
        cancelBtn.className = "case-propose-edit-cancel";
        HTMLElement applyEditedBtn = add(editActions, "md-filled-button", Labels.t("inbox.caseProp.applyEditedAccept", "편집 내용으로 승인"));
        applyEditedBtn.className = "case-propose-edit-apply";
        Icons.slot(applyEditedBtn, "icon", Icons.CHECK);

        Runnable renderBeforeAfter = () -> {
            if (!isAmendMode || base.currentCase == null) return;
            beforeAfterBox.innerHTML = "";
            add(beforeAfterBox, "strong", Labels.t("inbox.caseProp.beforeAfterTitle", "기존 케이스 저장값 vs 추가 제안 (변경 전후)"));
            HTMLElement grid = add(beforeAfterBox, "div", "");
            grid.className = "proposal-before-after-grid";

            HTMLElement curCol = add(grid, "div", "");
            curCol.className = "proposal-ba-col is-current";
            add(curCol, "small", Labels.t("inbox.caseProp.currentSaved", "현재 저장값"));
            String cId = str(base.currentCase, "case_id");
            String cGoal = str(base.currentCase, "goal");
            String cSeat = str(base.currentCase, "assigned_seat");
            String cRel = str(base.currentCase, "target_release_id");
            boolean cAm = bool(base.currentCase, "auto_merge_on_verify");
            int cMin = InboxDecisionContextRenderer.jsonInt(base.currentCase, "max_minutes");
            add(curCol, "div", cId + " · " + cGoal).className = "proposal-ba-line";
            add(curCol, "div",
                    Labels.t("inbox.caseProp.seat", "컴패니언") + ": " + (cSeat.isEmpty() ? "-" : seatDisplayName(payload, cSeat))
                    + " · " + (cRel.isEmpty() ? Labels.t("inbox.caseProp.summaryReleaseNone", "릴리즈 미지정") : releaseDisplayById.getOrDefault(cRel, cRel))
                    + " · " + (cAm ? Labels.t("inbox.caseProp.summaryAutoMergeOn", "자동 Merge") : Labels.t("inbox.caseProp.summaryAutoMergeOff", "수동 Merge"))
                    + (cMin > 0 ? (" · " + cMin + Labels.t("inbox.caseProp.summaryMinutesUnit", "분")) : "")
            ).className = "proposal-ba-meta";

            HTMLElement nextCol = add(grid, "div", "");
            nextCol.className = "proposal-ba-col is-proposed";
            add(nextCol, "small", Labels.t("inbox.caseProp.proposedAddition", "추가·변경 제안"));
            String nSeat = (seat$.getValue() == null ? "" : seat$.getValue()).trim();
            String nRel = (release$.getValue() == null ? "" : release$.getValue()).trim();
            boolean nAm = !nRel.isEmpty() && Boolean.TRUE.equals(autoMerge$.getValue());
            String nMin = (minutes$.getValue() == null ? "" : minutes$.getValue()).trim();
            String nPaths = (paths$.getValue() == null ? "" : paths$.getValue()).trim();
            String nCriteria = (criteria$.getValue() == null ? "" : criteria$.getValue()).trim();
            String nChecks = (checks$.getValue() == null ? "" : checks$.getValue()).trim();
            add(nextCol, "div",
                    Labels.t("inbox.caseProp.seat", "컴패니언") + ": " + (nSeat.isEmpty() ? "-" : seatDisplayName(payload, nSeat))
                    + " · " + (nRel.isEmpty() ? Labels.t("inbox.caseProp.summaryReleaseNone", "릴리즈 미지정") : releaseDisplayById.getOrDefault(nRel, nRel))
                    + " · " + (nAm ? Labels.t("inbox.caseProp.summaryAutoMergeOn", "자동 Merge") : Labels.t("inbox.caseProp.summaryAutoMergeOff", "수동 Merge"))
                    + (!nMin.isEmpty() ? (" · " + nMin + Labels.t("inbox.caseProp.summaryMinutesUnit", "분")) : "")
            ).className = "proposal-ba-meta";
            if (!nPaths.isEmpty()) add(nextCol, "div", Labels.t("inbox.caseProp.paths", "추가 범위 (영향 경로)") + ": " + nPaths).className = "proposal-ba-line";
            if (!nCriteria.isEmpty()) add(nextCol, "div", Labels.t("inbox.caseProp.criteria", "완료 기준") + ": " + nCriteria).className = "proposal-ba-line";
            if (!nChecks.isEmpty()) add(nextCol, "div", Labels.t("inbox.caseProp.checks", "검증 항목") + ": " + nChecks).className = "proposal-ba-line";
        };

        Runnable syncEditedBadge = () -> {
            String g = (goal$.getValue() == null ? "" : goal$.getValue()).trim();
            String d = (details$.getValue() == null ? "" : details$.getValue()).trim();
            String pa = (paths$.getValue() == null ? "" : paths$.getValue()).trim();
            String cr = (criteria$.getValue() == null ? "" : criteria$.getValue()).trim();
            String ch = (checks$.getValue() == null ? "" : checks$.getValue()).trim();
            String s = (seat$.getValue() == null ? "" : seat$.getValue()).trim();
            String mStr = (minutes$.getValue() == null ? "" : minutes$.getValue()).trim();
            String origMStr = base.origMinutes > 0 ? String.valueOf(base.origMinutes) : "";
            String r = (release$.getValue() == null ? "" : release$.getValue()).trim();
            boolean am = !r.isEmpty() && Boolean.TRUE.equals(autoMerge$.getValue());
            String p = (project$.getValue() == null ? "" : project$.getValue()).trim();
            String ws = (workspace$.getValue() == null ? "" : workspace$.getValue()).trim();
            String br = (branch$.getValue() == null ? "" : branch$.getValue()).trim();
            String tc = (targetCase$.getValue() == null ? "" : targetCase$.getValue()).trim();
            boolean dirty = !g.equals(base.origGoal.trim())
                    || !d.equals(base.origDetails.trim())
                    || !pa.equals(base.origPaths.trim())
                    || !cr.equals(base.origCriteria.trim())
                    || !ch.equals(base.origChecks.trim())
                    || !s.equals(base.origSeat.trim())
                    || !mStr.equals(origMStr)
                    || !r.equals(base.defaultRelease)
                    || am != base.defaultAutoMerge
                    || !p.equals(base.origProject.trim())
                    || !ws.equals(base.origWorkspace.trim())
                    || !br.equals(base.origBranch.trim())
                    || !tc.equals(base.origTargetCase.trim());
            if (dirty) {
                resetBtn.removeAttribute("hidden");
            } else {
                resetBtn.setAttribute("hidden", "");
            }

            summaryChips.innerHTML = "";
            if (!r.isEmpty()) {
                String relLabel = releaseDisplayById.getOrDefault(r, r);
                HTMLElement relChip = add(summaryChips, "span", relLabel);
                relChip.className = "badge active case-proposal-summary-chip is-release";
                HTMLElement mergeChip = add(summaryChips, "span", am
                        ? Labels.t("inbox.caseProp.summaryAutoMergeOn", "자동 Merge")
                        : Labels.t("inbox.caseProp.summaryAutoMergeOff", "수동 Merge"));
                mergeChip.className = am
                        ? "badge active case-proposal-summary-chip is-merge-on"
                        : "badge case-proposal-summary-chip is-muted";
            } else {
                HTMLElement noRelChip = add(summaryChips, "span", Labels.t("inbox.caseProp.summaryReleaseNone", "릴리즈 미지정"));
                noRelChip.className = "badge case-proposal-summary-chip is-muted";
            }
            if (!s.isEmpty()) {
                String seatChipLabel = seatDisplayName(payload, s);
                HTMLElement seatChip = add(summaryChips, "span", seatChipLabel);
                seatChip.className = "badge case-proposal-summary-chip";
                if (!seatChipLabel.equals(s)) seatChip.title = s;
            }
            if (!p.isEmpty()) {
                HTMLElement projChip = add(summaryChips, "span", projectNameById.getOrDefault(p, p));
                projChip.className = "badge case-proposal-summary-chip";
            }
            if (!mStr.isEmpty()) {
                HTMLElement minChip = add(summaryChips, "span", mStr + Labels.t("inbox.caseProp.summaryMinutesUnit", "분"));
                minChip.className = "badge case-proposal-summary-chip";
            }
            renderBeforeAfter.run();
        };

        Runnable applyDefaultsFromServer = () -> {
            String wsVal = (workspace$.getValue() == null ? "" : workspace$.getValue()).trim();
            String projVal = (project$.getValue() == null ? "" : project$.getValue()).trim();
            String targetVal = (targetCase$.getValue() == null ? "" : targetCase$.getValue()).trim();
            fillDefaultsBtn.setAttribute("disabled", "");
            Inbox.currentGateway.loadProposalDefaults(id, wsVal, projVal, targetVal, raw -> {
                fillDefaultsBtn.removeAttribute("disabled");
                JSONObject res = null;
                try {
                    JSONValue pv = raw == null ? null : JSONParser.parseStrict(raw);
                    res = pv == null ? null : pv.isObject();
                } catch (Throwable ignored) {}
                if (res == null || !str(res, "error").isEmpty()) {
                    String errMsg = res == null ? "invalid response" : str(res, "error");
                    autofillStatus.textContent = Labels.t("inbox.caseProp.fillDefaultsFailed", "기본값을 불러오지 못했습니다: {0}", errMsg);
                    return;
                }
                Set<String> edited = editedSet(cardKey);
                programmaticUpdate[0] = true;
                try {
                    String defSeat = str(res, "suggested_seat").trim();
                    if (!defSeat.isEmpty() && !edited.contains("assigned_seat") && (seat$.getValue() == null || seat$.getValue().trim().isEmpty())) {
                        seat$.next(defSeat);
                        host.draftProposalSeats.put(cardKey, defSeat);
                    }
                    String defProj = str(res, "project_id").trim();
                    if (!defProj.isEmpty() && !edited.contains("project_id") && (project$.getValue() == null || project$.getValue().trim().isEmpty())) {
                        project$.next(defProj);
                        host.draftProposalProjects.put(cardKey, defProj);
                    }
                    String defBranch = str(res, "target_branch").trim();
                    if (!defBranch.isEmpty() && !edited.contains("target_branch") && (branch$.getValue() == null || branch$.getValue().trim().isEmpty())) {
                        branch$.next(defBranch);
                        host.draftProposalBranches.put(cardKey, defBranch);
                    }
                    // Never overwrite explicit release opt-out or explicit auto-merge opt-off
                    boolean explicitRelCleared = edited.contains("target_release_id");
                    String defRel = str(res, "target_release_id").trim();
                    if (base.canEditRelease && !explicitRelCleared && !defRel.isEmpty()
                            && (release$.getValue() == null || release$.getValue().trim().isEmpty())) {
                        release$.next(defRel);
                        host.draftProposalReleases.put(cardKey, defRel);
                    }
                    boolean explicitAutoMergeSet = edited.contains("auto_merge_on_verify");
                    String effRel = release$.getValue() == null ? "" : release$.getValue().trim();
                    if (base.canEditAutoMerge && !explicitAutoMergeSet && !effRel.isEmpty() && res.containsKey("auto_merge_on_verify")) {
                        boolean defAm = bool(res, "auto_merge_on_verify");
                        autoMerge$.next(defAm);
                        host.draftProposalAutoMerge.put(cardKey, defAm);
                    }
                } finally {
                    programmaticUpdate[0] = false;
                }
                autofillStatus.textContent = Labels.t("inbox.caseProp.fillDefaultsApplied", "미지정 항목에 기본값을 채웠습니다.");
                syncEditedBadge.run();
            });
        };
        fillDefaultsBtn.addEventListener("click", evt -> applyDefaultsFromServer.run());

        // Submission helper with 409 diff re-confirmation and draft preservation
        final java.util.function.BiConsumer<Boolean, Boolean>[] submitRef = new java.util.function.BiConsumer[1];
        Runnable renderConflictPanel = () -> {
            JSONObject conflict = host.draftProposalConflicts.get(cardKey);
            if (conflict == null) {
                conflictBox.setAttribute("hidden", "");
                conflictBox.innerHTML = "";
                return;
            }
            conflictBox.removeAttribute("hidden");
            conflictBox.innerHTML = "";
            add(conflictBox, "strong", Labels.t("inbox.caseProp.conflictTitle", "편집 중 대상 케이스가 변경되었습니다"));
            add(conflictBox, "p", Labels.t("inbox.caseProp.conflictDesc", "아래 변경 차이를 확인한 뒤 다시 승인하거나 편집을 조정하세요."));
            HTMLElement ul = add(conflictBox, "ul", "");
            ul.className = "proposal-conflict-diff-list";
            for (JSONValue dv : values(conflict, "diffs")) {
                JSONObject diff = dv == null ? null : dv.isObject();
                if (diff == null) continue;
                String field = str(diff, "field");
                String before = str(diff, "before");
                String current = str(diff, "current");
                add(ul, "li", field + ": " + (before.isEmpty() ? "-" : before) + " → " + (current.isEmpty() ? "-" : current));
            }
            HTMLElement confirmBtn = add(conflictBox, "md-filled-tonal-button", Labels.t("inbox.caseProp.confirmDiffApprove", "변경 차이 확인 후 재승인"));
            confirmBtn.className = "case-propose-confirm-diff-btn";
            Icons.slot(confirmBtn, "icon", Icons.CHECK);
            confirmBtn.addEventListener("click", evt -> {
                if (submitRef[0] != null) submitRef[0].accept(true, true);
            });
        };
        renderConflictPanel.run();

        submitRef[0] = (useEdits, confirmDiff) -> {
            if (base.targetAmbiguous && (targetCase$.getValue() == null || targetCase$.getValue().trim().isEmpty())) {
                errorAlert.textContent = Labels.t("inbox.caseProp.targetAmbiguous", "대상 케이스가 모호하거나 유효하지 않습니다. 승인 전에 대상을 선택하세요.");
                errorAlert.removeAttribute("hidden");
                editDetails.open = true;
                targetSel.focus();
                return;
            }
            errorAlert.setAttribute("hidden", "");
            host.draftProposalErrors.remove(cardKey);
            JSONObject ov = useEdits
                    ? buildAdmitOverrides(cardKey, base, confirmDiff)
                    : buildOriginalAcceptPayload(cardKey, base, confirmDiff);
            applyEditedBtn.setAttribute("disabled", "");
            Inbox.currentGateway.resolveCaseProposalWithResult(
                    caseId, id, base.approvalOption, host.currentSnapshotToken(), ov.toString(), raw -> {
                        applyEditedBtn.removeAttribute("disabled");
                        JSONObject res = null;
                        try {
                            JSONValue pv = raw == null ? null : JSONParser.parseStrict(raw);
                            res = pv == null ? null : pv.isObject();
                        } catch (Throwable ignored) {}
                        if (res != null && bool(res, "ok")) {
                            clearDrafts(cardKey);
                            host.expandedProposalEdits.remove(cardKey);
                            return;
                        }
                        String code = res == null ? "" : str(res, "code").trim();
                        String errMsg = res == null ? Labels.t("inbox.caseProp.resolveFailed", "요청 처리에 실패했습니다.") : str(res, "error").trim();
                        if ("proposal_target_changed".equals(code)) {
                            String nextSnap = str(res, "current_snapshot").trim();
                            if (!nextSnap.isEmpty()) {
                                host.draftProposalSnapshots.put(cardKey, nextSnap);
                                base.expectedSnapshot = nextSnap;
                            }
                            JSONObject nextCur = obj(res, "current_case");
                            if (nextCur != null) {
                                base.currentCase = nextCur;
                                renderBeforeAfter.run();
                            }
                            host.draftProposalConflicts.put(cardKey, res);
                            editDetails.open = true;
                            host.expandedProposalEdits.add(cardKey);
                            renderConflictPanel.run();
                            return;
                        }
                        if ("proposal_target_required".equals(code)) {
                            base.targetAmbiguous = true;
                            targetAlert.textContent = errMsg.isEmpty()
                                    ? Labels.t("inbox.caseProp.targetAmbiguous", "대상 케이스가 모호하거나 유효하지 않습니다. 승인 전에 대상을 선택하세요.")
                                    : errMsg;
                            targetAlert.removeAttribute("hidden");
                            targetSel.removeAttribute("hidden");
                            editDetails.open = true;
                            host.expandedProposalEdits.add(cardKey);
                            targetSel.focus();
                            return;
                        }
                        host.draftProposalErrors.put(cardKey, errMsg);
                        errorAlert.textContent = errMsg;
                        errorAlert.removeAttribute("hidden");
                        editDetails.open = true;
                        host.expandedProposalEdits.add(cardKey);
                    });
        };
        applyEditedBtn.addEventListener("click", evt -> submitRef[0].accept(true, false));
        base.triggerApproveEdited = () -> submitRef[0].accept(true, false);
        base.triggerApproveOriginal = () -> submitRef[0].accept(false, false);

        String[][] minPresets = new String[][]{
                {"45", Labels.t("inbox.caseProp.budgetPreset45m", "45분")},
                {"120", Labels.t("inbox.caseProp.budgetPreset2h", "2시간 (120분)")},
                {"240", Labels.t("inbox.caseProp.budgetPreset4h", "4시간 (240분)")},
                {"480", Labels.t("inbox.caseProp.budgetPreset8h", "8시간 (480분)")}
        };
        for (String[] preset : minPresets) {
            final String presetVal = preset[0];
            HTMLElement pBtn = add(presetBar, "button", preset[1]);
            pBtn.setAttribute("type", "button");
            pBtn.setAttribute("data-minutes", presetVal);
            pBtn.className = "case-budget-preset-btn";
            pBtn.addEventListener("click", evt -> minutes$.next(presetVal));
        }

        propBag.add(goal$.skip(1).subscribe(v -> {
            host.draftProposalGoals.put(cardKey, v == null ? "" : v);
            if (!programmaticUpdate[0]) editedSet(cardKey).add("goal");
        }));
        propBag.add(details$.skip(1).subscribe(v -> {
            host.draftProposalDetails.put(cardKey, v == null ? "" : v);
            if (!programmaticUpdate[0]) editedSet(cardKey).add("details");
        }));
        propBag.add(paths$.skip(1).subscribe(v -> {
            host.draftProposalPaths.put(cardKey, v == null ? "" : v);
            if (!programmaticUpdate[0]) editedSet(cardKey).add("paths");
        }));
        propBag.add(criteria$.skip(1).subscribe(v -> {
            host.draftProposalCriteria.put(cardKey, v == null ? "" : v);
            if (!programmaticUpdate[0]) editedSet(cardKey).add("criteria");
        }));
        propBag.add(checks$.skip(1).subscribe(v -> {
            host.draftProposalChecks.put(cardKey, v == null ? "" : v);
            if (!programmaticUpdate[0]) editedSet(cardKey).add("checks");
        }));
        propBag.add(seat$.skip(1).subscribe(v -> {
            host.draftProposalSeats.put(cardKey, v == null ? "" : v);
            if (!programmaticUpdate[0]) editedSet(cardKey).add("assigned_seat");
        }));
        propBag.add(minutes$.skip(1).subscribe(v -> {
            host.draftProposalMinutes.put(cardKey, v == null ? "" : v);
            if (!programmaticUpdate[0]) editedSet(cardKey).add("max_minutes");
        }));
        propBag.add(workspace$.skip(1).subscribe(v -> {
            host.draftProposalWorkspaces.put(cardKey, v == null ? "" : v.trim());
            if (!programmaticUpdate[0]) {
                editedSet(cardKey).add("workspace_id");
                applyDefaultsFromServer.run();
            }
        }));
        propBag.add(project$.skip(1).subscribe(v -> {
            host.draftProposalProjects.put(cardKey, v == null ? "" : v.trim());
            if (!programmaticUpdate[0]) {
                editedSet(cardKey).add("project_id");
                applyDefaultsFromServer.run();
            }
        }));
        propBag.add(branch$.skip(1).subscribe(v -> {
            host.draftProposalBranches.put(cardKey, v == null ? "" : v.trim());
            if (!programmaticUpdate[0]) editedSet(cardKey).add("target_branch");
        }));
        propBag.add(targetCase$.skip(1).subscribe(v -> {
            host.draftProposalTargetCases.put(cardKey, v == null ? "" : v.trim());
            if (!programmaticUpdate[0]) editedSet(cardKey).add("target_case_id");
        }));
        propBag.add(release$.skip(1).subscribe(rawRel -> {
            host.draftProposalReleases.put(cardKey, rawRel == null ? "" : rawRel.trim());
            if (!programmaticUpdate[0]) editedSet(cardKey).add("target_release_id");
        }));
        propBag.add(release$.combineLatestWith(autoMerge$, seat$, project$, minutes$, goal$, details$)
                .subscribe(ignore -> syncEditedBadge.run()));
        propBag.add(paths$.combineLatestWith(criteria$, checks$, branch$, workspace$, targetCase$)
                .subscribe(ignore -> syncEditedBadge.run()));

        Runnable resetAll = () -> {
            programmaticUpdate[0] = true;
            try {
                clearDrafts(cardKey);
                goal$.next(base.origGoal);
                details$.next(base.origDetails);
                paths$.next(base.origPaths);
                criteria$.next(base.origCriteria);
                checks$.next(base.origChecks);
                seat$.next(base.origSeat);
                minutes$.next(base.origMinutes > 0 ? String.valueOf(base.origMinutes) : "");
                workspace$.next(base.origWorkspace);
                project$.next(base.origProject);
                branch$.next(base.origBranch);
                targetCase$.next(base.origTargetCase);
                release$.next(base.defaultRelease);
                autoMerge$.next(base.defaultAutoMerge);
                clearDrafts(cardKey);
            } finally {
                programmaticUpdate[0] = false;
            }
            errorAlert.setAttribute("hidden", "");
            renderConflictPanel.run();
            syncEditedBadge.run();
        };

        resetBtn.addEventListener("click", evt -> resetAll.run());
        cancelBtn.addEventListener("click", evt -> {
            resetAll.run();
            editDetails.open = false;
            host.expandedProposalEdits.remove(cardKey);
        });
        editDetails.addEventListener("toggle", evt -> {
            if (editDetails.open) host.expandedProposalEdits.add(cardKey);
            else host.expandedProposalEdits.remove(cardKey);
        });
        c.appendChild(editDetails);
        return base;
    }

    private JSONObject buildOriginalAcceptPayload(String cardKey, ProposalBaseline base, boolean confirmDiff) {
        JSONObject ov = new JSONObject();
        String snap = host.draftProposalSnapshots.getOrDefault(cardKey, base.expectedSnapshot).trim();
        if (!snap.isEmpty()) ov.put("expected_snapshot", new JSONString(snap));
        if (confirmDiff) ov.put("confirm_diff", JSONBoolean.getInstance(true));
        return ov;
    }

    JSONObject buildAdmitOverrides(String cardKey, ProposalBaseline base) {
        return buildAdmitOverrides(cardKey, base, false);
    }

    JSONObject buildAdmitOverrides(String cardKey, ProposalBaseline base, boolean confirmDiff) {
        JSONObject ov = new JSONObject();
        String g = host.draftProposalGoals.getOrDefault(cardKey, base.origGoal).trim();
        String d = host.draftProposalDetails.getOrDefault(cardKey, base.origDetails).trim();
        String pa = host.draftProposalPaths.getOrDefault(cardKey, base.origPaths).trim();
        String cr = host.draftProposalCriteria.getOrDefault(cardKey, base.origCriteria).trim();
        String ch = host.draftProposalChecks.getOrDefault(cardKey, base.origChecks).trim();
        String s = host.draftProposalSeats.getOrDefault(cardKey, base.origSeat).trim();
        String mStr = host.draftProposalMinutes.getOrDefault(cardKey, base.origMinutes > 0 ? String.valueOf(base.origMinutes) : "").trim();
        String rel = (host.draftProposalReleases.containsKey(cardKey)
                ? host.draftProposalReleases.get(cardKey)
                : base.defaultRelease).trim();
        boolean autoMerge = host.draftProposalAutoMerge.containsKey(cardKey)
                ? host.draftProposalAutoMerge.get(cardKey)
                : base.defaultAutoMerge;
        String proj = host.draftProposalProjects.getOrDefault(cardKey, base.origProject).trim();
        String ws = host.draftProposalWorkspaces.getOrDefault(cardKey, base.origWorkspace).trim();
        String br = host.draftProposalBranches.getOrDefault(cardKey, base.origBranch).trim();
        String tc = host.draftProposalTargetCases.getOrDefault(cardKey, base.origTargetCase).trim();
        String snap = host.draftProposalSnapshots.getOrDefault(cardKey, base.expectedSnapshot).trim();

        if (!g.isEmpty() && !g.equals(base.origGoal.trim())) {
            ov.put("goal", new JSONString(g));
        }
        if (!d.isEmpty() && !d.equals(base.origDetails.trim())) {
            ov.put("details", new JSONString(d));
        }
        if (!pa.isEmpty() && !pa.equals(base.origPaths.trim())) {
            ov.put("paths", new JSONString(pa));
        }
        if (!cr.isEmpty() && !cr.equals(base.origCriteria.trim())) {
            ov.put("criteria", new JSONString(cr));
        }
        if (!ch.isEmpty() && !ch.equals(base.origChecks.trim())) {
            ov.put("checks", new JSONString(ch));
        }
        if (!s.isEmpty() && !s.equals(base.origSeat.trim())) {
            ov.put("assigned_seat", new JSONString(s));
        }
        if (!mStr.isEmpty()) {
            try {
                int mVal = Integer.parseInt(mStr);
                if (mVal > 0 && mVal != base.origMinutes) {
                    ov.put("max_minutes", new JSONNumber(mVal));
                }
            } catch (NumberFormatException ignored) {}
        }
        if (!ws.isEmpty() && !ws.equals(base.origWorkspace.trim())) {
            ov.put("workspace_id", new JSONString(ws));
        }
        if (!br.isEmpty() && !br.equals(base.origBranch.trim())) {
            ov.put("target_branch", new JSONString(br));
        }
        if (!tc.isEmpty() && !tc.equals(base.origTargetCase.trim())) {
            ov.put("target_case_id", new JSONString(tc));
        }
        if (!rel.isEmpty() && !rel.equals(base.origRelease.trim())) {
            ov.put("target_release_id", new JSONString(rel));
        } else if (rel.isEmpty() && host.draftProposalReleases.containsKey(cardKey)) {
            ov.put("target_release_id", new JSONString(""));
        }
        if (!rel.isEmpty() && autoMerge && autoMerge != base.origAutoMerge) {
            ov.put("auto_merge_on_verify", JSONBoolean.getInstance(true));
        } else if (!autoMerge && host.draftProposalAutoMerge.containsKey(cardKey)) {
            ov.put("auto_merge_on_verify", JSONBoolean.getInstance(false));
        }
        if (!proj.isEmpty() && !proj.equals(base.origProject.trim())) {
            ov.put("project_id", new JSONString(proj));
        }
        if (!snap.isEmpty()) {
            ov.put("expected_snapshot", new JSONString(snap));
        }
        if (confirmDiff) {
            ov.put("confirm_diff", JSONBoolean.getInstance(true));
        }
        return ov;
    }
}
