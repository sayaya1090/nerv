package dev.sayaya.nerv.inbox;

import dev.sayaya.nerv.components.Icons;
import dev.sayaya.nerv.components.Labels;

import com.google.gwt.core.client.EntryPoint;
import com.google.gwt.http.client.URL;
import com.google.gwt.json.client.JSONObject;
import com.google.gwt.json.client.JSONValue;
import dev.sayaya.nerv.bridge.Host;
import dev.sayaya.nerv.components.Live;
import dev.sayaya.rx.Subscription;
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

import static dev.sayaya.nerv.components.View.*;

public class Inbox implements EntryPoint {
    // Expire client-cached tokens 10 minutes before the server's 2-hour TTL so operators can re-mint seamlessly.
    private static final double EVIDENCE_TOKEN_MAX_AGE_MS = 110.0 * 60.0 * 1000.0;

    private final Set<String> expandedEvidenceGates = new HashSet<>();
    private final Set<String> failedEvidenceGates = new HashSet<>();
    private final Map<String, String> evidenceTokens = new HashMap<>();
    private final Map<String, Double> evidenceTokenMintedAtMs = new HashMap<>();
    private final Set<String> expandedInquiries = new HashSet<>();
    private final Map<String, String> draftQuestions = new HashMap<>();
    private final Map<String, String> draftSeats = new HashMap<>();
    private final Map<String, String> draftSessions = new HashMap<>();

    private Subscription live;

    public void onModuleLoad() {
        Host.onEvidenceInvalidated(this::clearToken);
        Host.register("inbox", this::render);
    }

    private boolean hasFreshToken(String cardKey) {
        String tok = evidenceTokens.get(cardKey);
        if (tok == null || tok.isEmpty()) return false;
        Double mintedAt = evidenceTokenMintedAtMs.get(cardKey);
        if (mintedAt == null) return false;
        return (JsDate.now() - mintedAt) < EVIDENCE_TOKEN_MAX_AGE_MS;
    }

    private void clearToken(String cardKey) {
        if ("*".equals(cardKey)) {
            evidenceTokens.clear();
            evidenceTokenMintedAtMs.clear();
            expandedEvidenceGates.clear();
            failedEvidenceGates.clear();
            return;
        }
        evidenceTokens.remove(cardKey);
        evidenceTokenMintedAtMs.remove(cardKey);
        expandedEvidenceGates.remove(cardKey);
        failedEvidenceGates.remove(cardKey);
    }

    /** Removes a resolved card in place the moment decision.resolved arrives (before the shell's silent refetch). */
    private void onResolved(jsinterop.base.JsPropertyMap<Object> e) {
        String decisionId = Live.data(e, "decision_id");
        if (decisionId.isEmpty()) return;
        elemental2.dom.Element card = root() == null ? null : root().querySelector("[data-decision-id='" + decisionId.replace("'", "") + "']");
        if (card != null) {
            card.setAttribute("data-live", "resolved");
            DomGlobal.setTimeout(ignore -> { if (card.parentNode != null) card.parentNode.removeChild(card); }, 260);
        }
    }

    private void render(String source, String detail) {
        Live.stop(live);
        live = Live.on(this::onResolved, "decision.resolved");
        JSONObject payload = parse(source);
        JSONObject inquiriesMap = obj(payload, "inquiries");
        JSONObject assigneesMap = obj(payload, "assignees");
        JSONObject seatSessionsMap = obj(payload, "seat_sessions");
        JSONObject seatSessionMetaMap = obj(payload, "seat_session_meta");
        JSONObject caseLinksMap = obj(payload, "case_links");
        JSONObject ciReportsMap = obj(payload, "ci_reports");
        JSONObject gitopsReportsMap = obj(payload, "gitops_reports");
        JSONObject canaryReportsMap = obj(payload, "canary_reports");
        JSONObject docRefsMap = obj(payload, "doc_refs");
        Set<String> activeKeys = new HashSet<>();

        for (JSONValue value : values(payload, "items")) {
            JSONObject row = value.isObject();
            String id = str(row, "decision_id"), caseId = str(row, "case_id");
            String cardKey = caseId + "/" + id;
            activeKeys.add(cardKey);
            String riskTier = str(row, "risk_tier");
            boolean highRisk = "high".equals(riskTier);
            boolean alreadyResolved = row != null && row.get("resolved") != null
                    && row.get("resolved").isBoolean() != null && row.get("resolved").isBoolean().booleanValue();

            String kind = str(row, "kind");
            HTMLElement c = card(caseId + " / " + id, str(row, "headline"), decisionKindLabel(kind));
            c.setAttribute("data-decision-id", id);
            c.className = "inbox-card";
            decorateCardBadge(c, decisionKindIcon(kind));
            if (!caseId.isEmpty()) {
                Element hdrCode = c.querySelector("header > code");
                if (hdrCode != null) {
                    String origCode = hdrCode.textContent;
                    hdrCode.textContent = "";
                    hdrCode.className = "card-link-code";
                    hdrCode.setAttribute("role", "link");
                    hdrCode.setAttribute("tabindex", "0");
                    Icons.inline(hdrCode, Icons.FOLDER_OPEN);
                    hdrCode.appendChild(DomGlobal.document.createTextNode(origCode));
                    hdrCode.addEventListener("click", evt -> Host.go("/cases/" + URL.encodePathSegment(caseId)));
                }
            }
            if (caseLinksMap != null) {
                externalLinks(c, values(caseLinksMap, caseId));
            }

            HTMLElement summaryStrip = add(c, "div", "");
            summaryStrip.className = "inbox-summary-grid";
            summaryCell(summaryStrip, Labels.t("inbox.s001", "결정 유형"), decisionKindLabel(kind), Icons.COMPASS_DRAFTING);
            summaryCell(summaryStrip, Labels.t("inbox.s002", "위험 등급"), riskTierLabel(riskTier), highRisk ? Icons.TRIANGLE_EXCLAMATION_SOLID : Icons.SHIELD_CHECK);
            summaryCell(summaryStrip, Labels.t("inbox.s003", "보류 시 영향"), str(row, "blocking_impact"), Icons.CLOCK);
            if (!str(row, "ref_id").isEmpty()) {
                summaryCell(summaryStrip, Labels.t("inbox.s004", "검토 대상"), str(row, "ref_id"), Icons.CODE_BRANCH);
            }

            JSONObject review = obj(row, "declassify");
            boolean declass = "declassify".equals(kind);
            boolean reviewable = review != null && !str(review, "source_sha256").isEmpty() && !str(review, "public_payload_sha256").isEmpty();
            if (reviewable) {
                HTMLElement declassMeta = add(c, "div", "");
                declassMeta.className = "inbox-summary-grid";
                summaryCell(declassMeta, Labels.t("inbox.s005", "사내 원본"), str(review, "source_uri"), Icons.LOCK);
                summaryCell(declassMeta, Labels.t("inbox.s006", "외부 게시 경로"), str(review, "target_public_uri"), Icons.GLOBE);
                summaryCell(declassMeta, Labels.t("inbox.s007", "무결성 대조"), Labels.t("inbox.s008", "원본 및 공개본 위변조 방지 고정됨"), Icons.SHIELD_CHECK_SOLID);
                add(c, "pre", str(review, "public_payload"));
            } else if (declass) {
                add(c, "p", Labels.t("inbox.s009", "검토할 공개본이 없습니다. 원본을 확인하고 반출을 다시 요청하세요."));
            } else if (!str(row, "target_sha256").isEmpty()) {
                fieldWithIcon(c, Labels.t("inbox.s007", "무결성 대조"), Labels.t("inbox.s010", "승인 대상 스냅샷 고정됨"), Icons.SHIELD_CHECK_SOLID);
            }

            if (ciReportsMap != null) {
                renderCIReport(c, obj(ciReportsMap, id));
            }
            if (gitopsReportsMap != null) {
                renderGitOpsReport(c, obj(gitopsReportsMap, id));
            }
            if (canaryReportsMap != null) {
                renderCanaryReport(c, obj(canaryReportsMap, id));
            }
            if (docRefsMap != null) {
                renderDocReferences(c, values(docRefsMap, id));
            }

            // High-risk unresolved approvals require a server-issued one-time `evidence_token` minted by
            // `POST /api/decisions/evidence` when the manager opens `<details class="evidence-gate">`.
            boolean freshTok = hasFreshToken(cardKey);
            if (!freshTok) {
                evidenceTokens.remove(cardKey);
                evidenceTokenMintedAtMs.remove(cardKey);
            }
            boolean[] tokenReady = new boolean[]{!highRisk || alreadyResolved || freshTok};
            boolean[] requesting = new boolean[]{false};
            List<HTMLElement> gatedApprovalButtons = new ArrayList<>();
            HTMLDetailsElement[] evGateHolder = new HTMLDetailsElement[]{null};
            Runnable[] mintRunner = new Runnable[]{null};

            List<JSONValue> evItems = values(row, "tried_and_evidence");
            if (highRisk && !alreadyResolved && !evItems.isEmpty()) {
                HTMLDetailsElement evGate = (HTMLDetailsElement) DomGlobal.document.createElement("details");
                evGateHolder[0] = evGate;
                evGate.className = "doc-reader evidence-gate";
                boolean wasExpanded = expandedEvidenceGates.contains(cardKey);
                boolean hadFailedMint = failedEvidenceGates.contains(cardKey) && !tokenReady[0];
                if (wasExpanded) evGate.open = true;
                HTMLElement gateSummary = add(evGate, "summary", "");
                Element gateIcon = Icons.inline(gateSummary,
                        tokenReady[0] ? Icons.SHIELD_CHECK_SOLID : (hadFailedMint ? Icons.TRIANGLE_EXCLAMATION_SOLID : Icons.LOCK));
                HTMLElement gateText = add(gateSummary, "span",
                        tokenReady[0]
                                ? Labels.t("inbox.s011", "검증 근거 열람 완료 - 일회용 승인 토큰 발급됨 (") + evItems.size() + Labels.t("inbox.s012", "건)")
                                : (hadFailedMint
                                        ? Labels.t("inbox.s015", "승인 토큰 발급 실패 — 다시 눌러 재시도 (") + evItems.size() + Labels.t("inbox.s012", "건)")
                                        : Labels.t("inbox.s013", "고위험 결정 — 승인 전 검증 근거 열람 필수 (") + evItems.size() + Labels.t("inbox.s012", "건)")));
                for (JSONValue item : evItems) {
                    String line = humanizeEvidenceLine(item.isString().stringValue());
                    if (!line.isEmpty()) add(evGate, "blockquote", line);
                }
                Runnable requestNewToken = () -> {
                    if (requesting[0]) return;
                    requesting[0] = true;
                    tokenReady[0] = false;
                    failedEvidenceGates.remove(cardKey);
                    for (HTMLElement b : gatedApprovalButtons) b.setAttribute("disabled", "");
                    Icons.update(gateIcon, Icons.ARROWS_ROTATE);
                    gateText.textContent = Labels.t("inbox.s014", "검증 근거 확인 중 - 일회용 승인 토큰 발급 요청…");
                    Host.inspectEvidence(caseId, id, tok -> {
                        requesting[0] = false;
                        if (tok == null || tok.isEmpty()) {
                            tokenReady[0] = false;
                            failedEvidenceGates.add(cardKey);
                            Icons.update(gateIcon, Icons.TRIANGLE_EXCLAMATION_SOLID);
                            gateText.textContent = Labels.t("inbox.s015", "승인 토큰 발급 실패 — 다시 눌러 재시도 (") + evItems.size() + Labels.t("inbox.s012", "건)");
                            return;
                        }
                        failedEvidenceGates.remove(cardKey);
                        evidenceTokens.put(cardKey, tok);
                        evidenceTokenMintedAtMs.put(cardKey, JsDate.now());
                        tokenReady[0] = true;
                        Icons.update(gateIcon, Icons.SHIELD_CHECK_SOLID);
                        gateText.textContent = Labels.t("inbox.s011", "검증 근거 열람 완료 - 일회용 승인 토큰 발급됨 (") + evItems.size() + Labels.t("inbox.s012", "건)");
                        for (HTMLElement b : gatedApprovalButtons) b.removeAttribute("disabled");
                    });
                };
                mintRunner[0] = requestNewToken;

                HTMLElement reissueBtn = add(evGate, "md-outlined-button", Labels.t("inbox.s016", "일회용 승인 토큰 재발급"));
                reissueBtn.className = "reissue-token";
                Icons.slot(reissueBtn, "icon", Icons.KEY);
                reissueBtn.addEventListener("click", evt -> {
                    evidenceTokens.remove(cardKey);
                    evidenceTokenMintedAtMs.remove(cardKey);
                    failedEvidenceGates.remove(cardKey);
                    requestNewToken.run();
                });

                boolean[] ignoreInitialToggle = new boolean[]{wasExpanded};
                evGate.addEventListener("toggle", evt -> {
                    if (ignoreInitialToggle[0]) {
                        ignoreInitialToggle[0] = false;
                        if (evGate.open) return;
                    }
                    if (evGate.open) {
                        expandedEvidenceGates.add(cardKey);
                        if (!hasFreshToken(cardKey)) {
                            requestNewToken.run();
                        }
                    } else {
                        expandedEvidenceGates.remove(cardKey);
                        failedEvidenceGates.remove(cardKey);
                    }
                });
                if (wasExpanded && !tokenReady[0] && !hadFailedMint) {
                    requestNewToken.run();
                }
                c.appendChild(evGate);
            } else {
                for (JSONValue item : evItems) {
                    String line = humanizeEvidenceLine(item.isString().stringValue());
                    if (!line.isEmpty()) add(c, "blockquote", line);
                }
            }

            renderInquiryBox(c, caseId, id, cardKey, row, highRisk, inquiriesMap, assigneesMap, seatSessionsMap, seatSessionMetaMap);

            String snapshot = str(payload, "snapshot_token");
            HTMLElement optionsStack = add(c, "div", "");
            optionsStack.className = "inbox-options-list";
            for (JSONValue item : values(row, "options")) {
                JSONObject option = item.isObject();
                String key = str(option, "option_id"), label = str(option, "label");
                if (declass && !reviewable && isApprovalChoice(row, key)) continue;
                boolean isApproval = isApprovalChoice(row, key);
                HTMLElement choice = add(optionsStack, "section", "");
                choice.className = "inbox-option-row";
                HTMLElement detailCol = add(choice, "div", "");
                detailCol.className = "inbox-option-detail";
                fieldWithIcon(detailCol, Labels.t("inbox.s017", "예상 결과"), str(option, "expected_outcome"), Icons.ARROW_RIGHT);
                fieldWithIcon(detailCol, Labels.t("inbox.s018", "검토 위험"), str(option, "risk"), Icons.SHIELD_CHECK);
                HTMLElement actionCol = add(choice, "div", "");
                actionCol.className = "inbox-option-action";
                boolean primary = key.equals(str(row, "recommendation"));
                HTMLElement btn = add(actionCol, primary ? "md-filled-button" : "md-filled-tonal-button", label);
                if (primary) {
                    Icons.slot(btn, "icon", Icons.CHECK);
                } else {
                    Icons.slot(btn, "icon", (isApproval || key.startsWith("merge_case:")) ? Icons.CODE_BRANCH : Icons.BAN);
                }
                if (highRisk && isApproval && !alreadyResolved) {
                    gatedApprovalButtons.add(btn);
                    if (!tokenReady[0]) {
                        btn.setAttribute("disabled", "");
                    }
                }
                boolean quickConfirm = "case_propose".equals(kind) && ("admit_case".equals(key) || key.startsWith("merge_case:"));
                btn.addEventListener("click", evt -> {
                    if (highRisk && isApproval && !alreadyResolved && !hasFreshToken(cardKey)) {
                        if (evGateHolder[0] != null) evGateHolder[0].open = true;
                        if (mintRunner[0] != null) mintRunner[0].run();
                        return;
                    }
                    if (quickConfirm) {
                        Host.resolveQuick(caseId, id, key, snapshot);
                        return;
                    }
                    Host.resolve(caseId, id, key, label, snapshot, evidenceTokens.getOrDefault(cardKey, ""));
                });
            }
            List<JSONValue> sysActions = values(row, "system_actions");
            if (!sysActions.isEmpty()) {
                divider(c);
                HTMLElement controls = add(c, "footer", "");
                for (JSONValue item : sysActions) {
                    String key = item.isString().stringValue();
                    String label = key.equals("defer")
                            ? Labels.t("inbox.s019", "결정 보류")
                            : (key.equals("abort_case")
                            ? ("case_propose".equals(kind) ? Labels.t("inbox.s061", "제안 기각") : Labels.t("inbox.s020", "케이스 중단"))
                            : key);
                    if ("defer".equals(key)) {
                        textActionWithIcon(controls, label, () -> Host.resolve(caseId, id, key, label, snapshot, ""), Icons.CLOCK);
                    } else {
                        actionWithIcon(controls, label, () -> Host.resolve(caseId, id, key, label, snapshot, ""), false, "abort_case".equals(key) ? Icons.BAN : null, false);
                    }
                }
            }
        }
        evidenceTokens.keySet().retainAll(activeKeys);
        evidenceTokenMintedAtMs.keySet().retainAll(activeKeys);
        expandedEvidenceGates.retainAll(activeKeys);
        failedEvidenceGates.retainAll(activeKeys);
        expandedInquiries.retainAll(activeKeys);
        draftQuestions.keySet().retainAll(activeKeys);
        draftSeats.keySet().retainAll(activeKeys);
        draftSessions.keySet().retainAll(activeKeys);
        if (root().childElementCount == 0) {
            empty(detail.isEmpty() ? Labels.t("inbox.s021", "대기 중인 결정이 없습니다.") : Labels.t("inbox.s022", "이 구역에서 해당 항목을 찾을 수 없습니다."));
        }
    }

    private void renderInquiryBox(
            HTMLElement cardEl,
            String caseId,
            String decisionId,
            String cardKey,
            JSONObject decisionRow,
            boolean highRisk,
            JSONObject inquiriesMap,
            JSONObject assigneesMap,
            JSONObject seatSessionsMap,
            JSONObject seatSessionMetaMap
    ) {
        HTMLElement box = add(cardEl, "div", "");
        box.className = "inquiry-box";

        HTMLElement head = add(box, "div", "");
        head.className = "inquiry-head";
        HTMLElement h3 = add(head, "h3", "");
        Icons.inline(h3, Icons.COMMENT_QUESTION);
        add(h3, "span", Labels.t("inbox.s023", "결정 전 담당 에이전트 질의 및 참고 의견"));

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
                if (expandedInquiries.contains(cardKey)) collapse.open = true;
                HTMLElement colSum = add(collapse, "summary", "");
                Icons.inline(colSum, Icons.COMMENT_QUESTION);
                colSum.appendChild(DomGlobal.document.createTextNode(Labels.t("inbox.s024", "참고용 질의응답 펼치기 (") + history.size() + Labels.t("inbox.s025", "건 - 미검증 응답은 승인 근거에서 제외)")));
                collapse.addEventListener("toggle", evt -> {
                    if (collapse.open) expandedInquiries.add(cardKey);
                    else expandedInquiries.remove(cardKey);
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
                String sessPrefix = (!inqSess.isEmpty() && !"default".equals(inqSess)) ? ("[" + inqSess + "] ") : "";
                HTMLElement qEl = add(metaRow, "div", sessPrefix + Labels.t("inbox.s026", "질문 (") + seat + Labels.t("inbox.s027", " 앞): ") + str(inq, "question"));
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
                        ? (seat + (del.isEmpty() ? "" : " / " + del) + Labels.t("inbox.s032", " (미검증 의견)"))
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
        seatSelect.className = "inquiry-seat";
        seatSelect.setAttribute("label", Labels.t("inbox.s035", "담당 에이전트"));
        seatSelect.setAttribute("placeholder", Labels.t("inbox.s035", "담당 에이전트"));
        seatSelect.setAttribute("aria-label", Labels.t("inbox.s035", "담당 에이전트"));
        Icons.slot(seatSelect, "leading-icon", Icons.USERS);
        String savedSeat = draftSeats.get(cardKey);
        String initialSeat = savedSeat != null && seats.contains(savedSeat) ? savedSeat : (seats.isEmpty() ? "" : seats.get(0));
        for (String seatId : seats) {
            HTMLElement opt = (HTMLElement) DomGlobal.document.createElement("md-select-option");
            opt.setAttribute("value", seatId);
            if (seatId.equals(initialSeat)) opt.setAttribute("selected", "");
            add(opt, "div", seatId).setAttribute("slot", "headline");
            seatSelect.appendChild(opt);
        }

        HTMLElement sessionSelect = (HTMLElement) DomGlobal.document.createElement("md-outlined-select");
        sessionSelect.className = "inquiry-session";
        sessionSelect.setAttribute("label", Labels.t("inbox.s062", "대화 세션 선택"));
        sessionSelect.setAttribute("aria-label", Labels.t("inbox.s062", "대화 세션 선택"));
        Icons.slot(sessionSelect, "leading-icon", Icons.CODE_BRANCH);

        HTMLElement newSessionInput = (HTMLElement) DomGlobal.document.createElement("md-outlined-text-field");
        newSessionInput.className = "inquiry-session-input";
        newSessionInput.setAttribute("label", Labels.t("inbox.s064", "새 세션 ID"));
        newSessionInput.setAttribute("aria-label", Labels.t("inbox.s064", "새 세션 ID"));
        newSessionInput.setAttribute("placeholder", "s-2");
        Icons.slot(newSessionInput, "leading-icon", Icons.CODE_BRANCH);
        newSessionInput.setAttribute("hidden", "");

        final boolean[] creatingNewSession = new boolean[]{false};
        Runnable rebuildSessionOptions = () -> {
            String curSeat = fieldValue(seatSelect).trim();
            if (curSeat.isEmpty()) curSeat = initialSeat;
            while (sessionSelect.firstChild != null) sessionSelect.removeChild(sessionSelect.firstChild);
            Icons.slot(sessionSelect, "leading-icon", Icons.CODE_BRANCH);

            Map<String, String> titleBySession = new HashMap<>();
            if (seatSessionMetaMap != null && !curSeat.isEmpty()) {
                for (JSONValue mv : values(seatSessionMetaMap, curSeat)) {
                    JSONObject mo = mv.isObject();
                    if (mo != null && !str(mo, "session_id").isEmpty() && !str(mo, "title").isEmpty()) {
                        titleBySession.put(str(mo, "session_id"), str(mo, "title"));
                    }
                }
            }
            Set<String> known = new LinkedHashSet<>();
            known.add("default");
            if (seatSessionsMap != null && !curSeat.isEmpty()) {
                for (JSONValue sv : values(seatSessionsMap, curSeat)) {
                    if (sv.isString() != null && !sv.isString().stringValue().trim().isEmpty()) {
                        known.add(sv.isString().stringValue().trim());
                    }
                }
            }
            for (JSONValue iv : history) {
                JSONObject inq = iv.isObject();
                if (inq != null && curSeat.equals(str(inq, "target_seat")) && !str(inq, "session_id").isEmpty()) {
                    known.add(str(inq, "session_id"));
                }
            }
            String activeSess = draftSessions.get(cardKey);
            if (activeSess == null || activeSess.trim().isEmpty()) {
                activeSess = "default";
            }
            if (!creatingNewSession[0]) {
                known.add(activeSess);
            }
            for (String sName : known) {
                HTMLElement opt = (HTMLElement) DomGlobal.document.createElement("md-select-option");
                opt.setAttribute("value", sName);
                if (!creatingNewSession[0] && sName.equals(activeSess)) opt.setAttribute("selected", "");
                String t = titleBySession.get(sName);
                String headline = (!"default".equals(sName) && t != null && !t.isEmpty()) ? (sName + " - " + t) : sName;
                add(opt, "div", headline).setAttribute("slot", "headline");
                sessionSelect.appendChild(opt);
            }
            HTMLElement newOpt = (HTMLElement) DomGlobal.document.createElement("md-select-option");
            newOpt.setAttribute("value", "__new__");
            if (creatingNewSession[0]) newOpt.setAttribute("selected", "");
            add(newOpt, "div", Labels.t("inbox.s063", "+ 새 세션 열기")).setAttribute("slot", "headline");
            sessionSelect.appendChild(newOpt);
            setFieldValue(sessionSelect, creatingNewSession[0] ? "__new__" : activeSess);
            if (creatingNewSession[0]) {
                newSessionInput.removeAttribute("hidden");
                setFieldValue(newSessionInput, activeSess);
            } else {
                newSessionInput.setAttribute("hidden", "");
            }
        };
        rebuildSessionOptions.run();

        seatSelect.addEventListener("change", evt -> {
            String pickedSeat = fieldValue(seatSelect);
            draftSeats.put(cardKey, pickedSeat);
            creatingNewSession[0] = false;
            draftSessions.put(cardKey, "default");
            rebuildSessionOptions.run();
        });
        sessionSelect.addEventListener("change", evt -> {
            String pickedSess = fieldValue(sessionSelect).trim();
            if ("__new__".equals(pickedSess)) {
                Set<String> existing = new LinkedHashSet<>();
                existing.add("default");
                String curSeat = fieldValue(seatSelect).trim();
                if (seatSessionsMap != null && !curSeat.isEmpty()) {
                    for (JSONValue sv : values(seatSessionsMap, curSeat)) {
                        if (sv.isString() != null && !sv.isString().stringValue().trim().isEmpty()) {
                            existing.add(sv.isString().stringValue().trim());
                        }
                    }
                }
                int idx = Math.max(2, existing.size() + 1);
                while (existing.contains("s-" + idx)) idx++;
                String suggested = "s-" + idx;
                creatingNewSession[0] = true;
                draftSessions.put(cardKey, suggested);
                rebuildSessionOptions.run();
                newSessionInput.focus();
            } else if (!pickedSess.isEmpty()) {
                creatingNewSession[0] = false;
                draftSessions.put(cardKey, pickedSess);
                newSessionInput.setAttribute("hidden", "");
            }
        });
        newSessionInput.addEventListener("input", evt -> {
            String typed = fieldValue(newSessionInput).trim();
            draftSessions.put(cardKey, typed.isEmpty() ? "default" : typed);
        });

        HTMLElement input = (HTMLElement) DomGlobal.document.createElement("md-outlined-text-field");
        input.className = "inquiry-input agent-prompt-textarea";
        input.setAttribute("type", "textarea");
        input.setAttribute("rows", "4");
        input.setAttribute("label", Labels.t("inbox.s038", "담당자에게 보낼 질문"));
        input.setAttribute("placeholder", Labels.t("inbox.s037", "담당자에게 근거, 영향, 롤백, 대안을 질문하세요…"));
        input.setAttribute("aria-label", Labels.t("inbox.s038", "담당자에게 보낼 질문"));
        String savedDraft = draftQuestions.get(cardKey);
        if (savedDraft != null) {
            setFieldValue(input, savedDraft);
        }
        input.addEventListener("input", evt -> draftQuestions.put(cardKey, fieldValue(input)));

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
                draftQuestions.put(cardKey, preset);
                input.focus();
            });
        }

        HTMLElement formRow = add(box, "div", "");
        formRow.className = "inquiry-form";
        formRow.appendChild(seatSelect);
        formRow.appendChild(sessionSelect);
        formRow.appendChild(newSessionInput);
        formRow.appendChild(input);

        Runnable send = () -> {
            String q = fieldValue(input).trim();
            if (q.isEmpty()) {
                input.focus();
                return;
            }
            String selSess = fieldValue(sessionSelect).trim();
            String resolvedSess = "__new__".equals(selSess) || creatingNewSession[0]
                    ? fieldValue(newSessionInput).trim()
                    : selSess;
            if (resolvedSess.isEmpty()) resolvedSess = "default";
            creatingNewSession[0] = false;
            draftSessions.put(cardKey, resolvedSess);
            draftQuestions.remove(cardKey);
            Host.ask(caseId, decisionId, fieldValue(seatSelect), resolvedSess, q);
        };
        input.addEventListener("keydown", evt -> {
            KeyboardEvent ke = Js.uncheckedCast(evt);
            if ("Enter".equals(ke.key) && (ke.ctrlKey || ke.metaKey)) {
                evt.preventDefault();
                send.run();
            }
        });
        HTMLElement sendBtn = add(formRow, "md-filled-tonal-button", Labels.t("inbox.s042", "질문하기"));
        sendBtn.className = "inquiry-send";
        Icons.slot(sendBtn, "icon", Icons.PAPER_PLANE);
        sendBtn.addEventListener("click", evt -> send.run());
    }

    private static void summaryCell(HTMLElement grid, String label, String value, Icons.Icon icon) {
        if (value == null || value.isEmpty()) return;
        HTMLElement item = add(grid, "div", "");
        item.className = "inbox-summary-cell";
        HTMLElement lbl = add(item, "span", "");
        if (icon != null) Icons.inline(lbl, icon);
        lbl.appendChild(DomGlobal.document.createTextNode(label));
        add(item, "strong", value);
    }

    private static Icons.Icon decisionKindIcon(String kind) {
        if (kind == null) return Icons.INBOX;
        switch (kind) {
            case "case_propose": return Icons.LIGHTBULB;
            case "pact_ratify": return Icons.FILE_LINES;
            case "declassify": return Icons.GLOBE;
            case "provision_seat": return Icons.USERS;
            case "deploy_approve": return Icons.ROCKET_SOLID;
            case "contest":
            case "budget_tripped":
            case "retries_exhausted":
            case "tainted_merge_approve": return Icons.TRIANGLE_EXCLAMATION_SOLID;
            default: return Icons.SHIELD_CHECK;
        }
    }

    private static String decisionKindLabel(String kind) {
        if (kind == null) return "";
        switch (kind) {
            case "case_propose": return Labels.t("inbox.s060", "케이스 제안");
            case "pact_ratify": return Labels.t("inbox.s043", "실행 헌장 비준");
            case "declassify": return Labels.t("inbox.s044", "공개 반출 심사");
            case "provision_seat": return Labels.t("inbox.s045", "전담 에이전트 배치");
            case "budget_tripped": return Labels.t("inbox.s046", "예산 한도 도달");
            case "retries_exhausted": return Labels.t("inbox.s047", "재시도 한도 도달");
            case "contest": return Labels.t("inbox.s048", "검증 판정 재정");
            case "contract_retire": return Labels.t("inbox.s049", "계약 축소 승인");
            case "untaint_approve": return Labels.t("inbox.s050", "외부 입력 정제 승인");
            case "tainted_merge_approve": return Labels.t("inbox.s051", "오염 주의 병합 심사");
            case "deploy_approve": return Labels.t("inbox.s052", "운영 배포 승인");
            case "milestone_waive": return Labels.t("inbox.s053", "검증 일정 면제");
            case "delegate_failover": return Labels.t("inbox.s054", "에이전트 전환");
            default: return kind;
        }
    }

    private static String riskTierLabel(String tier) {
        if ("high".equals(tier)) return Labels.t("inbox.s055", "높음 - 근거 열람 필수");
        if ("medium".equals(tier)) return Labels.t("inbox.s056", "보통");
        if ("low".equals(tier)) return Labels.t("inbox.s057", "낮음");
        return tier == null ? "" : tier;
    }

    private static String humanizeEvidenceLine(String raw) {
        if (raw == null) return "";
        String t = raw.trim();
        if (t.startsWith("public_payload_sha256:") || t.startsWith("source_sha256:")) {
            return Labels.t("inbox.s058", "공개 요약본 및 원본의 위변조 방지 지문이 서버에 고정되었습니다.");
        }
        if (t.startsWith("pact_sha256:")) {
            return Labels.t("inbox.s059", "비준 요청된 실행 헌장 내용 전체가 서버에 변경 불가 상태로 고정되었습니다.");
        }
        return t;
    }

    private static boolean isApprovalChoice(JSONObject row, String optionId) {
        if (optionId == null || optionId.isEmpty() || "defer".equals(optionId) || "abort_case".equals(optionId)) {
            return false;
        }
        List<JSONValue> allow = values(row, "approve_options");
        if (!allow.isEmpty()) {
            for (JSONValue v : allow) {
                if (v.isString() != null && optionId.equals(v.isString().stringValue())) return true;
            }
            return false;
        }
        return !optionId.startsWith("reject_");
    }
}
