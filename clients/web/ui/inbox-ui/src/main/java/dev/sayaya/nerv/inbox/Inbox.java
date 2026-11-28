package dev.sayaya.nerv.inbox;

import com.google.gwt.core.client.EntryPoint;
import com.google.gwt.json.client.JSONObject;
import com.google.gwt.json.client.JSONValue;
import dev.sayaya.nerv.bridge.Host;
import elemental2.dom.DomGlobal;
import elemental2.dom.Element;
import elemental2.dom.HTMLDetailsElement;
import elemental2.dom.HTMLElement;
import elemental2.dom.HTMLInputElement;
import elemental2.dom.HTMLOptionElement;
import elemental2.dom.HTMLSelectElement;
import elemental2.dom.KeyboardEvent;
import jsinterop.base.Js;

import java.util.ArrayList;
import java.util.HashMap;
import java.util.HashSet;
import java.util.List;
import java.util.Map;
import java.util.Set;

import static dev.sayaya.nerv.components.View.*;

public class Inbox implements EntryPoint {
    private final Set<String> expandedEvidenceGates = new HashSet<>();
    private final Set<String> expandedInquiries = new HashSet<>();
    private final Map<String, String> draftQuestions = new HashMap<>();
    private final Map<String, String> draftSeats = new HashMap<>();

    public void onModuleLoad() { Host.register("inbox", this::render); }

    private void render(String source, String detail) {
        JSONObject payload = parse(source);
        JSONObject inquiriesMap = obj(payload, "inquiries");
        JSONObject assigneesMap = obj(payload, "assignees");

        for (JSONValue value : values(payload, "items")) {
            JSONObject row = value.isObject();
            String id = str(row, "decision_id"), caseId = str(row, "case_id");
            String cardKey = caseId + "/" + id;
            String riskTier = str(row, "risk_tier");
            boolean highRisk = "high".equals(riskTier);

            HTMLElement c = card(caseId + " / " + id, str(row, "headline"), str(row, "kind"));
            field(c, "위험 등급", riskTier);
            JSONObject review = obj(row, "declassify");
            boolean declass = "declassify".equals(str(row, "kind"));
            boolean reviewable = review != null && !str(review, "source_sha256").isEmpty() && !str(review, "public_payload_sha256").isEmpty();
            if (reviewable) {
                field(c, "원본", str(review, "source_uri"));
                field(c, "원본 SHA-256", str(review, "source_sha256"));
                field(c, "공개본 SHA-256", str(review, "public_payload_sha256"));
                field(c, "게시 위치", str(review, "target_public_uri"));
                add(c, "pre", str(review, "public_payload"));
            } else if (declass) {
                add(c, "p", "검토할 공개본이 없습니다. 원본을 확인하고 반출을 다시 요청하세요.");
            }
            field(c, "영향", str(row, "blocking_impact"));
            field(c, "대상", str(row, "ref_id"));
            field(c, "검토 해시", str(row, "target_sha256"));

            // Track whether required evidence was actually inspected by the manager:
            // - Low/medium cards: true immediately.
            // - Declassify high-risk cards: true when full public_payload + SHA-256 digests are rendered inline (`reviewable`).
            // - Other high-risk cards: requires opening the collapsible evidence block before approval buttons unlock.
            boolean[] evidenceViewed = new boolean[]{!highRisk || (declass && reviewable) || expandedEvidenceGates.contains(cardKey)};
            List<HTMLElement> gatedApprovalButtons = new ArrayList<>();

            List<JSONValue> evItems = values(row, "tried_and_evidence");
            if (highRisk && !declass && !evItems.isEmpty()) {
                HTMLDetailsElement evGate = (HTMLDetailsElement) DomGlobal.document.createElement("details");
                evGate.className = "doc-reader evidence-gate";
                if (expandedEvidenceGates.contains(cardKey)) evGate.open = true;
                add(evGate, "summary", "고위험 결정 — 승인 전 검증 근거 열람 필수 (" + evItems.size() + "건)");
                for (JSONValue item : evItems) {
                    add(evGate, "blockquote", item.isString().stringValue());
                }
                evGate.addEventListener("toggle", evt -> {
                    if (evGate.open) {
                        expandedEvidenceGates.add(cardKey);
                        evidenceViewed[0] = true;
                        for (HTMLElement b : gatedApprovalButtons) b.removeAttribute("disabled");
                    }
                });
                c.appendChild(evGate);
            } else {
                for (JSONValue item : evItems) {
                    add(c, "blockquote", item.isString().stringValue());
                }
            }

            renderInquiryBox(c, caseId, id, cardKey, row, highRisk, inquiriesMap, assigneesMap);

            String snapshot = str(payload, "snapshot_token");
            for (JSONValue item : values(row, "options")) {
                JSONObject option = item.isObject();
                String key = str(option, "option_id"), label = str(option, "label");
                if (declass && !reviewable && (key.equals("approve_public") || key.equals("approve_declass"))) continue;
                boolean isReject = key.startsWith("reject_");
                HTMLElement choice = add(c, "section", "");
                field(choice, "예상 결과", str(option, "expected_outcome"));
                field(choice, "위험", str(option, "risk"));
                boolean primary = key.equals(str(row, "recommendation"));
                HTMLElement btn = add(choice, primary ? "md-filled-button" : "md-outlined-button", label);
                if (highRisk && !isReject && !evidenceViewed[0]) {
                    btn.setAttribute("disabled", "");
                    gatedApprovalButtons.add(btn);
                }
                btn.addEventListener("click", evt -> Host.resolve(caseId, id, key, label, snapshot, evidenceViewed[0]));
            }
            HTMLElement controls = add(c, "footer", "");
            for (JSONValue item : values(row, "system_actions")) {
                String key = item.isString().stringValue();
                String label = key.equals("defer") ? "결정 보류" : key.equals("abort_case") ? "케이스 중단" : key;
                action(controls, label, () -> Host.resolve(caseId, id, key, label, snapshot, evidenceViewed[0]), false);
            }
        }
        if (root().childElementCount == 0) {
            empty(detail.isEmpty() ? "대기 중인 결정이 없습니다." : "이 구역에서 해당 항목을 찾을 수 없습니다.");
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
            JSONObject assigneesMap
    ) {
        HTMLElement box = add(cardEl, "div", "");
        box.className = "inquiry-box";

        HTMLElement head = add(box, "div", "");
        head.className = "inquiry-head";
        add(head, "h3", "결정 전 담당자 질의 (참고용 · 승인 근거 아님)");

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
                add(collapse, "summary", "참고용 질의응답 펼치기 (" + history.size() + "건 · 미검증 응답은 승인 근거에서 제외)");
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
                String del = str(inq, "delegate");
                String errMsg = str(inq, "error");
                boolean isAgentConsult = "delegate_consult".equals(src);
                boolean isSecurityAlert = "security_alert".equals(src);

                HTMLElement turn = add(thread, "div", "");
                turn.className = "inquiry-turn";
                turn.setAttribute("data-source", src.isEmpty() ? "context_brief" : src);

                HTMLElement metaRow = add(turn, "div", "");
                metaRow.className = "inquiry-meta";
                HTMLElement qEl = add(metaRow, "div", "질문 (" + seat + " 앞): " + str(inq, "question"));
                qEl.className = "inquiry-q";

                String badgeText = isSecurityAlert ? "보안 경보 · 응답 폐기"
                        : (isAgentConsult ? "에이전트 답변 · 검증 안 됨" : "코디네이터 요약 · 대의원 미호출");
                String badgeTone = isSecurityAlert ? "error" : (isAgentConsult ? "warn" : "neutral");
                HTMLElement srcBadge = add(metaRow, "small", badgeText);
                srcBadge.setAttribute("data-tone", badgeTone);

                if (!errMsg.isEmpty()) {
                    HTMLElement errEl = add(turn, "div", "대의원 호출 오류 기록: " + errMsg);
                    errEl.className = "inquiry-err";
                }

                String speaker = isAgentConsult
                        ? (seat + (del.isEmpty() ? "" : " · " + del) + " (미검증 의견)")
                        : "코디네이터 (원장 사실 요약)";
                HTMLElement aEl = add(turn, "div", speaker + ": " + str(inq, "answer"));
                aEl.className = "inquiry-a";

                if (isAgentConsult) {
                    HTMLElement warnEl = add(turn, "p", "주의: 검증되지 않은 에이전트 자유 산문입니다. 승인 여부는 상단 해시와 러너 영수증만으로 결정하세요.");
                    warnEl.className = "inquiry-caution";
                }
            }
        }

        HTMLSelectElement seatSelect = (HTMLSelectElement) DomGlobal.document.createElement("select");
        seatSelect.className = "inquiry-seat";
        seatSelect.setAttribute("aria-label", "질문할 담당 좌석");
        for (String seatId : seats) {
            HTMLOptionElement opt = (HTMLOptionElement) DomGlobal.document.createElement("option");
            opt.value = seatId;
            opt.textContent = "담당: " + seatId;
            seatSelect.appendChild(opt);
        }
        String savedSeat = draftSeats.get(cardKey);
        if (savedSeat != null && seats.contains(savedSeat)) {
            seatSelect.value = savedSeat;
        }
        seatSelect.addEventListener("change", evt -> draftSeats.put(cardKey, seatSelect.value));

        HTMLInputElement input = (HTMLInputElement) DomGlobal.document.createElement("input");
        input.type = "text";
        input.className = "inquiry-input";
        input.placeholder = "담당자에게 근거·영향·롤백·대안을 질문하세요…";
        input.setAttribute("aria-label", "담당자에게 보낼 질문");
        String savedDraft = draftQuestions.get(cardKey);
        if (savedDraft != null) {
            input.value = savedDraft;
        }
        input.addEventListener("input", evt -> draftQuestions.put(cardKey, input.value));

        HTMLElement presets = add(box, "div", "");
        presets.className = "inquiry-presets";
        String[] quickQuestions = new String[]{
                "실패 시 롤백과 복구 절차는?",
                "다른 선택지와 핵심 차이는?",
                "놓친 부작용이나 선행 조건은?"
        };
        for (String preset : quickQuestions) {
            HTMLElement btn = add(presets, "button", preset);
            btn.setAttribute("type", "button");
            btn.className = "preset-chip";
            btn.addEventListener("click", evt -> {
                input.value = preset;
                draftQuestions.put(cardKey, preset);
                input.focus();
            });
        }

        HTMLElement formRow = add(box, "div", "");
        formRow.className = "inquiry-form";
        formRow.appendChild(seatSelect);
        formRow.appendChild(input);

        Runnable send = () -> {
            String q = input.value == null ? "" : input.value.trim();
            if (q.isEmpty()) {
                input.focus();
                return;
            }
            draftQuestions.remove(cardKey);
            Host.ask(caseId, decisionId, seatSelect.value, q);
        };
        input.addEventListener("keydown", evt -> {
            KeyboardEvent ke = Js.uncheckedCast(evt);
            if ("Enter".equals(ke.key)) {
                evt.preventDefault();
                send.run();
            }
        });
        HTMLElement sendBtn = add(formRow, "md-outlined-button", "질문하기");
        sendBtn.className = "inquiry-send";
        sendBtn.addEventListener("click", evt -> send.run());
    }
}
