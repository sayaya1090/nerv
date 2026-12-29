# Capability 계약 v1 · #1258

## 사용 범위

`cmd/nerv-web`이 `internal/adapter/features.Builtins`를 호출해 검증한 선언을 웹 서버에 전달한다. `internal/core/capability`는 선언·등록·목록 필터와 순수 의존성 판정을 담당한다. 구현체를 로드하거나 리소스를 생성하지 않는다. 등록소를 주입하지 않은 호스트도 빈 목록으로 기동하고 기존 업무를 처리한다. 런타임 등록 권한은 호스트에만 있다.

|GET 경로|인증 및 의미|
|---|---|
|`/api/setup/capabilities?mode=initial`|초기 설치 중 기존 설치 토큰 또는 노드 관리자. secure 전용|
|`/api/setup/capabilities?mode=workspace`|설치 이후 노드 관리자의 새 워크스페이스 구성|
|`/api/setup/capabilities?mode=join_cluster`|양쪽 합류 흐름. 원래 진입점의 인증 유지|
|`/api/capabilities?zone=secure&workspace_id=team&mode=workspace`|기존 워크스페이스. 기존 구역·멤버십·viewer 이상 정책. 콘솔의 X-Nerv-Workspace 선택자와 일치해야 한다|

모드는 생략하면 호스트가 진입점에 맞게 결정한다. 설치용 조회는 워크스페이스 헤더를 보내지 않는다. 카탈로그는 no-store다. 응답의 `contract_version`은 1이다. `revision`은 범위와 필터를 적용한 카탈로그 내용의 불투명한 식별자다. 권한이나 설정 쓰기용 잠금으로 사용하지 않는다. 권한 변경·구역 전환 시 재조회한다.

|기능 ID|순서|제공 능력|모드|연결된 UI 확장 ID|
|---|---:|---|---|---|
|repo|10|repository.git|최초·추가·합류|없음|
|seats|20|companion.manage|최초·추가·합류|seats|
|connector|30|connector.configure|최초·추가|없음|
|stages|40|stage.manage|최초·추가|releases|
|endpoint|50|endpoint.configure|최초|없음|
|vault|60|vault.manage|최초|없음|

`ui_extension_ids`는 #1252와의 명시적인 연결이다. 빈 배열은 연결된 전용 확장이 없다는 뜻이다. 공용 설정 메뉴 전체를 숨기거나 등록소에 없는 서버 메뉴를 삭제하지 않는다. 온보딩에서 선택하지 않아도 이미 구성된 리소스는 보존한다.

UI/UX 협의 `CASE-peer-9d6dd14ce05b68396bfcb18fad9c4050`에서 #1221·#1252와 공용 응답 형식의 호환성을 확인했다.

- extension_points는 onboarding, route, menu, dashboard_widget, settings만 허용한다. 온보딩은 onboarding이 있는 항목만 사용한다. 같은 UI ID의 필수 소유 기능이 여럿이면 모두 enabled일 때만 신규 활성화한다. 미판정 상태에서 기존 메뉴를 임의로 해제하지 않는다.
- configurable은 선택 가능한 유형을 나타내며 변경 권한은 별도로 검사한다. desired_state(enabled 또는 disabled)는 기존 설정이나 명시적 선택이 있을 때만 제공한다. reasons와 diagnostics에는 code와 안전한 대체 텍스트 message, 선택적인 message_key, severity, action_path를 사용한다. feature_id가 진단 대상이며 action_path는 호스트가 허용한 내부 경로만 사용한다. 미지원 경로는 무시한다.
- 조건은 호스트가 정규화한 옵션 키의 문자열 동등 비교다. 예를 들어 `{"field":"stage_kind","equals":"software","requires":[{"capability":"repository.git","version":"^1.0.0"}]}`다. 클라이언트가 임의 표현식을 실행하지 않는다.
- #1261 저장에서는 expected_revision을 대조하고 충돌 시 409를 반환하는 계약을 사용한다. 저장 성공 후 #1263은 카탈로그를 재조회한다. #1261에서 커밋이 성공하면 해당 범위의 인가된 구독자에게만 `capability.updated`를 발행한다. [updated 예시](capability-v1.json)의 zone·workspace_id와 새 revision으로 캐시를 무효화하고 현재 세션으로 재조회한다. 미리보기·실패·409에서는 발행하지 않는다. 알림 자체로 권한을 부여하지 않는다. 저장과 알림은 [기능 설정 저장 v1](feature-settings.md)을 따른다.

## 선언과 검증

- `id`와 `step_id`는 각각 유일하다. 중복은 기존 선언을 보존하고 거부한다. 순서는 order 오름차순, 동률은 등록 순이다. 모드, 권한, 의존 ID, 확장 지점은 각 배열 안에서 중복될 수 없다. 내장 ID는 호스트가 먼저 등록한다.
- `version`과 `provides[].version`은 숫자 세 자리의 안정 버전(예: 1.0.0)이다. 각 조건의 version은 정확한 버전 또는 ^ 범위만 허용한다. ^1.2.3은 1.2.3 이상 2.0.0 미만, ^0.2.3은 0.2.3 이상 0.3.0 미만, ^0.0.3은 해당 버전만 뜻한다. 사전 배포·빌드 접미사와 *는 지원하지 않는다. 등록 시 문법을 검증하고 호환성 해석은 #1259가 담당한다.
- `depends_on`은 #1221의 기능 ID 필수 배열로 유지한다. `requires`는 능력 단위의 필수 조건으로 함께 충족해야 한다. `optional` 누락은 기본 기능을 막지 않는다. `conflicts`는 동시에 활성화할 수 없는 능력이다. `conditional_requires`는 field와 equals가 일치할 때만 requires를 추가한다. 예를 들어 stages의 stage_kind=software는 repository.git을 요구한다. PR 사용 허용과 자동화 활성화는 별개다. #1202의 기존 배포는 대상 저장소가 항상 필요하다.
- `config_schema`는 현재 {"type":"object"}만 지원하며 형식 표시에 쓴다. 설정 검증은 기존 서버 DTO를 따른다. `i18n`은 #1221의 snake_case 키 8개를 사용한다. `later_path`는 내장 경로만 허용한다.
- `permissions` 전체를 충족한 항목만 노출한다. 호스트가 별도로 승인하기 전까지 추가 권한은 0개다. 요청자가 전달한 권한 목록은 거부한다. 빈 권한이 저장·실행 권한을 부여하지 않는다.

### PR 기능과 대체 제공자 예시

[등록 가능한 전체 예시](capability-providers-v1.json)는 내장 6개와 별도로 사용하는 테스트 데이터다. GitHub와 GitLab 모의 제공자는 각각 같은 source_host.pull_request@1.0.0을 제공한다. 제공자가 등록돼 있어도 해당 범위에 사용 가능한 연결이 있어야 한다. 아래 발췌에서 기존 `depends_on`은 repo 기능을 요구하고 `requires`는 실제 사용할 능력을 지정한다. 두 조건을 독립적으로 유지한다.

```json
{
  "id":"example.pr",
  "depends_on":["repo"],
  "provides":[{"capability":"pull_request.manage","version":"1.0.0"}],
  "requires":[{"capability":"repository.git","version":"^1.0.0"},{"capability":"source_host.pull_request","version":"^1.0.0"}],
  "optional":[{"capability":"ci.checks","version":"^1.0.0"}],
  "permissions":["repository.read","pull_request.write"]
}
```

## 공용 응답과 호환

[계약 테스트용 JSON](capability-v1.json)은 repo 중심으로 축소한 예시다. catalog는 현재 GET 형식이다. `effective_state: unknown`과 `reasons: [{"code":"not_evaluated","message":"Activation has not been evaluated."}]`는 활성 여부를 판정하지 않았다는 뜻이다. 상태가 unknown이거나 알 수 없는 코드이면 신규 실행을 허용하지 않는다. 기존 설치의 화면 설정을 일괄 변경하지 않는다.

preview·blocked는 [#1259 읽기 전용 미리보기](dependency-resolution.md)의 응답 예시다. save는 #1261 저장 계약 예시다. 가능한 상태는 unknown, enabled, disabled, blocked다. 미리보기는 valid가 true여도 applied=false다. 저장은 재검증과 커밋 후에만 applied=true와 새 revision을 반환한다. diagnostics는 code와 선택적인 feature_id, capability, path를 담는다. missing_capability는 필요한 제공 능력 누락이다. 변경 충돌은 409로 재조회하고 자동 재시도하지 않는다.

등록 오류는 invalid_descriptor, duplicate_id, unsupported_contract다. 조회에서 지원하지 않는 contract_version은 400 unsupported_contract, 모드·범위 불일치는 400 scope_mismatch, 잘못된 쿼리는 400이다. 인증·인가 오류는 기존 401/403 및 범위를 숨기는 404를 유지한다. 오류의 error 문자열은 기존 형식을 유지한다.

구 서버가 404를 반환하거나 contract_version=1을 확인할 수 없으면 확장 저장을 중지한다. 기존 온보딩만 사용한다. 인증 오류를 구 버전으로 간주하지 않는다. 기존 setup/apply와 workspaces/provision의 onboarding_version=1 요청에는 이 메타데이터나 모의 기능을 보내지 않는다.

## 계약 회귀 검사

| 검사 | 보장 범위 |
|---|---|
| [TestInvalidRegistration, TestAlternativeProviders](../../internal/core/capability/registry_test.go) | 잘못된 필드·버전 거부, ID와 단계 ID 중복 시 원본 유지, 부분 권한 필터, 스냅샷 격리 |
| [TestCapabilityBuiltinLifecycle, TestCapabilityProviderExamples](../../internal/adapter/features/builtin_test.go) | 세 모드별 ID·순서, 전체 해제 후 재등록, 공통 JSON의 두 제공자와 PR 등록·해제 |
| [TestCapabilityCatalog, TestCapabilityWireExamples, TestCapabilityEmptyHost](../../internal/adapter/web/capabilities_test.go) | 실제 GET의 인증·범위·버전 오류, 권한 없는 항목과 revision 격리, 응답 예제 왕복, 미주입 호스트의 케이스 생성·재조회 |
| [TestHexagonalLayering](../../internal/arch/arch_test.go) | Core와 App의 어댑터 의존 차단, 내부 패키지에서 내장 제공자 직접 조립 차단 |
| [check-examples.cjs](check-examples.cjs) | UI가 공통 JSON을 읽고 최초 설치·추가의 미리보기와 저장에서 기존 v1 요청을 유지하는지 대조 |

저장소 루트에서 실행한다.

```sh
go test -race -count=1 -v ./internal/core/capability ./internal/adapter/features ./internal/adapter/web -run 'Test(AlternativeProviders|InvalidRegistration|Capability.*|OnboardingV1|OnboardingWithoutOptionalFeatures)$'
go test -count=1 ./internal/arch
node docs/onboarding/check-examples.cjs <clients/web/ui/shell-ui/src/main/webapp/js/24-setup-wizard-model.js
```
