# NERV 운영 콘솔

저장소 루트에서 `make install`(컴파일된 콘솔을 단일 `nerv-web` 바이너리에 내장해 `~/.local/bin`에 설치) 후 임의 서비스 디렉터리에서 `nerv-web`을 실행하거나, 개발 중에는 `make console`을 실행하고 http://127.0.0.1:18180 을 엽니다. 기본 상태 디렉터리는 `.nerv/state`이며 다른 디렉터리를 사용할 때는 `NERV_DATA_DIR`(또는 `-state`)를 지정합니다. 세션 연결 화면에는 해당 디렉터리의 관리자 토큰 파일 `web-session.token` 또는 열람 토큰 파일 `web-open.token`의 값을 입력합니다. 브라우저는 토큰을 탭 메모리에만 보관합니다.

`make console-build`는 아홉 GWT 진입 모듈(`shell-ui`, `inbox-ui`, `cases-ui`, `hub-ui`, `seats-ui`, `releases-ui`, `agents-ui`, `cost-ui`, `settings-ui`)과 공통 라이브러리(`nerv-bridge`, `ui-components`), 한/영 언어팩을 컴파일해 `clients/web/ui/build/console`에 배치합니다. `make build-embedded`는 이 산출물을 `go:embed`로 `nerv-web` 실행 파일 안에 내장하며, 개발 중 외부 디렉터리를 덮어쓸 때만 `nerv-web -static <dir>`를 명시합니다(암묵적 작업 디렉터리 자산은 신뢰하지 않음). 셸이 서버 메뉴(`결정 수신함`, `케이스`, `산출물 저장소`, `컴패니언`(`/companions`, 구 `/seats` 호환), `릴리즈 및 배포`, `런타임 상태`, `비용 및 승인 품질`, `설정 및 진단`)와 브라우저 경로, 프로비저닝 위자드(`/setup`, `/workspaces/new`, 클러스터 합류 `/workspaces/new?mode=join`), 다크/라이트 테마(`color-theme`), 일회용 티켓 기반 단일 WebSocket 스트림(`/api/stream`)을 탭당 하나씩 관리하며, 외부 커넥터가 연결된 케이스, 이슈, 릴리즈에는 원본 트래커(GitHub 이슈/PR, GitLab 이슈/MR, Jira 업무 항목 등) 바로가기 링크(`.ext-link`)를 표시합니다.

주요 화면 UX 특징:
- **결정 수신함 (`/inbox`)**: 결정 선택은 검토 당시의 수신함 스냅샷으로 제출하며(충돌 시 최신 목록 갱신), `case_propose` 카드는 목표·담당 컴패니언·시간 한도를 인라인 편집해 바로 승인할 수 있습니다.
- **케이스 (`/cases`) & 런타임 상태 (`/agents`)**: 케이스 상세(`전체`/`개요`/`연결된 이슈`/`실행 계획`/`실행 이력`/`산출물` 탭) 및 런타임 상태 화면에서 결정 단계 도달 전에도 추가 지시 보내기·실행 중단(`POST /api/cases/{id}/steer`)과 이슈 트리아지/종결을 수행할 수 있으며, `/agents` 상단에는 상태별 필터 칩(`전체`/`실행 중`/`오류·점검 필요`/`대기`)과 빠른 검색을 제공합니다.
- **컴패니언 (`/companions`) & 비용 (`/cost`)**: 컴패니언 상세에서 최근 세션 드롭다운 선택과 워크스페이스 전환 시 목록 자동 갱신을 지원하며, `/cost`는 `COMPANION EFFICIENCY` 아이브로우와 기간(`전체`/`최근 7일`/`최근 30일`)·대상 검색 필터를 제공합니다.
- **설정 및 진단 (`/settings`)**: 노드 관리 모드에서는 4개 위계 카테고리 탭(`노드 상태 · 핵심 정책`, `워크스페이스 · 운영 자원`, `원격 피어 · 접근 제어`, `표시 · 개인 환경`)과 피어 실시간 상태·버전 프로브 및 클러스터 업데이트(릴리즈 피드 URL·수동 트리거) 패널을 제공하며, 워크스페이스 스코프 설정 화면에서도 해당 워크스페이스의 원격 노드 페어링과 연결 자원을 직접 관리할 수 있습니다.

Material Web 컴포넌트는 [sayaya-ui v2.5.0.9](https://github.com/sayaya1090/sayaya-ui/releases/tag/v2.5.0.9)의 로컬 번들을 사용합니다. 브라우저가 index.html의 SHA-256 무결성 값으로 번들을 검증합니다.

브라우저 회귀 검증은 빌드 후 `clients/web/ui/test`에서 `npm ci`, `npx playwright install chromium`, `npm test` 순서로 실행합니다. 테스트는 임시 상태 디렉터리와 별도 루프백 서버를 사용합니다.

## 공개 데모 (GitHub Pages)

`demo/`는 실제 서버 없이 브라우저 안의 가짜 API로 콘솔을 체험하는 정적 데모입니다. 모든 데이터는 가짜이며 새로고침하면 처음 상태로 돌아갑니다. 원본 콘솔 소스는 바꾸지 않고, `demo/build-demo.mjs`가 빌드 산출물의 복사본에만 하위 경로와 가짜 API를 주입합니다. 콘솔 코드가 바뀌어 치환 대상이 맞지 않으면 데모 빌드가 실패합니다.

- 로컬: 저장소 루트에서 `make console-demo` 후 http://127.0.0.1:18571/nerv/
- 배포: `main`에 `clients/web/ui/**` 변경이 들어오면 `.github/workflows/console-demo-pages.yml`이 콘솔을 빌드하고, `demo/demo-smoke.cjs` 브라우저 검증을 통과한 경우에만 공개 저장소 `sayaya1090/nerv-demo`의 `gh-pages`에 게시합니다(https://sayaya1090.github.io/nerv-demo/). nerv는 비공개라 요금제상 Pages를 직접 쓸 수 없어 빌드 결과물만 별도 저장소에 올립니다. 시크릿 `NERV_DEMO_DEPLOY_KEY`가 필요합니다.
- 데모 토큰: 관리자 `demo-manager`, 열람자(open 구역) `demo-viewer`. 로그인 화면의 체험 버튼으로도 들어갈 수 있습니다.
