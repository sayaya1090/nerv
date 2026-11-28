# NERV 운영 콘솔

저장소 루트에서 `make console`을 실행하고 http://127.0.0.1:18180 을 엽니다. 기본 상태 디렉터리는 `.nerv/state`이며 다른 디렉터리를 사용할 때는 `NERV_DATA_DIR`를 지정합니다. 세션 연결 화면에는 해당 디렉터리의 관리자 토큰 파일 `web-session.token` 또는 열람 토큰 파일 `web-open.token`의 값을 입력합니다. 브라우저는 토큰을 탭 메모리에만 보관합니다.

`make console-build`는 일곱 GWT 진입 모듈과 공통 라이브러리를 컴파일해 `clients/web/ui/build/console`에 배치합니다. 같은 디렉터리를 `nerv-web -static`에 전달할 수 있습니다. 셸이 서버 메뉴와 브라우저 경로를 연결하고 인증 헤더가 필요한 SSE 연결을 탭당 하나씩 관리합니다. 결정 선택은 검토 당시의 수신함 스냅샷으로 제출하며, 충돌 응답이 오면 최신 목록을 표시합니다.

Material Web 컴포넌트는 [sayaya-ui v2.5.0.9](https://github.com/sayaya1090/sayaya-ui/releases/tag/v2.5.0.9)의 로컬 번들을 사용합니다. 브라우저가 index.html의 SHA-256 무결성 값으로 번들을 검증합니다.

브라우저 회귀 검증은 빌드 후 `clients/web/ui/test`에서 `npm ci`, `npx playwright install chromium`, `npm test` 순서로 실행합니다. 테스트는 임시 상태 디렉터리와 별도 루프백 서버를 사용합니다.
