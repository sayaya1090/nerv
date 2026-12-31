package dev.sayaya.nerv.cases;

import com.google.gwt.json.client.JSONBoolean;
import com.google.gwt.json.client.JSONObject;
import com.google.gwt.json.client.JSONString;
import com.google.gwt.json.client.JSONValue;
import dev.sayaya.nerv.bridge.Host;
import dev.sayaya.nerv.components.Labels;
import dev.sayaya.nerv.components.Icons;
import elemental2.dom.DomGlobal;
import elemental2.dom.HTMLElement;
import elemental2.dom.HTMLDetailsElement;
import elemental2.dom.KeyboardEvent;
import jsinterop.base.Js;

import java.util.ArrayList;
import java.util.List;

import static dev.sayaya.nerv.components.View.*;
import static dev.sayaya.nerv.cases.Cases.*;

/**
 * Renders the case detail resources tab components (linked issues and mid-flight
 * steering cockpit) for {@link CaseDetailPanel}.
 */
final class CaseDetailResourcesTab {
    private CaseDetailResourcesTab() {}

    static boolean renderCaseLinkedIssues(HTMLElement container, String caseId, JSONObject payload) {
        List<JSONObject> linked = new ArrayList<>();
        for (JSONValue v : values(payload, "issues")) {
            JSONObject iss = v.isObject();
            if (iss != null && caseId.equals(str(iss, "active_case_id"))) {
                linked.add(iss);
            }
        }
        if (linked.isEmpty()) {
            HTMLElement emptyP = add(container, "p", Labels.t("cases.s180", "이 케이스에 연결된 이슈가 없습니다."));
            emptyP.className = "agent-output-empty case-linked-issues-empty";
            return false;
        }
        HTMLElement list = add(container, "div", "");
        list.className = "issue-triage-list case-linked-issues-list";
        for (JSONObject iss : linked) {
            String iid = str(iss, "issue_id");
            String status = str(iss, "status");
            String sev = str(iss, "severity");
            boolean finalized = "wontfix".equals(status) || "released".equals(status);
            HTMLElement item = add(list, "div", "");
            item.className = "issue-triage-row";
            HTMLElement head = add(item, "div", "");
            head.className = "issue-triage-head";
            add(head, "code", iid);
            HTMLElement badge = add(head, "small", status + (sev.isEmpty() ? "" : " / " + sev));
            badge.setAttribute("data-tone", finalized ? "done" : ("critical".equals(sev) || "high".equals(sev) ? "warn" : "active"));
            add(item, "strong", str(iss, "title")).className = "issue-triage-title";
            externalLinks(item, values(iss, "external_links"));
        }
        return true;
    }

    static void renderMidFlightSteeringCockpit(
            HTMLElement cardEl,
            Cases host,
            String caseId,
            String state,
            JSONObject row,
            JSONObject payload,
            boolean focusSteer
    ) {
        String caseZone = str(row, "zone");
        if (caseZone.isEmpty()) caseZone = "secure";
        List<JSONValue> activeRuns = values(row, "active_runs");
        List<JSONValue> steeringNotes = values(row, "steering_notes");
        List<JSONValue> recentOutputs = values(row, "recent_outputs");

        HTMLDetailsElement box = (HTMLDetailsElement) DomGlobal.document.createElement("details");
        box.id = "case-steering-cockpit";
        box.className = "inquiry-box steering-cockpit";
        boolean autoOpen = focusSteer || host.steerOpen || !activeRuns.isEmpty();
        if (autoOpen) box.open = true;
        box.addEventListener("toggle", evt -> host.steerOpen = box.open);

        HTMLElement sum = add(box, "summary", "");
        sum.className = "form-summary";
        Icons.inline(sum, Icons.COMPASS_DRAFTING);
        add(sum, "span", Labels.t("cases.s133", "실행 중 방향 수정 (추가 지시 / 중단)"));
        if (!activeRuns.isEmpty()) {
            add(sum, "small", Labels.t("cases.s135", "실행 중 작업 ") + activeRuns.size() + Labels.t("cases.s005", "건"))
                    .setAttribute("data-tone", "active");
        }

        add(box, "p", Labels.t("cases.s134", "결정 요청이 올라오기 전이라도 진행 방향이 어긋나면 추가 지시를 보내거나 실행을 중단할 수 있습니다."))
                .className = "steering-lead";

        String preferredSeat = "";
        if (!activeRuns.isEmpty()) {
            HTMLElement liveBar = add(box, "div", "");
            liveBar.className = "steering-live-banner";
            Icons.inline(liveBar, Icons.WAVE_PULSE);
            StringBuilder sb = new StringBuilder(Labels.t("cases.s156", "현재 실행 중: "));
            for (int i = 0; i < activeRuns.size(); i++) {
                JSONObject ar = activeRuns.get(i).isObject();
                if (ar == null) continue;
                if (preferredSeat.isEmpty()) preferredSeat = str(ar, "seat_id");
                if (i > 0) sb.append(", ");
                sb.append(seatDisplayName(payload, str(ar, "seat_id"))).append(" / ").append(str(ar, "delegate"));
                if (!str(ar, "task_id").isEmpty()) sb.append(" (").append(str(ar, "task_id")).append(")");
            }
            add(liveBar, "strong", sb.toString());
        }
        if (preferredSeat.isEmpty()) {
            for (int i = recentOutputs.size() - 1; i >= 0; i--) {
                JSONObject ro = recentOutputs.get(i).isObject();
                if (ro != null && !str(ro, "seat_id").isEmpty()) {
                    preferredSeat = str(ro, "seat_id");
                    break;
                }
            }
        }
        if (preferredSeat.isEmpty()) {
            preferredSeat = str(row, "assigned_seat");
        }
        if (preferredSeat.isEmpty()) {
            for (JSONValue dn : values(row, "dag_nodes")) {
                JSONObject n = dn.isObject();
                if (n != null && "task".equals(str(n, "kind")) && !str(n, "sub").isEmpty()) {
                    String sub = str(n, "sub");
                    int slash = sub.indexOf('/');
                    preferredSeat = (slash > 0 ? sub.substring(0, slash) : sub).trim();
                    if (!preferredSeat.isEmpty()) break;
                }
            }
        }

        if (!steeringNotes.isEmpty()) {
            HTMLElement thread = add(box, "div", "");
            thread.id = "case-steering-thread";
            thread.className = "inquiry-thread";
            for (JSONValue nv : steeringNotes) {
                JSONObject note = nv.isObject();
                if (note == null) continue;
                String act = str(note, "action");
                String seat = str(note, "seat_id");
                String noteSess = str(note, "session_id");
                String dir = str(note, "directive");
                String ack = str(note, "agent_ack");
                boolean pinned = bool(note, "pinned_to_dossier");

                HTMLElement turn = add(thread, "div", "");
                turn.className = "inquiry-turn";
                turn.setAttribute("data-steer-action", act);

                HTMLElement meta = add(turn, "div", "");
                meta.className = "inquiry-meta";
                String targetPrefix = seat.isEmpty() ? "" : ("[" + seatDisplayName(payload, seat) + "] ");
                HTMLElement qEl = add(meta, "div", "");
                qEl.className = "inquiry-q";
                renderMarkdown(qEl, targetPrefix + (dir.isEmpty() ? Labels.t("cases.s153", "실행 중단") : dir));

                if (!noteSess.isEmpty()) {
                    host.appendSessionBadge(meta, seat, noteSess, str(row, "goal"));
                }

                String actLabel = "interrupt_and_steer".equals(act) ? Labels.t("cases.s152", "실행 중단 후 새 지시 적용")
                        : ("interrupt".equals(act) ? Labels.t("cases.s153", "실행 중단") : Labels.t("cases.s154", "추가 지시"));
                String actTone = "nudge".equals(act) ? "active" : "warn";
                add(meta, "small", actLabel).setAttribute("data-tone", actTone);
                if (pinned) {
                    add(meta, "small", Labels.t("cases.s155", "운영 지침 고정됨")).setAttribute("data-tone", "done");
                }
                if (!ack.isEmpty()) {
                    HTMLElement ackEl = add(turn, "div", "");
                    ackEl.className = "inquiry-a";
                    renderMarkdown(ackEl, ack);
                }
            }
        }

        HTMLElement presets = add(box, "md-chip-set", "");
        presets.className = "inquiry-presets steering-presets";
        String[] presetTexts = new String[]{
                Labels.t("cases.s145", "지금 접근 멈추고 원인 가설부터 다시 정리해"),
                Labels.t("cases.s146", "스키마 및 공개 API 변경 없이 하위호환 범위만 수정해"),
                Labels.t("cases.s147", "변경 범위를 핵심 파일 하나로 좁혀 최소 수정해")
        };

        HTMLElement grid = add(box, "div", "");
        grid.className = "form-grid";

        HTMLElement seatSelect = (HTMLElement) DomGlobal.document.createElement("md-outlined-select");
        seatSelect.id = "steer-seat-select";
        seatSelect.setAttribute("label", Labels.t("cases.s136", "개입 대상 컴패니언"));
        Icons.slot(seatSelect, "leading-icon", Icons.USERS);
        List<JSONObject> matchingSeats = new ArrayList<>();
        java.util.Map<String, JSONObject> seatById = new java.util.LinkedHashMap<>();
        com.google.gwt.json.client.JSONArray idsArr = new com.google.gwt.json.client.JSONArray();
        for (JSONValue sv : values(payload, "seats")) {
            JSONObject st = sv.isObject();
            if (st != null && caseZone.equals(str(st, "zone"))) {
                String sid = str(st, "seat_id");
                if (!sid.isEmpty() && !seatById.containsKey(sid)) {
                    seatById.put(sid, st);
                    idsArr.set(idsArr.size(), new JSONString(sid));
                }
            }
        }
        String wsId = str(payload, "workspace_id");
        Cases.currentGateway.loadCompanionOrder(caseZone, wsId);
        try {
            String sortedRaw = Cases.currentGateway.sortCompanionIds(caseZone, wsId, idsArr.toString());
            JSONValue parsed = sortedRaw == null ? null : com.google.gwt.json.client.JSONParser.parseStrict(sortedRaw);
            com.google.gwt.json.client.JSONArray sArr = parsed == null ? null : parsed.isArray();
            if (sArr != null && sArr.size() > 0) {
                for (int i = 0; i < sArr.size(); i++) {
                    JSONValue v = sArr.get(i);
                    if (v != null && v.isString() != null) {
                        JSONObject st = seatById.get(v.isString().stringValue());
                        if (st != null) matchingSeats.add(st);
                    }
                }
            }
        } catch (Throwable ignored) {}
        if (matchingSeats.isEmpty()) matchingSeats.addAll(seatById.values());
        boolean hasPreferred = false;
        for (JSONObject st : matchingSeats) {
            if (preferredSeat.equals(str(st, "seat_id"))) {
                hasPreferred = true;
                break;
            }
        }
        appendSelectOption(seatSelect, "", Labels.t("cases.s137", "케이스 전체 에이전트 공통 지시"), matchingSeats.isEmpty());
        for (int i = 0; i < matchingSeats.size(); i++) {
            JSONObject st = matchingSeats.get(i);
            String sid = str(st, "seat_id");
            boolean sel = hasPreferred ? sid.equals(preferredSeat) : (i == 0);
            appendSelectOption(seatSelect, sid, seatDisplayName(st) + " (" + str(st, "delegate") + ")", sel);
        }
        grid.appendChild(seatSelect);

        String initSteerSeat = fieldValue(seatSelect).trim();
        String defaultSess = host.sessionForSeat(row, payload, initSteerSeat);
        SessionPicker steerSessPicker = host.buildSessionPicker(
                grid,
                "steer-session-select",
                "steer-session-input",
                Labels.t("cases.s138", "지시 세션 ID"),
                initSteerSeat,
                host.collectSessionsForCaseAndSeat(row, payload, initSteerSeat, defaultSess),
                defaultSess,
                null
        );
        seatSelect.addEventListener("change", evt -> {
            String curSeat = fieldValue(seatSelect).trim();
            String nextSess = host.sessionForSeat(row, payload, curSeat);
            steerSessPicker.refreshOptions(curSeat, host.collectSessionsForCaseAndSeat(row, payload, curSeat, nextSess), nextSess);
        });

        HTMLElement dirInput = textareaField(grid, Labels.t("cases.s139", "추가 지시 내용"),
                Labels.t("cases.s140", "예: 스키마 변경은 멈추고 기존 캐시 키 prefix 조정으로 우회해"), 4);
        dirInput.id = "steer-directive-input";
        dirInput.classList.add("form-span-full");

        for (String pt : presetTexts) {
            HTMLElement chip = add(presets, "md-suggestion-chip", "");
            chip.setAttribute("label", pt);
            chip.className = "preset-chip";
            Icons.slot(chip, "icon", Icons.LIGHTBULB);
            chip.addEventListener("click", evt -> {
                setFieldValue(dirInput, pt);
                dirInput.focus();
            });
        }

        HTMLElement pinRow = add(box, "label", "");
        pinRow.className = "switch-row";
        HTMLElement pinCb = add(pinRow, "md-checkbox", "");
        pinCb.id = "steer-pin-dossier";
        pinCb.className = "issue-triage-cb";
        add(pinRow, "span", Labels.t("cases.s141", "이 지시를 선택 컴패니언의 영구 교정 규칙으로도 고정"));

        java.util.function.Consumer<String> submitSteer = actionKind -> {
            String msg = fieldValue(dirInput).trim();
            if (!"interrupt".equals(actionKind) && msg.isEmpty()) {
                dirInput.focus();
                return;
            }
            JSONObject req = new JSONObject();
            req.put("action", new JSONString(actionKind));
            String sid = fieldValue(seatSelect).trim();
            if (!sid.isEmpty()) req.put("seat_id", new JSONString(sid));
            String sess = steerSessPicker.currentSession();
            if (!sess.isEmpty()) req.put("session_id", new JSONString(sess));
            steerSessPicker.box.selectExisting(sess);
            if (!msg.isEmpty()) req.put("directive", new JSONString(msg));
            req.put("pin_to_dossier", JSONBoolean.getInstance(isChecked(pinCb) && !sid.isEmpty() && !msg.isEmpty()));
            host.steerOpen = true;
            Cases.currentGateway.steerCase(caseId, req.toString(), r -> {
                if (msg.equals(fieldValue(dirInput).trim())) setFieldValue(dirInput, "");
            });
        };

        dirInput.addEventListener("keydown", evt -> {
            KeyboardEvent ke = Js.uncheckedCast(evt);
            if ("Enter".equals(ke.key) && (ke.ctrlKey || ke.metaKey)) {
                evt.preventDefault();
                submitSteer.accept("interrupt_and_steer");
            }
        });

        HTMLElement actions = add(box, "div", "");
        actions.className = "form-actions steering-actions case-solve-actions";
        HTMLElement inlineBack = actionWithIcon(actions, Labels.t("cases.s022", "목록으로"), () -> Cases.currentGateway.go("/work"), false, Icons.ARROW_LEFT, false);
        inlineBack.classList.add("case-solve-back-btn");

        HTMLElement steerRight = add(actions, "div", "");
        steerRight.className = "case-solve-actions-right";
        actionWithIcon(steerRight, Labels.t("cases.s143", "즉시 스티어링 적용"),
                () -> submitSteer.accept("interrupt_and_steer"), true, Icons.COMPASS_DRAFTING, false).id = "submit-steer-interrupt-steer";
        actionWithIcon(steerRight, Labels.t("cases.s142", "다음 턴에 반영"),
                () -> submitSteer.accept("nudge"), false, Icons.PAPER_PLANE, false).id = "submit-steer-nudge";
        actionWithIcon(steerRight, Labels.t("cases.s144", "실행 중단"),
                () -> submitSteer.accept("interrupt"), false, Icons.BAN, false).id = "submit-steer-halt";

        cardEl.appendChild(box);
        if (focusSteer) {
            DomGlobal.requestAnimationFrame(ts -> { if (box.isConnected) { box.scrollIntoView(); dirInput.focus(); } });
        }
    }
}
