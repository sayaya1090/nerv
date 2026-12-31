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
    if (kind === "delete_project") return "/releases/stages";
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
      hasAutoMerge: Boolean(meta.hasAutoMerge),
      onRetry: typeof meta.onRetry === "function" ? meta.onRetry : null,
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
    if (result?.route !== undefined) entry.route = String(result.route || "");
    if (typeof result?.onRetry === "function") entry.onRetry = result.onRetry;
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
    renderReleasePlanProgressBanner(entries);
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

  const releasePlanDialogBackgrounded = new Set();
  let releasePlanDialogBound = false;

  function isMobileReleaseDialogViewport() {
    return typeof window !== "undefined" && Number(window.innerWidth || 0) <= 720;
  }

  function releasePlanOpInstanceKey(op) {
    return op ? `${op.opKey || ""}::${op.startedAt || 0}` : "";
  }

  function moveReleasePlanDialogToBackground(op) {
    if (!op) return;
    const instKey = releasePlanOpInstanceKey(op);
    if (instKey) releasePlanDialogBackgrounded.add(instKey);
    const dlg = $("release-plan-progress-dialog");
    if (dlg) {
      dlg.hidden = true;
      dlg.replaceChildren();
      delete dlg.dataset.opKey;
      delete dlg.dataset.status;
    }
  }

  function bindReleasePlanDialogEvents() {
    if (releasePlanDialogBound || typeof window === "undefined") return;
    releasePlanDialogBound = true;
    window.addEventListener("keydown", e => {
      if (e.key !== "Escape") return;
      const dlg = $("release-plan-progress-dialog");
      if (!dlg || dlg.hidden) return;
      const opKey = dlg.dataset.opKey || "";
      const op = opKey ? backgroundOpsMap.get(opKey) : null;
      e.preventDefault();
      if (op && op.status === "running") {
        moveReleasePlanDialogToBackground(op);
      } else if (op) {
        dismissBackgroundOp(op.opKey);
      } else {
        dlg.hidden = true;
      }
    });
    window.addEventListener("resize", () => {
      renderReleasePlanProgressBanner();
    });
  }

  function renderReleasePlanProgressDialog(op) {
    const dlg = $("release-plan-progress-dialog");
    if (!dlg) return;
    bindReleasePlanDialogEvents();
    const instKey = releasePlanOpInstanceKey(op);
    const shouldShow = Boolean(
      op &&
      isMobileReleaseDialogViewport() &&
      (op.status === "running" || op.status === "error") &&
      !releasePlanDialogBackgrounded.has(instKey)
    );
    if (!shouldShow) {
      dlg.hidden = true;
      dlg.replaceChildren();
      delete dlg.dataset.opKey;
      delete dlg.dataset.status;
      return;
    }
    const wasHidden = dlg.hidden;
    const hadFocusInside = typeof document !== "undefined" && document.activeElement && dlg.contains(document.activeElement);
    dlg.hidden = false;
    dlg.className = `release-plan-progress-dialog is-${op.status}`;
    dlg.dataset.opKey = op.opKey;
    dlg.dataset.status = op.status;
    dlg.replaceChildren();

    const card = document.createElement("div");
    card.className = "release-plan-dialog-card";

    const head = document.createElement("div");
    head.className = "release-plan-dialog-head";
    const pill = document.createElement("span");
    pill.className = `badge ${op.status === "error" ? "warn" : "active"}`;
    pill.textContent = op.status === "error"
      ? t("shell.bgOps.status.error", "실패")
      : t("shell.bgOps.status.running", "진행 중");
    head.append(pill);

    const title = document.createElement("h2");
    title.id = "release-plan-dialog-title";
    title.className = "release-plan-dialog-title";
    title.textContent = op.label;
    head.append(title);
    card.append(head);

    if (op.status === "running") {
      const prog = document.createElement("md-linear-progress");
      prog.className = "release-plan-dialog-progress";
      if (op.determinate && op.total > 0) {
        prog.value = op.current / op.total;
      } else {
        prog.setAttribute("indeterminate", "");
      }
      card.append(prog);
    }

    const msgEl = document.createElement("p");
    msgEl.id = "release-plan-dialog-msg";
    msgEl.className = "release-plan-dialog-msg";
    msgEl.setAttribute("role", op.status === "error" ? "alert" : "status");
    msgEl.setAttribute("aria-live", "polite");
    msgEl.textContent = op.message || "";
    card.append(msgEl);

    if (op.status === "running") {
      const hint = document.createElement("p");
      hint.className = "release-plan-dialog-hint";
      hint.textContent = t(
        "shell.progress.plan_bg_hint",
        "백그라운드로 전환해도 작업은 중단되지 않으며 상단 작업 현황에서 이어서 확인할 수 있습니다."
      );
      card.append(hint);
    }

    const actions = document.createElement("div");
    actions.className = "release-plan-dialog-actions";
    let primaryFocusBtn = null;
    if (op.status === "running") {
      const bgBtn = document.createElement("md-outlined-button");
      bgBtn.type = "button";
      bgBtn.id = "release-plan-dialog-bg-btn";
      bgBtn.textContent = t("shell.progress.plan_to_background", "백그라운드로 전환");
      bgBtn.onclick = () => moveReleasePlanDialogToBackground(op);
      actions.append(bgBtn);
      primaryFocusBtn = bgBtn;
    } else if (op.status === "error") {
      const editBtn = document.createElement("md-outlined-button");
      editBtn.type = "button";
      editBtn.id = "release-plan-dialog-edit-btn";
      editBtn.textContent = t("shell.progress.plan_edit_draft", "입력값 수정");
      editBtn.onclick = () => {
        dismissBackgroundOp(op.opKey);
        go("/releases/new");
      };
      actions.append(editBtn);
      if (typeof op.onRetry === "function") {
        const retryBtn = document.createElement("md-filled-tonal-button");
        retryBtn.type = "button";
        retryBtn.id = "release-plan-dialog-retry-btn";
        retryBtn.textContent = t("shell.progress.plan_retry", "다시 시도");
        retryBtn.onclick = () => op.onRetry();
        actions.append(retryBtn);
        primaryFocusBtn = retryBtn;
      }
      const closeBtn = document.createElement("md-text-button");
      closeBtn.type = "button";
      closeBtn.id = "release-plan-dialog-close-btn";
      closeBtn.textContent = t("shell.progress.plan_dismiss", "닫기");
      closeBtn.onclick = () => dismissBackgroundOp(op.opKey);
      actions.append(closeBtn);
      if (!primaryFocusBtn) primaryFocusBtn = closeBtn;
    }
    card.append(actions);
    dlg.append(card);

    if ((wasHidden || hadFocusInside) && primaryFocusBtn && typeof primaryFocusBtn.focus === "function") {
      requestAnimationFrame(() => {
        if (!dlg.hidden && primaryFocusBtn.isConnected) {
          try { primaryFocusBtn.focus(); } catch { /* ignore */ }
        }
      });
    }
  }

  function renderReleasePlanProgressBanner(entries) {
    const banner = $("release-plan-progress-banner");
    const planOps = (entries || Array.from(backgroundOpsMap.values())).filter(e => e && String(e.opKey || "").startsWith("plan_release:"));
    if (!planOps.length) {
      renderReleasePlanProgressDialog(null);
      if (!banner) return;
      banner.hidden = true;
      banner.replaceChildren();
      delete banner.dataset.opKey;
      if (typeof syncGlobalTurnbar === "function") syncGlobalTurnbar();
      return;
    }
    const op = planOps.find(e => e.status === "running")
      || planOps.slice().sort((a, b) => (b.finishedAt || b.startedAt) - (a.finishedAt || a.startedAt))[0];
    renderReleasePlanProgressDialog(op);
    if (!banner) return;
    banner.hidden = false;
    banner.className = `release-plan-progress-banner is-${op.status}`;
    banner.dataset.opKey = op.opKey;
    banner.replaceChildren();

    const head = document.createElement("div");
    head.className = "release-plan-progress-head";
    const pill = document.createElement("span");
    pill.className = `badge ${op.status === "error" ? "warn" : (op.status === "done" ? "done" : "active")}`;
    pill.textContent = op.status === "error"
      ? t("shell.bgOps.status.error", "실패")
      : (op.status === "done" ? t("shell.bgOps.status.done", "완료") : t("shell.bgOps.status.running", "진행 중"));
    head.append(pill);

    const title = document.createElement("strong");
    title.className = "release-plan-progress-title";
    title.textContent = op.label;
    head.append(title);

    const actions = document.createElement("div");
    actions.className = "release-plan-progress-actions";
    if (op.status === "done" && op.route) {
      const viewBtn = document.createElement("md-text-button");
      viewBtn.type = "button";
      viewBtn.id = "release-plan-view-created-btn";
      viewBtn.textContent = t("shell.progress.plan_view_created", "생성된 계획 보기");
      viewBtn.onclick = () => {
        dismissBackgroundOp(op.opKey);
        go(op.route);
      };
      actions.append(viewBtn);
    }
    if (op.status === "error") {
      const editBtn = document.createElement("md-outlined-button");
      editBtn.type = "button";
      editBtn.id = "release-plan-edit-draft-btn";
      editBtn.textContent = t("shell.progress.plan_edit_draft", "입력값 수정");
      editBtn.onclick = () => go("/releases/new");
      actions.append(editBtn);
      if (typeof op.onRetry === "function") {
        const retryBtn = document.createElement("md-filled-tonal-button");
        retryBtn.type = "button";
        retryBtn.id = "release-plan-retry-btn";
        retryBtn.textContent = t("shell.progress.plan_retry", "다시 시도");
        retryBtn.onclick = () => op.onRetry();
        actions.append(retryBtn);
      }
    }
    if (op.status !== "running") {
      const closeBtn = document.createElement("md-text-button");
      closeBtn.type = "button";
      closeBtn.id = "release-plan-dismiss-btn";
      closeBtn.textContent = t("shell.progress.plan_dismiss", "닫기");
      closeBtn.onclick = () => dismissBackgroundOp(op.opKey);
      actions.append(closeBtn);
    }
    if (actions.childNodes.length > 0) head.append(actions);
    banner.append(head);

    if (op.status === "running") {
      const prog = document.createElement("md-linear-progress");
      if (op.determinate && op.total > 0) {
        prog.value = op.current / op.total;
      } else {
        prog.setAttribute("indeterminate", "");
      }
      banner.append(prog);
    }
    if (op.message) {
      const msgEl = document.createElement("p");
      msgEl.className = "release-plan-progress-msg";
      msgEl.textContent = op.message;
      banner.append(msgEl);
    }
    if (typeof syncGlobalTurnbar === "function") syncGlobalTurnbar();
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
        let nextMsg = msg.label || op.message;
        if (msg.kind === "merge_release_prs" && op.hasAutoMerge && typeof msg.total === "number" && msg.total > 0) {
          nextMsg = t("shell.progress.plan_phase_merge", "2/2 단계 · PR 자동 병합 중 ({cur}/{total}) · {detail}", {
            cur: Math.max(0, Math.min(msg.total, Number(msg.current) || 0)),
            total: msg.total,
            detail: msg.label || ""
          });
        }
        updateBackgroundOp(k, {
          current: msg.current,
          total: msg.total,
          message: nextMsg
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
    if (typeof syncGlobalTurnbar === "function") syncGlobalTurnbar();
  }
  function startConfirmProgress(action) {
    stopConfirmProgress();
    const wrap = $("confirm-progress-wrap");
    const cancelBtn = $("cancel");
    const applyLabel = $("apply-label") || $("apply");
    if (cancelBtn) cancelBtn.disabled = true;
    if (wrap) wrap.hidden = false;
    if (typeof syncGlobalTurnbar === "function") syncGlobalTurnbar();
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
    if (typeof workspacePackages !== "undefined") workspacePackages.clear();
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
    if (typeof syncDocumentTitle === "function") syncDocumentTitle({signedOut: true});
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

