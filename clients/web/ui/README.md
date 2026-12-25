# NERV 운영 콘솔

저장소 루트에서 `make install`(컴파일된 콘솔을 단일 `nerv-web` 바이너리에 내장해 `~/.local/bin`에 설치) 후 임의 서비스 디렉터리에서 `nerv-web`을 실행하거나, 개발 중에는 `make console`을 실행하고 http://127.0.0.1:18180 을 엽니다. 기본 상태 디렉터리는 `.nerv/state`이며 다른 디렉터리를 사용할 때는 `NERV_DATA_DIR`(또는 `-state`)를 지정합니다. 세션 연결 화면에는 해당 디렉터리의 관리자 토큰 파일 `web-session.token` 또는 열람 토큰 파일 `web-open.token`의 값을 입력합니다. 브라우저는 토큰을 탭 메모리에만 보관합니다.

`make console-build`는 아홉 GWT 진입 모듈(`shell-ui`, `inbox-ui`, `cases-ui`, `hub-ui`, `seats-ui`, `releases-ui`, `agents-ui`, `cost-ui`, `settings-ui`)과 공통 라이브러리(`nerv-bridge`, `ui-components`), 한/영 언어팩을 컴파일해 `clients/web/ui/build/console`에 배치합니다. `make build-embedded`는 이 산출물을 `go:embed`로 `nerv-web` 실행 파일 안에 내장하며, 개발 중 외부 디렉터리를 덮어쓸 때만 `nerv-web -static <dir>`를 명시합니다(암묵적 작업 디렉터리 자산은 신뢰하지 않음). 셸은 작업 흐름 중심 6개 메인 메뉴(`결정 수신함`, `케이스`, `릴리즈 및 배포`, `산출물 저장소`, `컴패니언`, `설정 및 진단`)와 좌측 하단 `노드 관리`(`#open-node-admin`) · 상단 컨텍스트 배지(`#scope-context-badge`)를 제공하며, `/companions`·`/agents`·`/cost`는 컴패니언 하위 통합 탭(`#companion-subtabs`: `컴패니언` / `런타임 · 스케줄러` / `비용 · 품질`)으로 연결됩니다(기존 `/agents`, `/cost`, `/seats` URL 하위 호환 유지). 프로비저닝 위자드(`/setup`, `/workspaces/new`, 클러스터 합류 `/workspaces/new?mode=join`), 다크/라이트 테마(`color-theme`), 일회용 티켓 기반 단일 WebSocket 스트림(`/api/stream`)을 탭당 하나씩 관리하며, 외부 커넥터가 연결된 케이스, 이슈, 릴리즈에는 원본 트래커 바로가기 링크(`.ext-link`)를 표시합니다.

주요 화면 UX 특징:
- **결정 수신함 (`/inbox`)**: 결정 선택은 검토 당시의 수신함 스냅샷으로 제출하며(충돌 시 최신 목록 갱신), `.inbox-inline-preview`에서 연결 PR·최신 요약·상세 원문 발췌를 화면 이탈 없이 바로 펼쳐보고 결정할 수 있습니다. `case_propose` 카드는 목표·담당 컴패니언·시간 한도를 인라인 편집해 바로 승인할 수 있습니다.
- **케이스 (`/cases`) & 릴리즈 (`/releases`)**: 목록/칸반 카드의 저빈도 메타데이터는 `.card-meta-details` 접힘 영역으로 정리하고, 상세 상단에는 단일 핵심 CTA 바(`#case-primary-cta-bar`, `#release-primary-cta-bar`)를 배치했습니다. `/releases/new`는 포함 케이스의 열린 PR 자동 Merge(`#new-rel-auto-merge`, 기본 ON)와 `candidate_sha` 자동 갱신을 지원합니다.
- **컴패니언 (`/companions`) · 런타임/스케줄러 (`/agents`) · 비용 (`/cost`)**: `#companion-subtabs`로 3개 운영 뷰를 1클릭 전환합니다. `/agents`는 통합 스케줄러(시스템 잡 + 컴패니언 자율 루틴 CRUD·즉시 실행·딥링크 `/agents?seat=<id>`)의 정본 화면이며, `/companions/<id>`에서는 `#seat-routines-panel`로 배정된 루틴 조회·토글·즉시 실행 및 `/agents` 편집 딥링크를 제공합니다. `/cost`는 `COMPANION EFFICIENCY` 아이브로우와 기간(`전체`/`최근 7일`/`최근 30일`)·대상 검색 필터를 제공합니다.
- **설정 및 진단 (`/settings`) & 노드 전역 관리 (`#open-node-admin`)**: 노드 관리 모드에서는 4개 위계 카테고리 탭(`노드 상태 · 핵심 정책`, `워크스페이스 · 운영 자원`, `클러스터 · 원격 협업`, `접근 제어 · 개인 환경`)과 피어 실시간 상태·버전 프로브 및 클러스터 업데이트 패널을 제공하며, 워크스페이스 스코프 설정 화면에서도 해당 워크스페이스의 원격 노드 페어링과 연결 자원을 직접 관리할 수 있습니다. 전 화면 칩 그룹(`md-chip-set`, `.chips`, `.rel-case-chips` 등)에는 공통 하단 여백과 행간이 적용되어 있습니다.

Material Web 컴포넌트는 [sayaya-ui v2.5.0.9](https://github.com/sayaya1090/sayaya-ui/releases/tag/v2.5.0.9)의 로컬 번들을 사용합니다. 브라우저가 index.html의 SHA-256 무결성 값으로 번들을 검증합니다.

브라우저 회귀 검증은 빌드 후 `clients/web/ui/test`에서 `npm ci`, `npx playwright install chromium`, `npm test` 순서로 실행합니다. 테스트는 임시 상태 디렉터리와 별도 루프백 서버를 사용합니다.

## 공개 데모 (GitHub Pages)

`demo/`는 실제 서버 없이 브라우저 안의 가짜 API로 콘솔을 체험하는 정적 데모입니다. 모든 데이터는 가짜이며 새로고침하면 처음 상태로 돌아갑니다. 원본 콘솔 소스는 바꾸지 않고, `demo/build-demo.mjs`가 빌드 산출물의 복사본에만 하위 경로와 가짜 API를 주입합니다. 콘솔 코드가 바뀌어 치환 대상이 맞지 않으면 데모 빌드가 실패합니다.

- 로컬: 저장소 루트에서 `make console-demo` 후 http://127.0.0.1:18571/nerv/
- 배포: `main`에 `clients/web/ui/**` 변경이 들어오면 `.github/workflows/console-demo-pages.yml`이 콘솔을 빌드하고, `demo/demo-smoke.cjs` 브라우저 검증을 통과한 경우에만 공개 저장소 `sayaya1090/nerv-demo`의 `gh-pages`에 게시합니다(https://sayaya1090.github.io/nerv-demo/). nerv는 비공개라 요금제상 Pages를 직접 쓸 수 없어 빌드 결과물만 별도 저장소에 올립니다. 시크릿 `NERV_DEMO_DEPLOY_KEY`가 필요합니다.
- 데모 토큰: 관리자 `demo-manager`, 열람자(open 구역) `demo-viewer`. 로그인 화면의 체험 버튼으로도 들어갈 수 있습니다.

## GWT 모듈 클린 아키텍처 가이드 (`domain` · `usecase` · `interfaces`)

신규 기능 추가나 리팩토링 시 MAGI 웹 콘솔과 동일한 3계층 구조를 적용해 정책·상태 로직을 GWT/DOM 의존 없이 JVM 단위 테스트(JUnit 5)로 빠르게 검증합니다. 1차 파일럿은 `inbox-ui`에 적용되어 있습니다.

### 계층 구조 및 의존 방향
```
interfaces (DOM 뷰 · Host*Source 어댑터)
    ↓
usecase (*Store 상태 저장소 · *Source 포트 인터페이스)
    ↓
domain (순수 Java 판정·분류·정렬 정책 · 불변 DTO)
```

- **`domain`**: GWT(`com.google.gwt.*`), `elemental2`, `Host.*` import를 금지합니다. 순수 Java로 분류(`DecisionFilter`), 정책(`BatchPolicy`), 불변 모델(`DecisionCardModel`)을 정의합니다.
- **`usecase`**: `ui-components`의 순수 Java 반응형 상태 셀 `StateValue<T>`(`BehaviorSubject` 의미론)로 `*Store`를 구현하고, 외부 부작용(JS 브리지·API 호출·이벤트 구독)은 `*Source` 포트 인터페이스 뒤에 둡니다.
- **`interfaces`**: `Host*Source`가 `Host.*` / `Live.*` 호출을 캡슐화하고, 진입점·뷰 클래스는 Store 상태를 구독해 DOM만 렌더링합니다.
- **JVM 단위 테스트 (`<module>/src/test/java`)**: `Fake*Source` 테스트 더블을 주입해 GWT 컴파일 없이 `./gradlew test`로 정책과 상태 전이를 직접 검증합니다.

### 후속 화면 확산 로드맵
| 모듈 | 권장 `domain` | 권장 `usecase` | 권장 `interfaces` |
|---|---|---|---|
| `inbox-ui` (1차 완료) | `DecisionFilter`, `BatchPolicy`, `DecisionCardModel` | `InboxStore`, `InboxSource` | `HostInboxSource`, `Inbox`, `InboxDecisionCard` |
| `releases-ui` | `ReleaseFilter`, `MilestoneGatePolicy`, `ReleaseSummaryModel` | `ReleaseStore`, `ReleaseSource` | `HostReleaseSource`, `Releases`, `ReleaseDetailCard` |
| `cases-ui` | `CaseFilter`, `CaseStepPolicy`, `CaseCardModel` | `CasesStore`, `CasesSource` | `HostCasesSource`, `Cases`, `CaseDetailPanel` |
| `seats-ui` | `SeatFilter`, `RoleEditorPolicy`, `SeatCardModel` | `SeatsStore`, `SeatsSource` | `HostSeatsSource`, `Seats`, `SeatEditorForm` |
