package dev.sayaya.nerv.seats;

import com.google.gwt.http.client.URL;
import com.google.gwt.json.client.JSONObject;
import com.google.gwt.json.client.JSONValue;
import dev.sayaya.nerv.bridge.Host;
import dev.sayaya.nerv.components.Icons;
import dev.sayaya.nerv.components.Labels;
import elemental2.dom.HTMLElement;

import java.util.ArrayList;
import java.util.List;

import static dev.sayaya.nerv.components.View.*;

/**
 * Renders the companion-scoped autonomous routines panel on `/companions/<id>`
 * backed by the unified scheduler data source, with deep-links to `/agents`.
 */
final class SeatRoutinesPanel {
    private SeatRoutinesPanel() {}

    static void render(JSONObject payload, String seatId, boolean canManage) {
        List<JSONObject> assigned = new ArrayList<>();
        for (JSONValue rv : values(payload, "routines")) {
            JSONObject ro = rv.isObject();
            if (ro != null && seatId.equals(str(ro, "seat_id"))) {
                assigned.add(ro);
            }
        }
        HTMLElement section = add(root(), "section", "");
        section.id = "seat-routines-panel";
        section.className = "flow-panel seat-routines-panel";
        HTMLElement head = add(section, "header", "");
        head.className = "panel-head";
        HTMLElement titles = add(head, "div", "");
        add(titles, "p", "ASSIGNED ROUTINES").className = "eyebrow";
        add(titles, "h3", Labels.t("seats.routinesTitle", "배정된 자율 루틴"));
        add(titles, "span", Labels.t("seats.routinesSubtitle", "주기 설정과 상세 편집은 통합 스케줄러(/agents)에서 단일 관리됩니다.")).className = "panel-sub";

        HTMLElement headActions = add(head, "div", "");
        headActions.className = "seat-routines-actions";
        String encodedSeat = URL.encodeQueryString(seatId);
        if (canManage) {
            HTMLElement addLink = actionWithIcon(headActions, Labels.t("seats.routineAddLink", "루틴 추가"),
                    () -> Host.go("/agents?seat=" + encodedSeat + "&new_routine=1"), true, Icons.PLUS, false);
            addLink.id = "seat-add-routine-link";
        }
        HTMLElement schedLink = actionWithIcon(headActions, Labels.t("seats.openScheduler", "통합 스케줄러"),
                () -> Host.go("/agents?seat=" + encodedSeat), false, Icons.CLOCK, false);
        schedLink.id = "seat-open-scheduler-link";

        if (assigned.isEmpty()) {
            HTMLElement emptyMsg = add(section, "p", Labels.t("seats.routinesEmpty", "이 컴패니언에 배정된 주기적 자율 루틴이 없습니다."));
            emptyMsg.className = "panel-sub";
            return;
        }
        HTMLElement grid = add(section, "div", "");
        grid.className = "scheduler-grid";
        for (JSONObject rt : assigned) {
            String rtId = str(rt, "id");
            String title = str(rt, "title");
            String status = str(rt, "last_status");
            boolean rtEnabled = bool(rt, "enabled");
            String tone = "ok".equals(status) ? "done"
                    : ("paused".equals(status) || "backoff".equals(status) ? "warn"
                    : ("running".equals(status) ? "active" : "neutral"));
            HTMLElement card = subCardIn(grid, str(rt, "schedule"), title.isEmpty() ? rtId : title,
                    status.isEmpty() ? (rtEnabled ? "idle" : "disabled") : status, tone);
            card.setAttribute("data-seat-routine-id", rtId);
            if (!str(rt, "artifact_uri").isEmpty()) {
                String uri = str(rt, "artifact_uri");
                String ver = str(rt, "last_artifact_version");
                field(card, Labels.t("seats.routineArtifact", "발행 산출물"),
                        (!ver.isEmpty() && !"0".equals(ver)) ? uri + "@v" + ver : uri);
            }
            if (!str(rt, "next_run_at").isEmpty()) {
                field(card, Labels.t("seats.routineNextRun", "다음 예정"), str(rt, "next_run_at"));
            }
            if (!str(rt, "last_run_at").isEmpty()) {
                field(card, Labels.t("seats.routineLastRun", "최근 실행"), str(rt, "last_run_at"));
            }
            if (!str(rt, "last_summary").isEmpty()) {
                field(card, Labels.t("seats.routineLastSummary", "최근 결과"), str(rt, "last_summary"));
            }
            if (canManage) {
                HTMLElement foot = add(card, "footer", "");
                actionWithIcon(foot, Labels.t("seats.routineRunNow", "즉시 실행"),
                        () -> Host.runSchedulerRoutine(rtId, r -> {}), false, Icons.BOLT, false);
                actionWithIcon(foot, rtEnabled ? Labels.t("seats.routinePause", "일시정지") : Labels.t("seats.routineEnable", "활성화"),
                        () -> Host.toggleSchedulerRoutine(rtId, !rtEnabled, r -> {}), false, rtEnabled ? Icons.BAN : Icons.CHECK, false);
                actionWithIcon(foot, Labels.t("seats.routineEditInScheduler", "편집"),
                        () -> Host.go("/agents?seat=" + encodedSeat + "&edit_routine=" + URL.encodeQueryString(rtId)),
                        false, Icons.COMPASS_DRAFTING, false);
            }
        }
    }
}
