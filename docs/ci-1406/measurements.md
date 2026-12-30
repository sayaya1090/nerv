# PR 검사 시간과 화면 회귀 검증 (#1406)

## GitHub Actions 관측

단위는 초다. 대기는 changes 종료부터 각 job 시작까지의 간격이며 러너 배정만의 시간은 알 수 없다. Go 명령은 컴파일을 포함한다. Gradle 캐시는 FROM-CACHE 작업 수다.

| 실행과 체크아웃 | Go 대기 / job / 명령 | UI 대기 / job | Gradle / 캐시 | 데모 조립 / smoke 및 패키지 |
|---|---|---|---|---|
| [#1391 실패](https://github.com/sayaya1090/nerv/actions/runs/52778755263) 00201c94 | 128.6 / 565.1 / 560.1 | 11.0 / 152.0 | 25 / 20 | 0.45 / 도중 실패 |
| [#1407 성공](https://github.com/sayaya1090/nerv/actions/runs/52803514893) 1d0a60a0 | 10.8 / 272.1 / 267.6 | 11.3 / 517.5 | 42 / 18 | 0.31 / 266.0 |

#1391에서 peermcp는 캐시 적중, web은 201.345초 후 실패, app은 338.621초, ledger는 테스트가 없었다. #1407은 web만 250.087초가 걸렸고 결과 캐시 적중이 없었다. UI 선행 검사는 각각 536건과 539건 통과, 각 3건 건너뜀이다. #1407의 E2E와 정리는 약 205초다. 변경 범위와 실패 지점이 달라 두 실행으로 개선율을 산출할 수 없다.

## Go 패키지 병렬도

aa846b20bc5cff9cfa5aaa5bc6e7d2ec3443a405, macOS arm64, 14코어 64GB, Go 1.26.4. 다음 표본을 같은 작업트리에서 측정했다. 전체 패키지 회귀 시간은 별도로 확인해야 한다.

```sh
for p in 1 2 2 1 1 2; do
  GOMAXPROCS=4 /usr/bin/time -l go test -json -race -p "$p" -parallel 1 -count=1 -timeout 20m \
    -run 'Test.*(CaseProposal|WorkspaceIssue|WorkspaceInbox|ResolveDecisionSequential|InboxAgentTriage|InlineProtectedPaths|CaseSettings|ProtectedPaths|IssueProposal|ClosedAndMergedPR|WorkspaceDecision|WorkspaceRelease|CaseOwnedPR)' \
    ./internal/adapter/peermcp ./internal/adapter/web ./internal/app ./internal/core/ledger || exit 1
done
```

| 패키지 병렬도 | 벽시계 시간(초) | 최대 RSS(바이트, 실행 순) |
|---|---|---|
| 1 | 89.65 (최초 빌드), 42.17, 32.59 | 1016086528, 376160256, 377438208 |
| 2 | 26.57, 33.42, 33.86 | 371310592, 374161408, 376422400 |

결과 캐시를 끈 6회 모두 하위 테스트 포함 51건 통과, 실패·건너뜀·race 보고 0건이다. JSON 종료 이벤트의 Package/Test를 정렬해 줄바꿈으로 연결한 SHA256은 모두 `613e90d9a8dbe4a36b41cfbe186a93fa9984fe7438b8f938e0ad7615a8f7784b`이다. RSS는 개별 프로세스 최댓값이며 동시 실행 총량은 측정하지 않았다. 다른 작업과 경합했고 마지막 쌍에서는 병렬 실행이 더 느렸다. 전체 러너에 대한 속도 향상은 확정할 수 없다.

같은 4개 패키지에서 위 명령의 `-json -count=1 -run …`을 `-list '^Test'`로 교체하면 병렬도 1·2 모두 최상위 테스트 711건이다. 테스트 이름을 정렬한 두 파일은 cmp로 일치했다. 목록 조회와 실제 51건 실행을 구분한다. 표본의 편차와 자원 경합을 고려해 PR 기본값 1을 유지한다.

PR은 이미 변경 디렉터리를 중복 제거하며 모듈 변경은 ./...로 확장한다. 패키지를 더 줄이면 해당 패키지의 고유 회귀를 잃는다. 데모의 verify-package-isolation.py는 NERV_PLUGIN_BROWSER=1 및 격리 빌드를 사용한다. verify-document-package.py는 GOWORK=off, overlay 및 NERV_DOCUMENT_BROWSER=1로 실행한다. Onboarding v1 호환, 동적 플러그인, 문서 단독·조합, 경계 검사와 일반 race 검사를 유지한다. 폐기된 기능으로 확인된 검사는 없다.

## UI 실행 순서와 재현

같은 기준 커밋의 원본과 변경본에서 Node 24.4.1, Playwright 1.65.1, Chromium headless shell을 사용했다. clients/web/ui에서 GITHUB_WORKFLOW=ci로 clean assembleConsole --no-daemon --build-cache 후 demo/build-demo.mjs로 /nerv-demo를 만들었다. 원본에서도 비교용으로 동일한 8개 파일을 빌드 후 직접 실행했다.

| 측정 | Gradle 경과 / 캐시 | 선행 통과·실패·건너뜀 | 조립 후 8파일 경과 / 통과·실패·건너뜀 |
|---|---|---|---|
| 원본 1 | 39.36초 / 20 | 539·0·3 | 10.05초 / 25·1·0 |
| 원본 2 | 13.21초 후 실패 | 540·1·1 | 미도달 |
| 변경 1 | 22.58초 / 20 | 515·0·0 | 30.45초 / 26·0·0 |
| 변경 2 | 30.93초 / 20 | 515·0·0 | 31.15초 / 26·0·0 |

원본 2에서 의존성 요약이 250ms 안에 준비되지 않아 실패했다. 이후 두 패널이 렌더링될 때까지 최대 5초 기다리도록 보완했다. 원본 1의 릴리즈 카드 하단은 195px 폭에 영문 버튼이 줄바꿈되어 중심이 2516.5px와 2480.5px로 갈렸다. 레인 폭을 조정하고 모바일 수신함 일괄 작업의 행 높이도 맞췄다. 전체 화면 검사는 앱의 언어와 테마를 실제 전환해 1440px 한국어·영어와 390px 영어를 확인한다.

CI의 optional-feature-packages.test.cjs 2건은 이미 패키지 격리 단계가 건너뜀 없이 강제하므로 그곳에서만 실행한다. 두 차례 각 2건 통과했다. 새 실행 목록 검사 1건을 포함해 총 543건이다. 독립 Gradle 빌드와 복구 훈련은 기존 목록을 유지한다. 빌드 후 필수 검사 실패, 누락, skip, todo는 CI 실패로 처리한다. 원본의 조기 실패와 캐시·부하 차이를 고려해 UI 총 시간 단축을 주장하지 않는다.

조립 후 `node --test --test-timeout=120000 --test-reporter=tap test/*.test.*`로도 34.59초에 543건 통과, 실패·건너뜀 0건을 확인했다. 테스트 이름별 출현 횟수를 비교하면 원본 542건에서 사라진 항목은 없고 `CI defers every browser-dependent test file exactly once`만 추가됐다. 독립 실행과 CI의 세 목록(515 + 26 + 2)도 일치했다.

워크플로 수정 전 로컬 통합 실행에서 `GITHUB_WORKFLOW=ci DEMO_BASE=/nerv-demo python3 demo/ci-smoke.py`는 396.42초에 종료 코드 0을 반환했다. 브라우저 26건(32.23초), 선택 패키지 2건(1.26초), 격리 CLI·웹 빌드 13개 조합과 문서·하위 호환 검사를 통과했다. test 디렉터리의 `npm run test:e2e`도 8개 스크립트 모두 종료 코드 0으로 완료했다. 두 명령은 일부 동시 실행했으므로 시간을 합산하지 않는다.

## 워크플로 적용 후 재검증

PR과 스테이징의 assembleConsole 단계에만 `-PciPostBuildChecks`를 지정했다. 일반 Gradle 호출은 같은 CI 환경에서도 전체 목록을 유지한다. 경로 필터와 필수 작업 판정을 실제 Bash로 확인하는 테스트가 한 건 더 추가됐다. 증분 조립은 10초(26개 작업 중 24개 최신), 선행 516건과 조립 후 26건(30.31초), 선택 패키지 2건(0.89초) 모두 통과했다. 총 544건으로 실패·건너뜀은 없었다.

같은 macOS에서 internal/adapter/web과 internal/app 바로 아래의 추적 Go 파일 중 git ls-files 순서대로 200개를 변경 목록으로 주입해 원본과 수정본의 changes 셸을 두 번씩 실행했다. 대상은 두 패키지로 동일했다. 파일마다 dirname, ls를 호출하던 원본은 1.0178초와 1.0001초, Bash 내장 연산으로 디렉터리를 중복 제거한 수정본은 두 번 모두 0.0109초였다. 이 측정에는 실제 Git 조회와 러너 대기가 포함되지 않는다.

경로 조회 실패와 필수 job 건너뜀은 PR 관문을 통과하지 않는다. 변경된 Go 명령은 모의 종료 코드 23을 보존했다. 실제 -race 실행에서 internal/arch는 5.545초에 통과했고 internal/core/ledger에는 테스트 파일이 없었다. 패키지 병렬도와 패키지 내부 병렬도는 각각 1로 유지했다.

최종 독립 실행도 30.38초에 544건 모두 통과했다. CI 분리 실행과 테스트 이름별 횟수를 대조한 결과가 일치했다.
