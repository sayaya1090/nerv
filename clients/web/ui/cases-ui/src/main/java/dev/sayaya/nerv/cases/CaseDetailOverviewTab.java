package dev.sayaya.nerv.cases;

import com.google.gwt.http.client.URL;
import com.google.gwt.json.client.JSONObject;
import com.google.gwt.json.client.JSONValue;
import dev.sayaya.nerv.bridge.Host;
import dev.sayaya.nerv.components.Labels;
import dev.sayaya.nerv.components.EntityLinks;
import dev.sayaya.nerv.components.SplitReview;
import dev.sayaya.nerv.components.Icons;
import dev.sayaya.nerv.components.RxBindings;
import dev.sayaya.nerv.components.SubscriptionBag;
import dev.sayaya.rx.subject.BehaviorSubject;
import elemental2.dom.DomGlobal;
import elemental2.dom.HTMLElement;

import java.util.List;

import static dev.sayaya.nerv.components.View.*;
import static dev.sayaya.nerv.cases.Cases.*;

/**
 * Renders the case detail overview tab (details, metrics, release/auto-merge options,
 * workspace assignment) and footer actions for {@link CaseDetailPanel}.
 */
final class CaseDetailOverviewTab {
    private CaseDetailOverviewTab() {}

    static void renderOverviewMetrics(Cases host, JSONObject payload, JSONObject row) {
        if (obj(row, "split") != null) new SplitReview(root(), obj(row, "split"), payload, false);
        String caseDetails = str(row, "details").trim();
        if (!caseDetails.isEmpty()) {
            HTMLElement detailsBox = add(root(), "div", "");
            detailsBox.className = "case-details-box";
            HTMLElement detailsHead = add(detailsBox, "div", "");
            detailsHead.className = "case-details-head";
            Icons.inline(detailsHead, Icons.FILE_LINES);
            add(detailsHead, "strong", Labels.t("cases.s198", "케이스 상세 요구사항"));
            HTMLElement detailsBody = add(detailsBox, "div", "");
            detailsBody.className = "case-details-body";
            renderMarkdown(detailsBody, caseDetails);
            boolean isLongDetails = caseDetails.length() > 220 || caseDetails.split("\n", -1).length > 4;
            if (isLongDetails) {
                detailsBody.classList.add("is-clamped");
                HTMLElement toggleBtn = add(detailsHead, "button", Labels.t("cases.detailsExpand", "펼치기"));
                toggleBtn.setAttribute("type", "button");
                toggleBtn.className = "case-details-toggle";
                toggleBtn.setAttribute("aria-expanded", "false");
                toggleBtn.addEventListener("click", evt -> {
                    boolean clamped = detailsBody.classList.toggle("is-clamped");
                    toggleBtn.textContent = clamped
                            ? Labels.t("cases.detailsExpand", "펼치기")
                            : Labels.t("cases.detailsCollapse", "접기");
                    toggleBtn.setAttribute("aria-expanded", clamped ? "false" : "true");
                });
            }
        }
        JSONObject audit = obj(row, "seat_recommendation");
        if (audit != null && !str(audit, "path").isEmpty()) {
            HTMLElement box = add(root(), "details", "");
            box.className = "case-details-box";
            String path = str(audit, "path");
            String required = str(audit, "required");
            String summary = Labels.t("cases.routing.title", "자동 추천 근거") + " · " +
                    Labels.t("cases.routing." + required, required) + " · " + Labels.t("cases.routing." + path, path);
            if (!str(audit, "selected").isEmpty()) summary += " · " + seatDisplayName(payload, str(audit, "selected"));
            add(box, "summary", summary);
            String reason = str(audit, "reason");
            if ("blocked".equals(path)) {
                box.setAttribute("open", "");
                add(box, "p", Labels.t("cases.routing.block." + required, reason));
            } else {
                add(box, "p", Labels.t("cases.routing." + reason, reason));
            }
            for (JSONValue item : values(audit, "candidates")) {
                JSONObject candidate = item.isObject();
                if (candidate == null) continue;
                String label = bool(candidate, "eligible") ? Labels.t("cases.routing.eligible", "적격") : Labels.t("cases.routing.excluded", "제외");
                String line = seatDisplayName(payload, str(candidate, "seat_id")) + " · " + label;
                for (String key : str(candidate, "reason").split("[+]")) line += " · " + Labels.t("cases.routing." + key, key);
                add(box, "p", line);
            }
        }
        HTMLElement metricsGrid = add(root(), "div", "");
        metricsGrid.className = "case-metrics-grid";
        JSONObject progress = row.get("progress") == null ? null : row.get("progress").isObject();
        if (progress != null && !str(progress, "state").isEmpty()) {
            String state = str(progress, "state");
            String label = Labels.t("cases.progress." + state, state);
            int pos = (int) num(row, "queue_position");
            field(metricsGrid, Labels.t("cases.progress", "진행 상황"), label + (pos > 0 ? " #" + pos : ""));
            for (String key : new String[]{"owner", "target", "reason", "next"}) {
                if ("target".equals(key) && bool(progress,"history") && !str(progress,key).isEmpty()) {
                    host.caseLink(metricsGrid,label + " · " + str(progress,key),str(progress,key));
                    continue;
                }
                if (!str(progress, key).isEmpty()) EntityLinks.fieldWithLinks(metricsGrid, Labels.t("cases.progress." + key, key), str(progress, key));
            }
        }
        List<JSONValue> dispatches = values(row,"dispatch_history");
        if (!dispatches.isEmpty()) {
            HTMLElement history = add(root(),"details","");
            history.className = "case-details-box";
            add(history,"summary",Labels.t("cases.dispatch.title","최근 실행 요청 이력"));
            for (JSONValue value : dispatches) {
                JSONObject d = value.isObject();
                if (d == null) continue;
                String source = str(d,"source"), phase = str(d,"phase");
                String line = str(d,"at") + " · " + Labels.t("cases.dispatch."+source,source)
                        + " · " + seatDisplayName(payload, str(d,"seat_id")) + " · " + Labels.t("cases.dispatch."+phase,phase);
                if (num(d,"position") > 0) line += " #" + (int) num(d,"position");
                line += " · " + str(d,"request_id");
                if (!str(d,"run_id").isEmpty()) line += " · " + str(d,"run_id");
                HTMLElement dispP = add(history, "p", "");
                dispP.style.overflowWrap = "anywhere";
                EntityLinks.appendTextWithLinks(dispP, line);
            }
        }
        String caseWsId = str(row, "workspace_id").trim();
        if (!caseWsId.isEmpty()) field(metricsGrid, Labels.t("cases.workspace", "워크스페이스"), caseWsId);
        if (!str(row,"project_id").isEmpty()) field(metricsGrid, Labels.t("menu.projects","프로젝트"), str(row,"project_id"));
        String srcRoutineId = str(row, "source_routine_id").trim();
        String srcRoutineTitle = str(row, "source_routine_title").trim();
        if (!srcRoutineId.isEmpty()) {
            HTMLElement rtRow = add(metricsGrid, "div", "");
            rtRow.className = "field";
            HTMLElement rtLbl = add(rtRow, "span", "");
            rtLbl.className = "field-label";
            Icons.inline(rtLbl, Icons.ARROWS_ROTATE);
            rtLbl.appendChild(DomGlobal.document.createTextNode(Labels.t("cases.sourceRoutineLabel", "원본 자율 루틴")));
            HTMLElement rtChips = add(rtRow, "div", "");
            rtChips.className = "case-assign-chips";
            HTMLElement rtChip = add(rtChips, "small", "");
            rtChip.id = "case-source-routine-badge";
            rtChip.className = "case-seat-pill clickable-pill routine-source-badge";
            rtChip.setAttribute("data-tone", "warn");
            rtChip.setAttribute("data-source-routine-id", srcRoutineId);
            rtChip.setAttribute("role", "link");
            rtChip.setAttribute("tabindex", "0");
            Icons.inline(rtChip, Icons.ARROWS_ROTATE);
            String rtLabel = srcRoutineTitle.isEmpty() ? srcRoutineId : (srcRoutineTitle + " (" + srcRoutineId + ")");
            add(rtChip, "span", rtLabel).className = "pill-text";
            rtChip.addEventListener("click", evt -> Cases.currentGateway.go("/work/routines"));
            rtChip.addEventListener("keydown", evt -> {
                elemental2.dom.KeyboardEvent ke = jsinterop.base.Js.uncheckedCast(evt);
                if ("Enter".equals(ke.key) || " ".equals(ke.key)) {
                    evt.preventDefault();
                    Cases.currentGateway.go("/work/routines");
                }
            });
        }
        String targetRelId = str(row, "target_release_id").trim();
        boolean autoMergeOnVerify = bool(row, "auto_merge_on_verify");
        if (!targetRelId.isEmpty() || autoMergeOnVerify) {
            HTMLElement relRow = add(metricsGrid, "div", "");
            relRow.className = "field";
            HTMLElement relLbl = add(relRow, "span", "");
            relLbl.className = "field-label";
            Icons.inline(relLbl, Icons.ROCKET_SOLID);
            relLbl.appendChild(DomGlobal.document.createTextNode(Labels.t("cases.targetReleaseBadge", "릴리즈·자동 Merge")));
            HTMLElement relChips = add(relRow, "div", "");
            relChips.className = "case-assign-chips";
            if (!targetRelId.isEmpty()) {
                HTMLElement relChip = add(relChips, "small", "");
                relChip.id = "case-target-release-badge";
                relChip.className = "case-seat-pill clickable-pill";
                relChip.setAttribute("data-tone", "active");
                relChip.setAttribute("role", "link");
                relChip.setAttribute("tabindex", "0");
                Icons.inline(relChip, Icons.ROCKET_SOLID);
                add(relChip, "span", targetRelId).className = "pill-text";
                relChip.title = targetRelId;
                final String linkedRelId = targetRelId;
                relChip.addEventListener("click", evt -> Cases.currentGateway.go("/releases/" + URL.encodePathSegment(linkedRelId)));
            }
            if (autoMergeOnVerify) {
                HTMLElement amChip = add(relChips, "small", "");
                amChip.id = "case-auto-merge-badge";
                amChip.className = "case-seat-pill";
                amChip.setAttribute("data-tone", "success");
                Icons.inline(amChip, Icons.CODE_BRANCH);
                add(amChip, "span", Labels.t("cases.autoMergeEnabledBadge", "검증 후 자동 Merge")).className = "pill-text";
            }
        }
        String detailAssignedSeat = str(row, "assigned_seat");
        String detailAssignedSess = str(row, "assigned_session");
        if (!detailAssignedSeat.isEmpty()) {
            HTMLElement assignRow = add(metricsGrid, "div", "");
            assignRow.className = "field";
            HTMLElement lbl = add(assignRow, "span", "");
            lbl.className = "field-label";
            Icons.inline(lbl, Icons.USERS);
            lbl.appendChild(DomGlobal.document.createTextNode(Labels.t("cases.s189", "컴패니언")));
            HTMLElement chips = add(assignRow, "div", "");
            chips.className = "case-assign-chips";
            HTMLElement seatChip = add(chips, "small", "");
            seatChip.className = "case-seat-pill clickable-pill";
            seatChip.setAttribute("data-tone", "neutral");
            seatChip.setAttribute("role", "link");
            seatChip.setAttribute("tabindex", "0");
            Icons.inline(seatChip, Icons.USERS);
            add(seatChip, "span", seatDisplayName(payload, detailAssignedSeat)).className = "pill-text";
            seatChip.title = detailAssignedSeat;
            final String targetSeatId = detailAssignedSeat;
            seatChip.addEventListener("click", evt -> Cases.currentGateway.go("/companions/" + URL.encodePathSegment(targetSeatId)));
            if (!detailAssignedSess.isEmpty()) {
                host.appendSessionBadge(chips, detailAssignedSeat, detailAssignedSess, str(row, "goal"));
                assignRow.setAttribute("data-session-id", detailAssignedSess);
            }
        }
        host.populateCaseMetrics(metricsGrid, row, true);
        fieldWithIcon(metricsGrid, Labels.t("cases.s014", "증거 확보"), bool(row, "evidence_secured") ? Labels.t("cases.s015", "확보") : Labels.t("cases.s016", "대기"), Icons.FILE_LINES);
        String pactId = str(row, "pact_id");
        if (!pactId.isEmpty()) fieldWithIcon(metricsGrid, Labels.t("cases.s017", "실행 계획"), pactId, Icons.CODE_BRANCH);
        for (JSONValue gt : values(row, "gate_tasks")) {
            JSONObject task = gt.isObject();
            String ver = str(task, "producer_delegate") + " → " + str(task, "verifier_delegate");
            String status = bool(task, "passed") ? Labels.t("cases.s018", "검증 통과") : Labels.t("cases.s019", "실패");
            field(root(), Labels.t("cases.s020", "작업 ") + str(task, "task_id"), status + " (" + ver + ")");
        }
        for (JSONValue item : values(row, "decisions")) {
            JSONObject dec = item.isObject();
            if (dec != null) fieldMarkdown(root(), Labels.t("cases.s021", "결정 요청"), str(dec, "headline"));
        }
        if (!bool(row, "aborted") && (Cases.currentGateway.canManage() || Cases.currentGateway.canOperate())) {
            HTMLElement roBox = add(root(), "div", "");
            roBox.id = "case-release-options-box";
            roBox.className = "case-workspace-assign-box case-release-options-box";
            HTMLElement roRow = add(roBox, "div", "");
            roRow.className = "case-workspace-assign-row case-release-options-row";
            HTMLElement relSelect = add(roRow, "md-outlined-select", "");
            relSelect.id = "case-target-release-select";
            relSelect.setAttribute("label", Labels.t("cases.targetReleaseLabel", "대상 릴리즈 자동 편입 (선택)"));
            appendSelectOption(relSelect, "", Labels.t("cases.targetReleaseNone", "없음 (일반 케이스)"), targetRelId.isEmpty());
            boolean matchedCurrent = targetRelId.isEmpty();
            for (JSONValue rv : values(payload, "active_releases")) {
                JSONObject rel = rv.isObject();
                if (rel == null) continue;
                String rid = str(rel, "release_id").trim();
                if (rid.isEmpty()) continue;
                String ver = str(rel, "version").trim();
                String title = str(rel, "title").trim();
                String label = ver.isEmpty() ? rid : (ver + " · " + (title.isEmpty() ? rid : title));
                boolean isSel = rid.equals(targetRelId);
                if (isSel) matchedCurrent = true;
                appendSelectOption(relSelect, rid, label, isSel);
            }
            if (!matchedCurrent && !targetRelId.isEmpty()) {
                appendSelectOption(relSelect, targetRelId, targetRelId, true);
            }
            setFieldValue(relSelect, targetRelId);
            HTMLElement amWrap = add(roRow, "label", "");
            amWrap.className = "case-auto-merge-toggle is-compact" + (autoMergeOnVerify ? " is-active" : "");
            HTMLElement amLead = add(amWrap, "span", "");
            amLead.className = "case-auto-merge-lead";
            Icons.inline(amLead, Icons.CODE_BRANCH);
            add(amLead, "span", Labels.t("cases.autoMergeOnVerifyLabel", "검증 완료 시 PR 자동 Merge"));
            HTMLElement amSwitch = add(amWrap, "md-switch", "");
            amSwitch.id = "case-auto-merge-checkbox";
            amSwitch.setAttribute("icons", "");
            amSwitch.setAttribute("aria-label", Labels.t("cases.autoMergeOnVerifyLabel", "검증 완료 시 PR 자동 Merge"));
            SubscriptionBag detailRelBag = SubscriptionBag.forCurrentPage();
            BehaviorSubject<String> detailRelease$ = BehaviorSubject.behavior(targetRelId);
            BehaviorSubject<Boolean> detailAutoMerge$ = BehaviorSubject.behavior(!targetRelId.isEmpty() && autoMergeOnVerify);
            detailRelBag.add(RxBindings.bindReleaseAutoMergeGuard(
                    relSelect, amSwitch, amWrap, null,
                    Labels.t("cases.autoMergeRequiresReleaseHint", "대상 릴리즈를 선택하면 활성화됩니다 (미지정 시 main 직접 자동 머지 방지)."),
                    detailRelease$, detailAutoMerge$, null));
            final String targetCaseIdForRel = str(row, "case_id");
            HTMLElement saveRelBtn = actionWithIcon(roRow, Labels.t("cases.releaseOptionsSave", "옵션 저장"), () -> {
                String chosenRel = fieldValue(relSelect).trim();
                Cases.currentGateway.updateCaseReleaseOptions(targetCaseIdForRel, chosenRel, !chosenRel.isEmpty() && CaseCreateForm.isSwitchSelected(amSwitch));
            }, false, Icons.CHECK, false);
            saveRelBtn.id = "case-release-options-save-btn";
        }
        if (caseWsId.isEmpty() && Cases.currentGateway.canManage() && bool(payload, "can_assign_case_workspace")) {
            List<JSONValue> wsItems = values(payload, "workspaces");
            if (!wsItems.isEmpty()) {
                HTMLElement wsBox = add(root(), "div", "");
                wsBox.id = "case-assign-workspace-box";
                wsBox.className = "case-workspace-assign-box";
                HTMLElement wsHint = add(wsBox, "p", Labels.t("cases.workspaceUnassignedHint",
                        "워크스페이스가 미지정된 케이스입니다. 워크스페이스에 할당하면 해당 워크스페이스의 케이스 목록과 릴리즈에 포함할 수 있습니다."));
                wsHint.className = "case-workspace-assign-hint";
                HTMLElement wsRow = add(wsBox, "div", "");
                wsRow.className = "case-workspace-assign-row";
                HTMLElement wsSelect = add(wsRow, "md-outlined-select", "");
                wsSelect.id = "case-assign-workspace-select";
                wsSelect.setAttribute("label", Labels.t("cases.workspace", "워크스페이스"));
                boolean first = true;
                for (JSONValue val : wsItems) {
                    JSONObject wsObj = val.isObject();
                    if (wsObj == null) continue;
                    String optId = str(wsObj, "workspace_id").trim();
                    if (optId.isEmpty()) continue;
                    String optName = str(wsObj, "name").trim();
                    String optLabel = (!optName.isEmpty() && !optName.equals(optId)) ? (optName + " (" + optId + ")") : optId;
                    appendSelectOption(wsSelect, optId, optLabel, first);
                    first = false;
                }
                final String targetCaseId = str(row, "id");
                HTMLElement assignBtn = actionWithIcon(wsRow, Labels.t("cases.assignWorkspace", "워크스페이스 할당"), () -> {
                    String selectedWs = fieldValue(wsSelect).trim();
                    if (!selectedWs.isEmpty()) Cases.currentGateway.assignCaseWorkspace(targetCaseId, selectedWs);
                }, true, Icons.CHECK, false);
                assignBtn.id = "case-assign-workspace-btn";
            }
        }
    }

    static void renderDetailActions(String id, JSONObject row) {
        HTMLElement detailActions = add(root(), "footer", "");
        detailActions.className = "case-detail-footer";
        HTMLElement backBtn = actionWithIcon(detailActions, Labels.t("cases.s022", "목록으로"), () -> Cases.currentGateway.go("/work"), false, Icons.ARROW_LEFT, false);
        backBtn.classList.add("case-detail-back-btn");
        boolean isArchived = bool(row, "archived");
        List<JSONValue> wikiTargets = values(row, "wiki_targets");
        boolean canPublishWiki = bool(row, "can_publish_wiki") || !wikiTargets.isEmpty();
        boolean hasReports = bool(row, "can_export_retro") || canPublishWiki;
        boolean canArchive = Cases.currentGateway.canOperate() && (isArchived || bool(row, "can_archive"));
        if (!hasReports && !canArchive) return;
        HTMLElement reports = add(detailActions, "div", "");
        reports.className = "case-report-actions";
        if (canArchive) {
            HTMLElement archBtn = actionWithIcon(reports,
                    isArchived ? Labels.t("cases.unarchive", "아카이브 해제") : Labels.t("cases.archive", "아카이브"),
                    () -> Cases.currentGateway.archiveCase(id, !isArchived),
                    false,
                    isArchived ? Icons.ROTATE_LEFT : Icons.BOX_ARCHIVE,
                    false);
            archBtn.classList.add(isArchived ? "unarchive-case-btn" : "archive-case-btn");
        }
        if (bool(row, "can_export_retro")) {
            actionWithIcon(reports, Labels.t("cases.s069", "보고서 발행 (Obsidian)"),
                    () -> Cases.currentGateway.publishCaseReport(id, "obsidian", ""), false, Icons.FILE_LINES, false);
        }
        if (!wikiTargets.isEmpty()) {
            for (JSONValue itemVal : wikiTargets) {
                JSONObject item = itemVal != null ? itemVal.isObject() : null;
                if (item == null) continue;
                String provider = str(item, "provider").trim();
                if (provider.isEmpty()) provider = "wiki";
                String connector = str(item, "connector").trim();
                if (connector.isEmpty()) connector = str(item, "name").trim();
                String targetLabel = str(item, "label").trim();
                if (targetLabel.isEmpty()) targetLabel = str(item, "display_name").trim();
                if (targetLabel.isEmpty()) targetLabel = !connector.isEmpty() ? connector : provider;
                final String pubProvider = provider;
                final String pubConnector = connector;
                HTMLElement wikiBtn = actionWithIcon(reports,
                        Labels.t("cases.publishWikiWithLabel", "보고서 발행 ({0})", targetLabel),
                        () -> Cases.currentGateway.publishCaseReport(id, pubProvider, pubConnector),
                        false, Icons.EXTERNAL_LINK, false);
                wikiBtn.classList.add("publish-wiki-report-btn");
                wikiBtn.setAttribute("data-wiki-provider", pubProvider);
                if (!pubConnector.isEmpty()) wikiBtn.setAttribute("data-wiki-connector", pubConnector);
            }
        } else if (bool(row, "can_publish_wiki")) {
            String provider = str(row, "wiki_provider").trim();
            if (provider.isEmpty()) provider = "wiki";
            String connector = str(row, "wiki_connector").trim();
            String targetLabel = str(row, "wiki_label").trim();
            String btnLabel = targetLabel.isEmpty()
                    ? Labels.t("cases.s079", "보고서 발행 (위키)")
                    : Labels.t("cases.publishWikiWithLabel", "보고서 발행 ({0})", targetLabel);
            final String pubProvider = provider;
            final String pubConnector = connector;
            HTMLElement wikiBtn = actionWithIcon(reports, btnLabel,
                    () -> Cases.currentGateway.publishCaseReport(id, pubProvider, pubConnector),
                    false, Icons.EXTERNAL_LINK, false);
            wikiBtn.classList.add("publish-wiki-report-btn");
            wikiBtn.setAttribute("data-wiki-provider", pubProvider);
            if (!pubConnector.isEmpty()) wikiBtn.setAttribute("data-wiki-connector", pubConnector);
        }
    }
}
