# 내장 패키지 계약 v1 · #1286

## 경계와 조립

필수 기동 경로는 인증, 구역·워크스페이스 판정, 기본 업무의 생성·배정·조회, 원장 복구와 공통 셸이다. 이 경로는 선택 패키지가 0개여도 동작해야 한다. 선택 기능은 자기 업무 정책, API 구현, 화면, 번역, 설정과 데이터 이관을 소유한다. 기존 도메인 정책과 화면의 실제 이전은 #1287·#1276·#1288에서 진행한다.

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

#1292를 위해 설치·실행·설정·데이터 범위를 독립 선언한다. 이 호스트는 위 조합만 허용한다. 전역 단일 실행과 워크스페이스별 설치는 관리 정책이 도입될 때까지 거부한다. 노드 설치 자체는 접근 권한을 부여하지 않는다.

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
