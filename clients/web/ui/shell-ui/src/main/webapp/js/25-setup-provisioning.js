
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
      selectedModulesFromToggles(toggles),
      initialStartMode
    );
    let selectedHarness = "";
    let selectedModel = "";
    let discoveredHarnesses = [];
    let tourRunning = false;
    let lastForkToggledId = "";
    let reviewVerifyState = "pending"; // pending | running | ok | fail | missing
    let lastReviewCheckMap = Object.create(null);
    let reviewDryRunSeq = 0;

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
      stages: () => t("setup.aside.tip.stages", "스테이징은 CI 통과 시 자동 승격되고, 운영 스테이지는 /inbox에 배포 승인 카드를 발행해 사람 검토 후 배포합니다."),
      review: () => t("setup.aside.tip.review", "먼저 사전 검증(Dry-Run)으로 경로·커넥터·컴패니언 정합성을 확인한 뒤 적용하세요. 생성 후에도 /settings와 /seats에서 언제든 수정할 수 있습니다."),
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
        for (const el of card.querySelectorAll("md-outlined-text-field")) {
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
      delegate: String(e.delegateField?.value || "").trim() || selectedHarness || "codex",
      repo_id: String(e.repoField?.value || "").trim(),
      responsibility: String(e.respField?.value || "").trim(),
      instructions: String(e.instField?.value || "").trim(),
    }));
    const collectFieldValues = () => {
      const vals = Object.create(null);
      for (const k of Object.keys(fields)) {
        vals[k] = fields[k]?.value ?? "";
      }
      vals.__repos = collectRepoRows();
      vals.__seats = collectSeatRows();
      return vals;
    };

    const checkAndShowStepErrors = (stepId) => {
      clearStepErrors(stepId);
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
      const installedMap = new Map(discoveredHarnesses.map(h => [h.name, Boolean(h.installed)]));
      const list = [...PROVISION_HARNESS_OPTIONS];
      for (const h of discoveredHarnesses) {
        if (h.name && !list.includes(h.name)) list.push(h.name);
      }
      return list.map(name => ({
        value: name,
        label: installedMap.get(name)
          ? `${name} · ✓ ${t("setup.harness.installed", "설치됨")}`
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
    const allStepsCatalog = getProvisionSteps(isInitial ? "initial" : "workspace", {
      repo: true, seats: true, connector: true, stages: true, endpoint: true, vault: true,
    });
    const stepById = Object.fromEntries(allStepsCatalog.map(s => [s.id, s]));
    const joinSteps = getProvisionSteps(isInitial ? "initial" : "workspace", {}, "join_cluster");
    const jc = joinSteps.find(s => s.id === "join_cluster");
    if (jc) stepById.join_cluster = jc;
    const stepIndexOf = (id) => Math.max(0, wizard.steps.findIndex(s => s.id === id));

    const setForkModuleSelected = (modId, checked, optsMod = {}) => {
      const mod = getForkModulesForMode(wizard.mode).find(m => m.id === modId);
      if (!mod) return;
      const nextVal = Boolean(checked);
      toggles[mod.toggleKey] = nextVal;
      if (nextVal) delete wizard.skipped[modId];
      else clearStepErrors(modId);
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
        lastForkToggledId = nextVal ? modId : "";
        syncProvisionWizardSteps(wizard, selectedModulesFromToggles(toggles), optsMod.stayOnId || "");
        syncWizardView("none");
      }
    };

    const syncSeatRepoOptions = () => {
      const validRepos = collectRepoRows().filter(r => r.id);
      const opts = [
        {value: "", label: t("setup.seat.repoNone", "저장소 미지정 (워크스페이스 기본)")},
        ...validRepos.map(r => ({value: r.id, label: r.path ? `${r.id} (${r.path})` : r.id})),
      ];
      for (const entry of seatEntries) {
        if (!entry.repoField) continue;
        const cur = String(entry.repoField.value || "").trim();
        const nextDesired = (cur && validRepos.some(r => r.id === cur))
          ? cur
          : (validRepos.length === 1 ? validRepos[0].id : "");
        syncSelectOptions(entry.repoField, opts, nextDesired);
      }
    };

    const syncAllHarnessSelects = () => {
      const opts = harnessSelectOptions();
      if (fields["prov-bootstrap-harness"]) {
        const cur = String(fields["prov-bootstrap-harness"].value || selectedHarness || "codex").trim();
        syncSelectOptions(fields["prov-bootstrap-harness"], opts, cur);
      }
      for (const entry of seatEntries) {
        if (entry.delegateField) {
          const cur = String(entry.delegateField.value || selectedHarness || "codex").trim();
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
            selectedHarness = nextVal.trim();
            if (selectedHarness && seatEntries[0]?.delegateField) {
              syncSelectOptions(seatEntries[0].delegateField, harnessSelectOptions(), selectedHarness);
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
        syncProvisionWizardSteps(wizard, selectedModulesFromToggles(toggles), "node", nextMode);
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
          selectedModulesFromToggles(toggles),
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
    let parsedJoinNodeId = "";
    let parsedJoinCert = "";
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
          parsedJoinNodeId = "";
          parsedJoinCert = "";
          return;
        }
        const parsed = parsePeerInvitePayload(raw);
        parseStatus.hidden = false;
        if (parsed.ok) {
          const b = parsed.bundle;
          parsedJoinNodeId = b.node_id || "";
          parsedJoinCert = b.cert_sha256 || "";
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

    const modulesGroupsWrap = document.createElement("div");
    modulesGroupsWrap.id = "provision-modules-grid";
    modulesGroupsWrap.className = "provision-module-groups";

    const modeForkGroups = getForkGroupsForMode(wizard.mode);
    const modeForkModules = getForkModulesForMode(wizard.mode);
    for (const grp of modeForkGroups) {
      const grpMods = modeForkModules.filter(m => m.group === grp.id);
      if (grpMods.length === 0) continue;
      const grpSec = document.createElement("div");
      grpSec.className = `provision-module-group is-${grp.id}`;
      grpSec.dataset.group = grp.id;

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
        const mTitle = document.createElement("strong");
        mTitle.textContent = t(mod.titleKey, mod.id);
        const mSummary = document.createElement("span");
        mSummary.textContent = t(mod.summaryKey, "");
        mTitleWrap.append(mTitle, mSummary);
        mHead.append(cb, mTitleWrap);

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

        mCard.append(mHead, mGuide);
        mCard.addEventListener("click", () => {
          setForkModuleSelected(mod.id, !toggles[mod.toggleKey], {stayOnId: "modules"});
        });
        moduleCardControls[mod.id] = {card: mCard, checkbox: cb};
        gGrid.append(mCard);
      }
      grpSec.append(gGrid);
      modulesGroupsWrap.append(grpSec);
    }
    modulesContent.append(modulesGroupsWrap);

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
      const rmBtn = document.createElement("button");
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

    // --- Fork Step: seats (Dynamic Multi-Seat Team Cards) ---
    const seatContent = makeStepCard(stepById.seats, stepIndexOf("seats"));
    const seatsList = document.createElement("div");
    seatsList.id = "provision-seats-list";
    seatsList.className = "provision-dyn-list";
    seatContent.append(seatsList);

    const reindexSeatRows = () => {
      seatEntries.forEach((entry, idx) => {
        const idKey = idx === 0 ? "prov-seat-id" : `prov-seat-id-${idx}`;
        const delKey = idx === 0 ? "prov-seat-delegate" : `prov-seat-delegate-${idx}`;
        const repoKey = idx === 0 ? "prov-seat-repo" : `prov-seat-repo-${idx}`;
        const respKey = idx === 0 ? "prov-seat-resp" : `prov-seat-resp-${idx}`;
        const instKey = idx === 0 ? "prov-seat-inst" : `prov-seat-inst-${idx}`;
        entry.idField.id = idKey;
        entry.delegateField.id = delKey;
        entry.repoField.id = repoKey;
        entry.respField.id = respKey;
        entry.instField.id = instKey;
        fields[idKey] = entry.idField;
        fields[delKey] = entry.delegateField;
        fields[repoKey] = entry.repoField;
        fields[respKey] = entry.respField;
        fields[instKey] = entry.instField;
        entry.titleEl.textContent = t("setup.seat.rowTitle", "컴패니언 #{num}", {num: idx + 1});
        entry.removeBtn.hidden = seatEntries.length <= 1;
      });
    };

    const addSeatRow = (initial = {}, animate = false) => {
      const idx = seatEntries.length;
      const row = document.createElement("div");
      row.className = `provision-dyn-row${animate ? " is-row-entering" : ""}`;

      const rHead = document.createElement("div");
      rHead.className = "provision-dyn-row-head";
      const rTitle = document.createElement("span");
      rTitle.className = "provision-dyn-row-title";
      const rmBtn = document.createElement("button");
      rmBtn.type = "button";
      rmBtn.className = "provision-row-remove";
      rmBtn.textContent = t("setup.row.remove", "삭제");
      rHead.append(rTitle, rmBtn);

      const grid = document.createElement("div");
      grid.className = "form-grid";
      const idKey = idx === 0 ? "prov-seat-id" : `prov-seat-id-${idx}`;
      const delKey = idx === 0 ? "prov-seat-delegate" : `prov-seat-delegate-${idx}`;
      const repoKey = idx === 0 ? "prov-seat-repo" : `prov-seat-repo-${idx}`;
      const respKey = idx === 0 ? "prov-seat-resp" : `prov-seat-resp-${idx}`;
      const instKey = idx === 0 ? "prov-seat-inst" : `prov-seat-inst-${idx}`;

      const idField = addText(
        grid,
        idKey,
        t("setup.field.seatId", "컴패니언 ID"),
        initial.seat_id || "",
        {
          required: true,
          placeholder: idx === 0 ? "backend-lead" : "frontend-lead",
          supportingText: t("setup.hint.seatId", "콘솔과 독에서 표시할 에이전트 ID"),
        }
      );
      const delegateField = addSelect(
        grid,
        delKey,
        t("setup.field.seatDelegate", "실행 하네스"),
        harnessSelectOptions(),
        initial.delegate || selectedHarness || "codex",
        {
          required: true,
          supportingText: t("setup.hint.seatDelegate", "설치된 CLI 하네스 선택"),
        }
      );
      const repoField = addSelect(
        grid,
        repoKey,
        t("setup.field.seatRepo", "담당 저장소"),
        [{value: "", label: t("setup.seat.repoNone", "저장소 미지정 (워크스페이스 기본)")}],
        initial.repo_id || "",
        {
          spanFull: true,
          supportingText: t("setup.hint.seatRepo", "작업 저장소 단계에서 등록한 저장소 선택"),
        }
      );
      const respField = addText(
        grid,
        respKey,
        t("setup.field.seatResp", "담당 업무 (R&R)"),
        initial.responsibility || "",
        {
          spanFull: true,
          placeholder: t("setup.ph.seatResp", "Go 백엔드 API 및 테스트"),
          supportingText: t("setup.hint.seatResp", "새 이슈 자동 추천 기준"),
        }
      );
      const instField = addText(
        grid,
        instKey,
        t("setup.field.seatInst", "행동 지침 초안"),
        initial.instructions || "",
        {
          spanFull: true,
          placeholder: t("setup.ph.seatInst", "소스 변경은 PR 생성, 테스트 통과 후 보고"),
          supportingText: t("setup.hint.seatInst", "매 턴 주입되는 상시 팀 규칙"),
        }
      );

      row.append(rHead, grid);
      seatsList.append(row);
      const entry = {row, titleEl: rTitle, removeBtn: rmBtn, idField, delegateField, repoField, respField, instField};
      seatEntries.push(entry);

      rmBtn.onclick = () => {
        if (seatEntries.length <= 1) return;
        const removeNow = () => {
          const pos = seatEntries.indexOf(entry);
          if (pos >= 0) seatEntries.splice(pos, 1);
          row.remove();
          reindexSeatRows();
        };
        row.classList.add("is-row-leaving");
        setTimeout(removeNow, 140);
      };

      reindexSeatRows();
      syncSeatRepoOptions();
      if (initial.repo_id && repoField) {
        repoField.value = initial.repo_id;
      }
      if (animate) idField.focus?.();
      return entry;
    };
    addSeatRow({}, false);

    const seatActions = document.createElement("div");
    seatActions.className = "provision-dyn-actions";
    const addSeatBtn = document.createElement("md-outlined-button");
    addSeatBtn.id = "provision-add-seat-btn";
    addSeatBtn.type = "button";
    addSeatBtn.textContent = t("setup.seat.addBtn", "+ 에이전트 추가");
    addSeatBtn.onclick = () => addSeatRow({}, true);
    seatActions.append(addSeatBtn);
    seatContent.append(seatActions);

    // --- Fork Step: connector ---
    const connContent = makeStepCard(stepById.connector, stepIndexOf("connector"));
    const connGrid = document.createElement("div");
    connGrid.className = "form-grid";
    connContent.append(connGrid);
    const connProviderField = addSelect(
      connGrid,
      "prov-conn-provider",
      t("setup.field.connProvider", "커넥터 프로바이더"),
      [
        {value: "github", label: "GitHub"},
        {value: "gitlab", label: "GitLab"},
      ],
      "github",
      {
        required: true,
        spanFull: true,
        supportingText: t("setup.hint.connProvider", "이슈·PR·CI를 연동할 외부 플랫폼 선택"),
      }
    );
    addText(
      connGrid,
      "prov-conn-name",
      t("setup.field.connName", "커넥터 이름"),
      "",
      {
        required: true,
        placeholder: "github-my-app",
        supportingText: t("setup.hint.connName", "커넥터 고유 식별 이름"),
      }
    );
    const connRepoField = addText(
      connGrid,
      "prov-conn-repo",
      t("setup.field.connRepo", "대상 저장소 (owner/repo)"),
      "",
      {
        required: true,
        placeholder: "sayaya1090/nerv",
        supportingText: t("setup.hint.connRepo", "owner/repo 형식"),
      }
    );
    const connAuthField = addText(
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
    connProviderField.addEventListener("change", () => {
      const prov = String(connProviderField.value || "github").trim().toLowerCase();
      if (prov === "gitlab") {
        connRepoField.setAttribute("label", t("setup.field.connRepoGitlab", "GitLab 프로젝트 (group/project)") + " *");
        connRepoField.setAttribute("placeholder", "my-org/my-project");
        if (!connAuthField.value || connAuthField.value === "GITHUB_TOKEN") connAuthField.value = "GITLAB_TOKEN";
      } else {
        connRepoField.setAttribute("label", t("setup.field.connRepo", "GitHub 저장소 (owner/repo)") + " *");
        connRepoField.setAttribute("placeholder", "sayaya1090/nerv");
        if (!connAuthField.value || connAuthField.value === "GITLAB_TOKEN") connAuthField.value = "GITHUB_TOKEN";
      }
    });

    // --- Fork Step: endpoint (initial only, node-wide) ---
    if (isInitial && stepById.endpoint) {
      const epContent = makeStepCard(stepById.endpoint, stepIndexOf("endpoint"));
      const epGrid = document.createElement("div");
      epGrid.className = "form-grid";
      epContent.append(epGrid);
      addText(
        epGrid,
        "prov-ep-name",
        t("setup.field.epName", "모델 엔드포인트 이름"),
        "",
        {
          required: true,
          placeholder: "corp-llm",
          supportingText: t("setup.hint.epName", "컴패니언에서 참조할 엔드포인트 별칭"),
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
    }

    // --- Fork Step: vault (initial only, node-wide) ---
    if (isInitial && stepById.vault) {
      const vaultContent = makeStepCard(stepById.vault, stepIndexOf("vault"));
      const vaultGrid = document.createElement("div");
      vaultGrid.className = "form-grid";
      vaultContent.append(vaultGrid);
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
    }

    // --- Fork Step: stages ---
    const stageContent = makeStepCard(stepById.stages, stepIndexOf("stages"));
    const stageGrid = document.createElement("div");
    stageGrid.className = "form-grid";
    stageContent.append(stageGrid);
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

    // --- Join Step: review (Auto Dry-Run Banner + Inline Verification Badges) ---
    const reviewContent = makeStepCard(stepById.review, stepIndexOf("review"));
    reviewContent.className = "provision-review-pane";

    const verifyBanner = document.createElement("div");
    verifyBanner.id = "provision-verify-banner";
    verifyBanner.className = "provision-verify-banner is-running";
    const verifyIcon = document.createElement("span");
    verifyIcon.className = "provision-verify-icon";
    verifyIcon.setAttribute("aria-hidden", "true");
    verifyIcon.textContent = "⟳";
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

    const reviewSummary = document.createElement("div");
    reviewSummary.id = "provision-review-summary";
    reviewSummary.className = "provision-review-summary";
    const checksBox = document.createElement("div");
    checksBox.id = "provision-checks";
    checksBox.className = "provision-checks";
    const statusMsg = document.createElement("p");
    statusMsg.id = "provision-status";
    statusMsg.className = "panel-sub";
    reviewContent.append(verifyBanner, reviewSummary, checksBox, statusMsg);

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
      const mod = PROVISION_FORK_MODULES.find(m => m.id === cur.id);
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
      syncWizardView("drop");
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

    const setVerifyBannerState = (state, detailText = "") => {
      reviewVerifyState = state;
      verifyBanner.className = `provision-verify-banner is-${state}`;
      if (state === "running") {
        verifyIcon.textContent = "⟳";
        verifyTitle.textContent = t("setup.review.verify.runningTitle", "구성 사전 검증 중…");
        verifyDesc.textContent = t("setup.review.verify.runningDesc", "경로, 커넥터, 컴패니언 유효성을 자동으로 확인하고 있습니다.");
        dryBtn.disabled = true;
        applyBtn.disabled = true;
      } else if (state === "ok") {
        verifyIcon.textContent = "✓";
        verifyTitle.textContent = t("setup.review.verify.okTitle", "사전 검증 통과");
        verifyDesc.textContent = detailText || t("setup.review.verify.okDesc", "모든 경로·커넥터·컴패니언 정합성이 확인되었습니다. 바로 적용할 수 있습니다.");
        dryBtn.disabled = false;
        applyBtn.disabled = false;
      } else if (state === "missing") {
        verifyIcon.textContent = "!";
        verifyTitle.textContent = t("setup.review.verify.missingTitle", "필수 항목을 먼저 입력해 주세요");
        verifyDesc.textContent = detailText || t("setup.review.verify.missingDesc", "아래 빨간색으로 표시된 항목의 '수정' 버튼을 눌러 필수 값을 채운 뒤 다시 검증하세요.");
        dryBtn.disabled = false;
        applyBtn.disabled = true;
      } else {
        verifyIcon.textContent = "✕";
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
            delegate: s.delegate || selectedHarness || "codex",
            repo_id: s.repo_id || firstRepoId,
            ...(epName && epUrl ? {endpoint_profile: epName} : {}),
            allowed_namespaces: ["services/**"],
            responsibility: s.responsibility,
            instructions: s.instructions,
          }))
        : [];
      const stgStaging = (!isJoinMode && toggles.enableStages) ? String(fields["prov-stage-staging"]?.value || "").trim() : "";
      const stgProd = (!isJoinMode && toggles.enableStages) ? String(fields["prov-stage-prod"]?.value || "").trim() : "";

      return {
        dry_run: Boolean(dryRun),
        deployment_tier: isInitial ? (String(fields["prov-tier"]?.value || "").trim() || "hybrid-zones") : "",
        provisioning_harness: String(fields["prov-bootstrap-harness"]?.value || selectedHarness || "").trim(),
        provisioning_model: String(selectedModel || "").trim(),
        admin_username: (isInitial && toggles.enableAdmin) ? String(fields["prov-admin-user"]?.value || "").trim() : "",
        admin_password: (isInitial && toggles.enableAdmin) ? String(fields["prov-admin-pass"]?.value || "") : "",
        ...(isJoinMode ? {
          join_peer: {
            invite_key: joinInvite,
            url: joinUrl,
            node_id: parsedJoinNodeId,
            cert_sha256: parsedJoinCert,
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
        integrations: connName && connRepo ? [{
          name: connName,
          provider: connProvider,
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
        seats,
        stages: [
          ...(stgStaging ? [{
            project_id: stgStaging,
            name: stgStaging,
            target_repo_id: firstRepoId,
            default_branch: "main",
            default_environment: "staging",
            ci_connector: connName,
          }] : []),
          ...(stgProd ? [{
            project_id: stgProd,
            name: stgProd,
            target_repo_id: firstRepoId,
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
      const isJoinMode = wizard.startMode === "join_cluster";
      const rows = [
        ...(isInitial ? [{
          stepId: "agent",
          label: t("setup.wizard.step.agent", "프로비저닝 에이전트"),
          value: String(fields["prov-bootstrap-harness"]?.value || selectedHarness || "").trim() || t("setup.wizard.missingRequired", "필수 입력 필요"),
          missing: !String(fields["prov-bootstrap-harness"]?.value || selectedHarness || "").trim(),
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
      const modValueOf = (id) => {
        if (id === "repo") {
          if (!plan.repos.length) return t("setup.wizard.missingRequired", "필수 입력 필요");
          return plan.repos.map(r => `${r.id} (${r.path})`).join(", ");
        }
        if (id === "connector") return plan.integrations[0] ? `${plan.integrations[0].name} [${plan.integrations[0].provider}] (${plan.integrations[0].repo})` : t("setup.wizard.missingRequired", "필수 입력 필요");
        if (id === "endpoint") return plan.endpoints[0] ? `${plan.endpoints[0].name} (${plan.endpoints[0].base_url})` : t("setup.wizard.missingRequired", "필수 입력 필요");
        if (id === "vault") return plan.vaults[0] ? `${plan.vaults[0].name} (${plan.vaults[0].path})` : t("setup.wizard.missingRequired", "필수 입력 필요");
        if (id === "seats") {
          if (!plan.seats.length) return t("setup.wizard.missingRequired", "필수 입력 필요");
          return plan.seats.map(s => `${s.seat_id} (${s.delegate})`).join(", ");
        }
        if (id === "stages") return plan.stages.length > 0 ? plan.stages.map(s => s.project_id).join(" → ") : t("setup.wizard.missingRequired", "필수 입력 필요");
        return "";
      };
      const modMissingOf = (id) => {
        if (id === "repo") return !plan.repos.length;
        if (id === "connector") return !plan.integrations[0];
        if (id === "endpoint") return !plan.endpoints[0];
        if (id === "vault") return !plan.vaults[0];
        if (id === "seats") return !plan.seats.length;
        if (id === "stages") return plan.stages.length === 0;
        return false;
      };

      const visibleMods = isJoinMode
        ? getForkModulesForMode(wizard.mode).filter(m => m.id === "repo" || m.id === "seats")
        : getForkModulesForMode(wizard.mode);
      for (const mod of visibleMods) {
        const isSel = Boolean(toggles[mod.toggleKey]);
        rows.push({
          stepId: mod.id,
          moduleId: mod.id,
          label: t(`setup.wizard.step.${mod.id}`, mod.id),
          value: isSel ? modValueOf(mod.id) : notIncludedText,
          missing: isSel && modMissingOf(mod.id),
          selected: isSel,
        });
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
          if (r.missing) {
            checkBadge.className = "provision-review-check is-fail";
            checkBadge.textContent = `✕ ${t("setup.wizard.missingRequired", "필수 입력 필요")}`;
          } else if (reviewVerifyState === "running") {
            checkBadge.className = "provision-review-check is-pending";
            checkBadge.textContent = `⟳ ${t("setup.review.verify.badgePending", "확인 중")}`;
          } else if (checkInfo && !checkInfo.ok) {
            checkBadge.className = "provision-review-check is-fail";
            checkBadge.textContent = `✕ ${checkInfo.fails[0] || t("setup.review.verify.badgeFail", "오류")}`;
          } else if (reviewVerifyState === "ok" || (checkInfo && checkInfo.ok)) {
            checkBadge.className = "provision-review-check is-ok";
            checkBadge.textContent = `✓ ${t("setup.review.verify.badgeOk", "확인됨")}`;
          }
          if (checkBadge.textContent) info.append(checkBadge);
        }

        const actBtn = document.createElement("button");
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
      const newlyAddedId = lastForkToggledId;
      lastForkToggledId = "";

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

    const runAutoReviewDryRun = async () => {
      const seq = ++reviewDryRunSeq;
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
      await submitPlan(true, seq);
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

      for (const mod of PROVISION_FORK_MODULES) {
        const ctrl = moduleCardControls[mod.id];
        if (ctrl?.card) {
          ctrl.card.hidden = wizard.startMode === "join_cluster" && mod.id !== "repo" && mod.id !== "seats";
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
              delegate: s.delegate || selectedHarness || "codex",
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
        if (draft.stages[0]) fields["prov-stage-staging"].value = draft.stages[0].project_id || "";
        if (draft.stages[1]) fields["prov-stage-prod"].value = draft.stages[1].project_id || "";
      }
      syncProvisionWizardSteps(wizard, selectedModulesFromToggles(toggles));
      syncWizardView();
    };

    // Bridge for nerv_ui_guide(type: "fill") so agent-driven fills automatically include fork modules and switch steps.
    window.__nervProvisionBridge = {
      prepareForSelector: (selector) => {
        const info = resolveProvisionModuleForSelector(selector);
        if (!info.stepId) return;
        if (info.moduleId && info.autoEnable) {
          const mod = getForkModulesForMode(wizard.mode).find(m => m.id === info.moduleId);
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
        syncProvisionWizardSteps(wizard, selectedModulesFromToggles(toggles));
        syncWizardView();
      },
    };

    const renderChecks = (checks) => {
      checksBox.replaceChildren();
      (checks || []).forEach((ch, idx) => {
        const row = document.createElement("div");
        row.className = `provision-check-row is-staggered ${ch.ok ? "is-ok" : "is-fail"}`;
        row.style.animationDelay = `${Math.min(idx, 12) * 40}ms`;
        row.textContent = `${ch.ok ? "✓" : "✕"} ${ch.id}: ${ch.detail || ""}`;
        checksBox.append(row);
      });
    };

    const submitPlan = async (dryRun, seq = reviewDryRunSeq) => {
      statusMsg.textContent = "";
      try {
        const endpoint = isInitial ? "/api/setup/apply" : "/api/workspaces/provision";
        const res = await setupFetch(endpoint, {
          method: "POST",
          headers: {"Content-Type": "application/json"},
          body: JSON.stringify(collectPlan(dryRun)),
        });
        if (dryRun && seq !== reviewDryRunSeq) return;
        renderChecks(res.checks || []);
        if (dryRun) {
          lastReviewCheckMap = mapChecksToSteps(res.checks || []);
          setVerifyBannerState(res.valid ? "ok" : "fail");
          renderReviewSummary();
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
        if (dryRun) {
          if (seq !== reviewDryRunSeq) return;
          setVerifyBannerState("fail", err?.message || String(err));
          renderReviewSummary();
        } else {
          statusMsg.textContent = err?.message || String(err);
        }
      }
    };

    dryBtn.onclick = () => runAutoReviewDryRun();
    applyBtn.onclick = () => submitPlan(false);

    const loadDiscovery = async () => {
      try {
        const disc = await setupFetch("/api/setup/discover");
        discoveredHarnesses = Array.isArray(disc?.harnesses) ? disc.harnesses : [];
        const savedHarness = String(disc?.provisioning_agent?.provisioning_harness || "").trim();
        selectedModel = String(disc?.provisioning_agent?.provisioning_model || "").trim();
        selectedHarness = savedHarness || disc.recommended_harness || "";
        syncAllHarnessSelects();
        if (selectedHarness && fields["prov-bootstrap-harness"]) {
          fields["prov-bootstrap-harness"].value = selectedHarness;
        }
        if (selectedHarness && seatEntries[0]?.delegateField) {
          seatEntries[0].delegateField.value = selectedHarness;
        }
        if (!isInitial && selectedHarness) {
          const existingSeats = Array.isArray(disc?.existing_seats) ? disc.existing_seats : [];
          if (savedHarness || existingSeats.length === 0) {
            activateSetupDockBridge("workspace");
          }
        }
        if (harnessBadges) {
          harnessBadges.replaceChildren();
          for (const h of discoveredHarnesses) {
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
              if (seatEntries[0]?.delegateField) seatEntries[0].delegateField.value = h.name;
            };
            harnessBadges.append(badge);
          }
        }
      } catch { /* ignore discovery error on unauthenticated state */ }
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
        path: "/companions",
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
