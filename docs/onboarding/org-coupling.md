# 조직 결합도 외부 분석 계약 v1

## 입력과 책임

`ext-org-coupling` 플러그인은 SDK v1의 서명된 workspace 설치형 읽기 패키지다. 호스트가 원장·저장소·사용자 접근을 판정하고 확인된 변경만 추린다. `workspace.read`와 `org.coupling.read` 두 권한을 명시적으로 승인해야 한다. 기존 read의 payload를 사용하므로 실행기나 파일 접근 권한을 추가하지 않는다.

- 입력 `{"v":1,"domains":[[0,1],[0]]}`은 도메인 ID 오름차순으로 정렬한 케이스 번호 목록이다. 각 행은 중복 없는 비음수 정수의 오름차순이다. 행렬·행·번호의 null과 결측은 거부한다. 번호는 요청 안에서만 유효하다. 원장 이벤트, 제목, 파일 경로, 저장소명, 좌석, 토큰을 계산기에 보내지 않는다.
- 출력 `{"v":1,"pairs":[{"a":0,"b":1,"cases":[0],"ab":0.5,"ba":1}]}`은 함께 변경된 도메인 쌍과 양방향 비율이다. a < b, cases는 교집합의 오름차순 번호다. 공동 변경 건수 내림차순, 동률이면 a와 b 오름차순으로 반환한다. 빈 입력의 성공값은 빈 배열이다. 누락·중복·범위 밖·비율 오류·버전 불일치는 분석 실패다.
- 호스트가 식별자를 복원하고 승인된 패키지 읽기와 진단에 전달한다. 화면은 SDK read로 aggregation_version, confirmed_case_samples, domains(domain_id, case_count), coupling_pairs(양방향 비율과 건수)를 받는다. 설치·승인·실행 실패 시 403 또는 503으로 중단하며 0으로 대체하지 않는다. 갱신·회수 시 실행을 취소하고 응답 전에 등록과 리비전을 재확인한다.

## 설치와 호환 범위

[SDK](plugin-sdk.md)의 read 봉투에는 기존 workspace ID와 표시명, 버전, 승인 목록이 포함된다. 위 입력은 봉투의 payload에만 해당한다. WASI에 저장소와 원장 접근을 부여하지 않는다. iframe에는 영역 식별자(저장소와 영역명 포함)와 집계만 보낸다. 화면이 해제되면 DOM을 비우고 뒤늦은 응답을 버린다. 별도 장기 구독은 없다.

[실행기 등록 절차](plugin-runtime.md)에 따라 각 dist의 manifest 원본에 Ed25519 분리 서명을 추가한다. 독립적으로 확인한 공개 키·출처·버전·해시와 절대 경로를 호스트 신뢰 목록에 등록한다. 패키지 ID를 하드코딩하지 않고 관리자가 버전별 신뢰 항목에 지정한 `"projection":"org.coupling.read"`와 서명된 권한 선언을 대조한다. 한 호스트에는 제공자 ID 하나만 등록하고, 버전 선택과 승인은 공간별로 관리한다. 서명 없는 pack 산출물만으로는 설치할 수 없다. 설치, 업데이트, 롤백, 제거는 [기존 미리보기와 영향 확인 절차](external-plugin-v1.md)를 따른다. 롤백용 버전을 보존하고 버전 변경 뒤 공간마다 다시 활성화한다. 브라우저에는 SDK의 ui.iframe 확장이 필요하다.

### 공통 읽기 계약

`GET /api/capabilities`에서 같은 secure 공간의 `features[]` 중 `effective_state=enabled`이며 유효한 `package`가 있는 공급자의 `permissions`를 확인한다. 공간 관리자 인증과 `X-Nerv-Workspace: one`을 사용하고 같은 공간을 쿼리에 지정한다. 예시는 `GET /api/packages/{id}/read?zone=secure&workspace_id=one&v={revision}`이다. 기존 모듈 세션과 프레임 v1 형식을 유지한다.

| 대상 패키지 | 추가 쿼리 | 같은 공간에 필요한 승인 |
| --- | --- | --- |
| 결합도 | 없음 | `org.coupling.read` |
| 분석 | `kind=impact` | `org.analysis.read` |
| 분석 | `kind=diagnosis` | `org.analysis.read`와 `org.coupling.read` 모두 |

분석에서 종류를 생략하면 영향평가를 우선한다. 완료된 프로비저닝이 없고 결합도도 승인된 경우 진단을 제공한다. 분석 단독으로 자료가 없으면 `{"v":1,"kind":"impact","impact":{}}`를 반환한다. 원장 접근, 권한 확인, 제안 이력, 변경 승인, 실행과 감사는 호스트에 남는다. 프레임에는 집계 결과만 제공한다.

기존 `GET /api/telemetry/org-coupling`, `GET /api/telemetry/org-impact`, `POST /api/org-optimization/diagnose`는 설치 여부와 관계없이 미등록이며 인증된 공간 관리자의 직접 호출은 404다. 공통 읽기의 승인 누락·회수와 진단 의존성 누락은 403이다. 리비전 불일치(409)는 카탈로그를 다시 조회한다. 공급자 장애(503)는 해당 기능만 중단하며 대체 계산을 하지 않는다. 비활성화·회수·제거 시 해당 공간의 진행 중 요청을 취소하고 응답 직전에 등록과 권한을 다시 확인한다. 클라이언트는 공간이나 카탈로그 변경 및 401·403·404 수신 시 기존 프레임과 요청을 정리하고 늦은 응답을 버린다.

## 검증 분리

[인수 범위와 독립 릴리즈 절차](../../examples/ext-org-coupling/README.md)는 플러그인 디렉터리에서 버전 관리한다. 공개 SDK v1 CLI와 플러그인만 있어도 자체 검사가 가능하다. 호스트 통합은 별도로 검토한 scripts/testdata/org-coupling의 서명된 고정 배포본을 사용한다. 호스트는 발급 키를 갖지 않는다. 일반 코어 테스트는 coupling_integration 빌드 태그를 사용하지 않는다.

```sh
set -eu
out=$(mktemp -d "${TMPDIR:-/tmp}/org-coupling.XXXXXX")
export NERV_PLUGIN_CLI="$out/nerv-plugin"
go build -o "$NERV_PLUGIN_CLI" ./cmd/nerv-plugin
sh examples/ext-org-coupling/ci.sh "$out"
go build -o "$out/nerv" ./cmd/nerv
go build -o "$out/nerv-web" ./cmd/nerv-web
python3 scripts/check-coupling-absent.py "$out/nerv-web"
sh scripts/verify-org-coupling.sh "$out/host"
```

Release QA는 검증된 host 디렉터리 전체를 새 경로에 복사한다. HOST_COPY에 복사본의 절대 경로를 지정하고 EXPECTED_SHA256에 빌드 담당자가 별도로 전달한 SHA256SUMS 파일의 SHA-256을 지정한다. 다른 빌드가 끝난 뒤 저장소 루트에서 실행한다.

```sh
sh scripts/verify-org-coupling.sh --qa "$HOST_COPY" "$EXPECTED_SHA256"
```

이 명령은 재빌드 없이 실행 전과 각 바이너리 종료 후 목록 자체의 해시와 파일 8개를 확인한다. 불일치하면 즉시 중단한다. 원래 regular.log와 lifecycle.log를 보존하고 regular.test.qa.log와 core.test.qa.log에 결과를 기록한다. 독립 빌드의 해시가 다르면 별도 호스트 검증으로 기록한다.

롤백 직후 장애 주입 단계에서만 결합도 조회의 503을 기대한다. 이때 해당 공간의 접근이 403으로 차단되고 다른 공간의 조회는 200이어야 한다. 설치나 정상 조회에서 발생한 503은 실패로 기록하며 이후 실행의 성공으로 지우지 않는다. 장애 주입 직후에도 다른 공간은 200을 반환해야 한다. 해당 조회가 실패하면 장애 격리와 이후 비활성화·제거·재기동 상태가 미확인으로 남는다.

결합도 단독 TestPinnedCouplingLifecycle의 일반 빌드 regular.test와 경쟁 상태 검사를 켠 core.test는 각각 한 바이너리로 전체 수명주기를 실행한다. 두 실행 모두 필수다. 최초 미설치·활성·교체·롤백·장애·비활성·제거·재기동마다 동일한 두 공간의 업무·좌석·비용·제안 목록 조회를 확인한다. 재기동 시 서버를 닫고 같은 저장 경로에서 저장소와 서버를 다시 생성한다. 어느 한 실행에서라도 필수 상태가 누락되거나 테스트가 건너뛰어지면 스크립트가 실패한다. 성공 로그가 있어도 프로세스가 오류로 종료되면 실패로 기록한다.

두 제공자를 함께 검사할 때는 별도 출력 경로에서 다음 명령을 실행한다.

```sh
out=$(mktemp -d)
script=examples/ext-org-coupling/verify.sh
for v in 1.0.0 1.1.0; do
  sh "$script" plugin "$out/$v" "$v"
done
sh "$script" integration "$out"
shasum -a 256 "$out/SHA256SUMS"
```

Release QA는 일반 및 경쟁 상태 계측 호스트와 결합도·분석 각 두 버전의 해시를 대조한다. 같은 구현을 서로 다른 버전으로 패키징한 호환성 시험이다. 임시 원장과 일회용 서명 키를 쓰며 운영 키는 필요 없다. 격리 사본과 별도로 받은 목록 해시와 후보 SHA로 `sh examples/ext-org-analysis/qa.sh "$HOST_COPY" "$EXPECTED_SHA256" "$EXPECTED_REVISION"`를 실행한다.

결합도 단독 인수에서는 같은 두 배포본으로 일반 `regular.test`와 경쟁 상태 검사를 켠 `core.test`를 순차 실행한다. `SHA256SUMS`와 `regular.log`, `lifecycle.log`를 함께 보관한다. 일반과 race 모두 초기화 5초, 게스트 실행 2초, 전체 8초를 적용하며 실패한 호출을 재시도하지 않는다. 각 실행의 미설치·활성·교체·롤백·장애·비활성·제거·재기동 8개 상태마다 두 워크스페이스에서 각각 업무, 좌석, 사용량, 제안 목록을 확인한다. 조직 분석을 포함하는 공동 인수에서는 공급자별 단독 상태 두 개를 추가한 10개 상태가 필요하다.

설치 → 교체 → 롤백마다 확정 5건, 공동 변경 1건, 방향별 1/5와 1/1, 스냅샷과 권고·대안·요인을 대조한다. 잘못된 서명, 빈 데이터, 다른 공간, 실행 실패, 회수·제거 뒤 거부와 일반 업무 조회도 확인한다. 화면은 각 번들에서 추출한 frame.html을 모의 메시지 브리지로 열어 한국어·영어와 360·1440px에서 확인한다. 다른 기능의 분리에도 최소 입력, 결과 검증, 공간별 승인, 독립 배포본과 동일 호스트 재검증 순서를 적용한다.

## 독립 호스트에서 재현

예제 디렉터리만 복사하고 Go, Node, Playwright와 Chromium, unzip 및 SDK CLI를 준비한다. `NERV_PLUGIN_CLI`에 CLI 절대 경로를 지정하고 예제 안에서 다음을 실행한다.

```sh
out=$(mktemp -d)
sh verify.sh plugin "$out/1.0.0" 1.0.0
```

`browser.cjs`는 NERV 서버 없이 `wasi-host.cjs`로 배포본의 server.wasm을 실행한다. 다른 호스트도 SDK v1 read 봉투와 위 payload를 전달하고 결과를 화면용 집계로 변환해 SDK 메시지 채널에 응답해야 한다. 빈 입력과 50%·100% 예제를 실제 프레임으로 검사한다. Node WASI는 로컬 시험 전용이며 신뢰할 수 없는 코드의 격리 수단으로 쓰지 않는다.

## #1434 인수 비교

기준 `83efec2bf65c45f31f893069adb6978e51b8b067`과 인수본의 cmd 및 internal 하위 Go 파일 개행 수를 비교했다. 실행 코드는 양쪽 모두 152,925줄이고 테스트는 100,166줄에서 100,251줄로 늘었다. 변경된 Go 파일은 internal/adapter/web의 external_package_test.go와 org_coupling_integration_test.go 두 개다. 기준 측정은 이 두 파일을 기준 커밋 내용으로 대체하는 Go overlay를 사용했다.

아래 #1425의 코어 명령·환경으로 양쪽을 한 번씩 예열한 뒤 기준과 인수본을 번갈아 측정했다. 두 차례 모두 동일한 14건이 통과했고 실패와 건너뜀은 없었다. 패키지 Elapsed 합은 기준 3.016 / 3.050초, 인수본 3.377 / 3.050초였다. 별도 태그의 통합 검사는 이 수치에서 제외했다. 표본이 두 차례에 한정되어 성능 변화는 판단하지 않는다.

### 검증 환경과 제한

PR에서는 `scripts/ci-scope.py`가 변경 경로에 따라 단독 빌드(org-coupling-plugin), 서명 고정본(org-coupling-host), 두 제공자 통합(org-analysis-host), SDK 서비스와 Darwin 샌드박스 검사를 선택한다. 각 검사는 별도 워크플로에서 수동 실행할 수 있다. 단독 빌드, SDK 서비스와 Darwin 검사는 병렬로 실행할 수 있다. WASI 시간 제한에 영향을 주는 빌드 경합을 줄이기 위해 호스트 검사는 빌드가 끝난 뒤 결합도, 조직 분석 순서로 실행한다. 필수 검사가 누락되거나 실패하면 pr-gate가 실패한다. 릴리즈에서 ci를 수동 실행하면 다섯 검사를 모두 수행하고 org-coupling이 결과를 확인한다.

고정본 검증은 기존 self-hosted, nerv-local, macOS 레이블을 모두 갖춘 러너를 대상으로 한다. 해당 계정이 /private/tmp/nerv-tmp-<uid> 아래에 격리 디렉터리를 생성할 수 있어야 한다. TestDarwinShortTempSeatbelt와 웹 게이트웨이 회귀의 실제 통과 로그를 요구한다. 레이블만으로 권한을 판정하지 않는다.

플러그인 CI는 공개 CLI와 SDK, 플러그인 디렉터리만 사용한다. 호스트 CI는 플러그인 소스를 제외하고 서명된 고정본을 빌드 경로 밖에 옮긴 뒤 두 코어 실행 파일을 빌드한다. 미설치 기동과 회귀를 확인한 뒤 고정본을 복원한다. 위 로컬 명령으로 같은 조건을 재현할 때도 두 디렉터리를 제외한 별도 사본에서 미설치 검사를 진행한다.

호스트가 출력하는 SHA256SUMS에는 두 실행 파일과 버전별 artifact.bin, manifest.json, manifest.sig가 포함된다. macOS에서는 두 테스트 호스트의 cgo 컴파일 옵션에 `-fdebug-compilation-dir=.`을 추가해 임시 빌드 경로가 디버그 정보에 남는 것을 줄인다.

제거 후 재기동 검사는 같은 임시 저장소를 다시 여는 서버 수준의 검사다. 다른 외부 플러그인을 추가로 설치하지 않는다. [공통 인수표](plugin-acceptance.md)의 서비스 의존 변화와 운영 프로세스 재시작은 이 검사에 포함되지 않는다.

## #1425 회귀 검사 이전 내역

| 기존 검사 | 처리 |
|---|---|
| TestComputeOrgCoupling_AcceptanceCriteria | 원장·영역·공유 좌석·핸드오프·결측은 호스트에 유지. CASE-1·2·5의 공동 변경 쌍과 양방향 비율은 TestAsymmetricCoChange로 분리 |
| TestComputeOrgCoupling_ProductionLedgerMappingEmptyWorkspaceAndPartialCoverage | 원장 매핑·빈 공간·부분 수집 유지 |
| TestClassifyRepoArea 및 TestEvaluateOrgImpact 두 건 | 영역 분류와 영향평가 유지 |
| TestDiagnoseOrgOptimization, TestOrgProposals, TestOrgOptimizationEndToEnd | 권고·대안·승인·복구 검증 유지. 계산기 경계에는 고정 응답 사용 |
| TestHandleTelemetryOrgCoupling, TestOrgOptimizationHTTP | 인증과 권한 검증 유지. 폐기된 경로의 성공 기대를 접근 거부로 변경 |
| TestHandleTelemetryOrgImpact, TestCouplingContract | 영향평가 HTTP 및 결과 검증 유지 |
| TestPairs (플러그인) | TestEmpty, TestAsymmetricCoChange, TestOrderAndWitnesses, TestInvalidProjection, TestDenseProjectionLimit로 분리·확장 |
| TestCouplingLifecycle (별도 통합) | 기존 직접 계산 대신 기준 커밋에서 시간을 2026-01-01 UTC 자정으로 고정해 수집한 legacyDiagnosis와 비교. 전체 버전 언로드 후 업무·제안 목록도 검증 |

코어 혼합 검사 1건에서 계산 항목을 분리했고 통째로 옮긴 함수는 없다. 코어에 TestOrgCouplingRequiresScopedAnalyzer를 추가했다. 플러그인 UI 3건은 유지한다.

기준 `8d02a764`와 변경본에서 Go 1.26.4 darwin/arm64, GOMAXPROCS=4, `go test -json -p 1 -parallel 1 -count=1`로 한 번 예열 후 두 번씩 측정했다. 코어는 `-run 'Org(Coupling|Optimization|Impact|Proposal|Diagnosis)|Coupling|ClassifyRepoArea' ./internal/app ./internal/adapter/web`, 플러그인은 생성한 1.0.0 프로젝트의 `.`을 사용했다. 아래 시간은 패키지 Elapsed 합계이며 빌드와 race 검사는 제외했다.

| 대상 | 이전 통과 수와 시간(초) | 이후 통과 수와 시간(초) |
|---|---|---|
| 관련 코어 | 12건 · 3.418 / 3.480 | 13건 · 3.490 / 3.300 |
| 플러그인 Go | 1건 · 0.142 / 0.087 | 5건 · 0.090 / 0.093 |

각 실행에서 실패·건너뜀은 없었다. 두 번의 측정으로 속도 개선을 판단하지 않는다.

## 인수 범위

위 시간표는 과거 이관 비교다. 새 후보에서는 두 버전의 manifest.json도 `shasum -a 256 "$out"/*/dist/manifest.json`으로 기록한다. plugin 단계는 버전별 독립 호스트와 화면, integration 단계는 한 호스트에서 설치·교체·롤백·회수·언로드를 검사한다. 제거 후 같은 저장소로 서버를 다시 시작하고 두 공간의 업무·좌석·비용·제안 조회 8건을 최초 미설치 상태와 동일하게 검사한다. [공통 인수표](plugin-acceptance.md)에 별도 결과를 남긴다.

## 영향평가·진단 제공자 분리 (#1435)

결합도 읽기만 허용한 공간에서는 공동 변경 지표를 조회할 수 있다. 진단과 추천을 받으려면 [조직 분석 제공자](../../examples/ext-org-analysis/README.md)를 별도 설치·승인한다. 호스트가 결합도 결과를 요청 단위 순번과 관측 수치로 변환해 분석 제공자에 전달한다. 두 패키지 사이의 직접 호출은 없다. 기존 통합 명령은 분석 제공자 두 버전의 자체 검사를 먼저 실행한 뒤 같은 서버에서 각 패키지의 교체·롤백·제거를 확인한다.

### #1435 코어 회귀 비교

기준 커밋은 `02ea552e18715f415f747acf426fbb6a92784335`다. [테스트 이관표와 측정 절차](../../examples/ext-org-analysis/README.md#1435-테스트-이관)에 따라 Go 1.26.4 darwin/arm64에서 이관 변경만 되돌린 overlay와 이관본을 각각 한 번 예열했다. GOMAXPROCS=4, -p 1, -parallel 1, -count=1로 기준과 이관본을 번갈아 두 번 측정했다.

| 항목 | 기준 | 이관 후 |
|---|---|---|
| cmd·internal 실행 Go 줄 수 | 153,037 | 152,947 |
| cmd·internal 테스트 Go 줄 수 | 100,020 | 100,279 |
| app·web 관련 회귀 통과 수 | 매회 15 | 매회 15 |
| 두 패키지의 Elapsed 합계(초) | 5.390 / 3.303 | 4.071 / 3.837 |

위 필터에서는 실패와 건너뜀이 없었다. 이 수치는 호스트 단위 검사에 한정한다. 실제 배포본을 사용하는 일반·race 수명주기 검사는 각각 10개 상태에서 두 공간의 조회 8건이 모두 통과해야 한다.
