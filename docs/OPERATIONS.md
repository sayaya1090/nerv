# NERV — 런타임·CLI 운영 및 검증 가이드

[↑ 프로젝트 README](../README.md) · [← 아키텍처 명세](ARCHITECTURE.md) · [← 핵심 유스케이스](USECASES.md) · [데이터·산출물·직군 계약 →](CONTRACTS.md) · [웹 콘솔 설계 →](WEB_UI.md)

> **실행 가능한 운영 기준서 (v0.1).** 본 문서는 `nerv` 단일 정적 바이너리의 디렉터리 구조, 설정 파일(`nerv.toml`), CLI 서브커맨드 규격, 격리 워크트리(`Cell`) 롤백 절차, 내장 검증 러너 및 신호 처리 동작을 설명합니다.

---

## 1. 빌드 및 테스트 검증 명령어

외부 런타임 의존성 없이 Go 표준 도구체인(`Go 1.26+`)과 `git`만으로 빌드·검증합니다.

```bash
# 전체 정적 분석 + 레이스 디텍터 통합 테스트 (아키텍처 계층·어휘·문서 링크 검사 포함)
make vet && make test-race

# 정적 단일 바이너리 빌드 (./nerv 생성)
make build
```

자동화 아키텍처 가드([arch_test.go](../internal/arch/arch_test.go))가 매 `go test` 실행 시 다음 세 가지를 강제합니다:
1. `TestHexagonalLayering`: `internal/core`·`internal/port`의 외부 패키지 임포트 금지 및 `internal/app`의 `internal/adapter` 직접 참조 금지.
2. `TestContractsEventVocabularyParity`: [CONTRACTS.md](CONTRACTS.md) §1.1·§1.2 이벤트 표와 `internal/core/ledger/event.go` 상수의 1:1 완전 일치.
3. `TestDocumentationLinksAndUseCaseTestRefs`: 저장소 내 모든 마크다운 상대 링크 유효성 및 [USECASES.md](USECASES.md)가 인용한 `Test*` 함수의 실제 존재 여부 확인.

---

## 2. 런타임 상태 디렉터리 및 설정 파일 (`nerv.toml`)

### 2.1 물리 파일 레이아웃 (`NERV_DATA_DIR`, 기본값 `.nerv/state`)

```text
<workspace>/
├── nerv.toml                                 # 운영자 인가 엔드포인트 프로필 설정 (0600 권한)
└── .nerv/
    ├── state/                                # NERV_DATA_DIR 환경변수로 재지정 가능
    │   ├── ledger/
    │   │   ├── secure/global.jsonl           # secure Seat · 산출물 · 반출 영수증 · 열람 감사
    │   │   └── open/global.jsonl             # open Seat · 외부 산출물 · 반출 승인된 .public 본
    │   ├── dossiers/
    │   │   ├── secure/<seatId>.json          # secure Seat 직무 보관함 스냅샷
    │   │   └── open/<seatId>.json            # open Seat 직무 보관함 스냅샷
    │   └── cases/
    │       └── <caseId>/events.jsonl         # 개별 케이스 생명주기·결정·관문 영수증 원장
    └── cells/                                # 일회용 격리 실행 디렉터리 (실행 후 자동 정리)
        ├── open/<cellId>/                    # 저장소 미마운트 빈 스크래치 폴더
        └── secure/{work,verify,integration}/ # 분리된 git worktree 디렉터리
```

### 2.2 `nerv.toml` 배포 보안 등급(`deployment_tier`) 및 엔드포인트 프로필 규격

최상위 `deployment_tier`(`"airgapped"` | `"vpc-private"` | `"hybrid-zones"`)는 단순 설명이 아니라 기동 시점과 `nerv doctor`가 강제하는 운영 등급입니다. `secure` 구역 Seat는 반드시 `zone = "secure"`이면서 `approved_for_secure = true`인 프로필에만 바인딩됩니다.

```toml
# 배포 보안 등급: "airgapped" | "vpc-private" | "hybrid-zones"
# - airgapped 선언 시 open 엔드포인트·allowed_domains·샌드박스 비활성화가 있으면 기동을 즉시 거부합니다.
deployment_tier = "hybrid-zones"

[endpoints.local-ollama]
zone = "secure"
base_url = "http://127.0.0.1:11434/v1"
fallback_model = "qwen2.5-coder:32b"
approved_for_secure = true

[endpoints.vpc-vertex]
zone = "secure"
base_url = "https://asia-northeast3-aiplatform.googleapis.com"
auth_env = "NERV_VPC_VERTEX_TOKEN"
fallback_model = "gemini-2.5-flash"
approved_for_secure = true

[endpoints.public-cloud]
zone = "open"
base_url = "https://generativelanguage.googleapis.com"
allowed_domains = ["generativelanguage.googleapis.com", "docs.vendor.example"]
approved_for_secure = false

# 선택: 외부 이슈·PR 트래커 얇은 동기화 어댑터 (폐쇄망 airgapped 등급에서는 선언 시 즉시 차단)
[integrations.github]
provider = "github"
repo = "acme/orders-service"
zone = "open"                                 # 외부 공개 저장소 기본값 (자동 오염 태깅)
sync_mode = "envelope_only"                   # 오염·승인·관문 영수증은 NERV 원장이 소유
auth_env = "GITHUB_TOKEN"                     # 시크릿 원문 기재 금지 — 환경변수 이름만 참조
webhook_secret_env = "GITHUB_WEBHOOK_SECRET"  # POST /webhooks/github HMAC-SHA256 서명 검증용

# 다중 저장소(Polyrepo) MSA 환경일 때 서비스별 Git 루트 등록 (선택)
[repos.orders]
path = "../orders-service"

[repos.payments]
path = "../payments-service"
```

---

## 3. `nerv` CLI 명령어 레퍼런스

모든 명령어는 결정론적 종료 코드를 반환합니다: `0`(성공), `1`(검증 실패·보안 차단·런타임 오류), `2`(CLI 플래그/인자 오류).

| 명령어 | 예시 | 동작 요약 |
|---|---|---|
| `nerv init` | `./nerv init` | `.nerv/state` 구역 분리 원장 디렉터리(`0700`)와 기본 `nerv.toml`(`0600`)을 초기화합니다. |
| `nerv doctor` | `./nerv doctor` | 설치된 4대 하네스(`magi`, `agy`, `claude`, `codex`), OS 커널 샌드박스(`sandbox-exec`/`bwrap`), 이그레스 역프록시, `nerv.toml`의 선언된 `deployment_tier`(`airgapped` / `vpc-private` / `hybrid-zones`) 충족 여부를 실측 판정합니다 (미충족 시 종료 코드 `1`). |
| `nerv agents` | `./nerv agents` / `./nerv agents report -delegate codex -state quota_exhausted -remaining 0 -reset 15:00` | 에이전트별 실시간 가용 상태(`healthy`, `degraded`, `quota_exhausted`, `auth_expired` 등), 잔여 쿼터(`%`), 리셋 예정 시각을 조회·갱신합니다. |
| `nerv seat switch` | `./nerv seat switch -id billing-api [-model gpt-5-mini] [-endpoint vpc-vertex] [-delegate magi]` | 쿼터 소진·프로바이더 장애 시 담당 `Seat`의 `Role Dossier`를 유지한 채 모델(`--model`/`-model`), 엔드포인트(`nerv.toml`), 실행 하네스 3축 중 원하는 축을 즉시 교체합니다. |
| `nerv archetypes` | `./nerv archetypes` | 내장 9대 표준 직군 프리셋의 기본 구역, 플레이북 ID, 허용 도구(`tool_presets`), 허브 네임스페이스를 출력합니다. |
| `nerv seat add` | `./nerv seat add -id billing-api -archetype backend-dev -delegate codex -ns "services/billing/**"` | N:1 명명 규칙·구역·네임스페이스 경계를 검증한 뒤 해당 구역 전역 원장에 `seat.provisioned`를 기록하고 초급 `RoleDossier`를 생성합니다. |
| `nerv seats` | `./nerv seats -zone open` | 지정한 열람 구역(`secure` 또는 `open`)에서 볼 수 있는 활성 `Seat` 목록을 조회합니다(`open` 지정 시 `secure` Seat는 물리적으로 읽지 않음). |
| `nerv case` | `./nerv case new ...` / `investigate -id CASE-18 -seat billing-api -question "..."` / `run -id CASE-18` | 새 케이스 생성, 읽기 전용 격리 셀 원인 조사(`RoleDossier` 자동 회상 및 증거 등록), 비준된 `Pact`의 격리 셀 실행·이종 검증·통합 병합을 수행합니다. |
| `nerv pact` | `./nerv pact check -file pact.json` / `submit -file pact.json` / `ratify -file pact.json [-decision dec_...]` | `Pact` 오프라인 정합성 검증, Loop 2 결정 수신함 비준 상정(`pact.drafted`), Loop 1 자동 비준 또는 승인된 결정 기반 비준(`pact.ratified`)을 수행합니다. |
| `nerv declass` | `./nerv declass -case CASE-18 -id dec_20261128_002 -src specs/team@v1 -summary "..."` | 공개 요약본을 결정론적 스캐너로 먼저 검사합니다. 시크릿·내부 호스트·절대경로·5줄 초과 코드가 발견되면 즉시 종료 코드 `1`로 거절하고 `artifact.declass_rejected`를 남기며, 통과 시 결정 수신함에 상정합니다. |
| `nerv decide` | `./nerv decide inspect 1` → `./nerv decide 1 1 <스냅샷토큰> [evtok_...]` | `nerv status` 스냅샷 토큰으로 큐 변동(TOCTOU)을 방어하며, 고위험(`risk_tier=high`) 승인 시에는 `nerv decide inspect`가 발급한 일회용 열람 토큰(`evtok_*`)을 필수로 검증·소진합니다. |
| `nerv feedback` | `./nerv feedback add -id fb_01 -channel customer_portal -summary "..." -issue ISS-42` | 외부 고객(`open` 오염 격리) 및 내부 QA/관측(`secure`) 피드백을 수렴·조회합니다. |
| `nerv issue` | `./nerv issue new -id ISS-42 -title "..." -severity high -case CASE-11 -release REL-01` | 피드백이 연결된 이슈를 등록하고 해결 케이스·목표 릴리즈를 추적합니다. |
| `nerv release` | `./nerv release plan ...` / `test ...` / `request-deploy ...` / `deploy -id REL-01` / `rollback -id REL-01` / `render ...` | 릴리즈·테스트 일정·배포 승인 상정·원자적 CAS 운영 배포(`release.deployed`)·긴급 롤백(`release.rolled_back`)을 수행하고 실물 마크다운 성적표(`deliverable.md`)를 허브에 발행합니다. |
| `nerv sync` | `./nerv sync list` / `./nerv sync pull -connector github` / `./nerv sync push -connector github -case CASE-18` | GitHub Issues·PR, Jira, Linear 및 서명된 웹훅 외부 시스템과 얇은 통제 봉투(`external_ref`, `external_pr_refs[]`)를 동기화합니다(`secure → open` 역류 차단 및 `open` 유입 자동 오염 태깅 적용). |
| `nerv hub` | `./nerv hub -zone open` / `./nerv hub publish -uri specs/ref -title "..." -content "..." -bootstrap` | 공유 산출물 허브를 조회하거나 운영자 참조 문서를 게시합니다(기본 `canonical=false`; 정본 부트스트랩은 `-bootstrap` 명시 시 `receipt_id="operator_bootstrap"`으로 교차 검증 영수증과 분리 기록). |
| `nerv status` | `./nerv status` | 미결 결정 수신함(`#1`, `#2` 번호 부여), 활성 케이스 언덕 현황, 예정된 릴리즈·테스트 관문(`K/N`)을 한 화면에 출력합니다. |

---

## 4. 프로세스 격리, 내장 검증 러너 및 즉시 롤백 절차

### 4.1 기본 활성화 OS 샌드박스 · 로컬 역프록시 이그레스 격리 · 프로세스 그룹 중단
- **커널 수준 기본 샌드박스 (`DisableOSSandbox == false`)**: `CLIDelegate`([cli.go](../internal/adapter/delegate/cli.go), [sandbox.go](../internal/adapter/delegate/sandbox.go))는 macOS `sandbox-exec` 또는 Linux `bwrap`을 기본 강제합니다. 호스트 민감 경로(`~/.ssh`, `~/.aws`, `~/.gnupg`, `~/.kube`, `~/.config/gcloud`)와 교차 구역 디렉터리(`DeniedReadPaths`) 읽기를 커널에서 차단하고, 실행마다 격리된 일회용 `HOME`을 생성합니다. `secure` 구역에서 원격 사내 VPC 엔드포인트를 호출할 때는 코디네이터가 기동한 루프백 역프록시(`127.0.0.1:<port>`)만 허용해 인가된 `base_url` 외 외부 통신을 원천 봉쇄합니다.
- **고아 서브셸 방지 (`Setpgid: true`)**: 모든 하네스 프로세스를 독립 프로세스 그룹으로 띄우며, 타임아웃·예산 초과·관리자 중단 시 단일 PID가 아니라 프로세스 그룹 전체(`-pgid`)에 `SIGTERM`을 보내고 유예 시간(기본 `5초`) 내 종료하지 않으면 `-pgid` 전체에 `SIGKILL`을 전송합니다.
- **읽기 전용 무결성 해시 (`TreeHash`) 및 에이전트 설정·훅 쓰기 차단**: `Consult` 및 `Verify` 호출 전후 작업 디렉터리 전체의 결정론적 SHA-256 해시를 대조해 1바이트라도 바뀌면 즉시 폐기합니다. 또한 쓰기가 허용되는 작업 `Cell`(`Execute`)에서도 하네스 설정·확장·훅 경로(`.claude/`, `.codex/`, `.gemini/`, `.agents/`, `.vscode/`, `AGENTS.md`, `CLAUDE.md`, `.git/hooks/`, `nerv.toml`, `.nerv/`)는 읽기 전용으로 고정하며, Gate 사전 diff 검사에서 변경이 감지되면 검증기를 띄우기 전에 `ErrProtectedPathTampered`로 차단합니다.

### 4.2 내장 검증 러너(`nerv-check-*`) 판정 기준
외부 바이너리 없이 코디네이터 프로세스 내부에서 즉시 실행되는 3종 정본 검사기입니다([executor.go](../internal/adapter/runner/executor.go)):
- **`nerv-check-strict-extract`**: JSON 루트가 객체/배열인지 확인하고 모든 하위 값을 재귀 순회합니다. 숫자·불리언·`null` 외의 문자열 값은 공백·개행이 없는 64자 이내 식별자/열거형 토큰(`^[A-Za-z0-9_./:@-]{1,64}$`)만 허용합니다. 자연어 문장이나 프롬프트 인젝션 문자열이 하나라도 섞여 있으면 즉시 실패합니다.
- **`nerv-check-json-schema`**: 유효한 비공백 JSON 객체 여부와 지정된 스키마 파일의 `required` 최상위 속성 존재 여부를 검증합니다.
- **`nerv-check-citations`**: 산출물 내 `citations[]` 또는 `claims[]` 배열이 비어 있지 않으며, 모든 항목이 `https://` 공개 출처 URL 또는 `도메인/이름@vN` 형식의 공유 허브 산출물 주소를 인용하는지 검사합니다.

### 4.3 통합 병합 커밋 즉시 롤백 (`instant_git_revert`)
`Integration Cell`은 각 태스크 커밋을 `--no-ff`(Non-Fast-Forward) 머지 커밋으로 합친 뒤 전체 테스트 재통과 시에만 대상 브랜치 포인터를 전진시킵니다. 배포 후 이상 징후가 관측되면 케이스 종료 이벤트(`case.closed`)에 기록된 `merge_commit_sha` 하나로 즉시 되돌릴 수 있습니다:

```bash
# case.closed 이벤트에 기록된 통합 머지 커밋 SHA 확인 후 원자적 되돌리기
git revert -m 1 <merge_commit_sha>
```

### 웹 세션과 실행 후 복구

- `<state>/web-session.token`은 코디네이터 전용 자격 증명 디렉터리의 파일을 가리킵니다. 서버는 리스너를 확보한 뒤 토큰을 게시합니다.
- Linux에서 `open` 샌드박스는 `rootlesskit`, `slirp4netns`, `bwrap`과 비특권 사용자 네임스페이스를 사용합니다. 호스트 루프백 전달은 차단하며, 명시적으로 설정한 로컬 모델 엔드포인트는 인증 프록시를 통해 연결합니다.
- 콘솔은 `/api/stream` WebSocket으로 전역·케이스 원장 이벤트를 받아 현재 화면을 갱신합니다([WEB_UI.md](WEB_UI.md) §3.3). CLI·실행 엔진이 원장을 바꿔도 폴링 주기(기본 1초) 안에 새로고침 없이 반영됩니다. 재연결 시 놓친 이벤트는 `resume`으로 다시 받고, 재전송 한도를 넘으면 화면을 다시 조회합니다.
- 실행 요약의 `learning_error`는 종료된 케이스의 직무 학습 저장 오류입니다. 원인을 해소한 뒤 `nerv case retry-learning CASE-ID`를 실행하면 완료된 좌석의 집계와 영수증을 재사용합니다.
- 5건 누적 전에도 유휴 시간에 직무 기억을 즉시 공고화하려면 `nerv seat dream -id <seat_id>`(또는 전체 `-all`, 웹 `POST /api/seats/{seatID}/dream`)를 실행하며, 상위 정본 갱신으로 발생한 `stale` 산출물 일괄 점검은 `nerv hub triage-stale [-open-cases]`로 수행합니다.
- 토큰·재시도 낭비·첫 시도 관문 통과율 및 고무도장 승인 품질(`RubberStampWarning`)은 `nerv usage [-zone secure|open] [-json]` 또는 `GET /api/telemetry/usage`로 조회하며, 외부 커넥터는 `github`, `gitlab`(MR `!N` 포함), `jira`, `linear`, `sentry`, `alertmanager`, `slack`, `webhook` 8종 프로바이더를 지원합니다.
