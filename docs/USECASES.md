# NERV — 핵심 유스케이스 및 검증 추적표

[↑ 프로젝트 README](../README.md) | [← 아키텍처 명세](ARCHITECTURE.md) | [사용자 시나리오 →](SCENARIOS.md) | [데이터/산출물/직군 계약 →](CONTRACTS.md) | [런타임/CLI 운영 가이드 →](OPERATIONS.md) | [웹 콘솔 설계 →](WEB_UI.md)

> **문서-테스트 동기화 불변식.** 본 문서의 모든 유스케이스는 시퀀스 다이어그램(`mermaid`)과 실제 실행되는 자동화 테스트 함수를 1:1로 매핑합니다. `internal/arch/arch_test.go`의 `TestDocumentationLinksAndUseCaseTestRefs`가 본 문서에 기재된 `Test*` 함수의 실제 존재 여부와 링크 유효성을 매 빌드 자동 검사합니다.

---

## 0. 유스케이스 커버리지 매트릭스

| UC ID | 유스케이스 명 | 핵심 계층 / 패키지 | 상태 | 대응 자동화 테스트 |
|---|---|---|---|---|
| **UC-01** | 표준 직군 기반 `Seat` 프로비저닝 및 구역/도구 권한 차단 | `core/archetype`, `core/zone`, `app.ProvisionSeat` | 구현됨 | `TestZoneAndDossierInvariants`, `TestEndToEndMixedZonePipelineAndIntegrationRollback` |
| **UC-02** | 오르막 50% `AtRisk` 경보, 100% 서킷 브레이커 및 얕은 히스토리 복귀 | `core/caseflow`, `core/forecast` | 구현됨 | `TestCaseHistoryResumeAndNonBlockingDecision`, `TestForecastPriorityAndMonteCarlo` |
| **UC-03** | 외부 오염(`open`) 산출물의 `Extractor Quarantine` 정형 추출, OS 샌드박스 이그레스/읽기 격리 및 OpenCode 인증 분리 | `core/pact`, `adapter/runner`, `adapter/delegate` | 구현됨 | `TestValidatePactAndSecurityGuards`, `TestAllowlistRunnersAndSlotBinding`, `TestCLIDelegateProcessGroupInterruptAndReadOnlyGuard`, `TestModelFlagsDefaultSandboxReadDenyAndEgressProxy`, `TestLinuxBwrapAlwaysUnsharesNetworkInSecureZone`, `TestOpenCodeInlineConfigAuthEnvAndProxySeparation` |
| **UC-04** | 해시 고정형(`SHA-256`) 비식별 공개 파생본(`@vN.public`) 반출 심사 및 TOCTOU 방어 | `adapter/declass`, `app.ApproveDeclassification` | 구현됨 | `TestDeclassificationScannerAndDelegateGuards`, `TestEndToEndMixedZonePipelineAndIntegrationRollback` |
| **UC-05** | 3종 격리실 위상 병합/체크포인트 복구/검증기 교차 재배정 및 다중 저장소(`Polyrepo`) 롤백 | `adapter/cell`, `app.ExecutePact` | 구현됨 | `TestGitWorktreeCellsAndOpenZoneIsolation`, `TestEndToEndMixedZonePipelineAndIntegrationRollback`, `TestCheckpointResumeParallelWavesAndVerifierAutoRotation` |
| **UC-06** | 오르막 기억 회상(`Recall`), 구역 격리형 리플렉션(`Reflection`), 자동 드림(`Dream`) 숙성 및 `flock` 원장 | `core/dossier`, `app.InvestigateCase`, `adapter/store/jsonl` | 구현됨 | `TestZoneAndDossierInvariants`, `TestMultiInstanceFlockAppendAndSparseIndexSeek`, `TestUphillRecallAndPostCaseReflectionAutoDreamLoop` |
| **UC-07** | 피드백 수렴(오염 격리) → 이슈 추적 → 릴리즈/대상 구속형 배포 승인(단일 사용) 및 산출물 발행 | `core/delivery`, `app.PlanRelease`, `app.DeployRelease` | 구현됨 | `TestFeedbackTaintIssueLifecycleAndReleaseReadiness`, `TestStrictRatifyAllowlistReleaseSingleUseAndFailoverErrorAtomicity` |
| **UC-08** | 에이전트 쿼터/인증/게이트웨이 장애 감지, 재시도 단락, 3축(모델/프로바이더/하네스) 무손실 페일오버 | `core/telemetry`, `app.SwitchSeatRouting` | 구현됨 | `TestClassifyDelegateErrorsAndFailoverCandidates`, `TestQuotaExhaustionShortCircuitAndSeamlessFailover` |
| **UC-09** | 웹 콘솔 BFF(`cmd/nerv-web`) 구역 분리 API, `Origin`/세션 토큰, `/api/stream` WebSocket 통합 이벤트, 외부 커넥터 경계 | `adapter/web`, `adapter/connector`, `cmd/nerv-web` | 구현됨 | `TestWebBFFZoneIsolationCSRFTokenSnapshotAndSSE`, `TestStreamOpenViewerNeverReceivesSecureOrDecisionEvents`, `TestSecurityReviewRound2_ConnectorTaintOutboundReplaySSRFAndRedaction` |
| **UC-10** | 결정 전 실시간 스티어링/중단(`SteerCase`), 다중 이슈 묶음 배정/종결 및 `open → secure` 케이스 ID 비노출 | `app.SteerCase`, `app.BundleIssuesIntoNewCase`, `app.CloseIssueWithAgentComment`, `adapter/web` | 구현됨 | `TestMidFlightSteerInterruptsLiveRunPinsDossierAndInjectsPrompt`, `TestReviewRound9_AllFiveBackendFindings` |

---

## UC-01: 표준 직군(`Archetype`) 기반 `Seat` 프로비저닝 및 보안 차단

### 목적과 사전 조건
- **목적**: 에이전트가 임의 직군을 발명하지 못하도록 내장 9대 표준 직군(`backend-dev` ~ `security-auditor`, `qa-release` 포함)으로부터 도메인 전담 `Seat`(`N:1`)를 배치하되, 잘못된 모델 엔드포인트나 외부 웹 도구가 `secure` 구역에 연결되는 것을 기동 전에 차단합니다.
- **사전 조건**: 운영자가 `nerv.toml` 또는 실행 구성에 `EndpointProfile`(`approved_for_secure`)을 등록한 상태입니다.

### 실행 시퀀스

```mermaid
sequenceDiagram
    actor Manager as 관리자 (CLI / 콘솔)
    participant Svc as app.Service
    participant Arch as core/archetype & zone
    participant Ledger as jsonl.Store (global.jsonl)
    participant Dossier as DossierStore

    Manager->>Svc: ProvisionSeat(seat, endpointProfile)
    Svc->>Arch: ValidateSeat(seat, endpointProfile)
    Arch->>Arch: 1) seat_id != archetype_id (N:1 도메인 명명 검사)
    Arch->>Arch: 2) ValidateSeatBinding (secure면 approved_for_secure 필수)
    Arch->>Arch: 3) ToolPreset.AllowedInZone (secure에서 web-research 차단)
    Arch->>Arch: 4) AllowedNamespaces ⊆ Archetype 접두사 검사
    alt 검증 실패
        Arch-->>Svc: ErrUnapprovedSecureProfile / ErrDisallowedToolPreset / ErrNamespaceOutOfBounds
        Svc-->>Manager: 프로비저닝 즉시 거절 (원장 기록 없음)
    else 검증 통과
        Svc->>Ledger: AppendGlobal(seat.Zone, "seat.provisioned")
        Svc->>Dossier: SaveDossier(초급 빈 RoleDossier, 토큰 상한 4096/256 설정)
        Svc-->>Manager: 배치 완료
    end
```

### 검증 테스트
- `TestZoneAndDossierInvariants` ([case_test.go](../internal/core/caseflow/case_test.go)): 퍼블릭 엔드포인트의 `secure` 바인딩 거절(`ErrUnapprovedSecureProfile`) 및 `secure` Seat에 `web-research` 프리셋 부여 시 `ErrDisallowedToolPreset` 거절 검증.

---

## UC-02: 오르막 정체 경보(`AtRisk`), 서킷 브레이커 및 얕은 히스토리 복귀

### 목적과 사전 조건
- **목적**: 원인 미규명 상태에서 예산을 태우는 작업을 50% 지점에서 조기 감지(`at_risk`)하고, 100% 도달 시 멈춘 뒤 관리자 연장 결정이 나면 직전 세부 단계(`investigating` 또는 `coordinating`)로 정확히 복귀합니다. 또한 비차단 병렬 결정(`blocking_case: false`)은 진행 중인 조율을 멈추지 않습니다.

### 실행 시퀀스

```mermaid
sequenceDiagram
    participant Coord as 코디네이터
    participant Case as caseflow.Case
    participant Forecast as forecast.Compute
    actor Manager as 관리자

    Coord->>Case: RecordSpend(시간 50% 경과, evidence_secured=false)
    Case-->>Coord: HillState = at_risk
    Coord->>Forecast: Compute(case, pact=nil)
    Forecast-->>Manager: Stage 1 (uphill_exploring, hill_position="at_risk", 가짜 시간 ETA 숨김)
    Coord->>Case: RecordEvidence() + StartCoordinating()
    Case-->>Coord: HillState = coordinating
    Coord->>Case: RequestDecision(kind=provision_seat, blocking_case=false)
    Note right of Case: 비차단 안건이므로 coordinating 상태 유지
    Coord->>Case: RecordSpend(예산 100% 도달)
    Case-->>Coord: ResumeTarget = coordinating, HillState = blocked_on_decision
    Manager->>Case: ResolveDecision(dec_id, "extend_20m", +20m)
    Case-->>Coord: HillState = coordinating (얕은 히스토리 복귀)
```

### 검증 테스트
- `TestCaseHistoryResumeAndNonBlockingDecision` ([case_test.go](../internal/core/caseflow/case_test.go))
- `TestForecastPriorityAndMonteCarlo` ([forecast_test.go](../internal/core/forecast/forecast_test.go)): Stage 1(`uphill_exploring`) > Stage 0(`cold_start`, 표본 5건 미만) > Stage 2(`empirical_downhill`, 1,000회 몬테카를로 `P50/P85`) 엄격 우선순위 검증.

---

## UC-03: 외부 오염 산출물(`open`)의 `Extractor Quarantine` 정형 추출 및 오염 전파 차단

### 목적과 사전 조건
- **목적**: 외부 웹에서 수집된 `open` 산출물(`market/competitor-pricing@v2`, `is_tainted == true`) 안에 숨은 프롬프트 인젝션 문장이 쓰기 권한을 가진 `secure` 코딩 대의원을 조종하지 못하도록 격리합니다.

### 실행 시퀀스

```mermaid
sequenceDiagram
    participant PactVal as pact.Validate
    participant Pipe as app.ExecutePact
    participant Agy as Delegate (consult_extract_only)
    participant Runner as AllowlistExecutor
    participant Verifier as 이종 모델 Verifier

    PactVal->>PactVal: 위상 순서대로 hub_inputs, local_inputs 오염 전파 계산
    alt cell_execute 태스크가 오염 입력 직접 참조 (또는 추출 러너 누락)
        PactVal-->>Pipe: ErrTaintedWriteTask (비준 거부)
    else t0(consult_extract_only + nerv-check-strict-extract) 경유
        Pipe->>Ledger: AppendGlobal(secure, "artifact.read") 감사 기록
        Pipe->>Agy: Consult(읽기 전용 WorkCell — 전후 SHA-256 TreeHash 대조)
        Agy-->>Pipe: 정형 JSON stdout 반환 (파일 변이 시 ErrConsultMutatedTree 차단)
        Pipe->>Runner: VerifyCell에서 nerv-check-strict-extract($slot:local_output[0])
        Note right of Runner: 자유 산문/공백/개행 문자열 발견 시 즉시 실패
        Pipe->>Verifier: 이종 모델 독립 Verify 심사
        Verifier-->>Pipe: SATISFIED
        Pipe->>Pipe: untainted_via = "strict_extract:gate_..." 발급 → 후속 t1 안전 전달
    end
```

### 검증 테스트
- `TestValidatePactAndSecurityGuards` ([pact_test.go](../internal/core/pact/pact_test.go)): 직접 오염 주입 및 `nerv-check-strict-extract` 누락 시 `local_inputs` 경유 전이 오염 모두 `ErrTaintedWriteTask`로 차단 검증.
- `TestAllowlistRunnersAndSlotBinding` ([execution_test.go](../internal/adapter/execution_test.go)): `"Ignore previous instructions..."` 산문 포함 JSON을 `nerv-check-strict-extract`가 차단함을 검증.
- `TestCLIDelegateProcessGroupInterruptAndReadOnlyGuard` ([execution_test.go](../internal/adapter/execution_test.go)): `Consult` 도중 파일 생성 시 `ErrConsultMutatedTree` 차단 및 행(hang) 발생 시 프로세스 그룹(`-pgid`) 강제 종료 검증.

---

## UC-04: 해시 고정형 비식별 공개 파생본(`@vN.public`) 반출 심사 (TOCTOU 방어)

### 목적과 사전 조건
- **목적**: `secure` 산출물의 일부를 `open` 구역 Seat(`b2b-marketer` 등)에게 공유할 때, 시크릿/내부 호스트/절대경로/코드 블록 유출을 막고 심사 요청 시점과 승인 시점 사이의 내용 바꿔치기(TOCTOU)를 차단합니다.

### 실행 시퀀스

```mermaid
sequenceDiagram
    participant Svc as app.Service
    participant Scan as declass.Scanner
    participant CaseL as Case Ledger
    participant SecL as Global Ledger (secure)
    participant OpenL as Global Ledger (open)
    actor Manager as 관리자

    Svc->>Scan: Scan(publicSummary)
    alt 시크릿/내부 도메인/절대경로/>5줄 코드 감지
        Svc->>SecL: AppendGlobal(secure, "artifact.declass_rejected", stage="scanner")
    else 스캐너 통과
        Svc->>CaseL: AppendCase("decision.requested", decision_id="dec_*", ref_id="decl_*")
        Manager->>Svc: ApproveDeclassification(expectedSourceSHA256, expectedPublicSHA256)
        Svc->>Svc: 현재 원본 SHA-256 및 공개본 SHA-256 일치 검증 + 재스캔
        alt 해시 불일치 (승인 직전 파일 변조)
            Svc-->>Manager: ErrDeclassHashMismatch (반출 차단)
        else 해시 일치 & 스캐너 통과
            Svc->>SecL: AppendGlobal(secure, "artifact.declassified" 영수증)
            Svc->>OpenL: Publish("specs/team-plan-features.public@v1")
            Svc->>CaseL: ResolveDecision("dec_*", "approve_public")
        end
    end
```

### 검증 테스트
- `TestDeclassificationScannerAndDelegateGuards` ([adapter_test.go](../internal/adapter/adapter_test.go))
- `TestEndToEndMixedZonePipelineAndIntegrationRollback` ([pipeline_test.go](../internal/app/pipeline_test.go)): `open` 열람자의 `secure` 원본 비가시성 확인, 변조 페이로드 `ErrDeclassHashMismatch` 거절, 정상 승인 후 `open` 태스크 잠금 해제 검증.

---

## UC-05: 3종 격리실(`Work` → `Verify` → `Integration Cell`) 위상 병합 및 무오염 롤백

### 목적과 사전 조건
- **목적**: 대의원이 원본 브랜치(`main`)를 직접 건드리지 못하게 격리하고, 개별 태스크는 통과했더라도 합쳤을 때 깨지는 변경이 `main`에 유입되는 것을 100% 차단합니다.

### 실행 시퀀스

```mermaid
sequenceDiagram
    participant Pipe as app.ExecutePact
    participant CellP as cell.GitWorktreeProvider
    participant Prod as 작성 Delegate
    participant Run as RunnerExecutor
    participant Ver as 이종 모델 Verifier
    participant Main as 원본 저장소 (main)

    loop 위상 정렬된 각 태스크
        Pipe->>CellP: CreateWorkCell (secure=git worktree, open=빈 디렉터리+ProjectedTaskSpec)
        Pipe->>Prod: Execute(WorkCell)
        Pipe->>CellP: CommitWorkCell + CreateVerifyCell (일회용 복제본)
        Pipe->>Run: RunTaskChecks(VerifyCell)
        Pipe->>Ver: Verify(VerifyCell) — 작성자와 다른 모델 계열 강제
        Pipe->>CellP: Cleanup(VerifyCell) (임시 캐시가 WorkCell에 남지 않음)
    end
    Pipe->>CellP: CreateIntegrationCell("main" HEAD 분리 워크트리)
    Pipe->>CellP: 위상 순서대로 MergeIntoIntegration("--no-ff")
    Pipe->>Run: 통합된 IntegrationCell 위에서 전 태스크 VerifyCmds 재실행
    alt 병합 충돌 또는 통합 재검증 실패
        Pipe->>CellP: Cleanup(IntegrationCell)
        Note over Main: main 브랜치는 1바이트도 변경되지 않음 (원래 SHA 유지)
        Pipe-->>Pipe: ErrMergeConflict / ErrIntegrationVerifyFailed
    else 전 검증 통과
        Pipe->>CellP: AdvanceBranch("main", mergedSHA) (fast-forward 조상 검증 포함)
        Pipe-->>Main: 통합 머지 커밋 반영 (언제든 git revert -m 1 가능)
    end
```

### 검증 테스트
- `TestGitWorktreeCellsAndOpenZoneIsolation` ([execution_test.go](../internal/adapter/execution_test.go))
- `TestEndToEndMixedZonePipelineAndIntegrationRollback` ([pipeline_test.go](../internal/app/pipeline_test.go)): 동일 모델 계열 감사 거부(`ErrSameModelForbidden`), 정상 위상 병합, 그리고 두 패치가 합쳐질 때 깨지는 회귀 시나리오(`CASE-19`)에서 `ErrIntegrationVerifyFailed` 반환 및 `main` SHA 무변경 실측 검증.

---

## UC-06: 구역 격리형 리플렉션(`Reflection`) 적재 및 드림(`Dream`) 기억 공고화

### 목적과 사전 조건
- **목적**: 각 `Seat`가 케이스 수행 경험을 통해 숙성되되, ① `secure → open` 기밀 메모 유출과 ② 단일 케이스 예외를 영구 법칙으로 착각하는 과적합(Overfitting)을 막습니다.

### 실행 시퀀스

```mermaid
sequenceDiagram
    participant Coord as 코디네이터
    participant Dossier as dossier.RoleDossier
    participant ZoneP as zone.FilterNoteForTarget
    actor Manager as 관리자

    Coord->>Dossier: RecordReflection(episode, declassified)
    Dossier->>ZoneP: source_zone → dossier.zone 흐름 검사
    alt secure 노트 → open Dossier (반출 영수증 없음)
        Dossier-->>Coord: ErrZoneContamination (적재 차단)
    else 구역 적합 & applies_when 명시 & <=256 토큰
        Dossier->>Dossier: episodic_buffer 적재 (최대 16건 유지)
    end
    Note over Dossier: 유휴 시간 & 미정리 에피소드 >= 5건 (ShouldTriggerDream)
    Coord->>Dossier: ConsolidateDream(candidates, supersedeIDs)
    Dossier->>Dossier: 근거 케이스 < 2건 후보 거절 (ErrInsufficientBacking)
    Dossier->>Dossier: 10케이스 연속 미인용 원칙 archived_principles로 강등
    Dossier->>Dossier: 활성 총량 <= 4096 토큰 유지 (pinned 교정 최우선 보존)
    Manager->>Dossier: Prune(entryID) (오학습 항목 수동 삭제 → dossier.pruned 기록)
```

### 검증 테스트
- `TestZoneAndDossierInvariants` ([case_test.go](../internal/core/caseflow/case_test.go))
- `TestJSONLStoreConcurrentAppendAndZoneIsolation` ([adapter_test.go](../internal/adapter/adapter_test.go)): 20개 고루틴 동시 원장 기록 단조 순서 보장 및 `open` 리더의 `secure` 전역 원장 접근 차단(`ErrLedgerZoneDenied`) 검증.

---

## UC-07: 피드백 수렴 → 이슈 추적 → 릴리즈/테스트 일정 및 실물 산출물 발행

### 목적과 사전 조건
- **목적**: 외부 고객 피드백(`open` 오염 격리)과 내부 QA/관측 신호를 추적 가능한 `Issue`로 묶어 `Case`와 연결하고, 출시 전 테스트 일정(`test_schedule`)과 운영 배포 승인(`deploy_approve`)이 모두 충족될 때만 배포를 허가하며 사람이 즉시 읽을 수 있는 마크다운 성적표 산출물을 생성합니다.

### 실행 시퀀스

```mermaid
sequenceDiagram
    actor Manager as 관리자 / QA
    participant Svc as app.Service
    participant Deliv as core/delivery
    participant Hub as ArtifactStore (.nerv/state/hub)

    Manager->>Svc: RecordFeedback(channel="customer_portal", summary="...")
    Svc->>Deliv: Feedback.IsTainted() == true (외부 유입 오염 마킹)
    Manager->>Svc: OpenIssue(ISS-42, feedback_ids=["fb_01"], target_release="REL-2026.12.01")
    Manager->>Svc: PlanRelease(REL-2026.12.01, test_schedule=[unit, staging_e2e, security_audit])
    Svc->>Deliv: RenderReleaseMarkdown(rel, issues)
    Svc->>Hub: Publish("releases/REL-2026.12.01@v1" + 실물 deliverable.md 파일 기록)
    Manager->>Svc: UpdateReleaseMilestone("staging_e2e", status="passed", artifact="qa/e2e@v1")
    Svc->>Deliv: CheckReadiness(issues) — 모든 테스트 passed & 포함 이슈 verified & deploy_approve 확인
    Svc->>Hub: Publish("releases/REL-2026.12.01@v2" 최신 성적표 갱신)
```

### 검증 테스트
- `TestFeedbackTaintIssueLifecycleAndReleaseReadiness` ([delivery_test.go](../internal/core/delivery/delivery_test.go))
- `TestRedTeamOpenZoneBypassAndStateAtomicity` ([redteam_zone_bypass_test.go](../internal/app/redteam_zone_bypass_test.go)): `open` 샌드박스 레드팀 침투 차단, 20고루틴 동시 배포 CAS 단일 소비, 면제 폐기 재사용 차단, 폴리레포 2단계 원자적 전진 검증.
- `TestComputeApprovalQualityDetectsRubberStamping` ([approval_test.go](../internal/core/telemetry/approval_test.go)): 3단계 위험 등급 기반 초단기 고무도장 승인 감지 및 승인 품질 지표 검증.

---

## UC-08: 에이전트 쿼터/게이트웨이 장애 감지, 재시도 단락, 3축 무손실 페일오버

### 목적과 사전 조건
- **목적**: 실행 중 대의원의 모델별 쿼터가 소진되거나 프로바이더 장애/인증 만료가 발생했을 때, 실패할 것이 확실한 동일 구성 재시도로 시간을 허비하지 않고 즉시 충격이 작은 순서(`switch_model` → `switch_endpoint` → `switch_delegate`)로 대안을 제안해 `Role Dossier` 기억 손실 없이 작업을 이어갑니다.

### 실행 시퀀스

```mermaid
sequenceDiagram
    participant Pipe as app.ExecutePact
    participant Codex as codex (주 실행기)
    participant Tel as telemetry.ClassifyDelegateError
    participant Ledger as Global & Case Ledger
    actor Manager as 관리자
    participant Magi as magi (대체 실행기)

    Pipe->>Codex: Execute(t1_billing_impl, MaxRetries=3)
    Codex-->>Pipe: Error: "You've hit your usage limit, resets 15:00"
    Pipe->>Tel: ClassifyDelegateError(err)
    Tel-->>Pipe: State=quota_exhausted, RetryableSameDelegate=false
    Note right of Pipe: 나머지 3회 재시도를 즉시 단락(Short-Circuit)
    Pipe->>Ledger: RecordDelegateStatus(codex=quota_exhausted) + DecisionRequested(delegate_failover)
    Manager->>Pipe: ResolveDecision("nerv decide 1 1" → "failover_magi")
    Pipe->>Ledger: SwitchSeatDelegate(billing-api: codex → magi, RoleDossier 유지)
    Pipe->>Magi: Execute(t1_billing_impl) → VerifyCell → IntegrationCell 병합 완료
```

### 검증 테스트
- `TestClassifyDelegateErrorsAndFailoverCandidates` ([health_test.go](../internal/core/telemetry/health_test.go))
- `TestQuotaExhaustionShortCircuitAndSeamlessFailover` ([pipeline_test.go](../internal/app/pipeline_test.go))

---

## UC-09: 웹 콘솔 BFF 구역 분리 API, 단일 WebSocket 스트림 및 외부 커넥터 경계

### 목적과 사전 조건
- **목적**: 로컬 Go BFF(`cmd/nerv-web`)가 관리자(`web-session.token`)와 열람자(`web-open.token`) 세션을 물리적으로 분리하고, 동일 출처 `Origin` 및 일회용 티켓 검증을 거친 `/api/stream` WebSocket 스트림에서도 `open` 구독자에게 `secure` 케이스/태스크/결정 이벤트를 일절 노출하지 않습니다.

### 실행 시퀀스

```mermaid
sequenceDiagram
    actor Viewer as open 열람자 (브라우저)
    participant Web as web.Server (BFF)
    participant Stream as streamHub (/api/stream)
    participant Store as jsonl.Store

    Viewer->>Web: POST /api/stream/ticket?zone=secure (X-Nerv-Token: open_token)
    Web-->>Viewer: 403 Forbidden (열람자의 secure 티켓 요청 거부)
    Viewer->>Web: POST /api/stream/ticket?zone=open
    Web-->>Viewer: 200 OK {ticket} (30초 수명, 1회용)
    Viewer->>Stream: GET /api/stream?ticket=... (Origin 동일 출처 검증)
    Stream->>Store: ReadGlobal(open) + open 케이스 가시 태스크 투영
    Stream-->>Viewer: stream.ready + 구역 투영된 이벤트 봉투만 전송 (decision.*, secure 케이스 0건)
```

### 검증 테스트
- `TestWebBFFZoneIsolationCSRFTokenSnapshotAndSSE` ([server_test.go](../internal/adapter/web/server_test.go))
- `TestStreamOpenViewerNeverReceivesSecureOrDecisionEvents` ([stream_test.go](../internal/adapter/web/stream_test.go))
- `TestSecurityReviewRound2_ConnectorTaintOutboundReplaySSRFAndRedaction` ([review_round2_regressions_test.go](../internal/app/review_round2_regressions_test.go))
- `TestProjectIssuesForZoneUnifiesListAndReleaseVisibility` ([delivery_test.go](../internal/core/delivery/delivery_test.go))
- `TestCaseAndAgentViewsSingleReadPerCaseAndAtomicRunIDHandoff` ([server_test.go](../internal/adapter/web/server_test.go))

---

## UC-10: 결정 전 실시간 스티어링/중단, 다중 이슈 묶음 배정 및 에이전트 댓글 종결

### 목적과 사전 조건
- **목적**: ① 결정 카드가 올라오기 전이라도 조사나 셀 실행이 엉뚱한 방향으로 흐르면 관리자가 실시간으로 하위 프로세스를 중단하거나 방향 교정 지시를 주입하고, ② 여러 유사 이슈를 케이스에 일괄 배정할 때 `open → secure` 교차 연결 ID가 공개 산출물에 유출되지 않게 분리하며, ③ 검증되지 않은 이슈가 수동 종결 한 번으로 릴리즈 준비 관문을 우회하지 못하게 차단합니다.

### 실행 시퀀스

```mermaid
sequenceDiagram
    actor Manager as 관리자 (/cases, /agents, CLI)
    participant Svc as app.Service
    participant Del as CLIDelegate (실행 중 프로세스)
    participant Dossier as RoleDossier
    participant Tracker as GitHub / GitLab API

    Note over Svc,Del: 1) 결정 전 실시간 선점 중단 및 방향 재설정
    Manager->>Svc: SteerCase(CASE-18, action="interrupt_and_steer", pin=true, directive="...")
    Svc->>Del: attemptCtx Cancel + Interrupt(runID) (-pgid SIGTERM)
    Svc->>Svc: ErrManagerInterrupted 단락 (오탐 delegate_failover 미생성, coordinating 전환)
    Svc->>Dossier: AddCorrection(pinned=true) + 후속 프롬프트 최상단 자동 주입

    Note over Manager,Tracker: 2) 다중 이슈 배정(교차 구역 격리) 및 종결 자격 검증
    Manager->>Svc: AssignIssuesToCase([ISS-OPEN-1], secure CASE-18)
    Svc->>Svc: open 원장에는 ActiveCaseID 비움, secure/cross-zone-issue-cases.json에만 기록
    Manager->>Svc: CloseIssueWithAgentComment(ISS-OPEN-1, resolution="completed") (케이스 investigating 중)
    Svc-->>Manager: 409 ErrIssueVerificationRequired (미검증 이슈 completed 종결 차단)
    Manager->>Svc: CloseIssueWithAgentComment(ISS-GL-MR, resolution="not_needed", push_external=true)
    Svc->>Tracker: SupportsIssueClose 선검증 -> 댓글 게시 -> PUT merge_requests/{iid} state_event=close
```

### 검증 테스트
- `TestMidFlightSteerInterruptsLiveRunPinsDossierAndInjectsPrompt` ([server_test.go](../internal/adapter/web/server_test.go)): 가동 중인 실행에 대한 즉시 프로세스 중단, `coordinating` 전환, `RoleDossier` 상시 고정 및 후속 프롬프트 주입 검증.
- `TestReviewRound9_AllFiveBackendFindings` ([server_test.go](../internal/adapter/web/server_test.go)): `open` 이슈의 `secure` 케이스 배정 시 `open` 릴리즈 문서 비노출, 조사 중 이슈 `completed` 종결 `409` 차단, GitLab MR 닫기 및 미지원 커넥터 사전 거절, 묶음 발행 및 릴리즈 산출물 게시 재시도 복구 일괄 검증.
- `TestReviewRound10_CrossProcessInterruptFullPipelineCancelBlockingDecisionAndFlock` ([server_test.go](../internal/adapter/web/server_test.go)): 교차 프로세스(`CLI -> 실행 소유 Service`) 중단 신호 및 종료 확인 대기, 검증 관문 및 `fan_out` 병렬 후보 실행 단계 전체 취소, 미해결 차단 결정(`blocked_on_decision`) 보존, `secure` 케이스 내 `open` 태스크 실행 시 `open` 열람자 비노출, `cross-zone-issue-cases.json` 교차 프로세스 `flock` 동시성 보호 및 손상 감지 검증.
