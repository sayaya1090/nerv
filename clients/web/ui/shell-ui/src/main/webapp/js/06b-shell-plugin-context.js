  // ============================================================================
  // CASE-NERV-1276: Core Shell Plugin Host Context (Explicit Port Injection)
  // Domain feature plugins (inbox, releases, companions/seats, work/cases) receive
  // this scoped context instead of coupling directly to core shell global state.
  // ============================================================================
  function createShellPluginContext(pluginId) {
    const id = String(pluginId || "").trim();
    return Object.freeze({
      pluginId: id,
      registry: typeof NervExtensionRegistry !== "undefined" ? NervExtensionRegistry : null,
      api: Object.freeze({
        request: (url, opts) => request(url, opts),
        postManagerAction: (path, body, opts) => typeof postManagerAction === "function" ? postManagerAction(path, body, opts) : Promise.resolve(),
        fail: err => typeof fail === "function" ? fail(err) : undefined
      }),
      nav: Object.freeze({
        go: (path, opts) => go(path, opts),
        syncURL: (path, replace) => syncURL(path, replace),
        appPath: () => appPath(),
        buildAppURL: (path, ws) => buildAppURL(path, ws),
        menuPath: () => menuPath(),
        detailOf: (menuId, p) => detailOf(menuId, p)
      }),
      state: Object.freeze({
        getZone: () => zone,
        getWorkspaceId: () => workspaceID,
        getWorkspaceRole: () => workspaceRole,
        getLang: () => lang,
        getEpoch: () => epoch,
        isManager: () => manager,
        canOperate: () => canOperate,
        getMenus: () => (typeof NervExtensionRegistry !== "undefined" ? NervExtensionRegistry.resolveMenus(menus) : menus),
        getRawMenus: () => menus,
        getMountedOutput: () => mountedOutput,
        setMountedOutput: v => { mountedOutput = v; },
        getMountedReleases: () => mountedReleases,
        setMountedReleases: v => { mountedReleases = v; },
        getPanelsSize: () => panels.size,
        setLastBody: v => { lastBody = v; },
        getDockCaseBindings: () => (typeof dockCaseBindings !== "undefined" ? dockCaseBindings : null),
        setDockCaseBindings: v => { if (typeof dockCaseBindings !== "undefined") dockCaseBindings = v; },
        getDockSeatId: () => (typeof dockSeatId !== "undefined" ? dockSeatId : ""),
        getDockSeats: () => (typeof dockSeats !== "undefined" ? dockSeats : []),
        syncDockDestination: () => { if (typeof syncDockDestination === "function") syncDockDestination(); },
        clearPendingAsyncCases: () => { if (typeof pendingAsyncCases !== "undefined" && pendingAsyncCases?.clear) pendingAsyncCases.clear(); }
      }),
      ui: Object.freeze({
        $: elId => $(elId),
        t: (key, fallback, params) => t(key, fallback, params),
        showToast: (msg, opts) => showToast(msg, opts),
        showNotice: msg => showNotice(msg),
        openConfirm: (...args) => openConfirm(...args),
        closeConfirm: () => closeConfirm(),
        drawSnapshot: (draw, source, detail, preserveEdit) => drawSnapshot(draw, source, detail, preserveEdit),
        registerCleanup: fn => { if (typeof registerPageCleanup === "function") registerPageCleanup(fn); }
      }),
      stores: Object.freeze({
        workspace: typeof WorkspaceStore !== "undefined" ? WorkspaceStore : null,
        nav: typeof NavStore !== "undefined" ? NavStore : null,
        drawer: typeof DrawerStore !== "undefined" ? DrawerStore : null,
        inbox$: () => (typeof inboxState$ !== "undefined" ? inboxState$ : null)
      })
    });
  }
  if (typeof window !== "undefined") {
    window.NervShellContext = Object.freeze({ create: createShellPluginContext });
  }
