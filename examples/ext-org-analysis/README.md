# 조직 개편 분석 v1

조직 분석 담당자가 계산과 회귀 검사를 관리한다. UI/UX가 ui.js와 브라우저 검사를 관리한다. 1.0.0과 1.1.0은 같은 계산 구현으로 설치·버전 교체·롤백을 검사하는 시험용 버전이다. 운영 신뢰 키나 승인 기록은 포함하지 않는다.

## 독립 실행

Go 1.26.4, Node 24, unzip, Playwright 1.65.1과 Chromium, org.analysis.read를 지원하는 공개 nerv-plugin CLI를 준비한다. 이 디렉터리만 복사해 실행할 수 있다. Playwright가 별도 위치에 있으면 NODE_PATH를 지정한다.

```sh
out=$(mktemp -d)
sh verify.sh "$out/1.0.0" 1.0.0
sh verify.sh "$out/1.1.0" 1.1.0
```

각 dist의 manifest.json과 artifact.bin을 함께 보관한다. inspect는 구조와 해시를 확인한다. 독립 Node WASI 검사에서는 해당 번들에서 추출한 server.wasm에 합성 입력만 전달한다. 브라우저 검사는 같은 번들의 frame.html을 사용한다. 호스트 통합 검사에서는 모듈 쿠키로 받은 화면과 배포본을 대조한다. 교체·롤백 후 재활성화 전에는 이전 화면에 403을, 재활성화 후에는 이전 카탈로그 버전에 409를 기대한다. 비활성화·제거 후에는 화면과 세션 발급, 분석 조회를 모두 차단한다.

## 공개 계약

SDK v1 read 봉투에 workspace.read 및 org.analysis.read 두 권한과 payload를 전달한다. contract.go.tmpl은 공개 sdk/organalysis의 v1 자료형을 고정한 사본이다. 요청과 응답은 v=1과 kind를 포함하며 같은 이름의 본문 하나만 허용한다.

- impact는 before와 after 관측 배열, min_samples, 선택적 sessions와 recent를 받는다. 완료 여부, 대기·비용·토큰·재작업 관측값, 인계·개입 건수와 예산 및 모델·하네스 순번을 사용한다. 결과는 전후 지표와 변화량, 교란 요인, 판정·권고 및 세션 조언이다. 양쪽 모두 비면 화면에서 빈 상태를 표시한다. 결측은 null이고 표본 부족은 low_sample_size로 구분한다.
- diagnosis는 domains, seats, pairs, confirmed, missing_rate, min_samples를 받는다. 빈 pairs는 검증된 공동 변경이 없음을 의미한다. pairs 누락이나 비율 결측은 실패다. 세 가지 대안과 추천, 요인, 반증, 대상 순번 및 insufficient_samples를 반환한다. 대기 기록이 없으면 요인에 unavailable을 표시한다.
- 순번은 요청 안에서만 유효하다. 호스트가 공간과 권한을 확인하고 진단에 승인된 결합도 분석기의 결과를 주입한다. 분석 플러그인은 결합도 패키지 ID, 원장, 저장소, 좌석 설정에 접근하지 않는다. 호스트가 원래 식별자와 기간을 복원하고 설정 검증, 제안 이력·승인·실행과 감사를 관리한다. 읽기는 Judge를 호출하거나 좌석을 변경하지 않는다. Judge 설정이나 장애도 공급자의 권고를 바꾸지 않는다.

### 화면에서 읽기

같은 secure 공간의 카탈로그에서 활성 패키지와 리비전을 확인하고 SDK read를 사용한다. 호스트의 [공통 읽기 경로](../../docs/onboarding/org-coupling.md)는 `GET /api/packages/{id}/read?zone=secure&workspace_id=one&v={revision}`이다. 공간 헤더도 일치해야 한다. 여기서 쿼리의 `v`는 카탈로그 리비전이고 응답 본문의 `v`는 계약 버전이다.

| 요청 | 분석이 승인된 공간에서 서버가 선택하는 결과 |
|---|---|
| `kind=impact` | 결합도 없이도 영향평가를 제공한다. 완료한 개편이나 전후 관측 자료가 없으면 `{"v":1,"kind":"impact","impact":{}}`를 반환한다. |
| `kind=diagnosis` | 같은 공간의 결합도 공급자도 승인돼야 한다. 없으면 403이다. |
| 종류 생략 | 서버가 영향평가를 먼저 시도한다. 보고서의 Before가 없고 결합도가 승인된 경우에만 진단으로 전환한다. 분석만 승인되고 자료가 없으면 빈 impact를 반환한다. 완료한 개편의 관측 건수가 0인 경우에도 Before가 존재하면 진단으로 전환하지 않는다. |

공통 읽기는 `no_provision`을 반환하지 않는다. 화면이 진단을 재요청할 필요도 없다. 승인 누락·회수는 403, 리비전 충돌은 409(카탈로그 갱신), 공급자 실행·결과 검증 실패는 503이다. 기존 전용 경로 `GET /api/telemetry/org-coupling`, `GET /api/telemetry/org-impact`, `POST /api/org-optimization/diagnose`는 설치 여부와 무관하게 미등록 상태로 인증된 관리자의 직접 요청에도 404다. 256 KiB 및 2초 실행 제한을 유지한다.

[이관 전 함수별 책임과 비교 절차](BASELINE.md)에 호스트의 권한 검사 위치와 고정 입력을 정리했다.

## 설치와 회귀 검사

[실행기](../../docs/onboarding/plugin-runtime.md) 절차에 따라 승인된 출처와 키 ID를 사용해 생성한 manifest 원본을 Ed25519로 서명한다. 버전별로 서명·manifest 해시·배포본·공개 키를 고정하고 신뢰 항목의 projection을 org.analysis.read로 설정한다. 설치와 교체는 영향 확인 및 승인 후 진행한다. 활성화 전에 두 종류의 합성 입력을 검사한다. 장애 시 기존 버전으로 롤백하고 다시 활성화한다. 비활성화·제거와 신뢰 항목 해제까지 확인한다.

저장소 루트에서 아래 명령으로 두 플러그인을 검증한다. 통합 검사는 매번 일회성 시험 키로 원본 manifest에 서명하고 오서명을 거부한다. 일반 core.test와 경쟁 상태 계측 race.test를 순서대로 한 번씩 실행한다. 최초 실행 전과 각 실행 후에 SHA256SUMS로 두 호스트, SOURCE, 네 배포본의 11개 파일을 확인한다. 어느 쪽이든 필수 상태가 빠지거나 실패하면 통합 검사가 실패한다.

```sh
set -eu
out=$(mktemp -d)
export NERV_PLUGIN_CLI="$out/nerv-plugin"
go build -o "$NERV_PLUGIN_CLI" ./cmd/nerv-plugin
for v in 1.0.0 1.1.0; do
  sh examples/ext-org-coupling/verify.sh plugin "$out/$v" "$v"
done
sh examples/ext-org-coupling/verify.sh integration "$out"
```

SOURCE에는 HEAD와 작업트리 파일 내용의 SHA-256 집계값을 기록한다. 대상은 go.mod, go.sum, internal, sdk, cmd/nerv-plugin 및 두 플러그인 디렉터리의 Git 추적 파일과 무시되지 않은 신규 파일이다. 이 값은 통합 빌드 전후에 대조한다. 실제 바이너리와 소스의 대응은 독립 빌드로 확인한다.

macOS의 호스트 빌드에서는 cgo 디버그 정보에 임시 빌드 경로가 남지 않도록 컴파일 디렉터리를 고정한다. 별도 소스 대조가 필요하면 같은 Go·Clang 버전과 동일한 작업트리에서 다음 명령으로 두 바이너리를 비교한다. 출력 디렉터리는 원본 묶음과 분리한다.

```sh
set -eu
compare=$(mktemp -d)
sh examples/ext-org-coupling/verify.sh source > "$compare/SOURCE"
cmp "$compare/SOURCE" "$out/SOURCE"
if [ "$(go env GOOS)" = darwin ]; then
  CGO_CFLAGS="$(go env CGO_CFLAGS) -fdebug-compilation-dir=."
  export CGO_CFLAGS
fi
go test -trimpath -buildvcs=false -c -tags coupling_integration -o "$compare/core.test" ./internal/adapter/web
go test -race -trimpath -buildvcs=false -c -tags coupling_integration -o "$compare/race.test" ./internal/adapter/web
cmp "$compare/core.test" "$out/core.test"
cmp "$compare/race.test" "$out/race.test"
```

Release QA는 SHA256SUMS와 목록에 있는 11개 파일을 상대 경로 그대로 격리 복사하고 별도로 전달받은 목록 해시와 후보 SHA로 다음 명령을 실행한다. 실행 파일과 번들은 재빌드하지 않는다. 호스트 검사는 각 버전의 artifact.bin에서 frame.html을 직접 읽으므로 별도 화면 파일이 필요 없다.

```sh
sh examples/ext-org-analysis/qa.sh "$HOST_COPY" "$EXPECTED_SHA256" "$EXPECTED_REVISION"
```

PR과 릴리즈의 org-analysis-host는 일반·race 호스트마다 TestCouplingLifecycle의 10단계와 TestAnalysisOnlyFirstInstall을 함께 실행한다. 후자는 결합도를 등록한 적 없는 새 호스트에 분석 1.0.0만 설치한다. 각 로그에서 두 테스트의 RUN과 PASS가 한 번씩 나타나는지, 단독 설치의 배포본 해시와 접근·화면·회수·코어 검사 결과가 일치하는지 확인한다. 호스트별 종료 코드와 후보 SHA, SHA256SUMS 해시를 함께 기록한다. 누락·건너뜀·시간 초과는 실패로 처리한다.

필수 입력 검사는 배포본에서 직접 추출한 WASM으로 수행한다. 정상 입력에서 0과 false를 보존하고, 영향평가와 진단의 필수 필드 9개를 하나씩 생략하거나 null로 보낸다. 기존 18건에 더해 pairs 및 양방향 비율의 누락·null, 비율 0까지 8건을 검사한다. 각 버전에서 게스트가 모두 종료 코드 1로 거부하고 결과를 출력하지 않아야 한다. 실행기 오류나 트랩은 거부 성공으로 인정하지 않는다. CI는 버전별 `PASS required fields`와 `PASS diagnosis pairs`를 확인한다. QA는 위에서 해시를 확인한 사본으로 다음 명령을 실행하면 재빌드 없이 같은 검사를 수행할 수 있다.

```sh
set -eu
check=$(mktemp -d)
for v in 1.0.0 1.1.0; do
  unzip -p "$HOST_COPY/analysis/$v/dist/artifact.bin" "ext-org-analysis@$v/server.wasm" > "$check/server.wasm"
  node examples/ext-org-analysis/independent.cjs "$check" "$v"
done
```

TestCouplingLifecycle은 최초 미설치, 결합도만 설치, 양쪽 활성, 분석 교체, 롤백, 장애, 분석만 설치, 비활성, 제거, 서버 재기동에서 두 공간의 업무·좌석·비용·제안 조회를 반복한다. 각 호스트에서 위 순서대로 상태별 성공 기록이 한 번씩 있어야 한다. 중복, 순서 변경, 필수 상태 누락, 테스트 실패나 건너뜀은 모두 실패로 처리한다. 회수 뒤 접근 거부와 다른 공간 격리를 별도 확인한다.

## #1435 테스트 이관

| 기존 검사 | 담당 범위 |
|---|---|
| TestEvaluateOrgImpact 두 건 | 원장·기간과 세션 범위는 호스트, 지표·델타·결측·교란·권고는 TestImpact와 TestConfounders |
| TestReaderAdviceRequiresEvidence | 플러그인으로 전체 이관 |
| TestDiagnoseOrgOptimization_CouplingDrivenSplitVsMultiSession | 호스트의 영역 매핑과 제안 설정은 유지, 부하·표본·세션 재사용 비교는 TestDiagnosis |
| TestOrgProposals 및 TestOrgOptimizationEndToEnd | Judge가 권고를 대체하지 않음과 제안 승인·복구·반영 범위 검사 유지 |
| TestHandleTelemetryOrgImpact | 전용 경로의 미등록 확인. 정상 응답은 실제 배포본의 공통 읽기로 검사 |
| TestCouplingLifecycle | 고정 스냅샷·권고·대안·결정 요인 대조 유지, 분석 독립 교체와 상태별 검사 추가 |

호스트 단위 검사의 testdata/analysis는 별도 계산기 없이 이전 입력을 재생하기 위한 응답이다. TestMissing과 TestOrgDiagnosisMissingProvider는 필수 입력 및 구현체 누락을 확인한다. TestAnalysisRequiredResponseFields는 전후 total_cases와 completed_cases, 진단의 insufficient_samples가 누락되거나 null이면 호스트가 응답을 거부하는지 확인한다.

## 기준 비교

이관 전 기준(02ea552e18715f415f747acf426fbb6a92784335)과 이관본에서 cmd 및 internal의 Go 파일 개행을 합산했다. 실행 코드 153,037줄에서 152,947줄, 테스트 코드 100,020줄에서 100,279줄로 바뀌었다. SDK·플러그인·JSON 고정물은 해당 집계에서 제외했다.

Go 1.26.4 darwin/arm64에서 기준은 이관 대상 Go 파일에만 해당 SHA의 원본을 적용한 go test -overlay로 재현했다. 후보 83efec2b의 화면 가이드 변경은 양쪽에 유지했다. 겹치는 파일은 3af31904를 공통 기준으로 3방향 병합했다. 두 구성 모두 아래 조건으로 한 번 예열한 뒤 두 번 번갈아 측정했다. 측정 횟수가 적으므로 시간 차이로 성능 개선을 판단하지 않는다.

```sh
GOMAXPROCS=4 go test -json -p 1 -parallel 1 -count=1 -run 'Org(Coupling|Optimization|Impact|Proposal|Diagnosis)|Coupling|ClassifyRepoArea|ReaderAdvice|Impact' ./internal/app ./internal/adapter/web
```

기준과 이관본에서 각각 15건이 통과했고 실패와 건너뜀은 없었다. 두 패키지의 Elapsed 합계는 기준 5.390초와 3.303초, 이관본 4.071초와 3.837초였다. 이관본에서는 세션 조언 검사가 플러그인으로 이동하고 구현체 누락 검사가 추가됐다. 호스트 단위 검사 수치이며 WASI 실행 시간이나 운영 성능을 나타내지 않는다.
