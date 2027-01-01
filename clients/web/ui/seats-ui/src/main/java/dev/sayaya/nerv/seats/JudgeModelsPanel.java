package dev.sayaya.nerv.seats;

import dev.sayaya.nerv.components.Icons;
import dev.sayaya.nerv.components.Labels;
import dev.sayaya.nerv.components.SessionSuggestBox;

import com.google.gwt.core.client.EntryPoint;
import com.google.gwt.json.client.JSONArray;
import com.google.gwt.json.client.JSONObject;
import com.google.gwt.json.client.JSONParser;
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

final class JudgeModelsPanel {
    final Seats host;
    JudgeModelsPanel(Seats host) { this.host = host; }

    void renderJudgePanel(JSONObject payload) {
        String tier = str(payload, "deployment_tier");
        List<JSONObject> judges = new ArrayList<>();
        for (JSONValue v : values(payload, "judges")) {
            JSONObject j = v.isObject();
            if (j != null) judges.add(j);
        }
        Set<String> delegateSet = new LinkedHashSet<>();
        for (JSONValue v : values(payload, "native_routes")) {
            JSONObject r = v.isObject();
            String d = r == null ? "" : str(r, "delegate").trim();
            if (!d.isEmpty()) delegateSet.add(d);
        }
        JSONObject providersObj = obj(payload, "runtime_providers");
        if (providersObj != null) {
            for (String k : providersObj.keySet()) {
                if (k != null && !k.trim().isEmpty()) delegateSet.add(k.trim());
            }
        }
        for (String k : RuntimePluginsView.orderedPluginNames(payload)) {
            if (k != null && !k.trim().isEmpty()) delegateSet.add(k.trim());
        }
        if (delegateSet.isEmpty()) {
            delegateSet.add("agy");
            delegateSet.add("codex");
            delegateSet.add("claude");
            delegateSet.add("magi");
            delegateSet.add("opencode");
        }
        List<String> delegates = new ArrayList<>(delegateSet);

        HTMLDetailsElement panel = (HTMLDetailsElement) DomGlobal.document.createElement("details");
        panel.className = "flow-panel form-panel judge-agent-panel";
        if (host.judgeOpen) panel.open = true;
        panel.addEventListener("toggle", evt -> host.judgeOpen = panel.open);

        HTMLElement sum = add(panel, "summary", "");
        sum.className = "form-summary";
        Icons.inline(sum, Icons.SHIELD_CHECK);
        String summaryTitle = Labels.t("seats.judgeTitle", "판정 에이전트");
        if (!judges.isEmpty()) {
            List<String> tags = new ArrayList<>();
            for (JSONObject j : judges) {
                String jd = str(j, "delegate");
                String jm = str(j, "model");
                String label = jm.isEmpty() ? jd : (jd.isEmpty() ? jm : (jd + " / " + jm));
                tags.add(str(j, "zone") + ": " + label);
            }
            summaryTitle += " (" + String.join(", ", tags) + ")";
        }
        add(sum, "span", summaryTitle);

        add(panel, "p", Labels.t("seats.judgeHint", "이슈 자동 분류, 케이스 완료 판정, 컴패니언 추천에 사용하는 판정 전용 에이전트입니다. 일반 작업 컴패니언과 분리되어 파일/쉘 도구 없이 구조화된 판정만 수행합니다."))
                .className = "panel-sub";

        if (!judges.isEmpty()) {
            HTMLElement list = add(panel, "div", "");
            list.className = "ci-checks-list";
            for (JSONObject j : judges) {
                String jz = str(j, "zone");
                String jd = str(j, "delegate");
                String jep = str(j, "endpoint_profile");
                String jm = str(j, "model");
                HTMLElement row = add(list, "div", "");
                row.className = "ci-check-row settings-list-row";
                HTMLElement left = add(row, "div", "");
                left.className = "ci-check-main";
                Icons.inline(left, Icons.SHIELD_CHECK);
                add(left, "strong", jm.isEmpty() ? jd : jm);
                add(left, "small", jz).setAttribute("data-tone", "secure".equals(jz) ? "active" : "warn");
                String runtimeTag = !jd.isEmpty() ? jd : jep;
                if (!runtimeTag.isEmpty()) add(left, "code", runtimeTag);
                HTMLElement right = add(row, "div", "");
                right.className = "ci-check-meta";
                HTMLElement delBtn = add(right, "md-text-button", Labels.t("seats.judgeDelete", "제거"));
                Icons.slot(delBtn, "icon", Icons.TRASH_CAN);
                delBtn.addEventListener("click", evt -> Seats.currentGateway.saveJudge(jz, "", "", "", true));
            }
        }

        HTMLElement grid = add(panel, "div", "");
        grid.className = "form-grid";

        HTMLElement zoneSelect = (HTMLElement) DomGlobal.document.createElement("md-outlined-select");
        zoneSelect.id = "judge-zone";
        zoneSelect.setAttribute("label", Labels.t("seats.s031", "보안 구역"));
        Icons.slot(zoneSelect, "leading-icon", Icons.LOCK);
        appendSelectOpt(zoneSelect, "secure", "secure", true);
        if (!"airgapped".equals(tier) && !"vpc-private".equals(tier)) {
            appendSelectOpt(zoneSelect, "open", "open", false);
        }
        grid.appendChild(zoneSelect);

        HTMLElement delSelect = (HTMLElement) DomGlobal.document.createElement("md-outlined-select");
        delSelect.id = "judge-delegate";
        delSelect.setAttribute("label", Labels.t("seats.s001", "에이전트 런타임"));
        Icons.slot(delSelect, "leading-icon", Icons.GEARS);
        grid.appendChild(delSelect);

        ModelPicker modelPicker = new ModelPicker(grid, payload, "judge");

        HTMLElement judgePluginStatus = add(grid, "div", "");
        judgePluginStatus.id = "judge-runtime-plugin-status";
        judgePluginStatus.className = "form-span-full";
        judgePluginStatus.setAttribute("role", "status");
        judgePluginStatus.setAttribute("hidden", "");

        HTMLElement featInput = add(grid, "md-outlined-text-field", "");
        featInput.id = "judge-features";
        featInput.setAttribute("label", Labels.t("seats.judgeFeatures", "이슈 분류 기능 태그 (선택, 쉼표 구분)"));
        featInput.setAttribute("placeholder", "auth, billing, search");
        Icons.slot(featInput, "leading-icon", Icons.CODE_BRANCH);

        Runnable syncFormForZone = () -> {
            String curZone = fieldValue(zoneSelect).trim();
            if (curZone.isEmpty()) curZone = "secure";
            JSONObject existing = null;
            for (JSONObject j : judges) {
                if (curZone.equals(str(j, "zone"))) { existing = j; break; }
            }
            String existingDel = existing == null ? "" : str(existing, "delegate").trim();
            if (existingDel.isEmpty() && existing != null) {
                String legacyEp = str(existing, "endpoint_profile").toLowerCase();
                if (legacyEp.contains("gemini") || legacyEp.contains("google") || legacyEp.contains("agy")) existingDel = "agy";
                else if (legacyEp.contains("codex") || legacyEp.contains("openai")) existingDel = "codex";
                else if (legacyEp.contains("claude") || legacyEp.contains("anthropic")) existingDel = "claude";
            }
            if (existingDel.isEmpty() && !delegates.isEmpty()) existingDel = delegates.get(0);
            delSelect.textContent = "";
            Icons.slot(delSelect, "leading-icon", Icons.GEARS);
            boolean matched = false;
            for (String d : delegates) {
                boolean sel = d.equals(existingDel);
                if (sel) matched = true;
                appendSelectOpt(delSelect, d, d, sel);
            }
            if (!matched && !existingDel.isEmpty()) {
                appendSelectOpt(delSelect, existingDel, existingDel, true);
            }
            setFieldValue(delSelect, existingDel);
            String existingModel = existing == null ? "" : str(existing, "model");
            modelPicker.bindDelegate(existingDel, existingModel);
            RuntimePluginsView.renderInlineRuntimeStatus(judgePluginStatus, payload, existingDel);
            if (existing != null) {
                List<String> fs = new ArrayList<>();
                for (JSONValue fv : values(existing, "issue_features")) {
                    if (fv.isString() != null) fs.add(fv.isString().stringValue());
                }
                setFieldValue(featInput, String.join(", ", fs));
            } else {
                setFieldValue(featInput, "");
            }
        };
        syncFormForZone.run();
        zoneSelect.addEventListener("change", evt -> syncFormForZone.run());
        delSelect.addEventListener("change", evt -> {
            String pickedDel = fieldValue(delSelect).trim();
            modelPicker.bindDelegate(pickedDel, "");
            RuntimePluginsView.renderInlineRuntimeStatus(judgePluginStatus, payload, pickedDel);
        });

        HTMLElement actions = add(panel, "div", "");
        actions.className = "form-actions";
        actionWithIcon(actions, Labels.t("seats.judgeSave", "판정 에이전트 저장"), () -> {
            String curZone = fieldValue(zoneSelect).trim();
            String pickedDel = fieldValue(delSelect).trim();
            String pickedModel = modelPicker.selectedModelValue();
            if (pickedDel.isEmpty()) {
                delSelect.focus();
                return;
            }
            Seats.currentGateway.saveJudge(curZone.isEmpty() ? "secure" : curZone, pickedDel, pickedModel, fieldValue(featInput), false);
        }, true, Icons.CHECK, false).id = "submit-judge-agent";

        HTMLElement diagSlot = add(panel, "div", "");
        diagSlot.className = "role-gap-diagnosis-slot";
        Runnable renderDiagBox = () -> {
            diagSlot.textContent = "";
            if (host.lastRoleGapDiagnosis == null || str(host.lastRoleGapDiagnosis, "summary").isEmpty()) return;
            HTMLElement box = add(diagSlot, "div", "");
            box.className = "role-gap-diagnosis";
            HTMLElement head = add(box, "div", "");
            head.className = "role-gap-head";
            boolean balanced = "balanced".equals(str(host.lastRoleGapDiagnosis, "verdict"));
            Icons.inline(head, balanced ? Icons.CIRCLE_CHECK_SOLID : Icons.LIGHTBULB);
            add(head, "strong", Labels.t("seats.diagResultTitle", "판정 에이전트 역할 공백 진단"));
            HTMLElement badge = add(head, "small", balanced
                    ? Labels.t("seats.diagBalanced", "균형 잡힘")
                    : Labels.t("seats.diagGapsFound", "빈 역할 발견"));
            badge.setAttribute("data-tone", balanced ? "done" : "warn");
            List<String> unassigned = new ArrayList<>();
            for (JSONValue uv : values(host.lastRoleGapDiagnosis, "unassigned_seats")) {
                if (uv.isString() != null && !uv.isString().stringValue().trim().isEmpty()) {
                    unassigned.add(uv.isString().stringValue().trim());
                }
            }
            if (!unassigned.isEmpty()) {
                HTMLElement note = add(box, "p", Labels.t("seats.diagUnassigned", "담당 업무(R&R)가 비어 있는 에이전트: ") + String.join(", ", unassigned));
                note.className = "role-gap-unassigned";
            }
            HTMLElement body = add(box, "div", "");
            body.className = "role-gap-summary";
            renderMarkdown(body, str(host.lastRoleGapDiagnosis, "summary"));
            List<String> suggested = new ArrayList<>();
            for (JSONValue sv : values(host.lastRoleGapDiagnosis, "suggested_roles")) {
                if (sv.isString() != null && !sv.isString().stringValue().trim().isEmpty()) {
                    suggested.add(sv.isString().stringValue().trim());
                }
            }
            if (!suggested.isEmpty()) {
                HTMLElement chipsRow = add(box, "div", "");
                chipsRow.className = "role-gap-chips";
                add(chipsRow, "span", Labels.t("seats.diagSuggestedLabel", "추천 추가 역할 (클릭 시 에이전트 등록 폼에 자동 입력):")).className = "role-gap-chips-label";
                for (String roleName : suggested) {
                    HTMLElement chip = add(chipsRow, "md-assist-chip", "");
                    chip.setAttribute("label", "+ " + roleName);
                    chip.addEventListener("click", evt -> {
                        host.addOpen = true;
                        elemental2.dom.Element newPanel = DomGlobal.document.querySelector("details.new-seat-panel");
                        if (newPanel instanceof HTMLDetailsElement) {
                            ((HTMLDetailsElement) newPanel).open = true;
                        }
                        elemental2.dom.Element respEl = DomGlobal.document.getElementById("new-seat-responsibility");
                        if (respEl instanceof HTMLElement) {
                            setFieldValue((HTMLElement) respEl, roleName);
                        }
                        elemental2.dom.Element idEl = DomGlobal.document.getElementById("new-seat-id");
                        if (idEl instanceof HTMLElement) {
                            ((HTMLElement) idEl).scrollIntoView();
                            ((HTMLElement) idEl).focus();
                        }
                    });
                }
            }
        };
        renderDiagBox.run();

        HTMLElement diagBtn = add(actions, "md-filled-tonal-button", Labels.t("seats.diagnoseRoles", "팀 빈 역할 진단"));
        diagBtn.id = "diagnose-role-gaps-btn";
        Icons.slot(diagBtn, "icon", Icons.LIGHTBULB);
        diagBtn.addEventListener("click", evt -> {
            String curZone = fieldValue(zoneSelect).trim();
            if (curZone.isEmpty()) curZone = "secure";
            diagBtn.setAttribute("disabled", "");
            host.judgeOpen = true;
            Seats.currentGateway.diagnoseRoleGaps(curZone, json -> {
                diagBtn.removeAttribute("disabled");
                JSONObject parsed = parse(json);
                if (parsed != null && !str(parsed, "summary").isEmpty()) {
                    host.lastRoleGapDiagnosis = parsed;
                    renderDiagBox.run();
                }
            });
        });

        root().appendChild(panel);
    }

}
