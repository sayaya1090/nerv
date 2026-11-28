package dev.sayaya.nerv.agents;

import dev.sayaya.nerv.components.Icons;
import dev.sayaya.nerv.components.Labels;

import com.google.gwt.core.client.EntryPoint;
import com.google.gwt.json.client.JSONObject;
import com.google.gwt.json.client.JSONValue;
import dev.sayaya.nerv.bridge.Host;
import dev.sayaya.nerv.components.SquadMatrix;
import elemental2.dom.HTMLElement;

import java.util.List;

import static dev.sayaya.nerv.components.View.*;

public class Agents implements EntryPoint {
    public void onModuleLoad() { Host.register("agents", this::render); }

    private void render(String source, String detail) {
        JSONObject payload = parse(source);
        JSONObject matrix = obj(payload, "squad_matrix");
        SquadMatrix.render(root(), matrix);

        List<JSONValue> agents = values(payload, "agents");
        if (!agents.isEmpty()) {
            HTMLElement lanes = kanbanBoard(
                    root(),
                    "RUNTIME FLEET BOARD",
                    Labels.t("agents.s001", "런타임 상태별 가동 보드"),
                    Labels.t("agents.s002", "총 ") + agents.size() + Labels.t("agents.s003", "개 런타임"),
                    "agent-board"
            );
            HTMLElement laneHealthy = kanbanLaneWithIcon(lanes, stripLeadGlyph(Labels.t("agents.s004", "● 정상 가동")), "active", Icons.CIRCLE_CHECK_SOLID);
            HTMLElement laneIdle = kanbanLaneWithIcon(lanes, stripLeadGlyph(Labels.t("agents.s005", "· 유휴 대기")), "neutral", Icons.CLOCK);
            HTMLElement laneWarn = kanbanLaneWithIcon(lanes, stripLeadGlyph(Labels.t("agents.s006", "⚠ 속도 제한 · 지연")), "warn", Icons.TRIANGLE_EXCLAMATION_SOLID);
            HTMLElement laneDown = kanbanLaneWithIcon(lanes, stripLeadGlyph(Labels.t("agents.s007", "✕ 쿼터 소진 · 장애")), "error", Icons.BAN);

            for (JSONValue value : agents) {
                JSONObject row = value.isObject();
                if (row == null) continue;
                String st = str(row, "state");
                HTMLElement target;
                String tone;
                switch (st) {
                    case "healthy":
                        target = laneHealthy; tone = "active"; break;
                    case "rate_limited":
                    case "degraded":
                        target = laneWarn; tone = "warn"; break;
                    case "quota_exhausted":
                    case "auth_expired":
                    case "unreachable":
                        target = laneDown; tone = "error"; break;
                    default:
                        target = laneIdle; tone = "neutral"; break;
                }
                HTMLElement c = cardIn(target, str(row, "model_family"), str(row, "delegate"), st, tone);
                field(c, Labels.t("agents.s008", "모델"), str(row, "model"));
                field(c, Labels.t("agents.s009", "엔드포인트"), str(row, "endpoint"));
                field(c, Labels.t("agents.s010", "작업 중인 케이스"), str(row, "active_case_id"));
                field(c, Labels.t("agents.s011", "최근 오류"), str(row, "last_error"));
                field(c, Labels.t("agents.s012", "복구 안내"), str(row, "recovery_hint"));
            }
            finishKanban(lanes);
        } else {
            empty(detail.isEmpty() ? Labels.t("agents.s013", "보고된 런타임 상태가 없습니다.") : Labels.t("agents.s014", "이 구역에서 해당 항목을 찾을 수 없습니다."));
        }
    }

    private static String stripLeadGlyph(String s) {
        if (s == null || s.length() < 2) return s == null ? "" : s;
        char c0 = s.charAt(0);
        return (c0 == '●' || c0 == '·' || c0 == '⚠' || c0 == '✕') && s.charAt(1) == ' ' ? s.substring(2) : s;
    }
}
