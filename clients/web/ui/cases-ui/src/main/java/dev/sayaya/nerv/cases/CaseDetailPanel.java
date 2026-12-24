package dev.sayaya.nerv.cases;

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
import dev.sayaya.nerv.components.SquadMatrix;
import dev.sayaya.nerv.components.View.CasePipelineRow;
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
    CaseDetailPanel(Cases host) { this.host = host; }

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
        String focusTarget = Host.consumeSteerFocusCase();
        boolean focusSteer = id.equals(focusTarget);
        if (focusSteer) {
            host.activeTabByCase.put(id, "runs");
            Host.syncURL("/cases/" + URL.encodePathSegment(id) + "?tab=runs", true);
        }

        panel("detail-layout", () -> {
            HTMLElement crumb = add(root(), "nav", "");
            crumb.className = "depth-crumb";
            crumb.setAttribute("aria-label", Labels.t("cases.s011", "계층 경로"));
            String rawBack = Labels.t("cases.s012", "← 전체 케이스");
            HTMLElement backBtn = add(crumb, "md-text-button", rawBack.startsWith("← ") ? rawBack.substring(2) : rawBack);
            backBtn.className = "crumb-back";
            Icons.slot(backBtn, "icon", Icons.ARROW_LEFT);
            backBtn.addEventListener("click", evt -> Host.go("/cases"));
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
                add(vBanner, "code", detailVerifyRel + (detailVerifyMs.isEmpty() ? "" : (" / " + detailVerifyMs)));
                add(vBanner, "span", Labels.t("cases.verifyTargetReadOnly", "읽기 전용 자동 검증 케이스 (릴리즈 포함 불가)")).className = "case-verify-note";
                HTMLElement relLinkBtn = add(vBanner, "button", Labels.t("cases.verifyTargetOpenRelease", "릴리즈 보기"));
                relLinkBtn.setAttribute("type", "button");
                relLinkBtn.className = "ms-stage-chip is-link";
                relLinkBtn.addEventListener("click", evt -> Host.go("/releases"));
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
                    if (key != null && !key.isEmpty()) {
                        selectTab(id, key, false, true);
                    }
                }
            });
            overview = section(c, "overview");
            runs = section(c, "runs");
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
            panelAt(lineageSlot, "case-lineage-bar", () -> renderCaseLineageBar(root(), payload, row, id),
                    id, state, str(row, "target_release_id"), row.get("pull_request"), row.get("pull_requests"),
                    row.get("verification_target"), row.get("external_links"), row.get("forecast"), payload.get("active_releases"));
        }
        HTMLElement summary = (HTMLElement) detailCard.querySelector(".case-stage-summary");
        panelAt(summary, "summary-links", () -> externalLinks(root(), values(row, "external_links")), row.get("external_links"));
        HTMLElement track = panelAt(summary, "summary-steps", () -> {
            HTMLElement bar = add(root(), "div", "");
            bar.className = "stage-stepper";
            bar.setAttribute("role", "group");
            bar.setAttribute("aria-label", Labels.t("view.s021", "진행 단계"));
        });
        dynamicStageStepper(track, parseCaseSteps(row), state);

        String resolvedDetailSess = host.resolveCaseSessionTitle(str(row, "assigned_seat"), str(row, "assigned_session"), str(row, "goal"));
        panelAt(overview, "overview", () -> renderOverviewMetrics(payload, row), resolvedDetailSess,
                fields(payload, "workspaces", "can_assign_case_workspace", "active_releases"),
                fields(row, "workspace_id", "project_id", "target_release_id", "auto_merge_on_verify", "source_routine_id", "source_routine_title", "aborted", "details", "assigned_seat", "assigned_session",
                "gates_passed", "gates_total", "appetite", "forecast", "max_retries", "evidence_secured", "pact_id", "gate_tasks", "decisions"));
        List<String> openDecisionIds = new ArrayList<>();
        for (JSONValue item : values(row, "decisions")) {
            JSONObject dec = item.isObject();
            if (dec != null && !bool(dec, "resolved") && !str(dec, "decision_id").isEmpty()) openDecisionIds.add(str(dec, "decision_id"));
        }
        HTMLElement ctaBarHost = (HTMLElement) detailCard.querySelector("#case-primary-cta-bar");
        if (ctaBarHost != null) {
            boolean isArchived = bool(row, "archived");
            panelAt(ctaBarHost, "primary-cta", () -> {
                HTMLElement labelWrap = add(root(), "div", "");
                labelWrap.className = "case-cta-copy";
                HTMLElement actionsWrap = add(root(), "div", "");
                actionsWrap.className = "case-cta-actions";
                if (!openDecisionIds.isEmpty()) {
                    add(labelWrap, "strong", Labels.t("cases.cta.decisionTitle", "확인이 필요한 결정이 대기 중입니다."));
                    actionWithIcon(actionsWrap, Labels.t("cases.cta.openInbox", "수신함에서 결정하기"),
                            () -> Host.go("/inbox"), true, Icons.INBOX, false);
                } else if ("cell_running".equals(state) || "downhill".equals(state)) {
                    add(labelWrap, "strong", Labels.t("cases.cta.runningTitle", "컴패니언이 현재 이 케이스를 수행 중입니다."));
                    actionWithIcon(actionsWrap, Labels.t("cases.cta.viewRuns", "실시간 실행 보기"),
                            () -> selectTab(id, "runs", false, true), true, Icons.BOLT, false);
                } else if ("verified".equals(state)) {
                    add(labelWrap, "strong", Labels.t("cases.cta.verifiedTitle", "검증이 완료되어 릴리즈에 포함할 수 있습니다."));
                    actionWithIcon(actionsWrap, Labels.t("cases.cta.openReleases", "릴리즈로 이동"),
                            () -> Host.go("/releases"), true, Icons.ROCKET_SOLID, false);
                    if (!isArchived && (Host.canManage() || Host.canOperate())) {
                        actionWithIcon(actionsWrap, Labels.t("cases.cta.archive", "아카이브"),
                                () -> Host.archiveCase(id, true), false, Icons.BOX_ARCHIVE, false);
                    }
                } else {
                    add(labelWrap, "strong", Labels.t("cases.cta.readyTitle", "다음 단계: 수행 탭에서 컴패니언 작업을 시작하거나 이어서 진행하세요."));
                    actionWithIcon(actionsWrap, Labels.t("cases.cta.startRun", "수행 탭 열기"),
                            () -> selectTab(id, "runs", false, true), true, Icons.BOLT, false);
                }
            }, id, state, openDecisionIds.size(), isArchived);
        }
        JSONArray linked = new JSONArray();
        for (JSONValue value : values(payload, "issues")) {
            if (id.equals(str(value.isObject(), "active_case_id"))) linked.set(linked.size(), value);
        }
        panelAt(issues, "issues", () -> renderCaseLinkedIssues(root(), id, payload), linked);
        panelAt(artifacts, "submitted-results", () -> {
            if (values(row, "submitted_results").isEmpty()) return;
            HTMLElement section = add(root(), "section", "");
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
        }, row.get("submitted_results"));
        panelAt(artifacts, "documents", () -> {
            renderDocReferences(root(), values(row, "doc_refs"));
            renderPublishedDocs(root(), values(row, "published_docs"));
        }, fields(row, "doc_refs", "published_docs"));
        boolean finalized = "verified".equals(state) || "closed".equals(state) || bool(row, "aborted");
        if (Host.canManage()) {
            panelAt(artifacts, "attach", () -> host.advancedOpsPanel.renderAttachDocBox(root(), id, openDecisionIds, payload),
                    openDecisionIds, fields(payload, "vaults", "connectors"));
        }
        List<JSONValue> active = values(row, "active_runs"), recent = values(row, "recent_outputs");
        JSONObject routing = fields(payload, "seats", "seat_sessions", "seat_session_meta", "preferred_sessions", "repo_default_branches");
        JSONArray runTargets = targets(active), recentTargets = targets(recent);
        if (Host.canOperate() && str(row,"parent_case").isEmpty()) {
            panelAt(overview, "solve", () -> host.renderAutonomousSolvePanel(root(), id, row, payload),
                    routing, runTargets, recentTargets,
                    fields(row, "state", "aborted", "zone", "assigned_seat", "assigned_session", "goal", "protected_paths_allowed", "protected_paths_pending"));
            if (!finalized) {
                panelAt(runsControls, "controls", () -> renderMidFlightSteeringCockpit(root(), id, state, row, payload, focusSteer),
                        routing, runTargets, recentTargets, fields(row, "state", "zone", "assigned_seat", "assigned_session", "dag_nodes", "steering_notes"));
            }
            if (Host.canManage()) panelAt(plan, "execution", () -> host.advancedOpsPanel.renderAdvancedCaseOpsPanel(root(), id, row, payload),
                    routing, runTargets, recentTargets, fields(payload, "execution_enabled", "investigate_enabled"),
                    fields(row, "state", "aborted", "zone", "assigned_seat", "assigned_session", "goal", "steering_notes", "pact_id", "pact_ratified", "can_ratify_pact", "ratify_decision_id"));
        }
        if (feedParent != null) {
            renderAgentOutputFeed(feedParent, Host.canOperate() && !finalized ? active : new ArrayList<>(), recent);
        }
        int runsCount = active.size() + recent.size() + values(row, "steering_notes").size();
        int resourcesCount = values(row, "submitted_results").size() + linked.size() + values(row, "doc_refs").size() + values(row, "published_docs").size();
        updateDetailTabLabel("runs", Labels.t("cases.s173", "수행 기록"), runsCount);
        updateDetailTabLabel("resources", Labels.t("cases.s174", "자료 및 고급 제어"), resourcesCount);
        panelAt(detailFooter, "actions", () -> renderDetailActions(id, row), fields(row, "can_export_retro", "can_publish_wiki", "archived", "state", "aborted", "can_archive"));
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
                host.caseLink(related,str(job,"to")+" · "+str(job,"request")+" · "+Labels.t("cases.peer."+str(job,"status"),str(job,"status")),str(job,"child_case"));
            }
        }, row.get("parent_case"),row.get("peer_work"),row.get("handoff_result"));
        panel("graph", () -> {
            HTMLElement graph = host.stageGraph.renderDynamicCaseStageGraph(id, state, parseCaseSteps(row), values(row,"peer_work"), !finalized && Host.canOperate());
            graph.classList.add("case-stage-panel");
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
        }, state, finalized, row.get("steps"), row.get("removed_steps"), row.get("peer_work"), !values(row, "dag_nodes").isEmpty());
        panel("dag", () -> {
            List<JSONValue> nodes = values(row, "dag_nodes");
            if (!nodes.isEmpty()) host.advancedOpsPanel.renderPactDagAndKanban(id, str(row, "pact_id"), nodes);
        }, fields(row, "dag_nodes", "pact_id"));
        String preferredTab = Host.consumePreferredCaseTab(id);
        if (preferredTab != null && !preferredTab.isEmpty()) {
            String normalizedPreferred = normalizeCaseTab(preferredTab);
            host.activeTabByCase.put(id, normalizedPreferred);
            Host.syncURL("/cases/" + URL.encodePathSegment(id) + "?tab=" + normalizedPreferred, true);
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
                    () -> Host.go(destRoute));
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
            Host.syncURL("/cases/" + URL.encodePathSegment(id) + "?tab=" + selected, false);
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
        String caseDetails = str(row, "details").trim();
        if (!caseDetails.isEmpty()) {
            HTMLElement detailsBox = add(root(), "div", "");
            detailsBox.className = "case-details-box";
            HTMLElement detailsHead = add(detailsBox, "div", "");
            detailsHead.className = "case-details-head";
            Icons.inline(detailsHead, Icons.FILE_LINES);
            add(detailsHead, "strong", Labels.t("cases.s198", "케이스 상세 요구사항"));
            HTMLElement detailsBody = add(detailsBox, "div", "");
            detailsBody.className = "case-details-body";
            renderMarkdown(detailsBody, caseDetails);
        }
        HTMLElement metricsGrid = add(root(), "div", "");
        metricsGrid.className = "case-metrics-grid";
        String caseWsId = str(row, "workspace_id").trim();
        if (!caseWsId.isEmpty()) field(metricsGrid, Labels.t("cases.workspace", "워크스페이스"), caseWsId);
        if (!str(row,"project_id").isEmpty()) field(metricsGrid, Labels.t("menu.projects","프로젝트"), str(row,"project_id"));
        String srcRoutineId = str(row, "source_routine_id").trim();
        String srcRoutineTitle = str(row, "source_routine_title").trim();
        if (!srcRoutineId.isEmpty()) {
            HTMLElement rtRow = add(metricsGrid, "div", "");
            rtRow.className = "field";
            HTMLElement rtLbl = add(rtRow, "span", "");
            rtLbl.className = "field-label";
            Icons.inline(rtLbl, Icons.ARROWS_ROTATE);
            rtLbl.appendChild(DomGlobal.document.createTextNode(Labels.t("cases.sourceRoutineLabel", "원본 자율 루틴")));
            HTMLElement rtChips = add(rtRow, "div", "");
            rtChips.className = "case-assign-chips";
            HTMLElement rtChip = add(rtChips, "small", "");
            rtChip.id = "case-source-routine-badge";
            rtChip.className = "case-seat-pill clickable-pill routine-source-badge";
            rtChip.setAttribute("data-tone", "warn");
            rtChip.setAttribute("data-source-routine-id", srcRoutineId);
            rtChip.setAttribute("role", "link");
            rtChip.setAttribute("tabindex", "0");
            Icons.inline(rtChip, Icons.ARROWS_ROTATE);
            String rtLabel = srcRoutineTitle.isEmpty() ? srcRoutineId : (srcRoutineTitle + " (" + srcRoutineId + ")");
            add(rtChip, "span", rtLabel).className = "pill-text";
            rtChip.addEventListener("click", evt -> Host.go("/agents"));
        }
        String targetRelId = str(row, "target_release_id").trim();
        boolean autoMergeOnVerify = bool(row, "auto_merge_on_verify");
        if (!targetRelId.isEmpty() || autoMergeOnVerify) {
            HTMLElement relRow = add(metricsGrid, "div", "");
            relRow.className = "field";
            HTMLElement relLbl = add(relRow, "span", "");
            relLbl.className = "field-label";
            Icons.inline(relLbl, Icons.ROCKET_SOLID);
            relLbl.appendChild(DomGlobal.document.createTextNode(Labels.t("cases.targetReleaseBadge", "릴리즈·자동 Merge")));
            HTMLElement relChips = add(relRow, "div", "");
            relChips.className = "case-assign-chips";
            if (!targetRelId.isEmpty()) {
                HTMLElement relChip = add(relChips, "small", "");
                relChip.id = "case-target-release-badge";
                relChip.className = "case-seat-pill clickable-pill";
                relChip.setAttribute("data-tone", "active");
                relChip.setAttribute("role", "link");
                relChip.setAttribute("tabindex", "0");
                Icons.inline(relChip, Icons.ROCKET_SOLID);
                add(relChip, "span", targetRelId).className = "pill-text";
                relChip.title = targetRelId;
                final String linkedRelId = targetRelId;
                relChip.addEventListener("click", evt -> Host.go("/releases/" + URL.encodePathSegment(linkedRelId)));
            }
            if (autoMergeOnVerify) {
                HTMLElement amChip = add(relChips, "small", "");
                amChip.id = "case-auto-merge-badge";
                amChip.className = "case-seat-pill";
                amChip.setAttribute("data-tone", "success");
                Icons.inline(amChip, Icons.CODE_BRANCH);
                add(amChip, "span", Labels.t("cases.autoMergeEnabledBadge", "검증 후 자동 Merge")).className = "pill-text";
            }
        }
        String detailAssignedSeat = str(row, "assigned_seat");
        String detailAssignedSess = str(row, "assigned_session");
        if (!detailAssignedSeat.isEmpty()) {
            HTMLElement assignRow = add(metricsGrid, "div", "");
            assignRow.className = "field";
            HTMLElement lbl = add(assignRow, "span", "");
            lbl.className = "field-label";
            Icons.inline(lbl, Icons.USERS);
            lbl.appendChild(DomGlobal.document.createTextNode(Labels.t("cases.s189", "컴패니언")));
            HTMLElement chips = add(assignRow, "div", "");
            chips.className = "case-assign-chips";
            HTMLElement seatChip = add(chips, "small", "");
            seatChip.className = "case-seat-pill clickable-pill";
            seatChip.setAttribute("data-tone", "neutral");
            seatChip.setAttribute("role", "link");
            seatChip.setAttribute("tabindex", "0");
            Icons.inline(seatChip, Icons.USERS);
            add(seatChip, "span", detailAssignedSeat).className = "pill-text";
            seatChip.title = detailAssignedSeat;
            final String targetSeatId = detailAssignedSeat;
            seatChip.addEventListener("click", evt -> Host.go("/companions/" + URL.encodePathSegment(targetSeatId)));
            if (!detailAssignedSess.isEmpty()) {
                host.appendSessionBadge(chips, detailAssignedSeat, detailAssignedSess, str(row, "goal"));
                assignRow.setAttribute("data-session-id", detailAssignedSess);
            }
        }
        host.populateCaseMetrics(metricsGrid, row, true);
        fieldWithIcon(metricsGrid, Labels.t("cases.s014", "증거 확보"), bool(row, "evidence_secured") ? Labels.t("cases.s015", "확보") : Labels.t("cases.s016", "대기"), Icons.FILE_LINES);
        String pactId = str(row, "pact_id");
        if (!pactId.isEmpty()) fieldWithIcon(metricsGrid, Labels.t("cases.s017", "실행 계획"), pactId, Icons.CODE_BRANCH);
        for (JSONValue gt : values(row, "gate_tasks")) {
            JSONObject task = gt.isObject();
            String ver = str(task, "producer_delegate") + " → " + str(task, "verifier_delegate");
            String status = bool(task, "passed") ? Labels.t("cases.s018", "검증 통과") : Labels.t("cases.s019", "실패");
            field(root(), Labels.t("cases.s020", "작업 ") + str(task, "task_id"), status + " (" + ver + ")");
        }
        for (JSONValue item : values(row, "decisions")) {
            JSONObject dec = item.isObject();
            if (dec != null) fieldMarkdown(root(), Labels.t("cases.s021", "결정 요청"), str(dec, "headline"));
        }
        if (!bool(row, "aborted") && (Host.canManage() || Host.canOperate())) {
            HTMLElement roBox = add(root(), "div", "");
            roBox.id = "case-release-options-box";
            roBox.className = "case-workspace-assign-box case-release-options-box";
            HTMLElement roRow = add(roBox, "div", "");
            roRow.className = "case-workspace-assign-row case-release-options-row";
            HTMLElement relSelect = add(roRow, "md-outlined-select", "");
            relSelect.id = "case-target-release-select";
            relSelect.setAttribute("label", Labels.t("cases.targetReleaseLabel", "대상 릴리즈 자동 편입 (선택)"));
            appendSelectOption(relSelect, "", Labels.t("cases.targetReleaseNone", "없음 (일반 케이스)"), targetRelId.isEmpty());
            boolean matchedCurrent = targetRelId.isEmpty();
            for (JSONValue rv : values(payload, "active_releases")) {
                JSONObject rel = rv.isObject();
                if (rel == null) continue;
                String rid = str(rel, "release_id").trim();
                if (rid.isEmpty()) continue;
                String ver = str(rel, "version").trim();
                String title = str(rel, "title").trim();
                String label = ver.isEmpty() ? rid : (ver + " · " + (title.isEmpty() ? rid : title));
                boolean isSel = rid.equals(targetRelId);
                if (isSel) matchedCurrent = true;
                appendSelectOption(relSelect, rid, label, isSel);
            }
            if (!matchedCurrent && !targetRelId.isEmpty()) {
                appendSelectOption(relSelect, targetRelId, targetRelId, true);
            }
            setFieldValue(relSelect, targetRelId);
            HTMLElement amWrap = add(roRow, "label", "");
            amWrap.className = "case-auto-merge-toggle is-compact" + (autoMergeOnVerify ? " is-active" : "");
            HTMLElement amLead = add(amWrap, "span", "");
            amLead.className = "case-auto-merge-lead";
            Icons.inline(amLead, Icons.CODE_BRANCH);
            add(amLead, "span", Labels.t("cases.autoMergeOnVerifyLabel", "검증 완료 시 PR 자동 Merge"));
            HTMLElement amSwitch = add(amWrap, "md-switch", "");
            amSwitch.id = "case-auto-merge-checkbox";
            amSwitch.setAttribute("icons", "");
            amSwitch.setAttribute("aria-label", Labels.t("cases.autoMergeOnVerifyLabel", "검증 완료 시 PR 자동 Merge"));
            SubscriptionBag detailRelBag = SubscriptionBag.forCurrentPage();
            BehaviorSubject<String> detailRelease$ = BehaviorSubject.behavior(targetRelId);
            BehaviorSubject<Boolean> detailAutoMerge$ = BehaviorSubject.behavior(!targetRelId.isEmpty() && autoMergeOnVerify);
            detailRelBag.add(RxBindings.bindReleaseAutoMergeGuard(
                    relSelect, amSwitch, amWrap, null,
                    Labels.t("cases.autoMergeRequiresReleaseHint", "대상 릴리즈를 선택하면 활성화됩니다 (미지정 시 main 직접 자동 머지 방지)."),
                    detailRelease$, detailAutoMerge$, null));
            final String targetCaseIdForRel = str(row, "case_id");
            HTMLElement saveRelBtn = actionWithIcon(roRow, Labels.t("cases.releaseOptionsSave", "옵션 저장"), () -> {
                String chosenRel = fieldValue(relSelect).trim();
                Host.updateCaseReleaseOptions(targetCaseIdForRel, chosenRel, !chosenRel.isEmpty() && CaseCreateForm.isSwitchSelected(amSwitch));
            }, false, Icons.CHECK, false);
            saveRelBtn.id = "case-release-options-save-btn";
        }
        if (caseWsId.isEmpty() && Host.canManage() && bool(payload, "can_assign_case_workspace")) {
            List<JSONValue> wsItems = values(payload, "workspaces");
            if (!wsItems.isEmpty()) {
                HTMLElement wsBox = add(root(), "div", "");
                wsBox.id = "case-assign-workspace-box";
                wsBox.className = "case-workspace-assign-box";
                HTMLElement wsHint = add(wsBox, "p", Labels.t("cases.workspaceUnassignedHint",
                        "워크스페이스가 미지정된 케이스입니다. 워크스페이스에 할당하면 해당 워크스페이스의 케이스 목록과 릴리즈에 포함할 수 있습니다."));
                wsHint.className = "case-workspace-assign-hint";
                HTMLElement wsRow = add(wsBox, "div", "");
                wsRow.className = "case-workspace-assign-row";
                HTMLElement wsSelect = add(wsRow, "md-outlined-select", "");
                wsSelect.id = "case-assign-workspace-select";
                wsSelect.setAttribute("label", Labels.t("cases.workspace", "워크스페이스"));
                boolean first = true;
                for (JSONValue val : wsItems) {
                    JSONObject wsObj = val.isObject();
                    if (wsObj == null) continue;
                    String optId = str(wsObj, "workspace_id").trim();
                    if (optId.isEmpty()) continue;
                    String optName = str(wsObj, "name").trim();
                    String optLabel = (!optName.isEmpty() && !optName.equals(optId)) ? (optName + " (" + optId + ")") : optId;
                    appendSelectOption(wsSelect, optId, optLabel, first);
                    first = false;
                }
                final String targetCaseId = str(row, "id");
                HTMLElement assignBtn = actionWithIcon(wsRow, Labels.t("cases.assignWorkspace", "워크스페이스 할당"), () -> {
                    String selectedWs = fieldValue(wsSelect).trim();
                    if (!selectedWs.isEmpty()) Host.assignCaseWorkspace(targetCaseId, selectedWs);
                }, true, Icons.CHECK, false);
                assignBtn.id = "case-assign-workspace-btn";
            }
        }
    }

    void renderDetailActions(String id, JSONObject row) {
        HTMLElement detailActions = add(root(), "footer", "");
        detailActions.className = "case-detail-footer";
        HTMLElement backBtn = actionWithIcon(detailActions, Labels.t("cases.s022", "목록으로"), () -> Host.go("/cases"), false, Icons.ARROW_LEFT, false);
        backBtn.classList.add("case-detail-back-btn");
        boolean isArchived = bool(row, "archived");
        boolean hasReports = bool(row, "can_export_retro") || bool(row, "can_publish_wiki");
        boolean canArchive = Host.canOperate() && (isArchived || bool(row, "can_archive"));
        if (!hasReports && !canArchive) return;
        HTMLElement reports = add(detailActions, "div", "");
        reports.className = "case-report-actions";
        if (canArchive) {
            HTMLElement archBtn = actionWithIcon(reports,
                    isArchived ? Labels.t("cases.unarchive", "아카이브 해제") : Labels.t("cases.archive", "아카이브"),
                    () -> Host.archiveCase(id, !isArchived),
                    false,
                    isArchived ? Icons.ROTATE_LEFT : Icons.BOX_ARCHIVE,
                    false);
            archBtn.classList.add(isArchived ? "unarchive-case-btn" : "archive-case-btn");
        }
        if (bool(row, "can_export_retro")) {
            actionWithIcon(reports, Labels.t("cases.s069", "보고서 발행 (Obsidian)"),
                    () -> Host.publishCaseReport(id, "obsidian", ""), false, Icons.FILE_LINES, false);
        }
        if (bool(row, "can_publish_wiki")) {
            actionWithIcon(reports, Labels.t("cases.s079", "보고서 발행 (Confluence)"),
                    () -> Host.publishCaseReport(id, "confluence", ""), false, Icons.EXTERNAL_LINK, false);
        }

    }

    static void setElementVisible(HTMLElement el, boolean visible) {
        if (el == null) return;
        boolean hidden = el.hasAttribute("hidden");
        if (visible == !hidden) return;
        if (visible) el.removeAttribute("hidden");
        else el.setAttribute("hidden", "");
    }

    boolean renderCaseLinkedIssues(HTMLElement container, String caseId, JSONObject payload) {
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

    void renderMidFlightSteeringCockpit(HTMLElement cardEl, String caseId, String state, JSONObject row, JSONObject payload, boolean focusSteer) {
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
                sb.append(str(ar, "seat_id")).append(" / ").append(str(ar, "delegate"));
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
                String targetPrefix = seat.isEmpty() ? "" : ("[" + seat + "] ");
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
        for (JSONValue sv : values(payload, "seats")) {
            JSONObject st = sv.isObject();
            if (st != null && caseZone.equals(str(st, "zone"))) matchingSeats.add(st);
        }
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
            appendSelectOption(seatSelect, sid, sid + " (" + str(st, "delegate") + ")", sel);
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
            Host.steerCase(caseId, req.toString(), r -> {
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
        HTMLElement inlineBack = actionWithIcon(actions, Labels.t("cases.s022", "목록으로"), () -> Host.go("/cases"), false, Icons.ARROW_LEFT, false);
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

    void renderCaseCardOutputSnippet(HTMLElement cardEl, List<JSONValue> activeRuns, List<JSONValue> recentOutputs) {
        String actor = "";
        String reqLine = "";
        String line = "";
        boolean isLive = false;
        for (int i = 0; i < activeRuns.size(); i++) {
            JSONObject ar = activeRuns.get(i).isObject();
            if (ar == null) continue;
            String hl = str(ar, "output_headline");
            if (hl.isEmpty()) hl = lastLines(str(ar, "latest_output"), 1);
            String rl = str(ar, "request_summary");
            if (!hl.isEmpty() || !rl.isEmpty()) {
                actor = str(ar, "seat_id") + " / " + str(ar, "delegate");
                reqLine = rl;
                line = hl;
                isLive = true;
                break;
            }
        }
        if (line.isEmpty() && reqLine.isEmpty() && !recentOutputs.isEmpty()) {
            JSONObject last = recentOutputs.get(recentOutputs.size() - 1).isObject();
            if (last != null) {
                String lastMode = str(last, "mode");
                boolean lastAutoPR = "auto_pr".equals(lastMode) || ("nerv".equals(str(last, "delegate")) && str(last, "run_id").contains("-pr-"));
                actor = lastAutoPR ? Labels.t("cases.autoPrActor", "NERV 자동 PR") : (str(last, "seat_id") + " / " + str(last, "delegate"));
                reqLine = lastAutoPR ? "" : str(last, "request_summary");
                line = str(last, "headline");
                if (line.isEmpty()) line = lastLines(str(last, "excerpt"), 1);
            }
        }
        if (line.isEmpty() && reqLine.isEmpty()) return;

        HTMLElement wrap = add(cardEl, "div", "");
        wrap.className = "case-output-preview";
        HTMLElement head = add(wrap, "div", "");
        head.className = "case-output-preview-head";
        add(head, "strong", Labels.t("cases.s165", "최근 출력") + (actor.isEmpty() ? "" : " (" + actor + ")"));
        if (isLive) {
            add(head, "small", Labels.t("cases.s159", "실시간 출력 중")).setAttribute("data-tone", "active");
        }
        if (!reqLine.isEmpty()) {
            add(wrap, "p", Labels.t("cases.s167", "받은 요청") + ": " + reqLine).className = "case-request-preview-line";
        }
        if (!line.isEmpty()) {
            add(wrap, "p", line).className = "case-output-preview-line";
        }
    }

    void renderRequestBlock(HTMLElement itemEl, String reqSummary, String reqPrompt) {
        String cleanSum = reqSummary == null ? "" : reqSummary.trim();
        String cleanPrompt = reqPrompt == null ? "" : reqPrompt.trim();
        if (cleanSum.isEmpty() && !cleanPrompt.isEmpty()) {
            cleanSum = lastLines(cleanPrompt, 1);
        }
        if (cleanSum.isEmpty()) return;

        HTMLElement reqBox = add(itemEl, "div", "");
        reqBox.className = "agent-request-block";
        add(reqBox, "span", Labels.t("cases.s167", "받은 요청") + ":").className = "agent-io-kicker";
        add(reqBox, "span", cleanSum).className = "agent-request-summary";
        if (!cleanPrompt.isEmpty() && (lineCount(cleanPrompt) > 1 || cleanPrompt.length() > cleanSum.length() + 12)) {
            HTMLDetailsElement reqExp = (HTMLDetailsElement) DomGlobal.document.createElement("details");
            reqExp.className = "agent-output-expand agent-request-expand";
            add(reqExp, "summary", Labels.t("cases.s168", "전달된 요청 전문 펼치기"));
            HTMLElement reqFullBox = add(reqExp, "div", "");
            reqFullBox.className = "agent-output-full";
            renderMarkdown(reqFullBox, cleanPrompt);
            reqBox.appendChild(reqExp);
        }
    }

    void renderCurrentTaskBlock(HTMLElement itemEl, String taskId, String mode) {
        String label = taskId == null ? "" : taskId.trim();
        if (label.isEmpty() && "investigate".equals(mode)) {
            label = Labels.t("cases.s006", "원인 및 해법 조사");
        }
        if (label.isEmpty()) return;
        HTMLElement taskBox = add(itemEl, "div", "");
        taskBox.className = "agent-request-block agent-current-task-block";
        add(taskBox, "span", Labels.t("cases.s179", "현재 작업") + ":").className = "agent-io-kicker";
        add(taskBox, "code", label);
    }

    void renderAgentOutputFeed(HTMLElement parent, List<JSONValue> activeRuns, List<JSONValue> recentOutputs) {
        panelAt(parent, "feed", () -> {
            HTMLElement feed = add(root(), "div", "");
            feed.id = "case-agent-output-feed";
            feed.className = "agent-output-feed";

            HTMLElement head = add(feed, "div", "");
            head.className = "agent-output-feed-head";
            HTMLElement title = add(head, "div", "");
            title.className = "agent-output-feed-title";
            Icons.inline(title, Icons.FILE_LINES);
            add(title, "span", Labels.t("cases.s157", "실행 상세 (받은 요청 / 현재 작업 / 최근 출력)"));
            add(head, "small", Labels.t("cases.s158", "에이전트 출력 원문, 미검증")).setAttribute("data-tone", "warn");

            outputList = add(feed, "div", "");
            outputList.className = "agent-output-list";
        });
        int displayed = 0;
        for (int i = 0; i < activeRuns.size(); i++) {
            JSONObject ar = activeRuns.get(i).isObject();
            if (ar == null) continue;
            String rawOut = str(ar, "latest_output");
            if (rawOut.isEmpty()) rawOut = str(ar, "output_headline");
            String reqSum = str(ar, "request_summary");
            String reqFull = str(ar, "request_prompt");
            if (rawOut.isEmpty() && reqSum.isEmpty() && reqFull.isEmpty()) continue;
            displayed++;
            String key = str(ar, "run_id");
            String arSessTitle = host.resolveCaseSessionTitle(str(ar, "seat_id"), str(ar, "session_id"), "");
            HTMLElement item = panelAt(outputList, "live/" + (key.isEmpty() ? i : key), () -> renderLiveOutput(ar, reqSum, reqFull),
                    fields(ar, "seat_id", "delegate", "task_id", "session_id", "mode", "waiting_for_peers", "compacting", "compaction_note"), arSessTitle, reqSum, reqFull);
            updateLiveOutput(item, rawOut);
        }

        int shown = 0;
        for (int i = recentOutputs.size() - 1; i >= 0 && shown < 10; i--) {
            JSONObject ro = recentOutputs.get(i).isObject();
            if (ro == null) continue;
            String excerpt = str(ro, "report");
            if (excerpt.isEmpty()) excerpt = str(ro, "excerpt");
            if (excerpt.isEmpty()) excerpt = str(ro, "headline");
            String reqSum = str(ro, "request_summary");
            String reqFull = str(ro, "request_prompt");
            if (excerpt.isEmpty() && reqSum.isEmpty() && reqFull.isEmpty()) continue;
            displayed++;
            shown++;
            final String text = excerpt;
            String key = str(ro, "output_id");
            String roSessTitle = host.resolveCaseSessionTitle(str(ro, "seat_id"), str(ro, "session_id"), "");
            panelAt(outputList, "history/" + (key.isEmpty() ? i : key), () -> renderOutputHistory(ro, text, reqSum, reqFull), ro, roSessTitle);
        }

        if (displayed == 0) panelAt(outputList, "empty-feed", () ->
                add(root(), "p", Labels.t("cases.s164", "아직 기록된 에이전트 요청 및 출력이 없습니다. 원인 조사 또는 셀 실행이 시작되면 전달된 요청과 최근 출력이 여기에 실시간 표시됩니다."))
                        .className = "agent-output-empty");
    }

    HTMLElement outputList;

    void renderLiveOutput(JSONObject ar, String reqSum, String reqFull) {
        HTMLElement item = add(root(), "div", "");
        item.className = "agent-output-item";
        item.setAttribute("data-live-run", "true");
        HTMLElement meta = add(item, "div", "");
        meta.className = "agent-output-meta";
        String who = str(ar, "seat_id") + " / " + str(ar, "delegate");
        if (!str(ar, "task_id").isEmpty()) who += " [" + str(ar, "task_id") + "]";
        add(meta, "strong", who);
        String arSess = str(ar, "session_id");
        if (!arSess.isEmpty()) {
            host.appendSessionBadge(meta, str(ar, "seat_id"), arSess, "");
        }
        if (bool(ar, "compacting")) {
            HTMLElement badge = add(meta, "small", "↯ " + Labels.t("cases.compacting", "컨텍스트 압축 중"));
            badge.setAttribute("data-tone", "warn");
            String note = str(ar, "compaction_note");
            if (!note.isEmpty()) badge.title = note;
        } else {
            add(meta, "small", bool(ar, "waiting_for_peers") ? Labels.t("cases.peerWait", "동료 응답 대기") : Labels.t("cases.s159", "실시간 출력 중")).setAttribute("data-tone", "active");
        }

        renderRequestBlock(item, reqSum, reqFull);
        renderCurrentTaskBlock(item, str(ar, "task_id"), str(ar, "mode"));
        add(item, "span", Labels.t("cases.s165", "최근 출력") + ":").className = "agent-io-kicker agent-response-label";
        add(item, "div", "").className = "agent-output-tail";
        HTMLDetailsElement exp = (HTMLDetailsElement) DomGlobal.document.createElement("details");
        exp.className = "agent-output-expand agent-response-expand";
        add(exp, "summary", Labels.t("cases.s163", "최근 출력 전문 펼치기"));
        add(exp, "div", "").className = "agent-output-full";
        item.appendChild(exp);
        bindOutputExpandToggle(item, exp);
    }

    void updateLiveOutput(HTMLElement item, String text) {
        String clean = text == null ? "" : text.trim();
        String tail = markdownTail(clean, 4);
        HTMLElement tailEl = (HTMLElement) item.querySelector(":scope > .agent-output-tail");
        HTMLDetailsElement exp = (HTMLDetailsElement) item.querySelector(":scope > details.agent-response-expand");
        HTMLElement fullEl = exp == null ? null : (HTMLElement) exp.querySelector(":scope > .agent-output-full");
        boolean expandedTextAvailable = isExpandedOutputNeeded(clean, tail);
        if (!expandedTextAvailable && exp != null && exp.open) {
            exp.open = false;
        }
        renderMarkdownIfChanged(tailEl, tail);
        renderMarkdownIfChanged(fullEl, expandedTextAvailable ? clean : "");
        setElementVisible((HTMLElement) item.querySelector(":scope > .agent-response-label"), !clean.isEmpty());
        setElementVisible(exp, expandedTextAvailable);
        syncOutputExpandState(item, exp);
    }

    void renderOutputHistory(JSONObject ro, String text, String reqSum, String reqFull) {
        HTMLElement item = add(root(), "div", "");
        item.className = "agent-output-item";
        String status = str(ro, "status");
        String mode = str(ro, "mode");
        boolean isAutoPR = "auto_pr".equals(mode) || ("nerv".equals(str(ro, "delegate")) && str(ro, "run_id").contains("-pr-"));
        boolean isAssessment = "assessment".equals(mode);
        item.setAttribute("data-output-status", status);
        item.setAttribute("data-output-kind", isAutoPR ? "auto_pr" : (isAssessment ? "assessment" : "agent"));

        HTMLElement meta = add(item, "div", "");
        meta.className = "agent-output-meta";
        String who;
        if (isAutoPR) {
            who = Labels.t("cases.autoPrActor", "NERV 자동 PR");
        } else if (isAssessment) {
            who = Labels.t("cases.assessmentActor", "판정 심사 (Judge)");
        } else {
            who = str(ro, "seat_id") + " / " + str(ro, "delegate");
            if (!str(ro, "task_id").isEmpty()) who += " [" + str(ro, "task_id") + "]";
        }
        add(meta, "strong", who);
        String roSess = str(ro, "session_id");
        if (!isAutoPR && !roSess.isEmpty()) {
            host.appendSessionBadge(meta, str(ro, "seat_id"), roSess, "");
        }

        String badgeText;
        String badgeTone;
        if (isAutoPR) {
            badgeText = Labels.t("cases.autoPrBadge", "PR 자동 생성");
            badgeTone = "done";
        } else if (isAssessment) {
            badgeText = "incomplete".equals(status)
                    ? Labels.t("cases.reviewIncomplete", "보완 필요")
                    : Labels.t("cases.assessmentBadge", "완료 검토");
            badgeTone = "incomplete".equals(status) ? "warn" : "neutral";
        } else {
            badgeText = "interrupted".equals(status) ? Labels.t("cases.s161", "실행 중단됨")
                    : ("failed".equals(status) ? Labels.t("cases.s162", "실행 실패") : Labels.t("cases.s160", "실행 완료"));
            badgeTone = "interrupted".equals(status) ? "warn" : ("failed".equals(status) ? "error" : "done");
            if ("incomplete".equals(status)) { badgeText = Labels.t("cases.reviewIncomplete", "보완 필요"); badgeTone = "warn"; }
        }
        add(meta, "small", badgeText).setAttribute("data-tone", badgeTone);

        if (!isAutoPR && !isAssessment) {
            renderRequestBlock(item, reqSum, reqFull);
            renderCurrentTaskBlock(item, str(ro, "task_id"), mode);
        }
        String clean = text == null ? "" : text.trim();
        if (!clean.isEmpty()) {
            if (!isAutoPR && !isAssessment) {
                add(item, "span", Labels.t("cases.s165", "최근 출력") + ":").className = "agent-io-kicker agent-response-label";
            }
            String tail = markdownTail(clean, 3);
            HTMLElement tailEl = add(item, "div", "");
            tailEl.className = "agent-output-tail";
            renderMarkdownIfChanged(tailEl, tail);
            if (isExpandedOutputNeeded(clean, tail)) {
                HTMLDetailsElement exp = (HTMLDetailsElement) DomGlobal.document.createElement("details");
                exp.className = "agent-output-expand agent-response-expand";
                add(exp, "summary", Labels.t("cases.s163", "최근 출력 전문 펼치기"));
                HTMLElement fullEl = add(exp, "div", "");
                fullEl.className = "agent-output-full";
                renderMarkdownIfChanged(fullEl, clean);
                item.appendChild(exp);
                bindOutputExpandToggle(item, exp);
            }
        }
    }

    static void bindOutputExpandToggle(HTMLElement item, HTMLDetailsElement exp) {
        if (item == null || exp == null) return;
        exp.addEventListener("toggle", evt -> syncOutputExpandState(item, exp));
        syncOutputExpandState(item, exp);
    }

    static void syncOutputExpandState(HTMLElement item, HTMLDetailsElement exp) {
        if (item == null) return;
        HTMLElement tailEl = (HTMLElement) item.querySelector(":scope > .agent-output-tail");
        String rawTail = tailEl == null ? null : tailEl.getAttribute("data-md-raw");
        boolean hasText = rawTail != null && !rawTail.isEmpty();
        boolean canExpand = exp != null && !exp.hasAttribute("hidden");
        boolean isExpanded = canExpand && exp.open;
        if (exp != null) {
            HTMLElement summaryEl = (HTMLElement) exp.querySelector(":scope > summary");
            setTextIfChanged(summaryEl, isExpanded
                    ? Labels.t("cases.outputCollapse", "최근 출력 전문 접기")
                    : Labels.t("cases.s163", "최근 출력 전문 펼치기"));
        }
        setElementVisible(tailEl, hasText && !isExpanded);
    }

    static void renderMarkdownIfChanged(HTMLElement container, String markdown) {
        if (container == null) return;
        String next = markdown == null ? "" : markdown;
        String prev = container.getAttribute("data-md-raw");
        if (next.equals(prev) && (next.isEmpty() || container.firstElementChild != null)) return;
        container.setAttribute("data-md-raw", next);
        container.textContent = "";
        if (!next.isEmpty()) {
            renderMarkdown(container, next);
        }
    }

    static boolean isExpandedOutputNeeded(String fullText, String tailText) {
        if (fullText == null || fullText.isEmpty()) return false;
        String normFull = fullText.replace("\r\n", "\n").replace('\r', '\n').trim();
        String normTail = tailText == null ? "" : tailText.replace("\r\n", "\n").replace('\r', '\n').trim();
        if (normFull.isEmpty()) return false;
        return !normFull.equals(normTail) || normFull.length() > 320;
    }

    static String markdownTail(String text, int maxLines) {
        if (text == null) return "";
        String normalized = text.replace("\r\n", "\n").replace('\r', '\n').trim();
        if (normalized.isEmpty()) return "";
        String[] lines = normalized.split("\n", -1);
        int contentCount = 0;
        int startIdx = 0;
        for (int i = lines.length - 1; i >= 0; i--) {
            String trimmed = lines[i].trim();
            if (!trimmed.isEmpty() && !trimmed.startsWith("```")) {
                contentCount++;
                if (contentCount >= maxLines) {
                    startIdx = i;
                    break;
                }
            }
        }
        if (contentCount < maxLines) {
            return normalized;
        }
        boolean inFence = false;
        String fenceHeader = "";
        for (int i = 0; i < startIdx; i++) {
            String trimmed = lines[i].trim();
            if (trimmed.startsWith("```")) {
                if (!inFence) {
                    inFence = true;
                    fenceHeader = trimmed;
                } else {
                    inFence = false;
                    fenceHeader = "";
                }
            }
        }
        while (startIdx < lines.length && lines[startIdx].trim().isEmpty()) {
            startIdx++;
        }
        StringBuilder sb = new StringBuilder();
        if (inFence) {
            if (startIdx < lines.length && lines[startIdx].trim().startsWith("```")) {
                startIdx++;
                while (startIdx < lines.length && lines[startIdx].trim().isEmpty()) {
                    startIdx++;
                }
            } else {
                sb.append(fenceHeader);
            }
        } else if (startIdx > 0 && startIdx < lines.length && lines[startIdx].trim().indexOf('|') >= 0) {
            int tableTop = startIdx;
            while (tableTop > 0) {
                String above = lines[tableTop - 1].trim();
                if (above.isEmpty() || above.indexOf('|') < 0 || above.startsWith("```")) break;
                tableTop--;
            }
            if (tableTop + 1 < lines.length && startIdx > tableTop + 1 && isMarkdownTableSeparator(lines[tableTop + 1].trim())) {
                sb.append(lines[tableTop]).append('\n').append(lines[tableTop + 1]);
            }
        }
        for (int i = startIdx; i < lines.length; i++) {
            if (sb.length() > 0) sb.append('\n');
            sb.append(lines[i]);
        }
        return sb.toString().trim();
    }

    static boolean isMarkdownTableSeparator(String sep) {
        if (sep.isEmpty() || sep.indexOf('|') < 0 || sep.indexOf('-') < 0) return false;
        String s = sep;
        if (s.startsWith("|")) s = s.substring(1);
        if (s.endsWith("|")) s = s.substring(0, s.length() - 1);
        String[] cells = s.split("\\|", -1);
        if (cells.length == 0) return false;
        for (String raw : cells) {
            String c = raw.trim();
            if (c.isEmpty()) return false;
            int st = c.startsWith(":") ? 1 : 0;
            int en = c.endsWith(":") ? c.length() - 1 : c.length();
            if (en <= st) return false;
            for (int k = st; k < en; k++) {
                if (c.charAt(k) != '-') return false;
            }
        }
        return true;
    }

    void renderReadOnlyOutputHistory(HTMLElement cardEl, List<JSONValue> recentOutputs) {
        if (recentOutputs.isEmpty()) return;
        HTMLDetailsElement box = (HTMLDetailsElement) DomGlobal.document.createElement("details");
        box.className = "inquiry-box";
        HTMLElement sum = add(box, "summary", "");
        sum.className = "form-summary";
        Icons.inline(sum, Icons.FILE_LINES);
        add(sum, "span", Labels.t("cases.s166", "에이전트 수신 요청 및 수행 출력 이력"));
        feedParent = add(box, "div", "");
        cardEl.appendChild(box);
    }

    static int lineCount(String text) {
        if (text == null || text.isEmpty()) return 0;
        int n = 1;
        for (int i = 0; i < text.length(); i++) {
            if (text.charAt(i) == '\n') n++;
        }
        return n;
    }

    static String lastLines(String text, int maxLines) {
        if (text == null) return "";
        String trimmed = text.trim();
        if (trimmed.isEmpty()) return "";
        String[] parts = trimmed.split("\\r?\\n");
        List<String> nonEmpty = new ArrayList<>();
        for (String p : parts) {
            if (!p.trim().isEmpty()) nonEmpty.add(p);
        }
        if (nonEmpty.isEmpty()) return trimmed;
        int start = Math.max(0, nonEmpty.size() - maxLines);
        StringBuilder sb = new StringBuilder();
        for (int i = start; i < nonEmpty.size(); i++) {
            if (sb.length() > 0) sb.append('\n');
            sb.append(nonEmpty.get(i));
        }
        return sb.toString();
    }

}
