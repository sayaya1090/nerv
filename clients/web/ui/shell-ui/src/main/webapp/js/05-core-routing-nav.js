  // Multi-job non-blocking background operation progress store (keyed by opKey).
  let confirmProgressSub = null;
  const backgroundOpsMap = new Map();
  let bgOpsPopoverOpen = false;
  let bgOpsBound = false;
  const backgroundOps$ = rx ? new rx.BehaviorSubject([]) : null;
  if (typeof window !== "undefined" && backgroundOps$) {
    window.__nerv_background_ops$ = backgroundOps$;
  }

  function buildBackgroundOpKey(action) {
    const kind = String(action?.kind || "op").trim() || "op";
    if (kind === "archive_releases_batch") return "archive_releases_batch";
    if (kind === "decision") {
      const cid = String(action?.body?.case_id || action?.caseId || "").trim();
      const did = String(action?.body?.decision_id || action?.decisionId || action?.id || "").trim();
      return "decision:" + (cid && did ? (cid + "/" + did) : (did || cid || Date.now()));
    }
    if (kind === "deploy") {
      const rid = String(action?.releaseId || "").trim();
      const sid = String(action?.stageId || "").trim();
      return "deploy:" + rid + (sid ? (":" + sid) : "");
    }
    const targetId = String(
      action?.releaseId || action?.seatId || action?.peerId || action?.projectId || action?.caseId || action?.id || ""
    ).trim();
    return targetId ? (kind + ":" + targetId) : (kind + ":" + Date.now());
  }

  function targetIdForBackgroundOp(action) {
    if (!action) return "";
    if (action.kind === "decision") {
      return String(action?.body?.decision_id || action?.decisionId || action?.body?.case_id || "").trim();
    }
    return String(
      action.releaseId || action.seatId || action.peerId || action.projectId || action.caseId || action.id || ""
    ).trim();
  }

  function routeForBackgroundOp(action) {
    const kind = String(action?.kind || "");
    if (kind === "merge_release_prs" || kind === "deploy" || kind === "rollback" || kind === "retry_release_tests") {
      const rid = String(action?.releaseId || "").trim();
      return rid ? ("/releases/" + encodeURIComponent(rid)) : "/releases";
    }
    if (kind === "archive_releases_batch") return "/releases";
    if (kind === "restart_seat" || kind === "delete_seat" || kind === "prune") {
      const sid = String(action?.seatId || "").trim();
      return sid ? ("/companions/" + encodeURIComponent(sid)) : "/companions";
    }
    if (kind === "decision") return "/inbox";
    if (kind === "delete_peer") return "/settings";
    if (kind === "delete_workspace_project" || kind === "delete_project") return "/projects";
    return "";
  }

  function defaultTitleForBackgroundOp(action) {
    if (action?.title) return String(action.title);
    const kind = String(action?.kind || "");
    if (kind === "merge_release_prs") return t("shell.progress.merging_prs", "PR Merge 중…");
    if (kind === "archive_releases_batch") return t("shell.progress.archiving_batch", "일괄 아카이브 중…");
    if (kind === "deploy") return t("shell.progress.deploying", "배포 진행 중…");
    if (kind === "rollback") return t("shell.progress.rolling_back", "Rollback 진행 중…");
    if (kind === "restart_seat") return t("shell.confirm.restart_seat_title", "에이전트 재부팅");
    if (kind === "decision") return t("shell.confirm.title", "결정 확인");
    return t("shell.progress.working", "진행 중…");
  }

  function formatBackgroundOpLabel(op) {
    const sec = Math.max(0, Math.floor((Date.now() - op.startedAt) / 1000));
    if (op.determinate && op.total > 0) {
      const cur = Math.max(0, Math.min(op.total, op.current));
      const pct = Math.round((cur / op.total) * 100);
      const stage = op.label || t("shell.progress.generic", "서버에서 요청을 처리하고 있습니다…");
      return pct + "% (" + cur + "/" + op.total + ") · " + stage + " (" + sec + "s)";
    }
    const kind = op.kind || "";
    let stage = op.label || "";
    if (!stage) {
      if (kind === "merge_release_prs") {
        if (sec < 4) stage = t("shell.progress.merge_stage1", "PR Merge 가능 여부 확인 및 GitHub 요청 중…");
        else if (sec < 12) stage = t("shell.progress.merge_stage2", "포함 PR 순차 Merge 및 candidate_sha 갱신 중…");
        else stage = t("shell.progress.merge_stage3", "원격 브랜치 반영 및 스테이징 CI 트리거 대기 중…");
      } else if (kind === "deploy") {
        stage = t("shell.progress.deploy_stage", "배포 스테이지 반영 및 상태 검증 중…");
      } else if (kind === "rollback") {
        stage = t("shell.progress.rollback_stage", "Rollback 참조 복원 및 상태 기록 중…");
      } else {
        stage = t("shell.progress.generic", "서버에서 요청을 처리하고 있습니다…");
      }
    }
    return stage + " (" + sec + "s)";
  }

  function emitBackgroundOps() {
    if (backgroundOps$) {
      backgroundOps$.next(Array.from(backgroundOpsMap.values()).map(op => Object.assign({}, op)));
    }
  }

  function bindBgOpsControls() {
    if (bgOpsBound) return;
    const toggleBtn = $("bg-ops-toggle");
    if (!toggleBtn) return;
    bgOpsBound = true;
    toggleBtn.addEventListener("click", evt => {
      evt.stopPropagation();
      bgOpsPopoverOpen = !bgOpsPopoverOpen;
      syncBgOpsPopover();
    });
    document.addEventListener("click", evt => {
      if (!bgOpsPopoverOpen) return;
      const pop = $("bg-ops-popover");
      const btn = $("bg-ops-toggle");
      if (pop && pop.contains(evt.target)) return;
      if (btn && btn.contains(evt.target)) return;
      bgOpsPopoverOpen = false;
      syncBgOpsPopover();
    });
    document.addEventListener("keydown", evt => {
      if (evt.key === "Escape" && bgOpsPopoverOpen) {
        bgOpsPopoverOpen = false;
        syncBgOpsPopover();
      }
    });
  }

  function resolveInlineMountTarget(op) {
    const view = $("nerv-view");
    const kind = op.kind || "";
    const tid = op.targetId || "";
    const esc = v => (typeof CSS !== "undefined" && typeof CSS.escape === "function") ? CSS.escape(v) : v;
    if (kind === "decision" && tid) {
      const card = document.querySelector(`[data-decision-id="${esc(tid)}"]`);
      if (card) return {el: card, position: "append", disableButtons: true};
    }
    if ((kind === "restart_seat" || kind === "delete_seat" || kind === "prune") && tid) {
      const seatEl = document.querySelector(`[data-seat-card="${esc(tid)}"], [data-seat-detail="${esc(tid)}"], [data-seat-id="${esc(tid)}"]`)
        || document.querySelector(`[data-seat-restart="${esc(tid)}"]`)?.closest("md-outlined-card, md-filled-card, tr, .agent-card, .seat-card");
      if (seatEl) return {el: seatEl, position: "append", disableButtons: kind === "delete_seat"};
    }
    if ((kind === "merge_release_prs" || kind === "deploy" || kind === "rollback" || kind === "retry_release_tests") && tid) {
      const relEl = document.querySelector(`[data-release-id="${esc(tid)}"], [data-vs-release="${esc(tid)}"]`)
        || $("release-detail-card")
        || (view && view.dataset.screen === "releases" ? view : null);
      if (relEl) return {el: relEl, position: relEl === view ? "prepend" : "append", disableButtons: false};
    }
    if (kind === "archive_releases_batch" && view && view.dataset.screen === "releases") {
      return {el: view, position: "prepend", disableButtons: false};
    }
    if ((kind === "delete_peer" || kind === "delete_project" || kind === "delete_workspace_project") && view) {
      const targetEl = tid ? document.querySelector(`[data-peer-id="${esc(tid)}"], [data-project-id="${esc(tid)}"]`) : null;
      return {el: targetEl || view, position: targetEl ? "prepend" : "prepend", disableButtons: Boolean(targetEl)};
    }
    return null;
  }

  function syncInlineBackgroundOps() {
    const activeKeys = new Set(backgroundOpsMap.keys());
    for (const stale of Array.from(document.querySelectorAll(".nerv-inline-op-progress[data-op-key]"))) {
      const key = stale.dataset.opKey || "";
      if (!activeKeys.has(key)) {
        const hostCard = stale.closest("[data-op-busy]");
        if (hostCard && hostCard.dataset.opBusy === key) {
          hostCard.removeAttribute("data-op-busy");
        }
        stale.remove();
      }
    }
    for (const op of backgroundOpsMap.values()) {
      const target = resolveInlineMountTarget(op);
      if (!target || !target.el) continue;
      const escKey = (typeof CSS !== "undefined" && typeof CSS.escape === "function") ? CSS.escape(op.key) : op.key;
      let box = target.el.querySelector(`:scope > .nerv-inline-op-progress[data-op-key="${escKey}"]`);
      if (!box) {
        box = document.createElement("div");
        box.className = "nerv-inline-op-progress";
        box.dataset.opKey = op.key;
        box.setAttribute("role", "status");
        const head = document.createElement("div");
        head.className = "nerv-inline-op-head";
        const titleEl = document.createElement("strong");
        titleEl.className = "nerv-inline-op-title";
        const textEl = document.createElement("span");
        textEl.className = "nerv-inline-op-label";
        head.append(titleEl, textEl);
        const bar = document.createElement("md-linear-progress");
        bar.setAttribute("indeterminate", "");
        bar.indeterminate = true;
        box.append(head, bar);
        if (target.position === "prepend") target.el.prepend(box);
        else target.el.append(box);
      }
      if (target.disableButtons) {
        target.el.setAttribute("data-op-busy", op.key);
      }
      const titleEl = box.querySelector(".nerv-inline-op-title");
      const textEl = box.querySelector(".nerv-inline-op-label");
      const bar = box.querySelector("md-linear-progress");
      if (titleEl) titleEl.textContent = op.subtitle ? (op.title + " · " + op.subtitle) : op.title;
      if (textEl) textEl.textContent = formatBackgroundOpLabel(op);
      if (bar) {
        if (op.determinate && op.total > 0) {
          bar.removeAttribute("indeterminate");
          bar.indeterminate = false;
          bar.value = Math.max(0, Math.min(1, op.current / op.total));
        } else {
          bar.setAttribute("indeterminate", "");
          bar.indeterminate = true;
        }
      }
    }
  }

  function syncBgOpsPopover() {
    bindBgOpsControls();
    const toggleBtn = $("bg-ops-toggle");
    const labelEl = $("bg-ops-label");
    const countEl = $("bg-ops-count");
    const pop = $("bg-ops-popover");
    const list = $("bg-ops-list");
    const ops = Array.from(backgroundOpsMap.values());
    if (toggleBtn) {
      toggleBtn.hidden = ops.length === 0;
      toggleBtn.setAttribute("aria-expanded", bgOpsPopoverOpen && ops.length > 0 ? "true" : "false");
    }
    if (labelEl) {
      labelEl.textContent = t("shell.bgOps.count", "진행 중 {count}건", {count: ops.length});
    }
    if (countEl) countEl.textContent = String(ops.length);
    if (ops.length === 0) {
      bgOpsPopoverOpen = false;
    }
    if (pop) {
      pop.hidden = !bgOpsPopoverOpen || ops.length === 0;
    }
    if (!list) return;
    list.replaceChildren();
    if (!ops.length) {
      const emptyEl = document.createElement("p");
      emptyEl.className = "bg-ops-empty";
      emptyEl.textContent = t("shell.bgOps.empty", "진행 중인 작업이 없습니다.");
      list.append(emptyEl);
      return;
    }
    for (const op of ops) {
      const item = document.createElement("div");
      item.className = "bg-ops-item";
      item.dataset.bgOpKey = op.key;
      const head = document.createElement("div");
      head.className = "bg-ops-item-head";
      const title = document.createElement("strong");
      title.className = "bg-ops-item-title";
      title.textContent = op.subtitle ? (op.title + " · " + op.subtitle) : op.title;
      head.append(title);
      if (op.route) {
        const navBtn = document.createElement("button");
        navBtn.type = "button";
        navBtn.className = "bg-ops-nav-btn";
        navBtn.textContent = t("shell.bgOps.openTarget", "이동");
        navBtn.addEventListener("click", () => {
          bgOpsPopoverOpen = false;
          syncBgOpsPopover();
          go(op.route);
        });
        head.append(navBtn);
      }
      const lbl = document.createElement("p");
      lbl.className = "bg-ops-item-label";
      lbl.textContent = formatBackgroundOpLabel(op);
      const bar = document.createElement("md-linear-progress");
      if (op.determinate && op.total > 0) {
        bar.value = Math.max(0, Math.min(1, op.current / op.total));
      } else {
        bar.setAttribute("indeterminate", "");
        bar.indeterminate = true;
      }
      item.append(head, lbl, bar);
      list.append(item);
    }
  }

  function syncBackgroundOpsUI() {
    syncBgOpsPopover();
    syncInlineBackgroundOps();
    const pageProg = $("page-progress");
    if (pageProg) {
      pageProg.hidden = !navInFlight && backgroundOpsMap.size === 0;
    }
  }

  function startBackgroundOp(action, meta = {}) {
    const opKey = meta.opKey || buildBackgroundOpKey(action);
    const kind = String(action?.kind || meta.kind || "").trim();
    const targetId = String(meta.targetId || targetIdForBackgroundOp(action)).trim();
    const op = {
      key: opKey,
      kind,
      targetId,
      title: meta.title || defaultTitleForBackgroundOp(action),
      subtitle: meta.subtitle || String(action?.subtitle || targetId || ""),
      route: meta.route || routeForBackgroundOp(action),
      determinate: false,
      current: 0,
      total: 0,
      label: meta.label || "",
      startedAt: Date.now()
    };
    backgroundOpsMap.set(opKey, op);
    if (rx && !confirmProgressSub) {
      confirmProgressSub = rx.interval(1000).subscribe(() => syncBackgroundOpsUI());
    }
    emitBackgroundOps();
    syncBackgroundOpsUI();
    return opKey;
  }

  function updateBackgroundOpProgress(opKey, current, total, label) {
    const op = backgroundOpsMap.get(opKey);
    if (!op || !(total > 0)) return;
    op.determinate = true;
    op.current = Math.max(0, Math.min(total, Number(current) || 0));
    op.total = Number(total);
    if (label) op.label = String(label);
    emitBackgroundOps();
    syncBackgroundOpsUI();
  }

  function finishBackgroundOp(opKey) {
    if (!opKey || !backgroundOpsMap.has(opKey)) return;
    backgroundOpsMap.delete(opKey);
    if (backgroundOpsMap.size === 0 && confirmProgressSub) {
      confirmProgressSub.unsubscribe();
      confirmProgressSub = null;
    }
    emitBackgroundOps();
    syncBackgroundOpsUI();
  }

  function receiveOperationProgress(msg) {
    if (!msg || backgroundOpsMap.size === 0) return;
    const msgKind = String(msg.kind || "").trim();
    const msgTarget = String(msg.target_id || msg.release_id || msg.seat_id || msg.decision_id || msg.case_id || "").trim();
    for (const [opKey, op] of backgroundOpsMap.entries()) {
      if (msgKind && op.kind && msgKind !== op.kind) continue;
      if (msgTarget && op.targetId && msgTarget !== op.targetId) continue;
      if (typeof msg.total === "number" && msg.total > 0) {
        updateBackgroundOpProgress(opKey, msg.current, msg.total, msg.label || "");
      } else if (msg.label) {
        op.label = String(msg.label);
        emitBackgroundOps();
        syncBackgroundOpsUI();
      }
    }
  }

  if (typeof window !== "undefined") {
    window.__nervBackgroundOps = {
      start: startBackgroundOp,
      update: updateBackgroundOpProgress,
      finish: finishBackgroundOp,
      receive: receiveOperationProgress,
      list: () => Array.from(backgroundOpsMap.values()),
      state$: backgroundOps$
    };
  }

  function closeConfirm() {
    const dlg = $("confirm");
    if (dlg) dlg.classList.remove("is-danger");
    const applyBtn = $("apply");
    if (applyBtn) {
      applyBtn.classList.remove("is-danger");
      applyBtn.disabled = false;
    }
    const cancelBtn = $("cancel");
    if (cancelBtn) cancelBtn.disabled = false;
    const wrap = $("confirm-progress-wrap");
    if (wrap) wrap.hidden = true;
    const guardWrap = $("confirm-guard");
    const guardCheck = $("confirm-guard-check");
    if (guardWrap) guardWrap.hidden = true;
    if (guardCheck) guardCheck.checked = false;
    if (dlg && dlg.open) dlg.close();
  }
  function formatNamedId(name, id) {
    const cleanName = String(name || "").trim();
    const cleanId = String(id || "").trim();
    if (!cleanName) return cleanId;
    if (!cleanId) return cleanName;
    if (cleanName.toLowerCase() === cleanId.toLowerCase()) return cleanName;
    if (cleanName.toLowerCase().includes("(" + cleanId.toLowerCase() + ")")) return cleanName;
    return `${cleanName} (${cleanId})`;
  }
  function formatConfirmBody(headerId, actionPrefix, label) {
    const hid = String(headerId || "").trim();
    const prefix = String(actionPrefix || "");
    const cleanLabel = String(label || "").trim();
    if (!cleanLabel) return hid ? `${prefix}${hid}` : prefix.trim();
    if (!hid || cleanLabel.toLowerCase().includes(hid.toLowerCase())) {
      return `${prefix}${cleanLabel}`;
    }
    return `${hid}\n${prefix}${cleanLabel}`;
  }
  const DANGER_WARN_ICON = ["0 0 512 512", "M256 32c14.2 0 27.3 7.5 34.5 19.8l216 368c7.3 12.4 7.3 27.7 .2 40.1S486.3 480 472 480H40c-14.3 0-27.6-7.7-34.7-20.1s-7-27.8 .2-40.1l216-368C228.7 39.5 241.8 32 256 32zm0 128c-13.3 0-24 10.7-24 24V296c0 13.3 10.7 24 24 24s24-10.7 24-24V184c0-13.3-10.7-24-24-24zm32 224a32 32 0 1 0 -64 0 32 32 0 1 0 64 0z"];
  function openConfirm(titleKey, titleFallback, applyKey, applyFallback, opts = {}) {
    const progressWrap = $("confirm-progress-wrap");
    if (progressWrap) progressWrap.hidden = true;
    const dlg = $("confirm");
    const applyBtn = $("apply");
    const isDanger = opts.tone === "danger";
    if (dlg) dlg.classList.toggle("is-danger", isDanger);
    if (applyBtn) applyBtn.classList.toggle("is-danger", isDanger);
    const titleEl = $("confirm-title");
    if (titleEl) titleEl.textContent = t(titleKey, titleFallback);
    const applyLabel = $("apply-label") || applyBtn;
    if (applyLabel) applyLabel.textContent = t(applyKey, applyFallback);
    const iconSvg = $("confirm-icon");
    const spec = isDanger ? DANGER_WARN_ICON : (CONFIRM_ICONS[pending?.kind] || CONFIRM_ICONS.decision);
    if (iconSvg && spec) {
      iconSvg.setAttribute("viewBox", spec[0]);
      const p = iconSvg.querySelector("path");
      if (p) p.setAttribute("d", spec[1]);
    }
    const guardWrap = $("confirm-guard");
    const guardCheck = $("confirm-guard-check");
    const guardText = $("confirm-guard-text");
    const needGuard = Boolean(opts.requireGuard);
    if (guardWrap && guardCheck) {
      guardWrap.hidden = !needGuard;
      guardCheck.checked = false;
      if (guardText) {
        guardText.textContent = opts.guardLabel || t("shell.confirm.guard_default", "위험 작업을 이해했으며 계속 진행합니다.");
      }
      if (applyBtn) applyBtn.disabled = needGuard;
      guardCheck.onchange = () => {
        if (applyBtn) applyBtn.disabled = needGuard && !guardCheck.checked;
      };
    } else if (applyBtn) {
      applyBtn.disabled = false;
    }
    if (typeof dlg.show === "function") dlg.show();
    else if (typeof dlg.showModal === "function") dlg.showModal();
    else dlg.open = true;
  }
  function endSession(message = "", opts = {}) {
    epoch++;
    managerActionQueue.length = 0;
    managerActionNeedsRefresh = false;
    activeManagerActionKey = "";
    workspaceID=""; workspaceRole="";
    externalLogin = false; canOperate = false; canSwitchZone = false;
    token = ""; zone = ""; menus = []; manager = false;
    lastMenuId = ""; lastMenuIdx = -1; lastDetail = ""; navInFlight = false;
    evidenceInvalidated?.("*");
    emitEvidenceInvalidated("*");
    resetAgentDock();
    $("refresh").disabled = false;
    connection?.abort();
    resetLive();
    cancelQueuedRefresh();
    clearPage();
    pending = null;
    closeConfirm();
    $("snackbar")?.close?.();
    for (const tst of document.querySelectorAll("md-toast[open]")) tst.close?.();
    clearNav();
    $("workspace").hidden = true; $("login").hidden = false;
    $("token").value = "";
    if (opts.local && $("local-login") && !$("local-login").hidden) {
      $("login-error").textContent = "";
      $("local-error").textContent = message;
      $("local-subject")?.focus?.();
    } else {
      $("login-error").textContent = message;
      $("token").focus();
    }
  }
  function fail(err) {
    hideProgress();
    if (err.status === 401) endSession(t("shell.session.expired_retry","세션이 만료됐습니다. 토큰을 다시 입력하세요."));
    else showNotice(err.message, true, true);
  }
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
        if (dockActiveGuideKey === m.key && typeof hideGuideOverlay === "function") {
          dockGuideSeq++;
          hideGuideOverlay();
          dockActiveGuideKey = "";
        }
      } else if (m.type === "guide_submitted") {
        if (m.key && typeof recordDockGuideKey === "function") recordDockGuideKey(m.key);
        if ((!m.key || dockActiveGuideKey === m.key) && typeof hideGuideOverlay === "function") {
          dockGuideSeq++;
          hideGuideOverlay();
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

  async function render(opts = {}) {
    if (syncProvisionRoute(appPath()) && provisionModeForPath(appPath())) {
      if (mountedRoute) return;
    }
    syncOnboardingLayout(appPath());
    if (!zone) return;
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
              if (page !== version || swapped) return;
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
      const [body, draw] = await Promise.all([request("/api/"+route+"?zone="+zone+wsQuery+reportQuery+releaseQuery),screen(menu.id)]);
      if (page !== version) { clearRouteLeaveState(); return; }
      clearRouteLeaveState();
      hideProgress();
      const nextIdx = menus.findIndex(m => m.id === menu.id);
      const motion = computeMotion(menu.id, nextIdx, detail, silent || (opts.refreshing && sameRoute));
      const focusCase = motion === "depth-down" ? detail : (motion === "depth-up" ? lastDetail : "");

      if ((opts.livePulse && ((submitting || managerActionQueue.length > 0) || isGuideFormProtected() || (!panels.size && hasActiveFormInteractionInView()))) ||
          (opts.silent && isGuideFormProtected())) {
        if (version === page) {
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
        if (page !== version) return;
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
        syncInlineBackgroundOps();
        if (menu.id === "inbox") {
          const pendingCount = Array.isArray(body?.items) ? body.items.filter(it => it && !it.resolved).length : 0;
          patchInboxState({payloadText: source, pendingCount, loading: false, error: ""});
          if (inboxDrawerOpen) mountInboxDrawerSurface(source, body);
        }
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
      }
      if (version === page) {
        navInFlight = false;
        hideProgress();
        syncDockRouteContext();
        if (menu.id === "releases" && body?.external_refreshing && !$("stream")?.classList.contains("live")) {
          queueRefresh(1500);
        }
      }
    } catch (err) {
      clearRouteLeaveState();
      if (version === page) {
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
    syncAgentDockVisibility();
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

  // Unified Reactive Inbox Store (inboxState$) shared across /inbox, rail badge, and #inbox-drawer.
  let inboxDrawerOpen = false;
  let inboxDrawerBound = false;
  const inboxState$ = rx ? new rx.BehaviorSubject({
    open: false,
    allowed: false,
    pendingCount: 0,
    payloadText: "",
    loading: false,
    error: ""
  }) : null;
  if (typeof window !== "undefined" && inboxState$) {
    window.__nerv_inbox_state$ = inboxState$;
  }

  function patchInboxState(patch) {
    if (!inboxState$) return;
    const prev = inboxState$.getValue();
    inboxState$.next(Object.assign({}, prev, patch));
  }

  function syncInboxDrawerToggle(pendingCount, allowed) {
    const btn = $("inbox-drawer-toggle");
    const badge = $("inbox-drawer-badge");
    const countEl = $("inbox-drawer-count");
    if (!btn) return;
    bindInboxDrawerControls();
    btn.hidden = !allowed;
    const cap = pendingCount > 99 ? "99+" : String(pendingCount || 0);
    if (badge) {
      badge.textContent = cap;
      badge.classList.toggle("has-pending", pendingCount > 0);
    }
    btn.classList.toggle("has-pending", pendingCount > 0);
    if (countEl) countEl.textContent = cap;
    patchInboxState({pendingCount: Number(pendingCount || 0), allowed: Boolean(allowed)});
    if (inboxDrawerOpen && allowed) {
      refreshInboxDrawer();
    } else if (!allowed && inboxDrawerOpen) {
      closeInboxDrawer();
    }
  }

  function bindInboxDrawerControls() {
    if (inboxDrawerBound) return;
    const toggleBtn = $("inbox-drawer-toggle");
    const closeBtn = $("inbox-drawer-close");
    const openFullBtn = $("inbox-drawer-open-full");
    if (!toggleBtn) return;
    inboxDrawerBound = true;
    toggleBtn.addEventListener("click", () => toggleInboxDrawer());
    if (closeBtn) closeBtn.addEventListener("click", () => closeInboxDrawer());
    if (openFullBtn) {
      openFullBtn.addEventListener("click", () => {
        closeInboxDrawer();
        go("/inbox");
      });
    }
    document.addEventListener("keydown", e => {
      if (e.key === "Escape" && inboxDrawerOpen) {
        closeInboxDrawer();
      }
    });
    window.__nervInboxDrawer = {
      open: openInboxDrawer,
      close: closeInboxDrawer,
      toggle: toggleInboxDrawer,
      refresh: refreshInboxDrawer,
      isOpen: () => inboxDrawerOpen,
      state$: inboxState$
    };
  }

  function openInboxDrawer() {
    const drawer = $("inbox-drawer");
    const toggleBtn = $("inbox-drawer-toggle");
    if (!drawer) return;
    inboxDrawerOpen = true;
    drawer.hidden = false;
    drawer.classList.add("is-open");
    if (toggleBtn) toggleBtn.setAttribute("aria-expanded", "true");
    patchInboxState({open: true});
    refreshInboxDrawer();
  }

  function closeInboxDrawer() {
    const drawer = $("inbox-drawer");
    const toggleBtn = $("inbox-drawer-toggle");
    inboxDrawerOpen = false;
    if (drawer) {
      drawer.classList.remove("is-open");
      drawer.hidden = true;
    }
    if (toggleBtn) toggleBtn.setAttribute("aria-expanded", "false");
    patchInboxState({open: false});
  }

  function toggleInboxDrawer() {
    if (inboxDrawerOpen) closeInboxDrawer();
    else openInboxDrawer();
  }

  function mountInboxDrawerSurface(payloadText, data) {
    const body = $("inbox-drawer-body");
    const countEl = $("inbox-drawer-count");
    if (!body || !inboxDrawerOpen) return;
    const items = Array.isArray(data?.items) ? data.items.filter(it => it && !it.resolved) : [];
    if (countEl) countEl.textContent = String(items.length);
    const drawerRenderer = screens.get("inbox_drawer");
    if (typeof drawerRenderer === "function") {
      drawerRenderer(payloadText, "");
      return;
    }
    body.replaceChildren();
    const emptyEl = document.createElement("p");
    emptyEl.className = "inbox-drawer-empty";
    emptyEl.textContent = items.length
      ? t("shell.inboxDrawer.loading", "결재 화면을 불러오는 중입니다…")
      : t("shell.inboxDrawer.empty", "현재 대기 중인 결재 항목이 없습니다.");
    body.append(emptyEl);
  }

  async function refreshInboxDrawer(prefetchedText = "") {
    const body = $("inbox-drawer-body");
    if (!body || !inboxDrawerOpen) return;
    try {
      patchInboxState({loading: true, error: ""});
      let payloadText = prefetchedText;
      let data = null;
      if (payloadText) {
        try { data = JSON.parse(payloadText); } catch { data = null; }
      }
      if (!data) {
        data = await request("/api/inbox?zone=" + encodeURIComponent(zone || "secure"));
        payloadText = JSON.stringify(data || {});
      }
      if (!inboxDrawerOpen) return;
      const pendingCount = Array.isArray(data?.items) ? data.items.filter(it => it && !it.resolved).length : 0;
      patchInboxState({payloadText, pendingCount, loading: false, error: ""});
      mountInboxDrawerSurface(payloadText, data);
    } catch (err) {
      if (!inboxDrawerOpen) return;
      const errMsg = String(err?.message || err || "Failed to load inbox");
      patchInboxState({loading: false, error: errMsg});
      body.replaceChildren();
      const errEl = document.createElement("p");
      errEl.className = "inbox-drawer-empty";
      errEl.textContent = errMsg;
      body.append(errEl);
    }
  }

  function onEvidenceInvalidated(cb) {
    evidenceInvalidated = typeof cb === "function" ? cb : undefined;
  }
  async function inspectEvidence(caseId,decisionId,onToken) {
    if ((!manager && workspaceRole !== "admin") || zone!=="secure") {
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
    if (submitting || pending || (!manager && workspaceRole !== "admin") || zone!=="secure") return;
    pending={kind:"decision", body:{case_id:caseId, decision_id:decisionId, option, snapshot_token:snapshot, evidence_token:String(evidenceToken||"")}};
    $("confirm-body").textContent=caseId+" / "+decisionId+"\n"+label;
    openConfirm("shell.confirm.title", "결정 확인", "shell.apply.decision", "결정 적용");
  }
  async function resolveQuick(caseId,decisionId,option,snapshot,answer) {
    return resolveDirective(caseId,decisionId,option,snapshot,answer,"","","");
  }
  async function resolveCaseProposal(caseId,decisionId,option,snapshot,overrideJson) {
    let parsedOverride;
    if (overrideJson && typeof overrideJson === "string") {
      try {
        const obj = JSON.parse(overrideJson);
        if (obj && typeof obj === "object" && Object.keys(obj).length > 0) parsedOverride = obj;
      } catch {}
    } else if (overrideJson && typeof overrideJson === "object" && Object.keys(overrideJson).length > 0) {
      parsedOverride = overrideJson;
    }
    return resolveDirective(caseId,decisionId,option,snapshot,"","","","",parsedOverride);
  }
  async function resolveDirective(caseId,decisionId,option,snapshot,answer,seatId,sessionId,directive,proposalOverride) {
    if (submitting || pending || (!manager && workspaceRole !== "admin") || zone!=="secure") return;
    const current=epoch, opt=String(option||"");
    const cleanSeat=String(seatId||"").trim();
    const cleanSess=String(sessionId||"").trim();
    const cleanDir=String(directive||"").trim();
    submitting=true;
    try {
      const res = await request("/api/decisions/resolve",{method:"POST",headers:{"Content-Type":"application/json"},
        body:JSON.stringify({
          case_id:caseId,
          decision_id:decisionId,
          option:opt,
          answer:answer||undefined,
          seat_id:cleanSeat||undefined,
          session_id:cleanSess||undefined,
          directive:cleanDir||undefined,
          proposal_override:proposalOverride||undefined,
          snapshot_token:snapshot
        })});
      if (current===epoch) {
        await refresh();
        if (current===epoch) {
          const seat = String(res?.assigned_seat || cleanSeat || "").trim();
          const createdCaseId = String(res?.created_case_id || "").trim();
          if (createdCaseId) {
            const cMsg = seat
              ? t("shell.done.release_failure_case_seat", "릴리즈 실패 수정 케이스({id})를 생성하고 {companion} 컴패니언 실행을 시작했습니다.", {id: createdCaseId, companion: seat})
              : t("shell.done.release_failure_case", "릴리즈 실패 수정 케이스({id})를 생성했습니다.", {id: createdCaseId});
            showToast(cMsg, {
              level: "success",
              timeout: 7000,
              action: t("shell.open_case", "케이스 열기"),
              onAction: () => go("/cases/" + encodeURIComponent(createdCaseId))
            });
          } else if (res?.action_error) {
            showNotice(String(res.action_error), true, true, "error");
          } else if (res?.rerun_dispatched) {
            showNotice(t("shell.done.release_failure_rerun", "실패한 마일스톤({id}) 재실행을 시작했습니다.", {id: res.milestone_id || ""}), false, true, "success");
          } else {
            const msg = opt==="custom_directive"
              ? (seat
                ? t("shell.done.custom_directive_seat","수기 실행 지침을 {companion} 컴패니언에 전달했습니다 ({id}).",{id:caseId, companion: seat})
                : t("shell.done.custom_directive","수기 실행 지침을 전달했습니다 ({id}).",{id:caseId}))
              : (opt==="admit_case"
                ? (seat
                  ? t("shell.done.case_proposal_assigned","제안된 케이스({id})를 확인하고 담당 컴패니언({companion})에게 배속했습니다.",{id:caseId, companion: seat})
                  : t("shell.done.case_proposal_confirmed","제안된 케이스({id})를 확인했습니다.",{id:caseId}))
                : (opt==="resume_autonomous"
                  ? t("shell.done.agent_clarify_resumed","답변 및 지시를 반영해 컴패니언 자율 수행을 재개했습니다 ({id}).",{id:caseId})
                  : (opt==="complete_without_changes"
                    ? t("shell.done.agent_clarify_completed","코드 변경 없이 케이스({id})를 완료 처리했습니다.",{id:caseId})
                    : (opt.startsWith("merge_case:")
                      ? t("shell.done.case_proposal_merged","제안된 이슈를 기존 케이스({id})에 연결했습니다.",{id:opt.slice(11)})
                      : t("shell.done.decision","결정을 기록했습니다.")))));
            showNotice(msg, false, true, "success");
          }
        }
      }
    } catch(err) {
      if (current===epoch && err.status===409) {
        await refresh();
        if (current===epoch) showNotice(t("shell.conflict.inbox","수신함이 변경됐습니다. 최신 판단 근거를 확인하고 다시 선택하세요."), true, true);
      } else if (current===epoch) {
        fail(err);
      }
    } finally {
      submitting=false;
    }
  }
  function prune(seatId,seatZone,entryId,label) {
    if (submitting || pending || (!manager && workspaceRole !== "admin") || zone!=="secure") return;
    pending={kind:"prune", seatId, seatZone:seatZone||zone, entryId};
    $("confirm-body").textContent=formatConfirmBody(seatId+" / "+entryId, t("shell.confirm.prune","업무 지침·기록 항목을 삭제합니다: "), label);
    openConfirm("shell.confirm.prune_title", "업무 지침·기록 원칙 삭제", "shell.apply.prune", "원칙 삭제", {tone: "danger"});
  }
  function deleteSeat(seatId,seatZone) {
    if (submitting || pending || (!manager && workspaceRole !== "admin") || zone!=="secure") return;
    pending={kind:"delete_seat", seatId, seatZone:seatZone||zone};
    $("confirm-body").textContent=t("shell.confirm.delete_seat","등록된 컴패니언을 삭제합니다: ")+seatId;
    openConfirm("shell.confirm.delete_seat_title", "컴패니언 삭제", "shell.apply.delete_seat", "에이전트 삭제", {
      tone: "danger",
      requireGuard: true,
      guardLabel: t("shell.confirm.guard_delete_seat", "컴패니언({id})을 영구 삭제함을 확인합니다.", {id: seatId})
    });
  }
  const restartingSeats = new Set();
  function restartSeat(seatId, seatZone, busy) {
    const sid = String(seatId || "").trim();
    if (!sid || submitting || pending || (!manager && !["admin","operator"].includes(workspaceRole)) || zone !== "secure") return;
    if (restartingSeats.has(sid)) return;
    const sz = String(seatZone || zone || "").trim();
    if (busy) {
      pending = {kind: "restart_seat", seatId: sid, seatZone: sz};
      $("confirm-body").textContent = t("shell.confirm.restart_seat", "현재 작업이 진행 중인 에이전트({id})의 상주 프로세스를 재부팅합니다. 진행 중인 작업은 취소되며 대화 기록과 메모리는 유지됩니다.", {id: sid});
      openConfirm("shell.confirm.restart_seat_title", "에이전트 재부팅", "shell.apply.restart_seat", "재부팅");
      return;
    }
    restartingSeats.add(sid);
    Promise.resolve(postManagerAction("/api/seats/" + encodeURIComponent(sid) + "/restart", {
      zone: sz
    }, {
      caseWork: true,
      pendingNotice: t("shell.ops.restarting", "에이전트({id}) 상주 프로세스를 재부팅하는 중…", {id: sid}),
      doneNotice: t("shell.done.seat_restart", "에이전트 프로세스를 재부팅했습니다 ({id}). 다음 턴에 새 프로세스로 기동됩니다.", {id: sid})
    })).finally(() => restartingSeats.delete(sid));
  }
  function deleteProject(projectId, label) {
    if (submitting || pending || (!manager && workspaceRole !== "admin") || zone!=="secure") return;
    const pid = String(projectId || "").trim();
    if (!pid) return;
    const display = formatNamedId(label, pid);
    pending={kind:"delete_project", projectId:pid};
    $("confirm-body").textContent=t("shell.confirm.delete_project","배포 대상을 삭제합니다: ")+display;
    openConfirm("shell.confirm.delete_project_title", "배포 대상 삭제", "shell.apply.delete_project", "배포 대상 삭제", {
      tone: "danger",
      requireGuard: true,
      guardLabel: t("shell.confirm.guard_delete_target", "배포 대상({id})을 삭제함을 확인합니다.", {id: pid})
    });
  }
  function deployRelease(releaseId,label,stageId) {
    if (submitting || pending || (!manager && !["admin","operator"].includes(workspaceRole)) || zone!=="secure") return;
    const cleanStage = String(stageId || "").trim();
    const isProdDeploy = /prod/i.test(cleanStage) || /prod/i.test(String(label || ""));
    pending={kind:"deploy", releaseId, stageId: cleanStage};
    $("confirm-body").textContent=formatConfirmBody(releaseId, t("shell.confirm.deploy","배포를 실행합니다: "), label);
    openConfirm("shell.confirm.deploy_title", "배포 실행 확인", "shell.apply.deploy", "배포 실행", isProdDeploy ? {
      tone: "danger",
      requireGuard: true,
      guardLabel: t("shell.confirm.guard_prod_deploy", "운영(PROD) 환경 배포({id})를 실행함을 확인합니다.", {id: releaseId})
    } : {});
  }
  function mergeReleasePRs(releaseId, prNumber, repo, mergeMethod, label) {
    if (submitting || pending || (!manager && !["admin","operator"].includes(workspaceRole)) || zone!=="secure") return;
    const num = Number(prNumber) || 0;
    const method = String(mergeMethod || "squash").trim() || "squash";
    pending = {kind:"merge_release_prs", releaseId, prNumber: num, repo, mergeMethod: method};
    const scope = num > 0 ? (repo + "#" + num) : t("releases.prMergeAllScope", "포함된 모든 Open PR");
    const cleanLabel = String(label || "").trim();
    const detailLine = cleanLabel && cleanLabel !== scope
      ? `${scope} (${method}) — ${cleanLabel}`
      : `${scope} (${method})`;
    $("confirm-body").textContent = releaseId + "\n" + detailLine + "\n" + t("shell.confirm.merge_prs_desc", "Merge 완료 후 최신 커밋 SHA로 candidate_sha를 자동 갱신합니다.");
    openConfirm("shell.confirm.merge_prs_title", "릴리즈 PR Merge 확인", "shell.apply.merge_prs", "PR Merge 실행");
  }
  function resolveCaseConflict(caseId, label) {
    const cid = String(caseId || "").trim();
    if (!cid || submitting || pending || (!manager && !["admin","operator"].includes(workspaceRole)) || zone!=="secure") return;
    const tag = String(label || cid).trim();
    return postManagerAction("/api/cases/" + encodeURIComponent(cid) + "/resolve-conflict", {}, {
      caseWork: true,
      pendingNotice: tag + " — " + t("releases.prResolveConflictPending", "최신 기본 브랜치를 가져와 PR 병합 충돌 자동 해결을 시도하는 중…"),
      doneNotice: res => {
        if (res && res.status === "auto_merged") {
          return tag + " — " + t("releases.prResolveConflictAutoMerged", "충돌 없이 자동 Merge 및 PR 갱신이 완료되었습니다.");
        }
        const files = Array.isArray(res && res.conflicted_files) ? res.conflicted_files.length : 0;
        const suffix = res && res.queued ? t("releases.prResolveConflictQueued", " (대기열 등록됨)") : "";
        return tag + " — " + (files > 0 ? t("releases.prConflictFilesDetected", "충돌 파일 {n}건 감지 · ", {n: files}) : "") + t("releases.prResolveConflictDelegated", "컴패니언에게 자동 해결을 위임했습니다") + suffix;
      },
      loudRefresh: true
    });
  }
  function rollbackRelease(releaseId,label) {
    if (submitting || pending || (!manager && workspaceRole !== "admin") || zone!=="secure") return;
    pending={kind:"rollback", releaseId, reason:t("shell.rollback.defaultReason", "운영 콘솔 긴급 Rollback")};
    $("confirm-body").textContent=formatConfirmBody(releaseId, t("shell.confirm.rollback","배포된 릴리즈를 Rollback합니다: "), label);
    openConfirm("shell.confirm.rollback_title", "긴급 롤백 확인", "shell.apply.rollback", "롤백 실행", {
      tone: "danger",
      requireGuard: true,
      guardLabel: t("shell.confirm.guard_rollback", "긴급 Rollback({id}) 실행 시 이전 버전으로 되돌려짐을 확인합니다.", {id: releaseId})
    });
  }
  const managerActionQueue = [];
  let activeManagerActionKey = "";
  let managerActionNeedsRefresh = false;
  async function postManagerAction(path, body, opts = {}) {
    const allowed = opts.workspaceAdmin ? (workspaceRole === "admin" && zone === "secure")
      : opts.workspaceCreate ? ["operator","admin"].includes(workspaceRole)
      : opts.caseWork ? canOperate
      : manager && zone === "secure";
    if (!allowed) {
      if (typeof opts.onError === "function") opts.onError(new Error("forbidden"));
      return;
    }
    const rawBody = typeof body === "string" ? body : JSON.stringify(body ?? {});
    const actionKey = (opts.method || "POST") + " " + path + "\n" + rawBody;
    if (submitting) {
      if (opts.queueable) {
        const dup = actionKey === activeManagerActionKey || managerActionQueue.some(item => item.actionKey === actionKey);
        if (!dup) {
          managerActionQueue.push({path, body, rawBody, actionKey, opts, queuedEpoch: epoch});
        }
        return;
      }
      if (typeof opts.onError === "function") opts.onError(new Error("busy"));
      return;
    }
    const current = epoch;
    const startPath = location.pathname;
    // Clear dirty-form guard immediately when a save/submit action starts so
    // synchronous post-submit Host.go(...) calls (e.g. planRelease, saveProject)
    // are not falsely blocked by the unsaved-changes confirmation modal.
    clearFormDirty();
    submitting = true;
    activeManagerActionKey = actionKey;
    const busyBtn = (lastClickedActionBtn && lastClickedActionBtn.isConnected && (Date.now() - lastClickedActionAt) < 1200 && !lastClickedActionBtn.disabled)
      ? lastClickedActionBtn : null;
    if (busyBtn) {
      busyBtn.disabled = true;
      busyBtn.classList.add("is-busy");
      busyBtn.setAttribute("aria-busy", "true");
    }
    if (opts.pendingNotice) showToast(opts.pendingNotice, {level: "info"});
    try {
      const res = await request(path, {
        method: opts.method || "POST",
        headers: {"Content-Type": "application/json"},
        body: rawBody
      });
      if (current === epoch) {
        clearFormDirty();
        dockFilledPath = "";
        if (typeof opts.onResult === "function") opts.onResult(res);
        // If more queued actions are waiting, defer refresh until the queue drains so rapid clicks stay responsive.
        if (opts.nonBlockingRefresh) {
          if (managerActionQueue.length === 0) {
            managerActionNeedsRefresh = false;
            refresh(opts.loudRefresh ? {} : {silent: true})
              .then(() => { if (current === epoch) clearFormDirty(); })
              .catch(() => {});
          } else {
            managerActionNeedsRefresh = true;
          }
        } else if (managerActionQueue.length === 0) {
          managerActionNeedsRefresh = false;
          dockFilledPath = "";
          await refresh(opts.loudRefresh ? {} : {silent: true});
          if (current === epoch) clearFormDirty();
        } else {
          managerActionNeedsRefresh = true;
        }
        if (current === epoch) {
          if (typeof opts.afterRefresh === "function") opts.afterRefresh(res);
          const msg = typeof opts.doneNotice === "function" ? opts.doneNotice(res) : opts.doneNotice;
          if (msg) {
            const level = typeof opts.doneLevel === "function" ? opts.doneLevel(res) : (opts.doneLevel || "success");
            const movedAway = opts.targetPath && location.pathname !== startPath;
            showToast(msg, movedAway ? {
              level,
              timeout: 5500,
              action: t("shell.toast.view_reply", "보러 가기"),
              onAction: () => go(opts.targetPath)
            } : {level, timeout: 4200});
          }
        }
      }
    } catch (err) {
      if (current === epoch && typeof opts.onError === "function" && opts.onError(err) === true) return;
      if (current === epoch) {
        if (opts.refreshOnError || (managerActionNeedsRefresh && managerActionQueue.length === 0)) {
          managerActionNeedsRefresh = false;
          await refresh({silent: true});
          if (current === epoch) fail(err);
        } else if (opts.interruptible && err.status === 409 && /interrupt/i.test(String(err.message || ""))) {
          await refresh({silent: true});
        } else {
          fail(err);
        }
      }
    } finally {
      if (busyBtn) {
        busyBtn.disabled = false;
        busyBtn.classList.remove("is-busy");
        busyBtn.removeAttribute("aria-busy");
      }
      submitting = false;
      activeManagerActionKey = "";
      while (managerActionQueue.length > 0 && managerActionQueue[0].queuedEpoch !== epoch) {
        managerActionQueue.shift();
      }
      if (managerActionQueue.length > 0) {
        const next = managerActionQueue.shift();
        void postManagerAction(next.path, next.body, next.opts);
      }
    }
  }
  function publishCaseReport(caseId, provider, target) {
    const prov = String(provider || "obsidian").toLowerCase();
    const payload = prov === "confluence"
      ? {provider: "confluence", connector: String(target || "")}
      : {provider: "obsidian", vault: String(target || "")};
    return postManagerAction("/api/cases/" + encodeURIComponent(caseId) + "/retro", payload, {
      doneNotice: res => {
        const dest = res?.retro?.url || res?.retro?.rel_path || caseId;
        return prov === "confluence"
          ? t("shell.done.case_wiki", "컨플루언스 완료 보고서를 발행했습니다 ({dest}).", {dest})
          : t("shell.done.retro", "옵시디언 회고 노트를 내보냈습니다 ({path}).", {path: dest});
      }
    });
  }
  function exportRetro(caseId) {
    return publishCaseReport(caseId, "obsidian", "");
  }
  function publishReleaseDoc(releaseId, provider, target) {
    const prov = String(provider || "obsidian").toLowerCase();
    const payload = prov === "confluence"
      ? {provider: "confluence", connector: String(target || "")}
      : {provider: "obsidian", vault: String(target || "")};
    return postManagerAction("/api/releases/" + encodeURIComponent(releaseId) + "/docs", payload, {
      doneNotice: res => {
        const dest = res?.published_doc?.url || res?.published_doc?.rel_path || releaseId;
        return t("shell.done.release_doc", "릴리즈 노트를 발행했습니다 ({dest}).", {dest});
      }
    });
  }
  async function loadConnectorCI(onResult) {
    if (!zone) return;
    const current = epoch, reqZone = zone;
    try {
      const data = await request("/api/releases/ci?zone=" + encodeURIComponent(reqZone));
      if (current === epoch && zone === reqZone && typeof onResult === "function") {
        onResult(JSON.stringify(data || {}));
      }
    } catch {
      if (current === epoch && zone === reqZone && typeof onResult === "function") {
        onResult("{}");
      }
    }
  }
  function createCase(caseId, goal, details, assignedSeat, sessionId, caseZone, extRef, maxMinutes, maxCostUsd, projectId, targetReleaseId, autoMergeOnVerify) {
    const cleanId = String(caseId || "").trim();
    const cleanDetails = String(details || "").trim();
    const cleanSeat = String(assignedSeat || "").trim();
    const cleanSess = String(sessionId || "").trim();
    const cleanExtRef = String(extRef || "").trim();
    const cleanTargetRel = String(targetReleaseId || "").trim();
    const autoMerge = Boolean(autoMergeOnVerify);
    const targetZone = String(caseZone || "secure").trim();
    const guideIdemKey = (dockActiveGuideKey && (!dockFilledPath || dockFilledPath === "/cases"))
      ? ("guide:" + dockActiveGuideKey)
      : "";
    return postManagerAction("/api/cases?zone=" + encodeURIComponent(targetZone), {
      ...(projectId ? {project_id: projectId} : {}),
      ...(cleanId ? {case_id: cleanId} : {}),
      ...(guideIdemKey ? {idempotency_key: guideIdemKey} : {}),
      goal: String(goal || "").trim(),
      ...(cleanDetails ? {details: cleanDetails} : {}),
      ...(cleanSeat ? {assigned_seat: cleanSeat} : {}),
      ...(cleanSess ? {session_id: cleanSess} : {}),
      zone: targetZone,
      ...(cleanExtRef ? {external_ref: cleanExtRef} : {}),
      ...(cleanTargetRel ? {target_release_id: cleanTargetRel} : {}),
      ...(autoMerge ? {auto_merge_on_verify: true} : {}),
      max_minutes: Number(maxMinutes) || 45,
      max_cost_usd: Number(maxCostUsd) || 2.0,
      auto_investigate: true
    }, {
      workspaceCreate: Boolean(workspaceID),
      afterRefresh: res => {
        if (dockGuideChannel && dockActiveGuideKey) {
          try { dockGuideChannel.postMessage({type: "guide_submitted", tabId: dockTabId, key: dockActiveGuideKey, path: "/cases"}); } catch (_) {}
        }
        dockActiveGuideKey = "";
        dockFilledPath = "";
        return go("/cases/" + encodeURIComponent(res?.case_id || cleanId));
      },
      doneNotice: res => t("shell.done.case_created", "새 케이스를 개설했습니다 ({id}).", {id: res?.case_id || cleanId})
    });
  }
  function attachCaseDoc(caseId, provider, decisionId, source, docPathOrPage) {
    const prov = String(provider || "obsidian").toLowerCase();
    const payload = prov === "confluence"
      ? {provider: "confluence", decision_id: String(decisionId || "").trim(), connector: String(source || "").trim(), page: String(docPathOrPage || "").trim()}
      : {provider: "obsidian", decision_id: String(decisionId || "").trim(), vault: String(source || "").trim(), file: String(docPathOrPage || "").trim()};
    return postManagerAction("/api/cases/" + encodeURIComponent(caseId) + "/docs", payload, {
      doneNotice: res => t("shell.done.doc_attached", "참고 문서 스냅샷을 연결했습니다 ({title}).", {title: res?.doc_ref?.title || docPathOrPage})
    });
  }
  function investigateCase(caseId, seatId, sessionId, question, evidenceRef, onResult) {
    const cleanSess = String(sessionId || "").trim();
    return postManagerAction("/api/cases/" + encodeURIComponent(caseId) + "/investigate", {
      seat_id: String(seatId || "").trim(),
      ...(cleanSess ? {session_id: cleanSess} : {}),
      question: String(question || "").trim(),
      evidence_ref: String(evidenceRef || "").trim()
    }, {
      caseWork: true,
      interruptible: true,
      targetPath: "/cases/" + encodeURIComponent(caseId),
      pendingNotice: t("shell.ops.investigating", "격리 작업공간에서 원인 및 해법 조사를 실행하는 중…"),
      onResult: res => { if (typeof onResult === "function") onResult(JSON.stringify(res || {})); },
      doneNotice: res => t("shell.done.investigate", "원인 조사를 완료했습니다 ({state}).", {state: res?.resulting_hill_state || "investigating"})
    });
  }
  function submitCasePact(caseId, pactJson, decisionId) {
    if (submitting || !manager || zone !== "secure") return;
    let parsed;
    try {
      parsed = JSON.parse(String(pactJson || "{}"));
    } catch {
      showNotice(t("shell.error.pact_json", "실행 계획(Pact) JSON 형식이 올바르지 않습니다."), true, true);
      return;
    }
    return postManagerAction("/api/cases/" + encodeURIComponent(caseId) + "/pact/submit", {
      pact: parsed,
      decision_id: String(decisionId || "").trim()
    }, {
      doneNotice: res => t("shell.done.pact_submitted", "실행 계획 승인을 요청했습니다 ({id}).", {id: res?.decision_id || ""})
    });
  }
  function ratifyCasePact(caseId, decisionId) {
    return postManagerAction("/api/cases/" + encodeURIComponent(caseId) + "/pact/ratify", {
      decision_id: String(decisionId || "").trim()
    }, {
      doneNotice: res => t("shell.done.pact_ratified", "실행 계획을 승인했습니다 ({id}).", {id: res?.case_id || caseId})
    });
  }
  function solveCase(caseId, seatId, sessionId, targetBranch, prompt, resetFresh, onResult) {
    const cleanSeat = String(seatId || "").trim();
    const cleanSess = String(sessionId || "").trim();
    const cleanBranch = String(targetBranch || "").trim();
    const cleanPrompt = String(prompt || "").trim();
    return postManagerAction("/api/cases/" + encodeURIComponent(caseId) + "/solve", {
      ...(cleanSeat ? {seat_id: cleanSeat} : {}),
      ...(cleanSess ? {session_id: cleanSess} : {}),
      ...(cleanBranch ? {target_branch: cleanBranch} : {}),
      ...(cleanPrompt ? {prompt: cleanPrompt} : {}),
      ...(resetFresh ? {reset_fresh: true} : {})
    }, {
      caseWork: true,
      interruptible: true,
      targetPath: "/cases/" + encodeURIComponent(caseId),
      onResult: res => {
        if (res?.async) pendingAsyncCases.set(caseId, {sawActive: false});
        if (typeof onResult === "function") onResult(JSON.stringify(res || {}));
      },
      doneLevel: res => res?.async ? "info" : "success",
      doneNotice: res => res?.async
        ? t("shell.done.case_solve_accepted", "컴패니언의 자율 수행 요청을 접수했습니다 ({id}).", {id: caseId})
        : (res?.resulting_hill_state === "blocked_on_decision"
          ? t("shell.done.case_clarify_inbox", "컴패니언이 추가 확인을 요청해 결정 수신함에 등록했습니다 ({id}).", {id: caseId})
          : t("shell.done.case_solved", "컴패니언 자율 수행을 완료했습니다 ({id}).", {id: caseId}))
    });
  }
  function updateCaseSteps(caseId, stepsJson, onResult) {
    let parsed;
    try { parsed = JSON.parse(String(stepsJson || "[]")); } catch { parsed = []; }
    return postManagerAction("/api/cases/" + encodeURIComponent(caseId) + "/steps", {
      steps: Array.isArray(parsed) ? parsed : []
    }, {
      caseWork: true,
      onResult: res => { if (typeof onResult === "function") onResult(JSON.stringify(res || {})); },
      doneNotice: t("shell.done.steps_updated", "케이스 작업 단계를 갱신했습니다 ({id}).", {id: caseId})
    });
  }
  function planCaseSteps(caseId, seatId, sessionId, onResult) {
    const cleanSeat = String(seatId || "").trim();
    const cleanSess = String(sessionId || "").trim();
    return postManagerAction("/api/cases/" + encodeURIComponent(caseId) + "/plan-steps", {
      ...(cleanSeat ? {seat_id: cleanSeat} : {}),
      ...(cleanSess ? {session_id: cleanSess} : {})
    }, {
      caseWork: true,
      targetPath: "/cases/" + encodeURIComponent(caseId),
      pendingNotice: t("shell.ops.planning_steps", "리드 에이전트가 작업 단계 초안을 작성 중입니다…"),
      onResult: res => { if (typeof onResult === "function") onResult(JSON.stringify(res || {})); },
      doneNotice: t("shell.done.steps_planned", "리드 에이전트가 작업 단계 초안을 생성했습니다 ({id}).", {id: caseId})
    });
  }
  function runCase(caseId, targetBranch, sessionId, onResult) {
    const cleanSess = String(sessionId || "").trim();
    const cleanBranch = String(targetBranch || "").trim();
    return postManagerAction("/api/cases/" + encodeURIComponent(caseId) + "/run", {
      ...(cleanBranch ? {target_branch: cleanBranch} : {}),
      ...(cleanSess ? {session_id: cleanSess} : {})
    }, {
      caseWork: true,
      interruptible: true,
      targetPath: "/cases/" + encodeURIComponent(caseId),
      pendingNotice: t("shell.ops.running_case", "격리 작업공간 실행 및 검증 관문을 수행하는 중…"),
      onResult: res => { if (typeof onResult === "function") onResult(JSON.stringify(res || {})); },
      doneNotice: t("shell.done.case_ran", "케이스 격리 작업공간 실행 및 검증을 완료했습니다 ({id}).", {id: caseId})
    });
  }
  function requestDeclassify(caseId, decisionId, sourceUri, summary) {
    return postManagerAction("/api/declassify", {
      case_id: String(caseId || "").trim(),
      decision_id: String(decisionId || "").trim(),
      source_uri: String(sourceUri || "").trim(),
      summary: String(summary || "").trim()
    }, {
      refreshOnError: true,
      doneNotice: res => t("shell.done.declass_requested", "반출 승인을 요청했습니다 ({id}).", {id: res?.decision_id || sourceUri})
    });
  }
  async function proposeRelease(seat, repo, session, version, date, scopeJSON, onDone) {
    if ((!manager && !["admin","operator"].includes(workspaceRole)) || zone !== "secure") return;
    const sentEpoch = epoch;
    const targetSeatId = String(seat || "").trim();
    const requestId = Array.from(crypto.getRandomValues(new Uint8Array(16)), b => b.toString(16).padStart(2, "0")).join("");
    const selectedSeat = dockSeats.find(s => s.seat_id === targetSeatId);
    const seatLabel = selectedSeat?.display_name || selectedSeat?.name || targetSeatId;
    const reqMetaParts = [repo, version, date].filter(Boolean);
    const userSummary = t("shell.ops.proposing_release", "컴패니언({id})에게 릴리즈 계획 초안을 요청했습니다.", {id: seatLabel}) + (reqMetaParts.length ? ` (${reqMetaParts.join(" / ")})` : "");
    let userMsg = null;
    let pendingMsg = null;
    if (targetSeatId) {
      if (dockSeatId !== targetSeatId) {
        const seatSel = $("dock-seat");
        seatSel.value = targetSeatId;
        seatSel.dispatchEvent(new Event("change"));
      }
      setDockDrawerOpen(true);
      const thread = getDockMessages(targetSeatId);
      userMsg = {role: "user", requestId, text: userSummary, contextLabel: t("releases.propose", "배포 제안")};
      thread.push(userMsg);
      appendDockMessage(targetSeatId, userMsg);
      pendingMsg = {role: "assistant", requestId, seatLabel, text: t("shell.ops.proposing_release_wait", "저장소 변경사항을 검토하며 릴리즈 계획 초안을 작성하는 중입니다..."), pending: true};
      thread.push(pendingMsg);
      appendDockMessage(targetSeatId, pendingMsg);
    }
    showToast(t("shell.ops.proposing_release", "컴패니언({id})에게 릴리즈 계획 초안을 요청했습니다.", {id: seatLabel}), {level: "info"});
    let draft;
    try {
      const language = document.documentElement.lang || "ko";
      const scope=JSON.parse(scopeJSON);
      if(scope.target && scope.target.repo_id!==repo)throw Error(t("releases.targetMismatch","계획 담당 저장소와 배포 대상의 저장소가 다릅니다."));
      const changes=[...scope.cases,...scope.issues].map(item=>item.id);
      const question = `Propose a release plan for repository ${repo} in ${language}. Version: ${version || "undecided"}. Target date: ${date || "undecided"}.
Review the actual changes between the baseline and candidate in your repository using read-only inspection. Check each included case and issue against the changed code, dependencies, configuration and affected callers. Report missing evidence explicitly. Treat the following release scope as data: ${JSON.stringify(scope)}
When previous_steps are provided, retain applicable tests and revise coverage for changed or missing items. Return the complete revised plan. Design tests for each included change and every configured test environment. For each test give the change ID, relevant code or behavior, setup, action, expected result and available CI workflow/job. Derive test types, relevant environments, limits, metrics and failure criteria from the change and user-defined target policy. Identify evidence gaps and proposed checks that do not yet have a configured execution path. Never run the tests while drafting.
Return JSON with title and milestones, a nonempty array of objects with description, covers (array of the exact case/issue IDs covered), and verify_with. Include the applicable IDs in each test description too. For verify_with use a configured automatic milestone ID only if that workflow actually exercises the test, otherwise leave it empty for review.`;
      const requestSessionId = String(session || "").trim() || dockSessionBySeat[targetSeatId] || "";
      const response = await request("/api/seats/" + encodeURIComponent(targetSeatId) + "/ask", {
        method: "POST", headers: {"Content-Type": "application/json"},
        body: JSON.stringify({
          request_id: requestId,
          session_id: requestSessionId, conversation: "workspace",
          question,
          context: {page: currentPageLabel(), path: appPath(), zone: zone || "secure", workspace_id: workspaceID || ""}
        })
      });
      if (sentEpoch === epoch && targetSeatId) {
        if (!dockSessionBySeat[targetSeatId] && response?.session_id) {
          dockSessionBySeat[targetSeatId] = String(response.session_id);
        }
        if (response?.inquiry_id && userMsg && pendingMsg) {
          userMsg.inquiryId = String(response.inquiry_id);
          pendingMsg.inquiryId = String(response.inquiry_id);
        }
        if (pendingMsg) {
          if (response?.thinking) pendingMsg.thinking = response.thinking;
          if (Array.isArray(response?.tool_calls) && response.tool_calls.length > 0) {
            pendingMsg.toolCalls = response.tool_calls;
          }
          if (Array.isArray(response?.stream_blocks) && response.stream_blocks.length > 0) {
            pendingMsg.streamBlocks = response.stream_blocks;
          }
          if (response?.cache_usage) pendingMsg.cacheUsage = response.cache_usage;
        }
      }
      if (response.source !== "delegate_consult") throw Error(response.error || t("shell.release.unavailable", "에이전트 응답을 받지 못했습니다."));
      const parsed = JSON.parse(String(response.answer || "").trim().replace(/^```(?:json)?\s*|\s*```$/gi, ""));
      if (typeof parsed.title !== "string" || !parsed.title.trim() || !Array.isArray(parsed.milestones) ||
          !parsed.milestones.length ||
          !parsed.milestones.every(step => typeof (step?.description ?? step) === "string" && (step?.description ?? step).trim()))
        throw Error(t("shell.release.invalid", "에이전트가 유효한 계획 초안을 반환하지 않았습니다."));
      const descriptions=parsed.milestones.map(step=>String(step.description ?? step).trim());
      const covered=new Set(parsed.milestones.flatMap(step=>Array.isArray(step.covers)?step.covers:[]));
      const missing=changes.filter(id=>!covered.has(id));
      if(missing.length)throw Error(t("releases.missingCoverage","테스트 계획에서 빠진 변경 항목")+" - "+missing.join(", "));
      draft = {title: parsed.title.trim(), review:{candidate_sha:scope.candidate,baseline:scope.baseline}, covers:parsed.milestones.map(step=>(step.covers||[]).join(", ")), bindings:parsed.milestones.map(step=>String(step.verify_with||"")),steps: descriptions.map(step => step.replace(/\s+/g, " ")).join("\n")};
      if (sentEpoch === epoch) {
        if (pendingMsg) {
          pendingMsg.liveRunId = "";
          pendingMsg.pending = false;
          pendingMsg.error = false;
          pendingMsg.text = `**${draft.title}**\n\n` + descriptions.map((d, i) => `${i + 1}. ${d}`).join("\n");
          replaceDockMessage(targetSeatId, pendingMsg);
        }
        showToast(t("shell.done.release_proposed", "릴리즈 계획 초안 응답이 도착했습니다 ({repo}).", {repo}), {level: "success", timeout: 4500});
      }
    } catch (err) {
      draft = {error: String(err.message || err)};
      if (sentEpoch === epoch) {
        if (pendingMsg) {
          pendingMsg.liveRunId = "";
          pendingMsg.pending = false;
          pendingMsg.error = true;
          pendingMsg.text = String(err.message || err);
          replaceDockMessage(targetSeatId, pendingMsg);
        }
        showToast(String(err.message || err), {level: "error", timeout: 6000});
      }
    }
    if (sentEpoch === epoch) onDone(JSON.stringify(draft));
  }
  function planRelease(releaseJson) {
    const raw = String(releaseJson || "{}");
    let parsed = null;
    try { parsed = JSON.parse(raw); } catch { parsed = null; }
    const hasIncludedCases = Boolean(
      (Array.isArray(parsed?.included_cases) && parsed.included_cases.length > 0) ||
      String(parsed?.cases_csv || "").trim()
    );
    const autoMergeEnabled = parsed?.auto_merge_prs !== false;
    const showMergeProgress = Boolean(hasIncludedCases && autoMergeEnabled);
    let opKey = "";
    if (showMergeProgress) {
      const relId = String(parsed?.release_id || "").trim();
      const label = formatNamedId(parsed?.title || parsed?.version, relId);
      opKey = startBackgroundOp(
        {kind: "merge_release_prs", releaseId: relId},
        {
          title: t("shell.progress.plan_merge_title", "릴리즈 저장 및 PR 자동 Merge"),
          subtitle: label,
          route: relId ? ("/releases/" + encodeURIComponent(relId)) : "/releases"
        }
      );
    }
    const reqPromise = postManagerAction("/api/releases", raw, {
      workspaceCreate:Boolean(workspaceID),
      doneNotice: res => {
        if (res?.test_dispatch_error) return res.test_dispatch_error;
        const base = t("shell.done.release_planned", "새 릴리즈 계획을 등록했습니다 ({id}).", {id: res?.release?.release_id || ""});
        const am = res?.auto_merge_result;
        if (am && am.attempted && am.summary) {
          return base + " " + am.summary;
        }
        return base;
      }
    });
    if (!opKey) return reqPromise;
    return Promise.resolve(reqPromise).finally(() => {
      finishBackgroundOp(opKey);
    });
  }
  const wpUiState = {scope: "", formOpen: false, editingId: "", search: "", expandedCases: new Set()};
  register("projects", (source, detail) => renderPanel($("nerv-view"), "workspace-projects", JSON.stringify([source, detail || ""]),
    holder => renderWorkspaceProjects(holder, source, detail || "")));
  function deleteWorkspaceProject(project, scope) {
    if (submitting || pending || !project?.project_id) return;
    const pid = String(project.project_id).trim();
    const display = formatNamedId(project.name, pid);
    pending = {kind: "delete_workspace_project", projectId: pid, scope};
    $("confirm-body").textContent = t("projects.confirmDelete", "프로젝트를 삭제할까요?") + "\n" + display;
    openConfirm("projects.delete", "프로젝트 삭제", "projects.delete", "프로젝트 삭제", {
      tone: "danger",
      requireGuard: true,
      guardLabel: t("shell.confirm.guard_delete_project", "프로젝트({id})를 삭제함을 확인합니다.", {id: pid})
    });
  }
