  // CASE-NERV-1251: Pure Dashboard domain model (zero DOM dependencies).
  // Separates data aggregation, priority ranking, tone classification, and section signatures from 16-dashboard.js DOM rendering.
  const NervDashboardModel = (() => {
    const DASH_KINDS = Object.freeze(["running", "delayed", "failed", "scheduled"]);
    const RELEASE_BLOCKER_LIMIT = 2;

    function parseTime(value) {
      return Date.parse(value) || 0;
    }

    function summarizeReleaseBlockers(r, mergeLabel) {
      const items = [];
      if (r?.back) {
        const line = [mergeLabel || "Back-merge", r.back, r.reason].filter(Boolean).join(" · ");
        if (line) items.push(line);
      }
      for (const reason of (r?.blockers || [])) {
        const line = String(reason || "").trim();
        if (line && !items.includes(line)) items.push(line);
      }
      const visible = items.slice(0, RELEASE_BLOCKER_LIMIT);
      const hiddenCount = Math.max(0, items.length - visible.length);
      return { visible, hiddenCount, total: items.length };
    }

    function formatActionMeta(item, { dashText, dashStamp } = {}) {
      if (!item) return "";
      const txt = typeof dashText === "function" ? dashText : (k => k);
      const stamp = typeof dashStamp === "function" ? dashStamp : (v => (v ? String(v) : "—"));
      const parts = [];
      if (item.count > 1) {
        parts.push(txt("repeatCount").replace("{count}", String(item.count)));
      }
      if (item.last) {
        const timeLabel = item.timeKind === "requested" ? txt("requestedAt") : txt("lastOccurred");
        parts.push(timeLabel + " " + stamp(item.last));
      }
      return parts.join(" · ");
    }

    function buildReleaseStages(row) {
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

    function pickCurrentReleaseStage(stages) {
      if (!Array.isArray(stages) || !stages.length) return null;
      for (const tone of ["failed", "blocked", "active", "pending"]) {
        const hit = stages.find(st => st && st.tone === tone);
        if (hit) return hit;
      }
      return stages[stages.length - 1] || null;
    }

    function summarizeReleaseMilestones(release, readiness) {
      const schedule = Array.isArray(release?.test_schedule) ? release.test_schedule : [];
      if (schedule.length > 0) {
        let passed = 0, running = 0, failed = 0, blocked = 0, pending = 0;
        for (const m of schedule) {
          const st = String(m?.status || "").toLowerCase();
          if (st === "passed" || st === "waived") passed++;
          else if (st === "running" || st === "in_progress") running++;
          else if (st === "failed") failed++;
          else if (st === "blocked") blocked++;
          else pending++;
        }
        return { passed, running, failed, blocked, pending, total: schedule.length };
      }
      const done = readiness?.milestones_passed;
      const total = readiness?.milestones_total;
      if (Number.isInteger(total) && total > 0 && Number.isInteger(done) && done >= 0 && done <= total) {
        return { passed: done, running: 0, failed: 0, blocked: 0, pending: total - done, total };
      }
      return null;
    }

    function summarizeReleaseCases(release, casesMap) {
      const ids = Array.isArray(release?.included_cases) ? release.included_cases.filter(Boolean) : [];
      if (!ids.length) return null;
      let known = 0, done = 0, running = 0, blocked = 0;
      for (const cid of ids) {
        const c = casesMap && typeof casesMap.get === "function" ? casesMap.get(cid) : null;
        if (!c) continue;
        known++;
        if (c.state === "verified" || c.state === "closed") done++;
        else if (c.state === "cell_running" || c.state === "downhill") running++;
        else if (c.state === "blocked_on_decision" || c.aborted) blocked++;
      }
      return { total: ids.length, known, done, running, blocked };
    }

    function summarizeReleasePRs(prReport) {
      if (!prReport || typeof prReport !== "object") return null;
      if (Number.isInteger(prReport.total) && prReport.total > 0) {
        const merged = Number.isInteger(prReport.merged) ? prReport.merged : 0;
        const open = Number.isInteger(prReport.open) ? prReport.open : Math.max(0, prReport.total - merged);
        return { merged, open, total: prReport.total };
      }
      if (Array.isArray(prReport.prs) && prReport.prs.length > 0) {
        let merged = 0, open = 0;
        for (const pr of prReport.prs) {
          const st = String(pr?.state || "").toLowerCase();
          if (st === "merged") merged++;
          else if (st === "open") open++;
        }
        return { merged, open, total: prReport.prs.length };
      }
      return null;
    }

    function resolveReleaseNextAction(row, { back, bm, failed, blockers, milestoneSummary, txt }) {
      const r = row?.release || {};
      if (failed) {
        return r.deployment?.rollout?.error || r.deployment?.rollback_reason || txt("inspectRelease");
      }
      if (["blocked", "failed"].includes(back)) {
        return bm?.next_action || txt("inspectRelease");
      }
      if (row?.blocking_upstreams && Object.keys(row.blocking_upstreams).length > 0) {
        return txt("finishStage");
      }
      if (milestoneSummary && (milestoneSummary.failed > 0 || milestoneSummary.blocked > 0)) {
        return txt("releaseNextFixGate");
      }
      if (milestoneSummary && milestoneSummary.running > 0) {
        return txt("releaseNextWaitGate");
      }
      if (row?.readiness?.ready) {
        return txt("releaseNextDeploy");
      }
      if (Array.isArray(blockers) && blockers.length > 0) {
        return txt("inspectRelease");
      }
      return "";
    }

    function buildDashboardModel(data, currentZone, workspace, filters, { dashText, hasWorkMenu } = {}) {
      const txt = typeof dashText === "function" ? dashText : (k => k);
      const workMenu = Boolean(hasWorkMenu);
      const dashCase = id => (workMenu ? "/work/cases/" : "/cases/") + encodeURIComponent(id);
      const dashRelease = id => "/releases/" + encodeURIComponent(id);
      const dashRun = (type, path, runId) => {
        const run = encodeURIComponent(runId);
        return workMenu ? "/work/runs/" + run : path + (type === "case" ? "?tab=runs&run=" : "?run=") + run;
      };
      const visible = item => item && (!item.zone || item.zone === currentZone) &&
        (!workspace || !item.workspace_id || item.workspace_id === workspace);
      const cases = new Map((data.cases || []).filter(c => visible(c) && !c.archived).map(c => [c.case_id, c]));
      const releases = new Map((data.releases || []).filter(row => visible(row.release)).map(row => [row.release.release_id, row]));
      const actions = new Map(), work = new Map(), deployed = new Map(), pipeline = [];
      const owners = new Set();
      const delayed = at => at && data.at - at >= 15 * 60000;

      function action(target, cause, rank, label, reason, next, path, first, last = first, count = 1, stage = "", timeKind = "occurred", extra = {}) {
        const key = JSON.stringify([target, cause]);
        const prev = actions.get(key);
        if (prev) {
          prev.count += count;
          if (first && (!prev.first || first < prev.first)) prev.first = first;
          prev.last = Math.max(prev.last, last);
          prev.rank = Math.min(prev.rank, rank);
          if (!prev.decisionId && extra.decisionId) prev.decisionId = extra.decisionId;
          if (!prev.actionKind && extra.actionKind) prev.actionKind = extra.actionKind;
          if (!prev.caseId && extra.caseId) prev.caseId = extra.caseId;
          if (!prev.seatId && extra.seatId) prev.seatId = extra.seatId;
        } else {
          actions.set(key, {
            target, rank, label, reason, next, path, first, last, count, stage, timeKind,
            decisionId: extra.decisionId || "",
            actionKind: extra.actionKind || "",
            caseId: extra.caseId || "",
            seatId: extra.seatId || ""
          });
        }
      }
      function flow(type, id, title, owner, status, at, path, run) {
        if (owner) owners.add(owner);
        if ((filters?.type && filters.type !== type) || (filters?.seat_id && filters.seat_id !== owner)) return;
        work.set(type + "/" + id, { type, id, title, owner, status, at, path, run });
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
        const at = parseTime(d.requested_at || d.created_at || c?.dashboard?.requested?.[d.decision_id]);
        const cause = [d.kind, d.headline, d.blocking_impact].join("/");
        action(id, cause, d.risk_tier === "high" ? 1 : d.blocking_case ? 2 : 3,
          txt("approval"), [d.headline, d.blocking_impact].filter(Boolean).join(" · ") || d.kind,
          txt("review"), "/inbox?decision=" + encodeURIComponent(d.decision_id), at, at, 1, "", "requested",
          { decisionId: d.decision_id, actionKind: "approval" });
      }

      for (const [id, c] of cases) {
        const target = c.verification_target, meta = c.dashboard || {};
        const progress = c.progress?.execution_state ? {...c.progress, state: c.progress.execution_state} : c.progress || {};
        if (progress.history) continue;
        const releaseRow = releases.get(target?.release_id);
        const upstream = releaseRow?.blocking_upstreams?.[target?.stage_id];
        const outputs = (c.output_statuses || c.recent_outputs || []).filter(o => visible(o) && o.case_id === id)
          .sort((a, b) => parseTime(b.created_at) - parseTime(a.created_at));
        const active = !["blocked", "decision", "finished"].includes(progress.state) && (c.active_runs || []).find(r => visible(r) && (!r.case_id || r.case_id === id));
        const recent = outputs[0];
        const at = parseTime(active?.updated_at || active?.started_at || recent?.created_at || meta.last_at);
        const failed = recent && ["failed", "interrupted", "incomplete"].includes(recent.status);
        const open = !["closed", "verified"].includes(c.state) && !c.aborted;
        const blocked = open && (["blocked", "review"].includes(progress.state) || meta.held || meta.checked || c.state === "at_risk" || c.state === "blocked" || (c.state === "blocked_on_decision" && !awaiting.has(id)) || c.retry_blocker);
        if (blocked) {
          const reason = [
            progress.owner, progress.target, progress.reason,
            meta.checked && target ? target.stage_id + " · " + meta.checked + " " + txt("checks") : "",
            upstream ? upstream + " · " + txt("prerequisite") : "",
            c.retry_blocker || (meta.held ? txt("held") : ""), failed && recent.headline, c.goal
          ].filter(Boolean).join(" · ");
          const next = progress.next || [upstream && txt("finishStage"), meta.held ? txt("resume") : txt("inspect")].filter(Boolean).join(" · ");
          action(id, "blocked", meta.checked ? 1 : 2, txt("blocked"), reason, next, dashCase(id) + (target ? "?tab=runs" : ""),
            parseTime(meta.first_at || meta.last_at) || at, parseTime(meta.last_at) || at, meta.attempts || 1,
            upstream ? "/releases/stages/" + encodeURIComponent(upstream) : "", "occurred", {
              actionKind: "blocked",
              caseId: id,
              seatId: c.assigned_seat || ""
            });
        } else if (open && !active && failed && !["waiting", "queued", "ready", "decision"].includes(progress.state)) {
          const cause = recent.runtime_error || recent.headline || recent.status;
          const streak = [];
          for (const o of outputs) {
            if (o.status !== recent.status || (o.runtime_error || o.headline || o.status) !== cause) break;
            streak.push(o);
          }
          action(id, cause, 2, txt("executionFailed"), cause, recent.run_id ? txt("history") : txt("inspect"),
            recent.run_id ? dashRun("case", dashCase(id), recent.run_id) : dashCase(id),
            parseTime(streak.at(-1).created_at), at, streak.length, "", "occurred", {
              actionKind: "failed",
              caseId: id,
              seatId: c.assigned_seat || ""
            });
        }
        const running = active;
        const status = running ? delayed(at) ? "delayed" : "running" : open && c.queued && !["blocked", "decision"].includes(progress.state) ? "scheduled" :
          !["ready", "waiting", "decision"].includes(progress.state) && failed && data.at - at < 7 * 86400000 ? "failed" : "";
        if (status) flow("case", id, c.goal, active?.seat_id || c.assigned_seat, status, at, dashCase(id), active?.run_id || recent?.run_id);
      }

      const runs = new Map((data.runs || []).filter(visible).map(r => [r.run_id, r]));
      for (const rt of new Map((data.routines || []).filter(visible).map(r => [r.id, r])).values()) {
        const run = runs.get(rt.last_run_id);
        const running = rt.last_status === "running";
        const at = parseTime(running ? run?.started_at : run?.finished_at || rt.last_run_at);
        const failure = rt.auto_paused || ["error", "failed", "backoff"].includes(rt.last_status) || rt.consecutive_errors > 0;
        const path = (workMenu ? "/work/routines/" : "/routines/") + encodeURIComponent(rt.id);
        if (failure && !running) {
          const history = [...runs.values()].filter(r => r.routine_id === rt.id)
            .sort((a, b) => parseTime(b.started_at) - parseTime(a.started_at));
          const streak = [];
          for (const record of history) {
            if (!record.error || record.error !== rt.last_error || streak.length >= rt.consecutive_errors) break;
            streak.push(record);
          }
          action(rt.id, rt.last_error || rt.last_status, rt.auto_paused ? 1 : 2,
            txt("executionFailed"), rt.title + " · " + (rt.last_error || rt.last_status),
            rt.auto_paused ? txt("resume") : run ? txt("history") : txt("inspect"),
            !rt.auto_paused && run ? dashRun("routine", path, run.run_id) : path,
            parseTime(streak.at(-1)?.started_at) || at, at, streak.length || 1, "", "occurred", { actionKind: "failed" });
        }
        const status = running ? delayed(at) ? "delayed" : "running" :
          failure && data.at - at < 7 * 86400000 ? "failed" : rt.enabled && !rt.auto_paused && rt.next_run_at ? "scheduled" : "";
        if (status) flow("routine", rt.id, rt.title, rt.seat_id, status,
          status === "scheduled" ? parseTime(rt.next_run_at) : at, path, status === "scheduled" ? "" : rt.last_run_id);
      }

      const TERMINAL_BACK_MERGE_STATES = new Set(["merged", "skipped", "passed", "done", "completed", "not_applicable", "none"]);
      const TERMINAL_RELEASE_STATES = new Set(["released", "rolled_back", "aborted", "cancelled", "canceled", "closed"]);
      for (const [id, row] of releases) {
        const r = row.release, path = dashRelease(id);
        const receipts = r.deployment_receipts || [];
        const legacy = !receipts.length && r.deployment?.deployed_at && ["released", "rolled_back"].includes(r.state)
          ? [{ stage_id: r.project_id, environment: r.deployment.environment, deployed_at: r.deployment.deployed_at, version: r.version }] : [];
        for (const receipt of receipts.length ? receipts : legacy) {
          const stage = receipt.stage_id || receipt.environment;
          const key = JSON.stringify([r.target_repo_id, stage]);
          const rolled = r.stage_states?.[stage] === "rolled_back" || (r.state === "rolled_back" && (!r.project_id || r.project_id === stage));
          const at = parseTime((rolled && r.deployment?.rolled_back_at) || receipt.deployed_at);
          if (!deployed.has(key) || deployed.get(key).at < at) {
            const rollbackRef = r.stage_rollouts?.find(s => s.stage_id === stage)?.rollback_sha || r.deployment?.rollback_sha;
            const version = rolled ? rollbackRef || txt("unknown") : receipt.version || receipt.candidate_sha;
            deployed.set(key, { stage: [r.target_repo_id, stage].filter(Boolean).join(" · "), at, path, version, rollback: rolled });
          }
        }
        if (row.archived) continue;
        const bm = row.back_merge || r.back_merge;
        const warning = data.warnings?.find(w => w.release_id === id);
        const rawBackStatus = String(bm?.status || "").trim().toLowerCase();
        const backMergeActive = Boolean((rawBackStatus && !TERMINAL_BACK_MERGE_STATES.has(rawBackStatus)) || warning);
        const back = backMergeActive ? (rawBackStatus || txt("unmerged")) : "";
        const releaseState = String(r.state || "").trim().toLowerCase();
        const isTerminalRelease = TERMINAL_RELEASE_STATES.has(releaseState);
        const blockers = [];
        if (!isTerminalRelease) {
          blockers.push(...(row.readiness?.blockers || []));
          for (const [stage, up] of Object.entries(row.blocking_upstreams || {})) blockers.push(stage + " ← " + up + " · " + txt("prerequisite"));
          for (const [stage, report] of Object.entries(row.stage_readiness || {})) {
            for (const reason of report.blockers || []) blockers.push(stage + " · " + reason);
          }
          for (const m of r.test_schedule || []) {
            if (["failed", "blocked"].includes(m.status)) blockers.push((m.title || m.milestone_id) + " · " + m.status);
          }
        }
        const failedStages = Object.entries(r.stage_states || {}).filter(([, state]) => ["deploy_failed", "rollback_failed"].includes(state));
        for (const [stage, state] of failedStages) blockers.push(stage + " · " + state);
        const failed = failedStages.length || ["deploy_failed", "rollback_failed"].includes(releaseState);
        const blocked = ["blocked", "failed", "conflict"].includes(rawBackStatus);
        const at = parseTime(r.updated_at || r.deployment?.rolled_back_at || r.deployment?.rollout?.requested_at || r.deployment?.deployed_at);
        if (failed || blocked) action(id, failed ? r.state : back, 0, failed ? txt("deployFailed") : txt("mergeFailed"),
          failed ? r.deployment?.rollout?.error || r.deployment?.rollback_reason || blockers.join(" · ") || r.state : bm?.reason || back,
          bm?.next_action || txt("inspectRelease"), blocked && bm?.case_id ? dashCase(bm.case_id) : path, at, at, blocked ? bm?.attempts || 1 : 1,
          "", "occurred", { actionKind: "release" });
        if (!isTerminalRelease || backMergeActive || failed) {
          const stages = buildReleaseStages(row);
          const currentStage = pickCurrentReleaseStage(stages);
          const milestoneSummary = summarizeReleaseMilestones(r, row.readiness);
          const caseSummary = summarizeReleaseCases(r, cases);
          const prSummary = summarizeReleasePRs(row.pr_report);
          const uniqueBlockers = [...new Set(blockers)];
          const nextAction = resolveReleaseNextAction(row, { back, bm, failed, blockers: uniqueBlockers, milestoneSummary, txt });
          pipeline.push({
            id,
            path,
            version: r.version,
            title: r.title || "",
            branch: r.release_branch || "",
            state: r.state,
            sha: r.deployment?.candidate_sha || row.pr_report?.branch_head_sha || "",
            readiness: row.readiness,
            back,
            blockers: uniqueBlockers,
            reason: bm?.reason || warning?.message,
            stages,
            currentStage,
            milestoneSummary,
            caseSummary,
            prSummary,
            nextAction,
            updatedAt: at
          });
        }
      }

      const workList = [...work.values()];
      return {
        actions: [...actions.values()].sort((a, b) => a.rank - b.rank || (a.first || Infinity) - (b.first || Infinity)),
        work: workList,
        owners: [...owners].sort(),
        deployed: [...deployed.values()],
        pipeline
      };
    }

    function flowKpiTone(status, count) {
      if (status === "running") return "info";
      if (status === "delayed") return "warn";
      if (status === "failed") return Number(count) > 0 ? "error" : "neutral";
      return "neutral";
    }

    function releaseStateTone(r) {
      const st = String(r?.state || "").toLowerCase();
      const back = String(r?.back || "").toLowerCase();
      const terminalBack = ["", "merged", "skipped", "passed", "done", "completed", "not_applicable", "none"].includes(back);
      if (["deploy_failed", "rollback_failed", "failed"].includes(st) || back === "failed") return "failed";
      if (["blocked", "rolled_back"].includes(st) || ["blocked", "conflict"].includes(back) || (Array.isArray(r?.blockers) && r.blockers.length > 0)) return "blocked";
      if (!terminalBack) return "active";
      if (["released", "verified", "passed"].includes(st)) return "done";
      if (["testing", "deploying", "active", "running", "planned", "back_merging"].includes(st)) return "active";
      return "pending";
    }

    function prioritizeReleases(pipeline) {
      const rank = r => {
        const tone = releaseStateTone(r);
        if (tone === "failed") return 0;
        if (tone === "blocked") return 1;
        if (tone === "active") return 2;
        if (tone === "pending") return 3;
        return 4;
      };
      return [...(pipeline || [])].sort((a, b) => rank(a) - rank(b) || (Number(b?.updatedAt) || 0) - (Number(a?.updatedAt) || 0));
    }

    function countWorkloadsRunning(workloads) {
      if (!Array.isArray(workloads) || !workloads.length) return 0;
      let total = 0;
      const wlModel = typeof globalThis !== "undefined" ? globalThis.NervWorkloadModel : null;
      for (const wl of workloads) {
        if (!wl) continue;
        if (wlModel && typeof wlModel.deduplicateBuckets === "function") {
          total += wlModel.deduplicateBuckets(wl).currentItems.length;
        } else {
          total += Array.isArray(wl.current_work) ? wl.current_work.length : 0;
        }
      }
      return total;
    }

    function formatWaitDuration(ms) {
      const val = Number(ms);
      if (!Number.isFinite(val) || val <= 0) return "";
      const totalMins = Math.floor(val / 60000);
      if (totalMins < 1) return "<1m";
      const days = Math.floor(totalMins / 1440);
      const hours = Math.floor((totalMins % 1440) / 60);
      const mins = totalMins % 60;
      if (days > 0) return hours > 0 ? `${days}d ${hours}h` : `${days}d`;
      if (hours > 0) return mins > 0 ? `${hours}h ${mins}m` : `${hours}h`;
      return `${mins}m`;
    }

    function summarizeWorkTrend7d(runs, nowMs) {
      const now = Number(nowMs) || Date.now();
      const dayMs = 86400000;
      const startDay = Math.floor(now / dayMs) - 6;
      const buckets = [];
      const byDay = new Map();
      for (let i = 0; i < 7; i++) {
        const d = new Date((startDay + i) * dayMs).toISOString().slice(0, 10);
        const item = { date: d, ok: 0, failed: 0, total: 0 };
        buckets.push(item);
        byDay.set(d, item);
      }
      let total = 0;
      let ok = 0;
      let failed = 0;
      for (const r of (Array.isArray(runs) ? runs : [])) {
        if (!r) continue;
        const rawTs = r.finished_at ?? r.started_at ?? r.created_at ?? r.at;
        const ts = typeof rawTs === "number" ? rawTs : Date.parse(rawTs || "");
        if (!Number.isFinite(ts)) continue;
        const d = new Date(ts).toISOString().slice(0, 10);
        const b = byDay.get(d);
        if (!b) continue;
        const st = String(r.status || "").toLowerCase();
        const isFail = st === "failed" || st === "error" || st === "timed_out" || st === "aborted";
        b.total++;
        total++;
        if (isFail) { b.failed++; failed++; }
        else { b.ok++; ok++; }
      }
      const maxTotal = buckets.reduce((m, b) => Math.max(m, b.total), 0);
      return { total, ok, failed, maxTotal, days: buckets };
    }

    function summarizeBottlenecks(actions, nowMs) {
      const list = Array.isArray(actions) ? actions : [];
      const now = Number(nowMs) || Date.now();
      const targets = new Set();
      let urgent = 0;
      let earliest = Infinity;
      const categories = { release: 0, approval: 0, blocked: 0 };
      for (const item of list) {
        if (!item) continue;
        if (item.target) targets.add(item.target);
        if (item.rank <= 0) urgent++;
        const ts = Number(item.first) || Number(item.last) || 0;
        if (ts > 0 && ts < earliest) earliest = ts;
        if (item.actionKind === "release") categories.release++;
        else if (item.actionKind === "decision" || item.decisionId) categories.approval++;
        else categories.blocked++;
      }
      const longestWaitMs = Number.isFinite(earliest) && now > earliest ? (now - earliest) : 0;
      return {
        total: list.length,
        urgent,
        affectedTargets: targets.size,
        longestWaitMs,
        categories
      };
    }

    function buildSignalStripItems({ model, workloads, incomplete, loading, hasInboxMenu, hasReleasesMenu, hasWorkMenu, workPath }) {
      const actions = Array.isArray(model?.actions) ? model.actions : [];
      const work = Array.isArray(model?.work) ? model.work : [];
      const pipeline = Array.isArray(model?.pipeline) ? model.pipeline : [];
      const urgentActions = actions.filter(it => it.rank <= 0).length;
      const blockedReleases = prioritizeReleases(pipeline.filter(r => {
        const tone = releaseStateTone(r);
        return tone === "failed" || tone === "blocked";
      }));
      const failedReleases = blockedReleases.filter(r => releaseStateTone(r) === "failed").length;
      const flowRunning = work.filter(w => w.status === "running").length;
      const wlRunning = countWorkloadsRunning(workloads);
      const runningCount = wlRunning > 0 ? Math.max(flowRunning, wlRunning) : flowRunning;
      const delayedCount = work.filter(w => w.status === "delayed").length;
      const failedCount = work.filter(w => w.status === "failed").length;
      const scheduledCount = work.filter(w => w.status === "scheduled").length;
      const fallbackWork = workPath || (hasWorkMenu ? "/work" : "/dashboard");

      return [
        {
          key: "actions",
          count: actions.length,
          tone: actions.length > 0 ? (urgentActions > 0 ? "error" : "warn") : "neutral",
          zero: actions.length === 0,
          path: hasInboxMenu ? "/inbox?filter=all" : fallbackWork
        },
        {
          key: "releaseBlocked",
          count: blockedReleases.length,
          tone: blockedReleases.length > 0 ? (failedReleases > 0 ? "error" : "warn") : "neutral",
          zero: blockedReleases.length === 0,
          path: hasReleasesMenu ? "/releases?filter=blocked" : fallbackWork
        },
        {
          key: "delayed",
          count: incomplete ? null : delayedCount,
          tone: !incomplete && delayedCount > 0 ? "warn" : "neutral",
          zero: !incomplete && delayedCount === 0,
          path: "/work/runs?flow=1&status=delayed"
        },
        {
          key: "running",
          count: incomplete && wlRunning === 0 ? null : runningCount,
          tone: runningCount > 0 ? "info" : "neutral",
          zero: !(incomplete && wlRunning === 0) && runningCount === 0,
          path: "/work/runs?flow=1&status=running"
        },
        {
          key: "failed",
          count: incomplete ? null : failedCount,
          tone: !incomplete && failedCount > 0 ? "error" : "neutral",
          zero: !incomplete && failedCount === 0,
          path: "/work/runs?flow=1&status=failed"
        },
        {
          key: "scheduled",
          count: incomplete ? null : scheduledCount,
          tone: "neutral",
          zero: !incomplete && scheduledCount === 0,
          path: "/work/runs?flow=1&status=scheduled"
        }
      ].map(item => ({
        ...item,
        loading: Boolean(loading)
      }));
    }

    function buildSectionSignatures({ model, data, list, filters, incomplete, hasWorkloads, seatName, hasWorkMenu, hasInboxMenu, hasReleasesMenu, label, lang, dashStamp, formatMeta }) {
      const stampFn = typeof dashStamp === "function" ? dashStamp : (v => (v ? String(v) : "—"));
      const metaFn = typeof formatMeta === "function" ? formatMeta : (item => formatActionMeta(item, { dashStamp: stampFn }));
      const pendingSet = new Set(Array.isArray(data.pending) ? data.pending : []);
      const workloadsLoading = pendingSet.has("agents");
      const flowLoading = pendingSet.has("cases") || pendingSet.has("routines");
      const actionsLoading = pendingSet.has("cases") || pendingSet.has("inbox") || pendingSet.has("releases") || pendingSet.has("routines");
      const releasesLoading = pendingSet.has("releases");
      const signalsLoading = pendingSet.size > 0;
      const workloads = Array.isArray(data.companion_workloads) ? data.companion_workloads : [];
      const signalItems = buildSignalStripItems({
        model,
        workloads,
        incomplete,
        loading: signalsLoading,
        hasInboxMenu: Boolean(hasInboxMenu),
        hasReleasesMenu: Boolean(hasReleasesMenu),
        hasWorkMenu: Boolean(hasWorkMenu)
      });
      const signalsSig = JSON.stringify({
        lang,
        list,
        signalsLoading,
        incomplete,
        items: signalItems.map(it => [it.key, it.count, it.tone, it.zero, it.path])
      });
      const flowBuckets = DASH_KINDS
        .filter(k => !list || !filters.status || filters.status === k)
        .map(status => {
          const rows = model.work
            .filter(w => w.status === status)
            .sort((a, b) => status === "scheduled" ? a.at - b.at : b.at - a.at);
          return list
            ? [status, rows.map(r => [r.type, r.id, r.title, r.owner || "", seatName(r.owner) || "", r.at ? stampFn(r.at) : "", r.path, r.run || ""])]
            : [status, incomplete ? "—" : rows.length];
        });
      const flowOwners = [...new Set([...(model.owners || []), filters.seat_id].filter(Boolean))]
        .map(id => [id, seatName(id)]);
      const flowSig = JSON.stringify({ lang, list, filters, incomplete, flowLoading, flowOwners, flowBuckets });

      const actionsSig = JSON.stringify({
        lang,
        actionsLoading,
        hasErrors: Array.isArray(data.errors) && data.errors.length > 0,
        items: (model.actions || []).map(item => [
          item.rank,
          item.label,
          item.target,
          metaFn(item),
          item.reason,
          item.stage || "",
          item.next,
          item.path,
          item.decisionId || "",
          item.actionKind || "",
          item.caseId || "",
          item.seatId || ""
        ])
      });

      const sortedLive = [...(model.deployed || [])].sort((a, b) => (b.at || 0) - (a.at || 0));
      const orderedPipeline = prioritizeReleases(model.pipeline);
      const releasesSig = JSON.stringify({
        lang,
        releasesLoading,
        hasReleasesMenu,
        relErr: Array.isArray(data.errors) && data.errors.includes("releases"),
        live: sortedLive.map(d => [d.stage, d.version || "", Boolean(d.rollback), d.at ? stampFn(d.at) : "", d.path]),
        pipeline: orderedPipeline.map(r => [
          r.id,
          r.version || "",
          r.branch || "",
          r.sha ? r.sha.slice(0, 8) : "",
          r.state || "",
          r.back || "",
          r.path,
          r.currentStage ? [r.currentStage.stage, r.currentStage.state, r.currentStage.tone] : null,
          (r.stages || []).map(st => [st.stage, st.state, st.tone, st.path]),
          r.milestoneSummary ? [r.milestoneSummary.passed, r.milestoneSummary.running, r.milestoneSummary.failed, r.milestoneSummary.blocked, r.milestoneSummary.total] : null,
          r.caseSummary ? [r.caseSummary.done, r.caseSummary.known, r.caseSummary.total] : null,
          r.prSummary ? [r.prSummary.merged, r.prSummary.total] : null,
          r.nextAction || "",
          summarizeReleaseBlockers(r, label("merge"))
        ])
      });

      const activeWorkRows = (model.work || [])
        .filter(w => w.status === "running" || w.status === "delayed")
        .sort((a, b) => (a.status === "delayed" ? -1 : 1) - (b.status === "delayed" ? -1 : 1) || b.at - a.at);
      const detailsSig = JSON.stringify({
        lang,
        flowLoading,
        hasWorkloads,
        incomplete,
        hasWorkMenu,
        rows: activeWorkRows.slice(0, 6).map(r => [
          r.id,
          r.status,
          r.type,
          r.owner || "",
          seatName(r.owner) || "",
          r.at ? stampFn(r.at) : "",
          r.title || "",
          r.path,
          r.run || ""
        ])
      });

      return {
        signalsSig,
        signalItems,
        signalsLoading,
        flowSig,
        actionsSig,
        releasesSig,
        detailsSig,
        sortedLive,
        orderedPipeline,
        activeWorkRows,
        workloadsLoading,
        flowLoading,
        actionsLoading,
        releasesLoading
      };
    }

    return Object.freeze({
      DASH_KINDS,
      RELEASE_BLOCKER_LIMIT,
      summarizeReleaseBlockers,
      formatActionMeta,
      buildReleaseStages,
      pickCurrentReleaseStage,
      summarizeReleaseMilestones,
      summarizeReleaseCases,
      summarizeReleasePRs,
      resolveReleaseNextAction,
      buildDashboardModel,
      countWorkloadsRunning,
      summarizeWorkTrend7d,
      summarizeBottlenecks,
      formatWaitDuration,
      buildSignalStripItems,
      flowKpiTone,
      releaseStateTone,
      prioritizeReleases,
      buildSectionSignatures
    });
  })();
  if (typeof globalThis !== "undefined") globalThis.NervDashboardModel = NervDashboardModel;
