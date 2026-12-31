package dev.sayaya.nerv.cases;

import dev.sayaya.nerv.components.EntityLinks;
import dev.sayaya.nerv.components.Icons;
import dev.sayaya.nerv.components.Labels;
import dev.sayaya.nerv.components.SessionSuggestBox;
import dev.sayaya.nerv.components.SubscriptionBag;
import dev.sayaya.rx.subject.BehaviorSubject;

import com.google.gwt.core.client.EntryPoint;
import com.google.gwt.http.client.URL;
import com.google.gwt.json.client.JSONArray;
import com.google.gwt.json.client.JSONBoolean;
import com.google.gwt.json.client.JSONObject;
import com.google.gwt.json.client.JSONString;
import com.google.gwt.json.client.JSONValue;
import dev.sayaya.nerv.bridge.Host;
import dev.sayaya.nerv.components.FlowGraph;
import dev.sayaya.nerv.components.View.CaseStepItem;
import elemental2.dom.DomGlobal;
import elemental2.dom.HTMLDetailsElement;
import elemental2.dom.HTMLElement;
import elemental2.dom.HTMLInputElement;
import elemental2.dom.KeyboardEvent;
import jsinterop.base.Js;

import java.util.ArrayList;
import java.util.HashMap;
import java.util.LinkedHashMap;
import java.util.LinkedHashSet;
import java.util.List;
import java.util.Map;
import java.util.Set;

import static dev.sayaya.nerv.components.View.*;


final class IssueTriagePanel {
    final Cases host;

    IssueTriagePanel(Cases host) {
        this.host = host;
    }

    static boolean isFinalizedIssueStatus(JSONObject iss) {
        if (iss == null) return false;
        String st = str(iss, "status");
        if ("wontfix".equals(st) || "released".equals(st) || "closed".equals(st) || "verified".equals(st)) {
            return true;
        }
        return !str(iss, "resolution_kind").trim().isEmpty();
    }

    private static String linkedIssue() {
        String search = DomGlobal.window.location.search;
        if (search == null || search.length() < 2) return "";
        for (String part : search.substring(1).split("&")) {
            if (!part.startsWith("issue=")) continue;
            try {
                return com.google.gwt.http.client.URL.decodeQueryString(part.substring(6));
            } catch (IllegalArgumentException ignored) {
                return "";
            }
        }
        return "";
    }

    void renderIssueTriagePanel(JSONObject payload, List<JSONObject> caseRows) {
        String focus = linkedIssue();
        List<JSONObject> issues = new ArrayList<>();
        int activeIssues = 0;
        Set<String> presentAssignable = new LinkedHashSet<>();
        for (JSONValue v : values(payload, "issues")) {
            JSONObject iss = v.isObject();
            if (iss == null) continue;
            if (bool(iss, "archived")) continue;
            if (!focus.isEmpty() && focus.equals(str(iss, "issue_id"))) {
                host.issueFilters.clearSelection();
                host.triageOpen = true;
                host.issueUnassignedOnly = false;
                host.issuePage = 0;
                host.showClosedIssues = true;
                host.issueSearchQuery = focus;
            }
            issues.add(iss);
            String iid = str(iss, "issue_id");
            boolean finalized = isFinalizedIssueStatus(iss);
            if (!finalized) {
                activeIssues++;
                presentAssignable.add(iid);
            }
        }
        host.selectedIssueIds.retainAll(presentAssignable);
        boolean canSyncWsIssues = bool(payload, "can_sync_workspace_issues");
        boolean hasAnyConnector = !values(payload, "connectors").isEmpty();
        if (issues.isEmpty() && !canSyncWsIssues) return;

        String tier = str(payload, "deployment_tier");
        List<JSONObject> rawSeats = new ArrayList<>();
        for (JSONValue sv : values(payload, "seats")) {
            if (sv.isObject() != null) rawSeats.add(sv.isObject());
        }
        final List<JSONObject> seats = Cases.sortSeatObjects(rawSeats, str(payload, "zone"), str(payload, "workspace_id"));
        Set<String> verifiedCaseIds = new LinkedHashSet<>();
        for (JSONObject cr : caseRows) {
            String cst = str(cr, "state");
            if ("verified".equals(cst) || ("closed".equals(cst) && !bool(cr, "aborted"))) {
                verifiedCaseIds.add(str(cr, "case_id"));
            }
        }

        HTMLDetailsElement panel = (HTMLDetailsElement) DomGlobal.document.createElement("details");
        panel.className = "flow-panel form-panel issue-triage-panel";
        if (host.triageOpen) panel.open = true;
        panel.addEventListener("toggle", evt -> host.triageOpen = panel.open);

        HTMLElement sum = add(panel, "summary", "");
        sum.className = "form-summary form-summary-bar";
        HTMLElement sumTitle = add(sum, "span", "");
        sumTitle.className = "form-summary-title";
        Icons.inline(sumTitle, Icons.BUG);
        add(sumTitle, "span", Labels.t("cases.s110", "인입 이슈 분류, 다중 묶음 발행 및 에이전트 종결 (")
                + activeIssues + Labels.t("cases.s111", "건 미종결 / 전체 ") + issues.size() + Labels.t("cases.s005", "건") + ")");

        HTMLElement sumActions = add(sum, "span", "");
        sumActions.className = "form-summary-actions";
        sumActions.addEventListener("click", evt -> evt.stopPropagation());

        if (canSyncWsIssues || (hasAnyConnector && !"airgapped".equals(tier) && !payload.containsKey("can_create_workspace_case"))) {
            boolean issuesSyncing = bool(payload, "issues_syncing");
            String syncLabel = issuesSyncing
                    ? Labels.t("cases.syncIssuesRunning", "외부 이슈 동기화 중...")
                    : Labels.t("cases.syncIssuesNow", "외부 이슈 지금 동기화");
            final HTMLElement[] syncBtnRef = new HTMLElement[1];
            HTMLElement syncBtn = actionWithIcon(sumActions, syncLabel, () -> {
                HTMLElement btn = syncBtnRef[0];
                if (btn != null && btn.hasAttribute("disabled")) return;
                if (btn != null) {
                    btn.setAttribute("disabled", "");
                    btn.setAttribute("aria-busy", "true");
                    btn.setAttribute("data-optimistic-sync", "true");
                    btn.setAttribute("data-idle-label", Labels.t("cases.syncIssuesNow", "외부 이슈 지금 동기화"));
                    for (int i = 0; i < btn.childNodes.length; i++) {
                        if (btn.childNodes.getAt(i).nodeType == 3) {
                            btn.childNodes.getAt(i).textContent = Labels.t("cases.syncIssuesRunning", "외부 이슈 동기화 중...");
                            break;
                        }
                    }
                }
                Cases.currentGateway.syncWorkspaceIssues();
            }, false, Icons.ARROWS_ROTATE, false);
            syncBtnRef[0] = syncBtn;
            syncBtn.id = "sync-issues-btn";
            if (issuesSyncing) {
                syncBtn.setAttribute("disabled", "");
                syncBtn.setAttribute("aria-busy", "true");
            }
            syncBtn.addEventListener("click", evt -> {
                evt.preventDefault();
                evt.stopPropagation();
            });
        }
        int finalizedCount = issues.size() - activeIssues;
        HTMLElement toggleClosedWrap = finalizedCount > 0 ? add(sumActions, "span", "") : null;
        if (toggleClosedWrap != null) {
            toggleClosedWrap.className = "form-summary-action-slot";
        }

        if (issues.isEmpty()) {
            add(panel, "p", Labels.t("cases.noSyncedIssuesYet", "아직 동기화된 외부 이슈가 없습니다. 위 버튼으로 소속 저장소의 이슈를 지금 가져올 수 있습니다.")).className = "panel-sub";
            root().appendChild(panel);
            return;
        }

        HTMLElement controls = add(panel, "div", "");
        controls.className = "issue-filter-controls";
        Map<String, HTMLElement> issueRows = new HashMap<>();
        Map<String, String> issueTitles = new HashMap<>();
        for (JSONObject iss : issues) {
            issueTitles.put(str(iss, "issue_id"), str(iss, "title"));
        }
        HTMLElement list = add(panel, "div", "");
        list.className = "issue-triage-list";
        HTMLElement paginationSlot = add(panel, "div", "");
        paginationSlot.className = "issue-pagination-slot";

        final Runnable[] syncBulkRef = new Runnable[]{null};
        final Runnable[] renderRowsRef = new Runnable[]{null};
        renderRowsRef[0] = () -> {
            controls.textContent = "";
            list.textContent = "";
            paginationSlot.textContent = "";
            issueRows.clear();
            if (toggleClosedWrap != null) {
                toggleClosedWrap.textContent = "";
                HTMLElement tglBtn = add(toggleClosedWrap, "md-text-button", host.showClosedIssues
                        ? Labels.t("cases.hideClosedIssuesCount", "종결된 이슈 숨기기 ({0}건)", finalizedCount)
                        : Labels.t("cases.showClosedIssuesCount", "종결된 이슈 보기 ({0}건)", finalizedCount));
                tglBtn.id = "toggle-closed-issues-btn";
                Icons.slot(tglBtn, "icon", Icons.CIRCLE_CHECK);
                tglBtn.addEventListener("click", evt -> {
                    evt.preventDefault();
                    evt.stopPropagation();
                    host.showClosedIssues = !host.showClosedIssues;
                    if (!panel.open) {
                        panel.open = true;
                        host.triageOpen = true;
                    }
                    renderRowsRef[0].run();
                });
            }
            List<JSONObject> displayIssues = new ArrayList<>();
            for (JSONObject iss : issues) {
                boolean finalized = isFinalizedIssueStatus(iss);
                if (finalized && !host.showClosedIssues) continue;
                displayIssues.add(iss);
            }
            if (displayIssues.isEmpty()) {
                add(list, "p", Labels.t("cases.noOpenIssues", "미종결 이슈가 없습니다.")).className = "lane-empty";
                return;
            }
            for (JSONObject iss : displayIssues) {
                String iid = str(iss, "issue_id");
                String title = str(iss, "title");
                String status = str(iss, "status");
                String sev = str(iss, "severity");
                String issZone = str(iss, "zone");
                String activeCase = str(iss, "active_case_id");
                String extRef = str(iss, "external_ref");
                String resNote = str(iss, "resolution_note");
                String closedBy = str(iss, "closed_by_seat");
                boolean tainted = bool(iss, "tainted");
                boolean finalized = isFinalizedIssueStatus(iss);

                HTMLElement row = add(list, "div", "");
                row.className = "issue-triage-row";
                row.setAttribute("data-issue-row", iid);
                issueRows.put(iid, row);

                HTMLElement head = add(row, "div", "");
                head.className = "issue-triage-head";

                HTMLElement cb = add(head, "md-checkbox", "");
                cb.className = "issue-triage-cb";
                cb.setAttribute("data-issue-id", iid);
                cb.setAttribute("aria-label", Labels.t("cases.s132", "이슈 선택: ") + iid);
                if (finalized) cb.setAttribute("disabled", "");
                setChecked(cb, !finalized && host.selectedIssueIds.contains(iid));
                cb.addEventListener("change", evt -> {
                    if (isChecked(cb)) host.selectedIssueIds.add(iid);
                    else host.selectedIssueIds.remove(iid);
                    if (syncBulkRef[0] != null) syncBulkRef[0].run();
                });

                add(head, "code", iid);
                HTMLElement stBadge = add(head, "small", status + (sev.isEmpty() ? "" : " / " + sev));
                stBadge.setAttribute("data-tone", finalized ? "done" : ("critical".equals(sev) || "high".equals(sev) ? "warn" : "active"));
                add(head, "small", issZone).setAttribute("data-tone", "open".equals(issZone) ? "warn" : "neutral");
                if (tainted) {
                    add(head, "small", Labels.t("cases.s130", "외부 오염 주의")).setAttribute("data-tone", "error");
                }
                if (!activeCase.isEmpty()) {
                    HTMLElement caseBadge = add(head, "small", Labels.t("cases.s131", "연결 케이스: "));
                    caseBadge.setAttribute("data-tone", "active");
                    EntityLinks.link(caseBadge, activeCase, activeCase, "", null);
                }
                List<JSONValue> issueComments = values(iss, "comments");
                if (!issueComments.isEmpty()) {
                    add(head, "small", Labels.t("cases.issueCommentsBadge", "댓글 ") + issueComments.size() + Labels.t("cases.s005", "건"))
                            .setAttribute("data-tone", "neutral");
                }
                externalLinks(head, values(iss, "external_links"));
                if (!finalized) {
                    HTMLElement quickDel = add(head, "md-text-button", Labels.t("cases.quickDismissIssue", "제거"));
                    quickDel.className = "quick-close-issue-btn";
                    quickDel.style.setProperty("margin-left", "auto");
                    Icons.slot(quickDel, "icon", Icons.TRASH_CAN);
                    quickDel.addEventListener("click", evt -> {
                        if (quickDel.hasAttribute("disabled")) return;
                        quickDel.setAttribute("disabled", "");
                        row.classList.add("is-dismissing");
                        JSONObject body = new JSONObject();
                        body.put("resolution", new JSONString("not_needed"));
                        body.put("push_external", JSONBoolean.getInstance(false));
                        host.triageOpen = true;
                        host.selectedIssueIds.remove(iid);
                        if (syncBulkRef[0] != null) syncBulkRef[0].run();
                        Cases.currentGateway.closeIssue(iid, body.toString());
                    });
                }

                add(row, "strong", title).className = "issue-triage-title";
                String issueBody = str(iss, "body").trim();
                if (!issueBody.isEmpty()) {
                    boolean needsClamp = issueBody.length() > 320 || issueBody.split("\n", -1).length > 5;
                    HTMLElement excerptWrap = add(row, "div", "");
                    excerptWrap.className = "issue-triage-excerpt-wrap";
                    HTMLElement excerpt = add(excerptWrap, "div", "");
                    excerpt.className = "issue-triage-excerpt" + (needsClamp ? " is-clamped" : "");
                    excerpt.setAttribute("data-raw-md", issueBody);
                    if (needsClamp) {
                        HTMLElement toggleBtn = add(excerptWrap, "button", Labels.t("cases.issueExcerptMore", "더 보기"));
                        toggleBtn.setAttribute("type", "button");
                        toggleBtn.className = "issue-triage-excerpt-toggle";
                        toggleBtn.addEventListener("click", evt -> {
                            boolean clamped = excerpt.classList.contains("is-clamped");
                            if (clamped) {
                                excerpt.classList.remove("is-clamped");
                                toggleBtn.textContent = Labels.t("cases.issueExcerptLess", "접기");
                            } else {
                                excerpt.classList.add("is-clamped");
                                toggleBtn.textContent = Labels.t("cases.issueExcerptMore", "더 보기");
                            }
                        });
                    }
                }

                if (!issueComments.isEmpty()) {
                    HTMLDetailsElement commentsBox = (HTMLDetailsElement) add(row, "details", "");
                    commentsBox.className = "issue-comments-box";
                    add(commentsBox, "summary", Labels.t("cases.issueCommentsSummary", "동기화된 댓글 보기 (")
                            + issueComments.size() + Labels.t("cases.s005", "건") + ")");
                    HTMLElement commentsList = add(commentsBox, "div", "");
                    commentsList.className = "issue-comments-list";
                    for (JSONValue cv : issueComments) {
                        JSONObject cm = cv.isObject();
                        if (cm == null) continue;
                        HTMLElement item = add(commentsList, "div", "");
                        item.className = "issue-comment-item";
                        HTMLElement meta = add(item, "div", "");
                        meta.className = "issue-comment-meta";
                        String author = str(cm, "author");
                        add(meta, "strong", author.isEmpty() ? "unknown" : author);
                        String createdAt = str(cm, "created_at");
                        if (!createdAt.isEmpty()) {
                            add(meta, "small", createdAt);
                        }
                        HTMLElement commentBody = add(item, "div", "");
                        commentBody.className = "issue-comment-body";
                        commentBody.setAttribute("data-raw-md", str(cm, "body"));
                    }
                }

                if (!resNote.isEmpty()) {
                    String prefix = closedBy.isEmpty() ? "" : ("[" + closedBy + "] ");
                    HTMLElement noteEl = add(row, "div", "");
                    noteEl.className = "issue-resolution-note";
                    renderMarkdown(noteEl, prefix + resNote);
                }

                String override = str(iss, "handling_override").trim();
                HTMLElement handlingBar = add(row, "div", "");
                handlingBar.className = "issue-handling-bar";
                handlingBar.setAttribute("role", "group");
                handlingBar.setAttribute("aria-label", Labels.t("cases.issueTag.handling", "처리 유형"));
                add(handlingBar, "span", Labels.t("cases.issueTag.handling", "처리 유형")).className = "issue-handling-label";
                HTMLElement handlingChips = add(handlingBar, "md-chip-set", "");
                handlingChips.className = "issue-handling-chips";
                String[][] handlingChoices = new String[][]{
                        {"", Labels.t("cases.issueTag.autoShort", "자동")},
                        {"defect", Labels.t("cases.issueTag.defect", "결함 수정")},
                        {"environment", Labels.t("cases.issueTag.environment", "설치·환경 문제")},
                        {"enhancement", Labels.t("cases.issueTag.enhancement", "개선 제안")},
                        {"question", Labels.t("cases.issueTag.question", "질문·사용법")},
                        {"other", Labels.t("cases.issueTag.other", "기타")},
                        {"unclassified", Labels.t("cases.issueTag.unclassified", "미분류")}
                };
                for (String[] choiceOpt : handlingChoices) {
                    final String val = choiceOpt[0];
                    boolean active = override.equals(val);
                    HTMLElement chip = add(handlingChips, "md-filter-chip", "");
                    chip.setAttribute("label", choiceOpt[1]);
                    chip.setAttribute("data-handling", val);
                    chip.setAttribute("aria-pressed", active ? "true" : "false");
                    chip.className = "issue-handling-chip" + (active ? " is-active" : "");
                    if (active) {
                        jsinterop.base.Js.asPropertyMap(chip).set("selected", true);
                        chip.setAttribute("selected", "");
                    }
                    chip.addEventListener("click", evt -> {
                        evt.preventDefault();
                        if (override.equals(val)) {
                            jsinterop.base.Js.asPropertyMap(chip).set("selected", true);
                            chip.setAttribute("selected", "");
                            return;
                        }
                        host.triageOpen = true;
                        JSONObject body = new JSONObject();
                        body.put("mode", new JSONString("set_handling"));
                        body.put("handling", new JSONString(val));
                        JSONArray ids = new JSONArray();
                        ids.set(0, new JSONString(iid));
                        body.put("issue_ids", ids);
                        Cases.currentGateway.triageIssues(body.toString());
                    });
                }
                if (!finalized) {
                    HTMLDetailsElement closeBox = (HTMLDetailsElement) DomGlobal.document.createElement("details");
                    closeBox.className = "close-issue-box";
                    closeBox.setAttribute("data-close-issue", iid);

                    HTMLElement cSum = add(closeBox, "summary", "");
                    cSum.className = "close-issue-summary";
                    Icons.inline(cSum, Icons.CIRCLE_CHECK);
                    add(cSum, "span", Labels.t("cases.s112", "에이전트 댓글 작성 및 이슈 종결"));

                    HTMLElement cBody = add(closeBox, "div", "");
                    cBody.className = "close-issue-body";

                    HTMLElement cGrid = add(cBody, "div", "");
                    cGrid.className = "form-grid close-issue-grid";

                    HTMLElement seatSelect = (HTMLElement) DomGlobal.document.createElement("md-outlined-select");
                    seatSelect.className = "close-issue-seat issue-close-seat";
                    seatSelect.setAttribute("label", Labels.t("cases.s113", "댓글 작성 컴패니언 (선택)"));
                    Icons.slot(seatSelect, "leading-icon", Icons.USERS);
                    List<JSONObject> matchingSeats = new ArrayList<>();
                    for (JSONObject st : seats) {
                        if (issZone.equals(str(st, "zone"))) matchingSeats.add(st);
                    }
                    host.appendSelectOption(seatSelect, "", Labels.t("cases.s114", "코디네이터 기본 안내"), matchingSeats.isEmpty());
                    for (int si = 0; si < matchingSeats.size(); si++) {
                        JSONObject st = matchingSeats.get(si);
                        String sid = str(st, "seat_id");
                        host.appendSelectOption(seatSelect, sid, seatDisplayName(st) + " (" + str(st, "delegate") + ")", si == 0);
                    }
                    cGrid.appendChild(seatSelect);

                    HTMLElement resSelect = (HTMLElement) DomGlobal.document.createElement("md-outlined-select");
                    resSelect.className = "close-issue-resolution issue-close-resolution";
                    resSelect.setAttribute("label", Labels.t("cases.s115", "종결 사유 구분"));
                    Icons.slot(resSelect, "leading-icon", Icons.SHIELD_CHECK);
                    boolean canMarkCompleted = (!activeCase.isEmpty() && verifiedCaseIds.contains(activeCase)) || bool(iss, "externally_verified");
                    host.appendSelectOption(resSelect, "not_needed", Labels.t("cases.s116", "케이스 불필요 안내 후 종결"), !canMarkCompleted);
                    host.appendSelectOption(resSelect, "duplicate", Labels.t("cases.s117", "중복 이슈 안내 후 종결"), false);
                    if (canMarkCompleted) {
                        host.appendSelectOption(resSelect, "completed", Labels.t("cases.s118", "처리 완료 안내 후 종결"), true);
                    }
                    cGrid.appendChild(resSelect);

                    HTMLElement commentInput = host.textField(cGrid, Labels.t("cases.s119", "종결 안내 댓글 (선택 - 비워두면 에이전트가 자동 작성)"), "", Icons.COMMENT_QUESTION);
                    commentInput.classList.add("form-span-full");
                    commentInput.classList.add("close-issue-comment");
                    commentInput.classList.add("issue-close-comment");

                    HTMLElement cFooter = add(cBody, "div", "");
                    cFooter.className = "close-issue-footer";

                    final HTMLElement pushExtCb;
                    if (!extRef.isEmpty()) {
                        HTMLElement swRow = add(cFooter, "label", "");
                        swRow.className = "switch-row close-issue-ext-toggle";
                        pushExtCb = add(swRow, "md-checkbox", "");
                        pushExtCb.className = "issue-triage-cb close-issue-push-ext";
                        setChecked(pushExtCb, hasAnyConnector);
                        add(swRow, "span", Labels.t("cases.s120", "외부 트래커(GitHub 등)에도 댓글 게시 및 이슈 닫기"));
                    } else {
                        pushExtCb = null;
                    }

                    HTMLElement cAct = add(cFooter, "div", "");
                    cAct.className = "form-actions close-issue-actions";
                    HTMLElement closeBtn = actionWithIcon(cAct, Labels.t("cases.s121", "댓글 작성 및 이슈 닫기"), () -> {
                        JSONObject body = new JSONObject();
                        String chosenSeat = fieldValue(seatSelect).trim();
                        if (!chosenSeat.isEmpty()) body.put("seat_id", new JSONString(chosenSeat));
                        String resKind = fieldValue(resSelect).trim();
                        body.put("resolution", new JSONString(resKind.isEmpty() ? "not_needed" : resKind));
                        String cm = fieldValue(commentInput).trim();
                        if (!cm.isEmpty()) body.put("comment", new JSONString(cm));
                        body.put("push_external", JSONBoolean.getInstance(pushExtCb != null && isChecked(pushExtCb)));
                        host.triageOpen = true;
                        host.selectedIssueIds.remove(iid);
                        Cases.currentGateway.closeIssue(iid, body.toString());
                    }, false, Icons.CIRCLE_CHECK_SOLID, false);
                    closeBtn.classList.add("submit-close-issue");
                    row.appendChild(closeBox);
                }
            }
            host.issueFilters.bind(host, controls, list, paginationSlot, displayIssues, issueRows, host.selectedIssueIds, () -> {
                if (syncBulkRef[0] != null) syncBulkRef[0].run();
            });
        };
        renderRowsRef[0].run();
        boolean canOperateTriage = Cases.currentGateway.canManage() || bool(payload, "can_create_workspace_case");
        if (!canOperateTriage) {
            root().appendChild(panel);
            return;
        }
        List<JSONObject> activeCases = new ArrayList<>();
        for (JSONObject cr : caseRows) {
            String st = str(cr, "state");
            if (!"closed".equals(st) && !bool(cr, "aborted")) {
                activeCases.add(cr);
            }
        }
        String activeMode = host.selectedBulkMode == null ? "propose" : host.selectedBulkMode;
        if ("assign".equals(activeMode) && activeCases.isEmpty()) activeMode = "propose";
        if (!"propose".equals(activeMode) && !"assign".equals(activeMode) && !"create".equals(activeMode)) {
            activeMode = "propose";
        }
        host.selectedBulkMode = activeMode;

        HTMLElement bulkBar = add(panel, "div", "");
        bulkBar.className = "issue-bulk-bar";

        HTMLElement bulkStatus = add(bulkBar, "div", "");
        bulkStatus.className = "issue-bulk-status";

        HTMLElement modeBar = add(bulkBar, "md-chip-set", "");
        modeBar.className = "issue-bulk-mode-bar";
        modeBar.setAttribute("role", "group");
        modeBar.setAttribute("aria-label", Labels.t("cases.bulkModeLabel", "선택 이슈 처리 방식"));

        Map<String, HTMLElement> modeChips = new LinkedHashMap<>();
        Map<String, HTMLElement> modePanels = new LinkedHashMap<>();

        // Mode 1: Propose case draft to Decision Inbox
        HTMLElement proposePanel = add(bulkBar, "div", "");
        proposePanel.className = "issue-bulk-panel issue-bulk-quick";
        proposePanel.setAttribute("data-bulk-panel", "propose");
        add(proposePanel, "p", Labels.t("cases.bulkModeProposeDesc",
                "코디네이터가 선택한 이슈를 분석해 목표·배경 초안을 작성하고 결정 수신함(/inbox)에 승인 대기 카드로 올립니다."))
                .className = "issue-bulk-mode-desc";
        HTMLElement proposeActions = add(proposePanel, "div", "");
        proposeActions.className = "issue-bulk-panel-actions";
        HTMLElement proposeBtn = actionWithIcon(proposeActions, Labels.t("cases.bulkModeProposeBtn", "수신함에 초안 제안 올리기"), () -> {
            if (host.selectedIssueIds.isEmpty()) return;
            JSONObject body = new JSONObject();
            JSONArray idsArr = new JSONArray();
            int idx = 0;
            for (String selId : host.selectedIssueIds) idsArr.set(idx++, new JSONString(selId));
            body.put("issue_ids", idsArr);
            host.selectedIssueIds.clear();
            host.triageOpen = true;
            Cases.currentGateway.proposeIssues(body.toString());
        }, true, Icons.LIGHTBULB, false);
        proposeBtn.id = "submit-propose-issues";
        proposeBtn.setAttribute("title", Labels.t("cases.s182", "체크한 이슈가 있으면 묶어서 한 건으로 제안하고, 없으면 미연결 이슈 전체를 결정 수신함에 제안합니다."));
        modePanels.put("propose", proposePanel);

        // Mode 2: Assign selected issues to an existing case
        final HTMLElement[] assignBtnHolder = new HTMLElement[]{null};
        if (!activeCases.isEmpty()) {
            HTMLElement assignPanel = add(bulkBar, "div", "");
            assignPanel.className = "issue-bulk-panel issue-bulk-assign";
            assignPanel.setAttribute("data-bulk-panel", "assign");
            add(assignPanel, "p", Labels.t("cases.bulkModeAssignDesc",
                    "선택한 이슈를 이미 진행 중인 기존 케이스에 병합합니다."))
                    .className = "issue-bulk-mode-desc";

            HTMLElement assignRow = add(assignPanel, "div", "");
            assignRow.className = "issue-bulk-assign-row";

            HTMLElement targetSelect = (HTMLElement) DomGlobal.document.createElement("md-outlined-select");
            targetSelect.id = "assign-target-case";
            targetSelect.setAttribute("clamp-menu-width", "");
            targetSelect.setAttribute("label", Labels.t("cases.s128", "연결할 기존 케이스"));
            Icons.slot(targetSelect, "leading-icon", Icons.DIAGRAM_PROJECT);
            boolean matchedTarget = false;
            for (JSONObject cr : activeCases) {
                if (!host.selectedAssignTargetCase.isEmpty() && host.selectedAssignTargetCase.equals(str(cr, "case_id"))) {
                    matchedTarget = true;
                    break;
                }
            }
            Map<String, String> fullLabelsByCase = new LinkedHashMap<>();
            String initialTitle = "";
            for (int ci = 0; ci < activeCases.size(); ci++) {
                JSONObject cr = activeCases.get(ci);
                String cid = str(cr, "case_id");
                String cZone = str(cr, "zone");
                String cGoal = str(cr, "goal").trim();
                boolean isSel = matchedTarget ? cid.equals(host.selectedAssignTargetCase) : (ci == 0);
                String fullLabel = cGoal.isEmpty()
                        ? (cid + " [" + cZone + "]")
                        : (cid + " [" + cZone + "] - " + cGoal);
                String shortGoal = host.truncateOptionLabel(cGoal, 28);
                String displayText = shortGoal.isEmpty()
                        ? cid
                        : (cid + " · " + shortGoal);
                fullLabelsByCase.put(cid, fullLabel);
                if (isSel) initialTitle = fullLabel;
                host.appendSelectOption(targetSelect, cid, fullLabel, isSel, fullLabel, displayText);
            }
            if (!initialTitle.isEmpty()) targetSelect.setAttribute("title", initialTitle);
            targetSelect.addEventListener("change", evt -> {
                String picked = fieldValue(targetSelect).trim();
                host.selectedAssignTargetCase = picked;
                String full = fullLabelsByCase.get(picked);
                if (full != null) targetSelect.setAttribute("title", full);
            });
            assignRow.appendChild(targetSelect);

            HTMLElement assignBtn = actionWithIcon(assignRow, Labels.t("cases.s129", "기존 케이스에 연결"), () -> {
                if (host.selectedIssueIds.isEmpty()) return;
                String targetCid = fieldValue(targetSelect).trim();
                if (targetCid.isEmpty()) return;
                JSONObject body = new JSONObject();
                body.put("mode", new JSONString("assign_existing_case"));
                JSONArray idsArr = new JSONArray();
                int idx = 0;
                for (String selId : host.selectedIssueIds) idsArr.set(idx++, new JSONString(selId));
                body.put("issue_ids", idsArr);
                body.put("case_id", new JSONString(targetCid));
                host.selectedIssueIds.clear();
                host.triageOpen = true;
                Cases.currentGateway.triageIssues(body.toString());
            }, true, Icons.ARROW_RIGHT, false);
            assignBtn.id = "submit-assign-issues";
            assignBtnHolder[0] = assignBtn;
            modePanels.put("assign", assignPanel);
        }

        // Mode 3: Create new case immediately from selected issues
        HTMLElement bundleBox = add(bulkBar, "div", "");
        bundleBox.className = "issue-bulk-panel issue-bulk-create";
        bundleBox.setAttribute("data-bulk-panel", "create");
        add(bundleBox, "p", Labels.t("cases.bulkModeCreateDesc",
                "수신함을 거치지 않고 직접 목표를 입력해 바로 새 케이스를 생성합니다."))
                .className = "issue-bulk-mode-desc";

        HTMLElement bPrimary = add(bundleBox, "div", "");
        bPrimary.className = "issue-bulk-create-row";

        HTMLElement bGoal = host.textField(bPrimary, Labels.t("cases.s124", "선택한 이슈로 새 케이스 만들기 — 해결 목표"),
                Labels.t("cases.s125", "예: 주문 목록 타임아웃 및 지연 관련 유사 이슈 통합 해결"), Icons.COMPASS_DRAFTING);
        bGoal.id = "bundle-case-goal";

        HTMLDetailsElement bMore = (HTMLDetailsElement) DomGlobal.document.createElement("details");
        bMore.className = "issue-bulk-more";
        add(bMore, "summary", Labels.t("cases.bulkMoreOptions", "세부 옵션 (케이스 ID · 구역 · 컴패니언 · 세션 · 상세 배경)"));

        HTMLElement bForm = add(bMore, "div", "");
        bForm.className = "form-grid";

        HTMLElement bCaseId = host.textField(bForm, Labels.t("cases.s200", "케이스 ID (선택)"),
                host.suggestNextCaseId(payload), Icons.FOLDER_OPEN);
        bCaseId.id = "bundle-case-id";

        HTMLElement bZone = (HTMLElement) DomGlobal.document.createElement("md-outlined-select");
        bZone.id = "bundle-case-zone";
        bZone.setAttribute("label", Labels.t("cases.s072", "보안 구역"));
        Icons.slot(bZone, "leading-icon", Icons.LOCK);
        host.appendSelectOption(bZone, "secure", "secure", true);
        if (!"airgapped".equals(tier) && !"vpc-private".equals(tier)) {
            host.appendSelectOption(bZone, "open", "open", false);
        }
        bForm.appendChild(bZone);

        HTMLElement bSeat = (HTMLElement) DomGlobal.document.createElement("md-outlined-select");
        bSeat.id = "bundle-case-seat";
        bSeat.setAttribute("label", Labels.t("cases.s196", "컴패니언 배속"));
        Icons.slot(bSeat, "leading-icon", Icons.USERS);
        bForm.appendChild(bSeat);

        HTMLElement bSessInput = (HTMLElement) DomGlobal.document.createElement("md-outlined-text-field");
        bSessInput.id = "bundle-case-session-input";
        bSessInput.setAttribute("label", Labels.t("cases.s203", "새 세션 ID 직접 입력"));
        bSessInput.setAttribute("placeholder", "case-" + host.suggestNextCaseId(payload));
        Icons.slot(bSessInput, "leading-icon", Icons.CODE_BRANCH);
        bSessInput.setAttribute("hidden", "");

        final boolean[] bundleSessTouched = new boolean[]{false};
        final SessionSuggestBox[] bundleSessBoxHolder = new SessionSuggestBox[]{null};

        Runnable rebuildBundleSessions = () -> {
            if (bundleSessBoxHolder[0] == null) return;
            String curSeat = fieldValue(bSeat).trim();
            List<SessionSuggestBox.SessionItem> items = curSeat.isEmpty()
                    ? new ArrayList<>()
                    : SessionSuggestBox.parseSeatItems(payload, curSeat, null);
            String prefSess = curSeat.isEmpty() ? "default" : SessionSuggestBox.resolvePreferredSession(payload, curSeat, items);
            bundleSessBoxHolder[0].updateItems(curSeat, items, prefSess, prefSess);
        };

        Runnable populateBundleSeats = () -> {
            String curZone = fieldValue(bZone).trim();
            if (curZone.isEmpty()) curZone = "secure";
            bSeat.textContent = "";
            Icons.slot(bSeat, "leading-icon", Icons.USERS);
            host.appendSelectOption(bSeat, "", Labels.t("cases.s197", "자동 추천 컴패니언 배속"), true);
            for (JSONObject st : Cases.compatibleSeatsForCase(payload, curZone)) {
                String sid = str(st, "seat_id");
                host.appendSelectOption(bSeat, sid, seatDisplayName(st) + " (" + str(st, "delegate") + ")", false);
            }
            bundleSessTouched[0] = false;
            rebuildBundleSessions.run();
        };
        populateBundleSeats.run();
        bZone.addEventListener("change", evt -> populateBundleSeats.run());

        SessionSuggestBox bundleSessBox = new SessionSuggestBox(
                bForm,
                "bundle-case-session",
                "bundle-case-session",
                Labels.t("cases.s202", "에이전트 세션 (선택)"),
                bSessInput,
                picked -> bundleSessTouched[0] = true
        );
        bundleSessBoxHolder[0] = bundleSessBox;
        bForm.appendChild(bSessInput);
        rebuildBundleSessions.run();
        bSeat.addEventListener("change", evt -> {
            bundleSessTouched[0] = false;
            bundleSessBox.selectExisting("default");
            rebuildBundleSessions.run();
        });

        HTMLElement bDetails = host.textareaField(bForm,
                Labels.t("cases.s199", "추가 상세 배경 및 제약사항 (선택, Markdown 지원)"),
                Labels.t("cases.s195", "배경 맥락, 수정 대상 파일, 제약 조건, 검증 방법 또는 `- [ ] 작업 단계` 체크리스트를 여러 줄로 자유롭게 적어 주세요."),
                4);
        bDetails.id = "bundle-case-details";
        bDetails.classList.add("form-span-full");

        HTMLElement bundleBtn = actionWithIcon(bPrimary, Labels.t("cases.bulkModeCreateBtn", "즉시 케이스 생성"), () -> {
            if (host.selectedIssueIds.isEmpty()) return;
            String cid = fieldValue(bCaseId).trim();
            String goal = fieldValue(bGoal).trim();
            String details = fieldValue(bDetails).trim();
            if (goal.isEmpty() && details.isEmpty()) { bGoal.focus(); return; }
            JSONObject body = new JSONObject();
            body.put("mode", new JSONString("bundle_new_case"));
            JSONArray idsArr = new JSONArray();
            int idx = 0;
            for (String selId : host.selectedIssueIds) idsArr.set(idx++, new JSONString(selId));
            body.put("issue_ids", idsArr);
            if (!cid.isEmpty()) body.put("case_id", new JSONString(cid));
            body.put("goal", new JSONString(goal));
            if (!details.isEmpty()) body.put("details", new JSONString(details));
            String zVal = fieldValue(bZone).trim();
            body.put("zone", new JSONString(zVal.isEmpty() ? "secure" : zVal));
            String seatVal = fieldValue(bSeat).trim();
            if (!seatVal.isEmpty()) body.put("assigned_seat", new JSONString(seatVal));
            String sessVal = (bundleSessTouched[0] || bundleSessBox.isCreatingNew()) ? bundleSessBox.currentSession() : "";
            if (!sessVal.isEmpty()) body.put("session_id", new JSONString(sessVal));
            body.put("auto_investigate", JSONBoolean.getInstance(true));
            host.selectedIssueIds.clear();
            host.triageOpen = true;
            Cases.currentGateway.triageIssues(body.toString());
        }, true, Icons.PLUS, false);
        bundleBtn.id = "submit-bundle-issues";

        bundleBox.appendChild(bMore);
        modePanels.put("create", bundleBox);

        SubscriptionBag triageBag = SubscriptionBag.forCurrentPage();
        BehaviorSubject<String> bulkMode$ = BehaviorSubject.behavior(host.selectedBulkMode);
        BehaviorSubject<Integer> selectionVersion$ = BehaviorSubject.behavior(0);

        List<String[]> modeDefs = new ArrayList<>();
        modeDefs.add(new String[]{"propose", Labels.t("cases.bulkModePropose", "수신함에 초안 제안")});
        if (!activeCases.isEmpty()) {
            modeDefs.add(new String[]{"assign", Labels.t("cases.bulkModeAssign", "기존 케이스에 연결")});
        }
        modeDefs.add(new String[]{"create", Labels.t("cases.bulkModeCreate", "즉시 케이스 생성")});
        for (String[] def : modeDefs) {
            final String modeKey = def[0];
            HTMLElement chip = add(modeBar, "md-filter-chip", "");
            chip.setAttribute("label", def[1]);
            chip.setAttribute("data-bulk-mode", modeKey);
            chip.className = "issue-bulk-mode-chip";
            chip.addEventListener("click", evt -> bulkMode$.next(modeKey));
            modeChips.put(modeKey, chip);
        }
        triageBag.add(bulkMode$.subscribe(cur -> {
            String nextMode = (cur == null || cur.isEmpty()) ? "propose" : cur;
            host.selectedBulkMode = nextMode;
            for (Map.Entry<String, HTMLElement> e : modeChips.entrySet()) {
                boolean on = e.getKey().equals(nextMode);
                e.getValue().className = "issue-bulk-mode-chip" + (on ? " is-active" : "");
                jsinterop.base.Js.asPropertyMap(e.getValue()).set("selected", on);
                if (on) e.getValue().setAttribute("selected", "");
                else e.getValue().removeAttribute("selected");
            }
            for (Map.Entry<String, HTMLElement> e : modePanels.entrySet()) {
                if (e.getKey().equals(nextMode)) {
                    e.getValue().removeAttribute("hidden");
                    e.getValue().classList.remove("is-entering");
                    final HTMLElement activePanel = e.getValue();
                    DomGlobal.requestAnimationFrame(ts -> activePanel.classList.add("is-entering"));
                } else {
                    e.getValue().setAttribute("hidden", "");
                    e.getValue().classList.remove("is-entering");
                }
            }
        }));

        Runnable syncBulkSelectionState = () -> {
            Integer v = selectionVersion$.getValue();
            selectionVersion$.next((v == null ? 0 : v) + 1);
        };
        triageBag.add(selectionVersion$.subscribe(ignore -> {
            int count = host.selectedIssueIds.size();
            boolean hasSelection = count > 0;
            bulkStatus.className = "issue-bulk-status " + (hasSelection ? "is-active" : "is-empty");
            bulkStatus.textContent = "";
            if (!hasSelection) {
                add(bulkStatus, "span", Labels.t("cases.bulkSelectPrompt", "0건 선택됨 — 아래 작업을 실행하려면 위 이슈를 먼저 체크하세요."))
                        .className = "issue-bulk-empty-hint";
            } else {
                HTMLElement headRow = add(bulkStatus, "div", "");
                headRow.className = "issue-selected-head";
                add(headRow, "span", Labels.t("cases.bulkSelectedLabel", "선택된 이슈") + " (" + count + ")")
                        .className = "issue-selected-count";
                HTMLElement clearAllBtn = add(headRow, "md-text-button", Labels.t("cases.bulkClearSelected", "전체 해제"));
                clearAllBtn.setAttribute("type", "button");
                clearAllBtn.className = "issue-selected-clear-btn";
                clearAllBtn.addEventListener("click", evt -> {
                    host.selectedIssueIds.clear();
                    for (HTMLElement r : issueRows.values()) {
                        elemental2.dom.Element cbEl = r.querySelector(".issue-triage-cb");
                        if (cbEl != null) setChecked(cbEl, false);
                    }
                    syncBulkSelectionState.run();
                });

                HTMLElement chipWrap = add(bulkStatus, "div", "");
                chipWrap.className = "issue-selected-chips";
                for (String selId : new ArrayList<>(host.selectedIssueIds)) {
                    final String targetId = selId;
                    HTMLElement chip = add(chipWrap, "span", "");
                    chip.className = "issue-selected-chip";
                    chip.setAttribute("data-selected-issue", targetId);
                    String t = issueTitles.getOrDefault(targetId, "");
                    chip.setAttribute("title", t.isEmpty() ? targetId : (targetId + " — " + t));
                    add(chip, "code", targetId);
                    HTMLElement rmBtn = add(chip, "button", "×");
                    rmBtn.setAttribute("type", "button");
                    rmBtn.className = "issue-selected-chip-remove";
                    rmBtn.setAttribute("aria-label", Labels.t("cases.bulkRemoveSelected", "선택 해제: ") + targetId);
                    rmBtn.addEventListener("click", evt -> {
                        host.selectedIssueIds.remove(targetId);
                        HTMLElement r = issueRows.get(targetId);
                        if (r != null) {
                            elemental2.dom.Element cbEl = r.querySelector(".issue-triage-cb");
                            if (cbEl != null) setChecked(cbEl, false);
                        }
                        syncBulkSelectionState.run();
                    });
                }
            }
            for (HTMLElement btn : new HTMLElement[]{proposeBtn, assignBtnHolder[0], bundleBtn}) {
                if (btn == null) continue;
                if (hasSelection) btn.removeAttribute("disabled");
                else btn.setAttribute("disabled", "");
            }
        }));
        syncBulkRef[0] = syncBulkSelectionState;

        root().appendChild(panel);
        if (!focus.isEmpty() && issueRows.containsKey(focus)) {
            DomGlobal.requestAnimationFrame(ts -> panel.scrollIntoView());
        }
    }


}
