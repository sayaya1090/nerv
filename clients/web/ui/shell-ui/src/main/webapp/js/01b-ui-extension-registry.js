  // CASE-NERV-1252: Declarative UI Extension Point Registry (zero DOM dependencies).
  // Separates Core Shell (router/nav/slot host) from Feature Plugins (routes, menus, dashboard widgets, onboarding).
  // Metadata fields (id, order, depends_on, permissions, extension_points) align with #1220 / #1221.
  const NervExtensionRegistry = (() => {
    const plugins = new Map();
    const unregistered = new Map();
    const listeners = new Set();

    function safeDecode(value) {
      try { return decodeURIComponent(value); } catch { return value; }
    }

    function hasQueryParam(queryStr, key) {
      const raw = String(queryStr || "").replace(/^\?/, "");
      if (!raw) return false;
      for (const part of raw.split("&")) {
        if (!part) continue;
        const eqIdx = part.indexOf("=");
        const rawKey = eqIdx >= 0 ? part.slice(0, eqIdx) : part;
        if (safeDecode(rawKey) === key) return true;
      }
      return false;
    }

    function normalizePath(raw) {
      const clean = String(raw || "").split(/[?#]/)[0].trim();
      if (!clean) return "/";
      return clean.length > 1 ? clean.replace(/\/+$/, "") : clean;
    }

    // CASE-NERV-1288: Strictly reject external arbitrary URLs; allow same-origin root-relative paths only.
    function isSafeSameOriginPath(raw) {
      const s = String(raw || "").trim();
      if (!s) return false;
      if (!s.startsWith("/") || s.startsWith("//")) return false;
      if (/^(?:[a-z][a-z0-9+.-]*:)/i.test(s)) return false;
      if (/(?:^|\/)\.\.(?:\/|$)/.test(s.split(/[?#]/)[0])) return false;
      return true;
    }

    function normalizePackageSpec(raw, id) {
      if (!raw || typeof raw !== "object") return null;
      const spec = { id: String(id || "").trim() };
      for (const field of ["api_path", "bundle_path", "css_path", "i18n_path", "route"]) {
        if (raw[field] != null && String(raw[field]).trim() !== "") {
          const val = String(raw[field]).trim();
          if (!isSafeSameOriginPath(val)) {
            throw new Error(`Unsafe external or non-root-relative path for ${field}: ${val}`);
          }
          spec[field] = val;
        }
      }
      if (Array.isArray(raw.scopes)) spec.scopes = raw.scopes.map(s => String(s || "").trim()).filter(Boolean);
      if (raw.data_version != null) spec.data_version = String(raw.data_version);
      return spec;
    }

    function emitChange(event) {
      for (const fn of listeners) {
        try { fn(event); } catch (_) { /* isolate listener errors */ }
      }
    }

    function normalizeDescriptor(desc) {
      if (!desc || typeof desc !== "object") throw new Error("Plugin descriptor must be an object");
      const id = String(desc.id || "").trim();
      if (!id) throw new Error("Plugin descriptor requires a non-empty id");
      const extPoints = Array.isArray(desc.extension_points)
        ? desc.extension_points.map(s => String(s || "").trim()).filter(Boolean)
        : [];
      const route = desc.route && typeof desc.route === "object" ? {
        path: desc.route.path ? normalizePath(desc.route.path) : "",
        prefixes: Array.isArray(desc.route.prefixes) ? desc.route.prefixes.map(p => String(p || "")) : [],
        match: typeof desc.route.match === "function" ? desc.route.match : null,
        detailExtractor: typeof desc.route.detailExtractor === "function" ? desc.route.detailExtractor : null,
        render: typeof desc.route.render === "function" ? desc.route.render : null,
        fallbackNotice: desc.route.fallbackNotice ? String(desc.route.fallbackNotice) : ""
      } : null;
      const menu = desc.menu && typeof desc.menu === "object" ? {
        id: String(desc.menu.id || id).trim(),
        path: desc.menu.path ? normalizePath(desc.menu.path) : (route?.path || "/" + id),
        title: String(desc.menu.title || id),
        shortTitle: desc.menu.shortTitle ? String(desc.menu.shortTitle) : "",
        subTitle: desc.menu.subTitle ? String(desc.menu.subTitle) : "",
        railGroup: String(desc.menu.railGroup || "scope"),
        icon: Array.isArray(desc.menu.icon) ? desc.menu.icon : null,
        showInRail: desc.menu.showInRail !== false,
        injectIfMissing: Boolean(desc.menu.injectIfMissing),
        order: Number.isFinite(Number(desc.menu.order)) ? Number(desc.menu.order) : (Number(desc.order) || 100)
      } : null;
      const dashboardWidgets = Array.isArray(desc.dashboardWidgets)
        ? desc.dashboardWidgets.filter(w => w && typeof w === "object" && w.id).map(w => ({
          id: String(w.id),
          pluginId: id,
          slot: String(w.slot || "extensions"),
          order: Number.isFinite(Number(w.order)) ? Number(w.order) : 100,
          render: typeof w.render === "function" ? w.render : null
        }))
        : [];
      return {
        id,
        builtin: Boolean(desc.builtin),
        enabled: desc.enabled !== false,
        order: Number.isFinite(Number(desc.order)) ? Number(desc.order) : 100,
        depends_on: Array.isArray(desc.depends_on) ? desc.depends_on.map(String) : [],
        permissions: Array.isArray(desc.permissions) ? desc.permissions.map(String) : [],
        extension_points: extPoints,
        route,
        menu,
        package: normalizePackageSpec(desc.package, id),
        dashboardWidgets,
        onboarding: desc.onboarding && typeof desc.onboarding === "object" ? desc.onboarding : null
      };
    }

    function registerPlugin(desc) {
      const normalized = normalizeDescriptor(desc);
      if (plugins.has(normalized.id)) {
        throw new Error(`Plugin "${normalized.id}" is already registered`);
      }
      unregistered.delete(normalized.id);
      plugins.set(normalized.id, normalized);
      emitChange({ type: "register", id: normalized.id });
      return normalized;
    }

    function unregisterPlugin(id) {
      const key = String(id || "").trim();
      if (!plugins.has(key)) return false;
      unregistered.set(key, plugins.get(key));
      plugins.delete(key);
      emitChange({ type: "unregister", id: key });
      return true;
    }

    function setPluginEnabled(id, enabled) {
      const key = String(id || "").trim();
      const entry = plugins.get(key);
      if (!entry) return false;
      const next = Boolean(enabled);
      if (entry.enabled === next) return true;
      entry.enabled = next;
      emitChange({ type: "toggle", id: key, enabled: next });
      return true;
    }

    function isPluginEnabled(id) {
      const key = String(id || "").trim();
      if (unregistered.has(key)) return false;
      const entry = plugins.get(key);
      if (!entry) return true; // Unknown/server-only menu with no registration history stays compatible
      return entry.enabled;
    }

    function isPluginUnregistered(id) {
      return unregistered.has(String(id || "").trim());
    }

    function getPlugin(id) {
      return plugins.get(String(id || "").trim()) || null;
    }

    function listPlugins({ enabledOnly = false } = {}) {
      return [...plugins.values()]
        .filter(p => !enabledOnly || p.enabled)
        .sort((a, b) => a.order - b.order || a.id.localeCompare(b.id));
    }

    function matchesPluginRoute(plugin, path, queryStr) {
      const rt = plugin?.route;
      if (!rt) return false;
      if (rt.match && rt.match(path, queryStr)) return true;
      if (rt.path && path === rt.path) return true;
      for (const prefix of rt.prefixes) {
        if (!prefix) continue;
        if (prefix.endsWith("/")) {
          if (path.startsWith(prefix)) return true;
        } else if (path === prefix || path.startsWith(prefix + "/")) {
          return true;
        }
      }
      return false;
    }

    function resolveMenus(serverMenus) {
      const base = Array.isArray(serverMenus) ? serverMenus.filter(m => m && isPluginEnabled(m.id)) : [];
      const existingIds = new Set(base.map(m => m.id));
      const extras = [];
      for (const p of listPlugins({ enabledOnly: true })) {
        if (!p.menu || !p.menu.injectIfMissing) continue;
        if (existingIds.has(p.menu.id)) continue;
        extras.push({
          id: p.menu.id,
          path: p.menu.path,
          title: p.menu.title,
          shortTitle: p.menu.shortTitle,
          subTitle: p.menu.subTitle,
          badge: 0,
          pluginId: p.id,
          order: p.menu.order
        });
      }
      extras.sort((a, b) => a.order - b.order || a.id.localeCompare(b.id));
      return [...base, ...extras];
    }

    function matchRoute(rawPath, serverMenus, queryStr = "", translateFn = (_k, fb) => fb) {
      const path = normalizePath(rawPath);
      const effectiveMenus = resolveMenus(serverMenus);
      const search = String(queryStr || "");

      // 1. Special built-in dashboard flow query route (?flow or ?flow=abc -> dashboard; ?workflow=abc -> cases)
      if (path === "/work/runs" && hasQueryParam(search, "flow") && effectiveMenus.some(m => m.id === "dashboard")) {
        return { id: "dashboard", title: translateFn("dashboard.flow", "Work flow"), path };
      }

      // 2. Standalone shell routes (settings, onboarding) when enabled
      if (path === "/settings" && isPluginEnabled("settings")) {
        return { id: "settings", title: translateFn("menu.settings", "Settings & Diagnostics"), path: "/settings" };
      }
      if (path === "/onboarding" && isPluginEnabled("onboarding")) {
        return { id: "onboarding", title: translateFn("menu.onboarding", "Get Started · Onboarding"), path: "/onboarding" };
      }

      // 3. Match against effective menus using declarative plugin route descriptors
      for (const m of effectiveMenus) {
        if (m.path === path) return m;
        const p = plugins.get(m.pluginId || m.id);
        if (p && p.enabled && matchesPluginRoute(p, path, search)) return m;
      }

      // 4. Match against enabled non-menu custom plugins that own a declarative route
      for (const p of listPlugins({ enabledOnly: true })) {
        if (!p.builtin && matchesPluginRoute(p, path, search)) {
          return {
            id: p.menu?.id || p.id,
            title: p.menu?.title || p.id,
            path: p.route.path || path,
            pluginId: p.id
          };
        }
      }
      return null;
    }

    function findDisabledRoute(rawPath, queryStr = "") {
      const path = normalizePath(rawPath);
      for (const p of plugins.values()) {
        if (p.enabled) continue;
        if (matchesPluginRoute(p, path, queryStr)) return { ...p, state: "disabled" };
      }
      for (const p of unregistered.values()) {
        if (matchesPluginRoute(p, path, queryStr)) return { ...p, state: "unregistered" };
      }
      return null;
    }

    function extractDetail(menuId, curAppPath) {
      const p = plugins.get(String(menuId || "").trim());
      if (p?.route?.detailExtractor) {
        const extracted = p.route.detailExtractor(String(curAppPath || ""), safeDecode);
        if (extracted) return extracted;
      }
      return "";
    }

    function railGroupForMenu(menuId) {
      const p = plugins.get(String(menuId || "").trim());
      if (p?.menu?.railGroup) return p.menu.railGroup;
      return "scope";
    }

    function iconForMenu(menuId, builtinIcons) {
      const p = plugins.get(String(menuId || "").trim());
      if (p?.menu?.icon) return p.menu.icon;
      return builtinIcons ? builtinIcons[menuId] : null;
    }

    function resolveDashboardWidgets(slot = "extensions") {
      const target = String(slot || "extensions");
      const list = [];
      for (const p of listPlugins({ enabledOnly: true })) {
        for (const w of p.dashboardWidgets) {
          if (w.slot === target) list.push(w);
        }
      }
      return list.sort((a, b) => a.order - b.order || a.id.localeCompare(b.id));
    }

    function subscribe(fn) {
      if (typeof fn !== "function") return () => {};
      listeners.add(fn);
      return () => listeners.delete(fn);
    }

    function registerBuiltinPlugins() {
      const builtins = [
        {
          id: "dashboard", builtin: true, order: 10,
          extension_points: ["route", "menu", "dashboard_widget"],
          route: { path: "/dashboard", prefixes: ["/dashboard"] },
          menu: { id: "dashboard", path: "/dashboard", title: "Dashboard", railGroup: "workflow", order: 10 }
        },
        {
          id: "inbox", builtin: true, order: 20,
          extension_points: ["route", "menu"],
          route: { path: "/inbox", prefixes: ["/inbox"] },
          menu: { id: "inbox", path: "/inbox", title: "Decision Inbox", railGroup: "workflow", order: 20 }
        },
        {
          id: "cases", builtin: true, order: 30,
          extension_points: ["route", "menu"],
          route: {
            path: "/work",
            prefixes: ["/work", "/cases"],
            detailExtractor: (p, dec) => p.startsWith("/work/cases/") ? dec(p.slice(12)) : ""
          },
          menu: { id: "cases", path: "/work", title: "Work", railGroup: "workflow", order: 30 }
        },
        {
          id: "releases", builtin: true, order: 40,
          extension_points: ["route", "menu"],
          route: {
            path: "/releases",
            prefixes: ["/releases"],
            detailExtractor: p => p.startsWith("/releases/") ? p.slice(10) : ""
          },
          menu: { id: "releases", path: "/releases", title: "Releases & Deployments", railGroup: "workflow", order: 40 }
        },
        {
          id: "hub", builtin: true, order: 50,
          extension_points: ["route", "menu"],
          route: {
            path: "/hub",
            prefixes: ["/hub"],
            detailExtractor: (p, dec) => p.startsWith("/hub/") ? dec(p.slice(5)) : ""
          },
          menu: { id: "hub", path: "/hub", title: "Artifact Hub", railGroup: "workflow", order: 50 }
        },
        {
          id: "seats", builtin: true, order: 60,
          extension_points: ["route", "menu"],
          route: {
            path: "/companions",
            prefixes: ["/companions", "/seats"],
            detailExtractor: (p, dec) => p.startsWith("/companions/") ? dec(p.slice(12)) : (p.startsWith("/seats/") ? dec(p.slice(7)) : "")
          },
          menu: { id: "seats", path: "/companions", title: "Companions", railGroup: "organization", order: 60 }
        },
        {
          id: "agents", builtin: true, order: 65,
          extension_points: ["route"],
          route: { path: "/agents", prefixes: ["/agents"] },
          menu: { id: "agents", path: "/agents", title: "Runtimes & Scheduler", railGroup: "organization", showInRail: false, order: 65 }
        },
        {
          id: "cost", builtin: true, order: 70,
          extension_points: ["route"],
          route: { path: "/cost", prefixes: ["/cost"] },
          menu: { id: "cost", path: "/cost", title: "Cost", railGroup: "organization", showInRail: false, order: 70 }
        },
        {
          id: "projects", builtin: true, order: 80,
          extension_points: ["route", "menu"],
          route: {
            path: "/projects",
            prefixes: ["/projects"],
            detailExtractor: p => p.startsWith("/projects/") ? p.slice(10) : ""
          },
          menu: { id: "projects", path: "/projects", title: "Projects", railGroup: "scope", order: 80 }
        },
        {
          id: "settings", builtin: true, order: 90,
          extension_points: ["route"],
          route: { path: "/settings", prefixes: ["/settings"] },
          menu: { id: "settings", path: "/settings", title: "Settings & Diagnostics", railGroup: "scope", showInRail: false, order: 90 }
        },
        {
          id: "onboarding", builtin: true, order: 95,
          extension_points: ["route", "onboarding"],
          route: { path: "/onboarding", prefixes: ["/onboarding"] },
          menu: { id: "onboarding", path: "/onboarding", title: "Get Started · Onboarding", railGroup: "scope", showInRail: false, order: 95 }
        }
      ];
      for (const b of builtins) {
        if (!plugins.has(b.id) && !unregistered.has(b.id)) registerPlugin(b);
      }
    }

    // CASE-NERV-1288: Built-in split asset metadata map (no external URLs; same-origin /packages/* only)
    const BUILTIN_SPLIT_ASSETS = Object.freeze({
      agents: { i18n_path: "/packages/agents/i18n.{lang}.json" },
      cases: { css_path: "/packages/cases/bundle.css", i18n_path: "/packages/cases/i18n.{lang}.json" },
      cost: { i18n_path: "/packages/cost/i18n.{lang}.json" },
      hub: { i18n_path: "/packages/hub/i18n.{lang}.json" },
      inbox: { i18n_path: "/packages/inbox/i18n.{lang}.json" },
      releases: { css_path: "/packages/releases/bundle.css", i18n_path: "/packages/releases/i18n.{lang}.json" },
      seats: { i18n_path: "/packages/seats/i18n.{lang}.json" },
      projects: { css_path: "/packages/projects/bundle.css" },
      settings: { css_path: "/packages/settings/bundle.css", bundle_path: "/packages/settings/bundle.js", i18n_path: "/packages/settings/i18n.{lang}.json" },
      onboarding: { css_path: "/packages/onboarding/bundle.css", bundle_path: "/packages/onboarding/bundle.js" }
    });

    const hostAllowedIds = new Set();
    let hostManifestApplied = false;

    function getPackageSpec(id) {
      const key = String(id || "").trim();
      const entry = plugins.get(key);
      const base = BUILTIN_SPLIT_ASSETS[key] ? { ...BUILTIN_SPLIT_ASSETS[key] } : {};
      const custom = entry?.package ? { ...entry.package } : {};
      const merged = { id: key, ...base, ...custom };
      return (merged.bundle_path || merged.css_path || merged.i18n_path || merged.api_path) ? merged : null;
    }

    function isHostAllowed(id) {
      const key = String(id || "").trim();
      if (!isPluginEnabled(key)) return false;
      if (!hostManifestApplied) return true;
      if (key === "settings" || key === "onboarding" || key === "dashboard") return isPluginEnabled(key);
      return hostAllowedIds.has(key);
    }

    /**
     * CASE-NERV-1288: Assemble/reconcile extensions from host-provided allowed package manifest
     * (supports both #1286 GET /api/capabilities features[].package and legacy /api/menus payloads).
     */
    function applyHostPackageManifest(manifest, opts = {}) {
      if (!manifest || typeof manifest !== "object") return { applied: false, enabled: [], disabled: [], rejected: [] };
      const enabled = [];
      const disabled = [];
      const rejected = [];
      const nextAllowed = new Set(["dashboard", "settings", "onboarding"]);

      // 1. #1286 Capabilities v1 payload with features[] and optional features[].package
      if (Array.isArray(manifest.features)) {
        for (const f of manifest.features) {
          if (!f || typeof f !== "object") continue;
          const state = String(f.effective_state || "").toLowerCase();
          const isAllowed = state === "enabled";
          const extIds = Array.isArray(f.ui_extension_ids) && f.ui_extension_ids.length
            ? f.ui_extension_ids.map(x => String(x || "").trim()).filter(Boolean)
            : (f.id ? [String(f.id).trim()] : []);

          // Authenticated ES modules publish their menu only after activate succeeds.
          // Never send these URLs through the static script loader.
          const authenticatedModule = f.package?.bundle_path === "/api/packages/" + f.id + "/bundle.js";
          if (!authenticatedModule && f.package && typeof f.package === "object") {
            let pkgSpec = null;
            try {
              pkgSpec = normalizePackageSpec(f.package, f.id);
            } catch (err) {
              rejected.push({ id: String(f.id || ""), reason: err.message });
              continue;
            }
            for (const extId of extIds) {
              if (!plugins.has(extId) && !unregistered.has(extId) && isAllowed && pkgSpec.route) {
                registerPlugin({
                  id: extId,
                  builtin: false,
                  enabled: true,
                  order: Number.isFinite(Number(f.order)) ? Number(f.order) : 75,
                  depends_on: Array.isArray(f.depends_on) ? f.depends_on : [],
                  permissions: Array.isArray(f.permissions) ? f.permissions : [],
                  extension_points: Array.isArray(f.extension_points) ? f.extension_points : ["route", "menu"],
                  route: { path: pkgSpec.route, prefixes: [pkgSpec.route] },
                  menu: {
                    id: extId,
                    path: pkgSpec.route,
                    title: String(f.title || f.label || extId),
                    railGroup: "workflow",
                    injectIfMissing: true,
                    order: Number.isFinite(Number(f.order)) ? Number(f.order) : 75
                  },
                  package: pkgSpec
                });
              } else if (plugins.has(extId)) {
                plugins.get(extId).package = pkgSpec;
              }
            }
          }

          for (const extId of extIds) {
            if (isAllowed) {
              nextAllowed.add(extId);
              if (plugins.has(extId) && !plugins.get(extId).enabled) {
                setPluginEnabled(extId, true);
              }
              enabled.push(extId);
            } else if (state === "disabled" || state === "blocked") {
              if (plugins.has(extId) && plugins.get(extId).enabled) {
                setPluginEnabled(extId, false);
              }
              disabled.push(extId);
            }
          }
        }
        // Revoke any non-builtin host packages that disappeared from the manifest
        if (opts.strictRevoke !== false) {
          for (const p of [...plugins.values()]) {
            if (!p.builtin && !nextAllowed.has(p.id)) {
              unregisterPlugin(p.id);
              disabled.push(p.id);
            }
          }
        }
      }

      // 2. Legacy /api/menus host list (existing installations without /api/capabilities)
      if (Array.isArray(manifest.menus)) {
        for (const m of manifest.menus) {
          if (m && m.id && !unregistered.has(String(m.id).trim())) {
            const mid = String(m.id).trim();
            nextAllowed.add(mid);
            if (!enabled.includes(mid)) enabled.push(mid);
          }
        }
      }

      hostAllowedIds.clear();
      for (const id of nextAllowed) hostAllowedIds.add(id);
      hostManifestApplied = true;
      emitChange({ type: "manifest", enabled, disabled, rejected });
      return { applied: true, enabled, disabled, rejected };
    }

    function resetHostManifest() {
      hostAllowedIds.clear();
      hostManifestApplied = false;
    }

    registerBuiltinPlugins();

    return Object.freeze({
      registerPlugin,
      unregisterPlugin,
      setPluginEnabled,
      isPluginEnabled,
      isPluginUnregistered,
      isHostAllowed,
      isSafeSameOriginPath,
      getPackageSpec,
      applyHostPackageManifest,
      resetHostManifest,
      getPlugin,
      listPlugins,
      resolveMenus,
      matchRoute,
      findDisabledRoute,
      extractDetail,
      railGroupForMenu,
      iconForMenu,
      resolveDashboardWidgets,
      subscribe,
      registerBuiltinPlugins
    });
  })();
  if (typeof globalThis !== "undefined") globalThis.NervExtensionRegistry = NervExtensionRegistry;
  if (typeof window !== "undefined") window.NervExtensions = NervExtensionRegistry;
