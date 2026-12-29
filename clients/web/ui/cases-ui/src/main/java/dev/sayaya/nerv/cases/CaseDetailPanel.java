package dev.sayaya.nerv.cases;

import dev.sayaya.nerv.components.EntityLinks;
import dev.sayaya.nerv.components.Icons;
import dev.sayaya.nerv.components.Labels;
import dev.sayaya.nerv.components.RxBindings;
import dev.sayaya.nerv.components.SessionSuggestBox;
import dev.sayaya.nerv.components.SubscriptionBag;
import dev.sayaya.rx.subject.BehaviorSubject;

import com.google.gwt.core.client.EntryPoint;
import com.google.gwt.http.client.URL;
import com.google.gwt.json.client.JSONArray;
import com.google.gwt.json.client.JSONBoolean;
import com.google.gwt.json.client.JSONObject;
import com.google.gwt.json.client.JSONString;
import com.google.gwt.json.client.JSONValue;
import dev.sayaya.nerv.bridge.Host;
import dev.sayaya.nerv.components.FlowGraph;
import dev.sayaya.nerv.components.View.CaseStepItem;
import elemental2.dom.DomGlobal;
import elemental2.dom.HTMLDetailsElement;
import elemental2.dom.HTMLElement;
import elemental2.dom.HTMLInputElement;
import elemental2.dom.KeyboardEvent;
import jsinterop.base.Js;

import java.util.ArrayList;
import java.util.HashMap;
import java.util.LinkedHashSet;
import java.util.List;
import java.util.Map;
import java.util.Set;

import static dev.sayaya.nerv.components.View.*;

import static dev.sayaya.nerv.cases.Cases.*;

final class CaseDetailPanel {
    final Cases host;
    private final CaseOutputRenderer outputRenderer;
    CaseDetailPanel(Cases host) {
        this.host = host;
        this.outputRenderer = new CaseOutputRenderer(host, this);
    }

    HTMLElement detailCard, overview, issues, artifacts, runs, runsControls, plan, feedParent;
    String visibleDetailTab;

    HTMLElement section(HTMLElement parent, String name) {
        HTMLElement section = add(parent, "div", "");
        section.className = "case-detail-section";
        section.setAttribute("data-case-section", name);
        return section;
    }

    void renderDetail(JSONObject row, JSONObject payload) {
        String id = str(row, "case_id");
        String state = str(row, "state");
        String focusTarget = Cases.currentGateway.consumeSteerFocusCase();
        boolean focusSteer = id.equals(focusTarget);
        if (focusSteer) {
            host.activeTabByCase.put(id, "runs");
            Cases.currentGateway.syncURL("/cases/" + URL.encodePathSegment(id) + "?tab=runs", true);
        }

        panel("detail-layout", () -> {
            HTMLElement crumb = add(root(), "nav", "");
            crumb.className = "depth-crumb";
            crumb.setAttribute("aria-label", Labels.t("cases.s011", "계층 경로"));
            String rawBack = Labels.t("cases.s012", "← 전체 케이스");
            HTMLElement backBtn = add(crumb, "md-text-button", rawBack.startsWith("← ") ? rawBack.substring(2) : rawBack);
            backBtn.className = "crumb-back";
            Icons.slot(backBtn, "icon", Icons.ARROW_LEFT);
            backBtn.addEventListener("click", evt -> Cases.currentGateway.go("/cases"));
            add(crumb, "span", "›").className = "crumb-sep";
            add(crumb, "strong", id + Labels.t("cases.s013", " 상세")).className = "crumb-current";

            HTMLElement c = card(id, str(row, "goal"), stateLabel(state));
            c.setAttribute("data-case-detail", id);
            detailCard = c;
            JSONObject detailVerifyTarget = obj(row, "verification_target");
            String detailVerifyRel = detailVerifyTarget == null ? "" : str(detailVerifyTarget, "release_id").trim();
            if (!detailVerifyRel.isEmpty()) {
                String detailVerifyMs = str(detailVerifyTarget, "milestone_id").trim();
                HTMLElement vBanner = add(c, "div", "");
                vBanner.className = "case-verify-banner";
                add(vBanner, "span", Labels.t("cases.verifyTargetBadge", "릴리즈 검증")).className = "badge active";
                HTMLElement vCode = add(vBanner, "code", "");
                EntityLinks.link(vCode, detailVerifyRel, detailVerifyRel, "", null);
                if (!detailVerifyMs.isEmpty()) {
                    vCode.appendChild(DomGlobal.document.createTextNode(" / " + detailVerifyMs));
                }
                add(vBanner, "span", Labels.t("cases.verifyTargetReadOnly", "읽기 전용 자동 검증 케이스 (릴리즈 포함 불가)")).className = "case-verify-note";
                final String verifyRelRoute = "/releases/" + URL.encodePathSegment(detailVerifyRel)
                        + (detailVerifyMs.isEmpty() ? "" : ("?milestone=" + URL.encodeQueryString(detailVerifyMs)));
                HTMLElement relLinkBtn = add(vBanner, "button", Labels.t("cases.verifyTargetOpenRelease", "릴리즈 보기"));
                relLinkBtn.setAttribute("type", "button");
                relLinkBtn.className = "ms-stage-chip is-link";
                relLinkBtn.addEventListener("click", evt -> Cases.currentGateway.go(verifyRelRoute));
            }
            HTMLElement lineageSlot = add(c, "div", "");
            lineageSlot.className = "case-lineage-slot";
            HTMLElement stage = add(c, "div", "");
            stage.className = "case-stage-summary";
            HTMLElement ctaBar = add(c, "div", "");
            ctaBar.id = "case-primary-cta-bar";
            ctaBar.className = "case-primary-cta-bar";
            HTMLElement tabBar = add(c, "md-tabs", "");
            tabBar.className = "case-detail-tabs";
            String[][] tabs = new String[][]{
                    {"overview", Labels.t("cases.s170", "진행 현황")},
                    {"runs", Labels.t("cases.s173", "수행 기록")},
                    {"resources", Labels.t("cases.s174", "자료 및 고급 제어")}
            };

            for (String[] tab : tabs) {
                String key = tab[0];
                HTMLElement btn = add(tabBar, "md-primary-tab", tab[1]);
                btn.setAttribute("data-case-tab", key);
                btn.className = "case-tab-btn";
            }
            tabBar.addEventListener("change", evt -> {
                Object activeTabObj = Js.asPropertyMap(tabBar).get("activeTab");
                if (activeTabObj instanceof elemental2.dom.Element) {
                    String key = ((elemental2.dom.Element) activeTabObj).getAttribute("data-case-tab");
                    // MD3 can emit change when restoring a deep link. Do not push
                    // the same tab again or discard the selected execution ID.
                    if (key != null && !key.isEmpty() && !key.equals(host.activeTabByCase.get(id))) {
                        selectTab(id, key, false, true);
                    }
                }
            });
            overview = section(c, "overview");
            runs = section(c, "runs");
            HTMLElement sessionCtrlSlot = add(runs, "div", "");
            sessionCtrlSlot.id = "case-session-controls";
            sessionCtrlSlot.className = "case-session-controls-slot";
            feedParent = add(runs, "div", "");
            feedParent.className = "case-runs-feed-slot";
            runsControls = add(runs, "div", "");
            runsControls.className = "case-runs-controls-slot";
            issues = section(c, "issues");
            artifacts = section(c, "artifacts");
            plan = section(c, "plan");
            detailFooter = add(c, "div", "");
            detailFooter.className = "case-detail-actions";
            visibleDetailTab = null;
        }, id);
        elemental2.dom.Element title = detailCard.querySelector("h2");
        if (!str(row, "goal").equals(title.textContent)) title.textContent = str(row, "goal");
        elemental2.dom.Element badge = detailCard.querySelector("header small");
        if (badge != null && !stateLabel(state).equals(badge.textContent)) badge.textContent = stateLabel(state);
        HTMLElement lineageSlot = (HTMLElement) detailCard.querySelector(".case-lineage-slot");
        if (lineageSlot != null) {
            panelAt(lineageSlot, "case-lineage-bar", panelRoot -> renderCaseLineageBar(panelRoot, payload, row, id),
                    id, state, str(row, "target_release_id"),
                    stripVolatileTimestamps(row.get("pull_request")),
                    stripVolatileTimestamps(row.get("pull_requests")),
                    stripVolatileTimestamps(row.get("verification_target")),
                    stripVolatileTimestamps(row.get("external_links")),
                    stripVolatileTimestamps(row.get("forecast")),
                    stripVolatileTimestamps(payload.get("active_releases")));
        }
        HTMLElement summary = (HTMLElement) detailCard.querySelector(".case-stage-summary");
        panelAt(summary, "summary-links", panelRoot -> externalLinks(panelRoot, values(row, "external_links")),
                stripVolatileTimestamps(row.get("external_links")));
        List<CaseStepItem> parsedSteps = parseCaseSteps(row);
        if (parsedSteps.isEmpty()) {
            HTMLElement track = panelAt(summary, "summary-steps", panelRoot -> {
                HTMLElement bar = add(panelRoot, "div", "");
                bar.className = "stage-stepper";
                bar.setAttribute("role", "group");
                bar.setAttribute("aria-label", Labels.t("view.s021", "진행 단계"));
            });
            dynamicStageStepper(track, parsedSteps, state);
        }

        HTMLElement strip = panelAt(summary, "summary-stage-strip", () -> {
            HTMLElement el = add(root(), "div", "");
            el.id = "case-stage-strip";
            el.className = "stage-stepper nerv-stage-strip case-stage-strip";
            el.setAttribute("role", "region");
            el.setAttribute("aria-label", Labels.t("view.s021", "진행 단계"));
        });
        JSONArray stepsArr = new JSONArray();
        for (int i = 0; i < parsedSteps.size(); i++) {
            CaseStepItem item = parsedSteps.get(i);
            JSONObject obj = new JSONObject();
            obj.put("key", new JSONString(item.stepId == null || item.stepId.isEmpty() ? ("step-" + i) : item.stepId));
            obj.put("title", new JSONString((i + 1) + ". " + (item.title == null ? "" : item.title)));
            obj.put("status", new JSONString(item.status == null ? "pending" : item.status));
            stepsArr.set(i, obj);
        }
        Cases.currentGateway.patchStageStrip(strip, stepsArr.toString(), state);
        boolean caseHasActiveRun = !values(row, "active_runs").isEmpty() || "cell_running".equals(state);
        Cases.currentGateway.setCaseTurnActive(caseHasActiveRun);
        Cases.currentGateway.onPageCleanup(() -> Cases.currentGateway.setCaseTurnActive(false));

        HTMLElement sessionCtrlSlotEl = (HTMLElement) detailCard.querySelector("#case-session-controls");
        if (sessionCtrlSlotEl != null) {
            String assignedSeat = str(row, "assigned_seat").trim();
            String assignedSess = str(row, "assigned_session").trim();
            panelAt(sessionCtrlSlotEl, "case-session-controls", () -> {
                Object ctrlBridge = jsinterop.base.Js.asPropertyMap(DomGlobal.window).get("__nervSessionControls");
                if (ctrlBridge != null && !assignedSeat.isEmpty() && !assignedSess.isEmpty()) {
                    jsinterop.base.JsPropertyMap<Object> bridgeMap = jsinterop.base.Js.asPropertyMap(ctrlBridge);
                    Object fn = bridgeMap.get("mountCaseControls");
                    if (fn != null) {
                        ((elemental2.core.Function) fn).call(ctrlBridge, root(), assignedSeat, assignedSess);
                    }
                }
            }, assignedSeat, assignedSess);
        }
        String resolvedDetailSess = host.resolveCaseSessionTitle(str(row, "assigned_seat"), str(row, "assigned_session"), str(row, "goal"));
        panelAt(overview, "overview", () -> renderOverviewMetrics(payload, row), resolvedDetailSess, seatDisplayName(payload, str(row, "assigned_seat")),
                stableFields(payload, "workspaces", "can_assign_case_workspace", "active_releases"),
                stableFields(row, "seat_recommendation", "dispatch_history", "progress", "queue_position", "workspace_id", "project_id", "target_release_id", "auto_merge_on_verify", "source_routine_id", "source_routine_title", "aborted", "details", "assigned_seat", "assigned_session",
                "gates_passed", "gates_total", "appetite", "forecast", "max_retries", "evidence_secured", "pact_id", "gate_tasks", "decisions"));
        List<String> openDecisionIds = new ArrayList<>();
        for (JSONValue item : values(row, "decisions")) {
            JSONObject dec = item.isObject();
            if (dec != null && !bool(dec, "resolved") && !str(dec, "decision_id").isEmpty()) openDecisionIds.add(str(dec, "decision_id"));
        }
        HTMLElement ctaBarHost = (HTMLElement) detailCard.querySelector("#case-primary-cta-bar");
        if (ctaBarHost != null) {
            boolean isArchived = bool(row, "archived");
            panelAt(ctaBarHost, "primary-cta", panelRoot -> {
                HTMLElement labelWrap = add(panelRoot, "div", "");
                labelWrap.className = "case-cta-copy";
                HTMLElement actionsWrap = add(panelRoot, "div", "");
                actionsWrap.className = "case-cta-actions";
                if (!openDecisionIds.isEmpty()) {
                    add(labelWrap, "strong", Labels.t("cases.cta.decisionTitle", "확인이 필요한 결정이 대기 중입니다."));
                    actionWithIcon(actionsWrap, Labels.t("cases.cta.openInbox", "수신함에서 결정하기"),
                            () -> Cases.currentGateway.go("/inbox"), true, Icons.INBOX, false);
                } else if ("cell_running".equals(state) || "downhill".equals(state)) {
                    add(labelWrap, "strong", Labels.t("cases.cta.runningTitle", "컴패니언이 현재 이 케이스를 수행 중입니다."));
                    actionWithIcon(actionsWrap, Labels.t("cases.cta.viewRuns", "실시간 실행 보기"),
                            () -> selectTab(id, "runs", true, true), true, Icons.BOLT, false);
                } else if ("verified".equals(state)) {
                    add(labelWrap, "strong", Labels.t("cases.cta.verifiedTitle", "검증이 완료되어 릴리즈에 포함할 수 있습니다."));
                    actionWithIcon(actionsWrap, Labels.t("cases.cta.openReleases", "릴리즈로 이동"),
                            () -> Cases.currentGateway.go("/releases"), true, Icons.ROCKET_SOLID, false);
                    if (!isArchived && (Cases.currentGateway.canManage() || Cases.currentGateway.canOperate())) {
                        actionWithIcon(actionsWrap, Labels.t("cases.cta.archive", "아카이브"),
                                () -> Cases.currentGateway.archiveCase(id, true), false, Icons.BOX_ARCHIVE, false);
                    }
                } else {
                    add(labelWrap, "strong", Labels.t("cases.cta.readyTitle", "다음 단계: 수행 탭에서 컴패니언 작업을 시작하거나 이어서 진행하세요."));
                    actionWithIcon(actionsWrap, Labels.t("cases.cta.startRun", "수행 탭 열기"),
                            () -> selectTab(id, "runs", true, true), true, Icons.BOLT, false);
                }
            }, id, state, openDecisionIds.size(), isArchived);
        }
        JSONArray linked = new JSONArray();
        for (JSONValue value : values(payload, "issues")) {
            if (id.equals(str(value.isObject(), "active_case_id"))) linked.set(linked.size(), value);
        }
        panelAt(issues, "issues", panelRoot -> renderCaseLinkedIssues(panelRoot, id, payload), stripVolatileTimestamps(linked));
        panelAt(artifacts, "submitted-results", panelRoot -> {
            if (values(row, "submitted_results").isEmpty()) return;
            HTMLElement section = add(panelRoot, "section", "");
            add(section, "h3", Labels.t("cases.submittedResults", "에이전트 제출 결과"));
            for (JSONValue value : values(row, "submitted_results")) {
                JSONObject result = value.isObject();
                if (result == null) continue;
                HTMLElement item = add(section, "details", "");
                String task = str(result, "todo_id");
                if (task.isEmpty()) task = str(result, "step");
                add(item, "summary", str(result, "seat") + " · " + task);
                renderMarkdown(item, str(result, "report"));
            }
        }, stripVolatileTimestamps(row.get("submitted_results")));
        panelAt(artifacts, "documents", panelRoot -> {
            renderDocReferences(panelRoot, values(row, "doc_refs"));
            renderPublishedDocs(panelRoot, values(row, "published_docs"));
        }, stableFields(row, "doc_refs", "published_docs"));
        boolean finalized = "verified".equals(state) || "closed".equals(state) || bool(row, "aborted");
        if (Cases.currentGateway.canManage()) {
            panelAt(artifacts, "attach", panelRoot -> host.advancedOpsPanel.renderAttachDocBox(panelRoot, id, openDecisionIds, payload),
                    openDecisionIds, stableFields(payload, "vaults", "connectors"));
        }
        List<JSONValue> active = values(row, "active_runs"), recent = values(row, "recent_outputs");
        JSONObject routing = stableFields(payload, "seats", "seat_sessions", "seat_session_meta", "preferred_sessions", "repo_default_branches");
        JSONArray runTargets = targets(active), recentTargets = targets(recent);
        if (Cases.currentGateway.canOperate() && str(row,"parent_case").isEmpty()) {
            panelAt(overview, "solve", panelRoot -> host.renderAutonomousSolvePanel(panelRoot, id, row, payload),
                    routing, runTargets, recentTargets,
                    stableFields(row, "state", "aborted", "zone", "assigned_seat", "assigned_session", "goal", "protected_paths_allowed", "protected_paths_pending"));
            if (!finalized) {
                panelAt(runsControls, "controls", panelRoot -> renderMidFlightSteeringCockpit(panelRoot, id, state, row, payload, focusSteer),
                        routing, runTargets, recentTargets, stableFields(row, "state", "zone", "assigned_seat", "assigned_session", "dag_nodes", "steering_notes"));
            }
            if (Cases.currentGateway.canManage()) panelAt(plan, "execution", panelRoot -> host.advancedOpsPanel.renderAdvancedCaseOpsPanel(panelRoot, id, row, payload),
                    routing, runTargets, recentTargets, stableFields(payload, "execution_enabled", "investigate_enabled"),
                    stableFields(row, "state", "aborted", "zone", "assigned_seat", "assigned_session", "goal", "steering_notes", "pact_id", "pact_ratified", "can_ratify_pact", "ratify_decision_id"));
        }
        if (feedParent != null) {
            outputRenderer.renderAgentOutputFeed(feedParent, Cases.currentGateway.canOperate() && !finalized ? active : new ArrayList<>(), recent);
        }
        int runsCount = active.size() + recent.size() + values(row, "steering_notes").size();
        int resourcesCount = values(row, "submitted_results").size() + linked.size() + values(row, "doc_refs").size() + values(row, "published_docs").size();
        updateDetailTabLabel("runs", Labels.t("cases.s173", "수행 기록"), runsCount);
        updateDetailTabLabel("resources", Labels.t("cases.s174", "자료 및 고급 제어"), resourcesCount);
        panelAt(detailFooter, "actions", () -> renderDetailActions(id, row), fields(row, "can_export_retro", "can_publish_wiki", "wiki_targets", "wiki_provider", "wiki_connector", "wiki_label", "archived", "state", "aborted", "can_archive"));
        panelAt(overview,"relations", () -> {
            String parent = str(row,"parent_case");
            List<JSONValue> jobs = values(row,"peer_work");
            if (parent.isEmpty() && jobs.isEmpty()) return;
            HTMLElement related = add(root(),"section","");
            related.className = "flow-panel";
            add(related,"h3",Labels.t("cases.dependencies","케이스 간 의존관계"));
            JSONObject outcome=obj(row,"handoff_result");
            if (!str(outcome,"text").isEmpty()) renderMarkdown(related,str(outcome,"text"));
            if (!parent.isEmpty()) host.caseLink(related,Labels.t("cases.requestedBy","요청한 케이스")+" · "+parent,parent);
            for (JSONValue value : jobs) {
                JSONObject job = value.isObject();
                if (job == null) continue;
                if (!str(job,"node").isEmpty()) {
                    add(related,"p",str(job,"node")+"/"+str(job,"to")+" · "+str(job,"request")+" · "+Labels.t("cases.peer."+str(job,"status"),str(job,"status")));
                    continue;
                }
                if (str(job,"child_case").isEmpty()) continue;
                String status = Labels.t("cases.peer."+str(job,"status"),str(job,"status"));
                if (bool(job,"failed")) status += " · " + Labels.t("cases.peer.failure","작업 실패");
                host.caseLink(related,str(job,"child_case")+" · "+str(job,"to")+" · "+str(job,"request")+" · "+status,str(job,"child_case"));
                JSONObject pub = obj(job,"publication");
                if (pub == null || str(job,"commit").isEmpty()) continue;
                add(related,"p",Labels.t("cases.editCommit","수정 커밋")+" · "+str(job,"commit")+" · "+str(pub,"repository")+" → "+str(pub,"base_branch"));
                HTMLElement pubRelP = add(related, "p", "");
                EntityLinks.appendTextWithLinks(pubRelP, str(pub, "release_id") + " · " + Labels.t("cases.editCandidate", "기준 후보") + " · " + str(pub, "candidate_sha"));
                int number = (int)num(pub,"pr_number");
                if (number <= 0) {
                    add(related,"p",Labels.t("cases.editRecover","부모 PR 미확인. 저장소 관리자가 분기와 중복을 대조한 후 기존 부모 케이스에서 재개하세요."));
                    continue;
                }
                String merge = "";
                for (JSONValue item : values(row,"pull_requests")) {
                    JSONObject pr = item.isObject();
                    if (pr != null && (int)num(pr,"number")==number && str(pr,"repo").equals(str(pub,"repository"))
                            && str(pr,"base_branch").equals(str(pub,"base_branch")) && str(pr,"head_sha").equals(str(pub,"head_sha"))) {
                        merge = str(pr,"merge_sha");
                    }
                }
                add(related,"p","PR #"+number+" · "+str(pub,"head_sha")+" · "+(merge.isEmpty() ? Labels.t("cases.editUnknown","릴리즈 반영 미확인") : Labels.t("cases.editMerged","원격 병합 기록")+" "+merge));
                String verdict = str(pub,"verification");
                add(related,"p",Labels.t("cases.editReview","독립 검증")+" · "+str(pub,"verifier")+" · "+("passed".equals(verdict) ? Labels.t("cases.editPass","통과") : "failed".equals(verdict) ? Labels.t("cases.editFail","실패") : Labels.t("cases.editPending","대기")));
            }
        }, row.get("parent_case"), stripVolatileTimestamps(row.get("peer_work")), stripVolatileTimestamps(row.get("handoff_result")), stripVolatileTimestamps(row.get("pull_requests")));
        panel("graph", () -> {
            HTMLElement graph = host.stageGraph.renderDynamicCaseStageGraph(id, state, parseCaseSteps(row), values(row,"peer_work"), !finalized && Cases.currentGateway.canOperate());
            graph.classList.add("case-stage-panel");
            JSONObject options = obj(row, "verification_runners");
            if (!finalized && Cases.currentGateway.canOperate() && options != null) {
                for (String seat : options.keySet()) {
                    StringBuilder ids = new StringBuilder();
                    for (JSONValue value : values(options, seat)) {
                        if (value.isString() == null) continue;
                        if (ids.length() > 0) ids.append(", ");
                        ids.append(value.isString().stringValue());
                    }
                    if (ids.length() > 0) add(graph, "p", "@" + seat + " · " + Labels.t("cases.approvedRunners", "승인 테스트 러너") + " · " + ids).className = "panel-sub";
                }
            }
            List<JSONValue> removed = values(row, "removed_steps");
            if (!removed.isEmpty()) {
                HTMLElement history = add(graph, "details", "");
                add(history, "summary", Labels.t("cases.removedSteps", "계획에서 제외된 Todo") + " (" + removed.size() + ")");
                for (JSONValue value : removed) {
                    JSONObject item = value.isObject();
                    if (item != null) add(history, "p", str(item, "title") + " · " + str(item, "removed_at"));
                }
            }
            if (!values(row, "dag_nodes").isEmpty()) graph.setAttribute("data-has-dag", "true");
        }, state, finalized, stripVolatileTimestamps(row.get("steps")), stripVolatileTimestamps(row.get("verification_runners")), stripVolatileTimestamps(row.get("removed_steps")), stripVolatileTimestamps(row.get("peer_work")), !values(row, "dag_nodes").isEmpty());
        panel("dag", () -> {
            List<JSONValue> nodes = values(row, "dag_nodes");
            if (!nodes.isEmpty()) host.advancedOpsPanel.renderPactDagAndKanban(id, str(row, "pact_id"), nodes);
        }, stableFields(row, "dag_nodes", "pact_id"));
        String preferredTab = Cases.currentGateway.consumePreferredCaseTab(id);
        if (preferredTab != null && !preferredTab.isEmpty()) {
            String normalizedPreferred = normalizeCaseTab(preferredTab);
            host.activeTabByCase.put(id, normalizedPreferred);
            Cases.currentGateway.syncURL("/cases/" + URL.encodePathSegment(id) + "?tab=" + normalizedPreferred, true);
        } else if (!focusSteer) {
            String urlTab = readCaseTabQueryParam();
            host.activeTabByCase.put(id, urlTab.isEmpty() ? "overview" : urlTab);
        }
        selectTab(id, host.activeTabByCase.getOrDefault(id, "overview"), true, false);
    }

    private static String normalizeCaseTab(String raw) {
        if (raw == null) return "overview";
        String key = raw.trim().toLowerCase();
        if ("runs".equals(key)) return "runs";
        if ("resources".equals(key) || "plan".equals(key) || "advanced".equals(key)) return "resources";
        return "overview";
    }

    private static String readCaseTabQueryParam() {
        String search = DomGlobal.window.location.search;
        if (search == null || search.length() <= 1) return "";
        String raw = search.startsWith("?") ? search.substring(1) : search;
        for (String pair : raw.split("&")) {
            int eq = pair.indexOf('=');
            if (eq <= 0) continue;
            if ("tab".equals(pair.substring(0, eq))) {
                String val;
                try {
                    val = URL.decodeQueryString(pair.substring(eq + 1)).trim();
                } catch (Exception e) {
                    val = pair.substring(eq + 1).trim();
                }
                return val.isEmpty() ? "" : normalizeCaseTab(val);
            }
        }
        return "";
    }

    void updateDetailTabLabel(String key, String baseLabel, int count) {
        if (detailCard == null) return;
        elemental2.dom.Element btn = detailCard.querySelector("[data-case-tab=\"" + key + "\"]");
        if (btn == null) return;
        String text = count > 0 ? (baseLabel + " (" + count + ")") : baseLabel;
        if (!text.equals(btn.textContent)) btn.textContent = text;
    }

    HTMLElement detailFooter;

    JSONArray targets(List<JSONValue> items) {
        JSONArray result = new JSONArray();
        for (JSONValue value : items) {
            if (value.isObject() != null) result.set(result.size(), fields(value.isObject(), "seat_id", "session_id", "delegate", "task_id"));
        }
        return result;
    }

    private void renderCaseLineageBar(HTMLElement holder, JSONObject payload, JSONObject row, String caseId) {
        HTMLElement bar = dev.sayaya.nerv.components.LineageBar.create(holder, Labels.t("cases.lineageAria", "케이스 관계 경로"));
        // 1. Linked issues (first external issue or internal issue ID)
        int issueLinksAdded = 0;
        for (JSONValue lv : values(row, "external_links")) {
            JSONObject lo = lv.isObject();
            if (lo == null) continue;
            String kind = str(lo, "kind").toLowerCase();
            String url = str(lo, "url").trim();
            String label = str(lo, "label").trim();
            if (kind.contains("issue") || label.contains("#")) {
                String text = label.isEmpty() ? Labels.t("cases.lineageIssue", "이슈") : label;
                dev.sayaya.nerv.components.LineageBar.addExternalNode(bar, Icons.FILE_LINES, text, url);
                issueLinksAdded++;
                if (issueLinksAdded >= 2) break;
            }
        }
        if (issueLinksAdded == 0) {
            for (JSONValue iv : values(payload, "issues")) {
                JSONObject io = iv.isObject();
                if (io == null) continue;
                if (caseId.equals(str(io, "case_id"))) {
                    String issId = str(io, "issue_id");
                    if (!issId.isEmpty()) {
                        dev.sayaya.nerv.components.LineageBar.addNode(bar, Icons.FILE_LINES, issId, "neutral", false,
                                () -> selectTab(caseId, "resources", true, true));
                        break;
                    }
                }
            }
        }

        // 2. Current Case node
        dev.sayaya.nerv.components.LineageBar.addNode(bar, Icons.FOLDER_OPEN, caseId, "active", true, null);

        // 3. Linked PRs
        JSONObject singlePr = obj(row, "pull_request");
        List<JSONValue> prs = values(row, "pull_requests");
        int prCount = 0;
        for (JSONValue pv : prs) {
            JSONObject po = pv.isObject();
            if (po == null) continue;
            int numVal = (int) num(po, "number");
            String prUrl = str(po, "url").trim();
            String prLbl = numVal > 0 ? ("PR #" + numVal) : Labels.t("cases.lineagePr", "PR");
            dev.sayaya.nerv.components.LineageBar.addExternalNode(bar, Icons.CODE_BRANCH, prLbl, prUrl);
            prCount++;
            if (prCount >= 2) break;
        }
        if (prCount == 0 && singlePr != null) {
            int numVal = (int) num(singlePr, "number");
            String prUrl = str(singlePr, "url").trim();
            if (numVal > 0 || !prUrl.isEmpty()) {
                String prLbl = numVal > 0 ? ("PR #" + numVal) : Labels.t("cases.lineagePr", "PR");
                dev.sayaya.nerv.components.LineageBar.addExternalNode(bar, Icons.CODE_BRANCH, prLbl, prUrl);
            }
        }

        // 4. Target Release or Verification Target Release
        String targetRelId = str(row, "target_release_id").trim();
        JSONObject verifyTarget = obj(row, "verification_target");
        String verifyRelId = verifyTarget == null ? "" : str(verifyTarget, "release_id").trim();
        String verifyMsId = verifyTarget == null ? "" : str(verifyTarget, "milestone_id").trim();
        String relIdToShow = !targetRelId.isEmpty() ? targetRelId : verifyRelId;
        if (!relIdToShow.isEmpty()) {
            String relLabel = relIdToShow;
            for (JSONValue rv : values(payload, "active_releases")) {
                JSONObject ro = rv.isObject();
                if (ro != null && relIdToShow.equals(str(ro, "release_id"))) {
                    String ver = str(ro, "version").trim();
                    String br = str(ro, "release_branch").trim();
                    if (!ver.isEmpty()) {
                        relLabel = br.isEmpty() ? ver : (ver + " (" + br + ")");
                    }
                    break;
                }
            }
            final String destRoute = !verifyRelId.isEmpty() && !verifyMsId.isEmpty()
                    ? ("/releases/" + URL.encodePathSegment(verifyRelId) + "?milestone=" + URL.encodeQueryString(verifyMsId))
                    : ("/releases/" + URL.encodePathSegment(relIdToShow));
            dev.sayaya.nerv.components.LineageBar.addNode(bar, Icons.ROCKET_SOLID, relLabel, "done", false,
                    () -> Cases.currentGateway.go(destRoute));
        }

        // 5. Inline calibrated ETA chip for active/queued cases
        String curState = str(row, "state");
        boolean isFinal = "verified".equals(curState) || "closed".equals(curState);
        String etaLabel = Cases.formatInlineCaseEta(row, isFinal);
        if (!etaLabel.isEmpty()) {
            HTMLElement etaNode = dev.sayaya.nerv.components.LineageBar.addNode(bar, Icons.CLOCK, etaLabel, "neutral", false, null);
            if (etaNode != null) {
                etaNode.classList.add("case-eta-chip");
                etaNode.setAttribute("data-case-eta", etaLabel);
            }
        }
    }

    void selectTab(String id, String selected, boolean syncTabBar) {
        selectTab(id, selected, syncTabBar, false);
    }

    void selectTab(String id, String selected, boolean syncTabBar, boolean syncUrl) {
        selected = normalizeCaseTab(selected);
        host.activeTabByCase.put(id, selected);
        if (syncUrl) {
            Cases.currentGateway.syncURL("/cases/" + URL.encodePathSegment(id) + "?tab=" + selected, false);
        }
        elemental2.dom.Element tabBar = detailCard.querySelector("md-tabs.case-detail-tabs");
        elemental2.dom.NodeList<elemental2.dom.Element> buttons = detailCard.querySelectorAll("[data-case-tab]");
        if (!selected.equals(visibleDetailTab)) {
            int activeIdx = 0;
            for (int i = 0; i < buttons.getLength(); i++) {
                elemental2.dom.Element button = buttons.getAt(i);
                boolean active = selected.equals(button.getAttribute("data-case-tab"));
                if (active) {
                    activeIdx = i;
                    button.setAttribute("data-active", "true");
                } else {
                    button.removeAttribute("data-active");
                }
            }
            if (syncTabBar && tabBar != null) {
                Js.asPropertyMap(tabBar).set("activeTabIndex", activeIdx);
            }
            visibleDetailTab = selected;
        }
        boolean isOverview = "overview".equals(selected);
        boolean isRuns = "runs".equals(selected);
        boolean isResources = "resources".equals(selected);
        setElementVisible(overview, isOverview);
        setElementVisible(runs, isRuns);
        setElementVisible(issues, isResources);
        HTMLElement emptyIssues = (HTMLElement) issues.querySelector(".case-linked-issues-empty");
        setElementVisible(emptyIssues, isResources);
        setElementVisible(artifacts, isResources);
        setElementVisible(plan, isResources);
        elemental2.dom.NodeList<elemental2.dom.Element> graphs = root().querySelectorAll(".flow-panel, .kanban-board");
        for (int i = 0; i < graphs.getLength(); i++) {
            HTMLElement g = (HTMLElement) graphs.getAt(i);
            boolean keepAcrossTabs = g.classList.contains("case-stage-panel");
            setElementVisible(g, keepAcrossTabs || isOverview || isResources);
        }
    }

    void renderOverviewMetrics(JSONObject payload, JSONObject row) {
        CaseDetailOverviewTab.renderOverviewMetrics(host, payload, row);
    }

    void renderDetailActions(String id, JSONObject row) {
        CaseDetailOverviewTab.renderDetailActions(id, row);
    }

    static void setElementVisible(HTMLElement el, boolean visible) {
        if (el == null) return;
        boolean hidden = el.hasAttribute("hidden");
        if (visible == !hidden) return;
        if (visible) el.removeAttribute("hidden");
        else el.setAttribute("hidden", "");
    }

    boolean renderCaseLinkedIssues(HTMLElement container, String caseId, JSONObject payload) {
        return CaseDetailResourcesTab.renderCaseLinkedIssues(container, caseId, payload);
    }

    void renderMidFlightSteeringCockpit(HTMLElement cardEl, String caseId, String state, JSONObject row, JSONObject payload, boolean focusSteer) {
        CaseDetailResourcesTab.renderMidFlightSteeringCockpit(cardEl, host, caseId, state, row, payload, focusSteer);
    }


    void renderCaseCardOutputSnippet(HTMLElement cardEl, List<JSONValue> activeRuns, List<JSONValue> recentOutputs) {
        outputRenderer.renderCaseCardOutputSnippet(cardEl, activeRuns, recentOutputs);
    }

    void renderAgentOutputFeed(HTMLElement parent, List<JSONValue> activeRuns, List<JSONValue> recentOutputs) {
        outputRenderer.renderAgentOutputFeed(parent, activeRuns, recentOutputs);
    }

    void renderReadOnlyOutputHistory(HTMLElement cardEl, List<JSONValue> recentOutputs) {
        outputRenderer.renderReadOnlyOutputHistory(cardEl, recentOutputs);
    }
}
