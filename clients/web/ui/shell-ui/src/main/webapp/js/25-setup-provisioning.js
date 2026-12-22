
  // --- Setup & Workspace Provisioning Engine (CASE-NERV-321 / CASE-NERV-330 / CASE-NERV-333) ---
  // Uses the existing #agent-dock interface directly (no duplicate chat sidebar):
  //   - mode="initial" (/setup): 8-step wizard (Step 1 defines bootstrap agent harness -> activates #agent-dock bridge)
  //   - mode="workspace" (/workspaces/new): 6-step wizard alongside the live #agent-dock
  const PROVISION_GUIDE_SECTIONS = [
    {
      id: "agent",
      initialOnly: true,
      optional: false,
      titleKey: "setup.sec.agent.title",
      whatKey: "setup.sec.agent.what",
      defineKey: "setup.sec.agent.define",
      workflowKey: "setup.sec.agent.workflow",
    },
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

  function validateProvisionStep(stepId, values = {}, toggles = {}, isInitial = false) {
    const val = (k) => String(values[k] ?? "").trim();
    const raw = (k) => String(values[k] ?? "");
    const errs = [];
    const fail = (fieldId, msgKey) => errs.push({fieldId, msgKey});

    if (stepId === "agent" && isInitial) {
      if (!val("prov-bootstrap-harness")) {
        fail("prov-bootstrap-harness", "setup.val.harnessRequired");
      }
    } else if (stepId === "node" && isInitial) {
      if (!val("prov-tier")) {
        fail("prov-tier", "setup.val.tierRequired");
      }
      if (toggles.enableAdmin) {
        if (!val("prov-admin-user")) {
          fail("prov-admin-user", "setup.val.adminUserRequired");
        }
        if (raw("prov-admin-pass").length < 8) {
          fail("prov-admin-pass", "setup.val.adminPassMin");
        }
      }
    } else if (stepId === "repo") {
      const wsId = val("prov-ws-id");
      if (!wsId) {
        fail("prov-ws-id", "setup.val.wsIdRequired");
      } else if (!/^[a-z0-9][a-z0-9_-]*$/.test(wsId)) {
        fail("prov-ws-id", "setup.val.wsIdFormat");
      }
      if (toggles.enableRepo) {
        if (!val("prov-repo-id")) fail("prov-repo-id", "setup.val.repoIdRequired");
        if (!val("prov-repo-path")) fail("prov-repo-path", "setup.val.repoPathRequired");
      }
    } else if (stepId === "connector") {
      if (toggles.enableConnector) {
        if (!val("prov-conn-name")) fail("prov-conn-name", "setup.val.connNameRequired");
        if (!val("prov-conn-repo")) fail("prov-conn-repo", "setup.val.connRepoRequired");
      }
    } else if (stepId === "endpoint") {
      if (toggles.enableEndpoint) {
        if (!val("prov-ep-name")) fail("prov-ep-name", "setup.val.epNameRequired");
        if (!val("prov-ep-url")) fail("prov-ep-url", "setup.val.epUrlRequired");
      }
      if (toggles.enableVault) {
        if (!val("prov-vault-name")) fail("prov-vault-name", "setup.val.vaultNameRequired");
        if (!val("prov-vault-path")) fail("prov-vault-path", "setup.val.vaultPathRequired");
      }
    } else if (stepId === "seats") {
      if (toggles.enableSeat) {
        if (!val("prov-seat-id")) fail("prov-seat-id", "setup.val.seatIdRequired");
        if (!val("prov-seat-delegate")) fail("prov-seat-delegate", "setup.val.seatDelegateRequired");
      }
    } else if (stepId === "stages") {
      if (toggles.enableStages) {
        if (!val("prov-stage-staging") && !val("prov-stage-prod")) {
          fail("prov-stage-staging", "setup.val.stageRequired");
        }
      }
    }
    return {valid: errs.length === 0, errors: errs};
  }

  function buildProvisionGuideTourSteps(mode, scope, currentStepId, toggles = {}) {
    const steps = getProvisionSteps(mode);
    const catalog = {
      agent: [
        {stepId: "agent", selector: '.provision-section[data-section="agent"]', overview: true, msgKey: "setup.tour.agent.overview"},
        {stepId: "agent", selector: "#prov-bootstrap-harness", msgKey: "setup.tour.agent.harness"},
        {stepId: "agent", selector: "#provision-harness-badges", msgKey: "setup.tour.agent.detected"},
      ],
      node: [
        {stepId: "node", selector: '.provision-section[data-section="node"]', overview: true, msgKey: "setup.tour.node.overview"},
        {stepId: "node", selector: "#prov-tier", msgKey: "setup.tour.node.tier"},
        toggles.enableAdmin
          ? {stepId: "node", selector: "#prov-admin-user", msgKey: "setup.tour.node.admin"}
          : {stepId: "node", selector: "#prov-toggle-admin", msgKey: "setup.tour.node.adminToggle"},
      ],
      repo: [
        {stepId: "repo", selector: '.provision-section[data-section="repo"]', overview: true, msgKey: "setup.tour.repo.overview"},
        {stepId: "repo", selector: "#prov-ws-id", msgKey: "setup.tour.repo.ws"},
        {stepId: "repo", selector: "#prov-ws-name", msgKey: "setup.tour.repo.wsName"},
        toggles.enableRepo !== false
          ? {stepId: "repo", selector: "#prov-repo-path", msgKey: "setup.tour.repo.path"}
          : {stepId: "repo", selector: "#prov-toggle-repo", msgKey: "setup.tour.repo.toggle"},
      ],
      connector: [
        {stepId: "connector", selector: '.provision-section[data-section="connector"]', overview: true, msgKey: "setup.tour.connector.overview"},
        ...(toggles.enableConnector
          ? [
              {stepId: "connector", selector: "#prov-conn-repo", msgKey: "setup.tour.connector.repo"},
              {stepId: "connector", selector: "#prov-conn-auth", msgKey: "setup.tour.connector.auth"},
            ]
          : [{stepId: "connector", selector: "#prov-toggle-connector", msgKey: "setup.tour.connector.toggle"}]),
      ],
      endpoint: [
        {stepId: "endpoint", selector: '.provision-section[data-section="endpoint"]', overview: true, msgKey: "setup.tour.endpoint.overview"},
        toggles.enableEndpoint
          ? {stepId: "endpoint", selector: "#prov-ep-url", msgKey: "setup.tour.endpoint.url"}
          : {stepId: "endpoint", selector: "#prov-toggle-endpoint", msgKey: "setup.tour.endpoint.toggle"},
        toggles.enableVault
          ? {stepId: "endpoint", selector: "#prov-vault-path", msgKey: "setup.tour.endpoint.vault"}
          : {stepId: "endpoint", selector: "#prov-toggle-vault", msgKey: "setup.tour.endpoint.vaultToggle"},
      ],
      seats: [
        {stepId: "seats", selector: '.provision-section[data-section="seats"]', overview: true, msgKey: "setup.tour.seats.overview"},
        ...(toggles.enableSeat
          ? [
              {stepId: "seats", selector: "#prov-seat-delegate", msgKey: "setup.tour.seats.delegate"},
              {stepId: "seats", selector: "#prov-seat-inst", msgKey: "setup.tour.seats.inst"},
            ]
          : [{stepId: "seats", selector: "#prov-toggle-seat", msgKey: "setup.tour.seats.toggle"}]),
      ],
      stages: [
        {stepId: "stages", selector: '.provision-section[data-section="stages"]', overview: true, msgKey: "setup.tour.stages.overview"},
        ...(toggles.enableStages
          ? [{stepId: "stages", selector: "#prov-stage-staging", msgKey: "setup.tour.stages.pipeline"}]
          : [{stepId: "stages", selector: "#prov-toggle-stages", msgKey: "setup.tour.stages.toggle"}]),
      ],
      review: [
        {stepId: "review", selector: '.provision-section[data-section="review"]', overview: true, msgKey: "setup.tour.review.overview"},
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
    const out = [
      {
        stepId: steps[startIdx]?.id || steps[0]?.id || "repo",
        selector: ".provision-shell",
        overview: true,
        msgKey: mode === "initial" ? "setup.tour.all.overviewInitial" : "setup.tour.all.overviewWorkspace",
      },
    ];
    for (let i = startIdx; i < steps.length; i++) {
      const items = catalog[steps[i].id] || [];
      for (const item of items) out.push(item);
    }
    return out;
  }

  let activeSetupToken = "";
  let setupDockBridge = null;
  let setupDockOriginalParent = null;

  async function setupFetch(path, options = {}) {
    const headers = {...(options.headers || {})};
    if (activeSetupToken) {
      headers["X-Nerv-Setup-Token"] = activeSetupToken;
    }
    return request(path, {...options, headers});
  }

  function deactivateSetupDockBridge() {
    const wasActive = Boolean(setupDockBridge && setupDockBridge.active);
    setupDockBridge = null;
    const dockEl = $("agent-dock");
    if (dockEl && setupDockOriginalParent && dockEl.parentElement !== setupDockOriginalParent) {
      setupDockOriginalParent.append(dockEl);
    }
    setupDockOriginalParent = null;
    if (wasActive && typeof zone !== "undefined" && zone && typeof refreshDockSeats === "function") {
      refreshDockSeats({incremental: true});
    }
  }

  function openProvisioningModal(mode = "workspace", opts = {}) {
    const isInitial = mode === "initial";
    const existing = $("nerv-provision-overlay");
    if (existing) existing.remove();
    if (typeof hideGuideOverlay === "function") hideGuideOverlay();
    deactivateSetupDockBridge();

    if (!isInitial && !opts.fromRoute && appPath() !== "/workspaces/new") {
      history.pushState(null, "", buildAppURL("/workspaces/new"));
    } else if (isInitial && appPath() !== "/setup") {
      history.replaceState(null, "", buildAppURL("/setup"));
    }

    const wizard = createProvisionWizardState(isInitial ? "initial" : "workspace");
    const toggles = {
      enableAdmin: false,
      enableRepo: true,
      enableConnector: false,
      enableEndpoint: false,
      enableVault: false,
      enableSeat: isInitial,
      enableStages: false,
    };
    let selectedHarness = "";
    let selectedModel = "";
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
        deactivateSetupDockBridge();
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
        if (idx > wizard.index) {
          for (let i = wizard.index; i < idx; i++) {
            const st = wizard.steps[i];
            if (!checkAndShowStepErrors(st.id)) {
              if (i !== wizard.index) {
                stepProvisionWizard(wizard, "goto", st.id);
                syncWizardView();
                checkAndShowStepErrors(st.id);
              }
              return;
            }
          }
        }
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

    const asideScopeCard = document.createElement("section");
    asideScopeCard.id = "provision-aside-scope";
    asideScopeCard.className = "provision-aside-card";
    const scopeEyebrow = document.createElement("p");
    scopeEyebrow.className = "provision-aside-eyebrow";
    scopeEyebrow.textContent = t("setup.aside.scopeEyebrow", "WORKSPACE SCOPE");
    const scopeTitle = document.createElement("h5");
    scopeTitle.textContent = t("setup.aside.scopeTitle", "워크스페이스 격리 · 연결 범위");
    const scopeList = document.createElement("ul");
    scopeList.className = "provision-scope-list";
    for (const [labelText, descText] of [
      [t("setup.aside.scope.reposTitle", "작업 저장소"), t("setup.aside.scope.reposDesc", "격리된 Git worktree에서 구현·검증하며 원본 브랜치를 보호합니다.")],
      [t("setup.aside.scope.seatsTitle", "담당 에이전트 (Seat)"), t("setup.aside.scope.seatsDesc", "팀 전용 상주 에이전트와 독 대화·세션 홈이 워크스페이스별로 격리됩니다.")],
      [t("setup.aside.scope.connsTitle", "외부 커넥터"), t("setup.aside.scope.connsDesc", "GitHub/GitLab 이슈 수집, 자동 PR, CI 관측 범위를 한정합니다.")],
      [t("setup.aside.scope.flowTitle", "케이스 · /inbox · 릴리즈"), t("setup.aside.scope.flowDesc", "팀 단위 케이스 보드, 고위험 승인 관문, 배포 파이프라인을 묶어 관리합니다.")],
    ]) {
      const li = document.createElement("li");
      const b = document.createElement("strong");
      b.textContent = labelText;
      const s = document.createElement("span");
      s.textContent = descText;
      li.append(b, s);
      scopeList.append(li);
    }
    const patternBox = document.createElement("div");
    patternBox.className = "provision-pattern-box";
    const patternTitle = document.createElement("strong");
    patternTitle.textContent = t("setup.aside.pattern.title", "권장 분리 기준 & 보안 구역");
    const patternDesc = document.createElement("p");
    patternDesc.textContent = t("setup.aside.pattern.desc", "서비스·제품 또는 팀 단위로 워크스페이스를 분리하세요. 소스 코드·비밀 환경변수·승인 제어는 secure 구역에 격리되며, open 구역에는 승인된 산출물만 노출됩니다.");
    patternBox.append(patternTitle, patternDesc);
    asideScopeCard.append(scopeEyebrow, scopeTitle, scopeList, patternBox);

    contextPane.append(asideStepCard, asideScopeCard);
    split.append(contextPane);

    const STEP_ASIDE_TIPS = {
      agent: () => t("setup.aside.tip.agent", "호스트에 설치된 CLI 하네스를 선택하면 하단 독에서 저장소 경로 분석과 설정 초안 작성을 바로 도와줍니다."),
      node: () => t("setup.aside.tip.node", "일반 팀 환경은 hybrid-zones를 권장합니다. 로컬 계정을 켜두면 토큰 파일 없이 브라우저에서 로그인할 수 있습니다."),
      repo: () => t("setup.aside.tip.repo", "워크스페이스 ID는 URL·API·파일 스코프에 쓰이며, 표시 이름은 상단 선택기에 노출됩니다. 저장소를 연결하면 케이스마다 격리 worktree가 자동 생성됩니다."),
      connector: () => t("setup.aside.tip.connector", "토큰 원문 대신 서버 환경변수 이름(예: GITHUB_TOKEN)만 등록하세요. 연결 즉시 이슈 동기화와 케이스 완료 시 자동 PR이 활성화됩니다."),
      endpoint: () => t("setup.aside.tip.endpoint", "로컬 CLI 자체 로그인을 쓴다면 엔드포인트는 꺼두어도 됩니다. 사내 LLM 게이트웨이나 Obsidian Vault 연동이 필요할 때만 켜세요."),
      seats: () => t("setup.aside.tip.seats", "R&R을 구체적으로 적을수록 새 이슈 할당 추천 정확도가 높아집니다. 행동 지침은 매 턴 에이전트 세션에 자동 주입됩니다."),
      stages: () => t("setup.aside.tip.stages", "스테이징은 CI 통과 시 자동 승격되고, 운영 스테이지는 /inbox에 배포 승인 카드를 발행해 사람 검토 후 배포합니다."),
      review: () => t("setup.aside.tip.review", "먼저 사전 검증(Dry-Run)으로 경로·커넥터·좌석 정합성을 확인한 뒤 적용하세요. 생성 후에도 /settings와 /seats에서 언제든 수정할 수 있습니다."),
    };

    const syncContextAside = (stepMeta) => {
      if (!stepMeta) return;
      asideStepTitle.textContent = t(stepMeta.titleKey, stepMeta.id);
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
    const stepErrorBoxes = Object.create(null);
    const toggleControls = Object.create(null);
    const togglePanels = Object.create(null);

    const clearFieldError = (fieldId) => {
      const f = fields[fieldId];
      if (!f) return;
      f.error = false;
      f.errorText = "";
      f.removeAttribute("error");
      f.removeAttribute("error-text");
    };

    const setFieldError = (fieldId, msg) => {
      const f = fields[fieldId];
      if (!f) return;
      f.error = true;
      f.errorText = msg;
      f.setAttribute("error", "");
      f.setAttribute("error-text", msg);
    };

    const collectFieldValues = () => {
      const vals = Object.create(null);
      for (const k of Object.keys(fields)) {
        vals[k] = fields[k]?.value ?? "";
      }
      return vals;
    };

    const checkAndShowStepErrors = (stepId) => {
      const card = stepCards[stepId];
      if (card) {
        for (const el of card.querySelectorAll("md-outlined-text-field")) {
          if (el.id) clearFieldError(el.id);
        }
      }
      const errBox = stepErrorBoxes[stepId];
      if (errBox) {
        errBox.textContent = "";
        errBox.hidden = true;
      }
      const res = validateProvisionStep(stepId, collectFieldValues(), toggles, isInitial);
      if (res.valid) return true;
      res.errors.forEach((e, idx) => {
        const msg = t(e.msgKey, e.msgKey);
        setFieldError(e.fieldId, msg);
        if (idx === 0) {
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

      const sh = document.createElement("div");
      sh.className = "provision-section-head";
      const headLeft = document.createElement("div");
      headLeft.className = "provision-section-title-group";
      const h = document.createElement("h4");
      h.textContent = `${stepIndex + 1}. ${t(stepMeta.titleKey, stepMeta.id)}`;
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

      // Beginner-friendly structured explanation block (rich in initial mode, concise summary in workspace mode)
      const guideCard = document.createElement("div");
      guideCard.className = "provision-guide-card";
      if (isInitial) {
        const guideRows = [
          [t("setup.guide.whatLabel", "무엇을 할 수 있나요?"), t(stepMeta.whatKey, "")],
          [t("setup.guide.defineLabel", "무엇을 정의해야 하나요?"), t(stepMeta.defineKey, "")],
          [t("setup.guide.workflowLabel", "어떻게 연결되나요?"), t(stepMeta.workflowKey, "")],
        ];
        for (const [heading, bodyText] of guideRows) {
          if (!bodyText) continue;
          const p = document.createElement("p");
          p.className = "provision-guide-row";
          const strong = document.createElement("strong");
          strong.textContent = heading + " ";
          p.append(strong, document.createTextNode(bodyText));
          guideCard.append(p);
        }
      } else {
        const p = document.createElement("p");
        p.className = "provision-guide-row";
        p.textContent = t(stepMeta.whatKey, "");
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

    const addText = (parent, id, label, val = "", optsField = {}) => {
      const el = document.createElement("md-outlined-text-field");
      el.id = id;
      const reqMark = optsField.required ? " *" : "";
      el.setAttribute("label", label + reqMark);
      if (optsField.required) el.setAttribute("required", "");
      if (optsField.type && optsField.type !== "text") el.setAttribute("type", optsField.type);
      if (optsField.placeholder) el.setAttribute("placeholder", optsField.placeholder);
      if (optsField.supportingText) el.setAttribute("supporting-text", optsField.supportingText);
      if (optsField.spanFull) el.className = "form-span-full";
      el.value = val;
      el.addEventListener("input", () => clearFieldError(id));
      parent.append(el);
      fields[id] = el;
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

    const stepIndexOf = (id) => wizard.steps.findIndex(s => s.id === id);
    const stepById = Object.fromEntries(wizard.steps.map(s => [s.id, s]));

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
      const harnessField = addText(
        agentGrid,
        "prov-bootstrap-harness",
        t("setup.field.bootstrapHarness", "임시 프로비저닝 에이전트 하네스"),
        "",
        {
          required: true,
          spanFull: true,
          placeholder: "agy, claude, codex, magi, opencode",
          supportingText: t("setup.hint.bootstrapHarness", "설치된 CLI 하네스 입력 (선택 시 하단 독 활성화)"),
        }
      );
      harnessField.addEventListener("input", () => {
        selectedHarness = String(harnessField.value || "").trim();
        if (selectedHarness && fields["prov-seat-delegate"] && !String(fields["prov-seat-delegate"].value || "").trim()) {
          fields["prov-seat-delegate"].value = selectedHarness;
        }
      });
    }

    // --- Step: node (initial only) ---
    if (isInitial && stepById.node) {
      const nodeContent = makeStepCard(stepById.node, stepIndexOf("node"));
      const nodeGrid = document.createElement("div");
      nodeGrid.className = "form-grid";
      nodeContent.append(nodeGrid);
      addText(
        nodeGrid,
        "prov-tier",
        t("setup.field.tier", "보안 티어"),
        "hybrid-zones",
        {
          required: true,
          spanFull: true,
          placeholder: "hybrid-zones",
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
    }

    // --- Step: repo ---
    const repoContent = makeStepCard(stepById.repo, stepIndexOf("repo"));
    const wsGrid = document.createElement("div");
    wsGrid.className = "form-grid";
    repoContent.append(wsGrid);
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
    const repoGrid = addOptInGroup(
      repoContent,
      "enableRepo",
      "prov-toggle-repo",
      t("setup.optin.repo.title", "로컬 Git 저장소 연결"),
      t("setup.optin.repo.desc", "에이전트가 코드를 읽고 격리된 worktree에서 수정·PR을 만들 로컬 Git 저장소를 연결합니다.")
    );
    addText(
      repoGrid,
      "prov-repo-id",
      t("setup.field.repoId", "저장소 ID"),
      "",
      {
        required: true,
        placeholder: "my-app",
        supportingText: t("setup.hint.repoId", "내부 저장소 식별자"),
      }
    );
    addText(
      repoGrid,
      "prov-repo-path",
      t("setup.field.repoPath", "로컬 Git 저장소 경로"),
      "",
      {
        required: true,
        placeholder: "~/IdeaProjects/my-app",
        supportingText: t("setup.hint.repoPath", ".git이 있는 호스트 절대 경로 또는 ~/"),
      }
    );

    // --- Step: connector ---
    const connContent = makeStepCard(stepById.connector, stepIndexOf("connector"));
    const connGrid = addOptInGroup(
      connContent,
      "enableConnector",
      "prov-toggle-connector",
      t("setup.optin.connector.title", "GitHub 외부 커넥터 연결"),
      t("setup.optin.connector.desc", "켜면 GitHub 이슈 자동 수집, 케이스 완료 시 자동 PR 생성, 릴리즈 CI 상태 추적이 활성화됩니다.")
    );
    addText(
      connGrid,
      "prov-conn-name",
      t("setup.field.connName", "GitHub 커넥터 이름"),
      "",
      {
        required: true,
        placeholder: "github-my-app",
        supportingText: t("setup.hint.connName", "커넥터 고유 식별 이름"),
      }
    );
    addText(
      connGrid,
      "prov-conn-repo",
      t("setup.field.connRepo", "GitHub 저장소 (owner/repo)"),
      "",
      {
        required: true,
        placeholder: "sayaya1090/nerv",
        supportingText: t("setup.hint.connRepo", "owner/repo 형식"),
      }
    );
    addText(
      connGrid,
      "prov-conn-auth",
      t("setup.field.connAuth", "인증 환경변수 이름"),
      "GITHUB_TOKEN",
      {
        spanFull: true,
        placeholder: "GITHUB_TOKEN",
        supportingText: t("setup.hint.connAuth", "토큰 값이 아닌 서버 환경변수 이름만 입력"),
      }
    );

    // --- Step: endpoint ---
    const epContent = makeStepCard(stepById.endpoint, stepIndexOf("endpoint"));
    const epGrid = addOptInGroup(
      epContent,
      "enableEndpoint",
      "prov-toggle-endpoint",
      t("setup.optin.endpoint.title", "커스텀 모델 엔드포인트 연결"),
      t("setup.optin.endpoint.desc", "사내 LLM 게이트웨이나 자체 호스팅 모델 API를 쓸 때만 켜세요. 로컬 CLI 기본 인증이면 꺼두셔도 됩니다.")
    );
    addText(
      epGrid,
      "prov-ep-name",
      t("setup.field.epName", "모델 엔드포인트 이름"),
      "",
      {
        required: true,
        placeholder: "corp-llm",
        supportingText: t("setup.hint.epName", "좌석에서 참조할 엔드포인트 별칭"),
      }
    );
    addText(
      epGrid,
      "prov-ep-url",
      t("setup.field.epUrl", "모델 엔드포인트 URL"),
      "",
      {
        required: true,
        placeholder: "https://llm.internal.example/v1",
        supportingText: t("setup.hint.epUrl", "OpenAI 호환 게이트웨이 기본 URL"),
      }
    );
    const vaultGrid = addOptInGroup(
      epContent,
      "enableVault",
      "prov-toggle-vault",
      t("setup.optin.vault.title", "Obsidian Vault 지식 베이스 연결"),
      t("setup.optin.vault.desc", "켜면 마크다운 설계 문서와 케이스 회고를 로컬 Obsidian Vault와 연동할 수 있습니다.")
    );
    addText(
      vaultGrid,
      "prov-vault-name",
      t("setup.field.vaultName", "Obsidian Vault 이름"),
      "",
      {
        required: true,
        placeholder: "team-docs",
        supportingText: t("setup.hint.vaultName", "지식 저장소 식별 이름"),
      }
    );
    addText(
      vaultGrid,
      "prov-vault-path",
      t("setup.field.vaultPath", "Obsidian Vault 경로"),
      "",
      {
        required: true,
        placeholder: "~/Documents/team-vault",
        supportingText: t("setup.hint.vaultPath", "호스트의 Obsidian Vault 디렉터리 경로"),
      }
    );

    // --- Step: seats ---
    const seatContent = makeStepCard(stepById.seats, stepIndexOf("seats"));
    const seatGrid = addOptInGroup(
      seatContent,
      "enableSeat",
      "prov-toggle-seat",
      t("setup.optin.seats.title", "기본 에이전트 좌석 함께 생성"),
      t("setup.optin.seats.desc", "켜면 이 워크스페이스의 코드를 담당할 상주 에이전트를 바로 배치합니다.")
    );
    addText(
      seatGrid,
      "prov-seat-id",
      t("setup.field.seatId", "기본 에이전트 좌석 ID"),
      "",
      {
        required: true,
        placeholder: "backend-lead",
        supportingText: t("setup.hint.seatId", "콘솔과 독에서 표시할 에이전트 ID"),
      }
    );
    addText(
      seatGrid,
      "prov-seat-delegate",
      t("setup.field.seatDelegate", "실행 하네스"),
      "codex",
      {
        required: true,
        placeholder: "codex",
        supportingText: t("setup.hint.seatDelegate", "설치된 CLI: agy / claude / codex / magi / opencode"),
      }
    );
    addText(
      seatGrid,
      "prov-seat-resp",
      t("setup.field.seatResp", "담당 업무 (R&R)"),
      "",
      {
        spanFull: true,
        placeholder: t("setup.ph.seatResp", "Go 백엔드 API 및 테스트"),
        supportingText: t("setup.hint.seatResp", "새 이슈 자동 추천 기준"),
      }
    );
    addText(
      seatGrid,
      "prov-seat-inst",
      t("setup.field.seatInst", "행동 지침 초안"),
      "",
      {
        spanFull: true,
        placeholder: t("setup.ph.seatInst", "소스 변경은 PR 생성, 테스트 통과 후 보고"),
        supportingText: t("setup.hint.seatInst", "매 턴 주입되는 상시 팀 규칙"),
      }
    );

    // --- Step: stages ---
    const stageContent = makeStepCard(stepById.stages, stepIndexOf("stages"));
    const stageGrid = addOptInGroup(
      stageContent,
      "enableStages",
      "prov-toggle-stages",
      t("setup.optin.stages.title", "릴리즈 배포 스테이지 구성"),
      t("setup.optin.stages.desc", "켜면 스테이징 자동 승격과 운영 배포 전 /inbox 승인 게이트 파이프라인이 구성됩니다.")
    );
    addText(
      stageGrid,
      "prov-stage-staging",
      t("setup.field.stageStaging", "스테이징 스테이지 ID"),
      "",
      {
        placeholder: "my-app-staging",
        supportingText: t("setup.hint.stageStaging", "CI 통과 시 자동 승격되는 사전 검증 스테이지"),
      }
    );
    addText(
      stageGrid,
      "prov-stage-prod",
      t("setup.field.stageProd", "운영 스테이지 ID"),
      "",
      {
        placeholder: "my-app-prod",
        supportingText: t("setup.hint.stageProd", "/inbox 승인 후 배포되는 운영 스테이지"),
      }
    );

    // --- Step: review ---
    const reviewContent = makeStepCard(stepById.review, stepIndexOf("review"));
    reviewContent.className = "provision-review-pane";
    const reviewSummary = document.createElement("div");
    reviewSummary.id = "provision-review-summary";
    reviewSummary.className = "provision-review-summary";
    const checksBox = document.createElement("div");
    checksBox.id = "provision-checks";
    checksBox.className = "provision-checks";
    const statusMsg = document.createElement("p");
    statusMsg.id = "provision-status";
    statusMsg.className = "panel-sub";
    reviewContent.append(reviewSummary, checksBox, statusMsg);

    // --- Sticky Footer ---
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
      const cur = wizard.steps[wizard.index];
      if (cur?.id === "connector") toggleControls.enableConnector?.applyToggle(false);
      if (cur?.id === "endpoint") {
        toggleControls.enableEndpoint?.applyToggle(false);
        toggleControls.enableVault?.applyToggle(false);
      }
      if (cur?.id === "seats") toggleControls.enableSeat?.applyToggle(false);
      if (cur?.id === "stages") toggleControls.enableStages?.applyToggle(false);
      stepProvisionWizard(wizard, "skip");
      syncWizardView();
    };

    const nextBtn = document.createElement("md-filled-button");
    nextBtn.id = "provision-next-btn";
    nextBtn.type = "button";
    nextBtn.textContent = t("setup.wizard.next", "다음 →");
    nextBtn.onclick = () => {
      const cur = wizard.steps[wizard.index];
      if (!checkAndShowStepErrors(cur.id)) return;
      if (isInitial && cur.id === "agent") {
        activateSetupDockBridge();
      }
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

    // --- Existing #agent-dock Bridge for Initial /setup and /workspaces/new Reuse ---
    const activateSetupDockBridge = (bridgeMode = isInitial ? "initial" : "workspace") => {
      const harness = String(fields["prov-bootstrap-harness"]?.value || selectedHarness || "").trim();
      if (!harness) return;
      selectedHarness = harness;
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

    const collectPlan = (dryRun) => {
      const wsId = String(fields["prov-ws-id"]?.value || "").trim();
      const wsName = String(fields["prov-ws-name"]?.value || "").trim() || wsId;
      const repoId = toggles.enableRepo ? String(fields["prov-repo-id"]?.value || "").trim() : "";
      const repoPath = toggles.enableRepo ? String(fields["prov-repo-path"]?.value || "").trim() : "";
      const connName = toggles.enableConnector ? String(fields["prov-conn-name"]?.value || "").trim() : "";
      const connRepo = toggles.enableConnector ? String(fields["prov-conn-repo"]?.value || "").trim() : "";
      const connAuth = toggles.enableConnector ? String(fields["prov-conn-auth"]?.value || "").trim() : "";
      const epName = toggles.enableEndpoint ? String(fields["prov-ep-name"]?.value || "").trim() : "";
      const epUrl = toggles.enableEndpoint ? String(fields["prov-ep-url"]?.value || "").trim() : "";
      const vName = toggles.enableVault ? String(fields["prov-vault-name"]?.value || "").trim() : "";
      const vPath = toggles.enableVault ? String(fields["prov-vault-path"]?.value || "").trim() : "";
      const seatId = toggles.enableSeat ? String(fields["prov-seat-id"]?.value || "").trim() : "";
      const seatDel = toggles.enableSeat ? (String(fields["prov-seat-delegate"]?.value || "").trim() || selectedHarness || "codex") : "";
      const stgStaging = toggles.enableStages ? String(fields["prov-stage-staging"]?.value || "").trim() : "";
      const stgProd = toggles.enableStages ? String(fields["prov-stage-prod"]?.value || "").trim() : "";

      return {
        dry_run: Boolean(dryRun),
        deployment_tier: isInitial ? (String(fields["prov-tier"]?.value || "").trim() || "hybrid-zones") : "",
        provisioning_harness: String(fields["prov-bootstrap-harness"]?.value || selectedHarness || "").trim(),
        provisioning_model: String(selectedModel || "").trim(),
        admin_username: (isInitial && toggles.enableAdmin) ? String(fields["prov-admin-user"]?.value || "").trim() : "",
        admin_password: (isInitial && toggles.enableAdmin) ? String(fields["prov-admin-pass"]?.value || "") : "",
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

    const renderReviewSummary = () => {
      reviewSummary.replaceChildren();
      const plan = collectPlan(true);
      const rows = [
        ...(isInitial ? [{
          stepId: "agent",
          label: t("setup.wizard.step.agent", "프로비저닝 에이전트"),
          value: String(fields["prov-bootstrap-harness"]?.value || selectedHarness || "").trim() || t("setup.wizard.missingRequired", "필수 입력 필요"),
          missing: !String(fields["prov-bootstrap-harness"]?.value || selectedHarness || "").trim(),
        }, {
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
      syncContextAside(cur);
      applyBtn.hidden = !isLast;
      if (isLast) renderReviewSummary();
      body.scrollTop = 0;
    };

    // --- NERV UI Guide (showGuideOverlay) Spotlight Tour ---
    const runProvisionGuideTour = async (scope = "all", targetStepId = "") => {
      if (tourRunning || typeof showGuideOverlay !== "function") return;
      const curStep = wizard.steps[wizard.index];
      const items = buildProvisionGuideTourSteps(wizard.mode, scope, targetStepId || curStep?.id, toggles);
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
      }
      if (Array.isArray(draft.repos) && draft.repos[0]) {
        toggleControls.enableRepo?.applyToggle(true);
        fields["prov-repo-id"].value = draft.repos[0].id || "";
        fields["prov-repo-path"].value = draft.repos[0].path || "";
      }
      if (Array.isArray(draft.integrations) && draft.integrations[0]) {
        toggleControls.enableConnector?.applyToggle(true);
        fields["prov-conn-name"].value = draft.integrations[0].name || "";
        fields["prov-conn-repo"].value = draft.integrations[0].repo || "";
        fields["prov-conn-auth"].value = draft.integrations[0].auth_env || "GITHUB_TOKEN";
      }
      if (Array.isArray(draft.seats) && draft.seats[0]) {
        toggleControls.enableSeat?.applyToggle(true);
        fields["prov-seat-id"].value = draft.seats[0].seat_id || "";
        if (draft.seats[0].delegate) fields["prov-seat-delegate"].value = draft.seats[0].delegate;
        fields["prov-seat-resp"].value = draft.seats[0].responsibility || "";
        fields["prov-seat-inst"].value = draft.seats[0].instructions || "";
      }
      if (Array.isArray(draft.stages) && draft.stages.length > 0) {
        toggleControls.enableStages?.applyToggle(true);
        if (draft.stages[0]) fields["prov-stage-staging"].value = draft.stages[0].project_id || "";
        if (draft.stages[1]) fields["prov-stage-prod"].value = draft.stages[1].project_id || "";
      }
      if (wizard.steps[wizard.index]?.id === "review") renderReviewSummary();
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
        deactivateSetupDockBridge();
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

    const loadDiscovery = async () => {
      try {
        const disc = await setupFetch("/api/setup/discover");
        const savedHarness = String(disc?.provisioning_agent?.provisioning_harness || "").trim();
        selectedModel = String(disc?.provisioning_agent?.provisioning_model || "").trim();
        selectedHarness = savedHarness || disc.recommended_harness || "";
        if (selectedHarness && fields["prov-bootstrap-harness"] && !fields["prov-bootstrap-harness"].value) {
          fields["prov-bootstrap-harness"].value = selectedHarness;
        }
        if (selectedHarness && fields["prov-seat-delegate"]) {
          fields["prov-seat-delegate"].value = selectedHarness;
        }
        if (!isInitial && selectedHarness) {
          const existingSeats = Array.isArray(disc?.existing_seats) ? disc.existing_seats : [];
          if (savedHarness || existingSeats.length === 0) {
            activateSetupDockBridge("workspace");
          }
        }
        if (harnessBadges) {
          harnessBadges.replaceChildren();
          for (const h of disc.harnesses || []) {
            const badge = document.createElement("button");
            badge.type = "button";
            badge.className = `provision-harness-badge ${h.installed ? "is-installed" : ""}`;
            badge.textContent = `${h.installed ? "✓" : "○"} ${h.name}`;
            badge.onclick = () => {
              selectedHarness = h.name;
              if (fields["prov-bootstrap-harness"]) {
                fields["prov-bootstrap-harness"].value = h.name;
                clearFieldError("prov-bootstrap-harness");
              }
              if (fields["prov-seat-delegate"]) fields["prov-seat-delegate"].value = h.name;
            };
            harnessBadges.append(badge);
          }
        }
      } catch { /* ignore discovery error on unauthenticated state */ }
    };

    syncWizardView();
    document.body.append(overlay);
    if (!isInitial || activeSetupToken) {
      loadDiscovery();
    }
    return overlay;
  }

  // --- First-Provisioning System Overview & Onboarding View (/onboarding, CASE-NERV-339) ---
  function buildOnboardingChecklist(status = {}, opts = {}) {
    const st = status || {};
    const reposCount = Number(st.repos_count || 0);
    const seatsCount = Number(st.seats_count || 0);
    const connsCount = Number(st.connectors_count || 0);
    const wsCount = Number(st.workspaces_count || 0);
    const doctorOk = opts.doctorOk === true;
    const doctorChecked = typeof opts.doctorOk === "boolean";
    return [
      {
        id: "doctor",
        required: true,
        done: doctorChecked ? doctorOk : (reposCount > 0 && seatsCount > 0),
        titleKey: "onboarding.check.doctor.title",
        descKey: "onboarding.check.doctor.desc",
        actionKey: "onboarding.check.doctor.action",
        path: "/settings",
      },
      {
        id: "repos",
        required: true,
        done: reposCount > 0,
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
        count: seatsCount,
        titleKey: "onboarding.check.seats.title",
        descKey: "onboarding.check.seats.desc",
        actionKey: "onboarding.check.seats.action",
        path: "/seats",
      },
      {
        id: "workspace_connectors",
        required: false,
        done: wsCount > 0 || connsCount > 0,
        count: wsCount + connsCount,
        titleKey: "onboarding.check.wsConn.title",
        descKey: "onboarding.check.wsConn.desc",
        actionKey: "onboarding.check.wsConn.action",
        path: "/workspaces/new",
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
      const row = document.createElement("div");
      row.className = `onboarding-check-item ${item.done ? "is-done" : "is-todo"}`;
      row.dataset.checkId = item.id;

      const icon = document.createElement("span");
      icon.className = "onboarding-check-mark";
      icon.textContent = item.done ? "✓" : "○";

      const info = document.createElement("div");
      info.className = "onboarding-check-info";
      const titleLine = document.createElement("div");
      titleLine.className = "onboarding-check-title-line";
      const itTitle = document.createElement("strong");
      itTitle.textContent = t(item.titleKey, item.titleKey);
      titleLine.append(itTitle);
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

    const footNote = document.createElement("p");
    footNote.className = "onboarding-foot-note";
    footNote.textContent = t("onboarding.footNote", "초기 설정을 마친 뒤에도 언제든지 /onboarding 경로로 직접 방문하거나 팀원에게 공유할 수 있습니다.");
    checkSec.append(footNote);
    pageEl.append(checkSec);

    container.append(pageEl);
  }
