  // CASE-NERV-1288: Package-manifest-driven lazy loader for per-feature JS, CSS, and i18n bundles.
  // - Single-flight deduplication (0 duplicate requests on concurrent load / revisit)
  // - Strict same-origin path enforcement (rejects external arbitrary URLs)
  // - Permission & enabled gating (never loads unregistered, disabled, or unauthorized features)
  // - Full lifecycle cleanup on disable / unregister / permission revocation
  const NervPackageLoader = (() => {
    const loadedFeatures = new Map(); // id -> { cssLoaded, cssDepIds: Set<string>, jsLoaded, i18nLang, cleanups: Set<Function> }
    const sharedCssRefs = new Map();  // sharedId -> Set<featureId>
    const inFlight = new Map();       // key -> Promise
    const generations = new Map();    // id -> monotonic generation counter (bumped on unload/revoke)
    const metrics = {
      loads: 0,
      cssLoads: 0,
      sharedCssLoads: 0,
      jsLoads: 0,
      i18nLoads: 0,
      deduped: 0,
      skipped: 0,
      failures: 0,
      unloads: 0
    };

    function getGeneration(id) {
      return generations.get(id) || 0;
    }

    function isCurrentGeneration(id, gen) {
      return getGeneration(id) === gen;
    }

    function validateSameOriginPath(raw) {
      if (typeof NervExtensionRegistry !== "undefined" && typeof NervExtensionRegistry.isSafeSameOriginPath === "function") {
        return NervExtensionRegistry.isSafeSameOriginPath(raw);
      }
      const s = String(raw || "").trim();
      if (!s || !s.startsWith("/") || s.startsWith("//")) return false;
      if (/^(?:[a-z][a-z0-9+.-]*:)/i.test(s)) return false;
      if (/(?:^|\/)\.\.(?:\/|$)/.test(s.split(/[?#]/)[0])) return false;
      return true;
    }

    function canLoadFeature(id) {
      const key = String(id || "").trim();
      if (!key) return { ok: false, reason: "empty_id" };
      if (typeof NervExtensionRegistry !== "undefined") {
        if (NervExtensionRegistry.isPluginUnregistered(key)) return { ok: false, reason: "unregistered" };
        if (!NervExtensionRegistry.isPluginEnabled(key)) return { ok: false, reason: "disabled" };
        if (typeof NervExtensionRegistry.isHostAllowed === "function" && !NervExtensionRegistry.isHostAllowed(key)) {
          return { ok: false, reason: "unauthorized" };
        }
      }
      return { ok: true, reason: "" };
    }

    function withBase(relPath) {
      const basePrefix = typeof BASE === "string" ? BASE : "";
      return basePrefix + relPath;
    }

    function loadSharedCssOnce(sharedId, cssPath) {
      if (!validateSameOriginPath(cssPath)) {
        return Promise.reject(new Error(`Rejected external shared CSS path for ${sharedId}: ${cssPath}`));
      }
      const existing = typeof document !== "undefined"
        ? document.head?.querySelector(`link[data-nerv-shared-css="${sharedId}"]`)
        : null;
      if (existing && existing.dataset.loaded === "1") {
        metrics.deduped++;
        return Promise.resolve({ deduped: true });
      }
      const key = `shared-css:${sharedId}:${cssPath}`;
      if (inFlight.has(key)) {
        metrics.deduped++;
        return inFlight.get(key);
      }
      if (typeof document === "undefined" || !document.head) {
        return Promise.resolve({ skipped: true });
      }
      let p;
      p = new Promise((resolve, reject) => {
        const link = document.createElement("link");
        link.rel = "stylesheet";
        link.dataset.nervSharedCss = sharedId;
        link.href = withBase(cssPath);
        link.onload = () => {
          if (inFlight.get(key) === p) inFlight.delete(key);
          link.dataset.loaded = "1";
          metrics.sharedCssLoads++;
          resolve({ loaded: true });
        };
        link.onerror = () => {
          link.remove();
          if (inFlight.get(key) === p) inFlight.delete(key);
          metrics.failures++;
          reject(new Error(`Failed to load shared CSS bundle ${sharedId}: ${cssPath}`));
        };
        if (existing) existing.remove();
        // Insert shared CSS BEFORE any feature-specific CSS so cascade order stays console.css -> shared -> feature.
        const firstFeatureCss = document.head.querySelector("link[data-nerv-pkg-css]");
        if (firstFeatureCss && typeof document.head.insertBefore === "function") {
          document.head.insertBefore(link, firstFeatureCss);
        } else {
          document.head.append(link);
        }
      });
      inFlight.set(key, p);
      return p;
    }

    function retainSharedCss(sharedId, featureId) {
      let refs = sharedCssRefs.get(sharedId);
      if (!refs) {
        refs = new Set();
        sharedCssRefs.set(sharedId, refs);
      }
      refs.add(featureId);
    }

    function releaseSharedCssForFeature(featureId) {
      let removedAny = false;
      for (const [sharedId, refs] of [...sharedCssRefs.entries()]) {
        if (!refs.has(featureId)) continue;
        refs.delete(featureId);
        if (refs.size === 0) {
          sharedCssRefs.delete(sharedId);
          if (typeof document !== "undefined" && document.head) {
            const els = document.head.querySelectorAll
              ? document.head.querySelectorAll(`link[data-nerv-shared-css="${sharedId}"]`)
              : [];
            if (els.length > 0) {
              for (const el of els) el.remove();
              removedAny = true;
            } else {
              const el = document.head.querySelector(`link[data-nerv-shared-css="${sharedId}"]`);
              if (el) { el.remove(); removedAny = true; }
            }
          }
        }
      }
      return removedAny;
    }

    function loadCssOnce(id, cssPath, gen = getGeneration(id)) {
      if (!validateSameOriginPath(cssPath)) {
        return Promise.reject(new Error(`Rejected external CSS path for ${id}: ${cssPath}`));
      }
      const existing = typeof document !== "undefined"
        ? document.head?.querySelector(`link[data-nerv-pkg-css="${id}"]`)
        : null;
      if (existing && existing.dataset.loaded === "1") {
        metrics.deduped++;
        return Promise.resolve({ deduped: true });
      }
      const key = `css:${id}:${cssPath}`;
      if (inFlight.has(key)) {
        metrics.deduped++;
        return inFlight.get(key);
      }
      if (typeof document === "undefined" || !document.head) {
        return Promise.resolve({ skipped: true });
      }
      let p;
      p = new Promise((resolve, reject) => {
        const link = document.createElement("link");
        link.rel = "stylesheet";
        link.dataset.nervPkgCss = id;
        link.dataset.nervPkgGen = String(gen);
        link.href = withBase(cssPath);
        link.onload = () => {
          if (inFlight.get(key) === p) inFlight.delete(key);
          if (!isCurrentGeneration(id, gen)) {
            link.remove();
            resolve({ skipped: true, stale: true });
            return;
          }
          link.dataset.loaded = "1";
          metrics.cssLoads++;
          resolve({ loaded: true });
        };
        link.onerror = () => {
          link.remove();
          if (inFlight.get(key) === p) inFlight.delete(key);
          if (!isCurrentGeneration(id, gen)) {
            resolve({ skipped: true, stale: true });
            return;
          }
          metrics.failures++;
          reject(new Error(`Failed to load CSS package for ${id}: ${cssPath}`));
        };
        if (existing) existing.remove();
        document.head.append(link);
      });
      inFlight.set(key, p);
      return p;
    }

    function loadJsOnce(id, jsPath, gen = getGeneration(id)) {
      if (!validateSameOriginPath(jsPath)) {
        return Promise.reject(new Error(`Rejected external JS path for ${id}: ${jsPath}`));
      }
      const existing = typeof document !== "undefined"
        ? document.head?.querySelector(`script[data-nerv-pkg-js="${id}"]`)
        : null;
      if (existing && existing.dataset.loaded === "1") {
        metrics.deduped++;
        return Promise.resolve({ deduped: true });
      }
      const key = `js:${id}:${jsPath}`;
      if (inFlight.has(key)) {
        metrics.deduped++;
        return inFlight.get(key);
      }
      if (typeof document === "undefined" || !document.head) {
        return Promise.resolve({ skipped: true });
      }
      let p;
      p = new Promise((resolve, reject) => {
        const script = document.createElement("script");
        script.dataset.nervPkgJs = id;
        script.dataset.nervPkgGen = String(gen);
        script.src = withBase(jsPath);
        script.onload = () => {
          if (inFlight.get(key) === p) inFlight.delete(key);
          if (!isCurrentGeneration(id, gen)) {
            script.remove();
            resolve({ skipped: true, stale: true });
            return;
          }
          script.dataset.loaded = "1";
          metrics.jsLoads++;
          resolve({ loaded: true });
        };
        script.onerror = () => {
          script.remove();
          if (inFlight.get(key) === p) inFlight.delete(key);
          if (!isCurrentGeneration(id, gen)) {
            resolve({ skipped: true, stale: true });
            return;
          }
          metrics.failures++;
          reject(new Error(`Failed to load JS package for ${id}: ${jsPath}`));
        };
        if (existing) existing.remove();
        document.head.append(script);
      });
      inFlight.set(key, p);
      return p;
    }

    function loadI18nOnce(id, templatePath, locale, gen = getGeneration(id)) {
      const targetLang = String(locale || (typeof lang === "string" ? lang : "ko") || "ko");
      const i18nPath = String(templatePath || "").replace("{lang}", encodeURIComponent(targetLang));
      if (!validateSameOriginPath(i18nPath)) {
        return Promise.reject(new Error(`Rejected external i18n path for ${id}: ${i18nPath}`));
      }
      const st = loadedFeatures.get(id);
      if (st && st.i18nLang === targetLang) {
        metrics.deduped++;
        return Promise.resolve({ deduped: true });
      }
      const key = `i18n:${id}:${targetLang}`;
      if (inFlight.has(key)) {
        metrics.deduped++;
        return inFlight.get(key);
      }
      if (typeof fetch !== "function") {
        return Promise.resolve({ skipped: true });
      }
      let p;
      p = fetch(withBase(i18nPath), { credentials: "omit", cache: "no-store" })
        .then(res => {
          if (res.status === 404) return null; // Legacy server without split i18n bundle
          if (!res.ok) throw new Error(`HTTP ${res.status}`);
          return res.json();
        })
        .then(json => {
          if (inFlight.get(key) === p) inFlight.delete(key);
          if (!isCurrentGeneration(id, gen)) {
            return { skipped: true, stale: true };
          }
          if (json && typeof json === "object") {
            if (typeof labels !== "undefined" && labels && typeof labels === "object") {
              Object.assign(labels, json);
            }
            if (typeof window !== "undefined") {
              window.__nerv_labels = Object.freeze(Object.assign({}, window.__nerv_labels || {}, json));
            }
            metrics.i18nLoads++;
          }
          const cur = loadedFeatures.get(id) || { cssLoaded: false, jsLoaded: false, i18nLang: "", cleanups: new Set() };
          cur.i18nLang = targetLang;
          loadedFeatures.set(id, cur);
          return { loaded: Boolean(json) };
        })
        .catch(err => {
          if (inFlight.get(key) === p) inFlight.delete(key);
          if (!isCurrentGeneration(id, gen)) {
            return { skipped: true, stale: true };
          }
          metrics.failures++;
          throw err;
        });
      inFlight.set(key, p);
      return p;
    }

    async function ensureFeaturePackage(id, opts = {}) {
      const key = String(id || "").trim();
      const gate = canLoadFeature(key);
      if (!gate.ok) {
        metrics.skipped++;
        return { skipped: true, reason: gate.reason };
      }
      const spec = opts.spec || (typeof NervExtensionRegistry !== "undefined" ? NervExtensionRegistry.getPackageSpec(key) : null);
      if (!spec) return { skipped: true, reason: "no_package_spec" };

      const targetLang = String(opts.lang || (typeof lang === "string" ? lang : "ko") || "ko");
      const existingState = loadedFeatures.get(key);
      const cssDeps = Array.isArray(spec.css_deps) ? spec.css_deps.filter(d => d && d.id && d.css_path) : [];
      const cssDepsMounted = typeof document === "undefined" || !document.head
        ? true
        : cssDeps.every(d => Boolean(document.head.querySelector(`link[data-nerv-shared-css="${d.id}"][data-loaded="1"]`)));
      const cssDepsRetained = cssDeps.every(d => Boolean(sharedCssRefs.get(d.id)?.has(key)));
      const needsCssDeps = cssDeps.length > 0 && (!cssDepsMounted || !cssDepsRetained);
      const cssMounted = typeof document === "undefined" || !document.head
        ? true
        : Boolean(document.head.querySelector(`link[data-nerv-pkg-css="${key}"][data-loaded="1"]`));
      const needsCss = Boolean(spec.css_path) && (!(existingState && existingState.cssLoaded) || !cssMounted);
      const needsJs = Boolean(spec.bundle_path) && !(existingState && existingState.jsLoaded);
      const needsI18n = Boolean(spec.i18n_path) && !(existingState && existingState.i18nLang === targetLang);

      if (!needsCssDeps && !needsCss && !needsJs && !needsI18n) {
        metrics.deduped++;
        return { loaded: true, deduped: true };
      }

      const flightKey = `pkg:${key}:${targetLang}`;
      if (inFlight.has(flightKey)) {
        metrics.deduped++;
        return inFlight.get(flightKey);
      }

      const gen = getGeneration(key);
      let run;
      run = (async () => {
        // Load declared shared CSS dependencies in order BEFORE feature-specific CSS to guarantee cascade order.
        if (needsCssDeps) {
          for (const dep of cssDeps) {
            await loadSharedCssOnce(dep.id, dep.css_path);
            if (!isCurrentGeneration(key, gen)) {
              if (!sharedCssRefs.has(dep.id) || sharedCssRefs.get(dep.id).size === 0) {
                if (typeof document !== "undefined" && document.head) {
                  const orphan = document.head.querySelector(`link[data-nerv-shared-css="${dep.id}"]`);
                  if (orphan) orphan.remove();
                }
              }
              return { skipped: true, reason: "unloaded" };
            }
            retainSharedCss(dep.id, key);
          }
        }
        const tasks = [];
        if (needsCss) tasks.push(loadCssOnce(key, spec.css_path, gen));
        if (needsI18n) tasks.push(loadI18nOnce(key, spec.i18n_path, targetLang, gen));
        if (needsJs) tasks.push(loadJsOnce(key, spec.bundle_path, gen));
        await Promise.all(tasks);
        if (!isCurrentGeneration(key, gen)) {
          releaseSharedCssForFeature(key);
          return { skipped: true, reason: "unloaded" };
        }
        const cur = loadedFeatures.get(key) || { cssLoaded: false, cssDepIds: new Set(), jsLoaded: false, i18nLang: "", cleanups: new Set() };
        if (spec.css_path) cur.cssLoaded = true;
        if (!cur.cssDepIds) cur.cssDepIds = new Set();
        for (const dep of cssDeps) cur.cssDepIds.add(dep.id);
        if (spec.bundle_path) cur.jsLoaded = true;
        if (spec.i18n_path) cur.i18nLang = targetLang;
        loadedFeatures.set(key, cur);
        metrics.loads++;
        return { loaded: true, deduped: false };
      })().finally(() => {
        if (inFlight.get(flightKey) === run) inFlight.delete(flightKey);
      });

      inFlight.set(flightKey, run);
      return run;
    }

    function registerCleanup(id, fn) {
      const key = String(id || "").trim();
      if (!key || typeof fn !== "function") return () => {};
      const cur = loadedFeatures.get(key) || { cssLoaded: false, jsLoaded: false, i18nLang: "", cleanups: new Set() };
      cur.cleanups.add(fn);
      loadedFeatures.set(key, cur);
      return () => cur.cleanups.delete(fn);
    }

    function unloadFeaturePackage(id) {
      const key = String(id || "").trim();
      if (!key) return false;
      generations.set(key, getGeneration(key) + 1);
      let cleaned = false;
      if (typeof document !== "undefined" && document.head) {
        const cssEls = document.head.querySelectorAll
          ? document.head.querySelectorAll(`link[data-nerv-pkg-css="${key}"]`)
          : [];
        if (cssEls.length > 0) {
          for (const cssEl of cssEls) cssEl.remove();
          cleaned = true;
        } else {
          const cssEl = document.head.querySelector(`link[data-nerv-pkg-css="${key}"]`);
          if (cssEl) { cssEl.remove(); cleaned = true; }
        }
      }
      if (releaseSharedCssForFeature(key)) {
        cleaned = true;
      }
      const st = loadedFeatures.get(key);
      if (st) {
        for (const fn of st.cleanups) {
          try { fn(); } catch (_) { /* isolate cleanup errors */ }
        }
        st.cleanups.clear();
        loadedFeatures.delete(key);
        cleaned = true;
      }
      for (const k of [...inFlight.keys()]) {
        if (k.startsWith(`pkg:${key}:`) || k.startsWith(`css:${key}:`) || k.startsWith(`js:${key}:`) || k.startsWith(`i18n:${key}:`)) {
          inFlight.delete(k);
          cleaned = true;
        }
      }
      if (cleaned) metrics.unloads++;
      return cleaned;
    }

    async function reloadLoadedFeatureI18n(nextLang) {
      const targetLang = String(nextLang || "ko");
      const tasks = [];
      for (const [id] of loadedFeatures.entries()) {
        if (!canLoadFeature(id).ok) continue;
        const spec = typeof NervExtensionRegistry !== "undefined" ? NervExtensionRegistry.getPackageSpec(id) : null;
        if (spec && spec.i18n_path) {
          tasks.push(loadI18nOnce(id, spec.i18n_path, targetLang, getGeneration(id)).catch(() => null));
        }
      }
      await Promise.all(tasks);
    }

    function getMetrics() {
      const sharedRefs = {};
      for (const [sid, refs] of sharedCssRefs.entries()) {
        sharedRefs[sid] = [...refs].sort();
      }
      return {
        ...metrics,
        loadedIds: [...loadedFeatures.keys()].sort(),
        sharedLoadedIds: [...sharedCssRefs.keys()].sort(),
        sharedRefs,
        inFlightCount: inFlight.size
      };
    }

    if (typeof NervExtensionRegistry !== "undefined" && typeof NervExtensionRegistry.subscribe === "function") {
      NervExtensionRegistry.subscribe(ev => {
        if (!ev) return;
        if (ev.type === "unregister" || (ev.type === "toggle" && ev.enabled === false)) {
          unloadFeaturePackage(ev.id);
        } else if (ev.type === "manifest" && Array.isArray(ev.disabled)) {
          for (const id of ev.disabled) unloadFeaturePackage(id);
        }
      });
    }

    return Object.freeze({
      validateSameOriginPath,
      canLoadFeature,
      ensureFeaturePackage,
      registerCleanup,
      unloadFeaturePackage,
      reloadLoadedFeatureI18n,
      getMetrics
    });
  })();
  if (typeof globalThis !== "undefined") globalThis.NervPackageLoader = NervPackageLoader;
  if (typeof window !== "undefined") window.NervPackageLoader = NervPackageLoader;
