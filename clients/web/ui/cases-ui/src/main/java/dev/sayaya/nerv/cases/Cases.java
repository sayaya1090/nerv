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
    boolean createOpen = false;
    final IssueFilters issueFilters = new IssueFilters();
    boolean triageOpen = false;
    boolean showClosedIssues = false;
    boolean attachOpen = false;
    boolean opsOpen = false;
    boolean steerOpen = false;
    boolean archiveOpen = false;
    String archiveQuery = "";
    String selectedAssignTargetCase = "";
    String selectedBulkMode = "propose";
    int issuePage = 0;
    int issuePageSize = 10;
    String issueSearchQuery = "";
    boolean issueUnassignedOnly = true;
    boolean issueCompactView = false;
    final Set<String> selectedIssueIds = new LinkedHashSet<>();
    final Map<String, String> lastFindingsByCase = new HashMap<>();
    final Map<String, String> activeTabByCase = new HashMap<>();
    JSONObject payloadForSessionTitles;
    final IssueTriagePanel issueTriagePanel = new IssueTriagePanel(this);
    final CaseAdvancedOpsPanel advancedOpsPanel = new CaseAdvancedOpsPanel(this);
    final CaseStageGraph stageGraph = new CaseStageGraph(this);

    public void onModuleLoad() { Host.register("cases", this::render); }

    void render(String source, String detail) {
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
            panel("triage", () -> issueTriagePanel.renderIssueTriagePanel(payload, rows), targets, fields(payload, "issues", "seats", "deployment_tier", "connectors", "can_sync_workspace_issues", "can_create_workspace_case", "issues_syncing", "issues_syncing_connectors"));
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

    String resolveCaseSessionTitle(String seatId, String sessionId, String caseGoal) {
        return SessionSuggestBox.resolveSessionTitle(payloadForSessionTitles, seatId, sessionId, caseGoal);
    }

    void appendSessionBadge(HTMLElement parent, String seatId, String sessionId, String caseGoal) {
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

    static String suggestNextCaseId(JSONObject payload) {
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

    void renderCreateCasePanel(JSONObject payload, boolean autoOpenEmptyWorkspace) {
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
        seatSelect.setAttribute("label", Labels.t("cases.s196", "컴패니언 배속"));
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
            appendSelectOption(seatSelect, "", Labels.t("cases.s197", "자동 추천 컴패니언 배속"), true);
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

        HTMLElement budgetRow = add(grid, "div", "");
        budgetRow.className = "case-budget-field form-span-full";
        HTMLElement minInput = textField(budgetRow, Labels.t("cases.s076", "시간 한도 (분)"), "45", Icons.CLOCK);
        minInput.id = "new-case-minutes";
        setFieldValue(minInput, "45");
        HTMLElement presetBar = add(budgetRow, "div", "");
        presetBar.id = "new-case-minutes-presets";
        presetBar.className = "case-budget-presets";
        String[][] minPresets = new String[][]{
                {"45", Labels.t("cases.budgetPreset45m", "45분")},
                {"120", Labels.t("cases.budgetPreset2h", "2시간 (120분)")},
                {"240", Labels.t("cases.budgetPreset4h", "4시간 (240분)")},
                {"480", Labels.t("cases.budgetPreset8h", "8시간 (480분)")}
        };
        for (String[] preset : minPresets) {
            final String presetVal = preset[0];
            HTMLElement pBtn = add(presetBar, "button", preset[1]);
            pBtn.setAttribute("type", "button");
            pBtn.setAttribute("data-minutes", presetVal);
            pBtn.className = "case-budget-preset-btn";
            pBtn.addEventListener("click", evt -> setFieldValue(minInput, presetVal));
        }

        HTMLDetailsElement advPanel = (HTMLDetailsElement) DomGlobal.document.createElement("details");
        advPanel.className = "rel-advanced form-span-full";
        HTMLElement advSum = add(advPanel, "summary", Labels.t("cases.advanced", "고급 설정 (케이스 ID, 세션, 보안 구역, 이슈 참조, 비용 한도)"));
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

    static List<CaseStepItem> parseCaseSteps(JSONObject row) {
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

    final HTMLElement[] caseLanes = new HTMLElement[4];

    void renderOverview(JSONObject payload, List<JSONObject> rows, JSONObject squadMatrix) {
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

    void renderArchivedCasesPanel(List<JSONObject> archivedRows, int finalizedUnarchivedCount) {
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
                Labels.t("cases.archiveSearchPlaceholder", "케이스 ID, 목표, 상세 내용, 컴패니언, 이슈 참조로 검색..."),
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

        HTMLElement countEl = add(bar, "span", "");
        countEl.className = "archive-result-count";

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
                String wsId = str(row, "workspace_id");
                boolean aborted = bool(row, "aborted");
                StringBuilder prBlob = new StringBuilder();
                for (JSONValue prv : values(row, "pull_requests")) {
                    JSONObject pr = prv == null ? null : prv.isObject();
                    if (pr == null) continue;
                    prBlob.append(' ').append(str(pr, "number"))
                            .append(' ').append(str(pr, "title"))
                            .append(' ').append(str(pr, "branch"))
                            .append(' ').append(str(pr, "url"));
                }
                String blob = (id + " " + goal + " " + details + " " + seat + " " + state + " " + stateLabel(state)
                        + (aborted ? (" aborted " + Labels.t("cases.s068", "중단됨")) : "")
                        + " " + extRef + " " + wsId + prBlob.toString()).toLowerCase();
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
            countEl.textContent = Labels.t("cases.archiveResultCount", "표시 ")
                    + shown + " / " + archivedRows.size() + Labels.t("cases.s005", "건");
            if (shown == 0) {
                String emptyMsg = archivedRows.isEmpty()
                        ? Labels.t("cases.archiveNoneYet", "아카이브된 케이스가 없습니다.")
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

    void renderOverviewCard(JSONObject payload, JSONObject row) {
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
        JSONObject cardVerifyTarget = obj(row, "verification_target");
        String cardVerifyRel = cardVerifyTarget == null ? "" : str(cardVerifyTarget, "release_id").trim();
        String cardVerifyMs = cardVerifyTarget == null ? "" : str(cardVerifyTarget, "milestone_id").trim();
        if (!activeRuns.isEmpty() || cardQueued || !steerNotes.isEmpty() || !cardAssignedSeat.isEmpty() || !cardVerifyRel.isEmpty()) {
            HTMLElement pills = add(c, "div", "");
            pills.className = "case-steer-pills";
            if (!cardVerifyRel.isEmpty()) {
                HTMLElement vtPill = add(pills, "small", "");
                vtPill.className = "case-verify-target-pill";
                vtPill.setAttribute("data-tone", "active");
                Icons.inline(vtPill, Icons.SHIELD_CHECK);
                String vtLabel = Labels.t("cases.verifyTargetBadge", "릴리즈 검증") + " · " + cardVerifyRel + (cardVerifyMs.isEmpty() ? "" : (" / " + cardVerifyMs));
                add(vtPill, "span", vtLabel).className = "pill-text";
            }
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
        HTMLDetailsElement cardMeta = (HTMLDetailsElement) DomGlobal.document.createElement("details");
        cardMeta.className = "card-meta-details";
        add(cardMeta, "summary", Labels.t("cases.cardMetaDetails", "세부 지표 보기"));
        HTMLElement cardMetaBody = add(cardMeta, "div", "");
        cardMetaBody.className = "card-meta-details-body";
        populateCaseMetrics(cardMetaBody, row, false);
        if (cardMetaBody.childElementCount > 0) {
            c.appendChild(cardMeta);
        }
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

    static void renderCompactExternalLinks(HTMLElement parent, List<JSONValue> links) {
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

    static String compactExternalLinkLabel(String provider, String raw) {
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

    static void renderCardStageStepper(HTMLElement parent, List<CaseStepItem> steps, String state) {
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

    static String compactStepTitle(String raw) {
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

    HTMLElement detailCard, overview, issues, artifacts, runs, runsControls, plan, feedParent;
    String visibleDetailTab;

    HTMLElement section(HTMLElement parent, String name) {
        HTMLElement section = add(parent, "div", "");
        section.className = "case-detail-section";
        section.setAttribute("data-case-section", name);
        return section;
    }

    void renderDetail(JSONObject row, JSONObject payload) {
        String id = str(row, "case_id");
        String state = str(row, "state");
        String focusTarget = Host.consumeSteerFocusCase();
        boolean focusSteer = id.equals(focusTarget);
        if (focusSteer) {
            activeTabByCase.put(id, "runs");
            Host.syncURL("/cases/" + URL.encodePathSegment(id) + "?tab=runs", true);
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
            JSONObject detailVerifyTarget = obj(row, "verification_target");
            String detailVerifyRel = detailVerifyTarget == null ? "" : str(detailVerifyTarget, "release_id").trim();
            if (!detailVerifyRel.isEmpty()) {
                String detailVerifyMs = str(detailVerifyTarget, "milestone_id").trim();
                HTMLElement vBanner = add(c, "div", "");
                vBanner.className = "case-verify-banner";
                add(vBanner, "span", Labels.t("cases.verifyTargetBadge", "릴리즈 검증")).className = "badge active";
                add(vBanner, "code", detailVerifyRel + (detailVerifyMs.isEmpty() ? "" : (" / " + detailVerifyMs)));
                add(vBanner, "span", Labels.t("cases.verifyTargetReadOnly", "읽기 전용 자동 검증 케이스 (릴리즈 포함 불가)")).className = "case-verify-note";
                HTMLElement relLinkBtn = add(vBanner, "button", Labels.t("cases.verifyTargetOpenRelease", "릴리즈 보기"));
                relLinkBtn.setAttribute("type", "button");
                relLinkBtn.className = "ms-stage-chip is-link";
                relLinkBtn.addEventListener("click", evt -> Host.go("/releases"));
            }
            HTMLElement stage = add(c, "div", "");
            stage.className = "case-stage-summary";
            HTMLElement ctaBar = add(c, "div", "");
            ctaBar.id = "case-primary-cta-bar";
            ctaBar.className = "case-primary-cta-bar";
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
                        selectTab(id, key, false, true);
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
        HTMLElement ctaBarHost = (HTMLElement) detailCard.querySelector("#case-primary-cta-bar");
        if (ctaBarHost != null) {
            boolean isArchived = bool(row, "archived");
            panelAt(ctaBarHost, "primary-cta", () -> {
                HTMLElement labelWrap = add(root(), "div", "");
                labelWrap.className = "case-cta-copy";
                HTMLElement actionsWrap = add(root(), "div", "");
                actionsWrap.className = "case-cta-actions";
                if (!openDecisionIds.isEmpty()) {
                    add(labelWrap, "strong", Labels.t("cases.cta.decisionTitle", "확인이 필요한 결정이 대기 중입니다."));
                    actionWithIcon(actionsWrap, Labels.t("cases.cta.openInbox", "수신함에서 결정하기"),
                            () -> Host.go("/inbox"), true, Icons.INBOX, false);
                } else if ("cell_running".equals(state) || "downhill".equals(state)) {
                    add(labelWrap, "strong", Labels.t("cases.cta.runningTitle", "컴패니언이 현재 이 케이스를 수행 중입니다."));
                    actionWithIcon(actionsWrap, Labels.t("cases.cta.viewRuns", "실시간 실행 보기"),
                            () -> selectTab(id, "runs", false, true), true, Icons.BOLT, false);
                } else if ("verified".equals(state)) {
                    add(labelWrap, "strong", Labels.t("cases.cta.verifiedTitle", "검증이 완료되어 릴리즈에 포함할 수 있습니다."));
                    actionWithIcon(actionsWrap, Labels.t("cases.cta.openReleases", "릴리즈로 이동"),
                            () -> Host.go("/releases"), true, Icons.ROCKET_SOLID, false);
                    if (!isArchived && (Host.canManage() || Host.canOperate())) {
                        actionWithIcon(actionsWrap, Labels.t("cases.cta.archive", "아카이브"),
                                () -> Host.archiveCase(id, true), false, Icons.BOX_ARCHIVE, false);
                    }
                } else {
                    add(labelWrap, "strong", Labels.t("cases.cta.readyTitle", "다음 단계: 수행 탭에서 컴패니언 작업을 시작하거나 이어서 진행하세요."));
                    actionWithIcon(actionsWrap, Labels.t("cases.cta.startRun", "수행 탭 열기"),
                            () -> selectTab(id, "runs", false, true), true, Icons.BOLT, false);
                }
            }, id, state, openDecisionIds.size(), isArchived);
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
            panelAt(artifacts, "attach", () -> advancedOpsPanel.renderAttachDocBox(root(), id, openDecisionIds, payload),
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
            if (Host.canManage()) panelAt(plan, "execution", () -> advancedOpsPanel.renderAdvancedCaseOpsPanel(root(), id, row, payload),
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
            HTMLElement graph = stageGraph.renderDynamicCaseStageGraph(id, state, parseCaseSteps(row), values(row,"peer_work"), !finalized && Host.canOperate());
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
            if (!nodes.isEmpty()) advancedOpsPanel.renderPactDagAndKanban(id, str(row, "pact_id"), nodes);
        }, fields(row, "dag_nodes", "pact_id"));
        String preferredTab = Host.consumePreferredCaseTab(id);
        if (preferredTab != null && !preferredTab.isEmpty()) {
            String normalizedPreferred = normalizeCaseTab(preferredTab);
            activeTabByCase.put(id, normalizedPreferred);
            Host.syncURL("/cases/" + URL.encodePathSegment(id) + "?tab=" + normalizedPreferred, true);
        } else if (!focusSteer) {
            String urlTab = readCaseTabQueryParam();
            activeTabByCase.put(id, urlTab.isEmpty() ? "overview" : urlTab);
        }
        selectTab(id, activeTabByCase.getOrDefault(id, "overview"), true, false);
    }

    private static String normalizeCaseTab(String raw) {
        if (raw == null) return "overview";
        String key = raw.trim().toLowerCase();
        if ("runs".equals(key)) return "runs";
        if ("resources".equals(key) || "plan".equals(key) || "advanced".equals(key)) return "resources";
        return "overview";
    }

    private static String readCaseTabQueryParam() {
        String search = DomGlobal.window.location.search;
        if (search == null || search.length() <= 1) return "";
        String raw = search.startsWith("?") ? search.substring(1) : search;
        for (String pair : raw.split("&")) {
            int eq = pair.indexOf('=');
            if (eq <= 0) continue;
            if ("tab".equals(pair.substring(0, eq))) {
                String val;
                try {
                    val = URL.decodeQueryString(pair.substring(eq + 1)).trim();
                } catch (Exception e) {
                    val = pair.substring(eq + 1).trim();
                }
                return val.isEmpty() ? "" : normalizeCaseTab(val);
            }
        }
        return "";
    }

    void updateDetailTabLabel(String key, String baseLabel, int count) {
        if (detailCard == null) return;
        elemental2.dom.Element btn = detailCard.querySelector("[data-case-tab=\"" + key + "\"]");
        if (btn == null) return;
        String text = count > 0 ? (baseLabel + " (" + count + ")") : baseLabel;
        if (!text.equals(btn.textContent)) btn.textContent = text;
    }

    HTMLElement detailFooter;

    JSONArray targets(List<JSONValue> items) {
        JSONArray result = new JSONArray();
        for (JSONValue value : items) {
            if (value.isObject() != null) result.set(result.size(), fields(value.isObject(), "seat_id", "session_id", "delegate", "task_id"));
        }
        return result;
    }

    void selectTab(String id, String selected, boolean syncTabBar) {
        selectTab(id, selected, syncTabBar, false);
    }

    void selectTab(String id, String selected, boolean syncTabBar, boolean syncUrl) {
        selected = normalizeCaseTab(selected);
        activeTabByCase.put(id, selected);
        if (syncUrl) {
            Host.syncURL("/cases/" + URL.encodePathSegment(id) + "?tab=" + selected, false);
        }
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

    void renderOverviewMetrics(JSONObject payload, JSONObject row) {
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
            lbl.appendChild(DomGlobal.document.createTextNode(Labels.t("cases.s189", "컴패니언")));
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
            seatChip.addEventListener("click", evt -> Host.go("/companions/" + URL.encodePathSegment(targetSeatId)));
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
            if (dec != null) fieldMarkdown(root(), Labels.t("cases.s021", "결정 요청"), str(dec, "headline"));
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

    void renderDetailActions(String id, JSONObject row) {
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

    static void setElementVisible(HTMLElement el, boolean visible) {
        if (el == null) return;
        boolean hidden = el.hasAttribute("hidden");
        if (visible == !hidden) return;
        if (visible) el.removeAttribute("hidden");
        else el.setAttribute("hidden", "");
    }

    boolean renderCaseLinkedIssues(HTMLElement container, String caseId, JSONObject payload) {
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

    void renderMidFlightSteeringCockpit(HTMLElement cardEl, String caseId, String state, JSONObject row, JSONObject payload, boolean focusSteer) {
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
                HTMLElement qEl = add(meta, "div", "");
                qEl.className = "inquiry-q";
                renderMarkdown(qEl, targetPrefix + (dir.isEmpty() ? Labels.t("cases.s153", "실행 중단") : dir));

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
        seatSelect.setAttribute("label", Labels.t("cases.s136", "개입 대상 컴패니언"));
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
        HTMLElement pinCb = add(pinRow, "md-checkbox", "");
        pinCb.id = "steer-pin-dossier";
        pinCb.className = "issue-triage-cb";
        add(pinRow, "span", Labels.t("cases.s141", "이 지시를 선택 컴패니언의 영구 교정 규칙으로도 고정"));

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
            req.put("pin_to_dossier", JSONBoolean.getInstance(isChecked(pinCb) && !sid.isEmpty() && !msg.isEmpty()));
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

    void renderCaseCardOutputSnippet(HTMLElement cardEl, List<JSONValue> activeRuns, List<JSONValue> recentOutputs) {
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
                String lastMode = str(last, "mode");
                boolean lastAutoPR = "auto_pr".equals(lastMode) || ("nerv".equals(str(last, "delegate")) && str(last, "run_id").contains("-pr-"));
                actor = lastAutoPR ? Labels.t("cases.autoPrActor", "NERV 자동 PR") : (str(last, "seat_id") + " / " + str(last, "delegate"));
                reqLine = lastAutoPR ? "" : str(last, "request_summary");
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

    void renderRequestBlock(HTMLElement itemEl, String reqSummary, String reqPrompt) {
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
            HTMLElement reqFullBox = add(reqExp, "div", "");
            reqFullBox.className = "agent-output-full";
            renderMarkdown(reqFullBox, cleanPrompt);
            reqBox.appendChild(reqExp);
        }
    }

    void renderCurrentTaskBlock(HTMLElement itemEl, String taskId, String mode) {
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

    void renderAgentOutputFeed(HTMLElement parent, List<JSONValue> activeRuns, List<JSONValue> recentOutputs) {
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
                    fields(ar, "seat_id", "delegate", "task_id", "session_id", "mode", "waiting_for_peers", "compacting", "compaction_note"), arSessTitle, reqSum, reqFull);
            updateLiveOutput(item, rawOut);
        }

        int shown = 0;
        for (int i = recentOutputs.size() - 1; i >= 0 && shown < 10; i--) {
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

    HTMLElement outputList;

    void renderLiveOutput(JSONObject ar, String reqSum, String reqFull) {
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
        if (bool(ar, "compacting")) {
            HTMLElement badge = add(meta, "small", "↯ " + Labels.t("cases.compacting", "컨텍스트 압축 중"));
            badge.setAttribute("data-tone", "warn");
            String note = str(ar, "compaction_note");
            if (!note.isEmpty()) badge.title = note;
        } else {
            add(meta, "small", bool(ar, "waiting_for_peers") ? Labels.t("cases.peerWait", "동료 응답 대기") : Labels.t("cases.s159", "실시간 출력 중")).setAttribute("data-tone", "active");
        }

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

    void updateLiveOutput(HTMLElement item, String text) {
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

    void renderOutputHistory(JSONObject ro, String text, String reqSum, String reqFull) {
        HTMLElement item = add(root(), "div", "");
        item.className = "agent-output-item";
        String status = str(ro, "status");
        String mode = str(ro, "mode");
        boolean isAutoPR = "auto_pr".equals(mode) || ("nerv".equals(str(ro, "delegate")) && str(ro, "run_id").contains("-pr-"));
        boolean isAssessment = "assessment".equals(mode);
        item.setAttribute("data-output-status", status);
        item.setAttribute("data-output-kind", isAutoPR ? "auto_pr" : (isAssessment ? "assessment" : "agent"));

        HTMLElement meta = add(item, "div", "");
        meta.className = "agent-output-meta";
        String who;
        if (isAutoPR) {
            who = Labels.t("cases.autoPrActor", "NERV 자동 PR");
        } else if (isAssessment) {
            who = Labels.t("cases.assessmentActor", "판정 심사 (Judge)");
        } else {
            who = str(ro, "seat_id") + " / " + str(ro, "delegate");
            if (!str(ro, "task_id").isEmpty()) who += " [" + str(ro, "task_id") + "]";
        }
        add(meta, "strong", who);
        String roSess = str(ro, "session_id");
        if (!isAutoPR && !roSess.isEmpty()) {
            appendSessionBadge(meta, str(ro, "seat_id"), roSess, "");
        }

        String badgeText;
        String badgeTone;
        if (isAutoPR) {
            badgeText = Labels.t("cases.autoPrBadge", "PR 자동 생성");
            badgeTone = "done";
        } else if (isAssessment) {
            badgeText = "incomplete".equals(status)
                    ? Labels.t("cases.reviewIncomplete", "보완 필요")
                    : Labels.t("cases.assessmentBadge", "완료 검토");
            badgeTone = "incomplete".equals(status) ? "warn" : "neutral";
        } else {
            badgeText = "interrupted".equals(status) ? Labels.t("cases.s161", "실행 중단됨")
                    : ("failed".equals(status) ? Labels.t("cases.s162", "실행 실패") : Labels.t("cases.s160", "실행 완료"));
            badgeTone = "interrupted".equals(status) ? "warn" : ("failed".equals(status) ? "error" : "done");
            if ("incomplete".equals(status)) { badgeText = Labels.t("cases.reviewIncomplete", "보완 필요"); badgeTone = "warn"; }
        }
        add(meta, "small", badgeText).setAttribute("data-tone", badgeTone);

        if (!isAutoPR && !isAssessment) {
            renderRequestBlock(item, reqSum, reqFull);
            renderCurrentTaskBlock(item, str(ro, "task_id"), mode);
        }
        String clean = text == null ? "" : text.trim();
        if (!clean.isEmpty()) {
            if (!isAutoPR && !isAssessment) {
                add(item, "span", Labels.t("cases.s165", "최근 출력") + ":").className = "agent-io-kicker agent-response-label";
            }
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

    static void bindOutputExpandToggle(HTMLElement item, HTMLDetailsElement exp) {
        if (item == null || exp == null) return;
        exp.addEventListener("toggle", evt -> syncOutputExpandState(item, exp));
        syncOutputExpandState(item, exp);
    }

    static void syncOutputExpandState(HTMLElement item, HTMLDetailsElement exp) {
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

    static void renderMarkdownIfChanged(HTMLElement container, String markdown) {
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

    static boolean isExpandedOutputNeeded(String fullText, String tailText) {
        if (fullText == null || fullText.isEmpty()) return false;
        String normFull = fullText.replace("\r\n", "\n").replace('\r', '\n').trim();
        String normTail = tailText == null ? "" : tailText.replace("\r\n", "\n").replace('\r', '\n').trim();
        if (normFull.isEmpty()) return false;
        return !normFull.equals(normTail) || normFull.length() > 320;
    }

    static String markdownTail(String text, int maxLines) {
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

    static boolean isMarkdownTableSeparator(String sep) {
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

    void renderReadOnlyOutputHistory(HTMLElement cardEl, List<JSONValue> recentOutputs) {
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

    static int lineCount(String text) {
        if (text == null || text.isEmpty()) return 0;
        int n = 1;
        for (int i = 0; i < text.length(); i++) {
            if (text.charAt(i) == '\n') n++;
        }
        return n;
    }

    static String lastLines(String text, int maxLines) {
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

    static List<JSONObject> compatibleSeatsForCase(JSONObject payload, String caseZone) {
        List<JSONObject> compatibleSeats = new ArrayList<>();
        for (JSONValue sv : values(payload, "seats")) {
            JSONObject so = sv.isObject();
            if (so == null) continue;
            if (caseZone.equals(str(so, "zone"))) compatibleSeats.add(so);
        }
        return compatibleSeats;
    }

    static String[] resolveDefaultSeatAndDelegate(List<JSONObject> compatibleSeats, String assignedSeat) {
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

    String sessionForSeat(JSONObject row, JSONObject payload, String seat) {
        String bound = str(row, "assigned_session");
        if (seat.equals(str(row, "assigned_seat")) && !bound.isEmpty()) return bound;
        return SessionSuggestBox.resolvePreferredSession(payload, seat, SessionSuggestBox.parseSeatItems(payload, seat, null));
    }

    void renderAutonomousSolvePanel(HTMLElement cardEl, String caseId, JSONObject row, JSONObject payload) {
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
            solveSeatField.setAttribute("label", Labels.t("cases.s189", "배속 컴패니언"));
            Icons.slot(solveSeatField, "leading-icon", Icons.USERS);
            for (int i = 0; i < compatibleSeats.size(); i++) {
                JSONObject st = compatibleSeats.get(i);
                String sid = str(st, "seat_id");
                String del = str(st, "delegate").trim();
                appendSelectOption(solveSeatField, sid, del.isEmpty() || del.equalsIgnoreCase(sid) ? sid : (sid + " (" + del + ")"), sid.equals(defaultSeat));
            }
            solveGrid.appendChild(solveSeatField);
        } else {
            solveSeatField = textField(solveGrid, Labels.t("cases.s189", "배속 컴패니언"), defaultSeat, Icons.USERS);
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
            solveBtn.setAttribute("title", Labels.t("cases.solveBtn", "컴패니언에게 끝까지 수행 맡기기"));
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
            solveBtn.setAttribute("title", Labels.t("cases.solveBtn", "컴패니언에게 끝까지 수행 맡기기"));
            appendProtectedPathControl.accept(solveRight);
        }
    }

    static String resolveDefaultBranchForSeat(JSONObject payload, String seatId) {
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

    static HTMLElement textField(HTMLElement parent, String label, String placeholder, Icons.Icon icon) {
        HTMLElement tf = (HTMLElement) DomGlobal.document.createElement("md-outlined-text-field");
        tf.setAttribute("label", label);
        tf.setAttribute("aria-label", label);
        tf.setAttribute("placeholder", placeholder);
        if (icon != null) Icons.slot(tf, "leading-icon", icon);
        parent.appendChild(tf);
        return tf;
    }

    static HTMLElement textareaField(HTMLElement parent, String label, String placeholder, int rows) {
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

    static final class SessionPicker {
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

    SessionPicker buildSessionPicker(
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

    List<String> collectSessionsForCaseAndSeat(JSONObject row, JSONObject payload, String seatId, String extraDefault) {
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
        appendSelectOption(select, val, headline, selected, fullTitle, null);
    }

    static void appendSelectOption(HTMLElement select, String val, String headline, boolean selected, String fullTitle, String displayText) {
        HTMLElement opt = (HTMLElement) DomGlobal.document.createElement("md-select-option");
        opt.setAttribute("value", val);
        if (selected) opt.setAttribute("selected", "");
        if (fullTitle != null && !fullTitle.isEmpty()) {
            opt.setAttribute("title", fullTitle);
        }
        if (displayText != null && !displayText.isEmpty()) {
            opt.setAttribute("display-text", displayText);
        }
        add(opt, "div", headline).setAttribute("slot", "headline");
        select.appendChild(opt);
    }

    static String truncateOptionLabel(String text, int maxCols) {
        if (text == null) return "";
        String trimmed = text.trim();
        if (maxCols <= 2 || trimmed.isEmpty()) return trimmed;
        int cols = 0;
        StringBuilder sb = new StringBuilder();
        for (int i = 0; i < trimmed.length(); i++) {
            char ch = trimmed.charAt(i);
            int w = ch > 0x7f ? 2 : 1;
            if (cols + w > maxCols - 1) {
                return sb.toString().trim() + "…";
            }
            sb.append(ch);
            cols += w;
        }
        return trimmed;
    }

    void populateCaseMetrics(HTMLElement c, JSONObject row, boolean showFullLimits) {
        fieldWithIcon(c, Labels.t("cases.s023", "검증 관문"), str(row, "gates_passed") + " / " + str(row, "gates_total"), Icons.SHIELD_CHECK);
        JSONObject budget = obj(row, "appetite");
        String caseState = str(row, "state");
        boolean isFinal = "verified".equals(caseState) || "closed".equals(caseState) || bool(row, "aborted");
        if (budget != null) {
            double spentMin = num(budget, "spent_minutes");
            double maxMin = num(budget, "max_minutes");
            fieldWithIcon(c, Labels.t("cases.s024", "시간 한도"), str(budget, "spent_minutes") + " / " + str(budget, "max_minutes") + Labels.t("cases.s025", "분"), Icons.CLOCK);
            if (spentMin > 0) {
                progress(c, spentMin, maxMin);
            }
            if (showFullLimits && !isFinal && Host.canOperate()) {
                String cid = str(row, "case_id");
                if (!cid.isEmpty()) {
                    HTMLElement extBar = add(c, "div", "");
                    extBar.className = "case-budget-extend-bar";
                    add(extBar, "span", Labels.t("cases.budgetExtendLabel", "시간 연장")).className = "case-budget-extend-label";
                    int[] addOpts = new int[]{30, 60, 180, 360};
                    String[] addLabels = new String[]{
                            Labels.t("cases.budgetExtend30m", "+30분"),
                            Labels.t("cases.budgetExtend1h", "+1시간"),
                            Labels.t("cases.budgetExtend3h", "+3시간"),
                            Labels.t("cases.budgetExtend6h", "+6시간")
                    };
                    for (int i = 0; i < addOpts.length; i++) {
                        final int addMin = addOpts[i];
                        HTMLElement btn = add(extBar, "button", addLabels[i]);
                        btn.setAttribute("type", "button");
                        btn.setAttribute("data-extend-minutes", String.valueOf(addMin));
                        btn.className = "case-budget-preset-btn";
                        btn.addEventListener("click", evt -> Host.extendCaseBudget(cid, addMin));
                    }
                }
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
        if (eta != null && !isFinal) {
            String p50 = str(eta, "p50_minutes"), p85 = str(eta, "p85_minutes");
            if (!p50.isEmpty() && !p85.isEmpty()) {
                fieldWithIcon(c, Labels.t("cases.s026", "예측 ETA"), "P50 " + p50 + Labels.t("cases.s027", "분 ~ P85 ") + p85 + Labels.t("cases.s025", "분"), Icons.BOLT);
            }
        }
    }

    void caseLink(HTMLElement parent,String label,String id) {
        actionWithIcon(parent,label,() -> Host.go("/cases/" + URL.encodePathSegment(id)),false,Icons.ARROW_RIGHT,true);
    }

    static int operationalLane(String state, boolean hasActiveRun, boolean hasOutputs) {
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

    static int operationalLaneForRow(JSONObject row) {
        String state = str(row, "state");
        boolean hasActiveRun = !values(row, "active_runs").isEmpty();
        if (!"verified".equals(state) && !"closed".equals(state) && bool(row, "queued") && !hasActiveRun) {
            return 0;
        }
        return operationalLane(state, hasActiveRun, !values(row, "recent_outputs").isEmpty());
    }

    static String stateLabel(String state) {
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

    static String stateTone(String state) {
        if ("at_risk".equals(state) || "blocked_on_decision".equals(state)) return "error";
        if ("pact_drafted".equals(state) || "crest_review".equals(state)) return "warn";
        if ("verified".equals(state) || "closed".equals(state)) return "done";
        if ("triage".equals(state)) return "neutral";
        return "active";
    }

    static String dagStatusLabel(String status, boolean isDecision) {
        if ("passed".equals(status)) return isDecision ? Labels.t("cases.s063", "승인됨") : Labels.t("cases.s018", "통과");
        if ("failed".equals(status)) return isDecision ? Labels.t("cases.s064", "거절됨") : Labels.t("cases.s019", "실패");
        if ("running".equals(status)) return Labels.t("cases.s065", "실행 중");
        if ("blocked".equals(status)) return isDecision ? Labels.t("cases.s066", "승인 대기") : Labels.t("cases.s067", "잠금 대기");
        if ("cancelled".equals(status)) return Labels.t("cases.s068", "중단됨");
        return Labels.t("cases.s016", "대기");
    }

    static String dagStatusTone(String status) {
        if ("passed".equals(status)) return "done";
        if ("failed".equals(status)) return "error";
        if ("running".equals(status)) return "active";
        if ("blocked".equals(status)) return "warn";
        return "neutral";
    }
}
