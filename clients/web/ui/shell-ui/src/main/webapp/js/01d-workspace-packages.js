  // Trusted node-installed modules use the authenticated v1 catalog, independently
  // of the static asset manifest. Never import a URL supplied by a third party.
  // External plugins (#1313) are isolated inside a sandbox="allow-scripts" iframe
  // communicating exclusively over a host-managed MessageChannel.
  const workspacePackages = (() => {
    let generation = 0;
    let guideSeq = 0;
    let lastSyncedKey = "";
<<<<<<< HEAD
    let deniedFrameScopeKey = "";
    const deniedFrameFeatures = new Set();
=======
    let denialNotice;
>>>>>>> 6a764b2ce2bc5616efb61b01e0133a9b09608f7b
    const cleanups = [];
    const VALID_GUIDE_STATUS = new Set(["success", "missing", "duplicate", "forbidden", "disabled", "cancelled", "timeout", "mismatch", "dirty", "hidden", "partial"]);
    const guideRegistrations = new Map(); // featureId -> { workspaceId, version, route, guideEnabled, instance, waiters: Set }
    function clear() {
      generation++;
      lastSyncedKey = "";
      for (const reg of guideRegistrations.values()) {
        for (const w of reg.waiters) w(null);
        reg.waiters.clear();
        if (reg.instance) reg.instance.cancelAll("cancelled");
      }
      guideRegistrations.clear();
      for (const dispose of cleanups.splice(0)) {
        try { dispose(); } catch (_) { /* isolate cleanup failures */ }
      }
    }
    function isSafePackageAsset(prefix, candidate) {
      const val = String(candidate || "").trim();
      if (!val || !val.startsWith(prefix) || val.includes("..") || val.includes("://")) return false;
      return /^\/api\/packages\/[a-z][a-z0-9_.-]*\/[a-z0-9._/-]+$/i.test(val);
    }
    async function sync() {
      if (zone !== "secure" || (!workspaceID && !nodeAdmin)) {
        deniedFrameScopeKey = "";
        deniedFrameFeatures.clear();
        clear();
        return;
      }
      const ws = workspaceID;
      const scope = "?zone=secure" + (ws ? "&workspace_id=" + encodeURIComponent(ws) : "");
      let catalog;
      try {
        catalog = await request((ws ? "/api/capabilities" : "/api/package-management") + scope, {skipEtag:true});
      } catch (_) { return; }
      if (zone !== "secure" || workspaceID !== ws || catalog?.contract_version !== 1 ||
          catalog.workspace_id !== ws || catalog.zone !== zone || !catalog.revision || !Array.isArray(catalog.features)) return;
      const enabledPermissions = Array.from(new Set(
        catalog.features
          .filter(f => f && f.effective_state === "enabled" && f.package && Array.isArray(f.permissions))
          .flatMap(f => f.permissions.map(p => String(p || "").trim()).filter(Boolean))
      )).sort();
      const scopeKey = JSON.stringify([zone, ws, catalog.revision]);
      if (scopeKey !== deniedFrameScopeKey) {
        deniedFrameFeatures.clear();
        deniedFrameScopeKey = scopeKey;
      }
      const nextKey = JSON.stringify([
        zone,
        ws,
        typeof lang === "string" ? lang : "",
        catalog.revision,
        catalog.features.map(f => [
          f.id,
          f.version || "",
          f.effective_state || "",
          Array.isArray(f.permissions) ? f.permissions.slice().sort() : [],
          f.package?.ui_mode || "",
          f.package?.frame_path || ""
        ])
      ]);
      if (nextKey === lastSyncedKey) return;
      clear();
      lastSyncedKey = nextKey;
      const current = generation;
      const live = () => current === generation && zone === "secure" && workspaceID === ws;
      const query = scope + "&v=" + encodeURIComponent(catalog.revision);
      await Promise.all(catalog.features.map(async feature => {
        const spec = feature.package;
        if (!spec || feature.effective_state !== "enabled" || !/^[a-z][a-z0-9_.-]*$/.test(feature.id)) return;
        const prefix = "/api/packages/" + feature.id + "/";
        const isExternal = feature.kind === "external" || spec.kind === "external" || spec.isolation === "iframe" || spec.isolation === "host_data";
        const registry = NervExtensionRegistry;
        const owned = [];
        const localCleanups = [];
        const activeControllers = new Set();
        let retired = false;
        const disposeView = () => {
          for (const ctrl of activeControllers) {
            try { ctrl.abort(); } catch (_) {}
          }
          activeControllers.clear();
          for (const fn of localCleanups.splice(0)) {
            try { fn(); } catch (_) { /* isolate cleanup failures */ }
          }
        };
        const rollback = () => {
          if (retired) return;
          retired = true;
          disposeView();
          if (typeof document !== "undefined" && document.head) {
            document.head.querySelector(`style[data-nerv-pkg-style="${feature.id}"]`)?.remove();
          }
          owned.splice(0).forEach(id => registry.unregisterPlugin(id));
        };

        // #1313 / #1552: External plugin execution boundary (none / host_data / design_system / isolated_iframe)
        if (isExternal) {
          const framePath = spec.frame_path || spec.iframe_path || spec.bundle_path;
          const uiMode = String(spec.ui_mode || (spec.isolation === "host_data" ? "host_data" : (framePath ? "isolated_iframe" : "none")));
          const extId = Array.isArray(feature.ui_extension_ids) && feature.ui_extension_ids.length ? feature.ui_extension_ids[0] : "";
          const labelText = feature.title || feature.name || feature.id;
          const activeVersion = String(feature.version || spec.version || "");

          if (uiMode === "none") {
            return;
          }
          if (uiMode !== "host_data" && uiMode !== "design_system" && uiMode !== "isolated_iframe") {
            rollback();
            return;
          }
          if (uiMode === "host_data") {
            if (!extId || spec.api_path !== prefix + "read" || !registry.isSafeSameOriginPath(spec.route) ||
                typeof NervHostPluginRenderer === "undefined") {
              rollback();
              return;
            }
            const callHostPackage = async (isCmd, body) => {
              const reqPath = isCmd ? spec.command_path : spec.api_path;
              if (!reqPath || !/^\/api\/[a-z0-9._/-]+$/.test(reqPath) || reqPath.includes("..")) {
                throw Object.assign(new Error("Undeclared package operation"), { status: 403 });
              }
              const ctrl = typeof AbortController !== "undefined" ? new AbortController() : null;
              if (ctrl) activeControllers.add(ctrl);
              try {
                const opts = { skipEtag: true };
                if (ctrl) opts.signal = ctrl.signal;
                if (isCmd) {
                  opts.method = "POST";
                  opts.headers = { "Content-Type": "application/json" };
                  opts.body = typeof body === "string" ? body : JSON.stringify(body ?? {});
                }
                const data = await request(reqPath + (isCmd ? scope : query), opts);
                if (!live()) throw Object.assign(new Error("disposed"), { status: 403 });
                return data;
              } catch (err) {
                if (live() && err.status === 409) {
                  lastSyncedKey = "";
                  rollback();
                  reload();
                } else if (live() && [401, 403, 404, 503].includes(err.status)) {
                  if (err.status === 503) lastSyncedKey = "";
                  rollback();
                  if (typeof render === "function") render({ silent: true });
                }
                throw err;
              } finally {
                if (ctrl) activeControllers.delete(ctrl);
              }
            };
            const mountHostData = (hostEl) => {
              if (retired || !live() || !hostEl) return;
              disposeView();
              const stop = NervHostPluginRenderer.mount(hostEl, {
                pluginId: feature.id,
                lang,
                canCommand: Boolean(spec.command_path),
                read: () => callHostPackage(false),
                command: (body) => callHostPackage(true, body)
              });
              if (typeof stop === "function") localCleanups.push(stop);
            };
            const desc = {
              id: extId,
              route: { path: spec.route, render: mountHostData },
              menu: { id: extId, path: spec.route, title: labelText, railGroup: "scope", injectIfMissing: true }
            };
            registry.registerPlugin(desc);
            owned.push(extId);
            cleanups.push(() => rollback());
            return;
          }

          if (deniedFrameFeatures.has(feature.id)) return;
          if (!extId || !isSafePackageAsset(prefix, framePath) || spec.api_path !== prefix + "read" ||
              !registry.isSafeSameOriginPath(spec.route)) {
            rollback();
            return;
          }
          try {
            if (token) await request(prefix + "module-session" + query, {credentials:"same-origin", skipEtag:true});
            if (!live()) return;
            const guideReg = {
              featureId: feature.id,
              workspaceId: ws,
              version: activeVersion,
              route: spec.route,
              guideEnabled: Boolean(spec.guide_enabled),
              instance: null,
              waiters: new Set()
            };
            guideRegistrations.set(feature.id, guideReg);
            const cleanupGuideReg = () => {
              if (guideRegistrations.get(feature.id) === guideReg) {
                guideRegistrations.delete(feature.id);
              }
              for (const w of guideReg.waiters) w(null);
              guideReg.waiters.clear();
              if (guideReg.instance) {
                guideReg.instance.cancelAll("forbidden");
                guideReg.instance = null;
              }
            };
            const mountIsolated = (hostEl) => {
              if (retired || !live() || !hostEl) return;
              disposeView();
              hostEl.replaceChildren();
              const frame = document.createElement("iframe");
              frame.className = "pkg-isolated-frame";
              frame.setAttribute("sandbox", "allow-scripts");
              frame.setAttribute("referrerpolicy", "no-referrer");
              frame.setAttribute("title", labelText);
              frame.dataset.packageId = feature.id;
              frame.dataset.packageKind = "external";
              frame.dataset.packageUiMode = uiMode;
              const instanceId = "inst-" + feature.id + "-" + (++guideSeq) + "-" + Math.random().toString(36).slice(2, 8);
              let channel = null;
              let themeObserver = null;
              let disposed = false;
              const pendingGuides = new Map();
              const instHandle = {
                instanceId,
                version: activeVersion,
                workspaceId: ws,
                sendGuide(cmd, timeoutMs) {
                  return new Promise(resolve => {
                    if (disposed || !live() || !channel) {
                      resolve({ status: "cancelled" });
                      return;
                    }
                    const requestId = "greq-" + (++guideSeq);
                    const timer = setTimeout(() => {
                      if (!pendingGuides.has(requestId)) return;
                      pendingGuides.delete(requestId);
                      try { channel?.port1.postMessage({ type: "nerv:guide-cancel", requestId, instanceId }); } catch (_) {}
                      resolve({ status: "timeout" });
                    }, Math.max(500, Number(timeoutMs) || 5000));
                    pendingGuides.set(requestId, { resolve, timer });
                    try {
                      channel.port1.postMessage({
                        type: "nerv:guide",
                        requestId,
                        instanceId,
                        commandId: cmd.command_id || "",
                        workspaceId: ws,
                        pluginId: feature.id,
                        pluginVersion: activeVersion,
                        lang,
                        command: {
                          type: cmd.type,
                          action_id: cmd.action_id || "",
                          target_id: cmd.target_id || "",
                          selector: cmd.selector || "",
                          style: cmd.style || "",
                          message: cmd.message || "",
                          position: cmd.position || "",
                          value: cmd.value || "",
                          fields: cmd.fields || null,
                          field_order: Array.isArray(cmd.field_order) ? cmd.field_order : []
                        }
                      });
                    } catch (_) {
                      clearTimeout(timer);
                      pendingGuides.delete(requestId);
                      resolve({ status: "missing" });
                    }
                  });
                },
                cancelAll(reason) {
                  try { channel?.port1.postMessage({ type: "nerv:guide-cancel", instanceId }); } catch (_) {}
                  for (const [reqId, entry] of pendingGuides.entries()) {
                    clearTimeout(entry.timer);
                    pendingGuides.delete(reqId);
                    entry.resolve({ status: reason || "cancelled" });
                  }
                }
              };
              const teardownFrame = () => {
                if (disposed) return;
                disposed = true;
                instHandle.cancelAll("cancelled");
                if (guideReg.instance === instHandle) guideReg.instance = null;
                if (themeObserver) {
                  try { themeObserver.disconnect(); } catch (_) {}
                  themeObserver = null;
                }
                if (channel) {
                  try { channel.port1.onmessage = null; channel.port1.close(); } catch (_) {}
                  channel = null;
                }
                try { frame.src = "about:blank"; } catch (_) {}
                try { frame.remove(); } catch (_) {}
                try { if (hostEl && hostEl.isConnected && hostEl.childElementCount === 0) hostEl.replaceChildren(); } catch (_) {}
              };
              localCleanups.push(teardownFrame);
              frame.addEventListener("load", () => {
                if (disposed || !live()) return;
                if (channel || typeof MessageChannel === "undefined" || !frame.contentWindow) {
                  rollback();
                  return;
                }
                channel = new MessageChannel();
                channel.port1.onmessage = async (ev) => {
                  const msg = ev.data;
                  if (disposed || !live() || !msg || typeof msg !== "object") return;
                  const reply = (payload) => {
                    if (!disposed && channel) {
                      try { channel.port1.postMessage({ id: msg.id, ...payload }); } catch (_) {}
                    }
                  };
                  if (msg.type === "nerv:mount-failed") {
                    // Rollback removes this route even if the catalog revision stays the same.
                    lastSyncedKey = "";
                    rollback();
                    return;
                  }
                  if (msg.type === "nerv:guide-result") {
                    const pending = pendingGuides.get(msg.requestId);
                    if (!pending) return; // Late or unknown reply is never treated as success
                    if (msg.instanceId !== instanceId || msg.pluginId !== feature.id ||
                        (activeVersion && msg.pluginVersion && msg.pluginVersion !== activeVersion)) {
                      return; // Wrong instance/version reply is ignored
                    }
                    clearTimeout(pending.timer);
                    pendingGuides.delete(msg.requestId);
                    const status = VALID_GUIDE_STATUS.has(msg.status) ? msg.status : "mismatch";
                    const fields = Array.isArray(msg.fields)
                      ? msg.fields.map(s => (VALID_GUIDE_STATUS.has(s) ? s : "mismatch"))
                      : null;
                    pending.resolve({ status, fields });
                    return;
                  }
                  if (msg.type !== "nerv:request") return;
                  const reqPath = String(msg.path || "");
                  const method = msg.method ? String(msg.method).toUpperCase() : "";
                  if (!/^\/api\/[a-z0-9._/-]+$/.test(reqPath) || reqPath.includes("..")) {
                    reply({ ok: false, status: 403, error: "Invalid package request" });
                    return;
                  }
                  const isRead = reqPath === spec.api_path && (!method || method === "GET");
                  const isCmd = Boolean(spec.command_path) && reqPath === spec.command_path && method === "POST";
                  if (!isRead && !isCmd) {
                    reply({ ok: false, status: 403, error: "Undeclared package operation" });
                    return;
                  }
                  const ctrl = typeof AbortController !== "undefined" ? new AbortController() : null;
                  if (ctrl) activeControllers.add(ctrl);
                  try {
                    const opts = { skipEtag: true };
                    if (ctrl) opts.signal = ctrl.signal;
                    if (isCmd) {
                      opts.method = "POST";
                      opts.headers = { "Content-Type": "application/json" };
                      opts.body = typeof msg.body === "string" ? msg.body : JSON.stringify(msg.body ?? {});
                    }
                    const data = await request(reqPath + (isRead ? query : scope), opts);
                    if (disposed || retired || !live()) { teardownFrame(); return; }
                    reply({ ok: true, data });
                  } catch (err) {
                    if (!disposed && !retired && live()) {
                      if (err.status === 409) {
                        lastSyncedKey = "";
                        rollback();
                        reload();
                      } else if ([401, 403, 404, 503].includes(err.status)) {
                        if (err.status === 503) lastSyncedKey = "";
<<<<<<< HEAD
                        else if (deniedFrameScopeKey === scopeKey) deniedFrameFeatures.add(feature.id);
=======
                        const mounted = frame.isConnected && hostEl.contains(frame);
                        const restoreFocus = mounted && document.activeElement === frame;
>>>>>>> 6a764b2ce2bc5616efb61b01e0133a9b09608f7b
                        rollback();
                        if (!mounted) return;
                        if (restoreFocus) document.getElementById("heading")?.focus({preventScroll: true});
                        // The retired frame cannot display its own access error.
                        if (isRead && err.status === 403 && typeof showToast === "function" &&
                            (!denialNotice || denialNotice.ws !== ws ||
                             (!denialNotice.toast?.open && performance.now() >= denialNotice.until))) {
                          const toast = showToast(t("shell.plugin.accessDenied", "플러그인에 접근할 수 없습니다. 설치 상태와 워크스페이스 권한을 확인하세요."), {level: "warning"});
                          denialNotice = {ws, toast, until: performance.now() + 3000};
                        }
                        if (typeof render === "function") render({ silent: true });
                      }
                    }
                    reply({ ok: false, status: err.status || 500, error: err.message || "Request failed" });
                  } finally {
                    if (ctrl) activeControllers.delete(ctrl);
                  }
                };
                try {
                  const initMsg = {
                    type: "nerv:init",
                    featureId: feature.id,
                    workspaceId: ws,
                    lang,
                    revision: catalog.revision,
                    version: activeVersion,
                    instanceId,
                    uiMode,
                    guideEnabled: guideReg.guideEnabled,
                    capabilities: enabledPermissions.slice()
                  };
                  if (uiMode === "design_system" && typeof NervHostPluginRenderer !== "undefined") {
                    initMsg.theme = NervHostPluginRenderer.currentTheme();
                    initMsg.designTokens = NervHostPluginRenderer.collectDesignTokens();
                    if (typeof MutationObserver !== "undefined" && document?.documentElement) {
                      themeObserver = new MutationObserver(() => {
                        if (disposed || !live() || !channel) return;
                        try {
                          channel.port1.postMessage({
                            type: "nerv:theme",
                            theme: NervHostPluginRenderer.currentTheme(),
                            designTokens: NervHostPluginRenderer.collectDesignTokens()
                          });
                        } catch (_) {}
                      });
                      themeObserver.observe(document.documentElement, { attributes: true, attributeFilter: ["color-theme"] });
                    }
                  }
                  frame.contentWindow.postMessage(initMsg, "*", [channel.port2]);
                  guideReg.instance = instHandle;
                  for (const w of Array.from(guideReg.waiters)) {
                    guideReg.waiters.delete(w);
                    w(instHandle);
                  }
                } catch (_) {
                  rollback();
                }
              });
              frame.src = BASE + framePath + query;
              hostEl.append(frame);
            };

            const desc = {
              id: extId,
              route: { path: spec.route, render: mountIsolated },
              menu: { id: extId, path: spec.route, title: labelText, railGroup: "scope", injectIfMissing: true }
            };
            if (Array.isArray(spec.legacy_prefixes)) {
              for (const lp of spec.legacy_prefixes) {
                if (!registry.isSafeSameOriginPath(lp)) throw new Error("Invalid legacy prefix");
              }
              desc.route.legacyPrefixes = spec.legacy_prefixes;
            }
            registry.registerPlugin(desc);
            owned.push(extId);
            cleanups.push(() => {
              cleanupGuideReg();
              rollback();
            });
          } catch (_) {
            rollback();
          }
          return;
        }

        // Built-in / trusted ESM module path
        if (spec.bundle_path !== prefix + "bundle.js" || spec.api_path !== prefix + "read") return;
        try {
          if (token) await request(prefix + "module-session" + query, {credentials:"same-origin", skipEtag:true});
          if (!live()) return;
          const module = await import(BASE + spec.bundle_path + query);
          if (!live()) return;
          // Track registrations and subscriptions even if activate throws after publishing the menu.
          const dispose = module.activate({
            registerPlugin(desc) {
              if (!live() || !feature.ui_extension_ids.includes(desc.id) || desc.route?.path !== spec.route ||
                  desc.menu?.path !== spec.route || desc.menu.id !== desc.id) throw new Error("Invalid package entry");
              if (Array.isArray(desc.route?.legacyPrefixes)) {
                for (const lp of desc.route.legacyPrefixes) {
                  if (!registry.isSafeSameOriginPath(lp)) throw new Error("Invalid legacy prefix");
                }
              }
              registry.registerPlugin(desc);
              owned.push(desc.id);
            },
            unregisterPlugin(id) { if (owned.includes(id)) registry.unregisterPlugin(id); }
          }, feature, {
            workspaceID:ws, lang,
            onCleanup(fn) {
              if (typeof fn === "function") localCleanups.push(fn);
            },
            async request(path, options = {}) {
              if (!live() || !/^\/api\/[a-z0-9._/-]+$/.test(path) || path.includes("..")) throw new Error("Invalid package request");
              const read = path === spec.api_path && !options.method;
              if (!read && (path !== spec.command_path || options.method !== "POST")) throw new Error("Undeclared package operation");
              try {
                return await request(path + (read ? query : scope), {...options, skipEtag:true});
              } catch (err) {
                if (live() && [401,403,404].includes(err.status)) {
                  rollback();
                }
                throw err;
              }
            }
          });
          if (typeof dispose !== "function" || !owned.length) throw new Error("Invalid package lifecycle");
          cleanups.push(() => {
            try { dispose(); } finally { rollback(); }
          });
        } catch (_) {
          rollback();
        }
      }));
    }
    async function executePluginGuide(cmd, opts = {}) {
      const featureId = String(cmd?.plugin_id || "").trim();
      if (!featureId) return { status: "missing" };
      const reg = guideRegistrations.get(featureId);
      if (!reg || !reg.guideEnabled || reg.workspaceId !== workspaceID) {
        return { status: "forbidden" };
      }
      if (cmd.plugin_version && reg.version && cmd.plugin_version !== reg.version) {
        return { status: "mismatch" };
      }
      const timeoutMs = Math.max(500, Number(opts.timeoutMs) || 5000);
      let inst = reg.instance;
      if (!inst) {
        inst = await new Promise(resolve => {
          const timer = setTimeout(() => {
            reg.waiters.delete(onReady);
            resolve(null);
          }, timeoutMs);
          const onReady = (handle) => {
            clearTimeout(timer);
            resolve(handle);
          };
          reg.waiters.add(onReady);
        });
      }
      if (opts.isCancelled?.() || !inst || guideRegistrations.get(featureId) !== reg) {
        return { status: opts.isCancelled?.() ? "cancelled" : "timeout" };
      }
      return inst.sendGuide(cmd, timeoutMs);
    }
    function cancelPluginGuide(featureId) {
      if (featureId) {
        guideRegistrations.get(featureId)?.instance?.cancelAll("cancelled");
        return;
      }
      for (const reg of guideRegistrations.values()) {
        reg.instance?.cancelAll("cancelled");
      }
    }
    async function reload() {
      await sync();
      if (zone && (appPath().startsWith("/plugins/") ||
          (typeof NervExtensionRegistry !== "undefined" && NervExtensionRegistry.isPackageOwnedPath?.(appPath())))) {
        render({silent:true});
      }
    }
    return {sync, clear, reload, executePluginGuide, cancelPluginGuide};
  })();
