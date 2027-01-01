# 외부 플러그인 개발 SDK v1 · #1312

[매니페스트 계약](external-plugin-v1.md)의 SDK 1.0.0을 지원한다. Go 1.26과 Node.js 24를 사용한다. 생성한 프로젝트는 Go 표준 라이브러리와 동봉한 SDK만 사용한다. 설치, 서명 키 관리, [호스트 격리 실행](plugin-runtime.md)은 별도 단계다.

## 처음 만들기

저장소에서 CLI를 한 번 빌드한다. 이후 개발자에게는 이 실행 파일만 전달해도 된다.

```sh
work=$(mktemp -d "${TMPDIR:-/tmp}/sdk.XXXXXX")
go build -trimpath -o "$work/nerv-plugin" ./cmd/nerv-plugin
cd "$work"
./nerv-plugin init demo ext-demo
./nerv-plugin validate demo
./nerv-plugin test demo
./nerv-plugin pack demo
./nerv-plugin inspect demo/dist
```

- init은 새 디렉터리에 Go 모듈, SDK 사본, 서버와 화면 예제, 테스트 및 manifest.json을 만든다. 기본 권한은 workspace.read 하나다. 소스의 artifact_sha256은 0으로 채운 자리표시자다.
- validate는 #1311 Parse, 진입점, 화면 구문, WASI 컴파일, 번들 구조를 확인한다. test는 추가로 Go 테스트와 UI가 있으면 Node 테스트를 실행한다. **신뢰하는 개발 프로젝트에서만 실행한다.** 특히 테스트는 개발자 권한으로 로컬 코드를 실행한다.
- pack은 서버와 선언된 화면을 다시 빌드하고 dist에 artifact.bin과 해시를 반영한 manifest.json을 쓴다. 기존 폴더는 덮어쓰지 않는다. 버전 갱신 시 이전 dist를 보관한 뒤 새로 빌드한다.
- inspect는 배포 폴더의 선언·해시·구조와 WASM 구문 및 진입점을 확인한다. 로컬 검사 성공은 `signature=unchecked`로 표시한다. 발행 전에 source 및 key_id를 등록한 값으로 설정하여 다시 패키징하고, 생성된 manifest.json의 바이트 전체에 분리 서명한다. 설치기는 #1311 Verify와 번들 검사를 모두 거쳐야 한다.
- 잘못된 SDK 버전은 incompatible_version, 선언되지 않은 권한은 invalid_manifest, 누락 파일은 missing_input과 파일명, 잘못된 진입점은 invalid_entrypoint 또는 missing_ui_entrypoint, 해시 불일치는 integrity_mismatch로 종료한다.

## 백엔드

생성한 프로젝트의 모듈 경로 `example.org/plugin`을 유지한다. CLI는 이 모듈의 sdk 패키지에 ID·버전·권한을 링크한다. main.go의 `plugin.Release(read, nil)`에 이름이 있는 함수를 연결하고 `Serve(os.Stdin, os.Stdout)`를 한 번 호출한다. 명령을 사용하려면 api.command와 plugin.data.write를 함께 선언하고 두 번째 인자를 command 함수로 바꾼다.

```go
func command(host *plugin.Host, body json.RawMessage) (any, error) {
    if err := host.Put("selection", body); err != nil {
        return nil, err
    }
    return true, nil
}
```

호스트는 한 호출마다 stdin에 최대 256 KiB JSON을 전달한다. 예제 요청은 다음과 같다.

```json
{"contract_version":1,"id":"ext-demo","version":"1.0.0","operation":"read","workspace":{"id":"qa","name":"Demo"},"grants":["workspace.read"]}
```

기본 응답은 `{"contract_version":1,"data":{"id":"qa","name":"Demo"}}`다. command에는 request_id와 payload를 전달한다. Host.Workspace는 현재 공간을 반환하고 Host.Cases는 case.read 선언과 승인이 있을 때 호스트가 선별한 cases를 반환한다. Host.Put은 명령에서만 자기 영역의 쓰기를 응답의 writes에 모은다. 실패하면 쓰기를 반환하지 않는다.

#1313 실행기는 입력 데이터 노출 전과 응답 반영 전에 범위와 권한을 직접 확인한다. 게스트는 임의의 stdout을 작성할 수 있다. 호스트가 request_id 일치 여부, 키와 크기, 네임스페이스, 승인 회수를 재검사하고 성공한 응답의 data만 화면에 전달한다. 원시 토큰이나 다른 공간의 데이터를 게스트에 넘기지 않는다.

## 화면

4가지 UI 모드(`none`, `host_data`, `design_system`, `isolated_iframe`)와 호스트 표·차트·폼 렌더러 계약은 [플러그인 UI 모드 계약](plugin-ui-modes.md)을 참고한다.

ui.iframe이 있으면 ui.js에 `const messages = {ko: {...}, en: {...}}`와 `function mount(root, {read, command, lang, t, onCleanup})`를 선언한다. async 함수도 가능하다. t는 현재 언어, 영어, 키 순으로 조회한다. 화면은 root 안에서만 그린다. onCleanup에 구독 해제를 등록하거나 mount에서 정리 함수를 반환한다.

호스트는 sandbox="allow-scripts" 프레임에 nerv:init과 전용 MessagePort를 전송한다. SDK는 부모 창과 featureId, workspaceId, revision을 확인한다. read()는 GET read, command(body)는 선언된 경우에만 POST command를 요청한다. 경로는 /api/packages/{id}/ 아래로 고정한다. 호스트는 요청 id에 맞춰 ok와 data 또는 status·error를 반환한다. 재초기화와 pagehide 시 포트·미결 요청·정리 함수를 회수한다. 호스트도 권한 회수 시 포트와 프레임을 폐기한다.

## 배포 파일과 재현

artifact.bin은 압축하지 않은 ZIP이다. `{id}@{version}/server.wasm`과 선택한 경우 `{id}@{version}/frame.html`을 이 순서로 담는다. WASI Preview 1 모듈 첫 사용자 정의 섹션 nerv.plugin과 HTML 첫 주석에 같은 ID@버전을 기록한다. sdk/pluginbundle.Inspect는 경로·개수·형식·16 MiB 제한·식별자를 검사하고 디스크에 풀지 않는다. 이 표시는 발행자 신뢰를 보장하지 않는다. 설치 시 실제 WASM 유효성, 허용 import, 실행 한도와 서명 검증을 별도로 강제한다.

```sh
go test -race ./sdk/... ./cmd/nerv-plugin ./cmd/nerv-plugin-check
python3 scripts/verify-plugin-sdk.py
```

재현 스크립트는 임시 디렉터리에서 새 HOME·Go 캐시와 GOPROXY=off를 사용한다. 생성된 예제만 Node의 실험적 WASI로 호출한다. Node WASI는 신뢰되지 않은 코드의 격리 수단으로 사용하지 않는다. 선택 브라우저 검사는 clients/web/ui/test에서 npm ci 후 저장소 루트에서 `NERV_CHROME_CHANNEL=chrome python3 scripts/verify-plugin-sdk.py --browser`로 실행한다. 실제 셸 로더에 모의 카탈로그와 조회 응답을 연결한다.

## 독립 호스트와 교차 검사

[직접 구현과 SDK 비교](protocol-demo.md)의 동일한 9개 입력으로 서버 배포본을 확인한다. SDK와 프레임은 저장소 루트에서 `python3 scripts/verify-plugin-sdk.py --browser`로 별도 검증한다. Playwright와 Chromium이 필요하다. 생성·검사·패키징 성공 후에도 [신뢰 등록](plugin-runtime.md)과 [인수표](plugin-acceptance.md)의 호스트 검증이 남는다.

## 외부 서비스

[서비스 계약 v1](../../sdk/services.md)에 서명 대상 선언, 호스트 승인, 인터페이스 협상, SDK를 쓰지 않는 Python 예제와 독립 WASI 호스트 검사 방법이 있다. 기존 SDK의 read 처리기로 주입 요청과 이벤트를 받는다.
