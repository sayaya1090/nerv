package dev.sayaya.nerv.seats;

import dev.sayaya.nerv.components.Icons;
import dev.sayaya.nerv.components.Labels;
import dev.sayaya.nerv.components.RxHost;
import dev.sayaya.nerv.components.SessionSuggestBox;
import dev.sayaya.nerv.components.SubscriptionBag;
import dev.sayaya.rx.subject.Subject;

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

        HTMLElement orgOptBox = add(panel, "div", "");
        orgOptBox.className = "org-opt-result";
        Runnable renderOrgOptBox = () -> {
            orgOptBox.innerHTML = "";
            if (host.lastOrgOptDiagnosis == null) return;
            HTMLElement head = add(orgOptBox, "div", "");
            head.className = "org-opt-head";
            add(head, "strong", Labels.t("seats.orgOptTitle", "에이전트 구성 최적화 분석"));
            int samples = (int) num(host.lastOrgOptDiagnosis, "sample_cases");
            HTMLElement sampleChip = add(head, "span", Labels.t("seats.orgOptSamples", "관측 완료 케이스") + ": " + samples);
            sampleChip.className = "badge";
            String summaryText = str(host.lastOrgOptDiagnosis, "summary");
            if (!summaryText.isEmpty()) {
                add(orgOptBox, "p", summaryText).className = "org-opt-summary";
            }
            HTMLElement altGrid = add(orgOptBox, "div", "");
            altGrid.className = "org-opt-alts";
            for (JSONValue av : values(host.lastOrgOptDiagnosis, "alternatives")) {
                JSONObject alt = av.isObject();
                if (alt == null) continue;
                HTMLElement ac = add(altGrid, "div", "");
                ac.className = "org-opt-alt-card" + (bool(alt, "recommended") ? " is-recommended" : "");
                HTMLElement ah = add(ac, "div", "");
                ah.className = "org-opt-alt-head";
                add(ah, "strong", str(alt, "option"));
                if (bool(alt, "recommended")) {
                    HTMLElement rb = add(ah, "span", Labels.t("seats.orgOptRecommended", "권장"));
                    rb.className = "badge active";
                }
                add(ac, "p", str(alt, "summary"));
                String ben = str(alt, "expected_benefit");
                if (!ben.isEmpty()) add(ac, "small", Labels.t("seats.orgOptBenefit", "기대 효과") + ": " + ben);
                String cost = str(alt, "expected_cost");
                if (!cost.isEmpty()) add(ac, "small", Labels.t("seats.orgOptCost", "예상 비용") + ": " + cost);
            }
            List<JSONValue> factors = values(host.lastOrgOptDiagnosis, "decision_factors");
            if (!factors.isEmpty()) {
                HTMLElement details = add(orgOptBox, "details", "");
                details.className = "org-opt-factors";
                add(details, "summary", Labels.t("seats.factors", "추천 근거와 점수"));
                add(details, "p", Labels.t("seats.factorGuide", "양수는 분리, 음수는 멀티세션에 유리합니다. 부하가 낮으면 현행 유지를 우선합니다.")).className = "org-opt-factor-guide";
                HTMLElement factorList = add(details, "div", "");
                factorList.className = "org-opt-factor-list";
                for (JSONValue value : factors) {
                    JSONObject factor = value.isObject();
                    if (factor == null) continue;
                    double impact = num(factor, "impact");
                    String domainId = str(factor, "domain_id").trim();
                    String seatId = str(factor, "seat_id").trim();
                    List<String> headParts = new ArrayList<>();
                    if (!domainId.isEmpty()) headParts.add(domainId);
                    if (!seatId.isEmpty()) headParts.add(seatId);
                    String headTitle = headParts.isEmpty() ? str(factor, "metric") : String.join(" · ", headParts);
                    String favorsRaw = str(factor, "favors").trim();
                    String favorsLabel = "provision_seat".equals(favorsRaw)
                            ? Labels.t("seats.factorFavorSplit", "독립 컴패니언 분리")
                            : ("multi_session".equals(favorsRaw)
                            ? Labels.t("seats.factorFavorMulti", "멀티세션")
                            : ("keep".equals(favorsRaw)
                            ? Labels.t("seats.factorFavorKeep", "현행 유지")
                            : favorsRaw));
                    HTMLElement row = add(factorList, "div", "");
                    row.className = "org-opt-factor-row";
                    HTMLElement factorHead = add(row, "div", "");
                    factorHead.className = "org-opt-factor-head";
                    add(factorHead, "strong", headTitle);
                    HTMLElement score = add(factorHead, "span", (impact > 0 ? "+" : "") + impact);
                    score.className = "org-opt-factor-score";
                    score.setAttribute("data-sign", impact > 0 ? "pos" : (impact < 0 ? "neg" : "zero"));
                    add(row, "div", str(factor, "observed") + " → " + favorsLabel).className = "org-opt-factor-detail";
                }
            }
            List<JSONValue> counters = values(host.lastOrgOptDiagnosis, "counter_evidence");
            if (!counters.isEmpty()) {
                HTMLElement ce = add(orgOptBox, "div", "");
                ce.className = "org-opt-counter";
                add(ce, "strong", Labels.t("seats.orgOptCounter", "반대 근거 / 주의"));
                for (JSONValue cv : counters) {
                    if (cv.isString() != null) add(ce, "div", "• " + cv.isString().stringValue());
                }
            }
            JSONObject draft = obj(host.lastOrgOptDiagnosis, "draft_proposal");
            if (draft != null) {
                HTMLElement propBtn = add(orgOptBox, "md-filled-button", Labels.t("seats.orgOptPropose", "수신함에 제안 올리기"));
                propBtn.className = "org-opt-propose-btn";
                propBtn.addEventListener("click", ev -> {
                    propBtn.setAttribute("disabled", "");
                    Seats.currentGateway.submitOrgProposal(draft.toString(), resJson -> {
                        propBtn.removeAttribute("disabled");
                        JSONObject res = parse(resJson);
                        if (res != null && !str(res, "proposal_id").isEmpty()) {
                            propBtn.textContent = Labels.t("seats.orgOptProposed", "수신함에 제안이 등록되었습니다");
                        }
                    });
                });
            }
        };
        renderOrgOptBox.run();

        HTMLElement orgOptBtn = add(actions, "md-outlined-button", Labels.t("seats.orgOptDiagnose", "구성 최적화 진단 (3대안 비교)"));
        orgOptBtn.id = "diagnose-org-opt-btn";
        orgOptBtn.addEventListener("click", evt -> {
            String curZone = fieldValue(zoneSelect).trim();
            if (curZone.isEmpty()) curZone = "secure";
            orgOptBtn.setAttribute("disabled", "");
            host.judgeOpen = true;
            Seats.currentGateway.diagnoseOrgOptimization("{\"zone\":\"" + curZone + "\"}", json -> {
                orgOptBtn.removeAttribute("disabled");
                JSONObject parsed = parse(json);
                if (parsed != null && !str(parsed, "snapshot_id").isEmpty()) {
                    host.lastOrgOptDiagnosis = parsed;
                    renderOrgOptBox.run();
                }
            });
        });

        root().appendChild(panel);
    }


    void renderOrgImpactPanel(String scopeKey) {
        HTMLElement section = add(root(), "section", "");
        section.className = "flow-panel org-impact-panel";
        HTMLElement head = add(section, "header", "");
        head.className = "panel-head";
        HTMLElement titles = add(head, "div", "");
        add(titles, "p", "ORG IMPACT EVALUATION").className = "eyebrow";
        add(titles, "h3", Labels.t("seats.impactTitle", "구성 변경 적용 전후 효과 평가"));

        HTMLElement actions = add(head, "div", "");
        actions.className = "org-impact-actions";
        HTMLElement refreshBtn = add(actions, "md-outlined-button", Labels.t("seats.impactRefresh", "효과 다시 평가"));
        refreshBtn.className = "org-impact-refresh-btn";
        Icons.slot(refreshBtn, "icon", Icons.ARROWS_ROTATE);

        HTMLElement body = add(section, "div", "");
        body.className = "org-impact-body";

        SubscriptionBag impactBag = SubscriptionBag.forCurrentPage();
        Subject<Integer> impactReload$ = Subject.subject();
        impactBag.add(impactReload$
                .switchMap(ignored -> RxHost.loadOrgImpact("", 30))
                .subscribe(json -> {
                    host.lastOrgImpactKey = scopeKey;
                    host.lastOrgImpact = parse(json);
                    renderOrgImpactBody(body, host.lastOrgImpact);
                }));
        Runnable fetchImpact = () -> impactReload$.next(1);
        refreshBtn.addEventListener("click", e -> fetchImpact.run());

        if (!scopeKey.equals(host.lastOrgImpactKey) || host.lastOrgImpact == null) {
            renderOrgImpactBody(body, null);
            fetchImpact.run();
        } else {
            renderOrgImpactBody(body, host.lastOrgImpact);
        }
    }

    private void renderOrgImpactBody(HTMLElement body, JSONObject data) {
        body.innerHTML = "";
        if (data == null || data.size() == 0) {
            add(body, "p", Labels.t("seats.impactEmpty", "완료된 프로비저닝 이력이 아직 없어 전후 효과를 비교할 수 없습니다.")).className = "org-impact-empty";
            return;
        }
        String verdict = str(data, "verdict");
        String rec = str(data, "recommendation");
        String recSummary = str(data, "recommendation_summary");
        JSONObject target = obj(data, "target_provision");
        JSONObject before = obj(data, "before");
        JSONObject after = obj(data, "after");
        JSONObject delta = obj(data, "delta");
        List<JSONValue> confounders = values(data, "confounders");
        List<JSONValue> specSessions = values(data, "specialized_sessions");

        HTMLElement metaRow = add(body, "div", "");
        metaRow.className = "org-impact-meta";
        String tone = "improved".equals(verdict) ? "done"
                : ("degraded".equals(verdict) ? "error"
                : ("inconclusive".equals(verdict) ? "warn" : "neutral"));
        String verdictLbl = "improved".equals(verdict) ? Labels.t("seats.impactVerdictImproved", "효과 개선")
                : ("degraded".equals(verdict) ? Labels.t("seats.impactVerdictDegraded", "지표 악화")
                : ("inconclusive".equals(verdict) ? Labels.t("seats.impactVerdictInconclusive", "효과 불명확")
                : Labels.t("seats.impactVerdictNoProvision", "비교 대상 없음")));
        HTMLElement vBadge = add(metaRow, "small", verdictLbl);
        vBadge.setAttribute("data-tone", tone);
        if (target != null && !str(target, "seat_id").isEmpty()) {
            add(metaRow, "span", str(target, "seat_id") + " · " + str(target, "provision_id")).className = "panel-sub";
        }
        if (!recSummary.isEmpty()) {
            HTMLElement recBox = add(body, "div", recSummary);
            recBox.className = "org-impact-rec";
            recBox.setAttribute("data-recommendation", rec);
            recBox.setAttribute("data-tone", "review_keep_or_reassign".equals(rec) ? "warn" : tone);
        }

        if (before != null && after != null) {
            HTMLElement grid = add(body, "div", "");
            grid.className = "org-impact-grid";
            impactMetricCell(grid, Labels.t("seats.impactWait", "평균 실행 대기"),
                    fmtImpactMs(before, "avg_exec_wait_ms"), fmtImpactMs(after, "avg_exec_wait_ms"),
                    fmtImpactDeltaPct(delta, "avg_exec_wait_delta_pct"));
            impactMetricCell(grid, Labels.t("seats.impactCost", "완료당 비용"),
                    fmtImpactUsd(before, "cost_per_completed_case_usd"), fmtImpactUsd(after, "cost_per_completed_case_usd"),
                    fmtImpactDeltaPct(delta, "cost_per_completed_case_delta_pct"));
            impactMetricCell(grid, Labels.t("seats.impactTokens", "완료당 토큰"),
                    fmtImpactNum(before, "tokens_per_completed_case"), fmtImpactNum(after, "tokens_per_completed_case"),
                    fmtImpactDeltaPct(delta, "tokens_per_completed_case_delta_pct"));
            impactMetricCell(grid, Labels.t("seats.impactRework", "재작업률"),
                    fmtImpactPct(before, "rework_rate"), fmtImpactPct(after, "rework_rate"),
                    fmtImpactPctDelta(delta, "rework_rate_delta"));
            impactMetricCell(grid, Labels.t("seats.impactHandoffs", "경계 간 왕복"),
                    fmtImpactNum(before, "handoff_round_trips"), fmtImpactNum(after, "handoff_round_trips"),
                    fmtImpactIntDelta(delta, "handoff_round_trips_delta"));
            impactMetricCell(grid, Labels.t("seats.impactInterventions", "운영자 개입"),
                    fmtImpactNum(before, "operator_interventions"), fmtImpactNum(after, "operator_interventions"),
                    fmtImpactIntDelta(delta, "operator_interventions_delta"));
        }

        if (!confounders.isEmpty()) {
            HTMLElement cfWrap = add(body, "div", "");
            cfWrap.className = "org-impact-confounders";
            add(cfWrap, "strong", Labels.t("seats.impactConfounders", "해석 시 유의할 교란 요인")).className = "org-impact-subhead";
            for (JSONValue cv : confounders) {
                JSONObject cf = cv == null ? null : cv.isObject();
                if (cf == null) continue;
                HTMLElement item = add(cfWrap, "div", str(cf, "summary"));
                item.className = "org-impact-confounder";
                item.setAttribute("data-kind", str(cf, "kind"));
                item.setAttribute("data-severity", str(cf, "severity"));
            }
        }

        if (!specSessions.isEmpty()) {
            HTMLElement ssWrap = add(body, "div", "");
            ssWrap.className = "org-impact-sessions";
            add(ssWrap, "strong", Labels.t("seats.impactSpecialized", "하네스 전문 세션 요약 (선택 연동)")).className = "org-impact-subhead";
            String advice = str(data, "reader_advice");
            if ("keep".equals(advice)) add(ssWrap, "div", Labels.t("seats.readerKeep", "재사용이 많고 완료당 비용과 대기가 줄었습니다. 현행 유지를 권합니다.")).className = "org-impact-rec";
            if ("search".equals(advice)) add(ssWrap, "div", Labels.t("seats.readerSearch", "같은 영역에 새 조사가 반복됩니다. 기존 세션 검색과 재사용을 점검하세요.")).className = "org-impact-rec";
            if ("review".equals(advice)) add(ssWrap, "div", Labels.t("seats.readerReview", "반복 수요와 대기 증가가 관측됩니다. 컴패니언 분리 전에 업무 결합도와 권한 요건을 확인하세요.")).className = "org-impact-rec";
            if ("multi".equals(advice)) add(ssWrap, "div", Labels.t("seats.readerMulti", "기존 전문 세션을 자주 재사용하고 있습니다. 멀티세션을 유지하며 결과를 점검하세요.")).className = "org-impact-rec";
            for (JSONValue sv : specSessions) {
                JSONObject ss = sv == null ? null : sv.isObject();
                if (ss == null) continue;
                String line = str(ss, "seat_id") + " · " + str(ss, "topic");
                line += " · " + Labels.t("seats.readerRuns", "실행") + " " + fmtImpactNum(ss, "run_count");
                line += " · " + Labels.t("seats.readerCreated", "생성") + " " + fmtImpactNum(ss, "creation_count");
                line += " · " + Labels.t("seats.readerReused", "재사용") + " " + fmtImpactNum(ss, "reuse_count");
                line += " · " + Labels.t("seats.readerInterrupted", "중단") + " " + fmtImpactNum(ss, "interrupted_count");
                line += " · " + Labels.t("seats.readerTokens", "토큰") + " " + fmtImpactNum(ss, "tokens_used");
                line += " · " + Labels.t("seats.readerEstimate", "예상 비용") + " " + readerCost(ss);
                if (!str(ss, "scope").isEmpty()) line += " · " + str(ss, "scope");
                add(ssWrap, "span", line).className = "org-impact-session-chip";
            }
        }
    }

    private static void impactMetricCell(HTMLElement grid, String label, String beforeVal, String afterVal, String deltaVal) {
        HTMLElement cell = add(grid, "div", "");
        cell.className = "inbox-summary-cell org-impact-metric";
        add(cell, "span", label);
        add(cell, "strong", beforeVal + " → " + afterVal);
        if (!deltaVal.isEmpty()) {
            add(cell, "small", deltaVal).className = "org-impact-delta";
        }
    }

    private static boolean hasNum(JSONObject o, String key) {
        return o != null && o.containsKey(key) && o.get(key) != null && o.get(key).isNumber() != null;
    }

    private static String fmtImpactMs(JSONObject o, String key) {
        if (!hasNum(o, key)) return "—";
        double ms = o.get(key).isNumber().doubleValue();
        if (ms >= 1000.0) return (Math.round(ms / 100.0) / 10.0) + "s";
        return Math.round(ms) + "ms";
    }

    private static String readerCost(JSONObject ss) {
        if (!hasNum(ss, "cost_usd")) return "—";
        double usd = num(ss, "cost_usd");
        if (usd >= 0.01 || usd == 0) return fmtImpactUsd(ss, "cost_usd");
        long micro = Math.round(usd * 1000000);
        return micro == 0 ? "<$0.000001" : "$0." + String.valueOf(1000000 + micro).substring(1);
    }

    private static String fmtImpactUsd(JSONObject o, String key) {
        if (!hasNum(o, key)) return "—";
        double v = o.get(key).isNumber().doubleValue();
        long cents = Math.round(v * 100.0);
        long whole = cents / 100;
        long rem = Math.abs(cents % 100);
        return "$" + whole + "." + (rem < 10 ? "0" + rem : String.valueOf(rem));
    }

    private static String fmtImpactNum(JSONObject o, String key) {
        if (!hasNum(o, key)) return "—";
        return String.valueOf(Math.round(o.get(key).isNumber().doubleValue()));
    }

    private static String fmtImpactPct(JSONObject o, String key) {
        if (!hasNum(o, key)) return "—";
        return Math.round(o.get(key).isNumber().doubleValue() * 100.0) + "%";
    }

    private static String fmtImpactDeltaPct(JSONObject o, String key) {
        if (!hasNum(o, key)) return "";
        long p = Math.round(o.get(key).isNumber().doubleValue() * 100.0);
        return (p > 0 ? "+" : "") + p + "%";
    }

    private static String fmtImpactPctDelta(JSONObject o, String key) {
        if (!hasNum(o, key)) return "";
        long p = Math.round(o.get(key).isNumber().doubleValue() * 100.0);
        return (p > 0 ? "+" : "") + p + "%p";
    }

    private static String fmtImpactIntDelta(JSONObject o, String key) {
        if (!hasNum(o, key)) return "";
        long v = Math.round(o.get(key).isNumber().doubleValue());
        return (v > 0 ? "+" : "") + v;
    }

}
