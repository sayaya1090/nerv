  // Unified Reactive Inbox Store (inboxState$) shared across /inbox, rail badge, and #inbox-drawer.
  let inboxDrawerOpen = false;
  let inboxDrawerBound = false;
  let inboxDrawerFocusDecisionId = "";
  const inboxState$ = rx ? new rx.BehaviorSubject({
    open: false,
    allowed: false,
    pendingCount: 0,
    payloadText: "",
    loading: false,
    error: ""
  }) : null;
  if (typeof window !== "undefined" && inboxState$) {
    window.__nerv_inbox_state$ = inboxState$;
  }

  function patchInboxState(patch) {
    if (!inboxState$) return;
    const prev = inboxState$.getValue();
    inboxState$.next(Object.assign({}, prev, patch));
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
    patchInboxState({pendingCount: Number(pendingCount || 0), allowed: Boolean(allowed)});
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
      isOpen: () => inboxDrawerOpen,
      state$: inboxState$
    };
  }

  function openInboxDrawer(focusDecisionId = "") {
    const drawer = $("inbox-drawer");
    const toggleBtn = $("inbox-drawer-toggle");
    if (!drawer) return;
    inboxDrawerFocusDecisionId = String(focusDecisionId || "").trim();
    inboxDrawerOpen = true;
    drawer.hidden = false;
    drawer.classList.add("is-open");
    if (toggleBtn) toggleBtn.setAttribute("aria-expanded", "true");
    patchInboxState({open: true});
    refreshInboxDrawer();
  }

  function closeInboxDrawer() {
    const drawer = $("inbox-drawer");
    const toggleBtn = $("inbox-drawer-toggle");
    inboxDrawerOpen = false;
    if (drawer) {
      drawer.classList.remove("is-open");
      drawer.hidden = true;
    }
    if (toggleBtn) toggleBtn.setAttribute("aria-expanded", "false");
    patchInboxState({open: false});
  }

  function toggleInboxDrawer() {
    if (inboxDrawerOpen) closeInboxDrawer();
    else openInboxDrawer();
  }

  function mountInboxDrawerSurface(payloadText, data) {
    const body = $("inbox-drawer-body");
    const countEl = $("inbox-drawer-count");
    if (!body || !inboxDrawerOpen) return;
    const items = Array.isArray(data?.items) ? data.items.filter(it => it && !it.resolved) : [];
    if (countEl) countEl.textContent = String(items.length);
    const drawerRenderer = screens.get("inbox_drawer");
    if (typeof drawerRenderer === "function") {
      drawerRenderer(payloadText, "");
      if (inboxDrawerFocusDecisionId) {
        const targetId = inboxDrawerFocusDecisionId;
        inboxDrawerFocusDecisionId = "";
        queueMicrotask(() => {
          const card = body.querySelector(`[data-decision-id="${CSS.escape ? CSS.escape(targetId) : targetId}"]`);
          if (card && typeof card.scrollIntoView === "function") {
            card.scrollIntoView({behavior: "smooth", block: "center"});
            card.classList.add("is-focused");
            setTimeout(() => card.classList.remove("is-focused"), 2400);
          }
        });
      }
      return;
    }
    body.replaceChildren();
    const emptyEl = document.createElement("p");
    emptyEl.className = "inbox-drawer-empty";
    emptyEl.textContent = items.length
      ? t("shell.inboxDrawer.loading", "결재 화면을 불러오는 중입니다…")
      : t("shell.inboxDrawer.empty", "현재 대기 중인 결재 항목이 없습니다.");
    body.append(emptyEl);
  }

  async function refreshInboxDrawer(prefetchedText = "") {
    const body = $("inbox-drawer-body");
    if (!body || !inboxDrawerOpen) return;
    try {
      patchInboxState({loading: true, error: ""});
      let payloadText = prefetchedText;
      let data = null;
      if (payloadText) {
        try { data = JSON.parse(payloadText); } catch { data = null; }
      }
      if (!data) {
        data = await request("/api/inbox?zone=" + encodeURIComponent(zone || "secure"));
        payloadText = JSON.stringify(data || {});
      }
      if (!inboxDrawerOpen) return;
      const pendingCount = Array.isArray(data?.items) ? data.items.filter(it => it && !it.resolved).length : 0;
      patchInboxState({payloadText, pendingCount, loading: false, error: ""});
      mountInboxDrawerSurface(payloadText, data);
    } catch (err) {
      if (!inboxDrawerOpen) return;
      const errMsg = String(err?.message || err || "Failed to load inbox");
      patchInboxState({loading: false, error: errMsg});
      body.replaceChildren();
      const errEl = document.createElement("p");
      errEl.className = "inbox-drawer-empty";
      errEl.textContent = errMsg;
      body.append(errEl);
    }
  }
