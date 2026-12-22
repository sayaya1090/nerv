
  // --- Setup & Workspace Provisioning Engine (CASE-NERV-321) ---
  // Single source of onboarding guidance shared by both:
  //   - mode="initial" (/setup): inline guides expanded by default so first-run provisioning doubles as onboarding
  //   - mode="workspace" (adding a new workspace): inline guides hidden by default; toggled via "?" help buttons
  const PROVISION_GUIDE_SECTIONS = [
    {
      id: "node",
      initialOnly: true,
      titleKey: "setup.sec.node.title",
      whatKey: "setup.sec.node.what",
      defineKey: "setup.sec.node.define",
      workflowKey: "setup.sec.node.workflow",
    },
    {
      id: "repo",
      titleKey: "setup.sec.repo.title",
      whatKey: "setup.sec.repo.what",
      defineKey: "setup.sec.repo.define",
      workflowKey: "setup.sec.repo.workflow",
    },
    {
      id: "connector",
      titleKey: "setup.sec.connector.title",
      whatKey: "setup.sec.connector.what",
      defineKey: "setup.sec.connector.define",
      workflowKey: "setup.sec.connector.workflow",
    },
    {
      id: "endpoint",
      titleKey: "setup.sec.endpoint.title",
      whatKey: "setup.sec.endpoint.what",
      defineKey: "setup.sec.endpoint.define",
      workflowKey: "setup.sec.endpoint.workflow",
    },
    {
      id: "seats",
      titleKey: "setup.sec.seats.title",
      whatKey: "setup.sec.seats.what",
      defineKey: "setup.sec.seats.define",
      workflowKey: "setup.sec.seats.workflow",
    },
    {
      id: "stages",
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

  let activeSetupToken = "";

  async function setupFetch(path, options = {}) {
    const headers = {...(options.headers || {})};
    if (activeSetupToken) {
      headers["X-Nerv-Setup-Token"] = activeSetupToken;
    }
    return request(path, {...options, headers});
  }

  function renderProvisionGuideCard(sec, visible) {
    const card = document.createElement("div");
    card.className = "provision-guide-card";
    card.dataset.guideSection = sec.id;
    card.hidden = !visible;
    const rows = [
      [t("setup.guide.whatLabel", "무엇을 할 수 있나요?"), t(sec.whatKey, "")],
      [t("setup.guide.defineLabel", "무엇을 정의해야 하나요?"), t(sec.defineKey, "")],
      [t("setup.guide.workflowLabel", "어떻게 연결되나요?"), t(sec.workflowKey, "")],
    ];
    for (const [heading, body] of rows) {
      const p = document.createElement("p");
      p.className = "provision-guide-row";
      const strong = document.createElement("strong");
      strong.textContent = heading + " ";
      p.append(strong, document.createTextNode(body));
      card.append(p);
    }
    return card;
  }

  function openProvisioningModal(mode = "workspace", opts = {}) {
    const isInitial = mode === "initial";
    const existing = $("nerv-provision-overlay");
    if (existing) existing.remove();

    if (!isInitial && !opts.fromRoute && appPath() !== "/workspaces/new") {
      history.pushState(null, "", buildAppURL("/workspaces/new"));
    } else if (isInitial && appPath() !== "/setup") {
      history.replaceState(null, "", buildAppURL("/setup"));
    }

    const overlay = document.createElement("div");
    overlay.id = "nerv-provision-overlay";
    overlay.className = `provision-overlay is-${isInitial ? "initial" : "workspace"}`;
    overlay.dataset.mode = isInitial ? "initial" : "workspace";

    const shell = document.createElement("section");
    shell.className = "provision-shell";
    overlay.append(shell);

    const header = document.createElement("header");
    header.className = "provision-header";
    const titleWrap = document.createElement("div");
    const h2 = document.createElement("h2");
    h2.textContent = isInitial
      ? t("setup.initialTitle", "NERV 초기 프로비저닝")
      : t("setup.workspaceTitle", "새 워크스페이스 통합 프로비저닝");
    const sub = document.createElement("p");
    sub.className = "panel-sub";
    sub.textContent = isInitial
      ? t("setup.initialSub", "각 단계의 안내를 따라 노드와 첫 워크스페이스를 구성하면 바로 이슈·케이스·자동 PR·릴리즈 운영을 시작할 수 있습니다.")
      : t("setup.workspaceSub", "저장소·커넥터·에이전트 좌석·릴리즈 스테이지를 한 번에 구성합니다. 상세 설명이 필요하면 ? 버튼을 누르세요.");
    titleWrap.append(h2, sub);
    header.append(titleWrap);

    const headActions = document.createElement("div");
    headActions.className = "provision-header-actions";
    const guideVis = createProvisionGuideVisibility(mode);
    const guideCards = Object.create(null);

    const allHelpBtn = document.createElement("md-outlined-button");
    allHelpBtn.id = "provision-toggle-all-help";
    allHelpBtn.className = "provision-help-btn";
    allHelpBtn.type = "button";
    allHelpBtn.textContent = "? " + t("setup.helpAll", "전체 설명");
    allHelpBtn.onclick = () => {
      const anyHidden = Object.keys(guideCards).some(id => guideCards[id].hidden);
      for (const id of Object.keys(guideCards)) {
        guideVis[id] = anyHidden;
        guideCards[id].hidden = !anyHidden;
      }
    };
    headActions.append(allHelpBtn);

    if (!isInitial) {
      const closeBtn = document.createElement("md-text-button");
      closeBtn.id = "provision-close-btn";
      closeBtn.type = "button";
      closeBtn.textContent = t("shell.close", "닫기");
      closeBtn.onclick = () => {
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
          split.hidden = false;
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

    // Left pane: Temporary interactive provisioning guide agent
    const chatPane = document.createElement("aside");
    chatPane.className = "provision-chat-pane";
    const chatHead = document.createElement("div");
    chatHead.className = "provision-chat-head";
    const chatTitle = document.createElement("h3");
    chatTitle.textContent = t("setup.chatTitle", "프로비저닝 가이드 에이전트 (읽기 전용)");
    const harnessBadges = document.createElement("div");
    harnessBadges.id = "provision-harness-badges";
    harnessBadges.className = "provision-harness-badges";
    chatHead.append(chatTitle, harnessBadges);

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

    // Right pane: Live editable configuration draft
    const formPane = document.createElement("div");
    formPane.className = "provision-form-pane";
    split.append(formPane);

    const fields = Object.create(null);
    const makeSection = (sec) => {
      const card = document.createElement("section");
      card.className = "provision-section";
      card.dataset.section = sec.id;
      const sh = document.createElement("div");
      sh.className = "provision-section-head";
      const h = document.createElement("h4");
      h.textContent = t(sec.titleKey, sec.id);
      const helpBtn = document.createElement("button");
      helpBtn.type = "button";
      helpBtn.className = "provision-help-icon";
      helpBtn.setAttribute("aria-label", t("setup.helpSection", "이 섹션 설명 보기"));
      helpBtn.textContent = "?";
      const gCard = renderProvisionGuideCard(sec, guideVis[sec.id]);
      guideCards[sec.id] = gCard;
      helpBtn.onclick = () => {
        guideVis[sec.id] = gCard.hidden;
        gCard.hidden = !gCard.hidden;
      };
      sh.append(h, helpBtn);
      card.append(sh, gCard);
      const grid = document.createElement("div");
      grid.className = "form-grid";
      card.append(grid);
      formPane.append(card);
      return grid;
    };

    const addText = (parent, id, label, val = "", type = "text") => {
      const el = document.createElement("md-outlined-text-field");
      el.id = id;
      el.setAttribute("label", label);
      if (type !== "text") el.setAttribute("type", type);
      el.value = val;
      parent.append(el);
      fields[id] = el;
      return el;
    };

    let selectedHarness = "";

    if (isInitial) {
      const nodeGrid = makeSection(PROVISION_GUIDE_SECTIONS[0]);
      addText(nodeGrid, "prov-tier", t("setup.field.tier", "보안 티어 (hybrid-zones / vpc-private / airgapped)"), "hybrid-zones");
      addText(nodeGrid, "prov-admin-user", t("setup.field.adminUser", "초기 관리자 아이디 (선택)"), "admin");
      addText(nodeGrid, "prov-admin-pass", t("setup.field.adminPass", "초기 관리자 비밀번호 (8자 이상, 선택)"), "", "password");
    }

    const repoGrid = makeSection(PROVISION_GUIDE_SECTIONS[1]);
    addText(repoGrid, "prov-ws-id", t("setup.field.wsId", "워크스페이스 ID"), "");
    addText(repoGrid, "prov-ws-name", t("setup.field.wsName", "워크스페이스 이름"), "");
    addText(repoGrid, "prov-repo-id", t("setup.field.repoId", "저장소 ID"), "");
    addText(repoGrid, "prov-repo-path", t("setup.field.repoPath", "로컬 Git 저장소 경로"), "");

    const connGrid = makeSection(PROVISION_GUIDE_SECTIONS[2]);
    addText(connGrid, "prov-conn-name", t("setup.field.connName", "GitHub 커넥터 이름 (선택)"), "");
    addText(connGrid, "prov-conn-repo", t("setup.field.connRepo", "GitHub 저장소 (owner/repo)"), "");
    addText(connGrid, "prov-conn-auth", t("setup.field.connAuth", "인증 환경변수 (예: GITHUB_TOKEN)"), "GITHUB_TOKEN");

    const epGrid = makeSection(PROVISION_GUIDE_SECTIONS[3]);
    addText(epGrid, "prov-ep-name", t("setup.field.epName", "모델 엔드포인트 이름 (선택)"), "");
    addText(epGrid, "prov-ep-url", t("setup.field.epUrl", "모델 엔드포인트 URL (선택)"), "");
    addText(epGrid, "prov-vault-name", t("setup.field.vaultName", "Obsidian Vault 이름 (선택)"), "");
    addText(epGrid, "prov-vault-path", t("setup.field.vaultPath", "Obsidian Vault 경로 (선택)"), "");

    const seatGrid = makeSection(PROVISION_GUIDE_SECTIONS[4]);
    addText(seatGrid, "prov-seat-id", t("setup.field.seatId", "기본 에이전트 좌석 ID"), "");
    addText(seatGrid, "prov-seat-delegate", t("setup.field.seatDelegate", "하네스 (agy / claude / codex / magi / opencode)"), "codex");
    addText(seatGrid, "prov-seat-resp", t("setup.field.seatResp", "담당 업무 (R&R)"), "");
    addText(seatGrid, "prov-seat-inst", t("setup.field.seatInst", "행동 지침 초안"), "");

    const stageGrid = makeSection(PROVISION_GUIDE_SECTIONS[5]);
    addText(stageGrid, "prov-stage-staging", t("setup.field.stageStaging", "스테이징 스테이지 ID (선택)"), "");
    addText(stageGrid, "prov-stage-prod", t("setup.field.stageProd", "운영 스테이지 ID (선택)"), "");

    const checksBox = document.createElement("div");
    checksBox.id = "provision-checks";
    checksBox.className = "provision-checks";
    formPane.append(checksBox);

    const statusMsg = document.createElement("p");
    statusMsg.id = "provision-status";
    statusMsg.className = "panel-sub";
    formPane.append(statusMsg);

    const footer = document.createElement("div");
    footer.className = "form-actions provision-actions";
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
    footer.append(dryBtn, applyBtn);
    formPane.append(footer);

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

      const plan = {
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
      return plan;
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
              ? t("setup.chatWelcomeInitial", "안녕하세요! NERV 첫 프로비저닝을 도와드릴게요. 연결할 로컬 Git 저장소 경로(예: ~/IdeaProjects/my-app)를 알려주시면 구조를 분석해 우측 구성 초안을 자동으로 채워드리고, 각 항목으로 무엇을 할 수 있는지도 안내해 드립니다.")
              : t("setup.chatWelcomeWorkspace", "새 워크스페이스에 연결할 로컬 Git 저장소 경로를 입력해 주시면 커넥터·에이전트·스테이지 초안을 바로 채워드립니다.")
          );
        }
      } catch { /* ignore discovery error on unauthenticated state */ }
    };

    document.body.append(overlay);
    if (!isInitial || activeSetupToken) {
      loadDiscovery();
    }
    return overlay;
  }
