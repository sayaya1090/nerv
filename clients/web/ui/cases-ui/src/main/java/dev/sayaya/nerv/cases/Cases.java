package dev.sayaya.nerv.cases;

import dev.sayaya.nerv.components.Icons;
import dev.sayaya.nerv.components.Labels;
import dev.sayaya.nerv.components.SessionSuggestBox;

import com.google.gwt.core.client.EntryPoint;
import com.google.gwt.http.client.URL;
import com.google.gwt.json.client.JSONArray;
import com.google.gwt.json.client.JSONBoolean;
import com.google.gwt.json.client.JSONObject;
import com.google.gwt.json.client.JSONString;
import com.google.gwt.json.client.JSONValue;
import dev.sayaya.nerv.bridge.Host;
import dev.sayaya.nerv.components.FlowGraph;
import dev.sayaya.nerv.components.SquadMatrix;
import dev.sayaya.nerv.components.View.CasePipelineRow;
import dev.sayaya.nerv.components.View.CaseStepItem;
import elemental2.dom.DomGlobal;
import elemental2.dom.HTMLDetailsElement;
import elemental2.dom.HTMLElement;
import elemental2.dom.HTMLInputElement;
import elemental2.dom.KeyboardEvent;
import jsinterop.base.Js;

import java.util.ArrayList;
import java.util.HashMap;
import java.util.LinkedHashSet;
import java.util.List;
import java.util.Map;
import java.util.Set;

import static dev.sayaya.nerv.components.View.*;

public class Cases implements EntryPoint {
    private boolean createOpen = false;
    private final IssueFilters issueFilters = new IssueFilters();
    private boolean triageOpen = false;
    private boolean showClosedIssues = false;
    private boolean attachOpen = false;
    private boolean opsOpen = false;
    private boolean steerOpen = false;
    private boolean archiveOpen = false;
    private String archiveQuery = "";
    private String selectedAssignTargetCase = "";
    private final Set<String> selectedIssueIds = new LinkedHashSet<>();
    private final Map<String, String> lastFindingsByCase = new HashMap<>();
    private final Map<String, String> activeTabByCase = new HashMap<>();
    private JSONObject payloadForSessionTitles;

    public void onModuleLoad() { Host.register("cases", this::render); }

    private void render(String source, String detail) {
        JSONObject payload = parse(source);
        payloadForSessionTitles = payload;
        List<JSONObject> rows = new ArrayList<>();
        for (JSONValue value : values(payload, "cases")) {
            JSONObject row = value.isObject();
            if (row == null) continue;
            if (!detail.isEmpty() && !detail.equals(str(row, "case_id"))) continue;
            rows.add(row);
        }

        if (detail.isEmpty() && (Host.canManage() || bool(payload, "can_create_workspace_case"))) {
            panel("create", () -> renderCreateCasePanel(payload, rows.isEmpty()), suggestNextCaseId(payload), fields(payload, "deployment_tier", "seats", "workspace_seats", "workspace_projects", "zone", "can_create_workspace_case"));
        }
        if (detail.isEmpty() && (Host.canManage() || bool(payload, "can_sync_workspace_issues") || !values(payload, "issues").isEmpty())) {
            JSONArray targets = new JSONArray();
            for (JSONObject row : rows) {
                if (!bool(row, "aborted")) targets.set(targets.size(), fields(row, "case_id", "zone", "goal"));
            }
            panel("triage", () -> renderIssueTriagePanel(payload, rows), targets, fields(payload, "issues", "seats", "deployment_tier", "connectors", "can_sync_workspace_issues", "can_create_workspace_case"));
        }

        if (rows.isEmpty()) {
            panel("empty", () -> empty(detail.isEmpty() ? Labels.t("cases.s001", "등록된 케이스가 없습니다.") : Labels.t("cases.s002", "이 구역에서 해당 항목을 찾을 수 없습니다.")));
            return;
        }

        if (detail.isEmpty()) {
            renderOverview(payload, rows, obj(payload, "squad_matrix"));
        } else {
            renderDetail(rows.get(0), payload);
        }
    }

    private String resolveCaseSessionTitle(String seatId, String sessionId, String caseGoal) {
        return SessionSuggestBox.resolveSessionTitle(payloadForSessionTitles, seatId, sessionId, caseGoal);
    }

    private void appendSessionBadge(HTMLElement parent, String seatId, String sessionId, String caseGoal) {
        if (sessionId == null || sessionId.isEmpty()) return;
        String sessTitle = resolveCaseSessionTitle(seatId, sessionId, caseGoal);
        String display = sessTitle.isEmpty() ? sessionId : sessTitle;
        HTMLElement sBadge = add(parent, "small", "");
        sBadge.className = "case-session-pill";
        sBadge.setAttribute("data-tone", "neutral");
        Icons.inline(sBadge, Icons.CODE_BRANCH);
        add(sBadge, "span", display).className = "pill-text";
        sBadge.title = display.equals(sessionId) ? sessionId : (display + " (" + sessionId + ")");
        sBadge.setAttribute("data-session-id", sessionId);
    }

    private static String suggestNextCaseId(JSONObject payload) {
        int maxNum = 0;
        Set<String> existing = new LinkedHashSet<>();
        for (JSONValue v : values(payload, "cases")) {
            JSONObject r = v.isObject();
            if (r == null) continue;
            String up = str(r, "case_id").trim().toUpperCase();
            existing.add(up);
            if (up.startsWith("CASE-") && up.length() > 5 && up.length() <= 11) {
                String digits = up.substring(5);
                boolean ok = true;
                int n = 0;
                for (int i = 0; i < digits.length(); i++) {
                    char ch = digits.charAt(i);
                    if (ch < '0' || ch > '9') { ok = false; break; }
                    n = n * 10 + (ch - '0');
                }
                if (ok && n > maxNum) maxNum = n;
            }
        }
        int next = maxNum + 1;
        while (true) {
            String cand = next >= 100 ? ("CASE-" + next) : ("CASE-" + (next < 10 ? "0" + next : String.valueOf(next)));
            if (!existing.contains(cand)) return cand;
            next++;
        }
    }

    private void renderCreateCasePanel(JSONObject payload, boolean autoOpenEmptyWorkspace) {
        String deploymentTier = str(payload, "deployment_tier");
        boolean isWorkspaceScoped = bool(payload, "can_create_workspace_case") && !Host.canManage();
        String suggestedId = suggestNextCaseId(payload);
        HTMLDetailsElement panel = (HTMLDetailsElement) DomGlobal.document.createElement("details");
        panel.className = "flow-panel form-panel new-case-panel";
        if (createOpen || (isWorkspaceScoped && autoOpenEmptyWorkspace)) panel.open = true;
        panel.addEventListener("toggle", evt -> createOpen = panel.open);

        HTMLElement sum = add(panel, "summary", "");
        sum.className = "form-summary";
        Icons.inline(sum, Icons.PLUS);
        add(sum, "span", Labels.t("cases.createPanelTitle", "새 케이스 등록"));

        HTMLElement grid = add(panel, "div", "");
        grid.className = "form-grid";

        HTMLElement seatSelect = (HTMLElement) DomGlobal.document.createElement("md-outlined-select");
        seatSelect.id = "new-case-seat";
        seatSelect.setAttribute("label", Labels.t("cases.s196", "담당 에이전트 배속"));
        Icons.slot(seatSelect, "leading-icon", Icons.USERS);

        HTMLElement zoneSelect = (HTMLElement) DomGlobal.document.createElement("md-outlined-select");
        zoneSelect.id = "new-case-zone";
        zoneSelect.setAttribute("label", Labels.t("cases.s072", "보안 구역"));
        Icons.slot(zoneSelect, "leading-icon", Icons.LOCK);
        appendSelectOption(zoneSelect, "secure", "secure", true);
        if (!"airgapped".equals(deploymentTier) && !"vpc-private".equals(deploymentTier)) {
            appendSelectOption(zoneSelect, "open", "open", false);
        }

        HTMLElement newCaseSessInput = (HTMLElement) DomGlobal.document.createElement("md-outlined-text-field");
        newCaseSessInput.id = "new-case-session-input";
        newCaseSessInput.setAttribute("label", Labels.t("cases.s203", "새 세션 ID 직접 입력"));
        newCaseSessInput.setAttribute("placeholder", "case-" + suggestedId);
        Icons.slot(newCaseSessInput, "leading-icon", Icons.CODE_BRANCH);
        newCaseSessInput.setAttribute("hidden", "");

        final boolean[] createSessTouched = new boolean[]{false};
        final SessionSuggestBox[] createSessBoxHolder = new SessionSuggestBox[]{null};

        Runnable rebuildCreateSessions = () -> {
            if (createSessBoxHolder[0] == null) return;
            String curSeat = fieldValue(seatSelect).trim();
            List<SessionSuggestBox.SessionItem> items = curSeat.isEmpty()
                    ? new ArrayList<>()
                    : SessionSuggestBox.parseSeatItems(payload, curSeat, null);
            String prefSess = curSeat.isEmpty() ? "default" : SessionSuggestBox.resolvePreferredSession(payload, curSeat, items);
            createSessBoxHolder[0].updateItems(curSeat, items, prefSess, prefSess);
        };

        Runnable populateSeatsForZone = () -> {
            String curZone = fieldValue(zoneSelect).trim();
            if (curZone.isEmpty()) curZone = "secure";
            seatSelect.textContent = "";
            Icons.slot(seatSelect, "leading-icon", Icons.USERS);
            appendSelectOption(seatSelect, "", Labels.t("cases.s197", "자동 추천 좌석 배속"), true);
            for (JSONValue sv : values(payload, "seats")) {
                JSONObject st = sv.isObject();
                if (st != null && curZone.equals(str(st, "zone"))) {
                    String sid = str(st, "seat_id");
                    appendSelectOption(seatSelect, sid, sid + " (" + str(st, "delegate") + ")", false);
                }
            }
            createSessTouched[0] = false;
            rebuildCreateSessions.run();
        };
        populateSeatsForZone.run();
        zoneSelect.addEventListener("change", evt -> populateSeatsForZone.run());
        grid.appendChild(seatSelect);

        HTMLElement project = add(grid,"md-outlined-select","");
        project.setAttribute("label",Labels.t("menu.projects","프로젝트"));
        appendSelectOption(project,"",Labels.t("cases.noProject","프로젝트 미지정"),true);
        for (JSONValue value : values(payload,"workspace_projects")) {
            JSONObject pr = value.isObject();
            if (pr != null) appendSelectOption(project,str(pr,"project_id"),str(pr,"name"),false);
        }
        if (values(payload,"workspace_projects").isEmpty()) project.setAttribute("hidden","");
        HTMLElement goalInput = textField(grid, Labels.t("cases.s193", "목표 요약 (필수)"),
                Labels.t("cases.s074", "예: 결제 웹훅 지연 원인 조사 및 수정"), Icons.COMPASS_DRAFTING);
        goalInput.id = "new-case-goal";
        goalInput.classList.add("form-span-full");

        HTMLElement detailsInput = textareaField(grid,
                Labels.t("cases.s194", "상세 배경, 재현 조건 및 요구사항 (선택, Markdown 지원)"),
                Labels.t("cases.s195", "배경 맥락, 수정 대상 파일, 제약 조건, 검증 방법 또는 `- [ ] 작업 단계` 체크리스트를 자유롭게 적어 주세요."),
                4);
        detailsInput.id = "new-case-details";
        detailsInput.classList.add("form-span-full");

        HTMLDetailsElement advPanel = (HTMLDetailsElement) DomGlobal.document.createElement("details");
        advPanel.className = "rel-advanced form-span-full";
        HTMLElement advSum = add(advPanel, "summary", Labels.t("cases.advanced", "고급 설정 (케이스 ID, 세션, 보안 구역, 이슈 참조, 시간/비용 한도)"));
        advSum.className = "rel-advanced-summary";
        HTMLElement advGrid = add(advPanel, "div", "");
        advGrid.className = "form-grid";

        advGrid.appendChild(zoneSelect);

        SessionSuggestBox createSessBox = new SessionSuggestBox(
                advGrid,
                "new-case-session",
                "new-case-session",
                Labels.t("cases.s202", "에이전트 세션 (선택)"),
                newCaseSessInput,
                picked -> createSessTouched[0] = true
        );
        createSessBoxHolder[0] = createSessBox;
        advGrid.appendChild(newCaseSessInput);
        rebuildCreateSessions.run();
        seatSelect.addEventListener("change", evt -> {
            createSessTouched[0] = false;
            createSessBox.selectExisting("default");
            rebuildCreateSessions.run();
        });

        HTMLElement idInput = textField(advGrid, Labels.t("cases.s200", "케이스 ID (선택 - 비워두면 자동 채번)"),
                Labels.t("cases.s201", "자동 생성 (예: ") + suggestedId + ")", Icons.FOLDER_OPEN);
        idInput.id = "new-case-id";

        HTMLElement extInput = textField(advGrid, Labels.t("cases.s075", "연결된 이슈 참조 (선택)"), "github:acme/orders-service#155", Icons.CODE_BRANCH);
        extInput.id = "new-case-ext";

        HTMLElement minInput = textField(advGrid, Labels.t("cases.s076", "시간 한도 (분)"), "45", Icons.CLOCK);
        minInput.id = "new-case-minutes";
        setFieldValue(minInput, "45");

        HTMLElement costInput = textField(advGrid, Labels.t("cases.s077", "비용 한도 (USD)"), "2.0", Icons.BOLT);
        costInput.id = "new-case-cost";
        setFieldValue(costInput, "2.0");

        grid.appendChild(advPanel);

        HTMLElement actions = add(panel, "div", "");
        actions.className = "form-actions";
        actionWithIcon(actions, Labels.t("cases.s078", "새 케이스 만들기"), () -> {
            String cid = fieldValue(idInput).trim();
            String goal = fieldValue(goalInput).trim();
            String details = fieldValue(detailsInput).trim();
            if (goal.isEmpty() && details.isEmpty()) { goalInput.focus(); return; }
            int mins = 45;
            try { mins = Integer.parseInt(fieldValue(minInput).trim()); } catch (Exception ignored) {}
            double cost = 2.0;
            try { cost = Double.parseDouble(fieldValue(costInput).trim()); } catch (Exception ignored) {}
            createOpen = false;
            String pickedSess = (createSessTouched[0] || createSessBox.isCreatingNew()) ? createSessBox.currentSession() : "";
            Host.createCase(cid, goal, details, fieldValue(seatSelect), pickedSess, fieldValue(zoneSelect), fieldValue(extInput), mins, cost,fieldValue(project));
        }, true, Icons.PLUS, false).id = "submit-new-case";

        root().appendChild(panel);
    }

    private void renderIssueTriagePanel(JSONObject payload, List<JSONObject> caseRows) {
        List<JSONObject> issues = new ArrayList<>();
        int activeIssues = 0;
        Set<String> presentAssignable = new LinkedHashSet<>();
        for (JSONValue v : values(payload, "issues")) {
            JSONObject iss = v.isObject();
            if (iss == null || bool(iss, "archived")) continue;
            issues.add(iss);
            String st = str(iss, "status");
            String iid = str(iss, "issue_id");
            boolean finalized = "wontfix".equals(st) || "released".equals(st);
            if (!finalized) {
                activeIssues++;
                presentAssignable.add(iid);
            }
        }
        selectedIssueIds.retainAll(presentAssignable);
        boolean canSyncWsIssues = bool(payload, "can_sync_workspace_issues");
        boolean hasAnyConnector = !values(payload, "connectors").isEmpty();
        if (issues.isEmpty() && !canSyncWsIssues) return;

        String tier = str(payload, "deployment_tier");
        List<JSONObject> seats = new ArrayList<>();
        for (JSONValue sv : values(payload, "seats")) {
            if (sv.isObject() != null) seats.add(sv.isObject());
        }
        Set<String> verifiedCaseIds = new LinkedHashSet<>();
        for (JSONObject cr : caseRows) {
            String cst = str(cr, "state");
            if ("verified".equals(cst) || ("closed".equals(cst) && !bool(cr, "aborted"))) {
                verifiedCaseIds.add(str(cr, "case_id"));
            }
        }

        HTMLDetailsElement panel = (HTMLDetailsElement) DomGlobal.document.createElement("details");
        panel.className = "flow-panel form-panel issue-triage-panel";
        if (triageOpen) panel.open = true;
        panel.addEventListener("toggle", evt -> triageOpen = panel.open);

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
            HTMLElement syncBtn = actionWithIcon(sumActions, Labels.t("cases.syncIssuesNow", "외부 이슈 지금 동기화"),
                    Host::syncWorkspaceIssues, false, Icons.ARROWS_ROTATE, false);
            syncBtn.id = "sync-issues-btn";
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
        HTMLElement list = add(panel, "div", "");
        list.className = "issue-triage-list";

        final Runnable[] renderRowsRef = new Runnable[]{null};
        renderRowsRef[0] = () -> {
            controls.textContent = "";
            list.textContent = "";
            issueRows.clear();
            if (toggleClosedWrap != null) {
                toggleClosedWrap.textContent = "";
                HTMLElement tglBtn = add(toggleClosedWrap, "md-text-button", showClosedIssues
                        ? Labels.t("cases.hideClosedIssues", "종결된 이슈 숨기기 (" + finalizedCount + "건)")
                        : Labels.t("cases.showClosedIssues", "종결된 이슈 보기 (" + finalizedCount + "건)"));
                tglBtn.id = "toggle-closed-issues-btn";
                Icons.slot(tglBtn, "icon", Icons.CIRCLE_CHECK);
                tglBtn.addEventListener("click", evt -> {
                    evt.preventDefault();
                    evt.stopPropagation();
                    showClosedIssues = !showClosedIssues;
                    if (!panel.open) {
                        panel.open = true;
                        triageOpen = true;
                    }
                    renderRowsRef[0].run();
                });
            }
            List<JSONObject> displayIssues = new ArrayList<>();
            for (JSONObject iss : issues) {
                String st = str(iss, "status");
                boolean finalized = "wontfix".equals(st) || "released".equals(st) || "closed".equals(st);
                if (finalized && !showClosedIssues) continue;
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
                boolean finalized = "wontfix".equals(status) || "released".equals(status) || "closed".equals(status);

                HTMLElement row = add(list, "div", "");
                row.className = "issue-triage-row";
                row.setAttribute("data-issue-row", iid);
                issueRows.put(iid, row);

                HTMLElement head = add(row, "div", "");
                head.className = "issue-triage-head";

                HTMLInputElement cb = (HTMLInputElement) DomGlobal.document.createElement("input");
                cb.type = "checkbox";
                cb.className = "issue-triage-cb";
                cb.setAttribute("data-issue-id", iid);
                cb.setAttribute("aria-label", Labels.t("cases.s132", "이슈 선택: ") + iid);
                cb.disabled = finalized;
                cb.checked = !finalized && selectedIssueIds.contains(iid);
                cb.addEventListener("change", evt -> {
                    if (cb.checked) selectedIssueIds.add(iid);
                    else selectedIssueIds.remove(iid);
                });
                head.appendChild(cb);

                add(head, "code", iid);
                HTMLElement stBadge = add(head, "small", status + (sev.isEmpty() ? "" : " / " + sev));
                stBadge.setAttribute("data-tone", finalized ? "done" : ("critical".equals(sev) || "high".equals(sev) ? "warn" : "active"));
                add(head, "small", issZone).setAttribute("data-tone", "open".equals(issZone) ? "warn" : "neutral");
                if (tainted) {
                    add(head, "small", Labels.t("cases.s130", "외부 오염 주의")).setAttribute("data-tone", "error");
                }
                if (!activeCase.isEmpty()) {
                    HTMLElement caseBadge = add(head, "small", Labels.t("cases.s131", "연결 케이스: ") + activeCase);
                    caseBadge.setAttribute("data-tone", "active");
                }
                List<JSONValue> issueComments = values(iss, "comments");
                if (!issueComments.isEmpty()) {
                    add(head, "small", Labels.t("cases.issueCommentsBadge", "댓글 ") + issueComments.size() + Labels.t("cases.s005", "건"))
                            .setAttribute("data-tone", "neutral");
                }
                if (!finalized) {
                    HTMLElement quickDel = add(head, "md-text-button", Labels.t("cases.quickDismissIssue", "제거"));
                    quickDel.className = "quick-close-issue-btn";
                    quickDel.style.setProperty("margin-left", "auto");
                    Icons.slot(quickDel, "icon", Icons.TRASH_CAN);
                    quickDel.addEventListener("click", evt -> {
                        JSONObject body = new JSONObject();
                        body.put("resolution", new JSONString("not_needed"));
                        body.put("push_external", JSONBoolean.getInstance(false));
                        triageOpen = true;
                        selectedIssueIds.remove(iid);
                        Host.closeIssue(iid, body.toString());
                    });
                }

                add(row, "strong", title).className = "issue-triage-title";
                externalLinks(row, values(iss, "external_links"));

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
                        renderMarkdown(commentBody, str(cm, "body"));
                    }
                }

                if (!resNote.isEmpty()) {
                    String prefix = closedBy.isEmpty() ? "" : ("[" + closedBy + "] ");
                    add(row, "p", prefix + resNote).className = "issue-resolution-note";
                }

                HTMLDetailsElement edit = (HTMLDetailsElement) add(row, "details", "");
                add(edit, "summary", Labels.t("cases.issueTag.edit", "처리 유형 지정"));
                HTMLElement choice = add(edit, "md-outlined-select", "");
                choice.setAttribute("label", Labels.t("cases.issueTag.handling", "처리 유형"));
                String override = str(iss, "handling_override");
                appendSelectOption(choice, "", Labels.t("cases.issueTag.auto", "자동 분류 사용"), override.isEmpty());
                for (String type : new String[]{"defect", "environment", "enhancement", "question", "other", "unclassified"}) {
                    appendSelectOption(choice, type, Labels.t("cases.issueTag." + type, type), override.equals(type));
                }
                choice.addEventListener("change", evt -> {
                    JSONObject body = new JSONObject();
                    body.put("mode", new JSONString("set_handling"));
                    body.put("handling", new JSONString(fieldValue(choice)));
                    JSONArray ids = new JSONArray();
                    ids.set(0, new JSONString(iid));
                    body.put("issue_ids", ids);
                    Host.triageIssues(body.toString());
                });
                if (!finalized) {
                    HTMLDetailsElement closeBox = (HTMLDetailsElement) DomGlobal.document.createElement("details");
                    closeBox.className = "inquiry-box close-issue-box";
                    closeBox.setAttribute("data-close-issue", iid);

                    HTMLElement cSum = add(closeBox, "summary", "");
                    cSum.className = "form-summary";
                    Icons.inline(cSum, Icons.CIRCLE_CHECK);
                    add(cSum, "span", Labels.t("cases.s112", "에이전트 댓글 작성 및 이슈 종결"));

                    HTMLElement cGrid = add(closeBox, "div", "");
                    cGrid.className = "form-grid";

                    HTMLElement seatSelect = (HTMLElement) DomGlobal.document.createElement("md-outlined-select");
                    seatSelect.className = "close-issue-seat";
                    seatSelect.setAttribute("label", Labels.t("cases.s113", "댓글 작성 좌석 (선택)"));
                    Icons.slot(seatSelect, "leading-icon", Icons.USERS);
                    List<JSONObject> matchingSeats = new ArrayList<>();
                    for (JSONObject st : seats) {
                        if (issZone.equals(str(st, "zone"))) matchingSeats.add(st);
                    }
                    appendSelectOption(seatSelect, "", Labels.t("cases.s114", "코디네이터 기본 안내"), matchingSeats.isEmpty());
                    for (int si = 0; si < matchingSeats.size(); si++) {
                        JSONObject st = matchingSeats.get(si);
                        String sid = str(st, "seat_id");
                        appendSelectOption(seatSelect, sid, sid + " (" + str(st, "delegate") + ")", si == 0);
                    }
                    cGrid.appendChild(seatSelect);

                    HTMLElement resSelect = (HTMLElement) DomGlobal.document.createElement("md-outlined-select");
                    resSelect.className = "close-issue-resolution";
                    resSelect.setAttribute("label", Labels.t("cases.s115", "종결 사유 구분"));
                    Icons.slot(resSelect, "leading-icon", Icons.SHIELD_CHECK);
                    boolean canMarkCompleted = (!activeCase.isEmpty() && verifiedCaseIds.contains(activeCase)) || bool(iss, "externally_verified");
                    appendSelectOption(resSelect, "not_needed", Labels.t("cases.s116", "케이스 불필요 안내 후 종결"), !canMarkCompleted);
                    appendSelectOption(resSelect, "duplicate", Labels.t("cases.s117", "중복 이슈 안내 후 종결"), false);
                    if (canMarkCompleted) {
                        appendSelectOption(resSelect, "completed", Labels.t("cases.s118", "처리 완료 안내 후 종결"), true);
                    }
                    cGrid.appendChild(resSelect);

                    HTMLElement commentInput = textField(cGrid, Labels.t("cases.s119", "종결 안내 댓글 (선택 - 비워두면 에이전트가 자동 작성)"), "", Icons.COMMENT_QUESTION);
                    commentInput.classList.add("form-span-full");
                    commentInput.classList.add("close-issue-comment");

                    final HTMLInputElement pushExtCb;
                    if (!extRef.isEmpty()) {
                        HTMLElement swRow = add(closeBox, "label", "");
                        swRow.className = "switch-row";
                        pushExtCb = (HTMLInputElement) DomGlobal.document.createElement("input");
                        pushExtCb.type = "checkbox";
                        pushExtCb.className = "issue-triage-cb close-issue-push-ext";
                        pushExtCb.checked = hasAnyConnector;
                        swRow.appendChild(pushExtCb);
                        add(swRow, "span", Labels.t("cases.s120", "외부 트래커(GitHub 등)에도 댓글 게시 및 이슈 닫기"));
                    } else {
                        pushExtCb = null;
                    }

                    HTMLElement cAct = add(closeBox, "div", "");
                    cAct.className = "form-actions";
                    HTMLElement closeBtn = actionWithIcon(cAct, Labels.t("cases.s121", "댓글 작성 및 이슈 닫기"), () -> {
                        JSONObject body = new JSONObject();
                        String chosenSeat = fieldValue(seatSelect).trim();
                        if (!chosenSeat.isEmpty()) body.put("seat_id", new JSONString(chosenSeat));
                        String resKind = fieldValue(resSelect).trim();
                        body.put("resolution", new JSONString(resKind.isEmpty() ? "not_needed" : resKind));
                        String cm = fieldValue(commentInput).trim();
                        if (!cm.isEmpty()) body.put("comment", new JSONString(cm));
                        body.put("push_external", JSONBoolean.getInstance(pushExtCb != null && pushExtCb.checked));
                        triageOpen = true;
                        selectedIssueIds.remove(iid);
                        Host.closeIssue(iid, body.toString());
                    }, false, Icons.CIRCLE_CHECK_SOLID, false);
                    closeBtn.classList.add("submit-close-issue");
                    row.appendChild(closeBox);
                }
            }
            issueFilters.bind(controls, list, displayIssues, issueRows, selectedIssueIds);
        };
        renderRowsRef[0].run();
        boolean canOperateTriage = Host.canManage() || bool(payload, "can_create_workspace_case");
        if (!canOperateTriage) {
            root().appendChild(panel);
            return;
        }
        HTMLElement bulkBar = add(panel, "div", "");
        bulkBar.className = "issue-bulk-bar";

        // Row 1: 1-click Auto-propose + inline Assign to existing case
        HTMLElement quickRow = add(bulkBar, "div", "");
        quickRow.className = "issue-bulk-quick";

        HTMLElement proposeBtn = actionWithIcon(quickRow, Labels.t("cases.s183", "결정 수신함에 케이스 제안 올리기"), () -> {
            JSONObject body = new JSONObject();
            if (selectedIssueIds.isEmpty() && issueFilters.active()) {
                for (JSONObject issue : issues) {
                    String id = str(issue, "issue_id");
                    if (!"none".equals(issueRows.get(id).style.display) && presentAssignable.contains(id)
                            && str(issue, "active_case_id").isEmpty()) {
                        selectedIssueIds.add(id);
                    }
                }
                if (selectedIssueIds.isEmpty()) return;
            }
            if (!selectedIssueIds.isEmpty()) {
                JSONArray idsArr = new JSONArray();
                int idx = 0;
                for (String selId : selectedIssueIds) idsArr.set(idx++, new JSONString(selId));
                body.put("issue_ids", idsArr);
                selectedIssueIds.clear();
            }
            triageOpen = true;
            Host.proposeIssues(body.toString());
        }, true, Icons.LIGHTBULB, false);
        proposeBtn.id = "submit-propose-issues";
        proposeBtn.setAttribute("title", Labels.t("cases.s182", "체크한 이슈가 있으면 묶어서 한 건으로 제안하고, 없으면 미연결 이슈 전체를 결정 수신함에 제안합니다."));

        List<JSONObject> activeCases = new ArrayList<>();
        for (JSONObject cr : caseRows) {
            String st = str(cr, "state");
            if (!"closed".equals(st) && !bool(cr, "aborted")) {
                activeCases.add(cr);
            }
        }
        if (!activeCases.isEmpty()) {
            HTMLElement assignInline = add(quickRow, "div", "");
            assignInline.className = "issue-bulk-assign";

            HTMLElement targetSelect = (HTMLElement) DomGlobal.document.createElement("md-outlined-select");
            targetSelect.id = "assign-target-case";
            targetSelect.setAttribute("label", Labels.t("cases.s128", "연결할 기존 케이스"));
            Icons.slot(targetSelect, "leading-icon", Icons.DIAGRAM_PROJECT);
            boolean matchedTarget = false;
            for (JSONObject cr : activeCases) {
                if (!selectedAssignTargetCase.isEmpty() && selectedAssignTargetCase.equals(str(cr, "case_id"))) {
                    matchedTarget = true;
                    break;
                }
            }
            for (int ci = 0; ci < activeCases.size(); ci++) {
                JSONObject cr = activeCases.get(ci);
                String cid = str(cr, "case_id");
                String cZone = str(cr, "zone");
                String cGoal = str(cr, "goal").trim();
                boolean isSel = matchedTarget ? cid.equals(selectedAssignTargetCase) : (ci == 0);
                String fullLabel = cGoal.isEmpty()
                        ? (cid + " [" + cZone + "]")
                        : (cid + " [" + cZone + "] - " + cGoal);
                String shortGoal = truncateOptionLabel(cGoal, 36);
                String displayLabel = shortGoal.isEmpty()
                        ? (cid + " [" + cZone + "]")
                        : (cid + " [" + cZone + "] - " + shortGoal);
                appendSelectOption(targetSelect, cid, displayLabel, isSel, fullLabel);
            }
            targetSelect.addEventListener("change", evt -> selectedAssignTargetCase = fieldValue(targetSelect).trim());
            assignInline.appendChild(targetSelect);

            actionWithIcon(assignInline, Labels.t("cases.s129", "기존 케이스에 연결"), () -> {
                if (selectedIssueIds.isEmpty()) return;
                String targetCid = fieldValue(targetSelect).trim();
                if (targetCid.isEmpty()) return;
                JSONObject body = new JSONObject();
                body.put("mode", new JSONString("assign_existing_case"));
                JSONArray idsArr = new JSONArray();
                int idx = 0;
                for (String selId : selectedIssueIds) idsArr.set(idx++, new JSONString(selId));
                body.put("issue_ids", idsArr);
                body.put("case_id", new JSONString(targetCid));
                selectedIssueIds.clear();
                triageOpen = true;
                Host.triageIssues(body.toString());
            }, false, Icons.ARROW_RIGHT, false).id = "submit-assign-issues";
        }

        // Row 2: Compact inline "Create new case from selected issues" + collapsible advanced options
        HTMLElement bundleBox = add(bulkBar, "div", "");
        bundleBox.className = "issue-bulk-create";

        HTMLElement bPrimary = add(bundleBox, "div", "");
        bPrimary.className = "issue-bulk-create-row";

        HTMLElement bCaseId = textField(bPrimary, Labels.t("cases.s200", "케이스 ID (선택)"),
                suggestNextCaseId(payload), Icons.FOLDER_OPEN);
        bCaseId.id = "bundle-case-id";

        HTMLElement bGoal = textField(bPrimary, Labels.t("cases.s124", "선택한 이슈로 새 케이스 만들기 — 해결 목표"),
                Labels.t("cases.s125", "예: 주문 목록 타임아웃 및 지연 관련 유사 이슈 통합 해결"), Icons.COMPASS_DRAFTING);
        bGoal.id = "bundle-case-goal";

        HTMLDetailsElement bMore = (HTMLDetailsElement) DomGlobal.document.createElement("details");
        bMore.className = "issue-bulk-more";
        add(bMore, "summary", Labels.t("cases.bulkMoreOptions", "세부 옵션 (구역 · 담당 에이전트 · 세션 · 상세 배경)"));

        HTMLElement bForm = add(bMore, "div", "");
        bForm.className = "form-grid";

        HTMLElement bZone = (HTMLElement) DomGlobal.document.createElement("md-outlined-select");
        bZone.id = "bundle-case-zone";
        bZone.setAttribute("label", Labels.t("cases.s072", "보안 구역"));
        Icons.slot(bZone, "leading-icon", Icons.LOCK);
        appendSelectOption(bZone, "secure", "secure", true);
        if (!"airgapped".equals(tier) && !"vpc-private".equals(tier)) {
            appendSelectOption(bZone, "open", "open", false);
        }
        bForm.appendChild(bZone);

        HTMLElement bSeat = (HTMLElement) DomGlobal.document.createElement("md-outlined-select");
        bSeat.id = "bundle-case-seat";
        bSeat.setAttribute("label", Labels.t("cases.s196", "담당 에이전트 배속"));
        Icons.slot(bSeat, "leading-icon", Icons.USERS);
        bForm.appendChild(bSeat);

        HTMLElement bSessInput = (HTMLElement) DomGlobal.document.createElement("md-outlined-text-field");
        bSessInput.id = "bundle-case-session-input";
        bSessInput.setAttribute("label", Labels.t("cases.s203", "새 세션 ID 직접 입력"));
        bSessInput.setAttribute("placeholder", "case-" + suggestNextCaseId(payload));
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
            appendSelectOption(bSeat, "", Labels.t("cases.s197", "자동 추천 좌석 배속"), true);
            for (JSONValue sv : values(payload, "seats")) {
                JSONObject st = sv.isObject();
                if (st != null && curZone.equals(str(st, "zone"))) {
                    String sid = str(st, "seat_id");
                    appendSelectOption(bSeat, sid, sid + " (" + str(st, "delegate") + ")", false);
                }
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

        HTMLElement bDetails = textareaField(bForm,
                Labels.t("cases.s199", "추가 상세 배경 및 제약사항 (선택, Markdown 지원)"),
                Labels.t("cases.s195", "배경 맥락, 수정 대상 파일, 제약 조건, 검증 방법 또는 `- [ ] 작업 단계` 체크리스트를 여러 줄로 자유롭게 적어 주세요."),
                4);
        bDetails.id = "bundle-case-details";
        bDetails.classList.add("form-span-full");

        actionWithIcon(bPrimary, Labels.t("cases.s126", "선택한 이슈로 케이스 만들기"), () -> {
            if (selectedIssueIds.isEmpty()) return;
            String cid = fieldValue(bCaseId).trim();
            String goal = fieldValue(bGoal).trim();
            String details = fieldValue(bDetails).trim();
            if (goal.isEmpty() && details.isEmpty()) { bGoal.focus(); return; }
            JSONObject body = new JSONObject();
            body.put("mode", new JSONString("bundle_new_case"));
            JSONArray idsArr = new JSONArray();
            int idx = 0;
            for (String selId : selectedIssueIds) idsArr.set(idx++, new JSONString(selId));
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
            selectedIssueIds.clear();
            triageOpen = true;
            Host.triageIssues(body.toString());
        }, true, Icons.PLUS, false).id = "submit-bundle-issues";

        bundleBox.appendChild(bMore);

        root().appendChild(panel);
    }

    private static List<CaseStepItem> parseCaseSteps(JSONObject row) {
        List<CaseStepItem> out = new ArrayList<>();
        for (JSONValue v : values(row, "steps")) {
            JSONObject o = v.isObject();
            if (o == null || str(o, "title").trim().isEmpty()) continue;
            CaseStepItem step = new CaseStepItem(
                    str(o, "step_id"),
                    str(o, "title").trim(),
                    str(o, "status").trim(),
                    str(o, "detail").trim(),
                    str(o, "assigned_seat").trim(), str(o,"completion"), str(o,"assigned_session")
            );
            step.todos = o.get("todos") == null ? null : o.get("todos").isArray();
            out.add(step);
        }
        return out;
    }

    private final HTMLElement[] caseLanes = new HTMLElement[4];

    private void renderOverview(JSONObject payload, List<JSONObject> rows, JSONObject squadMatrix) {
        List<JSONObject> activeRows = new ArrayList<>();
        List<JSONObject> archivedRows = new ArrayList<>();
        int finalizedUnarchived = 0;
        for (JSONObject row : rows) {
            if (bool(row, "archived")) {
                archivedRows.add(row);
            } else {
                activeRows.add(row);
                String st = str(row, "state");
                if ("verified".equals(st) || "closed".equals(st) || bool(row, "aborted")) {
                    finalizedUnarchived++;
                }
            }
        }
        final int finalizedCount = finalizedUnarchived;

        if (!activeRows.isEmpty()) {
            List<CasePipelineRow> pipeRows = new ArrayList<>(activeRows.size());
            for (JSONObject row : activeRows) {
                String id = str(row, "case_id");
                String state = str(row, "state");
                List<JSONValue> activeRuns = values(row, "active_runs");
                pipeRows.add(new CasePipelineRow(
                        id,
                        str(row, "goal"),
                        state,
                        stateLabel(state),
                        str(row, "assigned_seat"),
                        !activeRuns.isEmpty(),
                        parseCaseSteps(row),
                        () -> Host.go("/cases/" + URL.encodePathSegment(id))
                ));
            }
            JSONArray pipeline = new JSONArray();
            for (JSONObject row : activeRows) {
                JSONObject item = fields(row, "case_id", "goal", "state", "assigned_seat", "steps");
                item.put("running", JSONBoolean.getInstance(!values(row, "active_runs").isEmpty()));
                pipeline.set(pipeline.size(), item);
            }
            panel("pipeline", () -> dynamicCasePipeline(root(), pipeRows), pipeline);
            panel("squads", () -> SquadMatrix.render(root(), squadMatrix), squadMatrix);
            int[] counts = new int[4];
            for (JSONObject row : activeRows) counts[operationalLaneForRow(row)]++;
            String subtitle = Labels.t("cases.s004", "총 ") + activeRows.size() + Labels.t("cases.s005", "건");
            HTMLElement board = panel("board", () -> {
                HTMLElement lanes = kanbanBoard(
                        root(),
                        "CASE KANBAN BOARD",
                        Labels.t("cases.s003", "진행 단계별 케이스 칸반"),
                        subtitle,
                        "case-board"
                );
                HTMLElement laneQueue = kanbanLaneWithIcon(lanes, Labels.t("cases.laneQueue", "대기 및 준비"), "neutral", Icons.CLOCK);
                HTMLElement laneRunning = kanbanLaneWithIcon(lanes, Labels.t("cases.laneRunning", "에이전트 자율 수행 중"), "active", Icons.GEARS);
                HTMLElement laneAttention = kanbanLaneWithIcon(lanes, Labels.t("cases.laneAttention", "관리자 확인 및 조율"), "warn", Icons.SHIELD_CHECK);
                HTMLElement laneDone = kanbanLaneWithIcon(lanes, Labels.t("cases.laneDone", "완료 및 종결"), "done", Icons.CIRCLE_CHECK_SOLID);

                caseLanes[0] = laneQueue;
                caseLanes[1] = laneRunning;
                caseLanes[2] = laneAttention;
                caseLanes[3] = laneDone;
                finishKanban(lanes, counts, 1);
            });
            updateBoardCounts(board, caseLanes, counts, subtitle);

            for (JSONObject row : activeRows) {
                String id = str(row, "case_id");
                String state = str(row, "state");
                List<JSONValue> activeRuns = values(row, "active_runs");
                List<JSONValue> recentOutputs = values(row, "recent_outputs");

                HTMLElement targetLane = caseLanes[operationalLaneForRow(row)];
                String resolvedCardSess = resolveCaseSessionTitle(str(row, "assigned_seat"), str(row, "assigned_session"), str(row, "goal"));
                JSONObject cardInputs = fields(row, "case_id", "goal", "state", "assigned_seat", "assigned_session", "steps", "external_links",
                        "aborted", "can_archive", "archived", "queued", "queue_position", "gates_passed", "gates_total", "appetite", "forecast");
                HTMLElement card = panelAt(targetLane, "card/" + id, () -> renderOverviewCard(payload, row),
                        cardInputs, resolvedCardSess, !activeRuns.isEmpty(), values(row, "steering_notes").size());
                HTMLElement preview = (HTMLElement) card.querySelector(".case-output-slot");
                panelAt(preview, "preview/" + id, () -> renderCaseCardOutputSnippet(root(), activeRuns, recentOutputs), activeRuns, recentOutputs);
            }
        } else {
            panel("empty-active", () -> empty(Labels.t("cases.archiveEmpty", "현재 활성 칸반 보드의 케이스가 모두 아카이브되었습니다.")));
        }

        if (!archivedRows.isEmpty() || (Host.canOperate() && finalizedCount > 0)) {
            JSONArray archInputs = new JSONArray();
            for (JSONObject r : archivedRows) {
                archInputs.set(archInputs.size(), fields(r, "case_id", "goal", "details", "state", "aborted", "assigned_seat", "external_ref", "archived_at"));
            }
            panel("archived", () -> renderArchivedCasesPanel(archivedRows, finalizedCount), archInputs, finalizedCount);
        }
    }

    private void renderArchivedCasesPanel(List<JSONObject> archivedRows, int finalizedUnarchivedCount) {
        HTMLDetailsElement panel = (HTMLDetailsElement) DomGlobal.document.createElement("details");
        panel.id = "archived-cases-panel";
        panel.className = "flow-panel form-panel archived-cases-panel";
        if (archiveOpen || !archiveQuery.trim().isEmpty()) {
            panel.open = true;
        }
        panel.addEventListener("toggle", evt -> archiveOpen = panel.open);

        HTMLElement sum = add(panel, "summary", "");
        sum.className = "form-summary";
        Icons.inline(sum, Icons.BOX_ARCHIVE);
        add(sum, "span", Labels.t("cases.archivedPanelTitle", "아카이브된 케이스 (")
                + archivedRows.size() + Labels.t("cases.s005", "건") + ")");

        HTMLElement bar = add(panel, "div", "");
        bar.className = "archive-toolbar-row";

        HTMLElement searchField = textField(bar,
                Labels.t("cases.archiveSearchLabel", "아카이브된 케이스 검색"),
                Labels.t("cases.archiveSearchPlaceholder", "케이스 ID, 목표, 상세 내용, 담당 에이전트, 이슈 참조로 검색..."),
                Icons.MAGNIFYING_GLASS);
        searchField.id = "archive-case-search";
        if (!archiveQuery.isEmpty()) {
            setFieldValue(searchField, archiveQuery);
        }

        if (Host.canOperate() && finalizedUnarchivedCount > 0) {
            HTMLElement bulkBtn = actionWithIcon(bar,
                    Labels.t("cases.archiveBulk", "완료 및 종결 일괄 아카이브") + " (" + finalizedUnarchivedCount + ")",
                    Host::archiveCompletedCases, false, Icons.BOX_ARCHIVE, false);
            bulkBtn.id = "archive-completed-cases-btn";
        }

        HTMLElement list = add(panel, "div", "");
        list.className = "archived-case-list";

        Runnable redrawList = () -> {
            while (list.firstChild != null) list.removeChild(list.firstChild);
            String q = archiveQuery == null ? "" : archiveQuery.trim().toLowerCase();
            String[] tokens = q.isEmpty() ? new String[0] : q.split("\\s+");
            int shown = 0;
            for (JSONObject row : archivedRows) {
                String id = str(row, "case_id");
                String goal = str(row, "goal");
                String details = str(row, "details");
                String seat = str(row, "assigned_seat");
                String state = str(row, "state");
                String extRef = str(row, "external_ref");
                String blob = (id + " " + goal + " " + details + " " + seat + " " + state + " " + stateLabel(state) + " " + extRef).toLowerCase();
                boolean match = true;
                for (String tok : tokens) {
                    if (!tok.isEmpty() && !blob.contains(tok)) {
                        match = false;
                        break;
                    }
                }
                if (!match) continue;
                shown++;

                HTMLElement item = add(list, "div", "");
                item.className = "archived-case-item";
                item.setAttribute("data-archived-case", id);

                HTMLElement main = add(item, "div", "");
                main.className = "archived-case-main";
                HTMLElement head = add(main, "div", "");
                head.className = "archived-case-head";
                add(head, "code", id);
                String badgeLbl = bool(row, "aborted") ? Labels.t("cases.s068", "중단됨") : stateLabel(state);
                add(head, "small", badgeLbl).setAttribute("data-tone", bool(row, "aborted") ? "warn" : stateTone(state));
                if (!seat.isEmpty()) {
                    add(head, "small", seat).setAttribute("data-tone", "neutral");
                }
                add(main, "strong", goal).className = "issue-triage-title";
                externalLinks(main, values(row, "external_links"));

                HTMLElement acts = add(item, "div", "");
                acts.className = "archived-case-actions";
                if (Host.canOperate()) {
                    HTMLElement unarchBtn = actionWithIcon(acts, Labels.t("cases.unarchive", "아카이브 해제"),
                            () -> Host.archiveCase(id, false), false, Icons.ROTATE_LEFT, false);
                    unarchBtn.classList.add("unarchive-case-btn");
                }
                actionWithIcon(acts, Labels.t("cases.s010", "상세 보기"),
                        () -> Host.go("/cases/" + URL.encodePathSegment(id)), false, Icons.ARROW_RIGHT, true);
            }
            if (shown == 0) {
                String emptyMsg = archivedRows.isEmpty()
                        ? Labels.t("cases.archiveNoMatch", "검색어와 일치하는 아카이브된 케이스가 없습니다.")
                        : Labels.t("cases.archiveNoMatch", "검색어와 일치하는 아카이브된 케이스가 없습니다.");
                add(list, "p", emptyMsg).className = "agent-output-empty";
            }
        };

        searchField.addEventListener("input", evt -> {
            archiveQuery = fieldValue(searchField);
            redrawList.run();
        });
        redrawList.run();
        root().appendChild(panel);
    }

    private void renderOverviewCard(JSONObject payload, JSONObject row) {
        String id = str(row, "case_id");
        String state = str(row, "state");
        List<JSONValue> activeRuns = values(row, "active_runs");
        List<JSONValue> steerNotes = values(row, "steering_notes");
        List<CaseStepItem> caseSteps = parseCaseSteps(row);
        Runnable openDetail = () -> Host.go("/cases/" + URL.encodePathSegment(id));
        HTMLElement c = cardIn(root(), id, str(row, "goal"), stateLabel(state), stateTone(state));
        c.classList.add("kcard");
        c.setAttribute("data-case-id", id);
        makeCardTitleClickable(c, openDetail);
        renderCompactExternalLinks(c, values(row, "external_links"));
        String cardAssignedSeat = str(row, "assigned_seat");
        String cardAssignedSess = str(row, "assigned_session");
        boolean cardQueued = bool(row, "queued");
        int cardQueuePos = (int) num(row, "queue_position");
        if (!activeRuns.isEmpty() || cardQueued || !steerNotes.isEmpty() || !cardAssignedSeat.isEmpty()) {
            HTMLElement pills = add(c, "div", "");
            pills.className = "case-steer-pills";
            if (!cardAssignedSeat.isEmpty()) {
                HTMLElement assignPill = add(pills, "small", "");
                assignPill.className = "case-seat-pill";
                assignPill.setAttribute("data-tone", "neutral");
                Icons.inline(assignPill, Icons.USERS);
                add(assignPill, "span", cardAssignedSeat).className = "pill-text";
                assignPill.title = cardAssignedSeat;
                if (!cardAssignedSess.isEmpty()) {
                    appendSessionBadge(pills, cardAssignedSeat, cardAssignedSess, str(row, "goal"));
                }
            }
            if (!activeRuns.isEmpty()) {
                HTMLElement runPill = add(pills, "small", "");
                runPill.setAttribute("data-tone", "active");
                Icons.inline(runPill, Icons.BOLT);
                add(runPill, "span", Labels.t("cases.s065", "실행 중")).className = "pill-text";
            } else if (cardQueued) {
                HTMLElement queuePill = add(pills, "small", "");
                queuePill.className = "case-queue-pill";
                queuePill.setAttribute("data-tone", "neutral");
                Icons.inline(queuePill, Icons.CLOCK);
                String qLabel = cardQueuePos > 0
                        ? Labels.t("cases.queuedPos", "대기열 #") + cardQueuePos
                        : Labels.t("cases.queued", "실행 대기");
                add(queuePill, "span", qLabel).className = "pill-text";
            }
            if (!steerNotes.isEmpty()) {
                HTMLElement steerPill = add(pills, "small", "");
                steerPill.setAttribute("data-tone", "warn");
                add(steerPill, "span", Labels.t("cases.s149", "추가 지시 ") + steerNotes.size() + Labels.t("cases.s150", "건 등록됨"))
                        .className = "pill-text";
            }
        }
        add(c, "div", "").className = "case-output-slot";
        renderCardStageStepper(c, caseSteps, state);
        populateCaseMetrics(c, row, false);
        HTMLElement cardFoot = add(c, "footer", "");
        boolean isFinal = "verified".equals(state) || "closed".equals(state) || bool(row, "aborted");
        if (Host.canOperate() && !isFinal) {
            HTMLElement steerBtn = actionWithIcon(cardFoot, Labels.t("cases.s148", "추가 지시 보내기"),
                    () -> Host.openCaseSteer(id), "at_risk".equals(state), Icons.COMPASS_DRAFTING, false);
            steerBtn.classList.add("case-steer-shortcut-btn");
        }
        if (Host.canOperate() && bool(row, "can_archive")) {
            HTMLElement archBtn = actionWithIcon(cardFoot, Labels.t("cases.archive", "아카이브"),
                    () -> Host.archiveCase(id, true), false, Icons.BOX_ARCHIVE, false);
            archBtn.classList.add("archive-case-btn");
        }
        actionWithIcon(cardFoot, Labels.t("cases.s010", "상세 보기"), openDetail, false, Icons.ARROW_RIGHT, true);
    }

    private static void renderCompactExternalLinks(HTMLElement parent, List<JSONValue> links) {
        if (links == null || links.isEmpty()) return;
        List<JSONValue> compact = new ArrayList<>(links.size());
        for (JSONValue val : links) {
            JSONObject obj = val == null ? null : val.isObject();
            if (obj == null) continue;
            JSONObject copy = new JSONObject();
            for (String k : obj.keySet()) {
                copy.put(k, obj.get(k));
            }
            String provider = str(obj, "provider");
            String ref = str(obj, "ref");
            String label = str(obj, "label");
            String shortLabel = compactExternalLinkLabel(provider, label.isEmpty() ? ref : label);
            if (!shortLabel.isEmpty()) {
                copy.put("label", new JSONString(shortLabel));
            }
            if (ref.isEmpty() && !label.isEmpty()) {
                copy.put("ref", new JSONString(label));
            }
            compact.add(copy);
        }
        externalLinks(parent, compact);
    }

    private static String compactExternalLinkLabel(String provider, String raw) {
        if (raw == null) return "";
        String s = raw.trim();
        if (s.isEmpty()) return "";
        String[] prefixes = new String[]{
                "GitHub ", "GitLab ", "Jira ", "Linear ", "Sentry ",
                "Alert ", "Slack ", "Confluence ", "Obsidian ", "Argo CD ", "Prometheus "
        };
        for (String p : prefixes) {
            if (s.startsWith(p) && s.length() > p.length()) {
                s = s.substring(p.length()).trim();
                break;
            }
        }
        if (provider != null && !provider.isEmpty() && s.toLowerCase().startsWith(provider.toLowerCase() + ":")) {
            s = s.substring(provider.length() + 1).trim();
        }
        int hashIdx = s.lastIndexOf('#');
        if (hashIdx > 0 && s.indexOf(' ') < 0 && s.indexOf('/') >= 0) {
            return s.substring(hashIdx);
        }
        int bangIdx = s.lastIndexOf('!');
        if (bangIdx > 0 && s.indexOf(' ') < 0 && s.indexOf('/') >= 0) {
            return s.substring(bangIdx);
        }
        return s;
    }

    private static void renderCardStageStepper(HTMLElement parent, List<CaseStepItem> steps, String state) {
        boolean isDone = "verified".equals(state) || "closed".equals(state);
        boolean isAlert = "at_risk".equals(state) || "blocked_on_decision".equals(state);
        HTMLElement bar = add(parent, "div", "");
        bar.className = "stage-stepper card-stage-stepper";
        bar.setAttribute("role", "group");
        bar.setAttribute("aria-label", Labels.t("view.s021", "진행 단계"));
        if (steps == null || steps.isEmpty()) {
            HTMLElement pill = add(bar, "span", "");
            pill.className = "stepper-pill";
            String st = isDone ? "done" : (isAlert ? "alert" : "pending");
            pill.setAttribute("data-step", st);
            if ("done".equals(st)) Icons.inline(pill, Icons.CHECK);
            else if ("alert".equals(st)) Icons.inline(pill, Icons.TRIANGLE_EXCLAMATION_SOLID);
            add(pill, "span", isDone
                    ? Labels.t("view.s020", "검증 통과")
                    : Labels.t("cases.planWaitShort", "단계 수립 대기")).className = "pill-text";
            return;
        }
        int doneCnt = 0;
        int requiredCnt = 0;
        int focalIdx = -1;
        for (int i = 0; i < steps.size(); i++) {
            String st = steps.get(i).status;
            if (!"skipped".equals(st)) requiredCnt++;
            if ("done".equals(st)) doneCnt++;
            else if ("in_progress".equals(st) && focalIdx < 0) focalIdx = i;
        }
        if (focalIdx < 0) {
            for (int i = 0; i < steps.size(); i++) {
                if ("failed".equals(steps.get(i).status)) { focalIdx = i; break; }
            }
        }
        if (focalIdx < 0) {
            for (int i = 0; i < steps.size(); i++) {
                String st = steps.get(i).status;
                if (!"done".equals(st) && !"skipped".equals(st)) { focalIdx = i; break; }
            }
        }
        boolean allDone = requiredCnt > 0 && doneCnt == requiredCnt;
        HTMLElement countPill = add(bar, "span", "");
        countPill.className = "stepper-pill stepper-count-pill";
        countPill.setAttribute("data-step", allDone ? "done" : "pending");
        if (allDone) Icons.inline(countPill, Icons.CHECK);
        add(countPill, "span", doneCnt + " / " + requiredCnt).className = "pill-text";

        if (focalIdx >= 0 && !allDone) {
            CaseStepItem focal = steps.get(focalIdx);
            String stepTone = "failed".equals(focal.status) ? "alert"
                    : ("in_progress".equals(focal.status) ? "active" : "pending");
            HTMLElement stepPill = add(bar, "span", "");
            stepPill.className = "stepper-pill";
            stepPill.setAttribute("data-step", stepTone);
            if ("alert".equals(stepTone)) Icons.inline(stepPill, Icons.TRIANGLE_EXCLAMATION_SOLID);
            else if ("active".equals(stepTone)) Icons.inline(stepPill, Icons.BOLT);
            String shortTitle = compactStepTitle(focal.title);
            stepPill.title = (focalIdx + 1) + ". " + focal.title;
            add(stepPill, "span", (focalIdx + 1) + ". " + shortTitle).className = "pill-text";
        }
    }

    private static String compactStepTitle(String raw) {
        if (raw == null) return "";
        String t = raw.trim();
        while (true) {
            if (t.startsWith("@")) {
                int sp = t.indexOf(' ');
                if (sp > 1 && sp + 1 < t.length()) {
                    t = t.substring(sp + 1).trim();
                    continue;
                }
            }
            if (t.startsWith("[")) {
                int rb = t.indexOf(']');
                if (rb > 1 && rb + 1 < t.length()) {
                    t = t.substring(rb + 1).trim();
                    continue;
                }
            }
            break;
        }
        return t;
    }

    private HTMLElement detailCard, overview, issues, artifacts, runs, runsControls, plan, feedParent;
    private String visibleDetailTab;

    private HTMLElement section(HTMLElement parent, String name) {
        HTMLElement section = add(parent, "div", "");
        section.className = "case-detail-section";
        section.setAttribute("data-case-section", name);
        return section;
    }

    private void renderDetail(JSONObject row, JSONObject payload) {
        String id = str(row, "case_id");
        String state = str(row, "state");
        String focusTarget = Host.consumeSteerFocusCase();
        boolean focusSteer = id.equals(focusTarget);
        if (focusSteer) {
            activeTabByCase.put(id, "runs");
        }

        panel("detail-layout", () -> {
            HTMLElement crumb = add(root(), "nav", "");
            crumb.className = "depth-crumb";
            crumb.setAttribute("aria-label", Labels.t("cases.s011", "계층 경로"));
            String rawBack = Labels.t("cases.s012", "← 전체 케이스");
            HTMLElement backBtn = add(crumb, "md-text-button", rawBack.startsWith("← ") ? rawBack.substring(2) : rawBack);
            backBtn.className = "crumb-back";
            Icons.slot(backBtn, "icon", Icons.ARROW_LEFT);
            backBtn.addEventListener("click", evt -> Host.go("/cases"));
            add(crumb, "span", "›").className = "crumb-sep";
            add(crumb, "strong", id + Labels.t("cases.s013", " 상세")).className = "crumb-current";

            HTMLElement c = card(id, str(row, "goal"), stateLabel(state));
            c.setAttribute("data-case-detail", id);
            detailCard = c;
            HTMLElement stage = add(c, "div", "");
            stage.className = "case-stage-summary";
            HTMLElement tabBar = add(c, "md-tabs", "");
            tabBar.className = "case-detail-tabs";
            String[][] tabs = new String[][]{
                    {"overview", Labels.t("cases.s170", "진행 현황")},
                    {"runs", Labels.t("cases.s173", "수행 기록")},
                    {"resources", Labels.t("cases.s174", "자료 및 고급 제어")}
            };

            for (String[] tab : tabs) {
                String key = tab[0];
                HTMLElement btn = add(tabBar, "md-primary-tab", tab[1]);
                btn.setAttribute("data-case-tab", key);
                btn.className = "case-tab-btn";
            }
            tabBar.addEventListener("change", evt -> {
                Object activeTabObj = Js.asPropertyMap(tabBar).get("activeTab");
                if (activeTabObj instanceof elemental2.dom.Element) {
                    String key = ((elemental2.dom.Element) activeTabObj).getAttribute("data-case-tab");
                    if (key != null && !key.isEmpty()) {
                        selectTab(id, key, false);
                    }
                }
            });
            overview = section(c, "overview");
            runs = section(c, "runs");
            feedParent = add(runs, "div", "");
            feedParent.className = "case-runs-feed-slot";
            runsControls = add(runs, "div", "");
            runsControls.className = "case-runs-controls-slot";
            issues = section(c, "issues");
            artifacts = section(c, "artifacts");
            plan = section(c, "plan");
            detailFooter = add(c, "div", "");
            detailFooter.className = "case-detail-actions";
            visibleDetailTab = null;
        }, id);
        elemental2.dom.Element title = detailCard.querySelector("h2");
        if (!str(row, "goal").equals(title.textContent)) title.textContent = str(row, "goal");
        elemental2.dom.Element badge = detailCard.querySelector("header small");
        if (badge != null && !stateLabel(state).equals(badge.textContent)) badge.textContent = stateLabel(state);
        HTMLElement summary = (HTMLElement) detailCard.querySelector(".case-stage-summary");
        panelAt(summary, "summary-links", () -> externalLinks(root(), values(row, "external_links")), row.get("external_links"));
        HTMLElement track = panelAt(summary, "summary-steps", () -> {
            HTMLElement bar = add(root(), "div", "");
            bar.className = "stage-stepper";
            bar.setAttribute("role", "group");
            bar.setAttribute("aria-label", Labels.t("view.s021", "진행 단계"));
        });
        dynamicStageStepper(track, parseCaseSteps(row), state);

        String resolvedDetailSess = resolveCaseSessionTitle(str(row, "assigned_seat"), str(row, "assigned_session"), str(row, "goal"));
        panelAt(overview, "overview", () -> renderOverviewMetrics(payload, row), resolvedDetailSess,
                fields(payload, "workspaces", "can_assign_case_workspace"),
                fields(row, "workspace_id", "project_id", "details", "assigned_seat", "assigned_session",
                "gates_passed", "gates_total", "appetite", "forecast", "max_retries", "evidence_secured", "pact_id", "gate_tasks", "decisions"));
        List<String> openDecisionIds = new ArrayList<>();
        for (JSONValue item : values(row, "decisions")) {
            JSONObject dec = item.isObject();
            if (dec != null && !bool(dec, "resolved") && !str(dec, "decision_id").isEmpty()) openDecisionIds.add(str(dec, "decision_id"));
        }
        JSONArray linked = new JSONArray();
        for (JSONValue value : values(payload, "issues")) {
            if (id.equals(str(value.isObject(), "active_case_id"))) linked.set(linked.size(), value);
        }
        panelAt(issues, "issues", () -> renderCaseLinkedIssues(root(), id, payload), linked);
        panelAt(artifacts, "submitted-results", () -> {
            if (values(row, "submitted_results").isEmpty()) return;
            HTMLElement section = add(root(), "section", "");
            add(section, "h3", Labels.t("cases.submittedResults", "에이전트 제출 결과"));
            for (JSONValue value : values(row, "submitted_results")) {
                JSONObject result = value.isObject();
                if (result == null) continue;
                HTMLElement item = add(section, "details", "");
                String task = str(result, "todo_id");
                if (task.isEmpty()) task = str(result, "step");
                add(item, "summary", str(result, "seat") + " · " + task);
                renderMarkdown(item, str(result, "report"));
            }
        }, row.get("submitted_results"));
        panelAt(artifacts, "documents", () -> {
            renderDocReferences(root(), values(row, "doc_refs"));
            renderPublishedDocs(root(), values(row, "published_docs"));
        }, fields(row, "doc_refs", "published_docs"));
        boolean finalized = "verified".equals(state) || "closed".equals(state) || bool(row, "aborted");
        if (Host.canManage()) {
            panelAt(artifacts, "attach", () -> renderAttachDocBox(root(), id, openDecisionIds, payload),
                    openDecisionIds, fields(payload, "vaults", "connectors"));
        }
        List<JSONValue> active = values(row, "active_runs"), recent = values(row, "recent_outputs");
        JSONObject routing = fields(payload, "seats", "seat_sessions", "seat_session_meta", "preferred_sessions", "repo_default_branches");
        JSONArray runTargets = targets(active), recentTargets = targets(recent);
        if (Host.canOperate() && str(row,"parent_case").isEmpty()) {
            panelAt(overview, "solve", () -> renderAutonomousSolvePanel(root(), id, row, payload),
                    routing, runTargets, recentTargets,
                    fields(row, "state", "aborted", "zone", "assigned_seat", "assigned_session", "goal", "protected_paths_allowed", "protected_paths_pending"));
            if (!finalized) {
                panelAt(runsControls, "controls", () -> renderMidFlightSteeringCockpit(root(), id, state, row, payload, focusSteer),
                        routing, runTargets, recentTargets, fields(row, "state", "zone", "assigned_seat", "assigned_session", "dag_nodes", "steering_notes"));
            }
            if (Host.canManage()) panelAt(plan, "execution", () -> renderAdvancedCaseOpsPanel(root(), id, row, payload),
                    routing, runTargets, recentTargets, fields(payload, "execution_enabled", "investigate_enabled"),
                    fields(row, "state", "aborted", "zone", "assigned_seat", "assigned_session", "goal", "steering_notes", "pact_id", "pact_ratified", "can_ratify_pact", "ratify_decision_id"));
        }
        if (feedParent != null) {
            renderAgentOutputFeed(feedParent, Host.canOperate() && !finalized ? active : new ArrayList<>(), recent);
        }
        int runsCount = active.size() + recent.size() + values(row, "steering_notes").size();
        int resourcesCount = values(row, "submitted_results").size() + linked.size() + values(row, "doc_refs").size() + values(row, "published_docs").size();
        updateDetailTabLabel("runs", Labels.t("cases.s173", "수행 기록"), runsCount);
        updateDetailTabLabel("resources", Labels.t("cases.s174", "자료 및 고급 제어"), resourcesCount);
        panelAt(detailFooter, "actions", () -> renderDetailActions(id, row), fields(row, "can_export_retro", "can_publish_wiki", "archived", "state", "aborted", "can_archive"));
        panelAt(overview,"relations", () -> {
            String parent = str(row,"parent_case");
            List<JSONValue> jobs = values(row,"peer_work");
            if (parent.isEmpty() && jobs.isEmpty()) return;
            HTMLElement related = add(root(),"section","");
            related.className = "flow-panel";
            add(related,"h3",Labels.t("cases.dependencies","케이스 간 의존관계"));
            JSONObject outcome=obj(row,"handoff_result");
            if (!str(outcome,"text").isEmpty()) renderMarkdown(related,str(outcome,"text"));
            if (!parent.isEmpty()) caseLink(related,Labels.t("cases.requestedBy","요청한 케이스")+" · "+parent,parent);
            for (JSONValue value : jobs) {
                JSONObject job = value.isObject();
                if (job == null) continue;
                if (!str(job,"node").isEmpty()) {
                    add(related,"p",str(job,"node")+"/"+str(job,"to")+" · "+str(job,"request")+" · "+Labels.t("cases.peer."+str(job,"status"),str(job,"status")));
                    continue;
                }
                if (str(job,"child_case").isEmpty()) continue;
                caseLink(related,str(job,"to")+" · "+str(job,"request")+" · "+Labels.t("cases.peer."+str(job,"status"),str(job,"status")),str(job,"child_case"));
            }
        }, row.get("parent_case"),row.get("peer_work"),row.get("handoff_result"));
        panel("graph", () -> {
            HTMLElement graph = renderDynamicCaseStageGraph(id, state, parseCaseSteps(row), values(row,"peer_work"), !finalized && Host.canOperate());
            graph.classList.add("case-stage-panel");
            List<JSONValue> removed = values(row, "removed_steps");
            if (!removed.isEmpty()) {
                HTMLElement history = add(graph, "details", "");
                add(history, "summary", Labels.t("cases.removedSteps", "계획에서 제외된 Todo") + " (" + removed.size() + ")");
                for (JSONValue value : removed) {
                    JSONObject item = value.isObject();
                    if (item != null) add(history, "p", str(item, "title") + " · " + str(item, "removed_at"));
                }
            }
            if (!values(row, "dag_nodes").isEmpty()) graph.setAttribute("data-has-dag", "true");
        }, state, finalized, row.get("steps"), row.get("removed_steps"), row.get("peer_work"), !values(row, "dag_nodes").isEmpty());
        panel("dag", () -> {
            List<JSONValue> nodes = values(row, "dag_nodes");
            if (!nodes.isEmpty()) renderPactDagAndKanban(id, str(row, "pact_id"), nodes);
        }, fields(row, "dag_nodes", "pact_id"));
        selectTab(id, activeTabByCase.getOrDefault(id, "overview"), true);
    }

    private void updateDetailTabLabel(String key, String baseLabel, int count) {
        if (detailCard == null) return;
        elemental2.dom.Element btn = detailCard.querySelector("[data-case-tab=\"" + key + "\"]");
        if (btn == null) return;
        String text = count > 0 ? (baseLabel + " (" + count + ")") : baseLabel;
        if (!text.equals(btn.textContent)) btn.textContent = text;
    }

    private HTMLElement detailFooter;

    private JSONArray targets(List<JSONValue> items) {
        JSONArray result = new JSONArray();
        for (JSONValue value : items) {
            if (value.isObject() != null) result.set(result.size(), fields(value.isObject(), "seat_id", "session_id", "delegate", "task_id"));
        }
        return result;
    }

    private void selectTab(String id, String selected, boolean syncTabBar) {
        if (!"overview".equals(selected) && !"runs".equals(selected) && !"resources".equals(selected)) {
            selected = "overview";
        }
        activeTabByCase.put(id, selected);
        elemental2.dom.Element tabBar = detailCard.querySelector("md-tabs.case-detail-tabs");
        elemental2.dom.NodeList<elemental2.dom.Element> buttons = detailCard.querySelectorAll("[data-case-tab]");
        if (!selected.equals(visibleDetailTab)) {
            int activeIdx = 0;
            for (int i = 0; i < buttons.getLength(); i++) {
                elemental2.dom.Element button = buttons.getAt(i);
                boolean active = selected.equals(button.getAttribute("data-case-tab"));
                if (active) {
                    activeIdx = i;
                    button.setAttribute("data-active", "true");
                } else {
                    button.removeAttribute("data-active");
                }
            }
            if (syncTabBar && tabBar != null) {
                Js.asPropertyMap(tabBar).set("activeTabIndex", activeIdx);
            }
            visibleDetailTab = selected;
        }
        boolean isOverview = "overview".equals(selected);
        boolean isRuns = "runs".equals(selected);
        boolean isResources = "resources".equals(selected);
        setElementVisible(overview, isOverview);
        setElementVisible(runs, isRuns);
        setElementVisible(issues, isResources);
        HTMLElement emptyIssues = (HTMLElement) issues.querySelector(".case-linked-issues-empty");
        setElementVisible(emptyIssues, isResources);
        setElementVisible(artifacts, isResources);
        setElementVisible(plan, isResources);
        elemental2.dom.NodeList<elemental2.dom.Element> graphs = root().querySelectorAll(".flow-panel, .kanban-board");
        for (int i = 0; i < graphs.getLength(); i++) {
            HTMLElement g = (HTMLElement) graphs.getAt(i);
            boolean keepAcrossTabs = g.classList.contains("case-stage-panel");
            setElementVisible(g, keepAcrossTabs || isOverview || isResources);
        }
    }

    private void renderOverviewMetrics(JSONObject payload, JSONObject row) {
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
        }
        HTMLElement metricsGrid = add(root(), "div", "");
        metricsGrid.className = "case-metrics-grid";
        String caseWsId = str(row, "workspace_id").trim();
        if (!caseWsId.isEmpty()) field(metricsGrid, Labels.t("cases.workspace", "워크스페이스"), caseWsId);
        if (!str(row,"project_id").isEmpty()) field(metricsGrid, Labels.t("menu.projects","프로젝트"), str(row,"project_id"));
        String detailAssignedSeat = str(row, "assigned_seat");
        String detailAssignedSess = str(row, "assigned_session");
        if (!detailAssignedSeat.isEmpty()) {
            HTMLElement assignRow = add(metricsGrid, "div", "");
            assignRow.className = "field";
            HTMLElement lbl = add(assignRow, "span", "");
            lbl.className = "field-label";
            Icons.inline(lbl, Icons.USERS);
            lbl.appendChild(DomGlobal.document.createTextNode(Labels.t("cases.s189", "담당 에이전트")));
            HTMLElement chips = add(assignRow, "div", "");
            chips.className = "case-assign-chips";
            HTMLElement seatChip = add(chips, "small", "");
            seatChip.className = "case-seat-pill clickable-pill";
            seatChip.setAttribute("data-tone", "neutral");
            seatChip.setAttribute("role", "link");
            seatChip.setAttribute("tabindex", "0");
            Icons.inline(seatChip, Icons.USERS);
            add(seatChip, "span", detailAssignedSeat).className = "pill-text";
            seatChip.title = detailAssignedSeat;
            final String targetSeatId = detailAssignedSeat;
            seatChip.addEventListener("click", evt -> Host.go("/seats/" + URL.encodePathSegment(targetSeatId)));
            if (!detailAssignedSess.isEmpty()) {
                appendSessionBadge(chips, detailAssignedSeat, detailAssignedSess, str(row, "goal"));
                assignRow.setAttribute("data-session-id", detailAssignedSess);
            }
        }
        populateCaseMetrics(metricsGrid, row, true);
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
            if (dec != null) field(root(), Labels.t("cases.s021", "결정 요청"), str(dec, "headline"));
        }
        if (caseWsId.isEmpty() && Host.canManage() && bool(payload, "can_assign_case_workspace")) {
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
                    if (!selectedWs.isEmpty()) Host.assignCaseWorkspace(targetCaseId, selectedWs);
                }, true, Icons.CHECK, false);
                assignBtn.id = "case-assign-workspace-btn";
            }
        }
    }

    private void renderDetailActions(String id, JSONObject row) {
        HTMLElement detailActions = add(root(), "footer", "");
        detailActions.className = "case-detail-footer";
        HTMLElement backBtn = actionWithIcon(detailActions, Labels.t("cases.s022", "목록으로"), () -> Host.go("/cases"), false, Icons.ARROW_LEFT, false);
        backBtn.classList.add("case-detail-back-btn");
        boolean isArchived = bool(row, "archived");
        boolean hasReports = bool(row, "can_export_retro") || bool(row, "can_publish_wiki");
        boolean canArchive = Host.canOperate() && (isArchived || bool(row, "can_archive"));
        if (!hasReports && !canArchive) return;
        HTMLElement reports = add(detailActions, "div", "");
        reports.className = "case-report-actions";
        if (canArchive) {
            HTMLElement archBtn = actionWithIcon(reports,
                    isArchived ? Labels.t("cases.unarchive", "아카이브 해제") : Labels.t("cases.archive", "아카이브"),
                    () -> Host.archiveCase(id, !isArchived),
                    false,
                    isArchived ? Icons.ROTATE_LEFT : Icons.BOX_ARCHIVE,
                    false);
            archBtn.classList.add(isArchived ? "unarchive-case-btn" : "archive-case-btn");
        }
        if (bool(row, "can_export_retro")) {
            actionWithIcon(reports, Labels.t("cases.s069", "보고서 발행 (Obsidian)"),
                    () -> Host.publishCaseReport(id, "obsidian", ""), false, Icons.FILE_LINES, false);
        }
        if (bool(row, "can_publish_wiki")) {
            actionWithIcon(reports, Labels.t("cases.s079", "보고서 발행 (Confluence)"),
                    () -> Host.publishCaseReport(id, "confluence", ""), false, Icons.EXTERNAL_LINK, false);
        }

    }

    private static void setElementVisible(HTMLElement el, boolean visible) {
        if (el == null) return;
        boolean hidden = el.hasAttribute("hidden");
        if (visible == !hidden) return;
        if (visible) el.removeAttribute("hidden");
        else el.setAttribute("hidden", "");
    }

    private boolean renderCaseLinkedIssues(HTMLElement container, String caseId, JSONObject payload) {
        List<JSONObject> linked = new ArrayList<>();
        for (JSONValue v : values(payload, "issues")) {
            JSONObject iss = v.isObject();
            if (iss != null && caseId.equals(str(iss, "active_case_id"))) {
                linked.add(iss);
            }
        }
        if (linked.isEmpty()) {
            HTMLElement emptyP = add(container, "p", Labels.t("cases.s180", "이 케이스에 연결된 이슈가 없습니다."));
            emptyP.className = "agent-output-empty case-linked-issues-empty";
            return false;
        }
        HTMLElement list = add(container, "div", "");
        list.className = "issue-triage-list case-linked-issues-list";
        for (JSONObject iss : linked) {
            String iid = str(iss, "issue_id");
            String status = str(iss, "status");
            String sev = str(iss, "severity");
            boolean finalized = "wontfix".equals(status) || "released".equals(status);
            HTMLElement item = add(list, "div", "");
            item.className = "issue-triage-row";
            HTMLElement head = add(item, "div", "");
            head.className = "issue-triage-head";
            add(head, "code", iid);
            HTMLElement badge = add(head, "small", status + (sev.isEmpty() ? "" : " / " + sev));
            badge.setAttribute("data-tone", finalized ? "done" : ("critical".equals(sev) || "high".equals(sev) ? "warn" : "active"));
            add(item, "strong", str(iss, "title")).className = "issue-triage-title";
            externalLinks(item, values(iss, "external_links"));
        }
        return true;
    }

    private void renderMidFlightSteeringCockpit(HTMLElement cardEl, String caseId, String state, JSONObject row, JSONObject payload, boolean focusSteer) {
        String caseZone = str(row, "zone");
        if (caseZone.isEmpty()) caseZone = "secure";
        List<JSONValue> activeRuns = values(row, "active_runs");
        List<JSONValue> steeringNotes = values(row, "steering_notes");
        List<JSONValue> recentOutputs = values(row, "recent_outputs");

        HTMLDetailsElement box = (HTMLDetailsElement) DomGlobal.document.createElement("details");
        box.id = "case-steering-cockpit";
        box.className = "inquiry-box steering-cockpit";
        boolean autoOpen = focusSteer || steerOpen || !activeRuns.isEmpty();
        if (autoOpen) box.open = true;
        box.addEventListener("toggle", evt -> steerOpen = box.open);

        HTMLElement sum = add(box, "summary", "");
        sum.className = "form-summary";
        Icons.inline(sum, Icons.COMPASS_DRAFTING);
        add(sum, "span", Labels.t("cases.s133", "실행 중 방향 수정 (추가 지시 / 중단)"));
        if (!activeRuns.isEmpty()) {
            add(sum, "small", Labels.t("cases.s135", "실행 중 작업 ") + activeRuns.size() + Labels.t("cases.s005", "건"))
                    .setAttribute("data-tone", "active");
        }

        add(box, "p", Labels.t("cases.s134", "결정 요청이 올라오기 전이라도 진행 방향이 어긋나면 추가 지시를 보내거나 실행을 중단할 수 있습니다."))
                .className = "steering-lead";

        String preferredSeat = "";
        if (!activeRuns.isEmpty()) {
            HTMLElement liveBar = add(box, "div", "");
            liveBar.className = "steering-live-banner";
            Icons.inline(liveBar, Icons.WAVE_PULSE);
            StringBuilder sb = new StringBuilder(Labels.t("cases.s156", "현재 실행 중: "));
            for (int i = 0; i < activeRuns.size(); i++) {
                JSONObject ar = activeRuns.get(i).isObject();
                if (ar == null) continue;
                if (preferredSeat.isEmpty()) preferredSeat = str(ar, "seat_id");
                if (i > 0) sb.append(", ");
                sb.append(str(ar, "seat_id")).append(" / ").append(str(ar, "delegate"));
                if (!str(ar, "task_id").isEmpty()) sb.append(" (").append(str(ar, "task_id")).append(")");
            }
            add(liveBar, "strong", sb.toString());
        }
        if (preferredSeat.isEmpty()) {
            for (int i = recentOutputs.size() - 1; i >= 0; i--) {
                JSONObject ro = recentOutputs.get(i).isObject();
                if (ro != null && !str(ro, "seat_id").isEmpty()) {
                    preferredSeat = str(ro, "seat_id");
                    break;
                }
            }
        }
        if (preferredSeat.isEmpty()) {
            preferredSeat = str(row, "assigned_seat");
        }
        if (preferredSeat.isEmpty()) {
            for (JSONValue dn : values(row, "dag_nodes")) {
                JSONObject n = dn.isObject();
                if (n != null && "task".equals(str(n, "kind")) && !str(n, "sub").isEmpty()) {
                    String sub = str(n, "sub");
                    int slash = sub.indexOf('/');
                    preferredSeat = (slash > 0 ? sub.substring(0, slash) : sub).trim();
                    if (!preferredSeat.isEmpty()) break;
                }
            }
        }

        if (!steeringNotes.isEmpty()) {
            HTMLElement thread = add(box, "div", "");
            thread.id = "case-steering-thread";
            thread.className = "inquiry-thread";
            for (JSONValue nv : steeringNotes) {
                JSONObject note = nv.isObject();
                if (note == null) continue;
                String act = str(note, "action");
                String seat = str(note, "seat_id");
                String noteSess = str(note, "session_id");
                String dir = str(note, "directive");
                String ack = str(note, "agent_ack");
                boolean pinned = bool(note, "pinned_to_dossier");

                HTMLElement turn = add(thread, "div", "");
                turn.className = "inquiry-turn";
                turn.setAttribute("data-steer-action", act);

                HTMLElement meta = add(turn, "div", "");
                meta.className = "inquiry-meta";
                String targetPrefix = seat.isEmpty() ? "" : ("[" + seat + "] ");
                add(meta, "div", targetPrefix + (dir.isEmpty() ? Labels.t("cases.s153", "실행 중단") : dir)).className = "inquiry-q";

                if (!noteSess.isEmpty()) {
                    appendSessionBadge(meta, seat, noteSess, str(row, "goal"));
                }

                String actLabel = "interrupt_and_steer".equals(act) ? Labels.t("cases.s152", "실행 중단 후 새 지시 적용")
                        : ("interrupt".equals(act) ? Labels.t("cases.s153", "실행 중단") : Labels.t("cases.s154", "추가 지시"));
                String actTone = "nudge".equals(act) ? "active" : "warn";
                add(meta, "small", actLabel).setAttribute("data-tone", actTone);
                if (pinned) {
                    add(meta, "small", Labels.t("cases.s155", "운영 지침 고정됨")).setAttribute("data-tone", "done");
                }
                if (!ack.isEmpty()) {
                    HTMLElement ackEl = add(turn, "div", "");
                    ackEl.className = "inquiry-a";
                    renderMarkdown(ackEl, ack);
                }
            }
        }

        HTMLElement presets = add(box, "md-chip-set", "");
        presets.className = "inquiry-presets steering-presets";
        String[] presetTexts = new String[]{
                Labels.t("cases.s145", "지금 접근 멈추고 원인 가설부터 다시 정리해"),
                Labels.t("cases.s146", "스키마 및 공개 API 변경 없이 하위호환 범위만 수정해"),
                Labels.t("cases.s147", "변경 범위를 핵심 파일 하나로 좁혀 최소 수정해")
        };

        HTMLElement grid = add(box, "div", "");
        grid.className = "form-grid";

        HTMLElement seatSelect = (HTMLElement) DomGlobal.document.createElement("md-outlined-select");
        seatSelect.id = "steer-seat-select";
        seatSelect.setAttribute("label", Labels.t("cases.s136", "개입 대상 좌석"));
        Icons.slot(seatSelect, "leading-icon", Icons.USERS);
        List<JSONObject> matchingSeats = new ArrayList<>();
        for (JSONValue sv : values(payload, "seats")) {
            JSONObject st = sv.isObject();
            if (st != null && caseZone.equals(str(st, "zone"))) matchingSeats.add(st);
        }
        boolean hasPreferred = false;
        for (JSONObject st : matchingSeats) {
            if (preferredSeat.equals(str(st, "seat_id"))) {
                hasPreferred = true;
                break;
            }
        }
        appendSelectOption(seatSelect, "", Labels.t("cases.s137", "케이스 전체 에이전트 공통 지시"), matchingSeats.isEmpty());
        for (int i = 0; i < matchingSeats.size(); i++) {
            JSONObject st = matchingSeats.get(i);
            String sid = str(st, "seat_id");
            boolean sel = hasPreferred ? sid.equals(preferredSeat) : (i == 0);
            appendSelectOption(seatSelect, sid, sid + " (" + str(st, "delegate") + ")", sel);
        }
        grid.appendChild(seatSelect);

        String initSteerSeat = fieldValue(seatSelect).trim();
        String defaultSess = sessionForSeat(row, payload, initSteerSeat);
        SessionPicker steerSessPicker = buildSessionPicker(
                grid,
                "steer-session-select",
                "steer-session-input",
                Labels.t("cases.s138", "지시 세션 ID"),
                initSteerSeat,
                collectSessionsForCaseAndSeat(row, payload, initSteerSeat, defaultSess),
                defaultSess,
                null
        );
        seatSelect.addEventListener("change", evt -> {
            String curSeat = fieldValue(seatSelect).trim();
            String nextSess = sessionForSeat(row, payload, curSeat);
            steerSessPicker.refreshOptions(curSeat, collectSessionsForCaseAndSeat(row, payload, curSeat, nextSess), nextSess);
        });

        HTMLElement dirInput = textareaField(grid, Labels.t("cases.s139", "추가 지시 내용"),
                Labels.t("cases.s140", "예: 스키마 변경은 멈추고 기존 캐시 키 prefix 조정으로 우회해"), 4);
        dirInput.id = "steer-directive-input";
        dirInput.classList.add("form-span-full");

        for (String pt : presetTexts) {
            HTMLElement chip = add(presets, "md-suggestion-chip", "");
            chip.setAttribute("label", pt);
            chip.className = "preset-chip";
            Icons.slot(chip, "icon", Icons.LIGHTBULB);
            chip.addEventListener("click", evt -> {
                setFieldValue(dirInput, pt);
                dirInput.focus();
            });
        }

        HTMLElement pinRow = add(box, "label", "");
        pinRow.className = "switch-row";
        HTMLInputElement pinCb = (HTMLInputElement) DomGlobal.document.createElement("input");
        pinCb.type = "checkbox";
        pinCb.id = "steer-pin-dossier";
        pinCb.className = "issue-triage-cb";
        pinRow.appendChild(pinCb);
        add(pinRow, "span", Labels.t("cases.s141", "이 지시를 선택 좌석의 영구 교정 규칙으로도 고정"));

        java.util.function.Consumer<String> submitSteer = actionKind -> {
            String msg = fieldValue(dirInput).trim();
            if (!"interrupt".equals(actionKind) && msg.isEmpty()) {
                dirInput.focus();
                return;
            }
            JSONObject req = new JSONObject();
            req.put("action", new JSONString(actionKind));
            String sid = fieldValue(seatSelect).trim();
            if (!sid.isEmpty()) req.put("seat_id", new JSONString(sid));
            String sess = steerSessPicker.currentSession();
            if (!sess.isEmpty()) req.put("session_id", new JSONString(sess));
            steerSessPicker.box.selectExisting(sess);
            if (!msg.isEmpty()) req.put("directive", new JSONString(msg));
            req.put("pin_to_dossier", JSONBoolean.getInstance(pinCb.checked && !sid.isEmpty() && !msg.isEmpty()));
            steerOpen = true;
            Host.steerCase(caseId, req.toString(), r -> {
                if (msg.equals(fieldValue(dirInput).trim())) setFieldValue(dirInput, "");
            });
        };

        dirInput.addEventListener("keydown", evt -> {
            KeyboardEvent ke = Js.uncheckedCast(evt);
            if ("Enter".equals(ke.key) && (ke.ctrlKey || ke.metaKey)) {
                evt.preventDefault();
                submitSteer.accept("interrupt_and_steer");
            }
        });

        HTMLElement actions = add(box, "div", "");
        actions.className = "form-actions steering-actions case-solve-actions";
        HTMLElement inlineBack = actionWithIcon(actions, Labels.t("cases.s022", "목록으로"), () -> Host.go("/cases"), false, Icons.ARROW_LEFT, false);
        inlineBack.classList.add("case-solve-back-btn");

        HTMLElement steerRight = add(actions, "div", "");
        steerRight.className = "case-solve-actions-right";
        actionWithIcon(steerRight, Labels.t("cases.s143", "즉시 스티어링 적용"),
                () -> submitSteer.accept("interrupt_and_steer"), true, Icons.COMPASS_DRAFTING, false).id = "submit-steer-interrupt-steer";
        actionWithIcon(steerRight, Labels.t("cases.s142", "다음 턴에 반영"),
                () -> submitSteer.accept("nudge"), false, Icons.PAPER_PLANE, false).id = "submit-steer-nudge";
        actionWithIcon(steerRight, Labels.t("cases.s144", "실행 중단"),
                () -> submitSteer.accept("interrupt"), false, Icons.BAN, false).id = "submit-steer-halt";

        cardEl.appendChild(box);
        if (focusSteer) {
            DomGlobal.requestAnimationFrame(ts -> { if (box.isConnected) { box.scrollIntoView(); dirInput.focus(); } });
        }
    }

    private void renderCaseCardOutputSnippet(HTMLElement cardEl, List<JSONValue> activeRuns, List<JSONValue> recentOutputs) {
        String actor = "";
        String reqLine = "";
        String line = "";
        boolean isLive = false;
        for (int i = 0; i < activeRuns.size(); i++) {
            JSONObject ar = activeRuns.get(i).isObject();
            if (ar == null) continue;
            String hl = str(ar, "output_headline");
            if (hl.isEmpty()) hl = lastLines(str(ar, "latest_output"), 1);
            String rl = str(ar, "request_summary");
            if (!hl.isEmpty() || !rl.isEmpty()) {
                actor = str(ar, "seat_id") + " / " + str(ar, "delegate");
                reqLine = rl;
                line = hl;
                isLive = true;
                break;
            }
        }
        if (line.isEmpty() && reqLine.isEmpty() && !recentOutputs.isEmpty()) {
            JSONObject last = recentOutputs.get(recentOutputs.size() - 1).isObject();
            if (last != null) {
                actor = str(last, "seat_id") + " / " + str(last, "delegate");
                reqLine = str(last, "request_summary");
                line = str(last, "headline");
                if (line.isEmpty()) line = lastLines(str(last, "excerpt"), 1);
            }
        }
        if (line.isEmpty() && reqLine.isEmpty()) return;

        HTMLElement wrap = add(cardEl, "div", "");
        wrap.className = "case-output-preview";
        HTMLElement head = add(wrap, "div", "");
        head.className = "case-output-preview-head";
        add(head, "strong", Labels.t("cases.s165", "최근 출력") + (actor.isEmpty() ? "" : " (" + actor + ")"));
        if (isLive) {
            add(head, "small", Labels.t("cases.s159", "실시간 출력 중")).setAttribute("data-tone", "active");
        }
        if (!reqLine.isEmpty()) {
            add(wrap, "p", Labels.t("cases.s167", "받은 요청") + ": " + reqLine).className = "case-request-preview-line";
        }
        if (!line.isEmpty()) {
            add(wrap, "p", line).className = "case-output-preview-line";
        }
    }

    private void renderRequestBlock(HTMLElement itemEl, String reqSummary, String reqPrompt) {
        String cleanSum = reqSummary == null ? "" : reqSummary.trim();
        String cleanPrompt = reqPrompt == null ? "" : reqPrompt.trim();
        if (cleanSum.isEmpty() && !cleanPrompt.isEmpty()) {
            cleanSum = lastLines(cleanPrompt, 1);
        }
        if (cleanSum.isEmpty()) return;

        HTMLElement reqBox = add(itemEl, "div", "");
        reqBox.className = "agent-request-block";
        add(reqBox, "span", Labels.t("cases.s167", "받은 요청") + ":").className = "agent-io-kicker";
        add(reqBox, "span", cleanSum).className = "agent-request-summary";
        if (!cleanPrompt.isEmpty() && (lineCount(cleanPrompt) > 1 || cleanPrompt.length() > cleanSum.length() + 12)) {
            HTMLDetailsElement reqExp = (HTMLDetailsElement) DomGlobal.document.createElement("details");
            reqExp.className = "agent-output-expand agent-request-expand";
            add(reqExp, "summary", Labels.t("cases.s168", "전달된 요청 전문 펼치기"));
            add(reqExp, "pre", cleanPrompt).className = "agent-output-full";
            reqBox.appendChild(reqExp);
        }
    }

    private void renderCurrentTaskBlock(HTMLElement itemEl, String taskId, String mode) {
        String label = taskId == null ? "" : taskId.trim();
        if (label.isEmpty() && "investigate".equals(mode)) {
            label = Labels.t("cases.s006", "원인 및 해법 조사");
        }
        if (label.isEmpty()) return;
        HTMLElement taskBox = add(itemEl, "div", "");
        taskBox.className = "agent-request-block agent-current-task-block";
        add(taskBox, "span", Labels.t("cases.s179", "현재 작업") + ":").className = "agent-io-kicker";
        add(taskBox, "code", label);
    }

    private void renderAgentOutputFeed(HTMLElement parent, List<JSONValue> activeRuns, List<JSONValue> recentOutputs) {
        panelAt(parent, "feed", () -> {
            HTMLElement feed = add(root(), "div", "");
            feed.id = "case-agent-output-feed";
            feed.className = "agent-output-feed";

            HTMLElement head = add(feed, "div", "");
            head.className = "agent-output-feed-head";
            HTMLElement title = add(head, "div", "");
            title.className = "agent-output-feed-title";
            Icons.inline(title, Icons.FILE_LINES);
            add(title, "span", Labels.t("cases.s157", "실행 상세 (받은 요청 / 현재 작업 / 최근 출력)"));
            add(head, "small", Labels.t("cases.s158", "에이전트 출력 원문, 미검증")).setAttribute("data-tone", "warn");

            outputList = add(feed, "div", "");
            outputList.className = "agent-output-list";
        });
        int displayed = 0;
        for (int i = 0; i < activeRuns.size(); i++) {
            JSONObject ar = activeRuns.get(i).isObject();
            if (ar == null) continue;
            String rawOut = str(ar, "latest_output");
            if (rawOut.isEmpty()) rawOut = str(ar, "output_headline");
            String reqSum = str(ar, "request_summary");
            String reqFull = str(ar, "request_prompt");
            if (rawOut.isEmpty() && reqSum.isEmpty() && reqFull.isEmpty()) continue;
            displayed++;
            String key = str(ar, "run_id");
            String arSessTitle = resolveCaseSessionTitle(str(ar, "seat_id"), str(ar, "session_id"), "");
            HTMLElement item = panelAt(outputList, "live/" + (key.isEmpty() ? i : key), () -> renderLiveOutput(ar, reqSum, reqFull),
                    fields(ar, "seat_id", "delegate", "task_id", "session_id", "mode","waiting_for_peers"), arSessTitle, reqSum, reqFull);
            updateLiveOutput(item, rawOut);
        }

        int shown = 0;
        for (int i = recentOutputs.size() - 1; i >= 0 && shown < 4; i--) {
            JSONObject ro = recentOutputs.get(i).isObject();
            if (ro == null) continue;
            String excerpt = str(ro, "report");
            if (excerpt.isEmpty()) excerpt = str(ro, "excerpt");
            if (excerpt.isEmpty()) excerpt = str(ro, "headline");
            String reqSum = str(ro, "request_summary");
            String reqFull = str(ro, "request_prompt");
            if (excerpt.isEmpty() && reqSum.isEmpty() && reqFull.isEmpty()) continue;
            displayed++;
            shown++;
            final String text = excerpt;
            String key = str(ro, "output_id");
            String roSessTitle = resolveCaseSessionTitle(str(ro, "seat_id"), str(ro, "session_id"), "");
            panelAt(outputList, "history/" + (key.isEmpty() ? i : key), () -> renderOutputHistory(ro, text, reqSum, reqFull), ro, roSessTitle);
        }

        if (displayed == 0) panelAt(outputList, "empty-feed", () ->
                add(root(), "p", Labels.t("cases.s164", "아직 기록된 에이전트 요청 및 출력이 없습니다. 원인 조사 또는 셀 실행이 시작되면 전달된 요청과 최근 출력이 여기에 실시간 표시됩니다."))
                        .className = "agent-output-empty");
    }

    private HTMLElement outputList;

    private void renderLiveOutput(JSONObject ar, String reqSum, String reqFull) {
        HTMLElement item = add(root(), "div", "");
        item.className = "agent-output-item";
        item.setAttribute("data-live-run", "true");
        HTMLElement meta = add(item, "div", "");
        meta.className = "agent-output-meta";
        String who = str(ar, "seat_id") + " / " + str(ar, "delegate");
        if (!str(ar, "task_id").isEmpty()) who += " [" + str(ar, "task_id") + "]";
        add(meta, "strong", who);
        String arSess = str(ar, "session_id");
        if (!arSess.isEmpty()) {
            appendSessionBadge(meta, str(ar, "seat_id"), arSess, "");
        }
        add(meta, "small", bool(ar,"waiting_for_peers") ? Labels.t("cases.peerWait","동료 응답 대기") : Labels.t("cases.s159", "실시간 출력 중")).setAttribute("data-tone", "active");

        renderRequestBlock(item, reqSum, reqFull);
        renderCurrentTaskBlock(item, str(ar, "task_id"), str(ar, "mode"));
        add(item, "span", Labels.t("cases.s165", "최근 출력") + ":").className = "agent-io-kicker agent-response-label";
        add(item, "div", "").className = "agent-output-tail";
        HTMLDetailsElement exp = (HTMLDetailsElement) DomGlobal.document.createElement("details");
        exp.className = "agent-output-expand agent-response-expand";
        add(exp, "summary", Labels.t("cases.s163", "최근 출력 전문 펼치기"));
        add(exp, "div", "").className = "agent-output-full";
        item.appendChild(exp);
        bindOutputExpandToggle(item, exp);
    }

    private void updateLiveOutput(HTMLElement item, String text) {
        String clean = text == null ? "" : text.trim();
        String tail = markdownTail(clean, 4);
        HTMLElement tailEl = (HTMLElement) item.querySelector(":scope > .agent-output-tail");
        HTMLDetailsElement exp = (HTMLDetailsElement) item.querySelector(":scope > details.agent-response-expand");
        HTMLElement fullEl = exp == null ? null : (HTMLElement) exp.querySelector(":scope > .agent-output-full");
        boolean expandedTextAvailable = isExpandedOutputNeeded(clean, tail);
        if (!expandedTextAvailable && exp != null && exp.open) {
            exp.open = false;
        }
        renderMarkdownIfChanged(tailEl, tail);
        renderMarkdownIfChanged(fullEl, expandedTextAvailable ? clean : "");
        setElementVisible((HTMLElement) item.querySelector(":scope > .agent-response-label"), !clean.isEmpty());
        setElementVisible(exp, expandedTextAvailable);
        syncOutputExpandState(item, exp);
    }

    private void renderOutputHistory(JSONObject ro, String text, String reqSum, String reqFull) {
        HTMLElement item = add(root(), "div", "");
        item.className = "agent-output-item";
        String status = str(ro, "status");
        item.setAttribute("data-output-status", status);

        HTMLElement meta = add(item, "div", "");
        meta.className = "agent-output-meta";
        String who = str(ro, "seat_id") + " / " + str(ro, "delegate");
        if (!str(ro, "task_id").isEmpty()) who += " [" + str(ro, "task_id") + "]";
        add(meta, "strong", who);
        String roSess = str(ro, "session_id");
        if (!roSess.isEmpty()) {
            appendSessionBadge(meta, str(ro, "seat_id"), roSess, "");
        }

        String badgeText = "interrupted".equals(status) ? Labels.t("cases.s161", "실행 중단됨")
                : ("failed".equals(status) ? Labels.t("cases.s162", "실행 실패") : Labels.t("cases.s160", "실행 완료"));
        String badgeTone = "interrupted".equals(status) ? "warn" : ("failed".equals(status) ? "error" : "done");
        if ("incomplete".equals(status)) { badgeText = Labels.t("cases.reviewIncomplete", "보완 필요"); badgeTone = "warn"; }
        add(meta, "small", badgeText).setAttribute("data-tone", badgeTone);

        renderRequestBlock(item, reqSum, reqFull);
        renderCurrentTaskBlock(item, str(ro, "task_id"), str(ro, "mode"));
        String clean = text == null ? "" : text.trim();
        if (!clean.isEmpty()) {
            add(item, "span", Labels.t("cases.s165", "최근 출력") + ":").className = "agent-io-kicker agent-response-label";
            String tail = markdownTail(clean, 3);
            HTMLElement tailEl = add(item, "div", "");
            tailEl.className = "agent-output-tail";
            renderMarkdownIfChanged(tailEl, tail);
            if (isExpandedOutputNeeded(clean, tail)) {
                HTMLDetailsElement exp = (HTMLDetailsElement) DomGlobal.document.createElement("details");
                exp.className = "agent-output-expand agent-response-expand";
                add(exp, "summary", Labels.t("cases.s163", "최근 출력 전문 펼치기"));
                HTMLElement fullEl = add(exp, "div", "");
                fullEl.className = "agent-output-full";
                renderMarkdownIfChanged(fullEl, clean);
                item.appendChild(exp);
                bindOutputExpandToggle(item, exp);
            }
        }
    }

    private static void bindOutputExpandToggle(HTMLElement item, HTMLDetailsElement exp) {
        if (item == null || exp == null) return;
        exp.addEventListener("toggle", evt -> syncOutputExpandState(item, exp));
        syncOutputExpandState(item, exp);
    }

    private static void syncOutputExpandState(HTMLElement item, HTMLDetailsElement exp) {
        if (item == null) return;
        HTMLElement tailEl = (HTMLElement) item.querySelector(":scope > .agent-output-tail");
        String rawTail = tailEl == null ? null : tailEl.getAttribute("data-md-raw");
        boolean hasText = rawTail != null && !rawTail.isEmpty();
        boolean canExpand = exp != null && !exp.hasAttribute("hidden");
        boolean isExpanded = canExpand && exp.open;
        if (exp != null) {
            HTMLElement summaryEl = (HTMLElement) exp.querySelector(":scope > summary");
            setTextIfChanged(summaryEl, isExpanded
                    ? Labels.t("cases.outputCollapse", "최근 출력 전문 접기")
                    : Labels.t("cases.s163", "최근 출력 전문 펼치기"));
        }
        setElementVisible(tailEl, hasText && !isExpanded);
    }

    private static void renderMarkdownIfChanged(HTMLElement container, String markdown) {
        if (container == null) return;
        String next = markdown == null ? "" : markdown;
        String prev = container.getAttribute("data-md-raw");
        if (next.equals(prev) && (next.isEmpty() || container.firstElementChild != null)) return;
        container.setAttribute("data-md-raw", next);
        container.textContent = "";
        if (!next.isEmpty()) {
            renderMarkdown(container, next);
        }
    }

    private static boolean isExpandedOutputNeeded(String fullText, String tailText) {
        if (fullText == null || fullText.isEmpty()) return false;
        String normFull = fullText.replace("\r\n", "\n").replace('\r', '\n').trim();
        String normTail = tailText == null ? "" : tailText.replace("\r\n", "\n").replace('\r', '\n').trim();
        if (normFull.isEmpty()) return false;
        return !normFull.equals(normTail) || normFull.length() > 320;
    }

    private static String markdownTail(String text, int maxLines) {
        if (text == null) return "";
        String normalized = text.replace("\r\n", "\n").replace('\r', '\n').trim();
        if (normalized.isEmpty()) return "";
        String[] lines = normalized.split("\n", -1);
        int contentCount = 0;
        int startIdx = 0;
        for (int i = lines.length - 1; i >= 0; i--) {
            String trimmed = lines[i].trim();
            if (!trimmed.isEmpty() && !trimmed.startsWith("```")) {
                contentCount++;
                if (contentCount >= maxLines) {
                    startIdx = i;
                    break;
                }
            }
        }
        if (contentCount < maxLines) {
            return normalized;
        }
        boolean inFence = false;
        String fenceHeader = "";
        for (int i = 0; i < startIdx; i++) {
            String trimmed = lines[i].trim();
            if (trimmed.startsWith("```")) {
                if (!inFence) {
                    inFence = true;
                    fenceHeader = trimmed;
                } else {
                    inFence = false;
                    fenceHeader = "";
                }
            }
        }
        while (startIdx < lines.length && lines[startIdx].trim().isEmpty()) {
            startIdx++;
        }
        StringBuilder sb = new StringBuilder();
        if (inFence) {
            if (startIdx < lines.length && lines[startIdx].trim().startsWith("```")) {
                startIdx++;
                while (startIdx < lines.length && lines[startIdx].trim().isEmpty()) {
                    startIdx++;
                }
            } else {
                sb.append(fenceHeader);
            }
        } else if (startIdx > 0 && startIdx < lines.length && lines[startIdx].trim().indexOf('|') >= 0) {
            int tableTop = startIdx;
            while (tableTop > 0) {
                String above = lines[tableTop - 1].trim();
                if (above.isEmpty() || above.indexOf('|') < 0 || above.startsWith("```")) break;
                tableTop--;
            }
            if (tableTop + 1 < lines.length && startIdx > tableTop + 1 && isMarkdownTableSeparator(lines[tableTop + 1].trim())) {
                sb.append(lines[tableTop]).append('\n').append(lines[tableTop + 1]);
            }
        }
        for (int i = startIdx; i < lines.length; i++) {
            if (sb.length() > 0) sb.append('\n');
            sb.append(lines[i]);
        }
        return sb.toString().trim();
    }

    private static boolean isMarkdownTableSeparator(String sep) {
        if (sep.isEmpty() || sep.indexOf('|') < 0 || sep.indexOf('-') < 0) return false;
        String s = sep;
        if (s.startsWith("|")) s = s.substring(1);
        if (s.endsWith("|")) s = s.substring(0, s.length() - 1);
        String[] cells = s.split("\\|", -1);
        if (cells.length == 0) return false;
        for (String raw : cells) {
            String c = raw.trim();
            if (c.isEmpty()) return false;
            int st = c.startsWith(":") ? 1 : 0;
            int en = c.endsWith(":") ? c.length() - 1 : c.length();
            if (en <= st) return false;
            for (int k = st; k < en; k++) {
                if (c.charAt(k) != '-') return false;
            }
        }
        return true;
    }

    private void renderReadOnlyOutputHistory(HTMLElement cardEl, List<JSONValue> recentOutputs) {
        if (recentOutputs.isEmpty()) return;
        HTMLDetailsElement box = (HTMLDetailsElement) DomGlobal.document.createElement("details");
        box.className = "inquiry-box";
        HTMLElement sum = add(box, "summary", "");
        sum.className = "form-summary";
        Icons.inline(sum, Icons.FILE_LINES);
        add(sum, "span", Labels.t("cases.s166", "에이전트 수신 요청 및 수행 출력 이력"));
        feedParent = add(box, "div", "");
        cardEl.appendChild(box);
    }

    private static int lineCount(String text) {
        if (text == null || text.isEmpty()) return 0;
        int n = 1;
        for (int i = 0; i < text.length(); i++) {
            if (text.charAt(i) == '\n') n++;
        }
        return n;
    }

    private static String lastLines(String text, int maxLines) {
        if (text == null) return "";
        String trimmed = text.trim();
        if (trimmed.isEmpty()) return "";
        String[] parts = trimmed.split("\\r?\\n");
        List<String> nonEmpty = new ArrayList<>();
        for (String p : parts) {
            if (!p.trim().isEmpty()) nonEmpty.add(p);
        }
        if (nonEmpty.isEmpty()) return trimmed;
        int start = Math.max(0, nonEmpty.size() - maxLines);
        StringBuilder sb = new StringBuilder();
        for (int i = start; i < nonEmpty.size(); i++) {
            if (sb.length() > 0) sb.append('\n');
            sb.append(nonEmpty.get(i));
        }
        return sb.toString();
    }

    private void renderAttachDocBox(HTMLElement cardEl, String caseId, List<String> openDecisionIds, JSONObject payload) {
        List<String> vaultNames = new ArrayList<>();
        for (JSONValue v : values(payload, "vaults")) {
            JSONObject vo = v.isObject();
            if (vo != null && !str(vo, "name").isEmpty()) vaultNames.add(str(vo, "name"));
        }
        List<String> wikiConns = new ArrayList<>();
        for (JSONValue v : values(payload, "connectors")) {
            JSONObject co = v.isObject();
            if (co != null && "confluence".equals(str(co, "provider")) && !str(co, "name").isEmpty()) {
                wikiConns.add(str(co, "name"));
            }
        }

        HTMLDetailsElement box = (HTMLDetailsElement) DomGlobal.document.createElement("details");
        box.className = "inquiry-box attach-doc-panel";
        if (attachOpen) box.open = true;
        box.addEventListener("toggle", evt -> attachOpen = box.open);

        HTMLElement sum = add(box, "summary", "");
        sum.className = "form-summary";
        Icons.inline(sum, Icons.FILE_LINES);
        add(sum, "span", Labels.t("cases.s080", "참고 문서 스냅샷 연결 (Obsidian / Confluence)"));

        HTMLElement grid = add(box, "div", "");
        grid.className = "form-grid";

        HTMLElement provSelect = (HTMLElement) DomGlobal.document.createElement("md-outlined-select");
        provSelect.id = "attach-doc-provider";
        provSelect.setAttribute("label", Labels.t("cases.s081", "문서 출처 종류"));
        Icons.slot(provSelect, "leading-icon", Icons.FILE_LINES);
        boolean defaultWiki = vaultNames.isEmpty() && !wikiConns.isEmpty();
        appendSelectOption(provSelect, "obsidian", "Obsidian Vault", !defaultWiki);
        appendSelectOption(provSelect, "confluence", "Confluence", defaultWiki);
        grid.appendChild(provSelect);

        HTMLElement srcInput = textField(grid, Labels.t("cases.s082", "Vault 또는 커넥터 이름"),
                defaultWiki ? (wikiConns.isEmpty() ? "ops-wiki" : wikiConns.get(0))
                        : (vaultNames.isEmpty() ? "team-vault" : vaultNames.get(0)),
                Icons.BOX_ARCHIVE);
        srcInput.id = "attach-doc-source";
        if (defaultWiki && !wikiConns.isEmpty()) setFieldValue(srcInput, wikiConns.get(0));
        else if (!defaultWiki && !vaultNames.isEmpty()) setFieldValue(srcInput, vaultNames.get(0));

        HTMLElement docInput = textField(grid, Labels.t("cases.s083", "파일 경로 또는 페이지 ID"),
                defaultWiki ? "983041" : "adr/004-orders-batch-in.md", Icons.EXTERNAL_LINK);
        docInput.id = "attach-doc-path";

        provSelect.addEventListener("change", evt -> {
            boolean wiki = "confluence".equals(fieldValue(provSelect));
            if (wiki && !wikiConns.isEmpty()) setFieldValue(srcInput, wikiConns.get(0));
            else if (!wiki && !vaultNames.isEmpty()) setFieldValue(srcInput, vaultNames.get(0));
            docInput.setAttribute("placeholder", wiki ? "983041" : "adr/004-orders-batch-in.md");
        });

        HTMLElement decSelect = (HTMLElement) DomGlobal.document.createElement("md-outlined-select");
        decSelect.id = "attach-doc-decision";
        decSelect.setAttribute("label", Labels.t("cases.s084", "연결 대상 결정 (선택)"));
        Icons.slot(decSelect, "leading-icon", Icons.SHIELD_CHECK);
        appendSelectOption(decSelect, "", Labels.t("cases.s085", "케이스 전체 참고 문서"), true);
        for (String did : openDecisionIds) {
            appendSelectOption(decSelect, did, did, false);
        }
        grid.appendChild(decSelect);

        HTMLElement actions = add(box, "div", "");
        actions.className = "form-actions";
        actionWithIcon(actions, Labels.t("cases.s086", "문서 스냅샷 연결"), () -> {
            String targetDoc = fieldValue(docInput).trim();
            if (targetDoc.isEmpty()) { docInput.focus(); return; }
            attachOpen = false;
            Host.attachCaseDoc(caseId, fieldValue(provSelect), fieldValue(decSelect), fieldValue(srcInput), targetDoc);
        }, true, Icons.PLUS, false).id = "submit-attach-doc";

        cardEl.appendChild(box);
    }

    private static List<JSONObject> compatibleSeatsForCase(JSONObject payload, String caseZone) {
        List<JSONObject> compatibleSeats = new ArrayList<>();
        for (JSONValue sv : values(payload, "seats")) {
            JSONObject so = sv.isObject();
            if (so == null) continue;
            if (caseZone.equals(str(so, "zone"))) compatibleSeats.add(so);
        }
        return compatibleSeats;
    }

    private static String[] resolveDefaultSeatAndDelegate(List<JSONObject> compatibleSeats, String assignedSeat) {
        String pickedDefaultSeat = compatibleSeats.isEmpty() ? (assignedSeat.isEmpty() ? "orders-api" : assignedSeat) : str(compatibleSeats.get(0), "seat_id");
        String rawDefaultDel = compatibleSeats.isEmpty() ? "codex" : str(compatibleSeats.get(0), "delegate");
        if (!assignedSeat.isEmpty()) {
            for (JSONObject st : compatibleSeats) {
                if (assignedSeat.equals(str(st, "seat_id"))) {
                    pickedDefaultSeat = assignedSeat;
                    rawDefaultDel = str(st, "delegate");
                    break;
                }
            }
        }
        return new String[]{pickedDefaultSeat, rawDefaultDel.isEmpty() ? "codex" : rawDefaultDel};
    }

    private String sessionForSeat(JSONObject row, JSONObject payload, String seat) {
        String bound = str(row, "assigned_session");
        if (seat.equals(str(row, "assigned_seat")) && !bound.isEmpty()) return bound;
        return SessionSuggestBox.resolvePreferredSession(payload, seat, SessionSuggestBox.parseSeatItems(payload, seat, null));
    }

    private void renderAutonomousSolvePanel(HTMLElement cardEl, String caseId, JSONObject row, JSONObject payload) {
        String caseZone = str(row, "zone").isEmpty() ? "secure" : str(row, "zone");
        String state = str(row, "state").trim();
        boolean isAborted = bool(row, "aborted");
        boolean isCompleted = "verified".equals(state) || "closed".equals(state);
        boolean isRunning = "cell_running".equals(state);
        boolean compactFold = !isAborted && (isRunning || isCompleted);

        List<JSONObject> compatibleSeats = compatibleSeatsForCase(payload, caseZone);
        String assignedSeat = str(row, "assigned_seat");
        String[] seatAndDel = resolveDefaultSeatAndDelegate(compatibleSeats, assignedSeat);
        final String defaultSeat = seatAndDel[0];
        String defaultSolveSess = sessionForSeat(row, payload, defaultSeat);
        String initDefaultBranch = resolveDefaultBranchForSeat(payload, defaultSeat);

        HTMLElement solveBox = add(cardEl, "div", "");
        solveBox.className = "inquiry-box autonomous-solve-box" + (compactFold ? " is-compact" : "");

        // Helper to render protected-path status pill or action button into a target row.
        java.util.function.Consumer<HTMLElement> appendProtectedPathControl = target -> {
            if (!"secure".equals(caseZone) || isAborted || isCompleted) return;
            if (bool(row, "protected_paths_allowed")) {
                HTMLElement badge = add(target, "span", "");
                badge.className = "case-protected-pill";
                badge.setAttribute("title", Labels.t("cases.protectedAllowed", "보호 경로 쓰기 승인됨 (.github 등)"));
                Icons.inline(badge, Icons.SHIELD_CHECK_SOLID);
                badge.appendChild(DomGlobal.document.createTextNode(Labels.t("cases.protectedAllowedShort", "보호 경로 승인됨")));
            } else if (bool(row, "protected_paths_pending")) {
                HTMLElement pendBtn = actionWithIcon(target, Labels.t("cases.protectedPendingShort", "보호 경로 대기 중"),
                        () -> Host.go("/inbox"), false, Icons.SHIELD_CHECK, false);
                pendBtn.id = "pending-protected-paths-btn";
                pendBtn.setAttribute("title", Labels.t("cases.protectedPending", "보호 경로 승인 대기 중 (수신함)"));
            } else {
                HTMLElement reqBtn = actionWithIcon(target, Labels.t("cases.requestProtectedPathsShort", "보호 경로 요청"),
                        () -> Host.requestProtectedPaths(caseId, ""), false, Icons.SHIELD_CHECK, false);
                reqBtn.id = "request-protected-paths-btn";
                reqBtn.setAttribute("title", Labels.t("cases.requestProtectedPaths", "보호 경로 쓰기 승인 요청 (.github 등)"));
            }
        };

        HTMLElement formHost;
        if (compactFold) {
            HTMLElement topBar = add(solveBox, "div", "");
            topBar.className = "form-actions case-solve-actions";
            HTMLElement inlineBack = actionWithIcon(topBar, Labels.t("cases.s022", "목록으로"), () -> Host.go("/cases"), false, Icons.ARROW_LEFT, false);
            inlineBack.classList.add("case-solve-back-btn");

            HTMLElement topRight = add(topBar, "div", "");
            topRight.className = "case-solve-actions-right";
            appendProtectedPathControl.accept(topRight);

            HTMLElement fold = add(solveBox, "details", "");
            fold.className = "case-solve-fold";
            HTMLElement foldSum = add(fold, "summary", "");
            foldSum.className = "case-solve-fold-summary";
            Icons.inline(foldSum, Icons.ROCKET_SOLID);
            add(foldSum, "span", isCompleted
                    ? Labels.t("cases.solveRerunCompleted", "다시 수행 / 에이전트·세션 변경")
                    : Labels.t("cases.solveRerunRunning", "재실행 / 에이전트·세션 변경"));
            String metaSummary = defaultSeat + (initDefaultBranch.isEmpty() ? "" : " · " + initDefaultBranch);
            add(foldSum, "span", metaSummary).className = "case-solve-meta-chip";
            formHost = add(fold, "div", "");
            formHost.className = "case-solve-fold-body";
        } else {
            HTMLElement solveHead = add(solveBox, "div", "");
            solveHead.className = "inquiry-head case-solve-head";
            HTMLElement sh3 = add(solveHead, "h3", "");
            Icons.inline(sh3, Icons.ROCKET_SOLID);
            add(sh3, "span", Labels.t("cases.solveHeadCompact", "에이전트 자율 수행"));
            String metaSummary = defaultSeat + (initDefaultBranch.isEmpty() ? "" : " · " + initDefaultBranch);
            add(solveHead, "span", metaSummary).className = "case-solve-meta-chip";
            formHost = solveBox;
        }

        HTMLElement solveMemo = textareaField(formHost, Labels.t("cases.solveMemoShort", "추가 전달 메모 (선택)"),
                str(row, "goal"), 2);
        solveMemo.id = "solve-memo-input";
        solveMemo.classList.add("form-span-full");

        HTMLElement advDetails = add(formHost, "details", "");
        advDetails.className = "case-solve-adv";
        HTMLElement advSummary = add(advDetails, "summary", "");
        advSummary.className = "case-solve-adv-summary";
        String advMeta = defaultSeat + (initDefaultBranch.isEmpty() ? "" : " / " + initDefaultBranch);
        advSummary.textContent = Labels.t("cases.solveAdvOptions", "고급 실행 옵션") + " (" + advMeta + ")";

        HTMLElement solveGrid = add(advDetails, "div", "");
        solveGrid.className = "form-grid case-solve-adv-grid";
        HTMLElement solveSeatField;
        if (!compatibleSeats.isEmpty()) {
            solveSeatField = (HTMLElement) DomGlobal.document.createElement("md-outlined-select");
            solveSeatField.id = "solve-seat";
            solveSeatField.setAttribute("label", Labels.t("cases.s189", "배속 담당 에이전트"));
            Icons.slot(solveSeatField, "leading-icon", Icons.USERS);
            for (int i = 0; i < compatibleSeats.size(); i++) {
                JSONObject st = compatibleSeats.get(i);
                String sid = str(st, "seat_id");
                String del = str(st, "delegate").trim();
                appendSelectOption(solveSeatField, sid, del.isEmpty() || del.equalsIgnoreCase(sid) ? sid : (sid + " (" + del + ")"), sid.equals(defaultSeat));
            }
            solveGrid.appendChild(solveSeatField);
        } else {
            solveSeatField = textField(solveGrid, Labels.t("cases.s189", "배속 담당 에이전트"), defaultSeat, Icons.USERS);
            solveSeatField.id = "solve-seat";
            setFieldValue(solveSeatField, defaultSeat);
        }

        SessionPicker solveSessPicker = buildSessionPicker(
                solveGrid,
                "solve-session-select",
                "solve-session-input",
                Labels.t("cases.s184", "담당 세션 선택"),
                defaultSeat,
                collectSessionsForCaseAndSeat(row, payload, defaultSeat, defaultSolveSess),
                defaultSolveSess,
                null
        );
        HTMLElement solveBranchInput = textField(solveGrid, Labels.t("cases.s107", "통합 대상 브랜치"), initDefaultBranch, Icons.CODE_BRANCH);
        solveBranchInput.id = "solve-target-branch";

        HTMLElement resetWrap = add(solveGrid, "div", "");
        resetWrap.className = "seat-capability-chips form-span-full";
        HTMLElement resetChip = add(resetWrap, "md-filter-chip", "");
        resetChip.id = "solve-reset-fresh";
        resetChip.setAttribute("label", Labels.t("cases.solveResetFresh", "처음부터 새로 풀기 (이전 진행 단계 및 문맥 초기화, 새 세션 시작)"));
        solveSeatField.addEventListener("change", evt -> {
            String curSeat = fieldValue(solveSeatField).trim();
            if (!curSeat.isEmpty()) {
                String nextSess = sessionForSeat(row, payload, curSeat);
                String nextBranch = resolveDefaultBranchForSeat(payload, curSeat);
                solveSessPicker.refreshOptions(curSeat, collectSessionsForCaseAndSeat(row, payload, curSeat, nextSess), nextSess);
                solveBranchInput.setAttribute("placeholder", nextBranch);
                advSummary.textContent = Labels.t("cases.solveAdvOptions", "고급 실행 옵션") + " (" + curSeat + (nextBranch.isEmpty() ? "" : " / " + nextBranch) + ")";
            }
        });

        Runnable triggerSolve = () -> {
            String sid = fieldValue(solveSeatField).trim();
            if (sid.isEmpty()) sid = defaultSeat;
            boolean resetFresh = Boolean.TRUE.equals(Js.asPropertyMap(resetChip).get("selected"));
            String sess = solveSessPicker.currentSession();
            if (resetFresh && !solveSessPicker.box.isCreatingNew()) {
                sess = "";
            } else {
                solveSessPicker.box.selectExisting(sess);
            }
            Host.solveCase(caseId, sid, sess, fieldValue(solveBranchInput), fieldValue(solveMemo), resetFresh, jsonStr -> {});
        };

        if (compactFold) {
            HTMLElement foldActions = add(formHost, "div", "");
            foldActions.className = "form-actions";
            HTMLElement solveBtn = actionWithIcon(foldActions,
                    Labels.t("cases.solveRerunBtn", "다시 수행"),
                    triggerSolve, true, Icons.ROCKET_SOLID, false);
            solveBtn.id = "solve-case-btn";
            solveBtn.setAttribute("title", Labels.t("cases.solveBtn", "담당 에이전트에게 끝까지 수행 맡기기"));
        } else {
            HTMLElement solveActions = add(solveBox, "div", "");
            solveActions.className = "form-actions case-solve-actions";
            HTMLElement inlineBack = actionWithIcon(solveActions, Labels.t("cases.s022", "목록으로"), () -> Host.go("/cases"), false, Icons.ARROW_LEFT, false);
            inlineBack.classList.add("case-solve-back-btn");

            HTMLElement solveRight = add(solveActions, "div", "");
            solveRight.className = "case-solve-actions-right";
            HTMLElement solveBtn = actionWithIcon(solveRight, Labels.t("cases.solveBtnShort", "수행 맡기기"),
                    triggerSolve, true, Icons.ROCKET_SOLID, false);
            solveBtn.id = "solve-case-btn";
            solveBtn.setAttribute("title", Labels.t("cases.solveBtn", "담당 에이전트에게 끝까지 수행 맡기기"));
            appendProtectedPathControl.accept(solveRight);
        }
    }

    private void renderAdvancedCaseOpsPanel(HTMLElement cardEl, String caseId, JSONObject row, JSONObject payload) {
        String caseZone = str(row, "zone").isEmpty() ? "secure" : str(row, "zone");
        boolean invEnabled = bool(payload, "investigate_enabled");
        boolean execEnabled = bool(payload, "execution_enabled");
        boolean pactRatified = bool(row, "pact_ratified");
        boolean canRatify = bool(row, "can_ratify_pact");
        String pactId = str(row, "pact_id");
        String ratifyDecId = str(row, "ratify_decision_id");
        List<JSONObject> compatibleSeats = compatibleSeatsForCase(payload, caseZone);
        String assignedSeat = str(row, "assigned_seat");
        String assignedSess = str(row, "assigned_session");
        String[] seatAndDel = resolveDefaultSeatAndDelegate(compatibleSeats, assignedSeat);
        final String defaultSeat = seatAndDel[0];
        final String defaultDel = seatAndDel[1];
        String initDefaultBranch = resolveDefaultBranchForSeat(payload, defaultSeat);

        HTMLDetailsElement box = (HTMLDetailsElement) DomGlobal.document.createElement("details");
        box.className = "inquiry-box case-ops-panel";
        if (opsOpen || canRatify || pactRatified) box.open = true;
        box.addEventListener("toggle", evt -> opsOpen = box.open);

        HTMLElement sum = add(box, "summary", "");
        sum.className = "form-summary";
        Icons.inline(sum, Icons.GEARS);
        add(sum, "span", Labels.t("cases.s087", "고급 수동 제어 (원인 조사 / 실행 계획 JSON / 셀 실행)"));

        // 1. Uphill Investigate
        add(box, "h4", Labels.t("cases.s088", "1. 원인 및 해법 조사 (격리 작업공간 읽기 전용)")).className = "settings-subhead";
        if (!invEnabled) {
            HTMLElement hint = add(box, "p", Labels.t("cases.s094",
                    "웹 실행 엔진 비활성: 실시간 격리 작업공간 조사를 웹에서 구동하려면 nerv-web -enable-execution으로 기동하세요 (실행 계획 요청 및 승인은 즉시 가능)"));
            hint.className = "panel-sub";
        }
        HTMLElement invGrid = add(box, "div", "");
        invGrid.className = "form-grid";

        HTMLElement seatField;
        if (!compatibleSeats.isEmpty()) {
            seatField = (HTMLElement) DomGlobal.document.createElement("md-outlined-select");
            seatField.id = "inv-seat";
            seatField.setAttribute("label", Labels.t("cases.s089", "조사 담당 에이전트"));
            Icons.slot(seatField, "leading-icon", Icons.SERVER);
            for (int i = 0; i < compatibleSeats.size(); i++) {
                JSONObject st = compatibleSeats.get(i);
                String sid = str(st, "seat_id");
                String del = str(st, "delegate").trim();
                appendSelectOption(seatField, sid, del.isEmpty() || del.equalsIgnoreCase(sid) ? sid : (sid + " (" + del + ")"), sid.equals(defaultSeat));
            }
            invGrid.appendChild(seatField);
        } else {
            seatField = textField(invGrid, Labels.t("cases.s089", "조사 담당 에이전트"), defaultSeat, Icons.SERVER);
            seatField.id = "inv-seat";
            setFieldValue(seatField, defaultSeat);
        }

        String defaultCaseSess = sessionForSeat(row, payload, defaultSeat);
        final String[] lastStarterPactRef = new String[]{""};
        final HTMLElement[] pactAreaHolder = new HTMLElement[]{null};
        java.util.function.BiConsumer<String, String> maybeSyncStarterPact = (seatIdForPact, sessForPact) -> {
            HTMLElement pa = pactAreaHolder[0];
            if (pa == null) return;
            String curVal = fieldValue(pa);
            if (curVal.equals(lastStarterPactRef[0])) {
                String delForPact = defaultDel;
                for (JSONObject st : compatibleSeats) {
                    if (seatIdForPact.equals(str(st, "seat_id")) && !str(st, "delegate").isEmpty()) {
                        delForPact = str(st, "delegate");
                        break;
                    }
                }
                String suggestedPactId0 = pactId.isEmpty() ? ("pact_" + caseId.toLowerCase().replace('-', '_')) : pactId;
                String nextStarter = buildStarterPactJson(caseId, caseZone, suggestedPactId0, seatIdForPact, delForPact, sessForPact);
                lastStarterPactRef[0] = nextStarter;
                setFieldValue(pa, nextStarter);
            }
        };

        SessionPicker invSessPicker = buildSessionPicker(
                invGrid,
                "inv-session-select",
                "inv-session-input",
                Labels.t("cases.s184", "담당 세션 선택"),
                defaultSeat,
                collectSessionsForCaseAndSeat(row, payload, defaultSeat, defaultCaseSess),
                defaultCaseSess,
                newSess -> maybeSyncStarterPact.accept(fieldValue(seatField).trim().isEmpty() ? defaultSeat : fieldValue(seatField).trim(), newSess)
        );
        seatField.addEventListener("change", evt -> {
            String curSeat = fieldValue(seatField).trim();
            if (!curSeat.isEmpty()) {
                String nextSess = sessionForSeat(row, payload, curSeat);
                invSessPicker.refreshOptions(curSeat, collectSessionsForCaseAndSeat(row, payload, curSeat, nextSess), nextSess);
                maybeSyncStarterPact.accept(curSeat, invSessPicker.currentSession());
            }
        });

        HTMLElement evRefInput = textField(invGrid, Labels.t("cases.s092", "판단 근거 참조 ID (선택)"), "repro-trace", Icons.FILE_LINES);
        evRefInput.id = "inv-evidence";

        HTMLElement qInput = textareaField(invGrid, Labels.t("cases.s090", "조사 가설 및 질문"),
                Labels.t("cases.s091", "예: 주문 목록 API에서 N+1 쿼리가 발생하는 호출 지점과 재현 조건을 확인해 줘"), 4);
        qInput.id = "inv-question";
        qInput.classList.add("form-span-full");

        HTMLElement findingsBox = add(box, "div", "");
        findingsBox.className = "investigate-findings";
        Runnable renderFindings = () -> {
            findingsBox.textContent = "";
            String f = lastFindingsByCase.get(caseId);
            if (f != null && !f.isEmpty()) {
                fieldWithIcon(findingsBox, Labels.t("cases.s095", "최근 원인 조사 결과"), caseId, Icons.LIGHTBULB);
                renderMarkdown(findingsBox, f);
            }
        };
        renderFindings.run();

        Runnable runInvestigation = () -> {
            String sid = fieldValue(seatField).trim();
            String sess = invSessPicker.currentSession();
            String q = fieldValue(qInput).trim();
            if (sid.isEmpty()) { seatField.focus(); return; }
            if (q.isEmpty()) { qInput.focus(); return; }
            invSessPicker.box.selectExisting(sess);
            opsOpen = true;
            Host.investigateCase(caseId, sid, sess, q, fieldValue(evRefInput), jsonStr -> {
                JSONObject res = parse(jsonStr);
                String txt = str(res, "findings");
                if (!txt.isEmpty()) {
                    lastFindingsByCase.put(caseId, txt);
                    renderFindings.run();
                }
            });
        };
        qInput.addEventListener("keydown", evt -> {
            KeyboardEvent ke = Js.uncheckedCast(evt);
            if ("Enter".equals(ke.key) && (ke.ctrlKey || ke.metaKey)) {
                evt.preventDefault();
                runInvestigation.run();
            }
        });

        HTMLElement invActions = add(box, "div", "");
        invActions.className = "form-actions";
        actionWithIcon(invActions, Labels.t("cases.s093", "원인 조사 실행"), runInvestigation, false, Icons.MAGNIFYING_GLASS, false).id = "run-investigate-btn";

        divider(box);

        // 2. Pact Draft & Submit (Structured Visual Builder + Collapsible Raw JSON)
        add(box, "h4", Labels.t("cases.s096", "2. 실행 계획 (Pact) 작성 및 승인 요청")).className = "settings-subhead";
        String suggestedPactId = pactId.isEmpty() ? ("pact_" + caseId.toLowerCase().replace('-', '_')) : pactId;

        HTMLElement pactMetaGrid = add(box, "div", "");
        pactMetaGrid.className = "form-grid";
        HTMLElement pactIdField = textField(pactMetaGrid, Labels.t("cases.pactId", "실행 계획 ID"), suggestedPactId, Icons.FILE_LINES);
        pactIdField.id = "pact-visual-id";
        setFieldValue(pactIdField, suggestedPactId);

        HTMLElement pactBlastField = textField(pactMetaGrid, Labels.t("cases.pactBlast", "영향 범위 (쉼표 구분)"), "services/**", Icons.FOLDER_OPEN);
        pactBlastField.id = "pact-visual-blast";
        setFieldValue(pactBlastField, "services/**");

        HTMLElement pactCompatSelect = (HTMLElement) DomGlobal.document.createElement("md-outlined-select");
        pactCompatSelect.id = "pact-visual-compat";
        pactCompatSelect.setAttribute("label", Labels.t("cases.pactCompat", "호환성 정책"));
        appendSelectOption(pactCompatSelect, "backward_compatible", Labels.t("cases.pactCompatBack", "하위 호환 유지"), true);
        appendSelectOption(pactCompatSelect, "breaking", Labels.t("cases.pactCompatBreak", "호환성 변경 포함 (Breaking)"), false);
        pactMetaGrid.appendChild(pactCompatSelect);

        HTMLElement pactRollbackSelect = (HTMLElement) DomGlobal.document.createElement("md-outlined-select");
        pactRollbackSelect.id = "pact-visual-rollback";
        pactRollbackSelect.setAttribute("label", Labels.t("cases.pactRollback", "Rollback 전략"));
        appendSelectOption(pactRollbackSelect, "instant_git_revert", Labels.t("cases.pactRbGit", "즉시 Git 되돌리기"), true);
        appendSelectOption(pactRollbackSelect, "feature_flag_off", Labels.t("cases.pactRbFlag", "기능 플래그 끄기"), false);
        appendSelectOption(pactRollbackSelect, "manual_rollback", Labels.t("cases.pactRbManual", "수동 Rollback"), false);
        pactMetaGrid.appendChild(pactRollbackSelect);

        HTMLElement pactDecInput = textField(pactMetaGrid, Labels.t("cases.s098", "승인 결정 ID (선택)"), "dec_ratify_" + suggestedPactId, Icons.SHIELD_CHECK);
        pactDecInput.id = "pact-decision-id";
        pactDecInput.classList.add("form-span-full");

        // Task list builder
        HTMLElement taskListHeader = add(box, "div", "");
        taskListHeader.className = "pact-tasks-head";
        add(taskListHeader, "strong", Labels.t("cases.pactTasksTitle", "실행 작업"));
        HTMLElement taskListWrap = add(box, "div", "");
        taskListWrap.className = "pact-tasks-list";

        // Raw JSON textarea kept behind a collapsible toggle for power users & automation compatibility.
        HTMLElement rawBox = add(box, "div", "");
        rawBox.className = "pact-raw-details";
        HTMLElement rawWrap = add(rawBox, "div", "");
        rawWrap.style.display = "none";
        HTMLElement rawToggle = actionWithIcon(rawBox, Labels.t("cases.pactRawToggle", "고급: 원본 Pact JSON 보기 / 직접 편집"), () -> {
            rawWrap.style.display = "none".equals(rawWrap.style.display) ? "" : "none";
        }, false, Icons.FILE_LINES, false);
        rawBox.insertBefore(rawToggle, rawWrap);
        HTMLElement pactArea = (HTMLElement) DomGlobal.document.createElement("md-outlined-text-field");
        pactArea.id = "pact-json-input";
        pactArea.className = "form-span-full";
        pactArea.setAttribute("type", "textarea");
        pactArea.setAttribute("rows", "8");
        pactArea.setAttribute("label", Labels.t("cases.s097", "실행 계획 (Pact JSON)"));
        pactArea.setAttribute("aria-label", Labels.t("cases.s097", "실행 계획 (Pact JSON)"));
        pactArea.style.setProperty("width", "100%");
        pactArea.style.setProperty("margin-top", "10px");
        rawWrap.appendChild(pactArea);

        final List<JSONObject> draftTasks = new ArrayList<>();
        {
            JSONObject t0 = new JSONObject();
            t0.put("task_id", new JSONString("t1_impl"));
            t0.put("task_class", new JSONString("patch_small"));
            t0.put("seat", new JSONString(defaultSeat));
            t0.put("delegate", new JSONString(defaultDel));
            t0.put("mode", new JSONString("cell_execute"));
            t0.put("max_minutes", new JSONString("15"));
            t0.put("max_retries", new JSONString("1"));
            t0.put("verify_runner", new JSONString("go-test"));
            t0.put("non_goals", new JSONString("비호환 스키마 변경 금지"));
            t0.put("allow_protected_paths", JSONBoolean.getInstance(bool(row, "protected_paths_allowed")));
            draftTasks.add(t0);
        }

        Runnable syncVisualToJson = () -> {
            String curPactId = fieldValue(pactIdField).trim();
            if (curPactId.isEmpty()) curPactId = suggestedPactId;
            String curCompat = fieldValue(pactCompatSelect).trim();
            if (curCompat.isEmpty()) curCompat = "backward_compatible";
            String curRollback = fieldValue(pactRollbackSelect).trim();
            if (curRollback.isEmpty()) curRollback = "instant_git_revert";
            String curSess = invSessPicker.currentSession();
            String json = buildStructuredPactJson(
                    caseId, caseZone, curPactId,
                    fieldValue(pactBlastField), curCompat, curRollback,
                    curSess, draftTasks
            );
            lastStarterPactRef[0] = json;
            setFieldValue(pactArea, json);
        };

        pactAreaHolder[0] = pactArea;
        Runnable[] renderTaskCards = new Runnable[1];
        renderTaskCards[0] = () -> {
            taskListWrap.textContent = "";
            for (int idx = 0; idx < draftTasks.size(); idx++) {
                final int ti = idx;
                JSONObject td = draftTasks.get(ti);
                HTMLElement tCard = add(taskListWrap, "div", "");
                tCard.className = "pact-task-card";

                HTMLElement tHead = add(tCard, "div", "");
                tHead.className = "pact-task-card-head";
                add(tHead, "span", Labels.t("cases.pactTaskItem", "작업 #") + (ti + 1)).className = "pact-task-badge";
                if (draftTasks.size() > 1) {
                    actionWithIcon(tHead, Labels.t("cases.pactTaskDel", "삭제"), () -> {
                        draftTasks.remove(ti);
                        renderTaskCards[0].run();
                        syncVisualToJson.run();
                    }, false, Icons.BAN, false);
                }

                HTMLElement tGrid = add(tCard, "div", "");
                tGrid.className = "form-grid";

                HTMLElement tidInput = textField(tGrid, Labels.t("cases.pactTaskId", "작업 ID"), "t" + (ti + 1) + "_impl", Icons.CODE_BRANCH);
                setFieldValue(tidInput, str(td, "task_id"));
                tidInput.addEventListener("input", evt -> { td.put("task_id", new JSONString(fieldValue(tidInput).trim())); syncVisualToJson.run(); });

                HTMLElement tSeatSelect = (HTMLElement) DomGlobal.document.createElement("md-outlined-select");
                tSeatSelect.setAttribute("label", Labels.t("cases.pactTaskSeat", "담당 에이전트"));
                String curSeatVal = str(td, "seat");
                if (compatibleSeats.isEmpty()) {
                    appendSelectOption(tSeatSelect, curSeatVal.isEmpty() ? defaultSeat : curSeatVal, curSeatVal.isEmpty() ? defaultSeat : curSeatVal, true);
                } else {
                    for (int si = 0; si < compatibleSeats.size(); si++) {
                        JSONObject st = compatibleSeats.get(si);
                        String sid = str(st, "seat_id");
                        String del = str(st, "delegate");
                        appendSelectOption(tSeatSelect, sid, del.isEmpty() || del.equalsIgnoreCase(sid) ? sid : (sid + " (" + del + ")"), sid.equals(curSeatVal) || (curSeatVal.isEmpty() && si == 0));
                    }
                }
                tSeatSelect.addEventListener("change", evt -> {
                    String nextSid = fieldValue(tSeatSelect).trim();
                    td.put("seat", new JSONString(nextSid));
                    for (JSONObject st : compatibleSeats) {
                        if (nextSid.equals(str(st, "seat_id"))) {
                            td.put("delegate", new JSONString(str(st, "delegate")));
                            break;
                        }
                    }
                    syncVisualToJson.run();
                });
                tGrid.appendChild(tSeatSelect);

                HTMLElement tClassSelect = (HTMLElement) DomGlobal.document.createElement("md-outlined-select");
                tClassSelect.setAttribute("label", Labels.t("cases.pactTaskClass", "작업 유형"));
                String curCls = str(td, "task_class");
                appendSelectOption(tClassSelect, "patch_small", Labels.t("cases.pactClsPatch", "소규모 패치 (patch_small)"), "patch_small".equals(curCls) || curCls.isEmpty());
                appendSelectOption(tClassSelect, "feature_impl", Labels.t("cases.pactClsFeat", "기능 구현 (feature_impl)"), "feature_impl".equals(curCls));
                appendSelectOption(tClassSelect, "refactor", Labels.t("cases.pactClsRef", "리팩터링 (refactor)"), "refactor".equals(curCls));
                appendSelectOption(tClassSelect, "verify_only", Labels.t("cases.pactClsVer", "검증 전용 (verify_only)"), "verify_only".equals(curCls));
                tClassSelect.addEventListener("change", evt -> { td.put("task_class", new JSONString(fieldValue(tClassSelect).trim())); syncVisualToJson.run(); });
                tGrid.appendChild(tClassSelect);

                HTMLElement tModeSelect = (HTMLElement) DomGlobal.document.createElement("md-outlined-select");
                tModeSelect.setAttribute("label", Labels.t("cases.pactTaskMode", "실행 모드"));
                String curMode = str(td, "mode");
                appendSelectOption(tModeSelect, "cell_execute", Labels.t("cases.pactModeExec", "격리 코드 수정 (cell_execute)"), !"read_only".equals(curMode));
                appendSelectOption(tModeSelect, "read_only", Labels.t("cases.pactModeRead", "읽기 전용 분석 (read_only)"), "read_only".equals(curMode));
                tModeSelect.addEventListener("change", evt -> { td.put("mode", new JSONString(fieldValue(tModeSelect).trim())); syncVisualToJson.run(); });
                tGrid.appendChild(tModeSelect);

                HTMLElement tMinInput = textField(tGrid, Labels.t("cases.pactTaskMin", "시간 한도 (분)"), "15", Icons.CLOCK);
                tMinInput.setAttribute("type", "number");
                setFieldValue(tMinInput, str(td, "max_minutes").isEmpty() ? "15" : str(td, "max_minutes"));
                tMinInput.addEventListener("input", evt -> { td.put("max_minutes", new JSONString(fieldValue(tMinInput).trim())); syncVisualToJson.run(); });

                HTMLElement tRunnerInput = textField(tGrid, Labels.t("cases.pactTaskVerify", "검증 러너 (선택)"), "go-test", Icons.CIRCLE_CHECK_SOLID);
                setFieldValue(tRunnerInput, str(td, "verify_runner"));
                tRunnerInput.addEventListener("input", evt -> { td.put("verify_runner", new JSONString(fieldValue(tRunnerInput).trim())); syncVisualToJson.run(); });

                HTMLElement tNonGoalsInput = textField(tGrid, Labels.t("cases.pactTaskNonGoals", "금지 사항 (쉼표 구분)"), "비호환 스키마 변경 금지", Icons.BAN);
                tNonGoalsInput.classList.add("form-span-full");
                setFieldValue(tNonGoalsInput, str(td, "non_goals"));
                tNonGoalsInput.addEventListener("input", evt -> { td.put("non_goals", new JSONString(fieldValue(tNonGoalsInput))); syncVisualToJson.run(); });

                if ("secure".equals(caseZone)) {
                    HTMLElement protLabel = add(tGrid, "label", "");
                    protLabel.className = "pact-protected-toggle form-span-full";
                    HTMLInputElement protCb = (HTMLInputElement) DomGlobal.document.createElement("input");
                    protCb.type = "checkbox";
                    protCb.checked = bool(td, "allow_protected_paths");
                    protCb.addEventListener("change", evt -> {
                        td.put("allow_protected_paths", JSONBoolean.getInstance(protCb.checked));
                        syncVisualToJson.run();
                    });
                    protLabel.appendChild(protCb);
                    add(protLabel, "span", Labels.t("cases.pactAllowProtected", ".github/workflows 등 보호 경로 쓰기 예외 포함 (수신함 고위험 승인 필수)"));
                }
            }
        };

        actionWithIcon(taskListHeader, Labels.t("cases.pactTaskAdd", "작업 추가"), () -> {
            JSONObject nt = new JSONObject();
            nt.put("task_id", new JSONString("t" + (draftTasks.size() + 1) + "_impl"));
            nt.put("task_class", new JSONString("patch_small"));
            nt.put("seat", new JSONString(defaultSeat));
            nt.put("delegate", new JSONString(defaultDel));
            nt.put("mode", new JSONString("cell_execute"));
            nt.put("max_minutes", new JSONString("15"));
            nt.put("max_retries", new JSONString("1"));
            nt.put("verify_runner", new JSONString("go-test"));
            nt.put("non_goals", new JSONString(""));
            nt.put("allow_protected_paths", JSONBoolean.getInstance(false));
            draftTasks.add(nt);
            renderTaskCards[0].run();
            syncVisualToJson.run();
        }, false, Icons.PLUS, false);

        pactIdField.addEventListener("input", evt -> syncVisualToJson.run());
        pactBlastField.addEventListener("input", evt -> syncVisualToJson.run());
        pactCompatSelect.addEventListener("change", evt -> syncVisualToJson.run());
        pactRollbackSelect.addEventListener("change", evt -> syncVisualToJson.run());
        renderTaskCards[0].run();
        syncVisualToJson.run();

        HTMLElement pactActions = add(box, "div", "");
        pactActions.className = "form-actions";
        actionWithIcon(pactActions, Labels.t("cases.s099", "실행 계획 승인 요청"), () -> {
            String raw = fieldValue(pactArea).trim();
            if (raw.isEmpty()) { rawWrap.style.display = ""; pactArea.focus(); return; }
            opsOpen = true;
            Host.submitCasePact(caseId, raw, fieldValue(pactDecInput));
        }, false, Icons.CODE_BRANCH, false).id = "submit-pact-btn";

        divider(box);

        // 3. Pact Ratify & Isolated Cell Execution
        add(box, "h4", Labels.t("cases.s100", "3. 실행 계획 승인 및 격리 작업공간 실행")).className = "settings-subhead";
        String ratStatus = pactRatified ? Labels.t("cases.s102", "승인 완료 (실행 준비됨)")
                : (canRatify ? Labels.t("cases.s103", "실행 계획 승인 가능")
                : (!pactId.isEmpty() ? Labels.t("cases.s104", "결정 수신함 승인 대기 중")
                : Labels.t("cases.s105", "실행 계획 미작성")));
        fieldWithIcon(box, Labels.t("cases.s101", "실행 계획 승인 상태"), ratStatus, Icons.SHIELD_CHECK_SOLID);

        HTMLElement runGrid = add(box, "div", "");
        runGrid.className = "form-grid";
        HTMLElement branchInput = textField(runGrid, Labels.t("cases.s107", "통합 대상 브랜치"), initDefaultBranch, Icons.CODE_BRANCH);
        branchInput.id = "run-target-branch";
        setFieldValue(branchInput, initDefaultBranch);
        final boolean[] overrideRunSession = {false};
        SessionPicker runSessPicker = buildSessionPicker(
                runGrid,
                "run-session-select",
                "run-session-input",
                Labels.t("cases.s187", "작업 담당 세션"),
                defaultSeat,
                collectSessionsForCaseAndSeat(row, payload, defaultSeat, defaultCaseSess),
                defaultCaseSess,
                selected -> overrideRunSession[0] = true
        );

        HTMLElement runActions = add(box, "div", "");
        runActions.className = "form-actions";
        if (!pactId.isEmpty() && !pactRatified && !canRatify) {
            actionWithIcon(runActions, Labels.t("cases.s109", "결정 수신함에서 승인하기"), () -> Host.go("/inbox"), false, Icons.ARROW_RIGHT, true);
        }
        if (canRatify) {
            actionWithIcon(runActions, Labels.t("cases.s106", "실행 계획 승인"), () -> {
                opsOpen = true;
                Host.ratifyCasePact(caseId, ratifyDecId);
            }, true, Icons.SHIELD_CHECK_SOLID, false).id = "ratify-pact-btn";
        }
        if (pactRatified) {
            HTMLElement runBtn = actionWithIcon(runActions, Labels.t("cases.s108", "격리 작업공간 실행 및 검증"), () -> {
                opsOpen = true;
                String chosenRunSess = overrideRunSession[0] ? runSessPicker.currentSession() : "";
                Host.runCase(caseId, fieldValue(branchInput), chosenRunSess, jsonStr -> {});
            }, true, Icons.ROCKET_SOLID, false);
            runBtn.id = "run-case-btn";
            if (!execEnabled) {
                // Keep clickable so server returns explicit guidance if -enable-execution wasn't set,
                // while visually keeping M3 button styling intact.
                runBtn.setAttribute("title", Labels.t("cases.s094", ""));
            }
        }

        cardEl.appendChild(box);
    }

    private static String resolveDefaultBranchForSeat(JSONObject payload, String seatId) {
        JSONObject repoBranches = obj(payload, "repo_default_branches");
        if (repoBranches != null) {
            String repoId = "";
            if (seatId != null && !seatId.trim().isEmpty()) {
                for (JSONValue sv : values(payload, "seats")) {
                    JSONObject st = sv.isObject();
                    if (st != null && seatId.trim().equals(str(st, "seat_id"))) {
                        repoId = str(st, "repo_id").trim();
                        break;
                    }
                }
            }
            if (!repoId.isEmpty() && !str(repoBranches, repoId).trim().isEmpty()) {
                return str(repoBranches, repoId).trim();
            }
            if (!str(repoBranches, "default").trim().isEmpty()) {
                return str(repoBranches, "default").trim();
            }
        }
        return "main";
    }

    private static String buildStructuredPactJson(
            String caseId, String caseZone, String pactId,
            String blastCsv, String compat, String rollback,
            String sessionId, List<JSONObject> tasks
    ) {
        StringBuilder sb = new StringBuilder();
        sb.append("{\n")
          .append("  \"schema_version\": 1,\n")
          .append("  \"pact_id\": \"").append(escapeJsonStr(pactId)).append("\",\n")
          .append("  \"revision\": 1,\n")
          .append("  \"case_id\": \"").append(escapeJsonStr(caseId)).append("\",\n")
          .append("  \"zone\": \"").append(escapeJsonStr(caseZone)).append("\",\n")
          .append("  \"outcome_forecast\": {\n")
          .append("    \"baseline\": {},\n")
          .append("    \"target\": {},\n")
          .append("    \"blast_radius\": ").append(csvToJsonStringArray(blastCsv, "services/**")).append(",\n")
          .append("    \"compatibility\": \"").append(escapeJsonStr(compat)).append("\",\n")
          .append("    \"rollback\": \"").append(escapeJsonStr(rollback)).append("\"\n")
          .append("  },\n")
          .append("  \"tasks\": [\n");
        String cleanSess = sessionId == null ? "" : sessionId.trim();
        for (int i = 0; i < tasks.size(); i++) {
            JSONObject t = tasks.get(i);
            String tid = str(t, "task_id").trim();
            if (tid.isEmpty()) tid = "t" + (i + 1) + "_impl";
            String tcls = str(t, "task_class").trim();
            if (tcls.isEmpty()) tcls = "patch_small";
            String tseat = str(t, "seat").trim();
            String tdel = str(t, "delegate").trim();
            String tmode = str(t, "mode").trim();
            if (tmode.isEmpty()) tmode = "cell_execute";
            int mins = parsePositiveInt(str(t, "max_minutes"), 15);
            int retries = parsePositiveInt(str(t, "max_retries"), 1);
            String runner = str(t, "verify_runner").trim();
            boolean allowProt = bool(t, "allow_protected_paths");
            sb.append("    {\n")
              .append("      \"task_id\": \"").append(escapeJsonStr(tid)).append("\",\n")
              .append("      \"task_class\": \"").append(escapeJsonStr(tcls)).append("\",\n")
              .append("      \"seat\": \"").append(escapeJsonStr(tseat)).append("\",\n");
            if (!cleanSess.isEmpty() && !"default".equals(cleanSess)) {
                sb.append("      \"session_id\": \"").append(escapeJsonStr(cleanSess)).append("\",\n");
            }
            sb.append("      \"zone\": \"").append(escapeJsonStr(caseZone)).append("\",\n")
              .append("      \"mode\": \"").append(escapeJsonStr(tmode)).append("\",\n")
              .append("      \"delegate\": \"").append(escapeJsonStr(tdel)).append("\",\n");
            if (allowProt) {
                sb.append("      \"allow_protected_paths\": true,\n");
            }
            sb.append("      \"depends_on\": [],\n")
              .append("      \"hub_inputs\": [],\n")
              .append("      \"local_inputs\": [],\n")
              .append("      \"non_goals\": ").append(csvToJsonStringArray(str(t, "non_goals"), "")).append(",\n")
              .append("      \"local_outputs\": [],\n")
              .append("      \"publish_artifacts\": [],\n")
              .append("      \"handoff\": {\n")
              .append("        \"answer_as\": \"diff_and_test_report\",\n")
              .append("        \"so_that\": \"이종 교차 검증 및 통합 병합\"\n")
              .append("      },\n")
              .append("      \"budget\": {\"max_minutes\": ").append(mins).append(", \"max_tokens\": 24000, \"max_retries\": ").append(retries).append("},\n");
            if (!runner.isEmpty()) {
                sb.append("      \"verify_cmds\": [{\"runner_id\": \"").append(escapeJsonStr(runner)).append("\", \"cwd\": \".\"}]\n");
            } else {
                sb.append("      \"verify_cmds\": []\n");
            }
            sb.append("    }").append(i + 1 < tasks.size() ? "," : "").append("\n");
        }
        sb.append("  ]\n}");
        return sb.toString();
    }

    private static int parsePositiveInt(String raw, int fallback) {
        if (raw == null || raw.trim().isEmpty()) return fallback;
        try {
            int v = Integer.parseInt(raw.trim());
            return v > 0 ? v : fallback;
        } catch (Exception e) {
            return fallback;
        }
    }

    private static String csvToJsonStringArray(String csv, String fallbackItem) {
        List<String> parts = new ArrayList<>();
        if (csv != null) {
            for (String raw : csv.split(",")) {
                String clean = raw.trim();
                if (!clean.isEmpty()) parts.add(clean);
            }
        }
        if (parts.isEmpty() && fallbackItem != null && !fallbackItem.isEmpty()) {
            parts.add(fallbackItem);
        }
        StringBuilder sb = new StringBuilder("[");
        for (int i = 0; i < parts.size(); i++) {
            if (i > 0) sb.append(", ");
            sb.append("\"").append(escapeJsonStr(parts.get(i))).append("\"");
        }
        sb.append("]");
        return sb.toString();
    }

    private static String buildStarterPactJson(String caseId, String caseZone, String pactId, String seatId, String delegate, String sessionId) {
        String cleanSess = sessionId == null ? "" : sessionId.trim();
        String sessLine = (!cleanSess.isEmpty() && !"default".equals(cleanSess))
                ? "      \"session_id\": \"" + escapeJsonStr(cleanSess) + "\",\n"
                : "";
        return "{\n"
                + "  \"schema_version\": 1,\n"
                + "  \"pact_id\": \"" + escapeJsonStr(pactId) + "\",\n"
                + "  \"revision\": 1,\n"
                + "  \"case_id\": \"" + escapeJsonStr(caseId) + "\",\n"
                + "  \"zone\": \"" + escapeJsonStr(caseZone) + "\",\n"
                + "  \"outcome_forecast\": {\n"
                + "    \"baseline\": {},\n"
                + "    \"target\": {},\n"
                + "    \"blast_radius\": [\"services/**\"],\n"
                + "    \"compatibility\": \"backward_compatible\",\n"
                + "    \"rollback\": \"instant_git_revert\"\n"
                + "  },\n"
                + "  \"tasks\": [\n"
                + "    {\n"
                + "      \"task_id\": \"t1_impl\",\n"
                + "      \"task_class\": \"patch_small\",\n"
                + "      \"seat\": \"" + escapeJsonStr(seatId) + "\",\n"
                + sessLine
                + "      \"zone\": \"" + escapeJsonStr(caseZone) + "\",\n"
                + "      \"mode\": \"cell_execute\",\n"
                + "      \"delegate\": \"" + escapeJsonStr(delegate) + "\",\n"
                + "      \"depends_on\": [],\n"
                + "      \"hub_inputs\": [],\n"
                + "      \"local_inputs\": [],\n"
                + "      \"non_goals\": [\"비호환 스키마 변경 금지\"],\n"
                + "      \"local_outputs\": [],\n"
                + "      \"publish_artifacts\": [],\n"
                + "      \"handoff\": {\n"
                + "        \"answer_as\": \"diff_and_test_report\",\n"
                + "        \"so_that\": \"이종 교차 검증 및 통합 병합\"\n"
                + "      },\n"
                + "      \"budget\": {\"max_minutes\": 15, \"max_tokens\": 24000, \"max_retries\": 1},\n"
                + "      \"verify_cmds\": [{\"runner_id\": \"go-test\", \"cwd\": \".\"}]\n"
                + "    }\n"
                + "  ]\n"
                + "}";
    }

    private static String escapeJsonStr(String s) {
        if (s == null) return "";
        return s.replace("\\", "\\\\").replace("\"", "\\\"");
    }

    private static HTMLElement textField(HTMLElement parent, String label, String placeholder, Icons.Icon icon) {
        HTMLElement tf = (HTMLElement) DomGlobal.document.createElement("md-outlined-text-field");
        tf.setAttribute("label", label);
        tf.setAttribute("aria-label", label);
        tf.setAttribute("placeholder", placeholder);
        if (icon != null) Icons.slot(tf, "leading-icon", icon);
        parent.appendChild(tf);
        return tf;
    }

    private static HTMLElement textareaField(HTMLElement parent, String label, String placeholder, int rows) {
        HTMLElement tf = (HTMLElement) DomGlobal.document.createElement("md-outlined-text-field");
        tf.className = "agent-prompt-textarea";
        tf.setAttribute("type", "textarea");
        tf.setAttribute("rows", String.valueOf(Math.max(3, rows)));
        tf.setAttribute("label", label);
        tf.setAttribute("aria-label", label);
        tf.setAttribute("placeholder", placeholder);
        parent.appendChild(tf);
        return tf;
    }

    private static final class SessionPicker {
        final SessionSuggestBox box;
        final JSONObject payloadRef;

        SessionPicker(SessionSuggestBox box, JSONObject payloadRef) {
            this.box = box;
            this.payloadRef = payloadRef;
        }

        String currentSession() {
            return box.currentSession();
        }

        void refreshOptions(String seatId, List<String> sessions, String preferred) {
            List<SessionSuggestBox.SessionItem> items = SessionSuggestBox.parseSeatItems(payloadRef, seatId, sessions);
            String seatPref = SessionSuggestBox.resolvePreferredSession(payloadRef, seatId, items);
            String active = (preferred == null || preferred.trim().isEmpty()) ? seatPref : preferred.trim();
            box.selectExisting(active);
            box.updateItems(seatId, items, seatPref, active);
        }
    }

    private SessionPicker buildSessionPicker(
            HTMLElement grid,
            String selectId,
            String newInputId,
            String label,
            String seatId,
            List<String> existingSessions,
            String initialSession,
            java.util.function.Consumer<String> onSessionChange
    ) {
        HTMLElement newInput = (HTMLElement) DomGlobal.document.createElement("md-outlined-text-field");
        newInput.id = newInputId;
        newInput.setAttribute("label", Labels.t("cases.s186", "새 세션 ID"));
        newInput.setAttribute("aria-label", Labels.t("cases.s186", "새 세션 ID"));
        newInput.setAttribute("placeholder", "s-2");
        Icons.slot(newInput, "leading-icon", Icons.CODE_BRANCH);
        newInput.setAttribute("hidden", "");

        SessionSuggestBox box = new SessionSuggestBox(
                grid,
                selectId,
                "",
                label,
                newInput,
                onSessionChange
        );
        grid.appendChild(newInput);

        SessionPicker picker = new SessionPicker(box, payloadForSessionTitles);
        picker.refreshOptions(seatId, existingSessions, initialSession);
        return picker;
    }

    private List<String> collectSessionsForCaseAndSeat(JSONObject row, JSONObject payload, String seatId, String extraDefault) {
        Set<String> out = new LinkedHashSet<>();
        out.add("default");
        if (extraDefault != null && !extraDefault.trim().isEmpty()) {
            out.add(extraDefault.trim());
        }
        JSONObject seatSessions = obj(payload, "seat_sessions");
        if (seatSessions != null) {
            if (seatId != null && !seatId.trim().isEmpty()) {
                for (JSONValue v : values(seatSessions, seatId.trim())) {
                    if (v.isString() != null && !v.isString().stringValue().trim().isEmpty()) {
                        out.add(v.isString().stringValue().trim());
                    }
                }
            } else {
                for (String k : seatSessions.keySet()) {
                    for (JSONValue v : values(seatSessions, k)) {
                        if (v.isString() != null && !v.isString().stringValue().trim().isEmpty()) {
                            out.add(v.isString().stringValue().trim());
                        }
                    }
                }
            }
        }
        for (JSONValue v : values(row, "active_runs")) {
            JSONObject o = v.isObject();
            if (o != null && str(o, "seat_id").equals(seatId) && !str(o, "session_id").isEmpty()) out.add(str(o, "session_id"));
        }
        for (JSONValue v : values(row, "recent_outputs")) {
            JSONObject o = v.isObject();
            if (o != null && str(o, "seat_id").equals(seatId) && !str(o, "session_id").isEmpty()) out.add(str(o, "session_id"));
        }
        for (JSONValue v : values(row, "steering_notes")) {
            JSONObject o = v.isObject();
            if (o != null && str(o, "seat_id").equals(seatId) && !str(o, "session_id").isEmpty()) out.add(str(o, "session_id"));
        }
        return new ArrayList<>(out);
    }

    static void appendSelectOption(HTMLElement select, String val, String headline, boolean selected) {
        appendSelectOption(select, val, headline, selected, null);
    }

    static void appendSelectOption(HTMLElement select, String val, String headline, boolean selected, String fullTitle) {
        HTMLElement opt = (HTMLElement) DomGlobal.document.createElement("md-select-option");
        opt.setAttribute("value", val);
        if (selected) opt.setAttribute("selected", "");
        if (fullTitle != null && !fullTitle.isEmpty()) {
            opt.setAttribute("title", fullTitle);
        }
        add(opt, "div", headline).setAttribute("slot", "headline");
        select.appendChild(opt);
    }

    static String truncateOptionLabel(String text, int maxChars) {
        if (text == null) return "";
        String trimmed = text.trim();
        if (maxChars <= 1 || trimmed.length() <= maxChars) return trimmed;
        return trimmed.substring(0, maxChars - 1).trim() + "…";
    }

    private void populateCaseMetrics(HTMLElement c, JSONObject row, boolean showFullLimits) {
        fieldWithIcon(c, Labels.t("cases.s023", "검증 관문"), str(row, "gates_passed") + " / " + str(row, "gates_total"), Icons.SHIELD_CHECK);
        JSONObject budget = obj(row, "appetite");
        if (budget != null) {
            double spentMin = num(budget, "spent_minutes");
            double maxMin = num(budget, "max_minutes");
            fieldWithIcon(c, Labels.t("cases.s024", "시간 한도"), str(budget, "spent_minutes") + " / " + str(budget, "max_minutes") + Labels.t("cases.s025", "분"), Icons.CLOCK);
            if (spentMin > 0) {
                progress(c, spentMin, maxMin);
            }
            if (showFullLimits) {
                String spentUsd = str(budget, "spent_cost_usd").isEmpty() ? "0" : str(budget, "spent_cost_usd");
                String maxUsd = str(budget, "max_cost_usd").isEmpty() ? "0" : str(budget, "max_cost_usd");
                fieldWithIcon(c, Labels.t("cases.s175", "비용 한도"), "$" + spentUsd + " / $" + maxUsd, Icons.BOLT);
                int retries = (int) num(row, "max_retries");
                if (retries <= 0) retries = 2;
                fieldWithIcon(c, Labels.t("cases.s176", "재시도 한도"), Labels.t("cases.s177", "작업당 최대 ") + retries + Labels.t("cases.s178", "회"), Icons.ARROWS_ROTATE);
            }
        }
        JSONObject fc = obj(row, "forecast");
        JSONObject eta = obj(fc, "eta");
        String caseState = str(row, "state");
        boolean isFinal = "verified".equals(caseState) || "closed".equals(caseState) || bool(row, "aborted");
        if (eta != null && !isFinal) {
            String p50 = str(eta, "p50_minutes"), p85 = str(eta, "p85_minutes");
            if (!p50.isEmpty() && !p85.isEmpty()) {
                fieldWithIcon(c, Labels.t("cases.s026", "예측 ETA"), "P50 " + p50 + Labels.t("cases.s027", "분 ~ P85 ") + p85 + Labels.t("cases.s025", "분"), Icons.BOLT);
            }
        }
    }

    private void renderPactDagAndKanban(String caseId, String pactId, List<JSONValue> dagRaw) {
        List<FlowGraph.Node> nodes = new ArrayList<>();
        List<FlowGraph.Edge> edges = new ArrayList<>();

        HTMLElement lanes = kanbanBoard(
                root(),
                "TASK EXECUTION KANBAN",
                Labels.t("cases.s029", "헌장 태스크 및 결정 관문 칸반"),
                pactId.isEmpty() ? caseId : pactId,
                "task-board"
        );
        HTMLElement laneBlocked = kanbanLaneWithIcon(lanes, Labels.t("cases.s030", "승인 및 선행 잠금"), "warn", Icons.LOCK);
        HTMLElement lanePending = kanbanLaneWithIcon(lanes, Labels.t("cases.s031", "실행 대기"), "neutral", Icons.CLOCK);
        HTMLElement laneRunning = kanbanLaneWithIcon(lanes, Labels.t("cases.s032", "실행 및 검증 중"), "active", Icons.GEARS);
        HTMLElement laneDone = kanbanLaneWithIcon(lanes, Labels.t("cases.s033", "검증 완료 및 판정"), "done", Icons.CIRCLE_CHECK_SOLID);

        for (JSONValue val : dagRaw) {
            JSONObject n = val.isObject();
            if (n == null) continue;
            String nid = str(n, "id");
            String kind = str(n, "kind");
            String label = str(n, "label");
            String sub = str(n, "sub");
            String zone = str(n, "zone");
            String status = str(n, "status");
            boolean isDecision = "decision".equals(kind);

            String nodeCode = isDecision ? (Labels.t("cases.s034", "결정 / ") + zone) : (Labels.t("cases.s035", "태스크 / ") + zone);
            String badge = dagStatusLabel(status, isDecision);
            String tone = dagStatusTone(status);
            Runnable nav = isDecision && "blocked".equals(status) ? () -> Host.go("/inbox") : null;
            nodes.add(new FlowGraph.Node(nid, nodeCode, label, sub, badge, tone, -1, nav));

            List<String> depLabels = new ArrayList<>();
            for (JSONValue depVal : values(n, "depends_on")) {
                if (depVal.isString() == null) continue;
                String dep = depVal.isString().stringValue();
                depLabels.add(dep);
                String edgeStyle = "blocked".equals(status) ? "dashed" : ("running".equals(status) ? "active" : "normal");
                edges.add(new FlowGraph.Edge(dep, nid, edgeStyle, dep.startsWith("decision:") ? Labels.t("cases.s036", "승인") : ""));
            }

            HTMLElement targetLane;
            if ("blocked".equals(status)) targetLane = laneBlocked;
            else if ("running".equals(status)) targetLane = laneRunning;
            else if ("passed".equals(status) || "failed".equals(status)) targetLane = laneDone;
            else targetLane = lanePending;

            HTMLElement item = subCardIn(targetLane, nodeCode, label, badge, tone);
            if (!sub.isEmpty()) field(item, isDecision ? Labels.t("cases.s037", "결정 분류") : Labels.t("cases.s038", "담당 에이전트"), sub);
            if (!depLabels.isEmpty()) field(item, Labels.t("cases.s039", "선행 조건"), String.join(", ", depLabels));
        }

        finishKanban(lanes);
        FlowGraph.render(
                root(),
                "PACT DEPENDENCY GRAPH",
                Labels.t("cases.s040", "태스크 및 결정 의존성 흐름도"),
                pactId.isEmpty() ? (Labels.t("cases.s041", "케이스 ") + caseId) : (Labels.t("cases.s042", "헌장 ") + pactId),
                "dag-graph",
                null,
                nodes,
                edges
        );
    }

    private void caseLink(HTMLElement parent,String label,String id) {
        actionWithIcon(parent,label,() -> Host.go("/cases/" + URL.encodePathSegment(id)),false,Icons.ARROW_RIGHT,true);
    }

    private HTMLElement renderDynamicCaseStageGraph(String caseId, String currentState, List<CaseStepItem> steps, List<JSONValue> handoffs, boolean canEditSteps) {
        boolean isDone = "verified".equals(currentState) || "closed".equals(currentState);
        boolean alert = "at_risk".equals(currentState) || "blocked_on_decision".equals(currentState);
        List<FlowGraph.Node> nodes = new ArrayList<>();
        List<FlowGraph.Edge> edges = new ArrayList<>();

        HTMLElement peerDetails = (HTMLElement) DomGlobal.document.createElement("section");
        if (!steps.isEmpty()) {
            for (int i = 0; i < steps.size(); i++) {
                CaseStepItem st = steps.get(i);
                String nid = "step_" + st.stepId;
                String code = "STEP " + (i + 1);
                String tone;
                String badge;
                if ("done".equals(st.status)) {
                    tone = "done";
                    badge = Labels.t("cases.s048", "완료");
                } else if ("in_progress".equals(st.status)) {
                    tone = "active";
                    badge = Labels.t("cases.s065", "실행 중");
                } else if ("failed".equals(st.status)) {
                    tone = "error";
                    badge = Labels.t("cases.s019", "실패");
                } else if ("skipped".equals(st.status)) {
                    tone = "neutral";
                    badge = Labels.t("cases.s068", "중단됨");
                } else {
                    tone = "neutral";
                    badge = Labels.t("cases.s049", "예정");
                }
                String subMeta = st.assignedSeat.isEmpty() ? st.detail
                        : (st.detail.isEmpty() ? ("@" + st.assignedSeat) : ("@" + st.assignedSeat + " / " + st.detail));
                if (st.todos != null) {
                    for (int n = 0; n < st.todos.size(); n++) {
                        JSONObject todo = st.todos.get(n).isObject();
                        if (todo != null) subMeta += " · " + ("done".equals(str(todo, "status")) ? "☑ " : "☐ ") + str(todo, "title");
                    }
                }
                List<JSONObject> links = new ArrayList<>();
                for (JSONValue value : handoffs) {
                    JSONObject h = value.isObject();
                    if (h != null && !str(h,"child_case").isEmpty() && (st.stepId.equals(str(h,"todo_id")) || st.stepId.equals(str(h,"step")))) links.add(h);
                }
                Runnable open = links.isEmpty() ? null : () -> {
                    if (links.size()==1) Host.go("/cases/"+URL.encodePathSegment(str(links.get(0),"child_case")));
                    else {
                        peerDetails.textContent="";
                        for(JSONObject h:links) caseLink(peerDetails,str(h,"request"),str(h,"child_case"));
                    }
                };
                nodes.add(new FlowGraph.Node(nid, code, st.title, subMeta, badge+(open==null?"":" ↗"), tone, i, open));
                if (i > 0) {
                    boolean activeEdge = "done".equals(steps.get(i - 1).status) || "in_progress".equals(st.status) || "done".equals(st.status);
                    edges.add(new FlowGraph.Edge("step_" + steps.get(i - 1).stepId, nid, activeEdge ? "active" : "normal", ""));
                }
            }
        } else {
            nodes.add(new FlowGraph.Node("s0", "ASSIGN", Labels.t("cases.s043", "접수 및 분류"), caseId, Labels.t("cases.s048", "완료"), "done", 0, null));
            String midTone = isDone ? "done" : (alert ? "error" : "active");
            String midBadge = isDone ? Labels.t("cases.s048", "완료") : stateLabel(currentState);
            nodes.add(new FlowGraph.Node("s1", "AGENT TODO", Labels.t("cases.planWait", "담당 에이전트 작업 단계 수립 대기"), currentState, midBadge, midTone, 1, null));
            nodes.add(new FlowGraph.Node("s2", "FINISH", Labels.t("cases.s009", "검증 완료 및 종결"), "verified", isDone ? Labels.t("cases.s048", "완료") : Labels.t("cases.s049", "예정"), isDone ? "done" : "neutral", 2, null));
            edges.add(new FlowGraph.Edge("s0", "s1", "active", ""));
            edges.add(new FlowGraph.Edge("s1", "s2", isDone ? "active" : "normal", ""));
        }

        Set<String> owners = new LinkedHashSet<>();
        for (JSONValue value : handoffs) {
            JSONObject handoff = value.isObject();
            if (handoff == null) continue;
            String id = str(handoff, "id"), from = str(handoff, "from"), to = (str(handoff,"node").isEmpty() ? "" : str(handoff,"node")+"/") + str(handoff, "to");
            String sourceStep = str(handoff,"todo_id").isEmpty() ? str(handoff,"step") : str(handoff,"todo_id");
            String origin = "owner-" + from + "-" + sourceStep;
            for (JSONValue candidate : handoffs) {
                if (candidate.isObject() != null && str(candidate.isObject(),"id").equals(sourceStep)) {origin = sourceStep; break;}
            }
            for (int i = 0; i < steps.size(); i++) {
                CaseStepItem step = steps.get(i);
                if (step.stepId.equals(str(handoff,"step")) && step.todos!=null) {
                    for (int n=0;n<step.todos.size();n++) {
                        JSONObject sub=step.todos.get(n).isObject();
                        if(sub!=null && str(sub,"step_id").equals(sourceStep)) {
                            origin="todo_"+step.stepId+"_"+sourceStep;
                            if (owners.add(origin)) {
                                nodes.add(new FlowGraph.Node(origin,from,str(sub,"title"),"","","neutral",-1,null));
                                edges.add(new FlowGraph.Edge("step_"+step.stepId,origin,"normal",""));
                            }
                            break;
                        }
                    }
                }
                if (origin.startsWith("todo_")) break;
                if (step.stepId.equals(sourceStep)) {origin = "step_" + step.stepId; break;}
            }
            if (origin.startsWith("owner-") && owners.add(origin)) {
                nodes.add(new FlowGraph.Node(origin, from, str(handoff, "step"), "", "", "neutral", 0, null));
            }
            String status = str(handoff, "status");
            String remoteNode = str(handoff, "node");
            String a2aState = bool(handoff, "failed") ? "failed" : "delivered".equals(status) ? "completed" : "running".equals(status) ? "working" : "submitted";
            String tone = bool(handoff,"failed") ? "error" : "delivered".equals(status) ? "done" : "running".equals(status) ? "active" : "neutral";
            Runnable inspect = () -> {
                peerDetails.textContent = "";
                add(peerDetails,"h4",from + " → " + to);
                field(peerDetails, Labels.t("cases.peerProtocol", "통신 프로토콜"), remoteNode.isEmpty() ? "A2A (" + a2aState + ")" : "A2A · " + remoteNode + " (" + a2aState + ")");
                if (!id.isEmpty()) field(peerDetails, Labels.t("remote.a2aTaskId", "A2A Task ID"), id);
                if (!str(handoff,"child_case").isEmpty()) caseLink(peerDetails,str(handoff,"child_case"),str(handoff,"child_case"));
                renderMarkdown(peerDetails,str(handoff,"request"));
                field(peerDetails,Labels.t("cases.peerExpected","기대 결과"),str(handoff,"expected"));
                if (!str(handoff,"result").isEmpty()) renderMarkdown(peerDetails, str(handoff,"result"));
                if (!str(handoff,"revision").isEmpty()) field(peerDetails,Labels.t("cases.peerRevision","작업 기준 커밋"),str(handoff,"revision"));
                if (!str(handoff,"commit").isEmpty()) field(peerDetails,Labels.t("cases.peerCommit","결과 커밋"),str(handoff,"commit"));
            };
            String badgeText = Labels.t("cases.peer."+status,status) + (remoteNode.isEmpty() ? "" : " · A2A");
            nodes.add(new FlowGraph.Node(id, to, str(handoff,"request"), str(handoff,"expected"), badgeText, tone, -1, inspect));
            edges.add(new FlowGraph.Edge(origin, id, "normal", from + " → " + to));
            if (!str(handoff,"result").isEmpty()) {
                nodes.add(new FlowGraph.Node(id+"-reply", from, str(handoff,"result"), str(handoff,"commit").isEmpty() ? str(handoff,"revision") : str(handoff,"commit"), Labels.t("cases.peer."+status,status), tone, -1, inspect));
                edges.add(new FlowGraph.Edge(id, id+"-reply", "normal", to + " → " + from));
            }
        }
        HTMLElement panel = FlowGraph.render(
                root(),
                "CASE PROGRESS GRAPH",
                Labels.t("cases.dynGraphTitle", "에이전트 작업 단계 그래프"),
                Labels.t("cases.s051", "현재 상태: ") + stateLabel(currentState),
                "stage-graph",
                null,
                nodes,
                edges
        );

        if (!handoffs.isEmpty()) panel.appendChild(peerDetails);
        if (canEditSteps) {
            HTMLDetailsElement editor = (HTMLDetailsElement) DomGlobal.document.createElement("details");
            editor.className = "case-steps-editor";
            HTMLElement edSum = add(editor, "summary", "");
            edSum.className = "form-summary";
            Icons.inline(edSum, Icons.COMPASS_DRAFTING);
            add(edSum, "span", Labels.t("cases.stepsEditSummary", "작업 단계 직접 편집"));

            add(editor, "p", Labels.t("cases.stepsEditHint",
                    "한 줄에 하나씩 `- [ ] @에이전트ID 할 일`, `- [-] 진행 중`, `- [x] 완료`, `- [!] 실패` 형식으로 입력하면 단계별로 담당 에이전트를 배정해 실행할 수 있습니다."))
                    .className = "panel-sub";

            add(editor, "p", Labels.t("cases.completionHint", "완료 조건은 담당자 뒤에 [report], [change], [go-test], [change+go-test]로 지정합니다.")).className = "panel-sub";
            HTMLElement ta = textareaField(editor, Labels.t("view.s021", "진행 단계"), "- [ ] @backend 원인 파악 및 수정\n- [ ] @frontend UI 반영\n- [ ] 통합 검증", 4);
            ta.id = "case-steps-textarea";
            StringBuilder initLines = new StringBuilder();
            for (CaseStepItem st : steps) {
                String mark = "done".equals(st.status) ? "x" : ("in_progress".equals(st.status) ? "-" : ("failed".equals(st.status) ? "!" : ("skipped".equals(st.status) ? "/" : " ")));
                if (initLines.length() > 0) initLines.append("\n");
                initLines.append("- [").append(mark).append("] ");
                if (!st.assignedSeat.isEmpty()) initLines.append("@").append(st.assignedSeat).append(" ");
                if (!st.completion.isEmpty()) initLines.append("[").append(st.completion).append("] ");
                initLines.append(st.title).append(" {#").append(st.stepId).append("}");
            }
            if (initLines.length() > 0) {
                setFieldValue(ta, initLines.toString());
            }

            HTMLElement edActions = add(editor, "div", "");
            edActions.className = "form-actions";
            actionWithIcon(edActions, Labels.t("cases.stepsPlanBtn", "리드 에이전트로 작업 단계 초안 생성"), () -> {
                Host.planCaseSteps(caseId, "", "", r -> {});
            }, false, Icons.LIGHTBULB, false).id = "plan-case-steps-btn";
            actionWithIcon(edActions, Labels.t("cases.stepsSaveBtn", "진행 단계 반영"), () -> {
                JSONArray arr = new JSONArray();
                Set<String> reused = new LinkedHashSet<>();
                String idPrefix = "step_" + System.currentTimeMillis() + "_";
                for (String rawLine : fieldValue(ta).split("\n")) {
                    String line = rawLine.trim();
                    if (line.isEmpty()) continue;
                    String status = "pending";
                    String title = line;
                    if (line.startsWith("- [") && line.length() > 5 && line.charAt(4) == ']') {
                        char cMark = line.charAt(3);
                        if (cMark == 'x' || cMark == 'X') status = "done";
                        else if (cMark == '-' || cMark == '~' || cMark == '>') status = "in_progress";
                        else if (cMark == '!') status = "failed";
                        else if (cMark == '/') status = "skipped";
                        title = line.substring(5).trim();
                    } else if (line.startsWith("[") && line.length() > 3 && line.charAt(2) == ']') {
                        char cMark = line.charAt(1);
                        if (cMark == 'x' || cMark == 'X') status = "done";
                        else if (cMark == '-' || cMark == '~' || cMark == '>') status = "in_progress";
                        else if (cMark == '!') status = "failed";
                        else if (cMark == '/') status = "skipped";
                        title = line.substring(3).trim();
                    } else if (line.startsWith("- ")) {
                        title = line.substring(2).trim();
                    }
                    String stepSeat = "";
                    if (title.startsWith("@")) {
                        int sp = title.indexOf(' ');
                        if (sp > 1 && sp < title.length() - 1) {
                            stepSeat = title.substring(1, sp).trim();
                            if (stepSeat.endsWith(":")) stepSeat = stepSeat.substring(0, stepSeat.length() - 1);
                            title = title.substring(sp + 1).trim();
                        }
                    }
                    if (title.isEmpty()) continue;
                    JSONObject item = new JSONObject();
                    String stepId = idPrefix + arr.size();
                    String explicitId = "";
                    int marker = title.lastIndexOf(" {#");
                    if (marker > 0 && title.endsWith("}")) {
                        explicitId = title.substring(marker + 3, title.length() - 1);
                        title = title.substring(0, marker).trim();
                    }
                    item.put("title", new JSONString(title));
                    item.put("status", new JSONString(status));
                    if (!stepSeat.isEmpty()) item.put("assigned_seat", new JSONString(stepSeat));
                    for (CaseStepItem prev : steps) {
                        String oldTitle = prev.completion.isEmpty() ? prev.title : "[" + prev.completion + "] " + prev.title;
                        if ((explicitId.isEmpty() ? oldTitle.equals(title) && prev.assignedSeat.equals(stepSeat) : explicitId.equals(prev.stepId)) && reused.add(prev.stepId)) {
                            stepId = prev.stepId;
                            if (prev.todos != null) item.put("todos", prev.todos);
                            if (!prev.detail.isEmpty()) item.put("detail", new JSONString(prev.detail));
                            if (prev.assignedSeat.equals(stepSeat) && !prev.session.isEmpty()) item.put("assigned_session", new JSONString(prev.session));
                            break;
                        }
                    }
                    item.put("step_id", new JSONString(stepId));
                    arr.set(arr.size(), item);
                }
                Host.updateCaseSteps(caseId, arr.toString(), r -> {});
            }, false, Icons.CHECK, false).id = "save-case-steps-btn";
            panel.appendChild(editor);
        }

        return panel;
    }

    private static int operationalLane(String state, boolean hasActiveRun, boolean hasOutputs) {
        if ("verified".equals(state) || "closed".equals(state)) return 3;
        if ("blocked_on_decision".equals(state) || "crest_review".equals(state) || "at_risk".equals(state) || "coordinating".equals(state)) {
            return 2;
        }
        if (hasActiveRun || "cell_running".equals(state) || "gate_checking".equals(state) || "integrating".equals(state) || "pact_drafted".equals(state)) {
            return 1;
        }
        if ("investigating".equals(state) && hasOutputs) {
            return 1;
        }
        return "triage".equals(state) ? 0 : 1;
    }

    private static int operationalLaneForRow(JSONObject row) {
        String state = str(row, "state");
        boolean hasActiveRun = !values(row, "active_runs").isEmpty();
        if (!"verified".equals(state) && !"closed".equals(state) && bool(row, "queued") && !hasActiveRun) {
            return 0;
        }
        return operationalLane(state, hasActiveRun, !values(row, "recent_outputs").isEmpty());
    }

    private static String stateLabel(String state) {
        if (state == null) return Labels.t("cases.s016", "대기");
        switch (state) {
            case "triage": return Labels.t("cases.s052", "접수 분류");
            case "investigating": return Labels.t("cases.s053", "원인 분석");
            case "at_risk": return Labels.t("cases.s054", "진행 지연 주의");
            case "coordinating": return Labels.t("cases.s055", "복수 에이전트 조율");
            case "pact_drafted": return Labels.t("cases.s056", "실행 계획 초안");
            case "crest_review": return Labels.t("cases.s057", "계획 승인 대기");
            case "blocked_on_decision": return Labels.t("cases.s058", "관리자 결정 대기");
            case "cell_running": return Labels.t("cases.s059", "격리 구현 중");
            case "gate_checking": return Labels.t("cases.s060", "관문 검증 중");
            case "integrating": return Labels.t("cases.s047", "통합 병합 검증");
            case "verified": return Labels.t("cases.s061", "검증 완료");
            case "closed": return Labels.t("cases.s062", "종결");
            default: return state;
        }
    }

    private static String stateTone(String state) {
        if ("at_risk".equals(state) || "blocked_on_decision".equals(state)) return "error";
        if ("pact_drafted".equals(state) || "crest_review".equals(state)) return "warn";
        if ("verified".equals(state) || "closed".equals(state)) return "done";
        if ("triage".equals(state)) return "neutral";
        return "active";
    }

    private static String dagStatusLabel(String status, boolean isDecision) {
        if ("passed".equals(status)) return isDecision ? Labels.t("cases.s063", "승인됨") : Labels.t("cases.s018", "통과");
        if ("failed".equals(status)) return isDecision ? Labels.t("cases.s064", "거절됨") : Labels.t("cases.s019", "실패");
        if ("running".equals(status)) return Labels.t("cases.s065", "실행 중");
        if ("blocked".equals(status)) return isDecision ? Labels.t("cases.s066", "승인 대기") : Labels.t("cases.s067", "잠금 대기");
        if ("cancelled".equals(status)) return Labels.t("cases.s068", "중단됨");
        return Labels.t("cases.s016", "대기");
    }

    private static String dagStatusTone(String status) {
        if ("passed".equals(status)) return "done";
        if ("failed".equals(status)) return "error";
        if ("running".equals(status)) return "active";
        if ("blocked".equals(status)) return "warn";
        return "neutral";
    }
}
