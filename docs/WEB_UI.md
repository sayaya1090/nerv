# NERV — 웹 콘솔 아키텍처 명세 (`handbook` 프레임워크 기반)

[↑ 프로젝트 README](../README.md) · [← 요구사항 정의서](REQUIREMENTS.md) · [← 아키텍처 명세](ARCHITECTURE.md) · [← 인간 중심 UX 설계](UX_DESIGN.md) · [핵심 유스케이스 →](USECASES.md) · [데이터·산출물·직군 계약 →](CONTRACTS.md) · [운영 가이드 →](OPERATIONS.md)

> **목표 웹 아키텍처 명세 (2026-11-28).** 본 문서는 `handbook` 프로젝트에서 정립하고 `magi/clients/web/ui`에서 단일 바이너리 Go BFF와 결합해 검증한 **Java/GWT 멀티모듈 마이크로 프론트엔드 프레임워크**를 NERV 관리자 웹 콘솔(`clients/web/ui` + `cmd/nerv-web`)에 적용하는 구조와 불변식을 정의합니다.

---

## 0. 왜 `handbook` GWT 멀티모듈 프레임워크를 쓰는가

NERV의 웹 콘솔은 채팅창이 아니라 **결정 수신함, 케이스 언덕 차트, 보안 반출 심사기, 산출물 계보 허브, 직군 보관함(`Role Dossier`)** 다섯 영역이 실시간 이벤트 원장 위에서 맞물려 돌아가는 운영 통제 화면입니다. 단일 SPA 번들로 짜면 화면 간 상태가 뒤엉키고, 외부 CDN이나 npm 런타임 의존성을 끌어오면 NERV의 `secure` 폐쇄망·로컬 운영 원칙과 충돌합니다.

`handbook`의 프론트엔드 아키텍처를 채택하면 다음 네 가지를 동시에 얻습니다.

1. **화면 단위 물리 격리 (`1 모듈 = 1 화면`)**: 각 화면이 별도의 GWT 모듈(`<module>.nocache.js`)로 컴파일되어 지연 로드됩니다. 화면 모듈끼리는 서로를 임포트할 수 없으며 오직 `nerv-bridge`가 정의한 `window` 전역 계약으로만 통신합니다.
2. **타입 안전한 도메인·반응형 상태 관리**: [CONTRACTS.md](CONTRACTS.md)의 JSON 계약과 1:1 대응하는 JsInterop DTO 위에서 `sayaya-rx`(`RxJS` `BehaviorSubject`) 슬라이스 스토어와 `Elemento` + `sayaya-ui`(Material Design 3 Web Components)로 뷰를 선언합니다.
3. **무외부망(Zero-CDN) 단일 Go BFF 서빙**: Spring Cloud Gateway 대신 NERV의 Go 코디네이터(`cmd/nerv-web`)가 컴파일된 정적 자산과 로컬 벤더링 번들(`sayaya-ui.js`, `rxjs.js`, 폰트)을 직접 서빙하므로 외부 인터넷이 차단된 `secure` 환경에서도 그대로 동작합니다.
4. **모듈별 독립 Playwright 브라우저 검증 (`gwt-test`)**: 전체 서버를 띄우지 않아도 각 화면 모듈이 고유 테스트 포트에서 실제 Chromium으로 컴파일된 JS와 MD3 컴포넌트를 검증합니다(`./gradlew test --parallel`).

---

## 1. 기술 스택 및 버전 카탈로그 (`gradle/libs.versions.toml`)

`handbook` 및 `magi/clients/web/ui`와 동일한 검증된 버전을 고정합니다.

| 계층 | 라이브러리 / 플러그인 | 버전 | 역할 및 제약 |
|---|---|---|---|
| **빌드 / 컴파일러** | `dev.sayaya.gwt` / GWT | `2.4.0` / `2.13.1` | Java → 최적화 JS 컴파일 (`sourceLevel = "auto"`, `strict = true`, `generateJsInteropExports = true`) |
| **테스트 언어** | Kotlin (`jvm`) | `2.4.21` | `GwtTestSpec`(Kotest BDD) 브라우저 명세 작성용 |
| **DOM 빌더** | `org.jboss.elemento:elemento-core` | `2.5.14` | 타입 안전 HTML/SVG 빌더 (`JSNI` 사용 전면 금지, Elemental2/JsInterop만 사용) |
| **MD3 컴포넌트** | `dev.sayaya:ui` (`sayaya-ui`) | `2.5.0.9` | Material Web 2.5.0 기반 MD3 컴포넌트 래퍼 (대응 컴포넌트가 있는 곳에 네이티브 HTML 컨트롤 직접 사용 금지) |
| **반응형 상태** | `dev.sayaya:rx` (`sayaya-rx`) | `3.0.0` | `RxJS` 바인딩 (`BehaviorSubject`, `Observable`) 기반 세분화 슬라이스 스토어 |
| **의존성 주입** | `com.google.dagger:dagger-gwt` / `dagger-compiler` | `2.60.1` | 컴파일 타임 DI (**반드시 `dagger-gwt` 아티팩트 사용** — 일반 `dagger`는 `Dagger.gwt.xml`이 없어 `gwtCompile` 실패) |
| **보일러플레이트** | `org.projectlombok:lombok` | `1.18.48` | 스토어 `@Delegate` 위임 및 불변 값 객체 생성 |
| **브라우저/단위 검증** | `dev.sayaya:gwt-test` + `kotest` + `junit-jupiter` | `2.4.0` / `6.1.11` / `6.1.3` | 모듈별 헤드리스 Playwright 통합 검증 + 순수 도메인 JVM 단위 테스트 |
| **로컬 BFF 서버** | Go 표준 `net/http` (`cmd/nerv-web`) | Go `1.26+` | `127.0.0.1` 루프백 바인딩, 정적 자산·벤더 번들 서빙, REST API 및 탭당 단일 실시간 이벤트 스트림 중계(현재 `/api/events` SSE, 목표 `/api/stream` WebSocket — §3.3) |

---

## 2. 디렉터리 및 모듈 분해 구조

백엔드 코디네이터(Go)와 웹 프론트엔드(Gradle 멀티모듈)는 하나의 저장소 안에서 명확한 경계를 유지합니다.

```text
nerv/
├── cmd/
│   ├── nerv/                    # CLI 엔트리포인트
│   └── nerv-web/                # 로컬 웹 콘솔 BFF 데몬 (정적 서빙 + REST + 실시간 이벤트 스트림)
├── clients/web/
│   ├── server/                  # Go HTTP 핸들러, 캐시 헤더 정책, 로컬 vendor 번들(sayaya-ui.js, rxjs.js, fonts)
│   └── ui/                      # Gradle 멀티모듈 (루트 build.gradle.kts 단일 레시피 구성)
│       ├── gradle/libs.versions.toml
│       ├── build.gradle.kts     # 모듈 목록·포트 자동 할당(18190+i)·copyTestAssets·assembleConsole 정의
│       ├── console.css          # MD3 시스템 토큰(--md-sys-*) 정의 정본
│       ├── nerv-bridge/         # [라이브러리] window 전역 브리지 계약 + CONTRACTS.md 대응 JsType DTO
│       ├── ui-components/       # [라이브러리] 공용 MD3 복합 위젯 (언덕 차트, ETA 배지, Zone 칩, Before/After 표)
│       ├── shell-ui/            # [화면/셸] 상단 바, 서버 주도 메뉴 레일, URL 라우터, Frame 관리, 단일 실시간 스트림 소유자(`LiveEventHub`)
│       ├── inbox-ui/            # [화면] 결정 수신함 (헌장 비준, 직군 배치, 좌우 대조 반출 마스킹, 배포 승인)
│       ├── cases-ui/            # [화면] 진행 케이스 목록 + A3 케이스 시트 상세 (언덕 차트, Pact DAG, K/N 관문, 성적표)
│       ├── issues-ui/           # [화면] 피드백 수렴(오염 배지 포함) 집계 및 이슈 추적 보드 (Feedback → Issue → Case 연결)
│       ├── releases-ui/         # [화면] 릴리즈 타임라인, 테스트 마일스톤 일정표, 배포 준비도(Readiness Gate) 및 롤백 제어
│       ├── hub-ui/              # [화면] 공유 산출물 허브 3단 문서 리더(deliverable.md), 계보 그래프, Stale·공개본 열람
│       ├── seats-ui/            # [화면] 9대 표준 직군 프로비저닝 + Seat별 Role Dossier 열람·가지치기·드림 이력
│       └── demo-ui/             # [비운영 목] 정적 데모·시각 회귀 시험용 회선 목 (assembleConsole에서는 제외)
```

### 2.1 모듈 의존성 단방향 규칙

```mermaid
flowchart TB
    SHELL["shell-ui<br/>(메뉴 레일 · 라우터 · FrameUpdater · 단일 실시간 스트림 · LiveEventHub)"]
    INBOX["inbox-ui<br/>(결정 수신함)"]
    CASES["cases-ui<br/>(케이스 보드 · A3 상세)"]
    HUB["hub-ui<br/>(산출물 허브 · 계보)"]
    SEATS["seats-ui<br/>(9대 직군 · Role Dossier)"]

    COMP["ui-components<br/>(HillChart · ForecastBadge · ZoneChip · OutcomeDiff)"]
    BRIDGE["nerv-bridge<br/>(window 전역 계약 · JsInterop Wire DTO)"]

    SHELL --> COMP & BRIDGE
    INBOX --> COMP & BRIDGE
    CASES --> COMP & BRIDGE
    HUB --> COMP & BRIDGE
    SEATS --> COMP & BRIDGE
    COMP --> BRIDGE
```

- **화면 간 직접 참조 금지**: `inbox-ui`, `cases-ui`, `hub-ui`, `seats-ui`는 서로를 Gradle 의존성으로 추가할 수 없습니다. 예컨대 결정 수신함(`inbox-ui`)에서 케이스 이름을 눌러 상세 화면(`cases-ui`)으로 이동할 때는 `nerv-bridge`의 `NavigationBridge.go("/cases/CASE-18")`만 호출합니다.
- **라이브러리 JAR 소스 포함 규약 (`handbook` #161 회귀 방지)**:
  - `nerv-bridge`와 `ui-components`는 소비 모듈의 `gwtCompile`이 `.gwt.xml`과 `.java` 원본을 클래스패스에서 읽어야 하므로 `jar` 태스크에 `from(sourceSets.main.allSource)`를 포함합니다.
  - 반대로 말단 화면 모듈(`*-ui`)에는 `allSource` JAR 패키징을 넣지 않습니다. Dagger가 생성한 `*ComponentImpl` 소스가 누락된 채 JAR만 참조되어 결과물이 48KB 빈 껍데기로 트리셰이킹되는 현상을 원천 차단하기 위함입니다.

### 2.2 각 화면 모듈 내부의 클린 아키텍처 3계층

모든 화면 모듈(`dev.sayaya.nerv.<screen>`)은 안쪽에서도 세 계층을 엄격히 지킵니다.

1. **`client/domain` (순수 도메인 계층)**: Elemental2·DOM·브라우저 API 임포트가 전혀 없는 순수 모델과 계산 로직입니다(예: 언덕 단계별 표시 문구 판정, 반출 diff 줄 번호 매핑). 대응 단위 테스트는 GWT 컴파일 대상에서 제외되도록 `src/test/java/`의 `client` 바깥 패키지에서 JUnit 5로 즉시 실행합니다.
2. **`client/usecase` (포트 및 반응형 슬라이스 스토어)**: 입력/출력 포트 인터페이스와 `@Singleton` + `@Delegate BehaviorSubject<T>` 기반 상태 슬라이스를 둡니다. 거대한 단일 상태 객체 대신 **관심사별로 쪼갠 슬라이스 스트림**(예: `PendingDecisionList`, `SelectedCaseDetail`, `ZoneFilterState`)을 구독해 무관한 DOM 서브트리가 다시 그려지지 않게 합니다.
3. **`client/interfaces` (Elemento 뷰 · HTTP 어댑터 · Dagger 모듈)**: `sayaya-ui` 컴포넌트와 Elemento로 DOM을 조립하고 `fetch` API 어댑터를 연결합니다. `@GwtHtml` 브라우저 테스트에서는 프로덕션 `Module` 대신 네트워크 포트를 고정 픽스처/목으로 교체한 `TestModule`을 Dagger 컴포넌트에 꽂아 검증합니다.

---

## 3. 런타임 핵심 계약: `window` 브리지, `Frame` 마운트, 통합 이벤트 스트림

GWT의 기본 링커(`std` / `IFrameLinker`)는 컴파일된 각 모듈을 **별도의 숨겨진 `0×0 <iframe>` 전역 스코프** 안에서 실행합니다. 따라서 한 모듈의 Java `static` 필드는 다른 모듈에서 절대 보이지 않으며(`null` 또는 별도 인스턴스), 교차 모듈 협력은 반드시 최상위 브라우저 창의 `window`(`domGlobal`) 프로퍼티를 거쳐야 합니다.

### 3.1 `nerv-bridge`의 `window` 전역 슬롯 규약

모든 브리지는 **늦게 로드된 화면 모듈도 즉시 현재 상태를 받도록 마지막 값을 보관·재생(Replay)**합니다.

| `window` 프로퍼티 키 | 생산자 (Owner) | 소비자 | 전달 페이로드 및 역할 |
|---|---|---|---|
| `__nerv_render` | 각 화면 모듈 `Application` | `shell-ui` (`FrameUpdater`) | `Render` 콜백(`Element -> Boolean`). 화면 루트 트리를 셸의 `#nerv-frame` 슬롯 안에 마운트/해제합니다. |
| `__nerv_events` | `shell-ui` (`LiveEventHub`) | 전 화면 모듈 | 통합 이벤트 봉투(§3.3)의 `sayaya-rx` `Subject` 핸들. 화면 모듈은 `filter(type)`로 자기 관심 이벤트만 구독합니다(재생 없음 — 현재 상태는 아래 슬라이스가 보관). |
| `__nerv_slice_cases` | `shell-ui` (`LiveEventHub`) | `cases-ui`, `agents-ui`, `inbox-ui` | 케이스 요약 슬라이스(`BehaviorSubject`). `case.opened`, `hill.moved`, `case.closed`, `cell.completed`, `gate.evaluated`, `pact.*` 이벤트를 케이스 단위로 접어(`scan`) 갱신합니다. |
| `__nerv_slice_inbox` | `shell-ui` (`LiveEventHub`) | `shell-ui` 배지, `inbox-ui` | 미결 결정 카드 슬라이스. `decision.requested`, `decision.resolved`, `decision.inquired`로 카드 추가·소거·질의 스레드 추가를 반영하고, 스냅샷 토큰 재계산이 필요하면 해당 카드만 재조회합니다. |
| `__nerv_slice_agents` | `shell-ui` (`LiveEventHub`) | `shell-ui` 맥박 바, `seats-ui`, `agents-ui` | 대의원 가용 상태 슬라이스. `delegate.status_changed`, `seat.provisioned`, `seat.delegate_switched`, `seat.retired`로 갱신합니다. |
| `__nerv_stream_status` | `shell-ui` (`LiveEventHub`) | `shell-ui` 상태줄, 전 화면 모듈 | 연결 상태(`connecting`/`live`/`resyncing`/`offline`)와 구역별 마지막 적용 `seq`. `resyncing` 동안 화면은 기존 내용을 유지합니다. |
| `__nerv_zone_context` | `shell-ui` (구역 전환기) | 전 화면 모듈 | 현재 열람 구역 모드(`secure` \| `open`)와 서버가 확인한 세션 열람 권한(`canReadSecure`). |
| `__nerv_go` | `shell-ui` (`Router`) | 전 화면 모듈 | Clean URL 경로 이동(`go("/cases/CASE-18")`, `go("/inbox?focus=dec_20261128_002")`). |
| `__nerv_labels` | `shell-ui` (`I18nStore`) | 전 화면 모듈 | 병합된 다국어/용어 사전 맵 재생. |

### 3.2 두 가지 필수 DOM 불변식 (`handbook` 실전 회귀 방지 규칙)

1. **`Application.onModuleLoad()`에서 `body().add()` 직접 호출 금지**:
   전역 레이아웃(`body { position: fixed; inset: 0 }` + `#nerv-shell { height: 100dvh }`) 위에서 개별 모듈이 `body()`에 직접 요소를 붙이면 셸 뒤쪽이나 뷰포트 바깥(`y = 100dvh`)으로 밀려 화면이 백지처럼 보이는 회귀가 발생합니다. 모든 화면 모듈은 반드시 `WindowRenderBridge.next(frame -> { frame.appendChild(root); return true; })`를 통해서만 마운트합니다.
2. **GWT 모듈 `rename-to` 이름과 DOM 요소 `id` 충돌 금지**:
   GWT는 숨겨진 실행용 `<iframe>`에 `<module rename-to="...">`와 동일한 `id`를 부여합니다. 따라서 모듈 `rename-to` 값(`shell`, `inbox`, `cases`, `hub`, `seats`, `demo`)을 HTML 컨테이너 `id`로 재사용하면 `getElementById`가 `<iframe>`을 집어 옵니다. 모든 화면 컨테이너는 `nerv-inbox-view`처럼 접두사가 붙은 고유 ID와 테스트 전용 CSS 클래스(`.nerv-inbox-card`, `.nerv-inbox-btn-approve`)를 사용합니다.

### 3.3 통합 이벤트 스트림 (`handbook` 패턴, WebSocket + `sayaya-rx`)

`handbook`의 `WorkspaceEventListener`처럼 **셸 하나가 서버 연결 하나를 소유하고, 타입이 붙은 도메인 이벤트를 받아 화면 모듈에 전파**합니다. 화면을 통째로 다시 조회하는 대신, 바뀐 카드·칸반 칸·격자 셀만 제자리에서 갱신하는 것이 목표입니다.

#### 3.3.1 현재 구현과 목표의 차이

| 항목 | 현재 구현 | 목표 (본 절의 설계) |
|---|---|---|
| 전송 | `GET /api/events` SSE, 클라이언트는 `fetch` 스트림으로 읽음(`X-Nerv-Token` 헤더) | `GET /api/stream` WebSocket, 탭당 1개 |
| 감시 범위 | 전역 원장만 1초 주기로 조회. **케이스 원장(`hill.moved`, `gate.evaluated`, `decision.*`)은 감시하지 않음** | 전역 원장 + 케이스 원장 |
| 메시지 | `ledger` 원문, `inbox.changed`, `state.changed` 신호 | 구역 투영을 거친 통합 이벤트 봉투(§3.3.3) |
| 화면 반영 | 신호 수신 후 200ms 뒤 메뉴·현재 화면 전체 재조회(`silent refresh`) | `sayaya-rx` 슬라이스 스토어에서 해당 항목만 갱신 |
| 외부 프로세스 변경 | CLI(`nerv decide`)·실행 엔진이 케이스 원장을 바꿔도 화면이 갱신되지 않음 | 원장 감시로 프로세스와 무관하게 반영 |

`/api/events` SSE는 이행 기간 동안 유지하고, `/api/stream`이 브라우저 회귀를 통과하면 폐기합니다.

#### 3.3.2 연결·인증 (WebSocket)

- **티켓 인증**: 브라우저 `WebSocket`은 사용자 지정 헤더를 붙일 수 없으므로, 셸이 먼저 `POST /api/stream/ticket`(기존 `X-Nerv-Token` 인증)으로 **수명 30초·일회용 스트림 티켓**을 받고, 업그레이드 요청의 쿼리(`?ticket=`)로 제출합니다. 티켓은 발급 시점의 권한(관리자/열람자)과 구역에 묶이며, 열람자 티켓은 `open`으로 고정됩니다. 세션 토큰 자체는 URL에 싣지 않습니다.
- **업그레이드 검사**: 기존 `/api/*`와 같은 `Host` 허용목록에 더해, 업그레이드 요청의 `Origin`이 동일 출처가 아니면 거부합니다(교차 사이트 WebSocket 하이재킹 방지).
- **단방향 원칙**: 스트림은 서버 → 브라우저 통지 전용입니다. 결정 해소·질의 같은 상태 변경은 계속 REST(`POST /api/decisions/*`)로만 하며, 클라이언트가 보내는 프레임은 `resume`·`pong`·`zone` 전환 요청뿐입니다.
- **연결 관리**: 서버는 25초마다 `ping`을 보내고 응답이 없으면 끊습니다. 연결 수 상한(기본 16)과 탭당 1개 원칙은 SSE 때와 같습니다. 끊기면 셸이 지수 백오프(1s→15s)로 재연결합니다.

#### 3.3.3 통합 이벤트 봉투

```json
{"stream": "case:CASE-18", "seq": 42, "type": "hill.moved", "zone": "secure", "case_id": "CASE-18", "ts": "2026-11-28T17:10:00+09:00", "data": {"from": "cell_running", "to": "gate_checking"}}
```

- `type`은 **원장 이벤트 이름을 그대로** 씁니다([CONTRACTS.md](CONTRACTS.md) §1.1·§1.2). 별도의 화면용 이름을 만들지 않습니다.
- `stream`·`seq`는 원장 스트림(`global:secure`, `global:open`, `case:<id>`)과 그 안의 단조 증가 번호입니다.
- `data`는 **구역 투영 후의 요약**입니다. 원장 원문을 그대로 내보내지 않으며, `pact.drafted`의 Pact 본문, `decision.inquired`의 답변 전문처럼 큰 필드는 빼고 화면이 해당 항목만 재조회할 수 있는 키(`case_id`, `decision_id`, `task_id`)를 담습니다.
- **구역 규칙**: `secure` 구독자는 모든 스트림을, `open` 구독자는 `global:open`과 `zone=open` 케이스 스트림만 받습니다. `open` 케이스 안에서도 `ZoneVisibility=open`이 아닌 결정 노드와 `declassify` 카드 이벤트는 보내지 않습니다(REST의 `projectPactForZone`과 같은 규칙).

#### 3.3.4 재연결과 누락 방지

- 셸은 스트림별 마지막 적용 `seq`를 기억하고, 재연결 직후 `{"op":"resume","after":{"case:CASE-18":42,...}}`를 보냅니다. 서버는 그 이후 이벤트를 재전송한 뒤 실시간 이벤트를 이어 붙입니다.
- 재전송 범위가 서버 보존 한도를 넘거나 구역이 바뀌면 서버는 `{"type":"stream.resync","stream":...}`을 보내고, 셸은 **해당 슬라이스만** REST로 스냅샷을 다시 받습니다(화면 전체 재조회 금지).
- 같은 `(stream, seq)`는 한 번만 적용합니다(중복 재전송 무해).

#### 3.3.5 `sayaya-rx` 처리 파이프라인

```mermaid
flowchart LR
  WS["WebSocket 프레임"] --> HUB["LiveEventHub Subject"]
  HUB --> DEDUP["(stream, seq) 중복 제거"]
  DEDUP --> CASES["cases 슬라이스 BehaviorSubject"]
  DEDUP --> INBOX["inbox 슬라이스 BehaviorSubject"]
  DEDUP --> AGENTS["agents 슬라이스 BehaviorSubject"]
  CASES --> VIEW["화면 모듈: 바뀐 항목만 제자리 갱신"]
  INBOX --> VIEW
  AGENTS --> VIEW
```

- **허브**: 셸의 `LiveEventHub`가 프레임을 파싱해 `Subject<NervEvent>`로 발행하고 `share()`로 공유합니다. `handbook`처럼 `window` 브리지(`__nerv_events`)로 다른 GWT 모듈에 넘깁니다.
- **슬라이스**: 각 슬라이스는 `filter(type)` → `scan`(키별 접기) → `distinctUntilChanged`로 만든 `BehaviorSubject`입니다. 늦게 로드된 화면 모듈도 구독 즉시 현재 값을 받습니다.
- **고빈도 묶음**: 같은 케이스의 `cell.completed`·`gate.evaluated`가 몰리면 `auditTime(100)`(약 한 프레임)으로 묶어 한 번만 그립니다. 배지 숫자는 `bufferTime`으로 모아 깜빡임을 막습니다.
- **제자리 갱신**: 화면 모듈은 `data-case-id`·`data-decision-id`로 해당 DOM 노드만 교체합니다. 사용자가 보고 있는 결정 카드가 바뀌면 확인 대화상자를 닫고 "내용이 바뀌었습니다"를 표시합니다(스냅샷 토큰 규칙 유지).
- **연결 상태**: `__nerv_stream_status`를 상태줄에 표시하고, `resyncing`·`offline` 동안 기존 화면을 지우지 않습니다.

#### 3.3.6 데모와 검증

- **정적 데모**(`demo-mock.js`): 가짜 `WebSocket`을 제공하고, 몇 초마다 가짜 케이스가 단계를 넘어가거나 관문을 통과하는 **시뮬레이터**로 실시간 관제를 보여 줍니다. 사용자 결정도 같은 봉투로 발행합니다.
- **브라우저 회귀**(`console.cjs`): (1) CLI가 다른 프로세스에서 케이스 원장을 바꾸면 새로고침 없이 해당 카드가 바뀐다, (2) `open` 열람자는 `secure` 케이스 이벤트를 받지 않는다, (3) 서버 재시작 후 `resume`으로 누락 없이 이어진다, (4) 잘못된 `Origin`·만료 티켓은 업그레이드가 거부된다.

#### 3.3.7 서버 주도 메뉴 (`/api/menus`)

- 클라이언트가 임의로 가상 메뉴(Synthetic Menu)를 조합하지 않습니다. `shell-ui`는 초기 부트스트랩 시 Go BFF의 `GET /api/menus` 응답(현재 활성 구역과 초기 설정 상태에 따라 허용된 진입점·미결 건수 포함)을 받아 내비게이션 레일을 구성하고, 이후 미결 건수 배지는 `inbox` 슬라이스로 갱신합니다.

---

## 4. 화면별 상세 설계 및 보안 구역(`Zone`) 반영

### 4.1 `inbox-ui` — 관리자 결정 수신함

[CONTRACTS.md](CONTRACTS.md) §1.2·§5.1의 12종 결정 카드(`pact_ratify`, `declassify`, `provision_seat`, `budget_tripped`, `retries_exhausted`, `contest`, `contract_retire`, `untaint_approve`, `tainted_merge_approve`, `deploy_approve`, `milestone_waive`, `delegate_failover`)와 3단계 위험 등급 배지(`low`/`medium`/`high`)를 렌더링합니다.
- **카드 종류별 전용 뷰**:
  - `pact_ratify`: 영향 반경(`blast_radius`, 롤백 방식), 고정된 `pact_sha256`, 선언된 결정 의존 노드(`decisions[]`), 허용목록 러너 목록, Stage 0/2 예측 배지를 함께 제시합니다.
  - `provision_seat`: 요청된 `Archetype`, 대상 `Zone`, 허용 `tool_presets`, 연결할 `EndpointProfile` 검증 상태를 한눈에 보여주고 원클릭 승인합니다.
  - `declassify` (`secure → open` 반출 심사): 원본과 공개본의 64자리 원시 `SHA-256` 해시는 서버가 내부 고정·대조하고 화면에는 `무결성 고정됨` 상태와 원본 URI, 게시 위치, 공개 파생본 전문(`pre`, `textContent` 전용)만 깔끔하게 제시합니다. 고위험(`risk_tier=high`) 승인은 관리자가 검증 근거 게이트(`details.evidence-gate`)를 열어 서버로부터 일회용 열람 토큰(`POST /api/decisions/evidence` → `evtok_*`)을 발급받아야만 활성화됩니다.
- **조작 분리와 결정 전 담당자 질의 (`decision.inquired`)**: 카드 고유 선택지(`approve_options` 허용목록 기반)와 하단 공통 제어 버튼(`결정 보류`, `케이스 중단`)을 분리하며, 선택지 위에 **결정 전 담당자 질의 스레드(`.inquiry-box`, `참고용 · 승인 근거 아님`)**를 배치합니다. 에이전트 자유 산문 답변(`delegate_consult`)은 `에이전트 답변 · 검증 안 됨` 경고 배지와 함께 표시되고 고위험 카드에서는 기본 접힘(`details.inquiry-collapse`) 상태로 격리됩니다.

### 4.2 `cases-ui` / `agents-ui` — 단계 파이프라인 · 스쿼드×팀 2차원 격자 · 칸반 · 계층 전환 모션

내부 설계 은유(`오르막`/`내리막`/`정점`, 종 모양 곡선)를 제거하고 **`접수 · 원인 분석` → `계획 수립` → `승인 대기` → `격리 실행 · 검증` → `통합 · 완료`** 직선형 단계 파이프라인으로 표시합니다.
- **전체 케이스 진행 단계 파이프라인 (`stagePipeline`)**: 5개 실무 단계별로 현재 머물러 있는 케이스 건수와 클릭 가능한 케이스 칩(지연·차단 경보 강조)을 가로 흐름으로 보여주며, 개별 카드에는 5단계 진행 스텝 바(`stageStepper`)를 표시합니다.
- **무깜빡임 실시간 반영 및 깊이·관계 전환 애니메이션**: 현재는 `/api/events` SSE 신호 수신 시 화면을 지우지 않고 백그라운드 조회 후 단일 프레임에 교체(`silent refresh`)하며, 목표 설계(§3.3)에서는 통합 이벤트로 바뀐 카드·칸반 칸·격자 셀만 제자리 갱신합니다. 반면 사용자 탐색 시에는 좌측 레일 동위 이동(`lateral-next`/`lateral-prev`)과 상위 목록 ↔ 상세 드릴다운(`depth-down`/`depth-up`, View Transitions API 및 계층 브레드크럼 연동)을 구분해 무엇이 어떤 깊이로 전환되는지 시각적으로 전달합니다.
- **스쿼드(케이스 레일) × 팀(직군 좌석·하네스) 2차원 배정 격자 (`SquadMatrix`)**: `/agents` 주 관제 화면과 `/cases` 상황판에 공통 제공됩니다. 행은 목적 스쿼드(`Case` 레일), 열은 상설 직군 좌석(`Seat · 배정 하네스 · 가동 상태`)이며 교차 셀에 담당 태스크(`t1_...`), 상태(`실행 중`·`통과`·`승인 잠금`·`대기`), 교차 검증 영수증을 표시해 특정 에이전트의 다중 케이스 부하와 병목 지점을 동시에 파악합니다 (`open` 열람 시 `secure` 좌석·케이스·태스크 비노출).
- **단계별 칸반 보드 및 케이스 상세 `FlowGraph` DAG**: 케이스 목록을 4단계 칸반 레인으로 정렬하고, 케이스 상세(`/cases/<id>`)에서는 `Pact` 태스크·결정 의존성 방향 그래프(`FlowGraph`)와 태스크 실행 칸반 보드를 함께 렌더링합니다.

### 4.3 `hub-ui` · `releases-ui` — 계보 방향 그래프 및 연결 흐름 칸반

- **`hub-ui` 파생·반출 계보 그래프 및 상태 칸반**: 콘솔 구역 스위치에 따라 `/api/secure/hub` 또는 `/api/open/hub`만 호출합니다. 상단에 정본 파생(`derived_from`, 실선)과 반출 공개본(`declassified_from_uri`, 점선 — `secure` 전용) 방향 그래프를 그리고, 하단 칸반 보드(`오염 · 정제 대기` / `재검토 필요` / `검증 정본 · 공개본`)에서 산출물 본문 리더(`details.doc-reader`, `textContent` 전용)를 열람합니다.
- **`releases-ui` 추적 그래프 및 마일스톤·릴리즈 칸반**: `1. 피드백 수렴 → 2. 이슈 추적 → 3. 해결 케이스 → 4. 릴리즈 트레인` 4열 연결 흐름 그래프(`trace-graph`)와 테스트 마일스톤 관문 칸반, 릴리즈 단계별 칸반을 함께 표시합니다.

### 4.5 비용 · 토큰 · 관문 효율 관제 뷰 (`cost-ui` / `UsageProjection`, 목표)

원장 스키마 추가 없이 `cell.completed`와 `gate.evaluated`를 구역 범위 내에서 집계(`GET /api/telemetry/usage`)하여 **직군 좌석(`Seat`)별 · 하네스(`Delegate`)별 · 케이스별 누적 토큰, 재시도 낭비 토큰(`retry_waste_tokens`), 첫 시도 관문 통과율(`first_pass_gate_rate`), 예산 소진액**을 막대 비교와 고정폭 수치 표(`tabular-nums`)로 제시합니다.

### 4.4 `seats-ui` — 9대 표준 직군 카탈로그 및 `Role Dossier` 관리

- **프로비저닝 탭**: 9대 표준 직군(`backend-dev` ~ `security-auditor`, `qa-release` 포함) 프리셋 카드에서 새 도메인 `Seat`(예: `payments-api`)를 생성하고 허용 허브 네임스페이스와 `EndpointProfile`을 바인딩합니다.
- **`Role Dossier` 숙성·감사 탭**:
  - 토큰 예산 게이지(`활성 토큰 / 4,096 토큰`), 항목당 상한(`256 토큰`), 에피소드 버퍼(`최대 16건`, 드림 트리거 `5건`) 표시
  - `standing_corrections`(관리자 고정 원칙 및 `declassified_from` 출처 배지), `semantic_principles`(`applies_when` 조건 및 근거 케이스 링크 포함), 단기 리플렉션 에피소드 버퍼, 최근 **드림(Dream)** 공고화 가감 내역 열람
  - 잘못 학습된 원칙을 관리자가 즉시 삭제(`DELETE /api/seats/{seatId}/dossier/{entryId}` → 전역 원장에 `dossier.pruned` 기록)하거나 핀 고정(`pinned`) 토글

---

## 5. Go BFF (`cmd/nerv-web`) 서빙 및 보안 규약

1. **루프백 · `0600` 유닉스 소켓 강제 · 볼트 분리 · 전 경로 인증 · CSRF/DNS 리바인딩 방어**: 기본 리슨 주소는 `127.0.0.1:18180`(또는 `-unix <sock>` `0600` 유닉스 소켓)이며 비루프백 주소는 명시적 플래그 없이는 기동을 거부합니다. 자격 증명은 `/tmp` 밖의 사용자 소유 `0700` 볼트(`$XDG_RUNTIME_DIR/nerv-web-credentials` 또는 `~/.nerv/run/web-credentials`)에 관리자 토큰(`web-session.token`)과 `open` 전용 토큰(`web-open.token`)을 별도 `0600` 파일로 분리 저장하고 샌드박스에서 마스킹합니다. 모든 `/api/*` 경로에 인증·`Host` 허용목록을 강제하며, 쿠키 인증 상태 변경 요청에는 비어 있지 않은 동일 출처 `Origin`과 `Sec-Fetch-Site` 검사를 요구합니다. 또한 `open` 구역 샌드박스는 IPv4(`127.0.0.1`)와 IPv6(`[::1]`) 루프백 접속이 모두 커널에서 차단됩니다.
2. **GWT 캐시 헤더 불변식**:
   - `index.html`, `*/<module>.nocache.js`, `/api/*`: `Cache-Control: no-store` (코드 재컴파일 시 브라우저가 구버전 부트스트랩 스크립트를 잡는 현상 차단)
   - `*/<md5>.cache.js`, `/vendor/*`, `/fonts/*`: `Cache-Control: public, max-age=31536000, immutable`
3. **Clean URL 분리 (`handbook` #166 규약)**: `/cases/CASE-18` 같은 브라우저 직접 진입 경로는 `Accept` 헤더가 `text/html`을 포함하고 `application/json`이 아닐 때만 `shell-ui`의 `index.html`로 폴백하며, API 경로(`/api/*`)와 절대 섞이지 않게 분리합니다.

---

## 6. Material Design 3 디자인 토큰 및 테스트 표준

### 6.1 디자인 언어 (`console.css`)
- **하드코딩 색상 금지**: 모든 모듈 CSS는 `console.css`가 정의한 MD3 시스템 토큰(`--md-sys-color-surface-container-*`, `--md-sys-color-primary`, `--md-sys-color-error-container` 등)만 참조하며, 배경 컨테이너 토큰을 쓸 때는 반드시 짝이 되는 `on-*-container` 전경 토큰을 함께 지정합니다.
- **수치 가독성**: ETA(`P50~P85`), 예산 타이머, 기준선/실측 지표, 토큰 사용량에는 `font-variant-numeric: tabular-nums`를 적용해 실시간 갱신 시 레이아웃 흔들림을 막습니다.

### 6.2 JsInterop 및 테스트 작성 규칙
- **JsInterop 제약 준수**: `@JsType(isNative = true)` DTO 클래스는 어떠한 부모 클래스나 인터페이스(`java.io.Serializable` 포함)도 상속·구현하지 않으며, `@JsOverlay` 메서드 안에서 재귀 호출이 필요하면 별도 `static` 헬퍼로 위임합니다.
- **구체적 셀렉터 및 양방향 검증**: 모든 조작 요소에는 고유 CSS 클래스(예: `.nerv-seat-prune-btn`) 또는 `data-case-id` 속성을 부여합니다(`:first-child` 의존 금지). 각 화면 모듈의 `GwtTestSpec`은 단순 존재 확인(`shouldNotBeNull`)에 그치지 않고 **결정 승인 클릭 → 요청 페이로드 검증 → 실시간 이벤트 반영 후 카드 소거/배지 감소**까지 데스크톱(`1280×800`)과 모바일(`390×844`) 두 뷰포트에서 검증합니다.
