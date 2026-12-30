  // CASE-NERV-1318: Case dependency graph, predecessor editor, release blocking paths & live sync (#1317 contract)
  const DEP_STREAM_EVENTS = new Set([
    "case.dependencies.updated",
    "case.dependencies.waiting",
    "case.dependencies.blocked",
    "case.dependencies.satisfied",
    "case.dependencies.resumed",
    "release.dependencies.updated",
    "stream.resync"
  ]);

  const DEP_SVG_NS = "http://www.w3.org/2000/svg";
  const DEP_ICONS = {
    satisfied: { vb: "0 0 512 512", d: "M256 512a256 256 0 1 1 0-512 256 256 0 1 1 0 512zm84.5-361l-119.4 164.2-69.1-69.1-33.9 33.9 88.9 88.9 19.8 19.9 16.5-22.7 135.9-186.9 14.1-19.4-38.8-28.3-14.1 19.4z" },
    pr_pending: { vb: "0 0 448 512", d: "M48 48l0 64 64 0 0-64-64 0zM0 0l160 0 0 160-56 0 0 72 184 0c30.9 0 56-25.1 56-56l0-16-56 0 0-160 160 0 0 160-56 0 0 16c0 57.4-46.6 104-104 104l-184 0 0 72 56 0 0 160-160 0 0-160 56 0 0-192-56 0 0-160zM112 464l0-64-64 0 0 64 64 0zM400 48l-64 0 0 64 64 0 0-64z" },
    running: { vb: "0 0 512 512", d: "M0 288L384-32 294.4 224 512 224 128 544 217.6 288 0 288z" },
    failed: { vb: "0 0 576 512", d: "M560 480L16 480 288-16 560 480zM260 356l0 56 56 0 0-56-56 0zm-4-196l12.8 160 38.4 0 12.8-160-64 0z" },
    held: { vb: "0 0 384 512", d: "M112 96l0 64 160 0 0-64c0-44.2-35.8-80-80-80s-80 35.8-80 80zM64 208l-16 0 0 256 288 0 0-256-16 0-256 0zm0-48l0-64C64 25.3 121.3-32 192-32S320 25.3 320 96l0 64 64 0 0 352-384 0 0-352 64 0z" },
    waiting: { vb: "0 0 512 512", d: "M464 256a208 208 0 1 1 -416 0 208 208 0 1 1 416 0zM0 256a256 256 0 1 0 512 0 256 256 0 1 0 -512 0zM232 120l0 148.8 10.7 7.1 96 64 20 13.3 26.6-39.9c-2.4-1.6-37.5-25-105.3-70.2l0-147.2-48 0 0 24z" },
    blocked: { vb: "0 0 512 512", d: "M385.1 419.1L92.9 126.9c-28.1 35.5-44.9 80.3-44.9 129.1 0 114.9 93.1 208 208 208 48.8 0 93.7-16.8 129.1-44.9zm33.9-33.9c28.1-35.5 44.9-80.3 44.9-129.1 0-114.9-93.1-208-208-208-48.8 0-93.7 16.8-129.1 44.9L419.1 385.1zM0 256a256 256 0 1 1 512 0 256 256 0 1 1 -512 0z" }
  };

  function depIsEn() {
    if (typeof lang === "string") return lang.toLowerCase().startsWith("en");
    if (typeof document !== "undefined") {
      return String(document.documentElement?.lang || "").toLowerCase().startsWith("en");
    }
    return false;
  }

  function depT(key, ko, en, vars) {
    const fb = depIsEn() ? en : ko;
    if (typeof t === "function") {
      const resolved = t(key, fb, vars);
      if (resolved && resolved !== key) return resolved;
    }
    let out = String(fb || "");
    if (vars && typeof vars === "object") {
      for (const [k, v] of Object.entries(vars)) {
        out = out.replaceAll("{" + k + "}", String(v ?? ""));
      }
    }
    return out;
  }

  function depIconSvg(state) {
    const key = DEP_ICONS[state] ? state : "waiting";
    const meta = DEP_ICONS[key];
    const svg = document.createElementNS(DEP_SVG_NS, "svg");
    svg.setAttribute("viewBox", meta.vb);
    svg.setAttribute("class", "fa-icon dep-state-icon");
    svg.setAttribute("aria-hidden", "true");
    svg.setAttribute("data-dep-icon", key);
    const p = document.createElementNS(DEP_SVG_NS, "path");
    p.setAttribute("fill", "currentColor");
    p.setAttribute("d", meta.d);
    svg.appendChild(p);
    return svg;
  }

  function depStateLabel(state) {
    const s = String(state || "").toLowerCase();
    const map = {
      satisfied: depT("dep.state.satisfied", "완료", "Satisfied"),
      completed: depT("dep.state.satisfied", "완료", "Completed"),
      pr_pending: depT("dep.state.pr_pending", "PR 병합 대기", "PR Merge Pending"),
      running: depT("dep.state.running", "실행 중", "Running"),
      failed: depT("dep.state.failed", "실패", "Failed"),
      held: depT("dep.state.held", "보류", "Held"),
      waiting: depT("dep.state.waiting", "선행 대기", "Waiting"),
      blocked: depT("dep.state.blocked", "차단됨", "Blocked")
    };
    return map[s] || depT("dep.state.waiting", "대기", "Waiting");
  }

  function depReasonLabel(code) {
    const c = String(code || "").toLowerCase();
    const map = {
      pr_pending: depT("dep.reason.pr_pending", "필수 PR 병합 대기", "Waiting for required PR merge"),
      pr_required: depT("dep.reason.pr_required", "필수 PR 미생성", "Required PR missing"),
      pr_unmerged: depT("dep.reason.pr_pending", "필수 PR 병합 대기", "Waiting for required PR merge"),
      merge_unknown: depT("dep.reason.merge_unknown", "PR 병합 상태 확인 불가", "Unable to verify PR merge"),
      incomplete: depT("dep.reason.incomplete", "선행 케이스 미완료", "Predecessor not yet verified"),
      stopped: depT("dep.reason.failed", "선행 케이스 중단·실패", "Predecessor stopped or failed"),
      case_running: depT("dep.reason.case_running", "케이스 실행 중에는 선행 조건을 변경할 수 없습니다.", "Cannot edit dependencies while case is running."),
      running: depT("dep.reason.running", "선행 케이스 실행 중", "Predecessor still running"),
      failed: depT("dep.reason.failed", "선행 케이스 실패", "Predecessor failed"),
      held: depT("dep.reason.held", "운영자 보류 상태", "Held by operator"),
      restricted: depT("dep.reason.restricted", "권한 밖 선행 조건 포함", "Includes restricted predecessor"),
      cycle: depT("dep.reason.cycle", "순환 의존 경로가 감지되어 저장할 수 없습니다.", "Circular dependency detected; cannot save."),
      revision_conflict: depT("dep.reason.revision_conflict", "다른 사용자가 먼저 변경했습니다. 최신 상태를 다시 불러온 뒤 검토하세요.", "Modified concurrently. Reload the latest graph and review."),
      confirmation_required: depT("dep.reason.confirmation_required", "저장 전 영향 미리보기를 다시 확인해 주세요.", "Please run impact preview again before committing."),
      forbidden: depT("dep.reason.forbidden", "선행 조건을 편집할 권한이 없습니다.", "You do not have permission to edit dependencies."),
      unauthorized: depT("dep.reason.unauthorized", "인증이 만료되었습니다. 다시 로그인해 주세요.", "Authentication required. Please sign in again."),
      not_found: depT("dep.reason.not_found", "이 서버에서 의존관계 API를 지원하지 않거나 접근할 수 없습니다.", "Dependency API is unavailable on this server or inaccessible."),
      self_reference: depT("dep.reason.self_reference", "자기 자신을 선행 케이스로 지정할 수 없습니다.", "A case cannot depend on itself."),
      duplicate_dependency: depT("dep.reason.duplicate_dependency", "이미 등록된 선행 케이스입니다.", "Dependency is already registered."),
      invalid_request: depT("dep.reason.invalid_request", "유효하지 않은 의존관계 요청입니다.", "Invalid dependency request.")
    };
    return map[c] || c || depT("dep.reason.unknown", "선행 조건 미충족", "Predecessor unmet");
  }

  function depRelationLabel(relation, depth) {
    const d = Number(depth || 0);
    if (relation === "current" || d === 0) return depT("dep.rel.current", "현재 케이스", "Current");
    const isDirect = d === 1;
    if (relation === "predecessor") {
      return isDirect
        ? depT("dep.rel.predDirect", "직접 선행", "Direct Predecessor")
        : depT("dep.rel.predIndirect", "간접 선행 (거리 {d})", "Indirect Predecessor (d={d})", { d });
    }
    return isDirect
      ? depT("dep.rel.succDirect", "직접 후속", "Direct Successor")
      : depT("dep.rel.succIndirect", "간접 후속 (거리 {d})", "Indirect Successor (d={d})", { d });
  }

  function depCurrentScope() {
    const z = typeof zone === "string" && zone ? zone : "secure";
    const ws = typeof workspaceID === "string" ? workspaceID : "";
    return { zone: z, workspaceId: ws, key: z + "|" + ws };
  }

  async function depApiFetch(url, options) {
    const opts = options || {};
    const scope = opts.scope || depCurrentScope();
    const headers = Object.assign({ Accept: "application/json" }, opts.headers || {});
    if (scope.workspaceId) headers["X-Nerv-Workspace"] = scope.workspaceId;
    if (!headers.Authorization && typeof token === "string" && token) {
      headers.Authorization = "Bearer " + token;
    }
    if (opts.body && !headers["Content-Type"]) headers["Content-Type"] = "application/json";
    if (typeof opts.fetcher === "function") {
      return opts.fetcher(url, Object.assign({}, opts, { headers }));
    }
    const resp = await fetch(url, {
      method: opts.method || "GET",
      headers,
      body: opts.body,
      credentials: "same-origin"
    });
    let payload = null;
    try { payload = await resp.json(); } catch {}
    if (!resp.ok) {
      const err = new Error(payload?.error || payload?.message || ("HTTP " + resp.status));
      err.status = resp.status;
      err.payload = payload || {};
      err.reason_code = payload?.reason_code || payload?.code || (resp.status === 404 ? "not_found" : resp.status === 403 ? "forbidden" : resp.status === 401 ? "unauthorized" : "");
      throw err;
    }
    return payload || {};
  }

  function depDeriveNodeState(n, prs) {
    if (n.dependency_state) return String(n.dependency_state).toLowerCase();
    if (n.satisfied === true) return "satisfied";
    const r = String(n.reason || "").toLowerCase();
    const st = String(n.state || "").toLowerCase();
    if (r === "held" || st === "blocked_on_decision") return "held";
    if (r === "stopped" || r === "unavailable" || st === "failed" || st === "closed") return "failed";
    if (r === "pr_required" || r === "pr_unmerged" || r === "merge_unknown" || (prs.length > 0 && prs.some(p => !p.merged))) return "pr_pending";
    if (st === "cell_running" || st === "investigating" || st === "executing" || st === "running") return "running";
    if (st === "verified" || st === "completed") return "satisfied";
    return "waiting";
  }

  function depNormalizeGraph(raw, mode, rootId) {
    if (!raw || typeof raw !== "object") return raw;
    const rawNodes = Array.isArray(raw.nodes) ? raw.nodes : [];
    const rawEdges = Array.isArray(raw.edges) ? raw.edges : [];
    const revAdj = new Map();
    const fwdAdj = new Map();
    for (const e of rawEdges) {
      if (!e || !e.from || !e.to) continue;
      if (!fwdAdj.has(e.from)) fwdAdj.set(e.from, []);
      fwdAdj.get(e.from).push(e.to);
      if (!revAdj.has(e.to)) revAdj.set(e.to, []);
      revAdj.get(e.to).push(e.from);
    }
    const predDepth = new Map();
    const succDepth = new Map();
    if (mode === "case" && rootId) {
      const q1 = [[rootId, 0]];
      const seen1 = new Set([rootId]);
      while (q1.length) {
        const [cur, d] = q1.shift();
        for (const prev of revAdj.get(cur) || []) {
          if (!seen1.has(prev)) { seen1.add(prev); predDepth.set(prev, d + 1); q1.push([prev, d + 1]); }
        }
      }
      const q2 = [[rootId, 0]];
      const seen2 = new Set([rootId]);
      while (q2.length) {
        const [cur, d] = q2.shift();
        for (const nxt of fwdAdj.get(cur) || []) {
          if (!seen2.has(nxt)) { seen2.add(nxt); succDepth.set(nxt, d + 1); q2.push([nxt, d + 1]); }
        }
      }
    }
    const nodes = rawNodes.map(n => {
      const cid = n.case_id || n.id || "";
      const prs = Array.isArray(n.pull_requests) ? n.pull_requests : (Array.isArray(n.prs) ? n.prs : []);
      let relation = n.relation || "";
      let depth = n.depth;
      if (!relation && mode === "case" && rootId) {
        if (cid === rootId) { relation = "current"; depth = 0; }
        else if (predDepth.has(cid)) { relation = "predecessor"; depth = predDepth.get(cid); }
        else if (succDepth.has(cid)) { relation = "successor"; depth = succDepth.get(cid); }
        else { relation = "predecessor"; depth = 1; }
      }
      const depState = depDeriveNodeState(n, prs);
      return Object.assign({}, n, {
        case_id: cid,
        pull_requests: prs,
        dependency_state: depState,
        relation,
        depth: depth ?? 0
      });
    });
    const byId = new Map(nodes.map(n => [n.case_id, n]));
    const edges = rawEdges.map(e => {
      const fromNode = byId.get(e.from);
      const sat = e.satisfied !== undefined ? Boolean(e.satisfied) : Boolean(fromNode && (fromNode.satisfied === true || fromNode.dependency_state === "satisfied"));
      return Object.assign({}, e, { satisfied: sat });
    });
    const blockingPaths = (Array.isArray(raw.blocking_paths) ? raw.blocking_paths : []).map(bp =>
      Object.assign({}, bp, { reason_code: bp.reason_code || bp.reason || "" })
    );
    const blockers = Array.isArray(raw.blockers) ? raw.blockers : (
      raw.waiting
        ? nodes.filter(n => n.relation === "predecessor" && n.depth === 1 && n.dependency_state !== "satisfied").map(n => ({
            case_id: n.case_id,
            reason_code: n.reason || n.dependency_state
          }))
        : []
    );
    const canEdit = raw.can_edit !== undefined ? Boolean(raw.can_edit) : (typeof canOperate !== "undefined" ? Boolean(canOperate) : true);
    const blocked = raw.blocked !== undefined ? Boolean(raw.blocked) : blockingPaths.length > 0;
    return Object.assign({}, raw, {
      nodes,
      edges,
      blocking_paths: blockingPaths,
      blockers,
      can_edit: canEdit,
      blocked
    });
  }

  function depNavigateCase(caseId, e) {
    if (!caseId) return;
    const target = "/work/cases/" + encodeURIComponent(caseId);
    if (e && (e.ctrlKey || e.metaKey || e.shiftKey || e.altKey)) return;
    if (e) e.preventDefault();
    if (typeof go === "function") go(target);
    else if (typeof location !== "undefined") location.href = target;
  }

  function depComputeDegrees(nodes, edges) {
    const inDeg = new Map();
    const outDeg = new Map();
    for (const n of nodes || []) {
      inDeg.set(n.case_id, 0);
      outDeg.set(n.case_id, 0);
    }
    for (const e of edges || []) {
      if (outDeg.has(e.from)) outDeg.set(e.from, outDeg.get(e.from) + 1);
      if (inDeg.has(e.to)) inDeg.set(e.to, inDeg.get(e.to) + 1);
    }
    return { inDeg, outDeg };
  }

  function depRenderGraphSvg(container, nodes, edges, opts) {
    const o = opts || {};
    const wrap = document.createElement("div");
    wrap.className = "dep-graph-wrap";
    wrap.setAttribute("role", "region");
    wrap.setAttribute("aria-label", depT("dep.graph.aria", "케이스 의존관계 방향 그래프", "Case dependency directed graph"));

    if (!nodes || !nodes.length) {
      const empty = document.createElement("p");
      empty.className = "dep-empty";
      empty.textContent = depT("dep.graph.empty", "표시할 의존관계 노드가 없습니다.", "No dependency nodes to display.");
      wrap.appendChild(empty);
      container.appendChild(wrap);
      return;
    }

    const { inDeg, outDeg } = depComputeDegrees(nodes, edges);
    const colMap = new Map();
    for (const n of nodes) {
      let col = 0;
      if (o.mode === "release") {
        col = n.in_release === false ? -1 : Number(n.depth || 0);
      } else {
        const d = Math.max(0, Number(n.depth || 0));
        if (n.relation === "predecessor") col = -Math.max(1, d);
        else if (n.relation === "successor") col = Math.max(1, d);
        else col = 0;
      }
      if (!colMap.has(col)) colMap.set(col, []);
      colMap.get(col).push(n);
    }
    const sortedCols = Array.from(colMap.keys()).sort((a, b) => a - b);

    const nodeW = 248;
    const nodeH = 98;
    const colGap = 64;
    const rowGap = 22;
    const padX = 20;
    const padY = 20;

    let maxRows = 1;
    for (const list of colMap.values()) maxRows = Math.max(maxRows, list.length);
    const totalW = Math.max(480, padX * 2 + sortedCols.length * nodeW + Math.max(0, sortedCols.length - 1) * colGap);
    const totalH = Math.max(140, padY * 2 + maxRows * nodeH + Math.max(0, maxRows - 1) * rowGap);

    const pos = new Map();
    sortedCols.forEach((colKey, ci) => {
      const list = colMap.get(colKey);
      const colH = list.length * nodeH + Math.max(0, list.length - 1) * rowGap;
      const startY = Math.round((totalH - colH) / 2);
      const x = padX + ci * (nodeW + colGap);
      list.forEach((n, ri) => {
        const y = startY + ri * (nodeH + rowGap);
        pos.set(n.case_id, { x, y, cx: x + nodeW / 2, cy: y + nodeH / 2, node: n });
      });
    });

    const stage = document.createElement("div");
    stage.className = "dep-graph-stage";
    stage.style.width = totalW + "px";
    stage.style.height = totalH + "px";

    const svg = document.createElementNS(DEP_SVG_NS, "svg");
    svg.setAttribute("class", "dep-graph-edges");
    svg.setAttribute("width", String(totalW));
    svg.setAttribute("height", String(totalH));
    svg.setAttribute("viewBox", `0 0 ${totalW} ${totalH}`);
    svg.setAttribute("aria-hidden", "true");

    const defs = document.createElementNS(DEP_SVG_NS, "defs");
    for (const [id, cls] of [["dep-arrow-ok", "is-satisfied"], ["dep-arrow-wait", "is-pending"]]) {
      const marker = document.createElementNS(DEP_SVG_NS, "marker");
      marker.setAttribute("id", id);
      marker.setAttribute("viewBox", "0 0 10 10");
      marker.setAttribute("refX", "9");
      marker.setAttribute("refY", "5");
      marker.setAttribute("markerWidth", "6");
      marker.setAttribute("markerHeight", "6");
      marker.setAttribute("orient", "auto");
      const poly = document.createElementNS(DEP_SVG_NS, "path");
      poly.setAttribute("d", "M 0 1 L 10 5 L 0 9 z");
      poly.setAttribute("class", "dep-arrow-head " + cls);
      marker.appendChild(poly);
      defs.appendChild(marker);
    }
    svg.appendChild(defs);

    const blockingEdgeSet = o.blockingEdgeSet || new Set();
    for (const e of edges || []) {
      const a = pos.get(e.from);
      const b = pos.get(e.to);
      if (!a || !b) continue;
      const x1 = a.x + nodeW;
      const y1 = a.cy;
      const x2 = b.x;
      const y2 = b.cy;
      const dx = Math.max(24, Math.abs(x2 - x1) * 0.45);
      const path = document.createElementNS(DEP_SVG_NS, "path");
      path.setAttribute("d", `M ${x1} ${y1} C ${x1 + dx} ${y1}, ${x2 - dx} ${y2}, ${x2} ${y2}`);
      const isBlocking = blockingEdgeSet.has(e.from + "->" + e.to);
      path.setAttribute("class", "dep-edge-line " + (e.satisfied ? "is-satisfied" : "is-pending") + (isBlocking ? " is-blocking" : ""));
      path.setAttribute("marker-end", e.satisfied ? "url(#dep-arrow-ok)" : "url(#dep-arrow-wait)");
      path.setAttribute("data-edge", e.from + "->" + e.to);
      svg.appendChild(path);
    }
    stage.appendChild(svg);

    for (const n of nodes) {
      const p = pos.get(n.case_id);
      if (!p) continue;
      const card = document.createElement("div");
      const dState = String(n.dependency_state || n.state || "waiting").toLowerCase();
      card.className = "dep-node" + (n.relation === "current" ? " is-current" : "") + (n.in_release === false ? " is-external" : "");
      card.dataset.caseId = n.case_id;
      card.dataset.depState = dState;
      card.dataset.relation = n.relation || "";
      card.dataset.depth = String(n.depth ?? 0);
      card.style.left = p.x + "px";
      card.style.top = p.y + "px";
      card.style.width = nodeW + "px";
      card.style.minHeight = nodeH + "px";

      const head = document.createElement("div");
      head.className = "dep-node-head";
      const linkEl = document.createElement("a");
      linkEl.className = "dep-node-id";
      linkEl.href = "/work/cases/" + encodeURIComponent(n.case_id);
      linkEl.textContent = n.case_id;
      linkEl.onclick = ev => depNavigateCase(n.case_id, ev);
      head.appendChild(linkEl);

      const stBadge = document.createElement("span");
      stBadge.className = "dep-state-pill";
      stBadge.dataset.depState = dState;
      stBadge.appendChild(depIconSvg(dState));
      const stTxt = document.createElement("span");
      stTxt.textContent = depStateLabel(dState);
      stBadge.appendChild(stTxt);
      head.appendChild(stBadge);
      card.appendChild(head);

      const titleEl = document.createElement("div");
      titleEl.className = "dep-node-title";
      titleEl.textContent = n.title || n.case_id;
      titleEl.title = n.title || n.case_id;
      card.appendChild(titleEl);

      const meta = document.createElement("div");
      meta.className = "dep-node-meta";
      if (o.mode === "release" && n.in_release === false) {
        const ext = document.createElement("span");
        ext.className = "dep-meta-chip is-external";
        ext.textContent = depT("dep.release.outOfScope", "범위 밖 선행", "Out-of-scope pred");
        meta.appendChild(ext);
      } else if (n.relation) {
        const rel = document.createElement("span");
        rel.className = "dep-meta-chip";
        rel.textContent = depRelationLabel(n.relation, n.depth);
        meta.appendChild(rel);
      }
      if ((outDeg.get(n.case_id) || 0) > 1) {
        const br = document.createElement("span");
        br.className = "dep-meta-chip is-topo";
        br.textContent = depT("dep.topo.branch", "분기", "Branch");
        meta.appendChild(br);
      }
      if ((inDeg.get(n.case_id) || 0) > 1) {
        const jn = document.createElement("span");
        jn.className = "dep-meta-chip is-topo";
        jn.textContent = depT("dep.topo.join", "합류", "Join");
        meta.appendChild(jn);
      }
      for (const pr of Array.isArray(n.pull_requests) ? n.pull_requests : []) {
        if (!pr || !pr.url) continue;
        const a = document.createElement("a");
        a.className = "dep-pr-link" + (pr.merged ? " is-merged" : "");
        a.href = pr.url;
        a.target = "_blank";
        a.rel = "noopener noreferrer";
        a.textContent = "PR #" + pr.number + (pr.merged ? " ✓" : "");
        a.title = (pr.target_branch ? pr.target_branch + " · " : "") + (pr.merged ? depT("dep.pr.merged", "병합됨", "Merged") : depT("dep.pr.open", "병합 대기", "Unmerged"));
        meta.appendChild(a);
      }
      card.appendChild(meta);
      stage.appendChild(card);
    }

    wrap.appendChild(stage);
    container.appendChild(wrap);
  }

  function depRenderListView(container, nodes, edges) {
    const list = document.createElement("div");
    list.className = "dep-list";
    list.setAttribute("role", "list");
    list.setAttribute("aria-label", depT("dep.list.aria", "의존관계 목록", "Dependency list"));

    const { inDeg, outDeg } = depComputeDegrees(nodes, edges);
    const order = { predecessor: 0, current: 1, successor: 2 };
    const sorted = (nodes || []).slice().sort((a, b) => {
      const oa = order[a.relation] ?? 1;
      const ob = order[b.relation] ?? 1;
      if (oa !== ob) return oa - ob;
      return Number(a.depth || 0) - Number(b.depth || 0);
    });

    for (const n of sorted) {
      const item = document.createElement("div");
      item.className = "dep-list-row" + (n.relation === "current" ? " is-current" : "");
      item.setAttribute("role", "listitem");
      item.dataset.caseId = n.case_id;

      const dState = String(n.dependency_state || n.state || "waiting").toLowerCase();
      const left = document.createElement("div");
      left.className = "dep-list-main";

      const relTag = document.createElement("span");
      relTag.className = "dep-meta-chip";
      relTag.textContent = depRelationLabel(n.relation, n.depth);
      left.appendChild(relTag);

      const idLink = document.createElement("a");
      idLink.className = "dep-node-id";
      idLink.href = "/work/cases/" + encodeURIComponent(n.case_id);
      idLink.textContent = n.case_id;
      idLink.onclick = ev => depNavigateCase(n.case_id, ev);
      left.appendChild(idLink);

      const titleSpan = document.createElement("span");
      titleSpan.className = "dep-list-title";
      titleSpan.textContent = n.title || "";
      left.appendChild(titleSpan);

      if ((outDeg.get(n.case_id) || 0) > 1) {
        const b = document.createElement("span");
        b.className = "dep-meta-chip is-topo";
        b.textContent = depT("dep.topo.branch", "분기", "Branch");
        left.appendChild(b);
      }
      if ((inDeg.get(n.case_id) || 0) > 1) {
        const j = document.createElement("span");
        j.className = "dep-meta-chip is-topo";
        j.textContent = depT("dep.topo.join", "합류", "Join");
        left.appendChild(j);
      }
      item.appendChild(left);

      const right = document.createElement("div");
      right.className = "dep-list-right";
      const st = document.createElement("span");
      st.className = "dep-state-pill";
      st.dataset.depState = dState;
      st.appendChild(depIconSvg(dState));
      const stTxt = document.createElement("span");
      stTxt.textContent = depStateLabel(dState);
      st.appendChild(stTxt);
      right.appendChild(st);

      for (const pr of Array.isArray(n.pull_requests) ? n.pull_requests : []) {
        if (!pr || !pr.url) continue;
        const a = document.createElement("a");
        a.className = "dep-pr-link" + (pr.merged ? " is-merged" : "");
        a.href = pr.url;
        a.target = "_blank";
        a.rel = "noopener noreferrer";
        a.textContent = "PR #" + pr.number + (pr.merged ? " ✓" : "");
        right.appendChild(a);
      }
      item.appendChild(right);
      list.appendChild(item);
    }
    container.appendChild(list);
  }

  // Active mounted views registry for WebSocket live sync & scope isolation
  const depMountedViews = new Map();
  let depScopeEpoch = 0;

  function mountCaseDependencies(container, caseId, opts) {
    if (!container || !caseId) return null;
    const o = opts || {};
    const cid = String(caseId).trim();
    const viewKey = "case:" + cid;
    let localReqSeq = 0;
    let state = {
      scope: o.scope || depCurrentScope(),
      graph: null,
      loading: true,
      error: null,
      viewMode: "both", // "graph" | "list" | "both"
      stagedAdd: new Set(),
      stagedRemove: new Set(),
      searchQuery: "",
      candidates: [],
      searchLoading: false,
      preview: null,
      editorError: null,
      editorErrorCode: "",
      cyclePath: null,
      busy: false
    };

    const panel = document.createElement("section");
    panel.className = "dep-panel";
    panel.dataset.depCaseId = cid;
    panel.setAttribute("aria-label", depT("dep.panel.aria", "케이스 의존관계 및 선행 조건", "Case dependencies and predecessors"));
    container.innerHTML = "";
    container.appendChild(panel);

    function currentDirectPreds() {
      if (state.graph && Array.isArray(state.graph.prerequisite_cases)) {
        return state.graph.prerequisite_cases.slice();
      }
      if (!state.graph || !Array.isArray(state.graph.edges)) return [];
      return state.graph.edges.filter(e => e.to === cid).map(e => e.from);
    }

    function nextPrerequisiteCases() {
      const set = new Set(currentDirectPreds());
      for (const r of state.stagedRemove) set.delete(r);
      for (const a of state.stagedAdd) set.add(a);
      return Array.from(set);
    }

    function depScopeQuery(scope) {
      let q = `zone=${encodeURIComponent(scope.zone)}`;
      if (scope.workspaceId) q += `&workspace_id=${encodeURIComponent(scope.workspaceId)}`;
      return q;
    }

    function clearPreview() {
      state.preview = null;
      state.editorError = null;
      state.editorErrorCode = "";
      state.cyclePath = null;
    }

    async function loadGraph() {
      const reqId = ++localReqSeq;
      const scopeEpoch = depScopeEpoch;
      const scope = o.scope || depCurrentScope();
      state.scope = scope;
      state.loading = true;
      state.error = null;
      render();
      try {
        const url = `/api/cases/${encodeURIComponent(cid)}/dependencies?${depScopeQuery(scope)}`;
        const data = await depApiFetch(url, { scope, fetcher: o.fetcher });
        if (reqId !== localReqSeq || scopeEpoch !== depScopeEpoch || state.scope.key !== (o.scope || depCurrentScope()).key) return;
        state.graph = depNormalizeGraph(data, "case", cid);
        state.loading = false;
        state.error = null;
        render();
      } catch (err) {
        if (reqId !== localReqSeq || scopeEpoch !== depScopeEpoch) return;
        state.loading = false;
        state.graph = null;
        state.error = {
          status: err.status || 0,
          code: err.reason_code || "",
          message: depReasonLabel(err.reason_code || (err.status === 404 ? "not_found" : ""))
        };
        render();
      }
    }

    async function runSearch(q) {
      state.searchQuery = q;
      state.searchLoading = true;
      renderEditorOnly();
      const scope = state.scope;
      try {
        const needle = String(q || "").trim().toLowerCase();
        const url = `/api/cases?${depScopeQuery(scope)}${needle ? `&q=${encodeURIComponent(needle)}` : ""}&limit=20`;
        const data = await depApiFetch(url, { scope, fetcher: o.fetcher });
        const raw = Array.isArray(data?.items) ? data.items
          : (Array.isArray(data?.cases) ? data.cases
          : (data?.cases && typeof data.cases === "object" ? Object.values(data.cases)
          : (Array.isArray(data) ? data : [])));
        state.candidates = raw
          .map(c => ({
            case_id: c.case_id || c.id || "",
            title: c.title || c.goal || "",
            state: c.state || "",
            selectable: c.selectable !== false
          }))
          .filter(c => c.case_id && c.case_id !== cid && (!needle || c.case_id.toLowerCase().includes(needle) || c.title.toLowerCase().includes(needle)));
      } catch (err) {
        state.candidates = [];
        state.editorError = depReasonLabel(err.reason_code);
        state.editorErrorCode = err.reason_code || "";
      } finally {
        state.searchLoading = false;
        renderEditorOnly();
      }
    }

    async function runPreview() {
      if (!state.graph || state.busy) return;
      state.busy = true;
      state.editorError = null;
      state.editorErrorCode = "";
      state.cyclePath = null;
      render();
      try {
        const url = `/api/cases/${encodeURIComponent(cid)}/dependencies?${depScopeQuery(state.scope)}`;
        const res = await depApiFetch(url, {
          method: "POST",
          scope: state.scope,
          fetcher: o.fetcher,
          body: JSON.stringify({
            prerequisite_cases: nextPrerequisiteCases(),
            expected_revision: state.graph.revision || "",
            add: Array.from(state.stagedAdd),
            remove: Array.from(state.stagedRemove),
            preview: true
          })
        });
        state.preview = res;
      } catch (err) {
        handleEditError(err);
      } finally {
        state.busy = false;
        render();
      }
    }

    async function runCommit() {
      if (!state.graph || !state.preview || state.busy) return;
      state.busy = true;
      state.editorError = null;
      state.editorErrorCode = "";
      state.cyclePath = null;
      render();
      try {
        const url = `/api/cases/${encodeURIComponent(cid)}/dependencies?${depScopeQuery(state.scope)}`;
        const payload = {
          prerequisite_cases: nextPrerequisiteCases(),
          expected_revision: state.graph.revision || "",
          add: Array.from(state.stagedAdd),
          remove: Array.from(state.stagedRemove),
          preview: false
        };
        if (state.preview.confirmation) payload.confirmation = state.preview.confirmation;
        const updated = await depApiFetch(url, {
          method: "POST",
          scope: state.scope,
          fetcher: o.fetcher,
          body: JSON.stringify(payload)
        });
        state.graph = depNormalizeGraph(updated, "case", cid);
        state.stagedAdd.clear();
        state.stagedRemove.clear();
        state.preview = null;
      } catch (err) {
        handleEditError(err);
      } finally {
        state.busy = false;
        render();
      }
    }

    function handleEditError(err) {
      const code = String(err?.reason_code || err?.payload?.reason_code || err?.payload?.code || "");
      state.editorErrorCode = code;
      if (err?.status === 422 || (err?.status === 400 && code === "cycle") || code === "cycle") {
        state.editorError = depReasonLabel("cycle");
        state.cyclePath = Array.isArray(err?.payload?.cycle) ? err.payload.cycle : null;
        state.preview = null;
      } else if (err?.status === 409 && code === "revision_conflict") {
        state.editorError = depReasonLabel("revision_conflict");
        state.preview = null;
      } else if (err?.status === 409 && code === "confirmation_required") {
        state.editorError = depReasonLabel("confirmation_required");
        state.preview = null;
      } else if (err?.status === 403 || code === "forbidden") {
        state.editorError = depReasonLabel("forbidden");
        if (state.graph) state.graph.can_edit = false;
        state.preview = null;
      } else if (err?.status === 401 || code === "unauthorized") {
        state.editorError = depReasonLabel("unauthorized");
        state.preview = null;
      } else if (err?.status === 404 || code === "not_found") {
        state.editorError = depReasonLabel("not_found");
        state.preview = null;
      } else {
        state.editorError = depReasonLabel(code) || String(err?.message || "Error");
      }
    }

    function renderEditorOnly() {
      const slot = panel.querySelector(".dep-candidates-list");
      if (!slot) return;
      slot.innerHTML = "";
      if (state.searchLoading) {
        const p = document.createElement("p");
        p.className = "dep-muted";
        p.textContent = depT("dep.search.loading", "후보 검색 중…", "Searching candidates…");
        slot.appendChild(p);
        return;
      }
      const directSet = new Set(currentDirectPreds());
      for (const item of state.candidates) {
        const row = document.createElement("div");
        row.className = "dep-cand-row";
        const info = document.createElement("div");
        info.className = "dep-cand-info";
        const idEl = document.createElement("code");
        idEl.textContent = item.case_id;
        info.appendChild(idEl);
        const titleEl = document.createElement("span");
        titleEl.textContent = item.title || "";
        info.appendChild(titleEl);
        row.appendChild(info);

        const btn = document.createElement("button");
        btn.type = "button";
        btn.className = "dep-btn dep-btn-sm";
        const already = directSet.has(item.case_id) && !state.stagedRemove.has(item.case_id);
        const staged = state.stagedAdd.has(item.case_id);
        if (item.selectable === false) {
          btn.disabled = true;
          btn.textContent = depReasonLabel(item.reason_code);
        } else if (already || staged) {
          btn.disabled = true;
          btn.textContent = depT("dep.edit.added", "선택됨", "Added");
        } else {
          btn.textContent = depT("dep.edit.add", "+ 선행 추가", "+ Add");
          btn.onclick = () => {
            state.stagedRemove.delete(item.case_id);
            state.stagedAdd.add(item.case_id);
            clearPreview();
            render();
          };
        }
        row.appendChild(btn);
        slot.appendChild(row);
      }
    }

    function render() {
      panel.innerHTML = "";
      const head = document.createElement("div");
      head.className = "dep-panel-head";

      const titleWrap = document.createElement("div");
      titleWrap.className = "dep-panel-title-wrap";
      const eyebrow = document.createElement("span");
      eyebrow.className = "eyebrow";
      eyebrow.textContent = "DEPENDENCY GRAPH";
      titleWrap.appendChild(eyebrow);
      const h3 = document.createElement("h3");
      h3.textContent = depT("dep.panel.title", "의존관계 및 선행 조건", "Dependencies & Predecessors");
      titleWrap.appendChild(h3);
      head.appendChild(titleWrap);

      const controls = document.createElement("div");
      controls.className = "dep-view-controls";
      for (const [mode, label] of [
        ["both", depT("dep.view.both", "그래프+목록", "Graph + List")],
        ["graph", depT("dep.view.graph", "그래프", "Graph")],
        ["list", depT("dep.view.list", "목록", "List")]
      ]) {
        const b = document.createElement("button");
        b.type = "button";
        b.className = "dep-btn dep-btn-sm" + (state.viewMode === mode ? " is-active" : "");
        b.textContent = label;
        b.setAttribute("aria-pressed", String(state.viewMode === mode));
        b.onclick = () => { state.viewMode = mode; render(); };
        controls.appendChild(b);
      }
      head.appendChild(controls);
      panel.appendChild(head);

      if (state.loading && !state.graph) {
        const load = document.createElement("p");
        load.className = "dep-muted";
        load.textContent = depT("dep.loading", "의존관계 그래프를 불러오는 중…", "Loading dependency graph…");
        panel.appendChild(load);
        return;
      }

      if (state.error) {
        const errBox = document.createElement("div");
        errBox.className = "dep-alert is-error";
        errBox.setAttribute("role", "alert");
        errBox.dataset.errorCode = state.error.code || String(state.error.status || "");
        errBox.textContent = state.error.message;
        panel.appendChild(errBox);
        return;
      }

      const g = state.graph;
      if (!g) return;

      // Server-verdict summary banner
      const summary = document.createElement("div");
      summary.className = "dep-summary-bar" + (g.waiting ? " is-waiting" : " is-ready");
      const statusPill = document.createElement("span");
      statusPill.className = "dep-state-pill";
      const sumState = g.waiting ? "waiting" : "satisfied";
      statusPill.dataset.depState = sumState;
      statusPill.appendChild(depIconSvg(sumState));
      const stLabel = document.createElement("span");
      if (g.waiting) {
        const remCount = g.remaining !== undefined ? g.remaining : g.remaining_count;
        stLabel.textContent = remCount === null || remCount === undefined
          ? depT("dep.summary.waitingRestricted", "선행 대기 중 (제한된 조건 포함)", "Waiting (restricted conditions)")
          : depT("dep.summary.waitingCount", "선행 대기 중 · 남은 조건 {n}건", "Waiting · {n} remaining", { n: remCount });
      } else {
        stLabel.textContent = depT("dep.summary.ready", "선행 조건 충족", "All predecessors satisfied");
      }
      statusPill.appendChild(stLabel);
      summary.appendChild(statusPill);

      const autoBadge = document.createElement("span");
      autoBadge.className = "dep-auto-badge" + (g.auto_resume ? " is-auto" : " is-manual");
      autoBadge.dataset.autoResume = String(Boolean(g.auto_resume));
      autoBadge.textContent = g.auto_resume
        ? depT("dep.autoResume.on", "충족 시 자동 재개", "Auto-resume enabled")
        : depT("dep.autoResume.off", "자동 재개 비활성 (보류/승인 필요)", "Auto-resume off (manual/held)");
      summary.appendChild(autoBadge);

      const affectedList = Array.isArray(g.affected_cases) ? g.affected_cases : (Array.isArray(g.affected_successors) ? g.affected_successors : []);
      if (affectedList.length) {
        const aff = document.createElement("span");
        aff.className = "dep-meta-chip";
        aff.textContent = depT("dep.summary.successors", "영향받는 후속 {n}건", "{n} affected successors", { n: affectedList.length });
        summary.appendChild(aff);
      }
      panel.appendChild(summary);

      // Blockers detail
      if (Array.isArray(g.blockers) && g.blockers.length) {
        const blBox = document.createElement("div");
        blBox.className = "dep-blockers";
        for (const bl of g.blockers) {
          const chip = document.createElement("span");
          chip.className = "dep-blocker-chip";
          chip.dataset.reasonCode = bl.reason_code || "";
          if (bl.reason_code === "restricted" || !bl.case_id) {
            chip.textContent = depReasonLabel("restricted");
          } else {
            chip.textContent = bl.case_id + " · " + depReasonLabel(bl.reason_code);
          }
          blBox.appendChild(chip);
        }
        panel.appendChild(blBox);
      }

      if (state.viewMode === "both" || state.viewMode === "graph") {
        depRenderGraphSvg(panel, g.nodes, g.edges, { mode: "case" });
      }
      if (state.viewMode === "both" || state.viewMode === "list") {
        depRenderListView(panel, g.nodes, g.edges);
      }

      // Predecessor editor (only when server grants can_edit)
      if (g.can_edit) {
        const editor = document.createElement("div");
        editor.className = "dep-editor";
        const edHead = document.createElement("div");
        edHead.className = "dep-editor-head";
        const edTitle = document.createElement("strong");
        edTitle.textContent = depT("dep.edit.title", "선행 조건 편집", "Edit Predecessors");
        edHead.appendChild(edTitle);
        editor.appendChild(edHead);

        // Current direct predecessors with remove toggle
        const directList = document.createElement("div");
        directList.className = "dep-direct-list";
        const directs = currentDirectPreds();
        for (const pid of directs) {
          const isRem = state.stagedRemove.has(pid);
          const pill = document.createElement("span");
          pill.className = "dep-edit-pill" + (isRem ? " is-removed" : "");
          pill.textContent = pid;
          const rb = document.createElement("button");
          rb.type = "button";
          rb.className = "dep-pill-x";
          rb.setAttribute("aria-label", isRem ? depT("dep.edit.undoRemove", "{id} 제거 취소", "Undo remove {id}", { id: pid }) : depT("dep.edit.remove", "{id} 제거", "Remove {id}", { id: pid }));
          rb.textContent = isRem ? "↺" : "×";
          rb.onclick = () => {
            if (isRem) state.stagedRemove.delete(pid);
            else state.stagedRemove.add(pid);
            clearPreview();
            render();
          };
          pill.appendChild(rb);
          directList.appendChild(pill);
        }
        for (const aid of state.stagedAdd) {
          const pill = document.createElement("span");
          pill.className = "dep-edit-pill is-added";
          pill.textContent = "+ " + aid;
          const rb = document.createElement("button");
          rb.type = "button";
          rb.className = "dep-pill-x";
          rb.setAttribute("aria-label", depT("dep.edit.undoAdd", "{id} 추가 취소", "Cancel add {id}", { id: aid }));
          rb.textContent = "×";
          rb.onclick = () => {
            state.stagedAdd.delete(aid);
            clearPreview();
            render();
          };
          pill.appendChild(rb);
          directList.appendChild(pill);
        }
        editor.appendChild(directList);

        // Search box
        const searchRow = document.createElement("div");
        searchRow.className = "dep-search-row";
        const inp = document.createElement("input");
        inp.type = "search";
        inp.className = "dep-search-input";
        inp.value = state.searchQuery;
        inp.placeholder = depT("dep.search.placeholder", "선행 케이스 ID 또는 제목 검색…", "Search predecessor case ID or title…");
        inp.setAttribute("aria-label", depT("dep.search.aria", "선행 케이스 검색", "Search predecessor cases"));
        let searchTimer = null;
        inp.oninput = () => {
          clearTimeout(searchTimer);
          const q = inp.value.trim();
          searchTimer = setTimeout(() => runSearch(q), 120);
        };
        searchRow.appendChild(inp);

        const searchBtn = document.createElement("button");
        searchBtn.type = "button";
        searchBtn.className = "dep-btn";
        searchBtn.textContent = depT("dep.search.btn", "검색", "Search");
        searchBtn.onclick = () => runSearch(inp.value.trim());
        searchRow.appendChild(searchBtn);
        editor.appendChild(searchRow);

        const candList = document.createElement("div");
        candList.className = "dep-candidates-list";
        editor.appendChild(candList);

        if (state.editorError) {
          const errEl = document.createElement("div");
          errEl.className = "dep-alert is-error";
          errEl.setAttribute("role", "alert");
          errEl.dataset.errorCode = state.editorErrorCode;
          const msg = document.createElement("span");
          msg.textContent = state.editorError;
          errEl.appendChild(msg);
          if (Array.isArray(state.cyclePath) && state.cyclePath.length) {
            const cyc = document.createElement("code");
            cyc.className = "dep-cycle-path";
            cyc.textContent = state.cyclePath.join(" → ");
            errEl.appendChild(cyc);
          }
          if (state.editorErrorCode === "revision_conflict") {
            const relBtn = document.createElement("button");
            relBtn.type = "button";
            relBtn.className = "dep-btn dep-btn-sm";
            relBtn.textContent = depT("dep.edit.reload", "최신 상태 불러오기", "Reload latest");
            relBtn.onclick = () => { clearPreview(); loadGraph(); };
            errEl.appendChild(relBtn);
          }
          editor.appendChild(errEl);
        }

        // Impact preview box
        if (state.preview) {
          const imp = state.preview.impact || state.preview;
          const willWait = imp.will_wait !== undefined ? Boolean(imp.will_wait) : Boolean(imp.waiting);
          const remCnt = imp.remaining_count !== undefined ? imp.remaining_count : imp.remaining;
          const affSucc = Array.isArray(imp.affected_successors) ? imp.affected_successors : (Array.isArray(imp.affected_cases) ? imp.affected_cases : []);
          const pBox = document.createElement("div");
          pBox.className = "dep-preview-box";
          pBox.setAttribute("role", "status");
          const pTitle = document.createElement("strong");
          pTitle.textContent = depT("dep.preview.title", "저장 전 영향 미리보기", "Impact Preview");
          pBox.appendChild(pTitle);
          const pDesc = document.createElement("p");
          pDesc.textContent = [
            willWait
              ? depT("dep.preview.willWait", "저장 후 대기 상태 전환 (남은 조건 {n}건)", "Will wait after save ({n} remaining)", { n: remCnt ?? "?" })
              : depT("dep.preview.ready", "저장 후 즉시 실행 가능", "Ready immediately after save"),
            affSucc.length
              ? depT("dep.preview.succ", "영향받는 후속: {list}", "Affected successors: {list}", { list: affSucc.join(", ") })
              : "",
            Array.isArray(imp.affected_releases) && imp.affected_releases.length
              ? depT("dep.preview.rel", "영향받는 릴리즈: {list}", "Affected releases: {list}", { list: imp.affected_releases.join(", ") })
              : ""
          ].filter(Boolean).join(" · ");
          pBox.appendChild(pDesc);
          editor.appendChild(pBox);
        }

        const actions = document.createElement("div");
        actions.className = "dep-editor-actions";
        const hasDiff = state.stagedAdd.size > 0 || state.stagedRemove.size > 0;
        const prevBtn = document.createElement("button");
        prevBtn.type = "button";
        prevBtn.className = "dep-btn";
        prevBtn.dataset.depAction = "preview";
        prevBtn.disabled = !hasDiff || state.busy;
        prevBtn.textContent = depT("dep.edit.preview", "영향 확인", "Preview Impact");
        prevBtn.onclick = runPreview;
        actions.appendChild(prevBtn);

        const commitBtn = document.createElement("button");
        commitBtn.type = "button";
        commitBtn.className = "dep-btn is-primary";
        commitBtn.dataset.depAction = "commit";
        commitBtn.disabled = !hasDiff || !state.preview || state.busy;
        commitBtn.textContent = depT("dep.edit.commit", "변경 확정", "Confirm Changes");
        commitBtn.onclick = runCommit;
        actions.appendChild(commitBtn);
        editor.appendChild(actions);

        panel.appendChild(editor);
        renderEditorOnly();
      } else if (state.editorError) {
        const errEl = document.createElement("div");
        errEl.className = "dep-alert is-error";
        errEl.setAttribute("role", "alert");
        errEl.dataset.errorCode = state.editorErrorCode;
        errEl.textContent = state.editorError;
        panel.appendChild(errEl);
      }
    }

    const controller = {
      type: "case",
      id: cid,
      reload: loadGraph,
      destroy: () => depMountedViews.delete(viewKey)
    };
    depMountedViews.set(viewKey, controller);
    loadGraph();
    return controller;
  }

  function mountReleaseDependencies(container, releaseId, opts) {
    if (!container || !releaseId) return null;
    const o = opts || {};
    const rid = String(releaseId).trim();
    const viewKey = "release:" + rid;
    let localReqSeq = 0;
    let state = { scope: o.scope || depCurrentScope(), data: null, loading: true, error: null };

    const panel = document.createElement("section");
    panel.className = "dep-panel dep-release-panel";
    panel.dataset.depReleaseId = rid;
    panel.setAttribute("aria-label", depT("dep.release.aria", "릴리즈 의존관계 및 차단 경로", "Release dependencies and blocking paths"));
    container.innerHTML = "";
    container.appendChild(panel);

    async function load() {
      const reqId = ++localReqSeq;
      const scopeEpoch = depScopeEpoch;
      const scope = o.scope || depCurrentScope();
      state.scope = scope;
      state.loading = true;
      state.error = null;
      render();
      try {
        const url = `/api/releases/${encodeURIComponent(rid)}/dependencies?zone=${encodeURIComponent(scope.zone)}${scope.workspaceId ? `&workspace_id=${encodeURIComponent(scope.workspaceId)}` : ""}`;
        const data = await depApiFetch(url, { scope, fetcher: o.fetcher });
        if (reqId !== localReqSeq || scopeEpoch !== depScopeEpoch || state.scope.key !== (o.scope || depCurrentScope()).key) return;
        state.data = depNormalizeGraph(data, "release", rid);
        state.loading = false;
        render();
      } catch (err) {
        if (reqId !== localReqSeq || scopeEpoch !== depScopeEpoch) return;
        state.loading = false;
        state.data = null;
        state.error = {
          status: err.status || 0,
          code: err.reason_code || "",
          message: depReasonLabel(err.reason_code || (err.status === 404 ? "not_found" : ""))
        };
        render();
      }
    }

    function render() {
      panel.innerHTML = "";
      const head = document.createElement("div");
      head.className = "dep-panel-head";
      const tw = document.createElement("div");
      tw.className = "dep-panel-title-wrap";
      const eb = document.createElement("span");
      eb.className = "eyebrow";
      eb.textContent = "RELEASE BLOCKING PATHS";
      tw.appendChild(eb);
      const h3 = document.createElement("h3");
      h3.textContent = depT("dep.release.title", "포함 케이스 의존관계 및 릴리즈 차단 경로", "Included Case Dependencies & Blocking Paths");
      tw.appendChild(h3);
      head.appendChild(tw);
      panel.appendChild(head);

      if (state.loading && !state.data) {
        const p = document.createElement("p");
        p.className = "dep-muted";
        p.textContent = depT("dep.loading", "의존관계 그래프를 불러오는 중…", "Loading dependency graph…");
        panel.appendChild(p);
        return;
      }
      if (state.error) {
        const errBox = document.createElement("div");
        errBox.className = "dep-alert is-error";
        errBox.setAttribute("role", "alert");
        errBox.dataset.errorCode = state.error.code || String(state.error.status || "");
        errBox.textContent = state.error.message;
        panel.appendChild(errBox);
        return;
      }
      const d = state.data;
      if (!d) return;

      const sum = document.createElement("div");
      sum.className = "dep-summary-bar" + (d.blocked ? " is-waiting" : " is-ready");
      const pill = document.createElement("span");
      pill.className = "dep-state-pill";
      const st = d.blocked ? "blocked" : "satisfied";
      pill.dataset.depState = st;
      pill.appendChild(depIconSvg(st));
      const txt = document.createElement("span");
      const paths = Array.isArray(d.blocking_paths) ? d.blocking_paths : [];
      txt.textContent = d.blocked
        ? depT("dep.release.blocked", "릴리즈 차단 경로 {n}건", "{n} release blocking path(s)", { n: paths.length })
        : depT("dep.release.clear", "의존관계 차단 없음", "No dependency blockers");
      pill.appendChild(txt);
      sum.appendChild(pill);
      panel.appendChild(sum);

      const blockingEdgeSet = new Set();
      if (paths.length) {
        const list = document.createElement("div");
        list.className = "dep-blocking-paths";
        for (const bp of paths) {
          const row = document.createElement("div");
          row.className = "dep-blocking-path-row" + (bp.restricted ? " is-restricted" : "");
          if (bp.restricted || !Array.isArray(bp.case_ids) || !bp.case_ids.length) {
            row.textContent = depT("dep.release.restrictedPath", "권한 밖 선행 케이스에 의해 차단된 경로", "Blocked by restricted predecessor path");
          } else {
            for (let i = 0; i < bp.case_ids.length; i++) {
              const cid = bp.case_ids[i];
              if (i > 0) {
                blockingEdgeSet.add(bp.case_ids[i - 1] + "->" + cid);
                const arrow = document.createElement("span");
                arrow.className = "dep-path-arrow";
                arrow.textContent = "→";
                row.appendChild(arrow);
              }
              const a = document.createElement("a");
              a.className = "dep-node-id";
              a.href = "/work/cases/" + encodeURIComponent(cid);
              a.textContent = cid;
              a.onclick = ev => depNavigateCase(cid, ev);
              row.appendChild(a);
            }
            const rsn = document.createElement("span");
            rsn.className = "dep-meta-chip";
            rsn.textContent = depReasonLabel(bp.reason_code);
            row.appendChild(rsn);
          }
          list.appendChild(row);
        }
        panel.appendChild(list);
      }

      depRenderGraphSvg(panel, d.nodes, d.edges, { mode: "release", blockingEdgeSet });
    }

    const controller = {
      type: "release",
      id: rid,
      reload: load,
      destroy: () => depMountedViews.delete(viewKey)
    };
    depMountedViews.set(viewKey, controller);
    load();
    return controller;
  }

  function renderCaseDepBadge(container, rowData) {
    if (!container || !rowData) return;
    if (!rowData.dependency_waiting) return;
    const badge = document.createElement("span");
    badge.className = "work-dep-badge";
    badge.dataset.depWaiting = "true";
    const rCode = String(rowData.dependency_reason_code || "waiting").toLowerCase();
    badge.dataset.depState = DEP_ICONS[rCode] ? rCode : "waiting";
    badge.appendChild(depIconSvg(badge.dataset.depState));
    const rem = rowData.dependency_remaining !== undefined ? rowData.dependency_remaining : rowData.dependency_remaining_count;
    const label = document.createElement("span");
    label.textContent = rem === null || rem === undefined
      ? depT("dep.listBadge.waitingRestricted", "선행 대기", "Waiting")
      : depT("dep.listBadge.waitingCount", "선행 대기 ({n})", "Waiting ({n})", { n: rem });
    badge.appendChild(label);
    if (rowData.dependency_auto_resume === false) {
      badge.title = depT("dep.autoResume.off", "자동 재개 비활성 (보류/승인 필요)", "Auto-resume off (manual/held)");
    }
    container.appendChild(badge);
  }

  function renderReleaseDepBadge(container, relData) {
    if (!container || !relData || !relData.dependency_blocked) return;
    const badge = document.createElement("span");
    badge.className = "work-dep-badge is-release-blocked";
    badge.dataset.depBlocked = "true";
    badge.appendChild(depIconSvg("blocked"));
    const cnt = Number(relData.dependency_blocker_count || 0);
    const label = document.createElement("span");
    label.textContent = cnt > 0
      ? depT("dep.releaseBadge.count", "의존 차단 ({n})", "Dep blocked ({n})", { n: cnt })
      : depT("dep.releaseBadge.blocked", "의존 차단", "Dep blocked");
    badge.appendChild(label);
    container.appendChild(badge);
  }

  function handleDependencyStreamEvent(msg) {
    if (!msg || !DEP_STREAM_EVENTS.has(msg.type)) return;
    for (const view of depMountedViews.values()) {
      if (msg.type === "stream.resync") {
        view.reload();
      } else if (view.type === "case" && (!msg.case_id || msg.case_id === view.id)) {
        view.reload();
      } else if (view.type === "release" && (!msg.release_id || msg.release_id === view.id || msg.type.startsWith("case.dependencies."))) {
        view.reload();
      }
    }
  }

  function reloadAllDependenciesOnScopeChange() {
    depScopeEpoch++;
    for (const view of depMountedViews.values()) {
      view.reload();
    }
  }

  const caseDependenciesApi = Object.freeze({
    mountCaseDependencies,
    mountReleaseDependencies,
    renderCaseDepBadge,
    renderReleaseDepBadge,
    handleStreamEvent: handleDependencyStreamEvent,
    onScopeChange: reloadAllDependenciesOnScopeChange,
    stateLabel: depStateLabel,
    reasonLabel: depReasonLabel
  });
  if (typeof window !== "undefined") window.__nervCaseDeps = caseDependenciesApi;
  if (typeof globalThis !== "undefined") globalThis.__nervCaseDeps = caseDependenciesApi;
