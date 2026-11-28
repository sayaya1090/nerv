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
  let lastMenuId = "", lastMenuIdx = -1, lastDetail = "", syncPulseTimer;
  let connection, refreshTimer, pending, submitting = false, evidenceInvalidated, navInFlight = false;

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
    for (const [attr, data] of [["label", "i18nLabel"], ["aria-label", "i18nAriaLabel"]]) {
      for (const el of document.querySelectorAll("[data-" + data.replace(/[A-Z]/g, c => "-" + c.toLowerCase()) + "]")) {
        const fb = "i18nFallback" + attr.replace("-", "");
        if (el.dataset[fb] === undefined) el.dataset[fb] = el.getAttribute(attr) || "";
        el.setAttribute(attr, t(el.dataset[data], el.dataset[fb]));
      }
    }
    for (const sel of document.querySelectorAll(".lang-select")) sel.value = lang;
    renderThemeToggles();
  }
  // Theme (handbook ThemeToggle pattern): <html color-theme="light|dark"> + localStorage nerv.theme.
  // Without a saved choice the attribute stays unset and CSS follows prefers-color-scheme.
  const ICON_SUN = "M12,7c-2.76,0-5,2.24-5,5s2.24,5,5,5 5-2.24,5-5-2.24-5-5-5zM2,13H4V11H2Zm18,0h2V11H20ZM11,2V4h2V2Zm0,18v2h2V20ZM5.99,4.58 4.58,5.99 6.34,7.76 7.76,6.34ZM18.36,17.64l-1.41,1.41 1.76,1.77 1.41-1.41ZM18.36,6.34l1.77-1.76-1.41-1.41-1.76,1.77ZM6.34,17.64l-1.76,1.77 1.41,1.41 1.76-1.77Z";
  const ICON_MOON = "M12,3c-4.97,0-9,4.03-9,9s4.03,9,9,9 9-4.03,9-9c0-.46-.04-.92-.1-1.36-.98,1.37-2.58,2.26-4.4,2.26-2.98,0-5.4-2.42-5.4-5.4 0-1.82,.89-3.42,2.26-4.4-.44-.06-.9-.1-1.36-.1Z";
  const systemDark = () => Boolean(window.matchMedia?.("(prefers-color-scheme: dark)")?.matches);
  function effectiveTheme() {
    const attr = document.documentElement.getAttribute("color-theme");
    return attr === "light" || attr === "dark" ? attr : (systemDark() ? "dark" : "light");
  }
  function renderThemeToggles() {
    const dark = effectiveTheme() === "dark";
    const label = dark ? t("theme.switch_to_light","라이트 테마로 전환") : t("theme.switch_to_dark","다크 테마로 전환");
    for (const btn of document.querySelectorAll(".theme-toggle")) {
      const svg = document.createElementNS("http://www.w3.org/2000/svg","svg");
      svg.setAttribute("viewBox","0 0 24 24"); svg.setAttribute("aria-hidden","true");
      const path = document.createElementNS("http://www.w3.org/2000/svg","path");
      path.setAttribute("d", dark ? ICON_SUN : ICON_MOON); svg.append(path);
      btn.replaceChildren(svg);
      btn.setAttribute("aria-label",label); btn.title = label; btn.dataset.mode = dark ? "dark" : "light";
    }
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
    inbox: /^(decision|pact|artifact)\./, cases: /^(case|hill|cell|gate|evidence|decision|pact)\./,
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

  function clearPage() {
    page++;
    $("nerv-view").replaceChildren();
    $("notice").removeAttribute("data-error");
    $("notice").textContent = "";
  }
  function closeConfirm() {
    const dlg = $("confirm");
    if (dlg.open) dlg.close();
  }
  function openConfirm() {
    const dlg = $("confirm");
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
    document.querySelector("nav").replaceChildren();
    $("workspace").hidden = true; $("login").hidden = false;
    $("token").value = ""; $("login-error").textContent = message;
    $("token").focus();
  }
  function fail(err) {
    if (err.status === 401) endSession(t("shell.session.expired_retry","세션이 만료됐습니다. 토큰을 다시 입력하세요."));
    else { $("notice").setAttribute("data-error","true"); $("notice").textContent = err.message; }
  }
  function menuPath() {
    return menus.find(m => m.path === location.pathname ||
      (m.id === "cases" && location.pathname.startsWith("/cases/")));
  }
  function drawMenu() {
    const nav = document.querySelector("nav");
    nav.replaceChildren();
    for (const menu of menus) {
      const a = document.createElement("md-list-item");
      a.type = "link"; a.setAttribute("type","link");
      a.href = menu.path; a.setAttribute("href", a.href);
      const title = document.createElement("div"); title.slot = "headline"; title.textContent = t("menu."+menu.id, menu.title);
      a.append(title);
      if (menu.id === menuPath()?.id) a.setAttribute("aria-current","page");
      if (menu.badge > 0) { const badge=document.createElement("md-badge"); badge.slot="end"; badge.value=String(menu.badge); badge.setAttribute("value",String(menu.badge)); badge.textContent=String(menu.badge); a.append(badge); }
      a.addEventListener("click", e => {
        if (e.metaKey || e.ctrlKey || e.shiftKey || e.altKey) return;
        e.preventDefault(); go(menu.path);
      });
      nav.append(a);
    }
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
    $("heading").textContent=t("menu."+menu.id, menu.title); $("section-code").textContent=sections[menu.id];
    if (!silent) {
      $("notice").removeAttribute("data-error");
      $("notice").textContent=t("shell.loading","불러오는 중…");
    }
    const route = menu.id === "hub" ? zone + "/hub" : endpoints[menu.id];
    try {
      const [body, draw] = await Promise.all([request("/api/"+route+"?zone="+zone),screen(menu.id)]);
      if (page !== version) return;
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
      if (version === page) navInFlight = false;
      if (!silent) $("notice").textContent="";
    } catch (err) { if (version === page) { navInFlight = false; fail(err); } }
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
              for (const [k,v] of Object.entries(m.cursors || {})) if (!(k in cursors)) cursors[k]=v;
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
    clearPage(); document.querySelector("nav").replaceChildren();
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
    openConfirm();
  }
  function prune(seatId,seatZone,entryId,label) {
    if (submitting || pending || !manager) return;
    pending={kind:"prune", seatId, seatZone:seatZone||zone, entryId};
    $("confirm-body").textContent=seatId+" · "+entryId+"\n"+t("shell.confirm.prune","직무 보관함 항목을 삭제합니다: ")+label;
    openConfirm();
  }
  function deployRelease(releaseId,label) {
    if (submitting || pending || !manager || zone!=="secure") return;
    pending={kind:"deploy", releaseId};
    $("confirm-body").textContent=releaseId+"\n"+t("shell.confirm.deploy","운영 배포를 실행합니다: ")+label;
    openConfirm();
  }
  function rollbackRelease(releaseId,label) {
    if (submitting || pending || !manager || zone!=="secure") return;
    pending={kind:"rollback", releaseId, reason:"운영 콘솔 긴급 롤백"};
    $("confirm-body").textContent=releaseId+"\n"+t("shell.confirm.rollback","배포된 릴리즈를 롤백합니다: ")+label;
    openConfirm();
  }
  async function ask(caseId,decisionId,targetSeat,question) {
    const q=String(question||"").trim();
    if (!q || submitting || !manager || zone!=="secure") return;
    const current=epoch;
    submitting=true;
    $("notice").removeAttribute("data-error");
    $("notice").textContent=t("shell.ask.sending","담당 에이전트에 질문을 전달하는 중…");
    try {
      await request("/api/decisions/ask",{method:"POST",headers:{"Content-Type":"application/json"},
        body:JSON.stringify({case_id:caseId,decision_id:decisionId,target_seat:targetSeat,question:q})});
      if (current===epoch) {
        await refresh();
        if (current===epoch) {
          $("notice").removeAttribute("data-error");
          $("notice").textContent=t("shell.ask.recorded","담당 에이전트 답변을 기록했습니다.");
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
        if (current===epoch) {await refresh(); if(current===epoch) {$("notice").removeAttribute("data-error"); $("notice").textContent=t("shell.done.prune","직무 보관함 항목을 삭제했습니다 ({id}).",{id:action.entryId});}}
      } else if (action.kind==="deploy") {
        await request("/api/releases/"+encodeURIComponent(action.releaseId)+"/deploy",{method:"POST",headers:{"Content-Type":"application/json"},body:JSON.stringify({})});
        if (current===epoch) {await refresh(); if(current===epoch) {$("notice").removeAttribute("data-error"); $("notice").textContent=t("shell.done.deploy","릴리즈 배포를 기록했습니다 ({id}).",{id:action.releaseId});}}
      } else if (action.kind==="rollback") {
        await request("/api/releases/"+encodeURIComponent(action.releaseId)+"/rollback",{method:"POST",headers:{"Content-Type":"application/json"},body:JSON.stringify({reason:action.reason})});
        if (current===epoch) {await refresh(); if(current===epoch) {$("notice").removeAttribute("data-error"); $("notice").textContent=t("shell.done.rollback","릴리즈 롤백을 기록했습니다 ({id}).",{id:action.releaseId});}}
      } else {
        const result=await request("/api/decisions/resolve",{method:"POST",headers:{"Content-Type":"application/json"},body:JSON.stringify(action.body)});
        if (current===epoch) {await refresh(); if(current===epoch) {$("notice").removeAttribute("data-error"); $("notice").textContent=result.published?t("shell.done.published","공개본을 open 허브에 게시했습니다."):t("shell.done.decision","결정을 기록했습니다.");}}
      }
    } catch(err) {
      if (current===epoch && err.status===409) {await refresh(); if(current===epoch) {$("notice").setAttribute("data-error","true"); $("notice").textContent=t("shell.conflict.inbox","수신함이 변경됐습니다. 최신 근거를 확인하고 다시 선택하세요.");}}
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
  window.NervConsole=Object.freeze({register,start,go,resolve,prune,deployRelease,rollbackRelease,ask,inspectEvidence,onEvidenceInvalidated});
})();
