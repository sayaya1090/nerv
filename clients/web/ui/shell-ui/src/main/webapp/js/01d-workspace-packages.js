  // Trusted node-installed modules use the authenticated v1 catalog, independently
  // of the static asset manifest. Never import a URL supplied by a third party.
  const workspacePackages = (() => {
    let generation = 0;
    const cleanups = [];
    function clear() {
      generation++;
      for (const dispose of cleanups.splice(0)) {
        try { dispose(); } catch (_) { /* isolate cleanup failures */ }
      }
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
        if (spec.bundle_path !== prefix + "bundle.js" || spec.api_path !== prefix + "read") return;
        const registry = NervExtensionRegistry;
        const owned = [];
        const localCleanups = [];
        const rollback = () => {
          for (const fn of localCleanups.splice(0)) {
            try { fn(); } catch (_) { /* isolate cleanup failures */ }
          }
          if (typeof document !== "undefined" && document.head) {
            document.head.querySelector(`style[data-nerv-pkg-style="${feature.id}"]`)?.remove();
          }
          owned.splice(0).forEach(id => registry.unregisterPlugin(id));
        };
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
