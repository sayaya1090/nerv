# v0.10.108 선택 기능 조합 검증 · #1264

**QA 실패 · CI 접근 회수 후 승격 허용 및 범용 API 미포함** · 2026-12-29 21:19–21:41 UTC · REL-2026.12.30-v0.10.108

[후보 51ac27f1599f3201b565398ddff181c95b774d07](https://github.com/sayaya1090/nerv/commit/51ac27f1599f3201b565398ddff181c95b774d07)에서 검증을 시작했다. 재개 시 작업트리 HEAD 44a66da1은 같은 후보 위에 #1264의 테스트와 문서만 추가한 하네스 커밋이다. 21:41 UTC 재조회에서도 릴리즈 후보는 그대로였다. 임시 JSONL과 HTTP 테스트 서버, 모의 제공자, 브라우저용 모의 응답을 사용했다. 추가 회귀 테스트는 동일 후보의 서버 구현에 연결했다. 운영 설정과 실행 코드는 변경하지 않았다.

Release QA 독립 확인(CASE-peer-ca19cdf174f924b042de4d7197756dc8, 21:19:26 UTC)에서도 같은 SHA에서 빈 등록소, v1, 의존성과 설정 관련 Go 검사, Node 모델 13건과 자산 검사는 통과했고 [#1260](https://github.com/sayaya1090/nerv/issues/1260)은 미포함이었다. 아래 HTTP 조합과 브라우저 결과는 이 작업트리에서 추가 확인했다.

## 격리 검증표 · 21:40 UTC 재실행

할당 작업트리 HEAD `f6708b07cab9e779caad73f1042578ec63b1b854`와 후보 간 차이는 이 문서와 capability_matrix_test.go 두 파일이다. 재실행에서 저장소 등록만 제거하는 repo-missing 검사를 추가했다. 제품 코드는 후보 그대로다. 아래 표는 기존 독립 검토와 별도로 실행한 결과다.

Go 경쟁 상태 검사에서 상위 테스트 37건 중 **35건 통과, 2건 실패, 0건 건너뜀**을 확인했다. Core 6건, JSONL 1건, App 14건은 모두 통과했고 Web 16건 중 2건이 실패했다. 하위 테스트는 중복 합산하지 않았다. 전체 config·arch·delivery 검사와 Node 24/24는 별도 실행이다.

| 항목 | 기대 | 실제 관측 | 회귀 검사 |
|---|---|---|---|
| 선택 기능 0개 | 빈 호스트에서 기본 업무 가능 | features=[] 확인 후 CASE-EMPTY 생성과 동일 ID 재조회 성공 | [TestCapabilityEmptyHost](../../internal/adapter/web/capabilities_test.go) |
| 선택 없는 설치 | 최초·추가 모두 설정 없이 진행 | 두 v1 경로에서 dry run과 저장 통과, 재로드 성공 | [TestOnboardingWithoutOptionalFeatures](../../internal/adapter/web/setup_empty_catalog_test.go) |
| Git 없는 승인 | 문서 생성부터 재시작·승격까지 성공 | **실패** · POST create 404 unknown API endpoint. 검토·승인·승격과 무호출은 생성 실패로 미실행 | [TestCapabilityDocumentApproval1264](../../internal/adapter/web/capability_matrix_test.go) |
| 기존 저장소 재사용 | 신규 등록 없이 기존 대상 사용 | preview와 PUT 유효, 프로젝트 생성 성공, 허용된 모의 단계 released | [TestCapabilityMatrix1264/allowed](../../internal/adapter/web/capability_matrix_test.go) |
| 대상 등록 누락 | 소속만 남아도 승격 거부 | 프로젝트 생성 전 missing_capability, 등록 제거 후 실행도 capability unavailable, ready_for_deploy 유지 | [TestCapabilityMatrix1264/repo-missing](../../internal/adapter/web/capability_matrix_test.go) |
| 저장소 소속 회수 | 등록만 남아도 거부 | ready_for_deploy 유지, stage 상태 비어 있음 | [TestCapabilityMatrix1264/repo-revoked](../../internal/adapter/web/capability_matrix_test.go) |
| PR 허용·금지 | 금지 시 disabled만 허용 | 8/8 통과. allowed의 disabled·case·actions, forbidden의 disabled 허용. forbidden의 case·actions와 쓰기 거부·모드 누락 차단 | [TestProjectBackMergePolicy](../../internal/app/back_merge_policy_test.go) |
| 역병합 CI | 정확한 head만 인정 | 다른 SHA의 성공 결과로 역병합 진행 불가 | [TestBackMergeRequiresCIForExactHead](../../internal/app/backmerge_case_test.go) |
| 모의 호스트 0·1·복수와 교체 | 누락·모호성 거부, 명시 선택 보존 | 0개 missing_capability, GitHub 단독 허용, 복수 provider_required, 교체 후 GET example.gitlab, 해제 후 invalid_provider | [TestCapabilityMatrix1264](../../internal/adapter/web/capability_matrix_test.go) |
| 선택·필수 CI | 선택 누락은 경고, 필수 누락은 거부 | 선택 CI 없이 PR 저장 성공, ci_gate 활성 시 CI 없으면 거부, 있으면 저장 성공 | [TestCapabilityMatrix1264](../../internal/adapter/web/capability_matrix_test.go) |
| CI 접근 회수 | 미리보기·저장·실행 모두 거부 | **실패** · 앞 두 요청은 missing_capability로 거부, 실행은 오류 없이 released 기록 | [TestCapabilityMatrix1264/ci-revoked](../../internal/adapter/web/capability_matrix_test.go) |
| 의존성 판정 | 필수 누락·조건 충족 시 누락 차단, 선택 누락 허용 | 15/15 통과. 조건 off 허용, on 거부, conflict·cycle 경로·incompatible_version·미등록·권한 회수 확인 | [TestCapabilityResolution](../../internal/core/capability/resolve_test.go) |
| 온보딩 미리보기·적용 | 검사 결과와 저장 상태 일치, 실패 시 변경 금지 | 두 경로 모두 required_check_missing 상태 blocked 유지. 등록 변경 후 409, 부분 저장 없음. 저장 허용된 초안은 재조회 시 정책·태그·마일스톤 유지 | [TestOnboardingV1](../../internal/adapter/web/setup_readiness_test.go) |
| 구역·워크스페이스 | 권한과 변경 범위 격리 | open 자격으로 secure 쓰기, secure 관리자의 open 쓰기, viewer의 타 워크스페이스 쓰기 모두 403. 타 범위 revision 409, 이벤트 미전달 | [TestFeatureSettings](../../internal/adapter/web/feature_settings_test.go) |
| 권한 회수와 설정 재시작 | 설정 복원, 이전 승인 재사용 금지 | 재등록 후 숨김, 재시작 후 stages의 repo:a 및 revision 3 유지. 재승인 후 모의 기능 repo:b 확인. 단계 비활성 상태 재시작 후 변경 거부 | [TestFeatureSettings](../../internal/adapter/web/feature_settings_test.go) |
| 동시 저장·중단 | 한 건만 기록하고 실패 전 값 보존 | 두 저장소 중 한 건 성공·한 건 충돌, generation 1. 취소·스키마 오류 후 원본 바이트 동일, 손상 파일 덮어쓰기 거부 | [TestFeatureSettingsCAS](../../internal/adapter/store/jsonl/features_test.go) |
| 이관 실패 | 다른 기능까지 부분 반영 금지 | v2 이관 시 409, seats revision 0 및 전체 revision 유지. v1 재등록 후 기존 revision 2 복원 | [TestFeatureSettings](../../internal/adapter/web/feature_settings_test.go) |
| 기존 설치 설정 | 저장·재로드 후 검증 정보 보존 | 임시 TOML에서 cargo-test, cargo test 및 마일스톤별 담당자 유지 | [TestProjectVerificationOwnerRoundTrip](../../internal/adapter/config/toml_test.go) |
| 기존 승인 이력 | 구형 케이스 승인 이벤트 해석 | 기존 케이스 스트림 승인 호환 검사 통과 | [TestReleaseDecisions_LegacyCaseStreamDeployApproveCompatible](../../internal/app/release_decisions_decoupled_test.go) |
| 기존 역병합 정책 | 재시작 시 저장한 정책 적용 | 다시 읽은 reconcile.yaml을 another.yml로 바꾼 요청 거부 | [TestCustomBackMergeAfterRestart](../../internal/app/back_merge_actions_test.go) |
| 릴리즈 스냅샷 | 고정 게시 대상 유지, 변조 거부 | 재시작 후 acme/site 검증, 변경된 대상과 정책 누락 거부 | [TestPinnedPublicationAcrossRestart](../../internal/app/verification_evidence_test.go) |
| 재계획 | 상위 단계 보존, 이전 검증 재사용 차단 | 상위 단계 보존 및 원장 재생 후 검증 무효화 모두 통과 | [TestReleaseReplanInvalidatesVerificationAcrossReplay](../../internal/app/stage_deploy_test.go) |
| v1 클라이언트와 #1252 | 기존 요청 유지 및 UI 확장 해제 | 공통 예제 6/4/2와 필드 제한 통과. Node 24/24, 앞선 모의 브라우저 4종 통과 | [v1](check-examples.cjs) · [확장](../../clients/web/ui/test/extension-registry-and-ports.test.cjs) · [온보딩](../../clients/web/ui/test/onboarding-capabilities-1262.test.cjs) · [설정](../../clients/web/ui/test/settings-capabilities-1263.test.cjs) |

### 미검증 범위

- 합성 설치와 기존 형식의 이벤트·설정 재생으로 호환성을 확인했다. 운영 설치의 실제 데이터 이관과 외부 GitHub·GitLab 연결은 격리 범위 밖이다.
- 브라우저는 모의 응답을 사용했다. 서버 검사는 임시 원장과 실제 HTTP 핸들러를 사용했다. 한 브라우저 세션에서 실제 서버와 연결한 설치부터 배포까지의 연속 흐름은 확인하지 않았다.
- #1260 별도 작업트리의 수정 및 임시 결합 결과는 해당 후보에 포함되지 않았다. 운영 배포·승인·면제는 수행하지 않았다.

## 후보 구성과 차단 근거

- [#1265](https://github.com/sayaya1090/nerv/pull/1265) UI 확장, [#1268](https://github.com/sayaya1090/nerv/pull/1268) 등록소·판정기, [#1269](https://github.com/sayaya1090/nerv/pull/1269) 온보딩, [#1270](https://github.com/sayaya1090/nerv/pull/1270) 설정, [#1271](https://github.com/sayaya1090/nerv/pull/1271) 확장 해제 회귀 수정, [#1272](https://github.com/sayaya1090/nerv/pull/1272) 설정 저장을 확인했다. #1258 구현은 #1268에 포함됐지만 릴리즈의 #1258 PR 연결은 별도 확인이 필요하다.
- Git 없는 문서 승인 기대값은 생성 → 검증 근거와 함께 검토 → 승인 → 승격, 재조회 후 리비전 유지다. 후보에는 범용 라우트가 없다. 별도 커밋 540e0bef는 후보의 조상이 아니다. 후보 코드에 선행 변경을 덧붙이지 않았다.
- 임시 HTTP 검사에서 저장소가 없는 team의 관리자 세션으로 `/api/generic-stages?zone=secure&workspace_id=team`에 아래 본문을 전송했다. 같은 주소에 `&id=doc-1`을 붙여 조회했다. 생성에서 차단되어 이후 전이 및 Git·배포 무호출은 미검증이다.

```text
{"contract_version":1,"stage_kind":"generic","id":"doc-1","action":"create","document_ref":"policy@v1"}
generic POST 404 {"error":"unknown API endpoint"}
generic GET 404 {"error":"unknown API endpoint"}
```

## 설정 API와 업무 실행

[추가 회귀 TestCapabilityMatrix1264](../../internal/adapter/web/capability_matrix_test.go)는 같은 변경안을 POST /api/capabilities/preview와 PUT /api/capabilities에 보낸다. 설정 API 11개 조합은 모두 기대와 일치했으나 실행 검사는 실패했다. GET으로 미리보기와 거부 후 revision 유지, 적용 성공 때만 revision 변경을 확인했다. 제공자는 등록소에 넣은 모의 기능이다.

| 조건 | 기대 | 실제 미리보기와 저장 |
|---|---|---|
| 소프트웨어 단계, 대상 저장소 미설정 | 거부 | repository.git missing_capability, 프로젝트 생성도 거부 |
| 신규 등록 없이 기존 저장소 접근 | 허용 | 둘 다 유효, 프로젝트 생성 성공 |
| PR 호스트 0개 | 거부 | source_host.pull_request missing_capability |
| GitHub 1개, 선택 CI 없음 | 경고 후 허용 | ci.checks missing_capability 경고, 적용 성공 |
| GitHub와 GitLab 모두 활성, 선택 없음 | 선택 요구 | provider_required, 변경 없음 |
| GitHub 해제와 GitLab 지정 동시 요청 | 교체 | 선택 CI 경고, GET에서 example.gitlab 확인 |
| 지정 GitLab 등록 해제 | 거부 | invalid_provider |
| 필수 CI 없음 | 거부 | ci.checks missing_capability 오류 |
| 필수 CI 있음 | 허용 | 진단 없이 적용 성공 |
| 사용 중인 저장소 기능 해제 | 연쇄 해제 거부 | 단계의 repository.git invalid_provider |
| 저장한 필수 CI 접근 회수 | 거부 | ci.checks missing_capability 오류 |

### 승격 시점의 접근 권한 재검사 실패

[회귀 테스트](../../internal/adapter/web/capability_matrix_test.go)에서 실제 설정 API로 필수 CI를 저장한 다음 임시 원장에 준비 완료 상태의 스테이징 릴리즈를 넣었다. 각 조건에서 워크스페이스의 접근 목록을 설정하고 저장소에서 `ci_gate=enabled`가 유지됨을 확인했다. [DeployReleaseStage](../../internal/app/delivery_deploy.go)를 호출한 뒤 ListReleases로 원장 반영 결과를 조회했다.

| 조건 | 기대 | 재조회 결과 |
|---|---|---|
| 저장소와 CI 접근 유지 | 승격 | released, 통과 |
| 저장소만 회수 | 거부 및 상태 유지 | ready_for_deploy, capability unavailable, 통과 |
| CI만 회수 | 거부 및 상태 유지 | **released, 오류 없음, 실패** |

[설정 API](../../internal/adapter/web/capability_preview.go)는 워크스페이스에 허용된 CI 자원만 판정기에 넣는다. [실행 검사](../../internal/app/capability.go)는 저장소 자원과 stages 활성 여부만 전달한다. [저장 설정 검사](../../internal/app/feature_settings.go)는 활성 상태와 버전을 확인하지만 저장한 ci_gate 옵션을 실행 판정에 전달하지 않는다. 따라서 저장 시 적용된 조건부 의존성이 승격 시 빠진다. [#1259](https://github.com/sayaya1090/nerv/issues/1259) 실행 재검사와 [#1261](https://github.com/sayaya1090/nerv/issues/1261) 저장 설정 연계에 대한 회귀다. 외부 배포 커넥터가 없는 합성 원장에서 상태 전이까지 확인했다. 운영 배포나 별도 워크플로 검사 우회 여부까지 입증한 결과는 아니다.

```text
--- PASS: TestCapabilityMatrix1264/allowed
--- PASS: TestCapabilityMatrix1264/repo-revoked
CI access removed preview/apply valid=false diagnostic=missing_capability
ci_gate=enabled state=released stages=map[stage:released] err=<nil>
--- FAIL: TestCapabilityMatrix1264/ci-revoked
POST create expected state=review revision=1, got HTTP 404 {"error":"unknown API endpoint"}
--- FAIL: TestCapabilityDocumentApproval1264
```

## 재현

저장소 루트에서 실행한다. 브라우저는 UI 테스트 의존성과 Chromium이 설치된 환경을 사용한다.

```sh
git rev-parse HEAD
git grep -l 'generic-stages\|GenericStage' 51ac27f1 -- internal
go test -count=1 ./internal/arch ./internal/adapter/config ./internal/core/capability ./internal/core/delivery
go test -race -json -count=1 ./internal/core/capability ./internal/adapter/store/jsonl ./internal/app ./internal/adapter/web -run '^Test(AlternativeProviders|InvalidRegistration|Capability.*|FeatureSettings.*|Onboarding.*|Setup.*|ProjectBackMergePolicy|CustomBackMergeAfterRestart|BackMergeRequiresCIForExactHead|ReleaseDecisions_LegacyCaseStreamDeployApproveCompatible|StageMilestoneGatingBlocksDownstreamCIUntilUpstreamReleased|DeployReleaseStageEnforcesUpstreamOrderAndSequentialPromotion|ReleaseReplanInvalidatesVerificationAcrossReplay|UpdateReleasePlan_ResetFromStagePreservesUpstream|PinnedPublicationAcrossRestart|RecoveryOnlyPlanAndReplay|PolicyStageCannotBeSubstituted|RecordStageRequiresPRAndPinnedCandidate)$'
node docs/onboarding/check-examples.cjs <clients/web/ui/shell-ui/src/main/webapp/js/24-setup-wizard-model.js
cd clients/web/ui
JAVA_TOOL_OPTIONS="-Djava.io.tmpdir=$TMPDIR" ./gradlew --offline --no-daemon --max-workers=3 assembleConsole
cd test
node --test extension-registry-and-ports.test.cjs onboarding*.test.cjs settings-capabilities-1263.test.cjs
for f in extension-registry-browser.cjs onboarding-capabilities-browser.cjs settings-capabilities-browser.cjs onboarding-v1.cjs
do
  node "$f" || exit 1
done
```

릴리즈 조회의 CI 종합 상태는 마지막 확인 시 `missing`이었다. 앞선 2회 반복과 이번 재실행에서 같은 두 테스트가 실패했다. 데이터 경쟁 보고는 없었다. Node 선택 24/24, assembleConsole 성공. 실제 설치 데이터 이관, 외부 GitHub·GitLab, 운영 배포·승인·면제는 수행하지 않았다.

## 재검증 조건

#1260 포함과 필수 CI 실행 검사 수정 후 새 후보 SHA를 고정하고 위 검사를 반복한다. TestGenericStageDocument가 실제 실행되는지 확인하고 저장소 없는 범용 단계의 재시작·승격 및 소프트웨어 단계의 저장소 누락·PR 금지·CI 회수 시 거부를 대조한다. 기존 설치에서 workspace나 프로젝트 식별자가 없는 경로까지 차단된다고 추정하지 않는다. 모의 UI와 실제 서버를 연결해 온보딩 → 설정 → 실행의 결과가 일치하는지 재확인한 뒤 별도로 판정한다.
