# 같은 읽기 계약을 두 방식으로 구현하기

[공개 v1 명세](external-plugin-v1.md)의 `ext-demo@1.0.0`이 현재 공간의 ID와 이름만 돌려준다. 두 경로는 서로 다른 시험용 배포본이다. 동일 ID·버전으로 함께 등록하거나 실제 발행한 바이트를 바꾸지 않는다.

| 단계 | 직접 구현 | [SDK](plugin-sdk.md) |
|---|---|---|
| 소스 | [main.go.tmpl](examples/protocol-v1/main.go.tmpl) 전체를 main.go로 복사 | `nerv-plugin init demo ext-demo`가 [진입점](../../sdk/example/main.go.tmpl)과 SDK를 생성 |
| 읽기 | 표준 라이브러리로 크기·계약·대상·작업·공간·권한을 확인하고 선택 필드만 출력 | `plugin.Release(read, nil)`과 `Serve`가 검사하고 read가 `host.Workspace()` 반환 |
| 빌드 | Go WASI 컴파일, Python 표준 라이브러리로 식별자·ZIP·매니페스트 생성 | validate → test → pack → inspect. 기본 iframe도 포함 |
| 검사 | 두 경로 모두 [verify.py](examples/protocol-v1/verify.py)가 ZIP 해시와 서버 식별자를 대조 | 같은 [Node 호스트](examples/protocol-v1/host.cjs)가 WASI 표준 입출력으로 검사 |

## 다른 언어로 같은 메시지 검사

[read.py](examples/protocol-v1/read.py)는 Python 표준 라이브러리로 요청을 검사하고 응답을 만든다. read.py와 host.cjs만 별도 폴더에 두고 `node host.cjs read.py`를 실행한다. SDK 예제와 같은 입력·출력·실패 검사를 사용한다. Python 프로세스는 독립 시험용이며 현재 NERV에 설치할 수 없다. 실제 WASI 번들까지 만드는 직접 구현에는 위 Go 예제를 사용한다.

## 독립 실행

직접 구현에는 위 main.go.tmpl, verify.py, host.cjs 세 파일과 Go 1.26, Python 3.9+, Node 24만 필요하다. 세 파일을 빈 폴더에 받아 그곳에서 `python3 verify.py direct`를 실행한다. NERV 저장소, SDK, CLI, 실행 중인 서버가 필요 없다. SDK 경로는 같은 폴더에서 `python3 verify.py sdk --sdk /absolute/path/to/nerv-plugin`을 실행한다. 매번 새 출력 경로를 지정한다. 각 결과의 `server.wasm`은 `node host.cjs direct/server.wasm` 또는 `node host.cjs sdk/server.wasm`으로 다시 확인할 수 있다.

저장소 루트에서 두 경로를 한 번에 재현하려면 다음을 실행한다. 마지막 줄은 직접 만든 번들에 대한 추가 호환성 검사다.

```sh
set -eu
work=$(mktemp -d "${TMPDIR:-/tmp}/protocol.XXXXXX")
cp -R docs/onboarding/examples/protocol-v1 "$work/spec"
node "$work/spec/host.cjs" "$work/spec/read.py"
python3 "$work/spec/verify.py" "$work/direct"
go build -trimpath -o "$work/nerv-plugin" ./cmd/nerv-plugin
python3 "$work/spec/verify.py" "$work/sdk" --sdk "$work/nerv-plugin"
"$work/nerv-plugin" inspect "$work/direct/demo/dist"
```

세 번 모두 `PASS read=1 rejected=8`이 필요하다. 성공 응답 전체를 비교하고 ID·버전·계약 불일치, command, 빈 공간 ID, 권한 누락, 초과 크기, 깨진 JSON은 각각 종료 코드 1과 빈 stdout을 요구한다. 입력마다 일회성 자식 프로세스를 순차 실행한다. 짧은 시험 전용 Node 24 호스트는 추가 최적화 컴파일을 피하려고 `--liftoff-only --no-wasm-tier-up`을 사용한다. 입력별 경과 시간과 종료 상태를 기록한다. 2초 시간 초과나 신호 종료는 실패다. 이 시험의 종료 코드는 예제 규칙이다.

이 호스트는 신뢰하는 로컬 예제 전용이다. Node WASI는 보안 격리를 제공하지 않는다. `signature=unchecked`는 서명 검사 전 상태다. 운영 키를 넣지 않는다. 서명·설치·권한 회수·화면은 [실행기](plugin-runtime.md)와 [인수표](plugin-acceptance.md)에서 별도로 검증한다.
