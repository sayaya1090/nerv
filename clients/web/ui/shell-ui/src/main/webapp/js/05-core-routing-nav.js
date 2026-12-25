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
  function menuPath() {
    const path = appPath();
    if (path === "/settings") return {id: "settings", title: t("menu.settings", "설정 및 환경 진단"), path: "/settings"};
    if (path === "/onboarding") return {id: "onboarding", title: t("menu.onboarding", "시작하기 · 온보딩"), path: "/onboarding"};
    return menus.find(m => m.path === path ||
      (m.id === "cases" && path.startsWith("/cases/")) ||
      (m.id === "seats" && (path === "/companions" || path.startsWith("/companions/") || path === "/seats" || path.startsWith("/seats/"))) ||
      (m.id === "releases" && path.startsWith("/releases/")) ||
      (m.id === "hub" && path.startsWith("/hub/")) ||
      (m.id === "projects" && path.startsWith("/projects/")));
  }
  function safeDecodeURIComponent(value) {
    try { return decodeURIComponent(value); } catch { return value; }
  }
  function detailOf(menuId, curAppPath) {
    if (menuId === "cases" && curAppPath.startsWith("/cases/")) return safeDecodeURIComponent(curAppPath.slice(7));
    if (menuId === "seats" && curAppPath.startsWith("/companions/")) return safeDecodeURIComponent(curAppPath.slice(12));
    if (menuId === "seats" && curAppPath.startsWith("/seats/")) return safeDecodeURIComponent(curAppPath.slice(7));
    if (menuId === "releases" && curAppPath.startsWith("/releases/")) return curAppPath.slice(10);
    if (menuId === "hub" && curAppPath.startsWith("/hub/")) return safeDecodeURIComponent(curAppPath.slice(5));
    if (menuId === "projects" && curAppPath.startsWith("/projects/")) return curAppPath.slice(10);
    return "";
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
  const COMPANION_SUBTAB_IDS = new Set(["seats", "agents", "cost"]);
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

  const COMPANION_TAB_PATHS = {
    seats: "/companions",
    agents: "/agents",
    cost: "/cost"
  };
  const COMPANION_TAB_ICONS = {
    seats: ["0 0 640 512", "M384 128a64 64 0 1 0 -128 0 64 64 0 1 0 128 0zm-176 0a112 112 0 1 1 224 0 112 112 0 1 1 -224 0zm252.8 76c5.9 2.6 12.4 4 19.2 4 26.5 0 48-21.5 48-48s-21.5-48-48-48l-.8 0c-1.6-16.6-5.8-32.4-12.1-47.1 4.2-.6 8.6-.9 12.9-.9 53 0 96 43 96 96s-43 96-96 96c-17.7 0-34.3-4.8-48.6-13.2 11.7-11.3 21.6-24.4 29.4-38.8zM208.6 242.8c-14.2 8.4-30.8 13.2-48.6 13.2-53 0-96-43-96-96s43-96 96-96c4.4 0 8.7 .3 12.9 .9-6.3 14.7-10.5 30.6-12.1 47.1l-.8 0c-26.5 0-48 21.5-48 48s21.5 48 48 48c6.8 0 13.3-1.4 19.2-4 7.8 14.4 17.7 27.5 29.4 38.8zM432 288l69.8 192-51.1 0-52.4-144-156.8 0-52.4 144-51.1 0 69.8-192 224 0zM151.2 304l-17.3 48-36.3 0-46.5 128-51.1 0 64-176 87.2 0zm354.8 48l-17.3-48 87.2 0 64 176-51.1 0-46.5-128-36.3 0z"],
    agents: ["0 0 512 512", "M464 256a208 208 0 1 1 -416 0 208 208 0 1 1 416 0zM0 256a256 256 0 1 0 512 0 256 256 0 1 0 -512 0zM232 120l0 148.8 10.7 7.1 96 64 20 13.3 26.6-39.9c-2.4-1.6-37.5-25-105.3-70.2l0-147.2-48 0 0 24z"],
    cost: ["0 0 512 512", "M64 64c0-17.7-14.3-32-32-32S0 46.3 0 64V400c0 44.2 35.8 80 80 80H480c17.7 0 32-14.3 32-32s-14.3-32-32-32H80c-8.8 0-16-7.2-16-16V64zm406.6 86.6c12.5-12.5 12.5-32.8 0-45.3s-32.8-12.5-45.3 0L320 210.7l-57.4-57.4c-12.5-12.5-32.8-12.5-45.3 0l-112 112c-12.5 12.5-12.5 32.8 0 45.3s32.8 12.5 45.3 0L240 221.3l57.4 57.4c12.5 12.5 32.8 12.5 45.3 0l128-128z"]
  };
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

  function drawCompanionSubtabs(currentId) {
    const bar = $("companion-subtabs");
    if (!bar) return;
    if (!COMPANION_SUBTAB_IDS.has(currentId)) {
      bar.hidden = true;
      return;
    }
    const avail = new Set(menus.map(m => m.id));
    const tabs = [
      {id: "seats", path: "/companions", label: t("shell.companionTabs.seats", "컴패니언")},
      {id: "agents", path: "/agents", label: t("shell.companionTabs.agents", "런타임 · 스케줄러")},
      {id: "cost", path: "/cost", label: t("shell.companionTabs.cost", "비용 · 품질")}
    ].filter(tab => tab.id === "seats" || avail.has(tab.id) || tab.id === currentId);
    bar.hidden = tabs.length <= 1;
    if (!bar._nervTabBound) {
      bar._nervTabBound = true;
      bar.addEventListener("change", () => {
        if (bar._nervSyncing) return;
        const active = bar.activeTab;
        const tabId = active && active.dataset ? active.dataset.companionTab : "";
        const targetPath = COMPANION_TAB_PATHS[tabId];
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
        const iconSpec = COMPANION_TAB_ICONS[tab.id];
        if (iconSpec) el.append(makeTabIconSvg(iconSpec));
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

  function drawMenu() {
    const railNav = $("railNav"), railBar = $("railBar");
    if (!railNav) return;
    const toolbarEl = document.querySelector("header.toolbar");
    if (toolbarEl) toolbarEl.classList.toggle("is-open-zone", zone === "open");
    const currentId = menuPath()?.id;
    const railActiveId = (currentId === "agents" || currentId === "cost") ? "seats" : currentId;
    const railMenus = menus.filter(m => m.id !== "agents" && m.id !== "cost");
    drawCompanionSubtabs(currentId);
    syncScopeContextBadge();
    const layout = JSON.stringify([lang, zone, railActiveId, currentId, workspaceID, nodeAdmin, railMenus.map(m => [m.id, m.path, m.title])]);
    const inboxMenu = menus.find(m => m.id === "inbox");
    syncInboxDrawerToggle(inboxMenu ? Number(inboxMenu.badge || 0) : 0, Boolean(inboxMenu) && zone === "secure");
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
      if (id === "inbox" || id === "cases" || id === "releases" || id === "hub") return "workflow";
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
      const shortTitle = t("menu." + menu.id + ".short", fullTitle);
      const subTitle = t("menu." + menu.id + ".sub", fullTitle);
      const a = document.createElement("md-navigation-rail-item");
      a.className = "dest";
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
      const icons = MENU_ICONS[menu.id];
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
  function buildAppURL(path, ws = workspaceID) {
    const raw = String(path || "/");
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
        openProvisioningModal(mode, {fromRoute: true, search});
        syncOnboardingLayout(rawPath);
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
    if (el.closest && el.closest("[hidden]")) return false;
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
    if (!opts.force && hasActiveDirtyForm() && String(path || "") !== appPath() && !pending) {
      pending = {kind: "leave_dirty", targetPath: String(path || "")};
      $("confirm-body").textContent = t("shell.confirm.leave_dirty_body", "저장하지 않은 변경 사항이 있습니다. 페이지를 이동하면 입력 내용이 사라집니다.");
      openConfirm("shell.confirm.leave_dirty_title", "저장되지 않은 변경 사항", "shell.apply.leave_dirty", "저장하지 않고 이동", {tone: "danger"});
      return Promise.resolve();
    }
    clearFormDirty();
    if (provisionModeForPath(path)) {
      dockFilledPath = "";
      history.pushState(null, "", buildAppURL(path));
      syncProvisionRoute(path);
      return Promise.resolve();
    }
    if (!zone) return Promise.resolve();
    dockFilledPath = "";
    history.pushState(null,"",buildAppURL(path));
    emitRouteState(path, menuPath()?.id || "", "");
    return render();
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
      mountedRoute = JSON.stringify([zone, lang, menu.id, nextDetail]);
      mountedWorkspace = workspaceID;
      lastDetail = nextDetail;
      if (mountedOutput && mountedOutput.menu === menu.id) mountedOutput.detail = nextDetail;
      if (mountedReleases && menu.id === "releases") mountedReleases.detail = nextDetail;
      emitRouteState(appPath(), menu.id, nextDetail);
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
    if ((lastMenuId === "cases" || lastMenuId === "seats") && nextId === lastMenuId) {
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
    panelEntering = new Set();
    panelUpdated = new Set();
    panelMoved = new Set();
    if (livePanelMotion) {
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
    if (menu === "seats") {
      let changed = false;
      for (const turns of Object.values(body.inquiries || {})) for (const turn of turns) {
        const tail = tails.get(turn.run_id);
        if (tail && turn.status === "running" && tail.latest_output && turn.answer !== tail.latest_output) {
          turn.answer = tail.latest_output;
          changed = true;
        }
      }
      return changed;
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
        if (run.latest_output === tail.latest_output && run.output_headline === tail.output_headline &&
            Boolean(run.compacting) === compacting && (run.compaction_note || "") === compactionNote &&
            run.tokens_used === used && run.cache_usage?.input_tokens === usage?.input_tokens &&
            run.cache_usage?.read_tokens === usage?.read_tokens &&
            run.cache_usage?.output_tokens === usage?.output_tokens &&
            run.cache_usage?.last_input_tokens === usage?.last_input_tokens) continue;
        Object.assign(run, {latest_output:tail.latest_output, output_headline:tail.output_headline,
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

  function render(opts = {}) {
    if (rx && navIntent$ && sessionEnd$ && typeof rx.switchMap === "function") {
      return new Promise(resolve => {
        navIntent$.next({opts, resolve});
      });
    }
    return executeRender(opts, null);
  }

  async function executeRender(opts = {}, abortCtrl = null) {
    if (syncProvisionRoute(appPath()) && provisionModeForPath(appPath())) {
      if (mountedRoute) return;
    }
    syncOnboardingLayout(appPath());
    if (!zone) return;
    const isAborted = () => Boolean(abortCtrl && abortCtrl.signal.aborted);
    const silent = Boolean(opts.silent) && !navInFlight;
    if (!silent) navInFlight = true;
    const version = ++page, menu = menuPath();
    drawMenu();
    if (!menu) {
      navInFlight = false;
      runPageCleanups();
      $("nerv-view").replaceChildren();
      $("heading").textContent=t("shell.page.not_found","페이지를 찾을 수 없습니다");
      return;
    }
    if (!opts.refreshing || menu.id !== lastMenuId) {
      $("heading").textContent=t("menu."+menu.id, menu.title);
    }
    if (menu.id === "onboarding") {
      hideProgress();
      runPageCleanups();
      mountedOutput = undefined;
      mountedReleases = undefined;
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
    const route = menu.id === "hub" ? zone + "/hub" : endpoints[menu.id];
    const curAppPath = appPath();
    const detail = detailOf(menu.id, curAppPath);
    const routeKey = JSON.stringify([zone, lang, menu.id, detail]);
    const sameRoute = mountedRoute === routeKey && mountedWorkspace === workspaceID;
    const reduced = Boolean(window.matchMedia?.("(prefers-reduced-motion: reduce)")?.matches);
    const ROUTE_LEAVE_MS = 110;
    let swapped = false;
    let leaveSkeletonTimer = null;
    const clearRouteLeaveState = () => {
      if (leaveSkeletonTimer) { clearTimeout(leaveSkeletonTimer); leaveSkeletonTimer = null; }
      $("nerv-view")?.classList?.remove("nerv-view-leaving");
    };
    if (!silent) {
      showNotice("");
      scheduleProgress();
      if (!sameRoute) {
        const curView = $("nerv-view");
        if (curView) {
          const hasExisting = Boolean(curView.firstElementChild) && !curView.querySelector(".nerv-skeleton-grid");
          if (hasExisting && !reduced) {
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
      const outputView = menu.id === "seats" || menu.id === "agents" || menu.id === "cases";
      const pendingOutput = outputView ? {zone, tails:new Map()} : undefined;
      fetchingOutput = pendingOutput;
      const wsQuery = workspaceID ? "&workspace_id=" + encodeURIComponent(workspaceID) : "";
      const reportQuery = menu.id==="cases" && detail ? "&report_case="+encodeURIComponent(detail) : "";
      const releaseQuery = menu.id==="releases" ? (opts.forceExternalRefresh ? "&refresh=1" : "&async=1") : "";
      const reqOpts = abortCtrl ? {signal: abortCtrl.signal} : {};
      const [body, draw] = await Promise.all([request("/api/"+route+"?zone="+zone+wsQuery+reportQuery+releaseQuery, reqOpts),screen(menu.id)]);
      if (page !== version || isAborted()) { clearRouteLeaveState(); return; }
      clearRouteLeaveState();
      hideProgress();
      const nextIdx = menus.findIndex(m => m.id === menu.id);
      const motion = computeMotion(menu.id, nextIdx, detail, silent || (opts.refreshing && sameRoute));
      const focusCase = motion === "depth-down" ? detail : (motion === "depth-up" ? lastDetail : "");

      if ((opts.livePulse && ((submitting || managerActionQueue.length > 0) || isGuideFormProtected() || (!panels.size && hasActiveFormInteractionInView()))) ||
          (opts.silent && isGuideFormProtected())) {
        if (version === page && !isAborted()) {
        navInFlight = false;
        hideProgress();
        syncDockRouteContext();
        if (menu.id === "releases" && body?.external_refreshing && !$("stream")?.classList.contains("live")) {
          queueRefresh(1500);
        }
      }
        queueRefresh(300);
        return;
      }

      const commitSwap = () => {
        if (page !== version || isAborted()) return;
        if ((opts.livePulse && ((submitting || managerActionQueue.length > 0) || isGuideFormProtected() || (!panels.size && hasActiveFormInteractionInView()))) ||
            (opts.silent && isGuideFormProtected())) {
          queueRefresh(300);
          return;
        }
        swapped = true;
        if (menu.id === "cases") {
          dockCaseBindings = new Map((body.cases || []).filter(c => c.assigned_seat && c.assigned_session).map(c => [c.case_id, c]));
          const assigned = detail && dockCaseBindings.get(detail)?.assigned_seat;
          if (!sameRoute && assigned && assigned !== dockSeatId && !$("dock-input").value && dockSeats.some(st => st.seat_id === assigned)) {
            $("dock-seat").value = assigned;
            $("dock-seat").dispatchEvent(new Event("change"));
          }
          syncDockDestination();
        }
        if (pendingOutput) mergeOutput(menu.id, body, pendingOutput.tails);
        if (fetchingOutput === pendingOutput) fetchingOutput = undefined;
        const source = JSON.stringify(body);
        const update = opts.refreshing && sameRoute && panels.size > 0;
        if (update && lastBody === source) return;
        if (!update) {
          runPageCleanups();
          $("nerv-view").replaceChildren();
        }
        $("nerv-view").dataset.screen = menu.id;
        drawSnapshot(draw, source, detail, update && opts.livePulse);
        if (!update) applyStaggerEnter($("nerv-view"));
        mountedRoute = routeKey;
        mountedWorkspace = workspaceID;
        mountedOutput = outputView ? {menu:menu.id, body, draw, detail, zone} : undefined;
        mountedReleases = menu.id === "releases" ? {body, draw, detail, zone} : undefined;
        if (!silent && (menu.id !== lastMenuId || detail !== lastDetail)) {
          window.scrollTo(0, 0);
        }
        const detailAttr = menu.id === "seats" ? "data-seat-detail" : "data-case-detail";
        const cardAttr = menu.id === "seats" ? "data-seat-card" : "data-case-id";
        if (motion === "depth-down") tagSharedCaseFocus(detailAttr, focusCase);
        else if (motion === "depth-up") tagSharedCaseFocus(cardAttr, focusCase);
        applyHierarchyLayers(reduced ? "none" : motion);
      };

      document.documentElement.dataset.transition = motion;
      if (!reduced && motion !== "none" && motion !== "initial" && typeof document.startViewTransition === "function") {
        clearSharedCaseFocus();
        const detailAttr = menu.id === "seats" ? "data-seat-detail" : "data-case-detail";
        const cardAttr = menu.id === "seats" ? "data-seat-card" : "data-case-id";
        if (motion === "depth-down") tagSharedCaseFocus(cardAttr, focusCase);
        else if (motion === "depth-up") tagSharedCaseFocus(detailAttr, focusCase);
        const vt = document.startViewTransition(commitSwap);
        vt.ready.catch(() => {});
        vt.finished.catch(() => {}).finally(() => clearSharedCaseFocus());
        await vt.updateCallbackDone.catch(() => {});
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
      }
      if (version === page && !isAborted()) {
        navInFlight = false;
        hideProgress();
        syncDockRouteContext();
        if (menu.id === "releases" && body?.external_refreshing && !$("stream")?.classList.contains("live")) {
          queueRefresh(1500);
        }
      }
    } catch (err) {
      clearRouteLeaveState();
      if (err && err.name === "AbortError") return;
      if (version === page && !isAborted()) {
        navInFlight = false;
        hideProgress();
        const curView = $("nerv-view");
        if (curView && curView.querySelector && curView.querySelector(".nerv-skeleton-grid")) {
          renderRouteErrorState(curView, err, () => render({forceExternalRefresh: opts.forceExternalRefresh}));
        }
        fail(err);
      }
    }
  }
  function computeWorkspacePickerWidthPx(label) {
    const text = String(label || "").trim();
    if (!text) return 160;
    let units = 0;
    for (const ch of text) {
      const cp = ch.codePointAt(0) || 0;
      units += cp > 0x2e7f ? 1.85 : 1;
    }
    return Math.round(Math.max(160, Math.min(380, units * 8.5 + 72)));
  }

  function syncWorkspacePickerWidth(selector, label) {
    if (!selector) return;
    selector.style.setProperty("--ws-picker-width", computeWorkspacePickerWidthPx(label) + "px");
  }

  function workspaceSwitchResetPath(curPath = appPath()) {
    const p = String(curPath || "");
    if (p.startsWith("/cases/")) return "/cases";
    if (p.startsWith("/releases/")) return "/releases";
    if (p.startsWith("/companions/") || p.startsWith("/seats/")) return "/companions";
    if (p.startsWith("/projects/")) return "/projects";
    if (p.startsWith("/hub/")) return "/hub";
    return null;
  }

  function applyMenu(data) {
    zone=data.zone;
    workspaceID=data.workspace?.workspace_id || "";
    workspaceRole=data.workspace?.role || "";
    nodeAdmin = Boolean(data.node_admin);
    activeWorkspaceName = data.workspace?.name || "";
    saveWorkspaceID(workspaceID);
    syncWorkspaceURL(true);
    syncScopeContextBadge();
    const selector = $("active-workspace");
    if (selector) {
      const options = (data.workspaces || []).map(ws => [ws.workspace_id, ws.name]);
      const placeholder = t("auth.selectWorkspace", "워크스페이스 선택");
      const allLabel = t("auth.nodeScope", "노드 전체");
      const canResetAll = Boolean(data.node_admin);
      const signature = JSON.stringify([placeholder, allLabel, options, Boolean(workspaceID), canResetAll]);
      if (selector.dataset.options !== signature) {
        const makeMdOpt = (value, label, disabled = false) => {
          const opt = document.createElement("md-select-option");
          opt.setAttribute("value", value);
          if (disabled) opt.setAttribute("disabled", "");
          if (value === workspaceID) {
            opt.setAttribute("selected", "");
            opt.selected = true;
          }
          const headline = document.createElement("div");
          headline.setAttribute("slot", "headline");
          headline.textContent = label;
          opt.append(headline);
          return opt;
        };
        const choices = options.map(([id, name]) => makeMdOpt(id, name));
        if (canResetAll) {
          choices.unshift(makeMdOpt("", workspaceID ? allLabel : placeholder));
        } else if (!workspaceID) {
          choices.unshift(makeMdOpt("", placeholder, true));
        }
        selector.replaceChildren(...choices);
        selector.dataset.options = signature;
      }
      selector.hidden = options.length === 0;
      selector.value = workspaceID;
      const selectedWs = options.find(([id]) => id === workspaceID);
      const activeWsLabel = selectedWs ? selectedWs[1] : (canResetAll ? (workspaceID ? allLabel : placeholder) : placeholder);
      syncWorkspacePickerWidth(selector, activeWsLabel);
      if (!selector.dataset.bound) {
        selector.dataset.bound = "1";
        selector.addEventListener("change", () => {
          const nextWS = selector.value;
          if (hasActiveDirtyForm() && nextWS !== workspaceID && !pending) {
            selector.value = workspaceID;
            pending = {kind: "leave_dirty", targetWorkspace: nextWS};
            $("confirm-body").textContent = t("shell.confirm.leave_dirty_body", "저장하지 않은 변경 사항이 있습니다. 페이지를 이동하면 입력 내용이 사라집니다.");
            openConfirm("shell.confirm.leave_dirty_title", "저장되지 않은 변경 사항", "shell.apply.leave_dirty", "저장하지 않고 이동", {tone: "danger"});
            return;
          }
          clearFormDirty();
          workspaceID = nextWS;
          emitSessionState();
          const chosenOpt = selector.querySelector(`md-select-option[value="${CSS.escape(workspaceID)}"]`);
          if (chosenOpt) syncWorkspacePickerWidth(selector, chosenOpt.textContent || workspaceID);
          saveWorkspaceID(workspaceID);
          const nextPath = workspaceSwitchResetPath(appPath());
          syncWorkspaceURL(false, nextPath);
          evidenceInvalidated?.("*");
    emitEvidenceInvalidated("*");
          enter(zone);
        });
      }
    }
    document.documentElement.setAttribute("data-zone", zone || "");
    onboardingStatus = data?.onboarding || null;
    menus=(data.menus || []).filter(m => Object.hasOwn(endpoints,m.id) && (m.path === "/"+m.id || (m.id === "seats" && m.path === "/companions")));
    if ($("zone").value !== zone) $("zone").value=zone;
    manager = Boolean(data.can_manage);
    canSwitchZone = Boolean(data.can_switch_zone ?? manager);
    canOperate = Boolean(data.can_operate ?? manager) && (!manager || zone === "secure");
    $("zone").disabled=!canSwitchZone;
    $("zone").hidden=!canSwitchZone;
    syncMobileContextChip(data);
    emitSessionState();
    syncAgentDockVisibility();
  }

  let mobileContextPopoverOpen = false;
  let mobileContextBound = false;

  function bindMobileContextControls() {
    if (mobileContextBound) return;
    const chip = $("mobile-context-chip");
    const pop = $("mobile-context-popover");
    if (!chip || !pop) return;
    mobileContextBound = true;
    chip.addEventListener("click", evt => {
      evt.stopPropagation();
      toggleMobileContextPopover();
    });
    const zoneList = $("mobile-context-zone-list");
    if (zoneList) {
      zoneList.addEventListener("click", evt => {
        const btn = evt.target && evt.target.closest ? evt.target.closest(".mobile-context-zone-btn") : null;
        if (!btn || btn.disabled) return;
        const nextZone = btn.getAttribute("data-zone-value") || "";
        closeMobileContextPopover();
        if (!nextZone || nextZone === zone) return;
        const zoneSel = $("zone");
        if (zoneSel) zoneSel.value = nextZone;
        enter(nextZone);
      });
    }
    document.addEventListener("click", evt => {
      if (!mobileContextPopoverOpen) return;
      const anchor = chip.closest ? chip.closest(".mobile-context-anchor") : null;
      if (anchor && anchor.contains(evt.target)) return;
      closeMobileContextPopover();
    });
    document.addEventListener("keydown", evt => {
      if (evt.key === "Escape" && mobileContextPopoverOpen) closeMobileContextPopover();
    });
  }

  function openMobileContextPopover() {
    const pop = $("mobile-context-popover");
    const chip = $("mobile-context-chip");
    if (!pop) return;
    if (typeof closeBgOpsPopover === "function") closeBgOpsPopover();
    if (typeof closeInboxDrawer === "function") closeInboxDrawer({skipDockRestore: true});
    if (typeof dockOpen !== "undefined" && dockOpen && typeof setDockDrawerOpen === "function" && window.innerWidth <= 960) {
      setDockDrawerOpen(false);
    }
    mobileContextPopoverOpen = true;
    pop.hidden = false;
    pop.setAttribute("data-popover-state", NERV_ENUMS.POPOVER_STATE.OPEN);
    if (chip) {
      chip.setAttribute("aria-expanded", "true");
      chip.setAttribute("data-popover-state", NERV_ENUMS.POPOVER_STATE.OPEN);
    }
  }

  function closeMobileContextPopover() {
    const pop = $("mobile-context-popover");
    const chip = $("mobile-context-chip");
    mobileContextPopoverOpen = false;
    if (pop) {
      pop.hidden = true;
      pop.setAttribute("data-popover-state", NERV_ENUMS.POPOVER_STATE.CLOSED);
    }
    if (chip) {
      chip.setAttribute("aria-expanded", "false");
      chip.setAttribute("data-popover-state", NERV_ENUMS.POPOVER_STATE.CLOSED);
    }
  }

  function toggleMobileContextPopover() {
    if (mobileContextPopoverOpen) closeMobileContextPopover();
    else openMobileContextPopover();
  }

  function syncMobileContextChip(data) {
    bindMobileContextControls();
    const chip = $("mobile-context-chip");
    const iconEl = $("mobile-context-zone-icon");
    const labelEl = $("mobile-context-label");
    const wsSec = $("mobile-context-ws-section");
    const wsList = $("mobile-context-ws-list");
    const zoneSec = $("mobile-context-zone-section");
    const zoneList = $("mobile-context-zone-list");
    if (!chip) return;

    const workspaces = Array.isArray(data?.workspaces) ? data.workspaces : [];
    const hasWorkspaces = workspaces.length > 0;
    const canResetAll = Boolean(data?.node_admin);
    const activeZone = zone === NERV_ENUMS.ZONE.OPEN ? NERV_ENUMS.ZONE.OPEN : NERV_ENUMS.ZONE.SECURE;
    const zoneLabel = activeZone === NERV_ENUMS.ZONE.OPEN
      ? t("shell.zone.open", "개방 구역")
      : t("shell.zone.secure", "보안 구역");
    const allLabel = t("auth.nodeScope", "노드 전체");
    const selectedWs = workspaces.find(ws => ws.workspace_id === workspaceID);
    const chipLabel = selectedWs
      ? selectedWs.name
      : (hasWorkspaces ? (canResetAll ? allLabel : t("auth.selectWorkspace", "워크스페이스 선택")) : zoneLabel);

    chip.hidden = !hasWorkspaces && !canSwitchZone;
    chip.setAttribute("data-zone", activeZone);
    chip.setAttribute("data-workspace-id", workspaceID || "");
    const popState = mobileContextPopoverOpen ? NERV_ENUMS.POPOVER_STATE.OPEN : NERV_ENUMS.POPOVER_STATE.CLOSED;
    chip.setAttribute("data-popover-state", popState);
    const pop = $("mobile-context-popover");
    if (pop) pop.setAttribute("data-popover-state", popState);
    if (labelEl) labelEl.textContent = chipLabel;
    if (iconEl) {
      iconEl.innerHTML = activeZone === "open"
        ? '<svg class="fa-icon" viewBox="0 0 512 512" aria-hidden="true"><path fill="currentColor" d="M352 256c0 22.2-1.2 43.6-3.3 64l-185.4 0c-2.2-20.4-3.3-41.8-3.3-64s1.2-43.6 3.3-64l185.4 0c2.2 20.4 3.3 41.8 3.3 64zm28.8-64l123.1 0c5.3 20.5 8.1 41.9 8.1 64s-2.8 43.5-8.1 64l-123.1 0c2.1-20.6 3.2-42 3.2-64s-1.1-43.4-3.2-64zm112.6-32l-116.7 0c-10-63.9-29.8-117.4-55.3-151.6c78.3 20.7 142 77.5 171.9 151.6zm-149.1 0l-176.6 0c6.1-36.4 15.5-68.6 27-94.7c10.5-23.6 22.2-40.7 33.5-51.5C239.4 3.2 248.7 0 256 0s16.6 3.2 27.8 13.8c11.3 10.8 23 27.9 33.5 51.5c11.6 26 20.9 58.2 27 94.7zm-209 0L18.6 160C48.6 85.9 112.2 29.1 190.6 8.4C165.1 42.6 145.3 96.1 135.3 160zM8.1 192l123.1 0c-2.1 20.6-3.2 42-3.2 64s1.1 43.4 3.2 64L8.1 320C2.8 299.5 0 278.1 0 256s2.8-43.5 8.1-64zM194.7 446.6c-11.6-26-20.9-58.2-27-94.6l176.6 0c-6.1 36.4-15.5 68.6-27 94.6c-10.5 23.6-22.2 40.7-33.5 51.5C272.6 508.8 263.3 512 256 512s-16.6-3.2-27.8-13.8c-11.3-10.8-23-27.9-33.5-51.5zM135.3 352c10 63.9 29.8 117.4 55.3 151.6C112.2 482.9 48.6 426.1 18.6 352l116.7 0zm358.1 0c-30 74.1-93.6 130.9-171.9 151.6c25.5-34.2 45.2-87.7 55.3-151.6l116.7 0z"/></svg>'
        : '<svg class="fa-icon" viewBox="0 0 512 512" aria-hidden="true"><path fill="currentColor" d="M267.6 4.5L256 0 244.5 4.5 37 85 17.8 92.5 16.6 113c-2.9 49.9 4.9 126.3 37.3 200.9 32.7 75.3 91 150 189.4 192.6l12.7 5.5 12.7-5.5c98.4-42.6 156.7-117.3 189.4-192.6 32.4-74.7 40.2-151 37.3-200.9L494.3 92.5 475.1 85 267.6 4.5zM256 68.7l0 0 176 68.3c-.5 40.9-8.8 96.8-32.6 151.5-26.2 60.3-70.6 118-143.5 153.5l0-373.2z"/></svg>';
    }

    if (wsSec && wsList) {
      wsSec.hidden = !hasWorkspaces;
      wsList.replaceChildren();
      if (hasWorkspaces) {
        const makeWsBtn = (val, text, selected) => {
          const btn = document.createElement("button");
          btn.type = "button";
          btn.className = "mobile-context-ws-btn" + (selected ? " is-active" : "");
          btn.setAttribute("role", "option");
          btn.setAttribute("aria-selected", selected ? "true" : "false");
          btn.setAttribute("data-workspace-value", val);
          const lbl = document.createElement("span");
          lbl.className = "mobile-context-ws-name";
          lbl.textContent = text;
          btn.append(lbl);
          if (selected) {
            const chk = document.createElement("span");
            chk.className = "mobile-context-ws-check";
            chk.textContent = "✓";
            btn.append(chk);
          }
          btn.addEventListener("click", () => {
            closeMobileContextPopover();
            const selector = $("active-workspace");
            if (selector && val !== workspaceID) {
              selector.value = val;
              selector.dispatchEvent(new Event("change", {bubbles: true}));
            }
          });
          return btn;
        };
        if (canResetAll) {
          wsList.append(makeWsBtn("", allLabel, !workspaceID));
        }
        for (const ws of workspaces) {
          wsList.append(makeWsBtn(ws.workspace_id, ws.name || ws.workspace_id, ws.workspace_id === workspaceID));
        }
        if (nodeAdmin || manager) {
          const addBtn = document.createElement("button");
          addBtn.type = "button";
          addBtn.className = "mobile-context-ws-btn is-action";
          addBtn.textContent = t("shell.mobileContext.newWorkspace", "+ 새 워크스페이스");
          addBtn.addEventListener("click", () => {
            closeMobileContextPopover();
            go("/workspaces/new");
          });
          wsList.append(addBtn);
        }
      }
    }

    if (zoneSec && zoneList) {
      zoneSec.hidden = !canSwitchZone;
      for (const btn of zoneList.querySelectorAll(".mobile-context-zone-btn")) {
        const val = btn.getAttribute("data-zone-value") || "";
        const isCurrent = val === activeZone;
        btn.classList.toggle("is-active", isCurrent);
        btn.setAttribute("aria-checked", isCurrent ? "true" : "false");
        btn.disabled = !canSwitchZone;
      }
    }
  }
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
    if ((opts.livePulse && ((submitting || managerActionQueue.length > 0) || isGuideFormProtected() || (!panels.size && hasActiveFormInteractionInView()))) ||
        (opts.silent && isGuideFormProtected())) {
      queueRefresh(300);
      return;
    }
    const current=epoch, reqZone=zone;
    try {
      const data=await request("/api/menus?zone="+reqZone);
      if (current!==epoch || zone!==reqZone) return;
      applyMenu(data);
      if (!opts.livePulse) refreshDockSeats({incremental:true});
      if ((opts.livePulse && (isGuideFormProtected() || (!panels.size && hasActiveFormInteractionInView()))) ||
          (opts.silent && isGuideFormProtected())) {
        queueRefresh(300);
        return;
      }
      if (opts.livePulse && lastMenuId === "settings") drawMenu();
      else {
        await render({silent: opts.silent !== false, livePulse: Boolean(opts.livePulse), refreshing:true, forceExternalRefresh: Boolean(opts.forceExternalRefresh)});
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
    el.textContent = connected ? t("shell.stream.live", "실시간 연결") : t("shell.stream.reconnecting", "다시 연결 중");
  }
  // WebSocket stream: one-time ticket (browsers cannot send X-Nerv-Token on upgrade) -> /api/stream -> resume.
  async function startStream(current, streamZone) {
    connection?.abort();
    let delay=1000, ws=null, aborted=false, resumeFailed=false;
    const cursors={};
    const RESUME_LIMIT=3584;
    const wsAbort$ = rx ? new rx.Subject() : null;
    connection={abort(){ aborted=true; wsAbort$?.next(); wsAbort$?.complete(); try { ws?.close(); } catch { /* already closed */ } }};
    const alive=()=>!aborted && current===epoch && zone===streamZone;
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
      if (env.type === "stream.output" || /^(seat|peer)\./.test(env.type)) queueDockLiveRefresh();
      if (liveEvents) liveEvents.next(env);
      else if (isRelevant(env)) queueRefresh();
    };
    while (alive()) {
      await new Promise(done => {
        request("/api/stream/ticket?zone="+streamZone,{method:"POST"}).then(t => {
          if (!alive()) return done();
          const proto = location.protocol==="https:" ? "wss:" : "ws:";
          ws = new WebSocket(proto+"//"+location.host+BASE+"/api/stream?ticket="+encodeURIComponent(t.ticket));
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
              ready=true;
              streamState(true); streamStatus?.next({state:"live", zone:streamZone}); delay=1000;
              queueDockLiveRefresh();
              queueRefresh();
              return;
            }
            if (m.type === "stream.resync") { streamStatus?.next({state:"resyncing", zone:streamZone}); queueDockLiveRefresh(); queueRefresh(); return; }
            if (m.stream && typeof m.seq === "number") {
              if (cursors[m.stream] >= m.seq) return;
              cursors[m.stream] = m.seq;
            }
            if (m.type === "operation.progress") {
              receiveOperationProgress(m);
              return;
            }
            if (m.type === "dock.ui_guide") {
              receiveDockUIGuide(m);
              return;
            }
            if (m.type === "stream.output" && Array.isArray(m.tails)) {
              receiveOutput(m);
              return;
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
      if (!alive()) return;
      streamState(false); streamStatus?.next({state:"offline", zone:streamZone});
      if (rx && wsAbort$) {
        await new Promise(resolve => {
          rx.timer(delay).pipe(rx.takeUntil(wsAbort$)).subscribe({ next: resolve, complete: resolve });
        });
      } else {
        await new Promise(r=>setTimeout(r,delay));
      }
      delay=Math.min(15000,delay*2);
    }
  }
  async function enter(selected) {
    const current=++epoch, prevZone=zone, prevMenus=menus;
    zone=""; menus=[]; $("refresh").disabled=true;
    if (activeRenderAbort && !activeRenderAbort.signal.aborted) {
      try { activeRenderAbort.abort(); } catch { /* ignore */ }
    }
    pending=null; closeConfirm();
    streamState(false);
    connection?.abort(); resetLive(); cancelQueuedRefresh(); cancelDockLiveRefresh();
    resetAgentDock();
    clearPage(); clearNav();
    $("heading").textContent=t("shell.connecting","연결 중");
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
      applyMenu(data); refreshDockSeats(); $("refresh").disabled=false;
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
