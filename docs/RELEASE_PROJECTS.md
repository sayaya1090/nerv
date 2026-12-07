# 배포 스테이지와 승격 파이프라인

**운영 계층은 노드 -> 워크스페이스 -> 배포 스테이지 -> 릴리즈이다.** 워크스페이스는 팀의 협업과 권한 범위, 배포 스테이지(`delivery.Project`, `[projects.*]`, `/api/projects`)는 출시할 환경, 브랜치, 승인 및 검증 정책, 선행 승격 순서(`upstream_targets`)를 뜻한다. 별도의 `/projects` 메뉴 대신 `/releases` 아래에서 파이프라인 보드와 배포 스테이지를 함께 관리한다. [표준 용어집](ARCHITECTURE.md#운영-범위와-릴리즈-용어)

## 콘솔 전용 화면과 URL

- `/releases` : Kargo 스타일 승격 파이프라인 보드 (`소스 저장소 -> 1단계 스테이지 -> 2단계 스테이지`), 마일스톤 칸반, 추적 그래프
- `/releases/new` : 새 릴리즈 계획 작성 전용 화면 (대상 스테이지 그래프 선택 및 직전 배포 태그/커밋 SHA 기반 `#new-rel-rollback` 자동 채움 포함)
- `/releases/:releaseId/edit` : 릴리즈 계획 수정 전용 화면
- `/releases/stages` : 배포 스테이지 목록 (상단 의존관계 그래프와 하단 스테이지 카드 모두 `upstream_targets` 위상 깊이 → 저장소 → 환경 진행 순으로 정렬)
- `/releases/stages/new` : 새 배포 스테이지 등록 전용 화면
- `/releases/stages/:stageId` : 배포 스테이지 편집 전용 화면 (순환 의존을 유발하는 하위 스테이지는 선행 스테이지 선택에서 자동 제외)

## 순차 승격과 다중 스테이지 릴리즈

- 각 스테이지에 `upstream_targets`를 지정해 선행 스테이지 의존성 DAG를 구성한다. 저장 시 백엔드(`UpsertProject`)가 순환 의존을 검증하며, 편집 UI에서도 하위 스테이지는 선택 목록에서 제외한다.
- 릴리즈는 `target_ids`(포함 스테이지 목록), `stage_states`(스테이지별 배포 상태), `stage_strategies`(GitOps/카나리 커넥터 연결 시 스테이지별 전략)를 보관한다.
- `DeployReleaseStage`는 지정한 스테이지의 모든 선행 스테이지가 배포 완료(`released`)되었는지 검증한 뒤 스테이지별 배포를 진행한다.
- 비운영(`staging`/`dev`) 스테이지는 선행 스테이지 완료 및 해당 스테이지의 모든 검증 관문 통과 시 `AutoPromoteNonProdStages`로 자동 승격되며, 운영(`production`) 스테이지는 수신함 관리자 승인 후 수동 배포한다.
- 스테이지 검증 관문(`ProjectMilestoneSpec`)은 수동(`manual`), CI 자동(`ci_auto`), 로컬 스크립트(`script`) 세 가지 실행 모드를 지원한다. 모든 모드에 `labels`, `checklist`, `attachments`(링크/런북)를 템플릿으로 선언할 수 있으며, CI 자동(`dispatch`) 관문에는 `{version}`, `{stage_id}`, `{candidate_sha}` 등 치환 변수를 쓰는 `workflow_inputs`를 지정할 수 있다.
- **범용 로컬 스크립트(`script`) 마일스톤 모드**:
  - `mode = "script"`, `script`(저장소 루트 기준 상대 경로, `..`·절대경로·셸 메타문자 차단), `script_args`(선택 인자 배열), `detached`(`true` 시 독립 프로세스 그룹으로 실행)를 `nerv.toml`과 스테이지 편집 UI(`방식` 드롭다운 바로 아래)에서 설정한다.
  - 선행 스테이지 완료로 해당 스테이지가 언블록되면(`StartReleaseTests` / `DeployReleaseStage` 이후) 중복 실행 없이 자동 실행되며, `NERV_RELEASE_ID`, `NERV_VERSION`, `NERV_STAGE_ID`, `NERV_CANDIDATE_SHA`, `NERV_ROLLBACK_REF`, `NERV_REPO_DIR`, `NERV_MILESTONE_ID`, `NERV_RECEIPT_PATH` 환경변수를 주입한다.
  - 동기(`detached: false`) 스크립트는 종료 코드(0=`passed`, 비0=`failed`)와 출력 로그를 영속 기록하고, 독립(`detached: true`) 스크립트(예: `scripts/nerv-self-deploy.sh`)는 부모 NERV 서버가 재시작돼도 끝까지 수행한 뒤 `NERV_RECEIPT_PATH` 영수증 파일로 결과를 반영한다.
- **후처리 자동 태그 및 GitHub Release (`release-tag.yml`)**: `post_release` 스테이지의 `release-tag-announce` 관문을 `ci_auto`(`workflow = "release-tag.yml"`, `trigger = "dispatch"`)로 연결하면 대상 커밋 SHA에 `v{version}` Git 태그를 멱등 생성·푸시하고 릴리즈 노트를 본문으로 GitHub Release를 자동 게시한다. 이후 새 릴리즈 작성(`/releases/new`) 시 `release_targets`와 UI가 직전 배포 태그(없으면 직전 배포 커밋 SHA)로 롤백 기준을 자동 채운다.
- 릴리즈 계획 수정(`PATCH /api/releases/{releaseID}`) 시 `reset_from_stage`와 `reset_reason`을 지정하면 선행 스테이지의 통과 이력과 체크리스트를 유지한 채 선택한 스테이지부터만 재검증할 수 있으며, `POST /api/releases/{releaseID}/tests` (`stage_id`, `workflow`, `milestone_id`, `force`)로 개별 워크플로나 `script` 관문만 강제 재실행할 수 있다.
- GitOps나 카나리 커넥터가 설정되지 않은 환경에서는 롤링/카나리/블루-그린 전략 선택 UI와 배지를 숨겨 배포 스크립트와의 혼선을 줄인다.
- 에이전트 독(`nerv_ui_guide` `fill`)은 `#proj-upstream-targets` 선행 스테이지 칩과 `#proj-milestones` JSON 동적 행 입력(`mode`: `ci_auto`|`script`|`manual`, `script`, `script_args`, `detached`, `workflow_inputs`, `publish_artifact`, `labels`, `checklist`, `attachments` 포함)을 모두 지원한다.

## 배포 실행 방식 (`sync` vs `record`)

배포 스테이지의 실행 방식을 `sync`로 설정하면 NERV가 테스트와 배포 승인 확인 후 지정한 GitOps 커넥터에 후보 커밋을 전달한다. Argo CD에서는 명시적인 앱 이름과 커넥터의 `allow_outbound_push = true`가 필요하다. 웹 서버는 해당 요청의 성공 상태, 동일 커밋의 동기화, 앱 건강 상태를 확인한 뒤 릴리즈를 완료한다. 진행 상태는 원장에 남으므로 재시작 후에도 같은 요청을 추적한다. 실패한 운영 배포는 새 승인을 받은 뒤 재시도한다. 배포를 시작하기 전에 복귀 커밋도 확정한다. 롤백할 때는 현재 앱이 해당 릴리즈의 후보 리비전에 있는지 먼저 확인하고, 복귀 커밋의 반영을 추적한다. 기존 스테이지는 `record` 방식으로 운영한다. CLI로 실행을 시작한 경우 웹 서버가 후속 관측을 담당하며, CLI에서 같은 명령을 다시 호출해도 진행 상태를 확인할 수 있다.

아래는 CASE-20의 기존 설계 기록이다. 아래에서 쓰는 '프로젝트'와 '프로젝트 프로필'은 현재 구현된 **배포 스테이지**로 읽는다. 설정 키와 API 예시는 구현 식별자를 사용한다. 현재 운영 절차는 [릴리즈 검증 가이드](RELEASE_TEST_MILESTONES.md#콘솔에서-배포-대상에-테스트-연결하기)를 따른다.

---

## 1. 배경 및 문제 정의

현재 NERV에서 릴리즈에 필요한 정보는 네 곳에 흩어져 있다.

| 기존 구성 요소 | 현재 위치 | 한계 |
|---|---|---|
| 저장소 목록 | `nerv.toml` `[repos.<id>]` | 로컬 Git 경로(`path`)만 보관하며 기준 브랜치·태그 규칙이 없음 |
| 외부 커넥터 | `nerv.toml` `[integrations.<name>]` | GitHub/GitLab, ArgoCD, Prometheus, Confluence가 개별 선언되어 릴리즈 시 문자열 매칭 휴리스틱에 의존 |
| 담당 에이전트 | `Seat.RepoID` / `Seat.Folder` | 릴리즈 초안 제안 시 `repo_id → seat_id`를 매번 역추적 |
| 릴리즈 계획 | `delivery.Release` | 릴리즈를 생성할 때마다 커넥터, 워크플로, GitOps 앱, 카나리 창, 롤백 기준, 테스트 마일스톤을 반복 입력 |

이 상태에서 CASE-18의 플랫폼·테스트 ID 기반 자동 마일스톤 검증까지 얹으면, 매 릴리즈마다 설정이 어긋나거나 대상 저장소에 전용 파일을 강제해야 하는 부담이 생긴다.

### 설계 목표
1. **단일 진실 원천(Project Profile)**: 저장소·CI·GitOps·카나리·문서 발행·기본 마일스톤 정책을 프로젝트 단위로 한 번만 등록해 재사용한다.
2. **하위 호환(Opt-in)**: 프로젝트를 등록하지 않거나 자동 검증을 켜지 않은 기존 릴리즈 흐름(수동 마일스톤 통과/면제)은 그대로 유지한다.
3. **릴리즈 불변 스냅샷**: 릴리즈 생성·후보 SHA 지정 시점의 프로젝트 정책을 원장에 불변 스냅샷으로 고정해, 이후 프로젝트 설정을 수정해도 과거·진행 중 릴리즈의 판정 근거가 변하지 않는다.
4. **시크릿 비보관 및 구역 격리**: 인증 토큰은 기존 `[integrations.*]`의 환경변수 참조(`auth_env`)만 재사용하며, `secure` 프로젝트 메타데이터는 `open` 열람자에게 노출하지 않는다.

---

## 2. 도메인 모델 (`Project`)

```mermaid
flowchart LR
  P["Project (project_id, zone)"]
  R["Repo ([repos.<id>])"]
  CI["CI Connector ([integrations.*])"]
  GO["GitOps / Canary / Docs ([integrations.*], [vaults.*])"]
  S["Default Planner Seat (Seat)"]
  M["Release & Milestone Policy"]
  REL["Release (Immutable Snapshot per candidate_sha)"]

  P --> R
  P --> CI
  P --> GO
  P --> S
  P --> M
  P -- "릴리즈 생성 시 기본값 주입 + 스냅샷 고정" --> REL
```

### 2.1 필드 정의

| 구분 | 필드 | 타입 | 설명 |
|---|---|---|---|
| 기본 | `project_id` | `string` | 안정 식별자 (영문 소문자·숫자·`-`, 예: `nerv`, `orders-api`) |
| 기본 | `name` | `string` | 화면 표시 이름 |
| 기본 | `zone` | `secure` \| `open` | 프로젝트 보안 구역 (기본값 `secure`) |
| 저장소 | `repo_id` | `string` | 기존 `[repos.<id>]` 참조 (1차는 1:1 매핑, 추후 다중 저장소 확장 가능) |
| 저장소 | `default_branch` | `string` | 릴리즈 기준 브랜치 (미지정 시 저장소 기본 브랜치 자동 감지; 선행 스테이지가 있는 하위 스테이지는 상위 프레이트 커밋을 상속하며 `nerv-freight-<sha[:12]>` 불변 태그로 고정하므로 편집 폼에서 숨김) |
| 저장소 | `version_scheme` | `semver` \| `calver` | 버전 제안 규칙 (기본값 `semver`) |
| 저장소 | `tag_pattern` | `string` | 릴리즈 태그 형식 (예: `v{version}`) |
| 연동 | `ci_connector` | `string` | CI 조회·아티팩트 수집·재실행에 사용할 커넥터 이름 (`github` / `gitlab`) |
| 연동 | `gitops_connector` | `string` | 기본 ArgoCD 커넥터 이름 (선택) |
| 연동 | `gitops_app` | `string` | 기본 ArgoCD 애플리케이션 이름 (선택) |
| 연동 | `canary_connector` | `string` | 기본 Prometheus 커넥터 이름 (선택) |
| 연동 | `canary_window` | `string` | 기본 카나리 관측 창 (예: `15m`) |
| 연동 | `doc_target` | `string` | 릴리즈 노트 기본 발행 대상 (`confluence:<name>` 또는 `vault:<name>`, 선택) |
| 연동 | `default_planner_seat` | `string` | 릴리즈 초안 제안·검증 조율 기본 담당 에이전트 좌석 ID (선택) |
| 배포 정책 | `default_environment` | `staging` \| `production` \| `post_release` | 기본 배포 환경 (기본값 `production`; `staging`은 관문 통과 시 자동 승격, `production`은 관리자 배포 승인 및 커밋 SHA 고정 필수, `post_release`는 선행 배포 완료 후 릴리즈 노트 생성 등 후처리 관문 통과 시 자동 완료) |
| 배포 정책 | `upstream_targets` | `[]string` | 선행 배포 스테이지 ID 목록 (순환 의존 금지, 선행 스테이지 완료 후 승격 배포) |
| 배포 정책 | `default_strategy` | `canary` \| `blue_green` \| `rolling` | 기본 배포 전략 (GitOps/카나리 커넥터 연결 시 노출) |
| 배포 정책 | `rollback_ref_policy` | `last_deployed_tag` \| `manual` | 기본 롤백 기준 자동 채움 규칙 |
| 마일스톤 | `milestone_source` | `manual` \| `project_config` \| `repo_file` \| `repo_file_with_fallback` | 마일스톤 검증 규칙 출처 (기본값 `manual`) |
| 마일스톤 | `repo_milestone_file` | `string` | 저장소 내 설정 파일 경로 (기본값 `.nerv/release-milestones.toml`) |
| 마일스톤 | `milestones` | `[]ProjectMilestoneSpec` | NERV에 직접 선언하는 기본 마일스톤 목록 (`publish_artifact` 지정 시 CI 완료 후 산출물 허브 `/hub`로 자동 Pull 수집) |

### 2.2 프로젝트 설정 예시 (`nerv.toml`)

```toml
[projects.nerv]
name = "NERV Operations Console"
zone = "secure"
repo_id = "nerv"
default_branch = "main"
version_scheme = "semver"
tag_pattern = "v{version}"
ci_connector = "github-nerv"
gitops_connector = "argocd-prod"
gitops_app = "nerv-console"
canary_connector = "prom-prod"
canary_window = "15m"
default_planner_seat = "nerv"
default_environment = "production"
default_strategy = "canary"
rollback_ref_policy = "last_deployed_tag"
milestone_source = "repo_file_with_fallback"
repo_milestone_file = ".nerv/release-milestones.toml"

[[projects.nerv.milestones]]
milestone_id = "unit_regression"
title = "단위 및 경합 회귀 테스트"
mode = "ci_auto"
workflow = ".github/workflows/ci.yml"
trigger = "observe"
report = "go-test-results.json"
platforms = { linux = "test-linux", macos = "test-macos" }

[[projects.nerv.milestones]]
milestone_id = "staging_e2e"
title = "스테이징 통합 시나리오 검증"
mode = "ci_auto"
workflow = ".github/workflows/release-e2e.yml"
trigger = "observe"
report = "e2e-results.json"
platforms = { linux = "e2e-linux", macos = "e2e-macos" }
```

- `milestone_source = "project_config"`를 선택하면 대상 저장소에 `.nerv/release-milestones.toml` 파일을 추가하지 않고도 NERV 프로젝트 관리 화면만으로 자동 릴리즈 마일스톤을 구성할 수 있다.
- `milestone_source = "repo_file_with_fallback"`를 선택하면 후보 커밋 SHA에 `.nerv/release-milestones.toml`이 있을 때는 PR 단위로 리뷰된 필수 테스트 ID 스냅샷을 우선 사용하고, 파일이 없는 저장소는 프로젝트 기본 `milestones`로 자동 폴백한다.

---

## 3. 릴리즈 자동화 흐름 연계

```mermaid
sequenceDiagram
  actor Admin as 관리자
  participant UI as Releases UI
  participant API as nerv-web BFF
  participant App as app.Service
  participant CI as CI Connector

  Admin->>UI: 릴리즈 생성 시 프로젝트 선택 + 후보 SHA 입력
  UI->>API: POST /api/releases (project_id, version, candidate_sha, ...)
  API->>App: ResolveProjectDefaults + PinMilestoneSnapshot(project, candidate_sha)
  App-->>API: 기본 커넥터/배포전략/마일스톤 불변 스냅샷 원장 기록
  API-->>UI: 201 Created (릴리즈 + 스냅샷 + 초기 마일스톤 상태)

  CI->>API: 정규화 CI 결과 보고서 수신 또는 주기적 조회
  API->>App: EvaluateMilestoneSnapshot(release_id, milestone_id, report)
  App-->>UI: SSE 갱신 (예: "1/2 통과 · macOS 결과 대기")
```

1. **릴리즈 계획 생성(`POST /api/releases`)**:
   - `project_id`가 전달되면 프로젝트의 `repo_id`, `ci_connector`, `gitops_connector`, `gitops_app`, `canary_connector`, `canary_window`, `default_environment`, `default_strategy`, `rollback_ref`를 기본값으로 자동 채운다(요청 본문에 명시된 필드가 있으면 해당 릴리즈에서만 오버라이드).
   - `test_schedule`이 비어 있으면 프로젝트의 `milestones` 또는 후보 커밋의 `repo_milestone_file`을 읽어 마일스톤 목록과 **불변 스냅샷**을 생성한다.
   - 프로젝트 없이 생성하는 기존 API 호출은 종전대로 동작한다.
2. **후보 SHA 교체(`PATCH /api/releases/{releaseID}`)**:
   - `candidate_sha`가 변경되면 새 후보 SHA 기준으로 마일스톤 스냅샷을 다시 고정하고, 이전 후보의 관측 결과는 이력으로 보존한다([RELEASE_TEST_MILESTONES.md](RELEASE_TEST_MILESTONES.md)).
3. **프로젝트 사전 진단(`POST /api/projects/{projectID}/validate`)**:
   - 릴리즈를 실제로 열기 전에 ① 저장소 경로 및 기본 브랜치 접근성, ② CI/GitOps/카나리 커넥터 연결 및 인증 환경변수 존재 여부, ③ `milestone_source` 설정 파일 구문 및 플랫폼 매핑 유효성을 한 번에 점검해 오류를 사전에 보여준다.

---

## 4. API 및 화면(UI) 계약

### 4.1 HTTP API

| 메서드·경로 | 권한 | 설명 |
|---|---|---|
| `GET /api/projects?zone=secure\|open` | 구역 열람자 이상 | 구역에 허용된 프로젝트 목록 + 연결 상태·최근 릴리즈 요약 반환 |
| `POST /api/projects` | `secure` 관리자 | 새 프로젝트 등록 (원자적 설정 저장 + SSE 브로드캐스트) |
| `PUT /api/projects/{projectID}` | `secure` 관리자 | 프로젝트 설정 갱신 (기존 릴리즈 스냅샷에는 영향 없음) |
| `DELETE /api/projects/{projectID}` | `secure` 관리자 | 프로젝트 삭제 (진행 중인 미종결 릴리즈가 참조 중이면 `409 Conflict` 차단) |
| `POST /api/projects/{projectID}/validate` | `secure` 관리자 | 저장소·커넥터·마일스톤 규칙 사전 진단 결과 반환 |

### 4.2 화면(UI) 구성 초안

- **프로젝트 목록 카드**: 프로젝트명, 연결 저장소(`repo_id`), 기본 브랜치, 연결된 CI/GitOps/카나리 커넥터 배지, 마일스톤 모드(`수동` / `CI 자동 검증`), 최근 릴리즈 버전·상태 표시.
- **프로젝트 등록·편집 폼**:
  - 기본 정보(ID, 이름, 구역, 저장소 드롭다운, 기본 브랜치, 태그 패턴)
  - 연동 바인딩(등록된 `[integrations.*]` 중 CI/GitOps/카나리/문서 커넥터 드롭다운 선택, 기본 플래너 좌석 선택)
  - 마일스톤 정책(`manual` / `project_config` / `repo_file_with_fallback` 선택 + 마일스톤 행 편집기)
  - **연결 사전 진단** 버튼(저장소·커넥터·설정 파일 유효성 즉시 확인)
- **릴리즈 생성 폼 개선**:
  - 최상단에 **프로젝트 선택** 드롭다운 추가 → 선택 즉시 대상 저장소·커넥터·배포 전략·롤백 기준·마일스톤 미리보기가 자동 채워져 수동 입력 항목을 최소화.

---

## 5. 단계적 구현 로드맵

1. **1단계 — 프로젝트 관리 기반**:
   - `internal/adapter/config`: `[projects.<id>]` TOML 파싱·직렬화·유효성 검증
   - `internal/app`: 프로젝트 CRUD, 사전 진단(`ValidateProject`), 릴리즈 생성 시 프로젝트 기본값 주입
   - `internal/adapter/web`: `/api/projects` CRUD·진단 엔드포인트 및 구역 격리 테스트
   - `clients/web/ui`: 프로젝트 관리 UI + 릴리즈 생성 폼의 프로젝트 선택 자동 바인딩
2. **2단계 — CASE-18 마일스톤 스냅샷 및 자동 판정 엔진**:
   - 후보 SHA별 불변 마일스톤 스냅샷 고정 및 원장 이벤트 기록
   - 정규화 CI 결과 JSON 수신 API + 플랫폼·테스트 ID 대조 판정기(누락/`skipped`/구 시도 차단)
   - 릴리즈 칸반 카드에 플랫폼별 통과 현황(`1/2 통과 · macOS 결과 대기`) 및 근거 표시
3. **3단계 — CI 어댑터 수집 및 플랫폼 재실행**:
   - GitHub/GitLab 커넥터의 플랫폼별 잡 조회·아티팩트 수집 및 실패 플랫폼 단위 재실행 API/UI 연동

---

## 6. 관리자 결정 필요 항목

실제 구현(PR 작성) 전에 아래 네 가지 설계 결정을 확정해야 합니다.

1. **프로젝트 설정 저장 위치**
   - **(권장) A안**: 기존 `[repos]`/`[integrations]`와 동일하게 `nerv.toml`의 `[projects.<id>]`에 저장하고 웹 콘솔에서 원자적 편집·핫리로드
   - **B안**: `nerv.toml`과 분리해 상태 디렉터리(`state/projects.json` 또는 원장 이벤트)에 저장
2. **프로젝트 관리 화면(UI) 위치**
   - **(권장) A안**: `릴리즈` 화면 내 상단 탭/패널(`릴리즈 보드` / `프로젝트 관리`)에 배치해 릴리즈 생성과 한 흐름으로 연결
   - **B안**: `설정 및 진단` 화면에 배치해 기존 저장소/커넥터 설정과 함께 관리
   - **C안**: 좌측 내비게이션에 독립 `프로젝트` 메뉴 신설
3. **마일스톤 자동 검증 규칙 출처 기본 전략**
   - **(권장) A안**: `repo_file_with_fallback` 지원 — 저장소에 `.nerv/release-milestones.toml`이 있으면 커밋 시점 스냅샷을 우선 사용하고, 없으면 NERV 프로젝트 화면에 등록한 마일스톤 설정을 사용 (저장소 수정 없이도 자동 릴리즈 가능)
   - **B안**: NERV 프로젝트 관리 화면/설정(`project_config`)에서만 관리 (대상 저장소에 파일 추가 불필요)
   - **C안**: 저장소 내 `.nerv/release-milestones.toml`(`repo_file`)만 허용
4. **프로젝트와 저장소 관계 (1차 구현)**
   - **(권장) A안**: 1 프로젝트 = 1 저장소(`repo_id`)로 단순하게 시작하고 추후 다중 저장소로 확장
   - **B안**: 처음부터 1 프로젝트 = N 저장소(Polyrepo 번들 릴리즈) 지원
