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
  let panelPrevHeights = new Map();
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
  const activeHeightAnims = new WeakMap();
  const activeHeightElements = new Set();
  const activeLeavingItems = new Map();
  const SECTION_HEIGHT_SELECTOR = ".dash-box, [data-shell-region], .panel, md-outlined-card, details, .workload-deck, [data-smooth-height], .flow-panel, .card, .subcard, .cost-section, .cost-results, .cost-org-impact-body, .work-list, .work-viz-band, .case-detail-section, .case-detail-sidebar, .case-sidebar-card, .case-stage-timeline-panel, .case-inline-decision-card, .archived-cases-panel, .archived-case-list, .rel-card, .rel-stage-panel, .inbox-card, .inbox-drawer-body, .inbox-drawer-list, .agents-results, .hub-list, .settings-section";
  const ANIMATABLE_ITEM_SELECTOR = ".dash-row, .work-row, .kcard, .inbox-card, .inbox-drawer-card, .rel-card, .rel-milestone-row, .workload-kcard, [data-motion-item]";
  const MIN_HEIGHT_DELTA = 4;
  const SECTION_HEIGHT_EASING = "var(--nerv-ease-emphasized, cubic-bezier(0.22, 1, 0.36, 1))";

  function isHeightAnimatableSection(el) {
    if (!el || el.nodeType !== 1 || typeof el.matches !== "function") return false;
    return el.matches(SECTION_HEIGHT_SELECTOR);
  }

  function hasAnimatingHeightAncestor(el, extraSet = null) {
    let cur = el && el.parentElement;
    while (cur && cur.nodeType === 1) {
      if (activeHeightAnims.has(cur) || (extraSet && extraSet.has(cur))) return true;
      cur = cur.parentElement;
    }
    return false;
  }

  function captureSectionHeights(rootEl, targetMap) {
    if (!rootEl || !targetMap || typeof rootEl.querySelectorAll !== "function") return;
    if (isHeightAnimatableSection(rootEl) && rootEl.isConnected && typeof rootEl.getBoundingClientRect === "function") {
      const h = rootEl.getBoundingClientRect().height;
      if (h > 0) targetMap.set(rootEl, h);
    }
    for (const el of rootEl.querySelectorAll(SECTION_HEIGHT_SELECTOR)) {
      if (!el || !el.isConnected || typeof el.getBoundingClientRect !== "function") continue;
      if (el.hidden || el.hasAttribute("hidden")) continue;
      const h = el.getBoundingClientRect().height;
      if (h > 0) targetMap.set(el, h);
    }
  }

  function clearHeightAnimations() {
    for (const el of Array.from(activeHeightElements)) {
      cleanupHeightAnimation(el, false);
    }
  }

  function cleanupHeightAnimation(el, runCallback = false) {
    if (!el) return;
    activeHeightElements.delete(el);
    const state = activeHeightAnims.get(el);
    if (state) {
      if (state.timer) clearTimeout(state.timer);
      if (state.onEnd && typeof el.removeEventListener === "function") {
        el.removeEventListener("transitionend", state.onEnd);
      }
      activeHeightAnims.delete(el);
    }
    if (el.style) {
      el.style.height = "";
      el.style.overflow = "";
      el.style.transition = "";
    }
    if (el.classList) el.classList.remove("nerv-height-animating");
    if (runCallback && state && typeof state.onComplete === "function") {
      try { state.onComplete(); } catch (_) {}
    }
  }

  function animateSectionHeight(el, fromH, toH, opts = {}) {
    if (!el || el.nodeType !== 1 || !el.style) return false;
    const durationMs = Number.isFinite(opts.durationMs) ? opts.durationMs : 240;
    const onComplete = typeof opts.onComplete === "function" ? opts.onComplete : null;
    if (isReducedMotion()) {
      cleanupHeightAnimation(el, false);
      if (onComplete) {
        try { onComplete(); } catch (_) {}
      }
      return false;
    }
    if (
      !opts.allowDuringFormEdit &&
      typeof document !== "undefined" &&
      document.activeElement &&
      el.contains &&
      el.contains(document.activeElement) &&
      typeof hasActiveFormInteractionInView === "function" &&
      hasActiveFormInteractionInView()
    ) {
      cleanupHeightAnimation(el, false);
      if (onComplete) {
        try { onComplete(); } catch (_) {}
      }
      return false;
    }

    const prevAnim = activeHeightAnims.get(el);
    let startH = Number(fromH);
    if (prevAnim) {
      const liveH = typeof el.getBoundingClientRect === "function" ? el.getBoundingClientRect().height : startH;
      if (Number.isFinite(liveH) && liveH > 0) startH = liveH;
      cleanupHeightAnimation(el, false);
    }
    const endH = Number(toH);
    if (!Number.isFinite(startH) || !Number.isFinite(endH) || Math.abs(endH - startH) < MIN_HEIGHT_DELTA) {
      if (onComplete) {
        try { onComplete(); } catch (_) {}
      }
      return false;
    }

    el.classList.add("nerv-height-animating");
    el.style.transition = "none";
    el.style.overflow = "hidden";
    el.style.height = `${startH}px`;
    void el.offsetHeight;

    const finish = () => cleanupHeightAnimation(el, true);
    const onEnd = (evt) => {
      if (evt && evt.target === el && evt.propertyName && evt.propertyName !== "height") return;
      finish();
    };
    const timer = setTimeout(finish, durationMs + 80);
    activeHeightElements.add(el);
    activeHeightAnims.set(el, { timer, onEnd, onComplete, targetH: endH });
    if (typeof el.addEventListener === "function") {
      el.addEventListener("transitionend", onEnd);
    }
    el.style.transition = `height ${durationMs}ms ${SECTION_HEIGHT_EASING}`;
    el.style.height = `${endH}px`;
    return true;
  }

  function animateHeightChange(el, mutateFn, opts = {}) {
    if (!el || typeof mutateFn !== "function") {
      if (typeof mutateFn === "function") mutateFn();
      return false;
    }
    if (isReducedMotion()) {
      cleanupHeightAnimation(el, false);
      mutateFn();
      return false;
    }
    const fromH = typeof el.getBoundingClientRect === "function" ? el.getBoundingClientRect().height : 0;
    const hadAnim = activeHeightAnims.has(el);
    if (hadAnim) cleanupHeightAnimation(el, false);
    mutateFn();
    const toH = typeof el.getBoundingClientRect === "function" ? el.getBoundingClientRect().height : 0;
    if (fromH <= 0 || toH <= 0) return false;
    return animateSectionHeight(el, fromH, toH, opts);
  }

  function extractMotionItemKey(el) {
    if (!el || el.nodeType !== 1) return "";
    if (el.classList && el.classList.contains("nerv-item-leaving")) return "";
    const attrs = [
      "data-motion-key", "data-item-key", "data-work-card-key", "data-milestone-key",
      "data-case-id", "data-release-id",
      "data-decision-id", "data-drawer-decision-id", "data-seat-workload",
      "data-seat-id", "data-run-id", "data-routine-id", "data-work-id",
      "data-prog-item-id", "id"
    ];
    for (const attr of attrs) {
      const val = el.getAttribute && el.getAttribute(attr);
      if (val && String(val).trim()) return attr + ":" + String(val).trim();
    }
    const targetEl = el.querySelector && el.querySelector(".dash-target, .dash-release-title, a[href]");
    if (targetEl) {
      const href = targetEl.getAttribute && targetEl.getAttribute("href");
      const txt = (targetEl.textContent || "").trim();
      if (href || txt) return "ref:" + (href || txt) + "|" + (el.getAttribute("data-action-kind") || el.className || "");
    }
    return "";
  }

  function collectKeyedItems(root) {
    const map = new Map();
    if (!root || root.nodeType !== 1 || typeof root.querySelectorAll !== "function") return map;
    const items = root.querySelectorAll(ANIMATABLE_ITEM_SELECTOR);
    const parentCounts = new Map();
    for (const el of items) {
      if (!el || el.classList?.contains("nerv-item-leaving")) continue;
      const key = extractMotionItemKey(el);
      if (!key || map.has(key)) continue;
      const parent = el.parentElement;
      const idx = parent ? Array.prototype.indexOf.call(parent.children, el) : 0;
      const rect = typeof el.getBoundingClientRect === "function" ? el.getBoundingClientRect() : null;
      const parentTag = parent ? (parent.className || parent.tagName) : "";
      const pOrd = parentCounts.get(parentTag) || 0;
      parentCounts.set(parentTag, pOrd + 1);
      map.set(key, { el, rect, idx, parentClass: parent ? String(parent.className || "") : "" });
    }
    return map;
  }

  function cancelItemLeave(fullKey) {
    const entry = activeLeavingItems.get(fullKey);
    if (!entry) return false;
    if (entry.timer) clearTimeout(entry.timer);
    if (entry.onEnd && entry.node && typeof entry.node.removeEventListener === "function") {
      entry.node.removeEventListener("transitionend", entry.onEnd);
    }
    activeLeavingItems.delete(fullKey);
    if (entry.node && entry.node.parentNode) entry.node.remove();
    return true;
  }

  function clearLeavingItems() {
    for (const key of Array.from(activeLeavingItems.keys())) cancelItemLeave(key);
  }

  function animateItemEnter(el, opts = {}) {
    if (!el || el.nodeType !== 1 || !el.classList || isReducedMotion()) return false;
    const fallbackMs = Number.isFinite(opts.durationMs) ? opts.durationMs + 40 : 260;
    applyTransientClass(el, "nerv-item-entering", fallbackMs);
    return true;
  }

  function animateItemLeave(el, opts = {}) {
    if (!el || el.nodeType !== 1) return false;
    const onDone = typeof opts.onDone === "function" ? opts.onDone : null;
    const fullKey = opts.key ? String(opts.key) : "";
    if (isReducedMotion() || !el.isConnected) {
      if (fullKey) cancelItemLeave(fullKey);
      if (el.parentNode) el.remove();
      if (onDone) {
        try { onDone(); } catch (_) {}
      }
      return false;
    }
    if (fullKey) cancelItemLeave(fullKey);
    const rect = typeof el.getBoundingClientRect === "function" ? el.getBoundingClientRect() : null;
    const h = rect && rect.height > 0 ? rect.height : 0;
    if (h <= 0) {
      if (el.parentNode) el.remove();
      if (onDone) {
        try { onDone(); } catch (_) {}
      }
      return false;
    }
    const durationMs = Number.isFinite(opts.durationMs) ? opts.durationMs : 200;
    el.setAttribute("aria-hidden", "true");
    el.inert = true;
    el.classList.remove("nerv-item-entering");
    el.classList.add("nerv-item-leaving");
    el.style.height = `${h}px`;
    el.style.opacity = "1";
    void el.offsetHeight;

    let finished = false;
    const finish = () => {
      if (finished) return;
      finished = true;
      if (fullKey) activeLeavingItems.delete(fullKey);
      if (el.parentNode) el.remove();
      if (onDone) {
        try { onDone(); } catch (_) {}
      }
    };
    const onEnd = (evt) => {
      if (evt && evt.target === el && evt.propertyName && evt.propertyName !== "height" && evt.propertyName !== "opacity") return;
      clearTimeout(timer);
      finish();
    };
    const timer = setTimeout(finish, durationMs + 60);
    if (fullKey) activeLeavingItems.set(fullKey, { node: el, timer, onEnd });
    if (typeof el.addEventListener === "function") {
      el.addEventListener("transitionend", onEnd);
    }
    el.style.height = "0px";
    el.style.opacity = "0";
    el.style.marginTop = "0px";
    el.style.marginBottom = "0px";
    el.style.paddingTop = "0px";
    el.style.paddingBottom = "0px";
    el.style.borderTopWidth = "0px";
    el.style.borderBottomWidth = "0px";
    return true;
  }

  function reconcileKeyedItemsTransition(prevItems, nextRoot, scopeKey) {
    if (!nextRoot || nextRoot.nodeType !== 1 || isReducedMotion()) return;
    const nextItems = collectKeyedItems(nextRoot);
    // 1. Enter fade-in ONLY for newly added keys (skip existing keys so live refreshes never flicker)
    for (const [itemKey, info] of nextItems) {
      const fullKey = `${scopeKey}::${itemKey}`;
      cancelItemLeave(fullKey);
      if (prevItems && prevItems.size > 0 && !prevItems.has(itemKey)) {
        animateItemEnter(info.el);
      }
    }
    // 2. Leave fade-out for removed keys before DOM removal
    if (!prevItems || !prevItems.size) return;
    for (const [itemKey, prevInfo] of prevItems) {
      if (nextItems.has(itemKey)) continue;
      if (!prevInfo.rect || prevInfo.rect.height < 4) continue;
      const firstToken = String(prevInfo.parentClass || "").trim().split(/\s+/)[0];
      let targetContainer = null;
      if (firstToken && typeof nextRoot.querySelector === "function") {
        targetContainer = nextRoot.querySelector("." + firstToken);
      }
      if (!targetContainer) continue;
      const ghost = prevInfo.el.cloneNode(true);
      stripGhostIdentity(ghost);
      const refNode = targetContainer.children[prevInfo.idx] || null;
      targetContainer.insertBefore(ghost, refNode);
      animateItemLeave(ghost, { key: `${scopeKey}::${itemKey}`, durationMs: 200 });
    }
  }

  const NervSectionMotion = Object.freeze({
    MIN_HEIGHT_DELTA,
    animateHeight: animateSectionHeight,
    animateHeightChange,
    cleanupHeightAnimation,
    animateItemEnter,
    animateItemLeave,
    cancelItemLeave,
    isHeightAnimatableSection,
    extractMotionItemKey
  });
  if (typeof globalThis !== "undefined") globalThis.NervSectionMotion = NervSectionMotion;

  if (typeof document !== "undefined" && document.addEventListener) {
    document.addEventListener("click", evt => {
      if (evt.defaultPrevented || isReducedMotion()) return;
      const summary = evt.target && evt.target.closest ? evt.target.closest("summary") : null;
      const details = summary && summary.parentElement && summary.parentElement.tagName === "DETAILS" ? summary.parentElement : null;
      if (!details) return;
      const interactive = evt.target && evt.target.closest
        ? evt.target.closest("button, a, input, select, textarea, md-filled-button, md-outlined-button, md-text-button, md-filled-tonal-button, md-icon-button, md-switch, md-checkbox, md-filter-chip, md-assist-chip, .form-summary-actions")
        : null;
      if (interactive && summary.contains(interactive)) return;
      if (!details.open) {
        const fromH = details.getBoundingClientRect().height;
        details.classList.add("nerv-details-opening");
        requestAnimationFrame(() => {
          if (!details.isConnected || !details.open) {
            details.classList.remove("nerv-details-opening");
            return;
          }
          const toH = details.getBoundingClientRect().height;
          animateSectionHeight(details, fromH, toH, {
            durationMs: 220,
            allowDuringFormEdit: true,
            onComplete: () => details.classList.remove("nerv-details-opening")
          });
        });
      } else {
        if (activeHeightAnims.has(details)) {
          cleanupHeightAnimation(details, false);
          return;
        }
        evt.preventDefault();
        const fromH = details.getBoundingClientRect().height;
        const cs = typeof getComputedStyle === "function" ? getComputedStyle(details) : null;
        const padV = cs ? (parseFloat(cs.paddingTop) || 0) + (parseFloat(cs.paddingBottom) || 0) + (parseFloat(cs.borderTopWidth) || 0) + (parseFloat(cs.borderBottomWidth) || 0) : 0;
        const toH = summary.getBoundingClientRect().height + padV;
        animateSectionHeight(details, fromH, toH, {
          durationMs: 200,
          allowDuringFormEdit: true,
          onComplete: () => {
            details.open = false;
            details.classList.remove("nerv-details-opening");
          }
        });
      }
    }, false);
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
    const prevPrimaryEl = panel && panel.parent === parent ? primaryPanelElement(panel.nodes) : null;
    const prevSectionH = prevPrimaryEl && isHeightAnimatableSection(prevPrimaryEl) && prevPrimaryEl.isConnected && typeof prevPrimaryEl.getBoundingClientRect === "function"
      ? prevPrimaryEl.getBoundingClientRect().height
      : 0;
    const prevKeyedItems = prevPrimaryEl ? collectKeyedItems(prevPrimaryEl) : null;
    const effectivePrevKeys = (prevKeyedItems && prevKeyedItems.size > 0)
      ? prevKeyedItems
      : (panel && panel.lastKeyedItems && panel.lastKeyedItems.size > 0 ? panel.lastKeyedItems : null);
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
    const isNextLoading = Boolean(primaryEl && primaryEl.dataset && primaryEl.dataset.dashLoading === "true");
    if (prevPrimaryEl && primaryEl && effectivePrevKeys && effectivePrevKeys.size > 0 && !isNextLoading) {
      reconcileKeyedItemsTransition(effectivePrevKeys, primaryEl, String(key || ""));
    }
    if (prevSectionH > 0 && primaryEl && isHeightAnimatableSection(primaryEl) && primaryEl.isConnected && typeof primaryEl.getBoundingClientRect === "function") {
      const nextSectionH = primaryEl.getBoundingClientRect().height;
      if (nextSectionH > 0) animateSectionHeight(primaryEl, prevSectionH, nextSectionH);
    }
    if (livePanelMotion && prevWinY > 0 && typeof window !== "undefined" && Math.abs((window.scrollY || 0) - prevWinY) > 2) {
      window.scrollTo(window.scrollX || 0, prevWinY);
    }
    const nextKeyedItems = (!isNextLoading && primaryEl) ? collectKeyedItems(primaryEl) : null;
    const retainedKeyedItems = (nextKeyedItems && nextKeyedItems.size > 0)
      ? nextKeyedItems
      : (isNextLoading && panel && panel.lastKeyedItems ? panel.lastKeyedItems : null);
    panels.set(key, {parent, inputs, nodes, cleanups, lastKeyedItems: retainedKeyedItems});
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
    if (livePanelMotion && panelPrevHeights.size > 0 && !isReducedMotion()) {
      const animatedThisCommit = new Set();
      for (const [el, prevH] of panelPrevHeights) {
        if (!el || !el.isConnected || activeHeightAnims.has(el)) continue;
        if (hasAnimatingHeightAncestor(el, animatedThisCommit)) continue;
        if (typeof el.getBoundingClientRect !== "function") continue;
        const nextH = el.getBoundingClientRect().height;
        if (prevH > 0 && nextH > 0 && Math.abs(nextH - prevH) >= MIN_HEIGHT_DELTA) {
          if (animateSectionHeight(el, prevH, nextH)) {
            animatedThisCommit.add(el);
          }
        }
      }
    }
    livePanelMotion = false;
    panelPrevRects = new Map();
    panelPrevHeights = new Map();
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
    clearHeightAnimations();
    clearLeavingPanels();
    clearLeavingItems();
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
