# 외부 플러그인 공개 프로토콜과 배포 계약 v1 · #1311

[매니페스트 검증기](../../sdk/pluginmanifest/manifest.go)와 로컬 검사 명령은 사용자 코드를 실행하지 않는다. 배포본 제작은 [개발 SDK](plugin-sdk.md), 서명된 로컬 배포본의 등록과 실행 한계는 [실행기 v1](plugin-runtime.md)을 따른다.

## 공개 메시지와 배포 형식

[두 최소 구현과 독립 호스트](protocol-demo.md)에서 같은 시험 입력을 사용한다. `sdk_version`은 호환 프로필이다. 직접 구현도 같은 값을 선언한다.

WASI Preview 1 명령의 `_start`는 호출당 한 번 실행된다. 호스트가 stdin에 UTF-8 JSON 요청 하나를 보내고 닫는다. 성공 시 stdout에 JSON 객체 하나만 쓰고 정상 종료한다. 입력과 출력은 각각 256 KiB 이하다. 진단을 응답에 섞지 않는다. 비정상 종료나 잘못된 응답의 쓰기는 폐기한다.

```json
{"contract_version":1,"id":"ext-demo","version":"1.0.0","operation":"read","workspace":{"id":"qa","name":"Demo"},"grants":["workspace.read"]}
```

```json
{"contract_version":1,"data":{"id":"qa","name":"Demo"}}
```

호스트가 `workspace`와 `grants`를 결정한다. `case.read`를 허용한 경우 `cases` 항목은 `case_id,title,state`를 담는다. `payload`는 작업별 JSON이다. `command`는 `plugin.data.write`와 비어 있지 않은 `request_id`를 요구한다. 응답에 같은 ID를 돌려주며 `writes`는 플러그인 전용 키와 JSON 값의 객체다. read는 쓰기를 요청하지 않는다.

`artifact.bin`은 무압축 ZIP이다. `{id}@{version}/server.wasm` 다음에 화면 선언 시에만 같은 디렉터리의 `frame.html`을 둔다. WASM 헤더 8바이트 바로 다음에 사용자 섹션 번호 0, 내용 길이, 이름 길이 11, ASCII `nerv.plugin`, ASCII `{id}@{version}`을 넣는다. 길이는 unsigned LEB128이다. 화면은 `<!doctype html><!--{id}@{version}-->`으로 시작한다.

| 선택 | 이 후보의 지원·검증 범위 | 계획 또는 제약 |
|---|---|---|
| 언어·도구 | Go 직접 구현과 Go SDK, Python 메시지 예제, Node 독립 시험 | 다른 언어·도구도 같은 WASI·번들·거부 검사를 거쳐야 하며 검증 전 |
| 라이선스·배포 | 발행자가 의존성·재배포 조건을 검토하고 별도 버전·저장소·배포 주기를 선택 | 프로토콜 호환으로 SDK나 제삼자 코드의 사용권이 생기지 않는다 |
| 실행 | 내장 Go는 코어 신뢰 범위, 외부 WASI는 일회성 격리 | 독립 프로세스·컨테이너·원격 API는 어댑터 제안 |
| 통신 | 호스트 API와 JSON 표준 입출력, 화면 MessagePort, 호스트 중계 이벤트 | 플러그인 REST·gRPC·WebSocket 어댑터 미지원 |
| 저장 | 호스트가 승인한 자기 영역 쓰기, 동일 스키마 복원 | 자체 DB·파일·외부 스토리지 직접 접근 및 범용 이관 미지원 |
| UI | 내장 ESM, 외부 sandbox iframe 또는 화면 생략 | 호스트가 표·차트·폼을 그리는 선언형 UI와 공통 디자인 시스템은 제안 |

오픈소스·사내·상용 모두 같은 계약을 적용한다. 언어·프레임워크 선택은 자유지만 현재 활성화에는 지원하는 WASI와 허용된 확장점이 필요하다. 독립 프로세스는 전용 OS 계정과 파일·네트워크 제한, 컨테이너는 이미지 검증과 마운트·송신 기본 거부가 필요한 제안이다. 실행 방식이 늘어도 서명·공간 승인·감사·회수를 공통 적용한다. 외부 저장소 삭제는 호스트가 직접 보장할 수 없다.

원격 실행을 도입할 경우 호스트는 전송 전 데이터 최소화·목적지 허용·동의·회수와 감사를 담당한다. 원격 운영자는 처리 위치, 보관 기간, 삭제·사고 대응과 재위탁 조건을 공개해야 한다. 합의 전에는 외부로 보내지 않는다. 필수 구현체 부재·복수 후보와 선택 기능 누락은 [서비스 계약 v1](../../sdk/services.md)을 따른다.

## 개발자가 확인할 예제

저장소 루트에서 실행한다.

```sh
go run ./cmd/nerv-plugin-check < docs/onboarding/examples/ext-audit.json
go test -count=1 -v ./sdk/pluginmanifest
```

첫 명령은 성공하면 종료 코드 0과 `PASS manifest ext-audit@1.2.0 sdk=1.0.0 signature=unchecked artifact=unchecked`를 출력한다. 입력 오류는 0이 아닌 코드로 종료한다. [예제](examples/ext-audit.json)는 [실행 불가능한 테스트 데이터](examples/ext-audit.fixture)의 SHA-256을 담는다. 테스트가 매번 일회용 키를 생성해 원본 바이트에 서명하고 검증한다. 운영용 키나 설치 가능 패키지가 예제에 포함되지 않는다.

## 선언 형식과 호환성

UTF-8 JSON 객체 한 개, 공백 포함 최대 16 KiB. 아래 필드는 모두 필수다. 선택 필드 `services`는 [서비스 계약 v1](../../sdk/services.md)의 객체로 선언한다. 추가 키, 대소문자 별칭, 중복 키, null, 중복 배열 원소, 뒤따르는 객체를 거부한다. 필드의 순서는 자유지만 서명 후 공백까지 바꾸면 검증에 실패한다.

| 필드 | v1 허용값 |
|---|---|
| `contract_version`, `sdk_version` | 정수 1, 문자열 `1.0.0`의 조합만 지원한다. 새 SDK는 호환 테스트를 통과한 조합만 호스트 지원 목록에 추가한다. |
| `kind`, `id` | `external`, `ext-`로 시작하는 고유 ID. 호스트는 내장 ID와 다른 발행자가 소유한 ID도 예약한다. |
| `source`, `key_id` | 관리자 등록 저장소와 서명 키의 식별자. id와 함께 1~63자, ASCII 소문자로 시작하며 소문자·숫자 그룹을 하이픈 하나로 연결한다. |
| `version` | 릴리즈 버전은 점으로 구분한 정수 세 개다. 각 1~9자리, 선행 0과 프리릴리즈·빌드 접미사는 금지한다. SDK와 독립적으로 관리한다. |
| `artifact_sha256` | 배포 파일 원본의 SHA-256 소문자 16진수 64자. 크기는 1바이트~16 MiB. |
| `installation` | `node` 또는 `workspace`. 실행·설정·데이터 범위는 항상 workspace로 호스트가 결정한다. |
| `runtime`, `data_version` | `wasm`, 1~2147483647 사이의 데이터 스키마 정수. |
| `extensions` | 필수 `api.read`, 선택 `ui.iframe`과 `api.command`. |
| `permissions` | 필수 `workspace.read`는 현재 공간의 ID·표시명만 제공한다. 선택 `case.read`는 해당 사용자가 조회 가능한 업무의 ID·제목·상태만 제공한다. `plugin.data.write`는 `api.command`와 반드시 함께 선언하며 자기 데이터만 변경한다. [조직 결합도](org-coupling.md) 전용 `org.coupling.read`는 관리자 신뢰 목록에 `"projection":"org.coupling.read"`를 지정한 workspace 설치와 data_version 1에서 `workspace.read`와만 조합한다. |

`Parse`는 구조·호환·권한 조합을 검사한다. 오류는 `invalid_manifest` 또는 `incompatible_version`이다. `Verify(raw, signature, artifact, pin, wantVersion)`는 그 위에 출처·서명·요청 버전·산출물 검사를 더한다. 승인, 스키마 이관 가능성, WASM 유효성은 별도 설치 관문이다. 어떤 단계든 실패하면 빈 선언을 반환하며 실행을 허용하지 않는다.

## 배포와 신뢰

1. 발행자가 버전별 디렉터리에 manifest.json, manifest.sig, artifact.bin을 둔다. 산출물 해시를 기록한 JSON 원본 전체에 Ed25519로 서명한다. 분리 서명은 바이너리 64바이트다.
2. 관리자가 별도 신뢰 파일에 source, ID, 정확한 버전, key_id, 32바이트 공개키, 원본 매니페스트 SHA-256과 절대 경로를 고정한다. 배포본이 제공하는 키를 자동 신뢰하지 않는다. 키 회수는 신뢰 목록에서 해당 등록을 해제한다.
3. 호스트는 등록 조건·서명·해시와 번들 구조, 서버와 화면의 ID·버전, 모듈 기동 가능성을 확인한다. [실행기](plugin-runtime.md)의 등록이 성공해도 공간별 승인이 필요하다. HTTPS 원격 저장소, 자동 키 만료와 과거 전체 발행 해시 추적은 제안 단계다.

## 실행과 화면 경계

[내장 모듈](package-v1.md)은 호스트가 빌드한 Go 구현과 검토한 ESM만 사용한다. 외부 입력을 `port.BuiltinPackage`, Go 콜백, 동적 라이브러리, 셸의 직접 import로 연결하지 않는다. 외부 SDK는 버전이 있는 메시지로만 호스트와 통신한다. 호스트가 요청마다 사용자·노드·구역·워크스페이스·ID·버전·승인 리비전을 고정하며 플러그인 본문의 범위 지정을 거부한다.

- 호스트가 `GET /api/packages/{id}/read`와 선택 `POST /api/packages/{id}/command`를 생성한다. 요청은 contract_version 1 및 제한된 JSON payload, 응답은 스코프가 적용된 JSON이다. 범용 프록시·임의 경로·SQL·원장 핸들을 제공하지 않는다. 요청 ID는 응답 일치를 검사한다. 외부 쓰기 재전송에는 별도 중복 방지가 필요하다.
- 화면이 있으면 활성 카탈로그에 `kind=external`, `ui_extension_ids=["{id}-ui"]`, `package.isolation=iframe`, `route=/plugins/{id}`, `frame_path=/api/packages/{id}/frame.html`, `api_path`와 선택 `command_path`를 제공한다. 화면이 없으면 메뉴와 경로를 생략한다. 미등록·비활성 상태에는 직접 URL, 프레임 및 API 접근을 차단한다.
- #1315 셸과 같은 `sandbox="allow-scripts"` iframe과 전용 MessageChannel을 사용한다. same-origin, 팝업, 상위 탐색, 직접 네트워크를 제한하고 응답 CSP로도 격리한다. 호스트가 채널·세대·메서드·경로·메시지 크기를 검사한다. 인증 토큰과 원시 비밀은 전달하지 않는다.
- 별도 프로세스의 WASM 실행기는 기본 파일·환경·네트워크·프로세스 접근을 차단한다. v1은 호출마다 프로세스 생성·입력 전송·모듈 로딩과 컴파일·인스턴스 초기화에 최대 5초, 게스트 `_start` 실행에 별도 2초를 허용한다. 결과 전송과 프로세스 종료까지 전체 상한은 8초다. 더 짧은 호출자 기한과 취소가 우선한다. 등록은 초기화만 수행한다. 일반과 race 호스트에 같은 정책을 적용한다. 자원 상한은 메모리 64 MiB, 메시지 256 KiB, 범위별 동시 실행 2건이다. 시간은 경과 시간이며 명령어 수는 계량하지 않는다. 한도 초과 시 실행을 중단하고 쓰기를 폐기한다. 격리나 한도를 보장할 수 없으면 시작하지 않는다.
- v1은 비밀 조회 권한을 제공하지 않는다. 추후 필요 시 호스트가 승인된 작업에만 단기 참조를 바인딩하고 호출을 대행한다. 해제·로그아웃·키 폐기·권한 회수·구역 또는 공간 변경 시 세션과 참조를 폐기하고 진행 요청을 취소한다. 응답과 커밋 직전에 재인가한다. `capability.updated`로 메뉴·라우트·iframe·채널·구독을 정리한다. 감사 로그에는 원문 데이터나 비밀을 남기지 않는다.

## 설치, 변경과 복구

기존 `GET/POST /api/package-management?zone=secure`를 확장한다. 워크스페이스 요청은 `workspace_id`와 동일한 `X-Nerv-Workspace`를 요구한다. 노드에서는 설치 위치와 허용 정책만 관리한다. 노드 거부가 공간 승인보다 우선하며 노드 설치가 실행 권한을 부여하지 않는다. v1 외부 실행은 secure만 허용한다. open과 다른 공간은 승인·설정·데이터·세션을 상속하지 않는다.

1. 서버가 `actions`에 가능한 allow, deny, install, enable, disable, update, remove, rollback만 표시한다. 설치 주체와 공간 실행 승인자를 분리한다. 유효 권한은 요청·노드 정책·공간 승인·현재 사용자 권한의 교집합이다. 필수 권한이 부족하면 실행을 차단한다.
2. 설치·업데이트·제거·롤백에는 `id, action, expected_revision, preview=true`로 먼저 조회한다. 목록에서 설치·제공 버전과 승인 상태를 확인하고 미리보기에서 target_version, source, signature_status, artifact_sha256, requested_permissions, permission_diff, impact, valid, blocked를 대조한다. 검증 성공 시에만 verified 표시를 허용한다.
3. 확인값은 사용자·범위·대상 버전과 해시·권한 차이·영향·리비전·만료에 묶고 한 번만 사용한다. 확정 시 preview=false와 confirmation으로 다시 검증한다. 인증 누락 401, 권한 부족 403, 동시 변경·의존성·이관 불가 409, 잘못된 선언·신뢰 검증 실패 422로 처리한다. 업데이트와 롤백 후 새 승인이 필요하다. 일반 업데이트의 다운그레이드는 금지한다.
4. 동일 스키마에서 데이터를 복사하고 정책 저장으로 버전과 데이터 위치를 전환한다. 검증된 변환기가 없으면 `migration_required`로 중단한다. 제거 시 데이터는 보존하고 승인과 복원 대상을 지운다.
5. 직전 신뢰 버전 한 개의 스냅샷을 확인한다. 복원 시 업데이트 이후 쓰기가 보이지 않을 수 있다. 기동·복원 실패는 503과 `activation_failed` 또는 `rollback_failed`로 구분한다.

## 후속 구현 및 인수 검사

- SDK 도구와 패키징은 #1312의 [개발 SDK v1](plugin-sdk.md)에서 제공한다.
- 격리 실행은 #1313에서 WASM 제약, 프레임·세션, 직접 접근 및 권한 회수 중 호출 취소를 검증한다.
- 배포·관리는 #1314의 [관리 API](plugin-management.md)에서 로컬 신뢰 정책, 설치 승인, 변경 미리보기, 동일 스키마 이관 및 실패 복원을 지원한다. #1315 화면과 실제 API를 대조한다.
- Release QA는 병합 후보에서 예제·거부 테스트를 독립 실행한다. 후속 통합 시 두 공간과 secure/open 간 비노출, 비밀 유출 차단, 자원 초과 종료, 롤백 후 데이터 보존과 내장 v1 호환을 별도로 확인한다.
