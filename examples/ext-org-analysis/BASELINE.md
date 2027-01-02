# 조직 분석 이관 전 동작 기준 (#1587)

기준은 `35cfe69470f6aa22ddb194c721ccb478dfefc4c7`, 제출 기반은 `ae3b9b2f01b2d106866b7495dc25c4046c12bb7b`이다. 두 커밋 사이에서 아래 Go 파일과 플러그인 템플릿은 동일하다. 이 문서는 이관 전 v1 동작을 기록한다. #1586의 관측 계약 문서와 #1588~#1590의 구현은 별도 범위다.

## 요청이 통과하는 경계

[공통 읽기](README.md#화면에서-읽기)는 패키지 등록과 사용 승인을 구분한다. 아래 표의 ‘호출자’는 앞 단계에서 범위가 확정된 내부 호출을 뜻한다. 해당 함수에는 독립적인 접근 허가 권한이 없다. 파일명은 각 절에서 지정한 디렉터리 기준이다.

### HTTP와 공급자 연결 · internal/adapter/web

| 파일 · 함수 | 입력과 가공 | 권한·검증 | 출력 | 현재 담당 |
|---|---|---|---|---|
| packages.go · RegisterPackages | 내장 패키지 기술자와 경로 등록 | 버전·권한·중복 검사, 외부 패키지는 별도 LoadExternal 경로 | 등록 또는 오류 | 코어 |
| UnregisterPackage → unregisterPackageLocked | ID로 해당 등록 세대 해제 | 잠금 안에서 진행 중 호출 취소 및 해당 승인 제거 | 해제 여부와 capability.updated 알림 | 코어 |
| packageAccess → packageAccessLocked | 요청·공간·ID로 현재 버전 선택 | 세션·범위·등록 세대·활성 상태·의존성 검사 | 패키지와 리비전, 거부 시 빈 리비전 | 코어 |
| handlePackage | 경로와 쿼리에서 read·세션·프레임·명령 분기 | 공간·리비전·종류 확인, 잘못된 종류나 중복 종류 거부 | 공통 HTTP 응답 | 코어 |
| org_analysis.go · providesAnalysis, probeAnalysis | 외부 권한 선언 판별, 빈 impact와 diagnosis 합성 입력 실행 | 설치 전 점검, 사용자 승인과 별개 | 지원·준비 여부 | 코어 |
| analysisForRequest | 공급자와 리비전을 묶어 read 호출 함수 생성 | 실행 전후 등록·권한·취소 확인 | JSON 또는 접근·실행 오류와 재검사 함수 | 코어 |
| serveAnalysisFrame | kind에 따라 평가 또는 진단 호출, 표시할 집계만 추출 | 두 공급자의 요청 수명 추적, 응답 직전 재확인 | v1 impact 또는 diagnosis, no-store | 코어 |
| analysisError, couplingError | 앱과 실행기 오류를 HTTP로 변환 | 권한 거부와 분석 실패 구별 | 403·503 또는 호출자 처리 | 코어 |
| org_coupling_plugin.go · providesCoupling, couplingProvider | 등록된 외부 패키지에서 결합도 권한 선언 검색 | 선언 확인 후 packageAccessLocked로 공간 승인 확인 | 공급자와 리비전 | 코어 |
| projectCoupling | 정렬된 영역별 사례 참조를 순번으로 치환 | 호출자, 복원표는 호스트에 유지 | domains와 역참조표 | 코어 |
| decodeCoupling | 반환 쌍을 입력 집합과 대조하고 참조 복원 | 순번·교집합·누락·중복·양방향 비율·정렬 검증 | 검증된 쌍 또는 오류 | 코어 |
| couplingAnalyzer, couplingValid | 영역 ID 정렬 후 투영·실행·검증, 현재 연결 대조 | 저장소 실행 권한·리비전·취소 재검사 | 쌍 계산 함수 및 유효 여부 | 코어 |
| serveCouplingFrameData | 스냅샷에서 영역별 건수와 쌍 추출 | 요청 추적과 재검사, 사례 참조 제거 | 화면용 집계 | 코어 |

### 관측과 분석 · internal/app

| 파일 · 함수 | 입력과 가공 | 권한·검증 | 출력 | 현재 담당 |
|---|---|---|---|---|
| org_coupling.go · ComputeOrgCoupling → computeOrgCoupling | 기간과 공간의 사례에서 영역·좌석 부하·인계를 집계 | 공용 진입점은 secure·공간·분석기 필수. 내부 domainsOnly는 영향평가용 영역만 반환 | 스냅샷 또는 영역 목록 | 코어 |
| normalizeRepoRelPath, ClassifyRepoArea | 상대 경로 정리 후 최장 경계 접두어, 없으면 디렉터리 깊이 2 적용 | 호출자 | 영역 | 코어 |
| collectCaseRepoIDs, resolveCaseRepoID | 사례·좌석·힌트와 저장소 구성 대조 | 호출자 | 저장소 후보와 선택 ID | 코어 |
| gitFindCommitsByCaseID, gitCommitChangedFiles, lookupMergedPRDetail | 이력 포트와 커넥터로 커밋·파일·병합 정보 조회 | 호출자 범위, 게스트에 원본 전달 금지 | 변경 근거 | 코어 |
| appendUniqueString, sortedKeys, computeOrgCouplingSnapshotID | 중복 제거·키 정렬 및 스냅샷 식별값 계산 | 호출자 | 목록·스냅샷 ID | 코어 |
| org_impact.go · EvaluateOrgImpact | 지정 또는 최근 완료 개편 기준으로 전후 관측 구분. 적용 시각은 이후에 포함 | secure·공간·분석기·취소 확인 | 평가 보고서, 대상이 없으면 Before 없이 반환 | 코어 |
| loadCompletedOrgProvisions | 완료 이력을 적용 시각·ID 순으로 정렬 | 구역과 워크스페이스 필터 | 개편 후보 | 코어 |
| WithSpecializedSessionStatsProvider, collectSpecializedSessionStats | 통계 제공자 설정 및 기간·좌석별 통계 수집 | 호출자 범위 | 서비스 설정, 지원 여부와 통계 | 코어 |
| observeCaseForImpact, caseMatchesImpactTarget | 사건에서 대기·비용·재작업 등을 관측하고 영역·좌석과 대조 | 호출자, 관측 유무 보존 | 사례 관측값과 포함 여부 | 코어 |
| org_analysis.go · runImpact, restoreMetrics | 전후 관측을 v1로 변환하고 결과에 기간과 근거 복원 | 호출자, 비용·토큰 등 미관측값 유지 | 영향평가와 기간별 지표 | 코어 |
| runDiagnosis | 스냅샷·세션·표본 기준을 순번으로 변환하고 결과 복원 | 호출자, 양방향 비율 누락 거부 | 추천·대안·요인 | 코어 |
| ordinals.token, list, sessions, restore | 요청별 치환표 생성, 목록과 Magi 세션 변환, 역치환 | 호출자, 요청 간 재사용 금지 | 가명 입력과 복원 함수 | 코어 |
| analyzeOrg, DecodeAnalysis, hasAnalysisFields, validOrdinals | 주입된 분석기 호출 후 응답을 입력과 비교 | 공급자 필수, 종류·필수값·허용 순번·지표 검증 | 검증 결과 또는 오류 | 코어 |

### 게스트와 남겨야 할 호출자

| 위치 · 함수 | 입력과 가공 | 권한·검증 | 출력 | 현재 담당 |
|---|---|---|---|---|
| ext-org-coupling/main.go.tmpl · read | 영역별 사례 순번을 교차 집계 | 호스트의 org.coupling.read 승인, 투영 형식·크기 확인 | 공동 변경 쌍과 방향별 비율 | 조직 분석 |
| ext-org-analysis/main.go.tmpl · read → evaluate / diagnose | 관측값 또는 부하·쌍을 계산 | 호스트의 org.analysis.read 승인, 게스트에서 필수값 검증 | 변화량·교란·판정·권고 또는 대안·반증 | 조직 분석 |

진단의 DiagnoseOrgOptimization과 제안의 CreateOrReviseOrgProposal은 구별한다. 읽기만으로 제안 이력을 쓰거나 좌석을 변경하지 않는다. 제안 버전·검토·승인·실행·복구와 공용 업무·좌석·사용량 조회는 호스트에 유지한다. TestOrgProposals_LifecycleGuardsAndJudgeOptionality, TestOrgOptimizationEndToEnd 및 TestOrgOptimizationHTTP_InboxIntegrationAndRBAC로 확인한다.

## 고정 입력과 기대값

| 검사 | 구분할 결과 |
|---|---|
| TestEmpty, TestAsymmetricCoChange, TestOrderAndWitnesses, TestCouplingContract | 교집합이 없으면 빈 배열. 두 영역의 사례가 [[0,1],[0]]이면 공동 변경 1건, 비율 0.5와 1. 공동 변경 수 내림차순, 동률이면 양쪽 영역 ID 순, 근거 순번 오름차순 |
| TestImpact, TestConfounders, TestMissing | 최소 3건에서 양쪽 3건은 개선·keep_current, 2건과 4건은 표본 부족 교란 포함. 미관측 비용과 변화량은 null |
| TestDiagnosis, TestCouplingLifecycle | 영역 사례 2→3건에서 부족 여부 전환. 재시도와 세션 재사용에 따른 권고와 세 대안 확인. 통합 입력은 5건 중 1건 공동 변경, 비율 0.2와 1 |
| TestAnalysisRequiredResponseFields, independent.cjs | 명시적 0·false는 보존한다. 필수값 누락·null 18건을 거부한다. 유효한 빈 pairs와 달리 목록 자체가 없거나 null이면 실패한다. 실제 쌍은 양쪽 비율이 (0,1]이어야 한다. |

마지막 행의 게스트 입력 경계에만 검사를 추가했다. 기존 TestCouplingContract는 **결합도 응답** 검증이다. **분석 입력**은 정상 쌍 하나에서 목록 누락·null 2건과 ab·ba 각각 누락·null·0 6건을 독립 WASI에서 거부한다. 기존 기대값을 유지한다.

## 동일 조건 비교

Go 1.26.4 darwin/arm64. 저장소 루트에서 기준을 빈 임시 디렉터리에 `git archive 35cfe694 | tar -x -C "$base"`로 풀고 기준 루트와 제출 작업트리 루트에서 아래 명령을 각각 한 번 예열한다. 이후 기준→제출 순으로 두 번 교대한다. 실행마다 JSON을 별도 보관한다.

```sh
GOMAXPROCS=4 go test -json -p 1 -parallel 1 -count=1 \
  -run 'Org(Coupling|Optimization|Impact|Proposal|Diagnosis)|Coupling|ClassifyRepoArea|ReaderAdvice|Impact|Analysis' \
  ./internal/app ./internal/adapter/web
```

| 대상 | 매회 통과 / 실패 / 건너뜀 | 1회차 | 2회차 |
|---|---|---:|---:|
| 35cfe694 | 27 / 0 / 0 | 3.800초 | 5.163초 |
| ae3b9b2f 작업본 | 27 / 0 / 0 | 5.117초 | 5.845초 |

Test가 있는 pass 이벤트를 패키지와 이름으로 대조했다. 상위 19건과 하위 8건이며 앱 23건, 웹 4건이다. 시간은 Test가 없는 두 패키지의 Elapsed 합이다. 별도 태그 통합·브라우저·빌드 시간을 제외한다. 두 번의 측정으로 성능 추세를 판단하지 않는다.

두 기준에서 아래 경로의 추적 파일별 LF 수를 합산했다. 빈 줄과 주석을 포함하고 _test.go 및 _test.go.tmpl을 검사 열로 분류했다. JS·문서·생성물은 제외했다.

| 경로 | 실행·계약 | 검사 |
|---|---:|---:|
| internal/app/org*.go | 4516 | 2023 |
| internal/adapter/web/org*.go 및 packages.go | 1193 | 1959 |
| sdk/organalysis/*.go | 143 | 0 |
| examples/ext-org-coupling/*.go.tmpl | 87 | 56 |
| examples/ext-org-analysis/*.go.tmpl | 900 | 186 |

## 변경 후 확인

- [독립 실행 및 통합 명령](README.md#설치와-회귀-검사)으로 두 버전의 Go·UI·WASI·브라우저와 실제 패키지를 검증한다. 분석 경로는 plugins/org-analysis/ci.json의 org-analysis-host와 scripts/ci_residue.py의 full 대상이다.
- 결합도 단독은 일반·race 각각 8상태×8, 통합은 각각 10상태×8 및 결합도 등록 이력이 없는 TestAnalysisOnlyFirstInstall을 확인한다. 결합도 제거 뒤의 analysis_only와 최초 설치를 구별한다. [잔존 검사](../../docs/onboarding/plugin-acceptance.md)로 전용 경로·메뉴·구독·지연 응답을 확인한다.
- 후보나 배포본이 바뀌면 관련 검사를 다시 수행한다. 후보 SHA·소스 집계·호스트와 패키지 해시·실행 시간·최초 실패와 중단 범위를 기록한다. 누락·0건·건너뜀은 통과로 집계하지 않는다. Release QA에는 같은 배포본과 재현 명령을 전달한다.
