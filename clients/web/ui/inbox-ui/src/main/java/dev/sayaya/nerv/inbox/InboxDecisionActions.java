package dev.sayaya.nerv.inbox;

import dev.sayaya.nerv.components.Icons;
import dev.sayaya.nerv.components.Labels;
import dev.sayaya.nerv.components.RxBindings;
import dev.sayaya.nerv.components.RxHost;
import dev.sayaya.nerv.components.SessionSuggestBox;
import dev.sayaya.nerv.components.SubscriptionBag;
import dev.sayaya.rx.Observable;
import dev.sayaya.rx.subject.BehaviorSubject;
import dev.sayaya.rx.subject.Subject;

import com.google.gwt.core.client.EntryPoint;
import com.google.gwt.http.client.URL;
import com.google.gwt.json.client.JSONObject;
import com.google.gwt.json.client.JSONValue;
import dev.sayaya.nerv.bridge.Host;
import elemental2.core.JsDate;
import elemental2.dom.DomGlobal;
import elemental2.dom.Element;
import elemental2.dom.HTMLDetailsElement;
import elemental2.dom.HTMLElement;
import elemental2.dom.KeyboardEvent;
import jsinterop.base.Js;

import java.util.ArrayList;
import java.util.HashMap;
import java.util.HashSet;
import java.util.LinkedHashSet;
import java.util.List;
import java.util.Map;
import java.util.Set;
import java.util.function.Consumer;

import static dev.sayaya.nerv.components.View.*;

import static dev.sayaya.nerv.inbox.Inbox.*;

final class InboxDecisionActions {
    private final Inbox host;

    InboxDecisionActions(Inbox host) {
        this.host = host;
    }

    void renderManualDirectiveBox(
            HTMLElement cardEl,
            String caseId,
            String decisionId,
            String cardKey,
            String kind,
            JSONObject decisionRow,
            String snapshot,
            JSONObject payload,
            JSONObject assigneesMap
    ) {
        HTMLDetailsElement box = (HTMLDetailsElement) DomGlobal.document.createElement("details");
        box.className = "inbox-directive-box";
        if (host.expandedDirectives.contains(cardKey) || "agent_clarify".equals(kind)) {
            box.open = true;
        }
        box.addEventListener("toggle", evt -> {
            if (box.open) host.expandedDirectives.add(cardKey);
            else host.expandedDirectives.remove(cardKey);
        });
        HTMLElement summary = add(box, "summary", "");
        Icons.inline(summary, Icons.COMPASS_DRAFTING);
        add(summary, "span", Labels.t("inbox.directiveTitle", "수기 실행 지침 전달 (에이전트 및 세션 지정)"));

        LinkedHashSet<String> seatSet = new LinkedHashSet<>();
        if (assigneesMap != null) {
            for (JSONValue sv : values(assigneesMap, decisionId)) {
                if (sv.isString() != null && !sv.isString().stringValue().trim().isEmpty()) {
                    seatSet.add(sv.isString().stringValue().trim());
                }
            }
        }
        JSONObject seatSessionsMap = obj(payload, "seat_sessions");
        if (seatSessionsMap != null) {
            for (String seatKey : seatSessionsMap.keySet()) {
                if (seatKey != null && !seatKey.trim().isEmpty()) {
                    seatSet.add(seatKey.trim());
                }
            }
        }
        List<String> seats = new ArrayList<>(seatSet);

        HTMLElement form = add(box, "div", "");
        form.className = "inbox-directive-form";

        HTMLElement seatSelect = (HTMLElement) DomGlobal.document.createElement("md-outlined-select");
        seatSelect.className = "directive-seat";
        seatSelect.setAttribute("label", Labels.t("inbox.directiveSeat", "실행 에이전트"));
        seatSelect.setAttribute("aria-label", Labels.t("inbox.directiveSeat", "실행 에이전트"));
        Icons.slot(seatSelect, "leading-icon", Icons.USERS);
        String savedSeat = host.draftDirectiveSeats.get(cardKey);
        String initialSeat = (savedSeat != null && seats.contains(savedSeat)) ? savedSeat : (seats.isEmpty() ? "" : seats.get(0));
        for (String seatId : seats) {
            HTMLElement opt = (HTMLElement) DomGlobal.document.createElement("md-select-option");
            opt.setAttribute("value", seatId);
            if (seatId.equals(initialSeat)) opt.setAttribute("selected", "");
            String seatLabel = seatDisplayName(payload, seatId);
            add(opt, "div", seatLabel).setAttribute("slot", "headline");
            if (!seatLabel.equals(seatId)) opt.title = seatId;
            seatSelect.appendChild(opt);
        }
        form.appendChild(seatSelect);

        HTMLElement newSessionInput = (HTMLElement) DomGlobal.document.createElement("md-outlined-text-field");
        newSessionInput.className = "directive-session-input";
        newSessionInput.setAttribute("label", Labels.t("inbox.directiveNewSession", "세션 ID 직접 입력"));
        newSessionInput.setAttribute("aria-label", Labels.t("inbox.directiveNewSession", "세션 ID 직접 입력"));
        newSessionInput.setAttribute("placeholder", "default");
        Icons.slot(newSessionInput, "leading-icon", Icons.CODE_BRANCH);
        newSessionInput.setAttribute("hidden", "");

        SessionSuggestBox sessionBox = new SessionSuggestBox(
                form,
                "",
                "directive-session",
                Labels.t("inbox.directiveSession", "에이전트 세션"),
                newSessionInput,
                picked -> host.draftDirectiveSessions.put(cardKey, picked)
        );
        form.appendChild(newSessionInput);

        JSONObject caseSessionsMap = obj(payload, "case_sessions");
        Runnable rebuildDirectiveSessions = () -> {
            String curSeat = fieldValue(seatSelect).trim();
            if (curSeat.isEmpty()) curSeat = initialSeat;
            Set<String> extra = new LinkedHashSet<>();
            JSONObject owners = obj(payload, "case_seats");
            String caseAssignedSess = caseSessionsMap != null && owners != null && curSeat.equals(str(owners, caseId)) ? str(caseSessionsMap, caseId).trim() : "";
            if (!caseAssignedSess.isEmpty()) extra.add(caseAssignedSess);
            List<SessionSuggestBox.SessionItem> items = SessionSuggestBox.parseSeatItems(payload, curSeat, extra);
            String prefSess = SessionSuggestBox.resolvePreferredSession(payload, curSeat, items);
            String activeSess = host.draftDirectiveSessions.get(cardKey);
            if (activeSess == null || activeSess.trim().isEmpty()) {
                activeSess = !caseAssignedSess.isEmpty() ? caseAssignedSess : prefSess;
                host.draftDirectiveSessions.put(cardKey, activeSess);
            }
            sessionBox.updateItems(curSeat, items, prefSess, activeSess);
        };
        rebuildDirectiveSessions.run();

        seatSelect.addEventListener("change", evt -> {
            String pickedSeat = fieldValue(seatSelect).trim();
            host.draftDirectiveSeats.put(cardKey, pickedSeat);
            host.draftDirectiveSessions.remove(cardKey);
            sessionBox.selectExisting("default");
            rebuildDirectiveSessions.run();
        });

        HTMLElement directiveInput = add(form, "md-outlined-text-field", "");
        directiveInput.className = "directive-input agent-prompt-textarea";
        directiveInput.setAttribute("type", "textarea");
        directiveInput.setAttribute("rows", "3");
        directiveInput.setAttribute("label", Labels.t("inbox.directiveLabel", "수기 실행 지침"));
        directiveInput.setAttribute("placeholder", Labels.t("inbox.directivePlaceholder", "지정한 에이전트와 세션에 전달할 구체적인 실행 지침을 입력하세요..."));
        directiveInput.setAttribute("aria-label", Labels.t("inbox.directiveLabel", "수기 실행 지침"));
        setFieldValue(directiveInput, host.draftDirectives.getOrDefault(cardKey, ""));

        HTMLElement sendBtn = add(form, "md-filled-tonal-button", Labels.t("inbox.directiveSend", "지침 전달 및 실행"));
        sendBtn.className = "directive-send";
        Icons.slot(sendBtn, "icon", Icons.PAPER_PLANE);
        if (fieldValue(directiveInput).trim().isEmpty()) sendBtn.setAttribute("disabled", "");
        directiveInput.addEventListener("input", evt -> {
            String draft = fieldValue(directiveInput);
            host.draftDirectives.put(cardKey, draft);
            if (draft.trim().isEmpty()) sendBtn.setAttribute("disabled", "");
            else sendBtn.removeAttribute("disabled");
        });
        sendBtn.addEventListener("click", evt -> {
            String dirText = fieldValue(directiveInput).trim();
            if (dirText.isEmpty()) return;
            String pickedSeat = fieldValue(seatSelect).trim();
            if (pickedSeat.isEmpty()) pickedSeat = initialSeat;
            String pickedSess = sessionBox.currentSession();
            host.draftDirectives.remove(cardKey);
            Inbox.currentGateway.resolveDirective(caseId, decisionId, "custom_directive", host.currentSnapshotToken(), "", pickedSeat, pickedSess, dirText);
        });

        cardEl.appendChild(box);
    }

    void renderInquiryBox(
            HTMLElement cardEl,
            String caseId,
            String decisionId,
            String cardKey,
            JSONObject decisionRow,
            boolean highRisk,
            JSONObject payload,
            JSONObject inquiriesMap,
            JSONObject assigneesMap
    ) {
        HTMLElement box = add(cardEl, "div", "");
        box.className = "inquiry-box";

        HTMLElement head = add(box, "div", "");
        head.className = "inquiry-head";
        HTMLElement h3 = add(head, "h3", "");
        Icons.inline(h3, Icons.COMMENT_QUESTION);
        add(h3, "span", Labels.t("inbox.s023", "결정 전 컴패니언 질의 및 참고 의견"));

        List<String> seats = new ArrayList<>();
        if (assigneesMap != null) {
            for (JSONValue sv : values(assigneesMap, decisionId)) {
                if (sv.isString() != null && !sv.isString().stringValue().isEmpty()) {
                    seats.add(sv.isString().stringValue());
                }
            }
        }
        if (seats.isEmpty()) {
            JSONObject rev = obj(decisionRow, "declassify");
            String prod = rev == null ? "" : str(rev, "producer_seat");
            seats.add(prod.isEmpty() ? "coordinator" : prod);
        }

        List<JSONValue> history = inquiriesMap == null ? new ArrayList<>() : values(inquiriesMap, decisionId);
        if (!history.isEmpty()) {
            Element threadHost = box;
            if (highRisk) {
                HTMLDetailsElement collapse = (HTMLDetailsElement) DomGlobal.document.createElement("details");
                collapse.className = "inquiry-collapse";
                if (host.expandedInquiries.contains(cardKey)) collapse.open = true;
                HTMLElement colSum = add(collapse, "summary", "");
                Icons.inline(colSum, Icons.COMMENT_QUESTION);
                colSum.appendChild(DomGlobal.document.createTextNode(Labels.t("inbox.s024", "참고용 질의응답 펼치기 (") + history.size() + Labels.t("inbox.s025", "건 - 미검증 응답은 승인 근거에서 제외)")));
                collapse.addEventListener("toggle", evt -> {
                    if (collapse.open) host.expandedInquiries.add(cardKey);
                    else host.expandedInquiries.remove(cardKey);
                });
                box.appendChild(collapse);
                threadHost = collapse;
            }
            HTMLElement thread = add(threadHost, "div", "");
            thread.className = "inquiry-thread";
            for (JSONValue iv : history) {
                JSONObject inq = iv.isObject();
                if (inq == null) continue;
                String src = str(inq, "source");
                String seat = str(inq, "target_seat");
                String inqSess = str(inq, "session_id");
                String del = str(inq, "delegate");
                String errMsg = str(inq, "error");
                boolean isAgentConsult = "delegate_consult".equals(src);
                boolean isSecurityAlert = "security_alert".equals(src);

                HTMLElement turn = add(thread, "div", "");
                turn.className = "inquiry-turn";
                turn.setAttribute("data-source", src.isEmpty() ? "context_brief" : src);

                HTMLElement metaRow = add(turn, "div", "");
                metaRow.className = "inquiry-meta";
                String seatLabel = seatDisplayName(payload, seat);
                String sessPrefix = (!inqSess.isEmpty() && !"default".equals(inqSess)) ? ("[" + inqSess + "] ") : "";
                HTMLElement qEl = add(metaRow, "div", sessPrefix + Labels.t("inbox.s026", "질문 (") + seatLabel + Labels.t("inbox.s027", " 앞): ") + str(inq, "question"));
                qEl.className = "inquiry-q";

                String badgeText = isSecurityAlert ? Labels.t("inbox.s028", "보안 경보 - 응답 폐기")
                        : (isAgentConsult ? Labels.t("inbox.s029", "에이전트 답변 - 검증 안 됨") : Labels.t("inbox.s030", "코디네이터 요약 - 에이전트 런타임 미호출"));
                String badgeTone = isSecurityAlert ? "error" : (isAgentConsult ? "warn" : "neutral");
                HTMLElement srcBadge = add(metaRow, "small", badgeText);
                srcBadge.setAttribute("data-tone", badgeTone);

                if (!errMsg.isEmpty()) {
                    HTMLElement errEl = add(turn, "div", Labels.t("inbox.s031", "에이전트 런타임 호출 오류 기록: ") + errMsg);
                    errEl.className = "inquiry-err";
                }

                String speaker = isAgentConsult
                        ? (seatLabel + (del.isEmpty() ? "" : " / " + del) + Labels.t("inbox.s032", " (미검증 의견)"))
                        : Labels.t("inbox.s033", "코디네이터 (원장 사실 요약)");
                HTMLElement aEl = add(turn, "div", "");
                aEl.className = "inquiry-a";
                add(aEl, "div", speaker).className = "inquiry-speaker";
                renderMarkdown(aEl, str(inq, "answer"));

                if (isAgentConsult) {
                    HTMLElement warnEl = add(turn, "p", Labels.t("inbox.s034", "주의: 검증되지 않은 에이전트 자유 산문입니다. 승인 여부는 상단 해시와 러너 영수증만으로 결정하세요."));
                    warnEl.className = "inquiry-caution";
                }
            }
        }

        HTMLElement seatSelect = (HTMLElement) DomGlobal.document.createElement("md-outlined-select");
        seatSelect.className = "inquiry-seat decision-ask-seat";
        seatSelect.setAttribute("label", Labels.t("inbox.s035", "컴패니언"));
        seatSelect.setAttribute("placeholder", Labels.t("inbox.s035", "컴패니언"));
        seatSelect.setAttribute("aria-label", Labels.t("inbox.s035", "컴패니언"));
        Icons.slot(seatSelect, "leading-icon", Icons.USERS);
        String savedSeat = host.draftSeats.get(cardKey);
        String initialSeat = savedSeat != null && seats.contains(savedSeat) ? savedSeat : (seats.isEmpty() ? "" : seats.get(0));
        for (String seatId : seats) {
            HTMLElement opt = (HTMLElement) DomGlobal.document.createElement("md-select-option");
            opt.setAttribute("value", seatId);
            if (seatId.equals(initialSeat)) opt.setAttribute("selected", "");
            String seatLabel = seatDisplayName(payload, seatId);
            add(opt, "div", seatLabel).setAttribute("slot", "headline");
            if (!seatLabel.equals(seatId)) opt.title = seatId;
            seatSelect.appendChild(opt);
        }

        HTMLElement newSessionInput = (HTMLElement) DomGlobal.document.createElement("md-outlined-text-field");
        newSessionInput.className = "inquiry-session-input decision-ask-session";
        newSessionInput.setAttribute("label", Labels.t("inbox.s064", "새 세션 ID"));
        newSessionInput.setAttribute("aria-label", Labels.t("inbox.s064", "새 세션 ID"));
        newSessionInput.setAttribute("placeholder", "s-2");
        Icons.slot(newSessionInput, "leading-icon", Icons.CODE_BRANCH);
        newSessionInput.setAttribute("hidden", "");

        HTMLElement input = (HTMLElement) DomGlobal.document.createElement("md-outlined-text-field");
        input.className = "inquiry-input agent-prompt-textarea decision-ask-input";
        input.setAttribute("type", "textarea");
        input.setAttribute("rows", "4");
        input.setAttribute("label", Labels.t("inbox.s038", "담당자에게 보낼 질문"));
        input.setAttribute("placeholder", Labels.t("inbox.s037", "담당자에게 근거, 영향, 롤백, 대안을 질문하세요…"));
        input.setAttribute("aria-label", Labels.t("inbox.s038", "담당자에게 보낼 질문"));
        String savedDraft = host.draftQuestions.get(cardKey);
        if (savedDraft != null) {
            setFieldValue(input, savedDraft);
        }
        input.addEventListener("input", evt -> host.draftQuestions.put(cardKey, fieldValue(input)));

        HTMLElement pendingSlot = add(box, "div", "");
        pendingSlot.className = "inquiry-pending-slot";

        HTMLElement presets = add(box, "md-chip-set", "");
        presets.className = "inquiry-presets";
        String[] quickQuestions = new String[]{
                Labels.t("inbox.s039", "실패 시 롤백과 복구 절차는?"),
                Labels.t("inbox.s040", "다른 선택지와 핵심 차이는?"),
                Labels.t("inbox.s041", "놓친 부작용이나 선행 조건은?")
        };
        for (String preset : quickQuestions) {
            HTMLElement btn = add(presets, "md-suggestion-chip", "");
            btn.setAttribute("label", preset);
            btn.className = "preset-chip";
            Icons.slot(btn, "icon", Icons.LIGHTBULB);
            btn.addEventListener("click", evt -> {
                setFieldValue(input, preset);
                host.draftQuestions.put(cardKey, preset);
                input.focus();
            });
        }

        HTMLElement formRow = add(box, "div", "");
        formRow.className = "inquiry-form";
        formRow.appendChild(seatSelect);

        SessionSuggestBox sessionBox = new SessionSuggestBox(
                formRow,
                "",
                "inquiry-session",
                Labels.t("inbox.s062", "대화 세션 선택"),
                newSessionInput,
                picked -> host.draftSessions.put(cardKey, picked)
        );
        formRow.appendChild(newSessionInput);
        formRow.appendChild(input);

        JSONObject caseSessionsMap = obj(payload, "case_sessions");
        Runnable rebuildSessionOptions = () -> {
            String curSeat = fieldValue(seatSelect).trim();
            if (curSeat.isEmpty()) curSeat = initialSeat;

            Set<String> extra = new LinkedHashSet<>();
            String latestHistorySess = "";
            for (JSONValue iv : history) {
                JSONObject inq = iv.isObject();
                if (inq != null && !str(inq, "session_id").isEmpty()) {
                    String s = str(inq, "session_id").trim();
                    if (curSeat.equals(str(inq, "target_seat"))) {
                        extra.add(s);
                        latestHistorySess = s;
                    }
                }
            }
            JSONObject owners = obj(payload, "case_seats");
            String caseAssignedSess = caseSessionsMap != null && owners != null && curSeat.equals(str(owners, caseId)) ? str(caseSessionsMap, caseId).trim() : "";
            if (!caseAssignedSess.isEmpty()) {
                extra.add(caseAssignedSess);
            }

            List<SessionSuggestBox.SessionItem> items = SessionSuggestBox.parseSeatItems(payload, curSeat, extra);
            String prefSess = SessionSuggestBox.resolvePreferredSession(payload, curSeat, items);
            String activeSess = host.draftSessions.get(cardKey);
            if (activeSess == null || activeSess.trim().isEmpty()) {
                if (!latestHistorySess.isEmpty()) {
                    activeSess = latestHistorySess;
                } else if (!caseAssignedSess.isEmpty()) {
                    activeSess = caseAssignedSess;
                } else {
                    activeSess = prefSess;
                }
                host.draftSessions.put(cardKey, activeSess);
            }
            sessionBox.updateItems(curSeat, items, prefSess, activeSess);
        };
        rebuildSessionOptions.run();

        seatSelect.addEventListener("change", evt -> {
            String pickedSeat = fieldValue(seatSelect).trim();
            host.draftSeats.put(cardKey, pickedSeat);
            host.draftSessions.remove(cardKey);
            sessionBox.selectExisting("default");
            rebuildSessionOptions.run();
        });

        HTMLElement sendBtn = add(formRow, "md-filled-tonal-button", Labels.t("inbox.s042", "질문 보내기"));
        sendBtn.className = "inquiry-send";
        Icons.slot(sendBtn, "icon", Icons.PAPER_PLANE);

        final java.util.function.Consumer<String[]>[] dispatchInquiryRef = new java.util.function.Consumer[]{null};

        Runnable renderPendingSlot = () -> {
            while (pendingSlot.firstChild != null) pendingSlot.removeChild(pendingSlot.firstChild);
            String[] pendingInfo = host.pendingQuestions.get(cardKey);
            String[] failedInfo = pendingInfo == null ? host.failedQuestions.get(cardKey) : null;
            if (pendingInfo == null && failedInfo == null) {
                pendingSlot.setAttribute("hidden", "");
                sendBtn.removeAttribute("disabled");
                return;
            }
            pendingSlot.removeAttribute("hidden");
            if (pendingInfo != null) {
                sendBtn.setAttribute("disabled", "");
                String pSeat = pendingInfo[0];
                String pSess = pendingInfo[1];
                String pQuestion = pendingInfo[2];
                String displaySess = pSess.length() > 18 ? (pSess.substring(0, 8) + "...") : pSess;

                HTMLElement pendingThread = add(pendingSlot, "div", "");
                pendingThread.className = "inquiry-pending-thread";
                HTMLElement pendingTurn = add(pendingThread, "div", "");
                pendingTurn.className = "chat-exchange chat-exchange-pending";
                pendingTurn.setAttribute("data-pending", "true");

                HTMLElement userBubble = add(pendingTurn, "div", "");
                userBubble.className = "chat-bubble chat-bubble-user";
                HTMLElement userMeta = add(userBubble, "div", "");
                userMeta.className = "chat-bubble-meta";
                HTMLElement sessTag = add(userMeta, "span", "[" + displaySess + "]");
                sessTag.className = "chat-session-tag";
                sessTag.title = pSess;
                HTMLElement userBody = add(userBubble, "div", "");
                userBody.className = "chat-user-body";
                renderMarkdown(userBody, pQuestion);

                HTMLElement agentBubble = add(pendingTurn, "div", "");
                agentBubble.className = "chat-bubble chat-bubble-agent chat-bubble-pending";
                agentBubble.setAttribute("role", "status");
                agentBubble.setAttribute("aria-live", "polite");
                agentBubble.setAttribute("aria-busy", "true");
                HTMLElement agentHead = add(agentBubble, "div", "");
                agentHead.className = "inquiry-meta chat-agent-head";
                add(agentHead, "span", pSeat).className = "inquiry-speaker";

                HTMLElement pendingStatus = add(agentBubble, "div", "");
                pendingStatus.className = "chat-pending-status";
                HTMLElement spinner = (HTMLElement) DomGlobal.document.createElement("md-circular-progress");
                spinner.className = "chat-pending-spinner";
                spinner.setAttribute("indeterminate", "");
                spinner.setAttribute("aria-hidden", "true");
                pendingStatus.appendChild(spinner);
                add(pendingStatus, "span", Labels.t("inbox.sendingStatus", "보내는 중..."));
                return;
            }
            sendBtn.removeAttribute("disabled");
            final String fSeat = failedInfo[0];
            final String fSess = failedInfo[1];
            final String fQuestion = failedInfo[2];
            final String fErr = failedInfo.length > 3 ? failedInfo[3] : "";
            String displaySess = fSess.length() > 18 ? (fSess.substring(0, 8) + "...") : fSess;

            HTMLElement failedThread = add(pendingSlot, "div", "");
            failedThread.className = "inquiry-pending-thread";
            HTMLElement failedTurn = add(failedThread, "div", "");
            failedTurn.className = "chat-exchange chat-exchange-failed";
            failedTurn.setAttribute("data-failed", "true");

            HTMLElement failedWrap = add(failedTurn, "div", "");
            failedWrap.className = "chat-user-failed-wrap";

            HTMLElement retryBtn = (HTMLElement) DomGlobal.document.createElement("md-icon-button");
            retryBtn.className = "chat-retry-btn";
            retryBtn.setAttribute("type", "button");
            String retryLabel = Labels.t("inbox.retrySend", "다시 보내기");
            retryBtn.setAttribute("aria-label", retryLabel);
            retryBtn.title = retryLabel;
            Icons.inline(retryBtn, Icons.ARROWS_ROTATE);
            retryBtn.addEventListener("click", evt -> {
                if (dispatchInquiryRef[0] != null) {
                    dispatchInquiryRef[0].accept(new String[]{fSeat, fSess, fQuestion});
                }
            });
            failedWrap.appendChild(retryBtn);

            HTMLElement userBubble = add(failedWrap, "div", "");
            userBubble.className = "chat-bubble chat-bubble-user";
            HTMLElement userMeta = add(userBubble, "div", "");
            userMeta.className = "chat-bubble-meta";
            HTMLElement sessTag = add(userMeta, "span", "[" + displaySess + "]");
            sessTag.className = "chat-session-tag";
            sessTag.title = fSess;
            add(userMeta, "span", Labels.t("inbox.sendFailed", "전송 실패")).className = "chat-failed-badge";
            HTMLElement userBody = add(userBubble, "div", "");
            userBody.className = "chat-user-body";
            renderMarkdown(userBody, fQuestion);

            if (!fErr.trim().isEmpty()) {
                add(failedTurn, "div", fErr).className = "chat-failed-error";
            }
        };

        dispatchInquiryRef[0] = args -> {
            if (host.pendingQuestions.containsKey(cardKey)) return;
            final String resolvedSeat = args[0];
            final String resolvedSess = args[1];
            final String q = args[2];
            host.failedQuestions.remove(cardKey);
            sessionBox.selectExisting(resolvedSess);
            host.draftSessions.put(cardKey, resolvedSess);
            host.draftQuestions.remove(cardKey);
            host.pendingQuestions.put(cardKey, new String[]{resolvedSeat, resolvedSess, q});
            renderPendingSlot.run();
            Inbox.currentGateway.ask(caseId, decisionId, resolvedSeat, resolvedSess, q, resJson -> {
                host.pendingQuestions.remove(cardKey);
                JSONObject parsed = parse(resJson);
                String errMsg = str(parsed, "__nerv_error");
                boolean failed = resJson == null || resJson.trim().isEmpty() || !errMsg.isEmpty();
                if (failed) {
                    host.failedQuestions.put(cardKey, new String[]{resolvedSeat, resolvedSess, q, errMsg});
                    renderPendingSlot.run();
                } else {
                    host.failedQuestions.remove(cardKey);
                }
            });
        };
        renderPendingSlot.run();

        Runnable send = () -> {
            if (host.pendingQuestions.containsKey(cardKey)) return;
            String q = fieldValue(input).trim();
            if (q.isEmpty()) {
                input.focus();
                return;
            }
            String resolvedSeat = fieldValue(seatSelect).trim();
            if (resolvedSeat.isEmpty()) resolvedSeat = initialSeat;
            String resolvedSess = sessionBox.currentSession();
            if (resolvedSess.isEmpty()) resolvedSess = "default";
            setFieldValue(input, "");
            dispatchInquiryRef[0].accept(new String[]{resolvedSeat, resolvedSess, q});
        };
        input.addEventListener("keydown", evt -> {
            KeyboardEvent ke = Js.uncheckedCast(evt);
            if ("Enter".equals(ke.key) && (ke.ctrlKey || ke.metaKey)) {
                evt.preventDefault();
                send.run();
            }
        });
        sendBtn.addEventListener("click", evt -> send.run());
    }

}
