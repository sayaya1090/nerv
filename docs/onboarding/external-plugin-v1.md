# 사용자 플러그인 SDK 및 배포 계약 v1 · #1311

[매니페스트 검증기](../../sdk/pluginmanifest/manifest.go)와 로컬 검사 명령은 사용자 코드를 실행하지 않는다. 배포본 제작은 [개발 SDK](plugin-sdk.md), 서명된 로컬 배포본의 등록과 실행 한계는 [실행기 v1](plugin-runtime.md)을 따른다.

## 개발자가 확인할 예제

저장소 루트에서 실행한다.

```sh
go run ./cmd/nerv-plugin-check < docs/onboarding/examples/ext-audit.json
go test -count=1 -v ./sdk/pluginmanifest
```

첫 명령은 성공하면 종료 코드 0과 `PASS manifest ext-audit@1.2.0 sdk=1.0.0 signature=unchecked artifact=unchecked`를 출력한다. 입력 오류는 0이 아닌 코드로 종료한다. [예제](examples/ext-audit.json)는 [실행 불가능한 테스트 데이터](examples/ext-audit.fixture)의 SHA-256을 담는다. 테스트가 매번 일회용 키를 생성해 원본 바이트에 서명하고 검증한다. 운영용 키나 설치 가능 패키지가 예제에 포함되지 않는다.

## 선언 형식과 호환성

UTF-8 JSON 객체 한 개, 공백 포함 최대 16 KiB. 아래 필드는 모두 필수다. 추가 키, 대소문자 별칭, 중복 키, null, 중복 배열 원소, 뒤따르는 객체를 거부한다. 필드의 순서는 자유지만 서명 후 공백까지 바꾸면 검증에 실패한다.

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

1. 발행자가 버전별 불변 경로 `{source}/{id}/{version}/`에 manifest.json, manifest.sig, artifact.bin을 게시한다. 매니페스트에 산출물 해시를 먼저 기록한 뒤 JSON 원본 전체에 Ed25519로 서명한다. 분리 서명은 바이너리 64바이트다.
2. 관리자가 독립적으로 등록한 HTTPS 기본 주소와 발행자별 ID 소유권, 키 ID, 32바이트 공개키로 Pin을 구성한다. 매니페스트나 다운로드 응답에서 신뢰 키를 얻지 않는다. 인증서 검증, 리디렉션 차단, 시간·크기 제한, 키 만료·폐기 확인은 저장소 어댑터가 맡는다. 키 교체는 별도 관리자 승인과 감사 기록을 요구한다.
3. 호스트는 사용자가 선택한 정확한 버전으로 Verify를 호출한다. 등록 불일치는 `source_untrusted`, 서명 불일치는 `signature_invalid`, 버전 불일치는 `incompatible_version`, 파일 읽기·크기·해시 오류는 `integrity_mismatch`다. 같은 버전에 다른 해시가 게시되면 격리한다. 검증한 임시 파일을 해시로 고정하고 활성화 직전에도 같은 바이트와 최신 키 신뢰를 재검사한다.
4. 설치기는 격리된 임시 영역에서 WASM 모듈과 선택 화면 자산을 검사한다. 허용 파일명과 전체 해제 크기를 제한하고 절대 경로·상위 경로·링크·중복 파일·미선언 import를 차단한다. 서버와 화면의 ID·버전은 동일해야 한다. v1의 필수 의존성은 호스트의 계약 1·SDK 1.0.0·WASM 격리 및 요청한 확장점 지원으로 제한한다. 호스트 릴리즈별 지원표에 없거나 다른 플러그인에 의존하면 거부한다. 패키징 형식과 재현 절차는 [개발 SDK v1](plugin-sdk.md)을 따른다. 설치기와 격리 실행기가 준비되기 전에는 설치를 거부한다.

## 실행과 화면 경계

[내장 모듈](package-v1.md)은 호스트가 빌드한 Go 구현과 검토한 ESM만 사용한다. 외부 입력을 `port.BuiltinPackage`, Go 콜백, 동적 라이브러리, 셸의 직접 import로 연결하지 않는다. 외부 SDK는 버전이 있는 메시지로만 호스트와 통신한다. 호스트가 요청마다 사용자·노드·구역·워크스페이스·ID·버전·승인 리비전을 고정하며 플러그인 본문의 범위 지정을 거부한다.

- 호스트가 `GET /api/packages/{id}/read`와 선택 `POST /api/packages/{id}/command`를 생성한다. 요청은 contract_version 1 및 제한된 JSON payload, 응답은 스코프가 적용된 JSON이다. 범용 프록시·임의 경로·SQL·원장 핸들을 제공하지 않는다. 명령은 요청 ID로 중복 실행을 방지한다.
- 화면이 있으면 활성 카탈로그에 `kind=external`, `ui_extension_ids=["{id}-ui"]`, `package.isolation=iframe`, `route=/plugins/{id}`, `frame_path=/api/packages/{id}/frame.html`, `api_path`와 선택 `command_path`를 제공한다. 화면이 없으면 메뉴와 경로를 생략한다. 미등록·비활성 상태에는 직접 URL, 프레임 및 API 접근을 차단한다.
- #1315 셸과 같은 `sandbox="allow-scripts"` iframe과 전용 MessageChannel을 사용한다. same-origin, 팝업, 상위 탐색, 직접 네트워크를 제한하고 응답 CSP로도 격리한다. 호스트가 채널·세대·메서드·경로·메시지 크기를 검사한다. 인증 토큰과 원시 비밀은 전달하지 않는다.
- 별도 프로세스의 WASM 실행기는 기본 파일·환경·네트워크·프로세스 접근을 차단한다. v1 상한은 호출당 2초, 메모리 64 MiB, 메시지 256 KiB, 범위별 동시 실행 2건이다. 실행 연료와 저장 용량을 호스트가 제한한다. 한도 초과 시 실행을 중단하고 쓰기를 폐기한다. 격리나 한도를 보장할 수 없으면 시작하지 않는다.
- v1은 비밀 조회 권한을 제공하지 않는다. 추후 필요 시 호스트가 승인된 작업에만 단기 참조를 바인딩하고 호출을 대행한다. 해제·로그아웃·키 폐기·권한 회수·구역 또는 공간 변경 시 세션과 참조를 폐기하고 진행 요청을 취소한다. 응답과 커밋 직전에 재인가한다. `capability.updated`로 메뉴·라우트·iframe·채널·구독을 정리한다. 감사 로그에는 원문 데이터나 비밀을 남기지 않는다.

## 설치, 변경과 복구

기존 `GET/POST /api/package-management?zone=secure`를 확장한다. 워크스페이스 요청은 `workspace_id`와 동일한 `X-Nerv-Workspace`를 요구한다. 노드에서는 설치 위치와 허용 정책만 관리한다. 노드 거부가 공간 승인보다 우선하며 노드 설치가 실행 권한을 부여하지 않는다. v1 외부 실행은 secure만 허용한다. open과 다른 공간은 승인·설정·데이터·세션을 상속하지 않는다.

1. 서버가 `actions`에 가능한 allow, deny, install, enable, disable, update, remove, rollback만 표시한다. 설치 주체와 공간 실행 승인자를 분리한다. 유효 권한은 요청·노드 정책·공간 승인·현재 사용자 권한의 교집합이다. 필수 권한이 부족하면 실행을 차단한다.
2. 설치·업데이트·제거·롤백에는 `id, action, expected_revision, preview=true`로 먼저 조회한다. 서버는 source, signature_status, installed_version, version, rollback_version, granted_permissions, requested_permissions, permission_diff.added/removed, impact, valid, blocked, reason_code, confirmation을 반환한다. 검증 성공 시에만 verified 표시를 허용한다.
3. 확인값은 사용자·범위·대상 버전과 해시·권한 차이·영향·리비전·만료에 묶고 한 번만 사용한다. 확정 시 preview=false와 confirmation으로 다시 검증한다. 인증 누락 401, 권한 부족 403, 동시 변경·의존성·이관 불가 409, 잘못된 선언·신뢰 검증 실패 422로 처리한다. 권한 증가와 버전 변경은 새 승인을 요구한다. 일반 업데이트의 다운그레이드는 금지한다.
4. 데이터는 노드·구역·워크스페이스·발행자·ID별로 격리하고 버전별 스냅샷을 보존한다. 데이터 버전 변경은 검증된 이관 계획과 복원 가능한 백업이 없으면 `migration_required`로 중단한다. 복사본에서 순서대로 이관·검증하고 실행 파일과 데이터 포인터를 함께 원자적으로 전환한다. 실패 시 기존 버전과 데이터가 유지되어야 한다.
5. 제거는 의존 기능과 모든 영향 공간을 확인한 뒤 실행·승인을 회수한다. 데이터는 보존하며 영구 삭제는 별도 승인을 받는다. 롤백은 직전 신뢰 버전과 대응 스냅샷을 재검증하고 이후 쓰기 손실 가능성도 미리 알린다. 폐기된 키나 이전 승인을 재사용하지 않는다. 복구 실패 시 `rollback_failed`와 차단 상태를 기록하고 재실행을 금지한다.

## 후속 구현 및 인수 검사

- SDK 도구와 패키징은 #1312의 [개발 SDK v1](plugin-sdk.md)에서 제공한다.
- 격리 실행은 #1313에서 WASM 제약, 프레임·세션, 직접 접근 및 권한 회수 중 호출 취소를 검증한다.
- 배포·관리는 #1314의 [관리 API](plugin-management.md)에서 로컬 신뢰 정책, 설치 승인, 변경 미리보기, 동일 스키마 이관 및 실패 복원을 지원한다. #1315 화면과 실제 API를 대조한다.
- Release QA는 병합 후보에서 예제·거부 테스트를 독립 실행한다. 후속 통합 시 두 공간과 secure/open 간 비노출, 비밀 유출 차단, 자원 초과 종료, 롤백 후 데이터 보존과 내장 v1 호환을 별도로 확인한다.
