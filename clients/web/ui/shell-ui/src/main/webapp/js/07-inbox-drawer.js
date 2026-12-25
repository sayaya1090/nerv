  // Global context-preserving Approval Queue Drawer (#inbox-drawer)
  let inboxDrawerOpen = false;
  let inboxDrawerBound = false;
  let dockCollapsedByInboxDrawer = false;
  let inboxDrawerDockMutation = false;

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
    if (inboxDrawerDockMutation) return;
    dockCollapsedByInboxDrawer = false;
    if (isOpen && inboxDrawerOpen && isInboxDrawerMutuallyExclusiveWithDock()) {
      closeInboxDrawer({skipDockRestore: true});
    }
  }

  if (rx && contextSubject && typeof rx.distinctUntilChanged === "function") {
    contextSubject
      .pipe(
        rx.map(c => `${c.zone}|${c.workspace}`),
        rx.distinctUntilChanged()
      )
      .subscribe(() => {
        if (!inboxDrawerOpen) return;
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
    if (inboxDrawerOpen && allowed) {
      refreshInboxDrawer();
    } else if (!allowed && inboxDrawerOpen) {
      closeInboxDrawer();
    }
  }

  function bindInboxDrawerControls() {
    if (inboxDrawerBound) return;
    const toggleBtn = $("inbox-drawer-toggle");
    const closeBtn = $("inbox-drawer-close");
    const openFullBtn = $("inbox-drawer-open-full");
    if (!toggleBtn) return;
    inboxDrawerBound = true;
    toggleBtn.addEventListener("click", () => toggleInboxDrawer());
    if (closeBtn) closeBtn.addEventListener("click", () => closeInboxDrawer());
    if (openFullBtn) {
      openFullBtn.addEventListener("click", () => {
        closeInboxDrawer();
        go("/inbox");
      });
    }
    document.addEventListener("keydown", e => {
      if (e.key === "Escape" && inboxDrawerOpen) {
        closeInboxDrawer();
      }
    });
    window.__nervInboxDrawer = {
      open: openInboxDrawer,
      close: closeInboxDrawer,
      toggle: toggleInboxDrawer,
      refresh: refreshInboxDrawer,
      isOpen: () => inboxDrawerOpen
    };
  }

  function openInboxDrawer() {
    const drawer = $("inbox-drawer");
    const toggleBtn = $("inbox-drawer-toggle");
    if (!drawer) return;
    inboxDrawerOpen = true;
    if (typeof document !== "undefined" && document.body) {
      document.body.classList.toggle("inbox-drawer-open", true);
    }
    if (isInboxDrawerMutuallyExclusiveWithDock() && typeof dockOpen !== "undefined" && dockOpen && typeof setDockDrawerOpen === "function") {
      dockCollapsedByInboxDrawer = true;
      inboxDrawerDockMutation = true;
      try {
        setDockDrawerOpen(false);
      } finally {
        inboxDrawerDockMutation = false;
      }
    }
    drawer.hidden = false;
    drawer.classList.add("is-open");
    if (toggleBtn) toggleBtn.setAttribute("aria-expanded", "true");
    refreshInboxDrawer();
  }

  function closeInboxDrawer(opts = {}) {
    const drawer = $("inbox-drawer");
    const toggleBtn = $("inbox-drawer-toggle");
    inboxDrawerOpen = false;
    if (typeof document !== "undefined" && document.body) {
      document.body.classList.toggle("inbox-drawer-open", false);
    }
    if (drawer) {
      drawer.classList.remove("is-open");
      drawer.hidden = true;
    }
    if (toggleBtn) toggleBtn.setAttribute("aria-expanded", "false");
    const shouldRestoreDock = dockCollapsedByInboxDrawer && !opts.skipDockRestore;
    dockCollapsedByInboxDrawer = false;
    if (shouldRestoreDock && typeof dockOpen !== "undefined" && !dockOpen && typeof setDockDrawerOpen === "function") {
      inboxDrawerDockMutation = true;
      try {
        setDockDrawerOpen(true);
      } finally {
        inboxDrawerDockMutation = false;
      }
    }
  }

  function toggleInboxDrawer() {
    if (inboxDrawerOpen) closeInboxDrawer();
    else openInboxDrawer();
  }

  async function refreshInboxDrawer() {
    const body = $("inbox-drawer-body");
    const countEl = $("inbox-drawer-count");
    if (!body || !inboxDrawerOpen) return;
    try {
      const data = await request("/api/inbox?zone=" + encodeURIComponent(zone || "secure"));
      if (!inboxDrawerOpen) return;
      const items = Array.isArray(data?.items) ? data.items.filter(it => it && !it.resolved) : [];
      const snapshot = String(data?.snapshot_token || "");
      const goals = data?.case_goals || {};
      if (countEl) countEl.textContent = String(items.length);
      body.replaceChildren();
      if (!items.length) {
        const emptyEl = document.createElement("p");
        emptyEl.className = "inbox-drawer-empty";
        emptyEl.textContent = t("shell.inboxDrawer.empty", "현재 대기 중인 결재 항목이 없습니다.");
        body.append(emptyEl);
        return;
      }
      for (const item of items) {
        const decId = String(item.decision_id || "");
        const caseId = String(item.case_id || "");
        const refId = String(item.ref_id || "");
        const card = document.createElement("article");
        card.className = "inbox-drawer-card";
        card.dataset.drawerDecisionId = decId;

        const head = document.createElement("div");
        head.className = "inbox-drawer-card-head";
        const kindBadge = document.createElement("span");
        kindBadge.className = "badge neutral";
        kindBadge.textContent = String(item.kind || "decision");
        head.append(kindBadge);
        if (caseId) {
          const link = document.createElement("button");
          link.type = "button";
          link.className = "inbox-drawer-ref-link";
          link.textContent = caseId;
          link.onclick = () => go("/cases/" + encodeURIComponent(caseId));
          head.append(link);
        } else if (refId) {
          const relId = refId.includes(":") ? refId.split(":")[0] : refId;
          const link = document.createElement("button");
          link.type = "button";
          link.className = "inbox-drawer-ref-link";
          link.textContent = relId;
          link.onclick = () => go("/releases/" + encodeURIComponent(relId));
          head.append(link);
        }
        card.append(head);

        const title = document.createElement("h4");
        title.className = "inbox-drawer-card-title";
        title.textContent = String(item.headline || goals[caseId] || decId);
        card.append(title);

        const opts = Array.isArray(item.options) ? item.options : [];
        const acts = document.createElement("div");
        acts.className = "inbox-drawer-actions";
        for (const opt of opts.slice(0, 3)) {
          const optId = String(opt?.option_id || "");
          const optLbl = String(opt?.label || optId);
          if (!optId) continue;
          const isApprove = !optId.startsWith("reject_") && optId !== "defer" && optId !== "abort_case";
          const btn = document.createElement("button");
          btn.type = "button";
          btn.className = "inbox-drawer-act-btn" + (isApprove ? " is-primary" : "");
          btn.textContent = optLbl;
          btn.onclick = () => {
            inspectEvidence(caseId, decId, tok => resolve(caseId, decId, optId, optLbl, snapshot, tok));
          };
          acts.append(btn);
        }
        const detailBtn = document.createElement("button");
        detailBtn.type = "button";
        detailBtn.className = "inbox-drawer-act-btn is-ghost";
        detailBtn.textContent = t("shell.inboxDrawer.openInInbox", "상세/일괄");
        detailBtn.onclick = () => {
          closeInboxDrawer();
          go("/inbox");
        };
        acts.append(detailBtn);
        card.append(acts);
        body.append(card);
      }
    } catch (err) {
      if (!inboxDrawerOpen) return;
      body.replaceChildren();
      const errEl = document.createElement("p");
      errEl.className = "inbox-drawer-empty";
      errEl.textContent = String(err?.message || err || "Failed to load inbox");
      body.append(errEl);
    }
  }
