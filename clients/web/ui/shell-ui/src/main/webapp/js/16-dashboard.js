  // Dashboard reads use the same authorization, ETags and cancellation as the detail screens.
  async function loadDashboard(scope, options) {
    const reads = {cases: "cases" + scope + "&dashboard=1", routines: "routines/runs" + scope + "&range=7d&limit=100",
      releases: "releases" + scope + "&async=1&dashboard=1"};
    if (menus.some(m => m.id === "inbox")) reads.inbox = "inbox" + scope;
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
      } catch (err) {
        if (err?.status === 401 || err?.name === "AbortError") throw err;
        snapshot.errors.push(key);
      }
    }));
    snapshot.at = Date.now();
    return snapshot;
  }

  const dashKinds = ["running", "delayed", "failed", "scheduled"];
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
  const DASH_HILL_POS = {
    triage: 10, investigating: 24, coordinating: 34, pact_drafted: 44,
    crest_review: 50, blocked_on_decision: 52, at_risk: 48, blocked: 48,
    cell_running: 64, gate_checking: 78, integrating: 88
  };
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
  function dashboardDailyTrend(data, currentZone, workspace, filters) {
    const visible = item => item && (!item.zone || item.zone === currentZone) &&
      (!workspace || !item.workspace_id || item.workspace_id === workspace);
    const now = Number(data.at) || Date.now();
    const dayMs = 86400000;
    const todayStart = Math.floor(now / dayMs) * dayMs;
    const buckets = [];
    for (let i = 6; i >= 0; i--) {
      const start = todayStart - i * dayMs;
      buckets.push({start, end: start + dayMs, ok: 0, fail: 0, total: 0});
    }
    const addPoint = (ts, failed) => {
      if (!ts) return;
      const idx = Math.floor((ts - buckets[0].start) / dayMs);
      if (idx < 0 || idx >= buckets.length) return;
      if (failed) buckets[idx].fail++;
      else buckets[idx].ok++;
      buckets[idx].total++;
    };
    const seen = new Set();
    if (!filters.type || filters.type === "routine") {
      for (const r of (data.runs || []).filter(visible)) {
        if (filters.seat_id && r.seat_id !== filters.seat_id) continue;
        const key = "rt:" + (r.run_id || r.started_at);
        if (seen.has(key)) continue;
        seen.add(key);
        const ts = dashTime(r.finished_at || r.started_at);
        const failed = ["error", "failed", "interrupted", "backoff", "incomplete"].includes(String(r.status || "").toLowerCase());
        addPoint(ts, failed);
      }
    }
    if (!filters.type || filters.type === "case") {
      for (const c of (data.cases || []).filter(c => visible(c) && !c.archived)) {
        for (const o of (c.recent_outputs || []).filter(visible)) {
          const seat = o.seat_id || c.assigned_seat;
          if (filters.seat_id && seat !== filters.seat_id) continue;
          const key = "c:" + (o.run_id || o.output_id || (c.case_id + ":" + o.created_at));
          if (seen.has(key)) continue;
          seen.add(key);
          const ts = dashTime(o.created_at);
          const failed = ["error", "failed", "interrupted", "incomplete"].includes(String(o.status || "").toLowerCase());
          addPoint(ts, failed);
        }
      }
    }
    return buckets;
  }
  function dashboardHillPoints(casesMap, filters, awaiting) {
    if (filters.type === "routine") return [];
    const points = [];
    const bucketCounts = new Map();
    for (const [id, c] of casesMap) {
      if (c.aborted || ["closed", "verified"].includes(c.state)) continue;
      const seat = c.active_runs?.[0]?.seat_id || c.assigned_seat || "";
      if (filters.seat_id && seat !== filters.seat_id) continue;
      const baseX = DASH_HILL_POS[c.state] ?? 30;
      const slot = bucketCounts.get(baseX) || 0;
      bucketCounts.set(baseX, slot + 1);
      const offset = slot === 0 ? 0 : (slot % 2 === 1 ? 1 : -1) * Math.ceil(slot / 2) * 3.5;
      const x = Math.max(6, Math.min(94, baseX + offset));
      const y = 84 - 62 * Math.sin((Math.PI * x) / 100);
      const meta = c.dashboard || {};
      const recent = (c.recent_outputs || [])[0];
      const alert = Boolean(meta.held || meta.checked || c.retry_blocker ||
        ["at_risk", "blocked", "blocked_on_decision"].includes(c.state) ||
        (recent && ["failed", "interrupted", "incomplete"].includes(recent.status)) ||
        awaiting.has(id));
      points.push({id, title: c.goal || id, state: c.state, seat, x, y, alert, path: dashCase(id)});
    }
    return points;
  }
  function dashboardCompanionRails(data, casesMap, visibleRoutines, visibleRuns, workRows, filters) {
    const now = Number(data.at) || Date.now();
    const pastMs = 24 * 3600000;
    const futureMs = 6 * 3600000;
    const winStart = now - pastMs;
    const winSpan = pastMs + futureMs;
    const pct = ts => Math.max(0, Math.min(98, ((ts - winStart) / winSpan) * 100));
    const map = new Map();
    const ensure = seat => {
      const id = seat || "";
      if (!id) return null;
      if (!map.has(id)) map.set(id, {seat: id, caseCount: 0, routineCount: 0, items: []});
      return map.get(id);
    };
    for (const row of workRows) {
      const rail = ensure(row.owner);
      if (!rail) continue;
      if (row.type === "case") rail.caseCount++;
      else rail.routineCount++;
      const ts = row.at || now;
      const clampedTs = row.status === "scheduled" ? Math.min(now + futureMs, Math.max(now, ts)) : Math.max(winStart, Math.min(now, ts));
      const left = pct(clampedTs);
      const width = row.status === "running" || row.status === "delayed" ? Math.max(6, pct(now) - left + 3) : 6;
      rail.items.push({
        kind: row.status,
        type: row.type,
        id: row.id,
        title: row.title || row.id,
        at: row.at,
        left: Math.min(92, left),
        width: Math.min(100 - Math.min(92, left), Math.max(5, width)),
        path: row.run ? dashRun(row.type, row.path, row.run) : row.path
      });
    }
    if (!filters.type || filters.type === "routine") {
      for (const r of visibleRuns) {
        if (!r.seat_id || (filters.seat_id && r.seat_id !== filters.seat_id)) continue;
        const start = dashTime(r.started_at);
        const end = dashTime(r.finished_at) || start;
        if (!start || end < winStart) continue;
        const rail = ensure(r.seat_id);
        if (!rail) continue;
        if (rail.items.some(it => it.id === r.run_id || (it.id === r.routine_id && it.kind !== "scheduled"))) continue;
        const failed = ["error", "failed", "interrupted", "backoff", "incomplete"].includes(String(r.status || "").toLowerCase());
        const left = pct(Math.max(winStart, start));
        const right = pct(Math.min(now, Math.max(start + 1800000, end)));
        rail.items.push({
          kind: failed ? "failed" : "done",
          type: "routine",
          id: r.run_id || r.routine_id,
          title: r.routine_title || r.title || r.routine_id || r.run_id,
          at: end,
          left: Math.min(92, left),
          width: Math.max(4, Math.min(28, right - left)),
          path: r.run_id ? dashRun("routine", "/work/routines/" + encodeURIComponent(r.routine_id || ""), r.run_id) : "/work/routines/" + encodeURIComponent(r.routine_id || "")
        });
      }
      for (const rt of visibleRoutines) {
        if (rt.seat_id && (!filters.seat_id || rt.seat_id === filters.seat_id)) ensure(rt.seat_id);
      }
    }
    if (!filters.type || filters.type === "case") {
      for (const c of casesMap.values()) {
        if (c.assigned_seat && (!filters.seat_id || c.assigned_seat === filters.seat_id)) ensure(c.assigned_seat);
      }
    }
    const active = [], idle = [];
    for (const rail of map.values()) {
      rail.items.sort((a, b) => (a.at || 0) - (b.at || 0));
      if (rail.items.length) active.push(rail);
      else idle.push(rail.seat);
    }
    active.sort((a, b) => b.items.length - a.items.length || a.seat.localeCompare(b.seat));
    idle.sort();
    return {active, idle, nowPct: pct(now)};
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
      const releaseRow = releases.get(target?.release_id);
      const upstream = releaseRow?.blocking_upstreams?.[target?.stage_id];
      const outputs = (c.recent_outputs || []).filter(o => visible(o) && o.case_id === id)
        .sort((a,b) => dashTime(b.created_at) - dashTime(a.created_at));
      const active = (c.active_runs || []).find(r => visible(r) && (!r.case_id || r.case_id === id));
      const recent = outputs[0];
      const at = dashTime(active?.updated_at || active?.started_at || recent?.created_at || meta.last_at);
      const failed = recent && ["failed","interrupted","incomplete"].includes(recent.status);
      const open = !["closed","verified"].includes(c.state) && !c.aborted;
      const blocked = open && (meta.held || meta.checked || c.state === "at_risk" || c.state === "blocked" || (c.state === "blocked_on_decision" && !awaiting.has(id)) || c.retry_blocker);
      if (blocked) {
        const reason = [
          meta.checked && target ? target.stage_id + " · " + meta.checked + " " + dashText("checks") : "",
          upstream ? upstream + " · " + dashText("prerequisite") : "",
          c.retry_blocker || (meta.held ? dashText("held") : ""), failed && recent.headline, c.goal
        ].filter(Boolean).join(" · ");
        const next = [upstream && dashText("finishStage"), meta.held ? dashText("resume") : dashText("inspect")].filter(Boolean).join(" · ");
        action(id, "blocked", meta.checked ? 1 : 2, dashText("blocked"), reason, next, dashCase(id) + (target ? "?tab=runs" : ""),
          dashTime(meta.first_at || meta.last_at) || at, dashTime(meta.last_at) || at, meta.attempts || 1,
          upstream ? "/releases/stages/" + encodeURIComponent(upstream) : "");
      } else if (open && !active && failed) {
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
      const running = active || (open && !blocked && !failed && ["cell_running","gate_checking","investigating","integrating"].includes(c.state));
      const status = running ? delayed(at) ? "delayed" : "running" : open && c.queued ? "scheduled" :
        failed && data.at - at < 7 * 86400000 ? "failed" : "";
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
    const visibleRoutines = [...new Map((data.routines || []).filter(visible).map(r => [r.id, r])).values()];
    const visibleRuns = [...runs.values()];
    return {actions:[...actions.values()].sort((a,b) => a.rank-b.rank || (a.first || Infinity)-(b.first || Infinity)),
      work:workList, owners:[...owners].sort(), deployed:[...deployed.values()], pipeline,
      trend: dashboardDailyTrend(data, currentZone, workspace, filters),
      hill: dashboardHillPoints(cases, filters, awaiting),
      rails: dashboardCompanionRails(data, cases, visibleRoutines, visibleRuns, workList, filters)};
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
    renderPanel($("nerv-view"), "dashboard", source + location.search, root => {
      const wrap = add(root,"div","dash");
      const top = add(wrap,"div","dash-top");
      const sync = add(top,"span","", [label(data.external_refreshing ? "loading" : data.errors.length ? "partial" : "updated"), dashStamp(data.at)].join(" · "));
      sync.id = "dash-sync";
      sync.setAttribute("role","status");
      const refresh = add(top,"button","",label("refresh"));
      refresh.onclick = () => render({refreshing:true});
      if (data.errors.length) add(wrap,"p","dash-alert",label("unavailable") + " · " + data.errors.map(label).join(", ")).setAttribute("role","alert");
      const grid = add(wrap,"div","dash-grid");
      function section(key, extraCls = "") {
        const box = add(grid,"section",("dash-box dash-" + key + (extraCls ? " " + extraCls : "")));
        add(box,"h2","",label(key));
        return box;
      }
      const flow = section("flow", list ? "" : "dash-span-full");
      const bar = add(flow,"div","dash-bar");
      function select(key, options) {
        const input = add(bar,"select");
        input.setAttribute("aria-label",label(key));
        input.add(new Option(label(key),""));
        for (const v of options) input.add(new Option(key === "seat_id" ? seatName(v) : label(v),v));
        input.value = filters[key] || "";
        input.onchange = () => go(route({[key]:input.value}));
      }
      select("type",["case","routine"]);
      select("seat_id",[...new Set([...model.owners,filters.seat_id].filter(Boolean))]);
      select("status",dashKinds);
      const incomplete = data.errors.some(k => (k === "cases" && filters.type !== "routine") || (k === "routines" && filters.type !== "case"));
      if (incomplete) add(flow,"p","dash-alert",label("partial"));
      const metrics = add(flow,"div","dash-metrics");
      for (const status of dashKinds.filter(k => !filters.status || filters.status === k)) {
        const rows = model.work.filter(w => w.status === status).sort((a,b) => status === "scheduled" ? a.at-b.at : b.at-a.at);
        const metric = link(metrics,"",route({status},true),"dash-kpi");
        metric.dataset.flow = status;
        add(metric,"span","dash-kpi-label",label(status));
        add(metric,"strong","dash-kpi-count",incomplete ? "—" : rows.length);
        if (!list) continue;
        if (!rows.length && !incomplete && filters.status) add(flow,"p","",label("empty"));
        for (const row of rows) {
          const line = add(flow,"article","dash-row");
          add(line,"small","",[label(row.type),label(status),seatName(row.owner),dashStamp(row.at)].filter(Boolean).join(" · "));
          link(line,row.id + " · " + row.title,row.path);
          if (row.run) {
            link(line,label("history") + " →",dashRun(row.type, row.path, row.run));
          }
        }
      }
      if (list) {
        if (!filters.status && !model.work.length && !incomplete) add(flow,"p","",label("empty"));
        link(flow,label("home"),route({},false));
        return;
      }
      // Status ratio stacked bar + 7-day execution trend mini SVG chart
      const flowViz = add(flow,"div","dash-flow-viz");
      const statusCounts = dashKinds.map(status => ({
        status,
        count: model.work.filter(w => w.status === status).length
      }));
      const totalFlow = statusCounts.reduce((sum, s) => sum + s.count, 0);
      if (!incomplete && totalFlow > 0) {
        const ratioWrap = add(flowViz,"div","dash-ratio-wrap");
        add(ratioWrap,"span","dash-viz-title",label("flowRatio"));
        const ratioBar = add(ratioWrap,"div","dash-flow-ratio");
        ratioBar.setAttribute("role","group");
        ratioBar.setAttribute("aria-label",label("flowRatio"));
        for (const s of statusCounts) {
          if (!s.count) continue;
          const seg = link(ratioBar,"",route({status:s.status},true),"dash-ratio-seg");
          seg.dataset.ratioFlow = s.status;
          seg.style.flexGrow = String(s.count);
          seg.setAttribute("aria-label",label(s.status) + " " + s.count);
          seg.title = label(s.status) + ": " + s.count;
        }
      }
      const trendWrap = add(flowViz,"div","dash-trend-wrap");
      const trendHead = add(trendWrap,"div","dash-viz-head");
      add(trendHead,"span","dash-viz-title",label("trend7d"));
      const trendLegend = add(trendHead,"span","dash-viz-legend");
      add(trendLegend,"span","dash-legend-item is-ok",label("trendOk"));
      add(trendLegend,"span","dash-legend-item is-fail",label("trendFail"));
      const maxDay = Math.max(0, ...model.trend.map(b => b.total));
      if (incomplete) {
        add(trendWrap,"small","dash-viz-muted",label("partial"));
      } else if (!maxDay) {
        add(trendWrap,"small","dash-viz-muted",label("trendEmpty"));
      } else {
        const svgNS = "http://www.w3.org/2000/svg";
        const svg = document.createElementNS(svgNS, "svg");
        svg.setAttribute("class","dash-trend-svg");
        svg.setAttribute("viewBox","0 0 210 46");
        svg.setAttribute("role","img");
        const totalOk = model.trend.reduce((s,b) => s + b.ok, 0);
        const totalFail = model.trend.reduce((s,b) => s + b.fail, 0);
        svg.setAttribute("aria-label",label("trend7d") + " · " + label("trendOk") + " " + totalOk + ", " + label("trendFail") + " " + totalFail);
        model.trend.forEach((b, i) => {
          const x = i * 30 + 6;
          const w = 18;
          const failH = b.fail ? Math.max(3, Math.round((b.fail / maxDay) * 28)) : 0;
          const okH = b.ok ? Math.max(3, Math.round((b.ok / maxDay) * 28)) : 0;
          const base = 32;
          if (okH) {
            const rect = document.createElementNS(svgNS, "rect");
            rect.setAttribute("x", String(x));
            rect.setAttribute("y", String(base - okH));
            rect.setAttribute("width", String(w));
            rect.setAttribute("height", String(okH));
            rect.setAttribute("rx","3");
            rect.setAttribute("class","dash-trend-bar-ok");
            svg.append(rect);
          }
          if (failH) {
            const rect = document.createElementNS(svgNS, "rect");
            rect.setAttribute("x", String(x));
            rect.setAttribute("y", String(Math.max(2, base - okH - failH)));
            rect.setAttribute("width", String(w));
            rect.setAttribute("height", String(failH));
            rect.setAttribute("rx","3");
            rect.setAttribute("class","dash-trend-bar-fail");
            svg.append(rect);
          }
          if (!okH && !failH) {
            const rect = document.createElementNS(svgNS, "rect");
            rect.setAttribute("x", String(x));
            rect.setAttribute("y", String(base - 2));
            rect.setAttribute("width", String(w));
            rect.setAttribute("height","2");
            rect.setAttribute("rx","1");
            rect.setAttribute("class","dash-trend-bar-empty");
            svg.append(rect);
          }
          const dayLbl = document.createElementNS(svgNS, "text");
          dayLbl.setAttribute("x", String(x + w / 2));
          dayLbl.setAttribute("y", "43");
          dayLbl.setAttribute("text-anchor","middle");
          dayLbl.setAttribute("class","dash-trend-label");
          const dObj = new Date(b.start);
          dayLbl.textContent = (dObj.getMonth() + 1) + "/" + dObj.getDate();
          svg.append(dayLbl);
        });
        trendWrap.append(svg);
      }
      const box = section("actions");
      if (!model.actions.length) add(box,"p","",label(data.errors.length ? "partial" : "clear"));
      for (const item of model.actions) {
        const row = add(box,"article","dash-row");
        row.dataset.priority = item.rank <= 0 ? "critical" : item.rank === 1 ? "high" : "normal";
        const head = add(row,"div","dash-head");
        add(head,"strong",item.rank <= 1 ? "dash-alert dash-priority-badge" : "dash-priority-badge",item.label);
        add(head,"span","dash-target",item.target);
        const metaText = formatDashActionMeta(item);
        if (metaText) add(head,"small","dash-action-meta",metaText);
        add(row,"p","dash-reason",item.reason);
        const actionLinks = add(row,"div","dash-action-links");
        if (item.stage) link(actionLinks,label("upstream"),item.stage,"dash-action-link");
        link(actionLinks,item.next + " →",item.path,"dash-action-link is-primary");
      }
      const release = section("releases");
      if (data.errors.includes("releases")) {
        add(release,"p","dash-alert",label("unavailable"));
      } else {
        const liveGroup = add(release,"div","dash-release-group");
        liveGroup.dataset.releaseGroup = "live";
        add(liveGroup,"h3","",label("live"));
        if (!model.deployed.length) add(liveGroup,"p","",label("noReceipt"));
        for (const d of model.deployed) {
          const a = link(liveGroup,"",d.path,"dash-head dash-release-live-row");
          add(a,"strong","",d.stage);
          add(a,"span","dash-release-ver",(d.rollback ? label("rollback") + " · " : "") + (d.version || label("unknown")));
          add(a,"small","",dashStamp(d.at));
        }
        const candGroup = add(release,"div","dash-release-group");
        candGroup.dataset.releaseGroup = "candidates";
        add(candGroup,"h3","",label("pipeline"));
        if (!model.pipeline.length) add(candGroup,"p","",label("empty"));
        for (const r of model.pipeline) {
          const row = add(candGroup,"article","dash-row");
          if (r.blockers.length || ["failed","blocked"].includes(r.back)) row.dataset.blocked = "";
          link(row,[r.version || r.id,r.sha?.slice(0,8),r.state].filter(Boolean).join(" · "),r.path,"dash-release-title");
          if (r.stages?.length) {
            const stageBar = add(row,"div","dash-stage-bar lineage-bar");
            stageBar.setAttribute("role","list");
            stageBar.setAttribute("aria-label",(r.version || r.id) + " · " + label("stageBar"));
            r.stages.forEach((st, idx) => {
              if (idx > 0) {
                const arrow = add(stageBar,"span","dash-stage-sep","→");
                arrow.setAttribute("aria-hidden","true");
              }
              const node = link(stageBar,st.stage,st.path,"dash-stage-node");
              node.setAttribute("role","listitem");
              node.dataset.tone = st.tone;
              node.setAttribute("aria-label",st.stage + " · " + st.state);
            });
          }
          const {milestones_passed:done, milestones_total:total} = r.readiness || {};
          if (Number.isInteger(total) && total > 0 && Number.isInteger(done) && done >= 0 && done <= total) {
            const gateRow = add(row,"div","dash-gate-progress");
            const progress = add(gateRow,"progress");
            progress.max = total;
            progress.value = done;
            progress.setAttribute("aria-label",(r.version || r.id) + " · " + label("progress"));
            add(gateRow,"small","",label("gatesPassed") + " " + done + " / " + total);
          } else {
            add(row,"small","dash-gate-unknown",label("gatesUnknown"));
          }
          if (r.back) add(row,"p","dash-blocker-item",[label("merge"),r.back,r.reason].filter(Boolean).join(" · "));
          for (const reason of r.blockers) add(row,"p","dash-blocker-item",reason);
        }
      }
      // Companion timeline rail chart + reused .workload-bar
      const railBox = section("rails", "dash-span-full dash-rails");
      const railSub = add(railBox,"div","dash-viz-head");
      add(railSub,"small","dash-viz-muted",label("railsWindow"));
      const railLegend = add(railSub,"span","dash-viz-legend");
      add(railLegend,"span","dash-legend-item is-running",label("running"));
      add(railLegend,"span","dash-legend-item is-delayed",label("delayed"));
      add(railLegend,"span","dash-legend-item is-fail",label("failed"));
      add(railLegend,"span","dash-legend-item is-scheduled",label("scheduled"));
      if (incomplete) {
        add(railBox,"p","dash-alert",label("partial"));
      } else if (!model.rails.active.length && !model.rails.idle.length) {
        add(railBox,"p","",label("railsEmpty"));
      } else {
        const railList = add(railBox,"div","dash-rail-list");
        for (const rail of model.rails.active) {
          const rowEl = add(railList,"div","dash-rail-row");
          const headEl = add(rowEl,"div","dash-rail-head");
          link(headEl,seatName(rail.seat),"/companions/" + encodeURIComponent(rail.seat) + "?tab=work","dash-rail-seat");
          const totalLoad = rail.caseCount + rail.routineCount;
          if (totalLoad > 0) {
            const wBar = add(headEl,"div","workload-bar dash-rail-workload");
            wBar.setAttribute("aria-hidden","true");
            if (rail.caseCount) {
              const segC = add(wBar,"span","workload-bar-cases");
              segC.style.flexGrow = String(rail.caseCount);
            }
            if (rail.routineCount) {
              const segR = add(wBar,"span","workload-bar-routines");
              segR.style.flexGrow = String(rail.routineCount);
            }
            add(headEl,"small","dash-rail-counts",label("case") + " " + rail.caseCount + " · " + label("routine") + " " + rail.routineCount);
          }
          const track = add(rowEl,"div","dash-rail-track");
          track.setAttribute("role","list");
          track.setAttribute("aria-label",seatName(rail.seat) + " · " + label("rails"));
          const nowLine = add(track,"span","dash-rail-now");
          nowLine.style.left = model.rails.nowPct.toFixed(1) + "%";
          nowLine.title = label("railsNow");
          nowLine.setAttribute("aria-hidden","true");
          const laneEnds = [];
          for (const seg of rail.items.slice(-8)) {
            const effWidth = Math.max(seg.width, 10);
            const effLeft = Math.min(100 - effWidth, seg.left);
            let lane = laneEnds.findIndex(end => end <= effLeft + 0.5);
            if (lane < 0) {
              lane = laneEnds.length;
              laneEnds.push(effLeft + effWidth);
            } else {
              laneEnds[lane] = effLeft + effWidth;
            }
            const segLink = link(track,seg.id,seg.path,"dash-rail-seg");
            segLink.setAttribute("role","listitem");
            segLink.dataset.kind = seg.kind;
            segLink.style.setProperty("--rail-left", effLeft.toFixed(1) + "%");
            segLink.style.setProperty("--rail-width", effWidth.toFixed(1) + "%");
            segLink.style.setProperty("--rail-lane", String(lane));
            const segLabel = [label(seg.kind), seg.id, seg.title, seg.at ? dashStamp(seg.at) : ""].filter(Boolean).join(" · ");
            segLink.setAttribute("aria-label", segLabel);
            segLink.title = segLabel;
          }
          if (laneEnds.length > 1) track.style.setProperty("--rail-lanes", String(laneEnds.length));
        }
        if (model.rails.idle.length) {
          const idleDetails = add(railBox,"details","dash-rails-idle");
          add(idleDetails,"summary","",label("railsIdle").replace("{count}", String(model.rails.idle.length)));
          const idleWrap = add(idleDetails,"div","dash-rails-idle-list");
          for (const seat of model.rails.idle) {
            link(idleWrap,seatName(seat),"/companions/" + encodeURIComponent(seat) + "?tab=work","dash-idle-seat-link");
          }
        }
      }

      // Active case Hill Chart (reusing .hill-pin & data-alert="true" tokens)
      const hillBox = section("hill", "dash-span-full dash-hill");
      if (data.errors.includes("cases") && filters.type !== "routine") {
        add(hillBox,"p","dash-alert",label("partial"));
      } else if (!model.hill.length) {
        add(hillBox,"p","",label("hillEmpty"));
      } else {
        const hillWrap = add(hillBox,"div","dash-hill-wrap");
        const svgNS = "http://www.w3.org/2000/svg";
        const svg = document.createElementNS(svgNS, "svg");
        svg.setAttribute("class","dash-hill-svg");
        svg.setAttribute("viewBox","0 0 600 115");
        svg.setAttribute("aria-hidden","true");
        const curve = document.createElementNS(svgNS, "path");
        curve.setAttribute("d","M 20 96 C 160 96, 210 20, 300 20 C 390 20, 440 96, 580 96");
        curve.setAttribute("class","dash-hill-curve");
        svg.append(curve);
        const mid = document.createElementNS(svgNS, "line");
        mid.setAttribute("x1","300"); mid.setAttribute("y1","16");
        mid.setAttribute("x2","300"); mid.setAttribute("y2","100");
        mid.setAttribute("class","dash-hill-mid");
        svg.append(mid);
        for (const pt of model.hill) {
          const cx = 20 + (pt.x / 100) * 560;
          const cy = 12 + (pt.y / 100) * 86;
          const cEl = document.createElementNS(svgNS, "circle");
          cEl.setAttribute("cx", cx.toFixed(1));
          cEl.setAttribute("cy", cy.toFixed(1));
          cEl.setAttribute("r", pt.alert ? "6" : "5");
          cEl.setAttribute("class","hill-pin");
          if (pt.alert) cEl.setAttribute("data-alert","true");
          svg.append(cEl);
        }
        hillWrap.append(svg);
        const axis = add(hillWrap,"div","dash-hill-axis");
        add(axis,"span","",label("hillExplore"));
        add(axis,"span","",label("hillExecute"));
        const pinList = add(hillBox,"div","dash-hill-pins");
        pinList.setAttribute("role","list");
        pinList.setAttribute("aria-label",label("hill"));
        for (const pt of model.hill) {
          const a = link(pinList,pt.id,pt.path,"dash-hill-pin-link");
          a.setAttribute("role","listitem");
          if (pt.alert) a.dataset.alert = "true";
          a.setAttribute("aria-label",[pt.id, pt.title, pt.state, pt.alert ? label("hillAlert") : ""].filter(Boolean).join(" · "));
          a.title = [pt.id, pt.title, pt.state].filter(Boolean).join(" · ");
        }
      }

      const activeBox = section("activeWork", "dash-span-full dash-active-work");
      const activeWorkRows = model.work
        .filter(w => w.status === "running" || w.status === "delayed")
        .sort((a,b) => (a.status === "delayed" ? -1 : 1) - (b.status === "delayed" ? -1 : 1) || b.at - a.at);
      if (incomplete) {
        add(activeBox,"p","dash-alert",label("partial"));
      } else if (!activeWorkRows.length) {
        add(activeBox,"p","",label("noActiveWork"));
      }
      if (activeWorkRows.length) {
        const activeList = add(activeBox,"div","dash-active-list");
        for (const row of activeWorkRows.slice(0, 6)) {
          const card = add(activeList,"article","dash-row dash-active-row");
          const head = add(card,"div","dash-head");
          add(head,"strong",row.status === "delayed" ? "dash-alert" : "",label(row.status));
          add(head,"span","dash-target",row.id);
          add(head,"small","dash-action-meta",[label(row.type), seatName(row.owner) || label("unassigned"), row.at ? dashStamp(row.at) : ""].filter(Boolean).join(" · "));
          link(card,row.title || row.id,row.path);
          if (row.run) {
            link(card,label("history") + " →",dashRun(row.type, row.path, row.run),"dash-action-link");
          }
        }
      }
      if (menus.some(m => m.path === "/work" || m.id === "cases")) {
        const allWorkPath = menus.some(m => m.path === "/work") ? "/work" : "/cases";
        link(activeBox,label("viewAllWork") + " →",allWorkPath,"dash-view-all-work");
      }
    });
  });
