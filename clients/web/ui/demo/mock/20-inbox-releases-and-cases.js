  function syncCaseDagAfterDecision(c, decisionId, approved) {
    if (!c?.dag_nodes) return;
    const target = "decision:" + decisionId;
    for (const n of c.dag_nodes) {
      if (n.id === target) n.status = approved ? "passed" : "failed";
    }
    const statusById = Object.fromEntries(c.dag_nodes.map(n => [n.id, n.status]));
    for (const n of c.dag_nodes) {
      if (n.kind !== "task" || n.status === "passed" || n.status === "failed") continue;
      const deps = n.depends_on || [];
      const blocked = deps.some(d => d.startsWith("decision:") && statusById[d] !== "passed");
      n.status = blocked ? "blocked" : (c.state === "cell_running" ? "running" : "pending");
    }
  }

  function assigneesForDecision(d) {
    const out = [];
    const push = s => { if (s && !out.includes(s)) out.push(s); };
    if (d.declassify?.producer_seat) push(d.declassify.producer_seat);
    const c = state.cases.find(x => x.case_id === d.case_id);
    for (const n of c?.dag_nodes || []) {
      if (n.kind === "task" && n.sub) push(n.sub.split(/\s*\/\s*/)[0].trim());
    }
    for (const s of state.seats) push(s.seat_id);
    if (out.length === 0) push("coordinator");
    return out;
  }

  function askDecision(body) {
    const q = String(body.question || "").trim();
    if (!q) return json(400, {error: "질문 내용을 입력하세요"});
    const card = pending().find(d => d.decision_id === body.decision_id && d.case_id === body.case_id);
    if (!card) return json(404, {error: "대기 중인 결정을 찾을 수 없습니다"});
    const assignees = assigneesForDecision(card);
    const seatId = String(body.target_seat || "").trim() || assignees[0];
    const sessId = String(body.session_id || "default").trim() || "default";
    const seatObj = state.seats.find(s => s.seat_id === seatId);
    const del = seatObj?.delegate || "claude";
    let answer;
    if (card.kind === "declassify") {
      answer = `**민감 항목 제거 완료**: 원본 사내 명세의 내부 테이블명, 원가율, 임계치는 모두 제거했습니다.\n\n- **검증 통과**: 스캐너 4종 규칙을 통과한 고객 노출 기능 3가지만 남겼습니다.\n- **보류 영향**: 반려 시 \`t3_landing_copy\` 작업은 대기 상태로 유지됩니다.`;
    } else if (card.kind === "pact_ratify") {
      answer = `[${seatId} 답변] 공개 REST 스키마와 DB 마이그레이션 없이 단건 루프 조회만 500건 청크 IN 배치 쿼리로 치환합니다. 카나리 지표 이상 시 단일 커밋 git revert로 즉시 이전 상태로 복구됩니다.`;
    } else {
      answer = `[${seatId} 답변] 새로 배치되는 전담 에이전트는 open 구역 전용이라 사내 저장소와 secure 허브에 접근할 수 없으며, 승인된 .public 요약본과 외부 공개 자료만 읽습니다.`;
    }
    const list = (state.inquiries[card.decision_id] ||= []);
    const inq = {
      inquiry_id: `inq_${card.decision_id}_${list.length + 1}`,
      case_id: card.case_id,
      decision_id: card.decision_id,
      target_seat: seatId,
      session_id: sessId,
      delegate: del,
      question: q,
      answer,
      source: "delegate_consult",
      asked_at: new Date().toISOString()
    };
    list.push(inq);
    broadcast({type: "decision.inquired", case_id: card.case_id, zone: "secure", data: {decision_id: card.decision_id, inquiry_id: inq.inquiry_id}});
    return json(200, {inquiry: inq});
  }

  function inspectEvidence(body) {
    const items = pending();
    const card = items.find(d => d.decision_id === body.decision_id && d.case_id === body.case_id);
    if (!card) return json(400, {error: "decision not found in inbox"});
    const tok = "evtok_demo_" + Math.random().toString(16).slice(2, 14);
    state.evidenceTokens[tok] = {case_id: card.case_id, decision_id: card.decision_id, consumed: false};
    return json(200, {
      evidence_token: tok,
      case_id: card.case_id,
      decision_id: card.decision_id,
      kind: card.kind,
      risk_tier: card.risk_tier,
      tried_and_evidence: card.tried_and_evidence || [],
      issued_at: new Date().toISOString()
    });
  }

  function resolveDecision(body) {
    const items = pending(), snap = snapshot(items);
    if (body.snapshot_token !== snap)
      return json(409, {error: "inbox queue shifted since snapshot; refresh before resolving", snapshot_token: snap});
    const card = items.find(d => d.decision_id === body.decision_id && d.case_id === body.case_id);
    if (!card) return json(409, {error: "decision is no longer in the inbox"});
    const opt = String(body.option || "");
    const isCustomDirective = opt === "custom_directive" && card.kind !== "declassify";
    if (isCustomDirective && !String(body.directive || "").trim())
      return json(400, {error: "실행 지침을 입력하세요."});
    if (!isCustomDirective && !card.options.some(o => o.option_id === opt) && !card.system_actions.includes(opt))
      return json(400, {error: `unknown option "${opt}" for decision "${card.decision_id}"`});
    const allow = Array.isArray(card.approve_options) && card.approve_options.length > 0 ? card.approve_options : null;
    const isApproval = !isCustomDirective && opt !== "defer" && opt !== "abort_case" && (allow ? allow.includes(opt) : !opt.startsWith("reject_"));
    if (card.risk_tier === "high" && isApproval && !card.resolved) {
      const tok = String(body.evidence_token || "").trim();
      const rec = state.evidenceTokens[tok];
      if (!rec || rec.consumed || rec.case_id !== card.case_id || rec.decision_id !== card.decision_id)
        return json(400, {error: "high-risk decision approval requires a valid server-issued one-time evidence_token"});
      rec.consumed = true;
    }
    const c = state.cases.find(x => x.case_id === card.case_id);
    let published = false;
    if (opt !== "defer") {
      card.resolved = true;
      card.selected_option = opt;
      if (opt === "custom_directive" && c) {
        const targetSeat = String(body.seat_id || "").trim();
        const targetSess = String(body.session_id || "").trim();
        const dirText = String(body.directive || "").trim();
        if (targetSeat) c.assigned_seat = targetSeat;
        if (targetSess) c.assigned_session = targetSess;
        if (c.state === "blocked_on_decision") c.state = "investigating";
        if (dirText) {
          c.steering_notes = c.steering_notes || [];
          c.steering_notes.push({
            steer_id: "st_" + Date.now(),
            action: "nudge",
            seat_id: targetSeat || c.assigned_seat || "",
            session_id: targetSess || c.assigned_session || "",
            directive: dirText,
            created_at: new Date().toISOString()
          });
        }
      }
      const approved = (card.approve_options || []).includes(opt);
      if (opt === "abort_case") {
        c.aborted = true;
        c.state = "closed";
        if (card.kind === "case_propose") c.dismissed_proposal = true;
        for (const n of (c.dag_nodes || [])) {
          if (n.kind === "task" && n.status !== "passed" && n.status !== "failed") n.status = "cancelled";
        }
      }
      else if (card.kind === "case_propose") {
        const propIds = card.case_proposal?.issue_ids || [];
        if (opt === "admit_case" || opt === "custom_directive") {
          if (c) {
            c.state = "investigating";
            const ov = body.proposal_override && typeof body.proposal_override === "object" ? body.proposal_override : null;
            if (ov) {
              if (String(ov.goal || "").trim()) c.goal = String(ov.goal).trim();
              if (ov.details !== undefined) c.details = String(ov.details || "").trim();
              if (String(ov.assigned_seat || "").trim()) c.assigned_seat = String(ov.assigned_seat).trim();
              if (Number(ov.max_minutes) > 0) {
                c.appetite = c.appetite || {max_minutes: 45, spent_minutes: 0, max_cost_usd: 2.0, spent_cost_usd: 0};
                c.appetite.max_minutes = Number(ov.max_minutes);
              }
              if (String(ov.workspace_id || "").trim()) c.workspace_id = String(ov.workspace_id).trim();
              if (String(ov.project_id || "").trim()) c.project_id = String(ov.project_id).trim();
              if (String(ov.target_branch || "").trim()) c.target_branch = String(ov.target_branch).trim();
              const ovRel = String(ov.target_release_id || "").trim();
              if (ovRel) {
                c.target_release_id = ovRel;
                const relRow = state.releases.find(r => r.release.release_id === ovRel && r.release.state !== "released" && r.release.state !== "rolled_back");
                if (relRow) {
                  relRow.release.included_cases = relRow.release.included_cases || [];
                  if (!relRow.release.included_cases.includes(c.case_id)) relRow.release.included_cases.push(c.case_id);
                  if (!String(ov.target_branch || "").trim() && relRow.release.release_branch) {
                    c.target_branch = relRow.release.release_branch;
                  }
                }
              }
              if (ov.auto_merge_on_verify !== undefined) {
                c.auto_merge_on_verify = Boolean(ov.auto_merge_on_verify && c.target_release_id);
              }
            }
          }
          for (const iid of propIds) {
            const iss = state.issues.find(i => i.issue_id === iid);
            if (iss) { iss.active_case_id = card.case_id; if (iss.status === "open" || iss.status === "triaged") iss.status = "in_case"; }
          }
        } else if (opt.startsWith("merge_case:")) {
          const targetCid = opt.slice("merge_case:".length).trim();
          for (const iid of propIds) {
            const iss = state.issues.find(i => i.issue_id === iid);
            if (iss) { iss.active_case_id = targetCid; if (iss.status === "open" || iss.status === "triaged") iss.status = "in_case"; }
          }
          if (c) { c.aborted = true; c.state = "closed"; c.dismissed_proposal = true; }
        } else if (opt === "close_wontfix") {
          for (const iid of propIds) {
            const iss = state.issues.find(i => i.issue_id === iid);
            if (iss) { iss.status = "wontfix"; iss.resolution_kind = "not_needed"; iss.resolution_note = "결정 수신함에서 케이스 불필요로 종결 처리함"; iss.closed_by_seat = "manager"; }
          }
          if (c) { c.aborted = true; c.state = "closed"; c.dismissed_proposal = true; }
        }
      }
      else if (card.kind === "pact_ratify") {
        c.state = opt === "approve_pact" ? (c.custom_pact ? "crest_review" : "cell_running") : "investigating";
      }
      else if (card.kind === "declassify" && opt === "approve_public") {
        const spec = card.declassify || {};
        const srcUri = spec.source_uri || "specs/team-plan-features@v1";
        const baseUri = String(spec.target_public_uri || (srcUri.replace(/@v\d+$/, "") + ".public")).replace(/@v\d+(?=\.public$|$)/, "");
        const pubBody = spec.public_payload || PUBLIC_SUMMARY;
        state.artifacts.push({
          artifact_uri: baseUri, version: 1, title: `${baseUri} (.public)`,
          origin_zone: "open", producer_seat: spec.producer_seat || "product-designer",
          source_case_id: card.case_id, tainted: false, stale: false,
          sha256: digest(pubBody), content: pubBody,
          declassified_from_uri: srcUri, derived_from: []
        });
        published = true;
      } else if (card.kind === "provision_seat" && opt === "approve_seat") {
        state.seats.push({seat_id: "b2b-marketer", archetype_id: "growth-marketer", zone: "open", delegate: "agy", model: "gemini-public",
          endpoint_profile: "public-gemini", allowed_namespaces: ["marketing/team-plan/**"]});
      } else if (card.kind === "deploy_approve" && card.ref_id) {
        const relRow = state.releases.find(r => r.release.release_id === card.ref_id);
        if (relRow) recomputeDemoReleaseReadiness(relRow);
      } else if (card.kind === "milestone_waive") {
        const [relId] = String(card.ref_id || "").split(":");
        const relRow = state.releases.find(r => r.release.release_id === relId);
        if (relRow) recomputeDemoReleaseReadiness(relRow);
      }
      if (c) syncCaseDagAfterDecision(c, card.decision_id, approved);
      broadcast({type: "decision.resolved", case_id: card.case_id, zone: "secure", data: {decision_id: card.decision_id, selected_option: opt}});
      if (published) broadcast({type: "artifact.published", zone: "open", data: {artifact_uri: card.declassify?.target_public_uri || "specs/team-plan-features.public", version: 1, origin_zone: "open"}});
    }
    const res = {resolved: true, published, decision_id: card.decision_id};
    if (published) res.published_uri = card.declassify.target_public_uri;
    return json(200, res);
  }

  function pruneDossier(seatId, entryId, z) {
    const dos = state.dossiers[seatId];
    if (!dos || (z === "open" && dos.zone !== "open")) return json(404, {error: "dossier not found"});
    const before = (dos.standing_corrections?.length || 0) + (dos.semantic_principles?.length || 0);
    dos.standing_corrections = (dos.standing_corrections || []).filter(e => e.id !== entryId);
    dos.semantic_principles = (dos.semantic_principles || []).filter(e => e.id !== entryId);
    const after = dos.standing_corrections.length + dos.semantic_principles.length;
    if (before === after) return json(404, {error: "entry_id not found in dossier"});
    broadcast({type: "dossier.pruned", zone: dos.zone || z, data: {seat_id: seatId}});
    return json(200, {pruned: true, seat_id: seatId, removed_id: entryId});
  }

  function buildDemoWasmIssuesMap() {
    const map = {};
    for (const iss of (state.issues || [])) {
      if (iss && iss.issue_id) map[iss.issue_id] = iss;
    }
    return map;
  }
  function buildDemoWasmDecisionsMap() {
    const map = {};
    for (const d of (state.decisions || [])) {
      if (!d || !d.decision_id || !d.resolved) continue;
      map[d.decision_id] = {
        decision_id: d.decision_id,
        kind: d.kind,
        ref_id: d.ref_id || "",
        target_sha256: d.target_sha256 || "",
        selected_option: d.selected_option || "",
        resolved: Boolean(d.resolved),
        consumed_by_deploy: Boolean(d.consumed_by_deploy),
      };
    }
    return map;
  }

  function recomputeDemoReleaseReadiness(row) {
    const r = row.release;
    const schedule = r.test_schedule || [];
    const passed = schedule.filter(m => m.status === "passed" || m.status === "waived").length;
    const wasmRep = wasmEvaluateReleaseReadiness(r, buildDemoWasmIssuesMap(), buildDemoWasmDecisionsMap());
    let blockers;
    if (wasmRep) {
      blockers = Array.isArray(wasmRep.blockers) ? wasmRep.blockers : [];
      row.readiness = {
        ready: Boolean(wasmRep.ready),
        milestones_passed: Number(wasmRep.milestones_passed) || 0,
        milestones_total: Number(wasmRep.milestones_total) || schedule.length,
        blockers,
        engine: "go-wasm",
      };
    } else {
      blockers = [];
      for (const m of schedule) {
        if (m.status !== "passed" && m.status !== "waived") {
          blockers.push(`테스트 일정 미통과: ${m.title} (${m.status}, 담당: ${m.owner_seat}, 예정: ${m.planned_date})`);
        }
      }
      const env = r.deployment?.environment || "production";
      if (env === "production") {
        const approvedDeploy = state.decisions.find(d =>
          d.kind === "deploy_approve" && d.ref_id === r.release_id && d.resolved && d.selected_option === "approve_deploy" && !d.consumed_by_deploy
        );
        if (!approvedDeploy) {
          blockers.push("관리자 운영 배포 결정(deploy_approve -> approve_deploy, 대상 Release 일치 및 미사용) 미승인");
        }
      }
      row.readiness = {
        ready: blockers.length === 0,
        milestones_passed: passed,
        milestones_total: schedule.length,
        blockers
      };
    }
    const env = r.deployment?.environment || "production";
    const stageIds = Array.isArray(r.stages) && r.stages.length > 0 ? r.stages : (r.project_id ? [r.project_id] : []);
    if (stageIds.length > 0) {
      r.stage_states = r.stage_states || {};
      const srMap = {};
      const projMap = new Map((state.projects || []).map(p => [p.project_id, p]));
      for (const sid of stageIds) {
        const proj = projMap.get(sid);
        const upstreams = Array.isArray(proj?.upstream_targets) ? proj.upstream_targets.filter(u => stageIds.includes(u)) : [];
        const upstreamSatisfied = upstreams.every(u => r.stage_states[u]?.state === "deployed");
        const stSchedule = schedule.filter(m => !m.stage_id || m.stage_id === sid);
        const stPassed = stSchedule.filter(m => m.status === "passed" || m.status === "waived").length;
        const stBlockers = [];
        if (!upstreamSatisfied) {
          for (const u of upstreams) {
            if (r.stage_states[u]?.state !== "deployed") stBlockers.push(`선행 스테이지(${u}) 미완료`);
          }
        }
        for (const m of stSchedule) {
          if (m.status !== "passed" && m.status !== "waived") {
            stBlockers.push(`검증 미통과: ${m.title} (${m.status}, 담당: ${m.owner_seat || "-"}, 예정: ${m.planned_date || "-"})`);
          }
        }
        const stEnv = proj?.default_env || env;
        const isProd = stEnv === "prod" || stEnv === "production";
        if (isProd && r.state !== "released") {
          const approvedDeploy = state.decisions.find(d =>
            d.kind === "deploy_approve" && d.ref_id === r.release_id && d.resolved && d.selected_option === "approve_deploy" && !d.consumed_by_deploy
          );
          if (!approvedDeploy) {
            stBlockers.push("관리자 운영 배포 결정(deploy_approve -> approve_deploy, 대상 Release 일치 및 미사용) 미승인");
          }
        }
        const curSt = r.stage_states[sid] || {stage_id: sid, state: "pending"};
        if (r.state === "released") {
          curSt.state = "deployed";
        } else if (!isProd && upstreamSatisfied && stSchedule.length > 0 && stPassed === stSchedule.length) {
          curSt.state = "deployed";
          if (!curSt.deployed_at) curSt.deployed_at = new Date().toISOString();
        } else if (curSt.state !== "deployed") {
          curSt.state = stPassed > 0 || stSchedule.some(m => m.status === "running" || m.status === "failed") ? "verifying" : "pending";
        }
        r.stage_states[sid] = curSt;
        srMap[sid] = {
          stage_id: sid,
          ready: stBlockers.length === 0,
          upstream_satisfied: upstreamSatisfied,
          milestones_passed: stPassed,
          milestones_total: stSchedule.length,
          blockers: stBlockers
        };
      }
      row.stage_readiness = srMap;
    }
    if (r.state !== "released" && r.state !== "rolled_back") {
      r.state = blockers.length === 0 ? "ready_for_deploy" : (passed > 0 ? "testing" : "planning");
    }
  }

  function deployDemoRelease(releaseId) {
    const row = state.releases.find(r => r.release.release_id === releaseId);
    if (!row) return json(404, {error: "release not found"});
    if (row.release.state === "released" || row.release.state === "rolled_back")
      return json(409, {error: "cannot mutate or re-deploy an already released or rolled_back release"});
    recomputeDemoReleaseReadiness(row);
    if (!row.readiness?.ready) return json(400, {error: "release is not ready for deploy"});
    const dec = state.decisions.find(d => d.kind === "deploy_approve" && d.ref_id === releaseId && d.resolved && d.selected_option === "approve_deploy");
    if (dec) dec.consumed_by_deploy = true;
    row.release.state = "released";
    row.release.deployment.deployed_at = new Date().toISOString();
    for (const iid of row.release.included_issues || []) {
      const iss = state.issues.find(i => i.issue_id === iid);
      if (iss) iss.status = "released";
    }
    broadcast({type: "release.deployed", zone: row.release.zone || "secure", data: {release_id: releaseId}});
    return json(200, {released: true, release: row.release});
  }

  function rollbackDemoRelease(releaseId) {
    const row = state.releases.find(r => r.release.release_id === releaseId);
    if (!row) return json(404, {error: "release not found"});
    if (row.release.state !== "released") return json(409, {error: "release must be in released state to rollback"});
    row.release.state = "rolled_back";
    broadcast({type: "release.rolled_back", zone: row.release.zone || "secure", data: {release_id: releaseId}});
    return json(200, {rolled_back: true, release: row.release});
  }

  function nextDemoCaseId() {
    let maxNum = 0;
    const upperSet = new Set();
    for (const c of state.cases) {
      const up = String(c.case_id || "").trim().toUpperCase();
      upperSet.add(up);
      const m = up.match(/^CASE-(\d{1,6})$/);
      if (m) {
        const n = Number(m[1]);
        if (n > maxNum) maxNum = n;
      }
    }
    for (let next = maxNum + 1; ; next++) {
      const cand = next >= 100 ? ("CASE-" + next) : ("CASE-" + String(next).padStart(2, "0"));
      if (!upperSet.has(cand)) return cand;
    }
  }

  function createDemoCase(body) {
    let cid = String(body.case_id || "").trim();
    if (!cid) cid = nextDemoCaseId();
    const details = String(body.details || "").trim();
    let goal = String(body.goal || "").trim();
    if (!goal && details) {
      const firstLine = details.split(/\r?\n/).map(l => l.replace(/^[#*\-+>\s]+/, "").trim()).find(Boolean) || "";
      goal = firstLine.slice(0, 120);
    }
    const cz = String(body.zone || "secure").trim();
    const assignedSeat = String(body.assigned_seat || "").trim() || (cz === "secure" ? "orders-api" : "");
    const assignedSess = String(body.session_id || body.assigned_session || "").trim() || ("case-" + cid);
    if (!cid || !goal) return json(400, {error: "case_id and goal (or details) are required"});
    if (state.cases.some(c => c.case_id === cid)) return json(400, {error: "case_id already exists"});
    const tier = state.settings.deployment_tier || "hybrid-zones";
    if (cz === "open" && (tier === "airgapped" || tier === "vpc-private"))
      return json(403, {error: "open zone forbidden by deployment_tier"});
    const initSteps = [];
    for (const rawLine of details.split(/\r?\n/)) {
      const m = rawLine.match(/^\s*(?:[-*+]|\d+[.)])\s+\[([ xX\-~>!])\]\s+(.+?)\s*$/);
      if (m) {
        const ch = m[1];
        const st = (ch === "x" || ch === "X") ? "done" : ((ch === "-" || ch === "~" || ch === ">") ? "in_progress" : (ch === "!" ? "failed" : "pending"));
        initSteps.push({step_id: "step_" + (initSteps.length + 1), title: m[2].trim(), status: st});
      }
    }
    const targetRelId = String(body.target_release_id || "").trim();
    const autoMerge = Boolean(body.auto_merge_on_verify && targetRelId);
    const projectId = String(body.project_id || "").trim();
    let targetBranch = String(body.target_branch || "").trim();
    if (targetRelId) {
      const relRow = state.releases.find(r => r.release.release_id === targetRelId && r.release.state !== "released" && r.release.state !== "rolled_back");
      if (relRow) {
        relRow.release.included_cases = relRow.release.included_cases || [];
        if (!relRow.release.included_cases.includes(cid)) relRow.release.included_cases.push(cid);
        if (!targetBranch && relRow.release.release_branch) targetBranch = relRow.release.release_branch;
      }
    }
    const nc = {
      case_id: cid,
      zone: cz,
      goal,
      ...(details ? {details} : {}),
      ...(assignedSeat ? {assigned_seat: assignedSeat, assigned_session: assignedSess} : {}),
      ...(targetRelId ? {target_release_id: targetRelId} : {}),
      ...(autoMerge ? {auto_merge_on_verify: true} : {}),
      ...(projectId ? {project_id: projectId} : {}),
      ...(targetBranch ? {target_branch: targetBranch} : {}),
      ...(initSteps.length >= 2 ? {steps: initSteps} : {}),
      state: "investigating",
      gates_passed: 0,
      gates_total: 0,
      appetite: {max_minutes: Number(body.max_minutes) || 45, spent_minutes: 0, max_cost_usd: Number(body.max_cost_usd) || 2.0, spent_cost_usd: 0},
      evidence_secured: false,
      forecast: {eta: {stage: "cold_start"}}
    };
    state.cases.unshift(nc);
    const ext = String(body.external_ref || "").trim();
    if (ext) {
      state.issues.push({
        issue_id: "ISS-EXT-" + digest(cid + ext),
        title: goal,
        kind: "feature",
        severity: "medium",
        status: "in_case",
        zone: cz,
        feedback_ids: [],
        active_case_id: cid,
        external_ref: ext,
        tainted: cz === "open"
      });
    }
    broadcast({type: "case.opened", case_id: cid, zone: cz, data: {goal}});
    return json(201, nc);
  }

  function attachDemoCaseDoc(cid, body) {
    const c = state.cases.find(x => x.case_id === cid);
    if (!c) return json(404, {error: "case not found"});
    const decId = String(body.decision_id || "").trim();
    if (decId) {
      const dec = state.decisions.find(d => d.case_id === cid && d.decision_id === decId);
      if (!dec) return json(400, {error: "decision not found on case"});
      if (dec.resolved) return json(400, {error: "cannot attach reference document onto an already resolved decision"});
    }
    const prov = String(body.provider || "obsidian").toLowerCase();
    const hasResolved = state.decisions.some(d => d.case_id === cid && d.resolved);
    let ref;
    if (prov === "confluence") {
      const page = String(body.page || "").trim();
      const conn = String(body.connector || "ops-wiki").trim();
      if (!page) return json(400, {error: "confluence page ID is required"});
      ref = {
        ref_id: "docref_conf_" + page + "_" + Date.now(),
        case_id: cid,
        decision_id: decId,
        post_decision: !decId && hasResolved,
        provider: "confluence",
        source_name: conn,
        doc_id: page,
        title: "Confluence 운영 지침 #" + page,
        origin_zone: "secure",
        authority: "reference_only",
        external_sourced: true,
        reviewed_version: "4",
        drifted: false,
        url: "https://confluence.example.com/spaces/OPS/pages/" + encodeURIComponent(page),
        snapshot_excerpt: "[Confluence 고정 스냅샷] 운영 점검 및 롤백 기준이 확인되었습니다."
      };
    } else {
      const vault = String(body.vault || "team-vault").trim();
      const file = String(body.file || "").trim();
      if (!state.settings.vaults.some(v => v.name === vault)) {
        return json(400, {error: "web console requires a registered vault name"});
      }
      if (!file) return json(400, {error: "markdown file path is required"});
      ref = {
        ref_id: "docref_obs_" + digest(file) + "_" + Date.now(),
        case_id: cid,
        decision_id: decId,
        post_decision: !decId && hasResolved,
        provider: "obsidian",
        source_name: vault,
        doc_id: file,
        title: file,
        origin_zone: c.zone,
        authority: "reference_only",
        external_sourced: true,
        reviewed_version: "v1",
        drifted: false,
        snapshot_excerpt: "[Obsidian Vault 고정 스냅샷] " + file + " 본문 해시가 원장에 고정되었습니다."
      };
    }
    state.docRefs.push(ref);
    broadcast({type: "doc.referenced", case_id: cid, zone: c.zone, data: {ref_id: ref.ref_id}});
    return json(200, {doc_ref: ref});
  }

  function publishDemoCaseReport(cid, body) {
    const c = state.cases.find(x => x.case_id === cid);
    if (!c) return json(404, {error: "case not found"});
    const prov = String(body.provider || "obsidian").toLowerCase();
    const now = new Date().toISOString();
    if (prov === "confluence") {
      const docId = String(992000 + state.publishedDocs.length);
      const url = "https://confluence.example.com/spaces/OPS/pages/" + docId;
      const rec = {
        entity_kind: "case", entity_id: cid, provider: "confluence", source_name: body.connector || "ops-wiki",
        doc_id: docId, title: `[NERV 보고서] ${cid} ${c.goal}`, version: "1", url,
        zone: c.zone, authority: "retrospective_draft", sha256: digest(cid + now), published_at: now
      };
      state.publishedDocs.push(rec);
      broadcast({type: "case.retro_exported", case_id: cid, zone: c.zone, data: {provider: "confluence", url}});
      return json(200, {retro: {case_id: cid, provider: "confluence", connector: rec.source_name, doc_id: docId, version: "1", url, authority: "retrospective_draft"}});
    }
    const relPath = "retrospectives/" + cid + ".md";
    const rec = {
      entity_kind: "case", entity_id: cid, provider: "obsidian", source_name: body.vault || "team-vault",
      title: `${cid} 완료 회고 노트`, version: "v1", rel_path: relPath,
      zone: c.zone, authority: "retrospective_draft", sha256: digest(cid + now), published_at: now
    };
    state.publishedDocs.push(rec);
    broadcast({type: "case.retro_exported", case_id: cid, zone: c.zone, data: {provider: "obsidian", rel_path: relPath}});
    return json(200, {retro: {case_id: cid, provider: "obsidian", vault: rec.source_name, rel_path: relPath, authority: "retrospective_draft"}});
  }

  function publishDemoReleaseDoc(rid, body) {
    const row = state.releases.find(r => r.release.release_id === rid);
    if (!row) return json(404, {error: "release not found"});
    const prov = String(body.provider || "obsidian").toLowerCase();
    const now = new Date().toISOString();
    let rec;
    if (prov === "confluence") {
      const docId = String(993000 + state.publishedDocs.length);
      rec = {
        entity_kind: "release", entity_id: rid, provider: "confluence", source_name: body.connector || "ops-wiki",
        doc_id: docId, title: `[NERV 릴리즈 노트] ${rid} (${row.release.version})`, version: "1",
        url: "https://confluence.example.com/spaces/OPS/pages/" + docId,
        zone: row.release.zone, authority: "release_notes_draft", sha256: digest(rid + now), published_at: now
      };
    } else {
      rec = {
        entity_kind: "release", entity_id: rid, provider: "obsidian", source_name: body.vault || "team-vault",
        title: `${rid} (${row.release.version}) 릴리즈 노트`, version: "v1", rel_path: `releases/${rid}.md`,
        zone: row.release.zone, authority: "release_notes_draft", sha256: digest(rid + now), published_at: now
      };
    }
    state.publishedDocs.push(rec);
    broadcast({type: "release.doc_published", zone: row.release.zone, data: {release_id: rid, provider: prov}});
    return json(200, {published_doc: rec});
  }

  function runDemoScheduler(body) {
    const jobName = String(body.job || "").trim();
    const job = state.schedulerStatus.jobs.find(j => j.job === jobName);
    if (!job) return json(400, {error: "unknown scheduler job"});
    job.runs_total += 1;
    job.last_run_at = new Date().toISOString();
    job.last_status = "ok";
    if (jobName === "connector_sync") job.last_summary = `커넥터 ${state.settings.integrations.length}개 즉시 동기화 완료`;
    else if (jobName === "idle_dream") job.last_summary = "유휴 컴패니언 기억 공고화 즉시 점검 완료";
    else job.last_summary = "갱신 필요 산출물(Stale) 즉시 점검 완료";
    state.schedulerStatus.updated_at = job.last_run_at;
    broadcast({type: "delegate.status_changed", zone: "secure", data: {job: jobName}});
    return json(200, {job_status: job, scheduler: state.schedulerStatus});
  }

  function saveDemoSettings(body) {
    const rank = t => t === "airgapped" ? 3 : (t === "vpc-private" ? 2 : 1);
    const nextTier = String(body.deployment_tier || state.settings.deployment_tier);
    if (rank(nextTier) < rank(state.settings.persisted_tier)) {
      return json(403, {error: "deployment_tier downgrade is forbidden"});
    }
    const nextVaults = Array.isArray(body.vaults) ? body.vaults : state.settings.vaults;
    const nextInts = Array.isArray(body.integrations) ? body.integrations : state.settings.integrations;
    const nextEps = Array.isArray(body.endpoints) ? body.endpoints : state.settings.endpoints;
    const allowedAuthByOrigin = {};
    for (const oldInt of state.settings.integrations) {
      const orig = String(oldInt.api_base_url || (oldInt.provider === "github" ? "https://api.github.com" : "")).replace(/\/+$/, "").toLowerCase();
      if (orig && oldInt.auth_env) (allowedAuthByOrigin[orig] ||= new Set()).add(oldInt.auth_env);
    }
    for (const ni of nextInts) {
      const orig = String(ni.api_base_url || (ni.provider === "github" ? "https://api.github.com" : "")).replace(/\/+$/, "").toLowerCase();
      if (ni.auth_env && !allowedAuthByOrigin[orig]?.has(ni.auth_env)) {
        return json(403, {error: "binding an unapproved auth_env credential to connector host via web API is forbidden"});
      }
    }
    if (nextTier === "airgapped") {
      if (nextInts.length > 0) {
        return json(400, {error: "airgapped deployment_tier forbids external integrations; remove connectors first"});
      }
      if (nextVaults.some(v => v.zone === "open") || nextEps.some(e => e.zone === "open")) {
        return json(400, {error: "airgapped deployment_tier forbids open-zone vaults or endpoints"});
      }
    } else if (nextTier === "vpc-private") {
      if (nextVaults.some(v => v.zone === "open") || nextInts.some(i => i.zone === "open") || nextEps.some(e => e.zone === "open")) {
        return json(400, {error: "vpc-private deployment_tier forbids open-zone connectors, vaults, or endpoints"});
      }
    }
    state.settings.deployment_tier = nextTier;
    state.settings.persisted_tier = nextTier;
    if (Array.isArray(body.repos)) {
      state.settings.repos = body.repos
        .map(r => ({id: String(r.id || "").trim(), path: String(r.path || "").trim()}))
        .filter(r => r.id && r.path);
    }
    if (body.scheduler) {
      state.settings.scheduler = body.scheduler;
      state.schedulerStatus.enabled = Boolean(body.scheduler.enabled);
      state.schedulerStatus.running = Boolean(body.scheduler.enabled);
    }
    state.settings.vaults = nextVaults;
    state.settings.integrations = nextInts;
    state.settings.endpoints = nextEps;
    broadcast({type: "connector.synced", zone: "secure", data: {saved: true}});
    return json(200, {saved: true, ...state.settings, scheduler_status: state.schedulerStatus});
  }

  function investigateDemoCase(cid, body) {
    const c = state.cases.find(x => x.case_id === cid);
    if (!c) return json(404, {error: "case not found"});
    const seatId = String(body.seat_id || "").trim();
    const sessionId = String(body.session_id || "").trim();
    const question = String(body.question || "").trim();
    if (!seatId || !question) return json(400, {error: "seat_id and question are required"});
    const seat = state.seats.find(s => s.seat_id === seatId);
    if (!seat) return json(400, {error: "seat is not provisioned"});
    if (seat.zone !== c.zone) return json(403, {error: `cannot run ${seat.zone} seat on ${c.zone} case`});
    if (sessionId) {
      c.assigned_seat = seatId;
      c.assigned_session = sessionId;
    }
    if (body.evidence_ref) c.evidence_secured = true;
    else c.evidence_secured = true;
    c.appetite = c.appetite || {max_minutes: 45, spent_minutes: 0, max_cost_usd: 2.0, spent_cost_usd: 0};
    c.appetite.spent_minutes = Math.min(c.appetite.max_minutes, (c.appetite.spent_minutes || 0) + 2);
    const findings = `[격리 읽기 전용 조사 요약 - ${seatId}${sessionId ? " / 세션 " + sessionId : ""}]\n질문: ${question}\n- 직무 보관함(Role Dossier) 원칙 2건 회상 완료\n- 재현 트레이스 및 호출 경로 확인 완료 (저장소 변경 0건)`;
    (state.caseOutputs[cid] ||= []).push({
      output_id: `out_${cid}_${Date.now()}`,
      case_id: cid,
      task_id: "uphill_consult",
      seat_id: seatId,
      ...(sessionId ? {session_id: sessionId} : {}),
      delegate: seat.delegate,
      zone: c.zone,
      mode: "investigate",
      status: "completed",
      request_summary: question,
      request_prompt: `Investigation for Case ${cid} (${c.goal})\nQuestion: ${question}`,
      headline: `질문(${question}) 경로 추적 및 재현 트레이스 확보 완료`,
      excerpt: findings,
      created_at: new Date().toISOString()
    });
    broadcast({type: "evidence.recorded", case_id: cid, zone: c.zone, data: {seat_id: seatId}});
    return json(200, {case_id: cid, seat_id: seatId, ...(sessionId ? {session_id: sessionId} : {}), findings, recalled_tokens: 340, resulting_hill_state: c.state});
  }

  function submitDemoCasePact(cid, body) {
    const c = state.cases.find(x => x.case_id === cid);
    if (!c) return json(404, {error: "case not found"});
    const p = body.pact || {};
    const pactId = String(p.pact_id || ("pact_" + cid.toLowerCase())).trim();
    const tasks = Array.isArray(p.tasks) ? p.tasks : [];
    if (tasks.length === 0) return json(400, {error: "pact must contain at least one task"});
    const decIdRaw = String(body.decision_id || ("dec_ratify_" + pactId)).trim();
    const decId = decIdRaw.startsWith("dec_") ? decIdRaw : ("dec_" + decIdRaw);
    const pactSha = digest(JSON.stringify(p));

    c.pact_id = pactId;
    c.custom_pact = p;
    c.pact_ratified = false;
    c.state = "blocked_on_decision";
    c.gates_total = tasks.length;
    c.gates_passed = 0;
    c.dag_nodes = [
      {id: "decision:" + decId, kind: "decision", label: decId, sub: "pact_ratify", zone: c.zone, status: "blocked"},
      ...tasks.map(t => ({
        id: t.task_id || "t1_impl",
        kind: "task",
        label: t.task_id || "t1_impl",
        sub: `${t.seat || "orders-api"} / ${t.delegate || "codex"}`,
        zone: t.zone || c.zone,
        status: "blocked",
        depends_on: ["decision:" + decId, ...(t.depends_on || [])]
      }))
    ];
    state.decisions = state.decisions.filter(d => !(d.case_id === cid && d.decision_id === decId));
    state.decisions.unshift({
      decision_id: decId,
      ref_id: pactId,
      target_sha256: pactSha,
      case_id: cid,
      zone: c.zone,
      kind: "pact_ratify",
      risk_tier: "medium",
      blocking_case: true,
      headline: `실행 계획 ${pactId} (rev ${p.revision || 1}) 승인 요청`,
      blocking_impact: "승인 전까지 격리 작업공간 실행 대기",
      tried_and_evidence: [`pact_sha256: ${pactSha}`, `tasks: ${tasks.map(t => t.task_id).join(", ")}`],
      options: [
        {option_id: "approve_pact", label: "(권장) 실행 계획 승인", expected_outcome: "격리 작업공간 실행 시작", risk: p.outcome_forecast?.rollback || "instant_git_revert"},
        {option_id: "reject_pact", label: "실행 계획 반려 (범위 및 제약 재수정)", expected_outcome: "원인 및 해법 조사 단계로 복귀", risk: "실행 지연"}
      ],
      approve_options: ["approve_pact"],
      system_actions: ["defer", "abort_case"],
      recommendation: "approve_pact",
      resolved: false
    });
    broadcast({type: "pact.drafted", case_id: cid, zone: c.zone, data: {pact_id: pactId}});
    broadcast({type: "decision.requested", case_id: cid, zone: "secure", data: {decision_id: decId, kind: "pact_ratify"}});
    return json(200, {submitted: true, case_id: cid, pact_id: pactId, pact_sha256: pactSha, decision_id: decId});
  }

  function ratifyDemoCasePact(cid) {
    const c = state.cases.find(x => x.case_id === cid);
    if (!c || !c.pact_id) return json(400, {error: "no drafted pact on case"});
    const dec = state.decisions.find(d => d.case_id === cid && d.kind === "pact_ratify" && (!d.ref_id || d.ref_id === c.pact_id));
    if (dec && (!dec.resolved || dec.selected_option !== "approve_pact")) {
      return json(403, {error: "pact requires an approved pact_ratify decision before ratification"});
    }
    c.pact_ratified = true;
    c.state = "crest_review";
    for (const n of (c.dag_nodes || [])) {
      if (n.kind === "decision") n.status = "passed";
      else if (n.status === "blocked") n.status = "pending";
    }
    broadcast({type: "pact.ratified", case_id: cid, zone: c.zone, data: {pact_id: c.pact_id}});
    return json(200, {ratified: true, case_id: cid, pact_sha256: digest(c.pact_id)});
  }

  function runDemoCase(cid, body = {}) {
    const c = state.cases.find(x => x.case_id === cid);
    if (!c || !c.pact_ratified) return json(400, {error: "cannot execute Pact: pact is not ratified"});
    const runSess = String(body.session_id || "").trim();
    const taskNodes = (c.dag_nodes || []).filter(n => n.kind === "task");
    c.gate_tasks = taskNodes.map(tn => {
      const parts = String(tn.sub || "").split("/").map(s => s.trim());
      const seatName = parts[0] || "orders-api";
      const prod = parts[1] || "codex";
      const ver = prod === "claude" ? "codex" : "claude";
      tn.status = "passed";
      (state.caseOutputs[cid] ||= []).push({
        output_id: `out_${cid}_${tn.id}_${Date.now()}`,
        case_id: cid,
        task_id: tn.id,
        seat_id: seatName,
        ...(runSess ? {session_id: runSess} : {}),
        delegate: prod,
        zone: c.zone,
        mode: "execute",
        status: "completed",
        request_summary: `${tn.id} 격리 셀 구현 및 검증`,
        headline: `${tn.id} 구현 및 교차 검증 통과 (${prod} -> ${ver})`,
        excerpt: `[${seatName} / ${prod}] 격리 워크트리 패치 작성 및 러너 검증 통과`,
        created_at: new Date().toISOString()
      });
      return {task_id: tn.id, passed: true, producer_delegate: prod, verifier_delegate: ver, same_model_verified: false};
    });
    c.gates_total = Math.max(1, taskNodes.length);
    c.gates_passed = c.gates_total;
    c.state = "verified";
    c.evidence_secured = true;
    for (const iss of state.issues) {
      if (iss.active_case_id === cid && iss.status !== "released") iss.status = "verified";
    }
    broadcast({type: "gate.evaluated", case_id: cid, zone: c.zone, data: {scope: "integration", passed: true}});
    broadcast({type: "hill.moved", case_id: cid, zone: c.zone, data: {from: "cell_running", to: "verified"}});
    return json(200, {
      case_id: cid,
      execution_order: taskNodes.map(t => t.id),
      merge_commit_sha: digest(cid + Date.now()).padEnd(40, "0").slice(0, 40),
      discarded: false
    });
  }

  function requestDemoDeclassify(body) {
    const cid = String(body.case_id || "").trim();
    const srcUri = String(body.source_uri || "").trim();
    const summary = String(body.summary || "").trim();
    if (!cid || !srcUri || !summary) return json(400, {error: "case_id, source_uri, and summary are required"});
    const findings = [];
    const wasmZone = wasmCheckZoneFlow("secure", "open", summary);
    if (/(sk-[A-Za-z0-9_-]{12,}|AKIA[0-9A-Z]{12,}|ghp_[A-Za-z0-9]{16,}|Bearer\s+[A-Za-z0-9._-]{12,})/.test(summary) ||
        (wasmZone && wasmZone.redacted && wasmZone.redacted !== summary)) {
      findings.push("secret_token_pattern");
    }
    if (/\.(internal|corp|lan)\b/i.test(summary) || /\b(10\.\d+\.\d+\.\d+|192\.168\.\d+\.\d+)\b/.test(summary)) {
      findings.push("internal_host_or_private_ip");
    }
    if (/(\/Users\/|\/var\/lib\/|\/etc\/)/.test(summary)) {
      findings.push("host_filesystem_path");
    }
    if (findings.length > 0) {
      return json(422, {passed: false, findings, error: "반출 스캐너 차단: " + findings.join("; ")});
    }
    const decId = String(body.decision_id || ("dec_declass_" + digest(cid + srcUri + summary).slice(0, 8))).trim();
    const baseSrc = srcUri.replace(/@v\d+$/, "");
    const targetPub = baseSrc.endsWith(".public") ? baseSrc : (baseSrc + ".public");
    state.decisions.unshift({
      decision_id: decId,
      ref_id: "decl_" + decId.replace(/^dec_/, ""),
      target_sha256: digest(summary),
      case_id: cid,
      zone: "secure",
      kind: "declassify",
      risk_tier: "high",
      blocking_case: false,
      headline: `산출물 ${srcUri} 개방 구역(.public) 반출 승인 요청`,
      blocking_impact: "반출 승인 전까지 개방 구역 후속 작업 대기",
      tried_and_evidence: [
        "자동 스캐너 규칙 4개 통과: secrets, internal_hosts, abs_paths, code_block_limit",
        `source_uri: ${srcUri}`
      ],
      declassify: {
        declass_id: "decl_" + decId.replace(/^dec_/, ""),
        source_uri: srcUri,
        source_sha256: digest(srcUri),
        target_public_uri: targetPub,
        public_payload: summary,
        public_payload_sha256: digest(summary),
        producer_seat: "platform-architect"
      },
      options: [
        {option_id: "approve_public", label: "(권장) 개방 구역에 게시 승인", expected_outcome: "개방 구역에 .public 파생본 게시", risk: "문맥상 비정형 기밀 유무 최종 확인 필요"},
        {option_id: "reject_declass", label: "반출 거절", expected_outcome: "외부 공유 차단", risk: "개방 구역 작업 수행 불가"}
      ],
      approve_options: ["approve_public"],
      system_actions: ["defer", "abort_case"],
      recommendation: "approve_public",
      resolved: false
    });
    broadcast({type: "decision.requested", case_id: cid, zone: "secure", data: {decision_id: decId, kind: "declassify"}});
    return json(200, {passed: true, decision_id: decId});
  }

  function splitCsv(s) {
    return String(s || "").split(",").map(x => x.trim()).filter(Boolean);
  }

  function demoReleaseIssueError(ids, zone) {
    const missing = [];
    for (const id of new Set(ids)) {
      const issue = state.issues.find(i => i.issue_id === id && i.zone === zone);
      if (!issue || (issue.active_case_id && !state.cases.some(c => c.case_id === issue.active_case_id && c.zone === zone))) {
        return json(400, {code: "release_issue_unavailable", error: "Release issue unavailable"});
      }
      if (!issue.active_case_id) missing.push(id);
    }
    return missing.length ? json(400, {code: "release_issue_unlinked", issue_ids: missing, error: "Active case required"}) : null;
  }

  function planDemoRelease(body) {
    const rid = String(body.release_id || "").trim();
    const ver = String(body.version || "").trim();
    const title = String(body.title || "").trim();
    if (!rid || !ver || !title) return json(400, {error: "release_id, version, and title are required"});
    if (state.releases.some(r => r.release.release_id === rid)) return json(409, {error: "release already exists"});
    const relDate = String(body.release_date || "2026-12-15").trim();
    const candSha = String(body.candidate_sha || "a1b2c3d4e5f60718293a4b5c6d7e8f9012345678").trim();
    const wfs = Array.isArray(body.required_workflows) && body.required_workflows.length > 0 ? body.required_workflows : splitCsv(body.workflows_csv || "ci.yml");
    const incCases = Array.isArray(body.included_cases) && body.included_cases.length > 0 ? body.included_cases : splitCsv(body.cases_csv);
    const incIssues = Array.isArray(body.included_issues) && body.included_issues.length > 0 ? body.included_issues : splitCsv(body.issues_csv);
    const issueError = demoReleaseIssueError(incIssues, body.zone || "secure");
    if (issueError) return issueError;
    const depCase = String(body.deploy_case_id || incCases[0] || "CASE-18").trim();
    const rawStages = Array.isArray(body.stages) && body.stages.length > 0
      ? body.stages.map(s => String(s || "").trim()).filter(Boolean)
      : [];
    let stages = rawStages;
    if (stages.length === 0) {
      const reqProj = String(body.project_id || "").trim();
      if (reqProj === "orders-api" || reqProj === "orders-staging" || !reqProj) {
        stages = ["orders-staging", "orders-api"];
      } else {
        stages = [reqProj];
      }
    }
    const projId = (stages.includes("orders-api") ? "orders-api" : String(body.project_id || stages[stages.length - 1] || "orders-api").trim());
    const defaultStageId = stages[0] || projId;
    const rawSchedule = body.test_schedule?.length ? body.test_schedule : [
      {milestone_id: "unit_regression", title: "단위 및 경합 회귀 테스트", owner_seat: "orders-api", planned_date: relDate, status: "pending"},
      {milestone_id: "staging_e2e", title: "스테이징 통합 시나리오 검증", owner_seat: "release-coordinator", planned_date: relDate, status: "pending"},
      {milestone_id: "security_audit", title: "보안 및 반출 감사", owner_seat: "platform-architect", planned_date: relDate, status: "pending"}
    ];
    const schedule = rawSchedule.map(m => ({...m, stage_id: String(m.stage_id || defaultStageId).trim()}));
    const stageStates = {};
    for (const sid of stages) stageStates[sid] = {stage_id: sid, state: "pending"};
    const newRow = {
      release: {
        release_id: rid, version: ver, title, zone: "secure", state: "planning", release_date: relDate,
        workspace_id: String(body.workspace_id || "orders-service").trim(),
        release_branch: String(body.release_branch || ("release/" + ver)).trim(),
        base_branch: String(body.base_branch || "main").trim(),
        project_id: projId, stages, stage_states: stageStates,
        target_repo_id: body.target_repo_id || "",
        included_cases: incCases, included_issues: incIssues,
        deployment: {
          environment: "production", strategy: "canary",
          connector: String(body.connector || "github-orders").trim(),
          gitops_connector: String(body.gitops_connector || "argocd-prod").trim(),
          gitops_app: String(body.gitops_app || "orders-service-prod").trim(),
          candidate_sha: candSha,
          required_workflows: wfs,
          rollback_ref: String(body.rollback_ref || "HEAD~1").trim(),
          deploy_case_id: depCase,
          deploy_decision_id: "dec_deploy_" + rid
        },
        test_schedule: schedule
      },
      ci_report: candSha ? {
        connector: String(body.connector || "github-orders").trim(), provider: "github", repo: "acme/orders-service",
        candidate_sha: candSha, required_workflows: wfs, overall_status: "passed",
        checks: wfs.map(w => ({provider: "github", repo: "acme/orders-service", workflow: w, commit_sha: candSha, status: "passed", completed_at: new Date().toISOString(), run_url: "https://github.com/acme/orders-service/actions"}))
      } : undefined
    };
    recomputeDemoReleaseReadiness(newRow);
    state.releases.unshift(newRow);
    broadcast({type: "release.planned", zone: "secure", data: {release_id: rid}});
    return json(201, {planned: true, release: newRow.release});
  }

  function updateDemoReleaseMilestone(rid, msId, body) {
    const row = state.releases.find(r => r.release.release_id === rid);
    if (!row) return json(404, {error: "release not found"});
    const ms = (row.release.test_schedule || []).find(m => m.milestone_id === msId);
    if (!ms) return json(404, {error: "milestone not found"});
    const hasMeta = body.owner_seat !== undefined || body.due_date !== undefined || Array.isArray(body.labels) || Boolean(String(body.add_comment || "").trim()) || Array.isArray(body.attachments) || Array.isArray(body.checklist);
    if (hasMeta) {
      if (body.owner_seat !== undefined) ms.owner_seat = String(body.owner_seat || "").trim();
      if (body.due_date !== undefined) ms.due_date = String(body.due_date || "").trim();
      if (Array.isArray(body.labels)) ms.labels = body.labels.map(s => String(s || "").trim()).filter(Boolean);
      if (String(body.add_comment || "").trim()) {
        ms.comments = Array.isArray(ms.comments) ? ms.comments : [];
        ms.comments.push({id: `cmt-${ms.comments.length + 1}`, author: "demo-manager", text: String(body.add_comment).trim(), created_at: new Date().toISOString()});
      }
      if (Array.isArray(body.attachments)) {
        ms.attachments = body.attachments.filter(a => a && a.url).map((a, idx) => ({
          id: String(a.id || `att-${idx + 1}`), title: String(a.title || a.url).trim(), url: String(a.url).trim(), added_by: a.added_by || "demo-manager"
        }));
      }
      if (Array.isArray(body.checklist)) {
        ms.checklist = body.checklist.filter(it => String(it?.label || "").trim()).map((it, idx) => ({
          id: String(it.id || `chk-${idx + 1}`),
          label: String(it.label).trim(),
          checked: Boolean(it.checked),
          checked_by: it.checked ? (it.checked_by || "demo-manager") : ""
        }));
        if (!ms.workflow && ms.checklist.some(it => it.checked) && (!ms.status || ms.status === "pending")) {
          ms.status = "running";
        }
      }
      if (!String(body.status || "").trim()) {
        broadcast({type: "release.test_updated", zone: "secure", data: {release_id: rid}});
        return json(200, {updated: true, release: row.release});
      }
    }
    const st = String(body.status || "passed").trim();
    if (st === "waived" && !body.waive_decision_id) {
      return json(403, {error: "waived milestone requires an approved milestone_waive decision"});
    }
    ms.status = st;
    if (body.artifact_uri) ms.artifact_uri = String(body.artifact_uri);
    if (body.waive_decision_id) ms.waive_decision_id = String(body.waive_decision_id);
    recomputeDemoReleaseReadiness(row);
    broadcast({type: "release.test_updated", zone: "secure", data: {release_id: rid}});
    return json(200, {updated: true, release: row.release});
  }

  function requestDemoReleaseDeploy(rid, body) {
    const row = state.releases.find(r => r.release.release_id === rid);
    if (!row) return json(404, {error: "release not found"});
    const cid = String(body.case_id || row.release.deployment?.deploy_case_id || "CASE-18").trim();
    const sha = String(body.candidate_sha || row.release.deployment?.candidate_sha || "").trim();
    if (!sha) return json(400, {error: "candidate_sha is required before requesting production deploy approval"});
    row.release.deployment.candidate_sha = sha;
    row.release.deployment.deploy_case_id = cid;
    row.deploy_approval_requested = true;
    const decId = "dec_deploy_" + rid;
    state.decisions = state.decisions.filter(d => d.decision_id !== decId);
    state.decisions.unshift({
      decision_id: decId,
      ref_id: rid,
      target_sha256: sha,
      case_id: cid,
      zone: "secure",
      kind: "deploy_approve",
      risk_tier: "high",
      blocking_case: false,
      headline: `릴리즈 ${rid} 운영(production) 배포 승인 요청`,
      blocking_impact: "승인 전까지 운영 배포 잠금 유지",
      tried_and_evidence: [`target_release: ${rid}`, `candidate_sha: ${sha}`],
      options: [
        {option_id: "approve_deploy", label: "(권장) 운영 배포 승인", expected_outcome: "배포 잠금 해제 (고정 후보 SHA 1회 유효)", risk: "운영 트래픽 반영"},
        {option_id: "reject_deploy", label: "배포 보류/거절", expected_outcome: "배포 차단 유지", risk: "출시 일정 연기"}
      ],
      approve_options: ["approve_deploy"],
      system_actions: ["defer", "abort_case"],
      recommendation: "approve_deploy",
      resolved: false
    });
    broadcast({type: "decision.requested", case_id: cid, zone: "secure", data: {decision_id: decId, kind: "deploy_approve"}});
    return json(200, {requested: true, release_id: rid, case_id: cid, decision_id: decId});
  }

  function requestDemoMilestoneWaive(rid, body) {
    const row = state.releases.find(r => r.release.release_id === rid);
    if (!row) return json(404, {error: "release not found"});
    const msId = String(body.milestone_id || "").trim();
    const cid = String(body.case_id || "CASE-18").trim();
    const reason = String(body.reason || "").trim();
    if (!msId || !cid || !reason) return json(400, {error: "milestone_id, case_id, and reason are required"});
    const decId = `dec_waive_${rid}_${msId}`;
    state.decisions = state.decisions.filter(d => d.decision_id !== decId);
    state.decisions.unshift({
      decision_id: decId,
      ref_id: `${rid}:${msId}`,
      case_id: cid,
      zone: "secure",
      kind: "milestone_waive",
      risk_tier: "high",
      blocking_case: false,
      headline: `릴리즈 ${rid} 테스트 관문 ${msId} 면제(waive) 승인 요청`,
      blocking_impact: "승인 전까지 waived 처리 및 배포 진행 불가",
      tried_and_evidence: [`target: ${rid}:${msId}`, `사유: ${reason}`],
      options: [
        {option_id: "approve_waive", label: "해당 마일스톤 1회 면제 승인", expected_outcome: "관문 예외 통과", risk: "미검증 경로 잔존 위험"},
        {option_id: "reject_waive", label: "면제 거절 (정식 테스트 수행 강제)", expected_outcome: "차단 유지", risk: "일정 지연"}
      ],
      approve_options: ["approve_waive"],
      system_actions: ["defer", "abort_case"],
      recommendation: "reject_waive",
      resolved: false
    });
    broadcast({type: "decision.requested", case_id: cid, zone: "secure", data: {decision_id: decId, kind: "milestone_waive"}});
    return json(200, {requested: true, release_id: rid, milestone_id: msId, case_id: cid, decision_id: decId});
  }

