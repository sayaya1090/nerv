  // CASE-NERV-1252 / CASE-NERV-1276: Declarative UI Extension Point Registry (zero DOM dependencies).
  // Separates Core Shell (router/nav/slot host) from Feature Plugins (routes, menus, subtabs, drawers,
  // action slots, dashboard widgets, entity links, onboarding, and lifecycle hooks).
  // Metadata fields (id, order, depends_on, permissions, extension_points) align with #1220 / #1221.
  const NervExtensionRegistry = (() => {
    const plugins = new Map();
    const unregistered = new Map();
    const featureModules = new Map();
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
      if (Array.isArray(raw.css_deps)) {
        const deps = [];
        for (const dep of raw.css_deps) {
          if (!dep || typeof dep !== "object") continue;
          const depId = String(dep.id || "").trim();
          const depPath = String(dep.css_path || "").trim();
          if (!depId || !depPath) continue;
          if (!isSafeSameOriginPath(depPath)) {
            throw new Error(`Unsafe external or non-root-relative path for css_deps[${depId}]: ${depPath}`);
          }
          deps.push({ id: depId, css_path: depPath });
        }
        if (deps.length > 0) spec.css_deps = deps;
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

    function normalizeEntityLinks(raw) {
      if (!Array.isArray(raw)) return [];
      return raw
        .filter(e => e && typeof e === "object" && e.kind && e.prefix)
        .map(e => ({
          kind: String(e.kind).trim(),
          prefix: String(e.prefix).trim(),
          pattern: e.pattern instanceof RegExp ? e.pattern : new RegExp("^" + String(e.prefix).replace(/[.*+?^${}()|[\]\\]/g, "\\$&") + "[A-Za-z0-9._-]+$"),
          routeForId: typeof e.routeForId === "function" ? e.routeForId : null
        }));
    }

    function normalizeSubtab(raw, fallbackId, fallbackOrder) {
      if (!raw || typeof raw !== "object" || !raw.group) return null;
      return {
        id: String(raw.id || fallbackId).trim(),
        group: String(raw.group).trim(),
        parentMenuId: String(raw.parentMenuId || fallbackId).trim(),
        path: raw.path ? normalizePath(raw.path) : ("/" + fallbackId),
        labelKey: raw.labelKey ? String(raw.labelKey) : "",
        defaultLabel: String(raw.defaultLabel || raw.label || fallbackId),
        icon: Array.isArray(raw.icon) ? raw.icon : null,
        order: Number.isFinite(Number(raw.order)) ? Number(raw.order) : fallbackOrder
      };
    }

    function normalizeDrawer(raw, pluginId) {
      if (!raw || typeof raw !== "object" || !raw.id) return null;
      return {
        id: String(raw.id).trim(),
        pluginId,
        slot: String(raw.slot || "toolbar"),
        order: Number.isFinite(Number(raw.order)) ? Number(raw.order) : 100,
        sync: typeof raw.sync === "function" ? raw.sync : null,
        close: typeof raw.close === "function" ? raw.close : null
      };
    }

    function normalizeActionSlots(raw, pluginId) {
      if (!Array.isArray(raw)) return [];
      return raw
        .filter(a => a && typeof a === "object" && a.id)
        .map(a => ({
          id: String(a.id).trim(),
          pluginId,
          slot: String(a.slot || "toolbar"),
          order: Number.isFinite(Number(a.order)) ? Number(a.order) : 100,
          render: typeof a.render === "function" ? a.render : null
        }));
    }

    function normalizeDescriptor(desc) {
      if (!desc || typeof desc !== "object") throw new Error("Plugin descriptor must be an object");
      const id = String(desc.id || "").trim();
      if (!id) throw new Error("Plugin descriptor requires a non-empty id");
      const order = Number.isFinite(Number(desc.order)) ? Number(desc.order) : 100;
      const extPoints = Array.isArray(desc.extension_points)
        ? desc.extension_points.map(s => String(s || "").trim()).filter(Boolean)
        : [];
      const route = desc.route && typeof desc.route === "object" ? {
        path: desc.route.path ? normalizePath(desc.route.path) : "",
        prefixes: Array.isArray(desc.route.prefixes) ? desc.route.prefixes.map(p => String(p || "")) : [],
        legacyPrefixes: Array.isArray(desc.route.legacyPrefixes)
          ? desc.route.legacyPrefixes.map(p => normalizePath(p)).filter(p => isSafeSameOriginPath(p))
          : [],
        acceptedPaths: Array.isArray(desc.route.acceptedPaths) ? desc.route.acceptedPaths.map(p => normalizePath(p)) : [],
        canonicalPath: desc.route.canonicalPath ? normalizePath(desc.route.canonicalPath) : "",
        endpoint: desc.route.endpoint != null ? String(desc.route.endpoint) : "",
        zonePrefixedEndpoint: Boolean(desc.route.zonePrefixedEndpoint),
        match: typeof desc.route.match === "function" ? desc.route.match : null,
        detailExtractor: typeof desc.route.detailExtractor === "function" ? desc.route.detailExtractor : null,
        titleDetail: typeof desc.route.titleDetail === "function" ? desc.route.titleDetail : null,
        titleLabel: typeof desc.route.titleLabel === "function" ? desc.route.titleLabel : null,
        canonicalize: typeof desc.route.canonicalize === "function" ? desc.route.canonicalize : null,
        legacyRedirect: typeof desc.route.legacyRedirect === "function" ? desc.route.legacyRedirect : null,
        resetPathOnWorkspaceSwitch: typeof desc.route.resetPathOnWorkspaceSwitch === "function" ? desc.route.resetPathOnWorkspaceSwitch : null,
        buildQuery: typeof desc.route.buildQuery === "function" ? desc.route.buildQuery : null,
        routeIdentityMode: desc.route.routeIdentityMode ? String(desc.route.routeIdentityMode) : "",
        supportsDepthTransition: Boolean(desc.route.supportsDepthTransition),
        focusAttrs: desc.route.focusAttrs && typeof desc.route.focusAttrs === "object"
          ? { detailAttr: String(desc.route.focusAttrs.detailAttr || ""), cardAttr: String(desc.route.focusAttrs.cardAttr || "") }
          : null,
        selectQueryParam: desc.route.selectQueryParam && typeof desc.route.selectQueryParam === "object"
          ? { param: String(desc.route.selectQueryParam.param || ""), attr: String(desc.route.selectQueryParam.attr || "") }
          : null,
        supportsOutputTail: Boolean(desc.route.supportsOutputTail),
        mergeOutput: typeof desc.route.mergeOutput === "function" ? desc.route.mergeOutput : null,
        canEditInView: typeof desc.route.canEditInView === "function" ? desc.route.canEditInView : null,
        needsExternalRefreshPoll: Boolean(desc.route.needsExternalRefreshPoll),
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
        railParent: desc.menu.railParent ? String(desc.menu.railParent).trim() : "",
        icon: Array.isArray(desc.menu.icon) ? desc.menu.icon : null,
        showInRail: desc.menu.showInRail !== false,
        injectIfMissing: Boolean(desc.menu.injectIfMissing),
        order: Number.isFinite(Number(desc.menu.order)) ? Number(desc.menu.order) : order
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
      const subtab = normalizeSubtab(desc.subtab, id, order);
      const drawer = normalizeDrawer(desc.drawer, id);
      const actionSlots = normalizeActionSlots(desc.actionSlots, id);
      const entityLinks = normalizeEntityLinks(desc.entityLinks);
      const lifecycle = desc.lifecycle && typeof desc.lifecycle === "object" ? {
        onActivate: typeof desc.lifecycle.onActivate === "function" ? desc.lifecycle.onActivate : null,
        onDeactivate: typeof desc.lifecycle.onDeactivate === "function" ? desc.lifecycle.onDeactivate : null,
        onSnapshot: typeof desc.lifecycle.onSnapshot === "function" ? desc.lifecycle.onSnapshot : null,
        onStreamEvent: typeof desc.lifecycle.onStreamEvent === "function" ? desc.lifecycle.onStreamEvent : null,
        onMenuSync: typeof desc.lifecycle.onMenuSync === "function" ? desc.lifecycle.onMenuSync : null
      } : null;
      return {
        id,
        builtin: Boolean(desc.builtin),
        enabled: desc.enabled !== false,
        order,
        depends_on: Array.isArray(desc.depends_on) ? desc.depends_on.map(String) : [],
        permissions: Array.isArray(desc.permissions) ? desc.permissions.map(String) : [],
        extension_points: extPoints,
        route,
        menu,
        package: normalizePackageSpec(desc.package, id),
        subtab,
        drawer,
        actionSlots,
        entityLinks,
        dashboardWidgets,
        lifecycle,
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
      const prev = plugins.get(key);
      unregistered.set(key, prev);
      plugins.delete(key);
      emitChange({ type: "unregister", id: key, plugin: prev });
      return true;
    }

    function setPluginEnabled(id, enabled) {
      const key = String(id || "").trim();
      const entry = plugins.get(key);
      if (!entry) return false;
      const next = Boolean(enabled);
      if (entry.enabled === next) return true;
      entry.enabled = next;
      emitChange({ type: "toggle", id: key, enabled: next, plugin: entry });
      return true;
    }

    function attachFeatureModule(id, mod) {
      const key = String(id || "").trim();
      if (!key || !mod || typeof mod !== "object") return false;
      const entry = plugins.get(key);
      const normalizedMod = {
        id: key,
        drawer: mod.drawer ? normalizeDrawer(mod.drawer, key) : null,
        actionSlots: Array.isArray(mod.actionSlots) ? normalizeActionSlots(mod.actionSlots, key) : [],
        routeHooks: mod.routeHooks && typeof mod.routeHooks === "object" ? { ...mod.routeHooks } : null,
        onActivate: typeof mod.onActivate === "function" ? mod.onActivate : null,
        onDeactivate: typeof mod.onDeactivate === "function" ? mod.onDeactivate : null,
        onSnapshot: typeof mod.onSnapshot === "function" ? mod.onSnapshot : null,
        onStreamEvent: typeof mod.onStreamEvent === "function" ? mod.onStreamEvent : null,
        onMenuSync: typeof mod.onMenuSync === "function" ? mod.onMenuSync : null,
        resolveWorkRoute: typeof mod.resolveWorkRoute === "function" ? mod.resolveWorkRoute : null,
        loadScreenWork: typeof mod.loadScreenWork === "function" ? mod.loadScreenWork : null,
        wrapRenderer: typeof mod.wrapRenderer === "function" ? mod.wrapRenderer : null
      };
      featureModules.set(key, normalizedMod);
      if (entry) {
        if (normalizedMod.drawer) entry.drawer = normalizedMod.drawer;
        if (normalizedMod.actionSlots.length > 0) entry.actionSlots = normalizedMod.actionSlots;
        if (normalizedMod.routeHooks && entry.route) {
          for (const [k, v] of Object.entries(normalizedMod.routeHooks)) {
            if (v !== undefined) entry.route[k] = v;
          }
        }
      }
      emitChange({ type: "attach_module", id: key });
      return true;
    }

    function detachFeatureModule(id) {
      const key = String(id || "").trim();
      if (!featureModules.has(key)) return false;
      featureModules.delete(key);
      emitChange({ type: "detach_module", id: key });
      return true;
    }

    function getFeatureModule(id) {
      const key = String(id || "").trim();
      if (!isPluginEnabled(key)) return null;
      return featureModules.get(key) || null;
    }

    function getRawFeatureModule(id) {
      return featureModules.get(String(id || "").trim()) || null;
    }

    function listFeatureModules({ enabledOnly = true } = {}) {
      const out = [];
      for (const [id, mod] of featureModules.entries()) {
        if (enabledOnly && !isPluginEnabled(id)) continue;
        out.push(mod);
      }
      return out;
    }

    function invokeDeactivate(id, ctx) {
      const key = String(id || "").trim();
      const plugin = plugins.get(key) || unregistered.get(key);
      const mod = featureModules.get(key);
      try { plugin?.drawer?.close?.(ctx); } catch (_) { /* isolate */ }
      try { plugin?.lifecycle?.onDeactivate?.(ctx); } catch (_) { /* isolate */ }
      if (mod?.drawer && mod.drawer !== plugin?.drawer) {
        try { mod.drawer.close?.(ctx); } catch (_) { /* isolate */ }
      }
      try { mod?.onDeactivate?.(ctx); } catch (_) { /* isolate */ }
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

    const RAIL_GROUP_ORDER = Object.freeze({ workflow: 0, organization: 1, scope: 2 });

    function railGroupRank(menuId) {
      const g = railGroupForMenu(menuId);
      return Object.prototype.hasOwnProperty.call(RAIL_GROUP_ORDER, g) ? RAIL_GROUP_ORDER[g] : 99;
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
      // CASE-NERV-1304: Stable-group by railGroup (workflow -> organization -> scope) so dynamically
      // injected workflow packages stay inside the workflow section without duplicating group headers.
      return [...base, ...extras]
        .map((m, idx) => ({ m, idx, rank: railGroupRank(m.pluginId || m.id) }))
        .sort((a, b) => a.rank - b.rank || a.idx - b.idx)
        .map(x => x.m);
    }

    function filterAcceptedServerMenus(serverMenus, knownEndpoints) {
      if (!Array.isArray(serverMenus)) return [];
      const out = [];
      for (const m of serverMenus) {
        if (!m || !m.id) continue;
        const p = plugins.get(m.id);
        const hasEndpoint = Boolean(p?.route?.endpoint || (knownEndpoints && Object.prototype.hasOwnProperty.call(knownEndpoints, m.id)));
        if (!hasEndpoint) continue;
        const accepted = m.path === "/" + m.id
          || Boolean(p?.route?.path && m.path === p.route.path)
          || Boolean(p?.route?.acceptedPaths && p.route.acceptedPaths.includes(m.path));
        if (!accepted) continue;
        if (p?.route?.canonicalPath && m.path !== p.route.canonicalPath) {
          out.push({ ...m, path: p.route.canonicalPath });
        } else {
          out.push(m);
        }
      }
      return out;
    }

    function resolveEndpoint(menuId, zone, fallbackEndpoints) {
      const key = String(menuId || "").trim();
      const p = plugins.get(key);
      if (p?.route?.endpoint) {
        return p.route.zonePrefixedEndpoint ? (String(zone || "") + "/" + p.route.endpoint) : p.route.endpoint;
      }
      if (fallbackEndpoints && Object.prototype.hasOwnProperty.call(fallbackEndpoints, key)) {
        return fallbackEndpoints[key];
      }
      return "";
    }

    function resolveRailParent(menuId) {
      const p = plugins.get(String(menuId || "").trim());
      if (p?.menu?.railParent) return p.menu.railParent;
      if (p?.subtab?.parentMenuId) return p.subtab.parentMenuId;
      return String(menuId || "").trim();
    }

    function isRailVisible(menuId) {
      const p = plugins.get(String(menuId || "").trim());
      if (!p || !p.menu) return true;
      return p.menu.showInRail !== false;
    }

    function resolveSubtabs(currentId, serverMenus, translateFn = (_k, fb) => fb) {
      const curKey = String(currentId || "").trim();
      if (!curKey || !isPluginEnabled(curKey)) return [];
      const curPlugin = plugins.get(curKey);
      const group = curPlugin?.subtab?.group;
      if (!group) return [];
      const effectiveMenus = resolveMenus(serverMenus);
      const avail = new Set(effectiveMenus.map(m => m.id));
      const tabs = [];
      for (const p of listPlugins({ enabledOnly: true })) {
        if (!p.subtab || p.subtab.group !== group) continue;
        if (!avail.has(p.id) && p.id !== curKey) continue;
        tabs.push({
          id: p.subtab.id,
          path: p.subtab.path,
          label: p.subtab.labelKey ? translateFn(p.subtab.labelKey, p.subtab.defaultLabel) : p.subtab.defaultLabel,
          icon: p.subtab.icon,
          order: p.subtab.order
        });
      }
      return tabs.sort((a, b) => a.order - b.order || a.id.localeCompare(b.id));
    }

    function resolveDrawers() {
      const out = [];
      for (const p of listPlugins({ enabledOnly: true })) {
        const mod = featureModules.get(p.id);
        const drawer = mod?.drawer || p.drawer;
        if (drawer) out.push(drawer);
      }
      return out.sort((a, b) => a.order - b.order || a.id.localeCompare(b.id));
    }

    function resolveActionSlots(slot = "toolbar") {
      const target = String(slot || "toolbar");
      const out = [];
      for (const p of listPlugins({ enabledOnly: true })) {
        const mod = featureModules.get(p.id);
        const items = (mod?.actionSlots && mod.actionSlots.length > 0) ? mod.actionSlots : p.actionSlots;
        for (const a of items || []) {
          if (a.slot === target) out.push(a);
        }
      }
      return out.sort((a, b) => a.order - b.order || a.id.localeCompare(b.id));
    }

    function resolveEntityKind(rawId) {
      const id = String(rawId || "").trim();
      if (!id) return "";
      for (const p of listPlugins({ enabledOnly: true })) {
        for (const spec of p.entityLinks || []) {
          if (spec.pattern.test(id)) return spec.kind;
        }
      }
      return "";
    }

    function resolveEntityRoute(rawId) {
      const id = String(rawId || "").trim();
      if (!id) return "";
      for (const p of listPlugins({ enabledOnly: true })) {
        for (const spec of p.entityLinks || []) {
          if (spec.pattern.test(id) && spec.routeForId) return spec.routeForId(id);
        }
      }
      return "";
    }

    function resolveEntityTokenRegex() {
      const prefixes = [];
      for (const p of listPlugins({ enabledOnly: true })) {
        for (const spec of p.entityLinks || []) {
          if (spec.prefix) prefixes.push(spec.prefix.replace(/[.*+?^${}()|[\]\\]/g, "\\$&") + "[A-Za-z0-9._-]+");
        }
      }
      if (!prefixes.length) return null;
      return new RegExp("(" + prefixes.join("|") + ")", "g");
    }

    function canonicalizePath(rawPath) {
      let cur = String(rawPath || "");
      for (const p of listPlugins({ enabledOnly: true })) {
        if (p.route?.canonicalize) {
          const next = p.route.canonicalize(cur);
          if (next) cur = next;
        }
      }
      return cur;
    }

    function resolveLegacyRedirect(rawPath, serverMenus) {
      for (const p of listPlugins({ enabledOnly: true })) {
        if (p.route?.legacyRedirect) {
          const next = p.route.legacyRedirect(rawPath, serverMenus);
          if (next) return next;
        }
      }
      return "";
    }

    function resolveWorkspaceSwitchReset(rawPath) {
      const p = String(rawPath || "");
      for (const plugin of listPlugins({ enabledOnly: true })) {
        if (plugin.route?.resetPathOnWorkspaceSwitch) {
          const target = plugin.route.resetPathOnWorkspaceSwitch(p);
          if (target) return target;
        }
      }
      return null;
    }

    function extractTitleDetail(menuId, curAppPath, detail, sanitizeFn) {
      const p = plugins.get(String(menuId || "").trim());
      if (p?.route?.titleDetail) {
        return p.route.titleDetail(String(curAppPath || ""), detail, sanitizeFn, safeDecode) || "";
      }
      return "";
    }

    function resolveTitleLabel(menu, curAppPath, translateFn = (_k, fb) => fb) {
      if (!menu) return "";
      const p = plugins.get(String(menu.pluginId || menu.id || "").trim());
      if (p?.route?.titleLabel) {
        const custom = p.route.titleLabel(String(curAppPath || ""), translateFn);
        if (custom) return custom;
      }
      return translateFn("menu." + menu.id, menu.title || menu.id);
    }

    function matchesLegacyPrefix(prefix, path) {
      if (!prefix) return false;
      return path === prefix || path.startsWith(prefix + "/");
    }

    function bestLegacyMatch(pluginList, path) {
      let best = null;
      let bestLen = -1;
      for (const p of pluginList) {
        if (!p || p.builtin || !Array.isArray(p.route?.legacyPrefixes)) continue;
        for (const pref of p.route.legacyPrefixes) {
          if (matchesLegacyPrefix(pref, path) && pref.length > bestLen) {
            best = p;
            bestLen = pref.length;
          }
        }
      }
      return best ? { plugin: best, len: bestLen } : null;
    }

    function isPackageOwnedPath(rawPath) {
      const path = normalizePath(rawPath);
      if (path.startsWith("/plugins/")) return true;
      const all = [...plugins.values(), ...unregistered.values()];
      return Boolean(bestLegacyMatch(all, path));
    }

    function matchRoute(rawPath, serverMenus, queryStr = "", translateFn = (_k, fb) => fb) {
      const path = normalizePath(rawPath);
      const effectiveMenus = resolveMenus(serverMenus);
      const search = String(queryStr || "");

      // 0. CASE-NERV-1309: Package-owned legacy links (longest-prefix match) take precedence over builtin routes;
      // if a package previously owned this legacy prefix and is now disabled/unregistered, block fallback cleanly.
      const activeLegacy = bestLegacyMatch(listPlugins({ enabledOnly: true }), path);
      const blockedLegacy = bestLegacyMatch(
        [...[...plugins.values()].filter(p => !p.enabled), ...unregistered.values()],
        path
      );
      if (blockedLegacy && (!activeLegacy || blockedLegacy.len >= activeLegacy.len)) {
        return null;
      }
      if (activeLegacy) {
        const p = activeLegacy.plugin;
        return {
          id: p.menu?.id || p.id,
          title: p.menu?.title || p.id,
          path: p.route.path || path,
          pluginId: p.id
        };
      }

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
      const disabledLegacy = bestLegacyMatch([...plugins.values()].filter(p => !p.enabled), path);
      if (disabledLegacy) return { ...disabledLegacy.plugin, state: "disabled" };
      const unregLegacy = bestLegacyMatch([...unregistered.values()], path);
      if (unregLegacy) return { ...unregLegacy.plugin, state: "unregistered" };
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
          route: {
            path: "/dashboard", prefixes: ["/dashboard"], endpoint: "dashboard",
            needsExternalRefreshPoll: true
          },
          menu: { id: "dashboard", path: "/dashboard", title: "Dashboard", railGroup: "workflow", order: 10 }
        },
        {
          id: "inbox", builtin: true, order: 20,
          extension_points: ["route", "menu", "drawer"],
          route: {
            path: "/inbox", prefixes: ["/inbox"], endpoint: "inbox",
            selectQueryParam: { param: "decision", attr: "data-decision-id" }
          },
          menu: { id: "inbox", path: "/inbox", title: "Decision Inbox", railGroup: "workflow", order: 20 }
        },
        {
          id: "cases", builtin: true, order: 30,
          extension_points: ["route", "menu", "entity_link"],
          route: {
            path: "/work", prefixes: ["/work", "/cases"], acceptedPaths: ["/work", "/cases"], canonicalPath: "/work",
            endpoint: "cases",
            detailExtractor: (p, dec) => p.startsWith("/work/cases/") ? dec(p.slice(12)) : "",
            titleDetail: (p, _d, san, dec) => {
              if (p.startsWith("/work/cases/")) return san(dec(p.slice(12)));
              if (p.startsWith("/work/routines/")) return san(dec(p.slice(15)));
              if (p.startsWith("/work/runs/")) return san(dec(p.slice(11)));
              return "";
            },
            titleLabel: (p, tr) => {
              if (p === "/work/cases" || p.startsWith("/work/cases/")) return tr("work.cases", "Cases");
              if (p === "/work/routines" || p.startsWith("/work/routines/")) return tr("work.routines", "Routines");
              if (p === "/work/runs" || p.startsWith("/work/runs/")) return tr("work.runs", "Run history");
              if (p === "/work") return tr("work.all", "All work");
              return "";
            },
            resetPathOnWorkspaceSwitch: p => p.startsWith("/work/") ? "/work" : (p.startsWith("/cases/") ? "/cases" : null),
            routeIdentityMode: "cases",
            supportsDepthTransition: true,
            focusAttrs: { detailAttr: "data-case-detail", cardAttr: "data-case-id" },
            selectQueryParam: { param: "run", attr: "data-case-run" },
            supportsOutputTail: true
          },
          entityLinks: [
            { kind: "case", prefix: "CASE-", routeForId: id => "/work/cases/" + encodeURIComponent(id) },
            { kind: "run", prefix: "RRUN-", routeForId: id => "/work/runs/" + encodeURIComponent(id) }
          ],
          menu: { id: "cases", path: "/work", title: "Work", railGroup: "workflow", order: 30 }
        },
        {
          id: "releases", builtin: true, order: 40,
          extension_points: ["route", "menu", "entity_link"],
          route: {
            path: "/releases", prefixes: ["/releases"], endpoint: "releases",
            detailExtractor: p => p.startsWith("/releases/") ? p.slice(10) : "",
            titleDetail: (_p, detail, san, dec) => {
              const d = String(detail || "").replace(/^\/+|\/+$/g, "");
              if (!d || d === "stages" || d === "stages/new") return "";
              if (d.startsWith("stages/")) return san(dec(d.slice(7).replace(/\/edit$/, "")));
              return san(dec(d));
            },
            legacyRedirect: (rawPath, serverMenus) => {
              const clean = String(rawPath || "").split(/[?#]/)[0].replace(/\/+$/, "");
              if (!clean || (clean !== "/projects" && !clean.startsWith("/projects/"))) return "";
              if (Array.isArray(serverMenus) && serverMenus.some(m => m.id === "projects")) return "";
              const suffix = String(rawPath).match(/[?#].*$/)?.[0] || "";
              if (clean === "/projects") return "/releases/stages" + suffix;
              const rest = clean.slice(10);
              if (!rest || rest === "new") return "/releases/stages/new" + suffix;
              if (rest.endsWith("/edit")) {
                const stageId = rest.slice(0, -5).replace(/\/+$/, "");
                return (stageId ? ("/releases/stages/" + stageId) : "/releases/stages") + suffix;
              }
              return "/releases/stages/" + rest + suffix;
            },
            resetPathOnWorkspaceSwitch: p => p.startsWith("/releases/") ? "/releases" : null,
            buildQuery: (_detail, opts) => opts?.forceExternalRefresh ? "&refresh=1" : "&async=1",
            canEditInView: body => Boolean(body?.can_operate_workspace_release),
            needsExternalRefreshPoll: true
          },
          entityLinks: [
            { kind: "release", prefix: "REL-", routeForId: id => "/releases/" + encodeURIComponent(id) }
          ],
          menu: { id: "releases", path: "/releases", title: "Releases & Deployments", railGroup: "workflow", order: 40 }
        },
        {
          id: "hub", builtin: true, order: 50,
          extension_points: ["route", "menu"],
          route: {
            path: "/hub", prefixes: ["/hub"], endpoint: "hub", zonePrefixedEndpoint: true,
            detailExtractor: (p, dec) => p.startsWith("/hub/") ? dec(p.slice(5)) : "",
            titleDetail: (_p, detail, san) => san(detail),
            resetPathOnWorkspaceSwitch: p => p.startsWith("/hub/") ? "/hub" : null
          },
          menu: { id: "hub", path: "/hub", title: "Artifact Hub", railGroup: "workflow", order: 50 }
        },
        {
          id: "seats", builtin: true, order: 60,
          extension_points: ["route", "menu", "subtab"],
          route: {
            path: "/companions", prefixes: ["/companions", "/seats"], acceptedPaths: ["/companions", "/seats"],
            endpoint: "seats",
            detailExtractor: (p, dec) => p.startsWith("/companions/") ? dec(p.slice(12)) : (p.startsWith("/seats/") ? dec(p.slice(7)) : ""),
            titleDetail: (_p, detail, san) => {
              const id = String(detail || "").replace(/\/edit$/, "");
              return id === "new" ? "" : san(id);
            },
            resetPathOnWorkspaceSwitch: p => (p.startsWith("/companions/") || p.startsWith("/seats/")) ? "/companions" : null,
            routeIdentityMode: "seats",
            supportsDepthTransition: true,
            focusAttrs: { detailAttr: "data-seat-detail", cardAttr: "data-seat-card" },
            supportsOutputTail: true,
            canEditInView: body => Boolean(body?.can_manage_workspace_seats)
          },
          subtab: {
            id: "seats", group: "companions", parentMenuId: "seats", path: "/companions",
            labelKey: "shell.companionTabs.seats", defaultLabel: "Companions", order: 10,
            icon: ["0 0 640 512", "M384 128a64 64 0 1 0 -128 0 64 64 0 1 0 128 0zm-176 0a112 112 0 1 1 224 0 112 112 0 1 1 -224 0zm252.8 76c5.9 2.6 12.4 4 19.2 4 26.5 0 48-21.5 48-48s-21.5-48-48-48l-.8 0c-1.6-16.6-5.8-32.4-12.1-47.1 4.2-.6 8.6-.9 12.9-.9 53 0 96 43 96 96s-43 96-96 96c-17.7 0-34.3-4.8-48.6-13.2 11.7-11.3 21.6-24.4 29.4-38.8zM208.6 242.8c-14.2 8.4-30.8 13.2-48.6 13.2-53 0-96-43-96-96s43-96 96-96c4.4 0 8.7 .3 12.9 .9-6.3 14.7-10.5 30.6-12.1 47.1l-.8 0c-26.5 0-48 21.5-48 48s21.5 48 48 48c6.8 0 13.3-1.4 19.2-4 7.8 14.4 17.7 27.5 29.4 38.8zM432 288l69.8 192-51.1 0-52.4-144-156.8 0-52.4 144-51.1 0 69.8-192 224 0zM151.2 304l-17.3 48-36.3 0-46.5 128-51.1 0 64-176 87.2 0zm354.8 48l-17.3-48 87.2 0 64 176-51.1 0-46.5-128-36.3 0z"]
          },
          menu: { id: "seats", path: "/companions", title: "Companions", railGroup: "organization", order: 60 }
        },
        {
          id: "agents", builtin: true, order: 65,
          extension_points: ["route", "subtab"],
          route: { path: "/agents", prefixes: ["/agents"], endpoint: "agents", supportsOutputTail: true },
          subtab: {
            id: "agents", group: "companions", parentMenuId: "seats", path: "/agents",
            labelKey: "shell.companionTabs.agents", defaultLabel: "Runtimes", order: 20,
            icon: ["0 0 512 512", "M464 256a208 208 0 1 1 -416 0 208 208 0 1 1 416 0zM0 256a256 256 0 1 0 512 0 256 256 0 1 0 -512 0zM232 120l0 148.8 10.7 7.1 96 64 20 13.3 26.6-39.9c-2.4-1.6-37.5-25-105.3-70.2l0-147.2-48 0 0 24z"]
          },
          menu: { id: "agents", path: "/agents", title: "Runtimes & Scheduler", railGroup: "organization", railParent: "seats", showInRail: false, order: 65 }
        },
        {
          id: "cost", builtin: true, order: 70,
          extension_points: ["route", "subtab"],
          route: { path: "/cost", prefixes: ["/cost"], endpoint: "telemetry/usage" },
          subtab: {
            id: "cost", group: "companions", parentMenuId: "seats", path: "/cost",
            labelKey: "shell.companionTabs.cost", defaultLabel: "Cost · Quality", order: 30,
            icon: ["0 0 512 512", "M64 64c0-17.7-14.3-32-32-32S0 46.3 0 64V400c0 44.2 35.8 80 80 80H480c17.7 0 32-14.3 32-32s-14.3-32-32-32H80c-8.8 0-16-7.2-16-16V64zm406.6 86.6c12.5-12.5 12.5-32.8 0-45.3s-32.8-12.5-45.3 0L320 210.7l-57.4-57.4c-12.5-12.5-32.8-12.5-45.3 0l-112 112c-12.5 12.5-12.5 32.8 0 45.3s32.8 12.5 45.3 0L240 221.3l57.4 57.4c12.5 12.5 32.8 12.5 45.3 0l128-128z"]
          },
          menu: { id: "cost", path: "/cost", title: "Cost", railGroup: "organization", railParent: "seats", showInRail: false, order: 70 }
        },
        {
          id: "projects", builtin: true, order: 80,
          extension_points: ["route", "menu"],
          route: {
            path: "/projects", prefixes: ["/projects"], endpoint: "workspace/projects",
            detailExtractor: p => p.startsWith("/projects/") ? p.slice(10) : "",
            titleDetail: (_p, detail, san) => {
              const id = String(detail || "").replace(/\/edit$/, "");
              return id === "new" ? "" : san(id);
            },
            resetPathOnWorkspaceSwitch: p => p.startsWith("/projects/") ? "/projects" : null
          },
          menu: { id: "projects", path: "/projects", title: "Projects", railGroup: "scope", order: 80 }
        },
        {
          id: "settings", builtin: true, order: 90,
          extension_points: ["route"],
          route: { path: "/settings", prefixes: ["/settings"], endpoint: "settings" },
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

    // CASE-NERV-1288 / CASE-NERV-1596: Built-in split asset metadata map.
    // Built-in CSS & JS bundle paths are generated by assemble-assets.mjs into
    // globalThis.__nervBuiltinPackageManifest (single source of truth from packages/manifest.json).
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

    function getBuiltinManifestSpec(key) {
      const m = typeof globalThis !== "undefined" ? globalThis.__nervBuiltinPackageManifest : null;
      const raw = m && typeof m === "object" ? m[key] : null;
      if (!raw || typeof raw !== "object") return null;
      const out = {};
      if (raw.css_path && isSafeSameOriginPath(raw.css_path)) out.css_path = String(raw.css_path).trim();
      if (Array.isArray(raw.css_deps) && raw.css_deps.length > 0 && m.__shared && typeof m.__shared === "object") {
        const deps = [];
        for (const depId of raw.css_deps) {
          const sh = m.__shared[depId];
          if (sh && sh.css_path && isSafeSameOriginPath(sh.css_path)) {
            deps.push({ id: String(depId), css_path: String(sh.css_path).trim() });
          }
        }
        if (deps.length > 0) out.css_deps = deps;
      }
      if (raw.bundle_path && isSafeSameOriginPath(raw.bundle_path)) out.bundle_path = String(raw.bundle_path).trim();
      return (out.css_path || out.css_deps || out.bundle_path) ? out : null;
    }

    function getPackageSpec(id) {
      const key = String(id || "").trim();
      const entry = plugins.get(key);
      const base = BUILTIN_SPLIT_ASSETS[key] ? { ...BUILTIN_SPLIT_ASSETS[key] } : {};
      const manifestSpec = getBuiltinManifestSpec(key);
      const custom = entry?.package ? { ...entry.package } : {};
      const merged = { id: key, ...base, ...(manifestSpec || {}), ...custom };
      return (merged.bundle_path || merged.css_path || (Array.isArray(merged.css_deps) && merged.css_deps.length > 0) || merged.i18n_path || merged.api_path) ? merged : null;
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
          // The workspace loader owns isolated routes. A placeholder here
          // would claim the ID before the authenticated frame can mount.
          const isolated = f.kind === "external" || f.package?.kind === "external" || f.package?.isolation === "iframe";
          if (!authenticatedModule && !isolated && f.package && typeof f.package === "object") {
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
                  dashboardWidgets: Array.isArray(f.dashboardWidgets)
                    ? f.dashboardWidgets
                    : (Array.isArray(f.package?.dashboard_widgets) ? f.package.dashboard_widgets : []),
                  package: pkgSpec
                });
              } else if (plugins.has(extId)) {
                const prevPkg = plugins.get(extId).package;
                if (prevPkg && Array.isArray(prevPkg.css_deps) && !Array.isArray(pkgSpec.css_deps)) {
                  pkgSpec.css_deps = prevPkg.css_deps;
                }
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
      attachFeatureModule,
      detachFeatureModule,
      getFeatureModule,
      getRawFeatureModule,
      listFeatureModules,
      invokeDeactivate,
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
      filterAcceptedServerMenus,
      resolveEndpoint,
      resolveRailParent,
      isRailVisible,
      resolveSubtabs,
      resolveDrawers,
      resolveActionSlots,
      resolveEntityKind,
      resolveEntityRoute,
      resolveEntityTokenRegex,
      canonicalizePath,
      resolveLegacyRedirect,
      resolveWorkspaceSwitchReset,
      extractTitleDetail,
      resolveTitleLabel,
      matchRoute,
      findDisabledRoute,
      isPackageOwnedPath,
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
