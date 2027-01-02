package dev.sayaya.nerv.seats;

import dev.sayaya.nerv.components.Icons;
import dev.sayaya.nerv.components.Labels;
import dev.sayaya.nerv.components.SessionSuggestBox;

import com.google.gwt.core.client.EntryPoint;
import com.google.gwt.json.client.JSONArray;
import com.google.gwt.json.client.JSONObject;
import com.google.gwt.json.client.JSONParser;
import com.google.gwt.json.client.JSONString;
import com.google.gwt.json.client.JSONValue;
import dev.sayaya.nerv.bridge.Host;
import elemental2.dom.DomGlobal;
import elemental2.dom.HTMLDetailsElement;
import elemental2.dom.HTMLElement;
import elemental2.dom.KeyboardEvent;
import elemental2.dom.HTMLTextAreaElement;
import elemental2.dom.Node;
import jsinterop.base.Js;
import java.util.ArrayList;
import java.util.HashMap;
import java.util.LinkedHashSet;
import java.util.List;
import java.util.Map;
import java.util.Set;
import static dev.sayaya.nerv.components.View.*;

import static dev.sayaya.nerv.seats.Seats.*;

final class TeamRolesPanel {
    final Seats host;
    TeamRolesPanel(Seats host) { this.host = host; }

    void renderTeamRolesPanel(JSONObject payload) {
        String curZone = str(payload, "zone");
        if (curZone.isEmpty()) curZone = "secure";
        final String zoneForSave = curZone;
        JSONObject roster = obj(payload, "team_roles");
        double revision = roster == null ? 0 : num(roster, "revision");
        String rawText = roster == null ? "" : str(roster, "text");

        List<String> seatIds = new ArrayList<>();
        Map<String, String> seatLabels = new HashMap<>();
        for (JSONValue v : values(payload, "seats")) {
            JSONObject st = v.isObject();
            if (st == null) continue;
            if (!zoneForSave.equals(str(st, "zone"))) continue;
            String sid = str(st, "seat_id").trim();
            if (sid.isEmpty()) continue;
            seatIds.add(sid);
            String del = str(st, "delegate").trim();
            String displayName = Seats.seatName(st);
            seatLabels.put(sid, del.isEmpty() ? displayName : (displayName + " (" + del + ")"));
        }
        if (seatIds.size() > 1 && Seats.currentGateway != null) {
            try {
                com.google.gwt.json.client.JSONArray arr = new com.google.gwt.json.client.JSONArray();
                for (String sid : seatIds) arr.set(arr.size(), new JSONString(sid));
                String sortedRaw = Seats.currentGateway.sortCompanionIds(zoneForSave, str(payload, "workspace_id"), arr.toString());
                JSONValue parsed = sortedRaw == null || sortedRaw.isEmpty() ? null : com.google.gwt.json.client.JSONParser.parseStrict(sortedRaw);
                com.google.gwt.json.client.JSONArray sArr = parsed == null ? null : parsed.isArray();
                if (sArr != null) {
                    List<String> ordered = new ArrayList<>();
                    Set<String> seen = new LinkedHashSet<>();
                    for (int i = 0; i < sArr.size(); i++) {
                        JSONValue sv = sArr.get(i);
                        String sid = sv != null && sv.isString() != null ? sv.isString().stringValue() : "";
                        if (!sid.isEmpty() && seatLabels.containsKey(sid) && seen.add(sid)) ordered.add(sid);
                    }
                    for (String sid : seatIds) {
                        if (seen.add(sid)) ordered.add(sid);
                    }
                    seatIds.clear();
                    seatIds.addAll(ordered);
                }
            } catch (Exception ignored) {}
        }
        Set<String> validSeatSet = new LinkedHashSet<>(seatIds);

        List<String[]> rows = new ArrayList<>();
        if (!rawText.trim().isEmpty()) {
            for (String line : rawText.split("\n")) {
                String trimmed = line.trim();
                if (trimmed.isEmpty()) continue;
                int sep = trimmed.indexOf('|');
                if (sep <= 0) continue;
                String sid = trimmed.substring(0, sep).trim();
                String duty = trimmed.substring(sep + 1).trim();
                if (!sid.isEmpty() && !duty.isEmpty()) {
                    rows.add(new String[]{sid, duty});
                }
            }
        }

        HTMLDetailsElement panel = (HTMLDetailsElement) DomGlobal.document.createElement("details");
        panel.className = "flow-panel form-panel team-roles-panel";
        if (host.rolesOpen) panel.open = true;
        panel.addEventListener("toggle", evt -> host.rolesOpen = panel.open);

        HTMLElement sum = add(panel, "summary", "");
        sum.className = "form-summary";
        Icons.inline(sum, Icons.USERS);
        HTMLElement sumTitle = add(sum, "span", Labels.t("roles.heading", "팀 업무 분장"));
        HTMLElement countPill = add(sum, "small", String.valueOf(rows.size()) + Labels.t("roles.countSuffix", "건"));
        countPill.setAttribute("data-tone", rows.isEmpty() ? "neutral" : "active");

        add(panel, "p", Labels.t("roles.hint", "등록된 에이전트와 담당 업무를 연결해 관리합니다. 저장 시 모든 에이전트의 현재 세션에 자동 공지되며, 새 세션이 열릴 때도 최신 업무 분장을 자동으로 전달합니다."))
                .className = "panel-sub";

        HTMLElement listEl = add(panel, "div", "");
        listEl.id = "team-roles-list";
        listEl.className = "team-roles-list";
        listEl.setAttribute("data-guide-json", "true");

        Runnable[] redrawRef = new Runnable[1];
        redrawRef[0] = () -> {
            listEl.textContent = "";
            countPill.textContent = rows.size() + Labels.t("roles.countSuffix", "건");
            countPill.setAttribute("data-tone", rows.isEmpty() ? "neutral" : "active");
            if (rows.isEmpty()) {
                add(listEl, "p", Labels.t("roles.empty", "등록된 업무 분장이 없습니다. 아래에서 컴패니언과 업무를 추가하세요."))
                        .className = "lane-empty";
                return;
            }
            for (int i = 0; i < rows.size(); i++) {
                final int idx = i;
                final String[] entry = rows.get(i);
                boolean missingSeat = !validSeatSet.contains(entry[0]);

                HTMLElement rowEl = add(listEl, "div", "");
                rowEl.className = missingSeat ? "team-role-row is-stale" : "team-role-row";

                HTMLElement seatSel = (HTMLElement) DomGlobal.document.createElement("md-outlined-select");
                seatSel.className = "team-role-seat";
                seatSel.setAttribute("label", Labels.t("roles.seatLabel", "컴패니언"));
                Icons.slot(seatSel, "leading-icon", Icons.USERS);
                if (missingSeat) {
                    String name = str(obj(payload, "seat_names"), entry[0]).trim();
                    appendSelectOpt(seatSel, entry[0], (name.isEmpty() ? entry[0] : name) + " (" + Labels.t("roles.missingSeat", "미등록 에이전트") + ")", true);
                }
                for (String sid : seatIds) {
                    appendSelectOpt(seatSel, sid, seatLabels.get(sid), !missingSeat && sid.equals(entry[0]));
                }
                seatSel.addEventListener("change", evt -> {
                    String picked = fieldValue(seatSel).trim();
                    if (!picked.isEmpty()) {
                        entry[0] = picked;
                        if (validSeatSet.contains(picked)) rowEl.classList.remove("is-stale");
                    }
                });
                rowEl.appendChild(seatSel);

                HTMLElement dutyField = add(rowEl, "md-outlined-text-field", "");
                dutyField.className = "team-role-duty";
                dutyField.setAttribute("label", Labels.t("roles.dutyLabel", "담당 업무"));
                setFieldValue(dutyField, entry[1]);
                dutyField.addEventListener("input", evt -> entry[1] = fieldValue(dutyField));

                HTMLElement delBtn = add(rowEl, "md-text-button", Labels.t("roles.remove", "삭제"));
                delBtn.className = "team-role-remove";
                Icons.slot(delBtn, "icon", Icons.TRASH_CAN);
                delBtn.addEventListener("click", evt -> {
                    rows.remove(idx);
                    redrawRef[0].run();
                });
            }
        };
        redrawRef[0].run();
        listEl.addEventListener("nerv-guide-fill", evt -> {
            String rawJson = listEl.getAttribute("data-guide-value");
            if (rawJson == null || rawJson.trim().isEmpty()) return;
            try {
                JSONValue parsed = JSONParser.parseStrict(rawJson.trim());
                JSONArray arr = parsed == null ? null : parsed.isArray();
                if (arr == null) return;
                List<String[]> nextRows = new ArrayList<>();
                for (int i = 0; i < arr.size(); i++) {
                    JSONObject item = arr.get(i) == null ? null : arr.get(i).isObject();
                    if (item == null) continue;
                    String sid = str(item, "seat_id").trim();
                    if (sid.isEmpty()) sid = str(item, "seat").trim();
                    String duty = str(item, "duty").replace("|", " ").replace("\r", " ").replace("\n", " ").trim();
                    if (duty.isEmpty()) duty = str(item, "responsibility").replace("|", " ").replace("\r", " ").replace("\n", " ").trim();
                    if (!sid.isEmpty() && !duty.isEmpty()) {
                        nextRows.add(new String[]{sid, duty});
                    }
                }
                rows.clear();
                rows.addAll(nextRows);
                redrawRef[0].run();
            } catch (Exception ignored) {}
        });

        HTMLElement addRow = add(panel, "div", "");
        addRow.className = "team-role-add-row";

        HTMLElement addSeat = (HTMLElement) DomGlobal.document.createElement("md-outlined-select");
        addSeat.id = "team-role-add-seat";
        addSeat.className = "team-role-seat";
        addSeat.setAttribute("label", Labels.t("roles.seatLabel", "컴패니언"));
        Icons.slot(addSeat, "leading-icon", Icons.USERS);
        for (int i = 0; i < seatIds.size(); i++) {
            String sid = seatIds.get(i);
            appendSelectOpt(addSeat, sid, seatLabels.get(sid), i == 0);
        }
        addRow.appendChild(addSeat);

        HTMLElement addDuty = add(addRow, "md-outlined-text-field", "");
        addDuty.id = "team-role-add-duty";
        addDuty.className = "team-role-duty";
        addDuty.setAttribute("label", Labels.t("roles.addDutyLabel", "새 담당 업무 추가"));
        addDuty.setAttribute("placeholder", Labels.t("roles.addDutyPlaceholder", "예: 주문 API 버그 수정 및 릴리즈 검증"));
        Icons.slot(addDuty, "leading-icon", Icons.COMPASS_DRAFTING);

        Runnable commitPendingAdd = () -> {
            String sid = fieldValue(addSeat).trim();
            if (sid.isEmpty() && !seatIds.isEmpty()) sid = seatIds.get(0);
            String duty = fieldValue(addDuty).replace("|", " ").replace("\r", " ").replace("\n", " ").trim();
            if (sid.isEmpty() || duty.isEmpty()) return;
            rows.add(new String[]{sid, duty});
            setFieldValue(addDuty, "");
            redrawRef[0].run();
        };

        addDuty.addEventListener("keydown", evt -> {
            KeyboardEvent ke = Js.uncheckedCast(evt);
            if ("Enter".equals(ke.key)) {
                evt.preventDefault();
                commitPendingAdd.run();
            }
        });

        HTMLElement addBtn = add(addRow, "md-filled-tonal-button", Labels.t("roles.add", "추가"));
        addBtn.id = "team-role-add-btn";
        addBtn.className = "team-role-add-btn";
        Icons.slot(addBtn, "icon", Icons.PLUS);
        if (seatIds.isEmpty()) addBtn.setAttribute("disabled", "");
        addBtn.addEventListener("click", evt -> commitPendingAdd.run());

        HTMLElement actions = add(panel, "div", "");
        actions.className = "form-actions";
        actionWithIcon(actions, Labels.t("roles.save", "업무 분장 저장"), () -> {
            commitPendingAdd.run();
            Set<String> dedup = new LinkedHashSet<>();
            StringBuilder out = new StringBuilder();
            for (String[] r : rows) {
                String sid = r[0] == null ? "" : r[0].trim();
                String duty = r[1] == null ? "" : r[1].replace("|", " ").replace("\r", " ").replace("\n", " ").trim();
                if (sid.isEmpty() || duty.isEmpty()) continue;
                String line = sid + " | " + duty;
                if (dedup.add(line)) {
                    if (out.length() > 0) out.append('\n');
                    out.append(line);
                }
            }
            host.rolesOpen = true;
            Seats.currentGateway.saveTeamRoles(zoneForSave, revision, out.toString());
        }, true, Icons.CHECK, false).id = "submit-team-roles";

        root().appendChild(panel);
    }

}
