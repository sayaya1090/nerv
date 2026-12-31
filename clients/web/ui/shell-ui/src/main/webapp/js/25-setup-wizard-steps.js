  function openProvisioningModal(mode = "workspace", opts = {}) {
    const isInitial = mode === "initial";
    const existing = $("nerv-provision-overlay");
    if (existing) existing.remove();
    if (typeof hideGuideOverlay === "function") hideGuideOverlay();
    deactivateSetupDockBridge();

    const initialSearch = typeof opts.search === "string"
      ? opts.search
      : (typeof location !== "undefined" ? (location.search || "") : "");
    const initialStartMode = opts.startMode
      ? (opts.startMode === "join_cluster" ? "join_cluster" : "standalone")
      : (!isInitial ? resolveWorkspaceStartModeFromSearch(initialSearch) : "standalone");

    if (!isInitial && !opts.fromRoute) {
      const targetPath = initialStartMode === "join_cluster" ? "/workspaces/new?mode=join" : "/workspaces/new";
      if (appPath() !== "/workspaces/new" || (typeof location !== "undefined" && location.search !== (initialStartMode === "join_cluster" ? "?mode=join" : ""))) {
        history.pushState(null, "", buildAppURL(targetPath));
      }
    } else if (isInitial && appPath() !== "/setup") {
      history.replaceState(null, "", buildAppURL("/setup"));
    }

    const featureCatalog = Array.isArray(opts.featureCatalog) ? opts.featureCatalog : PROVISION_FORK_MODULES;
    const featureOpts = (opts.featureOpts && typeof opts.featureOpts === "object") ? opts.featureOpts : {};
    const toggles = {
      enableAdmin: false,
      enableRepo: true,
      enableSeat: true,
      enableConnector: false,
      enableStages: false,
      enableEndpoint: false,
      enableVault: false,
    };
    const wizard = createProvisionWizardState(
      isInitial ? "initial" : "workspace",
      selectedModulesFromToggles(toggles, featureCatalog, featureOpts),
      initialStartMode,
      featureCatalog,
      featureOpts
    );
    const capApi = typeof NervOnboardingCapabilities !== "undefined" ? NervOnboardingCapabilities : null;
    const capState = {
      supported: false,
      envelope: null,
      preview: null,
      providerChoices: Object.create(null),
      stageKind: "software",
      existingRepoIds: [],
      loading: false,
    };
    const provState = {
      selectedHarness: "",
      discoveredHarnesses: [],
      lastForkToggledId: "",
      parsedJoinNodeId: "",
      parsedJoinCert: "",
      capState,
    };
    let reviewCtrl = null;
    let stageCapCtrl = null;
    const activateSetupDockBridge = (...a) => reviewCtrl?.activateSetupDockBridge(...a);
    const syncWizardView = (...a) => reviewCtrl?.syncWizardView(...a);
    const runProvisionGuideTour = (...a) => reviewCtrl?.runProvisionGuideTour(...a);
    const loadDiscovery = (...a) => reviewCtrl?.loadDiscovery(...a);
    const syncStageCapabilityUI = (...a) => stageCapCtrl?.syncStageCapabilityUI?.(...a);

    const overlay = document.createElement("div");
    overlay.id = "nerv-provision-overlay";
    overlay.className = `provision-overlay is-${isInitial ? "initial" : "workspace"}`;
    overlay.dataset.mode = isInitial ? "initial" : "workspace";
    overlay.dataset.search = initialSearch;

    const shell = document.createElement("section");
    shell.className = "provision-shell";
    overlay.append(shell);

    // --- Header ---
    const header = document.createElement("header");
    header.className = "provision-header";
    const titleWrap = document.createElement("div");
    titleWrap.className = "provision-title-wrap";
    const titleRow = document.createElement("div");
    titleRow.className = "provision-title-row";
    const h2 = document.createElement("h2");
    h2.textContent = isInitial
      ? t("setup.initialTitle", "NERV 초기 프로비저닝")
      : t("setup.workspaceTitle", "새 워크스페이스 통합 프로비저닝");
    const stepPill = document.createElement("span");
    stepPill.id = "provision-step-pill";
    stepPill.className = "provision-step-pill";
    titleRow.append(h2, stepPill);
    const sub = document.createElement("p");
    sub.className = "panel-sub";
    sub.textContent = isInitial
      ? t("setup.initialSub", "단계별로 핵심 설정을 확인하며 노드와 첫 워크스페이스를 구성합니다. 궁금한 점은 하단 에이전트 독에 바로 물어보세요.")
      : t("setup.workspaceSub", "필요한 기능만 켜고 단계별로 워크스페이스를 구성합니다. 기존 에이전트 독으로 언제든 질문할 수 있습니다.");
    titleWrap.append(titleRow, sub);
    header.append(titleWrap);

    const headActions = document.createElement("div");
    headActions.className = "provision-header-actions";

    const allHelpBtn = document.createElement("md-outlined-button");
    allHelpBtn.id = "provision-toggle-all-help";
    allHelpBtn.className = "provision-help-btn";
    allHelpBtn.type = "button";
    allHelpBtn.textContent = t("setup.helpAll", "전체 설명");
    headActions.append(allHelpBtn);

    if (!isInitial) {
      const closeBtn = document.createElement("md-text-button");
      closeBtn.id = "provision-close-btn";
      closeBtn.type = "button";
      closeBtn.textContent = t("shell.close", "닫기");
      closeBtn.onclick = () => {
        if (typeof hideGuideOverlay === "function") hideGuideOverlay();
        if (typeof overlay._nervCleanupWizard === "function") overlay._nervCleanupWizard();
        deactivateSetupDockBridge();
        if (window.__nervProvisionBridge) window.__nervProvisionBridge = null;
        overlay.remove();
        document.body.classList.remove("provision-open");
        if (typeof syncOnboardingLayout === "function") syncOnboardingLayout(appPath());
        if (appPath() === "/workspaces/new") {
          if (history.length > 1) history.back();
          else go("/settings");
        }
      };
      headActions.append(closeBtn);
    }
    header.append(headActions);
    shell.append(header);

    // --- Top Stepper (Core Sequential -> Fork Hub -> Dynamic Fork Group -> Join Review) ---
    const stepper = document.createElement("nav");
    stepper.id = "provision-stepper";
    stepper.className = "provision-stepper";
    stepper.setAttribute("aria-label", t("setup.wizard.stepperAria", "프로비저닝 단계"));
    stepper.hidden = isInitial && !activeSetupToken;
    shell.append(stepper);

    // --- Body ---
    const body = document.createElement("div");
    body.className = "provision-body";
    shell.append(body);

    const unlockBox = document.createElement("div");
    unlockBox.id = "provision-unlock-box";
    unlockBox.className = "provision-unlock-box";
    unlockBox.hidden = !isInitial || Boolean(activeSetupToken);
    if (isInitial) {
      const uTitle = document.createElement("h3");
      uTitle.textContent = t("setup.unlockTitle", "초기 설정 토큰 잠금 해제");
      const uDesc = document.createElement("p");
      uDesc.className = "panel-sub";
      uDesc.textContent = t("setup.unlockDesc", "서버 터미널 또는 $NERV_DATA_DIR/initial-setup-token 파일에 출력된 1회성 토큰을 입력해 프로비저닝을 시작하세요.");
      const uInput = document.createElement("md-outlined-text-field");
      uInput.id = "setup-unlock-token";
      uInput.setAttribute("label", t("setup.unlockTokenLabel", "1회성 초기 설정 토큰"));
      uInput.setAttribute("type", "password");
      const uErr = document.createElement("p");
      uErr.className = "panel-sub provision-error";
      const uBtn = document.createElement("md-filled-button");
      uBtn.id = "setup-unlock-btn";
      uBtn.type = "button";
      uBtn.textContent = t("setup.unlockStart", "잠금 해제 후 시작");
      uBtn.onclick = async () => {
        uErr.textContent = "";
        const tok = String(uInput.value || "").trim();
        if (!tok) { uInput.focus(); return; }
        try {
          const res = await request("/api/setup/unlock", {
            method: "POST",
            headers: {"Content-Type": "application/json"},
            body: JSON.stringify({token: tok}),
          });
          activeSetupToken = res.setup_token || tok;
          unlockBox.hidden = true;
          stepper.hidden = false;
          split.hidden = false;
          footer.hidden = false;
          syncWizardView();
          await loadDiscovery();
        } catch (err) {
          uErr.textContent = err?.message || String(err);
        }
      };
      unlockBox.append(uTitle, uDesc, uInput, uErr, uBtn);
    }
    body.append(unlockBox);

    const split = document.createElement("div");
    split.className = "provision-split";
    split.hidden = isInitial && !activeSetupToken;
    body.append(split);

    const formPane = document.createElement("div");
    formPane.className = "provision-form-pane";
    split.append(formPane);

    // --- Contextual Workspace & Step Guide Aside (CASE-NERV-342) ---
    const contextPane = document.createElement("aside");
    contextPane.id = "provision-context-pane";
    contextPane.className = "provision-context-pane";
    contextPane.setAttribute("aria-label", t("setup.aside.ariaLabel", "워크스페이스 구성 가이드"));

    const asideStepCard = document.createElement("section");
    asideStepCard.id = "provision-aside-step";
    asideStepCard.className = "provision-aside-card";
    const asideStepEyebrow = document.createElement("p");
    asideStepEyebrow.className = "provision-aside-eyebrow";
    asideStepEyebrow.textContent = t("setup.aside.stepEyebrow", "현재 단계 운영 가이드");
    const asideStepTitle = document.createElement("h5");
    asideStepTitle.id = "provision-aside-step-title";
    const asideStepBody = document.createElement("div");
    asideStepBody.id = "provision-aside-step-body";
    asideStepBody.className = "provision-aside-body";
    asideStepCard.append(asideStepEyebrow, asideStepTitle, asideStepBody);

    contextPane.append(asideStepCard);
    split.append(contextPane);

    const STEP_ASIDE_TIPS = {
      agent: () => t("setup.aside.tip.agent", "호스트에 설치된 CLI 하네스를 선택하면 하단 독에서 저장소 경로 분석과 설정 초안 작성을 바로 도와줍니다."),
      node: () => t("setup.aside.tip.node", "일반 팀 환경은 hybrid-zones를 권장합니다. 로컬 계정을 켜두면 토큰 파일 없이 브라우저에서 로그인할 수 있습니다."),
      join_cluster: () => t("setup.aside.tip.join_cluster", "기존 노드의 /settings > 원격 피어에서 발급한 초대 키를 붙여넣으면 별도 워크스페이스 생성 없이 바로 합류합니다."),
      workspace: () => t("setup.aside.tip.workspace", "워크스페이스 ID는 URL·API·파일 스코프에 쓰이며, 표시 이름과 설명은 팀원이 콘솔에서 목적을 빠르게 구분하는 데 쓰입니다."),
      modules: () => t("setup.aside.tip.modules", "지금 준비된 모듈만 체크하세요. 0개를 선택해도 바로 최종 검토로 넘어가 워크스페이스를 만들 수 있고, 빠진 모듈은 나중에 언제든 추가할 수 있습니다."),
      repo: () => t("setup.aside.tip.repo", "로컬 Git 저장소를 연결하면 케이스 실행마다 격리 worktree가 자동 생성되어 원본 브랜치를 안전하게 보호합니다."),
      connector: () => t("setup.aside.tip.connector", "토큰 원문 대신 서버 환경변수 이름(예: GITHUB_TOKEN)만 등록하세요. 연결 즉시 이슈 동기화와 케이스 완료 시 자동 PR이 활성화됩니다."),
      endpoint: () => t("setup.aside.tip.endpoint", "사내 LLM 게이트웨이나 자체 호스팅 모델 API를 쓸 때만 구성하세요. 준비되지 않았다면 하단에서 이번엔 제외하고 넘어갈 수 있습니다."),
      vault: () => t("setup.aside.tip.vault", "로컬 Obsidian Markdown Vault를 연결하면 설계 문서 참조와 완료 케이스·릴리즈 회고 자동 발행이 활성화됩니다."),
      seats: () => t("setup.aside.tip.seats", "R&R을 구체적으로 적을수록 새 이슈 할당 추천 정확도가 높아집니다. 행동 지침은 매 턴 에이전트 세션에 자동 주입됩니다."),
      stages: () => t("setup.aside.tip.stages", "스테이지마다 PR 사용 정책(allowed/forbidden)과 역병합 방식(disabled/case/actions)을 명시적으로 선택하세요. 게시·태그·관측·마일스톤은 고급 설정에서 선택적으로 구성할 수 있습니다."),
      review: () => t("setup.aside.tip.review", "구성 저장 가능 여부(valid)와 릴리즈 준비 상태(readiness)를 분리해 진단합니다. 외부 준비가 차단·미확인이어도 구성이 유효하면 먼저 저장할 수 있습니다."),
    };

    const syncContextAside = (stepMeta) => {
      if (!stepMeta) return;
      asideStepTitle.replaceChildren();
      asideStepTitle.classList.add("nerv-icon-inline");
      if (typeof nervIcon === "function") {
        const sid = String(stepMeta.id || "").toLowerCase();
        const stepIconName = sid.includes("workspace") ? "cubes"
          : sid.includes("repo") ? "code-branch"
          : sid.includes("connector") || sid.includes("integration") ? "globe"
          : sid.includes("seat") || sid.includes("companion") || sid.includes("agent") ? "users"
          : sid.includes("stage") || sid.includes("project") || sid.includes("release") ? "rocket"
          : sid.includes("review") || sid.includes("done") || sid.includes("finish") ? "circle-check"
          : "gears";
        const stIc = nervIcon(stepIconName, { size: "md" });
        if (stIc) asideStepTitle.append(stIc);
      }
      const stTxt = document.createElement("span");
      stTxt.textContent = t(stepMeta.titleKey, stepMeta.id);
      asideStepTitle.append(stTxt);
      asideStepBody.replaceChildren();
      const rows = [
        [t("setup.guide.defineLabel", "무엇을 정의해야 하나요?"), stepMeta.defineKey ? t(stepMeta.defineKey, "") : ""],
        [t("setup.guide.workflowLabel", "어떻게 연결되나요?"), stepMeta.workflowKey ? t(stepMeta.workflowKey, "") : ""],
      ];
      for (const [heading, text] of rows) {
        if (!text) continue;
        const p = document.createElement("p");
        p.className = "provision-aside-row";
        const strong = document.createElement("strong");
        strong.textContent = heading;
        const span = document.createElement("span");
        span.textContent = text;
        p.append(strong, span);
        asideStepBody.append(p);
      }
      const tipFn = STEP_ASIDE_TIPS[stepMeta.id];
      if (tipFn) {
        const tip = document.createElement("div");
        tip.className = "provision-aside-tip";
        const tipHead = document.createElement("strong");
        tipHead.textContent = t("setup.aside.tipLabel", "운영 팁 · 활용 예시");
        const tipBody = document.createElement("p");
        tipBody.textContent = tipFn();
        tip.append(tipHead, tipBody);
        asideStepBody.append(tip);
      }
    };

    // --- Step Card & Controls Helpers ---
    const fields = Object.create(null);
    const stepCards = Object.create(null);
    const stepHeadings = Object.create(null);
    const stepWhatEls = Object.create(null);
    const stepPhaseBadges = Object.create(null);
    const stepErrorBoxes = Object.create(null);
    const toggleControls = Object.create(null);
    const togglePanels = Object.create(null);
    const moduleCardControls = Object.create(null);

    const clearFieldError = (fieldId) => {
      const f = fields[fieldId];
      if (!f) return;
      f.error = false;
      f.errorText = "";
      f.removeAttribute("error");
      f.removeAttribute("error-text");
    };

    const clearStepErrors = (stepId) => {
      const card = stepCards[stepId];
      if (card) {
        for (const el of card.querySelectorAll("md-outlined-text-field, md-outlined-select")) {
          if (el.id) clearFieldError(el.id);
        }
      }
      const errBox = stepErrorBoxes[stepId];
      if (errBox) {
        errBox.textContent = "";
        errBox.hidden = true;
      }
    };

    const setFieldError = (fieldId, msg) => {
      const f = fields[fieldId];
      if (!f) return;
      f.error = true;
      f.errorText = msg;
      f.setAttribute("error", "");
      f.setAttribute("error-text", msg);
    };

    const collectRepoRows = () => repoEntries.map(e => ({
      id: String(e.idField?.value || "").trim(),
      path: String(e.pathField?.value || "").trim(),
    }));
    const collectSeatRows = () => seatEntries.map(e => ({
      seat_id: String(e.idField?.value || "").trim(),
      delegate: String(e.delegateField?.value || "").trim() || provState.selectedHarness || "codex",
      repo_id: String(e.repoField?.value || "").trim(),
      responsibility: String(e.respField?.value || "").trim(),
      instructions: String(e.instField?.value || "").trim(),
    }));
    const collectStageRows = () => stageEntries.map(e => e.collect());
    const collectFieldValues = () => {
      const vals = Object.create(null);
      for (const k of Object.keys(fields)) {
        vals[k] = fields[k]?.value ?? "";
      }
      vals.__repos = collectRepoRows();
      vals.__seats = collectSeatRows();
      vals.__stages = collectStageRows();
      return vals;
    };

    const checkAndShowStepErrors = (stepId) => {
      clearStepErrors(stepId);
      if (stepId === "modules" && capApi && capState.supported) {
        const selMap = selectedModulesFromToggles(toggles, featureCatalog, featureOpts);
        const multiProvs = capApi.resolveMultiProviderCapabilities(capState.preview || capState.envelope, selMap);
        const missingProvs = capApi.missingExplicitProviders(multiProvs, capState.providerChoices);
        if (missingProvs.length > 0) {
          const msg = t("setup.cap.provider.missingError", "복수 제공자가 있는 기능은 사용할 제공자를 직접 선택해야 합니다.");
          const errBox = stepErrorBoxes[stepId];
          if (errBox) {
            errBox.textContent = msg;
            errBox.hidden = false;
          }
          const firstKey = typeof missingProvs[0] === "string" ? missingProvs[0] : missingProvs[0]?.capability;
          const selEl = firstKey ? overlay.querySelector(`[data-provider-cap="${CSS.escape(firstKey)}"]`) : null;
          selEl?.focus?.();
          return false;
        }
      }
      if (stepId === "stages" && capApi && toggles.enableStages) {
        const stageRepoReq = capApi.evaluateStageRepositoryRequirement({
          stagesSelected: true,
          stageKind: capState.stageKind,
          repoSelected: Boolean(toggles.enableRepo),
          newRepos: collectRepoRows(),
          existingRepoIds: capState.existingRepoIds,
          selectedRepoId: collectStageRows().map(s => s.target_repo_id).find(Boolean) || "",
        });
        if (stageRepoReq.blocked) {
          const msg = t("setup.stage.repoBlocker.title", "소프트웨어 배포 스테이지를 저장하려면 연결된 저장소가 필요합니다.");
          const errBox = stepErrorBoxes[stepId];
          if (errBox) {
            errBox.textContent = msg;
            errBox.hidden = false;
          }
          syncStageCapabilityUI();
          overlay.querySelector("#prov-stage-connect-repo-btn")?.focus?.();
          return false;
        }
      }
      const res = validateProvisionStep(stepId, collectFieldValues(), toggles, isInitial);
      if (res.valid) return true;
      res.errors.forEach((e, idx) => {
        const msg = t(e.msgKey, e.msgKey);
        setFieldError(e.fieldId, msg);
        if (idx === 0) {
          const errBox = stepErrorBoxes[stepId];
          if (errBox) {
            errBox.textContent = msg;
            errBox.hidden = false;
          }
          fields[e.fieldId]?.focus?.();
        }
      });
      return false;
    };

    const makeStepCard = (stepMeta, stepIndex) => {
      const card = document.createElement("section");
      card.className = "provision-section";
      card.dataset.section = stepMeta.id;
      card.hidden = true;

      const sh = document.createElement("div");
      sh.className = "provision-section-head";
      const headLeft = document.createElement("div");
      headLeft.className = "provision-section-title-group";
      const h = document.createElement("h4");
      h.textContent = `${stepIndex + 1}. ${t(stepMeta.titleKey, stepMeta.id)}`;
      headLeft.append(h);
      stepHeadings[stepMeta.id] = {el: h, titleKey: stepMeta.titleKey, fallback: stepMeta.id};

      const phaseBadge = document.createElement("span");
      phaseBadge.className = "provision-optional-badge";
      phaseBadge.hidden = true;
      headLeft.append(phaseBadge);
      stepPhaseBadges[stepMeta.id] = phaseBadge;

      const helpBtn = document.createElement("button");
      helpBtn.type = "button";
      helpBtn.className = "provision-help-icon";
      helpBtn.setAttribute("aria-label", t("setup.helpSection", "이 단계 가이드 투어 보기"));
      helpBtn.title = t("setup.helpSection", "이 단계 가이드 투어 보기");
      helpBtn.textContent = "?";
      helpBtn.onclick = () => runProvisionGuideTour("step", stepMeta.id);
      sh.append(headLeft, helpBtn);
      card.append(sh);

      // Beginner-friendly structured explanation block (rich in initial mode, concise summary in workspace mode)
      const guideCard = document.createElement("div");
      guideCard.className = "provision-guide-card";
      if (isInitial) {
        const guideRows = [
          [t("setup.guide.whatLabel", "무엇을 할 수 있나요?"), t(stepMeta.whatKey, ""), true],
          [t("setup.guide.defineLabel", "무엇을 정의해야 하나요?"), t(stepMeta.defineKey, ""), false],
          [t("setup.guide.workflowLabel", "어떻게 연결되나요?"), t(stepMeta.workflowKey, ""), false],
        ];
        for (const [heading, bodyText, isWhat] of guideRows) {
          if (!bodyText) continue;
          const p = document.createElement("p");
          p.className = "provision-guide-row";
          const strong = document.createElement("strong");
          strong.textContent = heading + " ";
          const span = document.createElement("span");
          span.textContent = bodyText;
          if (isWhat) stepWhatEls[stepMeta.id] = span;
          p.append(strong, span);
          guideCard.append(p);
        }
      } else {
        const p = document.createElement("p");
        p.className = "provision-guide-row";
        p.textContent = t(stepMeta.whatKey, "");
        stepWhatEls[stepMeta.id] = p;
        guideCard.append(p);
      }
      card.append(guideCard);

      const errBox = document.createElement("p");
      errBox.className = "provision-step-error";
      errBox.setAttribute("role", "alert");
      errBox.hidden = true;
      card.append(errBox);
      stepErrorBoxes[stepMeta.id] = errBox;

      const content = document.createElement("div");
      content.className = "provision-step-content";
      card.append(content);
      formPane.append(card);
      stepCards[stepMeta.id] = card;
      return content;
    };

    const syncSelectOptions = (selEl, options, desiredVal) => {
      if (!selEl) return;
      const curVal = desiredVal !== undefined ? String(desiredVal) : String(selEl.value || "");
      selEl.replaceChildren();
      let matched = "";
      for (const opt of options) {
        const o = document.createElement("md-select-option");
        const v = String(opt.value ?? "");
        o.value = v;
        o.setAttribute("value", v);
        if (v === curVal) {
          o.selected = true;
          o.setAttribute("selected", "");
          matched = v;
        }
        const hl = document.createElement("div");
        hl.slot = "headline";
        hl.textContent = String(opt.label ?? v);
        o.append(hl);
        selEl.append(o);
      }
      const nextVal = matched || (options[0] ? String(options[0].value ?? "") : "");
      selEl.value = nextVal;
      selEl.setAttribute("value", nextVal);
    };

    const addSelect = (parent, id, label, options = [], val = "", optsField = {}) => {
      const el = document.createElement("md-outlined-select");
      if (id) el.id = id;
      const reqMark = optsField.required ? " *" : "";
      el.setAttribute("label", label + reqMark);
      if (optsField.required) el.setAttribute("required", "");
      if (optsField.supportingText) el.setAttribute("supporting-text", optsField.supportingText);
      if (optsField.spanFull) el.className = "form-span-full";
      syncSelectOptions(el, options, val);
      el.addEventListener("change", () => {
        if (id) clearFieldError(id);
        if (typeof optsField.onChange === "function") optsField.onChange(String(el.value || ""));
      });
      parent.append(el);
      if (id) fields[id] = el;
      return el;
    };

    const harnessSelectOptions = () => {
      const installedMap = new Map(provState.discoveredHarnesses.map(h => [h.name, Boolean(h.installed)]));
      const list = [...PROVISION_HARNESS_OPTIONS];
      for (const h of provState.discoveredHarnesses) {
        if (h.name && !list.includes(h.name)) list.push(h.name);
      }
      return list.map(name => ({
        value: name,
        label: installedMap.get(name)
          ? `${name} · ${t("setup.harness.installed", "설치됨")}`
          : name,
      }));
    };

    const addText = (parent, id, label, val = "", optsField = {}) => {
      const el = document.createElement("md-outlined-text-field");
      if (id) el.id = id;
      const reqMark = optsField.required ? " *" : "";
      el.setAttribute("label", label + reqMark);
      if (optsField.required) el.setAttribute("required", "");
      if (optsField.type && optsField.type !== "text") el.setAttribute("type", optsField.type);
      if (optsField.placeholder) el.setAttribute("placeholder", optsField.placeholder);
      if (optsField.supportingText) el.setAttribute("supporting-text", optsField.supportingText);
      if (optsField.spanFull) el.className = "form-span-full";
      el.value = val;
      el.addEventListener("input", () => {
        if (id) clearFieldError(id);
        if (typeof optsField.onInput === "function") optsField.onInput(String(el.value || ""));
      });
      parent.append(el);
      if (id) fields[id] = el;
      return el;
    };

    const addOptInGroup = (parent, toggleKey, switchId, title, desc, onChange) => {
      const wrap = document.createElement("div");
      wrap.className = "provision-optin-group";

      const row = document.createElement("label");
      row.className = "provision-optin-row";
      row.htmlFor = switchId;
      const textWrap = document.createElement("div");
      textWrap.className = "provision-optin-text";
      const strong = document.createElement("strong");
      strong.textContent = title;
      const subTxt = document.createElement("span");
      subTxt.textContent = desc;
      textWrap.append(strong, subTxt);

      const sw = document.createElement("md-switch");
      sw.id = switchId;
      sw.selected = Boolean(toggles[toggleKey]);
      row.append(textWrap, sw);

      const grid = document.createElement("div");
      grid.className = "form-grid provision-optin-body";
      grid.hidden = !toggles[toggleKey];

      const applyToggle = (checked) => {
        toggles[toggleKey] = Boolean(checked);
        sw.selected = Boolean(checked);
        grid.hidden = !checked;
        if (!checked) {
          for (const f of grid.querySelectorAll("md-outlined-text-field")) {
            if (f.id) clearFieldError(f.id);
          }
        }
        if (typeof onChange === "function") onChange(Boolean(checked));
      };
      sw.addEventListener("change", () => applyToggle(Boolean(sw.selected)));

      toggleControls[toggleKey] = {sw, applyToggle};
      togglePanels[toggleKey] = grid;
      wrap.append(row, grid);
      parent.append(wrap);
      return grid;
    };

    const repoEntries = [];
    const seatEntries = [];
    const stageEntries = [];
    const allNormalizedFeatures = normalizeOnboardingFeatureCatalog(featureCatalog, featureOpts).features;
    const allSelectedMap = Object.fromEntries(allNormalizedFeatures.map(f => [f.id, true]));
    const allStepsCatalog = getProvisionSteps(isInitial ? "initial" : "workspace", allSelectedMap, "standalone", featureCatalog, featureOpts);
    const stepById = Object.fromEntries(allStepsCatalog.map(s => [s.id, s]));
    const joinSteps = getProvisionSteps(isInitial ? "initial" : "workspace", {}, "join_cluster", featureCatalog, featureOpts);
    const jc = joinSteps.find(s => s.id === "join_cluster");
    if (jc) stepById.join_cluster = jc;
    const stepIndexOf = (id) => Math.max(0, wizard.steps.findIndex(s => s.id === id));

    const setForkModuleSelected = (modId, checked, optsMod = {}) => {
      const modeMods = getForkModulesForMode(wizard.mode, wizard.startMode || "standalone", featureCatalog, featureOpts);
      const mod = modeMods.find(m => m.id === modId);
      if (!mod) return;
      const nextVal = Boolean(checked);
      toggles[mod.toggleKey] = nextVal;
      if (nextVal) {
        delete wizard.skipped[mod.step_id || modId];
        for (const depId of mod.depends_on || []) {
          const depMod = modeMods.find(m => m.id === depId);
          if (depMod && !toggles[depMod.toggleKey]) {
            toggles[depMod.toggleKey] = true;
            const depCtrl = moduleCardControls[depMod.id];
            if (depCtrl) {
              depCtrl.checkbox.checked = true;
              depCtrl.card.classList.add("is-selected");
            }
          }
        }
      } else {
        clearStepErrors(mod.step_id || modId);
        let depCleared = true;
        while (depCleared) {
          depCleared = false;
          for (const m of modeMods) {
            if (!toggles[m.toggleKey]) continue;
            if ((m.depends_on || []).some(depId => {
              const dm = modeMods.find(x => x.id === depId);
              return !dm || !toggles[dm.toggleKey];
            })) {
              toggles[m.toggleKey] = false;
              clearStepErrors(m.step_id || m.id);
              const depCtrl = moduleCardControls[m.id];
              if (depCtrl) {
                depCtrl.checkbox.checked = false;
                depCtrl.card.classList.remove("is-selected");
              }
              depCleared = true;
            }
          }
        }
      }
      const ctrl = moduleCardControls[modId];
      if (ctrl) {
        ctrl.checkbox.checked = nextVal;
        ctrl.card.classList.toggle("is-selected", nextVal);
        if (!optsMod.skipSync) {
          ctrl.card.classList.remove("is-just-toggled");
          void ctrl.card.offsetWidth;
          ctrl.card.classList.add("is-just-toggled");
        }
      }
      if (!optsMod.skipSync) {
        provState.lastForkToggledId = nextVal ? modId : "";
        syncProvisionWizardSteps(wizard, selectedModulesFromToggles(toggles, featureCatalog, featureOpts), optsMod.stayOnId || "");
        syncWizardView("none");
        renderCapabilityGuidance();
        refreshCapabilityPreview();
        syncStageCapabilityUI();
      }
    };

    const syncSeatRepoOptions = () => {
      const validRepos = collectRepoRows().filter(r => r.id);
      const seatOpts = [
        {value: "", label: t("setup.seat.repoNone", "저장소 미지정 (워크스페이스 기본)")},
        ...validRepos.map(r => ({value: r.id, label: r.path ? `${r.id} (${r.path})` : r.id})),
      ];
      for (const entry of seatEntries) {
        if (!entry.repoField) continue;
        const cur = String(entry.repoField.value || "").trim();
        const nextDesired = (cur && validRepos.some(r => r.id === cur))
          ? cur
          : (validRepos.length === 1 ? validRepos[0].id : "");
        syncSelectOptions(entry.repoField, seatOpts, nextDesired);
      }
      const existingOnly = (capState.existingRepoIds || [])
        .filter(id => id && !validRepos.some(r => r.id === id))
        .map(id => ({value: id, label: `${id} (${t("setup.stage.existingRepoTag", "기존 저장소")})`}));
      const stageRepoOpts = [
        {value: "", label: t("setup.seat.repoNone", "저장소 미지정 (워크스페이스 기본)")},
        ...validRepos.map(r => ({value: r.id, label: r.path ? `${r.id} (${r.path})` : r.id})),
        ...existingOnly,
      ];
      const allStageRepoIds = new Set([...validRepos.map(r => r.id), ...(capState.existingRepoIds || [])]);
      for (const entry of stageEntries) {
        if (!entry.repoField) continue;
        const cur = String(entry.repoField.value || "").trim();
        const nextDesired = (cur && allStageRepoIds.has(cur))
          ? cur
          : (allStageRepoIds.size === 1 ? [...allStageRepoIds][0] : "");
        syncSelectOptions(entry.repoField, stageRepoOpts, nextDesired);
      }
      syncStageCapabilityUI();
    };

    const syncAllHarnessSelects = () => {
      const opts = harnessSelectOptions();
      if (fields["prov-bootstrap-harness"]) {
        const cur = String(fields["prov-bootstrap-harness"].value || provState.selectedHarness || "codex").trim();
        syncSelectOptions(fields["prov-bootstrap-harness"], opts, cur);
      }
      for (const entry of seatEntries) {
        if (entry.delegateField) {
          const cur = String(entry.delegateField.value || provState.selectedHarness || "codex").trim();
          syncSelectOptions(entry.delegateField, opts, cur);
        }
      }
    };

    // --- Step: agent (initial only) ---
    let harnessBadges = null;
    if (isInitial && stepById.agent) {
      const agentContent = makeStepCard(stepById.agent, stepIndexOf("agent"));
      harnessBadges = document.createElement("div");
      harnessBadges.id = "provision-harness-badges";
      harnessBadges.className = "provision-harness-badges";
      agentContent.append(harnessBadges);

      const agentGrid = document.createElement("div");
      agentGrid.className = "form-grid";
      agentContent.append(agentGrid);
      addSelect(
        agentGrid,
        "prov-bootstrap-harness",
        t("setup.field.bootstrapHarness", "임시 프로비저닝 에이전트 하네스"),
        harnessSelectOptions(),
        "codex",
        {
          required: true,
          spanFull: true,
          supportingText: t("setup.hint.bootstrapHarness", "설치된 CLI 하네스 선택 (선택 시 하단 독 활성화)"),
          onChange: (nextVal) => {
            provState.selectedHarness = nextVal.trim();
            if (provState.selectedHarness && seatEntries[0]?.delegateField) {
              syncSelectOptions(seatEntries[0].delegateField, harnessSelectOptions(), provState.selectedHarness);
            }
          },
        }
      );
    }

    // --- Step: node (initial only) ---
    if (isInitial && stepById.node) {
      const nodeContent = makeStepCard(stepById.node, stepIndexOf("node"));
      const nodeGrid = document.createElement("div");
      nodeGrid.className = "form-grid";
      nodeContent.append(nodeGrid);
      addSelect(
        nodeGrid,
        "prov-tier",
        t("setup.field.tier", "보안 티어"),
        [
          {value: "hybrid-zones", label: t("setup.tier.hybrid", "hybrid-zones (권장 · 내부/공개 구역 분리)")},
          {value: "vpc-private", label: t("setup.tier.vpc", "vpc-private (사내망 전용)")},
          {value: "airgapped", label: t("setup.tier.airgapped", "airgapped (외부망 완전 차단)")},
        ],
        "hybrid-zones",
        {
          required: true,
          spanFull: true,
          supportingText: t("setup.hint.tier", "hybrid-zones(권장) / vpc-private / airgapped"),
        }
      );
      const adminGrid = addOptInGroup(
        nodeContent,
        "enableAdmin",
        "prov-toggle-admin",
        t("setup.optin.admin.title", "로컬 관리자 계정 함께 생성"),
        t("setup.optin.admin.desc", "켜면 아이디·비밀번호로 로그인할 수 있고, 끄면 서버 세션 토큰 로그인만 사용합니다.")
      );
      addText(
        adminGrid,
        "prov-admin-user",
        t("setup.field.adminUser", "초기 관리자 아이디"),
        "admin",
        {
          required: true,
          placeholder: "admin",
          supportingText: t("setup.hint.adminUser", "콘솔 로그인용 관리자 아이디"),
        }
      );
      addText(
        adminGrid,
        "prov-admin-pass",
        t("setup.field.adminPass", "초기 관리자 비밀번호"),
        "",
        {
          required: true,
          type: "password",
          placeholder: "••••••••",
          supportingText: t("setup.hint.adminPass", "8자 이상 입력"),
        }
      );

      // Node Startup Mode selector (Standalone vs Join Existing Remote Cluster, CASE-NERV-363)
      const modeBlock = document.createElement("div");
      modeBlock.className = "provision-start-mode-block";
      const modeLabel = document.createElement("span");
      modeLabel.className = "provision-start-mode-label";
      modeLabel.textContent = t("setup.startMode.label", "노드 시작 방식");
      const modeGrid = document.createElement("div");
      modeGrid.id = "provision-start-mode-grid";
      modeGrid.className = "provision-start-mode-grid";

      const makeModeCard = (modeVal, btnId, titleTxt, descTxt) => {
        const btn = document.createElement("button");
        btn.type = "button";
        btn.id = btnId;
        btn.className = `provision-start-mode-card${wizard.startMode === modeVal ? " is-selected" : ""}`;
        btn.dataset.startMode = modeVal;
        const st = document.createElement("strong");
        st.textContent = titleTxt;
        const sp = document.createElement("span");
        sp.textContent = descTxt;
        btn.append(st, sp);
        return btn;
      };
      const standaloneCard = makeModeCard(
        "standalone",
        "prov-start-mode-standalone",
        t("setup.startMode.standalone.title", "새 독립 노드 시작"),
        t("setup.startMode.standalone.desc", "새 워크스페이스를 만들고 저장소·커넥터·컴패니언을 독립적으로 구성합니다.")
      );
      const joinCard = makeModeCard(
        "join_cluster",
        "prov-start-mode-join",
        t("setup.startMode.join.title", "기존 원격 클러스터에 합류 (Join)"),
        t("setup.startMode.join.desc", "초대 키로 기존 NERV 클러스터와 mTLS 페어링해 워커/협업 노드로 참여합니다.")
      );
      const applyStartMode = (nextMode) => {
        standaloneCard.classList.toggle("is-selected", nextMode === "standalone");
        joinCard.classList.toggle("is-selected", nextMode === "join_cluster");
        syncProvisionWizardSteps(wizard, selectedModulesFromToggles(toggles, featureCatalog, featureOpts), "node", nextMode);
        syncWizardView();
      };
      standaloneCard.onclick = () => applyStartMode("standalone");
      joinCard.onclick = () => applyStartMode("join_cluster");
      modeGrid.append(standaloneCard, joinCard);
      modeBlock.append(modeLabel, modeGrid);
      nodeContent.append(modeBlock);
    }

    // --- Workspace Mode Selector (Create Local Workspace vs Join Existing Remote Cluster, CASE-NERV-371) ---
    let wsModeBlock = null;
    if (!isInitial) {
      wsModeBlock = document.createElement("div");
      wsModeBlock.id = "provision-ws-mode-block";
      wsModeBlock.className = "provision-start-mode-block";
      const wsModeLabel = document.createElement("span");
      wsModeLabel.className = "provision-start-mode-label";
      wsModeLabel.textContent = t("setup.wsStartMode.label", "프로비저닝 방식");
      const wsModeGrid = document.createElement("div");
      wsModeGrid.id = "provision-start-mode-grid";
      wsModeGrid.className = "provision-start-mode-grid";

      const makeWsModeCard = (modeVal, btnId, titleTxt, descTxt) => {
        const btn = document.createElement("button");
        btn.type = "button";
        btn.id = btnId;
        btn.className = `provision-start-mode-card${wizard.startMode === modeVal ? " is-selected" : ""}`;
        btn.dataset.startMode = modeVal;
        const st = document.createElement("strong");
        st.textContent = titleTxt;
        const sp = document.createElement("span");
        sp.textContent = descTxt;
        btn.append(st, sp);
        return btn;
      };
      const wsStandaloneCard = makeWsModeCard(
        "standalone",
        "prov-start-mode-standalone",
        t("setup.wsStartMode.standalone.title", "새 로컬 워크스페이스 만들기"),
        t("setup.wsStartMode.standalone.desc", "이 노드에 새 워크스페이스를 만들고 저장소·커넥터·컴패니언·스테이지를 구성합니다.")
      );
      const wsJoinCard = makeWsModeCard(
        "join_cluster",
        "prov-start-mode-join",
        t("setup.startMode.join.title", "기존 원격 클러스터에 합류 (Join)"),
        t("setup.startMode.join.desc", "초대 키로 기존 NERV 클러스터와 mTLS 페어링해 워커/협업 노드로 참여합니다.")
      );
      const applyWsStartMode = (nextMode) => {
        wsStandaloneCard.classList.toggle("is-selected", nextMode === "standalone");
        wsJoinCard.classList.toggle("is-selected", nextMode === "join_cluster");
        const nextSearch = nextMode === "join_cluster" ? "?mode=join" : "";
        overlay.dataset.search = nextSearch;
        if (appPath() === "/workspaces/new") {
          history.replaceState(null, "", buildAppURL(`/workspaces/new${nextSearch}`));
        }
        syncProvisionWizardSteps(
          wizard,
          selectedModulesFromToggles(toggles, featureCatalog, featureOpts),
          nextMode === "join_cluster" ? "join_cluster" : "workspace",
          nextMode
        );
        syncWizardView();
      };
      wsStandaloneCard.onclick = () => applyWsStartMode("standalone");
      wsJoinCard.onclick = () => applyWsStartMode("join_cluster");
      wsModeGrid.append(wsStandaloneCard, wsJoinCard);
      wsModeBlock.append(wsModeLabel, wsModeGrid);
      formPane.append(wsModeBlock);
    }

    // --- Step: join_cluster (when startMode === "join_cluster" in /setup or /workspaces/new) ---
    let joinPublishSeatsCb = null;
    let joinSendHandoffsCb = null;
    if (stepById.join_cluster) {
      const joinContent = makeStepCard(stepById.join_cluster, stepIndexOf("join_cluster"));
      const joinGrid = document.createElement("div");
      joinGrid.className = "form-grid";
      joinContent.append(joinGrid);

      const inviteField = addText(
        joinGrid,
        "prov-join-invite",
        t("setup.field.joinInvite", "초대 키 또는 초대 JSON"),
        "",
        {
          spanFull: true,
          placeholder: "nerv-peer-v1:...",
          supportingText: t("setup.hint.joinInvite", "붙여넣으면 아래 원격 주소·프로젝트·토큰이 자동 입력됨"),
        }
      );
      const parseStatus = document.createElement("p");
      parseStatus.id = "prov-join-parse-status";
      parseStatus.className = "provision-join-parse-status form-span-full";
      parseStatus.hidden = true;
      joinGrid.append(parseStatus);

      const urlField = addText(
        joinGrid,
        "prov-join-url",
        t("setup.field.joinUrl", "원격 노드 URL"),
        "",
        {
          required: true,
          placeholder: "https://nerv-hub.internal:9443",
          supportingText: t("setup.hint.joinUrl", "기존 NERV 노드의 HTTPS/HTTP 주소"),
        }
      );
      const projField = addText(
        joinGrid,
        "prov-join-project",
        t("setup.field.joinProject", "대상 프로젝트 / 워크스페이스"),
        "",
        {
          required: true,
          placeholder: "ws-collab",
          supportingText: t("setup.hint.joinProject", "합류할 원격 클러스터의 프로젝트 ID"),
        }
      );
      const zoneField = addText(
        joinGrid,
        "prov-join-zone",
        t("setup.field.joinZone", "대상 보안 구역"),
        "secure",
        {
          placeholder: "secure",
          supportingText: t("setup.hint.joinZone", "secure 또는 open"),
        }
      );
      const tokenField = addText(
        joinGrid,
        "prov-join-token",
        t("setup.field.joinToken", "1회성 페어링 토큰"),
        "",
        {
          required: true,
          placeholder: "ptok_...",
          supportingText: t("setup.hint.joinToken", "Dry-Run에서는 소비되지 않고 적용 시에만 사용됨"),
        }
      );
      addText(
        joinGrid,
        "prov-join-local-url",
        t("setup.field.joinLocalUrl", "로컬 노드 광고 URL (선택)"),
        "",
        {
          spanFull: true,
          placeholder: "https://127.0.0.1:9443",
          supportingText: t("setup.hint.joinLocalUrl", "비워두면 로컬 리슨 주소 자동 사용"),
        }
      );

      inviteField.addEventListener("input", () => {
        const raw = String(inviteField.value || "").trim();
        if (!raw) {
          parseStatus.hidden = true;
          provState.parsedJoinNodeId = "";
          provState.parsedJoinCert = "";
          return;
        }
        const parsed = parsePeerInvitePayload(raw);
        parseStatus.hidden = false;
        if (parsed.ok) {
          const b = parsed.bundle;
          provState.parsedJoinNodeId = b.node_id || "";
          provState.parsedJoinCert = b.cert_sha256 || "";
          urlField.value = b.url;
          projField.value = b.project;
          zoneField.value = b.zone || "secure";
          tokenField.value = b.pairing_token;
          clearFieldError("prov-join-invite");
          clearFieldError("prov-join-url");
          clearFieldError("prov-join-project");
          clearFieldError("prov-join-token");
          parseStatus.className = "provision-join-parse-status form-span-full is-ok";
          parseStatus.textContent = t("setup.join.parseOk", "초대 키 파싱 완료: {url} ({zone} / {project})", {
            url: b.url,
            zone: b.zone || "secure",
            project: b.project,
          });
        } else {
          parseStatus.className = "provision-join-parse-status form-span-full is-fail";
          parseStatus.textContent = t("setup.join.parseFail", "초대 키 형식을 확인할 수 없습니다. nerv-peer-v1:... 또는 JSON을 붙여넣으세요.");
        }
      });

      const joinChecks = document.createElement("div");
      joinChecks.className = "provision-join-checks";

      const pubRow = document.createElement("label");
      pubRow.className = "provision-join-check-item";
      joinPublishSeatsCb = document.createElement("md-checkbox");
      joinPublishSeatsCb.id = "prov-join-publish-seats";
      joinPublishSeatsCb.checked = true;
      const pubTxt = document.createElement("span");
      pubTxt.textContent = t("setup.join.publishSeats", "등록한 로컬 컴패니언을 원격 클러스터 핸드오프에 자동 공개");
      pubRow.append(joinPublishSeatsCb, pubTxt);

      const handoffRow = document.createElement("label");
      handoffRow.className = "provision-join-check-item";
      joinSendHandoffsCb = document.createElement("md-checkbox");
      joinSendHandoffsCb.id = "prov-join-send-handoffs";
      joinSendHandoffsCb.checked = true;
      const handoffTxt = document.createElement("span");
      handoffTxt.textContent = t("setup.join.sendHandoffs", "이 노드에서 원격 클러스터로 핸드오프 요청 허용");
      handoffRow.append(joinSendHandoffsCb, handoffTxt);

      joinChecks.append(pubRow, handoffRow);
      joinContent.append(joinChecks);
    }

    // --- Step: workspace (Phase 1 Core · Separated from repo) ---
    const wsContent = makeStepCard(stepById.workspace, stepIndexOf("workspace"));
    const wsGrid = document.createElement("div");
    wsGrid.className = "form-grid";
    wsContent.append(wsGrid);
    addText(
      wsGrid,
      "prov-ws-id",
      t("setup.field.wsId", "워크스페이스 ID"),
      "",
      {
        required: true,
        placeholder: "commerce-api",
        supportingText: t("setup.hint.wsId", "소문자·숫자·하이픈·밑줄만 허용"),
      }
    );
    addText(
      wsGrid,
      "prov-ws-name",
      t("setup.field.wsName", "워크스페이스 표시 이름"),
      "",
      {
        placeholder: t("setup.ph.wsName", "커머스 API 팀"),
        supportingText: t("setup.hint.wsName", "비워두면 워크스페이스 ID 사용"),
      }
    );
    addText(
      wsGrid,
      "prov-ws-desc",
      t("setup.field.wsDesc", "워크스페이스 설명"),
      "",
      {
        spanFull: true,
        placeholder: t("setup.ph.wsDesc", "결제·정산 API 백엔드 및 배치 운영 팀"),
        supportingText: t("setup.hint.wsDesc", "팀 목적이나 담당 서비스 요약 (선택)"),
      }
    );

    // --- Step: modules (Phase 2 · Priority/Affinity Grouped Fork Hub) ---
    const modulesContent = makeStepCard(stepById.modules, stepIndexOf("modules"));
    const modulesHead = document.createElement("div");
    modulesHead.className = "provision-modules-head";
    const modulesSummary = document.createElement("p");
    modulesSummary.id = "provision-modules-summary";
    modulesSummary.className = "provision-modules-summary";
    modulesHead.append(modulesSummary);
    modulesContent.append(modulesHead);

    const capBanner = document.createElement("div");
    capBanner.id = "provision-cap-banner";
    capBanner.className = "provision-cap-banner";
    capBanner.hidden = true;
    modulesContent.append(capBanner);

    const modulesGroupsWrap = document.createElement("div");
    modulesGroupsWrap.id = "provision-modules-grid";
    modulesGroupsWrap.className = "provision-module-groups";

    const moduleGroupSections = Object.create(null);
    const modeForkGroups = getForkGroupsForMode(wizard.mode, "standalone", featureCatalog, featureOpts);
    const modeForkModules = getForkModulesForMode(wizard.mode, "standalone", featureCatalog, featureOpts);
    if (modeForkModules.length === 0) {
      const emptyNote = document.createElement("p");
      emptyNote.className = "panel-sub provision-modules-empty";
      emptyNote.textContent = t("setup.modules.emptyCatalog", "현재 모드에서 선택할 수 있는 추가 기능이 없습니다. 필수 설정만으로 최종 검토로 이동할 수 있습니다.");
      modulesGroupsWrap.append(emptyNote);
    }
    for (const grp of modeForkGroups) {
      const grpMods = modeForkModules.filter(m => m.group === grp.id);
      if (grpMods.length === 0) continue;
      const grpSec = document.createElement("div");
      grpSec.className = `provision-module-group is-${grp.id}`;
      grpSec.dataset.group = grp.id;
      moduleGroupSections[grp.id] = grpSec;

      const gHead = document.createElement("div");
      gHead.className = "provision-module-group-head";
      const gTitleWrap = document.createElement("div");
      gTitleWrap.className = "provision-module-group-title-wrap";
      const gH5 = document.createElement("h5");
      gH5.textContent = t(grp.titleKey, grp.id);
      const gDesc = document.createElement("p");
      gDesc.textContent = t(grp.descKey, "");
      gTitleWrap.append(gH5, gDesc);
      const gBadge = document.createElement("span");
      gBadge.className = "provision-module-group-badge";
      gBadge.textContent = t(grp.badgeKey, "");
      gHead.append(gTitleWrap, gBadge);
      grpSec.append(gHead);

      const gGrid = document.createElement("div");
      gGrid.className = "provision-modules-grid";
      for (const mod of grpMods) {
        const mCard = document.createElement("div");
        mCard.className = `provision-module-card${toggles[mod.toggleKey] ? " is-selected" : ""}`;
        mCard.dataset.module = mod.id;

        const mHead = document.createElement("div");
        mHead.className = "provision-module-head";
        const cb = document.createElement("md-checkbox");
        cb.id = mod.checkboxId;
        cb.checked = Boolean(toggles[mod.toggleKey]);
        cb.setAttribute("aria-label", t(mod.titleKey, mod.id));
        cb.addEventListener("change", (ev) => {
          ev.stopPropagation();
          setForkModuleSelected(mod.id, Boolean(cb.checked), {stayOnId: "modules"});
        });
        cb.addEventListener("click", (ev) => ev.stopPropagation());

        const mTitleWrap = document.createElement("div");
        mTitleWrap.className = "provision-module-title-wrap";
        const mTitleLine = document.createElement("div");
        mTitleLine.className = "provision-module-title-line";
        const mTitle = document.createElement("strong");
        mTitle.textContent = t(mod.titleKey, mod.id);
        const capBadge = document.createElement("span");
        capBadge.className = "provision-cap-state-badge";
        capBadge.hidden = true;
        mTitleLine.append(mTitle, capBadge);
        const mSummary = document.createElement("span");
        mSummary.textContent = t(mod.summaryKey, "");
        mTitleWrap.append(mTitleLine, mSummary);
        mHead.append(cb, mTitleWrap);

        const capReasons = document.createElement("div");
        capReasons.className = "provision-cap-reasons";
        capReasons.hidden = true;

        const mGuide = document.createElement("div");
        mGuide.className = "provision-module-guide";
        const onP = document.createElement("p");
        onP.className = "provision-module-on";
        const onLbl = document.createElement("strong");
        onLbl.textContent = t("setup.mod.onLabel", "포함할 때 (ON)") + ": ";
        onP.append(onLbl, document.createTextNode(t(mod.onKey, "")));

        const offP = document.createElement("p");
        offP.className = "provision-module-off";
        const offLbl = document.createElement("strong");
        offLbl.textContent = t("setup.mod.offLabel", "미포함할 때 (OFF)") + ": ";
        offP.append(offLbl, document.createTextNode(t(mod.offKey, "")));
        mGuide.append(onP, offP);

        mCard.append(mHead, capReasons, mGuide);
        mCard.tabIndex = 0;
        mCard.addEventListener("keydown", (ev) => {
          if (ev.target === cb || ev.target.closest?.(".provision-cap-reason-action")) return;
          if (ev.key === "Enter" || ev.key === " ") {
            ev.preventDefault();
            setForkModuleSelected(mod.id, !toggles[mod.toggleKey], {stayOnId: "modules"});
          }
        });
        mCard.addEventListener("click", (ev) => {
          if (ev.target.closest?.(".provision-cap-reason-action")) return;
          setForkModuleSelected(mod.id, !toggles[mod.toggleKey], {stayOnId: "modules"});
        });
        moduleCardControls[mod.id] = {card: mCard, checkbox: cb, capBadge, capReasons};
        gGrid.append(mCard);
      }
      grpSec.append(gGrid);
      modulesGroupsWrap.append(grpSec);
    }
    modulesContent.append(modulesGroupsWrap);

    const providerChoicesBox = document.createElement("section");
    providerChoicesBox.id = "provision-provider-choices";
    providerChoicesBox.className = "provision-provider-choices";
    providerChoicesBox.hidden = true;
    modulesContent.append(providerChoicesBox);

    const renderCapabilityGuidance = () => {
      if (!capApi) return;
      const env = capState.preview || capState.envelope;
      if (!capState.supported || !env) {
        capBanner.hidden = true;
        providerChoicesBox.hidden = true;
        providerChoicesBox.replaceChildren();
        for (const modId of Object.keys(moduleCardControls)) {
          const ctrl = moduleCardControls[modId];
          if (ctrl.capBadge) ctrl.capBadge.hidden = true;
          if (ctrl.capReasons) {
            ctrl.capReasons.hidden = true;
            ctrl.capReasons.replaceChildren();
          }
          ctrl.card?.classList.remove("is-cap-blocked", "is-cap-disabled");
        }
        return;
      }

      capBanner.hidden = false;
      capBanner.className = `provision-cap-banner${env.valid === false ? " is-blocked" : " is-ready"}`;
      capBanner.textContent = env.valid === false
        ? t("setup.cap.bannerBlocked", "서버 기능 의존성 판정에서 확인이 필요한 항목이 있습니다. 아래 안내를 확인해 주세요.")
        : t("setup.cap.bannerReady", "서버 기능 카탈로그 기준으로 선택 가능 여부와 의존성을 표시하고 있습니다.");

      const featById = env.featureById;
      for (const modId of Object.keys(moduleCardControls)) {
        const ctrl = moduleCardControls[modId];
        const feat = featById instanceof Map ? featById.get(modId) : featById?.[modId];
        if (!feat) {
          if (ctrl.capBadge) ctrl.capBadge.hidden = true;
          if (ctrl.capReasons) {
            ctrl.capReasons.hidden = true;
            ctrl.capReasons.replaceChildren();
          }
          ctrl.card?.classList.remove("is-cap-blocked", "is-cap-disabled");
          continue;
        }
        const st = feat.effective_state || "unknown";
        if (ctrl.capBadge) {
          ctrl.capBadge.hidden = false;
          ctrl.capBadge.className = `provision-cap-state-badge is-${st}`;
          ctrl.capBadge.dataset.capState = st;
          ctrl.capBadge.textContent = t(`setup.cap.state.${st}`, st);
        }
        ctrl.card?.classList.toggle("is-cap-blocked", st === "blocked");
        ctrl.card?.classList.toggle("is-cap-disabled", st === "disabled");

        if (ctrl.capReasons) {
          ctrl.capReasons.replaceChildren();
          const reasons = Array.isArray(feat.reasons) ? feat.reasons : [];
          if (reasons.length === 0) {
            ctrl.capReasons.hidden = true;
          } else {
            ctrl.capReasons.hidden = false;
            for (const r of reasons) {
              const row = document.createElement("div");
              row.className = `provision-cap-reason is-${st}`;
              if (r.code) row.dataset.reasonCode = r.code;
              const msg = document.createElement("span");
              msg.className = "provision-cap-reason-text";
              msg.textContent = r.message || r.code || "";
              row.append(msg);
              const guidance = r.remediation || "";
              if (guidance) {
                const rem = document.createElement("small");
                rem.className = "provision-cap-reason-remediation";
                rem.textContent = guidance;
                row.append(rem);
              }
              const targetFeatureId = r.target_id || r.feature_id || "";
              if (targetFeatureId && moduleCardControls[targetFeatureId]) {
                const act = document.createElement("button");
                act.type = "button";
                act.className = "provision-cap-reason-action";
                act.textContent = t("setup.cap.action.enableFeature", "{id} 함께 선택", {id: targetFeatureId});
                act.onclick = (ev) => {
                  ev.stopPropagation();
                  setForkModuleSelected(targetFeatureId, true, {stayOnId: "modules"});
                };
                row.append(act);
              } else if (r.action_path || feat.later_path) {
                const targetPath = r.action_path || feat.later_path;
                const pathHint = document.createElement("span");
                pathHint.className = "provision-cap-reason-path";
                pathHint.textContent = t("setup.cap.action.laterPath", "설정 경로: {path}", {path: targetPath});
                row.append(pathHint);
              }
              ctrl.capReasons.append(row);
            }
          }
        }
      }

      const selMap = selectedModulesFromToggles(toggles, featureCatalog, featureOpts);
      const multiProvs = capApi.resolveMultiProviderCapabilities(env, selMap);
      providerChoicesBox.replaceChildren();
      if (multiProvs.length === 0) {
        providerChoicesBox.hidden = true;
      } else {
        providerChoicesBox.hidden = false;
        const pTitle = document.createElement("h5");
        pTitle.textContent = t("setup.cap.provider.title", "제공자 명시 선택");
        const pDesc = document.createElement("p");
        pDesc.className = "panel-sub";
        pDesc.textContent = t("setup.cap.provider.desc", "동일 기능을 제공하는 구성 요소가 여러 개입니다. 사용할 제공자를 직접 선택하세요(자동 선택하지 않습니다).");
        providerChoicesBox.append(pTitle, pDesc);

        const pGrid = document.createElement("div");
        pGrid.className = "form-grid provision-provider-grid";
        for (const mp of multiProvs) {
          const capKey = mp.capability;
          const curChoice = String(capState.providerChoices[capKey] || "").trim();
          const sel = document.createElement("md-outlined-select");
          sel.id = `prov-provider-${capKey.replace(/[^a-zA-Z0-9_-]/g, "_")}`;
          sel.dataset.providerCap = capKey;
          sel.setAttribute("label", `${capKey} *`);
          sel.setAttribute("required", "");
          const optList = [
            {value: "", label: t("setup.cap.provider.placeholder", "제공자를 직접 선택하세요 (필수)")},
            ...mp.providers.map(p => ({
              value: p.id,
              label: p.label && p.label !== p.id ? `${p.label} (${p.id})` : p.id,
            })),
          ];
          syncSelectOptions(sel, optList, curChoice);
          sel.addEventListener("change", () => {
            capState.providerChoices[capKey] = String(sel.value || "").trim();
            clearStepErrors("modules");
            refreshCapabilityPreview();
          });
          pGrid.append(sel);
        }
        providerChoicesBox.append(pGrid);
      }
      syncStageCapabilityUI();
    };

    let capPreviewSeq = 0;
    const refreshCapabilityPreview = async () => {
      if (!capApi || !capState.supported) return;
      const seq = ++capPreviewSeq;
      const ep = capApi.capabilityEndpoints(wizard.mode, {
        zone: typeof zone !== "undefined" ? zone : "secure",
        workspaceId: typeof workspaceID !== "undefined" ? workspaceID : "",
        startMode: wizard.startMode || "standalone",
      });
      const payload = capApi.buildCapabilityPreviewPayload({
        mode: wizard.mode,
        startMode: wizard.startMode || "standalone",
        zone: typeof zone !== "undefined" ? zone : "secure",
        workspaceId: typeof workspaceID !== "undefined" ? workspaceID : "",
        selectedModules: selectedModulesFromToggles(toggles, featureCatalog, featureOpts),
        providerChoices: capState.providerChoices,
        stageKind: capState.stageKind,
      });
      try {
        const raw = await setupFetch(ep.preview, {
          method: "POST",
          headers: {"Content-Type": "application/json"},
          body: JSON.stringify(payload),
        });
        if (seq !== capPreviewSeq) return;
        const parsed = capApi.parseCapabilitiesEnvelope(raw);
        if (parsed.supported) {
          capState.preview = parsed;
          renderCapabilityGuidance();
        }
      } catch { /* preview endpoint optional on older servers */ }
    };

    const loadServerCapabilities = async () => {
      if (!capApi) return;
      capState.loading = true;
      const ep = capApi.capabilityEndpoints(wizard.mode, {
        zone: typeof zone !== "undefined" ? zone : "secure",
        workspaceId: typeof workspaceID !== "undefined" ? workspaceID : "",
        startMode: wizard.startMode || "standalone",
      });
      try {
        const raw = await setupFetch(ep.get);
        const parsed = capApi.parseCapabilitiesEnvelope(raw);
        capState.supported = Boolean(parsed.supported);
        capState.envelope = parsed.supported ? parsed : null;
        capState.preview = null;
      } catch {
        capState.supported = false;
        capState.envelope = null;
        capState.preview = null;
      } finally {
        capState.loading = false;
      }
      if (!isInitial) {
        try {
          const z = typeof zone !== "undefined" && zone ? zone : "secure";
          const st = await setupFetch(`/api/settings?zone=${encodeURIComponent(z)}`);
          const reposMap = st?.repos || st?.config?.repos || {};
          if (reposMap && typeof reposMap === "object" && !Array.isArray(reposMap)) {
            capState.existingRepoIds = Object.keys(reposMap).filter(Boolean);
          } else if (Array.isArray(reposMap)) {
            capState.existingRepoIds = reposMap.map(r => String(r?.id || r || "").trim()).filter(Boolean);
          }
          syncSeatRepoOptions();
        } catch { /* ignore if settings unavailable */ }
      }
      renderCapabilityGuidance();
      if (capState.supported) {
        await refreshCapabilityPreview();
      }
    };

    if (!isInitial) {
      const nodeExtNote = document.createElement("p");
      nodeExtNote.id = "provision-node-ext-note";
      nodeExtNote.className = "provision-node-ext-note";
      nodeExtNote.textContent = t("setup.modules.nodeExtNote", "모델 엔드포인트와 Obsidian Vault는 노드 공용 설정입니다. 필요 시 /settings에서 한 번 등록해 모든 워크스페이스 컴패니언에서 공유할 수 있습니다.");
      modulesContent.append(nodeExtNote);
    }

    // --- Fork Step: repo (Dynamic Multi-Repo Rows) ---
    const repoContent = makeStepCard(stepById.repo, stepIndexOf("repo"));
    const reposList = document.createElement("div");
    reposList.id = "provision-repos-list";
    reposList.className = "provision-dyn-list";
    repoContent.append(reposList);

    const reindexRepoRows = () => {
      repoEntries.forEach((entry, idx) => {
        const idKey = idx === 0 ? "prov-repo-id" : `prov-repo-id-${idx}`;
        const pathKey = idx === 0 ? "prov-repo-path" : `prov-repo-path-${idx}`;
        entry.idField.id = idKey;
        entry.pathField.id = pathKey;
        fields[idKey] = entry.idField;
        fields[pathKey] = entry.pathField;
        entry.titleEl.textContent = t("setup.repo.rowTitle", "저장소 #{num}", {num: idx + 1});
        entry.removeBtn.hidden = repoEntries.length <= 1;
      });
      syncSeatRepoOptions();
    };

    const addRepoRow = (initial = {}, animate = false) => {
      const idx = repoEntries.length;
      const row = document.createElement("div");
      row.className = `provision-dyn-row${animate ? " is-row-entering" : ""}`;

      const rHead = document.createElement("div");
      rHead.className = "provision-dyn-row-head";
      const rTitle = document.createElement("span");
      rTitle.className = "provision-dyn-row-title";
      const rmBtn = document.createElement("md-text-button");
      rmBtn.type = "button";
      rmBtn.className = "provision-row-remove";
      rmBtn.textContent = t("setup.row.remove", "삭제");
      rHead.append(rTitle, rmBtn);

      const grid = document.createElement("div");
      grid.className = "form-grid";
      const idKey = idx === 0 ? "prov-repo-id" : `prov-repo-id-${idx}`;
      const pathKey = idx === 0 ? "prov-repo-path" : `prov-repo-path-${idx}`;
      const idField = addText(
        grid,
        idKey,
        t("setup.field.repoId", "저장소 ID"),
        initial.id || "",
        {
          required: true,
          placeholder: "my-app",
          supportingText: t("setup.hint.repoId", "내부 저장소 식별자"),
          onInput: () => syncSeatRepoOptions(),
        }
      );
      const pathField = addText(
        grid,
        pathKey,
        t("setup.field.repoPath", "로컬 Git 저장소 경로"),
        initial.path || "",
        {
          required: true,
          placeholder: "~/IdeaProjects/my-app",
          supportingText: t("setup.hint.repoPath", ".git이 있는 호스트 절대 경로 또는 ~/"),
          onInput: () => syncSeatRepoOptions(),
        }
      );

      row.append(rHead, grid);
      reposList.append(row);
      const entry = {row, titleEl: rTitle, removeBtn: rmBtn, idField, pathField};
      repoEntries.push(entry);

      rmBtn.onclick = () => {
        if (repoEntries.length <= 1) return;
        const removeNow = () => {
          const pos = repoEntries.indexOf(entry);
          if (pos >= 0) repoEntries.splice(pos, 1);
          row.remove();
          reindexRepoRows();
        };
        row.classList.add("is-row-leaving");
        setTimeout(removeNow, 140);
      };

      reindexRepoRows();
      if (animate) idField.focus?.();
      return entry;
    };
    addRepoRow({}, false);

    const repoActions = document.createElement("div");
    repoActions.className = "provision-dyn-actions";
    const addRepoBtn = document.createElement("md-outlined-button");
    addRepoBtn.id = "provision-add-repo-btn";
    addRepoBtn.type = "button";
    addRepoBtn.textContent = t("setup.repo.addBtn", "+ 저장소 추가");
    addRepoBtn.onclick = () => addRepoRow({}, true);
    repoActions.append(addRepoBtn);
    repoContent.append(repoActions);

    stageCapCtrl = buildProvisionIntegrationSteps({
      isInitial, stepById, stepIndexOf, makeStepCard, addText, addSelect, syncSelectOptions, fields, seatEntries, stageEntries, provState, harnessSelectOptions, syncSeatRepoOptions, clearFieldError,
      capApi, capState, toggles, wizard, setForkModuleSelected, syncWizardView, collectRepoRows, collectStageRows, refreshCapabilityPreview, clearStepErrors,
    });
    const { reindexSeatRows, addSeatRow, reindexStageRows, addStageRow, updateStageRunnersReadOnly } = stageCapCtrl;

    // Dynamic declarative step cards for non-builtin / extension features
    for (const mod of modeForkModules) {
      const stepId = mod.step_id || mod.id;
      if (stepCards[stepId] || !stepById[stepId]) continue;
      const extContent = makeStepCard(stepById[stepId], stepIndexOf(stepId));
      const extNote = document.createElement("p");
      extNote.className = "panel-sub provision-ext-preview-note";
      extNote.textContent = t("setup.ext.localPreviewNote", "이 확장 항목은 온보딩 미리보기 전용이며 서버 설정 요청에는 전송되지 않습니다.");
      extContent.append(extNote);
    }

    // --- Join Step: review (Auto Dry-Run Banner + Readiness Diagnostics + Inline Verification Badges) ---
    const reviewContent = makeStepCard(stepById.review, stepIndexOf("review"));
    reviewContent.className = "provision-review-pane";

    const verifyBanner = document.createElement("div");
    verifyBanner.id = "provision-verify-banner";
    verifyBanner.className = "provision-verify-banner is-running";
    const verifyIcon = document.createElement("span");
    verifyIcon.className = "provision-verify-icon";
    verifyIcon.setAttribute("aria-hidden", "true");
    const initVerifySvg = typeof window !== "undefined" && window.__nervIcons?.svg("arrows-rotate", { style: "regular", size: "md" });
    if (initVerifySvg) verifyIcon.append(initVerifySvg);
    const verifyCopy = document.createElement("div");
    verifyCopy.className = "provision-verify-copy";
    const verifyTitle = document.createElement("strong");
    verifyTitle.id = "provision-verify-title";
    verifyTitle.textContent = t("setup.review.verify.runningTitle", "구성 사전 검증 중…");
    const verifyDesc = document.createElement("span");
    verifyDesc.id = "provision-verify-desc";
    verifyDesc.textContent = t("setup.review.verify.runningDesc", "경로, 커넥터, 컴패니언 유효성을 자동으로 확인하고 있습니다.");
    verifyCopy.append(verifyTitle, verifyDesc);
    verifyBanner.append(verifyIcon, verifyCopy);

    const readinessBox = document.createElement("div");
    readinessBox.id = "provision-readiness-box";
    readinessBox.className = "provision-readiness-box";
    readinessBox.hidden = true;

    const reviewSummary = document.createElement("div");
    reviewSummary.id = "provision-review-summary";
    reviewSummary.className = "provision-review-summary";
    const checksBox = document.createElement("div");
    checksBox.id = "provision-checks";
    checksBox.className = "provision-checks";
    const statusMsg = document.createElement("p");
    statusMsg.id = "provision-status";
    statusMsg.className = "panel-sub";
    reviewContent.append(verifyBanner, readinessBox, reviewSummary, checksBox, statusMsg);

    // --- Sticky Footer ---
    const footer = document.createElement("footer");
    footer.className = "provision-footer";
    footer.hidden = isInitial && !activeSetupToken;

    const prevBtn = document.createElement("md-outlined-button");
    prevBtn.id = "provision-prev-btn";
    prevBtn.type = "button";
    prevBtn.textContent = t("setup.wizard.prev", "← 이전");
    if (typeof nervIcon === "function") {
      const prevIc = nervIcon("arrow-left", { size: "sm" });
      if (prevIc) { prevIc.setAttribute("slot", "icon"); prevBtn.prepend(prevIc); }
    }
    prevBtn.onclick = () => {
      stepProvisionWizard(wizard, "prev");
      syncWizardView("back");
    };

    const footerMeta = document.createElement("span");
    footerMeta.id = "provision-footer-meta";
    footerMeta.className = "provision-footer-meta";

    const footerRight = document.createElement("div");
    footerRight.className = "provision-footer-actions";

    const skipBtn = document.createElement("md-text-button");
    skipBtn.id = "provision-skip-btn";
    skipBtn.type = "button";
    skipBtn.textContent = t("setup.wizard.dropModule", "이번엔 제외하고 넘어가기");
    skipBtn.onclick = () => {
      const cur = wizard.steps[wizard.index];
      if (!cur || cur.phase !== "fork") return;
      const mod = getForkModulesForMode(wizard.mode, wizard.startMode || "standalone", featureCatalog, featureOpts)
        .find(m => m.id === (cur.featureId || cur.id));
      if (mod) {
        toggles[mod.toggleKey] = false;
        clearStepErrors(cur.id);
        const ctrl = moduleCardControls[mod.id];
        if (ctrl) {
          ctrl.checkbox.checked = false;
          ctrl.card.classList.remove("is-selected");
        }
      }
      stepProvisionWizard(wizard, "drop");
      for (const m of getForkModulesForMode(wizard.mode, wizard.startMode || "standalone", featureCatalog, featureOpts)) {
        if (!wizard.selectedModules[m.id] && toggles[m.toggleKey]) {
          toggles[m.toggleKey] = false;
          const depCtrl = moduleCardControls[m.id];
          if (depCtrl) {
            depCtrl.checkbox.checked = false;
            depCtrl.card.classList.remove("is-selected");
          }
        }
      }
      syncWizardView("drop");
    };

    const nextBtn = document.createElement("md-filled-button");
    nextBtn.id = "provision-next-btn";
    nextBtn.type = "button";
    nextBtn.textContent = t("setup.wizard.next", "다음 →");
    if (typeof nervIcon === "function") {
      const nextIc = nervIcon("arrow-right", { size: "sm" });
      if (nextIc) { nextIc.setAttribute("slot", "icon"); nextBtn.setAttribute("trailing-icon", ""); nextBtn.append(nextIc); }
    }
    nextBtn.onclick = () => {
      const cur = wizard.steps[wizard.index];
      if (!checkAndShowStepErrors(cur.id)) return;
      if (isInitial && cur.id === "agent") {
        activateSetupDockBridge();
      }
      stepProvisionWizard(wizard, "next");
      syncWizardView("forward");
    };

    const dryBtn = document.createElement("md-outlined-button");
    dryBtn.id = "provision-dry-run-btn";
    dryBtn.type = "button";
    dryBtn.hidden = true;
    dryBtn.textContent = t("setup.review.verify.retryBtn", "다시 검증");

    const applyBtn = document.createElement("md-filled-button");
    applyBtn.id = "provision-apply-btn";
    applyBtn.type = "button";
    applyBtn.textContent = isInitial
      ? t("setup.applyInitialBtn", "구성 적용 및 NERV 시작")
      : t("setup.applyWorkspaceBtn", "워크스페이스 일괄 생성");

    footerRight.append(skipBtn, nextBtn, dryBtn, applyBtn);
    footer.append(prevBtn, footerMeta, footerRight);
    shell.append(footer);


    reviewCtrl = initProvisionReviewAndLifecycle({
      mode, isInitial, opts, toggles, wizard, provState, capApi, capState, loadServerCapabilities, refreshCapabilityPreview, renderCapabilityGuidance, syncStageCapabilityUI, overlay, stepPill, allHelpBtn, stepper, body, syncContextAside, fields, stepCards, stepHeadings, stepWhatEls, stepPhaseBadges, toggleControls, moduleCardControls, moduleGroupSections, featureCatalog, featureOpts, clearFieldError, collectRepoRows, collectSeatRows, collectStageRows, checkAndShowStepErrors, repoEntries, seatEntries, stageEntries, setForkModuleSelected, syncSeatRepoOptions, syncAllHarnessSelects, harnessBadges, wsModeBlock, joinPublishSeatsCb, joinSendHandoffsCb, modulesSummary, reindexRepoRows, addRepoRow, reindexSeatRows, addSeatRow, reindexStageRows, addStageRow, updateStageRunnersReadOnly, verifyBanner, verifyIcon, verifyTitle, verifyDesc, readinessBox, reviewSummary, checksBox, statusMsg, prevBtn, footerMeta, skipBtn, nextBtn, dryBtn, applyBtn,
    });
    return overlay;
  }
