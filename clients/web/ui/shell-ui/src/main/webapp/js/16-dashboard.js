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
        if (key === "routines") snapshot.runs = body.runs || [];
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
          readiness:row.readiness,back, blockers:[...new Set(blockers)], reason:bm?.reason || warning?.message});
      }
    }
    return {actions:[...actions.values()].sort((a,b) => a.rank-b.rank || (a.first || Infinity)-(b.first || Infinity)),
      work:[...work.values()], owners:[...owners].sort(), deployed:[...deployed.values()], pipeline};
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
        for (const v of options) input.add(new Option(key === "seat_id" ? v : label(v),v));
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
          add(line,"small","",[label(row.type),label(status),row.owner,dashStamp(row.at)].filter(Boolean).join(" · "));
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
          add(head,"small","dash-action-meta",[label(row.type), row.owner || label("unassigned"), row.at ? dashStamp(row.at) : ""].filter(Boolean).join(" · "));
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
