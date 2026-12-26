  // CASE-NERV-478 / CASE-NERV-626: Global Keyboard Shortcuts (Alt/Option + 1..6, G -> I/C/R/H/A/S,
  // Control/Alt Hold-to-Peek Overlay with immediate execution, OS-aware labels, Cheatsheet, & Command Palette)
  const SHORTCUT_GO_MAP = {
    i: "/inbox",
    c: "/cases",
    r: "/releases",
    h: "/hub",
    a: "/companions",
    s: "/settings"
  };
  const SHORTCUT_ALT_NAV_ROUTES = [
    ["1", "/inbox"],
    ["2", "/cases"],
    ["3", "/releases"],
    ["4", "/companions"],
    ["5", "/hub"],
    ["6", "/settings"]
  ];
  const SHORTCUT_ALT_NAV_MAP = Object.fromEntries(SHORTCUT_ALT_NAV_ROUTES);
  const PEEK_HOLD_MS = 250;
  let goSequenceArmed = false;
  let goSequenceTimer = null;
  let peekHoldTimer = null;
  let peekActive = false;
  let peekHintTargets = [];
  let paletteOpen = false;
  let paletteItems = [];
  let paletteIndex = 0;
  let cheatsheetOpen = false;

  function isMacPlatform() {
    try {
      const nav = typeof navigator !== "undefined" ? navigator : null;
      const plat = String(nav?.userAgentData?.platform || nav?.platform || nav?.userAgent || "");
      return /mac|iphone|ipad|ipod/i.test(plat);
    } catch {
      return false;
    }
  }

  function formatShortcut(spec) {
    const mac = isMacPlatform();
    if (!spec) return "";
    if (spec === "alt-hold") return mac ? "⌥ (Hold)" : "Alt (Hold)";
    if (spec.startsWith("mod+")) {
      const key = spec.slice(4).toUpperCase();
      return mac ? ("⌘" + key) : ("Ctrl+" + key);
    }
    if (spec.startsWith("alt+")) {
      const key = spec.slice(4).toUpperCase();
      return mac ? ("⌥" + key) : ("Alt+" + key);
    }
    return spec;
  }

  function isPrimaryMod(e) {
    if (!e) return false;
    return isMacPlatform() ? Boolean(e.metaKey && !e.ctrlKey) : Boolean(e.ctrlKey && !e.metaKey);
  }

  function hasActiveTextSelection() {
    try {
      if (typeof window === "undefined" || typeof window.getSelection !== "function") return false;
      return String(window.getSelection() || "").trim().length > 0;
    } catch {
      return false;
    }
  }

  function resolveShortcutKey(e) {
    if (!e) return "";
    const code = String(e.code || "");
    if (/^Digit[0-9]$/.test(code)) return code.slice(5);
    if (/^Key[A-Z]$/.test(code)) return code.slice(3).toLowerCase();
    if (code === "Period") return ".";
    if (code === "Slash") return e.shiftKey ? "?" : "/";
    const raw = String(e.key || "");
    if (raw === "?") return "?";
    if (raw.length === 1) return raw.toLowerCase();
    return "";
  }

  function isControlKeyEvent(e) {
    if (!e) return false;
    return e.key === "Control" || e.code === "ControlLeft" || e.code === "ControlRight";
  }

  function isAltKeyEvent(e) {
    if (!e) return false;
    return e.key === "Alt" || e.code === "AltLeft" || e.code === "AltRight";
  }

  function isPeekHoldKeyEvent(e) {
    return isAltKeyEvent(e) || isControlKeyEvent(e);
  }

  function isEditableShortcutTarget(el) {
    if (!el || el.nodeType !== 1) return false;
    const tag = String(el.tagName || "").toUpperCase();
    if (tag === "INPUT" || tag === "TEXTAREA" || tag === "SELECT") return true;
    if (tag === "MD-OUTLINED-TEXT-FIELD" || tag === "MD-FILLED-TEXT-FIELD" || tag === "MD-OUTLINED-SELECT") return true;
    if (el.isContentEditable) return true;
    if (el.closest && el.closest("input, textarea, select, [contenteditable='true'], md-outlined-text-field, md-filled-text-field, md-outlined-select")) return true;
    if (el.shadowRoot && el.shadowRoot.activeElement) return isEditableShortcutTarget(el.shadowRoot.activeElement);
    return false;
  }

  function disarmGoSequence() {
    goSequenceArmed = false;
    if (goSequenceTimer) { clearTimeout(goSequenceTimer); goSequenceTimer = null; }
  }

  const shortcutPeek$ = (typeof rx !== "undefined" && rx) ? new rx.BehaviorSubject(false) : null;
  if (shortcutPeek$ && typeof window !== "undefined") {
    window.__nerv_shortcut_peek$ = shortcutPeek$;
  }

  // --- 1. Alt/Option & Control Hold-to-Peek Keycap Hint Overlay ---
  function hideShortcutPeekOverlay() {
    if (peekHoldTimer) { clearTimeout(peekHoldTimer); peekHoldTimer = null; }
    peekActive = false;
    shortcutPeek$?.next(false);
    for (const el of peekHintTargets) {
      el?.classList?.remove("shortcut-hint-target");
    }
    peekHintTargets = [];
    const ov = $("shortcut-peek-overlay");
    if (ov) {
      ov.hidden = true;
      ov.replaceChildren();
    }
  }

  function collectPeekTargets() {
    const hints = [];
    const addHint = (el, keys, label) => {
      if (!el || el.hidden || !el.isConnected) return;
      const rect = el.getBoundingClientRect();
      if (rect.width <= 0 || rect.height <= 0) return;
      hints.push({el, rect, keys, label});
    };
    const railItems = Array.from(document.querySelectorAll("#railNav .dest, #railNav [data-path]"));
    const findRailTarget = route => {
      if (route === "/settings") {
        const settingsBtn = $("open-settings");
        if (settingsBtn) return settingsBtn;
      }
      return railItems.find(el => {
        const raw = String(el.getAttribute("data-path") || el.getAttribute("href") || "").trim();
        const cleanPath = raw.split(/[?#]/)[0].replace(/\/+$/, "");
        return cleanPath === route || cleanPath.endsWith(route);
      }) || null;
    };
    for (const [digit, route] of SHORTCUT_ALT_NAV_ROUTES) {
      const link = findRailTarget(route);
      if (link) addHint(link, formatShortcut("alt+" + digit), route);
    }
    addHint($("active-workspace"), formatShortcut("mod+k"), "workspace");
    addHint($("dock-toggle"), formatShortcut("mod+."), "dock");
    const primaryCta = document.querySelector("#release-primary-cta-bar md-filled-button, #case-primary-cta-bar md-filled-button");
    if (primaryCta) addHint(primaryCta, "CTA", "primary");
    return hints;
  }

  function showShortcutPeekOverlay() {
    if (!zone || paletteOpen || cheatsheetOpen) return;
    let ov = $("shortcut-peek-overlay");
    if (!ov) {
      ov = document.createElement("div");
      ov.id = "shortcut-peek-overlay";
      ov.className = "shortcut-peek-overlay";
      ov.setAttribute("aria-hidden", "true");
      document.body.appendChild(ov);
    }
    ov.replaceChildren();
    peekHintTargets = [];
    const hints = collectPeekTargets();
    for (const h of hints) {
      h.el.classList.add("shortcut-hint-target");
      peekHintTargets.push(h.el);
      const badge = document.createElement("kbd");
      badge.className = "shortcut-peek-badge";
      badge.textContent = h.keys;
      badge.style.left = Math.max(6, Math.round(h.rect.left + h.rect.width - 10)) + "px";
      badge.style.top = Math.max(6, Math.round(h.rect.top - 6)) + "px";
      ov.appendChild(badge);
    }
    const legend = document.createElement("div");
    legend.className = "shortcut-peek-legend";
    const items = [
      [formatShortcut("alt+1"), t("menu.inbox", "수신함")],
      [formatShortcut("alt+2"), t("menu.cases", "케이스")],
      [formatShortcut("alt+3"), t("menu.releases", "릴리즈")],
      [formatShortcut("mod+k"), t("shell.palette.short", "검색")],
      [formatShortcut("mod+."), t("shell.shortcut.dock", "독")],
      [formatShortcut("alt+/"), t("shell.shortcut.help", "전체 단축키")]
    ];
    for (const [k, lbl] of items) {
      const sp = document.createElement("span");
      sp.className = "shortcut-peek-legend-item";
      const kbd = document.createElement("kbd");
      kbd.textContent = k;
      const txt = document.createElement("span");
      txt.textContent = lbl;
      sp.append(kbd, txt);
      legend.appendChild(sp);
    }
    ov.appendChild(legend);
    ov.hidden = false;
    peekActive = true;
    shortcutPeek$?.next(true);
  }

  // --- 2. Keyboard Shortcuts Cheatsheet Modal (Alt+/ or ?) ---
  function closeShortcutCheatsheet() {
    cheatsheetOpen = false;
    const el = $("shortcut-cheatsheet");
    if (el) el.hidden = true;
  }

  function openShortcutCheatsheet() {
    closeCommandPalette();
    hideShortcutPeekOverlay();
    let el = $("shortcut-cheatsheet");
    if (!el) {
      el = document.createElement("div");
      el.id = "shortcut-cheatsheet";
      el.className = "shortcut-modal-backdrop";
      el.setAttribute("role", "dialog");
      el.setAttribute("aria-modal", "true");
      el.addEventListener("click", evt => { if (evt.target === el) closeShortcutCheatsheet(); });
      document.body.appendChild(el);
    }
    const panel = document.createElement("div");
    panel.className = "shortcut-modal-card";
    const head = document.createElement("div");
    head.className = "shortcut-modal-head";
    const title = document.createElement("h3");
    title.textContent = t("shell.shortcut.title", "키보드 단축키");
    const closeBtn = document.createElement("button");
    closeBtn.type = "button";
    closeBtn.className = "shortcut-modal-close";
    closeBtn.textContent = "×";
    closeBtn.setAttribute("aria-label", t("shell.close", "닫기"));
    closeBtn.onclick = closeShortcutCheatsheet;
    head.append(title, closeBtn);
    const list = document.createElement("div");
    list.className = "shortcut-modal-grid";
    const rows = [
      [formatShortcut("mod+k"), t("shell.shortcut.palette", "커맨드 팔레트 열기")],
      [formatShortcut("mod+."), t("shell.shortcut.dockToggle", "에이전트 독 열기 / 닫기")],
      [formatShortcut("alt-hold") + " / Ctrl", t("shell.shortcut.peek", "실시간 단축키 힌트 보기")],
      ["↑ / ↓", t("shell.shortcut.dockHistory", "독 이전 메시지 히스토리 순회")],
      [formatShortcut("alt+1") + " / G I", t("shell.shortcut.goInbox", "결정 수신함으로 이동")],
      [formatShortcut("alt+2") + " / G C", t("shell.shortcut.goCases", "케이스 화면으로 이동")],
      [formatShortcut("alt+3") + " / G R", t("shell.shortcut.goReleases", "릴리즈 화면으로 이동")],
      [formatShortcut("alt+4") + " / G A", t("shell.shortcut.goCompanions", "컴패니언 화면으로 이동")],
      [formatShortcut("alt+5") + " / G H", t("shell.shortcut.goHub", "산출물 허브로 이동")],
      [formatShortcut("alt+6") + " / G S", t("shell.shortcut.goSettings", "설정 화면으로 이동")],
      [formatShortcut("alt+/") + " / ?", t("shell.shortcut.help", "전체 단축키")],
      ["Esc", t("shell.shortcut.esc", "열린 팔레트·모달·독 닫기")]
    ];
    for (const [k, desc] of rows) {
      const row = document.createElement("div");
      row.className = "shortcut-modal-row";
      const kbd = document.createElement("kbd");
      kbd.textContent = k;
      const span = document.createElement("span");
      span.textContent = desc;
      row.append(kbd, span);
      list.appendChild(row);
    }
    panel.append(head, list);
    el.replaceChildren(panel);
    el.hidden = false;
    cheatsheetOpen = true;
  }

  // --- 3. Glassmorphism Command Palette (Cmd+K / Ctrl+K) ---
  function buildCommandPaletteItems(query = "") {
    const q = String(query || "").trim().toLowerCase();
    const out = [];
    const pushItem = (category, title, subtitle, keywords, run) => {
      const hay = [category, title, subtitle, keywords].filter(Boolean).join(" ").toLowerCase();
      if (q && !hay.includes(q)) return;
      out.push({category, title, subtitle, run});
    };
    // Screens
    const screens = [
      ["/inbox", t("menu.inbox", "결정 수신함"), formatShortcut("alt+1") + " alt+1 G I inbox"],
      ["/cases", t("menu.cases", "케이스"), formatShortcut("alt+2") + " alt+2 G C cases"],
      ["/releases", t("menu.releases", "릴리즈 및 배포"), formatShortcut("alt+3") + " alt+3 G R releases"],
      ["/companions", t("menu.seats", "컴패니언"), formatShortcut("alt+4") + " alt+4 G A companions seats"],
      ["/hub", t("menu.hub", "산출물"), formatShortcut("alt+5") + " alt+5 G H hub docs"],
      ["/agents", t("menu.agents", "런타임 · 스케줄러"), "agents runtime scheduler"],
      ["/routines", t("menu.routines", "루틴 실행 이력"), "routines rrun history schedule"],
      ["/cost", t("menu.cost", "비용 · 품질"), "cost tokens"],
      ["/settings", t("menu.settings", "설정"), formatShortcut("alt+6") + " alt+6 G S settings"]
    ];
    const catNav = t("shell.palette.catNav", "화면 이동");
    for (const [p, lbl, kw] of screens) {
      pushItem(catNav, lbl, p, kw, () => go(p));
    }
    // Workspaces
    const wsSel = $("active-workspace");
    if (wsSel && wsSel.querySelectorAll) {
      const catWs = t("shell.palette.catWorkspace", "워크스페이스 전환");
      for (const opt of wsSel.querySelectorAll("md-select-option, option")) {
        const val = opt.value ?? opt.getAttribute("value") ?? "";
        const lbl = (opt.textContent || "").trim() || (val || t("shell.nodeAdmin", "노드 관리"));
        pushItem(catWs, lbl, val || "node", "workspace " + val, () => {
          wsSel.value = val;
          wsSel.dispatchEvent(new Event("change", {bubbles: true}));
        });
      }
    }
    // Cached entities: companions, cases, releases
    const catEntity = t("shell.palette.catEntity", "항목 바로가기");
    for (const s of (dockSeats || []).slice(0, 20)) {
      const sid = s.seat_id || "";
      if (!sid) continue;
      pushItem(catEntity, s.display_name || s.name || sid, `/companions/${sid}`, `seat companion ${sid}`, () => go(`/companions/${encodeURIComponent(sid)}`));
    }
    if (mountedOutput?.menu === "cases" && Array.isArray(mountedOutput.body?.cases)) {
      for (const c of mountedOutput.body.cases.slice(0, 25)) {
        if (!c?.case_id) continue;
        pushItem(catEntity, `${c.case_id} — ${c.goal || ""}`, c.state || "", `case ${c.case_id}`, () => go(`/cases/${encodeURIComponent(c.case_id)}`));
      }
    }
    if (mountedReleases?.body && Array.isArray(mountedReleases.body.releases)) {
      for (const row of mountedReleases.body.releases.slice(0, 20)) {
        const r = row?.release || row;
        if (!r?.release_id) continue;
        pushItem(catEntity, `${r.version || r.release_id} — ${r.title || ""}`, r.release_id, `release ${r.version || ""} ${r.release_id}`, () => go(`/releases/${encodeURIComponent(r.release_id)}`));
      }
    }
    // Cached routines & routine runs (CASE-NERV-861)
    const rtCache = window.__nervRoutinesCache;
    const seenRoutineRuns = new Set();
    if (rtCache && Array.isArray(rtCache.runs)) {
      for (const run of rtCache.runs.slice(0, 20)) {
        if (!run?.run_id) continue;
        seenRoutineRuns.add(String(run.run_id).toUpperCase());
        const target = run.routine_id
          ? `/routines/${encodeURIComponent(run.routine_id)}?run=${encodeURIComponent(run.run_id)}`
          : `/routines?run=${encodeURIComponent(run.run_id)}`;
        pushItem(catEntity, `${run.run_id} — ${run.routine_title || run.routine_id || ""}`, run.seat_id || "", `routine rrun ${run.run_id} ${run.routine_id || ""} ${run.routine_title || ""}`, () => go(target));
      }
    }
    if (rtCache && Array.isArray(rtCache.routines)) {
      for (const rt of rtCache.routines.slice(0, 20)) {
        if (!rt?.id) continue;
        const target = rt.last_run_id
          ? `/routines/${encodeURIComponent(rt.id)}?run=${encodeURIComponent(rt.last_run_id)}`
          : `/routines/${encodeURIComponent(rt.id)}`;
        pushItem(catEntity, `${rt.title || rt.id}`, rt.last_run_id || rt.id, `routine ${rt.id} ${rt.title || ""} ${rt.last_run_id || ""}`, () => go(target));
      }
    }
    if (/^rrun-[a-z0-9-]+$/i.test(q)) {
      const upperRun = q.toUpperCase();
      if (!seenRoutineRuns.has(upperRun)) {
        pushItem(catEntity, `${upperRun} — ${t("routines.openRun", "루틴 실행 상세 열기")}`, `/routines?run=${upperRun}`, `rrun ${upperRun}`, () => go(`/routines?run=${encodeURIComponent(upperRun)}`));
      }
    }
    // Quick actions
    const catAct = t("shell.palette.catAction", "빠른 액션");
    pushItem(catAct, t("shell.palette.newCase", "새 케이스 개설"), "/cases/new", "new case", () => go("/cases/new"));
    pushItem(catAct, t("shell.palette.newRelease", "새 릴리즈 계획"), "/releases/new", "new release", () => go("/releases/new"));
    pushItem(catAct, t("shell.shortcut.dockToggle", "에이전트 독 열기 / 닫기"), formatShortcut("mod+."), "dock chat", () => {
      setDockDrawerOpen(!dockOpen);
      if (dockOpen) $("dock-input")?.focus?.();
    });
    pushItem(catAct, t("shell.shortcut.title", "키보드 단축키"), formatShortcut("alt+/"), "shortcut help", () => openShortcutCheatsheet());
    return out;
  }

  function renderCommandPaletteList() {
    const listEl = $("command-palette-list");
    if (!listEl) return;
    listEl.replaceChildren();
    if (!paletteItems.length) {
      const emptyEl = document.createElement("div");
      emptyEl.className = "command-palette-empty";
      emptyEl.textContent = t("shell.palette.empty", "일치하는 항목이 없습니다.");
      listEl.appendChild(emptyEl);
      return;
    }
    paletteIndex = Math.max(0, Math.min(paletteIndex, paletteItems.length - 1));
    paletteItems.forEach((item, idx) => {
      const btn = document.createElement("button");
      btn.type = "button";
      btn.className = "command-palette-item" + (idx === paletteIndex ? " is-selected" : "");
      btn.setAttribute("role", "option");
      btn.setAttribute("aria-selected", idx === paletteIndex ? "true" : "false");
      const left = document.createElement("span");
      left.className = "command-palette-main";
      const cat = document.createElement("small");
      cat.className = "command-palette-cat";
      cat.textContent = item.category;
      const title = document.createElement("strong");
      title.textContent = item.title;
      left.append(cat, title);
      const sub = document.createElement("span");
      sub.className = "command-palette-sub";
      sub.textContent = item.subtitle || "";
      btn.append(left, sub);
      btn.onclick = () => {
        closeCommandPalette();
        item.run();
      };
      listEl.appendChild(btn);
    });
  }

  function closeCommandPalette() {
    paletteOpen = false;
    const ov = $("command-palette");
    if (ov) ov.hidden = true;
  }

  function openCommandPalette() {
    closeShortcutCheatsheet();
    hideShortcutPeekOverlay();
    let ov = $("command-palette");
    if (!ov) {
      ov = document.createElement("div");
      ov.id = "command-palette";
      ov.className = "command-palette-backdrop";
      ov.setAttribute("role", "dialog");
      ov.setAttribute("aria-modal", "true");
      ov.addEventListener("click", evt => { if (evt.target === ov) closeCommandPalette(); });
      const card = document.createElement("div");
      card.className = "command-palette-card";
      const input = document.createElement("md-outlined-text-field");
      input.id = "command-palette-input";
      input.type = "search";
      input.className = "command-palette-input";
      input.setAttribute("autocomplete", "off");
      input.placeholder = t("shell.palette.placeholder", "화면, 워크스페이스, 케이스, 릴리즈, 액션 검색…");
      if (typeof rx !== "undefined" && rx && rx.fromEvent) {
        rx.fromEvent(input, "input")
          .pipe(rx.map(() => input.value), rx.debounceTime(60), rx.distinctUntilChanged())
          .subscribe(val => {
            paletteItems = buildCommandPaletteItems(val);
            paletteIndex = 0;
            renderCommandPaletteList();
          });
      } else {
        input.addEventListener("input", () => {
          paletteItems = buildCommandPaletteItems(input.value);
          paletteIndex = 0;
          renderCommandPaletteList();
        });
      }
      input.addEventListener("keydown", evt => {
        if (evt.key === "ArrowDown") {
          evt.preventDefault();
          if (paletteItems.length) { paletteIndex = (paletteIndex + 1) % paletteItems.length; renderCommandPaletteList(); }
        } else if (evt.key === "ArrowUp") {
          evt.preventDefault();
          if (paletteItems.length) { paletteIndex = (paletteIndex - 1 + paletteItems.length) % paletteItems.length; renderCommandPaletteList(); }
        } else if (evt.key === "Enter") {
          evt.preventDefault();
          const chosen = paletteItems[paletteIndex];
          if (chosen) { closeCommandPalette(); chosen.run(); }
        } else if (evt.key === "Escape") {
          evt.preventDefault();
          closeCommandPalette();
        }
      });
      const list = document.createElement("div");
      list.id = "command-palette-list";
      list.className = "command-palette-list";
      list.setAttribute("role", "listbox");
      card.append(input, list);
      ov.appendChild(card);
      document.body.appendChild(ov);
    }
    const inputEl = $("command-palette-input");
    if (inputEl) {
      inputEl.placeholder = t("shell.palette.placeholder", "화면, 워크스페이스, 케이스, 릴리즈, 액션 검색…");
      inputEl.value = "";
    }
    paletteItems = buildCommandPaletteItems("");
    paletteIndex = 0;
    renderCommandPaletteList();
    ov.hidden = false;
    paletteOpen = true;
    setTimeout(() => inputEl?.focus?.(), 10);
  }

  // --- 4. Global Key Listeners ---
  if (typeof document !== "undefined" && document.addEventListener) {
    document.addEventListener("keydown", e => {
      if (!zone) return;
      // Alt/Option or Control hold-to-peek detection: match e.key or physical e.code (for Korean IME Process events),
      // ignore OS key repeats while held.
      if ((isAltKeyEvent(e) && !e.metaKey && !e.ctrlKey && !e.shiftKey)
          || (isControlKeyEvent(e) && !e.metaKey && !e.altKey && !e.shiftKey)) {
        if (!e.repeat && !peekHoldTimer && !peekActive) {
          peekHoldTimer = setTimeout(() => {
            peekHoldTimer = null;
            showShortcutPeekOverlay();
          }, PEEK_HOLD_MS);
        }
        return;
      }

      const primaryMod = isPrimaryMod(e);
      const anyMod = e.metaKey || e.ctrlKey;
      const resolvedKey = resolveShortcutKey(e);
      const editableTarget = isEditableShortcutTarget(e.target);

      // Control hold-to-peek is hint-overlay display only: never intercept standard Ctrl+C/A/R/S/etc.
      const hadPeek = Boolean(peekHoldTimer || peekActive);
      if (hadPeek) hideShortcutPeekOverlay();

      if (e.key === "Escape") {
        disarmGoSequence();
        if (paletteOpen) { e.preventDefault(); closeCommandPalette(); return; }
        if (cheatsheetOpen) { e.preventDefault(); closeShortcutCheatsheet(); return; }
        if (hadPeek) { e.preventDefault(); return; }
        if (typeof window !== "undefined" && window.__nervInboxDrawer && typeof window.__nervInboxDrawer.isOpen === "function" && window.__nervInboxDrawer.isOpen()) {
          e.preventDefault();
          window.__nervInboxDrawer.close();
          return;
        }
        const confirmDlg = $("confirm");
        if (confirmDlg && confirmDlg.open) { e.preventDefault(); closeConfirm(); return; }
        if (dockOpen && (window.innerWidth <= 960 || document.body.classList.contains("dock-overlay"))) {
          setDockDrawerOpen(false);
        }
        return;
      }

      // Alt + 1..6 (screen navigation) & Alt + / (shortcut cheatsheet):
      // uses physical e.code so Korean IME and macOS Option special chars work identically,
      // but never intercepts while typing inside an editable input/textarea/select.
      if (!editableTarget && e.altKey && !anyMod && !e.shiftKey) {
        if (SHORTCUT_ALT_NAV_MAP[resolvedKey]) {
          e.preventDefault();
          disarmGoSequence();
          go(SHORTCUT_ALT_NAV_MAP[resolvedKey]);
          return;
        }
        if (resolvedKey === "/") {
          e.preventDefault();
          disarmGoSequence();
          if (cheatsheetOpen) closeShortcutCheatsheet();
          else openShortcutCheatsheet();
          return;
        }
      }

      if (primaryMod && !e.altKey && !e.shiftKey && resolvedKey === "k") {
        e.preventDefault();
        disarmGoSequence();
        if (paletteOpen) closeCommandPalette();
        else openCommandPalette();
        return;
      }
      if (primaryMod && !e.altKey && !e.shiftKey && resolvedKey === ".") {
        e.preventDefault();
        disarmGoSequence();
        setDockDrawerOpen(!dockOpen);
        if (dockOpen) setTimeout(() => $("dock-input")?.focus?.(), 20);
        return;
      }
      if (anyMod || e.altKey || editableTarget || hasActiveTextSelection()) return;

      if (resolvedKey === "?") {
        e.preventDefault();
        disarmGoSequence();
        if (cheatsheetOpen) closeShortcutCheatsheet();
        else openShortcutCheatsheet();
        return;
      }
      if (goSequenceArmed && SHORTCUT_GO_MAP[resolvedKey]) {
        e.preventDefault();
        const dest = SHORTCUT_GO_MAP[resolvedKey];
        disarmGoSequence();
        go(dest);
        return;
      }
      if (resolvedKey === "g" && !e.shiftKey) {
        goSequenceArmed = true;
        if (goSequenceTimer) clearTimeout(goSequenceTimer);
        goSequenceTimer = setTimeout(disarmGoSequence, 800);
        return;
      }
      disarmGoSequence();
    });

    document.addEventListener("keyup", e => {
      if (isPeekHoldKeyEvent(e)) hideShortcutPeekOverlay();
    });
    document.addEventListener("visibilitychange", () => {
      if (document.hidden) hideShortcutPeekOverlay();
    });
  }
  if (typeof window !== "undefined" && window.addEventListener) {
    window.addEventListener("blur", () => {
      disarmGoSequence();
      hideShortcutPeekOverlay();
    });
  }
