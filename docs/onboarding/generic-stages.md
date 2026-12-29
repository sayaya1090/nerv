# 문서 검토와 승격 API v1 · #1260

## 범용 단계

secure 워크스페이스에서 별도 ID로 생성한다. 서버가 지원하는 첫 흐름은 고정된 검토 → 승인 → 승격이다. 문서 참조와 수동 검토 증빙은 운영자가 확인한 식별자다. 서버는 참조를 따라가거나 내용을 실행하지 않는다. 본문이나 비밀을 넣지 않는다.

최초 설치에서는 워크스페이스와 세션을 확보한 후 별도 요청으로 시작한다. open 구역은 호출하지 않고 viewer에게는 조회만 제공한다.

관리자는 `POST /api/generic-stages?zone=secure&workspace_id=team`으로 아래 네 요청을 순서대로 보낸다. 각 행은 독립된 JSON 본문이다. 콘솔의 기존 인증과 Origin 검사를 사용한다.

```jsonl
{"contract_version":1,"stage_kind":"generic","id":"doc-1","action":"create","document_ref":"policy@v1"}
{"contract_version":1,"stage_kind":"generic","id":"doc-1","action":"review","expected_revision":1,"evidence":"review-42"}
{"contract_version":1,"stage_kind":"generic","id":"doc-1","action":"approve","expected_revision":2}
{"contract_version":1,"stage_kind":"generic","id":"doc-1","action":"promote","expected_revision":3}
```

- create는 새 ID만 허용한다. 영숫자로 시작하는 최대 96자 ID에 영숫자와 점, 밑줄, 하이픈을 쓸 수 있다. document_ref는 256바이트, evidence는 512바이트까지 허용한다.
- review는 공백이 아닌 검토 증빙을 요구한다. approve와 promote는 서로 다른 명령이다. 세 명령 모두 직전 응답의 revision을 사용한다. 같은 관리자가 검토와 승인을 수행할 수 있다.
- 상태는 review → awaiting_approval → approved → promoted 순이다. 성공한 명령만 secure 원장에 인증된 사용자와 함께 기록한다. 단계의 revision과 전역 원장 쓰기 시퀀스를 모두 검사한다. 충돌하면 상태를 다시 읽는다.
- viewer 이상은 `GET /api/generic-stages?zone=secure&workspace_id=team&id=doc-1`으로 조회한다. id를 생략하면 ID 순으로 정렬한 목록을 반환한다. 목록 형식은 `{"contract_version":1,"workspace_id":"team","stages":[]}`이며 각 항목에 정수 revision이 있다. 단건 GET과 POST는 같은 형태의 200 응답을 반환한다. revision과 expected_revision은 정수이고 evidence는 문자열이다.

```json
{"contract_version":1,"stage_kind":"generic","id":"doc-1","workspace_id":"team","document_ref":"policy@v1","state":"promoted","evidence":"review-42","revision":4}
```

|응답 예시|UI/UX 처리|
|---|---|
|400 `{"error":"invalid generic command","code":"invalid_generic_command"}`|계약 버전·종류·필수값을 확인한다. review의 evidence가 누락되거나 공백뿐인 경우와 생성 이후 expected_revision이 없거나 양수가 아닌 경우도 포함한다. Git, 배포, 승인 결과 필드를 전송하지 않는다.|
|401 `{"error":"missing or invalid session token"}`|다시 인증한다.|
|403 `{"error":"action unavailable for this workspace role"}`|관리 권한을 확인한다. 기능을 사용할 수 없는 경우에도 변경을 중단한다.|
|404 `{"error":"stage not found","code":"generic_stage_not_found"}`|범위와 ID를 확인한다. 구 서버에서 경로 자체가 없거나 계약을 확인할 수 없으면 기능을 중단한다. 소프트웨어 API로 재시도하지 않는다.|
|409 `{"error":"stage revision changed","code":"revision_conflict","current_revision":2}`|단건을 재조회한다. 원장 쓰기 경합 시 current_revision은 생략한다. 자동 재전송하지 않는다.|
|409 `{"error":"stage gate conflict","code":"stage_conflict"}`|검토 증빙과 승인 순서를 확인한다.|

## 소프트웨어 경계

범용 승격은 문서 상태만 변경한다. 같은 문자열의 프로젝트·릴리즈 ID와 연결하지 않는다. Git 작업, 배포, 태그, 기존 릴리즈 검증 및 승인 기록에 영향을 주지 않는다.

[온보딩 v1](../ONBOARDING_API.md)은 stage_kind를 받지 않으며 target_repo_id가 필수다. 새 저장소 등록을 건너뛴 기존 워크스페이스는 이미 소속된 등록 저장소를 참조할 수 있다. 다른 워크스페이스의 저장소를 ID만으로 가져오지 않는다. 신규 워크스페이스에 필요한 소속은 별도로 구성해야 한다.

[미리보기](dependency-resolution.md)에서 `{"contract_version":1,"changes":{"stages":{"enabled":true,"options":{"stage_kind":"generic"}}}}`은 신규 범용 설정이다. 기존 소프트웨어 바인딩을 이 요청으로 전환할 수 없다. 별도 문서 API는 소프트웨어와 공존한다.

PR 허용만으로 자동화를 요구하지 않는다. PR 자동화에는 호스팅과 관리 능력이 필요하다. PR 금지 시 역병합은 disabled만 허용한다. CI 자동 관문은 대상·구역·소속이 일치하는 상태 조회 연결이 필요하고 dispatch는 실행 기능도 요구한다. 온보딩의 역병합 준비 진단은 기존처럼 저장 유효성과 분리한다. 실행 시 릴리즈에 고정된 정책과 관문을 적용하고 현재 연결 및 접근 범위를 다시 확인한다.

## 실행 직전 검사와 회귀 근거

기존 설치에서 새 저장소 입력을 생략하는 것과 기존 repo 기능을 명시적으로 비활성화하는 것은 다르다. 전자는 워크스페이스에 배정된 등록 저장소를 사용할 수 있다. 후자는 저장소를 사용하는 소프트웨어 작업을 차단한다. 등록소에 repository.git 선언이 있어도 실제 대상과 소속 확인을 대신할 수 없다.

설정 저장소를 제공하는 호스트에서는 프로젝트 변경·릴리즈 계획·실행 시 노드, 구역, 워크스페이스에 맞는 설정을 다시 읽는다. 저장된 CI·PR 옵션은 릴리즈에 고정한 정책에 추가로 적용한다. CI 접근 회수, 사용할 수 없는 제공자 지정, 읽기 실패, 범용 설정을 통한 소프트웨어 실행은 거부한다. 설정 포트가 없는 기존 호스트는 기존 프로젝트와 릴리즈 관문을 유지한다.

| 검사 | 관측 결과 |
|---|---|
| [TestGenericStageDocument](../../internal/adapter/web/generic_stage_test.go) | 검토 후와 승격 후 서버 재시작 및 재조회 성공. 증빙 누락 400, 승인 전 승격 409, 다른 워크스페이스 404. 승인된 전이 4건만 기록됐고 checkout과 GitOps 호출은 각각 0건 |
| [TestCapabilityPreview](../../internal/adapter/web/capability_preview_test.go) | 저장소 없는 신규 범용 설정 허용, 소프트웨어 대상 누락·기존 바인딩의 범용 전환 거부, 기존 저장소 재사용 및 소속 회수 확인 |
| [TestSoftwareStageGates, TestSoftwareStageSnapshot](../../internal/app/software_stage_test.go) | 수동·PR·역병합·CI 조합 11개와 기존 스냅샷 검사 통과. 수동 프로젝트로 바꾸어도 고정 CI가 유지되며 보조 대상 누락과 PR 금지 상태의 자동 병합은 거부 |
| [TestSoftwareStageSavedGates, TestSoftwareStageSettingsIsolation](../../internal/app/software_stage_settings_test.go) | 저장 설정 포트 대역과 임시 JSONL을 사용했다. 정상·명시 지정은 승격, 접근 회수 2종·무효 지정·범용 설정은 ready_for_deploy 유지. 다른 노드 및 기능 비활성화도 차단 |
| [TestOnboardingV1](../../internal/adapter/web/setup_readiness_test.go) | setup/apply와 workspaces/provision 모두 stage_kind=generic 거부. target_repo_id 누락 시 미리보기 valid=false, 저장 400 |
| [릴리즈 재생](../../internal/app/stage_deploy_test.go), [고정 정책](../../internal/app/verification_evidence_test.go) | 상위 단계 보존, 재계획 후 검증 무효화, 재시작 후 고정 게시 계획 유지, 정책 단계 대체 거부 |

저장소 루트에서 핵심 회귀를 재실행한다.

```sh
go test -race -count=1 -v ./internal/app ./internal/adapter/web -run '^Test(GenericStage.*|SoftwareStage.*|Capability.*|OnboardingV1|StageRunnersScope|ProjectBackMergePolicy|CustomBackMergeAfterRestart|BackMergeRequiresCIForExactHead|DeployReleaseStageEnforcesUpstreamOrderAndSequentialPromotion|StageMilestoneGatingBlocksDownstreamCIUntilUpstreamReleased|UpdateReleasePlan_ResetFromStagePreservesUpstream|PinnedPublicationAcrossRestart|RecoveryOnlyPlanAndReplay|ReleaseReplanInvalidatesVerificationAcrossReplay|PolicyStageCannotBeSubstituted|RecordStageRequiresPRAndPinnedCandidate)$'
```

2026-12-29 21:38 UTC에 할당 기준 540e0bef 위 변경으로 24개 상위 테스트가 통과했다. 별도로 Go overlay에서 51ac27f1의 #1261 저장 구현과 f6708b07의 #1264 회귀를 연결했다. 두 브랜치가 함께 바꾼 라우트와 미리보기에는 PUT, 범용 단계, PR 제공 능력을 함께 반영했다. TestCapabilityMatrix1264의 정상·저장소 회수·CI 회수와 TestCapabilityDocumentApproval1264가 통과했다. 통합 후보에서는 해당 SHA 기준으로 다시 실행한다. 운영 배포는 수행하지 않았다.
