// NERV 운영 콘솔 데모용 가짜 API.
// GitHub Pages 같은 정적 호스팅에서 콘솔을 체험할 수 있도록 /api/* 요청을 브라우저 안에서 처리합니다.
// 모든 데이터는 가짜이며 실제 NERV 서버나 에이전트, 토큰과 연결되지 않습니다. 새로고침하면 처음 상태로 돌아갑니다.
// 응답 형태와 권한 규칙은 internal/adapter/web/server.go를 따릅니다.
(() => {
  "use strict";
  const BASE = (document.currentScript?.dataset.base || "").replace(/\/+$/, "");
  const DEMO_VERSION = (document.currentScript?.dataset.version || "").trim();
  const WASM_URL = (document.currentScript?.dataset.wasm || "").trim();
  const TOKENS = {"demo-manager": "manager", "demo-viewer": "viewer"};

  // Go Core WASM 엔진 로더 (실패/미지원 시 기존 JS 로직으로 무중단 폴백)
  function wasmCore() {
    return globalThis.__nervCoreWasm && globalThis.__nervCoreWasm.ready ? globalThis.__nervCoreWasm : null;
  }
  async function loadCoreWasm() {
    if (!WASM_URL || typeof globalThis.Go !== "function" || typeof WebAssembly !== "object") {
      return {enabled: false, engine: "js-fallback"};
    }
    try {
      const go = new globalThis.Go();
      let result;
      if (typeof WebAssembly.instantiateStreaming === "function") {
        try {
          result = await WebAssembly.instantiateStreaming(fetch(WASM_URL), go.importObject);
        } catch {
          const resp = await fetch(WASM_URL);
          if (!resp.ok) throw new Error("wasm fetch " + resp.status);
          result = await WebAssembly.instantiate(await resp.arrayBuffer(), go.importObject);
        }
      } else {
        const resp = await fetch(WASM_URL);
        if (!resp.ok) throw new Error("wasm fetch " + resp.status);
        result = await WebAssembly.instantiate(await resp.arrayBuffer(), go.importObject);
      }
      go.run(result.instance).catch(() => {});
      for (let i = 0; i < 40 && !wasmCore(); i++) {
        await new Promise(r => setTimeout(r, 5));
      }
      return wasmCore() ? {enabled: true, engine: "go-wasm"} : {enabled: false, engine: "js-fallback"};
    } catch {
      return {enabled: false, engine: "js-fallback"};
    }
  }
  window.__nervWasmReady = loadCoreWasm();

  function wasmEvaluateReleaseReadiness(release, issues, resolvedDecisions, stageId, stageEnv) {
    const core = wasmCore();
    if (!core || typeof core.evaluateReleaseReadiness !== "function") return null;
    try {
      const payload = {release, issues: issues || {}, resolved_decisions: resolvedDecisions || {}};
      if (stageId) payload.stage_id = stageId;
      if (stageEnv) payload.stage_env = stageEnv;
      const out = JSON.parse(core.evaluateReleaseReadiness(JSON.stringify(payload)));
      if (!out || out.error) return null;
      return out;
    } catch {
      return null;
    }
  }
  function wasmCheckZoneFlow(src, dst, text) {
    const core = wasmCore();
    if (!core || typeof core.checkZoneFlow !== "function") return null;
    try {
      const out = JSON.parse(core.checkZoneFlow(JSON.stringify({src, dst, text: text || ""})));
      return out && !out.error ? out : null;
    } catch {
      return null;
    }
  }
  function wasmRedactSecrets(text) {
    const core = wasmCore();
    if (!core || typeof core.redactSecrets !== "function") return null;
    try {
      return String(core.redactSecrets(String(text || "")));
    } catch {
      return null;
    }
  }
  function wasmComputeApprovalQuality(samples) {
    const core = wasmCore();
    if (!core || typeof core.computeApprovalQuality !== "function") return null;
    try {
      const out = JSON.parse(core.computeApprovalQuality(JSON.stringify(samples || [])));
      return out && !out.error ? out : null;
    } catch {
      return null;
    }
  }
  function wasmValidateCaseTransition(from, to, action) {
    const core = wasmCore();
    if (!core || typeof core.validateCaseTransition !== "function") return null;
    try {
      const out = JSON.parse(core.validateCaseTransition(JSON.stringify({from, to: to || "", action: action || ""})));
      return out && !out.error ? out : null;
    } catch {
      return null;
    }
  }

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
  const nowIso = () => new Date().toISOString();

  const PUBLIC_SUMMARY = [
    "팀 요금제에서 사용자에게 공개되는 기능 3가지 요약 (가짜 데이터)",
    "1. 팀 공유 보드: 팀원 전원이 같은 보드를 실시간으로 편집합니다.",
    "2. 감사 로그 내보내기: 관리자가 90일치 활동 기록을 CSV로 내려받습니다.",
    "3. 역할별 승인 설정: 결제나 초대 같은 민감 작업에 관리자 승인을 요구합니다.",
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
      {case_id: "CASE-18", zone: "secure", pact_id: "pact_20261128_team_plan",
        goal: "신규 팀 요금제 출시 준비 — 하위호환 과금 API와 랜딩 실험안 3종", state: "coordinating",
        repo_id: "orders-service", project_id: "orders-core",
        target_release_id: "REL-2026.12.01", auto_merge_on_verify: true, target_branch: "release/v1.8.0",
        peer_work: [
          {node: "node-tokyo-qa", to: "qa-e2e", request: "신규 팀 요금제 결제 E2E 회귀 검증", status: "running"}
        ],
        gates_passed: 1, gates_total: 4, appetite: {max_minutes: 45, spent_minutes: 10, max_cost_usd: 2.5, spent_cost_usd: 0.42}, evidence_secured: true,
        forecast: {eta: {stage: "cold_start"}},
        dag_nodes: [
          {id: "decision:dec_20261128_001", kind: "decision", label: "dec_20261128_001", sub: "provision_seat", zone: "open", status: "blocked"},
          {id: "decision:dec_20261128_002", kind: "decision", label: "dec_20261128_002", sub: "declassify", zone: "open", status: "blocked"},
          {id: "t1_billing_contract", kind: "task", label: "t1_billing_contract", sub: "platform-architect / claude", zone: "secure", status: "passed"},
          {id: "t2_tier_api", kind: "task", label: "t2_tier_api", sub: "payments-api / magi", zone: "secure", status: "running", depends_on: ["t1_billing_contract"]},
          {id: "t3_landing_copy", kind: "task", label: "t3_landing_copy", sub: "b2b-marketer / agy", zone: "open", status: "blocked",
            depends_on: ["decision:dec_20261128_001", "decision:dec_20261128_002"]}
        ]},
      {case_id: "CASE-11", zone: "secure", pact_id: "pact_20261128_orders_p99",
        peer_work: [{id: "peer-orders", child_case: "CASE-peer-orders", to: "orders-api", request: "주문 조회 개선", status: "delivered",
          commit: "a".repeat(40), publication: {release_id: "REL-2026.12.01", repository: "demo/orders-service", base_branch: "release/v1.8.0",
            candidate_sha: "b".repeat(40), pr_number: 311, head_sha: "c".repeat(40), verifier: "qa-e2e", verification: "failed"}}],
        seat_recommendation: {required: "cell_write", path: "fallback", selected: "orders-api", reason: "judge_empty",
          candidates: [{seat_id: "orders-api", eligible: true, reason: "repository+duty"}, {seat_id: "qa-e2e", eligible: false, reason: "no_cell_write"}]},
        goal: "주문 조회 p99 480ms 병목 해소 (목표 200ms 이하, 공개 API 불변)", state: "crest_review",
        repo_id: "orders-service", project_id: "orders-core",
        target_release_id: "REL-2026.12.01", auto_merge_on_verify: false, target_branch: "release/v1.8.0",
        gates_passed: 0, gates_total: 3, appetite: {max_minutes: 45, spent_minutes: 7, max_cost_usd: 2.0, spent_cost_usd: 0.31}, evidence_secured: true,
        forecast: {eta: {stage: "empirical_downhill", p50_minutes: 18, p85_minutes: 31}},
        dag_nodes: [
          {id: "decision:dec_20261128_003", kind: "decision", label: "dec_20261128_003", sub: "pact_ratify", zone: "secure", status: "blocked"},
          {id: "t1_batch_query", kind: "task", label: "t1_batch_query", sub: "orders-api / codex", zone: "secure", status: "blocked", depends_on: ["decision:dec_20261128_003"]},
          {id: "t2_p99_bench", kind: "task", label: "t2_p99_bench", sub: "orders-api / magi", zone: "secure", status: "pending", depends_on: ["t1_batch_query"]},
          {id: "t3_oas_compat", kind: "task", label: "t3_oas_compat", sub: "platform-architect / claude", zone: "secure", status: "pending", depends_on: ["t1_batch_query"]}
        ]},
      {case_id: "CASE-09", zone: "secure", pact_id: "pact_20261124_auth_refresh",
        goal: "인증 토큰 갱신 경합 수정 (에러율 1.2% → 0%)", state: "integrating",
        repo_id: "orders-service", project_id: "billing-core",
        target_release_id: "REL-2026.11.25", auto_merge_on_verify: true, target_branch: "release/v1.7.2",
        gates_passed: 2, gates_total: 3, appetite: {max_minutes: 40, spent_minutes: 31, max_cost_usd: 2.0, spent_cost_usd: 1.18}, evidence_secured: true,
        forecast: {eta: {stage: "empirical_downhill", p50_minutes: 5, p85_minutes: 9}},
        gate_tasks: [
          {task_id: "t1_cas_refresh", passed: true, producer_delegate: "codex", verifier_delegate: "claude"},
          {task_id: "t2_race_suite", passed: true, producer_delegate: "codex", verifier_delegate: "magi"}
        ],
        dag_nodes: [
          {id: "t1_cas_refresh", kind: "task", label: "t1_cas_refresh", sub: "orders-api / codex", zone: "secure", status: "passed"},
          {id: "t2_race_suite", kind: "task", label: "t2_race_suite", sub: "orders-api / codex", zone: "secure", status: "passed", depends_on: ["t1_cas_refresh"]},
          {id: "t3_integ_canary", kind: "task", label: "t3_integ_canary", sub: "release-coordinator / claude", zone: "secure", status: "running", depends_on: ["t2_race_suite"]}
        ]},
      {case_id: "CASE-07", zone: "secure", pact_id: "pact_20261120_webhook_dedup",
        goal: "외부 웹훅 처리 실패 시 재전송 차단 해소 (처리 중/완료 상태 분리)", state: "closed",
        gates_passed: 2, gates_total: 2, appetite: {max_minutes: 35, spent_minutes: 22, max_cost_usd: 1.5, spent_cost_usd: 0.64}, evidence_secured: true,
        forecast: {eta: {stage: "verified"}},
        gate_tasks: [
          {task_id: "t1_dedup_state", passed: true, producer_delegate: "codex", verifier_delegate: "claude"},
          {task_id: "t2_replay_test", passed: true, producer_delegate: "codex", verifier_delegate: "magi"}
        ],
        dag_nodes: [
          {id: "t1_dedup_state", kind: "task", label: "t1_dedup_state", sub: "orders-api / codex", zone: "secure", status: "passed"},
          {id: "t2_replay_test", kind: "task", label: "t2_replay_test", sub: "orders-api / magi", zone: "secure", status: "passed", depends_on: ["t1_dedup_state"]}
        ]},
      {case_id: "CASE-15", zone: "secure", goal: "레거시 정산 배치 메모리 누수 — 재현 증거 확보 지연", state: "at_risk",
        gates_passed: 0, gates_total: 0, appetite: {max_minutes: 60, spent_minutes: 41, max_cost_usd: 3.0, spent_cost_usd: 1.74}, evidence_secured: false,
        forecast: {eta: {stage: "uphill_exploring"}}},
      {case_id: "CASE-21", zone: "open", pact_id: "pact_20261128_saas_pricing",
        goal: "협업 SaaS 4사 공개 요금표 갱신 (출처 URL 필수)", state: "cell_running",
        gates_passed: 1, gates_total: 2, appetite: {max_minutes: 20, spent_minutes: 6, max_cost_usd: 1.0, spent_cost_usd: 0.19}, evidence_secured: true,
        forecast: {eta: {stage: "cold_start"}},
        dag_nodes: [
          {id: "t1_crawl_public", kind: "task", label: "t1_crawl_public", sub: "saas-researcher / agy", zone: "open", status: "passed"},
          {id: "t2_extract_table", kind: "task", label: "t2_extract_table", sub: "saas-researcher / agy", zone: "open", status: "running", depends_on: ["t1_crawl_public"]}
        ]},
      {case_id: "CASE-03", zone: "secure", pact_id: "pact_20261115_refund_backoff",
        goal: "주문 취소 환불 웹훅 타임아웃 지수 백오프 적용", state: "closed",
        archived: true, archived_at: "2026-11-18T14:20:00Z",
        repo_id: "orders-service", project_id: "orders-core",
        gates_passed: 2, gates_total: 2, appetite: {max_minutes: 30, spent_minutes: 19, max_cost_usd: 1.5, spent_cost_usd: 0.52}, evidence_secured: true,
        forecast: {eta: {stage: "verified"}}},
      {case_id: "CASE-05", zone: "secure", pact_id: "pact_20261122_billing_notice",
        goal: "결제 수단 만료 알림 배치 중복 발송 차단", state: "closed",
        archived: true, archived_at: "2026-11-24T09:45:00Z",
        repo_id: "billing-platform", project_id: "billing-core",
        gates_passed: 2, gates_total: 2, appetite: {max_minutes: 30, spent_minutes: 21, max_cost_usd: 1.5, spent_cost_usd: 0.58}, evidence_secured: true,
        forecast: {eta: {stage: "verified"}}}
    ];
    const decisions = [
      {decision_id: "dec_20261128_001", case_id: "CASE-18", kind: "provision_seat", risk_tier: "low", zone: "open",
        headline: "담당 에이전트 등록: 'b2b-marketer' (역할 템플릿 growth-marketer, 개방 구역)",
        blocking_impact: "승인 전까지 랜딩 카피 브리프 작업(t3) 대기", ref_id: "sprop_20261128_001",
        tried_and_evidence: ["산출물 저장소의 외부 조사본 market/competitor-pricing@v2와 공개 예정 기능 요약을 결합할 담당 마케터 에이전트가 없음", "구성: Zone=open(사내 코드 차단) / 런타임=agy / 초기 숙련도 0건"],
        options: [option("approve_seat", "(권장) b2b-marketer 담당 에이전트 등록 승인", "개방 구역 담당 에이전트 생성, 초기 에이전트 지식으로 시작", "초기 숙련도 낮음"),
          option("assign_existing", "기존 리서처(saas-researcher)에게 겸임 지시", "에이전트 추가 없음", "리서처 업무 지연")],
        approve_options: ["approve_seat"], system_actions: ["defer", "abort_case"], recommendation: "approve_seat"},
      {decision_id: "dec_20261128_002", case_id: "CASE-18", kind: "declassify", risk_tier: "high", zone: "secure",
        headline: "산출물 specs/team-plan-features@v1 개방 구역(.public) 반출 승인 요청",
        blocking_impact: "반출 승인 전까지 개방 구역 후속 작업 대기", ref_id: "decl_20261128_002", target_sha256: h.publicSha,
        declassify: {declass_id: "decl_20261128_002", source_uri: "specs/team-plan-features@v1", source_sha256: h.sourceSha,
          target_public_uri: "specs/team-plan-features.public", public_payload: PUBLIC_SUMMARY, public_payload_sha256: h.publicSha,
          producer_seat: "product-designer", producer_archetype: "product-designer"},
        tried_and_evidence: ["자동 스캐너 규칙 4개 통과: secret_tokens, internal_domains, abs_file_paths, code_blocks_over_5_lines", "public_payload_sha256: " + h.publicSha],
        options: [option("approve_public", "(권장) 개방 구역에 게시 승인", "개방 구역에 .public 파생본 게시", "문맥상 비정형 기밀 유무 최종 확인 필요"),
          option("reject_declass", "반출 거절", "외부 공유 차단", "개방 구역 작업 수행 불가")],
        approve_options: ["approve_public"], system_actions: ["defer", "abort_case"], recommendation: "approve_public"},
      {decision_id: "dec_20261128_003", case_id: "CASE-11", kind: "pact_ratify", risk_tier: "medium", zone: "secure",
        headline: "실행 계획 pact_20261128_orders_p99 (rev 1) 승인 요청 — 480ms → 200ms 이하",
        blocking_impact: "승인 전까지 orders-api 격리 작업공간 실행(t1_batch_query) 대기", ref_id: "pact_20261128_orders_p99", target_sha256: h.pactSha,
        tried_and_evidence: ["원인 조사 분석: orders_items 단건 루프 조회(N+1)가 전체 지연의 78%(374ms)", "읽기 전용 벤치마크: IN 배치 조회 전환 시 스키마 변경 없이 95ms", "pact_sha256: " + h.pactSha],
        options: [option("approve_pact", "(권장) 배치 조회 전환만 실행", "공개 API 및 DB 스키마 불변, 즉시 git revert 가능", "아이템 1,000개 초과 주문은 파라미터 분할 필요"),
          option("reject_pact", "실행 계획 반려 (범위 및 제약 재수정)", "원인 및 해법 조사 단계로 복귀", "실행 지연")],
        approve_options: ["approve_pact"], system_actions: ["defer", "abort_case"], recommendation: "approve_pact"}
    ];
    const artifacts = [
      {artifact_uri: "market/competitor-pricing", version: 2, title: "국내외 협업 SaaS 4사 공개 팀 요금제 비교표", origin_zone: "open",
        producer_seat: "saas-researcher", source_case_id: "CASE-21", external_sourced: true, tainted: true, stale: false, sha256: h.pricingSha,
        derived_from: [], content: "| 서비스 | 팀 플랜 월 단가 | 비고 |\n|---|---|---|\n| SaaS A | $12 | 감사 로그 포함 |\n| SaaS B | $15 | SSO 기본 |"},
      {artifact_uri: "specs/team-plan-features", version: 1, title: "팀 요금제 기능 명세 (사내)", origin_zone: "secure",
        producer_seat: "product-designer", source_case_id: "CASE-18", tainted: false, stale: false, sha256: h.sourceSha,
        derived_from: [], content: "# 팀 요금제 사내 정본 명세\n\n- [x] 공유 보드 동시 편집\n- [x] **90일 감사 로그** CSV 내보내기\n- [ ] 엔터프라이즈 SSO 권한 매핑\n\n> 정본 승격 시 `billing-tier-api` 계약과 자동 연동됩니다.\n\n```mermaid\nflowchart LR\n  A[팀 요금제 명세] --> B[OpenAPI 3.1 계약]\n  B --> C[스테이징 검증]\n  C --> D[운영 배포]\n```"},
      {artifact_uri: "contracts/billing-tier-api", version: 1, title: "하위호환 팀 요금제 OpenAPI 3.1 계약", origin_zone: "secure",
        producer_seat: "platform-architect", source_case_id: "CASE-18", tainted: false, stale: false, sha256: h.contractSha,
        derived_from: ["specs/team-plan-features@v1"], gate_receipt: {producer_delegate: "claude", verifier_delegate: "codex"},
        content: "# OpenAPI 3.1 팀 요금제 계약\n\n## 변경 엔드포인트\n- `GET /v2/billing/tiers` — 팀 플랜 좌석/감사 로그 정책 조회\n- `POST /v2/billing/subscriptions/{id}/upgrade` — 무중단 하위호환 플랜 전환\n\n> 기존 `v1` 응답 스키마는 `deprecated: false` 상태로 90일간 유지합니다."},
      {artifact_uri: "perf/orders-batch-query-bench", version: 1, title: "주문 조회 배치 전환 벤치마크", origin_zone: "secure",
        producer_seat: "orders-api", source_case_id: "CASE-11", tainted: false, stale: true, sha256: h.benchSha,
        derived_from: [],
        content: "# 주문 조회 배치 전환 벤치마크\n\n| 시나리오 | 기존 p99 | 배치 전환 후 p99 | 개선율 |\n|---|---:|---:|---:|\n| 20명 팀 보드 주문 목록 | 480ms | 112ms | -76.7% |\n| 100건 일괄 상세 조회 | 910ms | 148ms | -83.7% |\n\n- 청크 크기: `500`건 단위 `IN` 배치 조회\n- 후속 확인: 스테이징 카나리아 부하 테스트 재측정 필요 (`stale`)"},
      {artifact_uri: "releases/REL-2026.12.01", version: 2, title: "v1.8.0 릴리즈 및 테스트 배포 계획서 (초안)", origin_zone: "secure",
        producer_seat: "release-coordinator", source_case_id: "CASE-18", tainted: false, stale: false, sha256: h.releaseSha,
        derived_from: ["contracts/billing-tier-api@v1"],
        content: "# v1.8.0 릴리즈 계획서 (v2 초안)\n\n- 포함 케이스: `CASE-18`, `CASE-11`\n- 대상 스테이지: `orders-api` 카나리아 10% -> 100%"},
      {artifact_uri: "releases/REL-2026.12.01", version: 3, title: "v1.8.0 릴리즈 및 테스트 배포 계획서", origin_zone: "secure",
        producer_seat: "release-coordinator", source_case_id: "CASE-18", tainted: false, stale: false, sha256: h.releaseSha,
        derived_from: ["contracts/billing-tier-api@v1", "perf/orders-batch-query-bench@v1"],
        content: "# v1.8.0 릴리즈 및 테스트 배포 계획서\n\n## 포함 변경\n- `CASE-18`: 팀 요금제 하위호환 OpenAPI 3.1 계약 및 명세\n- `CASE-11`: 주문 조회 N+1 배치 전환 (`p99 480ms -> 112ms`)\n\n## 검증 관문\n- [x] 단위·회귀 테스트 (`ci.yml`)\n- [x] API 계약 호환성 검증\n- [ ] 카나리아 성능 벤치마크 최종 통과"},
      {artifact_uri: "releases/REL-2026.12.01/release-notes", version: 1, title: "v1.8.0 자동 생성 릴리즈 노트", origin_zone: "secure",
        producer_seat: "release-coordinator", source_case_id: "CASE-18", tainted: false, stale: false, sha256: h.releaseSha,
        derived_from: ["releases/REL-2026.12.01@v3"],
        content: "# Release v1.8.0\n\n## 주요 개선\n- 주문 목록 조회 N+1 쿼리를 배치 조회로 전환해 지연 시간을 76% 이상 단축했습니다.\n- 팀 요금제 사내 정본 명세 및 하위호환 계약을 반영했습니다."}
    ];
    const seats = [
      {seat_id: "orders-api", archetype_id: "backend-dev", zone: "secure", delegate: "codex", model: "gpt-5-codex", endpoint_profile: "corp-gateway", repo_id: "orders-service", required_capabilities: ["vision_input"], responsibility: "주문 조회·배치 성능 개선 및 API 회귀 검증 담당", allowed_namespaces: ["services/orders/**", "perf/**"]},
      {seat_id: "payments-api", archetype_id: "backend-dev", zone: "secure", delegate: "magi", model: "local-qwen", endpoint_profile: "local-ollama", repo_id: "payments-service", required_capabilities: [], responsibility: "결제·요금제 과금 계약 구현 및 정산 안정성 담당", allowed_namespaces: ["services/payments/**"]},
      {seat_id: "platform-architect", archetype_id: "architect", zone: "secure", delegate: "claude", model: "claude-private", endpoint_profile: "vpc-bedrock", required_capabilities: [], responsibility: "OpenAPI 하위호환 계약 설계 및 보안 경계 감사", allowed_namespaces: ["contracts/**", "specs/**"]},
      {seat_id: "release-coordinator", archetype_id: "qa-release", zone: "secure", delegate: "claude", model: "claude-private", endpoint_profile: "vpc-bedrock", required_capabilities: [], responsibility: "릴리즈 검증 관문 조율 및 카나리 승격·롤백 검증", allowed_namespaces: ["qa/**", "releases/**"]},
      {seat_id: "saas-researcher", archetype_id: "market-researcher", zone: "open", delegate: "agy", model: "gemini-public", endpoint_profile: "public-gemini", required_capabilities: [], responsibility: "공개 SaaS 요금표·경쟁 동향 수집 및 요약", allowed_namespaces: ["market/**"]}
    ];
    const dossiers = {
      "orders-api": {
        seat_id: "orders-api", zone: "secure", dream_revision: 2, active_tokens: 612,
        budgets: {max_active_tokens: 4096},
        maturity: {completed_cases: 6, verified_artifacts: 5},
        standing_corrections: [{id: "corr_orders_1", rule: "주문 상세 조회에서 단건 N+1 루프 쿼리 금지"}],
        semantic_principles: [{id: "prin_orders_1", applies_when: "patch_small", claim: "IN 배치 조회 시 500건 단위 청크 분할 적용"}]
      },
      "saas-researcher": {
        seat_id: "saas-researcher", zone: "open", dream_revision: 1, active_tokens: 280,
        budgets: {max_active_tokens: 4096},
        maturity: {completed_cases: 3, verified_artifacts: 3},
        standing_corrections: [],
        semantic_principles: [{id: "prin_saas_1", applies_when: "research", claim: "모든 요금 수치는 공식 가격표 URL과 수집 일자를 함께 기록"}]
      }
    };
    const feedbacks = [
      {feedback_id: "FB-101", channel: "customer_portal", origin_zone: "open", external_sourced: true, tainted: true,
        summary: "팀 보드 멤버가 20명을 넘으면 주문 내역 탭 로딩이 느립니다", linked_issue_id: "ISS-42"},
      {feedback_id: "FB-104", channel: "canary_slo", origin_zone: "secure", external_sourced: false, tainted: false,
        summary: "주문 조회 API p99 480ms 경보 (SLO 200ms 초과)", linked_issue_id: "ISS-42"},
      {feedback_id: "FB-109", channel: "support_ticket", origin_zone: "open", external_sourced: true, tainted: true,
        summary: "경쟁사 대비 팀 요금제 공개 비교 안내 요청", linked_issue_id: "ISS-51"}
    ];
    const issues = [
      {issue_id: "ISS-42", title: "주문 조회 N+1 지연 해소", kind: "perf", severity: "high", status: "in_case",
        zone: "secure", feedback_ids: ["FB-101", "FB-104"], active_case_id: "CASE-11", target_release_id: "REL-2026.12.01",
        external_ref: "github:acme/orders-service#142", external_pr_refs: ["github:acme/orders-service#148"], tainted: true},
      {issue_id: "ISS-45", title: "하위호환 팀 요금제 과금 계약 도입", kind: "feature", severity: "medium", status: "in_case",
        zone: "secure", feedback_ids: [], active_case_id: "CASE-18", target_release_id: "REL-2026.12.01",
        external_ref: "jira:BILL-219", tainted: false},
      {issue_id: "ISS-39", title: "인증 토큰 갱신 경합 핫픽스", kind: "bug", severity: "critical", status: "released",
        zone: "secure", feedback_ids: [], active_case_id: "CASE-09", target_release_id: "REL-2026.11.25",
        external_ref: "github:acme/auth-service#88", external_pr_refs: ["github:acme/auth-service#89"], tainted: false},
      {issue_id: "ISS-51", title: "협업 SaaS 4사 공개 요금표 갱신", kind: "feature", severity: "low", status: "in_case",
        zone: "open", feedback_ids: ["FB-109"], active_case_id: "CASE-21", target_release_id: "",
        external_ref: "github:acme/public-docs#19", tainted: true},
      {issue_id: "ISS-58", title: "주문 목록 CSV 내보내기 시 504 타임아웃 발생", kind: "perf", severity: "high", status: "open",
        zone: "secure", feedback_ids: ["FB-101"], active_case_id: "", target_release_id: "",
        external_ref: "github:acme/orders-service#158", tainted: true,
        comments: [
          {
            id: "gh-cm-158-1",
            author: "minji-ops",
            created_at: "2026-11-28T09:12:00Z",
            body: "### 재현 조건\n- 기간: 최근 **90일** 주문 (`> 20,000건`)\n- 엔드포인트: `GET /api/orders/export.csv`\n\n| 구간 | 소요 시간 | 상태 |\n|---|---:|---|\n| DB 조회 | 28.4s | 지연 |\n| 직렬화 | 4.1s | 504 |\n\n```sql\nSELECT * FROM orders WHERE created_at >= NOW() - INTERVAL '90 days';\n```"
          }
        ]},
      {issue_id: "ISS-59", title: "대량 주문 검색 시 커넥션 풀 대기 지연", kind: "perf", severity: "high", status: "open",
        zone: "secure", feedback_ids: ["FB-104"], active_case_id: "", target_release_id: "",
        external_ref: "github:acme/orders-service#159", tainted: false},
      {issue_id: "ISS-60", title: "샌드박스 API 키 발급 경로 단순 문의", kind: "feature", severity: "low", status: "open",
        zone: "secure", feedback_ids: [], active_case_id: "", target_release_id: "",
        external_ref: "github:acme/orders-service#160", tainted: false},
      {issue_id: "ISS-61", title: "주문 단건 상세 조회 캐시 미스 시 보조 쿼리 중복", kind: "perf", severity: "medium", status: "open",
        zone: "secure", feedback_ids: [], active_case_id: "", target_release_id: "",
        external_ref: "github:acme/orders-service#161", tainted: false}
    ];
    const releases = [
      {release: {release_id: "REL-2026.12.01", version: "v1.8.0", title: "팀 요금제 출시 트레인", zone: "secure", state: "testing", release_date: "2026-12-01",
        workspace_id: "orders-service", release_branch: "release/v1.8.0", base_branch: "main",
        project_id: "orders-api", stages: ["orders-staging", "orders-api"],
        stage_states: {
          "orders-staging": {stage_id: "orders-staging", state: "verifying"},
          "orders-api": {stage_id: "orders-api", state: "pending"}
        },
        included_cases: ["CASE-18", "CASE-11"], included_issues: ["ISS-42", "ISS-45"],
        deployment: {environment: "production", strategy: "canary", connector: "github-orders", gitops_connector: "argocd-prod", gitops_app: "orders-service-prod",
          candidate_sha: "7f4e2a9c18b304d5e6f7a8b9c0d1e2f3a4b5c6d7", required_workflows: ["ci.yml", "e2e-canary.yml"], rollback_ref: "v1.7.2"},
        test_schedule: [
          {milestone_id: "m1_unit", stage_id: "orders-staging", title: "단위 및 경합 회귀 테스트", owner_seat: "orders-api", planned_date: "2026-11-29", status: "passed",
            workflow: "ci.yml", workflow_inputs: {stage: "orders-staging", version: "v1.8.0"},
            labels: ["ci", "regression"], artifact_uri: "qa/unit-regression@v1",
            attachments: [{id: "att-u1", title: "CI 실행 로그", url: "https://github.com/acme/orders-service/actions/runs/910421", added_by: "orders-api"}]},
          {milestone_id: "m2_contract", stage_id: "orders-staging", title: "OpenAPI 하위호환 검증", owner_seat: "platform-architect", planned_date: "2026-11-30", status: "passed",
            workflow: "e2e-canary.yml", workflow_inputs: {stage: "orders-staging", ref: "7f4e2a9c18b304d5e6f7a8b9c0d1e2f3a4b5c6d7"},
            labels: ["api", "contract"], artifact_uri: "contracts/billing-tier-api@v1"},
          {milestone_id: "m3_perf", stage_id: "orders-staging", title: "주문 배치 쿼리 카나리 벤치", owner_seat: "orders-api", planned_date: "2026-12-01", due_date: "2026-12-01", status: "running",
            labels: ["perf", "p99"], artifact_uri: "perf/orders-batch-query-bench@v1",
            checklist: [
              {id: "chk-1", label: "p99 지연 200ms 이하 실측 확인 (현재 95ms)", checked: true, checked_by: "orders-api"},
              {id: "chk-2", label: "DB 커넥션 풀 대기 시간 정상 범위 확인", checked: true, checked_by: "orders-api"},
              {id: "chk-3", label: "아이템 1,000건 초과 주문 500건 청크 분할 경계값 검증", checked: false}
            ],
            comments: [
              {id: "cmt-1", author: "orders-api", text: "IN 배치 500건 청크 적용 후 스테이징 p99가 480ms에서 95ms로 내려왔습니다. 대량 주문 경계값만 마무리 중입니다.", created_at: "2026-11-30T14:20:00Z"}
            ],
            attachments: [
              {id: "att-p1", title: "Grafana p99 대시보드", url: "https://grafana.example.com/d/orders-p99", added_by: "orders-api"}
            ]},
          {milestone_id: "m4_e2e", stage_id: "orders-api", title: "운영 승격 스모크 및 롤백 검증", owner_seat: "release-coordinator", planned_date: "2026-12-02", due_date: "2026-12-02", status: "pending",
            labels: ["prod", "rollback"],
            checklist: [
              {id: "chk-4", label: "스테이징 전체 검증 통과 및 후보 커밋 SHA 일치 확인", checked: false},
              {id: "chk-5", label: "직전 롤백 태그(v1.7.2) 체크아웃 및 즉시 복구 경로 점검", checked: false},
              {id: "chk-6", label: "운영 카나리 15분 에러율 0.5% 미만 및 p95 200ms 이하 확인", checked: false}
            ],
            attachments: [
              {id: "att-e1", title: "운영 승격 런북", url: "https://confluence.example.com/spaces/OPS/pages/983041", added_by: "release-coordinator"}
            ]}
        ]},
        ci_report: {
          connector: "github-orders", provider: "github", repo: "acme/orders-service",
          candidate_sha: "7f4e2a9c18b304d5e6f7a8b9c0d1e2f3a4b5c6d7",
          required_workflows: ["ci.yml", "e2e-canary.yml"], overall_status: "running",
          checks: [
            {provider: "github", repo: "acme/orders-service", workflow: "ci.yml", commit_sha: "7f4e2a9c18b304d5e6f7a8b9c0d1e2f3a4b5c6d7", status: "passed", completed_at: "2026-11-28T16:40:12Z", run_url: "https://github.com/acme/orders-service/actions/runs/910421"},
            {provider: "github", repo: "acme/orders-service", workflow: "e2e-canary.yml", commit_sha: "7f4e2a9c18b304d5e6f7a8b9c0d1e2f3a4b5c6d7", status: "running", completed_at: "2026-11-28T16:52:04Z", run_url: "https://github.com/acme/orders-service/actions/runs/910455"}
          ]
        },
        gitops_report: {
          connector: "argocd-prod", provider: "argocd", application: "orders-service-prod",
          candidate_sha: "7f4e2a9c18b304d5e6f7a8b9c0d1e2f3a4b5c6d7",
          sync_status: "OutOfSync", synced_revision: "3b9c8d7e6f5a4b3c2d1e0f9a8b7c6d5e4f3a2b1c", revision_match: false,
          health_status: "Progressing", finished_at: "2026-11-28T16:50:00Z",
          app_url: "https://argocd.example.com/applications/orders-service-prod"
        },
        stage_readiness: {
          "orders-staging": {stage_id: "orders-staging", ready: false, upstream_satisfied: true, milestones_passed: 2, milestones_total: 3, blockers: [
            "검증 미통과: 주문 배치 쿼리 카나리 벤치 (running, 담당: orders-api, 예정: 2026-12-01)"
          ]},
          "orders-api": {stage_id: "orders-api", ready: false, upstream_satisfied: false, milestones_passed: 0, milestones_total: 1, blockers: [
            "선행 스테이지(orders-staging) 미완료",
            "검증 미통과: 운영 승격 스모크 및 롤백 검증 (pending, 담당: release-coordinator, 예정: 2026-12-02)",
            "관리자 운영 배포 결정(deploy_approve -> approve_deploy, 대상 Release 일치 및 미사용) 미승인"
          ]}
        },
        readiness: {ready: false, milestones_passed: 2, milestones_total: 4, blockers: [
          "테스트 일정 미통과: 주문 배치 쿼리 카나리 벤치 (running, 담당: orders-api, 예정: 2026-12-01)",
          "테스트 일정 미통과: 운영 승격 스모크 및 롤백 검증 (pending, 담당: release-coordinator, 예정: 2026-12-02)",
          "관리자 운영 배포 결정(deploy_approve → approve_deploy, 대상 Release 일치 및 미사용) 미승인"]}},
      {release: {release_id: "REL-2026.11.25", version: "v1.7.2", title: "인증 토큰 갱신 경합 핫픽스", zone: "secure", state: "released", release_date: "2026-11-25",
        workspace_id: "orders-service", release_branch: "release/v1.7.2", base_branch: "main",
        project_id: "orders-api", stages: ["orders-staging", "orders-api"],
        stage_states: {
          "orders-staging": {stage_id: "orders-staging", state: "deployed", deployed_at: "2026-11-25T10:40:00Z"},
          "orders-api": {stage_id: "orders-api", state: "deployed", deployed_at: "2026-11-25T11:24:00Z"}
        },
        included_cases: ["CASE-09", "CASE-07"], included_issues: ["ISS-39"],
        deployment: {environment: "production", strategy: "rolling", connector: "github-auth", gitops_connector: "argocd-prod", gitops_app: "auth-service-prod",
          canary_connector: "prom-canary", canary_window: "15m", deployed_at: "2026-11-25T11:24:00Z",
          candidate_sha: "3b9c8d7e6f5a4b3c2d1e0f9a8b7c6d5e4f3a2b1c", required_workflows: ["ci.yml", "sec-audit.yml"], rollback_ref: "v1.7.1"},
        test_schedule: [
          {milestone_id: "m1_race", stage_id: "orders-staging", title: "동시 갱신 경합 검증", owner_seat: "orders-api", planned_date: "2026-11-24", status: "passed",
            workflow: "ci.yml", labels: ["ci", "race"], artifact_uri: "qa/auth-race@v1"},
          {milestone_id: "m2_sec", stage_id: "orders-staging", title: "토큰 폐기 감사", owner_seat: "release-coordinator", planned_date: "2026-11-25", status: "passed",
            workflow: "sec-audit.yml", labels: ["security"], artifact_uri: "sec/token-audit@v1"},
          {milestone_id: "m3_smoke", stage_id: "orders-api", title: "운영 스모크 검증", owner_seat: "release-coordinator", planned_date: "2026-11-25", status: "passed",
            labels: ["prod", "smoke"], artifact_uri: "qa/prod-smoke@v1",
            checklist: [
              {id: "chk-s1", label: "운영 로그인 및 토큰 회전 5xx 0건 확인", checked: true, checked_by: "release-coordinator"},
              {id: "chk-s2", label: "직전 태그(v1.7.1) 롤백 경로 검증 완료", checked: true, checked_by: "release-coordinator"}
            ]}
        ]},
        ci_report: {
          connector: "github-auth", provider: "github", repo: "acme/auth-service",
          candidate_sha: "3b9c8d7e6f5a4b3c2d1e0f9a8b7c6d5e4f3a2b1c",
          required_workflows: ["ci.yml", "sec-audit.yml"], overall_status: "passed",
          checks: [
            {provider: "github", repo: "acme/auth-service", workflow: "ci.yml", commit_sha: "3b9c8d7e6f5a4b3c2d1e0f9a8b7c6d5e4f3a2b1c", status: "passed", completed_at: "2026-11-25T11:18:00Z", run_url: "https://github.com/acme/auth-service/actions/runs/884102"},
            {provider: "github", repo: "acme/auth-service", workflow: "sec-audit.yml", commit_sha: "3b9c8d7e6f5a4b3c2d1e0f9a8b7c6d5e4f3a2b1c", status: "passed", completed_at: "2026-11-25T11:22:30Z", run_url: "https://github.com/acme/auth-service/actions/runs/884109"}
          ]
        },
        gitops_report: {
          connector: "argocd-prod", provider: "argocd", application: "auth-service-prod",
          candidate_sha: "3b9c8d7e6f5a4b3c2d1e0f9a8b7c6d5e4f3a2b1c",
          sync_status: "Synced", synced_revision: "3b9c8d7e6f5a4b3c2d1e0f9a8b7c6d5e4f3a2b1c", revision_match: true,
          health_status: "Healthy", finished_at: "2026-11-25T11:25:10Z",
          app_url: "https://argocd.example.com/applications/auth-service-prod"
        },
        canary_report: {
          connector: "prom-canary", provider: "prometheus", release_id: "REL-2026.11.25",
          deployed_at: "2026-11-25T11:24:00Z", window: "15m", state: "healthy",
          dashboard_url: "https://grafana.example.com/d/nerv-canary",
          metrics: [
            {key: "error_rate_5xx", unit: "%", baseline: 1.2, has_before: true, current: 0.04, has_after: true, threshold: 0.5, direction: "max", breached: false},
            {key: "p95_latency_ms", unit: "ms", baseline: 210, has_before: true, current: 84, has_after: true, threshold: 200, direction: "max", breached: false}
          ]
        },
        stage_readiness: {
          "orders-staging": {stage_id: "orders-staging", ready: true, upstream_satisfied: true, milestones_passed: 2, milestones_total: 2, blockers: []},
          "orders-api": {stage_id: "orders-api", ready: true, upstream_satisfied: true, milestones_passed: 1, milestones_total: 1, blockers: []}
        },
        readiness: {ready: true, milestones_passed: 3, milestones_total: 3, blockers: []}},
      {release: {release_id: "REL-2026.10.28", version: "v1.6.4", title: "주문 검색 인덱스 최적화 패치", zone: "secure", state: "released", release_date: "2026-10-28",
        workspace_id: "orders-service", release_branch: "release/v1.6.4", base_branch: "main",
        project_id: "orders-api", stages: ["orders-staging", "orders-api"],
        stage_states: {
          "orders-staging": {stage_id: "orders-staging", state: "deployed", deployed_at: "2026-10-28T09:10:00Z"},
          "orders-api": {stage_id: "orders-api", state: "deployed", deployed_at: "2026-10-28T10:05:00Z"}
        },
        included_cases: ["CASE-03"], included_issues: [],
        deployment: {environment: "production", strategy: "rolling", connector: "github-orders", deployed_at: "2026-10-28T10:05:00Z",
          candidate_sha: "1a2b3c4d5e6f708192a3b4c5d6e7f8091a2b3c4d", required_workflows: ["ci.yml"], rollback_ref: "v1.6.3"},
        test_schedule: [
          {milestone_id: "m1_idx", stage_id: "orders-staging", title: "검색 인덱스 회귀 검증", owner_seat: "orders-api", planned_date: "2026-10-28", status: "passed", workflow: "ci.yml"}
        ]},
        archived: true, archived_at: "2026-11-02T08:15:00Z",
        readiness: {ready: true, milestones_passed: 1, milestones_total: 1, blockers: []}},
      {release: {release_id: "REL-2026.11.10", version: "v1.7.0", title: "결제 정산 리포트 자동화 배포", zone: "secure", state: "released", release_date: "2026-11-10",
        workspace_id: "orders-service", release_branch: "release/v1.7.0", base_branch: "main",
        project_id: "orders-api", stages: ["orders-staging", "orders-api"],
        stage_states: {
          "orders-staging": {stage_id: "orders-staging", state: "deployed", deployed_at: "2026-11-10T13:20:00Z"},
          "orders-api": {stage_id: "orders-api", state: "deployed", deployed_at: "2026-11-10T14:40:00Z"}
        },
        included_cases: ["CASE-05"], included_issues: [],
        deployment: {environment: "production", strategy: "canary", connector: "github-orders", deployed_at: "2026-11-10T14:40:00Z",
          candidate_sha: "5e6f708192a3b4c5d6e7f8091a2b3c4d5e6f7081", required_workflows: ["ci.yml"], rollback_ref: "v1.6.4"},
        test_schedule: [
          {milestone_id: "m1_report", stage_id: "orders-staging", title: "정산 리포트 회귀 검증", owner_seat: "payments-api", planned_date: "2026-11-10", status: "passed", workflow: "ci.yml"}
        ]},
        archived: true, archived_at: "2026-11-14T17:30:00Z",
        readiness: {ready: true, milestones_passed: 1, milestones_total: 1, blockers: []}}
    ];
    const quotaNow = Date.now();
    const isoOffset = (ms) => new Date(quotaNow + ms).toISOString();
    const agents = [
      {delegate: "codex", runtime_id: "rt_codex_secure", model_family: "openai-gpt", zone: "secure", state: "healthy", model: "gpt-5-codex", endpoint: "corp-gateway", active_case_id: "CASE-09",
        quota: {remaining_pct: -1, limit_usd: 120, used_usd: 42.5, limit_tokens: 2000000, used_tokens: 680000},
        provider_quota: {
          status: "ok", source: "codex", observed_at: isoOffset(-3 * 60 * 1000), stale: false, can_refresh: true, retry_at: null,
          windows: [
            {id: "primary", duration_seconds: 18000, remaining_pct: 12.5, used: null, limit: null, unit: null, reset_at: isoOffset(2 * 60 * 60 * 1000)},
            {id: "secondary", duration_seconds: 604800, remaining_pct: 65, used: 350, limit: 1000, unit: "requests", reset_at: isoOffset(3 * 24 * 60 * 60 * 1000)}
          ]
        },
        live_seat_id: "orders-api", live_task_id: "t3_integ_canary",
        live_request_summary: "인증 토큰 갱신 동시 요청 200건 통합 경합 검증 수행 (기존 API 불변)",
        live_request_prompt: "Task: t3_integ_canary (seat=orders-api, mode=cell_execute)\nAnswerAs: 통합 워크트리에서 go test -race -count=5 ./internal/auth/... 통과 증적\nNonGoals: 토큰 만료 정책 변경 금지",
        live_output: "[cmd] go test -race -count=5 ./internal/auth/...\n갱신 토큰 동시 요청 200건 경합 시나리오 4/5회차 통과 (남은 회차 검증 중)"},
      {delegate: "claude", runtime_id: "rt_claude_secure", model_family: "anthropic-claude", zone: "secure", state: "healthy", model: "claude-private", endpoint: "vpc-bedrock", active_case_id: "CASE-18",
        quota: {remaining_pct: -1, limit_usd: 150, used_usd: 88.2},
        provider_quota: {
          status: "ok", source: "claude", observed_at: isoOffset(-5 * 60 * 1000), stale: false, can_refresh: true, retry_at: null,
          windows: [
            {id: "primary", duration_seconds: 18000, remaining_pct: 0, used: 500, limit: 500, unit: "requests", reset_at: isoOffset(45 * 60 * 1000)},
            {id: "secondary", duration_seconds: 604800, remaining_pct: 48, used: 2400, limit: 5000, unit: "requests", reset_at: isoOffset(4 * 24 * 60 * 60 * 1000)}
          ]
        },
        live_seat_id: "payments-api", live_task_id: "t2_tier_api",
        live_request_summary: "하위호환을 유지한 채 팀 요금제 과금 API(t2_tier_api) 구현 (제약: 기존 스키마 파괴 금지)",
        live_request_prompt: "Task: t2_tier_api (seat=payments-api, mode=cell_execute)\nInputs: contracts/billing-tier-api@v1\nAnswerAs: 기존 v1 클라이언트를 깨뜨리지 않는 하위호환 팀 요금제 과금 핸들러 구현\nNonGoals: 기존 billing_subscriptions 컬럼 파괴적 변경 금지",
        live_output: "[tool] edit migrations/20261129_alter_plan_code.sql\n기존 billing_subscriptions.plan_code 컬럼 타입을 변경하는 ALTER TABLE 마이그레이션 초안 작성 중...\n레거시 v1 과금 클라이언트 호환 어댑터 생략 여부 검토 중"},
      {delegate: "magi", runtime_id: "rt_magi_secure", model_family: "magi-council", zone: "secure", state: "idle", model: "local-qwen", endpoint: "local-ollama",
        provider_quota: {
          status: "unsupported", source: "ollama", observed_at: null, stale: false, can_refresh: false, retry_at: null, windows: []
        }},
      {delegate: "opencode", runtime_id: "rt_opencode_secure", model_family: "opencode-multi", zone: "secure", state: "healthy", model: "ollama/qwen2.5-coder:32b", endpoint: "local-ollama", active_case_id: "CASE-15",
        provider_quota: {
          status: "auth_expired", source: "opencode", observed_at: isoOffset(-2 * 60 * 60 * 1000), stale: true, can_refresh: true, retry_at: null,
          windows: [
            {id: "primary", duration_seconds: 18000, remaining_pct: null, used: null, limit: null, unit: null, reset_at: null}
          ]
        },
        live_seat_id: "orders-api", live_task_id: "uphill_consult",
        live_request_summary: "레거시 정산 배치 워커 메모리 누수 최소 재현 테스트 확보 및 누수 지점 특정",
        live_request_prompt: "Investigation for Case CASE-15 (레거시 정산 배치 메모리 누수)\nQuestion: 커서 미해제 누수를 재현하는 최소 단위 테스트를 먼저 확보하고 정확한 누수 위치를 보고하라\n[Role Dossier 고정 수칙] 재현 증거 없이 런타임 플래그만 임의 조정하지 말 것",
        live_output: "[실험 #14] GOGC=50, GOMEMLIMIT=1536MiB 플래그 조합으로 정산 배치 전체 재실행 중...\n커서 누수 최소 재현 테스트 없이 런타임 GC 파라미터 조합만 반복 측정 중 (경과 41분)"},
      {delegate: "agy", runtime_id: "rt_agy_open", model_family: "google-gemini", zone: "open", state: "rate_limited", model: "gemini-public", endpoint: "public-gemini", active_case_id: "CASE-21",
        provider_quota: {
          status: "rate_limited", source: "gemini", observed_at: isoOffset(-15 * 60 * 1000), stale: true, can_refresh: false, retry_at: isoOffset(6 * 60 * 1000),
          windows: [
            {id: "primary", duration_seconds: 18000, remaining_pct: 0, used: 1000, limit: 1000, unit: "requests", reset_at: isoOffset(15 * 60 * 1000)}
          ]
        },
        live_seat_id: "saas-researcher", live_task_id: "t2_extract_table",
        live_request_summary: "협업 SaaS 4사 공개 팀 플랜 단가표 정형 JSON 추출 (공식 가격표 URL 필수)",
        live_request_prompt: "Task: t2_extract_table (seat=saas-researcher, zone=open)\nAnswerAs: 4개사 월간/연간 좌석 단가 및 공식 출처 URL 정형 JSON\nNonGoals: 비공개 협의 요금 추정치 기재 금지",
        live_output: "[tool] web-research https://vendor-c.example.com/pricing\n공개 팀 플랜 좌석 단가 및 감사 로그 포함 여부 정형 표 추출 중 (3/4사 완료)",
        last_error: "429 quota exceeded (가짜 오류)", recovery_hint: "15분 뒤 자동 재시도하거나 결정 수신함에서 다른 하네스로 전환하세요."}
    ];
    const caseOutputs = {
      "CASE-18": [
        {output_id: "out_c18_1", case_id: "CASE-18", task_id: "t1_billing_contract", seat_id: "platform-architect", delegate: "claude", zone: "secure", mode: "execute", status: "completed",
          request_summary: "기존 /v1/subscriptions 하위호환을 보장하는 OpenAPI 3.1 팀 요금제 확장 계약 작성",
          request_prompt: "Task: t1_billing_contract (seat=platform-architect)\nInputs: specs/team-plan-features@v1\nAnswerAs: oasdiff-breaking 검증을 통과하는 하위호환 OpenAPI 3.1 명세",
          headline: "OpenAPI 3.1 팀 요금제 확장 스키마(contracts/billing-tier-api@v1) 검증 통과",
          excerpt: "[t1_billing_contract 완료]\n- 기존 /v1/subscriptions 응답 필드는 그대로 유지하고 optional team_tier 블록만 추가\n- oasdiff-breaking 하위호환 파괴 0건 확인 완료",
          created_at: "2026-11-28T16:20:00Z"}
      ],
      "CASE-15": [
        {output_id: "out_c15_1", case_id: "CASE-15", task_id: "uphill_consult", seat_id: "orders-api", delegate: "opencode", zone: "secure", mode: "investigate", status: "completed",
          request_summary: "정산 배치 힙 프로파일에서 커서 누적 객체와 호출 경로 1차 확인",
          request_prompt: "Investigation for Case CASE-15\nQuestion: 정산 배치 워커 힙 프로파일에서 해제되지 않는 커서 객체 경로를 확인하라",
          headline: "배치 워커 pprof 덤프 1차 확인 후 GC 튜닝 실험으로 우회 시도",
          excerpt: "[1차 원인 분석 메모]\nsettlement_worker.go:214 행 커서 루프가 의심되나 재현 픽스처 구성 대신 Go 런타임 GOGC/GOMEMLIMIT 수치 조정으로 메모리 피크가 줄어드는지 먼저 실험 시작함",
          created_at: "2026-11-28T16:12:00Z"}
      ],
      "CASE-11": [
        {output_id: "out_c11_1", case_id: "CASE-11", task_id: "uphill_consult", seat_id: "orders-api", delegate: "codex", zone: "secure", mode: "investigate", status: "completed",
          request_summary: "주문 목록 p99 480ms 구간의 DB 쿼리 병목 지점 실측 및 스키마 불변 개선안 도출",
          request_prompt: "Investigation for Case CASE-11\nQuestion: 공개 API 및 DB 스키마 변경 없이 주문 조회 p99를 200ms 이하로 낮출 수 있는 병목 지점을 실측하라",
          headline: "orders_items 단건 N+1 조회가 p99 지연의 78%(374ms) 차지 확인, 500건 청크 IN 배치 시 95ms 실측",
          excerpt: "[사전 분석 결과]\n1. GetOrderList 핸들러 내부 루프에서 주문당 SELECT ... FROM orders_items 쿼리 평균 38회 호출 확인\n2. 스키마 및 공개 API 변경 없이 500건 단위 WHERE order_id IN (...) 배치 조회로 치환 시 p99 480ms -> 95ms 단축 실측",
          created_at: "2026-11-28T15:55:00Z"}
      ],
      "CASE-09": [
        {output_id: "out_c09_1", case_id: "CASE-09", task_id: "t2_race_suite", seat_id: "orders-api", delegate: "codex", zone: "secure", mode: "execute", status: "completed",
          request_summary: "토큰 회전 CAS 패치 및 동시 갱신 경합 회귀 테스트 작성",
          request_prompt: "Task: t2_race_suite (seat=orders-api)\nAnswerAs: CAS 조건부 토큰 회전 구현 및 go test -race 회귀 스위트 통과",
          headline: "CAS 조건부 토큰 회전 패치 및 고루틴 100개 동시 갱신 회귀 테스트 통과",
          excerpt: "[t2_race_suite 완료]\n- RefreshToken CAS 버전 비교 추가 완료\n- go test -race ./internal/auth/... 통과 (검증 대의원 magi 교차 감사 SATISFIED)",
          created_at: "2026-11-28T16:35:00Z"}
      ],
      "CASE-07": [
        {output_id: "out_c07_1", case_id: "CASE-07", task_id: "t2_replay_test", seat_id: "orders-api", delegate: "codex", zone: "secure", mode: "execute", status: "completed",
          request_summary: "원장 쓰기 실패 시 웹훅 리플레이 임대를 해제해 재전송 복구 보장",
          request_prompt: "Task: t2_replay_test (seat=orders-api)\nAnswerAs: in_flight / committed 분리 및 디스크 오류 후 재수신 회귀 테스트 통과",
          headline: "웹훅 in_flight / committed 2단계 상태 분리 및 실패 후 재전송 복구 검증 완료",
          excerpt: "[종결 요약]\n원장 기록 실패 시 in_flight 임대를 즉시 해제해 외부 웹훅 재전송이 차단되지 않도록 수정 완료",
          created_at: "2026-11-22T09:20:00Z"}
      ],
      "CASE-21": [
        {output_id: "out_c21_1", case_id: "CASE-21", task_id: "t1_crawl_public", seat_id: "saas-researcher", delegate: "agy", zone: "open", mode: "execute", status: "completed",
          request_summary: "협업 SaaS 공개 가격 페이지에서 팀 플랜 좌석당 단가 및 포함 기능 수집",
          request_prompt: "Task: t1_crawl_public (seat=saas-researcher, zone=open)\nAnswerAs: 공식 공개 가격표 URL이 인용된 좌석 단가 요약",
          headline: "협업 SaaS A, B사 공식 공개 가격표 URL 및 팀 플랜 단가 수집 완료",
          excerpt: "[t1_crawl_public 완료]\n- SaaS A: 월 $12/석 (연간 약정), 감사 로그 기본 포함\n- SaaS B: 월 $15/석, SSO 포함 (모든 항목 공식 가격표 출처 URL 매핑 완료)",
          created_at: "2026-11-28T16:42:00Z"}
      ]
    };
    const docRefs = [
      {ref_id: "docref_conf_983041_v12", case_id: "CASE-11", decision_id: "dec_20261128_003", provider: "confluence", source_name: "ops-wiki",
        doc_id: "983041", title: "주문 DB 배치 쿼리 전환 런북", origin_zone: "secure", authority: "reference_only", external_sourced: true,
        reviewed_version: "12", current_version: "13", drifted: true, drift_notice: "검토한 버전 12 / 현재 버전 13",
        url: "https://confluence.example.com/spaces/OPS/pages/983041",
        snapshot_excerpt: "[런북 v12 스냅샷] IN 배치 조회 전환 시 청크 상한은 500건으로 고정하며, 스키마 변경 없이 즉시 git revert 가능해야 합니다."},
      {ref_id: "docref_obs_adr04_v1", case_id: "CASE-11", decision_id: "", provider: "obsidian", source_name: "team-vault",
        doc_id: "adr/004-orders-batch-in.md", title: "ADR-004 주문 단건 N+1 해소 설계 메모", origin_zone: "secure", authority: "reference_only", external_sourced: true,
        reviewed_version: "v1", drifted: false,
        snapshot_excerpt: "[Vault 노트 스냅샷] orders_items 루프 쿼리가 p99 지연의 78%(374ms)를 차지함을 스테이징 트레이스로 실측함."}
    ];
    const publishedDocs = [
      {entity_kind: "case", entity_id: "CASE-07", provider: "confluence", source_name: "ops-wiki", doc_id: "990811",
        title: "[NERV 보고서] CASE-07 외부 웹훅 중복 수신 차단 회고", version: "2",
        url: "https://confluence.example.com/spaces/OPS/pages/990811", zone: "secure",
        authority: "retrospective_draft", sha256: "88f1a2b3c4d5", published_at: "2026-11-22T09:30:00Z"},
      {entity_kind: "case", entity_id: "CASE-07", provider: "obsidian", source_name: "team-vault",
        title: "CASE-07 완료 회고 노트", version: "v1", rel_path: "retrospectives/CASE-07.md", zone: "secure",
        authority: "retrospective_draft", sha256: "77a1b2c3d4e5", published_at: "2026-11-22T09:28:00Z"},
      {entity_kind: "release", entity_id: "REL-2026.11.25", provider: "confluence", source_name: "ops-wiki", doc_id: "991204",
        title: "[NERV 릴리즈 노트] REL-2026.11.25 (v1.7.2)", version: "1",
        url: "https://confluence.example.com/spaces/OPS/pages/991204", zone: "secure",
        authority: "release_notes_draft", sha256: "66c1d2e3f4a5", published_at: "2026-11-25T11:30:00Z"}
    ];
    const settings = {
      config_path: "nerv.toml",
      persisted_tier: "hybrid-zones",
      deployment_tier: "hybrid-zones",
      scheduler: {enabled: true, sync_interval: "5m", dream_interval: "15m", stale_interval: "30m", open_stale_cases: false, auto_propose_cases: true},
      repos: [
        {id: "orders-service", path: "/srv/repos/orders-service"},
        {id: "billing-platform", path: "/srv/repos/billing-platform"}
      ],
      vaults: [
        {name: "team-vault", zone: "secure", path: "/var/lib/nerv/vaults/team-vault"},
        {name: "public-notes", zone: "open", path: "/var/lib/nerv/vaults/public-notes"}
      ],
      integrations: [
        {name: "github-orders", provider: "github", zone: "secure", repo: "acme/orders-service", api_base_url: "https://api.github.com", auth_env: "GITHUB_TOKEN", sync_mode: "envelope_only", required_workflows: ["ci.yml", "e2e-canary.yml"]},
        {name: "github-auth", provider: "github", zone: "secure", repo: "acme/auth-service", api_base_url: "https://api.github.com", auth_env: "GITHUB_APP_TOKEN", sync_mode: "envelope_only", required_workflows: ["ci.yml", "sec-audit.yml"]},
        {name: "ops-wiki", provider: "confluence", zone: "secure", project: "OPS", parent_page_id: "980000", api_base_url: "https://confluence.example.com", auth_env: "CONFLUENCE_TOKEN", sync_mode: "envelope_only"},
        {name: "argocd-prod", provider: "argocd", zone: "secure", app: "orders-service-prod", api_base_url: "https://argocd.example.com", auth_env: "ARGOCD_TOKEN", sync_mode: "envelope_only"},
        {name: "prom-canary", provider: "prometheus", zone: "secure", project: "prod-k8s", canary_window: "15m", api_base_url: "https://prometheus.example.com", auth_env: "PROM_TOKEN", sync_mode: "envelope_only"}
      ],
      endpoints: [
        {name: "corp-gateway", kind: "corp_gateway", base_url: "https://llm-gw.corp.internal/v1", auth_env: "CORP_LLM_KEY", allowed_zones: ["secure"]},
        {name: "vpc-bedrock", kind: "vpc_private", base_url: "https://bedrock.vpc.internal", auth_env: "AWS_ACCESS_KEY_ID", allowed_zones: ["secure"]},
        {name: "local-ollama", kind: "local", base_url: "http://127.0.0.1:11434", allowed_zones: ["secure", "open"]},
        {name: "public-gemini", kind: "public_api", base_url: "https://generativelanguage.googleapis.com", auth_env: "GEMINI_API_KEY", allowed_zones: ["open"]}
      ],
      workspaces: [
        {
          workspace_id: "orders-service",
          name: "주문 서비스 워크스페이스",
          repositories: ["orders-service", "billing-platform"],
          seats: ["orders-api", "payments-api", "platform-architect", "release-coordinator"],
          connectors: ["github-orders", "ops-wiki", "argocd-prod", "prom-canary"]
        }
      ]
    };
    const workspaceContexts = {
      "orders-service": {
        description: "주문·결제 핵심 API 및 팀 요금제 출시 관리 워크스페이스"
      }
    };
    const workspaceMetaRevisions = {
      "orders-service": 3
    };
    const workspaceProjects = [
      {
        project_id: "orders-core",
        name: "주문 코어 API",
        description: "주문 조회·배치·과금 백엔드 서비스",
        repositories: ["orders-service"],
        deployment_targets: ["orders-staging", "orders-api"]
      },
      {
        project_id: "billing-core",
        name: "결제·요금제 플랫폼",
        description: "팀 요금제 과금 계약 및 정산 워커",
        repositories: ["billing-platform"],
        deployment_targets: ["orders-staging", "orders-api"]
      }
    ];
    const routines = [
      {
        id: "rt_daily_perf_regression",
        kind: "companion",
        seat_id: "orders-api",
        workspace_id: "orders-service",
        zone: "secure",
        title: "일일 주문 조회 p99 지연 회귀 점검",
        enabled: true,
        schedule: "24h",
        prompt: "주문 목록 조회 핵심 쿼리 실행 계획과 최근 벤치마크 지표를 점검하고 이상 징후를 perf/orders-batch-query-bench 산출물로 요약하세요.",
        artifact_uri: "perf/orders-batch-query-bench",
        notify_on_change: true,
        max_cost_usd: 2.0,
        max_turns: 12,
        max_consecutive_errors: 3,
        last_run_at: "2026-11-28T06:00:00Z",
        next_run_at: "2026-11-29T06:00:00Z",
        last_status: "ok",
        last_summary: "스테이징 p99 95ms 유지, 회귀 없음",
        last_artifact_uri: "perf/orders-batch-query-bench",
        last_artifact_version: 1,
        runs_total: 12,
        updated_at: "2026-11-28T06:00:00Z"
      },
      {
        id: "rt_weekly_pricing_scan",
        kind: "companion",
        seat_id: "saas-researcher",
        workspace_id: "orders-service",
        zone: "open",
        title: "주간 협업 SaaS 요금표 변동 모니터링",
        enabled: true,
        schedule: "0 9 * * 1,4",
        prompt: "협업 SaaS 4사 공식 가격 페이지를 점검하고 변동 사항을 market/competitor-pricing 산출물로 갱신하세요.",
        artifact_uri: "market/competitor-pricing",
        notify_on_change: true,
        max_cost_usd: 1.5,
        max_turns: 10,
        max_consecutive_errors: 3,
        last_run_at: "2026-11-28T09:00:00Z",
        next_run_at: "2026-12-01T09:00:00Z",
        last_status: "ok",
        last_summary: "4사 가격표 변동 없음 확인 (market/competitor-pricing@v2 유지)",
        last_artifact_uri: "market/competitor-pricing",
        last_artifact_version: 2,
        runs_total: 6,
        updated_at: "2026-11-28T09:00:00Z"
      },
      {
        id: "rt_arch_contract_drift",
        kind: "companion",
        seat_id: "platform-architect",
        workspace_id: "orders-service",
        zone: "secure",
        title: "주간 OpenAPI 계약 드리프트 감사",
        enabled: false,
        schedule: "7d",
        prompt: "contracts/billing-tier-api 정본과 서비스 구현체 간 하위호환 위반 여부를 점검하세요.",
        artifact_uri: "contracts/billing-tier-api",
        notify_on_change: false,
        max_cost_usd: 2.0,
        max_turns: 12,
        max_consecutive_errors: 3,
        last_status: "disabled",
        last_summary: "운영자에 의해 일시 중지됨",
        runs_total: 2,
        updated_at: "2026-11-25T10:00:00Z"
      }
    ];
    const schedulerStatus = {
      enabled: true,
      running: true,
      updated_at: "2026-11-28T16:55:00Z",
      jobs: [
        {job: "connector_sync", enabled: true, interval: "5m0s", last_run_at: "2026-11-28T16:50:00Z", last_status: "ok", last_summary: "커넥터 2개 점검 완료 (신규 0건, 갱신 1건)", runs_total: 14},
        {job: "idle_dream", enabled: true, interval: "15m0s", last_run_at: "2026-11-28T16:45:00Z", last_status: "ok", last_summary: "유휴 컴패니언 점검 완료 (공고화 1건)", runs_total: 6},
        {job: "stale_triage", enabled: true, interval: "30m0s", last_run_at: "2026-11-28T16:30:00Z", last_status: "ok", last_summary: "갱신 필요 산출물 이슈 1건 점검 (연결 케이스 1건)", runs_total: 4}
      ]
    };
    const remoteNodes = [
      {
        node_id: "node-tokyo-qa",
        project: "orders-service",
        zone: "secure",
        online: true,
        seats: [
          {id: "qa-e2e", role: "E2E 회귀 검증 및 부하 테스트", environment: "staging-ap-northeast-1 (k8s 1.31)", busy: true},
          {id: "perf-bench", role: "p99 지연 프로파일링", environment: "bench-isolated-vpc", busy: false}
        ]
      },
      {
        node_id: "node-eu-sec",
        project: "billing-platform",
        zone: "secure",
        online: true,
        seats: [
          {id: "sec-auditor", role: "OWASP / IAM 권한 감사", environment: "eu-central-audit-sandbox", busy: false}
        ]
      },
      {
        node_id: "node-open-docs",
        project: "market-intel",
        zone: "open",
        online: true,
        seats: [
          {id: "docs-reviewer", role: "공개 문서 및 릴리즈 노트 감수", environment: "public-preview", busy: false}
        ]
      }
    ];
    const remoteHandoffs = [
      {
        id: "rh_20261203_001",
        node: "node-tokyo-qa",
        parent: "CASE-44",
        seat: "orders-api",
        project: "orders-service",
        zone: "secure",
        status: "pending",
        expires: "2026-12-03T18:00:00Z",
        request: "스테이징 주문 배치 조회 p99 스파이크 원인 쿼리 플랜 확인 요청",
        expected: "느린 쿼리 인덱스 권고안 및 하위호환 SQL 패치 초안",
        draft: ""
      },
      {
        id: "rh_20261203_002",
        node: "node-eu-sec",
        parent: "CASE-39",
        seat: "platform-architect",
        project: "billing-platform",
        zone: "secure",
        status: "review",
        expires: "2026-12-03T20:00:00Z",
        request: "팀 요금제 OIDC 스코프 분리 및 역할 권한 경계 설계 검토",
        expected: "admin/operator/viewer 권한 경계 요약 및 보안 체크리스트",
        draft: "검토 완료: admin은 노드 전체 관리, operator는 케이스 실행/스티어링/원격 핸드오프 승인만 허용하며 viewer는 지정된 구역 읽기 전용으로 제한됩니다. 쿠키 HttpOnly 및 SameSite=Lax 설정을 확인했습니다."
      }
    ];
    const usersIssuer = "https://idp.demo.nerv.local";
    const users = [
      {issuer: usersIssuer, subject: "alice@acme.example", role: "admin", scope: "secure"},
      {issuer: usersIssuer, subject: "bob@acme.example", role: "operator", scope: "secure"},
      {issuer: usersIssuer, subject: "carol@acme.example", role: "viewer", scope: "open"}
    ];
    const projects = [
      {
        project_id: "orders-staging",
        name: "주문 API 스테이징",
        description: "주문/결제 핵심 API 스테이징 자동 검증 스테이지 (관문 통과 시 자동 승격)",
        zone: "secure",
        repo_id: "orders-service",
        default_branch: "main",
        default_env: "staging",
        default_strategy: "rolling",
        ci_connector: "github-orders",
        default_planner_seat: "orders-api",
        milestone_source: "inline",
        milestones: [
          {milestone_id: "unit", title: "단위 및 경합 회귀 테스트", mode: "ci_auto", workflow: "ci.yml",
            workflow_inputs: {stage: "{stage_id}", version: "{version}"},
            labels: ["ci", "regression"],
            attachments: [{title: "GitHub Actions CI", url: "https://github.com/acme/orders-service/actions"}]},
          {milestone_id: "contract", title: "OpenAPI 하위호환 검증", mode: "ci_auto", workflow: "e2e-canary.yml",
            workflow_inputs: {stage: "{stage_id}", ref: "{candidate_sha}"},
            labels: ["api", "contract"]},
          {milestone_id: "perf_bench", title: "주문 배치 쿼리 카나리 벤치", mode: "manual",
            labels: ["perf", "p99"],
            checklist: [
              "p99 지연 200ms 이하 실측 확인",
              "DB 커넥션 풀 대기 시간 정상 범위 확인",
              "아이템 1,000건 초과 주문 500건 청크 분할 경계값 검증"
            ],
            attachments: [{title: "Grafana p99 대시보드", url: "https://grafana.example.com/d/orders-p99"}]}
        ],
        enabled: true
      },
      {
        project_id: "orders-api",
        name: "주문 API 운영",
        description: "주문/결제 핵심 API 운영 카나리 배포 스테이지 (관리자 승인 후 수동 승격)",
        zone: "secure",
        repo_id: "orders-service",
        upstream_targets: ["orders-staging"],
        default_branch: "main",
        default_env: "prod",
        default_strategy: "canary",
        ci_connector: "github-orders",
        gitops_connector: "argocd-prod",
        gitops_app: "orders-service-prod",
        canary_connector: "prom-canary",
        canary_window_minutes: 15,
        default_planner_seat: "orders-api",
        milestone_source: "inline",
        milestones: [
          {milestone_id: "prod_smoke", title: "운영 승격 스모크 및 롤백 검증", mode: "manual",
            labels: ["prod", "rollback"],
            checklist: [
              "스테이징 전체 검증 통과 및 후보 커밋 SHA 일치 확인",
              "직전 롤백 태그({last_deployed_tag}) 체크아웃 및 복구 경로 점검",
              "운영 카나리 15분 에러율 0.5% 미만 및 p95 200ms 이하 확인"
            ],
            attachments: [{title: "운영 승격 런북", url: "https://confluence.example.com/spaces/OPS/pages/983041"}]}
        ],
        enabled: true
      }
    ];
    const configuredPeers = [
      {
        id: "node-tokyo-qa",
        url: "https://tokyo-qa.nerv.internal:18443",
        cert_sha256: "9f8e7d6c5b4a3210fedcba9876543210fedcba9876543210fedcba9876543210",
        zone: "secure",
        project: "orders-service",
        send_handoffs: true,
        publish: [
          {seat: "orders-api", role: "주문 API 구현 및 성능 회귀 대응", handoff: true}
        ]
      },
      {
        id: "node-eu-sec",
        url: "https://eu-sec.nerv.internal:18443",
        cert_sha256: "4b3c2d1e0f9a8b7c6d5e4f3a2b1c0d9e8f7a6b5c4d3e2f1a0b9c8d7e6f5a4b3c",
        zone: "secure",
        project: "billing-platform",
        send_handoffs: true,
        publish: [
          {seat: "platform-architect", role: "보안·권한 경계 아키텍처 검토", handoff: true}
        ]
      },
      {
        id: "node-open-docs",
        url: "https://open-docs.nerv.internal:18443",
        cert_sha256: "1a2b3c4d5e6f708192a3b4c5d6e7f8091a2b3c4d5e6f708192a3b4c5d6e7f809",
        zone: "open",
        project: "market-intel",
        send_handoffs: false,
        publish: []
      }
    ];
    return {
      cases, decisions, inquiries: {}, seatInquiries: {}, caseSteering: {}, caseOutputs, evidenceTokens: {}, docRefs, publishedDocs,
      artifacts, seats, dossiers, feedbacks, issues, releases, projects, agents, settings, schedulerStatus, routines,
      workspaceContexts, workspaceMetaRevisions, workspaceProjects,
      remoteNodes, configuredPeers, remoteHandoffs, usersIssuer, users
    };
  }

  const pending = () => state.decisions.filter(d => !d.resolved);
  const remoteNodesFor = z => (state.remoteNodes || []).filter(n => z === "secure" || n.zone === "open");
  const pendingRemoteHandoffs = z => (state.remoteHandoffs || []).filter(h => z === "secure" || h.zone === "open");
  const snapshot = items => digest(items.map(d => d.case_id + ":" + d.decision_id + ":" + d.kind).join("\n"));
  const visibleCases = z => state.cases.filter(c => !c.dismissed_proposal && (z === "secure" || c.zone === "open"));
  const byZone = (list, z, key = "zone") => list.filter(x => z === "secure" || x[key] === "open");
