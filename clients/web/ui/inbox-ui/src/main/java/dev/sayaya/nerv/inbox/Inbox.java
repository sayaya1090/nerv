package dev.sayaya.nerv.inbox;

import dev.sayaya.nerv.components.EntityLinks;
import dev.sayaya.nerv.components.Icons;
import dev.sayaya.nerv.components.Labels;
import dev.sayaya.nerv.components.Live;
import dev.sayaya.nerv.components.SessionSuggestBox;
import dev.sayaya.nerv.components.SubscriptionBag;
import dev.sayaya.rx.Observable;
import jsinterop.base.JsPropertyMap;

import com.google.gwt.core.client.EntryPoint;
import com.google.gwt.http.client.URL;
import com.google.gwt.json.client.JSONArray;
import com.google.gwt.json.client.JSONObject;
import com.google.gwt.json.client.JSONString;
import com.google.gwt.json.client.JSONValue;
import dev.sayaya.nerv.bridge.DecisionKind;
import dev.sayaya.nerv.bridge.RiskTier;
import dev.sayaya.nerv.bridge.Host;
import elemental2.core.JsDate;
import elemental2.dom.DomGlobal;
import elemental2.dom.Element;
import elemental2.dom.HTMLDetailsElement;
import elemental2.dom.HTMLElement;
import elemental2.dom.KeyboardEvent;
import jsinterop.base.Js;

import java.util.ArrayList;
import java.util.HashMap;
import java.util.HashSet;
import java.util.LinkedHashSet;
import java.util.List;
import java.util.Map;
import java.util.Set;
import java.util.function.Consumer;

import static dev.sayaya.nerv.components.View.*;

public class Inbox implements EntryPoint {
    final InboxGateway gateway;
    static InboxGateway currentGateway = new HostInboxGateway();

    public Inbox() {
        this(new HostInboxGateway());
    }

    Inbox(InboxGateway gateway) {
        this.gateway = gateway != null ? gateway : new HostInboxGateway();
        currentGateway = this.gateway;
    }
    enum InboxSurface {
        PAGE,
        DRAWER;
        boolean isDrawer() { return this == DRAWER; }
    }

    // Expire client-cached tokens 10 minutes before the server's 2-hour TTL so operators can re-mint seamlessly.
    private static final double EVIDENCE_TOKEN_MAX_AGE_MS = 110.0 * 60.0 * 1000.0;

    final Set<String> collapsedEvidenceGates = new HashSet<>();
    final Set<String> failedEvidenceGates = new HashSet<>();
    final Map<String, String> evidenceTokens = new HashMap<>();
    final Map<String, Double> evidenceTokenMintedAtMs = new HashMap<>();
    final Set<String> expandedInquiries = new HashSet<>();
    final Set<String> expandedDirectives = new HashSet<>();
    final Set<String> expandedProposalEdits = new HashSet<>();
    final Map<String, String> draftInstructions = new HashMap<>();
    final Map<String, String> draftProposalGoals = new HashMap<>();
    final Map<String, String> draftProposalDetails = new HashMap<>();
    final Map<String, String> draftProposalPaths = new HashMap<>();
    final Map<String, String> draftProposalCriteria = new HashMap<>();
    final Map<String, String> draftProposalChecks = new HashMap<>();
    final Map<String, String> draftProposalSeats = new HashMap<>();
    final Map<String, String> draftProposalMinutes = new HashMap<>();
    final Map<String, String> draftProposalReleases = new HashMap<>();
    final Map<String, Boolean> draftProposalAutoMerge = new HashMap<>();
    final Map<String, String> draftProposalProjects = new HashMap<>();
    final Map<String, String> draftProposalWorkspaces = new HashMap<>();
    final Map<String, String> draftProposalBranches = new HashMap<>();
    final Map<String, String> draftProposalTargetCases = new HashMap<>();
    final Map<String, String> draftProposalSnapshots = new HashMap<>();
    final Map<String, Set<String>> draftProposalEditedFields = new HashMap<>();
    final Map<String, JSONObject> draftProposalConflicts = new HashMap<>();
    final Map<String, String> draftProposalErrors = new HashMap<>();
    final Map<String, String> draftDirectiveSeats = new HashMap<>();
    final Map<String, String> draftDirectiveSessions = new HashMap<>();
    final Map<String, String> draftDirectives = new HashMap<>();
    final Map<String, String> draftQuestions = new HashMap<>();
    final Map<String, String> draftSeats = new HashMap<>();
    final Map<String, String> draftSessions = new HashMap<>();
    final Map<String, String> draftHandoffReports = new HashMap<>();
    final Map<String, String[]> pendingQuestions = new HashMap<>();
    final Map<String, String[]> failedQuestions = new HashMap<>();
    String activeFilter = "all";
    final Set<String> selectedBatchKeys = new LinkedHashSet<>();
    String latestSnapshotToken = "";
    List<String> currentVisibleBatchKeys = new ArrayList<>();
    Map<String, JSONObject> currentBatchEligibleRows = new HashMap<>();
    String lastPageSource = "";
    String lastPageDetail = "";
    JSONObject currentPayload = null;
    Runnable batchToolbarSync = null;
    final InboxRemotePanel remotePanel = new InboxRemotePanel(this);
    final InboxDecisionCard decisionCard = new InboxDecisionCard(this);

    String currentSnapshotToken() {
        return latestSnapshotToken == null ? "" : latestSnapshotToken;
    }

    private static final Set<String> VOLATILE_TIMESTAMP_KEYS = new HashSet<>(
            java.util.Arrays.asList("updated_at", "checked_at", "observed_at", "fetched_at", "last_checked_at", "refreshed_at", "at")
    );

    static JSONValue stripVolatileTimestamps(JSONValue val) {
        if (val == null || val.isNull() != null) return val;
        JSONObject obj = val.isObject();
        if (obj != null) {
            JSONObject clean = new JSONObject();
            for (String k : obj.keySet()) {
                if (VOLATILE_TIMESTAMP_KEYS.contains(k)) continue;
                clean.put(k, stripVolatileTimestamps(obj.get(k)));
            }
            return clean;
        }
        JSONArray arr = val.isArray();
        if (arr != null) {
            JSONArray clean = new JSONArray();
            for (int i = 0; i < arr.size(); i++) {
                clean.set(i, stripVolatileTimestamps(arr.get(i)));
            }
            return clean;
        }
        return val;
    }

    private static String resolveDecisionSeat(JSONObject payload, String id, String caseId) {
        JSONObject caseSeatsMap = obj(payload, "case_seats");
        String seat = caseSeatsMap == null ? "" : str(caseSeatsMap, caseId).trim();
        if (!seat.isEmpty()) return seat;
        JSONObject assigneesMap = obj(payload, "assignees");
        if (assigneesMap != null) {
            for (JSONValue sv : values(assigneesMap, id)) {
                if (sv.isString() != null && !sv.isString().stringValue().trim().isEmpty()) {
                    return sv.isString().stringValue().trim();
                }
            }
        }
        return "";
    }

    private static String buildDecisionPanelSignature(JSONObject payload, JSONObject row, String id, String caseId) {
        JSONObject sig = new JSONObject();
        sig.put("row", stripVolatileTimestamps(row));
        for (String name : new String[]{"inquiries", "assignees", "ci_reports", "gitops_reports", "canary_reports", "doc_refs", "decision_contexts", "proposal_drafts", "case_links", "case_sessions", "case_seats"}) {
            JSONObject map = obj(payload, name);
            String key = name.equals("case_links") || name.equals("case_sessions") || name.equals("case_seats") ? caseId : id;
            if (map != null && map.get(key) != null) {
                sig.put(name, stripVolatileTimestamps(map.get(key)));
            }
        }
        String assignedSeat = resolveDecisionSeat(payload, id, caseId);
        if (!assignedSeat.isEmpty()) {
            JSONObject dossiers = obj(payload, "seat_dossiers");
            if (dossiers != null && dossiers.get(assignedSeat) != null) {
                sig.put("seat_dossier", stripVolatileTimestamps(dossiers.get(assignedSeat)));
            }
        }
        return sig.toString();
    }

    private static void syncBatchCheckboxInPlace(Element cardEl, boolean checked) {
        if (cardEl == null) return;
        Element cb = cardEl.querySelector(".inbox-batch-check");
        if (cb == null) return;
        Js.asPropertyMap(cb).set("checked", checked);
        if (checked) cb.setAttribute("checked", "");
        else cb.removeAttribute("checked");
    }

    private static void syncAgentRuntimeBadgeInPlace(Element cardEl, JSONObject payload, String seatId, String sessionId) {
        if (cardEl == null || seatId == null || seatId.isEmpty()) return;
        Element badge = cardEl.querySelector(".agent-runtime-badge");
        if (badge == null) return;
        String state = resolveSeatRuntimeState(payload, seatId, sessionId);
        if (!state.equals(badge.getAttribute("data-runtime-state"))) {
            badge.setAttribute("data-runtime-state", state);
        }
        String tip = agentRuntimeTooltip(state);
        if (!tip.equals(badge.getAttribute("title"))) {
            badge.setAttribute("title", tip);
        }
        setTextIfChanged(badge.querySelector(".agent-runtime-label"), agentRuntimeLabel(state));
    }

    private void syncAllBatchCheckboxesInPlace() {
        elemental2.dom.NodeList<Element> boxes = DomGlobal.document.querySelectorAll(".inbox-batch-check[data-batch-key]");
        for (int i = 0; i < boxes.length; i++) {
            Element cb = boxes.getAt(i);
            String k = cb.getAttribute("data-batch-key");
            boolean checked = k != null && selectedBatchKeys.contains(k);
            Js.asPropertyMap(cb).set("checked", checked);
            if (checked) cb.setAttribute("checked", "");
            else cb.removeAttribute("checked");
        }
    }

    private static void reconcileDrawerItem(HTMLElement container, String itemKey, String itemSig, Map<String, HTMLElement> existing, List<HTMLElement> ordered, java.util.function.Consumer<HTMLElement> renderer) {
        HTMLElement slot = existing.remove(itemKey);
        if (slot != null && itemSig.equals(slot.getAttribute("data-drawer-item-sig"))) {
            ordered.add(slot);
            return;
        }
        if (slot == null) {
            slot = (HTMLElement) DomGlobal.document.createElement("div");
            slot.className = "inbox-drawer-slot";
            slot.setAttribute("data-drawer-item-key", itemKey);
        } else {
            while (slot.firstChild != null) slot.removeChild(slot.firstChild);
        }
        slot.setAttribute("data-drawer-item-sig", itemSig);
        renderer.accept(slot);
        ordered.add(slot);
    }

    @jsinterop.annotations.JsFunction
    @FunctionalInterface
    interface DecisionActionsRenderHook {
        void render(HTMLElement container, String payloadJson, String rowJson, String caseId, String decisionId);
    }

    public void onModuleLoad() {
        Observable<String> inv$ = Live.evidenceInvalidations();
        if (inv$ != null) {
            inv$.subscribe(this::clearToken);
        } else {
            Inbox.currentGateway.onEvidenceInvalidated(this::clearToken);
        }
        Inbox.currentGateway.register("inbox", this::render);
        Inbox.currentGateway.register("inbox_drawer", this::renderDrawer);
        DecisionActionsRenderHook actionsHook = (container, payloadJson, rowJson, caseId, decisionId) -> {
            if (container == null) return;
            JSONObject payload = parse(payloadJson);
            JSONObject row = parse(rowJson);
            String cid = caseId == null ? "" : caseId;
            String did = decisionId == null ? "" : decisionId;
            String cardKey = cid + "/" + did;
            InboxDecisionActions actions = new InboxDecisionActions(this);
            actions.renderManualDirectiveBox(container, cid, did, cardKey, str(row, "kind"), row, currentSnapshotToken(), payload, obj(payload, "assignees"));
            actions.renderInquiryBox(container, cid, did, cardKey, row, false, payload, obj(payload, "inquiries"), obj(payload, "assignees"));
        };
        Js.asPropertyMap(DomGlobal.window).set("__nervInboxRenderDecisionActions", actionsHook);
    }

    boolean hasFreshToken(String cardKey) {
        String tok = evidenceTokens.get(cardKey);
        if (tok == null || tok.isEmpty()) return false;
        Double mintedAt = evidenceTokenMintedAtMs.get(cardKey);
        if (mintedAt == null) return false;
        return (JsDate.now() - mintedAt) < EVIDENCE_TOKEN_MAX_AGE_MS;
    }

    void clearToken(String cardKey) {
        if ("*".equals(cardKey)) {
            evidenceTokens.clear();
            evidenceTokenMintedAtMs.clear();
            collapsedEvidenceGates.clear();
            failedEvidenceGates.clear();
            return;
        }
        evidenceTokens.remove(cardKey);
        evidenceTokenMintedAtMs.remove(cardKey);
        collapsedEvidenceGates.remove(cardKey);
        failedEvidenceGates.remove(cardKey);
    }

    static String filterCategoryForDecisionKind(String kind) {
        DecisionKind k = DecisionKind.fromWire(kind);
        if (k.isCaseProposal()) return DecisionKind.CASE_PROPOSE.wire();
        if (k == DecisionKind.DEPLOY_APPROVE) return DecisionKind.DEPLOY_APPROVE.wire();
        if (k == DecisionKind.PROTECTED_PATHS) return DecisionKind.PROTECTED_PATHS.wire();
        return "other";
    }

    static boolean isHighRiskOrRestrictedKind(String kind) {
        if (kind == null) return false;
        DecisionKind k = DecisionKind.fromWire(kind);
        if (k == DecisionKind.DECLASSIFY || k == DecisionKind.DEPLOY_APPROVE
                || k == DecisionKind.PROTECTED_PATHS || k == DecisionKind.PACT_RATIFY) {
            return true;
        }
        switch (kind) {
            case "tainted_merge_approve":
            case "contract_retire":
            case "untaint_approve":
                return true;
            default:
                return false;
        }
    }

    static String resolveBatchApproveOption(JSONObject row) {
        if (row == null) return "";
        String rec = str(row, "recommendation").trim();
        if (!rec.isEmpty() && isApprovalChoice(row, rec) && !"answer_text".equals(rec)) {
            return rec;
        }
        for (JSONValue v : values(row, "options")) {
            JSONObject opt = v.isObject();
            if (opt == null) continue;
            String optId = str(opt, "option_id").trim();
            if (!optId.isEmpty() && !"answer_text".equals(optId) && isApprovalChoice(row, optId)) {
                return optId;
            }
        }
        return "";
    }

    static boolean isBatchApproveEligible(JSONObject row) {
        if (row == null) return false;
        if (bool(row, "resolved") || obj(row, "repair") != null) return false;
        String riskTier = str(row, "risk_tier").trim();
        if (RiskTier.HIGH.matches(riskTier)) return false;
        String kind = str(row, "kind").trim();
        if (isHighRiskOrRestrictedKind(kind)) return false;
        return !resolveBatchApproveOption(row).isEmpty();
    }

    void syncBatchToolbar() {
        if (batchToolbarSync != null) batchToolbarSync.run();
    }

    private void render(String source, String detail) {
        lastPageSource = source;
        lastPageDetail = detail == null ? "" : detail;
        renderSurface(InboxSurface.PAGE, null, source, lastPageDetail);
    }

    private void renderDrawer(String source, String containerId) {
        String targetId = (containerId == null || containerId.trim().isEmpty()) ? "inbox-drawer-body" : containerId.trim();
        Element el = DomGlobal.document.getElementById(targetId);
        if (el == null) return;
        renderSurface(InboxSurface.DRAWER, Js.uncheckedCast(el), source, "");
    }

    private void renderSurface(InboxSurface surface, HTMLElement drawerContainer, String source, String detail) {
        InboxSurface effSurface = surface == null ? InboxSurface.PAGE : surface;
        if (!effSurface.isDrawer()) {
            SubscriptionBag pageBag = SubscriptionBag.forCurrentPage();
            Observable<JsPropertyMap<Object>> inboxSlice$ = Live.inboxSlice();
            if (inboxSlice$ != null) {
                pageBag.add(inboxSlice$.skip(1).subscribe(slice -> {
                    String key = Live.text(slice, "key");
                    if (!key.isEmpty()) Live.mark("data-decision-id", key, "updated");
                }));
            }
        }
        JSONObject payload = parse(source);
        currentPayload = payload;
        String freshSnap = str(payload, "snapshot_token");
        if (!freshSnap.isEmpty()) latestSnapshotToken = freshSnap;
        Map<String, HTMLElement> drawerExisting = new HashMap<>();
        List<HTMLElement> drawerOrdered = new ArrayList<>();
        if (effSurface.isDrawer() && drawerContainer != null) {
            elemental2.dom.NodeList<Element> prevSlots = drawerContainer.querySelectorAll(":scope > .inbox-drawer-slot[data-drawer-item-key]");
            for (int i = 0; i < prevSlots.length; i++) {
                Element el = prevSlots.getAt(i);
                if (el instanceof HTMLElement) {
                    String k = el.getAttribute("data-drawer-item-key");
                    if (k != null && !k.isEmpty()) drawerExisting.put(k, (HTMLElement) el);
                }
            }
            Element loadingOrEmpty = drawerContainer.querySelector(":scope > .inbox-drawer-empty");
            if (loadingOrEmpty != null) loadingOrEmpty.remove();
        }
        List<JSONObject> decisionRows = new ArrayList<>();
        Set<String> activeKeys = new HashSet<>();
        Set<String> allBatchEligibleKeys = new HashSet<>();
        Map<String, JSONObject> batchEligibleRows = new HashMap<>();
        int countCasePropose = 0, countDeployApprove = 0, countProtectedPaths = 0, countOther = 0;

        for (JSONValue value : values(payload, "items")) {
            JSONObject row = value.isObject();
            if (row == null) continue;
            if (effSurface.isDrawer() && bool(row, "resolved")) continue;
            String id = str(row, "decision_id"), caseId = str(row, "case_id");
            String cardKey = caseId + "/" + id;
            activeKeys.add(cardKey);
            decisionRows.add(row);
            String cat = filterCategoryForDecisionKind(str(row, "kind"));
            if ("case_propose".equals(cat)) countCasePropose++;
            else if ("deploy_approve".equals(cat)) countDeployApprove++;
            else if ("protected_paths".equals(cat)) countProtectedPaths++;
            else countOther++;
            if (!effSurface.isDrawer() && isBatchApproveEligible(row)) {
                allBatchEligibleKeys.add(cardKey);
                batchEligibleRows.put(cardKey, row);
            }
        }
        List<JSONValue> handoffs = values(payload, "remote_requests");
        List<JSONValue> orgProposals = values(payload, "org_proposals");
        boolean canApproveOrg = bool(payload, "can_approve_org_proposals");
        List<JSONObject> incompleteProvisions = new ArrayList<>();
        for (JSONValue value : values(payload, "org_provisions")) {
            JSONObject prov = value.isObject();
            if (prov == null) continue;
            if (!"completed".equals(str(prov, "state"))) {
                incompleteProvisions.add(prov);
            }
        }
        int countHandoff = handoffs.size();
        countOther += orgProposals.size() + incompleteProvisions.size();
        int totalAll = decisionRows.size() + countHandoff + orgProposals.size() + incompleteProvisions.size();

        if (!effSurface.isDrawer()) {
            String search = DomGlobal.window.location.search;
            if (search != null && search.contains("filter=")) {
                String raw = search.startsWith("?") ? search.substring(1) : search;
                for (String pair : raw.split("&")) {
                    int eq = pair.indexOf('=');
                    if (eq > 0 && "filter".equals(pair.substring(0, eq))) {
                        String qf = pair.substring(eq + 1).trim();
                        if ("all".equals(qf) || "case_propose".equals(qf) || "deploy_approve".equals(qf)
                                || "handoff".equals(qf) || "protected_paths".equals(qf) || "other".equals(qf)) {
                            activeFilter = qf;
                        }
                        break;
                    }
                }
            }
            selectedBatchKeys.retainAll(allBatchEligibleKeys);
            if ("case_propose".equals(activeFilter) && countCasePropose == 0) activeFilter = "all";
            else if ("deploy_approve".equals(activeFilter) && countDeployApprove == 0) activeFilter = "all";
            else if ("handoff".equals(activeFilter) && countHandoff == 0) activeFilter = "all";
            else if ("protected_paths".equals(activeFilter) && countProtectedPaths == 0) activeFilter = "all";
            else if ("other".equals(activeFilter) && countOther == 0) activeFilter = "all";

            if (totalAll > 0) {
                final String curFilter = activeFilter;
                final int fAll = totalAll, fCase = countCasePropose, fDeploy = countDeployApprove, fHandoff = countHandoff, fProt = countProtectedPaths, fOther = countOther;
                List<String> visibleBatchKeys = new ArrayList<>();
                for (JSONObject row : decisionRows) {
                    String cat = filterCategoryForDecisionKind(str(row, "kind"));
                    if (!"all".equals(curFilter) && !curFilter.equals(cat)) continue;
                    String cardKey = str(row, "case_id") + "/" + str(row, "decision_id");
                    if (allBatchEligibleKeys.contains(cardKey)) visibleBatchKeys.add(cardKey);
                }
                currentVisibleBatchKeys = visibleBatchKeys;
                currentBatchEligibleRows = batchEligibleRows;
                panel("inbox-triage-toolbar", panelRoot -> renderTriageToolbar(
                        panelRoot, curFilter, fAll, fCase, fDeploy, fHandoff, fProt, fOther
                ), curFilter, fAll, fCase, fDeploy, fHandoff, fProt, fOther, visibleBatchKeys.size());
                syncBatchToolbar();
            } else {
                batchToolbarSync = null;
            }
        }

        for (JSONObject row : decisionRows) {
            String id = str(row, "decision_id"), caseId = str(row, "case_id");
            String cardKey = caseId + "/" + id;
            if (!effSurface.isDrawer() && !"all".equals(activeFilter)
                    && !activeFilter.equals(filterCategoryForDecisionKind(str(row, "kind")))) {
                continue;
            }
            String cardSig = buildDecisionPanelSignature(payload, row, id, caseId);
            if (effSurface.isDrawer()) {
                reconcileDrawerItem(drawerContainer, "decision/" + cardKey, cardSig, drawerExisting, drawerOrdered,
                        container -> decisionCard.renderDecision(container, payload, row, id, caseId, cardKey, InboxSurface.DRAWER));
            } else {
                HTMLElement mounted = panel("decision/" + cardKey, panelRoot -> decisionCard.renderDecision(panelRoot, payload, row, id, caseId, cardKey, InboxSurface.PAGE), cardSig);
                syncBatchCheckboxInPlace(mounted, selectedBatchKeys.contains(cardKey));
                String assignedSeat = resolveDecisionSeat(payload, id, caseId);
                JSONObject caseSessMap = obj(payload, "case_sessions");
                String assignedSess = caseSessMap == null ? "" : str(caseSessMap, caseId).trim();
                syncAgentRuntimeBadgeInPlace(mounted, payload, assignedSeat, assignedSess);
            }
        }
        if (!effSurface.isDrawer()) {
            evidenceTokens.keySet().retainAll(activeKeys);
            evidenceTokenMintedAtMs.keySet().retainAll(activeKeys);
            collapsedEvidenceGates.retainAll(activeKeys);
            failedEvidenceGates.retainAll(activeKeys);
            expandedInquiries.retainAll(activeKeys);
            draftQuestions.keySet().retainAll(activeKeys);
            draftInstructions.keySet().retainAll(activeKeys);
            draftSeats.keySet().retainAll(activeKeys);
            draftSessions.keySet().retainAll(activeKeys);
        }
        Set<String> activeHandoffKeys = new HashSet<>();
        for (JSONValue value : handoffs) {
            JSONObject job = value.isObject();
            if (job == null) continue;
            String hKey = str(job, "node") + "/" + str(job, "id");
            activeHandoffKeys.add(hKey);
            if (!effSurface.isDrawer() && !"all".equals(activeFilter) && !"handoff".equals(activeFilter)) {
                continue;
            }
            if (effSurface.isDrawer()) {
                reconcileDrawerItem(drawerContainer, "handoff/" + hKey, stripVolatileTimestamps(job).toString(), drawerExisting, drawerOrdered,
                        container -> remotePanel.renderHandoff(container, job, hKey));
            } else {
                panel("handoff/" + hKey, panelRoot -> remotePanel.renderHandoff(panelRoot, job, hKey), stripVolatileTimestamps(job));
            }
        }
        if (!effSurface.isDrawer()) {
            draftHandoffReports.keySet().retainAll(activeHandoffKeys);
        }
        for (JSONValue value : orgProposals) {
            JSONObject prop = value.isObject();
            if (prop == null) continue;
            String pid = str(prop, "proposal_id");
            if (pid.isEmpty()) continue;
            if (!effSurface.isDrawer() && !"all".equals(activeFilter) && !"other".equals(activeFilter)) {
                continue;
            }
            if (effSurface.isDrawer()) {
                reconcileDrawerItem(drawerContainer, "org_proposal/" + pid, stripVolatileTimestamps(prop).toString() + "|" + canApproveOrg, drawerExisting, drawerOrdered,
                        container -> remotePanel.renderOrgProposal(container, prop, pid, canApproveOrg));
            } else {
                panel("org_proposal/" + pid, panelRoot -> remotePanel.renderOrgProposal(panelRoot, prop, pid, canApproveOrg), stripVolatileTimestamps(prop), canApproveOrg);
            }
        }
        for (JSONObject prov : incompleteProvisions) {
            String provId = str(prov, "provision_id");
            if (provId.isEmpty()) continue;
            if (!effSurface.isDrawer() && !"all".equals(activeFilter) && !"other".equals(activeFilter)) {
                continue;
            }
            if (effSurface.isDrawer()) {
                reconcileDrawerItem(drawerContainer, "org_provision/" + provId, stripVolatileTimestamps(prov).toString() + "|" + canApproveOrg, drawerExisting, drawerOrdered,
                        container -> remotePanel.renderOrgProvision(container, prov, provId, canApproveOrg));
            } else {
                panel("org_provision/" + provId, panelRoot -> remotePanel.renderOrgProvision(panelRoot, prov, provId, canApproveOrg), stripVolatileTimestamps(prov), canApproveOrg);
            }
        }
        if (effSurface.isDrawer() && drawerContainer != null) {
            for (HTMLElement stale : drawerExisting.values()) {
                if (stale != null) stale.remove();
            }
            for (int i = 0; i < drawerOrdered.size(); i++) {
                HTMLElement slot = drawerOrdered.get(i);
                elemental2.dom.Node curAt = drawerContainer.childNodes.item(i);
                if (curAt != slot) {
                    drawerContainer.insertBefore(slot, curAt);
                }
            }
        }
        if (activeKeys.isEmpty() && handoffs.isEmpty() && orgProposals.isEmpty() && incompleteProvisions.isEmpty()) {
            if (effSurface.isDrawer()) {
                HTMLElement emptyEl = add(drawerContainer, "p", Labels.t("shell.inboxDrawer.empty", "현재 대기 중인 결재 항목이 없습니다."));
                emptyEl.className = "inbox-drawer-empty";
            } else {
                panel("empty", () -> empty(detail.isEmpty() ? Labels.t("inbox.s021", "대기 중인 결정이 없습니다.") : Labels.t("inbox.s022", "이 구역에서 해당 항목을 찾을 수 없습니다."), Icons.INBOX));
            }
        }
    }

    private void renderTriageToolbar(
            HTMLElement parent,
            String curFilter,
            int totalAll,
            int countCasePropose,
            int countDeployApprove,
            int countHandoff,
            int countProtectedPaths,
            int countOther
    ) {
        HTMLElement bar = add(parent, "section", "");
        bar.id = "inbox-triage-toolbar";
        bar.className = "inbox-triage-toolbar";
        bar.setAttribute("aria-label", Labels.t("inbox.triage.toolbarAria", "결재 유형 필터 및 일괄 처리"));

        HTMLElement chips = add(bar, "md-chip-set", "");
        chips.className = "inbox-filter-chips";
        addFilterChip(chips, "all", Labels.t("inbox.filter.all", "전체") + " (" + totalAll + ")", "all".equals(curFilter));
        if (countCasePropose > 0) {
            addFilterChip(chips, "case_propose", Labels.t("inbox.filter.casePropose", "케이스 제안") + " (" + countCasePropose + ")", "case_propose".equals(curFilter));
        }
        if (countDeployApprove > 0) {
            addFilterChip(chips, "deploy_approve", Labels.t("inbox.filter.deployApprove", "배포 승인") + " (" + countDeployApprove + ")", "deploy_approve".equals(curFilter));
        }
        if (countHandoff > 0) {
            addFilterChip(chips, "handoff", Labels.t("inbox.filter.handoff", "원격 핸드오프") + " (" + countHandoff + ")", "handoff".equals(curFilter));
        }
        if (countProtectedPaths > 0) {
            addFilterChip(chips, "protected_paths", Labels.t("inbox.filter.protectedPaths", "보호 경로") + " (" + countProtectedPaths + ")", "protected_paths".equals(curFilter));
        }
        if (countOther > 0) {
            addFilterChip(chips, "other", Labels.t("inbox.filter.other", "기타") + " (" + countOther + ")", "other".equals(curFilter));
        }

        if (!currentVisibleBatchKeys.isEmpty()) {
            HTMLElement batchBar = add(bar, "div", "");
            batchBar.className = "inbox-batch-bar";

            HTMLElement selectAllBtn = add(batchBar, "md-text-button", "");
            selectAllBtn.id = "inbox-batch-select-all";
            selectAllBtn.setAttribute("type", "button");

            Icons.slot(selectAllBtn, "icon", Icons.SHIELD_CHECK);
            HTMLElement selectAllLbl = add(selectAllBtn, "span", "");

            HTMLElement approveBtn = add(batchBar, "md-filled-tonal-button", "");
            approveBtn.id = "inbox-batch-approve-btn";
            approveBtn.setAttribute("type", "button");
            Icons.slot(approveBtn, "icon", Icons.CIRCLE_CHECK);
            HTMLElement approveLbl = add(approveBtn, "span", "");

            HTMLElement deferBtn = add(batchBar, "md-outlined-button", Labels.t("inbox.batch.deferSelected", "선택 일괄 보류"));
            deferBtn.id = "inbox-batch-defer-btn";
            deferBtn.setAttribute("type", "button");
            Icons.slot(deferBtn, "icon", Icons.CLOCK);

            Runnable syncButtons = () -> {
                List<String> visKeys = currentVisibleBatchKeys;
                int selectedVisible = 0;
                for (String k : visKeys) {
                    if (selectedBatchKeys.contains(k)) selectedVisible++;
                }
                boolean allSelected = selectedVisible == visKeys.size() && selectedVisible > 0;
                selectAllLbl.textContent = allSelected
                        ? Labels.t("inbox.batch.clearSelection", "선택 해제")
                        : Labels.t("inbox.batch.selectAllLowRisk", "저위험 전체 선택") + " (" + visKeys.size() + ")";
                approveLbl.textContent = Labels.t("inbox.batch.approveSelected", "선택 일괄 승인") + " (" + selectedVisible + ")";
                if (selectedVisible == 0) {
                    approveBtn.setAttribute("disabled", "");
                    deferBtn.setAttribute("disabled", "");
                } else {
                    approveBtn.removeAttribute("disabled");
                    deferBtn.removeAttribute("disabled");
                }
            };
            batchToolbarSync = syncButtons;
            syncButtons.run();

            selectAllBtn.addEventListener("click", evt -> {
                List<String> visKeys = currentVisibleBatchKeys;
                int selectedVisible = 0;
                for (String k : visKeys) {
                    if (selectedBatchKeys.contains(k)) selectedVisible++;
                }
                if (selectedVisible == visKeys.size()) {
                    selectedBatchKeys.removeAll(visKeys);
                } else {
                    selectedBatchKeys.addAll(visKeys);
                }
                syncAllBatchCheckboxesInPlace();
                syncBatchToolbar();
            });

            approveBtn.addEventListener("click", evt -> {
                String payloadJson = buildBatchPayload(currentVisibleBatchKeys, currentBatchEligibleRows, currentSnapshotToken(), "approve");
                if (!payloadJson.isEmpty()) {
                    selectedBatchKeys.removeAll(currentVisibleBatchKeys);
                    syncAllBatchCheckboxesInPlace();
                    syncBatchToolbar();
                    Inbox.currentGateway.resolveBatch(payloadJson, "approve");
                }
            });

            deferBtn.addEventListener("click", evt -> {
                String payloadJson = buildBatchPayload(currentVisibleBatchKeys, currentBatchEligibleRows, currentSnapshotToken(), "defer");
                if (!payloadJson.isEmpty()) {
                    selectedBatchKeys.removeAll(currentVisibleBatchKeys);
                    syncAllBatchCheckboxesInPlace();
                    syncBatchToolbar();
                    Inbox.currentGateway.resolveBatch(payloadJson, "defer");
                }
            });
        } else {
            batchToolbarSync = null;
        }
    }

    private void addFilterChip(HTMLElement chipSet, String filterKey, String label, boolean selected) {
        HTMLElement chip = add(chipSet, "md-filter-chip", "");
        chip.setAttribute("label", label);
        chip.setAttribute("data-inbox-filter", filterKey);
        Js.asPropertyMap(chip).set("selected", selected);
        if (selected) chip.setAttribute("selected", "");
        chip.addEventListener("click", evt -> {
            if (!filterKey.equals(activeFilter)) {
                activeFilter = filterKey;
                renderSurface(InboxSurface.PAGE, null, lastPageSource, lastPageDetail);
            } else {
                Js.asPropertyMap(chip).set("selected", true);
                chip.setAttribute("selected", "");
            }
        });
    }

    private String buildBatchPayload(
            List<String> visibleBatchKeys,
            Map<String, JSONObject> batchEligibleRows,
            String snapshot,
            String mode
    ) {
        JSONArray arr = new JSONArray();
        int idx = 0;
        for (String key : visibleBatchKeys) {
            if (!selectedBatchKeys.contains(key)) continue;
            JSONObject row = batchEligibleRows.get(key);
            if (!isBatchApproveEligible(row)) continue;
            String opt = "defer".equals(mode) ? "defer" : resolveBatchApproveOption(row);
            if (opt.isEmpty()) continue;
            JSONObject item = new JSONObject();
            item.put("case_id", new JSONString(str(row, "case_id")));
            item.put("decision_id", new JSONString(str(row, "decision_id")));
            item.put("option", new JSONString(opt));
            item.put("kind", new JSONString(str(row, "kind")));
            item.put("risk_tier", new JSONString(str(row, "risk_tier")));
            item.put("snapshot_token", new JSONString(snapshot));
            arr.set(idx++, item);
        }
        return idx > 0 ? arr.toString() : "";
    }


    static void summaryCell(HTMLElement grid, String label, String value, Icons.Icon icon) {
        if (value == null || value.isEmpty()) return;
        HTMLElement item = add(grid, "div", "");
        item.className = "inbox-summary-cell";
        HTMLElement lbl = add(item, "span", "");
        if (icon != null) Icons.inline(lbl, icon);
        lbl.appendChild(DomGlobal.document.createTextNode(label));
        HTMLElement val = add(item, "strong", "");
        EntityLinks.appendTextWithLinks(val, value);
    }

    static Icons.Icon decisionKindIcon(String kind) {
        if (kind == null) return Icons.INBOX;
        DecisionKind k = DecisionKind.fromWire(kind);
        if (k.isCaseProposal()) return Icons.LIGHTBULB;
        if (k == DecisionKind.AGENT_CLARIFY) return Icons.COMMENT_QUESTION;
        if (k == DecisionKind.PACT_RATIFY) return Icons.FILE_LINES;
        if (k == DecisionKind.DECLASSIFY) return Icons.GLOBE;
        if (k == DecisionKind.DEPLOY_APPROVE) return Icons.ROCKET_SOLID;
        if (k == DecisionKind.RELEASE_FAILURE_TRIAGE) return Icons.TRIANGLE_EXCLAMATION_SOLID;
        switch (kind) {
            case "provision_seat": return Icons.USERS;
            case "contest":
            case "budget_tripped":
            case "retries_exhausted":
            case "tainted_merge_approve": return Icons.TRIANGLE_EXCLAMATION_SOLID;
            default: return Icons.SHIELD_CHECK;
        }
    }

    static String decisionKindLabel(String kind) {
        if (kind == null) return "";
        DecisionKind k = DecisionKind.fromWire(kind);
        if (k.isCaseProposal()) return Labels.t("inbox.s060", "케이스 제안");
        if (k == DecisionKind.AGENT_CLARIFY) return Labels.t("inbox.s065", "에이전트 확인 요청");
        if (k == DecisionKind.PACT_RATIFY) return Labels.t("inbox.s043", "실행 헌장 비준");
        if (k == DecisionKind.DECLASSIFY) return Labels.t("inbox.s044", "공개 반출 심사");
        if (k == DecisionKind.DEPLOY_APPROVE) return Labels.t("inbox.s052", "운영 배포 승인");
        if (k == DecisionKind.MILESTONE_WAIVE) return Labels.t("inbox.s053", "검증 일정 면제");
        if (k == DecisionKind.PROTECTED_PATHS) return Labels.t("inbox.s066", "보호 경로 쓰기 예외");
        if (k == DecisionKind.RELEASE_FAILURE_TRIAGE) return Labels.t("inbox.s067", "릴리즈 실패 대응");
        switch (kind) {
            case "provision_seat": return Labels.t("inbox.s045", "전담 에이전트 배치");
            case "budget_tripped": return Labels.t("inbox.s046", "예산 한도 도달");
            case "retries_exhausted": return Labels.t("inbox.s047", "재시도 한도 도달");
            case "contest": return Labels.t("inbox.s048", "검증 판정 재정");
            case "contract_retire": return Labels.t("inbox.s049", "계약 축소 승인");
            case "untaint_approve": return Labels.t("inbox.s050", "외부 입력 정제 승인");
            case "tainted_merge_approve": return Labels.t("inbox.s051", "오염 주의 병합 심사");
            case "delegate_failover": return Labels.t("inbox.s054", "에이전트 전환");
            default: return kind;
        }
    }

    static String riskTierLabel(String tier) {
        if (RiskTier.HIGH.matches(tier)) return Labels.t("inbox.s055", "높음 - 근거 열람 필수");
        if (RiskTier.MEDIUM.matches(tier)) return Labels.t("inbox.s056", "보통");
        if (RiskTier.LOW.matches(tier)) return Labels.t("inbox.s057", "낮음");
        return tier == null ? "" : tier;
    }

    static String humanizeEvidenceLine(String raw) {
        if (raw == null) return "";
        String t = raw.trim();
        if (t.startsWith("public_payload_sha256:") || t.startsWith("source_sha256:")) {
            return Labels.t("inbox.s058", "공개 요약본 및 원본의 위변조 방지 지문이 서버에 고정되었습니다.");
        }
        if (t.startsWith("pact_sha256:")) {
            return Labels.t("inbox.s059", "비준 요청된 실행 헌장 내용 전체가 서버에 변경 불가 상태로 고정되었습니다.");
        }
        return t;
    }

    static boolean isApprovalChoice(JSONObject row, String optionId) {
        if (optionId == null || optionId.isEmpty() || "defer".equals(optionId) || "abort_case".equals(optionId)) {
            return false;
        }
        List<JSONValue> allow = values(row, "approve_options");
        if (!allow.isEmpty()) {
            for (JSONValue v : allow) {
                if (v.isString() != null && optionId.equals(v.isString().stringValue())) return true;
            }
            return false;
        }
        return !optionId.startsWith("reject_");
    }
}
