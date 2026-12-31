package dev.sayaya.nerv.releases;

import com.google.gwt.json.client.JSONArray;
import com.google.gwt.json.client.JSONObject;
import com.google.gwt.json.client.JSONString;
import dev.sayaya.nerv.bridge.Host;
import dev.sayaya.nerv.components.Icons;
import dev.sayaya.nerv.components.Labels;
import elemental2.dom.HTMLElement;
import elemental2.dom.HTMLInputElement;
import elemental2.dom.HTMLOptionElement;
import elemental2.dom.HTMLSelectElement;

import java.util.ArrayList;
import java.util.Collections;
import java.util.List;

import static dev.sayaya.nerv.components.View.*;

final class ReleaseProposal {
    private String generatedTitle = "";
    private boolean fixedRepo;
    private HTMLElement target;
    private HTMLElement stepsHidden;
    private HTMLElement stepsWrap;
    private HTMLElement stepsList;
    private final List<String> stepItems = new ArrayList<>();
    private final List<String> stageIds = new ArrayList<>();
    private JSONObject review;
    private final List<String> coverage = new ArrayList<>();
    private final List<String> bindings = new ArrayList<>();
    private final JSONObject planners;
    private final HTMLElement date;
    private final java.util.function.Supplier<List<String>> stagesSupplier;

    ReleaseProposal(HTMLElement panel, JSONObject planners, JSONObject seatNames, HTMLElement title, HTMLElement version, HTMLElement date, java.util.function.Supplier<String> scope, Runnable onDraftApplied, java.util.function.Supplier<List<String>> stagesSupplier) {
        this.planners = planners;
        this.date = date;
        this.stagesSupplier = stagesSupplier;


        HTMLElement group = add(panel, "section", "");
        group.className = "rel-proposal-box";
        panel.insertBefore(group, panel.querySelector(".form-grid"));

        HTMLElement row = add(group, "div", "");
        row.className = "rel-proposal-row";

        target = add(row, "md-outlined-select", "");
        target.id = "release-target";
        target.setAttribute("label", Labels.t("releases.target", "릴리즈 저장소"));
        HTMLElement manual = add(target, "md-select-option", "");
        manual.setAttribute("value", "");
        add(manual, "div", Labels.t("releases.noTarget", "저장소 미지정")).setAttribute("slot", "headline");
        List<String> repos = planners == null ? new ArrayList<>() : new ArrayList<>(planners.keySet());
        Collections.sort(repos);
        for (String repo : repos) {
            HTMLElement opt = add(target, "md-select-option", "");
            opt.setAttribute("value", repo);
            String seat = str(planners, repo);
            String seatLabel = seat.isEmpty() ? "" : str(seatNames, seat).trim();
            if (seatLabel.isEmpty()) seatLabel = seat;
            add(opt, "div", seatLabel.isEmpty() ? repo : repo + " (" + seatLabel + ")").setAttribute("slot", "headline");
            if (!seat.isEmpty() && !seatLabel.equals(seat)) opt.title = seat;
        }

        HTMLElement status = add(group, "p", "");
        status.className = "rel-proposal-status";
        status.setAttribute("role", "status");
        status.setAttribute("hidden", "");

        // Keep hidden synced textarea for backwards-compatible selectors (#release-proposal-steps).
        stepsHidden = add(group, "md-outlined-text-field", "");
        stepsHidden.id = "release-proposal-steps";
        stepsHidden.setAttribute("type", "textarea");
        stepsHidden.setAttribute("rows", "4");
        stepsHidden.setAttribute("label", Labels.t("releases.steps", "릴리즈 검증 단계"));
        stepsHidden.setAttribute("hidden", "");
        stepsHidden.style.setProperty("display", "none");

        // Interactive step checklist UI replacing the raw multi-line textarea.
        stepsWrap = add(group, "div", "");
        stepsWrap.className = "rel-steps-editor";

        HTMLElement stepsHead = add(stepsWrap, "div", "");
        stepsHead.className = "rel-steps-head";
        add(stepsHead, "strong", Labels.t("releases.stepsTitle", "제안된 릴리즈 검증 단계"));
        add(stepsHead, "span", Labels.t("releases.prop.stepsHint", "각 단계를 바로 수정하거나 삭제/추가할 수 있습니다")).className = "rel-steps-sub";
        stepsList = add(stepsWrap, "div", "");
        stepsList.className = "rel-steps-list";

        HTMLElement addRow = add(stepsWrap, "div", "");
        addRow.className = "rel-steps-add-row";
        HTMLElement newStepStage = buildStageSelect(defaultStage());
        if (newStepStage != null) addRow.appendChild(newStepStage);
        HTMLElement newStepInput = add(addRow, "md-outlined-text-field", "");
        newStepInput.setAttribute("label", Labels.t("releases.prop.addStepLabel", "새 검증 단계 추가"));
        newStepInput.setAttribute("placeholder", Labels.t("releases.prop.addStepPlaceholder", "예: 스테이징 Smoke 테스트 및 로그 확인"));
        actionWithIcon(addRow, Labels.t("releases.prop.addStepBtn", "단계 추가"), () -> {
            String v = fieldValue(newStepInput).trim();
            if (v.isEmpty()) { newStepInput.focus(); return; }
            stepItems.add(v);
            stageIds.add(newStepStage != null ? fieldValue(newStepStage).trim() : defaultStage());
            bindings.add("");
            coverage.add("");
            setFieldValue(newStepInput, "");
            renderSteps();
        }, false, Icons.PLUS, false);

        HTMLElement button = actionWithIcon(row, Labels.t("releases.propose", "에이전트에게 계획 제안받기"), () -> {
            String repo = fieldValue(target);
            if (repo.isEmpty()) return;
            HTMLElement trigger = (HTMLElement) row.querySelector("#propose-release");
            trigger.setAttribute("disabled", "");
            target.setAttribute("disabled", "");
            status.removeAttribute("hidden");
            status.textContent = Labels.t("releases.proposing", "컴패니언이 초안을 작성하고 있습니다.");
            Releases.currentGateway.proposeRelease(str(planners, repo), repo, "", fieldValue(version), fieldValue(date), scope.get(), raw -> {
                if (!panel.isConnected) return;
                if (!fixedRepo) target.removeAttribute("disabled");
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
                stepItems.clear();
                stageIds.clear();
                bindings.clear();
                coverage.clear();
                String defSt = defaultStage();
                for (String line : str(draft, "steps").split("\n")) {
                    String clean = line.trim();
                    if (!clean.isEmpty()) {
                        stepItems.add(clean);
                        stageIds.add(defSt);
                    }
                }
                for (com.google.gwt.json.client.JSONValue binding : values(draft, "bindings"))
                    bindings.add(binding.isString() == null ? "" : binding.isString().stringValue());
                review = obj(draft,"review");
                for (com.google.gwt.json.client.JSONValue v : values(draft,"covers"))
                    coverage.add(v.isString().stringValue());
                renderSteps();
                if (!stepItems.isEmpty()) {
                    stepsWrap.removeAttribute("hidden");
                }
                if (onDraftApplied != null) {
                    onDraftApplied.run();
                }
                status.textContent = Labels.t("releases.reviewDraft", "제안된 단계와 설정을 검토한 뒤 릴리즈 계획을 등록하세요.");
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
            stepItems.clear();
            stageIds.clear();
            bindings.clear();
            coverage.clear();
            review = null;
            renderSteps();

            if (!repo.isEmpty() && !hasAgent) {
                status.textContent = Labels.t("releases.noPlanner", "계획을 제안받으려면 이 저장소에 내부 에이전트를 배정하세요.");
                status.removeAttribute("hidden");
            } else {
                status.setAttribute("hidden", "");
            }
        });
    }

    private List<String> availableStages() {
        List<String> list = stagesSupplier == null ? null : stagesSupplier.get();
        return list == null ? Collections.emptyList() : list;
    }

    private String defaultStage() {
        List<String> list = availableStages();
        return list.isEmpty() ? "" : list.get(0);
    }

    private HTMLElement buildStageSelect(String currentValue) {
        List<String> list = availableStages();
        if (list.isEmpty()) return null;
        HTMLElement sel = (HTMLElement) elemental2.dom.DomGlobal.document.createElement("md-outlined-select");
        sel.className = "rel-step-stage";
        String stageLbl = Labels.t("releases.prop.stageAria", "소속 스테이지");
        sel.setAttribute("label", stageLbl);
        sel.setAttribute("aria-label", stageLbl);
        for (String sid : list) {
            MilestoneDetailModal.mdSelectOption(sel, sid, sid, sid.equals(currentValue));
        }
        MilestoneDetailModal.mdSelectOption(sel, "", Labels.t("releases.prop.stageGlobal", "공통 (전체)"), currentValue == null || currentValue.isEmpty());
        return sel;
    }

    private void syncHiddenField() {
        setFieldValue(stepsHidden, String.join("\n", stepItems));
    }

    private void renderSteps() {
        syncHiddenField();
        stepsList.textContent = "";
        for (int i = 0; i < stepItems.size(); i++) {
            final int idx = i;
            HTMLElement itemRow = add(stepsList, "div", "");
            itemRow.className = "rel-step-row";
            add(itemRow, "span", String.valueOf(i + 1)).className = "rel-step-num";
            while (stageIds.size() <= i) stageIds.add(defaultStage());
            HTMLElement stSel = buildStageSelect(stageIds.get(i));
            if (stSel != null) {
                stSel.addEventListener("change", evt -> {
                    if (idx >= 0 && idx < stageIds.size()) stageIds.set(idx, fieldValue(stSel).trim());
                });
                itemRow.appendChild(stSel);
            }
            HTMLElement inp = MilestoneDetailModal.mdTextField(itemRow, "", "", stepItems.get(i), "text", "rel-step-input", false);
            inp.addEventListener("input", evt -> {
                if (idx >= 0 && idx < stepItems.size()) {
                    stepItems.set(idx, fieldValue(inp));
                    syncHiddenField();
                }
            });
            while (coverage.size() <= i) coverage.add("");
            String covLbl = Labels.t("releases.covers", "검증 대상");
            HTMLElement covered = MilestoneDetailModal.mdTextField(itemRow, "", covLbl, coverage.get(i), "text", "rel-step-meta-input", false);
            covered.addEventListener("input", e -> coverage.set(idx, fieldValue(covered)));
            while (bindings.size() <= i) bindings.add("");
            String bindLbl = Labels.t("releases.testBinding", "자동 검증 항목 ID (선택)");
            HTMLElement binding = MilestoneDetailModal.mdTextField(itemRow, "", bindLbl, bindings.get(i), "text", "rel-step-meta-input", false);
            binding.addEventListener("input", e -> bindings.set(idx, fieldValue(binding).trim()));
            HTMLElement delBtn = add(itemRow, "md-icon-button", "");
            delBtn.className = "rel-step-del";
            delBtn.setAttribute("aria-label", Labels.t("releases.prop.deleteStepAria", "단계 삭제"));
            Icons.inline(delBtn, Icons.TRASH_CAN);
            delBtn.addEventListener("click", evt -> {
                if (idx >= 0 && idx < stepItems.size()) {
                    stepItems.remove(idx);
                    if (idx < stageIds.size()) stageIds.remove(idx);
                    if (idx < bindings.size()) bindings.remove(idx);
                    if (idx < coverage.size()) coverage.remove(idx);
                    renderSteps();
                }
            });
        }
    }

    boolean hasReview() { return review != null; }

    void onRepoChange(String initial, java.util.function.Consumer<String> changed) {
        if (!initial.isEmpty()) setFieldValue(target, initial);
        target.addEventListener("change", evt -> changed.accept(fieldValue(target).trim()));
    }

    void selectRepo(String repo) {
        fixedRepo = true;
        target.setAttribute("disabled", "");
        setFieldValue(target, repo);
        HTMLElement button = (HTMLElement) target.parentElement.querySelector("#propose-release");
        if (!str(planners,repo).isEmpty()) button.removeAttribute("disabled");
    }

    void addTo(JSONObject body) {
        if (target == null) return;
        String repo = fieldValue(target);
        if (!repo.isEmpty()) body.put("target_repo_id", new JSONString(repo));
        JSONArray schedule = new JSONArray();
        List<String> lines = new ArrayList<>();
        if (!stepItems.isEmpty()) {
            lines.addAll(stepItems);
        } else {
            for (String line : fieldValue(stepsHidden).split("\n")) {
                if (!line.trim().isEmpty()) lines.add(line.trim());
            }
        }
        if (review != null) body.put("test_plan_review",review);
        for (int i = 0; i < lines.size(); i++) {
            String line = lines.get(i);
            if (line.trim().isEmpty()) continue;
            JSONObject item = new JSONObject();
            item.put("milestone_id", new JSONString("step-" + (schedule.size() + 1)));
            if (i < stageIds.size() && !stageIds.get(i).isEmpty()) {
                item.put("stage_id", new JSONString(stageIds.get(i)));
            }
            item.put("title", new JSONString(line.trim()));
            if (i < bindings.size() && !bindings.get(i).isEmpty()) item.put("verify_with",new JSONString(bindings.get(i)));
            JSONArray ids = new JSONArray();
            if (i < coverage.size()) for (String id : coverage.get(i).split(",")) {
                if (!id.trim().isEmpty()) ids.set(ids.size(),new JSONString(id.trim()));
            }
            item.put("covers",ids);
            if (planners != null && !repo.isEmpty()) item.put("owner_seat", new JSONString(str(planners, repo)));
            item.put("planned_date", new JSONString(fieldValue(date)));
            item.put("status", new JSONString("pending"));
            schedule.set(schedule.size(), item);
        }
        if (schedule.size() > 0) body.put("test_schedule", schedule);
    }
}
