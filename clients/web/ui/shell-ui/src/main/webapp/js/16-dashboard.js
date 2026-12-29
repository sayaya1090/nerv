  // Dashboard reads use the same authorization, ETags and cancellation as the detail screens.
  async function loadDashboard(scope, options) {
    const reads = {cases: "cases" + scope + "&dashboard=1", routines: "routines/runs" + scope + "&range=7d&limit=100",
      releases: "releases" + scope + "&async=1&dashboard=1"};
    if (menus.some(m => m.id === "inbox")) reads.inbox = "inbox" + scope;
    if (!menus.length || menus.some(m => m.id === "agents")) reads.agents = "agents" + scope;
    const snapshot = {errors: []};
    const indicator = document.getElementById("dash-sync");
    if (indicator) indicator.textContent = t("dashboard.loading", "Refreshing…");
    await Promise.all(Object.entries(reads).map(async ([key, path]) => {
      try {
        const body = await request("/api/" + path, options);
        if ((body.zone && body.zone !== zone) || (workspaceID && body.workspace_id && body.workspace_id !== workspaceID)) {
          throw new Error("Scope changed");
        }
        const rows = key === "inbox" && !body.items && body.remote_requests ? [] : body[key === "inbox" ? "items" : key];
        if (rows !== null && !Array.isArray(rows)) throw new Error("Invalid projection");
        snapshot[key] = rows || [];
        if (key === "routines") {
          snapshot.runs = body.runs || [];
          snapshot.seats = body.seats || [];
        }
        if (key === "cases" && body.seats) snapshot.caseSeats = body.seats;
        if (key === "releases") {
          snapshot.warnings = body.unmerged_backmerge_warnings || [];
          snapshot.external_refreshing = body.external_refreshing;
        }
        if (key === "agents") {
          const rawWorkloads = Array.isArray(body.companion_workloads) ? body.companion_workloads : [];
          const activeRuns = Array.isArray(body.active_runs) ? body.active_runs : [];
          snapshot.companion_workloads = attachActiveRunOutputsToWorkloads(rawWorkloads, activeRuns);
          if (body.zone) snapshot.agentsZone = body.zone;
          if (body.workspace_id) snapshot.agentsWorkspaceId = body.workspace_id;
        }
      } catch (err) {
        if (err?.status === 401 || err?.name === "AbortError") throw err;
        snapshot.errors.push(key);
      }
    }));
    snapshot.at = Date.now();
    return snapshot;
  }

  // CASE-NERV-1061: Shared companion display ordering & in-place workload matrix for /dashboard
  const DASH_WORKLOAD_ORDER_PREFIX = "nerv.companion_order.";
  const dashWorkloadState = {
    range: "7d",
    mobileStatus: "all",
    orderEditMode: false,
    draggingSeatId: null,
    scopeKey: "",
    customOrder: [],
    lastSeatIds: [],
    expandedDecks: new Set(),
    animatingExpandDecks: new Set(),
    animatingRestackDecks: new Set(),
    rowHeadSigs: new Map(),
    cellSigs: new Map(),
    cellOutputSigs: new Map(),
    lastWorkloads: [],
    lastSeatFilter: "",
    panelEl: null
  };

  function dashWorkloadScopeKey(z, ws) {
    const zz = String(z || "").trim() || "default";
    const ww = String(ws || "").trim() || "default";
    return zz + "." + ww;
  }

  function loadDashCompanionOrder(scopeKey) {
    const out = [];
    try {
      if (typeof localStorage === "undefined") return out;
      const raw = localStorage.getItem(DASH_WORKLOAD_ORDER_PREFIX + scopeKey);
      if (!raw || !raw.trim()) return out;
      const parsed = JSON.parse(raw);
      if (!Array.isArray(parsed)) return out;
      const seen = new Set();
      for (const item of parsed) {
        if (typeof item !== "string") continue;
        const s = item.trim();
        if (s && !seen.has(s)) {
          seen.add(s);
          out.push(s);
        }
      }
    } catch (_) {
      // Ignore storage errors or malformed data
    }
    return out;
  }

  function saveDashCompanionOrder(scopeKey, order) {
    try {
      if (typeof localStorage === "undefined") return;
      localStorage.setItem(DASH_WORKLOAD_ORDER_PREFIX + scopeKey, JSON.stringify(order));
    } catch (_) {
      // Ignore storage quota/privacy mode errors
    }
  }

  function clearDashCompanionOrder(scopeKey) {
    try {
      if (typeof localStorage === "undefined") return;
      localStorage.removeItem(DASH_WORKLOAD_ORDER_PREFIX + scopeKey);
    } catch (_) {
      // Ignore storage errors
    }
  }

  function sortDashWorkloads(rows, customOrder) {
    const rank = new Map();
    if (Array.isArray(customOrder)) {
      for (let i = 0; i < customOrder.length; i++) {
        const sid = String(customOrder[i] || "").trim();
        if (sid && !rank.has(sid)) rank.set(sid, i);
      }
    }
    return [...rows].sort((a, b) => {
      const sa = String(a?.seat_id || "");
      const sb = String(b?.seat_id || "");
      const ra = rank.has(sa) ? rank.get(sa) : Number.MAX_SAFE_INTEGER;
      const rb = rank.has(sb) ? rank.get(sb) : Number.MAX_SAFE_INTEGER;
      if (ra !== rb) return ra - rb;
      return sa < sb ? -1 : (sa > sb ? 1 : 0);
    });
  }

  function deduplicateDashWorkloadBuckets(wl) {
    const rawCurrent = Array.isArray(wl?.current_work) ? wl.current_work.filter(x => x && typeof x === "object") : [];
    const rawRecent = Array.isArray(wl?.recent_work) ? wl.recent_work.filter(x => x && typeof x === "object") : [];
    const rawUpcoming = Array.isArray(wl?.upcoming_work) ? wl.upcoming_work.filter(x => x && typeof x === "object") : [];
    const seenCaseIds = new Set();
    const currentItems = [];
    for (const item of rawCurrent) {
      if (item.kind === "case") {
        const cid = String(item.id || "");
        if (cid && seenCaseIds.has(cid)) continue;
        if (cid) seenCaseIds.add(cid);
      }
      currentItems.push(item);
    }
    let removedRecent = 0;
    const recentItems = [];
    for (const item of rawRecent) {
      if (item.kind === "case") {
        const cid = String(item.id || "");
        if (cid && seenCaseIds.has(cid)) { removedRecent++; continue; }
        if (cid) seenCaseIds.add(cid);
      }
      recentItems.push(item);
    }
    let removedUpcoming = 0;
    const upcomingItems = [];
    for (const item of rawUpcoming) {
      if (item.kind === "case") {
        const cid = String(item.id || "");
        if (cid && seenCaseIds.has(cid)) { removedUpcoming++; continue; }
        if (cid) seenCaseIds.add(cid);
      }
      upcomingItems.push(item);
    }
    const rawRecentTotal = Math.max(rawRecent.length, Number(wl?.recent_total) || 0);
    const rawUpcomingTotal = Math.max(rawUpcoming.length, Number(wl?.upcoming_total) || 0);
    return {
      upcomingItems,
      currentItems,
      recentItems,
      upcomingTotal: Math.max(upcomingItems.length, rawUpcomingTotal - removedUpcoming),
      recentTotal: Math.max(recentItems.length, rawRecentTotal - removedRecent)
    };
  }

  function normalizeDashWorkloadOutputSnippet(raw) {
    if (raw == null) return "";
    let s = String(raw).replace(/\r\n?/g, "\n");
    // Strip fenced code block markers and markdown noise
    const lines = s.split("\n")
      .map(line => line.trim())
      .filter(line => line && !/^```/.test(line) && !/^---+$/.test(line))
      .map(line => line
        .replace(/^#{1,6}\s+/, "")
        .replace(/^[>*+-]\s+/, "")
        .replace(/`([^`]+)`/g, "$1")
        .replace(/\*\*([^*]+)\*\*/g, "$1")
        .replace(/__([^_]+)__/g, "$1")
        .replace(/\s+/g, " ")
        .trim())
      .filter(Boolean);
    if (!lines.length) return "";
    // Use the most recent 1-2 lines so live streaming progress is immediately visible
    const tail = lines.slice(-2).join(" · ");
    const compact = tail.replace(/\s+/g, " ").trim();
    return compact.length > 180 ? (compact.slice(0, 179).trimEnd() + "…") : compact;
  }

  function resolveDashWorkloadItemOutput(item) {
    if (!item || typeof item !== "object") return "";
    return normalizeDashWorkloadOutputSnippet(
      item.latest_output || item.output_preview || item.output_headline || ""
    );
  }

  function attachActiveRunOutputsToWorkloads(workloads, activeRuns) {
    if (!Array.isArray(workloads) || !workloads.length || !Array.isArray(activeRuns) || !activeRuns.length) {
      return workloads;
    }
    const bySeatAndId = new Map();
    const bySeatRuns = new Map();
    for (const run of activeRuns) {
      if (!run || typeof run !== "object") continue;
      const sid = String(run.seat_id || "").trim();
      const rawOut = String(run.latest_output || run.output_headline || "").trim();
      if (!sid || !rawOut) continue;
      if (!bySeatRuns.has(sid)) bySeatRuns.set(sid, []);
      bySeatRuns.get(sid).push(rawOut);
      const cid = String(run.case_id || "").trim();
      const tid = String(run.task_id || "").trim();
      const rid = String(run.run_id || "").trim();
      if (cid) bySeatAndId.set(sid + "|" + cid, rawOut);
      if (tid) {
        bySeatAndId.set(sid + "|" + tid, rawOut);
        if (tid.startsWith("routine:")) bySeatAndId.set(sid + "|" + tid.slice("routine:".length), rawOut);
      }
      if (rid) bySeatAndId.set(sid + "|" + rid, rawOut);
    }
    if (!bySeatRuns.size) return workloads;
    return workloads.map(wl => {
      if (!wl || !Array.isArray(wl.current_work) || !wl.current_work.length) return wl;
      const sid = String(wl.seat_id || "").trim();
      const seatRuns = bySeatRuns.get(sid) || [];
      let changed = false;
      const nextCurrent = wl.current_work.map(it => {
        if (!it || it.latest_output || it.output_preview || it.output_headline) return it;
        const id = String(it.id || "").trim();
        const matched = bySeatAndId.get(sid + "|" + id) || (seatRuns.length === 1 ? seatRuns[0] : "");
        if (!matched) return it;
        changed = true;
        return { ...it, latest_output: matched };
      });
      return changed ? { ...wl, current_work: nextCurrent } : wl;
    });
  }

  function dashWorkloadOutputSig(colKey, cellItems) {
    if (colKey !== "running" || !cellItems || !cellItems.length) return "";
    return cellItems.map(it => `${it.id || ""}:${resolveDashWorkloadItemOutput(it)}`).join("|");
  }

  function patchDashWorkloadCellOutputsInPlace(td, colKey, cellItems) {
    if (colKey !== "running" || !td || !cellItems || !cellItems.length) return;
    const cards = Array.from(td.querySelectorAll(".workload-kcard"));
    if (!cards.length) return;
    for (let i = 0; i < cards.length && i < cellItems.length; i++) {
      const card = cards[i];
      const item = cellItems[i];
      const snippet = resolveDashWorkloadItemOutput(item);
      let outEl = card.querySelector(".workload-kcard-output");
      if (snippet) {
        card.setAttribute("data-has-output", "true");
        if (!outEl) {
          outEl = document.createElement("div");
          outEl.className = "workload-kcard-output";
          const meta = card.querySelector(".workload-kcard-meta");
          const foot = card.querySelector(".workload-deck-footer");
          const anchor = meta || foot || null;
          if (anchor && anchor.parentElement === card) card.insertBefore(outEl, anchor);
          else card.append(outEl);
        }
        dashSetTextIfChanged(outEl, snippet);
        if (outEl.title !== snippet) outEl.title = snippet;
      } else {
        card.setAttribute("data-has-output", "false");
        if (outEl) outEl.remove();
      }
    }
  }

  function dashWorkloadCellSig(cellItems) {
    if (!cellItems || !cellItems.length) return "";
    return cellItems.map(it => {
      let s = JSON.stringify([it.progress,it.queue_position]) + `${it.kind || ""}:${it.id || ""}@${it.status || ""}~${it.title || ""}|${it.at || ""}`;
      const tt = Number(it.todo_total) || 0;
      if (tt > 0) s += `#${Number(it.todo_current_index) || 0}/${tt}:${it.todo_current_title || ""}`;
      return s;
    }).join(",");
  }

  function dashCompactIsoStamp(iso) {
    const s = String(iso || "").trim();
    if (s.length >= 16 && s[10] === "T") return s.slice(5, 10) + " " + s.slice(11, 16);
    return s;
  }

  function dashSetTextIfChanged(el, text) {
    if (!el) return;
    const safe = text == null ? "" : String(text);
    if (el.textContent !== safe) el.textContent = safe;
  }

  function dashCssEscapeAttr(raw) {
    return String(raw || "").replace(/\\/g, "\\\\").replace(/"/g, "\\\"");
  }

  const dashKinds = ["running", "delayed", "failed", "scheduled"];
  const DASH_RELEASE_BLOCKER_LIMIT = 2;
  function summarizeDashReleaseBlockers(r, mergeLabel) {
    const items = [];
    if (r?.back) {
      const line = [mergeLabel || "Back-merge", r.back, r.reason].filter(Boolean).join(" · ");
      if (line) items.push(line);
    }
    for (const reason of (r?.blockers || [])) {
      const line = String(reason || "").trim();
      if (line && !items.includes(line)) items.push(line);
    }
    const visible = items.slice(0, DASH_RELEASE_BLOCKER_LIMIT);
    const hiddenCount = Math.max(0, items.length - visible.length);
    return {visible, hiddenCount, total: items.length};
  }
  const dashTime = value => Date.parse(value) || 0;
  const dashStamp = value => value ? new Date(value).toLocaleString(lang, {month:"short", day:"numeric", hour:"2-digit", minute:"2-digit"}) : "—";
  const dashText = key => t("dashboard." + key, key);
  function formatDashActionMeta(item) {
    if (!item) return "";
    const parts = [];
    if (item.count > 1) {
      parts.push(dashText("repeatCount").replace("{count}", String(item.count)));
    }
    if (item.last) {
      const timeLabel = item.timeKind === "requested" ? dashText("requestedAt") : dashText("lastOccurred");
      parts.push(timeLabel + " " + dashStamp(item.last));
    }
    return parts.join(" · ");
  }
  const dashCase = id => (menus.some(m => m.path === "/work") ? "/work/cases/" : "/cases/") + encodeURIComponent(id);
  const dashRelease = id => "/releases/" + encodeURIComponent(id);
  function dashRun(type, path, runId) {
    const run = encodeURIComponent(runId);
    return menus.some(m => m.path === "/work") ? "/work/runs/" + run
      : path + (type === "case" ? "?tab=runs&run=" : "?run=") + run;
  }
  function dashboardReleaseStages(row) {
    const r = row?.release || {};
    const names = [];
    const seen = new Set();
    const pushName = s => { if (s && !seen.has(s)) { seen.add(s); names.push(s); } };
    for (const [stage, ups] of Object.entries(r.stage_upstreams || {})) {
      for (const up of (Array.isArray(ups) ? ups : [ups])) pushName(up);
      pushName(stage);
    }
    for (const stage of Object.keys(r.stage_states || {})) pushName(stage);
    for (const [stage, up] of Object.entries(row?.blocking_upstreams || {})) { pushName(up); pushName(stage); }
    for (const stage of Object.keys(row?.stage_readiness || {})) pushName(stage);
    for (const rec of r.deployment_receipts || []) pushName(rec.stage_id || rec.environment);
    return names.map(stage => {
      const state = String(r.stage_states?.[stage] || "").toLowerCase();
      const hasReceipt = (r.deployment_receipts || []).some(rec => (rec.stage_id || rec.environment) === stage);
      const upstreamBlocked = Boolean(row?.blocking_upstreams?.[stage]);
      const readinessBlockers = row?.stage_readiness?.[stage]?.blockers || [];
      let tone = "pending";
      if (["deploy_failed", "rollback_failed", "failed"].includes(state)) tone = "failed";
      else if (upstreamBlocked || readinessBlockers.length || state === "blocked" || state === "rolled_back") tone = "blocked";
      else if (state === "released" || state === "verified" || state === "passed" || hasReceipt) tone = "done";
      else if (state === "testing" || state === "deploying" || state === "active" || state === "running") tone = "active";
      return {
        stage,
        state: state || (hasReceipt ? "released" : upstreamBlocked ? "blocked" : "pending"),
        tone,
        path: "/releases/stages/" + encodeURIComponent(stage)
      };
    });
  }
  function dashboardModel(data, currentZone, workspace, filters) {
    const visible = item => item && (!item.zone || item.zone === currentZone) &&
      (!workspace || !item.workspace_id || item.workspace_id === workspace);
    const cases = new Map((data.cases || []).filter(c => visible(c) && !c.archived).map(c => [c.case_id, c]));
    const releases = new Map((data.releases || []).filter(row => visible(row.release)).map(row => [row.release.release_id, row]));
    const actions = new Map(), work = new Map(), deployed = new Map(), pipeline = [];
    const owners = new Set();
    const delayed = at => at && data.at - at >= 15 * 60000;
    function action(target, cause, rank, label, reason, next, path, first, last = first, count = 1, stage = "", timeKind = "occurred") {
      const key = JSON.stringify([target, cause]);
      const prev = actions.get(key);
      if (prev) {
        prev.count += count;
        if (first && (!prev.first || first < prev.first)) prev.first = first;
        prev.last = Math.max(prev.last, last);
        prev.rank = Math.min(prev.rank, rank);
      } else actions.set(key, {target, rank, label, reason, next, path, first, last, count, stage, timeKind});
    }
    function flow(type, id, title, owner, status, at, path, run) {
      if (owner) owners.add(owner);
      if ((filters.type && filters.type !== type) || (filters.seat_id && filters.seat_id !== owner)) return;
      const key = type + "/" + id;
      work.set(key, {type, id, title, owner, status, at, path, run});
    }
    const decisions = new Set(), awaiting = new Set();
    for (const d of data.inbox || []) {
      if (!visible(d) || d.resolved || !d.decision_id) continue;
      const id = d.case_id || d.ref_id || d.decision_id;
      const decision = JSON.stringify([id, d.decision_id]);
      if (decisions.has(decision)) continue;
      decisions.add(decision);
      const c = cases.get(d.case_id);
      if (d.case_id && !c && !d.zone) continue;
      if (d.case_id) awaiting.add(d.case_id);
      const at = dashTime(d.requested_at || d.created_at || c?.dashboard?.requested?.[d.decision_id]);
      const cause = [d.kind, d.headline, d.blocking_impact].join("/");
      action(id, cause, d.risk_tier === "high" ? 1 : d.blocking_case ? 2 : 3,
        dashText("approval"), [d.headline, d.blocking_impact].filter(Boolean).join(" · ") || d.kind,
        dashText("review"), "/inbox?decision=" + encodeURIComponent(d.decision_id), at, at, 1, "", "requested");
    }
    for (const [id, c] of cases) {
      const target = c.verification_target, meta = c.dashboard || {};
      const progress = c.progress || {};
      if (progress.history) continue;
      const releaseRow = releases.get(target?.release_id);
      const upstream = releaseRow?.blocking_upstreams?.[target?.stage_id];
      const outputs = (c.recent_outputs || []).filter(o => visible(o) && o.case_id === id)
        .sort((a,b) => dashTime(b.created_at) - dashTime(a.created_at));
      const active = (c.active_runs || []).find(r => visible(r) && (!r.case_id || r.case_id === id));
      const recent = outputs[0];
      const at = dashTime(active?.updated_at || active?.started_at || recent?.created_at || meta.last_at);
      const failed = recent && ["failed","interrupted","incomplete"].includes(recent.status);
      const open = !["closed","verified"].includes(c.state) && !c.aborted;
      const blocked = open && (["blocked","review"].includes(progress.state) || meta.held || meta.checked || c.state === "at_risk" || c.state === "blocked" || (c.state === "blocked_on_decision" && !awaiting.has(id)) || c.retry_blocker);
      if (blocked) {
        const reason = [
          progress.owner, progress.target, progress.reason,
          meta.checked && target ? target.stage_id + " · " + meta.checked + " " + dashText("checks") : "",
          upstream ? upstream + " · " + dashText("prerequisite") : "",
          c.retry_blocker || (meta.held ? dashText("held") : ""), failed && recent.headline, c.goal
        ].filter(Boolean).join(" · ");
        const next = progress.next || [upstream && dashText("finishStage"), meta.held ? dashText("resume") : dashText("inspect")].filter(Boolean).join(" · ");
        action(id, "blocked", meta.checked ? 1 : 2, dashText("blocked"), reason, next, dashCase(id) + (target ? "?tab=runs" : ""),
          dashTime(meta.first_at || meta.last_at) || at, dashTime(meta.last_at) || at, meta.attempts || 1,
          upstream ? "/releases/stages/" + encodeURIComponent(upstream) : "");
      } else if (open && !active && failed && !["waiting","queued","ready","decision"].includes(progress.state)) {
        const cause = recent.runtime_error || recent.headline || recent.status;
        const streak = [];
        for (const o of outputs) {
          if (o.status !== recent.status || (o.runtime_error || o.headline || o.status) !== cause) break;
          streak.push(o);
        }
        action(id, cause, 2, dashText("executionFailed"), cause, recent.run_id ? dashText("history") : dashText("inspect"),
          recent.run_id ? dashRun("case", dashCase(id), recent.run_id) : dashCase(id),
          dashTime(streak.at(-1).created_at), at, streak.length);
      }
      const running = active;
      const status = running ? delayed(at) ? "delayed" : "running" : open && c.queued ? "scheduled" :
        !["ready","waiting","decision"].includes(progress.state) && failed && data.at - at < 7 * 86400000 ? "failed" : "";
      if (status) flow("case", id, c.goal, active?.seat_id || c.assigned_seat, status, at, dashCase(id), active?.run_id || recent?.run_id);
    }
    const runs = new Map((data.runs || []).filter(visible).map(r => [r.run_id, r]));
    for (const rt of new Map((data.routines || []).filter(visible).map(r => [r.id,r])).values()) {
      const run = runs.get(rt.last_run_id);
      const running = rt.last_status === "running";
      // last_run_at still describes the previous completion while a new run is active.
      const at = dashTime(running ? run?.started_at : run?.finished_at || rt.last_run_at);
      const failure = rt.auto_paused || ["error","failed","backoff"].includes(rt.last_status) || rt.consecutive_errors > 0;
      const path = (menus.some(m => m.path === "/work") ? "/work/routines/" : "/routines/") + encodeURIComponent(rt.id);
      if (failure && !running) {
        const history = [...runs.values()].filter(r => r.routine_id === rt.id)
          .sort((a,b) => dashTime(b.started_at) - dashTime(a.started_at));
        const streak = [];
        for (const record of history) {
          if (!record.error || record.error !== rt.last_error || streak.length >= rt.consecutive_errors) break;
          streak.push(record);
        }
        action(rt.id, rt.last_error || rt.last_status, rt.auto_paused ? 1 : 2,
          dashText("executionFailed"), rt.title + " · " + (rt.last_error || rt.last_status),
          rt.auto_paused ? dashText("resume") : run ? dashText("history") : dashText("inspect"),
          !rt.auto_paused && run ? dashRun("routine", path, run.run_id) : path,
          dashTime(streak.at(-1)?.started_at) || at, at, streak.length || 1);
      }
      const status = running ? delayed(at) ? "delayed" : "running" :
        failure && data.at - at < 7 * 86400000 ? "failed" : rt.enabled && !rt.auto_paused && rt.next_run_at ? "scheduled" : "";
      if (status) flow("routine", rt.id, rt.title, rt.seat_id, status,
        status === "scheduled" ? dashTime(rt.next_run_at) : at, path, status === "scheduled" ? "" : rt.last_run_id);
    }
    for (const [id, row] of releases) {
      const r = row.release, path = dashRelease(id);
      const receipts = r.deployment_receipts || [];
      // Legacy single-stage releases may predate receipts. Only use a recorded deployment,
      // never the candidate of a testing plan or the scheduled release date.
      const legacy = !receipts.length && r.deployment?.deployed_at && ["released","rolled_back"].includes(r.state)
        ? [{stage_id:r.project_id, environment:r.deployment.environment, deployed_at:r.deployment.deployed_at, version:r.version}] : [];
      for (const receipt of receipts.length ? receipts : legacy) {
        const stage = receipt.stage_id || receipt.environment;
        const key = JSON.stringify([r.target_repo_id, stage]);
        const rolled = r.stage_states?.[stage] === "rolled_back" || (r.state === "rolled_back" && (!r.project_id || r.project_id === stage));
        const at = dashTime((rolled && r.deployment?.rolled_back_at) || receipt.deployed_at);
        if (!deployed.has(key) || deployed.get(key).at < at) {
          const rollbackRef = r.stage_rollouts?.find(s => s.stage_id === stage)?.rollback_sha || r.deployment?.rollback_sha;
          const version = rolled ? rollbackRef || dashText("unknown") : receipt.version || receipt.candidate_sha;
          deployed.set(key,{stage:[r.target_repo_id,stage].filter(Boolean).join(" · "), at, path, version, rollback:rolled});
        }
      }
      if (row.archived && !row.back_merge) continue;
      const bm = row.back_merge || r.back_merge;
      const warning = data.warnings?.find(w => w.release_id === id);
      const blockers = [...(row.readiness?.blockers || [])];
      for (const [stage,up] of Object.entries(row.blocking_upstreams || {})) blockers.push(stage + " ← " + up + " · " + dashText("prerequisite"));
      for (const [stage, report] of Object.entries(row.stage_readiness || {})) {
        for (const reason of report.blockers || []) blockers.push(stage + " · " + reason);
      }
      for (const m of r.test_schedule || []) {
        if (["failed","blocked"].includes(m.status)) blockers.push((m.title || m.milestone_id) + " · " + m.status);
      }
      const back = bm?.status || (warning ? dashText("unmerged") : "");
      const failedStages = Object.entries(r.stage_states || {}).filter(([,state]) => ["deploy_failed","rollback_failed"].includes(state));
      for (const [stage,state] of failedStages) blockers.push(stage + " · " + state);
      const failed = failedStages.length || ["deploy_failed","rollback_failed"].includes(r.state);
      const blocked = ["blocked","failed"].includes(back);
      const at = dashTime(r.updated_at || r.deployment?.rolled_back_at || r.deployment?.rollout?.requested_at || r.deployment?.deployed_at);
      if (failed || blocked) action(id, failed ? r.state : back, 0, failed ? dashText("deployFailed") : dashText("mergeFailed"),
        failed ? r.deployment?.rollout?.error || r.deployment?.rollback_reason || blockers.join(" · ") || r.state : bm.reason || back,
        bm?.next_action || dashText("inspectRelease"), blocked && bm.case_id ? dashCase(bm.case_id) : path, at, at, blocked ? bm.attempts || 1 : 1);
      if (r.state !== "released" || back || failed) {
        pipeline.push({id,path,version:r.version,state:r.state,sha:r.deployment?.candidate_sha,
          readiness:row.readiness,back, blockers:[...new Set(blockers)], reason:bm?.reason || warning?.message,
          stages: dashboardReleaseStages(row)});
      }
    }
    const workList = [...work.values()];
    return {actions:[...actions.values()].sort((a,b) => a.rank-b.rank || (a.first || Infinity)-(b.first || Infinity)),
      work:workList, owners:[...owners].sort(), deployed:[...deployed.values()], pipeline};
  }

  function mountDashWorkloadShell(root) {
    dashWorkloadState.rowHeadSigs.clear();
    dashWorkloadState.cellSigs.clear();
    const sec = document.createElement("section");
    sec.id = "companion-workloads-panel";
    sec.className = "squad-matrix companion-workloads-panel workload-matrix";
    sec.setAttribute("data-mobile-status", dashWorkloadState.mobileStatus);
    sec.setAttribute("data-order-edit", dashWorkloadState.orderEditMode ? "true" : "false");
    root.append(sec);

    const head = document.createElement("header");
    head.className = "panel-head workload-panel-head";
    sec.append(head);

    const titles = document.createElement("div");
    head.append(titles);
    const eyebrow = document.createElement("p");
    eyebrow.className = "eyebrow";
    eyebrow.textContent = "COMPANION WORKLOADS";
    titles.append(eyebrow);
    const titleEl = document.createElement("h3");
    titleEl.setAttribute("data-workload-title", "true");
    titleEl.textContent = t("agents.workloadTitle", "컴패니언 업무 현황");
    titles.append(titleEl);
    const subEl = document.createElement("span");
    subEl.className = "panel-sub";
    subEl.setAttribute("data-workload-subtitle", "true");
    subEl.textContent = t("agents.workloadSubtitle", "각 컴패니언의 최근 활동량, 수행 중·완료 작업 및 예정된 케이스·루틴을 한눈에 확인합니다.");
    titles.append(subEl);

    const headControls = document.createElement("div");
    headControls.className = "workload-head-controls";
    head.append(headControls);

    const orderToolbar = document.createElement("div");
    orderToolbar.className = "workload-order-toolbar";
    headControls.append(orderToolbar);

    const editOrderBtn = document.createElement("md-outlined-button");
    editOrderBtn.id = "workload-order-edit-btn";
    editOrderBtn.className = "workload-order-edit-btn";
    editOrderBtn.setAttribute("aria-pressed", dashWorkloadState.orderEditMode ? "true" : "false");
    editOrderBtn.textContent = t("agents.workloadOrderEdit", "순서 편집");
    editOrderBtn.addEventListener("click", evt => {
      evt.preventDefault();
      dashWorkloadState.orderEditMode = !dashWorkloadState.orderEditMode;
      reconcileDashWorkloadMatrix(sec, dashWorkloadState.lastWorkloads, dashWorkloadState.scopeKey, dashWorkloadState.lastSeatFilter);
    });
    orderToolbar.append(editOrderBtn);

    const resetOrderBtn = document.createElement("md-text-button");
    resetOrderBtn.id = "workload-order-reset-btn";
    resetOrderBtn.className = "workload-order-reset-btn";
    resetOrderBtn.textContent = t("agents.workloadOrderReset", "기본 순서");
    resetOrderBtn.setAttribute("hidden", "");
    resetOrderBtn.addEventListener("click", evt => {
      evt.preventDefault();
      const {zone: z, workspaceId: ws} = dashWorkloadScopeParts();
      if (typeof CompanionOrderStore !== "undefined") {
        CompanionOrderStore.reset(z, ws).then(() => {
          dashWorkloadState.customOrder = CompanionOrderStore.snapshot(z, ws).seat_ids;
          if (sec.isConnected) reconcileDashWorkloadMatrix(sec, dashWorkloadState.lastWorkloads, dashWorkloadState.scopeKey, dashWorkloadState.lastSeatFilter);
        });
      } else {
        clearDashCompanionOrder(dashWorkloadState.scopeKey);
        dashWorkloadState.customOrder = [];
      }
      reconcileDashWorkloadMatrix(sec, dashWorkloadState.lastWorkloads, dashWorkloadState.scopeKey, dashWorkloadState.lastSeatFilter);
    });
    if (typeof CompanionOrderStore !== "undefined") {
      const unsubDashOrder = CompanionOrderStore.subscribe(() => {
        if (dashWorkloadState.panelEl && dashWorkloadState.panelEl.isConnected) {
          reconcileDashWorkloadMatrix(dashWorkloadState.panelEl, dashWorkloadState.lastWorkloads, dashWorkloadState.scopeKey, dashWorkloadState.lastSeatFilter);
        }
      });
      if (typeof onPageCleanup === "function") onPageCleanup(unsubDashOrder);
    }
    orderToolbar.append(resetOrderBtn);

    const rangeGroup = document.createElement("md-chip-set");
    rangeGroup.className = "workload-range-toggle";
    rangeGroup.setAttribute("role", "group");
    rangeGroup.setAttribute("aria-label", t("agents.workloadRangeAria", "집계 기간 선택"));
    for (const [rKey, rLbl] of [
      ["24h", t("agents.workloadRange24h", "최근 24시간")],
      ["7d", t("agents.workloadRange7d", "최근 7일")]
    ]) {
      const btn = document.createElement("md-filter-chip");
      const isSel = rKey === dashWorkloadState.range;
      btn.setAttribute("label", rLbl);
      btn.className = "workload-range-btn" + (isSel ? " is-active" : "");
      btn.setAttribute("data-workload-range", rKey);
      btn.setAttribute("aria-pressed", isSel ? "true" : "false");
      if (isSel) {
        btn.selected = true;
        btn.setAttribute("selected", "");
      }
      btn.addEventListener("click", evt => {
        evt.preventDefault();
        if (rKey === dashWorkloadState.range) {
          btn.selected = true;
          btn.setAttribute("selected", "");
          return;
        }
        dashWorkloadState.range = rKey;
        reconcileDashWorkloadMatrix(sec, dashWorkloadState.lastWorkloads, dashWorkloadState.scopeKey, dashWorkloadState.lastSeatFilter);
      });
      rangeGroup.append(btn);
    }
    headControls.append(rangeGroup);

    const mobileFilterBar = document.createElement("md-chip-set");
    mobileFilterBar.className = "workload-mobile-filters";
    mobileFilterBar.setAttribute("role", "group");
    mobileFilterBar.setAttribute("aria-label", t("agents.workloadTitle", "컴패니언 업무 현황"));
    for (const [fKey, fLbl, fTone] of [
      ["all", t("agents.filterAll", "전체"), "neutral"],
      ["running", t("agents.workloadColRunning", "진행 중"), "active"],
      ["queued", t("agents.workloadColQueued", "대기"), "warn"],
      ["done", t("agents.workloadColDone", "완료"), "done"]
    ]) {
      const btn = document.createElement("md-filter-chip");
      const isAct = fKey === dashWorkloadState.mobileStatus;
      btn.setAttribute("label", fLbl + " (0)");
      btn.className = "workload-mobile-filter-btn" + (isAct ? " is-active" : "");
      btn.setAttribute("data-workload-mobile-filter", fKey);
      btn.setAttribute("data-tone", fTone);
      if (isAct) {
        btn.selected = true;
        btn.setAttribute("selected", "");
      }
      btn.addEventListener("click", () => {
        dashWorkloadState.mobileStatus = fKey;
        sec.setAttribute("data-mobile-status", fKey);
        syncDashWorkloadMobileChips(sec, -1, -1, -1);
      });
      mobileFilterBar.append(btn);
    }
    sec.append(mobileFilterBar);

    const scroll = document.createElement("div");
    scroll.id = "companion-workloads-grid";
    scroll.className = "matrix-scroll workload-matrix-scroll";
    sec.append(scroll);

    const table = document.createElement("table");
    table.className = "matrix-table workload-matrix-table";
    table.setAttribute("aria-label", t("agents.workloadTitle", "컴패니언 업무 현황"));
    scroll.append(table);

    const thead = document.createElement("thead");
    table.append(thead);
    const headRow = document.createElement("tr");
    thead.append(headRow);
    const corner = document.createElement("th");
    corner.className = "matrix-corner workload-matrix-corner";
    corner.setAttribute("scope", "col");
    const cornerSpan = document.createElement("span");
    cornerSpan.setAttribute("data-workload-corner", "true");
    cornerSpan.textContent = t("agents.workloadMatrixCorner", "컴패니언 ╲ 상태");
    corner.append(cornerSpan);
    headRow.append(corner);

    for (const [colKey, colLbl, tone] of [
      ["queued", t("agents.workloadColQueued", "대기"), "warn"],
      ["running", t("agents.workloadColRunning", "진행 중"), "active"],
      ["done", t("agents.workloadColDone", "완료"), "done"]
    ]) {
      const th = document.createElement("th");
      th.className = "workload-col-head";
      th.setAttribute("scope", "col");
      th.setAttribute("data-workload-col", colKey);
      const wrap = document.createElement("div");
      wrap.className = "workload-col-head-inner";
      const titleSpan = document.createElement("span");
      titleSpan.className = "workload-col-title";
      titleSpan.textContent = colLbl;
      const badge = document.createElement("span");
      badge.className = "workload-col-count";
      badge.setAttribute("data-tone", tone);
      badge.textContent = "0";
      wrap.append(titleSpan, badge);
      th.append(wrap);
      headRow.append(th);
    }

    table.append(document.createElement("tbody"));
    dashWorkloadState.panelEl = sec;
    return sec;
  }

  function syncDashWorkloadRangeChips(sec) {
    for (const btn of sec.querySelectorAll(".workload-range-btn[data-workload-range]")) {
      const rKey = btn.getAttribute("data-workload-range");
      const isSel = dashWorkloadState.range === rKey;
      const lbl = rKey === "24h"
        ? t("agents.workloadRange24h", "최근 24시간")
        : t("agents.workloadRange7d", "최근 7일");
      if (btn.getAttribute("label") !== lbl) btn.setAttribute("label", lbl);
      btn.classList.toggle("is-active", isSel);
      btn.setAttribute("aria-pressed", isSel ? "true" : "false");
      btn.selected = isSel;
      if (isSel) btn.setAttribute("selected", "");
      else btn.removeAttribute("selected");
    }
  }

  function syncDashWorkloadMobileChips(sec, totalRunning, totalQueued, totalDone) {
    const updateCounts = totalRunning >= 0;
    const totalAll = totalRunning + totalQueued + totalDone;
    for (const btn of sec.querySelectorAll(".workload-mobile-filter-btn[data-workload-mobile-filter]")) {
      const fKey = btn.getAttribute("data-workload-mobile-filter");
      const sel = dashWorkloadState.mobileStatus === fKey;
      btn.classList.toggle("is-active", sel);
      btn.selected = sel;
      if (sel) btn.setAttribute("selected", "");
      else btn.removeAttribute("selected");
      if (updateCounts) {
        let lbl;
        if (fKey === "running") lbl = t("agents.workloadColRunning", "진행 중") + " (" + totalRunning + ")";
        else if (fKey === "queued") lbl = t("agents.workloadColQueued", "대기") + " (" + totalQueued + ")";
        else if (fKey === "done") lbl = t("agents.workloadColDone", "완료") + " (" + totalDone + ")";
        else lbl = t("agents.filterAll", "전체") + " (" + totalAll + ")";
        if (btn.getAttribute("label") !== lbl) btn.setAttribute("label", lbl);
      }
    }
  }

  function dashWorkloadColLabel(colKey) {
    if (colKey === "running") return t("agents.workloadColRunning", "진행 중");
    if (colKey === "queued") return t("agents.workloadColQueued", "대기");
    return t("agents.workloadColDone", "완료");
  }

  function dashWorkloadCardMode(colKey, item) {
    if (colKey === "running") return "running";
    if (colKey === "queued") return "queued";
    return item?.status === "error" ? "error" : "done";
  }

  function populateDashWorkloadKCardContent(card, item, cardMode) {
    const kind = item?.kind === "routine" ? "routine" : "case";
    const id = String(item?.id || "");
    const title = String(item?.title || "");
    const schedule = String(item?.schedule || "");
    const at = String(item?.at || "");

    const topRow = document.createElement("div");
    topRow.className = "workload-kcard-top";
    const idCluster = document.createElement("span");
    idCluster.className = "workload-kcard-id-cluster";
    const kindBadge = document.createElement("span");
    kindBadge.className = "workload-kind-tag";
    kindBadge.setAttribute("data-work-kind", kind);
    kindBadge.setAttribute("data-tone", cardMode === "running" ? "active" : (cardMode === "error" ? "error" : (kind === "routine" ? "done" : "neutral")));
    kindBadge.textContent = kind === "routine"
      ? t("agents.workloadKindRoutine", "루틴")
      : t("agents.workloadKindCase", "케이스");
    idCluster.append(kindBadge);
    if (id) {
      const code = document.createElement("code");
      code.className = "workload-kcard-id";
      code.textContent = id;
      idCluster.append(code);
    }
    topRow.append(idCluster);

    let stateLabel, stateTone;
    if (cardMode === "running") {
      stateLabel = t("agents.workloadStatusRunning", "실행 중");
      stateTone = "active";
    } else if (cardMode === "error") {
      stateLabel = t("agents.workloadOutcomeError", "오류");
      stateTone = "error";
    } else if (cardMode === "queued") {
      stateLabel = item.queue_position > 0 ? t("agents.workloadOutcomeQueued", "대기") + " #" + item.queue_position :
        item.progress?.state ? t("cases.progress." + item.progress.state, item.progress.state) : t("agents.workloadOutcomeQueued", "대기");
      stateTone = "warn";
    } else {
      stateLabel = t("agents.workloadOutcomeDone", "완료");
      stateTone = "done";
    }
    const stTag = document.createElement("span");
    stTag.className = "workload-kcard-state";
    stTag.setAttribute("data-tone", stateTone);
    stTag.textContent = stateLabel;
    topRow.append(stTag);
    card.append(topRow);

    const titleDiv = document.createElement("div");
    titleDiv.className = "workload-kcard-title";
    titleDiv.textContent = title || id;
    card.append(titleDiv);
    if (cardMode === "queued" && item.progress && !item.queue_position) {
      const {owner,target,reason,next} = item.progress;
      const detail = document.createElement("small");
      detail.textContent = [owner,target,reason,next].filter(Boolean).join(" · ");
      detail.style.overflowWrap = "anywhere";
      card.append(detail);
    }

    const todoTotal = Number(item?.todo_total) || 0;
    card.setAttribute("data-has-todo", todoTotal > 0 ? "true" : "false");
    if (todoTotal > 0) {
      const todoCurrentIdx = Number(item?.todo_current_index) || 0;
      const todoCompleted = Number(item?.todo_completed) || 0;
      const todoCurrentTitle = String(item?.todo_current_title || "").trim();
      const stepNum = todoCurrentIdx > 0 ? todoCurrentIdx : Math.min(todoCompleted, todoTotal);
      const stepRatio = stepNum + "/" + todoTotal;
      const todoRow = document.createElement("div");
      todoRow.className = "workload-kcard-todo";
      todoRow.setAttribute("data-tone", cardMode === "running" ? "active" : (cardMode === "error" ? "error" : "neutral"));
      todoRow.title = todoCurrentTitle ? (stepRatio + " · " + todoCurrentTitle) : stepRatio;
      const stepSpan = document.createElement("span");
      stepSpan.className = "workload-kcard-todo-step";
      stepSpan.textContent = stepRatio;
      todoRow.append(stepSpan);
      if (todoCurrentTitle) {
        const titleSpan = document.createElement("span");
        titleSpan.className = "workload-kcard-todo-title";
        titleSpan.textContent = todoCurrentTitle;
        todoRow.append(titleSpan);
      }
      card.append(todoRow);
    }

    const outputSnippet = cardMode === "running" ? resolveDashWorkloadItemOutput(item) : "";
    card.setAttribute("data-has-output", outputSnippet ? "true" : "false");
    if (outputSnippet) {
      const outDiv = document.createElement("div");
      outDiv.className = "workload-kcard-output";
      outDiv.textContent = outputSnippet;
      outDiv.title = outputSnippet;
      card.append(outDiv);
    }

    let trail = "";
    if (schedule) trail = schedule + (at ? " · " + dashCompactIsoStamp(at) : "");
    else if (at) trail = dashCompactIsoStamp(at);
    if (trail) {
      const metaDiv = document.createElement("div");
      metaDiv.className = "workload-kcard-meta";
      metaDiv.textContent = trail;
      card.append(metaDiv);
    }
  }

  function appendDashWorkloadKCard(container, item, cardMode) {
    const kind = item?.kind === "routine" ? "routine" : "case";
    const id = String(item?.id || "");
    const card = document.createElement("button");
    card.type = "button";
    card.className = "workload-kcard is-" + cardMode;
    card.setAttribute("data-work-kind", kind);
    card.setAttribute("data-work-id", id);
    card.setAttribute("data-work-bucket", cardMode);
    populateDashWorkloadKCardContent(card, item, cardMode);
    card.addEventListener("click", () => {
      if (kind === "case" && id) {
        go(dashCase(id));
      } else if (kind === "routine" && id) {
        go((menus.some(m => m.path === "/work") ? "/work/routines/" : "/agents") + (menus.some(m => m.path === "/work") ? encodeURIComponent(id) : ""));
      } else {
        go("/agents");
      }
    });
    container.append(card);
    return card;
  }

  function dashPrefersReducedMotion() {
    return Boolean(window.matchMedia && window.matchMedia("(prefers-reduced-motion: reduce)").matches);
  }

  function populateDashWorkloadCell(td, seatId, colKey, cellItems, totalCount) {
    td.innerHTML = "";
    td.setAttribute("data-empty", cellItems.length === 0 ? "true" : "false");
    const deckKey = seatId + ":" + colKey;
    const displayTotal = Math.max(cellItems.length, totalCount);

    if (!cellItems.length) {
      const emptyEl = document.createElement("span");
      emptyEl.className = "workload-cell-empty";
      emptyEl.textContent = "—";
      td.append(emptyEl);
      return;
    }
    if (cellItems.length === 1) {
      appendDashWorkloadKCard(td, cellItems[0], dashWorkloadCardMode(colKey, cellItems[0]));
      return;
    }

    const expanded = dashWorkloadState.expandedDecks.has(deckKey);
    const animateExpand = expanded && dashWorkloadState.animatingExpandDecks.delete(deckKey);
    const animateRestack = !expanded && dashWorkloadState.animatingRestackDecks.delete(deckKey);
    const deck = document.createElement("div");
    let deckCls = "workload-deck" + (expanded ? " is-expanded" : " is-stacked");
    if (animateExpand) deckCls += " is-expanding";
    if (animateRestack) deckCls += " is-restacked";
    deck.className = deckCls;
    if (animateExpand) {
      window.setTimeout(() => { if (deck.isConnected) deck.classList.remove("is-expanding"); }, 480);
    }
    if (animateRestack) {
      window.setTimeout(() => { if (deck.isConnected) deck.classList.remove("is-restacked"); }, 240);
    }
    const topItem = cellItems[0];
    const topMode = dashWorkloadCardMode(colKey, topItem);
    deck.setAttribute("data-deck-key", deckKey);
    deck.setAttribute("data-deck-count", String(displayTotal));
    deck.setAttribute("data-deck-tone", topMode);
    td.append(deck);

    if (!expanded) {
      const trigger = document.createElement("button");
      trigger.type = "button";
      trigger.className = "workload-deck-trigger";
      trigger.setAttribute("aria-expanded", "false");
      if (cellItems.length >= 3) {
        const l3 = document.createElement("span");
        l3.className = "workload-deck-layer layer-3";
        l3.setAttribute("aria-hidden", "true");
        trigger.append(l3);
      }
      const l2 = document.createElement("span");
      l2.className = "workload-deck-layer layer-2";
      l2.setAttribute("aria-hidden", "true");
      trigger.append(l2);

      const front = document.createElement("div");
      front.className = "workload-kcard is-" + topMode + " workload-deck-top";
      front.setAttribute("data-work-kind", topItem?.kind === "routine" ? "routine" : "case");
      populateDashWorkloadKCardContent(front, topItem, topMode);
      const deckFoot = document.createElement("div");
      deckFoot.className = "workload-deck-footer";
      const pill = document.createElement("span");
      pill.className = "workload-deck-count-pill";
      pill.textContent = t("agents.workloadDeckMoreItems", "+{0}건", {0: displayTotal - 1});
      const hint = document.createElement("span");
      hint.className = "workload-deck-hint";
      hint.textContent = t("agents.workloadDeckExpand", "덱 펼치기") + " ▾";
      deckFoot.append(pill, hint);
      front.append(deckFoot);
      trigger.append(front);
      trigger.addEventListener("click", () => {
        dashWorkloadState.expandedDecks.add(deckKey);
        if (!dashPrefersReducedMotion()) {
          dashWorkloadState.animatingExpandDecks.add(deckKey);
        }
        const renderSig = dashWorkloadCellSig(cellItems) + "|tot=" + displayTotal + "|exp=1|lang=" + lang;
        dashWorkloadState.cellSigs.set(deckKey, renderSig);
        populateDashWorkloadCell(td, seatId, colKey, cellItems, totalCount);
        const nextBtn = td.querySelector(".workload-deck-collapse");
        if (nextBtn) nextBtn.focus();
      });
      deck.append(trigger);
    } else {
      const collapseBtn = document.createElement("button");
      collapseBtn.type = "button";
      collapseBtn.className = "workload-deck-collapse";
      collapseBtn.setAttribute("aria-expanded", "true");
      collapseBtn.textContent = t("agents.workloadDeckCollapse", "카드 덱 접기 ({0}건)", {0: displayTotal}) + " ▴";
      collapseBtn.addEventListener("click", () => {
        if (deck.classList.contains("is-collapsing")) return;
        if (dashPrefersReducedMotion()) {
          dashWorkloadState.expandedDecks.delete(deckKey);
          const renderSig = dashWorkloadCellSig(cellItems) + "|tot=" + displayTotal + "|exp=0|lang=" + lang;
          dashWorkloadState.cellSigs.set(deckKey, renderSig);
          populateDashWorkloadCell(td, seatId, colKey, cellItems, totalCount);
          const nextTrigger = td.querySelector(".workload-deck-trigger");
          if (nextTrigger) nextTrigger.focus();
          return;
        }
        collapseBtn.disabled = true;
        deck.classList.remove("is-expanding");
        deck.classList.add("is-collapsing");
        window.setTimeout(() => {
          if (!td.isConnected) return;
          dashWorkloadState.expandedDecks.delete(deckKey);
          dashWorkloadState.animatingRestackDecks.add(deckKey);
          const renderSig = dashWorkloadCellSig(cellItems) + "|tot=" + displayTotal + "|exp=0|lang=" + lang;
          dashWorkloadState.cellSigs.set(deckKey, renderSig);
          populateDashWorkloadCell(td, seatId, colKey, cellItems, totalCount);
          const nextTrigger = td.querySelector(".workload-deck-trigger");
          if (nextTrigger) nextTrigger.focus();
        }, 190);
      });
      deck.append(collapseBtn);

      const listEl = document.createElement("div");
      listEl.className = "workload-deck-list";
      const total = cellItems.length;
      for (let i = 0; i < total; i++) {
        const card = appendDashWorkloadKCard(listEl, cellItems[i], dashWorkloadCardMode(colKey, cellItems[i]));
        card.style.setProperty("--deck-index", String(Math.min(i, 6)));
        card.style.setProperty("--deck-reverse-index", String(Math.min(total - 1 - i, 6)));
      }
      deck.append(listEl);
    }
  }

  function renderCompanionOrderBanner(container, z, ws, knownSeatIds, onMutated) {
    if (!container || typeof CompanionOrderStore === "undefined") return;
    const snap = CompanionOrderStore.snapshot(z, ws, knownSeatIds);
    const showLegacy = snap.has_legacy;
    const showMode = snap.mode === "browser_only" || snap.mode === "conflict" || snap.mode === "error";
    if (!showLegacy && !showMode) {
      container.replaceChildren();
      container.setAttribute("hidden", "");
      return;
    }
    container.removeAttribute("hidden");
    container.replaceChildren();
    container.className = "companion-order-banner" + (showLegacy ? " is-legacy" : " is-" + snap.mode);
    container.setAttribute("data-order-banner-mode", showLegacy ? "legacy_import" : snap.mode);
    const msg = document.createElement("span");
    msg.className = "companion-order-banner-text";
    if (showLegacy) {
      msg.textContent = t("companionOrder.legacyPrompt", "이 브라우저에 저장된 과거 컴패니언 순서({count}개)를 계정 설정으로 가져올까요?", {count: snap.legacy_ids.length});
      const actions = document.createElement("div");
      actions.className = "companion-order-banner-actions";
      const importBtn = document.createElement("md-filled-tonal-button");
      importBtn.type = "button";
      importBtn.className = "companion-order-import-btn";
      importBtn.textContent = t("companionOrder.legacyImportBtn", "순서 가져오기");
      importBtn.onclick = async () => {
        importBtn.disabled = true;
        await CompanionOrderStore.importLegacy(z, ws, knownSeatIds);
        if (typeof onMutated === "function") onMutated();
      };
      const dismissBtn = document.createElement("md-text-button");
      dismissBtn.type = "button";
      dismissBtn.className = "companion-order-dismiss-btn";
      dismissBtn.textContent = t("companionOrder.legacyDismissBtn", "무시");
      dismissBtn.onclick = () => {
        CompanionOrderStore.dismissLegacy(z, ws);
        if (typeof onMutated === "function") onMutated();
      };
      actions.append(importBtn, dismissBtn);
      container.append(msg, actions);
    } else if (snap.mode === "browser_only") {
      msg.textContent = t("companionOrder.browserOnly", "공유 인증 환경입니다. 컴패니언 순서는 이 브라우저에만 저장됩니다.");
      container.append(msg);
    } else if (snap.mode === "conflict") {
      msg.textContent = t("companionOrder.conflict", "다른 세션에서 순서가 변경되어 최신 순서를 다시 불러왔습니다. 확인 후 다시 조정하세요.");
      container.append(msg);
    } else {
      msg.textContent = t("companionOrder.saveError", "컴패니언 순서 저장에 실패했습니다: {err}", {err: snap.error || ""});
      container.append(msg);
    }
  }

  function dashWorkloadScopeParts() {
    return {
      zone: String(zone || "").trim() || "secure",
      workspaceId: String(workspaceID || "").trim(),
    };
  }

  function moveDashCompanionOrderTo(seatId, targetSeatId) {
    const ids = dashWorkloadState.lastSeatIds;
    if (!seatId || !targetSeatId || seatId === targetSeatId || ids.length < 2) return;
    const allKnown = dashWorkloadState.lastWorkloads.map(w => String(w?.seat_id || "")).filter(Boolean);
    const {zone: z, workspaceId: ws} = dashWorkloadScopeParts();
    const updated = typeof CompanionOrderStore !== "undefined"
      ? CompanionOrderStore.reorderIds(z, ws, allKnown, ids, seatId, targetSeatId)
      : (() => {
        const fromIdx = ids.indexOf(seatId), toIdx = ids.indexOf(targetSeatId);
        if (fromIdx < 0 || toIdx < 0 || fromIdx === toIdx) return ids.slice();
        const copy = [...ids];
        const [m] = copy.splice(fromIdx, 1);
        copy.splice(toIdx, 0, m);
        return copy;
      })();
    dashWorkloadState.customOrder = updated;
    if (typeof CompanionOrderStore !== "undefined") {
      CompanionOrderStore.save(z, ws, updated, allKnown).then(() => {
        if (dashWorkloadState.panelEl && dashWorkloadState.panelEl.isConnected) {
          reconcileDashWorkloadMatrix(dashWorkloadState.panelEl, dashWorkloadState.lastWorkloads, dashWorkloadState.scopeKey, dashWorkloadState.lastSeatFilter);
        }
      });
    } else {
      saveDashCompanionOrder(dashWorkloadState.scopeKey, updated);
    }
    if (dashWorkloadState.panelEl && dashWorkloadState.panelEl.isConnected) {
      reconcileDashWorkloadMatrix(dashWorkloadState.panelEl, dashWorkloadState.lastWorkloads, dashWorkloadState.scopeKey, dashWorkloadState.lastSeatFilter);
    }
  }

  function moveDashCompanionOrder(seatId, delta) {
    const ids = dashWorkloadState.lastSeatIds;
    if (!seatId || ids.length < 2) return;
    const allKnown = dashWorkloadState.lastWorkloads.map(w => String(w?.seat_id || "")).filter(Boolean);
    const {zone: z, workspaceId: ws} = dashWorkloadScopeParts();
    const updated = typeof CompanionOrderStore !== "undefined"
      ? CompanionOrderStore.reorderIds(z, ws, allKnown, ids, seatId, delta)
      : (() => {
        const idx = ids.indexOf(seatId), target = idx + delta;
        if (idx < 0 || target < 0 || target >= ids.length) return ids.slice();
        const copy = [...ids];
        const [m] = copy.splice(idx, 1);
        copy.splice(target, 0, m);
        return copy;
      })();
    dashWorkloadState.customOrder = updated;
    const actionName = delta < 0 ? "up" : "down";
    const restoreFocus = () => {
      const esc = dashCssEscapeAttr(seatId);
      const btn = dashWorkloadState.panelEl?.querySelector(`tr[data-seat-workload="${esc}"] .workload-order-btn[data-order-action="${actionName}"]`);
      if (btn && !btn.hasAttribute("disabled")) { btn.focus(); return; }
      const altAction = actionName === "up" ? "down" : "up";
      const alt = dashWorkloadState.panelEl?.querySelector(`tr[data-seat-workload="${esc}"] .workload-order-btn[data-order-action="${altAction}"]`);
      if (alt) alt.focus();
    };
    if (typeof CompanionOrderStore !== "undefined") {
      CompanionOrderStore.save(z, ws, updated, allKnown).then(() => {
        if (dashWorkloadState.panelEl && dashWorkloadState.panelEl.isConnected) {
          reconcileDashWorkloadMatrix(dashWorkloadState.panelEl, dashWorkloadState.lastWorkloads, dashWorkloadState.scopeKey, dashWorkloadState.lastSeatFilter);
          restoreFocus();
        }
      });
    } else {
      saveDashCompanionOrder(dashWorkloadState.scopeKey, updated);
    }
    if (dashWorkloadState.panelEl && dashWorkloadState.panelEl.isConnected) {
      reconcileDashWorkloadMatrix(dashWorkloadState.panelEl, dashWorkloadState.lastWorkloads, dashWorkloadState.scopeKey, dashWorkloadState.lastSeatFilter);
      restoreFocus();
      requestAnimationFrame(restoreFocus);
    }
  }

  function updateDashWorkloadRowHead(tr, seatId, wl, is24h, rankIndex, canMoveUp, canMoveDown, force = false) {
    const delegateName = String(wl?.delegate || "");
    const modelName = String(wl?.model || "");
    const status = String(wl?.status || "");
    const casesCount = Number(wl?.[is24h ? "cases_count_24h" : "cases_count_7d"]) || 0;
    const routinesCount = Number(wl?.[is24h ? "routines_count_24h" : "routines_count_7d"]) || 0;
    const activeMinutes = Number(wl?.[is24h ? "active_minutes_24h" : "active_minutes_7d"]) || 0;
    const displayName = String(wl?.display_name || "").trim() || seatId;
    const headSig = [displayName, status, delegateName, modelName, casesCount, routinesCount, activeMinutes, rankIndex, dashWorkloadState.orderEditMode, canMoveUp, canMoveDown, lang].join("|");
    if (!force && dashWorkloadState.rowHeadSigs.get(seatId) === headSig) return;
    dashWorkloadState.rowHeadSigs.set(seatId, headSig);

    dashSetTextIfChanged(tr.querySelector(".workload-seat-name"), displayName);
    if (dashWorkloadState.orderEditMode) tr.setAttribute("draggable", "true");
    else tr.removeAttribute("draggable");
    const dragHandle = tr.querySelector(".workload-drag-handle");
    if (dragHandle) dragHandle.setAttribute("title", t("agents.workloadOrderDragHint", "드래그하거나 화살표로 순서 변경"));
    dashSetTextIfChanged(tr.querySelector(".workload-rank-badge"), "#" + rankIndex);
    tr.setAttribute("data-workload-status", status);
    const statusTone = status === "running" ? "active" : (status === "scheduled" ? "done" : "neutral");
    const statusText = status === "running"
      ? t("agents.workloadStatusRunning", "실행 중")
      : (status === "scheduled" ? t("agents.workloadStatusScheduled", "예약 있음") : t("agents.workloadStatusIdle", "유휴"));
    const stBadge = tr.querySelector(".workload-status-badge");
    if (stBadge) {
      dashSetTextIfChanged(stBadge, statusText);
      stBadge.setAttribute("data-tone", statusTone);
    }
    const upBtn = tr.querySelector('.workload-order-btn[data-order-action="up"]');
    if (upBtn) {
      const upLbl = t("agents.workloadOrderMoveUp", "{0} 위로 이동", {0: displayName});
      upBtn.setAttribute("aria-label", upLbl);
      upBtn.setAttribute("title", upLbl);
      upBtn.disabled = !canMoveUp;
      if (canMoveUp) upBtn.removeAttribute("disabled");
      else upBtn.setAttribute("disabled", "");
    }
    const downBtn = tr.querySelector('.workload-order-btn[data-order-action="down"]');
    if (downBtn) {
      const downLbl = t("agents.workloadOrderMoveDown", "{0} 아래로 이동", {0: displayName});
      downBtn.setAttribute("aria-label", downLbl);
      downBtn.setAttribute("title", downLbl);
      downBtn.disabled = !canMoveDown;
      if (canMoveDown) downBtn.removeAttribute("disabled");
      else downBtn.setAttribute("disabled", "");
    }
    const metaText = delegateName + (modelName ? (" · " + modelName) : "");
    const metaEl = tr.querySelector(".workload-card-meta");
    if (metaEl) {
      dashSetTextIfChanged(metaEl, metaText);
      if (!metaText) metaEl.setAttribute("hidden", "");
      else metaEl.removeAttribute("hidden");
    }
    let summaryLine = t("agents.workloadMetricsSummary", "케이스 {0}건 · 루틴 {1}건", {0: casesCount, 1: routinesCount});
    if (activeMinutes > 0) summaryLine += " · " + t("agents.workloadMinutes", "누적 {0}분", {0: activeMinutes});
    dashSetTextIfChanged(tr.querySelector(".workload-metrics-text"), summaryLine);
    const totalCount = casesCount + routinesCount;
    const casePct = totalCount > 0 ? Math.round((casesCount * 100) / totalCount) : 0;
    const routinePct = totalCount > 0 ? (100 - casePct) : 0;
    const segC = tr.querySelector(".workload-bar-cases");
    if (segC) segC.style.width = casePct + "%";
    const segR = tr.querySelector(".workload-bar-routines");
    if (segR) segR.style.width = routinePct + "%";
  }

  function updateDashWorkloadCellInPlace(tr, seatId, colKey, cellItems, totalCount) {
    const td = tr.querySelector(`:scope > td.workload-cell[data-workload-col="${colKey}"]`);
    if (!td) return;
    const colLbl = dashWorkloadColLabel(colKey);
    if (td.getAttribute("data-workload-col-label") !== colLbl) td.setAttribute("data-workload-col-label", colLbl);
    const deckKey = seatId + ":" + colKey;
    const displayTotal = Math.max(cellItems.length, totalCount);
    const renderSig = dashWorkloadCellSig(cellItems) + "|tot=" + displayTotal + "|exp=" + (dashWorkloadState.expandedDecks.has(deckKey) ? "1" : "0") + "|lang=" + lang;
    const outSig = dashWorkloadOutputSig(colKey, cellItems);
    if (dashWorkloadState.cellSigs.get(deckKey) === renderSig) {
      if (dashWorkloadState.cellOutputSigs.get(deckKey) !== outSig) {
        dashWorkloadState.cellOutputSigs.set(deckKey, outSig);
        patchDashWorkloadCellOutputsInPlace(td, colKey, cellItems);
      }
      return;
    }
    dashWorkloadState.cellSigs.set(deckKey, renderSig);
    dashWorkloadState.cellOutputSigs.set(deckKey, outSig);
    populateDashWorkloadCell(td, seatId, colKey, cellItems, totalCount);
  }

  function createDashWorkloadRow(seatId, wl, buckets, is24h, rankIndex, canMoveUp, canMoveDown) {
    const tr = document.createElement("tr");
    tr.className = "workload-matrix-row";
    tr.setAttribute("data-seat-workload", seatId);
    tr.addEventListener("dragstart", evt => {
      if (!dashWorkloadState.orderEditMode) { evt.preventDefault(); return; }
      dashWorkloadState.draggingSeatId = seatId;
      tr.classList.add("is-dragging");
    });
    tr.addEventListener("dragover", evt => {
      if (!dashWorkloadState.orderEditMode || !dashWorkloadState.draggingSeatId || dashWorkloadState.draggingSeatId === seatId) return;
      evt.preventDefault();
      tr.classList.add("is-drag-over");
    });
    tr.addEventListener("dragleave", () => tr.classList.remove("is-drag-over"));
    tr.addEventListener("drop", evt => {
      tr.classList.remove("is-drag-over");
      if (!dashWorkloadState.orderEditMode || !dashWorkloadState.draggingSeatId || dashWorkloadState.draggingSeatId === seatId) return;
      evt.preventDefault();
      const dragged = dashWorkloadState.draggingSeatId;
      dashWorkloadState.draggingSeatId = null;
      moveDashCompanionOrderTo(dragged, seatId);
    });
    tr.addEventListener("dragend", () => {
      dashWorkloadState.draggingSeatId = null;
      tr.classList.remove("is-dragging");
      for (const el of document.querySelectorAll(".workload-matrix-row.is-drag-over")) el.classList.remove("is-drag-over");
    });

    const rowHead = document.createElement("th");
    rowHead.className = "squad-row-head workload-row-head";
    rowHead.setAttribute("scope", "row");
    tr.append(rowHead);

    const top = document.createElement("div");
    top.className = "workload-row-top";
    rowHead.append(top);

    const seatBtn = document.createElement("button");
    seatBtn.type = "button";
    seatBtn.className = "workload-row-name is-link";
    seatBtn.setAttribute("data-seat-link", seatId);
    seatBtn.setAttribute("title", t("agents.openCompanionDetail", "컴패니언 설정 및 기억 보기"));
    const nameSpan = document.createElement("span");
    nameSpan.className = "workload-seat-name";
    seatBtn.append(nameSpan);
    seatBtn.addEventListener("click", evt => {
      evt.stopPropagation();
      go("/companions/" + encodeURIComponent(seatId) + "?tab=activity");
    });
    top.append(seatBtn);

    const rowControls = document.createElement("div");
    rowControls.className = "workload-row-controls";
    const stBadge = document.createElement("small");
    stBadge.className = "workload-status-badge";
    rowControls.append(stBadge);
    top.append(rowControls);

    const orderBar = document.createElement("div");
    orderBar.className = "workload-order-bar";
    const orderMeta = document.createElement("span");
    orderMeta.className = "workload-order-meta";
    const dragHandle = document.createElement("span");
    dragHandle.className = "workload-drag-handle";
    dragHandle.setAttribute("aria-hidden", "true");
    dragHandle.textContent = "⋮⋮";
    const rankBadge = document.createElement("span");
    rankBadge.className = "workload-rank-badge";
    rankBadge.textContent = "#" + rankIndex;
    orderMeta.append(dragHandle, rankBadge);

    const orderBtns = document.createElement("span");
    orderBtns.className = "workload-order-controls";
    const upBtn = document.createElement("md-icon-button");
    upBtn.className = "workload-order-btn";
    upBtn.setAttribute("data-order-action", "up");
    upBtn.setAttribute("data-seat-id", seatId);
    upBtn.textContent = "↑";
    upBtn.addEventListener("click", evt => {
      evt.stopPropagation();
      moveDashCompanionOrder(seatId, -1);
    });
    const downBtn = document.createElement("md-icon-button");
    downBtn.className = "workload-order-btn";
    downBtn.setAttribute("data-order-action", "down");
    downBtn.setAttribute("data-seat-id", seatId);
    downBtn.textContent = "↓";
    downBtn.addEventListener("click", evt => {
      evt.stopPropagation();
      moveDashCompanionOrder(seatId, 1);
    });
    orderBtns.append(upBtn, downBtn);
    orderBar.append(orderMeta, orderBtns);

    const metaEl = document.createElement("div");
    metaEl.className = "workload-card-meta";
    const metricsEl = document.createElement("div");
    metricsEl.className = "workload-metrics-text";
    const bar = document.createElement("div");
    bar.className = "workload-bar";
    bar.setAttribute("aria-hidden", "true");
    const segC = document.createElement("span");
    segC.className = "workload-bar-cases";
    const segR = document.createElement("span");
    segR.className = "workload-bar-routines";
    bar.append(segC, segR);
    rowHead.append(orderBar, metaEl, metricsEl, bar);

    updateDashWorkloadRowHead(tr, seatId, wl, is24h, rankIndex, canMoveUp, canMoveDown, true);

    for (const [colKey, items, total] of [
      ["queued", buckets.upcomingItems, buckets.upcomingTotal],
      ["running", buckets.currentItems, buckets.currentItems.length],
      ["done", buckets.recentItems, buckets.recentTotal]
    ]) {
      const td = document.createElement("td");
      td.className = "workload-cell is-col-" + colKey;
      td.setAttribute("data-workload-col", colKey);
      td.setAttribute("data-workload-col-label", dashWorkloadColLabel(colKey));
      tr.append(td);
      updateDashWorkloadCellInPlace(tr, seatId, colKey, items, total);
    }
    return tr;
  }

  function reconcileDashWorkloadMatrix(sec, rawWorkloads, scopeKey, seatFilter) {
    if (!sec) return;
    dashWorkloadState.panelEl = sec;
    dashWorkloadState.lastWorkloads = Array.isArray(rawWorkloads) ? rawWorkloads : [];
    dashWorkloadState.lastSeatFilter = String(seatFilter || "");

    if (scopeKey !== dashWorkloadState.scopeKey) {
      dashWorkloadState.scopeKey = scopeKey;
      dashWorkloadState.rowHeadSigs.clear();
      dashWorkloadState.cellSigs.clear();
    }
    const {zone: ordZone, workspaceId: ordWs} = dashWorkloadScopeParts();
    const allKnownIds = dashWorkloadState.lastWorkloads.map(w => String(w?.seat_id || "")).filter(Boolean);
    if (typeof CompanionOrderStore !== "undefined") {
      CompanionOrderStore.load(ordZone, ordWs).catch(() => {});
      dashWorkloadState.customOrder = CompanionOrderStore.snapshot(ordZone, ordWs, allKnownIds).seat_ids;
    } else {
      dashWorkloadState.customOrder = loadDashCompanionOrder(scopeKey);
    }
    let orderBanner = sec.querySelector(".companion-order-banner");
    if (!orderBanner) {
      orderBanner = document.createElement("div");
      orderBanner.className = "companion-order-banner";
      orderBanner.setAttribute("hidden", "");
      const headEl = sec.querySelector(".workload-panel-head");
      if (headEl && headEl.nextSibling) sec.insertBefore(orderBanner, headEl.nextSibling);
      else sec.append(orderBanner);
    }
    renderCompanionOrderBanner(orderBanner, ordZone, ordWs, allKnownIds, () => {
      if (dashWorkloadState.panelEl && dashWorkloadState.panelEl.isConnected) {
        reconcileDashWorkloadMatrix(dashWorkloadState.panelEl, dashWorkloadState.lastWorkloads, dashWorkloadState.scopeKey, dashWorkloadState.lastSeatFilter);
      }
    });

    const filtered = dashWorkloadState.lastSeatFilter
      ? dashWorkloadState.lastWorkloads.filter(wl => String(wl?.seat_id || "") === dashWorkloadState.lastSeatFilter)
      : dashWorkloadState.lastWorkloads;

    const bucketsBySeat = new Map();
    let totalQueued = 0, totalRunning = 0, totalDone = 0;
    for (const wl of filtered) {
      const sid = String(wl?.seat_id || "");
      const buckets = deduplicateDashWorkloadBuckets(wl);
      bucketsBySeat.set(sid, buckets);
      totalQueued += buckets.upcomingTotal;
      totalRunning += buckets.currentItems.length;
      totalDone += buckets.recentTotal;
    }

    const sorted = sortDashWorkloads(filtered, dashWorkloadState.customOrder);
    sec.setAttribute("data-mobile-status", dashWorkloadState.mobileStatus);
    sec.setAttribute("data-order-edit", dashWorkloadState.orderEditMode ? "true" : "false");
    dashSetTextIfChanged(sec.querySelector("[data-workload-title]"), t("agents.workloadTitle", "컴패니언 업무 현황"));
    dashSetTextIfChanged(sec.querySelector("[data-workload-subtitle]"), t("agents.workloadSubtitle", "각 컴패니언의 최근 활동량, 수행 중·완료 작업 및 예정된 케이스·루틴을 한눈에 확인합니다."));
    dashSetTextIfChanged(sec.querySelector("[data-workload-corner]"), t("agents.workloadMatrixCorner", "컴패니언 ╲ 상태"));

    const editBtn = sec.querySelector("#workload-order-edit-btn");
    if (editBtn) {
      dashSetTextIfChanged(editBtn, dashWorkloadState.orderEditMode
        ? t("agents.workloadOrderDone", "편집 완료")
        : t("agents.workloadOrderEdit", "순서 편집"));
      editBtn.setAttribute("aria-pressed", dashWorkloadState.orderEditMode ? "true" : "false");
      editBtn.classList.toggle("is-active", dashWorkloadState.orderEditMode);
      if (sorted.length < 2 || dashWorkloadState.lastSeatFilter) editBtn.setAttribute("hidden", "");
      else editBtn.removeAttribute("hidden");
    }

    const resetBtn = sec.querySelector("#workload-order-reset-btn");
    if (resetBtn) {
      dashSetTextIfChanged(resetBtn, t("agents.workloadOrderReset", "기본 순서"));
      if (!dashWorkloadState.customOrder.length) resetBtn.setAttribute("hidden", "");
      else resetBtn.removeAttribute("hidden");
    }

    syncDashWorkloadRangeChips(sec);
    syncDashWorkloadMobileChips(sec, totalRunning, totalQueued, totalDone);
    for (const [colKey, lbl, cnt] of [
      ["queued", t("agents.workloadColQueued", "대기"), totalQueued],
      ["running", t("agents.workloadColRunning", "진행 중"), totalRunning],
      ["done", t("agents.workloadColDone", "완료"), totalDone]
    ]) {
      const th = sec.querySelector(`th.workload-col-head[data-workload-col="${colKey}"]`);
      if (th) {
        dashSetTextIfChanged(th.querySelector(".workload-col-title"), lbl);
        dashSetTextIfChanged(th.querySelector(".workload-col-count"), String(cnt));
      }
    }

    const tbody = sec.querySelector("table.workload-matrix-table > tbody");
    if (!tbody) return;
    const existingRows = new Map();
    for (const tr of tbody.querySelectorAll(":scope > tr[data-seat-workload]")) {
      const sid = tr.getAttribute("data-seat-workload");
      if (sid) existingRows.set(sid, tr);
    }

    const activeSeatIds = new Set();
    const nextSeatOrder = [];
    for (const wl of sorted) {
      const sid = String(wl?.seat_id || "");
      activeSeatIds.add(sid);
      nextSeatOrder.push(sid);
    }
    dashWorkloadState.lastSeatIds = nextSeatOrder;

    for (const [sid, tr] of existingRows) {
      if (!activeSeatIds.has(sid)) {
        tr.remove();
        dashWorkloadState.rowHeadSigs.delete(sid);
        for (const col of ["queued", "running", "done"]) dashWorkloadState.cellSigs.delete(sid + ":" + col);
      }
    }

    const is24h = dashWorkloadState.range === "24h";
    const seatFiltered = Boolean(dashWorkloadState.lastSeatFilter);
    const totalRows = sorted.length;
    for (let i = 0; i < totalRows; i++) {
      const wl = sorted[i];
      const seatId = String(wl?.seat_id || "");
      const buckets = bucketsBySeat.get(seatId);
      const canMoveUp = !seatFiltered && i > 0;
      const canMoveDown = !seatFiltered && i < totalRows - 1;
      const rankIndex = i + 1;
      let tr = existingRows.get(seatId);
      if (!tr) {
        tr = createDashWorkloadRow(seatId, wl, buckets, is24h, rankIndex, canMoveUp, canMoveDown);
        const ref = tbody.childNodes[i] || null;
        if (ref) tbody.insertBefore(tr, ref);
        else tbody.append(tr);
      } else {
        const curAtIdx = tbody.childNodes[i] || null;
        if (curAtIdx !== tr) tbody.insertBefore(tr, curAtIdx);
        updateDashWorkloadRowHead(tr, seatId, wl, is24h, rankIndex, canMoveUp, canMoveDown, false);
        updateDashWorkloadCellInPlace(tr, seatId, "queued", buckets.upcomingItems, buckets.upcomingTotal);
        updateDashWorkloadCellInPlace(tr, seatId, "running", buckets.currentItems, buckets.currentItems.length);
        updateDashWorkloadCellInPlace(tr, seatId, "done", buckets.recentItems, buckets.recentTotal);
      }
    }
  }

  function dashFlowKpiTone(status, count) {
    if (status === "running") return "info";
    if (status === "delayed") return "warn";
    if (status === "failed") return Number(count) > 0 ? "error" : "neutral";
    return "neutral";
  }

  function dashReleaseStateTone(r) {
    const st = String(r?.state || "").toLowerCase();
    const back = String(r?.back || "").toLowerCase();
    if (["deploy_failed", "rollback_failed", "failed"].includes(st) || back === "failed") return "failed";
    if (["blocked", "rolled_back"].includes(st) || back === "blocked" || (Array.isArray(r?.blockers) && r.blockers.length > 0)) return "blocked";
    if (["released", "verified", "passed"].includes(st)) return "done";
    if (["testing", "deploying", "active", "running", "planned"].includes(st)) return "active";
    return "pending";
  }

  function prioritizeDashReleases(pipeline) {
    const rank = r => {
      const tone = dashReleaseStateTone(r);
      if (tone === "failed") return 0;
      if (tone === "blocked") return 1;
      if (tone === "active") return 2;
      if (tone === "pending") return 3;
      return 4;
    };
    return [...(pipeline || [])].sort((a, b) => rank(a) - rank(b));
  }

  function buildDashboardSectionSignatures({ model, data, list, filters, incomplete, hasWorkloads, seatName, hasWorkMenu, hasReleasesMenu, label, lang }) {
    const flowBuckets = dashKinds
      .filter(k => !list || !filters.status || filters.status === k)
      .map(status => {
        const rows = model.work
          .filter(w => w.status === status)
          .sort((a, b) => status === "scheduled" ? a.at - b.at : b.at - a.at);
        return list
          ? [status, rows.map(r => [r.type, r.id, r.title, r.owner || "", seatName(r.owner) || "", r.at ? dashStamp(r.at) : "", r.path, r.run || ""])]
          : [status, incomplete ? "—" : rows.length];
      });
    const flowOwners = [...new Set([...(model.owners || []), filters.seat_id].filter(Boolean))]
      .map(id => [id, seatName(id)]);
    const flowSig = JSON.stringify({ lang, list, filters, incomplete, flowOwners, flowBuckets });

    const actionsSig = JSON.stringify({
      lang,
      hasErrors: Array.isArray(data.errors) && data.errors.length > 0,
      items: (model.actions || []).map(item => [
        item.rank,
        item.label,
        item.target,
        formatDashActionMeta(item),
        item.reason,
        item.stage || "",
        item.next,
        item.path
      ])
    });

    const sortedLive = [...(model.deployed || [])].sort((a, b) => (b.at || 0) - (a.at || 0));
    const orderedPipeline = prioritizeDashReleases(model.pipeline);
    const releasesSig = JSON.stringify({
      lang,
      hasReleasesMenu,
      relErr: Array.isArray(data.errors) && data.errors.includes("releases"),
      live: sortedLive.map(d => [d.stage, d.version || "", Boolean(d.rollback), d.at ? dashStamp(d.at) : "", d.path]),
      pipeline: orderedPipeline.map(r => [
        r.id,
        r.version || "",
        r.sha ? r.sha.slice(0, 8) : "",
        r.state || "",
        r.back || "",
        r.path,
        (r.stages || []).map(st => [st.stage, st.state, st.tone, st.path]),
        r.readiness ? [r.readiness.milestones_passed, r.readiness.milestones_total] : null,
        summarizeDashReleaseBlockers(r, label("merge"))
      ])
    });

    const activeWorkRows = (model.work || [])
      .filter(w => w.status === "running" || w.status === "delayed")
      .sort((a, b) => (a.status === "delayed" ? -1 : 1) - (b.status === "delayed" ? -1 : 1) || b.at - a.at);
    const detailsSig = JSON.stringify({
      lang,
      hasWorkloads,
      incomplete,
      hasWorkMenu,
      rows: activeWorkRows.slice(0, 6).map(r => [
        r.id,
        r.status,
        r.type,
        r.owner || "",
        seatName(r.owner) || "",
        r.at ? dashStamp(r.at) : "",
        r.title || "",
        r.path,
        r.run || ""
      ])
    });

    return { flowSig, actionsSig, releasesSig, detailsSig, sortedLive, orderedPipeline, activeWorkRows };
  }

  register("dashboard", source => {
    const data = JSON.parse(source);
    const query = new URLSearchParams(location.search);
    const list = appPath() === "/work/runs";
    const filters = {type:query.get("type"), seat_id:query.get("seat_id"), status:query.get("status")};
    if (!dashKinds.includes(filters.status)) filters.status = "";
    if (!["case","routine"].includes(filters.type)) filters.type = "";
    const model = dashboardModel(data, zone, workspaceID, filters);
    const label = dashText;
    const names = new Map();
    for (const seat of [...Object.values(data.caseSeats || {}), ...Object.values(data.seats || {})]) {
      if (seat?.display_name?.trim()) names.set(seat.seat_id, seat.display_name.trim());
    }
    const seatName = id => names.get(id) || id;
    const route = (changes, showList = list) => {
      const p = new URLSearchParams();
      if (showList) p.set("flow","1");
      for (const [key,value] of Object.entries({...filters,...changes})) if (value) p.set(key,value);
      return (showList ? "/work/runs" : "/dashboard") + (p.size ? "?" + p : "");
    };
    function add(parent, tag, cls, text) {
      const el = document.createElement(tag);
      if (cls) el.className = cls;
      if (text != null) el.textContent = text;
      parent.append(el);
      return el;
    }
    function link(parent, text, path, cls = "") {
      const a = add(parent, "a", cls, text);
      a.href = buildAppURL(path);
      a.onclick = e => {
        if (e.button || e.ctrlKey || e.metaKey || e.shiftKey || e.altKey) return;
        e.preventDefault();
        go(path);
      };
      return a;
    }
    const incomplete = data.errors.some(k => (k === "cases" && filters.type !== "routine") || (k === "routines" && filters.type !== "case"));
    const workloads = Array.isArray(data.companion_workloads) ? data.companion_workloads : [];
    const hasWorkloads = !list && workloads.length > 0;
    const hasWorkMenu = menus.some(m => m.path === "/work" || m.id === "cases");
    const hasReleasesMenu = menus.some(m => m.id === "releases" || m.path === "/releases");
    const allWorkPath = menus.some(m => m.path === "/work") ? "/work" : "/cases";
    const {
      flowSig,
      actionsSig,
      releasesSig,
      detailsSig,
      sortedLive,
      orderedPipeline,
      activeWorkRows
    } = buildDashboardSectionSignatures({
      model, data, list, filters, incomplete, hasWorkloads, seatName, hasWorkMenu, hasReleasesMenu, label, lang
    });

    const prevWinX = typeof window !== "undefined" ? (window.scrollX || 0) : 0;
    const prevWinY = typeof window !== "undefined" ? (window.scrollY || 0) : 0;
    const deskEl = document.querySelector?.(".desk") || null;
    const prevDeskTop = deskEl ? (deskEl.scrollTop || 0) : 0;

    renderPanel($("nerv-view"), "dashboard-shell", "v1", root => {
      const shell = add(root, "div", "dash");
      add(shell, "div", "dash-slot").dataset.dashSlot = "topbar";
      add(shell, "div", "dash-slot").dataset.dashSlot = "workloads";
      add(shell, "div", "dash-slot").dataset.dashSlot = "overview";
      add(shell, "div", "dash-slot").dataset.dashSlot = "details";
      add(shell, "div", "dash-slot").dataset.dashSlot = "extensions";
    });
    const dashShell = $("nerv-view")?.querySelector(":scope > .dash");
    const topbarSlot = dashShell?.querySelector('[data-dash-slot="topbar"]') || $("nerv-view");
    const workloadsSlot = dashShell?.querySelector('[data-dash-slot="workloads"]') || $("nerv-view");
    const overviewSlot = dashShell?.querySelector('[data-dash-slot="overview"]') || $("nerv-view");
    const detailsSlot = dashShell?.querySelector('[data-dash-slot="details"]') || $("nerv-view");
    const extensionsSlot = dashShell?.querySelector('[data-dash-slot="extensions"]') || null;

    // Mount topbar shell once and patch volatile sync timestamp / alerts in-place
    renderPanel(topbarSlot, "dashboard-topbar", "v1", root => {
      const top = add(root, "div", "dash-top");
      const sync = add(top, "span", "", "");
      sync.id = "dash-sync";
      sync.setAttribute("role", "status");
      const allWorkLink = link(top, "", allWorkPath, "dash-section-more");
      allWorkLink.dataset.dashTopLink = "work";
      const refreshBtn = add(top, "md-outlined-button", "dash-refresh-btn", "");
      refreshBtn.onclick = () => render({refreshing:true});
      const alertEl = add(root, "p", "dash-alert", "");
      alertEl.dataset.dashTopAlert = "1";
      alertEl.setAttribute("role", "alert");
      alertEl.hidden = true;
    });
    const syncEl = topbarSlot?.querySelector("#dash-sync");
    if (syncEl) {
      const nextSyncText = [label(data.external_refreshing ? "loading" : data.errors.length ? "partial" : "updated"), dashStamp(data.at)].join(" · ");
      if (syncEl.textContent !== nextSyncText) syncEl.textContent = nextSyncText;
    }
    const topWorkLink = topbarSlot?.querySelector('[data-dash-top-link="work"]');
    if (topWorkLink) {
      const showWorkLink = !list && hasWorkMenu;
      topWorkLink.hidden = !showWorkLink;
      if (showWorkLink) {
        const nextLinkText = label("viewAllWork") + " →";
        if (topWorkLink.textContent !== nextLinkText) topWorkLink.textContent = nextLinkText;
        const nextHref = buildAppURL(allWorkPath);
        if (topWorkLink.getAttribute("href") !== nextHref) topWorkLink.href = nextHref;
        topWorkLink.onclick = e => {
          if (e.button || e.ctrlKey || e.metaKey || e.shiftKey || e.altKey) return;
          e.preventDefault();
          go(allWorkPath);
        };
      }
    }
    const topRefreshBtn = topbarSlot?.querySelector(".dash-refresh-btn");
    if (topRefreshBtn) {
      const nextRefreshText = label("refresh");
      if (topRefreshBtn.textContent !== nextRefreshText) topRefreshBtn.textContent = nextRefreshText;
    }
    const topAlertEl = topbarSlot?.querySelector('[data-dash-top-alert="1"]');
    if (topAlertEl) {
      const hasErr = data.errors.length > 0;
      topAlertEl.hidden = !hasErr;
      const nextErrText = hasErr ? label("unavailable") + " · " + data.errors.map(label).join(", ") : "";
      if (topAlertEl.textContent !== nextErrText) topAlertEl.textContent = nextErrText;
    }

    if (hasWorkloads) {
      const wlScopeKey = dashWorkloadScopeKey(data.agentsZone || zone, data.agentsWorkspaceId || workspaceID);
      renderPanel(workloadsSlot, "dashboard-workloads", "v1", root => {
        const panelEl = mountDashWorkloadShell(root);
        panelEl.dataset.dashPriority = "primary";
      });
      const wlPanel = workloadsSlot?.querySelector("#companion-workloads-panel") || dashWorkloadState.panelEl;
      if (wlPanel) wlPanel.dataset.dashPriority = "primary";
      reconcileDashWorkloadMatrix(wlPanel, workloads, wlScopeKey, filters.seat_id);
    } else if (workloadsSlot) {
      workloadsSlot.replaceChildren();
    }

    // Mount stable .dash-grid shell once; each section renders via its own renderPanel
    renderPanel(overviewSlot, "dashboard-grid-shell", "v1", root => {
      add(root, "div", "dash-grid");
    });
    const grid = overviewSlot?.querySelector(":scope > .dash-grid") || overviewSlot;

    renderPanel(grid, "dashboard-flow", flowSig, root => {
      const flow = add(root, "section", "dash-box dash-flow" + (list ? "" : " dash-span-full"));
      add(flow, "h2", "", label("flow"));
      flow.dataset.dashPriority = "primary";
      const bar = add(flow, "div", "dash-bar");
      function select(key, options) {
        const input = add(bar, "md-outlined-select", "dash-filter-select");
        input.setAttribute("name", key);
        input.setAttribute("label", label(key));
        input.setAttribute("aria-label", label(key));
        const curVal = filters[key] || "";
        const appendOpt = (caption, val) => {
          const opt = add(input, "md-select-option", "");
          opt.setAttribute("value", val);
          if (val === curVal) opt.setAttribute("selected", "");
          const hl = add(opt, "div", "", caption);
          hl.setAttribute("slot", "headline");
        };
        appendOpt(label(key), "");
        for (const v of options) appendOpt(key === "seat_id" ? seatName(v) : label(v), v);
        input.value = curVal;
        const onSelectChange = () => go(route({[key]: input.value}));
        if (typeof input.addEventListener === "function") input.addEventListener("change", onSelectChange);
        else input.onchange = onSelectChange;
      }
      select("type", ["case", "routine"]);
      select("seat_id", [...new Set([...model.owners, filters.seat_id].filter(Boolean))]);
      select("status", dashKinds);
      if (incomplete) add(flow, "p", "dash-alert", label("partial"));
      const metrics = add(flow, "div", "dash-metrics");
      for (const status of dashKinds.filter(k => !list || !filters.status || filters.status === k)) {
        const rows = model.work.filter(w => w.status === status).sort((a,b) => status === "scheduled" ? a.at-b.at : b.at-a.at);
        const count = incomplete ? 0 : rows.length;
        const tone = dashFlowKpiTone(status, count);
        const metric = link(metrics, "", route({status}, true), "dash-kpi");
        metric.dataset.flow = status;
        metric.dataset.tone = tone;
        metric.dataset.zero = !incomplete && rows.length === 0 ? "true" : "false";
        add(metric, "span", "dash-kpi-label", label(status));
        add(metric, "strong", "dash-kpi-count", incomplete ? "—" : rows.length);
        if (!list) continue;
        if (!rows.length && !incomplete && filters.status) add(flow, "p", "", label("empty"));
        for (const row of rows) {
          const line = add(flow, "article", "dash-row");
          add(line, "small", "", [label(row.type), label(status), seatName(row.owner), dashStamp(row.at)].filter(Boolean).join(" · "));
          link(line, row.id + " · " + row.title, row.path);
          if (row.run) {
            link(line, label("history") + " →", dashRun(row.type, row.path, row.run));
          }
        }
      }
      if (list) {
        if (!filters.status && !model.work.length && !incomplete) add(flow, "p", "", label("empty"));
        link(flow, label("home"), route({}, false));
      }
    });

    if (!list) {
      renderPanel(grid, "dashboard-actions", actionsSig, root => {
        const box = add(root, "section", "dash-box dash-actions");
        add(box, "h2", "", label("actions"));
        box.dataset.dashPriority = "primary";
        const actionsBody = add(box, "div", "dash-actions-list");
        if (!model.actions.length) add(actionsBody, "p", "", label(data.errors.length ? "partial" : "clear"));
        for (const item of model.actions) {
          const row = add(actionsBody, "article", "dash-row");
          const prio = item.rank <= 0 ? "critical" : item.rank === 1 ? "high" : "normal";
          const tone = item.rank <= 0 ? "error" : (item.rank === 1 ? "warn" : "info");
          row.dataset.priority = prio;
          row.dataset.tone = tone;
          const head = add(row, "div", "dash-head");
          const badge = add(head, "strong", item.rank <= 0 ? "dash-alert dash-priority-badge" : "dash-priority-badge", item.label);
          badge.dataset.tone = tone;
          if (typeof createEntityLink === "function" && typeof entityRouteForId === "function" && entityRouteForId(item.target)) {
            head.append(createEntityLink(item.target, {className: "dash-target"}));
          } else {
            add(head, "span", "dash-target", item.target);
          }
          const metaText = formatDashActionMeta(item);
          if (metaText) add(head, "small", "dash-action-meta", metaText);
          const reasonEl = add(row, "p", "dash-reason", "");
          if (typeof appendLinkifiedEntityText === "function") appendLinkifiedEntityText(reasonEl, item.reason);
          else reasonEl.textContent = item.reason || "";
          const actionLinks = add(row, "div", "dash-action-links");
          if (item.stage) link(actionLinks, label("upstream"), item.stage, "dash-action-link");
          link(actionLinks, item.next + " →", item.path, "dash-action-link is-primary");
        }
      });

      renderPanel(grid, "dashboard-releases", releasesSig, root => {
        const release = add(root, "section", "dash-box dash-releases");
        add(release, "h2", "", label("releases"));
        release.dataset.dashPriority = "core";
        if (hasReleasesMenu) {
          const relTitle = release.querySelector(":scope > h2");
          if (relTitle) {
            const headBar = document.createElement("div");
            headBar.className = "dash-section-head";
            relTitle.replaceWith(headBar);
            headBar.append(relTitle);
            link(headBar, label("viewAllReleases") + " →", "/releases", "dash-section-more");
          }
        }
        if (data.errors.includes("releases")) {
          add(release, "p", "dash-alert", label("unavailable"));
        } else {
          const relBody = add(release, "div", "dash-releases-body");
          const liveGroup = add(relBody, "div", "dash-release-group");
          liveGroup.dataset.releaseGroup = "live";
          add(liveGroup, "h3", "", label("live"));
          if (!sortedLive.length) {
            add(liveGroup, "p", "", label("noReceipt"));
          } else {
            const renderLiveRow = (parent, d) => {
              const a = link(parent, "", d.path, "dash-head dash-release-live-row");
              add(a, "strong", "", d.stage);
              const verBadge = add(a, "span", "dash-release-ver dash-release-state-badge", (d.rollback ? label("rollback") + " · " : "") + (d.version || label("unknown")));
              verBadge.dataset.tone = d.rollback ? "blocked" : "done";
              add(a, "small", "", dashStamp(d.at));
            };
            renderLiveRow(liveGroup, sortedLive[0]);
            if (sortedLive.length > 1) {
              const liveFold = add(liveGroup, "details", "dash-release-more-fold");
              liveFold.id = "dash-release-live-more";
              add(liveFold, "summary", "", label("moreStages").replace("{count}", String(sortedLive.length - 1)));
              for (const d of sortedLive.slice(1)) renderLiveRow(liveFold, d);
            }
          }
          const candGroup = add(relBody, "div", "dash-release-group");
          candGroup.dataset.releaseGroup = "candidates";
          add(candGroup, "h3", "", label("pipeline"));
          if (!orderedPipeline.length) {
            add(candGroup, "p", "", label("empty"));
          } else {
            const renderCandidateRow = (parent, r) => {
              const row = add(parent, "article", "dash-row");
              const relTone = dashReleaseStateTone(r);
              row.dataset.tone = relTone;
              if (r.blockers.length || ["failed","blocked"].includes(r.back)) row.dataset.blocked = "";
              const titleRow = add(row, "div", "dash-release-title-row");
              link(titleRow, [r.version || r.id, r.sha?.slice(0,8)].filter(Boolean).join(" · "), r.path, "dash-release-title");
              if (r.state) {
                const stBadge = add(titleRow, "span", "dash-release-state-badge", r.state);
                stBadge.dataset.tone = relTone;
              }
              if (r.stages?.length) {
                const stageBar = add(row, "div", "dash-stage-bar lineage-bar");
                stageBar.setAttribute("role", "list");
                stageBar.setAttribute("aria-label", (r.version || r.id) + " · " + label("stageBar"));
                r.stages.forEach((st, idx) => {
                  if (idx > 0) {
                    const arrow = add(stageBar, "span", "dash-stage-sep", "→");
                    arrow.setAttribute("aria-hidden", "true");
                  }
                  const node = link(stageBar, st.stage, st.path, "dash-stage-node");
                  node.setAttribute("role", "listitem");
                  node.dataset.tone = st.tone;
                  node.setAttribute("aria-label", st.stage + " · " + st.state);
                });
              }
              const {milestones_passed:done, milestones_total:total} = r.readiness || {};
              if (Number.isInteger(total) && total > 0 && Number.isInteger(done) && done >= 0 && done <= total) {
                const gateRow = add(row, "div", "dash-gate-progress");
                const progress = add(gateRow, "md-linear-progress", "dash-gate-bar");
                progress.value = done / total;
                progress.dataset.tone = relTone;
                progress.dataset.passed = String(done);
                progress.dataset.total = String(total);
                progress.setAttribute("aria-label", (r.version || r.id) + " · " + label("progress"));
                add(gateRow, "small", "", label("gatesPassed") + " " + done + " / " + total);
              } else {
                add(row, "small", "dash-gate-unknown", label("gatesUnknown"));
              }
              const blockerSummary = summarizeDashReleaseBlockers(r, label("merge"));
              if (blockerSummary.total > 0) {
                const mobileChip = link(row, label("blockersCount").replace("{count}", String(blockerSummary.total)) + " →", r.path, "dash-blocker-mobile-chip");
                mobileChip.dataset.tone = relTone === "failed" ? "failed" : "blocked";
                const desktopList = add(row, "div", "dash-blocker-desktop-list");
                for (const line of blockerSummary.visible) {
                  const p = add(desktopList, "p", "dash-blocker-item", "");
                  p.title = line;
                  if (typeof appendLinkifiedEntityText === "function") appendLinkifiedEntityText(p, line);
                  else p.textContent = line;
                }
                if (blockerSummary.hiddenCount > 0) {
                  const moreText = label("moreBlockers").replace("{count}", String(blockerSummary.hiddenCount)) + " →";
                  link(desktopList, moreText, r.path, "dash-blocker-more");
                }
              }
            };
            const MAX_VISIBLE_CANDIDATES = 2;
            for (const r of orderedPipeline.slice(0, MAX_VISIBLE_CANDIDATES)) renderCandidateRow(candGroup, r);
            if (orderedPipeline.length > MAX_VISIBLE_CANDIDATES) {
              const moreFold = add(candGroup, "details", "dash-release-more-fold");
              moreFold.id = "dash-release-candidates-more";
              add(moreFold, "summary", "", label("moreReleases").replace("{count}", String(orderedPipeline.length - MAX_VISIBLE_CANDIDATES)));
              for (const r of orderedPipeline.slice(MAX_VISIBLE_CANDIDATES)) renderCandidateRow(moreFold, r);
            }
          }
        }
      });
    }

    if (list || hasWorkloads) {
      if (detailsSlot) detailsSlot.replaceChildren();
    } else {
      renderPanel(detailsSlot, "dashboard-details", detailsSig, root => {
        const gridEl = add(root, "div", "dash-details-grid");
        const activeBox = add(gridEl, "section", "dash-box dash-activeWork dash-span-full dash-active-work");
        add(activeBox, "h2", "", label("activeWork"));
        activeBox.dataset.dashPriority = "secondary";
        if (incomplete) {
          add(activeBox, "p", "dash-alert", label("partial"));
        } else if (!activeWorkRows.length) {
          add(activeBox, "p", "", label("noActiveWork"));
        }
        if (activeWorkRows.length) {
          const activeList = add(activeBox, "div", "dash-active-list");
          for (const row of activeWorkRows.slice(0, 6)) {
            const card = add(activeList, "article", "dash-row dash-active-row");
            card.dataset.tone = row.status === "delayed" ? "warn" : "info";
            const head = add(card, "div", "dash-head");
            add(head, "strong", row.status === "delayed" ? "dash-alert" : "", label(row.status));
            if (typeof createEntityLink === "function" && typeof entityRouteForId === "function" && entityRouteForId(row.id)) {
              head.append(createEntityLink(row.id, {className: "dash-target"}));
            } else {
              add(head, "span", "dash-target", row.id);
            }
            add(head, "small", "dash-action-meta", [label(row.type), seatName(row.owner) || label("unassigned"), row.at ? dashStamp(row.at) : ""].filter(Boolean).join(" · "));
            link(card, row.title || row.id, row.path);
            if (row.run) {
              link(card, label("history") + " →", dashRun(row.type, row.path, row.run), "dash-action-link");
            }
          }
        }
        if (hasWorkMenu) {
          link(activeBox, label("viewAllWork") + " →", allWorkPath, "dash-view-all-work");
        }
      });
    }

    if (extensionsSlot) {
      const extWidgets = typeof NervExtensionRegistry !== "undefined"
        ? NervExtensionRegistry.resolveDashboardWidgets("extensions")
        : [];
      if (!extWidgets.length) {
        extensionsSlot.replaceChildren();
      } else {
        const extSig = JSON.stringify([lang, zone, workspaceID, extWidgets.map(w => [w.pluginId, w.id, w.order])]);
        renderPanel(extensionsSlot, "dashboard-extensions", extSig, root => {
          const grid = add(root, "div", "dash-details-grid");
          for (const w of extWidgets) {
            const box = add(grid, "section", "dash-box dash-plugin-widget");
            box.dataset.pluginId = w.pluginId;
            box.dataset.widgetId = w.id;
            try {
              if (typeof w.render === "function") {
                w.render(box, { zone, workspaceID, lang, navigate: p => go(p), data, model });
              }
            } catch (_) { /* isolate plugin widget errors */ }
          }
        });
      }
    }

    if (prevWinY > 0 && typeof window !== "undefined" && Math.abs((window.scrollY || 0) - prevWinY) > 1) {
      window.scrollTo(prevWinX, prevWinY);
    }
    if (deskEl && prevDeskTop > 0 && Math.abs((deskEl.scrollTop || 0) - prevDeskTop) > 1) {
      deskEl.scrollTop = prevDeskTop;
    }
  });
