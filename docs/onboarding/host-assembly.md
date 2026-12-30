# 선택 기능의 호스트 조립과 이전 순서 · #1307

후속 구현의 관리 모드 전환 조건과 데이터 보존 방법은 [소프트웨어 내장 패키지 v1](software-packages.md)에 기록했다.

## UI/UX 합의와 호환 범위

UI/UX 협의 CASE-peer-41e8d40bf86569c97b370ded20862ccd에 따라 [패키지 v1](package-v1.md)과 [Capability v1](capability-v1.md)을 유지한다. 인증, 구역·워크스페이스 판정, 기본 업무, 원장 복구와 공통 셸은 패키지 없이 기동한다.

| 계약 | 호스트와 패키지의 책임 |
|---|---|
| API | 서버가 `/api/capabilities`와 `/api/package-management`를 제공한다. 인증 모듈은 `/api/packages/{id}/` 아래의 `read`, `module-session`, `bundle.js`를 사용한다. #1202의 `POST /api/setup/apply`와 `POST /api/workspaces/provision` 요청 형식과 검증 순서를 유지한다. |
| 권한 | 등록·설치·승인·활성화를 구분한다. 서버가 노드, 구역, 워크스페이스, 역할과 현재 승인 세대를 검사한다. 메뉴 노출로 API 권한을 부여하지 않는다. |
| 이벤트 | `capability.updated` 수신 후 카탈로그를 다시 읽는다. 해제된 확장의 메뉴, 경로와 활성 화면을 정리한다. 서버는 이전 모듈 세션과 번들 접근을 차단하고 기존 명령으로 우회되지 않도록 소유 기록을 유지한다. |
| 저장소 | `internal/port`의 FeatureScope, PackageNamespace와 FeatureSettingsStore를 유지한다. 기능·제공자별 설정, 비밀 참조와 데이터 키를 분리한다. 등록 해제는 데이터 삭제를 수반하지 않는다. |

## 조립 진입점

- CLI와 웹의 `cmd/{nerv,nerv-web}/catalog_builtin.go`가 공유 조립 함수 `internal/adapter/features.Builtins`를 호출한다. `internal/adapter/features/assemble_<id>.go`가 각 팩토리와 온보딩 정책을 제공하고 `Builtins`는 정렬한 선언을 한 번에 등록한다. 기존 순서는 repo → seats → connector → stages → endpoint → vault이며 initial 6개, workspace 4개, join 2개다.
- 웹의 `hostPackageSources`는 연결된 팩토리를 수집한다. `cmd/nerv-web/catalog_document.go`가 문서 전용 옵션을 등록한다. 문서 승인 패키지에는 `svc.ListGenericStages`를 주입한다. 기본값은 미등록이다. 관리 모드는 연결된 패키지를 등록하고 시작 시 승인하지 않는다. 기존 `-document-approval-workspaces`는 해당 패키지에만 secure 승인을 적용한다. 두 모드를 함께 지정하거나 빈 워크스페이스를 섞으면 기동을 거부한다.
- 새 패키지는 자기 어댑터에서 `port.BuiltinPackage`를 만들고 웹 조립 목록에 팩토리를 추가한다. 기존 옵션을 공유하지 않는다. 공통 `cmd/nerv-web/packages.go`는 서버의 일괄 등록 성공 후에만 각 팩토리의 승인 계획을 적용한다. 런타임 등록·해제는 `RegisterPackages`와 `UnregisterPackage`를 사용한다. 최소 빌드는 두 호스트 모두 빈 레지스트리를 사용하며 문서 전용 옵션을 등록하지 않는다.

## 잔여 참조와 이전 순서

`internal/adapter/web/projection_releases.go`는 노드와 워크스페이스의 `GET /api/menus`에서 등록된 워크스페이스 확장 ID와 릴리즈 메뉴 ID를 대조한다. stages의 releases 확장이 빠지면 메뉴와 배지 조회를 함께 생략한다. 등록소가 없는 기존 설치는 기존 메뉴를 유지한다. 등록소가 비어 있어도 기본 업무와 컴패니언 등 셸의 기본 메뉴는 유지한다. API 권한은 메뉴와 별도로 검사한다. `TestHostPackageMenus`는 두 범위에서 등록 해제 전후를 비교한다.

아래 경로는 저장소 루트 기준이다. 셸의 상대 경로 기준은 `clients/web/ui/shell-ui/src/main/webapp`이다. 1~4는 후속 이전 순서이며 이번 변경은 조립 진입점 분리와 경계 검사까지다.

| 순서 | 위치와 남은 참조 | 소유자와 이전 조건 |
|---|---|---|
| 1 | `internal/adapter/web/setup_provision.go`, `setup_readiness.go`의 repo·connector·endpoint·vault별 검사, seats·stages 입력과 직접 프로비저닝 | repo·connector·stages는 `internal/adapter/features/{repository,connector,stages}`가 정책을 소유한다. seats·endpoint·vault는 현재 웹 설정 어댑터가 처리한다. 기능별 검사부터 각 소유자로 옮기고 #1202 요청 파싱과 공통 권한 검사는 호스트에 둔다. |
| 2 | `internal/app/{feature_settings,software_stage,software_stage_settings}.go`의 자원 조회, 연결 검사와 단계 정책 호출, `internal/core/delivery/generic_stage.go`의 단계 형식 | App은 ResourcePolicy·StagePolicy와 연결 검사 포트를 호출한다. 저장소 선택은 repository, 연결 검사는 connector, 단계별 규칙은 stages가 소유한다. 기존 단계 기록과 고정된 검증 조건을 읽을 수 있을 때만 저장 형식을 이관한다. |
| 3 | `internal/adapter/web/{route_registry,server_routes,packages,generic_stage}.go`의 고정 `/api/generic-stages` 경로와 `stage.write` 검사 | `internal/adapter/documentapproval`이 문서 모듈과 명령 경로를 선언한다. 웹 호스트는 현재 공통 명령과 권한 검사를 맡는다. 명령별 소유권, 해제 후 차단과 재승인을 검증한 뒤 명령 연결을 일반화한다. |
| 4 | `internal/core/capability/registry.go`의 LaterPath 허용 목록 `/settings`, `/companions`, `/releases/stages`와 셸 `js/01b-ui-extension-registry.js`의 registerBuiltinPlugins, `/releases`, `/projects` 호환 경로, `/api/menus`, BUILTIN_SPLIT_ASSETS | Core가 경로 검증을, 셸이 기존 탐색과 분할 자산 로딩을 소유한다. #1309의 `packages/manifest.json` 내 repo·connector·releases·stages ESM과 기존 링크의 동작이 같아진 뒤 고정 연결을 순차 제거한다. 정적 자산과 인증 모듈의 수명은 구분한다. |

`js/01c-package-bundle-loader.js`, `js/01d-workspace-packages.js`와 `js/20d-package-management.js`는 공통 로딩·정리·관리 경계다. 새 기능별 분기를 추가하지 않는다.

## 회귀 확인

- `go test ./cmd/nerv-web -run TestHostPackage`는 모의 audit·review를 서로 다른 워크스페이스에 연결하고 승인 격리, 해제, 재등록을 검사한다. `go test ./internal/arch`는 공통 Go 코드와 셸의 구체 패키지 참조를 검사한다.
- `NERV_CHROME_CHANNEL=chrome python3 scripts/verify-package-isolation.py`는 선택 구현과 내장 카탈로그를 제외한 복사본에서 Go 소스 수정 없이 CLI와 웹을 빌드한다. 셸은 같은 조립기의 `--shell-only` 모드로 공통 자산과 선택한 ESM만 조립한다. 빈 카탈로그, 인증, 기본 업무와 재시작을 확인한다. `--matrix`를 추가하면 [전체 구성 및 전환 검사](software-packages.md)를 수행한다.
- `NERV_CHROME_CHANNEL=chrome python3 scripts/verify-document-package.py`는 문서 패키지 단독·혼합 설치와 #1202 호환을 검사한다. 통합 후보는 병합 후 Release QA가 독립 확인한다.
