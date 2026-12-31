# 내장 패키지 계약 v1 · #1286

v0.10.108 이후의 외부 코드 선언·서명·격리 정책은 [사용자 플러그인 계약 v1](external-plugin-v1.md)을 따른다.

## 예제 · team에서만 문서 승인하기

일반 빌드에 `-manage-packages`를 사용한 경우다. v0.10.108의 관리 대상은 `document-approval` 1.0.0이다. 노드가 설치를 소유하고 실행·설정·데이터는 워크스페이스별로 분리된다.

1. secure 노드 관리자가 **설정 → 핵심 정책 → 플러그인 관리**에서 노드 범위와 ID를 확인한다. 금지 상태면 **허용**, 미설치 상태면 **설치**한다.
2. team 관리자가 team 범위에서 **승인 및 활성화**한다. qa에는 권한이 생기지 않는다. open이나 열람 전용 세션에서는 관리할 수 없다.
3. team의 **문서 승인** 화면에서 문서 ID `browser`, 문서 참조 `minutes@v2`로 **문서 등록**한다. 검토 근거 `review-9`를 입력해 **검토 완료**로 전환한다. **승인** 후 **승격**하면 **승격 완료**가 된다. 이 작업은 문서 상태만 변경한다. [API 예제](generic-stages.md)는 매 전이 직후 새 revision을 사용한다.
4. **권한 회수** 시 영향을 확인하고 **변경 확정**한다. 메뉴·번들·읽기·명령 접근이 차단된다. **전역 금지**는 모든 공간의 승인을 취소한다. 다시 **허용**한 뒤에도 team에서 별도로 재승인해야 한다. 같은 저장소에서 재인가 후 문서와 검토 근거가 남았는지 확인한다.

최종 태그의 Chrome 회귀 화면은 최소 셸과 실제 API·임시 원장을 사용했다. [한국어 승격 결과 · 1280px](v0.10.108/promoted.png)와 [재인가 후 영어 결과 · 390px](v0.10.108/restored.png)에서 같은 문서의 상태와 근거를 비교할 수 있다.

## 경계와 조립

[호스트 조립 진입점과 잔여 참조 이전 순서](host-assembly.md)에서 #1307의 소유 경계와 회귀 검사를 확인할 수 있다.

필수 기동 경로는 인증, 구역·워크스페이스 판정, 기본 업무의 생성·배정·조회, 원장 복구와 공통 셸이다. 이 경로는 선택 패키지가 0개여도 동작해야 한다. 선택 기능은 자기 업무 정책, API 구현, 화면, 번역, 설정과 데이터 이관을 소유한다. v0.10.108의 #1309는 repo·connector·releases·stages 화면을 분리했다. 네 기능 모두를 관리 화면에서 설치할 수 있다는 의미는 아니다.

- Core는 [Capability v1](capability-v1.md)의 선언 검증과 의존성 판정을 제공한다. App은 범위별 자원과 설정을 조합한다. Core와 셸에는 개별 패키지를 import하거나 ID로 분기하는 코드를 추가하지 않는다.
- 내장 기능은 [port.BuiltinPackage](../../internal/port/packages.go)를 반환한다. 실행 파일의 조립부에서 서비스와 웹 호스트에 같은 Capability 등록소를 주입하고 웹 Config.Packages로 선언 목록을 전달한다. 기존 설치의 기본 목록은 비어 있다. 기존 6/4/2 카탈로그를 자동 변환하지 않는다.
- 신뢰된 빌드 산출물만 연결한다. 외부 URL, 임의 파일, SDK, 런타임 코드 설치 및 임의 SQL 실행은 계약에 없다. Go 콜백은 동일 프로세스에서 실행되므로 격리된 외부 코드 실행 환경으로 사용할 수 없다.

[실행 가능한 예제](../../internal/adapter/web/packages_test.go)의 examplePackage와 TestPackageLifecycle이 단일 선언, 서버 조립, 승인, 활성화, 호출, 해제와 재등록을 보여 준다.

## 선언과 UI 조회

Feature가 ID, 버전, 의존성, 권한, 설정 스키마, 확장 지점, ui_extension_ids와 i18n 키의 정본이다. 버전은 BundleVersion과 정확히 같아야 한다. 서버 진입점 Read는 인증된 범위로 JSON을 조회한다. v1의 권한은 workspace.read 또는 case.read이며 하나 이상 필요하다. UI 확장 ID는 pkg.<기능 ID>.<이름>, 라우트는 /plugins/<소문자 슬러그>를 사용한다. API와 번들 경로는 호스트가 ID에서 생성한다.

GET /api/capabilities?zone=secure&workspace_id=team 응답에서 승인된 패키지의 features[]에만 다음 package 필드가 추가된다.

```json
{
  "package": {
    "fallback_title": "audit",
    "api_path": "/api/packages/audit/read",
    "bundle_path": "/api/packages/audit/bundle.js",
    "route": "/plugins/audit",
    "scopes": {
      "installation": "node",
      "execution": "workspace",
      "settings": "workspace",
      "data": "workspace"
    },
    "data_version": 1
  }
}
```

위 예제는 노드에 설치하고 워크스페이스별로 실행한다. 관리형 패키지의 범위 조합과 인가 절차는 아래 #1292 계약을 따른다. 다음 SetFeatureApproval 절차는 기존 비관리형 패키지에 적용한다.

경로에는 배포 접두사가 없다. 하위 경로 배포 시 UI는 BASE를 한 번만 붙인다. 번들 모듈의 activate(registry, feature)는 선언된 확장 ID로 registerPlugin을 호출하고 해제 함수를 반환한다. 셸은 범위 변경·비활성화 시 이 함수를 호출해 unregisterPlugin과 리스너·DOM 정리를 수행한다. 번역 키가 없으면 fallback_title을 텍스트로 표시한다. 선언에서 생략하면 기능 ID가 기본값이다. 권한에 따라 달라지는 리소스에는 ETag 재사용 대신 매번 인가를 적용한다.

1. secure 워크스페이스 관리자의 권한과 호스트 SetFeatureApproval의 해당 등록 세대 승인을 모두 요구한다. 승인된 기능만 카탈로그에 표시한다. 활성화는 기존 [설정 계약](feature-settings.md)의 미리보기와 revision 기반 저장을 따른다.
2. UI는 저장 후 카탈로그에서 effective_state가 enabled일 때만 로드한다. 두 GET 경로에 같은 ?zone=secure&workspace_id=team을 붙여 인증과 함께 요청한다. 서버는 저장 상태, 권한, 의존성, 등록 세대를 확인한다. 번들과 응답은 no-store이며 조회 도중 변경된 결과는 폐기한다.
3. capability.updated는 재조회 신호다. revision이 빈 문자열이어도 다시 읽는다. 해제·권한 회수·403·범위 변경 시 셸은 기존 화면과 이벤트 구독을 정리한다. 이미 로드된 UI 정리는 #1288의 책임이다. 구 서버에서 package 필드가 없으면 기존 동작을 유지한다. #1202 설치·프로비저닝 요청에는 패키지 필드를 넣지 않는다.

### #1288 브라우저 연동

- 동일 출처의 인증 쿠키 세션에서 번들 URL에 `&v=<카탈로그 revision>`을 붙인다. HTTP no-store만으로는 이미 가져온 모듈을 브라우저가 같은 URL에서 재사용하는 일을 막을 수 없다. v는 선택 필드이며 data_version은 데이터 이관 버전이므로 캐시 키로 사용하지 않는다. 오래된 v는 409로 거부한다. 재조회 후 활성 상태를 다시 확인한다.
- 번들 응답은 `text/javascript`, `nosniff`를 사용한다. 일반 모듈 가져오기는 X-Nerv-Token을 전달할 수 없다. 토큰 전용 관리자는 인증 헤더로 같은 쿼리의 GET `/api/packages/{id}/module-session`을 호출한다. 서버는 해당 번들 경로와 쿼리에만 유효한 15초 HttpOnly·SameSite=Strict 쿠키를 발급한다. 읽기·쓰기 API에는 이 쿠키를 사용할 수 없다. URL 토큰 전달, 동적 문자열 실행, CSP 완화는 금지한다. 401이면 인증 상태를 확인하고 403·404이면 등록을 중단한다.
- 현재 셸은 00-core-api-cache.js에서 isRelevant와 별개로 RxJS의 capability.updated를 구독해 설정 카탈로그를 갱신한다. 이 경로에 패키지 정리를 연결하고 RxJS가 없는 경로와 재연결 후에도 재조회한다. 구역·워크스페이스 전환 전에 이전 등록을 해제하고 늦게 도착한 이전 범위 응답은 버린다.

## 문서 승인 패키지 v1 · #1289

[document-approval 1.0.0](../../internal/adapter/documentapproval/package.go)은 #1260 전이와 JSONL 원장을 그대로 사용한다. 등록 선언에 묶인 [한·영 화면](../../internal/adapter/documentapproval/bundle.mjs)은 `/plugins/document-approval`에서 동작한다. 인증이 필요한 ES 모듈은 정적 스크립트 로더를 거치지 않고 셸이 승인된 카탈로그 버전으로 가져온다. `activate(registry, feature, host)`의 host는 workspaceID, lang, 선언된 api_path 조회와 command_path POST 전용 request를 제공한다.

- 기본 설치는 기존 범용 API의 viewer 조회와 admin 쓰기를 유지한다. 예를 들어 호스트 옵션 `-document-approval-workspaces=team`을 지정하면 노드의 범용 단계 API가 패키지 관리로 바뀐다. 이때 허용 목록 밖의 워크스페이스는 차단되므로 사용 중인 모든 대상 ID를 명시한다. 이 옵션은 기동 시 해당 범위에 workspace.read와 stage.write를 승인한다. 최초 활성화에는 secure 관리자의 별도 설정 저장이 필요하다.
- GET `/api/capabilities?zone=secure&workspace_id=team`의 revision을 사용해 같은 주소에 PUT `{"contract_version":1,"expected_revision":"<revision>","changes":{"document-approval":{"enabled":true}}}`을 전송한다. #1202 요청은 변경하지 않는다.
- 문서는 `/api/generic-stages`에서 생성하고 매 전이 후 패키지 read로 재조회한다. 검토 근거와 expected_revision이 필요하다. 승격은 문서 상태만 갱신한다. 패키지가 명령 경로를 소유하면 호스트가 현재 워크스페이스 관리자 권한과 등록 세대별 승인을 검사한다. 이 경로는 stages 기능이 없어도 동작하며 기존 API와 같은 전이 검증과 원장 동시성 검사를 거친다.
- 해제 후 같은 서버에서 기존 경로로 우회할 수 없다. 설정 저장 시 command_path를 함께 기록해 재기동 후 패키지가 빠진 경우에도 해당 워크스페이스의 기존 경로를 차단한다. 재등록은 승인 세대를 갱신하므로 호스트가 다시 승인해야 보존된 문서를 읽을 수 있다.

[API 회귀](../../internal/adapter/web/document_package_test.go)는 임시 JSONL과 모의 Git·배포 포트를 쓴다. [브라우저 회귀](../../clients/web/ui/test/document-package.cjs)는 실제 API와 등록소·로더에 최소 HTML 셸을 붙인다. clients/web/ui/test의 Playwright와 Chrome이 설치된 환경에서 다음 명령으로 실행한다.

```sh
NERV_DOCUMENT_BROWSER=1 NERV_CHROME_CHANNEL=chrome go test ./internal/adapter/web -run '^TestDocumentPackage$' -count=1 -v
```

## 실패와 보존

RegisterPackages는 묶음 전체의 ID·단계 ID·확장 ID·경로·버전·진입점을 검증한 후 등록한다. 오류 시 기존 등록과 승인에는 변화가 없다. UnregisterPackage는 해당 세대만 제거하며 호스트 승인을 폐기한다. 등록소 직접 조작 대신 이 두 메서드를 사용한다.

설정과 데이터 이관 소유자는 Feature.ID다. 호스트는 노드·구역·워크스페이스·기능별 설정과 제공자 프로필을 보존하며 처음 설정을 저장할 때 DataVersion을 함께 기록한다. 기능 버전이나 데이터 버전 불일치 시 migration_required로 차단한다. 이관은 소유 패키지에서 사본 검증 후 원자적으로 교체해야 하며 호스트는 자동 변환·삭제하지 않는다. 이관 전에는 이전 버전 재등록과 재승인으로 복구할 수 있다.

```sh
go test ./internal/core/capability ./internal/adapter/web -run 'Test(Package|Capability|FeatureSettings|OnboardingV1|OnboardingWithoutOptionalFeatures)' -count=1
node docs/onboarding/check-package.mjs
node docs/onboarding/check-examples.cjs <clients/web/ui/shell-ui/src/main/webapp/js/24-setup-wizard-model.js
```

## 전역·워크스페이스 관리 v1 · #1292

호스트가 `Managed=true`로 선언한 내장 패키지만 관리한다. 기본값은 기존 동작을 유지한다. 문서 승인 예제는 `-manage-packages`로 선택하며 `-document-approval-workspaces`와 동시에 지정할 수 없다. 관리형으로 전환하면 기존 문서는 보존되고 모든 워크스페이스에서 새 승인이 필요하다.

| 설치 | 실행 | 설정 | 데이터 | 관리 |
|---|---|---|---|---|
| node | node | node | node | 노드 관리자 단일 인스턴스 |
| workspace | workspace | workspace | workspace | 노드 허용 후 각 관리자가 개별 설치·업데이트·제거 및 활성화 |
| node | workspace | workspace | workspace | 노드 관리자 공통 설치 후 각 관리자가 별도 활성화 |

다른 조합은 거부한다. 동일 ID는 한 선언만 소유하며 같은 워크스페이스 전용 선언의 설치 버전과 승인만 영역별로 따로 기록한다. 기존 소유 범위·제공자·명령 경로 교체와 비관리형 재등록을 차단한다. 업데이트는 호스트에 포함된 버전으로만 가능하다. 다른 버전을 선택한 영역은 해당 코드가 없으면 update_required로 차단한다. 데이터 버전이 바뀌면 migration_required로 중단하며 자동 삭제나 이관을 수행하지 않는다.

### 관리 API

노드 관리자는 `/api/package-management?zone=secure`, 워크스페이스 관리자는 같은 주소에 `&workspace_id=team`을 추가한다. open은 거부한다. GET은 contract_version 1, revision, packages를 반환한다. 각 행의 scopes, manager, installed_version, installed, active, reason, actions로 설치 위치와 현재 관리 주체, 가능한 조작을 판별한다. 노드의 allow와 deny가 최우선이다. install은 데이터 권한을 주지 않는다. enable은 해당 실행 범위에서 명시적으로 승인하며 disable은 이를 회수한다.

POST로 전역 제거 영향을 먼저 조회한다.

```json
{"id":"document-approval","action":"remove","expected_revision":"<GET revision>","preview":true}
```

미리보기는 revision을 변경하지 않는다. impact는 workspace_id와 선택 항목 workspace_name, 카탈로그 기능 ID로 구성한 features 배열을 포함한다. 이름이 있어도 ID를 함께 표시한다. 의존 기능이 남으면 valid=false, blocked=true, reason_code=dependent_features로 반환한다. 필요한 기능을 관리자가 직접 해제한 후 다시 조회한다. update와 remove는 같은 요청에 preview=false와 응답의 confirmation을 넣어 확정한다. 서버에서 영향을 다시 계산하며 불일치하면 409로 거부한다. 권한 밖의 대상은 403으로 거부한다. UI는 401·403에서 기존 조작을 지우고 재인증·권한 확인을 안내한다. 404는 미지원으로 처리해 관리 영역을 숨긴다. 변경 중 409가 발생하면 확인 화면을 닫고 목록만 다시 읽는다. 이전 변경을 자동으로 재전송하지 않는다. deny는 즉시 모든 승인을 폐기하며 다시 allow해도 승인되지 않는다.

정책은 노드의 secure 전용 설정에 원자적으로 저장한다. 실행 시 [PackageNamespace](../../internal/port/package_namespace.go)는 노드·구역·워크스페이스·기능·제공자를 묶고 설정·비밀·데이터 키를 분리한다. 패키지에 원문 자격 증명이나 공용 저장소를 전달하지 않는다. 재기동·재등록·업데이트 뒤에는 다시 승인해야 한다. 해제 시 설정과 문서는 남는다. capability.updated를 받으면 카탈로그를 다시 읽고 해제된 화면을 정리한다. #1202 요청은 변경하지 않는다.

[관리 API 회귀](../../internal/adapter/web/package_management_test.go)와 [Chrome 회귀](../../clients/web/ui/test/package-management.cjs)를 #1290의 단독·조합 검사와 함께 실행한다.

```sh
NERV_CHROME_CHANNEL=chrome python3 scripts/verify-document-package.py
```

### #1292 호스트 검사와 #1290 회귀 증빙

2026-12-30 KST 기준. 릴리즈 `3ec07558`에서 #1292의 `b80998ee`와 #1289의 `c2c7327f`를 통합했다. [독립 API 검사](../../internal/arch/testdata/document_matrix_test.go.txt)와 [Chrome 검사](../../clients/web/ui/test/package-access.cjs)는 #1290 `4119b336`과 같은 파일이다. #1287의 기능별 자원 조회와 옵션 검증을 유지하고 관리형 승인은 요청별 복사본에만 반영한다. 기존 범용 명령은 저장 직전 단계 정책을 검사한다. #1288의 정적 번들과 인증 모듈은 별도로 등록한다.

전역 금지 이벤트가 secure의 두 워크스페이스에 전달되고 open에서는 차단됨을 확인했다. 이전 영향 확인값으로 변경된 의존 관계를 확정하면 409가 반환되고 기존 문서는 계속 조회됐다. 관리 화면과 활성 모듈은 이벤트 수신 시 각각 상태를 다시 조회한다.

| 구현 위치 | 검사와 관측 |
|---|---|
| [PackageScopes](../../internal/port/packages.go), [validScopes](../../internal/adapter/web/package_management.go), [RegisterPackages](../../internal/adapter/web/packages.go) | HostScopes가 4개 필드에 node·workspace를 넣어 16개 조합을 등록했다. 표의 3개만 성공하고 나머지 13개는 거부됐다. 다른 경로와 설치 위치로 같은 ID를 등록해도 기존 소유권이 유지됐다. 해제 후에도 저장된 설치 범위·제공자·관리 방식 변경을 거부했다. |
| [row, managePackages, impact](../../internal/adapter/web/package_management.go) | 문서 패키지를 한 번 설치한 뒤 one만 승인하면 two의 조회·번들·실행은 403이었다. 두 영역 승인 후 전역 deny로 양쪽을 차단했다. 같은 저장소에서 재기동해도 node_denied와 빈 actions가 유지됐고 개별 enable은 403이었다. allow만으로 접근이 복구되지 않았다. |
| [matchesPackageScope, projectPackages](../../internal/adapter/web/package_management.go), [packageAccessLocked](../../internal/adapter/web/packages.go), [genericStage](../../internal/adapter/web/generic_stage.go) | 실행 직전 로컬 노드와 secure, 노드 예약 키 또는 유효한 워크스페이스 ID, 현재 승인 세대와 의존성을 확인한다. secure 승인 후 open 관리·조회·번들·쓰기 모두 403이었다. singleton은 노드 조회만 200이고 콜백에 워크스페이스를 전달하지 않았다. |
| [PackageNamespace](../../internal/port/package_namespace.go), [키 회귀](../../internal/port/package_namespace_test.go), [설정 회귀](../../internal/adapter/web/feature_settings_test.go) | 7개 범위에 설정·비밀 참조·데이터 키 21개가 모두 달랐다. local 모의 제공자가 호스트 컨텍스트로 자기 영역의 테스트 자격 증명을 확인하고 해당 프로필과 레코드만 반환했다. one 관리자는 two의 viewer로서 활성 패키지의 조회·번들 모두 403이었다. 실제 설정 저장소의 제공자별 버전과 로그 마스킹도 검사했다. |
| [CommitFeatures](../../internal/adapter/store/jsonl/features.go), [관리 회귀](../../internal/adapter/web/package_management_test.go) | 의존 기능이 있는 전역 제거는 두 영역의 영향을 표시하고 409로 거부했다. 정책 저장 충돌을 주입해 409 전후 전체 설정 스냅샷과 문서 응답이 일치함을 확인했다. 데이터 이관이 필요한 전역 업데이트는 one만 영향 대상으로 표시하고 409로 거부했다. 원래 버전 재등록·재승인 후 문서가 동일했다. |
| [관리 화면](../../clients/web/ui/test/package-management.cjs), [이벤트](../../internal/adapter/web/stream.go) | 전역 금지와 재승인 시 카탈로그 revision이 바뀌었다. 노드 승인 회수 이벤트는 내부 예약 키 대신 빈 workspace_id를 사용한다. Chrome에서 미리보기·취소·전역 금지·재승인·회수 및 오류별 표시를 검사했다. |
| [#1290 실행기](../../scripts/verify-document-package.py) | local의 one 제거 후 two 조회는 200이었다. 재기동 후 two만 1.1.0으로 업데이트하고 재승인했다. #1289 단독 및 내장 기능 혼합 모두 두 영역의 기존 v1 문서와 신규 근거가 분리됐고 생성·검토·승인·승격, 해제·재인가, 중복·계약·버전·부분 등록 실패 시 API와 화면 차단을 확인했다. #1202 setup/apply와 workspaces/provision도 통과했다. |

실행 명령은 다음과 같다.

```sh
(cd clients/web/ui/test && npm ci --ignore-scripts --no-audit --no-fund)
NERV_CHROME_CHANNEL=chrome python3 scripts/verify-document-package.py
go test -race ./internal/adapter/web ./internal/port ./internal/adapter/store/jsonl -run '^Test(Package|DocumentPackage|GenericStage|FeatureSettings|Capability|OnboardingV1)' -count=1
go test ./internal/arch -count=1
node --test clients/web/ui/test/*.test.cjs
(cd clients/web/ui && node shell-ui/assemble-assets.mjs --check && JAVA_TOOL_OPTIONS="-Djava.io.tmpdir=${TMPDIR:-/tmp}" ./gradlew assembleConsole --no-daemon --build-cache)
```

검증은 임시 JSONL 저장소와 최소 HTML에서 실행했다. 비밀정보는 호스트가 바인딩한 조회 키와 모의 제공자로 검사했다. 외부 비밀 저장소, 운영 데이터 이관, 선행 PR 전체 병합본의 원격 CI는 검증 범위 밖이다.

## 외부 배포로 옮길 때

내장 Go 구현과 ESM은 코어 빌드에 포함된다. 등록 해제 시험은 외부 배포본 제거 시험과 구분한다. 전담자는 호스트 내부 import를 제거하고 [공개 메시지](external-plugin-v1.md)로 필요한 입력만 받는다. 기존 혼합 테스트에서 권한·감사는 코어에 남기고 계산·변환은 독립 프로젝트에서 재현한다. [결합도 이관 예](org-coupling.md)처럼 기존 테스트와 새 테스트를 연결하고 [인수표](plugin-acceptance.md)로 코어 재빌드 없이 교체·회수·제거를 확인한다.
