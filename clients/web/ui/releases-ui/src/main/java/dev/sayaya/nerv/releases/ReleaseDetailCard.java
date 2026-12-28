package dev.sayaya.nerv.releases;

import com.google.gwt.http.client.URL;
import com.google.gwt.json.client.JSONObject;
import com.google.gwt.json.client.JSONValue;
import dev.sayaya.nerv.bridge.Host;
import dev.sayaya.nerv.bridge.ReleaseState;
import dev.sayaya.nerv.components.Icons;
import dev.sayaya.nerv.components.Labels;
import dev.sayaya.nerv.components.RxBindings;
import dev.sayaya.nerv.components.SubscriptionBag;
import elemental2.dom.DomGlobal;
import elemental2.dom.Element;
import elemental2.dom.HTMLDetailsElement;
import elemental2.dom.HTMLElement;

import java.util.ArrayList;
import java.util.List;
import java.util.Map;
import java.util.Set;

import static dev.sayaya.nerv.components.View.*;

final class ReleaseDetailCard {
    private final Releases host;
    private final ReleasePRAndCIPanel prAndCIPanel;

    ReleaseDetailCard(Releases host, ReleasePRAndCIPanel prAndCIPanel) {
        this.host = host;
        this.prAndCIPanel = prAndCIPanel;
    }

    private static void appendCopyChip(HTMLElement strip, String kindClass, String label, String displayVal, String copyVal, String tooltip) {
        HTMLElement btn = add(strip, "button", "");
        btn.setAttribute("type", "button");
        btn.className = "rel-metric-chip rel-copy-chip " + kindClass;
        btn.setAttribute("title", tooltip);
        btn.setAttribute("aria-label", tooltip);
        add(btn, "span", label).className = "rel-metric-k";
        HTMLElement valCode = add(btn, "code", displayVal);
        valCode.className = "rel-metric-v";
        btn.addEventListener("click", evt -> {
            copyToClipboard(copyVal);
            valCode.textContent = Labels.t("releases.copied", "복사됨");
            btn.classList.add("is-copied");
            DomGlobal.setTimeout(args -> {
                valCode.textContent = displayVal;
                btn.classList.remove("is-copied");
            }, 1500);
        });
    }

    private static native void copyToClipboard(String text) /*-{
        if (!text) return;
        var fallback = function() {
            try {
                var ta = $doc.createElement("textarea");
                ta.value = text;
                ta.style.position = "fixed";
                ta.style.opacity = "0";
                $doc.body.appendChild(ta);
                ta.focus();
                ta.select();
                $doc.execCommand("copy");
                $doc.body.removeChild(ta);
            } catch (e) {}
        };
        if ($wnd.navigator && $wnd.navigator.clipboard && $wnd.navigator.clipboard.writeText) {
            $wnd.navigator.clipboard.writeText(text)["catch"](fallback);
            return;
        }
        fallback();
    }-*/;

    private static String observation(String code) {
        switch (code) {
            case "match": return Labels.t("releases.retro.match", "후보 일치");
            case "mismatch": return Labels.t("releases.retro.mismatch", "후보 불일치");
            case "missing": return Labels.t("releases.retro.missing", "태그 없음");
            case "permission_denied": return Labels.t("releases.retro.permission_denied", "권한 부족");
            case "missing_or_hidden": return Labels.t("releases.retro.missing_or_hidden", "부재 또는 접근 제한");
            case "local_tag_verified": return Labels.t("releases.retro.local_tag_verified", "로컬 태그와 배포 커밋 일치");
            case "tag_mismatch": return Labels.t("releases.retro.tag_mismatch", "로컬 태그 불일치로 SHA 사용");
            case "tag_missing_or_unresolved": return Labels.t("releases.retro.tag_missing_or_unresolved", "로컬 태그 없음 또는 해석 불가");
            case "repository_unavailable": return Labels.t("releases.retro.repository_unavailable", "로컬 저장소 접근 불가");
            case "no_valid_deployment": return Labels.t("releases.retro.no_valid_deployment", "유효한 배포 이력 없음");
            case "sync_commit": return Labels.t("releases.retro.sync_commit", "동기화 배포 커밋 사용");
            case "head_prefix_match": return Labels.t("releases.retro.head_prefix_match", "후보 SHA 접두부 일치");
            case "head_mismatch": return Labels.t("releases.retro.head_mismatch", "노트의 비교 대상 불일치");
            default: return code.isEmpty() ? Labels.t("releases.retro.unknown", "미확인") : code;
        }
    }

    private static String valueOrUnknown(JSONObject data, String key) {
        String value = data == null ? "" : str(data, key);
        return value.isEmpty() ? Labels.t("releases.retro.unknown", "미확인") : value;
    }

    private static void retrospective(HTMLElement card, String releaseId) {
        HTMLElement section = add(card, "div", "");
        section.style.setProperty("overflow-wrap", "anywhere");
        HTMLElement button = add(section, "md-outlined-button", Labels.t("releases.retro.title", "태그와 다음 운영 Rollback 기준 조회"));
        HTMLElement body = add(section, "div", "");
        body.setAttribute("aria-live", "polite");
        button.addEventListener("click", event -> {
            button.setAttribute("disabled", "");
            body.textContent = Labels.t("releases.retro.loading", "조회 중…");
            Host.loadReleaseRetrospective(releaseId, raw -> {
                button.removeAttribute("disabled");
                JSONObject data = parse(raw);
                JSONObject remote = data == null ? null : obj(data, "remote");
                if (remote == null || !releaseId.equals(str(data, "release_id"))) {
                    body.textContent = Labels.t("releases.retro.unknown", "미확인");
                    return;
                }
                body.textContent = "";
                field(body, Labels.t("releases.retro.candidate", "회고 후보"), str(data, "version") + " · " + str(data, "candidate_sha"));
                field(body, Labels.t("releases.retro.plan", "현재 계획의 Rollback 기준"), valueOrUnknown(data, "planned_rollback_ref"));
                field(body, Labels.t("releases.retro.local", "로컬 Git 태그 → 커밋"), observation(str(data, "local_status")) + " · " + valueOrUnknown(data, "local_commit") + " · " + str(data, "local_checked_at"));
                field(body, Labels.t("releases.retro.remote", "GitHub 태그 객체"), str(data, "connector") + " " + str(data, "remote_repo") + " · " + str(remote, "object_type") + " " + valueOrUnknown(remote, "object_sha") + " · " + str(data, "checked_at"));
                field(body, Labels.t("releases.retro.commit", "원격 역참조 커밋"), observation(str(remote, "status")) + " · " + valueOrUnknown(remote, "commit_sha"));
                field(body, Labels.t("releases.retro.notes", "GitHub 릴리즈 노트 비교 범위"), observation(str(remote, "notes_status")) + " · " + valueOrUnknown(remote, "notes_compare_base") + " → " + valueOrUnknown(remote, "notes_head"));
                List<JSONObject> defaults = Releases.objects(data, "next_production");
                if (defaults.isEmpty()) field(body, Labels.t("releases.retro.next", "다음 운영 Rollback 기본값"), Labels.t("releases.retro.unknown", "미확인"));
                for (JSONObject next : defaults) {
                    field(body, Labels.t("releases.retro.next", "다음 운영 Rollback 기본값") + " · " + str(next, "stage_id"), valueOrUnknown(next, "rollback_ref"));
                    JSONObject basis = obj(next, "rollback_basis");
                    field(body, Labels.t("releases.retro.why", "선택 이유"), str(next, "policy") + " · " + (basis == null ? Labels.t("releases.retro.unknown", "미확인") : observation(str(basis, "reason"))));
                    if (basis == null) continue;
                    field(body, Labels.t("releases.retro.receipt", "배포 이력 · 영수증"), str(basis, "release_id") + " · " + str(basis, "version") + " · " + valueOrUnknown(basis, "receipt_id") + " · " + str(basis, "deployed_at"));
                    field(body, Labels.t("releases.retro.basis", "선택 후보 · 로컬 태그 커밋"), valueOrUnknown(basis, "candidate_sha") + " · " + valueOrUnknown(basis, "tag_commit"));
                }
            });
        });
    }

    void renderReleaseDetailCard(HTMLElement target, JSONObject row, List<JSONObject> cases, Map<String, JSONObject> stageById, boolean canManage, boolean canRevert, Set<String> archivedIds) {
        JSONObject r = obj(row, "release");
        String cardStage = "__unassigned__".equals(host.selectedGraphStage) ? "" : host.selectedGraphStage;
        JSONObject ready = host.stageReadinessFor(row, cardStage);
        if (r == null) return;
        String state = str(r, "state");
        String relId = str(r, "release_id");
        boolean isArchived = archivedIds.contains(relId);
        boolean isReady = bool(ready, "ready");
        List<String> blockedUps = cardStage.isEmpty() ? new ArrayList<>() : host.pendingUpstreamStages(r, cardStage, stageById.get(cardStage));
        boolean stageDone = !cardStage.isEmpty() && host.isStageReleased(r, cardStage);
        String tone;
        String cardBadge;
        String stageAccentClass;
        ReleaseState relState = ReleaseState.fromWire(state);
        if (relState == ReleaseState.ROLLED_BACK || "rollback_failed".equals(state)) {
            tone = "error";
            cardBadge = Releases.releaseStateLabel(state);
            stageAccentClass = "card-stage-error";
        } else if (relState == ReleaseState.BACK_MERGING) {
            tone = "active";
            cardBadge = Labels.t("releases.bm.title", "운영 배포 후 역병합");
            stageAccentClass = "card-stage-active";
        } else if (stageDone || relState == ReleaseState.RELEASED) {
            tone = "done";
            cardBadge = stageDone ? "✓ " + Labels.t("releases.s053", "배포 완료") : Releases.releaseStateLabel(state);
            stageAccentClass = "card-stage-done";
        } else if (!blockedUps.isEmpty()) {
            tone = "warn";
            cardBadge = Labels.t("releases.stage.waitingUpstreamList", "선행 대기 ({0})", String.join(", ", blockedUps));
            stageAccentClass = "card-stage-locked";
        } else if (Releases.stageHasFailedGate(r, cardStage)) {
            tone = "error";
            cardBadge = Labels.t("releases.stage.verifyFailed", "검증 실패");
            stageAccentClass = "card-stage-error";
        } else if (isReady) {
            tone = "active";
            cardBadge = Labels.t("releases.s037", "배포 준비 완료");
            stageAccentClass = "card-stage-ready";
        } else {
            tone = "warn";
            cardBadge = Releases.releaseStateLabel(state);
            stageAccentClass = "card-stage-pending";
        }
        String relLabel = Releases.formatReleaseLabel(relId, str(r, "version"));
        JSONObject stageMeta = cardStage.isEmpty() ? null : stageById.get(cardStage);
        String stageEnv = stageMeta == null ? "" : str(stageMeta, "environment").trim();
        boolean isPostRelease = "post_release".equalsIgnoreCase(stageEnv)
                || cardStage.toLowerCase().contains("post-prod")
                || cardStage.toLowerCase().contains("post_prod");
        boolean isProdStage = !isPostRelease
                && ("prod".equalsIgnoreCase(stageEnv) || "production".equalsIgnoreCase(stageEnv));
        HTMLElement c = cardIn(target, relId + " / " + str(r, "version"),
                str(r, "title"), cardBadge, tone);
        c.classList.add(stageAccentClass, "rel-detail-card");
        c.setAttribute("data-guide-release", relId);

        // Domain Lineage Bar: Deploy Stages -> Current Release (branch) -> Derived Verification Cases
        HTMLElement relLineage = dev.sayaya.nerv.components.LineageBar.create(c, Labels.t("releases.lineageAria", "릴리즈 관계 경로"));
        String lineageBranch = str(r, "release_branch").trim();
        String relNodeLabel = str(r, "version").isEmpty() ? relId : (lineageBranch.isEmpty() ? str(r, "version") : (str(r, "version") + " (" + lineageBranch + ")"));
        if (!cardStage.isEmpty()) {
            dev.sayaya.nerv.components.LineageBar.addNode(relLineage, Icons.GEARS, cardStage, "neutral", false,
                    () -> Host.go("/releases/stages"));
        }
        dev.sayaya.nerv.components.LineageBar.addNode(relLineage, Icons.ROCKET_SOLID, relNodeLabel, tone, true, null);
        renderMergeStatus(c, relLineage, row);
        int verifyChipCount = 0;
        for (JSONValue mv : values(r, "test_schedule")) {
            JSONObject mo = mv.isObject();
            if (mo == null) continue;
            String vcId = str(mo, "verification_case_id").trim();
            if (!vcId.isEmpty()) {
                final String destCase = "/cases/" + com.google.gwt.http.client.URL.encodePathSegment(vcId);
                HTMLElement vcNode = dev.sayaya.nerv.components.LineageBar.addNode(relLineage, Icons.SHIELD_CHECK,
                        Labels.t("releases.ms.verifyCaseLink", "검증 케이스") + " " + vcId, "active", false,
                        () -> Host.go(destCase));
                if (vcNode != null) vcNode.setAttribute("data-verification-case-id", vcId);
                verifyChipCount++;
                if (verifyChipCount >= 3) break;
            }
        }

        // 1. Top single primary CTA bar + grouped secondary actions (zero-scroll access)
        boolean isFinalized = relState.isFinalized();
        boolean inFlight = relState.isInFlight();
        boolean rollbackFailed = "rollback_failed".equals(state);
        boolean canEdit = canManage && !isFinalized && !inFlight && !rollbackFailed;
        boolean canDeploy = canManage && isReady && canEdit && !stageDone && blockedUps.isEmpty();
        boolean canRollback = canManage && canRevert && (relState == ReleaseState.RELEASED || relState == ReleaseState.BACK_MERGING || rollbackFailed);
        boolean canVault = canManage && bool(row, "can_export_vault");
        boolean canWiki = canManage && bool(row, "can_publish_wiki");
        boolean showProdCue = isProdStage && (canDeploy || inFlight);
        if (showProdCue) c.classList.add("is-prod-stage");
        JSONObject predGap = obj(row, "predecessor_gap");
        if (predGap != null && !str(predGap, "blocked_reason").isEmpty()) {
            String reason = str(predGap, "blocked_reason");
            String message = "not_later_release".equals(reason)
                    ? Labels.t("releases.forwardOrder", "같거나 이전 버전으로 자동 전파할 수 없습니다.")
                    : Labels.t("releases.forwardUnknown", "버전 순서 또는 브랜치 비교를 확인할 수 없어 자동 전파를 차단했습니다.");
            HTMLElement warning = add(c, "div", message + " " + str(predGap, "predecessor_version") + " (" + reason + ")");
            warning.className = "rel-pipe-gate-cta is-warn";
            warning.setAttribute("data-gate-state", "predecessor_gap");
        } else if (predGap != null && (int) num(predGap, "missing_commits") > 0) {
            String predId = str(predGap, "predecessor_release_id");
            String predVer = str(predGap, "predecessor_version");
            String predBranch = str(predGap, "predecessor_branch");
            String targetBranch = str(predGap, "target_branch");
            int missing = (int) num(predGap, "missing_commits");
            String predLabel = !predVer.isEmpty() ? predVer : predId;
            HTMLElement gapBanner = add(c, "div", "");
            gapBanner.id = "release-predecessor-gap-banner";
            gapBanner.className = "rel-pipe-gate-cta is-warn";
            gapBanner.setAttribute("data-gate-state", "predecessor_gap");
            HTMLElement gapText = add(gapBanner, "span",
                    Labels.t("releases.predecessorGapWarning",
                            "선행 배포본 {0}({1})의 커밋 {2}건이 현재 릴리즈 브랜치({3})에 포함되지 않아 운영 배포가 차단됩니다.",
                            predLabel, predBranch, String.valueOf(missing), targetBranch));
            gapText.className = "rel-pipe-gate-cta-text";
            if (canManage) {
                HTMLElement mergePredBtn = actionWithIcon(gapBanner,
                        Labels.t("releases.mergePredecessorAction", "선행 배포본({0}) 병합", predLabel),
                        () -> Host.mergePredecessorRelease(relId, predId, predLabel),
                        true, Icons.CODE_BRANCH, false);
                mergePredBtn.id = "merge-predecessor-release-btn";
            }
        }
        if (canEdit || canDeploy || canRollback || canVault || canWiki || (canManage && !inFlight)) {
            HTMLElement topBar = add(c, "div", "");
            topBar.id = "release-primary-cta-bar";
            topBar.className = "rel-detail-top-actions release-primary-cta-bar";
            HTMLElement primarySlot = add(topBar, "div", "");
            primarySlot.className = "rel-primary-cta-slot";
            if (showProdCue) {
                HTMLElement prodBadge = add(primarySlot, "span", "PROD");
                prodBadge.className = "rel-prod-badge";
                prodBadge.setAttribute("title", Labels.t("releases.prodWarning", "운영(PROD) 환경 스테이지입니다. 배포 전 검증 상태를 다시 확인하세요."));
            }
            JSONObject depForCta = obj(r, "deployment");
            JSONObject cardStageObj = cardStage.isEmpty() ? null : stageById.get(cardStage);
            String cardStageEnv = cardStageObj != null
                    ? str(cardStageObj, "default_environment").trim()
                    : (depForCta == null ? "" : str(depForCta, "environment").trim());
            boolean isProdCardStage = cardStageEnv.isEmpty()
                    || "production".equalsIgnoreCase(cardStageEnv)
                    || "prod".equalsIgnoreCase(cardStageEnv);
            boolean deployApprovalRequested = bool(row, "deploy_approval_requested");
            boolean deployApprovalApproved = bool(row, "deploy_approval_approved");
            boolean needsProdApprovalRequest = canEdit && isProdCardStage && !canDeploy && !isReady
                    && !stageDone && blockedUps.isEmpty() && !deployApprovalRequested && !deployApprovalApproved;
            boolean awaitingProdApproval = canEdit && isProdCardStage && !canDeploy && !isReady
                    && !stageDone && blockedUps.isEmpty() && deployApprovalRequested && !deployApprovalApproved;
            if (canDeploy) {
                if (!cardStage.isEmpty()) {
                    String deployLabel = Labels.t("releases.deployStage", "이 스테이지 배포 실행");
                    HTMLElement deploy = actionWithIcon(primarySlot, deployLabel,
                            () -> Host.deployReleaseStage(relId, relLabel + " [" + cardStage + "]", cardStage), true, Icons.ROCKET_SOLID, false);
                    deploy.setAttribute("data-guide-action", "release.deploy");
                    deploy.setAttribute("data-guide-stage", cardStage);
                    deploy.setAttribute("aria-label", deployLabel);
                } else {
                    actionWithIcon(primarySlot, Labels.t("releases.s042", "배포 실행"),
                            () -> Host.deployRelease(relId, relLabel), true, Icons.ROCKET_SOLID, false);
                }
            } else if (needsProdApprovalRequest) {
                String defSha = depForCta == null ? "" : str(depForCta, "candidate_sha").trim();
                HTMLElement reqBtn = actionWithIcon(primarySlot, Labels.t("releases.gateCta.requestBtn", "운영 배포 승인 요청"),
                        () -> Host.requestReleaseDeploy(relId, "", defSha), true, Icons.ROCKET_SOLID, false);
                reqBtn.classList.add("request-deploy-btn");
                reqBtn.setAttribute("data-guide-stage", cardStage);
                reqBtn.setAttribute("aria-label", Labels.t("releases.gateCta.requestBtn", "운영 배포 승인 요청"));
            } else if (awaitingProdApproval) {
                actionWithIcon(primarySlot, Labels.t("releases.gateCta.inboxBtn", "수신함에서 배포 승인 확인"),
                        () -> Host.go("/inbox"), true, Icons.SHIELD_CHECK, false);
            } else if (canEdit && !stageDone && blockedUps.isEmpty()) {
                actionWithIcon(primarySlot, Labels.t("releases.cta.startTests", "검증 테스트 실행"),
                        () -> Host.startReleaseTests(relId), true, Icons.BOLT, false);
            } else if (canRollback) {
                actionWithIcon(primarySlot, Labels.t("releases.s043", "긴급 롤백 실행"),
                        () -> Host.rollbackRelease(relId, relLabel), false, Icons.ROTATE_LEFT, false);
            }

            HTMLElement secondarySlot = add(topBar, "div", "");
            secondarySlot.className = "rel-secondary-actions";
            if (canEdit) {
                textActionWithIcon(secondarySlot, Labels.t("releases.s110", "계획 수정"), () -> {
                    host.hydratedEditReleaseId = "";
                    Host.go("/releases/" + URL.encodePathSegment(relId) + "/edit");
                }, Icons.COMPASS_DRAFTING);
            }
            if (canManage && !inFlight) {
                String archLabel = isArchived
                        ? Labels.t("releases.archive.unarchive", "아카이브 해제")
                        : (isFinalized ? Labels.t("releases.archive.archive", "아카이브") : Labels.t("releases.archive.releaseOnly", "릴리즈만 아카이브"));
                HTMLElement archBtn = textAction(secondarySlot, archLabel, () -> host.setReleaseArchived(relId, !isArchived));
                if (!isFinalized && !isArchived) {
                    archBtn.setAttribute("title", Labels.t("releases.archive.releaseOnlyHint", "미종결 릴리즈만 단독 아카이브합니다 (연결된 케이스·이슈는 유지됨)"));
                }
            }
            if (canVault) {
                textActionWithIcon(secondarySlot, Labels.t("releases.s055", "릴리즈 노트 (Obsidian)"),
                        () -> Host.publishReleaseDoc(relId, "obsidian", ""), Icons.FILE_LINES);
            }
            if (canWiki) {
                textActionWithIcon(secondarySlot, Labels.t("releases.s056", "릴리즈 노트 (Confluence)"),
                        () -> Host.publishReleaseDoc(relId, "confluence", ""), Icons.EXTERNAL_LINK);
            }
        }

        // 2. Single-row compact summary metric strip (repo · branch · SHA · milestones + mini bar · date)
        JSONObject dep = obj(r, "deployment");
        String targetRepo = str(r, "target_repo_id");
        String candSha = dep == null ? "" : str(dep, "candidate_sha").trim();
        String relBranch = str(r, "release_branch").trim();
        String baseBranch = str(r, "base_branch").trim();
        String effectiveBase = baseBranch.isEmpty() ? "main" : baseBranch;
        int msPassed = (int) num(ready, "milestones_passed");
        int msTotal = (int) num(ready, "milestones_total");
        String relDate = str(r, "release_date");

        HTMLElement summaryStrip = add(c, "div", "");
        summaryStrip.className = "rel-summary-strip";
        if (!targetRepo.isEmpty()) {
            HTMLElement repoChip = add(summaryStrip, "span", "");
            repoChip.className = "rel-metric-chip";
            add(repoChip, "span", Labels.t("releases.target", "저장소")).className = "rel-metric-k";
            add(repoChip, "strong", targetRepo).className = "rel-metric-v";
        }
        if (!relBranch.isEmpty()) {
            appendCopyChip(
                    summaryStrip,
                    "rel-branch-copy",
                    Labels.t("releases.proj.branchShort", "브랜치"),
                    relBranch,
                    relBranch,
                    Labels.t("releases.copyReleaseBranchTip", "전용 릴리즈 브랜치 복사: ") + relBranch + " (→ " + effectiveBase + ")"
            );
        } else {
            HTMLElement directChip = add(summaryStrip, "span", "");
            directChip.className = "rel-metric-chip rel-branch-direct";
            add(directChip, "span", Labels.t("releases.proj.branchShort", "브랜치")).className = "rel-metric-k";
            add(directChip, "strong", Labels.t("releases.directBranch", "{0} 직접", effectiveBase)).className = "rel-metric-v";
        }
        if (!candSha.isEmpty()) {
            String shortSha = candSha.length() > 8 ? candSha.substring(0, 8) : candSha;
            appendCopyChip(
                    summaryStrip,
                    "rel-sha-copy",
                    "SHA",
                    shortSha,
                    candSha,
                    Labels.t("releases.copyShaTip", "후보 커밋 SHA 복사: ") + candSha
            );
        }
        HTMLElement msChip = add(summaryStrip, "span", "");
        msChip.className = "rel-metric-chip rel-metric-progress";
        add(msChip, "span", Labels.t("releases.s040", "검증 관문")).className = "rel-metric-k";
        add(msChip, "strong", msPassed + " / " + msTotal).className = "rel-metric-v";
        HTMLElement miniBar = add(msChip, "span", "");
        miniBar.className = "rel-mini-bar";
        HTMLElement miniFill = add(miniBar, "span", "");
        miniFill.className = "rel-mini-bar-fill";
        int pct = msTotal > 0 ? Math.min(100, Math.round((msPassed * 100f) / msTotal)) : 0;
        miniFill.style.setProperty("width", pct + "%");
        if (!relDate.isEmpty()) {
            HTMLElement dateChip = add(summaryStrip, "span", "");
            dateChip.className = "rel-metric-chip";
            add(dateChip, "span", Labels.t("releases.s041", "일정")).className = "rel-metric-k";
            add(dateChip, "strong", relDate).className = "rel-metric-v";
        }

        // Progressive disclosure for low-frequency deployment metadata
        if (dep != null) {
            String depEnv = str(dep, "environment").trim();
            String depStrat = str(dep, "strategy").trim();
            String depRollback = str(dep, "rollback_ref").trim();
            String depConn = str(dep, "connector").trim();
            String depGitOps = str(dep, "gitops_app").trim();
            if (!depEnv.isEmpty() || !depStrat.isEmpty() || !depRollback.isEmpty() || !depConn.isEmpty() || !depGitOps.isEmpty()) {
                HTMLDetailsElement relMeta = (HTMLDetailsElement) DomGlobal.document.createElement("details");
                relMeta.className = "card-meta-details";
                add(relMeta, "summary", Labels.t("releases.cardMetaDetails", "배포 세부 설정 · 메타데이터"));
                HTMLElement relMetaBody = add(relMeta, "div", "");
                relMetaBody.className = "card-meta-details-body";
                if (!depEnv.isEmpty()) field(relMetaBody, Labels.t("releases.metaEnv", "배포 환경"), depEnv);
                if (!depStrat.isEmpty()) field(relMetaBody, Labels.t("releases.metaStrategy", "배포 전략"), depStrat);
                if (!depRollback.isEmpty()) field(relMetaBody, Labels.t("releases.metaRollback", "Rollback 기준"), depRollback);
                if (!depConn.isEmpty()) field(relMetaBody, Labels.t("releases.metaConnector", "CI 커넥터"), depConn);
                if (!depGitOps.isEmpty()) field(relMetaBody, Labels.t("releases.metaGitOps", "GitOps 앱"), depGitOps);
                c.appendChild(relMeta);
            }
        }

        if ("secure".equals(str(r, "zone"))) retrospective(c, relId);

        // 3. Deduplicated external links (omit PR/CI links already shown in PR gate & CI report)
        JSONObject prReport = obj(row, "pr_report");
        JSONObject stageCIReport = Releases.filterCIReportForStage(obj(row, "ci_report"), r, cardStage, !blockedUps.isEmpty());
        boolean hasPRGate = prReport != null && !Releases.objects(prReport, "pull_requests").isEmpty();
        boolean hasCIReport = stageCIReport != null && !Releases.objects(stageCIReport, "checks").isEmpty();
        List<JSONValue> filteredLinks = new ArrayList<>();
        for (JSONValue lv : values(row, "external_links")) {
            JSONObject lo = lv != null && lv.isObject() != null ? lv.isObject() : null;
            if (lo == null) continue;
            String kind = str(lo, "kind");
            if (hasPRGate && "pr".equals(kind)) continue;
            if (hasCIReport && "ci".equals(kind)) continue;
            filteredLinks.add(lv);
        }
        if (!filteredLinks.isEmpty()) {
            externalLinks(c, filteredLinks);
        }

        // 4. Compact blockers panel (max 3 shown + toggle; clicking jumps to matching kanban milestone)
        List<String> blockerTexts = new ArrayList<>();
        for (JSONValue item : values(ready, "blockers")) {
            if (item != null && item.isString() != null) {
                String txt = item.isString().stringValue().trim();
                if (!txt.isEmpty()) blockerTexts.add(txt);
            }
        }
        if (!blockerTexts.isEmpty()) {
            HTMLElement bPanel = add(c, "div", "");
            bPanel.className = "rel-blocker-panel";
            HTMLElement bHead = add(bPanel, "div", "");
            bHead.className = "rel-blocker-head";
            add(bHead, "strong", Labels.t("releases.blockers.count", "차단 사유 {0}건", blockerTexts.size())).className = "rel-blocker-title";
            HTMLElement bList = add(bPanel, "div", "");
            bList.className = "rel-blocker-list";
            final int maxVisibleBlockers = 3;
            List<HTMLElement> extraItems = new ArrayList<>();
            for (int bi = 0; bi < blockerTexts.size(); bi++) {
                final String bText = blockerTexts.get(bi);
                HTMLElement bItem = add(bList, "button", "");
                bItem.setAttribute("type", "button");
                bItem.className = "rel-blocker-item";
                if (bi >= maxVisibleBlockers) {
                    bItem.setAttribute("hidden", "");
                    extraItems.add(bItem);
                }
                add(bItem, "span", "•").className = "rel-blocker-bullet";
                add(bItem, "span", bText).className = "rel-blocker-text";
                add(bItem, "span", Labels.t("releases.blockers.jump", "이동 ↗")).className = "rel-blocker-jump";
                bItem.addEventListener("click", evt -> focusMilestoneFromBlocker(relId, bText));
            }
            if (!extraItems.isEmpty()) {
                HTMLElement moreBtn = add(bHead, "button", Labels.t("releases.blockers.showMore", "외 {0}건 더 보기", extraItems.size()));
                moreBtn.setAttribute("type", "button");
                moreBtn.className = "rel-blocker-more-btn";
                final boolean[] expanded = {false};
                moreBtn.addEventListener("click", evt -> {
                    expanded[0] = !expanded[0];
                    for (HTMLElement ex : extraItems) {
                        if (expanded[0]) ex.removeAttribute("hidden");
                        else ex.setAttribute("hidden", "");
                    }
                    moreBtn.textContent = expanded[0] ? Labels.t("releases.blockers.collapse", "접기") : Labels.t("releases.blockers.showMore", "외 {0}건 더 보기", extraItems.size());
                });
            }
        }

        // 5. Progressive-disclosure PR gate, CI, GitOps, Canary, Published Docs
        prAndCIPanel.renderReleasePRGate(c, relId, state, canManage, prReport);
        renderCIReport(c, stageCIReport);
        renderGitOpsReport(c, obj(row, "gitops_report"));
        JSONObject rollout = obj(dep, "rollout");
        if (rollout != null && !str(rollout, "error").isEmpty()) add(c, "blockquote", str(rollout, "error"));
        renderCanaryReport(c, obj(row, "canary_report"));
        renderPublishedDocs(c, values(row, "published_docs"));
    }

    void focusMilestoneFromBlocker(String relId, String blockerText) {
        if (blockerText == null || blockerText.isEmpty()) return;
        elemental2.dom.NodeList<Element> cards = DomGlobal.document.querySelectorAll("[data-milestone-key]");
        HTMLElement matched = null;
        for (int i = 0; i < cards.length; i++) {
            HTMLElement el = (HTMLElement) cards.getAt(i);
            String key = el.getAttribute("data-milestone-key");
            String title = el.getAttribute("data-milestone-title");
            if (key == null || !key.startsWith(relId + ":")) continue;
            String msId = key.substring(relId.length() + 1);
            if ((!title.isEmpty() && blockerText.contains(title)) || (!msId.isEmpty() && blockerText.contains(msId))) {
                matched = el;
                break;
            }
        }
        if (matched == null && blockerText.contains("PR")) {
            Element prBox = DomGlobal.document.querySelector(".release-pr-gate-box");
            if (prBox instanceof HTMLElement) matched = (HTMLElement) prBox;
        }
        if (matched == null) return;
        final HTMLElement targetEl = matched;
        targetEl.scrollIntoView();
        targetEl.classList.remove("is-blocker-focus");
        DomGlobal.setTimeout(args -> targetEl.classList.add("is-blocker-focus"), 10);
        DomGlobal.setTimeout(args -> targetEl.classList.remove("is-blocker-focus"), 1900);
    }


    void renderArchivedReleasesPanel(List<JSONObject> archivedRows, boolean canUnarchive) {
        HTMLDetailsElement panel = (HTMLDetailsElement) DomGlobal.document.createElement("details");
        panel.id = "archived-releases-panel";
        panel.className = "flow-panel form-panel archived-cases-panel archived-releases-panel";
        if (host.archiveReleasesOpen || !host.archiveReleaseQuery.trim().isEmpty()) {
            panel.open = true;
        }
        panel.addEventListener("toggle", evt -> host.archiveReleasesOpen = panel.open);

        HTMLElement sum = add(panel, "summary", "");
        sum.className = "form-summary";
        Icons.inline(sum, Icons.BOX_ARCHIVE);
        add(sum, "span", Labels.t("releases.archivedPanelTitle", "아카이브된 릴리즈 (")
                + archivedRows.size() + Labels.t("releases.s034", "건") + ")");

        HTMLElement bar = add(panel, "div", "");
        bar.className = "archive-toolbar-row";

        HTMLElement searchField = (HTMLElement) DomGlobal.document.createElement("md-outlined-text-field");
        searchField.id = "archive-release-search";
        String searchLabel = Labels.t("releases.archiveSearchLabel", "아카이브된 릴리즈 검색");
        searchField.setAttribute("label", searchLabel);
        searchField.setAttribute("aria-label", searchLabel);
        searchField.setAttribute("placeholder", Labels.t("releases.archiveSearchPlaceholder", "릴리즈 ID, 버전, 제목, 스테이지, 저장소, 커밋 SHA, 포함 케이스로 검색..."));
        Icons.slot(searchField, "leading-icon", Icons.MAGNIFYING_GLASS);
        bar.appendChild(searchField);
        if (!host.archiveReleaseQuery.isEmpty()) {
            setFieldValue(searchField, host.archiveReleaseQuery);
        }

        HTMLElement countEl = add(bar, "span", "");
        countEl.className = "archive-result-count";

        HTMLElement list = add(panel, "div", "");
        list.className = "archived-case-list archived-release-list";

        List<JSONObject> sortedRows = new ArrayList<>(archivedRows);
        sortedRows.sort((a, b) -> {
            JSONObject ra = obj(a, "release");
            JSONObject rb = obj(b, "release");
            String archA = str(a, "archived_at").trim();
            if (archA.isEmpty() && ra != null) archA = str(ra, "archived_at").trim();
            String archB = str(b, "archived_at").trim();
            if (archB.isEmpty() && rb != null) archB = str(rb, "archived_at").trim();
            int cmp = Double.compare(parseIsoMillis(archB), parseIsoMillis(archA));
            if (cmp != 0) return cmp;
            String dateA = ra == null ? "" : str(ra, "release_date").trim();
            String dateB = rb == null ? "" : str(rb, "release_date").trim();
            cmp = dateB.compareTo(dateA);
            if (cmp != 0) return cmp;
            String idA = ra == null ? "" : str(ra, "release_id").trim();
            String idB = rb == null ? "" : str(rb, "release_id").trim();
            return idB.compareToIgnoreCase(idA);
        });

        Runnable redrawList = () -> {
            while (list.firstChild != null) list.removeChild(list.firstChild);
            String q = host.archiveReleaseQuery == null ? "" : host.archiveReleaseQuery.trim().toLowerCase();
            String[] tokens = q.isEmpty() ? new String[0] : q.split("\\s+");
            int shown = 0;
            for (JSONObject row : sortedRows) {
                JSONObject r = obj(row, "release");
                if (r == null) continue;
                String relId = str(r, "release_id").trim();
                String version = str(r, "version").trim();
                String title = str(r, "title").trim();
                String state = str(r, "state").trim();
                String projectId = str(r, "project_id").trim();
                String repoId = str(r, "target_repo_id").trim();
                String sha = str(r, "candidate_sha").trim();
                String archivedAt = str(row, "archived_at").trim();
                if (archivedAt.isEmpty()) archivedAt = str(r, "archived_at").trim();
                String archivedDate = formatArchivedTimestamp(archivedAt);
                List<String> targetIds = Releases.strings(r, "target_ids");
                List<String> includedCases = Releases.strings(r, "included_cases");

                StringBuilder blob = new StringBuilder();
                blob.append(relId).append(' ')
                        .append(version).append(' ')
                        .append(title).append(' ')
                        .append(state).append(' ')
                        .append(Releases.releaseStateLabel(state)).append(' ')
                        .append(projectId).append(' ')
                        .append(repoId).append(' ')
                        .append(sha).append(' ')
                        .append(archivedDate).append(' ')
                        .append(archivedAt).append(' ')
                        .append(String.join(" ", targetIds)).append(' ')
                        .append(String.join(" ", includedCases));
                String haystack = blob.toString().toLowerCase();
                boolean match = true;
                for (String tok : tokens) {
                    if (!tok.isEmpty() && !haystack.contains(tok)) {
                        match = false;
                        break;
                    }
                }
                if (!match) continue;
                shown++;

                HTMLElement item = add(list, "div", "");
                item.className = "archived-case-item archived-release-item";
                item.setAttribute("data-archived-release", relId);

                HTMLElement main = add(item, "div", "");
                main.className = "archived-case-main";
                HTMLElement head = add(main, "div", "");
                head.className = "archived-case-head";
                add(head, "code", relId);
                if (!version.isEmpty()) {
                    add(head, "small", version).setAttribute("data-tone", "active");
                }
                String stateTone = "released".equals(state) ? "done"
                        : ("rolled_back".equals(state) || "failed".equals(state) ? "warn" : "neutral");
                add(head, "small", Releases.releaseStateLabel(state)).setAttribute("data-tone", stateTone);
                String stageLabel = !targetIds.isEmpty() ? String.join(" → ", targetIds) : projectId;
                if (!stageLabel.isEmpty()) {
                    add(head, "small", stageLabel).setAttribute("data-tone", "neutral");
                }
                if (!repoId.isEmpty()) {
                    add(head, "small", repoId).setAttribute("data-tone", "neutral");
                }
                if (!archivedDate.isEmpty()) {
                    HTMLElement timeEl = add(head, "time", "");
                    timeEl.className = "archived-at-badge";
                    timeEl.setAttribute("datetime", archivedAt);
                    timeEl.setAttribute("title", archivedAt);
                    Icons.inline(timeEl, Icons.CLOCK);
                    add(timeEl, "span", Labels.t("releases.archivedAtPrefix", "아카이브 ") + archivedDate);
                }
                if (!title.isEmpty()) {
                    add(main, "strong", title).className = "issue-triage-title";
                }
                if (!includedCases.isEmpty()) {
                    add(main, "span", Labels.t("releases.archiveCasesPrefix", "포함 케이스: ") + String.join(", ", includedCases))
                            .className = "panel-sub";
                }

                HTMLElement acts = add(item, "div", "");
                acts.className = "archived-case-actions";
                if (canUnarchive) {
                    HTMLElement unarchBtn = actionWithIcon(acts, Labels.t("releases.unarchive", "아카이브 해제"),
                            () -> host.setReleaseArchived(relId, false), false, Icons.ROTATE_LEFT, false);
                    unarchBtn.classList.add("unarchive-release-btn");
                }
                String firstStage = !targetIds.isEmpty() ? targetIds.get(0) : projectId;
                actionWithIcon(acts, Labels.t("releases.archiveInspect", "상세 보기"), () -> {
                    host.showArchivedReleases = true;
                    if (!firstStage.isEmpty()) host.selectGraphStage(firstStage);
                    host.setReleaseScope(relId, false, true);
                    Element topBar = DomGlobal.document.getElementById("release-scope-bar");
                    if (topBar != null) topBar.scrollIntoView();
                }, false, Icons.ARROW_RIGHT, true);
            }
            countEl.textContent = Labels.t("releases.archiveResultCount", "표시 ")
                    + shown + " / " + archivedRows.size() + Labels.t("releases.s034", "건");
            if (shown == 0) {
                add(list, "p", Labels.t("releases.archiveNoMatch", "검색어와 일치하는 아카이브된 릴리즈가 없습니다."))
                        .className = "agent-output-empty";
            }
        };

        SubscriptionBag archiveBag = SubscriptionBag.forCurrentPage();
        archiveBag.add(RxBindings.searchInput(searchField, 140).subscribe(q -> {
            host.archiveReleaseQuery = q;
            host.archiveQuery$.next(q);
            redrawList.run();
        }));
        redrawList.run();
        root().appendChild(panel);
    }

    private static void actionGate(HTMLElement card, JSONObject release, JSONObject gate) {
        HTMLElement panel = add(card, "div", "");
        panel.className = "card-meta-details-body";
        panel.setAttribute("data-milestone", "back-merge");
        panel.setAttribute("aria-live", "polite");
        String status = str(gate, "status");
        add(panel, "strong", Labels.t("releases.bm.title", "운영 배포 후 역병합") + " · " + status);
        add(panel, "p", str(gate, "reason") + " " + str(gate, "next_action"));
        double started = gate.get("started_at").isNumber().doubleValue();
        double updated = gate.get("updated_at").isNumber().doubleValue();
        boolean done = "merged".equals(status);
        int minutes = (int) Math.max(0, ((done ? updated : System.currentTimeMillis() / 1000.0) - started) / 60);
        add(panel, "small", minutes + " " + Labels.t("releases.bm.minutes", "분 경과") + " · " + Labels.t("releases.bm.updated", "마지막 갱신") + " " + new elemental2.core.JsDate(updated * 1000).toISOString());
        if (!done && minutes >= 30) add(panel, "p", Labels.t("releases.bm.late", "장기 대기 · 실행 로그와 권한을 확인하세요")).setAttribute("role", "alert");
        for (JSONObject run : Releases.objects(release, "back_merge_runs")) {
            String purpose = str(run, "purpose");
            if ("prepare".equals(purpose)) purpose = Labels.t("releases.bm.prepare", "PR 준비");
            if ("merge".equals(purpose)) purpose = Labels.t("releases.bm.merge", "병합");
            String label = "#" + str(run, "attempt") + " · " + purpose + " · " + str(run, "result");
            String url = str(run, "run_url");
            if (url.startsWith("https://")) Releases.fieldExternalLink(panel, Labels.t("releases.bm.run", "Actions 실행"), label, url);
            else add(panel, "p", label);
            String times = new elemental2.core.JsDate(run.get("requested_at").isNumber().doubleValue() * 1000).toISOString();
            if (run.get("completed_at") != null) times += " → " + new elemental2.core.JsDate(run.get("completed_at").isNumber().doubleValue() * 1000).toISOString();
            add(panel, "small", times);
        }
        String origin = "created".equals(str(gate, "origin")) ? Labels.t("releases.bm.created", "PR 생성") : Labels.t("releases.bm.reuse", "기존 PR 재사용");
        String[] keys = {"pr_url", "run_url", "job_url", "ci_url"};
        String[] labels = {origin + " #" + str(gate, "pr_number"), Labels.t("releases.bm.run", "Actions 실행"), Labels.t("releases.bm.job", "작업 로그"), "CI"};
        for (int i = 0; i < keys.length; i++) {
            String url = str(gate, keys[i]);
            if (url.startsWith("https://")) Releases.fieldExternalLink(panel, labels[i], labels[i], url);
        }
        String id = str(release, "back_merge_case_id");
        if (!id.isEmpty()) add(panel, "button", Labels.t("releases.bm.exception", "예외 케이스") + " " + id).addEventListener("click", e -> Host.go("/cases/" + URL.encodePathSegment(id)));
    }

    private static void renderMergeStatus(HTMLElement card, HTMLElement lineage, JSONObject row) {
        JSONObject release = obj(row, "release");
        JSONObject gate = release == null ? null : obj(release, "back_merge_milestone");
        JSONObject policy = release == null ? null : obj(release, "back_merge_policy");
        if (policy != null) {
            add(card, "p", Labels.t("releases.bm.back_merge_mode", "역병합 방식") + " · " + str(policy,"back_merge_mode") + " · PR " + str(policy,"pr_usage")
                    + " · " + str(policy,"reason"));
            add(card, "small", Labels.t("releases.bm.scope", "케이스 PR 생성(auto_pr) · 검증 후 병합(auto_merge_on_verify)은 케이스별 설정 · 계획 생성 시 병합(auto_merge_prs)") + " · auto_pr=" + policy.get("auto_pr") + " · auto_merge_prs=" + policy.get("auto_merge_prs"));
            if ("actions".equals(str(policy,"back_merge_mode"))) {
                add(card, "small", str(policy,"repo") + " · " + str(release,"release_branch") + " → " + str(release,"base_branch")
                        + " · " + str(policy,"back_merge_workflow") + " · " + str(policy,"back_merge_ci") + " / " + str(policy,"back_merge_check") + " · " + str(policy,"back_merge_method"));
            }
        } else if (release != null) add(card, "small", Labels.t("releases.bm.legacy", "기존 계획 · 저장된 역병합 경로 유지"));
        if (gate != null) actionGate(card, release, gate);
        JSONObject bm = gate == null ? obj(row, "back_merge") : null;
        if (bm != null && str(bm, "case_id").isEmpty()) {
            add(card, "small", ("skipped".equals(str(bm, "status")) ? Labels.t("releases.backMerge.skipped", "역병합 생략 · ") : "") + str(bm, "reason"));
        } else if (bm != null) {
            String id = str(bm, "case_id");
            String state = str(bm, "status");
            String label;
            switch (state) {
                case "merged": label = Labels.t("releases.backMerge.merged", "병합 완료"); break;
                case "resolving": label = Labels.t("releases.backMerge.resolving", "충돌 해소 중"); break;
                case "blocked": label = Labels.t("releases.backMerge.blocked", "조치 필요"); break;
                case "retry": label = Labels.t("releases.backMerge.retry", "재시도 예정"); break;
                case "waiting": label = Labels.t("releases.backMerge.waiting", "병합 대기"); break;
                default: label = Labels.t("releases.backMerge.checking", "확인 중");
            }
            dev.sayaya.nerv.components.LineageBar.addNode(lineage, Icons.CODE_BRANCH,
                    Labels.t("releases.backMerge.prefix", "역병합 · ") + label, "blocked".equals(state) ? "danger" : "active", false,
                    () -> Host.go("/cases/" + URL.encodePathSegment(id)));
            String url = str(bm, "pr_url");
            if (url.startsWith("https://")) Releases.fieldExternalLink(card, Labels.t("releases.backMerge.title", "역병합"), "PR #" + str(bm, "pr_number"), url);
            String note = (str(bm, "reason") + " " + str(bm, "next_action")).trim();
            if (!note.isEmpty()) {
                HTMLElement message = add(card, "p", note);
                if ("blocked".equals(state)) message.setAttribute("role", "alert");
            }
            String head = str(bm, "head_sha"), base = str(bm, "base_sha");
            if (!head.isEmpty() && !base.isEmpty()) {
                add(card, "small", Labels.t("releases.backMerge.sha", "역병합 SHA ") + head.substring(0, Math.min(8, head.length()))
                        + " → " + base.substring(0, Math.min(8, base.length())));
            }
        }
        JSONObject preview = obj(row, "merge_preview");
        if (preview != null && !str(preview, "files").isEmpty()) {
            add(card, "p", Labels.t("releases.backMerge.preview", "역병합 충돌 예상 ") + str(preview, "files") + " " + str(preview, "prs"));
        }
        JSONObject report = obj(row, "pr_report");
        if (report == null) return;
        for (JSONValue value : values(report, "pull_requests")) {
            JSONObject pr = value.isObject();
            if (pr == null || !bool(pr, "base_mismatch")) continue;
            String inclusion = pr.get("included_in_release") == null ? Labels.t("releases.backMerge.unknown", "포함 여부 미확인")
                    : bool(pr, "included_in_release") ? Labels.t("releases.backMerge.included", "포함됨") : Labels.t("releases.backMerge.missing", "미포함");
            add(card, "p", "PR #" + str(pr, "number") + Labels.t("releases.backMerge.mismatch", " 대상 브랜치 불일치 · ")
                    + str(pr, "base_branch") + " · " + inclusion);
        }
    }
}
