# 선택 패키지 격리 및 통합 회귀 · #1290

2026-12-30 KST · v0.10.108

## 검증 대상

**로컬 통합 후보 Git 트리 SHA** `5ddd644181a5bda9463aad6269a9aee1213f717f`에서 #1286~#1289와 #1290 검사를 함께 실행했다. 새 디렉터리 두 곳에서 같은 트리가 생성됐다. 아래 SHA는 각각 별도 입력이다.

- [릴리즈 기준 3ec07558](https://github.com/sayaya1090/nerv/commit/3ec07558538dad1a060c7668bf78485dfa5651fb)에 #1286, #1288, #1287과 콘솔 스모크 수정 #1301이 포함된다. [GitHub Actions ci 52639672800](https://github.com/sayaya1090/nerv/actions/runs/52639672800)은 성공했다. 이 원격 실행에는 #1289 및 #1290 검사가 포함되지 않았다.
- [#1289 PR #1296](https://github.com/sayaya1090/nerv/pull/1296)의 `c2c7327f0b48c195b0093baa0e731809d13c9818`은 조회 시 미병합 상태였다. [등록소 계약 테스트](https://github.com/sayaya1090/nerv/blob/c2c7327f0b48c195b0093baa0e731809d13c9818/clients/web/ui/test/extension-registry-and-ports.test.cjs#L315-L349)는 정적 경로 `/packages/`와 인증 경로 `/api/packages/`를 분리한다. 정적 번들은 매니페스트로 등록되고 인증 모듈은 activate 성공 전까지 경로와 메뉴를 점유하지 않는다. 이전 실패 1건을 포함해 488건이 통과했다.
- [재현 도구](replay-package-1290.py)는 별도 Git 객체 디렉터리와 인덱스에서 두 입력을 병합한다. 설정 복원 시 #1289의 CommandPath 비교와 #1287의 ValidOptions를 함께 적용한다. 범용 단계는 패키지 인가를 통과한 명령에 한해 독립 실행하고 기존 경로는 stagePolicy.CheckGeneric을 유지한다. #1290의 호스트 변경은 `97e5a530ad0bf168b38865c0c77c947254b9f726` 기준이며 QA 파일은 커밋 `4119b3362dc4a0e0e5c10cb60209f1737e37a1dc`에서 가져온다. 예상 충돌이나 최종 트리 SHA가 달라지면 중단한다. 원격 브랜치는 변경하지 않는다.

## 원격 CI 판정

운영자 결정에 따라 자동 PR 이후 통합 후보의 원격 결과를 별도로 확인한다. 재조회 시 #1296은 열려 있었고 GitHub에 `nerv/case-nerv-1290` 브랜치가 없었다. #1296 head와 QA 입력 커밋에서 각각 `pull_request`, `workflow_dispatch` 실행이 조회되지 않았다. 위 로컬 트리의 원격 성공 증빙은 아직 없다.

이번에 추가한 [CI 로그](../../clients/web/ui/demo/ci-smoke.py)는 GitHub Actions에서 실제 체크아웃한 HEAD와 GITHUB_SHA가 다르면 중단한다. PR의 경우 병합 결과 커밋이 소스 브랜치 HEAD와 다를 수 있다. 다음 세 항목을 같은 실행에서 확인한다.

1. `Package QA checkout`의 commit, tree, run 링크를 기록한다. 트리가 위 로컬 SHA와 다르면 새 후보로 기록한다.
2. 같은 시도의 로그에서 빈 호스트 기동·재기동, 문서 단독·혼합 UI 및 v1 통과와 마지막 `PASS package QA`를 확인한다.
3. 해당 실행의 전체 `ci` 결론이 `success`인지 확인한다. 패키지 단계 통과만으로 전체 성공을 판정하지 않는다.

로컬에서 `node --test clients/web/ui/test/ci-smoke.test.cjs` 2건이 통과했다. 모의 체크아웃 불일치 시 종료 1, 문서 검사 실패 시 종료 23과 성공 문구 미출력, 성공 시 커밋·트리·실행 시도 링크 출력을 검증했다.

## 기대값과 관측 결과

| 검사 | 기대값 | 실제 결과 |
|---|---|---|
| A · [경계 검사](../../internal/arch/package_boundary_test.go) | Core의 구현 import, 기능 간 import, 셸의 문서 ID 분기, UI 번들 간 절대·상대 참조 탐지 | 위반 예제 5개 모두 탐지, 통합 소스 검사 통과 |
| A · [빈 호스트](../../scripts/verify-package-isolation.py) | 선택 구현과 생성물이 없는 상태에서 서버·셸 빌드 | 0 lazy packages, JS 34개·CSS 14개, GWT 2개 permutation, Go nerv_minimal 빌드 성공 |
| A · [인증과 기본 업무](../../clients/web/ui/test/minimal-host.cjs) | 무인증 거부, 빈 카탈로그, 케이스 보존 | 첫 기동·재기동 모두 401, 인증 후 features=[], 최초 생성 201, 동일 목표 재조회. Chrome 대시보드 표시 및 선택 패키지 요청 0건 |
| B · [문서 단독과 내장 기능 혼합](../../internal/arch/testdata/document_matrix_test.go.txt) | 승인 전 차단, 승인 후 미리보기·저장·실행 일치 | alone과 combined에서 one·two 모두 valid, PUT applied, 번들·생성 200. 근거 없는 검토 400, 근거 포함 검토·승인·승격 200. GenericStageDocument는 revision 4, checkout 0, gitops 0 |
| B · 데이터 격리와 기존 설치 | 두 영역의 같은 ID가 서로 보이지 않아야 함 | 기존 v1 원장의 legacy-one/two와 신규 private-one/two 및 검토 근거가 각 영역에서만 조회됨. 한쪽 권한 회수 중 다른 영역 조회 유지 |
| B · 해제·재등록 | 이전 인가 폐기와 데이터 보존 | 회수·해제·재등록 직후 목록에서 사라지고 직접 읽기·쓰기·번들 403. 재승인 후 기존·신규 문서 복원, 미승인 영역 403 유지 |
| B · 중복·호환·부분 실패 | 기존 등록 유지, 신규 묶음 전체 거부 | 활성 ID의 중복 거부 후 기존 자료 조회 유지. 중복 묶음, 번들 버전 불일치, 계약 99, 두 번째 패키지의 진입점 누락을 각각 거부. 첫 패키지도 미노출 |
| B · [Chrome 화면](../../clients/web/ui/test/package-access.cjs) | 권한과 등록에 따라 메뉴·라우트·DOM 일치 | 두 구성 모두 활성·재승인 시 메뉴 1개 및 자기 문서만 표시. 회수·해제·네 가지 등록 오류·미승인 재등록 시 메뉴 0개, 라우트 없음, DOM 비움 |
| B·C · 기존 계약 | 선택 기능 0개 온보딩, #1202 v1, 소프트웨어 배포 정책 보존 | TestOnboardingWithoutOptionalFeatures, TestOnboardingV1의 setup/apply 및 workspaces/provision, TestSoftwareStageGates·Snapshot·SettingsIsolation과 관련 경쟁 상태 검사 통과 |
| D · UI 전체 | 정적 번들과 인증 모듈이 경로를 중복 등록하지 않음 | Node 488/488, 실패·생략 0. 조립 동기화 검사에서 JS 34개, CSS 14개, 지연 패키지 5개 일치. Gradle assembleConsole 성공. 최초 26개 실행, 최종 재검사 6개 실행·20개 캐시 사용 |
| E · CI 연결 | 데모 전용 실행과 ci 분리, 실패 코드 전파 | [CI 연결 테스트](../../clients/web/ui/test/ci-smoke.test.cjs) 2건 통과. 모의 통합 실패 코드 23 전파 확인. 실제 로컬 package_checks에서 경계·최소 기동·문서 회귀 순서 확인 |


## 로컬 CI 실행 증거

- 최종 입력에서 `go build ./cmd/nerv-web ./cmd/nerv` 성공. C의 첫 명령은 상위 테스트 20개를 포함하며 #1264의 두 회귀와 기능별 정책·설정 검사를 실행한다. 두 번째 명령은 아키텍처, 내장 등록·해제, 제공자 예제, 배포 및 발행 스냅샷 검사를 실행한다. 두 명령 모두 성공했다.
- `npm run test:e2e` 종료 코드 0. 대시보드, 독 스트림, 콘솔 회귀, 추가 화면, 수신함 서랍, 모바일 동작, 업무 탐색, 백그라운드 작업의 8개 스크립트에서 PASS 로그 72줄을 확인했다.
- `GITHUB_WORKFLOW=ci`로 [데모 검사](../../clients/web/ui/demo/ci-smoke.py)를 실행해 종료 코드 0을 확인했다. 한영·모바일·관리자·뷰어 시나리오 후 아래 기록을 확인했다. 최소 빌드의 Gradle 작업 7개는 모두 새로 실행됐다.

```text
--- PASS: TestPackageBoundaries
PASS zero packages, 401, empty catalog, case and browser startup
PASS zero packages, 401, empty catalog, case and browser restart
--- PASS: TestDocumentPackage/Browser
--- PASS: TestReleasePackageMatrix/alone/UI
--- PASS: TestReleasePackageMatrix/combined/UI
--- PASS: TestOnboardingV1//api/setup/apply
--- PASS: TestOnboardingV1//api/workspaces/provision
```

## 전체 콘솔 검사 중 수정한 항목

초기 트리 `23c8bd1f3f8735c456bab819e099b21c605a89c8`에서 모의 면제 저장 검사 한 번이 실패했다. 저장 POST가 시작된 뒤 이전 GET 응답이 도착하면 이전 상태인 blocked가 저장 결과로 선택될 수 있었다. 같은 트리에서 재시도 시 통과했다. [회귀 검사](../../clients/web/ui/test/e2e-console-regressions.cjs)는 모의 서버가 조회를 처리할 때 완료된 POST 번호를 기록한다. 응답의 상태값을 보고 표본을 선택하지 않는다. 최종 트리에서 지연 반영은 blocked, 저장·재조회는 waived, 저장 횟수 1회, 재조회 후 적용 버튼 0개를 확인했다. 운영 면제나 정책 변경은 없었다.

## 격리와 검증 범위

[최소 빌드](../../scripts/verify-package-isolation.py)는 새 디렉터리에 공통 소스만 복사한다. 기능 어댑터와 문서 패키지, 다른 GWT 화면, 분리 자산 10개, 생성 console.js·css 및 packages 디렉터리를 복사하지 않는다. 복사본의 호스트에서 문서 패키지 import와 등록문만 제외하고 조립기의 가이드 생성과 패키지 출력을 끈다. 원본 선언이 변경되면 검사에 실패한다. Go는 새 GOCACHE, Gradle은 --no-build-cache --rerun-tasks를 사용한다. 다운로드한 의존성은 재사용한다.

기존 설치 검사는 v1 원장과 저장 설정 복원, 제공자별 격리, 소프트웨어 관문과 릴리즈 스냅샷을 대상으로 한다. 문서 브라우저는 실제 서버와 모듈을 최소 HTML에 연결한다. 별도로 전체 콘솔을 빌드한다. #1292는 이 후보에 포함되지 않는다. 운영 설치 업그레이드·배포와 외부 Git 작업은 수행하지 않았다.

## 재현 명령

Git 2.54, Go 1.26, JDK 25, Node 24, Python 3과 위 Git 객체가 필요하다. 루트에서 실행한다. CI의 [기존 진입점](../../clients/web/ui/demo/ci-smoke.py)은 ci 워크플로에서 데모 성공 후 A와 B를 순서대로 실행한다. 별도 패키지 검사는 Chrome 사용 시 NERV_CHROME_CHANNEL=chrome을 지정할 수 있다.

```sh
set -e
qa=$(mktemp -d "${TMPDIR:-/tmp}/qa1290.XXXXXX")
python3 docs/onboarding/replay-package-1290.py "$qa/input"
cd "$qa/input"
go build ./cmd/nerv-web ./cmd/nerv
# A·B
NERV_CHROME_CHANNEL=chrome python3 -c 'import runpy; runpy.run_path("clients/web/ui/demo/ci-smoke.py")["package_checks"]()'
# C
go test -race -p 1 -parallel 1 ./cmd/nerv-web ./internal/arch ./internal/adapter/web ./internal/app -run 'Test(LocalBuildVersionInfo|PackageBoundaries|HexagonalLayering|GenericStageDocument|OnboardingV1|OnboardingWithoutOptionalFeatures|Capability|FeatureSettings|SoftwareStage|FeaturePolicy)' -count=1
go test -race -count=1 ./internal/core/capability ./internal/core/releasecontract ./internal/adapter/features/... ./internal/core/delivery ./internal/arch
# D·E
cd clients/web/ui
node shell-ui/assemble-assets.mjs --check
node --test test/*.test.cjs
./gradlew assembleConsole --no-daemon --build-cache --console=plain
export DEMO_BASE=/nerv-demo
node demo/build-demo.mjs build/console build/demo "$DEMO_BASE"
GITHUB_WORKFLOW=ci python3 -u demo/ci-smoke.py
(cd test && npm run test:e2e)
```
