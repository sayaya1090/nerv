package dev.sayaya.nerv.inbox;

import com.google.gwt.core.client.EntryPoint;
import com.google.gwt.json.client.JSONObject;
import com.google.gwt.json.client.JSONValue;
import dev.sayaya.nerv.bridge.Host;
import elemental2.dom.DomGlobal;
import elemental2.dom.HTMLElement;
import elemental2.dom.HTMLInputElement;
import elemental2.dom.HTMLOptionElement;
import elemental2.dom.HTMLSelectElement;
import elemental2.dom.KeyboardEvent;
import jsinterop.base.Js;

import java.util.ArrayList;
import java.util.List;

import static dev.sayaya.nerv.components.View.*;

public class Inbox implements EntryPoint {
    public void onModuleLoad() { Host.register("inbox", this::render); }

    private void render(String source, String detail) {
        JSONObject payload = parse(source);
        JSONObject inquiriesMap = obj(payload, "inquiries");
        JSONObject assigneesMap = obj(payload, "assignees");

        for (JSONValue value : values(payload, "items")) {
            JSONObject row = value.isObject();
            String id = str(row, "decision_id"), caseId = str(row, "case_id");
            HTMLElement c = card(caseId + " / " + id, str(row, "headline"), str(row, "kind"));
            field(c, "위험 등급", str(row, "risk_tier"));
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
            for (JSONValue item : values(row, "tried_and_evidence")) {
                add(c, "blockquote", item.isString().stringValue());
            }

            renderInquiryBox(c, caseId, id, row, inquiriesMap, assigneesMap);

            String snapshot = str(payload, "snapshot_token");
            for (JSONValue item : values(row, "options")) {
                JSONObject option = item.isObject();
                String key = str(option, "option_id"), label = str(option, "label");
                if (declass && !reviewable && (key.equals("approve_public") || key.equals("approve_declass"))) continue;
                HTMLElement choice = add(c, "section", "");
                field(choice, "예상 결과", str(option, "expected_outcome"));
                field(choice, "위험", str(option, "risk"));
                action(choice, label, () -> Host.resolve(caseId, id, key, label, snapshot), key.equals(str(row, "recommendation")));
            }
            HTMLElement controls = add(c, "footer", "");
            for (JSONValue item : values(row, "system_actions")) {
                String key = item.isString().stringValue();
                String label = key.equals("defer") ? "결정 보류" : key.equals("abort_case") ? "케이스 중단" : key;
                action(controls, label, () -> Host.resolve(caseId, id, key, label, snapshot), false);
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
            JSONObject decisionRow,
            JSONObject inquiriesMap,
            JSONObject assigneesMap
    ) {
        HTMLElement box = add(cardEl, "div", "");
        box.className = "inquiry-box";

        HTMLElement head = add(box, "div", "");
        head.className = "inquiry-head";
        add(head, "h3", "결정 전 담당자 질의");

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
            HTMLElement thread = add(box, "div", "");
            thread.className = "inquiry-thread";
            for (JSONValue iv : history) {
                JSONObject inq = iv.isObject();
                if (inq == null) continue;
                HTMLElement turn = add(thread, "div", "");
                turn.className = "inquiry-turn";
                String seat = str(inq, "target_seat");
                String del = str(inq, "delegate");
                HTMLElement qEl = add(turn, "div", "질문 (" + seat + " 앞): " + str(inq, "question"));
                qEl.className = "inquiry-q";
                String speaker = seat + (del.isEmpty() ? "" : " · " + del);
                HTMLElement aEl = add(turn, "div", speaker + ": " + str(inq, "answer"));
                aEl.className = "inquiry-a";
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

        HTMLInputElement input = (HTMLInputElement) DomGlobal.document.createElement("input");
        input.type = "text";
        input.className = "inquiry-input";
        input.placeholder = "담당자에게 근거·영향·롤백·대안을 질문하세요…";
        input.setAttribute("aria-label", "담당자에게 보낼 질문");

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
