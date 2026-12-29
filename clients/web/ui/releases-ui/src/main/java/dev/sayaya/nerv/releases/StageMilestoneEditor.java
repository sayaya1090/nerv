package dev.sayaya.nerv.releases;

import com.google.gwt.json.client.JSONArray;
import com.google.gwt.json.client.JSONObject;
import com.google.gwt.json.client.JSONParser;
import com.google.gwt.json.client.JSONValue;
import dev.sayaya.nerv.bridge.MilestoneMode;
import dev.sayaya.nerv.components.Icons;
import dev.sayaya.nerv.components.Labels;
import dev.sayaya.nerv.components.SubscriptionBag;
import dev.sayaya.rx.Observable;
import dev.sayaya.rx.subject.BehaviorSubject;
import elemental2.dom.HTMLElement;
import elemental2.dom.KeyboardEvent;

import java.util.ArrayList;
import java.util.Arrays;
import java.util.LinkedHashSet;
import java.util.List;
import java.util.Set;

import static dev.sayaya.nerv.components.View.*;
import static dev.sayaya.nerv.releases.ReleaseProjects.*;
import static dev.sayaya.nerv.releases.ReleaseStageForm.*;

/**
 * Extracted milestone card editor (CI/Script/Agent fields, Trello-style labels,
 * checklist template, attachments, and nerv-guide-fill JSON binding) for ReleaseStageForm.
 */
final class StageMilestoneEditor {
    private StageMilestoneEditor() {}

    static void renderMilestoneCards(
            HTMLElement inlineRows,
            List<MilestoneDraft> drafts,
            List<String> detectedWorkflows,
            List<String> verifiers, JSONObject seatNames,
            Runnable onRebuild,
            Runnable onSummaryChanged) {
        inlineRows.innerHTML = "";
        for (int i = 0; i < drafts.size(); i++) {
            renderMilestoneCard(inlineRows, drafts, i, detectedWorkflows, verifiers, seatNames, onRebuild, onSummaryChanged);
        }
        onSummaryChanged.run();
    }

    private static void renderMilestoneCard(
            HTMLElement inlineRows,
            List<MilestoneDraft> drafts,
            int idx,
            List<String> detectedWorkflows,
            List<String> verifiers, JSONObject seatNames,
            Runnable onRebuild,
            Runnable onSummaryChanged) {
        MilestoneDraft m = drafts.get(idx);
        HTMLElement row = add(inlineRows, "div", "");
        row.className = "proj-ms-card";
        String cardMilestoneId = (m.id == null || m.id.trim().isEmpty()) ? ("ms-" + (idx + 1)) : m.id.trim();
        row.setAttribute("data-milestone-id", cardMilestoneId);

        HTMLElement top = add(row, "div", "");
        top.className = "proj-ms-card-top";
        HTMLElement mTitleEl = textField(top, "", Labels.t("releases.proj.msTitle", "검증 항목 이름"),
                Labels.t("releases.proj.msTitlePlaceholder", "예: 크로스 플랫폼 E2E"), m.title);
        mTitleEl.setAttribute("data-ms-field", "title");
        mTitleEl.addEventListener("input", e -> m.title = fieldValue(mTitleEl).trim());

        HTMLElement mModeEl = selectField(top, "", Labels.t("releases.proj.msMode", "방식"),
                m.mode, Arrays.asList("ci_auto", "script", "agent_auto", "manual"), false);
        mModeEl.setAttribute("data-ms-field", "mode");

        HTMLElement rmBtn = action(top, Labels.t("releases.proj.msRemove", "삭제"), () -> {
            drafts.remove(idx);
            onRebuild.run();
            onSummaryChanged.run();
        }, false);
        rmBtn.classList.add("proj-ms-remove");
        rmBtn.setAttribute("data-ms-field", "remove");

        HTMLElement sub = renderCiFields(row, m, detectedWorkflows);
        HTMLElement scriptSub = renderScriptFields(row, m);

        // Trello-style Labels, Checklist, and Attachments template (available for BOTH manual & CI-auto gates)
        HTMLElement trelloBox = add(row, "div", "");
        trelloBox.className = "proj-ms-trello";
        renderLabelsEditor(trelloBox, m);
        renderChecklistEditor(trelloBox, m);
        renderAttachmentsEditor(trelloBox, m);

        HTMLElement agentSub = add(row, "div", "");
        agentSub.className = "proj-ms-card-sub";
        boolean stale = !m.ownerSeat.isEmpty() && !verifiers.contains(m.ownerSeat);
        HTMLElement executor = selectField(agentSub, "", Labels.t("releases.proj.verifier", "실행 컴패니언 (선택)"),
                stale ? "" : m.ownerSeat, verifiers, true, seatNames);
        executor.setAttribute("data-ms-field", "owner_seat");
        HTMLElement warning = add(agentSub, "small", "");
        if (stale) {
            warning.setAttribute("role", "alert");
            warning.textContent = m.ownerSeat + " · " + Labels.t("releases.proj.verifierUnavailable",
                    "삭제되었거나 현재 범위에서 검증할 수 없습니다. 실행자를 다시 지정하거나 자동 선택으로 변경하세요.");
            action(warning, Labels.t("releases.proj.autoVerifier", "자동 선택"), () -> {
                m.ownerSeat = "";
                onRebuild.run();
            }, false);
        }
        executor.addEventListener("change", e -> {
            m.ownerSeat = fieldValue(executor).trim();
            warning.innerHTML = "";
        });
        HTMLElement hint = add(agentSub, "p", Labels.t("releases.proj.agentAutoHint",
                "스테이지 진입 시 컴패니언(미지정 시 교차 검증 시트)로 읽기 전용 검증 케이스가 자동 생성·실행되며, 체크리스트 통과 시 자동 아카이브됩니다."));
        hint.className = "proj-agent-auto-hint";
        if ("out-of-band-deploy".equals(cardMilestoneId)) {
            HTMLElement policy = selectField(agentSub, "", Labels.t("releases.proj.drillPolicy", "독립 배포 증빙 정책"),
                    m.testKind.isEmpty() ? "pages" : m.testKind, Arrays.asList("pages", "git_push", "recovery_only"), false);
            policy.setAttribute("data-ms-field", "test_kind");
            HTMLElement explanation = add(agentSub, "p", "");
            Runnable describe = () -> explanation.textContent = "recovery_only".equals(m.testKind)
                    ? MilestoneKanban.recoveryLabel()
                    : Labels.t("releases.proj.publicationPolicy", "프로젝트 게시 증빙 필요 · offline_call은 후보별 관리자 승인 필요");
            describe.run();
            policy.addEventListener("change", e -> {
                m.testKind = fieldValue(policy).trim();
                describe.run();
            });
        }

        BehaviorSubject<String> rowMode$ = BehaviorSubject.behavior(m.mode);
        SubscriptionBag rowBag = SubscriptionBag.forCurrentPage();
        rowBag.add(rowMode$.subscribe(mode -> {
            m.mode = mode == null ? "" : mode;
            boolean auto = MilestoneMode.CI_AUTO.matches(m.mode);
            boolean isScript = MilestoneMode.SCRIPT.matches(m.mode);
            boolean isAgentAuto = MilestoneMode.AGENT_AUTO.matches(m.mode);
            sub.style.setProperty("display", auto ? "" : "none");
            scriptSub.style.setProperty("display", isScript ? "" : "none");
            agentSub.style.setProperty("display", isAgentAuto ? "" : "none");
        }));
        rowBag.add(Observable.fromEvent(mModeEl, "change").subscribe(e -> rowMode$.next(fieldValue(mModeEl).trim())));
    }

    private static HTMLElement renderScriptFields(HTMLElement row, MilestoneDraft m) {
        HTMLElement scriptSub = add(row, "div", "");
        scriptSub.className = "proj-ms-card-sub";
        HTMLElement scriptRow = add(scriptSub, "div", "");
        scriptRow.className = "proj-ms-meta-3col form-span-full";
        HTMLElement mScriptEl = textField(scriptRow, "", Labels.t("releases.proj.msScript", "로컬 스크립트 경로 (저장소 상대)"), "scripts/deploy.sh", m.script);
        mScriptEl.addEventListener("input", e -> m.script = fieldValue(mScriptEl).trim());
        HTMLElement mScriptArgsEl = textField(scriptRow, "", Labels.t("releases.proj.msScriptArgs", "스크립트 인자 (쉼표 구분, 선택)"), "--env, staging", m.scriptArgsCsv);
        mScriptArgsEl.addEventListener("input", e -> m.scriptArgsCsv = fieldValue(mScriptArgsEl).trim());
        HTMLElement mDetachedEl = selectField(scriptRow, "", Labels.t("releases.proj.msDetached", "실행 방식"), m.detached ? "detached" : "sync",
                Arrays.asList("sync", "detached"), false);
        mDetachedEl.addEventListener("change", e -> m.detached = "detached".equals(fieldValue(mDetachedEl).trim()));
        return scriptSub;
    }

    private static HTMLElement renderCiFields(HTMLElement row, MilestoneDraft m, List<String> detectedWorkflows) {
        HTMLElement sub = add(row, "div", "");
        sub.className = "proj-ms-card-sub";

        HTMLElement wfWrap = add(sub, "div", "");
        wfWrap.className = "proj-field-with-chips form-span-full";
        HTMLElement mWfEl = textField(wfWrap, "", Labels.t("releases.proj.msWorkflow", "CI 워크플로"), "ci.yml", m.workflow);
        mWfEl.setAttribute("data-ms-field", "workflow");
        mWfEl.addEventListener("input", e -> m.workflow = fieldValue(mWfEl).trim());
        if (!detectedWorkflows.isEmpty()) {
            HTMLElement wfChips = add(wfWrap, "div", "");
            wfChips.className = "proj-mini-chips";
            for (String wf : detectedWorkflows) {
                miniChip(wfChips, wf, () -> {
                    m.workflow = wf;
                    setFieldValue(mWfEl, wf);
                });
            }
        }

        HTMLElement ciMetaRow = add(sub, "div", "");
        ciMetaRow.className = "proj-ms-meta-3col form-span-full";
        HTMLElement trigger = selectField(ciMetaRow, "", Labels.t("releases.testTrigger", "CI 실행 방식"), m.trigger,
                Arrays.asList("observe", "dispatch"), false);
        trigger.addEventListener("change", e -> m.trigger = fieldValue(trigger));
        HTMLElement env = textField(ciMetaRow, "", Labels.t("releases.testEnvironment", "테스트 환경"), "staging-eu", m.environment);
        env.addEventListener("input", e -> m.environment = fieldValue(env).trim());
        HTMLElement kind = textField(ciMetaRow, "", Labels.t("releases.testKind", "테스트 종류 (선택)"), "", m.testKind);
        kind.addEventListener("input", e -> m.testKind = fieldValue(kind).trim());

        HTMLElement inputsWrap = add(sub, "div", "");
        inputsWrap.className = "proj-field-with-chips form-span-full";
        HTMLElement mInputsEl = textField(inputsWrap, "", Labels.t("releases.proj.msWorkflowInputs", "CI 워크플로 파라미터 (key=value, 상수 또는 {변수명})"),
                "version={version}, stage={stage_id}, sha={short_sha}, dry_run=false", m.workflowInputsCsv);
        mInputsEl.addEventListener("input", e -> m.workflowInputsCsv = fieldValue(mInputsEl).trim());
        HTMLElement varChips = add(inputsWrap, "div", "");
        varChips.className = "proj-mini-chips";
        String[] predefinedVars = new String[]{
                "version", "candidate_sha", "short_sha", "stage_id", "environment",
                "branch", "release_id", "previous_tag", "strategy", "gate_id"
        };
        for (String vName : predefinedVars) {
            miniChip(varChips, "{" + vName + "}", () -> {
                String cur = fieldValue(mInputsEl);
                String trimmed = cur == null ? "" : cur.trim();
                String next;
                if (trimmed.isEmpty()) {
                    next = vName + "={" + vName + "}";
                } else if (trimmed.endsWith("=") || trimmed.endsWith("-") || trimmed.endsWith("_") || trimmed.endsWith("/")) {
                    next = cur + "{" + vName + "}";
                } else if (trimmed.endsWith(",")) {
                    next = trimmed + " " + vName + "={" + vName + "}";
                } else {
                    next = trimmed + ", " + vName + "={" + vName + "}";
                }
                m.workflowInputsCsv = next;
                setFieldValue(mInputsEl, next);
            });
        }

        HTMLElement platWrap = add(sub, "div", "");
        platWrap.className = "proj-field-with-chips";
        HTMLElement mPlatEl = textField(platWrap, "", Labels.t("releases.proj.msPlatforms", "플랫폼 매핑 (선택, os=job)"), "linux=e2e-linux, macos=e2e-macos", m.platformsCsv);
        mPlatEl.addEventListener("input", e -> m.platformsCsv = fieldValue(mPlatEl).trim());
        HTMLElement report = textField(sub, "", Labels.t("releases.reportPath", "테스트 보고서 경로 (선택)"), "results.json", m.report);
        report.addEventListener("input", e -> m.report = fieldValue(report).trim());
        HTMLElement pubArt = textField(sub, "", Labels.t("releases.proj.publishArtifactLabel", "산출물 자동 수집 (CI 아티팩트, 선택)"), "release-notes:release-notes.md", m.publishArtifact);
        pubArt.addEventListener("input", e -> m.publishArtifact = fieldValue(pubArt).trim());

        HTMLElement rulesBox = add(sub, "div", "");
        rulesBox.className = "proj-rules-box form-span-full";
        HTMLElement rules = add(rulesBox, "div", "");
        rules.className = "proj-rules-list";
        for (JSONObject rule : m.required) renderTestRule(rules, m, rule);
        HTMLElement rulesAct = add(rulesBox, "div", "");
        rulesAct.className = "proj-rules-actions";
        textActionWithIcon(rulesAct, Labels.t("releases.addRequiredTest", "필수 테스트 규칙 추가"), () -> {
            JSONObject rule = new JSONObject();
            m.required.add(rule);
            renderTestRule(rules, m, rule);
        }, Icons.PLUS);
        return sub;
    }

    private static void renderLabelsEditor(HTMLElement trelloBox, MilestoneDraft m) {
        HTMLElement lblSection = add(trelloBox, "div", "");
        lblSection.className = "proj-trello-sec";
        add(lblSection, "span", Labels.t("releases.proj.labelsTitle", "라벨")).className = "proj-trello-k";
        HTMLElement lblRow = add(lblSection, "div", "");
        lblRow.className = "ms-modal-labels";
        Runnable[] rebuildLbls = new Runnable[1];
        rebuildLbls[0] = () -> {
            lblRow.innerHTML = "";
            HTMLElement chipSet = add(lblRow, "md-chip-set", "");
            chipSet.className = "ms-modal-label-chips";
            Set<String> choices = new LinkedHashSet<>(Arrays.asList(
                    Labels.t("releases.label.security", "보안"),
                    "QA",
                    "DB",
                    Labels.t("releases.label.perf", "성능"),
                    Labels.t("releases.label.infra", "인프라"),
                    Labels.t("releases.label.urgent", "긴급")
            ));
            choices.addAll(m.labels);
            for (String c : choices) {
                boolean on = m.labels.contains(c);
                HTMLElement chip = add(chipSet, "md-filter-chip", "");
                chip.setAttribute("label", c);
                chip.className = "ms-label-chip " + labelColorClass(c) + (on ? " is-active" : " is-inactive");
                if (on) {
                    jsinterop.base.Js.asPropertyMap(chip).set("selected", true);
                    chip.setAttribute("selected", "");
                }
                chip.addEventListener("click", evt -> {
                    if (m.labels.contains(c)) m.labels.remove(c);
                    else m.labels.add(c);
                    rebuildLbls[0].run();
                });
            }
            HTMLElement customIn = MilestoneDetailModal.mdTextField(
                    lblRow,
                    "",
                    Labels.t("releases.ms.shortLabelPlaceholder", "+ 라벨 (Enter)"),
                    "",
                    "text",
                    "ms-chk-add ms-label-custom-in",
                    false
            );
            customIn.addEventListener("keydown", evt -> {
                KeyboardEvent ke = (KeyboardEvent) evt;
                if ("Enter".equals(ke.key)) {
                    ke.preventDefault();
                    String v = fieldValue(customIn).trim();
                    if (!v.isEmpty()) {
                        m.labels.add(v);
                        rebuildLbls[0].run();
                    }
                }
            });
        };
        rebuildLbls[0].run();
    }

    private static void renderChecklistEditor(HTMLElement trelloBox, MilestoneDraft m) {
        HTMLElement chkSection = add(trelloBox, "div", "");
        chkSection.className = "proj-trello-sec";
        HTMLElement chkListWrap = add(chkSection, "div", "");
        chkListWrap.className = "ms-checklist";
        chkListWrap.setAttribute("data-ms-field", "checklist");
        chkListWrap.setAttribute("data-guide-json", "true");
        Runnable[] rebuildChk = new Runnable[1];
        chkListWrap.addEventListener("nerv-guide-fill", evt -> {
            String rawChk = chkListWrap.getAttribute("data-guide-value");
            if (rawChk == null) return;
            String trimmedChk = rawChk.trim();
            List<String> nextItems = new ArrayList<>();
            if (trimmedChk.startsWith("[")) {
                try {
                    JSONValue parsedChk = JSONParser.parseStrict(trimmedChk);
                    if (parsedChk != null && parsedChk.isArray() != null) {
                        JSONArray ca = parsedChk.isArray();
                        for (int ci = 0; ci < ca.size(); ci++) {
                            JSONValue cv = ca.get(ci);
                            if (cv != null && cv.isString() != null && !cv.isString().stringValue().trim().isEmpty()) {
                                nextItems.add(cv.isString().stringValue().trim());
                            }
                        }
                    }
                } catch (Exception ignored) { /* fallback below */ }
            } else if (!trimmedChk.isEmpty()) {
                for (String line : trimmedChk.split("\n")) {
                    String itemTxt = line.trim();
                    if (!itemTxt.isEmpty()) nextItems.add(itemTxt);
                }
            }
            m.checklist.clear();
            m.checklist.addAll(nextItems);
            if (rebuildChk[0] != null) rebuildChk[0].run();
        });
        rebuildChk[0] = () -> {
            chkListWrap.innerHTML = "";
            HTMLElement ch = add(chkListWrap, "div", "");
            ch.className = "ms-chk-head";
            add(ch, "span", Labels.t("releases.proj.checklistTemplate", "체크리스트 템플릿")).className = "ms-chk-title";
            if (!m.checklist.isEmpty()) {
                add(ch, "span", Labels.t("releases.proj.itemCount", "{0}개", m.checklist.size())).className = "ms-chk-ratio";
            }
            if (!m.checklist.isEmpty()) {
                HTMLElement list = add(chkListWrap, "div", "");
                list.className = "ms-chk-list";
                for (int ci = 0; ci < m.checklist.size(); ci++) {
                    final int cIdx = ci;
                    HTMLElement item = add(list, "div", "");
                    item.className = "ms-chk-item";
                    add(item, "span", "☐").className = "proj-chk-icon";
                    HTMLElement ed = MilestoneDetailModal.mdTextField(item, "", "", m.checklist.get(ci), "text", "proj-chk-edit", false);
                    ed.addEventListener("input", evt -> m.checklist.set(cIdx, fieldValue(ed).trim()));
                    HTMLElement del = add(item, "md-icon-button", "");
                    del.className = "ms-chk-del";
                    del.setAttribute("aria-label", Labels.t("releases.ms.deleteItem", "항목 삭제"));
                    Icons.inline(del, Icons.TRASH_CAN);
                    del.addEventListener("click", evt -> {
                        m.checklist.remove(cIdx);
                        rebuildChk[0].run();
                    });
                }
            }
            HTMLElement addIn = MilestoneDetailModal.mdTextField(
                    chkListWrap,
                    "",
                    Labels.t("releases.ms.addCheckPlaceholder", "+ 체크 항목 추가 (Enter)"),
                    "",
                    "text",
                    "ms-chk-add",
                    false
            );
            addIn.addEventListener("keydown", evt -> {
                KeyboardEvent ke = (KeyboardEvent) evt;
                if ("Enter".equals(ke.key)) {
                    ke.preventDefault();
                    String v = fieldValue(addIn).trim();
                    if (!v.isEmpty()) {
                        m.checklist.add(v);
                        rebuildChk[0].run();
                    }
                }
            });
        };
        rebuildChk[0].run();
    }

    private static void renderAttachmentsEditor(HTMLElement trelloBox, MilestoneDraft m) {
        HTMLElement attSection = add(trelloBox, "div", "");
        attSection.className = "proj-trello-sec";
        add(attSection, "span", Labels.t("releases.ms.attachmentsHint", "첨부 링크 (런북 / 대시보드)")).className = "proj-trello-k";
        HTMLElement attList = add(attSection, "div", "");
        attList.className = "ms-att-list";
        Runnable[] rebuildAtt = new Runnable[1];
        rebuildAtt[0] = () -> {
            attList.innerHTML = "";
            for (int ai = 0; ai < m.attachments.size(); ai++) {
                final int aIdx = ai;
                String[] a = m.attachments.get(ai);
                HTMLElement aRow = add(attList, "div", "");
                aRow.className = "ms-att-item";
                String u = a[1];
                String t = a[0].isEmpty() ? u : a[0];
                HTMLElement link = add(aRow, "a", "📎 " + t);
                link.setAttribute("href", u);
                link.setAttribute("target", "_blank");
                link.setAttribute("rel", "noopener noreferrer");
                HTMLElement del = add(aRow, "md-icon-button", "");
                del.className = "ms-chk-del";
                del.setAttribute("aria-label", Labels.t("releases.ms.deleteItem", "항목 삭제"));
                Icons.inline(del, Icons.TRASH_CAN);
                del.addEventListener("click", evt -> {
                    m.attachments.remove(aIdx);
                    rebuildAtt[0].run();
                });
            }
        };
        rebuildAtt[0].run();
        HTMLElement attForm = add(attSection, "div", "");
        attForm.className = "ms-att-form";
        HTMLElement attTitleIn = MilestoneDetailModal.mdTextField(attForm, "", Labels.t("releases.ms.runbookTitlePlaceholder", "제목 (예: 장애 복구 런북)"), "", "text", "ms-owner-input", false);
        HTMLElement attUrlIn = MilestoneDetailModal.mdTextField(attForm, "", "https://...", "", "url", "ms-owner-input", false);
        HTMLElement attAddBtn = add(attForm, "md-filled-tonal-button", Labels.t("releases.ms.attachBtn", "첨부"));
        attAddBtn.className = "ms-detail-open-btn";
        attAddBtn.addEventListener("click", evt -> {
            String u = fieldValue(attUrlIn).trim();
            if (!(u.startsWith("https://") || u.startsWith("http://"))) {
                attUrlIn.focus();
                return;
            }
            String t = fieldValue(attTitleIn).trim();
            m.attachments.add(new String[]{t.isEmpty() ? u : t, u});
            setFieldValue(attTitleIn, "");
            setFieldValue(attUrlIn, "");
            rebuildAtt[0].run();
        });
    }

    static void bindGuideFill(
            HTMLElement inlineRows,
            ReleaseProjects owner,
            HTMLElement msSourceSelect,
            Runnable syncSourceVisibility,
            Runnable onRebuild) {
        inlineRows.id = "proj-milestones";
        inlineRows.setAttribute("data-guide-json", "true");
        inlineRows.addEventListener("nerv-guide-fill", evt -> {
            String rawJson = inlineRows.getAttribute("data-guide-value");
            if (rawJson == null || rawJson.trim().isEmpty()) return;
            try {
                JSONValue parsed = JSONParser.parseStrict(rawJson.trim());
                boolean append = false;
                JSONArray arr = parsed.isArray();
                if (arr == null && parsed.isObject() != null) {
                    JSONObject obj = parsed.isObject();
                    if (obj.containsKey("items") && obj.get("items").isArray() != null) {
                        append = bool(obj, "append");
                        arr = obj.get("items").isArray();
                    } else {
                        arr = new JSONArray();
                        arr.set(0, obj);
                        append = true;
                    }
                }
                if (arr == null) return;
                List<MilestoneDraft> previous = new ArrayList<>(owner.draftMilestones);
                if (!append) owner.draftMilestones.clear();
                for (int i = 0; i < arr.size(); i++) {
                    JSONValue item = arr.get(i);
                    if (item == null || item.isObject() == null) continue;
                    JSONObject mo = item.isObject();
                    String mid = str(mo, "milestone_id").trim();
                    if (mid.isEmpty()) mid = str(mo, "id").trim();
                    if (mid.isEmpty()) mid = "ms-" + (owner.draftMilestones.size() + 1);
                    String title = str(mo, "title").trim();
                    if (title.isEmpty()) title = str(mo, "name").trim();
                    String wf = str(mo, "workflow").trim();
                    String sc = str(mo, "script").trim();
                    String mode = str(mo, "mode").trim();
                    if (mode.isEmpty()) mode = !wf.isEmpty() ? "ci_auto" : (!sc.isEmpty() ? "script" : "manual");
                    String platCsv = str(mo, "platforms_csv").trim();
                    if (platCsv.isEmpty()) platCsv = formatPlatformsCsv(obj(mo, "platforms"));
                    MilestoneDraft draft = new MilestoneDraft(mid, title, mode, wf, platCsv);
                    draft.ownerSeat = str(mo, "owner_seat").trim();
                    draft.script = sc;
                    draft.detached = bool(mo, "detached");
                    List<String> scArgs = strings(mo, "script_args");
                    if (!scArgs.isEmpty()) draft.scriptArgsCsv = String.join(", ", scArgs);
                    else draft.scriptArgsCsv = str(mo, "script_args").trim();
                    draft.environment = str(mo, "environment").trim();
                    draft.testKind = str(mo, "test_kind").trim();
                    if (!mo.containsKey("test_kind") && "out-of-band-deploy".equals(mid)) {
                        for (MilestoneDraft old : previous) {
                            if (mid.equals(old.id) && mode.equals(old.mode)) draft.testKind = old.testKind;
                        }
                    }
                    String trig = str(mo, "trigger").trim();
                    draft.trigger = trig.isEmpty() ? "observe" : trig;
                    String wfInputsCsv = str(mo, "workflow_inputs_csv").trim();
                    if (wfInputsCsv.isEmpty()) wfInputsCsv = formatPlatformsCsv(obj(mo, "workflow_inputs"));
                    if (wfInputsCsv.isEmpty()) wfInputsCsv = str(mo, "workflow_inputs").trim();
                    draft.workflowInputsCsv = wfInputsCsv;
                    draft.labels.addAll(strings(mo, "labels"));
                    List<String> chkList = strings(mo, "checklist");
                    if (!chkList.isEmpty()) {
                        draft.checklist.addAll(chkList);
                    } else {
                        String rawChk = str(mo, "checklist").trim();
                        if (!rawChk.isEmpty()) {
                            for (String ln : rawChk.split("\\r?\\n")) {
                                if (!ln.trim().isEmpty()) draft.checklist.add(ln.trim());
                            }
                        }
                    }
                    for (JSONObject a : objects(mo, "attachments")) {
                        String u = str(a, "url").trim();
                        if (!u.isEmpty()) draft.attachments.add(new String[]{str(a, "title").trim(), u});
                    }
                    draft.report = str(mo, "report").trim();
                    draft.publishArtifact = str(mo, "publish_artifact").trim();
                    draft.required.addAll(objects(mo, "required"));
                    owner.draftMilestones.add(draft);
                }
                if ("repo_file".equals(owner.draftMilestoneSource)) {
                    owner.draftMilestoneSource = "inline";
                    setFieldValue(msSourceSelect, "inline");
                    syncSourceVisibility.run();
                }
                onRebuild.run();
            } catch (Exception ignored) {
            }
        });
    }
}
