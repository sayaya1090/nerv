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

  // ============================================================================
  // CASE-NERV-1205: Shared Companion Display Order Store (API v1 + legacy opt-in import)
  // ============================================================================
  const COMPANION_ORDER_LEGACY_PREFIX = "nerv.companion_order.";
  const COMPANION_ORDER_BROWSER_PREFIX = "nerv.companion_order.browser_only.";

  function companionOrderScopeKey(z, ws) {
    const zz = String(z || "").trim() || "default";
    const ww = String(ws || "").trim();
    return zz + "." + (ww || "__node__");
  }

  function companionOrderLegacyKey(z, ws) {
    const zz = String(z || "").trim() || "default";
    const ww = String(ws || "").trim() || "default";
    return COMPANION_ORDER_LEGACY_PREFIX + zz + "." + ww;
  }

  function companionOrderApiPath(z, ws) {
    const zz = String(z || "").trim() || "secure";
    const ww = String(ws || "").trim();
    const q = new URLSearchParams();
    q.set("zone", zz);
    if (ww) q.set("workspace_id", ww);
    return "/api/me/companion-order?" + q.toString();
  }

  function normalizeSeatIdList(list) {
    const out = [];
    const seen = new Set();
    if (!Array.isArray(list)) return out;
    for (const item of list) {
      if (typeof item !== "string") continue;
      const s = item.trim();
      if (s && !seen.has(s)) {
        seen.add(s);
        out.push(s);
      }
    }
    return out;
  }

  function sortSeatIdsByOrder(seatIds, customOrder) {
    const ids = normalizeSeatIdList(seatIds);
    const rank = new Map();
    if (Array.isArray(customOrder)) {
      for (let i = 0; i < customOrder.length; i++) {
        const sid = String(customOrder[i] || "").trim();
        if (sid && !rank.has(sid)) rank.set(sid, i);
      }
    }
    return ids.sort((a, b) => {
      const ra = rank.has(a) ? rank.get(a) : Number.MAX_SAFE_INTEGER;
      const rb = rank.has(b) ? rank.get(b) : Number.MAX_SAFE_INTEGER;
      if (ra !== rb) return ra - rb;
      return a < b ? -1 : (a > b ? 1 : 0);
    });
  }

  function computeReorderedSeatIds(fullOrder, allKnownIds, visibleIds, movedId, targetIdOrDelta) {
    const known = normalizeSeatIdList(allKnownIds);
    const vis = normalizeSeatIdList(visibleIds && visibleIds.length ? visibleIds : known);
    const merged = sortSeatIdsByOrder(known, fullOrder);
    const moved = String(movedId || "").trim();
    if (!moved || !merged.includes(moved)) return merged;

    if (typeof targetIdOrDelta === "number" && Number.isFinite(targetIdOrDelta)) {
      const visIdx = vis.indexOf(moved);
      const swapIdx = visIdx + targetIdOrDelta;
      if (visIdx < 0 || swapIdx < 0 || swapIdx >= vis.length) return merged;
      const peerId = vis[swapIdx];
      const posA = merged.indexOf(moved);
      const posB = merged.indexOf(peerId);
      if (posA < 0 || posB < 0 || posA === posB) return merged;
      const next = merged.slice();
      next[posA] = peerId;
      next[posB] = moved;
      return next;
    }

    const target = String(targetIdOrDelta || "").trim();
    if (!target || target === moved || !merged.includes(target)) return merged;
    const fromIdx = merged.indexOf(moved);
    const toIdx = merged.indexOf(target);
    if (fromIdx < 0 || toIdx < 0 || fromIdx === toIdx) return merged;
    const next = merged.slice();
    next.splice(fromIdx, 1);
    next.splice(toIdx, 0, moved);
    return next;
  }

  const CompanionOrderStore = (() => {
    const scopes = new Map();
    const listeners = new Set();
    let sessionEpoch = 0;

    function readStorageList(key) {
      try {
        if (typeof localStorage === "undefined") return [];
        const raw = localStorage.getItem(key);
        if (!raw || !raw.trim()) return [];
        return normalizeSeatIdList(JSON.parse(raw));
      } catch (_) {
        return [];
      }
    }

    function writeStorageList(key, ids) {
      try {
        if (typeof localStorage === "undefined") return;
        localStorage.setItem(key, JSON.stringify(normalizeSeatIdList(ids)));
      } catch (_) { /* ignore storage errors */ }
    }

    function removeStorageKey(key) {
      try {
        if (typeof localStorage === "undefined") return;
        localStorage.removeItem(key);
      } catch (_) { /* ignore storage errors */ }
    }

    function getScope(z, ws) {
      const key = companionOrderScopeKey(z, ws);
      let st = scopes.get(key);
      if (!st) {
        st = {
          key,
          zone: String(z || "").trim() || "secure",
          workspaceId: String(ws || "").trim(),
          seat_ids: [],
          revision: "",
          initialized: false,
          mode: "idle", // idle | loading | synced | browser_only | conflict | error
          errorMessage: "",
          legacyDismissed: false,
          loaded: false,
          inFlight: false,
          reqSeq: 0,
        };
        scopes.set(key, st);
      }
      return st;
    }

    function notify(st) {
      for (const fn of Array.from(listeners)) {
        try { fn(st); } catch (_) { /* ignore listener errors */ }
      }
    }

    async function apiCall(method, path, bodyObj) {
      const headers = {};
      if (typeof token !== "undefined" && token) {
        headers["Authorization"] = "Bearer " + token;
      }
      if (bodyObj !== undefined) {
        headers["Content-Type"] = "application/json";
      }
      const url = typeof buildAppURL === "function" ? buildAppURL(path) : path;
      const resp = await fetch(url, {
        method,
        headers,
        body: bodyObj !== undefined ? JSON.stringify(bodyObj) : undefined,
      });
      let data = null;
      try { data = await resp.json(); } catch (_) { data = null; }
      return { status: resp.status, ok: resp.ok, data };
    }

    function getLegacyCandidate(z, ws, knownSeatIds) {
      const st = getScope(z, ws);
      if (!st.loaded || st.mode === "browser_only" || st.initialized || st.seat_ids.length > 0 || st.legacyDismissed) {
        return [];
      }
      const legacy = readStorageList(companionOrderLegacyKey(st.zone, st.workspaceId));
      if (!legacy.length) return [];
      if (Array.isArray(knownSeatIds) && knownSeatIds.length > 0) {
        const validSet = new Set(normalizeSeatIdList(knownSeatIds));
        return legacy.filter(id => validSet.has(id));
      }
      return legacy;
    }

    async function load(z, ws, opts = {}) {
      const st = getScope(z, ws);
      if (st.loaded && !opts.force) return st;
      const myEpoch = sessionEpoch;
      const mySeq = ++st.reqSeq;
      st.inFlight = true;
      if (!opts.keepConflictNotice && st.mode !== "browser_only") {
        st.mode = "loading";
        st.errorMessage = "";
      }
      try {
        const res = await apiCall("GET", companionOrderApiPath(st.zone, st.workspaceId));
        if (myEpoch !== sessionEpoch || mySeq !== st.reqSeq) return st;
        st.inFlight = false;
        if (res.ok && res.data && typeof res.data === "object") {
          st.seat_ids = normalizeSeatIdList(res.data.seat_ids);
          st.revision = String(res.data.revision || "");
          st.initialized = Boolean(res.data.initialized);
          st.loaded = true;
          if (!opts.keepConflictNotice) {
            st.mode = "synced";
            st.errorMessage = "";
          }
          notify(st);
          return st;
        }
        if (res.status === 403 && res.data && res.data.code === "personal_scope_unavailable") {
          st.mode = "browser_only";
          st.loaded = true;
          st.initialized = true;
          st.errorMessage = "";
          const browserIds = readStorageList(COMPANION_ORDER_BROWSER_PREFIX + st.key);
          st.seat_ids = browserIds.length ? browserIds : readStorageList(companionOrderLegacyKey(st.zone, st.workspaceId));
          notify(st);
          return st;
        }
        st.mode = "error";
        st.errorMessage = String((res.data && res.data.error) || ("HTTP " + res.status));
        notify(st);
        return st;
      } catch (err) {
        if (myEpoch !== sessionEpoch || mySeq !== st.reqSeq) return st;
        st.inFlight = false;
        st.mode = "error";
        st.errorMessage = String(err?.message || err || "network error");
        notify(st);
        return st;
      }
    }

    async function save(z, ws, nextSeatIds, knownSeatIds) {
      const st = getScope(z, ws);
      let clean = normalizeSeatIdList(nextSeatIds);
      if (Array.isArray(knownSeatIds) && knownSeatIds.length > 0) {
        const allowed = new Set(normalizeSeatIdList(knownSeatIds));
        clean = clean.filter(id => allowed.has(id));
      }
      if (st.mode === "browser_only") {
        st.seat_ids = clean;
        st.initialized = true;
        st.errorMessage = "";
        writeStorageList(COMPANION_ORDER_BROWSER_PREFIX + st.key, clean);
        notify(st);
        return { ok: true, mode: "browser_only", seat_ids: clean };
      }
      const myEpoch = sessionEpoch;
      const mySeq = ++st.reqSeq;
      st.inFlight = true;
      try {
        const res = await apiCall("PUT", companionOrderApiPath(st.zone, st.workspaceId), {
          seat_ids: clean,
          revision: st.revision || "",
        });
        if (myEpoch !== sessionEpoch || mySeq !== st.reqSeq) return { ok: false, stale: true };
        st.inFlight = false;
        if (res.ok && res.data && typeof res.data === "object") {
          st.seat_ids = normalizeSeatIdList(res.data.seat_ids);
          st.revision = String(res.data.revision || "");
          st.initialized = res.data.initialized !== false;
          st.loaded = true;
          st.mode = "synced";
          st.errorMessage = "";
          notify(st);
          return { ok: true, mode: "synced", seat_ids: st.seat_ids, revision: st.revision };
        }
        if (res.status === 409) {
          st.mode = "conflict";
          st.errorMessage = String((res.data && res.data.error) || "conflict");
          notify(st);
          await load(st.zone, st.workspaceId, { force: true, keepConflictNotice: true });
          return { ok: false, conflict: true, error: st.errorMessage };
        }
        if (res.status === 403 && res.data && res.data.code === "personal_scope_unavailable") {
          st.mode = "browser_only";
          st.seat_ids = clean;
          st.initialized = true;
          st.loaded = true;
          st.errorMessage = "";
          writeStorageList(COMPANION_ORDER_BROWSER_PREFIX + st.key, clean);
          notify(st);
          return { ok: true, mode: "browser_only", seat_ids: clean };
        }
        st.mode = "error";
        st.errorMessage = String((res.data && res.data.error) || ("HTTP " + res.status));
        notify(st);
        return { ok: false, error: st.errorMessage };
      } catch (err) {
        if (myEpoch !== sessionEpoch || mySeq !== st.reqSeq) return { ok: false, stale: true };
        st.inFlight = false;
        st.mode = "error";
        st.errorMessage = String(err?.message || err || "network error");
        notify(st);
        return { ok: false, error: st.errorMessage };
      }
    }

    async function reset(z, ws) {
      return save(z, ws, [], null);
    }

    async function importLegacy(z, ws, knownSeatIds) {
      const st = getScope(z, ws);
      const ids = getLegacyCandidate(st.zone, st.workspaceId, knownSeatIds);
      if (!ids.length) {
        st.legacyDismissed = true;
        notify(st);
        return { ok: false, empty: true };
      }
      const res = await save(st.zone, st.workspaceId, ids, knownSeatIds);
      if (res && res.ok) {
        removeStorageKey(companionOrderLegacyKey(st.zone, st.workspaceId));
      }
      return res;
    }

    function dismissLegacy(z, ws) {
      const st = getScope(z, ws);
      st.legacyDismissed = true;
      notify(st);
    }

    function snapshot(z, ws, knownSeatIds) {
      const st = getScope(z, ws);
      const legacyIds = getLegacyCandidate(st.zone, st.workspaceId, knownSeatIds);
      return {
        zone: st.zone,
        workspace_id: st.workspaceId,
        seat_ids: st.seat_ids.slice(),
        revision: st.revision,
        initialized: st.initialized,
        mode: st.mode,
        error: st.errorMessage,
        loaded: st.loaded,
        has_legacy: legacyIds.length > 0,
        legacy_ids: legacyIds,
      };
    }

    function sortItems(z, ws, items, idGetter) {
      const st = getScope(z, ws);
      const rank = new Map();
      for (let i = 0; i < st.seat_ids.length; i++) {
        const sid = st.seat_ids[i];
        if (sid && !rank.has(sid)) rank.set(sid, i);
      }
      return [...(items || [])].sort((a, b) => {
        const sa = String(idGetter(a) || "");
        const sb = String(idGetter(b) || "");
        const ra = rank.has(sa) ? rank.get(sa) : Number.MAX_SAFE_INTEGER;
        const rb = rank.has(sb) ? rank.get(sb) : Number.MAX_SAFE_INTEGER;
        if (ra !== rb) return ra - rb;
        return sa < sb ? -1 : (sa > sb ? 1 : 0);
      });
    }

    function subscribe(fn) {
      if (typeof fn !== "function") return () => {};
      listeners.add(fn);
      return () => { listeners.delete(fn); };
    }

    function resetAll() {
      sessionEpoch++;
      scopes.clear();
      notify(null);
    }

    return Object.freeze({
      getScope,
      load,
      save,
      reset,
      importLegacy,
      dismissLegacy,
      snapshot,
      sortItems,
      sortIds: (z, ws, ids) => sortSeatIdsByOrder(ids, getScope(z, ws).seat_ids),
      reorderIds: (z, ws, allKnown, visible, movedId, targetOrDelta) =>
        computeReorderedSeatIds(getScope(z, ws).seat_ids, allKnown, visible, movedId, targetOrDelta),
      subscribe,
      resetAll,
    });
  })();

  if (typeof window !== "undefined") {
    window.__nervCompanionOrder = CompanionOrderStore;
  }

  const ShellStores = Object.freeze({
    nav: NavStore,
    dock: DockStore,
    drawer: DrawerStore,
    workspace: WorkspaceStore,
    companionOrder: CompanionOrderStore,
  });
