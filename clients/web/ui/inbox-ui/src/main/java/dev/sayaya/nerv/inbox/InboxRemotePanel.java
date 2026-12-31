package dev.sayaya.nerv.inbox;

import dev.sayaya.nerv.components.EntityLinks;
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

import static dev.sayaya.nerv.inbox.Inbox.*;

final class InboxRemotePanel {
    final Inbox host;
    InboxRemotePanel(Inbox host) { this.host = host; }

    void renderOrgProvision(JSONObject prov, String provId, boolean canApprove) {
        renderOrgProvision(root(), prov, provId, canApprove);
    }

    void renderOrgProvision(HTMLElement mountParent, JSONObject prov, String provId, boolean canApprove) {
        HTMLElement effParent = mountParent == null ? root() : mountParent;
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
        HTMLElement c = cardIn(effParent, Labels.t("inbox.orgProv.badge", "에이전트 프로비저닝 복구"),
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
                Inbox.currentGateway.provisionOrgProposal(propId, body, r -> {});
            });
        }
    }

    void renderOrgProposal(JSONObject prop, String pid, boolean canApprove) {
        renderOrgProposal(root(), prop, pid, canApprove);
    }

    void renderOrgProposal(HTMLElement mountParent, JSONObject prop, String pid, boolean canApprove) {
        HTMLElement effParent = mountParent == null ? root() : mountParent;
        String title = str(prop, "title");
        if (title.isEmpty()) title = pid;
        String state = str(prop, "state");
        int ver = (int) num(prop, "version");
        String badgeLabel = "needs_edit".equals(state)
                ? Labels.t("inbox.orgProp.needsEdit", "편집 필요") + " · v" + ver
                : Labels.t("inbox.orgProp.badge", "에이전트 구성 제안") + " · v" + ver;
        String tone = "needs_edit".equals(state) ? "warn" : "active";
        HTMLElement c = cardIn(effParent, Labels.t("inbox.orgProp.badge", "에이전트 구성 제안"), title, badgeLabel, tone);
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
            EntityLinks.fieldWithLinks(c, Labels.t("inbox.orgProp.evidenceCases", "근거 케이스"), String.join(", ", evRefs));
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
                HTMLElement strongEl = add(cell, "strong", "");
                EntityLinks.appendTextWithLinks(strongEl, clean);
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
                String roleSeatId = str(rd, "seat_id");
                String roleSeatLabel = seatDisplayName(host.currentPayload, roleSeatId);
                HTMLElement roleSeatEl = add(row, "strong", roleSeatLabel);
                if (!roleSeatLabel.equals(roleSeatId)) roleSeatEl.title = roleSeatId;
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
                Inbox.currentGateway.submitOrgProposal(prop.toString(), r -> {});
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
                Inbox.currentGateway.decideOrgProposal(pid, body, r -> {});
            });
        }

        HTMLElement deferBtn = add(footer, "md-outlined-button", Labels.t("inbox.orgProp.defer", "보류"));
        deferBtn.className = "org-proposal-defer-btn";
        deferBtn.addEventListener("click", ev -> {
            String body = "{\"zone\":\"" + finalZone + "\",\"action\":\"defer\",\"expected_version\":" + ver + "}";
            Inbox.currentGateway.decideOrgProposal(pid, body, r -> {});
        });

        HTMLElement rejectBtn = add(footer, "md-text-button", Labels.t("inbox.orgProp.reject", "기각"));
        rejectBtn.className = "org-proposal-reject-btn";
        rejectBtn.addEventListener("click", ev -> {
            String body = "{\"zone\":\"" + finalZone + "\",\"action\":\"reject\",\"expected_version\":" + ver + "}";
            Inbox.currentGateway.decideOrgProposal(pid, body, r -> {});
        });
    }

    void renderHandoff(JSONObject job, String hKey) {
        renderHandoff(root(), job, hKey);
    }

    void renderHandoff(HTMLElement mountParent, JSONObject job, String hKey) {
        HTMLElement effParent = mountParent == null ? root() : mountParent;
        String node = str(job, "node"), id = str(job, "id"), state = str(job, "status");
        String zone = str(job, "zone"), project = str(job, "project"), expires = str(job, "expires");
        String badgeLabel = "review".equals(state)
                ? Labels.t("remote.status.review", "검토 대기")
                : ("running".equals(state)
                ? Labels.t("remote.status.running", "실행 중")
                : Labels.t("remote.status.pending", "승인 대기"));
        String tone = "running".equals(state) ? "active" : "warn";
        HTMLElement c = cardIn(effParent, Labels.t("remote.request", "원격 작업 요청"),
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
        if (!localCaseId.isEmpty()) EntityLinks.fieldWithLinks(c, Labels.t("remote.caseId", "실행 케이스"), localCaseId);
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
                            () -> Inbox.currentGateway.openHandoffCase(targetWorkspace, localCaseId, true), false, Icons.ARROW_RIGHT, true);
                    viewBtn.classList.add("handoff-case-btn");
                }
                if (!seatId.isEmpty()) {
                    HTMLElement dockBtn = actionWithIcon(foot, Labels.t("remote.viewDock", "독에서 실시간 보기"),
                            () -> Inbox.currentGateway.openHandoffDock(targetWorkspace, seatId, localCaseId), true, Icons.COMMENT_QUESTION, false);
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
            String initialDraft = host.draftHandoffReports.containsKey(hKey) ? host.draftHandoffReports.get(hKey) : str(job, "draft");
            setFieldValue(report, initialDraft);
            report.addEventListener("input", e -> host.draftHandoffReports.put(hKey, fieldValue(report)));
            divider(c);
            HTMLElement foot = add(c, "footer", "");
            actionWithIcon(foot, Labels.t("remote.release", "검토한 결과 보내기"), () -> {
                String text = fieldValue(report);
                host.draftHandoffReports.remove(hKey);
                Inbox.currentGateway.decideHandoff(node, id, "release", text);
            }, true, Icons.CIRCLE_CHECK_SOLID, false);
            if (!localCaseId.isEmpty()) {
                HTMLElement viewBtn = actionWithIcon(foot, Labels.t("remote.viewCase", "케이스 보기"),
                        () -> Inbox.currentGateway.openHandoffCase(targetWorkspace, localCaseId, true), false, Icons.ARROW_RIGHT, true);
                viewBtn.classList.add("handoff-case-btn");
            }
            actionWithIcon(foot, Labels.t("remote.reject", "거절"), () -> {
                host.draftHandoffReports.remove(hKey);
                Inbox.currentGateway.decideHandoff(node, id, "reject", "");
            }, false, Icons.BAN, false);
        } else {
            HTMLElement notice = add(c, "p", Labels.t("remote.returnNotice", "승인하면 대상 에이전트가 실행합니다. 결과는 검토 후 회신합니다."));
            notice.className = "inquiry-caution";
            divider(c);
            HTMLElement foot = add(c, "footer", "");
            actionWithIcon(foot, Labels.t("remote.approve", "실행 승인"),
                    () -> Inbox.currentGateway.decideHandoff(node, id, "approve", ""), true, Icons.CIRCLE_CHECK_SOLID, false);
            actionWithIcon(foot, Labels.t("remote.reject", "거절"),
                    () -> Inbox.currentGateway.decideHandoff(node, id, "reject", ""), false, Icons.BAN, false);
        }
    }

}
