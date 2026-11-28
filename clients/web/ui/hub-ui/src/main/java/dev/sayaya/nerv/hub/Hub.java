package dev.sayaya.nerv.hub;

import com.google.gwt.core.client.EntryPoint;
import com.google.gwt.json.client.JSONObject;
import com.google.gwt.json.client.JSONValue;
import dev.sayaya.nerv.bridge.Host;
import elemental2.dom.HTMLElement;
import java.util.List;
import static dev.sayaya.nerv.components.View.*;

public class Hub implements EntryPoint {
    public void onModuleLoad() { Host.register("hub", this::render); }

    private void render(String source, String detail) {
        JSONObject payload = parse(source);
        for (JSONValue value : values(payload, "artifacts")) {
            JSONObject row = value.isObject();
            HTMLElement c = card(str(row, "artifact_uri") + " @v" + str(row, "version"), str(row, "title"), str(row, "origin_zone"));
            field(c, "생성 좌석", str(row, "producer_seat"));
            field(c, "출처 케이스", str(row, "source_case_id"));
            field(c, "검증 상태", "true".equals(str(row, "tainted")) ? "정제 필요" : "오염 신호 없음");
            if ("true".equals(str(row, "stale"))) field(c, "갱신 상태", "재검토 필요");
            JSONObject receipt = obj(row, "gate_receipt");
            if (receipt != null && !str(receipt, "verifier_delegate").isEmpty()) {
                field(c, "교차 검증", str(receipt, "producer_delegate") + " → " + str(receipt, "verifier_delegate"));
            }
            field(c, "SHA-256", str(row, "sha256"));

            List<JSONValue> lineage = values(row, "derived_from");
            if (!lineage.isEmpty()) {
                HTMLElement chips = add(c, "div", "");
                chips.className = "chips";
                for (JSONValue item : lineage) {
                    if (item.isString() != null) {
                        HTMLElement chip = add(chips, "span", item.isString().stringValue());
                        chip.className = "chip";
                    }
                }
            }

            String content = str(row, "content");
            if (!content.isEmpty()) {
                HTMLElement reader = add(c, "details", "");
                reader.className = "doc-reader";
                add(reader, "summary", "산출물 본문 열람");
                add(reader, "pre", content);
            }
        }
        if (root().childElementCount == 0) {
            empty(detail.isEmpty() ? "게시된 산출물이 없습니다." : "이 구역에서 해당 항목을 찾을 수 없습니다.");
        }
    }
}
