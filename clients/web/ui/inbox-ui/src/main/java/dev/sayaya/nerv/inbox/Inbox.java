package dev.sayaya.nerv.inbox;

import dev.sayaya.nerv.components.Icons;
import dev.sayaya.nerv.components.Labels;
import dev.sayaya.nerv.components.SessionSuggestBox;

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

    private final Set<String> collapsedEvidenceGates = new HashSet<>();
    private final Set<String> failedEvidenceGates = new HashSet<>();
    private final Map<String, String> evidenceTokens = new HashMap<>();
    private final Map<String, Double> evidenceTokenMintedAtMs = new HashMap<>();
    private final Set<String> expandedInquiries = new HashSet<>();
    private final Set<String> expandedDirectives = new HashSet<>();
    private final Set<String> expandedProposalEdits = new HashSet<>();
    private final Map<String, String> draftInstructions = new HashMap<>();
    private final Map<String, String> draftProposalGoals = new HashMap<>();
    private final Map<String, String> draftProposalDetails = new HashMap<>();
    private final Map<String, String> draftProposalSeats = new HashMap<>();
    private final Map<String, String> draftProposalMinutes = new HashMap<>();
    private final Map<String, String> draftDirectiveSeats = new HashMap<>();
    private final Map<String, String> draftDirectiveSessions = new HashMap<>();
    private final Map<String, String> draftDirectives = new HashMap<>();
    private final Map<String, String> draftQuestions = new HashMap<>();
    private final Map<String, String> draftSeats = new HashMap<>();
    private final Map<String, String> draftSessions = new HashMap<>();
    private final Map<String, String> draftHandoffReports = new HashMap<>();
    private final Map<String, String[]> pendingQuestions = new HashMap<>();
    private final Map<String, String[]> failedQuestions = new HashMap<>();

    public void onModuleLoad() {
        Host.onEvidenceInvalidated(this::clearToken);
        Host.register("inbox", this::render);
    }

    private boolean hasFreshToken(String cardKey) {
        String tok = evidenceTokens.get(cardKey);
        if (tok == null || tok.isEmpty()) return false;
        Double mintedAt = evidenceTokenMintedAtMs.get(cardKey);
        if (mintedAt == null) return false;
        return (JsDate.now() - mintedAt) < EVIDENCE_TOKEN_MAX_AGE_MS;
    }

    private void clearToken(String cardKey) {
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
        JSONObject payload = parse(source);
        Set<String> activeKeys = new HashSet<>();

        for (JSONValue value : values(payload, "items")) {
            JSONObject row = value.isObject();
            String id = str(row, "decision_id"), caseId = str(row, "case_id");
            String cardKey = caseId + "/" + id;
            activeKeys.add(cardKey);
            JSONObject inputs = fields(payload, "seat_sessions", "seat_session_meta", "preferred_sessions", "seat_runtime_states", "snapshot_token", "available_seats");
            for (String name : new String[]{"inquiries", "assignees", "ci_reports", "gitops_reports", "canary_reports", "doc_refs", "decision_contexts", "proposal_drafts", "case_links", "case_sessions","case_seats"}) {
                JSONObject map = obj(payload, name);
                String key = name.equals("case_links") || name.equals("case_sessions") || name.equals("case_seats") ? caseId : id;
                if (map != null && map.get(key) != null) inputs.put(name, map.get(key));
            }
            panel("decision/" + cardKey, () -> renderDecision(payload, row, id, caseId, cardKey), row, inputs);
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
            panel("handoff/" + hKey, () -> renderHandoff(job, hKey), job);
        }
        draftHandoffReports.keySet().retainAll(activeHandoffKeys);
        List<JSONValue> orgProposals = values(payload, "org_proposals");
        boolean canApproveOrg = bool(payload, "can_approve_org_proposals");
        for (JSONValue value : orgProposals) {
            JSONObject prop = value.isObject();
            if (prop == null) continue;
            String pid = str(prop, "proposal_id");
            if (pid.isEmpty()) continue;
            panel("org_proposal/" + pid, () -> renderOrgProposal(prop, pid, canApproveOrg), prop, canApproveOrg);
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
            panel("org_provision/" + provId, () -> renderOrgProvision(prov, provId, canApproveOrg), prov, canApproveOrg);
        }
        if (activeKeys.isEmpty() && handoffs.isEmpty() && orgProposals.isEmpty() && incompleteProvisions.isEmpty()) {
            panel("empty", () -> empty(detail.isEmpty() ? Labels.t("inbox.s021", "대기 중인 결정이 없습니다.") : Labels.t("inbox.s022", "이 구역에서 해당 항목을 찾을 수 없습니다.")));
        }
    }

    private void renderOrgProvision(JSONObject prov, String provId, boolean canApprove) {
        String seatId = str(prov, "seat_id");
        String propId = str(prov, "proposal_id");
        String state = str(prov, "state");
        String failedStep = str(prov, "failed_step");
        String lastErr = str(prov, "last_error");
        int approvedVer = (int) num(prov, "approved_version");
        String provZone = str(prov, "zone");
        if (provZone.isEmpty()) provZone = "secure";
        final String finalZone = provZone;
        String badgeLabel = "failed".equals(state)
                ? Labels.t("inbox.orgProv.failed", "프로비저닝 실패")
                : Labels.t("inbox.orgProv.inProgress", "프로비저닝 진행/복구 대기");
        String tone = "failed".equals(state) ? "error" : "warn";
        HTMLElement c = cardIn(root(), Labels.t("inbox.orgProv.badge", "에이전트 프로비저닝 복구"),
                seatId.isEmpty() ? provId : seatId + " (" + propId + " · v" + approvedVer + ")", badgeLabel, tone);
        c.setAttribute("data-org-provision-id", provId);
        c.classList.add("org-provision-card");
        if (!failedStep.isEmpty()) {
            field(c, Labels.t("inbox.orgProv.failedStep", "실패 단계"), failedStep);
        }
        if (!lastErr.isEmpty()) {
            field(c, Labels.t("inbox.orgProv.error", "오류 사유"), lastErr);
        }
        if (canApprove && !propId.isEmpty()) {
            HTMLElement footer = add(c, "footer", "");
            HTMLElement retryBtn = add(footer, "md-filled-tonal-button", Labels.t("inbox.orgProv.retry", "프로비저닝 재시도"));
            retryBtn.className = "org-provision-retry-btn";
            retryBtn.addEventListener("click", ev -> {
                String body = "{\"zone\":\"" + finalZone + "\",\"approved_version\":" + approvedVer + "}";
                Host.provisionOrgProposal(propId, body, r -> {});
            });
        }
    }

    private void renderOrgProposal(JSONObject prop, String pid, boolean canApprove) {
        String title = str(prop, "title");
        if (title.isEmpty()) title = pid;
        String state = str(prop, "state");
        int ver = (int) num(prop, "version");
        String badgeLabel = "needs_edit".equals(state)
                ? Labels.t("inbox.orgProp.needsEdit", "편집 필요") + " · v" + ver
                : Labels.t("inbox.orgProp.badge", "에이전트 구성 제안") + " · v" + ver;
        String tone = "needs_edit".equals(state) ? "warn" : "active";
        HTMLElement c = cardIn(root(), Labels.t("inbox.orgProp.badge", "에이전트 구성 제안"), title, badgeLabel, tone);
        c.setAttribute("data-org-proposal-id", pid);
        c.classList.add("org-proposal-card");

        String rationale = str(prop, "rationale");
        if (!rationale.isEmpty()) {
            add(c, "p", rationale).className = "org-proposal-rationale";
        }
        List<JSONValue> alts = values(prop, "alternatives");
        if (!alts.isEmpty()) {
            HTMLElement altWrap = add(c, "div", "");
            altWrap.className = "org-opt-alts";
            for (JSONValue av : alts) {
                JSONObject alt = av.isObject();
                if (alt == null) continue;
                HTMLElement ac = add(altWrap, "div", "");
                ac.className = "org-opt-alt-card" + (bool(alt, "recommended") ? " is-recommended" : "");
                add(ac, "strong", str(alt, "option"));
                add(ac, "p", str(alt, "summary"));
            }
        }
        List<String> evRefs = new ArrayList<>();
        for (JSONValue rv : values(prop, "evidence_case_refs")) {
            if (rv.isString() != null && !rv.isString().stringValue().isEmpty()) evRefs.add(rv.isString().stringValue());
        }
        if (!evRefs.isEmpty()) {
            field(c, Labels.t("inbox.orgProp.evidenceCases", "근거 케이스"), String.join(", ", evRefs));
        }
        String addedCost = str(prop, "estimated_added_cost");
        if (!addedCost.isEmpty()) {
            field(c, Labels.t("inbox.orgProp.addedCost", "예상 추가 비용"), addedCost);
        }

        JSONObject cfg = obj(prop, "proposed_config");
        if (cfg != null) {
            JSONObject scope = obj(prop, "scope");
            HTMLElement specGrid = (HTMLElement) DomGlobal.document.createElement("div");
            specGrid.className = "org-proposal-spec-grid";
            java.util.function.BiConsumer<String, String> addSpec = (label, val) -> {
                String clean = val == null ? "" : val.trim();
                if (clean.isEmpty()) return;
                HTMLElement cell = add(specGrid, "div", "");
                cell.className = "org-proposal-spec-item";
                add(cell, "span", label);
                add(cell, "strong", clean);
            };
            addSpec.accept(Labels.t("inbox.target_node", "대상 노드"), str(prop, "target_node"));
            addSpec.accept(Labels.t("inbox.zone", "보안 구역"), str(scope, "zone"));
            {
                List<String> items = new ArrayList<>();
                for (JSONValue item : values(cfg, "workspace_ids")) {
                    if (item.isString() != null && !item.isString().stringValue().trim().isEmpty()) {
                        items.add(item.isString().stringValue().trim());
                    }
                }
                if (items.isEmpty() && scope != null) {
                    String scopeWs = str(scope, "workspace_id").trim();
                    if (!scopeWs.isEmpty()) items.add(scopeWs);
                }
                if (!items.isEmpty()) addSpec.accept(Labels.t("inbox.workspace_ids", "워크스페이스"), String.join(", ", items));
            }
            String repo = str(cfg, "repo_id").trim();
            if (repo.isEmpty() && scope != null) {
                List<JSONValue> repos = values(scope, "repo_ids");
                if (repos.size() == 1 && repos.get(0).isString() != null) repo = repos.get(0).isString().stringValue().trim();
            }
            addSpec.accept(Labels.t("inbox.repo_id", "저장소"), repo);
            addSpec.accept(Labels.t("inbox.area_key", "담당 영역"), str(cfg, "area_key"));
            addSpec.accept(Labels.t("inbox.folder", "실행 폴더"), str(cfg, "folder"));
            addSpec.accept(Labels.t("inbox.start_dir", "시작 위치"), str(cfg, "start_dir"));
            if ("provision_seat".equals(str(prop, "action_kind"))) {
                String template = str(cfg, "archetype_id").trim();
                addSpec.accept(Labels.t("inbox.archetype_id", "권한 템플릿"), template.isEmpty() ? "backend-dev" : template);
                List<String> namespaces = new ArrayList<>();
                for (JSONValue item : values(cfg, "allowed_namespaces")) {
                    if (item.isString() != null && !item.isString().stringValue().trim().isEmpty()) {
                        namespaces.add(item.isString().stringValue().trim());
                    }
                }
                if (!namespaces.isEmpty()) {
                    addSpec.accept(Labels.t("inbox.namespace", "허용 경로"), String.join(", ", namespaces));
                } else {
                    String seatIdVal = str(cfg, "seat_id").trim();
                    if (!seatIdVal.isEmpty()) {
                        addSpec.accept(Labels.t("inbox.namespace", "허용 경로"), "services/" + seatIdVal + "/**");
                    }
                }
            }
            addSpec.accept(Labels.t("inbox.delegate", "하네스"), str(cfg, "delegate"));
            addSpec.accept(Labels.t("inbox.model", "모델"), str(cfg, "model"));
            {
                List<String> items = new ArrayList<>();
                for (JSONValue item : values(cfg, "reference_cases")) {
                    if (item.isString() != null && !item.isString().stringValue().trim().isEmpty()) {
                        items.add(item.isString().stringValue().trim());
                    }
                }
                if (!items.isEmpty()) addSpec.accept(Labels.t("inbox.reference_cases", "참조 케이스"), String.join(", ", items));
            }
            {
                List<String> items = new ArrayList<>();
                for (JSONValue item : values(cfg, "reference_artifacts")) {
                    if (item.isString() != null && !item.isString().stringValue().trim().isEmpty()) {
                        items.add(item.isString().stringValue().trim());
                    }
                }
                if (!items.isEmpty()) addSpec.accept(Labels.t("inbox.reference_artifacts", "참조 문서"), String.join(", ", items));
            }
            if (specGrid.childElementCount > 0) {
                c.appendChild(specGrid);
            }
        }

        HTMLDetailsElement det = (HTMLDetailsElement) DomGlobal.document.createElement("details");
        det.className = "org-proposal-details";
        if (canApprove || "needs_edit".equals(state)) det.open = true;
        add(det, "summary", Labels.t("inbox.orgProp.details", "적용 전후 역할표 및 구성 변경안 상세"));
        if (cfg != null) {
            for (JSONValue rv : values(cfg, "updated_existing_roles")) {
                JSONObject rd = rv.isObject();
                if (rd == null) continue;
                HTMLElement row = add(det, "div", "");
                row.className = "org-role-delta";
                add(row, "strong", str(rd, "seat_id"));
                add(row, "div", Labels.t("inbox.orgProp.roleBefore", "변경 전 R&R") + ": " + str(rd, "before"));
                add(row, "div", Labels.t("inbox.orgProp.roleAfter", "변경 후 R&R") + ": " + str(rd, "after"));
            }
            HTMLElement editForm = add(det, "div", "");
            editForm.className = "org-proposal-edit-form";
            HTMLElement seatIdIn = add(editForm, "md-outlined-text-field", "");
            seatIdIn.className = "org-edit-seat-id";
            seatIdIn.setAttribute("label", Labels.t("inbox.orgProp.editSeatId", "에이전트 ID"));
            setFieldValue(seatIdIn, str(cfg, "seat_id"));
            HTMLElement epIn = add(editForm, "md-outlined-text-field", "");
            epIn.className = "org-edit-endpoint";
            epIn.setAttribute("label", Labels.t("inbox.orgProp.editEndpoint", "엔드포인트 프로필"));
            setFieldValue(epIn, str(cfg, "endpoint_profile"));
            HTMLElement respIn = add(editForm, "md-outlined-text-field", "");
            respIn.className = "org-edit-responsibility";
            respIn.setAttribute("label", Labels.t("inbox.orgProp.editResponsibility", "담당 업무 (R&R)"));
            setFieldValue(respIn, str(cfg, "responsibility"));
            HTMLElement instIn = add(editForm, "md-outlined-text-field", "");
            instIn.className = "org-edit-instructions";
            instIn.setAttribute("label", Labels.t("inbox.orgProp.editInstructions", "행동 지침"));
            setFieldValue(instIn, str(cfg, "instructions"));
            HTMLElement saveBtn = add(editForm, "md-filled-tonal-button", Labels.t("inbox.orgProp.saveEdit", "구성 수정 저장"));
            saveBtn.className = "org-proposal-save-edit-btn";
            saveBtn.addEventListener("click", ev -> {
                cfg.put("seat_id", new com.google.gwt.json.client.JSONString(fieldValue(seatIdIn).trim()));
                cfg.put("endpoint_profile", new com.google.gwt.json.client.JSONString(fieldValue(epIn).trim()));
                cfg.put("responsibility", new com.google.gwt.json.client.JSONString(fieldValue(respIn).trim()));
                cfg.put("instructions", new com.google.gwt.json.client.JSONString(fieldValue(instIn).trim()));
                prop.put("proposed_config", cfg);
                Host.submitOrgProposal(prop.toString(), r -> {});
            });
        }
        c.appendChild(det);

        HTMLElement footer = add(c, "footer", "");
        String cfgHash = str(prop, "config_hash");
        String targetNode = str(prop, "target_node");
        String propZone = str(obj(prop, "scope"), "zone");
        if (propZone.isEmpty()) propZone = "secure";
        final String finalZone = propZone;

        if (canApprove) {
            HTMLElement approveBtn = add(footer, "md-filled-button", Labels.t("inbox.orgProp.approve", "생성/변경 승인"));
            approveBtn.className = "org-proposal-approve-btn";
            if ("needs_edit".equals(state)) {
                approveBtn.setAttribute("disabled", "");
            }
            approveBtn.addEventListener("click", ev -> {
                String body = "{\"zone\":\"" + finalZone + "\",\"action\":\"approve\",\"expected_version\":" + ver
                        + ",\"expected_config_hash\":\"" + cfgHash + "\",\"target_node\":\"" + targetNode + "\"}";
                Host.decideOrgProposal(pid, body, r -> {});
            });
        }

        HTMLElement deferBtn = add(footer, "md-outlined-button", Labels.t("inbox.orgProp.defer", "보류"));
        deferBtn.className = "org-proposal-defer-btn";
        deferBtn.addEventListener("click", ev -> {
            String body = "{\"zone\":\"" + finalZone + "\",\"action\":\"defer\",\"expected_version\":" + ver + "}";
            Host.decideOrgProposal(pid, body, r -> {});
        });

        HTMLElement rejectBtn = add(footer, "md-text-button", Labels.t("inbox.orgProp.reject", "기각"));
        rejectBtn.className = "org-proposal-reject-btn";
        rejectBtn.addEventListener("click", ev -> {
            String body = "{\"zone\":\"" + finalZone + "\",\"action\":\"reject\",\"expected_version\":" + ver + "}";
            Host.decideOrgProposal(pid, body, r -> {});
        });
    }

    private void renderHandoff(JSONObject job, String hKey) {
        String node = str(job, "node"), id = str(job, "id"), state = str(job, "status");
        String zone = str(job, "zone"), project = str(job, "project"), expires = str(job, "expires");
        String badgeLabel = "review".equals(state)
                ? Labels.t("remote.status.review", "검토 대기")
                : ("running".equals(state)
                ? Labels.t("remote.status.running", "실행 중")
                : Labels.t("remote.status.pending", "승인 대기"));
        String tone = "running".equals(state) ? "active" : "warn";
        HTMLElement c = cardIn(root(), Labels.t("remote.request", "원격 작업 요청"),
                node + " / " + str(job, "parent") + " → " + str(job, "seat"), badgeLabel, tone);
        c.setAttribute("data-handoff", hKey);
        c.classList.add("handoff-card");

        HTMLElement meta = add(c, "div", "");
        meta.className = "handoff-meta";
        String proto = str(job, "protocol");
        String a2aState = str(job, "a2a_state");
        if (!proto.isEmpty()) {
            HTMLElement prb = add(meta, "span", proto.toUpperCase() + (a2aState.isEmpty() ? "" : " · " + a2aState));
            prb.className = "badge active";
        }
        if (!zone.isEmpty()) {
            HTMLElement zb = add(meta, "span", zone);
            zb.className = "badge neutral";
        }
        if (!project.isEmpty()) {
            HTMLElement pb = add(meta, "span", project);
            pb.className = "badge neutral";
        }
        if (!expires.isEmpty()) {
            HTMLElement eb = add(meta, "span", Labels.t("remote.expires", "만료") + ": " + expires);
            eb.className = "badge neutral";
        }

        String localCaseId = str(job, "case_id");
        String seatId = str(job, "seat");
        String targetWorkspace = str(job, "workspace_id");
        if (!targetWorkspace.isEmpty()) {
            HTMLElement wsb = add(meta, "span", Labels.t("remote.workspace", "워크스페이스") + ": " + targetWorkspace);
            wsb.className = "badge neutral";
        }
        if (!seatId.isEmpty()) {
            HTMLElement sb = add(meta, "span", Labels.t("remote.seat", "컴패니언") + ": " + seatId);
            sb.className = "badge neutral";
        }
        field(c, Labels.t("seats.remoteNode", "원격 노드"), node);
        if (!str(job, "id").isEmpty()) field(c, Labels.t("remote.a2aTaskId", "A2A Task ID"), str(job, "id"));
        if (!project.isEmpty()) field(c, Labels.t("seats.remoteProject", "공유 프로젝트"), project);
        if (!targetWorkspace.isEmpty()) field(c, Labels.t("remote.workspace", "대상 워크스페이스"), targetWorkspace);
        if (!localCaseId.isEmpty()) field(c, Labels.t("remote.caseId", "실행 케이스"), localCaseId);
        renderMarkdown(c, str(job, "request"));
        if (!str(job, "expected").isEmpty()) {
            field(c, Labels.t("cases.peerExpected", "기대 결과"), str(job, "expected"));
        }
        if ("running".equals(state)) {
            HTMLElement runNote = add(c, "p", Labels.t("remote.running", "에이전트 실행 중"));
            runNote.className = "inquiry-caution";
            if (!localCaseId.isEmpty() || !seatId.isEmpty()) {
                divider(c);
                HTMLElement foot = add(c, "footer", "");
                if (!localCaseId.isEmpty()) {
                    HTMLElement viewBtn = actionWithIcon(foot, Labels.t("remote.viewCase", "케이스 보기"),
                            () -> Host.openHandoffCase(targetWorkspace, localCaseId, true), false, Icons.ARROW_RIGHT, true);
                    viewBtn.classList.add("handoff-case-btn");
                }
                if (!seatId.isEmpty()) {
                    HTMLElement dockBtn = actionWithIcon(foot, Labels.t("remote.viewDock", "독에서 실시간 보기"),
                            () -> Host.openHandoffDock(targetWorkspace, seatId, localCaseId), true, Icons.COMMENT_QUESTION, false);
                    dockBtn.classList.add("handoff-dock-btn");
                }
            }
            return;
        }
        if ("review".equals(state)) {
            HTMLElement report = add(c, "md-outlined-text-field", "");
            report.className = "handoff-report";
            report.setAttribute("type", "textarea");
            report.setAttribute("rows", "5");
            report.setAttribute("label", Labels.t("remote.report", "회신 내용"));
            String initialDraft = draftHandoffReports.containsKey(hKey) ? draftHandoffReports.get(hKey) : str(job, "draft");
            setFieldValue(report, initialDraft);
            report.addEventListener("input", e -> draftHandoffReports.put(hKey, fieldValue(report)));
            divider(c);
            HTMLElement foot = add(c, "footer", "");
            actionWithIcon(foot, Labels.t("remote.release", "검토한 결과 보내기"), () -> {
                String text = fieldValue(report);
                draftHandoffReports.remove(hKey);
                Host.decideHandoff(node, id, "release", text);
            }, true, Icons.CIRCLE_CHECK_SOLID, false);
            if (!localCaseId.isEmpty()) {
                HTMLElement viewBtn = actionWithIcon(foot, Labels.t("remote.viewCase", "케이스 보기"),
                        () -> Host.openHandoffCase(targetWorkspace, localCaseId, true), false, Icons.ARROW_RIGHT, true);
                viewBtn.classList.add("handoff-case-btn");
            }
            actionWithIcon(foot, Labels.t("remote.reject", "거절"), () -> {
                draftHandoffReports.remove(hKey);
                Host.decideHandoff(node, id, "reject", "");
            }, false, Icons.BAN, false);
        } else {
            HTMLElement notice = add(c, "p", Labels.t("remote.returnNotice", "승인하면 대상 에이전트가 실행합니다. 결과는 검토 후 회신합니다."));
            notice.className = "inquiry-caution";
            divider(c);
            HTMLElement foot = add(c, "footer", "");
            actionWithIcon(foot, Labels.t("remote.approve", "실행 승인"),
                    () -> Host.decideHandoff(node, id, "approve", ""), true, Icons.CIRCLE_CHECK_SOLID, false);
            actionWithIcon(foot, Labels.t("remote.reject", "거절"),
                    () -> Host.decideHandoff(node, id, "reject", ""), false, Icons.BAN, false);
        }
    }

    private void renderDecision(JSONObject payload, JSONObject row, String id, String caseId, String cardKey) {
        JSONObject inquiriesMap = obj(payload, "inquiries");
        JSONObject assigneesMap = obj(payload, "assignees");
        JSONObject caseLinksMap = obj(payload, "case_links");
        JSONObject ciReportsMap = obj(payload, "ci_reports");
        JSONObject gitopsReportsMap = obj(payload, "gitops_reports");
        JSONObject canaryReportsMap = obj(payload, "canary_reports");
        JSONObject docRefsMap = obj(payload, "doc_refs");
        String riskTier = str(row, "risk_tier");
        boolean highRisk = "high".equals(riskTier);
        boolean alreadyResolved = row != null && row.get("resolved") != null
                && row.get("resolved").isBoolean() != null && row.get("resolved").isBoolean().booleanValue();

        String kind = str(row, "kind");
        String refId = str(row, "ref_id").trim();
        JSONObject caseGoalsMap = obj(payload, "case_goals");
        String caseGoal = (caseGoalsMap != null && !caseId.isEmpty()) ? str(caseGoalsMap, caseId).trim() : "";
        String decisionHeadline = str(row, "headline").trim();
        String cardTitle = !caseGoal.isEmpty() ? caseGoal : decisionHeadline;
        String headerCode = !caseId.isEmpty()
                ? (caseId + " / " + id)
                : (!refId.isEmpty() ? (refId + " / " + id) : id);
        HTMLElement c = card(headerCode, cardTitle, decisionKindLabel(kind));
        c.setAttribute("data-decision-id", id);
        c.className = "inbox-card";
        decorateCardBadge(c, decisionKindIcon(kind));
        if (!caseGoal.isEmpty() && !decisionHeadline.isEmpty() && !caseGoal.equals(decisionHeadline)) {
            HTMLElement subH = add(c, "div", "");
            subH.className = "inbox-decision-sub";
            renderMarkdown(subH, decisionHeadline);
        }
        if (!caseId.isEmpty()) {
            Element hdrCode = c.querySelector("header > code");
            if (hdrCode != null) {
                String origCode = hdrCode.textContent;
                hdrCode.textContent = "";
                hdrCode.className = "card-link-code";
                hdrCode.setAttribute("role", "link");
                hdrCode.setAttribute("tabindex", "0");
                Icons.inline(hdrCode, Icons.FOLDER_OPEN);
                hdrCode.appendChild(DomGlobal.document.createTextNode(origCode));
                hdrCode.addEventListener("click", evt -> Host.go("/cases/" + URL.encodePathSegment(caseId)));
            }
        } else if (!refId.isEmpty() && ("deploy_approve".equals(kind) || "milestone_waive".equals(kind) || "release_failure_triage".equals(kind))) {
            Element hdrCode = c.querySelector("header > code");
            if (hdrCode != null) {
                String origCode = hdrCode.textContent;
                hdrCode.textContent = "";
                hdrCode.className = "card-link-code";
                hdrCode.setAttribute("role", "link");
                hdrCode.setAttribute("tabindex", "0");
                Icons.inline(hdrCode, Icons.ROCKET_SOLID);
                hdrCode.appendChild(DomGlobal.document.createTextNode(origCode));
                String targetRoute;
                int colon = refId.indexOf(':');
                if (("milestone_waive".equals(kind) || "release_failure_triage".equals(kind)) && colon > 0 && colon + 1 < refId.length()) {
                    targetRoute = "/releases/" + URL.encodePathSegment(refId.substring(0, colon))
                            + "?milestone=" + URL.encodeQueryString(refId.substring(colon + 1));
                } else {
                    targetRoute = "/releases/" + URL.encodePathSegment(refId);
                }
                final String relRoute = targetRoute;
                hdrCode.addEventListener("click", evt -> Host.go(relRoute));
            }
        }
        if (caseLinksMap != null && !caseId.isEmpty()) {
            externalLinks(c, values(caseLinksMap, caseId));
        }

        HTMLElement summaryStrip = add(c, "div", "");
        summaryStrip.className = "inbox-summary-grid";
        summaryCell(summaryStrip, Labels.t("inbox.s001", "결정 유형"), decisionKindLabel(kind), Icons.COMPASS_DRAFTING);
        summaryCell(summaryStrip, Labels.t("inbox.s002", "위험 등급"), riskTierLabel(riskTier), highRisk ? Icons.TRIANGLE_EXCLAMATION_SOLID : Icons.SHIELD_CHECK);
        summaryCell(summaryStrip, Labels.t("inbox.s003", "보류 시 영향"), str(row, "blocking_impact"), Icons.CLOCK);
        if (!str(row, "ref_id").isEmpty()) {
            summaryCell(summaryStrip, Labels.t("inbox.s004", "검토 대상"), str(row, "ref_id"), Icons.CODE_BRANCH);
        }
        String assignedSeat = "";
        JSONObject caseSeatsMap = obj(payload, "case_seats");
        if (caseSeatsMap != null) assignedSeat = str(caseSeatsMap, caseId).trim();
        if (assignedSeat.isEmpty() && assigneesMap != null) {
            for (JSONValue sv : values(assigneesMap, id)) {
                if (sv.isString() != null && !sv.isString().stringValue().trim().isEmpty()) {
                    assignedSeat = sv.isString().stringValue().trim();
                    break;
                }
            }
        }
        if (!assignedSeat.isEmpty()) {
            String assignedSess = "";
            JSONObject caseSessMap = obj(payload, "case_sessions");
            if (caseSessMap != null) assignedSess = str(caseSessMap, caseId).trim();
            HTMLElement cell = add(summaryStrip, "div", "");
            cell.className = "inbox-summary-cell";
            HTMLElement key = add(cell, "span", "");
            key.className = "inbox-summary-label";
            Icons.inline(key, Icons.USERS);
            key.appendChild(DomGlobal.document.createTextNode(Labels.t("inbox.agent", "컴패니언")));
            HTMLElement val = add(cell, "span", "");
            val.className = "inbox-summary-agent-val";
            add(val, "strong", assignedSeat);
            appendAgentStatusBadge(val, payload, assignedSeat, assignedSess);
        }

        JSONObject decisionContextsMap = obj(payload, "decision_contexts");
        if (decisionContextsMap != null) {
            renderDecisionContextBrief(c, obj(decisionContextsMap, id), kind);
        }

        JSONObject review = obj(row, "declassify");
        boolean declass = "declassify".equals(kind);
        boolean reviewable = review != null && !str(review, "source_sha256").isEmpty() && !str(review, "public_payload_sha256").isEmpty();
        if (reviewable) {
            HTMLElement declassMeta = add(c, "div", "");
            declassMeta.className = "inbox-summary-grid";
            summaryCell(declassMeta, Labels.t("inbox.s005", "사내 원본"), str(review, "source_uri"), Icons.LOCK);
            summaryCell(declassMeta, Labels.t("inbox.s006", "외부 게시 경로"), str(review, "target_public_uri"), Icons.GLOBE);
            summaryCell(declassMeta, Labels.t("inbox.s007", "무결성 대조"), Labels.t("inbox.s008", "원본 및 공개본 위변조 방지 고정됨"), Icons.SHIELD_CHECK_SOLID);
            add(c, "pre", str(review, "public_payload"));
        } else if (declass) {
            add(c, "p", Labels.t("inbox.s009", "검토할 공개본이 없습니다. 원본을 확인하고 반출을 다시 요청하세요."));
        } else if (!str(row, "target_sha256").isEmpty()) {
            fieldWithIcon(c, Labels.t("inbox.s007", "무결성 대조"), Labels.t("inbox.s010", "승인 대상 스냅샷 고정됨"), Icons.SHIELD_CHECK_SOLID);
        }

        if (ciReportsMap != null) {
            renderCIReport(c, obj(ciReportsMap, id));
        }
        if (gitopsReportsMap != null) {
            renderGitOpsReport(c, obj(gitopsReportsMap, id));
        }
        if (canaryReportsMap != null) {
            renderCanaryReport(c, obj(canaryReportsMap, id));
        }
        if (docRefsMap != null) {
            renderDocReferences(c, values(docRefsMap, id));
        }

        // High-risk unresolved approvals require a server-issued one-time `evidence_token` minted by
        // `POST /api/decisions/evidence`. Keep `<details class="evidence-gate">` open by default so
        // operators see the evidence immediately, keep approval buttons enabled, and auto-mint on click.
        boolean freshTok = hasFreshToken(cardKey);
        if (!freshTok) {
            evidenceTokens.remove(cardKey);
            evidenceTokenMintedAtMs.remove(cardKey);
        }
        boolean[] tokenReady = new boolean[]{!highRisk || alreadyResolved || freshTok};
        boolean[] requesting = new boolean[]{false};
        List<HTMLElement> gatedApprovalButtons = new ArrayList<>();
        HTMLDetailsElement[] evGateHolder = new HTMLDetailsElement[]{null};
        Element[] gateIconHolder = new Element[]{null};
        HTMLElement[] gateTextHolder = new HTMLElement[]{null};

        List<JSONValue> evItems = values(row, "tried_and_evidence");
        Consumer<Runnable> requestTokenAndThen = onReady -> {
            if (requesting[0]) return;
            requesting[0] = true;
            tokenReady[0] = false;
            failedEvidenceGates.remove(cardKey);
            for (HTMLElement b : gatedApprovalButtons) b.setAttribute("disabled", "");
            if (gateIconHolder[0] != null) Icons.update(gateIconHolder[0], Icons.ARROWS_ROTATE);
            if (gateTextHolder[0] != null) {
                gateTextHolder[0].textContent = Labels.t("inbox.s014", "검증 근거 확인 중 - 일회용 승인 토큰 발급 요청…");
            }
            Host.inspectEvidence(caseId, id, tok -> {
                requesting[0] = false;
                for (HTMLElement b : gatedApprovalButtons) b.removeAttribute("disabled");
                if (tok == null || tok.isEmpty()) {
                    tokenReady[0] = false;
                    failedEvidenceGates.add(cardKey);
                    if (gateIconHolder[0] != null) Icons.update(gateIconHolder[0], Icons.TRIANGLE_EXCLAMATION_SOLID);
                    if (gateTextHolder[0] != null) {
                        gateTextHolder[0].textContent = Labels.t("inbox.s015", "승인 토큰 발급 실패 — 다시 눌러 재시도 (") + evItems.size() + Labels.t("inbox.s012", "건)");
                    }
                    return;
                }
                failedEvidenceGates.remove(cardKey);
                evidenceTokens.put(cardKey, tok);
                evidenceTokenMintedAtMs.put(cardKey, JsDate.now());
                tokenReady[0] = true;
                if (gateIconHolder[0] != null) Icons.update(gateIconHolder[0], Icons.SHIELD_CHECK_SOLID);
                if (gateTextHolder[0] != null) {
                    gateTextHolder[0].textContent = Labels.t("inbox.s011", "검증 근거 열람 완료 - 일회용 승인 토큰 발급됨 (") + evItems.size() + Labels.t("inbox.s012", "건)");
                }
                if (onReady != null) onReady.run();
            });
        };

        if (highRisk && !alreadyResolved && !evItems.isEmpty()) {
            HTMLDetailsElement evGate = (HTMLDetailsElement) DomGlobal.document.createElement("details");
            evGateHolder[0] = evGate;
            evGate.className = "doc-reader evidence-gate";
            boolean defaultOpen = !collapsedEvidenceGates.contains(cardKey);
            boolean hadFailedMint = failedEvidenceGates.contains(cardKey) && !tokenReady[0];
            if (defaultOpen) evGate.open = true;
            HTMLElement gateSummary = add(evGate, "summary", "");
            Element gateIcon = Icons.inline(gateSummary,
                    tokenReady[0] ? Icons.SHIELD_CHECK_SOLID : (hadFailedMint ? Icons.TRIANGLE_EXCLAMATION_SOLID : Icons.SHIELD_CHECK));
            gateIconHolder[0] = gateIcon;
            HTMLElement gateText = add(gateSummary, "span",
                    tokenReady[0]
                            ? Labels.t("inbox.s011", "검증 근거 열람 완료 - 일회용 승인 토큰 발급됨 (") + evItems.size() + Labels.t("inbox.s012", "건)")
                            : (hadFailedMint
                                    ? Labels.t("inbox.s015", "승인 토큰 발급 실패 — 다시 눌러 재시도 (") + evItems.size() + Labels.t("inbox.s012", "건)")
                                    : Labels.t("inbox.s013", "고위험 결정 — 검증 근거 (승인 시 일회용 토큰 자동 발급, ") + evItems.size() + Labels.t("inbox.s012", "건)")));
            gateTextHolder[0] = gateText;
            for (JSONValue item : evItems) {
                String line = humanizeEvidenceLine(item.isString().stringValue());
                if (!line.isEmpty()) add(evGate, "blockquote", line);
            }

            HTMLElement reissueBtn = add(evGate, "md-outlined-button", Labels.t("inbox.s016", "일회용 승인 토큰 재발급"));
            reissueBtn.className = "reissue-token";
            Icons.slot(reissueBtn, "icon", Icons.KEY);
            reissueBtn.addEventListener("click", evt -> {
                evidenceTokens.remove(cardKey);
                evidenceTokenMintedAtMs.remove(cardKey);
                failedEvidenceGates.remove(cardKey);
                requestTokenAndThen.accept(null);
            });

            boolean[] ignoreInitialToggle = new boolean[]{defaultOpen};
            evGate.addEventListener("toggle", evt -> {
                if (ignoreInitialToggle[0]) {
                    ignoreInitialToggle[0] = false;
                    if (evGate.open) return;
                }
                if (evGate.open) {
                    collapsedEvidenceGates.remove(cardKey);
                } else {
                    collapsedEvidenceGates.add(cardKey);
                }
            });
            c.appendChild(evGate);
        } else {
            for (JSONValue item : evItems) {
                String line = humanizeEvidenceLine(item.isString().stringValue());
                if ("agent_clarify".equals(kind)) renderMarkdown(c, item.isString().stringValue());
                else if (!line.isEmpty()) {
                    HTMLElement bq = add(c, "blockquote", "");
                    bq.className = "md-quote";
                    renderMarkdown(bq, line);
                }
            }
        }

        String snapshot = str(payload, "snapshot_token");

        // Inline editable proposal form for `case_propose` cards (CASE-NERV-360).
        final String[] propOrigGoal = new String[]{""};
        final String[] propOrigDetails = new String[]{""};
        final String[] propOrigSeat = new String[]{""};
        final int[] propOrigMinutes = new int[]{0};
        final boolean isEditableCaseProposal = "case_propose".equals(kind) && !alreadyResolved;
        if (isEditableCaseProposal) {
            JSONObject draftsMap = obj(payload, "proposal_drafts");
            JSONObject draftObj = draftsMap != null ? obj(draftsMap, id) : null;
            JSONObject propGoalsMap = obj(payload, "case_goals");
            JSONObject propSpec = obj(row, "case_proposal");
            propOrigGoal[0] = draftObj != null && !str(draftObj, "goal").isEmpty()
                    ? str(draftObj, "goal")
                    : (propGoalsMap != null ? str(propGoalsMap, caseId) : "");
            propOrigDetails[0] = draftObj != null ? str(draftObj, "details") : "";
            propOrigSeat[0] = draftObj != null && !str(draftObj, "assigned_seat").isEmpty()
                    ? str(draftObj, "assigned_seat")
                    : (propSpec != null ? str(propSpec, "suggested_seat") : "");
            propOrigMinutes[0] = draftObj != null ? jsonInt(draftObj, "max_minutes") : 0;

            String curGoal = draftProposalGoals.getOrDefault(cardKey, propOrigGoal[0]);
            String curDetails = draftProposalDetails.getOrDefault(cardKey, propOrigDetails[0]);
            String curSeat = draftProposalSeats.getOrDefault(cardKey, propOrigSeat[0]);
            String curMinutes = draftProposalMinutes.getOrDefault(cardKey, propOrigMinutes[0] > 0 ? String.valueOf(propOrigMinutes[0]) : "");

            HTMLDetailsElement editDetails = (HTMLDetailsElement) DomGlobal.document.createElement("details");
            editDetails.className = "doc-reader case-proposal-edit-details";
            if (expandedProposalEdits.contains(cardKey)) editDetails.open = true;
            HTMLElement editSum = add(editDetails, "summary", "");
            Icons.inline(editSum, Icons.FILE_LINES);
            add(editSum, "span", Labels.t("inbox.caseProp.editSummary", "제안 내용 수정 후 승인"));
            HTMLElement editedBadge = add(editSum, "span", Labels.t("inbox.caseProp.editedBadge", "수정됨"));
            editedBadge.className = "badge active case-proposal-edited-badge";

            HTMLElement form = add(editDetails, "div", "");
            form.className = "case-proposal-edit-form";

            HTMLElement goalIn = add(form, "md-outlined-text-field", "");
            goalIn.className = "case-propose-edit-goal";
            goalIn.setAttribute("label", Labels.t("inbox.caseProp.goal", "케이스 목표"));
            setFieldValue(goalIn, curGoal);

            HTMLElement detailsIn = add(form, "md-outlined-text-field", "");
            detailsIn.className = "case-propose-edit-details";
            detailsIn.setAttribute("type", "textarea");
            detailsIn.setAttribute("rows", "4");
            detailsIn.setAttribute("label", Labels.t("inbox.caseProp.details", "상세 지시사항"));
            setFieldValue(detailsIn, curDetails);

            HTMLElement rowGrid = add(form, "div", "");
            rowGrid.className = "case-proposal-edit-row";

            HTMLElement seatSel = (HTMLElement) DomGlobal.document.createElement("md-outlined-select");
            seatSel.className = "case-propose-edit-seat";
            seatSel.setAttribute("label", Labels.t("inbox.caseProp.seat", "컴패니언"));
            Icons.slot(seatSel, "leading-icon", Icons.USERS);
            Set<String> seatChoices = new LinkedHashSet<>();
            if (!propOrigSeat[0].isEmpty()) seatChoices.add(propOrigSeat[0]);
            for (JSONValue sv : values(payload, "available_seats")) {
                if (sv != null && sv.isString() != null && !sv.isString().stringValue().trim().isEmpty()) {
                    seatChoices.add(sv.isString().stringValue().trim());
                }
            }
            if (!curSeat.isEmpty()) seatChoices.add(curSeat);
            HTMLElement autoOpt = (HTMLElement) DomGlobal.document.createElement("md-select-option");
            autoOpt.setAttribute("value", "");
            if (curSeat.isEmpty()) autoOpt.setAttribute("selected", "");
            add(autoOpt, "div", Labels.t("inbox.caseProp.seatAuto", "자동 배정")).setAttribute("slot", "headline");
            seatSel.appendChild(autoOpt);
            for (String sId : seatChoices) {
                HTMLElement opt = (HTMLElement) DomGlobal.document.createElement("md-select-option");
                opt.setAttribute("value", sId);
                if (sId.equals(curSeat)) opt.setAttribute("selected", "");
                add(opt, "div", sId).setAttribute("slot", "headline");
                seatSel.appendChild(opt);
            }
            rowGrid.appendChild(seatSel);

            HTMLElement minIn = add(rowGrid, "md-outlined-text-field", "");
            minIn.className = "case-propose-edit-minutes";
            minIn.setAttribute("type", "number");
            minIn.setAttribute("min", "1");
            minIn.setAttribute("label", Labels.t("inbox.caseProp.maxMinutes", "실행 시간 예산 (분)"));
            setFieldValue(minIn, curMinutes);

            HTMLElement editActions = add(form, "div", "");
            editActions.className = "case-proposal-edit-actions";
            HTMLElement resetBtn = add(editActions, "md-text-button", Labels.t("inbox.caseProp.reset", "원본으로 되돌리기"));
            resetBtn.className = "case-propose-edit-reset";

            Runnable syncEditedBadge = () -> {
                String g = draftProposalGoals.getOrDefault(cardKey, propOrigGoal[0]).trim();
                String d = draftProposalDetails.getOrDefault(cardKey, propOrigDetails[0]).trim();
                String s = draftProposalSeats.getOrDefault(cardKey, propOrigSeat[0]).trim();
                String mStr = draftProposalMinutes.getOrDefault(cardKey, propOrigMinutes[0] > 0 ? String.valueOf(propOrigMinutes[0]) : "").trim();
                String origMStr = propOrigMinutes[0] > 0 ? String.valueOf(propOrigMinutes[0]) : "";
                boolean dirty = !g.equals(propOrigGoal[0].trim())
                        || !d.equals(propOrigDetails[0].trim())
                        || !s.equals(propOrigSeat[0].trim())
                        || !mStr.equals(origMStr);
                if (dirty) {
                    editedBadge.removeAttribute("hidden");
                    resetBtn.removeAttribute("hidden");
                } else {
                    editedBadge.setAttribute("hidden", "");
                    resetBtn.setAttribute("hidden", "");
                }
            };
            syncEditedBadge.run();

            goalIn.addEventListener("input", evt -> {
                draftProposalGoals.put(cardKey, fieldValue(goalIn));
                syncEditedBadge.run();
            });
            detailsIn.addEventListener("input", evt -> {
                draftProposalDetails.put(cardKey, fieldValue(detailsIn));
                syncEditedBadge.run();
            });
            seatSel.addEventListener("change", evt -> {
                draftProposalSeats.put(cardKey, fieldValue(seatSel));
                syncEditedBadge.run();
            });
            minIn.addEventListener("input", evt -> {
                draftProposalMinutes.put(cardKey, fieldValue(minIn));
                syncEditedBadge.run();
            });
            resetBtn.addEventListener("click", evt -> {
                draftProposalGoals.remove(cardKey);
                draftProposalDetails.remove(cardKey);
                draftProposalSeats.remove(cardKey);
                draftProposalMinutes.remove(cardKey);
                setFieldValue(goalIn, propOrigGoal[0]);
                setFieldValue(detailsIn, propOrigDetails[0]);
                setFieldValue(seatSel, propOrigSeat[0]);
                setFieldValue(minIn, propOrigMinutes[0] > 0 ? String.valueOf(propOrigMinutes[0]) : "");
                syncEditedBadge.run();
            });
            editDetails.addEventListener("toggle", evt -> {
                if (editDetails.open) expandedProposalEdits.add(cardKey);
                else expandedProposalEdits.remove(cardKey);
            });
            c.appendChild(editDetails);
        }

        HTMLElement optionsStack = add(c, "div", "");
        optionsStack.className = "inbox-options-list";
        List<JSONObject> clarifySecondary = new ArrayList<>();
        int answerIdx = 0;
        for (JSONValue item : values(row, "options")) {
            JSONObject option = item.isObject();
            String key = str(option, "option_id"), label = str(option, "label");
            if (declass && !reviewable && isApprovalChoice(row, key)) continue;
            if ("agent_clarify".equals(kind) && ("resume_autonomous".equals(key) || "complete_without_changes".equals(key))) {
                clarifySecondary.add(option);
                continue;
            }
            if ("answer_text".equals(key) && "agent_clarify".equals(kind)) {
                HTMLElement form = add(optionsStack, "div", "");
                form.className = "inbox-answer-form";
                HTMLElement input = add(form, "md-outlined-text-field", "");
                input.className = "inquiry-input agent-prompt-textarea";
                input.setAttribute("type","textarea");
                input.setAttribute("rows","3");
                input.setAttribute("label",Labels.t("inbox.instructionLabel", "에이전트에게 전달할 지시사항"));
                setFieldValue(input,draftInstructions.getOrDefault(cardKey,""));
                HTMLElement send = add(form,"md-filled-button",Labels.t("inbox.sendInstruction", "지시사항 보내기"));
                send.className = "inbox-answer-send";
                if (fieldValue(input).trim().isEmpty()) send.setAttribute("disabled","");
                input.addEventListener("input", evt -> {
                    String draft=fieldValue(input);
                    draftInstructions.put(cardKey,draft);
                    if (draft.trim().isEmpty()) send.setAttribute("disabled","");
                    else send.removeAttribute("disabled");
                });
                send.addEventListener("click",evt -> {
                    String answer=fieldValue(input).trim();
                    if (!answer.isEmpty()) Host.resolveQuick(caseId,id,key,snapshot,answer);
                });
                continue;
            }
            boolean isApproval = isApprovalChoice(row, key);
            boolean isClarifyAnswer = "agent_clarify".equals(kind) && key.startsWith("answer_");
            HTMLElement choice = add(optionsStack, "section", "");
            choice.className = isClarifyAnswer ? "inbox-option-row is-clarify-choice" : "inbox-option-row";
            HTMLElement detailCol = add(choice, "div", "");
            detailCol.className = "inbox-option-detail";
            String outcome = str(option, "expected_outcome").trim();
            String risk = str(option, "risk").trim();
            if (isClarifyAnswer) {
                answerIdx++;
                HTMLElement titleRow = add(detailCol, "div", "");
                titleRow.className = "inbox-option-title-row";
                add(titleRow, "span", String.valueOf(answerIdx)).className = "inbox-option-index";
                add(titleRow, "div", label).className = "inbox-option-title";
                if (!outcome.isEmpty() && !"현재 에이전트 호출에 답변".equals(outcome)) {
                    fieldWithIcon(detailCol, Labels.t("inbox.s017", "예상 결과"), outcome, Icons.ARROW_RIGHT);
                }
                if (!risk.isEmpty()) {
                    fieldWithIcon(detailCol, Labels.t("inbox.s018", "검토 위험"), risk, Icons.SHIELD_CHECK);
                }
            } else {
                if (!outcome.isEmpty()) {
                    fieldWithIcon(detailCol, Labels.t("inbox.s017", "예상 결과"), outcome, Icons.ARROW_RIGHT);
                }
                if (!risk.isEmpty()) {
                    fieldWithIcon(detailCol, Labels.t("inbox.s018", "검토 위험"), risk, Icons.SHIELD_CHECK);
                }
            }
            HTMLElement actionCol = add(choice, "div", "");
            actionCol.className = "inbox-option-action";
            boolean primary = key.equals(str(row, "recommendation"));
            String btnLabel = isClarifyAnswer ? Labels.t("inbox.selectChoice", "선택") : label;
            HTMLElement btn = add(actionCol, primary ? "md-filled-button" : "md-filled-tonal-button", btnLabel);
            if (isClarifyAnswer) {
                btn.setAttribute("aria-label", label);
            }
            if (primary) {
                Icons.slot(btn, "icon", Icons.CHECK);
            } else if (isClarifyAnswer || "resume_autonomous".equals(key)) {
                Icons.slot(btn, "icon", Icons.ARROW_RIGHT);
            } else if ("complete_without_changes".equals(key)) {
                Icons.slot(btn, "icon", Icons.CHECK);
            } else {
                Icons.slot(btn, "icon", (isApproval || key.startsWith("merge_case:")) ? Icons.CODE_BRANCH : Icons.BAN);
            }
            if (highRisk && isApproval && !alreadyResolved) {
                gatedApprovalButtons.add(btn);
            }
            boolean quickConfirm = ("case_propose".equals(kind) && ("admit_case".equals(key) || key.startsWith("merge_case:")))
                    || ("agent_clarify".equals(kind) && ("resume_autonomous".equals(key) || "complete_without_changes".equals(key)));
            btn.addEventListener("click", evt -> {
                if (highRisk && isApproval && !alreadyResolved) {
                    String confirmLabel = buildHighRiskConfirmLabel(label, str(row, "ref_id"), evItems);
                    Runnable openConfirm = () -> Host.resolve(caseId, id, key, confirmLabel, snapshot, evidenceTokens.getOrDefault(cardKey, ""));
                    if (!hasFreshToken(cardKey)) {
                        if (evGateHolder[0] != null) evGateHolder[0].open = true;
                        collapsedEvidenceGates.remove(cardKey);
                        requestTokenAndThen.accept(openConfirm);
                        return;
                    }
                    openConfirm.run();
                    return;
                }
                if (quickConfirm) {
                    if (isEditableCaseProposal && "admit_case".equals(key)) {
                        JSONObject ov = new JSONObject();
                        String g = draftProposalGoals.getOrDefault(cardKey, propOrigGoal[0]).trim();
                        String d = draftProposalDetails.getOrDefault(cardKey, propOrigDetails[0]).trim();
                        String s = draftProposalSeats.getOrDefault(cardKey, propOrigSeat[0]).trim();
                        String mStr = draftProposalMinutes.getOrDefault(cardKey, propOrigMinutes[0] > 0 ? String.valueOf(propOrigMinutes[0]) : "").trim();
                        if (!g.isEmpty() && !g.equals(propOrigGoal[0].trim())) {
                            ov.put("goal", new com.google.gwt.json.client.JSONString(g));
                        }
                        if (!d.isEmpty() && !d.equals(propOrigDetails[0].trim())) {
                            ov.put("details", new com.google.gwt.json.client.JSONString(d));
                        }
                        if (!s.isEmpty() && !s.equals(propOrigSeat[0].trim())) {
                            ov.put("assigned_seat", new com.google.gwt.json.client.JSONString(s));
                        }
                        if (!mStr.isEmpty()) {
                            try {
                                int mVal = Integer.parseInt(mStr);
                                if (mVal > 0 && mVal != propOrigMinutes[0]) {
                                    ov.put("max_minutes", new com.google.gwt.json.client.JSONNumber(mVal));
                                }
                            } catch (NumberFormatException ignored) {}
                        }
                        if (!ov.keySet().isEmpty()) {
                            Host.resolveCaseProposal(caseId, id, key, snapshot, ov.toString());
                            return;
                        }
                    }
                    Host.resolveQuick(caseId, id, key, snapshot, "");
                    return;
                }
                Host.resolve(caseId, id, key, label, snapshot, evidenceTokens.getOrDefault(cardKey, ""));
            });
        }
        List<JSONValue> sysActions = values(row, "system_actions");
        if (!clarifySecondary.isEmpty() || !sysActions.isEmpty()) {
            divider(c);
            HTMLElement controls = add(c, "footer", "");
            for (JSONObject opt : clarifySecondary) {
                String key = str(opt, "option_id");
                String label = str(opt, "label");
                actionWithIcon(controls, label, () -> Host.resolveQuick(caseId, id, key, snapshot, ""), false,
                        "complete_without_changes".equals(key) ? Icons.CHECK : Icons.ARROW_RIGHT, false);
            }
            for (JSONValue item : sysActions) {
                String key = item.isString().stringValue();
                String label = key.equals("defer")
                        ? Labels.t("inbox.s019", "결정 보류")
                        : (key.equals("abort_case")
                        ? ("case_propose".equals(kind) ? Labels.t("inbox.s061", "제안 기각") : Labels.t("inbox.s020", "케이스 중단"))
                        : key);
                if ("defer".equals(key)) {
                    actionWithIcon(controls, label, () -> Host.resolve(caseId, id, key, label, snapshot, ""), false, Icons.CLOCK, false);
                } else {
                    actionWithIcon(controls, label, () -> Host.resolve(caseId, id, key, label, snapshot, ""), false, "abort_case".equals(key) ? Icons.BAN : null, false);
                }
            }
        }
    }

    private String buildHighRiskConfirmLabel(String label, String refId, List<JSONValue> evItems) {
        StringBuilder sb = new StringBuilder(label != null ? label : "");
        if (refId != null && !refId.trim().isEmpty()) {
            sb.append("\n").append(Labels.t("inbox.s004", "검토 대상")).append(": ").append(refId.trim());
        }
        int shown = 0;
        if (evItems != null) {
            for (JSONValue item : evItems) {
                if (item == null || item.isString() == null) continue;
                String line = humanizeEvidenceLine(item.isString().stringValue()).trim();
                if (line.isEmpty()) continue;
                if (shown == 0) sb.append("\n");
                sb.append("\n• ").append(line);
                shown++;
                if (shown >= 4) break;
            }
        }
        return sb.toString();
    }

    private static int jsonInt(JSONObject o, String key) {
        if (o == null || o.get(key) == null || o.get(key).isNumber() == null) return 0;
        return (int) Math.round(o.get(key).isNumber().doubleValue());
    }

    private void renderDecisionContextBrief(HTMLElement parent, JSONObject ctxObj, String kind) {
        if (ctxObj == null) return;
        JSONObject relObj = obj(ctxObj, "release");
        String caseDetails = str(ctxObj, "case_details").trim();
        List<JSONValue> todos = values(ctxObj, "todos");
        List<JSONValue> prs = values(ctxObj, "pull_requests");
        List<JSONValue> protectedPaths = values(ctxObj, "protected_paths");
        String latestSummary = str(ctxObj, "latest_summary").trim();
        if (relObj == null && caseDetails.isEmpty() && todos.isEmpty() && prs.isEmpty()
                && protectedPaths.isEmpty() && latestSummary.isEmpty()) {
            return;
        }

        HTMLElement brief = add(parent, "section", "");
        brief.className = "inbox-context-brief";
        HTMLElement hdr = add(brief, "div", "");
        hdr.className = "inbox-ctx-header";
        HTMLElement titleWrap = add(hdr, "span", "");
        titleWrap.className = "inbox-ctx-title";
        Icons.inline(titleWrap, Icons.COMPASS_DRAFTING);
        titleWrap.appendChild(DomGlobal.document.createTextNode(Labels.t("inbox.ctx.title", "승인 컨텍스트 브리핑")));

        if (!caseDetails.isEmpty() || !latestSummary.isEmpty() || !prs.isEmpty()) {
            HTMLDetailsElement preview = (HTMLDetailsElement) DomGlobal.document.createElement("details");
            preview.className = "inbox-inline-preview";
            add(preview, "summary", Labels.t("inbox.ctx.inlinePreview", "인라인 근거 미리보기 (PR · 요약 · 상세 원문)"));
            HTMLElement pBody = add(preview, "div", "");
            pBody.className = "inbox-inline-preview-body";
            if (!prs.isEmpty()) {
                HTMLElement prRow = add(pBody, "div", "");
                prRow.className = "inbox-inline-pr-list";
                for (JSONValue pv : prs) {
                    JSONObject pr = pv.isObject();
                    if (pr == null) continue;
                    String prLabel = str(pr, "repo") + "#" + str(pr, "number");
                    String prTitle = str(pr, "title");
                    HTMLElement prItem = add(prRow, "div", prTitle.isEmpty() ? prLabel : prLabel + " — " + prTitle);
                    prItem.className = "inbox-inline-pr-item";
                }
            }
            if (!latestSummary.isEmpty()) {
                HTMLElement sumBox = add(pBody, "div", "");
                sumBox.className = "inbox-inline-summary";
                renderMarkdown(sumBox, latestSummary);
            }
            if (!caseDetails.isEmpty()) {
                HTMLElement detBox = add(pBody, "div", "");
                detBox.className = "inbox-inline-details";
                String excerpt = caseDetails.length() > 1600 ? caseDetails.substring(0, 1600) + "\n…" : caseDetails;
                renderMarkdown(detBox, excerpt);
            }
            brief.appendChild(preview);
        }

        if (relObj != null) {
            HTMLElement relLink = add(hdr, "md-text-button", Labels.t("inbox.ctx.viewReleases", "릴리즈 보드 보기"));
            relLink.className = "inbox-ctx-rel-link";
            Icons.slot(relLink, "icon", Icons.ROCKET_SOLID);
            relLink.addEventListener("click", evt -> Host.go("/releases"));

            HTMLElement relBox = add(brief, "div", "");
            relBox.className = "inbox-ctx-release";
            String relId = str(relObj, "release_id").trim();
            String relVer = str(relObj, "version").trim();
            String relTitle = str(relObj, "title").trim();
            String candSha = str(relObj, "candidate_sha").trim();
            String rollbackRef = str(relObj, "rollback_ref").trim();

            HTMLElement relMeta = add(relBox, "div", "");
            relMeta.className = "inbox-ctx-release-meta";
            StringBuilder relLabel = new StringBuilder();
            if (!relVer.isEmpty()) relLabel.append(relVer);
            if (!relId.isEmpty() && !relId.equals(relVer)) {
                if (relLabel.length() > 0) relLabel.append(" · ");
                relLabel.append(relId);
            }
            if (!relTitle.isEmpty()) {
                if (relLabel.length() > 0) relLabel.append(" — ");
                relLabel.append(relTitle);
            }
            if (relLabel.length() > 0) {
                add(relMeta, "strong", relLabel.toString());
            }
            if (!candSha.isEmpty()) {
                String shortSha = candSha.length() > 10 ? candSha.substring(0, 10) : candSha;
                HTMLElement shaPill = add(relMeta, "code", Labels.t("inbox.ctx.candidate", "후보 SHA") + ": " + shortSha);
                shaPill.className = "inbox-ctx-chip";
                shaPill.title = candSha;
            }
            String binding = str(relObj, "candidate_binding");
            if (!binding.isEmpty()) {
                add(relMeta, "code", Labels.t("inbox.ctx.binding", "후보 묶음 지문") + " · " + binding).className = "inbox-ctx-chip";
            }
            for (JSONValue value : values(relObj, "candidate_targets")) {
                JSONObject target = value.isObject();
                if (target != null) {
                    add(relMeta, "code", str(target, "repo") + " → " + str(target, "commit_sha")).className = "inbox-ctx-chip";
                }
            }
            if (!rollbackRef.isEmpty()) {
                HTMLElement rbPill = add(relMeta, "code", Labels.t("inbox.ctx.rollback", "Rollback 기준") + ": " + rollbackRef);
                rbPill.className = "inbox-ctx-chip";
            }

            List<JSONValue> stages = values(relObj, "stage_summaries");
            if (!stages.isEmpty()) {
                HTMLElement stageRow = add(relBox, "div", "");
                stageRow.className = "inbox-ctx-stages";
                add(stageRow, "span", Labels.t("inbox.ctx.stages", "스테이지 관문")).className = "inbox-ctx-label";
                for (JSONValue sv : stages) {
                    JSONObject st = sv.isObject();
                    if (st == null) continue;
                    String sid = str(st, "stage_id").trim();
                    int passed = jsonInt(st, "passed");
                    int total = jsonInt(st, "total");
                    HTMLElement chip = add(stageRow, "span", sid + " " + passed + "/" + total);
                    chip.className = (total > 0 && passed >= total) ? "inbox-ctx-stage-chip is-passed" : "inbox-ctx-stage-chip";
                }
            }

            List<JSONValue> incCases = values(relObj, "included_cases");
            if (!incCases.isEmpty()) {
                HTMLElement casesWrap = add(relBox, "div", "");
                casesWrap.className = "inbox-ctx-cases";
                add(casesWrap, "div", Labels.t("inbox.ctx.includedCases", "포함된 케이스") + " (" + incCases.size() + ")").className = "inbox-ctx-label";
                for (JSONValue cv : incCases) {
                    JSONObject inc = cv.isObject();
                    if (inc == null) continue;
                    String cid = str(inc, "case_id").trim();
                    String goal = str(inc, "goal").trim();
                    HTMLElement row = add(casesWrap, "div", "");
                    row.className = "inbox-ctx-case-row";
                    HTMLElement codeLink = add(row, "code", cid);
                    codeLink.className = "card-link-code";
                    codeLink.setAttribute("role", "link");
                    codeLink.setAttribute("tabindex", "0");
                    codeLink.addEventListener("click", evt -> Host.go("/cases/" + URL.encodePathSegment(cid)));
                    if (!goal.isEmpty()) {
                        add(row, "span", goal).className = "inbox-ctx-case-goal";
                    }
                    List<JSONValue> incPrs = values(inc, "pull_requests");
                    for (JSONValue pv : incPrs) {
                        appendContextPrLink(row, pv.isObject());
                    }
                }
            }
        }

        if (!protectedPaths.isEmpty()) {
            HTMLElement pathWrap = add(brief, "div", "");
            pathWrap.className = "inbox-ctx-paths";
            add(pathWrap, "span", Labels.t("inbox.ctx.protectedPaths", "요청 보호 경로")).className = "inbox-ctx-label";
            for (JSONValue pv : protectedPaths) {
                if (pv.isString() == null) continue;
                String p = pv.isString().stringValue().trim();
                if (!p.isEmpty()) add(pathWrap, "code", p).className = "inbox-ctx-path-chip";
            }
        }

        if (!caseDetails.isEmpty()) {
            HTMLElement detWrap = add(brief, "div", "");
            detWrap.className = "inbox-ctx-details";
            add(detWrap, "div", Labels.t("inbox.ctx.background", "케이스 배경")).className = "inbox-ctx-label";
            HTMLElement mdBody = add(detWrap, "div", "");
            mdBody.className = "inbox-ctx-md";
            renderMarkdown(mdBody, caseDetails);
        }

        if (!todos.isEmpty()) {
            int doneCount = 0;
            for (JSONValue tv : todos) {
                JSONObject td = tv.isObject();
                if (td != null && "done".equals(str(td, "status"))) doneCount++;
            }
            HTMLElement todoWrap = add(brief, "div", "");
            todoWrap.className = "inbox-ctx-todos";
            add(todoWrap, "div", Labels.t("inbox.ctx.todos", "작업 진행 현황") + " (" + doneCount + "/" + todos.size() + ")").className = "inbox-ctx-label";
            HTMLElement ul = add(todoWrap, "ul", "");
            ul.className = "inbox-ctx-todo-list";
            for (JSONValue tv : todos) {
                JSONObject td = tv.isObject();
                if (td == null) continue;
                String st = str(td, "status");
                String mark = "done".equals(st) ? "✓ " : ("in_progress".equals(st) ? "▸ " : "○ ");
                HTMLElement li = add(ul, "li", mark + str(td, "title"));
                li.className = "inbox-ctx-todo-item is-" + (st.isEmpty() ? "pending" : st);
            }
        }

        if (!prs.isEmpty()) {
            HTMLElement prWrap = add(brief, "div", "");
            prWrap.className = "inbox-ctx-prs";
            add(prWrap, "span", Labels.t("inbox.ctx.prs", "연결 PR")).className = "inbox-ctx-label";
            for (JSONValue pv : prs) {
                appendContextPrLink(prWrap, pv.isObject());
            }
        }

        if (!latestSummary.isEmpty()) {
            HTMLElement latWrap = add(brief, "div", "");
            latWrap.className = "inbox-ctx-latest";
            add(latWrap, "div", Labels.t("inbox.ctx.latest", "최근 에이전트 작업 요약")).className = "inbox-ctx-label";
            add(latWrap, "p", latestSummary).className = "inbox-ctx-latest-text";
        }
    }

    private void appendContextPrLink(HTMLElement parent, JSONObject pr) {
        if (pr == null) return;
        int num = jsonInt(pr, "number");
        String title = str(pr, "title").trim();
        String url = str(pr, "url").trim();
        String label = num > 0 ? ("PR #" + num + (title.isEmpty() ? "" : " " + title)) : title;
        if (label.isEmpty()) return;
        if (!url.isEmpty() && (url.startsWith("https://") || url.startsWith("http://"))) {
            HTMLElement a = add(parent, "a", "↗ " + label);
            a.className = "ext-link inbox-ctx-pr-link";
            a.setAttribute("href", url);
            a.setAttribute("target", "_blank");
            a.setAttribute("rel", "noopener noreferrer");
        } else {
            add(parent, "code", label).className = "inbox-ctx-chip";
        }
    }

    private void renderManualDirectiveBox(
            HTMLElement cardEl,
            String caseId,
            String decisionId,
            String cardKey,
            String kind,
            JSONObject decisionRow,
            String snapshot,
            JSONObject payload,
            JSONObject assigneesMap
    ) {
        HTMLDetailsElement box = (HTMLDetailsElement) DomGlobal.document.createElement("details");
        box.className = "inbox-directive-box";
        if (expandedDirectives.contains(cardKey) || "agent_clarify".equals(kind)) {
            box.open = true;
        }
        box.addEventListener("toggle", evt -> {
            if (box.open) expandedDirectives.add(cardKey);
            else expandedDirectives.remove(cardKey);
        });
        HTMLElement summary = add(box, "summary", "");
        Icons.inline(summary, Icons.COMPASS_DRAFTING);
        add(summary, "span", Labels.t("inbox.directiveTitle", "수기 실행 지침 전달 (에이전트 및 세션 지정)"));

        LinkedHashSet<String> seatSet = new LinkedHashSet<>();
        if (assigneesMap != null) {
            for (JSONValue sv : values(assigneesMap, decisionId)) {
                if (sv.isString() != null && !sv.isString().stringValue().trim().isEmpty()) {
                    seatSet.add(sv.isString().stringValue().trim());
                }
            }
        }
        JSONObject seatSessionsMap = obj(payload, "seat_sessions");
        if (seatSessionsMap != null) {
            for (String seatKey : seatSessionsMap.keySet()) {
                if (seatKey != null && !seatKey.trim().isEmpty()) {
                    seatSet.add(seatKey.trim());
                }
            }
        }
        List<String> seats = new ArrayList<>(seatSet);

        HTMLElement form = add(box, "div", "");
        form.className = "inbox-directive-form";

        HTMLElement seatSelect = (HTMLElement) DomGlobal.document.createElement("md-outlined-select");
        seatSelect.className = "directive-seat";
        seatSelect.setAttribute("label", Labels.t("inbox.directiveSeat", "실행 에이전트"));
        seatSelect.setAttribute("aria-label", Labels.t("inbox.directiveSeat", "실행 에이전트"));
        Icons.slot(seatSelect, "leading-icon", Icons.USERS);
        String savedSeat = draftDirectiveSeats.get(cardKey);
        String initialSeat = (savedSeat != null && seats.contains(savedSeat)) ? savedSeat : (seats.isEmpty() ? "" : seats.get(0));
        for (String seatId : seats) {
            HTMLElement opt = (HTMLElement) DomGlobal.document.createElement("md-select-option");
            opt.setAttribute("value", seatId);
            if (seatId.equals(initialSeat)) opt.setAttribute("selected", "");
            add(opt, "div", seatId).setAttribute("slot", "headline");
            seatSelect.appendChild(opt);
        }
        form.appendChild(seatSelect);

        HTMLElement newSessionInput = (HTMLElement) DomGlobal.document.createElement("md-outlined-text-field");
        newSessionInput.className = "directive-session-input";
        newSessionInput.setAttribute("label", Labels.t("inbox.directiveNewSession", "세션 ID 직접 입력"));
        newSessionInput.setAttribute("aria-label", Labels.t("inbox.directiveNewSession", "세션 ID 직접 입력"));
        newSessionInput.setAttribute("placeholder", "default");
        Icons.slot(newSessionInput, "leading-icon", Icons.CODE_BRANCH);
        newSessionInput.setAttribute("hidden", "");

        SessionSuggestBox sessionBox = new SessionSuggestBox(
                form,
                "",
                "directive-session",
                Labels.t("inbox.directiveSession", "에이전트 세션"),
                newSessionInput,
                picked -> draftDirectiveSessions.put(cardKey, picked)
        );
        form.appendChild(newSessionInput);

        JSONObject caseSessionsMap = obj(payload, "case_sessions");
        Runnable rebuildDirectiveSessions = () -> {
            String curSeat = fieldValue(seatSelect).trim();
            if (curSeat.isEmpty()) curSeat = initialSeat;
            Set<String> extra = new LinkedHashSet<>();
            JSONObject owners = obj(payload, "case_seats");
            String caseAssignedSess = caseSessionsMap != null && owners != null && curSeat.equals(str(owners, caseId)) ? str(caseSessionsMap, caseId).trim() : "";
            if (!caseAssignedSess.isEmpty()) extra.add(caseAssignedSess);
            List<SessionSuggestBox.SessionItem> items = SessionSuggestBox.parseSeatItems(payload, curSeat, extra);
            String prefSess = SessionSuggestBox.resolvePreferredSession(payload, curSeat, items);
            String activeSess = draftDirectiveSessions.get(cardKey);
            if (activeSess == null || activeSess.trim().isEmpty()) {
                activeSess = !caseAssignedSess.isEmpty() ? caseAssignedSess : prefSess;
                draftDirectiveSessions.put(cardKey, activeSess);
            }
            sessionBox.updateItems(curSeat, items, prefSess, activeSess);
        };
        rebuildDirectiveSessions.run();

        seatSelect.addEventListener("change", evt -> {
            String pickedSeat = fieldValue(seatSelect).trim();
            draftDirectiveSeats.put(cardKey, pickedSeat);
            draftDirectiveSessions.remove(cardKey);
            sessionBox.selectExisting("default");
            rebuildDirectiveSessions.run();
        });

        HTMLElement directiveInput = add(form, "md-outlined-text-field", "");
        directiveInput.className = "directive-input agent-prompt-textarea";
        directiveInput.setAttribute("type", "textarea");
        directiveInput.setAttribute("rows", "3");
        directiveInput.setAttribute("label", Labels.t("inbox.directiveLabel", "수기 실행 지침"));
        directiveInput.setAttribute("placeholder", Labels.t("inbox.directivePlaceholder", "지정한 에이전트와 세션에 전달할 구체적인 실행 지침을 입력하세요..."));
        directiveInput.setAttribute("aria-label", Labels.t("inbox.directiveLabel", "수기 실행 지침"));
        setFieldValue(directiveInput, draftDirectives.getOrDefault(cardKey, ""));

        HTMLElement sendBtn = add(form, "md-filled-tonal-button", Labels.t("inbox.directiveSend", "지침 전달 및 실행"));
        sendBtn.className = "directive-send";
        Icons.slot(sendBtn, "icon", Icons.PAPER_PLANE);
        if (fieldValue(directiveInput).trim().isEmpty()) sendBtn.setAttribute("disabled", "");
        directiveInput.addEventListener("input", evt -> {
            String draft = fieldValue(directiveInput);
            draftDirectives.put(cardKey, draft);
            if (draft.trim().isEmpty()) sendBtn.setAttribute("disabled", "");
            else sendBtn.removeAttribute("disabled");
        });
        sendBtn.addEventListener("click", evt -> {
            String dirText = fieldValue(directiveInput).trim();
            if (dirText.isEmpty()) return;
            String pickedSeat = fieldValue(seatSelect).trim();
            if (pickedSeat.isEmpty()) pickedSeat = initialSeat;
            String pickedSess = sessionBox.currentSession();
            draftDirectives.remove(cardKey);
            Host.resolveDirective(caseId, decisionId, "custom_directive", snapshot, "", pickedSeat, pickedSess, dirText);
        });

        cardEl.appendChild(box);
    }

    private void renderInquiryBox(
            HTMLElement cardEl,
            String caseId,
            String decisionId,
            String cardKey,
            JSONObject decisionRow,
            boolean highRisk,
            JSONObject payload,
            JSONObject inquiriesMap,
            JSONObject assigneesMap
    ) {
        HTMLElement box = add(cardEl, "div", "");
        box.className = "inquiry-box";

        HTMLElement head = add(box, "div", "");
        head.className = "inquiry-head";
        HTMLElement h3 = add(head, "h3", "");
        Icons.inline(h3, Icons.COMMENT_QUESTION);
        add(h3, "span", Labels.t("inbox.s023", "결정 전 컴패니언 질의 및 참고 의견"));

        List<String> seats = new ArrayList<>();
        if (assigneesMap != null) {
            for (JSONValue sv : values(assigneesMap, decisionId)) {
                if (sv.isString() != null && !sv.isString().stringValue().isEmpty()) {
                    seats.add(sv.isString().stringValue());
                }
            }
        }
        if (seats.isEmpty()) {
            JSONObject rev = obj(decisionRow, "declassify");
            String prod = rev == null ? "" : str(rev, "producer_seat");
            seats.add(prod.isEmpty() ? "coordinator" : prod);
        }

        List<JSONValue> history = inquiriesMap == null ? new ArrayList<>() : values(inquiriesMap, decisionId);
        if (!history.isEmpty()) {
            Element threadHost = box;
            if (highRisk) {
                HTMLDetailsElement collapse = (HTMLDetailsElement) DomGlobal.document.createElement("details");
                collapse.className = "inquiry-collapse";
                if (expandedInquiries.contains(cardKey)) collapse.open = true;
                HTMLElement colSum = add(collapse, "summary", "");
                Icons.inline(colSum, Icons.COMMENT_QUESTION);
                colSum.appendChild(DomGlobal.document.createTextNode(Labels.t("inbox.s024", "참고용 질의응답 펼치기 (") + history.size() + Labels.t("inbox.s025", "건 - 미검증 응답은 승인 근거에서 제외)")));
                collapse.addEventListener("toggle", evt -> {
                    if (collapse.open) expandedInquiries.add(cardKey);
                    else expandedInquiries.remove(cardKey);
                });
                box.appendChild(collapse);
                threadHost = collapse;
            }
            HTMLElement thread = add(threadHost, "div", "");
            thread.className = "inquiry-thread";
            for (JSONValue iv : history) {
                JSONObject inq = iv.isObject();
                if (inq == null) continue;
                String src = str(inq, "source");
                String seat = str(inq, "target_seat");
                String inqSess = str(inq, "session_id");
                String del = str(inq, "delegate");
                String errMsg = str(inq, "error");
                boolean isAgentConsult = "delegate_consult".equals(src);
                boolean isSecurityAlert = "security_alert".equals(src);

                HTMLElement turn = add(thread, "div", "");
                turn.className = "inquiry-turn";
                turn.setAttribute("data-source", src.isEmpty() ? "context_brief" : src);

                HTMLElement metaRow = add(turn, "div", "");
                metaRow.className = "inquiry-meta";
                String sessPrefix = (!inqSess.isEmpty() && !"default".equals(inqSess)) ? ("[" + inqSess + "] ") : "";
                HTMLElement qEl = add(metaRow, "div", sessPrefix + Labels.t("inbox.s026", "질문 (") + seat + Labels.t("inbox.s027", " 앞): ") + str(inq, "question"));
                qEl.className = "inquiry-q";

                String badgeText = isSecurityAlert ? Labels.t("inbox.s028", "보안 경보 - 응답 폐기")
                        : (isAgentConsult ? Labels.t("inbox.s029", "에이전트 답변 - 검증 안 됨") : Labels.t("inbox.s030", "코디네이터 요약 - 에이전트 런타임 미호출"));
                String badgeTone = isSecurityAlert ? "error" : (isAgentConsult ? "warn" : "neutral");
                HTMLElement srcBadge = add(metaRow, "small", badgeText);
                srcBadge.setAttribute("data-tone", badgeTone);

                if (!errMsg.isEmpty()) {
                    HTMLElement errEl = add(turn, "div", Labels.t("inbox.s031", "에이전트 런타임 호출 오류 기록: ") + errMsg);
                    errEl.className = "inquiry-err";
                }

                String speaker = isAgentConsult
                        ? (seat + (del.isEmpty() ? "" : " / " + del) + Labels.t("inbox.s032", " (미검증 의견)"))
                        : Labels.t("inbox.s033", "코디네이터 (원장 사실 요약)");
                HTMLElement aEl = add(turn, "div", "");
                aEl.className = "inquiry-a";
                add(aEl, "div", speaker).className = "inquiry-speaker";
                renderMarkdown(aEl, str(inq, "answer"));

                if (isAgentConsult) {
                    HTMLElement warnEl = add(turn, "p", Labels.t("inbox.s034", "주의: 검증되지 않은 에이전트 자유 산문입니다. 승인 여부는 상단 해시와 러너 영수증만으로 결정하세요."));
                    warnEl.className = "inquiry-caution";
                }
            }
        }

        HTMLElement seatSelect = (HTMLElement) DomGlobal.document.createElement("md-outlined-select");
        seatSelect.className = "inquiry-seat decision-ask-seat";
        seatSelect.setAttribute("label", Labels.t("inbox.s035", "컴패니언"));
        seatSelect.setAttribute("placeholder", Labels.t("inbox.s035", "컴패니언"));
        seatSelect.setAttribute("aria-label", Labels.t("inbox.s035", "컴패니언"));
        Icons.slot(seatSelect, "leading-icon", Icons.USERS);
        String savedSeat = draftSeats.get(cardKey);
        String initialSeat = savedSeat != null && seats.contains(savedSeat) ? savedSeat : (seats.isEmpty() ? "" : seats.get(0));
        for (String seatId : seats) {
            HTMLElement opt = (HTMLElement) DomGlobal.document.createElement("md-select-option");
            opt.setAttribute("value", seatId);
            if (seatId.equals(initialSeat)) opt.setAttribute("selected", "");
            add(opt, "div", seatId).setAttribute("slot", "headline");
            seatSelect.appendChild(opt);
        }

        HTMLElement newSessionInput = (HTMLElement) DomGlobal.document.createElement("md-outlined-text-field");
        newSessionInput.className = "inquiry-session-input decision-ask-session";
        newSessionInput.setAttribute("label", Labels.t("inbox.s064", "새 세션 ID"));
        newSessionInput.setAttribute("aria-label", Labels.t("inbox.s064", "새 세션 ID"));
        newSessionInput.setAttribute("placeholder", "s-2");
        Icons.slot(newSessionInput, "leading-icon", Icons.CODE_BRANCH);
        newSessionInput.setAttribute("hidden", "");

        HTMLElement input = (HTMLElement) DomGlobal.document.createElement("md-outlined-text-field");
        input.className = "inquiry-input agent-prompt-textarea decision-ask-input";
        input.setAttribute("type", "textarea");
        input.setAttribute("rows", "4");
        input.setAttribute("label", Labels.t("inbox.s038", "담당자에게 보낼 질문"));
        input.setAttribute("placeholder", Labels.t("inbox.s037", "담당자에게 근거, 영향, 롤백, 대안을 질문하세요…"));
        input.setAttribute("aria-label", Labels.t("inbox.s038", "담당자에게 보낼 질문"));
        String savedDraft = draftQuestions.get(cardKey);
        if (savedDraft != null) {
            setFieldValue(input, savedDraft);
        }
        input.addEventListener("input", evt -> draftQuestions.put(cardKey, fieldValue(input)));

        HTMLElement pendingSlot = add(box, "div", "");
        pendingSlot.className = "inquiry-pending-slot";

        HTMLElement presets = add(box, "md-chip-set", "");
        presets.className = "inquiry-presets";
        String[] quickQuestions = new String[]{
                Labels.t("inbox.s039", "실패 시 롤백과 복구 절차는?"),
                Labels.t("inbox.s040", "다른 선택지와 핵심 차이는?"),
                Labels.t("inbox.s041", "놓친 부작용이나 선행 조건은?")
        };
        for (String preset : quickQuestions) {
            HTMLElement btn = add(presets, "md-suggestion-chip", "");
            btn.setAttribute("label", preset);
            btn.className = "preset-chip";
            Icons.slot(btn, "icon", Icons.LIGHTBULB);
            btn.addEventListener("click", evt -> {
                setFieldValue(input, preset);
                draftQuestions.put(cardKey, preset);
                input.focus();
            });
        }

        HTMLElement formRow = add(box, "div", "");
        formRow.className = "inquiry-form";
        formRow.appendChild(seatSelect);

        SessionSuggestBox sessionBox = new SessionSuggestBox(
                formRow,
                "",
                "inquiry-session",
                Labels.t("inbox.s062", "대화 세션 선택"),
                newSessionInput,
                picked -> draftSessions.put(cardKey, picked)
        );
        formRow.appendChild(newSessionInput);
        formRow.appendChild(input);

        JSONObject caseSessionsMap = obj(payload, "case_sessions");
        Runnable rebuildSessionOptions = () -> {
            String curSeat = fieldValue(seatSelect).trim();
            if (curSeat.isEmpty()) curSeat = initialSeat;

            Set<String> extra = new LinkedHashSet<>();
            String latestHistorySess = "";
            for (JSONValue iv : history) {
                JSONObject inq = iv.isObject();
                if (inq != null && !str(inq, "session_id").isEmpty()) {
                    String s = str(inq, "session_id").trim();
                    if (curSeat.equals(str(inq, "target_seat"))) {
                        extra.add(s);
                        latestHistorySess = s;
                    }
                }
            }
            JSONObject owners = obj(payload, "case_seats");
            String caseAssignedSess = caseSessionsMap != null && owners != null && curSeat.equals(str(owners, caseId)) ? str(caseSessionsMap, caseId).trim() : "";
            if (!caseAssignedSess.isEmpty()) {
                extra.add(caseAssignedSess);
            }

            List<SessionSuggestBox.SessionItem> items = SessionSuggestBox.parseSeatItems(payload, curSeat, extra);
            String prefSess = SessionSuggestBox.resolvePreferredSession(payload, curSeat, items);
            String activeSess = draftSessions.get(cardKey);
            if (activeSess == null || activeSess.trim().isEmpty()) {
                if (!latestHistorySess.isEmpty()) {
                    activeSess = latestHistorySess;
                } else if (!caseAssignedSess.isEmpty()) {
                    activeSess = caseAssignedSess;
                } else {
                    activeSess = prefSess;
                }
                draftSessions.put(cardKey, activeSess);
            }
            sessionBox.updateItems(curSeat, items, prefSess, activeSess);
        };
        rebuildSessionOptions.run();

        seatSelect.addEventListener("change", evt -> {
            String pickedSeat = fieldValue(seatSelect).trim();
            draftSeats.put(cardKey, pickedSeat);
            draftSessions.remove(cardKey);
            sessionBox.selectExisting("default");
            rebuildSessionOptions.run();
        });

        HTMLElement sendBtn = add(formRow, "md-filled-tonal-button", Labels.t("inbox.s042", "질문 보내기"));
        sendBtn.className = "inquiry-send";
        Icons.slot(sendBtn, "icon", Icons.PAPER_PLANE);

        final java.util.function.Consumer<String[]>[] dispatchInquiryRef = new java.util.function.Consumer[]{null};

        Runnable renderPendingSlot = () -> {
            while (pendingSlot.firstChild != null) pendingSlot.removeChild(pendingSlot.firstChild);
            String[] pendingInfo = pendingQuestions.get(cardKey);
            String[] failedInfo = pendingInfo == null ? failedQuestions.get(cardKey) : null;
            if (pendingInfo == null && failedInfo == null) {
                pendingSlot.setAttribute("hidden", "");
                sendBtn.removeAttribute("disabled");
                return;
            }
            pendingSlot.removeAttribute("hidden");
            if (pendingInfo != null) {
                sendBtn.setAttribute("disabled", "");
                String pSeat = pendingInfo[0];
                String pSess = pendingInfo[1];
                String pQuestion = pendingInfo[2];
                String displaySess = pSess.length() > 18 ? (pSess.substring(0, 8) + "...") : pSess;

                HTMLElement pendingThread = add(pendingSlot, "div", "");
                pendingThread.className = "inquiry-pending-thread";
                HTMLElement pendingTurn = add(pendingThread, "div", "");
                pendingTurn.className = "chat-exchange chat-exchange-pending";
                pendingTurn.setAttribute("data-pending", "true");

                HTMLElement userBubble = add(pendingTurn, "div", "");
                userBubble.className = "chat-bubble chat-bubble-user";
                HTMLElement userMeta = add(userBubble, "div", "");
                userMeta.className = "chat-bubble-meta";
                HTMLElement sessTag = add(userMeta, "span", "[" + displaySess + "]");
                sessTag.className = "chat-session-tag";
                sessTag.title = pSess;
                HTMLElement userBody = add(userBubble, "div", "");
                userBody.className = "chat-user-body";
                renderMarkdown(userBody, pQuestion);

                HTMLElement agentBubble = add(pendingTurn, "div", "");
                agentBubble.className = "chat-bubble chat-bubble-agent chat-bubble-pending";
                agentBubble.setAttribute("role", "status");
                agentBubble.setAttribute("aria-live", "polite");
                agentBubble.setAttribute("aria-busy", "true");
                HTMLElement agentHead = add(agentBubble, "div", "");
                agentHead.className = "inquiry-meta chat-agent-head";
                add(agentHead, "span", pSeat).className = "inquiry-speaker";

                HTMLElement pendingStatus = add(agentBubble, "div", "");
                pendingStatus.className = "chat-pending-status";
                HTMLElement spinner = (HTMLElement) DomGlobal.document.createElement("md-circular-progress");
                spinner.className = "chat-pending-spinner";
                spinner.setAttribute("indeterminate", "");
                spinner.setAttribute("aria-hidden", "true");
                pendingStatus.appendChild(spinner);
                add(pendingStatus, "span", Labels.t("inbox.sendingStatus", "보내는 중..."));
                return;
            }
            sendBtn.removeAttribute("disabled");
            final String fSeat = failedInfo[0];
            final String fSess = failedInfo[1];
            final String fQuestion = failedInfo[2];
            final String fErr = failedInfo.length > 3 ? failedInfo[3] : "";
            String displaySess = fSess.length() > 18 ? (fSess.substring(0, 8) + "...") : fSess;

            HTMLElement failedThread = add(pendingSlot, "div", "");
            failedThread.className = "inquiry-pending-thread";
            HTMLElement failedTurn = add(failedThread, "div", "");
            failedTurn.className = "chat-exchange chat-exchange-failed";
            failedTurn.setAttribute("data-failed", "true");

            HTMLElement failedWrap = add(failedTurn, "div", "");
            failedWrap.className = "chat-user-failed-wrap";

            HTMLElement retryBtn = (HTMLElement) DomGlobal.document.createElement("md-icon-button");
            retryBtn.className = "chat-retry-btn";
            retryBtn.setAttribute("type", "button");
            String retryLabel = Labels.t("inbox.retrySend", "다시 보내기");
            retryBtn.setAttribute("aria-label", retryLabel);
            retryBtn.title = retryLabel;
            Icons.inline(retryBtn, Icons.ARROWS_ROTATE);
            retryBtn.addEventListener("click", evt -> {
                if (dispatchInquiryRef[0] != null) {
                    dispatchInquiryRef[0].accept(new String[]{fSeat, fSess, fQuestion});
                }
            });
            failedWrap.appendChild(retryBtn);

            HTMLElement userBubble = add(failedWrap, "div", "");
            userBubble.className = "chat-bubble chat-bubble-user";
            HTMLElement userMeta = add(userBubble, "div", "");
            userMeta.className = "chat-bubble-meta";
            HTMLElement sessTag = add(userMeta, "span", "[" + displaySess + "]");
            sessTag.className = "chat-session-tag";
            sessTag.title = fSess;
            add(userMeta, "span", Labels.t("inbox.sendFailed", "전송 실패")).className = "chat-failed-badge";
            HTMLElement userBody = add(userBubble, "div", "");
            userBody.className = "chat-user-body";
            renderMarkdown(userBody, fQuestion);

            if (!fErr.trim().isEmpty()) {
                add(failedTurn, "div", fErr).className = "chat-failed-error";
            }
        };

        dispatchInquiryRef[0] = args -> {
            if (pendingQuestions.containsKey(cardKey)) return;
            final String resolvedSeat = args[0];
            final String resolvedSess = args[1];
            final String q = args[2];
            failedQuestions.remove(cardKey);
            sessionBox.selectExisting(resolvedSess);
            draftSessions.put(cardKey, resolvedSess);
            draftQuestions.remove(cardKey);
            pendingQuestions.put(cardKey, new String[]{resolvedSeat, resolvedSess, q});
            renderPendingSlot.run();
            Host.ask(caseId, decisionId, resolvedSeat, resolvedSess, q, resJson -> {
                pendingQuestions.remove(cardKey);
                JSONObject parsed = parse(resJson);
                String errMsg = str(parsed, "__nerv_error");
                boolean failed = resJson == null || resJson.trim().isEmpty() || !errMsg.isEmpty();
                if (failed) {
                    failedQuestions.put(cardKey, new String[]{resolvedSeat, resolvedSess, q, errMsg});
                    renderPendingSlot.run();
                } else {
                    failedQuestions.remove(cardKey);
                }
            });
        };
        renderPendingSlot.run();

        Runnable send = () -> {
            if (pendingQuestions.containsKey(cardKey)) return;
            String q = fieldValue(input).trim();
            if (q.isEmpty()) {
                input.focus();
                return;
            }
            String resolvedSeat = fieldValue(seatSelect).trim();
            if (resolvedSeat.isEmpty()) resolvedSeat = initialSeat;
            String resolvedSess = sessionBox.currentSession();
            if (resolvedSess.isEmpty()) resolvedSess = "default";
            setFieldValue(input, "");
            dispatchInquiryRef[0].accept(new String[]{resolvedSeat, resolvedSess, q});
        };
        input.addEventListener("keydown", evt -> {
            KeyboardEvent ke = Js.uncheckedCast(evt);
            if ("Enter".equals(ke.key) && (ke.ctrlKey || ke.metaKey)) {
                evt.preventDefault();
                send.run();
            }
        });
        sendBtn.addEventListener("click", evt -> send.run());
    }

    private static void summaryCell(HTMLElement grid, String label, String value, Icons.Icon icon) {
        if (value == null || value.isEmpty()) return;
        HTMLElement item = add(grid, "div", "");
        item.className = "inbox-summary-cell";
        HTMLElement lbl = add(item, "span", "");
        if (icon != null) Icons.inline(lbl, icon);
        lbl.appendChild(DomGlobal.document.createTextNode(label));
        add(item, "strong", value);
    }

    private static Icons.Icon decisionKindIcon(String kind) {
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

    private static String decisionKindLabel(String kind) {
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

    private static String riskTierLabel(String tier) {
        if ("high".equals(tier)) return Labels.t("inbox.s055", "높음 - 근거 열람 필수");
        if ("medium".equals(tier)) return Labels.t("inbox.s056", "보통");
        if ("low".equals(tier)) return Labels.t("inbox.s057", "낮음");
        return tier == null ? "" : tier;
    }

    private static String humanizeEvidenceLine(String raw) {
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

    private static boolean isApprovalChoice(JSONObject row, String optionId) {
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
