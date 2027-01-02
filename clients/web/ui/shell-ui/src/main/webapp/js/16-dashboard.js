  // Dashboard reads use the same authorization, ETags and cancellation as the detail screens.
  // CASE-NERV-1376: Progressive rendering — emits partial snapshots as each endpoint settles via onProgress.
  async function loadDashboard(scope, options, onProgress) {
    const reads = {cases: "cases" + scope + "&dashboard=1", routines: "routines/runs" + scope + "&range=7d&limit=100",
      releases: "releases" + scope + "&async=1&dashboard=1"};
    if (menus.some(m => m.id === "inbox")) reads.inbox = "inbox" + scope;
    if (!menus.length || menus.some(m => m.id === "agents")) reads.agents = "agents" + scope;
    const readKeys = Object.keys(reads);
    const pendingSet = new Set(readKeys);
    const snapshot = {
      cases: [],
      routines: [],
      runs: [],
      seats: [],
      releases: [],
      inbox: [],
      companion_workloads: [],
      errors: [],
      pending: Array.from(pendingSet),
      totalReads: readKeys.length,
      at: Date.now()
    };
    const isAborted = () => Boolean(options?.signal?.aborted);
    const emitProgress = (settledKey) => {
      if (typeof onProgress !== "function" || isAborted()) return;
      snapshot.pending = Array.from(pendingSet);
      snapshot.at = Date.now();
      try { onProgress(snapshot, settledKey); } catch (_) { /* isolate render listener errors */ }
    };
    const indicator = document.getElementById("dash-sync");
    if (indicator) indicator.textContent = t("dashboard.loading", "Refreshing…");
    // Mount dashboard shell immediately with per-section skeletons before any API returns
    emitProgress(null);
    await Promise.all(Object.entries(reads).map(async ([key, path]) => {
      try {
        const body = await request("/api/" + path + (key === "routines" ? "" : "&view=summary"), options);
        if ((body.zone && body.zone !== zone) || (workspaceID && body.workspace_id && body.workspace_id !== workspaceID)) {
          throw new Error("Scope changed");
        }
        const rows = key === "inbox" && !body.items && body.remote_requests ? [] : body[key === "inbox" ? "items" : key];
        if (rows !== null && !Array.isArray(rows)) throw new Error("Invalid projection");
        snapshot[key] = rows || [];
        if (key === "routines") {
          snapshot.runs = body.runs || [];
          snapshot.seats = body.seats || [];
        }
        if (key === "cases" && body.seats) snapshot.caseSeats = body.seats;
        if (key === "releases") {
          snapshot.warnings = body.unmerged_backmerge_warnings || [];
          snapshot.external_refreshing = body.external_refreshing;
        }
        if (key === "agents") {
          const rawWorkloads = Array.isArray(body.companion_workloads) ? body.companion_workloads : [];
          const activeRuns = Array.isArray(body.active_runs) ? body.active_runs : [];
          snapshot.companion_workloads = attachActiveRunOutputsToWorkloads(rawWorkloads, activeRuns);
          if (body.zone) snapshot.agentsZone = body.zone;
          if (body.workspace_id) snapshot.agentsWorkspaceId = body.workspace_id;
        }
      } catch (err) {
        if (err?.status === 401 || err?.name === "AbortError") throw err;
        snapshot.errors.push(key);
      } finally {
        pendingSet.delete(key);
        emitProgress(key);
      }
    }));
    snapshot.pending = [];
    snapshot.at = Date.now();
    return snapshot;
  }

  // CASE-NERV-1061: Shared companion display ordering & in-place workload matrix for /dashboard
  const DASH_WORKLOAD_ORDER_PREFIX = "nerv.companion_order.";
  const dashWorkloadState = {
    range: "7d",
    mobileStatus: "all",
    orderEditMode: false,
    draggingSeatId: null,
    scopeKey: "",
    customOrder: [],
    lastSeatIds: [],
    expandedDecks: new Set(),
    animatingExpandDecks: new Set(),
    animatingRestackDecks: new Set(),
    rowHeadSigs: new Map(),
    cellSigs: new Map(),
    cellOutputSigs: new Map(),
    lastWorkloads: [],
    lastSeatFilter: "",
    panelEl: null
  };

  function dashWorkloadScopeKey(z, ws) {
    return NervWorkloadModel.scopeKey(z, ws);
  }

  function loadDashCompanionOrder(scopeKey) {
    const out = [];
    try {
      if (typeof localStorage === "undefined") return out;
      const raw = localStorage.getItem(DASH_WORKLOAD_ORDER_PREFIX + scopeKey);
      if (!raw || !raw.trim()) return out;
      const parsed = JSON.parse(raw);
      if (!Array.isArray(parsed)) return out;
      const seen = new Set();
      for (const item of parsed) {
        if (typeof item !== "string") continue;
        const s = item.trim();
        if (s && !seen.has(s)) {
          seen.add(s);
          out.push(s);
        }
      }
    } catch (_) {
      // Ignore storage errors or malformed data
    }
    return out;
  }

  function saveDashCompanionOrder(scopeKey, order) {
    try {
      if (typeof localStorage === "undefined") return;
      localStorage.setItem(DASH_WORKLOAD_ORDER_PREFIX + scopeKey, JSON.stringify(order));
    } catch (_) {
      // Ignore storage quota/privacy mode errors
    }
  }

  function clearDashCompanionOrder(scopeKey) {
    try {
      if (typeof localStorage === "undefined") return;
      localStorage.removeItem(DASH_WORKLOAD_ORDER_PREFIX + scopeKey);
    } catch (_) {
      // Ignore storage errors
    }
  }

  function sortDashWorkloads(rows, customOrder) {
    return NervWorkloadModel.sortWorkloads(rows, customOrder);
  }

  function deduplicateDashWorkloadBuckets(wl) {
    return NervWorkloadModel.deduplicateBuckets(wl);
  }

  function normalizeDashWorkloadOutputSnippet(raw) {
    return NervWorkloadModel.normalizeOutputSnippet(raw);
  }

  function resolveDashWorkloadItemOutput(item) {
    return NervWorkloadModel.resolveItemOutput(item);
  }

  function attachActiveRunOutputsToWorkloads(workloads, activeRuns) {
    return NervWorkloadModel.attachActiveRunOutputs(workloads, activeRuns);
  }

  function dashWorkloadOutputSig(colKey, cellItems) {
    return NervWorkloadModel.outputSignature(colKey, cellItems);
  }

  function patchDashWorkloadCellOutputsInPlace(td, colKey, cellItems) {
    if (colKey !== "running" || !td || !cellItems || !cellItems.length) return;
    const cards = Array.from(td.querySelectorAll(".workload-kcard"));
    if (!cards.length) return;
    for (let i = 0; i < cards.length && i < cellItems.length; i++) {
      const card = cards[i];
      const item = cellItems[i];
      const snippet = resolveDashWorkloadItemOutput(item);
      let outEl = card.querySelector(".workload-kcard-output");
      if (snippet) {
        card.setAttribute("data-has-output", "true");
        if (!outEl) {
          outEl = document.createElement("div");
          outEl.className = "workload-kcard-output";
          const meta = card.querySelector(".workload-kcard-meta");
          const foot = card.querySelector(".workload-deck-footer");
          const anchor = meta || foot || null;
          if (anchor && anchor.parentElement === card) card.insertBefore(outEl, anchor);
          else card.append(outEl);
        }
        dashSetTextIfChanged(outEl, snippet);
        if (outEl.title !== snippet) outEl.title = snippet;
      } else {
        card.setAttribute("data-has-output", "false");
        if (outEl) outEl.remove();
      }
    }
  }

  function dashWorkloadCellSig(cellItems) {
    return NervWorkloadModel.cellSignature(cellItems);
  }

  function dashCompactIsoStamp(iso) {
    return NervWorkloadModel.compactIsoStamp(iso);
  }

  function dashSetTextIfChanged(el, text) {
    if (!el) return;
    const safe = text == null ? "" : String(text);
    if (el.textContent !== safe) el.textContent = safe;
  }

  function dashCssEscapeAttr(raw) {
    return String(raw || "").replace(/\\/g, "\\\\").replace(/"/g, "\\\"");
  }

  const dashKinds = NervDashboardModel.DASH_KINDS;
  const DASH_RELEASE_BLOCKER_LIMIT = NervDashboardModel.RELEASE_BLOCKER_LIMIT;
  function summarizeDashReleaseBlockers(r, mergeLabel) {
    return NervDashboardModel.summarizeReleaseBlockers(r, mergeLabel);
  }
  const dashTime = value => Date.parse(value) || 0;
  const dashStamp = value => value ? new Date(value).toLocaleString(lang, {month:"short", day:"numeric", hour:"2-digit", minute:"2-digit"}) : "—";
  const dashText = key => t("dashboard." + key, key);
  function formatDashActionMeta(item) {
    return NervDashboardModel.formatActionMeta(item, { dashText, dashStamp });
  }
  const dashCase = id => (menus.some(m => m.path === "/work") ? "/work/cases/" : "/cases/") + encodeURIComponent(id);
  const dashRelease = id => "/releases/" + encodeURIComponent(id);
  function dashRun(type, path, runId) {
    const run = encodeURIComponent(runId);
    return menus.some(m => m.path === "/work") ? "/work/runs/" + run
      : path + (type === "case" ? "?tab=runs&run=" : "?run=") + run;
  }
  function dashboardReleaseStages(row) {
    return NervDashboardModel.buildReleaseStages(row);
  }
  function dashboardModel(data, currentZone, workspace, filters) {
    return NervDashboardModel.buildDashboardModel(data, currentZone, workspace, filters, {
      dashText,
      hasWorkMenu: menus.some(m => m.path === "/work")
    });
  }

  function mountDashWorkloadShell(root) {
    dashWorkloadState.rowHeadSigs.clear();
    dashWorkloadState.cellSigs.clear();
    const sec = document.createElement("section");
    sec.id = "companion-workloads-panel";
    sec.className = "squad-matrix companion-workloads-panel workload-matrix";
    sec.setAttribute("data-mobile-status", dashWorkloadState.mobileStatus);
    sec.setAttribute("data-order-edit", dashWorkloadState.orderEditMode ? "true" : "false");
    root.append(sec);

    const head = document.createElement("header");
    head.className = "panel-head workload-panel-head";
    sec.append(head);

    const titles = document.createElement("div");
    head.append(titles);
    const eyebrow = document.createElement("p");
    eyebrow.className = "eyebrow";
    eyebrow.textContent = "COMPANION WORKLOADS";
    titles.append(eyebrow);
    const titleEl = document.createElement("h3");
    titleEl.setAttribute("data-workload-title", "true");
    titleEl.textContent = t("agents.workloadTitle", "컴패니언 업무 현황");
    titles.append(titleEl);
    const subEl = document.createElement("span");
    subEl.className = "panel-sub";
    subEl.setAttribute("data-workload-subtitle", "true");
    subEl.textContent = t("agents.workloadSubtitle", "각 컴패니언의 최근 활동량, 수행 중·완료 작업 및 예정된 케이스·루틴을 한눈에 확인합니다.");
    titles.append(subEl);

    const headControls = document.createElement("div");
    headControls.className = "workload-head-controls";
    head.append(headControls);

    const orderToolbar = document.createElement("div");
    orderToolbar.className = "workload-order-toolbar";
    headControls.append(orderToolbar);

    const editOrderBtn = document.createElement("md-outlined-button");
    editOrderBtn.id = "workload-order-edit-btn";
    editOrderBtn.className = "workload-order-edit-btn";
    editOrderBtn.setAttribute("aria-pressed", dashWorkloadState.orderEditMode ? "true" : "false");
    editOrderBtn.textContent = t("agents.workloadOrderEdit", "순서 편집");
    editOrderBtn.addEventListener("click", evt => {
      evt.preventDefault();
      dashWorkloadState.orderEditMode = !dashWorkloadState.orderEditMode;
      reconcileDashWorkloadMatrix(sec, dashWorkloadState.lastWorkloads, dashWorkloadState.scopeKey, dashWorkloadState.lastSeatFilter);
    });
    orderToolbar.append(editOrderBtn);

    const resetOrderBtn = document.createElement("md-text-button");
    resetOrderBtn.id = "workload-order-reset-btn";
    resetOrderBtn.className = "workload-order-reset-btn";
    resetOrderBtn.textContent = t("agents.workloadOrderReset", "기본 순서");
    resetOrderBtn.setAttribute("hidden", "");
    resetOrderBtn.addEventListener("click", evt => {
      evt.preventDefault();
      const {zone: z, workspaceId: ws} = dashWorkloadScopeParts();
      if (typeof CompanionOrderStore !== "undefined") {
        CompanionOrderStore.reset(z, ws).then(() => {
          dashWorkloadState.customOrder = CompanionOrderStore.snapshot(z, ws).seat_ids;
          if (sec.isConnected) reconcileDashWorkloadMatrix(sec, dashWorkloadState.lastWorkloads, dashWorkloadState.scopeKey, dashWorkloadState.lastSeatFilter);
        });
      } else {
        clearDashCompanionOrder(dashWorkloadState.scopeKey);
        dashWorkloadState.customOrder = [];
      }
      reconcileDashWorkloadMatrix(sec, dashWorkloadState.lastWorkloads, dashWorkloadState.scopeKey, dashWorkloadState.lastSeatFilter);
    });
    if (typeof CompanionOrderStore !== "undefined") {
      const unsubDashOrder = CompanionOrderStore.subscribe(() => {
        if (dashWorkloadState.panelEl && dashWorkloadState.panelEl.isConnected) {
          reconcileDashWorkloadMatrix(dashWorkloadState.panelEl, dashWorkloadState.lastWorkloads, dashWorkloadState.scopeKey, dashWorkloadState.lastSeatFilter);
        }
        const flowSeatSel = document.querySelector('[data-dash-slot="work_flow"] [name="seat_id"], .dash-flow-filters [name="seat_id"]');
        if (flowSeatSel && flowSeatSel.isConnected) {
          const opts = Array.from(flowSeatSel.querySelectorAll("md-select-option, option"));
          const nonEmpty = opts.filter(o => (o.value || o.getAttribute("value") || "") !== "");
          if (nonEmpty.length > 1) {
            const byVal = new Map(nonEmpty.map(o => [o.value || o.getAttribute("value") || "", o]));
            const sortedVals = CompanionOrderStore.sortIds(zone, workspaceID, Array.from(byVal.keys()));
            for (const v of sortedVals) {
              const opt = byVal.get(v);
              if (opt) flowSeatSel.appendChild(opt);
            }
          }
        }
      });
      if (typeof onPageCleanup === "function") onPageCleanup(unsubDashOrder);
    }
    orderToolbar.append(resetOrderBtn);

    const rangeGroup = document.createElement("md-chip-set");
    rangeGroup.className = "workload-range-toggle";
    rangeGroup.setAttribute("role", "group");
    rangeGroup.setAttribute("aria-label", t("agents.workloadRangeAria", "집계 기간 선택"));
    for (const [rKey, rLbl] of [
      ["24h", t("agents.workloadRange24h", "최근 24시간")],
      ["7d", t("agents.workloadRange7d", "최근 7일")]
    ]) {
      const btn = document.createElement("md-filter-chip");
      const isSel = rKey === dashWorkloadState.range;
      btn.setAttribute("label", rLbl);
      btn.className = "workload-range-btn" + (isSel ? " is-active" : "");
      btn.setAttribute("data-workload-range", rKey);
      btn.setAttribute("aria-pressed", isSel ? "true" : "false");
      if (typeof slotNervIcon === "function") slotNervIcon(btn, "icon", "clock", { size: "xs" });
      if (isSel) {
        btn.selected = true;
        btn.setAttribute("selected", "");
      }
      btn.addEventListener("click", evt => {
        evt.preventDefault();
        if (rKey === dashWorkloadState.range) {
          btn.selected = true;
          btn.setAttribute("selected", "");
          return;
        }
        dashWorkloadState.range = rKey;
        reconcileDashWorkloadMatrix(sec, dashWorkloadState.lastWorkloads, dashWorkloadState.scopeKey, dashWorkloadState.lastSeatFilter);
      });
      rangeGroup.append(btn);
    }
    headControls.append(rangeGroup);

    const mobileFilterBar = document.createElement("md-chip-set");
    mobileFilterBar.className = "workload-mobile-filters";
    mobileFilterBar.setAttribute("role", "group");
    mobileFilterBar.setAttribute("aria-label", t("agents.workloadTitle", "컴패니언 업무 현황"));
    for (const [fKey, fLbl, fTone] of [
      ["all", t("agents.filterAll", "전체"), "neutral"],
      ["running", t("agents.workloadColRunning", "진행 중"), "active"],
      ["queued", t("agents.workloadColQueued", "대기"), "warn"],
      ["done", t("agents.workloadColDone", "완료"), "done"]
    ]) {
      const btn = document.createElement("md-filter-chip");
      const isAct = fKey === dashWorkloadState.mobileStatus;
      btn.setAttribute("label", fLbl + " (0)");
      btn.className = "workload-mobile-filter-btn" + (isAct ? " is-active" : "");
      btn.setAttribute("data-workload-mobile-filter", fKey);
      btn.setAttribute("data-tone", fTone);
      if (isAct) {
        btn.selected = true;
        btn.setAttribute("selected", "");
      }
      btn.addEventListener("click", () => {
        dashWorkloadState.mobileStatus = fKey;
        sec.setAttribute("data-mobile-status", fKey);
        syncDashWorkloadMobileChips(sec, -1, -1, -1);
      });
      mobileFilterBar.append(btn);
    }
    sec.append(mobileFilterBar);

    const scroll = document.createElement("div");
    scroll.id = "companion-workloads-grid";
    scroll.className = "matrix-scroll workload-matrix-scroll";
    sec.append(scroll);

    const table = document.createElement("table");
    table.className = "matrix-table workload-matrix-table";
    table.setAttribute("aria-label", t("agents.workloadTitle", "컴패니언 업무 현황"));
    scroll.append(table);

    const thead = document.createElement("thead");
    table.append(thead);
    const headRow = document.createElement("tr");
    thead.append(headRow);
    const corner = document.createElement("th");
    corner.className = "matrix-corner workload-matrix-corner";
    corner.setAttribute("scope", "col");
    const cornerSpan = document.createElement("span");
    cornerSpan.setAttribute("data-workload-corner", "true");
    cornerSpan.textContent = t("agents.workloadMatrixCorner", "컴패니언 ╲ 상태");
    corner.append(cornerSpan);
    headRow.append(corner);

    for (const [colKey, colLbl, tone, colIcon] of [
      ["queued", t("agents.workloadColQueued", "대기"), "warn", "clock"],
      ["running", t("agents.workloadColRunning", "진행 중"), "active", "bolt"],
      ["done", t("agents.workloadColDone", "완료"), "done", "circle-check"]
    ]) {
      const th = document.createElement("th");
      th.className = "workload-col-head";
      th.setAttribute("scope", "col");
      th.setAttribute("data-workload-col", colKey);
      const wrap = document.createElement("div");
      wrap.className = "workload-col-head-inner";
      const ic = typeof nervIcon === "function" ? nervIcon(colIcon, { size: "sm" }) : null;
      const titleSpan = document.createElement("span");
      titleSpan.className = "workload-col-title";
      titleSpan.textContent = colLbl;
      const badge = document.createElement("span");
      badge.className = "workload-col-count";
      badge.setAttribute("data-tone", tone);
      badge.textContent = "0";
      if (ic) wrap.append(ic);
      wrap.append(titleSpan, badge);
      th.append(wrap);
      headRow.append(th);
    }

    table.append(document.createElement("tbody"));
    dashWorkloadState.panelEl = sec;
    return sec;
  }

  function syncDashWorkloadRangeChips(sec) {
    for (const btn of sec.querySelectorAll(".workload-range-btn[data-workload-range]")) {
      const rKey = btn.getAttribute("data-workload-range");
      const isSel = dashWorkloadState.range === rKey;
      const lbl = rKey === "24h"
        ? t("agents.workloadRange24h", "최근 24시간")
        : t("agents.workloadRange7d", "최근 7일");
      if (btn.getAttribute("label") !== lbl) btn.setAttribute("label", lbl);
      btn.classList.toggle("is-active", isSel);
      btn.setAttribute("aria-pressed", isSel ? "true" : "false");
      btn.selected = isSel;
      if (isSel) btn.setAttribute("selected", "");
      else btn.removeAttribute("selected");
    }
  }

  function syncDashWorkloadMobileChips(sec, totalRunning, totalQueued, totalDone) {
    const updateCounts = totalRunning >= 0;
    const totalAll = totalRunning + totalQueued + totalDone;
    for (const btn of sec.querySelectorAll(".workload-mobile-filter-btn[data-workload-mobile-filter]")) {
      const fKey = btn.getAttribute("data-workload-mobile-filter");
      const sel = dashWorkloadState.mobileStatus === fKey;
      btn.classList.toggle("is-active", sel);
      btn.selected = sel;
      if (sel) btn.setAttribute("selected", "");
      else btn.removeAttribute("selected");
      if (updateCounts) {
        let lbl;
        if (fKey === "running") lbl = t("agents.workloadColRunning", "진행 중") + " (" + totalRunning + ")";
        else if (fKey === "queued") lbl = t("agents.workloadColQueued", "대기") + " (" + totalQueued + ")";
        else if (fKey === "done") lbl = t("agents.workloadColDone", "완료") + " (" + totalDone + ")";
        else lbl = t("agents.filterAll", "전체") + " (" + totalAll + ")";
        if (btn.getAttribute("label") !== lbl) btn.setAttribute("label", lbl);
      }
    }
  }

  function dashWorkloadColLabel(colKey) {
    if (colKey === "running") return t("agents.workloadColRunning", "진행 중");
    if (colKey === "queued") return t("agents.workloadColQueued", "대기");
    return t("agents.workloadColDone", "완료");
  }

  function dashWorkloadCardMode(colKey, item) {
    return NervWorkloadModel.cardMode(colKey, item);
  }

  function populateDashWorkloadKCardContent(card, item, cardMode) {
    const kind = item?.kind === "routine" ? "routine" : "case";
    const id = String(item?.id || "");
    const title = String(item?.title || "");
    const schedule = String(item?.schedule || "");
    const at = String(item?.at || "");

    const topRow = document.createElement("div");
    topRow.className = "workload-kcard-top";
    const idCluster = document.createElement("span");
    idCluster.className = "workload-kcard-id-cluster";
    const kindBadge = document.createElement("span");
    kindBadge.className = "workload-kind-tag has-fa-icon";
    kindBadge.setAttribute("data-work-kind", kind);
    kindBadge.setAttribute("data-tone", cardMode === "running" ? "active" : (cardMode === "error" ? "error" : (kind === "routine" ? "done" : "neutral")));
    const kindIc = typeof nervIcon === "function" ? nervIcon(kind === "routine" ? "arrows-rotate" : "folder-open", { size: "xs" }) : null;
    if (kindIc) kindBadge.append(kindIc);
    const kindLbl = document.createElement("span");
    kindLbl.textContent = kind === "routine"
      ? t("agents.workloadKindRoutine", "루틴")
      : t("agents.workloadKindCase", "케이스");
    kindBadge.append(kindLbl);
    idCluster.append(kindBadge);
    if (id) {
      const code = document.createElement("code");
      code.className = "workload-kcard-id";
      code.textContent = id;
      idCluster.append(code);
    }
    topRow.append(idCluster);

    let stateLabel, stateTone, stateIcon;
    if (cardMode === "running") {
      stateLabel = t("agents.workloadStatusRunning", "실행 중");
      stateTone = "active";
      stateIcon = "bolt";
    } else if (cardMode === "error") {
      stateLabel = t("agents.workloadOutcomeError", "오류");
      stateTone = "error";
      stateIcon = "triangle-exclamation";
    } else if (cardMode === "queued") {
      stateLabel = item.queue_position > 0 ? t("agents.workloadOutcomeQueued", "대기") + " #" + item.queue_position :
        item.progress?.state ? t("cases.progress." + item.progress.state, item.progress.state) : t("agents.workloadOutcomeQueued", "대기");
      stateTone = "warn";
      stateIcon = "clock";
    } else {
      stateLabel = t("agents.workloadOutcomeDone", "완료");
      stateTone = "done";
      stateIcon = "circle-check";
    }
    const stTag = document.createElement("span");
    stTag.className = "workload-kcard-state has-fa-icon";
    stTag.setAttribute("data-tone", stateTone);
    const stIc = typeof nervIcon === "function" ? nervIcon(stateIcon, { size: "xs" }) : null;
    if (stIc) stTag.append(stIc);
    const stTxt = document.createElement("span");
    stTxt.textContent = stateLabel;
    stTag.append(stTxt);
    topRow.append(stTag);
    card.append(topRow);

    const titleDiv = document.createElement("div");
    titleDiv.className = "workload-kcard-title";
    titleDiv.textContent = title || id;
    card.append(titleDiv);
    if (cardMode === "queued" && item.progress && !item.queue_position) {
      const {owner,target,reason,next} = item.progress;
      const detail = document.createElement("small");
      detail.textContent = [item.progress.ownerLabel || owner,target,reason,next].filter(Boolean).join(" · ");
      detail.style.overflowWrap = "anywhere";
      card.append(detail);
    }

    const todoTotal = Number(item?.todo_total) || 0;
    card.setAttribute("data-has-todo", todoTotal > 0 ? "true" : "false");
    if (todoTotal > 0) {
      const todoCurrentIdx = Number(item?.todo_current_index) || 0;
      const todoCompleted = Number(item?.todo_completed) || 0;
      const todoCurrentTitle = String(item?.todo_current_title || "").trim();
      const stepNum = todoCurrentIdx > 0 ? todoCurrentIdx : Math.min(todoCompleted, todoTotal);
      const stepRatio = stepNum + "/" + todoTotal;
      const todoRow = document.createElement("div");
      todoRow.className = "workload-kcard-todo";
      todoRow.setAttribute("data-tone", cardMode === "running" ? "active" : (cardMode === "error" ? "error" : "neutral"));
      todoRow.title = todoCurrentTitle ? (stepRatio + " · " + todoCurrentTitle) : stepRatio;
      const stepSpan = document.createElement("span");
      stepSpan.className = "workload-kcard-todo-step";
      stepSpan.textContent = stepRatio;
      todoRow.append(stepSpan);
      if (todoCurrentTitle) {
        const titleSpan = document.createElement("span");
        titleSpan.className = "workload-kcard-todo-title";
        titleSpan.textContent = todoCurrentTitle;
        todoRow.append(titleSpan);
      }
      card.append(todoRow);
    }

    const outputSnippet = cardMode === "running" ? resolveDashWorkloadItemOutput(item) : "";
    card.setAttribute("data-has-output", outputSnippet ? "true" : "false");
    if (outputSnippet) {
      const outDiv = document.createElement("div");
      outDiv.className = "workload-kcard-output";
      outDiv.textContent = outputSnippet;
      outDiv.title = outputSnippet;
      card.append(outDiv);
    }

    let trail = "";
    if (schedule) trail = schedule + (at ? " · " + dashCompactIsoStamp(at) : "");
    else if (at) trail = dashCompactIsoStamp(at);
    if (trail) {
      const metaDiv = document.createElement("div");
      metaDiv.className = "workload-kcard-meta";
      metaDiv.textContent = trail;
      card.append(metaDiv);
    }
  }

  function appendDashWorkloadKCard(container, item, cardMode) {
    const kind = item?.kind === "routine" ? "routine" : "case";
    const id = String(item?.id || "");
    const card = document.createElement("button");
    card.type = "button";
    card.className = "workload-kcard is-" + cardMode;
    card.setAttribute("data-work-kind", kind);
    card.setAttribute("data-work-id", id);
    card.setAttribute("data-work-bucket", cardMode);
    populateDashWorkloadKCardContent(card, item, cardMode);
    card.addEventListener("click", () => {
      if (kind === "case" && id) {
        go(dashCase(id));
      } else if (kind === "routine" && id) {
        go((menus.some(m => m.path === "/work") ? "/work/routines/" : "/agents") + (menus.some(m => m.path === "/work") ? encodeURIComponent(id) : ""));
      } else {
        go("/agents");
      }
    });
    container.append(card);
    return card;
  }

  function dashPrefersReducedMotion() {
    return Boolean(window.matchMedia && window.matchMedia("(prefers-reduced-motion: reduce)").matches);
  }

  function populateDashWorkloadCell(td, seatId, colKey, cellItems, totalCount) {
    td.innerHTML = "";
    td.setAttribute("data-empty", cellItems.length === 0 ? "true" : "false");
    const deckKey = seatId + ":" + colKey;
    const displayTotal = Math.max(cellItems.length, totalCount);

    if (!cellItems.length) {
      const emptyEl = document.createElement("span");
      emptyEl.className = "workload-cell-empty";
      emptyEl.textContent = "—";
      td.append(emptyEl);
      return;
    }
    if (cellItems.length === 1) {
      appendDashWorkloadKCard(td, cellItems[0], dashWorkloadCardMode(colKey, cellItems[0]));
      return;
    }

    const expanded = dashWorkloadState.expandedDecks.has(deckKey);
    const animateExpand = expanded && dashWorkloadState.animatingExpandDecks.delete(deckKey);
    const animateRestack = !expanded && dashWorkloadState.animatingRestackDecks.delete(deckKey);
    const deck = document.createElement("div");
    let deckCls = "workload-deck" + (expanded ? " is-expanded" : " is-stacked");
    if (animateExpand) deckCls += " is-expanding";
    if (animateRestack) deckCls += " is-restacked";
    deck.className = deckCls;
    if (animateExpand) {
      window.setTimeout(() => { if (deck.isConnected) deck.classList.remove("is-expanding"); }, 480);
    }
    if (animateRestack) {
      window.setTimeout(() => { if (deck.isConnected) deck.classList.remove("is-restacked"); }, 240);
    }
    const topItem = cellItems[0];
    const topMode = dashWorkloadCardMode(colKey, topItem);
    deck.setAttribute("data-deck-key", deckKey);
    deck.setAttribute("data-deck-count", String(displayTotal));
    deck.setAttribute("data-deck-tone", topMode);
    td.append(deck);

    if (!expanded) {
      const trigger = document.createElement("button");
      trigger.type = "button";
      trigger.className = "workload-deck-trigger";
      trigger.setAttribute("aria-expanded", "false");
      if (cellItems.length >= 3) {
        const l3 = document.createElement("span");
        l3.className = "workload-deck-layer layer-3";
        l3.setAttribute("aria-hidden", "true");
        trigger.append(l3);
      }
      const l2 = document.createElement("span");
      l2.className = "workload-deck-layer layer-2";
      l2.setAttribute("aria-hidden", "true");
      trigger.append(l2);

      const front = document.createElement("div");
      front.className = "workload-kcard is-" + topMode + " workload-deck-top";
      front.setAttribute("data-work-kind", topItem?.kind === "routine" ? "routine" : "case");
      populateDashWorkloadKCardContent(front, topItem, topMode);
      const deckFoot = document.createElement("div");
      deckFoot.className = "workload-deck-footer";
      const pill = document.createElement("span");
      pill.className = "workload-deck-count-pill";
      pill.textContent = t("agents.workloadDeckMoreItems", "+{0}건", {0: displayTotal - 1});
      const hint = document.createElement("span");
      hint.className = "workload-deck-hint";
      hint.textContent = t("agents.workloadDeckExpand", "덱 펼치기") + " ▾";
      deckFoot.append(pill, hint);
      front.append(deckFoot);
      trigger.append(front);
      trigger.addEventListener("click", () => {
        const prevDeckH = typeof deck.getBoundingClientRect === "function" ? deck.getBoundingClientRect().height : 0;
        dashWorkloadState.expandedDecks.add(deckKey);
        if (!dashPrefersReducedMotion()) {
          dashWorkloadState.animatingExpandDecks.add(deckKey);
        }
        const renderSig = dashWorkloadCellSig(cellItems) + "|tot=" + displayTotal + "|exp=1|lang=" + lang;
        dashWorkloadState.cellSigs.set(deckKey, renderSig);
        populateDashWorkloadCell(td, seatId, colKey, cellItems, totalCount);
        const nextDeck = td.querySelector(".workload-deck");
        if (nextDeck && prevDeckH > 0 && typeof NervSectionMotion !== "undefined") {
          const nextDeckH = typeof nextDeck.getBoundingClientRect === "function" ? nextDeck.getBoundingClientRect().height : 0;
          if (nextDeckH > 0) NervSectionMotion.animateHeight(nextDeck, prevDeckH, nextDeckH, { durationMs: 220, allowDuringFormEdit: true });
        }
        const nextBtn = td.querySelector(".workload-deck-collapse");
        if (nextBtn) nextBtn.focus();
      });
      deck.append(trigger);
    } else {
      const collapseBtn = document.createElement("button");
      collapseBtn.type = "button";
      collapseBtn.className = "workload-deck-collapse";
      collapseBtn.setAttribute("aria-expanded", "true");
      collapseBtn.textContent = t("agents.workloadDeckCollapse", "카드 덱 접기 ({0}건)", {0: displayTotal}) + " ▴";
      collapseBtn.addEventListener("click", () => {
        if (deck.classList.contains("is-collapsing")) return;
        if (dashPrefersReducedMotion()) {
          dashWorkloadState.expandedDecks.delete(deckKey);
          const renderSig = dashWorkloadCellSig(cellItems) + "|tot=" + displayTotal + "|exp=0|lang=" + lang;
          dashWorkloadState.cellSigs.set(deckKey, renderSig);
          populateDashWorkloadCell(td, seatId, colKey, cellItems, totalCount);
          const nextTrigger = td.querySelector(".workload-deck-trigger");
          if (nextTrigger) nextTrigger.focus();
          return;
        }
        const prevDeckH = typeof deck.getBoundingClientRect === "function" ? deck.getBoundingClientRect().height : 0;
        collapseBtn.disabled = true;
        deck.classList.remove("is-expanding");
        deck.classList.add("is-collapsing");
        window.setTimeout(() => {
          if (!td.isConnected) return;
          dashWorkloadState.expandedDecks.delete(deckKey);
          dashWorkloadState.animatingRestackDecks.add(deckKey);
          const renderSig = dashWorkloadCellSig(cellItems) + "|tot=" + displayTotal + "|exp=0|lang=" + lang;
          dashWorkloadState.cellSigs.set(deckKey, renderSig);
          populateDashWorkloadCell(td, seatId, colKey, cellItems, totalCount);
          const nextDeck = td.querySelector(".workload-deck");
          if (nextDeck && prevDeckH > 0 && typeof NervSectionMotion !== "undefined") {
            const nextDeckH = typeof nextDeck.getBoundingClientRect === "function" ? nextDeck.getBoundingClientRect().height : 0;
            if (nextDeckH > 0) NervSectionMotion.animateHeight(nextDeck, prevDeckH, nextDeckH, { durationMs: 220, allowDuringFormEdit: true });
          }
          const nextTrigger = td.querySelector(".workload-deck-trigger");
          if (nextTrigger) nextTrigger.focus();
        }, 190);
      });
      deck.append(collapseBtn);

      const listEl = document.createElement("div");
      listEl.className = "workload-deck-list";
      const total = cellItems.length;
      for (let i = 0; i < total; i++) {
        const card = appendDashWorkloadKCard(listEl, cellItems[i], dashWorkloadCardMode(colKey, cellItems[i]));
        card.style.setProperty("--deck-index", String(Math.min(i, 6)));
        card.style.setProperty("--deck-reverse-index", String(Math.min(total - 1 - i, 6)));
      }
      deck.append(listEl);
    }
  }

  function renderCompanionOrderBanner(container, z, ws, knownSeatIds, onMutated) {
    if (!container || typeof CompanionOrderStore === "undefined") return;
    const snap = CompanionOrderStore.snapshot(z, ws, knownSeatIds);
    const showLegacy = snap.has_legacy;
    const showMode = snap.mode === "browser_only" || snap.mode === "conflict" || snap.mode === "error";
    if (!showLegacy && !showMode) {
      container.replaceChildren();
      container.setAttribute("hidden", "");
      return;
    }
    container.removeAttribute("hidden");
    container.replaceChildren();
    container.className = "companion-order-banner" + (showLegacy ? " is-legacy" : " is-" + snap.mode);
    container.setAttribute("data-order-banner-mode", showLegacy ? "legacy_import" : snap.mode);
    const msg = document.createElement("span");
    msg.className = "companion-order-banner-text";
    if (showLegacy) {
      msg.textContent = t("companionOrder.legacyPrompt", "이 브라우저에 저장된 과거 컴패니언 순서({count}개)를 계정 설정으로 가져올까요?", {count: snap.legacy_ids.length});
      const actions = document.createElement("div");
      actions.className = "companion-order-banner-actions";
      const importBtn = document.createElement("md-filled-tonal-button");
      importBtn.type = "button";
      importBtn.className = "companion-order-import-btn";
      importBtn.textContent = t("companionOrder.legacyImportBtn", "순서 가져오기");
      importBtn.onclick = async () => {
        importBtn.disabled = true;
        await CompanionOrderStore.importLegacy(z, ws, knownSeatIds);
        if (typeof onMutated === "function") onMutated();
      };
      const dismissBtn = document.createElement("md-text-button");
      dismissBtn.type = "button";
      dismissBtn.className = "companion-order-dismiss-btn";
      dismissBtn.textContent = t("companionOrder.legacyDismissBtn", "무시");
      dismissBtn.onclick = () => {
        CompanionOrderStore.dismissLegacy(z, ws);
        if (typeof onMutated === "function") onMutated();
      };
      actions.append(importBtn, dismissBtn);
      container.append(msg, actions);
    } else if (snap.mode === "browser_only") {
      msg.textContent = t("companionOrder.browserOnly", "공유 인증 환경입니다. 컴패니언 순서는 이 브라우저에만 저장됩니다.");
      container.append(msg);
    } else if (snap.mode === "conflict") {
      msg.textContent = t("companionOrder.conflict", "다른 세션에서 순서가 변경되어 최신 순서를 다시 불러왔습니다. 확인 후 다시 조정하세요.");
      container.append(msg);
    } else {
      msg.textContent = t("companionOrder.saveError", "컴패니언 순서 저장에 실패했습니다: {err}", {err: snap.error || ""});
      container.append(msg);
    }
  }

  function dashWorkloadScopeParts() {
    return {
      zone: String(zone || "").trim() || "secure",
      workspaceId: String(workspaceID || "").trim(),
    };
  }

  function moveDashCompanionOrderTo(seatId, targetSeatId) {
    const ids = dashWorkloadState.lastSeatIds;
    if (!seatId || !targetSeatId || seatId === targetSeatId || ids.length < 2) return;
    const allKnown = dashWorkloadState.lastWorkloads.map(w => String(w?.seat_id || "")).filter(Boolean);
    const {zone: z, workspaceId: ws} = dashWorkloadScopeParts();
    const updated = typeof CompanionOrderStore !== "undefined"
      ? CompanionOrderStore.reorderIds(z, ws, allKnown, ids, seatId, targetSeatId)
      : (() => {
        const fromIdx = ids.indexOf(seatId), toIdx = ids.indexOf(targetSeatId);
        if (fromIdx < 0 || toIdx < 0 || fromIdx === toIdx) return ids.slice();
        const copy = [...ids];
        const [m] = copy.splice(fromIdx, 1);
        copy.splice(toIdx, 0, m);
        return copy;
      })();
    dashWorkloadState.customOrder = updated;
    if (typeof CompanionOrderStore !== "undefined") {
      CompanionOrderStore.save(z, ws, updated, allKnown).then(() => {
        if (dashWorkloadState.panelEl && dashWorkloadState.panelEl.isConnected) {
          reconcileDashWorkloadMatrix(dashWorkloadState.panelEl, dashWorkloadState.lastWorkloads, dashWorkloadState.scopeKey, dashWorkloadState.lastSeatFilter);
        }
      });
    } else {
      saveDashCompanionOrder(dashWorkloadState.scopeKey, updated);
    }
    if (dashWorkloadState.panelEl && dashWorkloadState.panelEl.isConnected) {
      reconcileDashWorkloadMatrix(dashWorkloadState.panelEl, dashWorkloadState.lastWorkloads, dashWorkloadState.scopeKey, dashWorkloadState.lastSeatFilter);
    }
  }

  function moveDashCompanionOrder(seatId, delta) {
    const ids = dashWorkloadState.lastSeatIds;
    if (!seatId || ids.length < 2) return;
    const allKnown = dashWorkloadState.lastWorkloads.map(w => String(w?.seat_id || "")).filter(Boolean);
    const {zone: z, workspaceId: ws} = dashWorkloadScopeParts();
    const updated = typeof CompanionOrderStore !== "undefined"
      ? CompanionOrderStore.reorderIds(z, ws, allKnown, ids, seatId, delta)
      : (() => {
        const idx = ids.indexOf(seatId), target = idx + delta;
        if (idx < 0 || target < 0 || target >= ids.length) return ids.slice();
        const copy = [...ids];
        const [m] = copy.splice(idx, 1);
        copy.splice(target, 0, m);
        return copy;
      })();
    dashWorkloadState.customOrder = updated;
    const actionName = delta < 0 ? "up" : "down";
    const restoreFocus = () => {
      const esc = dashCssEscapeAttr(seatId);
      const btn = dashWorkloadState.panelEl?.querySelector(`tr[data-seat-workload="${esc}"] .workload-order-btn[data-order-action="${actionName}"]`);
      if (btn && !btn.hasAttribute("disabled")) { btn.focus(); return; }
      const altAction = actionName === "up" ? "down" : "up";
      const alt = dashWorkloadState.panelEl?.querySelector(`tr[data-seat-workload="${esc}"] .workload-order-btn[data-order-action="${altAction}"]`);
      if (alt) alt.focus();
    };
    if (typeof CompanionOrderStore !== "undefined") {
      CompanionOrderStore.save(z, ws, updated, allKnown).then(() => {
        if (dashWorkloadState.panelEl && dashWorkloadState.panelEl.isConnected) {
          reconcileDashWorkloadMatrix(dashWorkloadState.panelEl, dashWorkloadState.lastWorkloads, dashWorkloadState.scopeKey, dashWorkloadState.lastSeatFilter);
          restoreFocus();
        }
      });
    } else {
      saveDashCompanionOrder(dashWorkloadState.scopeKey, updated);
    }
    if (dashWorkloadState.panelEl && dashWorkloadState.panelEl.isConnected) {
      reconcileDashWorkloadMatrix(dashWorkloadState.panelEl, dashWorkloadState.lastWorkloads, dashWorkloadState.scopeKey, dashWorkloadState.lastSeatFilter);
      restoreFocus();
      requestAnimationFrame(restoreFocus);
    }
  }

  function buildDashWorkloadDescription(wl) {
    const resp = String(wl?.responsibility || wl?.description || "").trim();
    if (resp) return resp;
    const current = Array.isArray(wl?.current_work) ? wl.current_work : [];
    const currentTitle = String(current[0]?.title || "").trim();
    if (currentTitle) {
      return t("agents.workloadContextRunning", "수행 중: {0}", {0: currentTitle});
    }
    const activeRoutines = Number(wl?.active_routines_count) || 0;
    if (activeRoutines > 0) {
      return t("agents.workloadContextRoutines", "활성 루틴 {0}건 담당", {0: activeRoutines});
    }
    const upcomingCount = Number(wl?.upcoming_total) || (Array.isArray(wl?.upcoming_work) ? wl.upcoming_work.length : 0);
    if (upcomingCount > 0) {
      return t("agents.workloadContextScheduled", "예정된 작업 {0}건 대기 중", {0: upcomingCount});
    }
    const archetype = String(wl?.archetype_id || "").trim();
    if (archetype) {
      return t("agents.workloadContextRole", "담당 역할: {0}", {0: archetype});
    }
    return t("agents.workloadContextIdle", "대기 중인 작업 없음");
  }

  function updateDashWorkloadRowHead(tr, seatId, wl, is24h, rankIndex, canMoveUp, canMoveDown, force = false) {
    const delegateName = String(wl?.delegate || "");
    const modelName = String(wl?.model || "");
    const status = String(wl?.status || "");
    const casesCount = Number(wl?.[is24h ? "cases_count_24h" : "cases_count_7d"]) || 0;
    const routinesCount = Number(wl?.[is24h ? "routines_count_24h" : "routines_count_7d"]) || 0;
    const activeMinutes = Number(wl?.[is24h ? "active_minutes_24h" : "active_minutes_7d"]) || 0;
    const displayName = String(wl?.display_name || "").trim() || seatId;
    const roleDesc = buildDashWorkloadDescription(wl);
    const headSig = [displayName, status, delegateName, modelName, roleDesc, casesCount, routinesCount, activeMinutes, rankIndex, dashWorkloadState.orderEditMode, canMoveUp, canMoveDown, lang].join("|");
    if (!force && dashWorkloadState.rowHeadSigs.get(seatId) === headSig) return;
    dashWorkloadState.rowHeadSigs.set(seatId, headSig);

    dashSetTextIfChanged(tr.querySelector(".workload-seat-name"), displayName);
    if (dashWorkloadState.orderEditMode) tr.setAttribute("draggable", "true");
    else tr.removeAttribute("draggable");
    const dragHandle = tr.querySelector(".workload-drag-handle");
    if (dragHandle) dragHandle.setAttribute("title", t("agents.workloadOrderDragHint", "드래그하거나 화살표로 순서 변경"));
    dashSetTextIfChanged(tr.querySelector(".workload-rank-badge"), "#" + rankIndex);
    tr.setAttribute("data-workload-status", status);
    const statusTone = status === "running" ? "active" : (status === "scheduled" ? "done" : "neutral");
    const statusText = status === "running"
      ? t("agents.workloadStatusRunning", "실행 중")
      : (status === "scheduled" ? t("agents.workloadStatusScheduled", "예약 있음") : t("agents.workloadStatusIdle", "유휴"));
    const statusIcon = status === "running" ? "bolt" : (status === "scheduled" ? "clock" : "moon");
    const stBadge = tr.querySelector(".workload-status-badge");
    if (stBadge) {
      stBadge.classList.add("has-fa-icon");
      stBadge.setAttribute("data-tone", statusTone);
      const ic = typeof nervIcon === "function" ? nervIcon(statusIcon, { size: "xs" }) : null;
      const curSpan = stBadge.querySelector(".workload-status-text");
      if (curSpan && stBadge.getAttribute("data-status-icon") === statusIcon) {
        dashSetTextIfChanged(curSpan, statusText);
      } else {
        stBadge.replaceChildren();
        stBadge.setAttribute("data-status-icon", statusIcon);
        if (ic) stBadge.append(ic);
        const sp = document.createElement("span");
        sp.className = "workload-status-text";
        sp.textContent = statusText;
        stBadge.append(sp);
      }
    }
    const upBtn = tr.querySelector('.workload-order-btn[data-order-action="up"]');
    if (upBtn) {
      const upLbl = t("agents.workloadOrderMoveUp", "{0} 위로 이동", {0: displayName});
      upBtn.setAttribute("aria-label", upLbl);
      upBtn.setAttribute("title", upLbl);
      upBtn.disabled = !canMoveUp;
      if (canMoveUp) upBtn.removeAttribute("disabled");
      else upBtn.setAttribute("disabled", "");
    }
    const downBtn = tr.querySelector('.workload-order-btn[data-order-action="down"]');
    if (downBtn) {
      const downLbl = t("agents.workloadOrderMoveDown", "{0} 아래로 이동", {0: displayName});
      downBtn.setAttribute("aria-label", downLbl);
      downBtn.setAttribute("title", downLbl);
      downBtn.disabled = !canMoveDown;
      if (canMoveDown) downBtn.removeAttribute("disabled");
      else downBtn.setAttribute("disabled", "");
    }
    const metaText = delegateName + (modelName ? (" · " + modelName) : "");
    const metaEl = tr.querySelector(".workload-card-meta");
    if (metaEl) {
      dashSetTextIfChanged(metaEl, metaText);
      if (!metaText) metaEl.setAttribute("hidden", "");
      else metaEl.removeAttribute("hidden");
    }
    const descEl = tr.querySelector(".workload-role-desc");
    if (descEl) {
      dashSetTextIfChanged(descEl, roleDesc);
      descEl.setAttribute("title", roleDesc);
      if (!roleDesc) descEl.setAttribute("hidden", "");
      else descEl.removeAttribute("hidden");
    }
    const totalCount = casesCount + routinesCount;
    const casePct = totalCount > 0 ? Math.round((casesCount * 100) / totalCount) : 0;
    const routinePct = totalCount > 0 ? (100 - casePct) : 0;
    const ratioState = totalCount === 0
      ? "empty"
      : (routinesCount === 0 ? "cases-only" : (casesCount === 0 ? "routines-only" : "mixed"));

    const ratioBlock = tr.querySelector(".workload-ratio-block");
    if (ratioBlock) ratioBlock.setAttribute("data-ratio-state", ratioState);
    dashSetTextIfChanged(tr.querySelector(".workload-ratio-title"), t("agents.workloadRatioLabel", "케이스 · 루틴 비율"));
    const minutesEl = tr.querySelector(".workload-ratio-minutes");
    if (minutesEl) {
      if (activeMinutes > 0) {
        dashSetTextIfChanged(minutesEl, t("agents.workloadMinutes", "누적 {0}분", {0: activeMinutes}));
        minutesEl.removeAttribute("hidden");
      } else {
        dashSetTextIfChanged(minutesEl, "");
        minutesEl.setAttribute("hidden", "");
      }
    }
    const barEl = tr.querySelector(".workload-bar");
    if (barEl) {
      barEl.setAttribute("data-ratio-state", ratioState);
      barEl.setAttribute(
        "aria-label",
        totalCount > 0
          ? t("agents.workloadRatioAria", "케이스 {0}건({1}%), 루틴 {2}건({3}%)", {0: casesCount, 1: casePct, 2: routinesCount, 3: routinePct})
          : t("agents.workloadRatioEmpty", "선택 기간 내 활동 없음")
      );
    }
    const segC = tr.querySelector(".workload-bar-cases");
    if (segC) segC.style.width = casePct + "%";
    const segR = tr.querySelector(".workload-bar-routines");
    if (segR) segR.style.width = routinePct + "%";

    const legendEl = tr.querySelector(".workload-ratio-legend");
    const emptyEl = tr.querySelector(".workload-ratio-empty");
    if (totalCount > 0) {
      if (legendEl) legendEl.removeAttribute("hidden");
      if (emptyEl) emptyEl.setAttribute("hidden", "");
      dashSetTextIfChanged(
        tr.querySelector('.workload-ratio-item[data-kind="case"] .workload-ratio-text'),
        t("agents.workloadRatioCaseItem", "케이스 {0}건 ({1}%)", {0: casesCount, 1: casePct})
      );
      dashSetTextIfChanged(
        tr.querySelector('.workload-ratio-item[data-kind="routine"] .workload-ratio-text'),
        t("agents.workloadRatioRoutineItem", "루틴 {0}건 ({1}%)", {0: routinesCount, 1: routinePct})
      );
    } else {
      if (legendEl) legendEl.setAttribute("hidden", "");
      if (emptyEl) {
        dashSetTextIfChanged(emptyEl, t("agents.workloadRatioEmpty", "선택 기간 내 활동 없음"));
        emptyEl.removeAttribute("hidden");
      }
    }
  }

  function updateDashWorkloadCellInPlace(tr, seatId, colKey, cellItems, totalCount) {
    const td = tr.querySelector(`:scope > td.workload-cell[data-workload-col="${colKey}"]`);
    if (!td) return;
    const colLbl = dashWorkloadColLabel(colKey);
    if (td.getAttribute("data-workload-col-label") !== colLbl) td.setAttribute("data-workload-col-label", colLbl);
    const deckKey = seatId + ":" + colKey;
    const displayTotal = Math.max(cellItems.length, totalCount);
    const renderSig = dashWorkloadCellSig(cellItems) + "|tot=" + displayTotal + "|exp=" + (dashWorkloadState.expandedDecks.has(deckKey) ? "1" : "0") + "|lang=" + lang;
    const outSig = dashWorkloadOutputSig(colKey, cellItems);
    if (dashWorkloadState.cellSigs.get(deckKey) === renderSig) {
      if (dashWorkloadState.cellOutputSigs.get(deckKey) !== outSig) {
        dashWorkloadState.cellOutputSigs.set(deckKey, outSig);
        patchDashWorkloadCellOutputsInPlace(td, colKey, cellItems);
      }
      return;
    }
    const hadPriorSig = dashWorkloadState.cellSigs.has(deckKey);
    const prevDeck = hadPriorSig ? td.querySelector(".workload-deck") : null;
    const prevDeckH = prevDeck && typeof prevDeck.getBoundingClientRect === "function" ? prevDeck.getBoundingClientRect().height : 0;
    dashWorkloadState.cellSigs.set(deckKey, renderSig);
    dashWorkloadState.cellOutputSigs.set(deckKey, outSig);
    populateDashWorkloadCell(td, seatId, colKey, cellItems, totalCount);
    if (hadPriorSig && prevDeckH > 0 && typeof NervSectionMotion !== "undefined") {
      const nextDeck = td.querySelector(".workload-deck");
      const nextDeckH = nextDeck && typeof nextDeck.getBoundingClientRect === "function" ? nextDeck.getBoundingClientRect().height : 0;
      if (nextDeck && nextDeckH > 0) NervSectionMotion.animateHeight(nextDeck, prevDeckH, nextDeckH, { durationMs: 220 });
    }
  }

  function createDashWorkloadRow(seatId, wl, buckets, is24h, rankIndex, canMoveUp, canMoveDown) {
    const tr = document.createElement("tr");
    tr.className = "workload-matrix-row";
    tr.setAttribute("data-seat-workload", seatId);
    tr.addEventListener("dragstart", evt => {
      if (!dashWorkloadState.orderEditMode) { evt.preventDefault(); return; }
      dashWorkloadState.draggingSeatId = seatId;
      tr.classList.add("is-dragging");
    });
    tr.addEventListener("dragover", evt => {
      if (!dashWorkloadState.orderEditMode || !dashWorkloadState.draggingSeatId || dashWorkloadState.draggingSeatId === seatId) return;
      evt.preventDefault();
      tr.classList.add("is-drag-over");
    });
    tr.addEventListener("dragleave", () => tr.classList.remove("is-drag-over"));
    tr.addEventListener("drop", evt => {
      tr.classList.remove("is-drag-over");
      if (!dashWorkloadState.orderEditMode || !dashWorkloadState.draggingSeatId || dashWorkloadState.draggingSeatId === seatId) return;
      evt.preventDefault();
      const dragged = dashWorkloadState.draggingSeatId;
      dashWorkloadState.draggingSeatId = null;
      moveDashCompanionOrderTo(dragged, seatId);
    });
    tr.addEventListener("dragend", () => {
      dashWorkloadState.draggingSeatId = null;
      tr.classList.remove("is-dragging");
      for (const el of document.querySelectorAll(".workload-matrix-row.is-drag-over")) el.classList.remove("is-drag-over");
    });

    const rowHead = document.createElement("th");
    rowHead.className = "squad-row-head workload-row-head";
    rowHead.setAttribute("scope", "row");
    tr.append(rowHead);

    const top = document.createElement("div");
    top.className = "workload-row-top";
    rowHead.append(top);

    const seatBtn = document.createElement("button");
    seatBtn.type = "button";
    seatBtn.className = "workload-row-name is-link has-fa-icon";
    seatBtn.setAttribute("data-seat-link", seatId);
    seatBtn.setAttribute("title", t("agents.openCompanionDetail", "컴패니언 설정 및 기억 보기"));
    const seatIc = typeof nervIcon === "function" ? nervIcon("users", { size: "sm" }) : null;
    if (seatIc) seatBtn.append(seatIc);
    const nameSpan = document.createElement("span");
    nameSpan.className = "workload-seat-name";
    seatBtn.append(nameSpan);
    seatBtn.addEventListener("click", evt => {
      evt.stopPropagation();
      go("/companions/" + encodeURIComponent(seatId) + "?tab=activity");
    });
    top.append(seatBtn);

    const rowControls = document.createElement("div");
    rowControls.className = "workload-row-controls";
    const stBadge = document.createElement("small");
    stBadge.className = "workload-status-badge";
    rowControls.append(stBadge);
    top.append(rowControls);

    const orderBar = document.createElement("div");
    orderBar.className = "workload-order-bar";
    const orderMeta = document.createElement("span");
    orderMeta.className = "workload-order-meta";
    const dragHandle = document.createElement("span");
    dragHandle.className = "workload-drag-handle";
    dragHandle.setAttribute("aria-hidden", "true");
    dragHandle.textContent = "⋮⋮";
    const rankBadge = document.createElement("span");
    rankBadge.className = "workload-rank-badge";
    rankBadge.textContent = "#" + rankIndex;
    orderMeta.append(dragHandle, rankBadge);

    const orderBtns = document.createElement("span");
    orderBtns.className = "workload-order-controls";
    const upBtn = document.createElement("md-icon-button");
    upBtn.className = "workload-order-btn";
    upBtn.setAttribute("data-order-action", "up");
    upBtn.setAttribute("data-seat-id", seatId);
    upBtn.textContent = "↑";
    upBtn.addEventListener("click", evt => {
      evt.stopPropagation();
      moveDashCompanionOrder(seatId, -1);
    });
    const downBtn = document.createElement("md-icon-button");
    downBtn.className = "workload-order-btn";
    downBtn.setAttribute("data-order-action", "down");
    downBtn.setAttribute("data-seat-id", seatId);
    downBtn.textContent = "↓";
    downBtn.addEventListener("click", evt => {
      evt.stopPropagation();
      moveDashCompanionOrder(seatId, 1);
    });
    orderBtns.append(upBtn, downBtn);
    orderBar.append(orderMeta, orderBtns);

    const metaEl = document.createElement("div");
    metaEl.className = "workload-card-meta";
    const descEl = document.createElement("p");
    descEl.className = "workload-role-desc";

    const ratioBlock = document.createElement("div");
    ratioBlock.className = "workload-ratio-block";

    const ratioHead = document.createElement("div");
    ratioHead.className = "workload-ratio-head";
    const ratioTitle = document.createElement("span");
    ratioTitle.className = "workload-ratio-title";
    const ratioMinutes = document.createElement("span");
    ratioMinutes.className = "workload-ratio-minutes";
    ratioHead.append(ratioTitle, ratioMinutes);

    const bar = document.createElement("div");
    bar.className = "workload-bar";
    bar.setAttribute("role", "img");
    const segC = document.createElement("span");
    segC.className = "workload-bar-cases";
    const segR = document.createElement("span");
    segR.className = "workload-bar-routines";
    bar.append(segC, segR);

    const ratioLegend = document.createElement("div");
    ratioLegend.className = "workload-ratio-legend";
    const caseItem = document.createElement("span");
    caseItem.className = "workload-ratio-item";
    caseItem.setAttribute("data-kind", "case");
    const caseDot = document.createElement("span");
    caseDot.className = "workload-ratio-dot is-case";
    caseDot.setAttribute("aria-hidden", "true");
    const caseText = document.createElement("span");
    caseText.className = "workload-ratio-text";
    caseItem.append(caseDot, caseText);

    const routineItem = document.createElement("span");
    routineItem.className = "workload-ratio-item";
    routineItem.setAttribute("data-kind", "routine");
    const routineDot = document.createElement("span");
    routineDot.className = "workload-ratio-dot is-routine";
    routineDot.setAttribute("aria-hidden", "true");
    const routineText = document.createElement("span");
    routineText.className = "workload-ratio-text";
    routineItem.append(routineDot, routineText);
    ratioLegend.append(caseItem, routineItem);

    const ratioEmpty = document.createElement("div");
    ratioEmpty.className = "workload-ratio-empty";
    ratioEmpty.setAttribute("hidden", "");

    ratioBlock.append(ratioHead, bar, ratioLegend, ratioEmpty);
    rowHead.append(orderBar, metaEl, descEl, ratioBlock);

    updateDashWorkloadRowHead(tr, seatId, wl, is24h, rankIndex, canMoveUp, canMoveDown, true);

    for (const [colKey, items, total] of [
      ["queued", buckets.upcomingItems, buckets.upcomingTotal],
      ["running", buckets.currentItems, buckets.currentItems.length],
      ["done", buckets.recentItems, buckets.recentTotal]
    ]) {
      const td = document.createElement("td");
      td.className = "workload-cell is-col-" + colKey;
      td.setAttribute("data-workload-col", colKey);
      td.setAttribute("data-workload-col-label", dashWorkloadColLabel(colKey));
      tr.append(td);
      updateDashWorkloadCellInPlace(tr, seatId, colKey, items, total);
    }
    return tr;
  }

  function reconcileDashWorkloadMatrix(sec, rawWorkloads, scopeKey, seatFilter) {
    if (!sec) return;
    dashWorkloadState.panelEl = sec;
    dashWorkloadState.lastWorkloads = Array.isArray(rawWorkloads) ? rawWorkloads : [];
    dashWorkloadState.lastSeatFilter = String(seatFilter || "");

    if (scopeKey !== dashWorkloadState.scopeKey) {
      dashWorkloadState.scopeKey = scopeKey;
      dashWorkloadState.rowHeadSigs.clear();
      dashWorkloadState.cellSigs.clear();
    }
    const {zone: ordZone, workspaceId: ordWs} = dashWorkloadScopeParts();
    const allKnownIds = dashWorkloadState.lastWorkloads.map(w => String(w?.seat_id || "")).filter(Boolean);
    if (typeof CompanionOrderStore !== "undefined") {
      CompanionOrderStore.load(ordZone, ordWs).catch(() => {});
      dashWorkloadState.customOrder = CompanionOrderStore.snapshot(ordZone, ordWs, allKnownIds).seat_ids;
    } else {
      dashWorkloadState.customOrder = loadDashCompanionOrder(scopeKey);
    }
    let orderBanner = sec.querySelector(".companion-order-banner");
    if (!orderBanner) {
      orderBanner = document.createElement("div");
      orderBanner.className = "companion-order-banner";
      orderBanner.setAttribute("hidden", "");
      const headEl = sec.querySelector(".workload-panel-head");
      if (headEl && headEl.nextSibling) sec.insertBefore(orderBanner, headEl.nextSibling);
      else sec.append(orderBanner);
    }
    renderCompanionOrderBanner(orderBanner, ordZone, ordWs, allKnownIds, () => {
      if (dashWorkloadState.panelEl && dashWorkloadState.panelEl.isConnected) {
        reconcileDashWorkloadMatrix(dashWorkloadState.panelEl, dashWorkloadState.lastWorkloads, dashWorkloadState.scopeKey, dashWorkloadState.lastSeatFilter);
      }
    });

    const filtered = dashWorkloadState.lastSeatFilter
      ? dashWorkloadState.lastWorkloads.filter(wl => String(wl?.seat_id || "") === dashWorkloadState.lastSeatFilter)
      : dashWorkloadState.lastWorkloads;

    const bucketsBySeat = new Map();
    let totalQueued = 0, totalRunning = 0, totalDone = 0;
    for (const wl of filtered) {
      const sid = String(wl?.seat_id || "");
      const buckets = deduplicateDashWorkloadBuckets(wl);
      bucketsBySeat.set(sid, buckets);
      totalQueued += buckets.upcomingTotal;
      totalRunning += buckets.currentItems.length;
      totalDone += buckets.recentTotal;
    }

    const sorted = sortDashWorkloads(filtered, dashWorkloadState.customOrder);
    sec.setAttribute("data-mobile-status", dashWorkloadState.mobileStatus);
    sec.setAttribute("data-order-edit", dashWorkloadState.orderEditMode ? "true" : "false");
    dashSetTextIfChanged(sec.querySelector("[data-workload-title]"), t("agents.workloadTitle", "컴패니언 업무 현황"));
    dashSetTextIfChanged(sec.querySelector("[data-workload-subtitle]"), t("agents.workloadSubtitle", "각 컴패니언의 최근 활동량, 수행 중·완료 작업 및 예정된 케이스·루틴을 한눈에 확인합니다."));
    dashSetTextIfChanged(sec.querySelector("[data-workload-corner]"), t("agents.workloadMatrixCorner", "컴패니언 ╲ 상태"));

    const editBtn = sec.querySelector("#workload-order-edit-btn");
    if (editBtn) {
      dashSetTextIfChanged(editBtn, dashWorkloadState.orderEditMode
        ? t("agents.workloadOrderDone", "편집 완료")
        : t("agents.workloadOrderEdit", "순서 편집"));
      editBtn.setAttribute("aria-pressed", dashWorkloadState.orderEditMode ? "true" : "false");
      editBtn.classList.toggle("is-active", dashWorkloadState.orderEditMode);
      if (sorted.length < 2 || dashWorkloadState.lastSeatFilter) editBtn.setAttribute("hidden", "");
      else editBtn.removeAttribute("hidden");
    }

    const resetBtn = sec.querySelector("#workload-order-reset-btn");
    if (resetBtn) {
      dashSetTextIfChanged(resetBtn, t("agents.workloadOrderReset", "기본 순서"));
      if (!dashWorkloadState.customOrder.length) resetBtn.setAttribute("hidden", "");
      else resetBtn.removeAttribute("hidden");
    }

    syncDashWorkloadRangeChips(sec);
    syncDashWorkloadMobileChips(sec, totalRunning, totalQueued, totalDone);
    for (const [colKey, lbl, cnt] of [
      ["queued", t("agents.workloadColQueued", "대기"), totalQueued],
      ["running", t("agents.workloadColRunning", "진행 중"), totalRunning],
      ["done", t("agents.workloadColDone", "완료"), totalDone]
    ]) {
      const th = sec.querySelector(`th.workload-col-head[data-workload-col="${colKey}"]`);
      if (th) {
        dashSetTextIfChanged(th.querySelector(".workload-col-title"), lbl);
        dashSetTextIfChanged(th.querySelector(".workload-col-count"), String(cnt));
      }
    }

    const tbody = sec.querySelector("table.workload-matrix-table > tbody");
    if (!tbody) return;
    const existingRows = new Map();
    for (const tr of tbody.querySelectorAll(":scope > tr[data-seat-workload]")) {
      const sid = tr.getAttribute("data-seat-workload");
      if (sid) existingRows.set(sid, tr);
    }

    const activeSeatIds = new Set();
    const nextSeatOrder = [];
    for (const wl of sorted) {
      const sid = String(wl?.seat_id || "");
      activeSeatIds.add(sid);
      nextSeatOrder.push(sid);
    }
    dashWorkloadState.lastSeatIds = nextSeatOrder;

    for (const [sid, tr] of existingRows) {
      if (!activeSeatIds.has(sid)) {
        tr.remove();
        dashWorkloadState.rowHeadSigs.delete(sid);
        for (const col of ["queued", "running", "done"]) dashWorkloadState.cellSigs.delete(sid + ":" + col);
      }
    }

    const is24h = dashWorkloadState.range === "24h";
    const seatFiltered = Boolean(dashWorkloadState.lastSeatFilter);
    const totalRows = sorted.length;
    for (let i = 0; i < totalRows; i++) {
      const wl = sorted[i];
      const seatId = String(wl?.seat_id || "");
      const buckets = bucketsBySeat.get(seatId);
      const canMoveUp = !seatFiltered && i > 0;
      const canMoveDown = !seatFiltered && i < totalRows - 1;
      const rankIndex = i + 1;
      let tr = existingRows.get(seatId);
      if (!tr) {
        tr = createDashWorkloadRow(seatId, wl, buckets, is24h, rankIndex, canMoveUp, canMoveDown);
        const ref = tbody.childNodes[i] || null;
        if (ref) tbody.insertBefore(tr, ref);
        else tbody.append(tr);
      } else {
        const curAtIdx = tbody.childNodes[i] || null;
        if (curAtIdx !== tr) tbody.insertBefore(tr, curAtIdx);
        updateDashWorkloadRowHead(tr, seatId, wl, is24h, rankIndex, canMoveUp, canMoveDown, false);
        updateDashWorkloadCellInPlace(tr, seatId, "queued", buckets.upcomingItems, buckets.upcomingTotal);
        updateDashWorkloadCellInPlace(tr, seatId, "running", buckets.currentItems, buckets.currentItems.length);
        updateDashWorkloadCellInPlace(tr, seatId, "done", buckets.recentItems, buckets.recentTotal);
      }
    }
  }

  function dashFlowKpiTone(status, count) {
    return NervDashboardModel.flowKpiTone(status, count);
  }

  function dashReleaseStateTone(r) {
    return NervDashboardModel.releaseStateTone(r);
  }

  function prioritizeDashReleases(pipeline) {
    return NervDashboardModel.prioritizeReleases(pipeline);
  }

  function buildDashboardSectionSignatures(params) {
    return NervDashboardModel.buildSectionSignatures({
      ...params,
      dashStamp,
      formatMeta: formatDashActionMeta
    });
  }

  register("dashboard", source => {
    const data = JSON.parse(source);
    const query = new URLSearchParams(location.search);
    const list = appPath() === "/work/runs";
    const filters = {type:query.get("type"), seat_id:query.get("seat_id"), status:query.get("status")};
    if (!dashKinds.includes(filters.status)) filters.status = "";
    if (!["case","routine"].includes(filters.type)) filters.type = "";
    const model = dashboardModel(data, zone, workspaceID, filters);
    const label = dashText;
    const names = new Map();
    const rawWorkloads = Array.isArray(data.companion_workloads) ? data.companion_workloads : [];
    for (const seat of [...rawWorkloads, ...Object.values(data.caseSeats || {}), ...Object.values(data.seats || {})]) {
      if (seat?.display_name?.trim()) names.set(seat.seat_id, seat.display_name.trim());
    }
    const seatName = id => names.get(id) || id;
    const route = (changes, showList = list) => {
      const p = new URLSearchParams();
      if (showList) p.set("flow","1");
      for (const [key,value] of Object.entries({...filters,...changes})) if (value) p.set(key,value);
      return (showList ? "/work/runs" : "/dashboard") + (p.size ? "?" + p : "");
    };
    function add(parent, tag, cls, text) {
      const el = document.createElement(tag);
      if (cls) el.className = cls;
      if (text != null) el.textContent = text;
      parent.append(el);
      return el;
    }
    function link(parent, text, path, cls = "") {
      const a = add(parent, "a", cls, text);
      a.href = buildAppURL(path);
      a.onclick = e => {
        if (e.button || e.ctrlKey || e.metaKey || e.shiftKey || e.altKey) return;
        e.preventDefault();
        go(path);
      };
      return a;
    }
    const incomplete = data.errors.some(k => (k === "cases" && filters.type !== "routine") || (k === "routines" && filters.type !== "case"));
    // Keep IDs for ordering, links and filters. Include labels in the cell signature on rename.
    const workloads = rawWorkloads.map(wl => ({
      ...wl,
      display_name: seatName(wl.seat_id),
      upcoming_work: (wl.upcoming_work || []).map(item => item.progress?.owner
        ? {...item, progress: {...item.progress, ownerLabel: seatName(item.progress.owner)}}
        : item)
    }));
    const hasWorkloads = !list && workloads.length > 0;
    const hasWorkMenu = menus.some(m => m.path === "/work" || m.id === "cases");
    const hasInboxMenu = menus.some(m => m.id === "inbox" || m.path === "/inbox");
    const hasReleasesMenu = menus.some(m => m.id === "releases" || m.path === "/releases");
    const allWorkPath = menus.some(m => m.path === "/work") ? "/work" : "/cases";
    const {
      signalsSig,
      signalItems,
      signalsLoading,
      flowSig,
      actionsSig,
      releasesSig,
      detailsSig,
      sortedLive,
      orderedPipeline,
      activeWorkRows,
      workloadsLoading,
      flowLoading,
      actionsLoading,
      releasesLoading
    } = buildDashboardSectionSignatures({
      model, data, list, filters, incomplete, hasWorkloads, seatName, hasWorkMenu, hasInboxMenu, hasReleasesMenu, label, lang
    });
    const pendingList = Array.isArray(data.pending) ? data.pending : [];
    const totalReads = Number(data.totalReads) || 0;
    const renderSectionSkeleton = (parent, count = 3) => {
      const sk = add(parent, "div", "dash-section-skeleton");
      sk.setAttribute("aria-busy", "true");
      sk.setAttribute("role", "status");
      sk.dataset.dashSkeleton = "true";
      for (let i = 0; i < count; i++) add(sk, "div", "dash-skeleton-row");
      return sk;
    };

    const prevWinX = typeof window !== "undefined" ? (window.scrollX || 0) : 0;
    const prevWinY = typeof window !== "undefined" ? (window.scrollY || 0) : 0;
    const deskEl = document.querySelector?.(".desk") || null;
    const prevDeskTop = deskEl ? (deskEl.scrollTop || 0) : 0;

    renderPanel($("nerv-view"), "dashboard-shell", "v1", root => {
      const shell = add(root, "div", "dash");
      add(shell, "div", "dash-slot").dataset.dashSlot = "topbar";
      add(shell, "div", "dash-slot").dataset.dashSlot = "workloads";
      add(shell, "div", "dash-slot").dataset.dashSlot = "signals";
      add(shell, "div", "dash-slot").dataset.dashSlot = "overview";
      add(shell, "div", "dash-slot").dataset.dashSlot = "details";
      add(shell, "div", "dash-slot").dataset.dashSlot = "extensions";
    });
    const dashShell = $("nerv-view")?.querySelector(":scope > .dash");
    const topbarSlot = dashShell?.querySelector('[data-dash-slot="topbar"]') || $("nerv-view");
    const workloadsSlot = dashShell?.querySelector('[data-dash-slot="workloads"]') || $("nerv-view");
    const signalsSlot = dashShell?.querySelector('[data-dash-slot="signals"]') || null;
    const overviewSlot = dashShell?.querySelector('[data-dash-slot="overview"]') || $("nerv-view");
    const detailsSlot = dashShell?.querySelector('[data-dash-slot="details"]') || $("nerv-view");
    const extensionsSlot = dashShell?.querySelector('[data-dash-slot="extensions"]') || null;

    // Mount topbar shell once and patch volatile sync timestamp / alerts in-place
    renderPanel(topbarSlot, "dashboard-topbar", "v1", root => {
      const top = add(root, "div", "dash-top");
      const sync = add(top, "span", "", "");
      sync.id = "dash-sync";
      sync.setAttribute("role", "status");
      const allWorkLink = link(top, "", allWorkPath, "dash-section-more");
      allWorkLink.dataset.dashTopLink = "work";
      const refreshBtn = add(top, "md-outlined-button", "dash-refresh-btn", "");
      if (typeof slotNervIcon === "function") slotNervIcon(refreshBtn, "icon", "arrows-rotate", { size: "sm" });
      const refreshLbl = add(refreshBtn, "span", "dash-refresh-label", "");
      refreshBtn.onclick = () => render({refreshing:true});
      const alertEl = add(root, "p", "dash-alert", "");
      alertEl.dataset.dashTopAlert = "1";
      alertEl.setAttribute("role", "alert");
      alertEl.hidden = true;
    });
    const syncEl = topbarSlot?.querySelector("#dash-sync");
    if (syncEl) {
      let nextSyncText;
      if (pendingList.length > 0 && totalReads > 0) {
        const doneCount = Math.max(0, totalReads - pendingList.length);
        nextSyncText = t("dashboard.loadingProgress", "Loading… ({done}/{total})", { done: doneCount, total: totalReads });
      } else {
        nextSyncText = [label(data.external_refreshing ? "loading" : data.errors.length ? "partial" : "updated"), dashStamp(data.at)].join(" · ");
      }
      if (syncEl.textContent !== nextSyncText) syncEl.textContent = nextSyncText;
    }
    const topWorkLink = topbarSlot?.querySelector('[data-dash-top-link="work"]');
    if (topWorkLink) {
      const showWorkLink = !list && hasWorkMenu;
      topWorkLink.hidden = !showWorkLink;
      if (showWorkLink) {
        const nextLinkText = label("viewAllWork") + " →";
        if (topWorkLink.textContent !== nextLinkText) topWorkLink.textContent = nextLinkText;
        const nextHref = buildAppURL(allWorkPath);
        if (topWorkLink.getAttribute("href") !== nextHref) topWorkLink.href = nextHref;
        topWorkLink.onclick = e => {
          if (e.button || e.ctrlKey || e.metaKey || e.shiftKey || e.altKey) return;
          e.preventDefault();
          go(allWorkPath);
        };
      }
    }
    const topRefreshBtn = topbarSlot?.querySelector(".dash-refresh-btn");
    if (topRefreshBtn) {
      const nextRefreshText = label("refresh");
      const lblEl = topRefreshBtn.querySelector(".dash-refresh-label");
      if (lblEl) {
        if (lblEl.textContent !== nextRefreshText) lblEl.textContent = nextRefreshText;
      } else if (topRefreshBtn.textContent !== nextRefreshText) {
        topRefreshBtn.textContent = nextRefreshText;
      }
    }
    const topAlertEl = topbarSlot?.querySelector('[data-dash-top-alert="1"]');
    if (topAlertEl) {
      const hasErr = data.errors.length > 0;
      topAlertEl.hidden = !hasErr;
      const nextErrText = hasErr ? label("unavailable") + " · " + data.errors.map(label).join(", ") : "";
      if (topAlertEl.textContent !== nextErrText) topAlertEl.textContent = nextErrText;
    }

    // CASE-NERV-1501: Remove redundant standalone signal strip; key metrics are integrated into each card header.
    if (signalsSlot) {
      signalsSlot.replaceChildren();
    }

    if (hasWorkloads) {
      const wlScopeKey = dashWorkloadScopeKey(data.agentsZone || zone, data.agentsWorkspaceId || workspaceID);
      renderPanel(workloadsSlot, "dashboard-workloads", "v1", root => {
        const panelEl = mountDashWorkloadShell(root);
        panelEl.dataset.dashPriority = "primary";
      });
      const wlPanel = workloadsSlot?.querySelector("#companion-workloads-panel") || dashWorkloadState.panelEl;
      if (wlPanel) {
        wlPanel.dataset.dashPriority = "primary";
        wlPanel.removeAttribute("aria-busy");
      }
      reconcileDashWorkloadMatrix(wlPanel, workloads, wlScopeKey, filters.seat_id);
    } else if (!list && workloadsLoading) {
      renderPanel(workloadsSlot, "dashboard-workloads-loading", "loading:" + lang, root => {
        const box = add(root, "section", "dash-box dash-workloads-placeholder");
        box.dataset.dashPriority = "primary";
        box.dataset.dashLoading = "true";
        box.setAttribute("aria-busy", "true");
        add(box, "h2", "", t("agents.workloadTitle", "Companion Workload"));
        renderSectionSkeleton(box, 3);
      });
    } else if (!list && data.errors.includes("agents")) {
      renderPanel(workloadsSlot, "dashboard-workloads-error", "err:" + lang, root => {
        const box = add(root, "section", "dash-box dash-workloads-placeholder");
        box.dataset.dashPriority = "primary";
        add(box, "h2", "", t("agents.workloadTitle", "Companion Workload"));
        const errBox = add(box, "div", "dash-error-state");
        errBox.setAttribute("role", "alert");
        add(errBox, "p", "dash-alert", label("unavailable"));
        const retryBtn = add(errBox, "md-outlined-button", "dash-inline-retry", t("dashboard.retry", "Retry"));
        retryBtn.type = "button";
        retryBtn.onclick = () => render({refreshing: true});
      });
    } else if (workloadsSlot) {
      workloadsSlot.replaceChildren();
    }

    // Mount stable .dash-grid shell once; each section renders via its own renderPanel
    renderPanel(overviewSlot, "dashboard-grid-shell", "v1", root => {
      add(root, "div", "dash-grid");
    });
    const grid = overviewSlot?.querySelector(":scope > .dash-grid") || overviewSlot;

    if (list) {
      renderPanel(grid, "dashboard-flow", flowSig, root => {
        const flow = add(root, "section", "dash-box dash-flow");
        const flowHead = add(flow, "div", "dash-flow-title-wrap");
        add(flowHead, "p", "eyebrow", "WORK FLOW");
        add(flowHead, "h2", "", label("flow"));
        flow.dataset.dashPriority = "primary";
        const bar = add(flow, "div", "dash-bar");
        function select(key, options) {
          const input = add(bar, "md-outlined-select", "dash-filter-select");
          input.setAttribute("name", key);
          input.setAttribute("label", label(key));
          input.setAttribute("aria-label", label(key));
          const curVal = filters[key] || "";
          const appendOpt = (caption, val) => {
            const opt = add(input, "md-select-option", "");
            opt.setAttribute("value", val);
            if (val === curVal) opt.setAttribute("selected", "");
            const hl = add(opt, "div", "", caption);
            hl.setAttribute("slot", "headline");
          };
          appendOpt(label(key), "");
          for (const v of options) appendOpt(key === "seat_id" ? seatName(v) : label(v), v);
          input.value = curVal;
          const onSelectChange = () => go(route({[key]: input.value}));
          if (typeof input.addEventListener === "function") input.addEventListener("change", onSelectChange);
          else input.onchange = onSelectChange;
        }
        select("type", ["case", "routine"]);
        const rawFlowOwners = [...new Set([...model.owners, filters.seat_id].filter(Boolean))];
        const orderedFlowOwners = typeof CompanionOrderStore !== "undefined"
          ? (() => {
              CompanionOrderStore.load(zone, workspaceID).catch(() => {});
              return CompanionOrderStore.sortIds(zone, workspaceID, rawFlowOwners);
            })()
          : rawFlowOwners;
        select("seat_id", orderedFlowOwners);
        select("status", dashKinds);
        if (filters.type || filters.seat_id || filters.status) {
          const resetBtn = add(bar, "md-outlined-button", "dash-filter-reset-btn", t("dashboard.resetFilters", "Reset filters"));
          resetBtn.type = "button";
          resetBtn.onclick = () => go(route({type: "", seat_id: "", status: ""}));
        }
        if (incomplete) {
          const errBox = add(flow, "div", "dash-error-state");
          errBox.setAttribute("role", "status");
          add(errBox, "p", "dash-alert", label("partial"));
          const retryBtn = add(errBox, "md-outlined-button", "dash-inline-retry", t("dashboard.retry", "Retry"));
          retryBtn.type = "button";
          retryBtn.onclick = () => render({refreshing: true});
        }
        const metrics = add(flow, "div", "dash-metrics");
        if (flowLoading) {
          flow.dataset.dashLoading = "true";
          flow.setAttribute("aria-busy", "true");
        }
        const kpiIconMap = { running: "bolt", stale: "clock", failed: "triangle-exclamation", scheduled: "arrows-rotate" };
        for (const status of dashKinds.filter(k => !list || !filters.status || filters.status === k)) {
          const rows = model.work.filter(w => w.status === status).sort((a,b) => status === "scheduled" ? a.at-b.at : b.at-a.at);
          const count = (incomplete || flowLoading) ? 0 : rows.length;
          const tone = dashFlowKpiTone(status, count);
          const metric = link(metrics, "", route({status}, true), "dash-kpi");
          metric.dataset.flow = status;
          metric.dataset.tone = tone;
          metric.dataset.zero = !incomplete && !flowLoading && rows.length === 0 ? "true" : "false";
          const kpiLbl = add(metric, "span", "dash-kpi-label has-fa-icon", "");
          const kic = typeof nervIcon === "function" ? nervIcon(kpiIconMap[status] || "bolt", { size: "xs" }) : null;
          if (kic) kpiLbl.append(kic);
          add(kpiLbl, "span", "", label(status));
          add(metric, "strong", "dash-kpi-count", flowLoading ? "…" : (incomplete ? "—" : rows.length));
          if (!rows.length && !incomplete && filters.status) add(flow, "p", "", label("empty"));
          for (const row of rows) {
            const line = add(flow, "article", "dash-row");
            add(line, "small", "", [label(row.type), label(status), seatName(row.owner), dashStamp(row.at)].filter(Boolean).join(" · "));
            link(line, row.id + " · " + row.title, row.path);
            if (row.run) {
              link(line, label("history") + " →", dashRun(row.type, row.path, row.run));
            }
          }
        }
        if (!filters.status && !model.work.length && !incomplete) add(flow, "p", "", label("empty"));
        link(flow, label("home"), route({}, false));
      });
    }

    if (!list) {
      // CASE-NERV-1501: Compact Work Flow summary card (header KPIs + ratio bar, no heavy 3-dropdown bar)
      const flowRunningBase = model.work.filter(w => w.status === "running").length;
      const effectiveRunning = Math.max(flowRunningBase, hasWorkloads ? NervDashboardModel.countWorkloadsRunning(workloads) : 0);
      const flowSummarySig = JSON.stringify([flowSig, effectiveRunning, hasWorkMenu]);
      renderPanel(grid, "dashboard-flow", flowSummarySig, root => {
        const flow = add(root, "section", "dash-box dash-flow dash-span-full");
        const headBar = add(flow, "div", "dash-section-head");
        const titleStack = add(headBar, "div", "dash-section-title-stack");
        add(titleStack, "p", "eyebrow", "WORK FLOW");
        const titleGroup = add(titleStack, "div", "dash-section-title-group");
        add(titleGroup, "h2", "", label("flow"));
        if (hasWorkMenu) {
          link(headBar, label("viewAllWork") + " →", allWorkPath, "dash-section-more");
        }
        flow.dataset.dashPriority = "primary";
        if (flowLoading) {
          flow.dataset.dashLoading = "true";
          flow.setAttribute("aria-busy", "true");
        }
        if (incomplete) {
          const errBox = add(flow, "div", "dash-error-state");
          errBox.setAttribute("role", "status");
          add(errBox, "p", "dash-alert", label("partial"));
          const retryBtn = add(errBox, "md-outlined-button", "dash-inline-retry", t("dashboard.retry", "Retry"));
          retryBtn.type = "button";
          retryBtn.onclick = () => render({refreshing: true});
        }
        const metrics = add(flow, "div", "dash-metrics");
        const kpiIconMap = { running: "bolt", delayed: "clock", failed: "triangle-exclamation", scheduled: "arrows-rotate" };
        const statusCounts = [];
        for (const status of dashKinds) {
          const rawCount = status === "running"
            ? effectiveRunning
            : model.work.filter(w => w.status === status).length;
          const count = (incomplete || flowLoading) ? 0 : rawCount;
          statusCounts.push({ status, count });
          const tone = dashFlowKpiTone(status, count);
          const metric = link(metrics, "", route({status}, true), "dash-kpi");
          metric.dataset.flow = status;
          metric.dataset.tone = tone;
          metric.dataset.zero = !incomplete && !flowLoading && count === 0 ? "true" : "false";
          const kpiLbl = add(metric, "span", "dash-kpi-label has-fa-icon", "");
          const kic = typeof nervIcon === "function" ? nervIcon(kpiIconMap[status] || "bolt", { size: "xs" }) : null;
          if (kic) kpiLbl.append(kic);
          add(kpiLbl, "span", "", label(status));
          add(metric, "strong", "dash-kpi-count", flowLoading ? "…" : (incomplete ? "—" : count));
        }
        const totalFlow = statusCounts.reduce((s, item) => s + item.count, 0);
        if (!incomplete && !flowLoading && totalFlow > 0) {
          const ratioBar = add(flow, "div", "dash-flow-ratio");
          ratioBar.setAttribute("role", "group");
          ratioBar.setAttribute("aria-label", t("dashboard.workStatusMix", "업무 상태 비율"));
          for (const s of statusCounts) {
            if (!s.count) continue;
            const seg = link(ratioBar, "", route({status: s.status}, true), "dash-ratio-seg");
            seg.dataset.ratioFlow = s.status;
            seg.style.flexGrow = String(s.count);
            seg.setAttribute("aria-label", label(s.status) + " " + s.count);
            seg.title = label(s.status) + ": " + s.count;
          }
        }
        if (!incomplete && !flowLoading && typeof NervDashboardModel.summarizeWorkTrend7d === "function") {
          const trend7d = NervDashboardModel.summarizeWorkTrend7d(data.runs, data.at);
          const trendRow = add(flow, "div", "dash-flow-trend");
          trendRow.dataset.flowTrend = "7d";
          add(trendRow, "span", "dash-trend-label", t("dashboard.workTrend7d", "최근 7일 추이"));
          const bars = add(trendRow, "div", "dash-trend-bars");
          bars.setAttribute("aria-hidden", "true");
          const denom = Math.max(1, trend7d.maxTotal);
          for (const day of trend7d.days) {
            const col = add(bars, "span", "dash-trend-col");
            col.dataset.day = day.date;
            if (day.total === 0) {
              col.dataset.empty = "true";
              col.style.height = "3px";
            } else {
              if (day.failed > 0) col.dataset.hasFail = "true";
              col.style.height = Math.max(4, Math.round((day.total / denom) * 18)) + "px";
            }
            col.title = `${day.date}: ${day.total} (ok ${day.ok}, fail ${day.failed})`;
          }
          const summaryText = trend7d.failed > 0
            ? `${trend7d.total} (${trend7d.ok} ok · ${trend7d.failed} fail)`
            : `${trend7d.total}`;
          add(trendRow, "span", "dash-trend-meta", summaryText);
        }
      });

      renderPanel(grid, "dashboard-actions", actionsSig, root => {
        const box = add(root, "section", "dash-box dash-actions");
        const bottleneck = NervDashboardModel.summarizeBottlenecks(model.actions, data.at);
        const longestText = bottleneck.longestWaitMs > 0
          ? NervDashboardModel.formatWaitDuration(bottleneck.longestWaitMs)
          : "";
        const headBar = add(box, "div", "dash-section-head");
        const titleStack = add(headBar, "div", "dash-section-title-stack");
        add(titleStack, "p", "eyebrow", "ACTION REQUIRED");
        const titleGroup = add(titleStack, "div", "dash-section-title-group");
        add(titleGroup, "h2", "", label("actions"));
        if (bottleneck.total > 0) {
          add(titleGroup, "span", "dash-section-count", String(bottleneck.total));
          if (bottleneck.urgent > 0) {
            const urg = add(titleGroup, "span", "dash-section-count", t("dashboard.urgentCount", "Urgent {count}", {count: bottleneck.urgent}));
            urg.dataset.tone = "error";
          }
          if (longestText) {
            const waitPill = add(titleGroup, "span", "dash-section-count dash-wait-pill", t("dashboard.longestWait", "최장 대기 {duration}", {duration: longestText}));
            waitPill.dataset.tone = "warn";
          }
        }
        if (hasInboxMenu) {
          link(headBar, t("dashboard.openInbox", "Decision inbox") + " →", "/inbox", "dash-section-more");
        }
        box.dataset.dashPriority = "primary";
        const actionsBody = add(box, "div", "dash-actions-list");
        if (actionsLoading) {
          box.dataset.dashLoading = "true";
          box.setAttribute("aria-busy", "true");
        }
        if (!model.actions.length) {
          if (actionsLoading) {
            renderSectionSkeleton(actionsBody, 3);
          } else if (data.errors.length) {
            const errBox = add(actionsBody, "div", "dash-error-state");
            errBox.setAttribute("role", "status");
            add(errBox, "p", "dash-alert", label("partial"));
            const retryBtn = add(errBox, "md-outlined-button", "dash-inline-retry", t("dashboard.retry", "Retry"));
            retryBtn.type = "button";
            retryBtn.onclick = () => render({refreshing: true});
          } else {
            const healthyBox = add(actionsBody, "div", "dash-empty-state dash-healthy-state");
            const healthyMsg = add(healthyBox, "p", "has-fa-icon", "");
            const hic = typeof nervIcon === "function" ? nervIcon("circle-check", { size: "xs" }) : null;
            if (hic) healthyMsg.append(hic);
            add(healthyMsg, "span", "", t("dashboard.bottleneckHealthy", "운영자 대기 없음 · 자율 진행 정상"));
            if (hasWorkMenu) link(healthyBox, label("viewAllWork") + " →", allWorkPath, "dash-section-more");
          }
        } else {
          // CASE-NERV-1528: Pure bottleneck & intervention summary (zero per-item rows or shortcut links)
          const summaryWrap = add(actionsBody, "div", "dash-bottleneck-summary");

          const kpis = add(summaryWrap, "div", "dash-bottleneck-kpis");
          const kpiDefs = [
            {
              key: "total",
              label: t("dashboard.metricTotal", "총 개입 필요"),
              value: String(bottleneck.total),
              tone: bottleneck.urgent > 0 ? "error" : "warn"
            },
            {
              key: "urgent",
              label: t("dashboard.metricUrgent", "긴급"),
              value: String(bottleneck.urgent),
              tone: bottleneck.urgent > 0 ? "error" : "neutral"
            },
            {
              key: "wait",
              label: t("dashboard.metricLongestWait", "최장 대기"),
              value: longestText || "—",
              tone: longestText ? "warn" : "neutral"
            },
            {
              key: "affected",
              label: t("dashboard.metricAffected", "영향 대상"),
              value: String(bottleneck.affectedTargets),
              ariaLabel: t("dashboard.affectedScope", "영향 대상 {count}건", {count: bottleneck.affectedTargets}),
              tone: bottleneck.affectedTargets > 0 ? "info" : "neutral"
            }
          ];
          for (const k of kpiDefs) {
            const tile = add(kpis, "div", "dash-bottleneck-kpi");
            tile.dataset.metric = k.key;
            tile.dataset.tone = k.tone;
            if (k.ariaLabel) tile.setAttribute("aria-label", k.ariaLabel);
            add(tile, "span", "dash-bottleneck-kpi-label", k.label);
            add(tile, "strong", "dash-bottleneck-kpi-val", k.value);
          }

          const cats = [
            { key: "release", icon: "triangle-exclamation", count: bottleneck.categories.release, tone: "error", label: t("dashboard.catRelease", "배포·병합 실패") },
            { key: "approval", icon: "bell-exclamation", count: bottleneck.categories.approval, tone: "warn", label: t("dashboard.catApproval", "승인·결정 대기") },
            { key: "blocked", icon: "ban", count: bottleneck.categories.blocked, tone: "info", label: t("dashboard.catBlocked", "검토·차단·실패") }
          ];
          const distWrap = add(summaryWrap, "div", "dash-bottleneck-dist");
          const bar = add(distWrap, "div", "dash-bottleneck-bar");
          bar.setAttribute("role", "img");
          bar.setAttribute("aria-label", cats.filter(c => c.count > 0).map(c => c.label + " " + c.count).join(", "));
          for (const c of cats) {
            if (!c.count) continue;
            const seg = add(bar, "span", "dash-bottleneck-seg");
            seg.dataset.tone = c.tone;
            seg.dataset.category = c.key;
            seg.style.flexGrow = String(c.count);
            seg.title = c.label + ": " + c.count;
          }
          const catList = add(distWrap, "div", "dash-bottleneck-cats");
          const totalCount = Math.max(1, bottleneck.total);
          for (const c of cats) {
            const pct = Math.round((c.count / totalCount) * 100);
            const row = add(catList, "div", "dash-bottleneck-cat dash-bottleneck-chip");
            row.setAttribute("data-motion-key", "action:" + c.key);
            row.dataset.tone = c.count > 0 ? c.tone : "neutral";
            row.dataset.category = c.key;
            row.dataset.zero = c.count === 0 ? "true" : "false";
            const left = add(row, "span", "dash-bottleneck-cat-head has-fa-icon");
            const ic = typeof nervIcon === "function" ? nervIcon(c.icon, { size: "xs" }) : null;
            if (ic) left.append(ic);
            add(left, "span", "dash-bottleneck-cat-label", c.label);
            const right = add(row, "span", "dash-bottleneck-cat-meta");
            add(right, "strong", "dash-bottleneck-cat-count", String(c.count));
            add(right, "small", "dash-bottleneck-cat-pct", pct + "%");
          }
        }
      });

      renderPanel(grid, "dashboard-releases", releasesSig, root => {
        const release = add(root, "section", "dash-box dash-releases");
        const headBar = add(release, "div", "dash-section-head");
        const titleStack = add(headBar, "div", "dash-section-title-stack");
        add(titleStack, "p", "eyebrow", "RELEASE PIPELINE");
        const titleGroup = add(titleStack, "div", "dash-section-title-group");
        const releaseIcon = typeof nervIcon === "function" ? nervIcon("rocket", { size: "sm" }) : null;
        if (releaseIcon) titleGroup.append(releaseIcon);
        add(titleGroup, "h2", "", label("releases"));
        if (orderedPipeline.length > 0) {
          add(titleGroup, "span", "dash-section-count", String(orderedPipeline.length));
          const blockedCandidates = orderedPipeline.filter(r => (r.blockers && r.blockers.length > 0) || ["failed", "blocked"].includes(r.back)).length;
          if (blockedCandidates > 0) {
            const blk = add(titleGroup, "span", "dash-section-count", t("dashboard.blockedSummary", "Blocked {count}", {count: blockedCandidates}));
            blk.dataset.tone = "warn";
          }
        }
        if (hasReleasesMenu) {
          link(headBar, label("viewAllReleases") + " →", "/releases", "dash-section-more");
        }
        release.dataset.dashPriority = "core";
        if (releasesLoading) {
          release.dataset.dashLoading = "true";
          release.setAttribute("aria-busy", "true");
          renderSectionSkeleton(release, 3);
        } else if (data.errors.includes("releases")) {
          const errBox = add(release, "div", "dash-error-state");
          errBox.setAttribute("role", "status");
          add(errBox, "p", "dash-alert", label("unavailable"));
          const retryBtn = add(errBox, "md-outlined-button", "dash-inline-retry", t("dashboard.retry", "Retry"));
          retryBtn.type = "button";
          retryBtn.onclick = () => render({refreshing: true});
        } else {
          const relBody = add(release, "div", "dash-releases-body");
          const activeGroup = add(relBody, "div", "dash-release-group");
          activeGroup.dataset.releaseGroup = "active";
          if (!orderedPipeline.length) {
            const emptyBox = add(activeGroup, "div", "dash-empty-state dash-release-empty");
            add(emptyBox, "p", "", t("dashboard.noActiveRelease", "현재 작업 중인 릴리즈가 없습니다."));
            if (hasReleasesMenu) {
              link(emptyBox, t("dashboard.planRelease", "새 릴리즈 계획") + " →", "/releases/new", "dash-action-link is-primary");
            }
            if (sortedLive.length > 0) {
              const recentStrip = add(activeGroup, "div", "dash-release-recent-live");
              recentStrip.dataset.releaseGroup = "recent-live";
              const recentLbl = add(recentStrip, "span", "dash-release-live-label has-fa-icon", "");
              const liveIc = typeof nervIcon === "function" ? nervIcon("server", { size: "xs" }) : null;
              if (liveIc) recentLbl.append(liveIc);
              add(recentLbl, "span", "", t("dashboard.recentLive", "최근 배포"));
              const MAX_RECENT_LIVE = 2;
              for (const d of sortedLive.slice(0, MAX_RECENT_LIVE)) {
                const badgeLink = link(recentStrip, "", d.path, "dash-release-live-badge");
                badgeLink.dataset.tone = d.rollback ? "blocked" : "done";
                badgeLink.title = [d.stage, (d.rollback ? label("rollback") + " · " : "") + (d.version || label("unknown")), dashStamp(d.at)].filter(Boolean).join(" · ");
                add(badgeLink, "span", "dash-release-live-stage", d.stage);
                add(badgeLink, "strong", "dash-release-ver", (d.rollback ? label("rollback") + " " : "") + (d.version || label("unknown")));
              }
            }
          } else {
            // CASE-NERV-1528: Single top-priority active release focus board + compact 1-line summary strip for remaining releases
            const r = orderedPipeline[0];
            const focus = add(activeGroup, "div", "dash-release-focus dash-release-card");
            focus.setAttribute("data-motion-key", "rel:" + (r.id || r.version || ""));
            const relTone = dashReleaseStateTone(r);
            focus.dataset.tone = relTone;
            if (r.blockers.length || ["failed","blocked"].includes(r.back)) focus.dataset.blocked = "";

            const heroHead = add(focus, "div", "dash-release-focus-head");
            const heroMain = add(heroHead, "div", "dash-release-focus-main");
            const titleRow = add(heroMain, "div", "dash-release-title-row");
            link(titleRow, r.version || r.id, r.path, "dash-release-title dash-release-focus-version");
            if (r.state) {
              const stBadge = add(titleRow, "span", "dash-release-state-badge", r.state);
              stBadge.dataset.tone = relTone;
            }
            const metaParts = [];
            if (r.branch) metaParts.push(r.branch);
            if (r.sha) metaParts.push(r.sha.slice(0, 8));
            if (metaParts.length > 0 || r.currentStage) {
              const metaRow = add(heroMain, "div", "dash-release-meta");
              if (metaParts.length > 0) {
                add(metaRow, "span", "dash-release-ref", metaParts.join(" · "));
              }
              if (r.currentStage) {
                const stagePill = add(metaRow, "span", "dash-release-current-stage", t("dashboard.currentStage", "현재 단계") + " · " + r.currentStage.stage);
                stagePill.dataset.tone = r.currentStage.tone;
              }
            }
            link(heroHead, t("dashboard.inspectDetail", "상세 보기") + " →", r.path, "dash-action-link dash-release-focus-detail");

            if (r.stages?.length) {
              const stageBar = add(focus, "div", "dash-stage-bar lineage-bar");
              stageBar.setAttribute("role", "list");
              stageBar.setAttribute("aria-label", (r.version || r.id) + " · " + label("stageBar"));
              r.stages.forEach((st, idx) => {
                if (idx > 0) {
                  const arrow = add(stageBar, "span", "dash-stage-sep", "→");
                  arrow.setAttribute("aria-hidden", "true");
                }
                const node = link(stageBar, st.stage, st.path, "dash-stage-node");
                node.setAttribute("role", "listitem");
                node.dataset.tone = st.tone;
                if (r.currentStage && r.currentStage.stage === st.stage) {
                  node.dataset.current = "true";
                }
                node.setAttribute("aria-label", st.stage + " · " + st.state);
              });
            }

            // Progress summary grid: Gates + Cases + PRs
            const metricsGrid = add(focus, "div", "dash-release-focus-metrics");

            // 1) Milestone gates
            const gateCard = add(metricsGrid, "div", "dash-release-metric-card");
            gateCard.dataset.metric = "gates";
            add(gateCard, "span", "dash-release-metric-label", t("dashboard.focusGates", "검증 관문"));
            const ms = r.milestoneSummary;
            if (ms && ms.total > 0) {
              const gateVal = add(gateCard, "strong", "dash-release-metric-val", ms.passed + " / " + ms.total);
              gateVal.dataset.tone = relTone;
              const gateRow = add(gateCard, "div", "dash-gate-progress");
              const progress = add(gateRow, "md-linear-progress", "dash-gate-bar");
              progress.value = ms.passed / ms.total;
              progress.dataset.tone = relTone;
              progress.dataset.passed = String(ms.passed);
              progress.dataset.total = String(ms.total);
              progress.setAttribute("aria-label", (r.version || r.id) + " · " + label("progress"));
              const gateSub = [];
              if (ms.running > 0) gateSub.push(t("dashboard.milestonesRunning", "실행 중 {count}", {count: ms.running}));
              if (ms.failed > 0) gateSub.push(t("dashboard.milestonesFailed", "실패 {count}", {count: ms.failed}));
              if (gateSub.length > 0) add(gateCard, "small", "dash-release-metric-sub", gateSub.join(" · "));
            } else {
              add(gateCard, "small", "dash-gate-unknown", label("gatesUnknown"));
            }

            // 2) Included cases
            const caseCard = add(metricsGrid, "div", "dash-release-metric-card");
            caseCard.dataset.metric = "cases";
            add(caseCard, "span", "dash-release-metric-label", t("dashboard.focusCases", "포함 케이스"));
            if (r.caseSummary) {
              const cs = r.caseSummary;
              const valText = cs.known > 0 ? (cs.done + " / " + cs.total) : String(cs.total);
              add(caseCard, "strong", "dash-release-metric-val", valText);
              if (cs.known > 0 && cs.total > 0) {
                const miniBar = add(caseCard, "div", "dash-release-mini-bar");
                const fill = add(miniBar, "span", "dash-release-mini-fill");
                fill.style.width = Math.round((cs.done / cs.total) * 100) + "%";
                fill.dataset.tone = cs.done >= cs.total ? "done" : "active";
              }
            } else {
              add(caseCard, "strong", "dash-release-metric-val", "0");
            }

            // 3) PRs merged
            const prCard = add(metricsGrid, "div", "dash-release-metric-card");
            prCard.dataset.metric = "prs";
            add(prCard, "span", "dash-release-metric-label", t("dashboard.focusPrs", "PR 병합"));
            if (r.prSummary) {
              const ps = r.prSummary;
              add(prCard, "strong", "dash-release-metric-val", ps.merged + " / " + ps.total);
              if (ps.total > 0) {
                const miniBar = add(prCard, "div", "dash-release-mini-bar");
                const fill = add(miniBar, "span", "dash-release-mini-fill");
                fill.style.width = Math.round((ps.merged / ps.total) * 100) + "%";
                fill.dataset.tone = ps.merged >= ps.total ? "done" : "active";
              }
            } else {
              add(prCard, "strong", "dash-release-metric-val", "0");
            }

            // Blockers & Next action banner
            const blockerSummary = summarizeDashReleaseBlockers(r, label("merge"));
            if (blockerSummary.total > 0) {
              const blockerBanner = add(focus, "div", "dash-release-focus-blockers");
              blockerBanner.dataset.tone = relTone === "failed" ? "failed" : "blocked";
              const desktopList = add(blockerBanner, "div", "dash-blocker-desktop-list");
              for (const line of blockerSummary.visible) {
                const p = add(desktopList, "p", "dash-blocker-item", "");
                p.title = line;
                if (typeof appendLinkifiedEntityText === "function") appendLinkifiedEntityText(p, line);
                else p.textContent = line;
              }
              if (blockerSummary.hiddenCount > 0) {
                const moreText = label("moreBlockers").replace("{count}", String(blockerSummary.hiddenCount)) + " →";
                link(desktopList, moreText, r.path, "dash-blocker-more");
              }
            }

            if (r.nextAction) {
              const nextRow = add(focus, "div", "dash-release-next-action");
              nextRow.dataset.tone = relTone;
              add(nextRow, "span", "dash-release-next-text", t("dashboard.nextAction", "다음 조치") + " · " + r.nextAction);
            }

            // Remaining active/planned releases folded into a compact 1-line summary strip
            if (orderedPipeline.length > 1) {
              const others = orderedPipeline.slice(1);
              const strip = add(activeGroup, "div", "dash-release-others-strip");
              strip.dataset.releaseGroup = "others";
              add(strip, "span", "dash-release-others-label", t("dashboard.otherActiveReleases", "외 진행·계획 중 {count}건", {count: others.length}));
              const chipList = add(strip, "div", "dash-release-others-chips");
              for (const o of others) {
                const oTone = dashReleaseStateTone(o);
                const chipLink = link(chipList, "", o.path, "dash-release-other-chip");
                chipLink.dataset.tone = oTone;
                add(chipLink, "strong", "dash-release-other-ver", o.version || o.id);
                if (o.state) add(chipLink, "span", "dash-release-other-state", o.state);
              }
            }
          }
        }
      });
    }

    if (list || hasWorkloads) {
      if (detailsSlot) detailsSlot.replaceChildren();
    } else {
      renderPanel(detailsSlot, "dashboard-details", detailsSig, root => {
        const gridEl = add(root, "div", "dash-details-grid");
        const activeBox = add(gridEl, "section", "dash-box dash-activeWork dash-span-full dash-active-work");
        add(activeBox, "h2", "", label("activeWork"));
        activeBox.dataset.dashPriority = "secondary";
        if (incomplete) {
          add(activeBox, "p", "dash-alert", label("partial"));
        } else if (!activeWorkRows.length) {
          add(activeBox, "p", "", label("noActiveWork"));
        }
        if (activeWorkRows.length) {
          const activeList = add(activeBox, "div", "dash-active-list");
          for (const row of activeWorkRows.slice(0, 6)) {
            const card = add(activeList, "article", "dash-row dash-active-row");
            card.dataset.tone = row.status === "delayed" ? "warn" : "info";
            const head = add(card, "div", "dash-head");
            add(head, "strong", row.status === "delayed" ? "dash-alert" : "", label(row.status));
            if (typeof createEntityLink === "function" && typeof entityRouteForId === "function" && entityRouteForId(row.id)) {
              head.append(createEntityLink(row.id, {className: "dash-target"}));
            } else {
              add(head, "span", "dash-target", row.id);
            }
            add(head, "small", "dash-action-meta", [label(row.type), seatName(row.owner) || label("unassigned"), row.at ? dashStamp(row.at) : ""].filter(Boolean).join(" · "));
            link(card, row.title || row.id, row.path);
            if (row.run) {
              link(card, label("history") + " →", dashRun(row.type, row.path, row.run), "dash-action-link");
            }
          }
        }
        if (hasWorkMenu) {
          link(activeBox, label("viewAllWork") + " →", allWorkPath, "dash-view-all-work");
        }
      });
    }

    if (extensionsSlot) {
      const extWidgets = typeof NervExtensionRegistry !== "undefined"
        ? NervExtensionRegistry.resolveDashboardWidgets("extensions")
        : [];
      if (!extWidgets.length) {
        extensionsSlot.replaceChildren();
      } else {
        const extSig = JSON.stringify([lang, zone, workspaceID, extWidgets.map(w => [w.pluginId, w.id, w.order])]);
        renderPanel(extensionsSlot, "dashboard-extensions", extSig, root => {
          const grid = add(root, "div", "dash-details-grid");
          for (const w of extWidgets) {
            const box = add(grid, "section", "dash-box dash-plugin-widget");
            box.dataset.pluginId = w.pluginId;
            box.dataset.widgetId = w.id;
            try {
              if (typeof w.render === "function") {
                w.render(box, { zone, workspaceID, lang, navigate: p => go(p), data, model });
              }
            } catch (_) { /* isolate plugin widget errors */ }
          }
        });
      }
    }

    if (prevWinY > 0 && typeof window !== "undefined" && Math.abs((window.scrollY || 0) - prevWinY) > 1) {
      window.scrollTo(prevWinX, prevWinY);
    }
    if (deskEl && prevDeskTop > 0 && Math.abs((deskEl.scrollTop || 0) - prevDeskTop) > 1) {
      deskEl.scrollTop = prevDeskTop;
    }
  });
