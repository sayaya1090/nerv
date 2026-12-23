  function showGuideOverlay(el, opts = {}) {
    hideGuideOverlay();
    const target = revealAndCheckVisible(el);
    if (!target) return Promise.resolve("next");
    const style = opts.style || "coachmark";
    const initRect = target.getBoundingClientRect();
    const scrollBlock = initRect.height > window.innerHeight * 0.7 ? "start" : "center";
    target.scrollIntoView({behavior: "auto", block: scrollBlock, inline: "nearest"});
    if (style === "pulse") {
      target.classList.remove("dock-highlight");
      void target.offsetWidth;
      target.classList.add("dock-highlight");
      setTimeout(() => target.classList.remove("dock-highlight"), 2400);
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
      window.addEventListener("resize", positionAll);
      window.addEventListener("scroll", positionAll, true);
      document.addEventListener("keydown", onKey);
      root.addEventListener("click", onOutside);

      activeGuideCleanup = () => {
        disposed = true;
        if (rafId) cancelAnimationFrame(rafId);
        if (ro) ro.disconnect();
        if (mo) mo.disconnect();
        window.removeEventListener("resize", positionAll);
        window.removeEventListener("scroll", positionAll, true);
        document.removeEventListener("keydown", onKey);
        root.remove();
        finish("cancel");
      };
    });
  }

  async function waitForGuideTarget(selector, targetId, timeoutMs = 5000) {
    const start = Date.now();
    while (Date.now() - start < timeoutMs) {
      if (!navInFlight) {
        const el = resolveGuideTarget(selector, targetId);
        if (el) return el;
      }
      await new Promise(r => setTimeout(r, 100));
    }
    return resolveGuideTarget(selector, targetId);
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

  async function prepareFillContext(selector) {
    if (!selector) return;
    // Automatically prepare provisioning wizard step & auto-select fork module when filling #prov-* fields
    if (/^#prov-/.test(selector)) {
      if (!$("nerv-provision-overlay") && (appPath() === "/workspaces/new" || appPath() === "/setup")) {
        if (typeof syncProvisionRoute === "function") syncProvisionRoute(appPath());
        await new Promise(r => setTimeout(r, 80));
      }
      if (window.__nervProvisionBridge && typeof window.__nervProvisionBridge.prepareForSelector === "function") {
        window.__nervProvisionBridge.prepareForSelector(selector);
        await new Promise(r => requestAnimationFrame(() => setTimeout(r, 40)));
      }
    }
    // Automatically navigate to the dedicated stage/release form route when filling #proj-* or #new-rel-* fields
    if (/^#proj-/.test(selector) && appPath().startsWith("/releases") && !$("proj-form")) {
      await Promise.race([Promise.resolve(go("/releases/stages/new")).catch(() => {}), new Promise(r => setTimeout(r, 5000))]);
      await new Promise(r => setTimeout(r, 120));
    }
    if (/^#new-rel-/.test(selector) && appPath().startsWith("/releases") && !$("submit-new-release")) {
      await Promise.race([Promise.resolve(go("/releases/new")).catch(() => {}), new Promise(r => setTimeout(r, 5000))]);
      await new Promise(r => setTimeout(r, 120));
    }
    // Automatically navigate to /seats and open seat-switch-box when filling a specific seat card
    const seatCardMatch = selector.match(/\[data-seat-card=["']?([^"'\]]+)["']?\]/);
    if (seatCardMatch) {
      if (!appPath().startsWith("/companions") && !appPath().startsWith("/seats")) {
        await Promise.race([Promise.resolve(go("/companions")).catch(() => {}), new Promise(r => setTimeout(r, 5000))]);
        await new Promise(r => setTimeout(r, 120));
      }
      const cardStart = Date.now();
      while (Date.now() - cardStart < 2500) {
        const card = document.querySelector(`[data-seat-card="${seatCardMatch[1]}"]`);
        if (card) {
          const editBox = card.querySelector("details.seat-switch-box");
          if (editBox && !editBox.open) editBox.open = true;
          break;
        }
        await new Promise(r => setTimeout(r, 80));
      }
    }
    // Wait for async workspace/user chip sets and workspace-role selects on /settings to finish hydrating before filling
    if (/^#(workspace-|seat-owners|user-workspaces)/.test(selector) && appPath() === "/settings") {
      const start = Date.now();
      while (Date.now() - start < 2500) {
        const seatsBox = $("workspace-seats");
        const reposBox = $("workspace-repos");
        const userWsBox = $("user-workspaces");
        const ready =
          (seatsBox && seatsBox.querySelector("md-filter-chip, .panel-sub")) ||
          (reposBox && reposBox.querySelector("md-filter-chip, .panel-sub")) ||
          (userWsBox && userWsBox.querySelector("md-outlined-select[data-workspace], select[data-workspace]"));
        if (ready) break;
        await new Promise(r => setTimeout(r, 100));
      }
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

    el.classList.remove("dock-filled");
    void el.offsetWidth;
    el.classList.add("dock-filled");
    setTimeout(() => el.classList.remove("dock-filled"), 3000);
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

  async function applyGuideChipContainer(selector, rawValue) {
    const val = rawValue == null ? "" : String(rawValue);
    const wanted = val.split(",").map(s => s.trim().toLowerCase()).filter(Boolean);
    const initialContainer = resolveGuideTarget(selector, "");
    if (!initialContainer) return {ok: false, reason: "missing"};
    const initialChips = Array.from(initialContainer.querySelectorAll("md-filter-chip, button[data-case-id], button.rel-case-chip"));
    if (initialChips.length === 0) return {ok: false, reason: "unsupported"};

    const chipKeys = initialChips.map((c, idx) => chipIdentityKey(c, idx));
    let touched = 0;
    for (let ci = 0; ci < chipKeys.length; ci++) {
      const container = await waitForGuideTarget(selector, "", 1500);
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
          await new Promise(r => setTimeout(r, 90));
        }
      }
    }
    const finalContainer = resolveGuideTarget(selector, "");
    if (finalContainer) {
      finalContainer.classList.remove("dock-filled");
      void finalContainer.offsetWidth;
      finalContainer.classList.add("dock-filled");
      setTimeout(() => finalContainer.classList.remove("dock-filled"), 3000);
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
    const s = String(raw || "").trim().split(/[?#]/)[0];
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
    const scheduledSeq = typeof dockGuideSeq !== "undefined" ? dockGuideSeq : 0;
    dockGuideLiveChain = dockGuideLiveChain
      .then(() => {
        if (scheduledSeq && typeof dockGuideSeq !== "undefined" && scheduledSeq !== dockGuideSeq) return;
        return executeDockUICommands(remaining);
      })
      .catch(() => {});
    return true;
  }

  async function executeDockUICommands(commands) {
    if (!Array.isArray(commands) || commands.length === 0) return;
    const mySeq = ++dockGuideSeq;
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
      if (mySeq !== dockGuideSeq) return;
    }
    for (let i = 0; i < commands.length; i++) {
      if (mySeq !== dockGuideSeq) return;
      const cmd = commands[i];
      if (!cmd || !cmd.type) continue;
      if (cmd.type === "navigate" && cmd.path && cmd.path.startsWith("/")) {
        if (normalizeGuideNavPath(cmd.path) !== normalizeGuideNavPath(appPath())) {
          const navPromise = Promise.resolve(go(cmd.path)).catch(() => {});
          await Promise.race([navPromise, new Promise(r => setTimeout(r, 8000))]);
          const waitStart = Date.now();
          while (navInFlight && Date.now() - waitStart < 5000) {
            await new Promise(r => setTimeout(r, 80));
          }
          await new Promise(r => requestAnimationFrame(() => setTimeout(r, 120)));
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
          await prepareFillContext(sel);
          const el = await waitForGuideTarget(sel, "");
          if (!el) {
            totalMissed++;
            continue;
          }
          openAncestorDetails(el);
          const chipContainer = isGuideChipContainer(el);
          const res = chipContainer
            ? await applyGuideChipContainer(sel, val)
            : applyGuideFillValue(el, val, sel);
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
              await new Promise(r => requestAnimationFrame(() => setTimeout(r, 140)));
            }
          } else {
            totalMissed++;
          }
        }
        if (sawRerender && appliedScalarEntries.length > 0 && mySeq === dockGuideSeq) {
          await new Promise(r => requestAnimationFrame(() => setTimeout(r, 80)));
          if (mySeq !== dockGuideSeq) return;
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
        const el = await waitForGuideTarget(cmd.selector, cmd.target_id);
        if (el) el.scrollIntoView({behavior: "auto", block: "center"});
        else showToast("안내 대상 항목이 현재 화면에 없습니다. 상태가 변경되었을 수 있습니다.");
      } else if (cmd.type === "highlight") {
        const el = await waitForGuideTarget(cmd.selector, cmd.target_id);
        if (el) showGuideOverlay(el, {style: "pulse"});
        else showToast("강조할 항목이 현재 화면에 없습니다. 상태가 변경되었을 수 있습니다.");
      } else if (cmd.type === "attention") {
        hasFollowupFeedback = true;
        const style = cmd.style || "coachmark";
        if (style !== "pulse") attentionIdx++;
        const el = await waitForGuideTarget(cmd.selector, cmd.target_id);
        if (el) {
          const outcome = await showGuideOverlay(el, {
            style,
            message: cmd.message || cmd.description,
            position: cmd.position,
            stepIndex: attentionIdx,
            stepTotal: attentionTotal
          });
          if (attentionTotal > 1 && outcome === "cancel") {
            break;
          }
        } else {
          const fallbackMsg = cmd.message || cmd.description;
          showToast(fallbackMsg ? `${fallbackMsg} (현재 화면에서 대상 항목을 찾을 수 없습니다)` : "안내 대상 항목이 현재 화면에 없습니다. 상태가 변경되었을 수 있습니다.");
        }
      } else if (cmd.type === "notify" && cmd.message) {
        hasFollowupFeedback = true;
        showToast(cmd.message);
      }
    }
    if (totalFilled > 0 && !hasFollowupFeedback) {
      const suffix = totalMissed > 0 ? ` (${totalMissed}개 항목은 현재 화면에서 찾지 못함)` : "";
      showToast(`입력 항목 ${totalFilled}개를 채웠습니다. 내용을 확인한 뒤 직접 저장해 주세요.${suffix}`);
    } else if (totalFilled === 0 && totalMissed > 0 && !hasFollowupFeedback) {
      showToast("입력할 항목을 현재 화면에서 찾지 못했습니다. 화면 상태를 확인해 주세요.");
    }
    } finally {
      if (mySeq === dockGuideSeq) {
        dockGuideExecuting = false;
        if (dockAutoCollapsed && !hasFillCmd && totalFilled === 0) {
          restoreDockAfterGuide();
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
        {selector: "#new-case-title, #nerv-view form, #nerv-view .flow-panel", msgKey: "shell.help.cases.create"},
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
    screenHelpTourRunning = true;
    try {
      for (let i = 0; i < resolved.length; i++) {
        const {el, item} = resolved[i];
        const outcome = await showGuideOverlay(el, {
          style: "spotlight",
          overview: Boolean(item.overview),
          stepIndex: i + 1,
          stepTotal: resolved.length,
          message: t(item.msgKey, item.msgKey),
        });
        if (outcome === "cancel") break;
      }
    } finally {
      screenHelpTourRunning = false;
    }
  }

  let mermaidLoaderPromise = null;
  let mermaidRenderSeq = 0;

  function ensureMermaid() {
    if (window.mermaid) return Promise.resolve(window.mermaid);
    if (mermaidLoaderPromise) return mermaidLoaderPromise;
    mermaidLoaderPromise = new Promise((resolve, reject) => {
      const s = document.createElement("script");
      s.src = BASE + "/vendor/mermaid.min.js";
      s.async = true;
      s.onload = () => {
        if (window.mermaid) resolve(window.mermaid);
        else reject(new Error("mermaid unavailable"));
      };
      s.onerror = () => reject(new Error("failed to load mermaid"));
      document.head.append(s);
    });
    return mermaidLoaderPromise;
  }

  function parseSvgNaturalSize(svgEl) {
    if (!svgEl) return {w: 0, h: 0};
    const vb = svgEl.getAttribute("viewBox");
    if (vb) {
      const parts = vb.trim().split(/[\s,]+/).map(Number);
      if (parts.length === 4 && parts[2] > 0 && parts[3] > 0) {
        return {w: parts[2], h: parts[3]};
      }
    }
    const w = parseFloat(svgEl.getAttribute("width")) || 0;
    const h = parseFloat(svgEl.getAttribute("height")) || 0;
    return {w, h};
  }

  function openMermaidModal(svgText, title = "") {
    if (!svgText) return;
    const backdrop = document.createElement("div");
    backdrop.className = "mermaid-modal-backdrop";
    backdrop.setAttribute("role", "dialog");
    backdrop.setAttribute("aria-modal", "true");
    backdrop.setAttribute("aria-label", title || t("shell.mermaid.modalAria", "Mermaid 다이어그램 확대 보기"));

    const modal = document.createElement("div");
    modal.className = "mermaid-modal";

    const head = document.createElement("header");
    head.className = "mermaid-modal-head";
    const heading = document.createElement("strong");
    heading.textContent = title || t("shell.mermaid.title", "Mermaid 다이어그램");

    const controls = document.createElement("div");
    controls.className = "mermaid-modal-controls";
    const zoomOutBtn = document.createElement("button");
    zoomOutBtn.type = "button";
    zoomOutBtn.className = "dock-icon-btn";
    zoomOutBtn.textContent = "−";
    zoomOutBtn.title = t("shell.mermaid.zoomOut", "축소");

    const zoomResetBtn = document.createElement("button");
    zoomResetBtn.type = "button";
    zoomResetBtn.className = "dock-icon-btn";
    zoomResetBtn.textContent = "100%";
    zoomResetBtn.title = t("shell.mermaid.zoomReset", "원래 크기 (100%)");

    const zoomFitBtn = document.createElement("button");
    zoomFitBtn.type = "button";
    zoomFitBtn.className = "dock-icon-btn";
    zoomFitBtn.textContent = t("shell.mermaid.fit", "맞춤");
    zoomFitBtn.title = t("shell.mermaid.fitTitle", "화면에 맞추기");

    const zoomInBtn = document.createElement("button");
    zoomInBtn.type = "button";
    zoomInBtn.className = "dock-icon-btn";
    zoomInBtn.textContent = "+";
    zoomInBtn.title = t("shell.mermaid.zoomIn", "확대");

    const closeBtn = document.createElement("button");
    closeBtn.type = "button";
    closeBtn.className = "dock-icon-btn";
    closeBtn.textContent = t("shell.mermaid.close", "닫기");

    controls.append(zoomOutBtn, zoomResetBtn, zoomFitBtn, zoomInBtn, closeBtn);
    head.append(heading, controls);

    const stage = document.createElement("div");
    stage.className = "mermaid-modal-stage";
    const canvas = document.createElement("div");
    canvas.className = "mermaid-modal-canvas";
    canvas.innerHTML = svgText;
    const svgEl = canvas.querySelector("svg");
    const natural = parseSvgNaturalSize(svgEl);
    if (svgEl && natural.w > 0 && natural.h > 0) {
      svgEl.removeAttribute("width");
      svgEl.removeAttribute("height");
      svgEl.style.maxWidth = "none";
      svgEl.style.width = `${Math.round(natural.w)}px`;
      svgEl.style.height = `${Math.round(natural.h)}px`;
    }
    stage.append(canvas);

    modal.append(head, stage);
    backdrop.append(modal);

    let scale = 1;
    let panX = 0;
    let panY = 0;
    const applyTransform = () => {
      canvas.style.transform = `translate(${panX}px, ${panY}px) scale(${scale})`;
      zoomResetBtn.textContent = `${Math.round(scale * 100)}%`;
    };
    const setScale = next => {
      scale = Math.max(0.25, Math.min(4.0, Math.round(next * 100) / 100));
      applyTransform();
    };
    const fitToStage = () => {
      panX = 0;
      panY = 0;
      if (natural.w > 0 && natural.h > 0) {
        const stageW = Math.max(320, stage.clientWidth - 64);
        const stageH = Math.max(240, stage.clientHeight - 64);
        const fit = Math.min(stageW / natural.w, stageH / natural.h, 1.5);
        scale = Math.max(0.35, Math.min(2.5, Math.round(fit * 100) / 100));
      } else {
        scale = 1;
      }
      applyTransform();
    };
    zoomOutBtn.onclick = () => setScale(scale - 0.2);
    zoomInBtn.onclick = () => setScale(scale + 0.2);
    zoomResetBtn.onclick = () => { scale = 1; panX = 0; panY = 0; applyTransform(); };
    zoomFitBtn.onclick = fitToStage;

    stage.addEventListener("wheel", e => {
      e.preventDefault();
      const delta = e.deltaY < 0 ? 0.15 : -0.15;
      setScale(scale + delta);
    }, {passive: false});

    let dragging = false;
    let dragX = 0;
    let dragY = 0;
    stage.addEventListener("mousedown", e => {
      dragging = true;
      dragX = e.clientX - panX;
      dragY = e.clientY - panY;
      stage.classList.add("panning");
    });
    const onMove = e => {
      if (!dragging) return;
      panX = e.clientX - dragX;
      panY = e.clientY - dragY;
      applyTransform();
    };
    const onUp = () => {
      dragging = false;
      stage.classList.remove("panning");
    };
    const close = () => {
      document.removeEventListener("keydown", onKey);
      window.removeEventListener("mousemove", onMove);
      window.removeEventListener("mouseup", onUp);
      backdrop.remove();
    };
    const onKey = e => { if (e.key === "Escape") close(); };
    closeBtn.onclick = close;
    backdrop.addEventListener("click", e => { if (e.target === backdrop) close(); });
    document.addEventListener("keydown", onKey);
    window.addEventListener("mousemove", onMove);
    window.addEventListener("mouseup", onUp);

    document.body.append(backdrop);
    fitToStage();
  }

  function createMermaidBlock(source, title = "", opts = {}) {
    const scrollDock = opts.scrollDock !== false;
    const wrap = document.createElement("div");
    wrap.className = "dock-mermaid-wrap";
    const head = document.createElement("div");
    head.className = "dock-mermaid-head";
    const label = document.createElement("span");
    label.textContent = title || t("shell.mermaid.title", "Mermaid 다이어그램");
    const headBtns = document.createElement("div");
    headBtns.className = "dock-mermaid-btns";
    const expandBtn = document.createElement("button");
    expandBtn.type = "button";
    expandBtn.className = "dock-mermaid-toggle";
    expandBtn.textContent = t("shell.mermaid.zoomIn", "확대");
    expandBtn.hidden = true;
    const toggleBtn = document.createElement("button");
    toggleBtn.type = "button";
    toggleBtn.className = "dock-mermaid-toggle";
    toggleBtn.textContent = t("shell.mermaid.viewCode", "코드 보기");
    headBtns.append(expandBtn, toggleBtn);
    head.append(label, headBtns);

    const canvas = document.createElement("div");
    canvas.className = "dock-mermaid-canvas";
    canvas.textContent = t("shell.mermaid.rendering", "다이어그램을 렌더링하는 중...");
    let renderedSvg = "";

    const pre = document.createElement("pre");
    pre.className = "dock-mermaid-source";
    pre.hidden = true;
    const code = document.createElement("code");
    code.textContent = source;
    pre.append(code);

    toggleBtn.onclick = () => {
      const showSource = pre.hidden;
      pre.hidden = !showSource;
      canvas.hidden = showSource;
      toggleBtn.textContent = showSource ? t("shell.mermaid.viewDiagram", "다이어그램 보기") : t("shell.mermaid.viewCode", "코드 보기");
    };
    const openModal = () => { if (renderedSvg) openMermaidModal(renderedSvg, title || t("shell.mermaid.title", "Mermaid 다이어그램")); };
    expandBtn.onclick = openModal;
    canvas.onclick = openModal;

    wrap.append(head, canvas, pre);

    let renderStarted = false;
    const runRender = () => {
      if (renderStarted) return;
      renderStarted = true;
      let id = "";
      ensureMermaid()
        .then(async mmd => {
          const isDark = document.documentElement.dataset.theme === "dark" ||
            (!document.documentElement.dataset.theme && window.matchMedia?.("(prefers-color-scheme: dark)")?.matches);
          const fontFamily = (getComputedStyle(document.documentElement).getPropertyValue("--nerv-font-sans") || "").trim()
            || 'Inter, "Apple SD Gothic Neo", "Malgun Gothic", sans-serif';
          mmd.initialize({
            startOnLoad: false,
            securityLevel: "strict",
            suppressErrorRendering: true,
            theme: isDark ? "dark" : "default",
            fontFamily,
            flowchart: { useMaxWidth: false, htmlLabels: true },
            sequence: { useMaxWidth: false },
            state: { useMaxWidth: false },
            class: { useMaxWidth: false },
            er: { useMaxWidth: false },
            themeVariables: {
              fontFamily
            }
          });
          if (typeof mmd.parse === "function") {
            const valid = await mmd.parse(source, {suppressErrors: true});
            if (!valid) throw new Error("invalid mermaid syntax");
          }
          id = "dock-mmd-" + (++mermaidRenderSeq);
          const out = await mmd.render(id, source);
          const svgText = typeof out === "string" ? out : out?.svg || "";
          if (!svgText || /Syntax error in text/i.test(svgText)) throw new Error("invalid mermaid svg");
          renderedSvg = svgText;
          canvas.innerHTML = svgText;
          const svgEl = canvas.querySelector("svg");
          const natural = parseSvgNaturalSize(svgEl);
          if (svgEl && natural.w > 0 && natural.h > 0) {
            const availW = Math.max(260, (canvas.clientWidth || 340) - 24);
            const targetW = natural.w <= availW
              ? Math.round(natural.w)
              : Math.min(Math.round(natural.w), Math.max(availW, Math.round(natural.w * 0.72)));
            const targetH = Math.round(targetW * (natural.h / natural.w));
            svgEl.removeAttribute("width");
            svgEl.removeAttribute("height");
            svgEl.style.maxWidth = "none";
            svgEl.style.width = `${targetW}px`;
            svgEl.style.height = `${targetH}px`;
            canvas.classList.toggle("scrollable", targetW > availW);
          }
          canvas.classList.add("zoomable");
          canvas.title = canvas.classList.contains("scrollable")
            ? "가로 스크롤 또는 클릭하여 크게 보기 (확대/축소 가능)"
            : "클릭하여 크게 보기 (확대/축소 가능)";
          expandBtn.hidden = false;
          if (scrollDock) scrollDockToBottom(false);
        })
        .catch(() => {
          canvas.hidden = true;
          pre.hidden = false;
          toggleBtn.hidden = true;
          if (scrollDock) scrollDockToBottom(false);
        })
        .finally(() => {
          if (id) {
            document.getElementById("d" + id)?.remove();
            const orphan = document.getElementById(id);
            if (orphan && !canvas.contains(orphan)) orphan.remove();
          }
        });
    };

    const scheduleRender = () => {
      const closedDetails = wrap.closest?.("details:not([open])");
      if (closedDetails) {
        const onToggle = () => {
          if (closedDetails.open) {
            closedDetails.removeEventListener("toggle", onToggle);
            scheduleRender();
          }
        };
        closedDetails.addEventListener("toggle", onToggle);
        return;
      }
      runRender();
    };
    queueMicrotask(scheduleRender);
    return wrap;
  }

  function renderMermaid(parent, source, title = "") {
    if (!parent) return;
    parent.append(createMermaidBlock(String(source || ""), String(title || ""), {scrollDock: false}));
  }

  function isSafeMarkdownHref(href) {
    const u = String(href || "").trim();
    if (!u) return false;
    if (u.startsWith("/") || u.startsWith("#")) return true;
    const lower = u.toLowerCase();
    return lower.startsWith("https://") || lower.startsWith("http://") || lower.startsWith("mailto:");
  }

  function isToolCallLine(trimmed) {
    return trimmed.startsWith("[tool] ") || trimmed.startsWith("[tool:fail] ") || trimmed.startsWith("[cmd] ") || trimmed.startsWith("[council]") || trimmed.startsWith("[compaction:") || trimmed.startsWith("[subagent:");
  }

  function splitMdToolLine(line) {
    let tag = "tool";
    let rest = line;
    if (line.startsWith("[tool:fail] ")) {
      tag = "tool:fail";
      rest = line.slice(12).trim();
    } else if (line.startsWith("[tool] ")) {
      tag = "tool";
      rest = line.slice(7).trim();
    } else if (line.startsWith("[cmd] ")) {
      tag = "cmd";
      rest = line.slice(6).trim();
    } else if (line.startsWith("[compaction:start]")) {
      tag = "compaction";
      rest = "↯ " + t("dock.compacting", "컨텍스트 압축 중") + (line.slice(18).trim() ? " | " + line.slice(18).trim() : "");
    } else if (line.startsWith("[compaction:done]")) {
      tag = "compaction";
      rest = "↯ " + t("dock.compacted", "컨텍스트 압축 완료") + (line.slice(17).trim() ? " | " + line.slice(17).trim() : "");
    } else if (line.startsWith("[subagent:start]")) {
      tag = "subagent";
      rest = line.slice(16).trim();
    } else if (line.startsWith("[subagent:done]")) {
      tag = "subagent:done";
      rest = line.slice(15).trim();
    } else if (line.startsWith("[subagent:fail]")) {
      tag = "subagent:fail";
      rest = line.slice(15).trim();
    } else if (line.startsWith("[council")) {
      const close = line.indexOf("]");
      if (close > 1) {
        tag = line.slice(1, close);
        rest = line.slice(close + 1).trim();
      }
    }
    let name = rest;
    let detail = "";
    const pipe = rest.indexOf(" | ");
    if (pipe > 0) {
      name = rest.slice(0, pipe).trim();
      detail = rest.slice(pipe + 3).trim();
    }
    return [tag, name, detail];
  }

  function renderMdToolArgs(parent, rawArgs) {
    const trimmed = String(rawArgs || "").trim();
    if (trimmed.startsWith("{") && trimmed.endsWith("}")) {
      try {
        const parsed = JSON.parse(trimmed);
        if (parsed && typeof parsed === "object" && !Array.isArray(parsed)) {
          const keys = Object.keys(parsed);
          if (keys.length > 0) {
            const grid = document.createElement("div");
            grid.className = "md-tool-args-grid";
            for (const key of keys) {
              const val = parsed[key];
              const valStr = typeof val === "string" ? val : JSON.stringify(val);
              const kEl = document.createElement("span");
              kEl.className = "md-tool-argk";
              kEl.textContent = key;
              const vEl = document.createElement("pre");
              vEl.className = valStr.includes("\n") || valStr.length > 80 ? "md-tool-argv tall" : "md-tool-argv";
              vEl.textContent = valStr;
              grid.append(kEl, vEl);
            }
            parent.append(grid);
            return;
          }
        }
      } catch {}
    }
    const pre = document.createElement("pre");
    pre.className = "md-tool-args";
    pre.textContent = trimmed;
    parent.append(pre);
  }

  function renderMdSingleToolCall(parent, line) {
    const [tag, name, detail] = splitMdToolLine(line);
    const details = document.createElement("details");
    details.className = "md-tool-call";
    const summary = document.createElement("summary");
    summary.className = "md-tool-summary";
    const tagEl = document.createElement("span");
    tagEl.className = "md-tool-tag";
    tagEl.textContent = tag;
    const nameEl = document.createElement("span");
    nameEl.className = "md-tool-name";
    nameEl.textContent = name;
    summary.append(tagEl, nameEl);
    if (detail) {
      const prevEl = document.createElement("span");
      prevEl.className = "md-tool-preview";
      prevEl.textContent = detail;
      summary.append(prevEl);
      const body = document.createElement("div");
      body.className = "md-tool-body";
      renderMdToolArgs(body, detail);
      details.append(summary, body);
    } else {
      details.append(summary);
    }
    parent.append(details);
  }

  function renderMdToolCalls(parent, toolLines) {
    if (!toolLines || toolLines.length === 0) return;
    if (toolLines.length <= 4) {
      for (const line of toolLines) renderMdSingleToolCall(parent, line);
      return;
    }
    const details = document.createElement("details");
    details.className = "md-tool-call";
    const summary = document.createElement("summary");
    summary.className = "md-tool-summary";
    const nameEl = document.createElement("span");
    nameEl.className = "md-tool-name";
    nameEl.textContent = `${t("md.toolCalls", "도구 호출 ")}${toolLines.length}${t("md.toolCallsUnit", "건")}`;
    const previewNames = toolLines.slice(0, 3).map(l => splitMdToolLine(l)[1]).join(", ") + (toolLines.length > 3 ? " ..." : "");
    const prevEl = document.createElement("span");
    prevEl.className = "md-tool-preview";
    prevEl.textContent = previewNames;
    summary.append(nameEl, prevEl);
    const body = document.createElement("div");
    body.className = "md-tool-body";
    for (const line of toolLines) renderMdSingleToolCall(body, line);
    details.append(summary, body);
    parent.append(details);
  }

  function splitToolCallSegments(raw) {
    const rawLines = String(raw || "").replace(/\r\n/g, "\n").replace(/\r/g, "\n").split("\n");
    const lines = [];
    let fenceScan = false;
    for (const rl of rawLines) {
      if (/^(`{3,}|~{3,})/.test(rl.trim())) {
        fenceScan = !fenceScan;
        lines.push(rl);
        continue;
      }
      if (!fenceScan) {
        const unglued = rl.replace(
          /([^\n])(\[(?:tool:fail|tool|cmd)\]\s)/g,
          "$1\n$2"
        );
        for (const sub of unglued.split("\n")) lines.push(sub);
      } else {
        lines.push(rl);
      }
    }
    const segments = [];
    let mdBuf = [];
    let inFence = false;
    let i = 0;
    const flushMd = () => {
      if (mdBuf.length > 0) {
        segments.push({ kind: "md", text: mdBuf.join("\n") });
        mdBuf = [];
      }
    };
    while (i < lines.length) {
      const line = lines[i];
      const trimmed = line.trim();
      if (/^(`{3,}|~{3,})/.test(trimmed)) {
        inFence = !inFence;
        mdBuf.push(line);
        i++;
        continue;
      }
      if (!inFence && isToolCallLine(trimmed)) {
        flushMd();
        const toolLines = [];
        while (i < lines.length) {
          const tl = lines[i].trim();
          if (isToolCallLine(tl)) {
            toolLines.push(tl);
            i++;
          } else if (!tl && i + 1 < lines.length && isToolCallLine(lines[i + 1].trim())) {
            i++;
          } else {
            break;
          }
        }
        segments.push({ kind: "tools", lines: toolLines });
        continue;
      }
      mdBuf.push(line);
      i++;
    }
    flushMd();
    return segments;
  }

  function renderMarkedInline(parent, tokens) {
    if (!Array.isArray(tokens)) return;
    for (const tok of tokens) {
      if (!tok) continue;
      switch (tok.type) {
        case "text":
          if (Array.isArray(tok.tokens) && tok.tokens.length > 0) {
            renderMarkedInline(parent, tok.tokens);
          } else {
            parent.append(document.createTextNode(tok.text ?? tok.raw ?? ""));
          }
          break;
        case "escape":
          parent.append(document.createTextNode(tok.text ?? ""));
          break;
        case "strong": {
          const el = document.createElement("strong");
          if (Array.isArray(tok.tokens) && tok.tokens.length > 0) renderMarkedInline(el, tok.tokens);
          else el.textContent = tok.text ?? "";
          parent.append(el);
          break;
        }
        case "em": {
          const el = document.createElement("em");
          if (Array.isArray(tok.tokens) && tok.tokens.length > 0) renderMarkedInline(el, tok.tokens);
          else el.textContent = tok.text ?? "";
          parent.append(el);
          break;
        }
        case "del": {
          const el = document.createElement("del");
          el.className = "md-del";
          if (Array.isArray(tok.tokens) && tok.tokens.length > 0) renderMarkedInline(el, tok.tokens);
          else el.textContent = tok.text ?? "";
          parent.append(el);
          break;
        }
        case "codespan": {
          const el = document.createElement("code");
          el.className = "md-inline-code";
          el.textContent = tok.text ?? "";
          parent.append(el);
          break;
        }
        case "br":
          parent.append(document.createElement("br"));
          break;
        case "link": {
          const href = String(tok.href || "").trim();
          if (isSafeMarkdownHref(href)) {
            const a = document.createElement("a");
            a.className = "md-link";
            a.href = href;
            if (tok.title) a.title = String(tok.title);
            if (/^https?:\/\//i.test(href)) {
              a.target = "_blank";
              a.rel = "noopener noreferrer";
            }
            if (Array.isArray(tok.tokens) && tok.tokens.length > 0) renderMarkedInline(a, tok.tokens);
            else a.textContent = tok.text || href;
            parent.append(a);
          } else if (Array.isArray(tok.tokens) && tok.tokens.length > 0) {
            renderMarkedInline(parent, tok.tokens);
          } else {
            parent.append(document.createTextNode(tok.text || tok.raw || ""));
          }
          break;
        }
        case "image": {
          const href = String(tok.href || "").trim();
          if (isSafeMarkdownHref(href) && !href.toLowerCase().startsWith("mailto:")) {
            const img = document.createElement("img");
            img.className = "md-img";
            img.src = href;
            img.alt = String(tok.text || "");
            if (tok.title) img.title = String(tok.title);
            parent.append(img);
          } else {
            parent.append(document.createTextNode(tok.text ? `[${tok.text}]` : ""));
          }
          break;
        }
        case "checkbox":
          break;
        case "html":
          parent.append(document.createTextNode(tok.raw ?? tok.text ?? ""));
          break;
        default:
          if (Array.isArray(tok.tokens) && tok.tokens.length > 0) {
            renderMarkedInline(parent, tok.tokens);
          } else if (tok.text || tok.raw) {
            parent.append(document.createTextNode(tok.text ?? tok.raw ?? ""));
          }
          break;
      }
    }
  }

  function renderMarkedBlocks(parent, tokens, opts = {}) {
    if (!Array.isArray(tokens)) return;
    for (const tok of tokens) {
      if (!tok || tok.type === "space" || tok.type === "def") continue;
      switch (tok.type) {
        case "hr": {
          const hr = document.createElement("hr");
          hr.className = "md-hr";
          parent.append(hr);
          break;
        }
        case "heading": {
          const level = Math.max(1, Math.min(6, Number(tok.depth) || 1));
          const tag = level <= 2 ? "h3" : (level === 3 ? "h4" : "h5");
          const h = document.createElement(tag);
          h.className = "md-heading";
          h.dataset.level = String(level);
          if (Array.isArray(tok.tokens) && tok.tokens.length > 0) renderMarkedInline(h, tok.tokens);
          else h.textContent = tok.text ?? "";
          parent.append(h);
          break;
        }
        case "code": {
          const lang = String(tok.lang || "").trim().split(/\s+/)[0] || "";
          const codeText = String(tok.text || "");
          if (lang.toLowerCase() === "mermaid" || lang.toLowerCase() === "mmd") {
            parent.append(createMermaidBlock(codeText, "", { scrollDock: Boolean(opts.scrollDock) }));
          } else {
            const pre = document.createElement("pre");
            pre.className = "md-code-block";
            if (lang) pre.dataset.lang = lang;
            const code = document.createElement("code");
            if (lang) code.dataset.lang = lang;
            code.textContent = codeText;
            pre.append(code);
            parent.append(pre);
          }
          break;
        }
        case "blockquote": {
          const bq = document.createElement("blockquote");
          bq.className = "md-quote";
          if (Array.isArray(tok.tokens) && tok.tokens.length > 0) {
            renderMarkedBlocks(bq, tok.tokens, opts);
          } else {
            bq.textContent = tok.text ?? "";
          }
          parent.append(bq);
          break;
        }
        case "list": {
          const listEl = document.createElement(tok.ordered ? "ol" : "ul");
          listEl.className = "md-list";
          if (tok.ordered && tok.start !== undefined && tok.start !== "" && Number(tok.start) !== 1) {
            listEl.start = Number(tok.start);
          }
          for (const item of tok.items || []) {
            const li = document.createElement("li");
            const itemTokens = (item.tokens || []).filter(t => t && t.type !== "checkbox");
            if (item.task) {
              li.className = "md-task-item";
              const cb = document.createElement("input");
              cb.type = "checkbox";
              cb.className = "md-task-check";
              cb.disabled = true;
              cb.checked = Boolean(item.checked);
              li.append(cb);
              const contentWrap = document.createElement("span");
              contentWrap.className = "md-task-content";
              renderMarkedListItemTokens(contentWrap, itemTokens, opts);
              li.append(contentWrap);
            } else {
              renderMarkedListItemTokens(li, itemTokens, opts);
            }
            listEl.append(li);
          }
          parent.append(listEl);
          break;
        }
        case "table": {
          const wrap = document.createElement("div");
          wrap.className = "md-table-wrap";
          const table = document.createElement("table");
          table.className = "md-table";
          const aligns = Array.isArray(tok.align) ? tok.align : [];
          if (Array.isArray(tok.header) && tok.header.length > 0) {
            const thead = document.createElement("thead");
            const tr = document.createElement("tr");
            tok.header.forEach((cell, idx) => {
              const th = document.createElement("th");
              if (aligns[idx]) th.dataset.align = aligns[idx];
              if (cell && Array.isArray(cell.tokens)) renderMarkedInline(th, cell.tokens);
              else th.textContent = cell?.text ?? "";
              tr.append(th);
            });
            thead.append(tr);
            table.append(thead);
          }
          if (Array.isArray(tok.rows) && tok.rows.length > 0) {
            const tbody = document.createElement("tbody");
            for (const row of tok.rows) {
              const tr = document.createElement("tr");
              row.forEach((cell, idx) => {
                const td = document.createElement("td");
                if (aligns[idx]) td.dataset.align = aligns[idx];
                if (cell && Array.isArray(cell.tokens)) renderMarkedInline(td, cell.tokens);
                else td.textContent = cell?.text ?? "";
                tr.append(td);
              });
              tbody.append(tr);
            }
            table.append(tbody);
          }
          wrap.append(table);
          parent.append(wrap);
          break;
        }
        case "paragraph": {
          const p = document.createElement("p");
          p.className = "md-p";
          if (Array.isArray(tok.tokens) && tok.tokens.length > 0) renderMarkedInline(p, tok.tokens);
          else p.textContent = tok.text ?? "";
          parent.append(p);
          break;
        }
        case "text": {
          const p = document.createElement("p");
          p.className = "md-p";
          if (Array.isArray(tok.tokens) && tok.tokens.length > 0) renderMarkedInline(p, tok.tokens);
          else p.textContent = tok.text ?? "";
          parent.append(p);
          break;
        }
        case "html": {
          const rawHtml = String(tok.raw ?? tok.text ?? "").trim();
          if (rawHtml) {
            const p = document.createElement("p");
            p.className = "md-p";
            p.textContent = rawHtml;
            parent.append(p);
          }
          break;
        }
        default: {
          if (Array.isArray(tok.tokens) && tok.tokens.length > 0) {
            renderMarkedBlocks(parent, tok.tokens, opts);
          } else if (tok.raw && String(tok.raw).trim()) {
            const p = document.createElement("p");
            p.className = "md-p";
            p.textContent = String(tok.raw).trim();
            parent.append(p);
          }
          break;
        }
      }
    }
  }

  function renderMarkedListItemTokens(li, itemTokens, opts) {
    for (let idx = 0; idx < itemTokens.length; idx++) {
      const sub = itemTokens[idx];
      if (!sub || sub.type === "space") continue;
      if (sub.type === "text") {
        if (Array.isArray(sub.tokens) && sub.tokens.length > 0) {
          renderMarkedInline(li, sub.tokens);
        } else {
          li.append(document.createTextNode(sub.text ?? ""));
        }
      } else if (sub.type === "paragraph" && itemTokens.length === 1) {
        if (Array.isArray(sub.tokens) && sub.tokens.length > 0) {
          renderMarkedInline(li, sub.tokens);
        } else {
          li.append(document.createTextNode(sub.text ?? ""));
        }
      } else {
        renderMarkedBlocks(li, [sub], opts);
      }
    }
  }

  function renderMarkdown(container, raw, opts = {}) {
    if (!container) return;
    container.replaceChildren();
    container.classList.add("md-prose");
    if (opts.className) container.classList.add(opts.className);
    const text = String(raw || "");
    if (!text.trim()) return;
    const lexer = (typeof globalThis !== "undefined" && globalThis.marked && typeof globalThis.marked.lexer === "function")
      ? globalThis.marked.lexer.bind(globalThis.marked)
      : (typeof window !== "undefined" && window.marked && typeof window.marked.lexer === "function"
        ? window.marked.lexer.bind(window.marked)
        : null);
    const segments = splitToolCallSegments(text);
    for (const seg of segments) {
      if (seg.kind === "tools") {
        renderMdToolCalls(container, seg.lines);
        continue;
      }
      if (!seg.text.trim()) continue;
      if (lexer) {
        const tokens = lexer(seg.text, { gfm: true, breaks: false });
        renderMarkedBlocks(container, tokens, opts);
      } else {
        const p = document.createElement("p");
        p.className = "md-p";
        p.textContent = seg.text;
        container.append(p);
      }
    }
  }

  function renderDockMarkdown(container, raw) {
    renderMarkdown(container, raw, { className: "dock-md", scrollDock: true });
  }

  function splitThinkingFromText(rawText, explicitThinking = "") {
    const chunks = [];
    if (explicitThinking && String(explicitThinking).trim()) {
      chunks.push(String(explicitThinking).trim());
    }
    let cleaned = String(rawText || "");
    cleaned = cleaned.replace(/<(think|thinking)>([\s\S]*?)<\/\1>/gi, (_, _tag, inner) => {
      if (inner && inner.trim()) chunks.push(inner.trim());
      return "";
    }).trim();
    return {
      thinking: chunks.join("\n\n").trim(),
      answer: cleaned || (chunks.length > 0 ? "" : String(rawText || ""))
    };
  }

  function createDockFold({kind, title, preview, bodyText, failed = false, isMarkdown = false, renderBody = null, foldState = null, foldKey = ""}) {
    const det = document.createElement("details");
    det.className = "dock-fold";
    det.dataset.kind = kind;
    const hasSaved = Boolean(foldState && foldKey && Object.prototype.hasOwnProperty.call(foldState, foldKey));
    const shouldOpen = hasSaved ? Boolean(foldState[foldKey]) : Boolean(failed);
    if (shouldOpen) det.open = true;
    let ready = false;
    det.addEventListener("toggle", () => {
      if (!ready) return;
      if (foldState && foldKey) {
        foldState[foldKey] = det.open;
      }
    });
    setTimeout(() => { ready = true; }, 0);

    const sum = document.createElement("summary");
    const mk = document.createElement("span");
    mk.className = `dock-mk ${failed ? "fail" : (kind === "thinking" ? "think" : "ok")}`;
    mk.setAttribute("aria-hidden", "true");
    mk.textContent = failed ? "✕" : (kind === "thinking" ? "✦" : "✓");
    const titleEl = document.createElement("span");
    titleEl.className = "dock-fold-title";
    titleEl.textContent = title;
    sum.append(mk, titleEl);
    if (preview) {
      const prevEl = document.createElement("span");
      prevEl.className = "dock-fold-preview";
      prevEl.textContent = preview;
      sum.append(prevEl);
    }
    det.append(sum);

    const body = document.createElement("div");
    body.className = "dock-fold-body";
    if (typeof renderBody === "function") {
      renderBody(body);
    } else if (isMarkdown) {
      renderDockMarkdown(body, bodyText);
    } else {
      const pre = document.createElement("pre");
      const code = document.createElement("code");
      code.textContent = bodyText;
      pre.append(code);
      body.append(pre);
    }
    det.append(body);
    return det;
  }

  function parseToolCallLine(line) {
    const raw = String(line || "").trim();
    const failed = raw.startsWith("[tool:fail] ");
    const isCmd = /^\[cmd\]\s*/i.test(raw);
    const cleaned = raw.replace(/^\[(tool:fail|tool|cmd)\]\s*/i, "");
    let arrowIdx = -1;
    if (!isCmd) {
      let depth = 0;
      let inDoubleQuote = false;
      let escaped = false;
      for (let i = 0; i < cleaned.length; i++) {
        const ch = cleaned[i];
        if (inDoubleQuote) {
          if (escaped) {
            escaped = false;
          } else if (ch === "\\") {
            escaped = true;
          } else if (ch === "\"") {
            inDoubleQuote = false;
          }
          continue;
        }
        if (ch === "\"") {
          inDoubleQuote = true;
          continue;
        }
        if (ch === "{" || ch === "[") {
          depth++;
          continue;
        }
        if (ch === "}" || ch === "]") {
          if (depth > 0) depth--;
          continue;
        }
        if (depth === 0 && cleaned.startsWith(" => ", i)) {
          arrowIdx = i;
          break;
        }
      }
    }
    const left = arrowIdx >= 0 ? cleaned.slice(0, arrowIdx).trim() : cleaned;
    const out = arrowIdx >= 0 ? cleaned.slice(arrowIdx + 4).trim() : "";
    const pipeIdx = left.indexOf(" | ");
    let name = left;
    let args = "";
    if (pipeIdx > 0) {
      name = left.slice(0, pipeIdx).trim();
      args = left.slice(pipeIdx + 3).trim();
    } else {
      const spaceIdx = left.indexOf(" ");
      if (spaceIdx > 0) {
        name = left.slice(0, spaceIdx).trim();
        args = left.slice(spaceIdx + 1).trim();
      }
    }
    return {name: name || "tool", args, out, failed, raw};
  }

  function summarizeToolArgsPreview(rawArgs) {
    const trimmed = String(rawArgs || "").trim();
    if (!trimmed) return "";
    if (trimmed.startsWith("{") && trimmed.endsWith("}")) {
      try {
        const parsed = JSON.parse(trimmed);
        if (parsed && typeof parsed === "object" && !Array.isArray(parsed)) {
          const priority = ["path", "Path", "file_path", "filePath", "command", "CommandLine", "cmd", "query", "pattern", "url", "case_id", "artifact_uri", "release_id", "toolSummary"];
          for (const key of priority) {
            if (Object.prototype.hasOwnProperty.call(parsed, key) && parsed[key] != null && String(parsed[key]).trim() !== "") {
              const v = typeof parsed[key] === "string" ? parsed[key] : JSON.stringify(parsed[key]);
              return `${key}: ${v}`;
            }
          }
          const keys = Object.keys(parsed);
          if (keys.length > 0) {
            const firstKey = keys[0];
            const v = typeof parsed[firstKey] === "string" ? parsed[firstKey] : JSON.stringify(parsed[firstKey]);
            return `${firstKey}: ${v}`;
          }
        }
      } catch {}
    }
    return trimmed;
  }

  function fmtCompactTok(n) {
    const v = Math.max(0, Math.round(Number(n) || 0));
    if (v >= 1000000) return `${(v / 1000000).toFixed(1).replace(/\.0$/, "")}M`;
    if (v >= 100000) return `${Math.round(v / 1000)}k`;
    if (v >= 10000) return `${(v / 1000).toFixed(1).replace(/\.0$/, "")}k`;
    if (v >= 1000) return `${(v / 1000).toFixed(1)}k`;
    return v.toLocaleString();
  }

  function formatUsageInfo(u) {
    if (!u || typeof u !== "object") return {label: "", tooltip: ""};
    const inp = Number(u.input_tokens || u.prompt_tokens || 0);
    const read = Number(u.read_tokens || u.cache_read_tokens || 0);
    const out = Number(u.output_tokens || u.completion_tokens || 0);
    const lastIn = Number(u.last_input_tokens || 0);
    if (!inp && !out && !lastIn) return {label: "", tooltip: ""};

    const uncached = Math.max(0, inp - read);
    const cachePct = inp > 0 && read > 0 ? Math.round((read / inp) * 100) : 0;

    const parts = [];
    if (lastIn > 0) {
      parts.push(`컨텍스트 ${fmtCompactTok(lastIn)}`);
      if (out > 0) parts.push(`출력 ${fmtCompactTok(out)}`);
      if (cachePct > 0) parts.push(`캐시 ${cachePct}%`);
    } else {
      if (inp > 0) parts.push(`누적 입력 ${fmtCompactTok(inp)}`);
      if (out > 0) parts.push(`출력 ${fmtCompactTok(out)}`);
      if (cachePct > 0) parts.push(`캐시 ${cachePct}%`);
    }

    const tip = [];
    if (lastIn > 0) tip.push(`현재 컨텍스트(마지막 스텝): ${lastIn.toLocaleString()} tok`);
    if (out > 0) tip.push(`응답 출력: ${out.toLocaleString()} tok`);
    if (inp > 0 && (lastIn === 0 || inp > lastIn)) {
      tip.push(`이번 턴 누적 입력(스텝 합계): ${inp.toLocaleString()} tok`);
    }
    if (read > 0) {
      tip.push(`캐시 재사용: ${read.toLocaleString()} tok (${cachePct}%)`);
      tip.push(`비캐시 신규 입력(누적): ${uncached.toLocaleString()} tok`);
    }
    return {label: parts.join(" / "), tooltip: tip.join("\n")};
  }

  function updateDockHeaderCounts() {
    const badge = $("dock-badge");
    const count = $("dock-drawer-count");
    const messages = getDockMessages();
    if (dockOpen) markDockSeatRead(dockSeatId);
    if (badge) {
      const unread = totalUnreadDockCount();
      badge.textContent = String(unread);
      badge.hidden = unread === 0;
    }
    if (count) count.textContent = String(messages.length);
  }

  function classifyDockAskFailure(err, stoppedByUser) {
    if (stoppedByUser) {
      return {
        status: "cancelled",
        error: false,
        recoverable: false,
        text: t("dock.stopped", "사용자에 의해 실행이 중단되었습니다.")
      };
    }
    const msg = String(err?.message || "");
    if (err?.name === "AbortError" || /failed to fetch|networkerror|load failed|network request failed|connection reset|econnreset|\beof\b/i.test(msg)) {
      return {
        status: "interrupted",
        error: false,
        recoverable: true,
        text: t("dock.interrupted", "서버 재시작 또는 연결 끊김으로 응답이 중단되었습니다. 다시 시도해 주세요.")
      };
    }
    return {
      status: "",
      error: true,
      recoverable: false,
      text: msg || t("dock.loadFailed", "에이전트 응답을 불러오지 못했습니다.")
    };
  }

