# 플러그인 인수표 · 개발자와 Release QA

[전담자](../AGENT_COLLABORATION.md)가 제출한 커밋과 실제 변경 파일, 빌드 입력을 고정한다. QA는 같은 후보와 배포본 해시를 대조하고 격리 환경에서 독립 실행한다. [서비스 계약 v1](../../sdk/services.md)은 저장소 루트에서 `sh sdk/verify-services.sh "$(mktemp -d)/services"`로 검사한다. 상태별 로그와 hashes를 다음 표에 대조한다. 현재 v1에서 지원하지 않는 서비스 검사는 미지원으로 남긴다. 지원 주장의 근거로 합산하지 않는다.

## 상태별 검사

공통 회귀 목록을 먼저 고정한다. 기동·인증, 공간 A/B 전환과 secure/open 경계, 업무 목록·권한, 기능 카탈로그와 메뉴·직접 URL, 무관한 패키지 조회를 포함한다. 매 행에서 같은 코어 바이너리와 공통 목록을 사용하고 결과를 따로 저장한다.

| 확인 | 준비 | 공통 회귀 외에 확인할 결과 |
|---|---|---|
| ☐ 최초 미설치 | 플러그인 소스·설치본·기존 설정이 없는 별도 깨끗한 환경에서 코어 빌드·기동 | 관련 메뉴·라우트 없음, 직접 호출 차단, 무관한 기능 정상 |
| ☐ 설치·활성 | 정확한 서명과 버전·해시 확인, 공간 A만 승인 | 실제 배포본의 고유 계산·화면·연동, 허용한 쓰기만 반영, B와 open 거부. 변조·미승인도 별도 검사 |
| ☐ 비활성·회수 | 진행 중 요청에서 승인 철회, 재승인 전 재호출 | 지연 응답·쓰기 폐기, 세션·프레임·포트 정리, 타 공간 영향 없음 |
| ☐ 장애 | 기동 실패, 시간·용량 초과, 잘못된 응답을 각각 유도 | 실패 격리와 무관한 플러그인 정상, 승인 상태와 복구 기록 |
| ☐ 교체·롤백 | 두 버전 유지, 영향 미리보기·확정, 재승인 | 구버전 호출 차단, 데이터 복사·직전 스냅샷 복원, 신뢰 철회 시 복원 거부 |
| ☐ 설치 후 제거 | 실제 설치 이력이 있는 공간에서 제거 후 재기동 | 메뉴·구독·작업·호출 참조와 승인 없음. 보존 데이터와 실행 잔재 구별 |
| ☐ 의존 변화 | 필수 0·1·복수, 비호환·순환, 선택 누락, 대체 공급자 주입 | 차단·자동 연결·명시 선택, 기본 기능 유지, 교체 후 이전 세대 거부. 이벤트 재전송에도 쓰기 1회, 해제 뒤 전달 0회 |
| ☐ 독립 호스트 | [직접 구현과 SDK](protocol-demo.md)의 동일 벡터, 실제 대상 배포본도 별도 실행 | NERV와 다른 호스트에서 같은 배포본의 결과 대조. Python 메시지 시험은 별도 기록 |

## 재현과 CI 판정

저장소 루트에서 Go 1.26, Node 24, Python 3, UI 테스트의 잠금 파일에 맞춘 Playwright와 Chromium을 준비한다. [두 버전 명령](org-coupling.md)과 [공통 벡터](protocol-demo.md)를 실행한 뒤 다음을 대조한다.

```sh
set -eu
git rev-parse HEAD
go run ./cmd/nerv-plugin-check < docs/onboarding/examples/ext-audit.json
node docs/onboarding/check-examples.cjs < clients/web/ui/shell-ui/src/main/webapp/js/24-setup-wizard-model.js
python3 scripts/verify-plugin-sdk.py --browser
NERV_PLUGIN_BROWSER=1 go test -count=1 -v ./internal/adapter/pluginruntime ./cmd/nerv-web ./internal/adapter/web -run 'Test(WorkerIsolation|ExternalCatalog|ExternalPlugin)$'
go test -race -count=1 -p 1 -parallel 1 ./sdk/... ./cmd/nerv-plugin ./cmd/nerv-plugin-check ./internal/arch
```

- 현재 [ci.yml](../../.github/workflows/ci.yml)은 `main`·`release/**` 대상 PR의 경로를 판정한다. `examples/ext-org-coupling/`, `examples/ext-org-analysis/`, `sdk/`, `cmd/nerv-plugin/`, 외부 등록·실행기, 지정한 app/web 연동 파일과 브라우저 준비·CI 설정 변경은 `org-coupling`을 요구한다. 예를 들어 SDK 변경 시 결합도와 조직 분석 플러그인의 1.0.0 및 1.1.0 배포본을 각각 검증하고 일반 호스트와 race 호스트에서 통합 검사를 실행한다. 일반 코어 PR은 관련 Go 패키지 검사와 플러그인 자체 검사를 분리한다. 문서 경로만으로는 이 예제 검사가 자동 실행되지 않는다.
- 현재 `pr-gate`는 필수 작업의 성공을 요구한다. `workflow_dispatch`는 경로와 관계없이 결합도·조직 분석·서비스 계약 검사를 실행한다. [패키지 격리 스크립트](../../scripts/verify-package-isolation.py)의 `--matrix`는 위 세 호스트 테스트를 포함해 실제 통과 이름을 대조한다.
- 플러그인·관련 계약·실행기 변경과 릴리즈마다 최초 미설치, 설치 활성, 제거 후 결과를 분리한다. 예상 작업과 테스트 이름을 실제 로그와 비교한다. **필수 실패·누락·건너뜀·취소·실행 0건은 인수 차단**이다. 최초 실패와 연쇄 미실행을 구별하고 수정 후 영향 범위 전체를 다시 실행한다.

## 복사용 증빙

동일한 파일 규칙으로 생성물·벤더를 제외한다. 예를 들어 두 시점에서 `git ls-files 'internal/adapter/connector/github*.go'`로 목록을 얻고 새 미추적 파일도 더해 `wc -l`로 구현과 테스트를 분리한다. 테스트는 `go test -json -count=1 -p 1 -parallel 1`에 동일한 패키지·필터를 붙여 상위 테스트 이름과 패키지 Elapsed를 기록한다. 하위 테스트와 패키지 시간을 중복 합산하지 않는다. [실제 이관 비교](org-coupling.md)를 참고한다.

```text
대상 / 담당 / QA / 시각 / 로컬 격리·원격 CI·운영 구분 =
기준 SHA → 후보 SHA / 변경 트리 식별자 / 충돌 =
OS·도구·CPU·병렬도·race·예열·반복 / 실행 명령·로그 =
코어 바이너리 SHA-256 / 플러그인 ID·버전 / manifest·artifact SHA-256 / 서명 결과 =
파일 범위 / 코어 구현·테스트 LOC 전→후 / 플러그인 구현·테스트 LOC 전→후 =
기존 테스트 이름 → 새 위치·이름 / 유지·이관·분할·신규·삭제 사유와 각 건수 =
코어·플러그인별 전→후 실행 건수·초 / 빌드 시간 포함 여부 =
상태별 공통·고유·독립 검사명 / 예상·실행·통과·실패·skip·취소·미실행·초 =
실제 입력·기대·관측 / 합성·실제 호출 / 최초 실패·복구 / 잔여 위험 =
CI 필터·필수 작업·실행 링크 / 별도 운영 승인·배포 ID·관측·복구 증빙 =
```

## 격리 기록 예 · #1436

후보 `fdb305c00cbc69ac7df9f03de64270aabf2d1a74`에서 Go 1.26.4 darwin/arm64, Node 24.4.1로 [결합도 명령](org-coupling.md)을 실행했다. `TestCouplingLifecycle` 1건 통과(1.94초). 아래 값은 해당 실행의 SHA-256이다. 재빌드한 코어는 다시 식별한다.

```text
core.test 09786cfc166f7ac5a382ec0e29878b5aef77ab30dc6f2e2659b2105a64328c59
1.0.0 manifest 81052ed74e1c1962a69ec2563b500d531dcf40927cbe3728118cef2d0a5c9d1c
1.0.0 artifact 2ebc6e0b83466ecb3e05357fff3b7297471023a709f6015617bcff416ecb2418
1.1.0 manifest 6f9a27c2daffe6345e5bf2dc0b7a902b27f766ab01ee3c1e69877c3de3729348
1.1.0 artifact 9e14e9b584779da5686c3fe40b79d8cea71ada898fe800f0d119a376f527de99
```

이 예에서 서비스 의존 전환, 제거 후 재기동 전체 회귀, 원격 CI와 운영 배포는 미검증이다. 운영 결과는 별도 승인과 대상 환경의 실행 기록이 있을 때만 기입한다.

## 미설치·회수·제거 잔존 검사

저장소 루트에서 위 도구와 콘솔 빌드용 JDK를 준비하고 실행한다.

```sh
python3 -c 'import runpy; runpy.run_path("clients/web/ui/demo/ci-smoke.py")["prepare"]()'
python3 examples/ext-org-coupling/verify-residue.py
```

출력 첫 줄의 `report` 상위 디렉터리가 검증 묶음이다. Release QA는 같은 체크아웃에서 다음처럼 실행한다. 경로는 해당 실행에서 출력한 값으로 교체한다. 소스와 빌드된 데모, 코어·일반·race 바이너리 및 배포본이 바뀌면 중단한다. QA 로그는 별도 임시 디렉터리에 생성한다.

```sh
python3 examples/ext-org-coupling/verify-residue.py --qa dist/plugin-residue-XXXXXXXX
```

- [선언](../../examples/ext-org-coupling/plugin-residue.json)에 전용 API·메뉴·DOM·프레임 결과·이벤트·작업을 기록한다. 두 공급자는 읽기 전용이며 이벤트 구독은 없어야 한다. 공통 경로는 호스트 검사의 `residueShared`에서 관리한다.
- 배포본과 예제 소스가 없는 코어를 빌드해 새 상태로 기동한다. 일반·race 검사별로 한 바이너리에서 같은 원장과 두 공간을 사용한다. 한 공간에만 조직 플러그인을 설치하고 대조 플러그인은 양쪽에서 활성화한다. 재기동 때는 실행 권한을 다시 승인한다.
- 미설치·단독·공동 활성·비활성·재활성·회수·허용만·재승인·제거·재기동·재설치·재승인 순서다. 비활성 전용 경로는 미등록 및 404를 모두 요구한다. 공통 패키지 API의 403은 정상 권한 거부다. 활성 상태의 실제 WASI 읽기와 프레임, 회수 시 진행 중 작업의 취소 및 지연 응답 폐기를 확인한다.
- 별도 `plugin-residue` 잡에서 검사한다. 좌석·비용·업무 화면만 변경한 PR은 `shell`로 한영 DOM과 요청을 검사한다. 호스트·계약·런타임·공통 셸·검사 스크립트·CI 변경, 혼합 변경, 영향이 불명확한 공통 변경 및 릴리즈는 `full`로 일반·race 호스트와 셸을 검사한다. 무관한 PR은 `none`이다. 데모는 모의 전송을 사용하며 호스트 브라우저 검사는 실제 로컬 서버를 사용한다.
- UI 빌드가 있는 경우 같은 워크플로 실행의 `residue-demo-<SHA>`를 내려받고 누락 시 실패한다. 호스트만 바뀌면 독립 잡에서 콘솔을 한 번 빌드한다. 공통 스모크와 E2E에는 등록하지 않는다. PR은 `pr-gate`, 릴리즈는 `org-coupling`에서 성공 상태와 실제 수행한 모드를 대조한다.
- `python3 scripts/test-plugin-residue-ci.py`는 CI 필터와 게이트를 실행하고 외부 빌드·브라우저·호스트 실행을 모의한다. 출력 시간은 선택 로직 측정값이다. 실제 단계별 소요 시간은 `results.jsonl`의 `seconds`로 확인한다.
- `report/identity.json`과 `results.jsonl`, `normal.log`, `race.log`, `shell.log`를 함께 대조한다. CI 표준 출력에도 후보와 해시, 상태별 판정 및 종료 코드를 기록한다. 필수 항목 누락·SKIP·시간 초과·실패는 통과할 수 없다. #1558·#1559 반영 전 적발 결과와 반영 후 독립 검증은 따로 기록한다.
