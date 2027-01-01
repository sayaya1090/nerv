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

    HTMLElement detailCard, detailWorkspace, detailMain, detailSidebar, inlineDecisionSlot;
    HTMLElement sidebarSummarySlot, sidebarSolveSlot, sidebarPeersSlot, mobileStickyBar;
    HTMLElement overview, issues, artifacts, runs, runsControls, plan, feedParent;
    String visibleDetailTab;
    private Runnable activeSolveTrigger;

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
            Cases.currentGateway.syncURL("/work/cases/" + URL.encodePathSegment(id) + "?tab=runs", true);
        }

        panel("detail-layout", () -> {
            HTMLElement crumb = add(root(), "nav", "");
            crumb.className = "depth-crumb case-detail-crumb";
            crumb.setAttribute("aria-label", Labels.t("cases.s011", "계층 경로"));
            String rawBack = Labels.t("cases.s012", "← 전체 케이스");
            HTMLElement backBtn = add(crumb, "md-text-button", rawBack.startsWith("← ") ? rawBack.substring(2) : rawBack);
            backBtn.className = "crumb-back";
            Icons.slot(backBtn, "icon", Icons.ARROW_LEFT);
            backBtn.addEventListener("click", evt -> Cases.currentGateway.go("/work"));
            add(crumb, "span", "›").className = "crumb-sep";
            add(crumb, "strong", id + Labels.t("cases.s013", " 상세")).className = "crumb-current";

            HTMLElement c = card(id, str(row, "goal"), stateLabel(state));
            c.classList.add("case-detail-shell");
            c.setAttribute("data-case-detail", id);
            detailCard = c;

            // Compact HUD header strip: verification banner (when applicable) + lineage + primary CTA in one tight band
            HTMLElement headerBand = add(c, "div", "");
            headerBand.className = "case-detail-header-band";
            JSONObject detailVerifyTarget = obj(row, "verification_target");
            String detailVerifyRel = detailVerifyTarget == null ? "" : str(detailVerifyTarget, "release_id").trim();
            if (!detailVerifyRel.isEmpty()) {
                String detailVerifyMs = str(detailVerifyTarget, "milestone_id").trim();
                HTMLElement vBanner = add(headerBand, "div", "");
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
            HTMLElement metaRow = add(headerBand, "div", "");
            metaRow.className = "case-header-meta-row";
            HTMLElement lineageSlot = add(metaRow, "div", "");
            lineageSlot.className = "case-lineage-slot";
            HTMLElement headerAssigneeSlot = add(metaRow, "div", "");
            headerAssigneeSlot.id = "case-header-assignee-slot";
            headerAssigneeSlot.className = "case-header-assignee-slot";
            HTMLElement ctaBar = add(metaRow, "div", "");
            ctaBar.id = "case-primary-cta-bar";
            ctaBar.className = "case-primary-cta-bar";

            HTMLElement stage = add(headerBand, "div", "");
            stage.className = "case-stage-summary";

            // CASE-NERV-1447: Full-width tabs directly below the header, above workspace + sidebar
            HTMLElement tabBar = add(c, "md-tabs", "");
            tabBar.className = "case-detail-tabs";
            String[][] tabs = new String[][]{
                    {"overview", Labels.t("cases.tab.overview", "개요")},
                    {"runs", Labels.t("cases.tab.runs", "실행 및 제어")},
                    {"resources", Labels.t("cases.tab.resources", "연결 자료")}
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

            // 2-column desktop workspace: tab content (left) + sticky status/solve sidebar (right)
            detailWorkspace = add(c, "div", "");
            detailWorkspace.className = "case-detail-workspace";
            detailWorkspace.setAttribute("data-layout", "2col");

            detailMain = add(detailWorkspace, "div", "");
            detailMain.className = "case-detail-main";

            inlineDecisionSlot = add(detailMain, "div", "");
            inlineDecisionSlot.id = "case-inline-decision-slot";
            inlineDecisionSlot.className = "case-inline-decision-slot";

            overview = section(detailMain, "overview");
            runs = section(detailMain, "runs");
            HTMLElement sessionCtrlSlot = add(runs, "div", "");
            sessionCtrlSlot.id = "case-session-controls";
            sessionCtrlSlot.className = "case-session-controls-slot";
            feedParent = add(runs, "div", "");
            feedParent.className = "case-runs-feed-slot";
            runsControls = add(runs, "div", "");
            runsControls.className = "case-runs-controls-slot";
            issues = section(detailMain, "issues");
            artifacts = section(detailMain, "artifacts");
            plan = section(detailMain, "plan");

            detailSidebar = add(detailWorkspace, "aside", "");
            detailSidebar.className = "case-detail-sidebar";
            detailSidebar.setAttribute("aria-label", Labels.t("cases.sidebar.aria", "케이스 상태 및 제어"));
            HTMLDetailsElement sidebarDisclosure = (HTMLDetailsElement) DomGlobal.document.createElement("details");
            sidebarDisclosure.className = "case-sidebar-disclosure";
            if (DomGlobal.window.innerWidth >= 1080) {
                sidebarDisclosure.open = true;
            }
            HTMLElement disclosureSum = add(sidebarDisclosure, "summary", "");
            disclosureSum.className = "case-sidebar-disclosure-summary";
            Icons.inline(disclosureSum, Icons.GEARS);
            add(disclosureSum, "span", Labels.t("cases.sidebar.mobileSummary", "상태 요약 및 실행 설정"));
            HTMLElement disclosureBody = add(sidebarDisclosure, "div", "");
            disclosureBody.className = "case-sidebar-disclosure-body";
            detailSidebar.appendChild(sidebarDisclosure);

            sidebarSummarySlot = add(disclosureBody, "div", "");
            sidebarSummarySlot.id = "case-sidebar-summary-slot";
            sidebarSummarySlot.className = "case-sidebar-slot";
            sidebarSolveSlot = add(disclosureBody, "div", "");
            sidebarSolveSlot.id = "case-sidebar-solve-slot";
            sidebarSolveSlot.className = "case-sidebar-slot";
            sidebarPeersSlot = add(disclosureBody, "div", "");
            sidebarPeersSlot.id = "case-sidebar-peers-slot";
            sidebarPeersSlot.className = "case-sidebar-slot";

            detailFooter = add(c, "div", "");
            detailFooter.className = "case-detail-actions";

            mobileStickyBar = add(c, "div", "");
            mobileStickyBar.id = "case-mobile-sticky-bar";
            mobileStickyBar.className = "case-mobile-sticky-bar";
            mobileStickyBar.setAttribute("role", "region");
            mobileStickyBar.setAttribute("aria-label", Labels.t("cases.mobileSticky.aria", "핵심 작업"));

            visibleDetailTab = null;
        }, id);
        elemental2.dom.Element title = detailCard.querySelector("h2");
        if (!str(row, "goal").equals(title.textContent)) title.textContent = str(row, "goal");
        elemental2.dom.Element badge = detailCard.querySelector("header small");
        if (badge != null && !stateLabel(state).equals(badge.textContent)) badge.textContent = stateLabel(state);
        HTMLElement headerAssigneeHost = (HTMLElement) detailCard.querySelector("#case-header-assignee-slot");
        if (headerAssigneeHost != null) {
            String headerSeatId = str(row, "assigned_seat").trim();
            String headerSeatLabel = headerSeatId.isEmpty()
                    ? Labels.t("cases.header.unassigned", "담당 미지정")
                    : seatDisplayName(payload, headerSeatId);
            panelAt(headerAssigneeHost, "header-assignee", panelRoot -> {
                if (!headerSeatId.isEmpty()) {
                    HTMLElement btn = add(panelRoot, "button", "");
                    btn.setAttribute("type", "button");
                    btn.className = "case-header-assignee-chip clickable-pill";
                    btn.title = headerSeatId;
                    Icons.inline(btn, Icons.USERS, "xs");
                    add(btn, "span", headerSeatLabel);
                    btn.addEventListener("click", evt -> Cases.currentGateway.go("/companions/" + URL.encodePathSegment(headerSeatId)));
                } else {
                    HTMLElement span = add(panelRoot, "span", "");
                    span.className = "case-header-assignee-chip is-unassigned";
                    Icons.inline(span, Icons.USERS, "xs");
                    add(span, "span", headerSeatLabel);
                }
            }, headerSeatId, headerSeatLabel);
        }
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
        List<JSONObject> openDecisions = new ArrayList<>();
        for (JSONValue item : values(row, "decisions")) {
            JSONObject dec = item.isObject();
            if (dec != null && !bool(dec, "resolved") && !str(dec, "decision_id").isEmpty()) {
                openDecisionIds.add(str(dec, "decision_id"));
                openDecisions.add(dec);
            }
        }
        if (inlineDecisionSlot != null) {
            JSONObject snapshots = obj(row, "decision_snapshots");
            panelAt(inlineDecisionSlot, "inline-decisions", panelRoot -> renderInlineDecisions(panelRoot, id, openDecisions, snapshots),
                    id, state, snapshots, stripVolatileTimestamps(row.get("decisions")), Cases.currentGateway.canOperate(), Cases.currentGateway.canManage());
        }
        HTMLElement ctaBarHost = (HTMLElement) detailCard.querySelector("#case-primary-cta-bar");
        boolean isArchived = bool(row, "archived");
        boolean isAborted = bool(row, "aborted");
        boolean canTriggerSolve = Cases.currentGateway.canOperate()
                && str(row, "parent_case").isEmpty()
                && (!"closed".equals(state) || isAborted);
        boolean headerHasPrimarySolve = openDecisionIds.isEmpty()
                && (isAborted || (!"cell_running".equals(state)
                        && !"downhill".equals(state)
                        && !"verified".equals(state)))
                && canTriggerSolve;
        Runnable triggerPrimarySolve = () -> {
            if (activeSolveTrigger != null) {
                activeSolveTrigger.run();
            } else {
                Cases.currentGateway.solveCase(id, str(row, "assigned_seat"), str(row, "assigned_session"), "", "", false, jsonStr -> {});
            }
        };
        if (ctaBarHost != null) {
            panelAt(ctaBarHost, "primary-cta", panelRoot -> {
                HTMLElement actionsWrap = add(panelRoot, "div", "");
                actionsWrap.className = "case-cta-actions";
                if (!openDecisionIds.isEmpty()) {
                    actionWithIcon(actionsWrap, Labels.t("cases.cta.decideInline", "인라인 결정"),
                            () -> {
                                if (inlineDecisionSlot != null) inlineDecisionSlot.scrollIntoView();
                            }, true, Icons.BELL_EXCLAMATION, false);
                    actionWithIcon(actionsWrap, Labels.t("cases.cta.openInbox", "수신함에서 결정하기"),
                            () -> Cases.currentGateway.go("/inbox"), false, Icons.INBOX, false);
                } else if (!isAborted && ("cell_running".equals(state) || "downhill".equals(state))) {
                    actionWithIcon(actionsWrap, Labels.t("cases.cta.viewRuns", "실시간 실행 보기"),
                            () -> selectTab(id, "runs", true, true), true, Icons.BOLT, false);
                } else if (!isAborted && "verified".equals(state)) {
                    actionWithIcon(actionsWrap, Labels.t("cases.cta.openReleases", "릴리즈로 이동"),
                            () -> Cases.currentGateway.go("/releases"), true, Icons.ROCKET_SOLID, false);
                    if (!isArchived && (Cases.currentGateway.canManage() || Cases.currentGateway.canOperate())) {
                        actionWithIcon(actionsWrap, Labels.t("cases.cta.archive", "아카이브"),
                                () -> Cases.currentGateway.archiveCase(id, true), false, Icons.BOX_ARCHIVE, false);
                    }
                } else if (headerHasPrimarySolve) {
                    String solveLabel = isAborted
                            ? Labels.t("cases.solveRerunBtn", "다시 수행")
                            : Labels.t("cases.solveBtnShort", "수행 맡기기");
                    HTMLElement headerSolveBtn = actionWithIcon(actionsWrap, solveLabel,
                            triggerPrimarySolve, true, Icons.ROCKET_SOLID, false);
                    headerSolveBtn.id = "solve-case-btn";
                    headerSolveBtn.setAttribute("data-solve-trigger", "header");
                    if (isAborted) headerSolveBtn.setAttribute("data-solve-resume", "true");
                    headerSolveBtn.setAttribute("title", Labels.t("cases.solveBtn", "컴패니언에게 끝까지 수행 맡기기"));
                } else {
                    actionWithIcon(actionsWrap, Labels.t("cases.cta.startRun", "수행 탭 열기"),
                            () -> selectTab(id, "runs", true, true), true, Icons.BOLT, false);
                }
            }, id, state, isAborted, openDecisionIds.size(), isArchived, headerHasPrimarySolve);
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
        if (sidebarSummarySlot != null) {
            panelAt(sidebarSummarySlot, "sidebar-summary", panelRoot -> renderSidebarSummary(panelRoot, id, state, row, payload),
                    id, state, finalized, seatDisplayName(payload, str(row, "assigned_seat")), resolvedDetailSess,
                    stableFields(row, "assigned_seat", "assigned_session", "target_release_id", "auto_merge_on_verify", "appetite", "aborted"));
        }
        if (sidebarPeersSlot != null) {
            panelAt(sidebarPeersSlot, "sidebar-peers", panelRoot -> renderSidebarPeers(panelRoot, row),
                    row.get("parent_case"), stripVolatileTimestamps(row.get("peer_work")));
        }
        if (Cases.currentGateway.canOperate() && str(row,"parent_case").isEmpty()) {
            HTMLElement solveHost = sidebarSolveSlot != null ? sidebarSolveSlot : overview;
            panelAt(solveHost, "solve", panelRoot -> host.renderAutonomousSolvePanel(panelRoot, id, row, payload, headerHasPrimarySolve, r -> activeSolveTrigger = r),
                    routing, runTargets, recentTargets, headerHasPrimarySolve,
                    stableFields(row, "state", "aborted", "zone", "assigned_seat", "assigned_session", "goal", "protected_paths_allowed", "protected_paths_pending"));
            if (!finalized) {
                panelAt(runsControls, "controls", panelRoot -> renderMidFlightSteeringCockpit(panelRoot, id, state, row, payload, focusSteer),
                        routing, runTargets, recentTargets, stableFields(row, "state", "zone", "assigned_seat", "assigned_session", "dag_nodes", "steering_notes"));
            }
            if (Cases.currentGateway.canManage()) panelAt(plan, "execution", panelRoot -> host.advancedOpsPanel.renderAdvancedCaseOpsPanel(panelRoot, id, row, payload),
                    routing, runTargets, recentTargets, stableFields(payload, "execution_enabled", "investigate_enabled"),
                    stableFields(row, "state", "aborted", "zone", "assigned_seat", "assigned_session", "goal", "steering_notes", "pact_id", "pact_ratified", "can_ratify_pact", "ratify_decision_id"));
        } else {
            activeSolveTrigger = null;
        }
        if (mobileStickyBar != null) {
            boolean hideSticky = !openDecisionIds.isEmpty();
            if (hideSticky) mobileStickyBar.setAttribute("hidden", "");
            else mobileStickyBar.removeAttribute("hidden");
            panelAt(mobileStickyBar, "mobile-sticky",
                    panelRoot -> renderMobileStickyActions(panelRoot, id, state, openDecisionIds, active, finalized, isAborted, headerHasPrimarySolve, triggerPrimarySolve),
                    id, state, isAborted, openDecisionIds.size(), active.size(), finalized, headerHasPrimarySolve);
        }
        if (feedParent != null) {
            outputRenderer.renderAgentOutputFeed(feedParent, Cases.currentGateway.canOperate() && !finalized ? active : new ArrayList<>(), recent);
        }
        int runsCount = active.size() + recent.size() + values(row, "steering_notes").size();
        int resourcesCount = values(row, "submitted_results").size() + linked.size() + values(row, "doc_refs").size() + values(row, "published_docs").size();
        updateDetailTabLabel("runs", Labels.t("cases.tab.runs", "실행 및 제어"), runsCount);
        updateDetailTabLabel("resources", Labels.t("cases.tab.resources", "연결 자료"), resourcesCount);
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
            Cases.currentGateway.syncURL("/work/cases/" + URL.encodePathSegment(id) + "?tab=" + normalizedPreferred, true);
        } else if (!focusSteer) {
            String urlTab = readCaseTabQueryParam();
            String defaultTab = !urlTab.isEmpty()
                    ? urlTab
                    : defaultTabForState(state, !active.isEmpty(), !openDecisionIds.isEmpty());
            if (!host.activeTabByCase.containsKey(id) || !urlTab.isEmpty()) {
                host.activeTabByCase.put(id, defaultTab);
            }
        }
        selectTab(id, host.activeTabByCase.getOrDefault(id, "overview"), true, false);
    }

    static String defaultTabForState(String state, boolean hasActiveRuns, boolean hasOpenDecisions) {
        if (hasOpenDecisions || "blocked_on_decision".equals(state)) return "overview";
        if ("cell_running".equals(state) || "downhill".equals(state) || hasActiveRuns) return "runs";
        return "overview";
    }

    private void renderInlineDecisions(HTMLElement holder, String caseId, List<JSONObject> openDecisions, JSONObject snapshots) {
        if (openDecisions == null || openDecisions.isEmpty()) return;
        boolean canDecide = Cases.currentGateway.canOperate() || Cases.currentGateway.canManage();
        HTMLElement panel = add(holder, "section", "");
        panel.className = "case-inline-decision-card";
        panel.setAttribute("role", "region");
        panel.setAttribute("aria-label", Labels.t("cases.inlineDecision.title", "대기 중인 결정"));
        HTMLElement head = add(panel, "div", "");
        head.className = "case-inline-decision-head";
        Icons.inline(head, Icons.BELL_EXCLAMATION);
        add(head, "strong", Labels.t("cases.inlineDecision.title", "대기 중인 결정") + " (" + openDecisions.size() + ")");
        HTMLElement inboxLink = add(head, "button", Labels.t("cases.cta.openInbox", "수신함에서 결정하기"));
        inboxLink.setAttribute("type", "button");
        inboxLink.className = "case-inline-link-btn";
        inboxLink.addEventListener("click", evt -> Cases.currentGateway.go("/inbox"));

        for (JSONObject dec : openDecisions) {
            String decId = str(dec, "decision_id");
            String headline = str(dec, "headline");
            String context = str(dec, "context");
            String snapshot = snapshots == null ? "" : str(snapshots, decId).trim();
            HTMLElement rowEl = add(panel, "div", "");
            rowEl.className = "case-inline-decision-item";
            rowEl.setAttribute("data-decision-id", decId);
            HTMLElement hl = add(rowEl, "div", "");
            hl.className = "case-inline-decision-headline";
            renderMarkdown(hl, headline.isEmpty() ? decId : headline);
            if (!context.isEmpty()) {
                HTMLElement ctx = add(rowEl, "p", context);
                ctx.className = "case-inline-decision-context";
            }
            List<JSONValue> options = values(dec, "options");
            HTMLElement optRow = add(rowEl, "div", "");
            optRow.className = "case-inline-decision-options";
            if (canDecide && !options.isEmpty()) {
                boolean first = true;
                for (JSONValue ov : options) {
                    JSONObject opt = ov.isObject();
                    if (opt == null) continue;
                    String optId = str(opt, "id");
                    if (optId.isEmpty()) optId = str(opt, "option_id");
                    String optLabel = str(opt, "label");
                    if (optLabel.isEmpty()) optLabel = optId;
                    final String chosenOpt = optId;
                    final String chosenLabel = optLabel;
                    boolean approval = "high".equals(str(dec, "risk_tier")) && values(dec, "approve_options").stream()
                            .anyMatch(v -> v.isString() != null && chosenOpt.equals(v.isString().stringValue()));
                    HTMLElement btn = actionWithIcon(optRow, chosenLabel, () -> {
                        if (approval && !snapshot.isEmpty()) {
                            StringBuilder review = new StringBuilder(chosenLabel);
                            for (JSONValue item : values(dec, "tried_and_evidence")) {
                                if (item.isString() != null) review.append("\n").append(item.isString().stringValue());
                            }
                            Cases.currentGateway.confirmApproval(caseId, decId, chosenOpt, review.toString(), snapshot);
                        } else {
                            Cases.currentGateway.resolveQuick(caseId, decId, chosenOpt, snapshot, "");
                        }
                    }, first, first ? Icons.CHECK : Icons.ARROW_RIGHT, false);
                    btn.setAttribute("data-inline-decision-option", chosenOpt);
                    first = false;
                }
            } else if (canDecide) {
                actionWithIcon(optRow, Labels.t("cases.inlineDecision.approve", "승인"),
                        () -> Cases.currentGateway.resolveQuick(caseId, decId, "approve", snapshot, ""), true, Icons.CHECK, false);
                actionWithIcon(optRow, Labels.t("cases.inlineDecision.reject", "반려"),
                        () -> Cases.currentGateway.resolveQuick(caseId, decId, "reject", snapshot, ""), false, Icons.BAN, false);
            } else {
                add(optRow, "small", Labels.t("cases.inlineDecision.readOnly", "열람 전용 권한입니다.")).className = "case-inline-readonly";
            }
        }
    }

    private void renderSidebarSummary(HTMLElement holder, String caseId, String state, JSONObject row, JSONObject payload) {
        HTMLElement box = add(holder, "section", "");
        box.className = "case-sidebar-card";
        HTMLElement head = add(box, "div", "");
        head.className = "case-sidebar-head";
        add(head, "span", Labels.t("cases.sidebar.status", "상태 요약")).className = "case-sidebar-eyebrow";
        HTMLElement stBadge = add(head, "span", stateLabel(state));
        stBadge.className = "case-sidebar-state-badge";
        stBadge.setAttribute("data-state", state);

        String seatId = str(row, "assigned_seat").trim();
        String sessId = str(row, "assigned_session").trim();
        if (!seatId.isEmpty()) {
            HTMLElement seatLine = add(box, "div", "");
            seatLine.className = "case-sidebar-row";
            add(seatLine, "span", Labels.t("cases.s189", "컴패니언")).className = "case-sidebar-k";
            HTMLElement seatVal = add(seatLine, "button", seatDisplayName(payload, seatId));
            seatVal.setAttribute("type", "button");
            seatVal.className = "case-inline-link-btn";
            seatVal.addEventListener("click", evt -> Cases.currentGateway.go("/companions/" + URL.encodePathSegment(seatId)));
        }
        if (!sessId.isEmpty()) {
            HTMLElement sessLine = add(box, "div", "");
            sessLine.className = "case-sidebar-row";
            add(sessLine, "span", Labels.t("cases.sidebar.session", "세션")).className = "case-sidebar-k";
            add(sessLine, "code", sessId).className = "case-sidebar-code";
        }

        // Time / Cost appetite progress bars + +15m extend button
        JSONObject appetite = obj(row, "appetite");
        if (appetite != null) {
            double usedMin = num(appetite, "elapsed_minutes");
            double maxMin = num(appetite, "max_minutes");
            double usedCost = num(appetite, "spent_usd");
            double maxCost = num(appetite, "max_cost_usd");
            if (maxMin > 0 || maxCost > 0) {
                HTMLElement budgetBox = add(box, "div", "");
                budgetBox.className = "case-sidebar-budget";
                if (maxMin > 0) {
                    appendBudgetMeter(budgetBox, Labels.t("cases.sidebar.timeBudget", "시간 예산"),
                            Math.round(usedMin) + " / " + Math.round(maxMin) + "m", Math.min(100.0, (usedMin / maxMin) * 100.0), Icons.CLOCK);
                }
                if (maxCost > 0) {
                    appendBudgetMeter(budgetBox, Labels.t("cases.sidebar.costBudget", "비용 예산"),
                            "$" + (Math.round(usedCost * 100.0) / 100.0) + " / $" + (Math.round(maxCost * 100.0) / 100.0),
                            Math.min(100.0, (usedCost / maxCost) * 100.0), Icons.CHART_COLUMN);
                }
                if ((Cases.currentGateway.canOperate() || Cases.currentGateway.canManage()) && !bool(row, "aborted") && !"verified".equals(state) && !"closed".equals(state)) {
                    HTMLElement extBtn = add(budgetBox, "button", "");
                    extBtn.setAttribute("type", "button");
                    extBtn.className = "case-sidebar-extend-btn nerv-icon-inline";
                    Icons.inline(extBtn, Icons.PLUS, "xs");
                    add(extBtn, "span", Labels.t("cases.sidebar.extend15m", "+15분 연장"));
                    extBtn.addEventListener("click", evt -> Cases.currentGateway.extendCaseBudget(caseId, 15));
                }
            }
        }

        String relId = str(row, "target_release_id").trim();
        boolean autoMerge = bool(row, "auto_merge_on_verify");
        if (!relId.isEmpty() || autoMerge) {
            HTMLElement relLine = add(box, "div", "");
            relLine.className = "case-sidebar-row";
            HTMLElement relK = add(relLine, "span", "");
            relK.className = "case-sidebar-k nerv-icon-inline";
            Icons.inline(relK, Icons.ROCKET_SOLID, "xs");
            add(relK, "span", Labels.t("cases.targetReleaseBadge", "릴리즈·자동 Merge"));
            HTMLElement relWrap = add(relLine, "div", "");
            relWrap.className = "case-sidebar-chips";
            if (!relId.isEmpty()) {
                HTMLElement relBtn = add(relWrap, "button", relId);
                relBtn.setAttribute("type", "button");
                relBtn.className = "case-inline-link-btn";
                relBtn.addEventListener("click", evt -> Cases.currentGateway.go("/releases/" + URL.encodePathSegment(relId)));
            }
            if (autoMerge) {
                add(relWrap, "span", Labels.t("cases.autoMergeEnabledBadge", "검증 후 자동 Merge")).className = "case-sidebar-pill is-ok";
            }
        }
    }

    private static void appendBudgetMeter(HTMLElement parent, String label, String valueText, double pct, Icons.Icon icon) {
        HTMLElement item = add(parent, "div", "");
        item.className = "case-budget-meter";
        HTMLElement row = add(item, "div", "");
        row.className = "case-budget-meter-head";
        HTMLElement lblWrap = add(row, "span", "");
        lblWrap.className = "nerv-icon-inline";
        if (icon != null) Icons.inline(lblWrap, icon, "xs");
        add(lblWrap, "span", label);
        add(row, "strong", valueText);
        HTMLElement track = add(item, "div", "");
        track.className = "case-budget-track";
        HTMLElement fill = add(track, "div", "");
        fill.className = "case-budget-fill" + (pct >= 90 ? " is-danger" : (pct >= 75 ? " is-warn" : ""));
        fill.style.setProperty("width", Math.max(2, Math.round(pct)) + "%");
    }

    private void renderSidebarPeers(HTMLElement holder, JSONObject row) {
        String parent = str(row, "parent_case").trim();
        List<JSONValue> jobs = values(row, "peer_work");
        if (parent.isEmpty() && jobs.isEmpty()) return;
        HTMLElement box = add(holder, "section", "");
        box.className = "case-sidebar-card case-sidebar-peers";
        add(box, "span", Labels.t("cases.sidebar.peers", "피어 협업")).className = "case-sidebar-eyebrow";
        if (!parent.isEmpty()) {
            HTMLElement pRow = add(box, "div", "");
            pRow.className = "case-peer-row";
            add(pRow, "span", Labels.t("cases.requestedBy", "요청한 케이스")).className = "case-sidebar-k";
            host.caseLink(pRow, parent, parent);
        }
        for (JSONValue val : jobs) {
            JSONObject job = val.isObject();
            if (job == null) continue;
            String childId = str(job, "child_case").trim();
            String toSeat = str(job, "to").trim();
            String rawStatus = str(job, "status").trim();
            String statusText = Labels.t("cases.peer." + rawStatus, rawStatus);
            boolean failed = bool(job, "failed");
            HTMLElement item = add(box, "div", "");
            item.className = "case-peer-row";
            if (!childId.isEmpty()) {
                host.caseLink(item, childId + (toSeat.isEmpty() ? "" : " · " + toSeat), childId);
            } else {
                add(item, "span", (str(job, "node").isEmpty() ? "" : str(job, "node") + "/") + toSeat);
            }
            HTMLElement st = add(item, "span", failed ? (statusText + " · " + Labels.t("cases.peer.failure", "작업 실패")) : statusText);
            st.className = "case-sidebar-pill" + (failed ? " is-error" : ("delivering".equals(rawStatus) || "done".equals(rawStatus) ? " is-ok" : " is-warn"));
        }
    }

    private void renderMobileStickyActions(HTMLElement holder, String id, String state, List<String> openDecisionIds, List<JSONValue> activeRuns, boolean finalized, boolean isAborted, boolean headerHasPrimarySolve, Runnable triggerPrimarySolve) {
        if (!openDecisionIds.isEmpty()) {
            // Header actionsWrap already surfaces inline decision + inbox CTA; avoid duplicate stacked decide CTA on mobile.
            holder.setAttribute("hidden", "");
            return;
        }
        if (!isAborted && ("cell_running".equals(state) || "downhill".equals(state) || !activeRuns.isEmpty()) && !finalized) {
            actionWithIcon(holder, Labels.t("cases.cta.viewRuns", "실시간 실행 보기"),
                    () -> selectTab(id, "runs", true, true), true, Icons.BOLT, false);
            if (!activeRuns.isEmpty() && (Cases.currentGateway.canOperate() || Cases.currentGateway.canManage())) {
                JSONObject firstRun = activeRuns.get(0).isObject();
                if (firstRun != null && !str(firstRun, "run_id").isEmpty()) {
                    String runId = str(firstRun, "run_id");
                    String seatId = str(firstRun, "seat_id");
                    String startedAt = str(firstRun, "started_at");
                    actionWithIcon(holder, Labels.t("cases.stopRun", "중단"),
                            () -> Cases.currentGateway.requestStopRun(runId, id, seatId, seatId, Labels.t("cases.s159", "실시간 출력 중"), startedAt),
                            false, Icons.BAN, false);
                }
            }
            return;
        }
        if (!isAborted && "verified".equals(state)) {
            actionWithIcon(holder, Labels.t("cases.cta.openReleases", "릴리즈로 이동"),
                    () -> Cases.currentGateway.go("/releases"), true, Icons.ROCKET_SOLID, false);
            return;
        }
        if (headerHasPrimarySolve && triggerPrimarySolve != null) {
            String solveLabel = isAborted
                    ? Labels.t("cases.solveRerunBtn", "다시 수행")
                    : Labels.t("cases.solveBtnShort", "수행 맡기기");
            HTMLElement stickySolveBtn = actionWithIcon(holder, solveLabel,
                    triggerPrimarySolve, true, Icons.ROCKET_SOLID, false);
            stickySolveBtn.setAttribute("data-solve-trigger", "mobile-sticky");
            if (isAborted) stickySolveBtn.setAttribute("data-solve-resume", "true");
            HTMLElement optsBtn = actionWithIcon(holder, Labels.t("cases.solveAdvOptions", "고급 실행 옵션"),
                    () -> {
                        if (detailSidebar != null) {
                            elemental2.dom.Element disc = detailSidebar.querySelector(".case-sidebar-disclosure");
                            if (disc instanceof HTMLDetailsElement) ((HTMLDetailsElement) disc).open = true;
                            elemental2.dom.Element adv = detailSidebar.querySelector("details.case-solve-adv");
                            if (adv instanceof HTMLDetailsElement) ((HTMLDetailsElement) adv).open = true;
                            detailSidebar.scrollIntoView();
                        }
                    }, false, Icons.GEARS, false);
            optsBtn.setAttribute("data-mobile-sticky-options", "true");
            return;
        }
        actionWithIcon(holder, Labels.t("cases.mobileSticky.rerun", "실행 및 제어"),
                () -> selectTab(id, "runs", true, true), true, Icons.BOLT, false);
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
            Cases.currentGateway.syncURL("/work/cases/" + URL.encodePathSegment(id) + "?tab=" + selected, false);
        }
        elemental2.dom.Element tabBar = detailCard.querySelector("md-tabs.case-detail-tabs");
        elemental2.dom.NodeList<elemental2.dom.Element> buttons = detailCard.querySelectorAll("[data-case-tab]");
        boolean tabChanged = !selected.equals(visibleDetailTab);
        boolean animateTab = tabChanged && visibleDetailTab != null && !visibleDetailTab.isEmpty() && detailCard != null && detailCard.isConnected;
        if (tabChanged) {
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
        final String targetTab = selected;
        Runnable applyTabPanels = () -> {
            boolean isOverview = "overview".equals(targetTab);
            boolean isRuns = "runs".equals(targetTab);
            boolean isResources = "resources".equals(targetTab);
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
        };
        if (animateTab) {
            Cases.currentGateway.animateHeightChange(detailCard, applyTabPanels::run);
        } else {
            applyTabPanels.run();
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
