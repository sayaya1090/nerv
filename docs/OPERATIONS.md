# NERV — 런타임/CLI 운영 및 검증 가이드

[↑ 프로젝트 README](../README.md) | [← 아키텍처 명세](ARCHITECTURE.md) | [← 사용자 시나리오](SCENARIOS.md) | [← 핵심 유스케이스](USECASES.md) | [데이터/산출물/직군 계약 →](CONTRACTS.md) | [웹 콘솔 설계 →](WEB_UI.md)

> **실행 가능한 운영 기준서.** 본 문서는 `nerv` CLI와 `cmd/nerv-web` 로컬 웹 콘솔 BFF의 디렉터리 구조, 설정 파일(`nerv.toml`), CLI 서브커맨드 규격, 격리 워크트리(`Cell`) 롤백 절차, 외부 커넥터 동기화 및 내장 검증 러너 동작을 설명합니다.

---

## 1. 빌드 및 테스트 검증 명령어

백엔드는 외부 런타임 의존성 없이 Go 표준 도구체인(`Go 1.26+`)과 `git`으로 빌드/검증하며, 웹 콘솔은 `Java 21` + Gradle 래퍼로 컴파일합니다.

```bash
# 전체 정적 분석 + 레이스 디텍터 통합 테스트 (아키텍처 계층/어휘/문서 링크/진입점 레지스트리 검사 포함)
make vet && make test-race

# 정적 CLI 바이너리(./nerv), 웹 BFF(./nerv-web) 및 GWT 멀티모듈 웹 콘솔(clients/web/ui/build/console) 빌드
make build && make console-build

# 웹 콘솔 정적 자산을 go:embed로 단일 바이너리(nerv-web)에 내장해 ~/.local/bin/{nerv,nerv-web}에 설치
make install

# Playwright E2E 브라우저 회귀 검증 (라이브 WebSocket/다크/라이트 테마/구역 격리/스티어링/외부 링크 검사)
node clients/web/ui/test/console.cjs
node clients/web/ui/demo/demo-smoke.cjs
```

자동화 아키텍처 가드([arch_test.go](../internal/arch/arch_test.go))가 매 `go test` 실행 시 다음 세 가지를 강제합니다:
1. `TestHexagonalLayering`: `internal/core`, `internal/port`의 외부 패키지 임포트 금지 및 `internal/app`의 `internal/adapter` 직접 참조 금지.
2. `TestContractsEventVocabularyParity`: [CONTRACTS.md](CONTRACTS.md) §1.1, §1.2 이벤트 표와 `internal/core/ledger/event.go` 상수의 1:1 완전 일치.
3. `TestDocumentationLinksAndUseCaseTestRefs`: 저장소 내 모든 마크다운 상대 링크 유효성 및 [USECASES.md](USECASES.md)가 인용한 `Test*` 함수의 실제 존재 여부 확인.

---

## 2. 런타임 상태 디렉터리 및 설정 파일 (`nerv.toml`)

### 2.1 물리 파일 레이아웃 (`NERV_DATA_DIR`, 기본값 `.nerv/state`)

```text
<workspace>/
├── nerv.toml                                 # 운영자 인가 엔드포인트, 배포 등급, 커넥터 설정 (0600 권한)
└── .nerv/
    ├── state/                                # NERV_DATA_DIR 환경변수로 재지정 가능 (0700)
    │   ├── deployment-tier.json              # 기동 시 고정된 배포 보안 등급 (설정 누락/하향 전환 방지)
    │   ├── evidence-tokens.json              # 고위험 결정 승인용 일회용 근거 열람 토큰 저장소 (flock 보호)
    │   ├── webhook-deliveries.json           # 서명된 외부 웹훅 리플레이 차단 영속 원장 (flock 보호)
    │   ├── ledger/
    │   │   ├── secure/global.jsonl           # secure Seat, 산출물, 반출 영수증, 열람 감사 (.lock/.idx.json 동반)
    │   │   ├── secure/cross-zone-issue-cases.json # open 이슈 -> secure 케이스 연결 매핑 (open 원장/문서 비노출)
    │   │   └── open/global.jsonl             # open Seat, 외부 산출물, 반출 승인된 .public 본 (.lock/.idx.json 동반)
    │   ├── hub/
    │   │   ├── secure/<uri>/v<N>/            # secure 정본 산출물 실물 파일 (deliverable.md / output.json)
    │   │   └── open/<uri>/v<N>/              # open 산출물 및 반출 승인된 .public 파생본 실물 파일
    │   ├── dossiers/
    │   │   ├── secure/<seatId>.json          # secure Seat 직무 보관함 스냅샷
    │   │   └── open/<seatId>.json            # open Seat 직무 보관함 스냅샷
    │   ├── active-runs/
    │   │   └── <runHash>.json                # CLI/웹 프로세스 간 실시간 활성 실행 공유 및 중단(.cancel) 제어
    │   ├── case-steering/
    │   │   └── <zone>/<caseId>.jsonl         # 결정 전 실시간 방향 교정, 중단 후 재설정, 일시중단 이력
    │   ├── case-outputs/
    │   │   └── <zone>/<caseId>.jsonl         # 개입 판단용 케이스별 전달 요청 및 최근 에이전트 수행/중단 출력 이력
    │   ├── seat-inquiries/
    │   │   └── <zone>/<seatId>/<sessionId>.jsonl # 담당 에이전트별 멀티세션 질의응답 스레드 기록
    │   └── cases/
    │       └── <caseId>/events.jsonl         # 개별 케이스 생명주기/결정/관문 영수증 원장 (.lock/.idx.json 동반)
    └── cells/                                # 일회용 격리 실행 디렉터리 (실행 후 자동 정리)
        ├── open/<cellId>/                    # 저장소 외부 런타임 경로로 자동 격리되는 빈 스크래치 폴더
        └── secure/{work,verify,integration}/ # 분리된 git worktree 디렉터리
```

### 2.2 `nerv.toml` 배포 보안 등급(`deployment_tier`) 및 엔드포인트 프로필 규격

`nerv templates`(또는 `nerv archetypes`)와 콘솔의 담당 에이전트 등록 화면에서 실행 경계(`code-readwrite`, `code-readonly`, `external-research`)와 필수 능력(`vision_input`, `external_publish`, `image_gen`) 조합별 실행 후보를 확인합니다. 각 엔드포인트의 `harnesses`에는 해당 프로토콜을 지원하도록 구성한 하네스를 지정합니다. 하나의 엔드포인트 뒤에 여러 모델을 둘 때는 `[endpoints.<이름>.models."<모델ID>"]` 하위 섹션으로 모델 목록과 각 모델의 `modalities`(`text`, `multimodal`, `image_gen`) 및 `capabilities`를 선언하고, 기본 선택 모델은 `fallback_model`에 지정합니다.

NERV는 모델별 선언, 실제 설치된 하네스, 어댑터의 입출력 전달 지원(`codex --image`, `opencode --file`), 보안 구역을 함께 검사합니다. 기본 상담 모드의 `nerv-web`에서도 설치된 하네스가 조건을 만족하면 내부 수정(`code-readwrite`) 좌석을 등록할 수 있으며, 웹 프로세스 자체의 상담 전용 실행 제한은 그대로 유지됩니다. 등록 화면의 행동 지침 또는 CLI의 `-instructions`, `-require` 플래그로 담당자의 작업 기준과 필수 능력을 지정합니다.

최상위 `deployment_tier`(`"airgapped"` | `"vpc-private"` | `"hybrid-zones"`)는 단순 설명이 아니라 기동 시점과 `nerv doctor`가 강제하는 운영 등급입니다. 최초 기동 시 `<state>/deployment-tier.json`에 기록되며, 이후 `nerv.toml`이 사라지거나 더 낮은 보안 등급으로 바뀌면 기동을 즉시 거부합니다. `secure` 구역 Seat는 반드시 `zone = "secure"`이면서 `approved_for_secure = true`인 프로필에만 바인딩됩니다.

```toml
# 배포 보안 등급: "airgapped" | "vpc-private" | "hybrid-zones"
# - airgapped 선언 시 open 엔드포인트/open 자산/외부 커넥터/allowed_domains/샌드박스 비활성화가 있으면 기동을 즉시 거부합니다.
deployment_tier = "hybrid-zones"

[endpoints.local-ollama]
zone = "secure"
base_url = "http://127.0.0.1:11434/v1"
fallback_model = "qwen2.5-coder:32b"
harnesses = ["codex", "magi"]
model_modalities = ["text"]
approved_for_secure = true

[endpoints.vpc-vertex]
zone = "secure"
base_url = "https://asia-northeast3-aiplatform.googleapis.com"
auth_env = "NERV_VPC_VERTEX_TOKEN"
fallback_model = "gemini-2.5-pro"
harnesses = ["codex", "opencode", "agy"]
approved_for_secure = true

[endpoints.vpc-vertex.models."gemini-2.5-pro"]
modalities = ["text", "multimodal"]

[endpoints.vpc-vertex.models."qwen3-coder:30b"]
modalities = ["text"]

[endpoints.public-cloud]
zone = "open"
base_url = "https://generativelanguage.googleapis.com"
harnesses = ["agy"]
model_modalities = ["text"]
allowed_domains = ["generativelanguage.googleapis.com", "docs.vendor.example"]
approved_for_secure = false

# 선택: 외부 이슈/PR/CI/GitOps/카나리/런북 커넥터 (폐쇄망 airgapped에서는 전면 금지, vpc-private에서는 사내 내부 URL만 허용)
[integrations.github]
provider = "github"                           # github | gitlab | argocd | prometheus | confluence | jira | linear | sentry | alertmanager | slack | webhook
repo = "acme/orders-service"
zone = "open"                                 # 인바운드 외부 텍스트는 open/secure 무관하게 항상 external_sourced=true 오염 격리
sync_mode = "envelope_only"                   # 오염, 승인, 관문 영수증은 NERV 원장이 소유
required_workflows = ["ci.yml", "e2e.yml"]    # 후보 SHA 기준 필수 GitHub Actions / GitLab CI 워크플로 이름
allow_outbound_push = false                   # secure 커넥터가 퍼블릭 호스트로 상태를 내보내려면 hybrid-zones에서 명시적 true 필요
auto_pr = false                               # true 시 케이스 검증 통과 후 NERV가 원격 브랜치 푸시 및 PR/MR 자동 생성 후 임시 nerv/work/* 브랜치 정리
auth_env = "GITHUB_TOKEN"                     # 시크릿 원문 기재 금지 — 환경변수 이름만 참조 (nerv_github_* MCP 도구도 이 토큰과 워크스페이스 경계 준수)
webhook_secret_env = "GITHUB_WEBHOOK_SECRET"  # POST /webhooks/github HMAC-SHA256 서명 검증용

# 선택: 읽기 전용 Argo CD GitOps 배포 정합성 관측
[integrations.argocd]
provider = "argocd"
api_base_url = "https://argocd.internal.example"
app = "orders-prod"
zone = "secure"
auth_env = "ARGOCD_TOKEN"

# 선택: 읽기 전용 Prometheus 카나리 실측 점검 (운영자 허용 목록 PromQL 전용 — LLM 동적 쿼리 금지)
[integrations.prometheus]
provider = "prometheus"
api_base_url = "http://prometheus.internal.example:9090"
zone = "secure"
canary_window = "15m"

[integrations.prometheus.metrics.error_rate]
query = "sum(rate(http_requests_total{job='orders',status=~'5..'}[5m])) / sum(rate(http_requests_total{job='orders'}[5m])) * 100"
threshold = 1.0
direction = "max"
unit = "%"

# 선택: 주기적 배경 작업 스케줄러 (nerv-web 기동 시 지터 및 지수 백오프 적용)
[scheduler]
enabled = true
sync_interval = "5m"
# 업무 기록 정리는 관리자 요청 시 실행한다. 이전 dream_interval 값은 예약 실행에 사용하지 않는다.
stale_interval = "15m"
open_stale_cases = false
auto_propose_cases = true

# 선택: 옵시디언 호환 로컬 마크다운 Vault (폐쇄망 airgapped에서도 secure Vault 사용 가능)
[vaults.team-notes]
path = "../team-vault"
zone = "secure"

# 다중 저장소(Polyrepo) MSA 환경일 때 서비스별 Git 루트 등록 (선택)
[repos.orders]
path = "../orders-service"

[repos.payments]
path = "../payments-service"
```

---

## 3. `nerv` CLI 명령어 레퍼런스

모든 명령어는 결정론적 종료 코드를 반환합니다: `0`(성공), `1`(검증 실패/보안 차단/런타임 오류), `2`(CLI 플래그/인자 오류).

| 명령어 | 예시 | 동작 요약 |
|---|---|---|
| `nerv init` | `./nerv init` | `.nerv/state` 구역 분리 원장 디렉터리(`0700`)와 기본 `nerv.toml`(`0600`)을 초기화합니다. |
| `nerv doctor` | `./nerv doctor` | 설치된 5대 하네스(`magi`, `agy`, `claude`, `codex`, `opencode`), OS 커널 샌드박스(`sandbox-exec`/`bwrap`), 이그레스 역프록시, 영속 고정된 `deployment_tier`(`airgapped` / `vpc-private` / `hybrid-zones`) 및 기존 원장 내 `open` 좌석/케이스/이슈 잔존 여부를 실측 판정합니다 (미충족 시 종료 코드 `1`). |
| `nerv agents` | `./nerv agents` / `./nerv agents report -delegate codex -state quota_exhausted -remaining 0 -reset 15:00` | 에이전트별 실시간 가용 상태(`healthy`, `degraded`, `quota_exhausted`, `auth_expired` 등), 잔여 쿼터(`%`), 리셋 예정 시각을 조회/갱신합니다 (`nerv agent` 단축 별칭 지원). |
| `nerv seat switch` | `./nerv seat switch -id billing-api [-model gpt-5-mini] [-endpoint vpc-vertex] [-delegate magi]` | 쿼터 소진/프로바이더 장애 시 담당 에이전트(`Seat`)의 에이전트 지식(`Role Dossier`)을 유지한 채 모델(`--model`/`-model`), 모델 연결 프로필(`nerv.toml`), 에이전트 런타임 3축 중 원하는 축을 즉시 교체합니다. |
| `nerv seat ask` | `./nerv seat ask -id billing-api [-session prebrief] -q "..."` | 케이스 개설 전이나 대기 중인 담당 에이전트(`Seat`)에 세션 ID(`-session`)별로 분리된 읽기 전용 질문을 보내고 답변을 보존합니다. |
| `nerv seat dream` | `./nerv seat dream -id billing-api` / `./nerv seat dream -all` | 에피소드 5건 누적 전에도 지정 담당 에이전트(또는 전체)의 에이전트 지식을 즉시 정리(`Dream`)합니다. |
| `nerv archetypes` | `./nerv archetypes` | 작업 템플릿별 요구 능력과 이 설치에서 선택 가능한 하네스, 엔드포인트, 모델 조합을 출력합니다. |
| `nerv seat add` | `./nerv seat add -id billing-api -archetype code-readwrite -delegate codex -ns "services/billing/**"` | 명명 규칙/보안 구역/저장소(`-repo`)/모델(`-model`)/네임스페이스 경계를 검증한 뒤 해당 구역 전역 원장에 `seat.provisioned`를 기록하고 초기 `RoleDossier`를 생성합니다. |
| `nerv seats` | `./nerv seats -zone open` | 지정한 열람 구역(`secure` 또는 `open`)에서 볼 수 있는 활성 `Seat` 목록을 조회합니다(`open` 지정 시 `secure` Seat는 물리적으로 읽지 않음). |
| `nerv case` | `./nerv case new ...` / `investigate -id CASE-18 -seat billing-api -question "..."` / `outputs -id CASE-18` / `steer -id CASE-18 [-action nudge\|interrupt\|interrupt_and_steer] [-pin] -msg "..."` / `run -id CASE-18` / `retry-learning CASE-18` | 새 케이스 생성, 읽기 전용 격리 셀 원인 조사, 에이전트 최근 수행 출력 열람(`outputs`), 결정 전 실시간 방향 교정 및 실행 중인 하위 프로세스 즉시 중단(`steer`, 선택적 `Role Dossier` 영구 고정 `-pin` 및 후속 조사/실행 프롬프트 최우선 주입), 비준된 `Pact`의 격리 셀 실행/이종 검증/통합 병합, 종료 케이스 직무 학습 재적용을 수행합니다 (`nerv cases` 목록 별칭 지원). |
| `nerv pact` | `./nerv pact check -file pact.json` / `submit -file pact.json` / `ratify -file pact.json [-decision dec_...]` | `Pact` 오프라인 정합성 검증, Loop 2 결정 수신함 비준 상정(`pact.drafted`), Loop 1 자동 비준(`allow_protected_paths` 미사용 시 한정) 또는 승인된 결정 기반 비준(`pact.ratified`)을 수행합니다. |
| `nerv declass` | `./nerv declass -case CASE-18 -id dec_20261128_002 -src specs/team@v1 -summary "..."` | 공개 요약본을 결정론적 스캐너로 먼저 검사합니다. 시크릿/내부 호스트/절대경로/5줄 초과 코드가 발견되면 즉시 종료 코드 `1`로 거절하고 `artifact.declass_rejected`를 남기며, 통과 시 결정 수신함에 상정합니다. |
| `nerv decide` | `./nerv decide inspect 1` → `./nerv decide 1 1 <스냅샷토큰> [evtok_...]` | `nerv status` 스냅샷 토큰으로 큐 변동(TOCTOU)을 방어하며, 고위험(`risk_tier=high`) 승인 시에는 `nerv decide inspect`가 발급한 일회용 열람 토큰(`evtok_*`)을 필수로 검증/소진합니다. |
| `nerv feedback` | `./nerv feedback add -id fb_01 -channel customer_portal -summary "..." -issue ISS-42` | 외부 고객(`open` 오염 격리) 및 내부 QA/관측(`secure`) 피드백을 수렴/조회합니다. |
| `nerv issue` | `./nerv issue new ...` / `assign -issues ISS-42,ISS-43 -case CASE-11` / `bundle -issues ISS-42,ISS-43 -case CASE-12 -goal "..."` / `close -id ISS-42 [-seat orders-api] [-resolution not_needed\|duplicate\|completed] [-push-external]` | 이슈 등록, 복수 유사 이슈의 기존 케이스 배정(`assign`) 또는 신규 케이스 일괄 묶음 발행(`bundle`, 교차 구역 `open -> secure` 연결 시 비공개 케이스 ID는 `secure` 저장소에만 분리 보관), 에이전트 댓글 작성 및 외부 트래커 이슈/GitLab MR 닫기(`close`, `completed` 종결은 연결 케이스 검증 완료 또는 외부 PR 병합 확인 시에만 허용)를 수행합니다 (`nerv issues` 목록 별칭 지원). |
| `nerv release` | `./nerv release plan ... [-connector github] [-gitops-connector argocd -gitops-app orders-prod] [-canary-connector prometheus]` / `ci -id REL-01` / `gitops -id REL-01` / `canary -id REL-01` / `publish-doc -id REL-01 [-vault team-notes \| -confluence wiki -space OPS]` / `request-waive ...` / `request-deploy ...` / `deploy -id REL-01` / `rollback -id REL-01 -reason "..."` / `render ...` | 릴리즈 및 테스트 일정 등록, 후보 SHA 고정 CI 점검(`ci`), Argo CD 동기화 점검(`gitops`), Prometheus 카나리 실측 점검(`canary`), 릴리즈 노트 발행(`publish-doc`), 마일스톤 면제 및 배포 승인, 원자적 CAS 운영 배포(`release.deployed`), 긴급 롤백(`release.rolled_back`), 성적표 발행을 수행합니다 (`nerv releases` 목록 별칭 지원). |
| `nerv sync` | `./nerv sync list` / `./nerv sync ci [-connector github] [-sha <commit>]` / `./nerv sync pull -connector github` / `./nerv sync push -connector github -case CASE-18` | 11종 외부 프로바이더(`github`, `gitlab`, `argocd`, `prometheus`, `confluence`, `jira`(Jira **업무 항목(Work item)** 연동), `linear`, `sentry`, `alertmanager`, `slack`, `webhook`)와 얇은 통제 봉투(`external_ref`, `external_url`, `external_pr_refs[]`) 및 CI 워크플로 상태를 조회/동기화합니다 (`nerv connector` 별칭 지원; `sync ci` 조회 실패 시 커넥터별 오류를 출력하고 종료 코드 `1` 반환). |
| `nerv doc` | `./nerv doc attach -case CASE-11 [-decision dec_01] [-vault team-notes -file adr/04.md \| -confluence wiki -page 983041]` / `list -case CASE-11` / `export-retro -case CASE-09 [-vault team-notes \| -confluence wiki -space ENG]` | 옵시디언 마크다운 문서 또는 컨플루언스 런북의 버전 및 해시 고정 참고 스냅샷(`reference_only`)을 케이스/결정에 첨부하고(승인된 결정의 검토 버전은 불변 동결), 종료 케이스 결과 보고서를 옵시디언(`retrospectives/<CASE-ID>.md`) 또는 컨플루언스 페이지로 내보냅니다(구역 공개 범위 필터 및 수동 편집본 보존 적용). |
| `nerv hub` | `./nerv hub -zone open` / `./nerv hub publish ... -bootstrap` / `./nerv hub triage-stale [-open-cases]` | 공유 산출물 허브 조회, 운영자 참조 문서 부트스트랩 게시(`receipt_id="operator_bootstrap"`), 상위 정본 변경으로 인한 `stale` 산출물 일괄 점검/케이스 개설을 수행합니다. |
| `nerv usage` | `./nerv usage [-zone secure\|open] [-json]` | 가시 구역 범위에서 좌석/하네스/케이스별 누적 토큰, 재시도 낭비 토큰, 첫 시도 관문 통과율 및 승인 품질(`rubber_stamp_warning`)을 집계합니다. |
| `nerv status` | `./nerv status` | 미결 결정 수신함(`#1`, `#2` 번호 부여), 활성 케이스 언덕 현황, 예정된 릴리즈/테스트 관문(`K/N`)을 한 화면에 출력합니다. |

---

### 3.1 승인된 관문 면제 확인과 CLI 복구

릴리즈 상세의 **승인된 관문 면제 적용**에서 `agent_auto` 처리 사유를 입력한다. 취소하거나 공백만 입력하면 전송하지 않는다. 저장 후 관문 카드에서 승인 면제 표시와 사유, 결정 ID를 확인한다.

- HTTP 403이면 운영 권한과 수신함의 `milestone_waive` 결정이 해당 릴리즈·관문에 대해 `approve_waive`로 승인됐는지 확인한다. 다른 관문의 승인이나 철회된 결정은 사용할 수 없다.
- HTTP 409, 통신 중단, 응답 후 조회 실패 시 릴리즈를 새로고침한다. 이미 면제됐다면 재전송하지 않는다. POST 성공만으로 화면 반영까지 확인할 수 없으며 저장 후 후속 처리에서 오류가 날 수도 있다.

CLI 복구 전 실행 중인 `nerv-web`의 서비스 설정에서 `-config`와 `-state` 또는 해당 환경변수에 지정한 **두 절대 경로**를 확인한다. 상대 경로는 서버 작업 디렉터리를 기준으로 해석한다. 설정 전체, 환경변수 목록, 인증값을 출력하지 않는다. 아래 예시의 경로와 ID는 운영 대상에 맞춰 바꾼다.

```bash
export NERV_CONFIG=/srv/nerv/nerv.toml
export NERV_DATA_DIR=/srv/nerv/state
gate=(release test -id REL-example -milestone out-of-band-deploy -status waived -waive-decision dec_example)
./nerv "${gate[@]}" -check
```

`-check`는 기존 상태 디렉터리, 설정과 저장된 `deployment_tier`, 대상 및 승인 유효성을 확인한다. 같은 등급을 쓰는 다른 환경까지 구별할 수 없으므로 두 경로를 서비스 설정과 대조한다. 릴리즈를 찾지 못하거나 등급이 다르면 중단한다. 빈 상태 디렉터리를 초기화하거나 등급 파일을 변경하지 않는다.

승인 대상이 맞고 `applied=false`이며 아직 면제되지 않은 경우에만 아래 첫 명령을 실행한다. 사유는 관문 댓글과 마감 기록에 남으므로 비밀값을 넣지 않는다. 종료 코드와 관계없이 두 번째 명령으로 다시 확인한다.

```bash
./nerv "${gate[@]}" -reason '검토한 면제 근거 요약'
./nerv "${gate[@]}" -check
```

`status=waived`, `applied=true`와 자동 검증 관문의 `reason_recorded=true`를 확인한다. 운영 배포 승인은 별도로 필요하다.

## 4. 프로세스 격리, 내장 검증 러너 및 즉시 롤백 절차

### 4.1 기본 활성화 OS 샌드박스, 로컬 역프록시 이그레스 격리, 프로세스 그룹 중단
- **커널 수준 기본 샌드박스 (`DisableOSSandbox == false`)**: `CLIDelegate`([cli.go](../internal/adapter/delegate/cli.go), [sandbox.go](../internal/adapter/delegate/sandbox.go))는 macOS `sandbox-exec` 또는 Linux `bwrap`(**`bubblewrap >= 0.5.0`** 필수, `--perms` 지원 필요 — Ubuntu 20.04 기본 apt `0.4.0`은 미지원이므로 최신 `bwrap`을 `PATH` 앞쪽에 배치)을 기본 강제합니다. 호스트 민감 경로(`~/.ssh`, `~/.aws`, `~/.gnupg`, `~/.kube`, `~/.config/gcloud`)와 교차 구역 디렉터리(`DeniedReadPaths`) 읽기를 커널에서 차단하고, 실행마다 격리된 일회용 `HOME`을 생성합니다. `secure` 구역에서 원격 사내 VPC 엔드포인트를 호출할 때는 코디네이터가 기동한 루프백 역프록시(`127.0.0.1:<port>`)만 허용해 인가된 `base_url` 외 외부 통신을 원천 봉쇄합니다.
- **고아 서브셸 방지 (`Setpgid: true`)**: 모든 하네스 프로세스를 독립 프로세스 그룹으로 띄우며, 타임아웃/예산 초과/관리자 중단 시 단일 PID가 아니라 프로세스 그룹 전체(`-pgid`)에 `SIGTERM`을 보내고 유예 시간(기본 `5초`) 내 종료하지 않으면 `-pgid` 전체에 `SIGKILL`을 전송합니다.
- **읽기 전용 무결성 해시 (`TreeHash`) 및 에이전트 설정/훅 쓰기 차단**: `Consult` 및 `Verify` 호출 전후 작업 디렉터리 전체의 결정론적 SHA-256 해시를 대조해 1바이트라도 바뀌면 즉시 폐기합니다. 또한 쓰기가 허용되는 작업 `Cell`(`Execute`)에서도 하네스 설정/확장/훅 경로(`.claude/`, `.codex/`, `.gemini/`, `.opencode/`, `.agents/`, `.vscode/`, `AGENTS.md`, `CLAUDE.md`, `GEMINI.md`, `opencode.json`, `opencode.jsonc`, `.git/hooks/`, `nerv.toml`, `.nerv/`)는 읽기 전용으로 고정하며, Gate 사전 diff 검사에서 변경이 감지되면 검증기를 띄우기 전에 `ErrProtectedPathTampered`로 차단합니다.

### 4.2 내장 검증 러너(`nerv-check-*`) 판정 기준
외부 바이너리 없이 코디네이터 프로세스 내부에서 즉시 실행되는 3종 정본 검사기입니다([executor.go](../internal/adapter/runner/executor.go)):
- **`nerv-check-strict-extract`**: JSON 루트가 객체/배열인지 확인하고 모든 하위 키/값을 재귀 순회합니다. 스키마 검증에 더해 숫자/불리언/`null` 외의 문자열 값은 대문자 열거형/식별자 토큰(`^[A-Z][A-Z0-9_]{0,31}$`)만 허용합니다. 소문자 산문, 공백/개행, URL이나 프롬프트 인젝션 문장이 하나라도 섞여 있으면 즉시 실패합니다.
- **`nerv-check-json-schema`**: 유효한 비공백 JSON 여부를 검사하고, 지정된 스키마 파일의 `type`, `required`, `properties`, `items`, `enum`, `additionalProperties: false` 제약을 재귀적으로 검증합니다.
- **`nerv-check-citations`**: 산출물 내 `citations[]` 또는 `claims[]` 배열이 비어 있지 않으며, 모든 항목이 `https://` 공개 출처 URL 또는 `도메인/이름@vN` 형식의 공유 허브 산출물 주소를 인용하는지 검사합니다.

### 4.3 통합 병합 커밋 즉시 롤백 (`instant_git_revert`)
`Integration Cell`은 각 태스크 커밋을 `--no-ff`(Non-Fast-Forward) 머지 커밋으로 합친 뒤 전체 테스트 재통과 시에만 대상 브랜치 포인터를 전진시킵니다. 배포 후 이상 징후가 관측되면 케이스 종료 이벤트(`case.closed`)에 기록된 `merge_commit_sha` 하나로 즉시 되돌릴 수 있습니다:

```bash
# case.closed 이벤트에 기록된 통합 머지 커밋 SHA 확인 후 원자적 되돌리기
git revert -m 1 <merge_commit_sha>
```

### 웹 세션, 단일 바이너리 내장 서빙 및 실행 후 복구

- `make install`(또는 `make build-embedded`)로 빌드된 `nerv-web`은 컴파일된 GWT 웹 콘솔 자산을 `go:embed`로 바이너리 내부에 내장하므로, 임의 작업 디렉터리의 로컬 파일시스템 자산을 암묵적으로 신뢰하지 않고 단일 실행 파일만으로 콘솔을 서빙합니다(개발 중 디스크 자산을 직접 지정할 때만 `-static <dir>`를 명시).
- `<state>/web-session.token`은 코디네이터 전용 자격 증명 디렉터리의 파일을 가리킵니다. 서버는 리스너를 확보한 뒤 토큰을 게시합니다.
- HTTPS 및 멀티 인스턴스 서브경로 서빙을 기본 지원합니다. 무료 Let's Encrypt 인증서 발급과 주기 자동 갱신은 함께 설치되는 `nerv-https-renew`([scripts/nerv-https-renew.sh](../scripts/nerv-https-renew.sh), `~/.nerv/tls/<domain>/{fullchain.pem,privkey.pem}` 원자적 교체 및 macOS `launchd` / Linux `systemd` 일일 타이머 등록) 또는 Caddy/Tailscale로 구성합니다. `nerv-web`은 `-tls-cert`와 `-tls-key` 파일의 수정 시각을 핸드셰이크마다 확인해 프로세스 재시작 없이 갱신된 인증서를 자동 반영합니다(최소 TLS 1.2, `Strict-Transport-Security` 자동 부여, `-allow-hosts` 호스트 허용목록 적용). 여러 NERV 인스턴스를 한 도메인 아래 경로로 나눌 때는 각 인스턴스에 `-base-path /magi`, `-base-path /other`를 지정해 서로 다른 루프백 포트로 띄우고, 앞단 `nerv-web`의 `-route /other=http://127.0.0.1:18181`(WebSocket `/api/stream` 포함 루프백 전용 중계) 또는 리버스 프록시로 묶습니다.
- Linux에서 `open` 샌드박스는 `rootlesskit`, `slirp4netns`, `bwrap`과 비특권 사용자 네임스페이스를 사용합니다. 호스트 루프백 전달은 차단하며, 명시적으로 설정한 로컬 모델 엔드포인트는 인증 프록시를 통해 연결합니다.
- 콘솔은 `/api/stream` WebSocket으로 전역 및 케이스 원장 이벤트와 구역별 실시간 에이전트 출력 알림(`stream.output`)을 받아 현재 화면을 갱신합니다([WEB_UI.md](WEB_UI.md) §3.3). CLI나 실행 엔진이 원장 또는 활성 실행 출력을 바꿔도 폴링 주기(기본 500ms, 인프로세스 실행은 즉시 신호 및 120ms 병합) 안에 새로고침 없이 반영됩니다. 재연결 시 놓친 이벤트는 `resume`으로 다시 받고, 재전송 한도를 넘으면 화면을 다시 조회합니다. 웹 콘솔의 `/settings` 화면에서는 관리자 세션이 실시간 `nerv doctor` 진단을 실행(`GET /api/doctor`)하고 `nerv.toml` 설정을 원자적으로 저장 및 즉시 반영(`POST /api/settings`)할 수 있습니다.
- 결정 카드가 올라오기 전이라도 조사나 셀 실행이 엉뚱한 방향으로 흐르면 케이스 상세 최상단 스티어링 콕핏, 케이스 보드 카드 바로가기, `/agents` 런타임 카드, 또는 `nerv case steer`(`POST /api/cases/{caseID}/steer`)를 통해 실행 중인 프로세스를 즉시 중단(`interrupt` / `interrupt_and_steer`)하거나 무중단 방향 교정 지시(`nudge`)를 주입할 수 있습니다. 의도적 관리자 중단은 `ErrManagerInterrupted`로 구분되어 불필요한 `delegate_failover` 결정 카드를 생성하지 않습니다.
- 실행 요약의 `learning_error`는 종료된 케이스의 직무 학습 저장 오류입니다. 원인을 해소한 뒤 `nerv case retry-learning CASE-ID`를 실행하면 완료된 좌석의 집계와 영수증을 재사용합니다.
- 5건 누적 전에도 유휴 시간에 에이전트 지식을 즉시 정리하려면 `nerv seat dream -id <seat_id>`(또는 전체 `-all`, 웹 `POST /api/seats/{seatID}/dream`)를 실행하며, 상위 정본 갱신으로 발생한 `stale` 산출물 일괄 점검은 `nerv hub triage-stale [-open-cases]`로 수행합니다. `nerv.toml`의 `[scheduler]`에 주기를 설정하면 `nerv-web`이 커넥터 동기화, 유휴 에이전트 지식 정리, `stale` 점검을 배경에서 자동 실행합니다.
- 토큰, 재시도 낭비, 첫 시도 관문 통과율 및 고무도장 승인 품질(`RubberStampWarning`)은 `nerv usage [-zone secure|open] [-json]`, 웹 `/cost` 화면 또는 `GET /api/telemetry/usage`로 조회하며, 외부 커넥터는 `github`, `gitlab`(MR `!N` 포함), `argocd`, `prometheus`, `confluence`, `jira`, `linear`, `sentry`, `alertmanager`, `slack`, `webhook` 11종 프로바이더와 로컬 옵시디언 호환 마크다운 Vault(`[vaults.<name>]`)를 지원합니다.


### OpenCode 모델의 토큰 한도

OpenCode는 공급자 카탈로그와 기존 OpenCode 설정의 모델 한도를 사용한다. 사내 게이트웨이에서 모델별 실제 한도를 따로 운영하면 `nerv.toml`의 모델 항목에 두 값을 함께 지정한다. 컨텍스트와 출력의 단위는 토큰이다. 출력 한도는 컨텍스트 한도 이하여야 한다.

```toml
[endpoints.gateway.models."internal-coder"]
context_tokens = 32768
output_tokens = 4096
```

이 값은 해당 모델을 실행할 때 OpenCode에 전달된다. 공급자가 한도를 제공하지 않는 사용자 정의 모델에서는 이 설정으로 자동 압축에 필요한 한도를 알려줄 수 있다.


---

## 9. 자가배포(`script` 마일스톤) 및 셀프 호스티드 CI 러너 운영

- **로컬 자가배포 (`scripts/nerv-self-deploy.sh`)**: `nerv-post-prod` 스테이지의 `script` 모드(`detached = true`) 관문은 릴리즈 브랜치(없으면 기본 브랜치)를 fetch하고 배포 후보와 HEAD를 대조한 뒤 GWT 콘솔 변경 시 `assembleConsole`을 실행하고 `nerv`·`nerv-web` 바이너리를 임시 경로에 빌드해 `nerv.prev`·`nerv-web.prev` 백업 후 파일별 원자적 교체·OS 서비스 매니저(`launchd`/`systemd`) 독립 재시작·`/healthz` 헬스체크를 수행합니다. 결과는 `NERV_RECEIPT_PATH` 영수증 파일로 기록되어 재시작 후 자동 정산됩니다. 릴리즈 브랜치 배포에서는 배포 후 검증을 마친 뒤 main으로 백머지합니다.
- 자체 배포 결과의 `passed`와 체크리스트 확인은 구분합니다. 영수증의 릴리즈·마일스톤·후보 전체 SHA·HEAD가 일치하면 표준 항목별로 브랜치 fetch와 HEAD 일치(`chk-1`), 실제 assembleConsole과 바이너리 빌드(`chk-2`), 백업 매니페스트 SHA256과 교체·재시작·헬스 확인(`chk-3`)을 기록합니다. 이전 계획의 main 선병합 문구는 릴리즈 브랜치 후보 일치 기준으로 해석합니다.
- `chk-4`는 헬스체크 외에 주요 콘솔 화면 응답을 직접 확인해야 합니다. 콘솔 빌드 생략·사용자 빌드·기존 영수증 등으로 증빙이 부족한 항목도 같은 후보의 근거를 확인한 뒤 수동으로 체크합니다. 롤백이나 모의 실행으로 배포 성공을 기록하지 않습니다. 선행 항목을 모두 충족하면 자동 재개가 허용된 기존 회고에서 재판정하며 회고 자체의 통과는 별도입니다.
- **셀프 호스티드 GitHub Actions 러너**: 비공개 저장소의 Actions 무료 분 한도와 무관하게 안정적으로 검증·배포하기 위해 `.github/workflows/*.yml`(`ci.yml`, `console-demo-pages.yml`, `release-notes.yml`, `release-tag.yml`)은 로컬 셀프 호스티드 러너에서 실행되며, 병렬 실행 충돌 방지를 위해 데모 스모크 서버는 임시(ephemeral) localhost 포트를 동적 할당합니다.

### 데모 게시 전 용량 확인과 게시 후 기록 실패 (#1393)

2026-12-30 CASE-489의 [첫 실행](https://github.com/sayaya1090/nerv/actions/runs/52779397110)은 게시 후 결과 기록 중 `No space left on device`로 실패했다. [같은 후보의 후속 실행](https://github.com/sayaya1090/nerv/actions/runs/52781027676)은 별도 결과다. 게시 여부와 Actions 성공 여부를 분리해 기록한다.

- `console-demo-pages`의 체크아웃 직후와 게시 직전(선택적 Chromium 스모크 이후)에 [검사기](../clients/web/ui/demo/runner-space.cjs)가 러너 계정의 가용 공간을 확인한다. 게시 단계가 실패하면 러너가 계속 실행 가능한 경우에 한해 같은 검사를 다시 수행한다. Node.js 18.15 이상에서 제공하는 `fs.statfsSync`가 필요하다.
- 작업 디렉터리(`GITHUB_WORKSPACE`), 결과 명령 파일이 있는 `RUNNER_TEMP`, 러너 로그 디렉터리(기본 `RUNNER_TEMP/../../_diag`)를 각각 검사한다. 작업 루트를 별도로 지정한 러너는 실제 진단 로그 위치를 러너 프로세스 환경변수 `NERV_RUNNER_DIAG_DIR`에 절대 경로로 지정한다. 별도 마운트나 심볼릭 링크가 있으면 실제 파일시스템을 확인한다.
- 각 경로에서 4 GiB 미만이면 Actions 경고를 남긴다. 2 GiB 미만이거나 측정할 수 없으면 게시 전에 실패한다. 이 값은 초기 운영 기준으로 동시 작업이 사용할 공간을 예약하지 않는다. 경고 시 러너 담당자가 볼륨별 여유와 동시 작업의 증가량을 확인한다. 중단 시 신규 작업 배정을 보류하고 경로·접근 권한·할당량·용량을 점검한다. 담당자가 용량 증설이나 승인된 보존 정책을 적용한 뒤 같은 러너 환경에서 저장소 루트의 `node clients/web/ui/demo/runner-space.cjs`로 재점검한다. 자동 삭제나 자동 재게시를 하지 않는다.

**게시 직후 실패한 경우**

1. 재실행 전에 실행 ID·시도 번호·UTC·전체 후보 SHA와 게시 단계의 `Publish intent` 줄을 보존한다. 이 줄은 게시 예정 정보다. `Push returned success`는 푸시 성공을 뜻하며 이후 실행 요약 기록은 별도로 실패할 수 있다. 결과 로그가 끊겼다면 Actions 실행 메타데이터와 러너의 해당 시간대 `_diag/Runner_*`, `_diag/Worker_*`를 함께 대조한다. 비밀값·환경 덤프를 제외한 오류와 용량 수치, 대조 결과를 접근 제한된 장애 기록으로 최소 30일간 보존하고 미해결 건은 종료까지 연장한다.
2. 공개 저장소 [nerv-demo의 gh-pages](https://github.com/sayaya1090/nerv-demo/commits/gh-pages/)에서 해당 시간의 게시 커밋을 찾는다. 메시지 `Deploy console demo from sayaya1090/nerv@<후보 앞 7자리>`와 실행 시각을 대조한다. 게시 커밋 SHA와 소스 후보 SHA는 다르다. 게시 예정 로그의 `gh-pages=` 전체 SHA를 PAGES_COMMIT으로 지정한다. 공개 저장소의 로컬 사본에서 원격 브랜치의 SHA와 해당 커밋을 아래처럼 대조한다.

   ```bash
   git log -1 --format='%H %cI %s' "$PAGES_COMMIT"
   git ls-remote https://github.com/sayaya1090/nerv-demo.git refs/heads/gh-pages
   ```

3. 강제 푸시로 브랜치가 이동했다면 당시 게시 이벤트·Pages 배포 이력에서 커밋을 확인한다. 후보와 게시물 연결이 불확실하거나 로그가 없으면 미확인으로 남긴다. 해시가 일치해도 전체 사이트 제공 여부는 별도 스모크로 확인한다. 원 실행 실패를 유지하고 중복 게시 가능성을 운영자에게 보고한다. 재실행은 용량 복구와 게시 여부 검토 후 운영자가 결정한다.

### CASE-449에서 확인한 중단 기준

등록된 launchd 프로그램이 래퍼인데 직접 실행 파일 `nerv-web`과 비교해 사전 점검이 실패했다. 이때 설치 파일을 바꾸거나 가드를 끄지 않는다. 서비스 계정, 등록 라벨, 디렉터리, 실행 인자와 독립 검토한 래퍼 해시를 아래 순서로 대조한다.

| 확보한 증빙 | 판정 |
|---|---|
| `check-service` 성공 | 서비스 등록과 실행 경로가 일치한다. 백업·복원과 서비스 정상 여부는 미확인이다. |
| `nerv.prev`, `nerv-web.prev` 중 하나라도 누락되거나 `nerv.prev.json` 또는 신뢰된 배포의 매니페스트 해시가 없음 | 복원을 중단한다. 현재 설치본 보존이 필요하면 별도 승인 후 아래의 배포 전 기준본 절차를 따른다. |
| `check-recovery` 성공 | 지정한 배포에 묶인 설치본·백업 쌍을 검증했다. 중단 중 실제 게시, 운영 복원, 재기동 및 트래픽 정상화는 별도 확인한다. |

`run --dry-run`도 상태 디렉터리와 실행 로그를 만들고, 파일 방식에서는 트리거를 실행 중 파일로 옮긴다. 저장소 fetch·정렬로 HEAD나 작업 파일이 바뀔 수 있고 성공 영수증을 기록할 수 있다. 실제 서비스 사전 검사와 빌드·교체·재시작은 건너뛴다. 운영 경로의 읽기 전용 점검에는 아래 두 명령만 사용한다.

**로컬 복구 사전 점검 (#1254)**

서비스를 등록한 사용자로 아래 두 명령을 실행한다. 둘 다 읽기 전용이다. `run --dry-run`은 저장소 정렬과 영수증 쓰기를 수행하므로 이 점검에 사용하지 않는다.

1. 서비스 관리자에서 확인한 실제 설치 디렉터리의 절대 경로를 `NERV_BIN_DIR`로 지정한다. macOS는 `NERV_SERVICE_LABEL`에 launchd 등록명, Linux는 `NERV_SYSTEMD_UNIT`에 사용자 서비스의 전체 unit 이름을 지정한다. 예전 기본 등록명이 현재 인스턴스와 같다고 가정하지 않는다. 자동 실행 환경에도 같은 값을 전달한다.
2. 교체 전에 서비스만 확인한다. macOS는 `launchctl print gui/<uid>/<label>`의 도메인·등록명·program을, Linux는 `systemctl --user show`의 Id·LoadState·ExecStart를 대조한다. 기본값은 `$NERV_BIN_DIR/nerv-web` 직접 등록이다. macOS의 `io.nerv.magi-nerv-web`에 한해 같은 디렉터리의 `magi-nerv-web run-foreground` 등록도 지원한다. 검토한 원본에서 확보한 SHA256을 `NERV_LAUNCHD_WRAPPER_SHA256`으로 점검·배포·복구 환경에 동일하게 전달한다. 설치된 파일에서 즉석으로 산출해 신뢰하지 않는다. 래퍼의 절대 exec 대상, 실행 인자와 파일 권한을 검사하고 영수증에 래퍼 해시를 결합한다. 해시를 지정하면 직접 등록도 거부한다. 변경 시 원본과 외부 설정, 셸 및 PATH의 신뢰성을 다시 검토한다. 가드는 래퍼를 실행하거나 외부 설정 내용을 검증하지 않는다.

```sh
bash scripts/nerv-self-deploy.sh check-service --bin-dir "${NERV_BIN_DIR:?}"
```

   `post-prod-self-deploy`가 detached 스크립트로 실행되면 실행 주체인 NERV 서버의 환경을 상속한다. 별도 WatchPaths 감시기의 환경은 전달되지 않는다. `--env-file`은 하위 셸에서 헬스체크 URL을 계산할 때만 읽는다.

   macOS의 `io.nerv.magi-nerv-web`은 서버 재시작 없이 서비스 계정의 `$HOME/.nerv/io.nerv.magi-nerv-web.sha256`으로 승인값을 전달할 수 있다. 운영 변경 승인 후 배포용으로 독립 검토한 원본의 SHA256만 소문자 16진수 64자리 한 줄로 저장한다. 변수명·따옴표·명령은 넣지 않는다. 실제 서비스 계정 또는 root 소유의 일반 파일(권장 0600)로 관리한다. 심볼릭 링크, 추가 하드 링크, 그룹·기타 사용자 접근 권한, 홈 및 `.nerv`의 그룹·기타 사용자 쓰기 권한은 허용하지 않는다. 점검 전용 승인을 배포 승인으로 재사용하지 않는다.

   스크립트는 검사마다 파일을 읽고 가드 하위 프로세스에만 `NERV_LAUNCHD_WRAPPER_SHA256`을 전달한다. 파일이 없으면 기존 환경값을 사용한다. 두 값이 다르거나 파일 검증에 실패하면 중단한다. 배포·복구 중에는 승인값을 변경하지 않는다. 같은 사용자·HOME·서비스 라벨·설치 디렉터리에서 위 검사를 반복한다. PATH 의존성을 없애려면 실행 인자에 `--bin-dir`을 명시한다. 실패 시 마일스톤의 script와 output 증빙에서 `recovery blocked`를 확인한다.

   읽기 전용 통합 테스트는 `NERV_TEST_APPROVED_WRAPPER_SHA256`과 `NERV_TEST_SERVICE_BIN_DIR`을 지정해 `go test ./internal/app -run '^TestDetachedLaunchdServicePreflight$' -count=1 -v`로 실행한다. 임시 HOME에만 점검용 승인 파일을 만들고 실제 launchd 등록에 대해 분리 프로세스로 check-service를 실행한다. 운영 계정의 파일 설치 여부는 별도로 점검한다.

3. 자가배포는 기존 CLI와 웹이 모두 있는 환경에서만 사용한다. 두 실행본의 `--version` 버전·커밋이 일치해야 한다. 사용자 지정 빌드도 `BINARY_NEW`와 `WEB_BINARY_NEW` 양쪽을 생성해야 한다. 교체 직전 `nerv.prev.json`에 시각·서비스·경로·릴리즈 ID·후보 SHA·기존 두 버전과 커밋·교체 전후 SHA256을 기록한다. 헬스체크와 쌍 검증 성공 시 로컬 성공 영수증 `nerv.last-healthy.json`을 남긴다. 다음 교체 시 서비스·경로·두 해시가 일치해야 이 영수증을 백업 기록에 포함한다. 기존 설치에 로컬 성공 영수증이 없으면 `previous_receipt`는 null이다. 이 경우 직전 정상 여부는 해당 버전의 성공 영수증과 상태 관측 기록으로 별도 확인한다.
4. **복원 전** 현재 배포의 신뢰된 영수증에서 `release_id`, `candidate_sha`(40자리), `backup_manifest_sha256`을 각각 `NERV_RELEASE_ID`, `NERV_CANDIDATE_SHA`, `NERV_BACKUP_MANIFEST_SHA256`으로 전달한다. 정산 후 임시 영수증이 삭제되므로 배포 시 로그의 `Backup receipt` 행도 따로 보관한다. 검사 대상 파일에서 기대 해시를 다시 계산해 입력하지 않는다.

```sh
bash scripts/nerv-self-deploy.sh check-recovery --bin-dir "${NERV_BIN_DIR:?}"
```

5. 종료 코드 0은 등록 정보와 현재 설치본·백업 쌍의 일치만 뜻한다. `missing`은 누락·비정상 경로, `mixed`는 한쪽 불일치, `stale`은 두 백업 또는 기록의 불일치다. 기존 영수증이 없거나 현재 실행 파일이 변경된 경우에도 중단한다. 같은 배포의 검증된 원본 쌍과 독립적인 증빙을 확보한다. 백업 파일은 버전 조회를 위해 실행하지 않는다.
6. 자동 복구 시에도 두 파일을 모두 임시 복사해 검증한 뒤 개별 교체하고 다시 검증한다. 두 번의 이름 변경 전체가 한 트랜잭션은 아니므로 중간 I/O 실패 시 재시작하지 않고 두 경로를 재점검한다. `rolled_back=true`는 파일 복원을 뜻한다. 실제 서비스 복귀는 재시작 결과와 헬스체크로 확인한다. 수동 운영 중단·복원은 별도 승인 대상이다.

기존 `.prev`에 `nerv.prev.json`이 없으면 복구 불가로 취급하며 다음 교체도 기본 중단한다. 직전 성공 기록과 현 설치 쌍을 독립 확인한 뒤 승인된 다음 배포 한 번에만 `NERV_ARCHIVE_LEGACY_BACKUP=1`을 전달한다. 기존 파일은 설치 디렉터리의 `unverified-*` 아래 실행 권한 없이 보존한다. 보존이나 새 백업 검증·영수증 기록 실패 시 교체 및 재시작을 중단하고 파일 상태를 재점검한다. 기존 백업에 영수증을 소급 발급하지 않는다. 검증한 현 설치본에서 새 백업을 생성하고 교체 성공 후 위 절차로 재확인한다.

**영수증 없는 설치의 배포 전 백업 (#1321)**

1. 운영 파일 쓰기 승인과 별개로 직전 정상 배포 기록에서 같은 빌드의 CLI·웹 SHA256을 확보하고 서비스 상태를 확인한다. 현 파일에서 계산한 값을 그대로 승인값으로 삼지 않는다. 독립 기록이 없으면 중단한다. 배포·복원과 동시에 실행하지 않는다.
2. 위 서비스 등록값과 점검할 릴리즈의 `NERV_RELEASE_ID`, `NERV_CANDIDATE_SHA`를 설정한다. 승인된 설치본 해시를 각각 `NERV_INSTALLED_CLI_SHA256`, `NERV_INSTALLED_WEB_SHA256`으로 전달한다. 아래 첫 명령은 별도 쓰기 승인 후 한 번만 실행한다. 두 번째 명령은 읽기 전용이다.

```sh
bash scripts/nerv-self-deploy.sh prepare-baseline --bin-dir "${NERV_BIN_DIR:?}"
# 출력의 backup_manifest_sha256을 후보 SHA와 함께 별도 기록한 뒤 그 값으로 검증
NERV_BACKUP_MANIFEST_SHA256="${approved_baseline_manifest:?}" \
  bash scripts/nerv-self-deploy.sh check-baseline --bin-dir "${NERV_BIN_DIR:?}"
```

3. 해시를 먼저 대조한 뒤 설치본의 버전·커밋 일치, 복사본 해시와 영수증 저장을 검증한다. 성공 시에만 설치 디렉터리의 `nerv.baseline-<후보 SHA>/`에 두 파일과 `nerv.prev.json`을 함께 공개한다. 같은 후보의 기존 디렉터리는 덮어쓰지 않는다. 오류 시 진행을 중단하고 승인 기록과 경로·용량을 점검한다. 기존 설치본과 레거시 백업은 변경하지 않으며 재시작하지 않는다.
4. 이 기록은 교체 전 설치본 보존 증빙이다. 배포 복구 영수증으로 사용하거나 기존 파일 위에 복사하지 않는다. 기존 `check-recovery` 실패는 그대로 보고한다. 승인된 배포에서 생성한 별도 영수증으로만 교체 후 복구 검사를 수행한다.

격리 회귀 검사는 `python3 -B -m unittest discover -s scripts -p 'test_self_deploy_guard.py' -v`로 실행한다.

**운영 승격 전 독립 교체 훈련 (`out-of-band-deploy`)**

Git, Python 3.9+, Go, JDK, Node.js, curl과 콘솔 빌드 의존성을 갖춘 격리 호스트에서 신뢰하는 릴리즈 후보의 전체 SHA와 버전을 지정한다. 후보 코드를 실행하므로 검토되지 않은 커밋에는 사용하지 않는다. 아래 예시는 현재 릴리즈 후보와 일치하는지 먼저 대조한다.

```sh
candidate=$(git rev-parse HEAD)  # 릴리즈 계획의 후보 SHA와 대조
GOCACHE="$(go env GOCACHE)" GOMODCACHE="$(go env GOMODCACHE)" \
  python3 scripts/verify-out-of-band.py "$candidate" v0.10.101 \
    --chrome-bin "${reviewed_chromium:?}" --tmp-root "${private_tmp_root:?}" > drill.jsonl
```

`reviewed_chromium`에는 검토한 Chromium 또는 headless shell의 실행 파일 절대 경로를, `private_tmp_root`에는 쓰기 가능한 짧은 격리 디렉터리를 지정한다. 옵션을 생략하면 표준 설치 경로와 시스템 임시 디렉터리를 사용한다. macOS에서는 소켓용 하위 디렉터리까지 60바이트 이내로 제한한다. Node.js 22.4 이상과 초기화 스크립트·인증정보가 없는 훈련 전용 Gradle 환경을 사용한다.

복제 전에 격리 HOME의 전용 프로필로 DevTools에 연결해 `Browser.getVersion` 응답, 루프백 문서 이동, 로드 완료와 DOM 표식 `renderer ready`를 확인한다. 사전 점검의 전체 제한은 25초다. `navigation`은 문서 이동, `DOM marker`는 렌더러 응답 또는 표식 확인 단계다. 실패하면 같은 격리 조건에서 검토한 Chromium Headless Shell 경로를 명시해 다시 실행한다. `devtools_ready` 이후에도 기존 UI 테스트를 전부 실행한다. 브라우저 실행 실패·시간 초과 시 경로, 실행 권한과 소켓 생성 가능 여부를 점검한다. 운영 환경변수 복사나 임시 Gradle init으로 우회하지 않는다.

스크립트는 임시 로컬 복제본과 전용 HOME, 빈 상태 디렉터리, 루프백 포트를 사용한다. 동일 소스에 식별용 콘솔을 넣은 기준 서버를 종료하고 후보의 `nerv-self-deploy.sh run`으로 두 바이너리를 빌드·교체한다. 서비스 관리자 조회는 임시 명령으로, 재시작은 훈련용 신호로 대체한다. 복원 직전에 훈련 영수증으로 check-recovery를 실행한다. 서버 중단 중 백업과 두 바이너리의 버전·해시를 확인하고 정적 데모를 빌드한다. 별도 루프백 서버에 복사한 데모의 HTML, 모의 API, 콘솔 JS 응답을 원본과 대조한다. 새 서버의 헬스체크, 영수증, 내장 `console.js` 원본 대조를 거친 뒤 임시 환경을 삭제한다.

- 종료 코드 0과 `local_drill_passed`를 모두 확인한다. Release QA에 JSONL의 실행 ID, SHA, UTC 시각, 종료·교체·재기동 이벤트와 해시를 전달한다. 로컬 결과로 운영 배포 영수증을 작성하거나 마일스톤을 자동 통과시키지 않는다.
- 후보 확인 후 임시 경로의 `nerv.prev`, `nerv-web.prev`를 복원하고 실행 권한과 해시, 기준 서버의 헬스체크와 콘솔 응답을 확인한다. `backup_restored`는 격리 환경의 결과다. 운영 백업 경로와 서비스 관리자 접근 권한은 별도로 확인한다.

스테이지의 명시적 정책을 반영한 계획의 `out-of-band-deploy`에 `recovery_only: true`가 있으면 Release QA는 위 훈련과 운영 복구 경로 접근만 확인하고 [두 항목 증빙 계약](RELEASE_TEST_MILESTONES.md)에 따라 제출한다. 설정 누락 또는 진행 중 계획 전환 시 [관리자 복구 절차](RELEASE_TEST_MILESTONES.md)를 따른다. NERV의 데모 게시는 별도 필수 CI인 `nerv-staging/demo-deploy`에서 확인한다. 로컬 데모 빌드나 CI 성공을 중단 중 게시 호출 성공으로 기록하지 않는다. 기존 계획의 게시 요구와 과거 면제 기록은 유지한다.

**게시 검증이 필요한 계획에서 별도 러너로 로컬 게시 호출만 확인하는 경우**

1. 보안구역 관리자는 아래 첫 명령으로 후보 해시 두 개를 구하고 [게시 증빙 유형 선택](RELEASE_TEST_MILESTONES.md#게시-증빙-유형-선택) 절차로 원문과 독립 대조한다. 대기·보류 상태에서 해당 후보의 `offline_call`을 등록한다. Release QA는 최신 `nerv_release_overview` 결과의 release와 readiness를 변형 없이 보안구역 임시 파일에 저장한다. 게시 설정이 pages면 중단한다. 스냅샷만으로 현재 승인 유효성을 보장할 수 없으므로 실행 전과 제출 직전에 다시 조회한다.
2. 러너 운영자는 호스트와 UTC가 동기화된 로컬 Docker 호환 소켓(`/var/run/docker.sock`)과 검토한 Linux 이미지의 전체 ID(`sha256:…`)를 제공한다. 원격 데몬, 인증정보·자동 마운트·볼륨·프록시 주입이 있는 환경은 사용하지 않는다. 이미지에는 Bash, Git, GNU tar·coreutils가 필요하다. 호스트에는 Ruby YAML과 Docker CLI, 로컬에 준비된 빌드 의존성이 필요하다. 격리 서버도 외부 통신이 차단된 승인 환경에서만 실행한다. 이미지 다운로드나 권한 완화로 실패를 우회하지 않는다.
3. 러너 운영자는 승인된 이미지 ID를 `image`에 지정하고 저장소 루트에서 다음 명령으로 로컬 전송을 사전 점검할 수 있다. 합성 HTML을 별도 컨테이너의 임시 Git 저장소에만 전송한다. `fixture only` 출력은 러너 진단용이다. 후보 훈련과 구분하고 chk-3에 제출하지 않는다. 이미지 변수가 비어 있으면 통합 테스트를 건너뛰므로 출력에서 실제 실행을 확인한다.

```sh
(cd scripts && NERV_TEST_OFFLINE_IMAGE="${image:?}" python3 -B -m unittest test_offline_publish.OfflineTest.test_local_transport_in_private_container)
```

4. Release QA는 승인된 전용 서버에서 아래 명령을 실행한다. `evidence`는 매번 새로 만든 비공개 디렉터리다. `candidate`, `version`, `overview`, `image`는 각각 후보 전체 SHA, 릴리즈 버전, 조회 결과 파일, 승인 이미지 ID다.

```sh
python3 -B scripts/verify-out-of-band.py "$candidate" "$version" --publication-hashes
GOCACHE="$(go env GOCACHE)" GOMODCACHE="$(go env GOMODCACHE)" \
  python3 -B scripts/verify-out-of-band.py "$candidate" "$version" \
  --offline-overview "$overview" --runner-image "$image" --evidence-dir "$evidence" > "$evidence/drill.jsonl"
```

별도 컨테이너는 네트워크 없이 전용 PID 공간에서 비루트로 실행한다. 읽기 전용 이미지와 임시 메모리 파일 시스템을 사용한다. 표준 입력으로 후보의 데모와 게시 단계, 로컬 대역만 전달한다. 대역은 가짜 키 문자열을 사용하며 키 조회를 생략한다. 실제 Git의 SSH 명령과 브랜치를 기록하고 임시 bare 저장소에서 수신한 커밋을 확인한다. 호출 전후 루프백 포트의 접속 거부와 이전 서버 종료를 관찰한다. 표본 간격이 1초를 넘거나 복원·해시 검증에 실패하면 제출하지 않는다.

5. 종료 코드 0, `offline_call_verified`, `local_drill_passed`를 확인한다. 실행 ID별 `raw.json`, `deployment_proof.json`과 JSONL을 함께 보존한다. 별도 검증자가 동일 검증 스크립트와 후보 객체로 최신 승인 조회 결과를 대조하고 다음 명령을 실행한다. 재검증은 컨테이너나 서버를 실행하지 않는다.

```sh
python3 -B scripts/verify-out-of-band.py "$candidate" "$version" \
  --offline-overview "$overview" --runner-image "$image" --replay "$evidence/$drill_run_id"
```

6. 원본 파일의 해시와 보안구역 보관 URI를 별도로 기록한다. 재생 검사는 기록 사이의 일관성만 확인하므로 운영자 원본과 독립 대조한다. 읽기 전용 동료 검토에는 실행 권한 없는 보안구역 좌석에 후보 SHA, 훈련 ID, 비밀정보를 제거한 Hub 원본 URI를 제공한다. 쓰기 가능한 좌석은 요청 문구가 읽기 전용이어도 관리 작업트리를 사용할 수 있다. `__cell_root__`는 루트 순회 실패다. 경로 소실이면 할당·회수 시각을, 권한 오류면 읽기 권한을 점검한다. 검사 실패를 무시하거나 보호 경로 쓰기를 허용하지 않는다.
7. Release QA만 해당 관문에서 재생 결과의 `deployment_proof`를 `nerv_release_update_milestone`에 전달한다. 다른 항목까지 확인한 뒤 전체 체크리스트와 원본 URI를 담은 comment로 passed를 제출한다. 반환값과 재조회에서 후보·유형·훈련 ID, publication_unverified를 확인한다. GitHub 접속·인증·실제 게시·Pages 제공은 미검증이다. 증빙이 누락되면 blocked로 유지한다.

**승인된 격리 훈련에서 실제 데모 게시 기록 대조**

1. 위 명령에 `--pages-evidence <빈 디렉터리>`를 추가한다. JSONL은 이 디렉터리 밖에 둔다. 스크립트는 GitHub 인증이나 게시를 수행하지 않는다.
2. 러너 운영자는 `awaiting_pages_evidence`가 출력된 뒤 동일 후보와 버전으로 승인된 `console-demo-pages.yml`을 실행한다. 훈련은 최대 30분간 격리 서버 포트를 매초 확인하며 기다린다. 호스트와 러너 시계는 UTC 기준으로 동기화한다.
3. 게시가 끝나면 GitHub REST 응답 본문 두 개를 별도 위치에 저장한 후 지정 디렉터리로 옮긴다. `job.json`은 `GET /repos/sayaya1090/nerv/actions/jobs/{job_id}`, `commit.json`은 게시 직후 `GET /repos/sayaya1090/nerv-demo/commits/gh-pages`의 단일 객체다. 인증 헤더는 저장하지 않는다.
4. `pages_evidence_matched`에서 후보 전체 SHA, 실행·작업 ID, 러너, 게시 구간과 데모 커밋을 확인한다. 작업 전체가 중단 구간 안에 있고 게시 단계 안에 해당 후보의 데모 커밋이 생성되어야 한다. 이후 교체·복원까지 성공하면 `local_drill_passed`의 `pages_evidence_matched`가 true다.

기본 실행은 로컬 정적 파일만 검증한다. 실제 게시 기록을 대조해도 격리 서버 중단만 관측하므로 QA는 원본 실행 링크와 해당 러너가 검증 대상 환경에 속한다는 호스트 기록, 공개 페이지 버전을 별도로 확인한다. 이전 CI 성공이나 로컬 훈련만으로 게시 독립성을 통과 처리하지 않는다.

### 9.1 GitHub Actions 등 외부 CI에서 HMAC 서명 웹훅으로 케이스 생성 트리거

별도 콘솔 세션 토큰 없이도, 커넥터(`[integrations.<name>]`)에 설정된 `webhook_secret_env`의 HMAC-SHA256 서명만으로 케이스를 생성하고 자율 수행을 시작할 수 있습니다.

- **엔드포인트**: `POST /webhooks/<connector-name>/cases` (또는 `POST /webhooks/<connector-name>` + 헤더 `X-Nerv-Event: case.create`)
- **인증 및 방어**:
  - `X-Nerv-Signature-256: sha256=<hex>` (또는 `X-Hub-Signature-256`) 상수 시간 검증 (`webhook_secret_env` 미설정 시 fail-closed 거절)
  - 선택 헤더 `X-Nerv-Timestamp`(±300초 윈도우), `X-Nerv-Delivery`(영속 리플레이 방지)
  - 커넥터에 연결되지 않은 `workspace_id` 또는 커넥터와 다른 `zone` 요청은 `403 Forbidden`으로 차단
- **요청 JSON 필드**:
  - `goal` *(필수)*: 케이스 목표
  - `details` *(선택)*: 상세 요구사항/실패 로그
  - `workspace_id` *(선택)*: 커넥터가 단일 워크스페이스에 속한 경우 생략 시 자동 해석
  - `zone` *(선택)*: 생략 시 커넥터 기본 구역 적용 (다른 구역 지정 불가)
  - `assigned_seat` *(선택)*: 생략 시 워크스페이스 내 활성 에이전트 자동 추천 배속
  - `auto_investigate` *(선택, 기본 `true`)*: `true`이면 케이스 생성 즉시 자율 수행(또는 좌석 대기열 적재) 시작
  - `external_ref` *(선택)*: GitHub Actions 실행 URL 또는 커밋 SHA 등 외부 참조
  - `idempotency_key` *(선택)*: 동일 키 재호출 시 중복 생성하지 않고 기존 케이스를 `200 OK`(`created: false`)로 반환

```yaml
- name: Trigger NERV case on failure
  if: failure()
  env:
    NERV_WEBHOOK_URL: http://127.0.0.1:8080/webhooks/github-nerv/cases
    NERV_WEBHOOK_SECRET: ${{ secrets.NERV_WEBHOOK_SECRET }}
  run: |
    PAYLOAD=$(jq -nc \
      --arg goal "CI 실패 분석: ${{ github.workflow }} #${{ github.run_number }}" \
      --arg details "Run: ${{ github.server_url }}/${{ github.repository }}/actions/runs/${{ github.run_id }}\nSHA: ${{ github.sha }}" \
      --arg ref "${{ github.server_url }}/${{ github.repository }}/actions/runs/${{ github.run_id }}" \
      --arg idem "gha-${{ github.run_id }}-${{ github.run_attempt }}" \
      '{goal:$goal, details:$details, external_ref:$ref, idempotency_key:$idem, auto_investigate:true}')
    SIG="sha256=$(printf '%s' "$PAYLOAD" | openssl dgst -sha256 -hmac "$NERV_WEBHOOK_SECRET" -hex | awk '{print $NF}')"
    TS="$(date +%s)"
    curl -fsS -X POST "$NERV_WEBHOOK_URL" \
      -H "Content-Type: application/json" \
      -H "X-Nerv-Signature-256: $SIG" \
      -H "X-Nerv-Timestamp: $TS" \
      -H "X-Nerv-Delivery: gha-${{ github.run_id }}-${{ github.run_attempt }}" \
      -d "$PAYLOAD"
```

---

### #1299 · 루틴이 자동으로 중지됐을 때

업무 루틴의 실패 원인은 해당 실행 이력에서 확인한다. **설정 → 핵심 정책**(`/settings`)의 **진단 실행 / Run diagnostics**은 노드 환경을 검사한다. 스케줄러의 **즉시 실행 / Run now**은 해당 백그라운드 작업을 시작하므로 업무 루틴을 재개하는 용도로 사용하지 않는다. 워크스페이스에서는 스케줄러 상태가 제공될 때 패널이 표시되며, 즉시 실행에는 스케줄러 관리 권한 또는 워크스페이스 관리자 권한이 필요하다.

**업무 → 루틴**(`/work/routines`)에서 **자동 일시 중지 / Auto-paused** 표시를 확인한다. 연속 실패 한도(`max_consecutive_errors`, 기본 3회)에 도달하면 `enabled=false`, `auto_paused=true`, `last_status=paused`가 되고 다음 실행 시각이 비워진다. 한도 전의 `backoff`는 재시도 대기다.

1. **실행 이력**(`/work/runs`)에서 루틴과 실패 시각으로 실행을 찾는다. 정제된 오류의 단계·코드·조치와 실행 ID를 대조한다. 진단 레코드의 `retry_count`는 이번 실행 전의 실패 횟수다.
2. 예를 들어 `codex_startup / endpoint_missing`은 모델 요청 전에 실패했다. 해당 open 프로필에 Responses 엔드포인트와 인증 참조가 있는지 점검한다. secure 인증을 복사하지 않는다. 조사 기록에는 원문 stderr, 응답 본문, 프롬프트와 인증값을 넣지 않는다.
3. 원인을 수정한 뒤 권한 있는 관리자가 루틴을 다시 활성화한다. 다음 실행 시각과 새 실행 ID의 결과를 확인한다. 설정 저장만으로 정상 복구를 판정하지 않는다.

## 10. 자율 수행 복구·스트림 관측 및 릴리즈 캐시 운영 (`v0.10.19`~`v0.10.23`)

- **자율 수행 중단·시간 초과 시 자동 체크포인트 복구 (`CASE-166`)**:
  - 자율 수행이 시간 예산 초과나 서버 재기동/중단으로 멈추면 `checkpointDirtyWorkCell`이 작업트리의 변경분을 자동 커밋하고 `ledger.CellCheckpoint`를 남깁니다. 재개 시 동일 체크포인트에서 이어서 진행되며, 미통합 체크포인트가 남아 있으면 변경 없음 `verified` 처리가 차단되므로 코드 변경이 워크트리에 고립되는 장애를 예방합니다.
- **Magi 샌드박스 내장 툴 격리 (`CASE-168`)**:
  - NERV가 Magi 하네스를 기동할 때 샌드박스 `.magi-cfg/config.toml`에 `disabled_tools`(`todowrite`, `schedule`, `label`, `mermaid`; 읽기 전용 턴의 쓰기 툴; `secure` 구역의 `webfetch`/`websearch`)를 자동 병합합니다. 호스트 `config.toml`에 운영자가 지정한 `disabled_tools` 항목이 있더라도 대소문자 무시 병합으로 보존됩니다.
- **실시간 도크 관측성 및 턴 중간 컨텍스트 게이지 (`CASE-170`, `171`, `174`, `175`, `176`, `177`, `179`)**:
  - 5개 하네스의 컨텍스트 압축(`[compaction:start|done]`, `ActiveRunInfo.Compacting`), 서브에이전트(`[subagent:start|done|fail]`), 추론(`[thinking]`), 도구 실패(`[tool:fail]`), 2,048B 툴콜 파라미터(시크릿 마스킹 포함, Magi `tool.started` 중복 억제)와 스텝별 실시간 사용량(`liveUsageTracker`)이 턴 도중 실시간 도크와 케이스 타임라인에 반영됩니다.
- **릴리즈 스테이지 카드 무깜빡임 캐시 운용 (`CASE-178`)**:
  - `invalidateReleaseExternalCache`는 캐시 삭제 대신 만료 표시(`FetchedAt = time.Time{}`)로 stale-while-revalidate를 유지하고, `watchReleaseTests`는 최신 CI 리포트를 `updateReleaseExternalCIReport`로 인플레이스 반영하므로 `nerv-staging` 등 릴리즈 스테이지 카드가 `대기 ↔ 통과`로 깜빡이지 않습니다.

---

### 운영 안정화 관측 (CASE-NERV-1054)

관측은 참고용이다. 보안 구역에서 현재 후보의 자체 배포 상세와 `nerv_release_overview(release_id=...)`의 `soak`에서 확인한다. 별도 안정화 마일스톤 없이도 가장 최근에 확인된 자체 배포 시각을 사용한다. 기존 `post-prod-soak`이 있으면 같은 단계의 자체 배포만 연결하고 안정화 상세에도 표시한다. `advisory=true`인 관측은 필수 조건을 추가하거나 체크리스트와 판정을 변경하지 않는다. 측정할 수 없는 값은 미확인으로 남긴다.

- `instance`, `sha`, `started`, 자체 배포 완료 시각 `since`와 실제 UTC 구간 `from`~`to`를 함께 기록한다. 10초마다 표본을 수집하고 최근 한 시간을 보관한다. 최초 표본 이전과 마지막 표본 이후는 관측 범위에서 제외한다. 20초 초과 공백, 보존 범위 초과, 재시작 등은 `gaps`를 확인한다. 프로세스 변경 시 이전 구간의 상세 통계는 사라진다. 상태 디렉터리의 `soak-starts.json`에는 최근 64회 시작 시각만 남긴다. 재시작 횟수가 불명확하면 `restarts`는 null이다.
- `candidate_sha`는 해당 단계와 저장소에서 선택한 후보이고 `sha`는 실행 중인 서버의 커밋이다. 후보를 하나로 특정할 수 없거나 두 값이 다르면 통계를 연결하지 않는다. 조회 시각보다 늦은 표본은 제외하고 `interval_gap`으로 표시한다.
- RSS는 macOS(cgo)의 자기 프로세스 Mach 정보 또는 Linux의 `/proc/self/statm`에서 읽는다. `samples`는 유효 RSS 표본 수다. 누락 시 `rss_missing`을 확인하고 제공되는 환경에서 다시 측정한다. 대시보드의 처음·마지막·최대 값은 유효 표본 기준이다.
- WS는 콘솔 연결, SSE는 같은 프로세스의 A2A·Antigravity 응답 전송을 집계한다. 외부 서비스나 별도 프로세스의 연결은 집계하지 않는다. `observed`는 구간 시작 시 활성 연결과 이후 새 연결의 합이다. 0이면 표본이 없으며 통계 필드 자체가 없으면 구간이 성립하지 않았다. 전송 실패는 비정상 종료와 중복될 수 있다. HTTP 또는 Unix 소켓으로 수신하는 서버는 `tls`를 생략한다. 외부 프록시에서 종료한 TLS는 관측할 수 없다. TLS 협상 오류만으로는 요청 경로나 사용자 영향을 알 수 없다.
- 기존 `post-prod-soak`에서 인증 콘솔 검증을 수행한 경우에만 QA가 선택적으로 `nerv_release_update_milestone`에 `evidence_name=authenticated-console-smoke`, `evidence_value=<후보 전체 SHA>/<실행 ID>`를 함께 제출한다. 실행 ID에는 영문·숫자·점·밑줄·하이픈만 사용한다. 원문이나 인증정보를 첨부하지 않는다. `authenticated_console_smoke`에는 현재 후보에 맞는 마지막 유효 참조만 표시한다. 이 참조는 실제 브라우저 기록과 별도로 대조한다.

## 11. 클러스터 업그레이드 동기화 및 외부 커넥터 MCP 운영 (`v0.10.x`)

- **클러스터 피어 실시간 상태·버전 프로브 및 업그레이드 동기화 (`/settings`, `GET /api/peers`, `GET/PUT/POST /api/peers/upgrade`)**:
  - 등록된 원격 피어에 mTLS 기반 병렬 헬스·버전 프로브(`/api/a2a/card`)를 수행해 각 노드의 `online`/`offline` 상태, 응답 지연(`latency_ms`), 마지막 검사 시각(`checked_at`), 실행 `version`·`commit_sha`를 실시간으로 점검합니다.
  - 공식 또는 사내 미러 릴리즈 피드 URL(`PUT /api/peers/upgrade/config`)을 설정해 수동 업그레이드를 트리거할 수 있으며, 승인 기반 단일 정본 스테이징 동기화와 피드에 존재하지 않는 릴리즈 요청 자동 취소 정책을 적용합니다.
  - 피어 노드는 `[upgrade] auto_sync = true` 백그라운드 폴러(`StartPeerUpgradePoller`) 또는 수동 `POST /api/peers/upgrade/sync`로 코디네이터 mTLS 엔드포인트(`GET /api/peers/upgrade/staged`, `GET /api/peers/upgrade/{id}/artifact`, `POST /api/peers/upgrade/{id}/ack`)와 통신해 `PullAndVerifyFromCoordinator` 검증·원자적 바이너리 교체(`.prev` 백업)·ACK 완료 및 자동 스테이징 정리를 수행합니다.
- **GitLab 커넥터 GitHub 동급 운영 및 컴패니언 MCP 도구**:
  - GitLab 커넥터는 이슈 생성·수정·댓글, MR 상세 조회·리뷰(`nerv_gitlab_issue_comment`, `nerv_gitlab_issue_update`, `nerv_gitlab_mr_inspect`, `nerv_gitlab_mr_review`), `/releases` 릴리즈 MR 원클릭 병합(`MergePullRequest`) 및 머지 후 브랜치 삭제(`DeleteBranch`), 실패한 GitLab CI Job trace 로그 자동 수집(`FetchRunFailureLog`)을 지원합니다.
- **Confluence · Prometheus 컴패니언 MCP 도구**:
  - 토큰을 NERV 서버 내부에 격리하고 워크스페이스·보안 구역 스코프를 강제한 상태에서 컴패니언이 `nerv_confluence_search`, `nerv_confluence_read`, `nerv_confluence_publish`(쓰기·`allow_outbound_push` 스코프)와 `nerv_prometheus_query`(읽기 전용 PromQL 조회)를 직접 호출할 수 있습니다.
- **프로비저닝 위자드 클러스터 합류 (`/setup`, `/workspaces/new?mode=join`)**:
  - 초기 부트스트랩뿐 아니라 이미 프로비저닝된 노드에서도 `/workspaces/new?mode=join`으로 초대 키 자동 파싱, 로컬 저장소·컴패니언 일괄 등록, 원격 공개 및 사전 검증(Dry-Run)을 일괄 수행할 수 있습니다.

---

## 12. 통합 스케줄러(컴패니언 자율 루틴), 릴리즈 자동 Merge 및 노드/워크스페이스 분리 운영 (`v0.10.68+`)

- **통합 스케줄러 및 컴패니언 자율 루틴 (`#423`)**:
  - 백그라운드 `Scheduler`(`internal/app/scheduler.go`, `companion_routines.go`)는 기존 시스템 잡(`connector_sync`, `stale_triage`, `idle_dream`)과 컴패니언 자율 루틴(`companion-routines.json`)을 하나의 레지스트리에서 통합 관리합니다.
  - **역할 경계**: REST API가 있는 정형 데이터 동기화(이슈·PR·CI·정본 문서)는 LLM 토큰을 쓰지 않는 `connector_sync`가 전담하며, 컴패니언 자율 루틴은 비정형 탐색·비교·종합 분석 결과를 `/hub` 산출물(`artifact_uri`)로 주기 발행하는 용도로 사용합니다.
  - **주기 및 가드레일**: 표준 5필드 Cron(`0 9 * * 1,4`, `*/15 * * * *`) 또는 간격(`24h`, `7d`)을 지원합니다. 대상 컴패니언의 보안 구역(`open`/`secure`)에서만 직전 `/hub` 산출물을 읽어 변화점(diff) 중심으로 발행하도록 유도하며, 동시 중복 실행 락(`inFlight`)과 연속 실패 임계치(`max_consecutive_errors`, 기본 3회) 도달 시 자동 일시정지(`AutoPaused`)가 동작합니다.
  - **운영 화면**: `/agents`의 `#scheduler-panel`에서 생성·편집·토글·삭제·즉시 실행(`POST /api/scheduler/routines/{id}/run`)을 일괄 관리하며, `/companions/<id>?tab=work&view=routines`에서 담당 루틴을 조회한다. 권한이 있으면 루틴 상세의 편집 링크로 `/agents?seat=<id>&edit_routine=<routine-id>`를 연다.
- **릴리즈 생성 시 포함 케이스 PR 자동 Merge (`#426`)**:
  - `POST /api/releases`는 기본적으로 `auto_merge_prs: true`(명시적 `false` 시 비활성화, 기본 방식 `squash`)로 동작하며, `PlanRelease` 직후 충돌 없는 열린 PR을 일괄 Merge(브랜치 삭제 포함)하고 최신 `main` HEAD로 `candidate_sha`를 갱신한 뒤 스테이지 CI/테스트를 1회 트리거합니다.
  - 일부 PR에 병합 충돌이나 Draft 상태가 있더라도 릴리즈 생성은 실패시키지 않고 응답의 `auto_merge_result`에 충돌/건너뜀 PR 목록을 반환하므로, 운영자는 릴리즈 상세에서 바로 충돌 해결(`ResolveCasePRConflict`)을 진행할 수 있습니다.
- **노드 전역 관리 vs 워크스페이스 작업 분리 (`#427`)**:
  - 좌측 하단 `#open-node-admin`(`노드 관리`)은 보안 등급·커넥터·원격 피어·클러스터 업그레이드·계정·환경 진단 등 노드 전역 설정으로 즉시 전환하며, 상단 `#scope-context-badge`에서 현재 컨텍스트(`노드 전역 관리` vs `워크스페이스 · <이름>`)를 항상 확인할 수 있습니다.
- **CLI 서브커맨드 모듈 구조 (`#429`)**:
  - `cmd/nerv`는 `main.go`(부트스트랩·상태·진단), `cmd_seat.go`(컴패니언·런타임), `cmd_case.go`(케이스·허브·Pact·이슈), `cmd_release.go`(릴리즈·동기화·결정·사용량)로 분리되어 유지보수됩니다.

### open Codex 리서처 루틴의 인증과 복구

수동 실행과 예약 실행 모두 루틴의 구역과 담당 컴패니언을 조회하고, 실행 시점의 `endpoint_profile` 이름을 현재 설정에서 찾습니다. 같은 이름의 프로필이 없으면 실패합니다. `endpoint_missing`만으로 운영 설정이 비어 있었는지, 등록한 프로필이 실행기에 전달되지 않았는지는 알 수 없습니다. 루틴의 컴패니언 ID·구역, 컴패니언의 프로필 이름, 해당 노드가 로드한 프로필의 이름·구역·인증 방식을 순서대로 대조하세요. 인증값은 수집하지 마세요.

#### 내장 연결

[Codex 인증](https://developers.openai.com/codex/auth/)과 [App Server](https://developers.openai.com/codex/app-server/)의 관리형 ChatGPT 로그인만 사용합니다. App Server 인증은 상업용 또는 호스팅 서비스에서 사용할 수 없습니다. 해당 환경에서는 이 프로필을 구성하지 마세요. OpenAI는 새 통합에 Sign in with ChatGPT를 권장합니다. [비대화형 실행 지침](https://developers.openai.com/codex/noninteractive/)에 따라 계정 소유자가 승인한 신뢰된 비공개 환경에 한정합니다. 공개 저장소의 CI, 다중 사용자 계정 공유, 범용 HTTP 중계, OAuth 토큰 추출, 공용 로그인 재사용을 지원하지 않습니다. 계정과 조직의 기기 로그인 허용 여부 및 구독 정책을 먼저 확인하세요. [모델 지원 범위](https://developers.openai.com/codex/models/)는 계정, 조직 설정과 클라이언트에 따라 달라집니다. 구독 한도와 실제 모델 접근 권한은 공급자가 결정합니다.

1. 로컬 노드에서 OS 샌드박스와 open 구역을 허용하고, 신뢰하는 공식 `codex` 실행 파일만 서비스 PATH에 둡니다. 관리자 제공 바이너리 외의 프로그램을 이 경로에 두지 마세요. CLI 0.180.0 스키마를 기준으로 합니다. 실험적 `isolatedDynamicTools`와 읽기 전용·네트워크 차단 응답이 없으면 모델 턴을 보내지 않습니다. 일반 실행기, A2A, 저장소 수정, 셸과 임의 MCP 호출은 지원하지 않습니다.
2. secure 노드 관리자 설정에서 **모델 연결 프로필 추가**로 `auth_mode=open_codex_managed`, 구역 `open`, 실행기 `codex`, 보안 구역 승인 끄기, 기본 URL과 인증 환경변수 비우기, 계정에서 사용할 모델을 설정합니다. 허용 도메인에는 `chatgpt.com`과 조사 대상 호스트를 각각 명시합니다. 콘솔에서 저장하고 해당 워크스페이스의 open 컴패니언에 같은 프로필과 모델을 할당합니다.
3. **open 구역 관리형 Codex 개인 계정 인증**에 워크스페이스 ID, 컴패니언 ID, 프로필 이름, 모델을 입력합니다. **1. 기기 로그인 시작**을 누르고 계정 소유자가 https://auth.openai.com/codex/device 에서 일회용 코드를 입력합니다. 코드와 화면을 공유하지 마세요. **2. 인증·모델 테스트**는 `account/read`와 `model/list`를 확인합니다. 계정에 노출된 모델과 선언한 모델이 일치해야 합니다. 테스트와 승인 시 모델 요청 없이 임시 스레드에서 도구 격리와 네트워크 차단을 확인합니다. 실제 모델 요청의 성공을 보증하지 않습니다. **3. 승인**으로 테스트한 범위만 허용합니다. 인증 실패나 프로필 변경 후에는 해당 연결을 해제하고 다시 연결합니다.
4. **연결 해제**는 원래 네 입력값을 사용합니다. 좌석 삭제 뒤에도 가능합니다. 해당 코디네이터에서 실행을 취소하고 로컬 승인과 전용 CLI 홈을 제거합니다. 계정 전체 세션의 원격 철회가 필요하면 공급자에서도 처리합니다. 동일 상태 디렉터리는 한 코디네이터에서만 사용합니다. `open-codex-private`은 서비스 계정 전용이며 백업·로그·작업 셀·공유 볼륨·산출물에서 제외합니다. 기기 인증 직후와 매 실행 시 공식 CLI가 인증을 관리합니다. 서비스 재시작 후에도 같은 상태 디렉터리에서 승인과 계정 일치를 확인합니다.
5. 모델은 매번 새 임시 스레드에서 실행합니다. 조사는 허용한 공개 HTTPS 주소의 GET만 지원합니다. 인증 헤더, 리디렉션, 사설망, 별도 포트, 계정·모델 서비스로의 조사 요청을 허용하지 않습니다. 게시 요청은 해당 루틴의 지정 URI와 컴패니언의 허용 네임스페이스에서 한 번만 처리하고 기존 open 비밀 검사를 적용합니다. 직접 질의에는 게시 권한이 없습니다.

`codex_login_pending`은 진행 중인 연결·실행을 확인한 뒤 다시 테스트합니다. `codex_scope_denied`는 워크스페이스 소속과 프로필·모델·승인 상태를 대조합니다. `codex_model_unsupported`는 계정에서 지원하는 모델을 다시 설정합니다. `codex_domain_denied`는 조사 출처와 허용 목록을 확인합니다. 내장 연결을 사용할 수 없으면 관리자가 별도 Responses 프로필을 명시적으로 선택할 수 있습니다. 자동 전환은 없습니다.

**실행 확인** — 승인된 환경에서 `research/harness/omc-trends`의 기존 버전과 출처를 기록합니다. `ai-oh-my-codemate` 수동 실행의 성공 상태와 새 버전의 `source_routine_run_id`가 실행 ID와 같은지 확인합니다. 자동 중지 해제와 예약 재개는 승인 범위 안에서만 처리합니다. 다음 실제 예약 실행에서 다른 실행 ID와 추가 버전, 출처 일치를 확인합니다. 격리 테스트와 인증·모델 테스트는 이 결과를 대신할 수 없습니다.

#### 기존 외부 인증 서비스

[공식 로그인 안내](https://developers.openai.com/codex/auth)와 [비대화형 실행](https://developers.openai.com/codex/noninteractive)에 따르면 최초 ChatGPT 로그인은 사용자 인증이 필요하고 이후 CLI가 저장된 로그인을 재사용할 수 있습니다. open 루틴에서는 호스트 로그인 파일 복사와 호스트 `codex_oauth`를 허용하지 않습니다. **이미 ChatGPT 인증을 관리하는 open 전용 서비스가 있는 경우** [App Server](https://developers.openai.com/codex/app-server)의 실험적 `chatgptAuthTokens` 방식으로 연결할 수 있습니다. Codex CLI 0.180.0에서 프로토콜을 확인했습니다. 구독에서 해당 모델을 사용할 수 있어야 합니다.

1. 관리자가 별도 인증 서비스에서 open 계정의 최초 로그인과 컴패니언·프로필 연결을 승인합니다. 외부 방식에서는 NERV가 아래 소켓의 클라이언트로 동작합니다. 일반 `codex login`만으로 이 소켓이 생성되지는 않습니다. 서비스가 없으면 별도 Responses 프로필과 명시적인 `auth_env`를 선택할 수 있습니다. 구독 실패 시 API 키로 자동 전환하지 않습니다.
2. 코디네이터에만 `NERV_OPEN_CODEX_BROKER_SOCKET`을 설정합니다. 심볼릭 링크가 없는 절대 경로, 코디네이터와 같은 UID 소유의 전용 디렉터리(0700)와 Unix 소켓을 사용합니다. 작업 디렉터리·세션 홈 밖에 두세요. 매 연결에서 JSON 한 줄로 `{"zone":"open","profile":"omc-open","seat_id":"harness-researcher","refresh":false}`를 보냅니다. 서비스는 이 조합의 승인과 유효기간을 확인하고 `status=chatgpt`, `accessToken`(단기 JWT), `chatgptAccountId`, `expiresAt`(Unix 초)을 JSON 객체로 반환합니다. 실패 시 `status`만 `missing`, `expired`, `revoked` 중 하나로 반환합니다. 5초 내 32 KiB 이하로 응답하세요. 요청·응답 본문을 기록하지 마세요.
3. 노드의 **모델 엔드포인트 프로필**에서 아래처럼 설정합니다. 필요한 조사 도메인은 별도 검토 후 허용 목록에 추가하세요. 컴패니언의 실행기를 `codex`, 구역을 `open`, `endpoint_profile`을 `omc-open`으로 명시합니다. OS 샌드박스가 켜진 로컬 상주 app-server가 필요합니다. 원격 A2A 및 일회성 실행은 지원하지 않습니다.

```toml
[endpoints.omc-open]
zone = "open"
harnesses = ["codex"]
auth_mode = "open_codex_chatgpt"
fallback_model = "gpt-5" # 예시. 구독에서 지원하는 컴패니언 모델명으로 교체
allowed_domains = ["chatgpt.com"]
approved_for_secure = false
capabilities = ["web_egress"]
```

4. 최초 스레드 생성 전과 각 턴 직전에 연결을 확인합니다. App Server가 인증 갱신을 요청하면 같은 계정으로 `refresh=true`를 보내 새 토큰을 받습니다. 연결 해제는 인증 서비스에서 처리합니다. 즉시 중단이 필요하면 실행 중인 작업도 중단하세요.
5. 승인된 open 환경에서 기존 산출물 버전을 기록하고 수동 실행의 성공 상태와 새 버전의 원본 실행 ID를 대조하세요. 자동 중지된 루틴은 원인 조치 후 다시 활성화하고 다음 예약 시각에 다른 실행 ID와 추가 버전이 생기는지 확인하세요. 격리 테스트에서 사용하는 `ai-oh-my-codemate`와 `research/harness/omc-trends`는 예시입니다.

| 진단 코드 | 확인할 사항 |
|---|---|
| `endpoint_missing`, `endpoint_invalid` | 프로필 연결과 Responses URL 형식 |
| `domain_denied` | 실제 호스트와 허용 도메인 일치 여부. 구독에는 `chatgpt.com` 필수 |
| `subscription_missing`, `broker_unavailable` | 전용 소켓 설정과 서비스 상태·소유자·권한, 컴패니언 연결 |
| `auth_expired`, `auth_revoked` | 각각 인증 갱신 또는 운영자의 재연결 승인 |
| `auth_unsupported` | 실행기·구역·인증 방식 조합과 CLI 프로토콜 지원 여부 |
| `auth_missing`, `auth_denied` | 명시한 인증 환경변수 유무 또는 제공자의 401·403 응답. 응답 코드만으로 만료를 단정하지 않음 |
| `sqlite_open_failed`, `sqlite_init_failed` | 인증과 별도로 격리 홈의 DB 권한과 저장 공간 확인 |

## 13. 업무 조회 전환과 복구

### 적용 순서

1. 배포 전 처리 중인 실행과 예약 시각을 기록합니다. 쓰기와 스케줄러를 멈춘 일관된 시점에 상태 디렉터리를 구역별로 백업합니다. 케이스 이벤트, `case-outputs`, `companion-routines.json`, `routine-runs.json`과 허브 버전을 포함합니다. 백업은 원래 구역 안에서 보관합니다.
2. 스테이징에서 [업무 조회 계약](CONTRACTS.md)의 서버를 먼저 적용합니다. 기존 ID와 이벤트를 그대로 읽으며 과거 기록에 현재 모델이나 최근 RRUN을 써넣지 않습니다. 같은 저장소를 쓰는 스케줄러는 한 개만 기동합니다. 실행 중 재시작된 루틴은 중단 상태와 외부 반영 여부를 확인한 뒤 운영자가 재개합니다.
3. 기존 콘솔에서 조회를 확인한 뒤 새 콘솔을 적용합니다. `/cases/{id}`는 `/work/cases/{id}`, `/routines?run=RRUN-…`은 해당 실행 상세로 연결합니다. `/routines`는 루틴 실행 이력으로 연결합니다. 외부 링크의 쿼리와 앵커, 허브 문서 버전, 뒤로가기 및 새로고침을 확인합니다. `/api/work`가 404일 때만 구형 조회를 사용합니다. 401·403에서는 인증 및 소속을 점검합니다.
4. 같은 사용자·워크스페이스·구역과 고정된 관측 시점으로 아래 검사를 반복한 후 운영에 적용합니다. 기존 경로와 읽기 API는 유지합니다.

### 이상 감지

- `/api/cases`와 `/api/scheduler/routines`의 접근 가능한 정의 집합을 `/api/work-items`의 모든 페이지와 비교합니다. 유형과 원본 ID를 함께 사용합니다. 미지정 워크스페이스의 과거 루틴은 좌석 소속을 확인합니다.
- 케이스의 최근 출력은 일부 이력만 포함합니다. 전체 대조에는 보존된 출력과 활성 실행, `/api/routines/runs` 전체 페이지를 사용합니다. `/api/work-items/{id}/runs`의 유형·원본 ID·실행 ID별 상태, 토큰, 비용, 산출물 URI·버전을 비교합니다. 같은 실행의 종료 기록이 활성 기록보다 우선합니다. 구 API의 숫자 오프셋과 새 API의 커서는 각각의 응답에서 가져옵니다.
- 재시작 전후 실행 누락·중복, 비용 차이, 잘못된 파생 링크, 권한 밖의 건수나 상세 노출이 한 건이라도 있으면 전환을 중지합니다. 공개 구역에서는 비공개 ID를 로그에 복사하지 않습니다. 권한 문제는 해당 경로를 차단하고 원래 구역에서 조사합니다.

### 복구

화면 문제는 직전 콘솔 번들을 복원하고 캐시를 갱신한 뒤 기존 링크를 재확인합니다. 실행이나 저장 이상은 신규 호출과 예약을 먼저 중지하고 현재 상태와 오류 시점을 별도 보존합니다. 직전 서버와 콘솔을 함께 복원하고 격리된 복제본에서 읽기 대조를 반복합니다. 구 서버가 새 필드를 지울 수 있으므로 검증 전 쓰기를 재개하지 않습니다. 백업 이후의 이벤트와 이미 발행한 산출물을 대조해 중복 실행을 방지합니다. 운영 원장을 과거 백업으로 일괄 덮어쓰지 않습니다. 범위·건수·이력 확인 후 단일 스케줄러와 쓰기를 재개합니다.

## 14. 발행 버전 잠금과 태그 충돌 복구

- 태그 게시 작업이 있는 계획은 운영 승인 요청과 운영 배포 직전에 승인된 커넥터로 원격 태그를 새로 조회한다. 조회 화면의 캐시는 실행 근거로 사용하지 않는다. 주석 태그는 최종 커밋까지 역참조한다. 후보 전체 SHA가 일치하거나 읽기 권한을 확인한 뒤 정확한 ref가 없을 때만 진행한다. 이미 관측해 고정한 태그가 사라지면 게시 이력을 먼저 확인한다.
- 단일 404, 권한 거부, 호출 제한, 시간 초과, 불완전한 응답은 부재의 근거가 될 수 없다. 워크스페이스 연결, 승인 저장소, Contents 읽기 권한과 API 제한을 확인하고 같은 후보로 다시 조회한다. 같은 단계에 자체 배포가 있으면 현재 후보의 재시작 점검 통과 후 게시 직전에 다시 검사한다.
- 충돌 시 영수증 ID와 배포 SHA, 태그 객체 및 역참조 SHA, 실행 ID와 관측 시각을 회고에 남긴다. 기존 태그를 삭제하거나 옮기지 않는다. 실패 카드를 종료해도 검증 실패는 유지한다. 같은 버전의 수정 케이스를 반복 생성하거나 면제로 우회하지 않는다.
- 발행된 계획의 버전, 후보, 포함 케이스·이슈와 고정 PR은 보존한다. 발행 요청 결과가 불확실하면 우선 기존 실행을 대조한다. 추가 작업은 같은 저장소에서 다음 미사용 버전 계획을 선택하거나 새로 등록한 뒤 기존 케이스의 대상 릴리즈를 그 계획으로 지정한다. 기존 케이스 ID로 재시도하면 중복 편입되지 않는다. 기존 계획의 승인과 검증을 새 버전에 승계하지 않는다.

## 15. 릴리즈 이관 후 피어 PR 독립 검증 복구

1. secure 구역에서 `nerv_case_overview`로 부모의 `peer_work`와 `pull_requests`를 대조한다. 피어 요청·기대 결과, 원본 기준과 수정 SHA, 저장소와 커넥터, 부모 PR 번호와 기존 대상 브랜치를 기록한다. 원장과 종료된 자식 케이스를 직접 편집하지 않는다.
2. `nerv_github_pr_inspect`로 실제 HEAD와 병합 SHA를 조회하고 `nerv_release_overview`로 현재 대상과 후보를 확인한다. 릴리즈 귀속 충돌은 먼저 해소한다. PR이 연결되지 않았으면 원본 체크포인트와 게시 기록을 확인한다. 미병합 PR은 기존 검토와 병합 절차를 따른다.
3. 관리 저장소에서 아래 읽기 전용 명령으로 원본 변경과 후보를 대조한다. 변수에는 대조한 전체 커밋 SHA를 사용한다. 파일명 변경은 삭제와 추가 양쪽을 검사한다. squash에서는 HEAD가 병합 커밋의 조상이 아닐 수 있다.

```sh
git merge-base --is-ancestor "$merge" "$candidate"
git diff --raw --no-abbrev --no-renames "$revision" "$edit"
git diff --raw --no-abbrev --no-renames "$merge^1" "$merge"
git diff --raw --no-abbrev --no-renames "$edit" "$candidate"
```

4. 원본 경로가 병합 시 변경됐고 PR HEAD·병합본·현재 후보에서 원본 수정과 같은 내용과 모드를 유지하는지 확인한다. 되돌림 이후 다시 포함된 경우에도 독립 검증이 필요하다. 후속 수정으로 내용이 달라졌다면 새 범위를 검토하고 필요한 수정만 별도 이관한다. 과거 파일을 덮어쓰거나 이전 PR을 재게시하지 않는다.
5. 배정과 권한을 확인한 뒤 기존 부모 케이스를 명시적으로 재개한다. 하네스는 병합이 확인된 경우 현재 후보의 격리 셀에서 피어 요청만 검증한다. `publication.recovery`의 릴리즈·후보·HEAD·병합 SHA·경로 목록 해시와 `review_run`에 연결된 검증 기록을 대조한다. `non_ancestral_head`는 HEAD가 병합본의 조상이 아닌 경우이고 `last_path_change`는 병합 후 같은 경로에 변경이 있을 때의 기록이다.
6. `blocker`가 있으면 수신함 안내에 따라 연결, 후보 또는 검증 실패 원인을 해소한다. 검증 중 PR·후보·원장이 바뀌면 기존 결과를 폐기한다. 동일 입력의 성공·실패를 반복 실행하지 않는다. 피어 검증 통과 후에도 부모 전체 인수, 릴리즈 승인과 배포 검증은 각각 필요하다.

### 같은 릴리즈에서 부모 PR이 열린 채 후보가 전진한 경우

- 같은 브랜치의 과거 병합 PR을 제외하고 `publication.pr_number`로 부모의 연결 기록과 원격 PR을 찾는다. 커넥터·저장소·양쪽 브랜치·HEAD가 일치해야 한다. 푸시 응답이나 원장 기록이 누락되면 기존 연결의 HEAD가 `open_prior_head`와 같고 원격 HEAD가 독립 검증을 통과한 `open_verified_head`와 같은 경우에만 해당 게시를 복구한다. 이외의 원격 변경은 게시 이력과 연결부터 확인한다.
- 부모 작업을 재개하면 하네스가 최신 후보에 기존 체크포인트와 열린 PR의 HEAD를 통합한다. 체크포인트에 PR의 이력이 빠져 있으면 파일이 같아도 병합 이력을 남긴다. 충돌과 보호 경로를 확인한 후 같은 작업트리에서 다시 검증하고 새 키로 제출한다. 트리가 같아도 기존 PR HEAD와 최신 후보가 모두 통합 커밋의 조상이어야 한다.
- 후보 변경 시 피어 요청에 대한 격리 검증 결과를 `open_candidate_sha`, `open_prior_head`, `open_verified_head`, `review_run`으로 확인한다. 후보 전진으로 검증이 무효화되면 체크포인트를 보존하고 같은 실행에서 최대 두 번 재통합한다. 기존 PR에는 fast-forward만 허용한다. 원격과 원장에 검증한 HEAD가 연결되기 전에는 부모 완료가 차단된다. 수신함에서 원인을 해소한 뒤 **원인 해소 후 피어 검증 재개**를 선택한다.

## 16. 릴리즈 이관 후 케이스 귀속 확인

복구 전후에는 같은 설치에서 아래 읽기 전용 명령으로 지정한 케이스의 저장값을 대조한다.

```sh
nerv release assignments -snapshot CASE-NERV-1481,CASE-NERV-1483,CASE-NERV-1485,CASE-NERV-1434,CASE-NERV-1435,CASE-NERV-1493
```

`targets`에는 이미 일치하는 케이스와 빈 대상도 표시된다. 지정한 케이스가 하나라도 secure 구역에 없으면 조회가 실패한다. 나머지 secure 케이스의 수(`other_cases`)와 ID 순으로 각 원장 이벤트를 JSON으로 직렬화한 해시(`other_ledger_sha256`)를 함께 비교한다. 전체 조회는 원자적이지 않으므로 다른 기록 작업이 없는 구간에 대조하고, 값이 달라지면 동시 변경을 조사한다. `-snapshot`은 `-apply`와 함께 사용할 수 없고 적용 범위를 제한하지 않는다.

대상 설치의 설정과 `NERV_DATA_DIR`를 확인한 후 `nerv release assignments`로 secure 구역을 조회한다. `scanned`는 검사한 케이스 수이며 `rows`에는 불일치와 이관 후 PR 확인이 필요한 건이 표시된다. `before`와 `after`는 저장된 대상과 예상 대상이다. `blocked`가 있으면 변경하지 않는다. 복수 편입, 명시적 지정, 저장소나 워크스페이스 불일치 등은 먼저 원장을 확인한다.

적용 권한이 있고 변경 목록을 검토했다면 `nerv release assignments -apply <preview>`에 조회 결과의 해시를 전달한다. 누락된 편입 기록을 확인하거나 이전 대상 지정 이후의 제외 기록이 있을 때만 케이스 대상 값을 갱신한다. 활성 계획에서 제외가 확정되고 다른 귀속이 없으면 이전 대상만 비운다. `applied`와 종료 코드를 확인하고 다시 조회한다. 중간 실패나 동시 편집으로 중단되면 새 미리보기에서 남은 건을 재검토한다. 완료 릴리즈, 배포 기록, 작업트리, 체크포인트와 자동 병합 옵션은 변경하지 않는다.

열린 PR의 `base`, `head_sha`, 변경 파일과 후보 SHA 간 비교 결과를 확인한다. 조회가 불가능하거나 비교 결과가 없으면 별도 대조가 필요하다. 이전 브랜치 대상 PR은 필요한 변경분만 새 브랜치로 이관하고 새 후보에서 다시 검증한다. 복구 명령은 PR을 변경하거나 병합하지 않는다.

### 기존 GitHub PR의 케이스 연결 재동기화

PR 대상 변경 후 릴리즈 보고서와 케이스 상세가 다르면 secure 구역의 워크스페이스 관리자가 `POST /api/releases/{releaseID}/resync-pr`로 한 건씩 확인한다. 새 릴리즈에 편입된 케이스의 기존 연결과 GitHub에서 확인한 전체 SHA를 사용한다. 본문 예시는 다음과 같다.

```json
{
  "case_id": "CASE-EXAMPLE",
  "repo": "org/repo",
  "pr_number": 42,
  "head_branch": "nerv/case-example",
  "previous_base_branch": "release/v1.0.1",
  "previous_head_sha": "aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa",
  "expected_head_sha": "bbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbb",
  "candidate_sha": "cccccccccccccccccccccccccccccccccccccccc"
}
```

`previous_*`는 케이스 저장값, `expected_head_sha`는 원격 PR의 head, `candidate_sha`는 새 릴리즈 브랜치의 현재 후보이다. `updated`는 케이스 원장에 연결 기록 한 건을 추가한 결과이고 `unchanged`는 이미 일치하는 결과이다. GitHub, 승인, 고정 SHA는 변경하지 않는다. 재동기화 뒤 해당 후보에서 케이스 검증을 새로 완료해야 자동 병합 검사를 진행할 수 있다.

HTTP 409 응답의 `error`에는 복구 안내가, `reason`에는 아래와 같은 사유 코드가 담긴다.

- `branch_conflict`는 실제 충돌을 해소한 뒤 새 head로 확인한다. `mergeability_unconfirmed`는 GitHub의 병합 가능 여부 계산을 기다린다.
- `remote_refs_inconsistent`는 PR과 브랜치 조회 결과가 다르다. 캐시 지연이나 동시 푸시를 확인하고 다시 조회한다. `remote_revision_changed`는 요청한 SHA와 실시간 값이 다르므로 양쪽 SHA를 다시 확인한다.
- `case_link_changed`, `case_or_release_changed`는 케이스와 릴리즈를 다시 읽어 변경 주체와 대상을 확인한다. `pinned_sha_drift`는 기존 고정 SHA와 다르므로 별도 검토가 필요하다.
