package dev.sayaya.nerv.seats;

import dev.sayaya.nerv.components.Labels;

import com.google.gwt.core.client.EntryPoint;
import com.google.gwt.json.client.JSONObject;
import com.google.gwt.json.client.JSONValue;
import dev.sayaya.nerv.bridge.Host;
import elemental2.dom.HTMLElement;
import java.util.List;
import static dev.sayaya.nerv.components.View.*;

public class Seats implements EntryPoint {
    public void onModuleLoad() { Host.register("seats", this::render); }

    private void render(String source, String detail) {
        JSONObject payload = parse(source);
        JSONObject dossiers = obj(payload, "dossiers");
        for (JSONValue value : values(payload, "seats")) {
            JSONObject row = value.isObject();
            String seatId = str(row, "seat_id"), seatZone = str(row, "zone");
            HTMLElement c = card(str(row, "archetype_id"), seatId, seatZone);
            field(c, Labels.t("seats.s001", "실행 런타임"), str(row, "delegate"));
            field(c, Labels.t("seats.s002", "모델"), str(row, "model"));
            field(c, Labels.t("seats.s003", "엔드포인트"), str(row, "endpoint_profile"));
            field(c, Labels.t("seats.s004", "저장소"), str(row, "repo_id"));
            for (JSONValue item : values(row, "allowed_namespaces")) {
                field(c, Labels.t("seats.s005", "허용 범위"), item.isString().stringValue());
            }

            JSONObject dos = obj(dossiers, seatId);
            if (dos != null) {
                HTMLElement panel = add(c, "div", "");
                panel.className = "dossier-panel";
                add(panel, "h3", Labels.t("seats.s006", "직무 숙성 기억"));
                JSONObject budgets = obj(dos, "budgets");
                double activeTok = num(dos, "active_tokens");
                double maxTok = budgets != null ? num(budgets, "max_active_tokens") : 4096;
                field(panel, Labels.t("seats.s007", "토큰 예산"), Math.round(activeTok) + " / " + Math.round(maxTok > 0 ? maxTok : 4096) + Labels.t("seats.s008", " 토큰"));
                progress(panel, activeTok, maxTok > 0 ? maxTok : 4096);
                JSONObject mat = obj(dos, "maturity");
                if (mat != null) {
                    field(panel, Labels.t("seats.s009", "완료 케이스"), str(mat, "completed_cases") + Labels.t("seats.s010", "건 (드림 rev ") + str(dos, "dream_revision") + ")");
                }
                List<JSONValue> episodes = values(dos, "episodic_buffer");
                if (!episodes.isEmpty()) {
                    field(panel, Labels.t("seats.s011", "단기 에피소드"), episodes.size() + Labels.t("seats.s012", "건 대기"));
                }
                for (JSONValue cv : values(dos, "standing_corrections")) {
                    JSONObject cor = cv.isObject();
                    String entryId = str(cor, "id"), rule = str(cor, "rule");
                    HTMLElement item = add(panel, "div", "");
                    item.className = "dossier-item";
                    add(item, "p", ("true".equals(str(cor, "pinned")) ? Labels.t("seats.s013", "[고정 교정] ") : Labels.t("seats.s014", "[교정] ")) + rule);
                    textAction(item, Labels.t("seats.s015", "원칙 삭제"), () -> Host.prune(seatId, seatZone, entryId, rule));
                }
                for (JSONValue pv : values(dos, "semantic_principles")) {
                    JSONObject prin = pv.isObject();
                    String entryId = str(prin, "id"), claim = str(prin, "claim");
                    HTMLElement item = add(panel, "div", "");
                    item.className = "dossier-item";
                    add(item, "p", "[" + str(prin, "applies_when") + "] " + claim);
                    textAction(item, Labels.t("seats.s015", "원칙 삭제"), () -> Host.prune(seatId, seatZone, entryId, claim));
                }
            }
        }
        if (root().childElementCount == 0) {
            empty(detail.isEmpty() ? Labels.t("seats.s016", "배치된 전담 에이전트가 없습니다.") : Labels.t("seats.s017", "이 구역에서 해당 항목을 찾을 수 없습니다."));
        }
    }
}
