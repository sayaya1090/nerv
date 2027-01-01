# ext-host-ui (Host Data Rendering Example)

`ui_mode: "host_data"` + `extensions: ["api.read", "api.command", "ui.host_data"]`를 선언한 예제 플러그인입니다.

- `frame.html`이나 게스트 JS 없이 WASM `read`가 `schema: "nerv.host-ui.v1", version: 1` JSON을 반환하면 NERV 호스트 콘솔이 표(`table`)·차트(`chart`)·폼(`form`)을 직접 렌더링합니다.
- 폼 제출 시 호스트가 입력 검증 후 `POST /api/packages/ext-host-ui/command` 권한·승인을 확인하고 결과를 플러그인 전용 네임스페이스에 저장합니다.
