// The shell owns credentials, navigation and the single stream for this tab.
// Screen modules receive only the JSON for the currently authorized view.
(() => {
  "use strict";
  const $ = id => document.getElementById(id);
  const endpoints = {inbox:"inbox", cases:"cases", seats:"seats", releases:"releases", agents:"agents", hub:"hub"};
  const sections = {inbox:"DECISIONS", cases:"CASES", seats:"AGENTS", releases:"RELEASES", agents:"RUNTIMES", hub:"ARTIFACTS"};
  const modules = new Map();
  const loading = new Map();
  let token = "", zone = "", manager = false, menus = [], epoch = 0, page = 0;
  let lastMenuId = "", lastMenuIdx = -1, lastDetail = "", syncPulseTimer, progressTimer;
  let connection, refreshTimer, pending, submitting = false, evidenceInvalidated, navInFlight = false;

  // Font Awesome Pro+ 7.3.1 Sharp Regular (unselected) & Sharp Solid (selected) M3 destination pairs:
  // [viewBox, regularPath, solidPath] so active nav items communicate state via indicator + filled icon + bold label.
  const MENU_ICONS = {
    inbox: [
      "0 0 512 512",
      "M48 336l0 96 416 0 0-96-83.2 0c-19.5 29.3-30.2 45.3-32 48l-185.7 0c-1.8-2.7-12.5-18.7-32-48L48 336zm415.6-48l-26-208-363.3 0-26 208 108.5 0c1.8 2.7 12.5 18.7 32 48l134.3 0c19.5-29.3 30.2-45.3 32-48l108.5 0zM0 288l32-256 448 0 32 256 0 192-512 0 0-192z",
      "M447.5 288l-24-192-335 0-24 192 79.5 0 32 64 160 0 32-64 79.5 0zM0 288l32-256 448 0 32 256 0 192-512 0 0-192z"
    ],
    cases: [
      "0 0 576 512",
      "M256 32l64 48 192 0 0 80-48 0 0-32-160 0c-2.1-1.6-23.5-17.6-64-48L80 80 80 299.8 109.7 208 576 208c-2.6 8-28.5 88-77.7 240L32 448 32 32 256 32zm32 368l175.4 0 46.6-144-365.4 0-46.6 144 190 0z",
      "M32 292.2l0-260.2 224 0 64 48 192 0 0 80-437.2 0C71.2 171.2 56.9 215.2 32 292.2zM498.3 448L32 448 109.7 208 576 208 498.3 448z"
    ],
    hub: [
      "0 0 512 512",
      "M464 80l0 64-416 0 0-64 416 0zM0 192l32 0 0 288 448 0 0-288 32 0 0-160-512 0 0 160zm80 0l352 0 0 240-352 0 0-240zm104 48l-24 0 0 48 192 0 0-48-168 0z",
      "M0 32l512 0 0 96-512 0 0-96zM32 176l448 0 0 304-448 0 0-304zm152 64l-24 0 0 48 192 0 0-48-168 0z"
    ],
    seats: [
      "0 0 640 512",
      "M384 128a64 64 0 1 0 -128 0 64 64 0 1 0 128 0zm-176 0a112 112 0 1 1 224 0 112 112 0 1 1 -224 0zm252.8 76c5.9 2.6 12.4 4 19.2 4 26.5 0 48-21.5 48-48s-21.5-48-48-48l-.8 0c-1.6-16.6-5.8-32.4-12.1-47.1 4.2-.6 8.6-.9 12.9-.9 53 0 96 43 96 96s-43 96-96 96c-17.7 0-34.3-4.8-48.6-13.2 11.7-11.3 21.6-24.4 29.4-38.8zM208.6 242.8c-14.2 8.4-30.8 13.2-48.6 13.2-53 0-96-43-96-96s43-96 96-96c4.4 0 8.7 .3 12.9 .9-6.3 14.7-10.5 30.6-12.1 47.1l-.8 0c-26.5 0-48 21.5-48 48s21.5 48 48 48c6.8 0 13.3-1.4 19.2-4 7.8 14.4 17.7 27.5 29.4 38.8zM432 288l69.8 192-51.1 0-52.4-144-156.8 0-52.4 144-51.1 0 69.8-192 224 0zM151.2 304l-17.3 48-36.3 0-46.5 128-51.1 0 64-176 87.2 0zm354.8 48l-17.3-48 87.2 0 64 176-51.1 0-46.5-128-36.3 0z",
      "M320 16a104 104 0 1 1 0 208 104 104 0 1 1 0-208zM96 88a72 72 0 1 1 0 144 72 72 0 1 1 0-144zm14.7 392l-110.7 0 48-192 107 0-41.8 181.2-2.5 10.8zm418.5 0l-2.5-10.8-41.8-181.2 107 0 48 192-110.7 0zM472 160a72 72 0 1 1 144 0 72 72 0 1 1 -144 0zM208 272l224 0 48 208-320 0 48-208z"
    ],
    releases: [
      "0 0 576 512",
      "M508.4 35.6l3.1 15.7c9 45 14.7 114-19.7 180.7-20.7 40-54.8 77.3-107.8 107.7L384 448c-85.3 51.2-138.7 83.2-160 96l0-158.1-1-1-64-64-1-1-158.1 0c12.8-21.3 44.8-74.7 96-160l108.3 0C234.7 106.9 272 72.8 312 52.2 378.7 17.7 447.7 23.5 492.7 32.5l15.7 3.1zM336 363.1c-19.4 8-40.7 15.2-64 21.6l0 74.5 64-38.4 0-57.8zM159.3 272c6.4-23.3 13.6-44.6 21.6-64l-57.8 0-38.4 64 74.5 0zm43.2 24.5l45 45c119.9-30.2 176-81.7 201.7-131.5 23.7-45.9 23.8-94.6 18.1-133.2-38.6-5.8-87.3-5.6-133.2 18.1-49.9 25.7-101.3 81.9-131.5 201.7zM368 136a40 40 0 1 1 0 80 40 40 0 1 1 0-80z",
      "M0 320l160 0 64 64 0 160 160-96 0-122.1c141.4-83.5 135.5-212 120.6-286.5-74.5-14.9-203-20.8-286.5 120.6L96 160 0 320zM384 112a48 48 0 1 1 0 96 48 48 0 1 1 0-96z"
    ],
    agents: [
      "0 0 448 512",
      "M48 80l0 96 352 0 0-96-352 0zM0 32l448 0 0 192-448 0 0-192zm264 72a24 24 0 1 1 0 48 24 24 0 1 1 0-48zm56 24a24 24 0 1 1 48 0 24 24 0 1 1 -48 0zM48 336l0 96 352 0 0-96-352 0zM0 288l448 0 0 192-448 0 0-192zm240 96a24 24 0 1 1 48 0 24 24 0 1 1 -48 0zm104-24a24 24 0 1 1 0 48 24 24 0 1 1 0-48z",
      "M448 32l-448 0 0 192 448 0 0-192zM280 104a24 24 0 1 1 0 48 24 24 0 1 1 0-48zm56 24a24 24 0 1 1 48 0 24 24 0 1 1 -48 0zM448 288l-448 0 0 192 448 0 0-192zM280 360a24 24 0 1 1 0 48 24 24 0 1 1 0-48zm56 24a24 24 0 1 1 48 0 24 24 0 1 1 -48 0z"
    ]
  };
  const CONFIRM_ICONS = {
    decision: ["0 0 512 512", "M267.6 4.5l207.5 80.5 19.2 7.4 1.2 20.5c2.9 50-4.9 126.3-37.3 200.9-32.7 75.2-91.1 150-189.4 192.6l-12.7 5.5-12.7-5.5C144.9 463.9 86.6 389.2 53.9 313.9 21.5 239.3 13.7 162.9 16.6 113L17.8 92.5 37 85 244.5 4.5 256 0 267.6 4.5zm45.8 165.3L227.8 287.6c-19.3-20-33.7-34.9-43.2-44.7l-34.5 33.3c6.2 6.4 27.2 28.1 63.1 65.2l19.8 20.6 16.8-23.1 102.4-140.8 14.1-19.4-38.8-28.2-14.1 19.4z"],
    prune: ["0 0 448 512", "M304-16l-160 0-24 64-120 0 0 48 448 0 0-48-120 0-24-64zM32 144l0 368 384 0 0-368-48 0 0 320-288 0 0-320-48 0zm160 72l0-24-48 0 0 224 48 0 0-200zm112 0l0-24-48 0 0 224 48 0 0-200z"],
    deploy: ["0 0 576 512", "M0 320l160 0 64 64 0 160 160-96 0-122.1c141.4-83.5 135.5-212 120.6-286.5-74.5-14.9-203-20.8-286.5 120.6L96 160 0 320zM384 112a48 48 0 1 1 0 96 48 48 0 1 1 0-96z"],
    rollback: ["0 0 512 512", "M0-24l0 208 208 0-86.6-86.6c81.7-69.5 204.5-65.7 281.7 11.5 40.6 40.6 60.9 93.8 60.9 147.1 0 114.9-93.1 208-208 208-83.1 0-154.9-48.7-188.2-119.3L24.4 365.2C65.3 451.9 153.6 512 256 512 397.4 512 512 397.4 512 256 512 190.5 487 125 437 75 341.1-21 187.9-24.8 87.4 63.4L0-24zM48 91.9L92.1 136 48 136 48 91.9z"]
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
    for (const [attr, data] of [["label", "i18nLabel"], ["aria-label", "i18nAriaLabel"], ["placeholder", "i18nPlaceholder"]]) {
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
  }
  // Theme (handbook ThemeToggle pattern): <html color-theme="light|dark"> + localStorage nerv.theme.
  // Without a saved choice the attribute stays unset and CSS follows prefers-color-scheme.
  const ICON_SUN = ["0 0 576 512", "M312 544l-48 0 0-112 48 0 0 112zM180.5 397.4l-79.2 79.2-33.9-33.9 79.2-79.2 33.9 33.9zm328.1 45.3l-33.9 33.9-79.2-79.2 33.9-33.9 79.2 79.2zM288 384a128 128 0 1 1 0-256 128 128 0 1 1 0 256zM112 280l-112 0 0-48 112 0 0 48zm464 0l-112 0 0-48 112 0 0 48zM180.5 114.6l-33.9 33.9-79.2-79.2 33.9-33.9 79.2 79.2zM508.6 69.3l-79.2 79.2-33.9-33.9 79.2-79.2 33.9 33.9zM312 80l-48 0 0-112 48 0 0 112z"];
  const ICON_MOON = ["0 0 512 512", "M359.7 21.9C272.6 43.5 208 122.2 208 216 208 326.4 297.5 416 408 416 426.5 416 444.4 413.5 461.4 408.8 414.8 471.4 340.1 512 256 512 114.6 512 0 397.4 0 256S114.6 0 256 0c36.9 0 72 7.8 103.7 21.9z"];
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
  function toggleTheme() {
    const next = effectiveTheme() === "dark" ? "light" : "dark";
    document.documentElement.setAttribute("color-theme", next);
    try { localStorage.setItem("nerv.theme", next); } catch { /* storage blocked */ }
    renderThemeToggles();
  }
  applySavedTheme();

  async function loadLabels(next) {
    let pack = {};
    try {
      const res = await fetch((window.__nervBase || "") + "/i18n/language." + next + ".json", {credentials:"omit", cache:"no-store"});
      if (res.ok) pack = await res.json();
    } catch { /* fall back to built-in Korean */ }
    labels = pack && typeof pack === "object" ? pack : {};
    lang = next;
    window.__nerv_labels = Object.freeze({...labels});
    document.documentElement.lang = lang;
    applyStaticLabels();
  }
  async function setLang(next) {
    if (!LOCALES.includes(next) || next === lang) { applyStaticLabels(); return; }
    try { localStorage.setItem("nerv.lang", next); } catch { /* storage blocked */ }
    await loadLabels(next);
    if (zone) { drawMenu(); await render({silent:true}); streamState($("stream").classList.contains("live")); }
  }

  // Unified realtime event hub (WEB_UI.md §3.3). The shell owns the single WebSocket and republishes zone-projected
  // envelopes on RxJS subjects; GWT screen modules subscribe to the same objects through sayaya-rx (dev.sayaya.Rx),
  // which binds natively to this global rxjs namespace.
  const rx = window.rxjs;
  const liveEvents = rx ? new rx.Subject() : null;
  const streamStatus = rx ? new rx.BehaviorSubject({state:"offline", zone:""}) : null;
  // Session/zone boundaries reset every slice: accumulated IDs of one subscriber (e.g. secure) must never be
  // visible to the next one (e.g. an open viewer logging in on the same tab).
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
    liveResets?.next(RESET);
    streamStatus?.next({state:"offline", zone:""});
  }
  if (rx) {
    window.__nerv_events = liveEvents;
    window.__nerv_stream_status = streamStatus;
    window.__nerv_slice_cases = sliceOf(/^(case|hill|cell|gate|evidence)\./, e => e.case_id || e.stream);
    window.__nerv_slice_inbox = sliceOf(/^decision\./, e => (e.data && e.data.decision_id) || e.stream + ":" + e.seq);
    window.__nerv_slice_agents = sliceOf(/^(delegate|seat)\./, e => (e.data && (e.data.seat_id || e.data.delegate)) || e.stream + ":" + e.seq);
  }
  // Which envelope types change each screen; decision.* also moves the inbox badge on every screen.
  const relevantTo = {
    // artifact.* too: a declassify approval resolves the card first and publishes the .public copy afterwards,
    // and the inbox keeps a publish-retry card until that publication lands.
    inbox: /^(decision|pact|artifact|doc)\./, cases: /^(case|hill|cell|gate|evidence|decision|pact|doc|retro)\./,
    agents: /^(delegate|seat|cell|gate|hill|case)\./, seats: /^(seat|dossier|reflection|dream)\./,
    hub: /^artifact\./, releases: /^(release|issue|feedback)\./
  };
  const isRelevant = e => /^decision\./.test(e.type) || Boolean(relevantTo[lastMenuId]?.test(e.type));
  if (rx) {
    // Coalesce bursts (e.g. cell.completed + gate.evaluated) into one flicker-free refetch per ~frame window.
    liveEvents.pipe(rx.filter(isRelevant), rx.auditTime(250))
      .subscribe(() => { if (zone) refresh({silent:true, livePulse:true}); });
  }

  async function request(path, options = {}) {
    const res = await fetch(path, {...options, credentials:"omit", cache:"no-store",
      headers:{"X-Nerv-Token":token, ...options.headers}});
    if (!res.ok) {
      const body = await res.json().catch(() => ({}));
      const err = new Error(body.error || t("shell.error.server","서버 응답 오류 ({status})",{status:res.status}));
      err.status = res.status;
      throw err;
    }
    return res.json();
  }

  function hideProgress() {
    clearTimeout(progressTimer);
    progressTimer = undefined;
    const bar = $("page-progress");
    if (bar) bar.hidden = true;
  }
  function scheduleProgress() {
    hideProgress();
    // M3 Progress Indicators guideline: never flash a loading indicator for fast (<200ms) responses.
    progressTimer = setTimeout(() => {
      const bar = $("page-progress");
      if (bar && zone) bar.hidden = false;
    }, 200);
  }
  function showNotice(message, isError = false, toast = false) {
    const n = $("notice");
    const sb = $("snackbar");
    if (toast && !isError && message && sb && typeof sb.show === "function") {
      n.removeAttribute("data-error");
      n.setAttribute("role", "status");
      n.textContent = "";
      sb.textContent = message;
      sb.show();
      return;
    }
    if (isError) {
      n.setAttribute("data-error", "true");
      n.setAttribute("role", "alert");
    } else {
      n.removeAttribute("data-error");
      n.setAttribute("role", "status");
    }
    n.textContent = message || "";
  }
  function clearNav() {
    window.__nervRail?.close?.();
    $("railNav")?.replaceChildren();
    $("railBar")?.replaceChildren();
  }
  function clearPage() {
    page++;
    hideProgress();
    $("nerv-view").replaceChildren();
    showNotice("");
  }
  function closeConfirm() {
    const dlg = $("confirm");
    if (dlg.open) dlg.close();
  }
  function openConfirm(titleKey, titleFallback, applyKey, applyFallback) {
    const dlg = $("confirm");
    const titleEl = $("confirm-title");
    if (titleEl) titleEl.textContent = t(titleKey, titleFallback);
    const applyLabel = $("apply-label") || $("apply");
    applyLabel.textContent = t(applyKey, applyFallback);
    const iconSvg = $("confirm-icon");
    const spec = CONFIRM_ICONS[pending?.kind] || CONFIRM_ICONS.decision;
    if (iconSvg && spec) {
      iconSvg.setAttribute("viewBox", spec[0]);
      const p = iconSvg.querySelector("path");
      if (p) p.setAttribute("d", spec[1]);
    }
    if (typeof dlg.show === "function") dlg.show();
    else if (typeof dlg.showModal === "function") dlg.showModal();
    else dlg.open = true;
  }
  function endSession(message = "") {
    epoch++;
    token = ""; zone = ""; menus = []; manager = false;
    lastMenuId = ""; lastMenuIdx = -1; lastDetail = ""; navInFlight = false;
    evidenceInvalidated?.("*");
    $("refresh").disabled = false;
    connection?.abort();
    resetLive();
    clearTimeout(refreshTimer); refreshTimer=undefined;
    clearPage();
    pending = null;
    closeConfirm();
    $("snackbar")?.close?.();
    clearNav();
    $("workspace").hidden = true; $("login").hidden = false;
    $("token").value = ""; $("login-error").textContent = message;
    $("token").focus();
  }
  function fail(err) {
    hideProgress();
    if (err.status === 401) endSession(t("shell.session.expired_retry","세션이 만료됐습니다. 토큰을 다시 입력하세요."));
    else showNotice(err.message, true, false);
  }
  function menuPath() {
    return menus.find(m => m.path === location.pathname ||
      (m.id === "cases" && location.pathname.startsWith("/cases/")));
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
  function drawMenu() {
    const railNav = $("railNav"), railBar = $("railBar");
    if (!railNav) return;
    railNav.replaceChildren();
    railBar?.replaceChildren();
    railNav.fullWidthIndicator = true;
    const logoutEl = $("logout");
    if (logoutEl) logoutEl.fullWidthIndicator = true;
    const currentId = menuPath()?.id;
    let activeIdx = -1;
    const syncActive = () => {
      railNav.activeIndex = activeIdx;
      if (railBar) railBar.activeIndex = activeIdx;
    };
    menus.forEach((menu, idx) => {
      const isCurrent = menu.id === currentId;
      if (isCurrent) activeIdx = idx;
      const fullTitle = t("menu." + menu.id, menu.title);
      const shortTitle = t("menu." + menu.id + ".short", fullTitle);
      const subTitle = t("menu." + menu.id + ".sub", fullTitle);
      const a = document.createElement("md-navigation-rail-item");
      a.className = "dest";
      a.href = menu.path; a.setAttribute("href", a.href);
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
      sub.textContent = fullTitle + " · " + subTitle;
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
  function go(path) {
    if (!zone) return;
    history.pushState(null,"",path);
    render();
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
    script.src = "/" + id + "/" + id + ".nocache.js";
    script.onerror = () => { loading.delete(id); script.remove(); reject(new Error(t("shell.error.module","화면 모듈을 불러오지 못했습니다."))); };
    document.head.append(script);
    return promise;
  }
  function computeMotion(nextId, nextIdx, nextDetail, silent) {
    if (silent) return "none";
    if (lastMenuId === "cases" && nextId === "cases") {
      if (!lastDetail && nextDetail) return "depth-down";
      if (lastDetail && !nextDetail) return "depth-up";
    }
    if (lastMenuIdx >= 0 && nextIdx >= 0 && nextIdx !== lastMenuIdx) {
      return nextIdx > lastMenuIdx ? "lateral-next" : "lateral-prev";
    }
    return lastMenuId ? "fade-in" : "initial";
  }
  function tagSharedCaseFocus(attr, caseId) {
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
  async function render(opts = {}) {
    if (!zone) return;
    // A silent live refresh that supersedes an in-flight navigation render takes over that navigation, so it must
    // keep the navigation's motion (otherwise depth-down/lateral transitions randomly vanish under live traffic).
    const silent = Boolean(opts.silent) && !navInFlight;
    if (!silent) navInFlight = true;
    const version = ++page, menu = menuPath();
    drawMenu();
    if (!menu) {
      navInFlight = false;
      $("nerv-view").replaceChildren();
      $("heading").textContent=t("shell.page.not_found","페이지를 찾을 수 없습니다");
      $("section-code").textContent="";
      return;
    }
    $("heading").textContent=t("menu."+menu.id, menu.title);
    const secEl = $("section-code");
    secEl.replaceChildren();
    const secIcons = MENU_ICONS[menu.id];
    if (secIcons) {
      const svg = document.createElementNS("http://www.w3.org/2000/svg", "svg");
      svg.setAttribute("viewBox", secIcons[0]);
      svg.setAttribute("preserveAspectRatio", "xMidYMid meet");
      svg.setAttribute("aria-hidden", "true");
      svg.setAttribute("class", "fa-icon eyebrow-icon");
      const p = document.createElementNS("http://www.w3.org/2000/svg", "path");
      p.setAttribute("fill", "currentColor");
      p.setAttribute("d", secIcons[2]);
      svg.append(p);
      secEl.append(svg);
    }
    secEl.append(document.createTextNode(sections[menu.id]));
    if (!silent) {
      showNotice("");
      scheduleProgress();
    }
    const route = menu.id === "hub" ? zone + "/hub" : endpoints[menu.id];
    try {
      const [body, draw] = await Promise.all([request("/api/"+route+"?zone="+zone),screen(menu.id)]);
      if (page !== version) return;
      hideProgress();
      const detail = menu.id === "cases" ? decodeURIComponent(location.pathname.slice(7)) : "";
      const nextIdx = menus.findIndex(m => m.id === menu.id);
      const motion = computeMotion(menu.id, nextIdx, detail, silent);
      const focusCase = motion === "depth-down" ? detail : (motion === "depth-up" ? lastDetail : "");
      const reduced = window.matchMedia?.("(prefers-reduced-motion: reduce)")?.matches;

      const commitSwap = () => {
        $("nerv-view").replaceChildren();
        $("nerv-view").dataset.screen = menu.id;
        draw(JSON.stringify(body), detail);
        if (motion === "depth-down") tagSharedCaseFocus("data-case-detail", focusCase);
        else if (motion === "depth-up") tagSharedCaseFocus("data-case-id", focusCase);
        applyHierarchyLayers(reduced ? "none" : motion);
      };

      document.documentElement.dataset.transition = motion;
      if (!reduced && motion !== "none" && motion !== "initial" && typeof document.startViewTransition === "function") {
        if (motion === "depth-down") tagSharedCaseFocus("data-case-id", focusCase);
        else if (motion === "depth-up") tagSharedCaseFocus("data-case-detail", focusCase);
        await document.startViewTransition(commitSwap).updateCallbackDone;
      } else {
        commitSwap();
      }
      lastMenuId = menu.id; lastMenuIdx = nextIdx; lastDetail = detail;
      if (version === page) { navInFlight = false; hideProgress(); }
    } catch (err) { if (version === page) { navInFlight = false; hideProgress(); fail(err); } }
  }
  function applyMenu(data) {
    zone=data.zone;
    menus=(data.menus || []).filter(m => Object.hasOwn(endpoints,m.id) && m.path === "/"+m.id);
    $("zone").value=zone; $("zone").disabled=!manager;
  }
  async function refresh(opts = {}) {
    if (!zone) return;
    clearTimeout(refreshTimer); refreshTimer=undefined;
    const current=epoch, reqZone=zone;
    try {
      const data=await request("/api/menus?zone="+reqZone);
      if (current!==epoch || zone!==reqZone) return;
      applyMenu(data); await render({silent: opts.silent !== false});
      if (opts.livePulse && $("stream").classList.contains("live")) {
        $("stream").textContent = t("shell.stream.updated","실시간 연결 · 방금 갱신");
        clearTimeout(syncPulseTimer);
        syncPulseTimer = setTimeout(() => {
          if ($("stream").classList.contains("live")) $("stream").textContent = t("shell.stream.live","실시간 연결");
        }, 2200);
      }
    } catch (err) { if (current===epoch) fail(err); }
  }
  function queueRefresh() {
    if (!refreshTimer) refreshTimer=setTimeout(() => {refreshTimer=undefined;refresh({silent:true,livePulse:true});},200);
  }
  function streamState(connected) {
    $("stream").classList.toggle("live",connected);
    $("stream").textContent=connected?t("shell.stream.live","실시간 연결"):t("shell.stream.reconnecting","다시 연결 중");
  }
  // WebSocket stream: one-time ticket (browsers cannot send X-Nerv-Token on upgrade) → /api/stream → resume.
  async function startStream(current, streamZone) {
    connection?.abort();
    let delay=1000, ws=null, aborted=false, resumeFailed=false;
    const cursors={};
    // Stay below the server's client-frame limit (stream.go streamMaxClientFrame = 4096 bytes).
    const RESUME_LIMIT=3584;
    connection={abort(){ aborted=true; try { ws?.close(); } catch { /* already closed */ } }};
    const alive=()=>!aborted && current===epoch && zone===streamZone;
    const publish=env=>{
      if (liveEvents) liveEvents.next(env);
      else if (isRelevant(env)) queueRefresh();
    };
    while (alive()) {
      await new Promise(done => {
        request("/api/stream/ticket?zone="+streamZone,{method:"POST"}).then(t => {
          if (!alive()) return done();
          const proto = location.protocol==="https:" ? "wss:" : "ws:";
          ws = new WebSocket(proto+"//"+location.host+"/api/stream?ticket="+encodeURIComponent(t.ticket));
          let ready=false, sentCursors=false;
          ws.onopen = () => {
            let hello = JSON.stringify({op:"resume", after:cursors});
            if (resumeFailed || new TextEncoder().encode(hello).length > RESUME_LIMIT) {
              // Too many streams to resume (or the last resume was refused): start from the tail and resync over REST.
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
              // Also on the first ready: changes between the initial REST read and the server's stream start would
              // otherwise be in neither the response nor the replay.
              queueRefresh();
              return;
            }
            if (m.type === "stream.resync") { streamStatus?.next({state:"resyncing", zone:streamZone}); queueRefresh(); return; }
            if (m.stream && typeof m.seq === "number") {
              if (cursors[m.stream] >= m.seq) return; // duplicate replay
              cursors[m.stream] = m.seq;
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
      await new Promise(r=>setTimeout(r,delay));
      delay=Math.min(15000,delay*2);
    }
  }
  async function enter(selected) {
    const current=++epoch, prevZone=zone, prevMenus=menus;
    zone=""; menus=[]; $("refresh").disabled=true;
    pending=null; closeConfirm();
    streamState(false);
    connection?.abort(); resetLive(); clearTimeout(refreshTimer); refreshTimer=undefined;
    clearPage(); clearNav();
    $("heading").textContent=t("shell.connecting","연결 중"); $("section-code").textContent="";
    try {
      const data=await request("/api/menus"+(selected?"?zone="+selected:""));
      if (current!==epoch) return;
      if (!selected) manager=data.zone==="secure";
      applyMenu(data); $("refresh").disabled=false;
      if (location.pathname==="/" || (selected && !menuPath()) || (!manager && location.pathname==="/inbox"))
        history.replaceState(null,"",menus[0]?.path || "/");
      $("login").hidden=true; $("workspace").hidden=false;
      streamState(false); render(); startStream(current, data.zone);
    } catch (err) {
      if (current===epoch) {
        if (selected && prevZone && err.status!==401) {
          zone=prevZone; menus=prevMenus; $("zone").value=prevZone; $("refresh").disabled=false;
          render(); startStream(current, prevZone); fail(err);
        } else {
          endSession(err.status===401?t("shell.session.check_token","토큰을 확인하고 다시 연결하세요."):err.message);
        }
      }
    }
  }

  function onEvidenceInvalidated(cb) {
    evidenceInvalidated = typeof cb === "function" ? cb : undefined;
  }
  async function inspectEvidence(caseId,decisionId,onToken) {
    if (!manager || zone!=="secure") {
      if (typeof onToken==="function") onToken("");
      return;
    }
    const current=epoch;
    try {
      const data=await request("/api/decisions/evidence",{method:"POST",headers:{"Content-Type":"application/json"},
        body:JSON.stringify({case_id:caseId,decision_id:decisionId})});
      if (current===epoch && typeof onToken==="function") onToken(String(data?.evidence_token || ""));
    } catch(err) {
      if (current===epoch) {
        if (typeof onToken==="function") onToken("");
        fail(err);
      }
    }
  }
  function resolve(caseId,decisionId,option,label,snapshot,evidenceToken) {
    if (submitting || pending || !manager || zone!=="secure") return;
    pending={kind:"decision", body:{case_id:caseId, decision_id:decisionId, option, snapshot_token:snapshot, evidence_token:String(evidenceToken||"")}};
    $("confirm-body").textContent=caseId+" · "+decisionId+"\n"+label;
    openConfirm("shell.confirm.title", "결정 확인", "shell.apply.decision", "결정 적용");
  }
  function prune(seatId,seatZone,entryId,label) {
    if (submitting || pending || !manager) return;
    pending={kind:"prune", seatId, seatZone:seatZone||zone, entryId};
    $("confirm-body").textContent=seatId+" · "+entryId+"\n"+t("shell.confirm.prune","직무 보관함 항목을 삭제합니다: ")+label;
    openConfirm("shell.confirm.prune_title", "보관함 원칙 삭제", "shell.apply.prune", "원칙 삭제");
  }
  function deployRelease(releaseId,label) {
    if (submitting || pending || !manager || zone!=="secure") return;
    pending={kind:"deploy", releaseId};
    $("confirm-body").textContent=releaseId+"\n"+t("shell.confirm.deploy","운영 배포를 실행합니다: ")+label;
    openConfirm("shell.confirm.deploy_title", "운영 배포 확인", "shell.apply.deploy", "배포 실행");
  }
  function rollbackRelease(releaseId,label) {
    if (submitting || pending || !manager || zone!=="secure") return;
    pending={kind:"rollback", releaseId, reason:"운영 콘솔 긴급 롤백"};
    $("confirm-body").textContent=releaseId+"\n"+t("shell.confirm.rollback","배포된 릴리즈를 롤백합니다: ")+label;
    openConfirm("shell.confirm.rollback_title", "긴급 롤백 확인", "shell.apply.rollback", "롤백 실행");
  }
  async function exportRetro(caseId) {
    if (submitting || !manager || zone!=="secure") return;
    const current=epoch;
    submitting=true;
    try {
      const res=await request("/api/cases/"+encodeURIComponent(caseId)+"/retro",{method:"POST",headers:{"Content-Type":"application/json"},body:JSON.stringify({})});
      if (current===epoch) {
        await refresh({silent:true});
        if (current===epoch) showNotice(t("shell.done.retro","옵시디언 회고 노트를 내보냈습니다 ({path}).",{path:res?.retro?.rel_path || caseId}), false, true);
      }
    } catch(err) {
      if (current===epoch) fail(err);
    } finally {
      submitting=false;
    }
  }
  async function ask(caseId,decisionId,targetSeat,question) {
    const q=String(question||"").trim();
    if (!q || submitting || !manager || zone!=="secure") return;
    const current=epoch;
    submitting=true;
    showNotice(t("shell.ask.sending","담당 에이전트에 질문을 전달하는 중…"), false, false);
    try {
      await request("/api/decisions/ask",{method:"POST",headers:{"Content-Type":"application/json"},
        body:JSON.stringify({case_id:caseId,decision_id:decisionId,target_seat:targetSeat,question:q})});
      if (current===epoch) {
        await refresh();
        if (current===epoch) {
          showNotice(t("shell.ask.recorded","담당 에이전트 답변을 기록했습니다."), false, true);
        }
      }
    } catch(err) {
      if (current===epoch) fail(err);
    } finally {
      submitting=false;
    }
  }
  async function submitDecision() {
    if (!pending || submitting) return;
    const action=pending, current=epoch;
    submitting=true; $("apply").disabled=true;
    try {
      if (action.kind==="prune") {
        await request("/api/seats/"+encodeURIComponent(action.seatId)+"/dossier/"+encodeURIComponent(action.entryId)+"?zone="+encodeURIComponent(action.seatZone),{method:"DELETE"});
        if (current===epoch) {await refresh(); if(current===epoch) showNotice(t("shell.done.prune","직무 보관함 항목을 삭제했습니다 ({id}).",{id:action.entryId}), false, true);}
      } else if (action.kind==="deploy") {
        await request("/api/releases/"+encodeURIComponent(action.releaseId)+"/deploy",{method:"POST",headers:{"Content-Type":"application/json"},body:JSON.stringify({})});
        if (current===epoch) {await refresh(); if(current===epoch) showNotice(t("shell.done.deploy","릴리즈 배포를 기록했습니다 ({id}).",{id:action.releaseId}), false, true);}
      } else if (action.kind==="rollback") {
        await request("/api/releases/"+encodeURIComponent(action.releaseId)+"/rollback",{method:"POST",headers:{"Content-Type":"application/json"},body:JSON.stringify({reason:action.reason})});
        if (current===epoch) {await refresh(); if(current===epoch) showNotice(t("shell.done.rollback","릴리즈 롤백을 기록했습니다 ({id}).",{id:action.releaseId}), false, true);}
      } else {
        const result=await request("/api/decisions/resolve",{method:"POST",headers:{"Content-Type":"application/json"},body:JSON.stringify(action.body)});
        if (current===epoch) {await refresh(); if(current===epoch) showNotice(result.published?t("shell.done.published","공개본을 open 허브에 게시했습니다."):t("shell.done.decision","결정을 기록했습니다."), false, true);}
      }
    } catch(err) {
      if (current===epoch && err.status===409) {await refresh(); if(current===epoch) showNotice(t("shell.conflict.inbox","수신함이 변경됐습니다. 최신 근거를 확인하고 다시 선택하세요."), true, true);}
      else if (current===epoch && err.status===400 && action.kind==="decision") {
        evidenceInvalidated?.(action.body.case_id+"/"+action.body.decision_id);
        await refresh({silent:true});
        if(current===epoch) fail(err);
      }
      else if(current===epoch) fail(err);
    } finally {
      submitting=false; $("apply").disabled=false; pending=null;
      closeConfirm();
    }
  }
  async function start() {
    await loadLabels(pickLang());
    for (const sel of document.querySelectorAll(".lang-select")) sel.addEventListener("change",()=>setLang(sel.value));
    for (const btn of document.querySelectorAll(".theme-toggle")) btn.addEventListener("click",toggleTheme);
    window.matchMedia?.("(prefers-color-scheme: dark)")?.addEventListener?.("change",renderThemeToggles);
    $("connect").disabled=false;
    $("login-form").addEventListener("submit",async e=>{
      e.preventDefault();
      token=$("token").value.trim();
      if (!token) return;
      $("token").value=""; $("login-error").textContent=""; $("connect").disabled=true;
      try {await enter("");} finally {$("connect").disabled=false;}
    });
    $("zone").onchange=()=>enter($("zone").value);
    $("logout").onclick=()=>endSession();
    $("refresh").onclick=refresh;
    $("cancel").onclick=()=>closeConfirm();
    $("confirm").addEventListener("close",()=>{pending=null;});
    $("apply").onclick=submitDecision;
    window.addEventListener("popstate",()=>{if(token)render();});
  }
  window.NervConsole=Object.freeze({register,start,go,resolve,prune,deployRelease,rollbackRelease,exportRetro,ask,inspectEvidence,onEvidenceInvalidated});
})();
