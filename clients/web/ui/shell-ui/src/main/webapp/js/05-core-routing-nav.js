  const ONBOARDING_DISMISS_KEY = "nerv.onboarding.dismissed";
  function isOnboardingDismissed() {
    try { return localStorage.getItem(ONBOARDING_DISMISS_KEY) === "1"; } catch { return false; }
  }
  function setOnboardingDismissed(dismissed) {
    try {
      if (dismissed) localStorage.setItem(ONBOARDING_DISMISS_KEY, "1");
      else localStorage.removeItem(ONBOARDING_DISMISS_KEY);
    } catch { /* ignore storage errors */ }
  }
  function shouldRedirectToOnboarding(menuData, dismissed) {
    return Boolean(menuData?.onboarding?.needs_onboarding) && !dismissed;
  }
  function resolveLegacyProjectsRedirect(rawPath) {
    if (typeof NervExtensionRegistry !== "undefined") {
      return NervExtensionRegistry.resolveLegacyRedirect(rawPath, menus);
    }
    const clean = String(rawPath || "").split(/[?#]/)[0].replace(/\/+$/, "");
    if (!clean || (clean !== "/projects" && !clean.startsWith("/projects/"))) return "";
    if (Array.isArray(menus) && menus.some(m => m.id === "projects")) return "";
    const suffix = String(rawPath).match(/[?#].*$/)?.[0] || "";
    if (clean === "/projects") return "/releases/stages" + suffix;
    const rest = clean.slice(10);
    if (!rest || rest === "new") return "/releases/stages/new" + suffix;
    if (rest.endsWith("/edit")) {
      const stageId = rest.slice(0, -5).replace(/\/+$/, "");
      return (stageId ? ("/releases/stages/" + stageId) : "/releases/stages") + suffix;
    }
    return "/releases/stages/" + rest + suffix;
  }
  function menuPath() {
    const path = appPath();
    if (typeof NervExtensionRegistry !== "undefined") {
      return NervExtensionRegistry.matchRoute(path, menus, location.search, t);
    }
    if (path === "/work/runs" && new URLSearchParams(location.search).has("flow") && menus.some(m => m.id === "dashboard")) return {id:"dashboard", title:t("dashboard.flow","업무 흐름"), path};
    if (path === "/settings") return {id: "settings", title: t("menu.settings", "설정 및 환경 진단"), path: "/settings"};
    if (path === "/onboarding") return {id: "onboarding", title: t("menu.onboarding", "시작하기 · 온보딩"), path: "/onboarding"};
    return menus.find(m => m.path === path ||
      (m.id === "cases" && (path === "/work" || path.startsWith("/work/"))) ||
      (m.id === "seats" && (path === "/companions" || path.startsWith("/companions/") || path === "/seats" || path.startsWith("/seats/"))) ||
      (m.id === "releases" && path.startsWith("/releases/")) ||
      (m.id === "hub" && path.startsWith("/hub/")) ||
      (m.id === "projects" && path.startsWith("/projects/")));
  }
  function safeDecodeURIComponent(value) {
    try { return decodeURIComponent(value); } catch { return value; }
  }
  function detailOf(menuId, curAppPath) {
    if (typeof NervExtensionRegistry !== "undefined") {
      return NervExtensionRegistry.extractDetail(menuId, curAppPath);
    }
    if (menuId === "cases" && curAppPath.startsWith("/work/cases/")) return safeDecodeURIComponent(curAppPath.slice(12));
    if (menuId === "seats" && curAppPath.startsWith("/companions/")) return safeDecodeURIComponent(curAppPath.slice(12));
    if (menuId === "seats" && curAppPath.startsWith("/seats/")) return safeDecodeURIComponent(curAppPath.slice(7));
    if (menuId === "releases" && curAppPath.startsWith("/releases/")) return curAppPath.slice(10);
    if (menuId === "hub" && curAppPath.startsWith("/hub/")) return safeDecodeURIComponent(curAppPath.slice(5));
    if (menuId === "projects" && curAppPath.startsWith("/projects/")) return curAppPath.slice(10);
    return "";
  }
  function sanitizeTitleDetailId(raw) {
    const clean = String(raw || "").split(/[?#]/)[0].replace(/[\u0000-\u001f\u007f]/g, "").replace(/^\/+|\/+$/g, "").trim();
    if (!clean || clean.length > 80 || /\s/.test(clean)) return "";
    if (/(?:^|[_-])(token|secret|apikey|api_key|bearer)(?:$|[_-])/i.test(clean)) return "";
    if (/^(?:eyJ[A-Za-z0-9_-]+\.|(?:ghp|gho|ghu|ghs|ghr|glpat|sk|xox[baprs])[-_])/i.test(clean)) return "";
    return clean;
  }
  function publicTitleDetailId(menuId, curAppPath, detail) {
    if (typeof NervExtensionRegistry !== "undefined") {
      return NervExtensionRegistry.extractTitleDetail(menuId, curAppPath, detail, sanitizeTitleDetailId);
    }
    return sanitizeTitleDetailId(detail);
  }
  function titleMenuLabel(menu, curAppPath) {
    if (!menu) return "";
    if (typeof NervExtensionRegistry !== "undefined") {
      return NervExtensionRegistry.resolveTitleLabel(menu, curAppPath, t);
    }
    return t("menu." + menu.id, menu.title || menu.id);
  }
  function formatDocumentTitle(state = {}) {
    const demo = state.isDemo !== undefined ? Boolean(state.isDemo) : isDemoConsole();
    const demoWord = demo ? t("shell.title.demo", "데모") : "";
    const product = demoWord ? ("NERV " + demoWord) : "NERV";
    if (state.signedOut || (!state.section && !state.menu)) {
      const sub = t("shell.brand.subtitle", "운영 콘솔");
      return "NERV - " + sub + (demoWord ? (" " + demoWord) : "");
    }
    if (state.section) return state.section + " · " + product;
    const path = state.path || appPath();
    const menuLabel = titleMenuLabel(state.menu, path);
    const id = publicTitleDetailId(state.menu.id, path, state.detail !== undefined ? state.detail : detailOf(state.menu.id, path));
    const parts = [];
    if (id) parts.push(id);
    if (menuLabel) parts.push(menuLabel);
    parts.push(product);
    return parts.join(" · ");
  }
  function syncDocumentTitle(state = {}) {
    const next = formatDocumentTitle(state);
    if (next && document.title !== next) document.title = next;
    return next;
  }
  function makeRailIconSlot(slotName, viewBox, pathD) {
    const wrap = document.createElement("span");
    wrap.setAttribute("slot", slotName);
    wrap.className = "icwrap";
    const svg = document.createElementNS("http://www.w3.org/2000/svg", "svg");
    svg.setAttribute("viewBox", viewBox);
    svg.setAttribute("preserveAspectRatio", "xMidYMid meet");
    svg.setAttribute("aria-hidden", "true");
    svg.setAttribute("class", "nav-icon fa-icon");
    const p = document.createElementNS("http://www.w3.org/2000/svg", "path");
    p.setAttribute("fill", "currentColor");
    p.setAttribute("d", pathD);
    svg.append(p);
    wrap.append(svg);
    return wrap;
  }
  let nodeAdmin = false;
  let activeWorkspaceName = "";

  function computeSettingsRailState(isNodeAdmin, wsId, currentId) {
    const hasWorkspace = Boolean(wsId);
    return {
      showSettings: true,
      settingsActive: Boolean(currentId === "settings"),
      settingsScope: hasWorkspace ? "workspace" : "node"
    };
  }

  function syncScopeContextBadge() {
    const currentId = typeof menuPath === "function" ? menuPath()?.id : "";
    const railState = computeSettingsRailState(nodeAdmin, workspaceID, currentId);
    const settingsEl = $("open-settings");
    if (settingsEl) {
      settingsEl.hidden = !railState.showSettings;
      settingsEl.fullWidthIndicator = true;
      settingsEl.dataset.scope = railState.settingsScope;
      const shortLabel = t("menu.settings.short", "설정");
      const fullLabel = railState.settingsScope === "workspace"
        ? t("menu.workspaceSettings", "워크스페이스 설정 및 자원")
        : t("menu.settings", "설정 및 진단");
      settingsEl.setAttribute("label", shortLabel);
      if ("label" in settingsEl) settingsEl.label = shortLabel;
      settingsEl.title = fullLabel;
      settingsEl.setAttribute("aria-label", fullLabel);
      const subEl = settingsEl.querySelector('[slot="supporting-text"]');
      if (subEl) subEl.textContent = fullLabel;
    }
  }

  function makeTabIconSvg(spec) {
    const svg = document.createElementNS("http://www.w3.org/2000/svg", "svg");
    svg.setAttribute("slot", "icon");
    svg.setAttribute("class", "fa-icon");
    svg.setAttribute("viewBox", spec[0]);
    svg.setAttribute("preserveAspectRatio", "xMidYMid meet");
    svg.setAttribute("aria-hidden", "true");
    const p = document.createElementNS("http://www.w3.org/2000/svg", "path");
    p.setAttribute("fill", "currentColor");
    p.setAttribute("d", spec[1]);
    svg.append(p);
    return svg;
  }

  // CASE-NERV-1276: Declarative subtab renderer driven by NervExtensionRegistry.resolveSubtabs.
  function drawCompanionSubtabs(currentId) {
    const bar = $("companion-subtabs");
    if (!bar) return;
    const tabs = typeof NervExtensionRegistry !== "undefined"
      ? NervExtensionRegistry.resolveSubtabs(currentId, menus, t)
      : [];
    if (tabs.length <= 1) {
      bar.hidden = true;
      bar.dataset.tabsSig = "";
      return;
    }
    bar.hidden = false;
    bar._nervSubtabPaths = new Map(tabs.map(tab => [tab.id, tab.path]));
    if (!bar._nervTabBound) {
      bar._nervTabBound = true;
      bar.addEventListener("change", () => {
        if (bar._nervSyncing) return;
        const active = bar.activeTab;
        const tabId = active && active.dataset ? active.dataset.companionTab : "";
        const targetPath = bar._nervSubtabPaths?.get(tabId) || "";
        if (targetPath && (tabId !== menuPath()?.id || appPath() !== targetPath)) {
          go(targetPath);
        }
      });
    }
    const sig = tabs.map(tab => tab.id + ":" + tab.label).join("|");
    if (bar.dataset.tabsSig !== sig) {
      bar.dataset.tabsSig = sig;
      bar.replaceChildren();
      for (const tab of tabs) {
        const el = document.createElement("md-primary-tab");
        el.setAttribute("inline-icon", "");
        el.className = "companion-subtab";
        el.dataset.companionTab = tab.id;
        if (tab.icon) el.append(makeTabIconSvg(tab.icon));
        el.append(document.createTextNode(tab.label));
        el.addEventListener("click", () => {
          if (tab.id === menuPath()?.id && appPath() !== tab.path) go(tab.path);
        });
        bar.append(el);
      }
    }
    const tabEls = Array.from(bar.querySelectorAll("md-primary-tab[data-companion-tab]"));
    let activeIdx = 0;
    tabEls.forEach((el, idx) => {
      const isAct = el.dataset.companionTab === currentId;
      if (isAct) activeIdx = idx;
      el.classList.toggle("is-active", isAct);
      if (isAct) {
        el.setAttribute("active", "");
        el.setAttribute("aria-current", "page");
      } else {
        el.removeAttribute("active");
        el.removeAttribute("aria-current");
      }
    });
    bar._nervSyncing = true;
    try {
      bar.activeTabIndex = activeIdx;
    } finally {
      bar._nervSyncing = false;
    }
  }

  function syncRegisteredDrawers(effectiveMenus) {
    if (typeof NervExtensionRegistry === "undefined") return;
    const drawers = NervExtensionRegistry.resolveDrawers();
    for (const drawer of drawers) {
      if (typeof drawer.sync === "function") {
        try {
          const ctx = typeof createShellPluginContext === "function" ? createShellPluginContext(drawer.pluginId) : null;
          drawer.sync({ menus: effectiveMenus, zone, ctx });
        } catch (_) { /* isolate drawer plugin errors */ }
      }
    }
  }

  function drawMenu() {
    const railNav = $("railNav"), railBar = $("railBar");
    if (!railNav) return;
    const toolbarEl = document.querySelector("header.toolbar");
    if (toolbarEl) toolbarEl.classList.toggle("is-open-zone", zone === "open");
    const currentId = menuPath()?.id;
    const railActiveId = typeof NervExtensionRegistry !== "undefined"
      ? NervExtensionRegistry.resolveRailParent(currentId)
      : currentId;
    const effectiveMenus = typeof NervExtensionRegistry !== "undefined"
      ? NervExtensionRegistry.resolveMenus(menus)
      : menus;
    const railMenus = effectiveMenus.filter(m =>
      typeof NervExtensionRegistry === "undefined" || NervExtensionRegistry.isRailVisible(m.id)
    );
    drawCompanionSubtabs(currentId);
    syncScopeContextBadge();
    const layout = JSON.stringify([lang, zone, railActiveId, currentId, workspaceID, nodeAdmin, railMenus.map(m => [m.id, m.path, m.title])]);
    syncRegisteredDrawers(effectiveMenus);
    if (layout === menuLayout) {
      const reduced = Boolean(window.matchMedia && window.matchMedia("(prefers-reduced-motion: reduce)").matches);
      railMenus.forEach((menu, idx) => {
        const badge = menu.badge > 99 ? "99+" : String(menu.badge || "");
        for (const item of [railNav.children[idx], railBar?.children[idx]]) {
          const prevBadge = item ? String(item.badgeValue || "") : "";
          const badgeChanged = Boolean(item && prevBadge !== badge);
          if (badgeChanged) item.badgeValue = badge;
          if (item && Boolean(item.showBadge) !== (menu.badge > 0)) item.showBadge = menu.badge > 0;
          if (badgeChanged && menu.badge > 0 && !reduced && item.classList) {
            item.classList.remove("nerv-badge-pop");
            void item.offsetWidth;
            item.classList.add("nerv-badge-pop");
            setTimeout(() => item.classList.remove("nerv-badge-pop"), 240);
          }
        }
      });
      return;
    }
    menuLayout = layout;
    railNav.replaceChildren();
    railBar?.replaceChildren();
    railNav.fullWidthIndicator = true;
    const logoutEl = $("logout");
    if (logoutEl) logoutEl.fullWidthIndicator = true;
    const railState = computeSettingsRailState(nodeAdmin, workspaceID, currentId);
    const settingsEl = $("open-settings");
    if (settingsEl) {
      settingsEl.hidden = !railState.showSettings;
      settingsEl.fullWidthIndicator = true;
      settingsEl.active = railState.settingsActive;
      if (railState.settingsActive) settingsEl.setAttribute("selected", "");
      else settingsEl.removeAttribute("selected");
    }
    const mobileSettingsBtn = $("mobile-settings");
    if (mobileSettingsBtn) mobileSettingsBtn.dataset.active = currentId === "settings" ? "true" : "false";
    let activeIdx = -1;
    const syncActive = () => {
      railNav.activeIndex = activeIdx;
      if (railBar) railBar.activeIndex = activeIdx;
    };
    const railGroupForMenu = id => {
      if (typeof NervExtensionRegistry !== "undefined") {
        return NervExtensionRegistry.railGroupForMenu(id);
      }
      if (id === "dashboard" || id === "inbox" || id === "cases" || id === "releases" || id === "hub") return "workflow";
      if (id === "seats" || id === "agents" || id === "cost") return "organization";
      return "scope";
    };
    const railGroupLabel = group => {
      if (group === "workflow") return t("shell.railGroup.workflow", "운영 흐름");
      if (group === "organization") return t("shell.railGroup.organization", "조직 · 활동");
      return t("shell.railGroup.scope", "범위 · 인프라");
    };
    let prevRailGroup = "";
    railMenus.forEach((menu, idx) => {
      const isCurrent = menu.id === railActiveId;
      if (isCurrent) activeIdx = idx;
      const group = railGroupForMenu(menu.id);
      const fullTitle = t("menu." + menu.id, menu.title);
      const shortTitle = menu.shortTitle || t("menu." + menu.id + ".short", fullTitle);
      const subTitle = menu.subTitle || t("menu." + menu.id + ".sub", fullTitle);
      const a = document.createElement("md-navigation-rail-item");
      a.className = "dest";
      a.dataset.guideMenu = menu.id;
      a.dataset.railGroup = group;
      if (prevRailGroup && prevRailGroup !== group) {
        a.classList.add("rail-group-start");
        a.dataset.railGroupLabel = railGroupLabel(group);
      } else if (idx === 0) {
        a.classList.add("rail-group-first");
        a.dataset.railGroupLabel = railGroupLabel(group);
      }
      prevRailGroup = group;
      a.href = BASE + menu.path; a.setAttribute("href", a.href);
      a.label = shortTitle; a.setAttribute("label", shortTitle);
      a.fullWidthIndicator = true;
      a.title = fullTitle;
      const icons = typeof NervExtensionRegistry !== "undefined"
        ? NervExtensionRegistry.iconForMenu(menu.id, MENU_ICONS)
        : MENU_ICONS[menu.id];
      if (icons) {
        a.append(makeRailIconSlot("inactive-icon", icons[0], icons[1]));
        a.append(makeRailIconSlot("active-icon", icons[0], icons[2]));
      }
      const sub = document.createElement("span");
      sub.slot = "supporting-text"; sub.className = "sub";
      sub.textContent = fullTitle + " / " + subTitle;
      a.append(sub);
      if (isCurrent) {
        a.active = true;
        a.setAttribute("selected", "");
      }
      if (menu.badge > 0) {
        const cap = menu.badge > 99 ? "99+" : String(menu.badge);
        a.badgeValue = cap; a.showBadge = true;
      }
      a.addEventListener("click", e => {
        if (e.metaKey || e.ctrlKey || e.shiftKey || e.altKey || e.button !== 0) {
          syncActive();
          return;
        }
        e.preventDefault();
        window.__nervRail?.close?.();
        go(menu.path);
      });
      railNav.append(a);

      if (railBar) {
        const tab = document.createElement("md-navigation-tab");
        tab.className = "dest";
        tab.dataset.guideMenu = menu.id;
        tab.dataset.href = a.href;
        tab.label = shortTitle; tab.setAttribute("label", shortTitle);
        tab.title = fullTitle;
        if (icons) {
          tab.append(makeRailIconSlot("inactive-icon", icons[0], icons[1]));
          tab.append(makeRailIconSlot("active-icon", icons[0], icons[2]));
        }
        if (isCurrent) {
          tab.active = true;
          tab.setAttribute("selected", "");
        }
        if (menu.badge > 0) {
          const cap = menu.badge > 99 ? "99+" : String(menu.badge);
          tab.badgeValue = cap; tab.showBadge = true;
        }
        tab.addEventListener("click", e => {
          if (e.metaKey || e.ctrlKey || e.shiftKey) {
            e.stopPropagation();
            window.open(tab.dataset.href, "_blank");
            syncActive();
            return;
          }
          go(menu.path);
        });
        tab.addEventListener("auxclick", e => {
          if (e.button !== 1) return;
          e.preventDefault();
          window.open(tab.dataset.href, "_blank");
        });
        railBar.append(tab);
      }
    });
    syncActive();
    window.__nervRail?.syncExpanded?.();
  }
  if (typeof NervExtensionRegistry !== "undefined") {
    NervExtensionRegistry.subscribe(ev => {
      if (ev && (ev.type === "unregister" || (ev.type === "toggle" && ev.enabled === false))) {
        const ctx = typeof createShellPluginContext === "function" ? createShellPluginContext(ev.id) : null;
        NervExtensionRegistry.invokeDeactivate(ev.id, ctx);
        if (mountedOutput?.menu === ev.id) mountedOutput = undefined;
      }
      menuLayout = "";
      if (typeof zone === "string" && zone) {
        drawMenu();
        const showingFallback = Boolean(document.querySelector("#nerv-view .plugin-disabled-fallback"));
        if (lastMenuId === "dashboard" || !menuPath() || showingFallback) {
          render({ silent: true, refreshing: true });
        }
      }
    });
  }
  const WS_STORAGE_KEY = "nerv.workspace";
  function urlWorkspaceID() {
    try { return String(new URLSearchParams(location.search).get("ws") || "").trim(); } catch { return ""; }
  }
  function savedWorkspaceID() {
    try { return String(localStorage.getItem(WS_STORAGE_KEY) || "").trim(); } catch { return ""; }
  }
  function saveWorkspaceID(id) {
    try {
      if (id) localStorage.setItem(WS_STORAGE_KEY, id);
      else localStorage.removeItem(WS_STORAGE_KEY);
    } catch {}
  }
  function canonicalizeAppPath(path) {
    if (typeof NervExtensionRegistry !== "undefined") {
      return NervExtensionRegistry.canonicalizePath(path);
    }
    return typeof canonicalWorkPath === "function" ? canonicalWorkPath(path) : String(path || "");
  }
  function buildAppURL(path, ws = workspaceID) {
    const raw = typeof canonicalizeAppPath === "function" ? canonicalizeAppPath(String(path || "/")) : canonicalWorkPath(String(path || "/"));
    const hashIdx = raw.indexOf("#");
    const hash = hashIdx >= 0 ? raw.slice(hashIdx) : "";
    const withoutHash = hashIdx >= 0 ? raw.slice(0, hashIdx) : raw;
    const qIdx = withoutHash.indexOf("?");
    const pathname = qIdx >= 0 ? withoutHash.slice(0, qIdx) : withoutHash;
    const params = new URLSearchParams(qIdx >= 0 ? withoutHash.slice(qIdx + 1) : "");
    if (ws) params.set("ws", ws);
    else params.delete("ws");
    const qs = params.toString();
    return BASE + pathname + (qs ? "?" + qs : "") + hash;
  }
  function entityKindForId(rawId) {
    if (typeof NervExtensionRegistry !== "undefined") {
      return NervExtensionRegistry.resolveEntityKind(rawId);
    }
    const id = String(rawId || "").trim();
    if (/^CASE-[A-Za-z0-9._-]+$/.test(id)) return "case";
    if (/^REL-[A-Za-z0-9._-]+$/.test(id)) return "release";
    if (/^RRUN-[A-Za-z0-9._-]+$/.test(id)) return "run";
    return "";
  }
  function entityRouteForId(rawId) {
    if (typeof NervExtensionRegistry !== "undefined") {
      return NervExtensionRegistry.resolveEntityRoute(rawId);
    }
    const id = String(rawId || "").trim();
    const kind = entityKindForId(id);
    if (kind === "case") return "/work/cases/" + encodeURIComponent(id);
    if (kind === "release") return "/releases/" + encodeURIComponent(id);
    if (kind === "run") return "/work/runs/" + encodeURIComponent(id);
    return "";
  }
  function createEntityLink(rawId, opts = {}) {
    const id = String(rawId || "").trim();
    const label = opts.label != null && String(opts.label).trim() ? String(opts.label).trim() : id;
    const route = entityRouteForId(id);
    if (!route) {
      const span = document.createElement("span");
      if (opts.className) span.className = opts.className;
      span.textContent = label;
      return span;
    }
    const a = document.createElement("a");
    a.className = "nerv-entity-link" + (opts.className ? " " + opts.className : "");
    a.href = buildAppURL(route);
    a.textContent = label;
    a.dataset.entityId = id;
    a.dataset.entityKind = entityKindForId(id);
    if (opts.title) a.title = opts.title;
    a.addEventListener("mousedown", e => e.stopPropagation());
    a.addEventListener("click", e => {
      e.stopPropagation();
      if (e.button || e.ctrlKey || e.metaKey || e.shiftKey || e.altKey) return;
      e.preventDefault();
      go(route);
    });
    return a;
  }
  function appendLinkifiedEntityText(parent, rawText, opts = {}) {
    if (!parent || rawText == null) return;
    const text = String(rawText);
    if (!text) return;
    const insideAnchor = typeof parent.closest === "function" && Boolean(parent.closest("a"));
    if (insideAnchor) {
      parent.append(document.createTextNode(text));
      return;
    }
    const re = typeof NervExtensionRegistry !== "undefined"
      ? NervExtensionRegistry.resolveEntityTokenRegex()
      : /(CASE-[A-Za-z0-9._-]+|REL-[A-Za-z0-9._-]+|RRUN-[A-Za-z0-9._-]+)/g;
    if (!re) {
      parent.append(document.createTextNode(text));
      return;
    }
    let cursor = 0;
    let match;
    while ((match = re.exec(text)) !== null) {
      const idx = match.index;
      const prev = idx > 0 ? text[idx - 1] : "";
      if (prev && /[A-Za-z0-9_./-]/.test(prev)) continue;
      let token = match[1];
      while (token.length > 0 && /[._-]$/.test(token)) token = token.slice(0, -1);
      if (!entityRouteForId(token)) continue;
      if (idx > cursor) parent.append(document.createTextNode(text.slice(cursor, idx)));
      parent.append(createEntityLink(token, opts));
      cursor = idx + token.length;
    }
    if (cursor < text.length) parent.append(document.createTextNode(text.slice(cursor)));
  }
  function syncWorkspaceURL(replace = true, targetPath = null) {
    const pathname = targetPath != null ? targetPath : appPath();
    const params = new URLSearchParams(targetPath != null ? "" : location.search);
    if (workspaceID) params.set("ws", workspaceID);
    else params.delete("ws");
    const qs = params.toString();
    const next = BASE + pathname + (qs ? "?" + qs : "") + (targetPath != null ? "" : location.hash);
    const cur = location.pathname + location.search + location.hash;
    if (next !== cur) {
      if (replace) history.replaceState(null, "", next);
      else history.pushState(null, "", next);
    }
  }
  let dockGuideExecuting = false;
  let dockGuideSeq = 0;
  let dockFilledPath = "";
  const dockTabId = (typeof crypto !== "undefined" && typeof crypto.randomUUID === "function")
    ? crypto.randomUUID()
    : ("tab_" + Date.now() + "_" + Math.random().toString(36).slice(2, 8));
  let dockActiveGuideKey = "";
  let dockLastGuideAnchor = "";
  const dockGuideChannel = (typeof BroadcastChannel === "function") ? new BroadcastChannel("nerv-ui-guide") : null;
  if (dockGuideChannel) {
    dockGuideChannel.onmessage = (evt) => {
      const m = evt && evt.data;
      if (!m || m.tabId === dockTabId) return;
      if (m.type === "guide_claim" && m.key) {
        if (typeof recordDockGuideKey === "function") recordDockGuideKey(m.key);
        if (dockActiveGuideKey === m.key) {
          if (typeof cancelActiveGuide === "function") cancelActiveGuide("broadcast_claim");
          else if (typeof hideGuideOverlay === "function") {
            dockGuideSeq++;
            hideGuideOverlay();
          }
          dockActiveGuideKey = "";
        }
      } else if (m.type === "guide_submitted") {
        if (m.key && typeof recordDockGuideKey === "function") recordDockGuideKey(m.key);
        if (!m.key || dockActiveGuideKey === m.key) {
          if (typeof cancelActiveGuide === "function") cancelActiveGuide("broadcast_submitted");
          else if (typeof hideGuideOverlay === "function") {
            dockGuideSeq++;
            hideGuideOverlay();
          }
        }
        if (!m.key || dockActiveGuideKey === m.key) dockActiveGuideKey = "";
        if (!m.path || dockFilledPath === m.path) dockFilledPath = "";
      }
    };
  }
  const executedDockGuideKeys = new Set();
  const executedDockGuideCounts = new Map();
  let dockGuideLiveChain = Promise.resolve();
  function provisionModeForPath(rawPath) {
    const p = String(rawPath || "").split(/[?#]/)[0].replace(/\/+$/, "") || "/";
    if (p === "/workspaces/new") return "workspace";
    if (p === "/setup") return "initial";
    return "";
  }
  function syncOnboardingLayout(rawPath = appPath()) {
    const p = String(rawPath || "").split(/[?#]/)[0].replace(/\/+$/, "") || "/";
    const overlay = typeof $ === "function" ? $("nerv-provision-overlay") : null;
    const isInitialSetup = p === "/setup" || Boolean(overlay && overlay.dataset?.mode === "initial");
    const isOnboarding = p === "/onboarding" || isInitialSetup;
    if (typeof document !== "undefined" && document.body && document.body.classList) {
      document.body.classList.toggle("is-onboarding-view", isOnboarding);
      document.body.classList.toggle("provision-open", Boolean(overlay));
    }
    if (isOnboarding) window.__nervRail?.close?.();
    return isOnboarding;
  }
  function syncProvisionRoute(rawPath = appPath()) {
    const mode = provisionModeForPath(rawPath);
    const existing = $("nerv-provision-overlay");
    if (mode) {
      const rawStr = String(rawPath || "");
      const qIdx = rawStr.indexOf("?");
      const search = qIdx >= 0 ? rawStr.slice(qIdx) : (typeof location !== "undefined" ? (location.search || "") : "");
      if (existing && existing.dataset.mode === mode && existing.dataset.search === search) {
        syncOnboardingLayout(rawPath);
        return true;
      }
      if (typeof openProvisioningModal === "function") {
        const launch = () => {
          openProvisioningModal(mode, {fromRoute: true, search});
          syncOnboardingLayout(rawPath);
        };
        if (typeof NervPackageLoader !== "undefined") {
          NervPackageLoader.ensureFeaturePackage("onboarding").then(launch, launch);
        } else {
          launch();
        }
        return true;
      }
      syncOnboardingLayout(rawPath);
      return false;
    }
    if (existing && existing.dataset.mode === "workspace") {
      if (typeof hideGuideOverlay === "function") hideGuideOverlay();
      if (typeof deactivateSetupDockBridge === "function") deactivateSetupDockBridge();
      existing.remove();
    }
    syncOnboardingLayout(rawPath);
    return false;
  }
  // CASE-NERV-476 / CASE-NERV-496 / CASE-NERV-520: Generalized DOM-context Dirty Form Guard
  // (compares live editable control values against captured baseline snapshots instead of a sticky boolean flag).
  let dirtyBaselineMap = new WeakMap();
  const dirtyTrackedEls = new Set();
  const dirtyTouchedEls = new Set();
  const DIRTY_FORM_CONTAINER_SELECTOR = [
    "form",
    "[data-dirty-guard='true']",
    ".form-panel",
    ".form-grid",
    ".user-form-grid",
    ".proj-form-card",
    ".proj-form-grid",
    ".new-case-panel",
    ".new-release-panel",
    ".new-seat-panel",
    ".seat-switch-box",
    "#routine-editor-form",
    "#proj-form",
    "#workspace-form",
    "#case-release-options-box"
  ].join(", ");
  const DIRTY_FORM_IGNORE_SELECTOR = [
    "[data-dirty-ignore]",
    "[data-dirty-ignore='true']",
    ".prefs-panel",
    ".archive-search-field",
    ".archived-cases-panel",
    ".archived-releases-panel",
    ".hub-search",
    ".agents-filter-bar",
    ".cost-filter-bar",
    ".issue-filter-bar",
    ".issue-triage-toolbar",
    "#lang",
    "#theme",
    "#scanline",
    "#dock"
  ].join(", ");
  const DIRTY_FORM_INPUT_SELECTOR = "input, textarea, select, md-outlined-text-field, md-filled-text-field, md-outlined-select, md-checkbox, md-switch";
  function isFilterOrSearchInput(el) {
    if (!el || el.nodeType !== 1) return false;
    if (el.type === "search") return true;
    const id = String(el.id || "");
    if (/search|filter/i.test(id)) return true;
    if (el.closest && el.closest(DIRTY_FORM_IGNORE_SELECTOR)) return true;
    return false;
  }
  function isDirtyGuardTarget(el) {
    if (!el || el.nodeType !== 1) return false;
    if (!el.closest || !el.closest("#nerv-view")) return false;
    if (isFilterOrSearchInput(el)) return false;
    if (!el.matches || !el.matches(DIRTY_FORM_INPUT_SELECTOR)) return false;
    return Boolean(el.closest(DIRTY_FORM_CONTAINER_SELECTOR));
  }
  function readControlValue(el) {
    if (!el) return "";
    const tag = String(el.tagName || "").toUpperCase();
    if (tag === "MD-SWITCH") {
      return String(Boolean("selected" in el ? el.selected : (el.hasAttribute && el.hasAttribute("selected"))));
    }
    if (tag === "MD-CHECKBOX" || (tag === "INPUT" && (el.type === "checkbox" || el.type === "radio"))) {
      return String(Boolean("checked" in el ? el.checked : (el.hasAttribute && el.hasAttribute("checked"))));
    }
    if (tag === "MD-OUTLINED-SELECT" || tag === "MD-FILLED-SELECT") {
      const val = el.value == null ? "" : String(el.value);
      if (val !== "") return val;
      if (typeof el.querySelector === "function") {
        const selOpt = el.querySelector("md-select-option[selected]");
        if (selOpt) {
          const optVal = selOpt.value != null && selOpt.value !== ""
            ? selOpt.value
            : (typeof selOpt.getAttribute === "function" ? selOpt.getAttribute("value") : "");
          if (optVal != null) return String(optVal);
        }
      }
      return "";
    }
    return String(el.value == null ? "" : el.value);
  }
  function isControlVisibleForDirty(el) {
    if (!el || el.isConnected === false) return false;
    if (el.closest && el.closest("[hidden]") && !el.closest("details[data-seat-editor]")) return false;
    const det = el.closest ? el.closest("details") : null;
    if (det && det.open === false) return false;
    return true;
  }
  function captureControlBaseline(el, force = false) {
    if (!isDirtyGuardTarget(el)) return;
    if (force || !dirtyBaselineMap.has(el)) {
      dirtyBaselineMap.set(el, readControlValue(el));
      dirtyTrackedEls.add(el);
    }
  }
  function captureFormBaselines(rootEl = null, force = false) {
    const scope = rootEl || (typeof document !== "undefined" ? (document.getElementById ? document.getElementById("nerv-view") : null) : null);
    if (!scope || typeof scope.querySelectorAll !== "function") return;
    const controls = scope.querySelectorAll(DIRTY_FORM_INPUT_SELECTOR);
    for (const el of controls) captureControlBaseline(el, force);
  }
  function hasActiveDirtyForm() {
    let dirty = false;
    for (const el of Array.from(dirtyTouchedEls)) {
      if (!el || el.isConnected === false) {
        dirtyTouchedEls.delete(el);
        dirtyTrackedEls.delete(el);
        continue;
      }
      if (!isDirtyGuardTarget(el) || !isControlVisibleForDirty(el)) continue;
      if (!dirtyBaselineMap.has(el)) continue;
      if (readControlValue(el) !== dirtyBaselineMap.get(el)) {
        dirty = true;
        break;
      }
    }
    return dirty;
  }
  function syncDirtyBodyClass() {
    const dirty = hasActiveDirtyForm();
    if (typeof document !== "undefined" && document.body) {
      document.body.classList.toggle("has-dirty-form", dirty);
    }
    if (typeof emitContextState === "function") emitContextState({dirty});
    return dirty;
  }
  function resetFormDirtyBaseline(rootEl = null) {
    for (const el of Array.from(dirtyTrackedEls)) {
      if (!el || el.isConnected === false) {
        dirtyTrackedEls.delete(el);
        dirtyTouchedEls.delete(el);
        continue;
      }
      if (rootEl && typeof rootEl.contains === "function" && rootEl !== el && !rootEl.contains(el)) continue;
      dirtyBaselineMap.set(el, readControlValue(el));
      dirtyTouchedEls.delete(el);
    }
    for (const el of Array.from(dirtyTouchedEls)) {
      if (!el || el.isConnected === false) {
        dirtyTouchedEls.delete(el);
        continue;
      }
      if (rootEl && typeof rootEl.contains === "function" && rootEl !== el && !rootEl.contains(el)) continue;
      dirtyBaselineMap.set(el, readControlValue(el));
      dirtyTouchedEls.delete(el);
    }
    captureFormBaselines(rootEl, true);
    syncDirtyBodyClass();
  }
  function clearFormDirty() { resetFormDirtyBaseline(null); }
  if (typeof document !== "undefined" && document.addEventListener) {
    const resolveDirtyFocusTarget = raw => {
      if (!raw || raw.nodeType !== 1) return null;
      if (isDirtyGuardTarget(raw)) return raw;
      const lbl = typeof raw.closest === "function" ? raw.closest("label") : null;
      if (lbl) {
        if (lbl.control && isDirtyGuardTarget(lbl.control)) return lbl.control;
        if (typeof lbl.querySelector === "function") {
          const inner = lbl.querySelector(DIRTY_FORM_INPUT_SELECTOR);
          if (inner && isDirtyGuardTarget(inner)) return inner;
        }
      }
      return null;
    };
    const onFormFocus = evt => {
      if (evt && evt.isTrusted === false) return;
      const target = resolveDirtyFocusTarget(evt && evt.target);
      if (!target) return;
      captureControlBaseline(target, false);
      dirtyTouchedEls.add(target);
    };
    const onFormEdit = evt => {
      const target = evt && evt.target;
      if (!isDirtyGuardTarget(target)) return;
      if (evt && evt.isTrusted === false) {
        if (dirtyTouchedEls.has(target)) syncDirtyBodyClass();
        return;
      }
      if (!dirtyBaselineMap.has(target)) {
        const tag = String(target.tagName || "").toUpperCase();
        if (tag === "MD-SWITCH") {
          dirtyBaselineMap.set(target, String(Boolean(target.hasAttribute && target.hasAttribute("selected"))));
        } else if (tag === "MD-CHECKBOX" || (tag === "INPUT" && (target.type === "checkbox" || target.type === "radio"))) {
          dirtyBaselineMap.set(target, String(Boolean("defaultChecked" in target ? target.defaultChecked : (target.hasAttribute && target.hasAttribute("checked")))));
        } else {
          const fallback = "defaultValue" in target ? target.defaultValue : (target.getAttribute ? target.getAttribute("value") : "");
          dirtyBaselineMap.set(target, String(fallback == null ? "" : fallback));
        }
        dirtyTrackedEls.add(target);
      }
      dirtyTouchedEls.add(target);
      syncDirtyBodyClass();
    };
    document.addEventListener("focusin", onFormFocus, true);
    document.addEventListener("pointerdown", onFormFocus, true);
    document.addEventListener("input", onFormEdit, true);
    document.addEventListener("change", onFormEdit, true);
    document.addEventListener("reset", evt => {
      const target = evt && evt.target;
      if (!target || !target.closest || !target.closest("#nerv-view")) return;
      queueMicrotask(() => resetFormDirtyBaseline(target));
    }, true);
    document.addEventListener("toggle", evt => {
      const target = evt && evt.target;
      if (!target || target.tagName !== "DETAILS") return;
      if (target.open) captureFormBaselines(target, false);
      syncDirtyBodyClass();
    }, true);
  }
  if (typeof window !== "undefined" && window.addEventListener) {
    window.addEventListener("beforeunload", evt => {
      if (!hasActiveDirtyForm()) return;
      evt.preventDefault();
      evt.returnValue = "";
    });
  }

  // CASE-NERV-476: Track last clicked action button inside #nerv-view to apply .is-busy + disabled while in flight
  let lastClickedActionBtn = null;
  let lastClickedActionAt = 0;
  if (typeof document !== "undefined" && document.addEventListener) {
    document.addEventListener("click", evt => {
      const btn = evt && evt.target && evt.target.closest
        ? evt.target.closest("#nerv-view md-filled-button, #nerv-view md-outlined-button, #nerv-view md-filled-tonal-button, #nerv-view button.btn")
        : null;
      if (btn) {
        lastClickedActionBtn = btn;
        lastClickedActionAt = Date.now();
      }
    }, true);
  }

  // CASE-NERV-552: Prevent vertical-dominant wheel/trackpad scrolling inside a scrollable
  // kanban .lane-body from leaking horizontal deltaX into the parent .lanes scroller.
  function handleKanbanLaneWheel(evt) {
    if (!evt || evt.ctrlKey || evt.metaKey || evt.shiftKey) return false;
    const target = evt.target;
    const laneBody = target && typeof target.closest === "function" ? target.closest(".lane-body") : null;
    if (!laneBody) return false;
    const lanes = typeof laneBody.closest === "function" ? laneBody.closest(".lanes") : null;
    if (!lanes) return false;
    const hasHorizontalOverflow = (lanes.scrollWidth || 0) > (lanes.clientWidth || 0) + 1;
    const hasVerticalOverflow = (laneBody.scrollHeight || 0) > (laneBody.clientHeight || 0) + 1;
    if (!hasHorizontalOverflow || !hasVerticalOverflow) return false;
    const rawX = Number(evt.deltaX) || 0;
    const rawY = Number(evt.deltaY) || 0;
    const absX = Math.abs(rawX);
    const absY = Math.abs(rawY);
    if (absY === 0 || absX === 0 || absX >= absY) return false;
    const unit = evt.deltaMode === 1 ? 16 : (evt.deltaMode === 2 ? (laneBody.clientHeight || 400) : 1);
    const dy = rawY * unit;
    if (typeof evt.preventDefault === "function") evt.preventDefault();
    const maxTop = Math.max(0, (laneBody.scrollHeight || 0) - (laneBody.clientHeight || 0));
    laneBody.scrollTop = Math.max(0, Math.min(maxTop, (laneBody.scrollTop || 0) + dy));
    return true;
  }
  if (typeof document !== "undefined" && document.addEventListener) {
    document.addEventListener("wheel", handleKanbanLaneWheel, {passive: false});
  }

  function go(path, opts = {}) {
    if (!opts.guide && typeof cancelActiveGuide === "function") cancelActiveGuide("navigation");
    // Keep the first destination until the operator explicitly discards the draft.
    if (!opts.force && pending?.kind === "leave_dirty") return Promise.resolve();
    const resolvedTarget = resolveLegacyProjectsRedirect(path) || canonicalizeAppPath(path);
    if (!opts.force && hasActiveDirtyForm() && String(resolvedTarget || "") !== appPath() && !pending) {
      pending = {kind: "leave_dirty", targetPath: String(resolvedTarget || "")};
      $("confirm-body").textContent = t("shell.confirm.leave_dirty_body", "저장하지 않은 변경 사항이 있습니다. 페이지를 이동하면 입력 내용이 사라집니다.");
      openConfirm("shell.confirm.leave_dirty_title", "저장되지 않은 변경 사항", "shell.apply.leave_dirty", "저장하지 않고 이동", {tone: "danger"});
      return Promise.resolve();
    }
    clearFormDirty();
    if (provisionModeForPath(resolvedTarget)) {
      dockFilledPath = "";
      history.pushState(null, "", buildAppURL(resolvedTarget));
      syncProvisionRoute(resolvedTarget);
      return Promise.resolve();
    }
    if (!zone) return Promise.resolve();
    dockFilledPath = "";
    history.pushState(null,"",buildAppURL(resolvedTarget));
    emitRouteState(resolvedTarget, menuPath()?.id || "", "");
    return render();
  }
  function routeIdentity(menu, detail) {
    // Sub-tabs update their URL in place. Keep the mounted editor on live refresh.
    const mode = typeof NervExtensionRegistry !== "undefined"
      ? (NervExtensionRegistry.getPlugin(menu)?.route?.routeIdentityMode || "")
      : menu;
    const path = (mode === "cases" || mode === "seats") ? appPath() : "";
    const includeQuery = mode === "seats" || (mode === "cases" && !detail);
    return JSON.stringify([zone, lang, menu, detail, includeQuery ? path + location.search : path]);
  }
  function syncURL(path, replace = false) {
    if (!zone) return;
    const next = buildAppURL(path);
    const cur = location.pathname + location.search + location.hash;
    if (next !== cur) {
      if (replace) history.replaceState(null, "", next);
      else history.pushState(null, "", next);
    }
    const menu = menuPath();
    if (menu) {
      const nextDetail = detailOf(menu.id, appPath());
      mountedRoute = routeIdentity(menu.id, nextDetail);
      mountedWorkspace = workspaceID;
      lastDetail = nextDetail;
      if (mountedOutput && mountedOutput.menu === menu.id) mountedOutput.detail = nextDetail;
      if (mountedReleases && menu.id === "releases") mountedReleases.detail = nextDetail;
      emitRouteState(appPath(), menu.id, nextDetail);
      syncDocumentTitle({menu, path: appPath(), detail: nextDetail});
    }
  }
  function register(id, fn) {
    modules.set(id,fn);
    loading.get(id)?.resolve(fn);
  }
  function screen(id) {
    if (modules.has(id)) return Promise.resolve(modules.get(id));
    if (loading.has(id)) return loading.get(id).promise;
    let resolve, reject;
    const promise = new Promise((yes,no) => { resolve=yes; reject=no; });
    loading.set(id,{promise,resolve});
    const script = document.createElement("script");
    script.src = BASE + "/" + id + "/" + id + ".nocache.js";
    script.onerror = () => { loading.delete(id); script.remove(); reject(new Error(t("shell.error.module","화면 모듈을 불러오지 못했습니다."))); };
    document.head.append(script);
    return promise;
  }
  function computeMotion(nextId, nextIdx, nextDetail, silent) {
    if (silent) return "none";
    const supportsDepth = typeof NervExtensionRegistry !== "undefined"
      ? Boolean(NervExtensionRegistry.getPlugin(nextId)?.route?.supportsDepthTransition)
      : (nextId === "cases" || nextId === "seats");
    if (supportsDepth && nextId === lastMenuId) {
      if (!lastDetail && nextDetail) return "depth-down";
      if (lastDetail && !nextDetail) return "depth-up";
    }
    if (lastMenuIdx >= 0 && nextIdx >= 0 && nextIdx !== lastMenuIdx) {
      return nextIdx > lastMenuIdx ? "lateral-next" : "lateral-prev";
    }
    return lastMenuId ? "fade-in" : "initial";
  }
  function clearSharedCaseFocus() {
    for (const el of $("nerv-view").querySelectorAll("md-outlined-card, .kcard")) {
      if (el.style.viewTransitionName) el.style.viewTransitionName = "";
    }
  }
  function tagSharedCaseFocus(attr, caseId) {
    clearSharedCaseFocus();
    if (!caseId) return;
    for (const el of $("nerv-view").querySelectorAll("md-outlined-card[" + attr + "], .kcard[" + attr + "]")) {
      if (el.getAttribute(attr) === caseId) {
        el.style.viewTransitionName = "nerv-case-focus";
        break;
      }
    }
  }
  function applyHierarchyLayers(motion) {
    const view = $("nerv-view");
    view.dataset.motion = motion;
    const kids = view.children;
    for (let i = 0; i < kids.length; i++) {
      kids[i].style.setProperty("--layer-order", String(Math.min(i, 5)));
    }
  }
  function drawSnapshot(draw, source, detail, preserveEdit) {
    editRetry.abort();
    editRetry = new AbortController();
    livePanelMotion = panels.size > 0 && !isReducedMotion();
    panelPrevRects = new Map();
    panelPrevHeights = new Map();
    panelEntering = new Set();
    panelUpdated = new Set();
    panelMoved = new Set();
    if (livePanelMotion) {
      captureSectionHeights($("nerv-view"), panelPrevHeights);
      for (const [key, panel] of panels) {
        const el = primaryPanelElement(panel.nodes);
        if (el && isAnimatableCard(el) && el.isConnected) {
          panelPrevRects.set(key, {rect: el.getBoundingClientRect(), parent: panel.parent});
        }
      }
    }
    visitedPanels = new Set();
    deferEditingPanel = preserveEdit;
    panelDeferred = false;
    draw(source, detail);
    commitPanels();
    lastBody = panelDeferred ? "" : source;
    if (panelDeferred) {
      // Retry once the edit finishes. Other panels continue to receive live updates.
      const retry = () => queueRefresh(0);
      document.addEventListener("focusout", retry, {once:true, signal: editRetry.signal});
      document.addEventListener("closed", retry, {once:true, capture:true, signal: editRetry.signal});
    }
  }

  function mergeOutput(menu, body, tails) {
    const pluginMerge = typeof NervExtensionRegistry !== "undefined"
      ? NervExtensionRegistry.getPlugin(menu)?.route?.mergeOutput
      : null;
    if (typeof pluginMerge === "function") {
      return Boolean(pluginMerge(body, tails));
    }
    const groups = menu === "agents" ? [body.active_runs] : (body.cases || []).map(c => c.active_runs);
    let changed = false;
    for (const runs of groups) {
      for (const run of runs || []) {
        const tail = tails.get(run.run_id);
        if (!tail || Date.parse(run.updated_at) > Date.parse(tail.updated_at)) continue;
        const used = tail.tokens_used ?? run.tokens_used;
        const usage = tail.cache_usage ?? run.cache_usage;
        const compacting = Boolean(tail.compacting);
        const compactionNote = tail.compaction_note || "";
        if (run.archive_bytes === tail.archive_bytes && run.latest_output === tail.latest_output && run.output_headline === tail.output_headline &&
            Boolean(run.compacting) === compacting && (run.compaction_note || "") === compactionNote &&
            run.tokens_used === used && run.cache_usage?.input_tokens === usage?.input_tokens &&
            run.cache_usage?.read_tokens === usage?.read_tokens &&
            run.cache_usage?.output_tokens === usage?.output_tokens &&
            run.cache_usage?.last_input_tokens === usage?.last_input_tokens) continue;
        Object.assign(run, {archive_bytes:tail.archive_bytes, latest_output:tail.latest_output, output_headline:tail.output_headline,
          compacting, compaction_note:compactionNote,
          updated_at:tail.updated_at, tokens_used:used, cache_usage:usage});
        changed = true;
      }
    }
    return changed;
  }

  const pendingAsyncCases = new Map();
  function notifyAsyncCaseStream(tails) {
    if (pendingAsyncCases.size === 0) return;
    const activeCases = new Set();
    for (const tail of tails.values()) {
      if (tail && tail.case_id) activeCases.add(String(tail.case_id));
    }
    for (const [cid, st] of [...pendingAsyncCases.entries()]) {
      if (activeCases.has(cid)) {
        st.sawActive = true;
      } else if (st.sawActive) {
        pendingAsyncCases.delete(cid);
        const onCase = location.pathname.endsWith("/cases/" + encodeURIComponent(cid));
        showToast(t("shell.done.case_async_reply", "케이스({id}) 에이전트 응답이 도착했습니다.", {id: cid}), onCase ? {
          level: "success",
          timeout: 4500
        } : {
          level: "success",
          timeout: 5500,
          action: t("shell.toast.view_reply", "보러 가기"),
          onAction: () => go("/cases/" + encodeURIComponent(cid))
        });
      }
    }
  }
  function receiveOutput(frame) {
    if (frame.zone !== zone) return;
    const tails = new Map(frame.tails.map(t => [t.run_id, t]));
    if (dockSnapshotTails) for (const [id, tail] of tails) dockSnapshotTails.set(id, tail);
    applyDockLiveTails(tails);
    if (fetchingOutput?.zone === zone) {
      for (const [id, tail] of tails) fetchingOutput.tails.set(id, tail);
    }
    const view = mountedOutput;
    if (view?.zone === zone && mergeOutput(view.menu, view.body, tails)) {
      drawSnapshot(view.draw, JSON.stringify(view.body), view.detail, true);
    }
  }

  // Reactive shell context subscriptions driven by window.__nerv_context$ (CASE-NERV-705)
  if (rx && contextSubject && typeof rx.distinctUntilChanged === "function") {
    contextSubject
      .pipe(
        rx.map(c => c.zone),
        rx.distinctUntilChanged()
      )
      .subscribe(nextZone => {
        const toolbarEl = typeof document !== "undefined" ? document.querySelector("header.toolbar") : null;
        if (toolbarEl) toolbarEl.classList.toggle("is-open-zone", nextZone === "open");
        if (typeof document !== "undefined" && document.documentElement) {
          document.documentElement.setAttribute("data-zone", nextZone || "");
        }
      });

    contextSubject
      .pipe(
        rx.map(c => `${c.workspace}|${c.zone}|${c.route}|${c.role}`),
        rx.distinctUntilChanged()
      )
      .subscribe(() => {
        syncScopeContextBadge();
        const curMenu = menuPath();
        if (curMenu) drawCompanionSubtabs(curMenu.id);
      });

    contextSubject
      .pipe(
        rx.map(c => Boolean(c.dirty)),
        rx.distinctUntilChanged()
      )
      .subscribe(dirty => {
        if (typeof document !== "undefined" && document.body) {
          document.body.classList.toggle("has-dirty-form", dirty);
        }
      });
  }

  let activeRenderAbort = null;
  function createRenderIntent$(intent) {
    return new rx.Observable(observer => {
      const abortCtrl = typeof AbortController === "function" ? new AbortController() : null;
      activeRenderAbort = abortCtrl;
      let settled = false;
      const done = () => {
        if (settled) return;
        settled = true;
        if (activeRenderAbort === abortCtrl) activeRenderAbort = null;
        intent.resolve();
      };
      Promise.resolve(executeRender(intent.opts, abortCtrl)).then(
        () => {
          done();
          observer.next(true);
          observer.complete();
        },
        err => {
          done();
          if (err && err.name === "AbortError") {
            observer.complete();
          } else {
            observer.error(err);
          }
        }
      );
      return () => {
        if (abortCtrl && !abortCtrl.signal.aborted) {
          try { abortCtrl.abort(); } catch { /* ignore */ }
        }
        done();
      };
    });
  }
  if (rx && navIntent$ && sessionEnd$ && typeof rx.switchMap === "function") {
    navIntent$
      .pipe(
        rx.switchMap(intent =>
          rx.defer(() => createRenderIntent$(intent)).pipe(
            rx.takeUntil(sessionEnd$),
            rx.catchError(() => rx.EMPTY)
          )
        )
      )
      .subscribe();
  }

  function projectionURL(route, detail, scope, extra) {
    const base = "/api/" + route;
    detail = (detail || "").replace(/\/+$/, "");
    if (route === "cases") {
      if (detail) return base + "/" + encodeURIComponent(detail) + scope + extra;
      const archived = new URLSearchParams(location.search).get("include_archived") === "1";
      return base + scope + extra + "&view=summary" + (archived ? "&include_archived=1" : "");
    }
    if (route === "seats") {
      const seat = detail.replace(/\/edit$/, "");
      return seat ? base + "/" + encodeURIComponent(seat) + scope + extra : base + scope + extra + "&view=summary";
    }
    if (route === "agents") return base + scope + extra + "&view=summary&board=1";
    if (route === "releases") {
      if (!detail) return base + scope + extra + "&view=summary&board=1";
      if (/^REL-[^/]+$/.test(detail)) return base + "/" + detail + scope + extra;
    }
    return base + scope + extra;
  }

  function render(opts = {}) {
    if (rx && navIntent$ && sessionEnd$ && typeof rx.switchMap === "function") {
      return new Promise(resolve => {
        navIntent$.next({opts, resolve});
      });
    }
    return executeRender(opts, null);
  }

  let workLastRenderRefresh = false;
  async function executeRender(opts = {}, abortCtrl = null) {
    workLastRenderRefresh = Boolean(opts.livePulse || opts.refreshing);
    if (syncProvisionRoute(appPath()) && provisionModeForPath(appPath())) {
      if (mountedRoute) return;
    }
    syncOnboardingLayout(appPath());
    if (!zone) return;
    const current = appPath() + location.search + location.hash;
    const canonical = canonicalizeAppPath(current);
    if (canonical !== current) history.replaceState(history.state, "", BASE + canonical);
    const isAborted = () => Boolean(abortCtrl && abortCtrl.signal.aborted);
    const silent = Boolean(opts.silent) && !navInFlight;
    if (!opts.livePulse) cancelQueuedRefresh();
    if (!silent) navInFlight = true;
    const version = ++page, renderEpoch = epoch, menu = menuPath();
    drawMenu();
    if (!menu) {
      const legacyTarget = resolveLegacyProjectsRedirect(appPath());
      if (legacyTarget) {
        navInFlight = false;
        history.replaceState(null, "", buildAppURL(legacyTarget));
        emitRouteState(legacyTarget, menuPath()?.id || "", "");
        return executeRender(opts, abortCtrl);
      }
      navInFlight = false;
      runPageCleanups();
      mountedRoute = "";
      mountedOutput = undefined;
      mountedReleases = undefined;
      drawCompanionSubtabs("");
      const viewEl = $("nerv-view");
      viewEl.replaceChildren();
      const disabledPlugin = typeof NervExtensionRegistry !== "undefined"
        ? NervExtensionRegistry.findDisabledRoute(appPath(), location.search)
        : null;
      if (disabledPlugin) {
        const titleText = t("shell.plugin.disabledTitle", "비활성화된 기능입니다");
        $("heading").textContent = titleText;
        syncDocumentTitle({section: titleText});
        const card = document.createElement("section");
        card.className = "empty plugin-disabled-fallback";
        card.dataset.pluginDisabledFallback = disabledPlugin.id;
        card.dataset.pluginFallbackState = disabledPlugin.state || "disabled";
        card.setAttribute("role", "status");
        const h2 = document.createElement("h2");
        h2.textContent = titleText;
        const p = document.createElement("p");
        p.textContent = disabledPlugin.route?.fallbackNotice || t(
          "shell.plugin.disabledBody",
          "이 기능 플러그인({id})은 현재 비활성화되어 있습니다. 대시보드에서 활성화된 메뉴를 이용해 주세요.",
          {id: disabledPlugin.id}
        );
        const btn = document.createElement("md-outlined-button");
        btn.textContent = t("shell.plugin.backDashboard", "대시보드로 돌아가기");
        btn.onclick = () => go("/dashboard");
        card.append(h2, p, btn);
        viewEl.append(card);
        return;
      }
      $("heading").textContent=t("shell.page.not_found","페이지를 찾을 수 없습니다");
      syncDocumentTitle({section: t("shell.page.not_found", "페이지를 찾을 수 없습니다")});
      return;
    }
    const curHeadingPath = appPath();
    const curHeadingDetail = detailOf(menu.id, curHeadingPath);
    if (!opts.refreshing || menu.id !== lastMenuId) {
      $("heading").textContent=t("menu."+menu.id, menu.title);
    }
    syncDocumentTitle({menu, path: curHeadingPath, detail: curHeadingDetail});
    const customPlugin = typeof NervExtensionRegistry !== "undefined"
      ? NervExtensionRegistry.getPlugin(menu.pluginId || menu.id)
      : null;
    if (customPlugin && !customPlugin.builtin && (customPlugin.route?.render || customPlugin.package?.bundle_path)) {
      const customRouteKey = JSON.stringify([zone, lang, workspaceID, customPlugin.id, curHeadingDetail]);
      const existingView = $("nerv-view");
      if (silent && mountedRoute === customRouteKey && existingView && existingView.childElementCount > 0) {
        hideProgress();
        navInFlight = false;
        return;
      }
      hideProgress();
      runPageCleanups();
      mountedOutput = undefined;
      mountedReleases = undefined;
      if (typeof NervPackageLoader !== "undefined") {
        await NervPackageLoader.ensureFeaturePackage(customPlugin.id);
      }
      const viewEl = $("nerv-view");
      viewEl.replaceChildren();
      const latestPlugin = NervExtensionRegistry.getPlugin(customPlugin.id) || customPlugin;
      if (typeof latestPlugin.route?.render === "function") {
        await latestPlugin.route.render(viewEl, {
          zone,
          workspaceID,
          lang,
          path: curHeadingPath,
          detail: curHeadingDetail,
          query: location.search,
          navigate: p => go(p)
        });
      }
      mountedRoute = customRouteKey;
      mountedWorkspace = workspaceID;
      lastMenuId = menu.id;
      lastDetail = curHeadingDetail;
      navInFlight = false;
      emitContextState({route: curHeadingPath});
      return;
    }
    if (menu.id === "onboarding") {
      hideProgress();
      runPageCleanups();
      mountedOutput = undefined;
      mountedReleases = undefined;
      if (typeof NervPackageLoader !== "undefined") {
        await NervPackageLoader.ensureFeaturePackage("onboarding");
      }
      if (typeof renderOnboardingView === "function") {
        await renderOnboardingView($("nerv-view"), onboardingStatus, {
          zone,
          manager,
          canOperate,
          workspaceRole,
          menus,
          dismissed: isOnboardingDismissed(),
          onDismiss: () => {
            setOnboardingDismissed(true);
            go(menus[0]?.path || "/cases");
          },
          onReopenEnable: () => setOnboardingDismissed(false),
          onNavigate: (p) => go(p),
        });
      }
      mountedRoute = JSON.stringify([zone, lang, "onboarding", ""]);
      lastMenuId = "onboarding";
      lastDetail = "";
      navInFlight = false;
      emitContextState({route: "/onboarding"});
      return;
    }
    const activePlugin = typeof NervExtensionRegistry !== "undefined"
      ? NervExtensionRegistry.getPlugin(menu.pluginId || menu.id)
      : null;
    const activeFeatureMod = typeof NervExtensionRegistry !== "undefined"
      ? NervExtensionRegistry.getFeatureModule(menu.pluginId || menu.id)
      : null;
    const workFeatureMod = typeof NervExtensionRegistry !== "undefined"
      ? NervExtensionRegistry.getFeatureModule("cases")
      : null;
    const route = typeof NervExtensionRegistry !== "undefined"
      ? NervExtensionRegistry.resolveEndpoint(menu.id, zone, endpoints)
      : endpoints[menu.id];
    const curAppPath = appPath();
    const detail = detailOf(menu.id, curAppPath);
    const work = workFeatureMod?.resolveWorkRoute
      ? workFeatureMod.resolveWorkRoute(menu.id, curAppPath, detail)
      : (typeof workRoute === "function" ? workRoute(menu.id, curAppPath, detail) : null);
    const routeKey = routeIdentity(menu.id, detail);
    const sameRoute = mountedRoute === routeKey && mountedWorkspace === workspaceID;
    // Tab navigation uses the last authorized snapshot immediately. Keep the
    // normal cancellable request for fresh data, including history navigation.
    const sameSeat = activePlugin?.route?.routeIdentityMode === "seats" && detail && mountedOutput?.menu === menu.id &&
      mountedWorkspace === workspaceID && mountedOutput.zone === zone &&
      mountedOutput.lang === lang &&
      detail.replace(/\/edit$/, "") === mountedOutput.detail.replace(/\/edit$/, "") &&
      $("seat-hub-tabs") && panels.size > 0;
    if (sameSeat && !opts.refreshing) {
      // A cached work renderer closes over the previous tab and filters.
      // Rebind it before drawing so a late stream update cannot restore old content.
      const seatDraw = modules.get(menu.id);
      mountedOutput.draw = (work && workFeatureMod?.wrapRenderer)
        ? workFeatureMod.wrapRenderer(work, seatDraw)
        : (work && typeof workRenderer === "function" ? workRenderer(work, seatDraw) : seatDraw);
      mountedOutput.detail = detail;
      mountedRoute = routeKey;
      drawSnapshot(mountedOutput.draw, JSON.stringify(mountedOutput.body), detail, false);
    }
    const reduced = Boolean(window.matchMedia?.("(prefers-reduced-motion: reduce)")?.matches);
    const ROUTE_LEAVE_MS = 110;
    let swapped = false;
    let replacingView = false;
    let progressiveWorkMounted = false;
    let leaveSkeletonTimer = null;
    const clearRouteLeaveState = () => {
      if (leaveSkeletonTimer) { clearTimeout(leaveSkeletonTimer); leaveSkeletonTimer = null; }
      $("nerv-view")?.classList?.remove("nerv-view-leaving");
    };
    if (!silent) {
      showNotice("");
      const isInitialRouteTransition = (!sameRoute && !sameSeat) || !$("nerv-view")?.firstElementChild;
      if (isInitialRouteTransition && !opts.refreshing && !opts.livePulse) {
        scheduleProgress();
      }
      if (!sameRoute && !sameSeat) {
        const curView = $("nerv-view");
        if (curView) {
          const isProgressiveRoute = !detail && (
            menu.id === "dashboard" || menu.id === "work" || menu.id === "releases" || menu.id === "seats" || menu.id === "inbox"
          );
          const hasExisting = Boolean(curView.firstElementChild) && !curView.querySelector(".nerv-skeleton-grid");
          if (hasExisting && !reduced && !isProgressiveRoute) {
            curView.classList.add("nerv-view-leaving");
            leaveSkeletonTimer = setTimeout(() => {
              leaveSkeletonTimer = null;
              if (page !== version || swapped || isAborted()) return;
              runPageCleanups();
              curView.classList.remove("nerv-view-leaving");
              renderRouteSkeleton(curView, menu.id);
            }, ROUTE_LEAVE_MS);
          } else {
            runPageCleanups();
            curView.classList.remove("nerv-view-leaving");
            renderViewSkeleton(curView, menu.id);
          }
        }
      }
    }
    try {
      const outputView = Boolean(activePlugin?.route?.supportsOutputTail);
      const pendingOutput = outputView ? {zone, tails:new Map()} : undefined;
      fetchingOutput = pendingOutput;
      const wsQuery = workspaceID ? "&workspace_id=" + encodeURIComponent(workspaceID) : "";
      const extraQuery = activePlugin?.route?.buildQuery ? activePlugin.route.buildQuery(detail, opts) : "";
      const reqOpts = abortCtrl ? {signal: abortCtrl.signal} : {};
      const scope = "?zone=" + zone + wsQuery;
      if (opts.prChange) reqOpts.skipEtag = true;
      const isStaleRender = () => page !== version || renderEpoch !== epoch || isAborted();
      // CASE-NERV-1596: Start loading the target screen's lazy CSS/JS bundle immediately and
      // gate first progressive/final paint on it so direct entry and route switches never flash unstyled.
      const featurePkgReady = typeof NervPackageLoader !== "undefined"
        ? NervPackageLoader.ensureFeaturePackage(menu.id).catch(() => null)
        : Promise.resolve();
      let progressiveDashboardDraw = null;
      let progressiveDashboardMounted = false;
      const onDashboardProgress = (menu.id === "dashboard" && !silent) ? (partialSnapshot) => {
        if (isStaleRender()) return;
        const applyPartial = (dashDraw) => {
          if (isStaleRender() || typeof dashDraw !== "function") return;
          clearRouteLeaveState();
          swapped = true;
          const partialSource = JSON.stringify(partialSnapshot);
          if (!progressiveDashboardMounted) {
            const keepExisting = sameRoute && panels.size > 0 && $("nerv-view")?.dataset?.screen === "dashboard";
            if (!keepExisting) {
              runPageCleanups();
              replacingView = true;
              $("nerv-view").replaceChildren();
            }
            $("nerv-view").dataset.screen = "dashboard";
            $("nerv-view").dataset.guideEdit = String(Boolean(manager && zone === "secure"));
            progressiveDashboardMounted = true;
            drawSnapshot(dashDraw, partialSource, detail, keepExisting);
            replacingView = false;
            mountedRoute = routeKey;
            mountedWorkspace = workspaceID;
          } else {
            drawSnapshot(dashDraw, partialSource, detail, true);
          }
        };
        if (progressiveDashboardDraw) {
          featurePkgReady.then(() => applyPartial(progressiveDashboardDraw));
        } else {
          Promise.all([screen("dashboard"), featurePkgReady]).then(([dashDraw]) => {
            progressiveDashboardDraw = dashDraw;
            applyPartial(dashDraw);
          }).catch(() => {});
        }
      } : null;

      let progressiveWorkDraw = null;
      const onWorkProgress = (work && !work.owner && !work.id && !silent) ? (partialBody, partialWorkData) => {
        if (isStaleRender()) return;
        const applyWorkPartial = (wDraw) => {
          if (isStaleRender() || typeof wDraw !== "function") return;
          clearRouteLeaveState();
          swapped = true;
          const payload = { ...(partialBody || {}), workData: partialWorkData };
          const partialSource = JSON.stringify(payload);
          if (!progressiveWorkMounted) {
            const keepExisting = sameRoute && panels.size > 0 && $("nerv-view")?.dataset?.screen === menu.id;
            if (!keepExisting) {
              runPageCleanups();
              replacingView = true;
              $("nerv-view").replaceChildren();
            }
            $("nerv-view").dataset.screen = menu.id;
            $("nerv-view").dataset.guideEdit = String(Boolean(manager && zone === "secure"));
            progressiveWorkMounted = true;
            drawSnapshot(wDraw, partialSource, detail, keepExisting);
            replacingView = false;
            mountedRoute = routeKey;
            mountedWorkspace = workspaceID;
          } else {
            drawSnapshot(wDraw, partialSource, detail, true);
          }
        };
        if (progressiveWorkDraw) {
          featurePkgReady.then(() => applyWorkPartial(progressiveWorkDraw));
        } else {
          const wrapFn = workFeatureMod?.wrapRenderer || (typeof workRenderer === "function" ? workRenderer : null);
          if (typeof wrapFn === "function") {
            progressiveWorkDraw = wrapFn(work, () => {});
            featurePkgReady.then(() => applyWorkPartial(progressiveWorkDraw));
          }
        }
      } : null;

      const progressiveRouteEnabled = (
        !silent && !detail && !work &&
        (menu.id === "releases" || menu.id === "seats" || menu.id === "inbox") &&
        typeof createProgressiveRouteController === "function"
      );
      // The controller mounts the shell synchronously, before region requests settle.
      if (progressiveRouteEnabled) {
        await featurePkgReady;
        if (isStaleRender()) return;
      }
      const progressiveRouteCtrl = progressiveRouteEnabled
        ? createProgressiveRouteController($("nerv-view"), menu.id, scope, reqOpts, isStaleRender) : null;

      function mountSnapshot(body, source, draw, update) {
        $("nerv-view").dataset.screen = menu.id;
        const pluginCanEdit = activePlugin?.route?.canEditInView ? Boolean(activePlugin.route.canEditInView(body)) : false;
        $("nerv-view").dataset.guideEdit = String(Boolean((manager && zone === "secure") || pluginCanEdit));
        drawSnapshot(draw, source, detail, update && opts.livePulse);
        const hint = opts.prChange;
        if (hint && menu.id === "releases" && typeof performance.mark === "function") {
          requestAnimationFrame(() => requestAnimationFrame(() => {
            // RxJS tears down the request signal after a successful render.
            if (version !== page || renderEpoch !== epoch || document.hidden) return;
            performance.clearMarks("nerv.release.pr.paint");
            performance.mark("nerv.release.pr.paint", {detail: {
              provider_at:hint.provider_at, received_at:hint.received_at,
              applied_at:hint.applied_at, displayed_at:new Date().toISOString()
            }});
          }));
        }
        replacingView = false;
        if (activeFeatureMod?.onSnapshot) {
          try {
            activeFeatureMod.onSnapshot({
              body, source, detail, draw, zone, sameRoute, update,
              ctx: typeof createShellPluginContext === "function" ? createShellPluginContext(menu.id) : null
            });
          } catch (_) { /* isolate plugin snapshot hook errors */ }
        }
      }

      if (progressiveRouteCtrl) {
        // The shell replaced the native view, even on same-route navigation.
        // An identical response still needs to mount the native controls.
        runPageCleanups();
        swapped = true;
        mountedRoute = routeKey;
        mountedWorkspace = workspaceID;
        const [nativeDraw, settled] = await Promise.all([
          screen(menu.id).catch(() => null),
          progressiveRouteCtrl.settled
        ]);
        if (isStaleRender()) { clearRouteLeaveState(); return; }
        clearRouteLeaveState();
        hideProgress();
        lastMenuId = menu.id;
        lastDetail = detail;
        navInFlight = false;
        syncDockRouteContext();
        // If any region failed, keep the multi-region progressive shell mounted so the failed
        // region displays its isolated inline error + individual Retry button without wiping
        // the already-rendered sibling region.
        if (settled.hasErrors || !settled.primaryBody || typeof nativeDraw !== "function") {
          return;
        }
        replacingView = true;
        $("nerv-view").replaceChildren();
        mountSnapshot(settled.primaryBody, JSON.stringify(settled.primaryBody), nativeDraw, false);
        return;
      }

      function extractActiveSeatsFromPayload(seatsBody) {
        if (!seatsBody || typeof seatsBody !== "object" || !Object.prototype.hasOwnProperty.call(seatsBody, "seats")) {
          return null;
        }
        const raw = seatsBody.seats;
        const out = [];
        const seen = new Set();
        const pushSeat = (entry, fallbackId) => {
          if (typeof entry === "string") {
            const sid = entry.trim();
            if (!sid || seen.has(sid)) return;
            seen.add(sid);
            out.push({ seat_id: sid, display_name: "", zone: String(seatsBody.zone || zone || "secure") });
            return;
          }
          if (!entry || typeof entry !== "object") return;
          const sid = String(entry.seat_id || fallbackId || "").trim();
          if (!sid || seen.has(sid)) return;
          seen.add(sid);
          out.push({
            seat_id: sid,
            display_name: String(entry.display_name || "").trim(),
            zone: String(entry.zone || seatsBody.zone || zone || "secure").trim() || "secure"
          });
        };
        if (Array.isArray(raw)) {
          for (const item of raw) pushSeat(item, "");
        } else if (raw && typeof raw === "object") {
          for (const [k, v] of Object.entries(raw)) pushSeat(v, k);
        }
        return out;
      }

      async function loadCostSnapshot(scopeQuery, fetchOpts) {
        const usageUrl = projectionURL(route, detail, scopeQuery, extraQuery);
        const seatsUrl = "/api/seats" + scopeQuery + "&view=summary";
        const [usage, seatsBody] = await Promise.all([
          request(usageUrl, fetchOpts),
          request(seatsUrl, fetchOpts).catch(() => null)
        ]);
        if (!usage || typeof usage !== "object") return usage;
        if (Array.isArray(usage.active_seats)) return usage;
        const activeSeats = extractActiveSeatsFromPayload(seatsBody);
        if (activeSeats !== null) {
          return { ...usage, active_seats: activeSeats };
        }
        return usage;
      }

      const bodyRequest = menu.id === "dashboard" ? loadDashboard(scope, reqOpts, onDashboardProgress)
        : route === "inbox" ? loadInboxSnapshot()
        : menu.id === "cost" ? loadCostSnapshot(scope, reqOpts)
        : request(projectionURL(route, detail, scope, extraQuery), reqOpts);
      const loadBodyAndWork = workFeatureMod?.loadScreenWork
        ? workFeatureMod.loadScreenWork(bodyRequest, work, scope, reqOpts, onWorkProgress)
        : (work && typeof loadScreenWithWork === "function" ? loadScreenWithWork(bodyRequest, work, scope, reqOpts, onWorkProgress) : bodyRequest.then(b => [b, null]));
      const [nativeDraw, [body, workData]] = await Promise.all([
        screen(menu.id),
        loadBodyAndWork,
        featurePkgReady
      ]);
      const draw = (work && workFeatureMod?.wrapRenderer)
        ? workFeatureMod.wrapRenderer(work, nativeDraw)
        : (work && typeof workRenderer === "function" ? workRenderer(work, nativeDraw) : nativeDraw);
      if (isStaleRender()) { clearRouteLeaveState(); return; }
      clearRouteLeaveState();
      hideProgress();
      const nextIdx = menus.findIndex(m => m.id === menu.id);
      const motion = computeMotion(menu.id, nextIdx, detail, silent || (opts.refreshing && sameRoute));
      const focusCase = motion === "depth-down" ? detail : (motion === "depth-up" ? lastDetail : "");
      const needsPoll = Boolean(activePlugin?.route?.needsExternalRefreshPoll);

      const isStaleNonBlocking = () => Boolean(opts.nonBlocking) && (
        submitting ||
        managerActionQueue.length > 0 ||
        (opts.actionSeq != null && typeof managerActionSeq !== "undefined" && opts.actionSeq !== managerActionSeq)
      );

      if (isStaleNonBlocking()) {
        if (version === page && !isAborted()) {
          navInFlight = false;
          hideProgress();
          syncDockRouteContext();
        }
        return;
      }

      if ((opts.livePulse && ((submitting || managerActionQueue.length > 0) || isGuideFormProtected() || (!panels.size && hasActiveFormInteractionInView()))) ||
          (opts.silent && isGuideFormProtected())) {
        if (version === page && !isAborted()) {
        navInFlight = false;
        hideProgress();
        syncDockRouteContext();
        if (needsPoll && body?.external_refreshing && !$("stream")?.classList.contains("live")) {
          queueRefresh(1500);
        }
      }
        queueRefresh(300);
        return;
      }

      const commitSwap = () => {
        if (isStaleRender()) return;
        if (isStaleNonBlocking()) return;
        if ((opts.livePulse && ((submitting || managerActionQueue.length > 0) || isGuideFormProtected() || (!panels.size && hasActiveFormInteractionInView()))) ||
            (opts.silent && isGuideFormProtected())) {
          queueRefresh(300);
          return;
        }
        swapped = true;
        if (pendingOutput) mergeOutput(menu.id, body, pendingOutput.tails);
        if (fetchingOutput === pendingOutput) fetchingOutput = undefined;
        if (sameSeat && hasActiveDirtyForm()) return;
        if (workData?.history) body.workData = workData;
        const source = JSON.stringify(body);
        const update = (progressiveDashboardMounted || progressiveWorkMounted || sameSeat || (opts.refreshing && sameRoute)) && panels.size > 0;
        if (update && lastBody === source) return;
        if (!update) {
          runPageCleanups();
          replacingView = true;
          $("nerv-view").replaceChildren();
        }
        mountSnapshot(body, source, draw, update);
        const selectSpec = activePlugin?.route?.selectQueryParam;
        if (!opts.refreshing && selectSpec && selectSpec.param && selectSpec.attr) {
          const selected = new URLSearchParams(location.search).get(selectSpec.param);
          if (selected) requestAnimationFrame(() => {
            if (version !== page) return;
            const target = [...$("nerv-view").querySelectorAll("[" + selectSpec.attr + "]")].find(el => el.getAttribute(selectSpec.attr) === selected);
            if (!target) return;
            target.tabIndex = -1;
            target.focus({preventScroll:true});
            target.scrollIntoView({block:"center"});
          });
        }
        if (!update) applyStaggerEnter($("nerv-view"));
        mountedRoute = routeKey;
        mountedWorkspace = workspaceID;
        mountedOutput = outputView ? {menu:menu.id, body, draw, detail, zone, lang} : undefined;
        if (!activeFeatureMod?.onSnapshot) {
          mountedReleases = undefined;
        }
        if (!silent && !opts.fromHistory && (menu.id !== lastMenuId || detail !== lastDetail)) {
          window.scrollTo(0, 0);
        }
        const focusAttrs = activePlugin?.route?.focusAttrs;
        if (focusAttrs) {
          if (motion === "depth-down" && focusAttrs.detailAttr) tagSharedCaseFocus(focusAttrs.detailAttr, focusCase);
          else if (motion === "depth-up" && focusAttrs.cardAttr) tagSharedCaseFocus(focusAttrs.cardAttr, focusCase);
        }
        applyHierarchyLayers(reduced ? "none" : motion);
      };

      document.documentElement.dataset.transition = motion;
      if (!reduced && motion !== "none" && motion !== "initial" && typeof document.startViewTransition === "function") {
        clearSharedCaseFocus();
        const focusAttrs = activePlugin?.route?.focusAttrs;
        if (focusAttrs) {
          if (motion === "depth-down" && focusAttrs.cardAttr) tagSharedCaseFocus(focusAttrs.cardAttr, focusCase);
          else if (motion === "depth-up" && focusAttrs.detailAttr) tagSharedCaseFocus(focusAttrs.detailAttr, focusCase);
        }
        const vt = document.startViewTransition(commitSwap);
        vt.ready.catch(() => {});
        vt.finished.catch(() => {}).finally(() => clearSharedCaseFocus());
        // Animation skips are harmless, but a rejected draw must reach route recovery.
        await vt.updateCallbackDone;
      } else {
        commitSwap();
        clearSharedCaseFocus();
        if (!reduced && motion !== "none" && motion !== "initial") {
          applyTransientClass($("nerv-view"), "nerv-view-enter", 220);
        }
      }
      if (swapped) {
        lastMenuId = menu.id; lastMenuIdx = nextIdx; lastDetail = detail;
        if (menu.id !== "settings") lastMainPath = menu.path;
        emitContextState({route: curAppPath});
        syncDocumentTitle({menu, path: curAppPath, detail});
      }
      if (version === page && !isAborted()) {
        navInFlight = false;
        hideProgress();
        syncDockRouteContext();
        if (needsPoll && body?.external_refreshing && !$("stream")?.classList.contains("live")) {
          queueRefresh(1500);
        }
      }
    } catch (err) {
      clearRouteLeaveState();
      // A decision may invalidate a shared read during the first inbox render.
      // Retry only if navigation itself is still current.
      if (err?.name === "AbortError" && route === "inbox" && version === page && !isAborted()) {
        navInFlight = false;
        hideProgress();
        queueRefresh();
      }
      if (err && err.name === "AbortError") return;
      if (version === page && !isAborted()) {
        navInFlight = false;
        hideProgress();
        if (typeof setCaseTurnActive === "function") setCaseTurnActive(false);
        if (err && err.status === 403) {
          syncDocumentTitle({section: t("shell.page.forbidden", "접근 권한 없음")});
        } else if (!err || err.status !== 401) {
          syncDocumentTitle({section: t("shell.page.error", "화면을 불러올 수 없습니다")});
        }
        const curView = $("nerv-view");
        if (curView && (replacingView || progressiveWorkMounted || curView.querySelector?.(".nerv-skeleton-grid"))) {
          renderRouteErrorState(curView, err, () => render({forceExternalRefresh: opts.forceExternalRefresh}));
        }
        fail(err);
      }
    }
  }
  // Workspace switcher, applyMenu, and mobile context chip/popover live in 06-mobile-context-and-workspace.js
  function isGuideFormProtected() {
    if (dockGuideExecuting) return true;
    if (dockFilledPath && normalizeGuideNavPath(dockFilledPath) === normalizeGuideNavPath(appPath())) return true;
    return false;
  }
  function hasActiveFormInteractionInView() {
    if (isGuideFormProtected()) return true;
    const view = $("nerv-view");
    if (!view) return false;
    for (const sel of view.querySelectorAll("md-outlined-select, md-filled-select")) {
      if (sel.open === true || sel.hasAttribute("open")) return true;
    }
    let active = document.activeElement;
    if (!active || !view.contains(active)) return false;
    while (active?.shadowRoot?.activeElement) active = active.shadowRoot.activeElement;
    const tag = (active?.tagName || "").toUpperCase();
    return tag === "INPUT" || tag === "TEXTAREA" || tag === "SELECT" ||
      tag === "MD-OUTLINED-TEXT-FIELD" || tag === "MD-FILLED-TEXT-FIELD" ||
      active?.getAttribute?.("contenteditable") === "true";
  }
  async function refresh(opts = {}) {
    if (!zone) return;
    cancelQueuedRefresh();
    if (!opts.livePulse && !opts.silent) dockFilledPath = "";
    if (opts.livePulse && $("nerv-view")?.querySelector?.(".nerv-route-error")) {
      return;
    }
    if ((opts.livePulse && ((typeof navInFlight !== "undefined" && navInFlight) || (submitting || managerActionQueue.length > 0) || isGuideFormProtected() || (!panels.size && hasActiveFormInteractionInView()))) ||
        (opts.silent && isGuideFormProtected())) {
      queueRefresh(300);
      return;
    }
    const current=epoch, reqZone=zone;
    try {
      if (opts.screenOnly) {
        await render({...opts, silent: opts.silent !== false, refreshing: true});
        return;
      }
      const data=await request("/api/menus?zone="+reqZone);
      if (current!==epoch || zone!==reqZone) return;
      applyMenu(data);
      if (!opts.livePulse && !opts.skipDock) refreshDockSeats({incremental:true});
      if (opts.livePulse && $("nerv-view")?.querySelector?.(".nerv-route-error")) {
        return;
      }
      if ((opts.livePulse && ((typeof navInFlight !== "undefined" && navInFlight) || isGuideFormProtected() || (!panels.size && hasActiveFormInteractionInView()))) ||
          (opts.silent && isGuideFormProtected())) {
        queueRefresh(300);
        return;
      }
      if (opts.livePulse && lastMenuId === "settings") drawMenu();
      else {
        await render({...opts, silent: opts.silent !== false, livePulse: Boolean(opts.livePulse), refreshing:true, forceExternalRefresh: Boolean(opts.forceExternalRefresh)});
      }
    } catch (err) { if (current===epoch) fail(err); }
  }
  if (rx && dockLiveRefreshRequests$) {
    dockLiveRefreshRequests$
      .pipe(rx.switchMap(delayMs => rx.timer(delayMs).pipe(rx.takeUntil(dockLiveRefreshCancel$))))
      .subscribe(() => { if (zone) refreshDockSeats({incremental: true}); });
  }
  if (rx && refreshRequests$) {
    refreshRequests$
      .pipe(rx.switchMap(delayMs => rx.timer(delayMs).pipe(rx.takeUntil(refreshCancel$))))
      .subscribe(() => { if (zone) refresh({silent: true, livePulse: true}); });
  }
  function cancelDockLiveRefresh() {
    dockLiveRefreshCancel$?.next();
  }
  function cancelQueuedRefresh() {
    refreshCancel$?.next();
  }
  function queueDockLiveRefresh(delayMs = 350) {
    if (zone && dockLiveRefreshRequests$) dockLiveRefreshRequests$.next(delayMs);
  }
  function queueRefresh(delayMs = 200) {
    if (refreshRequests$) refreshRequests$.next(delayMs);
  }
  function streamState(connected) {
    const el = $("stream");
    if (!el) return;
    el.classList.toggle("live", Boolean(connected));
    el.hidden = Boolean(connected);
    el.dataset.state = connected ? "live" : "reconnecting";
    const textEl = $("stream-text");
    const retryBtn = $("stream-retry");
    const msg = connected ? t("shell.stream.live", "실시간 연결") : t("shell.stream.reconnecting", "다시 연결 중");
    if (textEl) textEl.textContent = msg;
    else el.textContent = msg;
    if (retryBtn) retryBtn.hidden = Boolean(connected);
  }
  function setStreamCountdownBanner(remainingSec, onRetryNow) {
    const el = $("stream");
    if (!el) return;
    el.hidden = false;
    el.dataset.state = "reconnecting";
    const textEl = $("stream-text");
    const retryBtn = $("stream-retry");
    const sec = Math.max(0, Math.ceil(Number(remainingSec) || 0));
    const msg = sec > 0
      ? t("shell.stream.reconnectCountdown", "연결 끊김 · {sec}초 후 재연결…", {sec})
      : t("shell.stream.reconnecting", "다시 연결 중");
    if (textEl) textEl.textContent = msg;
    else el.textContent = msg;
    if (retryBtn) {
      retryBtn.hidden = false;
      retryBtn.onclick = typeof onRetryNow === "function" ? onRetryNow : null;
    }
  }
  function computeReconnectBackoffMs(attempt, baseMs = 1000, maxMs = 15000) {
    const n = Math.max(0, Math.floor(Number(attempt) || 0));
    return Math.min(maxMs, baseMs * Math.pow(2, n));
  }
  // WebSocket stream: one-time ticket (browsers cannot send X-Nerv-Token on upgrade) -> /api/stream -> resume.
  async function startStream(current, streamZone) {
    connection?.abort();
    let attempt=0, ws=null, aborted=false, resumeFailed=false, hadConnectedOnce=false, wasDisconnected=false;
    const cursors={};
    const RESUME_LIMIT=3584;
    const wsAbort$ = rx ? new rx.Subject() : null;
    const retryNow$ = rx ? new rx.Subject() : null;
    let manualWake = null;
    const triggerImmediateReconnect = (resetBackoff = false) => {
      if (resetBackoff) attempt = 0;
      retryNow$?.next();
      if (manualWake) {
        const fn = manualWake;
        manualWake = null;
        fn();
      }
    };
    const onOnline = () => { if (alive() && wasDisconnected) triggerImmediateReconnect(true); };
    const onVisibility = () => {
      if (alive() && wasDisconnected && typeof document !== "undefined" && document.visibilityState === "visible") {
        triggerImmediateReconnect(true);
      }
    };
    if (typeof window !== "undefined" && typeof window.addEventListener === "function") {
      window.addEventListener("online", onOnline);
    }
    if (typeof document !== "undefined" && typeof document.addEventListener === "function") {
      document.addEventListener("visibilitychange", onVisibility);
    }
    const cleanupListeners = () => {
      if (typeof window !== "undefined" && typeof window.removeEventListener === "function") {
        window.removeEventListener("online", onOnline);
      }
      if (typeof document !== "undefined" && typeof document.removeEventListener === "function") {
        document.removeEventListener("visibilitychange", onVisibility);
      }
    };
    connection={abort(){
      aborted=true;
      cleanupListeners();
      wsAbort$?.next(); wsAbort$?.complete();
      retryNow$?.complete();
      if (manualWake) { const fn = manualWake; manualWake = null; fn(); }
      try { ws?.close(); } catch { /* already closed */ }
    }};
    const alive=()=>!aborted && current===epoch && zone===streamZone;
    // A lost webhook or dropped frame must also converge on a healthy socket.
    if (rx && wsAbort$) rx.timer(45000, 45000).pipe(rx.takeUntil(wsAbort$)).subscribe(() => {
      if (alive() && lastMenuId === "releases" && !document.hidden && !navInFlight) {
        refresh({silent:true, livePulse:true, screenOnly:true});
      }
    });
    const publish=env=>{
      if (env && (env.type === "decision.opened" || env.type === "decision.requested") && env.case_id && pendingAsyncCases.has(String(env.case_id))) {
        const dcid = String(env.case_id);
        pendingAsyncCases.delete(dcid);
        showToast(t("shell.done.case_clarify_inbox", "컴패니언이 추가 확인을 요청해 결정 수신함에 등록했습니다 ({id}).", {id: dcid}), {
          level: "warning",
          timeout: 6000,
          action: t("shell.toast.view_reply", "보러 가기"),
          onAction: () => go("/inbox")
        });
      }
      if (/^(decision|capability)\./.test(env.type)) invalidateInboxRead();
      // Tail frames were already consumed by receiveOutput. Empty invalidations
      // announce completion or a changed run set and need one dock snapshot.
      if (env.type === "stream.output" || /^(seat|peer)\./.test(env.type)) queueDockLiveRefresh();
      if (env.type === "capability.updated") {
        if (typeof workspacePackages !== "undefined") workspacePackages.reload();
        window.NervPackageManagement?.refresh();
        reloadAllDependenciesOnScopeChange();
      }
      if (liveEvents) liveEvents.next(env);
      else if (isRelevant(env)) queueRefresh();
    };
    const globalCursorKey = "global:" + streamZone;
    while (alive()) {
      await new Promise(done => {
        request("/api/stream/ticket?zone="+streamZone,{method:"POST"}).then(tk => {
          if (!alive()) return done();
          const proto = location.protocol==="https:" ? "wss:" : "ws:";
          const seqParam = cursors[globalCursorKey] > 0 ? ("&seq=" + encodeURIComponent(String(cursors[globalCursorKey]))) : "";
          ws = new WebSocket(proto+"//"+location.host+BASE+"/api/stream?ticket="+encodeURIComponent(tk.ticket)+seqParam);
          let ready=false, sentCursors=false;
          ws.onopen = () => {
            let hello = JSON.stringify({op:"resume", after:cursors});
            if (resumeFailed || new TextEncoder().encode(hello).length > RESUME_LIMIT) {
              for (const k of Object.keys(cursors)) delete cursors[k];
              hello = JSON.stringify({op:"resume", after:{}});
              resumeFailed = false;
              streamStatus?.next({state:"resyncing", zone:streamZone});
            }
            sentCursors = Object.keys(cursors).length > 0;
            ws.send(hello);
          };
          ws.onmessage = ev => {
            if (!alive()) return;
            let m; try { m = JSON.parse(ev.data); } catch { return; }
            if (m.type === "stream.ready") {
              const confirmed = m.cursors && typeof m.cursors === "object" ? m.cursors : {};
              for (const k of Object.keys(cursors)) if (!(k in confirmed)) delete cursors[k];
              for (const [k,v] of Object.entries(confirmed)) if (typeof v === "number") cursors[k]=v;
              if (typeof m.seq === "number" && m.seq > 0) cursors[globalCursorKey] = Math.max(cursors[globalCursorKey] || 0, m.seq);
              const recovered = hadConnectedOnce && wasDisconnected;
              ready=true;
              hadConnectedOnce=true;
              wasDisconnected=false;
              attempt=0;
              streamState(true); streamStatus?.next({state:"live", zone:streamZone});
              queueDockLiveRefresh(0);
              queueRefresh();
              if (recovered) {
                if (typeof workspacePackages !== "undefined") workspacePackages.reload();
                reloadAllDependenciesOnScopeChange();
                showToast(t("shell.stream.recovered", "실시간 연결이 복구되어 최신 상태를 동기화했습니다."), {level: "success", timeout: 3000});
              }
              return;
            }
            if (m.type === "stream.resync") { streamStatus?.next({state:"resyncing", zone:streamZone}); queueDockLiveRefresh(0); queueRefresh(); handleDependencyStreamEvent(m); return; }
            if (m.stream && typeof m.seq === "number") {
              if (cursors[m.stream] >= m.seq) return;
              cursors[m.stream] = m.seq;
            }
            if (m.type === "release.pr.changed") {
              if (m.zone !== zone || (m.workspace_id || "") !== (workspaceID || "") ||
                  !m.release_id || menuPath()?.id !== "releases") return;
              const target = appPath().split("/")[2];
              if (target && target !== m.release_id) return;
              // render() cancels superseded reads and checks the render version
              // again before committing. Never request a forced external scan.
              refresh({silent:true, livePulse:true, screenOnly:true, prChange:m});
              return;
            }
            if (m.type === "operation.progress") {
              receiveOperationProgress(m);
              return;
            }
            if (m.type === "dock.ui_guide") {
              receiveDockUIGuide(m, ws);
              return;
            }
            if (m.type === "stream.output" && Array.isArray(m.tails)) {
              receiveOutput(m);
              return;
            }
            if (typeof m.type === "string" && (m.type.startsWith("case.dependencies.") || m.type === "release.dependencies.updated")) {
              handleDependencyStreamEvent(m);
              queueRefresh();
            }
            publish(m);
          };
          ws.onerror = () => {};
          ws.onclose = () => { if (!ready && sentCursors) resumeFailed = true; done(); };
        }).catch(err => {
          if (err.status === 401 && alive()) { aborted=true; endSession(t("shell.session.expired","세션이 만료됐습니다.")); }
          done();
        });
      });
      if (!alive()) { cleanupListeners(); return; }
      wasDisconnected = true;
      const delay = computeReconnectBackoffMs(attempt);
      attempt++;
      streamStatus?.next({state:"offline", zone:streamZone, retryInMs: delay});
      const totalSec = Math.max(1, Math.ceil(delay / 1000));
      setStreamCountdownBanner(totalSec, () => triggerImmediateReconnect(true));
      if (rx && wsAbort$ && retryNow$) {
        await new Promise(resolve => {
          const tickSub = rx.timer(0, 1000).pipe(
            rx.switchMap(tick => {
              const rem = Math.max(0, totalSec - tick);
              setStreamCountdownBanner(rem, () => triggerImmediateReconnect(true));
              return rx.of(rem);
            }),
            rx.takeUntil(rx.merge(wsAbort$, retryNow$))
          ).subscribe();
          const doneWait = () => { tickSub.unsubscribe(); resolve(); };
          const waitSub = rx.timer(delay).pipe(rx.takeUntil(wsAbort$)).subscribe({ next: doneWait, complete: doneWait });
          manualWake = () => { waitSub.unsubscribe(); doneWait(); };
        });
        manualWake = null;
      } else {
        await new Promise(resolve => {
          const timerId = setTimeout(resolve, delay);
          manualWake = () => { clearTimeout(timerId); resolve(); };
        });
        manualWake = null;
      }
      if (alive()) {
        setStreamCountdownBanner(0, null);
      }
    }
    cleanupListeners();
  }
  async function enter(selected) {
    const current=++epoch, prevZone=zone, prevMenus=menus;
    zone=""; menus=[]; $("refresh").disabled=true;
    if (typeof workspacePackages !== "undefined") workspacePackages.clear();
    if (activeRenderAbort && !activeRenderAbort.signal.aborted) {
      try { activeRenderAbort.abort(); } catch { /* ignore */ }
    }
    pending=null; closeConfirm();
    streamState(false);
    connection?.abort(); resetLive(); cancelQueuedRefresh(); cancelDockLiveRefresh();
    resetAgentDock();
    clearPage(); clearNav();
    $("heading").textContent=t("shell.connecting","연결 중");
    syncDocumentTitle({section: t("shell.connecting", "연결 중")});
    try {
      if (!prevZone && !workspaceID) {
        workspaceID = urlWorkspaceID() || savedWorkspaceID();
      }
      let data;
      try {
        data = await request("/api/menus"+(selected?"?zone="+selected:""));
      } catch (err) {
        if (workspaceID && (err.status === 403 || err.status === 404)) {
          workspaceID = "";
          saveWorkspaceID("");
          syncWorkspaceURL(true);
          data = await request("/api/menus"+(selected?"?zone="+selected:""));
        } else {
          throw err;
        }
      }
      if (current!==epoch) return;
      applyMenu(data);
      if (typeof workspacePackages !== "undefined") {
        const loading = workspacePackages.sync();
        if (appPath().startsWith("/plugins/") ||
            (typeof NervExtensionRegistry !== "undefined" && NervExtensionRegistry.isPackageOwnedPath?.(appPath()))) {
          await loading;
        }
        if (current !== epoch) return;
      }
      refreshDockSeats(); $("refresh").disabled=false;
      const entryPath = appPath();
      if (entryPath==="/") {
        const defaultTarget = shouldRedirectToOnboarding(data, isOnboardingDismissed())
          ? "/onboarding"
          : (menus[0]?.path || "/");
        history.replaceState(null,"",buildAppURL(defaultTarget));
      } else if ((selected && !menuPath()) || (entryPath==="/inbox" && !menus.some(m=>m.id==="inbox"))) {
        history.replaceState(null,"",buildAppURL(menus[0]?.path || "/"));
      }
      $("login").hidden=true; $("workspace").hidden=false;
      syncAgentDockVisibility();
      streamState(false); render(); startStream(current, data.zone);
    } catch (err) {
      if (current===epoch) {
        if (selected && prevZone && err.status!==401) {
          zone=prevZone; document.documentElement.setAttribute("data-zone", prevZone || ""); menus=prevMenus; $("zone").value=prevZone; $("refresh").disabled=false;
          render(); startStream(current, prevZone); fail(err);
        } else {
          const wasExternal = externalLogin;
          const errMsg = err.status === 401
            ? (wasExternal
                ? t("auth.sessionFailed", "로그인 세션을 확인할 수 없습니다. 쿠키 설정을 확인하고 다시 시도하세요.")
                : t("shell.session.check_token", "토큰을 확인하고 다시 연결하세요."))
            : err.message;
          endSession(errMsg, {local: wasExternal && !$("local-login").hidden});
        }
      }
    }
  }
