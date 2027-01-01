// Runs only inside the sandboxed external frame. The host owns authorization.
function isSensitivePluginGuideField(name) {
  const low = String(name || "").trim().toLowerCase();
  if (!low) return true;
  return /(password|passwd|secret|token|apikey|api_key|api-key|credential|private_key|private-key|cookie|authorization|bearer)/.test(low);
}

function createPluginGuideRunner(root, opts = {}) {
  const dirtyFields = new Set();
  const resolveTarget = typeof opts.resolveTarget === "function" ? opts.resolveTarget : () => null;
  const resolveField = typeof opts.resolveField === "function" ? opts.resolveField : () => null;
  const isDirtyField = typeof opts.isDirtyField === "function" ? opts.isDirtyField : null;
  let activeOverlay = null;
  let activeHighlightEl = null;

  const trackDirty = (ev) => {
    const el = ev?.target;
    const key = el?.dataset?.guideField || el?.getAttribute?.("data-guide-field") || el?.name || el?.id || "";
    if (key) dirtyFields.add(key);
  };
  if (typeof root?.addEventListener === "function") {
    root.addEventListener("input", trackDirty);
    root.addEventListener("change", trackDirty);
  }

  function clearOverlay() {
    if (activeHighlightEl?.removeAttribute) {
      activeHighlightEl.removeAttribute("data-plugin-guide-active");
    }
    activeHighlightEl = null;
    if (activeOverlay?.remove) activeOverlay.remove();
    activeOverlay = null;
  }

  function showInFrameOverlay(el, cmd) {
    clearOverlay();
    if (typeof el?.scrollIntoView === "function") {
      try { el.scrollIntoView({ behavior: "smooth", block: "center" }); } catch { /* ignore */ }
    }
    if (typeof el?.setAttribute === "function") {
      el.setAttribute("data-plugin-guide-active", cmd.style || "coachmark");
      activeHighlightEl = el;
    }
    const doc = root?.ownerDocument;
    if (!doc || typeof doc.createElement !== "function" || cmd.type === "scroll") return;
    const note = doc.createElement("aside");
    note.className = "nerv-plugin-guide-note";
    if (typeof note.setAttribute === "function") {
      note.setAttribute("role", "status");
      note.setAttribute("aria-live", "polite");
      note.setAttribute("data-guide-style", cmd.style || "coachmark");
    }
    note.textContent = String(cmd.message || "");
    if (typeof root.appendChild === "function") {
      root.appendChild(note);
      activeOverlay = note;
    }
  }

  function fillOne(fieldKey, value) {
    if (isSensitivePluginGuideField(fieldKey)) return "forbidden";
    const el = resolveField(fieldKey, root);
    if (!el) return "missing";
    if (el.disabled || el.readOnly) return "disabled";
    if (el.hidden) return "hidden";
    const typeAttr = String(el.type || el.getAttribute?.("type") || "").toLowerCase();
    if (typeAttr === "password") return "forbidden";
    const dirty = dirtyFields.has(fieldKey) || (isDirtyField ? Boolean(isDirtyField(fieldKey, el)) : false);
    if (dirty) return "dirty";
    el.value = String(value ?? "");
    return "success";
  }

  return {
    execute(cmd) {
      if (!cmd || !cmd.type) return { status: "mismatch" };
      if (cmd.type === "fill") {
        const fieldsObj = cmd.fields && typeof cmd.fields === "object" ? cmd.fields : null;
        const order = Array.isArray(cmd.field_order) && cmd.field_order.length
          ? cmd.field_order
          : (fieldsObj ? Object.keys(fieldsObj).sort() : (cmd.selector ? [cmd.selector] : []));
        if (!order.length) return { status: "missing", fields: ["missing"] };
        const statuses = order.map(k => fillOne(k, fieldsObj ? fieldsObj[k] : cmd.value));
        let overall = statuses[0];
        for (const st of statuses) {
          if (st !== overall) { overall = "partial"; break; }
        }
        return { status: overall, fields: statuses };
      }
      if (cmd.type === "highlight" || cmd.type === "attention" || cmd.type === "scroll") {
        const el = resolveTarget(cmd.action_id, cmd.target_id, root);
        if (!el) return { status: "missing" };
        if (el.hidden) return { status: "hidden" };
        showInFrameOverlay(el, cmd);
        return { status: "success" };
      }
      return { status: "mismatch" };
    },
    cancel() {
      clearOverlay();
    },
    dispose() {
      clearOverlay();
      if (typeof root?.removeEventListener === "function") {
        root.removeEventListener("input", trackDirty);
        root.removeEventListener("change", trackDirty);
      }
      dirtyFields.clear();
    }
  };
}

function applyDesignSystemTokens(root, theme, tokens) {
  const doc = root?.ownerDocument;
  const docEl = doc?.documentElement;
  const cleanTheme = theme === "light" ? "light" : "dark";
  if (docEl && typeof docEl.setAttribute === "function") {
    docEl.setAttribute("color-theme", cleanTheme);
  }
  if (root && typeof root.setAttribute === "function") {
    root.setAttribute("data-nerv-ui-mode", "design_system");
    root.setAttribute("data-nerv-theme", cleanTheme);
  }
  const target = docEl?.style || root?.style;
  if (target && typeof target.setProperty === "function" && tokens && typeof tokens === "object") {
    for (const [k, v] of Object.entries(tokens)) {
      if (!/^--[a-z0-9-]+$/i.test(k)) continue;
      const val = String(v ?? "").trim();
      if (!val || /[;{}<>]/.test(val)) continue;
      target.setProperty(k, val);
    }
  }
}

function connectPlugin(win, root, release, messages, mount) {
  let dispose = () => {};
  function init(event) {
    const msg = event.data;
    if (event.source !== win.parent || win.parent === win || msg?.type !== "nerv:init" ||
        msg.featureId !== release.id || !msg.workspaceId || !msg.revision || event.ports?.length !== 1) return;
    dispose();
    const port = event.ports[0];
    const pending = new Map(), cleanups = [], themeListeners = new Set();
    let seq = 0, live = true;
    let guideHandler = null;
    const instanceId = String(msg.instanceId || "");
    const workspaceId = String(msg.workspaceId);
    const pluginVersion = String(msg.version || release.version || "");
    const uiMode = String(msg.uiMode || "isolated_iframe");
    const capabilities = Array.isArray(msg.capabilities) ? msg.capabilities.slice() : undefined;
    let currentTheme = msg.theme === "light" ? "light" : "dark";
    let currentTokens = msg.designTokens && typeof msg.designTokens === "object" ? Object.assign({}, msg.designTokens) : {};
    const lang = String(msg.lang).startsWith("ko") ? "ko" : "en";
    root.lang = lang;
    if (uiMode === "design_system") {
      applyDesignSystemTokens(root, currentTheme, currentTokens);
    }
    const t = key => messages[lang]?.[key] ?? messages.en?.[key] ?? key;
    const onThemeChange = fn => {
      if (typeof fn !== "function") throw Error("invalid_theme_listener");
      if (!live) return () => {};
      themeListeners.add(fn);
      return () => themeListeners.delete(fn);
    };
    const onCleanup = fn => {
      if (typeof fn !== "function") throw Error("invalid_cleanup");
      if (live) cleanups.push(fn);
      else fn();
    };
    const registerGuide = handler => {
      if (!live) return;
      guideHandler = handler && typeof handler.execute === "function" ? handler : null;
      if (guideHandler && typeof guideHandler.dispose === "function") {
        onCleanup(() => guideHandler.dispose());
      }
    };
    const close = () => {
      if (!live) return;
      live = false;
      if (guideHandler && typeof guideHandler.cancel === "function") {
        try { guideHandler.cancel(); } catch { /* ignore */ }
      }
      guideHandler = null;
      themeListeners.clear();
      port.onmessage = null;
      port.close();
      for (const item of pending.values()) {
        clearTimeout(item.timer);
        item.reject(Error("disposed"));
      }
      pending.clear();
      for (const fn of cleanups.reverse()) {
        try { fn(); } catch { /* Continue cleaning independent resources. */ }
      }
      root.replaceChildren();
    };
    dispose = close;
    port.onmessage = ({data}) => {
      if (!live || !data || typeof data !== "object") return;
      if (data.type === "nerv:theme") {
        if (uiMode !== "design_system") return;
        currentTheme = data.theme === "light" ? "light" : "dark";
        if (data.designTokens && typeof data.designTokens === "object") {
          currentTokens = Object.assign({}, data.designTokens);
        }
        applyDesignSystemTokens(root, currentTheme, currentTokens);
        for (const fn of Array.from(themeListeners)) {
          try { fn({ theme: currentTheme, designTokens: Object.assign({}, currentTokens) }); } catch { /* ignore */ }
        }
        return;
      }
      if (data.type === "nerv:guide-cancel") {
        if (instanceId && data.instanceId && data.instanceId !== instanceId) return;
        if (guideHandler && typeof guideHandler.cancel === "function") {
          try { guideHandler.cancel(); } catch { /* ignore */ }
        }
        return;
      }
      if (data.type === "nerv:guide") {
        const replyGuide = (status, fields) => {
          if (!live) return;
          try {
            port.postMessage({
              type: "nerv:guide-result",
              requestId: data.requestId,
              instanceId,
              commandId: data.commandId || "",
              pluginId: release.id,
              pluginVersion,
              status,
              locale: lang,
              ...(Array.isArray(fields) ? { fields } : {})
            });
          } catch { /* ignore */ }
        };
        if ((instanceId && data.instanceId !== instanceId) ||
            data.workspaceId !== workspaceId ||
            data.pluginId !== release.id ||
            (pluginVersion && data.pluginVersion && data.pluginVersion !== pluginVersion)) {
          replyGuide("mismatch");
          return;
        }
        if (!guideHandler) {
          replyGuide("missing");
          return;
        }
        Promise.resolve(guideHandler.execute(data.command, { lang, t, workspaceId, instanceId }))
          .then(res => {
            if (!live) return;
            const st = res && typeof res.status === "string" ? res.status : "missing";
            replyGuide(st, Array.isArray(res?.fields) ? res.fields : null);
          })
          .catch(() => replyGuide("missing"));
        return;
      }
      const item = pending.get(data?.id);
      if (!item) return;
      pending.delete(data.id);
      clearTimeout(item.timer);
      if (data.ok === true) item.resolve(data.data);
      else item.reject(Object.assign(Error(data.error || "request_failed"), {status: data.status}));
    };
    function request(operation, body) {
      return new Promise((resolve, reject) => {
        if (!live) throw Error("disposed");
        if (operation === "command" && !release.command) throw Error("undeclared_command");
        const id = ++seq;
        const timer = setTimeout(() => { pending.delete(id); reject(Error("timeout")); }, 5000);
        pending.set(id, {resolve, reject, timer});
        try {
          port.postMessage({type:"nerv:request", id, path:"/api/packages/" + release.id + "/" + operation,
            method:operation === "read" ? "GET" : "POST", body});
        } catch (err) {
          clearTimeout(timer);
          pending.delete(id);
          reject(err);
        }
      });
    }
    const view = root.ownerDocument.createElement("section");
    root.replaceChildren(view);
    function mountFailed() {
      if (!live) return;
      try { port.postMessage({type:"nerv:mount-failed"}); } finally { close(); }
    }
    try {
      Promise.resolve(mount(view, {
        read:() => request("read"),
        command:body => request("command",body),
        lang, t, onCleanup, registerGuide,
        uiMode,
        capabilities,
        theme: currentTheme,
        designTokens: Object.assign({}, currentTokens),
        onThemeChange,
        createGuideRunner: (targetRoot, opts) => createPluginGuideRunner(targetRoot || view, opts)
      })).then(fn => { if (fn) onCleanup(fn); }).catch(mountFailed);
    } catch { mountFailed(); }
  }
  win.addEventListener("message", init);
  const stop = () => {
    win.removeEventListener("message", init);
    win.removeEventListener("pagehide", stop);
    dispose();
  };
  win.addEventListener("pagehide", stop);
  return stop;
}
