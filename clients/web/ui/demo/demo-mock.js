// NERV 운영 콘솔 데모용 가짜 API.
// GitHub Pages 같은 정적 호스팅에서 콘솔을 체험할 수 있도록 /api/* 요청을 브라우저 안에서 처리합니다.
// 모든 데이터는 가짜이며 실제 NERV 서버·에이전트·토큰과 연결되지 않습니다. 새로고침하면 처음 상태로 돌아갑니다.
// 응답 형태와 권한 규칙은 internal/adapter/web/server.go를 따릅니다.
(() => {
  "use strict";
  const BASE = (document.currentScript?.dataset.base || "").replace(/\/+$/, "");
  const TOKENS = {"demo-manager": "manager", "demo-viewer": "viewer"};

  // 하위 경로(예: /nerv)에 배포돼도 콘솔이 루트 기준 경로로 동작하도록 돕습니다.
  window.__nervBase = BASE;
  window.__nervPath = () => {
    let p = location.pathname;
    if (BASE && (p === BASE || p.startsWith(BASE + "/"))) p = p.slice(BASE.length);
    if (p.length > 1 && p.endsWith("/")) p = p.slice(0, -1);
    if (p === "" || p === "/index.html" || p === "/404.html") p = "/";
    return p;
  };

  const enc = new TextEncoder();
  async function sha256(text) {
    if (globalThis.crypto?.subtle) {
      const buf = await crypto.subtle.digest("SHA-256", enc.encode(text));
      return Array.from(new Uint8Array(buf), b => b.toString(16).padStart(2, "0")).join("");
    }
    let h = 2166136261, out = "";
    for (let round = 0; round < 8; round++) {
      for (const ch of round + text) h = Math.imul(h ^ ch.charCodeAt(0), 16777619) >>> 0;
      out += h.toString(16).padStart(8, "0");
    }
    return out;
  }
  function digest(text) {
    let h = 5381;
    for (const ch of text) h = (Math.imul(h, 33) ^ ch.charCodeAt(0)) >>> 0;
    return h.toString(16).padStart(8, "0");
  }

  const PUBLIC_SUMMARY = [
    "팀 요금제에서 사용자에게 공개되는 기능 3가지 요약 (가짜 데이터)",
    "1. 팀 공유 보드: 팀원 전원이 같은 보드를 실시간으로 편집합니다.",
    "2. 감사 로그 내보내기: 관리자가 90일치 활동 기록을 CSV로 내려받습니다.",
    "3. 역할별 승인 설정: 결제·초대 같은 민감 작업에 관리자 승인을 요구합니다.",
    "내부 테이블 이름과 원가율은 제외했습니다."
  ].join("\n");

  let state;
  const ready = (async () => {
    const [sourceSha, publicSha, pactSha, pricingSha, contractSha, benchSha, releaseSha] = await Promise.all([
      sha256("specs/team-plan-features@v1 (가짜 원본)"), sha256(PUBLIC_SUMMARY), sha256("pact_20261128_orders_p99 rev1"),
      sha256("market/competitor-pricing@v2"), sha256("contracts/billing-tier-api@v1"),
      sha256("perf/orders-batch-query-bench@v1"), sha256("releases/REL-2026.12.01@v3")
    ]);
    state = {publicSha, ...seed({sourceSha, publicSha, pactSha, pricingSha, contractSha, benchSha, releaseSha})};
  })();

  function option(option_id, label, expected_outcome, risk) { return {option_id, label, expected_outcome, risk}; }

  function seed(h) {
    const cases = [
      {case_id: "CASE-18", zone: "secure", goal: "신규 팀 요금제 출시 준비 — 하위호환 과금 API와 랜딩 실험안 3종", state: "coordinating",
        gates_passed: 0, gates_total: 4, appetite: {max_minutes: 45, spent_minutes: 10}, evidence_secured: true},
      {case_id: "CASE-11", zone: "secure", goal: "주문 조회 p99 480ms 병목 해소 (목표 200ms 이하, 공개 API 불변)", state: "crest_review",
        gates_passed: 0, gates_total: 3, appetite: {max_minutes: 45, spent_minutes: 7}, evidence_secured: true},
      {case_id: "CASE-09", zone: "secure", goal: "인증 토큰 갱신 경합 수정 (에러율 1.2% → 0%)", state: "integrating",
        gates_passed: 2, gates_total: 3, appetite: {max_minutes: 40, spent_minutes: 31}, evidence_secured: true},
      {case_id: "CASE-15", zone: "secure", goal: "레거시 정산 배치 메모리 누수 — 재현 증거 확보 지연", state: "at_risk",
        gates_passed: 0, gates_total: 0, appetite: {max_minutes: 60, spent_minutes: 41}, evidence_secured: false},
      {case_id: "CASE-21", zone: "open", goal: "협업 SaaS 4사 공개 요금표 갱신 (출처 URL 필수)", state: "cell_running",
        gates_passed: 1, gates_total: 2, appetite: {max_minutes: 20, spent_minutes: 6}, evidence_secured: true}
    ];
    const decisions = [
      {decision_id: "dec_20261128_001", case_id: "CASE-18", kind: "provision_seat", risk_tier: "low",
        headline: "표준 직군 배치: Seat 'b2b-marketer' (프리셋 growth-marketer, open 구역)",
        blocking_impact: "승인 전까지 랜딩 카피 브리프 태스크(t3) 대기", ref_id: "sprop_20261128_001",
        tried_and_evidence: ["허브의 외부 조사본 market/competitor-pricing@v2와 공개 예정 기능 요약을 결합할 전담 마케터 Seat가 없음", "구성: Zone=open(사내 코드 차단) · 하네스=agy · 초기 숙련도 0건"],
        options: [option("approve_seat", "(권장) b2b-marketer 배치 승인", "open 구역 Seat 생성, 빈 직무 보관함으로 시작", "초기 숙련도 낮음"),
          option("assign_existing", "기존 리서처(saas-researcher)에게 겸임 지시", "Seat 추가 없음", "리서처 업무 지연")],
        approve_options: ["approve_seat"], system_actions: ["defer", "abort_case"], recommendation: "approve_seat"},
      {decision_id: "dec_20261128_002", case_id: "CASE-18", kind: "declassify", risk_tier: "high",
        headline: "산출물 specs/team-plan-features@v1 비식별 공개본(.public) 반출 승인 요청",
        blocking_impact: "반출 승인 전까지 open 구역 후속 태스크 대기", ref_id: "decl_20261128_002", target_sha256: h.publicSha,
        declassify: {declass_id: "decl_20261128_002", source_uri: "specs/team-plan-features@v1", source_sha256: h.sourceSha,
          target_public_uri: "specs/team-plan-features@v1.public", public_payload: PUBLIC_SUMMARY, public_payload_sha256: h.publicSha,
          producer_seat: "product-designer", producer_archetype: "product-designer"},
        tried_and_evidence: ["자동 스캐너 규칙 4개 통과: secret_tokens, internal_domains, abs_file_paths, code_blocks_over_5_lines", "public_payload_sha256: " + h.publicSha],
        options: [option("approve_public", "(권장) 공개본 허브 게시 승인", "open 뷰에 .public 파생본 등재", "문맥상 비정형 기밀 유무 최종 확인 필요"),
          option("reject_declass", "반출 거절", "외부 공유 차단", "open 구역 태스크 수행 불가")],
        approve_options: ["approve_public"], system_actions: ["defer", "abort_case"], recommendation: "approve_public"},
      {decision_id: "dec_20261128_003", case_id: "CASE-11", kind: "pact_ratify", risk_tier: "medium",
        headline: "헌장 pact_20261128_orders_p99 (rev 1) 비준 요청 — 480ms → 200ms 이하",
        blocking_impact: "비준 전까지 orders-api 격리 Cell 구현(t1_batch_query) 대기", ref_id: "pact_20261128_orders_p99", target_sha256: h.pactSha,
        tried_and_evidence: ["실행 계획 분석: orders_items 단건 루프 조회(N+1)가 전체 지연의 78%(374ms)", "읽기 전용 벤치마크: IN 배치 조회 전환 시 스키마 변경 없이 95ms", "pact_sha256: " + h.pactSha],
        options: [option("approve_pact", "(권장) 배치 조회 전환만 실행", "공개 API·DB 스키마 불변, 즉시 git revert 가능", "아이템 1,000개 초과 주문은 파라미터 분할 필요"),
          option("reject_pact", "헌장 반려 (범위·제약 재수정)", "오르막 조사 복귀", "실행 지연")],
        approve_options: ["approve_pact"], system_actions: ["defer", "abort_case"], recommendation: "approve_pact"}
    ];
    const artifacts = [
      {artifact_uri: "market/competitor-pricing", version: 2, title: "국내외 협업 SaaS 4사 공개 팀 요금제 비교표", origin_zone: "open",
        producer_seat: "saas-researcher", source_case_id: "CASE-16", external_sourced: true, tainted: true, stale: false, sha256: h.pricingSha},
      {artifact_uri: "contracts/billing-tier-api", version: 1, title: "하위호환 팀 요금제 OpenAPI 3.1 계약", origin_zone: "secure",
        producer_seat: "platform-architect", source_case_id: "CASE-18", tainted: false, stale: false, sha256: h.contractSha},
      {artifact_uri: "specs/team-plan-features", version: 1, title: "팀 요금제 기능 명세 (사내)", origin_zone: "secure",
        producer_seat: "product-designer", source_case_id: "CASE-18", tainted: false, stale: false, sha256: h.sourceSha},
      {artifact_uri: "perf/orders-batch-query-bench", version: 1, title: "주문 조회 배치 전환 벤치마크", origin_zone: "secure",
        producer_seat: "orders-api", source_case_id: "CASE-11", tainted: false, stale: true, sha256: h.benchSha},
      {artifact_uri: "releases/REL-2026.12.01", version: 3, title: "v1.8.0 릴리즈·테스트·배포 계획서", origin_zone: "secure",
        producer_seat: "release-coordinator", source_case_id: "", tainted: false, stale: false, sha256: h.releaseSha}
    ];
    const seats = [
      {seat_id: "orders-api", archetype_id: "backend-dev", zone: "secure", delegate: "codex", model: "gpt-5-codex", endpoint_profile: "corp-gateway", repo_id: "orders-service", allowed_namespaces: ["services/orders/**", "perf/**"]},
      {seat_id: "payments-api", archetype_id: "backend-dev", zone: "secure", delegate: "magi", model: "local-qwen", endpoint_profile: "local-ollama", repo_id: "payments-service", allowed_namespaces: ["services/payments/**"]},
      {seat_id: "platform-architect", archetype_id: "architect", zone: "secure", delegate: "claude", model: "claude-private", endpoint_profile: "vpc-bedrock", allowed_namespaces: ["contracts/**", "specs/**"]},
      {seat_id: "release-coordinator", archetype_id: "qa-release", zone: "secure", delegate: "claude", model: "claude-private", endpoint_profile: "vpc-bedrock", allowed_namespaces: ["qa/**", "releases/**"]},
      {seat_id: "saas-researcher", archetype_id: "market-researcher", zone: "open", delegate: "agy", model: "gemini-public", endpoint_profile: "public-gemini", allowed_namespaces: ["market/**"]}
    ];
    const releases = [
      {release: {release_id: "REL-2026.12.01", version: "v1.8.0", title: "팀 요금제 출시 트레인", zone: "secure", state: "testing", release_date: "2026-12-01"},
        readiness: {ready: false, milestones_passed: 2, milestones_total: 4, blockers: [
          "테스트 일정 미통과: 스테이징 통합 시나리오 검증 (pending, 담당: qa-release, 예정: 2026-12-02)",
          "관리자 운영 배포 결정(deploy_approve → approve_deploy, 대상 Release 일치 및 미사용) 미승인"]}},
      {release: {release_id: "REL-2026.11.25", version: "v1.7.2", title: "인증 토큰 갱신 경합 핫픽스", zone: "secure", state: "released", release_date: "2026-11-25"},
        readiness: {ready: true, milestones_passed: 3, milestones_total: 3, blockers: []}}
    ];
    const agents = [
      {delegate: "codex", model_family: "openai-gpt", zone: "secure", state: "healthy", model: "gpt-5-codex", endpoint: "corp-gateway", active_case_id: "CASE-09"},
      {delegate: "claude", model_family: "anthropic-claude", zone: "secure", state: "healthy", model: "claude-private", endpoint: "vpc-bedrock", active_case_id: "CASE-18"},
      {delegate: "magi", model_family: "magi-council", zone: "secure", state: "idle", model: "local-qwen", endpoint: "local-ollama"},
      {delegate: "agy", model_family: "google-gemini", zone: "open", state: "rate_limited", model: "gemini-public", endpoint: "public-gemini", active_case_id: "CASE-21",
        last_error: "429 quota exceeded (가짜 오류)", recovery_hint: "15분 뒤 자동 재시도하거나 결정 수신함에서 다른 하네스로 전환하세요."}
    ];
    return {cases, decisions, artifacts, seats, releases, agents};
  }

  const pending = () => state.decisions.filter(d => !d.resolved);
  const snapshot = items => digest(items.map(d => d.case_id + ":" + d.decision_id + ":" + d.kind).join("\n"));
  const visibleCases = z => state.cases.filter(c => z === "secure" || c.zone === "open");
  const byZone = (list, z, key = "zone") => list.filter(x => z === "secure" || x[key] === "open");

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
  function menus(z) {
    const list = [];
    if (z === "secure") list.push({id: "inbox", title: "결정 수신함", path: "/inbox", badge: pending().length});
    list.push({id: "cases", title: "케이스 상황판", path: "/cases", badge: visibleCases(z).length},
      {id: "hub", title: "공유 산출물 허브", path: "/hub"}, {id: "seats", title: "9대 직군 · Dossier", path: "/seats"},
      {id: "releases", title: "릴리즈 · 배포 관문", path: "/releases"}, {id: "agents", title: "에이전트 가동 상태", path: "/agents"});
    return {zone: z, menus: list};
  }
  function casesFor(z) {
    return visibleCases(z).map(c => {
      const decisions = {};
      for (const d of state.decisions) {
        if (d.case_id !== c.case_id) continue;
        if (z === "open" && d.kind === "declassify") continue; // 서버와 같이 open 구역에는 반출 카드를 내보내지 않습니다.
        decisions[d.decision_id] = d;
      }
      return {...c, decisions};
    });
  }

  const streams = new Set();
  function broadcast() {
    for (const s of streams) {
      try { s.controller.enqueue(enc.encode(`event: state.changed\ndata: {"zone":"${s.zone}"}\n\n`)); } catch { streams.delete(s); }
    }
  }
  function events(z, signal) {
    if (signal?.aborted) return Promise.reject(new DOMException("Aborted", "AbortError"));
    let entry;
    const body = new ReadableStream({
      start(controller) {
        entry = {controller, zone: z};
        streams.add(entry);
        controller.enqueue(enc.encode(`: nerv-demo-stream zone=${z}\n\n`));
        signal?.addEventListener("abort", () => { streams.delete(entry); try { controller.close(); } catch {} });
      },
      cancel() { streams.delete(entry); }
    });
    return Promise.resolve(new Response(body, {status: 200, headers: {"Content-Type": "text/event-stream"}}));
  }

  function resolveDecision(body) {
    const items = pending(), snap = snapshot(items);
    if (body.snapshot_token !== snap)
      return json(409, {error: "inbox queue shifted since snapshot; refresh before resolving", snapshot_token: snap});
    const card = items.find(d => d.decision_id === body.decision_id && d.case_id === body.case_id);
    if (!card) return json(409, {error: "decision is no longer in the inbox"});
    const opt = String(body.option || "");
    if (!card.options.some(o => o.option_id === opt) && !card.system_actions.includes(opt))
      return json(400, {error: `unknown option "${opt}" for decision "${card.decision_id}"`});
    const c = state.cases.find(x => x.case_id === card.case_id);
    let published = false;
    if (opt !== "defer") {
      card.resolved = true;
      card.selected_option = opt;
      if (opt === "abort_case") c.state = "closed";
      else if (card.kind === "pact_ratify") c.state = opt === "approve_pact" ? "cell_running" : "investigating";
      else if (card.kind === "declassify" && opt === "approve_public") {
        state.artifacts.push({artifact_uri: "specs/team-plan-features.public", version: 1, title: "specs/team-plan-features.public",
          origin_zone: "open", producer_seat: "product-designer", source_case_id: card.case_id, tainted: false, stale: false, sha256: state.publicSha});
        published = true;
      } else if (card.kind === "provision_seat" && opt === "approve_seat") {
        state.seats.push({seat_id: "b2b-marketer", archetype_id: "growth-marketer", zone: "open", delegate: "agy", model: "gemini-public",
          endpoint_profile: "public-gemini", allowed_namespaces: ["marketing/team-plan/**"]});
      }
      broadcast();
    }
    const res = {resolved: true, published, decision_id: card.decision_id};
    if (published) res.published_uri = card.declassify.target_public_uri;
    return json(200, res);
  }

  function tokenOf(init) {
    try { return new Headers(init.headers || {}).get("X-Nerv-Token") || ""; } catch { return ""; }
  }
  async function handle(path, params, init) {
    await ready;
    const method = String(init.method || "GET").toUpperCase();
    const role = TOKENS[tokenOf(init).trim()];
    if (!role) return json(401, {error: "missing or invalid session token"});
    if (method !== "GET") {
      if (method !== "POST" || path !== "/api/decisions/resolve") return json(404, {error: "unknown API endpoint"});
      if (role !== "manager") return json(403, {error: "mutation requires secure manager session token"});
      let body;
      try { body = JSON.parse(init.body || "{}"); } catch { return json(400, {error: "invalid JSON body"}); }
      if (!String(body.snapshot_token || "").trim()) return json(400, {error: "snapshot_token is required to prevent TOCTOU queue shifts"});
      return resolveDecision(body);
    }
    if (path === "/api/secure/hub") {
      if (role !== "manager") return json(403, {error: "secure hub requires secure manager privilege"});
      return json(200, {zone: "secure", artifacts: state.artifacts});
    }
    if (path === "/api/open/hub") return json(200, {zone: "open", artifacts: byZone(state.artifacts, "open", "origin_zone")});
    const zr = zoneFor(role, params);
    if (zr.error) return json(zr.status, {error: zr.error});
    const z = zr.zone;
    switch (path) {
      case "/api/menus": return json(200, menus(z));
      case "/api/inbox": {
        if (role !== "manager") return json(403, {error: "manager decision inbox requires secure manager privilege"});
        if (z !== "secure") return json(403, {error: "manager decision inbox requires secure zone"});
        const items = pending();
        return json(200, {snapshot_token: snapshot(items), items});
      }
      case "/api/cases": return json(200, {zone: z, cases: casesFor(z)});
      case "/api/seats": return json(200, {zone: z, seats: byZone(state.seats, z)});
      case "/api/releases": return json(200, {zone: z, releases: state.releases.filter(r => z === "secure" || r.release.zone === "open")});
      case "/api/agents": return json(200, {zone: z, agents: byZone(state.agents, z)});
      case "/api/events": return events(z, init.signal);
      default: return json(404, {error: "unknown API endpoint"});
    }
  }

  const realFetch = window.fetch.bind(window);
  window.fetch = (input, init = {}) => {
    const url = new URL(typeof input === "string" ? input : input.url, location.href);
    let path = url.pathname;
    if (BASE && path.startsWith(BASE + "/api/")) path = path.slice(BASE.length);
    if (url.origin !== location.origin || !path.startsWith("/api/")) return realFetch(input, init);
    return handle(path, url.searchParams, init);
  };

  function decorate() {
    const banner = document.createElement("div");
    banner.id = "demo-banner";
    banner.setAttribute("role", "note");
    banner.textContent = "데모 · 모든 데이터는 가짜이며 실제 NERV 서버·에이전트·토큰과 연결되지 않습니다. 새로고침하면 처음 상태로 돌아갑니다.";
    document.body.prepend(banner);
    const hint = document.querySelector("#login-form .hint");
    if (hint) hint.textContent = "데모 토큰 — 관리자: demo-manager · 열람자(open 구역): demo-viewer";
    const form = document.getElementById("login-form"), connect = document.getElementById("connect"), input = document.getElementById("token");
    if (!form || !connect || !input) return;
    const quick = document.createElement("div");
    quick.className = "demo-quick";
    for (const [label, value] of [["관리자로 체험", "demo-manager"], ["열람자로 체험", "demo-viewer"]]) {
      const button = document.createElement("md-outlined-button");
      button.setAttribute("type", "button");
      button.textContent = label;
      button.addEventListener("click", () => {
        const attempt = tries => {
          if (connect.disabled && tries < 100) { setTimeout(() => attempt(tries + 1), 100); return; }
          input.value = value;
          form.requestSubmit();
        };
        attempt(0);
      });
      quick.append(button);
    }
    connect.after(quick);
  }
  if (document.readyState === "loading") document.addEventListener("DOMContentLoaded", decorate);
  else decorate();
})();
