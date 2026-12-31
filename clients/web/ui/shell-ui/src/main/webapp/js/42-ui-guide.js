  // --- RxJS Guide Command & Cancellation Pipeline (CASE-NERV-704) ---
  const guideHasRx = typeof rx !== "undefined" && rx && typeof rx.Subject === "function";
  const guideCommand$ = guideHasRx ? new rx.Subject() : null;
  const cancelGuide$ = guideHasRx ? new rx.Subject() : null;
  let activeGuideRun = null;

  function buildGuideCancel$(abort$) {
    if (!guideHasRx) return null;
    if (cancelGuide$ && abort$ && typeof rx.merge === "function") {
      return rx.merge(cancelGuide$, abort$);
    }
    return abort$ || cancelGuide$ || null;
  }

  function cancelActiveGuide(reason = "cancel") {
    if (typeof dockGuideSeq !== "undefined") dockGuideSeq++;
    activeGuideRun = null;
    if (typeof hideGuideOverlay === "function") hideGuideOverlay();
    if (cancelGuide$) cancelGuide$.next(reason);
  }

  function guideDelay(ms, abort$ = null) {
    const delayMs = Math.max(0, Number(ms) || 0);
    if (guideHasRx && typeof rx.timer === "function") {
      const cancelObs = buildGuideCancel$(abort$);
      return new Promise(resolve => {
        let completed = false;
        const obs = cancelObs
          ? rx.timer(delayMs).pipe(rx.takeUntil(cancelObs))
          : rx.timer(delayMs);
        obs.subscribe({
          next: () => { completed = true; },
          complete: () => resolve(completed),
          error: () => resolve(false)
        });
      });
    }
    return new Promise(resolve => setTimeout(() => resolve(true), delayMs));
  }

  function guideAfterFrame(ms, abort$ = null) {
    if (typeof requestAnimationFrame === "function") {
      return new Promise(resolve => {
        requestAnimationFrame(() => {
          guideDelay(ms, abort$).then(resolve);
        });
      });
    }
    return guideDelay(ms, abort$);
  }

  function guideRacePromise(promise, timeoutMs, abort$ = null) {
    const wrapped = Promise.resolve(promise).then(() => true, () => false);
    if (guideHasRx && typeof rx.race === "function" && typeof rx.from === "function" && typeof rx.timer === "function") {
      const cancelObs = buildGuideCancel$(abort$);
      const raced = rx.race(rx.from(wrapped), rx.timer(timeoutMs)).pipe(rx.take(1));
      const obs = cancelObs ? raced.pipe(rx.takeUntil(cancelObs)) : raced;
      return new Promise(resolve => {
        let settled = false;
        obs.subscribe({
          next: value => { settled = value === true; },
          complete: () => resolve(settled),
          error: () => resolve(false)
        });
      });
    }
    return Promise.race([wrapped, guideDelay(timeoutMs, abort$).then(() => false)]);
  }

  function guideWaitDockClose(drawer, timeoutMs, abort$ = null) {
    const waitMs = Math.max(0, Number(timeoutMs) || 0);
    if (guideHasRx && drawer && typeof rx.race === "function" && typeof rx.fromEvent === "function" && typeof rx.timer === "function") {
      const cancelObs = buildGuideCancel$(abort$);
      const raced = rx.race(rx.fromEvent(drawer, "transitionend"), rx.timer(waitMs)).pipe(rx.take(1));
      const obs = cancelObs ? raced.pipe(rx.takeUntil(cancelObs)) : raced;
      return new Promise(resolve => {
        let settled = false;
        obs.subscribe({
          next: () => { settled = true; },
          complete: () => resolve(settled),
          error: () => resolve(false)
        });
      });
    }
    return guideDelay(waitMs, abort$);
  }

  function guidePollUntil(checkFn, timeoutMs = 5000, intervalMs = 100, abort$ = null) {
    if (guideHasRx && typeof rx.timer === "function") {
      const cancelObs = buildGuideCancel$(abort$);
      const timeoutObs = rx.timer(Math.max(0, Number(timeoutMs) || 0));
      const stopObs = cancelObs && typeof rx.merge === "function"
        ? rx.merge(timeoutObs, cancelObs)
        : timeoutObs;
      return new Promise(resolve => {
        let found = null;
        rx.timer(0, Math.max(10, Number(intervalMs) || 100))
          .pipe(
            rx.map(() => checkFn()),
            rx.filter(Boolean),
            rx.take(1),
            rx.takeUntil(stopObs)
          )
          .subscribe({
            next: val => { found = val; },
            complete: () => resolve(found),
            error: () => resolve(null)
          });
      });
    }
    return (async () => {
      const start = Date.now();
      while (Date.now() - start < timeoutMs) {
        const res = checkFn();
        if (res) return res;
        await guideDelay(intervalMs, abort$);
      }
      return checkFn() || null;
    })();
  }

  function guidePulseClass(el, className, durationMs) {
    if (!el || !el.classList) return;
    el.classList.remove(className);
    void el.offsetWidth;
    el.classList.add(className);
    if (guideHasRx && typeof rx.timer === "function") {
      const obs = cancelGuide$
        ? rx.timer(durationMs).pipe(rx.takeUntil(cancelGuide$))
        : rx.timer(durationMs);
      obs.subscribe({
        next: () => el.classList.remove(className),
        complete: () => el.classList.remove(className)
      });
    } else {
      setTimeout(() => el.classList.remove(className), durationMs);
    }
  }

  function runGuidePayload$(payload) {
    return new rx.Observable(observer => {
      const runAbort$ = new rx.Subject();
      let disposed = false;
      const runState = {
        anchor: String(payload.anchor || ""),
        pendingBatches: [],
        abort$: runAbort$
      };
      activeGuideRun = runState;

      const task = payload.kind === "help-tour"
        ? executeScreenHelpTour(payload.resolved || [], runAbort$)
        : (async () => {
            await executeDockUICommands(payload.commands || [], runAbort$, runState);
            while (!disposed && runState.pendingBatches.length > 0) {
              const nextBatch = runState.pendingBatches.shift();
              if (Array.isArray(nextBatch) && nextBatch.length > 0) {
                await executeDockUICommands(nextBatch, runAbort$, runState);
              }
            }
          })();

      Promise.resolve(task).then(
        () => {
          if (activeGuideRun === runState) activeGuideRun = null;
          if (!disposed) {
            observer.next(true);
            observer.complete();
          }
        },
        err => {
          if (activeGuideRun === runState) activeGuideRun = null;
          if (!disposed) observer.error(err);
        }
      );

      return () => {
        disposed = true;
        if (activeGuideRun === runState) activeGuideRun = null;
        runAbort$.next("teardown");
        runAbort$.complete();
        if (typeof hideGuideOverlay === "function") hideGuideOverlay();
        for (const batch of runState.pendingBatches) for (const cmd of batch) finishGuide(cmd,"cancelled");
        if (typeof dockGuideExecuting !== "undefined") dockGuideExecuting = false;
        screenHelpTourRunning = false;
      };
    });
  }

  if (guideCommand$ && cancelGuide$ && typeof rx.switchMap === "function") {
    guideCommand$
      .pipe(
        rx.switchMap(payload =>
          rx.defer(() => runGuidePayload$(payload)).pipe(
            rx.takeUntil(cancelGuide$),
            rx.catchError(() => rx.EMPTY)
          )
        )
      )
      .subscribe();
  }

  function dispatchGuideCommand(commands, opts = {}) {
    if (!Array.isArray(commands) || commands.length === 0) return false;
    const anchor = String(opts.anchor || "");
    if (opts.sameTurnBatch && activeGuideRun && anchor && activeGuideRun.anchor === anchor) {
      activeGuideRun.pendingBatches.push(commands);
      return true;
    }
    if (guideCommand$) {
      guideCommand$.next({ kind: "commands", commands, anchor });
      return true;
    }
    executeDockUICommands(commands);
    return true;
  }

  if (typeof window !== "undefined") {
    window.__nervGuideRx = {
      command$: guideCommand$,
      cancel$: cancelGuide$,
      cancel: cancelActiveGuide,
      dispatch: dispatchGuideCommand,
      waitForElement: waitForGuideTarget,
      delay: guideDelay,
      isRunning: () => Boolean(
        (typeof dockGuideExecuting !== "undefined" && dockGuideExecuting) ||
        screenHelpTourRunning
      )
    };
  }

  let guideOverlaySession = null;

  function guidePrefersReducedMotion() {
    return typeof window !== "undefined" &&
      typeof window.matchMedia === "function" &&
      window.matchMedia("(prefers-reduced-motion: reduce)").matches;
  }

  function destroyGuideOverlaySession() {
    if (!guideOverlaySession) return;
    const prev = guideOverlaySession;
    guideOverlaySession = null;
    if (prev.root && prev.root.isConnected) prev.root.remove();
  }

  function showGuideOverlay(el, opts = {}) {
    const canReuseSession = Boolean(
      guideOverlaySession &&
      guideOverlaySession.root?.isConnected &&
      guideOverlaySession.hole?.isConnected &&
      guideOverlaySession.card?.isConnected
    );
    if (canReuseSession) {
      if (typeof guideOverlaySession.detachStep === "function") {
        guideOverlaySession.detachStep("next");
      }
    } else {
      hideGuideOverlay();
    }
    const target = revealAndCheckVisible(el);
    if (!target) {
      destroyGuideOverlaySession();
      return Promise.resolve("next");
    }
    const style = opts.style || "coachmark";
    const initRect = target.getBoundingClientRect();
    const scrollBlock = initRect.height > window.innerHeight * 0.7 ? "start" : "center";
    target.scrollIntoView({behavior: "auto", block: scrollBlock, inline: "nearest"});
    if (style === "pulse") {
      destroyGuideOverlaySession();
      guidePulseClass(target, "dock-highlight", 2400);
      return Promise.resolve("next");
    }

    return new Promise(resolve => {
      let settled = false;
      const finish = outcome => {
        if (settled) return;
        settled = true;
        resolve(outcome);
      };

      const stepTotal = Number(opts.stepTotal || 1);
      const stepIndex = Number(opts.stepIndex || 1);
      const isSeq = stepTotal > 1;
      const isLast = stepIndex >= stepTotal;
      const reducedMotion = guidePrefersReducedMotion();

      let root;
      let hole;
      let card;
      const reused = Boolean(canReuseSession && guideOverlaySession);
      if (reused) {
        root = guideOverlaySession.root;
        hole = guideOverlaySession.hole;
        card = guideOverlaySession.card;
        root.className = `guide-overlay-root style-${style}`;
        hole.classList.remove("is-initial");
        hole.style.transition = reducedMotion ? "none" : "";
        card.className = opts.overview ? "guide-coachmark is-overview" : "guide-coachmark";
        if (!reducedMotion) card.classList.add("is-repositioned");
        else card.style.transition = "none";
        card.replaceChildren();
      } else {
        root = document.createElement("div");
        root.className = `guide-overlay-root style-${style}`;
        root.setAttribute("role", "dialog");

        hole = document.createElement("div");
        hole.className = "guide-spotlight-hole is-initial";
        if (reducedMotion) hole.style.transition = "none";
        root.append(hole);

        card = document.createElement("div");
        card.className = opts.overview ? "guide-coachmark is-overview" : "guide-coachmark";
        if (reducedMotion) card.style.transition = "none";
        root.append(card);
      }
      root.setAttribute("aria-label", isSeq ? t("shell.guide.ariaStep", "에이전트 화면 안내 ({step}/{total}단계)", {step: stepIndex, total: stepTotal}) : t("shell.guide.aria", "에이전트 화면 안내"));

      let disposed = false;
      let rafId = 0;
      let initRafId = 0;
      let detachStep = () => {};

      const advanceStep = () => {
        if (isSeq && !isLast) {
          detachStep("next");
          finish("next");
        } else {
          finish("next");
          hideGuideOverlay();
        }
      };

      const retreatStep = () => {
        if (isSeq && stepIndex > 1) {
          detachStep("prev");
          finish("prev");
        }
      };

      if (isSeq) {
        const stepBadge = document.createElement("div");
        stepBadge.className = "guide-coachmark-step";
        stepBadge.textContent = t("shell.guide.stepBadge", "단계 {step} / {total}", {step: stepIndex, total: stepTotal});
        card.append(stepBadge);
      }
      const msgEl = document.createElement("div");
      msgEl.className = "guide-coachmark-msg";
      msgEl.textContent = opts.message || opts.description || t("shell.guide.defaultMsg", "여기를 확인해 주세요.");

      const actions = document.createElement("div");
      actions.className = "guide-coachmark-actions";
      if (isSeq && !isLast) {
        const skipBtn = document.createElement("button");
        skipBtn.type = "button";
        skipBtn.className = "guide-coachmark-skip";
        skipBtn.textContent = t("shell.guide.skip", "건너뛰기");
        skipBtn.onclick = () => { finish("cancel"); hideGuideOverlay(); };
        actions.append(skipBtn);
      }
      if (isSeq && opts.allowPrev && stepIndex > 1) {
        const prevBtn = document.createElement("button");
        prevBtn.type = "button";
        prevBtn.className = "guide-coachmark-prev";
        prevBtn.textContent = t("shell.guide.prev", "← 이전");
        prevBtn.onclick = retreatStep;
        actions.append(prevBtn);
      }
      const closeBtn = document.createElement("button");
      closeBtn.type = "button";
      closeBtn.className = "guide-coachmark-close";
      closeBtn.textContent = isSeq ? (isLast ? t("shell.guide.done", "완료") : t("shell.guide.next", "다음 →")) : t("shell.guide.ok", "확인");
      closeBtn.onclick = advanceStep;
      actions.append(closeBtn);
      card.append(msgEl, actions);

      const positionAll = () => {
        if (disposed) return;
        if (!target.isConnected) {
          finish("next");
          hideGuideOverlay();
          return;
        }
        const r = target.getBoundingClientRect();
        if (r.width <= 0 || r.height <= 0) {
          finish("next");
          hideGuideOverlay();
          return;
        }
        const pad = 6;
        const vw = window.innerWidth;
        const vh = window.innerHeight;
        const visLeft = Math.max(4, r.left - pad);
        const visTop = Math.max(4, r.top - pad);
        const visRight = Math.min(vw - 4, r.right + pad);
        const visBottom = Math.min(vh - 4, r.bottom + pad);
        const leftHole = Math.min(vw - 28, visLeft);
        const topHole = Math.min(vh - 28, visTop);
        const holeW = Math.max(24, visRight - leftHole);
        const holeH = Math.max(24, visBottom - topHole);
        hole.style.left = `${leftHole}px`;
        hole.style.top = `${topHole}px`;
        hole.style.width = `${holeW}px`;
        hole.style.height = `${holeH}px`;
        if (typeof getComputedStyle === "function") {
          const targetRadius = getComputedStyle(target).borderRadius;
          if (targetRadius && targetRadius !== "0px") hole.style.borderRadius = targetRadius;
          else hole.style.borderRadius = "";
        }

        const margin = 12;
        const gap = 12;
        const clamp = (v, lo, hi) => Math.min(Math.max(v, lo), Math.max(lo, hi));
        const maxCardW = opts.overview ? 400 : 340;
        const cardW = Math.min(maxCardW, vw - margin * 2);
        card.style.width = `${cardW}px`;
        card.style.maxHeight = `${Math.max(180, vh - margin * 2)}px`;
        card.style.transform = "none";
        const cardH = Math.min(card.offsetHeight || 180, vh - margin * 2);

        const spansViewport = Boolean(opts.overview) || (r.width > vw * 0.65 && r.height > vh * 0.55);
        const fitsBottom = !spansViewport && r.bottom + gap + cardH <= vh - margin;
        const fitsTop = !spansViewport && r.top - gap - cardH >= margin;
        const fitsRight = !spansViewport && r.right + gap + cardW <= vw - margin;
        const fitsLeft = !spansViewport && r.left - gap - cardW >= margin;

        let cardLeft = clamp(r.left, margin, vw - cardW - margin);
        let cardTop;
        if (spansViewport) {
          // Full-section overview or tall container: pin safely inside the visible viewport
          // (centered top-safe on mobile, top-right inside target on desktop).
          cardLeft = vw <= 640
            ? clamp((vw - cardW) / 2, margin, vw - cardW - margin)
            : clamp(Math.min(r.right, vw) - cardW - gap, margin, vw - cardW - margin);
          cardTop = clamp(Math.max(r.top, margin) + gap, margin, vh - cardH - margin);
        } else if (opts.position === "top" && fitsTop) {
          cardTop = r.top - gap - cardH;
        } else if (opts.position === "bottom" && fitsBottom) {
          cardTop = r.bottom + gap;
        } else if (opts.position !== "top" && fitsBottom) {
          cardTop = r.bottom + gap;
        } else if (opts.position !== "bottom" && fitsTop) {
          cardTop = r.top - gap - cardH;
        } else if (fitsRight) {
          cardLeft = r.right + gap;
          cardTop = clamp(Math.max(r.top, margin), margin, vh - cardH - margin);
        } else if (fitsLeft) {
          cardLeft = r.left - gap - cardW;
          cardTop = clamp(Math.max(r.top, margin), margin, vh - cardH - margin);
        } else {
          cardLeft = clamp(Math.min(r.right, vw) - cardW - gap, margin, vw - cardW - margin);
          cardTop = clamp(Math.max(r.top, 0) + gap, margin, vh - cardH - margin);
        }
        card.style.left = `${Math.round(clamp(cardLeft, margin, vw - cardW - margin))}px`;
        card.style.top = `${Math.round(clamp(cardTop, margin, vh - cardH - margin))}px`;
      };

      const onKey = e => {
        if (e.key === "Escape") { finish("cancel"); hideGuideOverlay(); }
        else if (e.key === "Enter" && isSeq) { e.preventDefault(); advanceStep(); }
      };
      const onOutside = e => { if (e.target === root) { finish("cancel"); hideGuideOverlay(); } };
      if (!reused) {
        document.body.append(root);
        positionAll();
        void hole.offsetWidth;
        if (!reducedMotion) {
          initRafId = requestAnimationFrame(() => {
            if (!disposed) hole.classList.remove("is-initial");
          });
        }
      } else {
        positionAll();
      }

      // Track layout settling for 1.5s after route transition or scroll
      const settleUntil = Date.now() + 1500;
      const tick = () => {
        if (disposed) return;
        positionAll();
        if (Date.now() < settleUntil) {
          rafId = requestAnimationFrame(tick);
        }
      };
      rafId = requestAnimationFrame(tick);

      const ro = typeof ResizeObserver !== "undefined" ? new ResizeObserver(positionAll) : null;
      if (ro) ro.observe(target);
      const moRoot = $("nerv-view") || document.body;
      const mo = typeof MutationObserver !== "undefined" ? new MutationObserver(positionAll) : null;
      if (mo) mo.observe(moRoot, {childList: true, subtree: true, attributes: true, attributeFilter: ["hidden", "style", "class"]});
      const overlaySub = guideHasRx && typeof rx.Subscription === "function" ? new rx.Subscription() : null;
      if (overlaySub && typeof rx.fromEvent === "function") {
        overlaySub.add(rx.fromEvent(window, "resize").subscribe(positionAll));
        overlaySub.add(rx.fromEvent(document, "keydown").subscribe(onKey));
        overlaySub.add(rx.fromEvent(root, "click").subscribe(onOutside));
        const cancelObs = buildGuideCancel$(opts.abort$);
        if (cancelObs) {
          overlaySub.add(cancelObs.subscribe(() => {
            finish("cancel");
            hideGuideOverlay();
          }));
        }
      } else {
        window.addEventListener("resize", positionAll);
        document.addEventListener("keydown", onKey);
        root.addEventListener("click", onOutside);
      }
      window.addEventListener("scroll", positionAll, true);

      detachStep = (outcome = "cancel") => {
        if (disposed) return;
        disposed = true;
        if (rafId) cancelAnimationFrame(rafId);
        if (initRafId) cancelAnimationFrame(initRafId);
        if (ro) ro.disconnect();
        if (mo) mo.disconnect();
        if (overlaySub) {
          overlaySub.unsubscribe();
        } else {
          window.removeEventListener("resize", positionAll);
          document.removeEventListener("keydown", onKey);
          root.removeEventListener("click", onOutside);
        }
        window.removeEventListener("scroll", positionAll, true);
        finish(outcome);
      };

      guideOverlaySession = { root, hole, card, detachStep };

      activeGuideCleanup = () => {
        detachStep("cancel");
        destroyGuideOverlaySession();
      };
    });
  }

  async function waitForGuideTarget(selector, targetId, timeoutMs = 5000, abort$ = null) {
    const found = await guidePollUntil(() => {
      if (navInFlight) return null;
      return resolveGuideTarget(selector, targetId);
    }, timeoutMs, 100, abort$);
    if (found) return found;
    return navInFlight ? null : resolveGuideTarget(selector, targetId);
  }

  const SENSITIVE_FILL_VALUE_PATTERNS = [
    /nerv_(?:sec|open|tok|key)_[A-Za-z0-9._-]{8,}/,
    /gh[pousr]_[A-Za-z0-9_]{16,}/,
    /github_pat_[A-Za-z0-9_]{20,}/,
    /glpat-[A-Za-z0-9_-]{16,}/,
    /sk-(?:proj-|live-|test-)?[A-Za-z0-9_-]{20,}/,
    /AIza[0-9A-Za-z_-]{30,}/,
    /-----BEGIN [A-Z0-9 ]*PRIVATE KEY-----/,
    /\b(?:bearer|basic)\s+[A-Za-z0-9._~+/=-]{16,}/i
  ];

  function isSensitiveFillTarget(el, selector = "") {
    const pattern = /password|passwd|secret|credential|api-key|apikey|private-key|private_key|token|bearer|cookie|authorization/i;
    if (pattern.test(selector)) return true;
    if (!el) return false;
    const typeAttr = String(el.type || el.getAttribute?.("type") || "").toLowerCase();
    if (typeAttr === "password") return true;
    const idName = `${el.id || ""} ${el.name || ""} ${el.getAttribute?.("autocomplete") || ""}`;
    return pattern.test(idName);
  }

  function isSensitiveFillValue(rawVal) {
    const val = rawVal == null ? "" : String(rawVal);
    if (!val) return false;
    return SENSITIVE_FILL_VALUE_PATTERNS.some(pat => pat.test(val));
  }

  function isSafeInternalGuidePath(rawPath) {
    const p = String(rawPath || "").trim();
    return p.startsWith("/") && !p.startsWith("//") && !p.includes("\\") && !p.includes("..") && !p.includes("://");
  }

  function sanitizeReplayUICommands(commands) {
    if (!Array.isArray(commands) || commands.length === 0) return [];
    const safe = [];
    let hasActionable = false;
    for (const orig of commands) {
      if (!orig || typeof orig !== "object") continue;
      const type = String(orig.type || "").trim().toLowerCase();
      if (!["navigate", "fill", "highlight", "attention", "scroll"].includes(type)) continue;
      const cmd = {...orig, type};
      delete cmd.command_id;
      if (cmd.path && !isSafeInternalGuidePath(cmd.path)) continue;
      if (type === "navigate") {
        if (!isSafeInternalGuidePath(cmd.path)) continue;
        safe.push(cmd);
        continue;
      }
      if (type === "fill") {
        if (orig.fields && typeof orig.fields === "object" && Object.keys(orig.fields).length > 0) {
          const cleanFields = {};
          for (const [k, v] of Object.entries(orig.fields)) {
            const sel = normalizeGuideSelector(k);
            if (!sel || isSensitiveFillTarget(null, sel) || isSensitiveFillValue(v)) continue;
            cleanFields[sel] = v;
          }
          const keys = Object.keys(cleanFields).sort();
          if (keys.length === 0) continue;
          cmd.fields = cleanFields;
          cmd.field_order = keys;
          delete cmd.value;
          safe.push(cmd);
          hasActionable = true;
        } else {
          const sel = normalizeGuideSelector(orig.selector || "");
          if (!sel || isSensitiveFillTarget(null, sel) || isSensitiveFillValue(orig.value)) continue;
          cmd.selector = sel;
          delete cmd.fields;
          delete cmd.field_order;
          safe.push(cmd);
          hasActionable = true;
        }
        continue;
      }
      if (!cmd.selector && !cmd.target_id) continue;
      safe.push(cmd);
      hasActionable = true;
    }
    return hasActionable ? safe : [];
  }

  function extractGuideEntityScope(rawPath) {
    const clean = normalizeGuideNavPath(rawPath || "").split("?")[0].split("#")[0];
    let m = clean.match(/^\/companions\/([^/]+)(?:\/edit)?$/);
    if (m && m[1] !== "new") return {kind: "companion", id: safeDecodeURIComponent(m[1])};
    m = clean.match(/^\/releases\/stages\/([^/]+)$/);
    if (m && m[1] !== "new") return {kind: "stage", id: safeDecodeURIComponent(m[1])};
    m = clean.match(/^\/releases\/([^/]+)$/);
    if (m && m[1] !== "new" && m[1] !== "stages") return {kind: "release", id: safeDecodeURIComponent(m[1])};
    m = clean.match(/^\/(?:work\/)?cases\/([^/]+)$/);
    if (m && m[1] !== "new") return {kind: "case", id: safeDecodeURIComponent(m[1])};
    return null;
  }

  function validateReplayTarget(commands, msg) {
    if (msg?.zone && String(msg.zone) !== String(zone || "")) return "zone";
    if (msg?.workspaceId && String(msg.workspaceId) !== String(workspaceID || "")) return "workspace";
    if (msg?.seatId && dockSeatId && String(msg.seatId) !== String(dockSeatId)) return "targetChanged";
    const hasFill = commands.some(c => c && c.type === "fill");
    const hasExplicitNav = commands.some(c => c && ((c.type === "navigate" && c.path) || (c.action_id && c.path)));
    if (hasFill && !hasExplicitNav && $("nerv-view")?.dataset?.guideEdit === "false") {
      return "permission";
    }
    const curPath = normalizeGuideNavPath(appPath());
    const curEntity = extractGuideEntityScope(curPath);
    const expectedEntities = [];
    for (const c of commands) {
      if (!c) continue;
      if (c.path) {
        const ent = extractGuideEntityScope(c.path);
        if (ent) expectedEntities.push(ent);
      }
      if (c.target_id && c.type === "fill") {
        const keys = c.field_order || Object.keys(c.fields || {});
        const firstSel = keys[0] || c.selector || "";
        if (firstSel.includes(".seat-switch-") || /data-seat-(?:card|editor)/.test(firstSel) || String(c.action_id || "").startsWith("companion.")) {
          expectedEntities.push({kind: "companion", id: String(c.target_id)});
        }
      }
    }
    if (curEntity && expectedEntities.length > 0) {
      const sameKind = expectedEntities.filter(e => e.kind === curEntity.kind);
      if (sameKind.length > 0 && !sameKind.some(e => e.id === curEntity.id)) {
        return "targetChanged";
      }
    }
    if (hasFill && !hasExplicitNav && expectedEntities.length === 0 && msg?.replayContextPath) {
      const originPath = normalizeGuideNavPath(msg.replayContextPath);
      if (originPath && originPath !== curPath) {
        return "targetChanged";
      }
    }
    return "";
  }

  async function replayDockUICommands(commands, msg = null, triggerBtn = null) {
    if (dockGuideExecuting) return false;
    const safeCmds = sanitizeReplayUICommands(commands);
    if (!safeCmds.length) {
      showToast(t("guide.replayBlocked.sensitive", "민감정보 또는 안전하지 않은 입력은 다시 적용할 수 없습니다."));
      return false;
    }
    const blockReason = validateReplayTarget(safeCmds, msg);
    if (blockReason) {
      const msgByReason = {
        zone: t("guide.replayBlocked.zone", "현재 구역이 답변 당시와 달라 다시 적용할 수 없습니다."),
        workspace: t("guide.replayBlocked.workspace", "현재 워크스페이스가 답변 당시와 달라 다시 적용할 수 없습니다."),
        permission: t("guide.replayBlocked.permission", "현재 권한으로는 입력값을 다시 채울 수 없습니다."),
        targetChanged: t("guide.replayBlocked.targetChanged", "현재 화면이나 대상이 변경되어 입력을 적용하지 않았습니다.")
      };
      showToast(msgByReason[blockReason] || t("guide.replayBlocked.targetChanged", "현재 화면이나 대상이 변경되어 입력을 적용하지 않았습니다."));
      return false;
    }
    if (triggerBtn) {
      triggerBtn.disabled = true;
      triggerBtn.setAttribute("aria-busy", "true");
    }
    try {
      await executeDockUICommands(safeCmds, null, {manualReplay: true});
      return true;
    } finally {
      if (triggerBtn) {
        triggerBtn.disabled = false;
        triggerBtn.removeAttribute("aria-busy");
      }
    }
  }

  async function prepareFillContext(selector, abort$ = null) {
    if (!selector) return;
    // Automatically prepare provisioning wizard step & auto-select fork module when filling #prov-* fields
    if (/^#prov-/.test(selector)) {
      if (!$("nerv-provision-overlay") && (appPath() === "/workspaces/new" || appPath() === "/setup")) {
        if (typeof syncProvisionRoute === "function") syncProvisionRoute(appPath());
        if (!(await guideDelay(80, abort$))) return;
      }
      if (window.__nervProvisionBridge && typeof window.__nervProvisionBridge.prepareForSelector === "function") {
        window.__nervProvisionBridge.prepareForSelector(selector);
        if (!(await guideAfterFrame(40, abort$))) return;
      }
    }
    // Automatically prepare the dedicated stage/release form route when filling #proj-*, milestone card, or #new-rel-* fields.
    // CASE-NERV-846: never overwrite an existing stage edit route (/releases/stages/<id>) with /releases/stages/new.
    const isProjField = /^#proj-/.test(selector) || /\[data-milestone-id=/.test(selector) || /\[data-ms-field=/.test(selector);
    if (isProjField && appPath().startsWith("/releases")) {
      const onStageFormRoute = /^\/releases\/stages\/[^/?#]+/.test(appPath());
      if (onStageFormRoute) {
        if (!$("proj-form")) {
          await guidePollUntil(() => Boolean($("proj-form")), 5000, 80, abort$);
        }
        const adv = $("proj-advanced");
        if (adv && !adv.open && (/\[data-milestone-id=|\[data-ms-field=|#proj-(branch|env|ci|planner|ms-|milestones|strategy|canary|gitops)/.test(selector))) {
          adv.open = true;
        }
      } else if (!$("proj-form")) {
        if (!(await guideRacePromise(go("/releases/stages/new",{guide:true}), 5000, abort$))) return;
        if (!(await guideDelay(120, abort$))) return;
      }
    }
    if (/^#new-rel-/.test(selector) && appPath().startsWith("/releases") && !$("submit-new-release")) {
      if (!(await guideRacePromise(go("/releases/new",{guide:true}), 5000, abort$))) return;
      if (!(await guideDelay(120, abort$))) return;
    }
    // Wait for async workspace/user chip sets and workspace-role selects on /settings to finish hydrating before filling
    if (/^#(workspace-|seat-owners|user-workspaces)/.test(selector) && appPath() === "/settings") {
      await guidePollUntil(() => {
        const seatsBox = $("workspace-seats");
        const reposBox = $("workspace-repos");
        const userWsBox = $("user-workspaces");
        return Boolean(
          (seatsBox && seatsBox.querySelector("md-filter-chip, .panel-sub")) ||
          (reposBox && reposBox.querySelector("md-filter-chip, .panel-sub")) ||
          (userWsBox && userWsBox.querySelector("md-outlined-select[data-workspace], select[data-workspace]"))
        );
      }, 2500, 100, abort$);
    }
  }

  function fillFieldPriority(selector) {
    const s = String(selector || "").toLowerCase();
    if (/archetype|provider|delegate|seat-switch-delegate|judge-delegate|new-seat-route|user-role|project|proj-repo|new-rel-project|add-int-provider|user-type|rel-case-chips/.test(s)) return 0;
    if (/capabilities|proj-upstream-targets|workspace-repos|workspace-seats|workspace-connectors|seat-owners|user-workspaces/.test(s)) return 2;
    if (/zone|scope|env|strategy|workspace/.test(s)) return 1;
    if (/seat-model-select|model-select|route/.test(s)) return 3;
    if (/seat-custom-model-input|-model$/.test(s)) return 4;
    return 2;
  }

  function matchSelectOption(opts, rawVal, getVal, getLabel) {
    const val = String(rawVal ?? "").trim();
    const low = val.toLowerCase();
    return (
      opts.find(o => String(getVal(o) ?? "") === val) ||
      opts.find(o => String(getVal(o) ?? "").toLowerCase() === low) ||
      opts.find(o => String(getLabel(o) ?? "").trim() === val) ||
      opts.find(o => String(getLabel(o) ?? "").trim().toLowerCase() === low) ||
      (low ? opts.find(o => String(getLabel(o) ?? "").toLowerCase().includes(low)) : null) ||
      null
    );
  }

  function isChipSelected(chip) {
    const tag = String(chip?.tagName || "").toUpperCase();
    if (tag === "MD-FILTER-CHIP") return Boolean(chip.selected || chip.hasAttribute("selected"));
    return chip.classList.contains("is-selected") || chip.classList.contains("selected") || chip.getAttribute("aria-pressed") === "true";
  }

  function chipMatchesToken(chip, tokenLow) {
    const candidates = [
      chip.getAttribute("data-capability"),
      chip.getAttribute("data-case-id"),
      chip.getAttribute("data-value"),
      chip.getAttribute("value"),
      chip.getAttribute("label"),
      chip.textContent
    ].filter(Boolean).map(v => String(v).trim().toLowerCase());
    return candidates.some(c => c === tokenLow || (tokenLow.length >= 2 && c.includes(tokenLow)));
  }

  function applyGuideFillValue(el, rawValue, selector = "") {
    if (!el || isSensitiveFillTarget(el, selector)) return {ok: false, reason: "sensitive"};
    const tag = String(el.tagName || "").toUpperCase();
    const val = rawValue == null ? "" : String(rawValue);
    const truthy = rawValue === true || /^(true|1|yes|on)$/i.test(val.trim());
    let mayRerender = false;

    if (el.hasAttribute("data-guide-json")) {
      el.setAttribute("data-guide-value", val);
      el.dispatchEvent(new CustomEvent("nerv-guide-fill", {bubbles: true, detail: {value: val}}));
      mayRerender = true;
    } else if (tag === "MD-OUTLINED-SELECT" || tag === "MD-FILLED-SELECT") {
      const opts = Array.from(el.querySelectorAll("md-select-option"));
      const matched = matchSelectOption(
        opts,
        val,
        o => o.value ?? o.getAttribute("value") ?? "",
        o => o.textContent || o.getAttribute("headline") || ""
      );
      const nextVal = matched ? (matched.value ?? matched.getAttribute("value") ?? val) : val;
      const idx = matched ? opts.indexOf(matched) : -1;
      for (const o of opts) {
        const oVal = o.value ?? o.getAttribute("value") ?? "";
        const isSel = oVal === nextVal;
        o.selected = isSel;
        if (isSel) o.setAttribute("selected", "");
        else o.removeAttribute("selected");
      }
      if (idx >= 0 && typeof el.selectIndex === "function") {
        try { el.selectIndex(idx); } catch { /* ignore */ }
      }
      el.value = nextVal;
      el.dispatchEvent(new Event("input", {bubbles: true, composed: true}));
      el.dispatchEvent(new Event("change", {bubbles: true, composed: true}));
      mayRerender = true;
    } else if (tag === "MD-OUTLINED-TEXT-FIELD" || tag === "MD-FILLED-TEXT-FIELD") {
      el.value = val;
      el.dispatchEvent(new Event("input", {bubbles: true, composed: true}));
      el.dispatchEvent(new Event("change", {bubbles: true, composed: true}));
      } else if (tag === "MD-FILTER-CHIP") {
      const cur = isChipSelected(el);
      if (cur !== truthy) {
        el.click();
        // Fallback if click did not toggle selected property synchronously
        if (isChipSelected(el) !== truthy) {
          el.selected = truthy;
          if (truthy) el.setAttribute("selected", "");
          else el.removeAttribute("selected");
          el.dispatchEvent(new Event("change", {bubbles: true, composed: true}));
        }
      }
      mayRerender = true;
    } else if (tag === "MD-CHECKBOX") {
      el.checked = truthy;
      el.dispatchEvent(new Event("input", {bubbles: true, composed: true}));
      el.dispatchEvent(new Event("change", {bubbles: true, composed: true}));
    } else if (tag === "MD-SWITCH") {
      el.selected = truthy;
      el.dispatchEvent(new Event("input", {bubbles: true, composed: true}));
      el.dispatchEvent(new Event("change", {bubbles: true, composed: true}));
    } else if (tag === "SELECT") {
      const opts = Array.from(el.options || []);
      const matched = matchSelectOption(opts, val, o => o.value, o => o.textContent || "");
      el.value = matched ? matched.value : val;
      el.dispatchEvent(new Event("input", {bubbles: true}));
      el.dispatchEvent(new Event("change", {bubbles: true}));
      mayRerender = true;
    } else if (tag === "INPUT") {
      const t = String(el.type || "text").toLowerCase();
      if (t === "checkbox" || t === "radio") {
        el.checked = truthy;
      } else {
        el.value = val;
      }
      el.dispatchEvent(new Event("input", {bubbles: true}));
      el.dispatchEvent(new Event("change", {bubbles: true}));
    } else if (tag === "TEXTAREA") {
      el.value = val;
      el.dispatchEvent(new Event("input", {bubbles: true}));
      el.dispatchEvent(new Event("change", {bubbles: true}));
    } else if (tag === "BUTTON" && el.classList.contains("rel-case-chip")) {
      const cur = isChipSelected(el);
      if (cur !== truthy) {
        el.click();
      }
      mayRerender = true;
    } else if (el.isContentEditable) {
      el.textContent = val;
      el.dispatchEvent(new Event("input", {bubbles: true}));
    } else {
      // Chip container / multi-select fieldset (#new-seat-capabilities, #workspace-repos, #workspace-seats, .rel-case-chips, etc.)
      const chips = Array.from(el.querySelectorAll("md-filter-chip, button.rel-case-chip"));
      if (chips.length === 0) return {ok: false, reason: "unsupported"};
      const wanted = val.split(",").map(s => s.trim().toLowerCase()).filter(Boolean);
      let touched = 0;
      for (const chip of chips) {
        const shouldSelect = wanted.some(tok => chipMatchesToken(chip, tok));
        if (isChipSelected(chip) !== shouldSelect) {
          chip.click();
          if (String(chip.tagName || "").toUpperCase() === "MD-FILTER-CHIP" && isChipSelected(chip) !== shouldSelect) {
            chip.selected = shouldSelect;
            if (shouldSelect) chip.setAttribute("selected", "");
            else chip.removeAttribute("selected");
          }
          touched++;
        }
      }
      mayRerender = touched > 0;
    }

    guidePulseClass(el, "dock-filled", 3000);
    return {ok: true, mayRerender};
  }

  function isGuideChipContainer(el) {
    if (!el) return false;
    const tag = String(el.tagName || "").toUpperCase();
    if (el.hasAttribute("data-guide-json") ||
        tag === "MD-OUTLINED-SELECT" || tag === "MD-FILLED-SELECT" ||
        tag === "MD-OUTLINED-TEXT-FIELD" || tag === "MD-FILLED-TEXT-FIELD" ||
        tag === "MD-FILTER-CHIP" || tag === "MD-CHECKBOX" || tag === "MD-SWITCH" ||
        tag === "SELECT" || tag === "INPUT" || tag === "TEXTAREA" ||
        (tag === "BUTTON" && el.classList.contains("rel-case-chip")) ||
        el.isContentEditable) {
      return false;
    }
    return el.querySelectorAll("md-filter-chip, button.rel-case-chip").length > 0;
  }

  function chipIdentityKey(chip, fallbackIdx) {
    return (
      chip.getAttribute("data-case-id") ||
      chip.getAttribute("data-capability") ||
      chip.getAttribute("data-value") ||
      chip.getAttribute("value") ||
      chip.getAttribute("label") ||
      String(chip.textContent || "").trim() ||
      `idx:${fallbackIdx}`
    ).toLowerCase();
  }

  async function applyGuideChipContainer(selector, rawValue, abort$ = null, id = "") {
    const val = rawValue == null ? "" : String(rawValue);
    const wanted = val.split(",").map(s => s.trim().toLowerCase()).filter(Boolean);
    const initialContainer = resolveGuideTarget(selector, id);
    if (!initialContainer) return {ok: false, reason: "missing"};
    const initialChips = Array.from(initialContainer.querySelectorAll("md-filter-chip, button.rel-case-chip"));
    if (initialChips.length === 0) return {ok: false, reason: "unsupported"};

    const chipKeys = initialChips.map((c, idx) => chipIdentityKey(c, idx));
    let touched = 0;
    for (let ci = 0; ci < chipKeys.length; ci++) {
      const container = await waitForGuideTarget(selector, id, 1500, abort$);
      if (!container) break;
      const liveChips = Array.from(container.querySelectorAll("md-filter-chip, button.rel-case-chip"));
      const matches = liveChips.filter((c, idx) => chipIdentityKey(c, idx) === chipKeys[ci]);
      if (matches.length !== 1) return {ok:false,reason:matches.length ? "duplicate" : "missing"};
      const chip = matches[0];
      if (!chip || chip.disabled || chip.hasAttribute("disabled")) continue;
      const shouldSelect = wanted.some(tok => chipMatchesToken(chip, tok));
      if (isChipSelected(chip) !== shouldSelect) {
        chip.click();
        if (chip.isConnected && String(chip.tagName || "").toUpperCase() === "MD-FILTER-CHIP" && isChipSelected(chip) !== shouldSelect) {
          chip.selected = shouldSelect;
          if (shouldSelect) chip.setAttribute("selected", "");
          else chip.removeAttribute("selected");
        }
        touched++;
        if (!container.isConnected || !chip.isConnected) {
          if (!(await guideDelay(90, abort$))) break;
        }
      }
    }
    const finalContainer = resolveGuideTarget(selector, id);
    if (finalContainer) {
      guidePulseClass(finalContainer, "dock-filled", 3000);
    }
    return {ok: true, mayRerender: touched > 0, el: finalContainer || initialContainer};
  }

  function normalizeGuideSelector(raw) {
    let s = String(raw || "").trim();
    while (s.length >= 2 && ((s.startsWith('"') && s.endsWith('"')) || (s.startsWith("'") && s.endsWith("'")))) {
      s = s.slice(1, -1).trim();
    }
    return s;
  }

  function normalizeGuideNavPath(raw) {
    const s = canonicalWorkPath(String(raw || "").trim()).split(/[?#]/)[0];
    if (s.length > 1 && s.endsWith("/")) return s.slice(0, -1);
    return s;
  }

  function recordDockGuideKey(key) {
    if (!key) return;
    executedDockGuideKeys.add(key);
    if (executedDockGuideKeys.size > 400) {
      const oldest = executedDockGuideKeys.values().next().value;
      if (oldest) executedDockGuideKeys.delete(oldest);
    }
  }

  function getExecutedDockGuideCount(keys) {
    let maxCount = 0;
    for (const k of keys) {
      if (!k) continue;
      const n = executedDockGuideCounts.get(k) || 0;
      if (n > maxCount) maxCount = n;
    }
    return maxCount;
  }

  function setExecutedDockGuideCount(keys, count) {
    for (const k of keys) {
      if (!k) continue;
      const prev = executedDockGuideCounts.get(k) || 0;
      if (count > prev) {
        executedDockGuideCounts.set(k, count);
        if (executedDockGuideCounts.size > 400) {
          const oldest = executedDockGuideCounts.keys().next().value;
          if (oldest) executedDockGuideCounts.delete(oldest);
        }
      }
    }
  }

  const DOCK_GUIDE_STALE_TTL_MS = 60 * 1000;
  const DOCK_GUIDE_CLAIM_TTL_MS = 120 * 1000;

  function isDockGuideTabVisible() {
    if (typeof document === "undefined") return true;
    return !document.hidden && document.visibilityState !== "hidden";
  }

  function isDockGuideEventStale(ev) {
    const rawTs = ev && (ev.ts || ev.created_at);
    if (!rawTs) return false;
    const parsed = Date.parse(rawTs);
    return Number.isFinite(parsed) && (Date.now() - parsed) > DOCK_GUIDE_STALE_TTL_MS;
  }

  function claimDockGuideAnchor(anchor) {
    const clean = String(anchor || "").trim();
    if (!clean) return true;
    const myTab = typeof dockTabId !== "undefined" ? dockTabId : "single";
    const storageKey = "nerv.ui_guide.claim." + clean;
    if (typeof localStorage !== "undefined") {
      try {
        const raw = localStorage.getItem(storageKey);
        if (raw) {
          const prev = JSON.parse(raw);
          if (prev && prev.tabId && prev.tabId !== myTab && (Date.now() - Number(prev.ts || 0)) < DOCK_GUIDE_CLAIM_TTL_MS) {
            return false;
          }
        }
        localStorage.setItem(storageKey, JSON.stringify({tabId: myTab, ts: Date.now()}));
      } catch (_) {}
    }
    if (typeof dockGuideChannel !== "undefined" && dockGuideChannel) {
      try { dockGuideChannel.postMessage({type: "guide_claim", tabId: myTab, key: clean}); } catch (_) {}
    }
    if (typeof dockActiveGuideKey !== "undefined") dockActiveGuideKey = clean;
    return true;
  }

  function receiveDockUIGuide(ev, socket) {
    if (ev?.zone && ev.zone !== zone) return false;
    if (!ev || !Array.isArray(ev.commands) || ev.commands.length === 0) return false;
    if (String(ev.workspace_id || "") !== String(workspaceID || "")) return false;
    const seatId = String(ev.seat_id || "").trim();
    if (!seatId || seatId !== dockSeatId) return false;
    const interactiveCmds = ev.commands.filter(c => c && c.type && c.type !== "diagram");
    if (interactiveCmds.length === 0) return false;
    const reqId = String(ev.request_id || "").trim();
    const inqId = String(ev.inquiry_id || "").trim();
    const seq = Number(ev.guide_seq) || 0;
    const thread = getDockMessages(seatId);
    const pendingMsg = thread.find(m => m && m.role === "assistant" && m.pending && (
      (reqId && m.requestId === reqId) ||
      (inqId && (m.inquiryId === inqId || m.liveRunId === inqId))
    )) || thread.find(m => {
      if (!m || m.role !== "assistant" || !m.pending) return false;
      const sess = String(ev.session_id || "").trim();
      if (!sess) return true;
      return sess === dockPrivateSession || sess === dockSessionBySeat[seatId];
    });
    if (!pendingMsg) return false;
    if (socket) for (const cmd of interactiveCmds) {
      if (!cmd.command_id) continue;
      if (reqId && pendingMsg.requestId !== reqId) return false;
      guideSockets.set(cmd,socket);
    }
    const keys = [reqId, inqId, String(pendingMsg.requestId || "").trim(), String(pendingMsg.inquiryId || "").trim()].filter(Boolean);
    const batchAnchor = inqId || reqId || String(pendingMsg.requestId || "").trim();
    const batchKey = (seq > 0 && batchAnchor) ? `${batchAnchor}#seq:${seq}` : "";
    if (batchKey && executedDockGuideKeys.has(batchKey)) return false;
    if (batchKey) recordDockGuideKey(batchKey);
    const nextCount = getExecutedDockGuideCount(keys) + interactiveCmds.length;
    setExecutedDockGuideCount(keys, nextCount);
    // Do not queue guides in hidden/background tabs or replay stale events after tab restore.
    if (!isDockGuideTabVisible() || isDockGuideEventStale(ev)) {
      if (batchAnchor) recordDockGuideKey(batchAnchor);
      return false;
    }
    if (!claimDockGuideAnchor(batchAnchor)) {
      if (batchAnchor) recordDockGuideKey(batchAnchor);
      return false;
    }
    const prevAnchor = typeof dockLastGuideAnchor !== "undefined" ? dockLastGuideAnchor : "";
    const sameTurnBatch = Boolean(batchAnchor && prevAnchor && batchAnchor === prevAnchor);
    if (typeof dockLastGuideAnchor !== "undefined") dockLastGuideAnchor = batchAnchor;
    if (!sameTurnBatch) {
      if (typeof dockGuideSeq !== "undefined") dockGuideSeq++;
      if (typeof hideGuideOverlay === "function") hideGuideOverlay();
    }
    if (typeof dispatchGuideCommand === "function") {
      dispatchGuideCommand(interactiveCmds, { sameTurnBatch, anchor: batchAnchor });
      return true;
    }
    const scheduledSeq = typeof dockGuideSeq !== "undefined" ? dockGuideSeq : 0;
    dockGuideLiveChain = dockGuideLiveChain
      .then(() => {
        if (scheduledSeq && typeof dockGuideSeq !== "undefined" && scheduledSeq !== dockGuideSeq) return;
        return executeDockUICommands(interactiveCmds);
      })
      .catch(() => {});
    return true;
  }

  function maybeExecuteDockUICommands(msg, requestPath = "") {
    if (!msg || !Array.isArray(msg.uiCommands) || msg.uiCommands.length === 0) return false;
    const interactiveCmds = msg.uiCommands.filter(c => c && c.type && c.type !== "diagram");
    if (interactiveCmds.length === 0) return false;
    const keys = [String(msg.inquiryId || "").trim(), String(msg.requestId || "").trim()].filter(Boolean);
    if (keys.some(k => executedDockGuideKeys.has(k))) return false;
    const alreadyExecuted = getExecutedDockGuideCount(keys);
    const remaining = alreadyExecuted > 0 ? interactiveCmds.slice(alreadyExecuted) : interactiveCmds;
    for (const k of keys) recordDockGuideKey(k);
    setExecutedDockGuideCount(keys, interactiveCmds.length);
    if (remaining.length === 0) return false;
    if (!isDockGuideTabVisible()) return false;
    const anchor = keys[0] || "";
    if (!claimDockGuideAnchor(anchor)) return false;
    const hasExplicitNav = remaining.some(c => c && c.type === "navigate" && c.path && String(c.path).startsWith("/"));
    if (!hasExplicitNav && requestPath && normalizeGuideNavPath(appPath()) !== normalizeGuideNavPath(requestPath)) {
      return false;
    }
    const prevAnchor = typeof dockLastGuideAnchor !== "undefined" ? dockLastGuideAnchor : "";
    const sameTurnBatch = Boolean(anchor && prevAnchor && anchor === prevAnchor);
    if (typeof dockLastGuideAnchor !== "undefined") dockLastGuideAnchor = anchor;
    if (!sameTurnBatch) {
      if (typeof dockGuideSeq !== "undefined") dockGuideSeq++;
      if (typeof hideGuideOverlay === "function") hideGuideOverlay();
    }
    if (typeof dispatchGuideCommand === "function") {
      dispatchGuideCommand(remaining, { sameTurnBatch, anchor });
      return true;
    }
    const scheduledSeq = typeof dockGuideSeq !== "undefined" ? dockGuideSeq : 0;
    dockGuideLiveChain = dockGuideLiveChain
      .then(() => {
        if (scheduledSeq && typeof dockGuideSeq !== "undefined" && scheduledSeq !== dockGuideSeq) return;
        return executeDockUICommands(remaining);
      })
      .catch(() => {});
    return true;
  }

  const guideSockets = new WeakMap();
  function formatGuideResultSummary(cmd, status, fields) {
    const keys = cmd.field_order || Object.keys(cmd.fields || {}).sort();
    const results = (fields || [status]).map((v, i) => {
      const field = (keys[i] || cmd.selector || "").match(/seat-switch-(instructions|responsibility)/)?.[1];
      const name = field ? t("seats." + field, field) : String(i + 1);
      return name + " · " + t("guide.result." + v, v);
    });
    return results.join(" / ") + (fields?.includes("success") ? " " + t("guide.review", "") : "");
  }

  function finishGuide(cmd, status, fields, el, opts = null) {
    const socket = guideSockets.get(cmd);
    if (!socket) {
      if (opts?.manualReplay) {
        if (status === "cancelled") return;
        if (cmd.type === "fill") {
          const arr = fields || [status];
          if (arr.every(v => v === "success")) {
            showToast(t("guide.review", "확인 후 직접 저장하세요."));
          } else {
            showToast(formatGuideResultSummary(cmd, status, arr));
          }
        } else if (status && status !== "success") {
          showToast(t("guide.result." + status, status));
        }
        return;
      }
      if (!cmd.command_id && fields && fields.includes("success")) showToast(t("guide.review","확인 후 직접 저장하세요."));
      return;
    }
    guideSockets.delete(cmd);
    if (cmd.type === "fill" && !fields) fields = Array(Object.keys(cmd.fields || {}).length || 1).fill(status);
    const expected = cmd.label_key && labels[cmd.label_key];
    const matches = expected && el && [el.label, el.getAttribute("label"), el.getAttribute("aria-label"), el.textContent]
      .some(value => value?.trim() === expected);
    const ack = {op:"guide_result", command_id:cmd.command_id, status, fields, locale:matches ? lang : ""};
    if (socket.readyState === 1) socket.send(JSON.stringify(ack));
    if (fields || status !== "success") {
      showToast(formatGuideResultSummary(cmd, status, fields));
    }
  }

  async function navigateGuide(path, abort$, cancelled) {
    const route = resolveLegacyProjectsRedirect(path) || canonicalWorkPath(path);
    const target = new URL(buildAppURL(route), location.origin);
    if (target.searchParams.has("zone") && target.searchParams.get("zone") !== zone) return "forbidden";
    if (route === "/inbox" && DrawerStore.isInboxOpen()) closeInboxDrawer();
    if (!route.startsWith("/") || target.origin !== location.origin) return "forbidden";
    if (location.href === target.href) return "success";
    if (hasActiveDirtyForm() && appPath() === target.pathname.slice(BASE.length)) return "dirty";
    if (!(await guideRacePromise(go(route,{guide:true}), 8000, abort$)) || cancelled()) return cancelled() ? "cancelled" : "timeout";
    if (pending?.kind === "leave_dirty") return "dirty";
    if (!await guidePollUntil(() => !navInFlight, 5000, 80, abort$)) return "timeout";
    if (!await guideAfterFrame(120,abort$) || cancelled()) return "cancelled";
    return location.href === target.href ? "success" : "mismatch";
  }

  function guideField(cmd, selector) {
    const seat = selector.match(/\[data-seat-(?:card|editor)=["']?([^"'\]]+)["']?\]/);
    const field = selector.match(/\.seat-switch-(responsibility|instructions)(?![-\w])/);
    if (!seat && !field && !selector.includes(".seat-switch-")) return {selector, id:cmd.target_id};
    const current = appPath().match(/^\/companions\/([^/]+)(?:\/edit)?$/);
    const id = cmd.target_id || seat?.[1] || (current && safeDecodeURIComponent(current[1]));
    if (!id || id === "." || id === ".." || (seat && seat[1] !== id)) return {status:"missing"};
    const path = "/companions/" + encodeURIComponent(id) + "/edit";
    const editor = 'details[data-seat-editor="' + CSS.escape(id) + '"]';
    const inner = field ? "md-outlined-text-field.seat-switch-" + field[1] : selector.replace(seat?.[0] || "", "").trim();
    return {path, editor, selector:editor+" "+inner, id, field:field?.[1]};
  }

  async function fillGuide(cmd, abort$, cancelled, opts = null) {
    const keys = cmd.field_order || Object.keys(cmd.fields || {}).sort();
    if (!keys.length) keys.push(cmd.selector);
    const items = keys.map(key => ({...guideField(cmd,normalizeGuideSelector(key)), value:cmd.fields?.[key] ?? cmd.value ?? ""}));
    const paths = new Set(items.map(item => item.path).filter(Boolean));
    if (paths.size > 1 || (paths.size && items.some(item => !item.path && !item.status))) return finishGuide(cmd,"forbidden",null,null,opts);
    if (paths.size) {
      const [path] = paths;
      if (appPath() !== path) {
        const status = await navigateGuide(path,abort$,cancelled);
        if (status !== "success") return finishGuide(cmd,status,null,null,opts);
      }
      if ($("nerv-view").dataset.guideEdit === "false") return finishGuide(cmd,"forbidden",null,null,opts);
    }
    for (const item of [...items].sort((a,b) => fillFieldPriority(a.selector || "") - fillFieldPriority(b.selector || ""))) {
      if (cancelled()) break;
      if (item.status) continue;
      const {selector, id, value, editor, path} = item;
      if (editor) {
        const boxes = await guidePollUntil(() => {
          const nodes = document.querySelectorAll(editor);
          return nodes.length && nodes;
        },2500,80,abort$);
        if (cancelled()) break;
        if (!boxes || boxes.length !== 1) { item.status = boxes ? "duplicate" : "missing"; continue; }
        if (appPath() !== path || !boxes[0].closest('[data-seat-hub-panel="config"]')) { item.status="mismatch"; continue; }
        boxes[0].open = true;
        if (item.field === "instructions" && boxes[0].querySelector(".seat-switch-instructions[hidden]")) {
          const edit = boxes[0].querySelectorAll(".seat-inst-mode-edit");
          if (edit.length === 1) edit[0].click();
        }
      } else await prepareFillContext(selector,abort$);
      if (cancelled() || pending?.kind === "leave_dirty") break;
      if (opts?.manualReplay && $("nerv-view")?.dataset?.guideEdit === "false") { item.status = "forbidden"; continue; }
      const el = await waitForGuideTarget(selector,id,2500,abort$);
      if (cancelled()) break;
      if (!el) { item.status = navInFlight ? "timeout" : inspectGuideTarget(selector,id).status; continue; }
      if (editor && (!el.closest(editor) || appPath() !== path)) { item.status="mismatch"; continue; }
      if (el.disabled || el.hasAttribute("disabled") || el.getAttribute("aria-disabled") === "true") { item.status="disabled"; continue; }
      if (el.closest("#confirm,#agent-dock,#login") || el.matches("#zone,#active-workspace,.lang-select,button:not(.rel-case-chip),input[type=submit],input[type=button],input[type=reset],input[type=file],input[type=hidden]") ||
          el.readOnly || el.hasAttribute("readonly") || isSensitiveFillTarget(el,selector) || isSensitiveFillValue(value)) { item.status="forbidden"; continue; }
      if (dirtyTouchedEls.has(el) && dirtyBaselineMap.get(el) !== readControlValue(el)) {
        if (opts?.manualReplay && String(readControlValue(el)) === String(value)) { item.status="success"; continue; }
        item.status="dirty";
        continue;
      }
      captureControlBaseline(el,false);
      const chip = isGuideChipContainer(el);
      const res = chip ? await applyGuideChipContainer(selector,value,abort$,id) : applyGuideFillValue(el,value,selector);
      if (!res.ok) { item.status=["duplicate","missing"].includes(res.reason) ? res.reason : "mismatch"; continue; }
      dockFilledPath = appPath();
      if (editor) dirtyTouchedEls.add(el);
      if (/^#prov-/.test(selector)) window.__nervProvisionBridge?.afterFill?.();
      item.baseline = dirtyBaselineMap.get(el);
      item.scalar = el.matches("md-outlined-text-field,md-filled-text-field,textarea,input:not([type=checkbox]):not([type=radio])");
      item.status = "success";
      if (res.mayRerender || editor) await guideAfterFrame(140,abort$);
    }
    if (!cancelled()) await guideAfterFrame(100,abort$);
    let last;
    for (const item of items) {
      if (cancelled() || !item.status) item.status="cancelled";
      if (item.status !== "success") continue;
      const {el,status} = inspectGuideTarget(item.selector,item.id);
      if (!el) item.status=status;
      else if ((item.path && appPath() !== item.path) || (item.scalar && String(el.value) !== String(item.value))) item.status="mismatch";
      else {
        if (item.editor) {
          if (item.baseline !== undefined) dirtyBaselineMap.set(el,item.baseline);
          dirtyTouchedEls.add(el);
          dirtyTrackedEls.add(el);
          syncDirtyBodyClass();
        }
        last = el;
      }
    }
    if (last) last.scrollIntoView({block:"center"});
    const fields = items.map(item => item.status);
    finishGuide(cmd,new Set(fields).size === 1 ? fields[0] : "partial",fields,last,opts);
    return fields.filter(v => v==="success").length;
  }

  async function guideVisualTarget(cmd,abort$,cancelled) {
    let selector = cmd.selector;
    let id = cmd.target_id;
    if (cmd.action_id?.startsWith("companion.")) {
      if (appPath().endsWith("/edit")) selector = guideField(cmd,selector).selector;
      id = "";
    }
    if (cmd.action_id === "inbox.full" && !$("inbox-drawer-toggle")?.hidden && !DrawerStore.isInboxOpen()) openInboxDrawer();
    if (["release.deploy","release.request","release.rerun"].includes(cmd.action_id)) {
      const stage = CSS.escape(cmd.stage_id);
      selector += '[data-guide-stage="' + stage + '"]';
      if (cmd.milestone_id) selector += '[data-guide-milestone="' + CSS.escape(cmd.milestone_id) + '"]';
      const nodes = document.querySelectorAll('.rel-pipe-stage[data-node-id="st:'+stage+'"]:has(> [data-guide-stage-release="'+CSS.escape(id)+'"])');
      if (nodes.length > 1) return {status:"duplicate"};
      if (cmd.action_id !== "release.rerun" && nodes.length && !nodes[0].classList.contains("is-selected")) nodes[0].click();
    }
    const el = await waitForGuideTarget(selector,id,3000,abort$);
    if (cancelled()) return {status:"cancelled"};
    if (!el && cmd.stage_id && $("nerv-view").dataset.guideEdit === "false") return {status:"forbidden"};
    if (!el) return navInFlight ? {status:"timeout"} : inspectGuideTarget(selector,id);
    if (cmd.action_id?.startsWith("settings.") && el.matches("#settings-category-tabs md-primary-tab") && !el.active) {
      if (hasActiveDirtyForm()) return {status:"dirty"};
      el.click();
      if (!await guidePollUntil(()=>el.active,1000,50,abort$)) return {status:"timeout"};
    }
    el.scrollIntoView({block:"center",behavior:"instant"});
    if (el.tabIndex < 0 && !el.hasAttribute("tabindex")) el.setAttribute("tabindex","-1");
    el.focus({preventScroll:true});
    const rect = el.getBoundingClientRect();
    if (!el.isConnected || rect.bottom <= 0 || rect.top >= innerHeight || rect.right <= 0 || rect.left >= innerWidth) return {status:"hidden"};
    return {status:"success",el};
  }

  async function executeDockUICommands(commands, abort$ = null, opts = null) {
    if (!Array.isArray(commands) || commands.length === 0) return;
    const mySeq = ++dockGuideSeq;
    const scope = [zone,workspaceID,lang,dockSeatId];
    const isCancelled = () => mySeq !== dockGuideSeq || Boolean(abort$ && abort$.closed) ||
      !isDockGuideTabVisible() || scope.some((v,i) => v !== [zone,workspaceID,lang,dockSeatId][i]);
    hideGuideOverlay();
    dockGuideExecuting = true;
    let totalFilled = 0;
    const attentionTotal = commands.filter(c => c && c.type === "attention" && (c.style || "coachmark") !== "pulse").length;
    const hasVisualGuideCmd = commands.some(c => c && (c.type === "fill" || c.type === "attention" || c.type === "highlight" || c.type === "scroll"));
    const hasFillCmd = commands.some(c => c && c.type === "fill");
    let dockAutoCollapsed = false;
    let attentionIdx = 0;
    try {
    if (hasVisualGuideCmd) {
      dockAutoCollapsed = await collapseOverlayDockForGuide();
      if (isCancelled()) return;
    }
    for (let i = 0; i < commands.length; i++) {
      if (isCancelled()) return;
      const cmd = commands[i];
      if (!cmd || !cmd.type) continue;
      if ((cmd.type === "navigate" || cmd.action_id) && cmd.path) {
        const status = await navigateGuide(cmd.path, abort$, isCancelled);
        if (status !== "success") { finishGuide(cmd,status,null,null,opts); break; }
      }
      if (cmd.plugin_id) {
        if (cmd.type === "navigate") {
          finishGuide(cmd,"success",null,null,opts);
          continue;
        }
        if (typeof workspacePackages?.executePluginGuide !== "function") {
          finishGuide(cmd,"missing",null,null,opts);
          continue;
        }
        const pluginRes = await workspacePackages.executePluginGuide(cmd, {abort$, isCancelled});
        if (isCancelled()) break;
        const st = pluginRes?.status || "missing";
        const flds = Array.isArray(pluginRes?.fields) ? pluginRes.fields : null;
        if (cmd.type === "fill" && flds) {
          totalFilled += flds.filter(s => s === "success").length;
        }
        finishGuide(cmd, st, flds, null, opts);
        if (st === "cancelled") break;
        continue;
      }
      if (cmd.type === "fill") {
        totalFilled += await fillGuide(cmd,abort$,isCancelled,opts) || 0;
      } else if (["scroll","highlight","attention"].includes(cmd.type)) {
        const {el,status} = await guideVisualTarget(cmd,abort$,isCancelled);
        if (isCancelled()) break;
        if (!el) {
          finishGuide(cmd,status,null,null,opts);
          if (!cmd.command_id && !opts?.manualReplay) showToast(t("guide.targetMissing","안내 대상을 찾지 못했습니다."));
          continue;
        }
        const style = cmd.type === "attention" ? cmd.style || "coachmark" : "pulse";
        if (style !== "pulse") attentionIdx++;
        const overlay = cmd.type !== "scroll" && showGuideOverlay(el, {
          style, message:cmd.message || cmd.description, position:cmd.position,
          stepIndex:attentionIdx, stepTotal:attentionTotal, abort$
        });
        finishGuide(cmd,"success",null,el,opts);
        if (style !== "pulse" && await overlay === "cancel") break;
      } else {
        if (cmd.type === "notify" && cmd.message) showToast(cmd.message);
        finishGuide(cmd,"success",null,null,opts);
      }
    }
    } finally {
      for (const cmd of commands) finishGuide(cmd,"cancelled",null,null,opts);
      if (mySeq === dockGuideSeq) {
        dockGuideExecuting = false;
        if (!(abort$ && abort$.closed)) {
          if (dockAutoCollapsed && !hasFillCmd && totalFilled === 0) {
            restoreDockAfterGuide();
          }
        }
      }
    }
  }

  function highlightTargetOnPage(targetId) {
    const el = resolveGuideTarget("", targetId);
    if (!el) return;
    showGuideOverlay(el, {style: "pulse"});
  }

  // --- Shell-Wide Screen Help (?) Tour (CASE-NERV-343) ---
  function buildScreenHelpTourSteps(sectionId) {
    const path = typeof appPath === "function" ? appPath() : "";
    const id = /^\/releases\/stages(?:\/|$)/.test(path) ? "projects"
      : String(sectionId || "").trim().toLowerCase();
    const catalog = {
      dashboard: [
        {selector: "#nerv-view", overview: true, msgKey: path === "/work/runs" ? "shell.help.dashboard.flow" : "shell.help.dashboard.overview"},
        {selector: "#companion-workloads-panel", msgKey: "shell.help.dashboard.workloads"},
        {selector: "#agent-dock", msgKey: "shell.help.common.dock"},
      ],
      onboarding: [
        {selector: "#nerv-view", overview: true, msgKey: "shell.help.onboarding.overview"},
        {selector: "#agent-dock", msgKey: "shell.help.common.dock"},
      ],
      inbox: [
        {selector: "#nerv-view", overview: true, msgKey: "shell.help.inbox.overview"},
        {selector: "#zone", msgKey: "shell.help.common.zone"},
        {selector: "#nerv-view .inbox-card", msgKey: "shell.help.inbox.cards"},
      ],
      cases: [
        {selector: "#nerv-view", overview: true, msgKey: "shell.help.cases.overview"},
        {selector: ".kanban-board.case-board", msgKey: "shell.help.cases.kanban"},
        {selector: ".case-report-actions:has(.publish-wiki-report-btn)", msgKey: "shell.help.cases.wiki"},
        {selector: "#new-case-goal, #cases-new-cta-btn", msgKey: "shell.help.cases.create"},
        {selector: "#agent-dock", msgKey: "shell.help.common.dock"},
      ],
      releases: [
        {selector: "#nerv-view", overview: true, msgKey: "shell.help.releases.overview"},
        {selector: "#nerv-view .rel-pipe-columns, #nerv-view .milestone-board", msgKey: "shell.help.releases.pipeline"},
        {selector: ".rel-backmerge-panel", msgKey: "shell.help.releases.backmerge"},
        {selector: "#refresh", msgKey: "shell.help.common.refresh"},
      ],
      hub: [
        {selector: "#nerv-view", overview: true, msgKey: "shell.help.hub.overview"},
        {selector: "#zone", msgKey: "shell.help.common.zone"},
        {selector: "#nerv-view .hub-home-doc-list, #nerv-view .hub-wiki-topbar", msgKey: "shell.help.hub.artifacts"},
      ],
      seats: [
        {selector: "#nerv-view", overview: true, msgKey: "shell.help.seats.overview"},
        {selector: "#nerv-view [data-seat-card], #nerv-view .seat-edit-sections", msgKey: "shell.help.seats.config"},
        {selector: "#agent-dock", msgKey: "shell.help.common.dock"},
      ],
      agents: [
        {selector: "#nerv-view", overview: true, msgKey: "shell.help.agents.overview"},
        {selector: "#stream", msgKey: "shell.help.agents.stream"},
        {selector: "#nerv-view .agent-board, #scheduler-panel", msgKey: "shell.help.agents.runtimes"},
      ],
      cost: [
        {selector: "#nerv-view", overview: true, msgKey: "shell.help.cost.overview"},
        {selector: "#nerv-view .cost-kpi-panel", msgKey: "shell.help.cost.metrics"},
      ],
      settings: [
        {selector: "#nerv-view", overview: true, msgKey: "shell.help.settings.overview"},
        {selector: "#open-workspace-provision-btn, #workspace-form, #nerv-view .workspace-config-panel", msgKey: "shell.help.settings.workspaces"},
        {selector: "#nerv-view .doctor-panel, #nerv-view .settings-runtime-resources", msgKey: "shell.help.settings.runtime"},
      ],
      projects: [
        {selector: "#nerv-view", overview: true, msgKey: "shell.help.projects.overview"},
        {selector: "#nerv-view .proj-manager", msgKey: "shell.help.projects.stages"},
      ],
    };
    return (catalog[id] || []).slice();
  }

  let screenHelpTourRunning = false;
  async function executeScreenHelpTour(resolved, abort$ = null) {
    if (!Array.isArray(resolved) || !resolved.length) return;
    screenHelpTourRunning = true;
    try {
      for (let i = 0; i < resolved.length; ) {
        if (abort$ && abort$.closed) break;
        const {el, item} = resolved[i];
        const outcome = await showGuideOverlay(el, {
          style: "spotlight",
          overview: Boolean(item.overview),
          allowPrev: i > 0,
          stepIndex: i + 1,
          stepTotal: resolved.length,
          message: t(item.msgKey, item.msgKey),
          abort$
        });
        if (outcome === "cancel" || (abort$ && abort$.closed)) break;
        if (outcome === "prev") {
          i = Math.max(0, i - 1);
          continue;
        }
        i++;
      }
    } finally {
      if (typeof hideGuideOverlay === "function") hideGuideOverlay();
      screenHelpTourRunning = false;
    }
  }

  async function runScreenHelpTour() {
    const provOverlay = $("nerv-provision-overlay");
    if (provOverlay && provOverlay.isConnected) {
      $("provision-toggle-all-help")?.click();
      return;
    }
    if (screenHelpTourRunning || typeof showGuideOverlay !== "function") return;
    const curMenu = typeof menuPath === "function" ? menuPath(appPath()) : null;
    const steps = buildScreenHelpTourSteps(curMenu?.id);
    const resolved = [];
    for (const item of steps) {
      const el = Array.from(document.querySelectorAll(item.selector)).find(node =>
        !node.closest("[hidden]") && node.checkVisibility?.({visibilityProperty:true}) !== false);
      if (el) {
        resolved.push({el, item});
      }
    }
    if (!resolved.length) return;
    if (guideCommand$) {
      guideCommand$.next({ kind: "help-tour", resolved, anchor: "screen-help-tour" });
      return;
    }
    await executeScreenHelpTour(resolved, null);
  }

