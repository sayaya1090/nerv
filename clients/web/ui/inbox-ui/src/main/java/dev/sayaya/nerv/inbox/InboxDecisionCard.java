package dev.sayaya.nerv.inbox;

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

final class InboxDecisionCard {
    final Inbox host;
    InboxDecisionCard(Inbox host) { this.host = host; }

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
        renderDecision(payload, row, id, caseId, cardKey, InboxSurface.PAGE, root());
    }

    void renderDecision(JSONObject payload, JSONObject row, String id, String caseId, String cardKey, InboxSurface surface, HTMLElement mountParent) {
        InboxSurface effSurface = surface == null ? InboxSurface.PAGE : surface;
        HTMLElement effParent = mountParent == null ? root() : mountParent;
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
        HTMLElement c = cardIn(effParent, headerCode, cardTitle, decisionKindLabel(kind), "");
        c.setAttribute("data-decision-id", id);
        c.className = effSurface.cardClassName();
        decorateCardBadge(c, decisionKindIcon(kind));
        if (!caseGoal.isEmpty() && !decisionHeadline.isEmpty() && !caseGoal.equals(decisionHeadline)) {
            HTMLElement subH = add(c, "div", "");
            subH.className = "inbox-decision-sub";
            renderMarkdown(subH, decisionHeadline);
        }
        String lineageSeat = !caseId.isEmpty() && assigneesMap != null ? str(assigneesMap, caseId).trim() : "";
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
                        () -> Host.go("/cases/" + URL.encodePathSegment(caseId)));
            }
            if (!lineageSeat.isEmpty()) {
                final String seatDest = "/companions/" + URL.encodePathSegment(lineageSeat);
                dev.sayaya.nerv.components.LineageBar.addNode(lineage, Icons.USERS, lineageSeat, "neutral", false,
                        () -> Host.go(seatDest));
                JSONObject seatDossiersMap = obj(payload, "seat_dossiers");
                JSONObject dos = seatDossiersMap == null ? null : obj(seatDossiersMap, lineageSeat);
                if (dos != null) {
                    int principlesCnt = values(dos, "principles").size();
                    int correctionsCnt = values(dos, "corrections").size();
                    String maturityLevel = str(obj(dos, "maturity"), "level").trim();
                    String dosLabel = formatDossierChipLabel(principlesCnt, correctionsCnt, maturityLevel);
                    if (!dosLabel.isEmpty()) {
                        HTMLElement dosNode = dev.sayaya.nerv.components.LineageBar.addNode(lineage, Icons.LIGHTBULB,
                                dosLabel, "warn", false, () -> Host.go(seatDest));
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
                        () -> Host.go(relDest));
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
                if ("agent_clarify".equals(kind)) renderMarkdown(c, item.isString().stringValue());
                else if (!line.isEmpty()) {
                    HTMLElement bq = add(c, "blockquote", "");
                    bq.className = "md-quote";
                    renderMarkdown(bq, line);
                }
            }
        }

        String snapshot = str(payload, "snapshot_token");

        // Inline editable proposal form for `case_propose` cards (CASE-NERV-360, CASE-NERV-504).
        final String[] propOrigGoal = new String[]{""};
        final String[] propOrigDetails = new String[]{""};
        final String[] propOrigSeat = new String[]{""};
        final int[] propOrigMinutes = new int[]{0};
        final String[] propOrigRelease = new String[]{""};
        final boolean[] propOrigAutoMerge = new boolean[]{false};
        final String[] propDefaultRelease = new String[]{""};
        final boolean[] propDefaultAutoMerge = new boolean[]{false};
        final String[] propOrigProject = new String[]{""};
        final boolean isEditableCaseProposal = "case_propose".equals(kind) && !alreadyResolved;
        if (isEditableCaseProposal) {
            JSONObject draftsMap = obj(payload, "proposal_drafts");
            JSONObject draftObj = draftsMap != null ? obj(draftsMap, id) : null;
            JSONObject propGoalsMap = obj(payload, "case_goals");
            JSONObject propSpec = obj(row, "case_proposal");
            String srcRoutineId = propSpec != null ? str(propSpec, "source_routine_id").trim() : "";
            String srcRoutineTitle = propSpec != null ? str(propSpec, "source_routine_title").trim() : "";
            if (!srcRoutineId.isEmpty()) {
                HTMLElement rtBar = add(c, "div", "");
                rtBar.className = "case-assign-chips";
                HTMLElement rtChip = add(rtBar, "small", "");
                rtChip.className = "case-seat-pill clickable-pill routine-source-badge";
                rtChip.setAttribute("data-tone", "warn");
                rtChip.setAttribute("data-source-routine-id", srcRoutineId);
                rtChip.setAttribute("role", "link");
                rtChip.setAttribute("tabindex", "0");
                Icons.inline(rtChip, Icons.ARROWS_ROTATE);
                String rtLabel = srcRoutineTitle.isEmpty() ? srcRoutineId : (srcRoutineTitle + " (" + srcRoutineId + ")");
                add(rtChip, "span", Labels.t("inbox.caseProp.sourceRoutineBadge", "자율 루틴 출처: {0}", rtLabel)).className = "pill-text";
                rtChip.addEventListener("click", evt -> Host.go("/agents"));
            }
            propOrigGoal[0] = draftObj != null && !str(draftObj, "goal").isEmpty()
                    ? str(draftObj, "goal")
                    : (propGoalsMap != null ? str(propGoalsMap, caseId) : "");
            propOrigDetails[0] = draftObj != null ? str(draftObj, "details") : "";
            propOrigSeat[0] = draftObj != null && !str(draftObj, "assigned_seat").isEmpty()
                    ? str(draftObj, "assigned_seat")
                    : (propSpec != null ? str(propSpec, "suggested_seat") : "");
            propOrigMinutes[0] = draftObj != null ? jsonInt(draftObj, "max_minutes") : 0;
            propOrigRelease[0] = draftObj != null ? str(draftObj, "target_release_id") : "";
            propOrigAutoMerge[0] = draftObj != null && bool(draftObj, "auto_merge_on_verify");
            propOrigProject[0] = draftObj != null ? str(draftObj, "project_id") : "";

            String firstActiveRelId = "";
            for (JSONValue rv : values(payload, "active_releases")) {
                JSONObject relObj = rv == null ? null : rv.isObject();
                if (relObj == null) continue;
                String rid = str(relObj, "release_id").trim();
                if (!rid.isEmpty()) {
                    firstActiveRelId = rid;
                    break;
                }
            }
            propDefaultRelease[0] = !propOrigRelease[0].trim().isEmpty()
                    ? propOrigRelease[0].trim()
                    : firstActiveRelId;
            propDefaultAutoMerge[0] = !propDefaultRelease[0].isEmpty()
                    && (propOrigRelease[0].trim().isEmpty() || propOrigAutoMerge[0]);

            String curGoal = host.draftProposalGoals.getOrDefault(cardKey, propOrigGoal[0]);
            String curDetails = host.draftProposalDetails.getOrDefault(cardKey, propOrigDetails[0]);
            String curSeat = host.draftProposalSeats.getOrDefault(cardKey, propOrigSeat[0]);
            String curMinutes = host.draftProposalMinutes.getOrDefault(cardKey, propOrigMinutes[0] > 0 ? String.valueOf(propOrigMinutes[0]) : "");
            String curRelease = host.draftProposalReleases.containsKey(cardKey)
                    ? host.draftProposalReleases.get(cardKey)
                    : propDefaultRelease[0];
            boolean curAutoMerge = host.draftProposalAutoMerge.containsKey(cardKey)
                    ? host.draftProposalAutoMerge.get(cardKey)
                    : propDefaultAutoMerge[0];
            String curProject = host.draftProposalProjects.getOrDefault(cardKey, propOrigProject[0]);

            HTMLDetailsElement editDetails = (HTMLDetailsElement) DomGlobal.document.createElement("details");
            editDetails.className = "doc-reader case-proposal-edit-details";
            if (host.expandedProposalEdits.contains(cardKey)) editDetails.open = true;
            HTMLElement editSum = add(editDetails, "summary", "");
            Icons.inline(editSum, Icons.FILE_LINES);
            add(editSum, "span", Labels.t("inbox.caseProp.editSummary", "제안 내용 수정 후 승인"));
            HTMLElement summaryChips = add(editSum, "span", "");
            summaryChips.className = "case-proposal-summary";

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
            setFieldValue(seatSel, curSeat);
            rowGrid.appendChild(seatSel);

            HTMLElement budgetWrap = add(rowGrid, "div", "");
            budgetWrap.className = "case-budget-field";
            HTMLElement minIn = add(budgetWrap, "md-outlined-text-field", "");
            minIn.className = "case-propose-edit-minutes";
            minIn.setAttribute("type", "number");
            minIn.setAttribute("min", "1");
            minIn.setAttribute("label", Labels.t("inbox.caseProp.maxMinutes", "실행 시간 예산 (분)"));
            setFieldValue(minIn, curMinutes);

            HTMLElement presetBar = add(budgetWrap, "div", "");
            presetBar.className = "case-budget-presets case-propose-edit-minutes-presets";

            HTMLElement projSel = (HTMLElement) DomGlobal.document.createElement("md-outlined-select");
            projSel.className = "case-propose-edit-project";
            projSel.setAttribute("label", Labels.t("inbox.caseProp.project", "프로젝트"));
            Icons.slot(projSel, "leading-icon", Icons.FOLDER_OPEN);
            HTMLElement noProjOpt = (HTMLElement) DomGlobal.document.createElement("md-select-option");
            noProjOpt.setAttribute("value", "");
            if (curProject.isEmpty()) noProjOpt.setAttribute("selected", "");
            add(noProjOpt, "div", Labels.t("inbox.caseProp.projectNone", "프로젝트 미지정")).setAttribute("slot", "headline");
            projSel.appendChild(noProjOpt);
            List<JSONValue> wsProjects = values(payload, "workspace_projects");
            java.util.Map<String, String> projectNameById = new java.util.LinkedHashMap<>();
            for (JSONValue pv : wsProjects) {
                JSONObject pr = pv.isObject();
                if (pr == null) continue;
                String pid = str(pr, "project_id").trim();
                if (pid.isEmpty()) continue;
                String pname = str(pr, "name").trim();
                projectNameById.put(pid, pname.isEmpty() ? pid : pname);
                HTMLElement opt = (HTMLElement) DomGlobal.document.createElement("md-select-option");
                opt.setAttribute("value", pid);
                if (pid.equals(curProject)) opt.setAttribute("selected", "");
                add(opt, "div", pname.isEmpty() ? pid : pname).setAttribute("slot", "headline");
                projSel.appendChild(opt);
            }
            setFieldValue(projSel, curProject);
            if (wsProjects.isEmpty() && curProject.isEmpty()) {
                projSel.setAttribute("hidden", "");
            }
            form.appendChild(projSel);

            HTMLElement releaseGroup = add(form, "div", "");
            releaseGroup.className = "case-release-options-group";

            HTMLElement relSel = (HTMLElement) DomGlobal.document.createElement("md-outlined-select");
            relSel.className = "case-propose-edit-release";
            relSel.setAttribute("label", Labels.t("inbox.caseProp.targetRelease", "대상 릴리즈 자동 편입 (선택)"));
            Icons.slot(relSel, "leading-icon", Icons.ROCKET_SOLID);
            HTMLElement noRelOpt = (HTMLElement) DomGlobal.document.createElement("md-select-option");
            noRelOpt.setAttribute("value", "");
            if (curRelease.isEmpty()) noRelOpt.setAttribute("selected", "");
            add(noRelOpt, "div", Labels.t("inbox.caseProp.targetReleaseNone", "없음 (일반 케이스)")).setAttribute("slot", "headline");
            relSel.appendChild(noRelOpt);
            java.util.Map<String, String> releaseDisplayById = new java.util.LinkedHashMap<>();
            for (JSONValue rv : values(payload, "active_releases")) {
                JSONObject rel = rv.isObject();
                if (rel == null) continue;
                String rid = str(rel, "release_id").trim();
                if (rid.isEmpty()) continue;
                String ver = str(rel, "version").trim();
                String title = str(rel, "title").trim();
                releaseDisplayById.put(rid, ver.isEmpty() ? rid : ver);
                String label = ver.isEmpty() ? rid : (ver + " · " + (title.isEmpty() ? rid : title));
                HTMLElement opt = (HTMLElement) DomGlobal.document.createElement("md-select-option");
                opt.setAttribute("value", rid);
                if (rid.equals(curRelease)) opt.setAttribute("selected", "");
                add(opt, "div", label).setAttribute("slot", "headline");
                relSel.appendChild(opt);
            }
            setFieldValue(relSel, curRelease);
            releaseGroup.appendChild(relSel);

            HTMLElement autoMergeWrap = add(releaseGroup, "label", "");
            autoMergeWrap.className = curAutoMerge ? "case-auto-merge-toggle is-compact is-active" : "case-auto-merge-toggle is-compact";
            HTMLElement autoMergeLead = add(autoMergeWrap, "span", "");
            autoMergeLead.className = "case-auto-merge-lead";
            Icons.inline(autoMergeLead, Icons.CODE_BRANCH);
            HTMLElement autoMergeCopy = add(autoMergeLead, "span", "");
            autoMergeCopy.className = "case-auto-merge-copy";
            add(autoMergeCopy, "strong", Labels.t("inbox.caseProp.autoMergeLabel", "검증 완료 시 PR 자동 Merge"));
            HTMLElement autoMergeHint = add(autoMergeCopy, "small", Labels.t("inbox.caseProp.autoMergeRequiresReleaseHint", "대상 릴리즈를 선택하면 활성화됩니다 (미지정 시 main 직접 자동 머지 방지)."));
            HTMLElement autoMergeSwitch = add(autoMergeWrap, "md-switch", "");
            autoMergeSwitch.className = "case-propose-edit-auto-merge";
            autoMergeSwitch.setAttribute("icons", "");
            autoMergeSwitch.setAttribute("aria-label", Labels.t("inbox.caseProp.autoMergeLabel", "검증 완료 시 PR 자동 Merge"));
            SubscriptionBag propBag = SubscriptionBag.forCurrentPage();
            BehaviorSubject<String> goal$ = BehaviorSubject.behavior(curGoal);
            BehaviorSubject<String> details$ = BehaviorSubject.behavior(curDetails);
            BehaviorSubject<String> seat$ = BehaviorSubject.behavior(curSeat);
            BehaviorSubject<String> minutes$ = BehaviorSubject.behavior(curMinutes);
            BehaviorSubject<String> project$ = BehaviorSubject.behavior(curProject);
            BehaviorSubject<String> release$ = BehaviorSubject.behavior(curRelease);
            BehaviorSubject<Boolean> autoMerge$ = BehaviorSubject.behavior(!curRelease.isEmpty() && curAutoMerge);

            propBag.add(RxBindings.bindTextField(goalIn, goal$));
            propBag.add(RxBindings.bindTextField(detailsIn, details$));
            propBag.add(RxBindings.bindSelect(seatSel, seat$));
            propBag.add(RxBindings.bindTextField(minIn, minutes$));
            propBag.add(RxBindings.bindSelect(projSel, project$));
            propBag.add(RxBindings.bindReleaseAutoMergeGuard(
                    relSel, autoMergeSwitch, autoMergeWrap, autoMergeHint,
                    Labels.t("inbox.caseProp.autoMergeRequiresReleaseHint", "대상 릴리즈를 선택하면 활성화됩니다 (미지정 시 main 직접 자동 머지 방지)."),
                    release$, autoMerge$, () -> {
                        String r = release$.getValue() == null ? "" : release$.getValue().trim();
                        host.draftProposalAutoMerge.put(cardKey, !r.isEmpty() && Boolean.TRUE.equals(autoMerge$.getValue()));
                    }));

            HTMLElement editActions = add(form, "div", "");
            editActions.className = "case-proposal-edit-actions";
            HTMLElement resetBtn = add(editActions, "md-text-button", Labels.t("inbox.caseProp.reset", "원본으로 되돌리기"));
            resetBtn.className = "case-propose-edit-reset";

            Runnable syncEditedBadge = () -> {
                String g = (goal$.getValue() == null ? "" : goal$.getValue()).trim();
                String d = (details$.getValue() == null ? "" : details$.getValue()).trim();
                String s = (seat$.getValue() == null ? "" : seat$.getValue()).trim();
                String mStr = (minutes$.getValue() == null ? "" : minutes$.getValue()).trim();
                String origMStr = propOrigMinutes[0] > 0 ? String.valueOf(propOrigMinutes[0]) : "";
                String r = (release$.getValue() == null ? "" : release$.getValue()).trim();
                boolean am = !r.isEmpty() && Boolean.TRUE.equals(autoMerge$.getValue());
                String p = (project$.getValue() == null ? "" : project$.getValue()).trim();
                boolean dirty = !g.equals(propOrigGoal[0].trim())
                        || !d.equals(propOrigDetails[0].trim())
                        || !s.equals(propOrigSeat[0].trim())
                        || !mStr.equals(origMStr)
                        || !r.equals(propDefaultRelease[0])
                        || am != propDefaultAutoMerge[0]
                        || !p.equals(propOrigProject[0].trim());
                if (dirty) {
                    resetBtn.removeAttribute("hidden");
                } else {
                    resetBtn.setAttribute("hidden", "");
                }

                // Render actual applied configuration chips in <summary> (release & auto-merge first; omit goal).
                summaryChips.innerHTML = "";
                if (!r.isEmpty()) {
                    String relLabel = releaseDisplayById.getOrDefault(r, r);
                    HTMLElement relChip = add(summaryChips, "span", relLabel);
                    relChip.className = "badge active case-proposal-summary-chip is-release";
                    HTMLElement mergeChip = add(summaryChips, "span", am
                            ? Labels.t("inbox.caseProp.summaryAutoMergeOn", "자동 Merge")
                            : Labels.t("inbox.caseProp.summaryAutoMergeOff", "수동 Merge"));
                    mergeChip.className = am
                            ? "badge active case-proposal-summary-chip is-merge-on"
                            : "badge case-proposal-summary-chip is-muted";
                } else {
                    HTMLElement noRelChip = add(summaryChips, "span", Labels.t("inbox.caseProp.summaryReleaseNone", "릴리즈 미지정"));
                    noRelChip.className = "badge case-proposal-summary-chip is-muted";
                }
                if (!s.isEmpty()) {
                    HTMLElement seatChip = add(summaryChips, "span", s);
                    seatChip.className = "badge case-proposal-summary-chip";
                }
                if (!p.isEmpty()) {
                    HTMLElement projChip = add(summaryChips, "span", projectNameById.getOrDefault(p, p));
                    projChip.className = "badge case-proposal-summary-chip";
                }
                if (!mStr.isEmpty()) {
                    HTMLElement minChip = add(summaryChips, "span", mStr + Labels.t("inbox.caseProp.summaryMinutesUnit", "분"));
                    minChip.className = "badge case-proposal-summary-chip";
                }
            };

            String[][] minPresets = new String[][]{
                    {"45", Labels.t("inbox.caseProp.budgetPreset45m", "45분")},
                    {"120", Labels.t("inbox.caseProp.budgetPreset2h", "2시간 (120분)")},
                    {"240", Labels.t("inbox.caseProp.budgetPreset4h", "4시간 (240분)")},
                    {"480", Labels.t("inbox.caseProp.budgetPreset8h", "8시간 (480분)")}
            };
            for (String[] preset : minPresets) {
                final String presetVal = preset[0];
                HTMLElement pBtn = add(presetBar, "button", preset[1]);
                pBtn.setAttribute("type", "button");
                pBtn.setAttribute("data-minutes", presetVal);
                pBtn.className = "case-budget-preset-btn";
                pBtn.addEventListener("click", evt -> minutes$.next(presetVal));
            }

            propBag.add(goal$.skip(1).subscribe(v -> host.draftProposalGoals.put(cardKey, v == null ? "" : v)));
            propBag.add(details$.skip(1).subscribe(v -> host.draftProposalDetails.put(cardKey, v == null ? "" : v)));
            propBag.add(seat$.skip(1).subscribe(v -> host.draftProposalSeats.put(cardKey, v == null ? "" : v)));
            propBag.add(minutes$.skip(1).subscribe(v -> host.draftProposalMinutes.put(cardKey, v == null ? "" : v)));
            propBag.add(project$.skip(1).subscribe(v -> host.draftProposalProjects.put(cardKey, v == null ? "" : v)));

            propBag.add(release$.skip(1).subscribe(rawRel -> host.draftProposalReleases.put(cardKey, rawRel == null ? "" : rawRel.trim())));
            propBag.add(release$.combineLatestWith(autoMerge$, seat$, project$, minutes$, goal$, details$)
                    .subscribe(ignore -> syncEditedBadge.run()));

            resetBtn.addEventListener("click", evt -> {
                host.draftProposalGoals.remove(cardKey);
                host.draftProposalDetails.remove(cardKey);
                host.draftProposalSeats.remove(cardKey);
                host.draftProposalMinutes.remove(cardKey);
                host.draftProposalReleases.remove(cardKey);
                host.draftProposalAutoMerge.remove(cardKey);
                host.draftProposalProjects.remove(cardKey);
                goal$.next(propOrigGoal[0]);
                details$.next(propOrigDetails[0]);
                seat$.next(propOrigSeat[0]);
                minutes$.next(propOrigMinutes[0] > 0 ? String.valueOf(propOrigMinutes[0]) : "");
                project$.next(propOrigProject[0]);
                release$.next(propDefaultRelease[0]);
                autoMerge$.next(propDefaultAutoMerge[0]);
                host.draftProposalGoals.remove(cardKey);
                host.draftProposalDetails.remove(cardKey);
                host.draftProposalSeats.remove(cardKey);
                host.draftProposalMinutes.remove(cardKey);
                host.draftProposalReleases.remove(cardKey);
                host.draftProposalAutoMerge.remove(cardKey);
                host.draftProposalProjects.remove(cardKey);
            });
            editDetails.addEventListener("toggle", evt -> {
                if (editDetails.open) host.expandedProposalEdits.add(cardKey);
                else host.expandedProposalEdits.remove(cardKey);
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
                    Runnable openConfirm = () -> Host.resolve(caseId, id, key, confirmLabel, snapshot, host.evidenceTokens.getOrDefault(cardKey, ""));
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
                    if (isEditableCaseProposal && "admit_case".equals(key)) {
                        JSONObject ov = new JSONObject();
                        String g = host.draftProposalGoals.getOrDefault(cardKey, propOrigGoal[0]).trim();
                        String d = host.draftProposalDetails.getOrDefault(cardKey, propOrigDetails[0]).trim();
                        String s = host.draftProposalSeats.getOrDefault(cardKey, propOrigSeat[0]).trim();
                        String mStr = host.draftProposalMinutes.getOrDefault(cardKey, propOrigMinutes[0] > 0 ? String.valueOf(propOrigMinutes[0]) : "").trim();
                        String rel = (host.draftProposalReleases.containsKey(cardKey)
                                ? host.draftProposalReleases.get(cardKey)
                                : propDefaultRelease[0]).trim();
                        boolean autoMerge = host.draftProposalAutoMerge.containsKey(cardKey)
                                ? host.draftProposalAutoMerge.get(cardKey)
                                : propDefaultAutoMerge[0];
                        String proj = host.draftProposalProjects.getOrDefault(cardKey, propOrigProject[0]).trim();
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
                        if (!rel.isEmpty() && !rel.equals(propOrigRelease[0].trim())) {
                            ov.put("target_release_id", new com.google.gwt.json.client.JSONString(rel));
                        } else if (rel.isEmpty() && host.draftProposalReleases.containsKey(cardKey)) {
                            ov.put("target_release_id", new com.google.gwt.json.client.JSONString(""));
                        }
                        if (!rel.isEmpty() && autoMerge && autoMerge != propOrigAutoMerge[0]) {
                            ov.put("auto_merge_on_verify", com.google.gwt.json.client.JSONBoolean.getInstance(true));
                        } else if (!autoMerge && host.draftProposalAutoMerge.containsKey(cardKey)) {
                            ov.put("auto_merge_on_verify", com.google.gwt.json.client.JSONBoolean.getInstance(false));
                        }
                        if (!proj.isEmpty() && !proj.equals(propOrigProject[0].trim())) {
                            ov.put("project_id", new com.google.gwt.json.client.JSONString(proj));
                        }
                        if (!ov.keySet().isEmpty()) {
                            Host.resolveCaseProposal(caseId, id, key, snapshot, ov.toString());
                            return;
                        }
                    }
                    Host.resolveQuick(caseId, id, key, snapshot, "");
                    return;
                }
                Host.resolve(caseId, id, key, label, snapshot, host.evidenceTokens.getOrDefault(cardKey, ""));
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
        if (host.expandedDirectives.contains(cardKey) || "agent_clarify".equals(kind)) {
            box.open = true;
        }
        box.addEventListener("toggle", evt -> {
            if (box.open) host.expandedDirectives.add(cardKey);
            else host.expandedDirectives.remove(cardKey);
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
        String savedSeat = host.draftDirectiveSeats.get(cardKey);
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
                picked -> host.draftDirectiveSessions.put(cardKey, picked)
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
            String activeSess = host.draftDirectiveSessions.get(cardKey);
            if (activeSess == null || activeSess.trim().isEmpty()) {
                activeSess = !caseAssignedSess.isEmpty() ? caseAssignedSess : prefSess;
                host.draftDirectiveSessions.put(cardKey, activeSess);
            }
            sessionBox.updateItems(curSeat, items, prefSess, activeSess);
        };
        rebuildDirectiveSessions.run();

        seatSelect.addEventListener("change", evt -> {
            String pickedSeat = fieldValue(seatSelect).trim();
            host.draftDirectiveSeats.put(cardKey, pickedSeat);
            host.draftDirectiveSessions.remove(cardKey);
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
        setFieldValue(directiveInput, host.draftDirectives.getOrDefault(cardKey, ""));

        HTMLElement sendBtn = add(form, "md-filled-tonal-button", Labels.t("inbox.directiveSend", "지침 전달 및 실행"));
        sendBtn.className = "directive-send";
        Icons.slot(sendBtn, "icon", Icons.PAPER_PLANE);
        if (fieldValue(directiveInput).trim().isEmpty()) sendBtn.setAttribute("disabled", "");
        directiveInput.addEventListener("input", evt -> {
            String draft = fieldValue(directiveInput);
            host.draftDirectives.put(cardKey, draft);
            if (draft.trim().isEmpty()) sendBtn.setAttribute("disabled", "");
            else sendBtn.removeAttribute("disabled");
        });
        sendBtn.addEventListener("click", evt -> {
            String dirText = fieldValue(directiveInput).trim();
            if (dirText.isEmpty()) return;
            String pickedSeat = fieldValue(seatSelect).trim();
            if (pickedSeat.isEmpty()) pickedSeat = initialSeat;
            String pickedSess = sessionBox.currentSession();
            host.draftDirectives.remove(cardKey);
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
                if (host.expandedInquiries.contains(cardKey)) collapse.open = true;
                HTMLElement colSum = add(collapse, "summary", "");
                Icons.inline(colSum, Icons.COMMENT_QUESTION);
                colSum.appendChild(DomGlobal.document.createTextNode(Labels.t("inbox.s024", "참고용 질의응답 펼치기 (") + history.size() + Labels.t("inbox.s025", "건 - 미검증 응답은 승인 근거에서 제외)")));
                collapse.addEventListener("toggle", evt -> {
                    if (collapse.open) host.expandedInquiries.add(cardKey);
                    else host.expandedInquiries.remove(cardKey);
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
        String savedSeat = host.draftSeats.get(cardKey);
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
        String savedDraft = host.draftQuestions.get(cardKey);
        if (savedDraft != null) {
            setFieldValue(input, savedDraft);
        }
        input.addEventListener("input", evt -> host.draftQuestions.put(cardKey, fieldValue(input)));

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
                host.draftQuestions.put(cardKey, preset);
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
                picked -> host.draftSessions.put(cardKey, picked)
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
            String activeSess = host.draftSessions.get(cardKey);
            if (activeSess == null || activeSess.trim().isEmpty()) {
                if (!latestHistorySess.isEmpty()) {
                    activeSess = latestHistorySess;
                } else if (!caseAssignedSess.isEmpty()) {
                    activeSess = caseAssignedSess;
                } else {
                    activeSess = prefSess;
                }
                host.draftSessions.put(cardKey, activeSess);
            }
            sessionBox.updateItems(curSeat, items, prefSess, activeSess);
        };
        rebuildSessionOptions.run();

        seatSelect.addEventListener("change", evt -> {
            String pickedSeat = fieldValue(seatSelect).trim();
            host.draftSeats.put(cardKey, pickedSeat);
            host.draftSessions.remove(cardKey);
            sessionBox.selectExisting("default");
            rebuildSessionOptions.run();
        });

        HTMLElement sendBtn = add(formRow, "md-filled-tonal-button", Labels.t("inbox.s042", "질문 보내기"));
        sendBtn.className = "inquiry-send";
        Icons.slot(sendBtn, "icon", Icons.PAPER_PLANE);

        final java.util.function.Consumer<String[]>[] dispatchInquiryRef = new java.util.function.Consumer[]{null};

        Runnable renderPendingSlot = () -> {
            while (pendingSlot.firstChild != null) pendingSlot.removeChild(pendingSlot.firstChild);
            String[] pendingInfo = host.pendingQuestions.get(cardKey);
            String[] failedInfo = pendingInfo == null ? host.failedQuestions.get(cardKey) : null;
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
            if (host.pendingQuestions.containsKey(cardKey)) return;
            final String resolvedSeat = args[0];
            final String resolvedSess = args[1];
            final String q = args[2];
            host.failedQuestions.remove(cardKey);
            sessionBox.selectExisting(resolvedSess);
            host.draftSessions.put(cardKey, resolvedSess);
            host.draftQuestions.remove(cardKey);
            host.pendingQuestions.put(cardKey, new String[]{resolvedSeat, resolvedSess, q});
            renderPendingSlot.run();
            Host.ask(caseId, decisionId, resolvedSeat, resolvedSess, q, resJson -> {
                host.pendingQuestions.remove(cardKey);
                JSONObject parsed = parse(resJson);
                String errMsg = str(parsed, "__nerv_error");
                boolean failed = resJson == null || resJson.trim().isEmpty() || !errMsg.isEmpty();
                if (failed) {
                    host.failedQuestions.put(cardKey, new String[]{resolvedSeat, resolvedSess, q, errMsg});
                    renderPendingSlot.run();
                } else {
                    host.failedQuestions.remove(cardKey);
                }
            });
        };
        renderPendingSlot.run();

        Runnable send = () -> {
            if (host.pendingQuestions.containsKey(cardKey)) return;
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
