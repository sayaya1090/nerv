# 외부 플러그인 실행기 v1 · #1313

직접 구현 또는 [SDK](plugin-sdk.md)로 만든 배포본을 [매니페스트 계약](external-plugin-v1.md)에 따라 검증한다. 기본 설정에서는 외부 패키지를 읽지 않는다.

## 등록과 회수

관리자는 배포 디렉터리와 분리된 신뢰 파일을 `nerv-web -external-plugins /etc/nerv/plugins.json` 옵션으로 지정한다. 호스트 관리자만 파일과 상위 디렉터리를 변경할 수 있도록 한다. 다음 예시의 공개 키와 해시 자리에는 발행자와 별도로 확인한 값을 넣는다.

```json
[{
  "id": "ext-audit",
  "source": "trusted-registry",
  "version": "1.2.0",
  "key_id": "audit-2026",
  "public_key": "<32-byte Ed25519 public key in base64>",
  "manifest_sha256": "<64 lowercase hex characters>",
  "directory": "/srv/nerv/ext-audit/1.2.0/dist"
}]
```

- 절대 경로에 둔 `manifest.json` 원본 바이트, 그에 대한 64바이트 Ed25519 분리 서명 `manifest.sig`, `artifact.bin`을 사용한다. 개인 키는 필요 없다. 서명과 해시, 번들, WASI 모듈 인스턴스화를 모두 검사한 뒤 등록한다. 암묵적인 WASM 시작 섹션은 거부한다.
- [조직 결합도](org-coupling.md)를 제공하는 경우에만 위 신뢰 파일의 각 해당 버전 항목에 `"projection":"org.coupling.read"`를 추가한다. 매니페스트의 권한 선언과 일치하지 않으면 등록을 거부한다. 기존 결합도 배포본도 이 설정이 필요하다. 서명 검증과 공간별 승인은 그대로 적용된다.
- 파일은 최대 64 KiB, 32개 항목이다. 새 디렉터리에 배포본을 완성하고 신뢰 파일을 원자적으로 교체한다. 1초 주기로 목록을 읽으며 변경 없는 항목은 메모리의 검증된 사본을 유지한다. 디렉터리 안의 파일만 바꿔도 재로딩되지 않는다. 빈 배열은 전부 해제한다. 목록을 읽거나 해석할 수 없으면 기존 외부 등록을 회수한다. 교체 전 기존 승인을 폐기하므로 새 검증이 실패해도 이전 실행 권한은 복구되지 않는다.
- secure 관리자 경로 `/api/package-management`에서 노드 allow, 선언 위치의 install, 워크스페이스별 enable 순으로 진행한다. 설치 전 출처, 서명 상태, 요청 권한을 확인한다. install·update·remove는 preview 응답의 confirmation과 expected_revision을 사용한다. 변경된 등록이나 정책으로 재사용하면 409가 발생한다. 데이터 버전 변경은 이관 전까지 차단한다. 버전별 신뢰 목록과 롤백은 [관리 API](plugin-management.md)를 따른다.
- disable은 해당 공간만, 노드 deny와 등록 해제는 대상 패키지 전체의 실행을 취소한다. 재등록·재기동 후에는 다시 활성화해야 한다. 저장 데이터는 유지한다.

## 호출 경계

각 GET read 및 선택 POST command에서 노드, secure 구역, 공간, 기능, 제공자, 설치 버전과 승인 상태를 검사한다. 호스트는 SDK에 공간 ID·이름과 승인된 경우에만 해당 공간 업무의 ID·제목·상태를 전달한다. 명령 응답의 요청 ID를 대조하고 커밋 직전 다시 검사한다. plugin.data.write는 자체 네임스페이스에만 허용하며 저장된 JSON은 1 MiB로 제한한다.

호출마다 별도 자식 프로세스에서 wazero 인터프리터를 실행한다. WASI 게스트에는 환경 변수, 호스트 파일, 소켓, 인증 정보와 내장 콜백을 제공하지 않는다. 모듈 최대 16 MiB, 선형 메모리 64 MiB, 입력·출력 각 256 KiB, 초기화 5초, 게스트 실행 2초, 전체 8초, 패키지·공간당 동시 2건, 프로세스 전체 작업 슬롯 8개다. 초과 요청은 429, 비정상 종료·시간 초과·잘못된 응답은 503으로 처리하고 해당 공간의 실행 승인을 회수한다. 부모는 프로세스 생성 직전부터 초기화 완료 표식까지 5초를 적용한다. 자식은 `_start` 호출 직전에 별도 2초 타이머를 시작하고 호출 직후에도 경과 시간을 검사한다. 부모도 실행 시작 표식부터 완료 표식까지 독립적인 2초 타이머로 자식을 감시한다. 전체 8초에는 결과 전송과 종료가 포함된다. 각 상한은 경과 시간 기준이며 남은 시간을 다른 단계로 이월하지 않는다. 더 짧은 요청 기한과 취소는 유지한다. 일반과 race 호스트가 같은 정책을 사용한다. Go의 GOMEMLIMIT 128 MiB는 GC 목표이며 OS 수준의 RSS 상한이나 명령어 수 계량은 제공하지 않는다.

설치·교체·롤백 시 `WASI preflight`는 매니페스트 해시와 전체 검사 시간을 기록한다. `WASI register=true`는 등록 시 인스턴스화 검사다. 등록이 끝나면 게스트 시작 함수를 호출하지 않고 `stage=finish`, `execute=0s`를 기록한다. 종료 대기는 `finish`에 포함한다. 활성화 검사에서 `probe`는 한 번의 변경 안에서 1부터 시작하는 호출 순번이다. 조직 분석의 impact, diagnosis 순차 검사에서는 각각 1, 2다. 두 호출의 합계와 호출별 게스트 실행 2초 한도를 구분한다.

`stage`는 부모가 마지막으로 관측한 단계다. `startup`은 프로세스 시작과 전송, `compile`은 모듈 컴파일, `instantiate`는 인스턴스 생성, `execute`는 게스트 실행, `finish`는 결과 전송과 종료를 포함한다. 단계 시간은 표식 수신 기준 근삿값이다. `budget`은 호출자 잔여 시간과 전체 8초 중 짧은 쪽이다. `init_limit`와 `execution_limit`는 각 단계의 상한이다. `elapsed`와 `child_cpu`의 차이에는 대기·입출력도 포함된다. 입력·출력·표준 오류 본문을 기록하지 않는다.

화면은 `/plugins/{id}`에서 sandbox allow-scripts iframe으로만 마운트한다. frame.html에는 카탈로그 리비전과 iframe 요청이 필요하다. 모듈 쿠키는 정확한 경로와 쿼리에 15초 동안만 유효하다. CSP는 직접 fetch를 차단한다. 셸은 전용 MessagePort로 승인된 read·command만 중계하고 capability.updated에 따라 화면과 채널을 정리한다.

회수 후 서버는 이전 리비전으로 요청해도 read, command, frame.html, module-session을 모두 403으로 거절한다. 셸은 카탈로그를 다시 읽기 전에 진행 중인 요청을 취소하고 포트 수신기·포트·iframe·메뉴·라우트를 정리한다. 같은 화면을 다시 그릴 때도 이전 프레임의 구독을 먼저 종료한다.

서버 초기화에 실패한 교체본은 카탈로그에 등록되지 않는다. 정상본을 다시 등록해도 운영자가 다시 승인해야 한다. 브라우저에서만 SDK의 mount가 실패하면 해당 화면이 셸에 실패를 알리고 등록을 정리한다. 이 신호는 서버의 워크스페이스 승인 상태를 변경하지 않는다.

## 회귀 검사

`go test -count=1 ./internal/adapter/pluginruntime ./cmd/nerv-web ./internal/adapter/web -run 'Test(WorkerIsolation|ExternalCatalog|ExternalPlugin)$'`으로 확인한다. Go와 Node.js가 필요하다. UI 테스트 의존성과 Playwright Chromium을 준비하면 `NERV_PLUGIN_BROWSER=1`로 실제 프레임 검사도 실행한다. 기존 패키지 격리 CI의 --matrix 단계는 이 검사를 포함한다.

## 두 버전을 인수하는 순서

[관리 API](plugin-management.md)의 actions와 revision을 매 단계 다시 읽는다. [결합도 예제](org-coupling.md)처럼 먼저 빈 목록에서 기동하고 1.0.0을 등록한다. allow와 install 후 공간 A에만 enable한다. 공간 B와 open에서 거부를 확인한다. 1.0.0의 신뢰 항목을 유지하며 1.1.0을 추가해 update하고 다시 승인한다. rollback으로 직전 스냅샷을 대조한다. install·update·rollback·remove는 각각 preview와 확인값으로 확정한다.

disable, 노드 deny, 신뢰 항목 철회는 각각 독립 조건으로 검사한다. 복구마다 다시 승인하고 제거 후 재기동한다. [인수표](plugin-acceptance.md)에 등록 시 기동 검사와 실제 read 실패를 구분한다. 503은 단계, 배포본 해시, 경과 시간과 자식 CPU 시간, race 계측 여부를 함께 기록한다. 두 시간의 차이만으로 원인을 단정하거나 제한을 늘리지 않는다.

## 조직 분석 읽기 권한

[조직 개편 영향평가와 진단](../../examples/ext-org-analysis/README.md)을 제공하는 패키지는 신뢰 항목에 `"projection":"org.analysis.read"`를 지정한다. manifest에 workspace.read와 org.analysis.read를 함께 선언한다. 실행기는 공간별 승인과 버전을 확인하며 활성화 전에 두 종류의 합성 입력을 모두 검사한다. 전후 비교에는 결합도 패키지를 설치할 필요가 없다. 진단에는 같은 공간에서 승인된 org.coupling.read 구현체가 추가로 필요하다. 구현체가 없거나 승인이 회수된 경우 접근이 거부된다.

## 플러그인 자체 UI 가이드 (`ui.guide` v1)

플러그인이 자체 화면 가이드를 제공하려면 manifest에 `ui.guide` 계약(`schema_version: 1`, `file: "guide.json"`)을 선언하고 번들에 `guide.json`을 함께 패키징한다. 호스트는 워크스페이스별 설치·승인·버전을 검증해 `nerv_system_guide`에서 가이드를 동적으로 발견하고, `nerv_ui_guide` 요청을 격리된 iframe(`sdk/plugin/ui.js`)으로 중계한다. 플러그인은 자기 화면 안에서만 강조·스크롤·안내·비민감 필드 채우기를 수행하며 사용자 편집 필드 덮어쓰기(`dirty`), 민감 필드 입력(`forbidden`), 자동 저장·제출은 차단된다. 개발·회귀 검증은 독립 테스트 호스트(`sdk/plugin/test-host.cjs`)와 예제(`sdk/example/ui.js`, `sdk/example/ui.test.cjs`), 브라우저 테스트(`clients/web/ui/test/plugin-ui-guide-browser.cjs`)로 분리 실행한다.
