# 선택 패키지 격리 및 통합 회귀 · #1290

2026-12-30 KST · v0.10.108 · **공식 후보 판정 보류**

## 검사 대상과 CI 증거

- 재조회 시 공식 후보가 #1276을 포함한 `566eebdf0e9f9efb2e099fb4ab27ecbf0a315141`에서 #1283까지 포함한 `a1e05b64171ffe95f24b1138e8827ccebc6d1c3f`로 변경됐다. 두 SHA 모두 `python3 scripts/verify-document-package.py <SHA>` 실행 시 `BLOCKED: document-approval package missing from candidate`로 종료됐다. 후자의 [ci.yml 실행 52636202303](https://github.com/sayaya1090/nerv/actions/runs/52636202303)은 조회 시 진행 중이었다.
- 최초 조회한 공식 후보는 `8e564c6f8f125026960b8108d8427d356529fed7`이다. [ci.yml 실행 52633731034](https://github.com/sayaya1090/nerv/actions/runs/52633731034)는 2026-12-29T23:13:59Z에 성공했다. #1286은 병합됐지만 이 SHA에 #1287~#1290은 없다. 이 실행은 아래 패키지 검사의 원격 성공을 증명하지 않는다.
- 할당 기준은 `53cecc42aa126aec4b81a21a357f055f33e9afda`다. #1289 단독 등록에서 [기존 쓰기 경로](https://github.com/sayaya1090/nerv/blob/a8b85e7a0de933774389b305bb56aa79fa2e1bb9/internal/app/generic_stage.go#L85)가 stages 등록을 요구해 두 영역 모두 403 stage unavailable이 발생했다. #1292의 `f2f0600dccf8cbf2415e0fc6a0faa0ff27d0fb1d`에서 패키지 인가를 분리한 뒤 동일한 독립 검사로 단독·혼합 양쪽의 생성 200과 승격을 확인했다.
- **로컬 통합 입력 SHA-256**은 `690c290d013695921f4c70fbef660139650111b619791b6bfdbf90720a1f34ce`다. [재현 도구](replay-package-1290.py)는 #1286·#1289를 포함한 위 #1292 호스트에 #1287 `f48a2609f79493957fd97dce75dee26b8ec4fb46`, #1288 `4235ab0acf40d37501892110d4ad9e409704de5e`의 공통 기준 `be9bb14f` 이후 변경과 이 작업의 검사 파일을 조합한다. 경로와 파일 내용으로 계산하며 외부 테스트 의존성과 워크플로 참조는 제외한다. 임시 디렉터리에서만 생성하며 Git 병합 커밋은 없다.
- 조립 시 #1287의 옵션·자원·기존 단계 정책과 #1292의 설정 원본 보존·명령 소유권 검사를 함께 유지했다. #1288 위젯 등록에 #1289의 인증 모듈 분리를 유지하고 셸 전용 빌드에서는 분리 번들 생성을 생략했다. 이 선택들이 실제 병합본에도 반영되는지 확인해야 한다. CI는 재현 도구를 사용하지 않고 체크아웃을 직접 검사한다.

## 조합별 결과

아래 A~E는 재현 명령과 대응한다.

| 검사 | 기대 | 관측 |
|---|---|---|
| A · [경계 검사](../../internal/arch/package_boundary_test.go) | Core의 구현 import, 기능 간 import, 셸의 문서 ID 분기, UI 번들 간 절대·상대 참조 탐지 | 위반 예제 5개 모두 탐지, 통합 소스 검사 통과 |
| A · [빈 호스트](../../scripts/verify-package-isolation.py) | 선택 구현과 생성물이 없는 상태에서 서버·셸 빌드 | 0 lazy packages, JS 34개·CSS 14개, GWT 2개 permutation, Go nerv_minimal 빌드 성공 |
| A · [인증과 기본 업무](../../clients/web/ui/test/minimal-host.cjs) | 무인증 거부, 빈 카탈로그, 케이스 보존 | 첫 기동·재기동 모두 401, 인증 후 features=[], 최초 생성 201, 동일 목표 재조회. Chrome 대시보드 표시 및 선택 패키지 요청 0건 |
| B · [문서 단독과 내장 기능 혼합](../../internal/arch/testdata/document_matrix_test.go.txt) | 승인 전 차단, 승인 후 미리보기·저장·실행 일치 | alone과 combined에서 one·two 모두 valid, PUT applied, 번들·생성 200. 근거 없는 검토 400, 근거 포함 검토·승인·승격 200. GenericStageDocument는 revision 4, checkout 0, gitops 0 |
| B · 데이터 격리와 기존 설치 | 두 영역의 같은 ID가 서로 보이지 않아야 함 | 기존 v1 원장의 legacy-one/two와 신규 private-one/two 및 검토 근거가 각 영역에서만 조회됨. 한쪽 권한 회수 중 다른 영역 조회 유지 |
| B · 해제·재등록 | 이전 인가 폐기와 데이터 보존 | 회수·해제·재등록 직후 목록에서 사라지고 직접 읽기·쓰기·번들 403. 재승인 후 기존·신규 문서 복원, 미승인 영역 403 유지 |
| B · 중복·호환·부분 실패 | 기존 등록 유지, 신규 묶음 전체 거부 | 활성 ID의 중복 거부 후 기존 자료 조회 유지. 중복 묶음, 번들 버전 불일치, 계약 99, 두 번째 패키지의 진입점 누락을 각각 거부. 첫 패키지도 미노출 |
| B · [Chrome 화면](../../clients/web/ui/test/package-access.cjs) | 권한과 등록에 따라 메뉴·라우트·DOM 일치 | 두 구성 모두 활성·재승인 시 메뉴 1개 및 자기 문서만 표시. 회수·해제·네 가지 등록 오류·미승인 재등록 시 메뉴 0개, 라우트 없음, DOM 비움 |
| B · 관리 범위 | 전역 금지 우선, 재시작 후 재인가 | TestPackageManagement 및 Browser 통과. 개별 설치·제거와 재승인, 교차 접근 거부, 설정 커밋 실패 시 이전 상태 유지 |
| B·C · 기존 계약 | 선택 기능 0개 온보딩, #1202 v1, 소프트웨어 배포 정책 보존 | TestOnboardingWithoutOptionalFeatures, TestOnboardingV1의 setup/apply 및 workspaces/provision, TestSoftwareStageGates·Snapshot·SettingsIsolation과 관련 경쟁 상태 검사 통과 |
| D · UI 전체 | 모든 단위 테스트 통과 | **478/479**. #1288의 정적 등록 가정 1건 실패. 번들 동기화 통과 |
| E · CI 연결 | 데모 전용 실행과 ci 분리, 실패 코드 전파 | [CI 연결 테스트](../../clients/web/ui/test/ci-smoke.test.cjs) 2건 통과. 모의 통합 실패 코드 23 전파 확인. 실제 로컬 package_checks에서 경계·최소 기동·문서 회귀 순서 확인 |

## 남은 호환성 문제

#1288의 등록소만 사용하면 TestDocumentPackage/Browser에서 `route.render is not a function`이 발생했다. 인증된 모듈의 activate 전에 정적 등록소가 같은 ID를 선점했다. 조립 시 #1289의 인증 URL 분기를 유지하면 실제 문서 브라우저는 통과한다. 독립 검사도 동기화 전후에 applyHostPackageManifest를 호출해 이 충돌을 탐지한다.

반면 #1288의 `extension-registry-and-ports.test.cjs:347`은 인증 경로 `/api/packages/pkg.audit/bundle.js`에 정적 메뉴를 즉시 기대한다. 분리한 대조 실험에서 모의 bundle_path만 `/packages/...`로 바꾸면 해당 파일 6건이 통과했다. 원본 검사 결과에는 실패를 유지했다. #1288 정적 예제와 #1289 인증 모듈 예제를 분리하는 것이 필요하다.

## 재현

Go 1.26, JDK 25, Node, Python 3, Chrome과 위 로컬 Git 객체가 필요하다. 루트에서 실행한다. 재현 입력 디렉터리는 새 경로여야 한다.

```sh
(cd clients/web/ui/test && npm ci --ignore-scripts --no-audit --no-fund)
export NERV_CHROME_CHANNEL=chrome
# 실제 수정 SHA만 별도 검사
python3 scripts/verify-document-package.py f2f0600dccf8cbf2415e0fc6a0faa0ff27d0fb1d
qa=$(mktemp -d "$TMPDIR/qa1290.XXXXXX")
python3 docs/onboarding/replay-package-1290.py "$qa/input"
cd "$qa/input"
# A 및 B를 실행하는 실제 CI 함수
python3 -c 'import runpy; runpy.run_path("clients/web/ui/demo/ci-smoke.py")["package_checks"]()'
# B만 재실행
python3 scripts/verify-document-package.py
# C
go test -race -p 1 -parallel 1 ./cmd/nerv-web ./internal/arch ./internal/adapter/web ./internal/app -run 'Test(LocalBuildVersionInfo|PackageBoundaries|HexagonalLayering|GenericStageDocument|OnboardingV1|OnboardingWithoutOptionalFeatures|Capability|FeatureSettings|SoftwareStage|FeaturePolicy)' -count=1
# D
node clients/web/ui/shell-ui/assemble-assets.mjs --check
node --test clients/web/ui/test/*.test.cjs
# E
GITHUB_WORKFLOW=ci node --test clients/web/ui/test/ci-smoke.test.cjs
```

최소 빌드는 새 GOCACHE와 Gradle --no-build-cache --rerun-tasks를 사용한다. features·documentapproval·packages·plugins 구현, 다른 GWT 화면, 분리 대상 10개, 생성 console.js·css 및 기존 console과 packages 산출물은 제외한다. 다운로드한 의존성과 공통 셸 안의 기존 화면 코드는 유지한다. 최소 기동은 실제 임베드 셸을 사용하며 문서 회귀는 최소 HTML에 실제 등록소·로더·API를 연결한다.

[CI 진입점](../../clients/web/ui/demo/ci-smoke.py)은 ci 워크플로에서 데모 성공 후 package_checks를 호출한다. 문서 패키지가 빠진 트리는 BLOCKED로 종료한다. 원격 통합 CI와 실제 설치 업그레이드, 운영 배포·승인·면제는 수행하지 않았다.
