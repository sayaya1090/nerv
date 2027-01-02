package dev.sayaya.nerv.inbox;

import dev.sayaya.nerv.components.EntityLinks;
import dev.sayaya.nerv.components.Icons;
import dev.sayaya.nerv.components.Labels;
import dev.sayaya.nerv.components.RxBindings;
import dev.sayaya.nerv.components.RxHost;
import dev.sayaya.nerv.components.SessionSuggestBox;
import dev.sayaya.nerv.components.SubscriptionBag;
import dev.sayaya.rx.Observable;
import dev.sayaya.rx.subject.BehaviorSubject;
import dev.sayaya.rx.subject.Subject;

import com.google.gwt.core.client.EntryPoint;
import com.google.gwt.http.client.URL;
import com.google.gwt.json.client.JSONObject;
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

import static dev.sayaya.nerv.inbox.Inbox.*;
import static dev.sayaya.nerv.inbox.InboxDecisionContextRenderer.*;

final class InboxDecisionCard {
    final Inbox host;
    private final InboxProposalEditor proposalEditor;
    private final InboxDecisionActions decisionActions;
    InboxDecisionCard(Inbox host) {
        this.host = host;
        this.proposalEditor = new InboxProposalEditor(host);
        this.decisionActions = new InboxDecisionActions(host);
    }

    static String formatDossierChipLabel(int principles, int corrections, String maturityLevel) {
        List<String> parts = new ArrayList<>();
        if (principles > 0) parts.add(Labels.t("inbox.dossierPrinciples", "원칙") + " " + principles);
        if (corrections > 0) parts.add(Labels.t("inbox.dossierCorrections", "교정") + " " + corrections);
        if (parts.isEmpty() && maturityLevel != null && !maturityLevel.isEmpty()) {
            parts.add(maturityLevel);
        }
        if (parts.isEmpty()) return "";
        return Labels.t("inbox.dossierPrefix", "기억") + " " + String.join(" · ", parts);
    }

    void renderDecision(JSONObject payload, JSONObject row, String id, String caseId, String cardKey) {
        renderDecision(root(), payload, row, id, caseId, cardKey, InboxSurface.PAGE);
    }

    void renderDecision(HTMLElement mountParent, JSONObject payload, JSONObject row, String id, String caseId, String cardKey) {
        renderDecision(mountParent, payload, row, id, caseId, cardKey, InboxSurface.PAGE);
    }

    void renderDecision(HTMLElement mountParent, JSONObject payload, JSONObject row, String id, String caseId, String cardKey, InboxSurface surface) {
        HTMLElement effParent = mountParent == null ? root() : mountParent;
        InboxSurface effSurface = surface == null ? InboxSurface.PAGE : surface;
        boolean compactDrawer = effSurface.isDrawer();
        JSONObject inquiriesMap = obj(payload, "inquiries");
        JSONObject assigneesMap = obj(payload, "assignees");
        JSONObject caseLinksMap = obj(payload, "case_links");
        JSONObject ciReportsMap = obj(payload, "ci_reports");
        JSONObject gitopsReportsMap = obj(payload, "gitops_reports");
        JSONObject canaryReportsMap = obj(payload, "canary_reports");
        JSONObject docRefsMap = obj(payload, "doc_refs");
        String riskTier = str(row, "risk_tier");
        boolean highRisk = RiskTier.HIGH.matches(riskTier);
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
        HTMLElement c = cardIn(effParent, headerCode, cardTitle, decisionKindLabel(kind), "");
        c.setAttribute("data-decision-id", id);
        c.setAttribute("data-decision-kind", kind);
        c.setAttribute("data-risk-tier", riskTier.isEmpty() ? "low" : riskTier);
        c.setAttribute("data-inbox-surface", compactDrawer ? "drawer" : "page");
        c.className = compactDrawer ? "inbox-card is-drawer-card" : "inbox-card";
        decorateCardBadge(c, decisionKindIcon(kind));
        if (!compactDrawer && isBatchApproveEligible(row)) {
            Element hdr = c.querySelector("header");
            if (hdr != null) {
                HTMLElement selWrap = (HTMLElement) DomGlobal.document.createElement("label");
                selWrap.className = "inbox-batch-select";
                selWrap.setAttribute("data-dirty-ignore", "true");
                HTMLElement cb = add(selWrap, "md-checkbox", "");
                cb.setAttribute("aria-label", Labels.t("inbox.batch.selectCard", "일괄 결재 선택"));
                boolean checked = host.selectedBatchKeys.contains(cardKey);
                Js.asPropertyMap(cb).set("checked", checked);
                if (checked) cb.setAttribute("checked", "");
                cb.addEventListener("change", evt -> {
                    Object v = Js.asPropertyMap(cb).get("checked");
                    boolean isChecked = v instanceof Boolean ? (Boolean) v : cb.hasAttribute("checked");
                    if (isChecked) host.selectedBatchKeys.add(cardKey);
                    else host.selectedBatchKeys.remove(cardKey);
                    host.syncBatchToolbar();
                });
                add(selWrap, "span", Labels.t("inbox.batch.selectShort", "선택"));
                hdr.insertBefore(selWrap, hdr.firstChild);
            }
        }
        if (!caseGoal.isEmpty() && !decisionHeadline.isEmpty() && !caseGoal.equals(decisionHeadline)) {
            HTMLElement subH = add(c, "div", "");
            subH.className = "inbox-decision-sub";
            renderMarkdown(subH, decisionHeadline);
        }
        JSONObject caseSeatsMap = obj(payload, "case_seats");
        String lineageSeat = !caseId.isEmpty() && caseSeatsMap != null ? str(caseSeatsMap, caseId).trim() : "";
        if (lineageSeat.isEmpty()) lineageSeat = str(row, "seat_id").trim();
        if (lineageSeat.isEmpty()) {
            JSONObject proposal = obj(row, "case_proposal");
            if (proposal != null) lineageSeat = str(proposal, "suggested_seat").trim();
        }
        String lineageRelId = "";
        String lineageRelRoute = "";
        if (!refId.isEmpty() && ("deploy_approve".equals(kind) || "milestone_waive".equals(kind) || "release_failure_triage".equals(kind))) {
            int colonIdx = refId.indexOf(':');
            lineageRelId = colonIdx > 0 ? refId.substring(0, colonIdx) : refId;
            lineageRelRoute = (colonIdx > 0 && colonIdx + 1 < refId.length())
                    ? ("/releases/" + URL.encodePathSegment(lineageRelId) + "?milestone=" + URL.encodeQueryString(refId.substring(colonIdx + 1)))
                    : ("/releases/" + URL.encodePathSegment(lineageRelId));
        } else {
            String rowRel = str(row, "release_id").trim();
            if (rowRel.isEmpty()) rowRel = str(row, "target_release_id").trim();
            if (!rowRel.isEmpty()) {
                lineageRelId = rowRel;
                lineageRelRoute = "/releases/" + URL.encodePathSegment(rowRel);
            }
        }
        if (!caseId.isEmpty() || !lineageSeat.isEmpty() || !lineageRelId.isEmpty()) {
            HTMLElement lineage = dev.sayaya.nerv.components.LineageBar.create(c, Labels.t("inbox.lineageAria", "결정 대상 관계 경로"));
            if (!caseId.isEmpty()) {
                dev.sayaya.nerv.components.LineageBar.addNode(lineage, Icons.FOLDER_OPEN, caseId, "active", false,
                        () -> Inbox.currentGateway.go("/cases/" + URL.encodePathSegment(caseId)));
            }
            if (!lineageSeat.isEmpty()) {
                final String seatDest = "/companions/" + URL.encodePathSegment(lineageSeat);
                dev.sayaya.nerv.components.LineageBar.addNode(lineage, Icons.USERS, seatDisplayName(payload, lineageSeat), "neutral", false,
                        () -> Inbox.currentGateway.go(seatDest));
                JSONObject seatDossiersMap = obj(payload, "seat_dossiers");
                JSONObject dos = seatDossiersMap == null ? null : obj(seatDossiersMap, lineageSeat);
                if (dos != null) {
                    int principlesCnt = values(dos, "principles").size();
                    int correctionsCnt = values(dos, "corrections").size();
                    String maturityLevel = str(obj(dos, "maturity"), "level").trim();
                    String dosLabel = formatDossierChipLabel(principlesCnt, correctionsCnt, maturityLevel);
                    if (!dosLabel.isEmpty()) {
                        HTMLElement dosNode = dev.sayaya.nerv.components.LineageBar.addNode(lineage, Icons.LIGHTBULB,
                                dosLabel, "warn", false, () -> Inbox.currentGateway.go(seatDest));
                        if (dosNode != null) {
                            dosNode.classList.add("inbox-dossier-chip");
                            dosNode.setAttribute("data-dossier-seat", lineageSeat);
                            dosNode.setAttribute("title", Labels.t("inbox.dossierChipTooltip", "컴패니언 장기 기억(RoleDossier) 보기"));
                        }
                    }
                }
            }
            if (!lineageRelId.isEmpty()) {
                final String relDest = lineageRelRoute;
                dev.sayaya.nerv.components.LineageBar.addNode(lineage, Icons.ROCKET_SOLID, lineageRelId, "done", false,
                        () -> Inbox.currentGateway.go(relDest));
            }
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
                Runnable openCase = () -> Inbox.currentGateway.go("/cases/" + URL.encodePathSegment(caseId));
                hdrCode.addEventListener("click", evt -> openCase.run());
                EntityLinks.bindKeyboardLink(hdrCode, openCase);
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
                DecisionKind kindEnum = DecisionKind.fromWire(kind);
                if ((kindEnum == DecisionKind.MILESTONE_WAIVE || kindEnum == DecisionKind.RELEASE_FAILURE_TRIAGE) && colon > 0 && colon + 1 < refId.length()) {
                    targetRoute = "/releases/" + URL.encodePathSegment(refId.substring(0, colon))
                            + "?milestone=" + URL.encodeQueryString(refId.substring(colon + 1));
                } else {
                    targetRoute = "/releases/" + URL.encodePathSegment(refId);
                }
                final String relRoute = targetRoute;
                Runnable openRel = () -> Inbox.currentGateway.go(relRoute);
                hdrCode.addEventListener("click", evt -> openRel.run());
                EntityLinks.bindKeyboardLink(hdrCode, openRel);
            }
        }
        if (caseLinksMap != null && !caseId.isEmpty()) {
            externalLinks(c, values(caseLinksMap, caseId));
        }

        HTMLElement detailTarget = c;
        HTMLDetailsElement drawerDetails = null;
        if (compactDrawer) {
            HTMLElement chipRow = add(c, "div", "");
            chipRow.className = "inbox-drawer-meta-chips";
            HTMLElement riskChip = add(chipRow, "span", riskTierLabel(riskTier));
            riskChip.className = highRisk ? "badge warn" : "badge neutral";
            if (!str(row, "ref_id").isEmpty()) {
                HTMLElement refChip = add(chipRow, "span", "");
                refChip.className = "badge neutral";
                EntityLinks.appendTextWithLinks(refChip, str(row, "ref_id"));
            }
            drawerDetails = (HTMLDetailsElement) DomGlobal.document.createElement("details");
            drawerDetails.className = "inbox-drawer-details";
            HTMLElement sum = add(drawerDetails, "summary", Labels.t("inbox.drawer.moreDetails", "상세 근거 및 메타 정보"));
            sum.className = "inbox-drawer-details-summary";
            detailTarget = drawerDetails;
        }

        HTMLElement summaryStrip = add(detailTarget, "div", "");
        summaryStrip.className = "inbox-summary-grid";
        summaryCell(summaryStrip, Labels.t("inbox.s001", "결정 유형"), decisionKindLabel(kind), Icons.COMPASS_DRAFTING);
        summaryCell(summaryStrip, Labels.t("inbox.s002", "위험 등급"), riskTierLabel(riskTier), highRisk ? Icons.TRIANGLE_EXCLAMATION_SOLID : Icons.SHIELD_CHECK);
        summaryCell(summaryStrip, Labels.t("inbox.s003", "보류 시 영향"), str(row, "blocking_impact"), Icons.CLOCK);
        if (!str(row, "ref_id").isEmpty()) {
            summaryCell(summaryStrip, Labels.t("inbox.s004", "검토 대상"), str(row, "ref_id"), Icons.CODE_BRANCH);
        }
        String assignedSeat = "";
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
            add(val, "strong", seatDisplayName(payload, assignedSeat));
            appendAgentStatusBadge(val, payload, assignedSeat, assignedSess);
        }

        JSONObject decisionContextsMap = obj(payload, "decision_contexts");
        if (decisionContextsMap != null) {
            if (compactDrawer) {
                InboxDecisionContextRenderer.renderDecisionContextBrief(detailTarget, obj(decisionContextsMap, id), kind);
            } else {
                InboxDecisionContextRenderer.renderDecisionContextBrief(c, obj(decisionContextsMap, id), kind);
            }
        }

        JSONObject review = obj(row, "declassify");
        DecisionKind kindEnum = DecisionKind.fromWire(kind);
        boolean declass = kindEnum == DecisionKind.DECLASSIFY;
        boolean reviewable = review != null && !str(review, "source_sha256").isEmpty() && !str(review, "public_payload_sha256").isEmpty();
        if (reviewable) {
            HTMLElement declassMeta = add(detailTarget, "div", "");
            declassMeta.className = "inbox-summary-grid";
            summaryCell(declassMeta, Labels.t("inbox.s005", "사내 원본"), str(review, "source_uri"), Icons.LOCK);
            summaryCell(declassMeta, Labels.t("inbox.s006", "외부 게시 경로"), str(review, "target_public_uri"), Icons.GLOBE);
            summaryCell(declassMeta, Labels.t("inbox.s007", "무결성 대조"), Labels.t("inbox.s008", "원본 및 공개본 위변조 방지 고정됨"), Icons.SHIELD_CHECK_SOLID);
            add(detailTarget, "pre", str(review, "public_payload"));
        } else if (declass) {
            add(detailTarget, "p", Labels.t("inbox.s009", "검토할 공개본이 없습니다. 원본을 확인하고 반출을 다시 요청하세요."));
        } else if (!str(row, "target_sha256").isEmpty()) {
            fieldWithIcon(detailTarget, Labels.t("inbox.s007", "무결성 대조"), Labels.t("inbox.s010", "승인 대상 스냅샷 고정됨"), Icons.SHIELD_CHECK_SOLID);
        }

        if (ciReportsMap != null) {
            renderCIReport(detailTarget, obj(ciReportsMap, id));
        }
        if (gitopsReportsMap != null) {
            renderGitOpsReport(detailTarget, obj(gitopsReportsMap, id));
        }
        if (canaryReportsMap != null) {
            renderCanaryReport(detailTarget, obj(canaryReportsMap, id));
        }
        if (docRefsMap != null) {
            renderDocReferences(detailTarget, values(docRefsMap, id));
        }

        // High-risk unresolved approvals require a server-issued one-time `evidence_token` minted by
        // `POST /api/decisions/evidence`. Keep `<details class="evidence-gate">` open by default so
        // operators see the evidence immediately, keep approval buttons enabled, and auto-mint on click.
        boolean freshTok = host.hasFreshToken(cardKey);
        if (!freshTok) {
            host.evidenceTokens.remove(cardKey);
            host.evidenceTokenMintedAtMs.remove(cardKey);
        }
        boolean[] tokenReady = new boolean[]{!highRisk || alreadyResolved || freshTok};
        boolean[] requesting = new boolean[]{false};
        List<HTMLElement> gatedApprovalButtons = new ArrayList<>();
        HTMLDetailsElement[] evGateHolder = new HTMLDetailsElement[]{null};
        Element[] gateIconHolder = new Element[]{null};
        HTMLElement[] gateTextHolder = new HTMLElement[]{null};

        List<JSONValue> evItems = values(row, "tried_and_evidence");
        SubscriptionBag evidenceBag = SubscriptionBag.forCurrentPage();
        Subject<Runnable> evidenceReq$ = Subject.subject();
        evidenceBag.add(evidenceReq$
                .switchMap(onReady -> RxHost.inspectEvidence(caseId, id)
                        .map(tok -> new Object[]{tok, onReady}))
                .subscribe(pair -> {
                    String tok = (String) pair[0];
                    Runnable onReady = (Runnable) pair[1];
                    requesting[0] = false;
                    for (HTMLElement b : gatedApprovalButtons) b.removeAttribute("disabled");
                    if (tok == null || tok.isEmpty()) {
                        tokenReady[0] = false;
                        host.failedEvidenceGates.add(cardKey);
                        if (gateIconHolder[0] != null) Icons.update(gateIconHolder[0], Icons.TRIANGLE_EXCLAMATION_SOLID);
                        if (gateTextHolder[0] != null) {
                            gateTextHolder[0].textContent = Labels.t("inbox.s015", "승인 토큰 발급 실패 — 다시 눌러 재시도 (") + evItems.size() + Labels.t("inbox.s012", "건)");
                        }
                        return;
                    }
                    host.failedEvidenceGates.remove(cardKey);
                    host.evidenceTokens.put(cardKey, tok);
                    host.evidenceTokenMintedAtMs.put(cardKey, JsDate.now());
                    tokenReady[0] = true;
                    if (gateIconHolder[0] != null) Icons.update(gateIconHolder[0], Icons.SHIELD_CHECK_SOLID);
                    if (gateTextHolder[0] != null) {
                        gateTextHolder[0].textContent = Labels.t("inbox.s011", "검증 근거 열람 완료 - 일회용 승인 토큰 발급됨 (") + evItems.size() + Labels.t("inbox.s012", "건)");
                    }
                    if (onReady != null) onReady.run();
                }));

        Consumer<Runnable> requestTokenAndThen = onReady -> {
            if (requesting[0]) return;
            requesting[0] = true;
            tokenReady[0] = false;
            host.failedEvidenceGates.remove(cardKey);
            for (HTMLElement b : gatedApprovalButtons) b.setAttribute("disabled", "");
            if (gateIconHolder[0] != null) Icons.update(gateIconHolder[0], Icons.ARROWS_ROTATE);
            if (gateTextHolder[0] != null) {
                gateTextHolder[0].textContent = Labels.t("inbox.s014", "검증 근거 확인 중 - 일회용 승인 토큰 발급 요청…");
            }
            evidenceReq$.next(onReady);
        };

        if (highRisk && !alreadyResolved && !evItems.isEmpty()) {
            HTMLDetailsElement evGate = (HTMLDetailsElement) DomGlobal.document.createElement("details");
            evGateHolder[0] = evGate;
            evGate.className = "doc-reader evidence-gate";
            boolean defaultOpen = !host.collapsedEvidenceGates.contains(cardKey);
            boolean hadFailedMint = host.failedEvidenceGates.contains(cardKey) && !tokenReady[0];
            if (defaultOpen) evGate.open = true;
            if (compactDrawer) evGate.open = false;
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
                host.evidenceTokens.remove(cardKey);
                host.evidenceTokenMintedAtMs.remove(cardKey);
                host.failedEvidenceGates.remove(cardKey);
                requestTokenAndThen.accept(null);
            });

            boolean[] ignoreInitialToggle = new boolean[]{defaultOpen};
            evGate.addEventListener("toggle", evt -> {
                if (ignoreInitialToggle[0]) {
                    ignoreInitialToggle[0] = false;
                    if (evGate.open) return;
                }
                if (evGate.open) {
                    host.collapsedEvidenceGates.remove(cardKey);
                } else {
                    host.collapsedEvidenceGates.add(cardKey);
                }
            });
            c.appendChild(evGate);
        } else {
            for (JSONValue item : evItems) {
                String line = humanizeEvidenceLine(item.isString().stringValue());
                if (kindEnum == DecisionKind.AGENT_CLARIFY) renderMarkdown(detailTarget, item.isString().stringValue());
                else if (!line.isEmpty()) {
                    HTMLElement bq = add(detailTarget, "blockquote", "");
                    bq.className = "md-quote";
                    renderMarkdown(bq, line);
                }
            }
        }

        boolean hasApproveDefectOption = false;
        if (obj(row, "defect") != null) {
            for (JSONValue item : values(row, "options")) {
                JSONObject o = item == null ? null : item.isObject();
                if (o != null && "approve_defect".equals(str(o, "option_id"))) {
                    hasApproveDefectOption = true;
                    break;
                }
            }
        }
        final boolean isDefectProposal = hasApproveDefectOption;
        final boolean isEditableCaseProposal = (kindEnum.isCaseProposal() || isDefectProposal) && !alreadyResolved;
        final InboxProposalEditor.ProposalBaseline proposalBaseline = isEditableCaseProposal
                ? proposalEditor.render(c, payload, row, id, caseId, cardKey)
                : new InboxProposalEditor.ProposalBaseline();

        HTMLElement optionsStack = add(c, "div", "");
        optionsStack.className = "inbox-options-list";
        List<JSONObject> clarifySecondary = new ArrayList<>();
        int answerIdx = 0;
        for (JSONValue item : values(row, "options")) {
            JSONObject option = item.isObject();
            String key = str(option, "option_id"), label = str(option, "label");
            if (declass && !reviewable && isApprovalChoice(row, key)) continue;
            if (kindEnum == DecisionKind.AGENT_CLARIFY && ("resume_autonomous".equals(key) || "complete_without_changes".equals(key))) {
                clarifySecondary.add(option);
                continue;
            }
            if ("answer_text".equals(key) && kindEnum == DecisionKind.AGENT_CLARIFY) {
                HTMLElement form = add(optionsStack, "div", "");
                form.className = "inbox-answer-form";
                HTMLElement input = add(form, "md-outlined-text-field", "");
                input.className = "inquiry-input agent-prompt-textarea";
                input.setAttribute("type","textarea");
                input.setAttribute("rows","3");
                input.setAttribute("label",Labels.t("inbox.instructionLabel", "에이전트에게 전달할 지시사항"));
                setFieldValue(input,host.draftInstructions.getOrDefault(cardKey,""));
                HTMLElement send = add(form,"md-filled-button",Labels.t("inbox.sendInstruction", "지시사항 보내기"));
                send.className = "inbox-answer-send";
                if (fieldValue(input).trim().isEmpty()) send.setAttribute("disabled","");
                input.addEventListener("input", evt -> {
                    String draft=fieldValue(input);
                    host.draftInstructions.put(cardKey,draft);
                    if (draft.trim().isEmpty()) send.setAttribute("disabled","");
                    else send.removeAttribute("disabled");
                });
                send.addEventListener("click",evt -> {
                    String answer=fieldValue(input).trim();
                    if (!answer.isEmpty()) Inbox.currentGateway.resolveQuick(caseId,id,key,host.currentSnapshotToken(),answer);
                });
                continue;
            }
            boolean isApproval = isApprovalChoice(row, key);
            boolean isClarifyAnswer = kindEnum == DecisionKind.AGENT_CLARIFY && key.startsWith("answer_");
            boolean primary = key.equals(str(row, "recommendation"));
            HTMLElement choice = add(optionsStack, "section", "");
            choice.className = isClarifyAnswer ? "inbox-option-row is-clarify-choice" : "inbox-option-row";
            choice.setAttribute("data-option-key", key);
            choice.setAttribute("data-option-variant", isClarifyAnswer ? "clarify" : (isApproval ? "approve" : "action"));
            choice.setAttribute("data-recommended", primary ? "true" : "false");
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
                add(detailCol, "div", Labels.t("inbox.answerOnly", "답변만 전달하며 담당자는 변경되지 않습니다.")).className = "inbox-option-outcome";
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
            String btnLabel = isClarifyAnswer ? Labels.t("inbox.selectChoice", "답변 전달") : label;
            HTMLElement btn = add(actionCol, primary ? "md-filled-button" : "md-filled-tonal-button", btnLabel);
            if (isClarifyAnswer) {
                btn.setAttribute("aria-label", btnLabel + " · " + label);
            }
            if (primary) {
                Icons.slot(btn, "icon", Icons.CHECK);
            } else if ("assign_repair".equals(key)) {
                Icons.slot(btn, "icon", Icons.CODE_BRANCH);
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
            boolean quickConfirm = (kindEnum.isCaseProposal() && ("admit_case".equals(key) || key.startsWith("merge_case:")))
                    || (isDefectProposal && "approve_defect".equals(key))
                    || (kindEnum == DecisionKind.AGENT_CLARIFY && ("resume_autonomous".equals(key) || "complete_without_changes".equals(key)));
            if (isEditableCaseProposal && ("admit_case".equals(key) || "approve_defect".equals(key))) {
                HTMLElement editBeforeAcceptBtn = add(actionCol, "md-outlined-button", Labels.t("inbox.caseProp.editAndAccept", "편집 후 수락"));
                editBeforeAcceptBtn.className = "inbox-edit-before-accept-btn";
                Icons.slot(editBeforeAcceptBtn, "icon", Icons.FILE_LINES);
                editBeforeAcceptBtn.addEventListener("click", evt -> {
                    if (proposalBaseline.editDetails != null) {
                        proposalBaseline.editDetails.open = true;
                        host.expandedProposalEdits.add(cardKey);
                        if (proposalBaseline.firstInput != null) proposalBaseline.firstInput.focus();
                    }
                });
            }
            btn.addEventListener("click", evt -> {
                String snapshot = host.currentSnapshotToken();
                if (highRisk && isApproval && !alreadyResolved) {
                    String confirmLabel = buildHighRiskConfirmLabel(label, str(row, "ref_id"), evItems);
                    Runnable openConfirm = () -> Inbox.currentGateway.resolve(caseId, id, key, confirmLabel, host.currentSnapshotToken(), host.evidenceTokens.getOrDefault(cardKey, ""));
                    if (!host.hasFreshToken(cardKey)) {
                        if (evGateHolder[0] != null) evGateHolder[0].open = true;
                        host.collapsedEvidenceGates.remove(cardKey);
                        requestTokenAndThen.accept(openConfirm);
                        return;
                    }
                    openConfirm.run();
                    return;
                }
                if (quickConfirm) {
                    if (isEditableCaseProposal && ("admit_case".equals(key) || "approve_defect".equals(key))) {
                        if (proposalEditor.hasEdits(cardKey, proposalBaseline) && proposalBaseline.triggerApproveEdited != null) {
                            proposalBaseline.triggerApproveEdited.run();
                            return;
                        }
                        if (isDefectProposal && proposalBaseline.triggerApproveOriginal != null) {
                            proposalBaseline.triggerApproveOriginal.run();
                            return;
                        }
                        JSONObject ov = proposalEditor.buildAdmitOverrides(cardKey, proposalBaseline);
                        if (!ov.keySet().isEmpty()) {
                            Inbox.currentGateway.resolveCaseProposal(caseId, id, key, snapshot, ov.toString());
                            return;
                        }
                    }
                    Inbox.currentGateway.resolveQuick(caseId, id, key, snapshot, "");
                    return;
                }
                Inbox.currentGateway.resolve(caseId, id, key, label, snapshot, host.evidenceTokens.getOrDefault(cardKey, ""));
            });
        }
        if (drawerDetails != null) {
            c.appendChild(drawerDetails);
        }
        List<JSONValue> sysActions = values(row, "system_actions");
        if (!clarifySecondary.isEmpty() || !sysActions.isEmpty()) {
            divider(c);
            HTMLElement controls = add(c, "footer", "");
            for (JSONObject opt : clarifySecondary) {
                String key = str(opt, "option_id");
                String label = str(opt, "label");
                actionWithIcon(controls, label, () -> Inbox.currentGateway.resolveQuick(caseId, id, key, host.currentSnapshotToken(), ""), false,
                        "complete_without_changes".equals(key) ? Icons.CHECK : Icons.ARROW_RIGHT, false);
            }
            for (JSONValue item : sysActions) {
                String key = item.isString().stringValue();
                String label = key.equals("defer")
                        ? Labels.t("inbox.s019", "결정 보류")
                        : (key.equals("abort_case")
                        ? (kindEnum.isCaseProposal() ? Labels.t("inbox.s061", "제안 기각") : Labels.t("inbox.s020", "케이스 중단"))
                        : key);
                if ("defer".equals(key)) {
                    actionWithIcon(controls, label, () -> Inbox.currentGateway.resolve(caseId, id, key, label, host.currentSnapshotToken(), ""), false, Icons.CLOCK, false);
                } else {
                    actionWithIcon(controls, label, () -> Inbox.currentGateway.resolve(caseId, id, key, label, host.currentSnapshotToken(), ""), false, "abort_case".equals(key) ? Icons.BAN : null, false);
                }
            }
        }
    }


    static boolean isSwitchSelected(HTMLElement sw) {
        Object v = Js.asPropertyMap(sw).get("selected");
        if (v instanceof Boolean) return (Boolean) v;
        return sw.hasAttribute("selected");
    }

    static void setSwitchSelected(HTMLElement sw, boolean on) {
        Js.asPropertyMap(sw).set("selected", on);
        if (on) sw.setAttribute("selected", "");
        else sw.removeAttribute("selected");
    }

}
