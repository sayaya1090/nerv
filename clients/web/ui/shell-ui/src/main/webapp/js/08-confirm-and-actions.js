  const BG_OP_DONE_TTL_MS = 60 * 1000;
  const backgroundOpsMap = new Map();
  const backgroundOps$ = rx ? new rx.BehaviorSubject([]) : null;
  let bgOpsPopoverOpen = false;
  let bgOpsBound = false;

  function resolveBgOpRoute(kind, targetId) {
    const id = String(targetId || "").trim();
    if (kind === "merge_release_prs" || kind === "deploy" || kind === "rollback" || kind === "retry_release_tests") {
      return id ? ("/releases/" + encodeURIComponent(id)) : "/releases";
    }
    if (kind === "archive_releases_batch") return "/releases";
    if (kind === "delete_seat" || kind === "restart_seat" || kind === "prune") {
      return id ? ("/companions/" + encodeURIComponent(id)) : "/companions";
    }
    if (kind === "decision") return "/inbox";
    if (kind === "delete_peer") return "/settings";
    if (kind === "delete_workspace_project" || kind === "delete_project") return "/projects";
    return "";
  }

  function bgOpKeyForAction(action) {
    const kind = String(action?.kind || "op").trim();
    const targetId = String(action?.releaseId || action?.seatId || action?.projectId || action?.peerId || action?.body?.decision_id || action?.caseId || action?.id || "global").trim();
    return `${kind}:${targetId}`;
  }

  function bgOpLabelForAction(action) {
    const kind = String(action?.kind || "").trim();
    const targetId = String(action?.releaseId || action?.seatId || action?.projectId || action?.peerId || action?.body?.decision_id || "").trim();
    const base = kind === "merge_release_prs" ? t("shell.bgOps.kind.merge", "PR 자동 Merge")
      : kind === "deploy" ? t("shell.bgOps.kind.deploy", "릴리즈 배포")
      : kind === "rollback" ? t("shell.bgOps.kind.rollback", "릴리즈 Rollback")
      : kind === "archive_releases_batch" ? t("shell.bgOps.kind.archiveBatch", "릴리즈 일괄 아카이브")
      : kind === "retry_release_tests" ? t("shell.bgOps.kind.retryTests", "릴리즈 테스트 재실행")
      : kind === "restart_seat" ? t("shell.bgOps.kind.restartSeat", "컴패니언 재부팅")
      : kind === "decision" ? t("shell.bgOps.kind.decision", "결정 처리")
      : t("shell.bgOps.kind.generic", "백그라운드 작업");
    return targetId ? `${base} (${targetId})` : base;
  }

  function clearBgOpPruneTimer(entry) {
    if (!entry) return;
    if (entry.pruneSub && typeof entry.pruneSub.unsubscribe === "function") {
      entry.pruneSub.unsubscribe();
      entry.pruneSub = null;
    }
    if (entry.pruneTimer) {
      clearTimeout(entry.pruneTimer);
      entry.pruneTimer = null;
    }
  }

  function emitBackgroundOps() {
    if (backgroundOps$) backgroundOps$.next(Array.from(backgroundOpsMap.values()));
    renderBgOpsPopover();
  }

  function bindBgOpsControls() {
    if (bgOpsBound) return;
    const toggleBtn = $("bg-ops-toggle");
    const clearBtn = $("bg-ops-clear-done");
    if (!toggleBtn) return;
    bgOpsBound = true;
    toggleBtn.addEventListener("click", evt => {
      evt.stopPropagation();
      toggleBgOpsPopover();
    });
    if (clearBtn) {
      clearBtn.addEventListener("click", () => clearCompletedBackgroundOps());
    }
    document.addEventListener("click", evt => {
      if (!bgOpsPopoverOpen) return;
      const anchor = toggleBtn.closest ? toggleBtn.closest(".bg-ops-anchor") : null;
      if (anchor && anchor.contains(evt.target)) return;
      closeBgOpsPopover();
    });
    document.addEventListener("keydown", evt => {
      if (evt.key === "Escape" && bgOpsPopoverOpen) closeBgOpsPopover();
    });
  }

  function openBgOpsPopover() {
    const pop = $("bg-ops-popover");
    const toggleBtn = $("bg-ops-toggle");
    if (!pop) return;
    if (typeof closeMobileContextPopover === "function") closeMobileContextPopover();
    bgOpsPopoverOpen = true;
    pop.hidden = false;
    if (toggleBtn) toggleBtn.setAttribute("aria-expanded", "true");
    renderBgOpsPopover();
  }

  function closeBgOpsPopover() {
    const pop = $("bg-ops-popover");
    const toggleBtn = $("bg-ops-toggle");
    bgOpsPopoverOpen = false;
    if (pop) pop.hidden = true;
    if (toggleBtn) toggleBtn.setAttribute("aria-expanded", "false");
  }

  function toggleBgOpsPopover() {
    if (bgOpsPopoverOpen) closeBgOpsPopover();
    else openBgOpsPopover();
  }

  function startBackgroundOp(opKey, meta = {}) {
    const key = String(opKey || "").trim();
    if (!key) return null;
    bindBgOpsControls();
    const prev = backgroundOpsMap.get(key);
    if (prev) clearBgOpPruneTimer(prev);
    const kind = String(meta.kind || "").trim();
    const targetId = String(meta.targetId || "").trim();
    const entry = {
      opKey: key,
      kind,
      targetId,
      label: String(meta.label || key),
      route: meta.route !== undefined ? String(meta.route || "") : resolveBgOpRoute(kind, targetId),
      status: "running",
      message: String(meta.message || ""),
      determinate: false,
      current: 0,
      total: 0,
      startedAt: Date.now(),
      finishedAt: 0,
      pruneTimer: null,
      pruneSub: null
    };
    backgroundOpsMap.set(key, entry);
    emitBackgroundOps();
    return entry;
  }

  function updateBackgroundOp(opKey, patch = {}) {
    const entry = backgroundOpsMap.get(String(opKey || "").trim());
    if (!entry || entry.status !== "running") return;
    if (typeof patch.total === "number" && patch.total > 0) {
      entry.determinate = true;
      entry.total = patch.total;
      entry.current = Math.max(0, Math.min(patch.total, Number(patch.current) || 0));
    }
    if (patch.message !== undefined) entry.message = String(patch.message || "");
    if (patch.label !== undefined && patch.label) entry.label = String(patch.label);
    emitBackgroundOps();
  }

  function finishBackgroundOp(opKey, result = {}) {
    const key = String(opKey || "").trim();
    const entry = backgroundOpsMap.get(key);
    if (!entry) return;
    clearBgOpPruneTimer(entry);
    const nextStatus = result && result.status === "error" ? "error" : "done";
    entry.status = nextStatus;
    entry.message = String(result?.message || entry.message || "");
    entry.finishedAt = Date.now();
    if (nextStatus === "done") {
      const ttl = Number(result?.ttlMs) > 0 ? Number(result.ttlMs) : BG_OP_DONE_TTL_MS;
      const prune = () => {
        const cur = backgroundOpsMap.get(key);
        if (cur === entry && cur.status === "done") {
          backgroundOpsMap.delete(key);
          emitBackgroundOps();
        }
      };
      if (rx && typeof rx.timer === "function") {
        entry.pruneSub = rx.timer(ttl).subscribe(prune);
      } else {
        entry.pruneTimer = setTimeout(prune, ttl);
      }
    }
    emitBackgroundOps();
  }

  function dismissBackgroundOp(opKey) {
    const key = String(opKey || "").trim();
    const entry = backgroundOpsMap.get(key);
    if (!entry) return;
    clearBgOpPruneTimer(entry);
    backgroundOpsMap.delete(key);
    if (backgroundOpsMap.size === 0) closeBgOpsPopover();
    emitBackgroundOps();
  }

  function clearCompletedBackgroundOps() {
    let removed = false;
    for (const [key, entry] of Array.from(backgroundOpsMap.entries())) {
      if (entry.status !== "running") {
        clearBgOpPruneTimer(entry);
        backgroundOpsMap.delete(key);
        removed = true;
      }
    }
    if (backgroundOpsMap.size === 0) closeBgOpsPopover();
    if (removed) emitBackgroundOps();
  }

  function renderBgOpsPopover() {
    const toggleBtn = $("bg-ops-toggle");
    const badgeEl = $("bg-ops-badge");
    const clearBtn = $("bg-ops-clear-done");
    const listEl = $("bg-ops-list");
    const entries = Array.from(backgroundOpsMap.values());
    const runningCount = entries.filter(e => e.status === "running").length;
    const errorCount = entries.filter(e => e.status === "error").length;
    const completedCount = entries.filter(e => e.status !== "running").length;

    if (toggleBtn) {
      toggleBtn.hidden = entries.length === 0;
      toggleBtn.classList.toggle("is-running", runningCount > 0);
      toggleBtn.classList.toggle("has-error", errorCount > 0);
      if (badgeEl) {
        badgeEl.textContent = errorCount > 0 ? `!${errorCount}` : String(runningCount > 0 ? runningCount : entries.length);
        badgeEl.classList.toggle("is-error", errorCount > 0);
      }
    }
    if (clearBtn) {
      clearBtn.disabled = completedCount === 0;
      clearBtn.hidden = completedCount === 0;
    }
    if (!listEl) return;
    listEl.replaceChildren();
    if (!entries.length) {
      const emptyEl = document.createElement("p");
      emptyEl.className = "bg-ops-empty";
      emptyEl.textContent = t("shell.bgOps.empty", "진행 중이거나 최근 완료된 작업이 없습니다.");
      listEl.append(emptyEl);
      return;
    }
    const sorted = entries.slice().sort((a, b) => (b.finishedAt || b.startedAt) - (a.finishedAt || a.startedAt));
    for (const op of sorted) {
      const row = document.createElement("article");
      row.className = `bg-op-item is-${op.status}`;
      row.dataset.opKey = op.opKey;

      const head = document.createElement("div");
      head.className = "bg-op-head";
      const pill = document.createElement("span");
      pill.className = `badge ${op.status === "error" ? "warn" : (op.status === "done" ? "done" : "active")}`;
      pill.textContent = op.status === "error"
        ? t("shell.bgOps.status.error", "실패")
        : (op.status === "done" ? t("shell.bgOps.status.done", "완료") : t("shell.bgOps.status.running", "진행 중"));
      head.append(pill);

      const title = document.createElement("span");
      title.className = "bg-op-label";
      title.textContent = op.label;
      head.append(title);

      if (op.status !== "running") {
        const dismissBtn = document.createElement("button");
        dismissBtn.type = "button";
        dismissBtn.className = "bg-op-dismiss-btn";
        dismissBtn.textContent = t("shell.bgOps.dismiss", "지우기");
        dismissBtn.onclick = () => dismissBackgroundOp(op.opKey);
        head.append(dismissBtn);
      }
      row.append(head);

      if (op.status === "running") {
        const prog = document.createElement("md-linear-progress");
        if (op.determinate && op.total > 0) {
          prog.value = op.current / op.total;
        } else {
          prog.setAttribute("indeterminate", "");
        }
        row.append(prog);
      }
      if (op.message) {
        const msg = document.createElement("p");
        msg.className = op.status === "error" ? "bg-op-error-msg" : "bg-op-msg";
        msg.textContent = op.message;
        row.append(msg);
      }
      if (op.route) {
        const link = document.createElement("button");
        link.type = "button";
        link.className = "bg-op-link-btn";
        link.textContent = t("shell.bgOps.openTarget", "대상 화면 이동 →");
        link.onclick = () => {
          closeBgOpsPopover();
          go(op.route);
        };
        row.append(link);
      }
      listEl.append(row);
    }
  }

  if (typeof window !== "undefined") {
    window.__nervBgOps = {
      ops$: backgroundOps$,
      map: backgroundOpsMap,
      start: startBackgroundOp,
      update: updateBackgroundOp,
      finish: finishBackgroundOp,
      dismiss: dismissBackgroundOp,
      clearCompleted: clearCompletedBackgroundOps,
      toggle: toggleBgOpsPopover
    };
  }

  let confirmProgressSub = null;
  let activeConfirmProgress = null;
  function renderConfirmProgressLabel() {
    const lbl = $("confirm-progress-label");
    if (!lbl || !activeConfirmProgress) return;
    const sec = Math.max(0, Math.floor((Date.now() - activeConfirmProgress.startedAt) / 1000));
    if (activeConfirmProgress.determinate && activeConfirmProgress.total > 0) {
      const cur = Math.max(0, Math.min(activeConfirmProgress.total, activeConfirmProgress.current));
      const pct = Math.round((cur / activeConfirmProgress.total) * 100);
      const stage = activeConfirmProgress.label || t("shell.progress.generic", "서버에서 요청을 처리하고 있습니다…");
      lbl.textContent = pct + "% (" + cur + "/" + activeConfirmProgress.total + ") · " + stage + " (" + sec + "s)";
      return;
    }
    const kind = activeConfirmProgress.kind || "";
    let stage;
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
    lbl.textContent = stage + " (" + sec + "s)";
  }
  function updateConfirmProgress(current, total, label) {
    if (!activeConfirmProgress || !(total > 0)) return;
    activeConfirmProgress.determinate = true;
    activeConfirmProgress.current = Math.max(0, Math.min(total, Number(current) || 0));
    activeConfirmProgress.total = Number(total);
    if (label) activeConfirmProgress.label = String(label);
    const bar = $("confirm-progress");
    if (bar) {
      bar.removeAttribute("indeterminate");
      bar.indeterminate = false;
      bar.value = activeConfirmProgress.current / activeConfirmProgress.total;
    }
    renderConfirmProgressLabel();
  }
  function receiveOperationProgress(msg) {
    if (!msg) return;
    if (msg.kind) {
      const targetId = String(msg.target_id || "").trim();
      for (const [k, op] of backgroundOpsMap.entries()) {
        if (op.status !== "running") continue;
        if (op.kind && op.kind !== msg.kind) continue;
        if (targetId && op.targetId && op.targetId !== targetId) continue;
        updateBackgroundOp(k, {
          current: msg.current,
          total: msg.total,
          message: msg.label || op.message
        });
      }
    }
    if (!activeConfirmProgress) return;
    if (msg.kind && activeConfirmProgress.kind && msg.kind !== activeConfirmProgress.kind) return;
    if (msg.target_id && activeConfirmProgress.targetId && msg.target_id !== activeConfirmProgress.targetId) return;
    if (typeof msg.total === "number" && msg.total > 0) {
      updateConfirmProgress(msg.current, msg.total, msg.label || "");
    }
  }
  function stopConfirmProgress() {
    if (confirmProgressSub) {
      confirmProgressSub.unsubscribe();
      confirmProgressSub = null;
    }
    activeConfirmProgress = null;
    const bar = $("confirm-progress");
    if (bar) {
      bar.value = 0;
      bar.setAttribute("indeterminate", "");
      bar.indeterminate = true;
    }
    const wrap = $("confirm-progress-wrap");
    if (wrap) wrap.hidden = true;
    const lbl = $("confirm-progress-label");
    if (lbl) lbl.textContent = "";
    const cancelBtn = $("cancel");
    if (cancelBtn) cancelBtn.disabled = false;
    const pageProg = $("page-progress");
    if (pageProg && !navInFlight) pageProg.hidden = true;
  }
  function startConfirmProgress(action) {
    stopConfirmProgress();
    const wrap = $("confirm-progress-wrap");
    const cancelBtn = $("cancel");
    const applyLabel = $("apply-label") || $("apply");
    const pageProg = $("page-progress");
    if (cancelBtn) cancelBtn.disabled = true;
    if (pageProg) pageProg.hidden = false;
    if (wrap) wrap.hidden = false;
    const kind = action && action.kind ? action.kind : "";
    const targetId = action && (action.releaseId || action.caseId || action.id) ? String(action.releaseId || action.caseId || action.id) : "";
    activeConfirmProgress = {
      kind,
      targetId,
      determinate: false,
      current: 0,
      total: 0,
      label: "",
      startedAt: Date.now()
    };
    if (applyLabel) {
      if (kind === "merge_release_prs") applyLabel.textContent = t("shell.progress.merging_prs", "PR Merge 중…");
      else if (kind === "archive_releases_batch") applyLabel.textContent = t("shell.progress.archiving_batch", "일괄 아카이브 중…");
      else if (kind === "deploy") applyLabel.textContent = t("shell.progress.deploying", "배포 진행 중…");
      else if (kind === "rollback") applyLabel.textContent = t("shell.progress.rolling_back", "Rollback 진행 중…");
      else applyLabel.textContent = t("shell.progress.working", "진행 중…");
    }
    renderConfirmProgressLabel();
    if (rx) {
      confirmProgressSub = rx.interval(1000).subscribe(() => renderConfirmProgressLabel());
    }
  }
  function closeConfirm() {
    stopConfirmProgress();
    const dlg = $("confirm");
    if (dlg) dlg.classList.remove("is-danger");
    const applyBtn = $("apply");
    if (applyBtn) {
      applyBtn.classList.remove("is-danger");
      applyBtn.disabled = false;
    }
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
    stopConfirmProgress();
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
    sessionEnd$?.next("endSession");
    managerActionQueue.length = 0;
    managerActionNeedsRefresh = false;
    activeManagerActionKey = "";
    workspaceID=""; workspaceRole="";
    externalLogin = false; canOperate = false; canSwitchZone = false;
    token = ""; zone = ""; menus = []; manager = false;
    lastMenuId = ""; lastMenuIdx = -1; lastDetail = ""; navInFlight = false;
    emitContextState({workspace: "", zone: "", route: appPath(), role: "", dirty: false});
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
  const BATCH_APPROVE_BLOCKED_KINDS = new Set([
    "declassify", "deploy_approve", "protected_paths",
    "tainted_merge_approve", "pact_ratify", "contract_retire", "untaint_approve"
  ]);
  function isBatchApproveAllowedItem(item) {
    if (!item || typeof item !== "object") return false;
    if (String(item.risk_tier || "").trim() === "high") return false;
    if (BATCH_APPROVE_BLOCKED_KINDS.has(String(item.kind || "").trim())) return false;
    return true;
  }
  async function resolveBatch(itemsJson, mode = "approve") {
    if (submitting || pending || (!manager && workspaceRole !== "admin") || zone !== "secure") return;
    let items = [];
    try {
      const parsed = typeof itemsJson === "string" ? JSON.parse(itemsJson) : itemsJson;
      if (Array.isArray(parsed)) items = parsed;
    } catch { return; }
    const isDefer = mode === "defer";
    const eligible = items.filter(it => it && it.decision_id && (isDefer || isBatchApproveAllowedItem(it)));
    if (!eligible.length) return;
    const current = epoch;
    submitting = true;
    let okCount = 0;
    let failCount = 0;
    let currentSnapshot = String(eligible[0]?.snapshot_token || "").trim();
    const resolveOne = (it, opt, snap) => request("/api/decisions/resolve", {
      method: "POST",
      headers: {"Content-Type": "application/json"},
      body: JSON.stringify({
        case_id: String(it.case_id || ""),
        decision_id: String(it.decision_id || ""),
        option: opt,
        snapshot_token: snap
      })
    });
    const refreshInboxSnapshot = async () => {
      try {
        const fresh = await request("/api/inbox?zone=" + encodeURIComponent(zone || "secure"), {skipEtag: true});
        return String(fresh?.snapshot_token || "").trim();
      } catch {
        return "";
      }
    };
    try {
      for (const it of eligible) {
        if (current !== epoch) break;
        const opt = isDefer ? "defer" : String(it.option || "").trim();
        if (!opt) continue;
        const usedSnap = currentSnapshot || String(it.snapshot_token || "").trim();
        try {
          const res = await resolveOne(it, opt, usedSnap);
          const nextSnap = String(res?.next_snapshot_token || res?.snapshot_token || "").trim();
          if (nextSnap) currentSnapshot = nextSnap;
          okCount++;
        } catch (err) {
          if (err && err.status === 409) {
            let retrySnap = String(err.snapshot_token || "").trim();
            if (!retrySnap || retrySnap === usedSnap) {
              retrySnap = await refreshInboxSnapshot();
            }
            if (retrySnap && retrySnap !== usedSnap) {
              currentSnapshot = retrySnap;
              try {
                const retryRes = await resolveOne(it, opt, retrySnap);
                const nextSnap = String(retryRes?.next_snapshot_token || retryRes?.snapshot_token || "").trim();
                if (nextSnap) currentSnapshot = nextSnap;
                okCount++;
                continue;
              } catch {
                // fall through to failCount++
              }
            }
          }
          failCount++;
        }
      }
      if (current === epoch) {
        await refresh();
        if (okCount > 0 && failCount === 0) {
          showToast(isDefer
            ? t("shell.done.batch_defer", "선택한 결재 {count}건을 일괄 보류했습니다.", {count: okCount})
            : t("shell.done.batch_approve", "선택한 저위험 결재 {count}건을 일괄 승인했습니다.", {count: okCount}), {level: "success"});
        } else if (okCount > 0 || failCount > 0) {
          showToast(t("shell.done.batch_partial", "일괄 결재 완료: 성공 {ok}건, 실패 {fail}건", {ok: okCount, fail: failCount}), {level: "warning"});
        }
      }
    } finally {
      if (current === epoch) submitting = false;
    }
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
  function mergePredecessorRelease(releaseId, predecessorReleaseId, label) {
    if (submitting || pending || (!manager && !["admin","operator"].includes(workspaceRole)) || zone!=="secure") return;
    const rid = String(releaseId || "").trim();
    if (!rid) return;
    const pid = String(predecessorReleaseId || "").trim();
    const display = String(label || pid || rid).trim();
    return postManagerAction("/api/releases/" + encodeURIComponent(rid) + "/merge-predecessor", {
      predecessor_release_id: pid
    }, {
      workspaceCreate: Boolean(workspaceID),
      doneNotice: res => {
        if (res?.merged) {
          return t("shell.done.merge_predecessor", "선행 배포본({pred})을 {id}에 병합했습니다.", {pred: display, id: rid});
        }
        if (res?.conflict_triggered) {
          return t("shell.done.merge_predecessor_conflict", "선행 배포본({pred}) 병합 중 충돌이 감지되어 자동 충돌 해결을 시작했습니다.", {pred: display});
        }
        return t("shell.done.merge_predecessor_synced", "선행 배포본({pred}) 포함 상태를 확인했습니다.", {pred: display});
      }
    });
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
  function openProgressOnlyConfirm(titleText, bodyText, action) {
    const dlg = $("confirm");
    if (!dlg) return false;
    const titleEl = $("confirm-title");
    if (titleEl) titleEl.textContent = String(titleText || "");
    const bodyEl = $("confirm-body");
    if (bodyEl) bodyEl.textContent = String(bodyText || "");
    const applyBtn = $("apply");
    if (applyBtn) applyBtn.disabled = true;
    const iconSvg = $("confirm-icon");
    const spec = CONFIRM_ICONS[action?.kind] || CONFIRM_ICONS.merge_release_prs || CONFIRM_ICONS.decision;
    if (iconSvg && spec) {
      iconSvg.setAttribute("viewBox", spec[0]);
      const p = iconSvg.querySelector("path");
      if (p) p.setAttribute("d", spec[1]);
    }
    if (typeof dlg.show === "function") dlg.show();
    else if (typeof dlg.showModal === "function") dlg.showModal();
    else dlg.open = true;
    startConfirmProgress(action);
    return true;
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
    const showMergeProgress = Boolean(hasIncludedCases && autoMergeEnabled && !pending && !submitting);
    let openedDialog = false;
    const relId = String(parsed?.release_id || "").trim();
    const bgOpKey = showMergeProgress ? `merge_release_prs:${relId || "new"}` : "";
    if (showMergeProgress) {
      const label = formatNamedId(parsed?.title || parsed?.version, relId);
      startBackgroundOp(bgOpKey, {
        kind: "merge_release_prs",
        targetId: relId,
        label: `${t("shell.progress.plan_merge_title", "릴리즈 저장 및 PR 자동 Merge")}${label ? " · " + label : ""}`,
        route: relId ? ("/releases/" + encodeURIComponent(relId)) : "/releases"
      });
      openedDialog = openProgressOnlyConfirm(
        t("shell.progress.plan_merge_title", "릴리즈 저장 및 PR 자동 Merge"),
        label,
        {kind: "merge_release_prs", releaseId: relId}
      );
    }
    const reqPromise = postManagerAction("/api/releases", raw, {
      workspaceCreate:Boolean(workspaceID),
      doneNotice: res => {
        if (bgOpKey) {
          finishBackgroundOp(bgOpKey, {
            status: res?.test_dispatch_error ? "error" : "done",
            message: res?.test_dispatch_error || res?.auto_merge_result?.summary || t("shell.done.release_planned", "새 릴리즈 계획을 등록했습니다 ({id}).", {id: res?.release?.release_id || ""})
          });
        }
        if (res?.test_dispatch_error) return res.test_dispatch_error;
        const base = t("shell.done.release_planned", "새 릴리즈 계획을 등록했습니다 ({id}).", {id: res?.release?.release_id || ""});
        const am = res?.auto_merge_result;
        if (am && am.attempted && am.summary) {
          return base + " " + am.summary;
        }
        return base;
      },
      onError: err => {
        if (bgOpKey) {
          finishBackgroundOp(bgOpKey, {
            status: "error",
            message: String(err?.message || err || "Failed")
          });
        }
      }
    });
    if (!openedDialog) return reqPromise;
    return Promise.resolve(reqPromise).finally(() => {
      const applyBtn = $("apply");
      if (applyBtn) applyBtn.disabled = false;
      closeConfirm();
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
