package dev.sayaya.nerv.seats;

import dev.sayaya.nerv.components.Icons;
import dev.sayaya.nerv.components.Labels;

import com.google.gwt.core.client.EntryPoint;
import com.google.gwt.json.client.JSONObject;
import com.google.gwt.json.client.JSONValue;
import dev.sayaya.nerv.bridge.Host;
import elemental2.dom.DomGlobal;
import elemental2.dom.HTMLDetailsElement;
import elemental2.dom.HTMLElement;
import elemental2.dom.KeyboardEvent;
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
    private boolean askOpen = false;
    private String activeAskSeat = "";
    private String activeAskSession = "default";
    private final Map<String, List<JSONObject>> loadedResumeTurns = new HashMap<>();
    private final Set<String> fetchedResumeKeys = new LinkedHashSet<>();

    public void onModuleLoad() { Host.register("seats", this::render); }

    private void render(String source, String detail) {
        JSONObject payload = parse(source);
        JSONObject dossiers = obj(payload, "dossiers");
        boolean canManage = Host.canManage();
        final Runnable[] focusSeatInConsole = new Runnable[]{null};
        final String[] targetSeatBucket = new String[]{""};
        if (canManage) {
            renderProvisionSeatPanel(payload);
            renderDirectSeatConsolePanel(payload, targetSeatBucket, focusSeatInConsole);
        }
        int seatCards = 0;
        for (JSONValue value : values(payload, "seats")) {
            JSONObject row = value.isObject();
            if (row == null) continue;
            seatCards++;
            String seatId = str(row, "seat_id"), seatZone = str(row, "zone");
            String archId = str(row, "archetype_id");
            HTMLElement c = card(archId, seatId, seatZone);
            c.setAttribute("data-seat-card", seatId);
            field(c, Labels.t("seats.s001", "에이전트 런타임"), str(row, "delegate"));
            field(c, Labels.t("seats.s002", "모델"), str(row, "model"));
            field(c, Labels.t("seats.s003", "모델 연결 프로필"), str(row, "endpoint_profile"));
            field(c, Labels.t("seats.s004", "저장소"), str(row, "repo_id"));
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
                field(c, Labels.t("seats.requiredCaps", "필수 능력"), String.join(", ", seatReqCapLabels));
            }
            String curInst = str(row, "instructions");
            if (!curInst.isEmpty()) {
                field(c, Labels.t("seats.instructions", "행동 지침"), curInst);
            }
            for (JSONValue item : values(row, "allowed_namespaces")) {
                if (item.isString() != null) {
                    field(c, Labels.t("seats.s005", "담당 범위"), item.isString().stringValue());
                }
            }

            if (canManage) {
                renderSeatSwitchBox(c, payload, seatId, archId, seatZone, str(row, "delegate"), str(row, "endpoint_profile"), str(row, "model"), curInst, seatReqCaps);
            }

            JSONObject dos = obj(dossiers, seatId);
            if (dos != null) {
                HTMLElement panel = add(c, "div", "");
                panel.className = "dossier-panel";
                add(panel, "h3", Labels.t("seats.s006", "에이전트 지식"));
                JSONObject budgets = obj(dos, "budgets");
                double activeTok = num(dos, "active_tokens");
                double maxTok = budgets != null ? num(budgets, "max_active_tokens") : 4096;
                field(panel, Labels.t("seats.s007", "지식 토큰 한도"), Math.round(activeTok) + " / " + Math.round(maxTok > 0 ? maxTok : 4096) + Labels.t("seats.s008", " 토큰"));
                progress(panel, activeTok, maxTok > 0 ? maxTok : 4096);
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
                        HTMLElement hl = add(item, "div", (pinned ? Labels.t("seats.s013", "[고정 규칙] ") : Labels.t("seats.s014", "[교정 규칙] ")) + rule);
                        hl.setAttribute("slot", "headline");
                        HTMLElement delBtn = add(item, "md-text-button", Labels.t("seats.s015", "원칙 삭제"));
                        delBtn.setAttribute("slot", "end");
                        delBtn.className = "prune-btn";
                        Icons.slot(delBtn, "icon", Icons.TRASH_CAN);
                        delBtn.addEventListener("click", evt -> Host.prune(seatId, seatZone, entryId, rule));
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
                        HTMLElement hl = add(item, "div", "[" + str(prin, "applies_when") + "] " + claim);
                        hl.setAttribute("slot", "headline");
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
                        HTMLElement delBtn = add(item, "md-text-button", Labels.t("seats.s015", "원칙 삭제"));
                        delBtn.setAttribute("slot", "end");
                        delBtn.className = "prune-btn";
                        Icons.slot(delBtn, "icon", Icons.TRASH_CAN);
                        delBtn.addEventListener("click", evt -> Host.prune(seatId, seatZone, entryId, claim));
                    }
                }
            }
            if (canManage) {
                HTMLElement foot = add(c, "footer", "");
                HTMLElement askBtn = actionWithIcon(foot, Labels.t("seats.s043", "에이전트에게 질문"), () -> {
                    targetSeatBucket[0] = seatId;
                    if (focusSeatInConsole[0] != null) focusSeatInConsole[0].run();
                }, false, Icons.COMMENT_QUESTION, false);
                askBtn.classList.add("ask-seat-shortcut-btn");
                HTMLElement dreamBtn = actionWithIcon(foot, Labels.t("seats.s030", "에이전트 지식 정리"),
                        () -> Host.dreamSeat(seatId, seatZone), false, Icons.LIGHTBULB, false);
                dreamBtn.classList.add("dream-seat-btn");
            }
        }
        if (seatCards == 0) {
            empty(detail.isEmpty() ? Labels.t("seats.s016", "등록된 담당 에이전트가 없습니다.") : Labels.t("seats.s017", "이 보안 구역에서 해당 항목을 찾을 수 없습니다."));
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
        add(sum, "span", Labels.t("seats.s018", "담당 에이전트 등록"));

        HTMLElement grid = add(panel, "div", "");
        grid.className = "form-grid";

        HTMLElement idInput = seatTextField(grid, "new-seat-id", Labels.t("seats.s019", "담당 에이전트 ID (예: billing-api)"), "billing-api", Icons.SERVER);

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
        routeSelect.classList.add("form-span-2");
        routeSelect.setAttribute("label", Labels.t("seats.route", "실행 구성"));
        routeSelect.setAttribute("aria-label", Labels.t("seats.route", "실행 구성"));
        Icons.slot(routeSelect, "leading-icon", Icons.GEARS);
        grid.appendChild(routeSelect);

        List<String> repoIds = new ArrayList<>();
        for (JSONValue rv : values(payload, "repos")) {
            if (rv.isString() != null && !rv.isString().stringValue().trim().isEmpty()) {
                repoIds.add(rv.isString().stringValue().trim());
            }
        }
        HTMLElement repoSelect = (HTMLElement) DomGlobal.document.createElement("md-outlined-select");
        repoSelect.id = "new-seat-repo";
        repoSelect.setAttribute("label", Labels.t("seats.s004", "저장소"));
        Icons.slot(repoSelect, "leading-icon", Icons.CODE_BRANCH);
        appendSeatOption(repoSelect, "", Labels.t("seats.defaultRepo", "기본 저장소"), true);
        for (String rid : repoIds) {
            appendSeatOption(repoSelect, rid, rid, false);
        }
        if (repoIds.isEmpty()) {
            repoSelect.setAttribute("hidden", "");
        }
        grid.appendChild(repoSelect);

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

        HTMLElement instructions = seatTextField(grid, "new-seat-instructions", Labels.t("seats.instructions", "행동 지침"), "", Icons.FILE_LINES);
        instructions.classList.add("form-span-full");
        instructions.setAttribute("type", "textarea");
        instructions.setAttribute("rows", "3");
        instructions.setAttribute("maxlength", "4000");

        Set<String> selectedCaps = new LinkedHashSet<>();
        List<JSONObject> matches = new ArrayList<>();
        HTMLElement actions = add(panel, "div", "");
        actions.className = "form-actions";
        HTMLElement submit = actionWithIcon(actions, Labels.t("seats.s026", "담당 에이전트 등록"), () -> {
            String sid = fieldValue(idInput).trim();
            String ns = fieldValue(nsInput).trim();
            if (sid.isEmpty()) { idInput.focus(); return; }
            if (ns.isEmpty()) { nsInput.focus(); return; }
            if (matches.isEmpty()) return;
            int routeIdx = 0;
            try {
                routeIdx = Integer.parseInt(fieldValue(routeSelect).trim());
            } catch (NumberFormatException ignored) {}
            if (routeIdx < 0 || routeIdx >= matches.size()) routeIdx = 0;
            JSONObject choice = matches.get(routeIdx);
            String chosenZone = str(choice, "zone");
            String chosenRepo = "secure".equals(chosenZone) ? fieldValue(repoSelect).trim() : "";
            String reqCapsCsv = String.join(",", selectedCaps);
            addOpen = false;
            Host.provisionSeat(
                    sid,
                    fieldValue(templateSelect),
                    chosenZone,
                    str(choice, "delegate"),
                    str(choice, "endpoint"),
                    str(choice, "model"),
                    ns,
                    fieldValue(instructions),
                    chosenRepo,
                    reqCapsCsv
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

            for (JSONValue v : values(payload, "template_routes")) {
                JSONObject r = v.isObject();
                if (r == null || !id.equals(str(r, "template"))) continue;
                if (!routeSupportsAll(r, selectedCaps)) continue;
                String model = str(r, "model");
                if (model.isEmpty()) model = Labels.t("seats.defaultModel", "기본 모델");
                String label = str(r, "delegate") + " / " + model + " / " + str(r, "endpoint") + " / " + str(r, "zone");
                int idx = matches.size();
                appendSeatOption(routeSelect, String.valueOf(idx), label, idx == 0);
                matches.add(r);
            }
            if (!matches.isEmpty()) {
                setFieldValue(routeSelect, "0");
                String firstZone = str(matches.get(0), "zone");
                if (!repoIds.isEmpty() && "secure".equals(firstZone)) repoSelect.removeAttribute("hidden");
                else repoSelect.setAttribute("hidden", "");
                capHint.removeAttribute("data-tone");
                capHint.textContent = summaryText;
                submit.removeAttribute("disabled");
            } else {
                repoSelect.setAttribute("hidden", "");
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
            if (idx >= 0 && idx < matches.size() && !repoIds.isEmpty() && "secure".equals(str(matches.get(idx), "zone"))) {
                repoSelect.removeAttribute("hidden");
            } else {
                repoSelect.setAttribute("hidden", "");
            }
        });
        rebuildCapabilityChips.run();
        refreshRoutes.run();
        root().appendChild(panel);
    }

    private void renderDirectSeatConsolePanel(JSONObject payload, String[] targetSeatBucket, Runnable[] focusSeatOut) {
        List<JSONObject> seatRows = new ArrayList<>();
        List<String> seatIds = new ArrayList<>();
        for (JSONValue v : values(payload, "seats")) {
            JSONObject r = v.isObject();
            if (r == null || str(r, "seat_id").isEmpty()) continue;
            seatRows.add(r);
            seatIds.add(str(r, "seat_id"));
        }
        if (seatRows.isEmpty()) return;
        if (activeAskSeat.isEmpty() || !seatIds.contains(activeAskSeat)) {
            activeAskSeat = seatIds.get(0);
        }
        if (activeAskSession == null || activeAskSession.trim().isEmpty()) {
            activeAskSession = "default";
        }

        JSONObject inquiriesMap = obj(payload, "inquiries");
        JSONObject seatSessionsMap = obj(payload, "seat_sessions");
        JSONObject seatSessionMetaMap = obj(payload, "seat_session_meta");
        final boolean[] creatingNewSession = new boolean[]{false};

        HTMLDetailsElement panel = (HTMLDetailsElement) DomGlobal.document.createElement("details");
        panel.className = "flow-panel form-panel seat-console-panel";
        if (askOpen) panel.open = true;

        HTMLElement sum = add(panel, "summary", "");
        sum.className = "form-summary";
        Icons.inline(sum, Icons.COMMENT_QUESTION);
        add(sum, "span", Labels.t("seats.s031", "담당 에이전트에게 질문 및 사전 브리핑 (멀티세션 지원)"));

        HTMLElement grid = add(panel, "div", "");
        grid.className = "form-grid";

        HTMLElement seatSelect = (HTMLElement) DomGlobal.document.createElement("md-outlined-select");
        seatSelect.id = "ask-seat-select";
        seatSelect.setAttribute("label", Labels.t("seats.s032", "질문할 담당 에이전트"));
        Icons.slot(seatSelect, "leading-icon", Icons.USERS);
        for (JSONObject r : seatRows) {
            String sid = str(r, "seat_id");
            String label = sid + " (" + str(r, "archetype_id") + " / " + str(r, "delegate") + " / " + str(r, "zone") + ")";
            appendSeatOption(seatSelect, sid, label, sid.equals(activeAskSeat));
        }
        grid.appendChild(seatSelect);

        HTMLElement sessionSelect = (HTMLElement) DomGlobal.document.createElement("md-outlined-select");
        sessionSelect.id = "ask-seat-session-select";
        sessionSelect.setAttribute("label", Labels.t("seats.s045", "대화 세션 선택"));
        Icons.slot(sessionSelect, "leading-icon", Icons.CODE_BRANCH);
        grid.appendChild(sessionSelect);

        HTMLElement sessionInput = seatTextField(grid, "ask-seat-session",
                Labels.t("seats.s047", "새 세션 ID"), "s-2", Icons.CODE_BRANCH);
        setFieldValue(sessionInput, activeAskSession);
        sessionInput.setAttribute("hidden", "");

        HTMLElement chipRow = add(panel, "div", "");
        chipRow.className = "session-chips";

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

        HTMLElement actions = add(composer, "div", "");
        actions.className = "form-actions chat-composer-actions";

        Runnable sendMessage = () -> {
            String sid = fieldValue(seatSelect).trim();
            String selSess = fieldValue(sessionSelect).trim();
            String sess = "__new__".equals(selSess) || creatingNewSession[0]
                    ? fieldValue(sessionInput).trim()
                    : (selSess.isEmpty() ? fieldValue(sessionInput).trim() : selSess);
            String q = fieldValue(qInput).trim();
            if (sid.isEmpty()) sid = activeAskSeat;
            if (sess.isEmpty()) sess = "default";
            if (q.isEmpty()) { qInput.focus(); return; }
            activeAskSeat = sid;
            activeAskSession = sess;
            creatingNewSession[0] = false;
            askOpen = true;
            setFieldValue(qInput, "");
            Host.askSeat(sid, sess, q, resJson -> {});
        };
        qInput.addEventListener("keydown", evt -> {
            KeyboardEvent ke = Js.uncheckedCast(evt);
            if ("Enter".equals(ke.key) && (ke.ctrlKey || ke.metaKey)) {
                evt.preventDefault();
                sendMessage.run();
            }
        });
        actionWithIcon(actions, Labels.t("seats.s036", "질문 보내기"), sendMessage, true, Icons.PAPER_PLANE, false).id = "submit-seat-ask";

        panel.addEventListener("toggle", evt -> {
            askOpen = panel.open;
            if (panel.open) {
                DomGlobal.requestAnimationFrame(ts -> thread.scrollTop = thread.scrollHeight);
            }
        });

        final Runnable[] redrawTranscript = new Runnable[]{null};
        redrawTranscript[0] = () -> {
            while (chipRow.firstChild != null) chipRow.removeChild(chipRow.firstChild);
            while (thread.firstChild != null) thread.removeChild(thread.firstChild);
            while (sessionSelect.firstChild != null) sessionSelect.removeChild(sessionSelect.firstChild);
            Icons.slot(sessionSelect, "leading-icon", Icons.CODE_BRANCH);

            Map<String, String> titleBySession = new HashMap<>();
            if (seatSessionMetaMap != null) {
                for (JSONValue mv : values(seatSessionMetaMap, activeAskSeat)) {
                    JSONObject mo = mv.isObject();
                    if (mo != null && !str(mo, "session_id").isEmpty() && !str(mo, "title").isEmpty()) {
                        titleBySession.put(str(mo, "session_id"), str(mo, "title"));
                    }
                }
            }

            List<JSONValue> seatTurns = inquiriesMap == null ? new ArrayList<>() : values(inquiriesMap, activeAskSeat);
            Set<String> knownSessions = new LinkedHashSet<>();
            knownSessions.add("default");
            if (seatSessionsMap != null) {
                for (JSONValue sv : values(seatSessionsMap, activeAskSeat)) {
                    if (sv.isString() != null && !sv.isString().stringValue().trim().isEmpty()) {
                        knownSessions.add(sv.isString().stringValue().trim());
                    }
                }
            }
            for (JSONValue tv : seatTurns) {
                JSONObject to = tv.isObject();
                if (to != null && !str(to, "session_id").isEmpty()) {
                    knownSessions.add(str(to, "session_id"));
                }
            }
            if (!creatingNewSession[0] && !activeAskSession.isEmpty()) {
                knownSessions.add(activeAskSession);
            }

            for (String sName : knownSessions) {
                boolean selected = !creatingNewSession[0] && sName.equals(activeAskSession);
                String t = titleBySession.get(sName);
                String optLabel = (!"default".equals(sName) && t != null && !t.isEmpty())
                        ? (sName + " - " + t)
                        : sName;
                appendSeatOption(sessionSelect, sName, optLabel, selected);
            }
            appendSeatOption(sessionSelect, "__new__", Labels.t("seats.s046", "+ 새 세션 열기"), creatingNewSession[0]);
            setFieldValue(sessionSelect, creatingNewSession[0] ? "__new__" : activeAskSession);
            if (creatingNewSession[0]) sessionInput.removeAttribute("hidden");
            else sessionInput.setAttribute("hidden", "");
            setFieldValue(sessionInput, activeAskSession);

            int chipCount = 0;
            for (String sName : knownSessions) {
                if (chipCount >= 12 && !sName.equals(activeAskSession)) continue;
                chipCount++;
                HTMLElement chip = add(chipRow, "md-suggestion-chip", "");
                String chipTitle = titleBySession.get(sName);
                String shortId = sName.length() > 14 ? (sName.substring(0, 8) + "…") : sName;
                String chipLabel = (!"default".equals(sName) && chipTitle != null && !chipTitle.isEmpty())
                        ? (Labels.t("seats.s038", "세션: ") + shortId + " - " + chipTitle)
                        : (Labels.t("seats.s038", "세션: ") + sName);
                chip.setAttribute("label", chipLabel);
                chip.setAttribute("data-session-chip", sName);
                Icons.slot(chip, "icon", (!creatingNewSession[0] && sName.equals(activeAskSession)) ? Icons.CIRCLE_CHECK_SOLID : Icons.CODE_BRANCH);
                chip.addEventListener("click", evt -> {
                    creatingNewSession[0] = false;
                    activeAskSession = sName;
                    setFieldValue(sessionInput, sName);
                    redrawTranscript[0].run();
                });
            }
            HTMLElement newSessChip = add(chipRow, "md-suggestion-chip", "");
            newSessChip.id = "new-seat-session-chip";
            newSessChip.setAttribute("label", Labels.t("seats.s037", "새 세션 시작"));
            Icons.slot(newSessChip, "icon", Icons.PLUS);
            newSessChip.addEventListener("click", evt -> {
                String nextSess = suggestNextSessionName(knownSessions);
                creatingNewSession[0] = true;
                activeAskSession = nextSess;
                setFieldValue(sessionInput, nextSess);
                redrawTranscript[0].run();
                qInput.focus();
            });

            List<JSONObject> turnsToRender = new ArrayList<>();
            String resumeKey = activeAskSeat + "\n" + activeAskSession;
            List<JSONObject> cachedResume = loadedResumeTurns.get(resumeKey);
            if (cachedResume != null && !cachedResume.isEmpty()) {
                turnsToRender.addAll(cachedResume);
            }
            for (JSONValue tv : seatTurns) {
                JSONObject inq = tv.isObject();
                if (inq == null) continue;
                if (str(inq, "inquiry_id").startsWith("resume_")) continue;
                String sessId = str(inq, "session_id");
                if (sessId.isEmpty()) sessId = "default";
                if (sessId.equals(activeAskSession)) {
                    turnsToRender.add(inq);
                }
            }
            if (!creatingNewSession[0] && !"default".equals(activeAskSession) && !fetchedResumeKeys.contains(resumeKey)) {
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
                        redrawTranscript[0].run();
                    }
                });
            }

            int rendered = 0;
            for (JSONObject inq : turnsToRender) {
                String sessId = str(inq, "session_id");
                if (sessId.isEmpty()) sessId = activeAskSession;
                String displaySess = sessId.length() > 18 ? (sessId.substring(0, 8) + "…") : sessId;
                rendered++;

                String src = str(inq, "source");
                boolean isLive = "delegate_consult".equals(src);
                boolean isAlert = "security_alert".equals(src);
                HTMLElement turn = add(thread, "div", "");
                turn.className = "inquiry-turn chat-exchange";
                turn.setAttribute("data-source", src.isEmpty() ? "dossier_brief" : src);

                HTMLElement userBubble = add(turn, "div", "");
                userBubble.className = "chat-bubble chat-bubble-user";
                HTMLElement userMeta = add(userBubble, "div", "");
                userMeta.className = "chat-bubble-meta";
                HTMLElement sessTag = add(userMeta, "span", "[" + displaySess + "]");
                sessTag.className = "chat-session-tag";
                sessTag.title = sessId;
                HTMLElement userBody = add(userBubble, "div", "");
                userBody.className = "chat-user-body";
                renderMarkdown(userBody, str(inq, "question"));

                HTMLElement agentBubble = add(turn, "div", "");
                agentBubble.className = "chat-bubble chat-bubble-agent";
                HTMLElement agentHead = add(agentBubble, "div", "");
                agentHead.className = "inquiry-meta chat-agent-head";
                String delLabel = str(inq, "delegate");
                String speakerText = delLabel.isEmpty() ? activeAskSeat : (activeAskSeat + " (" + delLabel + ")");
                add(agentHead, "span", speakerText).className = "inquiry-speaker";

                String bText = isAlert ? Labels.t("seats.s042", "보안 경보 - 응답 폐기")
                        : (isLive ? Labels.t("seats.s040", "에이전트 답변") : Labels.t("seats.s041", "에이전트 지식 요약"));
                String bTone = isAlert ? "error" : (isLive ? "active" : "neutral");
                add(agentHead, "small", bText).setAttribute("data-tone", bTone);

                String errMsg = str(inq, "error");
                if (!errMsg.isEmpty()) {
                    add(agentBubble, "div", errMsg).className = "inquiry-err";
                }
                HTMLElement aEl = add(agentBubble, "div", "");
                aEl.className = "inquiry-a";
                renderMarkdown(aEl, str(inq, "answer"));
            }
            if (rendered == 0) {
                add(thread, "p", Labels.t("seats.s044", "선택한 세션에 아직 주고받은 대화가 없습니다. 아래 입력창에서 질문을 보내 세션을 시작하세요.")).className = "inquiry-caution chat-empty-hint";
            }
            thread.scrollTop = thread.scrollHeight;
            DomGlobal.requestAnimationFrame(ts -> thread.scrollTop = thread.scrollHeight);
        };

        seatSelect.addEventListener("change", evt -> {
            String picked = fieldValue(seatSelect).trim();
            if (!picked.isEmpty()) {
                activeAskSeat = picked;
                creatingNewSession[0] = false;
                activeAskSession = "default";
                redrawTranscript[0].run();
            }
        });
        sessionSelect.addEventListener("change", evt -> {
            String pickedSess = fieldValue(sessionSelect).trim();
            if ("__new__".equals(pickedSess)) {
                Set<String> existing = new LinkedHashSet<>();
                existing.add("default");
                if (seatSessionsMap != null) {
                    for (JSONValue sv : values(seatSessionsMap, activeAskSeat)) {
                        if (sv.isString() != null && !sv.isString().stringValue().trim().isEmpty()) {
                            existing.add(sv.isString().stringValue().trim());
                        }
                    }
                }
                creatingNewSession[0] = true;
                activeAskSession = suggestNextSessionName(existing);
                setFieldValue(sessionInput, activeAskSession);
                redrawTranscript[0].run();
                sessionInput.focus();
            } else if (!pickedSess.isEmpty()) {
                creatingNewSession[0] = false;
                activeAskSession = pickedSess;
                setFieldValue(sessionInput, pickedSess);
                redrawTranscript[0].run();
            }
        });
        sessionInput.addEventListener("input", evt -> {
            String sVal = fieldValue(sessionInput).trim();
            activeAskSession = sVal.isEmpty() ? "default" : sVal;
        });

        focusSeatOut[0] = () -> {
            String picked = targetSeatBucket[0];
            if (picked != null && !picked.isEmpty()) {
                activeAskSeat = picked;
                setFieldValue(seatSelect, picked);
            }
            askOpen = true;
            panel.open = true;
            redrawTranscript[0].run();
            panel.scrollIntoView();
            qInput.focus();
        };

        redrawTranscript[0].run();
        root().appendChild(panel);
    }

    private void renderSeatSwitchBox(HTMLElement cardEl, JSONObject payload, String seatId, String archId, String seatZone, String curDel, String curEp, String curModel, String curInstructions, List<String> curReqCaps) {
        HTMLElement box = add(cardEl, "details", "");
        box.className = "inquiry-box seat-switch-box";
        HTMLElement sum = add(box, "summary", "");
        sum.className = "form-summary";
        Icons.inline(sum, Icons.ARROWS_ROTATE);
        add(sum, "span", Labels.t("seats.s027", "런타임 / 모델 연결 프로필 / 모델 변경"));

        HTMLElement grid = add(box, "div", "");
        grid.className = "form-grid";

        Set<String> compatibleDelegates = new LinkedHashSet<>();
        List<JSONObject> switchRoutes = new ArrayList<>();
        Set<String> reqCapSet = new LinkedHashSet<>(curReqCaps);
        for (JSONValue v : values(payload, "template_routes")) {
            JSONObject r = v.isObject();
            if (r == null || !archId.equals(str(r, "template")) || !seatZone.equals(str(r, "zone"))) continue;
            if (!routeSupportsAll(r, reqCapSet)) continue;
            switchRoutes.add(r);
            if (!str(r, "delegate").isEmpty()) compatibleDelegates.add(str(r, "delegate"));
        }

        HTMLElement delSelect = (HTMLElement) DomGlobal.document.createElement("md-outlined-select");
        delSelect.setAttribute("label", Labels.t("seats.s022", "에이전트 런타임"));
        Icons.slot(delSelect, "leading-icon", Icons.GEARS);
        List<String> delegateChoices = new ArrayList<>();
        if (!compatibleDelegates.isEmpty()) {
            delegateChoices.addAll(compatibleDelegates);
            if (!curDel.isEmpty() && !delegateChoices.contains(curDel)) delegateChoices.add(curDel);
        } else {
            for (String d : new String[]{"codex", "claude", "magi", "agy", "opencode"}) delegateChoices.add(d);
        }
        for (String d : delegateChoices) {
            appendSeatOption(delSelect, d, d, d.equals(curDel));
        }

        HTMLElement epInput = seatTextField(grid, "", Labels.t("seats.s023", "모델 연결 프로필 (선택)"), curEp, Icons.GLOBE);
        if (!curEp.isEmpty()) setFieldValue(epInput, curEp);
        HTMLElement modInput = seatTextField(grid, "", Labels.t("seats.s024", "모델 식별자 (선택)"), curModel, Icons.BOLT);
        if (!curModel.isEmpty()) setFieldValue(modInput, curModel);

        if (!switchRoutes.isEmpty()) {
            HTMLElement routePick = (HTMLElement) DomGlobal.document.createElement("md-outlined-select");
            routePick.className = "switch-route-select form-span-full";
            routePick.setAttribute("label", Labels.t("seats.route", "실행 구성"));
            Icons.slot(routePick, "leading-icon", Icons.COMPASS_DRAFTING);
            int selectedIdx = 0;
            for (int i = 0; i < switchRoutes.size(); i++) {
                JSONObject r = switchRoutes.get(i);
                String m = str(r, "model");
                String label = str(r, "delegate") + " / " + (m.isEmpty() ? Labels.t("seats.defaultModel", "기본 모델") : m) + " / " + str(r, "endpoint");
                boolean isCur = curDel.equals(str(r, "delegate")) && curEp.equals(str(r, "endpoint")) && (curModel.isEmpty() || curModel.equals(m));
                if (isCur) selectedIdx = i;
                appendSeatOption(routePick, String.valueOf(i), label, isCur);
            }
            setFieldValue(routePick, String.valueOf(selectedIdx));
            routePick.addEventListener("change", evt -> {
                int idx = 0;
                try { idx = Integer.parseInt(fieldValue(routePick).trim()); } catch (NumberFormatException ignored) {}
                if (idx >= 0 && idx < switchRoutes.size()) {
                    JSONObject picked = switchRoutes.get(idx);
                    setFieldValue(delSelect, str(picked, "delegate"));
                    setFieldValue(epInput, str(picked, "endpoint"));
                    setFieldValue(modInput, str(picked, "model"));
                }
            });
            grid.insertBefore(routePick, grid.firstChild);
        }
        grid.insertBefore(delSelect, epInput);

        HTMLElement rsnInput = seatTextField(grid, "", Labels.t("seats.s028", "변경 사유"), "쿼터 분산 및 대체 라우팅", Icons.FILE_LINES);

        HTMLElement instInput = seatTextField(grid, "", Labels.t("seats.instructions", "행동 지침"), "", Icons.FILE_LINES);
        instInput.classList.add("form-span-full");
        instInput.setAttribute("type", "textarea");
        instInput.setAttribute("rows", "3");
        instInput.setAttribute("maxlength", "4000");
        setFieldValue(instInput, curInstructions);

        HTMLElement act = add(box, "div", "");
        act.className = "form-actions";
        HTMLElement swBtn = actionWithIcon(act, Labels.t("seats.s029", "연결 구성 변경 적용"), () -> {
            Host.switchSeat(seatId, seatZone, fieldValue(delSelect), fieldValue(epInput), fieldValue(modInput), fieldValue(rsnInput), fieldValue(instInput));
        }, false, Icons.ARROWS_ROTATE, false);
        swBtn.classList.add("switch-seat-btn");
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

    private static void appendSeatOption(HTMLElement select, String val, String headline, boolean selected) {
        HTMLElement opt = (HTMLElement) DomGlobal.document.createElement("md-select-option");
        opt.setAttribute("value", val);
        if (selected) opt.setAttribute("selected", "");
        add(opt, "div", headline).setAttribute("slot", "headline");
        select.appendChild(opt);
    }

    private static String suggestNextSessionName(Set<String> existing) {
        int idx = Math.max(2, existing.size() + 1);
        while (existing.contains("s-" + idx)) idx++;
        return "s-" + idx;
    }
}
