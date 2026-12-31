package dev.sayaya.nerv.inbox;

import dev.sayaya.nerv.components.Icons;
import dev.sayaya.nerv.components.Labels;
import dev.sayaya.nerv.components.RxBindings;
import dev.sayaya.nerv.components.RxHost;
import dev.sayaya.nerv.components.SessionSuggestBox;
import dev.sayaya.nerv.components.SubscriptionBag;
import dev.sayaya.rx.Observable;
import dev.sayaya.rx.subject.BehaviorSubject;
import dev.sayaya.rx.subject.Subject;

import com.google.gwt.core.client.EntryPoint;
import com.google.gwt.http.client.URL;
import com.google.gwt.json.client.JSONObject;
import com.google.gwt.json.client.JSONValue;
import dev.sayaya.nerv.bridge.Host;
import elemental2.core.JsDate;
import elemental2.dom.DomGlobal;
import elemental2.dom.Element;
import elemental2.dom.HTMLDetailsElement;
import elemental2.dom.HTMLElement;
import elemental2.dom.KeyboardEvent;
import jsinterop.base.Js;

import java.util.ArrayList;
import java.util.HashMap;
import java.util.HashSet;
import java.util.LinkedHashSet;
import java.util.List;
import java.util.Map;
import java.util.Set;
import java.util.function.Consumer;

import static dev.sayaya.nerv.components.View.*;

import static dev.sayaya.nerv.inbox.Inbox.*;

final class InboxProposalEditor {
    static final class ProposalBaseline {
        String origGoal = "";
        String origDetails = "";
        String origSeat = "";
        int origMinutes = 0;
        String origRelease = "";
        boolean origAutoMerge = false;
        String defaultRelease = "";
        boolean defaultAutoMerge = false;
        String origProject = "";
    }

    private final Inbox host;

    InboxProposalEditor(Inbox host) {
        this.host = host;
    }

    ProposalBaseline render(HTMLElement c, JSONObject payload, JSONObject row, String id, String caseId, String cardKey) {
        ProposalBaseline base = new ProposalBaseline();
            JSONObject draftsMap = obj(payload, "proposal_drafts");
            JSONObject draftObj = draftsMap != null ? obj(draftsMap, id) : null;
            JSONObject propGoalsMap = obj(payload, "case_goals");
            JSONObject propSpec = obj(row, "case_proposal");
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
            base.origGoal = draftObj != null && !str(draftObj, "goal").isEmpty()
                    ? str(draftObj, "goal")
                    : (propGoalsMap != null ? str(propGoalsMap, caseId) : "");
            base.origDetails = draftObj != null ? str(draftObj, "details") : "";
            base.origSeat = draftObj != null && !str(draftObj, "assigned_seat").isEmpty()
                    ? str(draftObj, "assigned_seat")
                    : (propSpec != null ? str(propSpec, "suggested_seat") : "");
            base.origMinutes = draftObj != null ? InboxDecisionContextRenderer.jsonInt(draftObj, "max_minutes") : 0;
            base.origRelease = draftObj != null ? str(draftObj, "target_release_id") : "";
            base.origAutoMerge = draftObj != null && bool(draftObj, "auto_merge_on_verify");
            base.origProject = draftObj != null ? str(draftObj, "project_id") : "";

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
            base.defaultRelease = !base.origRelease.trim().isEmpty()
                    ? base.origRelease.trim()
                    : firstActiveRelId;
            base.defaultAutoMerge = !base.defaultRelease.isEmpty()
                    && (base.origRelease.trim().isEmpty() || base.origAutoMerge);

            String curGoal = host.draftProposalGoals.getOrDefault(cardKey, base.origGoal);
            String curDetails = host.draftProposalDetails.getOrDefault(cardKey, base.origDetails);
            String curSeat = host.draftProposalSeats.getOrDefault(cardKey, base.origSeat);
            String curMinutes = host.draftProposalMinutes.getOrDefault(cardKey, base.origMinutes > 0 ? String.valueOf(base.origMinutes) : "");
            String curRelease = host.draftProposalReleases.containsKey(cardKey)
                    ? host.draftProposalReleases.get(cardKey)
                    : base.defaultRelease;
            boolean curAutoMerge = host.draftProposalAutoMerge.containsKey(cardKey)
                    ? host.draftProposalAutoMerge.get(cardKey)
                    : base.defaultAutoMerge;
            String curProject = host.draftProposalProjects.getOrDefault(cardKey, base.origProject);

            HTMLDetailsElement editDetails = (HTMLDetailsElement) DomGlobal.document.createElement("details");
            editDetails.className = "doc-reader case-proposal-edit-details";
            if (host.expandedProposalEdits.contains(cardKey)) editDetails.open = true;
            HTMLElement editSum = add(editDetails, "summary", "");
            Icons.inline(editSum, Icons.FILE_LINES);
            add(editSum, "span", Labels.t("inbox.caseProp.editSummary", "제안 내용 수정 후 승인"));
            HTMLElement summaryChips = add(editSum, "span", "");
            summaryChips.className = "case-proposal-summary";

            HTMLElement form = add(editDetails, "div", "");
            form.className = "case-proposal-edit-form";

            HTMLElement goalIn = add(form, "md-outlined-text-field", "");
            goalIn.className = "case-propose-edit-goal";
            goalIn.setAttribute("label", Labels.t("inbox.caseProp.goal", "케이스 목표"));
            setFieldValue(goalIn, curGoal);

            HTMLElement detailsIn = add(form, "md-outlined-text-field", "");
            detailsIn.className = "case-propose-edit-details";
            detailsIn.setAttribute("type", "textarea");
            detailsIn.setAttribute("rows", "4");
            detailsIn.setAttribute("label", Labels.t("inbox.caseProp.details", "상세 지시사항"));
            setFieldValue(detailsIn, curDetails);

            HTMLElement rowGrid = add(form, "div", "");
            rowGrid.className = "case-proposal-edit-row";

            HTMLElement seatSel = (HTMLElement) DomGlobal.document.createElement("md-outlined-select");
            seatSel.className = "case-propose-edit-seat";
            seatSel.setAttribute("label", Labels.t("inbox.caseProp.seat", "컴패니언"));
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
            com.google.gwt.json.client.JSONArray availArr = new com.google.gwt.json.client.JSONArray();
            for (String sId : seatChoices) {
                availArr.set(availArr.size(), new com.google.gwt.json.client.JSONString(sId));
            }
            List<String> sortedRest = new ArrayList<>(seatChoices);
            try {
                String sortedRaw = Inbox.currentGateway.sortCompanionIds(inboxZone, inboxWs, availArr.toString());
                JSONValue parsed = sortedRaw == null ? null : com.google.gwt.json.client.JSONParser.parseStrict(sortedRaw);
                com.google.gwt.json.client.JSONArray sArr = parsed == null ? null : parsed.isArray();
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
            java.util.Map<String, String> projectNameById = new java.util.LinkedHashMap<>();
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
            form.appendChild(projSel);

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
            java.util.Map<String, String> releaseDisplayById = new java.util.LinkedHashMap<>();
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
            SubscriptionBag propBag = SubscriptionBag.forCurrentPage();
            BehaviorSubject<String> goal$ = BehaviorSubject.behavior(curGoal);
            BehaviorSubject<String> details$ = BehaviorSubject.behavior(curDetails);
            BehaviorSubject<String> seat$ = BehaviorSubject.behavior(curSeat);
            BehaviorSubject<String> minutes$ = BehaviorSubject.behavior(curMinutes);
            BehaviorSubject<String> project$ = BehaviorSubject.behavior(curProject);
            BehaviorSubject<String> release$ = BehaviorSubject.behavior(curRelease);
            BehaviorSubject<Boolean> autoMerge$ = BehaviorSubject.behavior(!curRelease.isEmpty() && curAutoMerge);

            propBag.add(RxBindings.bindTextField(goalIn, goal$));
            propBag.add(RxBindings.bindTextField(detailsIn, details$));
            propBag.add(RxBindings.bindSelect(seatSel, seat$));
            propBag.add(RxBindings.bindTextField(minIn, minutes$));
            propBag.add(RxBindings.bindSelect(projSel, project$));
            propBag.add(RxBindings.bindReleaseAutoMergeGuard(
                    relSel, autoMergeSwitch, autoMergeWrap, autoMergeHint,
                    Labels.t("inbox.caseProp.autoMergeRequiresReleaseHint", "대상 릴리즈를 선택하면 활성화됩니다 (미지정 시 main 직접 자동 머지 방지)."),
                    release$, autoMerge$, () -> {
                        String r = release$.getValue() == null ? "" : release$.getValue().trim();
                        host.draftProposalAutoMerge.put(cardKey, !r.isEmpty() && Boolean.TRUE.equals(autoMerge$.getValue()));
                    }));

            HTMLElement editActions = add(form, "div", "");
            editActions.className = "case-proposal-edit-actions";
            HTMLElement resetBtn = add(editActions, "md-text-button", Labels.t("inbox.caseProp.reset", "원본으로 되돌리기"));
            resetBtn.className = "case-propose-edit-reset";

            Runnable syncEditedBadge = () -> {
                String g = (goal$.getValue() == null ? "" : goal$.getValue()).trim();
                String d = (details$.getValue() == null ? "" : details$.getValue()).trim();
                String s = (seat$.getValue() == null ? "" : seat$.getValue()).trim();
                String mStr = (minutes$.getValue() == null ? "" : minutes$.getValue()).trim();
                String origMStr = base.origMinutes > 0 ? String.valueOf(base.origMinutes) : "";
                String r = (release$.getValue() == null ? "" : release$.getValue()).trim();
                boolean am = !r.isEmpty() && Boolean.TRUE.equals(autoMerge$.getValue());
                String p = (project$.getValue() == null ? "" : project$.getValue()).trim();
                boolean dirty = !g.equals(base.origGoal.trim())
                        || !d.equals(base.origDetails.trim())
                        || !s.equals(base.origSeat.trim())
                        || !mStr.equals(origMStr)
                        || !r.equals(base.defaultRelease)
                        || am != base.defaultAutoMerge
                        || !p.equals(base.origProject.trim());
                if (dirty) {
                    resetBtn.removeAttribute("hidden");
                } else {
                    resetBtn.setAttribute("hidden", "");
                }

                // Render actual applied configuration chips in <summary> (release & auto-merge first; omit goal).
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
            };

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

            propBag.add(goal$.skip(1).subscribe(v -> host.draftProposalGoals.put(cardKey, v == null ? "" : v)));
            propBag.add(details$.skip(1).subscribe(v -> host.draftProposalDetails.put(cardKey, v == null ? "" : v)));
            propBag.add(seat$.skip(1).subscribe(v -> host.draftProposalSeats.put(cardKey, v == null ? "" : v)));
            propBag.add(minutes$.skip(1).subscribe(v -> host.draftProposalMinutes.put(cardKey, v == null ? "" : v)));
            propBag.add(project$.skip(1).subscribe(v -> host.draftProposalProjects.put(cardKey, v == null ? "" : v)));

            propBag.add(release$.skip(1).subscribe(rawRel -> host.draftProposalReleases.put(cardKey, rawRel == null ? "" : rawRel.trim())));
            propBag.add(release$.combineLatestWith(autoMerge$, seat$, project$, minutes$, goal$, details$)
                    .subscribe(ignore -> syncEditedBadge.run()));

            resetBtn.addEventListener("click", evt -> {
                host.draftProposalGoals.remove(cardKey);
                host.draftProposalDetails.remove(cardKey);
                host.draftProposalSeats.remove(cardKey);
                host.draftProposalMinutes.remove(cardKey);
                host.draftProposalReleases.remove(cardKey);
                host.draftProposalAutoMerge.remove(cardKey);
                host.draftProposalProjects.remove(cardKey);
                goal$.next(base.origGoal);
                details$.next(base.origDetails);
                seat$.next(base.origSeat);
                minutes$.next(base.origMinutes > 0 ? String.valueOf(base.origMinutes) : "");
                project$.next(base.origProject);
                release$.next(base.defaultRelease);
                autoMerge$.next(base.defaultAutoMerge);
                host.draftProposalGoals.remove(cardKey);
                host.draftProposalDetails.remove(cardKey);
                host.draftProposalSeats.remove(cardKey);
                host.draftProposalMinutes.remove(cardKey);
                host.draftProposalReleases.remove(cardKey);
                host.draftProposalAutoMerge.remove(cardKey);
                host.draftProposalProjects.remove(cardKey);
            });
            editDetails.addEventListener("toggle", evt -> {
                if (editDetails.open) host.expandedProposalEdits.add(cardKey);
                else host.expandedProposalEdits.remove(cardKey);
            });
            c.appendChild(editDetails);
        return base;
    }

    JSONObject buildAdmitOverrides(String cardKey, ProposalBaseline base) {
        JSONObject ov = new JSONObject();
        String g = host.draftProposalGoals.getOrDefault(cardKey, base.origGoal).trim();
        String d = host.draftProposalDetails.getOrDefault(cardKey, base.origDetails).trim();
        String s = host.draftProposalSeats.getOrDefault(cardKey, base.origSeat).trim();
        String mStr = host.draftProposalMinutes.getOrDefault(cardKey, base.origMinutes > 0 ? String.valueOf(base.origMinutes) : "").trim();
        String rel = (host.draftProposalReleases.containsKey(cardKey)
                ? host.draftProposalReleases.get(cardKey)
                : base.defaultRelease).trim();
        boolean autoMerge = host.draftProposalAutoMerge.containsKey(cardKey)
                ? host.draftProposalAutoMerge.get(cardKey)
                : base.defaultAutoMerge;
        String proj = host.draftProposalProjects.getOrDefault(cardKey, base.origProject).trim();
        if (!g.isEmpty() && !g.equals(base.origGoal.trim())) {
            ov.put("goal", new com.google.gwt.json.client.JSONString(g));
        }
        if (!d.isEmpty() && !d.equals(base.origDetails.trim())) {
            ov.put("details", new com.google.gwt.json.client.JSONString(d));
        }
        if (!s.isEmpty() && !s.equals(base.origSeat.trim())) {
            ov.put("assigned_seat", new com.google.gwt.json.client.JSONString(s));
        }
        if (!mStr.isEmpty()) {
            try {
                int mVal = Integer.parseInt(mStr);
                if (mVal > 0 && mVal != base.origMinutes) {
                    ov.put("max_minutes", new com.google.gwt.json.client.JSONNumber(mVal));
                }
            } catch (NumberFormatException ignored) {}
        }
        if (!rel.isEmpty() && !rel.equals(base.origRelease.trim())) {
            ov.put("target_release_id", new com.google.gwt.json.client.JSONString(rel));
        } else if (rel.isEmpty() && host.draftProposalReleases.containsKey(cardKey)) {
            ov.put("target_release_id", new com.google.gwt.json.client.JSONString(""));
        }
        if (!rel.isEmpty() && autoMerge && autoMerge != base.origAutoMerge) {
            ov.put("auto_merge_on_verify", com.google.gwt.json.client.JSONBoolean.getInstance(true));
        } else if (!autoMerge && host.draftProposalAutoMerge.containsKey(cardKey)) {
            ov.put("auto_merge_on_verify", com.google.gwt.json.client.JSONBoolean.getInstance(false));
        }
        if (!proj.isEmpty() && !proj.equals(base.origProject.trim())) {
            ov.put("project_id", new com.google.gwt.json.client.JSONString(proj));
        }
        return ov;
    }
}
