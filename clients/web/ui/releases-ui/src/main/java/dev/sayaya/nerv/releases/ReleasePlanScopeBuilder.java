package dev.sayaya.nerv.releases;

import com.google.gwt.json.client.JSONObject;
import dev.sayaya.nerv.bridge.CaseState;
import dev.sayaya.nerv.components.Labels;
import dev.sayaya.nerv.components.Icons;
import elemental2.dom.DomGlobal;
import elemental2.dom.HTMLElement;

import java.util.ArrayList;
import java.util.LinkedHashMap;
import java.util.List;
import java.util.Map;

import static dev.sayaya.nerv.components.View.action;
import static dev.sayaya.nerv.components.View.add;
import static dev.sayaya.nerv.components.View.fieldValue;
import static dev.sayaya.nerv.components.View.setFieldValue;
import static dev.sayaya.nerv.components.View.str;

/**
 * Builds the repository-locked case picker and one-off manual verification gate rows
 * inside {@link ReleasePlanForm}.
 */
final class ReleasePlanScopeBuilder {
    private ReleasePlanScopeBuilder() {}

    static void renderCasePicker(
            HTMLElement panel,
            Releases host,
            List<JSONObject> selectableCases,
            Map<String, JSONObject> caseById,
            String stageLockedRepo,
            List<JSONObject> issues
    ) {
        if (selectableCases.isEmpty()) {
            return;
        }
        // Explicit selection replaces any typed case list. Recompute only the
        // suggested issues, preserving edits (including a deliberately empty list).
        Runnable syncScope = () -> {
            host.draftCasesCsv = host.selectedCases.isEmpty() ? "" : null;
            HTMLElement casesInput = (HTMLElement) DomGlobal.document.getElementById("new-rel-cases");
            if (casesInput != null) setFieldValue(casesInput, String.join(", ", host.selectedCases));
            HTMLElement issuesInput = (HTMLElement) DomGlobal.document.getElementById("new-rel-issues");
            if (issuesInput != null && host.draftIssuesCsv == null && host.editingReleaseId.isEmpty()) {
                setFieldValue(issuesInput, String.join(", ", ReleasePlanForm.linkedIssueIds(issues, host.selectedCases)));
            }
        };
        HTMLElement pickerWrap = add(panel, "div", "");
        pickerWrap.className = "rel-case-picker";
        HTMLElement pickerHead = add(pickerWrap, "div", "");
        pickerHead.className = "rel-case-picker-head";
        add(pickerHead, "span", Labels.t("releases.s101", "포함할 케이스 선택 (같은 저장소만 묶을 수 있습니다)")).className = "rel-picker-label";

        final String defaultRepoBucket = Labels.t("releases.plan.repoDefault", "(기본)");
        Map<String, List<String>> byRepo = new LinkedHashMap<>();
        for (JSONObject c : selectableCases) {
            String r = str(c, "repo_id").trim();
            String key = r.isEmpty() ? defaultRepoBucket : r;
            byRepo.computeIfAbsent(key, k -> new ArrayList<>()).add(str(c, "case_id"));
        }
        final String lockedStageRepoFinal = stageLockedRepo;
        final String effectiveRepoLock = !lockedStageRepoFinal.isEmpty() ? lockedStageRepoFinal : host.selectedRepo;
        HTMLElement quickBtns = add(pickerHead, "div", "");
        quickBtns.className = "rel-picker-actions";
        for (Map.Entry<String, List<String>> entry : byRepo.entrySet()) {
            final String repoKey = entry.getKey();
            final List<String> repoCaseIds = entry.getValue();
            if (!lockedStageRepoFinal.isEmpty() && !defaultRepoBucket.equals(repoKey) && !lockedStageRepoFinal.equals(repoKey)) {
                continue;
            }
            action(quickBtns, Labels.t("releases.plan.repoSelectAll", "{0} 전체 ({1})", repoKey, repoCaseIds.size()), () -> {
                host.selectedCases.clear();
                host.selectedCases.addAll(repoCaseIds);
                if (!lockedStageRepoFinal.isEmpty()) {
                    host.selectedRepo = lockedStageRepoFinal;
                } else {
                    host.recomputeSelectedRepo(caseById);
                }
                host.planOpen = true;
                syncScope.run();
                if (!host.lastSource.isEmpty()) host.render(host.lastSource, host.lastDetail);
            }, false);
        }
        if (!host.selectedCases.isEmpty()) {
            action(quickBtns, Labels.t("releases.s102", "선택 해제"), () -> {
                host.selectedCases.clear();
                host.selectedRepo = lockedStageRepoFinal;
                host.planOpen = true;
                syncScope.run();
                if (!host.lastSource.isEmpty()) host.render(host.lastSource, host.lastDetail);
            }, false);
        }

        HTMLElement chipGrid = add(pickerWrap, "div", "");
        chipGrid.className = "rel-case-chips";
        for (JSONObject c : selectableCases) {
            String cid = str(c, "case_id");
            String cRepo = str(c, "repo_id").trim();
            String goal = str(c, "goal").trim();
            String state = str(c, "state");
            boolean isSel = host.selectedCases.contains(cid);
            boolean disabled = !effectiveRepoLock.isEmpty() && !cRepo.isEmpty() && !effectiveRepoLock.equals(cRepo);

            HTMLElement chip = add(chipGrid, "button", "");
            chip.setAttribute("type", "button");
            chip.setAttribute("data-case-id", cid);
            chip.className = "rel-case-chip" + (isSel ? " is-selected" : "") + (disabled ? " is-disabled" : "");
            if (disabled) {
                chip.setAttribute("disabled", "disabled");
                chip.setAttribute("title", !lockedStageRepoFinal.isEmpty()
                        ? Labels.t("releases.plan.stageRepoLockHint", "선택한 배포 스테이지 저장소({0})와 같은 저장소의 케이스만 포함할 수 있습니다", lockedStageRepoFinal)
                        : Labels.t("releases.plan.caseRepoLockHint", "선택한 케이스({0})와 같은 저장소만 함께 묶을 수 있습니다", effectiveRepoLock));
            }
            add(chip, "span", isSel ? "✓" : "○").className = "rel-case-chip-check";
            add(chip, "strong", cid);
            if (!cRepo.isEmpty()) {
                HTMLElement rb = add(chip, "span", cRepo);
                rb.className = "badge neutral";
            }
            if (CaseState.fromWire(state).isTerminal()) {
                HTMLElement sb = add(chip, "span", Labels.t("releases.plan.caseDoneShort", "완료"));
                sb.className = "badge done";
            }
            String shortGoal = goal.length() > 36 ? goal.substring(0, 36) + "..." : goal;
            add(chip, "span", shortGoal).className = "rel-case-chip-goal";
            chip.addEventListener("click", evt -> {
                host.planOpen = true;
                host.toggleCaseSelection(cid, caseById);
                syncScope.run();
            });
        }
    }

    static List<String> renderCustomManualGates(
            HTMLElement panel,
            Releases host,
            JSONObject editingRel,
            String initDate
    ) {
        HTMLElement customGatesBox = add(panel, "div", "");
        customGatesBox.className = "rel-custom-gates";
        HTMLElement cgHead = add(customGatesBox, "div", "");
        cgHead.className = "rel-custom-gates-head";
        add(cgHead, "strong", Labels.t("releases.plan.extraManualGates", "추가 수동 검증 항목 (선택)"));
        HTMLElement cgRows = add(customGatesBox, "div", "");
        cgRows.className = "rel-custom-gates-rows";
        List<String> availStages = new ArrayList<>();
        if (!host.selectedTargetIds.isEmpty()) {
            availStages.addAll(host.selectedTargetIds);
        } else if (!host.selectedProjectId.isEmpty()) {
            availStages.add(host.selectedProjectId);
        } else if (editingRel != null) {
            availStages.addAll(host.strings(editingRel, "target_ids"));
            if (availStages.isEmpty() && !str(editingRel, "project_id").isEmpty()) availStages.add(str(editingRel, "project_id"));
        }
        Runnable[] rebuildCustomGates = new Runnable[1];
        rebuildCustomGates[0] = () -> {
            cgRows.innerHTML = "";
            for (int ci = 0; ci < host.customPlanGates.size(); ci++) {
                final int idx = ci;
                ReleasePlanForm.CustomGateDraft g = host.customPlanGates.get(ci);
                if (g.stageId.isEmpty() && !availStages.isEmpty()) g.stageId = availStages.get(0);
                HTMLElement row = add(cgRows, "div", "");
                row.className = "rel-custom-gate-row";
                HTMLElement top = add(row, "div", "");
                top.className = "rel-custom-gate-top";
                if (!availStages.isEmpty()) {
                    HTMLElement stSel = add(top, "md-outlined-select", "");
                    stSel.setAttribute("label", Labels.t("releases.plan.stageLabel", "스테이지"));
                    for (String sid : availStages) {
                        HTMLElement opt = add(stSel, "md-select-option", "");
                        opt.setAttribute("value", sid);
                        if (sid.equals(g.stageId)) opt.setAttribute("selected", "");
                        add(opt, "div", sid).setAttribute("slot", "headline");
                    }
                    setFieldValue(stSel, g.stageId);
                    stSel.addEventListener("change", e -> g.stageId = fieldValue(stSel).trim());
                }
                HTMLElement ttlEl = ReleasePlanForm.relTextField(top, "", Labels.t("releases.proj.msTitle", "검증 항목 이름"),
                        Labels.t("releases.plan.manualTitlePlaceholder", "예: DB 마이그레이션 백업 확인"), Icons.CIRCLE_CHECK_SOLID);
                if (!g.title.isEmpty()) setFieldValue(ttlEl, g.title);
                ttlEl.addEventListener("input", e -> g.title = fieldValue(ttlEl).trim());
                HTMLElement ownEl = ReleasePlanForm.relTextField(top, "", Labels.t("releases.plan.ownerOptional", "담당자 (선택)"),
                        Labels.t("releases.plan.ownerPlaceholder", "이름 또는 에이전트"), Icons.USERS);
                if (!g.owner.isEmpty()) setFieldValue(ownEl, g.owner);
                ownEl.addEventListener("input", e -> g.owner = fieldValue(ownEl).trim());
                HTMLElement lblEl = ReleasePlanForm.relTextField(top, "", Labels.t("releases.plan.labelsCsv", "라벨 (쉼표 구분)"),
                        Labels.t("releases.plan.labelsPlaceholder", "보안, DB, QA"), Icons.SHIELD_CHECK);
                if (!g.labelsCsv.isEmpty()) setFieldValue(lblEl, g.labelsCsv);
                lblEl.addEventListener("input", e -> g.labelsCsv = fieldValue(lblEl).trim());
                HTMLElement dueEl = ReleasePlanForm.relTextField(top, "", Labels.t("releases.plan.dueDateLabel", "마감일 (YYYY-MM-DD)"), initDate, Icons.CLOCK);
                if (!g.dueDate.isEmpty()) setFieldValue(dueEl, g.dueDate);
                dueEl.addEventListener("input", e -> g.dueDate = fieldValue(dueEl).trim());
                action(top, Labels.t("releases.plan.deleteGate", "삭제"), () -> {
                    host.customPlanGates.remove(idx);
                    rebuildCustomGates[0].run();
                }, false);

                HTMLElement chkEl = (HTMLElement) DomGlobal.document.createElement("md-outlined-text-field");
                chkEl.setAttribute("type", "textarea");
                chkEl.setAttribute("rows", "2");
                chkEl.setAttribute("label", Labels.t("releases.plan.checklistLabel", "체크리스트 (줄바꿈으로 구분, 선택)"));
                chkEl.setAttribute("placeholder", Labels.t("releases.plan.checklistPlaceholder", "스냅샷 백업 완료 확인\n롤백 스크립트 리허설"));
                chkEl.className = "form-span-full";
                row.appendChild(chkEl);
                if (!g.checklistText.isEmpty()) setFieldValue(chkEl, g.checklistText);
                chkEl.addEventListener("input", e -> g.checklistText = fieldValue(chkEl));
            }
        };
        action(cgHead, Labels.t("releases.plan.addManualGate", "+ 수동 검증 항목 추가"), () -> {
            ReleasePlanForm.CustomGateDraft g = new ReleasePlanForm.CustomGateDraft();
            if (!availStages.isEmpty()) g.stageId = availStages.get(0);
            host.customPlanGates.add(g);
            rebuildCustomGates[0].run();
        }, false);
        rebuildCustomGates[0].run();
        return availStages;
    }
}
