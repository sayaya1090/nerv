package dev.sayaya.nerv.releases;

import com.google.gwt.json.client.JSONArray;
import com.google.gwt.json.client.JSONObject;
import com.google.gwt.json.client.JSONString;
import dev.sayaya.nerv.bridge.Host;
import dev.sayaya.nerv.components.Icons;
import dev.sayaya.nerv.components.Labels;
import elemental2.dom.HTMLElement;
import elemental2.core.JsDate;
import java.util.ArrayList;
import java.util.Collections;
import java.util.List;
import static dev.sayaya.nerv.components.View.*;

final class ReleaseProposal {
    // Keep revisions of this draft in the same seat session. A new form starts a new draft.
    private final String session = "release-" + Long.toString((long) JsDate.now(), 36)
            + "-" + Long.toString((long) (Math.random() * 0x100000000L), 36);
    private String generatedTitle = "";
    private HTMLElement target;
    private HTMLElement steps;
    private final JSONObject planners;
    private final HTMLElement date;

    ReleaseProposal(HTMLElement panel, JSONObject planners, HTMLElement title, HTMLElement version, HTMLElement date) {
        this.planners = planners;
        this.date = date;
        if (planners == null || planners.keySet().isEmpty()) return;
        HTMLElement group = add(panel, "section", "");
        panel.insertBefore(group, panel.querySelector(".form-grid"));
        HTMLElement grid = add(group, "div", "");
        grid.className = "form-grid";
        target = add(grid, "md-outlined-select", "");
        target.id = "release-target";
        target.setAttribute("label", Labels.t("releases.target", "대상 시스템"));
        HTMLElement manual = add(target, "md-select-option", "");
        manual.setAttribute("value", "");
        add(manual, "div", Labels.t("releases.noTarget", "대상 미지정")).setAttribute("slot", "headline");
        List<String> repos = new ArrayList<>(planners.keySet());
        Collections.sort(repos);
        for (String repo : repos) {
            HTMLElement opt = add(target, "md-select-option", "");
            opt.setAttribute("value", repo);
            String seat = str(planners, repo);
            add(opt, "div", seat.isEmpty() ? repo : repo + " · " + seat).setAttribute("slot", "headline");
        }
        HTMLElement status = add(group, "p", "");
        status.setAttribute("role", "status");
        status.setAttribute("hidden", "");
        steps = add(group, "md-outlined-text-field", "");
        steps.id = "release-proposal-steps";
        steps.setAttribute("type", "textarea");
        steps.setAttribute("rows", "5");
        steps.setAttribute("label", Labels.t("releases.steps", "릴리스 검증 단계 (한 줄에 하나)"));
        steps.setAttribute("hidden", "");
        HTMLElement button = actionWithIcon(grid, Labels.t("releases.propose", "에이전트에게 계획 제안받기"), () -> {
            String repo = fieldValue(target);
            if (repo.isEmpty()) return;
            HTMLElement trigger = (HTMLElement) grid.querySelector("#propose-release");
            trigger.setAttribute("disabled", "");
            target.setAttribute("disabled", "");
            status.removeAttribute("hidden");
            status.textContent = Labels.t("releases.proposing", "담당 에이전트가 초안을 작성하고 있습니다.");
            Host.proposeRelease(str(planners, repo), repo, session, fieldValue(version), fieldValue(date), raw -> {
                if (!panel.isConnected) return;
                target.removeAttribute("disabled");
                trigger.removeAttribute("disabled");
                JSONObject draft = parse(raw);
                String error = str(draft, "error");
                if (!error.isEmpty()) {
                    status.textContent = error;
                    return;
                }
                if (fieldValue(title).trim().isEmpty() || fieldValue(title).equals(generatedTitle)) {
                    generatedTitle = str(draft, "title");
                    setFieldValue(title, generatedTitle);
                }
                setFieldValue(steps, str(draft, "steps"));
                steps.removeAttribute("hidden");
                status.textContent = Labels.t("releases.reviewDraft", "제안된 단계를 검토하고 수정한 뒤 릴리스 계획을 등록하세요.");
            });
        }, false, Icons.COMPASS_DRAFTING, false);
        button.id = "propose-release";
        button.setAttribute("disabled", "");
        target.addEventListener("change", evt -> {
            if (fieldValue(title).equals(generatedTitle)) setFieldValue(title, "");
            generatedTitle = "";
            String repo = fieldValue(target);
            boolean hasAgent = !str(planners, repo).isEmpty();
            if (hasAgent) button.removeAttribute("disabled");
            else button.setAttribute("disabled", "");
            setFieldValue(steps, "");
            steps.setAttribute("hidden", "");
            if (!repo.isEmpty() && !hasAgent) {
                status.textContent = Labels.t("releases.noPlanner", "계획을 제안받으려면 이 저장소에 내부 에이전트를 배정하세요.");
                status.removeAttribute("hidden");
            } else status.setAttribute("hidden", "");
        });
    }

    void addTo(JSONObject body) {
        if (target == null || fieldValue(target).isEmpty()) return;
        String repo = fieldValue(target);
        body.put("target_repo_id", new JSONString(repo));
        JSONArray schedule = new JSONArray();
        for (String line : fieldValue(steps).split("\n")) {
            if (line.trim().isEmpty()) continue;
            JSONObject item = new JSONObject();
            item.put("milestone_id", new JSONString("step-" + (schedule.size() + 1)));
            item.put("title", new JSONString(line.trim()));
            item.put("owner_seat", new JSONString(str(planners, repo)));
            item.put("planned_date", new JSONString(fieldValue(date)));
            item.put("status", new JSONString("pending"));
            schedule.set(schedule.size(), item);
        }
        if (schedule.size() > 0) body.put("test_schedule", schedule);
    }
}
