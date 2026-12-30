  function initProvisionReviewAndLifecycle(ctx) {
    const {
      mode, isInitial, opts, toggles, wizard, provState, capApi, capState, loadServerCapabilities, refreshCapabilityPreview, renderCapabilityGuidance, syncStageCapabilityUI, overlay, stepPill, allHelpBtn, stepper, body, syncContextAside, fields, stepCards, stepHeadings, stepWhatEls, stepPhaseBadges, toggleControls, moduleCardControls, moduleGroupSections, featureCatalog, featureOpts, clearFieldError, collectRepoRows, collectSeatRows, collectStageRows, checkAndShowStepErrors, repoEntries, seatEntries, stageEntries, setForkModuleSelected, syncSeatRepoOptions, syncAllHarnessSelects, harnessBadges, wsModeBlock, joinPublishSeatsCb, joinSendHandoffsCb, modulesSummary, reindexRepoRows, addRepoRow, reindexSeatRows, addSeatRow, reindexStageRows, addStageRow, updateStageRunnersReadOnly, verifyBanner, verifyIcon, verifyTitle, verifyDesc, readinessBox, reviewSummary, checksBox, statusMsg, prevBtn, footerMeta, skipBtn, nextBtn, dryBtn, applyBtn
    } = ctx;
    let selectedModel = "";
    let tourRunning = false;
    let reviewVerifyState = "pending"; // pending | running | ok | fail | missing | legacy_blocked
    let lastReviewCheckMap = Object.create(null);
    let reviewDryRunSeq = 0;
    const dryRunTrigger$ = rx ? new rx.Subject() : null;
    const dryRunImmediate$ = rx ? new rx.Subject() : null;
    const wizardDestroy$ = rx ? new rx.Subject() : null;
    const cleanupWizardRx = () => {
      if (wizardDestroy$ && !wizardDestroy$.closed) {
        wizardDestroy$.next();
        wizardDestroy$.complete();
      }
    };
    overlay._nervCleanupWizard = cleanupWizardRx;

    // --- Existing #agent-dock Bridge for Initial /setup and /workspaces/new Reuse ---
    const activateSetupDockBridge = (bridgeMode = isInitial ? "initial" : "workspace") => {
      const harness = String(fields["prov-bootstrap-harness"]?.value || provState.selectedHarness || "").trim();
      if (!harness) return;
      provState.selectedHarness = harness;
      if (bridgeMode === "initial") {
        const dockEl = $("agent-dock");
        if (dockEl && dockEl.parentElement !== document.body) {
          setupDockOriginalParent = dockEl.parentElement;
          document.body.append(dockEl);
        }
      }
      const seatLabel = `${t("setup.dock.agentLabel", "프로비저닝 에이전트")} (${harness})`;
      setupDockBridge = {
        active: true,
        mode: bridgeMode,
        seatId: "bootstrap-architect",
        seatLabel,
        harness,
        send: async (message) => {
          const res = await setupFetch("/api/setup/chat", {
            method: "POST",
            headers: {"Content-Type": "application/json"},
            body: JSON.stringify({mode: bridgeMode, message, harness}),
          });
          if (res?.proposed_draft) applyDraftToForm(res.proposed_draft);
          return res?.reply || t("setup.dock.replied", "요청을 반영했습니다.");
        },
      };
      if (typeof ensureDockBound === "function") ensureDockBound();
      if (typeof syncSetupDockDisplay === "function") syncSetupDockDisplay(setupDockBridge);
    };

    const mapChecksToSteps = (checks) => {
      const map = Object.create(null);
      const record = (stepId, ch) => {
        if (!map[stepId]) map[stepId] = {ok: true, fails: []};
        if (!ch.ok) {
          map[stepId].ok = false;
          map[stepId].fails.push(ch.detail || ch.id);
        }
      };
      for (const ch of checks || []) {
        const id = String(ch.id || "").toLowerCase();
        if (id.startsWith("repo")) record("repo", ch);
        else if (id.startsWith("seat")) record("seats", ch);
        else if (id.startsWith("connector") || id.startsWith("integration")) record("connector", ch);
        else if (id.startsWith("endpoint")) record("endpoint", ch);
        else if (id.startsWith("vault")) record("vault", ch);
        else if (id.startsWith("stage") || id.startsWith("project")) record("stages", ch);
        else if (id.startsWith("workspace") || id.startsWith("ws")) record("workspace", ch);
        else if (id.startsWith("admin") || id.startsWith("tier") || id.startsWith("node")) record("node", ch);
        else record("workspace", ch);
      }
      return map;
    };

    const setSetupIcon = (hostEl, iconName, style = "solid", size = "sm") => {
      if (!hostEl) return;
      hostEl.replaceChildren();
      const ic = typeof window !== "undefined" && window.__nervIcons?.svg(iconName, { style, size });
      if (ic) hostEl.append(ic);
    };

    const setVerifyBannerState = (state, detailText = "") => {
      reviewVerifyState = state;
      verifyBanner.className = `provision-verify-banner is-${state}`;
      if (state === "running") {
        setSetupIcon(verifyIcon, "arrows-rotate", "regular", "md");
        verifyTitle.textContent = t("setup.review.verify.runningTitle", "구성 사전 검증 중…");
        verifyDesc.textContent = t("setup.review.verify.runningDesc", "경로, 커넥터, 컴패니언 유효성을 자동으로 확인하고 있습니다.");
        dryBtn.disabled = true;
        applyBtn.disabled = true;
      } else if (state === "ok") {
        setSetupIcon(verifyIcon, "circle-check", "solid", "md");
        verifyTitle.textContent = t("setup.review.verify.okTitle", "사전 검증 통과");
        verifyDesc.textContent = detailText || t("setup.review.verify.okDesc", "모든 경로·커넥터·컴패니언 정합성이 확인되었습니다. 바로 적용할 수 있습니다.");
        dryBtn.disabled = false;
        applyBtn.disabled = false;
      } else if (state === "missing") {
        setSetupIcon(verifyIcon, "triangle-exclamation", "solid", "md");
        verifyTitle.textContent = t("setup.review.verify.missingTitle", "필수 항목을 먼저 입력해 주세요");
        verifyDesc.textContent = detailText || t("setup.review.verify.missingDesc", "아래 빨간색으로 표시된 항목의 '수정' 버튼을 눌러 필수 값을 채운 뒤 다시 검증하세요.");
        dryBtn.disabled = false;
        applyBtn.disabled = true;
      } else if (state === "legacy_blocked") {
        setSetupIcon(verifyIcon, "triangle-exclamation", "solid", "md");
        verifyTitle.textContent = t("setup.legacy.blockedTitle", "구 서버 버전 감지 — 신규 릴리즈 정책 저장 불가");
        verifyDesc.textContent = detailText || t("setup.legacy.blockedDesc", "서버가 온보딩 계약 v1(onboarding_version: 1)을 응답하지 않아 신규 릴리즈 정책을 저장할 수 없습니다.");
        dryBtn.disabled = false;
        applyBtn.disabled = true;
      } else {
        setSetupIcon(verifyIcon, "ban", "regular", "md");
        verifyTitle.textContent = t("setup.review.verify.failTitle", "사전 검증에서 확인이 필요한 항목이 있습니다");
        verifyDesc.textContent = detailText || t("setup.review.verify.failDesc", "실패한 항목을 수정한 뒤 '다시 검증'을 눌러 주세요.");
        dryBtn.disabled = false;
        applyBtn.disabled = true;
      }
    };

    const collectPlan = (dryRun) => {
      const isJoinMode = wizard.startMode === "join_cluster";
      const joinInvite = isJoinMode ? String(fields["prov-join-invite"]?.value || "").trim() : "";
      const joinUrl = isJoinMode ? String(fields["prov-join-url"]?.value || "").trim() : "";
      const joinProject = isJoinMode ? String(fields["prov-join-project"]?.value || "").trim() : "";
      const joinZone = isJoinMode ? (String(fields["prov-join-zone"]?.value || "").trim() || "secure") : "secure";
      const joinToken = isJoinMode ? String(fields["prov-join-token"]?.value || "").trim() : "";
      const joinLocalUrl = isJoinMode ? String(fields["prov-join-local-url"]?.value || "").trim() : "";

      const wsId = isJoinMode ? joinProject : String(fields["prov-ws-id"]?.value || "").trim();
      const wsName = isJoinMode ? joinProject : (String(fields["prov-ws-name"]?.value || "").trim() || wsId);
      const wsDesc = isJoinMode ? "" : String(fields["prov-ws-desc"]?.value || "").trim();
      const repos = toggles.enableRepo
        ? collectRepoRows().filter(r => r.id && r.path)
        : [];
      const firstRepoId = repos[0]?.id || "";
      const connProvider = (!isJoinMode && toggles.enableConnector)
        ? (String(fields["prov-conn-provider"]?.value || "github").trim().toLowerCase() || "github")
        : "github";
      const connName = (!isJoinMode && toggles.enableConnector) ? String(fields["prov-conn-name"]?.value || "").trim() : "";
      const connRepo = (!isJoinMode && toggles.enableConnector) ? String(fields["prov-conn-repo"]?.value || "").trim() : "";
      const connAuth = (!isJoinMode && toggles.enableConnector) ? String(fields["prov-conn-auth"]?.value || "").trim() : "";
      const epName = (isInitial && !isJoinMode && toggles.enableEndpoint) ? String(fields["prov-ep-name"]?.value || "").trim() : "";
      const epUrl = (isInitial && !isJoinMode && toggles.enableEndpoint) ? String(fields["prov-ep-url"]?.value || "").trim() : "";
      const vName = (isInitial && !isJoinMode && toggles.enableVault) ? String(fields["prov-vault-name"]?.value || "").trim() : "";
      const vPath = (isInitial && !isJoinMode && toggles.enableVault) ? String(fields["prov-vault-path"]?.value || "").trim() : "";
      const seats = toggles.enableSeat
        ? collectSeatRows()
          .filter(s => s.seat_id)
          .map(s => ({
            seat_id: s.seat_id,
            archetype_id: "code-readwrite",
            zone: "secure",
            delegate: s.delegate || provState.selectedHarness || "codex",
            repo_id: s.repo_id || firstRepoId,
            ...(epName && epUrl ? {endpoint_profile: epName} : {}),
            allowed_namespaces: ["services/**"],
            responsibility: s.responsibility,
            instructions: s.instructions,
          }))
        : [];
      const isGenericStage = capState && capState.stageKind === "generic";
      const stages = (!isJoinMode && toggles.enableStages)
        ? collectStageRows()
          .map(st => normalizeStageSpecV1(st, {target_repo_id: isGenericStage ? "" : firstRepoId, ci_connector: connName}))
          .filter(Boolean)
        : [];

      const rawDraft = {
        onboarding_version: ONBOARDING_API_VERSION,
        dry_run: Boolean(dryRun),
        deployment_tier: isInitial ? (String(fields["prov-tier"]?.value || "").trim() || "hybrid-zones") : "",
        provisioning_harness: String(fields["prov-bootstrap-harness"]?.value || provState.selectedHarness || "").trim(),
        provisioning_model: String(selectedModel || "").trim(),
        admin_username: (isInitial && toggles.enableAdmin) ? String(fields["prov-admin-user"]?.value || "").trim() : "",
        admin_password: (isInitial && toggles.enableAdmin) ? String(fields["prov-admin-pass"]?.value || "") : "",
        ...(isJoinMode ? {
          join_peer: {
            invite_key: joinInvite,
            url: joinUrl,
            node_id: provState.parsedJoinNodeId,
            cert_sha256: provState.parsedJoinCert,
            zone: joinZone,
            project: joinProject,
            pairing_token: joinToken,
            local_url: joinLocalUrl,
            send_handoffs: Boolean(joinSendHandoffsCb ? joinSendHandoffsCb.checked : true),
            publish_seats: (joinPublishSeatsCb?.checked && seats.length > 0) ? seats.map(s => s.seat_id) : [],
          },
        } : {}),
        workspace: {workspace_id: wsId, name: wsName, ...(wsDesc ? {description: wsDesc} : {})},
        repos,
        integrations: (!isJoinMode && connName && connRepo) ? [{
          name: connName,
          provider: connProvider,
          zone: "secure",
          repo: connRepo,
          auth_env: connAuth,
          sync_mode: "envelope_only",
          allow_outbound_push: true,
          auto_pr: true,
        }] : [],
        endpoints: (isInitial && !isJoinMode && epName && epUrl) ? [{
          name: epName,
          zone: "secure",
          base_url: epUrl,
          approved_for_secure: true,
        }] : [],
        vaults: (isInitial && !isJoinMode && vName && vPath) ? [{name: vName, zone: "secure", path: vPath}] : [],
        seats,
        stages,
      };
      const selMods = selectedModulesFromToggles(toggles, featureCatalog, featureOpts);
      const basePayload = buildOnboardingApiPayload(
        rawDraft,
        selMods,
        wizard.mode,
        wizard.startMode || "standalone",
        featureCatalog,
        featureOpts
      );
      if (capApi && capState) {
        return capApi.attachCapabilitiesToApplyPayload(basePayload, {
          serverSupported: Boolean(capState.supported),
          selectedModules: selMods,
          providerChoices: capState.providerChoices,
          stageKind: toggles.enableStages ? capState.stageKind : "",
        });
      }
      return basePayload;
    };

    const renderReviewSummary = () => {
      reviewSummary.replaceChildren();
      const plan = collectPlan(true);
      const isJoinMode = wizard.startMode === "join_cluster";
      const rows = [
        ...(isInitial ? [{
          stepId: "agent",
          label: t("setup.wizard.step.agent", "프로비저닝 에이전트"),
          value: String(fields["prov-bootstrap-harness"]?.value || provState.selectedHarness || "").trim() || t("setup.wizard.missingRequired", "필수 입력 필요"),
          missing: !String(fields["prov-bootstrap-harness"]?.value || provState.selectedHarness || "").trim(),
          selected: true,
        }, {
          stepId: "node",
          label: t("setup.wizard.step.node", "노드 기본"),
          value: `${plan.deployment_tier || "hybrid-zones"}${plan.admin_username ? ` · ${plan.admin_username}` : ""}`,
          missing: false,
          selected: true,
        }] : []),
        ...(isJoinMode ? [{
          stepId: "join_cluster",
          label: t("setup.wizard.step.join_cluster", "클러스터 합류"),
          value: plan.join_peer && (plan.join_peer.url || plan.join_peer.invite_key)
            ? `${plan.join_peer.url || "invite"} (${plan.join_peer.zone || "secure"} / ${plan.join_peer.project || "-"})`
            : t("setup.wizard.missingRequired", "필수 입력 필요"),
          missing: !plan.join_peer || (!plan.join_peer.invite_key && (!plan.join_peer.url || !plan.join_peer.project || !plan.join_peer.pairing_token)),
          selected: true,
        }] : [{
          stepId: "workspace",
          label: t("setup.wizard.step.workspace", "워크스페이스"),
          value: plan.workspace.workspace_id
            ? `${plan.workspace.workspace_id}${plan.workspace.name && plan.workspace.name !== plan.workspace.workspace_id ? ` (${plan.workspace.name})` : ""}`
            : t("setup.wizard.missingRequired", "필수 입력 필요"),
          missing: !plan.workspace.workspace_id,
          selected: true,
        }]),
      ];

      const notIncludedText = t("setup.wizard.notIncludedLater", "미포함 (나중에 설정 가능)");
      const modValueOf = (mod) => {
        const id = mod.id;
        if (id === "repo") {
          if (!Array.isArray(plan.repos) || !plan.repos.length) return t("setup.wizard.missingRequired", "필수 입력 필요");
          return plan.repos.map(r => `${r.id} (${r.path})`).join(", ");
        }
        if (id === "connector") return Array.isArray(plan.integrations) && plan.integrations[0] ? `${plan.integrations[0].name} [${plan.integrations[0].provider}] (${plan.integrations[0].repo})` : t("setup.wizard.missingRequired", "필수 입력 필요");
        if (id === "endpoint") return Array.isArray(plan.endpoints) && plan.endpoints[0] ? `${plan.endpoints[0].name} (${plan.endpoints[0].base_url})` : t("setup.wizard.missingRequired", "필수 입력 필요");
        if (id === "vault") return Array.isArray(plan.vaults) && plan.vaults[0] ? `${plan.vaults[0].name} (${plan.vaults[0].path})` : t("setup.wizard.missingRequired", "필수 입력 필요");
        if (id === "seats") {
          if (!Array.isArray(plan.seats) || !plan.seats.length) return t("setup.wizard.missingRequired", "필수 입력 필요");
          return plan.seats.map(s => `${s.seat_id} (${s.delegate})`).join(", ");
        }
        if (id === "stages") {
          const stRows = collectStageRows();
          const stValid = validateMultiStages(stRows);
          if (capApi && capState) {
            const stageRepoReq = capApi.evaluateStageRepositoryRequirement({
              stagesSelected: true,
              stageKind: capState.stageKind,
              repoSelected: Boolean(toggles.enableRepo),
              newRepos: collectRepoRows(),
              existingRepoIds: capState.existingRepoIds,
              selectedRepoId: stRows.map(s => s.target_repo_id).find(Boolean) || "",
            });
            if (stageRepoReq.blocked) {
              return t("setup.stage.repoBlocker.title", "소프트웨어 배포 스테이지를 저장하려면 연결된 저장소가 필요합니다.");
            }
          }
          if (!stValid.valid || !Array.isArray(plan.stages) || !plan.stages.length) return t("setup.wizard.missingRequired", "필수 입력 필요");
          const kindLabel = capState?.stageKind === "generic"
            ? t("setup.stage.kind.genericShort", "범용")
            : t("setup.stage.kind.softwareShort", "소프트웨어");
          return `[${kindLabel}] ` + plan.stages.map(s => `${s.project_id} (PR:${s.pr_usage} · BM:${s.back_merge_mode}${s.back_merge_mode === "disabled" ? "" : " · " + (s.back_merge_verification === "nerv_ci" ? t("setup.bm.nerv", "NERV 자체 CI 검증") : t("setup.bm.github", "GitHub 브랜치 보호"))})`).join(" → ");
        }
        return t("setup.ext.localPreviewNote", "이 확장 항목은 온보딩 미리보기 전용이며 서버 설정 요청에는 전송되지 않습니다.");
      };
      const modMissingOf = (mod) => {
        const id = mod.id;
        if (id === "repo") return !Array.isArray(plan.repos) || !plan.repos.length;
        if (id === "connector") return !Array.isArray(plan.integrations) || !plan.integrations[0];
        if (id === "endpoint") return !Array.isArray(plan.endpoints) || !plan.endpoints[0];
        if (id === "vault") return !Array.isArray(plan.vaults) || !plan.vaults[0];
        if (id === "seats") return !Array.isArray(plan.seats) || !plan.seats.length;
        if (id === "stages") {
          const stRows = collectStageRows();
          if (capApi && capState) {
            const stageRepoReq = capApi.evaluateStageRepositoryRequirement({
              stagesSelected: true,
              stageKind: capState.stageKind,
              repoSelected: Boolean(toggles.enableRepo),
              newRepos: collectRepoRows(),
              existingRepoIds: capState.existingRepoIds,
              selectedRepoId: stRows.map(s => s.target_repo_id).find(Boolean) || "",
            });
            if (stageRepoReq.blocked) return true;
          }
          return !validateMultiStages(stRows).valid || !Array.isArray(plan.stages) || plan.stages.length === 0;
        }
        return false;
      };

      const visibleMods = getForkModulesForMode(wizard.mode, wizard.startMode || "standalone", featureCatalog, featureOpts);
      for (const mod of visibleMods) {
        const isSel = Boolean(toggles[mod.toggleKey] || toggles[mod.id]);
        rows.push({
          stepId: mod.step_id || mod.id,
          moduleId: mod.id,
          label: t(mod.shortKey || `setup.wizard.step.${mod.id}`, t(mod.titleKey, mod.id)),
          value: isSel ? modValueOf(mod) : notIncludedText,
          missing: isSel && modMissingOf(mod),
          selected: isSel,
        });
      }

      if (capApi && capState && capState.supported) {
        const selMap = selectedModulesFromToggles(toggles, featureCatalog, featureOpts);
        const capEnv = capState.preview || capState.envelope;
        const multiProvs = capApi.resolveMultiProviderCapabilities(capEnv, selMap);
        const missingProvs = capApi.missingExplicitProviders(multiProvs, capState.providerChoices);
        if (multiProvs.length > 0) {
          const chosenSummary = multiProvs
            .map(mp => `${mp.capability}: ${capState.providerChoices[mp.capability] || t("setup.wizard.missingRequired", "필수 입력 필요")}`)
            .join(", ");
          rows.push({
            stepId: "modules",
            moduleId: "modules",
            label: t("setup.cap.provider.title", "제공자 명시 선택"),
            value: chosenSummary,
            missing: missingProvs.length > 0,
            selected: true,
          });
        }
        if (capState.preview && capState.preview.valid === false) {
          const diagTexts = (capState.preview.diagnostics || []).map(d => d.message || d.detail || d.code).filter(Boolean);
          rows.push({
            stepId: "modules",
            moduleId: "modules",
            label: t("setup.cap.previewBlockedLabel", "서버 기능 의존성 판정"),
            value: diagTexts[0] || t("setup.cap.bannerBlocked", "서버 기능 의존성 판정에서 확인이 필요한 항목이 있습니다."),
            missing: true,
            selected: true,
          });
        }
      }

      let hasMissing = false;
      for (const r of rows) {
        if (r.missing) hasMissing = true;
        const item = document.createElement("div");
        const checkInfo = r.selected ? lastReviewCheckMap[r.stepId] : null;
        const hasFail = Boolean(checkInfo && !checkInfo.ok);
        item.className = `provision-review-row${(r.missing || hasFail) ? " is-missing" : ""}${!r.selected ? " is-unselected" : ""}`;
        const info = document.createElement("div");
        const k = document.createElement("strong");
        k.textContent = r.label;
        const v = document.createElement("span");
        v.textContent = r.value;
        info.append(k, v);

        if (r.selected) {
          const checkBadge = document.createElement("span");
          const setBadgeWithIcon = (cls, iconName, style, label) => {
            checkBadge.className = cls;
            const ic = typeof window !== "undefined" && window.__nervIcons?.svg(iconName, { style, size: "xs" });
            if (ic) checkBadge.append(ic, document.createTextNode(" "));
            checkBadge.append(document.createTextNode(label));
          };
          if (r.missing) {
            setBadgeWithIcon("provision-review-check is-fail", "triangle-exclamation", "solid", t("setup.wizard.missingRequired", "필수 입력 필요"));
          } else if (reviewVerifyState === "running") {
            setBadgeWithIcon("provision-review-check is-pending", "arrows-rotate", "regular", t("setup.review.verify.badgePending", "확인 중"));
          } else if (checkInfo && !checkInfo.ok) {
            setBadgeWithIcon("provision-review-check is-fail", "triangle-exclamation", "solid", checkInfo.fails[0] || t("setup.review.verify.badgeFail", "오류"));
          } else if (reviewVerifyState === "ok" || (checkInfo && checkInfo.ok)) {
            setBadgeWithIcon("provision-review-check is-ok", "circle-check", "solid", t("setup.review.verify.badgeOk", "확인됨"));
          }
          if (checkBadge.childNodes.length) info.append(checkBadge);
        }

        const actBtn = document.createElement(r.selected ? "md-text-button" : "md-outlined-button");
        actBtn.type = "button";
        if (r.selected) {
          actBtn.className = "provision-review-edit";
          actBtn.textContent = t("setup.wizard.editStep", "수정");
          actBtn.onclick = () => {
            stepProvisionWizard(wizard, "goto", r.stepId);
            syncWizardView("back");
          };
        } else {
          actBtn.className = "provision-review-add";
          actBtn.textContent = t("setup.wizard.addModule", "추가");
          actBtn.onclick = () => {
            setForkModuleSelected(r.moduleId, true, {stayOnId: r.moduleId});
            stepProvisionWizard(wizard, "goto", r.moduleId);
            syncWizardView("forward");
          };
        }
        item.append(info, actBtn);
        reviewSummary.append(item);
      }
      return {hasMissing};
    };

    const renderStepper = () => {
      stepper.replaceChildren();
      const cur = wizard.steps[wizard.index];
      const coreSteps = wizard.steps.filter(s => s.phase === "core");
      const hubStep = wizard.steps.find(s => s.phase === "fork_hub");
      const forkSteps = wizard.steps.filter(s => s.phase === "fork");
      const joinStep = wizard.steps.find(s => s.phase === "join");
      const newlyAddedId = provState.lastForkToggledId;
      provState.lastForkToggledId = "";

      const navigateToStep = (targetStep) => {
        const targetIdx = wizard.steps.findIndex(s => s.id === targetStep.id);
        if (targetIdx < 0) return;
        const dir = targetIdx >= wizard.index ? "forward" : "back";
        if (targetIdx > wizard.index) {
          for (let i = wizard.index; i < targetIdx; i++) {
            const st = wizard.steps[i];
            if (!checkAndShowStepErrors(st.id)) {
              if (i !== wizard.index) {
                stepProvisionWizard(wizard, "goto", st.id);
                syncWizardView("forward");
                checkAndShowStepErrors(st.id);
              }
              return;
            }
          }
        }
        stepProvisionWizard(wizard, "goto", targetStep.id);
        syncWizardView(dir);
      };

      const makeBtn = (step, idx) => {
        const btn = document.createElement("button");
        btn.type = "button";
        btn.className = "provision-step-btn";
        if (step.phase === "fork_hub") btn.classList.add("is-fork-hub");
        if (step.phase === "fork") btn.classList.add("is-fork-step");
        if (step.phase === "join") btn.classList.add("is-join");
        if (newlyAddedId && step.id === newlyAddedId) btn.classList.add("is-newly-added");
        btn.dataset.stepId = step.id;
        btn.classList.toggle("is-active", step.id === cur?.id);
        btn.classList.toggle("is-done", idx < wizard.index && !wizard.skipped[step.id]);
        btn.setAttribute("aria-current", step.id === cur?.id ? "step" : "false");

        if (step.phase === "core") {
          const num = document.createElement("span");
          num.className = "provision-step-num";
          num.textContent = String(step.coreIndex);
          btn.append(num);
        } else if (step.phase === "fork_hub") {
          const tag = document.createElement("span");
          tag.className = "provision-phase-tag";
          tag.textContent = t("setup.wizard.forkTag", "분기");
          btn.append(tag);
        } else if (step.phase === "fork") {
          const num = document.createElement("span");
          num.className = "provision-step-num";
          num.textContent = `${step.forkIndex}/${step.forkTotal}`;
          btn.append(num);
        } else if (step.phase === "join") {
          const tag = document.createElement("span");
          tag.className = "provision-phase-tag";
          tag.textContent = t("setup.wizard.joinTag", "합류");
          btn.append(tag);
        }

        const lbl = document.createElement("span");
        lbl.className = "provision-step-label";
        lbl.textContent = t(step.shortKey, step.id);
        btn.append(lbl);

        if (step.phase === "fork_hub") {
          const cnt = document.createElement("span");
          cnt.className = `provision-fork-count${newlyAddedId ? " is-popping" : ""}`;
          cnt.textContent = t("setup.wizard.forkCount", "{count}개 선택됨", {count: forkSteps.length});
          btn.append(cnt);
        }

        btn.onclick = () => navigateToStep(step);
        return btn;
      };

      const makeArrow = () => {
        const a = document.createElement("span");
        a.className = "provision-stepper-arrow";
        a.setAttribute("aria-hidden", "true");
        a.textContent = "→";
        return a;
      };

      // Phase 1: Core Sequential Group
      const coreGroup = document.createElement("div");
      coreGroup.className = "provision-stepper-group is-core";
      coreSteps.forEach((st, i) => {
        if (i > 0) {
          const line = document.createElement("span");
          line.className = "provision-stepper-line";
          line.setAttribute("aria-hidden", "true");
          coreGroup.append(line);
        }
        coreGroup.append(makeBtn(st, wizard.steps.findIndex(s => s.id === st.id)));
      });
      stepper.append(coreGroup);

      // Phase 2: Fork Hub
      if (hubStep) {
        stepper.append(makeArrow());
        stepper.append(makeBtn(hubStep, wizard.steps.findIndex(s => s.id === hubStep.id)));
      }

      // Phase 3: Selected Fork Branch Group (only when >= 1 module selected)
      if (forkSteps.length > 0) {
        stepper.append(makeArrow());
        const forkGroup = document.createElement("div");
        forkGroup.className = "provision-stepper-group is-fork-group";
        forkSteps.forEach((st) => {
          forkGroup.append(makeBtn(st, wizard.steps.findIndex(s => s.id === st.id)));
        });
        stepper.append(forkGroup);
      }

      // Phase 4: Join Review
      if (joinStep) {
        stepper.append(makeArrow());
        stepper.append(makeBtn(joinStep, wizard.steps.findIndex(s => s.id === joinStep.id)));
      }
    };

    const executeReviewDryRun = async (seq, abortCtrl = null) => {
      lastReviewCheckMap = Object.create(null);
      checksBox.replaceChildren();
      statusMsg.textContent = "";
      const {hasMissing} = renderReviewSummary();
      if (hasMissing) {
        setVerifyBannerState("missing");
        renderReviewSummary();
        return;
      }
      setVerifyBannerState("running");
      renderReviewSummary();
      await submitPlan(true, seq, abortCtrl);
    };

    const runDryRun$ = () => new rx.Observable(observer => {
      const seq = ++reviewDryRunSeq;
      const abortCtrl = typeof AbortController === "function" ? new AbortController() : null;
      Promise.resolve(executeReviewDryRun(seq, abortCtrl)).then(
        () => { observer.next(true); observer.complete(); },
        err => {
          if (err && err.name === "AbortError") observer.complete();
          else observer.error(err);
        }
      );
      return () => {
        if (abortCtrl && !abortCtrl.signal.aborted) {
          try { abortCtrl.abort(); } catch { /* ignore */ }
        }
      };
    });

    if (rx && dryRunTrigger$ && dryRunImmediate$ && wizardDestroy$ && typeof rx.switchMap === "function") {
      rx.merge(
        dryRunTrigger$.pipe(rx.debounceTime(300)),
        dryRunImmediate$
      )
        .pipe(
          rx.switchMap(() => rx.defer(() => runDryRun$()).pipe(rx.catchError(() => rx.EMPTY))),
          rx.takeUntil(wizardDestroy$)
        )
        .subscribe();

      if (body && typeof rx.fromEvent === "function") {
        rx.merge(rx.fromEvent(body, "input"), rx.fromEvent(body, "change"))
          .pipe(rx.takeUntil(wizardDestroy$))
          .subscribe(() => {
            const cur = wizard.steps[wizard.index];
            if (cur && cur.id === "review") {
              dryRunTrigger$.next();
            }
          });
      }
    }

    const runAutoReviewDryRun = async () => {
      if (rx && dryRunImmediate$ && wizardDestroy$ && !wizardDestroy$.closed) {
        dryRunImmediate$.next();
        return;
      }
      const seq = ++reviewDryRunSeq;
      await executeReviewDryRun(seq, null);
    };

    const syncWizardView = (direction = "none") => {
      const cur = wizard.steps[wizard.index];
      const total = wizard.steps.length;
      const isLast = wizard.index >= total - 1;
      const forkCount = wizard.steps.filter(s => s.phase === "fork").length;

      stepPill.textContent = t("setup.wizard.stepCounter", "단계 {step} / {total}", {step: wizard.index + 1, total});
      footerMeta.textContent = `${wizard.index + 1} / ${total} · ${t(cur.shortKey, cur.id)}`;
      modulesSummary.textContent = forkCount > 0
        ? t("setup.modules.selectedSummary", "{count}개 모듈 선택됨 — 선택한 항목만 순서대로 입력합니다.", {count: forkCount})
        : t("setup.modules.noneSelected", "선택된 추가 기능 없음 — 바로 최종 검토로 이동해 워크스페이스를 생성합니다.");

      const activeModeMods = getForkModulesForMode(wizard.mode, wizard.startMode || "standalone", featureCatalog, featureOpts);
      const activeModIds = new Set(activeModeMods.map(m => m.id));
      const activeGroupIds = new Set(activeModeMods.map(m => m.group));
      for (const modId of Object.keys(moduleCardControls)) {
        const ctrl = moduleCardControls[modId];
        if (ctrl?.card) {
          ctrl.card.hidden = !activeModIds.has(modId);
        }
      }
      if (moduleGroupSections) {
        for (const grpId of Object.keys(moduleGroupSections)) {
          const grpEl = moduleGroupSections[grpId];
          if (grpEl) grpEl.hidden = !activeGroupIds.has(grpId);
        }
      }

      renderStepper();

      if (wsModeBlock) {
        wsModeBlock.hidden = cur.id !== "workspace" && cur.id !== "join_cluster";
      }

      for (const id of Object.keys(stepCards)) {
        const card = stepCards[id];
        card.classList.remove("is-entering-forward", "is-entering-back", "is-entering-drop");
        card.hidden = id !== cur.id;
      }
      if (stepCards[cur.id] && direction !== "none") {
        const cls = direction === "back"
          ? "is-entering-back"
          : (direction === "drop" ? "is-entering-drop" : "is-entering-forward");
        stepCards[cur.id].classList.add(cls);
      }
      wizard.steps.forEach((st, idx) => {
        const headInfo = stepHeadings[st.id];
        if (headInfo) {
          headInfo.el.textContent = `${idx + 1}. ${t(headInfo.titleKey, headInfo.fallback)}`;
        }
        const whatEl = stepWhatEls[st.id];
        if (whatEl && st.whatKey) {
          whatEl.textContent = t(st.whatKey, "");
        }
        const badge = stepPhaseBadges[st.id];
        if (badge) {
          if (st.phase === "fork") {
            badge.hidden = false;
            badge.textContent = t("setup.wizard.forkProgressBadge", "선택 분기 {index} / {total}", {index: st.forkIndex, total: st.forkTotal});
          } else if (st.phase === "fork_hub") {
            badge.hidden = false;
            badge.textContent = t("setup.wizard.forkHubBadge", "추가 기능 분기 허브");
          } else if (st.phase === "join") {
            badge.hidden = false;
            badge.textContent = t("setup.wizard.joinBadge", "최종 합류");
          } else {
            badge.hidden = true;
          }
        }
      });

      prevBtn.disabled = wizard.index === 0;
      skipBtn.hidden = cur.phase !== "fork" || isLast;
      nextBtn.hidden = isLast;
      syncContextAside(cur);
      dryBtn.hidden = !isLast;
      applyBtn.hidden = !isLast;
      applyBtn.textContent = wizard.startMode === "join_cluster"
        ? t("setup.applyJoinBtn", "원격 클러스터 합류 및 적용")
        : (isInitial
          ? t("setup.applyInitialBtn", "구성 적용 및 NERV 시작")
          : t("setup.applyWorkspaceBtn", "워크스페이스 일괄 생성"));
      if (cur.id === "modules" && typeof renderCapabilityGuidance === "function") {
        renderCapabilityGuidance();
      }
      if (cur.id === "stages" && typeof syncStageCapabilityUI === "function") {
        syncStageCapabilityUI();
      }
      if (isLast) {
        runAutoReviewDryRun();
      }
      body.scrollTop = 0;
    };

    // --- NERV UI Guide (showGuideOverlay) Spotlight Tour ---
    const runProvisionGuideTour = async (scope = "all", targetStepId = "") => {
      if (tourRunning || typeof showGuideOverlay !== "function") return;
      const curStep = wizard.steps[wizard.index];
      const items = buildProvisionGuideTourSteps(wizard.mode, scope, targetStepId || curStep?.id, {...toggles, __startMode: wizard.startMode});
      if (!items.length) return;
      tourRunning = true;
      try {
        for (let i = 0; i < items.length; i++) {
          if (!overlay.isConnected) break;
          const item = items[i];
          if (wizard.steps[wizard.index]?.id !== item.stepId) {
            stepProvisionWizard(wizard, "goto", item.stepId);
            syncWizardView();
          }
          const el = overlay.querySelector(item.selector);
          if (!el) continue;
          const outcome = await showGuideOverlay(el, {
            style: "spotlight",
            overview: Boolean(item.overview),
            stepIndex: i + 1,
            stepTotal: items.length,
            message: t(item.msgKey, item.msgKey),
          });
          if (outcome === "cancel") break;
        }
      } finally {
        tourRunning = false;
      }
    };

    allHelpBtn.onclick = () => runProvisionGuideTour("all", wizard.steps[wizard.index]?.id);

    const applyDraftToForm = (draft) => {
      if (!draft) return;
      if (draft.workspace) {
        if (draft.workspace.workspace_id) fields["prov-ws-id"].value = draft.workspace.workspace_id;
        if (draft.workspace.name) fields["prov-ws-name"].value = draft.workspace.name;
        if (draft.workspace.description && fields["prov-ws-desc"]) fields["prov-ws-desc"].value = draft.workspace.description;
      }
      if (Array.isArray(draft.repos) && draft.repos.length > 0) {
        setForkModuleSelected("repo", true, {skipSync: true});
        while (repoEntries.length > 1) {
          const extra = repoEntries.pop();
          extra?.row?.remove();
        }
        draft.repos.forEach((r, idx) => {
          if (idx === 0 && repoEntries[0]) {
            repoEntries[0].idField.value = r.id || "";
            repoEntries[0].pathField.value = r.path || "";
          } else {
            addRepoRow({id: r.id || "", path: r.path || ""}, false);
          }
        });
        reindexRepoRows();
      }
      if (Array.isArray(draft.integrations) && draft.integrations[0]) {
        setForkModuleSelected("connector", true, {skipSync: true});
        if (draft.integrations[0].provider && fields["prov-conn-provider"]) {
          fields["prov-conn-provider"].value = String(draft.integrations[0].provider).toLowerCase();
        }
        fields["prov-conn-name"].value = draft.integrations[0].name || "";
        fields["prov-conn-repo"].value = draft.integrations[0].repo || "";
        fields["prov-conn-auth"].value = draft.integrations[0].auth_env || "GITHUB_TOKEN";
      }
      if (isInitial && Array.isArray(draft.endpoints) && draft.endpoints[0] && fields["prov-ep-name"]) {
        setForkModuleSelected("endpoint", true, {skipSync: true});
        fields["prov-ep-name"].value = draft.endpoints[0].name || "";
        fields["prov-ep-url"].value = draft.endpoints[0].base_url || "";
      }
      if (isInitial && Array.isArray(draft.vaults) && draft.vaults[0] && fields["prov-vault-name"]) {
        setForkModuleSelected("vault", true, {skipSync: true});
        fields["prov-vault-name"].value = draft.vaults[0].name || "";
        fields["prov-vault-path"].value = draft.vaults[0].path || "";
      }
      if (Array.isArray(draft.seats) && draft.seats.length > 0) {
        setForkModuleSelected("seats", true, {skipSync: true});
        while (seatEntries.length > 1) {
          const extra = seatEntries.pop();
          extra?.row?.remove();
        }
        draft.seats.forEach((s, idx) => {
          if (idx === 0 && seatEntries[0]) {
            seatEntries[0].idField.value = s.seat_id || "";
            if (s.delegate) seatEntries[0].delegateField.value = s.delegate;
            if (s.repo_id) seatEntries[0].repoField.value = s.repo_id;
            seatEntries[0].respField.value = s.responsibility || "";
            seatEntries[0].instField.value = s.instructions || "";
          } else {
            addSeatRow({
              seat_id: s.seat_id || "",
              delegate: s.delegate || provState.selectedHarness || "codex",
              repo_id: s.repo_id || "",
              responsibility: s.responsibility || "",
              instructions: s.instructions || "",
            }, false);
          }
        });
        reindexSeatRows();
        syncSeatRepoOptions();
      }
      if (Array.isArray(draft.stages) && draft.stages.length > 0) {
        setForkModuleSelected("stages", true, {skipSync: true});
        while (stageEntries.length > 0) {
          const old = stageEntries.pop();
          old?.row?.remove();
        }
        draft.stages.forEach((st) => {
          addStageRow(st || {}, false);
        });
        reindexStageRows();
      }
      syncProvisionWizardSteps(wizard, selectedModulesFromToggles(toggles, featureCatalog, featureOpts));
      syncWizardView();
    };

    // Bridge for nerv_ui_guide(type: "fill") so agent-driven fills automatically include fork modules and switch steps.
    window.__nervProvisionBridge = {
      prepareForSelector: (selector) => {
        const info = resolveProvisionModuleForSelector(selector, featureCatalog, featureOpts);
        if (!info.stepId) return;
        if (info.moduleId && info.autoEnable) {
          const mod = getForkModulesForMode(wizard.mode, wizard.startMode || "standalone", featureCatalog, featureOpts).find(m => m.id === info.moduleId);
          if (mod && !toggles[mod.toggleKey]) {
            setForkModuleSelected(info.moduleId, true, {stayOnId: info.stepId});
          }
        }
        if (selector.startsWith("#prov-admin-") && toggleControls.enableAdmin) {
          toggleControls.enableAdmin.applyToggle(true);
        }
        if (wizard.steps[wizard.index]?.id !== info.stepId) {
          stepProvisionWizard(wizard, "goto", info.stepId);
          syncWizardView("forward");
        }
      },
      afterFill: () => {
        syncProvisionWizardSteps(wizard, selectedModulesFromToggles(toggles, featureCatalog, featureOpts));
        syncWizardView();
      },
    };

    const renderChecks = (checks, workspaceMeta = null) => {
      checksBox.replaceChildren();
      (checks || []).forEach((ch, idx) => {
        const row = document.createElement("div");
        row.className = `provision-check-row is-staggered ${ch.ok ? "is-ok" : "is-fail"}`;
        row.style.animationDelay = `${Math.min(idx, 12) * 40}ms`;
        const rowIcon = typeof window !== "undefined" && window.__nervIcons?.svg(ch.ok ? "circle-check" : "triangle-exclamation", { style: "solid", size: "xs" });
        if (rowIcon) row.append(rowIcon, document.createTextNode(" "));
        row.append(document.createTextNode(`${ch.id}: ${ch.detail || ""}`));
        checksBox.append(row);
      });
      if (workspaceMeta && workspaceMeta.workspace_id) {
        const box = document.createElement("div");
        box.className = "provision-join-meta-preview";
        const head = document.createElement("div");
        head.className = "provision-join-meta-head";
        const title = document.createElement("strong");
        title.textContent = `${workspaceMeta.name || workspaceMeta.workspace_id} (${workspaceMeta.workspace_id})`;
        const badge = document.createElement("span");
        badge.className = "sync-scope-badge is-shared";
        badge.textContent = t("shell.cluster.scopeShared", "클러스터 공유");
        head.append(title, badge);
        box.append(head);
        if (workspaceMeta.description) {
          const desc = document.createElement("p");
          desc.className = "panel-sub";
          desc.textContent = workspaceMeta.description;
          box.append(desc);
        }
        const hints = Array.isArray(workspaceMeta.repo_hints) ? workspaceMeta.repo_hints : [];
        const stages = Array.isArray(workspaceMeta.stages) ? workspaceMeta.stages : [];
        const metaLine = document.createElement("div");
        metaLine.className = "provision-join-meta-summary";
        const parts = [];
        if (hints.length) {
          parts.push(t("setup.joinMetaRepos", "저장소 힌트 {count}개", {count: hints.length}) + ": " + hints.map(h => h.remote_url ? `${h.repo_id} (${h.remote_url})` : h.repo_id).join(", "));
        }
        if (stages.length) {
          parts.push(t("setup.joinMetaStages", "배포 스테이지 {count}개", {count: stages.length}) + ": " + stages.map(s => s.name || s.project_id).join(" → "));
        }
        if (parts.length) {
          metaLine.textContent = parts.join(" · ");
          box.append(metaLine);
        }
        checksBox.append(box);
      }
    };

    const formatProvisionRequestError = (err) => {
      const status = Number(err?.status || err?.statusCode || 0);
      const msg = String(err?.message || err || "");
      if (status === 403 || /\b403\b/.test(msg)) {
        return t("setup.err.forbidden", "권한이 부족합니다 (HTTP 403). 보안 구역 관리자 권한을 확인한 뒤 다시 시도하세요.");
      }
      if (status === 429 || /\b429\b/.test(msg)) {
        return t("setup.err.rateLimited", "요청 한도를 초과했습니다 (HTTP 429). 잠시 후 '다시 검증'을 눌러 재시도해 주세요.");
      }
      return msg;
    };

    const jumpToDiagnosticField = (fieldPath) => {
      const target = resolveDiagnosticFieldTarget(fieldPath);
      if (!target.stepId) return;
      stepProvisionWizard(wizard, "goto", target.stepId);
      syncWizardView("back");
      if (target.openAdvancedIndex >= 0 && stageEntries[target.openAdvancedIndex]?.advDetails) {
        stageEntries[target.openAdvancedIndex].advDetails.open = true;
      }
      if (target.fieldId && fields[target.fieldId]) {
        fields[target.fieldId].focus?.();
      }
    };

    const renderReadinessPanel = (res, isLegacyServer) => {
      if (!readinessBox) return {legacyBlocked: false};
      readinessBox.replaceChildren();
      const hasV1Stages = wizard.startMode !== "join_cluster" && toggles.enableStages;

      if (isLegacyServer) {
        readinessBox.hidden = false;
        const card = document.createElement("div");
        card.className = `provision-readiness-card ${hasV1Stages ? "is-blocked is-legacy-blocked" : "is-unknown is-legacy-notice"}`;
        const title = document.createElement("strong");
        title.textContent = hasV1Stages
          ? t("setup.legacy.blockedTitle", "구 서버 버전 감지 — 신규 릴리즈 정책 저장 불가")
          : t("setup.legacy.noticeTitle", "구 서버 호환 모드");
        const desc = document.createElement("p");
        desc.textContent = hasV1Stages
          ? t("setup.legacy.blockedDesc", "서버가 온보딩 계약 v1(onboarding_version: 1)을 응답하지 않아 PR·역병합 등 신규 릴리즈 정책을 안전하게 저장할 수 없습니다.")
          : t("setup.legacy.noticeDesc", "서버가 onboarding_version: 1을 반환하지 않아 릴리즈 준비 상태 진단을 생략합니다.");
        card.append(title, desc);
        readinessBox.append(card);
        return {legacyBlocked: hasV1Stages};
      }

      const rawReadiness = String(res?.readiness || (hasV1Stages ? "unknown" : "not_applicable")).trim().toLowerCase();
      const readiness = ["ready", "blocked", "unknown", "not_applicable"].includes(rawReadiness) ? rawReadiness : "unknown";
      const stageResults = Array.isArray(res?.stage_results) ? res.stage_results : [];
      if (typeof updateStageRunnersReadOnly === "function") {
        updateStageRunnersReadOnly(stageResults);
      }

      readinessBox.hidden = false;
      const card = document.createElement("div");
      card.className = `provision-readiness-card is-${readiness}`;
      card.dataset.readiness = readiness;

      const head = document.createElement("div");
      head.className = "provision-readiness-head";
      const headCopy = document.createElement("div");
      headCopy.className = "provision-readiness-copy";
      const title = document.createElement("strong");
      title.textContent = t(`setup.readiness.${readiness}.title`, readiness);
      const desc = document.createElement("span");
      desc.textContent = t(`setup.readiness.${readiness}.desc`, "");
      headCopy.append(title, desc);

      const recheckBtn = document.createElement("md-outlined-button");
      recheckBtn.id = "provision-readiness-recheck-btn";
      recheckBtn.type = "button";
      recheckBtn.textContent = t("setup.readiness.recheckBtn", "준비 상태 다시 검사");
      recheckBtn.onclick = () => runAutoReviewDryRun();
      head.append(headCopy, recheckBtn);
      card.append(head);

      if (stageResults.length > 0) {
        const list = document.createElement("div");
        list.className = "provision-stage-results";
        for (const sr of stageResults) {
          const srEl = document.createElement("div");
          const srState = String(sr?.readiness || "unknown").toLowerCase();
          srEl.className = `provision-stage-result is-${srState}`;
          srEl.dataset.projectId = String(sr?.project_id || "");

          const srHead = document.createElement("div");
          srHead.className = "provision-stage-result-head";
          const srName = document.createElement("strong");
          srName.textContent = String(sr?.project_id || "-");
          const srBadge = document.createElement("span");
          srBadge.className = `provision-readiness-badge is-${srState}`;
          srBadge.textContent = srState;
          srHead.append(srName, srBadge);
          srEl.append(srHead);

          const runnersRow = document.createElement("div");
          runnersRow.className = "provision-stage-runners-readonly";
          const runnerIds = Array.isArray(sr?.approved_runner_ids) ? sr.approved_runner_ids : [];
          runnersRow.textContent = runnerIds.length > 0
            ? `${t("setup.diag.approvedRunnersLabel", "승인된 검증 러너 (조회 전용)")}: ${runnerIds.join(", ")}`
            : t("setup.diag.approvedRunnersEmpty", "승인된 검증 러너 없음 (운영자 승인 설정 전용 · 조회 전용)");
          srEl.append(runnersRow);

          const diags = Array.isArray(sr?.diagnostics) ? sr.diagnostics : [];
          if (diags.length > 0) {
            const diagList = document.createElement("div");
            diagList.className = "provision-diag-list";
            for (const d of diags) {
              const cls = classifyProvisionDiagnostic(d);
              const dRow = document.createElement("div");
              dRow.className = `provision-diag-item is-${cls.statusKind}`;
              dRow.dataset.diagCode = cls.code;
              dRow.dataset.diagStatus = cls.statusKind;

              const dTop = document.createElement("div");
              dTop.className = "provision-diag-top";
              const stPill = document.createElement("span");
              stPill.className = `provision-diag-pill is-${cls.statusKind}`;
              stPill.textContent = t(`setup.diag.status.${cls.statusKind}`, cls.statusKind);
              const codeEl = document.createElement("code");
              codeEl.className = "provision-diag-code";
              codeEl.textContent = cls.code || "unknown";
              dTop.append(stPill, codeEl);
              if (d?.field) {
                const fieldEl = document.createElement("code");
                fieldEl.className = "provision-diag-field";
                fieldEl.textContent = String(d.field);
                dTop.append(fieldEl);
              }
              dRow.append(dTop);

              if (d?.detail) {
                const det = document.createElement("p");
                det.className = "provision-diag-detail";
                det.textContent = String(d.detail);
                dRow.append(det);
              }

              const nextAct = document.createElement("p");
              nextAct.className = "provision-diag-action";
              nextAct.textContent = t(cls.actionKey, "");
              dRow.append(nextAct);

              const target = resolveDiagnosticFieldTarget(d?.field || "");
              if (target.stepId) {
                const gotoBtn = document.createElement("md-text-button");
                gotoBtn.type = "button";
                gotoBtn.className = "provision-diag-goto";
                gotoBtn.textContent = t("setup.diag.gotoField", "해당 단계로 이동");
                gotoBtn.onclick = () => jumpToDiagnosticField(d.field);
                dRow.append(gotoBtn);
              }
              diagList.append(dRow);
            }
            srEl.append(diagList);
          }
          list.append(srEl);
        }
        card.append(list);
      }
      readinessBox.append(card);
      return {legacyBlocked: false};
    };

    const submitPlan = async (dryRun, seq = reviewDryRunSeq, abortCtrl = null) => {
      statusMsg.textContent = "";
      try {
        const endpoint = isInitial ? "/api/setup/apply" : "/api/workspaces/provision";
        const payload = collectPlan(dryRun);
        const fetchOpts = {
          method: "POST",
          headers: {"Content-Type": "application/json"},
          body: JSON.stringify(payload),
        };
        if (abortCtrl) fetchOpts.signal = abortCtrl.signal;
        const res = await setupFetch(endpoint, fetchOpts);
        if (dryRun && (seq !== reviewDryRunSeq || (abortCtrl && abortCtrl.signal.aborted))) return;
        const isLegacyServer = Number(res?.onboarding_version) !== ONBOARDING_API_VERSION;
        renderChecks(res.checks || [], res.workspace_meta || null);
        if (dryRun) {
          const evalRes = evaluateOnboardingDryRunResponse(res, payload);
          lastReviewCheckMap = mapChecksToSteps(res.checks || []);
          const {legacyBlocked} = renderReadinessPanel(res, isLegacyServer);
          if (legacyBlocked || evalRes.legacyBlocked) {
            setVerifyBannerState("legacy_blocked");
          } else {
            setVerifyBannerState(res.valid ? "ok" : "fail");
          }
          renderReviewSummary();
          return;
        }
        if (isLegacyServer && wizard.startMode !== "join_cluster" && toggles.enableStages) {
          renderReadinessPanel(res, true);
          setVerifyBannerState("legacy_blocked");
          return;
        }
        if (isInitial && res.session_token) {
          token = res.session_token;
          activeSetupToken = "";
        }
        if (res.workspace_id) {
          workspaceID = res.workspace_id;
          saveWorkspaceID(workspaceID);
        }
        if (typeof hideGuideOverlay === "function") hideGuideOverlay();
        cleanupWizardRx();
        deactivateSetupDockBridge();
        if (window.__nervProvisionBridge) window.__nervProvisionBridge = null;
        showToast(t("setup.appliedToast", "워크스페이스 프로비저닝을 완료했습니다 ({id}).", {id: res.workspace_id || ""}));
        overlay.remove();
        document.body.classList.remove("provision-open");
        if (typeof syncOnboardingLayout === "function") syncOnboardingLayout(appPath());
        if (typeof opts.onComplete === "function") {
          opts.onComplete(res);
        } else if (isInitial) {
          $("login").hidden = true;
          await enter("secure");
          go("/cases");
        } else {
          await enter(zone || "secure");
          go("/cases");
        }
      } catch (err) {
        if (err && err.name === "AbortError") return;
        const friendlyMsg = formatProvisionRequestError(err);
        if (dryRun) {
          if (seq !== reviewDryRunSeq || (abortCtrl && abortCtrl.signal.aborted)) return;
          if (readinessBox) {
            readinessBox.replaceChildren();
            readinessBox.hidden = true;
          }
          setVerifyBannerState("fail", friendlyMsg);
          renderReviewSummary();
        } else {
          statusMsg.textContent = friendlyMsg;
        }
      }
    };

    dryBtn.onclick = () => runAutoReviewDryRun();
    applyBtn.onclick = () => submitPlan(false);

    const loadDiscovery = async () => {
      try {
        const disc = await setupFetch("/api/setup/discover");
        provState.discoveredHarnesses = Array.isArray(disc?.harnesses) ? disc.harnesses : [];
        const savedHarness = String(disc?.provisioning_agent?.provisioning_harness || "").trim();
        selectedModel = String(disc?.provisioning_agent?.provisioning_model || "").trim();
        provState.selectedHarness = savedHarness || disc.recommended_harness || "";
        syncAllHarnessSelects();
        if (provState.selectedHarness && fields["prov-bootstrap-harness"]) {
          fields["prov-bootstrap-harness"].value = provState.selectedHarness;
        }
        if (provState.selectedHarness && seatEntries[0]?.delegateField) {
          seatEntries[0].delegateField.value = provState.selectedHarness;
        }
        if (!isInitial && provState.selectedHarness) {
          const existingSeats = Array.isArray(disc?.existing_seats) ? disc.existing_seats : [];
          if (savedHarness || existingSeats.length === 0) {
            activateSetupDockBridge("workspace");
          }
        }
        if (harnessBadges) {
          harnessBadges.replaceChildren();
          for (const h of provState.discoveredHarnesses) {
            const badge = document.createElement("button");
            badge.type = "button";
            badge.className = `provision-harness-badge ${h.installed ? "is-installed" : ""}`;
            const hIcon = typeof window !== "undefined" && window.__nervIcons?.svg(h.installed ? "circle-check" : "clock", { style: h.installed ? "solid" : "regular", size: "xs" });
            if (hIcon) badge.append(hIcon, document.createTextNode(" "));
            badge.append(document.createTextNode(h.name));
            badge.onclick = () => {
              provState.selectedHarness = h.name;
              if (fields["prov-bootstrap-harness"]) {
                fields["prov-bootstrap-harness"].value = h.name;
                clearFieldError("prov-bootstrap-harness");
              }
              if (seatEntries[0]?.delegateField) seatEntries[0].delegateField.value = h.name;
            };
            harnessBadges.append(badge);
          }
        }
      } catch { /* ignore discovery error on unauthenticated state */ }
      if (typeof loadServerCapabilities === "function") {
        await loadServerCapabilities();
      }
    };

    syncWizardView();
    document.body.append(overlay);
    document.body.classList.add("provision-open");
    if (typeof syncOnboardingLayout === "function") {
      syncOnboardingLayout(isInitial ? "/setup" : "/workspaces/new");
    }
    if (!isInitial || activeSetupToken) {
      loadDiscovery();
    }
    return { activateSetupDockBridge, syncWizardView, runProvisionGuideTour, loadDiscovery };
  }

  // --- First-Provisioning System Overview & Onboarding View (/onboarding, CASE-NERV-339 / CASE-NERV-1203) ---
  function buildOnboardingChecklist(status = {}, opts = {}) {
    const st = status || {};
    const reposCount = Number(st.repos_count || 0);
    const seatsCount = Number(st.seats_count || 0);
    const connsCount = Number(st.connectors_count || 0);
    const wsCount = Number(st.workspaces_count || 0);
    const doctorChecked = typeof opts.doctorOk === "boolean";
    const doctorOk = opts.doctorOk === true;
    const doctorState = !doctorChecked ? "unknown" : (doctorOk ? "done" : "todo");
    return [
      {
        id: "doctor",
        required: true,
        done: doctorChecked && doctorOk,
        state: doctorState,
        titleKey: "onboarding.check.doctor.title",
        descKey: doctorChecked ? "onboarding.check.doctor.desc" : "onboarding.check.doctor.unknownDesc",
        actionKey: "onboarding.check.doctor.action",
        path: "/settings",
      },
      {
        id: "repos",
        required: true,
        done: reposCount > 0,
        state: reposCount > 0 ? "done" : "todo",
        count: reposCount,
        titleKey: "onboarding.check.repos.title",
        descKey: "onboarding.check.repos.desc",
        actionKey: "onboarding.check.repos.action",
        path: "/settings",
      },
      {
        id: "seats",
        required: true,
        done: seatsCount > 0,
        state: seatsCount > 0 ? "done" : "todo",
        count: seatsCount,
        titleKey: "onboarding.check.seats.title",
        descKey: "onboarding.check.seats.desc",
        actionKey: "onboarding.check.seats.action",
        path: "/companions",
      },
      {
        id: "workspaces",
        required: false,
        done: wsCount > 0,
        state: wsCount > 0 ? "done" : "todo",
        count: wsCount,
        titleKey: "onboarding.check.workspaces.title",
        descKey: "onboarding.check.workspaces.desc",
        actionKey: "onboarding.check.workspaces.action",
        path: "/workspaces/new",
      },
      {
        id: "connectors",
        required: false,
        done: connsCount > 0,
        state: connsCount > 0 ? "done" : "todo",
        count: connsCount,
        titleKey: "onboarding.check.connectors.title",
        descKey: "onboarding.check.connectors.desc",
        actionKey: "onboarding.check.connectors.action",
        path: "/settings",
      },
    ];
  }

  async function renderOnboardingView(container, initialStatus, opts = {}) {
    if (!container) return;
    const canAdmin = Boolean(opts.manager && opts.zone === "secure");
    let liveStatus = {...(initialStatus || {})};
    let doctorOk;

    if (canAdmin) {
      try {
        const settingsData = await request("/api/settings?zone=secure");
        if (settingsData && typeof settingsData === "object") {
          const reposMap = settingsData.repos || settingsData.config?.repos || {};
          const connsMap = settingsData.integrations || settingsData.config?.integrations || {};
          const wsMap = settingsData.workspaces || settingsData.config?.workspaces || {};
          if (Object.keys(reposMap).length > Number(liveStatus.repos_count || 0)) {
            liveStatus.repos_count = Object.keys(reposMap).length;
          }
          if (Object.keys(connsMap).length > Number(liveStatus.connectors_count || 0)) {
            liveStatus.connectors_count = Object.keys(connsMap).length;
          }
          if (Object.keys(wsMap).length > Number(liveStatus.workspaces_count || 0)) {
            liveStatus.workspaces_count = Object.keys(wsMap).length;
          }
          const checks = settingsData.doctor?.checks || settingsData.checks;
          if (Array.isArray(checks) && checks.length > 0) {
            doctorOk = checks.every(c => c.ok !== false && c.status !== "fail" && c.status !== "error");
          }
        }
      } catch { /* graceful fallback to /api/menus onboarding status */ }
    }

    const checklist = buildOnboardingChecklist(liveStatus, {doctorOk});
    const requiredItems = checklist.filter(i => i.required);
    const doneRequired = requiredItems.filter(i => i.done).length;
    const allReady = doneRequired === requiredItems.length;

    container.replaceChildren();
    const pageEl = document.createElement("div");
    pageEl.id = "onboarding-page";
    pageEl.className = "onboarding-page";

    // 1. Hero Section
    const hero = document.createElement("section");
    hero.className = "onboarding-hero";
    const heroTop = document.createElement("div");
    heroTop.className = "onboarding-hero-copy";
    const badge = document.createElement("span");
    badge.className = `onboarding-status-badge ${allReady ? "is-ready" : "is-pending"}`;
    badge.textContent = allReady
      ? t("onboarding.badge.ready", "초기 설정 완료")
      : t("onboarding.badge.pending", "초기 프로비저닝 안내");
    const h2 = document.createElement("h2");
    h2.textContent = t("onboarding.hero.title", "NERV 운영 콘솔에 오신 것을 환영합니다");
    const lead = document.createElement("p");
    lead.className = "onboarding-lead";
    lead.textContent = t("onboarding.hero.lead", "NERV는 격리된 작업트리와 운영자 승인 관문을 중심으로 코딩 에이전트 팀이 이슈 분석부터 PR 생성, 릴리즈 검증까지 안전하게 협업하도록 제어하는 에이전트 오케스트레이션 콘솔입니다.");
    heroTop.append(badge, h2, lead);

    const heroActions = document.createElement("div");
    heroActions.className = "onboarding-hero-actions";
    const defaultTarget = (opts.menus && opts.menus[0]?.path) || "/cases";
    if (canAdmin) {
      const wizardBtn = document.createElement("md-filled-button");
      wizardBtn.id = "onboarding-start-provision-btn";
      wizardBtn.type = "button";
      wizardBtn.textContent = t("onboarding.action.openWizard", "대화형 워크스페이스 프로비저닝");
      wizardBtn.onclick = () => opts.onNavigate?.("/workspaces/new");
      heroActions.append(wizardBtn);
    }
    const enterBtn = document.createElement("md-outlined-button");
    enterBtn.id = "onboarding-dismiss-btn";
    enterBtn.type = "button";
    enterBtn.textContent = allReady
      ? t("onboarding.action.enterConsole", "운영 콘솔 시작하기")
      : t("onboarding.action.skip", "건너뛰고 콘솔로 이동");
    enterBtn.onclick = () => opts.onDismiss?.();
    heroActions.append(enterBtn);
    hero.append(heroTop, heroActions);
    pageEl.append(hero);

    // 2. Core Workflow Overview (5 pillars)
    const wfSec = document.createElement("section");
    wfSec.className = "onboarding-section";
    const wfHead = document.createElement("h3");
    wfHead.textContent = t("onboarding.workflow.title", "NERV 핵심 운영 워크플로우");
    const wfGrid = document.createElement("div");
    wfGrid.className = "onboarding-workflow-grid";
    const wfSteps = [
      {num: "1", titleKey: "onboarding.workflow.s1.title", descKey: "onboarding.workflow.s1.desc"},
      {num: "2", titleKey: "onboarding.workflow.s2.title", descKey: "onboarding.workflow.s2.desc"},
      {num: "3", titleKey: "onboarding.workflow.s3.title", descKey: "onboarding.workflow.s3.desc"},
      {num: "4", titleKey: "onboarding.workflow.s4.title", descKey: "onboarding.workflow.s4.desc"},
      {num: "5", titleKey: "onboarding.workflow.s5.title", descKey: "onboarding.workflow.s5.desc"},
    ];
    for (const s of wfSteps) {
      const card = document.createElement("article");
      card.className = "onboarding-workflow-card";
      const n = document.createElement("span");
      n.className = "onboarding-wf-num";
      n.textContent = s.num;
      const st = document.createElement("h4");
      st.textContent = t(s.titleKey, s.titleKey);
      const sd = document.createElement("p");
      sd.textContent = t(s.descKey, s.descKey);
      card.append(n, st, sd);
      wfGrid.append(card);
    }
    wfSec.append(wfHead, wfGrid);
    pageEl.append(wfSec);

    // 3. Security Zones & Operator Approval Boundary
    const zoneSec = document.createElement("section");
    zoneSec.className = "onboarding-section";
    const zoneHead = document.createElement("h3");
    zoneHead.textContent = t("onboarding.zones.title", "보안 구역과 운영자 승인 경계");
    const zoneGrid = document.createElement("div");
    zoneGrid.className = "onboarding-zone-grid";
    for (const zItem of [
      {id: "secure", badge: "SECURE", titleKey: "onboarding.zones.secure.title", descKey: "onboarding.zones.secure.desc"},
      {id: "open", badge: "OPEN", titleKey: "onboarding.zones.open.title", descKey: "onboarding.zones.open.desc"},
    ]) {
      const card = document.createElement("article");
      card.className = `onboarding-zone-card is-${zItem.id}`;
      const zb = document.createElement("span");
      zb.className = "onboarding-zone-tag";
      zb.textContent = zItem.badge;
      const zt = document.createElement("h4");
      zt.textContent = t(zItem.titleKey, zItem.titleKey);
      const zd = document.createElement("p");
      zd.textContent = t(zItem.descKey, zItem.descKey);
      card.append(zb, zt, zd);
      zoneGrid.append(card);
    }
    zoneSec.append(zoneHead, zoneGrid);
    pageEl.append(zoneSec);

    // 4. Live Setup Checklist (Admin interactive vs Read-Only summary)
    const checkSec = document.createElement("section");
    checkSec.id = "onboarding-checklist-section";
    checkSec.className = "onboarding-section";
    const checkHeadRow = document.createElement("div");
    checkHeadRow.className = "onboarding-check-head";
    const checkHead = document.createElement("h3");
    checkHead.textContent = t("onboarding.check.title", "단계별 초기 셋업 체크리스트");
    const checkProg = document.createElement("span");
    checkProg.className = "onboarding-check-progress";
    checkProg.textContent = t("onboarding.check.progress", "필수 항목 {done} / {total} 완료", {done: doneRequired, total: requiredItems.length});
    checkHeadRow.append(checkHead, checkProg);
    checkSec.append(checkHeadRow);

    if (!canAdmin) {
      const roNote = document.createElement("p");
      roNote.className = "onboarding-readonly-note";
      roNote.textContent = t("onboarding.readonlyNote", "현재 열람 전용(open/viewer) 세션입니다. 노드 및 저장소 초기 구성은 보안 구역(secure) 관리자 세션에서 수행할 수 있습니다.");
      checkSec.append(roNote);
    }

    const listEl = document.createElement("div");
    listEl.className = "onboarding-checklist";
    for (const item of checklist) {
      const itemState = item.state || (item.done ? "done" : "todo");
      const row = document.createElement("div");
      row.className = `onboarding-check-item is-${itemState}`;
      row.dataset.checkId = item.id;
      row.dataset.checkState = itemState;

      const icon = document.createElement("span");
      icon.className = "onboarding-check-mark";
      const chkIcon = typeof window !== "undefined" && window.__nervIcons?.svg(
        itemState === "done" ? "circle-check" : (itemState === "unknown" ? "comment-question" : "clock"),
        { style: itemState === "done" ? "solid" : "regular", size: "sm" }
      );
      if (chkIcon) icon.append(chkIcon);

      const info = document.createElement("div");
      info.className = "onboarding-check-info";
      const titleLine = document.createElement("div");
      titleLine.className = "onboarding-check-title-line";
      const itTitle = document.createElement("strong");
      itTitle.textContent = t(item.titleKey, item.titleKey);
      titleLine.append(itTitle);
      const statePill = document.createElement("span");
      statePill.className = `onboarding-check-state-pill is-${itemState}`;
      statePill.textContent = t(`onboarding.check.state.${itemState}`, itemState);
      titleLine.append(statePill);
      if (!item.required) {
        const opt = document.createElement("span");
        opt.className = "provision-optional-badge";
        opt.textContent = t("onboarding.optionalTag", "선택");
        titleLine.append(opt);
      }
      const itDesc = document.createElement("p");
      itDesc.textContent = t(item.descKey, item.descKey);
      info.append(titleLine, itDesc);

      row.append(icon, info);
      if (canAdmin) {
        const actBtn = document.createElement("md-outlined-button");
        actBtn.type = "button";
        actBtn.className = "onboarding-check-action";
        actBtn.textContent = t(item.actionKey, item.actionKey);
        actBtn.onclick = () => opts.onNavigate?.(item.path);
        row.append(actBtn);
      }
      listEl.append(row);
    }
    checkSec.append(listEl);

    const relOptNote = document.createElement("p");
    relOptNote.className = "onboarding-foot-note onboarding-release-optional-note";
    relOptNote.textContent = t("onboarding.check.releaseOptionalNote", "릴리즈 스테이지와 배포 자동화는 선택 기능입니다. 구성하지 않아도 초기 설정과 콘솔 사용을 차단하지 않습니다.");
    checkSec.append(relOptNote);

    const footNote = document.createElement("p");
    footNote.className = "onboarding-foot-note";
    footNote.textContent = t("onboarding.footNote", "초기 설정을 마친 뒤에도 언제든지 /onboarding 경로로 직접 방문하거나 팀원에게 공유할 수 있습니다.");
    checkSec.append(footNote);
    pageEl.append(checkSec);

    container.append(pageEl);
  }
