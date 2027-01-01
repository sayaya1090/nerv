# ext-design-system (Shared Design System Example)

`ui_mode: "design_system"` + `extensions: ["api.read", "ui.iframe", "ui.design_system"]`를 선언한 예제 플러그인입니다.

- 격리된 `sandbox="allow-scripts"` iframe 안에서 실행되며 특정 UI 프레임워크를 강제하지 않습니다(바닐라 DOM, React, Vue, Svelte 등 자유 선택).
- 호스트가 `nerv:init` 및 `nerv:theme` 메시지로 NERV 디자인 토큰(`--bg`, `--surface`, `--text`, `--accent`, `--border` 등)과 다크/라이트 테마 변경을 실시간 동기화합니다.
- 권한 회수·제거 시 `onCleanup`과 호스트 `MutationObserver`가 즉시 정리됩니다.
