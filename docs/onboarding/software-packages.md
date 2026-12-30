# 소프트웨어 내장 패키지 v1 · #1308

기준은 #1307이 반영된 `844b1e3c`다. UI/UX와 합의한 네 모듈은 모두 `1.0.0`이다. 기존 설치는 기존 동작을 유지한다. `nerv-web -manage-packages`를 사용하는 설치에서는 문서 패키지에 더해 아래 네 기능도 관리 대상이 된다. **이 모드를 이미 쓰는 설치에서는 업그레이드 후 소프트웨어 기능을 사용하기 전에 노드 허용·설치와 워크스페이스 승인이 필요하다.**

## 소유 경계

구현은 `internal/adapter/features` 아래에 있다. 각 패키지는 조회 응답, 기존 경로, 실행 권한과 설정 스키마를 선언한다. 호스트가 기존 도메인 서비스를 주입하고 인증·범위 판정과 정책 저장을 맡는다.

| ID | 패키지 | 조회 배열 | 기존 API 및 실행 경계 |
|---|---|---|---|
| repo | repository | repositories | 워크스페이스에 등록된 저장소 ID, 조직 분석, PR과 배포 대상 검증 |
| connector | connector | connectors | 커넥터 목록과 동기화, PR, CI 및 역병합에 필요한 연결 권한 |
| releases | releases | releases | 릴리즈 목록과 하위 API, 계획·병합·검증·배포·롤백 |
| stages | stages | stages | 프로젝트·스테이지 API, 저장소 바인딩, PR 금지와 기존 CI·역병합 정책 |

카탈로그는 `GET /api/capabilities?zone=secure&workspace_id={ws}`에서 조회한다. `/plugins/{id}` 경로와 `pkg.{id}.view` 확장 ID를 사용한다. `/api/packages/{id}/` 아래의 `module-session`, `bundle.js`, `read`는 기존 계약을 따른다. 조회 응답에는 요청 범위의 `workspace_id`와 표의 배열이 들어간다. 번들은 #1309의 원본 ESM을 내장한다. 관리 대상의 정적 `bundle.mjs` 접근은 차단한다.

## 승인·회수와 데이터

1. #1292 관리 API의 `actions`와 최신 `revision`을 사용한다. 노드에서 허용·설치한 후 secure 워크스페이스에서 필요한 기능을 활성화한다. 기존 저장소와 필요한 커넥터를 먼저 승인한다. 소프트웨어 스테이지에는 접근 가능한 저장소가 필요하다.
2. 활성화는 해당 범위에만 적용된다. 노드 금지, 권한 회수, 등록 해제 및 재시작 후 이전 승인만으로 실행할 수 없다. `capability.updated` 수신 시 셸은 목록을 다시 조회한다. 관리형 실행은 워크스페이스가 없는 CLI와 노드 공용 동기화 경로에서도 승인되지 않는다.
3. 데이터 스키마는 1이다. 기존 설정의 버전과 옵션을 검증하고 호환되는 프로필을 메모리에서 변환한다. 저장소를 복제하거나 설정 원본을 다시 쓰지 않는다. 릴리즈 스냅샷은 기존 원장을 그대로 사용한다. 버전·명령 경로·옵션이 호환되지 않으면 활성화를 거부한다.
4. 제거 전 영향을 확인하고 확인값을 제출한다. 등록 해제 후에도 관리 정책에 저장한 경로와 실행 권한의 소유 정보를 유지한다. 다시 설치해도 각 범위에서 재승인해야 한다.
5. #1202 초기 설치·추가 프로비저닝은 전용 카탈로그로 기존 6/4/2 구성과 단계 정책을 사용한다. `nerv_minimal`은 네 패키지를 조립하지 않는다.

## 회귀 검사

- `TestSoftwareModules`는 실제 JSONL 저장소, 기존 설정 프로필, 두 워크스페이스의 릴리즈, 모의 커넥터로 범위 격리와 승인 전후 호출 횟수, 제거·재설치·재시작, 미지원 스키마 차단과 원본 보존을 검사한다.
- `TestOnboardingV1`과 `TestOnboardingV1Managed`는 동일한 요청을 관리 기능 유무에 따라 각각 검사한다.
- `scripts/verify-package-isolation.py`는 빈 구성의 기동과 재시작, [ext-notes 독립 플러그인](../../examples/ext-notes/README.md)의 버전 전환과 호스트·셸 해시 불변성을 검사한다. `scripts/verify-document-package.py`는 문서 패키지 호환성을 검사한다.

### 후보별 독립 빌드와 전환 검사 · #1310

저장소 루트에서 실행한다. CI는 `demo/ci-smoke.py`에서 Playwright와 Chromium을 준비한다. 로컬에서 설치한 Chrome을 사용하려면 `NERV_CHROME_CHANNEL=chrome`을 지정한다.

```sh
go test -count=1 ./internal/arch -run '^TestPackageBoundaries$'
python3 scripts/verify-package-isolation.py --matrix
python3 scripts/verify-document-package.py
```

- repo, connector, releases, stages, document-approval을 대상으로 빈 구성 1개, 단독 5개, repo와 stages 혼합 1개, 하나씩 제외한 5개, 전체 1개를 빌드한다. 새 패키지는 조립 파일, 임베드 입력과 함께 검증 목록에도 추가한다.
- 실행마다 빈 Go 빌드 캐시를 사용한다. Gradle은 빌드 캐시를 끄고 공통 GWT 셸과 번역을 한 번 컴파일한다. 각 조합은 별도 디렉터리에 원본 소스와 해당 조립 파일만 복사한다. 기존 console.js, CSS 출력 및 packages 출력은 가져오지 않는다. 소스, 생성된 ESM, 매니페스트 크기·해시, 실행 파일에 내장된 번들, 인가 후 응답 바이트를 대조한다. 문서 모듈은 Go에서 직접 내장한다.
- 각 서버에서 미인증 401, 인증된 대시보드, 업무 생성과 재기동 후 조회를 확인한다. qa에서 활성화해도 other와 open에서는 읽기와 번들 접근이 거부되어야 한다. repo 없는 소프트웨어 stages는 빌드에 성공하고 활성화는 409 dependency_blocked로 거부되어야 한다.
- 전체 구성에서 같은 원장으로 기존 모드 → 관리 모드 → 재기동 → 기존 모드 복귀를 검사한다. 같은 후보의 모드 전환 검사다. 별도 Go 회귀는 네 패키지에 호환되지 않는 데이터 버전을 제시하고 409 migration_required, 기존 버전 재인가와 데이터 보존을 확인한다. #1309 브라우저 검사는 모의 API에서 화면과 직접 링크, 권한 회수, 등록 실패 시 정리를 검사한다.
- 금지된 import·경로 예시는 경계 검사에서 검출되어야 한다. repo 단독 빌드 후 임시 복사본에서 번들을 삭제하면 Go 임베드가 실패해야 한다.

CI의 UI 변경 PR과 수동 후보 검증에서 `Package QA checkout`의 commit, tree, run을 같은 시도의 `PASS 13 isolated CLI/web builds`, `PASS package QA`와 대조한다. run은 재시도 번호가 포함된 Actions URL이다. 체크아웃 SHA가 GITHUB_SHA와 다르거나 필수 브라우저 검사가 생략되면 실패한다. 병합 후 Release QA는 통합 후보에서 독립 확인한다.
