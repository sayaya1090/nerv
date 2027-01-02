package dev.sayaya.nerv.cases;

import dev.sayaya.nerv.components.Icons;
import dev.sayaya.nerv.components.Labels;
import dev.sayaya.nerv.components.RxBindings;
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
import java.util.LinkedHashSet;
import java.util.List;
import java.util.Map;
import java.util.Set;

import static dev.sayaya.nerv.components.View.*;

import static dev.sayaya.nerv.cases.Cases.*;

final class CaseCreateForm {
    final Cases host;
    private String draftWorkspace = "";
    private String draftZone = "";
    private String draftSeat = "";
    CaseCreateForm(Cases host) { this.host = host; }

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
        boolean isWorkspaceScoped = bool(payload, "can_create_workspace_case") && !Cases.currentGateway.canManage();
        String suggestedId = suggestNextCaseId(payload);
        HTMLDetailsElement panel = (HTMLDetailsElement) DomGlobal.document.createElement("details");
        panel.className = "flow-panel form-panel new-case-panel";
        if (host.createOpen || (isWorkspaceScoped && autoOpenEmptyWorkspace)) panel.open = true;
        panel.addEventListener("toggle", evt -> host.createOpen = panel.open);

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

        String workspace = str(payload, "workspace_id");
        if (!workspace.equals(draftWorkspace)) draftSeat = "";
        draftWorkspace = workspace;
        Runnable populateSeatsForZone = () -> {
            String curZone = fieldValue(zoneSelect).trim();
            if (curZone.isEmpty()) curZone = "secure";
            String prevSelected = fieldValue(seatSelect).trim();
            String wsId = workspace;
            if (prevSelected.isEmpty() && curZone.equals(draftZone)) prevSelected = draftSeat;
            Cases.currentGateway.loadCompanionOrder(curZone, wsId);
            java.util.Map<String, JSONObject> byId = new java.util.LinkedHashMap<>();
            com.google.gwt.json.client.JSONArray idsArr = new com.google.gwt.json.client.JSONArray();
            for (JSONValue sv : values(payload, "seats")) {
                JSONObject st = sv.isObject();
                if (st != null && curZone.equals(str(st, "zone"))) {
                    String sid = str(st, "seat_id");
                    if (!sid.isEmpty() && !byId.containsKey(sid)) {
                        byId.put(sid, st);
                        idsArr.set(idsArr.size(), new JSONString(sid));
                    }
                }
            }
            List<String> orderedIds = new ArrayList<>(byId.keySet());
            try {
                String sortedRaw = Cases.currentGateway.sortCompanionIds(curZone, wsId, idsArr.toString());
                JSONValue parsed = sortedRaw == null ? null : com.google.gwt.json.client.JSONParser.parseStrict(sortedRaw);
                com.google.gwt.json.client.JSONArray sArr = parsed == null ? null : parsed.isArray();
                if (sArr != null && sArr.size() > 0) {
                    orderedIds = new ArrayList<>();
                    for (int i = 0; i < sArr.size(); i++) {
                        JSONValue v = sArr.get(i);
                        if (v != null && v.isString() != null) orderedIds.add(v.isString().stringValue());
                    }
                }
            } catch (Throwable ignored) {}
            boolean keepPrev = !prevSelected.isEmpty() && byId.containsKey(prevSelected);
            if (!keepPrev && workspace.equals(draftWorkspace)) draftSeat = "";
            seatSelect.textContent = "";
            Icons.slot(seatSelect, "leading-icon", Icons.USERS);
            appendSelectOption(seatSelect, "", Labels.t("cases.s197", "자동 추천 컴패니언 배속"), !keepPrev);
            for (String sid : orderedIds) {
                JSONObject st = byId.get(sid);
                if (st != null) {
                    appendSelectOption(seatSelect, sid, seatDisplayName(st) + " (" + str(st, "delegate") + ")", keepPrev && sid.equals(prevSelected));
                }
            }
            if (keepPrev) setFieldValue(seatSelect, prevSelected);
            createSessTouched[0] = false;
            rebuildCreateSessions.run();
        };
        populateSeatsForZone.run();
        Cases.currentGateway.onCompanionOrderChange(() -> populateSeatsForZone.run());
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

        HTMLElement releaseGroup = add(grid, "div", "");
        releaseGroup.className = "case-release-options-group form-span-full";

        String firstActiveReleaseId = "";
        for (JSONValue rv : values(payload, "active_releases")) {
            JSONObject rel = rv == null ? null : rv.isObject();
            if (rel == null) continue;
            String rid = str(rel, "release_id").trim();
            if (!rid.isEmpty()) {
                firstActiveReleaseId = rid;
                break;
            }
        }

        HTMLElement targetReleaseSelect = add(releaseGroup, "md-outlined-select", "");
        targetReleaseSelect.id = "new-case-target-release";
        targetReleaseSelect.setAttribute("label", Labels.t("cases.targetReleaseLabel", "대상 릴리즈 자동 편입 (선택)"));
        Icons.slot(targetReleaseSelect, "leading-icon", Icons.ROCKET_SOLID);
        appendSelectOption(targetReleaseSelect, "", Labels.t("cases.targetReleaseNone", "없음 (일반 케이스)"), firstActiveReleaseId.isEmpty());
        for (JSONValue rv : values(payload, "active_releases")) {
            JSONObject rel = rv.isObject();
            if (rel == null) continue;
            String rid = str(rel, "release_id").trim();
            if (rid.isEmpty()) continue;
            String ver = str(rel, "version").trim();
            String title = str(rel, "title").trim();
            String label = ver.isEmpty() ? rid : (ver + " · " + (title.isEmpty() ? rid : title));
            appendSelectOption(targetReleaseSelect, rid, label, rid.equals(firstActiveReleaseId));
        }
        setFieldValue(targetReleaseSelect, firstActiveReleaseId);

        HTMLElement autoMergeWrap = add(releaseGroup, "label", "");
        autoMergeWrap.className = "case-auto-merge-toggle";
        HTMLElement autoMergeLead = add(autoMergeWrap, "span", "");
        autoMergeLead.className = "case-auto-merge-lead";
        Icons.inline(autoMergeLead, Icons.CODE_BRANCH);
        HTMLElement autoMergeCopy = add(autoMergeLead, "span", "");
        autoMergeCopy.className = "case-auto-merge-copy";
        add(autoMergeCopy, "strong", Labels.t("cases.autoMergeOnVerifyLabel", "검증 완료 시 PR 자동 Merge"));
        HTMLElement autoMergeHint = add(autoMergeCopy, "small", Labels.t("cases.autoMergeRequiresReleaseHint", "대상 릴리즈를 선택하면 활성화됩니다 (미지정 시 main 직접 자동 머지 방지)."));
        HTMLElement autoMergeSwitch = add(autoMergeWrap, "md-switch", "");
        autoMergeSwitch.id = "new-case-auto-merge";
        autoMergeSwitch.setAttribute("icons", "");
        autoMergeSwitch.setAttribute("aria-label", Labels.t("cases.autoMergeOnVerifyLabel", "검증 완료 시 PR 자동 Merge"));
        SubscriptionBag createBag = SubscriptionBag.forCurrentPage();
        BehaviorSubject<String> targetRelease$ = BehaviorSubject.behavior(firstActiveReleaseId);
        BehaviorSubject<Boolean> autoMerge$ = BehaviorSubject.behavior(!firstActiveReleaseId.isEmpty());
        createBag.add(RxBindings.bindReleaseAutoMergeGuard(
                targetReleaseSelect, autoMergeSwitch, autoMergeWrap, autoMergeHint,
                Labels.t("cases.autoMergeRequiresReleaseHint", "대상 릴리즈를 선택하면 활성화됩니다 (미지정 시 main 직접 자동 머지 방지)."),
                targetRelease$, autoMerge$, null));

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
        HTMLElement advSum = add(advPanel, "summary", "");
        advSum.className = "rel-advanced-summary nerv-icon-inline";
        Icons.inline(advSum, Icons.GEARS, "sm");
        add(advSum, "span", Labels.t("cases.advanced", "고급 설정 (케이스 ID, 세션, 보안 구역, 이슈 참조, 비용 한도)"));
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
            draftZone = fieldValue(zoneSelect).trim();
            draftSeat = fieldValue(seatSelect).trim();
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
            host.createOpen = false;
            String pickedSess = (createSessTouched[0] || createSessBox.isCreatingNew()) ? createSessBox.currentSession() : "";
            String chosenRel = fieldValue(targetReleaseSelect).trim();
            draftSeat = "";
            Cases.currentGateway.createCase(cid, goal, details, fieldValue(seatSelect), pickedSess, fieldValue(zoneSelect), fieldValue(extInput), mins, cost, fieldValue(project), chosenRel, !chosenRel.isEmpty() && isSwitchSelected(autoMergeSwitch));
        }, true, Icons.PLUS, false).id = "submit-new-case";

        root().appendChild(panel);
    }

    static boolean isSwitchSelected(HTMLElement sw) {
        Object v = Js.asPropertyMap(sw).get("selected");
        if (v instanceof Boolean) return (Boolean) v;
        return sw.hasAttribute("selected");
    }

    static void setSwitchSelected(HTMLElement sw, boolean on) {
        Js.asPropertyMap(sw).set("selected", on);
        if (on) sw.setAttribute("selected", "");
        else sw.removeAttribute("selected");
    }

}
