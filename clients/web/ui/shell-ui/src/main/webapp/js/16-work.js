  // Preserve legacy links at the UI boundary. API paths retain their own namespace.
  function canonicalWorkPath(path) {
    if (!/^\/(cases|routines|companions|seats)(?:[/?#]|$)/.test(path)) return path;
    const u = new URL(path, location.origin);
    const p = u.searchParams;
    if (/^\/cases(?:\/|$)/.test(u.pathname)) {
      u.pathname = "/work" + u.pathname;
      if (u.pathname === "/work/cases/new") {
        u.pathname = "/work/cases";
        p.set("create", "1");
      }
    } else if (/^\/routines(?:\/|$)/.test(u.pathname)) {
      const run = p.get("run");
      if (run) {
        u.pathname = "/work/runs/" + encodeURIComponent(run);
        p.delete("run");
      } else if (/^\/routines\/?$/.test(u.pathname)) {
        u.pathname = "/work/runs";
        p.set("type", "routine");
      } else {
        u.pathname = "/work" + u.pathname;
      }
    } else if (p.get("tab") === "routines") {
      p.set("tab", "work");
      p.set("view", "routines");
    }
    return u.pathname + u.search + u.hash;
  }

  function workRoute(menu, path, detail) {
    const query = new URLSearchParams(location.search);
    if (menu === "seats" && detail && query.get("tab")?.toLowerCase() === "work") {
      return {owner: detail, tab: query.get("view") || "", id: ""};
    }
    if (menu !== "cases") return null;
    const [, , tab = "", id = ""] = path.split("/");
    return {owner: "", tab, id: safeDecodeURIComponent(id)};
  }

  // Only the combined list can be useful with one projection unavailable.
  // CASE-NERV-1376: Progressive rendering — emits shell-first and per-projection partial snapshots via onProgress.
  async function loadScreenWithWork(bodyRequest, work, scope, opts, onProgress) {
    const workPromise = work && loadWork(work, scope, opts);
    const sources = [bodyRequest, workPromise];
    const canStream = typeof onProgress === "function" && Boolean(work) && !work.owner && !work.id;
    if (canStream) {
      const pending = new Set(["cases"]);
      if (workPromise && work.tab !== "cases") pending.add("work");
      let curBody = { cases: [], seats: {} };
      let curWork = { history: { _progressivePending: Array.from(pending) } };
      const isAborted = () => Boolean(opts?.signal?.aborted);
      const emit = () => {
        if (isAborted()) return;
        const pList = Array.from(pending);
        const hist = curWork && curWork.history ? { ...curWork.history } : {};
        if (pList.length > 0) hist._progressivePending = pList;
        else delete hist._progressivePending;
        try { onProgress(curBody, { ...(curWork || {}), history: hist }, pList); } catch (_) {}
      };
      // Mount /work shell immediately before either projection settles
      emit();
      bodyRequest.then(val => {
        curBody = val || {};
        pending.delete("cases");
        emit();
      }, () => {
        pending.delete("cases");
        emit();
      });
      if (workPromise && work.tab !== "cases") {
        workPromise.then(val => {
          curWork = val || {};
          pending.delete("work");
          emit();
        }, () => {
          pending.delete("work");
          emit();
        });
      }
    }
    if (!work || work.owner || work.tab || work.id) return Promise.all(sources);
    const [body, combined] = await Promise.all(sources.map(source => source.then(value => ({value}), error => {
      if (!opts.signal?.aborted && (error.status >= 500 || error instanceof TypeError)) return {error};
      throw error;
    })));
    if (body.error && combined.error) throw body.error;
    if (combined.error) return [body.value, {history: {partial: "workUnavailable"}}];
    if (body.error) return [{}, {history: {...combined.value.history, partial: "casesUnavailable"}}];
    return [body.value, combined.value];
  }

  function workListMode(tab, params) {
    if (tab === "runs") return "timeline";
    if (!tab && params && params.get("mode") === "timeline") return "timeline";
    return "by_work";
  }

  // Fetch the same zone/workspace projections as the native screens. The router
  // owns cancellation and commits these together, including on live refresh.
  async function loadWork({owner, tab, id}, scope, opts) {
    if (!owner && tab === "cases") return {};
    const p = new URLSearchParams(location.search);
    const isTimeline = !id && workListMode(tab, p) === "timeline";
    const isRoutineDetail = tab === "routines" && Boolean(id);
    const wantsRuns = tab === "runs" || isTimeline || isRoutineDetail;
    const params = new URLSearchParams(scope);
    params.set("range", p.get("range") || "all");
    if (owner) params.set("seat_id", owner);
    if (tab === "routines" && id) params.set("routine_id", id);
    if (wantsRuns && !id) {
      for (const key of ["seat_id", "routine_id", "cursor", "q", "status"]) {
        if (p.get(key) && p.get(key) !== "all" && !params.has(key)) params.set(key, p.get(key));
      }
    }
    const query = new URLSearchParams(params);
    if (p.get("include_archived") === "1") query.set("include_archived", "1");
    if (!wantsRuns) query.set("history", "0");
    else if (id) {
      query.set("run_id", id);
      for (const key of ["case_id", "routine_id"]) if (p.get(key)) query.set(key, p.get(key));
    }
    else for (const key of ["case_id", "type"]) {
      if (p.get(key) && p.get(key) !== "all") query.set(key, p.get(key));
    }
    try {
      const history = await request("/api/work?" + query, opts);
      if (isRoutineDetail && (!Array.isArray(history?.runs) || history.runs.length === 0)) {
        try {
          const detailRuns = await request("/api/routines/runs?" + params, opts);
          if (detailRuns && Array.isArray(detailRuns.runs)) {
            return {history: {...history, runs: detailRuns.runs, runs_total: detailRuns.total}};
          }
        } catch (_) { /* keep primary history */ }
      }
      return {history};
    } catch (err) {
      // Older servers and the static demo expose only the legacy projections.
      if (err.status !== 404) throw err;
    }
    const [cases, history, selected] = await Promise.all([
      owner ? request("/api/cases" + scope, opts) : null,
      request("/api/routines/runs?" + params, opts),
      tab === "runs" && /^RRUN-/i.test(id)
        ? request("/api/routines/runs/" + encodeURIComponent(id) + scope, opts) : null
    ]);
    return {cases, history, selected: selected?.run};
  }

  // Use the same case labels as Cases.stateLabel in the combined list and filters.
  const workStatusKeys = new Map(Object.entries({
    triage: "cases.s052", investigating: "cases.s053", at_risk: "cases.s054",
    coordinating: "cases.s055", pact_drafted: "cases.s056", crest_review: "cases.s057",
    blocked_on_decision: "cases.s058", cell_running: "cases.s059", gate_checking: "cases.s060",
    integrating: "cases.s047", verified: "cases.s061", closed: "cases.s062",
    failed: "cases.s019", interrupted: "cases.s068", idle: "cases.s016", completed: "work.completed"
  }));
  function workStatusLabel(status) {
    const key = workStatusKeys.get(status);
    return key ? t(key, status) : routineStatusMeta(status).label;
  }

  function workStatusTone(status) {
    const s = String(status || "").toLowerCase();
    if (["failed", "interrupted", "at_risk", "blocked", "error"].includes(s)) return "error";
    if (["blocked_on_decision", "crest_review", "paused", "incomplete", "triage"].includes(s)) return "warning";
    if (["cell_running", "running", "investigating", "coordinating", "gate_checking", "integrating", "pact_drafted"].includes(s)) return "active";
    if (["verified", "completed", "closed", "ok", "succeeded"].includes(s)) return "success";
    return "neutral";
  }

  function workStatusBuckets(rows) {
    const order = ["active", "warning", "error", "success", "neutral"];
    const groups = new Map(order.map(tone => [tone, {tone, count: 0, statusCounts: new Map()}]));
    for (const row of rows || []) {
      const tone = workStatusTone(row?.status);
      const bucket = groups.get(tone) || groups.get("neutral");
      bucket.count++;
      if (row?.status) bucket.statusCounts.set(row.status, (bucket.statusCounts.get(row.status) || 0) + 1);
    }
    const out = [];
    for (const tone of order) {
      const b = groups.get(tone);
      if (!b.count) continue;
      let primaryStatus = "";
      let best = 0;
      for (const [st, cnt] of b.statusCounts) {
        if (cnt > best) { best = cnt; primaryStatus = st; }
      }
      out.push({tone, count: b.count, primaryStatus, statuses: Array.from(b.statusCounts.keys())});
    }
    return out;
  }

  function workOwnerWorkloads(rows) {
    const map = new Map();
    for (const row of rows || []) {
      const seat = row?.seat;
      if (!seat) continue;
      if (!map.has(seat)) {
        map.set(seat, {
          seat, cases: 0, routines: 0, total: 0,
          tones: { active: 0, warning: 0, error: 0, success: 0, neutral: 0 }
        });
      }
      const entry = map.get(seat);
      if (row.type === "routine") entry.routines++;
      else entry.cases++;
      const tone = workStatusTone(row?.status);
      entry.tones[tone] = (entry.tones[tone] || 0) + 1;
      entry.total++;
    }
    const list = Array.from(map.values());
    if (typeof CompanionOrderStore !== "undefined") {
      const z = typeof zone !== "undefined" ? zone : "secure";
      const ws = typeof workspaceID !== "undefined" ? workspaceID : "";
      CompanionOrderStore.load(z, ws).catch(() => {});
      const saved = CompanionOrderStore.getScope(z, ws)?.seat_ids || [];
      if (saved.length > 0) {
        const rank = new Map();
        for (let i = 0; i < saved.length; i++) {
          const sid = saved[i];
          if (sid && !rank.has(sid)) rank.set(sid, i);
        }
        return list.sort((a, b) => {
          const ra = rank.has(a.seat) ? rank.get(a.seat) : Number.MAX_SAFE_INTEGER;
          const rb = rank.has(b.seat) ? rank.get(b.seat) : Number.MAX_SAFE_INTEGER;
          if (ra !== rb) return ra - rb;
          return b.total - a.total || a.seat.localeCompare(b.seat);
        });
      }
    }
    return list.sort((a, b) => b.total - a.total || a.seat.localeCompare(b.seat));
  }

  function workRoutineSparkline(routine, runsCollection) {
    const r = routine || {};
    const id = r.id;
    const matched = [];
    if (Array.isArray(r.recent_runs)) {
      for (const item of r.recent_runs) matched.push(item);
    }
    if (runsCollection && id) {
      const iter = typeof runsCollection.values === "function" ? runsCollection.values() : runsCollection;
      for (const run of iter) {
        if (run && run.routine_id === id && !matched.some(m => m.run_id && m.run_id === run.run_id)) {
          matched.push(run);
        }
      }
    }
    matched.sort((a, b) => String(a.started_at || a.finished_at || a.created_at || "").localeCompare(String(b.started_at || b.finished_at || b.created_at || "")));
    const recent = matched.slice(-8);
    let dots = recent.map(item => ({
      id: item.run_id || "",
      status: item.status || "idle",
      tone: workStatusTone(item.status),
      at: item.started_at || item.finished_at || item.created_at || ""
    }));
    if (!dots.length) {
      const fallbackStatus = r.enabled === false || r.auto_paused ? "paused" : (r.last_status || "idle");
      dots = [{id: r.last_run_id || "", status: fallbackStatus, tone: workStatusTone(fallbackStatus), at: r.last_run_at || ""}];
    }
    const ok = recent.filter(item => workStatusTone(item.status) === "success").length;
    const fail = recent.filter(item => workStatusTone(item.status) === "error").length;
    const total = recent.length;
    return {dots, ok, fail, total, rate: total ? Math.round((ok / total) * 100) : null};
  }

  function workRunErrorPreview(run, status) {
    const r = run || {};
    const tone = workStatusTone(status || r.status);
    const candidates = [r.error, r.runtime_error, r.last_error, tone === "error" ? r.headline : "", tone === "error" ? r.summary : ""];
    for (const raw of candidates) {
      const cleaned = String(raw || "").replace(/\s+/g, " ").trim();
      if (cleaned) return cleaned;
    }
    return "";
  }

  function workRunSummary(rows) {
    let ok = 0, fail = 0, interrupted = 0, running = 0, maxDurationMs = 0;
    for (const row of rows || []) {
      const st = String(row?.status || "").toLowerCase();
      const tone = workStatusTone(st);
      if (st === "interrupted" || st === "incomplete" || tone === "warning") interrupted++;
      else if (tone === "error") fail++;
      else if (tone === "active") running++;
      else if (tone === "success") ok++;
      const dur = Number(row?.data?.duration_ms || 0);
      if (Number.isFinite(dur) && dur > maxDurationMs) maxDurationMs = dur;
    }
    return {ok, fail, interrupted, running, total: ok + fail + interrupted + running, maxDurationMs};
  }

  function workRowCreatedAt(row) {
    const raw = row?.data?.created_at || row?.created_at || "";
    return typeof raw === "string" ? raw : "";
  }

  function canSortWorkByCreatedAt(rows) {
    return Array.isArray(rows) && rows.length > 1 && rows.every(r => Number.isFinite(Date.parse(workRowCreatedAt(r))));
  }

  function formatWorkDate(value) {
    if (!value) return "";
    const ms = Date.parse(value);
    if (!Number.isFinite(ms)) return "";
    try {
      const locale = typeof lang !== "undefined" && lang ? lang : undefined;
      return new Date(ms).toLocaleDateString(locale, {year: "numeric", month: "short", day: "numeric"});
    } catch {
      return String(value).slice(0, 10);
    }
  }

  // IDs are scoped to their source. A case turn and an RRUN can share a legacy ID.
  function workRunKey(run) {
    return JSON.stringify([run.case_id, run.routine_id, run.run_id]);
  }

  function workRows(cases, history) {
    const rows = [];
    const runs = new Map();
    if (history.items) {
      const definitions = new Map((history.routines || []).map(r => [r.id, r]));
      const byCase = new Map(cases.map(c => [c.case_id, c]));
      for (const item of history.items) {
        const data = item.type === "case" ? byCase.get(item.id) : definitions.get(item.id);
        rows.push({...item, seat: item.seat_id, archived: item.archived || data?.archived, data: data || item});
      }
      for (const run of history.runs || []) runs.set(workRunKey(run), run);
      return {rows, runs};
    }
    for (const c of cases) {
      rows.push({type: "case", id: c.case_id, title: c.goal, seat: c.assigned_seat, status: c.state, archived: c.archived, data: c});
      for (const r of [...(c.active_runs || []), ...(c.recent_outputs || [])]) {
        const id = r.run_id || r.output_id;
        if (!id) continue;
        const run = {...r, run_id: id, case_id: r.case_id || c.case_id, title: r.headline || c.goal,
          seat_id: r.seat_id, status: r.status || "running"};
        runs.set(workRunKey(run), run);
      }
    }
    for (const r of history.routines || []) {
      rows.push({type: "routine", id: r.id, title: r.title, seat: r.seat_id,
        status: r.enabled === false ? "paused" : r.last_status || "idle", data: r});
    }
    for (const r of history.runs || []) runs.set(workRunKey(r), r);
    return {rows, runs};
  }

  const workListReturnState = new Map();
  const workTabCountsCache = new Map();
  const workExpandedByScope = new Map();
  const workItemRunsState = new Map();
  const workInlinePanelUpdaters = new Map();
  const workModeScrollState = new Map();
  let workItemRunsReqSeq = 0;
  let workActiveScopeKey = "";
  let workLastListOrigin = null;
  let workPendingFocus = null;

  function workExpandedStorageKey(scopeKey) {
    return "nerv.work.expanded:" + scopeKey;
  }
  function getWorkExpandedSet(scopeKey) {
    let set = workExpandedByScope.get(scopeKey);
    if (!set) {
      set = new Set();
      try {
        if (typeof sessionStorage !== "undefined") {
          const raw = sessionStorage.getItem(workExpandedStorageKey(scopeKey));
          if (raw) {
            const parsed = JSON.parse(raw);
            if (Array.isArray(parsed)) {
              for (const k of parsed) if (typeof k === "string" && k) set.add(k);
            }
          }
        }
      } catch { /* ignore */ }
      workExpandedByScope.set(scopeKey, set);
    }
    return set;
  }
  function persistWorkExpandedSet(scopeKey, set) {
    try {
      if (typeof sessionStorage !== "undefined") {
        sessionStorage.setItem(workExpandedStorageKey(scopeKey), JSON.stringify(Array.from(set)));
      }
    } catch { /* ignore */ }
  }
  function workItemRunsCacheKey(scopeKey, itemKey) {
    return scopeKey + "::" + itemKey;
  }
  function formatWorkRunTimestamp(value) {
    if (!value) return "";
    const ms = Date.parse(value);
    if (!Number.isFinite(ms)) return String(value);
    try {
      const locale = typeof lang !== "undefined" && lang ? lang : undefined;
      return new Date(ms).toLocaleString(locale, {month: "short", day: "numeric", hour: "2-digit", minute: "2-digit"});
    } catch {
      return String(value).replace("T", " ").slice(0, 16);
    }
  }
  function workItemBatchSummary(row, fallbackRuns) {
    const r = row?.data || {};
    if (Number.isFinite(row?.run_count) && row.run_count >= 0) {
      return {
        runCount: Number(row.run_count),
        lastRunId: String(row.last_run_id || ""),
        lastRunAt: String(row.last_run_at || ""),
        lastRunStatus: String(row.last_run_status || "")
      };
    }
    const matched = [];
    if (fallbackRuns && typeof fallbackRuns.values === "function") {
      for (const run of fallbackRuns.values()) {
        if (!run) continue;
        if (row.type === "case" && run.case_id === row.id) matched.push(run);
        else if (row.type === "routine" && run.routine_id === row.id) matched.push(run);
      }
    }
    if (!matched.length && row.type === "case") {
      for (const item of [...(r.active_runs || []), ...(r.recent_outputs || [])]) {
        if (item && (item.run_id || item.output_id)) matched.push(item);
      }
    }
    if (!matched.length && row.type === "routine" && Array.isArray(r.recent_runs)) {
      for (const item of r.recent_runs) if (item) matched.push(item);
    }
    if (matched.length) {
      matched.sort((a, b) => String(b.started_at || b.finished_at || b.created_at || "").localeCompare(String(a.started_at || a.finished_at || a.created_at || "")));
      const latest = matched[0];
      return {
        runCount: matched.length,
        lastRunId: String(latest.run_id || latest.output_id || ""),
        lastRunAt: String(latest.started_at || latest.finished_at || latest.created_at || ""),
        lastRunStatus: String(latest.status || "")
      };
    }
    if (row.type === "routine" && r.last_run_id) {
      return {
        runCount: 1,
        lastRunId: String(r.last_run_id || ""),
        lastRunAt: String(r.last_run_at || ""),
        lastRunStatus: String(r.last_status || "")
      };
    }
    return {runCount: 0, lastRunId: "", lastRunAt: "", lastRunStatus: ""};
  }
  async function fetchWorkItemRuns({scopeKey, itemKey, type, id, workspaceId, append = false, onUpdate, fallbackRuns}) {
    const ck = workItemRunsCacheKey(scopeKey, itemKey);
    const notifyUpdate = () => {
      const liveUpdater = workInlinePanelUpdaters.get(ck);
      if (typeof liveUpdater === "function") liveUpdater();
      else if (typeof onUpdate === "function") onUpdate();
    };
    const prev = workItemRunsState.get(ck);
    const seq = ++workItemRunsReqSeq;
    const cursor = append && prev?.nextCursor ? prev.nextCursor : "";
    const nextEntry = append && prev
      ? {...prev, loadingMore: true, error: "", reqSeq: seq}
      : {status: "loading", runs: prev?.runs || [], total: prev?.total || 0, nextCursor: "", loadingMore: false, error: "", reqSeq: seq, scopeKey, itemKey};
    workItemRunsState.set(ck, nextEntry);
    notifyUpdate();

    const qs = new URLSearchParams();
    if (typeof zone !== "undefined" && zone) qs.set("zone", zone);
    if (workspaceId) qs.set("ws", workspaceId);
    qs.set("type", type);
    qs.set("range", "all");
    qs.set("limit", "5");
    if (cursor) qs.set("cursor", cursor);

    try {
      const page = await request("/api/work-items/" + encodeURIComponent(id) + "/runs?" + qs.toString());
      const cur = workItemRunsState.get(ck);
      if (!cur || cur.reqSeq !== seq || workActiveScopeKey !== scopeKey) return;
      const incoming = Array.isArray(page?.runs) ? page.runs : [];
      const merged = append ? [...(cur.runs || [])] : [];
      const seen = new Set(merged.map(workRunKey));
      for (const run of incoming) {
        const rk = workRunKey(run);
        if (!seen.has(rk)) {
          seen.add(rk);
          merged.push(run);
        }
      }
      workItemRunsState.set(ck, {
        status: "loaded",
        runs: merged,
        total: Number.isFinite(page?.total) ? page.total : merged.length,
        nextCursor: String(page?.next_cursor || ""),
        loadingMore: false,
        error: "",
        reqSeq: seq,
        scopeKey,
        itemKey
      });
      notifyUpdate();
    } catch (err) {
      const cur = workItemRunsState.get(ck);
      if (!cur || cur.reqSeq !== seq || workActiveScopeKey !== scopeKey) return;
      if (err && err.status === 404) {
        const local = [];
        if (fallbackRuns && typeof fallbackRuns.values === "function") {
          for (const run of fallbackRuns.values()) {
            if (!run) continue;
            if (type === "case" && run.case_id === id) local.push(run);
            else if (type === "routine" && run.routine_id === id) local.push(run);
          }
        }
        local.sort((a, b) => String(b.started_at || b.finished_at || b.created_at || "").localeCompare(String(a.started_at || a.finished_at || a.created_at || "")));
        const offset = append ? (cur.runs || []).length : 0;
        const slice = local.slice(offset, offset + 5);
        const merged = append ? [...(cur.runs || []), ...slice] : slice;
        workItemRunsState.set(ck, {
          status: "loaded",
          runs: merged,
          total: local.length,
          nextCursor: offset + slice.length < local.length ? String(offset + slice.length) : "",
          loadingMore: false,
          error: "",
          reqSeq: seq,
          scopeKey,
          itemKey
        });
        notifyUpdate();
        return;
      }
      workItemRunsState.set(ck, {
        ...cur,
        status: append && (cur.runs || []).length ? "loaded" : "error",
        loadingMore: false,
        error: String(err?.message || "load_failed"),
        reqSeq: seq
      });
      notifyUpdate();
    }
  }

  function workTabIconSvg(key) {
    const paths = {
      "": "M3 5h18v2H3V5zm0 6h18v2H3v-2zm0 6h18v2H3v-2z",
      cases: "M10 4H4c-1.1 0-2 .9-2 2v12c0 1.1.9 2 2 2h16c1.1 0 2-.9 2-2V8c0-1.1-.9-2-2-2h-8l-2-2z",
      routines: "M7 7h10v3l4-4-4-4v3H5v6h2V7zm10 10H7v-3l-4 4 4 4v-3h12v-6h-2v4z",
      runs: "M13 3a9 9 0 0 0-9 9H1l3.89 3.89.07.14L9 12H6c0-3.87 3.13-7 7-7s7 3.13 7 7-3.13 7-7 7c-1.93 0-3.68-.79-4.94-2.06l-1.42 1.42A8.954 8.954 0 0 0 13 21a9 9 0 0 0 0-18zm-1 5v5l4.28 2.54.72-1.21-3.5-2.08V8H12z"
    };
    const svgNS = "http://www.w3.org/2000/svg";
    const svg = document.createElementNS ? document.createElementNS(svgNS, "svg") : document.createElement("svg");
    svg.setAttribute("class", "work-tab-icon");
    svg.setAttribute("viewBox", "0 0 24 24");
    svg.setAttribute("width", "18");
    svg.setAttribute("height", "18");
    svg.setAttribute("aria-hidden", "true");
    svg.setAttribute("focusable", "false");
    const p = document.createElementNS ? document.createElementNS(svgNS, "path") : document.createElement("path");
    p.setAttribute("fill", "currentColor");
    p.setAttribute("d", paths[key] || paths[""]);
    svg.append(p);
    return svg;
  }

  function workTabCounts(rows, runs, {owner = "", tab = ""} = {}, cacheScope = "default") {
    const prev = workTabCountsCache.get(cacheScope) || {
      all: null, cases: null, routines: null, runs: null,
      alerts: {all: 0, cases: 0, routines: 0, runs: 0}
    };
    const next = {
      all: prev.all, cases: prev.cases, routines: prev.routines, runs: prev.runs,
      alerts: {...prev.alerts}
    };
    const isAlert = status => {
      const tone = workStatusTone(status);
      return tone === "error" || tone === "warning";
    };
    const visibleRows = (rows || []).filter(r => (!owner || r.seat === owner) && (r.type !== "case" || !r.archived));
    const caseRows = visibleRows.filter(r => r.type === "case");
    const routineRows = visibleRows.filter(r => r.type === "routine");
    const runList = runs && typeof runs.values === "function"
      ? Array.from(runs.values()).filter(r => !owner || r.seat_id === owner)
      : [];
    if (!tab) {
      next.all = visibleRows.length;
      next.cases = caseRows.length;
      next.routines = routineRows.length;
      next.alerts.all = visibleRows.filter(r => isAlert(r.status)).length;
      next.alerts.cases = caseRows.filter(r => isAlert(r.status)).length;
      next.alerts.routines = routineRows.filter(r => isAlert(r.status)).length;
      if (runList.length || next.runs === null) {
        next.runs = runList.length;
        next.alerts.runs = runList.filter(r => isAlert(r.status)).length;
      }
    } else if (tab === "cases") {
      next.cases = caseRows.length;
      next.alerts.cases = caseRows.filter(r => isAlert(r.status)).length;
    } else if (tab === "routines") {
      next.routines = routineRows.length;
      next.alerts.routines = routineRows.filter(r => isAlert(r.status)).length;
    } else if (tab === "runs") {
      next.runs = runList.length;
      next.alerts.runs = runList.filter(r => isAlert(r.status)).length;
    }
    workTabCountsCache.set(cacheScope, next);
    return next;
  }

  function workDetailBackTarget(tab, owner, origin = workLastListOrigin) {
    const defaultPath = owner
      ? appPath() + "?tab=work&view=" + (tab || "")
      : "/work" + (tab ? "/" + tab : "");
    if (origin && origin.path && (!owner || origin.owner === owner)) {
      return {path: origin.path, tab: origin.tab, restored: true};
    }
    return {path: defaultPath, tab: tab || "", restored: false};
  }
  function isUserTypingElement(el) {
    if (!el || el === document.body) return false;
    const tag = String(el.tagName || "").toUpperCase();
    return tag === "INPUT" || tag === "TEXTAREA" || tag === "SELECT" ||
      tag === "MD-OUTLINED-TEXT-FIELD" || tag === "MD-FILLED-TEXT-FIELD" || tag === "MD-OUTLINED-SELECT" ||
      Boolean(el.isContentEditable);
  }
  function focusWorkElement(el) {
    if (!el || typeof el.focus !== "function") return false;
    try { el.focus({preventScroll: true}); } catch { el.focus(); }
    return true;
  }
  function saveWorkListReturnState(listUrl, itemKey, scrollY, originTab = "", originOwner = "") {
    if (!listUrl || !itemKey) return;
    workLastListOrigin = {path: String(listUrl), tab: String(originTab || ""), owner: String(originOwner || "")};
    workListReturnState.set(listUrl, {itemKey: String(itemKey), scrollY: Math.max(0, Number(scrollY || 0))});
    if (workListReturnState.size > 40) {
      const oldest = workListReturnState.keys().next().value;
      if (oldest !== undefined) workListReturnState.delete(oldest);
    }
  }
  function scheduleWorkFocus(root, route, listUrl) {
    const pending = workPendingFocus;
    const focusAtRender = document.activeElement;
    const schedule = typeof requestAnimationFrame === "function" ? requestAnimationFrame : fn => fn();
    schedule(() => {
      // A second submission can replace the request before this frame runs.
      if (workPendingFocus !== pending) return;
      // Don't steal focus from a control reached after the new results appeared.
      const active = document.activeElement;
      if (active && active !== document.body && active !== focusAtRender) {
        workPendingFocus = null;
        return;
      }
      applyWorkFocusAfterRender(root, route, listUrl, false);
    });
  }
  function applyWorkFocusAfterRender(root, {owner, tab, id}, listUrl, isLiveRefresh) {
    if (isLiveRefresh) return false;
    const activeEl = typeof document !== "undefined" ? document.activeElement : null;
    if (isUserTypingElement(activeEl) && workPendingFocus?.kind !== "search" && workPendingFocus?.kind !== "history" && workPendingFocus?.kind !== "detail") {
      return false;
    }
    const pending = workPendingFocus;
    if (pending?.kind === "mode" && !id) {
      workPendingFocus = null;
      if (Number.isFinite(pending.restoreScroll) && typeof window !== "undefined" && typeof window.scrollTo === "function") {
        window.scrollTo(0, pending.restoreScroll);
      }
      return focusWorkElement(root?.querySelector?.(`.work-mode-btn[data-work-mode="${pending.mode}"]`));
    }
    if (pending?.kind === "sort" && !id) {
      workPendingFocus = null;
      return focusWorkElement(root?.querySelector?.(".work-sort-btn"));
    }
    if (pending && (pending.kind === "search" || pending.kind === "reset") && !id) {
      workPendingFocus = null;
      if (pending.kind === "reset") {
        const summary = root?.querySelector?.(".work-result-summary");
        if (focusWorkElement(summary)) return true;
      }
      const input = root?.querySelector?.('.work-tools md-outlined-text-field[name="q"], .work-tools input[name="q"]');
      if (focusWorkElement(input)) {
        try { const len = input.value.length; input.setSelectionRange?.(len, len); } catch { /* ignore */ }
        return true;
      }
      return focusWorkElement(root?.querySelector?.(".work-result-summary"));
    }
    if (pending && pending.kind === "detail" && id) {
      workPendingFocus = null;
      const target = root?.querySelector?.(".work-card h2") ||
        (typeof document !== "undefined" ? (document.querySelector('[data-case-detail] h2') || $("heading")) : null);
      if (target) {
        if (!target.hasAttribute?.("tabindex")) target.setAttribute?.("tabindex", "-1");
        return focusWorkElement(target);
      }
      return false;
    }
    if (pending && pending.kind === "history" && !id) {
      workPendingFocus = null;
      const saved = workListReturnState.get(listUrl);
      if (saved) {
        workListReturnState.delete(listUrl);
        if (typeof window !== "undefined" && typeof window.scrollTo === "function") {
          window.scrollTo(0, saved.scrollY);
        }
        const titles = root?.querySelectorAll ? Array.from(root.querySelectorAll("a.work-title")) : [];
        const match = titles.find(a => a.dataset?.workItemKey === saved.itemKey);
        if (match) return focusWorkElement(match);
        const listEl = root?.querySelector?.(".work-list") || root?.querySelector?.(".work-result-summary");
        return focusWorkElement(listEl);
      }
    }
    return false;
  }

  function workVisualSignature(route, params, scoped, filtered, history, manage, canCreate, related, runs, tabCounts) {
    const {owner, tab, id} = route;
    const curLang = typeof lang !== "undefined" ? lang : "";
    const seatOpts = !owner ? Array.from(new Set(scoped.map(r => r.seat).filter(Boolean))) : [];
    const statusOpts = Array.from(new Set(scoped.map(r => r.status).filter(Boolean)));
    if (tab === "cases" && id) {
      const c = scoped.find(row => row.id === id)?.data;
      return JSON.stringify([
        route, curLang, tabCounts,
        c ? [c.assigned_seat || "", c.source_routine_id || "", c.parent_case || ""] : null,
        (related || []).map(x => x.case_id)
      ]);
    }
    if (!owner && tab === "cases" && !id) {
      return JSON.stringify([
        route, curLang, params.toString(), tabCounts,
        history?.partial || "", Boolean(manage), Boolean(canCreate),
        seatOpts, statusOpts, filtered.length, scoped.length
      ]);
    }
    const rowSigs = filtered.map(row => {
      const r = row.data || {};
      const timestamp = r.started_at || r.finished_at || r.created_at || "";
      const duration = r.duration_ms ? formatRoutineDuration(r.duration_ms) : "";
      const spark = !id && row.type === "routine" && tab === "routines"
        ? workRoutineSparkline(r, runs)
        : null;
      return [
        row.type, row.id, row.title, row.seat, row.status, Boolean(row.archived),
        workRowCreatedAt(row), row.run_count ?? "", row.last_run_id || "", row.last_run_at || "", row.last_run_status || "",
        r.source_routine_id || "", r.case_id || "", r.routine_id || "",
        timestamp, duration, r.summary || "", r.error || "",
        r.schedule || "", r.next_run_at || "", r.enabled, r.auto_paused,
        (r.artifacts || []).map(a => a.uri),
        spark ? [spark.ok, spark.fail, spark.total, spark.dots.map(d => d.status)] : null
      ];
    });
    return JSON.stringify([
      route, curLang, params.toString(), tabCounts,
      history?.next_cursor || "", history?.partial || "",
      Boolean(manage), Boolean(canCreate),
      seatOpts, statusOpts,
      (related || []).map(x => x.case_id),
      rowSigs
    ]);
  }

  const workLastKeySets = new WeakMap();

  function reconcileWorkChildList(curList, nextList) {
    if (!curList || !nextList) return;
    const motion = typeof NervSectionMotion !== "undefined" ? NervSectionMotion : null;
    const fromH = typeof curList.getBoundingClientRect === "function" ? curList.getBoundingClientRect().height : 0;
    if (curList.className !== nextList.className) curList.className = nextList.className;
    const nextRole = nextList.getAttribute("role");
    if (nextRole) curList.setAttribute("role", nextRole);
    else curList.removeAttribute("role");
    const nextAria = nextList.getAttribute("aria-label");
    if (nextAria) curList.setAttribute("aria-label", nextAria);
    else curList.removeAttribute("aria-label");

    const curKeyed = new Map();
    const curUnkeyed = [];
    for (const child of Array.from(curList.children)) {
      if (child.classList?.contains("nerv-item-leaving")) continue;
      const key = child.dataset?.workCardKey || (child.classList?.contains("work-table-head") ? "__table_head__" : "");
      if (key) curKeyed.set(key, child);
      else curUnkeyed.push(child);
    }
    const hostRoot = curList.closest?.(".work-view-host") || curList;
    const prevKeySet = curKeyed.size > 0
      ? new Set(curKeyed.keys())
      : (workLastKeySets.get(hostRoot) || new Set());
    const hadPriorKeyed = prevKeySet.size > 0;

    const nextChildren = Array.from(nextList.children);
    const keepSet = new Set();
    const nextKeySet = new Set();
    const newlyAdded = [];
    const desired = [];
    for (const nextChild of nextChildren) {
      const key = nextChild.dataset?.workCardKey || (nextChild.classList?.contains("work-table-head") ? "__table_head__" : "");
      if (key) {
        nextKeySet.add(key);
        if (motion) motion.cancelItemLeave("work::" + key);
      }
      const existing = key ? curKeyed.get(key) : null;
      const existingEntering = Boolean(existing && existing.classList?.contains("nerv-item-entering"));
      const existingCleanHtml = existing
        ? (existingEntering ? existing.outerHTML.replace(/\s*\bnerv-item-entering\b/g, "") : existing.outerHTML)
        : "";
      if (existing && existingCleanHtml === nextChild.outerHTML) {
        keepSet.add(existing);
        desired.push(existing);
      } else {
        if (hadPriorKeyed && key && key !== "__table_head__" && !prevKeySet.has(key)) {
          newlyAdded.push(nextChild);
        } else if (existingEntering) {
          nextChild.classList.add("nerv-item-entering");
        }
        desired.push(nextChild);
      }
    }

    for (const child of Array.from(curList.children)) {
      if (child.classList?.contains("nerv-item-leaving")) continue;
      if (!keepSet.has(child)) {
        const key = child.dataset?.workCardKey || "";
        if (motion && key && !nextKeySet.has(key)) {
          motion.animateItemLeave(child, { key: "work::" + key, durationMs: 200 });
        } else {
          child.remove();
        }
      }
    }
    for (let i = 0; i < desired.length; i++) {
      const node = desired[i];
      const curAt = curList.children[i] || null;
      if (curAt !== node) curList.insertBefore(node, curAt);
    }
    if (nextKeySet.size > 0) workLastKeySets.set(hostRoot, nextKeySet);
    if (motion) {
      for (const added of newlyAdded) motion.animateItemEnter(added);
      const toH = typeof curList.getBoundingClientRect === "function" ? curList.getBoundingClientRect().height : 0;
      if (fromH > 0 && toH > 0) motion.animateHeight(curList, fromH, toH);
    }
  }

  function reconcileWorkDom(host, nextWrap) {
    if (!host || !nextWrap) return;
    const curWrap = host.firstElementChild;
    if (!curWrap || !curWrap.classList?.contains("work-view")) {
      host.replaceChildren(nextWrap);
      return;
    }

    // 1. Reconcile .work-header-shell (tabs + tools) without tearing down unchanged controls
    const curHeader = curWrap.querySelector(":scope > .work-header-shell");
    const nextHeader = nextWrap.querySelector(":scope > .work-header-shell");
    if (curHeader && nextHeader) {
      const nextHeaderChildren = Array.from(nextHeader.children);
      const curByClass = new Map();
      for (const ch of Array.from(curHeader.children)) {
        const key = ch.classList?.contains("work-tabs-shell") ? "tabs"
          : ch.classList?.contains("work-mode-bar") ? "mode-bar"
          : ch.classList?.contains("work-tools") ? "tools" : ch.className;
        curByClass.set(key, ch);
      }
      const keepHeader = new Set();
      const desiredHeader = [];
      for (const nch of nextHeaderChildren) {
        const key = nch.classList?.contains("work-tabs-shell") ? "tabs"
          : nch.classList?.contains("work-mode-bar") ? "mode-bar"
          : nch.classList?.contains("work-tools") ? "tools" : nch.className;
        const existing = curByClass.get(key);
        const sameTabs = key === "tabs" && existing &&
          existing.querySelector?.(".work-tabs")?.outerHTML === nch.querySelector?.(".work-tabs")?.outerHTML;
        const activeTools = key === "tools" && existing && typeof document !== "undefined" &&
          document.activeElement && existing.contains?.(document.activeElement);
        if (sameTabs || activeTools || (existing && existing.outerHTML === nch.outerHTML)) {
          keepHeader.add(existing);
          desiredHeader.push(existing);
        } else {
          desiredHeader.push(nch);
        }
      }
      for (const ch of Array.from(curHeader.children)) {
        if (!keepHeader.has(ch)) ch.remove();
      }
      for (let i = 0; i < desiredHeader.length; i++) {
        const node = desiredHeader[i];
        const curAt = curHeader.children[i] || null;
        if (curAt !== node) curHeader.insertBefore(node, curAt);
      }
    } else if (nextHeader) {
      curWrap.replaceChildren(...Array.from(nextWrap.childNodes));
      return;
    }

    // 2. Reconcile body sections after .work-header-shell
    const sectionKey = el => {
      if (el.classList?.contains("work-header-shell")) return "header";
      if (el.classList?.contains("work-routine-editor-host")) return "routine-editor";
      if (el.classList?.contains("work-list")) return "list";
      if (el.classList?.contains("work-detail-bar")) return "detail-bar";
      if (el.classList?.contains("work-viz-band")) return "viz-band";
      if (el.classList?.contains("work-runs-summary")) return "runs-summary";
      if (el.classList?.contains("work-active-filters")) return "active-filters";
      if (el.classList?.contains("work-result-summary")) return "result-summary";
      if (el.classList?.contains("work-partial")) return "partial";
      if (el.classList?.contains("work-links")) return "links";
      return el.tagName + ":" + (el.className || "");
    };
    const curSections = new Map();
    for (const ch of Array.from(curWrap.children)) {
      const k = sectionKey(ch);
      if (!curSections.has(k)) curSections.set(k, ch);
    }
    const keepSections = new Set();
    const desiredSections = [];
    const motion = typeof NervSectionMotion !== "undefined" ? NervSectionMotion : null;
    const prevWrapH = motion && typeof curWrap.getBoundingClientRect === "function"
      ? curWrap.getBoundingClientRect().height
      : 0;
    let listReconciled = false;
    let nonListMutated = false;
    for (const nch of Array.from(nextWrap.children)) {
      const k = sectionKey(nch);
      if (k === "header" && curHeader) {
        keepSections.add(curHeader);
        desiredSections.push(curHeader);
        continue;
      }
      const existing = curSections.get(k);
      if (k === "routine-editor" && existing && existing.dataset?.editorKey === nch.dataset?.editorKey) {
        keepSections.add(existing);
        desiredSections.push(existing);
      } else if (k === "list" && existing) {
        reconcileWorkChildList(existing, nch);
        listReconciled = true;
        keepSections.add(existing);
        desiredSections.push(existing);
      } else if (existing && existing.outerHTML === nch.outerHTML) {
        keepSections.add(existing);
        desiredSections.push(existing);
      } else {
        nonListMutated = true;
        desiredSections.push(nch);
      }
    }
    for (const ch of Array.from(curWrap.children)) {
      if (!keepSections.has(ch)) {
        nonListMutated = true;
        ch.remove();
      }
    }
    for (let i = 0; i < desiredSections.length; i++) {
      const node = desiredSections[i];
      const curAt = curWrap.children[i] || null;
      if (curAt !== node) curWrap.insertBefore(node, curAt);
    }
    if (motion && nonListMutated && !listReconciled && prevWrapH > 0) {
      const nextWrapH = typeof curWrap.getBoundingClientRect === "function" ? curWrap.getBoundingClientRect().height : 0;
      if (nextWrapH > 0) motion.animateHeight(curWrap, prevWrapH, nextWrapH);
    }
  }

  function workRenderer(route, draw) {
    const {owner, tab, id} = route;
    const params = new URLSearchParams(location.search);
    const nativeCases = !owner && tab === "cases";
    return (source, detail) => {
      const body = JSON.parse(source);
      const data = body.workData || {};
      delete body.workData;
      let parent = $("nerv-view"), panelKey = "work";
      if (owner) {
        draw(JSON.stringify(body), detail);
        parent = $("seat-hub-body");
        if (!Object.values(body.seats || {}).some(s => s?.seat_id === owner) || parent?.dataset.seatHubPanel !== "work") return;
        panelKey = "seat-hub-content/" + owner;
        if (!data.history) {
          renderPanel(parent, panelKey, "loading", root => {
            const status = document.createElement("p");
            status.setAttribute("role", "status");
            status.textContent = t("shell.loading", "Loading…");
            root.append(status);
          });
          return;
        }
      }
      const cases = (owner ? data.cases : body)?.cases || [];
      const history = data.history || {};
      const names = new Map(Object.entries(history.seat_names || {}));
      for (const seat of Object.values(body.seats || {})) {
        if (seat?.display_name?.trim()) names.set(seat.seat_id, seat.display_name.trim());
      }
      const seatName = id => names.get(id)?.trim() || id;
      if (data.history) updateRoutinesPaletteCache(history);
      const {rows, runs} = workRows(cases, history);
      if (data.selected) runs.set(workRunKey(data.selected), data.selected);
      const isTimeline = !id && workListMode(tab, params) === "timeline";
      const isRunView = tab === "runs" || isTimeline;
      const items = isRunView ? Array.from(runs.values(), r => ({
        type: "run", id: r.run_id, title: r.routine_title || r.title, seat: r.seat_id, status: r.status, data: r
      })) : rows;
      if (isRunView && !history.items) items.sort((a,b) => (b.data.started_at || b.data.created_at || "").localeCompare(a.data.started_at || a.data.created_at || ""));
      // The native case board owns its separate archive. Runs retain their history.
      const includeArchived = nativeCases || params.get("include_archived") === "1";
      const scoped = items.filter(r => (includeArchived || r.type !== "case" || !r.archived) && (!owner || r.seat === owner) &&
        (!tab || isRunView || r.type + "s" === tab));
      const q = (params.get("q") || "").trim().toLowerCase();
      const days = {"24h": 1, "7d": 7, "30d": 30}[params.get("range")];
      const matches = (key, val) => !params.get(key) || params.get(key) === "all" || params.get(key) === val;
      const filtered = scoped.filter(r => {
        if (isRunView && history.items) return true;
        if (isRunView && days && Date.parse(r.data.started_at || r.data.created_at) < Date.now() - days * 86400000) return false;
        const type = r.type === "run" ? (r.data.routine_id ? "routine" : "case") : r.type;
        const caseMatch = r.type === "run"
          ? matches("case_id", r.data.case_id)
          : (!params.get("case_id") || params.get("case_id") === "all" || (r.type === "case" && r.id === params.get("case_id")));
        const routineMatch = r.type === "run"
          ? matches("routine_id", r.data.routine_id || r.id)
          : (!params.get("routine_id") || params.get("routine_id") === "all" || (r.type === "routine" && r.id === params.get("routine_id")));
        return matches("status", r.status) && matches("seat_id", r.seat) && matches("type", type) &&
          caseMatch && routineMatch &&
          (!isRunView && !tab ? [r.title, r.id, r.seat, seatName(r.seat)] : [r.id, r.title, r.seat, seatName(r.seat), r.data.summary, r.data.case_id, r.data.routine_id, r.data.error, ...(r.data.artifacts || []).map(a => a.uri)]).join(" ").toLowerCase().includes(q);
      });
      const manage = zone === "secure" && (manager || workspaceRole === "admin");
      const related = id ? cases.filter(c => tab === "routines" ? c.source_routine_id === id : tab === "cases" && c.parent_case === id) : [];
      const currentListUrl = appPath() + location.search;
      const isLiveRefresh = Boolean(typeof workLastRenderRefresh !== "undefined" && workLastRenderRefresh);
      const activeWorkspace = body.workspace_id || (typeof workspaceID !== "undefined" ? workspaceID : "") || "";
      const cacheScope = JSON.stringify([typeof zone !== "undefined" ? zone : "", activeWorkspace, owner || ""]);
      workActiveScopeKey = cacheScope;
      const tabCounts = workTabCounts(rows, runs, route, cacheScope);
      const curLang = typeof lang !== "undefined" ? lang : "";
      // Routine editor handlers capture the workspace even when the rows are identical.
      const shellKey = JSON.stringify(["work-shell", cacheScope, route.tab, route.id, curLang]);
      const host = renderPanel(parent, panelKey, shellKey, root => {
        const div = document.createElement("div");
        div.className = "work-view-host";
        root.append(div);
      });
      const orderSig = typeof CompanionOrderStore !== "undefined" ? JSON.stringify(CompanionOrderStore.getScope(zone, activeWorkspace)?.seat_ids || []) : "";
      const visualSig = workVisualSignature(route, params, scoped, filtered, history, manage, body.can_create_workspace_case, related, runs, tabCounts) + JSON.stringify([...names]) + JSON.stringify(history._progressivePending || null) + orderSig;
      if (host && host.__workVisualSig !== visualSig) {
        const staging = document.createElement("div");
        renderWork(staging, {...route, seatName, seatNames: names, workspaceId: activeWorkspace, scopeKey: cacheScope}, params, scoped, filtered, history, manage, body.can_create_workspace_case, related, runs, tabCounts);
        reconcileWorkDom(host, staging.firstElementChild);
        host.__workVisualSig = visualSig;
      }
      if (nativeCases) {
        if (!id) body.cases = filtered.map(r => r.data);
        draw(id ? source : JSON.stringify(body), detail);
        if (!id && params.get("create") === "1") requestAnimationFrame(() => {
          const form = document.querySelector("details.new-case-panel");
          if (form && !form.open) $("cases-new-cta-btn")?.click();
        });
      } else if (!owner) $("cases-new-cta-btn")?.remove();
      if (!isLiveRefresh && workPendingFocus && !history._progressivePending?.length) {
        scheduleWorkFocus(parent, route, currentListUrl);
      }
    };
  }

  const WORK_FILTER_KEYS = ["q", "type", "seat_id", "status", "range", "case_id", "routine_id"];
  function workActiveFilters(params, {owner = "", tab = "", seatName = id => id} = {}) {
    const text = key => t("work." + key, key);
    const active = [];
    const q = (params.get("q") || "").trim();
    if (q) active.push({key: "q", label: text("search"), value: q, display: q});
    const type = params.get("type");
    if (type && type !== "all") active.push({key: "type", label: text("type"), value: type, display: text(type + "s")});
    const seatId = params.get("seat_id");
    if (!owner && seatId && seatId !== "all") active.push({key: "seat_id", label: text("owner"), value: seatId, display: seatName(seatId)});
    const status = params.get("status");
    if (status && status !== "all") active.push({key: "status", label: text("status"), value: status, display: workStatusLabel(status)});
    const range = params.get("range");
    if ((tab === "runs" || (!tab && params.get("mode") === "timeline")) && range && range !== "all") active.push({key: "range", label: text("range"), value: range, display: range});
    const caseId = params.get("case_id");
    if (caseId && caseId !== "all") active.push({key: "case_id", label: text("filterCase"), value: caseId, display: caseId});
    const routineId = params.get("routine_id");
    if (routineId && routineId !== "all") active.push({key: "routine_id", label: text("filterRoutine"), value: routineId, display: routineId});
    if (params.get("include_archived") === "1") active.push({key: "include_archived", value: "1", display: text("includeArchived")});
    return active;
  }
  function workResetPath(curPath, params) {
    const next = new URLSearchParams(params);
    for (const key of [...WORK_FILTER_KEYS, "cursor", "page", "create", "include_archived", "sort"]) next.delete(key);
    const qs = next.toString();
    return curPath + (qs ? "?" + qs : "");
  }

  function renderWork(root, {owner, tab, id, seatName = sid => sid, seatNames = new Map(), workspaceId = "", scopeKey = "default"}, params, scoped, filtered, history, manage, canCreate, related, runs = new Map(), tabCounts = null) {
    const text = key => t("work." + key, key);
    const enc = encodeURIComponent;
    const listMode = workListMode(tab, params);
    const isTimeline = !id && listMode === "timeline";
    const isUnifiedAll = !id && (!tab || tab === "runs");
    function add(parent, tag, label, cls) {
      const el = document.createElement(tag);
      if (label) el.textContent = label;
      if (cls) el.className = cls;
      parent.append(el);
      return el;
    }
    function link(parent, label, path, cls) {
      const a = add(parent, "a", label, cls);
      a.href = buildAppURL(path);
      a.onclick = e => {
        if (e.ctrlKey || e.metaKey || e.shiftKey || e.altKey) return;
        e.preventDefault();
        if (cls === "work-filter-reset" || cls === "work-empty-reset") workPendingFocus = {kind: "reset"};
        go(path);
      };
      return a;
    }
    const wrap = add(root, "section", "", "work-view");
    wrap.dataset.workSurface = isTimeline ? "runs" : (tab || "all");
    if (isUnifiedAll) wrap.dataset.workMode = listMode;
    const headerShell = add(wrap, "div", "", "work-header-shell");
    const tabsShell = add(headerShell, "div", "", "work-tabs-shell");
    const tabs = add(tabsShell, "nav", "", "work-tabs");
    tabs.setAttribute("aria-label", text("all"));
    const tabOrder = ["", "cases", "routines"];
    const tabLinks = [];
    for (const key of tabOrder) {
      const path = owner ? appPath() + "?tab=work&view=" + key : "/work" + (key ? "/" + key : "");
      const a = link(tabs, "", path, "work-tab-link");
      a.dataset.workTab = key || "all";
      a.append(workTabIconSvg(key));
      add(a, "span", text(key || "all"), "work-tab-label");
      const countKey = key || "all";
      const countVal = tabCounts && Number.isFinite(tabCounts[countKey]) ? tabCounts[countKey] : null;
      const alertVal = tabCounts && tabCounts.alerts && Number.isFinite(tabCounts.alerts[countKey]) ? tabCounts.alerts[countKey] : 0;
      if (countVal !== null) {
        a.dataset.count = String(countVal);
        if (alertVal > 0) a.dataset.hasAlert = "true";
        const descParts = [text("tabCount").replace("{count}", String(countVal))];
        if (alertVal > 0) descParts.push(text("tabAlerts").replace("{count}", String(alertVal)));
        a.setAttribute("aria-description", descParts.join(" · "));
        a.title = [text(countKey), ...descParts].join(" · ");
      }
      if (key === tab || (key === "" && tab === "runs" && !id)) a.setAttribute("aria-current", "page");
      a.onkeydown = e => {
        const idx = tabLinks.indexOf(a);
        if (idx < 0) return;
        let nextIdx = -1;
        if (e.key === "ArrowRight") nextIdx = (idx + 1) % tabLinks.length;
        else if (e.key === "ArrowLeft") nextIdx = (idx - 1 + tabLinks.length) % tabLinks.length;
        else if (e.key === "Home") nextIdx = 0;
        else if (e.key === "End") nextIdx = tabLinks.length - 1;
        if (nextIdx >= 0) {
          e.preventDefault();
          tabLinks[nextIdx]?.focus?.();
        }
      };
      tabLinks.push(a);
    }
    const syncTabsScroll = () => {
      if (!tabs.scrollWidth || !tabs.clientWidth) return;
      const maxScroll = Math.max(0, tabs.scrollWidth - tabs.clientWidth);
      tabsShell.dataset.canScrollStart = tabs.scrollLeft > 4 ? "true" : "false";
      tabsShell.dataset.canScrollEnd = maxScroll - tabs.scrollLeft > 4 ? "true" : "false";
    };
    if (typeof tabs.addEventListener === "function") {
      tabs.addEventListener("scroll", syncTabsScroll, {passive: true});
    }
    if (typeof requestAnimationFrame === "function") requestAnimationFrame(syncTabsScroll);

    function renderDetailBreadcrumb(detailId, targetParent, extraBuilder) {
      const back = workDetailBackTarget(tab, owner);
      const bar = add(targetParent, "nav", "", "work-detail-bar work-links" + (tab === "cases" ? " work-case-context" : ""));
      bar.setAttribute("aria-label", tab === "cases" ? detailId + " " + text("caseRuns") : text("breadcrumb"));
      const left = add(bar, "div", "", "work-detail-crumb");
      const backLabel = text(back.tab || "all");
      const backLink = link(left, "← " + backLabel, back.path, "work-back-link");
      backLink.setAttribute("aria-label", backLabel + " " + text("backToList"));
      backLink.onclick = e => {
        if (e.ctrlKey || e.metaKey || e.shiftKey || e.altKey) return;
        e.preventDefault();
        workPendingFocus = {kind: "history"};
        go(back.path);
      };
      const sep = add(left, "span", "/", "work-crumb-sep");
      sep.setAttribute("aria-hidden", "true");
      if (tab === "cases") {
        const scopeGroup = add(left, "span", "", "work-case-scope");
        add(scopeGroup, "code", detailId, "work-case-id");
        link(scopeGroup, text("caseRuns"), "/work/runs?case_id=" + enc(detailId), "work-case-runs-link");
      } else {
        add(left, "code", detailId, "work-case-id");
      }
      if (typeof extraBuilder === "function") {
        const right = add(bar, "div", "", "work-detail-actions");
        extraBuilder(right, bar);
      }
      return bar;
    }

    if (tab === "cases" && id) {
      const c = scoped.find(row => row.id === id)?.data;
      renderDetailBreadcrumb(id, wrap, right => {
        if (!c) return;
        if (c.assigned_seat) link(right, seatName(c.assigned_seat), "/companions/" + enc(c.assigned_seat) + "?tab=work");
        if (c.source_routine_id) link(right, c.source_routine_id, "/work/routines/" + enc(c.source_routine_id));
        if (c.parent_case) link(right, c.parent_case, "/work/cases/" + enc(c.parent_case));
        for (const child of related) link(right, child.case_id, "/work/cases/" + enc(child.case_id));
      });
      if (manage && workspaceId && typeof mountCaseProjectSettings === "function") {
        const slot = add(wrap, "div", "", "work-project-settings-slot");
        mountCaseProjectSettings(slot, id, { zone, workspaceId, canManage: true });
      }
      return;
    }
    if (id && (tab === "routines" || tab === "runs")) {
      const detailRow = scoped.find(row => row.id === id)?.data;
      renderDetailBreadcrumb(id, wrap, right => {
        if (tab === "routines") {
          link(right, text("routineRuns"), "/work/runs?routine_id=" + enc(id), "work-case-runs-link");
          if (detailRow?.seat_id) link(right, seatName(detailRow.seat_id), "/companions/" + enc(detailRow.seat_id) + "?tab=work");
        } else if (tab === "runs") {
          if (detailRow?.case_id) link(right, detailRow.case_id, "/work/cases/" + enc(detailRow.case_id));
          if (detailRow?.routine_id) link(right, detailRow.routine_id, "/work/routines/" + enc(detailRow.routine_id));
          link(right, text("viewAllRuns"), "/work/runs");
        }
      });
    }
    const canCreateCase = !tab && !owner && ((manager && zone === "secure") || Boolean(canCreate));
    const canCreateRoutine = Boolean(manage && (!tab || tab === "routines"));
    const activeFilters = id ? [] : workActiveFilters(params, {owner, tab, seatName});
    const resetUrl = !id ? workResetPath(appPath(), params) : "";
    if (history.partial) {
      const notice = add(wrap, "div", "", "work-partial");
      notice.setAttribute("role", "status");
      add(notice, "span", text(history.partial));
      const retry = add(notice, "md-outlined-button", t("shell.retry", "Retry"), "work-reset-btn");
      retry.onclick = () => render();
    }
    if (!id && isUnifiedAll) {
      const modeBar = add(headerShell, "div", "", "work-mode-bar");
      const modeGroup = add(modeBar, "div", "", "work-mode-switch");
      modeGroup.setAttribute("role", "group");
      modeGroup.setAttribute("aria-label", text("viewMode"));
      const switchWorkMode = targetMode => {
        if (targetMode === listMode) return;
        const curScroll = typeof window !== "undefined" ? window.scrollY : 0;
        workModeScrollState.set(scopeKey + "::" + listMode, curScroll);
        const next = new URLSearchParams(params);
        next.delete("cursor");
        next.delete("page");
        if (targetMode === "timeline") {
          if (owner) {
            next.set("tab", "work");
            next.set("view", "");
            next.set("mode", "timeline");
          } else {
            next.set("mode", "timeline");
          }
        } else {
          next.delete("mode");
          next.delete("flow");
          if (owner) {
            next.set("tab", "work");
            next.set("view", "");
          }
        }
        const qs = next.toString();
        const basePath = owner ? appPath() : "/work";
        workPendingFocus = {
          kind: "mode",
          mode: targetMode,
          restoreScroll: workModeScrollState.get(scopeKey + "::" + targetMode)
        };
        go(basePath + (qs ? "?" + qs : ""));
      };
      for (const [mKey, labelKey, iconName] of [
        ["by_work", "modeByWork", "list-check"],
        ["timeline", "modeTimeline", "clock"]
      ]) {
        const btn = add(modeGroup, "button", "", "work-mode-btn");
        btn.setAttribute("type", "button");
        btn.dataset.workMode = mKey;
        const active = listMode === mKey;
        btn.setAttribute("aria-pressed", active ? "true" : "false");
        if (active) btn.dataset.active = "true";
        if (typeof nervIcon === "function") {
          const ic = nervIcon(iconName, {size: "sm"});
          if (ic) btn.append(ic);
        }
        add(btn, "span", text(labelKey), "work-mode-btn-label");
        btn.onclick = () => switchWorkMode(mKey);
      }
      const scopeBadge = add(modeBar, "span", text(isTimeline ? "filterScopeRuns" : "filterScopeWork"), "work-filter-scope-badge");
      scopeBadge.dataset.filterScope = isTimeline ? "runs" : "work";
    }
    if (!id) {
      const bar = add(headerShell, "form", "", "work-tools work-unified-tools");
      if (!tab && !isTimeline) bar.className += " work-all-tools";
      // These controls change URL filters, not an editable draft.
      bar.setAttribute("data-dirty-ignore", "true");
      const filterGroup = add(bar, "div", "", "work-tools-filters");
      const search = add(filterGroup, "div", "", "work-search");
      const query = add(search, "md-outlined-text-field", "", "work-search-field");
      query.setAttribute("type", "search");
      query.setAttribute("name", "q");
      query.setAttribute("label", text("searchPlaceholder"));
      query.setAttribute("placeholder", text("searchPlaceholder"));
      query.setAttribute("aria-label", text("searchPlaceholder"));
      if (typeof slotNervIcon === "function") slotNervIcon(query, "leading-icon", "magnifying-glass", { size: "sm" });
      query.value = params.get("q") || "";
      const selectFields = [];
      let archiveToggle = null;
      const submitWorkFilters = e => {
        if (e && typeof e.preventDefault === "function") e.preventDefault();
        const next = new URLSearchParams(params);
        next.delete("cursor");
        next.delete("page");
        next.delete("include_archived");
        next.delete("create");
        const qVal = String(query.value || "").trim();
        if (qVal) next.set("q", qVal);
        else next.delete("q");
        for (const sf of selectFields) {
          const v = String(sf.el.value || "").trim();
          if (v) next.set(sf.key, v);
          else next.delete(sf.key);
        }
        if (archiveToggle && archiveToggle.checked) next.set("include_archived", "1");
        workPendingFocus = {kind: "search"};
        go(appPath() + "?" + next);
      };
      const onQueryKeydown = e => {
        if (e.key === "Enter") {
          e.preventDefault();
          submitWorkFilters();
        }
      };
      if (typeof query.addEventListener === "function") query.addEventListener("keydown", onQueryKeydown);
      else query.onkeydown = onQueryKeydown;
      function filter(key, label, values) {
        const field = add(filterGroup, "md-outlined-select", "", "work-filter-select");
        field.setAttribute("name", key);
        field.setAttribute("label", label);
        field.setAttribute("aria-label", label);
        const current = params.get(key);
        const curVal = current === "all" ? "" : current || "";
        const appendOpt = (caption, val) => {
          const opt = add(field, "md-select-option", "");
          opt.setAttribute("value", val);
          if (val === curVal) opt.setAttribute("selected", "");
          const hl = add(opt, "div", caption);
          hl.setAttribute("slot", "headline");
        };
        appendOpt(label, "");
        for (const value of new Set([...values, current])) {
          if (!value || value === "all") continue;
          const caption = key === "type" ? text(value + "s") : key === "status" ? workStatusLabel(value) : key === "seat_id" ? seatName(value) : value;
          appendOpt(caption, value);
        }
        field.value = curVal;
        const onFieldChange = () => submitWorkFilters();
        if (typeof field.addEventListener === "function") field.addEventListener("change", onFieldChange);
        else field.onchange = onFieldChange;
        selectFields.push({key, el: field});
      }
      if (!tab || tab === "runs") filter("type", text("type"), ["case","routine"]);
      if (!owner) filter("seat_id", text("owner"), scoped.map(r => r.seat));
      filter("status", text("status"), scoped.map(r => r.status));
      if (isTimeline) filter("range", text("range"), ["24h","7d","30d"]);
      if (!isTimeline && (!tab || tab === "cases")) {
        const label = add(filterGroup, "label", "", "work-archive");
        const toggle = add(label, "md-checkbox", "");
        toggle.setAttribute("name", "include_archived");
        toggle.setAttribute("value", "1");
        toggle.setAttribute("aria-label", text("includeArchived"));
        toggle.checked = params.get("include_archived") === "1";
        if (toggle.checked) toggle.setAttribute("checked", "");
        const onToggleChange = () => submitWorkFilters();
        if (typeof toggle.addEventListener === "function") toggle.addEventListener("change", onToggleChange);
        else toggle.onchange = onToggleChange;
        archiveToggle = toggle;
        const archIc = typeof nervIcon === "function" ? nervIcon("box-archive", { size: "xs" }) : null;
        if (archIc) label.append(archIc);
        add(label, "span", text("includeArchived"));
      }
      const searchBtn = add(search, "md-filled-tonal-button", "", "work-search-btn");
      if (typeof slotNervIcon === "function") slotNervIcon(searchBtn, "icon", "magnifying-glass", { size: "sm" });
      add(searchBtn, "span", text("search"));
      searchBtn.setAttribute("type", "submit");
      searchBtn.onclick = e => submitWorkFilters(e);
      bar.onsubmit = submitWorkFilters;
      if (canCreateCase || canCreateRoutine) {
        const createMenu = add(bar, "details", "", "work-create-menu");
        const trigger = add(createMenu, "summary", "", "has-fa-icon");
        const plusIc = typeof nervIcon === "function" ? nervIcon("plus", { size: "sm" }) : null;
        if (plusIc) trigger.append(plusIc);
        add(trigger, "span", text("createMenu"));
        const choices = add(createMenu, "div", "", "work-create-choices");
        if (canCreateCase) {
          const nc = link(choices, text("newCase"), "/work/cases?create=1", "work-create-link");
          if (typeof prependNervIcon === "function") prependNervIcon(nc, "folder-open", { size: "sm" });
        }
        if (canCreateRoutine) {
          const nr = link(choices, text("newRoutine"), "/work/routines?new_routine=1" + (owner ? "&seat=" + enc(owner) : ""), "work-create-link");
          if (typeof prependNervIcon === "function") prependNervIcon(nr, "arrows-rotate", { size: "sm" });
        }
        createMenu.onkeydown = event => {
          if (event.key !== "Escape" || !createMenu.open) return;
          event.stopPropagation();
          createMenu.open = false;
          trigger.focus();
        };
        createMenu.onfocusout = event => {
          if (!createMenu.contains(event.relatedTarget)) createMenu.open = false;
        };
      }
      if (tab === "cases" && !owner) return;
      if (tab === "routines" && manage) {
        const editRoutineId = (params.get("edit_routine") || "").trim();
        const isNewRoutine = params.get("new_routine") === "1" || params.get("new_routine") === "true";
        if (isNewRoutine || editRoutineId) {
          const existingRoutine = editRoutineId
            ? (scoped.find(row => row.type === "routine" && row.id === editRoutineId)?.data || null)
            : null;
          const isUpdate = Boolean(existingRoutine);
          const editorHost = add(wrap, "div", "", "work-routine-editor-host");
          editorHost.dataset.editorKey = (isUpdate ? "edit:" + editRoutineId : "new") + ":" + (params.get("seat") || owner || "");
          const form = add(editorHost, "div", "", "routine-editor-form");
          form.id = "routine-editor-form";
          add(form, "h5", isUpdate
            ? t("agents.routineEditHeading", "자율 루틴 편집")
            : t("agents.routineNewHeading", "새 컴패니언 자율 루틴 등록"));

          const row1 = add(form, "div", "", "routine-form-grid");
          const seatSelect = add(row1, "md-outlined-select", "");
          seatSelect.id = "routine-seat";
          seatSelect.setAttribute("label", t("agents.routineSeat", "대상 컴패니언"));
          const seatIds = new Set();
          for (const [sid] of seatNames) if (sid) seatIds.add(sid);
          for (const r of scoped) if (r.seat) seatIds.add(r.seat);
          const prefillSeat = (isUpdate ? existingRoutine.seat_id : (params.get("seat") || owner || "")).trim();
          if (prefillSeat) seatIds.add(prefillSeat);
          const orderedSeatIds = typeof CompanionOrderStore !== "undefined"
            ? (() => {
                CompanionOrderStore.load(zone, workspaceID).catch(() => {});
                return CompanionOrderStore.sortIds(zone, workspaceID, Array.from(seatIds));
              })()
            : Array.from(seatIds);
          let selectedSeat = prefillSeat;
          for (const sid of orderedSeatIds) {
            if (!selectedSeat) selectedSeat = sid;
            const opt = add(seatSelect, "md-select-option", "");
            opt.setAttribute("value", sid);
            if (sid === selectedSeat) opt.setAttribute("selected", "");
            const lbl = add(opt, "div", seatName(sid));
            lbl.setAttribute("slot", "headline");
          }
          if (selectedSeat) seatSelect.value = selectedSeat;

          const titleField = add(row1, "md-outlined-text-field", "");
          titleField.id = "routine-title";
          titleField.setAttribute("label", t("agents.routineTitleField", "루틴 이름"));
          titleField.setAttribute("placeholder", "Weekly AI Agent Digest");
          if (isUpdate && existingRoutine.title) titleField.value = existingRoutine.title;

          const schedField = add(row1, "md-outlined-text-field", "");
          schedField.id = "routine-schedule";
          schedField.setAttribute("label", t("agents.routineScheduleField", "실행 주기 (Cron 또는 24h / 7d)"));
          schedField.setAttribute("placeholder", t("agents.routineSchedulePlaceholder", "0 9 * * 1,4 또는 24h"));
          schedField.value = isUpdate && existingRoutine.schedule ? existingRoutine.schedule : "24h";

          const uriField = add(row1, "md-outlined-text-field", "");
          uriField.id = "routine-artifact-uri";
          uriField.setAttribute("label", t("agents.routineArtifactField", "/hub 산출물 URI"));
          uriField.setAttribute("placeholder", "research/weekly-ai-digest");
          if (isUpdate && existingRoutine.artifact_uri) uriField.value = existingRoutine.artifact_uri;

          const costField = add(row1, "md-outlined-text-field", "");
          costField.id = "routine-max-cost";
          costField.setAttribute("type", "number");
          costField.setAttribute("label", t("agents.routineMaxCost", "1회 최대 비용 (USD)"));
          costField.value = isUpdate && existingRoutine.max_cost_usd ? String(existingRoutine.max_cost_usd) : "2";

          const turnsField = add(row1, "md-outlined-text-field", "");
          turnsField.id = "routine-max-turns";
          turnsField.setAttribute("type", "number");
          turnsField.setAttribute("label", t("agents.routineMaxTurns", "1회 최대 턴 수"));
          turnsField.value = isUpdate && existingRoutine.max_turns ? String(existingRoutine.max_turns) : "12";

          const promptField = add(form, "md-outlined-text-field", "", "routine-prompt-field");
          promptField.id = "routine-prompt";
          promptField.setAttribute("type", "textarea");
          promptField.setAttribute("rows", "3");
          promptField.setAttribute("label", t("agents.routinePromptField", "자율 탐색 지침"));
          promptField.setAttribute("placeholder", t("agents.routinePromptPlaceholder", "최신 외부 자료를 탐색하고 직전 버전 대비 변화점만 요약해 /hub 산출물로 발행하세요."));
          if (isUpdate && existingRoutine.prompt) promptField.value = existingRoutine.prompt;

          const footer = add(form, "div", "", "routine-form-footer");
          const checks = add(footer, "div", "", "routine-form-checks");
          const makeCheck = (cid, labelText, initial) => {
            const lbl = add(checks, "label", "");
            const cb = add(lbl, "md-checkbox", "");
            cb.id = cid;
            cb.checked = Boolean(initial);
            if (initial) cb.setAttribute("checked", "");
            add(lbl, "span", labelText);
            return cb;
          };
          const enabledCb = makeCheck("routine-enabled", t("agents.routineEnabledLabel", "주기 실행 활성"), !isUpdate || Boolean(existingRoutine.enabled));
          const notifyCb = makeCheck("routine-notify", t("agents.routineNotifyLabel", "새 산출물 발행 시 알림"), isUpdate && Boolean(existingRoutine.notify_on_change));
          const proposeCb = makeCheck("routine-propose-on-error", t("agents.routineProposeOnErrorLabel", "오류 시 수신함에 케이스 제안 자동 생성"), !isUpdate || existingRoutine.propose_case_on_error !== false);

          const actions = add(footer, "div", "", "routine-form-actions");
          const closeEditor = () => {
            const next = new URLSearchParams(params);
            next.delete("new_routine");
            next.delete("edit_routine");
            next.delete("seat");
            const qs = next.toString();
            go(appPath() + (qs ? "?" + qs : ""));
          };
          const cancelBtn = add(actions, "md-outlined-button", t("agents.routineCancel", "취소"));
          cancelBtn.id = "routine-cancel-btn";
          cancelBtn.onclick = closeEditor;
          const saveBtn = add(actions, "md-filled-button", t("agents.routineSave", "루틴 저장"));
          saveBtn.id = "routine-save-btn";
          saveBtn.onclick = () => {
            const payload = {
              seat_id: String(seatSelect.value || selectedSeat || "").trim(),
              title: String(titleField.value || "").trim(),
              schedule: String(schedField.value || "").trim(),
              artifact_uri: String(uriField.value || "").trim(),
              prompt: String(promptField.value || "").trim(),
              enabled: Boolean(enabledCb.checked),
              notify_on_change: Boolean(notifyCb.checked),
              propose_case_on_error: Boolean(proposeCb.checked)
            };
            if (isUpdate) payload.id = existingRoutine.id;
            if (workspaceId) payload.workspace_id = workspaceId;
            const mc = parseFloat(String(costField.value || "").trim());
            if (Number.isFinite(mc) && mc > 0) payload.max_cost_usd = mc;
            const mt = parseInt(String(turnsField.value || "").trim(), 10);
            if (Number.isFinite(mt) && mt > 0) payload.max_turns = mt;
            saveSchedulerRoutine(JSON.stringify(payload), isUpdate, isUpdate ? existingRoutine.id : "", resJson => {
              let res = {};
              try { res = JSON.parse(resJson || "{}"); } catch {}
              if (!res.error) closeEditor();
            });
          };
        }
      }
      if (activeFilters.length) {
        const filterBar = add(wrap, "div", "", "work-active-filters");
        filterBar.setAttribute("role", "region");
        filterBar.setAttribute("aria-label", text("activeFilters"));
        for (const f of activeFilters) {
          const pill = add(filterBar, "span", "", "work-filter-pill");
          pill.dataset.filterKey = f.key;
          pill.dataset.filterValue = f.value;
          if (f.label) add(pill, "span", f.label + ": ", "work-filter-pill-label");
          add(pill, f.key === "case_id" || f.key === "routine_id" ? "code" : "strong", f.display, "work-filter-pill-value");
          if (f.key === "case_id" || f.key === "routine_id") {
            const next = new URLSearchParams(params);
            next.delete(f.key);
            next.delete("cursor");
            const qs = next.toString();
            const clearPath = appPath() + (qs ? "?" + qs : "");
            const clearLink = link(pill, text("clearFilter"), clearPath, "work-filter-clear");
            clearLink.setAttribute("aria-label", f.label + " " + f.value + " " + text("clearFilter"));
          }
        }
        link(filterBar, text("resetFilters"), resetUrl, "work-filter-reset");
      }
    }
    const isAllTable = !id && !tab && !isTimeline;
    const list = add(wrap, "div", "", isAllTable ? "work-list work-all-list" : "work-list");
    list.setAttribute("tabindex", "-1");
    let visible = id ? scoped.filter(row => row.id === id && (tab !== "runs" ||
      ["case_id", "routine_id"].every(k => !params.get(k) || params.get(k) === row.data[k]))) : [...filtered];
    const dateSortable = isAllTable && !history.partial && !history.next_cursor && canSortWorkByCreatedAt(visible);
    const sortDir = dateSortable && params.get("sort") === "created_asc" ? "asc" : "desc";
    if (dateSortable) {
      visible.sort((a, b) => {
        const diff = Date.parse(workRowCreatedAt(a)) - Date.parse(workRowCreatedAt(b));
        return sortDir === "asc" ? diff : -diff;
      });
    }
    if (!id) {
      const summaryBar = add(wrap, "div", "", "work-summary-bar");
      const summaryMeta = add(summaryBar, "div", "", "work-summary-meta");
      const summary = add(summaryMeta, "p", "", "work-result-summary");
      summary.setAttribute("role", "status");
      summary.setAttribute("aria-live", "polite");
      summary.setAttribute("tabindex", "-1");
      summary.textContent = activeFilters.length
        ? text("filteredCount") + " " + visible.length
        : text("resultCount").replace("{count}", String(visible.length));
      const workPending = Array.isArray(history._progressivePending) && history._progressivePending.length > 0;
      if (workPending) {
        const pBadge = add(summaryMeta, "span", t("dashboard.loading", "Loading…"), "work-role-cue");
        pBadge.dataset.workLoadingPartial = "true";
        pBadge.setAttribute("aria-busy", "true");
      }
      if (!owner && (!tab || tab === "runs")) {
        const roleCue = add(summaryMeta, "span", text(isTimeline ? "runsRoleHint" : "allRoleHint"), "work-role-cue");
        roleCue.dataset.roleSurface = isTimeline ? "runs" : "all";
      }
      if (dateSortable) {
        const sortBtn = add(summaryBar, "md-outlined-button", text("createdAt") + ": " + text(sortDir === "asc" ? "sortOldest" : "sortNewest"), "work-sort-btn");
        sortBtn.title = text("sortByCreated");
        sortBtn.onclick = () => {
          const next = new URLSearchParams(params);
          workPendingFocus = {kind: "sort"};
          next.set("sort", sortDir === "asc" ? "created_desc" : "created_asc");
          next.delete("page");
          go(appPath() + "?" + next);
        };
      }
      wrap.insertBefore(summaryBar, list);
      if (isAllTable && visible.length) {
        const buckets = workStatusBuckets(filtered);
        const workloadSource = params.get("seat_id") ? scoped : filtered;
        const workloads = owner ? [] : workOwnerWorkloads(workloadSource);
        if (buckets.length || workloads.length) {
          const viz = add(wrap, "div", "", "work-viz-grid work-viz-compact");
          const bucketLabelMap = {
            active: "bucketActive", warning: "bucketWarning", error: "bucketError",
            success: "bucketSuccess", neutral: "bucketNeutral"
          };
          if (buckets.length) {
            const totalBucketCount = buckets.reduce((sum, b) => sum + b.count, 0) || 1;
            const card = add(viz, "section", "", "work-viz-card work-status-viz");
            card.setAttribute("aria-label", text("statusDistribution"));
            const head = add(card, "div", "", "work-viz-head");
            add(head, "span", text("statusDistribution"), "work-viz-title");
            add(head, "span", t("work.vizTotalCount", "{0}건", {0: totalBucketCount}), "work-viz-count");
            const curStatus = params.get("status") || "";
            const bar = add(card, "div", "", "work-ratio-bar");
            bar.setAttribute("role", "group");
            bar.setAttribute("aria-label", text("statusDistribution"));
            const legend = add(card, "div", "", "work-viz-legend");
            legend.setAttribute("role", "group");
            legend.setAttribute("aria-label", text("statusDistribution"));
            for (const b of buckets) {
              const bLabel = text(bucketLabelMap[b.tone] || "bucketNeutral");
              const pct = Math.round((b.count / totalBucketCount) * 100);
              const next = new URLSearchParams(params);
              next.delete("page");
              next.delete("cursor");
              const isSelected = curStatus && b.statuses.includes(curStatus);
              if (isSelected) next.delete("status");
              else if (b.primaryStatus) next.set("status", b.primaryStatus);
              const target = appPath() + (next.toString() ? "?" + next : "");
              const seg = link(bar, "", target, "work-ratio-seg");
              seg.dataset.tone = b.tone;
              if (seg.style) {
                seg.style.flexGrow = String(b.count);
                seg.style.flexBasis = "0";
              }
              if (isSelected) {
                seg.dataset.active = "true";
                seg.setAttribute("aria-current", "true");
              }
              seg.title = bLabel + " " + b.count + " (" + pct + "%)";
              seg.setAttribute("aria-label", bLabel + " " + b.count + " (" + pct + "%)");
              const leg = link(legend, bLabel + " " + b.count + " (" + pct + "%)", target, "work-legend-link");
              leg.dataset.tone = b.tone;
              if (isSelected) leg.setAttribute("aria-current", "true");
            }
          }
          if (workloads.length) {
            const visibleWorkloads = workloads.slice(0, 8);
            const maxTotal = Math.max(1, ...visibleWorkloads.map(w => w.total));
            const card = add(viz, "section", "", "work-viz-card work-workload-viz");
            card.setAttribute("aria-label", text("ownerWorkload"));
            const head = add(card, "div", "", "work-viz-head");
            add(head, "span", text("ownerWorkload"), "work-viz-title");
            add(head, "span", t("work.vizMaxCount", "최대 {0}건", {0: maxTotal}), "work-viz-count");
            const strip = add(card, "div", "", "work-owner-strip work-workload-chart");
            const curSeat = params.get("seat_id") || "";
            const toneOrder = ["active", "warning", "error", "success", "neutral"];
            for (const w of visibleWorkloads) {
              const next = new URLSearchParams(params);
              next.delete("page");
              next.delete("cursor");
              const isSelected = curSeat === w.seat;
              if (isSelected) next.delete("seat_id");
              else next.set("seat_id", w.seat);
              const ratioPct = Number(((w.total / maxTotal) * 100).toFixed(1));
              const toneParts = toneOrder
                .filter(tn => (w.tones && w.tones[tn] > 0))
                .map(tn => text(bucketLabelMap[tn] || "bucketNeutral") + " " + w.tones[tn]);
              const detailSummary = seatName(w.seat) + " · " + t("work.vizTotalCount", "{0}건", {0: w.total})
                + " (" + text("cases") + " " + w.cases + " · " + text("routines") + " " + w.routines
                + (toneParts.length ? " · " + toneParts.join(", ") : "") + ")";
              const rowEl = link(strip, "", appPath() + (next.toString() ? "?" + next : ""), "work-owner-row");
              rowEl.dataset.seatId = w.seat;
              rowEl.dataset.workloadRatio = String(ratioPct);
              if (isSelected) {
                rowEl.dataset.active = "true";
                rowEl.setAttribute("aria-current", "true");
              }
              rowEl.title = detailSummary;
              rowEl.setAttribute("aria-label", detailSummary);
              const nameEl = add(rowEl, "span", seatName(w.seat), "work-owner-row-name");
              nameEl.title = seatName(w.seat);
              const track = add(rowEl, "span", "", "work-owner-bar-track");
              track.setAttribute("aria-hidden", "true");
              const wBar = add(track, "span", "", "workload-bar work-owner-bar");
              if (wBar.style) wBar.style.width = ratioPct + "%";
              for (const tn of toneOrder) {
                const cnt = w.tones ? (w.tones[tn] || 0) : 0;
                if (!cnt) continue;
                const seg = add(wBar, "span", "", "work-owner-seg");
                seg.dataset.tone = tn;
                if (seg.style) {
                  seg.style.flexGrow = String(cnt);
                  seg.style.flexBasis = "0";
                }
              }
              add(rowEl, "span", String(w.total), "work-owner-row-total");
            }
          }
          wrap.insertBefore(viz, list);
        }
      }
      if (isTimeline && visible.length) {
        const runSum = workRunSummary(filtered);
        if (runSum.total > 0) {
          const sumCard = add(wrap, "section", "", "work-viz-card work-runs-summary");
          sumCard.setAttribute("aria-label", text("runOutcomes"));
          const head = add(sumCard, "div", "", "work-viz-head");
          add(head, "span", text("runOutcomes"), "work-viz-title");
          const bar = add(sumCard, "div", "", "work-ratio-bar");
          bar.setAttribute("role", "img");
          const parts = [
            {tone: "success", label: text("runOk"), count: runSum.ok},
            {tone: "error", label: text("runFail"), count: runSum.fail},
            {tone: "warning", label: text("runInterrupted"), count: runSum.interrupted},
            {tone: "active", label: text("runRunning"), count: runSum.running}
          ].filter(p => p.count > 0);
          bar.setAttribute("aria-label", parts.map(p => p.label + " " + p.count).join(", "));
          const legend = add(sumCard, "div", "", "work-viz-legend");
          for (const p of parts) {
            const seg = add(bar, "span", "", "work-ratio-seg");
            seg.dataset.tone = p.tone;
            if (seg.style) seg.style.flexGrow = String(p.count);
            seg.title = p.label + ": " + p.count;
            const pct = Math.round((p.count / runSum.total) * 100);
            const item = add(legend, "span", p.label + " " + p.count + " (" + pct + "%)", "work-legend-item");
            item.dataset.tone = p.tone;
          }
          wrap.insertBefore(sumCard, list);
        }
      }
    }
    const maxRunDurationMs = !id && isTimeline ? workRunSummary(visible).maxDurationMs : 0;
    if (!id && (isAllTable || (owner && tab === "cases"))) {
      const total = visible.length;
      const size = 50;
      const pages = Math.ceil(total / size);
      const page = Math.max(1, Math.min(pages, parseInt(params.get("page"), 10) || 1));
      visible = visible.slice((page - 1) * size, page * size);
      const nav = pages > 1 ? add(wrap, "nav", "", "work-links") : null;
      function pageLink(key, number) {
        const target = new URLSearchParams(params);
        target.set("page", number);
        link(nav, text(key), appPath() + "?" + target);
      }
      if (page > 1) pageLink("previous", page - 1);
      if (pages > 1) add(nav, "span", page + " / " + pages);
      if (page < pages) pageLink("next", page + 1);
    }
    const isWorkPending = Array.isArray(history._progressivePending) && history._progressivePending.length > 0;
    if (!visible.length && isWorkPending) {
      const sk = add(list, "div", "", "dash-section-skeleton");
      sk.dataset.workLoading = "true";
      sk.setAttribute("aria-busy", "true");
      sk.setAttribute("role", "status");
      for (let i = 0; i < 3; i++) add(sk, "div", "", "dash-skeleton-row");
    } else if (!visible.length && !history.partial) {
      const emptyBox = add(list, "div", "", "work-empty-state");
      emptyBox.dataset.emptyKind = activeFilters.length ? "filtered" : "initial";
      add(emptyBox, "p", activeFilters.length ? text("emptyFiltered") : text("empty"));
      if (activeFilters.length) {
        link(emptyBox, text("resetFilters"), resetUrl, "work-empty-reset");
      } else if (!id) {
        const actions = add(emptyBox, "div", "", "work-empty-actions");
        if ((!tab || tab === "cases") && !owner && ((manager && zone === "secure") || canCreate)) {
          link(actions, text("newCase"), "/work/cases?create=1", "work-empty-cta");
        }
        if ((!tab || tab === "routines") && manage) {
          link(actions, text("newRoutine"), "/work/routines?new_routine=1" + (owner ? "&seat=" + enc(owner) : ""), "work-empty-cta");
        }
      }
    }
    if (isAllTable && visible.length) {
      list.setAttribute("role", "table");
      list.setAttribute("aria-label", text("all"));
      const head = add(list, "div", "", "work-table-head");
      head.setAttribute("role", "row");
      add(head, "span", text("colTitle"), "work-col-title");
      add(head, "span", text("type"), "work-col-type");
      add(head, "span", text("status"), "work-col-status");
      add(head, "span", text("latestRun"), "work-col-last-run");
      add(head, "span", text("owner"), "work-col-owner");
      add(head, "span", text("createdAt"), "work-col-date");
      for (const column of head.children) column.setAttribute("role", "columnheader");
    }
    const expandedSet = isAllTable ? getWorkExpandedSet(scopeKey) : null;
    for (const row of visible) {
      const {type, id: key, title, seat, status, archived, data: r} = row;
      if (isAllTable) {
        const card = add(list, "article", "", "work-card work-row");
        const itemKey = type + ":" + key;
        card.dataset.workCardKey = itemKey;
        card.setAttribute("role", "row");
        const titleCell = add(card, "div", "", "work-cell-title");
        const targetPath = "/work/" + type + "s/" + enc(key);
        const titleLink = link(titleCell, title || key, targetPath, "work-title");
        titleLink.dataset.workItemKey = itemKey;
        titleLink.onclick = e => {
          if (e.ctrlKey || e.metaKey || e.shiftKey || e.altKey) return;
          e.preventDefault();
          saveWorkListReturnState(appPath() + location.search, itemKey, typeof window !== "undefined" ? window.scrollY : 0, tab, owner);
          workPendingFocus = {kind: "detail", targetPath};
          go(targetPath);
        };
        add(titleCell, "small", key, "work-cell-id");
        const typeCell = add(card, "div", "", "work-cell-type");
        add(typeCell, "span", text(type + "s"), "work-type-pill");
        const statusCell = add(card, "div", "", "work-cell-status");
        const badge = add(statusCell, "span", workStatusLabel(status), "work-status-badge");
        badge.dataset.tone = workStatusTone(status);
        if (type === "case" && typeof renderCaseDepBadge === "function") renderCaseDepBadge(statusCell, r);
        if (type === "case" && archived) add(statusCell, "span", text("archived"), "work-archived-badge");

        const runSummary = workItemBatchSummary(row, runs);
        const lastRunCell = add(card, "div", "", "work-cell-last-run");
        const lastRunInfo = add(lastRunCell, "div", "", "work-last-run-meta");
        if (runSummary.runCount > 0) {
          if (runSummary.lastRunStatus) {
            const runBadge = add(lastRunInfo, "span", workStatusLabel(runSummary.lastRunStatus), "work-run-result-badge");
            runBadge.dataset.tone = workStatusTone(runSummary.lastRunStatus);
          }
          if (runSummary.lastRunAt) {
            const runTime = add(lastRunInfo, "time", formatWorkRunTimestamp(runSummary.lastRunAt), "work-last-run-time");
            runTime.setAttribute("datetime", runSummary.lastRunAt);
            runTime.title = runSummary.lastRunAt;
          }
          add(lastRunInfo, "span", text("runCountLabel").replace("{count}", String(runSummary.runCount)), "work-run-count-pill");
        } else {
          add(lastRunInfo, "span", text("noRuns"), "work-muted work-no-runs-label");
        }

        const panelId = "work-runs-panel-" + itemKey.replace(/[^a-zA-Z0-9_-]/g, "_");
        const isExpanded = Boolean(expandedSet && expandedSet.has(itemKey));
        const expandBtn = add(lastRunCell, "button", "", "work-expand-runs-btn");
        expandBtn.setAttribute("type", "button");
        expandBtn.dataset.workExpandItem = itemKey;
        expandBtn.setAttribute("aria-expanded", isExpanded ? "true" : "false");
        expandBtn.setAttribute("aria-controls", panelId);
        const expandLabelText = isExpanded ? text("collapseRuns") : text("expandRuns");
        expandBtn.setAttribute("aria-label", (title || key) + " · " + expandLabelText);
        if (typeof nervIcon === "function") {
          const chev = nervIcon("chevron-down", {size: "xs"});
          if (chev) expandBtn.append(chev);
        }
        const expandLabelSpan = add(expandBtn, "span", expandLabelText, "work-expand-runs-label");

        const ownerCell = add(card, "div", "", "work-cell-owner work-meta");
        if (seat) {
          link(ownerCell, seatName(seat), "/companions/" + enc(seat) + "?tab=work", "work-owner-link");
        } else {
          add(ownerCell, "span", text("unassigned"), "work-muted");
        }
        const dateCell = add(card, "div", "", "work-cell-date");
        const rawDate = workRowCreatedAt(row);
        const formattedDate = formatWorkDate(rawDate);
        if (formattedDate) {
          const timeEl = add(dateCell, "time", formattedDate, "work-date-value");
          timeEl.setAttribute("datetime", rawDate);
          timeEl.title = rawDate;
        } else {
          const missingEl = add(dateCell, "span", "—", "work-muted work-date-missing");
          missingEl.setAttribute("aria-label", text("dateMissing"));
          missingEl.title = text("dateMissing");
        }
        for (const cell of card.children) cell.setAttribute("role", "cell");
        const links = add(titleCell, "div", "", "work-links work-row-quick-links");
        if (r.source_routine_id) link(links, r.source_routine_id, "/work/routines/" + enc(r.source_routine_id));
        const runsQuery = type === "routine" ? "?routine_id=" + enc(key) : "?case_id=" + enc(key);
        const runsQuick = link(links, text("runsShort") + " →", "/work/runs" + runsQuery, "work-row-runs-link");
        runsQuick.setAttribute("aria-label", (title || key) + " · " + text(type === "routine" ? "routineRuns" : "caseRuns"));

        const runsPanel = add(card, "div", "", "work-row-runs-panel");
        runsPanel.id = panelId;
        runsPanel.setAttribute("role", "region");
        runsPanel.setAttribute("aria-label", (title || key) + " · " + text(type === "routine" ? "routineRuns" : "caseRuns"));
        runsPanel.dataset.workRunsPanel = itemKey;
        runsPanel.hidden = !isExpanded;
        if (isExpanded) card.dataset.runsExpanded = "true";

        const renderInlineRunsPanel = (explicitPanel = null) => {
          const panel = explicitPanel || ((runsPanel && runsPanel.isConnected)
            ? runsPanel
            : (typeof document !== "undefined" && typeof document.getElementById === "function" ? (document.getElementById(panelId) || runsPanel) : runsPanel));
          if (!panel) return;
          panel.replaceChildren();
          const ck = workItemRunsCacheKey(scopeKey, itemKey);
          const st = workItemRunsState.get(ck);
          if (!st || st.status === "loading") {
            const loadingEl = add(panel, "p", text("runsLoading"), "work-inline-runs-status");
            loadingEl.dataset.runsState = "loading";
            loadingEl.setAttribute("role", "status");
            return;
          }
          if (st.status === "error") {
            const errBox = add(panel, "div", "", "work-inline-runs-error");
            errBox.dataset.runsState = "error";
            errBox.setAttribute("role", "alert");
            add(errBox, "span", text("runsLoadFailed"));
            const retryBtn = add(errBox, "button", text("runsRetry"), "work-inline-runs-retry");
            retryBtn.setAttribute("type", "button");
            retryBtn.onclick = () => fetchWorkItemRuns({scopeKey, itemKey, type, id: key, workspaceId, append: false, onUpdate: renderInlineRunsPanel, fallbackRuns: runs});
            return;
          }
          const runItems = Array.isArray(st.runs) ? st.runs : [];
          if (!runItems.length) {
            const emptyEl = add(panel, "p", text("runsEmpty"), "work-inline-runs-status");
            emptyEl.dataset.runsState = "empty";
            return;
          }
          const ul = add(panel, "ul", "", "work-inline-runs-list");
          for (const run of runItems) {
            const li = add(ul, "li", "", "work-inline-run-item");
            li.dataset.runId = run.run_id || "";
            const rStatus = add(li, "span", workStatusLabel(run.status), "work-run-result-badge");
            rStatus.dataset.tone = workStatusTone(run.status);
            const rAt = run.started_at || run.finished_at || run.created_at || "";
            if (rAt) {
              const rTime = add(li, "time", formatWorkRunTimestamp(rAt), "work-inline-run-time");
              rTime.setAttribute("datetime", rAt);
              rTime.title = rAt;
            }
            if (run.seat_id) add(li, "span", seatName(run.seat_id), "work-inline-run-seat");
            const rDur = run.duration_ms ? formatRoutineDuration(run.duration_ms) : "";
            if (rDur) add(li, "span", rDur, "work-inline-run-duration");
            const errPrev = workRunErrorPreview(run, run.status);
            if (errPrev) add(li, "span", errPrev, "work-inline-run-error");
            const runSrc = type === "routine" ? "?routine_id=" + enc(key) : "?case_id=" + enc(key);
            const detailPath = "/work/runs/" + enc(run.run_id) + runSrc;
            const dLink = link(li, text("runDetailLink"), detailPath, "work-inline-run-detail");
            dLink.onclick = e => {
              if (e.ctrlKey || e.metaKey || e.shiftKey || e.altKey) return;
              e.preventDefault();
              saveWorkListReturnState(appPath() + location.search, itemKey, typeof window !== "undefined" ? window.scrollY : 0, tab, owner);
              workPendingFocus = {kind: "detail", targetPath: detailPath};
              go(detailPath);
            };
          }
          const foot = add(panel, "div", "", "work-inline-runs-footer");
          if (st.nextCursor) {
            const moreBtn = add(foot, "button", st.loadingMore ? text("runsLoading") : text("runsLoadMore"), "work-inline-runs-more");
            moreBtn.setAttribute("type", "button");
            moreBtn.disabled = Boolean(st.loadingMore);
            moreBtn.onclick = () => fetchWorkItemRuns({scopeKey, itemKey, type, id: key, workspaceId, append: true, onUpdate: renderInlineRunsPanel, fallbackRuns: runs});
          }
          if (st.error) {
            const retryMore = add(foot, "button", text("runsRetry"), "work-inline-runs-retry");
            retryMore.setAttribute("type", "button");
            retryMore.onclick = () => fetchWorkItemRuns({scopeKey, itemKey, type, id: key, workspaceId, append: true, onUpdate: renderInlineRunsPanel, fallbackRuns: runs});
          }
          const totalHint = st.total > 0 ? text("runsShownOfTotal").replace("{shown}", String(runItems.length)).replace("{total}", String(st.total)) : "";
          if (totalHint) add(foot, "span", totalHint, "work-muted work-inline-runs-count");
          link(foot, text("openInTimeline") + " →", "/work/runs" + runsQuery, "work-inline-runs-timeline-link");
        };

        const panelCacheKey = workItemRunsCacheKey(scopeKey, itemKey);
        workInlinePanelUpdaters.set(panelCacheKey, renderInlineRunsPanel);

        if (isExpanded) {
          const existingState = workItemRunsState.get(panelCacheKey);
          if (!existingState || existingState.status === "error") {
            fetchWorkItemRuns({scopeKey, itemKey, type, id: key, workspaceId, append: false, onUpdate: renderInlineRunsPanel, fallbackRuns: runs});
          } else {
            renderInlineRunsPanel(runsPanel);
          }
        }
        expandBtn.onclick = () => {
          const motion = typeof NervSectionMotion !== "undefined" ? NervSectionMotion : null;
          const toggleRuns = () => {
            const nowExpanded = !expandedSet.has(itemKey);
            if (nowExpanded) expandedSet.add(itemKey);
            else expandedSet.delete(itemKey);
            persistWorkExpandedSet(scopeKey, expandedSet);
            expandBtn.setAttribute("aria-expanded", nowExpanded ? "true" : "false");
            const nextLabel = nowExpanded ? text("collapseRuns") : text("expandRuns");
            expandLabelSpan.textContent = nextLabel;
            expandBtn.setAttribute("aria-label", (title || key) + " · " + nextLabel);
            runsPanel.hidden = !nowExpanded;
            if (nowExpanded) {
              card.dataset.runsExpanded = "true";
              const ck = workItemRunsCacheKey(scopeKey, itemKey);
              const cur = workItemRunsState.get(ck);
              if (!cur || cur.status === "error") {
                fetchWorkItemRuns({scopeKey, itemKey, type, id: key, workspaceId, append: false, onUpdate: () => {
                  if (motion && typeof motion.animateHeightChange === "function" && card.isConnected) {
                    motion.animateHeightChange(card, renderInlineRunsPanel, { durationMs: 220, allowDuringFormEdit: true });
                  } else {
                    renderInlineRunsPanel();
                  }
                }, fallbackRuns: runs});
              } else {
                renderInlineRunsPanel();
              }
            } else {
              delete card.dataset.runsExpanded;
            }
          };
          if (motion && typeof motion.animateHeightChange === "function" && card.isConnected) {
            motion.animateHeightChange(card, toggleRuns, { durationMs: 220, allowDuringFormEdit: true });
          } else {
            toggleRuns();
          }
        };
        continue;
      }
      const card = add(list, "article", "", type === "run" ? "work-card work-run-card" : "work-card");
      card.dataset.workCardKey = type + ":" + key;
      if (type === "run") card.dataset.tone = workStatusTone(status);
      const info = add(card, "div", "", "work-meta");
      add(info, "strong", text(type + "s"));
      const badge = add(info, "span", workStatusLabel(status), "work-status-badge");
      badge.dataset.tone = workStatusTone(status);
      if (type === "case" && typeof renderCaseDepBadge === "function") renderCaseDepBadge(info, r);
      if (type === "case" && archived) add(info, "span", text("archived"), "work-archived-badge");
      if (seat) link(info, seatName(seat), "/companions/" + enc(seat) + "?tab=work");
      if (id) {
        const heading = add(card, "h2", title || key);
        heading.setAttribute("tabindex", "-1");
      } else {
        const source = type !== "run" ? "" : r.case_id ? "?case_id=" + enc(r.case_id) :
          r.routine_id ? "?routine_id=" + enc(r.routine_id) : "";
        const targetPath = "/work/" + type + "s/" + enc(key) + source;
        const titleLink = link(card, title || key, targetPath, "work-title");
        const itemKey = type + ":" + key;
        titleLink.dataset.workItemKey = itemKey;
        titleLink.onclick = e => {
          if (e.ctrlKey || e.metaKey || e.shiftKey || e.altKey) return;
          e.preventDefault();
          saveWorkListReturnState(appPath() + location.search, itemKey, typeof window !== "undefined" ? window.scrollY : 0, tab, owner);
          workPendingFocus = {kind: "detail", targetPath};
          go(targetPath);
        };
      }
      const timestamp = r.started_at || r.finished_at || r.created_at;
      const duration = r.duration_ms ? formatRoutineDuration(r.duration_ms) : "";
      const identityParts = [
        key && ["code", key, "work-fact-item work-fact-id"],
        r.schedule && ["span", r.schedule, "work-fact-item work-fact-schedule"],
        timestamp && ["span", timestamp, "work-fact-item work-fact-time"]
      ].filter(Boolean);
      const runtimeParts = [
        r.delegate && ["span", r.delegate, "work-fact-item work-fact-delegate"],
        r.model && ["code", r.model, "work-fact-item work-fact-model"],
        duration && ["span", duration, "work-fact-item work-fact-duration"]
      ].filter(Boolean);
      if (identityParts.length || runtimeParts.length) {
        const facts = add(card, "div", "", "work-facts");
        if (identityParts.length) {
          const idGroup = add(facts, "div", "", "work-fact-group");
          idGroup.dataset.factGroup = "identity";
          for (const [tag, val, cls] of identityParts) {
            if (!id && cls === "work-fact-item work-fact-id" && typeof createEntityLink === "function" && typeof entityRouteForId === "function" && entityRouteForId(val)) {
              idGroup.append(createEntityLink(val, {className: cls}));
            } else {
              add(idGroup, tag, val, cls);
            }
          }
        }
        if (runtimeParts.length) {
          const rtGroup = add(facts, "div", "", "work-fact-group");
          rtGroup.dataset.factGroup = "runtime";
          for (const [tag, val, cls] of runtimeParts) add(rtGroup, tag, val, cls);
        }
      }
      if (!id && type === "routine") {
        const spark = workRoutineSparkline(r, runs);
        const rViz = add(card, "div", "", "work-routine-viz");
        const dotsWrap = add(rViz, "div", "", "work-spark-dots");
        dotsWrap.setAttribute("role", "list");
        dotsWrap.setAttribute("aria-label", text("sparkRecent") + (spark.rate !== null ? " · " + text("successRate").replace("{rate}", String(spark.rate)) : ""));
        for (const d of spark.dots) {
          const dot = add(dotsWrap, "span", "", "work-spark-dot");
          dot.setAttribute("role", "listitem");
          dot.dataset.tone = d.tone;
          dot.title = [workStatusLabel(d.status), d.at].filter(Boolean).join(" · ");
          dot.setAttribute("aria-label", dot.title);
        }
        const ind = add(rViz, "div", "", "work-routine-indicators");
        if (spark.rate !== null) {
          add(ind, "span", text("successRate").replace("{rate}", String(spark.rate)) + " (" + spark.ok + "/" + spark.total + ")", "work-routine-pill");
        }
        if (r.auto_paused) {
          const ap = add(ind, "span", text("autoPaused"), "work-routine-pill");
          ap.dataset.tone = "warning";
        } else if (Number(r.consecutive_errors) >= 2) {
          const ce = add(ind, "span", text("consecutiveErrors").replace("{count}", String(r.consecutive_errors)), "work-routine-pill");
          ce.dataset.tone = "error";
        }
        if (r.next_run_at) {
          const nextDate = formatWorkDate(r.next_run_at) || r.next_run_at;
          add(ind, "span", text("nextRun") + ": " + nextDate, "work-routine-pill work-routine-next");
        }
      }
      if (!id && type === "run" && maxRunDurationMs > 0 && Number(r.duration_ms) > 0) {
        const pct = Math.max(6, Math.min(100, Math.round((Number(r.duration_ms) / maxRunDurationMs) * 100)));
        const durRow = add(card, "div", "", "work-run-duration");
        durRow.setAttribute("aria-label", text("durationCompare") + ": " + duration);
        const track = add(durRow, "span", "", "work-duration-track");
        track.setAttribute("aria-hidden", "true");
        const fill = add(track, "span", "", "work-duration-fill");
        fill.dataset.tone = workStatusTone(status);
        if (fill.style) fill.style.width = pct + "%";
        add(durRow, "span", duration, "work-duration-value");
      }
      if (!id && type === "run") {
        const errPreview = workRunErrorPreview(r, status);
        if (errPreview) {
          const errRow = add(card, "p", "", "work-run-error-preview");
          errRow.setAttribute("role", "note");
          errRow.title = errPreview;
          add(errRow, "span", text("runErrorLabel"), "work-run-error-badge");
          const errTextEl = add(errRow, "span", "", "work-run-error-text");
          if (typeof appendLinkifiedEntityText === "function") appendLinkifiedEntityText(errTextEl, errPreview);
          else errTextEl.textContent = errPreview;
        }
      }
      if (id) {
        const routineActiveNow = type === "routine" && (
          String(status || "").toLowerCase() === "running" ||
          (Array.isArray(runs) && runs.some(x => x && x.routine_id === key && String(x.status || "").toLowerCase() === "running"))
        );
        const detailFields = type === "routine"
          ? [r.prompt, r.next_run_at, r.last_summary, r.summary, r.error, r.report || r.excerpt]
          : [r.prompt, r.next_run_at, r.last_summary, r.last_error, r.summary, r.error, r.report || r.excerpt];
        for (const value of detailFields) {
          if (!value) continue;
          const p = add(card, "p", "");
          if (typeof appendLinkifiedEntityText === "function") appendLinkifiedEntityText(p, value);
          else p.textContent = value;
        }
        if (type === "routine" && r.last_error) {
          if (routineActiveNow) {
            const staleErr = add(card, "div", "", "nerv-routine-stale-error");
            staleErr.dataset.staleLastError = "true";
            add(staleErr, "span", t("work.run.previousErrorLabel", "이전 실행 오류 (현재 실행과 별개)"), "nerv-routine-stale-error-kicker");
            const p = add(staleErr, "p", "");
            if (typeof appendLinkifiedEntityText === "function") appendLinkifiedEntityText(p, r.last_error);
            else p.textContent = r.last_error;
          } else {
            const p = add(card, "p", "");
            if (typeof appendLinkifiedEntityText === "function") appendLinkifiedEntityText(p, r.last_error);
            else p.textContent = r.last_error;
          }
        }
        if (type === "case") {
          const depSlot = add(card, "div", "", "work-dep-slot");
          mountCaseDependencies(depSlot, key);
        }
      }
      const links = add(card, "div", "", "work-links");
      if (type === "run" && r.routine_id) {
        card.dataset.routineRunId = key;
        link(links, r.routine_id, "/work/routines/" + enc(r.routine_id));
      }
      if (type === "run") {
        for (const child of r.derived_case_ids || []) link(links, child, "/work/cases/" + enc(child));
      }
      if (type === "run" && r.case_id) link(links, r.case_id, "/work/cases/" + enc(r.case_id));
      if (r.source_routine_id) link(links, r.source_routine_id, "/work/routines/" + enc(r.source_routine_id));
      const attachWorkBtnIcon = (btn, iconName) => {
        if (!btn || typeof nervIcon !== "function") return btn;
        const ic = nervIcon(iconName, { size: "sm" });
        if (ic) { ic.setAttribute("slot", "icon"); btn.prepend(ic); }
        return btn;
      };
      const attachWorkLinkIcon = (el, iconName, append = false) => {
        if (!el || typeof nervIcon !== "function") return el;
        const ic = nervIcon(iconName, { size: "xs" });
        if (ic) {
          el.classList.add("nerv-icon-inline");
          if (append) el.append(ic);
          else el.prepend(ic);
        }
        return el;
      };
      for (const art of r.artifacts || r.published_docs || []) {
        if (art.uri) link(links, art.uri, buildRoutineHubLink(art), "routine-artifact-link");
        else if (/^https?:\/\//i.test(art.url || "")) {
          const doc = add(links, "a", art.title || art.url, "ext-link");
          doc.href = art.url;
          doc.rel = "noopener noreferrer";
          doc.target = "_blank";
          attachWorkLinkIcon(doc, "arrow-up-right-from-square", true);
        }
      }
      if (type === "routine" && !id && manage) {
        attachWorkLinkIcon(link(links, text("edit"), "/work/routines?edit_routine=" + enc(key) + (seat ? "&seat=" + enc(seat) : "")), "compass-drafting");
        if (manager) {
          const runBtn = attachWorkBtnIcon(add(links, "md-outlined-button", text("run")), "bolt");
          runBtn.onclick = () => runSchedulerRoutine(key);
          const toggleBtn = attachWorkBtnIcon(add(links, "md-outlined-button", text(r.enabled ? "pause" : "resume")), "clock");
          toggleBtn.onclick = () => toggleSchedulerRoutine(key, !r.enabled);
          const delBtn = attachWorkBtnIcon(add(links, "md-outlined-button", t("agents.routineDelete", "삭제")), "trash-can");
          delBtn.onclick = () => deleteSchedulerRoutine(key);
        }
      }
      if (type === "routine" && id) {
        for (const child of related) link(links, child.case_id, "/work/cases/" + enc(child.case_id));
        attachWorkLinkIcon(link(links, text("routineRuns"), "/work/runs?routine_id=" + enc(key)), "wave-pulse");
        if (r.last_run_id) link(links, r.last_run_id, "/work/runs/" + enc(r.last_run_id));
        const uri = r.last_artifact_uri || r.artifact_uri;
        if (uri) link(links, uri, buildRoutineHubLink({uri, version: r.last_artifact_version}));
        if (manage) attachWorkLinkIcon(link(links, text("edit"), "/work/routines?edit_routine=" + enc(key) + (seat ? "&seat=" + enc(seat) : "")), "compass-drafting");
        if (manage && manager) {
          attachWorkBtnIcon(add(links, "md-outlined-button", text("run")), "bolt").onclick = () => runSchedulerRoutine(key);
          attachWorkBtnIcon(add(links, "md-outlined-button", text(r.enabled ? "pause" : "resume")), "clock").onclick = () => toggleSchedulerRoutine(key, !r.enabled);
          attachWorkBtnIcon(add(links, "md-outlined-button", t("agents.routineDelete", "삭제")), "trash-can").onclick = () => deleteSchedulerRoutine(key, () => go("/work/routines"));
        }
        // CASE-NERV-1584: Mount shared chronological execution history timeline directly on Routine Detail
        if (typeof NervRunHistoryTimeline !== "undefined") {
          const timelineHost = add(card, "section", "", "work-routine-run-history");
          timelineHost.dataset.routineRunHistory = key;
          timelineHost.setAttribute("aria-label", t("work.run.historyTitle", "실행 이력"));
          const initialRuns = (Array.isArray(runs) ? runs : [])
            .filter(item => item && String(item.routine_id || "") === String(key));
          const expandedMap = new Map();
          let liveTimer = null;
          let disposed = false;

          const stopLivePoll = () => {
            if (liveTimer) {
              clearInterval(liveTimer);
              liveTimer = null;
            }
          };

          const renderTimeline = (state, list, totalCount, errMsg) => {
            if (disposed || !timelineHost.isConnected) {
              stopLivePoll();
              return;
            }
            NervRunHistoryTimeline.render(timelineHost, {
              state,
              runs: list,
              total: totalCount || list.length,
              errorMessage: errMsg,
              expandedMap,
              canManage: Boolean(manage && manager),
              onNavigate: (href) => go(href),
              onRefresh: () => loadLatestRuns(false),
              onRetryRun: () => runSchedulerRoutine(key),
              onResumeRoutine: () => toggleSchedulerRoutine(key, true)
            });
            const anyActive = list.some(it => NervRunHistoryTimeline.isRunActive(it?.status));
            if (anyActive && !liveTimer && !disposed) {
              liveTimer = setInterval(() => {
                if (disposed || !timelineHost.isConnected) {
                  stopLivePoll();
                  return;
                }
                loadLatestRuns(true);
              }, 2500);
            } else if (!anyActive) {
              stopLivePoll();
            }
          };

          const loadLatestRuns = async (silent) => {
            if (disposed) return;
            if (!silent && initialRuns.length === 0) {
              renderTimeline("loading", [], 0, "");
            }
            try {
              const qp = new URLSearchParams();
              qp.set("zone", zone || "secure");
              if (workspaceId) qp.set("workspace_id", workspaceId);
              qp.set("routine_id", key);
              qp.set("range", "all");
              qp.set("limit", "50");
              const res = await request("/api/routines/runs?" + qp.toString());
              if (disposed) return;
              const fresh = Array.isArray(res?.runs) ? res.runs : [];
              renderTimeline("ready", fresh, Number(res?.total || fresh.length), "");
            } catch (err) {
              if (disposed) return;
              renderTimeline("error", initialRuns, initialRuns.length, err?.message || "");
            }
          };

          if (initialRuns.length > 0) {
            renderTimeline("ready", initialRuns, Number(history?.runs_total || initialRuns.length), "");
          } else {
            loadLatestRuns(false);
          }

          if (typeof onPageCleanup === "function") {
            onPageCleanup(() => {
              disposed = true;
              stopLivePoll();
            });
          }
        }
      }
    }
    if (!id && isTimeline && history.next_cursor && (history.items || (!params.has("case_id") && params.get("type") !== "case"))) {
      const next = new URLSearchParams(params);
      next.set("cursor", history.next_cursor);
      if (!history.items) next.set("type", "routine");
      link(wrap, text("more"), appPath() + "?" + next);
    }
  }

  // CASE-NERV-1276: Register Work (cases/routines/runs) as an independent Feature Plugin module
  // injecting canonical path normalization, work sub-routing, dock case bindings, and cleanup.
  if (typeof NervExtensionRegistry !== "undefined") {
    NervExtensionRegistry.attachFeatureModule("cases", {
      routeHooks: {
        canonicalize: canonicalWorkPath
      },
      resolveWorkRoute: workRoute,
      loadScreenWork: loadScreenWithWork,
      wrapRenderer: workRenderer,
      onSnapshot({ body, detail, sameRoute, ctx }) {
        const bindings = new Map((body?.cases || []).filter(c => c.assigned_seat && c.assigned_session).map(c => [c.case_id, c]));
        if (ctx?.state?.setDockCaseBindings) ctx.state.setDockCaseBindings(bindings);
        else dockCaseBindings = bindings;
        const assigned = detail && bindings.get(detail)?.assigned_seat;
        const activeDockSeat = ctx?.state?.getDockSeatId ? ctx.state.getDockSeatId() : dockSeatId;
        const availableSeats = ctx?.state?.getDockSeats ? ctx.state.getDockSeats() : dockSeats;
        const dockInput = ctx?.ui?.$("dock-input") || $("dock-input");
        const dockSeatEl = ctx?.ui?.$("dock-seat") || $("dock-seat");
        if (!sameRoute && assigned && assigned !== activeDockSeat && dockInput && !dockInput.value && availableSeats.some(st => st.seat_id === assigned) && dockSeatEl) {
          dockSeatEl.value = assigned;
          dockSeatEl.dispatchEvent(new Event("change"));
        }
        if (ctx?.state?.syncDockDestination) ctx.state.syncDockDestination();
        else if (typeof syncDockDestination === "function") syncDockDestination();
      },
      onDeactivate(ctx) {
        if (ctx?.state?.setDockCaseBindings) ctx.state.setDockCaseBindings(new Map());
        else if (typeof dockCaseBindings !== "undefined") dockCaseBindings = new Map();
        ctx?.state?.clearPendingAsyncCases?.();
        ctx?.state?.syncDockDestination?.();
      }
    });
  }
