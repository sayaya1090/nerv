  const inboxState$ = rx ? new rx.BehaviorSubject(null) : null;
  const INBOX_DRAWER_FOCUSABLE_SELECTOR = [
    "a[href]",
    "button:not([disabled])",
    "input:not([disabled]):not([type='hidden'])",
    "select:not([disabled])",
    "textarea:not([disabled])",
    "md-text-button:not([disabled])",
    "md-outlined-button:not([disabled])",
    "md-filled-button:not([disabled])",
    "md-filled-tonal-button:not([disabled])",
    "md-icon-button:not([disabled])",
    "md-checkbox:not([disabled])",
    "md-outlined-select:not([disabled])",
    "md-outlined-text-field:not([disabled])",
    "[tabindex]:not([tabindex='-1'])"
  ].join(", ");

  function isInboxDrawerModalMode() {
    if (typeof window === "undefined") return false;
    const vw = Number(window.innerWidth || 0);
    return vw > 0
      ? vw <= 720
      : Boolean(window.matchMedia && window.matchMedia("(max-width: 720px)").matches);
  }

  function getInboxDrawerFocusables(drawer) {
    if (!drawer || typeof drawer.querySelectorAll !== "function") return [];
    return Array.from(drawer.querySelectorAll(INBOX_DRAWER_FOCUSABLE_SELECTOR)).filter(el => {
      if (!el || el.hidden || el.disabled || el.hasAttribute?.("disabled") || el.getAttribute?.("aria-hidden") === "true") return false;
      if (typeof el.closest === "function" && el.closest("[hidden]")) return false;
      if (typeof el.getClientRects === "function" && el.getClientRects().length === 0) return false;
      return true;
    });
  }

  function setInboxDrawerBackgroundInert(active) {
    const ws = $("workspace");
    const drawer = $("inbox-drawer");
    const scrim = $("inbox-drawer-scrim");
    if (!ws || !ws.children) return;
    for (const child of Array.from(ws.children)) {
      if (!child || child === drawer || child === scrim) continue;
      if (active) {
        child.inert = true;
        child.setAttribute?.("inert", "");
        child.setAttribute?.("aria-hidden", "true");
      } else {
        child.inert = false;
        child.removeAttribute?.("inert");
        child.removeAttribute?.("aria-hidden");
      }
    }
  }

  function syncInboxDrawerA11yMode() {
    const drawer = $("inbox-drawer");
    if (!drawer) return;
    const isOpen = DrawerStore.isInboxOpen();
    const isModal = isOpen && isInboxDrawerModalMode();
    if (isModal) {
      drawer.setAttribute?.("role", "dialog");
      drawer.setAttribute?.("aria-modal", "true");
      setInboxDrawerBackgroundInert(true);
    } else {
      drawer.setAttribute?.("role", "complementary");
      drawer.removeAttribute?.("aria-modal");
      setInboxDrawerBackgroundInert(false);
    }
  }

  function focusInboxDrawerEntry(drawer) {
    if (!drawer) return;
    const titleEl = $("inbox-drawer-title");
    const closeBtn = $("inbox-drawer-close");
    const target = isInboxDrawerModalMode()
      ? (closeBtn && !closeBtn.hidden ? closeBtn : titleEl)
      : (titleEl || closeBtn);
    if (target && typeof target.focus === "function") {
      try { target.focus({preventScroll: true}); } catch { target.focus(); }
    }
  }

  function handleInboxDrawerKeydown(e) {
    if (!DrawerStore.isInboxOpen()) return;
    if (e.key === "Escape") {
      e.preventDefault?.();
      closeInboxDrawer();
      return;
    }
    if (e.key !== "Tab" || !isInboxDrawerModalMode()) return;
    const drawer = $("inbox-drawer");
    if (!drawer) return;
    const focusables = getInboxDrawerFocusables(drawer);
    if (!focusables.length) {
      e.preventDefault?.();
      const titleEl = $("inbox-drawer-title");
      titleEl?.focus?.();
      return;
    }
    const first = focusables[0];
    const last = focusables[focusables.length - 1];
    const active = typeof document !== "undefined" ? document.activeElement : null;
    const inside = Boolean(active && typeof drawer.contains === "function" && drawer.contains(active));
    if (e.shiftKey) {
      if (!inside || active === first || active === $("inbox-drawer-title")) {
        e.preventDefault?.();
        last.focus?.();
      }
    } else if (!inside || active === last) {
      e.preventDefault?.();
      first.focus?.();
    }
  }

  function navigateInboxFullFromDrawer() {
    closeInboxDrawer({skipFocusRestore: true});
    const navResult = typeof go === "function" ? go("/inbox") : null;
    const focusHeading = () => {
      const heading = $("heading");
      if (heading && typeof heading.focus === "function") {
        try { heading.focus({preventScroll: true}); } catch { heading.focus(); }
      }
    };
    if (navResult && typeof navResult.then === "function") {
      navResult.then(() => {
        if (typeof requestAnimationFrame === "function") requestAnimationFrame(focusHeading);
        else focusHeading();
      }, focusHeading);
    } else if (typeof requestAnimationFrame === "function") {
      requestAnimationFrame(focusHeading);
    } else {
      focusHeading();
    }
  }

  // Global context-preserving Approval Queue Drawer (#inbox-drawer) — state owned by DrawerStore (CASE-NERV-823)
  function isInboxDrawerMutuallyExclusiveWithDock() {
    if (typeof window === "undefined") return false;
    const vw = Number(window.innerWidth || 0);
    const isNarrow = vw > 0
      ? vw <= 960
      : Boolean(window.matchMedia && window.matchMedia("(max-width: 960px)").matches);
    if (isNarrow) return true;
    const isRightDocked = Boolean(typeof document !== "undefined" && document.body && document.body.classList.contains("dock-side-right"));
    if (isRightDocked && (vw > 0 ? vw < 1440 : Boolean(window.matchMedia && window.matchMedia("(max-width: 1439px)").matches))) {
      return true;
    }
    return false;
  }

  function onDockDrawerOpenChanged(isOpen) {
    if (DrawerStore.isInboxDockMutation()) return;
    DrawerStore.setDockCollapsedByInbox(false);
    if (isOpen && DrawerStore.isInboxOpen() && isInboxDrawerMutuallyExclusiveWithDock()) {
      closeInboxDrawer({skipDockRestore: true});
    }
  }

  // The drawer outlives route cancellation. Share a read within a scope only,
  // and invalidate it before re-reading after a decision or session change.
  let inboxRead, inboxSnapshot;
  function invalidateInboxRead() {
    inboxRead = undefined;
    inboxSnapshot = undefined;
  }
  function loadInboxSnapshot(reuseScreen = false) {
    const key = JSON.stringify([epoch, zone, workspaceID]);
    if (inboxRead?.key === key) return inboxRead.promise;
    if (reuseScreen && inboxSnapshot?.key === key && lastMenuId === "inbox" && !navInFlight) {
      return Promise.resolve(inboxSnapshot.data);
    }
    inboxSnapshot = undefined;
    const path = "/api/inbox?zone=" + encodeURIComponent(zone) + "&view=summary&board=1" +
      (workspaceID ? "&workspace_id=" + encodeURIComponent(workspaceID) : "");
    const read = {key};
    inboxRead = read;
    read.promise = request(path).then(data => {
      if (inboxRead !== read || key !== JSON.stringify([epoch, zone, workspaceID])) {
        throw new DOMException("Inbox scope changed", "AbortError");
      }
      inboxSnapshot = {key, data};
      return data;
    }).finally(() => {
      if (inboxRead === read) inboxRead = undefined;
    });
    return read.promise;
  }

  let inboxDrawerVersion = 0;

  if (rx && contextSubject && typeof rx.distinctUntilChanged === "function") {
    contextSubject
      .pipe(
        rx.map(c => `${c.zone}|${c.workspace}`),
        rx.distinctUntilChanged()
      )
      .subscribe(() => {
        invalidateInboxRead();
        inboxState$?.next(null);
        if (!DrawerStore.isInboxOpen()) return;
        if (zone !== "secure") closeInboxDrawer();
        else refreshInboxDrawer();
      });
  }

  function syncInboxDrawerToggle(pendingCount, allowed) {
    const btn = $("inbox-drawer-toggle");
    const badge = $("inbox-drawer-badge");
    const countEl = $("inbox-drawer-count");
    if (!btn) return;
    bindInboxDrawerControls();
    btn.hidden = !allowed;
    const cap = pendingCount > 99 ? "99+" : String(pendingCount || 0);
    if (badge) {
      badge.textContent = cap;
      badge.classList.toggle("has-pending", pendingCount > 0);
    }
    btn.classList.toggle("has-pending", pendingCount > 0);
    if (countEl) countEl.textContent = cap;
    if (DrawerStore.isInboxOpen() && allowed) {
      refreshInboxDrawer();
    } else if (!allowed && DrawerStore.isInboxOpen()) {
      closeInboxDrawer();
    }
  }

  function bindInboxDrawerControls() {
    if (DrawerStore.isInboxBound()) return;
    const toggleBtn = $("inbox-drawer-toggle");
    const closeBtn = $("inbox-drawer-close");
    const openFullBtn = $("inbox-drawer-open-full");
    const scrim = $("inbox-drawer-scrim");
    if (!toggleBtn) return;
    DrawerStore.setInboxBound(true);
    toggleBtn.addEventListener("click", () => toggleInboxDrawer());
    if (closeBtn) closeBtn.addEventListener("click", () => closeInboxDrawer());
    if (scrim) scrim.addEventListener("click", () => closeInboxDrawer());
    if (openFullBtn) {
      openFullBtn.addEventListener("click", () => {
        navigateInboxFullFromDrawer();
      });
    }
    document.addEventListener("keydown", handleInboxDrawerKeydown);
    window.addEventListener("resize", () => {
      if (DrawerStore.isInboxOpen()) syncInboxDrawerA11yMode();
    });
    window.__nervInboxDrawer = {
      open: openInboxDrawer,
      close: closeInboxDrawer,
      toggle: toggleInboxDrawer,
      refresh: refreshInboxDrawer,
      isOpen: () => DrawerStore.isInboxOpen()
    };
  }

  function openInboxDrawer() {
    const focusDecisionId = arguments.length > 0 ? arguments[0] : "";
    const drawer = $("inbox-drawer");
    const toggleBtn = $("inbox-drawer-toggle");
    if (!drawer) return;
    openInboxDrawer._focusDecisionId = focusDecisionId ? String(focusDecisionId) : "";
    const activeEl = typeof document !== "undefined" ? document.activeElement : null;
    if (activeEl && activeEl !== document.body && (!drawer.contains || !drawer.contains(activeEl))) {
      openInboxDrawer._returnFocusEl = activeEl;
    } else if (toggleBtn) {
      openInboxDrawer._returnFocusEl = toggleBtn;
    }
    if (typeof closeMobileContextPopover === "function") closeMobileContextPopover();
    DrawerStore.setInboxOpen(true);
    if (typeof document !== "undefined" && document.body) {
      document.body.classList.toggle("inbox-drawer-open", true);
    }
    if (isInboxDrawerMutuallyExclusiveWithDock() && typeof dockOpen !== "undefined" && dockOpen && typeof setDockDrawerOpen === "function") {
      DrawerStore.setDockCollapsedByInbox(true);
      DrawerStore.setInboxDockMutation(true);
      try {
        setDockDrawerOpen(false);
      } finally {
        DrawerStore.setInboxDockMutation(false);
      }
    }
    drawer.hidden = false;
    drawer.classList.add("is-open");
    const scrim = $("inbox-drawer-scrim");
    if (scrim) scrim.hidden = false;
    if (toggleBtn) toggleBtn.setAttribute("aria-expanded", "true");
    if (typeof syncInboxDrawerA11yMode === "function") syncInboxDrawerA11yMode();
    if (typeof focusInboxDrawerEntry === "function") focusInboxDrawerEntry(drawer);
    refreshInboxDrawer({reuseScreen: true});
  }

  function closeInboxDrawer(opts = {}) {
    const drawer = $("inbox-drawer");
    const toggleBtn = $("inbox-drawer-toggle");
    const scrim = $("inbox-drawer-scrim");
    const wasOpen = DrawerStore.isInboxOpen();
    DrawerStore.setInboxOpen(false);
    if (typeof document !== "undefined" && document.body) {
      document.body.classList.toggle("inbox-drawer-open", false);
    }
    if (typeof syncInboxDrawerA11yMode === "function") syncInboxDrawerA11yMode();
    if (drawer) {
      drawer.classList.remove("is-open");
      drawer.hidden = true;
    }
    if (scrim) scrim.hidden = true;
    if (toggleBtn) toggleBtn.setAttribute("aria-expanded", "false");
    const shouldRestoreDock = DrawerStore.isDockCollapsedByInbox() && !opts.skipDockRestore;
    DrawerStore.setDockCollapsedByInbox(false);
    if (shouldRestoreDock && typeof dockOpen !== "undefined" && !dockOpen && typeof setDockDrawerOpen === "function") {
      DrawerStore.setInboxDockMutation(true);
      try {
        setDockDrawerOpen(true);
      } finally {
        DrawerStore.setInboxDockMutation(false);
      }
    }
    const returnTarget = openInboxDrawer._returnFocusEl || null;
    openInboxDrawer._returnFocusEl = null;
    if (wasOpen && !opts.skipFocusRestore) {
      const candidate = (returnTarget && returnTarget.isConnected !== false && !returnTarget.hidden) ? returnTarget : toggleBtn;
      if (candidate && typeof candidate.focus === "function") {
        try { candidate.focus({preventScroll: true}); } catch { candidate.focus(); }
      }
    }
  }

  function toggleInboxDrawer() {
    if (DrawerStore.isInboxOpen()) closeInboxDrawer();
    else openInboxDrawer();
  }

  function countInboxPendingItems(data) {
    const items = Array.isArray(data?.items) ? data.items.filter(it => it && !it.resolved).length : 0;
    const handoffs = Array.isArray(data?.remote_requests) ? data.remote_requests.filter(Boolean).length : 0;
    const orgProposals = Array.isArray(data?.org_proposals) ? data.org_proposals.filter(Boolean).length : 0;
    const orgProvisions = Array.isArray(data?.org_provisions)
      ? data.org_provisions.filter(p => p && p.state !== "completed").length
      : 0;
    return items + handoffs + orgProposals + orgProvisions;
  }

  function mountInboxDrawerSurface(data) {
    inboxState$?.next({payloadText: JSON.stringify(data)});
    const drawerRenderer = modules.get("inbox_drawer");
    if (typeof drawerRenderer !== "function") return false;
    drawerRenderer(JSON.stringify(data || {}), "inbox-drawer-body");
    return true;
  }


  async function refreshInboxDrawer({reuseScreen = false} = {}) {
    const version = ++inboxDrawerVersion;
    const current = epoch;
    const body = $("inbox-drawer-body");
    const countEl = $("inbox-drawer-count");
    const badgeEl = $("inbox-drawer-badge");
    const toggleBtn = $("inbox-drawer-toggle");
    if (!body || !DrawerStore.isInboxOpen()) return;
    try {
      const needModule = !modules.has("inbox_drawer") && typeof screen === "function";
      if (needModule && !body.children.length) {
        const loadingEl = document.createElement("p");
        loadingEl.className = "inbox-drawer-empty inbox-drawer-loading";
        loadingEl.textContent = t("shell.inboxDrawer.loading", "결재 화면을 불러오는 중입니다…");
        body.replaceChildren(loadingEl);
      }
      const [data] = await Promise.all([
        loadInboxSnapshot(reuseScreen),
        needModule ? screen("inbox").catch(() => null) : Promise.resolve(null)
      ]);
      if (version !== inboxDrawerVersion || current !== epoch || !DrawerStore.isInboxOpen()) return;
      const totalPending = countInboxPendingItems(data);
      const cap = totalPending > 99 ? "99+" : String(totalPending);
      if (countEl) countEl.textContent = cap;
      if (badgeEl) {
        badgeEl.textContent = cap;
        badgeEl.classList.toggle("has-pending", totalPending > 0);
      }
      if (toggleBtn) toggleBtn.classList.toggle("has-pending", totalPending > 0);
      if (mountInboxDrawerSurface(data)) {
        return;
      }
      const items = Array.isArray(data?.items) ? data.items.filter(it => it && !it.resolved) : [];
      const snapshot = String(data?.snapshot_token || "");
      body.dataset.inboxSnapshot = snapshot;
      const goals = data?.case_goals || {};
      if (!items.length) {
        if (!body.querySelector(":scope > .inbox-drawer-empty") || body.children.length !== 1) {
          body.replaceChildren();
          const emptyEl = document.createElement("p");
          emptyEl.className = "inbox-drawer-empty";
          emptyEl.textContent = t("shell.inboxDrawer.empty", "현재 대기 중인 결재 항목이 없습니다.");
          body.append(emptyEl);
        }
        return;
      }
      const existingByKey = new Map();
      for (const el of Array.from(body.querySelectorAll(":scope > .inbox-drawer-card[data-drawer-decision-id]"))) {
        existingByKey.set(el.dataset.drawerDecisionId, el);
      }
      for (const emptyEl of Array.from(body.querySelectorAll(":scope > .inbox-drawer-empty"))) {
        emptyEl.remove();
      }
      const ordered = [];
      for (const item of items) {
        const decId = String(item.decision_id || "");
        const caseId = String(item.case_id || "");
        const refId = String(item.ref_id || "");
        const headline = String(item.headline || goals[caseId] || decId);
        const opts = Array.isArray(item.options) ? item.options : [];
        const sig = JSON.stringify([decId, caseId, refId, String(item.kind || "decision"), headline, opts.slice(0, 3).map(o => [o?.option_id || "", o?.label || ""])]);
        const prev = existingByKey.get(decId);
        if (prev && prev.dataset.drawerSig === sig) {
          existingByKey.delete(decId);
          ordered.push(prev);
          continue;
        }
        if (prev) existingByKey.delete(decId);
        const card = document.createElement("article");
        card.className = "inbox-drawer-card";
        card.dataset.drawerDecisionId = decId;
        card.dataset.drawerSig = sig;

        const head = document.createElement("div");
        head.className = "inbox-drawer-card-head";
        const kindBadge = document.createElement("span");
        kindBadge.className = "badge neutral";
        kindBadge.textContent = String(item.kind || "decision");
        head.append(kindBadge);
        if (caseId) {
          const link = document.createElement("md-text-button");
          link.type = "button";
          link.className = "inbox-drawer-ref-link";
          link.textContent = caseId;
          link.onclick = () => go("/cases/" + encodeURIComponent(caseId));
          head.append(link);
        } else if (refId) {
          const relId = refId.includes(":") ? refId.split(":")[0] : refId;
          const link = document.createElement("md-text-button");
          link.type = "button";
          link.className = "inbox-drawer-ref-link";
          link.textContent = relId;
          link.onclick = () => go("/releases/" + encodeURIComponent(relId));
          head.append(link);
        }
        card.append(head);

        const title = document.createElement("h4");
        title.className = "inbox-drawer-card-title";
        title.textContent = headline;
        card.append(title);

        const acts = document.createElement("div");
        acts.className = "inbox-drawer-actions";
        for (const opt of opts.slice(0, 3)) {
          const optId = String(opt?.option_id || "");
          const optLbl = String(opt?.label || optId);
          if (!optId) continue;
          const isApprove = !optId.startsWith("reject_") && optId !== "defer" && optId !== "abort_case";
          const btn = document.createElement(isApprove ? "md-filled-tonal-button" : "md-outlined-button");
          btn.type = "button";
          btn.className = "inbox-drawer-act-btn" + (isApprove ? " is-primary" : "");
          btn.textContent = optLbl;
          btn.onclick = () => {
            const curSnap = body.dataset.inboxSnapshot || snapshot;
            inspectEvidence(caseId, decId, tok => resolve(caseId, decId, optId, optLbl, curSnap, tok));
          };
          acts.append(btn);
        }
        const detailBtn = document.createElement("md-text-button");
        detailBtn.type = "button";
        detailBtn.className = "inbox-drawer-act-btn is-ghost";
        detailBtn.textContent = t("shell.inboxDrawer.openInInbox", "상세/일괄");
        detailBtn.onclick = () => {
          navigateInboxFullFromDrawer();
        };
        acts.append(detailBtn);
        card.append(acts);
        ordered.push(card);
      }
      const hadPriorCards = existingByKey.size > 0;
      const prevBodyH = (hadPriorCards && typeof body.getBoundingClientRect === "function")
        ? body.getBoundingClientRect().height
        : 0;
      for (const stale of existingByKey.values()) {
        if (typeof NervSectionMotion !== "undefined" && typeof NervSectionMotion.animateItemLeave === "function") {
          const sid = stale.getAttribute("data-drawer-decision-id") || "";
          NervSectionMotion.animateItemLeave(stale, { key: sid ? ("inbox-drawer::" + sid) : "" });
        } else {
          stale.remove();
        }
      }
      for (let i = 0; i < ordered.length; i++) {
        const node = ordered[i];
        const isNew = !node.isConnected;
        if (body.childNodes[i] !== node) body.insertBefore(node, body.childNodes[i] || null);
        if (isNew && typeof NervSectionMotion !== "undefined" && typeof NervSectionMotion.animateItemEnter === "function") {
          const nid = node.getAttribute("data-drawer-decision-id") || "";
          if (nid) NervSectionMotion.cancelItemLeave("inbox-drawer::" + nid);
          NervSectionMotion.animateItemEnter(node);
        }
      }
      if (prevBodyH > 0 && typeof NervSectionMotion !== "undefined" && typeof NervSectionMotion.animateHeight === "function") {
        const nextBodyH = typeof body.getBoundingClientRect === "function" ? body.getBoundingClientRect().height : 0;
        if (nextBodyH > 0) NervSectionMotion.animateHeight(body, prevBodyH, nextBodyH, { durationMs: 220, allowDuringFormEdit: true });
      }
      if (openInboxDrawer._focusDecisionId) {
        const targetId = openInboxDrawer._focusDecisionId;
        openInboxDrawer._focusDecisionId = "";
        const targetCard = ordered.find(el => el.getAttribute("data-drawer-decision-id") === targetId);
        if (targetCard) {
          for (const c of ordered) c.classList.remove("is-focused");
          targetCard.classList.add("is-focused");
          if (typeof targetCard.scrollIntoView === "function") {
            try { targetCard.scrollIntoView({ block: "nearest" }); } catch (_) {}
          }
          const primaryBtn = targetCard.querySelector(".inbox-drawer-act-btn.is-primary") || targetCard.querySelector("button, a");
          if (primaryBtn && typeof primaryBtn.focus === "function") {
            try { primaryBtn.focus({ preventScroll: true }); } catch (_) { try { primaryBtn.focus(); } catch (_) {} }
          }
        }
      }
    } catch (err) {
      if (err.name === "AbortError" || version !== inboxDrawerVersion || current !== epoch || !DrawerStore.isInboxOpen()) return;
      body.replaceChildren();
      const errEl = document.createElement("p");
      errEl.className = "inbox-drawer-empty";
      errEl.textContent = String(err?.message || err || "Failed to load inbox");
      body.append(errEl);
    }
  }

  // CASE-NERV-1276: Register Decision Inbox as an independent Feature Plugin module
  // using explicit Shell Plugin Context ports and declarative drawer extension point.
  if (typeof NervExtensionRegistry !== "undefined") {
    NervExtensionRegistry.attachFeatureModule("inbox", {
      drawer: {
        id: "inbox-drawer",
        slot: "toolbar",
        order: 10,
        sync({ menus: effectiveMenus, zone: activeZone }) {
          const inboxMenu = Array.isArray(effectiveMenus) ? effectiveMenus.find(m => m.id === "inbox") : null;
          syncInboxDrawerToggle(inboxMenu ? Number(inboxMenu.badge || 0) : 0, Boolean(inboxMenu) && activeZone === "secure");
        },
        close() {
          closeInboxDrawer({ skipFocusRestore: true });
          syncInboxDrawerToggle(0, false);
        }
      },
      onSnapshot({ source, ctx }) {
        const subject = ctx?.stores?.inbox$?.() || inboxState$;
        subject?.next({ payloadText: source });
      },
      onDeactivate(ctx) {
        invalidateInboxRead();
        closeInboxDrawer({ skipFocusRestore: true });
        syncInboxDrawerToggle(0, false);
        const body = ctx?.ui?.$("inbox-drawer-body") || $("inbox-drawer-body");
        if (body) {
          body.replaceChildren();
          delete body.dataset.inboxSnapshot;
        }
      }
    });
  }
