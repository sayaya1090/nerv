  // Trusted node-installed modules use the authenticated v1 catalog, independently
  // of the static asset manifest. Never import a URL supplied by a third party.
  // External plugins (#1313) are isolated inside a sandbox="allow-scripts" iframe
  // communicating exclusively over a host-managed MessageChannel.
  const workspacePackages = (() => {
    let generation = 0;
    const cleanups = [];
    function clear() {
      generation++;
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
      clear();
      if (zone !== "secure" || (!workspaceID && !nodeAdmin)) return;
      const current = generation;
      const ws = workspaceID;
      const live = () => current === generation && zone === "secure" && workspaceID === ws;
      const scope = "?zone=secure" + (ws ? "&workspace_id=" + encodeURIComponent(ws) : "");
      let catalog;
      try {
        catalog = await request((ws ? "/api/capabilities" : "/api/package-management") + scope, {skipEtag:true});
      } catch (_) { return; }
      if (!live() || catalog?.contract_version !== 1 || catalog.workspace_id !== ws ||
          catalog.zone !== zone || !catalog.revision || !Array.isArray(catalog.features)) return;
      const query = scope + "&v=" + encodeURIComponent(catalog.revision);
      await Promise.all(catalog.features.map(async feature => {
        const spec = feature.package;
        if (!spec || feature.effective_state !== "enabled" || !/^[a-z][a-z0-9_.-]*$/.test(feature.id)) return;
        const prefix = "/api/packages/" + feature.id + "/";
        const isExternal = feature.kind === "external" || spec.kind === "external" || spec.isolation === "iframe";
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

        // #1313: Isolated external plugin execution boundary (sandbox="allow-scripts" + MessageChannel)
        if (isExternal) {
          const framePath = spec.frame_path || spec.iframe_path || spec.bundle_path;
          const extId = Array.isArray(feature.ui_extension_ids) && feature.ui_extension_ids.length ? feature.ui_extension_ids[0] : "";
          if (!extId || !isSafePackageAsset(prefix, framePath) || spec.api_path !== prefix + "read" ||
              !registry.isSafeSameOriginPath(spec.route)) {
            rollback();
            return;
          }
          try {
            if (token) await request(prefix + "module-session" + query, {credentials:"same-origin", skipEtag:true});
            if (!live()) return;
            const labelText = feature.title || feature.name || feature.id;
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
              let channel = null;
              let disposed = false;
              const teardownFrame = () => {
                if (disposed) return;
                disposed = true;
                if (channel) {
                  try { channel.port1.onmessage = null; channel.port1.close(); } catch (_) {}
                  channel = null;
                }
                try { frame.src = "about:blank"; } catch (_) {}
                try { frame.remove(); } catch (_) {}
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
                    rollback();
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
                    if (!live()) { teardownFrame(); return; }
                    reply({ ok: true, data });
                  } catch (err) {
                    if (!disposed && live() && [401, 403, 404, 503].includes(err.status)) {
                      rollback();
                      if (typeof render === "function") render({ silent: true });
                    }
                    reply({ ok: false, status: err.status || 500, error: err.message || "Request failed" });
                  } finally {
                    if (ctrl) activeControllers.delete(ctrl);
                  }
                };
                try {
                  frame.contentWindow.postMessage({
                    type: "nerv:init",
                    featureId: feature.id,
                    workspaceId: ws,
                    lang,
                    revision: catalog.revision
                  }, "*", [channel.port2]);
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
              menu: { id: extId, path: spec.route, title: labelText, railGroup: "workflow", injectIfMissing: true }
            };
            if (Array.isArray(spec.legacy_prefixes)) {
              for (const lp of spec.legacy_prefixes) {
                if (!registry.isSafeSameOriginPath(lp)) throw new Error("Invalid legacy prefix");
              }
              desc.route.legacyPrefixes = spec.legacy_prefixes;
            }
            registry.registerPlugin(desc);
            owned.push(extId);
            cleanups.push(() => rollback());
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
    async function reload() {
      await sync();
      if (zone && (appPath().startsWith("/plugins/") ||
          (typeof NervExtensionRegistry !== "undefined" && NervExtensionRegistry.isPackageOwnedPath?.(appPath())))) {
        render({silent:true});
      }
    }
    return {sync, clear, reload};
  })();
