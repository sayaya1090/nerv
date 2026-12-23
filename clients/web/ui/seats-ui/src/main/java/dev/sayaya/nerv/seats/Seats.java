package dev.sayaya.nerv.seats;

import dev.sayaya.nerv.components.Icons;
import dev.sayaya.nerv.components.Labels;
import dev.sayaya.nerv.components.SessionSuggestBox;

import com.google.gwt.core.client.EntryPoint;
import com.google.gwt.json.client.JSONArray;
import com.google.gwt.json.client.JSONObject;
import com.google.gwt.json.client.JSONParser;
import com.google.gwt.json.client.JSONValue;
import dev.sayaya.nerv.bridge.Host;
import elemental2.dom.DomGlobal;
import elemental2.dom.HTMLDetailsElement;
import elemental2.dom.HTMLElement;
import elemental2.dom.KeyboardEvent;
import elemental2.dom.HTMLTextAreaElement;
import elemental2.dom.Node;
import jsinterop.base.Js;
import java.util.ArrayList;
import java.util.HashMap;
import java.util.LinkedHashSet;
import java.util.List;
import java.util.Map;
import java.util.Set;
import static dev.sayaya.nerv.components.View.*;

public class Seats implements EntryPoint {
    private boolean addOpen = false;
    private boolean judgeOpen = false;
    private JSONObject lastRoleGapDiagnosis = null;
    private JSONObject lastOrgOptDiagnosis = null;
    private JSONObject lastOrgImpact = null;
    private String lastOrgImpactKey = "";
    private String lastScopeKey = "";
    private boolean rolesOpen = false;
    private boolean askOpen = false;
    private String pendingEditSeatId = "";
    private String activeAskSeat = "";
    private String activeAskSession = "default";
    private String lastInitializedSeat = "";
    private final Map<String, List<JSONObject>> loadedResumeTurns = new HashMap<>();
    private final Set<String> fetchedResumeKeys = new LinkedHashSet<>();
    private final Map<String, String> pendingQuestions = new HashMap<>();
    private final Map<String, Integer> pendingBaseTurnCounts = new HashMap<>();
    private final Map<String, String> failedQuestions = new HashMap<>();
    private final Map<String, String> failedErrors = new HashMap<>();
    private Runnable activeRedrawTranscript = null;
    private JSONObject consolePayload;

    private final Runnable[] focusSeatInConsole = new Runnable[]{null};
    private final String[] targetSeatBucket = new String[]{""};

    public void onModuleLoad() { Host.register("seats", this::render); }

    private void render(String source, String detail) {
        JSONObject payload = parse(source);
        String scopeKey = str(payload, "zone") + "|" + str(payload, "workspace_id");
        if (!scopeKey.equals(lastScopeKey)) {
            lastScopeKey = scopeKey;
            lastRoleGapDiagnosis = null;
            lastOrgOptDiagnosis = null;
            lastOrgImpact = null;
            lastOrgImpactKey = "";
            pendingEditSeatId = "";
            activeAskSeat = "";
            activeAskSession = "default";
            lastInitializedSeat = "";
            loadedResumeTurns.clear();
            fetchedResumeKeys.clear();
            pendingQuestions.clear();
            pendingBaseTurnCounts.clear();
            failedQuestions.clear();
            failedErrors.clear();
        }
        JSONObject dossiers = obj(payload, "dossiers");
        boolean canManageNode = Host.canManage();
        boolean canManageSeats = canManageNode || bool(payload, "can_manage_workspace_seats");
        boolean canOperateSeats = canManageSeats || bool(payload, "can_operate_workspace_seats");
        String seatDetail = detail == null ? "" : detail.trim();
        while (seatDetail.endsWith("/")) {
            seatDetail = seatDetail.substring(0, seatDetail.length() - 1);
        }
        boolean editRouteOpen = false;
        if (seatDetail.endsWith("/edit")) {
            editRouteOpen = true;
            seatDetail = seatDetail.substring(0, seatDetail.length() - 5);
        }
        if (!seatDetail.isEmpty()) {
            JSONObject targetRow = null;
            for (JSONValue value : values(payload, "seats")) {
                JSONObject row = value.isObject();
                if (row != null && seatDetail.equals(str(row, "seat_id"))) {
                    targetRow = row;
                    break;
                }
            }
            if (targetRow == null) {
                panel("empty", () -> empty(Labels.t("seats.s017", "이 보안 구역에서 해당 항목을 찾을 수 없습니다.")), scopeKey);
                return;
            }
            final JSONObject seatRow = targetRow;
            final String seatId = str(seatRow, "seat_id");
            final String seatZone = str(seatRow, "zone");
            final boolean openEditorOnRoute = editRouteOpen;
            String seatRuntimeState = resolveSeatRuntimeState(payload, seatId, "");
            panel("crumb/" + seatId, () -> {
                HTMLElement crumb = add(root(), "nav", "");
                crumb.className = "depth-crumb";
                crumb.setAttribute("aria-label", Labels.t("seats.crumb", "계층 경로"));
                HTMLElement backBtn = add(crumb, "md-text-button", Labels.t("seats.backToList", "컴패니언"));
                backBtn.className = "crumb-back";
                Icons.slot(backBtn, "icon", Icons.ARROW_LEFT);
                backBtn.addEventListener("click", evt -> Host.go("/companions"));
                add(crumb, "span", "›").className = "crumb-sep";
                add(crumb, "strong", seatId).className = "crumb-current";
                appendAgentStatusBadge(crumb, payload, seatId, "");
            }, seatId, seatRuntimeState);
            panel("seat-detail/" + seatId, () -> renderSeatCard(payload, seatRow, dossiers, seatId, seatZone, canManageSeats, canOperateSeats, true, openEditorOnRoute),
                    scopeKey, seatRow, obj(dossiers, seatId), payload.get("native_routes"), payload.get("runtime_providers"), seatRuntimeState, str(obj(obj(payload,"seat_runtime_states"),seatId),"workdir"), openEditorOnRoute);
            panel("seat-routines/" + seatId, () -> renderSeatRoutinesPanel(payload, seatId, canManageSeats),
                    scopeKey, seatId, payload.get("routines"), canManageSeats);
            return;
        }
        if (canManageNode) {
            panel("judge", () -> renderJudgePanel(payload), fields(payload, "judges", "native_routes", "runtime_providers", "deployment_tier"));
        }
        if (canManageSeats) {
            panel("provision", () -> renderProvisionSeatPanel(payload), fields(payload, "workspace_id", "repos", "templates", "native_routes", "template_routes", "runtime_providers"));
        }
        panel("org-impact", () -> renderOrgImpactPanel(scopeKey), scopeKey, lastOrgImpact);
        String localNode=str(payload,"local_node");
        if (!localNode.isEmpty() || !values(payload,"remote_nodes").isEmpty()) {
            panel("local-node", () -> nodeHeading(Labels.t("cluster.local","이 노드"), localNode, "active"), localNode);
        }
        int seatCards = 0;
        for (JSONValue value : values(payload, "seats")) {
            JSONObject row = value.isObject();
            if (row == null) continue;
            seatCards++;
            String seatId = str(row, "seat_id"), seatZone = str(row, "zone");
            panel("seat/" + seatId, () -> renderSeatCard(payload, row, dossiers, seatId, seatZone, canManageSeats, canOperateSeats, false, false),
                    scopeKey, row, obj(dossiers, seatId), payload.get("native_routes"), payload.get("runtime_providers"), resolveSeatRuntimeState(payload, seatId, ""));
        }
        for (JSONValue value : values(payload, "remote_nodes")) {
            JSONObject node = value.isObject();
            if (node == null) continue;
            String owner = str(node, "node_id");
            boolean online=bool(node,"online");
            String project=str(node,"project"), seatZone=str(node,"zone");
            List<JSONValue> seats=values(node,"seats");
            String proto = str(node, "protocol");
            String baseSummary = !online ? Labels.t("seats.disconnected","연결 안 됨") : seats.isEmpty() ? Labels.t("cluster.empty","이 구역에 표시할 에이전트가 없습니다.") : Labels.t("seats.connected","연결됨");
            String summary = (online && !proto.isEmpty()) ? baseSummary + " · " + proto.toUpperCase() : baseSummary;
            String headingTone = !online ? "error" : (seats.isEmpty() ? "neutral" : "done");
            panel("remote-node/"+owner, () -> nodeHeading(owner, summary, headingTone), owner, summary);
            if (!online) continue;
            for(JSONValue seatValue:seats){
                JSONObject seat=seatValue.isObject(); if(seat==null)continue;
                String id=str(seat,"id");
                panel("remote-seat/"+owner+"/"+id,()->{
                    boolean busy = bool(seat, "busy");
                    HTMLElement c = cardIn(root(),
                            Labels.t("seats.remoteReadOnly", "원격 읽기 전용"),
                            id,
                            busy ? Labels.t("seats.remoteBusy", "작업 중") : Labels.t("seats.remoteIdle", "대기 중"),
                            busy ? "active" : "neutral");
                    c.setAttribute("data-remote-seat",owner+"/"+id);
                    if(!seatZone.isEmpty()) field(c, Labels.t("shell.zone", "보안 구역"), seatZone);
                    field(c,Labels.t("seats.remoteProject","공유 프로젝트"),project);
                    if(!proto.isEmpty()) field(c, Labels.t("seats.protocol", "통신 프로토콜"), proto.toUpperCase() + (bool(seat, "handoff") ? " · " + Labels.t("seats.a2aHandoffReady", "작업 위임 가능") : ""));
                    if(!str(seat,"role").isEmpty())field(c,Labels.t("seats.responsibility","담당 업무 (R&R)"),str(seat,"role"));
                    if(!str(seat,"environment").isEmpty())field(c,Labels.t("seats.remoteEnvironment","테스트 환경"),str(seat,"environment"));
                },seat,project,seatZone);
            }
        }
        if (seatCards == 0 && values(payload, "remote_nodes").isEmpty()) {
            panel("empty", () -> empty(Labels.t("seats.s016", "등록된 컴패니언이 없습니다.")), scopeKey);
        }
    }

    private void renderSeatRoutinesPanel(JSONObject payload, String seatId, boolean canManage) {
        List<JSONObject> assigned = new ArrayList<>();
        for (JSONValue rv : values(payload, "routines")) {
            JSONObject ro = rv.isObject();
            if (ro != null && seatId.equals(str(ro, "seat_id"))) {
                assigned.add(ro);
            }
        }
        HTMLElement section = add(root(), "section", "");
        section.id = "seat-routines-panel";
        section.className = "flow-panel seat-routines-panel";
        HTMLElement head = add(section, "header", "");
        head.className = "panel-head";
        HTMLElement titles = add(head, "div", "");
        add(titles, "p", "ASSIGNED ROUTINES").className = "eyebrow";
        add(titles, "h3", Labels.t("seats.routinesTitle", "배정된 자율 루틴"));
        add(titles, "span", Labels.t("seats.routinesSubtitle", "주기 설정과 상세 편집은 통합 스케줄러(/agents)에서 단일 관리됩니다.")).className = "panel-sub";

        HTMLElement headActions = add(head, "div", "");
        headActions.className = "seat-routines-actions";
        String encodedSeat = com.google.gwt.http.client.URL.encodeQueryString(seatId);
        if (canManage) {
            HTMLElement addLink = actionWithIcon(headActions, Labels.t("seats.routineAddLink", "루틴 추가"),
                    () -> Host.go("/agents?seat=" + encodedSeat + "&new_routine=1"), true, Icons.PLUS, false);
            addLink.id = "seat-add-routine-link";
        }
        HTMLElement schedLink = actionWithIcon(headActions, Labels.t("seats.openScheduler", "통합 스케줄러"),
                () -> Host.go("/agents?seat=" + encodedSeat), false, Icons.CLOCK, false);
        schedLink.id = "seat-open-scheduler-link";

        if (assigned.isEmpty()) {
            HTMLElement emptyMsg = add(section, "p", Labels.t("seats.routinesEmpty", "이 컴패니언에 배정된 주기적 자율 루틴이 없습니다."));
            emptyMsg.className = "panel-sub";
            return;
        }
        HTMLElement grid = add(section, "div", "");
        grid.className = "scheduler-grid";
        for (JSONObject rt : assigned) {
            String rtId = str(rt, "id");
            String title = str(rt, "title");
            String status = str(rt, "last_status");
            boolean rtEnabled = bool(rt, "enabled");
            String tone = "ok".equals(status) ? "done"
                    : ("paused".equals(status) || "backoff".equals(status) ? "warn"
                    : ("running".equals(status) ? "active" : "neutral"));
            HTMLElement card = subCardIn(grid, str(rt, "schedule"), title.isEmpty() ? rtId : title,
                    status.isEmpty() ? (rtEnabled ? "idle" : "disabled") : status, tone);
            card.setAttribute("data-seat-routine-id", rtId);
            if (!str(rt, "artifact_uri").isEmpty()) {
                String uri = str(rt, "artifact_uri");
                String ver = str(rt, "last_artifact_version");
                field(card, Labels.t("seats.routineArtifact", "발행 산출물"),
                        (!ver.isEmpty() && !"0".equals(ver)) ? uri + "@v" + ver : uri);
            }
            if (!str(rt, "next_run_at").isEmpty()) {
                field(card, Labels.t("seats.routineNextRun", "다음 예정"), str(rt, "next_run_at"));
            }
            if (!str(rt, "last_run_at").isEmpty()) {
                field(card, Labels.t("seats.routineLastRun", "최근 실행"), str(rt, "last_run_at"));
            }
            if (!str(rt, "last_summary").isEmpty()) {
                field(card, Labels.t("seats.routineLastSummary", "최근 결과"), str(rt, "last_summary"));
            }
            if (canManage) {
                HTMLElement foot = add(card, "footer", "");
                actionWithIcon(foot, Labels.t("seats.routineRunNow", "즉시 실행"),
                        () -> Host.runSchedulerRoutine(rtId, r -> {}), false, Icons.BOLT, false);
                actionWithIcon(foot, rtEnabled ? Labels.t("seats.routinePause", "일시정지") : Labels.t("seats.routineEnable", "활성화"),
                        () -> Host.toggleSchedulerRoutine(rtId, !rtEnabled, r -> {}), false, rtEnabled ? Icons.BAN : Icons.CHECK, false);
                actionWithIcon(foot, Labels.t("seats.routineEditInScheduler", "편집"),
                        () -> Host.go("/agents?seat=" + encodedSeat + "&edit_routine=" + com.google.gwt.http.client.URL.encodeQueryString(rtId)),
                        false, Icons.COMPASS_DRAFTING, false);
            }
        }
    }

    private void nodeHeading(String title, String subtitle, String tone){
        HTMLElement head=add(root(),"header",""); head.className="seat-node-heading";
        Icons.inline(head, Icons.SERVER);
        add(head,"h2",title);
        if(!subtitle.isEmpty()) {
            HTMLElement badge = add(head,"span",subtitle);
            badge.className = "badge " + (tone == null || tone.isEmpty() ? "neutral" : tone);
        }
    }
    private Runnable[] focusSeatOutWrapper() {
        return focusSeatInConsole;
    }

    private void renderTeamRolesPanel(JSONObject payload) {
        String curZone = str(payload, "zone");
        if (curZone.isEmpty()) curZone = "secure";
        final String zoneForSave = curZone;
        JSONObject roster = obj(payload, "team_roles");
        double revision = roster == null ? 0 : num(roster, "revision");
        String rawText = roster == null ? "" : str(roster, "text");

        List<String> seatIds = new ArrayList<>();
        Map<String, String> seatLabels = new HashMap<>();
        for (JSONValue v : values(payload, "seats")) {
            JSONObject st = v.isObject();
            if (st == null) continue;
            if (!zoneForSave.equals(str(st, "zone"))) continue;
            String sid = str(st, "seat_id").trim();
            if (sid.isEmpty()) continue;
            seatIds.add(sid);
            String del = str(st, "delegate").trim();
            seatLabels.put(sid, del.isEmpty() ? sid : (sid + " (" + del + ")"));
        }
        Set<String> validSeatSet = new LinkedHashSet<>(seatIds);

        List<String[]> rows = new ArrayList<>();
        if (!rawText.trim().isEmpty()) {
            for (String line : rawText.split("\n")) {
                String trimmed = line.trim();
                if (trimmed.isEmpty()) continue;
                int sep = trimmed.indexOf('|');
                if (sep <= 0) continue;
                String sid = trimmed.substring(0, sep).trim();
                String duty = trimmed.substring(sep + 1).trim();
                if (!sid.isEmpty() && !duty.isEmpty()) {
                    rows.add(new String[]{sid, duty});
                }
            }
        }

        HTMLDetailsElement panel = (HTMLDetailsElement) DomGlobal.document.createElement("details");
        panel.className = "flow-panel form-panel team-roles-panel";
        if (rolesOpen) panel.open = true;
        panel.addEventListener("toggle", evt -> rolesOpen = panel.open);

        HTMLElement sum = add(panel, "summary", "");
        sum.className = "form-summary";
        Icons.inline(sum, Icons.USERS);
        HTMLElement sumTitle = add(sum, "span", Labels.t("roles.heading", "팀 업무 분장"));
        HTMLElement countPill = add(sum, "small", String.valueOf(rows.size()) + Labels.t("roles.countSuffix", "건"));
        countPill.setAttribute("data-tone", rows.isEmpty() ? "neutral" : "active");

        add(panel, "p", Labels.t("roles.hint", "등록된 에이전트와 담당 업무를 연결해 관리합니다. 저장 시 모든 에이전트의 현재 세션에 자동 공지되며, 새 세션이 열릴 때도 최신 업무 분장을 자동으로 전달합니다."))
                .className = "panel-sub";

        HTMLElement listEl = add(panel, "div", "");
        listEl.id = "team-roles-list";
        listEl.className = "team-roles-list";
        listEl.setAttribute("data-guide-json", "true");

        Runnable[] redrawRef = new Runnable[1];
        redrawRef[0] = () -> {
            listEl.textContent = "";
            countPill.textContent = rows.size() + Labels.t("roles.countSuffix", "건");
            countPill.setAttribute("data-tone", rows.isEmpty() ? "neutral" : "active");
            if (rows.isEmpty()) {
                add(listEl, "p", Labels.t("roles.empty", "등록된 업무 분장이 없습니다. 아래에서 컴패니언과 업무를 추가하세요."))
                        .className = "lane-empty";
                return;
            }
            for (int i = 0; i < rows.size(); i++) {
                final int idx = i;
                final String[] entry = rows.get(i);
                boolean missingSeat = !validSeatSet.contains(entry[0]);

                HTMLElement rowEl = add(listEl, "div", "");
                rowEl.className = missingSeat ? "team-role-row is-stale" : "team-role-row";

                HTMLElement seatSel = (HTMLElement) DomGlobal.document.createElement("md-outlined-select");
                seatSel.className = "team-role-seat";
                seatSel.setAttribute("label", Labels.t("roles.seatLabel", "컴패니언"));
                Icons.slot(seatSel, "leading-icon", Icons.USERS);
                if (missingSeat) {
                    appendSelectOpt(seatSel, entry[0], entry[0] + " (" + Labels.t("roles.missingSeat", "미등록 에이전트") + ")", true);
                }
                for (String sid : seatIds) {
                    appendSelectOpt(seatSel, sid, seatLabels.get(sid), !missingSeat && sid.equals(entry[0]));
                }
                seatSel.addEventListener("change", evt -> {
                    String picked = fieldValue(seatSel).trim();
                    if (!picked.isEmpty()) {
                        entry[0] = picked;
                        if (validSeatSet.contains(picked)) rowEl.classList.remove("is-stale");
                    }
                });
                rowEl.appendChild(seatSel);

                HTMLElement dutyField = add(rowEl, "md-outlined-text-field", "");
                dutyField.className = "team-role-duty";
                dutyField.setAttribute("label", Labels.t("roles.dutyLabel", "담당 업무"));
                setFieldValue(dutyField, entry[1]);
                dutyField.addEventListener("input", evt -> entry[1] = fieldValue(dutyField));

                HTMLElement delBtn = add(rowEl, "md-text-button", Labels.t("roles.remove", "삭제"));
                delBtn.className = "team-role-remove";
                Icons.slot(delBtn, "icon", Icons.TRASH_CAN);
                delBtn.addEventListener("click", evt -> {
                    rows.remove(idx);
                    redrawRef[0].run();
                });
            }
        };
        redrawRef[0].run();
        listEl.addEventListener("nerv-guide-fill", evt -> {
            String rawJson = listEl.getAttribute("data-guide-value");
            if (rawJson == null || rawJson.trim().isEmpty()) return;
            try {
                JSONValue parsed = JSONParser.parseStrict(rawJson.trim());
                JSONArray arr = parsed == null ? null : parsed.isArray();
                if (arr == null) return;
                List<String[]> nextRows = new ArrayList<>();
                for (int i = 0; i < arr.size(); i++) {
                    JSONObject item = arr.get(i) == null ? null : arr.get(i).isObject();
                    if (item == null) continue;
                    String sid = str(item, "seat_id").trim();
                    if (sid.isEmpty()) sid = str(item, "seat").trim();
                    String duty = str(item, "duty").replace("|", " ").replace("\r", " ").replace("\n", " ").trim();
                    if (duty.isEmpty()) duty = str(item, "responsibility").replace("|", " ").replace("\r", " ").replace("\n", " ").trim();
                    if (!sid.isEmpty() && !duty.isEmpty()) {
                        nextRows.add(new String[]{sid, duty});
                    }
                }
                rows.clear();
                rows.addAll(nextRows);
                redrawRef[0].run();
            } catch (Exception ignored) {}
        });

        HTMLElement addRow = add(panel, "div", "");
        addRow.className = "team-role-add-row";

        HTMLElement addSeat = (HTMLElement) DomGlobal.document.createElement("md-outlined-select");
        addSeat.id = "team-role-add-seat";
        addSeat.className = "team-role-seat";
        addSeat.setAttribute("label", Labels.t("roles.seatLabel", "컴패니언"));
        Icons.slot(addSeat, "leading-icon", Icons.USERS);
        for (int i = 0; i < seatIds.size(); i++) {
            String sid = seatIds.get(i);
            appendSelectOpt(addSeat, sid, seatLabels.get(sid), i == 0);
        }
        addRow.appendChild(addSeat);

        HTMLElement addDuty = add(addRow, "md-outlined-text-field", "");
        addDuty.id = "team-role-add-duty";
        addDuty.className = "team-role-duty";
        addDuty.setAttribute("label", Labels.t("roles.addDutyLabel", "새 담당 업무 추가"));
        addDuty.setAttribute("placeholder", Labels.t("roles.addDutyPlaceholder", "예: 주문 API 버그 수정 및 릴리즈 검증"));
        Icons.slot(addDuty, "leading-icon", Icons.COMPASS_DRAFTING);

        Runnable commitPendingAdd = () -> {
            String sid = fieldValue(addSeat).trim();
            if (sid.isEmpty() && !seatIds.isEmpty()) sid = seatIds.get(0);
            String duty = fieldValue(addDuty).replace("|", " ").replace("\r", " ").replace("\n", " ").trim();
            if (sid.isEmpty() || duty.isEmpty()) return;
            rows.add(new String[]{sid, duty});
            setFieldValue(addDuty, "");
            redrawRef[0].run();
        };

        addDuty.addEventListener("keydown", evt -> {
            KeyboardEvent ke = Js.uncheckedCast(evt);
            if ("Enter".equals(ke.key)) {
                evt.preventDefault();
                commitPendingAdd.run();
            }
        });

        HTMLElement addBtn = add(addRow, "md-filled-tonal-button", Labels.t("roles.add", "추가"));
        addBtn.id = "team-role-add-btn";
        addBtn.className = "team-role-add-btn";
        Icons.slot(addBtn, "icon", Icons.PLUS);
        if (seatIds.isEmpty()) addBtn.setAttribute("disabled", "");
        addBtn.addEventListener("click", evt -> commitPendingAdd.run());

        HTMLElement actions = add(panel, "div", "");
        actions.className = "form-actions";
        actionWithIcon(actions, Labels.t("roles.save", "업무 분장 저장"), () -> {
            commitPendingAdd.run();
            Set<String> dedup = new LinkedHashSet<>();
            StringBuilder out = new StringBuilder();
            for (String[] r : rows) {
                String sid = r[0] == null ? "" : r[0].trim();
                String duty = r[1] == null ? "" : r[1].replace("|", " ").replace("\r", " ").replace("\n", " ").trim();
                if (sid.isEmpty() || duty.isEmpty()) continue;
                String line = sid + " | " + duty;
                if (dedup.add(line)) {
                    if (out.length() > 0) out.append('\n');
                    out.append(line);
                }
            }
            rolesOpen = true;
            Host.saveTeamRoles(zoneForSave, revision, out.toString());
        }, true, Icons.CHECK, false).id = "submit-team-roles";

        root().appendChild(panel);
    }

    private void renderJudgePanel(JSONObject payload) {
        String tier = str(payload, "deployment_tier");
        List<JSONObject> judges = new ArrayList<>();
        for (JSONValue v : values(payload, "judges")) {
            JSONObject j = v.isObject();
            if (j != null) judges.add(j);
        }
        Set<String> delegateSet = new LinkedHashSet<>();
        for (JSONValue v : values(payload, "native_routes")) {
            JSONObject r = v.isObject();
            String d = r == null ? "" : str(r, "delegate").trim();
            if (!d.isEmpty()) delegateSet.add(d);
        }
        JSONObject providersObj = obj(payload, "runtime_providers");
        if (providersObj != null) {
            for (String k : providersObj.keySet()) {
                if (k != null && !k.trim().isEmpty()) delegateSet.add(k.trim());
            }
        }
        if (delegateSet.isEmpty()) {
            delegateSet.add("agy");
            delegateSet.add("codex");
            delegateSet.add("claude");
            delegateSet.add("magi");
            delegateSet.add("opencode");
        }
        List<String> delegates = new ArrayList<>(delegateSet);

        HTMLDetailsElement panel = (HTMLDetailsElement) DomGlobal.document.createElement("details");
        panel.className = "flow-panel form-panel judge-agent-panel";
        if (judgeOpen) panel.open = true;
        panel.addEventListener("toggle", evt -> judgeOpen = panel.open);

        HTMLElement sum = add(panel, "summary", "");
        sum.className = "form-summary";
        Icons.inline(sum, Icons.SHIELD_CHECK);
        String summaryTitle = Labels.t("seats.judgeTitle", "판정 에이전트");
        if (!judges.isEmpty()) {
            List<String> tags = new ArrayList<>();
            for (JSONObject j : judges) {
                String jd = str(j, "delegate");
                String jm = str(j, "model");
                String label = jm.isEmpty() ? jd : (jd.isEmpty() ? jm : (jd + " / " + jm));
                tags.add(str(j, "zone") + ": " + label);
            }
            summaryTitle += " (" + String.join(", ", tags) + ")";
        }
        add(sum, "span", summaryTitle);

        add(panel, "p", Labels.t("seats.judgeHint", "이슈 자동 분류, 케이스 완료 판정, 컴패니언 추천에 사용하는 판정 전용 에이전트입니다. 일반 작업 컴패니언과 분리되어 파일/쉘 도구 없이 구조화된 판정만 수행합니다."))
                .className = "panel-sub";

        if (!judges.isEmpty()) {
            HTMLElement list = add(panel, "div", "");
            list.className = "ci-checks-list";
            for (JSONObject j : judges) {
                String jz = str(j, "zone");
                String jd = str(j, "delegate");
                String jep = str(j, "endpoint_profile");
                String jm = str(j, "model");
                HTMLElement row = add(list, "div", "");
                row.className = "ci-check-row settings-list-row";
                HTMLElement left = add(row, "div", "");
                left.className = "ci-check-main";
                Icons.inline(left, Icons.SHIELD_CHECK);
                add(left, "strong", jm.isEmpty() ? jd : jm);
                add(left, "small", jz).setAttribute("data-tone", "secure".equals(jz) ? "active" : "warn");
                String runtimeTag = !jd.isEmpty() ? jd : jep;
                if (!runtimeTag.isEmpty()) add(left, "code", runtimeTag);
                HTMLElement right = add(row, "div", "");
                right.className = "ci-check-meta";
                HTMLElement delBtn = add(right, "md-text-button", Labels.t("seats.judgeDelete", "제거"));
                Icons.slot(delBtn, "icon", Icons.TRASH_CAN);
                delBtn.addEventListener("click", evt -> Host.saveJudge(jz, "", "", "", true));
            }
        }

        HTMLElement grid = add(panel, "div", "");
        grid.className = "form-grid";

        HTMLElement zoneSelect = (HTMLElement) DomGlobal.document.createElement("md-outlined-select");
        zoneSelect.id = "judge-zone";
        zoneSelect.setAttribute("label", Labels.t("seats.s031", "보안 구역"));
        Icons.slot(zoneSelect, "leading-icon", Icons.LOCK);
        appendSelectOpt(zoneSelect, "secure", "secure", true);
        if (!"airgapped".equals(tier) && !"vpc-private".equals(tier)) {
            appendSelectOpt(zoneSelect, "open", "open", false);
        }
        grid.appendChild(zoneSelect);

        HTMLElement delSelect = (HTMLElement) DomGlobal.document.createElement("md-outlined-select");
        delSelect.id = "judge-delegate";
        delSelect.setAttribute("label", Labels.t("seats.s001", "에이전트 런타임"));
        Icons.slot(delSelect, "leading-icon", Icons.GEARS);
        grid.appendChild(delSelect);

        ModelPicker modelPicker = new ModelPicker(grid, payload, "judge");

        HTMLElement featInput = add(grid, "md-outlined-text-field", "");
        featInput.id = "judge-features";
        featInput.setAttribute("label", Labels.t("seats.judgeFeatures", "이슈 분류 기능 태그 (선택, 쉼표 구분)"));
        featInput.setAttribute("placeholder", "auth, billing, search");
        Icons.slot(featInput, "leading-icon", Icons.CODE_BRANCH);

        Runnable syncFormForZone = () -> {
            String curZone = fieldValue(zoneSelect).trim();
            if (curZone.isEmpty()) curZone = "secure";
            JSONObject existing = null;
            for (JSONObject j : judges) {
                if (curZone.equals(str(j, "zone"))) { existing = j; break; }
            }
            String existingDel = existing == null ? "" : str(existing, "delegate").trim();
            if (existingDel.isEmpty() && existing != null) {
                String legacyEp = str(existing, "endpoint_profile").toLowerCase();
                if (legacyEp.contains("gemini") || legacyEp.contains("google") || legacyEp.contains("agy")) existingDel = "agy";
                else if (legacyEp.contains("codex") || legacyEp.contains("openai")) existingDel = "codex";
                else if (legacyEp.contains("claude") || legacyEp.contains("anthropic")) existingDel = "claude";
            }
            if (existingDel.isEmpty() && !delegates.isEmpty()) existingDel = delegates.get(0);
            delSelect.textContent = "";
            Icons.slot(delSelect, "leading-icon", Icons.GEARS);
            boolean matched = false;
            for (String d : delegates) {
                boolean sel = d.equals(existingDel);
                if (sel) matched = true;
                appendSelectOpt(delSelect, d, d, sel);
            }
            if (!matched && !existingDel.isEmpty()) {
                appendSelectOpt(delSelect, existingDel, existingDel, true);
            }
            setFieldValue(delSelect, existingDel);
            String existingModel = existing == null ? "" : str(existing, "model");
            modelPicker.bindDelegate(existingDel, existingModel);
            if (existing != null) {
                List<String> fs = new ArrayList<>();
                for (JSONValue fv : values(existing, "issue_features")) {
                    if (fv.isString() != null) fs.add(fv.isString().stringValue());
                }
                setFieldValue(featInput, String.join(", ", fs));
            } else {
                setFieldValue(featInput, "");
            }
        };
        syncFormForZone.run();
        zoneSelect.addEventListener("change", evt -> syncFormForZone.run());
        delSelect.addEventListener("change", evt -> {
            String pickedDel = fieldValue(delSelect).trim();
            modelPicker.bindDelegate(pickedDel, "");
        });

        HTMLElement actions = add(panel, "div", "");
        actions.className = "form-actions";
        actionWithIcon(actions, Labels.t("seats.judgeSave", "판정 에이전트 저장"), () -> {
            String curZone = fieldValue(zoneSelect).trim();
            String pickedDel = fieldValue(delSelect).trim();
            String pickedModel = modelPicker.selectedModelValue();
            if (pickedDel.isEmpty()) {
                delSelect.focus();
                return;
            }
            Host.saveJudge(curZone.isEmpty() ? "secure" : curZone, pickedDel, pickedModel, fieldValue(featInput), false);
        }, true, Icons.CHECK, false).id = "submit-judge-agent";

        HTMLElement diagSlot = add(panel, "div", "");
        diagSlot.className = "role-gap-diagnosis-slot";
        Runnable renderDiagBox = () -> {
            diagSlot.textContent = "";
            if (lastRoleGapDiagnosis == null || str(lastRoleGapDiagnosis, "summary").isEmpty()) return;
            HTMLElement box = add(diagSlot, "div", "");
            box.className = "role-gap-diagnosis";
            HTMLElement head = add(box, "div", "");
            head.className = "role-gap-head";
            boolean balanced = "balanced".equals(str(lastRoleGapDiagnosis, "verdict"));
            Icons.inline(head, balanced ? Icons.CIRCLE_CHECK_SOLID : Icons.LIGHTBULB);
            add(head, "strong", Labels.t("seats.diagResultTitle", "판정 에이전트 역할 공백 진단"));
            HTMLElement badge = add(head, "small", balanced
                    ? Labels.t("seats.diagBalanced", "균형 잡힘")
                    : Labels.t("seats.diagGapsFound", "빈 역할 발견"));
            badge.setAttribute("data-tone", balanced ? "done" : "warn");
            List<String> unassigned = new ArrayList<>();
            for (JSONValue uv : values(lastRoleGapDiagnosis, "unassigned_seats")) {
                if (uv.isString() != null && !uv.isString().stringValue().trim().isEmpty()) {
                    unassigned.add(uv.isString().stringValue().trim());
                }
            }
            if (!unassigned.isEmpty()) {
                HTMLElement note = add(box, "p", Labels.t("seats.diagUnassigned", "담당 업무(R&R)가 비어 있는 에이전트: ") + String.join(", ", unassigned));
                note.className = "role-gap-unassigned";
            }
            HTMLElement body = add(box, "div", "");
            body.className = "role-gap-summary";
            renderMarkdown(body, str(lastRoleGapDiagnosis, "summary"));
            List<String> suggested = new ArrayList<>();
            for (JSONValue sv : values(lastRoleGapDiagnosis, "suggested_roles")) {
                if (sv.isString() != null && !sv.isString().stringValue().trim().isEmpty()) {
                    suggested.add(sv.isString().stringValue().trim());
                }
            }
            if (!suggested.isEmpty()) {
                HTMLElement chipsRow = add(box, "div", "");
                chipsRow.className = "role-gap-chips";
                add(chipsRow, "span", Labels.t("seats.diagSuggestedLabel", "추천 추가 역할 (클릭 시 에이전트 등록 폼에 자동 입력):")).className = "role-gap-chips-label";
                for (String roleName : suggested) {
                    HTMLElement chip = add(chipsRow, "md-assist-chip", "");
                    chip.setAttribute("label", "+ " + roleName);
                    chip.addEventListener("click", evt -> {
                        addOpen = true;
                        elemental2.dom.Element newPanel = DomGlobal.document.querySelector("details.new-seat-panel");
                        if (newPanel instanceof HTMLDetailsElement) {
                            ((HTMLDetailsElement) newPanel).open = true;
                        }
                        elemental2.dom.Element respEl = DomGlobal.document.getElementById("new-seat-responsibility");
                        if (respEl instanceof HTMLElement) {
                            setFieldValue((HTMLElement) respEl, roleName);
                        }
                        elemental2.dom.Element idEl = DomGlobal.document.getElementById("new-seat-id");
                        if (idEl instanceof HTMLElement) {
                            ((HTMLElement) idEl).scrollIntoView();
                            ((HTMLElement) idEl).focus();
                        }
                    });
                }
            }
        };
        renderDiagBox.run();

        HTMLElement diagBtn = add(actions, "md-filled-tonal-button", Labels.t("seats.diagnoseRoles", "팀 빈 역할 진단"));
        diagBtn.id = "diagnose-role-gaps-btn";
        Icons.slot(diagBtn, "icon", Icons.LIGHTBULB);
        diagBtn.addEventListener("click", evt -> {
            String curZone = fieldValue(zoneSelect).trim();
            if (curZone.isEmpty()) curZone = "secure";
            diagBtn.setAttribute("disabled", "");
            judgeOpen = true;
            Host.diagnoseRoleGaps(curZone, json -> {
                diagBtn.removeAttribute("disabled");
                JSONObject parsed = parse(json);
                if (parsed != null && !str(parsed, "summary").isEmpty()) {
                    lastRoleGapDiagnosis = parsed;
                    renderDiagBox.run();
                }
            });
        });

        HTMLElement orgOptBox = add(panel, "div", "");
        orgOptBox.className = "org-opt-result";
        Runnable renderOrgOptBox = () -> {
            orgOptBox.innerHTML = "";
            if (lastOrgOptDiagnosis == null) return;
            HTMLElement head = add(orgOptBox, "div", "");
            head.className = "org-opt-head";
            add(head, "strong", Labels.t("seats.orgOptTitle", "에이전트 구성 최적화 분석"));
            int samples = (int) num(lastOrgOptDiagnosis, "sample_cases");
            HTMLElement sampleChip = add(head, "span", Labels.t("seats.orgOptSamples", "관측 완료 케이스") + ": " + samples);
            sampleChip.className = "badge";
            String summaryText = str(lastOrgOptDiagnosis, "summary");
            if (!summaryText.isEmpty()) {
                add(orgOptBox, "p", summaryText).className = "org-opt-summary";
            }
            HTMLElement altGrid = add(orgOptBox, "div", "");
            altGrid.className = "org-opt-alts";
            for (JSONValue av : values(lastOrgOptDiagnosis, "alternatives")) {
                JSONObject alt = av.isObject();
                if (alt == null) continue;
                HTMLElement ac = add(altGrid, "div", "");
                ac.className = "org-opt-alt-card" + (bool(alt, "recommended") ? " is-recommended" : "");
                HTMLElement ah = add(ac, "div", "");
                ah.className = "org-opt-alt-head";
                add(ah, "strong", str(alt, "option"));
                if (bool(alt, "recommended")) {
                    HTMLElement rb = add(ah, "span", Labels.t("seats.orgOptRecommended", "권장"));
                    rb.className = "badge active";
                }
                add(ac, "p", str(alt, "summary"));
                String ben = str(alt, "expected_benefit");
                if (!ben.isEmpty()) add(ac, "small", Labels.t("seats.orgOptBenefit", "기대 효과") + ": " + ben);
                String cost = str(alt, "expected_cost");
                if (!cost.isEmpty()) add(ac, "small", Labels.t("seats.orgOptCost", "예상 비용") + ": " + cost);
            }
            List<JSONValue> factors = values(lastOrgOptDiagnosis, "decision_factors");
            if (!factors.isEmpty()) {
                HTMLElement details = add(orgOptBox, "details", "");
                details.className = "org-opt-factors";
                add(details, "summary", Labels.t("seats.factors", "추천 근거와 점수"));
                add(details, "p", Labels.t("seats.factorGuide", "양수는 분리, 음수는 멀티세션에 유리합니다. 부하가 낮으면 현행 유지를 우선합니다.")).className = "org-opt-factor-guide";
                HTMLElement factorList = add(details, "div", "");
                factorList.className = "org-opt-factor-list";
                for (JSONValue value : factors) {
                    JSONObject factor = value.isObject();
                    if (factor == null) continue;
                    double impact = num(factor, "impact");
                    String domainId = str(factor, "domain_id").trim();
                    String seatId = str(factor, "seat_id").trim();
                    List<String> headParts = new ArrayList<>();
                    if (!domainId.isEmpty()) headParts.add(domainId);
                    if (!seatId.isEmpty()) headParts.add(seatId);
                    String headTitle = headParts.isEmpty() ? str(factor, "metric") : String.join(" · ", headParts);
                    String favorsRaw = str(factor, "favors").trim();
                    String favorsLabel = "provision_seat".equals(favorsRaw)
                            ? Labels.t("seats.factorFavorSplit", "독립 컴패니언 분리")
                            : ("multi_session".equals(favorsRaw)
                            ? Labels.t("seats.factorFavorMulti", "멀티세션")
                            : ("keep".equals(favorsRaw)
                            ? Labels.t("seats.factorFavorKeep", "현행 유지")
                            : favorsRaw));
                    HTMLElement row = add(factorList, "div", "");
                    row.className = "org-opt-factor-row";
                    HTMLElement factorHead = add(row, "div", "");
                    factorHead.className = "org-opt-factor-head";
                    add(factorHead, "strong", headTitle);
                    HTMLElement score = add(factorHead, "span", (impact > 0 ? "+" : "") + impact);
                    score.className = "org-opt-factor-score";
                    score.setAttribute("data-sign", impact > 0 ? "pos" : (impact < 0 ? "neg" : "zero"));
                    add(row, "div", str(factor, "observed") + " → " + favorsLabel).className = "org-opt-factor-detail";
                }
            }
            List<JSONValue> counters = values(lastOrgOptDiagnosis, "counter_evidence");
            if (!counters.isEmpty()) {
                HTMLElement ce = add(orgOptBox, "div", "");
                ce.className = "org-opt-counter";
                add(ce, "strong", Labels.t("seats.orgOptCounter", "반대 근거 / 주의"));
                for (JSONValue cv : counters) {
                    if (cv.isString() != null) add(ce, "div", "• " + cv.isString().stringValue());
                }
            }
            JSONObject draft = obj(lastOrgOptDiagnosis, "draft_proposal");
            if (draft != null) {
                HTMLElement propBtn = add(orgOptBox, "md-filled-button", Labels.t("seats.orgOptPropose", "수신함에 제안 올리기"));
                propBtn.className = "org-opt-propose-btn";
                propBtn.addEventListener("click", ev -> {
                    propBtn.setAttribute("disabled", "");
                    Host.submitOrgProposal(draft.toString(), resJson -> {
                        propBtn.removeAttribute("disabled");
                        JSONObject res = parse(resJson);
                        if (res != null && !str(res, "proposal_id").isEmpty()) {
                            propBtn.textContent = Labels.t("seats.orgOptProposed", "수신함에 제안이 등록되었습니다");
                        }
                    });
                });
            }
        };
        renderOrgOptBox.run();

        HTMLElement orgOptBtn = add(actions, "md-outlined-button", Labels.t("seats.orgOptDiagnose", "구성 최적화 진단 (3대안 비교)"));
        orgOptBtn.id = "diagnose-org-opt-btn";
        orgOptBtn.addEventListener("click", evt -> {
            String curZone = fieldValue(zoneSelect).trim();
            if (curZone.isEmpty()) curZone = "secure";
            orgOptBtn.setAttribute("disabled", "");
            judgeOpen = true;
            Host.diagnoseOrgOptimization("{\"zone\":\"" + curZone + "\"}", json -> {
                orgOptBtn.removeAttribute("disabled");
                JSONObject parsed = parse(json);
                if (parsed != null && !str(parsed, "snapshot_id").isEmpty()) {
                    lastOrgOptDiagnosis = parsed;
                    renderOrgOptBox.run();
                }
            });
        });

        root().appendChild(panel);
    }

    private static void appendSelectOpt(HTMLElement select, String value, String label, boolean selected) {
        HTMLElement opt = (HTMLElement) DomGlobal.document.createElement("md-select-option");
        opt.setAttribute("value", value);
        if (selected) opt.setAttribute("selected", "");
        add(opt, "div", label).setAttribute("slot", "headline");
        select.appendChild(opt);
    }

    private static boolean shouldClampInstructions(String markdown) {
        if (markdown == null) return false;
        String trimmed = markdown.trim();
        if (trimmed.length() > 120) return true;
        int newlines = 0;
        for (int i = 0; i < trimmed.length(); i++) {
            if (trimmed.charAt(i) == '\n') {
                newlines++;
                if (newlines >= 2) return true;
            }
        }
        return false;
    }

    private static void renderSeatInstructionsPreview(HTMLElement parent, String markdown) {
        if (markdown == null || markdown.trim().isEmpty()) return;
        HTMLElement row = add(parent, "div", "");
        row.className = "field field-md seat-instructions-field";
        HTMLElement lbl = add(row, "span", "");
        lbl.className = "field-label";
        lbl.appendChild(DomGlobal.document.createTextNode(Labels.t("seats.instructions", "행동 지침")));
        HTMLElement val = add(row, "div", "");
        val.className = "field-md-value seat-instructions-preview";
        renderMarkdown(val, markdown);
        if (shouldClampInstructions(markdown)) {
            val.classList.add("is-clamped");
            String expandLabel = Labels.t("seats.instructionsExpand", "지침 더 보기");
            String collapseLabel = Labels.t("seats.instructionsCollapse", "접기");
            HTMLElement toggle = add(row, "md-text-button", expandLabel);
            toggle.className = "seat-instructions-toggle";
            toggle.setAttribute("type", "button");
            toggle.setAttribute("aria-expanded", "false");
            toggle.addEventListener("click", ev -> {
                ev.stopPropagation();
                boolean clamped = val.classList.toggle("is-clamped");
                toggle.setAttribute("aria-expanded", clamped ? "false" : "true");
                toggle.textContent = clamped ? expandLabel : collapseLabel;
            });
        }
    }

    private void renderSeatCard(JSONObject payload, JSONObject row, JSONObject dossiers, String seatId, String seatZone, boolean canManage, boolean canOperate, boolean inDetail, boolean editRouteOpen) {
        String archId = str(row, "archetype_id");
        HTMLElement c = card(archId, seatId, seatZone);
        c.setAttribute("data-seat-card", seatId);
        if (inDetail) {
            c.classList.add("seat-detail-aside");
        } else {
            makeCardTitleClickable(c, () -> Host.go("/companions/" + com.google.gwt.http.client.URL.encodePathSegment(seatId)));
        }
        HTMLElement headEl = (HTMLElement) c.querySelector("header");
        if (headEl != null) {
            appendAgentStatusBadge(headEl, payload, seatId, "");
            if (canManage) {
                HTMLElement delSeatBtn = add(headEl, "md-icon-button", "");
                delSeatBtn.className = "delete-seat-btn";
                String delLabel = Labels.t("seats.delete", "에이전트 삭제");
                delSeatBtn.setAttribute("title", delLabel);
                delSeatBtn.setAttribute("aria-label", delLabel);
                Icons.inline(delSeatBtn, Icons.TRASH_CAN);
                delSeatBtn.addEventListener("click", evt -> {
                    evt.stopPropagation();
                    Host.deleteSeat(seatId, seatZone);
                });
            }
        }
        String curDel = str(row, "delegate");
        field(c, Labels.t("seats.s001", "에이전트 런타임"), curDel);
        String curModel = str(row, "model");
        renderSeatProviderAndModelFields(c, curDel, curModel);
        String folder = str(row, "folder");
        String repoLabel = str(row, "repo_id");
        if (!folder.isEmpty() && repoLabel.isEmpty()) repoLabel = str(row, "repo_root");
        if (!folder.isEmpty() && repoLabel.isEmpty()) repoLabel = Labels.t("seats.noRepository", "연결된 저장소 없음");
        field(c, Labels.t("seats.s004", "저장소"), repoLabel);
        HTMLElement secondaryMetaTarget = c;
        HTMLDetailsElement seatMetaDetails = null;
        if (!inDetail) {
            seatMetaDetails = (HTMLDetailsElement) DomGlobal.document.createElement("details");
            seatMetaDetails.className = "card-meta-details";
            add(seatMetaDetails, "summary", Labels.t("seats.metaDetails", "세부 설정 보기"));
            secondaryMetaTarget = add(seatMetaDetails, "div", "");
            secondaryMetaTarget.className = "card-meta-details-body";
        }
        if (!folder.isEmpty()) field(secondaryMetaTarget, Labels.t("seats.folder", "시작 폴더"), folder);
        else if ("secure".equals(seatZone)) field(secondaryMetaTarget, Labels.t("seats.startDir","작업 시작 위치 (저장소 기준)"), str(row,"start_dir").isEmpty()?".":str(row,"start_dir"));
        if (inDetail) {
            String cwd=str(obj(obj(payload,"seat_runtime_states"),seatId),"workdir");
            if (!cwd.isEmpty()) field(c, Labels.t("seats.currentDir","현재 실행 경로"),cwd);
        }
        List<String> seatReqCaps = new ArrayList<>();
        List<String> seatReqCapLabels = new ArrayList<>();
        for (JSONValue cv : values(row, "required_capabilities")) {
            if (cv.isString() != null && !cv.isString().stringValue().trim().isEmpty()) {
                String ck = cv.isString().stringValue().trim();
                seatReqCaps.add(ck);
                seatReqCapLabels.add(capabilityLabel(ck));
            }
        }
        if (!seatReqCapLabels.isEmpty()) {
            field(secondaryMetaTarget, Labels.t("seats.requiredCaps", "필수 능력"), String.join(", ", seatReqCapLabels));
        }
        String curResp = str(row, "responsibility");
        if (!curResp.isEmpty()) {
            fieldMarkdown(c, Labels.t("seats.responsibility", "담당 업무 (R&R)"), curResp);
        }
        String curInst = str(row, "instructions");
        if (!curInst.isEmpty()) {
            if (inDetail) {
                fieldMarkdown(c, Labels.t("seats.instructions", "행동 지침"), curInst);
            } else {
                renderSeatInstructionsPreview(c, curInst);
            }
        }
        List<String> curNamespaces = new ArrayList<>();
        for (JSONValue item : values(row, "allowed_namespaces")) {
            if (item.isString() != null) {
                String ns = item.isString().stringValue().trim();
                if (!ns.isEmpty()) {
                    curNamespaces.add(ns);
                    field(secondaryMetaTarget, Labels.t("seats.s005", "담당 범위"), ns);
                }
            }
        }
        if (seatMetaDetails != null && secondaryMetaTarget.childElementCount > 0) {
            c.appendChild(seatMetaDetails);
        }
        List<String> curConsultWritable = new ArrayList<>();
        for (JSONValue item : values(row, "consult_writable_paths")) {
            if (item.isString() != null) {
                String wp = item.isString().stringValue().trim();
                if (!wp.isEmpty()) {
                    curConsultWritable.add(wp);
                }
            }
        }
        if (!curConsultWritable.isEmpty()) {
            field(c, Labels.t("seats.consultWritablePaths", "읽기 전용 대화 쓰기 허용 경로"), String.join(", ", curConsultWritable));
        }

        final HTMLDetailsElement[] editBoxRef = new HTMLDetailsElement[]{null};
        if (canManage) {
            List<JSONValue> cfgPeers = values(payload, "configured_peers");
            if (!cfgPeers.isEmpty()) {
                HTMLElement pubBar = add(c, "div", "");
                pubBar.className = "seat-remote-publish-bar";
                add(pubBar, "span", Labels.t("seats.remotePublishTitle", "원격 노드 공개")).className = "seat-remote-publish-label";
                HTMLElement chipSet = add(pubBar, "md-chip-set", "");
                for (JSONValue pv : cfgPeers) {
                    JSONObject p = pv == null ? null : pv.isObject();
                    if (p == null) continue;
                    String peerId = str(p, "id");
                    if (peerId.isEmpty()) continue;
                    boolean isPublished = false;
                    for (JSONValue pubV : values(p, "publish")) {
                        JSONObject pubO = pubV == null ? null : pubV.isObject();
                        if (pubO != null && seatId.equals(str(pubO, "seat"))) {
                            isPublished = true;
                            break;
                        }
                    }
                    HTMLElement chip = add(chipSet, "md-filter-chip", "");
                    chip.className = "seat-remote-publish-chip";
                    chip.setAttribute("data-peer-id", peerId);
                    chip.setAttribute("label", peerId + " · " + (isPublished
                            ? Labels.t("seats.remotePublished", "원격 공개 중")
                            : Labels.t("seats.remotePrivate", "로컬 전용 (비공개)")));
                    if (isPublished) {
                        chip.setAttribute("selected", "");
                        Js.asPropertyMap(chip).set("selected", true);
                    }
                    final boolean curPublished = isPublished;
                    final String roleForPub = curResp.isEmpty() ? seatId : curResp;
                    chip.addEventListener("click", evt -> {
                        JSONObject bodyObj = new JSONObject();
                        JSONObject tog = new JSONObject();
                        tog.put("seat", new com.google.gwt.json.client.JSONString(seatId));
                        tog.put("enabled", com.google.gwt.json.client.JSONBoolean.getInstance(!curPublished));
                        tog.put("role", new com.google.gwt.json.client.JSONString(roleForPub));
                        tog.put("handoff", com.google.gwt.json.client.JSONBoolean.getInstance(true));
                        bodyObj.put("toggle_seat", tog);
                        Host.updatePeerPublish(peerId, bodyObj.toString(), rj -> {});
                    });
                }
            }
            boolean autoOpenEdit = inDetail && (editRouteOpen || seatId.equals(pendingEditSeatId));
            if (seatId.equals(pendingEditSeatId)) pendingEditSeatId = "";
            editBoxRef[0] = renderSeatSwitchBox(c, payload, seatId, archId, seatZone, str(row, "delegate"), str(row, "endpoint_profile"), str(row, "model"), str(row, "repo_id"), String.join(", ", curNamespaces), String.join(", ", curConsultWritable), str(row, "folder"), str(row, "start_dir"), curResp, curInst, seatReqCaps, inDetail, autoOpenEdit);
        }

        JSONObject dos = obj(dossiers, seatId);
        if (dos != null) {
            HTMLElement panel = add(c, "div", "");
            panel.className = "dossier-panel";
            add(panel, "h3", Labels.t("seats.s006", "업무 지침·기록"));
            JSONObject mat = obj(dos, "maturity");
            if (mat != null) {
                field(panel, Labels.t("seats.s009", "완료 케이스"), str(mat, "completed_cases") + Labels.t("seats.s010", "건 (정리 rev ") + str(dos, "dream_revision") + ")");
            }
            List<JSONValue> episodes = values(dos, "episodic_buffer");
            if (!episodes.isEmpty()) {
                field(panel, Labels.t("seats.s011", "작업 회고 대기"), episodes.size() + Labels.t("seats.s012", "건 대기"));
            }
            List<JSONValue> corrections = values(dos, "standing_corrections");
            List<JSONValue> principles = values(dos, "semantic_principles");
            if (!corrections.isEmpty() || !principles.isEmpty()) {
                HTMLElement list = add(panel, "md-list", "");
                list.className = "dossier-list";
                boolean first = true;
                for (JSONValue cv : corrections) {
                    JSONObject cor = cv.isObject();
                    if (cor == null) continue;
                    if (!first) add(list, "md-divider", "");
                    first = false;
                    String entryId = str(cor, "id"), rule = str(cor, "rule");
                    boolean pinned = "true".equals(str(cor, "pinned"));
                    HTMLElement item = add(list, "md-list-item", "");
                    item.className = "dossier-item";
                    Icons.slot(item, "start", pinned ? Icons.THUMBTACK : Icons.COMPASS_DRAFTING);
                    HTMLElement hl = add(item, "div", "");
                    hl.className = "dossier-item-md";
                    hl.setAttribute("slot", "headline");
                    renderMarkdown(hl, (pinned ? Labels.t("seats.s013", "[고정 규칙] ") : Labels.t("seats.s014", "[교정 규칙] ")) + rule);
                    if (canManage) {
                        HTMLElement delBtn = add(item, "md-text-button", Labels.t("seats.s015", "원칙 삭제"));
                        delBtn.setAttribute("slot", "end");
                        delBtn.className = "prune-btn";
                        Icons.slot(delBtn, "icon", Icons.TRASH_CAN);
                        delBtn.addEventListener("click", evt -> Host.prune(seatId, seatZone, entryId, rule));
                    }
                }
                for (JSONValue pv : principles) {
                    JSONObject prin = pv.isObject();
                    if (prin == null) continue;
                    if (!first) add(list, "md-divider", "");
                    first = false;
                    String entryId = str(prin, "id"), claim = str(prin, "claim");
                    HTMLElement item = add(list, "md-list-item", "");
                    item.className = "dossier-item";
                    Icons.slot(item, "start", Icons.LIGHTBULB);
                    HTMLElement hl = add(item, "div", "");
                    hl.className = "dossier-item-md";
                    hl.setAttribute("slot", "headline");
                    renderMarkdown(hl, "[" + str(prin, "applies_when") + "] " + claim);
                    List<JSONValue> evCases = values(prin, "evidence_cases");
                    if (!evCases.isEmpty()) {
                        StringBuilder sb = new StringBuilder();
                        for (JSONValue ev : evCases) {
                            if (ev.isString() != null) {
                                if (sb.length() > 0) sb.append(", ");
                                sb.append(ev.isString().stringValue());
                            }
                        }
                        if (sb.length() > 0) {
                            HTMLElement sup = add(item, "div", sb.toString());
                            sup.setAttribute("slot", "supporting-text");
                        }
                    }
                    if (canManage) {
                        HTMLElement delBtn = add(item, "md-text-button", Labels.t("seats.s015", "원칙 삭제"));
                        delBtn.setAttribute("slot", "end");
                        delBtn.className = "prune-btn";
                        Icons.slot(delBtn, "icon", Icons.TRASH_CAN);
                        delBtn.addEventListener("click", evt -> Host.prune(seatId, seatZone, entryId, claim));
                    }
                }
            }
        }
        if (canManage || canOperate) {
            HTMLElement foot = add(c, "footer", "");
            foot.className = "seat-card-footer";
            if (canManage) {
                HTMLElement editSeatBtn = actionWithIcon(foot, Labels.t("seats.edit", "에이전트 편집"), () -> {
                    if (!inDetail) {
                        Host.go("/companions/" + com.google.gwt.http.client.URL.encodePathSegment(seatId) + "/edit");
                        return;
                    }
                    if (editBoxRef[0] != null) {
                        editBoxRef[0].open = true;
                        editBoxRef[0].scrollIntoView();
                        elemental2.dom.Element idEl = editBoxRef[0].querySelector(".seat-switch-id");
                        if (idEl instanceof HTMLElement) ((HTMLElement) idEl).focus();
                    }
                }, false, Icons.GEARS, false);
                editSeatBtn.classList.add("edit-seat-btn");
            }
            if (canOperate) {
                HTMLElement dreamBtn = actionWithIcon(foot, Labels.t("seats.s030", "업무 기록 정리"),
                        () -> Host.dreamSeat(seatId, seatZone), false, Icons.LIGHTBULB, false);
                dreamBtn.classList.add("dream-seat-btn");
                String rtState = resolveSeatRuntimeState(payload, seatId, "");
                boolean seatBusy = "busy".equals(rtState) || "running".equals(rtState) || "working".equals(rtState) || "booting".equals(rtState);
                final HTMLElement[] restartBtnRef = new HTMLElement[1];
                HTMLElement restartBtn = actionWithIcon(foot, Labels.t("seats.restart", "재부팅"), () -> {
                    if (restartBtnRef[0] != null && restartBtnRef[0].hasAttribute("disabled")) return;
                    if (!seatBusy && restartBtnRef[0] != null) {
                        restartBtnRef[0].setAttribute("disabled", "");
                        DomGlobal.setTimeout(args -> {
                            if (restartBtnRef[0] != null) restartBtnRef[0].removeAttribute("disabled");
                        }, 2000);
                    }
                    Host.restartSeat(seatId, seatZone, seatBusy);
                }, false, Icons.ARROWS_ROTATE, false);
                restartBtnRef[0] = restartBtn;
                restartBtn.classList.add("restart-seat-btn");
                restartBtn.setAttribute("data-seat-restart", seatId);
            }
        }
    }

    private void renderProvisionSeatPanel(JSONObject payload) {
        HTMLDetailsElement panel = (HTMLDetailsElement) DomGlobal.document.createElement("details");
        panel.className = "flow-panel form-panel new-seat-panel";
        if (addOpen) panel.open = true;
        panel.addEventListener("toggle", evt -> addOpen = panel.open);

        HTMLElement sum = add(panel, "summary", "");
        sum.className = "form-summary";
        Icons.inline(sum, Icons.PLUS);
        add(sum, "span", Labels.t("seats.s018", "컴패니언 등록"));

        HTMLElement grid = add(panel, "div", "");
        grid.className = "form-grid";

        HTMLElement idInput = seatTextField(grid, "new-seat-id", Labels.t("seats.s019", "컴패니언 ID (예: billing-api)"), "billing-api", Icons.SERVER);

        boolean isEn = Labels.locale().startsWith("en");
        String titleKey = isEn ? "title_en" : "title_ko";
        String summaryKey = isEn ? "summary_en" : "summary_ko";

        HTMLElement templateSelect = (HTMLElement) DomGlobal.document.createElement("md-outlined-select");
        templateSelect.id = "new-seat-archetype";
        templateSelect.setAttribute("label", Labels.t("seats.s020", "작업 템플릿"));
        templateSelect.setAttribute("aria-label", Labels.t("seats.s020", "작업 템플릿"));
        Icons.slot(templateSelect, "leading-icon", Icons.COMPASS_DRAFTING);

        List<JSONValue> tmplValues = values(payload, "templates");
        String firstTemplateId = "";
        if (!tmplValues.isEmpty()) {
            for (JSONValue v : tmplValues) {
                JSONObject spec = v.isObject();
                if (spec == null) continue;
                String tid = str(spec, "id");
                if (tid.isEmpty()) continue;
                boolean sel = firstTemplateId.isEmpty();
                if (sel) firstTemplateId = tid;
                String tLabel = str(spec, titleKey);
                appendSeatOption(templateSelect, tid, tLabel.isEmpty() ? tid : tLabel, sel);
            }
        } else {
            firstTemplateId = "code-readwrite";
            appendSeatOption(templateSelect, "code-readwrite", "code-readwrite", true);
        }
        grid.appendChild(templateSelect);

        HTMLElement routeSelect = (HTMLElement) DomGlobal.document.createElement("md-outlined-select");
        routeSelect.id = "new-seat-route";
        routeSelect.setAttribute("label", Labels.t("seats.s022", "에이전트 런타임"));
        routeSelect.setAttribute("aria-label", Labels.t("seats.s022", "에이전트 런타임"));
        Icons.slot(routeSelect, "leading-icon", Icons.GEARS);
        grid.appendChild(routeSelect);

        ModelPicker modelPicker = new ModelPicker(grid, payload, "new-seat");

        HTMLElement locationSection = add(grid, "div", "");
        locationSection.id = "new-seat-location-mode";
        locationSection.className = "seat-location-mode form-span-full";
        HTMLElement modeHead = add(locationSection, "div", "");
        modeHead.className = "seat-location-mode-head";
        add(modeHead, "span", Labels.t("seats.locationModeLabel", "작업 위치 방식")).className = "seat-location-mode-label";
        HTMLElement modeChips = add(modeHead, "md-chip-set", "");
        modeChips.className = "seat-location-mode-chips";
        List<JSONValue> provReposList = values(payload, "repos");
        final boolean[] useRepoMode = new boolean[]{!provReposList.isEmpty()};
        HTMLElement repoModeChip = add(modeChips, "md-filter-chip", "");
        repoModeChip.id = "new-seat-mode-repo";
        repoModeChip.setAttribute("label", Labels.t("seats.locationModeRepo", "등록된 저장소"));
        repoModeChip.setAttribute("data-location-mode", "repo");
        HTMLElement folderModeChip = add(modeChips, "md-filter-chip", "");
        folderModeChip.id = "new-seat-mode-folder";
        folderModeChip.setAttribute("label", Labels.t("seats.locationModeFolder", "일반 로컬 폴더"));
        folderModeChip.setAttribute("data-location-mode", "folder");

        HTMLElement modeHint = add(locationSection, "div", "");
        modeHint.className = "seat-location-mode-hint";
        modeHint.setAttribute("aria-live", "polite");

        HTMLElement repoGroup = add(locationSection, "div", "");
        repoGroup.className = "seat-location-group seat-location-repo-fields form-grid";
        HTMLElement provRepoSelect = (HTMLElement) DomGlobal.document.createElement("md-outlined-select");
        provRepoSelect.id = "new-seat-repo";
        provRepoSelect.setAttribute("label", Labels.t("seats.s004", "저장소"));
        provRepoSelect.setAttribute("aria-label", Labels.t("seats.s004", "저장소"));
        Icons.slot(provRepoSelect, "leading-icon", Icons.CODE_BRANCH);
        appendSeatOption(provRepoSelect, "", Labels.t("seats.defaultRepo", "기본 저장소"), provReposList.isEmpty());
        boolean firstProvRepo = true;
        for (JSONValue rv : provReposList) {
            String rid = rv.isString() != null ? rv.isString().stringValue() : (rv.isObject() != null ? str(rv.isObject(), "id") : "");
            if (!rid.isEmpty()) {
                appendSeatOption(provRepoSelect, rid, rid, firstProvRepo);
                firstProvRepo = false;
            }
        }
        repoGroup.appendChild(provRepoSelect);
        HTMLElement provRepoStartDir = seatTextField(repoGroup, "new-seat-repo-start-dir", Labels.t("seats.startDir", "작업 시작 위치 (저장소 기준)"), "services/orders", Icons.FOLDER_OPEN);

        HTMLElement folderGroup = add(locationSection, "div", "");
        folderGroup.className = "seat-location-group seat-location-folder-fields form-grid";
        HTMLElement startDir = seatTextField(folderGroup, "new-seat-start-dir", Labels.t("seats.folder", "시작 폴더"), "~/projects/…", Icons.FOLDER_OPEN);
        HTMLElement repoHint = add(folderGroup, "div", "");
        repoHint.id = "new-seat-repository";
        repoHint.className = "panel-sub";
        repoHint.setAttribute("aria-live", "polite");
        String emptyFolder = Labels.t("seats.privateFolder", "에이전트 전용 폴더 사용");
        repoHint.textContent = emptyFolder;
        startDir.addEventListener("input", event -> {
            String path = fieldValue(startDir).trim();
            repoHint.textContent = path.isEmpty() ? emptyFolder : Labels.t("seats.checkFolder", "저장소 확인 중…");
            if (path.isEmpty()) return;
            DomGlobal.setTimeout(ignored -> {
                if (!path.equals(fieldValue(startDir).trim())) return;
                Host.inspectSeatFolder(path, label -> {
                    if (path.equals(fieldValue(startDir).trim())) repoHint.textContent = label;
                });
            }, 250);
        });

        Runnable syncProvLocationMode = () -> {
            boolean repoActive = useRepoMode[0];
            setChipSelected(repoModeChip, repoActive);
            setChipSelected(folderModeChip, !repoActive);
            if (repoActive) {
                repoGroup.removeAttribute("hidden");
                folderGroup.setAttribute("hidden", "");
                modeHint.textContent = Labels.t("seats.locationModeRepoHint", "등록된 저장소 기준 격리 워크트리·PR 자동화·원격 핸드오프를 지원합니다.");
            } else {
                repoGroup.setAttribute("hidden", "");
                folderGroup.removeAttribute("hidden");
                modeHint.textContent = Labels.t("seats.locationModeFolderHint", "일반 로컬 폴더에서 작업합니다. 저장소와 폴더는 동시에 지정할 수 없습니다.");
            }
        };
        repoModeChip.addEventListener("click", e -> { useRepoMode[0] = true; syncProvLocationMode.run(); });
        folderModeChip.addEventListener("click", e -> { useRepoMode[0] = false; syncProvLocationMode.run(); });
        syncProvLocationMode.run();

        HTMLElement capChipsWrap = add(grid, "div", "");
        capChipsWrap.id = "new-seat-capabilities";
        capChipsWrap.className = "seat-capability-chips form-span-full";

        HTMLElement capHint = add(grid, "div", "");
        capHint.id = "new-seat-capability-hint";
        capHint.className = "seat-capability-hint form-span-full";
        capHint.setAttribute("role", "status");

        HTMLElement nsInput = seatTextField(grid, "new-seat-ns", Labels.t("seats.s025", "담당 산출물 범위 (쉼표 구분)"), "services/**", Icons.FOLDER_OPEN);
        nsInput.classList.add("form-span-full");
        setFieldValue(nsInput, "services/**");

        HTMLElement consultWritableInput = seatTextField(
                grid,
                "new-seat-consult-writable-paths",
                Labels.t("seats.consultWritablePaths", "읽기 전용 대화 쓰기 허용 경로"),
                Labels.t("seats.consultWritablePathsPlaceholder", "예: docs/drafts, .cache/notes (쉼표 구분, 비-보호 상대 경로만 허용)"),
                Icons.FOLDER_OPEN
        );
        consultWritableInput.classList.add("form-span-full");
        consultWritableInput.setAttribute("supporting-text", Labels.t("seats.consultWritablePathsHint", "독(consult) 대화 중 에이전트 플러그인 메모리 저장용 상대 경로만 허용합니다. .git, .github, GEMINI.md 등 보호 경로와 .. 탈출은 차단됩니다."));

        HTMLElement respInput = seatTextField(grid, "new-seat-responsibility", Labels.t("seats.responsibilityRequired", "담당 업무 (R&R, 필수)"), Labels.t("seats.responsibilityPlaceholder", "예: 백엔드 API 설계, 릴리즈 검증, 프론트엔드 UI"), Icons.USERS);
        respInput.classList.add("form-span-full");
        respInput.setAttribute("type", "textarea");
        respInput.setAttribute("rows", "3");
        respInput.setAttribute("maxlength", "4000");

        HTMLElement instructions = seatTextField(grid, "new-seat-instructions", Labels.t("seats.instructions", "행동 지침"), "", Icons.FILE_LINES);
        instructions.classList.add("form-span-full");
        instructions.setAttribute("type", "textarea");
        instructions.setAttribute("rows", "3");
        instructions.setAttribute("maxlength", "4000");

        Set<String> selectedCaps = new LinkedHashSet<>();
        List<JSONObject> matches = new ArrayList<>();
        HTMLElement actions = add(panel, "div", "");
        actions.className = "form-actions";
        HTMLElement submit = actionWithIcon(actions, Labels.t("seats.s026", "컴패니언 등록"), () -> {
            String sid = fieldValue(idInput).trim();
            String ns = fieldValue(nsInput).trim();
            String resp = fieldValue(respInput).trim();
            if (sid.isEmpty()) { idInput.focus(); return; }
            if (ns.isEmpty()) { nsInput.focus(); return; }
            if (resp.isEmpty()) { respInput.focus(); return; }
            if (matches.isEmpty()) return;
            int routeIdx = 0;
            try {
                routeIdx = Integer.parseInt(fieldValue(routeSelect).trim());
            } catch (NumberFormatException ignored) {}
            if (routeIdx < 0 || routeIdx >= matches.size()) routeIdx = 0;
            JSONObject choice = matches.get(routeIdx);
            String chosenZone = str(choice, "zone");

            String reqCapsCsv = String.join(",", selectedCaps);
            boolean secureChoice = "secure".equals(chosenZone);
            String chosenRepoId = (secureChoice && useRepoMode[0]) ? fieldValue(provRepoSelect).trim() : "";
            String chosenStartDir = (secureChoice && useRepoMode[0]) ? fieldValue(provRepoStartDir).trim() : "";
            String chosenFolder = (secureChoice && !useRepoMode[0]) ? fieldValue(startDir).trim() : "";
            addOpen = false;
            Host.provisionSeat(
                    sid,
                    fieldValue(templateSelect),
                    chosenZone,
                    str(choice, "delegate"),
                    "",
                    modelPicker.selectedModelValue(),
                    ns,
                    fieldValue(instructions),
                    chosenRepoId,
                    reqCapsCsv,
                    fieldValue(respInput),
                    chosenStartDir,
                    chosenFolder,
                    fieldValue(consultWritableInput)
            );
        }, true, Icons.PLUS, false);
        submit.id = "submit-new-seat";

        final String defaultFirstTemplate = firstTemplateId;
        final Runnable[] refreshRoutesRef = new Runnable[]{null};
        Runnable rebuildCapabilityChips = () -> {
            String id = fieldValue(templateSelect).trim();
            if (id.isEmpty()) id = defaultFirstTemplate;
            while (capChipsWrap.firstChild != null) capChipsWrap.removeChild(capChipsWrap.firstChild);
            List<String> optionalCaps = new ArrayList<>();
            for (JSONValue value : values(payload, "templates")) {
                JSONObject spec = value.isObject();
                if (spec == null || !id.equals(str(spec, "id"))) continue;
                String defNs = str(spec, "default_namespace");
                if (!defNs.isEmpty()) setFieldValue(nsInput, defNs);
                for (JSONValue cap : values(spec, "optional_capabilities")) {
                    if (cap.isString() != null && !cap.isString().stringValue().trim().isEmpty()) {
                        optionalCaps.add(cap.isString().stringValue().trim());
                    }
                }
            }
            selectedCaps.retainAll(optionalCaps);
            if (optionalCaps.isEmpty()) {
                capChipsWrap.setAttribute("hidden", "");
                return;
            }
            capChipsWrap.removeAttribute("hidden");
            HTMLElement lbl = add(capChipsWrap, "span", Labels.t("seats.requiredCaps", "필수 능력") + ":");
            lbl.className = "cap-chips-label";
            for (String capKey : optionalCaps) {
                HTMLElement chip = add(capChipsWrap, "md-filter-chip", "");
                chip.setAttribute("label", capabilityLabel(capKey));
                chip.setAttribute("data-capability", capKey);
                if (selectedCaps.contains(capKey)) {
                    chip.setAttribute("selected", "");
                    Js.asPropertyMap(chip).set("selected", true);
                }
                chip.addEventListener("click", e -> {
                    boolean sel = Boolean.TRUE.equals(Js.asPropertyMap(chip).get("selected"));
                    if (sel) selectedCaps.add(capKey);
                    else selectedCaps.remove(capKey);
                    if (refreshRoutesRef[0] != null) refreshRoutesRef[0].run();
                });
            }
        };

        Runnable refreshRoutes = () -> {
            String id = fieldValue(templateSelect).trim();
            if (id.isEmpty()) id = defaultFirstTemplate;
            matches.clear();
            while (routeSelect.firstChild != null) routeSelect.removeChild(routeSelect.firstChild);
            Icons.slot(routeSelect, "leading-icon", Icons.GEARS);

            String summaryText = "";
            String targetDefaultZone = "secure";
            for (JSONValue value : values(payload, "templates")) {
                JSONObject spec = value.isObject();
                if (spec == null || !id.equals(str(spec, "id"))) continue;
                summaryText = str(spec, summaryKey);
                if (!str(spec, "default_zone").isEmpty()) targetDefaultZone = str(spec, "default_zone");
            }

            List<JSONValue> routePool = values(payload, "native_routes");
            if (routePool.isEmpty()) {
                routePool = values(payload, "template_routes");
            }
            Set<String> seenDelZone = new LinkedHashSet<>();
            for (JSONValue v : routePool) {
                JSONObject r = v.isObject();
                if (r == null || !id.equals(str(r, "template"))) continue;
                if (!routeSupportsAll(r, selectedCaps)) continue;
                String del = str(r, "delegate");
                String zn = str(r, "zone");
                if (del.isEmpty() || !seenDelZone.add(del + "|" + zn)) continue;
                int idx = matches.size();
                appendSeatOption(routeSelect, String.valueOf(idx), del, idx == 0);
                matches.add(r);
            }
            if (!matches.isEmpty()) {
                setFieldValue(routeSelect, "0");
                String firstZone = str(matches.get(0), "zone");
                if ("secure".equals(firstZone)) locationSection.removeAttribute("hidden");
                else locationSection.setAttribute("hidden", "");
                modelPicker.bindDelegate(str(matches.get(0), "delegate"), "");
                capHint.removeAttribute("data-tone");
                capHint.textContent = summaryText;
                submit.removeAttribute("disabled");
            } else {
                locationSection.setAttribute("hidden", "");
                modelPicker.bindDelegate("", "");
                capHint.setAttribute("data-tone", "warn");
                String missingReason = diagnoseMissingRouteReason(payload, targetDefaultZone, selectedCaps);
                capHint.textContent = summaryText.isEmpty() ? missingReason : (summaryText + " — " + missingReason);
                submit.setAttribute("disabled", "");
            }
        };
        refreshRoutesRef[0] = refreshRoutes;

        templateSelect.addEventListener("change", e -> {
            rebuildCapabilityChips.run();
            refreshRoutes.run();
        });
        routeSelect.addEventListener("change", e -> {
            int idx = 0;
            try { idx = Integer.parseInt(fieldValue(routeSelect).trim()); } catch (NumberFormatException ignored) {}
            if (idx >= 0 && idx < matches.size()) {
                if ("secure".equals(str(matches.get(idx), "zone"))) locationSection.removeAttribute("hidden");
                else locationSection.setAttribute("hidden", "");
                modelPicker.bindDelegate(str(matches.get(idx), "delegate"), "");
            } else {
                locationSection.setAttribute("hidden", "");
                modelPicker.bindDelegate("", "");
            }
        });
        rebuildCapabilityChips.run();
        refreshRoutes.run();
        root().appendChild(panel);
    }

    private void renderDirectSeatConsolePanel(JSONObject payload, String detailSeatId, String[] targetSeatBucket, Runnable[] focusSeatOut) {
        List<JSONObject> seatRows = new ArrayList<>();
        List<String> seatIds = new ArrayList<>();
        for (JSONValue v : values(payload, "seats")) {
            JSONObject r = v.isObject();
            if (r == null || str(r, "seat_id").isEmpty()) continue;
            seatRows.add(r);
            seatIds.add(str(r, "seat_id"));
        }
        if (seatRows.isEmpty()) return;
        if (detailSeatId != null && !detailSeatId.isEmpty() && seatIds.contains(detailSeatId)) {
            activeAskSeat = detailSeatId;
        } else if (activeAskSeat.isEmpty() || !seatIds.contains(activeAskSeat)) {
            activeAskSeat = seatIds.get(0);
        }
        if (!activeAskSeat.equals(lastInitializedSeat)) {
            lastInitializedSeat = activeAskSeat;
            List<SessionSuggestBox.SessionItem> initItems = SessionSuggestBox.parseSeatItems(consolePayload, activeAskSeat, null);
            activeAskSession = SessionSuggestBox.resolvePreferredSession(consolePayload, activeAskSeat, initItems);
        }
        if (activeAskSession == null || activeAskSession.trim().isEmpty()) {
            activeAskSession = "default";
        }

        Map<String, HTMLElement> rows = new HashMap<>();
        List<String> displayedTabs = new ArrayList<>();

        HTMLDetailsElement panel = (HTMLDetailsElement) DomGlobal.document.createElement("details");
        panel.className = "flow-panel form-panel seat-console-panel";
        if (detailSeatId != null && !detailSeatId.isEmpty()) {
            panel.setAttribute("data-seat-detail", detailSeatId);
            panel.open = true;
        } else if (askOpen) {
            panel.open = true;
        }

        boolean lockedToSeat = detailSeatId != null && !detailSeatId.isEmpty();
        HTMLElement sum = add(panel, "summary", "");
        sum.className = "form-summary";
        Icons.inline(sum, Icons.COMMENT_QUESTION);
        String titleText = lockedToSeat
                ? (detailSeatId + " / " + Labels.t("seats.s031", "컴패니언에게 질문 및 사전 브리핑 (멀티세션 지원)"))
                : Labels.t("seats.s031", "컴패니언에게 질문 및 사전 브리핑 (멀티세션 지원)");
        add(sum, "span", titleText);

        HTMLElement grid = add(panel, "div", "");
        grid.className = "form-grid";

        HTMLElement seatSelect = (HTMLElement) DomGlobal.document.createElement("md-outlined-select");
        seatSelect.id = "ask-seat-select";
        seatSelect.setAttribute("label", Labels.t("seats.s032", "질문할 컴패니언"));
        Icons.slot(seatSelect, "leading-icon", Icons.USERS);
        for (JSONObject r : seatRows) {
            String sid = str(r, "seat_id");
            String label = sid + " (" + str(r, "archetype_id") + " / " + str(r, "delegate") + " / " + str(r, "zone") + ")";
            appendSeatOption(seatSelect, sid, label, sid.equals(activeAskSeat));
        }
        if (lockedToSeat) {
            seatSelect.setAttribute("hidden", "");
        }
        grid.appendChild(seatSelect);

        HTMLElement recentSessionSelect = (HTMLElement) DomGlobal.document.createElement("md-outlined-select");
        recentSessionSelect.id = "ask-seat-recent-session-select";
        recentSessionSelect.setAttribute("label", Labels.t("seats.recentSessions", "최근 세션 바로 선택"));
        recentSessionSelect.setAttribute("aria-label", Labels.t("seats.recentSessions", "최근 세션 바로 선택"));
        Icons.slot(recentSessionSelect, "leading-icon", Icons.CLOCK);
        recentSessionSelect.setAttribute("hidden", "");
        grid.appendChild(recentSessionSelect);

        HTMLElement sessionInput = (HTMLElement) DomGlobal.document.createElement("md-outlined-text-field");
        sessionInput.id = "ask-seat-session";
        sessionInput.setAttribute("label", Labels.t("seats.s047", "새 세션 ID"));
        sessionInput.setAttribute("aria-label", Labels.t("seats.s047", "새 세션 ID"));
        sessionInput.setAttribute("placeholder", "s-2");
        Icons.slot(sessionInput, "leading-icon", Icons.CODE_BRANCH);
        setFieldValue(sessionInput, activeAskSession);
        sessionInput.setAttribute("hidden", "");

        final Runnable[] redrawTranscript = new Runnable[]{null};
        SessionSuggestBox sessionBox = new SessionSuggestBox(
                grid,
                "ask-seat-session-select",
                "",
                Labels.t("seats.s045", "대화 세션 선택"),
                sessionInput,
                picked -> {
                    activeAskSession = picked;
                    if (redrawTranscript[0] != null) redrawTranscript[0].run();
                }
        );
        final String[] lastRecentSelectSig = {""};
        recentSessionSelect.addEventListener("change", evt -> {
            String picked = fieldValue(recentSessionSelect).trim();
            if ("__custom__".equals(picked)) {
                sessionBox.startNewSession();
                sessionInput.removeAttribute("hidden");
                sessionInput.focus();
                return;
            }
            if (!picked.isEmpty()) {
                sessionBox.selectExisting(picked);
                activeAskSession = picked;
                sessionInput.setAttribute("hidden", "");
                if (redrawTranscript[0] != null) redrawTranscript[0].run();
            }
        });
        grid.appendChild(sessionInput);

        HTMLElement tabBar = add(panel, "div", "");
        tabBar.className = "session-tab-bar";
        tabBar.setAttribute("role", "tablist");
        tabBar.setAttribute("aria-label", Labels.t("seats.s045", "대화 세션 선택"));

        HTMLElement thread = add(panel, "div", "");
        thread.id = "seat-console-thread";
        thread.className = "inquiry-thread chat-viewport";

        HTMLElement composer = add(panel, "div", "");
        composer.className = "chat-composer";

        HTMLElement qInput = (HTMLElement) DomGlobal.document.createElement("md-outlined-text-field");
        qInput.id = "ask-seat-question";
        qInput.className = "form-span-full agent-prompt-textarea";
        qInput.setAttribute("type", "textarea");
        qInput.setAttribute("rows", "3");
        qInput.setAttribute("label", Labels.t("seats.s034", "에이전트에게 보낼 메시지 또는 질문"));
        qInput.setAttribute("aria-label", Labels.t("seats.s034", "에이전트에게 보낼 메시지 또는 질문"));
        qInput.setAttribute("placeholder", Labels.t("seats.s035", "예: 현재 담당 서비스의 핵심 제약사항과 주의할 부작용을 알려줘"));
        composer.appendChild(qInput);
        qInput.setAttribute("aria-keyshortcuts", "Enter Alt+Enter");

        HTMLElement actions = add(composer, "div", "");
        actions.className = "form-actions chat-composer-actions";

        java.util.function.Consumer<String[]> dispatchSeatQuestion = args -> {
            final String reqSeat = args[0];
            final String reqSess = args[1];
            final String q = args[2];
            final String pKey = reqSeat + "\n" + reqSess;
            if (pendingQuestions.containsKey(pKey)) return;
            failedQuestions.remove(pKey);
            failedErrors.remove(pKey);
            activeAskSeat = reqSeat;
            lastInitializedSeat = reqSeat;
            activeAskSession = reqSess;
            sessionBox.selectExisting(reqSess);
            askOpen = true;
            panel.open = true;
            pendingBaseTurnCounts.put(pKey, countNonResumeTurns(obj(consolePayload, "inquiries"), reqSeat, reqSess));
            pendingQuestions.put(pKey, q);
            redrawTranscript[0].run();
            Host.askSeat(reqSeat, reqSess, q, resJson -> {
                pendingQuestions.remove(pKey);
                pendingBaseTurnCounts.remove(pKey);
                JSONObject parsed = parse(resJson);
                String errMsg = str(parsed, "__nerv_error");
                boolean failed = resJson == null || resJson.trim().isEmpty() || !errMsg.isEmpty();
                if (failed) {
                    failedQuestions.put(pKey, q);
                    failedErrors.put(pKey, errMsg);
                } else {
                    failedQuestions.remove(pKey);
                    failedErrors.remove(pKey);
                }
                if (activeRedrawTranscript != null) {
                    activeRedrawTranscript.run();
                }
            });
        };

        Runnable sendMessage = () -> {
            String sid = fieldValue(seatSelect).trim();
            String sess = sessionBox.currentSession();
            String q = fieldValue(qInput).trim();
            if (sid.isEmpty()) sid = activeAskSeat;
            if (sess.isEmpty()) sess = "default";
            if (pendingQuestions.containsKey(sid + "\n" + sess)) return;
            if (q.isEmpty()) { qInput.focus(); return; }
            setFieldValue(qInput, "");
            dispatchSeatQuestion.accept(new String[]{sid, sess, q});
        };
        qInput.addEventListener("keydown", evt -> {
            KeyboardEvent ke = Js.uncheckedCast(evt);
            if (!"Enter".equals(ke.key) || ke.isComposing || Integer.valueOf(229).equals(Js.asPropertyMap(ke).get("keyCode"))) return;
            if (ke.altKey) {
                HTMLTextAreaElement editor = Js.uncheckedCast(ke.composedPath().getAt(0));
                if (!"TEXTAREA".equals(editor.tagName)) return;
                evt.preventDefault();
                editor.setRangeText("\n", editor.selectionStart, editor.selectionEnd, "end");
                setFieldValue(qInput, editor.value);
            } else {
                evt.preventDefault();
                if (!ke.repeat) sendMessage.run();
            }
        });
        HTMLElement submitAskBtn = actionWithIcon(actions, Labels.t("seats.s036", "질문 보내기"), sendMessage, true, Icons.PAPER_PLANE, false);
        submitAskBtn.id = "submit-seat-ask";

        panel.addEventListener("toggle", evt -> {
            askOpen = panel.open;
            if (panel.open) {
                DomGlobal.requestAnimationFrame(ts -> thread.scrollTop = thread.scrollHeight);
            }
        });

        redrawTranscript[0] = () -> {
            JSONObject inquiriesMap = obj(consolePayload, "inquiries");
            boolean followTail = thread.scrollHeight - thread.clientHeight - thread.scrollTop <= 4;

            List<JSONValue> seatTurns = inquiriesMap == null ? new ArrayList<>() : values(inquiriesMap, activeAskSeat);
            Set<String> extraSessions = new LinkedHashSet<>();
            for (JSONValue tv : seatTurns) {
                JSONObject to = tv.isObject();
                if (to != null && !str(to, "session_id").isEmpty()) {
                    extraSessions.add(str(to, "session_id"));
                }
            }
            if (!sessionBox.isCreatingNew() && !activeAskSession.isEmpty()) {
                extraSessions.add(activeAskSession);
            }

            Set<String> residentIds = new LinkedHashSet<>();
            JSONObject residentMap = obj(consolePayload, "resident_sessions");
            if (residentMap != null) {
                for (JSONValue id : values(residentMap, activeAskSeat)) {
                    if (id.isString() != null) residentIds.add(id.isString().stringValue());
                }
            }
            extraSessions.addAll(residentIds);
            List<SessionSuggestBox.SessionItem> items = SessionSuggestBox.parseSeatItems(consolePayload, activeAskSeat, extraSessions);
            String prefSess = SessionSuggestBox.resolvePreferredSession(consolePayload, activeAskSeat, items);
            sessionBox.updateItems(activeAskSeat, items, prefSess, activeAskSession);

            // Sync quick recent-session md-outlined-select dropdown (CASE-NERV-397)
            if (items.isEmpty()) {
                recentSessionSelect.setAttribute("hidden", "");
            } else {
                recentSessionSelect.removeAttribute("hidden");
                String curSelectVal = sessionBox.isCreatingNew() ? "__custom__" : activeAskSession;
                StringBuilder sigBuf = new StringBuilder(activeAskSeat).append('|').append(curSelectVal);
                for (SessionSuggestBox.SessionItem item : items) {
                    sigBuf.append('|').append(item.sessionId).append(':').append(SessionSuggestBox.displayLabel(item)).append(':').append(item.source);
                }
                String nextSig = sigBuf.toString();
                if (!nextSig.equals(lastRecentSelectSig[0])) {
                    lastRecentSelectSig[0] = nextSig;
                    recentSessionSelect.textContent = "";
                    for (SessionSuggestBox.SessionItem item : items) {
                        String optLabel = SessionSuggestBox.displayLabel(item);
                        if (item.source != null && !item.source.isEmpty() && !"nerv".equals(item.source)) {
                            optLabel = "[" + item.source + "] " + optLabel;
                        }
                        appendSeatOption(recentSessionSelect, item.sessionId, optLabel, !sessionBox.isCreatingNew() && item.sessionId.equals(activeAskSession));
                    }
                    appendSeatOption(recentSessionSelect, "__custom__", Labels.t("seats.customSessionOption", "직접 세션 ID 입력..."), sessionBox.isCreatingNew());
                }
            }

            List<String> tabState = new ArrayList<>();
            tabState.add(activeAskSeat);
            tabState.add(activeAskSession);
            tabState.add(String.valueOf(sessionBox.isCreatingNew()));
            List<SessionSuggestBox.SessionItem> residentItems = new ArrayList<>();
            for (SessionSuggestBox.SessionItem item : items) {
                if (!residentIds.contains(item.sessionId)) continue;
                residentItems.add(item);
                tabState.add(item.sessionId);
                tabState.add(SessionSuggestBox.displayLabel(item));
                tabState.add(resolveSeatRuntimeState(consolePayload, activeAskSeat, item.sessionId));
            }
            if (!tabState.equals(displayedTabs)) {
                displayedTabs.clear();
                displayedTabs.addAll(tabState);
                tabBar.textContent = "";
                for (SessionSuggestBox.SessionItem sItem : residentItems) {
                    final String sName = sItem.sessionId;
                    boolean isActiveTab = !sessionBox.isCreatingNew() && sName.equals(activeAskSession);
                    String tabRuntimeState = resolveSeatRuntimeState(consolePayload, activeAskSeat, sName);
                    HTMLElement tab = add(tabBar, "button", "");
                    tab.setAttribute("type", "button");
                    tab.setAttribute("role", "tab");
                    tab.className = "session-tab";
                    tab.setAttribute("data-session-chip", sName);
                    tab.setAttribute("data-runtime-state", tabRuntimeState);
                    tab.setAttribute("aria-selected", isActiveTab ? "true" : "false");
                    if (isActiveTab) tab.setAttribute("data-active", "true");
                    tab.title = sName + " (" + agentRuntimeLabel(tabRuntimeState) + ")";
                    HTMLElement dot = add(tab, "span", "");
                    dot.className = "agent-runtime-dot";
                    dot.setAttribute("aria-hidden", "true");
                    String tabLabel = SessionSuggestBox.displayLabel(sItem);
                    add(tab, "span", tabLabel).className = "session-tab-label";
                    tab.addEventListener("click", evt -> {
                        sessionBox.selectExisting(sName);
                        activeAskSession = sName;
                        redrawTranscript[0].run();
                    });
                }
                HTMLElement newSessTab = add(tabBar, "button", "");
                newSessTab.id = "new-seat-session-chip";
                newSessTab.setAttribute("type", "button");
                newSessTab.setAttribute("role", "tab");
                newSessTab.className = "session-tab session-tab-new";
                newSessTab.setAttribute("aria-selected", sessionBox.isCreatingNew() ? "true" : "false");
                if (sessionBox.isCreatingNew()) newSessTab.setAttribute("data-active", "true");
                Icons.inline(newSessTab, Icons.PLUS);
                add(newSessTab, "span", Labels.t("session.newTab", "새 세션")).className = "session-tab-label";
                newSessTab.addEventListener("click", evt -> sessionBox.startNewSession());
            }

            List<JSONObject> turnsToRender = new ArrayList<>();
            String resumeKey = activeAskSeat + "\n" + activeAskSession;
            List<JSONObject> cachedResume = loadedResumeTurns.get(resumeKey);
            if (cachedResume != null && !cachedResume.isEmpty()) {
                turnsToRender.addAll(cachedResume);
            }
            String pendingQ = pendingQuestions.get(resumeKey);
            int base = pendingBaseTurnCounts.getOrDefault(resumeKey, Integer.MAX_VALUE);
            JSONObject confirmed = null;
            int nonResumeCount = 0;
            for (JSONValue tv : seatTurns) {
                JSONObject inq = tv.isObject();
                if (inq == null) continue;
                if (str(inq, "inquiry_id").startsWith("resume_")) continue;
                String sessId = str(inq, "session_id");
                if (sessId.isEmpty()) sessId = "default";
                if (sessId.equals(activeAskSession)) {
                    turnsToRender.add(inq);
                    if (!"case_work".equals(str(inq, "source"))) {
                        if (nonResumeCount >= base && pendingQ != null && pendingQ.equals(str(inq, "question"))) confirmed = inq;
                        nonResumeCount++;
                    }
                }
            }
            if (pendingQ == null) submitAskBtn.removeAttribute("disabled");
            else submitAskBtn.setAttribute("disabled", "");
            if (confirmed != null) pendingQ = null;
            if (!sessionBox.isCreatingNew() && !"default".equals(activeAskSession) && !fetchedResumeKeys.contains(resumeKey)) {
                fetchedResumeKeys.add(resumeKey);
                final String reqSeat = activeAskSeat;
                final String reqSess = activeAskSession;
                Host.loadSeatSessionTranscript(reqSeat, reqSess, rawJson -> {
                    JSONObject rep = parse(rawJson);
                    List<JSONObject> resumePrefix = new ArrayList<>();
                    for (JSONValue rv : values(rep, "turns")) {
                        JSONObject turnObj = rv.isObject();
                        if (turnObj != null && str(turnObj, "inquiry_id").startsWith("resume_")) {
                            resumePrefix.add(turnObj);
                        }
                    }
                    loadedResumeTurns.put(reqSeat + "\n" + reqSess, resumePrefix);
                    if (!resumePrefix.isEmpty() && reqSeat.equals(activeAskSeat) && reqSess.equals(activeAskSession)) {
                        activeRedrawTranscript.run();
                    }
                });
            }

            Map<String, HTMLElement> next = new HashMap<>();
            List<HTMLElement> order = new ArrayList<>();
            String pendingKey = resumeKey + "\npending";
            boolean sessionChanged = !resumeKey.equals(thread.getAttribute("data-session"));
            if (sessionChanged) thread.setAttribute("data-session", resumeKey);
            for (JSONObject inq : turnsToRender) {
                String sessId = str(inq, "session_id");
                if (sessId.isEmpty()) sessId = activeAskSession;
                String id = str(inq, "inquiry_id");
                String key = resumeKey + "\nturn:" + (id.isEmpty() ? "#" + order.size() : id);
                String signature = inq.toString();
                HTMLElement turn = rows.get(key);
                if (turn != null && signature.equals(Js.asPropertyMap(turn).get("turnSignature"))) {
                    next.put(key, turn);
                    order.add(turn);
                    continue;
                }
                turn = inq == confirmed ? rows.remove(pendingKey) : null;
                if (turn == null) {
                    turn = add(thread, "div", "");
                    addUserBubble(turn, sessId, str(inq, "question"));
                } else {
                    turn.querySelector(".chat-pending-status").remove();
                    turn.removeAttribute("data-pending");
                }
                Js.asPropertyMap(turn).set("turnSignature", signature);
                next.put(key, turn);
                order.add(turn);
                String src = str(inq, "source");
                boolean isLive = "delegate_consult".equals(src);
                boolean isAlert = "security_alert".equals(src);
                turn.className = "inquiry-turn chat-exchange";
                turn.setAttribute("data-source", src.isEmpty() ? "dossier_brief" : src);

                HTMLElement agentBubble = add(turn, "div", "");
                agentBubble.className = "chat-bubble chat-bubble-agent";
                HTMLElement agentHead = add(agentBubble, "div", "");
                agentHead.className = "inquiry-meta chat-agent-head";
                String delLabel = str(inq, "delegate");
                String speakerText = delLabel.isEmpty() ? activeAskSeat : (activeAskSeat + " (" + delLabel + ")");
                add(agentHead, "span", speakerText).className = "inquiry-speaker";

                String bText = isAlert ? Labels.t("seats.s042", "보안 경보 - 응답 폐기")
                        : (isLive ? Labels.t("seats.s040", "에이전트 답변") : Labels.t("seats.s041", "에이전트 응답 없음"));
                if ("case_work".equals(src)) bText = str(inq, "case_id") + " / " + str(inq, "status");
                String bTone = isAlert ? "error" : (isLive ? "active" : "neutral");
                add(agentHead, "small", bText).setAttribute("data-tone", bTone);

                String errMsg = str(inq, "error");
                if (!errMsg.isEmpty()) {
                    add(agentBubble, "div", errMsg).className = "inquiry-err";
                }
                List<String> toolLines = new ArrayList<>();
                for (JSONValue tv : values(inq, "tool_calls")) {
                    if (tv.isString() != null && !tv.isString().stringValue().trim().isEmpty()) {
                        toolLines.add(tv.isString().stringValue().trim());
                    }
                }
                if (!toolLines.isEmpty()) {
                    HTMLElement toolsWrap = add(agentBubble, "div", "");
                    toolsWrap.className = "chat-tool-calls";
                    renderCollapsibleToolCalls(toolsWrap, toolLines);
                }
                HTMLElement aEl = add(agentBubble, "div", "");
                aEl.className = "inquiry-a";
                renderMarkdown(aEl, str(inq, "answer"));
            }
            if (pendingQ != null) {
                HTMLElement pendingTurn = rows.get(pendingKey);
                if (pendingTurn == null) {
                    pendingTurn = add(thread, "div", "");
                    pendingTurn.className = "chat-exchange chat-exchange-pending";
                    pendingTurn.setAttribute("data-pending", "true");
                    HTMLElement userBubble = addUserBubble(pendingTurn, activeAskSession, pendingQ);
                    HTMLElement pendingStatus = add(userBubble, "div", "");
                    pendingStatus.className = "chat-pending-status";
                    pendingStatus.setAttribute("role", "status");
                    HTMLElement spinner = (HTMLElement) DomGlobal.document.createElement("md-circular-progress");
                    spinner.className = "chat-pending-spinner";
                    spinner.setAttribute("indeterminate", "");
                    spinner.setAttribute("aria-hidden", "true");
                    pendingStatus.appendChild(spinner);
                    add(pendingStatus, "span", Labels.t("seats.sendingStatus", "보내는 중..."));
                }
                next.put(pendingKey, pendingTurn);
                order.add(pendingTurn);
            }
            String failedQ = pendingQ == null ? failedQuestions.get(resumeKey) : null;
            if (failedQ != null) {
                String failedKey = resumeKey + "\nfailed";
                HTMLElement failedTurn = rows.get(failedKey);
                if (failedTurn == null) {
                    final String retrySeat = activeAskSeat;
                    final String retrySess = activeAskSession;
                    failedTurn = add(thread, "div", "");
                    failedTurn.className = "chat-exchange chat-exchange-failed";
                    failedTurn.setAttribute("data-failed", "true");

                    HTMLElement failedWrap = add(failedTurn, "div", "");
                    failedWrap.className = "chat-user-failed-wrap";

                    HTMLElement retryBtn = (HTMLElement) DomGlobal.document.createElement("md-icon-button");
                    retryBtn.className = "chat-retry-btn";
                    retryBtn.setAttribute("type", "button");
                    String retryLabel = Labels.t("seats.retrySend", "다시 보내기");
                    retryBtn.setAttribute("aria-label", retryLabel);
                    retryBtn.title = retryLabel;
                    Icons.inline(retryBtn, Icons.ARROWS_ROTATE);
                    retryBtn.addEventListener("click", evt -> dispatchSeatQuestion.accept(new String[]{retrySeat, retrySess, failedQ}));
                    failedWrap.appendChild(retryBtn);

                    HTMLElement userBubble = addUserBubble(failedWrap, activeAskSession, failedQ);
                    add(userBubble.querySelector(".chat-bubble-meta"), "span", Labels.t("seats.sendFailed", "전송 실패")).className = "chat-failed-badge";
                    String fErr = failedErrors.get(resumeKey);
                    if (fErr != null && !fErr.trim().isEmpty()) {
                        add(failedTurn, "div", fErr).className = "chat-failed-error";
                    }
                }
                next.put(failedKey, failedTurn);
                order.add(failedTurn);
            }
            if (order.isEmpty()) {
                HTMLElement hint = rows.get("empty");
                if (hint == null) {
                    hint = add(thread, "p", Labels.t("seats.s044", "선택한 세션에 아직 주고받은 대화가 없습니다. 아래 입력창에서 질문을 보내 세션을 시작하세요."));
                    hint.className = "inquiry-caution chat-empty-hint";
                }
                next.put("empty", hint);
                order.add(hint);
            }
            boolean changed = sessionChanged || !rows.equals(next);
            for (String key : rows.keySet()) {
                if (rows.get(key) != next.get(key)) rows.get(key).remove();
            }
            Node cursor = thread.firstChild;
            for (HTMLElement row : order) {
                if (row != cursor) thread.insertBefore(row, cursor);
                cursor = row.nextSibling;
            }
            rows.clear();
            rows.putAll(next);
            if (changed && (sessionChanged || followTail)) {
                DomGlobal.requestAnimationFrame(ts -> thread.scrollTop = thread.scrollHeight);
            }
        };
        activeRedrawTranscript = redrawTranscript[0];

        seatSelect.addEventListener("change", evt -> {
            String picked = fieldValue(seatSelect).trim();
            if (!picked.isEmpty()) {
                activeAskSeat = picked;
                lastInitializedSeat = picked;
                List<SessionSuggestBox.SessionItem> nextItems = SessionSuggestBox.parseSeatItems(consolePayload, activeAskSeat, null);
                activeAskSession = SessionSuggestBox.resolvePreferredSession(consolePayload, activeAskSeat, nextItems);
                sessionBox.selectExisting(activeAskSession);
                redrawTranscript[0].run();
            }
        });

        focusSeatOut[0] = () -> {
            String picked = targetSeatBucket[0];
            if (picked != null && !picked.isEmpty()) {
                if (!picked.equals(activeAskSeat)) {
                    activeAskSeat = picked;
                    lastInitializedSeat = picked;
                    List<SessionSuggestBox.SessionItem> nextItems = SessionSuggestBox.parseSeatItems(consolePayload, activeAskSeat, null);
                    activeAskSession = SessionSuggestBox.resolvePreferredSession(consolePayload, activeAskSeat, nextItems);
                    sessionBox.selectExisting(activeAskSession);
                }
                setFieldValue(seatSelect, picked);
            }
            askOpen = true;
            panel.open = true;
            redrawTranscript[0].run();
            panel.scrollIntoView();
            qInput.focus();
        };

        root().appendChild(panel);
    }

    private static HTMLElement addUserBubble(HTMLElement parent, String session, String question) {
        HTMLElement bubble = add(parent, "div", "");
        bubble.className = "chat-bubble chat-bubble-user";
        HTMLElement meta = add(bubble, "div", "");
        meta.className = "chat-bubble-meta";
        String label = session.length() > 18 ? session.substring(0, 8) + "..." : session;
        HTMLElement tag = add(meta, "span", "[" + label + "]");
        tag.className = "chat-session-tag";
        tag.title = session;
        HTMLElement body = add(bubble, "div", "");
        body.className = "chat-user-body";
        renderMarkdown(body, question);
        return bubble;
    }

    private HTMLDetailsElement renderSeatSwitchBox(HTMLElement cardEl, JSONObject payload, String seatId, String archId, String seatZone, String curDel, String curEp, String curModel, String curRepoId, String curNamespacesCsv, String curConsultWritableCsv, String curFolder, String curStartDir, String curResponsibility, String curInstructions, List<String> curReqCaps, boolean inDetail, boolean autoOpen) {
        HTMLDetailsElement box = (HTMLDetailsElement) add(cardEl, "details", "");
        box.className = "inquiry-box seat-switch-box";
        if (autoOpen) {
            box.open = true;
            cardEl.classList.add("is-editing");
        }
        final String seatBaseUrl = "/companions/" + com.google.gwt.http.client.URL.encodePathSegment(seatId);
        box.addEventListener("toggle", evt -> {
            cardEl.classList.toggle("is-editing", box.open);
            if (inDetail) {
                Host.syncURL(box.open ? (seatBaseUrl + "/edit") : seatBaseUrl, false);
            }
        });

        HTMLElement sum = add(box, "summary", "");
        sum.className = "form-summary seat-edit-summary";
        Icons.inline(sum, Icons.GEARS);
        add(sum, "span", Labels.t("seats.s027", "에이전트 편집 (이름·역할·런타임·모델)"));

        HTMLElement sections = add(box, "div", "");
        sections.className = "seat-edit-sections";

        // Section 1: Basic Profile (ID, Archetype, R&R)
        HTMLElement profileSec = add(sections, "section", "");
        profileSec.className = "seat-edit-section";
        profileSec.setAttribute("data-edit-section", "profile");
        add(profileSec, "h4", Labels.t("seats.editSectionProfile", "기본 프로필")).className = "seat-edit-section-title";
        HTMLElement profileGrid = add(profileSec, "div", "");
        profileGrid.className = "form-grid";

        HTMLElement idInput = seatTextField(profileGrid, "", Labels.t("seats.seatId", "에이전트 이름 (ID)"), seatId, Icons.USERS);
        idInput.classList.add("seat-switch-id");
        setFieldValue(idInput, seatId);

        HTMLElement archSelect = (HTMLElement) DomGlobal.document.createElement("md-outlined-select");
        archSelect.setAttribute("label", Labels.t("seats.archetype", "역할 템플릿"));
        archSelect.className = "seat-switch-archetype";
        Icons.slot(archSelect, "leading-icon", Icons.COMPASS_DRAFTING);
        boolean archMatched = false;
        for (JSONValue tv : values(payload, "templates")) {
            JSONObject tmpl = tv.isObject();
            if (tmpl == null) continue;
            String tid = str(tmpl, "id");
            if (tid.isEmpty()) continue;
            String tlabel = str(tmpl, "label");
            if (tlabel.isEmpty()) tlabel = tid;
            boolean sel = tid.equals(archId);
            if (sel) archMatched = true;
            appendSeatOption(archSelect, tid, tlabel, sel);
        }
        if (!archMatched && !archId.isEmpty()) {
            appendSeatOption(archSelect, archId, archId, true);
        }
        profileGrid.appendChild(archSelect);

        HTMLElement respInput = seatTextField(profileGrid, "", Labels.t("seats.responsibilityOpt", "담당 업무 (R&R, 선택)"), Labels.t("seats.responsibilityPlaceholder", "예: 백엔드 API 설계, 릴리즈 검증, 프론트엔드 UI"), Icons.USERS);
        respInput.classList.add("form-span-full");
        respInput.classList.add("seat-switch-responsibility");
        respInput.setAttribute("type", "textarea");
        respInput.setAttribute("rows", "3");
        respInput.setAttribute("maxlength", "4000");
        setFieldValue(respInput, curResponsibility);

        // Section 2: Runtime & Model
        HTMLElement runtimeSec = add(sections, "section", "");
        runtimeSec.className = "seat-edit-section";
        runtimeSec.setAttribute("data-edit-section", "runtime");
        add(runtimeSec, "h4", Labels.t("seats.editSectionRuntime", "런타임 및 모델")).className = "seat-edit-section-title";
        HTMLElement runtimeGrid = add(runtimeSec, "div", "");
        runtimeGrid.className = "form-grid";

        Set<String> compatibleDelegates = new LinkedHashSet<>();
        Set<String> reqCapSet = new LinkedHashSet<>(curReqCaps);
        List<JSONValue> routePool = values(payload, "native_routes");
        if (routePool.isEmpty()) {
            routePool = values(payload, "template_routes");
        }
        for (JSONValue v : routePool) {
            JSONObject r = v.isObject();
            if (r == null || !archId.equals(str(r, "template")) || !seatZone.equals(str(r, "zone"))) continue;
            if (!routeSupportsAll(r, reqCapSet)) continue;
            if (!str(r, "delegate").isEmpty()) compatibleDelegates.add(str(r, "delegate"));
        }

        HTMLElement delSelect = (HTMLElement) DomGlobal.document.createElement("md-outlined-select");
        delSelect.className = "seat-switch-delegate";
        delSelect.setAttribute("label", Labels.t("seats.s022", "에이전트 런타임"));
        Icons.slot(delSelect, "leading-icon", Icons.GEARS);
        List<String> delegateChoices = new ArrayList<>();
        if (!compatibleDelegates.isEmpty()) {
            delegateChoices.addAll(compatibleDelegates);
            if (!curDel.isEmpty() && !delegateChoices.contains(curDel)) delegateChoices.add(curDel);
        } else {
            for (String d : new String[]{"magi", "codex", "claude", "agy", "opencode"}) delegateChoices.add(d);
        }
        for (String d : delegateChoices) {
            appendSeatOption(delSelect, d, d, d.equals(curDel));
        }
        runtimeGrid.appendChild(delSelect);

        ModelPicker modPicker = new ModelPicker(runtimeGrid, payload, "");
        modPicker.bindDelegate(curDel, curModel);
        delSelect.addEventListener("change", evt -> {
            String nextDel = fieldValue(delSelect).trim();
            modPicker.bindDelegate(nextDel, nextDel.equals(curDel) ? curModel : "");
        });

        // Section 3: Behavioral Instructions (Markdown editor + live preview)
        HTMLElement instSec = add(sections, "section", "");
        instSec.className = "seat-edit-section seat-edit-instructions-section";
        instSec.setAttribute("data-edit-section", "instructions");
        HTMLElement instHead = add(instSec, "div", "");
        instHead.className = "seat-edit-section-head";
        add(instHead, "h4", Labels.t("seats.editSectionInstructions", "행동 지침 (Markdown)")).className = "seat-edit-section-title";
        HTMLElement instModeChips = add(instHead, "md-chip-set", "");
        instModeChips.className = "seat-inst-mode-chips";
        HTMLElement editModeChip = add(instModeChips, "md-filter-chip", "");
        editModeChip.className = "seat-inst-mode-edit";
        editModeChip.setAttribute("label", Labels.t("seats.editModeWrite", "편집"));
        HTMLElement previewModeChip = add(instModeChips, "md-filter-chip", "");
        previewModeChip.className = "seat-inst-mode-preview";
        previewModeChip.setAttribute("label", Labels.t("seats.editModePreview", "미리보기"));

        HTMLElement instInput = seatTextField(instSec, "", Labels.t("seats.instructions", "행동 지침"), "", Icons.FILE_LINES);
        instInput.classList.add("form-span-full");
        instInput.classList.add("seat-switch-instructions");
        instInput.setAttribute("type", "textarea");
        instInput.setAttribute("rows", "8");
        instInput.setAttribute("maxlength", "4000");
        setFieldValue(instInput, curInstructions);

        HTMLElement instPreview = add(instSec, "div", "");
        instPreview.className = "seat-switch-instructions-preview field-md-value";
        instPreview.setAttribute("hidden", "");

        final boolean[] instPreviewActive = new boolean[]{false};
        Runnable syncInstMode = () -> {
            boolean prev = instPreviewActive[0];
            setChipSelected(editModeChip, !prev);
            setChipSelected(previewModeChip, prev);
            if (prev) {
                instInput.setAttribute("hidden", "");
                instPreview.removeAttribute("hidden");
                String md = fieldValue(instInput);
                instPreview.innerHTML = "";
                if (md == null || md.trim().isEmpty()) {
                    add(instPreview, "p", Labels.t("seats.instructionsEmptyPreview", "작성된 행동 지침이 없습니다.")).className = "panel-sub";
                } else {
                    renderMarkdown(instPreview, md);
                }
            } else {
                instInput.removeAttribute("hidden");
                instPreview.setAttribute("hidden", "");
            }
        };
        editModeChip.addEventListener("click", e -> { instPreviewActive[0] = false; syncInstMode.run(); });
        previewModeChip.addEventListener("click", e -> { instPreviewActive[0] = true; syncInstMode.run(); });
        syncInstMode.run();

        // Section 4: Workspace Location, Scope & Audit Reason
        HTMLDetailsElement adv = (HTMLDetailsElement) add(sections, "details", "");
        adv.className = "seat-edit-advanced seat-edit-section";
        adv.setAttribute("data-edit-section", "workspace");
        if (autoOpen) adv.open = true;
        add(adv, "summary", Labels.t("seats.editAdvanced", "고급 설정 (저장소·담당 범위·폴더·변경 사유)"));
        HTMLElement advGrid = add(adv, "div", "");
        advGrid.className = "form-grid";

        final boolean isSecureSeat = "secure".equals(seatZone);
        final boolean allowHostFolder = Host.canManage() && str(payload, "workspace_id").isEmpty();
        final boolean hadFolder = curFolder != null && !curFolder.trim().isEmpty();
        final boolean[] switchRepoMode = new boolean[]{!allowHostFolder || !hadFolder};
        final HTMLElement repoSelect;
        final HTMLElement folderInput;
        final HTMLElement startDirInput;
        List<JSONValue> reposList = values(payload, "repos");

        if (isSecureSeat) {
            HTMLElement swLocSection = add(advGrid, "div", "");
            swLocSection.className = "seat-location-mode seat-switch-location-mode form-span-full";
            HTMLElement swModeHead = add(swLocSection, "div", "");
            swModeHead.className = "seat-location-mode-head";
            add(swModeHead, "span", Labels.t("seats.locationModeLabel", "작업 위치 방식")).className = "seat-location-mode-label";
            HTMLElement swModeChips = add(swModeHead, "md-chip-set", "");
            swModeChips.className = "seat-location-mode-chips";
            HTMLElement swRepoChip = add(swModeChips, "md-filter-chip", "");
            swRepoChip.setAttribute("label", Labels.t("seats.locationModeRepo", "등록된 저장소"));
            swRepoChip.setAttribute("data-location-mode", "repo");
            HTMLElement swFolderChip = add(swModeChips, "md-filter-chip", "");
            swFolderChip.setAttribute("label", Labels.t("seats.locationModeFolder", "일반 로컬 폴더"));
            swFolderChip.setAttribute("data-location-mode", "folder");
            if (!allowHostFolder) {
                swFolderChip.setAttribute("hidden", "");
            }

            HTMLElement swModeHint = add(swLocSection, "div", "");
            swModeHint.className = "seat-location-mode-hint";
            swModeHint.setAttribute("aria-live", "polite");

            HTMLElement swRepoGroup = add(swLocSection, "div", "");
            swRepoGroup.className = "seat-location-group seat-location-repo-fields form-grid";
            if (!reposList.isEmpty()) {
                repoSelect = (HTMLElement) DomGlobal.document.createElement("md-outlined-select");
                repoSelect.setAttribute("label", Labels.t("seats.s004", "저장소"));
                repoSelect.className = "seat-switch-repo";
                Icons.slot(repoSelect, "leading-icon", Icons.CODE_BRANCH);
                appendSeatOption(repoSelect, "", Labels.t("seats.defaultRepo", "기본 저장소"), curRepoId == null || curRepoId.isEmpty());
                for (JSONValue rv : reposList) {
                    String rid = rv.isString() != null ? rv.isString().stringValue() : (rv.isObject() != null ? str(rv.isObject(), "id") : "");
                    if (!rid.isEmpty()) {
                        appendSeatOption(repoSelect, rid, rid, rid.equals(curRepoId));
                    }
                }
                swRepoGroup.appendChild(repoSelect);
            } else {
                repoSelect = null;
            }
            startDirInput = seatTextField(swRepoGroup, "", Labels.t("seats.startDir", "작업 시작 위치 (저장소 기준)"), "services/orders", Icons.FOLDER_OPEN);
            startDirInput.classList.add("seat-switch-start-dir");
            setFieldValue(startDirInput, curStartDir);

            HTMLElement swFolderGroup = add(swLocSection, "div", "");
            swFolderGroup.className = "seat-location-group seat-location-folder-fields form-grid";
            folderInput = seatTextField(swFolderGroup, "", Labels.t("seats.folder", "시작 폴더"), "~/projects/…", Icons.FOLDER_OPEN);
            folderInput.classList.add("seat-switch-folder");
            setFieldValue(folderInput, curFolder);
            HTMLElement folderHint = add(swFolderGroup, "div", "");
            folderHint.className = "panel-sub";
            folderHint.setAttribute("aria-live", "polite");
            String emptyHint = Labels.t("seats.privateFolder", "에이전트 전용 폴더 사용");
            folderHint.textContent = (curFolder == null || curFolder.trim().isEmpty()) ? emptyHint : curFolder;
            folderInput.addEventListener("input", event -> {
                String path = fieldValue(folderInput).trim();
                folderHint.textContent = path.isEmpty() ? emptyHint : Labels.t("seats.checkFolder", "저장소 확인 중…");
                if (path.isEmpty()) return;
                DomGlobal.setTimeout(ignored -> {
                    if (!path.equals(fieldValue(folderInput).trim())) return;
                    Host.inspectSeatFolder(path, label -> {
                        if (path.equals(fieldValue(folderInput).trim())) folderHint.textContent = label;
                    });
                }, 250);
            });

            Runnable syncSwitchLocationMode = () -> {
                boolean repoActive = switchRepoMode[0];
                setChipSelected(swRepoChip, repoActive);
                setChipSelected(swFolderChip, !repoActive);
                if (repoActive) {
                    swRepoGroup.removeAttribute("hidden");
                    swFolderGroup.setAttribute("hidden", "");
                    swModeHint.textContent = !allowHostFolder
                            ? Labels.t("seats.workspaceRepoOnlyHint", "워크스페이스에서는 소속 저장소 기준으로만 작업 위치를 지정할 수 있습니다.")
                            : Labels.t("seats.locationModeRepoHint", "등록된 저장소 기준 격리 워크트리·PR 자동화·원격 핸드오프를 지원합니다.");
                } else {
                    swRepoGroup.setAttribute("hidden", "");
                    swFolderGroup.removeAttribute("hidden");
                    swModeHint.textContent = Labels.t("seats.locationModeFolderHint", "일반 로컬 폴더에서 작업합니다. 저장소와 폴더는 동시에 지정할 수 없습니다.");
                }
            };
            swRepoChip.addEventListener("click", e -> { switchRepoMode[0] = true; syncSwitchLocationMode.run(); });
            swFolderChip.addEventListener("click", e -> {
                if (!allowHostFolder) return;
                switchRepoMode[0] = false;
                syncSwitchLocationMode.run();
            });
            syncSwitchLocationMode.run();
        } else {
            repoSelect = null;
            folderInput = null;
            startDirInput = null;
        }

        HTMLElement nsInput = seatTextField(advGrid, "", Labels.t("seats.s005", "담당 범위") + " (쉼표 구분)", "services/**, docs/**", Icons.FOLDER_OPEN);
        nsInput.classList.add("form-span-full");
        nsInput.classList.add("seat-switch-namespaces");
        setFieldValue(nsInput, curNamespacesCsv);

        HTMLElement consultWritableInput = seatTextField(
                advGrid,
                "",
                Labels.t("seats.consultWritablePaths", "읽기 전용 대화 쓰기 허용 경로"),
                Labels.t("seats.consultWritablePathsPlaceholder", "예: docs/drafts, .cache/notes (쉼표 구분, 비-보호 상대 경로만 허용)"),
                Icons.FOLDER_OPEN
        );
        consultWritableInput.classList.add("form-span-full");
        consultWritableInput.classList.add("seat-switch-consult-writable-paths");
        consultWritableInput.setAttribute("supporting-text", Labels.t("seats.consultWritablePathsHint", "독(consult) 대화 중 에이전트 플러그인 메모리 저장용 상대 경로만 허용합니다. .git, .github, GEMINI.md 등 보호 경로와 .. 탈출은 차단됩니다."));
        setFieldValue(consultWritableInput, curConsultWritableCsv);

        HTMLElement rsnInput = seatTextField(advGrid, "", Labels.t("seats.s028", "변경 사유"), "에이전트 구성 편집", Icons.FILE_LINES);
        rsnInput.classList.add("form-span-full");
        rsnInput.classList.add("seat-switch-reason");

        HTMLElement validationEl = add(box, "div", "");
        validationEl.className = "seat-edit-validation";
        validationEl.setAttribute("aria-live", "polite");
        validationEl.setAttribute("hidden", "");

        HTMLElement act = add(box, "div", "");
        act.className = "form-actions seat-edit-actions";
        HTMLElement cancelBtn = actionWithIcon(act, Labels.t("seats.editCancel", "편집 닫기"), () -> {
            box.open = false;
            cardEl.classList.remove("is-editing");
            if (inDetail) {
                Host.syncURL(seatBaseUrl, false);
            }
        }, false, Icons.ARROW_LEFT, false);
        cancelBtn.classList.add("seat-switch-cancel-btn");

        HTMLElement swBtn = actionWithIcon(act, Labels.t("seats.s029", "편집 내용 저장"), () -> {
            String nextId = fieldValue(idInput).trim();
            if (nextId.isEmpty()) {
                validationEl.textContent = Labels.t("seats.editIdRequired", "에이전트 이름(ID)을 입력해 주세요.");
                validationEl.removeAttribute("hidden");
                idInput.focus();
                return;
            }
            validationEl.textContent = "";
            validationEl.setAttribute("hidden", "");
            String nextStartDir = isSecureSeat ? (switchRepoMode[0] && startDirInput != null ? fieldValue(startDirInput) : "") : null;
            String nextFolder = isSecureSeat ? (!switchRepoMode[0] && folderInput != null ? fieldValue(folderInput) : (hadFolder ? "" : null)) : null;
            String nextRepo = isSecureSeat ? (switchRepoMode[0] && repoSelect != null ? fieldValue(repoSelect) : "") : null;
            Host.switchSeat(seatId, seatZone, fieldValue(delSelect), "", modPicker.selectedModelValue(), fieldValue(rsnInput), fieldValue(instInput), fieldValue(respInput), nextStartDir, nextFolder, nextId, fieldValue(archSelect), nextRepo, fieldValue(nsInput), fieldValue(consultWritableInput));
        }, true, Icons.CHECK, false);
        swBtn.classList.add("switch-seat-btn");
        if (autoOpen) {
            DomGlobal.setTimeout(ignored -> {
                box.scrollIntoView();
                idInput.focus();
            }, 60);
        }
        return box;
    }

    private static String capabilityLabel(String capKey) {
        switch (capKey) {
            case "vision_input": return Labels.t("seats.cap.vision_input", "이미지 입력 필수");
            case "external_publish": return Labels.t("seats.cap.external_publish", "외부 채널 게시");
            case "image_gen": return Labels.t("seats.cap.image_gen", "이미지 생성");
            default: return capKey;
        }
    }

    private static boolean routeSupportsAll(JSONObject route, Set<String> requiredCaps) {
        if (requiredCaps == null || requiredCaps.isEmpty()) return true;
        Set<String> have = new LinkedHashSet<>();
        for (JSONValue cv : values(route, "capabilities")) {
            if (cv.isString() != null) have.add(cv.isString().stringValue().trim());
        }
        return have.containsAll(requiredCaps);
    }

    private static String diagnoseMissingRouteReason(JSONObject payload, String targetZone, Set<String> selectedCaps) {
        if (selectedCaps.contains("external_publish")) {
            return Labels.t("seats.noPublish", "대상 채널에 게시할 수 있는 어댑터와 게시 권한이 선언된 개방 엔드포인트가 필요합니다.");
        }
        if (selectedCaps.contains("image_gen")) {
            return Labels.t("seats.noImage", "생성된 이미지를 산출물로 저장하는 어댑터와 이미지 생성 모델이 필요합니다.");
        }
        if (selectedCaps.contains("vision_input")) {
            return Labels.t("seats.noVision", "이미지 입력을 실제로 전달할 수 있는 어댑터(codex, opencode)와 멀티모달 모델 조합이 필요합니다.");
        }
        List<String> unconfiguredEps = new ArrayList<>();
        for (JSONValue ev : values(payload, "endpoint_profiles")) {
            JSONObject ep = ev.isObject();
            if (ep == null) continue;
            if (!targetZone.isEmpty() && !targetZone.equals(str(ep, "zone"))) continue;
            if (values(ep, "harnesses").isEmpty() && !str(ep, "name").isEmpty()) {
                unconfiguredEps.add(str(ep, "name"));
            }
        }
        if (!unconfiguredEps.isEmpty()) {
            return Labels.t("seats.noHarnesses", "엔드포인트에 harnesses 항목이 비어 있습니다 (nerv.toml 설정 필요): ") + String.join(", ", unconfiguredEps);
        }
        return Labels.t("seats.noRoute", "구성된 엔드포인트의 harnesses, models, 설치된 런타임과 보안 구역을 확인하세요.");
    }

    private static void renderSeatProviderAndModelFields(HTMLElement cardEl, String curDel, String curModel) {
        String trimmed = curModel == null ? "" : curModel.trim();
        if (("magi".equals(curDel) || "opencode".equals(curDel)) && !trimmed.isEmpty()) {
            int slash = trimmed.indexOf('/');
            if (slash > 0) {
                String prov = trimmed.substring(0, slash).trim();
                String mod = trimmed.substring(slash + 1).trim();
                field(cardEl, Labels.t("seats.provider", "프로바이더"), prov);
                field(cardEl, Labels.t("seats.s002", "모델"), mod.isEmpty() ? Labels.t("seats.defaultModel", "기본 모델") : mod);
                return;
            }
            if ("magi".equals(curDel) && ("claudecode".equalsIgnoreCase(trimmed) || "claude".equalsIgnoreCase(trimmed)
                    || "codex".equalsIgnoreCase(trimmed) || "antigravity".equalsIgnoreCase(trimmed)
                    || "agy".equalsIgnoreCase(trimmed) || "default".equalsIgnoreCase(trimmed))) {
                field(cardEl, Labels.t("seats.provider", "프로바이더"), trimmed);
                field(cardEl, Labels.t("seats.s002", "모델"), Labels.t("seats.defaultModel", "기본 모델"));
                return;
            }
        }
        field(cardEl, Labels.t("seats.s002", "모델"), trimmed.isEmpty() ? Labels.t("seats.defaultModel", "기본 모델") : trimmed);
    }

    private static final class ProviderCatalogEntry {
        final String id;
        final String label;
        final boolean prefixModel;
        final List<String> models;

        ProviderCatalogEntry(String id, String label, boolean prefixModel, List<String> models) {
            this.id = id;
            this.label = label;
            this.prefixModel = prefixModel;
            this.models = models;
        }
    }

    private static final class ModelPicker {
        private static final String CUSTOM_SENTINEL = "__custom__";

        private final JSONObject payload;
        private final HTMLElement providerSelect;
        private final HTMLElement modelSelect;
        private final HTMLElement customInput;
        private final List<ProviderCatalogEntry> catalogs = new ArrayList<>();
        private boolean multiOrPrefixed = false;
        private String currentProvId = "";
        private String currentModVal = "";
        private int modelSyncGen = 0;

        ModelPicker(HTMLElement grid, JSONObject payload, String idPrefix) {
            this.payload = payload;

            providerSelect = (HTMLElement) DomGlobal.document.createElement("md-outlined-select");
            if (idPrefix != null && !idPrefix.isEmpty()) providerSelect.id = idPrefix + "-provider";
            providerSelect.className = "seat-provider-select";
            providerSelect.setAttribute("label", Labels.t("seats.provider", "프로바이더"));
            providerSelect.setAttribute("aria-label", Labels.t("seats.provider", "프로바이더"));
            Icons.slot(providerSelect, "leading-icon", Icons.DIAGRAM_PROJECT);
            grid.appendChild(providerSelect);

            modelSelect = (HTMLElement) DomGlobal.document.createElement("md-outlined-select");
            if (idPrefix != null && !idPrefix.isEmpty()) modelSelect.id = idPrefix + "-model-select";
            modelSelect.className = "seat-model-select";
            modelSelect.setAttribute("label", Labels.t("seats.s002", "모델"));
            modelSelect.setAttribute("aria-label", Labels.t("seats.s002", "모델"));
            Icons.slot(modelSelect, "leading-icon", Icons.BOLT);
            grid.appendChild(modelSelect);

            String customId = (idPrefix != null && !idPrefix.isEmpty()) ? (idPrefix + "-model") : "";
            customInput = seatTextField(grid, customId, Labels.t("seats.customModelLabel", "모델 식별자 직접 입력"), Labels.t("seats.defaultModel", "기본 모델"), Icons.BOLT);
            customInput.classList.add("seat-custom-model-input");

            providerSelect.addEventListener("change", evt -> {
                currentProvId = fieldValue(providerSelect).trim();
                ProviderCatalogEntry picked = findCatalog(currentProvId);
                String firstMod = (picked != null && !picked.models.isEmpty()) ? picked.models.get(0) : "";
                rebuildModels(currentProvId, firstMod, false);
            });
            modelSelect.addEventListener("change", evt -> {
                modelSyncGen++;
                currentModVal = fieldValue(modelSelect).trim();
                syncCustomVisibility();
                if (CUSTOM_SENTINEL.equals(currentModVal)) {
                    customInput.focus();
                }
            });
        }

        void bindDelegate(String delegate, String initialModel) {
            catalogs.clear();
            String cleanDel = delegate == null ? "" : delegate.trim();
            JSONObject rtMap = obj(payload, "runtime_providers");
            if (rtMap != null && !cleanDel.isEmpty()) {
                for (JSONValue v : values(rtMap, cleanDel)) {
                    JSONObject row = v.isObject();
                    if (row == null) continue;
                    String pid = str(row, "id").trim();
                    if (pid.isEmpty()) continue;
                    String lbl = str(row, "label").trim();
                    boolean pfx = "true".equals(str(row, "prefix_model"));
                    List<String> mods = new ArrayList<>();
                    for (JSONValue mv : values(row, "models")) {
                        if (mv.isString() != null && !mv.isString().stringValue().trim().isEmpty()) {
                            mods.add(mv.isString().stringValue().trim());
                        }
                    }
                    catalogs.add(new ProviderCatalogEntry(pid, lbl.isEmpty() ? pid : lbl, pfx, mods));
                }
            }

            String initTrimmed = initialModel == null ? "" : initialModel.trim();
            if (catalogs.isEmpty()) {
                multiOrPrefixed = false;
                providerSelect.setAttribute("hidden", "");
                modelSelect.setAttribute("hidden", "");
                customInput.removeAttribute("hidden");
                setFieldValue(customInput, initTrimmed);
                if ("magi".equals(cleanDel)) {
                    customInput.setAttribute("placeholder", Labels.t("seats.magiModelPlaceholder", "예: claudecode/opus, codex, antigravity"));
                } else {
                    customInput.setAttribute("placeholder", Labels.t("seats.defaultModel", "기본 모델"));
                }
                return;
            }

            modelSelect.removeAttribute("hidden");
            multiOrPrefixed = catalogs.size() > 1 || catalogs.get(0).prefixModel;
            if (!multiOrPrefixed) {
                providerSelect.setAttribute("hidden", "");
                currentProvId = catalogs.get(0).id;
                boolean inList = initTrimmed.isEmpty() || catalogs.get(0).models.contains(initTrimmed);
                if (!inList) {
                    setFieldValue(customInput, initTrimmed);
                    rebuildModels(currentProvId, "", true);
                } else {
                    setFieldValue(customInput, "");
                    rebuildModels(currentProvId, initTrimmed, false);
                }
                return;
            }

            providerSelect.removeAttribute("hidden");
            String parsedProv = "";
            String parsedMod = "";
            boolean forceCustom = false;
            if (!initTrimmed.isEmpty()) {
                String normalizedDirect = normalizeMagiProviderAlias(cleanDel, initTrimmed);
                if (findCatalog(normalizedDirect) != null) {
                    parsedProv = normalizedDirect;
                    parsedMod = "";
                } else if (initTrimmed.indexOf('/') > 0) {
                    int slash = initTrimmed.indexOf('/');
                    String rawP = normalizeMagiProviderAlias(cleanDel, initTrimmed.substring(0, slash).trim());
                    String rawM = initTrimmed.substring(slash + 1).trim();
                    if (findCatalog(rawP) != null) {
                        parsedProv = rawP;
                        parsedMod = rawM;
                    } else {
                        forceCustom = true;
                    }
                } else if ("magi".equals(cleanDel) && isImplicitClaudeAlias(initTrimmed) && findCatalog("claudecode") != null) {
                    parsedProv = "claudecode";
                    parsedMod = initTrimmed;
                } else {
                    forceCustom = true;
                }
            }

            while (providerSelect.firstChild != null) providerSelect.removeChild(providerSelect.firstChild);
            Icons.slot(providerSelect, "leading-icon", Icons.DIAGRAM_PROJECT);
            currentProvId = forceCustom ? "" : parsedProv;
            appendSeatOption(providerSelect, "", Labels.t("seats.autoProvider", "자동 (런타임 기본값)"), currentProvId.isEmpty());
            for (ProviderCatalogEntry cat : catalogs) {
                appendSeatOption(providerSelect, cat.id, cat.label, cat.id.equals(currentProvId));
            }
            setFieldValue(providerSelect, currentProvId);

            if (forceCustom) {
                setFieldValue(customInput, initTrimmed);
                rebuildModels("", "", true);
            } else {
                setFieldValue(customInput, "");
                rebuildModels(currentProvId, parsedMod, false);
            }
        }

        private void rebuildModels(String provId, String preferredMod, boolean forceCustom) {
            while (modelSelect.firstChild != null) modelSelect.removeChild(modelSelect.firstChild);
            Icons.slot(modelSelect, "leading-icon", Icons.BOLT);
            ProviderCatalogEntry cat = findCatalog(provId);
            String targetVal = forceCustom ? CUSTOM_SENTINEL : (preferredMod == null ? "" : preferredMod.trim());
            appendSeatOption(modelSelect, "", Labels.t("seats.defaultModel", "기본 모델"), targetVal.isEmpty());
            boolean matchedTarget = targetVal.isEmpty() || CUSTOM_SENTINEL.equals(targetVal);
            if (cat != null) {
                for (String m : cat.models) {
                    boolean sel = !forceCustom && m.equals(targetVal);
                    if (sel) matchedTarget = true;
                    appendSeatOption(modelSelect, m, m, sel);
                }
                if (!matchedTarget && !targetVal.isEmpty()) {
                    appendSeatOption(modelSelect, targetVal, targetVal, true);
                    matchedTarget = true;
                }
            } else if (!matchedTarget && !targetVal.isEmpty()) {
                targetVal = CUSTOM_SENTINEL;
                matchedTarget = true;
            }
            appendSeatOption(modelSelect, CUSTOM_SENTINEL, Labels.t("seats.customModel", "직접 입력..."), CUSTOM_SENTINEL.equals(targetVal));
            currentModVal = targetVal;
            setFieldValue(modelSelect, currentModVal);
            final int gen = ++modelSyncGen;
            final String syncVal = currentModVal;
            DomGlobal.requestAnimationFrame(ts -> {
                if (modelSyncGen == gen && syncVal.equals(currentModVal)) {
                    setFieldValue(modelSelect, syncVal);
                }
            });
            syncCustomVisibility();
        }

        private void syncCustomVisibility() {
            if (modelSelect.hasAttribute("hidden") || CUSTOM_SENTINEL.equals(currentModVal)) {
                customInput.removeAttribute("hidden");
            } else {
                customInput.setAttribute("hidden", "");
            }
        }

        String selectedModelValue() {
            if (modelSelect.hasAttribute("hidden") || CUSTOM_SENTINEL.equals(currentModVal)) {
                return fieldValue(customInput).trim();
            }
            String mod = currentModVal == null ? "" : currentModVal.trim();
            if (!multiOrPrefixed) {
                return mod;
            }
            String prov = currentProvId == null ? "" : currentProvId.trim();
            if (prov.isEmpty()) {
                return mod;
            }
            ProviderCatalogEntry cat = findCatalog(prov);
            if (mod.isEmpty()) {
                return prov;
            }
            if (cat != null && cat.prefixModel) {
                return prov + "/" + mod;
            }
            return mod;
        }

        private ProviderCatalogEntry findCatalog(String id) {
            if (id == null || id.isEmpty()) return null;
            for (ProviderCatalogEntry c : catalogs) {
                if (c.id.equals(id)) return c;
            }
            return null;
        }

        private static String normalizeMagiProviderAlias(String delegate, String raw) {
            if (!"magi".equals(delegate) || raw == null) return raw == null ? "" : raw;
            String lower = raw.trim().toLowerCase();
            if ("claude".equals(lower)) return "claudecode";
            if ("agy".equals(lower)) return "antigravity";
            if ("ollama".equals(lower)) return "default";
            return lower;
        }

        private static boolean isImplicitClaudeAlias(String raw) {
            String lower = raw.toLowerCase();
            return "opus".equals(lower) || "sonnet".equals(lower) || "haiku".equals(lower) || lower.startsWith("claude-");
        }
    }

    private static HTMLElement seatTextField(HTMLElement parent, String id, String label, String placeholder, Icons.Icon icon) {
        HTMLElement tf = (HTMLElement) DomGlobal.document.createElement("md-outlined-text-field");
        if (id != null && !id.isEmpty()) tf.id = id;
        tf.setAttribute("label", label);
        tf.setAttribute("aria-label", label);
        tf.setAttribute("placeholder", placeholder == null ? "" : placeholder);
        if (icon != null) Icons.slot(tf, "leading-icon", icon);
        parent.appendChild(tf);
        return tf;
    }

    private static int countNonResumeTurns(JSONObject inquiriesMap, String seatId, String sessionId) {
        if (inquiriesMap == null) return 0;
        int count = 0;
        for (JSONValue tv : values(inquiriesMap, seatId)) {
            JSONObject inq = tv.isObject();
            if (inq == null) continue;
            if (str(inq, "inquiry_id").startsWith("resume_") || "case_work".equals(str(inq,"source"))) continue;
            String sId = str(inq, "session_id");
            if (sId.isEmpty()) sId = "default";
            if (sId.equals(sessionId)) count++;
        }
        return count;
    }

    private static void appendSeatOption(HTMLElement select, String val, String headline, boolean selected) {
        HTMLElement opt = (HTMLElement) DomGlobal.document.createElement("md-select-option");
        opt.setAttribute("value", val);
        if (selected) {
            opt.setAttribute("selected", "");
            Js.asPropertyMap(opt).set("selected", true);
        }
        add(opt, "div", headline).setAttribute("slot", "headline");
        select.appendChild(opt);
    }

    private void renderOrgImpactPanel(String scopeKey) {
        HTMLElement section = add(root(), "section", "");
        section.className = "flow-panel org-impact-panel";
        HTMLElement head = add(section, "header", "");
        head.className = "panel-head";
        HTMLElement titles = add(head, "div", "");
        add(titles, "p", "ORG IMPACT EVALUATION").className = "eyebrow";
        add(titles, "h3", Labels.t("seats.impactTitle", "구성 변경 적용 전후 효과 평가"));

        HTMLElement actions = add(head, "div", "");
        actions.className = "org-impact-actions";
        HTMLElement refreshBtn = add(actions, "md-outlined-button", Labels.t("seats.impactRefresh", "효과 다시 평가"));
        refreshBtn.className = "org-impact-refresh-btn";
        Icons.slot(refreshBtn, "icon", Icons.ARROWS_ROTATE);

        HTMLElement body = add(section, "div", "");
        body.className = "org-impact-body";

        Runnable fetchImpact = () -> Host.loadOrgImpact("", 30, json -> {
            lastOrgImpactKey = scopeKey;
            lastOrgImpact = parse(json);
            renderOrgImpactBody(body, lastOrgImpact);
        });
        refreshBtn.addEventListener("click", e -> fetchImpact.run());

        if (!scopeKey.equals(lastOrgImpactKey) || lastOrgImpact == null) {
            renderOrgImpactBody(body, null);
            fetchImpact.run();
        } else {
            renderOrgImpactBody(body, lastOrgImpact);
        }
    }

    private void renderOrgImpactBody(HTMLElement body, JSONObject data) {
        body.innerHTML = "";
        if (data == null || data.size() == 0) {
            add(body, "p", Labels.t("seats.impactEmpty", "완료된 프로비저닝 이력이 아직 없어 전후 효과를 비교할 수 없습니다.")).className = "org-impact-empty";
            return;
        }
        String verdict = str(data, "verdict");
        String rec = str(data, "recommendation");
        String recSummary = str(data, "recommendation_summary");
        JSONObject target = obj(data, "target_provision");
        JSONObject before = obj(data, "before");
        JSONObject after = obj(data, "after");
        JSONObject delta = obj(data, "delta");
        List<JSONValue> confounders = values(data, "confounders");
        List<JSONValue> specSessions = values(data, "specialized_sessions");

        HTMLElement metaRow = add(body, "div", "");
        metaRow.className = "org-impact-meta";
        String tone = "improved".equals(verdict) ? "done"
                : ("degraded".equals(verdict) ? "error"
                : ("inconclusive".equals(verdict) ? "warn" : "neutral"));
        String verdictLbl = "improved".equals(verdict) ? Labels.t("seats.impactVerdictImproved", "효과 개선")
                : ("degraded".equals(verdict) ? Labels.t("seats.impactVerdictDegraded", "지표 악화")
                : ("inconclusive".equals(verdict) ? Labels.t("seats.impactVerdictInconclusive", "효과 불명확")
                : Labels.t("seats.impactVerdictNoProvision", "비교 대상 없음")));
        HTMLElement vBadge = add(metaRow, "small", verdictLbl);
        vBadge.setAttribute("data-tone", tone);
        if (target != null && !str(target, "seat_id").isEmpty()) {
            add(metaRow, "span", str(target, "seat_id") + " · " + str(target, "provision_id")).className = "panel-sub";
        }
        if (!recSummary.isEmpty()) {
            HTMLElement recBox = add(body, "div", recSummary);
            recBox.className = "org-impact-rec";
            recBox.setAttribute("data-recommendation", rec);
            recBox.setAttribute("data-tone", "review_keep_or_reassign".equals(rec) ? "warn" : tone);
        }

        if (before != null && after != null) {
            HTMLElement grid = add(body, "div", "");
            grid.className = "org-impact-grid";
            impactMetricCell(grid, Labels.t("seats.impactWait", "평균 실행 대기"),
                    fmtImpactMs(before, "avg_exec_wait_ms"), fmtImpactMs(after, "avg_exec_wait_ms"),
                    fmtImpactDeltaPct(delta, "avg_exec_wait_delta_pct"));
            impactMetricCell(grid, Labels.t("seats.impactCost", "완료당 비용"),
                    fmtImpactUsd(before, "cost_per_completed_case_usd"), fmtImpactUsd(after, "cost_per_completed_case_usd"),
                    fmtImpactDeltaPct(delta, "cost_per_completed_case_delta_pct"));
            impactMetricCell(grid, Labels.t("seats.impactTokens", "완료당 토큰"),
                    fmtImpactNum(before, "tokens_per_completed_case"), fmtImpactNum(after, "tokens_per_completed_case"),
                    fmtImpactDeltaPct(delta, "tokens_per_completed_case_delta_pct"));
            impactMetricCell(grid, Labels.t("seats.impactRework", "재작업률"),
                    fmtImpactPct(before, "rework_rate"), fmtImpactPct(after, "rework_rate"),
                    fmtImpactPctDelta(delta, "rework_rate_delta"));
            impactMetricCell(grid, Labels.t("seats.impactHandoffs", "경계 간 왕복"),
                    fmtImpactNum(before, "handoff_round_trips"), fmtImpactNum(after, "handoff_round_trips"),
                    fmtImpactIntDelta(delta, "handoff_round_trips_delta"));
            impactMetricCell(grid, Labels.t("seats.impactInterventions", "운영자 개입"),
                    fmtImpactNum(before, "operator_interventions"), fmtImpactNum(after, "operator_interventions"),
                    fmtImpactIntDelta(delta, "operator_interventions_delta"));
        }

        if (!confounders.isEmpty()) {
            HTMLElement cfWrap = add(body, "div", "");
            cfWrap.className = "org-impact-confounders";
            add(cfWrap, "strong", Labels.t("seats.impactConfounders", "해석 시 유의할 교란 요인")).className = "org-impact-subhead";
            for (JSONValue cv : confounders) {
                JSONObject cf = cv == null ? null : cv.isObject();
                if (cf == null) continue;
                HTMLElement item = add(cfWrap, "div", str(cf, "summary"));
                item.className = "org-impact-confounder";
                item.setAttribute("data-kind", str(cf, "kind"));
                item.setAttribute("data-severity", str(cf, "severity"));
            }
        }

        if (!specSessions.isEmpty()) {
            HTMLElement ssWrap = add(body, "div", "");
            ssWrap.className = "org-impact-sessions";
            add(ssWrap, "strong", Labels.t("seats.impactSpecialized", "하네스 전문 세션 요약 (선택 연동)")).className = "org-impact-subhead";
            String advice = str(data, "reader_advice");
            if ("keep".equals(advice)) add(ssWrap, "div", Labels.t("seats.readerKeep", "재사용이 많고 완료당 비용과 대기가 줄었습니다. 현행 유지를 권합니다.")).className = "org-impact-rec";
            if ("search".equals(advice)) add(ssWrap, "div", Labels.t("seats.readerSearch", "같은 영역에 새 조사가 반복됩니다. 기존 세션 검색과 재사용을 점검하세요.")).className = "org-impact-rec";
            if ("review".equals(advice)) add(ssWrap, "div", Labels.t("seats.readerReview", "반복 수요와 대기 증가가 관측됩니다. 컴패니언 분리 전에 업무 결합도와 권한 요건을 확인하세요.")).className = "org-impact-rec";
            if ("multi".equals(advice)) add(ssWrap, "div", Labels.t("seats.readerMulti", "기존 전문 세션을 자주 재사용하고 있습니다. 멀티세션을 유지하며 결과를 점검하세요.")).className = "org-impact-rec";
            for (JSONValue sv : specSessions) {
                JSONObject ss = sv == null ? null : sv.isObject();
                if (ss == null) continue;
                String line = str(ss, "seat_id") + " · " + str(ss, "topic");
                line += " · " + Labels.t("seats.readerRuns", "실행") + " " + fmtImpactNum(ss, "run_count");
                line += " · " + Labels.t("seats.readerCreated", "생성") + " " + fmtImpactNum(ss, "creation_count");
                line += " · " + Labels.t("seats.readerReused", "재사용") + " " + fmtImpactNum(ss, "reuse_count");
                line += " · " + Labels.t("seats.readerInterrupted", "중단") + " " + fmtImpactNum(ss, "interrupted_count");
                line += " · " + Labels.t("seats.readerTokens", "토큰") + " " + fmtImpactNum(ss, "tokens_used");
                line += " · " + Labels.t("seats.readerEstimate", "예상 비용") + " " + readerCost(ss);
                if (!str(ss, "scope").isEmpty()) line += " · " + str(ss, "scope");
                add(ssWrap, "span", line).className = "org-impact-session-chip";
            }
        }
    }

    private static void impactMetricCell(HTMLElement grid, String label, String beforeVal, String afterVal, String deltaVal) {
        HTMLElement cell = add(grid, "div", "");
        cell.className = "inbox-summary-cell org-impact-metric";
        add(cell, "span", label);
        add(cell, "strong", beforeVal + " → " + afterVal);
        if (!deltaVal.isEmpty()) {
            add(cell, "small", deltaVal).className = "org-impact-delta";
        }
    }

    private static boolean hasNum(JSONObject o, String key) {
        return o != null && o.containsKey(key) && o.get(key) != null && o.get(key).isNumber() != null;
    }

    private static String fmtImpactMs(JSONObject o, String key) {
        if (!hasNum(o, key)) return "—";
        double ms = o.get(key).isNumber().doubleValue();
        if (ms >= 1000.0) return (Math.round(ms / 100.0) / 10.0) + "s";
        return Math.round(ms) + "ms";
    }

    private static String readerCost(JSONObject ss) {
        if (!hasNum(ss, "cost_usd")) return "—";
        double usd = num(ss, "cost_usd");
        if (usd >= 0.01 || usd == 0) return fmtImpactUsd(ss, "cost_usd");
        long micro = Math.round(usd * 1000000);
        return micro == 0 ? "<$0.000001" : "$0." + String.valueOf(1000000 + micro).substring(1);
    }

    private static String fmtImpactUsd(JSONObject o, String key) {
        if (!hasNum(o, key)) return "—";
        double v = o.get(key).isNumber().doubleValue();
        long cents = Math.round(v * 100.0);
        long whole = cents / 100;
        long rem = Math.abs(cents % 100);
        return "$" + whole + "." + (rem < 10 ? "0" + rem : String.valueOf(rem));
    }

    private static String fmtImpactNum(JSONObject o, String key) {
        if (!hasNum(o, key)) return "—";
        return String.valueOf(Math.round(o.get(key).isNumber().doubleValue()));
    }

    private static String fmtImpactPct(JSONObject o, String key) {
        if (!hasNum(o, key)) return "—";
        return Math.round(o.get(key).isNumber().doubleValue() * 100.0) + "%";
    }

    private static String fmtImpactDeltaPct(JSONObject o, String key) {
        if (!hasNum(o, key)) return "";
        long p = Math.round(o.get(key).isNumber().doubleValue() * 100.0);
        return (p > 0 ? "+" : "") + p + "%";
    }

    private static String fmtImpactPctDelta(JSONObject o, String key) {
        if (!hasNum(o, key)) return "";
        long p = Math.round(o.get(key).isNumber().doubleValue() * 100.0);
        return (p > 0 ? "+" : "") + p + "%p";
    }

    private static String fmtImpactIntDelta(JSONObject o, String key) {
        if (!hasNum(o, key)) return "";
        long v = Math.round(o.get(key).isNumber().doubleValue());
        return (v > 0 ? "+" : "") + v;
    }

    private static void setChipSelected(HTMLElement chip, boolean selected) {
        if (selected) chip.setAttribute("selected", "");
        else chip.removeAttribute("selected");
        Js.asPropertyMap(chip).set("selected", selected);
    }
}
