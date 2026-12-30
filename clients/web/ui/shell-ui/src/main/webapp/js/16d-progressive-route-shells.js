  // CASE-NERV-1376: Multi-region shell-first progressive rendering with isolated per-region
  // loading skeletons, independent partial updates, and individual retry for /releases, /companions, /inbox.
  function createProgressiveRouteController(viewEl, menuId, scope, reqOpts, isStale) {
    const ROUTE_REGIONS = {
      releases: [
        {
          id: "releases-list",
          eyebrow: "RELEASE PIPELINE",
          titleKey: "menu.releases",
          titleFallback: "Releases & Deployments",
          buildPath: (sc) => projectionURL("releases", "", sc, "&async=1"),
          renderBody: (body, root) => {
            const raw = body?.releases;
            const list = Array.isArray(raw) ? raw : (raw && typeof raw === "object" ? Object.values(raw) : []);
            if (!list.length) {
              const p = document.createElement("p");
              p.className = "dash-empty-state";
              p.textContent = t("dashboard.empty", "No items");
              root.append(p);
              return;
            }
            const ul = document.createElement("div");
            ul.className = "prog-region-list";
            for (const item of list.slice(0, 12)) {
              const rel = item?.release || item || {};
              const rid = String(rel.release_id || rel.id || "");
              const label = [rel.version || rid, rel.state].filter(Boolean).join(" · ");
              const a = document.createElement("a");
              a.className = "dash-row prog-region-item";
              a.dataset.progItemId = rid;
              a.href = typeof buildAppURL === "function" ? buildAppURL("/releases/" + encodeURIComponent(rid)) : ("/releases/" + encodeURIComponent(rid));
              a.textContent = label || rid;
              a.onclick = (e) => {
                if (e.button || e.ctrlKey || e.metaKey || e.shiftKey || e.altKey) return;
                e.preventDefault();
                if (typeof go === "function") go("/releases/" + encodeURIComponent(rid));
              };
              ul.append(a);
            }
            root.append(ul);
          }
        },
        {
          id: "releases-dependencies",
          eyebrow: "DEPENDENCY CONTEXT",
          titleKey: "dashboard.flow",
          titleFallback: "Included Case Status",
          buildPath: (sc) => projectionURL("cases", "", sc, "&dashboard=1"),
          renderBody: (body, root) => {
            const list = Array.isArray(body?.cases) ? body.cases : [];
            if (!list.length) {
              const p = document.createElement("p");
              p.className = "dash-empty-state";
              p.textContent = t("dashboard.empty", "No items");
              root.append(p);
              return;
            }
            const ul = document.createElement("div");
            ul.className = "prog-region-list";
            for (const c of list.slice(0, 8)) {
              const cid = String(c.case_id || c.id || "");
              const a = document.createElement("a");
              a.className = "dash-row prog-region-item";
              a.dataset.progItemId = cid;
              a.href = typeof buildAppURL === "function" ? buildAppURL("/work/cases/" + encodeURIComponent(cid)) : ("/work/cases/" + encodeURIComponent(cid));
              a.textContent = [cid, c.goal || c.title || ""].filter(Boolean).join(" · ");
              a.onclick = (e) => {
                if (e.button || e.ctrlKey || e.metaKey || e.shiftKey || e.altKey) return;
                e.preventDefault();
                if (typeof go === "function") go("/work/cases/" + encodeURIComponent(cid));
              };
              ul.append(a);
            }
            root.append(ul);
          }
        }
      ],
      seats: [
        {
          id: "companions-list",
          eyebrow: "COMPANIONS",
          titleKey: "menu.seats",
          titleFallback: "Companions",
          buildPath: (sc) => projectionURL("seats", "", sc, ""),
          renderBody: (body, root) => {
            const raw = body?.seats;
            const list = Array.isArray(raw) ? raw : (raw && typeof raw === "object" ? Object.values(raw) : []);
            if (!list.length) {
              const p = document.createElement("p");
              p.className = "dash-empty-state";
              p.textContent = t("dashboard.empty", "No items");
              root.append(p);
              return;
            }
            const ul = document.createElement("div");
            ul.className = "prog-region-list";
            for (const s of list.slice(0, 12)) {
              const sid = String(s.seat_id || s.id || "");
              const a = document.createElement("a");
              a.className = "dash-row prog-region-item";
              a.dataset.progItemId = sid;
              a.href = typeof buildAppURL === "function" ? buildAppURL("/companions/" + encodeURIComponent(sid)) : ("/companions/" + encodeURIComponent(sid));
              a.textContent = [s.display_name || sid, s.delegate || ""].filter(Boolean).join(" · ");
              a.onclick = (e) => {
                if (e.button || e.ctrlKey || e.metaKey || e.shiftKey || e.altKey) return;
                e.preventDefault();
                if (typeof go === "function") go("/companions/" + encodeURIComponent(sid));
              };
              ul.append(a);
            }
            root.append(ul);
          }
        },
        {
          id: "companions-workloads",
          eyebrow: "COMPANION WORKLOADS",
          titleKey: "agents.workloadTitle",
          titleFallback: "Companion Workload",
          buildPath: (sc) => projectionURL("agents", "", sc, ""),
          renderBody: (body, root) => {
            const list = Array.isArray(body?.companion_workloads) ? body.companion_workloads : [];
            if (!list.length) {
              const p = document.createElement("p");
              p.className = "dash-empty-state";
              p.textContent = t("dashboard.empty", "No items");
              root.append(p);
              return;
            }
            const ul = document.createElement("div");
            ul.className = "prog-region-list";
            for (const wl of list.slice(0, 12)) {
              const sid = String(wl.seat_id || "");
              const row = document.createElement("div");
              row.className = "dash-row prog-region-item";
              row.dataset.progItemId = "wl:" + sid;
              row.textContent = [wl.display_name || sid, wl.status || "idle"].filter(Boolean).join(" · ");
              ul.append(row);
            }
            root.append(ul);
          }
        }
      ],
      inbox: [
        {
          id: "inbox-decisions",
          eyebrow: "ACTION REQUIRED",
          titleKey: "menu.inbox",
          titleFallback: "Decision Inbox",
          load: () => loadInboxSnapshot(),
          renderBody: (body, root) => {
            const list = Array.isArray(body?.items) ? body.items : (Array.isArray(body?.pending) ? body.pending : []);
            if (!list.length) {
              const p = document.createElement("p");
              p.className = "dash-empty-state";
              p.textContent = t("dashboard.clear", "All clear");
              root.append(p);
              return;
            }
            const ul = document.createElement("div");
            ul.className = "prog-region-list";
            for (const item of list.slice(0, 12)) {
              const did = String(item.decision_id || item.id || "");
              const cid = String(item.case_id || "");
              const a = document.createElement("a");
              a.className = "dash-row prog-region-item";
              a.dataset.progItemId = did;
              const target = cid ? ("/work/cases/" + encodeURIComponent(cid)) : "/inbox";
              a.href = typeof buildAppURL === "function" ? buildAppURL(target) : target;
              a.textContent = [did, item.headline || item.title || ""].filter(Boolean).join(" · ");
              a.onclick = (e) => {
                if (e.button || e.ctrlKey || e.metaKey || e.shiftKey || e.altKey) return;
                e.preventDefault();
                if (typeof go === "function") go(target);
              };
              ul.append(a);
            }
            root.append(ul);
          }
        },
        {
          id: "inbox-cases",
          eyebrow: "RELATED CASES",
          titleKey: "dashboard.flow",
          titleFallback: "Related Cases",
          buildPath: (sc) => projectionURL("cases", "", sc, "&dashboard=1"),
          renderBody: (body, root) => {
            const list = Array.isArray(body?.cases) ? body.cases : [];
            if (!list.length) {
              const p = document.createElement("p");
              p.className = "dash-empty-state";
              p.textContent = t("dashboard.empty", "No items");
              root.append(p);
              return;
            }
            const ul = document.createElement("div");
            ul.className = "prog-region-list";
            for (const c of list.slice(0, 8)) {
              const cid = String(c.case_id || c.id || "");
              const a = document.createElement("a");
              a.className = "dash-row prog-region-item";
              a.dataset.progItemId = cid;
              a.href = typeof buildAppURL === "function" ? buildAppURL("/work/cases/" + encodeURIComponent(cid)) : ("/work/cases/" + encodeURIComponent(cid));
              a.textContent = [cid, c.goal || c.title || ""].filter(Boolean).join(" · ");
              a.onclick = (e) => {
                if (e.button || e.ctrlKey || e.metaKey || e.shiftKey || e.altKey) return;
                e.preventDefault();
                if (typeof go === "function") go("/work/cases/" + encodeURIComponent(cid));
              };
              ul.append(a);
            }
            root.append(ul);
          }
        }
      ]
    };

    const specs = ROUTE_REGIONS[menuId];
    if (!specs || !viewEl) return null;

    const shell = document.createElement("div");
    shell.className = "dash-grid prog-route-shell";
    shell.setAttribute("data-progressive-shell", menuId);
    shell.setAttribute("data-skeleton-screen", menuId);

    const regionEls = new Map();
    const regionResults = new Map();
    const regionErrors = new Map();

    const renderRegionSkeleton = (bodyEl) => {
      bodyEl.replaceChildren();
      const sk = document.createElement("div");
      sk.className = "dash-section-skeleton";
      sk.setAttribute("aria-busy", "true");
      sk.setAttribute("role", "status");
      for (let i = 0; i < 3; i++) {
        const r = document.createElement("div");
        r.className = "dash-skeleton-row";
        sk.append(r);
      }
      bodyEl.append(sk);
    };

    const loadRegion = async (spec, isManualRetry = false) => {
      const refs = regionEls.get(spec.id);
      if (!refs || (!isManualRetry && isStale()) || !shell.isConnected) return null;
      refs.sec.dataset.dashLoading = "true";
      refs.sec.setAttribute("aria-busy", "true");
      refs.sec.removeAttribute("data-region-error");
      renderRegionSkeleton(refs.body);
      try {
        const data = spec.load ? await spec.load()
          : await request(spec.buildPath(scope), isManualRetry ? {} : reqOpts);
        if ((!isManualRetry && isStale()) || !shell.isConnected) return null;
        regionResults.set(spec.id, data);
        regionErrors.delete(spec.id);
        refs.sec.dataset.dashLoading = "false";
        refs.sec.setAttribute("aria-busy", "false");
        refs.sec.dataset.regionState = "ready";
        const renderContent = () => {
          refs.body.replaceChildren();
          spec.renderBody(data, refs.body);
        };
        if (typeof NervSectionMotion !== "undefined" && typeof NervSectionMotion.animateHeightChange === "function") {
          NervSectionMotion.animateHeightChange(refs.sec, renderContent);
        } else {
          renderContent();
        }
        return data;
      } catch (err) {
        if (err?.status === 401 || err?.name === "AbortError" || isStale()) return null;
        regionErrors.set(spec.id, err);
        refs.sec.dataset.dashLoading = "false";
        refs.sec.setAttribute("aria-busy", "false");
        refs.sec.dataset.regionState = "error";
        refs.sec.dataset.regionError = spec.id;
        refs.body.replaceChildren();
        const errBox = document.createElement("div");
        errBox.className = "dash-error-state";
        errBox.setAttribute("role", "alert");
        const msg = document.createElement("p");
        msg.className = "dash-alert";
        msg.textContent = t("dashboard.unavailable", "Unavailable");
        const retryBtn = document.createElement("md-outlined-button");
        retryBtn.type = "button";
        retryBtn.className = "dash-inline-retry";
        retryBtn.textContent = t("dashboard.retry", "Retry");
        retryBtn.setAttribute("data-region-retry", spec.id);
        retryBtn.onclick = () => { loadRegion(spec, true); };
        errBox.append(msg, retryBtn);
        refs.body.append(errBox);
        return null;
      }
    };

    for (const spec of specs) {
      const sec = document.createElement("section");
      sec.className = "dash-box prog-region-box";
      sec.setAttribute("data-shell-region", spec.id);
      sec.setAttribute("data-dash-loading", "true");
      sec.setAttribute("aria-busy", "true");
      const eb = document.createElement("p");
      eb.className = "eyebrow";
      eb.textContent = spec.eyebrow;
      const h2 = document.createElement("h2");
      h2.textContent = t(spec.titleKey, spec.titleFallback);
      const bodyEl = document.createElement("div");
      bodyEl.className = "prog-region-body";
      sec.append(eb, h2, bodyEl);
      shell.append(sec);
      regionEls.set(spec.id, { sec, body: bodyEl });
    }

    viewEl.replaceChildren(shell);
    viewEl.dataset.screen = menuId;

    const promises = specs.map(spec => loadRegion(spec));
    const settled = Promise.all(promises).then(() => ({
      primaryBody: regionResults.get(specs[0].id) || null,
      hasErrors: regionErrors.size > 0
    }));

    return {
      shell,
      settled,
      hasErrors: () => regionErrors.size > 0,
      primaryBody: () => regionResults.get(specs[0].id) || null
    };
  }
