# 조직 결합도 외부 분석 계약 v1

## 입력과 책임

`ext-org-coupling` 예제는 SDK v1의 서명된 workspace 설치형 읽기 패키지다. 호스트가 원장·저장소·사용자 접근을 판정하고 확인된 변경만 추린다. `workspace.read`와 `org.coupling.read` 두 권한을 명시적으로 승인해야 한다. 기존 read의 payload를 사용하므로 실행기나 파일 접근 권한을 추가하지 않는다.

- 입력 `{"v":1,"domains":[[0,1],[0]]}`은 도메인 ID 오름차순으로 정렬한 케이스 번호 목록이다. 각 행은 중복 없는 비음수 정수의 오름차순이다. 행렬·행·번호의 null과 결측은 거부한다. 번호는 요청 안에서만 유효하다. 원장 이벤트, 제목, 파일 경로, 저장소명, 좌석, 토큰을 계산기에 보내지 않는다.
- 출력 `{"v":1,"pairs":[{"a":0,"b":1,"cases":[0],"ab":0.5,"ba":1}]}`은 함께 변경된 도메인 쌍과 양방향 비율이다. a < b, cases는 교집합의 오름차순 번호다. 공동 변경 건수 내림차순, 동률이면 a와 b 오름차순으로 반환한다. 빈 입력의 성공값은 빈 배열이다. 누락·중복·범위 밖·비율 오류·버전 불일치는 분석 실패다.
- 호스트가 식별자를 복원하고 기존 org_coupling_v1 API와 진단에 전달한다. 화면은 SDK read로 aggregation_version, confirmed_case_samples, domains(domain_id, case_count), coupling_pairs(양방향 비율과 건수)를 받는다. 설치·승인·실행 실패 시 403 또는 503으로 중단하며 0으로 대체하지 않는다. 갱신·회수 시 실행을 취소하고 응답 전에 등록과 리비전을 재확인한다.

## 설치와 호환 범위

[SDK](plugin-sdk.md)의 read 봉투에는 기존 workspace ID와 표시명, 버전, 승인 목록이 포함된다. 위 입력은 봉투의 payload에만 해당한다. WASI에 저장소와 원장 접근을 부여하지 않는다. iframe에는 영역 식별자(저장소와 영역명 포함)와 집계만 보낸다. 화면이 해제되면 DOM을 비우고 뒤늦은 응답을 버린다. 별도 장기 구독은 없다.

[실행기 등록 절차](plugin-runtime.md)에 따라 각 dist의 manifest 원본에 Ed25519 분리 서명을 추가한다. 독립적으로 확인한 공개 키·출처·버전·해시와 절대 경로를 호스트 신뢰 목록에 등록한다. 패키지 ID를 하드코딩하지 않고 관리자가 버전별 신뢰 항목에 지정한 `"projection":"org.coupling.read"`와 서명된 권한 선언을 대조한다. 한 호스트에는 제공자 ID 하나만 등록하고, 버전 선택과 승인은 공간별로 관리한다. 서명 없는 pack 산출물만으로는 설치할 수 없다. 설치, 업데이트, 롤백, 제거는 [기존 미리보기와 영향 확인 절차](external-plugin-v1.md)를 따른다. 롤백용 버전을 보존하고 버전 변경 뒤 공간마다 다시 활성화한다. 브라우저에는 SDK의 ui.iframe 확장이 필요하다.

secure 공간의 GET /api/telemetry/org-coupling 및 POST /api/org-optimization/diagnose는 미등록·권한 회수 시 403으로 종료된다. 잘못된 결과나 실행 한도 초과 시 503으로 중단하고 실행기 장애 후에는 승인 상태를 다시 확인한다. 제안과 좌석 생성 승인, 감사는 호스트가 처리한다. 노드 단위와 open 구역의 분석은 거부한다. 직접 서비스 호출에도 secure 공간과 분석기가 필요하다. 로컬 대체 계산은 없다. 결합도를 설치하지 않았거나 비활성화·제거한 경우에도 업무와 기존 제안 목록은 조회할 수 있다. 영역 기반 영향평가에는 별도로 승인된 조직 분석 제공자가 필요하다.

## 검증 분리

- 코어 변경 시 일반 Go 테스트가 권한과 투영·응답 계약을 검사한다. 플러그인의 Go 소스와 단위 검사는 독립 SDK 프로젝트 생성 시에만 컴파일한다. 화면 검사도 콘솔의 기본 테스트 목록 밖에 있다.
- 플러그인 변경 시 아래 plugin 명령을 해당 버전별로 실행한다. 설치된 호환 nerv-plugin 명령이 있으면 CLI 빌드를 생략할 수 있다. Node와 clients/web/ui/test의 npm ci 및 Playwright Chromium 준비가 필요하다.
- PR의 `org-coupling` 작업은 플러그인, SDK, 실행기, 분석·권한 연동 파일, 브라우저 준비 또는 CI 설정 변경 시 두 버전의 plugin 검사와 integration을 실행한다. 일반 코어 변경과 문서 전용 PR에서는 생략한다. 필수 작업이 누락되거나 실패하면 pr-gate가 차단한다.
- CI를 workflow_dispatch로 실행하면 변경 경로와 무관하게 이 작업을 실행한다. 일반 go test에는 coupling_integration 태그가 없다. 아래 명령은 로컬 재현용이다.

```sh
set -eu
out=$(mktemp -d "${TMPDIR:-/tmp}/org-coupling.XXXXXX")
export NERV_PLUGIN_CLI="$out/nerv-plugin"
go build -o "$NERV_PLUGIN_CLI" ./cmd/nerv-plugin
script=examples/ext-org-coupling/verify.sh
for v in 1.0.0 1.1.0; do
  sh "$script" plugin "$out/$v" "$v"
done
sh "$script" integration "$out"
shasum -a 256 "$out/SHA256SUMS"
```

Release QA는 일반 및 경쟁 상태 계측 호스트와 결합도·분석 각 두 버전의 해시를 대조한다. 같은 구현을 서로 다른 버전으로 패키징한 호환성 시험이다. 임시 원장과 일회용 서명 키를 쓰며 운영 키는 필요 없다. 격리 사본과 별도로 받은 목록 해시와 후보 SHA로 `sh examples/ext-org-analysis/qa.sh "$HOST_COPY" "$EXPECTED_SHA256" "$EXPECTED_REVISION"`를 실행한다.

설치 → 교체 → 롤백마다 확정 5건, 공동 변경 1건, 방향별 1/5와 1/1, 스냅샷과 권고·대안·요인을 대조한다. 잘못된 서명, 빈 데이터, 다른 공간, 실행 실패, 회수·제거 뒤 거부와 일반 업무 조회도 확인한다. 화면은 각 번들에서 추출한 frame.html을 모의 메시지 브리지로 열어 한국어·영어와 360·1440px에서 확인한다. 다른 기능의 분리에도 최소 입력, 결과 검증, 공간별 승인, 독립 배포본과 동일 호스트 재검증 순서를 적용한다.

## 독립 호스트에서 재현

예제 디렉터리만 복사하고 Go, Node, Playwright와 Chromium, unzip 및 SDK CLI를 준비한다. `NERV_PLUGIN_CLI`에 CLI 절대 경로를 지정하고 예제 안에서 다음을 실행한다.

```sh
out=$(mktemp -d)
sh verify.sh plugin "$out/1.0.0" 1.0.0
```

`browser.cjs`는 NERV 서버 없이 `wasi-host.cjs`로 배포본의 server.wasm을 실행한다. 다른 호스트도 SDK v1 read 봉투와 위 payload를 전달하고 결과를 화면용 집계로 변환해 SDK 메시지 채널에 응답해야 한다. 빈 입력과 50%·100% 예제를 실제 프레임으로 검사한다. Node WASI는 로컬 시험 전용이며 신뢰할 수 없는 코드의 격리 수단으로 쓰지 않는다.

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

기준 커밋은 `02ea552e18715f415f747acf426fbb6a92784335`다. [테스트 이관표와 측정 절차](../../examples/ext-org-analysis/README.md#1435-테스트-이관)에 따라 Go 1.26.4 darwin/arm64에서 변경된 Go 파일을 원본으로 대체한 overlay와 이관본을 각각 한 번 예열했다. GOMAXPROCS=4, -p 1, -parallel 1, -count=1로 기준과 이관본을 번갈아 두 번 측정했다.

| 항목 | 기준 | 이관 후 |
|---|---|---|
| cmd·internal 실행 Go 줄 수 | 152,699 | 152,609 |
| cmd·internal 테스트 Go 줄 수 | 99,847 | 100,041 |
| app·web 관련 회귀 통과 수 | 매회 15 | 매회 15 |
| 두 패키지의 Elapsed 합계(초) | 3.386 / 3.325 | 3.138 / 3.012 |

위 필터에서는 실패와 건너뜀이 없었다. 이 수치는 호스트 단위 검사에 한정한다. 실제 배포본을 사용하는 일반·race 수명주기 검사는 각각 10개 상태에서 두 공간의 조회 8건이 모두 통과해야 한다.
