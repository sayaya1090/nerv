package dev.sayaya.nerv.cases;

import dev.sayaya.nerv.components.Icons;
import dev.sayaya.nerv.components.Labels;
import dev.sayaya.nerv.components.SessionSuggestBox;

import com.google.gwt.core.client.EntryPoint;
import com.google.gwt.http.client.URL;
import com.google.gwt.json.client.JSONArray;
import com.google.gwt.json.client.JSONBoolean;
import com.google.gwt.json.client.JSONObject;
import com.google.gwt.json.client.JSONParser;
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


final class CaseAdvancedOpsPanel {
    final Cases host;
    private final Map<String, String> lastTaskLanes = new HashMap<>();
    private final Map<String, int[]> lastTaskLaneCounts = new HashMap<>();

    CaseAdvancedOpsPanel(Cases host) {
        this.host = host;
    }

    void renderAttachDocBox(HTMLElement cardEl, String caseId, List<String> openDecisionIds, JSONObject payload) {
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
        if (host.attachOpen) box.open = true;
        box.addEventListener("toggle", evt -> host.attachOpen = box.open);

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
        host.appendSelectOption(provSelect, "obsidian", "Obsidian Vault", !defaultWiki);
        host.appendSelectOption(provSelect, "confluence", "Confluence", defaultWiki);
        grid.appendChild(provSelect);

        HTMLElement srcInput = host.textField(grid, Labels.t("cases.s082", "Vault 또는 커넥터 이름"),
                defaultWiki ? (wikiConns.isEmpty() ? "ops-wiki" : wikiConns.get(0))
                        : (vaultNames.isEmpty() ? "team-vault" : vaultNames.get(0)),
                Icons.BOX_ARCHIVE);
        srcInput.id = "attach-doc-source";
        if (defaultWiki && !wikiConns.isEmpty()) setFieldValue(srcInput, wikiConns.get(0));
        else if (!defaultWiki && !vaultNames.isEmpty()) setFieldValue(srcInput, vaultNames.get(0));

        HTMLElement docInput = host.textField(grid, Labels.t("cases.s083", "파일 경로 또는 페이지 ID"),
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
        host.appendSelectOption(decSelect, "", Labels.t("cases.s085", "케이스 전체 참고 문서"), true);
        for (String did : openDecisionIds) {
            host.appendSelectOption(decSelect, did, did, false);
        }
        grid.appendChild(decSelect);

        HTMLElement actions = add(box, "div", "");
        actions.className = "form-actions";
        actionWithIcon(actions, Labels.t("cases.s086", "문서 스냅샷 연결"), () -> {
            String targetDoc = fieldValue(docInput).trim();
            if (targetDoc.isEmpty()) { docInput.focus(); return; }
            host.attachOpen = false;
            Cases.currentGateway.attachCaseDoc(caseId, fieldValue(provSelect), fieldValue(decSelect), fieldValue(srcInput), targetDoc);
        }, true, Icons.PLUS, false).id = "submit-attach-doc";

        cardEl.appendChild(box);
    }


    void renderAdvancedCaseOpsPanel(HTMLElement cardEl, String caseId, JSONObject row, JSONObject payload) {
        String caseZone = str(row, "zone").isEmpty() ? "secure" : str(row, "zone");
        boolean invEnabled = bool(payload, "investigate_enabled");
        boolean execEnabled = bool(payload, "execution_enabled");
        boolean pactRatified = bool(row, "pact_ratified");
        boolean canRatify = bool(row, "can_ratify_pact");
        String pactId = str(row, "pact_id");
        String ratifyDecId = str(row, "ratify_decision_id");
        List<JSONObject> compatibleSeats = host.compatibleSeatsForCase(payload, caseZone);
        String assignedSeat = str(row, "assigned_seat");
        String assignedSess = str(row, "assigned_session");
        String[] seatAndDel = host.resolveDefaultSeatAndDelegate(compatibleSeats, assignedSeat);
        final String defaultSeat = seatAndDel[0];
        final String defaultDel = seatAndDel[1];
        String initDefaultBranch = host.resolveDefaultBranchForSeat(payload, defaultSeat);

        HTMLDetailsElement box = (HTMLDetailsElement) DomGlobal.document.createElement("details");
        box.className = "inquiry-box case-ops-panel";
        if (host.opsOpen || canRatify || pactRatified) box.open = true;
        box.addEventListener("toggle", evt -> host.opsOpen = box.open);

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
            seatField.setAttribute("label", Labels.t("cases.s089", "조사 컴패니언"));
            Icons.slot(seatField, "leading-icon", Icons.SERVER);
            for (int i = 0; i < compatibleSeats.size(); i++) {
                JSONObject st = compatibleSeats.get(i);
                String sid = str(st, "seat_id");
                String del = str(st, "delegate").trim();
                host.appendSelectOption(seatField, sid, del.isEmpty() || del.equalsIgnoreCase(seatDisplayName(st)) ? seatDisplayName(st) : (seatDisplayName(st) + " (" + del + ")"), sid.equals(defaultSeat));
            }
            invGrid.appendChild(seatField);
        } else {
            seatField = host.textField(invGrid, Labels.t("cases.s089", "조사 컴패니언"), defaultSeat, Icons.SERVER);
            seatField.id = "inv-seat";
            setFieldValue(seatField, defaultSeat);
        }

        String defaultCaseSess = host.sessionForSeat(row, payload, defaultSeat);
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

        Cases.SessionPicker invSessPicker = host.buildSessionPicker(
                invGrid,
                "inv-session-select",
                "inv-session-input",
                Labels.t("cases.s184", "담당 세션 선택"),
                defaultSeat,
                host.collectSessionsForCaseAndSeat(row, payload, defaultSeat, defaultCaseSess),
                defaultCaseSess,
                newSess -> maybeSyncStarterPact.accept(fieldValue(seatField).trim().isEmpty() ? defaultSeat : fieldValue(seatField).trim(), newSess)
        );
        seatField.addEventListener("change", evt -> {
            String curSeat = fieldValue(seatField).trim();
            if (!curSeat.isEmpty()) {
                String nextSess = host.sessionForSeat(row, payload, curSeat);
                invSessPicker.refreshOptions(curSeat, host.collectSessionsForCaseAndSeat(row, payload, curSeat, nextSess), nextSess);
                maybeSyncStarterPact.accept(curSeat, invSessPicker.currentSession());
            }
        });

        HTMLElement evRefInput = host.textField(invGrid, Labels.t("cases.s092", "판단 근거 참조 ID (선택)"), "repro-trace", Icons.FILE_LINES);
        evRefInput.id = "inv-evidence";

        HTMLElement qInput = host.textareaField(invGrid, Labels.t("cases.s090", "조사 가설 및 질문"),
                Labels.t("cases.s091", "예: 주문 목록 API에서 N+1 쿼리가 발생하는 호출 지점과 재현 조건을 확인해 줘"), 4);
        qInput.id = "inv-question";
        qInput.classList.add("form-span-full");

        HTMLElement findingsBox = add(box, "div", "");
        findingsBox.className = "investigate-findings";
        Runnable renderFindings = () -> {
            findingsBox.textContent = "";
            String f = host.lastFindingsByCase.get(caseId);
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
            host.opsOpen = true;
            Cases.currentGateway.investigateCase(caseId, sid, sess, q, fieldValue(evRefInput), jsonStr -> {
                JSONObject res = parse(jsonStr);
                String txt = str(res, "findings");
                if (!txt.isEmpty()) {
                    host.lastFindingsByCase.put(caseId, txt);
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
        HTMLElement pactIdField = host.textField(pactMetaGrid, Labels.t("cases.pactId", "실행 계획 ID"), suggestedPactId, Icons.FILE_LINES);
        pactIdField.id = "pact-visual-id";
        setFieldValue(pactIdField, suggestedPactId);

        HTMLElement pactBlastField = host.textField(pactMetaGrid, Labels.t("cases.pactBlast", "영향 범위 (쉼표 구분)"), "services/**", Icons.FOLDER_OPEN);
        pactBlastField.id = "pact-visual-blast";
        setFieldValue(pactBlastField, "services/**");

        HTMLElement pactCompatSelect = (HTMLElement) DomGlobal.document.createElement("md-outlined-select");
        pactCompatSelect.id = "pact-visual-compat";
        pactCompatSelect.setAttribute("label", Labels.t("cases.pactCompat", "호환성 정책"));
        host.appendSelectOption(pactCompatSelect, "backward_compatible", Labels.t("cases.pactCompatBack", "하위 호환 유지"), true);
        host.appendSelectOption(pactCompatSelect, "breaking", Labels.t("cases.pactCompatBreak", "호환성 변경 포함 (Breaking)"), false);
        pactMetaGrid.appendChild(pactCompatSelect);

        HTMLElement pactRollbackSelect = (HTMLElement) DomGlobal.document.createElement("md-outlined-select");
        pactRollbackSelect.id = "pact-visual-rollback";
        pactRollbackSelect.setAttribute("label", Labels.t("cases.pactRollback", "Rollback 전략"));
        host.appendSelectOption(pactRollbackSelect, "instant_git_revert", Labels.t("cases.pactRbGit", "즉시 Git 되돌리기"), true);
        host.appendSelectOption(pactRollbackSelect, "feature_flag_off", Labels.t("cases.pactRbFlag", "기능 플래그 끄기"), false);
        host.appendSelectOption(pactRollbackSelect, "manual_rollback", Labels.t("cases.pactRbManual", "수동 Rollback"), false);
        pactMetaGrid.appendChild(pactRollbackSelect);

        HTMLElement pactDecInput = host.textField(pactMetaGrid, Labels.t("cases.s098", "승인 결정 ID (선택)"), "dec_ratify_" + suggestedPactId, Icons.SHIELD_CHECK);
        pactDecInput.id = "pact-decision-id";
        pactDecInput.classList.add("form-span-full");

        // Task list builder
        HTMLElement taskListHeader = add(box, "div", "");
        taskListHeader.className = "pact-tasks-head";
        add(taskListHeader, "strong", Labels.t("cases.pactTasksTitle", "실행 작업"));
        HTMLElement taskListWrap = add(box, "div", "");
        taskListWrap.id = "pact-tasks-list";
        taskListWrap.className = "pact-tasks-list";
        taskListWrap.setAttribute("data-guide-json", "true");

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
            t0.put("non_goals", new JSONString(Labels.t("cases.pactDefaultNonGoal", "비호환 스키마 변경 금지")));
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

                HTMLElement tidInput = host.textField(tGrid, Labels.t("cases.pactTaskId", "작업 ID"), "t" + (ti + 1) + "_impl", Icons.CODE_BRANCH);
                tidInput.classList.add("pact-task-id");
                setFieldValue(tidInput, str(td, "task_id"));
                tidInput.addEventListener("input", evt -> { td.put("task_id", new JSONString(fieldValue(tidInput).trim())); syncVisualToJson.run(); });

                HTMLElement tSeatSelect = (HTMLElement) DomGlobal.document.createElement("md-outlined-select");
                tSeatSelect.className = "pact-task-seat";
                tSeatSelect.setAttribute("label", Labels.t("cases.pactTaskSeat", "컴패니언"));
                String curSeatVal = str(td, "seat");
                if (compatibleSeats.isEmpty()) {
                    host.appendSelectOption(tSeatSelect, curSeatVal.isEmpty() ? defaultSeat : curSeatVal, curSeatVal.isEmpty() ? defaultSeat : curSeatVal, true);
                } else {
                    for (int si = 0; si < compatibleSeats.size(); si++) {
                        JSONObject st = compatibleSeats.get(si);
                        String sid = str(st, "seat_id");
                        String del = str(st, "delegate");
                        host.appendSelectOption(tSeatSelect, sid, del.isEmpty() || del.equalsIgnoreCase(seatDisplayName(st)) ? seatDisplayName(st) : (seatDisplayName(st) + " (" + del + ")"), sid.equals(curSeatVal) || (curSeatVal.isEmpty() && si == 0));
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
                tClassSelect.className = "pact-task-class";
                tClassSelect.setAttribute("label", Labels.t("cases.pactTaskClass", "작업 유형"));
                String curCls = str(td, "task_class");
                host.appendSelectOption(tClassSelect, "patch_small", Labels.t("cases.pactClsPatch", "소규모 패치 (patch_small)"), "patch_small".equals(curCls) || curCls.isEmpty());
                host.appendSelectOption(tClassSelect, "feature_impl", Labels.t("cases.pactClsFeat", "기능 구현 (feature_impl)"), "feature_impl".equals(curCls));
                host.appendSelectOption(tClassSelect, "refactor", Labels.t("cases.pactClsRef", "리팩터링 (refactor)"), "refactor".equals(curCls));
                host.appendSelectOption(tClassSelect, "verify_only", Labels.t("cases.pactClsVer", "검증 전용 (verify_only)"), "verify_only".equals(curCls));
                tClassSelect.addEventListener("change", evt -> { td.put("task_class", new JSONString(fieldValue(tClassSelect).trim())); syncVisualToJson.run(); });
                tGrid.appendChild(tClassSelect);

                HTMLElement tModeSelect = (HTMLElement) DomGlobal.document.createElement("md-outlined-select");
                tModeSelect.className = "pact-task-mode";
                tModeSelect.setAttribute("label", Labels.t("cases.pactTaskMode", "실행 모드"));
                String curMode = str(td, "mode");
                host.appendSelectOption(tModeSelect, "cell_execute", Labels.t("cases.pactModeExec", "격리 코드 수정 (cell_execute)"), !"read_only".equals(curMode));
                host.appendSelectOption(tModeSelect, "read_only", Labels.t("cases.pactModeRead", "읽기 전용 분석 (read_only)"), "read_only".equals(curMode));
                tModeSelect.addEventListener("change", evt -> { td.put("mode", new JSONString(fieldValue(tModeSelect).trim())); syncVisualToJson.run(); });
                tGrid.appendChild(tModeSelect);

                HTMLElement tMinInput = host.textField(tGrid, Labels.t("cases.pactTaskMin", "시간 한도 (분)"), "15", Icons.CLOCK);
                tMinInput.classList.add("pact-task-min");
                tMinInput.setAttribute("type", "number");
                setFieldValue(tMinInput, str(td, "max_minutes").isEmpty() ? "15" : str(td, "max_minutes"));
                tMinInput.addEventListener("input", evt -> { td.put("max_minutes", new JSONString(fieldValue(tMinInput).trim())); syncVisualToJson.run(); });

                HTMLElement tRunnerInput = host.textField(tGrid, Labels.t("cases.pactTaskVerify", "검증 러너 (선택)"), "go-test", Icons.CIRCLE_CHECK_SOLID);
                tRunnerInput.classList.add("pact-task-runner");
                setFieldValue(tRunnerInput, str(td, "verify_runner"));
                tRunnerInput.addEventListener("input", evt -> { td.put("verify_runner", new JSONString(fieldValue(tRunnerInput).trim())); syncVisualToJson.run(); });

                HTMLElement tNonGoalsInput = host.textField(tGrid, Labels.t("cases.pactTaskNonGoals", "금지 사항 (쉼표 구분)"),
                Labels.t("cases.pactDefaultNonGoal", "비호환 스키마 변경 금지"), Icons.BAN);
                tNonGoalsInput.classList.add("form-span-full");
                tNonGoalsInput.classList.add("pact-task-non-goals");
                setFieldValue(tNonGoalsInput, str(td, "non_goals"));
                tNonGoalsInput.addEventListener("input", evt -> { td.put("non_goals", new JSONString(fieldValue(tNonGoalsInput))); syncVisualToJson.run(); });

                if ("secure".equals(caseZone)) {
                    HTMLElement protLabel = add(tGrid, "label", "");
                    protLabel.className = "pact-protected-toggle form-span-full";
                    HTMLElement protCb = add(protLabel, "md-checkbox", "");
                    setChecked(protCb, bool(td, "allow_protected_paths"));
                    protCb.addEventListener("change", evt -> {
                        td.put("allow_protected_paths", JSONBoolean.getInstance(isChecked(protCb)));
                        syncVisualToJson.run();
                    });
                    add(protLabel, "span", Labels.t("cases.pactAllowProtected", ".github/workflows 등 보호 경로 쓰기 예외 포함 (수신함 고위험 승인 필수)"));
                }
            }
        };

        taskListWrap.addEventListener("nerv-guide-fill", evt -> {
            String rawJson = taskListWrap.getAttribute("data-guide-value");
            if (rawJson == null || rawJson.trim().isEmpty()) return;
            try {
                JSONValue parsed = JSONParser.parseStrict(rawJson.trim());
                JSONArray arr = parsed == null ? null : parsed.isArray();
                if (arr == null || arr.size() == 0) return;
                List<JSONObject> nextTasks = new ArrayList<>();
                for (int i = 0; i < arr.size(); i++) {
                    JSONObject item = arr.get(i) == null ? null : arr.get(i).isObject();
                    if (item == null) continue;
                    JSONObject nt = new JSONObject();
                    String tid = str(item, "task_id").trim();
                    if (tid.isEmpty()) tid = "t" + (nextTasks.size() + 1) + "_impl";
                    String tcls = str(item, "task_class").trim();
                    if (tcls.isEmpty()) tcls = "patch_small";
                    String tseat = str(item, "seat").trim();
                    if (tseat.isEmpty()) tseat = defaultSeat;
                    String tdel = str(item, "delegate").trim();
                    if (tdel.isEmpty()) {
                        for (JSONObject st : compatibleSeats) {
                            if (tseat.equals(str(st, "seat_id"))) {
                                tdel = str(st, "delegate");
                                break;
                            }
                        }
                        if (tdel.isEmpty()) tdel = defaultDel;
                    }
                    String tmode = str(item, "mode").trim();
                    if (tmode.isEmpty()) tmode = str(item, "execution_mode").trim();
                    if (tmode.isEmpty()) tmode = "cell_execute";
                    String tmin = str(item, "max_minutes").trim();
                    if (tmin.isEmpty()) tmin = "15";
                    String tretry = str(item, "max_retries").trim();
                    if (tretry.isEmpty()) tretry = "1";
                    String trunner = str(item, "verify_runner").trim();
                    String tng = str(item, "non_goals");
                    if (tng.isEmpty() && item.get("non_goals") != null && item.get("non_goals").isArray() != null) {
                        JSONArray ngArr = item.get("non_goals").isArray();
                        List<String> ngParts = new ArrayList<>();
                        for (int j = 0; j < ngArr.size(); j++) {
                            if (ngArr.get(j) != null && ngArr.get(j).isString() != null) {
                                String s = ngArr.get(j).isString().stringValue().trim();
                                if (!s.isEmpty()) ngParts.add(s);
                            }
                        }
                        tng = String.join(", ", ngParts);
                    }
                    nt.put("task_id", new JSONString(tid));
                    nt.put("task_class", new JSONString(tcls));
                    nt.put("seat", new JSONString(tseat));
                    nt.put("delegate", new JSONString(tdel));
                    nt.put("mode", new JSONString(tmode));
                    nt.put("max_minutes", new JSONString(tmin));
                    nt.put("max_retries", new JSONString(tretry));
                    nt.put("verify_runner", new JSONString(trunner));
                    nt.put("non_goals", new JSONString(tng));
                    nt.put("allow_protected_paths", JSONBoolean.getInstance(bool(item, "allow_protected_paths")));
                    nextTasks.add(nt);
                }
                if (!nextTasks.isEmpty()) {
                    draftTasks.clear();
                    draftTasks.addAll(nextTasks);
                    renderTaskCards[0].run();
                    syncVisualToJson.run();
                }
            } catch (Exception ignored) {}
        });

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
            host.opsOpen = true;
            Cases.currentGateway.submitCasePact(caseId, raw, fieldValue(pactDecInput));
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
        HTMLElement branchInput = host.textField(runGrid, Labels.t("cases.s107", "통합 대상 브랜치"), initDefaultBranch, Icons.CODE_BRANCH);
        branchInput.id = "run-target-branch";
        setFieldValue(branchInput, initDefaultBranch);
        final boolean[] overrideRunSession = {false};
        Cases.SessionPicker runSessPicker = host.buildSessionPicker(
                runGrid,
                "run-session-select",
                "run-session-input",
                Labels.t("cases.s187", "작업 담당 세션"),
                defaultSeat,
                host.collectSessionsForCaseAndSeat(row, payload, defaultSeat, defaultCaseSess),
                defaultCaseSess,
                selected -> overrideRunSession[0] = true
        );

        HTMLElement runActions = add(box, "div", "");
        runActions.className = "form-actions";
        if (!pactId.isEmpty() && !pactRatified && !canRatify) {
            actionWithIcon(runActions, Labels.t("cases.s109", "결정 수신함에서 승인하기"), () -> Cases.currentGateway.go("/inbox"), false, Icons.ARROW_RIGHT, true);
        }
        if (canRatify) {
            actionWithIcon(runActions, Labels.t("cases.s106", "실행 계획 승인"), () -> {
                host.opsOpen = true;
                Cases.currentGateway.ratifyCasePact(caseId, ratifyDecId);
            }, true, Icons.SHIELD_CHECK_SOLID, false).id = "ratify-pact-btn";
        }
        if (pactRatified) {
            HTMLElement runBtn = actionWithIcon(runActions, Labels.t("cases.s108", "격리 작업공간 실행 및 검증"), () -> {
                host.opsOpen = true;
                String chosenRunSess = overrideRunSession[0] ? runSessPicker.currentSession() : "";
                Cases.currentGateway.runCase(caseId, fieldValue(branchInput), chosenRunSess, jsonStr -> {});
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


    static String buildStructuredPactJson(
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
              .append("        \"so_that\": \"").append(Labels.t("cases.pactDefaultSoThat", "이종 교차 검증 및 통합 병합")).append("\"\n")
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

    static int parsePositiveInt(String raw, int fallback) {
        if (raw == null || raw.trim().isEmpty()) return fallback;
        try {
            int v = Integer.parseInt(raw.trim());
            return v > 0 ? v : fallback;
        } catch (Exception e) {
            return fallback;
        }
    }

    static String csvToJsonStringArray(String csv, String fallbackItem) {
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

    static String buildStarterPactJson(String caseId, String caseZone, String pactId, String seatId, String delegate, String sessionId) {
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
                + "      \"non_goals\": [\"" + Labels.t("cases.pactDefaultNonGoal", "비호환 스키마 변경 금지") + "\"],\n"
                + "      \"local_outputs\": [],\n"
                + "      \"publish_artifacts\": [],\n"
                + "      \"handoff\": {\n"
                + "        \"answer_as\": \"diff_and_test_report\",\n"
                + "        \"so_that\": \"" + Labels.t("cases.pactDefaultSoThat", "이종 교차 검증 및 통합 병합") + "\"\n"
                + "      },\n"
                + "      \"budget\": {\"max_minutes\": 15, \"max_tokens\": 24000, \"max_retries\": 1},\n"
                + "      \"verify_cmds\": [{\"runner_id\": \"go-test\", \"cwd\": \".\"}]\n"
                + "    }\n"
                + "  ]\n"
                + "}";
    }

    static String escapeJsonStr(String s) {
        if (s == null) return "";
        return s.replace("\\", "\\\\").replace("\"", "\\\"");
    }


    void renderPactDagAndKanban(String caseId, String pactId, List<JSONValue> dagRaw) {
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
        boolean hadPriorCase = lastTaskLaneCounts.containsKey(caseId);
        int[] nextLaneCounts = new int[4];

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
            String badge = host.dagStatusLabel(status, isDecision);
            String tone = host.dagStatusTone(status);
            Runnable nav = isDecision && "blocked".equals(status) ? () -> Cases.currentGateway.go("/inbox") : null;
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
            String laneKey;
            if ("blocked".equals(status)) {
                targetLane = laneBlocked;
                laneKey = "blocked";
                nextLaneCounts[0]++;
            } else if ("running".equals(status)) {
                targetLane = laneRunning;
                laneKey = "running";
                nextLaneCounts[2]++;
            } else if ("passed".equals(status) || "failed".equals(status)) {
                targetLane = laneDone;
                laneKey = "done";
                nextLaneCounts[3]++;
            } else {
                targetLane = lanePending;
                laneKey = "pending";
                nextLaneCounts[1]++;
            }

            HTMLElement item = subCardIn(targetLane, nodeCode, label, badge, tone);
            String prevLane = lastTaskLanes.put(caseId + ":" + nid, laneKey);
            if (hadPriorCase && (prevLane == null || !prevLane.equals(laneKey))) {
                item.classList.add("nerv-card-entering");
                DomGlobal.setTimeout(args -> item.classList.remove("nerv-card-entering"), 240);
            }
            if (!sub.isEmpty()) field(item, isDecision ? Labels.t("cases.s037", "결정 분류") : Labels.t("cases.s038", "컴패니언"), sub);
            if (!depLabels.isEmpty()) field(item, Labels.t("cases.s039", "선행 조건"), String.join(", ", depLabels));
        }

        finishKanban(lanes);
        int[] prevLaneCounts = lastTaskLaneCounts.put(caseId, nextLaneCounts);
        if (prevLaneCounts != null) {
            HTMLElement[] taskLanes = new HTMLElement[]{laneBlocked, lanePending, laneRunning, laneDone};
            for (int i = 0; i < taskLanes.length; i++) {
                if (prevLaneCounts[i] > 0 && nextLaneCounts[i] == 0) {
                    elemental2.dom.Element emptyEl = taskLanes[i].querySelector(".lane-empty");
                    if (emptyEl != null) {
                        emptyEl.classList.add("nerv-empty-entering");
                        final elemental2.dom.Element animEmpty = emptyEl;
                        DomGlobal.setTimeout(args -> animEmpty.classList.remove("nerv-empty-entering"), 240);
                    }
                }
            }
        }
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


}
