package dev.sayaya.nerv.releases;

import dev.sayaya.nerv.components.EntityLinks;
import dev.sayaya.nerv.components.Icons;
import dev.sayaya.nerv.components.Labels;

import com.google.gwt.core.client.EntryPoint;
import com.google.gwt.http.client.URL;
import com.google.gwt.json.client.JSONObject;
import com.google.gwt.json.client.JSONArray;
import com.google.gwt.json.client.JSONValue;
import com.google.gwt.storage.client.Storage;
import dev.sayaya.nerv.bridge.Host;
import dev.sayaya.nerv.bridge.MilestoneMode;
import dev.sayaya.nerv.bridge.MilestoneStatus;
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


final class MilestoneKanban {
    final Releases host;
    final MilestoneDetailModal detailModal;

    MilestoneKanban(Releases host, MilestoneDetailModal detailModal) {
        this.host = host;
        this.detailModal = detailModal;
    }

    static boolean recoveryOnly(JSONObject m) {
        return bool(m, "recovery_only") && obj(m, "publication_scope") == null;
    }

    static String recoveryLabel() {
        return Labels.t("releases.ms.recoveryOnly", "복구 경로만 검증 · 중단 중 게시 미검증");
    }

    static boolean offline(JSONObject m) {
        JSONObject scope = obj(m, "publication_scope");
        return scope != null && "offline_call".equals(str(scope, "kind"));
    }

    static JSONObject publication(JSONObject rel) {
        JSONObject policy = rel == null ? null : obj(rel, "release_policy");
        return policy == null ? null : obj(policy, "publication");
    }

    static void renderVerification(HTMLElement parent, JSONObject m, JSONObject rel) {
        if ("out-of-band-deploy".equals(str(m, "milestone_id")) && MilestoneMode.AGENT_AUTO.matches(str(m, "mode"))) {
            JSONObject target = publication(rel);
            String method = target == null ? "" : str(target, "method");
            if (method.isEmpty()) method = target == null && rel != null && obj(rel, "release_policy") != null ? "unsupported" : "pages";
            add(parent, "div", recoveryOnly(m) ? recoveryLabel() : offline(m) ? Labels.t("releases.ms.offline", "격리 호출만 검증 · 원격 접속·인증·게시 미검증") : Labels.t("releases.ms.pages", "중단 중 실제 게시 증빙 필요"))
                    .setAttribute("data-publication-kind", recoveryOnly(m) ? "recovery_only" : offline(m) ? "offline_call" : method);
        }
        JSONObject hold = obj(m, "verification_hold");
        if (MilestoneStatus.BLOCKED.matches(str(m, "status")) && hold != null) {
            HTMLElement box = add(parent, "div", Labels.t("releases.ms.blocked", "증빙 보류"));
            box.setAttribute("data-verification-hold", "true");
            box.className = "ms-failure-summary";
            List<String> missing = new ArrayList<>();
            for (JSONValue id : values(hold, "missing")) {
                if (id.isString() != null) missing.add(id.isString().stringValue());
            }
            field(box, Labels.t("releases.ms.missing", "미확인 항목"), String.join(", ", missing));
            field(box, Labels.t("releases.ms.reason", "보류 사유"), str(hold, "reason"));
            field(box, Labels.t("releases.ms.needed", "필요 증빙"), str(hold, "needed"));
            field(box, Labels.t("releases.ms.holdOwner", "담당자"), str(hold, "owner"));
            field(box, Labels.t("releases.ms.resume", "재개 방법"), str(hold, "resume"));
            return;
        }
        String recovery = str(m, "verification_recovery").trim();
        if (!recovery.isEmpty()) {
            HTMLElement warning = add(parent, "div", recovery);
            warning.className = "ms-failure-summary";
            warning.setAttribute("data-verification-recovery", "true");
            return;
        }
        String kind = str(m, "completion_kind");
        String status = str(m, "status");
        if (!"passed".equals(status) && !"waived".equals(status)) {
            add(parent, "span", Labels.t("releases.ms.agentAutoBadge", "에이전트 자동")).className = "badge active";
            return;
        }
        String label = "waived".equals(status) ? Labels.t("releases.ms.waivedCompletion", "승인 면제")
                : "agent".equals(kind) ? Labels.t("releases.ms.agentCompletion", "자동 검증 통과")
                : "manual".equals(kind) ? Labels.t("releases.ms.manualCompletion", "수동 마감")
                : Labels.t("releases.ms.unknownCompletion", "마감 방식 미기록");
        HTMLElement summary = add(parent, "div", label);
        summary.setAttribute("data-completion-kind", kind.isEmpty() ? "unknown" : kind);
        for (String key : new String[]{"completion_actor", "completion_reason", "waive_decision_id", "completed_at"}) {
            String value = str(m, key).trim();
            if (!value.isEmpty()) add(summary, "div", value);
        }
        if (m.get("remaining_todos") != null && m.get("remaining_checks") != null) {
            add(summary, "div", Labels.t("releases.ms.remaining", "잔여 투두 / 체크 항목") + " "
                    + m.get("remaining_todos").toString() + " / " + m.get("remaining_checks").toString());
        }
    }

    void clear() {
        kanbanLanesEl = null;
        kanbanLanePending = null;
        kanbanLaneRunning = null;
        kanbanLanePassed = null;
        kanbanLaneFailed = null;
        kanbanCardEls.clear();
        kanbanCardSigs.clear();
        kanbanCardLanes.clear();
    }

    String draggingMsRelId = "";
    String draggingMsId = "";
    String draggingMsStatus = "";

    HTMLElement kanbanLanesEl;
    HTMLElement kanbanLanePending;
    HTMLElement kanbanLaneRunning;
    HTMLElement kanbanLanePassed;
    HTMLElement kanbanLaneFailed;
    final Map<String, HTMLElement> kanbanCardEls = new LinkedHashMap<>();
    final Set<String> prevMilestoneKeys = new LinkedHashSet<>();
    final Map<String, String> kanbanCardSigs = new LinkedHashMap<>();
    final Map<String, String> kanbanCardLanes = new LinkedHashMap<>();


    void renderOrPatchMilestoneKanban(List<JSONObject> projects, List<JSONObject> releases, List<JSONObject> cases, List<JSONObject> connectors, boolean workspaceTests) {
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
        Set<String> archivedRelIds = host.loadArchivedReleases();
        String scopedRelId = host.activeScopedReleaseId();
        String scopedRelLabel = "";
        int hiddenFinalized = 0;
        for (JSONObject row : releases) {
            JSONObject r = obj(row, "release");
            if (r == null) continue;
            String rid = str(r, "release_id").trim();
            if (!scopedRelId.isEmpty() && !scopedRelId.equals(rid)) {
                continue;
            }
            String rState = str(r, "state");
            boolean fin = "released".equals(rState) || "rolled_back".equals(rState);
            if (scopedRelId.isEmpty() && (archivedRelIds.contains(rid) || (fin && !host.showFinalizedMilestones))) {
                hiddenFinalized += values(r, "test_schedule").size();
                continue;
            }
            if (!scopedRelId.isEmpty()) {
                scopedRelLabel = host.formatReleaseLabel(rid, str(r, "version"));
            }
            JSONObject dep = obj(r, "deployment");
            String depCase = dep == null ? "" : str(dep, "deploy_case_id");
            if (depCase.isEmpty()) {
                List<JSONValue> inc = values(r, "included_cases");
                if (!inc.isEmpty() && inc.get(0).isString() != null) depCase = inc.get(0).isString().stringValue();
            }
            if (depCase.isEmpty()) depCase = fallbackCase;
            JSONObject waives = obj(row, "approved_waive_decisions");
            String relLabel = host.formatReleaseLabel(rid, str(r, "version"));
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
            if (!scopedRelId.isEmpty()) {
                final String lbl = scopedRelLabel.isEmpty() ? scopedRelId : scopedRelLabel;
                panel("milestones", () -> {
                    HTMLElement bar = add(root(), "div", "");
                    bar.className = "flow-panel rel-archive-bar";
                    add(bar, "span", Labels.t("releases.ms.noneForScoped", "{0}에 등록된 검증 관문이 없습니다.", lbl));
                    action(bar, Labels.t("releases.scope.viewAllActive", "전체 활성 보기"), () -> host.setReleaseScope("", true, true), false);
                }, "empty-scoped", scopedRelId);
            }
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
                add(bar, "span", Labels.t("releases.ms.noneActiveArchived", "진행 중인 검증 항목이 없습니다. (종료된 릴리즈 관문 {0}건 아카이브됨)", finalHidden));
                action(bar, Labels.t("releases.ms.showFinalized", "종료된 관문 보기"), () -> {
                    host.showFinalizedMilestones = true;
                    if (!host.lastSource.isEmpty()) host.render(host.lastSource, host.lastDetail);
                }, false);
            }, "empty-archived", hiddenFinalized);
            return;
        }

        boolean canManage = Releases.currentGateway.canManage() || workspaceTests;
        final String boardSub = scopedRelId.isEmpty()
                ? (Labels.t("releases.s019", "총 ") + allMilestones.size() + Labels.t("releases.s020", "개 관문"))
                : ((scopedRelLabel.isEmpty() ? scopedRelId : scopedRelLabel) + " · "
                    + Labels.t("releases.s019", "총 ") + allMilestones.size() + Labels.t("releases.s020", "개 관문"));
        panel("milestones", () -> {
            kanbanCardEls.clear();
            kanbanCardSigs.clear();
            kanbanCardLanes.clear();
            HTMLElement lanes = kanbanBoard(
                    root(),
                    "TEST MILESTONE KANBAN",
                    Labels.t("releases.s018", "검증 관문 보드"),
                    boardSub,
                    "milestone-board"
            );
            Element panelHead = lanes.parentElement == null ? null : lanes.parentElement.querySelector(".panel-head");
            if (panelHead != null) {
                if (!scopedRelId.isEmpty()) {
                    action(panelHead, Labels.t("releases.scope.viewAllActive", "전체 활성 보기"),
                            () -> host.setReleaseScope("", true, true), false);
                } else if (finalHidden > 0 || host.showFinalizedMilestones) {
                    action(panelHead, host.showFinalizedMilestones
                            ? Labels.t("releases.ms.hideFinalized", "종료된 관문 숨기기")
                            : Labels.t("releases.ms.showFinalizedCount", "종료된 관문 {0}건 보기", finalHidden), () -> {
                        host.showFinalizedMilestones = !host.showFinalizedMilestones;
                        if (!host.lastSource.isEmpty()) host.render(host.lastSource, host.lastDetail);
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
        }, "board", scopedRelId, host.showFinalizedMilestones, finalHidden > 0, canManage, workspaceTests);

        if (kanbanLanesEl == null) return;
        HTMLElement lanePending = kanbanLanePending;
        HTMLElement laneRunning = kanbanLaneRunning;
        HTMLElement lanePassed = kanbanLanePassed;
        HTMLElement laneFailed = kanbanLaneFailed;
        boolean hadPriorRender = !kanbanCardEls.isEmpty() || !prevMilestoneKeys.isEmpty();
        Set<String> priorKeys = !kanbanCardEls.isEmpty() ? new LinkedHashSet<>(kanbanCardEls.keySet()) : new LinkedHashSet<>(prevMilestoneKeys);
        Set<String> seenKeys = new LinkedHashSet<>();
        int[] laneCounts = new int[4];
        for (int i = 0; i < allMilestones.size(); i++) {
            JSONObject m = allMilestones.get(i);
            JSONObject mRel = milestoneRels.get(i);
            String relId = relIds.get(i);
            String msId = str(m, "milestone_id");
            String stageId = str(m, "stage_id").trim();
            List<String> blockingUps = host.pendingUpstreamStagesForMilestone(mRel, stageId);
            boolean stageLocked = !blockingUps.isEmpty();
            boolean relFin = finalizedFlags.get(i);
            String approvedWaiveId = waiveDecIds.get(i);
            String defCase = defaultCaseIds.get(i);
            String status = str(m, "status");
            boolean isManualMilestone = str(m, "workflow").isEmpty() && str(m, "script").isEmpty();
            String effectiveStatus = (!stageLocked && !relFin && isManualMilestone && (status.isEmpty() || MilestoneStatus.PENDING.matches(status)))
                    ? "running" : status;
            HTMLElement target;
            String laneKey;
            String tone;
            String badge;
            if (stageLocked) {
                target = lanePending; laneKey = "pending"; laneCounts[0]++; tone = "neutral"; badge = Labels.t("releases.msLocked", "선행 스테이지 대기");
            } else {
                switch (effectiveStatus) {
                    case "blocked":
                        target = lanePending; laneKey = "pending"; laneCounts[0]++; tone = "warn"; badge = Labels.t("releases.ms.blocked", "증빙 보류"); break;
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
            Element cardHeadCode = card.querySelector("header > code");
            if (cardHeadCode != null && !EntityLinks.routeFor(relId).isEmpty()) {
                cardHeadCode.textContent = "";
                EntityLinks.link(cardHeadCode, relId, owners.get(i), "", null);
                cardHeadCode.appendChild(DomGlobal.document.createTextNode(" / " + msId));
            }
            card.setAttribute("data-milestone-key", cardKey);
            card.setAttribute("data-guide-release", relId);
            card.setAttribute("data-milestone-title", str(m, "title"));
            if (stageLocked) card.classList.add("is-stage-locked");
            boolean isManualEditable = !MilestoneStatus.BLOCKED.matches(status) && canManage && !relFin && !stageLocked && str(m, "workflow").isEmpty();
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
            List<String> cardLabels = host.strings(m, "labels");
            String dueDate = str(m, "due_date").trim();
            String msMode = str(m, "mode").trim();
            String verificationCaseId = str(m, "verification_case_id").trim();
            final boolean canEditRelease = canManage && !relFin;
            final boolean modalEditable = canEditRelease && !stageLocked;
            {
                HTMLElement stRow = add(card, "div", "");
                stRow.className = "ms-stage-row";
                if (!stageId.isEmpty()) {
                    HTMLElement stChip = add(stRow, "button", stageId);
                    stChip.setAttribute("type", "button");
                    stChip.className = "ms-stage-chip is-link";
                    stChip.setAttribute("title", Labels.t("releases.ms.openStageEdit", "배포 스테이지 편집 화면으로 이동"));
                    stChip.addEventListener("click", evt -> Releases.currentGateway.go("/releases/stages/" + URL.encodePathSegment(stageId)));
                }
                if (MilestoneMode.AGENT_AUTO.matches(msMode)) {
                    renderVerification(stRow, m, mRel);
                    JSONObject runs = obj(milestoneRows.get(i), "verification_runs");
                    String phase = runs == null ? "" : str(runs, str(m, "milestone_id"));
                    if (!phase.isEmpty()) {
                        String text = "started".equals(phase) ? Labels.t("releases.ms.verificationStarted", "검증 호출 시작됨")
                                : "accepted".equals(phase) ? Labels.t("releases.ms.verificationAccepted", "검증 접수 · 시작 대기")
                                : Labels.t("releases.ms.verificationInactive", "활성 검증 없음 · 케이스 확인");
                        add(stRow, "span", text).setAttribute("data-verification-phase", phase);
                    }
                }
                if (!verificationCaseId.isEmpty()) {
                    HTMLElement vcBtn = add(stRow, "button", Labels.t("releases.ms.verifyCaseLink", "검증 케이스") + " " + verificationCaseId);
                    vcBtn.setAttribute("type", "button");
                    vcBtn.className = "ms-stage-chip is-link ms-verify-case-link";
                    vcBtn.setAttribute("data-verification-case-id", verificationCaseId);
                    vcBtn.addEventListener("mousedown", evt -> evt.stopPropagation());
                    vcBtn.addEventListener("click", evt -> {
                        evt.stopPropagation();
                        Releases.currentGateway.go("/cases/" + URL.encodePathSegment(verificationCaseId));
                    });
                }
                for (String lbl : cardLabels) {
                    HTMLElement lc = add(stRow, "span", "");
                    lc.className = "ms-label-chip has-fa-icon " + MilestoneDetailModal.labelColorClass(lbl);
                    Icons.inline(lc, "bug".equalsIgnoreCase(lbl) ? Icons.BUG : Icons.THUMBTACK, "xs");
                    add(lc, "span", lbl);
                }
                if (!dueDate.isEmpty()) {
                    String dueTone = MilestoneDetailModal.dueDateUrgencyTone(dueDate, MilestoneStatus.fromWire(status).isDone());
                    HTMLElement dc = add(stRow, "span", "");
                    dc.className = "ms-due-chip has-fa-icon " + dueTone;
                    dc.setAttribute("title", Labels.t("releases.ms.dueDateTitle", "마감일: {0}", dueDate));
                    Icons.inline(dc, Icons.CLOCK, "xs");
                    add(dc, "span", dueDate);
                }
                HTMLElement openModalBtn = add(stRow, "button", "");
                openModalBtn.setAttribute("type", "button");
                openModalBtn.className = "ms-detail-open-btn ms-stage-row-action has-fa-icon";
                Icons.inline(openModalBtn, Icons.COMPASS_DRAFTING, "xs");
                add(openModalBtn, "span", modalEditable
                        ? Labels.t("releases.ms.detailEdit", "상세 / 편집")
                        : Labels.t("releases.ms.detailView", "상세 보기"));
                openModalBtn.addEventListener("mousedown", evt -> evt.stopPropagation());
                openModalBtn.addEventListener("click", evt -> {
                    evt.stopPropagation();
                    detailModal.openMilestoneDetailModal(relId, msId, stageId, mRel, m, badge, tone, canEditRelease);
                });
            }
            if (stageLocked) {
                HTMLElement lockBanner = add(card, "div", "");
                lockBanner.className = "ms-lock-banner";
                Icons.inline(lockBanner, Icons.LOCK);
                add(lockBanner, "span", Labels.t("releases.ms.upstreamLocked", "선행 스테이지({0}) 배포 완료 후 검증이 열립니다", String.join(", ", blockingUps)));
            }
            String ownerSeat = str(m, "owner_seat").trim();
            if (isManualEditable) {
                HTMLElement ownerRow = add(card, "div", "");
                ownerRow.className = "ms-owner-row";
                HTMLElement ownerInput = MilestoneDetailModal.mdTextField(
                        ownerRow,
                        Labels.t("releases.s030", "담당자"),
                        Labels.t("releases.ms.ownerInputPlaceholder", "담당자 입력..."),
                        ownerSeat,
                        "text",
                        "ms-owner-input",
                        false
                );
                ownerInput.addEventListener("mousedown", evt -> evt.stopPropagation());
                ownerInput.addEventListener("dragstart", evt -> { evt.preventDefault(); evt.stopPropagation(); });
                final String[] savedOwner = new String[]{ownerSeat};
                Runnable commitOwner = () -> {
                    String next = fieldValue(ownerInput).trim();
                    if (!next.equals(savedOwner[0])) {
                        savedOwner[0] = next;
                        Releases.currentGateway.setMilestoneOwner(relId, msId, next);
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
            } else if (!ownerSeat.isEmpty()) {
                String name = str(host.seatNames, ownerSeat).trim();
                host.fieldInternalLink(card, Labels.t("releases.s030", "담당자"), name.isEmpty() ? ownerSeat : name, "/companions/" + URL.encodePathSegment(ownerSeat));
            }
            List<JSONObject> checklist = host.objects(m, "checklist");
            if (!checklist.isEmpty()) {
                detailModal.renderMilestoneChecklist(card, relId, msId, checklist, modalEditable, offline(m));
            }
            List<JSONObject> comments = host.objects(m, "comments");
            List<JSONObject> attachments = host.objects(m, "attachments");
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
                    cBtn.setAttribute("title", lastPreview.isEmpty() ? Labels.t("releases.ms.viewComments", "코멘트 {0}건 보기", comments.size()) : lastPreview);
                    cBtn.addEventListener("mousedown", evt -> evt.stopPropagation());
                    cBtn.addEventListener("click", evt -> {
                        evt.stopPropagation();
                        detailModal.openMilestoneDetailModal(relId, msId, stageId, mRel, m, badge, tone, canEditRelease);
                    });
                }
                if (!attachments.isEmpty()) {
                    int maxInlineAtts = 3;
                    int shown = Math.min(attachments.size(), maxInlineAtts);
                    for (int ai = 0; ai < shown; ai++) {
                        JSONObject att = attachments.get(ai);
                        String u = str(att, "url").trim();
                        String title = str(att, "title").trim();
                        if (title.isEmpty()) title = host.formatExternalLinkLabel(u);
                        if (title.isEmpty()) title = Labels.t("releases.ms.attachmentDefault", "첨부파일 {0}", ai + 1);
                        boolean isLocalApi = u.startsWith("/api/releases/") && u.contains("/attachments/");
                        if (host.isSafeHttpUrl(u) || isLocalApi) {
                            String href = isLocalApi ? (MilestoneDetailModal.basePathPrefix() + u) : u;
                            HTMLElement aLink = add(metaCounts, "a", "📎 " + title);
                            aLink.className = "ms-meta-pill ms-meta-link";
                            aLink.setAttribute("href", href);
                            aLink.setAttribute("target", "_blank");
                            aLink.setAttribute("rel", "noopener noreferrer");
                            aLink.setAttribute("title", Labels.t("releases.ms.openItem", "{0} 열기", title));
                            aLink.addEventListener("mousedown", evt -> evt.stopPropagation());
                            aLink.addEventListener("click", evt -> evt.stopPropagation());
                        } else {
                            HTMLElement aBtn = add(metaCounts, "button", "📎 " + title);
                            aBtn.setAttribute("type", "button");
                            aBtn.className = "ms-meta-pill ms-meta-btn";
                            aBtn.setAttribute("title", Labels.t("releases.ms.viewItemDetail", "{0} 상세 보기", title));
                            aBtn.addEventListener("mousedown", evt -> evt.stopPropagation());
                            aBtn.addEventListener("click", evt -> {
                                evt.stopPropagation();
                                detailModal.openMilestoneDetailModal(relId, msId, stageId, mRel, m, badge, tone, canEditRelease);
                            });
                        }
                    }
                    if (attachments.size() > maxInlineAtts) {
                        int extra = attachments.size() - maxInlineAtts;
                        HTMLElement moreBtn = add(metaCounts, "button", "📎 +" + extra);
                        moreBtn.setAttribute("type", "button");
                        moreBtn.className = "ms-meta-pill ms-meta-btn";
                        moreBtn.setAttribute("title", Labels.t("releases.ms.viewAllAttachments", "첨부파일 {0}건 전체 보기", attachments.size()));
                        moreBtn.addEventListener("mousedown", evt -> evt.stopPropagation());
                        moreBtn.addEventListener("click", evt -> {
                            evt.stopPropagation();
                            detailModal.openMilestoneDetailModal(relId, msId, stageId, mRel, m, badge, tone, canEditRelease);
                        });
                    }
                }
            }
            field(card, Labels.t("releases.s031", "목표 일정"), str(m, "planned_date"));
            String artUri = str(m, "artifact_uri").trim();
            if (!artUri.isEmpty()) {
                if (host.isSafeHttpUrl(artUri)) {
                    host.fieldExternalLink(card, Labels.t("releases.s032", "증적 산출물"), host.formatExternalLinkLabel(artUri), artUri);
                } else {
                    field(card, Labels.t("releases.s032", "증적 산출물"), artUri);
                }
            }
            List<String> covered = new ArrayList<>();
            for (JSONValue id : values(m, "covers")) if (id.isString() != null && !id.isString().stringValue().trim().isEmpty()) covered.add(id.isString().stringValue().trim());
            if (!covered.isEmpty()) {
                host.fieldCaseLinks(card, Labels.t("releases.covers", "검증 대상"), covered);
            }
            for (JSONObject ev : host.objects(m,"evidence")) {
                field(card,str(ev,"name"),(str(ev,"value")+" "+str(ev,"unit")).trim());
                String evUrl = str(ev, "url").trim();
                if (!evUrl.isEmpty()) {
                    if (host.isSafeHttpUrl(evUrl)) {
                        host.fieldExternalLink(card, Labels.t("releases.evidenceURL", "보고서 URL"), host.formatExternalLinkLabel(evUrl), evUrl);
                    } else {
                        field(card, Labels.t("releases.evidenceURL", "보고서 URL"), evUrl);
                    }
                }
            }
            if (!str(m,"workflow").isEmpty()) {
                String wfName = str(m, "workflow").trim();
                String wfUrl = host.buildWorkflowBlobUrl(milestoneRows.get(i), mRel, connectors, wfName, artUri);
                if (host.isSafeHttpUrl(wfUrl)) {
                    host.fieldExternalLink(card, "CI", wfName, wfUrl);
                } else {
                    field(card, "CI", wfName);
                }
                JSONObject wfInputs = obj(m, "workflow_inputs");
                if (wfInputs != null && !wfInputs.keySet().isEmpty()) {
                    String mStageKey = str(m, "stage_id").trim();
                    if (mStageKey.isEmpty()) mStageKey = str(mRel, "project_id").trim();
                    JSONObject stageProj = mStageKey.isEmpty() ? null : projectById.get(mStageKey);
                    Map<String, String> inputVars = MilestoneDetailModal.buildWorkflowInputVars(mRel, stageProj, m);
                    List<String> kvList = new ArrayList<>();
                    for (String k : wfInputs.keySet()) {
                        kvList.add(k + "=" + MilestoneDetailModal.resolveWorkflowInputTemplate(str(wfInputs, k), inputVars));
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
                            if (host.isSafeHttpUrl(artUri)) {
                                host.fieldExternalLink(card, "Run ID", "#" + runId, artUri);
                            } else {
                                EntityLinks.fieldWithLinks(card, "Run ID", runId);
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
                    String rerunLabel = Labels.t("releases.rerunWorkflow", "이 워크플로만 재실행");
                    HTMLElement rerun = textActionWithIcon(ciFoot, rerunLabel,
                            () -> Releases.currentGateway.rerunReleaseTest(relId, targetSt, targetWf, true), Icons.GEARS);
                    rerun.setAttribute("aria-label", rerunLabel);
                    rerun.setAttribute("data-guide-action", "release.rerun");
                    rerun.setAttribute("data-guide-stage", targetSt);
                    rerun.setAttribute("data-guide-milestone", msId);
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
                            () -> Releases.currentGateway.rerunReleaseScript(relId, targetSt, targetMs, true), Icons.GEARS);
                }
            } else if (!stageLocked && canManage && !relFin) {
                boolean held = MilestoneStatus.BLOCKED.matches(status);
                HTMLElement evidenceBox = add(card, "details", "");
                if (held) evidenceBox.setAttribute("hidden", "");
                evidenceBox.className = "ms-drawer-box";
                HTMLElement evSum = add(evidenceBox, "summary", "");
                evSum.className = "ms-drawer-summary";
                Icons.inline(evSum, Icons.FILE_LINES);
                add(evSum, "span", Labels.t("releases.recordEvidence","측정 결과 기록"));
                HTMLElement evBody = add(evidenceBox, "div", "");
                evBody.className = "ms-drawer-body";
                HTMLElement name = ReleasePlanForm.relTextField(evBody,"",Labels.t("releases.metric","측정 항목"),"",Icons.FILE_LINES);
                HTMLElement value = ReleasePlanForm.relTextField(evBody,"",Labels.t("releases.value","결과값"),"",Icons.FILE_LINES);
                HTMLElement unit = ReleasePlanForm.relTextField(evBody,"",Labels.t("releases.unit","단위"),"",Icons.FILE_LINES);
                HTMLElement url = ReleasePlanForm.relTextField(evBody,"",Labels.t("releases.evidenceURL","보고서 URL"),"",Icons.FILE_LINES);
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
                    Releases.currentGateway.recordTestEvidence(relId,msId,effectiveStatus,"",approvedWaiveId,entries.toString());
                },false);
                HTMLElement foot = add(card, "footer", "");
                foot.className = "ms-card-footer";
                if (!held && !MilestoneStatus.PASSED.matches(effectiveStatus)) {
                    HTMLElement passBtn = textActionWithIcon(foot, Labels.t("releases.s071", "통과 처리"),
                            () -> Releases.currentGateway.updateReleaseMilestone(relId, msId, "passed", "", ""), Icons.CIRCLE_CHECK_SOLID);
                    passBtn.classList.add("ms-pass-btn");
                }
                if (!held && !MilestoneStatus.RUNNING.matches(effectiveStatus) && !MilestoneStatus.fromWire(effectiveStatus).isDone()) {
                    textActionWithIcon(foot, Labels.t("releases.s072", "진행 시작"),
                            () -> Releases.currentGateway.updateReleaseMilestone(relId, msId, "running", "", ""), Icons.GEARS);
                }
                if (!held && !MilestoneStatus.FAILED.matches(status) && !MilestoneStatus.fromWire(status).isDone()) {
                    HTMLElement failBtn = textActionWithIcon(foot, Labels.t("releases.s073", "실패 처리"),
                            () -> Releases.currentGateway.updateReleaseMilestone(relId, msId, "failed", "", ""), Icons.BAN);
                    failBtn.classList.add("ms-fail-btn");
                }
                if (!approvedWaiveId.isEmpty() && !MilestoneStatus.fromWire(status).isDone()) {
                    HTMLElement pending = add(foot, "span", Labels.t("releases.waiver.pending", "면제 승인됨 · 적용 대기"));
                    pending.className = "ms-waiver-pending";
                    pending.setAttribute("role", "status");
                    textActionWithIcon(foot, Labels.t("releases.s074", "승인 면제 적용"),
                            () -> Releases.currentGateway.updateReleaseMilestone(relId, msId, "waived", "", approvedWaiveId), Icons.SHIELD_CHECK);
                }
                if (!MilestoneStatus.fromWire(status).isDone() && approvedWaiveId.isEmpty()) {
                    HTMLElement wBox = add(card, "details", "");
                    wBox.className = "ms-drawer-box waive-request-box";
                    HTMLElement wSum = add(wBox, "summary", "");
                    wSum.className = "ms-drawer-summary";
                    Icons.inline(wSum, Icons.SHIELD_CHECK);
                    add(wSum, "span", Labels.t("releases.s075", "면제 승인 요청"));
                    HTMLElement wGrid = add(wBox, "div", "");
                    wGrid.className = "ms-drawer-body";
                    HTMLElement wReason = ReleasePlanForm.relTextField(wGrid, "", Labels.t("releases.s076", "면제 사유"),
                Labels.t("releases.ms.waiveReasonPlaceholder", "긴급 보안 핫픽스 우선 배포"), Icons.FILE_LINES);
                    HTMLElement wAct = add(wGrid, "div", "");
                    wAct.className = "ms-drawer-actions";
                    actionWithIcon(wAct, Labels.t("releases.s077", "면제 결정 상정"), () -> {
                        String rsn = fieldValue(wReason).trim();
                        if (rsn.isEmpty()) { wReason.focus(); return; }
                        Releases.currentGateway.requestMilestoneWaive(relId, msId, "", rsn);
                    }, false, Icons.SHIELD_CHECK, false);
                }
            }
            if (existingEl != null && existingEl.isConnected && laneKey.equals(kanbanCardLanes.get(cardKey)) && existingEl.parentNode != null) {
                existingEl.parentNode.replaceChild(card, existingEl);
            } else {
                elemental2.dom.DOMRect prevRect = (existingEl != null && existingEl.isConnected)
                        ? existingEl.getBoundingClientRect()
                        : null;
                if (existingEl != null && existingEl.parentNode != null) {
                    existingEl.parentNode.removeChild(existingEl);
                }
                target.appendChild(card);
                if (prevRect != null && prevRect.width > 0) {
                    elemental2.dom.DOMRect nextRect = card.getBoundingClientRect();
                    double dx = prevRect.left - nextRect.left;
                    double dy = prevRect.top - nextRect.top;
                    if (nextRect.width > 0 && (Math.abs(dx) > 1 || Math.abs(dy) > 1)) {
                        card.style.transform = "translate(" + Math.round(dx) + "px, " + Math.round(dy) + "px)";
                        card.getBoundingClientRect();
                        card.classList.add("nerv-card-flip");
                        card.style.transform = "";
                        DomGlobal.setTimeout(args -> card.classList.remove("nerv-card-flip"), 260);
                    } else {
                        card.classList.add("nerv-card-entering");
                        DomGlobal.setTimeout(args -> card.classList.remove("nerv-card-entering"), 240);
                    }
                } else if (hadPriorRender && !priorKeys.contains(cardKey)) {
                    card.classList.add("nerv-card-entering");
                    DomGlobal.setTimeout(args -> card.classList.remove("nerv-card-entering"), 240);
                }
            }
            kanbanCardEls.put(cardKey, card);
            kanbanCardSigs.put(cardKey, cardSig);
            kanbanCardLanes.put(cardKey, laneKey);
        }
        prevMilestoneKeys.clear();
        prevMilestoneKeys.addAll(seenKeys);
        List<String> staleCardKeys = new ArrayList<>();
        for (String existingKey : kanbanCardEls.keySet()) {
            if (!seenKeys.contains(existingKey)) staleCardKeys.add(existingKey);
        }
        for (String staleKey : staleCardKeys) {
            HTMLElement el = kanbanCardEls.remove(staleKey);
            if (el != null && el.parentNode != null) {
                el.classList.add("nerv-card-leaving");
                DomGlobal.setTimeout(args -> {
                    if (el.parentNode != null) el.parentNode.removeChild(el);
                }, 190);
            }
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


    void wireKanbanDropLane(HTMLElement laneBody, String targetStatus) {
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
            Releases.currentGateway.updateReleaseMilestone(rId, mId, targetStatus, "", "");
        });
    }


}
