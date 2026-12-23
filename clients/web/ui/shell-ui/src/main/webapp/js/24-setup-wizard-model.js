
  // --- Setup & Workspace Provisioning Engine (CASE-NERV-321 / 330 / 333 / 352 / 359) ---
  // Architecture:
  //   Phase 1 (Core · Sequential): (initial: agent -> node) -> workspace
  //   Phase 2 (Fork Hub): modules grouped by priority/affinity (workspace: 4 modules / 2 groups; initial: 6 modules / 3 groups)
  //   Phase 3 (Dynamic Forked Steps): only selected modules in priority order (1/N .. N/N) with mid-step drop
  //   Phase 4 (Join): review & atomic apply
  const PROVISION_HARNESS_OPTIONS = ["agy", "claude", "codex", "magi", "opencode"];

  const PROVISION_FORK_GROUPS = [
    {
      id: "core_exec",
      initialOnly: false,
      titleKey: "setup.modGroup.coreExec.title",
      descKey: "setup.modGroup.coreExec.desc",
      badgeKey: "setup.modGroup.coreExec.badge",
    },
    {
      id: "automation",
      initialOnly: false,
      titleKey: "setup.modGroup.automation.title",
      descKey: "setup.modGroup.automation.desc",
      badgeKey: "setup.modGroup.automation.badge",
    },
    {
      id: "node_ext",
      initialOnly: true,
      titleKey: "setup.modGroup.nodeExt.title",
      descKey: "setup.modGroup.nodeExt.desc",
      badgeKey: "setup.modGroup.nodeExt.badge",
    },
  ];

  const PROVISION_FORK_MODULES = [
    {
      id: "repo",
      group: "core_exec",
      initialOnly: false,
      toggleKey: "enableRepo",
      checkboxId: "prov-mod-repo",
      fieldPrefix: "#prov-repo-",
      laterPath: "/settings",
      titleKey: "setup.sec.repo.title",
      summaryKey: "setup.mod.repo.summary",
      onKey: "setup.mod.repo.whenOn",
      offKey: "setup.mod.repo.whenOff",
    },
    {
      id: "seats",
      group: "core_exec",
      initialOnly: false,
      toggleKey: "enableSeat",
      checkboxId: "prov-mod-seats",
      fieldPrefix: "#prov-seat-",
      laterPath: "/companions",
      titleKey: "setup.sec.seats.title",
      summaryKey: "setup.mod.seats.summary",
      onKey: "setup.mod.seats.whenOn",
      offKey: "setup.mod.seats.whenOff",
    },
    {
      id: "connector",
      group: "automation",
      initialOnly: false,
      toggleKey: "enableConnector",
      checkboxId: "prov-mod-connector",
      fieldPrefix: "#prov-conn-",
      laterPath: "/settings",
      titleKey: "setup.sec.connector.title",
      summaryKey: "setup.mod.connector.summary",
      onKey: "setup.mod.connector.whenOn",
      offKey: "setup.mod.connector.whenOff",
    },
    {
      id: "stages",
      group: "automation",
      initialOnly: false,
      toggleKey: "enableStages",
      checkboxId: "prov-mod-stages",
      fieldPrefix: "#prov-stage-",
      laterPath: "/releases/stages",
      titleKey: "setup.sec.stages.title",
      summaryKey: "setup.mod.stages.summary",
      onKey: "setup.mod.stages.whenOn",
      offKey: "setup.mod.stages.whenOff",
    },
    {
      id: "endpoint",
      group: "node_ext",
      initialOnly: true,
      toggleKey: "enableEndpoint",
      checkboxId: "prov-mod-endpoint",
      fieldPrefix: "#prov-ep-",
      laterPath: "/settings",
      titleKey: "setup.sec.endpoint.title",
      summaryKey: "setup.mod.endpoint.summary",
      onKey: "setup.mod.endpoint.whenOn",
      offKey: "setup.mod.endpoint.whenOff",
    },
    {
      id: "vault",
      group: "node_ext",
      initialOnly: true,
      toggleKey: "enableVault",
      checkboxId: "prov-mod-vault",
      fieldPrefix: "#prov-vault-",
      laterPath: "/settings",
      titleKey: "setup.sec.vault.title",
      summaryKey: "setup.mod.vault.summary",
      onKey: "setup.mod.vault.whenOn",
      offKey: "setup.mod.vault.whenOff",
    },
  ];

  function getForkModulesForMode(mode) {
    const isInitial = mode === "initial";
    return PROVISION_FORK_MODULES.filter(m => isInitial || !m.initialOnly);
  }

  function getForkGroupsForMode(mode) {
    const isInitial = mode === "initial";
    return PROVISION_FORK_GROUPS.filter(g => isInitial || !g.initialOnly);
  }

  function validateMultiRepos(rows = []) {
    const errs = [];
    const seen = new Set();
    let completeCount = 0;
    rows.forEach((r, idx) => {
      const id = String(r?.id ?? "").trim();
      const pathVal = String(r?.path ?? "").trim();
      const idKey = idx === 0 ? "prov-repo-id" : `prov-repo-id-${idx}`;
      const pathKey = idx === 0 ? "prov-repo-path" : `prov-repo-path-${idx}`;
      if (!id && !pathVal) {
        if (idx === 0 && rows.length === 1) {
          errs.push({fieldId: idKey, msgKey: "setup.val.repoIdRequired"});
          errs.push({fieldId: pathKey, msgKey: "setup.val.repoPathRequired"});
        }
        return;
      }
      if (!id) errs.push({fieldId: idKey, msgKey: "setup.val.repoIdRequired"});
      if (!pathVal) errs.push({fieldId: pathKey, msgKey: "setup.val.repoPathRequired"});
      if (id) {
        if (seen.has(id)) {
          errs.push({fieldId: idKey, msgKey: "setup.val.repoIdDuplicate"});
        }
        seen.add(id);
      }
      if (id && pathVal) completeCount++;
    });
    if (completeCount === 0 && errs.length === 0) {
      errs.push({fieldId: "prov-repo-id", msgKey: "setup.val.repoIdRequired"});
      errs.push({fieldId: "prov-repo-path", msgKey: "setup.val.repoPathRequired"});
    }
    return {valid: errs.length === 0, errors: errs};
  }

  function validateMultiSeats(rows = []) {
    const errs = [];
    const seen = new Set();
    let completeCount = 0;
    rows.forEach((r, idx) => {
      const sid = String(r?.seat_id ?? "").trim();
      const del = String(r?.delegate ?? "").trim();
      const idKey = idx === 0 ? "prov-seat-id" : `prov-seat-id-${idx}`;
      const delKey = idx === 0 ? "prov-seat-delegate" : `prov-seat-delegate-${idx}`;
      if (!sid && !del) {
        if (idx === 0 && rows.length === 1) {
          errs.push({fieldId: idKey, msgKey: "setup.val.seatIdRequired"});
          errs.push({fieldId: delKey, msgKey: "setup.val.seatDelegateRequired"});
        }
        return;
      }
      if (!sid) errs.push({fieldId: idKey, msgKey: "setup.val.seatIdRequired"});
      if (!del) errs.push({fieldId: delKey, msgKey: "setup.val.seatDelegateRequired"});
      if (sid) {
        if (seen.has(sid)) {
          errs.push({fieldId: idKey, msgKey: "setup.val.seatIdDuplicate"});
        }
        seen.add(sid);
      }
      if (sid && del) completeCount++;
    });
    if (completeCount === 0 && errs.length === 0) {
      errs.push({fieldId: "prov-seat-id", msgKey: "setup.val.seatIdRequired"});
      errs.push({fieldId: "prov-seat-delegate", msgKey: "setup.val.seatDelegateRequired"});
    }
    return {valid: errs.length === 0, errors: errs};
  }

  const PROVISION_GUIDE_SECTIONS = [
    {
      id: "agent",
      phase: "core",
      initialOnly: true,
      optional: false,
      titleKey: "setup.sec.agent.title",
      whatKey: "setup.sec.agent.what",
      defineKey: "setup.sec.agent.define",
      workflowKey: "setup.sec.agent.workflow",
    },
    {
      id: "node",
      phase: "core",
      initialOnly: true,
      optional: false,
      titleKey: "setup.sec.node.title",
      whatKey: "setup.sec.node.what",
      defineKey: "setup.sec.node.define",
      workflowKey: "setup.sec.node.workflow",
    },
    {
      id: "join_cluster",
      phase: "core",
      initialOnly: true,
      optional: false,
      titleKey: "setup.sec.joinCluster.title",
      whatKey: "setup.sec.joinCluster.what",
      defineKey: "setup.sec.joinCluster.define",
      workflowKey: "setup.sec.joinCluster.workflow",
    },
    {
      id: "workspace",
      phase: "core",
      optional: false,
      titleKey: "setup.sec.workspace.title",
      whatKey: "setup.sec.workspace.what",
      defineKey: "setup.sec.workspace.define",
      workflowKey: "setup.sec.workspace.workflow",
    },
    {
      id: "modules",
      phase: "fork_hub",
      optional: false,
      titleKey: "setup.sec.modules.title",
      whatKey: "setup.sec.modules.what",
      defineKey: "setup.sec.modules.define",
      workflowKey: "setup.sec.modules.workflow",
    },
    {
      id: "repo",
      phase: "fork",
      optional: true,
      titleKey: "setup.sec.repo.title",
      whatKey: "setup.sec.repo.what",
      defineKey: "setup.sec.repo.define",
      workflowKey: "setup.sec.repo.workflow",
    },
    {
      id: "connector",
      phase: "fork",
      optional: true,
      titleKey: "setup.sec.connector.title",
      whatKey: "setup.sec.connector.what",
      defineKey: "setup.sec.connector.define",
      workflowKey: "setup.sec.connector.workflow",
    },
    {
      id: "endpoint",
      phase: "fork",
      optional: true,
      titleKey: "setup.sec.endpoint.title",
      whatKey: "setup.sec.endpoint.what",
      defineKey: "setup.sec.endpoint.define",
      workflowKey: "setup.sec.endpoint.workflow",
    },
    {
      id: "vault",
      phase: "fork",
      optional: true,
      titleKey: "setup.sec.vault.title",
      whatKey: "setup.sec.vault.what",
      defineKey: "setup.sec.vault.define",
      workflowKey: "setup.sec.vault.workflow",
    },
    {
      id: "seats",
      phase: "fork",
      optional: true,
      titleKey: "setup.sec.seats.title",
      whatKey: "setup.sec.seats.what",
      defineKey: "setup.sec.seats.define",
      workflowKey: "setup.sec.seats.workflow",
    },
    {
      id: "stages",
      phase: "fork",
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

  function selectedModulesFromToggles(toggles = {}) {
    const out = {};
    for (const mod of PROVISION_FORK_MODULES) {
      out[mod.id] = Boolean(toggles[mod.toggleKey]);
    }
    return out;
  }

  function parsePeerInvitePayload(raw) {
    const trimmed = String(raw || "").trim();
    if (!trimmed) return {ok: false, error: "empty"};
    try {
      let jsonStr = "";
      if (trimmed.startsWith("nerv-peer-v1:")) {
        const b64url = trimmed.slice("nerv-peer-v1:".length).trim();
        const b64 = b64url.replace(/-/g, "+").replace(/_/g, "/");
        const padded = b64 + "=".repeat((4 - (b64.length % 4)) % 4);
        if (typeof atob === "function") {
          const bin = atob(padded);
          const bytes = Uint8Array.from(bin, c => c.charCodeAt(0));
          jsonStr = typeof TextDecoder === "function" ? new TextDecoder().decode(bytes) : bin;
        } else if (typeof Buffer !== "undefined") {
          jsonStr = Buffer.from(padded, "base64").toString("utf8");
        }
      } else if (trimmed.startsWith("{")) {
        jsonStr = trimmed;
      } else {
        return {ok: false, error: "prefix"};
      }
      const parsed = JSON.parse(jsonStr);
      if (!parsed || typeof parsed !== "object") return {ok: false, error: "json"};
      const bundle = {
        v: Number(parsed.v || 1),
        node_id: String(parsed.node_id || "").trim(),
        url: String(parsed.url || "").trim(),
        cert_sha256: String(parsed.cert_sha256 || "").trim(),
        zone: String(parsed.zone || "secure").trim() || "secure",
        project: String(parsed.project || "").trim(),
        pairing_token: String(parsed.pairing_token || "").trim(),
        expires_at: String(parsed.expires_at || "").trim(),
      };
      if (!bundle.url || !bundle.project || !bundle.pairing_token) {
        return {ok: false, error: "incomplete"};
      }
      return {ok: true, bundle};
    } catch {
      return {ok: false, error: "parse"};
    }
  }

  function resolveWorkspaceStartModeFromSearch(searchStr = "") {
    const raw = String(searchStr || "").trim();
    if (!raw) return "standalone";
    const cleaned = raw.startsWith("?") ? raw.slice(1) : raw;
    try {
      const params = new URLSearchParams(cleaned);
      const m = String(params.get("mode") || "").trim().toLowerCase();
      if (m === "join" || m === "join_cluster") return "join_cluster";
    } catch (_) {
      if (/(?:^|&)mode=(?:join|join_cluster)(?:&|$)/i.test(cleaned)) return "join_cluster";
    }
    return "standalone";
  }

  function getProvisionSteps(mode, selectedModules = {}, startMode = "standalone") {
    const isInitial = mode === "initial";
    const isJoin = startMode === "join_cluster";
    const secById = Object.fromEntries(PROVISION_GUIDE_SECTIONS.map(s => [s.id, s]));
    const steps = [];
    const coreIds = isInitial
      ? (isJoin ? ["agent", "node", "join_cluster"] : ["agent", "node", "workspace"])
      : (isJoin ? ["join_cluster"] : ["workspace"]);
    coreIds.forEach((id, idx) => {
      const sec = secById[id];
      steps.push({
        id: sec.id,
        phase: "core",
        coreIndex: idx + 1,
        optional: false,
        titleKey: sec.titleKey,
        shortKey: `setup.wizard.step.${sec.id}`,
        whatKey: sec.whatKey,
        defineKey: sec.defineKey,
        workflowKey: sec.workflowKey,
      });
    });

    const hub = secById.modules;
    const modulesWhatKey = isJoin
      ? "setup.sec.modules.whatJoin"
      : (isInitial ? hub.whatKey : "setup.sec.modules.whatWorkspace");
    steps.push({
      id: "modules",
      phase: "fork_hub",
      optional: false,
      titleKey: hub.titleKey,
      shortKey: "setup.wizard.step.modules",
      whatKey: modulesWhatKey,
      defineKey: hub.defineKey,
      workflowKey: hub.workflowKey,
    });

    const allowedForkMods = isJoin
      ? getForkModulesForMode(mode).filter(m => m.id === "repo" || m.id === "seats")
      : getForkModulesForMode(mode);
    const chosen = allowedForkMods.filter(m => Boolean(selectedModules && selectedModules[m.id]));
    chosen.forEach((m, idx) => {
      const sec = secById[m.id];
      steps.push({
        id: sec.id,
        phase: "fork",
        forkIndex: idx + 1,
        forkTotal: chosen.length,
        optional: true,
        titleKey: sec.titleKey,
        shortKey: `setup.wizard.step.${sec.id}`,
        whatKey: sec.whatKey,
        defineKey: sec.defineKey,
        workflowKey: sec.workflowKey,
      });
    });

    steps.push({
      id: "review",
      phase: "join",
      optional: false,
      titleKey: "setup.wizard.step.review.title",
      shortKey: "setup.wizard.step.review",
      whatKey: "setup.wizard.step.review.what",
      defineKey: "setup.wizard.step.review.define",
      workflowKey: "setup.wizard.step.review.workflow",
    });
    return steps;
  }

  function createProvisionWizardState(mode, selectedModules = {}, startMode = "standalone") {
    const normalizedMode = mode === "initial" ? "initial" : "workspace";
    const normalizedStart = startMode === "join_cluster" ? "join_cluster" : "standalone";
    const sel = {};
    for (const mod of getForkModulesForMode(normalizedMode)) {
      sel[mod.id] = Boolean(selectedModules && selectedModules[mod.id]);
    }
    const steps = getProvisionSteps(normalizedMode, sel, normalizedStart);
    return {
      mode: normalizedMode,
      startMode: normalizedStart,
      selectedModules: sel,
      steps,
      index: 0,
      visited: {[steps[0].id]: true},
      skipped: {},
    };
  }

  function syncProvisionWizardSteps(state, selectedModules, stayOnId = "", startMode = "") {
    if (!state) return state;
    const prevId = stayOnId || state.steps?.[state.index]?.id || "";
    if (startMode) {
      state.startMode = startMode === "join_cluster" ? "join_cluster" : "standalone";
    }
    const sel = {};
    for (const mod of getForkModulesForMode(state.mode)) {
      sel[mod.id] = Boolean(selectedModules && selectedModules[mod.id]);
    }
    state.selectedModules = sel;
    state.steps = getProvisionSteps(state.mode, sel, state.startMode || "standalone");
    const keepIdx = prevId ? state.steps.findIndex(s => s.id === prevId) : -1;
    if (keepIdx >= 0) {
      state.index = keepIdx;
    } else if (state.index >= state.steps.length) {
      state.index = Math.max(0, state.steps.length - 1);
    }
    const cur = state.steps[state.index];
    if (cur) state.visited[cur.id] = true;
    return state;
  }

  function stepProvisionWizard(state, action, targetId) {
    if (!state || !Array.isArray(state.steps) || state.steps.length === 0) return state;
    const lastIdx = state.steps.length - 1;
    const cur = state.steps[state.index];
    if (action === "next" && state.index < lastIdx) {
      delete state.skipped[cur.id];
      state.index += 1;
    } else if ((action === "skip" || action === "drop") && cur && cur.phase === "fork") {
      state.selectedModules[cur.id] = false;
      state.skipped[cur.id] = true;
      const curIdx = state.index;
      state.steps = getProvisionSteps(state.mode, state.selectedModules, state.startMode || "standalone");
      state.index = Math.min(curIdx, state.steps.length - 1);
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

  function resolveProvisionModuleForSelector(selector) {
    const sel = String(selector || "").trim();
    if (!sel) return {stepId: "", moduleId: "", autoEnable: false};
    for (const mod of PROVISION_FORK_MODULES) {
      if (sel === "#" + mod.checkboxId) {
        return {stepId: "modules", moduleId: mod.id, autoEnable: false};
      }
      if (sel.startsWith(mod.fieldPrefix)) {
        return {stepId: mod.id, moduleId: mod.id, autoEnable: true};
      }
    }
    if (sel.startsWith("#prov-join-")) return {stepId: "join_cluster", moduleId: "", autoEnable: false};
    if (sel.startsWith("#prov-ws-")) return {stepId: "workspace", moduleId: "", autoEnable: false};
    if (sel === "#prov-tier" || sel.startsWith("#prov-admin-") || sel === "#prov-toggle-admin") {
      return {stepId: "node", moduleId: "", autoEnable: false};
    }
    if (sel === "#prov-bootstrap-harness") return {stepId: "agent", moduleId: "", autoEnable: false};
    return {stepId: "", moduleId: "", autoEnable: false};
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
    } else if (stepId === "join_cluster") {
      const inv = val("prov-join-invite");
      if (inv) {
        const parsed = parsePeerInvitePayload(inv);
        if (!parsed.ok) {
          fail("prov-join-invite", "setup.val.joinInviteInvalid");
        }
      } else {
        if (!val("prov-join-url")) fail("prov-join-url", "setup.val.joinUrlRequired");
        if (!val("prov-join-project")) fail("prov-join-project", "setup.val.joinProjectRequired");
        if (!val("prov-join-token")) fail("prov-join-token", "setup.val.joinTokenRequired");
      }
    } else if (stepId === "workspace") {
      const wsId = val("prov-ws-id");
      if (!wsId) {
        fail("prov-ws-id", "setup.val.wsIdRequired");
      } else if (!/^[a-z0-9][a-z0-9_-]*$/.test(wsId)) {
        fail("prov-ws-id", "setup.val.wsIdFormat");
      }
    } else if (stepId === "modules") {
      return {valid: true, errors: []};
    } else if (stepId === "repo") {
      if (toggles.enableRepo) {
        const repoRows = Array.isArray(values.__repos)
          ? values.__repos
          : [{id: val("prov-repo-id"), path: val("prov-repo-path")}];
        const rRes = validateMultiRepos(repoRows);
        for (const e of rRes.errors) errs.push(e);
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
    } else if (stepId === "vault") {
      if (toggles.enableVault) {
        if (!val("prov-vault-name")) fail("prov-vault-name", "setup.val.vaultNameRequired");
        if (!val("prov-vault-path")) fail("prov-vault-path", "setup.val.vaultPathRequired");
      }
    } else if (stepId === "seats") {
      if (toggles.enableSeat) {
        const seatRows = Array.isArray(values.__seats)
          ? values.__seats
          : [{seat_id: val("prov-seat-id"), delegate: val("prov-seat-delegate")}];
        const sRes = validateMultiSeats(seatRows);
        for (const e of sRes.errors) errs.push(e);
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
    const isInitial = mode === "initial";
    const isJoin = isInitial && (toggles?.__startMode === "join_cluster");
    const modulesOverviewKey = isJoin
      ? "setup.tour.modules.overviewJoin"
      : (isInitial ? "setup.tour.modules.overview" : "setup.tour.modules.overviewWorkspace");
    const selectedModules = selectedModulesFromToggles(toggles);
    const steps = getProvisionSteps(mode, selectedModules, toggles?.__startMode || "standalone");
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
      join_cluster: [
        {stepId: "join_cluster", selector: '.provision-section[data-section="join_cluster"]', overview: true, msgKey: "setup.tour.joinCluster.overview"},
        {stepId: "join_cluster", selector: "#prov-join-invite", msgKey: "setup.tour.joinCluster.invite"},
        {stepId: "join_cluster", selector: "#prov-join-url", msgKey: "setup.tour.joinCluster.fields"},
      ],
      workspace: [
        {stepId: "workspace", selector: '.provision-section[data-section="workspace"]', overview: true, msgKey: "setup.tour.workspace.overview"},
        {stepId: "workspace", selector: "#prov-ws-id", msgKey: "setup.tour.repo.ws"},
        {stepId: "workspace", selector: "#prov-ws-name", msgKey: "setup.tour.repo.wsName"},
        {stepId: "workspace", selector: "#prov-ws-desc", msgKey: "setup.tour.workspace.desc"},
      ],
      modules: [
        {stepId: "modules", selector: '.provision-section[data-section="modules"]', overview: true, msgKey: modulesOverviewKey},
        {stepId: "modules", selector: "#provision-modules-grid", msgKey: "setup.tour.modules.grid"},
      ],
      repo: [
        {stepId: "repo", selector: '.provision-section[data-section="repo"]', overview: true, msgKey: "setup.tour.repo.overview"},
        {stepId: "repo", selector: "#prov-repo-path", msgKey: "setup.tour.repo.path"},
      ],
      connector: [
        {stepId: "connector", selector: '.provision-section[data-section="connector"]', overview: true, msgKey: "setup.tour.connector.overview"},
        {stepId: "connector", selector: "#prov-conn-repo", msgKey: "setup.tour.connector.repo"},
        {stepId: "connector", selector: "#prov-conn-auth", msgKey: "setup.tour.connector.auth"},
      ],
      endpoint: [
        {stepId: "endpoint", selector: '.provision-section[data-section="endpoint"]', overview: true, msgKey: "setup.tour.endpoint.overview"},
        {stepId: "endpoint", selector: "#prov-ep-url", msgKey: "setup.tour.endpoint.url"},
      ],
      vault: [
        {stepId: "vault", selector: '.provision-section[data-section="vault"]', overview: true, msgKey: "setup.tour.vault.overview"},
        {stepId: "vault", selector: "#prov-vault-path", msgKey: "setup.tour.endpoint.vault"},
      ],
      seats: [
        {stepId: "seats", selector: '.provision-section[data-section="seats"]', overview: true, msgKey: "setup.tour.seats.overview"},
        {stepId: "seats", selector: "#prov-seat-delegate", msgKey: "setup.tour.seats.delegate"},
        {stepId: "seats", selector: "#prov-seat-inst", msgKey: "setup.tour.seats.inst"},
      ],
      stages: [
        {stepId: "stages", selector: '.provision-section[data-section="stages"]', overview: true, msgKey: "setup.tour.stages.overview"},
        {stepId: "stages", selector: "#prov-stage-staging", msgKey: "setup.tour.stages.pipeline"},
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
        stepId: steps[startIdx]?.id || steps[0]?.id || "workspace",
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

