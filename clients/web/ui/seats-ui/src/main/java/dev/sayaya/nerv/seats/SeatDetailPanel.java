package dev.sayaya.nerv.seats;

import dev.sayaya.nerv.components.Icons;
import dev.sayaya.nerv.components.Labels;
import dev.sayaya.nerv.components.RxHost;
import dev.sayaya.nerv.components.SessionSuggestBox;
import dev.sayaya.nerv.components.SubscriptionBag;
import dev.sayaya.rx.subject.Subject;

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

import static dev.sayaya.nerv.seats.Seats.*;

final class SeatDetailPanel {
    final Seats host;
    private Subject<String[]> transcriptRequests$;
    SeatDetailPanel(Seats host) { this.host = host; }

    void renderDirectSeatConsolePanel(JSONObject payload, String detailSeatId, String[] targetSeatBucket, Runnable[] focusSeatOut) {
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
            host.activeAskSeat = detailSeatId;
        } else if (host.activeAskSeat.isEmpty() || !seatIds.contains(host.activeAskSeat)) {
            host.activeAskSeat = seatIds.get(0);
        }
        if (!host.activeAskSeat.equals(host.lastInitializedSeat)) {
            host.lastInitializedSeat = host.activeAskSeat;
            List<SessionSuggestBox.SessionItem> initItems = SessionSuggestBox.parseSeatItems(host.consolePayload, host.activeAskSeat, null);
            host.activeAskSession = SessionSuggestBox.resolvePreferredSession(host.consolePayload, host.activeAskSeat, initItems);
        }
        if (host.activeAskSession == null || host.activeAskSession.trim().isEmpty()) {
            host.activeAskSession = "default";
        }

        Map<String, HTMLElement> rows = new HashMap<>();
        List<String> displayedTabs = new ArrayList<>();

        HTMLDetailsElement panel = (HTMLDetailsElement) DomGlobal.document.createElement("details");
        panel.className = "flow-panel form-panel seat-console-panel";
        if (detailSeatId != null && !detailSeatId.isEmpty()) {
            panel.setAttribute("data-seat-detail", detailSeatId);
            panel.open = true;
        } else if (host.askOpen) {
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
            String label = Seats.seatName(r) + " (" + str(r, "archetype_id") + " / " + str(r, "delegate") + " / " + str(r, "zone") + ")";
            appendSeatOption(seatSelect, sid, label, sid.equals(host.activeAskSeat));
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
        setFieldValue(sessionInput, host.activeAskSession);
        sessionInput.setAttribute("hidden", "");

        final Runnable[] redrawTranscript = new Runnable[]{null};
        SessionSuggestBox sessionBox = new SessionSuggestBox(
                grid,
                "ask-seat-session-select",
                "",
                Labels.t("seats.s045", "대화 세션 선택"),
                sessionInput,
                picked -> {
                    host.activeAskSession = picked;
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
                host.activeAskSession = picked;
                sessionInput.setAttribute("hidden", "");
                if (redrawTranscript[0] != null) redrawTranscript[0].run();
            }
        });
        grid.appendChild(sessionInput);

        HTMLElement tabBar = add(panel, "div", "");
        tabBar.className = "session-tab-bar";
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
            if (host.pendingQuestions.containsKey(pKey)) return;
            host.failedQuestions.remove(pKey);
            host.failedErrors.remove(pKey);
            host.activeAskSeat = reqSeat;
            host.lastInitializedSeat = reqSeat;
            host.activeAskSession = reqSess;
            sessionBox.selectExisting(reqSess);
            host.askOpen = true;
            panel.open = true;
            host.pendingBaseTurnCounts.put(pKey, countNonResumeTurns(obj(host.consolePayload, "inquiries"), reqSeat, reqSess));
            host.pendingQuestions.put(pKey, q);
            redrawTranscript[0].run();
            Host.askSeat(reqSeat, reqSess, q, resJson -> {
                host.pendingQuestions.remove(pKey);
                host.pendingBaseTurnCounts.remove(pKey);
                JSONObject parsed = parse(resJson);
                String errMsg = str(parsed, "__nerv_error");
                boolean failed = resJson == null || resJson.trim().isEmpty() || !errMsg.isEmpty();
                if (failed) {
                    host.failedQuestions.put(pKey, q);
                    host.failedErrors.put(pKey, errMsg);
                } else {
                    host.failedQuestions.remove(pKey);
                    host.failedErrors.remove(pKey);
                }
                if (host.activeRedrawTranscript != null) {
                    host.activeRedrawTranscript.run();
                }
            });
        };

        Runnable sendMessage = () -> {
            String sid = fieldValue(seatSelect).trim();
            String sess = sessionBox.currentSession();
            String q = fieldValue(qInput).trim();
            if (sid.isEmpty()) sid = host.activeAskSeat;
            if (sess.isEmpty()) sess = "default";
            if (host.pendingQuestions.containsKey(sid + "\n" + sess)) return;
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
            host.askOpen = panel.open;
            if (panel.open) {
                DomGlobal.requestAnimationFrame(ts -> thread.scrollTop = thread.scrollHeight);
            }
        });

        redrawTranscript[0] = () -> {
            JSONObject inquiriesMap = obj(host.consolePayload, "inquiries");
            boolean followTail = thread.scrollHeight - thread.clientHeight - thread.scrollTop <= 4;

            List<JSONValue> seatTurns = inquiriesMap == null ? new ArrayList<>() : values(inquiriesMap, host.activeAskSeat);
            Set<String> extraSessions = new LinkedHashSet<>();
            for (JSONValue tv : seatTurns) {
                JSONObject to = tv.isObject();
                if (to != null && !str(to, "session_id").isEmpty()) {
                    extraSessions.add(str(to, "session_id"));
                }
            }
            if (!sessionBox.isCreatingNew() && !host.activeAskSession.isEmpty()) {
                extraSessions.add(host.activeAskSession);
            }

            Set<String> residentIds = new LinkedHashSet<>();
            JSONObject residentMap = obj(host.consolePayload, "resident_sessions");
            if (residentMap != null) {
                for (JSONValue id : values(residentMap, host.activeAskSeat)) {
                    if (id.isString() != null) residentIds.add(id.isString().stringValue());
                }
            }
            extraSessions.addAll(residentIds);
            List<SessionSuggestBox.SessionItem> items = SessionSuggestBox.parseSeatItems(host.consolePayload, host.activeAskSeat, extraSessions);
            String prefSess = SessionSuggestBox.resolvePreferredSession(host.consolePayload, host.activeAskSeat, items);
            sessionBox.updateItems(host.activeAskSeat, items, prefSess, host.activeAskSession);

            // Sync quick recent-session md-outlined-select dropdown (CASE-NERV-397)
            if (items.isEmpty()) {
                recentSessionSelect.setAttribute("hidden", "");
            } else {
                recentSessionSelect.removeAttribute("hidden");
                String curSelectVal = sessionBox.isCreatingNew() ? "__custom__" : host.activeAskSession;
                StringBuilder sigBuf = new StringBuilder(host.activeAskSeat).append('|').append(curSelectVal);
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
                        appendSeatOption(recentSessionSelect, item.sessionId, optLabel, !sessionBox.isCreatingNew() && item.sessionId.equals(host.activeAskSession));
                    }
                    appendSeatOption(recentSessionSelect, "__custom__", Labels.t("seats.customSessionOption", "직접 세션 ID 입력..."), sessionBox.isCreatingNew());
                }
            }

            List<String> tabState = new ArrayList<>();
            tabState.add(host.activeAskSeat);
            tabState.add(host.activeAskSession);
            tabState.add(String.valueOf(sessionBox.isCreatingNew()));
            List<SessionSuggestBox.SessionItem> residentItems = new ArrayList<>();
            for (SessionSuggestBox.SessionItem item : items) {
                if (!residentIds.contains(item.sessionId)) continue;
                residentItems.add(item);
                tabState.add(item.sessionId);
                tabState.add(SessionSuggestBox.displayLabel(item));
                tabState.add(resolveSeatRuntimeState(host.consolePayload, host.activeAskSeat, item.sessionId));
            }
            if (!tabState.equals(displayedTabs)) {
                displayedTabs.clear();
                displayedTabs.addAll(tabState);
                tabBar.textContent = "";
                HTMLElement mdTabs = add(tabBar, "md-tabs", "");
                mdTabs.className = "session-md-tabs";
                mdTabs.setAttribute("aria-label", Labels.t("seats.s045", "대화 세션 선택"));
                int activeTabIdx = -1;
                for (int ti = 0; ti < residentItems.size(); ti++) {
                    SessionSuggestBox.SessionItem sItem = residentItems.get(ti);
                    final String sName = sItem.sessionId;
                    boolean isActiveTab = !sessionBox.isCreatingNew() && sName.equals(host.activeAskSession);
                    if (isActiveTab) activeTabIdx = ti;
                    String tabRuntimeState = resolveSeatRuntimeState(host.consolePayload, host.activeAskSeat, sName);
                    HTMLElement tab = add(mdTabs, "md-secondary-tab", "");
                    tab.className = "session-tab";
                    tab.setAttribute("data-session-chip", sName);
                    tab.setAttribute("data-runtime-state", tabRuntimeState);
                    if (isActiveTab) {
                        tab.setAttribute("active", "");
                        tab.setAttribute("data-active", "true");
                    }
                    tab.title = sName + " (" + agentRuntimeLabel(tabRuntimeState) + ")";
                    HTMLElement dot = add(tab, "span", "");
                    dot.className = "agent-runtime-dot";
                    dot.setAttribute("aria-hidden", "true");
                    String tabLabel = SessionSuggestBox.displayLabel(sItem);
                    add(tab, "span", tabLabel).className = "session-tab-label";
                    tab.addEventListener("click", evt -> {
                        sessionBox.selectExisting(sName);
                        host.activeAskSession = sName;
                        redrawTranscript[0].run();
                    });
                }
                if (activeTabIdx >= 0) {
                    Js.asPropertyMap(mdTabs).set("activeTabIndex", activeTabIdx);
                }
                HTMLElement newSessTab = add(tabBar, "md-text-button", Labels.t("session.newTab", "새 세션"));
                newSessTab.id = "new-seat-session-chip";
                newSessTab.className = "session-tab-new";
                newSessTab.setAttribute("aria-pressed", sessionBox.isCreatingNew() ? "true" : "false");
                if (sessionBox.isCreatingNew()) newSessTab.setAttribute("data-active", "true");
                Icons.slot(newSessTab, "icon", Icons.PLUS);
                newSessTab.addEventListener("click", evt -> sessionBox.startNewSession());
            }

            List<JSONObject> turnsToRender = new ArrayList<>();
            String resumeKey = host.activeAskSeat + "\n" + host.activeAskSession;
            List<JSONObject> cachedResume = host.loadedResumeTurns.get(resumeKey);
            if (cachedResume != null && !cachedResume.isEmpty()) {
                turnsToRender.addAll(cachedResume);
            }
            String pendingQ = host.pendingQuestions.get(resumeKey);
            int base = host.pendingBaseTurnCounts.getOrDefault(resumeKey, Integer.MAX_VALUE);
            JSONObject confirmed = null;
            int nonResumeCount = 0;
            for (JSONValue tv : seatTurns) {
                JSONObject inq = tv.isObject();
                if (inq == null) continue;
                if (str(inq, "inquiry_id").startsWith("resume_")) continue;
                String sessId = str(inq, "session_id");
                if (sessId.isEmpty()) sessId = "default";
                if (sessId.equals(host.activeAskSession)) {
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
            if (!sessionBox.isCreatingNew() && !"default".equals(host.activeAskSession) && !host.fetchedResumeKeys.contains(resumeKey)) {
                host.fetchedResumeKeys.add(resumeKey);
                if (transcriptRequests$ == null) {
                    transcriptRequests$ = Subject.subject();
                    SubscriptionBag transcriptBag = SubscriptionBag.forCurrentPage();
                    transcriptBag.addCleanup(() -> transcriptRequests$ = null);
                    transcriptBag.add(transcriptRequests$
                            .switchMap(req -> RxHost.loadSeatSessionTranscript(req[0], req[1])
                                    .map(rawJson -> new String[]{req[0], req[1], rawJson}))
                            .subscribe(res -> {
                                String reqSeat = res[0];
                                String reqSess = res[1];
                                JSONObject rep = parse(res[2]);
                                List<JSONObject> resumePrefix = new ArrayList<>();
                                for (JSONValue rv : values(rep, "turns")) {
                                    JSONObject turnObj = rv.isObject();
                                    if (turnObj != null && str(turnObj, "inquiry_id").startsWith("resume_")) {
                                        resumePrefix.add(turnObj);
                                    }
                                }
                                host.loadedResumeTurns.put(reqSeat + "\n" + reqSess, resumePrefix);
                                if (!resumePrefix.isEmpty() && reqSeat.equals(host.activeAskSeat) && reqSess.equals(host.activeAskSession)) {
                                    host.activeRedrawTranscript.run();
                                }
                            }));
                }
                transcriptRequests$.next(new String[]{host.activeAskSeat, host.activeAskSession});
            }

            Map<String, HTMLElement> next = new HashMap<>();
            List<HTMLElement> order = new ArrayList<>();
            String pendingKey = resumeKey + "\npending";
            boolean sessionChanged = !resumeKey.equals(thread.getAttribute("data-session"));
            if (sessionChanged) thread.setAttribute("data-session", resumeKey);
            for (JSONObject inq : turnsToRender) {
                String sessId = str(inq, "session_id");
                if (sessId.isEmpty()) sessId = host.activeAskSession;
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
                String speakerText = delLabel.isEmpty() ? host.activeAskSeat : (host.activeAskSeat + " (" + delLabel + ")");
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
                    HTMLElement userBubble = addUserBubble(pendingTurn, host.activeAskSession, pendingQ);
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
            String failedQ = pendingQ == null ? host.failedQuestions.get(resumeKey) : null;
            if (failedQ != null) {
                String failedKey = resumeKey + "\nfailed";
                HTMLElement failedTurn = rows.get(failedKey);
                if (failedTurn == null) {
                    final String retrySeat = host.activeAskSeat;
                    final String retrySess = host.activeAskSession;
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

                    HTMLElement userBubble = addUserBubble(failedWrap, host.activeAskSession, failedQ);
                    add(userBubble.querySelector(".chat-bubble-meta"), "span", Labels.t("seats.sendFailed", "전송 실패")).className = "chat-failed-badge";
                    String fErr = host.failedErrors.get(resumeKey);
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
        host.activeRedrawTranscript = redrawTranscript[0];

        seatSelect.addEventListener("change", evt -> {
            String picked = fieldValue(seatSelect).trim();
            if (!picked.isEmpty()) {
                host.activeAskSeat = picked;
                host.lastInitializedSeat = picked;
                List<SessionSuggestBox.SessionItem> nextItems = SessionSuggestBox.parseSeatItems(host.consolePayload, host.activeAskSeat, null);
                host.activeAskSession = SessionSuggestBox.resolvePreferredSession(host.consolePayload, host.activeAskSeat, nextItems);
                sessionBox.selectExisting(host.activeAskSession);
                redrawTranscript[0].run();
            }
        });

        focusSeatOut[0] = () -> {
            String picked = targetSeatBucket[0];
            if (picked != null && !picked.isEmpty()) {
                if (!picked.equals(host.activeAskSeat)) {
                    host.activeAskSeat = picked;
                    host.lastInitializedSeat = picked;
                    List<SessionSuggestBox.SessionItem> nextItems = SessionSuggestBox.parseSeatItems(host.consolePayload, host.activeAskSeat, null);
                    host.activeAskSession = SessionSuggestBox.resolvePreferredSession(host.consolePayload, host.activeAskSeat, nextItems);
                    sessionBox.selectExisting(host.activeAskSession);
                }
                setFieldValue(seatSelect, picked);
            }
            host.askOpen = true;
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

}
