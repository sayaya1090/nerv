package dev.sayaya.nerv.agents;

import com.google.gwt.json.client.JSONObject;
import com.google.gwt.json.client.JSONValue;
import dev.sayaya.nerv.bridge.Host;
import dev.sayaya.nerv.bridge.RoutineStatus;
import dev.sayaya.nerv.components.Icons;
import dev.sayaya.nerv.components.Labels;
import elemental2.dom.HTMLElement;

import java.util.List;

import static dev.sayaya.nerv.components.View.*;

/**
 * Compact autonomous routines summary bar on /agents linking to the canonical
 * routine management screen at /work/routines.
 */
final class AgentsSchedulerPanel {
    private final Agents host;

    AgentsSchedulerPanel(Agents host) {
        this.host = host;
    }

    HTMLElement render(JSONObject payload, JSONObject sched) {
        if (sched == null) return null;
        List<JSONValue> routines = values(sched, "routines");
        boolean canManage = Agents.currentGateway.canManage()
                || bool(payload, "can_manage_workspace_agents")
                || (bool(payload, "node_admin") && "secure".equalsIgnoreCase(str(payload, "zone")));
        if (routines.isEmpty() && !canManage) return null;

        int total = 0;
        int activeCount = 0;
        int pausedCount = 0;
        int warnCount = 0;
        for (JSONValue rv : routines) {
            JSONObject rt = rv.isObject();
            if (rt == null) continue;
            total++;
            boolean enabled = bool(rt, "enabled");
            RoutineStatus rtStatus = RoutineStatus.fromWire(str(rt, "last_status"));
            if (!enabled) {
                pausedCount++;
            } else if (rtStatus.isWarn()) {
                warnCount++;
            } else {
                activeCount++;
            }
        }

        final int fTotal = total;
        final int fActive = activeCount;
        final int fPaused = pausedCount;
        final int fWarn = warnCount;

        return panel("scheduler", () -> {
            HTMLElement sec = add(root(), "section", "");
            sec.id = "scheduler-panel";
            sec.className = "flow-panel scheduler-panel scheduler-summary-panel";

            HTMLElement rtSec = add(sec, "div", "");
            rtSec.id = "scheduler-routines-section";
            rtSec.className = "scheduler-routines-section scheduler-summary-bar";

            HTMLElement info = add(rtSec, "div", "");
            info.className = "scheduler-summary-info";
            add(info, "p", "AUTONOMOUS ROUTINES").className = "eyebrow";

            HTMLElement titleRow = add(info, "div", "");
            titleRow.className = "scheduler-summary-title-row";
            add(titleRow, "h3", Labels.t("agents.routinesTitle", "컴패니언 자율 루틴"));

            HTMLElement stats = add(titleRow, "div", "");
            stats.className = "scheduler-summary-stats";
            stats.setAttribute("role", "status");
            if (fTotal == 0) {
                HTMLElement emptyPill = add(stats, "span", Labels.t("agents.routinesEmpty", "등록된 컴패니언 자율 루틴이 없습니다."));
                emptyPill.className = "scheduler-summary-pill";
                emptyPill.setAttribute("data-tone", "neutral");
            } else {
                HTMLElement totalPill = add(stats, "span", Labels.t("agents.routinesSummaryTotal", "총 {0}개", String.valueOf(fTotal)));
                totalPill.className = "scheduler-summary-pill";
                totalPill.setAttribute("data-tone", "neutral");
                totalPill.setAttribute("data-routine-stat", "total");

                if (fActive > 0) {
                    HTMLElement activePill = add(stats, "span", Labels.t("agents.routinesSummaryActive", "활성 {0}", String.valueOf(fActive)));
                    activePill.className = "scheduler-summary-pill";
                    activePill.setAttribute("data-tone", "active");
                    activePill.setAttribute("data-routine-stat", "active");
                }
                if (fWarn > 0) {
                    HTMLElement warnPill = add(stats, "span", Labels.t("agents.routinesSummaryWarn", "주의 {0}", String.valueOf(fWarn)));
                    warnPill.className = "scheduler-summary-pill";
                    warnPill.setAttribute("data-tone", "warn");
                    warnPill.setAttribute("data-routine-stat", "warn");
                }
                if (fPaused > 0) {
                    HTMLElement pausedPill = add(stats, "span", Labels.t("agents.routinesSummaryPaused", "일시정지 {0}", String.valueOf(fPaused)));
                    pausedPill.className = "scheduler-summary-pill";
                    pausedPill.setAttribute("data-tone", "neutral");
                    pausedPill.setAttribute("data-routine-stat", "paused");
                }
            }

            add(info, "span", Labels.t("agents.routinesMovedHint", "자율 루틴 생성·편집·즉시 실행은 업무 › 루틴 화면에서 통합 관리합니다."))
                    .className = "panel-sub";

            HTMLElement actions = add(rtSec, "div", "");
            actions.className = "scheduler-summary-actions";
            HTMLElement manageBtn = actionWithIcon(actions,
                    Labels.t("agents.routinesManageLink", "업무 › 루틴에서 관리"),
                    () -> Agents.currentGateway.go("/work/routines"),
                    false, Icons.EXTERNAL_LINK, false);
            manageBtn.id = "scheduler-manage-routines-btn";
        }, fTotal, fActive, fPaused, fWarn, canManage);
    }
}
