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
      {case_id: "CASE-18", zone: "secure", pact_id: "pact_20261128_team_plan",
        goal: "신규 팀 요금제 출시 준비 — 하위호환 과금 API와 랜딩 실험안 3종", state: "coordinating",
        gates_passed: 1, gates_total: 4, appetite: {max_minutes: 45, spent_minutes: 10}, evidence_secured: true,
        forecast: {eta: {stage: "cold_start"}},
        dag_nodes: [
          {id: "decision:dec_20261128_001", kind: "decision", label: "dec_20261128_001", sub: "provision_seat", zone: "open", status: "blocked"},
          {id: "decision:dec_20261128_002", kind: "decision", label: "dec_20261128_002", sub: "declassify", zone: "open", status: "blocked"},
          {id: "t1_billing_contract", kind: "task", label: "t1_billing_contract", sub: "platform-architect · claude", zone: "secure", status: "passed"},
          {id: "t2_tier_api", kind: "task", label: "t2_tier_api", sub: "payments-api · magi", zone: "secure", status: "running", depends_on: ["t1_billing_contract"]},
          {id: "t3_landing_copy", kind: "task", label: "t3_landing_copy", sub: "b2b-marketer · agy", zone: "open", status: "blocked",
            depends_on: ["decision:dec_20261128_001", "decision:dec_20261128_002"]}
        ]},
      {case_id: "CASE-11", zone: "secure", pact_id: "pact_20261128_orders_p99",
        goal: "주문 조회 p99 480ms 병목 해소 (목표 200ms 이하, 공개 API 불변)", state: "crest_review",
        gates_passed: 0, gates_total: 3, appetite: {max_minutes: 45, spent_minutes: 7}, evidence_secured: true,
        forecast: {eta: {stage: "empirical_downhill", p50_minutes: 18, p85_minutes: 31}},
        dag_nodes: [
          {id: "decision:dec_20261128_003", kind: "decision", label: "dec_20261128_003", sub: "pact_ratify", zone: "secure", status: "blocked"},
          {id: "t1_batch_query", kind: "task", label: "t1_batch_query", sub: "orders-api · codex", zone: "secure", status: "blocked", depends_on: ["decision:dec_20261128_003"]},
          {id: "t2_p99_bench", kind: "task", label: "t2_p99_bench", sub: "orders-api · magi", zone: "secure", status: "pending", depends_on: ["t1_batch_query"]},
          {id: "t3_oas_compat", kind: "task", label: "t3_oas_compat", sub: "platform-architect · claude", zone: "secure", status: "pending", depends_on: ["t1_batch_query"]}
        ]},
      {case_id: "CASE-09", zone: "secure", pact_id: "pact_20261124_auth_refresh",
        goal: "인증 토큰 갱신 경합 수정 (에러율 1.2% → 0%)", state: "integrating",
        gates_passed: 2, gates_total: 3, appetite: {max_minutes: 40, spent_minutes: 31}, evidence_secured: true,
        forecast: {eta: {stage: "empirical_downhill", p50_minutes: 5, p85_minutes: 9}},
        gate_tasks: [
          {task_id: "t1_cas_refresh", passed: true, producer_delegate: "codex", verifier_delegate: "claude"},
          {task_id: "t2_race_suite", passed: true, producer_delegate: "codex", verifier_delegate: "magi"}
        ],
        dag_nodes: [
          {id: "t1_cas_refresh", kind: "task", label: "t1_cas_refresh", sub: "orders-api · codex", zone: "secure", status: "passed"},
          {id: "t2_race_suite", kind: "task", label: "t2_race_suite", sub: "orders-api · codex", zone: "secure", status: "passed", depends_on: ["t1_cas_refresh"]},
          {id: "t3_integ_canary", kind: "task", label: "t3_integ_canary", sub: "release-coordinator · claude", zone: "secure", status: "running", depends_on: ["t2_race_suite"]}
        ]},
      {case_id: "CASE-15", zone: "secure", goal: "레거시 정산 배치 메모리 누수 — 재현 증거 확보 지연", state: "at_risk",
        gates_passed: 0, gates_total: 0, appetite: {max_minutes: 60, spent_minutes: 41}, evidence_secured: false,
        forecast: {eta: {stage: "uphill_exploring"}}},
      {case_id: "CASE-21", zone: "open", pact_id: "pact_20261128_saas_pricing",
        goal: "협업 SaaS 4사 공개 요금표 갱신 (출처 URL 필수)", state: "cell_running",
        gates_passed: 1, gates_total: 2, appetite: {max_minutes: 20, spent_minutes: 6}, evidence_secured: true,
        forecast: {eta: {stage: "cold_start"}},
        dag_nodes: [
          {id: "t1_crawl_public", kind: "task", label: "t1_crawl_public", sub: "saas-researcher · agy", zone: "open", status: "passed"},
          {id: "t2_extract_table", kind: "task", label: "t2_extract_table", sub: "saas-researcher · agy", zone: "open", status: "running", depends_on: ["t1_crawl_public"]}
        ]}
    ];
    const decisions = [
      {decision_id: "dec_20261128_001", case_id: "CASE-18", kind: "provision_seat", risk_tier: "low",
        headline: "전담 에이전트 배치: 'b2b-marketer' (역할 growth-marketer, open 구역)",
        blocking_impact: "승인 전까지 랜딩 카피 브리프 태스크(t3) 대기", ref_id: "sprop_20261128_001",
        tried_and_evidence: ["허브의 외부 조사본 market/competitor-pricing@v2와 공개 예정 기능 요약을 결합할 전담 마케터 에이전트가 없음", "구성: Zone=open(사내 코드 차단) · 런타임=agy · 초기 숙련도 0건"],
        options: [option("approve_seat", "(권장) b2b-marketer 에이전트 배치 승인", "open 구역 전담 에이전트 생성, 빈 직무 보관함으로 시작", "초기 숙련도 낮음"),
          option("assign_existing", "기존 리서처(saas-researcher)에게 겸임 지시", "에이전트 추가 없음", "리서처 업무 지연")],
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
          option("reject_pact", "헌장 반려 (범위·제약 재수정)", "원인 분석 단계로 복귀", "실행 지연")],
        approve_options: ["approve_pact"], system_actions: ["defer", "abort_case"], recommendation: "approve_pact"}
    ];
    const artifacts = [
      {artifact_uri: "market/competitor-pricing", version: 2, title: "국내외 협업 SaaS 4사 공개 팀 요금제 비교표", origin_zone: "open",
        producer_seat: "saas-researcher", source_case_id: "CASE-21", external_sourced: true, tainted: true, stale: false, sha256: h.pricingSha,
        derived_from: [], content: "| 서비스 | 팀 플랜 월 단가 | 비고 |\n|---|---|---|\n| SaaS A | $12 | 감사 로그 포함 |\n| SaaS B | $15 | SSO 기본 |"},
      {artifact_uri: "specs/team-plan-features", version: 1, title: "팀 요금제 기능 명세 (사내)", origin_zone: "secure",
        producer_seat: "product-designer", source_case_id: "CASE-18", tainted: false, stale: false, sha256: h.sourceSha,
        derived_from: [], content: "# 팀 요금제 사내 정본 명세\n- 공유 보드 동시 편집\n- 90일 감사 로그 CSV 내보내기"},
      {artifact_uri: "contracts/billing-tier-api", version: 1, title: "하위호환 팀 요금제 OpenAPI 3.1 계약", origin_zone: "secure",
        producer_seat: "platform-architect", source_case_id: "CASE-18", tainted: false, stale: false, sha256: h.contractSha,
        derived_from: ["specs/team-plan-features@v1"], gate_receipt: {producer_delegate: "claude", verifier_delegate: "codex"}},
      {artifact_uri: "perf/orders-batch-query-bench", version: 1, title: "주문 조회 배치 전환 벤치마크", origin_zone: "secure",
        producer_seat: "orders-api", source_case_id: "CASE-11", tainted: false, stale: true, sha256: h.benchSha,
        derived_from: []},
      {artifact_uri: "releases/REL-2026.12.01", version: 3, title: "v1.8.0 릴리즈·테스트·배포 계획서", origin_zone: "secure",
        producer_seat: "release-coordinator", source_case_id: "CASE-18", tainted: false, stale: false, sha256: h.releaseSha,
        derived_from: ["contracts/billing-tier-api@v1", "perf/orders-batch-query-bench@v1"]}
    ];
    const seats = [
      {seat_id: "orders-api", archetype_id: "backend-dev", zone: "secure", delegate: "codex", model: "gpt-5-codex", endpoint_profile: "corp-gateway", repo_id: "orders-service", allowed_namespaces: ["services/orders/**", "perf/**"]},
      {seat_id: "payments-api", archetype_id: "backend-dev", zone: "secure", delegate: "magi", model: "local-qwen", endpoint_profile: "local-ollama", repo_id: "payments-service", allowed_namespaces: ["services/payments/**"]},
      {seat_id: "platform-architect", archetype_id: "architect", zone: "secure", delegate: "claude", model: "claude-private", endpoint_profile: "vpc-bedrock", allowed_namespaces: ["contracts/**", "specs/**"]},
      {seat_id: "release-coordinator", archetype_id: "qa-release", zone: "secure", delegate: "claude", model: "claude-private", endpoint_profile: "vpc-bedrock", allowed_namespaces: ["qa/**", "releases/**"]},
      {seat_id: "saas-researcher", archetype_id: "market-researcher", zone: "open", delegate: "agy", model: "gemini-public", endpoint_profile: "public-gemini", allowed_namespaces: ["market/**"]}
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
        external_ref: "github:acme/public-docs#19", tainted: true}
    ];
    const releases = [
      {release: {release_id: "REL-2026.12.01", version: "v1.8.0", title: "팀 요금제 출시 트레인", zone: "secure", state: "testing", release_date: "2026-12-01",
        included_cases: ["CASE-18", "CASE-11"], included_issues: ["ISS-42", "ISS-45"],
        deployment: {environment: "production", strategy: "canary", candidate_sha: "7f4e2a9c18b304d5e6f7a8b9c0d1e2f3a4b5c6d7", required_workflows: ["ci.yml", "e2e-canary.yml"], rollback_ref: "v1.7.2"},
        test_schedule: [
          {milestone_id: "m1_unit", title: "단위·경합 회귀 테스트", owner_seat: "orders-api", planned_date: "2026-11-29", status: "passed", artifact_uri: "qa/unit-regression@v1"},
          {milestone_id: "m2_contract", title: "OpenAPI 하위호환 검증", owner_seat: "platform-architect", planned_date: "2026-11-30", status: "passed", artifact_uri: "contracts/billing-tier-api@v1"},
          {milestone_id: "m3_perf", title: "주문 배치 쿼리 카나리 벤치", owner_seat: "orders-api", planned_date: "2026-12-01", status: "running", artifact_uri: "perf/orders-batch-query-bench@v1"},
          {milestone_id: "m4_e2e", title: "스테이징 통합 시나리오 검증", owner_seat: "release-coordinator", planned_date: "2026-12-02", status: "pending"}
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
        readiness: {ready: false, milestones_passed: 2, milestones_total: 4, blockers: [
          "테스트 일정 미통과: 스테이징 통합 시나리오 검증 (pending, 담당: qa-release, 예정: 2026-12-02)",
          "관리자 운영 배포 결정(deploy_approve → approve_deploy, 대상 Release 일치 및 미사용) 미승인"]}},
      {release: {release_id: "REL-2026.11.25", version: "v1.7.2", title: "인증 토큰 갱신 경합 핫픽스", zone: "secure", state: "released", release_date: "2026-11-25",
        included_cases: ["CASE-09"], included_issues: ["ISS-39"],
        deployment: {environment: "production", strategy: "rolling", candidate_sha: "3b9c8d7e6f5a4b3c2d1e0f9a8b7c6d5e4f3a2b1c", required_workflows: ["ci.yml", "sec-audit.yml"], rollback_ref: "v1.7.1"},
        test_schedule: [
          {milestone_id: "m1_race", title: "동시 갱신 경합 검증", owner_seat: "orders-api", planned_date: "2026-11-24", status: "passed", artifact_uri: "qa/auth-race@v1"},
          {milestone_id: "m2_sec", title: "토큰 폐기 감사", owner_seat: "release-coordinator", planned_date: "2026-11-25", status: "passed", artifact_uri: "sec/token-audit@v1"},
          {milestone_id: "m3_smoke", title: "운영 스모크 검증", owner_seat: "release-coordinator", planned_date: "2026-11-25", status: "passed", artifact_uri: "qa/prod-smoke@v1"}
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
        readiness: {ready: true, milestones_passed: 3, milestones_total: 3, blockers: []}}
    ];
    const agents = [
      {delegate: "codex", model_family: "openai-gpt", zone: "secure", state: "healthy", model: "gpt-5-codex", endpoint: "corp-gateway", active_case_id: "CASE-09"},
      {delegate: "claude", model_family: "anthropic-claude", zone: "secure", state: "healthy", model: "claude-private", endpoint: "vpc-bedrock", active_case_id: "CASE-18"},
      {delegate: "magi", model_family: "magi-council", zone: "secure", state: "idle", model: "local-qwen", endpoint: "local-ollama"},
      {delegate: "agy", model_family: "google-gemini", zone: "open", state: "rate_limited", model: "gemini-public", endpoint: "public-gemini", active_case_id: "CASE-21",
        last_error: "429 quota exceeded (가짜 오류)", recovery_hint: "15분 뒤 자동 재시도하거나 결정 수신함에서 다른 하네스로 전환하세요."}
    ];
    const docRefs = [
      {ref_id: "docref_conf_983041", case_id: "CASE-11", decision_id: "dec_20261128_003", provider: "confluence", source_name: "ops-wiki",
        doc_id: "983041", title: "주문 DB 배치 쿼리 전환 런북", origin_zone: "secure", authority: "reference_only", external_sourced: true,
        reviewed_version: "12", current_version: "13", drifted: true, drift_notice: "검토한 버전 12 · 현재 버전 13",
        url: "https://confluence.example.com/spaces/OPS/pages/983041",
        snapshot_excerpt: "[런북 v12 스냅샷] IN 배치 조회 전환 시 청크 상한은 500건으로 고정하며, 스키마 변경 없이 즉시 git revert 가능해야 합니다."},
      {ref_id: "docref_obs_adr04", case_id: "CASE-11", decision_id: "", provider: "obsidian", source_name: "team-vault",
        doc_id: "adr/004-orders-batch-in.md", title: "ADR-004 주문 단건 N+1 해소 설계 메모", origin_zone: "secure", authority: "reference_only", external_sourced: true,
        reviewed_version: "v1", drifted: false,
        snapshot_excerpt: "[Vault 노트 스냅샷] orders_items 루프 쿼리가 p99 지연의 78%(374ms)를 차지함을 스테이징 트레이스로 실측함."}
    ];
    return {cases, decisions, inquiries: {}, evidenceTokens: {}, docRefs, artifacts, seats, dossiers, feedbacks, issues, releases, agents};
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
      {id: "hub", title: "공유 산출물 허브", path: "/hub"}, {id: "seats", title: "전담 에이전트", path: "/seats"},
      {id: "releases", title: "릴리즈 · 배포 관문", path: "/releases"}, {id: "agents", title: "런타임 가동 상태", path: "/agents"});
    return {zone: z, menus: list};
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
      if (iss.active_case_id !== caseId) continue;
      for (const lk of linksForIssue(iss)) {
        if (!seen.has(lk.ref)) { seen.add(lk.ref); out.push(lk); }
      }
    }
    return out;
  }

  function casesFor(z) {
    return visibleCases(z).map(c => {
      const decisions = {};
      for (const d of state.decisions) {
        if (d.case_id !== c.case_id) continue;
        if (z === "open" && d.kind === "declassify") continue; // 서버와 같이 open 구역에는 반출 카드를 내보내지 않습니다.
        decisions[d.decision_id] = d;
      }
      const dag_nodes = (c.dag_nodes || []).filter(n => z === "secure" || n.zone === "open");
      const doc_refs = (state.docRefs || []).filter(r => r.case_id === c.case_id && (z === "secure" || (r.origin_zone === "open" && !r.decision_id)));
      const can_export_retro = z === "secure" && (c.state === "verified" || c.state === "closed");
      return {...c, decisions, dag_nodes, doc_refs, can_export_retro, external_links: linksForCase(c.case_id, z)};
    });
  }

  function squadMatrixFor(z) {
    const visibleSts = byZone(state.seats, z);
    const visibleAgs = byZone(state.agents, z);
    const agByKey = Object.fromEntries(visibleAgs.map(a => [a.zone + ":" + a.delegate, a]));
    const teamMap = new Map();
    for (const s of visibleSts) {
      const ag = agByKey[s.zone + ":" + s.delegate];
      teamMap.set(s.seat_id, {
        seat_id: s.seat_id, archetype_id: s.archetype_id, delegate: s.delegate,
        model: s.model || "", zone: s.zone, agent_state: ag?.state || "idle"
      });
    }
    const squads = casesFor(z).map(c => {
      const cells = {};
      const taskNodes = (c.dag_nodes || []).filter(n => n.kind === "task");
      if (taskNodes.length > 0) {
        for (const tn of taskNodes) {
          const parts = String(tn.sub || "").split("·").map(s => s.trim());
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

  // ---- Fake unified event stream (WebSocket) — mirrors internal/adapter/web/stream.go ----
  // Tickets are one-time; envelopes use real ledger event names; open sockets never get secure or decision.* events.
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

  // ---- Live simulator: the demo control room moves on its own (cases advance, gates pass, agents recover) ----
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
    if (c09 && c09.state === "integrating") {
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
    return null;
  }
  window.__nervDemoTick = tick;
  ready.then(() => setInterval(tick, 7000));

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
      if (n.kind === "task" && n.sub) push(n.sub.split("·")[0].trim());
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
    const seatObj = state.seats.find(s => s.seat_id === seatId);
    const del = seatObj?.delegate || "claude";
    let answer;
    if (card.kind === "declassify") {
      answer = `[${seatId} 답변] 원본 사내 명세의 내부 테이블명·원가율·임계치는 모두 제거했고, 스캐너 4종 규칙을 통과한 고객 노출 기능 3가지만 남겼습니다. 반려 시 open 구역 마케터 태스크(t3_landing_copy)는 대기 상태로 유지됩니다.`;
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
    if (!card.options.some(o => o.option_id === opt) && !card.system_actions.includes(opt))
      return json(400, {error: `unknown option "${opt}" for decision "${card.decision_id}"`});
    const allow = Array.isArray(card.approve_options) && card.approve_options.length > 0 ? card.approve_options : null;
    const isApproval = opt !== "defer" && opt !== "abort_case" && (allow ? allow.includes(opt) : !opt.startsWith("reject_"));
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
      const approved = (card.approve_options || []).includes(opt);
      if (opt === "abort_case") {
        c.aborted = true;
        c.state = "closed";
        for (const n of (c.dag_nodes || [])) {
          if (n.kind === "task" && n.status !== "passed" && n.status !== "failed") n.status = "cancelled";
        }
      }
      else if (card.kind === "pact_ratify") c.state = opt === "approve_pact" ? "cell_running" : "investigating";
      else if (card.kind === "declassify" && opt === "approve_public") {
        state.artifacts.push({artifact_uri: "specs/team-plan-features.public", version: 1, title: "팀 요금제 공개 기능 요약 (.public)",
          origin_zone: "open", producer_seat: "product-designer", source_case_id: card.case_id, tainted: false, stale: false,
          sha256: state.publicSha, content: PUBLIC_SUMMARY, declassified_from_uri: "specs/team-plan-features@v1", derived_from: []});
        published = true;
      } else if (card.kind === "provision_seat" && opt === "approve_seat") {
        state.seats.push({seat_id: "b2b-marketer", archetype_id: "growth-marketer", zone: "open", delegate: "agy", model: "gemini-public",
          endpoint_profile: "public-gemini", allowed_namespaces: ["marketing/team-plan/**"]});
      }
      syncCaseDagAfterDecision(c, card.decision_id, approved);
      broadcast({type: "decision.resolved", case_id: card.case_id, zone: "secure", data: {decision_id: card.decision_id, selected_option: opt}});
      if (published) broadcast({type: "artifact.published", zone: "open", data: {artifact_uri: "specs/team-plan-features.public", version: 1, origin_zone: "open"}});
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

  function deployDemoRelease(releaseId) {
    const row = state.releases.find(r => r.release.release_id === releaseId);
    if (!row) return json(404, {error: "release not found"});
    if (row.release.state === "released" || row.release.state === "rolled_back")
      return json(409, {error: "cannot mutate or re-deploy an already released or rolled_back release"});
    if (!row.readiness?.ready) return json(400, {error: "release is not ready for deploy"});
    row.release.state = "released";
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

  function tokenOf(init) {
    try { return new Headers(init.headers || {}).get("X-Nerv-Token") || ""; } catch { return ""; }
  }
  async function handle(path, params, init) {
    await ready;
    const method = String(init.method || "GET").toUpperCase();
    const role = TOKENS[tokenOf(init).trim()];
    if (!role) return json(401, {error: "missing or invalid session token"});
    if (method === "POST" && path === "/api/stream/ticket") {
      const zt = zoneFor(role, params);
      if (zt.error) return json(zt.status, {error: zt.error});
      return issueTicket(role, zt.zone);
    }
    if (method !== "GET") {
      if (role !== "manager") return json(403, {error: "mutation requires secure manager session token"});
      const pruneMatch = /^\/api\/seats\/([^/]+)\/dossier\/([^/]+)$/.exec(path);
      if (method === "DELETE" && pruneMatch) {
        const zr = zoneFor(role, params);
        if (zr.error) return json(zr.status, {error: zr.error});
        return pruneDossier(decodeURIComponent(pruneMatch[1]), decodeURIComponent(pruneMatch[2]), zr.zone);
      }
      const deployMatch = /^\/api\/releases\/([^/]+)\/deploy$/.exec(path);
      if (method === "POST" && deployMatch) return deployDemoRelease(decodeURIComponent(deployMatch[1]));
      const rollbackMatch = /^\/api\/releases\/([^/]+)\/rollback$/.exec(path);
      if (method === "POST" && rollbackMatch) return rollbackDemoRelease(decodeURIComponent(rollbackMatch[1]));
      const retroMatch = /^\/api\/cases\/([^/]+)\/retro$/.exec(path);
      if (method === "POST" && retroMatch) {
        const cid = decodeURIComponent(retroMatch[1]);
        return json(200, {retro: {case_id: cid, vault: "team-vault", rel_path: "retrospectives/" + cid + ".md", authority: "retrospective_draft"}});
      }
      if (method === "POST" && path === "/api/decisions/ask") {
        let body;
        try { body = JSON.parse(init.body || "{}"); } catch { return json(400, {error: "invalid JSON body"}); }
        return askDecision(body);
      }
      if (method === "POST" && path === "/api/decisions/evidence") {
        let body;
        try { body = JSON.parse(init.body || "{}"); } catch { return json(400, {error: "invalid JSON body"}); }
        return inspectEvidence(body);
      }
      if (method !== "POST" || path !== "/api/decisions/resolve") return json(404, {error: "unknown API endpoint"});
      let body;
      try { body = JSON.parse(init.body || "{}"); } catch { return json(400, {error: "invalid JSON body"}); }
      if (!String(body.snapshot_token || "").trim()) return json(400, {error: "snapshot_token is required to prevent TOCTOU queue shifts"});
      return resolveDecision(body);
    }
    if (path === "/api/secure/hub") {
      if (role !== "manager") return json(403, {error: "secure hub requires secure manager privilege"});
      return json(200, {zone: "secure", artifacts: state.artifacts});
    }
    if (path === "/api/open/hub") {
      const openArts = byZone(state.artifacts, "open", "origin_zone").map(({declassified_from_uri, ...rest}) => rest);
      return json(200, {zone: "open", artifacts: openArts});
    }
    const zr = zoneFor(role, params);
    if (zr.error) return json(zr.status, {error: zr.error});
    const z = zr.zone;
    switch (path) {
      case "/api/menus": return json(200, menus(z));
      case "/api/inbox": {
        if (role !== "manager") return json(403, {error: "manager decision inbox requires secure manager privilege"});
        if (z !== "secure") return json(403, {error: "manager decision inbox requires secure zone"});
        const items = pending();
        const assignees = {}, inquiries = {}, case_links = {}, doc_refs = {};
        for (const it of items) {
          assignees[it.decision_id] = assigneesForDecision(it);
          if (state.inquiries[it.decision_id]) inquiries[it.decision_id] = state.inquiries[it.decision_id];
          const refs = (state.docRefs || []).filter(r => r.case_id === it.case_id && (!r.decision_id || r.decision_id === it.decision_id));
          if (refs.length > 0) doc_refs[it.decision_id] = refs;
          if (!case_links[it.case_id]) {
            const lks = linksForCase(it.case_id, "secure");
            if (lks.length > 0) case_links[it.case_id] = lks;
          }
        }
        return json(200, {snapshot_token: snapshot(items), items, assignees, inquiries, case_links, doc_refs});
      }
      case "/api/cases": return json(200, {zone: z, cases: casesFor(z), squad_matrix: squadMatrixFor(z)});
      case "/api/seats": {
        const visibleSeats = byZone(state.seats, z);
        const dossiers = {};
        for (const s of visibleSeats) {
          if (state.dossiers[s.seat_id]) dossiers[s.seat_id] = state.dossiers[s.seat_id];
        }
        return json(200, {zone: z, seats: visibleSeats, dossiers});
      }
      case "/api/releases": {
        const cList = visibleCases(z).map(c => ({
          case_id: c.case_id, goal: c.goal, state: c.state, zone: c.zone,
          gates_passed: c.gates_passed, gates_total: c.gates_total,
          external_links: linksForCase(c.case_id, z)
        }));
        const cIds = new Set(cList.map(c => c.case_id));
        const rawRels = state.releases.filter(r => z === "secure" || r.release.zone === "open");
        const rIds = new Set(rawRels.map(r => r.release.release_id));
        const iss = byZone(state.issues, z).map(i => ({
          ...i,
          active_case_id: z === "secure" || cIds.has(i.active_case_id) ? i.active_case_id : "",
          target_release_id: z === "secure" || rIds.has(i.target_release_id) ? i.target_release_id : "",
          external_links: linksForIssue(i)
        }));
        const issById = Object.fromEntries(iss.map(i => [i.issue_id, i]));
        const rels = rawRels.map(r => {
          const seen = new Set(), external_links = [];
          for (const iid of (r.release.included_issues || [])) {
            for (const lk of (issById[iid]?.external_links || [])) {
              if (!seen.has(lk.ref)) { seen.add(lk.ref); external_links.push(lk); }
            }
          }
          for (const cid of (r.release.included_cases || [])) {
            for (const lk of linksForCase(cid, z)) {
              if (!seen.has(lk.ref)) { seen.add(lk.ref); external_links.push(lk); }
            }
          }
          return {...r, external_links};
        });
        const issIds = new Set(iss.map(i => i.issue_id));
        const fbs = byZone(state.feedbacks, z, "origin_zone").map(f => ({
          ...f,
          linked_issue_id: z === "secure" || issIds.has(f.linked_issue_id) ? f.linked_issue_id : ""
        }));
        return json(200, {zone: z, releases: rels, issues: iss, feedbacks: fbs, cases: cList});
      }
      case "/api/agents": return json(200, {zone: z, agents: byZone(state.agents, z), squad_matrix: squadMatrixFor(z)});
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
