package dev.sayaya.nerv.cases;

import com.google.gwt.core.client.EntryPoint;
import com.google.gwt.http.client.URL;
import com.google.gwt.json.client.JSONObject;
import com.google.gwt.json.client.JSONValue;
import dev.sayaya.nerv.bridge.Host;
import elemental2.dom.HTMLElement;
import static dev.sayaya.nerv.components.View.*;

public class Cases implements EntryPoint {
    public void onModuleLoad() { Host.register("cases", this::render); }

    private void render(String source, String detail) {
        JSONObject payload = parse(source);
        for (JSONValue value : values(payload, "cases")) {
            JSONObject row = value.isObject();
            String id = str(row, "case_id");
            if (!detail.isEmpty() && !detail.equals(id)) continue;
            String state = str(row, "state");
            HTMLElement c = card(id, str(row, "goal"), state);
            hillChart(c, state);
            field(c, "검증 관문", str(row, "gates_passed") + " / " + str(row, "gates_total"));
            JSONObject budget = obj(row, "appetite");
            field(c, "사용 시간", str(budget, "spent_minutes") + " / " + str(budget, "max_minutes") + "분");
            progress(c, num(budget, "spent_minutes"), num(budget, "max_minutes"));

            JSONObject fc = obj(row, "forecast");
            JSONObject eta = obj(fc, "eta");
            if (eta != null) {
                String p50 = str(eta, "p50_minutes"), p85 = str(eta, "p85_minutes");
                if (!p50.isEmpty() && !p85.isEmpty()) {
                    field(c, "예측 ETA", "P50 " + p50 + "분 ~ P85 " + p85 + "분");
                } else {
                    field(c, "예측 단계", str(eta, "stage"));
                }
            }

            if (detail.isEmpty()) {
                action(c, "상세 보기", () -> Host.go("/cases/" + URL.encodePathSegment(id)), false);
            } else {
                field(c, "증거 확보", "true".equals(str(row, "evidence_secured")) ? "확보" : "대기");
                for (JSONValue gt : values(row, "gate_tasks")) {
                    JSONObject task = gt.isObject();
                    String ver = str(task, "producer_delegate") + " → " + str(task, "verifier_delegate");
                    String status = "true".equals(str(task, "passed")) ? "통과" : "실패";
                    field(c, "태스크 " + str(task, "task_id"), status + " (" + ver + ")");
                }
                for (JSONValue item : values(row, "decisions")) {
                    field(c, "관련 결정", str(item.isObject(), "headline"));
                }
                action(c, "목록으로", () -> Host.go("/cases"), false);
            }
        }
        if (root().childElementCount == 0) {
            empty(detail.isEmpty() ? "등록된 케이스가 없습니다." : "이 구역에서 해당 항목을 찾을 수 없습니다.");
        }
    }
}
