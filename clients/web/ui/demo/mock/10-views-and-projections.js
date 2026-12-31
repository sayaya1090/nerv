  function activeReleasesFor(z) {
    if (z !== "secure") return [];
    return (state.releases || [])
      .filter(r => !r.archived && r.release.state !== "released" && r.release.state !== "rolled_back")
      .map(r => ({
        release_id: r.release.release_id,
        version: r.release.version,
        title: r.release.title,
        state: r.release.state,
        workspace_id: r.release.workspace_id || "orders-service",
        release_branch: r.release.release_branch || ""
      }));
  }
  function schedulerStatusFor(z, seatId = "") {
    const cleanSeat = String(seatId || "").trim();
    const visibleRoutines = (state.routines || []).filter(rt => {
      if (z === "open" && rt.zone !== "open") return false;
      if (cleanSeat && rt.seat_id !== cleanSeat) return false;
      return true;
    });
    return {
      ...state.schedulerStatus,
      routines: visibleRoutines
    };
  }
  function workspacePeerCounts() {
    const counts = {};
    for (const p of (state.configuredPeers || [])) {
      const wsId = String(p.project || "").trim();
      if (!wsId) continue;
      counts[wsId] = (counts[wsId] || 0) + 1;
    }
    return counts;
  }
  function buildDemoWorkspaceMeta(wsId) {
    const cleanId = String(wsId || "orders-service").trim() || "orders-service";
    const ws = (state.settings?.workspaces || []).find(w => (w.workspace_id || w.id) === cleanId);
    const desc = state.workspaceContexts?.[cleanId]?.description || "원격 허브 노드에서 동기화된 워크스페이스 메타데이터";
    const repoHints = (ws?.repositories || ["orders-service"]).map(rid => ({
      repo_id: rid,
      remote_url: `https://github.com/acme/${encodeURIComponent(rid)}.git`
    }));
    const stages = (state.projects || []).map(p => ({
      project_id: p.project_id,
      name: p.name || p.project_id,
      target_repo_id: p.repo_id || "",
      default_branch: p.default_branch || "main",
      default_environment: p.default_env || "prod",
      upstream_targets: Array.isArray(p.upstream_targets) ? p.upstream_targets : [],
      description: p.description || ""
    }));
    return {
      workspace_id: cleanId,
      name: ws?.name || cleanId,
      description: desc,
      repo_hints: repoHints,
      stages,
      revision: Number(state.workspaceMetaRevisions?.[cleanId] || 1),
      updated_at: new Date().toISOString(),
      origin_node_id: "node-seoul-hq",
      sha256: digest(cleanId + ":" + (ws?.name || cleanId) + ":" + desc)
    };
  }

  function json(status, body) {
    return new Response(JSON.stringify(body), {status, headers: {"Content-Type": "application/json; charset=utf-8"}});
  }
  function zoneFor(role, params) {
    const raw = (params.get("zone") || "").trim();
    const z = raw || (role === "viewer" ? "open" : "secure");
    if (z !== "secure" && z !== "open") return {status: 400, error: "invalid zone parameter"};
    if (role === "viewer" && z !== "open") return {status: 403, error: "open-scoped token cannot read secure zone"};
    return {zone: z};
  }
  function menus(role, z) {
    const list = [];
    list.push({id: "dashboard", title: "대시보드", path: "/dashboard"});
    if (z === "secure" && role === "manager") list.push({id: "inbox", title: "결정 수신함", path: "/inbox", badge: pending().length + pendingRemoteHandoffs(z).length});
    list.push(
      {id: "cases", title: "업무", path: "/work", badge: visibleCases(z).filter(c => !c.archived).length},
      {id: "releases", title: "릴리즈 및 배포", path: "/releases", badge: state.releases.filter(r => (z === "secure" || r.release.zone === "open") && r.release.state !== "released" && r.release.state !== "rolled_back" && !r.archived).length},
      {id: "hub", title: "산출물 위키", path: "/hub"},
      {id: "seats", title: "컴패니언", path: "/companions"},
      {id: "agents", title: "런타임 상태", path: "/agents"},
      {id: "cost", title: "비용 및 승인 품질", path: "/cost"}
    );
    const isMgr = role === "manager";
    return {
      zone: z,
      can_manage: isMgr,
      can_switch_zone: isMgr,
      can_operate: isMgr,
      user_management: isMgr,
      external_login: true,
      remote_work: isMgr,
      remote_pending: isMgr ? pendingRemoteHandoffs(z).length : 0,
      menus: list
    };
  }
  function buildDemoExternalLink(ref, isPR) {
    const [provRaw, rest = ""] = String(ref || "").split(":");
    const prov = provRaw.toLowerCase();
    if (prov === "github" && rest.includes("#")) {
      const [repo, num] = rest.split("#");
      return {
        provider: "github", kind: isPR ? "pr" : "issue", ref,
        label: isPR ? `GitHub PR #${num}` : `GitHub #${num}`,
        url: `https://github.com/${repo}/${isPR ? "pull" : "issues"}/${num}`
      };
    }
    if (prov === "gitlab") {
      const sep = rest.includes("!") ? "!" : "#";
      const [repo, iid] = rest.split(sep);
      return {
        provider: "gitlab", kind: sep === "!" ? "pr" : "issue", ref,
        label: sep === "!" ? `GitLab MR !${iid}` : `GitLab #${iid}`,
        url: `https://gitlab.com/${repo}/-/${sep === "!" ? "merge_requests" : "issues"}/${iid}`
      };
    }
    if (prov === "jira") {
      return {provider: "jira", kind: "issue", ref, label: `Jira ${rest}`, url: `https://jira.example.com/browse/${rest}`};
    }
    return {provider: prov || "external", kind: "tracker", ref, label: ref};
  }
  function linksForIssue(iss) {
    const out = [], seen = new Set();
    const push = (r, isPR) => { if (r && !seen.has(r)) { seen.add(r); out.push(buildDemoExternalLink(r, isPR)); } };
    if (iss.external_ref) push(iss.external_ref, (iss.external_pr_refs || []).includes(iss.external_ref));
    for (const pr of (iss.external_pr_refs || [])) push(pr, true);
    return out;
  }
  function linksForCase(caseId, z) {
    const out = [], seen = new Set();
    for (const iss of byZone(state.issues, z)) {
      const propMatch = state.decisions.some(d => d.case_id === caseId && d.kind === "case_propose" && (d.case_proposal?.issue_ids || []).includes(iss.issue_id));
      if (iss.active_case_id !== caseId && !propMatch) continue;
      for (const lk of linksForIssue(iss)) {
        if (!seen.has(lk.ref)) { seen.add(lk.ref); out.push(lk); }
      }
    }
    for (const pd of state.publishedDocs || []) {
      if (pd.entity_kind === "case" && pd.entity_id === caseId && pd.url && (z === "secure" || pd.zone === "open")) {
        const ref = `${pd.provider}:report:${caseId}:${pd.doc_id || pd.version}`;
        if (!seen.has(ref)) {
          seen.add(ref);
          out.push({provider: pd.provider, kind: "doc", ref, label: `Confluence 보고서 #${pd.doc_id || "1"}`, url: pd.url});
        }
      }
    }
    return out;
  }

  function lastLineOf(s) {
    const lines = String(s || "").trim().split(/\r?\n/).map(x => x.trim()).filter(Boolean);
    return lines.length > 0 ? lines[lines.length - 1] : "";
  }

  function activeRunsFor(z, filterCaseId = "") {
    const cById = Object.fromEntries(state.cases.map(c => [c.case_id, c]));
    return state.agents
      .filter(a => {
        if (!a.active_case_id) return false;
        if (filterCaseId && a.active_case_id !== filterCaseId) return false;
        const c = cById[a.active_case_id];
        const visZone = (!c || c.zone === "secure" || a.zone === "secure") ? "secure" : "open";
        return z === "secure" || visZone === "open";
      })
      .map(a => {
        const c = cById[a.active_case_id];
        const visZone = (!c || c.zone === "secure" || a.zone === "secure") ? "secure" : "open";
        const latest = String(a.live_output || "").trim();
        return {
          run_id: `run_${a.active_case_id}_${a.delegate}`,
          case_id: a.active_case_id,
          task_id: a.live_task_id || (c && (c.state === "investigating" || c.state === "at_risk") ? "uphill_consult" : "t1_impl"),
          seat_id: a.live_seat_id || (state.seats.find(s => s.delegate === a.delegate && s.zone === a.zone)?.seat_id) || "orders-api",
          delegate: a.delegate,
          zone: visZone,
          mode: c && (c.state === "investigating" || c.state === "at_risk") ? "investigate" : "execute",
          request_summary: String(a.live_request_summary || c?.goal || "").trim(),
          request_prompt: String(a.live_request_prompt || a.live_request_summary || c?.goal || "").trim(),
          output_headline: lastLineOf(latest),
          latest_output: latest
        };
      });
  }

  function latestOutputsByDelegate(z) {
    const out = {};
    for (const c of visibleCases(z)) {
      const list = (state.caseOutputs?.[c.case_id] || []).filter(ro => z === "secure" || (c.zone === "open" && ro.zone === "open"));
      for (const ro of list) {
        const key = `${ro.zone}:${ro.delegate}`;
        if (!out[key] || ro.created_at >= out[key].created_at) out[key] = ro;
        if (z === "secure" && (!out[ro.delegate] || ro.created_at >= out[ro.delegate].created_at)) out[ro.delegate] = ro;
      }
    }
    return out;
  }

  function canArchiveCase(c, runs) {
    return c.aborted || c.interrupted || c.state === "verified" || c.state === "closed" ||
      (c.state === "at_risk" && !c.assigned_seat && runs.length === 0);
  }

  function casesFor(z) {
    return visibleCases(z).map(c => {
      const decisions = {};
      for (const d of state.decisions) {
        if (d.case_id !== c.case_id) continue;
        if (z === "open" && d.zone !== "open") continue;
        decisions[d.decision_id] = d;
      }
      const dag_nodes = (c.dag_nodes || []).filter(n => z === "secure" || n.zone === "open");
      const doc_refs = (state.docRefs || []).filter(r => r.case_id === c.case_id && (z === "secure" || (r.origin_zone === "open" && !r.decision_id)));
      const published_docs = (state.publishedDocs || []).filter(p => p.entity_kind === "case" && p.entity_id === c.case_id && (z === "secure" || p.zone === "open"));
      const isClosed = c.state === "verified" || c.state === "closed";
      const can_export_retro = z === "secure" && isClosed && state.settings.vaults.some(v => c.zone === "open" || v.zone === "secure");
      const can_publish_wiki = z === "secure" && isClosed && state.settings.integrations.some(i => i.provider === "confluence" && (c.zone === "open" || i.zone === "secure"));
      const pact_id = c.pact_id || "";
      const pact_ratified = Boolean(z === "secure" && c.pact_ratified && !isClosed);
      let ratify_decision_id = "";
      let ratifyApproved = false;
      if (z === "secure" && pact_id) {
        for (const d of state.decisions) {
          if (d.case_id === c.case_id && d.kind === "pact_ratify" && (!d.ref_id || d.ref_id === pact_id)) {
            ratify_decision_id = d.decision_id;
            if (d.resolved && d.selected_option === "approve_pact") ratifyApproved = true;
          }
        }
      }
      const can_ratify_pact = Boolean(z === "secure" && pact_id && !pact_ratified && !isClosed && (ratifyApproved || c.loop1_auto));
      const steering_notes = z === "secure" ? (state.caseSteering[c.case_id] || []) : [];
      const active_runs = activeRunsFor(z, c.case_id);
      const recent_outputs = (state.caseOutputs?.[c.case_id] || []).filter(ro => z === "secure" || (c.zone === "open" && ro.zone === "open"));
      const steps = Array.isArray(c.steps) ? c.steps : (
        c.state === "verified" || c.state === "closed"
          ? [{step_id: "step_1", title: "원인 파악 및 변경 범위 점검", status: "done"}, {step_id: "step_2", title: "코드 구현 및 테스트 통과", status: "done"}]
          : (recent_outputs.length > 0 || active_runs.length > 0
            ? [{step_id: "step_1", title: "연결 이슈 및 호출 경로 점검", status: "done"}, {step_id: "step_2", title: "최소 변경 패치 작성 및 검증", status: "in_progress"}, {step_id: "step_3", title: "통합 브랜치 반영", status: "pending"}]
            : [])
      );
      return {
        ...c, archived: Boolean(c.archived), can_archive: Boolean(canArchiveCase(c, active_runs)), pact_id, pact_ratified, can_ratify_pact, ratify_decision_id,
        decisions, dag_nodes, doc_refs, published_docs, steering_notes, active_runs, recent_outputs, steps,
        can_export_retro, can_publish_wiki,
        external_links: linksForCase(c.case_id, z)
      };
    });
  }

  function squadMatrixFor(z) {
    const visibleSts = byZone(state.seats, z);
    const visibleAgs = byZone(state.agents, z);
    const agByKey = Object.fromEntries(visibleAgs.map(a => [a.zone + ":" + a.delegate, a]));
    const routines = (state.schedulerRoutines || []).filter(rt => z === "secure" || rt.zone === "open");
    const teamMap = new Map();
    for (const s of visibleSts) {
      const ag = agByKey[s.zone + ":" + s.delegate];
      const seatRts = routines.filter(rt => rt.seat_id === s.seat_id && rt.enabled !== false);
      const runningRts = seatRts.filter(rt => rt.last_status === "running").length;
      const nextAt = seatRts.map(rt => rt.next_run_at || "").filter(Boolean).sort()[0] || "";
      teamMap.set(s.seat_id, {
        seat_id: s.seat_id, archetype_id: s.archetype_id, delegate: s.delegate,
        model: s.model || "", zone: s.zone, agent_state: ag?.state || "idle",
        active_routines: seatRts.length, running_routines: runningRts, next_routine_at: nextAt
      });
    }
    const squads = casesFor(z).filter(c => !c.archived).map(c => {
      const cells = {};
      const taskNodes = (c.dag_nodes || []).filter(n => n.kind === "task");
      if (taskNodes.length > 0) {
        for (const tn of taskNodes) {
          const parts = String(tn.sub || "").split(/\s*\/\s*/).map(s => s.trim());
          const seatId = parts[0] || "unassigned", del = parts[1] || "";
          if (!teamMap.has(seatId)) {
            const ag = agByKey[tn.zone + ":" + del];
            teamMap.set(seatId, {
              seat_id: seatId, archetype_id: "pending", delegate: del,
              model: "", zone: tn.zone, agent_state: ag?.state || "pending_seat"
            });
          }
          const gt = (c.gate_tasks || []).find(g => g.task_id === tn.id);
          const lockDep = (tn.depends_on || []).find(d => d.startsWith("decision:"));
          const lockId = tn.status === "blocked" && lockDep ? lockDep.slice(9) : "";
          (cells[seatId] ||= []).push({
            task_id: tn.id, delegate: del, status: tn.status,
            verifier_delegate: gt?.verifier_delegate || "", lock_decision_id: lockId
          });
        }
      } else {
        for (const tm of teamMap.values()) {
          const ag = agByKey[tm.zone + ":" + tm.delegate];
          if (ag?.active_case_id === c.case_id) {
            (cells[tm.seat_id] ||= []).push({task_id: "uphill_consult", delegate: tm.delegate, status: "running"});
          }
        }
      }
      return {
        case_id: c.case_id, goal: c.goal, state: c.state, zone: c.zone,
        gates_passed: c.gates_passed, gates_total: c.gates_total, cells
      };
    });
    const teams = [...teamMap.values()].sort((a, b) => a.seat_id.localeCompare(b.seat_id));
    return {teams, squads};
  }

  function companionWorkloadsFor(z) {
    const visibleSts = byZone(state.seats, z);
    const visibleAgs = byZone(state.agents, z);
    const agByKey = Object.fromEntries(visibleAgs.map(a => [a.zone + ":" + a.delegate, a]));
    const visCases = casesFor(z).filter(c => !c.archived);
    const visRoutines = (state.schedulerRoutines || []).filter(rt => z === "secure" || rt.zone === "open");

    return visibleSts.map((s, idx) => {
      const ag = agByKey[s.zone + ":" + s.delegate];
      const seatRts = visRoutines.filter(rt => rt.seat_id === s.seat_id);
      const current_work = [];
      const upcoming_work = [];
      const recent_work = [];

      if (ag?.active_case_id) {
        const activeC = visCases.find(c => c.case_id === ag.active_case_id);
        current_work.push({
          kind: "case",
          id: ag.active_case_id,
          title: activeC?.goal || ag.active_case_id,
          status: "running",
          at: "2026-12-24T13:15:00Z"
        });
      }
      for (const c of visCases) {
        if (c.case_id === ag?.active_case_id) continue;
        const assigned = c.assigned_seat === s.seat_id || (idx === 0 && c.zone === s.zone);
        if (!assigned) continue;
        if (c.state === "verified" || c.state === "closed" || c.released) {
          recent_work.push({kind: "case", id: c.case_id, title: c.goal || c.case_id, status: "done", at: "2026-12-24T11:40:00Z"});
        } else {
          upcoming_work.push({kind: "case", id: c.case_id, title: c.goal || c.case_id, status: "queued", at: "2026-12-24T14:00:00Z"});
        }
      }
      for (const rt of seatRts) {
        if (rt.enabled !== false) {
          upcoming_work.push({
            kind: "routine",
            id: rt.id,
            title: rt.title,
            status: "queued",
            schedule: rt.schedule || "24h",
            at: rt.next_run_at || "2026-12-25T09:00:00Z"
          });
        }
        if (rt.last_run_at) {
          recent_work.push({
            kind: "routine",
            id: rt.id,
            title: rt.title,
            status: rt.last_status === "error" ? "error" : "done",
            schedule: rt.schedule || "24h",
            at: rt.last_run_at
          });
        }
      }
      // Ensure demo showcases card decks (>= 2 items) on primary seats
      if (idx === 0 && upcoming_work.length < 3) {
        upcoming_work.push(
          {kind: "case", id: "CASE-DEMO-104", title: "결제 웹훅 재시도 지수 백오프 및 멱등키 검증", status: "queued", at: "2026-12-24T15:00:00Z"},
          {kind: "routine", id: "rt_dep_audit", title: "의존성 CVE 취약점 일일 점검", status: "queued", schedule: "0 9 * * *", at: "2026-12-25T09:00:00Z"}
        );
      }
      if (idx === 0 && recent_work.length < 3) {
        recent_work.push(
          {kind: "case", id: "CASE-DEMO-101", title: "주문 취소 트랜잭션 타임아웃 복구", status: "done", at: "2026-12-24T10:20:00Z"},
          {kind: "case", id: "CASE-DEMO-102", title: "장바구니 동시성 락 경합 완화", status: "done", at: "2026-12-23T18:10:00Z"}
        );
      }
      const status = current_work.length > 0 ? "running" : (upcoming_work.length > 0 ? "scheduled" : "idle");
      return {
        seat_id: s.seat_id, display_name: s.display_name,
        archetype_id: s.archetype_id || "",
        responsibility: s.responsibility || "",
        delegate: s.delegate,
        model: s.model || "",
        zone: s.zone,
        status,
        cases_count_24h: Math.max(1, recent_work.filter(w => w.kind === "case").length),
        routines_count_24h: recent_work.filter(w => w.kind === "routine").length + (seatRts.length > 0 ? 1 : 0),
        active_minutes_24h: current_work.length > 0 ? 42 : 18,
        cases_count_7d: Math.max(3, recent_work.filter(w => w.kind === "case").length + 3),
        routines_count_7d: seatRts.length * 4 + 2,
        active_minutes_7d: current_work.length > 0 ? 215 : 95,
        current_work,
        upcoming_work,
        recent_work
      };
    }).sort((a, b) => String(a.seat_id || "").localeCompare(String(b.seat_id || "")));
  }

  function usageFor(z) {
    const allSeats = [
      {seat_id: "orders-api", zone: "secure", runs_total: 9, tokens_used: 48200, retry_waste_tokens: 4100, gates_passed: 7, gates_total: 8, first_pass_gates: 7, first_pass_gate_rate: 0.875, duration_ms: 192000},
      {seat_id: "platform-architect", zone: "secure", runs_total: 5, tokens_used: 29400, retry_waste_tokens: 0, gates_passed: 5, gates_total: 5, first_pass_gates: 5, first_pass_gate_rate: 1.0, duration_ms: 118000},
      {seat_id: "payments-api", zone: "secure", runs_total: 4, tokens_used: 21800, retry_waste_tokens: 3600, gates_passed: 3, gates_total: 4, first_pass_gates: 3, first_pass_gate_rate: 0.75, duration_ms: 94000},
      {seat_id: "saas-researcher", zone: "open", runs_total: 4, tokens_used: 16500, retry_waste_tokens: 1200, gates_passed: 3, gates_total: 3, first_pass_gates: 3, first_pass_gate_rate: 1.0, duration_ms: 68000}
    ].filter(s => z === "secure" || s.zone === "open");

    const allDels = z === "open"
      ? [{delegate: "agy", model_family: "google-gemini", runs_total: 4, tokens_used: 16500, retry_waste_tokens: 1200, gates_passed: 3, gates_total: 3, first_pass_gates: 3, first_pass_gate_rate: 1.0, duration_ms: 68000}]
      : [
          {delegate: "codex", model_family: "openai-gpt", runs_total: 9, tokens_used: 48200, retry_waste_tokens: 4100, gates_passed: 7, gates_total: 8, first_pass_gates: 7, first_pass_gate_rate: 0.875, duration_ms: 192000},
          {delegate: "claude", model_family: "anthropic-claude", runs_total: 5, tokens_used: 29400, retry_waste_tokens: 0, gates_passed: 5, gates_total: 5, first_pass_gates: 5, first_pass_gate_rate: 1.0, duration_ms: 118000},
          {delegate: "magi", model_family: "magi-council", runs_total: 4, tokens_used: 21800, retry_waste_tokens: 3600, gates_passed: 3, gates_total: 4, first_pass_gates: 3, first_pass_gate_rate: 0.75, duration_ms: 94000},
          {delegate: "opencode", model_family: "opencode-multi", runs_total: 3, tokens_used: 14200, retry_waste_tokens: 0, gates_passed: 3, gates_total: 3, first_pass_gates: 3, first_pass_gate_rate: 1.0, duration_ms: 52000},
          {delegate: "agy", model_family: "google-gemini", runs_total: 4, tokens_used: 16500, retry_waste_tokens: 1200, gates_passed: 3, gates_total: 3, first_pass_gates: 3, first_pass_gate_rate: 1.0, duration_ms: 68000}
        ];

    const by_case = visibleCases(z).map(c => ({
      case_id: c.case_id,
      zone: c.zone,
      state: c.state,
      tokens_used: c.zone === "open" ? 16500 : 24800,
      retry_waste_tokens: c.state === "at_risk" ? 4100 : 800,
      spent_minutes: c.appetite?.spent_minutes || 0,
      max_minutes: c.appetite?.max_minutes || 45,
      spent_cost_usd: c.appetite?.spent_cost_usd || 0.35,
      max_cost_usd: c.appetite?.max_cost_usd || 2.0,
      gates_passed: c.gates_passed || 0,
      gates_total: c.gates_total || 0,
      first_pass_gate_rate: (c.gates_total || 0) > 0 ? Math.min(1, (c.gates_passed || 0) / c.gates_total) : 1.0
    }));

    const total_tokens = allSeats.reduce((s, r) => s + r.tokens_used, 0);
    const total_retry_waste_tokens = allSeats.reduce((s, r) => s + r.retry_waste_tokens, 0);
    const total_spent_cost_usd = Number(by_case.reduce((s, r) => s + r.spent_cost_usd, 0).toFixed(2));
    const resolvedCount = z === "secure" ? state.decisions.filter(d => d.resolved).length + 4 : 0;
    return {
      zone: z,
      total_tokens,
      total_retry_waste_tokens,
      total_spent_cost_usd,
      first_pass_gate_rate: z === "open" ? 1.0 : 0.9,
      by_seat: allSeats,
      by_delegate: allDels,
      by_case,
      approval_quality: {
        total_resolved: resolvedCount,
        high_risk_fast_approvals: 0,
        recommendation_accept_rate: resolvedCount > 0 ? 0.75 : 0,
        post_approval_incident_rate: 0,
        rubber_stamp_warning: false
      }
    };
  }

  function doctorReport() {
    const tier = state.settings.deployment_tier || "hybrid-zones";
    const violations = [];
    if ((tier === "airgapped" || tier === "vpc-private") && state.cases.some(c => c.zone === "open")) {
      violations.push(`open 구역 케이스가 존재하여 ${tier} 등급 규칙과 충돌합니다.`);
    }
    return {
      deployment_tier: tier,
      tier_mode: "declared",
      tier_passed: violations.length === 0,
      tier_violations: violations,
      sandbox: {
        os: "darwin",
        tool: "sandbox-exec",
        binary_path: "/usr/bin/sandbox-exec",
        available: true,
        disabled_by_env: false,
        passed: true,
        detail: "커널 격리 도구 사용 가능 (/usr/bin/sandbox-exec)"
      },
      delegates: [
        {delegate: "magi", version: "magi v0.9.4", model_family: "magi-council", healthy: true},
        {delegate: "agy", version: "agy 2.1.0", model_family: "google-gemini", healthy: true},
        {delegate: "claude", version: "claude-code 1.0.28", model_family: "anthropic-claude", healthy: true},
        {delegate: "codex", version: "codex-cli 0.42.0", model_family: "openai-gpt", healthy: true},
        {delegate: "opencode", version: "opencode v2.2.7", model_family: "opencode-multi", healthy: true}
      ],
      vaults: state.settings.vaults.map(v => ({name: v.name, zone: v.zone, accessible: true, detail: "정상 접근 가능"})),
      connectors: state.settings.integrations.map(i => ({
        name: i.name, provider: i.provider, zone: i.zone,
        target: i.repo || i.project || i.app || i.api_base_url || "configured"
      })),
      overall_passed: violations.length === 0,
      checked_at: new Date().toISOString()
    };
  }

  // ---- Fake unified event stream (WebSocket) — mirrors internal/adapter/web/stream.go ----
  const sockets = new Set();
  const streamSeq = {};
  const tickets = {};
  function issueTicket(role, z) {
    const t = "tk_demo_" + Math.random().toString(16).slice(2, 14);
    tickets[t] = {role, zone: z, exp: Date.now() + 30000};
    return json(200, {ticket: t, zone: z, expires_at: new Date(Date.now() + 30000).toISOString()});
  }
  function broadcast(env) {
    if (!env || !env.type) return;
    const stream = env.case_id ? "case:" + env.case_id : "global:" + (env.zone || "secure");
    const seq = streamSeq[stream] = (streamSeq[stream] || 0) + 1;
    const frame = {stream, seq, ts: new Date().toISOString(), ...env};
    for (const sock of sockets) {
      if (sock.zone === "open" && (frame.zone !== "open" || /^(decision|pact)\./.test(frame.type))) continue;
      sock._deliver(frame);
    }
  }
  const RealWebSocket = window.WebSocket;
  class FakeNervSocket {
    constructor(url) {
      const u = new URL(url, location.href);
      const t = tickets[u.searchParams.get("ticket") || ""];
      delete tickets[u.searchParams.get("ticket") || ""];
      this.readyState = 0; this.url = url;
      this.onopen = this.onmessage = this.onclose = this.onerror = null;
      setTimeout(() => {
        if (!t || Date.now() > t.exp) { this.readyState = 3; this.onerror?.({}); this.onclose?.({code: 1008}); return; }
        this.zone = t.zone; this.readyState = 1; sockets.add(this); this.onopen?.({});
      }, 0);
    }
    send(msg) {
      let m; try { m = JSON.parse(msg); } catch { return; }
      if (m.op === "resume") this._deliver({type: "stream.ready", zone: this.zone, cursors: {...streamSeq}});
    }
    _deliver(frame) {
      if (this.readyState !== 1) return;
      setTimeout(() => this.onmessage?.({data: JSON.stringify(frame)}), 0);
    }
    close() {
      if (this.readyState === 3) return;
      this.readyState = 3; sockets.delete(this);
      setTimeout(() => this.onclose?.({code: 1000}), 0);
    }
  }
  window.WebSocket = function (url, protocols) {
    const path = new URL(url, location.href).pathname;
    if (path === BASE + "/api/stream" || path === "/api/stream") return new FakeNervSocket(url);
    return new RealWebSocket(url, protocols);
  };

  function tick() {
    if (!state) return null;
    const c21 = state.cases.find(c => c.case_id === "CASE-21");
    if (c21 && c21.state !== "closed") {
      if (c21.state === "cell_running") {
        c21.state = "gate_checking";
        broadcast({type: "hill.moved", case_id: c21.case_id, zone: c21.zone, data: {from: "cell_running", to: "gate_checking"}});
        return "CASE-21";
      }
      if (c21.state === "gate_checking") {
        const done = c21.gates_passed + 1 >= c21.gates_total;
        c21.gates_passed = Math.min(c21.gates_total, c21.gates_passed + 1);
        broadcast({type: "gate.evaluated", case_id: c21.case_id, zone: c21.zone, data: {scope: "task", passed: true}});
        const to = done ? "verified" : "cell_running";
        c21.state = to;
        broadcast({type: "hill.moved", case_id: c21.case_id, zone: c21.zone, data: {from: "gate_checking", to}});
        return "CASE-21";
      }
      if (c21.state === "verified") {
        c21.state = "closed";
        broadcast({type: "case.closed", case_id: c21.case_id, zone: c21.zone, data: {resolution: "verified"}});
        return "CASE-21";
      }
    }
    const c09 = state.cases.find(c => c.case_id === "CASE-09");
    if (c09 && c09.state === "integrating" && !state.agents.some(a => a.active_case_id === "CASE-09")) {
      c09.gates_passed = c09.gates_total; c09.state = "verified";
      broadcast({type: "gate.evaluated", case_id: c09.case_id, zone: c09.zone, data: {scope: "integration", passed: true}});
      broadcast({type: "hill.moved", case_id: c09.case_id, zone: c09.zone, data: {from: "integrating", to: "verified"}});
      return "CASE-09";
    }
    const agy = state.agents.find(a => a.delegate === "agy");
    if (agy && agy.state !== "healthy") {
      agy.state = "healthy"; delete agy.last_error; delete agy.recovery_hint;
      broadcast({type: "delegate.status_changed", zone: agy.zone, data: {delegate: "agy", state: "healthy"}});
      return "agy";
    }
    if (state.agents.length > 0) {
      const first = state.agents[0];
      broadcast({type: "delegate.status_changed", zone: first.zone || "secure", data: {delegate: first.delegate, state: first.state || "healthy"}});
      return first.delegate || "heartbeat";
    }
    return null;
  }
  window.__nervDemoTick = tick;
  ready.then(() => setInterval(tick, 12000));

