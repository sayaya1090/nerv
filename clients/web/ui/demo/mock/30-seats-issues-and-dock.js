  function provisionDemoSeat(body) {
    const name = String(body.display_name || "").trim();
    const sid = name ? crypto.randomUUID() : String(body.seat_id || "").trim();
    const arch = String(body.archetype_id || "backend-dev").trim();
    const sz = String(body.zone || "secure").trim();
    const ns = Array.isArray(body.allowed_namespaces) ? body.allowed_namespaces : [];
    if (!sid || ns.length === 0) return json(400, {error: "seat_id and allowed_namespaces are required"});
    if (state.seats.some(s => s.seat_id === sid)) return json(400, {error: "seat_id already exists"});
    const seat = {
      seat_id: sid, display_name: name || sid, archetype_id: arch, zone: sz,
      delegate: String(body.delegate || "codex").trim(),
      endpoint_profile: String(body.endpoint_profile || "").trim(),
      model: String(body.model || "").trim(),
      required_capabilities: Array.isArray(body.required_capabilities) ? body.required_capabilities : [],
      responsibility: String(body.responsibility || "").trim(),
      instructions: String(body.instructions || ""),
      allowed_namespaces: ns
    };
    state.seats.push(seat);
    state.dossiers[sid] = {
      seat_id: sid, zone: sz, dream_revision: 0, active_tokens: 0,
      budgets: {max_active_tokens: 4096}, maturity: {completed_cases: 0, verified_artifacts: 0},
      standing_corrections: [], semantic_principles: []
    };
    broadcast({type: "seat.provisioned", zone: sz, data: {seat_id: sid}});
    return json(201, seat);
  }

  function switchDemoSeat(sid, body) {
    const seat = state.seats.find(s => s.seat_id === sid);
    if (!seat) return json(404, {error: "seat not found"});
    if (body.display_name) seat.display_name = body.display_name;
    if (body.new_delegate) seat.delegate = String(body.new_delegate).trim();
    if ("new_endpoint" in body) seat.endpoint_profile = String(body.new_endpoint || "").trim();
    if ("new_model" in body) seat.model = String(body.new_model || "").trim();
    if ("new_folder" in body) seat.folder = String(body.new_folder || "").trim();
    if ("new_start_dir" in body) seat.start_dir = String(body.new_start_dir || "").trim();
    if ("new_responsibility" in body) seat.responsibility = String(body.new_responsibility || "").trim();
    if ("new_instructions" in body) seat.instructions = String(body.new_instructions || "").trim();
    if (Array.isArray(body.new_required_capabilities)) seat.required_capabilities = body.new_required_capabilities;
    broadcast({type: "seat.delegate_switched", zone: seat.zone, data: {seat_id: sid, delegate: seat.delegate}});
    return json(200, {switched: true, seat_id: sid, display_name: seat.display_name});
  }

  function dreamDemoSeat(sid) {
    const seat = state.seats.find(s => s.seat_id === sid);
    if (!seat) return json(404, {error: "seat not found"});
    const dos = state.dossiers[sid] || (state.dossiers[sid] = {
      seat_id: sid, zone: seat.zone, dream_revision: 0, active_tokens: 120,
      budgets: {max_active_tokens: 4096}, maturity: {completed_cases: 1, verified_artifacts: 1},
      standing_corrections: [], semantic_principles: []
    });
    dos.dream_revision = (dos.dream_revision || 0) + 1;
    broadcast({type: "dream.consolidated", zone: seat.zone, data: {seat_id: sid}});
    return json(200, {consolidated: true, seats: [{seat_id: sid, zone: seat.zone, new_rev: dos.dream_revision}]});
  }

  function triageDemoIssues(body) {
    const mode = String(body.mode || "").trim();
    const ids = Array.isArray(body.issue_ids) ? body.issue_ids.map(x => String(x || "").trim()).filter(Boolean) : [];
    let cid = String(body.case_id || "").trim();
    if (ids.length === 0) return json(400, {error: "issue_ids are required"});
    if (mode === "bundle_new_case" || mode === "bundle") {
      if (!cid) cid = nextDemoCaseId();
      const details = String(body.details || "").trim();
      let goal = String(body.goal || "").trim();
      if (!goal && details) {
        goal = (details.split(/\r?\n/).map(l => l.replace(/^[#*\-+>\s]+/, "").trim()).find(Boolean) || "").slice(0, 120);
      }
      if (!goal) return json(400, {error: "goal or details is required"});
      const targetZone = String(body.zone || "secure").trim() || "secure";
      if (state.cases.some(c => c.case_id === cid)) return json(409, {error: "case already exists"});
      const targetIssues = [];
      for (const id of ids) {
        const iss = state.issues.find(i => i.issue_id === id);
        if (!iss) return json(404, {error: `issue not found: ${id}`});
        if (iss.status === "wontfix" || iss.status === "released") return json(409, {error: "issue already finalized"});
        if (iss.zone === "secure" && targetZone === "open") return json(403, {error: "direct secure-to-open write down is forbidden without declassification"});
        targetIssues.push(iss);
      }
      const primaryExt = targetIssues.find(i => i.external_ref && i.zone === targetZone)?.external_ref || "";
      const assignedSeat = String(body.assigned_seat || "").trim() || (targetZone === "open" ? "saas-researcher" : "orders-api");
      const assignedSess = String(body.session_id || body.assigned_session || "").trim() || ("case-" + cid);
      const created = {
        case_id: cid, goal, ...(details ? {details} : {}), zone: targetZone, state: "investigating",
        ...(assignedSeat ? {assigned_seat: assignedSeat, assigned_session: assignedSess} : {}),
        evidence_secured: false, pact_id: "", gates_passed: 0, gates_total: 0,
        external_ref: primaryExt,
        appetite: {max_minutes: 45, spent_minutes: 0, max_cost_usd: 2.0, spent_cost_usd: 0},
        forecast: {hill_position: "investigating", eta_p50_minutes: 20, eta_p85_minutes: 35},
        decisions: [], gate_tasks: [], dag_nodes: []
      };
      state.cases.unshift(created);
      (state.caseOutputs[cid] ||= []).push({
        output_id: `out_${cid}_init`,
        case_id: cid,
        task_id: "uphill_consult",
        seat_id: targetZone === "open" ? "saas-researcher" : "orders-api",
        delegate: targetZone === "open" ? "agy" : "codex",
        zone: targetZone,
        mode: "investigate",
        status: "completed",
        request_summary: `묶음 케이스 목표(${goal}) 기준 공통 원인 조사`,
        request_prompt: `Bundled Case ${cid}: ${goal}\nLinked Issues: ${targetIssues.map(i => i.issue_id).join(", ")}\n하위호환을 유지하는 최소 수정 경로를 도출하라`,
        headline: `묶음 이슈 ${targetIssues.length}건 공통 호출 경로 1차 스캔: 커넥션 풀 타임아웃 및 스키마 인덱스 동시 변경 검토 중`,
        excerpt: `[묶음 이슈 초기 분석 출력]\n대상 이슈: ${targetIssues.map(i => i.issue_id).join(", ")}\n공통 병목 후보로 커넥션 풀 대기 및 orders 테이블 보조 인덱스 추가(ALTER TABLE) 두 갈래를 함께 검토 중`,
        created_at: new Date().toISOString()
      });
      for (const iss of targetIssues) {
        iss.active_case_id = cid;
        if (iss.status === "open" || iss.status === "triaged") iss.status = "in_case";
        broadcast({type: "issue.updated", zone: iss.zone, data: {issue_id: iss.issue_id, active_case_id: cid}});
      }
      broadcast({type: "case.opened", case_id: cid, zone: targetZone, data: {goal}});
      return json(201, {mode: "bundle_new_case", case: created, case_id: cid, issues: targetIssues, count: targetIssues.length});
    }
    if (mode === "assign_existing_case" || mode === "assign") {
      const targetCase = state.cases.find(c => c.case_id === cid);
      if (!targetCase) return json(404, {error: "case not found"});
      if (targetCase.state === "closed" || targetCase.aborted) return json(400, {error: "cannot assign issues onto closed case"});
      const targetIssues = [];
      for (const id of ids) {
        const iss = state.issues.find(i => i.issue_id === id);
        if (!iss) return json(404, {error: `issue not found: ${id}`});
        if (iss.status === "wontfix" || iss.status === "released") return json(409, {error: "issue already finalized"});
        if (iss.zone === "secure" && targetCase.zone === "open") return json(403, {error: "direct secure-to-open write down is forbidden without declassification"});
        targetIssues.push(iss);
      }
      for (const iss of targetIssues) {
        iss.active_case_id = cid;
        if (iss.status === "open" || iss.status === "triaged") iss.status = "in_case";
        broadcast({type: "issue.updated", zone: iss.zone, data: {issue_id: iss.issue_id, active_case_id: cid}});
      }
      return json(200, {mode: "assign_existing_case", case_id: cid, issues: targetIssues, count: targetIssues.length});
    }
    return json(400, {error: "invalid triage mode"});
  }

  function proposeDemoCaseForIssueList(targetIssues) {
    const cleanIds = targetIssues.map(i => i.issue_id);
    const baseNum = String(targetIssues[0].issue_id || "90").replace(/^ISS-/i, "");
    let cid = `CASE-PROP-${baseNum}`;
    let seq = 2;
    while (state.cases.some(c => c.case_id === cid)) cid = `CASE-PROP-${baseNum}-${seq++}`;
    const targetZone = targetIssues.some(i => i.zone === "secure") ? "secure" : "secure";
    const goal = targetIssues.length === 1 ? targetIssues[0].title : `${targetIssues[0].title} 외 ${targetIssues.length - 1}건 통합 대응`;
    const created = {
      case_id: cid, goal, zone: targetZone, state: "triage",
      evidence_secured: false, pact_id: "", gates_passed: 0, gates_total: 0,
      external_ref: targetIssues[0].external_ref || "",
      appetite: {max_minutes: 45, spent_minutes: 0, max_cost_usd: 2.0, spent_cost_usd: 0},
      forecast: {hill_position: "triage", eta_p50_minutes: 20, eta_p85_minutes: 35},
      decisions: [], gate_tasks: [], dag_nodes: []
    };
    state.cases.unshift(created);
    const activeCases = state.cases.filter(c => !c.aborted && !c.dismissed_proposal && c.state !== "closed" && c.state !== "verified" && c.state !== "triage").slice(0, 2);
    const decId = "dec_propose_" + cid.toLowerCase().replace(/[^a-z0-9]+/g, "-");
    const options = [
      {option_id: "admit_case", label: "(권장) 제안된 케이스 생성 확인", expected_outcome: `${cid} 케이스를 개설하고 연결 이슈 ${targetIssues.length}건 조사를 시작합니다`, risk: "실제 코드 변경 전 별도 실행 계획 승인 단계를 거칩니다"},
      ...activeCases.map(ac => ({option_id: "merge_case:" + ac.case_id, label: `기존 케이스(${ac.case_id})에 연결`, expected_outcome: `새 케이스를 만들지 않고 ${ac.case_id} 케이스에 이슈를 묶습니다`, risk: "기존 케이스의 조사 및 실행 범위가 넓어질 수 있습니다"})),
      {option_id: "close_wontfix", label: "케이스 불필요 - 이슈 종결", expected_outcome: "케이스 개설 없이 해당 이슈를 불필요(wontfix) 상태로 종결합니다", risk: "외부 트래커 이슈는 자동으로 닫지 않습니다"}
    ];
    const dec = {
      decision_id: decId,
      case_id: cid,
      zone: targetZone,
      ref_id: cleanIds.join(","),
      kind: "case_propose",
      risk_tier: "low",
      blocking_case: false,
      case_proposal: {issue_ids: cleanIds, suggested_seat: "orders-api"},
      headline: targetIssues.length === 1 ? `케이스 제안: ${targetIssues[0].title} (${targetIssues[0].issue_id})` : `케이스 제안: ${targetIssues[0].title} 외 ${targetIssues.length - 1}건 (${cleanIds.join(", ")})`,
      blocking_impact: "확인 전까지 에이전트가 케이스 조사를 시작하지 않고 대기합니다",
      tried_and_evidence: [
        ...targetIssues.map(i => `유입 이슈 ${i.issue_id} (${i.severity}/${i.kind}): ${i.title}`),
        `제안 케이스: ${cid} (보안 구역: ${targetZone}, 시간 한도 45분, 비용 한도 $2.00)`,
        "추천 담당 에이전트: orders-api (backend-dev / codex)"
      ],
      options,
      approve_options: ["admit_case"],
      system_actions: ["defer", "abort_case"],
      recommendation: "admit_case",
      resolved: false
    };
    state.decisions.unshift(dec);
    broadcast({type: "decision.requested", case_id: cid, zone: targetZone, data: {decision_id: decId, kind: "case_propose"}});
    return {cid, decId};
  }

  function proposeDemoIssues(body) {
    const rawIds = Array.isArray(body?.issue_ids) ? body.issue_ids.map(x => String(x || "").trim()).filter(Boolean) : [];
    if (rawIds.length > 0) {
      const targetIssues = [];
      for (const id of rawIds) {
        const iss = state.issues.find(i => i.issue_id === id);
        if (!iss) return json(404, {error: `issue not found: ${id}`});
        if (iss.status === "wontfix" || iss.status === "released") return json(409, {error: "issue already finalized"});
        if (iss.active_case_id) return json(400, {error: `issue ${id} is already linked to case ${iss.active_case_id}`});
        targetIssues.push(iss);
      }
      const {cid, decId} = proposeDemoCaseForIssueList(targetIssues);
      return json(201, {proposed: true, count: 1, case_id: cid, decision_id: decId, case_ids: [cid]});
    }
    const alreadyProposed = new Set();
    for (const d of state.decisions) {
      if (d.kind === "case_propose") {
        for (const iid of (d.case_proposal?.issue_ids || [])) alreadyProposed.add(iid);
      }
    }
    const createdIds = [];
    for (const iss of state.issues) {
      if (iss.active_case_id || (iss.status !== "open" && iss.status !== "triaged") || alreadyProposed.has(iss.issue_id)) continue;
      const {cid} = proposeDemoCaseForIssueList([iss]);
      createdIds.push(cid);
    }
    return json(200, {proposed: createdIds.length > 0, count: createdIds.length, case_ids: createdIds});
  }

  function closeDemoIssue(issueId, body) {
    const iss = state.issues.find(i => i.issue_id === issueId);
    if (!iss) return json(404, {error: "issue not found"});
    if (iss.status === "released") return json(409, {error: "issue already released"});
    const seatId = String(body.seat_id || "").trim();
    const seat = seatId ? state.seats.find(s => s.seat_id === seatId) : null;
    if (seatId && !seat) return json(404, {error: "seat is not provisioned"});
    if (seat && iss.zone === "secure" && seat.zone === "open") return json(403, {error: "direct secure-to-open write down is forbidden without declassification"});
    const resRaw = String(body.resolution || "not_needed").trim();
    const resKind = resRaw === "completed" || resRaw === "verified" ? "completed" : (resRaw === "duplicate" ? "duplicate" : "not_needed");
    if (resKind === "completed") {
      const linkedCase = iss.active_case_id ? state.cases.find(c => c.case_id === iss.active_case_id) : null;
      const caseVerified = Boolean(linkedCase && !linkedCase.aborted && (linkedCase.state === "verified" || linkedCase.state === "closed"));
      if (!caseVerified && !iss.externally_verified) {
        return json(409, {error: "cannot close issue as completed until its linked case is verified/closed or external PR verification is recorded"});
      }
    }
    const nextStatus = resKind === "completed" ? "verified" : "wontfix";
    let comment = String(body.comment || "").trim();
    let commentSource = "operator";
    if (!comment) {
      const actor = seat ? `전담 에이전트 ${seat.seat_id} (${seat.delegate})` : "NERV 코디네이터";
      comment = resKind === "completed"
        ? `[${actor}] 요청하신 사항의 조치 및 검증이 완료되어 본 이슈(${iss.issue_id})를 해결 완료로 종결합니다.`
        : `[${actor}] 검토 결과 별도 코드 변경 케이스 개설 없이 현행 동작/설정 범위에서 안내 가능한 사안으로 확인되어 본 이슈(${iss.issue_id})를 종결합니다.`;
      commentSource = seat ? "delegate_consult" : "seat_template";
    }
    if (body.push_external && /(sk-[A-Za-z0-9]{10,}|ghp_[A-Za-z0-9]{10,}|\.corp\.internal)/.test(comment)) {
      return json(422, {error: "outbound issue comment blocked by declassification secret scanner"});
    }
    iss.status = nextStatus;
    iss.resolution_kind = resKind;
    iss.resolution_note = comment;
    iss.closed_by_seat = seat ? seat.seat_id : "manager";
    const pushedExt = Boolean(body.push_external && iss.external_ref);
    broadcast({type: "issue.updated", zone: iss.zone, data: {issue_id: iss.issue_id, status: iss.status}});
    return json(200, {
      issue: iss, comment, comment_source: commentSource,
      pushed_external: pushedExt, connector_used: pushedExt ? "github-orders" : "", externally_closed: pushedExt
    });
  }

  function askDemoSeat(seatId, body) {
    const seat = state.seats.find(s => s.seat_id === seatId);
    if (!seat) return json(404, {error: "seat is not provisioned"});
    const q = String(body.question || "").trim();
    if (!q) return json(400, {error: "question is required"});
    const session = String(body.session_id || "default").trim() || "default";
    const list = (state.seatInquiries[seatId] ||= []);
    const sessionCount = list.filter(x => x.session_id === session).length;
    const ctx = body.context && typeof body.context === "object" ? body.context : null;
    const focusedId = String(ctx?.focused_id || "").trim();
    const focusedKind = String(ctx?.focused_kind || "").trim();
    const pageName = String(ctx?.page || "").trim();
    let answer = `[${seatId} / 세션 ${session} 응답 #${sessionCount + 1}] 담당 범위(${(seat.allowed_namespaces || []).join(", ")}) 및 직무 보관함 원칙을 기준으로 확인했습니다. 요청하신 사안은 무중단 하위호환 범위를 유지한 채 즉시 대응 가능합니다.`;
    let changeSummary = "";
    let changePath = "";
    let changeTarget = focusedId;
    let uiCommands = [];

    if (ctx) {
      const wantsFill = /채워|세팅|예시.*입력|입력.*예시|초안.*넣|fill/i.test(q);
      const wantsTour = /순서|절차|튜토리얼|온보딩|어떻게 시작|단계별|walkthrough|tour/i.test(q);
      const wantsGuide = /어디|설정|메뉴|안내|위치|where|guide/i.test(q);
      const wantsWhy = /왜|막혔|이유|원인|blocker|why|stuck/i.test(q);
      const wantsFix = /고쳐|수정|바꿔|해결|반영|fix|update|change/i.test(q);
      const relRow = focusedId ? state.releases.find(r => r.release.release_id === focusedId) : null;
      const caseRow = focusedId ? state.cases.find(c => c.case_id === focusedId) : null;
      const stageRow = focusedId && focusedKind === "stage" ? state.projects.find(p => p.project_id === focusedId) : null;
      const artRow = focusedId && focusedKind === "artifact"
        ? state.artifacts.find(a => `${a.artifact_uri}@v${a.version}` === focusedId || a.artifact_uri === focusedId)
        : null;
      if (wantsTour) {
        answer = "NERV 기본 운영 흐름을 3단계 화면 투어로 안내해 드립니다. 각 단계에서 '다음' 버튼을 눌러 따라와 주세요.\n1. 설정에서 Git 저장소 등록\n2. 릴리즈 화면에서 배포 대상 구성\n3. 새 릴리즈 등록 및 검증 확인";
        uiCommands = [
          {type: "navigate", path: "/settings"},
          {type: "attention", selector: "#add-repo-btn", style: "spotlight", message: "1단계: 먼저 설정 및 진단 화면에서 작업할 Git 저장소를 등록합니다."},
          {type: "navigate", path: "/releases"},
          {type: "attention", selector: "#rel-tab-projects", style: "spotlight", message: "2단계: 배포 대상 관리 탭에서 저장소별 환경과 검증 정책을 구성합니다."},
          {type: "attention", selector: "#new-rel-project", style: "coachmark", message: "3단계: 배포 대상을 선택해 새 릴리즈를 등록하고 검증 관문을 관리합니다."}
        ];
      } else if (wantsFill) {
        if (ctx.path === "/companions" || ctx.path === "/seats") {
          answer = "담당 에이전트 등록 폼에 예시 값을 채워 두었습니다. 내용을 확인한 뒤 등록 버튼을 눌러 완료해 주세요.";
          uiCommands = [
            {type: "fill", fields: {"#new-seat-id": "payments-qa", "#new-seat-ns": "services/payments/**", "#new-seat-responsibility": "결제 API 회귀 테스트 및 릴리즈 품질 검증 담당"}},
            {type: "attention", selector: "#submit-new-seat", style: "coachmark", message: "예시 값을 채웠습니다. 내용을 검토한 뒤 이 버튼으로 등록하세요."}
          ];
        } else if (ctx.path === "/settings") {
          answer = "워크스페이스 구성 폼에 예시 값을 채워 두었습니다. 저장소와 에이전트 할당을 확인한 뒤 저장해 주세요.";
          uiCommands = [
            {type: "fill", fields: {"#workspace-name": "커머스팀", "#workspace-id": "commerce-team"}},
            {type: "attention", selector: "#workspace-form", style: "coachmark", message: "예시 값을 채웠습니다. 검토 후 저장해 주세요."}
          ];
        } else {
          answer = "새 케이스 등록 폼에 예시 값을 채워 두었습니다. 목표와 상세 설명을 확인한 뒤 등록 버튼을 눌러 주세요.";
          uiCommands = [
            {type: "navigate", path: "/cases"},
            {type: "fill", fields: {"#new-case-goal": "결제 API 타임아웃 재현 및 재시도 정책 보완", "#new-case-details": "- 증상: 외부 PG 응답 지연 시 504 오류 발생\n- 목표: 타임아웃 5초 분리 및 멱등 재시도 테스트 추가"}},
            {type: "attention", selector: "#submit-new-case", style: "coachmark", message: "예시 값을 채워 두었습니다. 내용을 확인한 뒤 이 버튼으로 케이스를 생성하세요."}
          ];
        }
      } else if (/스캔라인|scanline|해저드|hazard/i.test(q)) {
        answer = "설정 및 진단 화면의 화면 표시 영역에서 HUD 스캔라인 토글(#scanline-toggle)로 화면을 가로질러 내려가는 주황색 스캔라인 효과를 켜거나 끌 수 있습니다.";
        uiCommands = [
          {type: "navigate", path: "/settings"},
          {type: "attention", selector: "#scanline-toggle", style: "spotlight", message: "이 스위치로 화면을 지나가는 주황색 HUD 스캔라인 표시 여부를 즉시 전환할 수 있습니다.", position: "bottom"}
        ];
      } else if (wantsGuide && /산출물|위키|허브|artifact|hub/i.test(q)) {
        answer = "산출물 위키(/hub)에서 좌측 경로 트리·검색으로 문서를 찾고, 우측 마크다운 본문과 하단 파생 계보 그래프를 확인할 수 있습니다.";
        uiCommands = [
          {type: "navigate", path: "/hub"},
          {type: "attention", selector: "#hub-wiki-search", style: "spotlight", message: "여기서 제목·경로·케이스 ID로 산출물 문서를 즉시 검색할 수 있습니다.", position: "bottom"}
        ];
      } else if (wantsGuide && /워크스페이스|workspace/i.test(q)) {
        answer = "좌상단 워크스페이스 선택기에서 작업 범위를 전환할 수 있습니다.";
        uiCommands = [{type: "attention", selector: "#active-workspace", style: "spotlight", message: "여기에서 워크스페이스를 전환하거나 노드 전체로 돌아갈 수 있습니다.", position: "bottom"}];
      } else if (wantsGuide && /설정|저장소|커넥터|settings/i.test(q)) {
        answer = "좌측 하단 설정 및 진단 메뉴로 이동하면 저장소, 커넥터, 워크스페이스, 사용자를 관리할 수 있습니다.";
        uiCommands = [
          {type: "navigate", path: "/settings"},
          {type: "attention", selector: "#open-settings", style: "spotlight", message: "설정 및 진단 화면에서 저장소, 커넥터, 워크스페이스, 사용자를 관리합니다.", position: "top"}
        ];
      } else if (!focusedId && (wantsWhy || wantsFix)) {
        answer = `지금 ${pageName || "현재 화면"}에 계신데 어떤 항목을 말씀하시는지 확실하지 않습니다. 대상 카드나 행(예: REL-... 또는 CASE-...)을 클릭한 뒤 다시 물어보시거나 ID를 알려 주세요.`;
      } else if (relRow) {
        const blockers = relRow.readiness?.blockers || [];
        if (wantsFix) {
          changeSummary = `${focusedId}의 미완료 검증 관문 메모를 갱신하고 재검토 준비 상태로 정리했습니다.`;
          changePath = "/releases";
          answer = `${changeSummary}\n\n요청하신 부분만 반영했으며, 배포 승인이나 다음 단계로 자동 진행하지 않았습니다.`;
          uiCommands = [{type: "attention", target_id: focusedId, style: "coachmark", message: changeSummary}];
        } else if (wantsWhy) {
          answer = blockers.length
            ? `${focusedId}가 막혀 있는 원인:\n- ${blockers.join("\n- ")}\n\n필요하시면 "고쳐 줘"라고 말씀해 주세요.`
            : `${focusedId}는 현재 차단 항목이 없습니다 (상태: ${relRow.release.state}).`;
          uiCommands = [{type: "attention", target_id: focusedId, style: "spotlight", message: blockers.length ? `${focusedId} 차단 사유: ${blockers[0]}` : `${focusedId}는 현재 차단 항목이 없습니다.`}];
        } else {
          answer = `${focusedId} (${relRow.release.version}, 상태: ${relRow.release.state}) 기준으로 확인했습니다. ${blockers.length ? "현재 차단 사유 " + blockers.length + "건이 있습니다." : "배포 준비 조건을 충족했습니다."}`;
        }
      } else if (caseRow) {
        if (wantsFix) {
          changeSummary = `${focusedId}의 작업 목표와 검증 메모를 요청에 맞게 보완했습니다.`;
          changePath = "/cases/" + encodeURIComponent(focusedId);
          answer = `${changeSummary}\n\n요청하신 부분만 수정했고, 다음 단계는 자동으로 진행하지 않았습니다.`;
        } else if (wantsWhy) {
          const blockedNodes = (caseRow.dag_nodes || []).filter(n => n.status === "blocked").map(n => n.label);
          answer = blockedNodes.length
            ? `${focusedId}가 막혀 있는 원인: 대기 중인 선행 결정/게이트(${blockedNodes.join(", ")})가 아직 승인되지 않았습니다.`
            : `${focusedId} (상태: ${caseRow.state})는 현재 차단된 선행 게이트 없이 진행 중입니다 (${caseRow.gates_passed}/${caseRow.gates_total} 통과).`;
        } else {
          answer = `${focusedId} (${caseRow.goal}) 맥락을 확인했습니다. 필요한 조치나 질문을 이어서 말씀해 주세요.`;
        }
      } else if (artRow) {
        const ref = `${artRow.artifact_uri}@v${artRow.version}`;
        const derivedText = (artRow.derived_from || []).length ? artRow.derived_from.join(", ") : "없음 (최상위 정본)";
        const flags = [artRow.tainted ? "tainted" : "", artRow.stale ? "stale" : ""].filter(Boolean).join(", ") || "정상";
        answer = `산출물 **${artRow.title}** (\`${ref}\`)을 확인했습니다.\n- 출처 구역: \`${artRow.origin_zone}\` · 작성 에이전트: \`${artRow.producer_seat || "—"}\` · 케이스: \`${artRow.source_case_id || "—"}\`\n- 상태: ${flags} · 파생 원본: ${derivedText}`;
      } else if (stageRow) {
        answer = `배포 스테이지 **${stageRow.name || stageRow.project_id}** (\`${stageRow.project_id}\`) 설정을 확인했습니다.\n- 대상 저장소: \`${stageRow.repo_id}\` · 환경: \`${stageRow.default_environment || stageRow.default_env || "production"}\` · 검증 관문: ${(stageRow.milestones || []).length}건`;
      } else if (focusedId) {
        if (wantsFix) {
          changeSummary = `${focusedId} (${focusedKind || pageName || "항목"}) 요청 사항을 반영했습니다.`;
          changePath = String(ctx.path || "");
          answer = `${changeSummary}\n\n요청한 변경만 적용했으며 다음 단계는 자동으로 실행하지 않았습니다.`;
        } else {
          answer = `${focusedId} (${pageName || "현재 화면"}) 기준으로 확인했습니다. 추가 설명이나 수정이 필요하면 말씀해 주세요.`;
        }
      }
    }

    const inq = {
      inquiry_id: `inq_seat_${seatId}_${list.length + 1}`,
      seat_id: seatId,
      session_id: session,
      zone: seat.zone,
      delegate: seat.delegate,
      question: q,
      answer,
      change_summary: changeSummary || undefined,
      change_path: changePath || undefined,
      change_target: changeTarget || undefined,
      thinking: ctx ? `현재 화면(${pageName || ctx.path || "/"})과 포커스 항목(${focusedId || "없음"})을 기준으로 NERV 상태를 확인했습니다.` : undefined,
      tool_calls: ctx ? [
        focusedId && focusedKind === "artifact"
          ? `[tool] nerv_hub_overview {"artifact_uri":"${focusedId}"}`
          : focusedId && focusedKind === "stage"
          ? `[tool] nerv_workspace_overview {}`
          : focusedId && focusedId.startsWith("REL-")
          ? `[tool] nerv_release_overview {"release_id":"${focusedId}"}`
          : focusedId && focusedId.startsWith("CASE-")
          ? `[tool] nerv_case_overview {"case_id":"${focusedId}"}`
          : `[tool] nerv_system_guide {"topic":"all"}`,
        ...(uiCommands.length ? [`[tool] nerv_ui_guide {"commands":${uiCommands.length}}`] : [])
      ] : undefined,
      ui_commands: uiCommands.length ? uiCommands : undefined,
      source: "delegate_consult",
      asked_at: new Date().toISOString()
    };
    if (q.startsWith("Propose a release plan for repository ")) {
      const rawScope=q.match(/release scope as data: ([^\n]+)/);
      const scope=rawScope ? JSON.parse(rawScope[1]) : {};
      const covers=[...(scope.cases||[]),...(scope.issues||[])].map(item=>item.id);
      inq.answer = JSON.stringify({title:seat.repo_id+" 릴리즈",milestones:[{description:"저장소 회귀 테스트 실행",covers},{description:"스테이징 배포 검증",covers:[]}]});
    }
    list.push(inq);
    broadcast({type: "seat.inquired", zone: seat.zone, data: {seat_id: seatId, session_id: session}});
    return json(200, inq);
  }

  function steerDemoCase(caseId, body) {
    const c = state.cases.find(x => x.case_id === caseId);
    if (!c) return json(404, {error: "case not found"});
    if (c.state === "verified" || c.state === "closed" || c.aborted) {
      return json(409, {error: "cannot steer or interrupt an already verified or closed case"});
    }
    const action = String(body.action || "nudge").trim();
    const directive = String(body.directive || "").trim();
    if ((action === "nudge" || action === "interrupt_and_steer") && !directive) {
      return json(400, {error: "steering directive message is required"});
    }
    const seatId = String(body.seat_id || "").trim();
    const seat = seatId ? state.seats.find(s => s.seat_id === seatId) : null;
    if (seatId && !seat) return json(404, {error: "seat is not provisioned"});
    if (seat && c.zone === "secure" && seat.zone === "open") {
      return json(403, {error: "direct secure-to-open write down is forbidden without declassification"});
    }
    const prevState = c.state;
    const interrupted = [];
    if (action === "interrupt" || action === "interrupt_and_steer") {
      for (const ag of state.agents) {
        if (ag.active_case_id === caseId) {
          interrupted.push(`run_${caseId}_${ag.delegate}`);
          if (ag.live_output) {
            (state.caseOutputs[caseId] ||= []).push({
              output_id: `out_halt_${caseId}_${Date.now()}`,
              case_id: caseId,
              task_id: ag.live_task_id || "t1_impl",
              seat_id: ag.live_seat_id || seatId || "orders-api",
              delegate: ag.delegate,
              zone: c.zone,
              mode: "execute",
              status: "interrupted",
              request_summary: String(ag.live_request_summary || c.goal || "").trim(),
              request_prompt: String(ag.live_request_prompt || ag.live_request_summary || c.goal || "").trim(),
              headline: lastLineOf(ag.live_output),
              excerpt: ag.live_output,
              created_at: new Date().toISOString()
            });
          }
          delete ag.active_case_id;
          delete ag.live_output;
          delete ag.live_request_summary;
          delete ag.live_request_prompt;
        }
      }
      c.state = "coordinating";
      if (c.forecast) c.forecast.hill_position = "coordinating";
      broadcast({type: "hill.moved", case_id: caseId, zone: c.zone, data: {from: prevState, to: "coordinating"}});
    }
    if (directive) {
      const ackSeat = seat ? seat.seat_id : "orders-api";
      const ackDel = seat ? seat.delegate : "codex";
      (state.caseOutputs[caseId] ||= []).push({
        output_id: `out_steer_${caseId}_${Date.now()}`,
        case_id: caseId,
        task_id: "steering_realign",
        seat_id: ackSeat,
        delegate: ackDel,
        zone: c.zone,
        mode: "investigate",
        status: "completed",
        request_summary: `[관리자 방향 교정 지시] ${directive}`,
        request_prompt: `[관리자 실시간 방향 교정 지시 - 최우선 준수]\n- [${ackSeat} 대상 지시] ${directive}\nCase Goal: ${c.goal}`,
        headline: `관리자 교정 지시 반영 완료: ${directive}`,
        excerpt: `[방향 재정렬 응답 - ${ackSeat}]\n수신 지시: "${directive}"\n기존 접근을 보류하고 지시하신 제약 범위 안에서 실행 계획을 재구성했습니다.`,
        created_at: new Date().toISOString()
      });
    }
    let pinned = false;
    if (body.pin_to_dossier && seat && directive) {
      const dos = (state.dossiers[seat.seat_id] ||= {
        seat_id: seat.seat_id, zone: seat.zone, dream_revision: 0, active_tokens: 120,
        budgets: {max_active_tokens: 4096}, maturity: {completed_cases: 1, verified_artifacts: 1},
        standing_corrections: [], semantic_principles: []
      });
      dos.standing_corrections = dos.standing_corrections || [];
      dos.standing_corrections.push({
        id: "cor_steer_" + (dos.standing_corrections.length + 1),
        pinned: true,
        source_zone: c.zone,
        from_decision: "steer:" + caseId,
        rule: directive
      });
      pinned = true;
    }
    const sess = String(body.session_id || ("case-" + caseId)).trim() || ("case-" + caseId);
    const ack = action === "interrupt" && !directive
      ? `실행 중이던 작업을 즉시 중단하고 케이스(${caseId})를 조율 대기 상태로 전환했습니다.`
      : (seat
        ? `[${seat.seat_id} 지시 반영] "${directive}" 기준에 맞춰 다음 조사 및 구현 범위를 즉시 조정합니다.`
        : `케이스(${caseId}) 공통 스티어링 지시로 등록되어 이후 모든 에이전트 실행에 최우선 주입됩니다.`);
    if (seat && directive) {
      (state.seatInquiries[seat.seat_id] ||= []).push({
        inquiry_id: `inq_steer_${caseId}_${Date.now()}`,
        seat_id: seat.seat_id,
        session_id: sess,
        zone: seat.zone,
        delegate: seat.delegate,
        question: `[케이스 ${caseId} 스티어링] ${directive}`,
        answer: ack,
        source: "delegate_consult",
        asked_at: new Date().toISOString()
      });
    }
    const list = (state.caseSteering[caseId] ||= []);
    const entry = {
      steer_id: `steer_${caseId}_${list.length + 1}`,
      case_id: caseId,
      seat_id: seat ? seat.seat_id : "",
      session_id: sess,
      zone: c.zone,
      action,
      directive,
      agent_ack: ack,
      ack_source: action === "interrupt" && !directive ? "interrupt_halt" : "delegate_consult",
      pinned_to_dossier: pinned,
      interrupted_run_ids: interrupted,
      previous_state: prevState,
      resulting_state: c.state,
      created_at: new Date().toISOString()
    };
    list.push(entry);
    broadcast({type: "case.steered", case_id: caseId, zone: c.zone, data: {action, seat_id: entry.seat_id}});
    return json(200, {entry, interrupted_count: interrupted.length, resulting_state: c.state});
  }

