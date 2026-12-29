  let dockSnapshotTails = null;
  const dockSeatsRefreshReq$ = dockHasRx ? new rx.Subject() : null;
  const dockSeatsRefreshCancel$ = dockHasRx ? new rx.Subject() : null;
  if (dockSeatsRefreshReq$ && dockSeatsRefreshCancel$) {
    dockSeatsRefreshReq$
      .pipe(
        rx.switchMap(({incremental}) =>
          new rx.Observable(observer => {
            let cancelled = false;
            const current = epoch;
            dockSnapshotTails = new Map();
            request("/api/seats?zone=" + encodeURIComponent(zone))
              .then(data => {
                if (!cancelled && current === epoch) observer.next({data, err: null, incremental, current});
                observer.complete();
              })
              .catch(err => {
                if (!cancelled && current === epoch) observer.next({data: null, err, incremental, current});
                observer.complete();
              });
            return () => { cancelled = true; };
          }).pipe(rx.takeUntil(dockSeatsRefreshCancel$))
        )
      )
      .subscribe(({data, err, incremental, current}) => {
        applyDockSeatsRefreshResult(data, err, incremental, current);
      });
  }

  function resetAgentDock() {
    if (typeof CompanionOrderStore !== "undefined") CompanionOrderStore.resetAll();
    $("dock-output-reader")?.remove();
    cancelDockLiveRefresh();
    if (dockSeatsRefreshCancel$) dockSeatsRefreshCancel$.next();
    if (dockRecoveryCancel$) dockRecoveryCancel$.next();
    dockSnapshotTails = null;
    pendingAsyncCases.clear();
    resetDockDestination();
    if ($("dock-input")) $("dock-input").value = "";
    if ($("dock-send")) $("dock-send").disabled = false;
    dockSeatId = "";
    dockRenderedSeatId = "";
    dockPinnedToBottom = true;
    dockForceScrollPending = false;
    dockSeats = [];
    dockMessagesBySeat = Object.create(null);
    dockSessionBySeat = Object.create(null);
    dockPrivateSession = "";
    dockCaseBindings.clear();
    dockUnknownTailRefreshedIds.clear();
    dockUnreadBySeat = Object.create(null);
    dockFocused = null;
    dockLastChange = null;
    dockCaseRuns = [];
    setDockDrawerOpen(false);
    emitDockTarget({ seatId: "", sessionId: "", conversation: "private" });
    emitDockBusy(false);
    const dock = $("agent-dock");
    if (dock) dock.hidden = true;
    const msgs = $("dock-messages");
    if (msgs) msgs.replaceChildren();
    updateDockContextChip();
    renderDockMessages();
  }

  function updateDockSeatTitle() {
    const titleEl = $("dock-drawer-seat");
    if (!titleEl) return;
    const selected = dockSeats.find(s => s.seat_id === dockSeatId);
    titleEl.textContent = selected ? selected.display_name || formatNamedId(selected.name, selected.seat_id) : t("shell.dock.title", "에이전트 대화");
  }

  const dockRecoveryReq$ = rx ? new rx.Subject() : null;
  const dockRecoveryCancel$ = rx ? new rx.Subject() : null;
  if (rx && dockRecoveryReq$ && dockRecoveryCancel$) {
    dockRecoveryReq$
      .pipe(rx.exhaustMap(({expectedEpoch, delayMs}) =>
        rx.timer(delayMs).pipe(rx.takeUntil(dockRecoveryCancel$), rx.map(() => expectedEpoch))
      ))
      .subscribe(expectedEpoch => {
        if (expectedEpoch !== epoch || !zone || !hasReconnectingDockMessages()) return;
        refreshDockSeats({incremental: true});
      });
  }
  function hasReconnectingDockMessages() {
    for (const s of dockSeats) {
      const thread = dockMessagesBySeat[s.seat_id];
      if (Array.isArray(thread) && thread.some(m => m && m.role === "assistant" && m.pending && m._reconnecting)) {
        return true;
      }
    }
    return false;
  }
  function scheduleDockRecoverySync(expectedEpoch, delayMs = 2000) {
    if (zone && dockRecoveryReq$) dockRecoveryReq$.next({expectedEpoch, delayMs});
  }
  function reconcileReconnectingDockMessages(activeRuns) {
    const activeRunIds = new Set((activeRuns || []).map(r => r && r.run_id).filter(Boolean));
    const activeReqIds = new Set((activeRuns || []).map(r => r && r.request_id).filter(Boolean));
    let stillWaiting = false;
    for (const s of dockSeats) {
      const id = s.seat_id;
      const thread = dockMessagesBySeat[id];
      if (!Array.isArray(thread)) continue;
      for (const m of thread) {
        if (!m || m.role !== "assistant" || !m.pending || !m._reconnecting) continue;
        const stillRunning = (m.liveRunId && activeRunIds.has(m.liveRunId)) ||
          (m.requestId && activeReqIds.has(m.requestId));
        if (stillRunning) {
          m._reconnecting = false;
          m._reconnectMisses = 0;
          if (m.status === "reconnecting") m.status = "";
          replaceDockMessage(id, m);
          continue;
        }
        m._reconnectMisses = (m._reconnectMisses || 0) + 1;
        if (m._reconnectMisses >= 2) {
          m._reconnecting = false;
          m.liveRunId = "";
          m.pending = false;
          m.status = "interrupted";
          m.error = false;
          m.text = t("dock.interrupted", "서버 재시작 또는 연결 끊김으로 응답이 중단되었습니다. 다시 시도해 주세요.");
          replaceDockMessage(id, m);
        } else {
          stillWaiting = true;
        }
      }
    }
    if (stillWaiting) scheduleDockRecoverySync(epoch, 1500);
  }

  function makeDockMdSelectOption(value, label, selected = false, supportingText = "") {
    const opt = document.createElement("md-select-option");
    const cleanLabel = String(label || "");
    opt.setAttribute("value", value);
    opt.setAttribute("display-text", cleanLabel);
    try { opt.displayText = cleanLabel; } catch {}
    if (selected) {
      opt.setAttribute("selected", "");
      opt.selected = true;
    }
    const headline = document.createElement("div");
    headline.setAttribute("slot", "headline");
    headline.className = "dock-select-headline";
    headline.textContent = cleanLabel;
    opt.append(headline);
    if (supportingText) {
      const sup = document.createElement("div");
      sup.setAttribute("slot", "supporting-text");
      sup.className = "dock-select-supporting";
      sup.textContent = supportingText;
      opt.append(sup);
      opt.title = `${cleanLabel} · ${supportingText}`;
    } else {
      opt.title = cleanLabel;
    }
    return opt;
  }

  function syncDockMdSelectValue(sel, value) {
    if (!sel) return;
    const strVal = String(value ?? "");
    if (sel.dataset) sel.dataset.syncTarget = strVal;
    const applySelection = () => {
      if (sel.isConnected === false) return;
      const opts = typeof sel.querySelectorAll === "function"
        ? Array.from(sel.querySelectorAll("md-select-option"))
        : [];
      let matchedOpt = null;
      let matchedIdx = -1;
      opts.forEach((opt, idx) => {
        const match = opt.getAttribute("value") === strVal;
        if (match) {
          opt.setAttribute("selected", "");
          matchedOpt = opt;
          matchedIdx = idx;
        } else {
          opt.removeAttribute("selected");
        }
        opt.selected = match;
      });
      if (matchedOpt && typeof sel.select === "function") {
        try { sel.select(strVal); } catch {}
      } else if (matchedIdx >= 0 && typeof sel.selectIndex === "function") {
        try { sel.selectIndex(matchedIdx); } catch {}
      }
      sel.value = strVal;
      if (matchedIdx >= 0 && typeof sel.selectedIndex === "number" && sel.selectedIndex !== matchedIdx) {
        try { sel.selectedIndex = matchedIdx; } catch {}
      }
      if (matchedOpt && "displayText" in sel) {
        const labelText = (matchedOpt.getAttribute?.("display-text") || matchedOpt.querySelector?.('[slot="headline"]')?.textContent || matchedOpt.textContent || "").trim();
        if (labelText && sel.displayText !== labelText) {
          try { sel.displayText = labelText; } catch {}
        }
        const fullTitle = (matchedOpt.title || labelText || "").trim();
        if (fullTitle) sel.title = fullTitle;
      }
      if (typeof sel.requestUpdate === "function") {
        try { sel.requestUpdate(); } catch {}
      }
    };
    applySelection();
    if (sel.updateComplete && typeof sel.updateComplete.then === "function") {
      sel.updateComplete.then(() => {
        if (sel.dataset && String(sel.dataset.syncTarget ?? strVal) !== strVal) return;
        applySelection();
      }).catch(() => {});
    }
  }

  let dockOrderWorkspaceId = "";
  if (typeof CompanionOrderStore !== "undefined") {
    CompanionOrderStore.subscribe(() => {
      if (!zone || !Array.isArray(dockSeats) || dockSeats.length < 2) return;
      const wsScope = String(dockOrderWorkspaceId || workspaceID || "").trim();
      const reordered = CompanionOrderStore.sortItems(zone, wsScope, dockSeats, s => s?.seat_id);
      const changed = reordered.some((s, i) => s.seat_id !== dockSeats[i]?.seat_id);
      if (!changed) return;
      dockSeats = reordered;
      const sel = $("dock-seat");
      if (sel && typeof sel.replaceChildren === "function") {
        sel.replaceChildren();
        for (const s of dockSeats) {
          const label = s.display_name || formatNamedId(s.name, s.seat_id);
          sel.append(makeDockMdSelectOption(s.seat_id, label, s.seat_id === dockSeatId));
        }
        if (dockSeatId) syncDockMdSelectValue(sel, dockSeatId);
        if (typeof syncDockSeatUnreadBadges === "function") syncDockSeatUnreadBadges();
      }
    });
  }

  function ensureDockSelectionSynced() {
    const seatSel = $("dock-seat");
    const hasSeatOptions = Boolean(
      seatSel && typeof seatSel.querySelectorAll === "function" && seatSel.querySelectorAll("md-select-option").length > 0
    );
    if (!dockSeats.length) return;
    if (!dockSeatId || !dockSeats.some(s => s.seat_id === dockSeatId)) {
      dockSeatId = dockSeats[0]?.seat_id || "";
    }
    if (seatSel && dockSeatId) {
      if (!hasSeatOptions && typeof seatSel.append === "function") {
        for (const s of dockSeats) {
          const label = s.display_name || formatNamedId(s.name, s.seat_id);
          seatSel.append(makeDockMdSelectOption(s.seat_id, label, s.seat_id === dockSeatId));
        }
      }
      syncDockMdSelectValue(seatSel, dockSeatId);
      if (typeof syncDockSeatUnreadBadges === "function") {
        syncDockSeatUnreadBadges();
      }
    }
    if (typeof syncDockDestination === "function") {
      syncDockDestination();
    }
  }

  function applyDockSeatsRefreshResult(data, err, incremental, current) {
    const sel = $("dock-seat");
    if (current !== epoch) return;
    if (err) {
      if (!incremental) dockSeats = [];
      if (hasReconnectingDockMessages()) scheduleDockRecoverySync(current, 2500);
      dockSnapshotTails = null;
      syncAgentDockVisibility();
      return;
    }
    try {
      dockPrivateSession = data?.private_session || "";
      const rawSeats = data?.seats;
      let list = [];
      if (Array.isArray(rawSeats)) {
        list = rawSeats;
      } else if (rawSeats && typeof rawSeats === "object") {
        list = Object.entries(rawSeats).map(([id, s]) => ({
          ...(s && typeof s === "object" ? s : {}),
          seat_id: (s && s.seat_id) || id
        }));
      } else if (Array.isArray(data)) {
        list = data;
      }
      const filteredSeats = list.filter(s => s && s.seat_id);
      dockOrderWorkspaceId = String(data?.workspace_id || workspaceID || "").trim();
      let nextSeats;
      if (typeof CompanionOrderStore !== "undefined") {
        CompanionOrderStore.load(zone, dockOrderWorkspaceId).catch(() => {});
        nextSeats = CompanionOrderStore.sortItems(zone, dockOrderWorkspaceId, filteredSeats, s => s.seat_id);
      } else {
        nextSeats = filteredSeats.sort((a, b) => String(a.seat_id).localeCompare(String(b.seat_id)));
      }
      let seatsChanged = nextSeats.length !== dockSeats.length ||
        nextSeats.some((s, i) => s.seat_id !== dockSeats[i]?.seat_id || s.display_name !== dockSeats[i]?.display_name);
      dockSeats = nextSeats;
      let autoOpenDock = false;
      if (pendingDockSeatTarget && dockSeats.some(s => s.seat_id === pendingDockSeatTarget)) {
        if (dockSeatId !== pendingDockSeatTarget) {
          dockSeatId = pendingDockSeatTarget;
          seatsChanged = true;
        }
        pendingDockSeatTarget = "";
        autoOpenDock = true;
      }
      if (!dockSeats.some(s => s.seat_id === dockSeatId)) {
        resetDockDestination();
        if ($("dock-input")) $("dock-input").value = "";
        dockSeatId = dockSeats[0]?.seat_id || "";
      }
      const hasRenderedOptions = Boolean(
        sel && typeof sel.querySelectorAll === "function" && sel.querySelectorAll("md-select-option").length > 0
      );
      if (sel && (!incremental || seatsChanged || !hasRenderedOptions)) {
        sel.replaceChildren();
        for (const s of dockSeats) {
          const label = s.display_name || formatNamedId(s.name, s.seat_id);
          sel.append(makeDockMdSelectOption(s.seat_id, label, s.seat_id === dockSeatId));
        }
      }
      if (dockSeatId && sel) syncDockMdSelectValue(sel, dockSeatId);
      const prefSessions = data?.preferred_sessions && typeof data.preferred_sessions === "object"
        ? data.preferred_sessions
        : null;
      if (prefSessions) {
        for (const s of dockSeats) {
          if (!dockSessionBySeat[s.seat_id] && prefSessions[s.seat_id]) {
            dockSessionBySeat[s.seat_id] = String(prefSessions[s.seat_id]);
          }
        }
      }
      hydrateDockSeatHistory(data?.inquiries, prefSessions, incremental);
      syncDockLiveRuns(data?.active_runs, prefSessions);
      reconcileReconnectingDockMessages(data?.active_runs || []);
      renderDockOtherWorkspaceBanner(data?.other_workspace_runs || []);
      syncDockDestination();
      applyDockLiveTails(dockSnapshotTails);
      notifyAsyncCaseStream(data?.active_runs || []);
      updateDockSeatTitle();
      if (typeof updateDockHeaderCounts === "function") updateDockHeaderCounts();
      emitDockTarget();
      emitDockBusy();
      if (seatsChanged) renderDockMessages();
      if (autoOpenDock) setDockDrawerOpen(true);
    } finally {
      if (current === epoch) dockSnapshotTails = null;
    }
    syncAgentDockVisibility();
  }

  async function refreshDockSeats({incremental = false} = {}) {
    const sel = $("dock-seat");
    if (!sel || !zone || (!canOperate && !manager)) return;
    if (dockSeatsRefreshReq$) {
      dockSeatsRefreshReq$.next({incremental});
      return;
    }
    const current = epoch;
    dockSnapshotTails = new Map();
    try {
      const data = await request("/api/seats?zone=" + encodeURIComponent(zone));
      applyDockSeatsRefreshResult(data, null, incremental, current);
    } catch (err) {
      applyDockSeatsRefreshResult(null, err, incremental, current);
    }
  }

  function renderDockOtherWorkspaceBanner(runs) {
    const drawer = $("dock-drawer");
    const list = $("dock-messages");
    if (!drawer || !list) return;
    let banner = $("dock-other-ws-banner");
    const items = Array.isArray(runs) ? runs.filter(r => r && r.case_id && r.seat_id) : [];
    if (items.length === 0) {
      banner?.remove();
      return;
    }
    if (!banner) {
      banner = document.createElement("div");
      banner.id = "dock-other-ws-banner";
      banner.className = "dock-other-ws-banner";
      banner.style.cssText = "display:flex;flex-wrap:wrap;gap:6px;align-items:center;padding:6px 10px;border-bottom:1px solid var(--border-subtle,rgba(128,128,128,.2));font-size:12px;background:var(--surface-2,rgba(128,128,128,.08));";
      drawer.insertBefore(banner, list);
    }
    banner.replaceChildren();
    const label = document.createElement("span");
    label.textContent = t("dock.otherWsRunning", "다른 워크스페이스에서 실행 중:");
    label.style.opacity = "0.85";
    banner.appendChild(label);
    for (const run of items) {
      const btn = document.createElement("button");
      btn.type = "button";
      btn.className = "btn-chip";
      btn.style.cssText = "cursor:pointer;padding:2px 8px;border-radius:999px;border:1px solid var(--accent,#3b82f6);background:transparent;color:inherit;font-size:12px;";
      const wsLabel = run.workspace_id || t("shell.allWorkspaces", "노드 전체");
      btn.textContent = `[${wsLabel}] ${run.seat_id} · ${run.case_id}`;
      btn.title = run.request_summary || run.case_id;
      btn.onclick = () => openHandoffDock(run.workspace_id || "", run.seat_id, run.case_id);
      banner.appendChild(btn);
    }
  }

  let preferredCaseTab = null;

  function openHandoffCase(targetWS, caseId, focusRunsTab) {
    const cid = String(caseId || "").trim();
    if (focusRunsTab && cid) {
      preferredCaseTab = { caseId: cid, tab: "runs" };
    }
    const targetPath = cid ? "/cases/" + encodeURIComponent(cid) : "/cases";
    const nextWS = targetWS == null ? workspaceID : String(targetWS);
    if (nextWS !== workspaceID) {
      workspaceID = nextWS;
      saveWorkspaceID(workspaceID);
      syncWorkspaceURL(false, targetPath);
      evidenceInvalidated?.("*");
      enter(zone);
      return;
    }
    go(targetPath);
  }

  function openHandoffDock(targetWS, seatId, caseId) {
    const sid = String(seatId || "").trim();
    const cid = String(caseId || "").trim();
    const nextWS = targetWS == null ? workspaceID : String(targetWS);
    if (sid) pendingDockSeatTarget = sid;
    if (nextWS !== workspaceID) {
      const targetPath = cid ? "/cases/" + encodeURIComponent(cid) : appPath();
      if (cid) preferredCaseTab = { caseId: cid, tab: "runs" };
      workspaceID = nextWS;
      saveWorkspaceID(workspaceID);
      syncWorkspaceURL(false, targetPath);
      evidenceInvalidated?.("*");
      enter(zone);
      return;
    }
    if (sid && dockSeats.some(s => s.seat_id === sid)) {
      pendingDockSeatTarget = "";
      if (dockSeatId !== sid) {
        dockSeatId = sid;
        const sel = $("dock-seat");
        if (sel) syncDockMdSelectValue(sel, sid);
        updateDockSeatTitle();
        emitDockTarget();
        emitDockBusy();
        renderDockMessages();
      }
      setDockDrawerOpen(true);
      return;
    }
    setDockDrawerOpen(true);
    refreshDockSeats({ incremental: true });
  }

  function consumePreferredCaseTab(caseId) {
    if (preferredCaseTab && preferredCaseTab.caseId === String(caseId || "")) {
      const tab = preferredCaseTab.tab;
      preferredCaseTab = null;
      return tab;
    }
    return "";
  }

  function activateAncestorTabPanel(el) {
    if (!el || !el.isConnected) return false;
    let activated = false;
    let cur = el;
    while (cur && cur !== document.body) {
      const caseSec = cur.getAttribute?.("data-case-section");
      if (caseSec) {
        const tabKey = (caseSec === "issues" || caseSec === "artifacts" || caseSec === "plan") ? "resources" : caseSec;
        const card = cur.closest?.("[data-case-detail]") || cur.parentElement;
        const tabBtn = card?.querySelector?.(`[data-case-tab="${tabKey}"]`);
        if (tabBtn && tabBtn.getAttribute("data-active") !== "true") {
          const tabBar = tabBtn.closest?.("md-tabs");
          if (tabBar) {
            const allTabs = Array.from(tabBar.querySelectorAll("md-primary-tab, md-secondary-tab, [role='tab'], [data-case-tab]"));
            const idx = allTabs.indexOf(tabBtn);
            if (idx >= 0) {
              try { tabBar.activeTabIndex = idx; } catch {}
              try { tabBar.activeTab = tabBtn; } catch {}
            }
          }
          tabBtn.click();
          if (tabBar && tabBtn.getAttribute("data-active") !== "true") {
            tabBar.dispatchEvent(new Event("change", {bubbles: true}));
          }
          activated = true;
        }
      }
      if (cur.getAttribute?.("role") === "tabpanel") {
        // Companion tabs share a single panel. Its labelledby is authoritative.
        const labelledBy = cur.getAttribute("aria-labelledby");
        let tabBtn = labelledBy ? document.getElementById(labelledBy) : null;
        if (!tabBtn && cur.id) {
          const esc = typeof CSS !== "undefined" && CSS.escape ? CSS.escape(cur.id) : cur.id.replace(/["\\]/g, "\\$&");
          tabBtn = document.querySelector(`[role="tab"][aria-controls="${esc}"], md-primary-tab[aria-controls="${esc}"], md-secondary-tab[aria-controls="${esc}"]`);
        }
        if (tabBtn && (tabBtn.getAttribute("role") === "tab" || ["MD-PRIMARY-TAB","MD-SECONDARY-TAB"].includes(tabBtn.tagName)) && !tabBtn.active && !tabBtn.hasAttribute("active") && tabBtn.getAttribute("aria-selected") !== "true" && tabBtn.getAttribute("data-active") !== "true") {
          const tabBar = tabBtn.closest?.("md-tabs");
          if (tabBar) {
            const allTabs = Array.from(tabBar.querySelectorAll("md-primary-tab, md-secondary-tab, [role='tab']"));
            const idx = allTabs.indexOf(tabBtn);
            if (idx >= 0) {
              try { tabBar.activeTabIndex = idx; } catch {}
              try { tabBar.activeTab = tabBtn; } catch {}
            }
          }
          tabBtn.click();
          if (tabBar) tabBar.dispatchEvent(new Event("change", {bubbles: true}));
          activated = true;
        }
      }
      cur = cur.parentElement;
    }
    return activated;
  }

  function revealAndCheckVisible(el) {
    if (!el || !el.isConnected) return null;
    activateAncestorTabPanel(el);
    let cur = el.parentElement;
    while (cur) {
      if (cur.tagName === "DETAILS" && !cur.open) cur.open = true;
      cur = cur.parentElement;
    }
    if (el.hasAttribute("data-guide-json")) return el;
    const r = el.getBoundingClientRect();
    if (r.width <= 0 || r.height <= 0) return null;
    return el;
  }

  function resolveGuideTarget(selector, targetId) {
    return inspectGuideTarget(selector, targetId).el || null;
  }

  function inspectGuideTarget(selector, targetId) {
    const view = $("nerv-view") || document.body;
    const id = CSS.escape(String(targetId || ""));
    const scope = ["release-id","guide-release","case-id","issue-id","handoff","artifact-ref","node-id","project-id","seat-card","seat-editor"]
      .map(key => '[data-' + key + '="' + id + '"]').join(",");
    let matches;
    try {
      matches = Array.from((targetId ? view : document).querySelectorAll(selector || scope))
        .filter(el => !targetId || el.closest(scope));
    } catch { return {status:"missing"}; }
    const visible = matches.filter(el => el.checkVisibility?.({visibilityProperty:true,opacityProperty:true}) ?? el.getClientRects().length);
    if (visible.length) matches = visible;
    if (matches.length !== 1) return {status:matches.length ? "duplicate" : "missing"};
    const el = revealAndCheckVisible(matches[0]);
    if (!el || (!el.hasAttribute("data-guide-json") && el.checkVisibility?.({visibilityProperty:true}) === false)) return {status:"hidden"};
    if (el.disabled || el.closest("[disabled],[aria-disabled=true],[inert]")) return {status:"disabled"};
    return {el, status:"success"};
  }

  let activeGuideCleanup = null;

  function hideGuideOverlay() {
    if (activeGuideCleanup) {
      activeGuideCleanup();
      activeGuideCleanup = null;
    }
  }

