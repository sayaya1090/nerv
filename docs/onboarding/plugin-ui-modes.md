# 외부 플러그인 UI 모드 및 호스트 렌더러 계약 (#1552)

NERV 외부 플러그인은 매니페스트(`ui_mode` 및 `extensions`)와 SDK에서 4가지 UI 제공 방식을 선택할 수 있습니다. 기존 매니페스트(`ui_mode` 미선언)는 100% 하위 호환됩니다.

## 1. 4가지 UI 모드 비교

| 모드 (`ui_mode`) | 필수 `extensions` | 번들 `frame.html` | 설명 및 사용처 |
| --- | --- | :---: | --- |
| `none` | `["api.read"]` (UI 확장 없음) | 없음 | 화면 없는 백엔드/프로젝션 전용 플러그인 |
| `host_data` | `["api.read", "ui.host_data"]` (+ 선택 `api.command`) | 없음 | 게스트 스크립트 없이 버전이 명시된 JSON(`nerv.host-ui.v1`)으로 호스트가 표·차트·폼을 직접 렌더링 |
| `design_system` | `["api.read", "ui.iframe", "ui.design_system"]` | 필수 | 격리 iframe 안에서 NERV 공통 디자인 토큰·테마(`color-theme`) 실시간 동기화. 특정 UI 프레임워크 비강제 |
| `isolated_iframe` | `["api.read", "ui.iframe"]` | 필수 | 자체 스타일·프레임워크를 자유롭게 사용하는 격리 iframe (기존 기본값 호환) |

CLI 스캐폴딩:
```sh
nerv-plugin init my-plugin ext-my-plugin --mode host_data
nerv-plugin init my-plugin ext-my-plugin --mode design_system
nerv-plugin init my-plugin ext-my-plugin --mode isolated_iframe
nerv-plugin init my-plugin ext-my-plugin --mode none
```

## 2. 호스트 데이터 렌더링 스키마 (`nerv.host-ui.v1`)

`ui_mode: "host_data"` 플러그인의 `GET /api/packages/{id}/read` 응답은 다음 형식과 버전을 따라야 합니다.

```json
{
  "schema": "nerv.host-ui.v1",
  "version": 1,
  "title": "제목",
  "subtitle": "설명",
  "blocks": [
    { "type": "table", "id": "t1", "title": "표", "columns": [{"key":"k","label":"열"}], "rows": [{"k":"값"}] },
    { "type": "chart", "id": "c1", "title": "차트", "chart_type": "horizontal_bar", "unit": "ms", "series": [{"label":"A","value":42,"max":100,"tone":"done"}] },
    { "type": "form", "id": "f1", "action_id": "save", "title": "폼", "submit_label": "저장", "fields": [{"name":"limit","label":"임계치","type":"number","required":true,"min":1,"max":1000}] }
  ]
}
```

- **임의 스크립트 차단**: 모든 문자열은 `textContent`로만 렌더링되며 원시 HTML/스크립트는 실행되지 않습니다. 스키마·버전 불일치 또는 미지원 블록 타입은 오류 배너(`unsupported_host_ui_schema` / `unsupported_host_ui_block`)로 차단됩니다.
- **입력·명령 검증 및 권한 확인**: 폼 제출 전 호스트가 필수값·숫자 범위·길이·패턴·선택 옵션을 검증하며, `api.command` + `plugin.data.write`가 선언·승인된 경우에만 `POST /api/packages/{id}/command`를 호출합니다.

## 3. 보안·격리·정리 및 미지원 조합 사전 차단

- **미지원 조합 사전 안내**: `ui.host_data` + `ui.iframe` 동시 선언, `ui.iframe` 없는 `ui.design_system` 단독 선언, `ui_mode`와 `extensions` 불일치는 활성화 전 `pluginmanifest.Parse` / `ValidateUIMode` 단계에서 `unsupported_ui_combination`과 구체적 사유로 거부됩니다.
- **서명·승인·감사·워크스페이스 격리**: 기존 `pluginmanifest.Verify`, `pluginbundle.Inspect`, 워크스페이스 단위 승인 및 감사 체계를 그대로 유지하며 다른 워크스페이스 데이터 접근을 차단합니다.
- **권한 회수·제거 정리**: 권한 회수·비활성화·제거 또는 워크스페이스 전환 시 `AbortController` 취소, `MessageChannel`/`MutationObserver`/이벤트 리스너 해제, DOM·iframe 완전 정리를 수행합니다.

## 4. 공식 예제
- 호스트 데이터 렌더링: `examples/ext-host-ui/`
- 공통 디자인 시스템 연동: `examples/ext-design-system/`
- 자체 프레임워크 격리 화면: `examples/ext-notes/`, `sdk/example/`
