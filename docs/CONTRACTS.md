# NERV — 데이터/산출물/직군 계약 명세

[↑ 프로젝트 README](../README.md) | [← 요구사항 정의서](REQUIREMENTS.md) | [← 아키텍처 명세](ARCHITECTURE.md) | [인간 중심 UX 설계 →](UX_DESIGN.md) | [핵심 유스케이스 →](USECASES.md) | [클래스 설계 →](CLASS_DIAGRAM.md) | [운영 가이드 →](OPERATIONS.md) | [웹 콘솔 설계 →](WEB_UI.md)

> **정본 스키마 명세 (2026-11-29).** 구역 분리형 2계층 원장, 오염 해제 영수증(`untainted_via`), 결정 노드 선언형 `Pact` 및 `ProjectedTaskSpec`, 직무 보관함(`Role Dossier`), 외부 커넥터 링크(`ExternalLink`), 비용/승인 품질 투영(`UsageProjection`) 및 웹 BFF REST/WebSocket 와이어 계약의 정본 JSON 스키마입니다. [ARCHITECTURE.md](ARCHITECTURE.md)의 모든 상태명/제약과 1:1 대응합니다.

---

## 1. 구역 분리형 2계층 이벤트 원장 (`Global` vs `Case`)

케이스를 넘어 유지되는 전역 상태와 개별 케이스 진행 상태를 분리하고, 전역 원장은 보안 구역별로 물리 파일을 분리해 `open` 구역에서 `secure` 메타데이터가 재구성되는 것을 막습니다. 모든 원장 레코드는 동일한 엔벨로프 필드(`schema_version`, `stream`, `seq`, `type`, `zone`, `actor`, `ts`, `data`)를 사용하며, `seq`는 각 `stream` 안에서 `1`부터 단조 증가합니다.

- **전역 `secure` 원장**: `<nerv-data>/ledger/secure/global.jsonl` (`stream: "global:secure"`, `seq` 단조 증가)
- **전역 `open` 원장**: `<nerv-data>/ledger/open/global.jsonl` (`stream: "global:open"`, `seq` 단조 증가)
- **케이스 원장**: `<nerv-data>/cases/<caseId>/events.jsonl` (`stream: "case:<caseId>"`, `seq` 단조 증가; 혼합 구역 케이스 원장은 `secure` 권한으로 보호하며 `open` 대의원에게는 §6.2의 투영 명세만 전달)

```json
{
  "schema_version": 1,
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
    "reason": "platform-architect와 saas-researcher 산출물 결합 및 공개 기능 요약 반출 조율 시작"
  }
}
```

### 1.1 전역 원장(`global.jsonl`) 확정 사실 이벤트

| 분류 | 이벤트 타입 | 기록 원장 (`stream`) 및 핵심 페이로드 |
|---|---|---|
| **직군/숙련도/가용성** | `seat.proposed` | 해당 구역 원장 (`proposal_id`, `decision_id`, `seat_id`, `archetype_id`, `case_id`) |
| | `seat.provisioned` | 해당 구역 원장 (`seat_id`, `archetype_id`, `endpoint_profile`, `allowed_namespaces[]`, `tool_presets[]`) |
| | `seat.delegate_switched` | 해당 구역 원장 (`seat_id`, `prev_delegate`, `new_delegate`, `prev_endpoint`, `new_endpoint`, `prev_model`, `new_model`, `reason`, `decision_id` — 3축 전환 시 `Role Dossier` 무손실 승계) |
| | `seat.retired` | 해당 구역 원장 (`seat_id`, `reason`) |
| | `delegate.status_changed` | 해당 구역 원장 (`delegate`, `model_family`, `zone`, `state`, `quota`, `active_case_id`, `recovery_hint`) |
| | `reflection.recorded` | 해당 Seat 구역 원장 (`seat_id`, `case_id`, `source_zone`, `declassified_from`, `episode`) — *상위 구역 출처 텍스트는 반출 영수증 없이는 적재 불가* |
| | `dream.consolidated` | 해당 Seat 구역 원장 (`seat_id`, `prev_rev`, `new_rev`, `promoted_ids[]`, `superseded_ids[]`, `archived_ids[]`) |
| | `dossier.pruned` | 해당 Seat 구역 원장 (`seat_id`, `removed_id`, `actor`: 관리자 수동 삭제 기록) |
| **산출물/반출** | `artifact.published` | 산출물 `origin_zone` 원장 (`artifact_uri`, `version`, `sha256`, `external_sourced`, `untainted_via`, `derived_from[]`) |
| | `artifact.declassified` | `secure` 원장에 반출 승인 영수증(`declass_id`, `decision_id`, `source_uri`, `source_sha256`, `target_public_uri`, `public_payload_sha256`, `approved_by`) 기록 후, `open` 원장에 `artifact.published`(`declassified_from_declass_id` 포함) 등재 |
| | `artifact.declass_rejected` | `secure` 원장 (`declass_id`, `decision_id`, `source_uri`, `source_sha256`, `stage`: `scanner`\|`manager`, `reasons[]`) |
| | `artifact.read` | **`secure` 전역 원장** (`artifact_uri`, `version`, `sha256`, `origin_zone`, `reader_seat`, `case_id`, `task_id`, `untainted_via`) — *`open → secure` 상향 열람 감사 시 내부 Seat 이름이 `open`에 노출되지 않도록 반드시 `secure` 원장에 기록* |
| | `artifact.stale_marked` | 해당 산출물 원장 (`artifact_uri`, `version`, `updated_upstream_uri`) |
| **피드백/이슈/릴리즈** | `feedback.recorded` | 출처 구역 원장 (`feedback_id`, `channel`, `origin_zone`, `external_sourced`, `external_ref`, `external_url`, `summary`, `linked_issue_id`) |
| | `issue.opened` | 해당 구역 원장 (`issue_id`, `external_ref`, `external_url`, `external_pr_refs[]`, `external_pr_urls[]`, `title`, `kind`, `severity`, `status`, `feedback_ids[]`, `target_release_id`) |
| | `issue.handling_set` | 운영자가 지정한 처리 유형. 빈 값이면 자동 분류로 복귀 (`issue_id`, `handling`) |
| | `issue.dependencies.updated` | GitHub 정방향·역방향 관계 스냅샷과 조회 실패 상태. 이슈 키는 커넥터와 저장소를 포함한 참조의 해시다. |
| | `issue.updated` | 해당 구역 원장 (`issue_id`, `status`, `active_case_id`, `target_release_id`) |
| | `stage.generic_changed` | secure 전역 원장. workspace_id와 id별 문서 검토·승인·승격 명령, expected_revision과 인증된 actor. 릴리즈 상태 변경 없음 |
| | `release.planned` | 해당 구역 원장 (`release_id`, `version`, `freeze_date`, `release_date`, `test_schedule[]`, `deployment`) |
| | `release.rerun_claimed` | secure 원장. 저장된 실패 대응 결정의 재실행을 한 번만 예약합니다. `decision_id`, `scope`는 실행 시작이나 성공을 증명하지 않습니다. |
| | `release.test_updated` | 해당 구역 원장 (`release_id`, `milestone_id`, `status`, `artifact_uri`) |
| | `release.deployed` | 해당 구역 원장 (`release_id`, `version`, `candidate_sha`, `deploy_decision_id`) |
| | `release.rolled_back` | 해당 구역 원장 (`release_id`, `rolled_back_to_ref`, `rolled_back_at`, `reason`, `actor`) |
| | `release.doc_published` | 대상 문서 구역 원장 (`entity_kind: "release"`, `entity_id`, `provider`: `obsidian`\|`confluence`, `source_name`, `doc_id`, `version`, `url`, `rel_path`, `sha256`, `authority: "release_notes_draft"`, `preserved_existing`) |
| | `case.dependencies.updated` | `case_id`, `workspace_id`, `prerequisite_cases` 전체 교체. 구역 원장 순번으로 동시 변경을 거부한다. 스트림 구독자는 그래프를 재조회한다. |
| | `release.pr_merged` | `release_id`, `case_id`, `connector`, `repo`, `pr_number`, `pr_url`, `merge_method`, `merge_sha`, `merged` (릴리즈 준비 단계에서 포함 케이스 PR을 머지하고 감사 기록을 남김) |
| **런타임 구성 감사** | `runtime.configured` | **`secure` 전역 원장** (`deployment_tier`, `config_sha256`, `scheduler_enabled`, `changed_sections[]` — 웹 설정 저장 감사 기록) |
| **에이전트 조직 최적화 제안** | `org.proposal.created` | 해당 구역 전역 원장 (`proposal_id`, `version: 1`, `scope`, `snapshot_id`, `action_kind`, `alternatives[]`, `proposed_config`, `config_hash`, `target_node`) |
| | `org.proposal.revised` | 해당 구역 전역 원장 (`proposal_id`, `version`, `snapshot_id`, `proposed_config`, `config_hash`, `state`) |
| | `org.proposal.approved` | 해당 구역 전역 원장 (`proposal_id`, `approved_by`, `approved_at`, `approved_version`, `approved_hash`, `target_node`) |
| | `org.proposal.deferred` | 해당 구역 전역 원장 (`proposal_id`, `defer_until`, `decision_reason`) |
| | `org.proposal.rejected` | 해당 구역 전역 원장 (`proposal_id`, `decision_reason`) |
| **에이전트 조직 프로비저닝** | `org.provision.started` | 해당 구역 전역 원장 (`provision_id`, `proposal_id`, `approved_version`, `approved_hash`, `target_node`, `correlation_id`, `owner_instance_id`, `lease_until` — `AppendGlobalIfSeq` CAS 선점 및 실행권 lease) |
| | `org.provision.step_started` | 해당 구역 전역 원장 (`provision_id`, `step`, `idempotency_key`) |
| | `org.provision.step_completed` | 해당 구역 전역 원장 (`provision_id`, `step`, `idempotency_key`, `evidence`) |
| | `org.provision.failed` | 해당 구역 전역 원장 (`provision_id`, `step`, `error`, `applied_changes[]`, `recoverable`) |
| | `org.provision.completed` | 해당 구역 전역 원장 (`provision_id`, `proposal_id`, `seat_id`, `workspace_ids[]`, `repo_id`, `area_key`, `applied_at`, `team_roles_revision`, `notified_once`) |

### 1.2 케이스 원장(`cases/<id>/events.jsonl`) 확정 사실 이벤트

| 분류 | 이벤트 타입 | 핵심 페이로드 (`HillState` 및 `DecisionKind` 열거값은 코어/상태머신과 1:1 일치) |
|---|---|---|
| **케이스/언덕** | `case.opened` | `goal`, `baseline`, `target`, `appetite`, `zone` (초기 상태 `triage`) |
| | `evidence.recorded` | 오르막 재현 테스트/트레이스 확보 (`kind`, `artifact_ref`) |
| | `hill.moved` | `from` / `to` ∈ `triage` \| `investigating` \| `at_risk` \| `coordinating` \| `pact_drafted` \| `crest_review` \| `cell_running` \| `gate_checking` \| `integrating` \| `blocked_on_decision` \| `verified` \| `closed` (복귀 시 `resume_target` 포함) |
| | `case.closed` | `resolution` ∈ `verified` \| `discarded` \| `aborted` \| `rejected_in_triage`, `merge_commit_sha`, `measured_metrics` |
| **관리자 결정** | `decision.requested` | `decision_id`(`dec_*`), `ref_id`(연관 이슈 ID/`pact_id`/`sprop_*`/`decl_*`/`release_id` 선택), `target_sha256`(비준 대상 본문 해시 선택), `risk_tier`(`low`\|`medium`\|`high`), `blocking_case`(`bool`: `true`면 케이스 전체를 `blocked_on_decision`으로 정지, `false`면 진행 유지하고 의존 태스크만 대기), `kind` ∈ `case_propose` \| `pact_ratify` \| `declassify` \| `provision_seat` \| `budget_tripped` \| `retries_exhausted` \| `contest` \| `contract_retire` \| `untaint_approve` \| `tainted_merge_approve` \| `deploy_approve` \| `milestone_waive` \| `delegate_failover` |
| | `decision.inquired` | 결정 전 관리자 질의 및 응답 기록 (`inquiry_id`, `decision_id`, `target_seat`, `delegate`, `question`, `answer`, `source`: `delegate_consult`\|`context_brief`\|`security_alert`, `error`) |
| | `decision.resolved` | `decision_id`, `action`(`option_id` 또는 `defer`\|`abort_case`), `correction_note`, `source_zone` |
| **헌장/실행/통합** | `pact.drafted` | `pact_id`, `schema_version`, `revision`, `pact_sha256` |
| | `pact.revised` | `pact_id`, `prev_revision`, `revision`, `prev_pact_sha256`, `pact_sha256`, `reason` |
| | `pact.ratified` | `pact_id`, `decision_id`(`dec_*` 또는 무인 통과 시 `auto_loop1`), `schema_version`, `revision`, `pact_sha256`, `approved_by` (비준 시점 본문 해시 고정) |
| | `cell.checkpoint` | 입력 대기 또는 검증 실패 시 보관한 변경. `step`, `seat`, `session`, `repo`, `branch`, `base`, `head`로 재개 대상을 식별하고 통합 후 SHA를 비웁니다. |
| | `cell.completed` | `task_id`, `seat`, `task_class`, `mode`, `delegate`, `model_family`, `duration_ms`, `tokens_used`, `untainted_via`, `interrupted`(`bool`) |
| | `gate.evaluated` | `receipt_id`, `scope`(`task`\|`integration`), `task_id`, `passed`, `runner_results[]`, `producer_delegate`, `producer_model_family`, `verifier_delegate`, `verifier_model_family`, `same_model_verified`(`bool`), `citations[]` |
| | `assignment.result_submitted` | 배정과 연결된 제출 ID, 담당 좌석·세션, 실행 ID, 단계와 선택적 Todo ID, 보고서. 같은 키의 재전송은 기존 제출을 반환하며 단계 상태는 별도로 판정합니다. |
| | `peer.work_updated` | 동료 작업의 요청 ID, 요청·담당 세션, 단계, 요청 본문, 기대 결과, 실행 및 회신 상태, 커밋 |
| | `handoff.rated` | `from_seat`, `from_zone`, `to_seat`, `to_zone`, `score`(`useful`\|`incomplete`\|`contradictory`), `note` |
| **문서 근거/회고** | `doc.referenced` | `ref_id`, `provider`(`obsidian`\|`confluence`), `source_name`, `doc_id`, `title`, `decision_id`, `origin_zone`, `authority`(`reference_only` — 승인 지식과 엄격 분리), `reviewed_version`, `reviewed_sha256`, `snapshot_excerpt` |
| | `retro.exported` | `case_id`, `vault`, `rel_path`, `sha256`, `zone`, `authority`(`retrospective_draft` — 미승인 마크다운 회고 노트 내보내기 기록) |
| | `case.pr_linked` | `connector`, `repo`, `number`, `url`, `head_branch`, `base_branch`, `head_sha`, `title` (자동 PR 워크플로우로 생성·갱신된 케이스 PR 메타데이터 기록) |
| | `case.workspace_assigned` | `workspace_id`, `prev_workspace_id`, `assigned_session` (워크스페이스 미지정 케이스에 사후 워크스페이스 귀속 및 세션 정합성 반영) |
| | `case.assigned` | `assigned_seat`, `assigned_session`, `previous_seat`, `previous_session`, `reason` (케이스 담당 컴패니언·세션 재배정 즉시 반영; 실행 상태·이력·산출물·릴리즈 귀속 보존) |
| | `case.dispatch` | 조사 요청 출처·요청 ID·좌석과 큐 진입 위치, 인계 및 실제 호출 ID. 미완료 조사 재개는 hill 이동의 follow_up을 원장 순번으로 1회 인수한다. |
| | `case.seat_recommended` | 재추천 결과가 바뀔 때 `required` (cell_write / repo_read / unknown), `path` (judge / fallback / single / blocked), `selected`, `reason`, `candidates[]` (seat_id, eligible, reason)를 기록한다. 최초 추천과 승인 시 재판정은 각각 `case.opened`와 `hill.moved`의 `seat_recommendation`에 같은 형식으로 기록한다. 재추천 자체는 담당자 변경이나 작업 증빙으로 집계하지 않는다. |
| | `case.project_settings` | 케이스별 프로젝트 설정 권한 부여·회수, 변경안과 승인·거절·복구, 적용 전후의 허용 필드, 담당자·시각·사유를 기록한다. |
| | `defect.observed` | 원 작업 회귀 또는 판단 보류 기록. 재현과 후보 대조 결과를 보존하며 승인 효력이 없다. |
| | `case.scope_expanded` | 운영자가 승인한 원본 케이스, 결정 ID와 대상별 수정 범위, 완료 기준, 검증 항목. 대상에서만 재생해 기존 판정과 검증을 갱신한다. |
| | `case.retry_updated` | 명시적 재개 또는 선행 배포 대기 중인 검증 결과와 검증 범위 식별값. 운영자 보류는 결재 원장에서 복원한다. |
| | `case.release_options_updated` | `target_release_id`, `auto_merge_on_verify` (케이스의 대상 릴리즈 자동 편입 및 검증 완료 시 PR 자동 Merge 옵션 변경) |

---

## 2. 공유 산출물 허브 레코드 (`ArtifactRecord`)와 오염 판정식

`tainted`를 정적 불변값과 혼동하지 않도록 레코드에는 사실 속성(`origin_zone`, `external_sourced`, `untainted_via`)만 기록하고, 런타임이 아래 규칙으로 일관되게 판정합니다.

- **오염 판정식**:
  `is_tainted = (external_sourced || has_tainted_input) && untainted_via == null`
- **입력 전파 범위(`has_tainted_input`)**: 산출물 또는 로컬 출력을 생성한 태스크가 참조한 **`derived_from`(정본 계보), `hub_inputs`(허브 입력), `local_inputs`(케이스 로컬 입력) 세 경로 중 하나라도 평가 시점에 `is_tainted == true`이면** `has_tainted_input = true`가 됩니다.
- **유효 오염 해제 경로(`untainted_via`)**:
  1. `"strict_extract:<gate_receipt_id>"`: 쓰기 권한이 없는 `mode: "consult_extract_only"` 태스크가 자유 산문 필드가 금지된 정형 스키마 러너(`nerv-check-strict-extract`)와 독립 검증을 통과한 경우 자동 부여됩니다. 따라서 정형 추출 출력(`scratch/extracted_seat_limits.json`)은 `is_tainted == false`가 되어 후속 `secure` 구현 태스크(`t1`, `t2`)를 오염시키지 않습니다.
  2. `"human_approval:<decision_id>"`: 관리자가 원문을 직접 검토하고 `untaint_approve` 결정 카드를 승인한 경우 부여됩니다.

```json
{
  "artifact_uri": "market/competitor-pricing",
  "version": 2,
  "sha256": "6a3f91c8d40e72b5a1983f4d7e1029bc84a651d20f7e38c91b42a560d8e71c34",
  "title": "국내외 협업 SaaS 4사 공개 팀 요금제 및 한도 비교표",
  "kind": "structured_json",
  "canonical": true,
  "path": "artifacts/market/competitor-pricing/v2/pricing_brief.json",
  "producer_seat": "saas-researcher",
  "producer_archetype": "market-researcher",
  "source_case_id": "CASE-16",
  "origin_zone": "open",
  "external_sourced": true,
  "untainted_via": null,
  "derived_from": [],
  "stale": false,
  "gate_receipt": {
    "receipt_id": "gate_20261127_041",
    "playbook_id": "market-researcher-v1",
    "runners_passed": ["nerv-check-json-schema", "nerv-check-citations"],
    "producer_delegate": "agy",
    "producer_model_family": "google-gemini",
    "verifier_delegate": "claude",
    "verifier_model_family": "anthropic-claude",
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

> **운영자 초기 참조 등재 예외 (`operator_bootstrap`)**: `nerv hub publish`는 기본적으로 비정본(`canonical: false`)으로만 기록되며 에이전트가 정본을 직접 올리는 우회로로 쓸 수 없습니다. 운영자가 초기 참조 명세를 시드할 때만 명시적 `-bootstrap` 플래그를 요구하며, 이때 `gate_receipt`는 `{"receipt_id": "operator_bootstrap"}`(`verifier_delegate` 비움, `GateReceipt.IsVerifiedGate() == false`)로 기록되어 자동 교차 검증(`Verify Gate`)을 통과한 정본 영수증과 엄격히 구분됩니다.

---

## 3. 표준 직군 배치 요청 (`SeatProposal`)과 직무 보관함 (`RoleDossier`)

### 3.1 표준 직군 기반 신규 Seat 배치 요청 (`Seat` : `Archetype` = N : 1)

`proposal_id`(`sprop_*`)는 배치 제안 자체의 식별자이며, 결정 수신함에 상정될 때 생성되는 결정 카드 식별자 `decision_id`(`dec_*`)와 명시적으로 연결됩니다. `Pact`의 `depends_on`은 언제나 `decision:<decision_id>` 이름공간만 참조합니다.

```json
{
  "proposal_id": "sprop_20261128_001",
  "decision_id": "dec_20261128_001",
  "case_id": "CASE-18",
  "seat_id": "b2b-marketer",
  "archetype_id": "growth-marketer",
  "gap_reason": "선행 케이스(CASE-16)에서 등재된 market/competitor-pricing@v2와 이번에 반출 요청한 specs/team-plan-features@v1.public을 결합해 팀 요금제 런칭 실험안을 작성할 전담 마케터 Seat가 없음",
  "allowed_namespaces": ["marketing/team-plan/**"],
  "tool_presets": ["web-research", "browser-readonly"],
  "endpoint_profile": "public-gemini-agy",
  "delegate_preference": "agy",
  "zone": "open"
}
```

### 3.2 구역 출처가 검증되는 숙련 Seat의 직무 보관함 (`RoleDossier`)

위 §3.1의 `b2b-marketer`는 이제 막 배치를 요청한 초급 Seat(완료 0건)이므로, 아래 예시는 이미 6건의 조사를 완수한 기존 `open` 구역 Seat인 `saas-researcher`의 보관함입니다. `zone == "open"`인 Seat에는 `source_zone == "open"`이거나 반출 승인(`declassified_from`) 영수증이 있는 노트만 기록됩니다.

```json
{
  "seat_id": "saas-researcher",
  "archetype_id": "market-researcher",
  "zone": "open",
  "dream_revision": 3,
  "budgets": {
    "max_active_tokens": 4096,
    "max_item_tokens": 256,
    "max_episodic_buffer": 16,
    "dream_trigger_episodes": 5,
    "stale_case_window": 10
  },
  "maturity": {
    "completed_cases": 6,
    "verified_artifacts": 8,
    "useful_handoffs": 7,
    "rated_handoffs": 8,
    "last_dream_at": "2026-11-28T06:45:00+09:00"
  },
  "standing_corrections": [
    {
      "id": "corr_01",
      "pinned": true,
      "source_zone": "open",
      "declassified_from": {
        "declass_id": "decl_20261125_004",
        "origin_zone": "secure"
      },
      "from_decision": "dec_20261125_004",
      "rule": "경쟁사 비교표 작성 시 비공개 엔터프라이즈 협의 요금제는 추정치를 적지 말고 반드시 unknown으로 표기할 것"
    }
  ],
  "semantic_principles": [
    {
      "id": "prin_02",
      "source_zone": "open",
      "claim": "SaaS 좌석당 단가 수집 시 연간 약정 할인가와 월간 정가를 분리된 수치 필드로 기록한다",
      "applies_when": "B2B SaaS 요금제 비교 산출물 작성 시",
      "excludes": "단순 기능 유무 체크리스트 조사",
      "evidence_cases": ["CASE-12", "CASE-16"],
      "cases_since_last_cited": 1
    }
  ],
  "episodic_buffer": [
    {
      "episode_id": "ep_19",
      "case_id": "CASE-16",
      "source_zone": "open",
      "lesson": "경쟁사 B사가 2026년 11월 개편에서 감사 로그 내보내기를 팀 플랜 기본 제공으로 이동함",
      "applies_when": "협업 SaaS 팀 플랜 기능 비교 갱신 시",
      "consolidated": false
    }
  ],
  "key_artifacts": [
    "market/competitor-pricing@v2"
  ]
}
```

---

## 4. 허용목록 러너 규격과 표준 직군 `Playbook` (`growth-marketer-v1`)

### 4.1 내장 검증 러너 허용목록 및 슬롯 바인딩 규약

검증식(`deterministic_runners`, `verify_cmds`)은 임의의 파일 경로나 셸 문자열을 직접 받지 않고, 태스크에 선언된 입출력 슬롯 참조(`$slot:local_output[0]`, `$slot:publish_artifact[0]`)와 고정 옵션만 받습니다. 코디네이터는 `Verify Cell` 안에서 슬롯 참조를 실제 산출물 경로로 치환해 실행합니다.

| `runner_id` | 허용 인자 키 | 검증 내용 |
|---|---|---|
| `nerv-check-json-schema` | `schema`, `input`(`$slot:*`) | 지정된 JSON Schema 초안 준수 여부 검사 |
| `nerv-check-citations` | `input`(`$slot:*`) | 모든 수치/비교 주장에 허브 URI 또는 유효 출처 URL이 1:1 매핑되었는지 검사 |
| `nerv-check-strict-extract` | `schema`, `input`(`$slot:*`) | 숫자/열거형/검증 식별자만 허용하고 자유 산문 필드가 없는지 검사(통과 시 `strict_extract` 오염 해제 영수증 발급) |
| `go-test` | `pkg`, `race`(`bool`) | 지정 `cwd` 내 Go 단위/경합 테스트 실행 |
| `gradle-test` | `module` | 지정 Gradle 서브모듈 `test` 태스크 실행 |
| `cargo-test` | `package` | 지정 Rust 패키지 테스트 실행 |
| `buf-lint` / `buf-breaking` | `against` | Protobuf 스키마 린트 및 하위호환 파괴 여부 검사 |
| `oasdiff-breaking` | `base_spec`, `revision_spec` | 기준 OpenAPI 파일 대비 개정 명세 파일의 파괴적 변경 0건 검사 |

### 4.2 `growth-marketer-v1` 플레이북 예시

```json
{
  "playbook_id": "growth-marketer-v1",
  "archetype_id": "growth-marketer",
  "default_zone": "open",
  "tool_presets": ["web-research", "browser-readonly"],
  "output_schema": "schemas/playbooks/marketing_experiment_brief.schema.json",
  "evidence_rules": [
    "참조한 공유 산출물 URI 또는 외부 공개 출처 URL을 모든 수치/비교 문장에 명시해야 함",
    "출처가 없거나 미확정인 사내 기능은 약속 문구에 포함할 수 없으며 unknown으로 남겨야 함",
    "모든 카피/캠페인 제안에는 측정 가능한 1차 전환 지표와 기각 기준(guardrail metric)이 포함되어야 함"
  ],
  "deterministic_runners": [
    {
      "runner_id": "nerv-check-json-schema",
      "cwd": ".",
      "args": {
        "schema": "schemas/playbooks/marketing_experiment_brief.schema.json",
        "input": "$slot:publish_artifact[0]"
      }
    },
    {
      "runner_id": "nerv-check-citations",
      "cwd": ".",
      "args": {
        "input": "$slot:publish_artifact[0]"
      }
    }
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
  "ref_id": "pact_20261128_orders_n1",
  "target_sha256": "b91d8c0f43e27a61580d9f4c2b3a17e6509c8d4f32e1b0a765984321fedcba09",
  "case_id": "CASE-11",
  "kind": "pact_ratify",
  "risk_tier": "medium",
  "blocking_case": true,
  "headline": "주문 조회 p99 지연 개선 헌장 비준 요청 (480ms → ≤200ms)",
  "blocking_impact": "승인 전까지 케이스가 crest_review 상태에서 내리막(cell_running) 진입 대기",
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
  "approve_options": ["approve_batch_only", "approve_with_index"],
  "system_actions": ["defer", "abort_case"],
  "recommendation": "approve_batch_only"
}
```

> 기본 고위험(`risk_tier: "high"`) 결정 유형은 `declassify`, `contract_retire`, `untaint_approve`, `tainted_merge_approve`, `deploy_approve`, `milestone_waive`, `contest` 7종입니다. `approve_options[]`에 포함된 승인 선택지를 제출할 때는 서버가 발급한 미사용 `evtok_*` 일회용 근거 열람 토큰이 필수입니다(`contest` 카드의 `"retry_task"`처럼 재실행을 지시하는 비승인 선택지는 토큰 없이 선택 가능).

### 5.2 해시 고정형 산출물 비식별 반출 요청 (`DeclassificationRequest`)

원본 산출물 해시(`source_sha256`)와 반출할 공개 파생본 파일의 해시(`public_payload_sha256`)를 모두 요청서에 고정합니다. 관리자가 `decision_id`를 승인하는 시점에 두 해시 중 하나라도 바뀌어 있으면(TOCTOU 변조) 반출은 즉시 거절됩니다.

```json
{
  "declass_id": "decl_20261128_002",
  "decision_id": "dec_20261128_002",
  "case_id": "CASE-18",
  "source_artifact": "specs/team-plan-features@v1",
  "source_sha256": "3c7a89f120d4b6e8519a02c47f83d61be90425a7c1836d509e24b71a8f356c91",
  "target_public_uri": "specs/team-plan-features@v1.public",
  "from_zone": "secure",
  "to_zone": "open",
  "consumer_seats": ["b2b-marketer"],
  "public_payload_path": "scratch/declass/team-plan-features.v1.public.md",
  "public_payload_sha256": "81d4f07c29b5e631a4809c72e5b16d3f09a4782c61e53b90d472a81c5f603e28",
  "public_content_preview": "팀 요금제 공개 기능 3종 요약:\n1. 팀 공유 보드 (최대 50명 동시 편집)\n2. 감사 로그 CSV 내보내기\n3. 역할별 반출 승인 권한 설정",
  "redaction_notes": "내부 DB 테이블명(billing_ledger_v2) 및 엔터프라이즈 원가율 산식 제거 완료",
  "scanner_receipt": {
    "passed": true,
    "checked_rules": ["secret_tokens", "internal_domains", "abs_file_paths", "code_blocks_over_5_lines"],
    "findings": []
  },
  "requires_human_approval": true
}
```

### 5.3 우선순위 확정형 예측 상태 (`ForecastView`)

`hill_position == "at_risk"` 자체가 오르막 정체 경보를 나타내므로 중복 불리언을 두지 않습니다. 표본 수는 최소 요구 임계값(`required_min_samples: 5`)과 미완료 태스크 중 실제 최소 관측 표본 수(`observed_min_samples`)를 분리해 표기합니다.

```json
{
  "case_id": "CASE-11",
  "hill_position": "crest_review",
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
    "required_min_samples": 5,
    "observed_min_samples": 14,
    "p50_minutes": 18,
    "p85_minutes": 32,
    "note": "orders-api Seat의 patch_small 이력 14건 및 통합 검증 이력 합성 분포 기준"
  }
}
```

---

## 6. 결정 노드 선언형 `Pact` 정본과 `open` 구역 투영 명세 (`ProjectedTaskSpec`)

### 6.1 `CASE-18` 전체 `Pact` (`secure` 원장 보관 정본)

아래 `Pact`는 모든 계약 제약을 만족합니다:
1. `decisions[]` 배열에 태스크가 의존하는 모든 결정 노드(`dec_20261128_001`, `dec_20261128_002`)와 반출 승인이 잠금 해제하는 공개 산출물(`unlocks_artifacts`)을 명시적으로 선언합니다.
2. 모든 태스크는 동일한 입출력 필드(`mode`, `hub_inputs`, `local_inputs`, `local_outputs`, `publish_artifacts`)를 사용합니다.
3. `t0_extract_tier_limits`는 `mode: "consult_extract_only"` + `nerv-check-strict-extract`를 통과해 `untainted_via: "strict_extract:<receipt>"` 영수증을 받으므로, 이를 `local_inputs`로 읽는 `t1_billing_contract`와 후속 `t2_billing_impl`은 오염되지 않습니다.
4. 각 태스크는 선택 필드로 **고위험 2인 이종 검증 정족수(`verify_quorum`: 기본 `1`, 고위험 `2` — `1:1` 판정 불일치 시 `contest` 결정 상정)**와 **정량 지표 경쟁 실행(`fan_out: 2` + 필수 `winner_metric`, 예: `"runner:go-test@p99_ms:min"`, `"local_output:bench.json@p99_ms:min"`, `"p99_ms:min"`)**을 선언할 수 있습니다. `winner_metric` 없이 `fan_out > 1`을 선언한 `Pact`는 사람에게 코드 diff 비교 부담을 떠넘기지 않도록 `pact.Validate`에서 거절하며, 지표 비교는 태스크 단위 단일 출처(`runner` 실측값 최우선, 생산자 자유 응답 제외)로만 수행합니다.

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
  "decisions": [
    {
      "decision_id": "dec_20261128_001",
      "kind": "provision_seat",
      "ref_id": "sprop_20261128_001",
      "required_option": "approve_seat",
      "zone_visibility": "open",
      "unlocks_seat": "b2b-marketer",
      "unlocks_artifacts": []
    },
    {
      "decision_id": "dec_20261128_002",
      "kind": "declassify",
      "ref_id": "decl_20261128_002",
      "required_option": "approve_public",
      "zone_visibility": "open",
      "unlocks_seat": null,
      "unlocks_artifacts": ["specs/team-plan-features@v1.public"]
    }
  ],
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
      "local_inputs": [],
      "non_goals": ["코드/스펙 파일 쓰기 금지 — 정형 숫자/열거형 한도 표만 추출"],
      "local_outputs": ["scratch/extracted_seat_limits.json"],
      "publish_artifacts": [],
      "handoff": {
        "answer_as": "자유 산문 필드가 없는 schemas/seat_limits_numeric.schema.json 준수 JSON",
        "so_that": "외부 문서의 프롬프트 인젝션을 차단하고 strict_extract 오염 해제 영수증을 발급받아 과금 스펙에 전달"
      },
      "budget": { "max_minutes": 5, "max_tokens": 40000, "max_retries": 1 },
      "verify_cmds": [
        {
          "runner_id": "nerv-check-strict-extract",
          "cwd": ".",
          "args": {
            "schema": "schemas/seat_limits_numeric.schema.json",
            "input": "$slot:local_output[0]"
          }
        }
      ]
    },
    {
      "task_id": "t1_billing_contract",
      "task_class": "spec",
      "seat": "platform-architect",
      "zone": "secure",
      "mode": "cell_execute",
      "delegate": "claude",
      "depends_on": ["task:t0_extract_tier_limits"],
      "hub_inputs": ["specs/team-plan-features@v1"],
      "local_inputs": ["scratch/extracted_seat_limits.json"],
      "non_goals": ["기존 개인 요금제 응답 필드 삭제/변경 금지"],
      "local_outputs": [],
      "publish_artifacts": ["contracts/billing-tier-api@v1"],
      "handoff": {
        "answer_as": "하위호환 팀 요금제 OpenAPI 3.1 명세 파일",
        "so_that": "billing-api가 깨짐 없는 계약을 구현하기 위함"
      },
      "budget": { "max_minutes": 10, "max_tokens": 80000, "max_retries": 2 },
      "verify_cmds": [
        {
          "runner_id": "oasdiff-breaking",
          "cwd": ".",
          "args": {
            "base_spec": "contracts/openapi/billing.base.yaml",
            "revision_spec": "contracts/openapi/billing.yaml"
          }
        }
      ]
    },
    {
      "task_id": "t2_billing_impl",
      "task_class": "patch_small",
      "seat": "billing-api",
      "zone": "secure",
      "mode": "cell_execute",
      "delegate": "codex",
      "depends_on": ["task:t1_billing_contract"],
      "hub_inputs": ["contracts/billing-tier-api@v1"],
      "local_inputs": [],
      "non_goals": ["services/orders/** 수정 금지"],
      "local_outputs": [],
      "publish_artifacts": [],
      "handoff": {
        "answer_as": "단위/경합 테스트를 통과한 Cell 브랜치 커밋",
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
      "mode": "cell_execute",
      "playbook_id": "growth-marketer-v1",
      "delegate": "agy",
      "depends_on": ["decision:dec_20261128_001", "decision:dec_20261128_002"],
      "hub_inputs": ["market/competitor-pricing@v2", "specs/team-plan-features@v1.public"],
      "local_inputs": [],
      "non_goals": ["미승인 사내 기능 추정 금지", "할인율 임의 확정 금지"],
      "local_outputs": [],
      "publish_artifacts": ["marketing/team-plan/launch-copy@v1"],
      "handoff": {
        "answer_as": "타깃별 헤드라인/근거 출처/전환 실험 가설 3종 JSON",
        "so_that": "관리자와 product-designer가 랜딩 실험 설계에 참조하기 위함"
      },
      "budget": { "max_minutes": 10, "max_tokens": 120000, "max_retries": 1 },
      "verify_cmds": [
        {
          "runner_id": "nerv-check-json-schema",
          "cwd": ".",
          "args": {
            "schema": "schemas/playbooks/marketing_experiment_brief.schema.json",
            "input": "$slot:publish_artifact[0]"
          }
        },
        {
          "runner_id": "nerv-check-citations",
          "cwd": ".",
          "args": {
            "input": "$slot:publish_artifact[0]"
          }
        }
      ]
    }
  ]
}
```

### 6.2 `open` 구역 대의원 전달용 투영 명세 (`ProjectedTaskSpec`)

`b2b-marketer`(`open` 구역)가 `t3_launch_copy_brief`를 실행할 때 코디네이터가 실제로 전달하는 JSON입니다. `secure` 태스크(`t0`~`t2`), 사내 저장소 경로(`services/billing` 등 `blast_radius`), 비노출 결정 노드는 물리적으로 제거됩니다.

```json
{
  "schema_version": 1,
  "pact_id": "pact_20261128_team_plan_launch",
  "pact_sha256": "92519b226be1bad509f3fdab4b87d1c96cea1989b58bf59d62c01984587cca9b",
  "revision": 1,
  "case_id": "CASE-18",
  "projected_for_zone": "open",
  "decisions": [
    {
      "decision_id": "dec_20261128_001",
      "kind": "provision_seat",
      "ref_id": "sprop_20261128_001",
      "required_option": "approve_seat",
      "zone_visibility": "open",
      "unlocks_seat": "b2b-marketer",
      "unlocks_artifacts": []
    },
    {
      "decision_id": "dec_20261128_002",
      "kind": "declassify",
      "ref_id": "decl_20261128_002",
      "required_option": "approve_public",
      "zone_visibility": "open",
      "unlocks_seat": null,
      "unlocks_artifacts": ["specs/team-plan-features@v1.public"]
    }
  ],
  "task": {
    "task_id": "t3_launch_copy_brief",
    "task_class": "spec",
    "seat": "b2b-marketer",
    "zone": "open",
    "mode": "cell_execute",
    "playbook_id": "growth-marketer-v1",
    "delegate": "agy",
    "depends_on": ["decision:dec_20261128_001", "decision:dec_20261128_002"],
    "hub_inputs": ["market/competitor-pricing@v2", "specs/team-plan-features@v1.public"],
    "local_inputs": [],
    "non_goals": ["미승인 사내 기능 추정 금지", "할인율 임의 확정 금지"],
    "local_outputs": [],
    "publish_artifacts": ["marketing/team-plan/launch-copy@v1"],
    "handoff": {
      "answer_as": "타깃별 헤드라인/근거 출처/전환 실험 가설 3종 JSON",
      "so_that": "관리자와 product-designer가 랜딩 실험 설계에 참조하기 위함"
    },
    "budget": { "max_minutes": 10, "max_tokens": 120000, "max_retries": 1 },
    "verify_cmds": [
      {
        "runner_id": "nerv-check-json-schema",
        "cwd": ".",
        "args": {
          "schema": "schemas/playbooks/marketing_experiment_brief.schema.json",
          "input": "$slot:publish_artifact[0]"
        }
      },
      {
        "runner_id": "nerv-check-citations",
        "cwd": ".",
        "args": {
          "input": "$slot:publish_artifact[0]"
        }
      }
    ]
  }
}
```

---

## 7. 피드백 수렴, 이슈 추적, 릴리즈 및 테스트 일정 스키마 (`delivery`)

### 7.1 외부/내부 피드백 (`Feedback`) 및 추적 이슈 (`Issue`)

외부 고객 채널(`customer_portal`, `support_ticket`, `app_review`)과 외부 커넥터(`github`, `gitlab`, `jira`, `linear`, `sentry`, `alertmanager`, `slack`, `webhook`)로 수렴된 모든 피드백은 커넥터 구역(`open`/`secure`)과 무관하게 `external_sourced: true`가 강제되어 정형 추출 전까지 오염(`is_tainted == true`) 상태로 격리됩니다.

```json
{
  "feedback_id": "fb_20261128_01",
  "channel": "customer_portal",
  "origin_zone": "open",
  "external_sourced": true,
  "untainted_via": "strict_extract:gate_fb_01",
  "external_ref": "github:acme/orders-service#142",
  "external_url": "https://github.com/acme/orders-service/issues/142",
  "reporter": "enterprise-tenant-04",
  "summary": "팀 좌석 30명 초과 시 결제 내역 조회가 2초 이상 지연됨",
  "linked_issue_id": "ISS-42",
  "created_at": "2026-11-28T09:10:00+09:00"
}
```

```json
{
  "issue_id": "ISS-42",
  "external_ref": "github:acme/orders-service#142",
  "external_url": "https://github.com/acme/orders-service/issues/142",
  "title": "팀 요금제 좌석 조회 N+1 지연",
  "kind": "perf",
  "severity": "high",
  "status": "verified",
  "zone": "secure",
  "owner_seat": "orders-api",
  "feedback_ids": ["fb_20261128_01"],
  "active_case_id": "CASE-11",
  "target_release_id": "REL-2026.12.01",
  "external_pr_refs": ["github:acme/orders-service#889"],
  "external_pr_urls": ["https://github.com/acme/orders-service/pull/889"],
  "resolution_kind": "completed",
  "closing_comment": "배치 조회 패치(PR #889) 검증 완료되어 이슈를 종결합니다.",
  "closed_by_seat": "orders-api",
  "externally_verified": true,
  "externally_closed": true,
  "created_at": "2026-11-28T09:15:00+09:00"
}
```

> `Issue`와 `Release`는 범용 이슈 트래커를 대체하는 무거운 문서 저장소가 아니라 **오염(`tainted`) 전파, 케이스 연결, 일회성 배포 승인 CAS를 강제하는 얇은 통제 봉투(`Thin Governance Envelope`)**입니다. GitHub Issues/PR(`#N`), GitLab Issues/MR(`!N`), Jira, Linear, Sentry 등을 사용하는 환경에서는 `external_ref`, `external_url`과 `external_pr_refs[]`, `external_pr_urls[]`를 매핑하며, 서버(`ResolveExternalLinks`)가 `http://`/`https://` 스킴/호스트 검증 및 자격 증명 제거(`SanitizeExternalHTTPURL`)를 거친 클릭 가능한 링크 배열(`external_links: [{label, url, kind, provider}]`)만 웹 UI로 내려보냅니다.
> - **교차 구역(`open → secure`) 케이스 연결 비노출 불변식**: `open` 이슈를 `secure` 케이스에 배정할 때 `ledger/open/global.jsonl`에는 `active_case_id`를 비워 두고 `ledger/secure/cross-zone-issue-cases.json`에만 연결을 보관합니다. 따라서 `open` 열람자 화면뿐 아니라 `open` 릴리즈 마크다운 산출물(`RenderReleaseMarkdown`)에도 비공개 `secure` 케이스 ID가 노출되지 않습니다.
> - **종결 자격 검증 불변식 (`ErrIssueVerificationRequired`)**: `not_needed` / `duplicate` 종결은 `wontfix`로 기록되며, 릴리즈 준비도를 통과하는 `completed` 종결(`status: "verified"`)은 연결된 케이스가 `verified`/`closed`(중단 제외)이거나 외부 PR 병합 검증(`externally_verified == true`)이 확인된 경우에만 허용됩니다. 폐쇄망(`airgapped`)에서는 외부 API 없이 동일 스키마로 완결 동작합니다.

### 케이스별 프로젝트 설정 위임

보안 구역 관리자와 해당 워크스페이스 관리자는 케이스 상세에서 위임 범위와 사유를 지정한다. 관리 API는 `GET` 및 `POST /api/cases/{caseID}/project-settings?zone=secure&workspace_id={workspace}`이다. 워크스페이스 세션은 같은 값을 `X-Nerv-Workspace`에 보낸다. `case_project_settings` MCP는 배정된 케이스와 좌석·세션에서 대상을 결정한다. 다른 케이스 ID나 프로젝트 ID는 입력받지 않는다.

1. `get` 또는 GET으로 현재 `revision`, 위임한 `fields`, 설정 가능한 `allowed_fields`, 순서대로 정렬된 `stages`, 진행 중인 `active_releases` 및 `history`를 읽는다. 현재 릴리즈의 고정된 검증과 정책은 유지하고 새 설정은 다음 계획부터 사용한다.
2. 관리자는 POST에서 `action=grant`와 `fields`로 권한을 교체하거나 `revoke`로 모두 회수한다. 새 위임과 회수는 이전 변경안과 승인을 무효화한다. 완료·중단으로 종료한 케이스와 피어 케이스에는 위임을 이어주지 않는다.
3. `validate`는 저장 없이 검사하고 `preview`는 전체 단계 배열을 검사해 `pending.id`, `before`, `after`, `approval_required`를 기록한다. 앞 단계만 `upstream_targets`로 지정한다. 단계 추가에는 `stages`와 `milestones` 및 최소 한 개의 검증이 필요하다. 기존 단계의 순서와 의존성은 각각 `order`, `dependencies`로 위임한다.
4. `milestones`로 프로젝트 설정 기반 검증의 제목을 바꾸거나 검증을 추가할 수 있다. 기존 검증의 삭제·실행 방식 교체는 거부한다. `scripts`는 해당 단계에 등록된 인자 없는 동기 검증 스크립트만 재사용하며 별도 승인이 필요하다. `workflows`는 기존 CI 연결에서 결과만 관찰한다. 실행 요청, 운영 작업, 검증 면제, 토큰·접근 권한 변경은 지원하지 않는다.
5. `release_policy`의 브랜치 접두사와 `back_merge`의 역병합 방식 변경은 매번 관리자가 `approve` 또는 `reject`로 결정한다. `apply`는 해당 변경안만 적용한다. `restore`에 이전 적용의 `proposal_id`를 전달하면 당시 적용 결과와 현재 설정이 일치할 때만 역변경안을 만들며 같은 권한·승인 검사를 거친다.
6. 변경 요청에는 최근 `expected_revision`과 `reason`이 필요하고 승인·거절·적용·복구에는 `proposal_id`도 필요하다. 충돌(409) 시 다시 조회해 비교한다. 검증 실패(400), 권한 없음(403), 저장 실패(503)는 성공으로 간주하지 않는다.

### 7.2 릴리즈, 테스트 일정, 배포 게이트 (`Release`)

계획 등록 및 각 테스트 마일스톤 갱신 시마다 `.nerv/state/hub/secure/releases/<releaseId>/v<N>/deliverable.md`에 사람이 바로 읽을 수 있는 마크다운 릴리즈 성적표 산출물이 함께 생성됩니다.

```json
{
  "release_id": "REL-2026.12.01",
  "version": "v1.4.0",
  "title": "팀 요금제 정식 출시 및 결제 지연 개선",
  "zone": "secure",
  "state": "testing",
  "freeze_date": "2026-12-01",
  "release_date": "2026-12-03",
  "included_cases": ["CASE-11", "CASE-18"],
  "included_issues": ["ISS-42"],
  "test_schedule": [
    {
      "milestone_id": "unit_regression",
      "title": "전체 단위/경합 회귀 테스트",
      "owner_seat": "orders-api",
      "planned_date": "2026-12-01",
      "completed_at": "2026-11-28T09:50:00+09:00",
      "status": "passed",
      "artifact_uri": "qa/unit-report@v1"
    },
    {
      "milestone_id": "staging_e2e",
      "title": "스테이징 통합 시나리오 검증",
      "owner_seat": "qa-lead",
      "planned_date": "2026-12-02",
      "status": "pending"
    },
    {
      "milestone_id": "security_audit",
      "title": "보안/반출 감사",
      "owner_seat": "sec-auditor",
      "planned_date": "2026-12-02",
      "status": "passed",
      "artifact_uri": "security/rel-1201-audit@v1"
    }
  ],
  "deployment": {
    "environment": "production",
    "strategy": "canary",
    "planned_window": "2026-12-03T02:00:00+09:00",
    "candidate_sha": "a106755fe02d84cb32fec146c841e41a8f85ae5f",
    "rollback_ref": "v1.3.2",
    "deploy_decision_id": "dec_20261202_010"
  }
}
```

> **릴리즈 결정의 케이스 독립성**: 운영 배포 승인(`deploy_approve`, `ref_id: <release_id>`)과 테스트 관문 면제(`milestone_waive`, `ref_id: <release_id>:<milestone_id>`) 결정 카드는 특정 케이스 스트림에 종속되지 않고 `secure` 글로벌 원장에 `case_id: ""`로 기록·승인·검증됩니다. 따라서 `included_cases`가 비어 있는 릴리즈(핫픽스 등)에서도 별도의 배포 주관 케이스 없이 배포 승인 및 마일스톤 면제가 정상 동작합니다(과거 케이스 스트림에 기록된 레거시 결정은 읽기·검증 하위 호환 유지).

---

## 8. 에이전트 가용성/쿼터 상태 및 3축 페일오버 스키마 (`telemetry`)

하네스(`magi`, `agy`, `claude`, `codex`, `opencode`)/프로바이더(`endpoint`)/모델(`model`) 조합별 실시간 가용 상태(`healthy`, `degraded`, `quota_exhausted`, `rate_limited`, `auth_expired`, `unreachable`, `offline`), 잔여 쿼터 비율(`remaining_pct`), 리셋 예정 시각(`reset_at`)을 정본 스키마로 관리합니다. 잔여 쿼터가 `15%` 이하이면 `degraded` 사전 경보로 전환되고, `0%` 또는 하드 쿼터/인증/게이트웨이 오류 감지 시 무의미한 동일 조합 재시도를 즉시 단락한 뒤 충격이 가장 작은 순서(**① 모델 교체 `switch_model` → ② 프로바이더/엔드포인트 교체 `switch_endpoint` → ③ 하네스 교체 `switch_delegate`**)로 `delegate_failover` 결정 카드를 상정합니다.

```json
{
  "delegate": "codex",
  "model_family": "openai-gpt",
  "zone": "secure",
  "endpoint": "vpc-openai",
  "state": "quota_exhausted",
  "active_case_id": "CASE-18",
  "active_task_id": "t2_billing_impl",
  "active_seat_id": "billing-api",
  "consecutive_failures": 1,
  "quota": {
    "used_tokens": 180000,
    "limit_tokens": 180000,
    "used_usd": 5.00,
    "limit_usd": 5.00,
    "remaining_pct": 0,
    "reset_at": "2026-11-28T15:00:00+09:00"
  },
  "last_error": "You've hit your usage limit, resets 15:00",
  "recovery_hint": "쿼터 소진 감지 — 동일 에이전트 재시도를 중단하고 대체 하네스로 전환하거나 리셋 시각까지 대기하십시오",
  "updated_at": "2026-11-28T10:25:00+09:00"
}
```

### 8.1 좌석/하네스/케이스별 비용/토큰 관제 투영 스키마 (`UsageProjection`)

별도 원장 이벤트를 추가하지 않고, 케이스 원장의 `cell.completed`(`seat`, `delegate`, `model_family`, `tokens_used`, `duration_ms`), `gate.evaluated`(첫 시도 통과 여부 및 재시도 토큰 분류), `case.opened`/`Appetite`(`spent_minutes`, `spent_cost_usd`)만을 열람 구역(`readerZone`) 범위 안에서 결정론적으로 집계합니다(`open` 열람 시 `secure` 케이스/좌석 비용 및 존재 여부 비노출).

```json
{
  "zone": "secure",
  "total_tokens": 284500,
  "total_retry_waste_tokens": 31200,
  "total_spent_cost_usd": 6.45,
  "first_pass_gate_rate": 0.86,
  "by_seat": [
    {
      "seat_id": "orders-api",
      "zone": "secure",
      "runs_total": 7,
      "tokens_used": 142000,
      "retry_waste_tokens": 18000,
      "gates_passed": 6,
      "gates_total": 7,
      "first_pass_gates": 5,
      "first_pass_gate_rate": 0.83,
      "duration_ms": 840000
    }
  ],
  "by_delegate": [
    {
      "delegate": "codex",
      "model_family": "openai-gpt",
      "runs_total": 7,
      "tokens_used": 142000,
      "retry_waste_tokens": 18000,
      "gates_passed": 6,
      "gates_total": 7,
      "first_pass_gates": 5,
      "first_pass_gate_rate": 0.83,
      "duration_ms": 840000
    }
  ],
  "by_case": [
    {
      "case_id": "CASE-11",
      "zone": "secure",
      "state": "verified",
      "tokens_used": 142000,
      "retry_waste_tokens": 18000,
      "spent_minutes": 14,
      "max_minutes": 45,
      "spent_cost_usd": 1.20,
      "max_cost_usd": 2.00,
      "gates_passed": 3,
      "gates_total": 3,
      "first_pass_gate_rate": 1.0
    }
  ],
  "approval_quality": {
    "resolved_total": 4,
    "high_risk_total": 2,
    "fast_high_risk_approvals": 0,
    "recommendation_accept_rate": 0.75,
    "post_approval_incident_rate": 0.0,
    "rubber_stamp_warning": false
  }
}
```

---

## 9. 웹 콘솔 BFF (`cmd/nerv-web`) REST, 실시간 스트림 와이어 계약

루프백 바인딩 강제(`127.0.0.1:18180`, 비루프백 바인딩 기본 거부) 또는 `0600` 유닉스 도메인 소켓(`-unix <sock>`) 및 `Host` 헤더 허용목록(DNS 리바인딩 차단) 기반 Go BFF(`internal/adapter/web`)와 GWT 멀티모듈(`nerv-bridge`) 사이의 HTTP/WebSocket 계약입니다. 기동 시 자격 증명은 평문 stdout이나 OS 임시정리기 대상인 `/tmp` 대신 사용자 소유 `0700` 전용 볼트(`$XDG_RUNTIME_DIR/nerv-web-credentials` 또는 `~/.nerv/run/web-credentials`, `internal/adapter/webcred`)에 관리자용(`web-session.token`)과 `open` 열람 전용(`web-open.token`) 별도 `0600` 파일로 분리 기록되며, **모든 `/api/*` 요청(`GET` 조회 및 `/api/stream` 티켓 발급 포함)**은 `X-Nerv-Token`, `Authorization: Bearer <token>`, 또는 `__nerv_session` 쿠키(쿠키 인증 상태 변경 시 `Origin`/`Sec-Fetch-Site` CSRF 검사 강제) 인증을 필수로 요구합니다.

| HTTP 엔드포인트 | 구역 경계 및 응답 규약 |
|---|---|
| `GET /api/menus?zone=secure\|open` | 서버 주도 내비게이션 레일 목록과 미결 배지 수(`badge`)를 반환합니다 (`open` 구역에서는 `inbox` 제외). |
| `GET /api/inbox` | `secure` 전용 결정 수신함 목록(`items`, 케이스별 `external_links` 포함), 담당 좌석 후보(`assignees`), 결정 전 질의응답 스레드(`inquiries`), TOCTOU 방어용 64자리 SHA-256 `snapshot_token`을 반환합니다 (`open` 요청 시 `403`). |
| `POST /api/decisions/ask` | 결정 승인 전 담당 좌석(`target_seat`)에 읽기 전용 질의(`question`)를 보내 케이스 원장에 기록하고 응답(`inquiry`)을 반환합니다 (`snapshot_token` 불변 유지, `secure` 문맥의 `open` 모델 전달 금지). |
| `POST /api/decisions/evidence` | 결정 카드(`{case_id, decision_id}`)의 검증 근거와 해시를 반환하고, 해당 카드의 `evidence_digest`에 구속된 서버 발급 일회용 열람 토큰(`evidence_token: "evtok_..."`)을 발급합니다. |
| `POST /api/decisions/resolve` | `{case_id, decision_id, option, snapshot_token, evidence_token}`을 검증해 결정을 해소합니다. 고위험(`risk_tier=high`) 승인 선택지(`approve_options`)에는 미사용 `evidence_token`이 필수이며, 큐 변동으로 `snapshot_token`이 어긋나면 `409 Conflict`를 반환합니다. |
| `GET /api/cases?zone=secure\|open` | 열람 구역에서 접근 가능한 케이스 상태 목록(검증된 `external_links` 포함), 구역 투영된 `dag_nodes`, 스쿼드×팀 2차원 격자(`squad_matrix`), 구역 격리된 실시간 가동 실행의 전달 요청 및 스트림 출력 테일(`active_runs[].{request_summary,request_prompt,latest_output}`), 최근 수행/중단 요청-출력 발췌(`recent_outputs`), `secure` 전용 스티어링 이력(`steering_notes`)을 반환합니다 (`open` 구역에서는 `secure` 케이스/좌석/태스크/요청/출력/스티어링 제외). |
| `POST /api/cases` | `secure` 관리자 전용 신규 케이스 개설 엔드포인트입니다 (`{case_id, goal, zone, max_minutes, max_cost_usd, external_ref}`). |
| `POST /api/cases/{caseID}/investigate` | `secure` 관리자 전용 읽기 전용 격리 원인 조사 실행 엔드포인트입니다 (`secure` 케이스에서 `open` 좌석 호출 차단). |
| `POST /api/cases/{caseID}/pact/submit` | `secure` 관리자 전용 `Pact` 정합성 검증 및 결정 수신함 비준 상정 엔드포인트입니다. |
| `POST /api/cases/{caseID}/pact/ratify` | `secure` 관리자 전용 승인된 결정 기반(또는 Loop 1) `Pact` 비준 확정 엔드포인트입니다. |
| `POST /api/cases/{caseID}/run` | `secure` 관리자 전용 격리 셀 실행 엔드포인트입니다 (`nerv-web -enable-execution` 기동 시 활성화). |
| `POST /api/cases/{caseID}/steer` | `secure` 관리자 전용 결정 전 실시간 스티어링 및 실행 중단 엔드포인트입니다 (`action`: `nudge`\|`interrupt`\|`interrupt_and_steer`, 선택적 `pin_to_dossier`). |
| `POST /api/cases/{caseID}/docs` | `secure` 관리자 전용 케이스/결정 참고 문서(등록된 Vault 또는 Confluence 버전 고정 스냅샷) 첨부 엔드포인트입니다. |
| `POST /api/cases/{caseID}/retro` | `secure` 관리자 전용 종료 케이스 완료 보고서 양방향 발행(Obsidian Vault / Confluence) 엔드포인트입니다. |
| `POST /api/issues/triage` | `secure` 관리자 전용 다중 이슈 묶음 신규 케이스 발행(`bundle`) 또는 기존 케이스 일괄 배정(`assign`) 엔드포인트입니다. |
| `POST /api/issues/propose` | `secure` 관리자 전용 케이스 제안(`case_propose`) 상정 엔드포인트입니다. `issue_ids` 지정 시 묶음 제안 1건을, 생략 시 미연결 활성 이슈별 확인 카드를 결정 수신함에 생성합니다. |
| `POST /api/issues/{issueID}/close` | `secure` 관리자 전용 에이전트 댓글 작성 및 외부 트래커 이슈/GitLab MR 종결 엔드포인트입니다 (`completed` 종결 자격 및 커넥터 지원 여부 선검증). |
| `GET /api/secure/hub` | `secure` 및 `open` 정본 산출물 전체, 전이 오염(`tainted`), 반출 원본 계보(`declassified_from_uri`)를 반환합니다. |
| `GET /api/open/hub` | 물리 분리된 `ledger/open/global.jsonl`만 읽어 공개/외부 산출물만 반환합니다 (`secure` 메타데이터 및 `declassified_from_uri` 비노출). |
| `POST /api/declassify` | `secure` 관리자 전용 공개 요약본 결정론적 스캐너 검증 및 `declassify` 결정 카드 상정 엔드포인트입니다. |
| `GET /api/seats?zone=secure\|open` | 열람 구역에서 조회 가능한 활성 담당 에이전트(`Seat`) 맵, 에이전트 지식(`dossiers`, `active_tokens`) 및 담당 에이전트별 멀티세션 질의응답 스레드를 반환합니다. |
| `GET /api/seats?zone=secure&dock=summary` | 독 전용 선택 조회. 기존 `active_runs`, `other_workspace_runs`, `preferred_sessions`와 좌석별 `dock_index`를 반환합니다. 본문 없이 메시지 순서대로 `k`(질문 q 또는 확정된 답변·오류 a로 시작하는 범위별 키), `v`(변경 판별값), 선택적 `r`(응답 요청 ID)을 제공합니다. 최초 스냅샷은 읽음으로 두고 곧바로 이어지는 요약 조회로 요청 중 도착한 응답을 확인합니다. 같은 접속에서 스트림 갱신·재연결 시 처음 보는 답변 키만 한 번 집계합니다. |
| `GET /api/seats?zone=secure&dock=history&seat_id={seat}&session_id={preferred}` | 해당 좌석의 공유 대화, 본인의 개인 대화와 열람 가능한 케이스를 합쳐 최근 메시지 10개를 시간순으로 반환합니다. `session_id` 생략 시 서버가 해당 좌석의 선호 세션을 적용합니다. 질문·응답은 각각 1개이며 `messages[].role`은 `user` 또는 `assistant`입니다. `messages[].inquiry`는 해당 메시지 본문만 담습니다. `has_more`이면 `before={next_before}`로 직전 20개를 조회합니다. `before` 대신 `keys`에 쉼표로 구분한 키 20개까지 지정할 수 있습니다. 매번 구역·워크스페이스·사용자 권한을 검사하며 잘못된 좌석·세션은 404, 만료된 커서는 409입니다. |
| `GET /api/seats?zone=secure&output_run={run_id}&offset=0` | 독에서 보이는 실행의 마스킹된 로그를 처음부터 읽습니다. `archive_bytes`는 64 KiB 초과 시 저장한 전체 바이트 수이며 미생성 시 생략하고 저장 실패 시 -1입니다. 응답 `{text, next, total}`의 UTF-8 본문은 최대 64 KiB입니다. 다음 요청은 `offset=next`와 첫 응답의 `total`을 전달하고 `next == total`이면 종료합니다. 매번 같은 워크스페이스·세션 권한을 검사합니다. 진행 중 새 출력은 다시 열면 조회됩니다. `report_truncated`는 별도 케이스 보고서가 발췌됐다는 표시입니다. |
| `POST /api/seats` | `secure` 관리자 전용 신규 담당 에이전트(`Seat`) 등록 엔드포인트입니다 (`repo_id` 및 `model` 정합성 선검증). |
| `POST /api/seats/{seatID}/ask` | `secure` 관리자 전용 대기 중인 담당 에이전트 대상 멀티세션(`session_id`) 읽기 전용 질문 엔드포인트입니다. |
| `POST /api/seats/{seatID}/switch` | `secure` 관리자 전용 담당 에이전트 3축 라우팅(모델/모델 연결 프로필/에이전트 런타임) 무손실 전환 엔드포인트입니다. |
| `POST /api/seats/{seatID}/dream` | `secure` 관리자 전용 지정 담당 에이전트 지식 정리(`Dream`) 실행 엔드포인트입니다. |
| `DELETE /api/seats/{seatID}/dossier/{entryID}` | 지정 에이전트 지식(`Role Dossier`)에서 오학습된 원칙/교정을 즉시 제거하고 전역 원장에 수동 삭제 이벤트를 기록합니다. |
| `GET /api/releases?zone=secure\|open` | 로컬 릴리즈 일정, 실시간 배포 준비도(`CheckReadiness`), 구역 필터링된 피드백→이슈→케이스→릴리즈 추적 그래프(`external_links`, `case_links`, `has_connector_ci` 포함) 데이터를 외부 커넥터 지연 없이 즉시 반환합니다. |
| `GET /api/releases/ci?zone=secure\|open` | 가시 구역의 GitHub 워크플로 커넥터들을 병렬 조회해 최신 CI 워크플로 보고서(`connector_ci`, 조회 실패 시 `error` 포함)를 반환합니다. |
| `POST /api/releases` | `secure` 관리자 전용 신규 릴리즈 계획 등록 엔드포인트입니다 (중복 ID 재덮어쓰기 `409 Conflict` 방어). |
| `POST /api/releases/{releaseID}/milestones/{milestoneID}` | `secure` 관리자 전용 릴리즈 테스트 마일스톤 상태/증적 갱신 엔드포인트입니다. |
| `POST /api/releases/{releaseID}/request-deploy` | `secure` 관리자 전용 후보 커밋 SHA 고정 운영 배포 승인 카드 상정 엔드포인트입니다 (존재 케이스 선검증). |
| `POST /api/releases/{releaseID}/request-waive` | `secure` 관리자 전용 테스트 마일스톤 면제 승인 카드 상정 엔드포인트입니다 (존재 케이스 선검증). |
| `POST /api/releases/{releaseID}/deploy` | `secure` 관리자 전용 원자적 운영 배포 실행 엔드포인트입니다 (승인된 후보 커밋 SHA 고정 대조). |
| `POST /api/releases/{releaseID}/rollback` | `secure` 관리자 전용 배포 완료 릴리즈 긴급 롤백 엔드포인트입니다 (`reason` 및 인증 주체 기록). |
| `POST /api/releases/{releaseID}/docs` | `secure` 관리자 전용 릴리즈 노트 양방향 발행(Obsidian Vault / Confluence) 엔드포인트입니다. |
| `GET /api/connectors?zone=secure\|open` | 열람 구역 범위의 외부 커넥터 목록(비밀 웹훅 URL 경로 마스킹된 `target`)을 반환합니다. |
| `POST /api/connectors/{name}/sync` | `secure` 관리자 전용 외부 커넥터 수동 인바운드 수집(`pull`) 또는 거버넌스 상태 반출(`push`) 엔드포인트입니다. |
| `POST /webhooks/{name}` | 프로바이더별 HMAC/토큰 서명 검증 및 영속 리플레이 차단(`webhook-deliveries.json`, `±300s`)을 수행하는 외부 웹훅 수신 엔드포인트입니다. |
| `GET /api/agents?zone=secure\|open` | 에이전트 가용성/잔여 쿼터 목록, 구역 필터링된 활성 실행(`active_runs`) 및 대의원별 최근 출력 발췌(`recent_outputs`), 스쿼드×팀 배정 격자(`squad_matrix`)를 반환합니다. |
| `POST /api/agents/quota/refresh?zone=secure&workspace_id=…` | 목록에서 받은 `runtime_id`로 [공급자 쿼터 v1](provider-quota-v1.md)을 갱신합니다. |
| `POST /api/scheduler/run` | `secure` 관리자 전용 상시 백그라운드 스케줄러 잡(`connector_sync`, `idle_dream`, `stale_triage`) 즉시 구동 엔드포인트입니다. |
| `GET /api/telemetry/usage?zone=secure\|open` | 구역 범위 내 좌석/하네스/케이스별 누적 토큰, 재시도 낭비 토큰, 첫 시도 관문 통과율 및 승인 품질 지표(`UsageProjection`)를 반환합니다. |
| `GET /api/settings?zone=secure\|open` | 현재 표시/배포 등급 요약(관리자 세션에서는 `nerv.toml` 설정 구조체 포함)을 반환합니다. |
| `POST /api/settings` | `secure` 관리자 전용 `nerv.toml` 원자적 검증/저장 및 무중단 런타임 재적용 엔드포인트입니다 (목적지별 인가 `auth_env` 및 원장 조회 실패 시 등급 하향 차단 강제). |
| `GET /api/doctor` | `secure` 관리자 전용 실시간 시스템 환경 진단(`deployment_tier`, OS 커널 샌드박스, 5대 하네스, Vault, 커넥터) 실행 엔드포인트입니다. |
| `POST /api/stream/ticket` | 세션 토큰(관리자/열람자)으로 인증해 수명 30초/일회용 스트림 티켓(`{ticket, zone, expires_at}`)을 발급합니다. 열람자의 `zone=secure` 요청은 403입니다. |
| `GET /api/stream?ticket=…` | WebSocket 업그레이드(콘솔의 단일 실시간 경로). `Host` 허용목록과 **필수** 동일 출처 `Origin`(누락/타 출처 403)을 검사하고 티켓을 소진합니다(누락/재사용/만료 401). 전역/케이스 원장 이벤트를 구역 투영한 통합 이벤트 봉투로 보내며, open 구독자에게는 `GET /api/cases`와 같은 태스크 가시성 규칙(`openVisibleTaskIDs`)을 적용하고, 클라이언트 `resume` 프레임(4KB 이하)으로 누락분을 재전송합니다(봉투/재연결 규칙은 [WEB_UI.md](WEB_UI.md) §3.3). |

```json
{
  "snapshot_token": "8f3c2a91b40e7d62518a93f04c7e12b8605d94a3f21e8c07b654321980fedcba",
  "items": [
    {
      "decision_id": "dec_20261128_002",
      "ref_id": "decl_20261128_002",
      "case_id": "CASE-18",
      "kind": "declassify",
      "risk_tier": "high",
      "blocking_case": false,
      "headline": "산출물 specs/team-plan-features@v1 비식별 공개본(.public) 반출 승인 요청",
      "recommendation": "approve_public"
    }
  ]
}
```

### 9.1 업무 및 실행 이력 조회

아래 GET 경로는 로그인한 사용자의 읽기 구역과 워크스페이스 권한을 먼저 적용합니다. 워크스페이스의 최소 역할은 viewer입니다. 목록의 `total`은 접근 범위와 검색 조건을 적용한 후 페이지를 나누기 전의 건수입니다. 범위 밖이거나 한 건으로 식별할 수 없는 상세 요청은 404를 반환합니다.

| 경로 | 응답 |
|---|---|
| `/api/work-items` | `items`, `total`, 다음 페이지가 있으면 `next_cursor` |
| `/api/seats/{seatID}/work-items` | 현재 담당자가 해당 컴패니언인 업무 목록 |
| `/api/work-items/{id}` | 단일 업무 객체. 같은 ID가 두 유형에 있으면 `type=case` 또는 `type=routine`으로 구분 |
| `/api/work-items/{id}/runs` | 해당 업무의 `runs`, `total`, 선택적 `next_cursor`. 담당 필터는 실행 당시 좌석 기준 |
| `/api/work-runs/{id}` | 단일 실행 객체. 실행 ID가 겹치면 `case_id` 또는 `routine_id`로 원본 지정 |

목록은 `type`, `seat_id`, `status`, `q`, `limit`(기본 50, 최대 200), `cursor`를 받습니다. 업무는 유형과 ID 순으로, 실행은 최신순으로 정렬합니다. 실행 목록은 `range=24h` 등의 기간 조건도 받습니다. 다음 요청에는 같은 조건으로 `next_cursor` 값을 URL 인코딩해 `cursor`로 전달합니다.

업무 목록과 `/api/work`의 `items`는 보관한 케이스를 기본 제외합니다. `include_archived=1`을 지정하면 보관한 케이스도 `archived: true`로 표시하며 같은 범위에서 검색·건수·페이지를 계산합니다. 완료 여부와 보관 여부는 독립적입니다. 보관해도 권한이 있는 상세 조회와 실행 이력은 유지됩니다.

파생 케이스는 조회 가능한 `source_routine_id`와 `source_routine_run_id`를 제공합니다. 루틴과 실행의 `derived_case_ids`에는 조회 가능한 케이스만 포함합니다. 기존 제안에 실행 근거가 없으면 루틴의 최근 실행을 연결하지 않습니다. 기존 통합 화면은 `/api/work`에서 정의와 실행을 함께 받을 수 있고 `history=0`으로 실행 조회를 생략할 수 있습니다.

### 9.2 개인 컴패니언 표시 순서 v1

`GET` 및 `PUT /api/me/companion-order?zone=secure&workspace_id=nerv`는 로그인한 사용자의 표시 우선순위를 다룹니다. 같은 노드에서 같은 계정으로 로그인한 기기는 이 설정을 공유합니다. 사용자 식별은 세션의 발급자와 주체를 사용합니다. 구역과 워크스페이스별로 분리하며 `workspace_id` 생략은 노드 전체 조회 권한이 필요한 별도 범위입니다. `X-Nerv-Workspace`를 함께 보내면 쿼리와 일치해야 합니다. PUT은 기존 Origin 검사를 적용합니다.

| 요청 | HTTP | 응답 예시 |
|---|---|---|
| 최초 GET | 200 | `{"seat_ids":[],"revision":"initial","initialized":false}` |
| PUT `{"seat_ids":["qa"],"revision":"initial"}` 후 같은 범위 GET도 동일 | 200 | `{"seat_ids":["qa","dev"],"revision":"r1","initialized":true}` |
| 기본 순서 복원 PUT `{"seat_ids":[],"revision":"r1"}` | 200 | `{"seat_ids":[],"revision":"r2","initialized":true}` |
| 이전 revision으로 PUT | 409 | `{"error":"companion order revision conflict"}` |
| 중복 ID 또는 잘못된 배열 | 400 | `{"error":"invalid companion order"}` |
| 미인증 | 401 | `{"error":"missing or invalid session token"}` |
| 범위 밖 또는 존재하지 않는 ID | 403 | `{"error":"seat outside visible scope"}` |
| 워크스페이스 권한 없음 | 403 | `{"error":"no access to workspace"}` |
| 개인 식별 불가 공유 인증 | 403 | `{"error":"personal session required","code":"personal_scope_unavailable"}` |

- `revision`은 불투명한 문자열입니다. 예시의 축약값을 하드코딩하지 않고 직전 응답값을 그대로 보냅니다. 409이면 다시 조회하고 사용자가 확인하기 전에는 덮어쓰지 않습니다.
- 비어 있지 않은 우선순위에 누락된 표시 가능 항목은 `seat_id` 오름차순으로 뒤에 붙습니다. 이름을 변경해도 같은 ID는 순서를 유지합니다. 검색과 필터는 전체 순서를 유지한 채 일치하는 항목만 표시합니다.
- 빈 배열은 기본 순서입니다. `initialized:true`이면 과거 브라우저 값을 다시 가져오지 않습니다. `personal_scope_unavailable`일 때에만 브라우저 전용으로 전환합니다. 일반 권한 오류에서는 이전 범위의 데이터를 표시하지 않습니다.
- 서버는 노드 사용자 파일 옆에 범위별 개인 설정을 저장합니다. 배정·추천·스케줄링과 접근 권한에는 영향을 주지 않습니다.

---

### 일반 케이스 선행 관계 (#1317, #1318)

- `GET /api/cases/{caseID}/dependencies?zone=secure&workspace_id=...`는 같은 구역·워크스페이스의 그래프와 편집 이력을 반환한다. 케이스 검색은 기존 `GET /api/cases`를 사용하며 각 행에 `dependency_waiting`, `dependency_remaining`이 있다.
- 같은 경로에 운영자가 `POST`로 `{"prerequisite_cases":["CASE-NERV-1312","CASE-NERV-1313"],"expected_revision":"GET에서 받은 revision","preview":true}`를 보내 영향을 확인한다. 저장할 때 같은 revision으로 `preview:false`를 보낸다. 배열은 직접 선행 전체를 교체하고 빈 배열은 모두 해제한다. 이슈 본문과 Pact의 선행 조건은 독립적이다. 최초 실행 전에 편집하려면 생성 시 `auto_investigate:false`를 사용한다.
- `case_id`, `revision`, `prerequisite_cases`, `history`, `affected_cases`와 함께 `nodes[].{id,title,state,satisfied,reason,prs}`, `prs[].{number,url,target_branch,merged}`, `edges[].{from,to}`를 반환한다. 간선 방향은 선행에서 후속이다. `remaining`은 직간접 미충족 선행 수, `waiting`은 차단 여부, `auto_resume`은 자동 재개를 기다리는 실행 요청이 있는지 나타낸다.
- `GET /api/releases/{releaseID}/dependencies`는 포함 케이스에서 선행 방향으로 탐색한다. `in_release`로 포함 여부를 구분하고 `blocking_paths[].{case_ids,reason}`는 미충족 선행부터 포함 케이스까지 한 쌍당 최단 경로 하나를 제시한다. 접근할 수 없는 대상의 ID·내용은 제외한다.
- GitHub의 `blocked_by`와 `blocking`을 선행 → 후속 방향으로 합친다. 본문과 댓글은 관계의 근거가 아니다. `edges[].sources`는 `["manual"]`, `["github"]` 또는 `["manual","github"]`다. GET·POST의 `prerequisite_cases`는 수동 목록만 나타낸다. 외부 관계 편집은 GitHub에서 한다.
- 그래프 노드와 목록의 `dependency_sync`는 `synced` 또는 `unknown`이며 해당 사항이 없으면 생략한다. `dependency_unlinked`는 연결할 수 없는 선행 수다. `dependency_reason`의 `github_unlinked`, `github_unknown`, `cycle`은 각각 케이스 미연결, 조회 미확인, 순환 차단이다. 비인가 대상의 식별자와 URL은 전달하지 않는다. 관계 변경 시 스트림에서 `case.dependencies.updated` 또는 워크스페이스의 `stream.resync`를 받으면 다시 조회한다.
- GitHub 이슈와 케이스 연결 시 `case.dependencies.updated` 재조회 신호에는 스트림 순번과 대상 정보가 없다. 뒤이어 오는 이슈 이벤트의 순번으로 재연결 위치를 갱신한다. 관계 자체의 변경은 해당 원장 이벤트 순번을 사용한다. 같은 케이스 쌍의 두 출처 중 하나를 제거하면 나머지 출처의 조건이 계속 적용된다.
- 본문 변경 없이도 커넥터별 기존 이슈를 한 번에 최대 20개씩 순환 조회하고 수집한 이슈도 검사한다. 한 방향이라도 조회에 실패하면 마지막 관계를 보존하고 재조회까지 대기한다. 양쪽에서 관측한 관계는 양쪽에서 사라진 뒤 해제된다. 다른 커넥터나 구역으로 연결하지 않는다. GitHub 종료 여부와 별개로 기존 완료 및 대상 브랜치 병합 기준을 적용한다.
- 자기 참조·순환은 400 `cycle`과 시작점으로 돌아오는 경로 `cycle[]`, 중복은 400 `duplicate`, 경합은 409 `revision_conflict`를 반환한다. 권한 부족은 403 또는 404다. 스트림의 `case.dependencies.updated`, `case.dispatch`, `hill.moved`, `release.pr_merged` 수신 시 조회를 갱신한다.
- 선행은 `verified`여야 한다. 모든 연결 PR의 실시간 병합 여부, 대상 브랜치, 고정한 head 및 병합 커밋의 브랜치 포함을 확인한다. PR이 없으면 현재 담당이 확인된 읽기 전용 좌석이고 기본·추가 도구 모두 쓰기 권한이 없는 경우만 인정한다. 종료·중단·보류·확인 불가 상태는 계속 차단한다.
- 기본 `POST /api/cases/{caseID}/solve`는 선행 조건이 남으면 202 `dependency_wait`로 응답한다. 대기 중 실행 슬롯은 사용하지 않는다. 재기동 및 10초 주기 재평가에서 실행 가능한 요청만 대기 원장 순번으로 한 번 인수한다. 보류·승인 관문은 자동 해제하지 않는다. 일회성 지시·별도 대상·초기화 및 명시적 조사·Pact 실행은 대기 시 409로 거부하며 원래 입력으로 다시 요청해야 한다.

## 10. 승인 대상 고정, 일회성 소비, 중단 복구 및 경합 수용 기준

승인 재사용, 부분 반영, 동시성 경합을 막기 위해 코어와 어댑터는 다음 계약을 강제합니다.

1. **승인 대상 고정 (`Target Binding`)**:
   - 헌장 비준(`pact_ratify`): `decision.requested`에 `ref_id = pact_id`와 `target_sha256 = ComputeSHA256(pact)`를 기록하고, `RatifyPactWithDecision` 호출 시 입력 `Pact`의 ID/해시가 둘 다 일치할 때만 비준합니다.
   - 운영 배포(`deploy_approve`) 및 관문 면제(`milestone_waive`): 각각 `ref_id = <release_id>`(및 후보 커밋 `target_sha256`)와 `ref_id = <release_id>:<milestone_id>`를 고정하며 두 `kind`는 상호 호환되지 않습니다.
   - 반출 승인(`declassify`): 케이스 원장의 미결 `declassify` 결정을 먼저 검증/해소한 뒤에만 반출 영수증과 `open` 허브 공개본을 기록합니다.
2. **일회성 소비 및 면제 폐기 (`Single-Use & Revocation`)**:
   - 전역 원장 상태 전이(`DeployRelease`, `RollbackRelease`, `UpdateReleaseMilestone`)는 파일 배타 락 아래 `AppendGlobalIfSeq`(`ErrLedgerSeqConflict`)로 직렬화됩니다.
   - `waived` 상태였던 마일스톤이 이후 `failed`, `running` 등 비면제 상태로 갱신되면 기존 `waive_decision_id`는 즉시 폐기(`revoked:<release_id>:<milestone_id>`)되어 동일 마일스톤 재면제에도 다시 쓸 수 없습니다.
3. **중단 후 복구 계약 (`Crash & Partial-Write Recovery`)**:
   - 케이스가 `crest_review`, `cell_running`, `gate_checking`, `integrating` 어느 상태에서 중단되더라도 동일 비준 `Pact`로 `ExecutePact`를 재호출하면 현재 `deployment_tier` 허용 여부를 대조한 뒤 체크포인트(`refs/nerv/checkpoints/*`)부터 이어서 완주합니다.
   - 케이스 종료(`case.closed`) 시 학습 계획(`learning`)을 함께 기록해 프로세스 중단 시에도 다음 Dossier 조회 시점에 누락 없이 복구 반영(`ApplyCaseLearning`)합니다.
   - `PlanRelease`, `DeployRelease`, `RollbackRelease`에서 원장 기록 후 허브 성적표(`releases/<id>`) 게시만 실패한 경우 동일 명령 재실행으로 기존 릴리즈 상태를 덮어쓰지 않고 허브 산출물만 멱등 복구하며, `BundleIssuesIntoNewCase`도 케이스 개설 후 일부 이슈 바인딩이 실패하면 동일 `(case_id, goal, zone)` 재시도로 남은 이슈 연결을 완료합니다.
   - 에이전트 설정/훅 보호 경로 불변식(아래 AC-08)은 `.opencode/`, `opencode.json`, `opencode.jsonc`, `GEMINI.md`까지 동일하게 적용됩니다.
4. **장애/경합 수용 기준 9항목 (`Acceptance Invariants`)**:
   - **AC-01 (개정 헌장 재비준 차단)**: 승인 후 1필드라도 바뀐 `Pact`를 기존 결정 ID로 비준 시도 시 `ErrPactIntegrityMismatch` 반환.
   - **AC-02 (동시 배포 단일 기록)**: 동일 `release_id`에 20개 고루틴이 동시 `DeployRelease` 호출 시 성공은 정확히 1건이며 원장 배포 이벤트도 1건만 존재.
   - **AC-03 (면제 후 실패 시 재사용 차단)**: `waived → failed` 전이 후 기존 면제 결정으로 재면제 시도 시 `ErrWaiveApprovalRequired` 반환.
   - **AC-04 (미검증 반출 결정 선차단)**: 존재하지 않거나 이미 소비된 `decision_id`로 `ApproveDeclassification` 호출 시 `open` 허브 등재 건수 `0` 유지.
   - **AC-05 (다중 저장소 원자적 전진)**: 2개 이상 저장소 통합 중 후속 저장소가 더티 상태이거나 fast-forward 불가이면 선행 저장소 브랜치도 초기 SHA를 그대로 유지.
   - **AC-06 (`open` 샌드박스 경계 0유출)**: 긴 `$TMPDIR`(`>180B`) 환경에서도 프록시 유닉스 소켓이 `sun_path` 한도 안에서 기동되며, `open` 샌드박스 내부에서 사내 저장소/형제 저장소/`secure` 원장/허브/호스트 `~`/로컬 웹 BFF 조회가 전부 차단됨([redteam_zone_bypass_test.go](../internal/app/redteam_zone_bypass_test.go)).
   - **AC-07 (미등록 진입점 컴파일/테스트 차단)**: `RegisteredHTTPsurfaces` / `RegisteredCLISubcommands`에 등록되지 않은 라우트나 무인증 `/api/*` 핸들러 추가 시 `TestSurfaceRegistryCompletenessAndAuthInvariants` 즉시 실패.
   - **AC-08 (에이전트 설정/훅 보호 경로 변조 차단)**: 작업 `Cell` 내부에서 `.claude/`, `.codex/`, `.gemini/`, `.agents/`, `.vscode/`, `AGENTS.md`, `CLAUDE.md`, `.git/hooks/`, `nerv.toml` 수정/생성/심볼릭링크 시도 시 커널 샌드박스에서 거부되며, 우회 커밋이 존재하더라도 러너/검증 대의원 실행 전 Gate 사전 검사에서 `ErrProtectedPathTampered`로 즉시 차단.
   - **AC-09 (고위험 2인 검증 불일치 상정)**: `verify_quorum == 2` 태스크에서 두 검증 대의원 판정이 `1:1`로 갈리면 자동 통과나 재시도 루프 없이 양측 `citations[]`가 첨부된 `contest` 결정 카드 생성.
