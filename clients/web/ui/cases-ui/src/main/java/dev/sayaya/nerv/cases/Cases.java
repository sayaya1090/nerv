package dev.sayaya.nerv.cases;

import dev.sayaya.nerv.components.EntityLinks;
import dev.sayaya.nerv.components.Icons;
import dev.sayaya.nerv.components.Labels;
import dev.sayaya.nerv.components.Live;
import dev.sayaya.nerv.components.RxBindings;
import dev.sayaya.nerv.components.SessionSuggestBox;
import dev.sayaya.nerv.components.SubscriptionBag;
import dev.sayaya.rx.Observable;
import jsinterop.base.JsPropertyMap;

import com.google.gwt.core.client.EntryPoint;
import com.google.gwt.http.client.URL;
import com.google.gwt.json.client.JSONArray;
import com.google.gwt.json.client.JSONBoolean;
import com.google.gwt.json.client.JSONObject;
import com.google.gwt.json.client.JSONParser;
import com.google.gwt.json.client.JSONString;
import com.google.gwt.json.client.JSONValue;
import dev.sayaya.nerv.bridge.CaseState;
import dev.sayaya.nerv.bridge.Host;
import dev.sayaya.nerv.components.FlowGraph;
import dev.sayaya.nerv.components.View.CaseStepItem;
import elemental2.dom.DomGlobal;
import elemental2.dom.Element;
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

public class Cases implements EntryPoint {
    final CasesGateway gateway;
    static CasesGateway currentGateway = new HostCasesGateway();

    public Cases() {
        this(new HostCasesGateway());
    }

    Cases(CasesGateway gateway) {
        this.gateway = gateway != null ? gateway : new HostCasesGateway();
        currentGateway = this.gateway;
    }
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
    final CaseCreateForm createForm = new CaseCreateForm(this);
    static String suggestNextCaseId(JSONObject payload) { return CaseCreateForm.suggestNextCaseId(payload); }
    final CaseDetailPanel detailPanel = new CaseDetailPanel(this);
    final IssueTriagePanel issueTriagePanel = new IssueTriagePanel(this);
    final CaseAdvancedOpsPanel advancedOpsPanel = new CaseAdvancedOpsPanel(this);
    final CaseStageGraph stageGraph = new CaseStageGraph(this);

    public void onModuleLoad() { Cases.currentGateway.register("cases", this::render); }

    void render(String source, String detail) {
        Observable<JsPropertyMap<Object>> casesSlice$ = Live.casesSlice();
        if (casesSlice$ != null) {
            SubscriptionBag.forCurrentPage().add(casesSlice$.skip(1).subscribe(slice -> {
                String cid = Live.text(slice, "key");
                if (!cid.isEmpty()) Live.mark("data-case-id", cid, "updated");
            }));
        }
        JSONObject payload = parse(source);
        payloadForSessionTitles = payload;
        List<JSONObject> rows = new ArrayList<>();
        for (JSONValue value : values(payload, "cases")) {
            JSONObject row = value.isObject();
            if (row == null) continue;
            if (!detail.isEmpty() && !detail.equals(str(row, "case_id"))) continue;
            rows.add(row);
        }

        boolean canCreateCase = detail.isEmpty() && (Cases.currentGateway.canManage() || bool(payload, "can_create_workspace_case"));
        mountNewCaseHeadingCta(canCreateCase);

        if (rows.isEmpty()) {
            if (canCreateCase) {
                panel("create", () -> createForm.renderCreateCasePanel(payload, true), suggestNextCaseId(payload), stableFields(payload, "deployment_tier", "seats", "workspace_seats", "workspace_projects", "active_releases", "zone", "can_create_workspace_case"));
            }
            if (detail.isEmpty() && (Cases.currentGateway.canManage() || bool(payload, "can_sync_workspace_issues") || !values(payload, "issues").isEmpty())) {
                JSONArray targets = new JSONArray();
                panel("triage", () -> issueTriagePanel.renderIssueTriagePanel(payload, rows), targets, stableFields(payload, "issues", "seats", "deployment_tier", "connectors", "can_sync_workspace_issues", "can_create_workspace_case", "issues_syncing", "issues_syncing_connectors"));
            }
            panel("empty", () -> empty(detail.isEmpty() ? Labels.t("cases.s001", "등록된 케이스가 없습니다.") : Labels.t("cases.s002", "이 구역에서 해당 항목을 찾을 수 없습니다."), Icons.FOLDER_OPEN));
            return;
        }

        if (detail.isEmpty()) {
            renderOverview(payload, rows);
            if (canCreateCase) {
                panel("create", () -> createForm.renderCreateCasePanel(payload, false), suggestNextCaseId(payload), stableFields(payload, "deployment_tier", "seats", "workspace_seats", "workspace_projects", "active_releases", "zone", "can_create_workspace_case"));
            }
            if (Cases.currentGateway.canManage() || bool(payload, "can_sync_workspace_issues") || !values(payload, "issues").isEmpty()) {
                JSONArray targets = new JSONArray();
                for (JSONObject row : rows) {
                    if (!bool(row, "aborted")) targets.set(targets.size(), fields(row, "case_id", "zone", "goal"));
                }
                panel("triage", () -> issueTriagePanel.renderIssueTriagePanel(payload, rows), targets, stableFields(payload, "issues", "seats", "deployment_tier", "connectors", "can_sync_workspace_issues", "can_create_workspace_case", "issues_syncing", "issues_syncing_connectors"));
            }
        } else {
            detailPanel.renderDetail(rows.get(0), payload);
        }
    }

    private void mountNewCaseHeadingCta(boolean enabled) {
        Element actions = DomGlobal.document.querySelector(".page-heading-actions");
        if (actions == null) return;
        Element existing = DomGlobal.document.getElementById("cases-new-cta-btn");
        if (!enabled) {
            if (existing != null && existing.parentNode != null) existing.parentNode.removeChild(existing);
            return;
        }
        if (existing != null) return;
        HTMLElement btn = (HTMLElement) DomGlobal.document.createElement("md-filled-button");
        btn.id = "cases-new-cta-btn";
        btn.className = "page-heading-primary-cta";
        btn.setAttribute("type", "button");
        btn.textContent = Labels.t("cases.s070", "새 케이스 만들기");
        Icons.slot(btn, "icon", Icons.PLUS);
        btn.addEventListener("click", evt -> {
            Element panelEl = DomGlobal.document.querySelector("details.new-case-panel");
            if (panelEl != null) {
                HTMLDetailsElement det = Js.uncheckedCast(panelEl);
                det.open = !det.open;
                createOpen = det.open;
                if (det.open) {
                    det.scrollIntoView();
                    Element goalEl = DomGlobal.document.getElementById("new-case-goal");
                    if (goalEl != null) Js.<HTMLElement>uncheckedCast(goalEl).focus();
                }
            }
        });
        actions.insertBefore(btn, actions.firstChild);
        Cases.currentGateway.onPageCleanup(() -> {
            Element cur = DomGlobal.document.getElementById("cases-new-cta-btn");
            if (cur != null && cur.parentNode != null) cur.parentNode.removeChild(cur);
        });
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

    void renderOverview(JSONObject payload, List<JSONObject> rows) {
        List<JSONObject> activeRows = new ArrayList<>();
        List<JSONObject> archivedRows = new ArrayList<>();
        int finalizedUnarchived = 0;
        for (JSONObject row : rows) {
            if (bool(row, "archived")) {
                archivedRows.add(row);
            } else {
                activeRows.add(row);
                String st = str(row, "state");
                if (CaseState.fromWire(st).isTerminal() || bool(row, "aborted")) {
                    finalizedUnarchived++;
                }
            }
        }
        final int finalizedCount = finalizedUnarchived;

        List<JSONValue> activeReleases = values(payload, "active_releases");
        if (!activeReleases.isEmpty()) {
            panel("cases-release-workbench", () -> {
                HTMLElement bar = add(root(), "nav", "");
                bar.id = "cases-release-workbench-bar";
                bar.className = "cases-release-workbench-bar";
                bar.setAttribute("aria-label", Labels.t("cases.vs.barAria", "활성 릴리즈 딜리버리 워크벤치"));
                HTMLElement lbl = add(bar, "span", Labels.t("cases.vs.barLabel", "릴리즈 워크벤치"));
                lbl.className = "cases-vs-label";
                for (JSONValue rv : activeReleases) {
                    JSONObject ro = rv == null ? null : rv.isObject();
                    if (ro == null) continue;
                    String rid = str(ro, "release_id").trim();
                    String ver = str(ro, "version").trim();
                    String br = str(ro, "release_branch").trim();
                    if (rid.isEmpty()) continue;
                    String text = (ver.isEmpty() ? rid : ver) + (br.isEmpty() ? "" : (" · " + br));
                    HTMLElement chip = add(bar, "button", "");
                    chip.setAttribute("type", "button");
                    chip.className = "vs-release-chip";
                    chip.setAttribute("data-cases-release-link", rid);
                    Icons.inline(chip, Icons.ROCKET_SOLID);
                    chip.appendChild(DomGlobal.document.createTextNode(" " + text));
                    final String relDest = "/releases/" + URL.encodePathSegment(rid);
                    chip.addEventListener("click", evt -> Cases.currentGateway.go(relDest));
                }
            }, payload.get("active_releases"));
        }

        if (!activeRows.isEmpty()) {
            int[] counts = new int[4];
            for (JSONObject row : activeRows) counts[operationalLaneForRow(row)]++;
            String subtitle = Labels.t("cases.s004", "총 ") + activeRows.size() + Labels.t("cases.s005", "건");
            HTMLElement board = panel("board", panelRoot -> {
                HTMLElement lanes = kanbanBoard(
                        panelRoot,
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
                JSONObject cardInputs = stableFields(row, "case_id", "goal", "state", "assigned_seat", "assigned_session", "steps", "external_links",
                        "aborted", "can_archive", "archived", "queued", "queue_position", "gates_passed", "gates_total", "appetite", "forecast");
                HTMLElement card = panelAt(targetLane, "card/" + id, () -> renderOverviewCard(payload, row),
                        cardInputs, seatDisplayName(payload, str(row, "assigned_seat")), resolvedCardSess, !activeRuns.isEmpty(), values(row, "steering_notes").size());
                HTMLElement preview = (HTMLElement) card.querySelector(".case-output-slot");
                panelAt(preview, "preview/" + id, panelRoot -> detailPanel.renderCaseCardOutputSnippet(panelRoot, activeRuns, recentOutputs),
                        stripVolatileTimestamps(row.get("active_runs")), stripVolatileTimestamps(row.get("recent_outputs")));
            }
        } else {
            panel("empty-active", () -> empty(Labels.t("cases.archiveEmpty", "현재 활성 칸반 보드의 케이스가 모두 아카이브되었습니다."), Icons.FOLDER_OPEN));
        }

        if (!archivedRows.isEmpty() || (Cases.currentGateway.canOperate() && finalizedCount > 0)) {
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

        if (Cases.currentGateway.canOperate() && finalizedUnarchivedCount > 0) {
            HTMLElement bulkBtn = actionWithIcon(bar,
                    Labels.t("cases.archiveBulk", "완료 및 종결 일괄 아카이브") + " (" + finalizedUnarchivedCount + ")",
                    Host::archiveCompletedCases, false, Icons.BOX_ARCHIVE, false);
            bulkBtn.id = "archive-completed-cases-btn";
        }

        HTMLElement countEl = add(bar, "span", "");
        countEl.className = "archive-result-count";

        HTMLElement list = add(panel, "div", "");
        list.className = "archived-case-list";

        List<JSONObject> sortedRows = new ArrayList<>(archivedRows);
        sortedRows.sort((a, b) -> {
            double tb = parseIsoMillis(str(b, "archived_at"));
            double ta = parseIsoMillis(str(a, "archived_at"));
            int cmp = Double.compare(tb, ta);
            if (cmp != 0) return cmp;
            return str(b, "case_id").compareToIgnoreCase(str(a, "case_id"));
        });

        final int pageSize = 50;
        final int[] page = {0};
        HTMLElement pager = add(panel, "nav", "");
        pager.className = "work-links";
        HTMLElement previous = add(pager, "md-text-button", Labels.t("cases.issuePagePrev", "이전"));
        HTMLElement position = add(pager, "span", "");
        position.setAttribute("aria-live", "polite");
        HTMLElement next = add(pager, "md-text-button", Labels.t("cases.issuePageNext", "다음"));
        Runnable redrawList = () -> {
            while (list.firstChild != null) list.removeChild(list.firstChild);
            String q = archiveQuery == null ? "" : archiveQuery.trim().toLowerCase();
            String[] tokens = q.isEmpty() ? new String[0] : q.split("\\s+");
            int shown = 0;
            for (JSONObject row : sortedRows) {
                String id = str(row, "case_id");
                String goal = str(row, "goal");
                String details = str(row, "details");
                String seat = str(row, "assigned_seat");
                String state = str(row, "state");
                String extRef = str(row, "external_ref");
                String wsId = str(row, "workspace_id");
                String archivedAt = str(row, "archived_at").trim();
                String archivedDate = formatArchivedTimestamp(archivedAt);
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
                String blob = (id + " " + goal + " " + details + " " + seat + " " + seatDisplayName(payloadForSessionTitles, seat) + " " + state + " " + stateLabel(state)
                        + (aborted ? (" aborted " + Labels.t("cases.s068", "중단됨")) : "")
                        + " " + extRef + " " + wsId + " " + archivedDate + " " + archivedAt + prBlob.toString()).toLowerCase();
                boolean match = true;
                for (String tok : tokens) {
                    if (!tok.isEmpty() && !blob.contains(tok)) {
                        match = false;
                        break;
                    }
                }
                if (!match) continue;
                int index = shown++;
                if (index < page[0] * pageSize || index >= (page[0] + 1) * pageSize) continue;

                HTMLElement item = add(list, "div", "");
                item.className = "archived-case-item";
                item.setAttribute("data-archived-case", id);

                HTMLElement main = add(item, "div", "");
                main.className = "archived-case-main";
                HTMLElement head = add(main, "div", "");
                head.className = "archived-case-head";
                if (!EntityLinks.routeFor(id).isEmpty()) {
                    EntityLinks.link(head, id, id, "archived-entity-link", null);
                } else {
                    add(head, "code", id);
                }
                String badgeLbl = bool(row, "aborted") ? Labels.t("cases.s068", "중단됨") : stateLabel(state);
                add(head, "small", badgeLbl).setAttribute("data-tone", bool(row, "aborted") ? "warn" : stateTone(state));
                if (!seat.isEmpty()) {
                    add(head, "small", seatDisplayName(payloadForSessionTitles, seat)).setAttribute("data-tone", "neutral");
                }
                if (!archivedDate.isEmpty()) {
                    HTMLElement timeEl = add(head, "time", "");
                    timeEl.className = "archived-at-badge";
                    timeEl.setAttribute("datetime", archivedAt);
                    timeEl.setAttribute("title", archivedAt);
                    Icons.inline(timeEl, Icons.CLOCK);
                    add(timeEl, "span", Labels.t("cases.archivedAtPrefix", "아카이브 ") + archivedDate);
                }
                add(main, "strong", goal).className = "issue-triage-title";
                externalLinks(main, values(row, "external_links"));

                HTMLElement acts = add(item, "div", "");
                acts.className = "archived-case-actions";
                if (Cases.currentGateway.canOperate()) {
                    HTMLElement unarchBtn = actionWithIcon(acts, Labels.t("cases.unarchive", "아카이브 해제"),
                            () -> Cases.currentGateway.archiveCase(id, false), false, Icons.ROTATE_LEFT, false);
                    unarchBtn.classList.add("unarchive-case-btn");
                }
                actionWithIcon(acts, Labels.t("cases.s010", "상세 보기"),
                        () -> Cases.currentGateway.go("/cases/" + URL.encodePathSegment(id)), false, Icons.ARROW_RIGHT, true);
            }
            int pages = (shown + pageSize - 1) / pageSize;
            if (pages <= 1) pager.setAttribute("hidden", "");
            else pager.removeAttribute("hidden");
            position.textContent = (page[0] + 1) + " / " + pages;
            if (page[0] == 0) previous.setAttribute("disabled", "");
            else previous.removeAttribute("disabled");
            if (page[0] + 1 >= pages) next.setAttribute("disabled", "");
            else next.removeAttribute("disabled");
            countEl.textContent = Labels.t("cases.archiveResultCount", "표시 ")
                    + shown + " / " + archivedRows.size() + Labels.t("cases.s005", "건");
            if (shown == 0) {
                String emptyMsg = archivedRows.isEmpty()
                        ? Labels.t("cases.archiveNoneYet", "아카이브된 케이스가 없습니다.")
                        : Labels.t("cases.archiveNoMatch", "검색어와 일치하는 아카이브된 케이스가 없습니다.");
                add(list, "p", emptyMsg).className = "agent-output-empty";
            }
        };

        previous.addEventListener("click", evt -> {
            if (previous.hasAttribute("disabled")) return;
            page[0]--;
            redrawList.run();
        });
        next.addEventListener("click", evt -> {
            if (next.hasAttribute("disabled")) return;
            page[0]++;
            redrawList.run();
        });
        SubscriptionBag archiveBag = SubscriptionBag.forCurrentPage();
        archiveBag.add(RxBindings.searchInput(searchField, 140).subscribe(q -> {
            page[0] = 0;
            archiveQuery = q;
            redrawList.run();
        }));
        redrawList.run();
        root().appendChild(panel);
    }

    void renderOverviewCard(JSONObject payload, JSONObject row) {
        String id = str(row, "case_id");
        String state = str(row, "state");
        List<JSONValue> activeRuns = values(row, "active_runs");
        List<JSONValue> steerNotes = values(row, "steering_notes");
        List<CaseStepItem> caseSteps = parseCaseSteps(row);
        Runnable openDetail = () -> Cases.currentGateway.go("/cases/" + URL.encodePathSegment(id));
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
        boolean cardIsFinal = "verified".equals(state) || "closed".equals(state);
        String cardEtaLabel = formatInlineCaseEta(row, cardIsFinal);
        if (!activeRuns.isEmpty() || cardQueued || !steerNotes.isEmpty() || !cardAssignedSeat.isEmpty() || !cardVerifyRel.isEmpty() || !cardEtaLabel.isEmpty()) {
            HTMLElement pills = add(c, "div", "");
            pills.className = "case-steer-pills";
            if (!cardEtaLabel.isEmpty()) {
                HTMLElement etaPill = add(pills, "small", "");
                etaPill.className = "case-eta-chip";
                etaPill.setAttribute("data-case-eta", cardEtaLabel);
                etaPill.setAttribute("data-tone", "neutral");
                Icons.inline(etaPill, Icons.CLOCK);
                add(etaPill, "span", cardEtaLabel).className = "pill-text";
            }
            if (!cardVerifyRel.isEmpty()) {
                HTMLElement vtPill = add(pills, "small", "");
                vtPill.className = "case-verify-target-pill";
                vtPill.setAttribute("data-tone", "active");
                Icons.inline(vtPill, Icons.SHIELD_CHECK);
                HTMLElement vtText = add(vtPill, "span", "");
                vtText.className = "pill-text";
                vtText.appendChild(DomGlobal.document.createTextNode(Labels.t("cases.verifyTargetBadge", "릴리즈 검증") + " · "));
                EntityLinks.link(vtText, cardVerifyRel, cardVerifyRel, "", null);
                if (!cardVerifyMs.isEmpty()) {
                    vtText.appendChild(DomGlobal.document.createTextNode(" / " + cardVerifyMs));
                }
            }
            if (!cardAssignedSeat.isEmpty()) {
                HTMLElement assignPill = add(pills, "small", "");
                assignPill.className = "case-seat-pill";
                assignPill.setAttribute("data-tone", "neutral");
                Icons.inline(assignPill, Icons.USERS);
                add(assignPill, "span", seatDisplayName(payload, cardAssignedSeat)).className = "pill-text";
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
        if (Cases.currentGateway.canOperate() && !isFinal) {
            HTMLElement steerBtn = actionWithIcon(cardFoot, Labels.t("cases.s148", "추가 지시 보내기"),
                    () -> Cases.currentGateway.openCaseSteer(id), "at_risk".equals(state), Icons.COMPASS_DRAFTING, false);
            steerBtn.classList.add("case-steer-shortcut-btn");
        }
        if (Cases.currentGateway.canOperate() && bool(row, "can_archive")) {
            HTMLElement archBtn = actionWithIcon(cardFoot, Labels.t("cases.archive", "아카이브"),
                    () -> Cases.currentGateway.archiveCase(id, true), false, Icons.BOX_ARCHIVE, false);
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


    static List<JSONObject> sortSeatObjects(List<JSONObject> seats, String curZone, String wsId) {
        if (seats == null || seats.size() < 2 || Cases.currentGateway == null) return seats;
        try {
            Map<String, JSONObject> byId = new LinkedHashMap<>();
            JSONArray idsArr = new JSONArray();
            for (JSONObject so : seats) {
                String sid = str(so, "seat_id").trim();
                if (!sid.isEmpty() && !byId.containsKey(sid)) {
                    byId.put(sid, so);
                    idsArr.set(idsArr.size(), new JSONString(sid));
                }
            }
            if (byId.size() < 2) return seats;
            String sortedRaw = Cases.currentGateway.sortCompanionIds(curZone == null || curZone.isEmpty() ? "secure" : curZone, wsId == null ? "" : wsId, idsArr.toString());
            JSONValue parsed = sortedRaw == null || sortedRaw.isEmpty() ? null : JSONParser.parseStrict(sortedRaw);
            JSONArray sortedArr = parsed == null ? null : parsed.isArray();
            if (sortedArr == null) return seats;
            List<JSONObject> ordered = new ArrayList<>();
            Set<String> seen = new LinkedHashSet<>();
            for (int i = 0; i < sortedArr.size(); i++) {
                JSONValue v = sortedArr.get(i);
                String sid = v != null && v.isString() != null ? v.isString().stringValue() : "";
                if (!sid.isEmpty() && byId.containsKey(sid) && seen.add(sid)) {
                    ordered.add(byId.get(sid));
                }
            }
            for (JSONObject so : seats) {
                String sid = str(so, "seat_id").trim();
                if (sid.isEmpty() || seen.add(sid)) ordered.add(so);
            }
            return ordered;
        } catch (Exception ignored) {
            return seats;
        }
    }

    static List<JSONObject> compatibleSeatsForCase(JSONObject payload, String caseZone) {
        List<JSONObject> compatibleSeats = new ArrayList<>();
        for (JSONValue sv : values(payload, "seats")) {
            JSONObject so = sv.isObject();
            if (so == null) continue;
            if (caseZone.equals(str(so, "zone"))) compatibleSeats.add(so);
        }
        return sortSeatObjects(compatibleSeats, caseZone, str(payload, "workspace_id"));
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
        renderAutonomousSolvePanel(cardEl, caseId, row, payload, false, null);
    }

    void renderAutonomousSolvePanel(HTMLElement cardEl, String caseId, JSONObject row, JSONObject payload, boolean headerHasPrimarySolve, java.util.function.Consumer<Runnable> onTriggerReady) {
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
                        () -> Cases.currentGateway.go("/inbox"), false, Icons.SHIELD_CHECK, false);
                pendBtn.id = "pending-protected-paths-btn";
                pendBtn.setAttribute("title", Labels.t("cases.protectedPending", "보호 경로 승인 대기 중 (수신함)"));
            } else {
                HTMLElement reqBtn = actionWithIcon(target, Labels.t("cases.requestProtectedPathsShort", "보호 경로 요청"),
                        () -> Cases.currentGateway.requestProtectedPaths(caseId, ""), false, Icons.SHIELD_CHECK, false);
                reqBtn.id = "request-protected-paths-btn";
                reqBtn.setAttribute("title", Labels.t("cases.requestProtectedPaths", "보호 경로 쓰기 승인 요청 (.github 등)"));
            }
        };

        HTMLElement formHost;
        if (compactFold) {
            HTMLElement topBar = add(solveBox, "div", "");
            topBar.className = "form-actions case-solve-actions";
            HTMLElement inlineBack = actionWithIcon(topBar, Labels.t("cases.s022", "목록으로"), () -> Cases.currentGateway.go("/cases"), false, Icons.ARROW_LEFT, false);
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

        HTMLElement seatAssignWrap = add(solveGrid, "div", "");
        seatAssignWrap.className = "form-span-full";
        HTMLElement seatAssignRow = add(seatAssignWrap, "div", "");
        seatAssignRow.className = "case-seat-assign-row";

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
                appendSelectOption(solveSeatField, sid, del.isEmpty() || del.equalsIgnoreCase(seatDisplayName(st)) ? seatDisplayName(st) : (seatDisplayName(st) + " (" + del + ")"), sid.equals(defaultSeat));
            }
            seatAssignRow.appendChild(solveSeatField);
        } else {
            solveSeatField = textField(seatAssignRow, Labels.t("cases.s189", "배속 컴패니언"), defaultSeat, Icons.USERS);
            solveSeatField.id = "solve-seat";
            setFieldValue(solveSeatField, defaultSeat);
        }

        String caseStateNow = str(row, "state");
        boolean isFinalizedCase = bool(row, "aborted") || "closed".equals(caseStateNow) || "verified".equals(caseStateNow);
        boolean isSpecializedCase = !str(row, "parent_case").isEmpty()
                || obj(row, "repair") != null
                || obj(row, "back_merge") != null
                || obj(row, "verification_target") != null;
        boolean canReassignHere = Cases.currentGateway.canOperate() && !isFinalizedCase && !isSpecializedCase;
        final String[] savedSeatRef = new String[]{ assignedSeat.trim() };
        final boolean[] reassignBusy = new boolean[]{ false };

        HTMLElement reassignBtn = (HTMLElement) DomGlobal.document.createElement("md-filled-tonal-button");
        reassignBtn.id = "reassign-seat-btn";
        reassignBtn.setAttribute("type", "button");
        reassignBtn.textContent = Labels.t("cases.reassignApplyBtn", "재배정 적용");
        seatAssignRow.appendChild(reassignBtn);

        HTMLElement reassignStatus = add(seatAssignWrap, "p", "");
        reassignStatus.id = "reassign-seat-status";
        reassignStatus.className = "case-seat-assign-status";
        reassignStatus.setAttribute("role", "status");
        reassignStatus.setAttribute("aria-live", "polite");

        Runnable syncReassignUi = () -> {
            String picked = fieldValue(solveSeatField).trim();
            if (!canReassignHere) {
                reassignBtn.setAttribute("disabled", "");
                reassignStatus.setAttribute("data-reassign-state", "locked");
                if (!Cases.currentGateway.canOperate()) {
                    reassignStatus.textContent = Labels.t("cases.reassignLockedPermission", "담당자를 변경할 권한이 없습니다.");
                } else if (isFinalizedCase) {
                    reassignStatus.textContent = Labels.t("cases.reassignLockedFinalized", "종료·검증 완료·중단된 케이스는 담당자를 변경할 수 없습니다.");
                } else {
                    reassignStatus.textContent = Labels.t("cases.reassignLockedSpecial", "특수 실행 경로 케이스는 담당자를 변경할 수 없습니다.");
                }
                return;
            }
            if (reassignBusy[0]) {
                reassignBtn.setAttribute("disabled", "");
                reassignStatus.setAttribute("data-reassign-state", "pending");
                reassignStatus.textContent = Labels.t("cases.reassignPending", "담당자 재배정을 적용 중입니다…");
                return;
            }
            if (picked.isEmpty() || picked.equals(savedSeatRef[0])) {
                reassignBtn.setAttribute("disabled", "");
                if (!"success".equals(reassignStatus.getAttribute("data-reassign-state"))) {
                    reassignStatus.setAttribute("data-reassign-state", "saved");
                    reassignStatus.textContent = savedSeatRef[0].isEmpty()
                            ? ""
                            : Labels.t("cases.reassignSaved", "현재 담당자: {companion}").replace("{companion}", seatDisplayName(payload, savedSeatRef[0]));
                }
                return;
            }
            reassignBtn.removeAttribute("disabled");
            reassignStatus.setAttribute("data-reassign-state", "dirty");
            String fromLabel = savedSeatRef[0].isEmpty() ? Labels.t("cases.unassigned", "미지정") : seatDisplayName(payload, savedSeatRef[0]);
            String toLabel = seatDisplayName(payload, picked);
            reassignStatus.textContent = Labels.t("cases.reassignDirty", "미저장 변경: {from} → {to} (‘재배정 적용’으로 확정)")
                    .replace("{from}", fromLabel)
                    .replace("{to}", toLabel);
        };
        syncReassignUi.run();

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
            if ("success".equals(reassignStatus.getAttribute("data-reassign-state"))) {
                reassignStatus.setAttribute("data-reassign-state", "saved");
            }
            syncReassignUi.run();
        });
        solveSeatField.addEventListener("input", evt -> syncReassignUi.run());

        reassignBtn.addEventListener("click", evt -> {
            if (!canReassignHere || reassignBusy[0]) return;
            String targetSeat = fieldValue(solveSeatField).trim();
            if (targetSeat.isEmpty() || targetSeat.equals(savedSeatRef[0])) return;
            reassignBusy[0] = true;
            syncReassignUi.run();
            String pickedSess = solveSessPicker.currentSession();
            if (pickedSess != null && pickedSess.equals(str(row, "assigned_session")) && !targetSeat.equals(savedSeatRef[0])) {
                pickedSess = "";
            }
            Cases.currentGateway.reassignCase(caseId, targetSeat, pickedSess == null ? "" : pickedSess, savedSeatRef[0], jsonStr -> {
                reassignBusy[0] = false;
                JSONObject resObj = null;
                try {
                    JSONValue parsed = JSONParser.parseStrict(jsonStr == null || jsonStr.isEmpty() ? "{}" : jsonStr);
                    if (parsed != null) resObj = parsed.isObject();
                } catch (Exception ignored) {
                    resObj = null;
                }
                if (resObj != null && bool(resObj, "ok")) {
                    String nextSeat = str(resObj, "assigned_seat").trim();
                    if (nextSeat.isEmpty()) nextSeat = targetSeat;
                    savedSeatRef[0] = nextSeat;
                    String seatLabel = seatDisplayName(payload, nextSeat);
                    reassignStatus.setAttribute("data-reassign-state", "success");
                    if (bool(resObj, "active_run_preserved")) {
                        reassignStatus.textContent = Labels.t("cases.reassignSuccessRunning", "담당자를 {companion}(으)로 변경했습니다. 진행 중인 작업은 유지됩니다.")
                                .replace("{companion}", seatLabel);
                    } else if (bool(resObj, "queued")) {
                        String qPos = str(resObj, "queue_position");
                        if (qPos.isEmpty()) qPos = "1";
                        reassignStatus.textContent = Labels.t("cases.reassignSuccessQueued", "담당자를 {companion}(으)로 재배정했습니다 (대기 순번 #{pos}).")
                                .replace("{companion}", seatLabel)
                                .replace("{pos}", qPos);
                    } else {
                        reassignStatus.textContent = Labels.t("cases.reassignSuccess", "담당자를 {companion}(으)로 변경했습니다.")
                                .replace("{companion}", seatLabel);
                    }
                    reassignBtn.setAttribute("disabled", "");
                } else {
                    String errMsg = resObj != null ? str(resObj, "error").trim() : "";
                    if (errMsg.isEmpty()) errMsg = Labels.t("cases.reassignFailed", "담당자 재배정에 실패했습니다.");
                    reassignStatus.setAttribute("data-reassign-state", "error");
                    reassignStatus.textContent = errMsg;
                    reassignBtn.removeAttribute("disabled");
                }
            });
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
            Cases.currentGateway.solveCase(caseId, sid, sess, fieldValue(solveBranchInput), fieldValue(solveMemo), resetFresh, jsonStr -> {});
        };
        if (onTriggerReady != null) onTriggerReady.accept(triggerSolve);

        if (compactFold) {
            HTMLElement foldActions = add(formHost, "div", "");
            foldActions.className = "form-actions";
            HTMLElement solveBtn = actionWithIcon(foldActions,
                    Labels.t("cases.solveRerunBtn", "다시 수행"),
                    triggerSolve, true, Icons.ROCKET_SOLID, false);
            solveBtn.id = "solve-case-btn";
            solveBtn.setAttribute("data-solve-trigger", "sidebar-fold");
            solveBtn.setAttribute("title", Labels.t("cases.solveBtn", "컴패니언에게 끝까지 수행 맡기기"));
        } else {
            HTMLElement solveActions = add(solveBox, "div", "");
            solveActions.className = "form-actions case-solve-actions";
            HTMLElement inlineBack = actionWithIcon(solveActions, Labels.t("cases.s022", "목록으로"), () -> Cases.currentGateway.go("/cases"), false, Icons.ARROW_LEFT, false);
            inlineBack.classList.add("case-solve-back-btn");

            HTMLElement solveRight = add(solveActions, "div", "");
            solveRight.className = "case-solve-actions-right";
            if (!headerHasPrimarySolve) {
                HTMLElement solveBtn = actionWithIcon(solveRight, Labels.t("cases.solveBtnShort", "수행 맡기기"),
                        triggerSolve, true, Icons.ROCKET_SOLID, false);
                solveBtn.id = "solve-case-btn";
                solveBtn.setAttribute("data-solve-trigger", "sidebar");
                solveBtn.setAttribute("title", Labels.t("cases.solveBtn", "컴패니언에게 끝까지 수행 맡기기"));
            }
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
        if (selected) setFieldValue(select, val);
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
            if (showFullLimits && !isFinal && Cases.currentGateway.canOperate()) {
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
                        btn.addEventListener("click", evt -> Cases.currentGateway.extendCaseBudget(cid, addMin));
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

    static String formatInlineCaseEta(JSONObject row, boolean isFinal) {
        if (row == null || isFinal) return "";
        JSONObject fc = obj(row, "forecast");
        JSONObject eta = obj(fc, "eta");
        if (eta == null) return "";
        String p50 = str(eta, "p50_minutes").trim();
        String p85 = str(eta, "p85_minutes").trim();
        if (p50.isEmpty()) return "";
        String unit = Labels.t("cases.s025", "분");
        if (!p85.isEmpty() && !p85.equals(p50)) {
            return "ETA " + p50 + "~" + p85 + unit;
        }
        return "ETA ~" + p50 + unit;
    }

    void caseLink(HTMLElement parent,String label,String id) {
        actionWithIcon(parent,label,() -> Cases.currentGateway.go("/cases/" + URL.encodePathSegment(id)),false,Icons.ARROW_RIGHT,true);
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
