  // ============================================================================
  // CASE-NERV-823: Explicit Domain State Stores (NavStore, DockStore, DrawerStore, WorkspaceStore)
  // Consolidates shared mutable shell-ui state behind explicit ownership & mutation APIs.
  // ============================================================================
  const WorkspaceStore = (() => {
    const state = {
      workspaceID: "",
      workspaceRole: "",
      activeWorkspaceName: "",
      nodeAdmin: false,
      zone: "",
      manager: false,
      canOperate: false,
      canSwitchZone: false,
      onboardingStatus: null,
    };
    return Object.freeze({
      get: () => state,
      setWorkspace(id, role, name, isNodeAdmin) {
        state.workspaceID = String(id || "");
        state.workspaceRole = String(role || "");
        state.activeWorkspaceName = String(name || "");
        if (typeof isNodeAdmin === "boolean") state.nodeAdmin = isNodeAdmin;
      },
      setZone(nextZone) {
        state.zone = String(nextZone || "");
      },
      setCapabilities({ manager: m, canOperate: op, canSwitchZone: sw, onboardingStatus: ob } = {}) {
        if (typeof m === "boolean") state.manager = m;
        if (typeof op === "boolean") state.canOperate = op;
        if (typeof sw === "boolean") state.canSwitchZone = sw;
        if (ob !== undefined) state.onboardingStatus = ob;
      },
      snapshot: () => Object.freeze({ ...state }),
      reset() {
        state.workspaceID = "";
        state.workspaceRole = "";
        state.activeWorkspaceName = "";
        state.nodeAdmin = false;
        state.zone = "";
        state.manager = false;
        state.canOperate = false;
        state.canSwitchZone = false;
        state.onboardingStatus = null;
      },
    });
  })();

  const NavStore = (() => {
    const state = {
      menus: [],
      lastMenuId: "",
      lastMenuIdx: -1,
      lastDetail: "",
      lastMainPath: "",
      navInFlight: false,
      epoch: 0,
      page: 0,
    };
    return Object.freeze({
      get: () => state,
      setMenus(nextMenus) {
        state.menus = Array.isArray(nextMenus) ? nextMenus : [];
      },
      setRoute({ menuId, menuIdx, detail, mainPath } = {}) {
        if (menuId !== undefined) state.lastMenuId = String(menuId || "");
        if (typeof menuIdx === "number") state.lastMenuIdx = menuIdx;
        if (detail !== undefined) state.lastDetail = String(detail || "");
        if (mainPath !== undefined) state.lastMainPath = String(mainPath || "");
      },
      setInFlight(v) {
        state.navInFlight = Boolean(v);
      },
      setEpoch(v) {
        state.epoch = Number(v) || 0;
      },
      setPage(v) {
        state.page = Number(v) || 0;
      },
      snapshot: () => Object.freeze({ ...state, menus: state.menus.slice() }),
      reset() {
        state.menus = [];
        state.lastMenuId = "";
        state.lastMenuIdx = -1;
        state.lastDetail = "";
        state.lastMainPath = "";
        state.navInFlight = false;
        state.epoch = 0;
        state.page = 0;
      },
    });
  })();

  const DrawerStore = (() => {
    const state = {
      inboxOpen: false,
      inboxBound: false,
      dockCollapsedByInbox: false,
      inboxDockMutation: false,
      mobileContextOpen: false,
      mobileContextBound: false,
    };
    return Object.freeze({
      get: () => state,
      isInboxOpen: () => state.inboxOpen,
      setInboxOpen(v) {
        state.inboxOpen = Boolean(v);
      },
      isInboxBound: () => state.inboxBound,
      setInboxBound(v) {
        state.inboxBound = Boolean(v);
      },
      isDockCollapsedByInbox: () => state.dockCollapsedByInbox,
      setDockCollapsedByInbox(v) {
        state.dockCollapsedByInbox = Boolean(v);
      },
      isInboxDockMutation: () => state.inboxDockMutation,
      setInboxDockMutation(v) {
        state.inboxDockMutation = Boolean(v);
      },
      isMobileContextOpen: () => state.mobileContextOpen,
      setMobileContextOpen(v) {
        state.mobileContextOpen = Boolean(v);
      },
      isMobileContextBound: () => state.mobileContextBound,
      setMobileContextBound(v) {
        state.mobileContextBound = Boolean(v);
      },
      snapshot: () => Object.freeze({ ...state }),
      reset() {
        state.inboxOpen = false;
        state.inboxBound = false;
        state.dockCollapsedByInbox = false;
        state.inboxDockMutation = false;
        state.mobileContextOpen = false;
        state.mobileContextBound = false;
      },
    });
  })();

  const DockStore = (() => {
    const state = {
      open: false,
      seatId: "",
      destination: null,
      privateSession: "",
      privateSelected: false,
    };
    return Object.freeze({
      get: () => state,
      isOpen: () => state.open,
      setOpen(v) {
        state.open = Boolean(v);
      },
      setSeat(seatId) {
        state.seatId = String(seatId || "");
      },
      setDestination(dest) {
        state.destination = dest == null ? null : String(dest);
      },
      setPrivateSession(sess, selected) {
        if (sess !== undefined) state.privateSession = String(sess || "");
        if (typeof selected === "boolean") state.privateSelected = selected;
      },
      snapshot: () => Object.freeze({ ...state }),
      reset() {
        state.open = false;
        state.seatId = "";
        state.destination = null;
        state.privateSession = "";
        state.privateSelected = false;
      },
    });
  })();

  const ShellStores = Object.freeze({
    nav: NavStore,
    dock: DockStore,
    drawer: DrawerStore,
    workspace: WorkspaceStore,
  });
