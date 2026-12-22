
  // --- Setup & Workspace Provisioning Engine (CASE-NERV-321 / CASE-NERV-330) ---
  // Single source of onboarding guidance shared by both:
  //   - mode="initial" (/setup): 7-step wizard (includes node tier & admin) with concise step banners + NERV UI Guide tours
  //   - mode="workspace" (/workspaces/new): 6-step wizard (omits node tier) with collapsible AI assistant + ? NERV UI Guide tours
  const PROVISION_GUIDE_SECTIONS = [
    {
      id: "node",
      initialOnly: true,
      optional: false,
      titleKey: "setup.sec.node.title",
      whatKey: "setup.sec.node.what",
      defineKey: "setup.sec.node.define",
      workflowKey: "setup.sec.node.workflow",
    },
    {
      id: "repo",
      optional: false,
      titleKey: "setup.sec.repo.title",
      whatKey: "setup.sec.repo.what",
      defineKey: "setup.sec.repo.define",
      workflowKey: "setup.sec.repo.workflow",
    },
    {
      id: "connector",
      optional: true,
      titleKey: "setup.sec.connector.title",
      whatKey: "setup.sec.connector.what",
      defineKey: "setup.sec.connector.define",
      workflowKey: "setup.sec.connector.workflow",
    },
    {
      id: "endpoint",
      optional: true,
      titleKey: "setup.sec.endpoint.title",
      whatKey: "setup.sec.endpoint.what",
      defineKey: "setup.sec.endpoint.define",
      workflowKey: "setup.sec.endpoint.workflow",
    },
    {
      id: "seats",
      optional: true,
      titleKey: "setup.sec.seats.title",
      whatKey: "setup.sec.seats.what",
      defineKey: "setup.sec.seats.define",
      workflowKey: "setup.sec.seats.workflow",
    },
    {
      id: "stages",
      optional: true,
      titleKey: "setup.sec.stages.title",
      whatKey: "setup.sec.stages.what",
      defineKey: "setup.sec.stages.define",
      workflowKey: "setup.sec.stages.workflow",
    },
  ];

  function createProvisionGuideVisibility(mode) {
    const isInitial = mode === "initial";
    const vis = Object.create(null);
    for (const sec of PROVISION_GUIDE_SECTIONS) {
      vis[sec.id] = isInitial;
    }
    return vis;
  }

  function getProvisionSteps(mode) {
    const isInitial = mode === "initial";
    const base = PROVISION_GUIDE_SECTIONS
      .filter(sec => isInitial || !sec.initialOnly)
      .map(sec => ({
        id: sec.id,
        optional: Boolean(sec.optional),
        titleKey: sec.titleKey,
        shortKey: `setup.wizard.step.${sec.id}`,
        whatKey: sec.whatKey,
        defineKey: sec.defineKey,
        workflowKey: sec.workflowKey,
      }));
    base.push({
      id: "review",
      optional: false,
      titleKey: "setup.wizard.step.review.title",
      shortKey: "setup.wizard.step.review",
      whatKey: "setup.wizard.step.review.what",
      defineKey: "setup.wizard.step.review.define",
      workflowKey: "setup.wizard.step.review.workflow",
    });
    return base;
  }

  function createProvisionWizardState(mode) {
    const steps = getProvisionSteps(mode);
    return {
      mode: mode === "initial" ? "initial" : "workspace",
      steps,
      index: 0,
      visited: {[steps[0].id]: true},
      skipped: {},
    };
  }

  function stepProvisionWizard(state, action, targetId) {
    if (!state || !Array.isArray(state.steps) || state.steps.length === 0) return state;
    const lastIdx = state.steps.length - 1;
    const cur = state.steps[state.index];
    if (action === "next" && state.index < lastIdx) {
      delete state.skipped[cur.id];
      state.index += 1;
    } else if (action === "skip" && cur && cur.optional && state.index < lastIdx) {
      state.skipped[cur.id] = true;
      state.index += 1;
    } else if (action === "prev" && state.index > 0) {
      state.index -= 1;
    } else if (action === "goto") {
      const idx = typeof targetId === "number"
        ? targetId
        : state.steps.findIndex(s => s.id === targetId);
      if (idx >= 0 && idx <= lastIdx) {
        state.index = idx;
      }
    }
    const nextStep = state.steps[state.index];
    if (nextStep) state.visited[nextStep.id] = true;
    return state;
  }

  function buildProvisionGuideTourSteps(mode, scope, currentStepId) {
    const steps = getProvisionSteps(mode);
    const catalog = {
      node: [
        {stepId: "node", selector: "#prov-tier", msgKey: "setup.tour.node.tier"},
        {stepId: "node", selector: "#prov-admin-user", msgKey: "setup.tour.node.admin"},
      ],
      repo: [
        {stepId: "repo", selector: "#prov-ws-id", msgKey: "setup.tour.repo.ws"},
        {stepId: "repo", selector: "#prov-repo-path", msgKey: "setup.tour.repo.path"},
      ],
      connector: [
        {stepId: "connector", selector: "#prov-conn-repo", msgKey: "setup.tour.connector.repo"},
        {stepId: "connector", selector: "#prov-conn-auth", msgKey: "setup.tour.connector.auth"},
      ],
      endpoint: [
        {stepId: "endpoint", selector: "#prov-ep-url", msgKey: "setup.tour.endpoint.url"},
        {stepId: "endpoint", selector: "#prov-vault-path", msgKey: "setup.tour.endpoint.vault"},
      ],
      seats: [
        {stepId: "seats", selector: "#prov-seat-delegate", msgKey: "setup.tour.seats.delegate"},
        {stepId: "seats", selector: "#prov-seat-inst", msgKey: "setup.tour.seats.inst"},
      ],
      stages: [
        {stepId: "stages", selector: "#prov-stage-staging", msgKey: "setup.tour.stages.pipeline"},
      ],
      review: [
        {stepId: "review", selector: "#provision-review-summary", msgKey: "setup.tour.review.summary"},
        {stepId: "review", selector: "#provision-dry-run-btn", msgKey: "setup.tour.review.apply"},
      ],
    };

    if (scope === "step" && currentStepId && catalog[currentStepId]) {
      return catalog[currentStepId].slice();
    }
    const startIdx = (currentStepId && currentStepId !== "review")
      ? Math.max(0, steps.findIndex(s => s.id === currentStepId))
      : 0;
    const out = [];
    for (let i = startIdx; i < steps.length; i++) {
      const items = catalog[steps[i].id] || [];
      for (const item of items) out.push(item);
    }
    return out;
  }

  let activeSetupToken = "";

  async function setupFetch(path, options = {}) {
    const headers = {...(options.headers || {})};
    if (activeSetupToken) {
      headers["X-Nerv-Setup-Token"] = activeSetupToken;
    }
    return request(path, {...options, headers});
  }

  function openProvisioningModal(mode = "workspace", opts = {}) {
    const isInitial = mode === "initial";
    const existing = $("nerv-provision-overlay");
    if (existing) existing.remove();
    if (typeof hideGuideOverlay === "function") hideGuideOverlay();

    if (!isInitial && !opts.fromRoute && appPath() !== "/workspaces/new") {
      history.pushState(null, "", buildAppURL("/workspaces/new"));
    } else if (isInitial && appPath() !== "/setup") {
      history.replaceState(null, "", buildAppURL("/setup"));
    }

    const wizard = createProvisionWizardState(isInitial ? "initial" : "workspace");
    let assistantOpen = isInitial && (typeof window === "undefined" || window.innerWidth >= 1100);
    let tourRunning = false;

    const overlay = document.createElement("div");
    overlay.id = "nerv-provision-overlay";
    overlay.className = `provision-overlay is-${isInitial ? "initial" : "workspace"}`;
    overlay.dataset.mode = isInitial ? "initial" : "workspace";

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
      ? t("setup.initialSub", "단계별로 핵심 설정을 확인하며 노드와 첫 워크스페이스를 구성합니다. 상세 안내는 ? 가이드 투어로 바로 볼 수 있습니다.")
      : t("setup.workspaceSub", "필요한 단계만 빠르게 구성하고 선택 단계는 건너뛸 수 있습니다. 항목별 설명은 ? 가이드 투어로 확인하세요.");
    titleWrap.append(titleRow, sub);
    header.append(titleWrap);

    const headActions = document.createElement("div");
    headActions.className = "provision-header-actions";

    const allHelpBtn = document.createElement("md-outlined-button");
    allHelpBtn.id = "provision-toggle-all-help";
    allHelpBtn.className = "provision-help-btn";
    allHelpBtn.type = "button";
    allHelpBtn.textContent = "? " + t("setup.helpAll", "전체 설명");
    headActions.append(allHelpBtn);

    const assistantToggleBtn = document.createElement("md-outlined-button");
    assistantToggleBtn.id = "provision-assistant-toggle";
    assistantToggleBtn.className = "provision-assistant-toggle";
    assistantToggleBtn.type = "button";
    headActions.append(assistantToggleBtn);

    if (!isInitial) {
      const closeBtn = document.createElement("md-text-button");
      closeBtn.id = "provision-close-btn";
      closeBtn.type = "button";
      closeBtn.textContent = t("shell.close", "닫기");
      closeBtn.onclick = () => {
        if (typeof hideGuideOverlay === "function") hideGuideOverlay();
        overlay.remove();
        if (appPath() === "/workspaces/new") {
          if (history.length > 1) history.back();
          else go("/settings");
        }
      };
      headActions.append(closeBtn);
    }
    header.append(headActions);
    shell.append(header);

    // --- Top Stepper ---
    const stepper = document.createElement("nav");
    stepper.id = "provision-stepper";
    stepper.className = "provision-stepper";
    stepper.setAttribute("aria-label", t("setup.wizard.stepperAria", "프로비저닝 단계"));
    stepper.hidden = isInitial && !activeSetupToken;
    const stepButtons = Object.create(null);
    wizard.steps.forEach((step, idx) => {
      const btn = document.createElement("button");
      btn.type = "button";
      btn.className = "provision-step-btn";
      btn.dataset.stepId = step.id;
      const num = document.createElement("span");
      num.className = "provision-step-num";
      num.textContent = String(idx + 1);
      const lbl = document.createElement("span");
      lbl.className = "provision-step-label";
      lbl.textContent = t(step.shortKey, step.id);
      btn.append(num, lbl);
      btn.onclick = () => {
        stepProvisionWizard(wizard, "goto", step.id);
        syncWizardView();
      };
      stepButtons[step.id] = btn;
      stepper.append(btn);
    });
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

    // Main pane: Step-focused wizard form
    const formPane = document.createElement("div");
    formPane.className = "provision-form-pane";
    split.append(formPane);

    // Collapsible right-side pane: Temporary interactive provisioning assistant
    const chatPane = document.createElement("aside");
    chatPane.id = "provision-chat-pane";
    chatPane.className = "provision-chat-pane";
    const chatHead = document.createElement("div");
    chatHead.className = "provision-chat-head";
    const chatTitleRow = document.createElement("div");
    chatTitleRow.className = "provision-chat-title-row";
    const chatTitle = document.createElement("h3");
    chatTitle.textContent = t("setup.chatTitle", "프로비저닝 가이드 에이전트 (읽기 전용)");
    const chatHideBtn = document.createElement("button");
    chatHideBtn.type = "button";
    chatHideBtn.className = "provision-chat-close";
    chatHideBtn.setAttribute("aria-label", t("setup.wizard.hideAssistant", "어시스턴트 접기"));
    chatHideBtn.textContent = "×";
    chatHideBtn.onclick = () => {
      assistantOpen = false;
      syncAssistantPane();
    };
    chatTitleRow.append(chatTitle, chatHideBtn);
    const harnessBadges = document.createElement("div");
    harnessBadges.id = "provision-harness-badges";
    harnessBadges.className = "provision-harness-badges";
    chatHead.append(chatTitleRow, harnessBadges);

    const chatLog = document.createElement("div");
    chatLog.id = "provision-chat-log";
    chatLog.className = "provision-chat-log";

    const appendChat = (role, text) => {
      const bubble = document.createElement("div");
      bubble.className = `provision-chat-msg is-${role}`;
      bubble.textContent = text;
      chatLog.append(bubble);
      chatLog.scrollTop = chatLog.scrollHeight;
    };

    const chatForm = document.createElement("form");
    chatForm.className = "provision-chat-form";
    const chatInput = document.createElement("md-outlined-text-field");
    chatInput.id = "provision-chat-input";
    chatInput.setAttribute("label", t("setup.chatPlaceholder", "저장소 경로 또는 구성 요청 입력 (예: ~/IdeaProjects/my-app)"));
    const chatSend = document.createElement("md-filled-tonal-button");
    chatSend.id = "provision-chat-send";
    chatSend.type = "submit";
    chatSend.textContent = t("dock.send", "전송");
    chatForm.append(chatInput, chatSend);
    chatPane.append(chatHead, chatLog, chatForm);
    split.append(chatPane);

    const syncAssistantPane = () => {
      chatPane.hidden = !assistantOpen;
      split.classList.toggle("is-assistant-open", assistantOpen);
      split.classList.toggle("is-assistant-collapsed", !assistantOpen);
      assistantToggleBtn.textContent = assistantOpen
        ? t("setup.wizard.hideAssistant", "어시스턴트 접기")
        : t("setup.wizard.showAssistant", "AI 어시스턴트");
      assistantToggleBtn.setAttribute("aria-expanded", String(assistantOpen));
    };
    assistantToggleBtn.onclick = () => {
      assistantOpen = !assistantOpen;
      syncAssistantPane();
    };

    // --- Step Sections ---
    const fields = Object.create(null);
    const stepCards = Object.create(null);
    const makeStepCard = (stepMeta) => {
      const card = document.createElement("section");
      card.className = "provision-section";
      card.dataset.section = stepMeta.id;
      const sh = document.createElement("div");
      sh.className = "provision-section-head";
      const headLeft = document.createElement("div");
      headLeft.className = "provision-section-title-group";
      const h = document.createElement("h4");
      h.textContent = t(stepMeta.titleKey, stepMeta.id);
      headLeft.append(h);
      if (stepMeta.optional) {
        const optBadge = document.createElement("span");
        optBadge.className = "provision-optional-badge";
        optBadge.textContent = t("setup.wizard.optionalBadge", "선택 단계");
        headLeft.append(optBadge);
      }
      const helpBtn = document.createElement("button");
      helpBtn.type = "button";
      helpBtn.className = "provision-help-icon";
      helpBtn.setAttribute("aria-label", t("setup.helpSection", "이 단계 가이드 투어 보기"));
      helpBtn.title = t("setup.helpSection", "이 단계 가이드 투어 보기");
      helpBtn.textContent = "?";
      helpBtn.onclick = () => runProvisionGuideTour("step", stepMeta.id);
      sh.append(headLeft, helpBtn);
      card.append(sh);

      // Concise 1-2 line onboarding banner (full field-by-field explanations launch via NERV UI Guide)
      const banner = document.createElement("div");
      banner.className = "provision-step-banner";
      const bannerText = document.createElement("p");
      bannerText.className = "provision-step-banner-text";
      bannerText.textContent = t(stepMeta.whatKey, "");
      const bannerBtn = document.createElement("button");
      bannerBtn.type = "button";
      bannerBtn.className = "provision-step-tour-link";
      bannerBtn.textContent = t("setup.wizard.startStepTour", "이 단계 가이드 투어 →");
      bannerBtn.onclick = () => runProvisionGuideTour("step", stepMeta.id);
      banner.append(bannerText, bannerBtn);
      card.append(banner);

      const grid = document.createElement("div");
      grid.className = "form-grid";
      card.append(grid);
      formPane.append(card);
      stepCards[stepMeta.id] = card;
      return grid;
    };

    const addText = (parent, id, label, val = "", type = "text", spanFull = false) => {
      const el = document.createElement("md-outlined-text-field");
      el.id = id;
      el.setAttribute("label", label);
      if (type !== "text") el.setAttribute("type", type);
      if (spanFull) el.className = "form-span-full";
      el.value = val;
      parent.append(el);
      fields[id] = el;
      return el;
    };

    let selectedHarness = "";
    const stepById = Object.fromEntries(wizard.steps.map(s => [s.id, s]));

    if (isInitial && stepById.node) {
      const nodeGrid = makeStepCard(stepById.node);
      addText(nodeGrid, "prov-tier", t("setup.field.tier", "보안 티어 (hybrid-zones / vpc-private / airgapped)"), "hybrid-zones", "text", true);
      addText(nodeGrid, "prov-admin-user", t("setup.field.adminUser", "초기 관리자 아이디 (선택)"), "admin");
      addText(nodeGrid, "prov-admin-pass", t("setup.field.adminPass", "초기 관리자 비밀번호 (8자 이상, 선택)"), "", "password");
    }

    const repoGrid = makeStepCard(stepById.repo);
    addText(repoGrid, "prov-ws-id", t("setup.field.wsId", "워크스페이스 ID"), "");
    addText(repoGrid, "prov-ws-name", t("setup.field.wsName", "워크스페이스 이름"), "");
    addText(repoGrid, "prov-repo-id", t("setup.field.repoId", "저장소 ID"), "");
    addText(repoGrid, "prov-repo-path", t("setup.field.repoPath", "로컬 Git 저장소 경로"), "");

    const connGrid = makeStepCard(stepById.connector);
    addText(connGrid, "prov-conn-name", t("setup.field.connName", "GitHub 커넥터 이름 (선택)"), "");
    addText(connGrid, "prov-conn-repo", t("setup.field.connRepo", "GitHub 저장소 (owner/repo)"), "");
    addText(connGrid, "prov-conn-auth", t("setup.field.connAuth", "인증 환경변수 (예: GITHUB_TOKEN)"), "GITHUB_TOKEN", "text", true);

    const epGrid = makeStepCard(stepById.endpoint);
    addText(epGrid, "prov-ep-name", t("setup.field.epName", "모델 엔드포인트 이름 (선택)"), "");
    addText(epGrid, "prov-ep-url", t("setup.field.epUrl", "모델 엔드포인트 URL (선택)"), "");
    addText(epGrid, "prov-vault-name", t("setup.field.vaultName", "Obsidian Vault 이름 (선택)"), "");
    addText(epGrid, "prov-vault-path", t("setup.field.vaultPath", "Obsidian Vault 경로 (선택)"), "");

    const seatGrid = makeStepCard(stepById.seats);
    addText(seatGrid, "prov-seat-id", t("setup.field.seatId", "기본 에이전트 좌석 ID"), "");
    addText(seatGrid, "prov-seat-delegate", t("setup.field.seatDelegate", "하네스 (agy / claude / codex / magi / opencode)"), "codex");
    addText(seatGrid, "prov-seat-resp", t("setup.field.seatResp", "담당 업무 (R&R)"), "", "text", true);
    addText(seatGrid, "prov-seat-inst", t("setup.field.seatInst", "행동 지침 초안"), "", "text", true);

    const stageGrid = makeStepCard(stepById.stages);
    addText(stageGrid, "prov-stage-staging", t("setup.field.stageStaging", "스테이징 스테이지 ID (선택)"), "");
    addText(stageGrid, "prov-stage-prod", t("setup.field.stageProd", "운영 스테이지 ID (선택)"), "");

    // --- Final Review Step ---
    const reviewGrid = makeStepCard(stepById.review);
    reviewGrid.className = "provision-review-pane";
    const reviewSummary = document.createElement("div");
    reviewSummary.id = "provision-review-summary";
    reviewSummary.className = "provision-review-summary";
    const checksBox = document.createElement("div");
    checksBox.id = "provision-checks";
    checksBox.className = "provision-checks";
    const statusMsg = document.createElement("p");
    statusMsg.id = "provision-status";
    statusMsg.className = "panel-sub";
    reviewGrid.append(reviewSummary, checksBox, statusMsg);

    // --- Sticky Footer Action Bar ---
    const footer = document.createElement("footer");
    footer.className = "provision-footer";
    footer.hidden = isInitial && !activeSetupToken;

    const prevBtn = document.createElement("md-outlined-button");
    prevBtn.id = "provision-prev-btn";
    prevBtn.type = "button";
    prevBtn.textContent = t("setup.wizard.prev", "← 이전");
    prevBtn.onclick = () => {
      stepProvisionWizard(wizard, "prev");
      syncWizardView();
    };

    const footerMeta = document.createElement("span");
    footerMeta.id = "provision-footer-meta";
    footerMeta.className = "provision-footer-meta";

    const footerRight = document.createElement("div");
    footerRight.className = "provision-footer-actions";

    const skipBtn = document.createElement("md-text-button");
    skipBtn.id = "provision-skip-btn";
    skipBtn.type = "button";
    skipBtn.textContent = t("setup.wizard.skip", "건너뛰기");
    skipBtn.onclick = () => {
      stepProvisionWizard(wizard, "skip");
      syncWizardView();
    };

    const nextBtn = document.createElement("md-filled-button");
    nextBtn.id = "provision-next-btn";
    nextBtn.type = "button";
    nextBtn.textContent = t("setup.wizard.next", "다음 →");
    nextBtn.onclick = () => {
      stepProvisionWizard(wizard, "next");
      syncWizardView();
    };

    const dryBtn = document.createElement("md-outlined-button");
    dryBtn.id = "provision-dry-run-btn";
    dryBtn.type = "button";
    dryBtn.textContent = t("setup.dryRunBtn", "사전 검증 (Dry-Run)");

    const applyBtn = document.createElement("md-filled-button");
    applyBtn.id = "provision-apply-btn";
    applyBtn.type = "button";
    applyBtn.textContent = isInitial
      ? t("setup.applyInitialBtn", "구성 적용 및 NERV 시작")
      : t("setup.applyWorkspaceBtn", "워크스페이스 일괄 생성");

    footerRight.append(skipBtn, nextBtn, dryBtn, applyBtn);
    footer.append(prevBtn, footerMeta, footerRight);
    shell.append(footer);

    const renderReviewSummary = () => {
      reviewSummary.replaceChildren();
      const plan = collectPlan(true);
      const rows = [
        ...(isInitial ? [{
          stepId: "node",
          label: t("setup.wizard.step.node", "노드 기본"),
          value: `${plan.deployment_tier || "hybrid-zones"}${plan.admin_username ? ` · ${plan.admin_username}` : ""}`,
          missing: false,
        }] : []),
        {
          stepId: "repo",
          label: t("setup.wizard.step.repo", "워크스페이스 & 저장소"),
          value: plan.workspace.workspace_id
            ? `${plan.workspace.workspace_id} (${plan.repos[0]?.path || t("setup.wizard.unset", "저장소 미지정")})`
            : t("setup.wizard.missingRequired", "필수 입력 필요"),
          missing: !plan.workspace.workspace_id,
        },
        {
          stepId: "connector",
          label: t("setup.wizard.step.connector", "외부 커넥터"),
          value: plan.integrations[0] ? `${plan.integrations[0].name} (${plan.integrations[0].repo})` : t("setup.wizard.skippedOrEmpty", "미설정 (건너뜀)"),
          missing: false,
        },
        {
          stepId: "endpoint",
          label: t("setup.wizard.step.endpoint", "엔드포인트 & Vault"),
          value: [plan.endpoints[0]?.name, plan.vaults[0]?.name].filter(Boolean).join(", ") || t("setup.wizard.skippedOrEmpty", "미설정 (건너뜀)"),
          missing: false,
        },
        {
          stepId: "seats",
          label: t("setup.wizard.step.seats", "에이전트 좌석"),
          value: plan.seats[0] ? `${plan.seats[0].seat_id} (${plan.seats[0].delegate})` : t("setup.wizard.skippedOrEmpty", "미설정 (건너뜀)"),
          missing: false,
        },
        {
          stepId: "stages",
          label: t("setup.wizard.step.stages", "릴리즈 파이프라인"),
          value: plan.stages.length > 0 ? plan.stages.map(s => s.project_id).join(" → ") : t("setup.wizard.skippedOrEmpty", "미설정 (건너뜀)"),
          missing: false,
        },
      ];
      for (const r of rows) {
        const item = document.createElement("div");
        item.className = `provision-review-row${r.missing ? " is-missing" : ""}`;
        const info = document.createElement("div");
        const k = document.createElement("strong");
        k.textContent = r.label;
        const v = document.createElement("span");
        v.textContent = r.value;
        info.append(k, v);
        const editBtn = document.createElement("button");
        editBtn.type = "button";
        editBtn.className = "provision-review-edit";
        editBtn.textContent = t("setup.wizard.editStep", "수정");
        editBtn.onclick = () => {
          stepProvisionWizard(wizard, "goto", r.stepId);
          syncWizardView();
        };
        item.append(info, editBtn);
        reviewSummary.append(item);
      }
    };

    const syncWizardView = () => {
      const cur = wizard.steps[wizard.index];
      const total = wizard.steps.length;
      const isLast = wizard.index >= total - 1;
      stepPill.textContent = t("setup.wizard.stepCounter", "단계 {step} / {total}", {step: wizard.index + 1, total});
      footerMeta.textContent = `${wizard.index + 1} / ${total} · ${t(cur.shortKey, cur.id)}`;

      wizard.steps.forEach((st, idx) => {
        const card = stepCards[st.id];
        if (card) card.hidden = st.id !== cur.id;
        const btn = stepButtons[st.id];
        if (btn) {
          btn.classList.toggle("is-active", st.id === cur.id);
          btn.classList.toggle("is-done", idx < wizard.index && !wizard.skipped[st.id]);
          btn.classList.toggle("is-skipped", Boolean(wizard.skipped[st.id]));
          btn.setAttribute("aria-current", st.id === cur.id ? "step" : "false");
        }
      });

      prevBtn.disabled = wizard.index === 0;
      skipBtn.hidden = !cur.optional || isLast;
      nextBtn.hidden = isLast;
      dryBtn.hidden = !isLast;
      applyBtn.hidden = !isLast;
      if (isLast) renderReviewSummary();
      body.scrollTop = 0;
    };

    // --- NERV UI Guide (showGuideOverlay) Spotlight Tour ---
    const runProvisionGuideTour = async (scope = "all", targetStepId = "") => {
      if (tourRunning || typeof showGuideOverlay !== "function") return;
      const curStep = wizard.steps[wizard.index];
      const items = buildProvisionGuideTourSteps(wizard.mode, scope, targetStepId || curStep?.id);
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
      }
      if (Array.isArray(draft.repos) && draft.repos[0]) {
        fields["prov-repo-id"].value = draft.repos[0].id || "";
        fields["prov-repo-path"].value = draft.repos[0].path || "";
      }
      if (Array.isArray(draft.integrations) && draft.integrations[0]) {
        fields["prov-conn-name"].value = draft.integrations[0].name || "";
        fields["prov-conn-repo"].value = draft.integrations[0].repo || "";
        fields["prov-conn-auth"].value = draft.integrations[0].auth_env || "GITHUB_TOKEN";
      }
      if (Array.isArray(draft.seats) && draft.seats[0]) {
        fields["prov-seat-id"].value = draft.seats[0].seat_id || "";
        if (draft.seats[0].delegate) fields["prov-seat-delegate"].value = draft.seats[0].delegate;
        fields["prov-seat-resp"].value = draft.seats[0].responsibility || "";
        fields["prov-seat-inst"].value = draft.seats[0].instructions || "";
      }
      if (Array.isArray(draft.stages)) {
        if (draft.stages[0]) fields["prov-stage-staging"].value = draft.stages[0].project_id || "";
        if (draft.stages[1]) fields["prov-stage-prod"].value = draft.stages[1].project_id || "";
      }
      if (wizard.steps[wizard.index]?.id === "review") renderReviewSummary();
    };

    const collectPlan = (dryRun) => {
      const wsId = String(fields["prov-ws-id"]?.value || "").trim();
      const wsName = String(fields["prov-ws-name"]?.value || "").trim() || wsId;
      const repoId = String(fields["prov-repo-id"]?.value || "").trim();
      const repoPath = String(fields["prov-repo-path"]?.value || "").trim();
      const connName = String(fields["prov-conn-name"]?.value || "").trim();
      const connRepo = String(fields["prov-conn-repo"]?.value || "").trim();
      const connAuth = String(fields["prov-conn-auth"]?.value || "").trim();
      const epName = String(fields["prov-ep-name"]?.value || "").trim();
      const epUrl = String(fields["prov-ep-url"]?.value || "").trim();
      const vName = String(fields["prov-vault-name"]?.value || "").trim();
      const vPath = String(fields["prov-vault-path"]?.value || "").trim();
      const seatId = String(fields["prov-seat-id"]?.value || "").trim();
      const seatDel = String(fields["prov-seat-delegate"]?.value || "").trim() || selectedHarness || "codex";
      const stgStaging = String(fields["prov-stage-staging"]?.value || "").trim();
      const stgProd = String(fields["prov-stage-prod"]?.value || "").trim();

      return {
        dry_run: Boolean(dryRun),
        deployment_tier: isInitial ? (String(fields["prov-tier"]?.value || "").trim() || "hybrid-zones") : "",
        admin_username: isInitial ? String(fields["prov-admin-user"]?.value || "").trim() : "",
        admin_password: isInitial ? String(fields["prov-admin-pass"]?.value || "") : "",
        workspace: {workspace_id: wsId, name: wsName},
        repos: repoId && repoPath ? [{id: repoId, path: repoPath}] : [],
        integrations: connName && connRepo ? [{
          name: connName,
          provider: "github",
          zone: "secure",
          repo: connRepo,
          auth_env: connAuth,
          sync_mode: "envelope_only",
          allow_outbound_push: true,
          auto_pr: true,
        }] : [],
        endpoints: epName && epUrl ? [{
          name: epName,
          zone: "secure",
          base_url: epUrl,
          approved_for_secure: true,
        }] : [],
        vaults: vName && vPath ? [{name: vName, zone: "secure", path: vPath}] : [],
        seats: seatId ? [{
          seat_id: seatId,
          archetype_id: "code-readwrite",
          zone: "secure",
          delegate: seatDel,
          repo_id: repoId,
          allowed_namespaces: ["services/**"],
          responsibility: String(fields["prov-seat-resp"]?.value || "").trim(),
          instructions: String(fields["prov-seat-inst"]?.value || "").trim(),
        }] : [],
        stages: [
          ...(stgStaging ? [{
            project_id: stgStaging,
            name: stgStaging,
            target_repo_id: repoId,
            default_branch: "main",
            default_environment: "staging",
            ci_connector: connName,
          }] : []),
          ...(stgProd ? [{
            project_id: stgProd,
            name: stgProd,
            target_repo_id: repoId,
            default_branch: "main",
            default_environment: "production",
            ci_connector: connName,
            upstream_targets: stgStaging ? [stgStaging] : [],
          }] : []),
        ],
      };
    };

    const renderChecks = (checks) => {
      checksBox.replaceChildren();
      for (const ch of checks || []) {
        const row = document.createElement("div");
        row.className = `provision-check-row ${ch.ok ? "is-ok" : "is-fail"}`;
        row.textContent = `${ch.ok ? "✓" : "✕"} ${ch.id}: ${ch.detail || ""}`;
        checksBox.append(row);
      }
    };

    const submitPlan = async (dryRun) => {
      statusMsg.textContent = "";
      try {
        const endpoint = isInitial ? "/api/setup/apply" : "/api/workspaces/provision";
        const res = await setupFetch(endpoint, {
          method: "POST",
          headers: {"Content-Type": "application/json"},
          body: JSON.stringify(collectPlan(dryRun)),
        });
        renderChecks(res.checks || []);
        if (dryRun) {
          statusMsg.textContent = res.valid
            ? t("setup.dryRunOk", "사전 검증을 통과했습니다. 적용 버튼을 눌러 구성을 반영하세요.")
            : t("setup.dryRunFail", "일부 항목을 확인해 주세요.");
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
        showToast(t("setup.appliedToast", "워크스페이스 프로비저닝을 완료했습니다 ({id}).", {id: res.workspace_id || ""}));
        overlay.remove();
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
        statusMsg.textContent = err?.message || String(err);
      }
    };

    dryBtn.onclick = () => submitPlan(true);
    applyBtn.onclick = () => submitPlan(false);

    chatForm.onsubmit = async (e) => {
      e.preventDefault();
      const text = String(chatInput.value || "").trim();
      if (!text) return;
      appendChat("user", text);
      chatInput.value = "";
      try {
        const res = await setupFetch("/api/setup/chat", {
          method: "POST",
          headers: {"Content-Type": "application/json"},
          body: JSON.stringify({mode: isInitial ? "initial" : "workspace", message: text, harness: selectedHarness}),
        });
        if (res.reply) appendChat("assistant", res.reply);
        if (res.proposed_draft) applyDraftToForm(res.proposed_draft);
      } catch (err) {
        appendChat("assistant", err?.message || String(err));
      }
    };

    const loadDiscovery = async () => {
      try {
        const disc = await setupFetch("/api/setup/discover");
        selectedHarness = disc.recommended_harness || "";
        if (selectedHarness && fields["prov-seat-delegate"]) {
          fields["prov-seat-delegate"].value = selectedHarness;
        }
        harnessBadges.replaceChildren();
        for (const h of disc.harnesses || []) {
          const badge = document.createElement("span");
          badge.className = `provision-harness-badge ${h.installed ? "is-installed" : ""}`;
          badge.textContent = `${h.installed ? "✓" : "○"} ${h.name}`;
          harnessBadges.append(badge);
        }
        if (chatLog.childElementCount === 0) {
          appendChat(
            "assistant",
            isInitial
              ? t("setup.chatWelcomeInitial", "안녕하세요! NERV 첫 프로비저닝을 도와드릴게요. 연결할 로컬 Git 저장소 경로(예: ~/IdeaProjects/my-app)를 알려주시면 구조를 분석해 좌측 단계별 구성 초안을 자동으로 채워드립니다.")
              : t("setup.chatWelcomeWorkspace", "새 워크스페이스에 연결할 로컬 Git 저장소 경로를 입력해 주시면 커넥터·에이전트·스테이지 초안을 바로 채워드립니다.")
          );
        }
      } catch { /* ignore discovery error on unauthenticated state */ }
    };

    syncAssistantPane();
    syncWizardView();
    document.body.append(overlay);
    if (!isInitial || activeSetupToken) {
      loadDiscovery();
    }
    return overlay;
  }
