# 온보딩 선택 기능과 v0.10.108 설치 범위

## 외부 플러그인 개발과 인수

[현재 경계와 분리 제안](../ARCHITECTURE.md) → [공개 프로토콜](external-plugin-v1.md) → [직접 구현 또는 SDK 예제](protocol-demo.md) → [격리 실행](plugin-runtime.md) → [변경 승인](plugin-management.md) → [Release QA 인수표](plugin-acceptance.md). 실제 두 버전 교체 예는 [조직 결합도](org-coupling.md)를 따른다.

v0.10.108의 등록 규칙과 실제 조회 API는 [Capability 계약 v1](capability-v1.md)을 따른다. 내장 기능의 서버·UI 조립은 [패키지 계약 v1](package-v1.md)을 따른다. 문서 승격은 [범용 단계 API](generic-stages.md)를 사용한다.

목표는 **아무 기능도 등록하지 않은 호스트가 기동하고 워크스페이스를 관리할 수 있게 하는 것**이다. 기능 등록은 사용 가능한 선택지를 추가한다. 사용자가 선택하고 권한 있는 호스트가 검증·저장해야 리소스가 생긴다. [온보딩 API v1](../ONBOARDING_API.md)은 유지한다.

## 설치 방식 선택

| 목적 | 필요한 범위와 조건 |
|---|---|
| 기본 업무만 사용 | 선택 항목을 비워 둔다. 기존 설치의 자원과 권한은 유지된다. |
| 코드를 수정하고 PR 발행 | 접근 가능한 저장소와 쓰기 가능한 컴패니언을 지정하고 대상 저장소에 맞는 커넥터의 인증과 발행 정책을 확인한다. |
| 문서 승인 사용 | 일반 빌드의 secure 노드에서 아래 두 방식 중 하나를 선택한다. 온보딩의 stages 선택과 독립적이다. |

`nerv-web`에 추가하는 옵션은 다음과 같다. 기본값에서는 문서 패키지를 등록하지 않는다.

- `-manage-packages`는 관리자가 내장 패키지를 설치하고 워크스페이스별로 승인하는 방식이다.
- `-document-approval-workspaces=team,qa`는 호스트의 허용 목록 방식이다. 기존 사용처를 빠뜨리면 해당 공간의 범용 단계 API가 차단된다. [별도 활성화 절차](package-v1.md)를 따른다.

두 옵션을 함께 쓰면 `conflicting package installation modes`로 기동을 거부한다. 외부 플러그인 관련 링크는 후속 버전 개발 문서다.

아래의 등록 규칙과 후보 비교는 #1220 설계 당시의 기록이다.

## 구현 대조

기준은 `1e900241`의 #1202다. 서버는 `internal/adapter/web/setup_provision.go`의 `provisionPlanRequest`와 `executeProvisionPlan`, `setup_readiness.go`의 정책 검사를 사용한다. UI는 `clients/web/ui/shell-ui/src/main/webapp/js/` 아래 파일을 대조했다.

- 기준의 `24-setup-wizard-model.js`는 6개 항목에 `initialOnly`를 적용한다. #1203 후보 `c4473acb`의 `26-setup-wizard-review.js`는 합류 시 카드와 전송 필드를 제한하고 v1 저장을 검사한다.
- 별도 #1221 후보 `8b5df071`의 `24-setup-wizard-model.js`는 `resolveEffectiveOnboardingMode`, `getForkModulesForMode`, `buildOnboardingApiPayload`로 같은 범위를 표현한다. 두 후보는 각각 검토했다. 아래 재현 명령은 현재 체크아웃의 모델로 실행한다.
- 합류는 최초 설치와 추가 양쪽에서 시작할 수 있다. `startMode=join_cluster`가 원래 모드보다 우선한다. 아래는 UI 선택·직렬화 범위다. 서버의 모든 허용 필드를 나열한 표로 사용하지 않는다. 특히 서버도 합류와 stages의 동시 요청을 거부한다.

|공통 ID · 순서|최초 initial|추가 workspace|합류 join_cluster|v1 필드와 조건부 의존|끄면 생기는 차이|
|---|:---:|:---:|:---:|---|---|
|repo · 10|✓|✓|✓|repos · 저장소 ID와 경로의 접근 범위 확인|새 로컬 저장소를 연결하지 않는다|
|seats · 20|✓|✓|✓|seats · 역할·구역 검증, 지정한 저장소나 엔드포인트는 해당 범위에서 해석|새 컴패니언을 만들지 않는다|
|connector · 30|✓|✓|—|integrations · 공급자 대상·구역·인증 참조 필요|신규 외부 연동을 만들지 않는다|
|stages · 40|✓|✓|—|stages · 대상 저장소 필요. 활성 역병합, CI 자동 관문, 태그 정책에는 일치하는 CI 연결 필요|신규 배포 단계와 해당 준비 진단이 없다|
|endpoint · 50|✓|—|—|endpoints · 노드 권한과 구역 정책 적용|새 모델 접속 설정이 없다|
|vault · 60|✓|—|—|vaults · 노드 권한과 허용 경로 확인|새 문서 저장소를 연결하지 않는다|

6+4+2는 **6개의 고유 기능**을 공유한다. 내장 항목의 `depends_on`은 전부 빈 배열이다. 저장된 자원이 현재 범위에서 참조 가능한 경우도 있어 리소스 참조를 다른 카드 선택 의무로 바꾸지 않는다. 예를 들어 stages에 필요한 저장소가 없으면 구성 오류로 안내하고 repo를 몰래 생성하지 않는다. 합류의 초대 검증·페어링, 계정과 멤버십, 설치 토큰, 워크스페이스 식별은 호스트 흐름에 남는다. 선택 해제는 기존 리소스 삭제나 실행 권한 회수가 아니다.

## 책임과 연결 위치

|위치|유지할 책임|선택 기능과의 경계|
|---|---|---|
|internal/core|식별자·구역·경로 경계, 승인·증빙·상태 전이 등 순수 규칙|선택 기능 0개에서도 적용. 구현, 로더, 레지스트리, UI를 import하지 않는다|
|internal/app 및 internal/port|호스트가 사용자·대상 범위를 확정하고 작업 순서·검증·감사와 저장을 조정|필수 작업은 선택 항목과 무관하게 주입한다. 선택 흐름은 필요한 최소 동작만 요청한다|
|internal/adapter 및 cmd/nerv, cmd/nerv-web|외부 I/O 구현과 조립. 향후 진입점 공통 조립 함수에서 내장 목록을 먼저 고정하고 승인된 추가 선언을 검증|프로세스 전역 init 등록을 피하고 범위별 불변 목록을 App에 전달한다. 어댑터나 기능이 Core에 자신을 등록할 수 없다|
|UI/UX (#1203·#1221)|표시·선택·번역·단계 이동 및 내장 필드 매핑|호스트가 허용한 항목만 표시한다. 브라우저 선택은 권한 증명이 아니다|

내부 의존은 App → Port → Core, 어댑터 → Port/Core, 진입점 → 구현이다. 외부에는 호스트가 인증한 범위의 제한된 입력·결과만 제공한다. 예를 들어 저장소 이름 표시를 허용하더라도 호스트가 내부 ID로 조회한 표시명만 반환한다.

- #1216 · `WorkdirFS`로 실제 경로를 확인하고 실행 직전에도 이탈을 막는다. 신뢰한 평가 시각을 전달해 미래 증빙 거부를 유지한다. 기능이 파일 경로나 시각을 결정하지 않는다.
- #1217 · `CellProvider`, `RepoCellProvider`와 `RepositoryPorts`의 용도별 조회·동기화를 내부에서 재사용한다. 대상 ref·SHA·체크포인트 검사는 항상 수행한다. 범용 Git 명령을 주지 않는다.
- #1218 후보 `7ab55b02` · 세션 탐색은 `SessionCatalog`, 이관은 지원 시에만 `SessionImporter`를 쓴다. 원본 보존과 저장소·구역 검사를 호스트가 책임진다. DB 위치·SQL·세션 원문을 외부로 넘기지 않는다.
- #1219 · `internal/arch`의 import·효과 검사 유지. 예컨대 `internal/core/features/contracts`는 순수 계약 예시이고 `internal/core/features/example`은 금지된다. 실제 구현은 Core 밖에 둔다. 이 예시 경로에 새 패키지를 만들 필요는 없다.

## 선언 v1

[공통 JSON](examples.json)은 내장 repo와 예시 example.notifications 두 건이다. 표시용 알림 예시는 메시지를 전송하지 않는다. 내장 여부와 API 키는 호스트가 신뢰한 출처와 고정 매핑으로만 결정한다.

UI/UX와 공유한 #1221 직렬화 예시는 `depends_on: []`인 독립 항목이다. 공통 JSON은 같은 테스트의 단계 이동 시나리오에 맞춰 `depends_on: ["repo"]`를 사용한다. [예시 검사](check-examples.cjs)는 두 변형을 각각 검사한다. 한 목록에 같은 ID를 두 번 등록하지 않는다.

### UI/UX 검토 결과

#1221 후보에서 내장 순서·모드, repo에 의존하는 예시, v1 비전송 규칙이 일치했다. 공통 선언은 `step_id`, `later_path`, `i18n.*_key`처럼 snake_case를 정본으로 사용한다. #1203의 `laterPath`, `titleKey`, `summaryKey`, `onKey`, `offKey`는 UI 내부 호환 별칭으로만 읽으며 정본 값이 우선한다.

- `group` 생략 또는 내장 세 그룹 이외의 값은 `extensions`로 분류한다.
- 번역 키와 호환 별칭을 생략하면 `setup.ext.<id>.{title,summary,whenOn,whenOff}`와 `setup.wizard.step.<id>`를 사용한다. what·define·workflow는 각각 summary·on·off 키를 재사용한다. 이 규칙은 번역 키를 결정하며 번역 리소스의 존재를 보장하지 않는다.
- 요청 권한 중 하나라도 UI의 `grantedPermissions`에 없으면 `missing_permission`으로 제외한다. 권한 목록이 없을 때도 같다. 서버가 검증한 허용 목록을 세션 응답과 카탈로그 응답 중 어디에 실을지는 미정이다. 현재 v1에 필드를 추가하지 않는다.

|필드|초안 규칙|
|---|---|
|contract_version, id|정수 1을 명시한다. API의 onboarding_version과 별도로 관리한다. 내장 6개 ID는 예약하고 사용자 ID는 소유자 이름공간을 포함한 소문자 점 구분 이름으로 고정한다. 번역·순서 변경으로 ID를 바꾸거나 폐기 ID를 다른 소유자에게 재할당하지 않는다|
|modes, order, group|지원 모드의 비어 있지 않은 부분집합. 정수 오름차순, 동점은 호스트의 고정 선언 순서. UI 그룹은 core_exec, automation, node_ext, extensions|
|depends_on|필수 ID 배열. 모드·권한 필터 후 의존 항목이 남아야 한다. 의존 순으로 활성화하고 역순으로 중지한다. 선택을 해제하면 종속 단계도 해제한다|
|permissions|요청 권한 목록. 빈 배열은 추가 권한 0개다. 내장 저장도 기존 인증을 거친다|
|config_schema|객체 형식의 설정 스키마. 예시의 type=object는 형태만 나타낸다. 내장 검사는 기존 서버 DTO가 담당한다. 외부 설정은 명시적으로 허용한 속성만 받아 기능별로 격리하고 코드·원격 참조·비밀 원문을 금지한다|
|i18n|title_key, summary_key, on_key, off_key, short_key, what_key, define_key, workflow_key를 KO/EN에서 해석한다. titleKey 등은 UI 호환용이다. 키 누락 시 안전한 텍스트 또는 ID로 대체한다|
|step_id, later_path, extension_points|단계 ID는 안정적이고 중복될 수 없다. 경로는 호스트가 허용한 콘솔 내부 경로만 허용한다. 확장 지점별로 아래 범위를 적용한다|

현재 예시에서 지원하는 지점은 `onboarding`뿐이다. 선택 단계와 최종 검토 사이에 선언된 입력 단계를 넣는다. 후속 후보 `menu`는 허용된 내부 경로의 탐색 항목, `settings`는 범위별 설정 폼, `dashboard`는 읽기 전용 요약 카드다. 지원하지 않는 지점은 렌더링하지 않고 사용 가능한 지점이 없으면 제외한다. 임의 스크립트·HTML·외부 URL을 실행하지 않는다.

## 등록과 실패 처리

1. 호스트가 출처와 소유자, 계약 버전, 스키마를 확인한다. 내장 ID를 선점해 외부 선언의 사칭을 막는다. 중복 ID나 단계 ID는 새 선언을 거부하고 기존 등록을 유지한다. 지원하지 않는 버전으로 자동 변환하지 않는다.
2. 모드와 권한으로 후보를 좁힌 뒤 의존 그래프를 검사한다. 누락·자기 참조·순환에 속한 항목과 그에 의존하는 항목을 제외한다. 독립 기능과 필수 단계는 유지한다. 선택한 기능에 문제가 생기면 해당 항목과 원인을 표시하고 사용자 재확인 전에는 저장하지 않는다.
3. 권한은 기본 거부다. 서버가 세션에서 확정한 사용자·노드·구역·워크스페이스와 리소스의 교집합에서 운영자가 승인한 요청만 허용한다. 매 호출과 저장 시 재검증한다. 노드 설정은 별도 관리자 권한이 필요하다. secure와 open 사이의 데이터·캐시·권한 공유를 금지한다. 필수 승인, 보호 경로, 독립 QA, 러너 허용 목록을 우회할 권한은 없다.
4. 설정은 노드·구역·워크스페이스·소유자·기능 ID·버전으로 분리한다. 비밀은 호스트가 보관하고 범위가 제한된 참조만 처리한다. 원문을 UI 선언·로그·오류·예시에 싣지 않는다. 감사에는 범위·기능·결정·실패 코드만 남긴다. 검증 실패·시간 초과 시 새 등록이나 설정을 부분 반영하지 않고 직전 정상본을 유지한다. 외부 실행이 이미 일어났다면 자동 재실행하지 않고 결과를 확인한다.
5. 미등록·비활성·권한 회수는 즉시 새 호출과 전송을 차단하고 종속 항목과 화면을 회수한다. 처리 중 요청도 저장 직전에 등록 세대를 확인한다. 기존 설정과 릴리즈 스냅샷은 보존한다. 재등록 시 같은 소유자·범위·버전을 확인하고 재승인 후 복원한다. 비호환 설정은 격리하고 명시적 이관이나 삭제 전까지 유지한다.

## 기존 API와의 접점

설치 토큰을 사용하는 `POST /api/setup/apply`와 노드 관리자의 `POST /api/workspaces/provision`만 사용한다. 빈 선택의 최소 검사 요청은 아래와 같다.

```json
{"onboarding_version":1,"dry_run":true,"workspace":{"workspace_id":"team","name":"Team"}}
```

응답의 핵심 필드는 `{"onboarding_version":1,"valid":true,"readiness":"not_applicable","stage_results":[]}`다. 같은 초안을 `dry_run:false`로 저장할 때 권한과 구성을 다시 검사한다. `valid:false`는 저장 차단이다. 외부 준비 상태 `blocked`나 `unknown`만으로 구성이 무효가 되지는 않는다. 구 서버가 버전을 돌려주지 않으면 신규 정책 저장을 막고 기존 호환 흐름만 허용한다.

선택된 내장 ID에만 표의 키를 매핑한다. 카탈로그, 사용자 정의 ID·설정, 임의 명령, `verification_runners`는 두 API 모두 전송하지 않는다. 예시의 repo와 example.notifications를 함께 선택해도 위 요청에는 `"repos":[{"id":"catalog","path":"/srv/catalog"}]`만 추가한다. 이후 별도 승인된 계약이 생기기 전에는 사용자 정의 설정을 서버에 저장했다고 표시하지 않는다.

합류에서는 `stages`를 항상 생략한다. 그 외 모드에서는 각 단계의 `verification_runners`를 제거하고 `pr_usage=forbidden`이면 `back_merge_mode=disabled`로 고정한다. #1221 모델 헬퍼가 누락된 정책에 기본값을 채우는 동작은 API 계약에 포함하지 않는다. #1202의 명시적 정책 선택과 서버 검증을 유지하고 통합 시 선택 누락을 직렬화 전에 차단하는지 확인한다.

## 검증 기록과 후속 결정

|시나리오|관측 결과|
|---|---|
|빈 목록과 선택 0개|#1221 모델에서 workspace → modules → review 유지. `TestOnboardingWithoutOptionalFeatures`에서 임시 서버 기동, 설치·추가 각각 검사와 저장, 설정 재조회로 두 워크스페이스와 선택 자원 0건 확인|
|repo 등록·해제|빈 목록에 repo를 추가하면 repos만 전송한다. 제거하면 기본 요청으로 돌아간다|
|example.notifications 등록·해제|repo 다음에 노출되고 합류에서는 제외된다. repo 선택 해제 시 종속 선택도 해제된다. repo 제거 시 종속 항목은 숨겨지고 예시만 제거하면 repo는 유지된다. 재등록 후에도 요청은 repo 단독과 같다|
|잘못된 선언과 구 서버|#1221의 `onboarding-declarative-registry.test.cjs` 5건 통과. 중복·버전·누락·순환·권한 부족·미지원 지점 및 구 서버 정책 저장 차단 포함|

저장소 루트에서 다음과 같이 재현한다. 모델은 검토한 UI 후보의 신뢰된 소스만 사용한다. 카탈로그 교체로 등록·해제를 모의했으며 실제 플러그인을 실행하지 않았다.

```sh
go test -count=1 ./internal/adapter/web -run 'Test(Onboarding|Setup|WorkspaceProvision|StageRunnersScope)'
go test ./internal/arch
node docs/onboarding/check-examples.cjs < clients/web/ui/shell-ui/src/main/webapp/js/24-setup-wizard-model.js
```

v0.10.108에서 관리 화면으로 설치하는 대상은 신뢰된 내장 패키지다. 외부 코드용 SDK·격리 실행·서명 검증과 설치 화면은 #1311~#1316의 후속 범위다.
