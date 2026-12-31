# NERV — 웹 콘솔 아키텍처 명세 (`handbook` 프레임워크 기반)

[↑ 프로젝트 README](../README.md) | [← 요구사항 정의서](REQUIREMENTS.md) | [← 아키텍처 명세](ARCHITECTURE.md) | [← 인간 중심 UX 설계](UX_DESIGN.md) | [핵심 유스케이스 →](USECASES.md) | [데이터/산출물/직군 계약 →](CONTRACTS.md) | [운영 가이드 →](OPERATIONS.md)

> **웹 콘솔 아키텍처 명세 (2026-11-29).** 본 문서는 `handbook` 프로젝트에서 정립하고 `magi/clients/web/ui`에서 단일 바이너리 Go BFF와 결합해 검증한 **Java/GWT 멀티모듈 마이크로 프론트엔드 프레임워크**를 NERV 관리자 웹 콘솔(`clients/web/ui` + `cmd/nerv-web`, `go:embed` 단일 바이너리 내장 지원)에 구현한 구조와 불변식을 정의합니다.

---

## 콘솔 도움말과 화면 동작 / Console help and actions

`nerv_system_guide(topic="ui")`와 [화면별 안내](AGENT_GUIDE.md)는 [동작 대조표](guide-actions.json)를 공유한다. `42-ui-guide.js`의 화면 도움말은 현재 렌더링된 대상에 연결한다.

- **대시보드 / Dashboard** (`/dashboard`)는 `topbar → workloads → overview → details` 순서다. 업무 데이터가 있는 기본 화면에서 `#companion-workloads-panel`이 첫 콘텐츠다. `/work/runs?flow=…`의 상세 목록에서는 생략된다.
- **케이스 / Cases** (`/work/cases`)의 `.kanban-board.case-board`와 릴리즈의 `.milestone-board`는 세로로 쌓은 단계마다 가로 카드 캐러셀을 둔다. `LaneCarousel`은 빈 레일을 접고 실시간 갱신 시 가로 위치를 보존한다. 레일에 초점을 두면 좌우 방향키는 한 장씩, Home과 End는 양 끝으로 이동한다.
- **보고서 발행 / Publish report**는 케이스 상세 하단 `.case-report-actions`에서 `wiki_targets`별 버튼을 만든다. 표시명은 `label → display_name → connector 또는 name → provider` 순으로 찾는다. 목록 없이 `can_publish_wiki`만 있으면 단일 대상 정보를 사용한다. 기본 `wiki`는 요청 시 `confluence`로 매핑된다. Obsidian 내보내기와 릴리즈 노트 발행은 별도 동작이다.
- **운영 배포 후 역병합 / Post-deployment back-merge**는 `/releases/{id}`의 `.rel-backmerge-panel`에서 추적한다. 관문·역병합 상태나 실행 기록, 병합 미리보기 또는 PR 기준 브랜치 불일치 정보가 있을 때 표시된다. 배포 스테이지 설정은 `/releases/stages`다.
- **에이전트 독 / Agent dock**의 `#dock-seat`는 다른 컴패니언의 미읽음 합계를 표시한다. 목록의 개별 배지와 합계는 99건을 넘으면 `99+`다. `.md-code-copy-btn`은 각 코드 블록에 붙는다.

### v0.10.108 · 범위별 동작과 안내 검증

`/settings`의 `#settings-capabilities-panel`은 핵심 정책과 운영 자원에 표시될 수 있다. 첫 번째 하위 관리 섹션의 제목이 **플러그인 관리 / Package management**다. 관리 화면은 secure 노드 관리자 또는 해당 워크스페이스 관리자에게만 나타난다. 설치 가능 여부는 서버가 반환한 `actions`로 판정한다.

| 범위 | 표시될 수 있는 동작 |
|---|---|
| 노드 | 허용 / Allow · 전역 금지 / Deny globally · 설치 / Install · 업데이트 / Update · 제거 / Remove |
| 문서 승인 워크스페이스 | 승인 및 활성화 / Approve and enable · 권한 회수 / Revoke access |
| 업데이트·제거·권한 회수 미리보기 | 변경 확정 / Confirm change · 취소 / Cancel |

**핵심 정책 / Core** 탭의 전체 이름은 **노드 상태 · 핵심 정책 / Node Health & Core Policy**다. 409가 나면 새 목록에서 영향 범위를 다시 확인한다. 401·403이면 로그인 상태와 관리 권한을 확인한 뒤 **다시 조회 / Reload**로 목록을 갱신한다.

#### 문서 승인과 반출 승인 구분

- 워크스페이스 안에서 문서를 검토·승격할 때는 **문서 승인 / Document approval**(`/plugins/document-approval`)을 사용한다. 승격해도 open 구역에 게시되지 않는다. [문서 승인 예제와 모바일 캡처](onboarding/package-v1.md)를 참고한다.
- open 구역에 비식별 요약을 게시하려면 `/hub`의 문서 상세에서 **개방 구역 게시를 위한 반출 승인 요청 / Declassification request to publish to open zone**을 확인한다. 반출 요청 권한이 있고 원본이 secure이며 오염 표시가 없고 URI가 `.public`으로 끝나지 않아야 표시된다. 심사 케이스 ID와 공개 요약을 입력해 **반출 승인 요청 / Declassification request**으로 제출한다. 결정은 `/inbox`에서 확인한다.

**가이드 변경 절차** · 저장소 루트에서 화면 모듈의 한영 번역과 `clients/web/ui/shell-ui/guide-actions.mjs`를 수정하고 다음을 실행한다.

```sh
node clients/web/ui/shell-ui/guide-actions.mjs
node clients/web/ui/shell-ui/assemble-assets.mjs
node clients/web/ui/shell-ui/assemble-assets.mjs --check
node --test clients/web/ui/test/guide-contract.test.cjs
go test ./internal/arch ./internal/app -run 'Test(Guide|DocumentationLinks|HubDocManifest)'
make build-embedded
```

[내장 파일 선언](embed.go)은 docs 바로 아래 Markdown과 생성된 [안내 대상](guide-actions.json)을 포함한다. Go 바이너리를 다시 빌드해야 내장 안내가 갱신된다. [Hub 목록](hub-manifest.json)은 별도로 관리한다. 이 변경의 최상위 가이드 네 문서는 이미 등록되어 있다. 저장소 README와 onboarding 하위 예제·이미지는 이 목록의 자동 게시 대상에 포함되지 않는다.

## 0. 왜 `handbook` GWT 멀티모듈 프레임워크를 쓰는가

NERV의 웹 콘솔은 채팅창이 아니라 **결정 수신함, 케이스 언덕 차트, 보안 반출 심사기, 산출물 계보 허브, 직군 보관함(`Role Dossier`)** 다섯 영역이 실시간 이벤트 원장 위에서 맞물려 돌아가는 운영 통제 화면입니다. 단일 SPA 번들로 짜면 화면 간 상태가 뒤엉키고, 외부 CDN이나 npm 런타임 의존성을 끌어오면 NERV의 `secure` 폐쇄망/로컬 운영 원칙과 충돌합니다.

`handbook`의 프론트엔드 아키텍처를 채택하면 다음 네 가지를 동시에 얻습니다.

1. **화면 단위 물리 격리 (`1 모듈 = 1 화면`)**: 각 화면이 별도의 GWT 모듈(`<module>.nocache.js`)로 컴파일되어 지연 로드됩니다. 화면 모듈끼리는 서로를 임포트할 수 없으며 오직 `nerv-bridge`가 정의한 `window` 전역 계약으로만 통신합니다.
2. **타입 안전한 도메인/반응형 상태 관리**: [CONTRACTS.md](CONTRACTS.md)의 JSON 계약과 1:1 대응하는 JsInterop DTO 위에서 `sayaya-rx`(`RxJS` `BehaviorSubject`) 슬라이스 스토어와 `Elemento` + `sayaya-ui`(Material Design 3 Web Components)로 뷰를 선언합니다.
3. **무외부망(Zero-CDN) 단일 Go BFF 서빙**: Spring Cloud Gateway 대신 NERV의 Go 코디네이터(`cmd/nerv-web`)가 컴파일된 정적 자산과 로컬 벤더링 번들(`sayaya-ui.js`, `rxjs.js`, 폰트)을 직접 서빙하므로 외부 인터넷이 차단된 `secure` 환경에서도 그대로 동작합니다.
4. **실서버/정적 데모 Playwright 브라우저 검증 (`test/console.cjs`, `demo/demo-smoke.cjs`)**: 컴파일된 GWT 모듈과 MD3 웹 컴포넌트를 실제 Chromium에서 다크/라이트 테마, 데스크톱/모바일 뷰포트, 구역 격리, 실시간 WebSocket 재연결까지 검증합니다.

---

## 1. 기술 스택 및 버전 카탈로그 (`gradle/libs.versions.toml`)

`handbook` 및 `magi/clients/web/ui`와 동일한 검증된 버전을 고정합니다.

| 계층 | 라이브러리 / 플러그인 | 버전 | 역할 및 제약 |
|---|---|---|---|
| **언어 / 컴파일러** | Java 21 + `dev.sayaya.gwt` / GWT | `2.4.0` / `2.13.1` | Java → 최적화 JS 컴파일 (`sourceLevel = "auto"`, `strict = true`, `generateJsInteropExports = true`) |
| **DOM 빌더** | `org.jboss.elemento:elemento-core` | `2.5.14` | 타입 안전 HTML/SVG 빌더 (`JSNI` 사용 전면 금지, Elemental2/JsInterop만 사용) |
| **MD3 컴포넌트** | `dev.sayaya:ui` (`sayaya-ui`) | `2.5.0.9` | Material Web 2.5.0 기반 MD3 컴포넌트 래퍼 (`VENDOR_LOCK.json` 및 `index.html` SHA-256 무결성 검증) |
| **반응형 상태** | `dev.sayaya:rx` (`sayaya-rx`) | `3.0.0` | 로컬 벤더링된 `rxjs.umd.min.js`에 바인딩되는 `BehaviorSubject`, `Observable` 슬라이스 스토어 |
| **브라우저 회귀 검증** | Playwright (`clients/web/ui/test/console.cjs`) | Chromium E2E | 루프백 실서버 및 정적 데모(`demo/demo-smoke.cjs`)에서 WebSocket 스트림/구역 격리/레이아웃/WCAG AA 명도 대비 검증 |
| **로컬 BFF 서버** | Go 표준 `net/http` (`cmd/nerv-web`) | Go `1.26+` | `127.0.0.1` 루프백 또는 `0600` 유닉스 소켓 바인딩, 정적 자산/벤더 번들 서빙, REST API 및 탭당 단일 WebSocket 스트림(`/api/stream`, `github.com/gorilla/websocket` — §3.3) |

---

## 2. 디렉터리 및 모듈 분해 구조

백엔드 코디네이터(Go)와 웹 프론트엔드(Gradle 멀티모듈)는 하나의 저장소 안에서 명확한 경계를 유지합니다.

```text
nerv/
├── cmd/
│   ├── nerv/                    # CLI 엔트리포인트
│   └── nerv-web/                # 로컬 웹 콘솔 BFF 데몬 (go:embed 내장 정적 서빙 + REST + 실시간 이벤트 스트림)
│       └── console/             # make build-embedded / make install 시 컴파일된 콘솔 자산 내장 스테이징
├── internal/adapter/web/        # Go BFF HTTP 핸들러, 캐시/인증/CSRF 정책, /api/stream WebSocket 허브
└── clients/web/ui/              # Gradle 멀티모듈 (루트 build.gradle.kts + settings.gradle.kts)
    ├── gradle/libs.versions.toml
    ├── VENDOR_LOCK.json         # 벤더 JS 번들 버전 및 SHA-256 체크섬 잠금 (arch_test.go 검증)
    ├── build.gradle.kts         # 모듈 컴파일/mergeI18n/assembleConsole 정의
    ├── nerv-bridge/             # [라이브러리] window 전역 브리지 계약 (WindowRenderBridge, Live, Labels 등)
    ├── ui-components/           # [라이브러리] 공용 MD3 빌더(View), Font Awesome Pro+ SVG 아이콘(Icons), 파이프라인/격자/외부 링크 칩
    ├── shell-ui/                # [화면/셸] index.html, favicon.svg, vendor/fontawesome/, console.css, console.js(단일 WebSocket, rxjs 허브, 라우터)
    ├── inbox-ui/                # [화면] 결정 수신함 (결정 요청 카드, 판단 근거 게이트, 에이전트에게 질문, CI/GitOps/카나리/문서 스냅샷)
    ├── cases-ui/                # [화면] 케이스 (새 케이스 만들기, 선택한 이슈로 케이스 만들기/기존 케이스에 연결, 진행 단계 칸반, 상세 6개 탭 및 실행 제어)
    ├── hub-ui/                  # [화면] 산출물 저장소 (정본 산출물 파생 및 개방 구역 반출 계보 그래프 + 상태 칸반 + 문서 리더)
    ├── seats-ui/                # [화면] 담당 에이전트 (담당 에이전트 등록, 에이전트에게 질문, 에이전트 지식 열람/원칙 삭제 및 에이전트 지식 정리)
    ├── releases-ui/             # [화면] 릴리즈 및 배포 (추적 그래프, 비동기 GitHub 워크플로/CI/Argo CD/Prometheus 패널, 배포 승인 요청/배포 실행/롤백)
    ├── agents-ui/               # [화면] 런타임 상태 (에이전트 런타임 가용성, 추가 지시 보내기/실행 중단, 스케줄러, 케이스×담당 에이전트 격자)
    ├── cost-ui/                 # [화면] 비용 및 승인 품질 (구역별 토큰 소비, 재시도 낭비, 1차 검증 관문 통과율, 심사 품질 관제)
    ├── settings-ui/             # [화면] 설정 및 진단 (표시 언어/테마 설정 + 실시간 시스템 환경 진단(Doctor) + nerv.toml 무중단 편집기)
    ├── demo/                    # [정적 데모] 빌드 산출물 복사본에 가짜 API와 시뮬레이터를 주입하는 스크립트(build-demo.mjs)
    └── test/                    # [검증] Playwright 브라우저 회귀 스위트(console.cjs)
```

### 2.1 모듈 의존성 단방향 규칙

```mermaid
flowchart TB
    SHELL["shell-ui<br/>(메뉴 레일, 라우터, 단일 WebSocket, rxjs 허브)"]
    INBOX["inbox-ui<br/>(결정 수신함)"]
    CASES["cases-ui<br/>(단계 파이프라인, 케이스 상세)"]
    HUB["hub-ui<br/>(산출물 허브, 계보)"]
    SEATS["seats-ui<br/>(에이전트 좌석, Role Dossier)"]
    RELEASES["releases-ui<br/>(추적 그래프, 배포 관문)"]
    AGENTS["agents-ui<br/>(쿼터 관제, 직통 개입, 스쿼드×팀 격자)"]
    COST["cost-ui<br/>(토큰, 재시도 낭비, 승인 품질)"]
    SETTINGS["settings-ui<br/>(언어/테마, Doctor 진단, nerv.toml)"]

    COMP["ui-components<br/>(View, StagePipeline, Live, Labels)"]
    BRIDGE["nerv-bridge<br/>(window 전역 계약, WindowRenderBridge)"]

    SHELL --> COMP & BRIDGE
    INBOX --> COMP & BRIDGE
    CASES --> COMP & BRIDGE
    HUB --> COMP & BRIDGE
    SEATS --> COMP & BRIDGE
    RELEASES --> COMP & BRIDGE
    AGENTS --> COMP & BRIDGE
    COST --> COMP & BRIDGE
    SETTINGS --> COMP & BRIDGE
    COMP --> BRIDGE
```

- **화면 간 직접 참조 금지**: `inbox-ui`, `cases-ui`, `hub-ui`, `seats-ui`, `releases-ui`, `agents-ui`, `cost-ui`, `settings-ui`는 서로를 Gradle 의존성으로 추가할 수 없습니다. 예컨대 결정 수신함(`inbox-ui`)이나 에이전트 모니터(`agents-ui`)에서 특정 케이스의 상세/스티어링 콕핏(`cases-ui`)으로 이동할 때는 `window.NervConsole` 라우팅 계약(`go`, `openCaseSteer`)만 호출합니다.
- **라이브러리 JAR 소스 포함 규약 (`handbook` #161 회귀 방지)**:
  - `nerv-bridge`와 `ui-components`는 소비 모듈의 `gwtCompile`이 `.gwt.xml`과 `.java` 원본을 클래스패스에서 읽어야 하므로 `jar` 태스크에 `from(sourceSets.main.allSource)`를 포함합니다.
  - 반대로 말단 화면 모듈(`*-ui`)에는 `allSource` JAR 패키징을 넣지 않습니다.

### 2.2 각 화면 모듈의 렌더링 및 데이터 바인딩 구조

모든 화면 진입 모듈(`dev.sayaya.nerv.<screen>`)은 일관된 경량 구조를 따릅니다:
1. **초기 부트스트랩 및 등록**: `EntryPoint.onModuleLoad()`에서 `WindowRenderBridge.register("<screen>", container -> ...)`로 렌더 콜백을 등록해 지연 로드 직후에도 셸이 즉시 마운트할 수 있게 합니다.
2. **타입 안전 MD3 DOM 조립 (`ui-components` `View`)**: 원시 HTML 컨트롤 대신 `sayaya-ui` 래퍼를 감싼 `View.card`, `View.filledButton`, `View.outlinedButton`, `View.assistChip`, `View.externalLinks` 헬퍼와 `textContent` 바인딩으로 XSS 없이 뷰를 선언합니다.
3. **실시간 슬라이스 구독 (`Live.on`)**: 화면을 그릴 때 관심 있는 통합 이벤트 타입만 구독해 제자리 갱신하고, 재렌더나 화면 이탈 시 이전 구독을 해제합니다.

---

## 3. 런타임 핵심 계약: `window` 브리지, `Frame` 마운트, 통합 이벤트 스트림

GWT의 기본 링커(`std` / `IFrameLinker`)는 컴파일된 각 모듈을 **별도의 숨겨진 `0×0 <iframe>` 전역 스코프** 안에서 실행합니다. 따라서 한 모듈의 Java `static` 필드는 다른 모듈에서 절대 보이지 않으며(`null` 또는 별도 인스턴스), 교차 모듈 협력은 반드시 최상위 브라우저 창의 `window`(`domGlobal`) 프로퍼티를 거쳐야 합니다.

### 3.1 `nerv-bridge`의 `window` 전역 슬롯 규약

모든 브리지는 **늦게 로드된 화면 모듈도 즉시 현재 상태를 받도록 마지막 값을 보관/재생(Replay)**합니다.

| `window` 프로퍼티 키 | 생산자 (Owner) | 소비자 | 전달 페이로드 및 역할 |
|---|---|---|---|
| `__nerv_render` | 각 화면 모듈 `Application` | `shell-ui` (`FrameUpdater`) | `Render` 콜백(`Element -> Boolean`). 화면 루트 트리를 셸의 `#nerv-frame` 슬롯 안에 마운트/해제합니다. |
| `__nerv_events` | `shell-ui` (`console.js`) | 전 화면 모듈 | 통합 이벤트 봉투(§3.3)의 `sayaya-rx` `Subject` 핸들. 화면 모듈은 `ui-components`의 `Live.on(handler, types...)`(sayaya-rx `filter`)로 자기 관심 이벤트만 구독합니다(재생 없음 — 누적 상태는 아래 슬라이스가 보관). |
| `__nerv_slice_cases` | `shell-ui` (`console.js`) | `cases-ui`, `agents-ui`, `inbox-ui` | 케이스 요약 슬라이스(`BehaviorSubject`). `case.*`, `hill.*`, `cell.*`, `gate.*`, `evidence.*` 이벤트를 케이스 단위로 접어(`scan`) 마지막 이벤트를 보관합니다. |
| `__nerv_slice_inbox` | `shell-ui` (`console.js`) | `shell-ui` 배지, `inbox-ui` | 미결 결정 카드 슬라이스. `decision.*` 이벤트를 `decision_id` 단위로 접어 보관합니다(open 구독자에게는 `decision.*`가 오지 않으므로 항상 비어 있음). |
| `__nerv_slice_agents` | `shell-ui` (`console.js`) | `shell-ui` 맥박 바, `seats-ui`, `agents-ui` | 대의원 가용 상태 슬라이스. `delegate.*`, `seat.*` 이벤트를 `seat_id`/`delegate` 단위로 접어 보관합니다. |
| `__nerv_stream_status` | `shell-ui` (`console.js`) | `shell-ui` 상태줄, 전 화면 모듈 | 연결 상태(`live`/`resyncing`/`offline`)와 구역. `resyncing`, `offline` 동안 화면은 기존 내용을 유지합니다. |
| `__nerv_zone_context` | `shell-ui` (구역 전환기) | 전 화면 모듈 | 현재 열람 구역 모드(`secure` \| `open`)와 서버가 확인한 세션 열람 권한(`canReadSecure`). |
| `__nerv_go` | `shell-ui` (`Router`) | 전 화면 모듈 | Clean URL 경로 이동(`go("/work/cases/CASE-18")`, `go("/inbox?focus=dec_20261128_002")`). |
| `__nerv_labels` | `shell-ui` (`console.js`) | 전 화면 모듈 (`ui-components` `Labels.t(key, fallback)`) | 현재 로케일의 병합 언어팩(동결 객체). 언어를 바꾸면 새 팩으로 교체하고 현재 화면을 다시 그립니다(§3.4). |

### 3.2 두 가지 필수 DOM 불변식 (`handbook` 실전 회귀 방지 규칙)

1. **`Application.onModuleLoad()`에서 `body().add()` 직접 호출 금지**:
   전역 레이아웃(`body { position: fixed; inset: 0 }` + `#nerv-shell { height: 100dvh }`) 위에서 개별 모듈이 `body()`에 직접 요소를 붙이면 셸 뒤쪽이나 뷰포트 바깥(`y = 100dvh`)으로 밀려 화면이 백지처럼 보이는 회귀가 발생합니다. 모든 화면 모듈은 반드시 `WindowRenderBridge.next(frame -> { frame.appendChild(root); return true; })`를 통해서만 마운트합니다.
2. **GWT 모듈 `rename-to` 이름과 DOM 요소 `id` 충돌 금지**:
   GWT는 숨겨진 실행용 `<iframe>`에 `<module rename-to="...">`와 동일한 `id`를 부여합니다. 따라서 모듈 `rename-to` 값(`shell`, `inbox`, `cases`, `hub`, `seats`, `demo`)을 HTML 컨테이너 `id`로 재사용하면 `getElementById`가 `<iframe>`을 집어 옵니다. 모든 화면 컨테이너는 `nerv-inbox-view`처럼 접두사가 붙은 고유 ID와 테스트 전용 CSS 클래스(`.nerv-inbox-card`, `.nerv-inbox-btn-approve`)를 사용합니다.

### 3.3 통합 이벤트 스트림 (`handbook` 패턴, WebSocket + `sayaya-rx`)

`handbook`의 `WorkspaceEventListener`처럼 **셸 하나가 서버 연결 하나를 소유하고, 타입이 붙은 도메인 이벤트를 받아 화면 모듈에 전파**합니다. 서버 구현은 `internal/adapter/web/stream.go`, 셸은 `shell-ui/src/main/webapp/console.js`, 화면 모듈 헬퍼는 `ui-components`의 `Live`입니다.

#### 3.3.1 이행 현황

| 항목 | 이전(SSE) | 현재 구현 |
|---|---|---|
| 전송 | `GET /api/events` SSE, `fetch` 스트림(`X-Nerv-Token` 헤더) | `GET /api/stream` WebSocket, 탭당 1개. 셸은 더 이상 `/api/events`를 열지 않음 |
| 감시 범위 | 전역 원장만 1초 주기 조회 | 전역 원장 + **케이스 원장**(`ListCases`로 새 케이스도 감지). 같은 구역의 연결은 변경 감시를 공유한다. 서버 내부 알림과 파일시스템 이벤트로 CLI 및 실행 엔진의 변경을 감지한다 |
| 메시지 | `ledger` 원문, `inbox.changed`, `state.changed` 신호 | 구역 투영/허용 키만 담은 통합 이벤트 봉투(§3.3.3) |
| 화면 반영 | 신호마다 메뉴/현재 화면 재조회 | 현재 화면과 관련된 이벤트만 묶어 조용히 재조회 + 수신함 카드 제자리 제거/케이스 카드 표식(§3.3.5) |

레거시 `/api/events` SSE 엔드포인트는 완전히 제거되었으며, 웹 콘솔과 서버 모두 단일 `/api/stream` WebSocket만 실시간 채널로 사용합니다.

#### 3.3.2 연결/인증

- **티켓 인증**: 브라우저 `WebSocket`은 사용자 지정 헤더를 붙일 수 없으므로, 셸이 먼저 `POST /api/stream/ticket?zone=`(기존 `X-Nerv-Token` 인증, 열람자 토큰도 허용)으로 **수명 30초(`Config.StreamTicketTTL`)/일회용 티켓**을 받고 업그레이드 쿼리(`?ticket=`)로 제출합니다. 티켓은 권한과 구역에 묶이며, 열람자는 `secure` 티켓을 받을 수 없습니다(403). 세션 토큰은 URL에 싣지 않습니다. 티켓은 성공 여부와 무관하게 한 번 제시되면 소진됩니다.
- **업그레이드 검사**: 기존 `Host` 허용목록에 더해, `Origin` 헤더가 **반드시 있고** 요청 `Host`와 같은 출처여야 합니다(교차 사이트 WebSocket 하이재킹 방지). 누락/타 출처는 403, 누락/재사용/만료 티켓은 401입니다.
- **단방향 원칙**: 상태 변경은 계속 REST로만 합니다. 서버가 해석하는 클라이언트 프레임은 연결 직후(5초 안) 보내는 `resume` 하나이며, 수신 프레임은 4KB로 제한합니다. 구역 전환은 새 티켓으로 재연결합니다.
- **연결 관리**: 서버는 25초마다 ping을 보내고 60초 동안 pong이 없으면 끊습니다. 동시 연결 상한은 `MaxSSEClients`(기본 16)와 같은 값을 별도 카운터로 적용합니다. 끊기면 셸이 지수 백오프(1s→15s)로 재연결합니다.

#### 3.3.3 통합 이벤트 봉투

```json
{"stream": "case:CASE-18", "seq": 42, "type": "hill.moved", "zone": "secure", "case_id": "CASE-18", "ts": "2026-11-28T17:10:00+09:00", "data": {"from": "cell_running", "to": "gate_checking"}}
```

- `type`은 **원장 이벤트 이름을 그대로** 씁니다([CONTRACTS.md](CONTRACTS.md) §1.1, §1.2). 제어 프레임은 `stream.ready`(재전송 완료, `cursors` 포함), `stream.resync`(재전송 한도 초과 또는 가시성 변경), `stream.output`(구역별로 병합된 에이전트 실시간 출력 갱신 알림, 실행 중 출력만 바뀌면 권한 범위 안의 실행 ID와 정제된 최신 출력 꼬리 `tails`를 전송하고, 실행 시작·종료나 이력 변경 시에는 재조회를 요청) 세 가지입니다.
- `stream`, `seq`는 원장 스트림(`global:secure`, `global:open`, `case:<id>`)과 그 안의 단조 증가 번호입니다.
- `data`는 허용목록(`streamDataKeys`: `from`, `to`, `state`, `task_id`, `passed`, `decision_id`, `kind`, `risk_tier`, `selected_option`, `artifact_uri`, `seat_id`, `delegate` 등)에 든 **문자열/숫자/불리언 값만** 담습니다. 사유/헤드라인/답변/Pact 본문 같은 자유 텍스트는 보내지 않으며, 화면은 구역 투영된 REST로 해당 항목을 다시 받습니다.
- **구역 규칙**: `secure` 구독자는 모든 스트림을, `open` 구독자는 `global:open`과 `case.opened`가 `open`인 케이스 스트림만 받습니다. `open` 구독자에게는 `decision.*`, `pact.*` 이벤트를 **케이스 구역과 무관하게 일절** 보내지 않습니다. open 케이스 안에서도 `task_id`가 있는 이벤트는 그 태스크가 최신 Pact의 open 투영(`projectPactForZone`)에 있을 때만 보냅니다. 이 판정은 `GET /api/cases`와 같은 함수(`openVisibleTaskIDs`)를 씁니다. `task_id` 없는 `cell.*`, `gate.*`, `evidence.*`는 통합 관문(`scope=integration`)을 빼고 막고, `receipt_id`는 open 구독자에게 보내지 않습니다.

**릴리즈 PR 갱신**. GitHub 커넥터가 서명과 저장소를 확인하고 호스트가 재전송 검사를 마치면 선택적 `port.PullRequestChangeSource` 계약으로 변경된 PR 번호 또는 커밋 SHA를 전달합니다. `pull_request`, `workflow_run`, `check_run`, `check_suite`, `status`를 처리합니다. 현재 구현은 내장 커넥터에 적용되며 외부 WASI 플러그인의 HTTP 수신 기능은 필요하지 않습니다.

호스트는 활성 릴리즈의 연결과 권한을 다시 확인하고 해당 PR과 CI만 조회합니다. 머지된 PR은 실제 릴리즈 브랜치에 포함됐는지 확인합니다. `pr_report.branch_head_sha`는 조회 시점의 브랜치 끝을 표시합니다. 배포 후보 고정값과 승인·머지 조건은 기존 절차에서 관리합니다. 셸은 현재 구역·워크스페이스·릴리즈에 해당하는 `release.pr.changed`를 받으면 `async=1`로 화면을 다시 읽습니다. 이벤트는 재생되지 않으므로 재연결 시와 릴리즈 화면이 표시된 동안 45초마다 캐시를 대조합니다.

**측정**. 브라우저에서 `performance.getEntriesByName("nerv.release.pr.paint").at(-1)?.detail`로 최근 변경의 공급자 시각(`provider_at`), 서버 수신(`received_at`), 캐시 반영(`applied_at`), 렌더 후 두 번째 애니메이션 프레임(`displayed_at`, 표시 시각 근사)을 확인합니다. 여러 변경을 합치거나 공급자 시각이 없으면 `provider_at`은 생략합니다. 서버와 브라우저 시계 차이를 고려하세요.

저장소 루트에서 `go test -race -count=3 -run '^TestReleasePRChange$' -v ./internal/adapter/web`로 PR 1개와 26개의 전체 조회 및 이벤트 갱신을 비교합니다. 모의 API는 호출마다 4ms를 기다리며 전체 조회 시간에는 캐시 만료 대기가 포함되지 않습니다. 콘솔 빌드 후 `clients/web/ui/test`에서 `node release-pr-events.cjs`로 모의 스트림의 자동 표시와 오래된 응답 차단을 검사합니다.

#### 3.3.4 재연결과 누락 방지

- 셸은 스트림별 마지막 적용 `seq`를 기억하고, 연결 직후 `{"op":"resume","after":{"case:CASE-18":42,...}}`를 보냅니다. 서버는 그 이후 이벤트를 재전송하고 `stream.ready`를 보낸 뒤 실시간 이벤트를 이어 붙입니다. `after`에 없는 스트림은 현재 끝에서 시작합니다(새 케이스는 `case.opened`부터). 첫 연결을 포함해 `stream.ready`를 받을 때마다 셸은 서버가 확정한 최신 `cursors`로 로컬 커서를 덮어쓰고(사라진 키 제거 포함) 현재 화면을 조용히 다시 조회합니다. 초기 REST 조회와 서버의 스트림 시작 위치 사이에 생긴 변경이나 500건 초과 `stream.resync` 이후의 커서 불일치를 남기지 않기 위해서입니다.
- 한 스트림의 재전송분이 500건을 넘거나 구독자가 더 볼 수 없는 스트림을 `resume`하면 서버는 `stream.resync`를 보낸 뒤 `stream.ready`에 최신 `cursors`를 실어 보냅니다. 셸은 이를 받으면 현재 화면을 REST로 다시 조회하고 최신 커서로 동기화합니다.
- `resume` 프레임이 3.5KB(서버 수신 한도 4KB 아래)를 넘거나, 커서를 담은 직전 시도가 `stream.ready` 전에 닫혔으면 셸은 커서를 비우고 빈 `resume`으로 다시 연결한 뒤 REST로 재동기화합니다. 케이스가 많아도 재연결이 같은 크기로 계속 실패하지 않습니다.
- 같은 `(stream, seq)`는 한 번만 발행합니다(중복 재전송 무해).

#### 3.3.5 `sayaya-rx` 처리 파이프라인

```mermaid
flowchart LR
  WS["WebSocket 프레임"] --> DEDUP["(stream, seq) 중복 제거"]
  DEDUP --> HUB["__nerv_events Subject"]
  HUB --> SLICES["__nerv_slice_* BehaviorSubject"]
  HUB --> REFRESH["관련 이벤트 auditTime(250) 후 조용한 재조회"]
  HUB --> LIVE["화면 모듈 Live.on 제자리 갱신"]
```

- **허브**: 셸이 벤더링된 `rxjs.umd.min.js`(SRI 고정, `VENDOR_LOCK.json`)의 `rxjs.Subject`로 봉투를 발행하고 `window.__nerv_events`에 올립니다. sayaya-rx는 전역 `rxjs` 네임스페이스에 네이티브 바인딩하므로 GWT 화면 모듈이 같은 객체를 sayaya-rx `Observable`로 구독합니다.
- **슬라이스**: `filter(type)` → `scan`(키별 접기)으로 만든 `BehaviorSubject`라 늦게 로드된 모듈도 구독 즉시 누적 값을 받습니다. 로그아웃/세션 만료/로그인/구역 전환 때 셸이 `resetLive()`로 모든 슬라이스의 누적 상태와 연결 상태를 비웁니다. 같은 탭에서 열람자로 다시 로그인해도 이전 세션의 케이스/결정/좌석 ID가 남지 않습니다.
- **탐색과 라이브 재조회의 경합**: 탐색 렌더가 진행 중일 때 라이브 재조회가 그 렌더를 대체하면, 대체한 렌더가 탐색의 전환 모션(`depth-down`, `lateral-*`)을 이어받습니다.
- **조용한 재조회**: 화면별 관련 이벤트(예: 수신함은 `decision|pact|artifact`, 케이스는 `case|hill|cell|gate|evidence|decision|pact`; `decision.*`는 배지 때문에 모든 화면)만 `auditTime(250)`으로 묶어 한 번만 `silent refresh`합니다. 반출 승인은 결정 해소 뒤 공개본을 게시하므로 수신함은 `artifact.*`도 관련 이벤트로 봅니다.
- **제자리 갱신**은 현재 경로·구역·언어가 같은 동안 적용됩니다. 화면 모듈은 카드와 패널의 키 및 렌더링에 사용한 값을 셸에 전달합니다. 입력이 동일하면 기존 DOM과 리스너를 유지하고, 목록에서 사라진 패널은 정리합니다. 케이스 상세에서는 실행 ID별로 출력 본문을 갱신하며 다른 폼을 편집하는 동안에도 새 출력을 표시합니다. 수신함은 결정 해소 뒤 서버가 게시 재시도를 요청하는 경우 해당 카드를 계속 표시합니다.
- **연결 상태**: `__nerv_stream_status`를 상태줄과 연동하고, `resyncing`, `offline` 동안 기존 화면을 지우지 않습니다.

#### 3.3.6 데모와 검증

- **정적 데모**(`demo-mock.js`): 가짜 티켓 발급과 가짜 `WebSocket`(같은 구역 규칙)을 제공하고, 7초마다 CASE-21/CASE-09 진행과 대의원 회복을 발행하는 **시뮬레이터**(`window.__nervDemoTick`)로 실시간 관제를 보여 줍니다. 사용자 결정/질의/보관함 정리도 실제 원장 이벤트 이름으로 발행합니다.
- **서버 테스트**(`stream_test.go`): 다른 작성자의 케이스 원장 변경 실시간 수신과 자유 텍스트 제외, 연결 후 생긴 케이스 감지, open 구독자의 secure/`decision.*` 차단, `Origin` 누락/타 출처/재사용/만료/누락 티켓 거부, `resume` 재전송과 `stream.resync`, open 케이스 안 secure 태스크 이벤트 차단, 4KB를 넘는 `resume` 거부와 빈 `resume` 복구.
- **브라우저 회귀**(`console.cjs`): CLI가 다른 프로세스에서 케이스 원장에 결정을 기록하면 새로고침 없이 화면에 나타난다, 콘솔이 `/api/events` 요청을 하지 않는다, open 열람자 프레임에 secure 케이스/`decision.*`가 없다, 같은 탭에서 로그아웃 후 열람자로 다시 로그인하면 슬라이스에 이전 secure ID가 없다, 탐색 전환 모션이 라이브 재조회에 묻히지 않는다. `routeWebSocket`으로 실제 스트림을 중계해 확인하는 항목도 있다. 첫 `stream.ready` 직후 현재 화면 REST 재조회가 일어나는지, 커서 300여 개를 주입한 재연결에서 빈 `resume` → `stream.ready` → REST 재동기화로 이어지는지, `ready` 전에 거부된 resume 다음 시도가 빈 `resume`으로 복구되는지, 4KB 이상 resume이 한 번도 나가지 않는지를 본다.
- **남은 목표**: `resync` 시 해당 슬라이스만 재스냅샷, 재조회 없이 슬라이스만으로 화면 렌더, 에이전트/좌석 화면의 제자리 갱신, 브라우저 수준 서버 재시작 `resume` 회귀.

#### 3.3.7 서버 주도 메뉴 (`/api/menus`)

- 클라이언트가 임의로 가상 메뉴(Synthetic Menu)를 조합하지 않습니다. `shell-ui`는 초기 부트스트랩 시 Go BFF의 `GET /api/menus` 응답(현재 활성 구역과 초기 설정 상태에 따라 허용된 진입점/미결 건수 포함)을 받아 내비게이션 레일을 구성하고, 이후 미결 건수 배지는 `inbox` 슬라이스로 갱신합니다.


### 3.4 다국어(i18n) — `handbook` 언어팩 방식

- **사전 위치**: 각 모듈의 `src/main/i18n/language.<locale>.json`(현재 `ko`, `en`). 키 접두어는 모듈별입니다(`shell.*`, `menu.*`, `inbox.*`, `cases.*`, `view.*` 등).
- **병합**: Gradle `mergeI18n`이 모든 모듈의 사전을 `build/console/i18n/language.<locale>.json`으로 병합합니다(`assembleConsole`이 의존). **로케일 간 키 집합이 다르거나 같은 키가 모듈마다 다른 값이면 빌드가 실패**하므로 번역 누락이 배포되지 않습니다.
- **로드/공유**: 셸이 시작 시 저장된 선택(`localStorage nerv.lang`) 또는 브라우저 언어(`en*`이면 `en`, 그 밖에는 `ko`)로 팩을 받아 `window.__nerv_labels`에 올리고 `<html lang>`을 맞춥니다. 정적 문구는 `data-i18n`, `data-i18n-label`, `data-i18n-placeholder`, `data-i18n-aria-label` 속성으로, 셸 동적 문구는 `t(key, fallback, vars)`로, GWT 화면 모듈은 `Labels.t(key, fallback, args…)`로 읽습니다.
- **대체 규칙**: 모든 조회는 한국어 원문을 대체값으로 들고 있으므로 팩을 못 받거나 키가 없어도 화면이 비지 않습니다.
- **언어 전환**: 로그인 화면과 툴바의 sayaya-ui 언어 선택(`md-outlined-select.lang-select`)으로 바꾸면 팩을 교체하고 메뉴/현재 화면을 새로고침 없이 다시 그립니다.
- **번역하지 않는 것**: 서버/원장에서 온 데이터(케이스 헤드라인, 결정 근거, 에이전트 답변 등)와 서버로 보내는 값(롤백 사유 등)은 번역하지 않습니다. 메뉴 제목은 서버 값 대신 `menu.<id>` 키를 우선하고, 키가 없으면 서버 제목을 씁니다.

### 3.5 sayaya-ui 컴포넌트 사용 규약

대응 컴포넌트가 있는 곳에는 기본 HTML 컨트롤을 쓰지 않습니다(§2 기술 스택 표).

| 용도 | 컴포넌트 |
|---|---|
| 세션 토큰/질의 입력 | `md-outlined-text-field` |
| 구역/언어/질의 대상 선택 | `md-outlined-select` + `md-select-option` |
| 좌측 내비게이션 레일, 모바일 바, 구획 분리 | `md-navigation-rail` + `md-navigation-rail-item` (`#railNav` + `#railMenu` 5획 버거 플로팅 드로어, `#scrim`), `md-navigation-bar` + `md-navigation-tab` (`#railBar` 모바일 하단 바), `md-list` + `md-list-item`, `md-divider` |
| 주 카드, 하위 태스크/마일스톤 카드 | `md-outlined-card` (`View.card`/`cardIn`), `md-filled-card` (`View.subCardIn`) |
| 외부 트래커 링크, 파이프라인 이동, 계보 점프 | `md-assist-chip` (`md-chip-set`, 외부 링크는 `href` + `target="_blank"`) |
| 질의 프롬프트 제안, 산출물 상태 필터 | `md-suggestion-chip` (`.preset-chip`), `md-filter-chip` (`.hub-filters`) |
| 버튼 위계 (주, 대안/전송, 보조, 저강조) | `md-filled-button`, `md-filled-tonal-button`, `md-outlined-button`, `md-text-button` |
| 대기 진행률, 아이콘 툴팁, 완료 알림, 확정 모달 | `md-linear-progress`, `md-tooltip`, `md-snackbar`, `md-dialog[type="alert"]` |
| 아이콘 시스템 (`slot="icon"`, `slot="leading-icon"`, `slot="start"`) | Font Awesome Pro+ 7.3.1 SVG (`vendor/fontawesome/{sharp-regular,sharp-solid,brands}/*.svg`, `ui-components` `Icons.java`) |

표/SVG 흐름도/접이식 근거(`details`)처럼 sayaya-ui에 대응 컴포넌트가 없는 요소만 기본 HTML로 남깁니다. 폼 값은 `View.fieldValue`/`setFieldValue`로 읽고 씁니다. 내비게이션 레일은 비활성 항목에 `sharp-regular`, 활성 항목(`[aria-current="page"]`)에 `sharp-solid` 채움 SVG를 짝지어 표시하며, 외부 트래커 링크 칩(`.ext-link`)은 프로바이더별 브랜드/전술 SVG(`github`, `gitlab`, `jira`, `slack`, `sentry`, `linear`, `alertmanager`)를 렌더링합니다.


### 3.6 다크/라이트 테마 — `handbook` color-theme 방식

- **상태**: `<html color-theme="light|dark">`. 사용자가 고른 값은 `localStorage nerv.theme`에 저장하고, 저장된 값이 없으면 속성을 비워 CSS가 OS의 `prefers-color-scheme`를 따릅니다.
- **팔레트**: 기본 NERV 관제실 레이어는 다크(검정/주황)입니다. 라이트 테마는 같은 각진 관제실 구조(해저드 줄무늬/주황 모서리 브래킷)를 유지하면서 차가운 슬레이트 바탕(`surface: #f4f6f9`), 순백색 카드 표면(`surface-container-low/lowest: #ffffff`, `surface-container: #eef2f6`, `outline-variant: #cbd5e1`), 고대비 전경(`on-surface: #111827`, `on-surface-variant: #475569`)과 선명한 시맨틱 강조색(주황 `#b84200`, 적 `#be123c`, 녹 `#116e3a`, 황 `#925000`)을 적용합니다. `console.css`의 라이트 테마 블록이 `:root[color-theme="light"]`와 `@media (prefers-color-scheme: light) { :root:not([color-theme]) }`에 동일 토큰을 부여합니다.
- **컴포넌트 호스트 단일 윤곽선, 패딩 보존, 아이콘 비례 통일 불변식**: `md-outlined-card`, `md-filled-card`, `md-assist-chip`, `md-*-button`, `nav md-list-item` 호스트 요소에는 자체 `background`, `border`, `outline`을 덧입히지 않으며, 특히 `md-*-button` 호스트에 `padding: 0`을 선언하지 않고 `--md-*-button-leading-space` / `--md-*-button-trailing-space` 토큰으로만 여백을 조정합니다(`@material/web` 버튼은 `:host`의 `padding-inline`으로 내부 여백을 잡으므로 `padding: 0`을 주면 여백이 무너짐). 또한 텍스트 필드/셀렉트/아이콘 버튼/칩/인라인 배지의 SVG 아이콘은 `--md-outlined-text-field-leading-icon-size`, `--md-outlined-select-text-field-leading-icon-size`(`18px`, 모바일 `16px`), 버튼(`16px`), 칩(`15px`), 인라인 메타(`14px`)로 규격화해 데스크톱과 모바일 뷰포트 모두에서 종횡비 왜곡 없이 일정한 시각 밀도를 유지합니다. `@material/web`이 호스트 `aria-current`를 `data-aria-current`로 위임하므로 활성 메뉴 선택자는 `:is([aria-current="page"], [data-aria-current="page"])`로 매칭합니다.
- **대비**: 두 테마 모두 본문/보조 텍스트/강조색(주황/적/녹/황)/주 버튼 글자가 WCAG AA 4.5:1 이상이며, 브라우저 회귀(`console.cjs`)가 이를 실측해 확인합니다.
- **전환 UI**: 로그인 화면과 툴바의 sayaya-ui `md-icon-button.theme-toggle`(해/달 SVG). 접근성 이름은 다음 모드 안내(`theme.switch_to_dark` / `theme.switch_to_light`, ko/en)이며 언어를 바꾸면 함께 갱신됩니다.
- **범위 밖**: 데모 전용 상단 배너(`demo.css`)는 "가짜 데이터" 경고라 테마와 무관하게 어두운 띠로 둡니다.

---

## 4. 화면별 상세 설계 및 보안 구역(`Zone`) 반영

### 4.1 `inbox-ui` — 관리자 결정 수신함

[CONTRACTS.md](CONTRACTS.md) §1.2, §5.1의 13종 결정 카드(`case_propose`, `pact_ratify`, `declassify`, `provision_seat`, `budget_tripped`, `retries_exhausted`, `contest`, `contract_retire`, `untaint_approve`, `tainted_merge_approve`, `deploy_approve`, `milestone_waive`, `delegate_failover`)와 3단계 위험 등급 배지(`low`/`medium`/`high`)를 렌더링합니다. `deploy_approve`·`milestone_waive`는 특정 케이스(`case_id`) 없이 릴리즈(`ref_id`) 단위로 표시되며 카드 헤더 클릭 시 해당 릴리즈/마일스톤으로 바로 이동합니다.
- **카드 종류별 전용 뷰**:
  - `case_propose` (케이스 제안): 유입된 이슈 요약, 자동 배정된 케이스 ID 및 한도, 추천 컴패니언을 보여주며, 관리자가 카드 내부에서 목표·담당 컴패니언·시간 한도를 인라인 편집한 뒤 확인 버튼 한 번(`resolveQuick`)으로 케이스 개설 및 이슈 연결(`admit_case`) 또는 기존 케이스 병합(`merge_case:<ID>`)을 즉시 확정합니다.
  - `pact_ratify`: 영향 반경(`blast_radius`, 롤백 방식), 고정된 `pact_sha256`, 선언된 결정 의존 노드(`decisions[]`), 허용목록 러너 목록, Stage 0/2 예측 배지를 함께 제시합니다.
  - `provision_seat`: 요청된 `Archetype`, 대상 `Zone`, 허용 `tool_presets`, 연결할 `EndpointProfile` 검증 상태를 한눈에 보여주고 원클릭 승인합니다.
  - `declassify` (`secure → open` 반출 심사): 원본과 공개본의 64자리 원시 `SHA-256` 해시는 서버가 내부 고정/대조하고 화면에는 `무결성 고정됨` 상태와 원본 URI, 게시 위치, 공개 파생본 전문(`pre`, `textContent` 전용)만 깔끔하게 제시합니다. 고위험(`risk_tier=high`) 승인은 관리자가 검증 근거 게이트(`details.evidence-gate`)를 열람해 서버로부터 일회용 열람 토큰(`POST /api/decisions/evidence` → `evtok_*`)을 발급받아야만 활성화되며, 화면 진입 시 근거 게이트를 기본 펼침 처리하고 자동으로 `evtok_*`를 발급해 불필요한 클릭 마찰을 줄입니다(`CASE-182`).
  - **자족적 맥락 브리핑 (`decision_contexts`, `CASE-183`)**: 수신함 결정 카드는 별도 화면으로 이동하지 않고도 판단할 수 있도록 서버가 조립한 연관 맥락(`decision_contexts`: 케이스 목표·단계·보호 경로, 릴리즈 버전·스테이지·후보 SHA·포함 케이스·마일스톤 통과 현황, 반출 대상 산출물 요약 등)을 카드 내부에 구조화 브리핑으로 함께 표시합니다.
- **조작 분리와 결정 전 담당자 질의 (`decision.inquired`), 외부 자료 연결**: 카드 고유 선택지(`approve_options` 허용목록 기반)와 하단 공통 제어 버튼(`결정 보류`, `케이스 중단`)을 분리하며, 케이스 헤더에는 연관된 외부 이슈/PR 링크(`.ext-links` / `a.ext-link`, `↗ GitHub #142` 등, `target="_blank" rel="noopener noreferrer"`)를 함께 표시해 원본 티켓/코드 변경을 새 탭에서 바로 대조할 수 있습니다. 선택지 위에는 **결정 전 담당자 질의 스레드(`.inquiry-box`, `참고용, 승인 근거 아님`)**를 배치하며, 에이전트 자유 산문 답변(`delegate_consult`)은 `에이전트 답변, 검증 안 됨` 경고 배지와 함께 고위험 카드에서 기본 접힘(`details.inquiry-collapse`) 상태로 격리됩니다.

### 4.2 `cases-ui` / `agents-ui` — 단계 파이프라인, 스쿼드×팀 2차원 격자, 칸반, 계층 전환 모션

내부 설계 은유(`오르막`/`내리막`/`정점`, 종 모양 곡선)를 제거하고 **`접수, 원인 분석` → `계획 수립` → `승인 대기` → `격리 실행, 검증` → `통합, 완료`** 직선형 단계 파이프라인으로 표시합니다.
- **전체 케이스 진행 단계 파이프라인 (`stagePipeline`)**: 5개 실무 단계별로 현재 머물러 있는 케이스 건수와 클릭 가능한 케이스 칩(지연/차단 경보 강조)을 가로 흐름으로 보여주며, 개별 카드에는 5단계 진행 스텝 바(`stageStepper`)와 연결된 외부 트래커/PR 링크(`.ext-link`)를 표시합니다.
- **무깜빡임 실시간 반영, 카드 생명주기·FLIP 모션 및 깊이/관계 전환 애니메이션 (`CASE-191`, `196`, `197`, `198`, `200`)**:
  - `/api/stream` 통합 이벤트 수신 시 관련 이벤트를 묶어 백그라운드에서 조회하고 변경된 패널과 실행 출력을 제자리에서 갱신합니다(§3.3.5). 이미 마운트된 화면의 실시간 갱신에서는 신규 카드에 `.nerv-card-entering`, 상태 변경 카드에 `.nerv-card-updated`, 칸반 레인 간 이동 카드에 경량 FLIP(`240ms cubic-bezier(0.2, 0, 0, 1)`) 모션을 적용합니다(`prefers-reduced-motion: reduce` 시 즉시 비활성화).
  - 제거되는 카드의 실제 DOM 노드는 `#nerv-view`에서 즉시 제거해 셀렉터·접근성 정합성을 0ms로 유지하고, 시각 전용 복제본(`.nerv-card-leaving-ghost`)을 `document.body` 고정 레이어에 `inert`·`aria-hidden="true"` 및 `id`/`name`/`data-*` 식별 속성 제거(`stripGhostIdentity`) 상태로 올려 `160ms` 퇴장 애니메이션 후 정리합니다.
  - 리프레시 재렌더 블링크와 드롭다운 좌표 어긋남(영구 `transform` 컨테이닝 블록 잔존)을 막기 위해 진입 애니메이션은 모두 `animation-fill-mode: backwards` + `to { transform: none; }` 및 일시 트리거 클래스(`.dock-msg.is-entering`, `details.nerv-details-opening[open]`, `.rel-pipe-detail.is-entering`)로만 1회 재생합니다.
  - 사용자 탐색 시에는 좌측 레일 동위 이동(`lateral-next`/`lateral-prev`)과 상위 목록 ↔ 상세 드릴다운(`depth-down`/`depth-up`, View Transitions API 및 계층 브레드크럼 연동)을 구분해 무엇이 어떤 깊이로 전환되는지 시각적으로 전달합니다.
- **업무 탐색**은 `/work`에서 시작한다. 케이스, 루틴, 실행 이력 탭은 각각 `/work/cases`, `/work/routines`, `/work/runs`를 사용한다. 컴패니언 상세의 업무 탭도 같은 목록에 담당자 조건을 적용한다. `/cases`와 `/routines?run=…` 링크는 [업무 조회와 실행 경계](ADR-916-work.md)에 따라 기존 대상을 유지한다.
- **컴패니언 업무 현황**은 `AgentsWorkloadMatrix`에서 제공한다. 케이스 목록은 담당자와 배정 동작을 카드에 유지한다.
- **단계별 칸반 보드와 케이스 상세**. 데스크톱과 모바일 모두 대기 및 준비, 에이전트 자율 수행 중, 관리자 확인 및 조율, 완료 및 종결 순서로 레일을 세로 배치한다. 각 레일에서 카드를 가로로 탐색한다. 카드 제목(`h2.card-link-title`)과 케이스 코드(`code.card-link-code`, 키보드 `Enter`/`Space` 지원) 또는 `상세 보기` 버튼을 누르면 즉시 케이스 상세(`/work/cases/<id>`)로 진입합니다.
  - **다중 이슈 묶음 배정 및 에이전트 댓글 종결 (`details.issue-triage-panel`)**: `/work/cases` 상단 트리아지 패널에서 인입된 여러 이슈를 다중 선택해 새 케이스로 묶어 발행하거나 진행 중인 케이스에 일괄 배정(`POST /api/issues/triage`)할 수 있습니다. 케이스 없이 종결할 수 있는 중복/불필요 이슈나 검증이 완료된 이슈는 담당 좌석이 종결 댓글을 작성해 닫을 수 있으며(`POST /api/issues/{id}/close`, 외부 트래커 이슈 및 GitLab MR 닫기 연동 지원), 아직 조사 중인 미검증 이슈는 `completed` 종결이 차단되어 릴리즈 검증 조건 우회를 막습니다.
  - **결정 전 에이전트 수신 요청 및 최근 출력 열람과 개입/스티어링 동선 (`#case-steering-cockpit`, `#case-agent-output-feed`, `.case-output-preview`, `.agent-recent-output`)**: 관리자가 에이전트가 **무엇을 요청받았고(`받은 요청`: `request_summary`, `request_prompt`) 그에 대해 지금 무엇을 출력하고 있는지(`최근 출력`: `latest_output`, `excerpt`)** 함께 읽어야 이탈 여부를 판단해 간섭할 수 있으므로, 세 화면 모두에 요청-출력 쌍 뷰어와 직통 제어기를 배치했습니다. ① `/work/cases` 칸반 카드에는 `받은 요청` 한 줄과 `최근 출력` 핵심 줄 미리보기(`.case-output-preview`), **`개입 / 스티어링`** 바로가기 버튼(`.case-steer-shortcut-btn`)을 표시하고, ② `/work/cases/<id>` 최상단 **결정 전 실시간 개입 및 스티어링 콕핏** 상단에는 가동 프로세스 및 최근 조사/실행/중단 턴의 `받은 요청`(`전달된 요청 전문 펼치기` 포함)과 `최근 출력`(3~4줄 요약 + `최근 출력 전문 펼치기` `details.agent-output-expand`, `에이전트 출력 원문, 미검증` 배지)을 나란히 제시한 뒤 그 아래 이탈 교정 프리셋 칩 3종, 좌석/세션 선택, `Role Dossier` 상시 고정 체크박스(`#steer-pin-dossier`), 3가지 실행 모드(`방향 교정 지시 전달` `nudge`, `중단 후 방향 재설정` `interrupt_and_steer`, `즉시 일시중단` `interrupt` — `POST /api/cases/{id}/steer`, 독립 `steering` 락 사용)를 배치했으며, ③ `/agents` 런타임 카드에도 대의원별 `받은 요청`과 `최근 출력`(`.agent-recent-output`), **`방향 개입`**, **`즉시 중단`** 버튼을 함께 제공합니다. `secure` 케이스 또는 `secure` 좌석/태스크의 요청과 출력은 `open` 구역 열람자에게 절대 노출되지 않습니다.
  - **실행 제어, 한 줄 하단 액션 바 및 세로 의존성 그래프**: 상세 화면에서는 연결된 외부 이슈/PR 바로가기 링크, `secure` 관리자 전용 케이스 실행 제어 패널(읽기 전용 격리 원인 조사 `POST /api/cases/{id}/investigate`, `Pact` JSON 검증 및 비준 상정 `POST /api/cases/{id}/pact/submit`, 비준 확정 `POST /api/cases/{id}/pact/ratify`, `-enable-execution` 기동 시 격리 셀 실행 `POST /api/cases/{id}/run`), 위에서 아래로 진행되는 `Pact` 태스크/결정 세로 의존성 방향 그래프(`FlowGraph`), 태스크 실행 칸반 보드를 함께 렌더링합니다. 개요 탭 하단에는 `← 목록으로`, `수행 맡기기(#solve-case-btn)`, 보호 경로 상태 배지/요청 버튼(`.case-protected-pill` / `#request-protected-paths-btn` / `#pending-protected-paths-btn`)을 한 줄 액션 바(`.case-solve-actions`)로 정렬해 좁은 폭(우측 독 열림·모바일)에서도 깨지지 않게 표시합니다.

### 4.2.1 전역 에이전트 독 (`shell-ui` Agent Dock)
- **실행 중단 (`#dock-stop`, `POST /api/seats/{seatID}/cancel`)**: 독 직접 질의가 진행 중이거나 케이스 실행이 선택된 상태에서는 입력 바에 정지 아이콘 버튼(`#dock-stop`)과 각 진행 중 응답 카드 헤더의 개별 중단 버튼(`.dock-stop-btn`)을 표시합니다. 직접 질의는 `POST /api/seats/{seatID}/cancel`(구역·워크스페이스·사용자별 `dock-u-*` 세션 경계 검증, 대기 큐 요청은 로컬 `AbortController`로 즉시 철회)로 중단하고 부분 출력과 함께 `중단됨` 상태로 기록하며, 케이스 실행은 기존 `POST /api/cases/{caseID}/steer`(`action: "interrupt"`)를 호출합니다.
- **컴팩트 아이콘 버튼 체계**: 독 입력 바(`#dock-stop`, `#dock-send` — 일반 전송/케이스 지시 등록 시 아이콘 동적 전환), 서랍 헤더(`#dock-position`, `#dock-expand`, `#dock-clear`, `#dock-collapse`), 메시지 카드 액션(중단·추가 지시·원문/서식·복사·전체 보고서)을 모두 `title`·`aria-label`을 갖춘 일관된 SVG 아이콘 버튼으로 제공합니다.
- **개별 툴콜/생각 폴드 및 스크롤 안정성**: 각 메시지의 `thinking`/`tool` `<details>` 폴드는 전역 키를 공유하지 않고 메시지별 개별 키(`msg._foldState`)로 열림 상태를 유지하며, 같은 에이전트 화면 이동 및 실시간 DOM 교체 중에도 스크롤 위치가 튀지 않도록 가드합니다.
- **실시간 컨텍스트 압축·서브에이전트·툴콜 파라미터 키-값 표 (`CASE-170`, `CASE-171`, `CASE-176`, `CASE-177`)**:
  - 하네스 내부 컨텍스트 압축이 시작되면 `ActiveRunInfo.Compacting`이 실시간 `/api/stream`으로 전파되어 실행 헤더에 애니메이션 펄스 배지(`.dock-compacting-badge`)를 표시하고, 압축 완료 시 절감량 요약 행(`.dock-compaction-row`)을 타임라인에 기록합니다.
  - Magi(`spawn`/`spawn_all`), Claude(`Task`/`Agent`), AGY(`invoke_subagent`)의 하위 에이전트 호출은 `[subagent:start|done|fail]` 블록으로 정규화되어 실행 중·완료·실패 상태 배지 행(`.dock-subagent-row`)으로 구분 렌더링됩니다.
  - 툴콜(`[tool] <name> | <json>`)은 접힘 상태에서 핵심 파라미터(`path`, `command`, `query`, `url` 등) 1줄 요약을 보여주고, 펼침 시 JSON 객체 전체를 `.md-tool-args-grid` 키-값 표와 결과 블록으로 표시합니다. 또한 스텝별 실시간 사용량(`cache_usage.last_input_tokens`) 갱신 시 턴 종료를 기다리지 않고 도크 컨텍스트 게이지를 즉시 재계산합니다.
- **멀티라인 입력, 모바일 풀스크린 시트 및 UI 가이드 자동 접힘 (`CASE-189`, `192`, `193`, `195`)**:
  - 멀티라인 입력(`#dock-input`) 시 `.dock-bar`(`border-radius: 26px`)와 우측 독 `.dock-form`(`22px`, `align-items: flex-end`)에 고정 곡률과 하단 정렬을 적용해 여러 줄 입력에도 보더 왜곡 없이 전송/중단 버튼이 하단에 고정됩니다.
  - 모바일(`<= 960px`)에서 열린 독은 반오버레이 대신 `100dvh` 풀스크린 시트(`inset: 0`, `safe-area-inset-*` 반영, `.is-opening` `340ms` / `.is-closing` `260ms` 세로 슬라이드)로 전환되며, 접힘 시 우측 하단 플로팅 토글 버튼(`44×44`)을 유지합니다.
  - 모바일·오버레이 독이 열린 상태에서 `nerv_ui_guide`(`attention`/`fill`)가 실행되면 독을 `.is-closing`으로 부드럽게 접고 전환 후 대상 요소를 강조하며, `fill`이 없었던 안내 전용 투어 종료 시 폼 입력 중이 아니면 `.is-opening`으로 자동 복원합니다.
  - **독에서 답변이 왔지만 화면이 강조되지 않을 때** 같은 세션에서 케이스가 실행 중이면 질문이 진행 중인 작업에 전달될 수 있습니다. 실행이 끝난 뒤 해당 워크스페이스의 독에서 다시 요청하세요. 예를 들어 “릴리즈 REL-42의 역병합 제목을 강조해 주세요”에서 REL-42를 실제 릴리즈 ID로 바꿉니다. 강조 표시는 화면 위치만 알려 줍니다. 역병합 완료 여부는 해당 릴리즈의 상태에서 확인하세요.

### 4.3 `hub-ui`, `releases-ui` — 세로 계보 방향 그래프, 반출 기안, 릴리즈 계획 및 관문 제어

- **`hub-ui` 위키 트리 최신순 정렬, 파생/반출 세로 계보 그래프, 반출 기안 (`CASE-161`, `199`)**: 콘솔 구역 스위치에 따라 `/api/secure/hub` 또는 `/api/open/hub`만 호출하며, 백엔드 `ArtifactRecord.PublishedAt`(원장 `ev.TS` 자동 채움)을 기준으로 `/api/hub` 응답과 좌측 위키 트리·홈 폴더 카드·검색 결과·하위 폴더(`릴리즈` 등)를 모두 **최근 업데이트(`published_at`) 내림차순**으로 정렬합니다. 상단에 정본 파생(`derived_from`, 실선)과 반출 공개본(`declassified_from_uri`, 점선 — `secure` 전용)을 위에서 아래로 흐르는 방향 그래프로 그리고, 전체 계보 그래프에서는 과거 릴리즈 산출물 쌍(`releases/*`)을 기본 제외해 핵심 문서 계보 가독성을 유지하며 필요 시 `#hub-lineage-releases-toggle`로 릴리즈 노드 포함 여부를 전환할 수 있습니다. `secure` 관리자 세션에서는 정본 카드 안의 반출 요청 폼을 통해 공개 요약본을 작성하고 결정론적 스캐너 검사 후 결정 수신함에 상정(`POST /api/declassify`)할 수 있습니다.
- **`FlowGraph` 교차 최소화·우회 레인 분리 및 호버 강조 (`CASE-162`, `CASE-164`, `CASE-165`)**: 공통 `FlowGraph` 컴포넌트는 다중 연결 노드의 입·출력 포트를 상대 노드 좌표 순으로 정렬·분산해 선 교차를 최소화하고, 노드 호버/포커스 시 연결된 엣지와 인접 노드만 강조(`.flow-edge-active` / `.flow-node-dim`)합니다. 모바일 세로 1열 배치(`<= 760px`)에서는 우회 엣지를 세로 구간 greedy 패킹(`assignBypassLanes`)으로 서로 다른 X 레인에 분리하고 우측 변 상·하반부로 도착/출발 포트를 분리하며 반복 라벨을 생략합니다. 데스크톱 가로 배치에서도 하단 우회 엣지를 가로 구간 패킹(`assignHorizontalBypassLanes`)과 동적 하단 여백(`bottomExtra`), 라운드 직각 수직 착지 및 급경사 일반 곡선 끝점 직선 착지로 정돈해 화살표 머리 급꺾임을 방지합니다.
- **`releases-ui` 릴리즈 파이프라인 그래프(`.rel-pipe-*`), 모바일 세로 배치, `agent_auto` 양방향 연동 및 배포 관문 제어 (`CASE-190`, `201`, `206`)**: 릴리즈 승격 파이프라인 그래프(`.rel-pipe-columns`, `ReleasePipelineGraph.java`)는 데스크톱에서 가로 단계 흐름을, 모바일(`<= 768px`)에서는 세로 1열 배치(`flex-direction: column`)와 하단→상단 큐빅 베지에 연결선(건너뛰는 단계는 우측 여백 우회선, 리사이즈 시 자동 재계산)을 제공합니다. `1. 피드백 수렴 ↓ 2. 이슈 추적 ↓ 3. 해결 케이스 ↓ 4. 릴리즈 트레인` 4단계 세로 추적 그래프(`trace-graph`), 테스트 마일스톤 관문 칸반(`agent_auto` 배지 및 `.ms-verify-case-link` 검증 케이스 바로가기 포함), 릴리즈 단계별 칸반을 함께 표시합니다. `secure` 관리자 세션에서는 신규 릴리즈 계획 수립(`POST /api/releases`, 검증 전용 케이스 자동 제외), 마일스톤 상태 갱신(`POST /api/releases/{id}/milestones/{ms}`) 및 면제 승인 요청(`POST /api/releases/{id}/request-waive`), 후보 SHA 고정 배포 승인 카드 상정(`POST /api/releases/{id}/request-deploy`), 관문 통과 릴리즈의 운영 배포(`POST /api/releases/{releaseID}/deploy`)와 긴급 롤백(`POST /api/releases/{releaseID}/rollback`) 조작을 웹에서 전 주기 수행합니다.
- **릴리즈 계획의 포함 이슈**는 선택한 케이스에 실제로 연결된 이슈로 채웁니다. 생성·수정 시 `포함 이슈 ID (쉼표 구분)`에 입력한 목록을 제출 직전에 확인합니다. 활성 케이스가 없는 이슈는 케이스 생성 제안을 처리한 뒤 다시 제출하거나 목록에서 제외하세요. 제안된 케이스 ID를 직접 입력해도 연결을 대신할 수 없습니다. 실패하면 작성한 값이 유지됩니다.
- `POST /api/releases/validate-issues`는 현재 워크스페이스에서 `project_id`, `zone`, `issues_csv` 또는 `included_issues`를 받아 성공 시 `{"valid":true}`를 반환합니다. 생성·수정 API도 저장 시 다시 검사합니다. HTTP 400의 `code`가 `release_issue_unlinked`이면 `issue_ids`로 미연결 항목을 확인하세요. 목록 중 하나라도 범위 밖이거나 조회할 수 없으면 `release_issue_unavailable`만 표시하고 개별 ID는 반환하지 않습니다.


#### 4.3.1 산출물 허브에서 근거 찾기

허브(/hub)의 **근거 및 관련 문서 탐색 · OKF**를 열고 탐색 목적과 검색어를 지정한다. 한 건을 펼치면 원장으로 이동하는 링크와 관련 문서, **OKF 내보내기**가 있다. 이슈 등록 전에는 **중복 이슈 탐색**에 컴포넌트와 증상을 함께 입력한다. 추천은 참고 자료이며 등록, 승인, 병합을 실행하지 않는다.

##### 게시와 보존

[공개 명세 v0.3](https://github.com/open-knowledge-format/open-knowledge-format/blob/main/SPEC.md)의 단일 Markdown concept을 지원한다. 일반 문서는 기존 방식으로 게시한다. 출처를 관리할 때만 `nerv_hub_publish_artifact`에서 다음과 같이 지정한다. 예제의 케이스와 출처는 현재 구역과 워크스페이스의 실제 ID로 바꾼다.

```json
{
  "name": "okf/codex-startup",
  "title": "Codex 시작 오류",
  "case_id": "CASE-A",
  "derived_from": ["docs/endpoints@v1"],
  "content": "---\ntype: incident\nx-nerv:\n  environment: open\n  error_code: endpoint_missing\n  symptom: 모델 요청 전 중단\n  cause: 엔드포인트 설정 누락 추정\n---\n# 점검 순서\n기동 프로필을 확인한다."
}
```

- 이름은 `okf/`로 시작하고 버전은 생략한다. 게시할 때마다 허브가 다음 버전을 부여한다. 기존 원문과 원장 이력을 다시 쓰지 않는다.
- UTF-8 Markdown 256 KiB 이내, YAML 머리말 16 KiB 이내, 필수 문자열 `type`과 선택 문자열 맵 `x-nerv`를 쓴다. 각 값은 최대 1024바이트다. 숫자처럼 보이는 SHA와 버전은 따옴표로 감싼다. 알 수 없는 유형은 전체 검색에서 찾는다.
- `role`은 최소 열람 역할로 viewer(기본), operator, admin 중 하나다. 구역과 워크스페이스 접근 권한은 별도로 필요하다. 상위 역할이 하위 역할의 자료를 볼 수 있다. 접근 권한을 부여하는 필드가 아니다.
- `derived_from`은 게시 인자다. 버전을 붙여 출처를 고정한다. 버전이 없으면 조회 가능한 최신 버전을 가리킨다. 찾을 수 없거나 권한이 없는 대상은 링크와 출처 목록에서 빠진다. 본문 내 `nerv://hub/okf/name@v1` 및 `/hub/okf%2Fname?v=1`의 대상이 보이지 않으면 해당 줄을 응답에서 제외한다. 링크를 별도 줄에 적는다.
- 검색과 내보내기는 요청마다 권한을 다시 검사한다. 원문 전체를 검색 색인으로 저장하지 않는다. 토큰, 인증정보, 대화 원문은 게시하지 않는다. 알려진 비밀값과 대화 형식 탐지는 임의의 민감한 문장을 판별하지 못하므로 제목과 본문을 직접 검토한다. 이미 내려받은 파일은 권한 회수로 삭제되지 않는다.

##### 여섯 가지 예시와 판정 근거

아래 값은 각 문서의 `x-nerv` 예시다. 상태·승인 문구를 직접 적어도 원장 판정을 바꾸지 않는다.

|목적|유형과 필드|출처와 확인 방법|
|---|---|---|
|릴리즈 근거 추적|release에 release_id=REL-A, case에 case_id=CASE-A, qa에 release_id, candidate_sha, milestone=gate, case_id, retro에 release_id와 candidate_sha|릴리즈의 포함 케이스, QA와 회고를 양방향으로 이동한다. 현재 후보와 검증 SHA, 통과 마일스톤과 증빙 URI(버전 포함), 후보 바인딩이 모두 맞아야 QA가 검증됨으로 보인다. 후보 변경 전 증빙은 이전 기록이다.|
|반복 장애 대응|incident에 error_code=endpoint_missing, environment=open, symptom, cause, solution, verification|위 게시 예제는 가설이다. 게시 출처 케이스가 중단되지 않고 verified 또는 closed이며 해결 방법과 검증 결과가 있어야 검증됨으로 표시한다.|
|에이전트 인수인계|handoff에 case_id, rationale, contract, remaining, 선택 decision_id|케이스 링크에서 현재 상태와 단계를 대조한다. 미완료 단계 수와 결정 처리 여부는 조회 시 다시 읽는다. 케이스를 확인할 수 없으면 미검증이다.|
|설계 결정 이력|decision에 contract=SDK v2, supersedes=okf/sdk1@v1, impact=설정 화면 및 계약 테스트|화면·테스트 문서의 derived_from에 새 결정 버전을 넣는다. 더 늦게 게시한 결정만 이전 결정을 대체한다. decision_id를 지정하면 케이스의 승인 결정을 확인한다. 문서의 현재 표시는 실행 승인이 아니다.|
|프로젝트 온보딩|onboarding에 role=viewer, repository=demo, stage=build, ci=gate. 운영 문서는 role=admin, operations=복구 절차|운영 문서의 출처에 빌드 문서를 연결한다. 관리자에게만 운영 절차와 역방향 링크가 보인다.|
|중복 이슈 탐색|issue에 issue_id=ISS-A, component=codex, symptom=startup endpoint_missing|현재 문서 중 컴포넌트가 같고 증상 단어가 모두 일치하는 열람 가능 이슈만 추천한다. 이슈 링크에서 근거를 확인한다. 종결 시 원장에 있는 첫 PR 참조를 표시하며 GitHub HTTPS PR URL이 있으면 연결한다.|

##### API와 비용 비교

기존 워크스페이스 범위의 `GET /api/{zone}/hub`에 knowledge가 추가된다. `?knowledge=1`은 검색용 목록, `?okf_export=okf%2Fqa%40v1`은 filename과 content를 반환한다. 내보내기 불가와 미존재는 같은 404다. 단일 파일에 resource로 `nerv://hub/okf/qa@v1`, sources로 출처, x-nerv-version과 x-nerv-links로 버전과 관계를 담는다. 내보내기는 허용 필드와 본문으로 생성한 사본이다. 전체 번들 생성이나 임의 확장 필드의 왕복 편집은 지원하지 않는다.

- [원장 테스트](../internal/app/hub_knowledge_test.go)의 REL-A, CASE-A, QA, 회고 네 문서를 독립적으로 찾으면 식별자 검색이 4회다. 연결 후 첫 검색 1회와 관계 이동 3회로 같은 경로를 확인한다. 단계는 검색과 이동을 각각 한 번으로 센 시나리오 비교이며 실사용 시간 측정은 하지 않았다.
- [검색 테스트](../clients/web/ui/test/hub-knowledge.test.cjs)의 동일 제목 4건 중 정답은 1건이다. 제목의 오류 코드만 비교하면 오탐 3건, 컴포넌트·버전 상태·이슈 연결까지 대조하면 오탐 0건이다. 동의어와 다른 표현은 누락될 수 있다.
- 일반 문서의 추가 필드는 0개다. 이슈 추천 예제는 type과 세 필드를 관리하고 후보 변경 시 QA 문서는 새 버전과 새 검증이 필요하다. 별도 색인 갱신 작업은 없으며 요청 시 선택 문서 파싱과 원장 대조 비용이 발생한다.
- [HTTP 권한 테스트](../internal/adapter/web/hub_okf_http_test.go), [MCP 테스트](../internal/app/hub_okf_mcp_test.go), [브라우저 시나리오](../clients/web/ui/test/hub-knowledge-browser.cjs)에서 조회, 거부, 세션 회수와 원문 보존을 확인한다.

```sh
go test -race ./internal/app ./internal/adapter/web -run 'Hub|Knowledge|OKF|MCP.*Artifact' -count=1
node --test clients/web/ui/test/hub-knowledge.test.cjs
```

### 4.5 `cost-ui` 및 `settings-ui` — 비용/승인 품질 관제와 시스템 진단 및 런타임 설정

- **`cost-ui` (`/cost`)**: 원장 스키마 추가 없이 `cell.completed`, `gate.evaluated`, `decision.*`를 구역 범위 내에서 집계하는 `GET /api/telemetry/usage`(`UsageProjection`)를 시각화합니다. `COMPANION EFFICIENCY` 아이브로우로 컴패니언 용어를 통일했으며, 상단 필터 툴바(`#cost-filter-bar`)에서 기간 필터 칩(`전체`/`최근 7일`/`최근 30일`)과 컴패니언·하네스·케이스·릴리즈 빠른 검색(`#cost-target-search`)으로 총 소비 토큰, 재시도 낭비 토큰(`retry_waste_tokens`), 1차 관문 통과율(`first_pass_gate_rate`), 예산 소진 현황과 고무도장 승인 품질 경보(`approval_quality.rubber_stamp_warning`)를 즉시 걸러볼 수 있습니다.
- **`settings-ui` (`/settings`)**: 상단 툴바에서 개인 표시 환경 컨트롤을 분리해 좌측 하단 레일(`#open-settings`, 모바일은 `#mobile-settings`)을 통해 전용 설정 화면으로 진입합니다. 노드 관리 모드에서는 상단 위계 카테고리 탭(`#settings-category-tabs`: `노드 상태 · 핵심 정책` / `워크스페이스 · 운영 자원` / `원격 피어 · 접근 제어` / `표시 · 개인 환경`)으로 설정을 그룹화하며, 원격 노드 페어링(공유 스코프·구역 드롭다운, 초대 키 원클릭 복사 버튼), 피어 실시간 상태·버전 프로브 및 클러스터 업데이트(릴리즈 피드 URL·수동 트리거), 시스템 환경 진단(`GET /api/doctor`), `nerv.toml` 런타임 설정 편집을 지원합니다. 워크스페이스 스코프 설정 화면에서도 해당 워크스페이스에 속한 원격 피어 페어링과 연결 자원을 직접 관리할 수 있습니다.
- **통합 프로비저닝 위자드 (`/setup`, `/workspaces/new`, `/workspaces/new?mode=join`)**: 오버레이 오픈 시 배경 스크롤을 잠그고(`.provision-open`), 첫 단계에서만 프로비저닝 방식(새 로컬 워크스페이스 vs 기존 원격 클러스터 합류)을 선택하게 하여 화면 공간과 동선을 정리했습니다. `/workspaces/new`는 워크스페이스 스코프 4개 모듈(저장소·컴패니언·외부 커넥터·릴리즈 스테이지), `join_cluster` 합류 모드는 2개 모듈(저장소·컴패니언), `/setup` 독립 모드는 6개 모듈을 제공하며, 최종 검토의 `다시 검증`(`#provision-dry-run-btn`) 버튼은 하단 고정 푸터의 적용 버튼 왼쪽으로 통합되어 있습니다.

### 4.4 `seats-ui` (`/companions`) — 컴패니언 현황, 컴패니언에게 질문 및 업무 지식 관리

- **컴패니언 열람, 등록, 3축 전환, 업무 지식 정리**: `seats-ui`(라우트 `/companions`, 아이브로우 `COMPANIONS`, 구 `/seats` 호환)는 열람 구역에서 접근 가능한 컴패니언의 역할 템플릿(`Archetype`), 배정 런타임/모델 연결 프로필, 허용 네임스페이스 현황을 카드 형태로 표시하며, `secure` 관리자 세션에서는 컴패니언 등록(`POST /api/seats`), 3축 라우팅 전환(`POST /api/seats/{seatId}/switch`), 업무 지식 정리(`POST /api/seats/{seatId}/dream`)를 웹 화면에서 바로 실행합니다. 워크스페이스 선택기 전환 시 `/companions/*` 상세 경로를 `/companions` 목록으로 자동 리셋하고 새 워크스페이스의 컴패니언 목록과 상태를 즉시 갱신합니다.
- **컴패니언에게 질문 (`POST /api/seats/{seatId}/ask`) 및 최근 세션 이어받기**: 진행 중인 케이스의 추가 지시 보내기/실행 중단이 `/work/cases`와 `/agents`에 배치된 것과 역할을 나누어, `/companions`에는 케이스 개설 전 사전 브리핑이나 대기 중인 컴패니언과의 주제별 질의응답을 위한 질문 패널과 최근 감지된 세션 드롭다운 선택(직접 세션 ID 입력 포함)을 제공합니다.
- **`agents-ui` (`/agents`) 상태 필터**: 런타임 상태 화면 상단에 상태별 필터 칩(`전체`/`실행 중`/`오류·점검 필요`/`대기`)과 컴패니언·하네스 빠른 검색을 제공해 대규모 환경에서도 오류·실행 중 항목만 즉시 추려볼 수 있습니다.
- **`Role Dossier` 숙성/감사 뷰**:
  - 토큰 예산 게이지(`활성 토큰 / 4,096 토큰`), 항목당 상한(`256 토큰`), 에피소드 버퍼(`최대 16건`, 드림 트리거 `5건`) 표시
  - `standing_corrections`(관리자 고정 원칙 및 `declassified_from` 출처 배지), `semantic_principles`(`applies_when` 조건 및 근거 케이스 포함), 단기 리플렉션 에피소드 버퍼 열람
  - 잘못 학습된 원칙/교정을 관리자가 즉시 삭제(`DELETE /api/seats/{seatId}/dossier/{entryId}` → 전역 원장에 `dossier.pruned` 기록)

---

## 5. Go BFF (`cmd/nerv-web`) 서빙 및 보안 규약

1. **루프백, `0600` 유닉스 소켓 강제, 볼트 분리, 전 경로 인증, CSRF/DNS 리바인딩 방어**: 기본 리슨 주소는 `127.0.0.1:18180`(또는 `-unix <sock>` `0600` 유닉스 소켓)이며 비루프백 주소는 명시적 플래그 없이는 기동을 거부합니다. 자격 증명은 `/tmp` 밖의 사용자 소유 `0700` 볼트(`$XDG_RUNTIME_DIR/nerv-web-credentials` 또는 `~/.nerv/run/web-credentials`)에 관리자 토큰(`web-session.token`)과 `open` 전용 토큰(`web-open.token`)을 별도 `0600` 파일로 분리 저장하고 샌드박스에서 마스킹합니다. 모든 `/api/*` 경로에 인증/`Host` 허용목록을 강제하며, 쿠키 인증 상태 변경 요청에는 비어 있지 않은 동일 출처 `Origin`과 `Sec-Fetch-Site` 검사를 요구합니다. 또한 `open` 구역 샌드박스는 IPv4(`127.0.0.1`)와 IPv6(`[::1]`) 루프백 접속이 모두 커널에서 차단됩니다.
2. **GWT 캐시 헤더 불변식**:
   - `index.html`, `*/<module>.nocache.js`, `/api/*`: `Cache-Control: no-store` (코드 재컴파일 시 브라우저가 구버전 부트스트랩 스크립트를 잡는 현상 차단)
   - `*/<md5>.cache.js`, `/vendor/*`, `/fonts/*`: `Cache-Control: public, max-age=31536000, immutable`
3. **Clean URL 분리 (`handbook` #166 규약)**: `/work/cases/CASE-18` 같은 브라우저 직접 진입 경로는 `Accept` 헤더가 `text/html`을 포함하고 `application/json`이 아닐 때만 `shell-ui`의 `index.html`로 폴백하며, API 경로(`/api/*`)와 절대 섞이지 않게 분리합니다.
4. **단일 바이너리 내장 콘솔 기본 서빙 및 작업 디렉터리 무신뢰 원칙 (`go:embed`)**: `make build-embedded` / `make install`로 컴파일된 `nerv-web`은 검증된 콘솔 정적 자산을 바이너리 내부에 내장해 서빙합니다. 실행 당시 현재 작업 디렉터리(`cwd`) 아래의 임의 정적 파일은 절대 자동 로드하지 않으며, 개발자가 `-static <dir>` 플래그를 명시했을 때만 외부 디렉터리 자산을 사용합니다.

---

## 6. Material Design 3 디자인 토큰 및 테스트 표준

### 6.1 디자인 언어 (`console.css`)
- **하드코딩 색상 금지**: 모든 모듈 CSS는 `console.css`가 정의한 MD3 시스템 토큰(`--md-sys-color-surface-container-*`, `--md-sys-color-primary`, `--md-sys-color-error-container` 등)만 참조하며, 배경 컨테이너 토큰을 쓸 때는 반드시 짝이 되는 `on-*-container` 전경 토큰을 함께 지정합니다.
- **수치 가독성**: ETA(`P50~P85`), 예산 타이머, 기준선/실측 지표, 토큰 사용량에는 `font-variant-numeric: tabular-nums`를 적용해 실시간 갱신 시 레이아웃 흔들림을 막습니다.

### 6.2 JsInterop 및 테스트 작성 규칙
- **JsInterop 제약 준수**: `@JsType(isNative = true)` DTO 클래스는 어떠한 부모 클래스나 인터페이스(`java.io.Serializable` 포함)도 상속/구현하지 않으며, `@JsOverlay` 메서드 안에서 재귀 호출이 필요하면 별도 `static` 헬퍼로 위임합니다.
- **구체적 셀렉터 및 양방향 검증**: 모든 조작 요소에는 고유 CSS 클래스(예: `.prune-btn`, `.ext-link`) 또는 `data-case-id`/`data-decision-id` 속성을 부여합니다(`:first-child` 의존 금지). Playwright 브라우저 스위트(`clients/web/ui/test/console.cjs`)는 데스크톱(`1440×900`)과 모바일(`390×844`), 다크/라이트 두 테마에서 **결정 승인 클릭 → 요청 페이로드 검증 → WebSocket 실시간 이벤트 반영 후 카드 소거/배지 감소, 이중 테두리 0건, WCAG AA 대비 4.5:1 이상**을 일괄 검증합니다.

---

## 7. 최근 UX/IA 개편, 안전장치·모션·키보드 및 케이스-릴리즈 연동 규약 (`#423` ~ `#490`)

1. **6개 압축 레일 IA, 컴패니언 하위 통합 탭 및 셸 크롬 다이어트 (`#427`, `#450`, `#458`, `#464`)**:
   - 좌측 메인 레일(`#railNav`)에서 대시보드, 결정 수신함, 업무, 릴리즈 및 배포 등을 연다. 메뉴는 역할에 따라 달라진다. 컴패니언·런타임·비용은 `#companion-subtabs`에서 전환한다.
   - 좌측 레일 하단 설정 진입은 **`#open-settings`** 단일 메뉴로 통합되었고(중복 `#open-node-admin` 및 워크스페이스 `/settings` 내 중복 노드관리 버튼 제거), 상단 툴바의 중복 워크스페이스 칩(`#scope-context-badge`)과 영문 아이브로우(`.eyebrow`)를 제거했으며, `#stream` 연결 상태 표시는 정상 연결(`online`) 시 숨기고 끊김/재연결 시에만 경고 배지로 노출합니다.
   - 워크스페이스 `/settings` 화면에서는 서버/워크스페이스 설정과 현재 브라우저(`localStorage`)에만 저장되는 개인 표시 설정(표시 언어·콘솔 테마·HUD 스캔라인)을 시각적으로 구분합니다.
2. **통합 스케줄러 정본 편집 및 컴패니언 연동 (`#423`, `#456`)**:
   - `/agents`의 `#scheduler-panel` 내 `#scheduler-routines-section` · `#routine-editor-form`이 시스템 잡과 컴패니언 자율 루틴의 단일 편집 정본 화면이며, `/companions/<id>?tab=work&view=routines`에서 담당 루틴을 조회한다. 권한이 있으면 루틴 상세의 편집 링크로 `/agents?seat=<id>&edit_routine=<routine-id>`를 연다.
3. **정보 밀도 다이어트, 인라인 프리뷰, 상단 CTA 바 및 칩 여백 (`#428`)**:
   - `cases-ui`, `releases-ui`, `seats-ui`, `agents-ui` 카드의 저빈도 메타데이터는 `.card-meta-details` 접힘 섹션으로 분리하고, `/inbox` 결정 카드에는 `.inbox-inline-preview` 인라인 근거 미리보기를 제공합니다.
   - 케이스·릴리즈 상세 상단에는 단일 최우선 액션을 강조하는 `#case-primary-cta-bar`와 `#release-primary-cta-bar`를 배치했습니다.
   - 전 화면 칩 그룹(`md-chip-set`, `.chips`, `.rel-case-chips`, `.issue-filter-chips`, `.hub-filters`, `.agents-filter-chips`, `.cost-period-chips`)에는 공통 `gap: 8px`와 `:not(:last-child)` `margin-bottom: 12px` 규칙을 일괄 적용합니다.
4. **릴리즈 생성 PR 자동 Merge 진행 다이얼로그 및 충돌 자동 해소·재머지 (`#426`, `#455`)**:
   - `/releases/new`의 `#new-rel-auto-merge`(기본 ON)는 릴리즈 저장 시 `#confirm` 실시간 진행 다이얼로그(`operation.progress` WebSocket 프로그레스바)와 함께 포함 PR을 순차 Merge하고 최신 `candidate_sha`로 갱신합니다.
   - 선행 PR Merge로 후속 PR에 충돌이 발생하면 자동으로 충돌 해소 턴을 위임하고 해소 완료 후 재머지를 이어가는 파이프라인(PR당 재시도 한도 가드 포함)을 지원합니다.
5. **케이스 대상 릴리즈 자동 편입 및 검증 완료 시 PR 자동 Merge 옵션 (`#490`, [CONTRACTS.md](CONTRACTS.md) `case.release_options_updated`)**:
   - `GET /api/cases`는 현재 스코프의 미완료 릴리즈 목록(`active_releases`)을 함께 반환하며, `POST /api/cases` 및 `POST /api/cases/{caseID}/release-options`로 `target_release_id`와 `auto_merge_on_verify`를 지정·변경할 수 있습니다.
   - 새 케이스 등록 폼(`CaseCreateForm`: `#new-case-target-release`, `#new-case-auto-merge`)과 케이스 상세(`CaseDetailPanel`: `#case-target-release-badge`, `#case-auto-merge-badge`, `#case-release-options-box`)에서 일반 케이스에도 동일 옵션을 제공하며, 릴리즈 실패 수정 케이스는 기본 활성화됩니다.
   - `target_release_id` 지정 시 미완료 릴리즈의 `included_cases`에 자동 편입되며, `auto_merge_on_verify=true`인 케이스가 `verified`에 도달하면 릴리즈 PR 자동 Merge(또는 대상 릴리즈 미지정 시 단독 PR `squash` Merge)를 멱등 실행합니다.
6. **실수 방지 안전장치, 전환 모션 및 키보드 생산성 (`#476`, `#477`, `#478`, `#482`)**:
   - **안전장치 (`#476`)**: `#confirm` Danger 톤 및 고위험 2단계 확인 가드, 아카이브 Undo 스낵바, 미저장 폼 이탈 방지(`beforeunload`/라우트 가드), `open` 구역/`prod` 스테이지 시각 경고, 중복 클릭 방지 버튼 Busy 상태를 전역 적용합니다.
   - **모션 (`#477`, `#482`)**: 활성 파이프라인·계보 그래프 엣지 에너지 대시 및 노드 호흡 글로우, 슬라이딩 탭 인디케이터, 라우트 이동 시 **즉시 비우기(Leave `110ms`) → Shimmer 스켈레톤 → 순차 진입(Stagger Enter)** 3단계 전환 애니메이션을 적용합니다(`prefers-reduced-motion: reduce` 준수).
   - **키보드 (`#478`)**: 커맨드 팔레트(`⌘K` / `Ctrl+K`), `Control` 길게 누르기 실시간 단축키 힌트 오버레이, 에이전트 독 메시지 입력 히스토리(`↑` / `↓`, 최근 50건 `localStorage` 영속화)를 제공합니다.
7. **BFF/UI 모듈 책임별 분할 (`#429`, `#441`, `#444`, `#446`, `#447`, `#466`, `#468`)**:
   - Go BFF는 워크스페이스/노드 핸들러를 공통 `serveScoped*` 파이프라인으로 단일화하고 `server_routes.go`·`server_auth.go`·`server_stream.go`로 책임을 분리했습니다.
   - 프론트엔드는 `shell-ui` JS(13개 모듈)·CSS(14개 모듈)를 `assemble-assets.mjs`로 조립·검증하고, `cases-ui`·`seats-ui`·`releases-ui`·`hub-ui`·`settings-ui`·`inbox-ui`를 패널/폼 단위 협업 클래스로 분리해 부분 업데이트 정밀도와 유지보수성을 확보했습니다.
