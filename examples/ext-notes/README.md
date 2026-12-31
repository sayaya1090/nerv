# ext-notes · 독립 플러그인 예제

[SDK v1](../../docs/onboarding/plugin-sdk.md)으로 만드는 워크스페이스 메모 예제다. 호스트는 `NERV`의 내부 패키지를 예제에 연결하지 않는다. 서버는 프로젝트에 복사된 SDK와 Go 표준 라이브러리만 사용한다. 화면은 SDK의 전용 메시지 채널로 현재 워크스페이스와 버전을 조회하고 메모를 저장한다.

## 두 버전 만들기

Go 1.26, Node.js 24 환경에서 저장소 루트에서 실행한다. 이미 배포된 `nerv-plugin` 실행 파일을 쓰면 CLI 빌드 단계도 생략할 수 있다.

```sh
set -eu
work=$(mktemp -d "${TMPDIR:-/tmp}/ext-notes.XXXXXXXX")
go build -trimpath -o "$work/nerv-plugin" ./cmd/nerv-plugin
for version in 1.0.0 2.0.0
do
  dir="$work/$version"
  "$work/nerv-plugin" init "$dir" ext-notes
  cp examples/ext-notes/main.go.tmpl "$dir/main.go"
  cp examples/ext-notes/ui.js "$dir/ui.js"
  cp examples/ext-notes/ui.test.cjs "$dir/ui.test.cjs"
  node -e '
    const fs = require("node:fs");
    const [file, version] = process.argv.slice(1);
    const m = JSON.parse(fs.readFileSync(file));
    m.version = version;
    m.extensions.push("api.command");
    m.permissions.push("plugin.data.write");
    fs.writeFileSync(file, JSON.stringify(m));
  ' "$dir/manifest.json" "$version"
  "$work/nerv-plugin" test "$dir"
  "$work/nerv-plugin" pack "$dir"
  "$work/nerv-plugin" inspect "$dir/dist"
done
```

`1.0.0`은 명령이 전달한 메모를 그대로 저장한다. `2.0.0`은 앞뒤 공백을 제거한다. 두 버전 모두 공백뿐인 메모와 256바이트 초과 입력을 거부한다. 발행 전 검사 결과 `signature=unchecked`는 서명 검증 전 상태다.

## 설치 회귀 실행

Playwright 의존성은 `clients/web/ui/test`에서 `npm ci`로 준비한다. 설치된 Chrome을 사용하는 예시다. CI의 Playwright Chromium에서는 환경 변수를 생략한다.

```sh
NERV_CHROME_CHANNEL=chrome python3 -u scripts/verify-package-isolation.py
NERV_CHROME_CHANNEL=chrome python3 -u scripts/verify-package-isolation.py --matrix
```

첫 명령은 빈 호스트 한 구성, 두 번째는 #1310의 전체 조합을 검증한다. [회귀 코드](../../clients/web/ui/test/external-lifecycle.cjs)는 임시 디렉터리에서 SDK 프로젝트를 생성하고 일회용 Ed25519 키로 각 매니페스트 원본에 분리 서명한다. 개인 키는 저장하지 않는다. 신뢰 목록을 교체해 동일한 호스트 프로세스에 패키지를 제공하고 재기동도 같은 바이너리로 수행한다.

- 묶음에는 WASI 서버와 한국어·영어 화면이 들어간다. 서명된 매니페스트의 `ui.iframe`과 ID로 호스트가 메뉴 및 `/plugins/ext-notes` 경로를 만든다. [Chrome 검사](../../clients/web/ui/test/external-screen.cjs)는 실제 셸에서 메뉴를 선택해 격리된 화면과 명령 응답을 확인한다.
- 변조본과 버전 불일치는 등록되지 않아야 한다. 기동 실패 업데이트는 기존 버전의 API·화면·저장 데이터를 유지해야 한다. 설치 직후, 승인 회수, 전역 금지, 제거 시 접근을 차단한다.
- 두 공간의 승인과 버전, 구역 경계, 재기동 후 재승인, 이전 스냅샷 복원과 재설치를 검사한다. SDK v1에는 자체 저장값 조회 API가 없다. 회귀 코드는 임시 저장소의 활성 데이터 경로와 내용을 읽어서 대조한다. 화면의 저장 결과는 해당 명령의 응답이다.
- `EXTERNAL candidate`는 검사한 Git HEAD다. 로컬 미커밋 변경이 있으면 기준 SHA만 의미한다. CI는 체크아웃 SHA를 대조하고 실행 링크를 기록한다. `host`는 nerv-web 바이너리 SHA-256, `shell`은 정렬된 콘솔 파일의 상대 경로와 각 파일의 SHA-256으로 계산한 전체 해시다. 기동 전과 각 단계 종료 시 두 값이 모두 일치해야 한다.
