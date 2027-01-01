// The shell owns credentials, navigation and the single stream for this tab.
// Screen modules receive only the JSON for the currently authorized view.
(() => {
  "use strict";
  const $ = id => document.getElementById(id);
  const BASE = (window.__nervBase || document.documentElement.dataset.nervBase || "").replace(/\/+$/, "");
  window.__nervBase = BASE;
  const INITIAL_DOCUMENT_TITLE = String(document.title || "");
  function isDemoConsole() {
    const demoWord = t("shell.title.demo", "데모");
    return Boolean(
      (demoWord && INITIAL_DOCUMENT_TITLE.includes(demoWord)) ||
      /\bdemo\b/i.test(INITIAL_DOCUMENT_TITLE) ||
      $("demo-banner") ||
      document.querySelector('script[src*="demo-mock"]')
    );
  }
  function appPath() {
    if (typeof window.__nervPath === "function") return window.__nervPath();
    let p = location.pathname;
    if (BASE && (p === BASE || p.startsWith(BASE + "/"))) p = p.slice(BASE.length);
    if (p.length > 1 && p.endsWith("/")) p = p.slice(0, -1);
    if (p === "" || p === "/index.html" || p === "/404.html") p = "/";
    return p;
  }
  const endpoints = {
    dashboard:"dashboard",
    projects:"workspace/projects", inbox:"inbox", cases:"cases", seats:"seats", releases:"releases",
    agents:"agents", routines:"routines/runs", hub:"hub", cost:"telemetry/usage", settings:"settings"
  };
  const sections = {
    dashboard:"DASHBOARD",
    projects:"PROJECTS", inbox:"DECISIONS", cases:"WORK", seats:"COMPANIONS", releases:"RELEASES",
    agents:"RUNTIMES", routines:"ROUTINES", hub:"ARTIFACTS", cost:"TELEMETRY", settings:"SETTINGS", onboarding:"ONBOARDING"
  };
  // Shared domain & UI data-* Enum constants (CASE-NERV-820)
  const NERV_ENUMS = Object.freeze({
    ZONE: Object.freeze({ SECURE: "secure", OPEN: "open" }),
    POPOVER_STATE: Object.freeze({ OPEN: "open", CLOSED: "closed" }),
    DOCK_STATE: Object.freeze({ OPEN: "open", CLOSED: "closed" }),
    CASE_STATE: Object.freeze({
      TRIAGE: "triage",
      INVESTIGATING: "investigating",
      COORDINATING: "coordinating",
      CELL_RUNNING: "cell_running",
      BLOCKED_ON_DECISION: "blocked_on_decision",
      AT_RISK: "at_risk",
      VERIFIED: "verified",
      CLOSED: "closed",
    }),
    DECISION_KIND: Object.freeze({
      CASE_PROPOSE: "case_propose",
      CASE_PROPOSAL: "case_proposal",
      DEPLOY_APPROVE: "deploy_approve",
      MILESTONE_WAIVE: "milestone_waive",
      RELEASE_FAILURE_TRIAGE: "release_failure_triage",
      AGENT_CLARIFY: "agent_clarify",
      DECLASSIFY: "declassify",
      PROTECTED_PATHS: "protected_paths",
      PACT_RATIFY: "pact_ratify",
    }),
    RELEASE_STATE: Object.freeze({
      PLANNING: "planning",
      TESTING: "testing",
      READY: "ready",
      DEPLOYING: "deploying",
      RELEASED: "released",
      ROLLING_BACK: "rolling_back",
      ROLLED_BACK: "rolled_back",
      ABORTED: "aborted",
    }),
    WORKLOAD_COL: Object.freeze({ QUEUED: "queued", RUNNING: "running", DONE: "done" }),
    WORK_KIND: Object.freeze({ CASE: "case", ROUTINE: "routine" }),
    MILESTONE_STATUS: Object.freeze({
      BLOCKED: "blocked",
      PENDING: "pending",
      RUNNING: "running",
      PASSED: "passed",
      FAILED: "failed",
      WAIVED: "waived",
    }),
    MILESTONE_MODE: Object.freeze({
      CI_AUTO: "ci_auto",
      SCRIPT: "script",
      AGENT_AUTO: "agent_auto",
      MANUAL: "manual",
    }),
    RISK_TIER: Object.freeze({
      LOW: "low",
      MEDIUM: "medium",
      HIGH: "high",
    }),
    ROUTINE_STATUS: Object.freeze({
      IDLE: "idle",
      RUNNING: "running",
      OK: "ok",
      BACKOFF: "backoff",
      PAUSED: "paused",
      DISABLED: "disabled",
    }),
    ENVIRONMENT_KIND: Object.freeze({
      STAGING: "staging",
      PRODUCTION: "production",
      POST_RELEASE: "post_release",
    }),
  });
  const modules = new Map();
  const loading = new Map();
  let token = "", zone = "", manager = false, menus = [], epoch = 0, page = 0;
  let onboardingStatus = null;
  let openUserManagement;
  let workspaceID = "", workspaceRole = "";
  let externalLogin = false, canOperate = false, canSwitchZone = false;
  let lastMenuId = "", lastMenuIdx = -1, lastDetail = "", lastMainPath = "", syncPulseTimer, progressTimer;
  let connection, pending, submitting = false, evidenceInvalidated, navInFlight = false;

  // Font Awesome Pro+ 7.3.1 Sharp Regular (unselected) & Sharp Solid (selected) M3 destination pairs,
  // sourced from single-source-of-truth window.__nervIcons (generated from vendor/fontawesome/).
  const _faPair = (name, fb) => (window.__nervIcons && window.__nervIcons.pair(name)) || fb;
  const _faOne = (name, style, fb) => {
    const e = window.__nervIcons && window.__nervIcons.get(name, style);
    return e ? [e.viewBox, e.path] : fb;
  };
  const MENU_ICONS = {
    dashboard: [
      "0 0 24 24",
      "M2 2h9v12H2zm2 2v8h5V4zm9-2h9v7h-9zm2 2v3h5V4zM2 16h9v6H2zm2 2v2h5v-2zm9-7h9v11h-9zm2 2v7h5v-7z",
      "M2 2h9v12H2zm11 0h9v7h-9zM2 16h9v6H2zm11-5h9v11h-9z"
    ],
    inbox: _faPair("inbox"),
    cases: _faPair("folder-open"),
    hub: _faPair("box-archive"),
    seats: _faPair("users"),
    releases: _faPair("rocket"),
    agents: _faPair("server"),
    cost: _faPair("chart-column"),
    settings: _faPair("gears")
  };
  MENU_ICONS.projects = MENU_ICONS.cases;
  MENU_ICONS.onboarding = _faPair("compass-drafting");

  const CONFIRM_ICONS = {
    decision: _faOne("shield-check", "solid"),
    prune: _faOne("trash-can", "regular"),
    deploy: _faOne("rocket", "solid"),
    rollback: _faOne("rotate-left", "regular")
  };

  // i18n (handbook LabelSharing pattern): merged build/i18n/language.<locale>.json, shared as window.__nerv_labels
  // so GWT screen modules (ui-components Labels) read the same pack. Every lookup carries its Korean fallback.
  const LOCALES = ["ko", "en"];
  let lang = "ko", labels = {};
  function pickLang() {
    try { const saved = localStorage.getItem("nerv.lang"); if (LOCALES.includes(saved)) return saved; } catch { /* storage blocked */ }
    return (navigator.language || "").toLowerCase().startsWith("en") ? "en" : "ko";
  }
  function t(key, fallback, vars) {
    let text = Object.hasOwn(labels, key) ? String(labels[key]) : fallback;
    if (vars) for (const [k, v] of Object.entries(vars)) text = text.split("{" + k + "}").join(String(v));
    return text;
  }
  function applyStaticLabels() {
    for (const el of document.querySelectorAll("[data-i18n]")) {
      if (el.dataset.i18nFallback === undefined) el.dataset.i18nFallback = el.textContent;
      el.textContent = t(el.dataset.i18n, el.dataset.i18nFallback);
    }
    for (const [attr, data] of [["label", "i18nLabel"], ["aria-label", "i18nAriaLabel"], ["placeholder", "i18nPlaceholder"], ["title", "i18nTitle"]]) {
      for (const el of document.querySelectorAll("[data-" + data.replace(/[A-Z]/g, c => "-" + c.toLowerCase()) + "]")) {
        const fb = "i18nFallback" + attr.replace("-", "");
        if (el.dataset[fb] === undefined) el.dataset[fb] = el.getAttribute(attr) || "";
        const nextVal = t(el.dataset[data], el.dataset[fb]);
        el.setAttribute(attr, nextVal);
        if (attr === "label" && "label" in el) el.label = nextVal;
      }
    }
    for (const sel of document.querySelectorAll(".lang-select")) sel.value = lang;
    renderThemeToggles();
    if (typeof syncScopeContextBadge === "function") syncScopeContextBadge();
  }
  // Theme (handbook ThemeToggle pattern): <html color-theme="light|dark"> + localStorage nerv.theme.
  // Without a saved choice the attribute stays unset and CSS follows prefers-color-scheme.
  const ICON_SUN = _faOne("sun-bright", "solid");
  const ICON_MOON = _faOne("moon", "solid");
  const systemDark = () => Boolean(window.matchMedia?.("(prefers-color-scheme: dark)")?.matches);
  function effectiveTheme() {
    const attr = document.documentElement.getAttribute("color-theme");
    return attr === "light" || attr === "dark" ? attr : (systemDark() ? "dark" : "light");
  }
  function renderThemeToggles() {
    const dark = effectiveTheme() === "dark";
    const label = dark ? t("theme.switch_to_light","라이트 테마로 전환") : t("theme.switch_to_dark","다크 테마로 전환");
    const spec = dark ? ICON_SUN : ICON_MOON;
    for (const btn of document.querySelectorAll(".theme-toggle")) {
      const svg = document.createElementNS("http://www.w3.org/2000/svg","svg");
      svg.setAttribute("viewBox", spec[0]); svg.setAttribute("aria-hidden","true"); svg.setAttribute("class","fa-icon");
      const path = document.createElementNS("http://www.w3.org/2000/svg","path");
      path.setAttribute("fill","currentColor"); path.setAttribute("d", spec[1]); svg.append(path);
      btn.replaceChildren(svg);
      btn.setAttribute("aria-label",label); btn.title = label; btn.dataset.mode = dark ? "dark" : "light";
      const tip = $(btn.id + "-tip");
      if (tip) tip.text = label;
    }
    const sb = $("snackbar");
    if (sb) sb.closeLabel = t("shell.close", "닫기");
  }
  function applySavedTheme() {
    let saved = null;
    try { saved = localStorage.getItem("nerv.theme"); } catch { /* storage blocked */ }
    if (saved === "light" || saved === "dark") document.documentElement.setAttribute("color-theme", saved);
    else document.documentElement.removeAttribute("color-theme");
  }
  let themeTransitionTimer;
  let shadowThemeSheet = null;
  function getShadowThemeSheet() {
    if (shadowThemeSheet || typeof CSSStyleSheet === "undefined") return shadowThemeSheet;
    shadowThemeSheet = new CSSStyleSheet();
    shadowThemeSheet.replaceSync(`
      :host, *, *::before, *::after {
        transition:
          background-color 520ms cubic-bezier(0.22, 1, 0.36, 1),
          color 520ms cubic-bezier(0.22, 1, 0.36, 1),
          border-color 520ms cubic-bezier(0.22, 1, 0.36, 1),
          box-shadow 520ms cubic-bezier(0.22, 1, 0.36, 1),
          fill 520ms cubic-bezier(0.22, 1, 0.36, 1),
          stroke 520ms cubic-bezier(0.22, 1, 0.36, 1) !important;
      }
    `);
    return shadowThemeSheet;
  }
  function toggleTheme() {
    const next = effectiveTheme() === "dark" ? "light" : "dark";
    const reducedMotion = Boolean(window.matchMedia?.("(prefers-reduced-motion: reduce)")?.matches);
    const touchedRoots = [];
    const sheet = !reducedMotion ? getShadowThemeSheet() : null;
    if (!reducedMotion) {
      clearTimeout(themeTransitionTimer);
      document.documentElement.classList.add("theme-transitioning");
      if (sheet) {
        for (const el of document.querySelectorAll("*")) {
          const sr = el.shadowRoot;
          if (sr && Array.isArray(sr.adoptedStyleSheets) && !sr.adoptedStyleSheets.includes(sheet)) {
            sr.adoptedStyleSheets = [...sr.adoptedStyleSheets, sheet];
            touchedRoots.push(sr);
          }
        }
      }
      void document.documentElement.offsetWidth;
    }
    document.documentElement.setAttribute("color-theme", next);
    try { localStorage.setItem("nerv.theme", next); } catch { /* storage blocked */ }
    renderThemeToggles();
    emitPrefsState();
    if (!reducedMotion) {
      themeTransitionTimer = setTimeout(() => {
        document.documentElement.classList.remove("theme-transitioning");
        if (sheet) {
          for (const sr of touchedRoots) {
            sr.adoptedStyleSheets = sr.adoptedStyleSheets.filter(s => s !== sheet);
          }
        }
      }, 560);
    }
  }
  function getScanline() {
    let saved = null;
    try {
      saved = localStorage.getItem("nerv.scanline");
      if (saved === null) saved = localStorage.getItem("nerv.hazardBar");
    } catch { /* storage blocked */ }
    return saved !== "off" && saved !== "false";
  }
  function applySavedScanline() {
    document.documentElement.setAttribute("data-scanline", getScanline() ? "on" : "off");
  }
  function setScanline(enabled) {
    const next = Boolean(enabled);
    document.documentElement.setAttribute("data-scanline", next ? "on" : "off");
    try {
      localStorage.setItem("nerv.scanline", next ? "on" : "off");
      localStorage.removeItem("nerv.hazardBar");
    } catch { /* storage blocked */ }
    emitPrefsState();
  }
  applySavedTheme();
  applySavedScanline();
  window.addEventListener("storage", e => {
    if (e.key === "nerv.scanline" || e.key === "nerv.hazardBar") applySavedScanline();
  });

  let labelRequest = 0;
  async function loadLabels(next) {
    const request = ++labelRequest;
    if (next !== lang) cancelActiveGuide("locale");
    let pack = {};
    try {
      const res = await fetch(BASE + "/i18n/language." + next + ".json", {credentials:"omit", cache:"no-store"});
      if (res.ok) pack = await res.json();
    } catch { /* fall back to built-in Korean */ }
    if (request !== labelRequest) return;
    labels = pack && typeof pack === "object" ? pack : {};
    lang = next;
    window.__nerv_labels = Object.freeze({...labels});
    if (typeof NervPackageLoader !== "undefined" && typeof NervPackageLoader.reloadLoadedFeatureI18n === "function") {
      await NervPackageLoader.reloadLoadedFeatureI18n(lang);
    }
    document.documentElement.lang = lang;
    applyStaticLabels();
    if (!zone && typeof syncDocumentTitle === "function") syncDocumentTitle({signedOut: true});
    emitPrefsState();
  }
  async function setLang(next) {
    if (!LOCALES.includes(next) || next === lang) { applyStaticLabels(); return; }
    try { localStorage.setItem("nerv.lang", next); } catch { /* storage blocked */ }
    await loadLabels(next);
    if (zone && typeof workspacePackages !== "undefined") await workspacePackages.sync();
    if (zone) { drawMenu(); await render({silent:true}); streamState($("stream").classList.contains("live")); }
  }

  // Unified realtime event hub (WEB_UI.md §3.3). The shell owns the single WebSocket and republishes zone-projected
  // envelopes on RxJS subjects; GWT screen modules subscribe to the same objects through sayaya-rx (dev.sayaya.Rx),
  // which binds natively to this global rxjs namespace.
  const rx = window.rxjs;
  const liveEvents = rx ? new rx.Subject() : null;
  const streamStatus = rx ? new rx.BehaviorSubject({state:"offline", zone:""}) : null;
  const prefsSubject = rx ? new rx.BehaviorSubject({lang: lang || "ko", theme: effectiveTheme(), scanline: getScanline()}) : null;
  const sessionSubject = rx ? new rx.BehaviorSubject({zone: "", workspace: "", canManage: false, canOperate: false}) : null;
  const routeSubject = rx ? new rx.BehaviorSubject({path: appPath(), menuId: "", detail: "", query: location.search || ""}) : null;
  const contextSubject = rx ? new rx.BehaviorSubject({workspace: "", zone: "", route: appPath(), role: "", dirty: false}) : null;
  const navIntent$ = rx ? new rx.Subject() : null;
  const sessionEnd$ = rx ? new rx.Subject() : null;
  const evidenceInvalidationsSubject = rx ? new rx.Subject() : null;
  const refreshRequests$ = rx ? new rx.Subject() : null;
  const refreshCancel$ = rx ? new rx.Subject() : null;
  const dockLiveRefreshRequests$ = rx ? new rx.Subject() : null;
  const dockLiveRefreshCancel$ = rx ? new rx.Subject() : null;
  function emitPrefsState() {
    prefsSubject?.next({lang: lang || "ko", theme: effectiveTheme(), scanline: getScanline()});
  }
  function emitContextState(overrides = {}) {
    if (!contextSubject) return;
    const prev = contextSubject.getValue() || {};
    const next = {
      workspace: overrides.workspace !== undefined ? String(overrides.workspace || "") : String(workspaceID || ""),
      zone: overrides.zone !== undefined ? String(overrides.zone || "") : String(zone || ""),
      route: overrides.route !== undefined ? String(overrides.route || "/") : String(appPath() || "/"),
      role: overrides.role !== undefined ? String(overrides.role || "") : String(workspaceRole || (manager ? "admin" : "")),
      dirty: overrides.dirty !== undefined
        ? Boolean(overrides.dirty)
        : (typeof hasActiveDirtyForm === "function" ? hasActiveDirtyForm() : Boolean(prev.dirty))
    };
    if (prev.workspace === next.workspace &&
        prev.zone === next.zone &&
        prev.route === next.route &&
        prev.role === next.role &&
        prev.dirty === next.dirty) {
      return;
    }
    contextSubject.next(next);
  }
  function emitSessionState() {
    sessionSubject?.next({
      zone: zone || "",
      workspace: workspaceID || "",
      canManage: Boolean(manager || workspaceRole === "admin"),
      canOperate: Boolean(manager || workspaceRole === "admin" || workspaceRole === "operator")
    });
    emitContextState();
  }
  function emitRouteState(path, menuId, detail) {
    routeSubject?.next({
      path: String(path || appPath()),
      menuId: String(menuId || lastMenuId || ""),
      detail: String(detail || lastDetail || ""),
      query: location.search || ""
    });
    emitContextState({route: String(path || appPath())});
  }
  function emitEvidenceInvalidated(scope) {
    evidenceInvalidationsSubject?.next(String(scope || "*"));
  }
  const RESET = {};
  const liveResets = rx ? new rx.Subject() : null;
  const sliceOf = (re, key) => {
    const slice = new rx.BehaviorSubject({});
    rx.merge(liveEvents.pipe(rx.filter(e => re.test(e.type))), liveResets)
      .pipe(rx.scan((acc, e) => e === RESET ? {} : ({...acc, [key(e)]: {type:e.type, seq:e.seq, data:e.data || {}}}), {}))
      .subscribe(slice);
    return slice;
  };
  function resetLive() {
    invalidateInboxRead();
    liveResets?.next(RESET);
    streamStatus?.next({state:"offline", zone:""});
    emitSessionState();
  }
  if (rx) {
    window.__nerv_events = liveEvents;
    window.__nerv_stream_status = streamStatus;
    window.__nerv_prefs$ = prefsSubject;
    window.__nerv_session$ = sessionSubject;
    window.__nerv_route$ = routeSubject;
    window.__nerv_context$ = contextSubject;
    window.__nerv_nav_intent$ = navIntent$;
    window.__nerv_session_end$ = sessionEnd$;
    window.__nerv_evidence_invalidations$ = evidenceInvalidationsSubject;
    window.__nerv_slice_cases = sliceOf(/^(case|hill|cell|gate|evidence)\.|^stream\.output$/, e => e.case_id || e.stream || e.type);
    window.__nerv_slice_inbox = sliceOf(/^decision\./, e => (e.data && e.data.decision_id) || e.stream + ":" + e.seq);
    window.__nerv_slice_agents = sliceOf(/^(delegate|seat|cell|gate|hill|case|scheduler|routine|issue|release)\.|^stream\.output$/, e => (e.data && (e.data.seat_id || e.data.delegate)) || e.case_id || e.stream + ":" + e.seq);
    window.__nerv_slice_releases = sliceOf(/^(release|milestone|deploy|issue|feedback)\./, e => (e.data && (e.data.release_id || e.data.milestone_id)) || e.stream + ":" + e.seq);
  }
  const relevantTo = {
    inbox: /^(node\.catalog|decision|pact|artifact|doc)\./, cases: /^(case|hill|cell|gate|evidence|decision|pact|doc|retro|issue|scheduler|routine)\.|^stream\.output$/,
    agents: /^(delegate|seat|cell|gate|hill|case|scheduler|routine|issue|release)\.|^stream\.output$/, seats: /^(seat|node\.catalog|dossier|reflection|dream|routine|case)\.|^stream\.output$/,
    hub: /^artifact\./, releases: /^(release|issue|feedback)\./,
    cost: /^(cell|gate|decision|case|release|seat)\./, settings: /^(connector|seat)\./
  };
  const isRelevant = e => e.type !== "stream.output" && (e.type==="node.catalog.changed" || /^decision\./.test(e.type) || Boolean(relevantTo[lastMenuId]?.test(e.type)));
  if (rx) {
    liveEvents.pipe(rx.filter(isRelevant), rx.auditTime(250))
      .subscribe(e => { if (zone) refresh({silent:true, livePulse:true, screenOnly: /^(seat|peer)\./.test(e.type)}); });
    liveEvents.pipe(rx.filter(e => e && e.type === "capability.updated"))
      .subscribe(e => {
        etagCache.clear();
        if (typeof syncHostCapabilitiesManifest === "function") {
          syncHostCapabilitiesManifest({ force: true });
        }
        if (typeof NervSettingsCapabilities !== "undefined") {
          NervSettingsCapabilities.handleCapabilityUpdatedEvent(e.data || e);
        }
      });
  }

  // CASE-NERV-1288: Explicit bridge for lazy-loaded feature JS bundles (same-origin /packages/*)
  if (typeof window !== "undefined") {
    window.__nervPackageBridge = Object.freeze({
      request: (path, options) => request(path, options),
      t: (key, fallback, params) => t(key, fallback, params),
      showToast: (msg, opts) => (typeof showToast === "function" ? showToast(msg, opts) : undefined),
      getZone: () => zone,
      getWorkspaceId: () => workspaceID,
      getLang: () => lang
    });
  }

  let hostCapSyncKey = "";
  async function syncHostCapabilitiesManifest(opts = {}) {
    if (!zone || typeof NervExtensionRegistry === "undefined" || typeof NervExtensionRegistry.applyHostPackageManifest !== "function") return null;
    const key = `${zone}|${workspaceID || ""}`;
    if (!opts.force && hostCapSyncKey === key) return null;
    hostCapSyncKey = key;
    const qs = `?zone=${encodeURIComponent(zone)}` + (workspaceID ? `&workspace_id=${encodeURIComponent(workspaceID)}` : "");
    try {
      const data = await request("/api/capabilities" + qs, { skipEtag: Boolean(opts.force) });
      if (data && typeof data === "object" && Array.isArray(data.features)) {
        return NervExtensionRegistry.applyHostPackageManifest(data);
      }
    } catch (_) {
      // Legacy servers without /api/capabilities stay compatible via /api/menus manifest.
    }
    return null;
  }

  const etagCache = new Map();
  async function request(path, options = {}) {
    const reqUrl = path.startsWith("/") ? BASE + path : path;
    const includeWS = Boolean(workspaceID);
    const method = (options.method || "GET").toUpperCase();
    const isGet = method === "GET" && !options.skipEtag;
    const cacheKey = isGet ? `${workspaceID || ""}|${token ? "auth" : "anon"}|${reqUrl}` : "";
    const cached = isGet ? etagCache.get(cacheKey) : null;
    const headers = {
      ...(includeWS ? {"X-Nerv-Workspace":workspaceID} : {}),
      ...(token ? {"X-Nerv-Token":token} : {}),
      ...(cached && cached.etag ? {"If-None-Match":cached.etag} : {}),
      ...options.headers
    };
    const { preserveDirty, ...fetchOptions } = options;
    const res = await fetch(reqUrl, {...fetchOptions, credentials:options.credentials || (externalLogin ? "same-origin" : "omit"), cache:"no-store", headers});
    if (res.status === 304 && cached) {
      return cached.data;
    }
    if (!res.ok) {
      const body = await res.json().catch(() => ({}));
      const err = new Error(body.error || t("shell.error.server","서버 응답 오류 ({status})",{status:res.status}));
      err.status = res.status;
      if (res.status === 429) err.retryAfter = Number(res.headers?.get?.("Retry-After")) || 0;
      err.reason_code = body.reason_code || "";
      if (body.code === "release_issue_unlinked" || body.code === "release_issue_unavailable") {
        err.code = body.code;
        if (body.code === "release_issue_unlinked" && Array.isArray(body.issue_ids)) {
          err.issue_ids = body.issue_ids.filter(id => typeof id === "string");
        }
      }
      err.confirm = body.confirm;
      err.workflow = body.workflow;
      err.snapshot_token = body.snapshot_token || "";
      throw err;
    }
    const data = await res.json();
    if ((method === "POST" || method === "PUT" || method === "PATCH" || method === "DELETE")
        && !preserveDirty && path !== "/api/releases/validate-issues"
        && !/^\/api\/(dock|stream|telemetry|evidence)\b/.test(String(path || ""))) {
      if (typeof resetFormDirtyBaseline === "function") resetFormDirtyBaseline();
    }
    if (isGet && res.headers && typeof res.headers.get === "function") {
      const etag = res.headers.get("ETag") || res.headers.get("etag");
      if (etag) {
        if (etagCache.size >= 64) {
          const oldest = etagCache.keys().next().value;
          if (oldest !== undefined) etagCache.delete(oldest);
        }
        etagCache.set(cacheKey, {etag, data});
      }
    }
    return data;
  }

  function hideProgress() {
    clearTimeout(progressTimer);
    progressTimer = undefined;
    const bar = $("page-progress");
    if (bar) bar.hidden = true;
    if (typeof syncGlobalTurnbar === "function") syncGlobalTurnbar();
  }
  function scheduleProgress() {
    hideProgress();
    progressTimer = setTimeout(() => {
      const confirmWrap = $("confirm-progress-wrap");
      const planBanner = $("release-plan-progress-banner");
      const hasLocalProgress = Boolean(
        (confirmWrap && !confirmWrap.hidden) ||
        (planBanner && !planBanner.hidden && planBanner.classList?.contains("is-running"))
      );
      const bar = $("page-progress");
      if (bar && zone && !hasLocalProgress) {
        bar.hidden = false;
        if (typeof syncGlobalTurnbar === "function") syncGlobalTurnbar();
      }
    }, 200);
  }
  function showToast(message, opts = {}) {
    if (!message) return null;
    if (customElements.get("md-toast")) {
      const toast = document.createElement("md-toast");
      toast.level = opts.level || "info";
      toast.closeable = true;
      toast.closeLabel = t("shell.close", "닫기");
      if (typeof opts.timeout === "number") toast.timeout = opts.timeout;
      if (opts.action && typeof opts.onAction === "function") {
        toast.action = opts.action;
        toast.addEventListener("action", () => opts.onAction());
      }
      toast.textContent = message;
      toast.show();
      return toast;
    }
    const sb = $("snackbar");
    if (sb && typeof sb.show === "function") {
      if (opts.action && typeof opts.onAction === "function") {
        sb.action = opts.action;
        sb.addEventListener("action", () => opts.onAction(), {once: true});
      }
      sb.textContent = message;
      sb.show();
    }
    return sb;
  }
  function nervIcon(name, opts) {
    return typeof window !== "undefined" && window.__nervIcons && typeof window.__nervIcons.svg === "function"
      ? window.__nervIcons.svg(name, opts)
      : null;
  }
  function prependNervIcon(el, name, opts) {
    if (!el || !name) return null;
    if (el.querySelector && el.querySelector(":scope > svg.fa-icon")) return null;
    const svg = nervIcon(name, opts);
    if (!svg) return null;
    el.prepend(svg);
    if (el.classList) el.classList.add("has-fa-icon");
    return svg;
  }
  function slotNervIcon(el, slotName, name, opts) {
    if (!el || !name) return null;
    if (el.querySelector && el.querySelector(`:scope > svg.fa-icon[slot="${slotName}"]`)) return null;
    const svg = nervIcon(name, Object.assign({}, opts || {}, { slot: slotName }));
    if (!svg) return null;
    el.prepend(svg);
    return svg;
  }
  function appendExternalIcon(el) {
    if (!el || (el.querySelector && el.querySelector(":scope > svg.fa-icon[data-fa-icon*='arrow-up-right-from-square']"))) return null;
    const svg = nervIcon("arrow-up-right-from-square", { size: "xs" });
    if (!svg) return null;
    el.append(svg);
    if (el.classList) el.classList.add("has-fa-icon");
    return svg;
  }
  function noticeIconName(level, isError) {
    const lv = String(level || "").toLowerCase();
    if (lv === "success" || lv === "ok") return "circle-check";
    if (lv === "warn" || lv === "warning") return "triangle-exclamation";
    if (lv === "error" || isError) return "ban";
    return "lightbulb";
  }

  function showNotice(message, isError = false, toast = true, level = "") {
    const n = $("notice");
    if (n) {
      n.removeAttribute("data-error");
      n.setAttribute("role", "status");
      n.replaceChildren();
    }
    if (!message) return;
    if (toast) {
      const toastLevel = level || (isError ? "error" : "info");
      showToast(message, {level: toastLevel, timeout: isError ? 6000 : 4200});
      return;
    }
    if (n) {
      if (isError) {
        n.setAttribute("data-error", "true");
        n.setAttribute("role", "alert");
      }
      const ic = nervIcon(noticeIconName(level, isError), { size: "sm" });
      if (ic) {
        n.classList.add("has-fa-icon");
        n.append(ic);
      }
      const span = document.createElement("span");
      span.textContent = message;
      n.append(span);
    }
  }
  let menuLayout = "";
  function clearNav() {
    menuLayout = "";
    window.__nervRail?.close?.();
    $("railNav")?.replaceChildren();
    $("railBar")?.replaceChildren();
  }
