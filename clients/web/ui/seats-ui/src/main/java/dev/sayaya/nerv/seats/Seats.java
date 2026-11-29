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
import java.util.LinkedHashSet;
import java.util.List;
import java.util.Set;
import static dev.sayaya.nerv.components.View.*;

public class Seats implements EntryPoint {
    private boolean addOpen = false;
    private boolean askOpen = false;
    private String activeAskSeat = "";
    private String activeAskSession = "default";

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
            HTMLElement c = card(str(row, "archetype_id"), seatId, seatZone);
            c.setAttribute("data-seat-card", seatId);
            field(c, Labels.t("seats.s001", "에이전트 런타임"), str(row, "delegate"));
            field(c, Labels.t("seats.s002", "모델"), str(row, "model"));
            field(c, Labels.t("seats.s003", "모델 연결 프로필"), str(row, "endpoint_profile"));
            field(c, Labels.t("seats.s004", "저장소"), str(row, "repo_id"));
            for (JSONValue item : values(row, "allowed_namespaces")) {
                field(c, Labels.t("seats.s005", "담당 범위"), item.isString().stringValue());
            }

            if (canManage) {
                renderSeatSwitchBox(c, seatId, seatZone, str(row, "delegate"), str(row, "endpoint_profile"), str(row, "model"));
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
                        HTMLElement hl = add(item, "div", (pinned ? Labels.t("seats.s013", "[고정 교정] ") : Labels.t("seats.s014", "[교정] ")) + rule);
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
        String tier = str(payload, "deployment_tier");
        String defaultEndpoint = "";
        for (JSONValue ev : values(payload, "endpoints")) {
            if (ev.isString() != null && !ev.isString().stringValue().isEmpty()) {
                defaultEndpoint = ev.isString().stringValue();
                break;
            }
        }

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

        HTMLElement archSelect = (HTMLElement) DomGlobal.document.createElement("md-outlined-select");
        archSelect.id = "new-seat-archetype";
        archSelect.setAttribute("label", Labels.t("seats.s020", "역할 템플릿"));
        Icons.slot(archSelect, "leading-icon", Icons.COMPASS_DRAFTING);
        String[] archetypes = new String[]{
                "backend-dev", "frontend-dev", "architect", "qa-release",
                "security-auditor", "market-researcher", "growth-marketer", "product-designer", "sre-ops"
        };
        for (String a : archetypes) {
            appendSeatOption(archSelect, a, a, "backend-dev".equals(a));
        }
        grid.appendChild(archSelect);

        HTMLElement zoneSelect = (HTMLElement) DomGlobal.document.createElement("md-outlined-select");
        zoneSelect.id = "new-seat-zone";
        zoneSelect.setAttribute("label", Labels.t("seats.s021", "보안 구역"));
        Icons.slot(zoneSelect, "leading-icon", Icons.LOCK);
        appendSeatOption(zoneSelect, "secure", "secure", true);
        if (!"airgapped".equals(tier) && !"vpc-private".equals(tier)) {
            appendSeatOption(zoneSelect, "open", "open", false);
        }
        grid.appendChild(zoneSelect);

        HTMLElement delSelect = (HTMLElement) DomGlobal.document.createElement("md-outlined-select");
        delSelect.id = "new-seat-delegate";
        delSelect.setAttribute("label", Labels.t("seats.s022", "에이전트 런타임"));
        Icons.slot(delSelect, "leading-icon", Icons.GEARS);
        for (String d : new String[]{"codex", "claude", "magi", "agy", "opencode"}) {
            appendSeatOption(delSelect, d, d, "codex".equals(d));
        }
        grid.appendChild(delSelect);

        HTMLElement epInput = seatTextField(grid, "new-seat-endpoint", Labels.t("seats.s023", "모델 연결 프로필 (선택)"),
                defaultEndpoint.isEmpty() ? "openai-codex" : defaultEndpoint, Icons.GLOBE);
        if (!defaultEndpoint.isEmpty()) setFieldValue(epInput, defaultEndpoint);

        HTMLElement modelInput = seatTextField(grid, "new-seat-model", Labels.t("seats.s024", "모델 식별자 (선택)"), "gpt-6.2-astra", Icons.BOLT);
        HTMLElement nsInput = seatTextField(grid, "new-seat-ns", Labels.t("seats.s025", "담당 산출물 범위 (쉼표 구분)"), "services/billing/**", Icons.FOLDER_OPEN);
        nsInput.classList.add("form-span-full");
        setFieldValue(nsInput, "services/billing/**");

        HTMLElement actions = add(panel, "div", "");
        actions.className = "form-actions";
        actionWithIcon(actions, Labels.t("seats.s026", "담당 에이전트 등록"), () -> {
            String sid = fieldValue(idInput).trim();
            String ns = fieldValue(nsInput).trim();
            if (sid.isEmpty()) { idInput.focus(); return; }
            if (ns.isEmpty()) { nsInput.focus(); return; }
            addOpen = false;
            Host.provisionSeat(sid, fieldValue(archSelect), fieldValue(zoneSelect), fieldValue(delSelect),
                    fieldValue(epInput), fieldValue(modelInput), ns);
        }, true, Icons.PLUS, false).id = "submit-new-seat";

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
        final boolean[] creatingNewSession = new boolean[]{false};

        HTMLDetailsElement panel = (HTMLDetailsElement) DomGlobal.document.createElement("details");
        panel.className = "flow-panel form-panel seat-console-panel";
        if (askOpen) panel.open = true;
        panel.addEventListener("toggle", evt -> askOpen = panel.open);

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

        HTMLElement qInput = (HTMLElement) DomGlobal.document.createElement("md-outlined-text-field");
        qInput.id = "ask-seat-question";
        qInput.className = "form-span-full agent-prompt-textarea";
        qInput.setAttribute("type", "textarea");
        qInput.setAttribute("rows", "4");
        qInput.setAttribute("label", Labels.t("seats.s034", "에이전트에게 보낼 메시지 또는 질문"));
        qInput.setAttribute("aria-label", Labels.t("seats.s034", "에이전트에게 보낼 메시지 또는 질문"));
        qInput.setAttribute("placeholder", Labels.t("seats.s035", "예: 현재 담당 서비스의 핵심 제약사항과 주의할 부작용을 알려줘"));
        panel.appendChild(qInput);

        HTMLElement actions = add(panel, "div", "");
        actions.className = "form-actions";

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

        HTMLElement thread = add(panel, "div", "");
        thread.id = "seat-console-thread";
        thread.className = "inquiry-thread";

        final Runnable[] redrawTranscript = new Runnable[]{null};
        redrawTranscript[0] = () -> {
            while (chipRow.firstChild != null) chipRow.removeChild(chipRow.firstChild);
            while (thread.firstChild != null) thread.removeChild(thread.firstChild);
            while (sessionSelect.firstChild != null) sessionSelect.removeChild(sessionSelect.firstChild);
            Icons.slot(sessionSelect, "leading-icon", Icons.CODE_BRANCH);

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
                appendSeatOption(sessionSelect, sName, Labels.t("seats.s038", "세션: ") + sName, selected);
            }
            appendSeatOption(sessionSelect, "__new__", Labels.t("seats.s046", "+ 새 세션 열기"), creatingNewSession[0]);
            setFieldValue(sessionSelect, creatingNewSession[0] ? "__new__" : activeAskSession);
            if (creatingNewSession[0]) sessionInput.removeAttribute("hidden");
            else sessionInput.setAttribute("hidden", "");
            setFieldValue(sessionInput, activeAskSession);

            for (String sName : knownSessions) {
                HTMLElement chip = add(chipRow, "md-suggestion-chip", "");
                chip.setAttribute("label", Labels.t("seats.s038", "세션: ") + sName);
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

            int rendered = 0;
            for (JSONValue tv : seatTurns) {
                JSONObject inq = tv.isObject();
                if (inq == null) continue;
                String sessId = str(inq, "session_id");
                if (sessId.isEmpty()) sessId = "default";
                if (!sessId.equals(activeAskSession)) continue;
                rendered++;

                String src = str(inq, "source");
                boolean isLive = "delegate_consult".equals(src);
                boolean isAlert = "security_alert".equals(src);
                HTMLElement turn = add(thread, "div", "");
                turn.className = "inquiry-turn";
                turn.setAttribute("data-source", src.isEmpty() ? "dossier_brief" : src);

                HTMLElement meta = add(turn, "div", "");
                meta.className = "inquiry-meta";
                add(meta, "div", "[" + sessId + "] " + Labels.t("seats.s039", "질문: ") + str(inq, "question")).className = "inquiry-q";

                String bText = isAlert ? Labels.t("seats.s042", "보안 경보 - 응답 폐기")
                        : (isLive ? Labels.t("seats.s040", "에이전트 답변") : Labels.t("seats.s041", "에이전트 지식 요약"));
                String bTone = isAlert ? "error" : (isLive ? "active" : "neutral");
                add(meta, "small", bText).setAttribute("data-tone", bTone);

                String errMsg = str(inq, "error");
                if (!errMsg.isEmpty()) {
                    add(turn, "div", errMsg).className = "inquiry-err";
                }
                HTMLElement aEl = add(turn, "div", "");
                aEl.className = "inquiry-a";
                add(aEl, "div", activeAskSeat + " (" + str(inq, "delegate") + ")").className = "inquiry-speaker";
                renderMarkdown(aEl, str(inq, "answer"));
            }
            if (rendered == 0) {
                add(thread, "p", Labels.t("seats.s044", "선택한 세션에 아직 주고받은 대화가 없습니다. 위 입력창에서 질문을 보내 세션을 시작하세요.")).className = "inquiry-caution";
            }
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

    private void renderSeatSwitchBox(HTMLElement cardEl, String seatId, String seatZone, String curDel, String curEp, String curModel) {
        HTMLElement box = add(cardEl, "details", "");
        box.className = "inquiry-box seat-switch-box";
        HTMLElement sum = add(box, "summary", "");
        sum.className = "form-summary";
        Icons.inline(sum, Icons.ARROWS_ROTATE);
        add(sum, "span", Labels.t("seats.s027", "런타임 / 모델 연결 프로필 / 모델 변경"));

        HTMLElement grid = add(box, "div", "");
        grid.className = "form-grid";

        HTMLElement delSelect = (HTMLElement) DomGlobal.document.createElement("md-outlined-select");
        delSelect.setAttribute("label", Labels.t("seats.s022", "에이전트 런타임"));
        Icons.slot(delSelect, "leading-icon", Icons.GEARS);
        for (String d : new String[]{"codex", "claude", "magi", "agy", "opencode"}) {
            appendSeatOption(delSelect, d, d, d.equals(curDel));
        }
        grid.appendChild(delSelect);

        HTMLElement epInput = seatTextField(grid, "", Labels.t("seats.s023", "모델 연결 프로필 (선택)"), curEp, Icons.GLOBE);
        if (!curEp.isEmpty()) setFieldValue(epInput, curEp);
        HTMLElement modInput = seatTextField(grid, "", Labels.t("seats.s024", "모델 식별자 (선택)"), curModel, Icons.BOLT);
        if (!curModel.isEmpty()) setFieldValue(modInput, curModel);
        HTMLElement rsnInput = seatTextField(grid, "", Labels.t("seats.s028", "변경 사유"), "쿼터 분산 및 대체 라우팅", Icons.FILE_LINES);

        HTMLElement act = add(box, "div", "");
        act.className = "form-actions";
        HTMLElement swBtn = actionWithIcon(act, Labels.t("seats.s029", "연결 구성 변경 적용"), () -> {
            Host.switchSeat(seatId, seatZone, fieldValue(delSelect), fieldValue(epInput), fieldValue(modInput), fieldValue(rsnInput));
        }, false, Icons.ARROWS_ROTATE, false);
        swBtn.classList.add("switch-seat-btn");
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
