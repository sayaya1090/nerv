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
    const wrapped = Promise.resolve(promise).catch(() => {});
    if (guideHasRx && typeof rx.race === "function" && typeof rx.from === "function" && typeof rx.timer === "function") {
      const cancelObs = buildGuideCancel$(abort$);
      const raced = rx.race(rx.from(wrapped), rx.timer(timeoutMs)).pipe(rx.take(1));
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
    return Promise.race([wrapped, guideDelay(timeoutMs, abort$)]).then(() => true, () => false);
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

  function showGuideOverlay(el, opts = {}) {
    hideGuideOverlay();
    const target = revealAndCheckVisible(el);
    if (!target) return Promise.resolve("next");
    const style = opts.style || "coachmark";
    const initRect = target.getBoundingClientRect();
    const scrollBlock = initRect.height > window.innerHeight * 0.7 ? "start" : "center";
    target.scrollIntoView({behavior: "auto", block: scrollBlock, inline: "nearest"});
    if (style === "pulse") {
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

      const root = document.createElement("div");
      root.className = `guide-overlay-root style-${style}`;
      root.setAttribute("role", "dialog");
      root.setAttribute("aria-label", isSeq ? t("shell.guide.ariaStep", "에이전트 화면 안내 ({step}/{total}단계)", {step: stepIndex, total: stepTotal}) : t("shell.guide.aria", "에이전트 화면 안내"));

      const hole = document.createElement("div");
      hole.className = "guide-spotlight-hole";
      root.append(hole);

      const card = document.createElement("div");
      card.className = opts.overview ? "guide-coachmark is-overview" : "guide-coachmark";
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
      const closeBtn = document.createElement("button");
      closeBtn.type = "button";
      closeBtn.className = "guide-coachmark-close";
      closeBtn.textContent = isSeq ? (isLast ? t("shell.guide.done", "완료") : t("shell.guide.next", "다음 →")) : t("shell.guide.ok", "확인");
      closeBtn.onclick = () => { finish("next"); hideGuideOverlay(); };
      actions.append(closeBtn);
      card.append(msgEl, actions);
      root.append(card);

      let disposed = false;
      let rafId = 0;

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
        else if (e.key === "Enter" && isSeq) { e.preventDefault(); finish("next"); hideGuideOverlay(); }
      };
      const onOutside = e => { if (e.target === root) { finish("cancel"); hideGuideOverlay(); } };
      document.body.append(root);
      positionAll();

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

      activeGuideCleanup = () => {
        disposed = true;
        if (rafId) cancelAnimationFrame(rafId);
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
        root.remove();
        finish("cancel");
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

  function isSensitiveFillTarget(el, selector = "") {
    const pattern = /password|passwd|secret|credential|api-key|apikey|private-key|private_key/i;
    if (pattern.test(selector)) return true;
    if (!el) return false;
    const typeAttr = String(el.type || el.getAttribute?.("type") || "").toLowerCase();
    if (typeAttr === "password") return true;
    const idName = `${el.id || ""} ${el.name || ""} ${el.getAttribute?.("autocomplete") || ""}`;
    return pattern.test(idName);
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
        if (!(await guideRacePromise(go("/releases/stages/new"), 5000, abort$))) return;
        if (!(await guideDelay(120, abort$))) return;
      }
    }
    if (/^#new-rel-/.test(selector) && appPath().startsWith("/releases") && !$("submit-new-release")) {
      if (!(await guideRacePromise(go("/releases/new"), 5000, abort$))) return;
      if (!(await guideDelay(120, abort$))) return;
    }
    // Automatically navigate to /seats and open seat-switch-box when filling a specific seat card
    const seatCardMatch = selector.match(/\[data-seat-card=["']?([^"'\]]+)["']?\]/);
    if (seatCardMatch) {
      if (!appPath().startsWith("/companions") && !appPath().startsWith("/seats")) {
        if (!(await guideRacePromise(go("/companions"), 5000, abort$))) return;
        if (!(await guideDelay(120, abort$))) return;
      }
      const card = await guidePollUntil(
        () => document.querySelector(`[data-seat-card="${seatCardMatch[1]}"]`),
        2500,
        80,
        abort$
      );
      if (card) {
        const editBox = card.querySelector("details.seat-switch-box");
        if (editBox && !editBox.open) editBox.open = true;
      }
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

  function openAncestorDetails(el) {
    activateAncestorTabPanel(el);
    let cur = el ? el.parentElement : null;
    while (cur) {
      if (String(cur.tagName || "").toUpperCase() === "DETAILS" && !cur.open) {
        cur.open = true;
      }
      cur = cur.parentElement;
    }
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
      el.setAttribute("value", val);
      el.dispatchEvent(new Event("input", {bubbles: true, composed: true}));
      el.dispatchEvent(new Event("change", {bubbles: true, composed: true}));
      requestAnimationFrame(() => {
        if (el.isConnected && el.value !== val) {
          el.value = val;
          el.setAttribute("value", val);
          el.dispatchEvent(new Event("input", {bubbles: true, composed: true}));
          el.dispatchEvent(new Event("change", {bubbles: true, composed: true}));
        }
      });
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
    } else if (tag === "BUTTON" && (el.hasAttribute("data-case-id") || el.classList.contains("rel-case-chip") || el.hasAttribute("aria-pressed"))) {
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
      const chips = Array.from(el.querySelectorAll("md-filter-chip, button[data-case-id], button.rel-case-chip"));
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
        (tag === "BUTTON" && (el.hasAttribute("data-case-id") || el.classList.contains("rel-case-chip") || el.hasAttribute("aria-pressed"))) ||
        el.isContentEditable) {
      return false;
    }
    return el.querySelectorAll("md-filter-chip, button[data-case-id], button.rel-case-chip").length > 0;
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

  async function applyGuideChipContainer(selector, rawValue, abort$ = null) {
    const val = rawValue == null ? "" : String(rawValue);
    const wanted = val.split(",").map(s => s.trim().toLowerCase()).filter(Boolean);
    const initialContainer = resolveGuideTarget(selector, "");
    if (!initialContainer) return {ok: false, reason: "missing"};
    const initialChips = Array.from(initialContainer.querySelectorAll("md-filter-chip, button[data-case-id], button.rel-case-chip"));
    if (initialChips.length === 0) return {ok: false, reason: "unsupported"};

    const chipKeys = initialChips.map((c, idx) => chipIdentityKey(c, idx));
    let touched = 0;
    for (let ci = 0; ci < chipKeys.length; ci++) {
      const container = await waitForGuideTarget(selector, "", 1500, abort$);
      if (!container) break;
      const liveChips = Array.from(container.querySelectorAll("md-filter-chip, button[data-case-id], button.rel-case-chip"));
      const chip = liveChips.find((c, idx) => chipIdentityKey(c, idx) === chipKeys[ci]) || liveChips[ci];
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
    const finalContainer = resolveGuideTarget(selector, "");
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

  function receiveDockUIGuide(ev) {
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

  async function executeDockUICommands(commands, abort$ = null) {
    if (!Array.isArray(commands) || commands.length === 0) return;
    const mySeq = ++dockGuideSeq;
    const isCancelled = () => mySeq !== dockGuideSeq || Boolean(abort$ && abort$.closed);
    hideGuideOverlay();
    dockGuideExecuting = true;
    let totalFilled = 0;
    let totalMissed = 0;
    let hasFollowupFeedback = false;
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
      if (cmd.type === "navigate" && cmd.path && cmd.path.startsWith("/")) {
        const navTarget = (typeof resolveLegacyProjectsRedirect === "function" && resolveLegacyProjectsRedirect(cmd.path)) || cmd.path;
        // A guide can open a form or switch a companion tab without changing the pathname.
        const target = new URL(canonicalWorkPath(navTarget), location.origin);
        const current = new URLSearchParams(location.search);
        const changedQuery = [...target.searchParams].some(([key, value]) => key !== "ws" && current.get(key) !== value);
        if (changedQuery || normalizeGuideNavPath(navTarget) !== normalizeGuideNavPath(appPath())) {
          if (!(await guideRacePromise(go(navTarget), 8000, abort$))) return;
          if (pending?.kind === "leave_dirty") return;
          if (isCancelled()) return;
          await guidePollUntil(() => !navInFlight, 5000, 80, abort$);
          if (isCancelled()) return;
          if (!(await guideAfterFrame(120, abort$))) return;
        }
      } else if (cmd.type === "fill") {
        const entries = (cmd.fields && typeof cmd.fields === "object" && Object.keys(cmd.fields).length > 0)
          ? Object.entries(cmd.fields)
              .map(([k, v]) => [normalizeGuideSelector(k), v])
              .filter(([k]) => Boolean(k))
              .sort((a, b) => fillFieldPriority(a[0]) - fillFieldPriority(b[0]))
          : (cmd.selector ? [[normalizeGuideSelector(cmd.selector), cmd.value ?? ""]] : []);
        let lastFilledEl = null;
        let sawRerender = false;
        const appliedScalarEntries = [];
        for (const [sel, val] of entries) {
          if (isCancelled()) return;
          await prepareFillContext(sel, abort$);
          if (isCancelled()) return;
          const el = await waitForGuideTarget(sel, "", 5000, abort$);
          if (isCancelled()) return;
          if (!el) {
            totalMissed++;
            continue;
          }
          openAncestorDetails(el);
          const chipContainer = isGuideChipContainer(el);
          const res = chipContainer
            ? await applyGuideChipContainer(sel, val, abort$)
            : applyGuideFillValue(el, val, sel);
          if (isCancelled()) return;
          if (res.ok) {
            totalFilled++;
            dockFilledPath = appPath();
            lastFilledEl = res.el || el;
            if (/^#prov-/.test(sel) && window.__nervProvisionBridge && typeof window.__nervProvisionBridge.afterFill === "function") {
              window.__nervProvisionBridge.afterFill();
            }
            if (!chipContainer && !el.hasAttribute("data-guide-json") && val != null && String(val) !== "") {
              appliedScalarEntries.push([sel, val]);
            }
            if (res.mayRerender) {
              sawRerender = true;
              if (!(await guideAfterFrame(140, abort$))) return;
            }
          } else {
            totalMissed++;
          }
        }
        if (sawRerender && appliedScalarEntries.length > 0 && !isCancelled()) {
          if (!(await guideAfterFrame(80, abort$))) return;
          if (isCancelled()) return;
          for (const [sel, val] of appliedScalarEntries) {
            const curEl = resolveGuideTarget(sel, "");
            if (!curEl) continue;
            const curTag = String(curEl.tagName || "").toUpperCase();
            if (curTag === "MD-OUTLINED-TEXT-FIELD" || curTag === "MD-FILLED-TEXT-FIELD" ||
                curTag === "INPUT" || curTag === "TEXTAREA") {
              const curVal = String(curEl.value ?? "");
              if (curVal !== String(val)) {
                applyGuideFillValue(curEl, val, sel);
              }
            }
          }
        }
        if (lastFilledEl && lastFilledEl.isConnected) {
          lastFilledEl.scrollIntoView({behavior: "auto", block: "center"});
        }
        if (cmd.message) {
          showToast(cmd.message);
          hasFollowupFeedback = true;
        }
      } else if (cmd.type === "scroll") {
        const el = await waitForGuideTarget(cmd.selector, cmd.target_id, 5000, abort$);
        if (isCancelled()) return;
        if (el) el.scrollIntoView({behavior: "auto", block: "center"});
        else showToast(t("guide.targetMissing", "안내 대상 항목이 현재 화면에 없습니다. 상태가 변경되었을 수 있습니다."));
      } else if (cmd.type === "highlight") {
        const el = await waitForGuideTarget(cmd.selector, cmd.target_id, 5000, abort$);
        if (isCancelled()) return;
        if (el) showGuideOverlay(el, {style: "pulse", abort$});
        else showToast(t("guide.highlightMissing", "강조할 항목이 현재 화면에 없습니다. 상태가 변경되었을 수 있습니다."));
      } else if (cmd.type === "attention") {
        hasFollowupFeedback = true;
        const style = cmd.style || "coachmark";
        if (style !== "pulse") attentionIdx++;
        const el = await waitForGuideTarget(cmd.selector, cmd.target_id, 5000, abort$);
        if (isCancelled()) return;
        if (el) {
          const outcome = await showGuideOverlay(el, {
            style,
            message: cmd.message || cmd.description,
            position: cmd.position,
            stepIndex: attentionIdx,
            stepTotal: attentionTotal,
            abort$
          });
          if (isCancelled() || (attentionTotal > 1 && outcome === "cancel")) {
            break;
          }
        } else {
          const fallbackMsg = cmd.message || cmd.description;
          showToast(fallbackMsg ? t("guide.targetMissingWithMsg", "{msg} (현재 화면에서 대상 항목을 찾을 수 없습니다)", {msg: fallbackMsg}) : t("guide.targetMissing", "안내 대상 항목이 현재 화면에 없습니다. 상태가 변경되었을 수 있습니다."));
        }
      } else if (cmd.type === "notify" && cmd.message) {
        hasFollowupFeedback = true;
        showToast(cmd.message);
      }
    }
    if (totalFilled > 0 && !hasFollowupFeedback) {
      const suffix = totalMissed > 0 ? t("guide.fillMissedSuffix", " ({n}개 항목은 현재 화면에서 찾지 못함)", {n: totalMissed}) : "";
      showToast(t("guide.fillSuccess", "입력 항목 {n}개를 채웠습니다. 내용을 확인한 뒤 직접 저장해 주세요.{suffix}", {n: totalFilled, suffix}));
    } else if (totalFilled === 0 && totalMissed > 0 && !hasFollowupFeedback) {
      showToast(t("guide.fillNoneFound", "입력할 항목을 현재 화면에서 찾지 못했습니다. 화면 상태를 확인해 주세요."));
    }
    } finally {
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
    const id = String(sectionId || "cases").trim().toLowerCase();
    const catalog = {
      inbox: [
        {selector: "#nerv-view", overview: true, msgKey: "shell.help.inbox.overview"},
        {selector: "#zone", msgKey: "shell.help.common.zone"},
        {selector: "#nerv-view .inbox-list, #nerv-view .flow-panel, #nerv-view section", msgKey: "shell.help.inbox.cards"},
      ],
      cases: [
        {selector: "#nerv-view", overview: true, msgKey: "shell.help.cases.overview"},
        {selector: "#new-case-goal, #cases-new-cta-btn, .work-tools", msgKey: "shell.help.cases.create"},
        {selector: "#agent-dock", msgKey: "shell.help.common.dock"},
      ],
      releases: [
        {selector: "#nerv-view", overview: true, msgKey: "shell.help.releases.overview"},
        {selector: "#nerv-view .rel-tabs, #nerv-view .flow-panel, #nerv-view section", msgKey: "shell.help.releases.pipeline"},
        {selector: "#refresh", msgKey: "shell.help.common.refresh"},
      ],
      hub: [
        {selector: "#nerv-view", overview: true, msgKey: "shell.help.hub.overview"},
        {selector: "#zone", msgKey: "shell.help.common.zone"},
        {selector: "#nerv-view .flow-panel, #nerv-view section", msgKey: "shell.help.hub.artifacts"},
      ],
      seats: [
        {selector: "#nerv-view", overview: true, msgKey: "shell.help.seats.overview"},
        {selector: "#nerv-view .seat-card, #nerv-view .flow-panel, #nerv-view section", msgKey: "shell.help.seats.config"},
        {selector: "#agent-dock", msgKey: "shell.help.common.dock"},
      ],
      agents: [
        {selector: "#nerv-view", overview: true, msgKey: "shell.help.agents.overview"},
        {selector: "#stream", msgKey: "shell.help.agents.stream"},
        {selector: "#nerv-view .flow-panel, #nerv-view section", msgKey: "shell.help.agents.runtimes"},
      ],
      cost: [
        {selector: "#nerv-view", overview: true, msgKey: "shell.help.cost.overview"},
        {selector: "#nerv-view .flow-panel, #nerv-view section", msgKey: "shell.help.cost.metrics"},
      ],
      settings: [
        {selector: "#nerv-view", overview: true, msgKey: "shell.help.settings.overview"},
        {selector: "#open-workspace-provision-btn, #workspace-form, #nerv-view .workspace-config-panel", msgKey: "shell.help.settings.workspaces"},
        {selector: "#nerv-view .flow-panel, #nerv-view section", msgKey: "shell.help.settings.runtime"},
      ],
      projects: [
        {selector: "#nerv-view", overview: true, msgKey: "shell.help.projects.overview"},
        {selector: "#nerv-view .flow-panel, #nerv-view section", msgKey: "shell.help.projects.stages"},
      ],
    };
    return (catalog[id] || catalog.cases).slice();
  }

  let screenHelpTourRunning = false;
  async function executeScreenHelpTour(resolved, abort$ = null) {
    if (!Array.isArray(resolved) || !resolved.length) return;
    screenHelpTourRunning = true;
    try {
      for (let i = 0; i < resolved.length; i++) {
        if (abort$ && abort$.closed) break;
        const {el, item} = resolved[i];
        const outcome = await showGuideOverlay(el, {
          style: "spotlight",
          overview: Boolean(item.overview),
          stepIndex: i + 1,
          stepTotal: resolved.length,
          message: t(item.msgKey, item.msgKey),
          abort$
        });
        if (outcome === "cancel" || (abort$ && abort$.closed)) break;
      }
    } finally {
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
    const steps = buildScreenHelpTourSteps(curMenu?.id || "cases");
    const resolved = [];
    for (const item of steps) {
      const el = document.querySelector(item.selector);
      if (el && !el.hidden) {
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

