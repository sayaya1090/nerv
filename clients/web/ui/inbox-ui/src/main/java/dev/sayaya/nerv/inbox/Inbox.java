package dev.sayaya.nerv.inbox;

import dev.sayaya.nerv.components.Icons;
import dev.sayaya.nerv.components.Labels;
import dev.sayaya.nerv.components.Live;
import dev.sayaya.nerv.components.SessionSuggestBox;
import dev.sayaya.nerv.components.SubscriptionBag;
import dev.sayaya.nerv.inbox.domain.BatchPolicy;
import dev.sayaya.nerv.inbox.domain.DecisionCardModel;
import dev.sayaya.nerv.inbox.domain.DecisionFilter;
import dev.sayaya.nerv.inbox.interfaces.HostInboxSource;
import dev.sayaya.nerv.inbox.usecase.InboxSource;
import dev.sayaya.nerv.inbox.usecase.InboxStore;
import dev.sayaya.rx.Observable;
import jsinterop.base.JsPropertyMap;

import com.google.gwt.core.client.EntryPoint;
import com.google.gwt.http.client.URL;
import com.google.gwt.json.client.JSONObject;
import com.google.gwt.json.client.JSONValue;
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
    final Map<String, String> draftProposalSeats = new HashMap<>();
    final Map<String, String> draftProposalMinutes = new HashMap<>();
    final Map<String, String> draftProposalReleases = new HashMap<>();
    final Map<String, Boolean> draftProposalAutoMerge = new HashMap<>();
    final Map<String, String> draftProposalProjects = new HashMap<>();
    final Map<String, String> draftDirectiveSeats = new HashMap<>();
    final Map<String, String> draftDirectiveSessions = new HashMap<>();
    final Map<String, String> draftDirectives = new HashMap<>();
    final Map<String, String> draftQuestions = new HashMap<>();
    final Map<String, String> draftSeats = new HashMap<>();
    final Map<String, String> draftSessions = new HashMap<>();
    final Map<String, String> draftHandoffReports = new HashMap<>();
    final Map<String, String[]> pendingQuestions = new HashMap<>();
    final Map<String, String[]> failedQuestions = new HashMap<>();
    final InboxSource inboxSource = new HostInboxSource();
    final InboxStore store = new InboxStore(inboxSource);
    final InboxRemotePanel remotePanel = new InboxRemotePanel(this);
    final InboxDecisionCard decisionCard = new InboxDecisionCard(this);

    public void onModuleLoad() {
        Observable<String> inv$ = Live.evidenceInvalidations();
        if (inv$ != null) {
            inv$.subscribe(this::clearToken);
        } else {
            inboxSource.subscribeEvidenceInvalidations(this::clearToken);
        }
        Host.register("inbox", this::render);
        Host.register("inbox_drawer", this::renderDrawer);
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

    private void render(String source, String detail) {
        renderSurface(root(), InboxSurface.PAGE, source, detail);
    }

    private void renderDrawer(String source, String detail) {
        Element el = DomGlobal.document.getElementById("inbox-drawer-body");
        if (!(el instanceof HTMLElement)) return;
        renderSurface((HTMLElement) el, InboxSurface.DRAWER, source, detail);
    }

    private void renderSurface(HTMLElement container, InboxSurface surface, String source, String detail) {
        if (!surface.isDrawer()) {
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
        Set<String> activeKeys = new HashSet<>();

        if (surface.isDrawer()) {
            container.innerHTML = "";
        } else {
            List<DecisionCardModel> models = new ArrayList<>();
            for (JSONValue value : values(payload, "items")) {
                JSONObject row = value.isObject();
                if (row == null) continue;
                models.add(toDecisionCardModel(row));
            }
            store.loadSnapshot(str(payload, "snapshot_token"), models);
        }

        String activeFilter = surface.isDrawer() ? DecisionFilter.ALL : store.activeFilter$.get();
        for (JSONValue value : values(payload, "items")) {
            JSONObject row = value.isObject();
            if (row == null) continue;
            if (surface.isDrawer() && bool(row, "resolved")) continue;
            String id = str(row, "decision_id"), caseId = str(row, "case_id");
            String cardKey = caseId + "/" + id;
            activeKeys.add(cardKey);
            if (!surface.isDrawer() && !DecisionFilter.matches(toDecisionCardModel(row), activeFilter)) {
                continue;
            }
            if (surface.isDrawer()) {
                decisionCard.renderDecision(payload, row, id, caseId, cardKey, surface, container);
                continue;
            }
            JSONObject inputs = fields(payload, "seat_sessions", "seat_session_meta", "preferred_sessions", "seat_runtime_states", "snapshot_token", "available_seats");
            for (String name : new String[]{"inquiries", "assignees", "seat_dossiers", "ci_reports", "gitops_reports", "canary_reports", "doc_refs", "decision_contexts", "proposal_drafts", "case_links", "case_sessions","case_seats"}) {
                JSONObject map = obj(payload, name);
                String key = name.equals("case_links") || name.equals("case_sessions") || name.equals("case_seats") ? caseId : id;
                if (map != null && map.get(key) != null) inputs.put(name, map.get(key));
            }
            panel("decision/" + cardKey, () -> decisionCard.renderDecision(payload, row, id, caseId, cardKey, surface, root()), row, inputs);
        }
        if (surface.isDrawer()) {
            if (activeKeys.isEmpty()) {
                HTMLElement emptyEl = add(container, "p", Labels.t("inbox.s021", "대기 중인 결정이 없습니다."));
                emptyEl.className = "inbox-drawer-empty";
            }
            return;
        }
        evidenceTokens.keySet().retainAll(activeKeys);
        evidenceTokenMintedAtMs.keySet().retainAll(activeKeys);
        collapsedEvidenceGates.retainAll(activeKeys);
        failedEvidenceGates.retainAll(activeKeys);
        expandedInquiries.retainAll(activeKeys);
        draftQuestions.keySet().retainAll(activeKeys);
        draftInstructions.keySet().retainAll(activeKeys);
        draftSeats.keySet().retainAll(activeKeys);
        draftSessions.keySet().retainAll(activeKeys);
        List<JSONValue> handoffs = values(payload, "remote_requests");
        Set<String> activeHandoffKeys = new HashSet<>();
        for (JSONValue value : handoffs) {
            JSONObject job = value.isObject();
            if (job == null) continue;
            String hKey = str(job, "node") + "/" + str(job, "id");
            activeHandoffKeys.add(hKey);
            panel("handoff/" + hKey, () -> remotePanel.renderHandoff(job, hKey), job);
        }
        draftHandoffReports.keySet().retainAll(activeHandoffKeys);
        List<JSONValue> orgProposals = values(payload, "org_proposals");
        boolean canApproveOrg = bool(payload, "can_approve_org_proposals");
        for (JSONValue value : orgProposals) {
            JSONObject prop = value.isObject();
            if (prop == null) continue;
            String pid = str(prop, "proposal_id");
            if (pid.isEmpty()) continue;
            panel("org_proposal/" + pid, () -> remotePanel.renderOrgProposal(prop, pid, canApproveOrg), prop, canApproveOrg);
        }
        List<JSONObject> incompleteProvisions = new ArrayList<>();
        for (JSONValue value : values(payload, "org_provisions")) {
            JSONObject prov = value.isObject();
            if (prov == null) continue;
            if (!"completed".equals(str(prov, "state"))) {
                incompleteProvisions.add(prov);
            }
        }
        for (JSONObject prov : incompleteProvisions) {
            String provId = str(prov, "provision_id");
            if (provId.isEmpty()) continue;
            panel("org_provision/" + provId, () -> remotePanel.renderOrgProvision(prov, provId, canApproveOrg), prov, canApproveOrg);
        }
        if (activeKeys.isEmpty() && handoffs.isEmpty() && orgProposals.isEmpty() && incompleteProvisions.isEmpty()) {
            panel("empty", () -> empty(detail.isEmpty() ? Labels.t("inbox.s021", "대기 중인 결정이 없습니다.") : Labels.t("inbox.s022", "이 구역에서 해당 항목을 찾을 수 없습니다.")));
        }
    }


    static void summaryCell(HTMLElement grid, String label, String value, Icons.Icon icon) {
        if (value == null || value.isEmpty()) return;
        HTMLElement item = add(grid, "div", "");
        item.className = "inbox-summary-cell";
        HTMLElement lbl = add(item, "span", "");
        if (icon != null) Icons.inline(lbl, icon);
        lbl.appendChild(DomGlobal.document.createTextNode(label));
        add(item, "strong", value);
    }

    static Icons.Icon decisionKindIcon(String kind) {
        if (kind == null) return Icons.INBOX;
        switch (kind) {
            case "case_propose": return Icons.LIGHTBULB;
            case "agent_clarify": return Icons.COMMENT_QUESTION;
            case "pact_ratify": return Icons.FILE_LINES;
            case "declassify": return Icons.GLOBE;
            case "provision_seat": return Icons.USERS;
            case "deploy_approve": return Icons.ROCKET_SOLID;
            case "contest":
            case "budget_tripped":
            case "retries_exhausted":
            case "release_failure_triage":
            case "tainted_merge_approve": return Icons.TRIANGLE_EXCLAMATION_SOLID;
            default: return Icons.SHIELD_CHECK;
        }
    }

    static String decisionKindLabel(String kind) {
        if (kind == null) return "";
        switch (kind) {
            case "case_propose": return Labels.t("inbox.s060", "케이스 제안");
            case "agent_clarify": return Labels.t("inbox.s065", "에이전트 확인 요청");
            case "pact_ratify": return Labels.t("inbox.s043", "실행 헌장 비준");
            case "declassify": return Labels.t("inbox.s044", "공개 반출 심사");
            case "provision_seat": return Labels.t("inbox.s045", "전담 에이전트 배치");
            case "budget_tripped": return Labels.t("inbox.s046", "예산 한도 도달");
            case "retries_exhausted": return Labels.t("inbox.s047", "재시도 한도 도달");
            case "contest": return Labels.t("inbox.s048", "검증 판정 재정");
            case "contract_retire": return Labels.t("inbox.s049", "계약 축소 승인");
            case "untaint_approve": return Labels.t("inbox.s050", "외부 입력 정제 승인");
            case "tainted_merge_approve": return Labels.t("inbox.s051", "오염 주의 병합 심사");
            case "deploy_approve": return Labels.t("inbox.s052", "운영 배포 승인");
            case "milestone_waive": return Labels.t("inbox.s053", "검증 일정 면제");
            case "delegate_failover": return Labels.t("inbox.s054", "에이전트 전환");
            case "protected_paths": return Labels.t("inbox.s066", "보호 경로 쓰기 예외");
            case "release_failure_triage": return Labels.t("inbox.s067", "릴리즈 실패 대응");
            default: return kind;
        }
    }

    static String riskTierLabel(String tier) {
        if ("high".equals(tier)) return Labels.t("inbox.s055", "높음 - 근거 열람 필수");
        if ("medium".equals(tier)) return Labels.t("inbox.s056", "보통");
        if ("low".equals(tier)) return Labels.t("inbox.s057", "낮음");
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

    static DecisionCardModel toDecisionCardModel(JSONObject row) {
        List<String> optIds = new ArrayList<>();
        for (JSONValue v : values(row, "options")) {
            JSONObject opt = v.isObject();
            if (opt != null) {
                String oid = str(opt, "option_id");
                if (!oid.isEmpty()) optIds.add(oid);
            }
        }
        return new DecisionCardModel(
                str(row, "decision_id"),
                str(row, "case_id"),
                str(row, "kind"),
                str(row, "risk_tier"),
                bool(row, "resolved"),
                str(row, "recommendation"),
                optIds,
                str(row, "summary")
        );
    }

    static boolean isApprovalChoice(JSONObject row, String optionId) {
        if (!BatchPolicy.isApprovalOption(optionId)) {
            return false;
        }
        List<JSONValue> allow = values(row, "approve_options");
        if (!allow.isEmpty()) {
            for (JSONValue v : allow) {
                if (v.isString() != null && optionId.equals(v.isString().stringValue())) return true;
            }
            return false;
        }
        return true;
    }
}
