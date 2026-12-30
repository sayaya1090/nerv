  const pageCleanups = [];
  let cleanupScope = pageCleanups;
  let mountedRoute = "", mountedWorkspace = "", lastBody = "";
  let mountedOutput, fetchingOutput, mountedReleases;
  const panels = new Map();
  const leavingPanels = new Map();
  const panelMotionCancel$ = rx ? new rx.Subject() : null;
  let visitedPanels, deferEditingPanel, panelDeferred;
  let livePanelMotion = false;
  let panelPrevRects = new Map();
  let panelEntering = new Set();
  let panelUpdated = new Set();
  let panelMoved = new Set();
  let editRetry = new AbortController();

  function isReducedMotion() {
    return Boolean(window.matchMedia && window.matchMedia("(prefers-reduced-motion: reduce)").matches);
  }
  function primaryPanelElement(nodes) {
    for (const n of nodes || []) {
      if (n && n.nodeType === 1) return n;
    }
    return null;
  }
  function isLiveStreamPanelKey(key) {
    const k = String(key || "");
    return k.startsWith("live/") || k.startsWith("preview/") || k.endsWith("/output") || k.includes("/run/");
  }
  function isAnimatableCard(el) {
    if (!el || el.nodeType !== 1 || typeof el.matches !== "function") return false;
    return el.matches("md-outlined-card, md-filled-card, .nerv-card, .kcard, .inbox-card, .handoff-card, .agent-card, .seat-card");
  }
  function raceElementEnd(el, eventName, fallbackMs, cancel$, onDone) {
    let finished = false;
    const finish = () => {
      if (finished) return;
      finished = true;
      onDone();
    };
    if (rx && el && typeof rx.race === "function" && typeof rx.fromEvent === "function" && typeof rx.timer === "function") {
      let obs = rx.race(rx.fromEvent(el, eventName), rx.timer(fallbackMs)).pipe(rx.take(1));
      if (cancel$) obs = obs.pipe(rx.takeUntil(cancel$));
      return obs.subscribe({
        next: finish,
        complete: finish,
        error: finish
      });
    }
    const timer = setTimeout(finish, fallbackMs);
    const onEnd = () => {
      clearTimeout(timer);
      finish();
    };
    if (el && typeof el.addEventListener === "function") {
      el.addEventListener(eventName, onEnd, {once: true});
    }
    return {
      unsubscribe() {
        clearTimeout(timer);
        if (el && typeof el.removeEventListener === "function") {
          el.removeEventListener(eventName, onEnd);
        }
      }
    };
  }
  function cancelLeavingPanel(key) {
    const entry = leavingPanels.get(key);
    if (!entry) return;
    if (entry.cancel$) {
      entry.cancel$.next();
      entry.cancel$.complete();
    }
    if (entry.sub && typeof entry.sub.unsubscribe === "function") entry.sub.unsubscribe();
    if (entry.timer) clearTimeout(entry.timer);
    leavingPanels.delete(key);
    for (const n of entry.nodes) n.remove();
  }
  function clearLeavingPanels() {
    for (const key of Array.from(leavingPanels.keys())) cancelLeavingPanel(key);
  }
  function stripGhostIdentity(root) {
    if (!root || root.nodeType !== 1) return;
    const stack = [root];
    while (stack.length) {
      const node = stack.pop();
      if (!node || node.nodeType !== 1) continue;
      if (node.attributes) {
        for (const attr of Array.from(node.attributes)) {
          const name = attr.name.toLowerCase();
          if (name === "id" || name === "name" || name.startsWith("data-")) {
            node.removeAttribute(attr.name);
          }
        }
      }
      for (const child of node.children || []) stack.push(child);
    }
  }
  function applyTransientClass(el, cls, fallbackMs) {
    if (!el || !el.classList) return;
    el.classList.remove(cls);
    void el.offsetWidth;
    el.classList.add(cls);
    raceElementEnd(el, "animationend", fallbackMs, panelMotionCancel$, () => {
      el.classList.remove(cls);
    });
  }
  if (typeof document !== "undefined" && document.addEventListener) {
    document.addEventListener("click", evt => {
      if (isReducedMotion()) return;
      const summary = evt.target && evt.target.closest ? evt.target.closest("summary") : null;
      const details = summary && summary.parentElement && summary.parentElement.tagName === "DETAILS" ? summary.parentElement : null;
      if (!details || details.open) return;
      details.classList.add("nerv-details-opening");
      if (rx && typeof rx.timer === "function") {
        let obs = rx.timer(220);
        if (panelMotionCancel$) obs = obs.pipe(rx.takeUntil(panelMotionCancel$));
        obs.subscribe({
          next: () => details.classList.remove("nerv-details-opening"),
          complete: () => details.classList.remove("nerv-details-opening")
        });
      } else {
        setTimeout(() => details.classList.remove("nerv-details-opening"), 220);
      }
    }, true);
  }

  // Snapshot open <details> and non-zero scroll positions inside a panel before
  // DOM replacement so live refreshes do not collapse disclosures or jump scroll.
  function collectPanelElements(nodes, selector) {
    const out = [];
    for (const node of nodes) {
      if (!node || node.nodeType !== 1) continue;
      if (node.matches && node.matches(selector)) out.push(node);
      if (node.querySelectorAll) {
        for (const el of node.querySelectorAll(selector)) out.push(el);
      }
    }
    return out;
  }
  function snapshotPanelUiState(nodes) {
    if (!nodes || !nodes.length) return null;
    const details = new Map();
    const detailCounts = new Map();
    for (const d of collectPanelElements(nodes, "details")) {
      const base = d.id ? `id:${d.id}` : `cls:${d.className || ""}`;
      const nth = detailCounts.get(base) || 0;
      detailCounts.set(base, nth + 1);
      if (d.open || d.hasAttribute("open")) details.set(`${base}#${nth}`, true);
    }
    const scrolls = new Map();
    const scrollCounts = new Map();
    for (const el of collectPanelElements(nodes, "*")) {
      const st = el.scrollTop || 0;
      const sl = el.scrollLeft || 0;
      const base = el.id ? `id:${el.id}` : `${el.tagName}:${el.className || ""}`;
      const nth = scrollCounts.get(base) || 0;
      scrollCounts.set(base, nth + 1);
      if (st > 0 || sl > 0) scrolls.set(`${base}#${nth}`, {top: st, left: sl});
    }
    if (!details.size && !scrolls.size) return null;
    return {details, scrolls};
  }
  function restorePanelUiState(nodes, snap) {
    if (!snap || !nodes || !nodes.length) return;
    if (snap.details.size) {
      const detailCounts = new Map();
      for (const d of collectPanelElements(nodes, "details")) {
        const base = d.id ? `id:${d.id}` : `cls:${d.className || ""}`;
        const nth = detailCounts.get(base) || 0;
        detailCounts.set(base, nth + 1);
        // The companion editor is controlled by /edit. Restoring its
        // previous open state after a save would push /edit back into history.
        if (d.hasAttribute?.("data-seat-editor")) continue;
        if (snap.details.get(`${base}#${nth}`)) d.open = true;
      }
    }
    if (snap.scrolls.size) {
      const scrollCounts = new Map();
      for (const el of collectPanelElements(nodes, "*")) {
        const base = el.id ? `id:${el.id}` : `${el.tagName}:${el.className || ""}`;
        const nth = scrollCounts.get(base) || 0;
        scrollCounts.set(base, nth + 1);
        const saved = snap.scrolls.get(`${base}#${nth}`);
        if (saved) {
          el.scrollTop = saved.top;
          el.scrollLeft = saved.left;
        }
      }
    }
  }

  // Each renderer owns complete nodes and their event handlers. Preserve them while
  // its inputs match, including when another panel in the same view changes.
  function renderPanel(parent, key, inputs, mount) {
    visitedPanels.add(key);
    cancelLeavingPanel(key);
    const panel = panels.get(key);
    if (panel && panel.parent === parent && panel.inputs === inputs) return panel.nodes[0] || null;
    if (panel && deferEditingPanel && panel.nodes.some(node => node.contains(document.activeElement) && hasActiveFormInteractionInView())) {
      panelDeferred = true;
      return panel.nodes[0] || null;
    }
    const uiSnap = panel ? snapshotPanelUiState(panel.nodes) : null;
    const staging = document.createElement("div");
    const cleanups = [];
    cleanupScope = cleanups;
    try { mount(staging); }
    catch (err) { dispose(cleanups); throw err; }
    finally { cleanupScope = pageCleanups; }
    const nodes = Array.from(staging.childNodes);
    const primaryEl = primaryPanelElement(nodes);
    if (primaryEl && key) primaryEl.dataset.panelKey = key;
    if (livePanelMotion) {
      if (!panel) panelEntering.add(key);
      else if (panel.parent !== parent) panelMoved.add(key);
      else panelUpdated.add(key);
    }
    const before = panel?.parent === parent ? panel.nodes.find(n => n.parentNode === parent) : null;
    const prevWinY = livePanelMotion && typeof window !== "undefined" ? (window.scrollY || 0) : 0;
    const frag = document.createDocumentFragment();
    for (const node of nodes) frag.appendChild(node);
    if (panel) {
      dispose(panel.cleanups);
      if (before && typeof before.replaceWith === "function") {
        before.replaceWith(frag);
        for (const node of panel.nodes) {
          if (node !== before && node.parentNode) node.remove();
        }
      } else {
        parent.insertBefore(frag, before || null);
        for (const node of panel.nodes) node.remove();
      }
    } else {
      parent.insertBefore(frag, null);
    }
    if (uiSnap) restorePanelUiState(nodes, uiSnap);
    if (livePanelMotion && prevWinY > 0 && typeof window !== "undefined" && Math.abs((window.scrollY || 0) - prevWinY) > 2) {
      window.scrollTo(window.scrollX || 0, prevWinY);
    }
    panels.set(key, {parent, inputs, nodes, cleanups});
    return nodes[0] || null;
  }
  function dispose(cleanups) {
    while (cleanups.length) {
      try { cleanups.pop()(); } catch { /* continue disposing other listeners */ }
    }
  }
  function commitPanels() {
    for (const [key, panel] of panels) {
      if (visitedPanels.has(key)) continue;
      dispose(panel.cleanups);
      panels.delete(key);
      const el = primaryPanelElement(panel.nodes);
      const prevRect = panelPrevRects.get(key)?.rect || (el && el.isConnected ? el.getBoundingClientRect() : null);
      if (livePanelMotion && el && isAnimatableCard(el) && prevRect && prevRect.width > 0 && prevRect.height > 0 && document.body) {
        cancelLeavingPanel(key);
        const ghost = document.createElement("div");
        ghost.className = "nerv-card-leaving-ghost nerv-card-leaving";
        ghost.setAttribute("aria-hidden", "true");
        ghost.inert = true;
        ghost.style.top = `${prevRect.top}px`;
        ghost.style.left = `${prevRect.left}px`;
        ghost.style.width = `${prevRect.width}px`;
        ghost.style.height = `${prevRect.height}px`;
        const clone = el.cloneNode(true);
        if (clone && clone.classList) clone.classList.remove("nerv-card-entering", "nerv-card-updated", "nerv-card-flip");
        stripGhostIdentity(clone);
        ghost.append(clone);
        document.body.append(ghost);
        const finishLeave = () => cancelLeavingPanel(key);
        const leaveCancel$ = rx ? new rx.Subject() : null;
        const entry = {nodes: [ghost], cancel$: leaveCancel$, sub: null};
        leavingPanels.set(key, entry);
        entry.sub = raceElementEnd(ghost, "animationend", 190, leaveCancel$, finishLeave);
      }
      for (const node of panel.nodes) node.remove();
    }
    const cursors = new Map();
    for (const key of visitedPanels) {
      const {parent, nodes} = panels.get(key);
      let cursor = cursors.has(parent) ? cursors.get(parent) : parent.firstChild;
      while (cursor && cursor.nodeType === 1 && cursor.classList.contains("nerv-card-leaving")) {
        cursor = cursor.nextSibling;
      }
      for (const node of nodes) {
        if (node !== cursor) parent.insertBefore(node, cursor);
        cursor = node.nextSibling;
        while (cursor && cursor.nodeType === 1 && cursor.classList.contains("nerv-card-leaving")) {
          cursor = cursor.nextSibling;
        }
      }
      cursors.set(parent, cursor);
    }
    if (livePanelMotion) {
      for (const key of panelEntering) {
        const cur = panels.get(key);
        const el = cur ? primaryPanelElement(cur.nodes) : null;
        if (el && isAnimatableCard(el)) applyTransientClass(el, "nerv-card-entering", 220);
      }
      for (const key of panelUpdated) {
        if (isLiveStreamPanelKey(key)) continue;
        const cur = panels.get(key);
        const el = cur ? primaryPanelElement(cur.nodes) : null;
        if (el && isAnimatableCard(el) && !el.querySelector?.(".nerv-live-activity")) {
          applyTransientClass(el, "nerv-card-updated", 650);
        }
      }
      for (const [key, prev] of panelPrevRects) {
        const cur = panels.get(key);
        if (!cur) continue;
        const el = primaryPanelElement(cur.nodes);
        if (!el || !isAnimatableCard(el) || !el.isConnected) continue;
        const inKanban = Boolean(el.closest && el.closest(".lane-body, .lanes"));
        if (!panelMoved.has(key) && !inKanban) continue;
        const nextRect = el.getBoundingClientRect();
        const dx = prev.rect.left - nextRect.left;
        const dy = prev.rect.top - nextRect.top;
        if (prev.rect.width > 0 && nextRect.width > 0 && (Math.abs(dx) > 4 || Math.abs(dy) > 4)) {
          el.classList.remove("nerv-card-flip");
          el.style.transition = "none";
          el.style.transform = `translate3d(${dx}px, ${dy}px, 0)`;
          void el.offsetWidth;
          requestAnimationFrame(() => {
            if (!el.isConnected) return;
            el.classList.add("nerv-card-flip");
            el.style.transition = "";
            el.style.transform = "";
            raceElementEnd(el, "transitionend", 280, panelMotionCancel$, () => {
              el.classList.remove("nerv-card-flip");
            });
          });
        }
      }
    }
    const shouldAnimateMetrics = Boolean(livePanelMotion);
    livePanelMotion = false;
    panelPrevRects = new Map();
    panelEntering = new Set();
    panelUpdated = new Set();
    panelMoved = new Set();
    if (typeof captureFormBaselines === "function") captureFormBaselines($("nerv-view"), false);
    if (typeof syncMd3InitialValues === "function") syncMd3InitialValues($("nerv-view"));
    observeMetricPops(document, shouldAnimateMetrics);
  }

  // CASE-NERV-1395: Ensure all md-outlined-select / md-outlined-text-field / md-switch controls
  // synchronize their initial value/selected properties even when upgraded asynchronously.
  function syncMd3InitialValues(rootEl) {
    if (!rootEl || typeof rootEl.querySelectorAll !== "function") return;
    for (const sel of rootEl.querySelectorAll("md-outlined-select")) {
      if (sel.dataset.md3UserEdited === "1") continue;
      const opt = sel.querySelector("md-select-option[selected]");
      if (opt) {
        const want = opt.getAttribute("value") ?? "";
        if (String(sel.value ?? "") !== want) {
          sel.value = want;
          if (sel.getAttribute("value") !== want) sel.setAttribute("value", want);
        }
      }
    }
    for (const tf of rootEl.querySelectorAll("md-outlined-text-field[value]")) {
      if (tf.dataset.md3UserEdited === "1") continue;
      const attrVal = tf.getAttribute("value");
      if (attrVal && !tf.value) tf.value = attrVal;
    }
    for (const sw of rootEl.querySelectorAll("md-switch[selected]")) {
      if (sw.dataset.md3UserEdited === "1") continue;
      if (!sw.selected) sw.selected = true;
    }
  }

  // CASE-NERV-482 / CASE-NERV-502: Route Leave -> Screen-Aware Shimmer Skeleton Enter -> Content Stagger Enter & Error Recovery
  function resolveSkeletonVariant(menuId, detail) {
    const screen = String(menuId || "").trim().toLowerCase();
    const hasDetail = Boolean(String(detail || "").trim());
    if (screen === "hub") return "hub";
    if (hasDetail) return "detail";
    if (screen === "settings") return "settings";
    if (screen === "cases" || screen === "releases") return "board";
    if (screen === "inbox") return "stack";
    return "grid";
  }

  function makeSkeletonLine(mod) {
    const el = document.createElement("div");
    el.className = mod ? ("nerv-skeleton-line " + mod) : "nerv-skeleton-line";
    return el;
  }

  function makeSkeletonCard(lineMods, extraClass = "") {
    const card = document.createElement("div");
    card.className = extraClass ? ("nerv-skeleton-card " + extraClass) : "nerv-skeleton-card";
    for (const mod of lineMods) card.appendChild(makeSkeletonLine(mod));
    return card;
  }

  function renderRouteSkeleton(viewEl, menuId, detail) {
    if (!viewEl || typeof document === "undefined") return;
    if (viewEl.querySelector && viewEl.querySelector(".nerv-skeleton-grid")) return;
    const resolvedDetail = detail !== undefined
      ? String(detail || "")
      : (typeof detailOf === "function" ? String(detailOf() || "") : "");
    const variant = resolveSkeletonVariant(menuId, resolvedDetail);
    const grid = document.createElement("div");
    grid.className = "nerv-skeleton-grid nerv-skeleton-enter is-" + variant;
    grid.setAttribute("data-skeleton-screen", String(menuId || ""));
    grid.setAttribute("data-skeleton-variant", variant);
    grid.setAttribute("data-progressive-shell", String(menuId || ""));
    grid.setAttribute("aria-busy", "true");
    grid.setAttribute("role", "status");

    const tr = (k, fb) => (typeof t === "function" ? t(k, fb) : fb);
    const makeProgressiveRegion = (regionKey, eyebrowText, headingText, lines, extraClass = "") => {
      const sec = document.createElement("section");
      sec.className = extraClass ? ("nerv-skeleton-card dash-box " + extraClass) : "nerv-skeleton-card dash-box";
      sec.setAttribute("data-shell-region", regionKey);
      sec.setAttribute("data-dash-loading", "true");
      sec.setAttribute("aria-busy", "true");
      if (eyebrowText) {
        const eb = document.createElement("p");
        eb.className = "eyebrow";
        eb.textContent = eyebrowText;
        sec.appendChild(eb);
      }
      if (headingText) {
        const h2 = document.createElement("h2");
        h2.textContent = headingText;
        sec.appendChild(h2);
      }
      const sk = document.createElement("div");
      sk.className = "dash-section-skeleton";
      for (const line of lines) sk.appendChild(makeSkeletonLine(line));
      sec.appendChild(sk);
      return sec;
    };

    const routeId = String(menuId || "");
    if (!resolvedDetail && routeId === "releases") {
      grid.append(
        makeProgressiveRegion("releases-live", "RELEASE PIPELINE", tr("menu.releases", "Releases & Deployments"), ["is-wide", "is-short"], "is-bar"),
        makeProgressiveRegion("releases-pipeline", "CANDIDATES", tr("dashboard.pipeline", "Release candidates"), ["is-wide", "is-wide", "is-short"])
      );
      viewEl.replaceChildren(grid);
      return;
    }
    if (!resolvedDetail && (routeId === "seats" || routeId === "agents" || routeId === "companions")) {
      grid.append(
        makeProgressiveRegion("companions-workloads", "COMPANION WORKLOADS", tr("agents.workloadTitle", "Companion Workload"), ["is-wide", "is-wide", "is-short"]),
        makeProgressiveRegion("companions-list", "COMPANIONS", tr("menu.seats", "Companions"), ["is-wide", "is-short"])
      );
      viewEl.replaceChildren(grid);
      return;
    }
    if (!resolvedDetail && routeId === "inbox") {
      grid.append(
        makeProgressiveRegion("inbox-summary", "ACTION REQUIRED", tr("menu.inbox", "Decision Inbox"), ["is-wide", "is-short"]),
        makeProgressiveRegion("inbox-list", "PENDING DECISIONS", tr("dashboard.actions", "Action Required"), ["is-wide", "is-wide", "is-short"])
      );
      viewEl.replaceChildren(grid);
      return;
    }

    if (variant === "detail") {
      const crumb = document.createElement("div");
      crumb.className = "nerv-skeleton-crumb";
      crumb.appendChild(makeSkeletonLine("is-crumb"));
      const detailCard = document.createElement("div");
      detailCard.className = "nerv-skeleton-card is-detail";
      detailCard.appendChild(makeSkeletonLine("is-title"));
      const chips = document.createElement("div");
      chips.className = "nerv-skeleton-chips";
      for (let i = 0; i < 3; i++) {
        const pill = document.createElement("div");
        pill.className = "nerv-skeleton-line is-pill";
        chips.appendChild(pill);
      }
      detailCard.append(chips, makeSkeletonLine("is-wide"), makeSkeletonLine("is-wide"), makeSkeletonLine("is-short"), makeSkeletonLine("is-short"));
      grid.append(crumb, detailCard);
    } else if (variant === "hub") {
      const tree = makeSkeletonCard(["is-title", "is-wide", "is-short", "is-wide", "is-short", "is-wide"], "is-tree");
      const doc = makeSkeletonCard(["is-title", "is-wide", "is-wide", "is-short", "is-wide", "is-short"], "is-doc");
      grid.append(tree, doc);
    } else if (variant === "settings") {
      const tabs = document.createElement("div");
      tabs.className = "nerv-skeleton-tabs";
      for (let i = 0; i < 4; i++) tabs.appendChild(makeSkeletonLine("is-pill"));
      grid.append(
        tabs,
        makeSkeletonCard(["is-title", "is-wide", "is-short", "is-wide"]),
        makeSkeletonCard(["is-title", "is-wide", "is-short", "is-wide"])
      );
    } else if (variant === "board") {
      const bar = makeSkeletonCard(["is-title", "is-wide"], "is-bar");
      grid.append(
        bar,
        makeSkeletonCard(["is-title", "is-wide", "is-short"]),
        makeSkeletonCard(["is-title", "is-wide", "is-short"]),
        makeSkeletonCard(["is-title", "is-wide", "is-short"])
      );
    } else if (variant === "stack") {
      grid.append(
        makeSkeletonCard(["is-title", "is-wide", "is-short"]),
        makeSkeletonCard(["is-title", "is-wide", "is-short"])
      );
    } else {
      grid.append(
        makeSkeletonCard(["is-title", "is-wide", "is-short"]),
        makeSkeletonCard(["is-title", "is-wide", "is-short"])
      );
    }
    viewEl.replaceChildren(grid);
  }
  function renderViewSkeleton(viewEl, menuId, detail) {
    return renderRouteSkeleton(viewEl, menuId, detail);
  }

  function renderRouteErrorState(viewEl, err, onRetry) {
    if (!viewEl || typeof document === "undefined") return;
    const box = document.createElement("div");
    box.className = "nerv-route-error";
    box.setAttribute("role", "alert");
    const msg = document.createElement("p");
    msg.className = "nerv-route-error-msg";
    const detail = err && err.message ? String(err.message) : "";
    msg.textContent = detail || t("shell.route.loadError", "화면을 불러오는 중 오류가 발생했습니다.");
    const retryBtn = document.createElement("md-outlined-button");
    retryBtn.type = "button";
    retryBtn.className = "nerv-route-retry-btn";
    retryBtn.textContent = t("shell.retry", "다시 시도");
    retryBtn.onclick = () => { if (typeof onRetry === "function") onRetry(); };
    box.append(msg, retryBtn);
    viewEl.replaceChildren(box);
  }

  function applyStaggerEnter(viewEl) {
    if (!viewEl || isReducedMotion()) return;
    const children = Array.from(viewEl.children || []).filter(el => el && el.nodeType === 1 && !el.hidden);
    const maxItems = Math.min(children.length, 6);
    for (let i = 0; i < maxItems; i++) {
      const el = children[i];
      el.style.setProperty("--stagger-i", String(i));
      el.classList.remove("nerv-stagger-in");
      void el.offsetWidth;
      el.classList.add("nerv-stagger-in");
      raceElementEnd(el, "animationend", 260 + i * 25, panelMotionCancel$, () => {
        el.classList.remove("nerv-stagger-in");
        el.style.removeProperty("--stagger-i");
      });
    }
  }

  const lastMetricValues = new Map();
  const METRIC_POP_SELECTOR = ".rel-metric-v, .nav-badge, .cost-kpi-value, .kpi-value, [data-metric-pop]";
  function observeMetricPops(rootEl = document, animate = false) {
    if (!rootEl || typeof rootEl.querySelectorAll !== "function") return;
    const nodes = rootEl.querySelectorAll(METRIC_POP_SELECTOR);
    const counts = new Map();
    const reduced = isReducedMotion();
    for (const el of nodes) {
      if (!el || !el.isConnected) continue;
      const baseKey = el.id
        ? `id:${el.id}`
        : `${el.getAttribute("data-metric-pop") || el.className || el.tagName}`;
      const nth = counts.get(baseKey) || 0;
      counts.set(baseKey, nth + 1);
      const key = `${mountedRoute}|${baseKey}#${nth}`;
      const val = (el.textContent || "").trim();
      const prev = lastMetricValues.get(key);
      if (animate && !reduced && prev !== undefined && val !== "" && prev !== val) {
        applyTransientClass(el, "nerv-metric-pop", 420);
      }
      lastMetricValues.set(key, val);
    }
  }

  function onPageCleanup(fn) {
    if (typeof fn === "function") cleanupScope.push(fn);
  }
  function runPageCleanups() {
    panelMotionCancel$?.next();
    clearLeavingPanels();
    for (const panel of panels.values()) dispose(panel.cleanups);
    panels.clear();
    editRetry.abort();
    visitedPanels = undefined;
    mountedOutput = undefined;
    fetchingOutput = undefined;
    mountedReleases = undefined;
    mountedRoute = "";
    mountedWorkspace = "";
    lastBody = "";
    dispose(pageCleanups);
  }
  function clearPage() {
    page++;
    hideProgress();
    runPageCleanups();
    $("nerv-view").replaceChildren();
    showNotice("");
    syncOnboardingLayout();
  }
