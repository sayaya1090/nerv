package dev.sayaya.nerv.agents;

import com.google.gwt.json.client.JSONArray;
import com.google.gwt.json.client.JSONObject;
import com.google.gwt.json.client.JSONValue;
import dev.sayaya.nerv.bridge.Host;
import dev.sayaya.nerv.bridge.RoutineStatus;
import dev.sayaya.nerv.components.Icons;
import dev.sayaya.nerv.components.Labels;
import elemental2.dom.DomGlobal;
import elemental2.dom.HTMLElement;

import java.util.ArrayList;
import java.util.List;

import static dev.sayaya.nerv.components.View.*;

/**
 * Companion autonomous routines scheduler and editor panel extracted from {@link Agents}.
 */
final class AgentsSchedulerPanel {
    private final Agents host;

    AgentsSchedulerPanel(Agents host) {
        this.host = host;
    }

    HTMLElement render(JSONObject payload, JSONObject sched) {
        if (sched == null) return null;
        List<JSONValue> routines = values(sched, "routines");
        boolean canManage = Host.canManage()
                || bool(payload, "can_manage_workspace_agents")
                || (bool(payload, "node_admin") && "secure".equalsIgnoreCase(str(payload, "zone")));
        if (routines.isEmpty() && !canManage) return null;

        HTMLElement section = panel("scheduler", () -> {
            HTMLElement sec = add(root(), "section", "");
            sec.id = "scheduler-panel";
            sec.className = "flow-panel scheduler-panel";

            // Companion Autonomous Routines section (canonical editing hub; system background scheduler lives in /settings).
            HTMLElement rtSec = add(sec, "div", "");
            rtSec.id = "scheduler-routines-section";
            rtSec.className = "scheduler-routines-section";
            HTMLElement rtHead = add(rtSec, "div", "");
            rtHead.className = "panel-head scheduler-routines-head";
            HTMLElement rtTitles = add(rtHead, "div", "");
            add(rtTitles, "p", "AUTONOMOUS ROUTINES").className = "eyebrow";
            add(rtTitles, "h3", Labels.t("agents.routinesTitle", "컴패니언 자율 루틴"));
            add(rtTitles, "span", Labels.t("agents.routinesHint", "정형 이슈·PR 동기화는 커넥터가 담당하며, 자율 루틴은 비정형 탐색 및 /hub 산출물 자동 발행에 사용합니다.")).className = "panel-sub";

            if (canManage) {
                HTMLElement addBtn = actionWithIcon(rtHead,
                        host.routineEditorOpen ? Labels.t("agents.routineCloseForm", "편집 닫기") : Labels.t("agents.routineAdd", "새 자율 루틴"),
                        () -> {
                            host.routineEditorOpen = !host.routineEditorOpen;
                            if (!host.routineEditorOpen) {
                                host.editingRoutineId = "";
                                host.prefillRoutineSeatId = "";
                            }
                            host.rerender();
                        },
                        !host.routineEditorOpen, Icons.PLUS, false);
                addBtn.id = "scheduler-add-routine-btn";
            }

            HTMLElement editorHost = add(rtSec, "div", "");
            editorHost.id = "scheduler-routine-editor-host";

            HTMLElement rtGrid = add(rtSec, "div", "");
            rtGrid.id = "scheduler-routines-grid";
            rtGrid.className = "scheduler-grid";
            if (routines.isEmpty()) {
                HTMLElement emptyNote = add(rtSec, "p", Labels.t("agents.routinesEmpty", "등록된 컴패니언 자율 루틴이 없습니다."));
                emptyNote.className = "panel-sub";
            }
        }, canManage, host.routineEditorOpen, routines.isEmpty());

        if (section == null) return null;
        HTMLElement editorHost = (HTMLElement) section.querySelector("#scheduler-routine-editor-host");
        HTMLElement rtGrid = (HTMLElement) section.querySelector("#scheduler-routines-grid");

        if (editorHost != null && canManage && host.routineEditorOpen) {
            JSONObject editingObj = null;
            if (!host.editingRoutineId.isEmpty()) {
                for (JSONValue rv : routines) {
                    JSONObject ro = rv.isObject();
                    if (ro != null && host.editingRoutineId.equals(str(ro, "id"))) {
                        editingObj = ro;
                        break;
                    }
                }
            }
            JSONArray seatIdsSig = new JSONArray();
            for (JSONValue sv : values(payload, "seats")) {
                if (sv.isObject() != null) {
                    seatIdsSig.set(seatIdsSig.size(), fields(sv.isObject(), "seat_id", "display_name", "zone"));
                }
            }
            final JSONObject finalEditingObj = editingObj;
            panelAt(editorHost, "scheduler/routine-editor",
                    () -> renderRoutineEditorForm(root(), payload, finalEditingObj),
                    host.editingRoutineId, host.prefillRoutineSeatId, finalEditingObj, seatIdsSig);
            if (host.pendingRoutineScroll) {
                host.pendingRoutineScroll = false;
                DomGlobal.requestAnimationFrame(ts -> {
                    HTMLElement form = (HTMLElement) editorHost.querySelector("#routine-editor-form");
                    if (form != null) form.scrollIntoView();
                });
            }
        }

        if (rtGrid != null && !routines.isEmpty()) {
            for (JSONValue rv : routines) {
                JSONObject rt = rv.isObject();
                if (rt == null) continue;
                String id = str(rt, "id");
                String name = seatDisplayName(payload, str(rt, "seat_id"));
                panelAt(rtGrid, "scheduler/routine/" + id,
                        () -> renderRoutineCard(root(), rt, canManage, name),
                        rt, canManage, name);
            }
        }
        return section;
    }

    private void renderRoutineCard(HTMLElement parent, JSONObject rt, boolean canManage, String name) {
        String id = str(rt, "id");
        String title = str(rt, "title");
        String seatId = str(rt, "seat_id");
        String rtZone = str(rt, "zone");
        String status = str(rt, "last_status");
        boolean rtEnabled = bool(rt, "enabled");
        RoutineStatus rtStatus = RoutineStatus.fromWire(status);
        String tone = rtStatus == RoutineStatus.OK ? "done"
                : (rtStatus.isWarn() ? "warn"
                : (rtStatus == RoutineStatus.RUNNING ? "active" : "neutral"));
        HTMLElement card = subCardIn(parent, name + (rtZone.isEmpty() ? "" : " · " + rtZone),
                title.isEmpty() ? id : title, status.isEmpty() ? (rtEnabled ? RoutineStatus.IDLE.wire() : RoutineStatus.DISABLED.wire()) : status, tone);
        card.setAttribute("data-routine-id", id);
        field(card, Labels.t("agents.s018", "실행 주기"), str(rt, "schedule"));
        if (!str(rt, "artifact_uri").isEmpty()) {
            String uri = str(rt, "artifact_uri");
            String ver = str(rt, "last_artifact_version");
            field(card, Labels.t("agents.routineArtifact", "발행 산출물"),
                    (!ver.isEmpty() && !"0".equals(ver)) ? uri + "@v" + ver : uri);
        }
        if (!str(rt, "next_run_at").isEmpty()) {
            field(card, Labels.t("agents.routineNextRun", "다음 예정"), str(rt, "next_run_at"));
        }
        if (!str(rt, "last_run_at").isEmpty()) {
            field(card, Labels.t("agents.s021", "최근 실행"), str(rt, "last_run_at"));
        }
        if (!str(rt, "last_summary").isEmpty()) {
            field(card, Labels.t("agents.s022", "최근 결과"), str(rt, "last_summary"));
        }
        if (canManage) {
            HTMLElement foot = add(card, "footer", "");
            actionWithIcon(foot, Labels.t("agents.s023", "즉시 실행"),
                    () -> Host.runSchedulerRoutine(id, r -> {}), false, Icons.BOLT, false);
            actionWithIcon(foot, rtEnabled ? Labels.t("agents.routinePause", "일시정지") : Labels.t("agents.routineEnable", "활성화"),
                    () -> Host.toggleSchedulerRoutine(id, !rtEnabled, r -> {}), false, rtEnabled ? Icons.BAN : Icons.CHECK, false);
            actionWithIcon(foot, Labels.t("agents.routineEdit", "편집"), () -> {
                host.routineEditorOpen = true;
                host.editingRoutineId = id;
                host.prefillRoutineSeatId = seatId;
                host.rerender();
            }, false, Icons.COMPASS_DRAFTING, false);
            actionWithIcon(foot, Labels.t("agents.routineDelete", "삭제"),
                    () -> Host.deleteSchedulerRoutine(id, r -> {}), false, Icons.TRASH_CAN, false);
        }
    }

    private void renderRoutineEditorForm(HTMLElement parent, JSONObject payload, JSONObject existing) {
        boolean isUpdate = existing != null;
        HTMLElement form = add(parent, "div", "");
        form.id = "routine-editor-form";
        form.className = "routine-editor-form";
        add(form, "h5", isUpdate
                ? Labels.t("agents.routineEditHeading", "자율 루틴 편집")
                : Labels.t("agents.routineNewHeading", "새 컴패니언 자율 루틴 등록"));

        HTMLElement row1 = add(form, "div", "");
        row1.className = "routine-form-grid";

        HTMLElement seatSelect = add(row1, "md-outlined-select", "");
        seatSelect.id = "routine-seat";
        seatSelect.setAttribute("label", Labels.t("agents.routineSeat", "대상 컴패니언"));
        String selectedSeat = isUpdate ? str(existing, "seat_id") : host.prefillRoutineSeatId;
        List<JSONValue> seats = values(payload, "seats");
        for (JSONValue sv : seats) {
            JSONObject sObj = sv.isObject();
            if (sObj == null) continue;
            String sid = str(sObj, "seat_id");
            String sz = str(sObj, "zone");
            HTMLElement opt = add(seatSelect, "md-select-option", "");
            opt.setAttribute("value", sid);
            if (selectedSeat.isEmpty()) selectedSeat = sid;
            if (sid.equals(selectedSeat)) opt.setAttribute("selected", "");
            HTMLElement lbl = add(opt, "div", seatDisplayName(sObj) + (sz.isEmpty() ? "" : " (" + sz + ")"));
            lbl.setAttribute("slot", "headline");
        }
        if (!selectedSeat.isEmpty()) setFieldValue(seatSelect, selectedSeat);

        HTMLElement titleField = add(row1, "md-outlined-text-field", "");
        titleField.id = "routine-title";
        titleField.setAttribute("label", Labels.t("agents.routineTitleField", "루틴 이름"));
        titleField.setAttribute("placeholder", "Weekly AI Agent Digest");
        if (isUpdate) setFieldValue(titleField, str(existing, "title"));

        HTMLElement schedField = add(row1, "md-outlined-text-field", "");
        schedField.id = "routine-schedule";
        schedField.setAttribute("label", Labels.t("agents.routineScheduleField", "실행 주기 (Cron 또는 24h / 7d)"));
        schedField.setAttribute("placeholder", Labels.t("agents.routineSchedulePlaceholder", "0 9 * * 1,4 또는 24h"));
        setFieldValue(schedField, isUpdate ? str(existing, "schedule") : "24h");

        HTMLElement uriField = add(row1, "md-outlined-text-field", "");
        uriField.id = "routine-artifact-uri";
        uriField.setAttribute("label", Labels.t("agents.routineArtifactField", "/hub 산출물 URI"));
        uriField.setAttribute("placeholder", "research/weekly-ai-digest");
        if (isUpdate) setFieldValue(uriField, str(existing, "artifact_uri"));

        HTMLElement costField = add(row1, "md-outlined-text-field", "");
        costField.id = "routine-max-cost";
        costField.setAttribute("type", "number");
        costField.setAttribute("label", Labels.t("agents.routineMaxCost", "1회 최대 비용 (USD)"));
        setFieldValue(costField, isUpdate && !str(existing, "max_cost_usd").isEmpty() ? str(existing, "max_cost_usd") : "2");

        HTMLElement turnsField = add(row1, "md-outlined-text-field", "");
        turnsField.id = "routine-max-turns";
        turnsField.setAttribute("type", "number");
        turnsField.setAttribute("label", Labels.t("agents.routineMaxTurns", "1회 최대 턴 수"));
        setFieldValue(turnsField, isUpdate && !str(existing, "max_turns").isEmpty() ? str(existing, "max_turns") : "12");

        HTMLElement promptField = add(form, "md-outlined-text-field", "");
        promptField.id = "routine-prompt";
        promptField.className = "routine-prompt-field";
        promptField.setAttribute("type", "textarea");
        promptField.setAttribute("rows", "3");
        promptField.setAttribute("label", Labels.t("agents.routinePromptField", "자율 탐색 지침"));
        promptField.setAttribute("placeholder", Labels.t("agents.routinePromptPlaceholder", "최신 외부 자료를 탐색하고 직전 버전 대비 변화점만 요약해 /hub 산출물로 발행하세요."));
        if (isUpdate) setFieldValue(promptField, str(existing, "prompt"));

        HTMLElement footer = add(form, "div", "");
        footer.className = "routine-form-footer";

        HTMLElement checks = add(footer, "div", "");
        checks.className = "routine-form-checks";
        HTMLElement enabledWrap = add(checks, "label", "");
        HTMLElement enabledCb = add(enabledWrap, "md-checkbox", "");
        enabledCb.id = "routine-enabled";
        boolean initEnabled = !isUpdate || bool(existing, "enabled");
        jsinterop.base.Js.asPropertyMap(enabledCb).set("checked", initEnabled);
        if (initEnabled) enabledCb.setAttribute("checked", "");
        add(enabledWrap, "span", Labels.t("agents.routineEnabledLabel", "주기 실행 활성"));

        HTMLElement notifyWrap = add(checks, "label", "");
        HTMLElement notifyCb = add(notifyWrap, "md-checkbox", "");
        notifyCb.id = "routine-notify";
        boolean initNotify = isUpdate && bool(existing, "notify_on_change");
        jsinterop.base.Js.asPropertyMap(notifyCb).set("checked", initNotify);
        if (initNotify) notifyCb.setAttribute("checked", "");
        add(notifyWrap, "span", Labels.t("agents.routineNotifyLabel", "새 산출물 발행 시 알림"));

        HTMLElement proposeWrap = add(checks, "label", "");
        HTMLElement proposeCb = add(proposeWrap, "md-checkbox", "");
        proposeCb.id = "routine-propose-on-error";
        boolean initPropose = !isUpdate || !existing.containsKey("propose_case_on_error") || bool(existing, "propose_case_on_error");
        jsinterop.base.Js.asPropertyMap(proposeCb).set("checked", initPropose);
        if (initPropose) proposeCb.setAttribute("checked", "");
        add(proposeWrap, "span", Labels.t("agents.routineProposeOnErrorLabel", "오류 시 수신함에 케이스 제안 자동 생성"));

        HTMLElement actions = add(footer, "div", "");
        actions.className = "routine-form-actions";
        final String existingId = isUpdate ? str(existing, "id") : "";
        final String wsId = str(payload, "workspace_id");
        HTMLElement cancelBtn = actionWithIcon(actions, Labels.t("agents.routineCancel", "취소"), () -> {
            host.routineEditorOpen = false;
            host.editingRoutineId = "";
            host.prefillRoutineSeatId = "";
            host.rerender();
        }, false, Icons.BAN, false);
        cancelBtn.id = "routine-cancel-btn";
        HTMLElement saveBtn = actionWithIcon(actions, Labels.t("agents.routineSave", "루틴 저장"), () -> {
            JSONObject body = new JSONObject();
            if (isUpdate) body.put("id", new com.google.gwt.json.client.JSONString(existingId));
            body.put("seat_id", new com.google.gwt.json.client.JSONString(fieldValue(seatSelect).trim()));
            if (!wsId.isEmpty()) body.put("workspace_id", new com.google.gwt.json.client.JSONString(wsId));
            body.put("title", new com.google.gwt.json.client.JSONString(fieldValue(titleField).trim()));
            body.put("schedule", new com.google.gwt.json.client.JSONString(fieldValue(schedField).trim()));
            body.put("artifact_uri", new com.google.gwt.json.client.JSONString(fieldValue(uriField).trim()));
            body.put("prompt", new com.google.gwt.json.client.JSONString(fieldValue(promptField).trim()));
            boolean en = Boolean.TRUE.equals(jsinterop.base.Js.asPropertyMap(enabledCb).get("checked"));
            boolean nf = Boolean.TRUE.equals(jsinterop.base.Js.asPropertyMap(notifyCb).get("checked"));
            boolean pe = Boolean.TRUE.equals(jsinterop.base.Js.asPropertyMap(proposeCb).get("checked"));
            body.put("enabled", com.google.gwt.json.client.JSONBoolean.getInstance(en));
            body.put("notify_on_change", com.google.gwt.json.client.JSONBoolean.getInstance(nf));
            body.put("propose_case_on_error", com.google.gwt.json.client.JSONBoolean.getInstance(pe));
            try {
                double mc = Double.parseDouble(fieldValue(costField).trim());
                if (mc > 0) body.put("max_cost_usd", new com.google.gwt.json.client.JSONNumber(mc));
            } catch (Exception ignored) {}
            try {
                int mt = Integer.parseInt(fieldValue(turnsField).trim());
                if (mt > 0) body.put("max_turns", new com.google.gwt.json.client.JSONNumber(mt));
            } catch (Exception ignored) {}
            Host.saveSchedulerRoutine(body.toString(), isUpdate, existingId, resJson -> {
                JSONObject res = parse(resJson);
                if (str(res, "error").isEmpty()) {
                    host.routineEditorOpen = false;
                    host.editingRoutineId = "";
                    host.prefillRoutineSeatId = "";
                }
            });
        }, true, Icons.CHECK, false);
        saveBtn.id = "routine-save-btn";
    }
}
