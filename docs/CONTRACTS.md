# NERV — 데이터·산출물·직군 계약 명세

[↑ 프로젝트 README](../README.md) · [← 아키텍처 명세](ARCHITECTURE.md) · [웹 콘솔 설계 →](WEB_UI.md)

> **목표 스키마 명세 (2026-11-28).** 구역 분리형 2계층 원장, 허용목록 기반 `Pact`, 오염 전파(`tainted`), 직무 보관함(`Role Dossier`)의 정본 JSON 스키마입니다. [ARCHITECTURE.md](ARCHITECTURE.md)의 모든 상태명·제약과 1:1 대응합니다.

---

## 1. 구역 분리형 2계층 이벤트 원장 (`Global` vs `Case`)

케이스를 넘어 유지되는 전역 상태와 개별 케이스 진행 상태를 분리하고, 전역 원장은 보안 구역별로 물리 파일을 분리해 `open` 구역에서 `secure` 메타데이터가 재구성되는 것을 막습니다.

- **전역 `secure` 원장**: `<nerv-data>/ledger/secure/global.jsonl` (`global_seq` 단조 증가)
- **전역 `open` 원장**: `<nerv-data>/ledger/open/global.jsonl` (`global_seq` 단조 증가)
- **케이스 원장**: `<nerv-data>/cases/<caseId>/events.jsonl` (`case_seq` 단조 증가; 혼합 구역 케이스 원장은 `secure` 권한으로 보호하며 `open` 대의원에게는 투영된 태스크 입력만 전달)

```json
{
  "stream": "case:CASE-18",
  "seq": 14,
  "case_id": "CASE-18",
  "type": "hill.moved",
  "zone": "secure",
  "actor": { "kind": "coordinator", "id": "nerv" },
  "ts": "2026-11-28T06:50:00+09:00",
  "data": {
    "from": "investigating",
    "to": "coordinating",
    "reason": "payments-api와 external-research 간 공개 기능 요약 반출 및 마케팅 병행 조율 시작"
  }
}
```

### 1.1 전역 원장(`global.jsonl`) 확정 사실 이벤트

| 분류 | 이벤트 타입 | 기록 원장 및 핵심 페이로드 |
|---|---|---|
| **직군·숙련도** | `seat.proposed` | 해당 구역 원장 (`proposal_id`, `seat_id`, `archetype_id`, `case_id`) |
| | `seat.provisioned` | 해당 구역 원장 (`seat_id`, `archetype_id`, `endpoint_profile`, `allowed_namespaces[]`) |
| | `seat.retired` | 해당 구역 원장 (`seat_id`, `reason`) |
| | `reflection.recorded` | 해당 Seat 구역 원장 (`seat_id`, `case_id`, `source_zone`, `episode`) — *상위 구역 출처 텍스트는 반출 승인 없이는 적재 불가* |
| | `dream.consolidated` | 해당 Seat 구역 원장 (`seat_id`, `prev_rev`, `new_rev`, `promoted_ids[]`, `superseded_ids[]`, `archived_ids[]`) |
| | `dossier.pruned` | 해당 Seat 구역 원장 (`seat_id`, `removed_id`, `actor`: 관리자 수동 삭제 기록) |
| **산출물·반출** | `artifact.published` | 산출물 `origin_zone` 원장 (`artifact_uri`, `version`, `sha256`, `external_sourced`, `derived_from[]`) |
| | `artifact.declassified` | `secure` 원장에 반출 승인 영수증 기록 후, `open` 원장에 `@vN.public` 파생 산출물 등재 |
| | `declass.rejected` | `secure` 원장 (`declass_id`, `reason`: 스캐너 차단 또는 관리자 거절) |
| | `artifact.read` | 교차 구역(`open → secure`) 열람 감사 기록 (`artifact_uri`, `reader_seat`, `untainted_via`) |
| | `artifact.stale_marked` | 해당 산출물 원장 (`artifact_uri`, `updated_upstream_uri`) |

### 1.2 케이스 원장(`cases/<id>/events.jsonl`) 확정 사실 이벤트

| 분류 | 이벤트 타입 | 핵심 페이로드 (`HillState` 열거값은 상태머신과 1:1 일치) |
|---|---|---|
| **케이스·언덕** | `case.opened` | `baseline`, `target`, `appetite`, `zone` (초기 상태 `triage`) |
| | `evidence.recorded` | 오르막 재현 테스트·트레이스 확보 (`kind`, `artifact_ref`) |
| | `hill.moved` | `from` / `to` ∈ `triage` \| `investigating` \| `at_risk` \| `coordinating` \| `pact_drafted` \| `crest_review` \| `cell_running` \| `gate_checking` \| `integrating` \| `blocked_on_decision` \| `verified` \| `closed` (복귀 시 `resume_target` 포함) |
| | `case.closed` | `resolution` ∈ `verified` \| `discarded` \| `aborted` \| `rejected_in_triage`, `merge_commit_sha`, `measured_metrics` |
| **관리자 결정** | `decision.requested` | `decision_id`, `blocking_case`(`bool`: 비차단 병렬 요청 여부), `kind` ∈ `pact_ratify` \| `declassify` \| `provision_seat` \| `budget_tripped` \| `contest` \| `contract_retire` |
| | `decision.resolved` | `decision_id`, `selected_option` 또는 `system_action`(`defer`\|`abort_case`), `correction_note`, `source_zone` |
| **실행·통합** | `pact.ratified` | `pact_id`, `schema_version`, `revision`, `approved_by` |
| | `cell.completed` | `task_id`, `seat`, `task_class`, `delegate`, `duration_ms`, `tokens_used`, `interrupted`(`bool`) |
| | `gate.evaluated` | `scope`(`task`\|`integration`), `passed`, `runner_results[]`, `verify_model_family`, `same_model_verified`(`bool`), `citations[]` |
| | `handoff.rated` | `from_seat`, `from_zone`, `to_seat`, `to_zone`, `score`(`useful`\|`incomplete`\|`contradictory`), `note` |

---

## 2. 공유 산출물 허브 레코드 (`ArtifactRecord`)와 오염 판정

`tainted`를 정적 불변값과 혼동하지 않도록, 레코드에는 사실 속성(`origin_zone`, `external_sourced`, `untaint_approval_id`)만 기록하고 런타임이 `is_tainted = (external_sourced || has_tainted_ancestor) && untaint_approval_id == null`로 일관되게 판정합니다.

```json
{
  "artifact_uri": "market/competitor-pricing",
  "version": 2,
  "sha256": "9f86d081884c7d659a2feaa0c55ad015a3bf4f1b2b0b822cd15d6c15b0f00a08",
  "title": "국내외 협업 SaaS 4사 공개 팀 요금제 및 한도 비교표",
  "kind": "structured_json",
  "canonical": true,
  "path": "artifacts/market/competitor-pricing/v2/pricing_brief.json",
  "producer_seat": "saas-researcher",
  "producer_archetype": "market-researcher",
  "source_case_id": "CASE-16",
  "origin_zone": "open",
  "external_sourced": true,
  "untaint_approval_id": null,
  "derived_from": [],
  "stale": false,
  "gate_receipt": {
    "playbook_id": "market-researcher-v1",
    "runners_passed": ["nerv-check-json-schema", "nerv-check-url-citations"],
    "verified_by_delegate": "claude",
    "same_model_verified": false
  },
  "consumer_ratings": {
    "useful": 2,
    "incomplete": 0,
    "contradictory": 0
  },
  "created_at": "2026-11-27T14:20:00+09:00"
}
```

---

## 3. 표준 직군 배치 요청 (`SeatProposal`)과 직무 보관함 (`RoleDossier`)

### 3.1 표준 직군 기반 Seat 배치 요청 (`Seat` : `Archetype` = N : 1)

`seat_id`는 조직 내 도메인 담당 이름(`b2b-marketer`, `orders-api`)이고, `archetype_id`는 8대 표준 직군 프리셋 이름입니다.

```json
{
  "proposal_id": "seat_prop_20261128_b2b_mkt",
  "case_id": "CASE-18",
  "seat_id": "b2b-marketer",
  "archetype_id": "growth-marketer",
  "gap_reason": "선행 케이스(CASE-16)에서 등재된 market/competitor-pricing@v2와 이번에 반출 요청한 specs/team-plan-features@v1.public을 결합해 팀 요금제 런칭 실험안을 작성할 전담 마케터 Seat가 없음",
  "allowed_namespaces": ["marketing/team-plan/**"],
  "endpoint_profile": "public-gemini-agy",
  "delegate_preference": "agy",
  "zone": "open"
}
```

### 3.2 구역 출처가 검증되는 직무 보관함 (`RoleDossier`)

`zone == "open"`인 Seat의 보관함에는 `source_zone == "open"`이거나 반출 승인(`declassified_from`)을 거친 노트만 기록될 수 있습니다(`secure` 소속 `product-designer`나 `frontend-dev`가 남긴 원문 코멘트는 반출 승인 없이는 점수 집계에만 반영되고 텍스트는 차단됨).

```json
{
  "seat_id": "b2b-marketer",
  "archetype_id": "growth-marketer",
  "zone": "open",
  "dream_revision": 3,
  "budgets": {
    "max_active_tokens": 4096,
    "max_item_tokens": 256,
    "stale_case_window": 10
  },
  "maturity": {
    "completed_cases": 6,
    "verified_artifacts": 8,
    "useful_handoff_ratio": "7/8",
    "last_dream_at": "2026-11-28T06:45:00+09:00"
  },
  "standing_corrections": [
    {
      "id": "corr_01",
      "pinned": true,
      "source_zone": "open",
      "from_decision": "dec_20261128_012",
      "rule": "개인용 무료 플랜 강조 대신 사내 코드 외부 유출 차단(보안 구역 분리)을 핵심 차별점으로 최상단에 배치할 것"
    }
  ],
  "semantic_principles": [
    {
      "id": "prin_02",
      "source_zone": "open",
      "claim": "랜딩 카피 산출물 작성 시 헤드라인 28자·서브카피 60자 상한과 모바일 줄바꿈 기준을 함께 명시한다",
      "applies_when": "웹 랜딩 페이지 노출용 카피 산출물 작성 시",
      "excludes": "장문 포지셔닝 비교 메모",
      "evidence_cases": ["CASE-12", "CASE-17"],
      "cases_since_last_cited": 1
    }
  ],
  "episodic_buffer": [
    {
      "episode_id": "ep_19",
      "case_id": "CASE-17",
      "source_zone": "open",
      "lesson": "경쟁사 B사가 엔터프라이즈 요금제를 비공개 문의형으로 전환해 공개 가격 비교표에서 unknown 처리함",
      "applies_when": "협업 SaaS 가격 비교 갱신 시",
      "consolidated": false
    }
  ],
  "key_artifacts": [
    "marketing/team-plan/launch-copy@v1"
  ]
}
```

---

## 4. 표준 직군 내장 `Playbook` (`growth-marketer-v1`)

검증식(`deterministic_runners`)은 임의 명령어가 아니라 허용목록 러너 ID와 인자 슬롯만 참조합니다.

```json
{
  "playbook_id": "growth-marketer-v1",
  "archetype_id": "growth-marketer",
  "default_zone": "open",
  "required_presets": ["web-research", "browser-readonly"],
  "output_schema": "schemas/playbooks/marketing_experiment_brief.schema.json",
  "evidence_rules": [
    "참조한 공유 산출물 URI 또는 외부 공개 출처 URL을 모든 수치·비교 문장에 명시해야 함",
    "출처가 없거나 미확정인 사내 기능은 약속 문구에 포함할 수 없으며 unknown으로 남겨야 함",
    "모든 카피·캠페인 제안에는 측정 가능한 1차 전환 지표와 기각 기준(guardrail metric)이 포함되어야 함"
  ],
  "deterministic_runners": [
    { "runner_id": "nerv-check-json-schema", "cwd": ".", "args": { "schema": "schemas/playbooks/marketing_experiment_brief.schema.json", "input": "artifacts/out.json" } },
    { "runner_id": "nerv-check-citations", "cwd": ".", "args": { "input": "artifacts/out.json" } }
  ],
  "verify_rubric": [
    "Role Dossier의 standing_corrections(관리자 고정 교정 지침)와 충돌하는 문구가 없는가?",
    "참조한 상위 산출물 버전이 stale 상태가 아닌 최신 버전인가?",
    "보장할 수 없는 성능 수치나 미구현 기능을 과장 약속하지 않았는가?"
  ]
}
```

---

## 5. 관리자 결정 카드, 반출 요청 및 성숙도 예측 스키마

### 5.1 결정 수신함 카드 (`DecisionItem` — 공통 동작과 고유 선택지 분리)

```json
{
  "decision_id": "dec_20261128_003",
  "case_id": "CASE-11",
  "kind": "pact_ratify",
  "blocking_case": true,
  "headline": "주문 조회 p99 지연 개선 헌장 비준 요청 (480ms → ≤200ms)",
  "blocking_impact": "승인 전까지 orders-api 격리 Cell 구현(t1_batch_query) 대기",
  "tried_and_evidence": [
    "실행 계획 분석 결과 orders_items 단건 루프 조회(N+1)가 전체 지연의 78%(374ms) 차지 확인",
    "읽기 전용 로컬 벤치마크에서 IN 배치 조회 전환 시 스키마 변경 없이 재현 쿼리 95ms 측정"
  ],
  "options": [
    {
      "option_id": "approve_batch_only",
      "label": "(권장) 배치 조회 전환만 실행",
      "expected_outcome": "공개 API 및 DB 스키마 변경 없음, 즉시 git revert 가능, 목표 ≤200ms 충족 예상",
      "risk": "단일 주문 내 아이템 1,000개 초과 극단 케이스에서 파라미터 분할 필요 (테스트에 포함)"
    },
    {
      "option_id": "approve_with_index",
      "label": "복합 인덱스 마이그레이션까지 함께 실행",
      "expected_outcome": "p99 ≤110ms까지 추가 단축 가능",
      "risk": "운영 DB 인덱스 생성 잠금 검토 필요 (즉시 git revert 불가)"
    }
  ],
  "system_actions": ["defer", "abort_case"],
  "recommendation": "approve_batch_only"
}
```

### 5.2 산출물 비식별 공개본 반출 요청 (`DeclassificationRequest`)

```json
{
  "declass_id": "dec_declass_12",
  "case_id": "CASE-18",
  "source_artifact": "specs/team-plan-features@v1",
  "target_public_uri": "specs/team-plan-features@v1.public",
  "from_zone": "secure",
  "to_zone": "open",
  "consumer_seats": ["b2b-marketer"],
  "redacted_summary": "팀 요금제에서 사용자에게 공개되는 3가지 기능(팀 공유 보드, 감사 로그 내보내기, 역할별 승인 설정)의 사용자 관점 동작 요약. 내부 DB 테이블명 및 원가율 제외.",
  "scanner_receipt": {
    "passed": true,
    "checked_rules": ["secret_tokens", "internal_domains", "abs_file_paths", "code_blocks_over_5_lines"],
    "findings": []
  },
  "requires_human_approval": true
}
```

### 5.3 우선순위 확정형 예측 상태 (`ForecastView`)

`gates_total = 태스크 2개 + 통합 검증 1개 = 3`이며, 몬테카를로 1,000회 시뮬레이션 분포로 산출됩니다.

```json
{
  "case_id": "CASE-11",
  "hill_position": "crest_review",
  "at_risk": false,
  "gates_passed": 0,
  "gates_total": 3,
  "appetite": {
    "max_minutes": 45,
    "spent_minutes": 7,
    "max_cost_usd": 2.00,
    "spent_cost_usd": 0.60
  },
  "eta": {
    "stage": "empirical_downhill",
    "method": "monte_carlo_1000",
    "min_task_samples": 14,
    "p50_minutes": 18,
    "p85_minutes": 32,
    "note": "orders-api Seat의 patch_small 이력 14건 및 통합 검증 이력 합성 분포 기준"
  }
}
```

---

## 6. 결정 노드·오염 추출 격리·허용목록 러너가 반영된 `Pact` 정본

아래 `CASE-18`의 `Pact`는 모든 계약 제약을 만족합니다:
1. `schema_version`과 `revision`을 명시합니다.
2. OpenAPI 계약 게시(`contracts/billing-tier-api@v1`)는 게시 권한을 가진 `platform-architect`(`Archetype: architect`)가 수행하며, `external_sourced: true`인 경쟁사 가격표(`market/competitor-pricing@v2`)를 읽을 때는 쓰기 없는 정형 추출(`t0_extract_tier_limits`)을 거친 숫자 한도 값만 `secure` 구현으로 넘깁니다.
3. `b2b-marketer`(`open`)의 `t3_launch_copy_brief`는 반출 승인 결정 노드(`decision:dec_declass_12`)와 직군 배치 결정 노드(`decision:dec_prov_b2b_mkt`)를 `depends_on`에 명시하여 타임라인 역전을 원천 방지하며, 실행 시에는 `secure` 태스크 정보가 제거된 **투영 명세(`t3` 단독 뷰)**만 전달받습니다.
4. 모든 `verify_cmds`는 허용목록 `runner_id`와 명시적 `cwd`를 사용합니다.

```json
{
  "schema_version": 1,
  "pact_id": "pact_20261128_team_plan_launch",
  "revision": 1,
  "case_id": "CASE-18",
  "zone": "secure",
  "outcome_forecast": {
    "baseline": { "team_plan_spec": "specs/team-plan-features@v1", "launch_experiments": 0 },
    "target": { "team_plan_api_breaking": 0, "launch_experiments": 3 },
    "blast_radius": ["contracts/openapi/billing", "services/billing", "ArtifactHub:marketing/team-plan/launch-copy"],
    "compatibility": "backward_compatible",
    "rollback": "instant_git_revert"
  },
  "tasks": [
    {
      "task_id": "t0_extract_tier_limits",
      "task_class": "research",
      "seat": "platform-architect",
      "zone": "secure",
      "mode": "consult_extract_only",
      "delegate": "agy",
      "depends_on": [],
      "hub_inputs": ["market/competitor-pricing@v2"],
      "non_goals": ["코드·스펙 파일 쓰기 금지 — 정형 숫자/열거형 한도 표만 추출"],
      "outputs": ["scratch/extracted_seat_limits.json"],
      "handoff": {
        "answer_as": "자유 텍스트 필드가 없는 schemas/seat_limits_numeric.schema.json 준수 JSON",
        "so_that": "외부 문서의 프롬프트 인젝션을 차단한 상태로 과금 스펙의 기본 좌석 수 상한 참고"
      },
      "budget": { "max_minutes": 5, "max_tokens": 40000, "max_retries": 1 },
      "verify_cmds": [
        { "runner_id": "nerv-check-strict-extract", "cwd": ".", "args": { "schema": "schemas/seat_limits_numeric.schema.json", "input": "scratch/extracted_seat_limits.json" } }
      ]
    },
    {
      "task_id": "t1_billing_contract",
      "task_class": "spec",
      "seat": "platform-architect",
      "zone": "secure",
      "delegate": "claude",
      "depends_on": ["task:t0_extract_tier_limits"],
      "hub_inputs": ["specs/team-plan-features@v1"],
      "local_inputs": ["scratch/extracted_seat_limits.json"],
      "non_goals": ["기존 개인 요금제 응답 필드 삭제·변경 금지"],
      "publish_artifacts": ["contracts/billing-tier-api@v1"],
      "handoff": {
        "answer_as": "하위호환 팀 요금제 OpenAPI 3.1 명세 파일",
        "so_that": "billing-api가 깨짐 없는 계약을 구현하기 위함"
      },
      "budget": { "max_minutes": 10, "max_tokens": 80000, "max_retries": 2 },
      "verify_cmds": [
        { "runner_id": "oasdiff-breaking", "cwd": "contracts/openapi/billing", "args": { "base": "main" } }
      ]
    },
    {
      "task_id": "t2_billing_impl",
      "task_class": "patch_small",
      "seat": "billing-api",
      "zone": "secure",
      "delegate": "codex",
      "depends_on": ["task:t1_billing_contract"],
      "hub_inputs": ["contracts/billing-tier-api@v1"],
      "non_goals": ["services/orders/** 수정 금지"],
      "publish_artifacts": [],
      "handoff": {
        "answer_as": "단위·경합 테스트를 통과한 Cell 브랜치 커밋",
        "so_that": "Integration Cell이 하위호환 과금 엔드포인트를 병합하기 위함"
      },
      "budget": { "max_minutes": 20, "max_tokens": 180000, "max_retries": 2 },
      "verify_cmds": [
        { "runner_id": "go-test", "cwd": "services/billing", "args": { "race": true, "pkg": "./..." } }
      ]
    },
    {
      "task_id": "t3_launch_copy_brief",
      "task_class": "spec",
      "seat": "b2b-marketer",
      "zone": "open",
      "playbook_id": "growth-marketer-v1",
      "delegate": "agy",
      "depends_on": ["decision:dec_prov_b2b_mkt", "decision:dec_declass_12"],
      "hub_inputs": ["market/competitor-pricing@v2"],
      "pending_declass_inputs": ["declass:dec_declass_12->specs/team-plan-features@v1.public"],
      "non_goals": ["미승인 사내 기능 추정 금지", "할인율 임의 확정 금지"],
      "publish_artifacts": ["marketing/team-plan/launch-copy@v1"],
      "handoff": {
        "answer_as": "타깃별 헤드라인·근거 출처·전환 실험 가설 3종 JSON",
        "so_that": "관리자와 product-designer가 랜딩 실험 설계에 참조하기 위함"
      },
      "budget": { "max_minutes": 10, "max_tokens": 120000, "max_retries": 1 },
      "verify_cmds": [
        { "runner_id": "nerv-check-json-schema", "cwd": ".", "args": { "schema": "schemas/playbooks/marketing_experiment_brief.schema.json", "input": "artifacts/out.json" } },
        { "runner_id": "nerv-check-citations", "cwd": ".", "args": { "input": "artifacts/out.json" } }
      ]
    }
  ]
}
```
