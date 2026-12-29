# 선택 패키지 격리 및 통합 회귀 · #1290

2026-12-30 KST · v0.10.108 · **통합 통과 보류**

할당 작업트리와 로컬 origin/release/v0.10.108의 기준은 `be9bb14f50c978d63956e2d4d51d4d73c337ff16`이다. 이 기준에는 #1260 API가 있고 #1286~#1289가 없다. 최소 빌드는 이 기준에 #1290 변경을 적용해 실행했다. 아래 네 SHA는 서로 다른 로컬 스냅샷이다. 동일한 통합 후보에서 얻은 결과로 합산하지 않는다.

| 대상 | SHA | 검사와 관측 |
| --- | --- | --- |
| #1286 | `080878d9226b8716914c3759d6bada1d2e208831` | 패키지 등록·수명 주기, 온보딩 v1, 선택 기능 없는 초기 설정 통과 |
| #1287 | `f48a2609f79493957fd97dce75dee26b8ec4fb46` | web·app·capability의 정책·범용 단계·소프트웨어 단계·v1 대상 검사 통과 |
| #1288 | `4b6fb0001b91ce3dc1ace0cd09be622fb04030cc` | 번들 5개 동기화, 확장 등록소 테스트 4건 통과 |
| #1289 | `a8b85e7a0de933774389b305bb56aa79fa2e1bb9` | 혼합 등록 통과, 단독 등록 후 쓰기 실패 |

## 기대와 실제

| 조합 | 기대 | 관측 |
| --- | --- | --- |
| #1290 최소 빌드 | 선택 구현 없이 서버와 셸 빌드 | GWT 2개 permutation, 공통 JS 31개·CSS 14개 조립 및 Go 서버 빌드 성공 |
| 첫 기동 및 같은 상태 디렉터리에서 재기동 | 무인증 401, 인증 후 빈 카탈로그, 기본 업무 유지 | 두 번 모두 401 및 features=[], 최초 케이스 생성 201, 두 번 모두 목록에서 동일 목표 확인. Chromium 로그인 후 대시보드 표시, 패키지 요청 0건 |
| 구조 위반 | Core 구현 import, 정책 간 import, 셸 ID 분기, UI 번들 간 절대·상대 참조 거부 | [경계 검사](../../internal/arch/package_boundary_test.go)에서 위반 예제 5개 검출, 실제 기준 트리 통과 |
| #1289 단독 | 미리보기 valid, 저장 applied, 승인된 번들과 문서 생성 200 | 미리보기·저장·번들·메뉴 성공 후 one과 two 모두 POST /api/generic-stages 403 stage unavailable |
| #1289 + features.Builtins | 같은 입력으로 문서 생성 200 | 양쪽 모두 200. 기존 TestDocumentPackage/Browser도 생성·재조회·근거 검토·승인·승격 통과. Git·배포 모의 호출 0건 |
| 두 구성의 기존 v1 문서 | 같은 ID라도 해당 범위의 자료만 표시 | 원장에 미리 넣은 legacy-one 및 legacy-two 분리 조회. 영어 화면에서 자기 문서만 표시 |
| 권한 회수·해제·재등록 | 직접 읽기·쓰기·번들 403, 메뉴 및 직접 라우트 제거, 재인가 후 기존 문서 복구 | 두 구성에서 API와 브라우저 통과. one 권한 회수 중 two 조회 유지 |
| 중복·버전·계약·부분 실패 | 기존 등록 유지 또는 새 등록 전체 거부 | 중복·버전 불일치·진입점 누락은 API와 화면 차단, contract_version 불일치는 API 차단 확인 |
| 기존 설치·v1 | #1202와 기존 단계 정책 및 스냅샷 보존 | TestOnboardingV1, TestOnboardingWithoutOptionalFeatures, TestGenericStageDocument, TestSoftwareStage 계열 통과. 기존 실사용 설치의 업그레이드는 미검증 |

[단독 재현](../../internal/arch/testdata/document_matrix_test.go.txt)은 빈 등록소에 문서 패키지만 넣는다. [#1289 실행 경로](https://github.com/sayaya1090/nerv/blob/a8b85e7a0de933774389b305bb56aa79fa2e1bb9/internal/app/generic_stage.go#L85)는 쓰기 시 stages 등록을 별도로 요구한다. 카탈로그의 문서 패키지는 이 의존성을 선언하지 않는다. 생성 실패 이후의 신규 문서 승격은 단독에서 검증할 수 없다. 소프트웨어 배포 관문을 유지하면서 이 의존성을 해소한 뒤 다시 검사해야 한다.

## 재현

Go 1.26.4, JDK 25, Node, Python 3과 Chrome을 사용했다. Browser 플러그인이 없어 Playwright로 검사했다. Chromium 설치 환경에서는 NERV_CHROME_CHANNEL을 생략한다.

```sh
(cd clients/web/ui/test && npm ci --ignore-scripts --no-audit --no-fund)
export NERV_CHROME_CHANNEL=chrome
python3 scripts/verify-package-isolation.py
go test -race -p 1 -parallel 1 ./cmd/nerv-web ./internal/arch ./internal/adapter/web ./internal/app -run 'Test(LocalBuildVersionInfo|PackageBoundaries|HexagonalLayering|GenericStageDocument|OnboardingV1|OnboardingWithoutOptionalFeatures|Capability|FeatureSettings|SoftwareStage)' -count=1
node --test clients/web/ui/test/*.test.cjs
node clients/web/ui/shell-ui/assemble-assets.mjs --check
python3 scripts/verify-document-package.py a8b85e7a0de933774389b305bb56aa79fa2e1bb9
```

마지막 명령은 로컬 커밋을 임시 경로에 풀고 Go overlay로 독립 테스트만 추가한다. 해당 SHA에서는 단독 생성 실패로 종료 코드 1이 정상적인 재현 결과다. 인자 없이 실행하면 현재 트리를 검사하며 미포함 후보는 BLOCKED를 반환한다.

[최소 빌드](../../scripts/verify-package-isolation.py)는 별도 임시 트리에 Go 호스트와 공통 소스, 문서 임베드 입력, GWT 셸·브리지·공통 컴포넌트만 복사한다. features, documentapproval, packages, plugins 구현과 다른 GWT 화면 모듈, #1288 분리 대상 10개, 생성 console.js·css, 기존 console 디렉터리와 packages 산출물을 복사하지 않는다. 새 GOCACHE와 Gradle --no-build-cache --rerun-tasks를 쓴다. 의존성 다운로드 캐시와 기존 셸 내부의 레거시 화면 코드는 유지한다. [최소 브라우저](../../clients/web/ui/test/minimal-host.cjs)는 실제 임베드 셸을, [통합 브라우저](../../clients/web/ui/test/package-access.cjs)는 실제 등록소·로더·API와 격리 HTML을 사용한다.

기존 ci 워크플로의 [Chromium 검사](../../clients/web/ui/demo/ci-smoke.py)가 데모 성공 후 최소 빌드를 호출한다. 계약 또는 문서 패키지가 있는 트리에서는 통합 검사 실패·누락도 실패로 처리한다. 두 구성 요소가 모두 없는 선행 기준에서는 미실행을 출력한다. Go 경계 검사는 internal/arch에 포함된다. 로컬에서 개별 검사를 실행했으며 원격 CI, 전체 선행 병합본, 운영 배포·승인·면제는 수행하지 않았다.
