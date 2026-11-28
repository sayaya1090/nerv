# NERV — 종단간 사용자 시나리오

[↑ 프로젝트 README](../README.md) · [← 요구사항 정의서](REQUIREMENTS.md) · [← 핵심 유스케이스](USECASES.md) · [인간 중심 UX 설계 →](UX_DESIGN.md) · [런타임·CLI 운영 가이드 →](OPERATIONS.md) · [웹 콘솔 설계 →](WEB_UI.md)

> **목적.** [USECASES.md](USECASES.md)가 내부 계층과 자동화 테스트(`Test*`)의 1:1 호출 계약을 검증한다면, 이 문서는 **실제 운영자·개발팀 리드·외부 협업자가 빈 저장소(제로베이스)에서 NERV를 처음 세팅하는 날부터 장애 대응·보안 반출·에이전트 페일오버·릴리즈 배포·폐쇄망 운용까지 어떤 순서로 명령어와 웹 콘솔을 다루는지** 시간순으로 기술합니다. 본 문서의 모든 명령어 플래그·파일 경로·설정 키는 `cmd/nerv`, `cmd/nerv-web`, `internal/adapter/config` 구현과 일치합니다.

---

## 0. 시나리오 구성과 등장 역할

### 0.1 등장 역할 정의
- **플랫폼 운영자 (`Operator`)**: 저장소에 NERV를 최초 도입하고 `nerv.toml`(배포 보안 등급, 인가 모델 엔드포인트, 외부 커넥터, 마크다운 볼트)과 기본 직군 좌석(`Seat`)을 구성합니다.
- **개발팀 리드 (`Manager`)**: `.nerv/state/web-session.token`으로 웹 콘솔에 로그인해 `secure`·`open` 양쪽 구역을 열람하며, 결정 수신함(`헌장 비준`, `반출 심사`, `페일오버`, `배포 승인`)의 최종 결정권을 가집니다.
- **외부 협업 담당자 (`Viewer`)**: 마케팅·파트너십 등 비보안 구역 참여자입니다. `.nerv/state/web-open.token`으로만 접속하며, 반출 심사를 통과한 `.public` 산출물과 `open` 구역 현황만 열람할 수 있습니다.
- **도메인 좌석 (`Seat`)**: 내장 9대 표준 직군(`backend-dev`, `frontend-dev`, `architect`, `sre`, `qa-release`, `designer`, `researcher`, `marketer`, `security-auditor`)을 도메인 단위로 배치한 실행 주체입니다(`orders-api`, `orders-qa`, `b2b-marketer` 등). 각 좌석은 독립된 직무 보관함(`RoleDossier`, 상한 `4,096` 토큰)을 가집니다.

### 0.2 전체 시나리오 요약

| ID | 시나리오 명 | 시작 상태 / 배포 등급 | 핵심 검증 포인트 | 주 사용 경로 |
|---|---|---|---|---|
| **S-00** | **제로베이스 도입과 첫 케이스 완주** | 빈 Git 저장소 (`hybrid-zones`) | `nerv init` → `nerv.toml` 등급 고정 → `nerv doctor` → 첫 좌석·허브 부트스트랩 → 콜드 스타트(`Stage 0`) 첫 케이스 병합·회고 | `nerv` CLI + 웹 콘솔 |
| **S-01** | **온콜 성능 장애 수렴부터 경쟁 실행·배포·회고까지** | 운영 중 서비스 (`hybrid-zones`) | 외부 오염 유입 → Vault·Confluence 버전 고정 → `fan_out` 러너 실측 채택 → 런북 버전 드리프트 & 후보 SHA CI 재실행 감지 → 배포 승인 | 웹훅 + 웹 콘솔 + `nerv` CLI |
| **S-02** | **보안(`secure`) 과금 개발과 비보안(`open`) 마케팅 협업** | 혼합 구역 케이스 (`hybrid-zones`) | 스캐너 사전 차단 → 해시 고정 `.public` 반출 승인 → `web-open.token` 열람자의 `secure` 원장·수신함 물리 비가시성 | 웹 콘솔 (`Manager` / `Viewer`) |
| **S-03** | **다중 케이스 쿼터 소진 페일오버와 정체(`AtRisk`) 통제** | 병렬 실행 중 (`vpc-private`) | 쿼터 소진 즉시 재시도 단락 → `RoleDossier` 무손실 3축 전환 → 50% `at_risk` 경보 · 100% 프로세스 그룹(`-pgid`) 회수 → `nerv usage` 감사 | 웹 콘솔 + `nerv seat` / `usage` |
| **S-04** | **프롬프트 인젝션 격리와 출시 직전 외부 이슈 재오픈 차단** | 출시 대기 릴리즈 (`hybrid-zones`) | `nerv-check-strict-extract` 오염 격리, 웹훅 2단계(`in_flight`/`committed`) 재전송 복구, 외부 재오픈 이슈의 배포 관문 자동 잠금 | 웹훅 + `nerv sync` + 웹 콘솔 |
| **S-05** | **폐쇄망(`airgapped`) 단일 바이너리 오프라인 운용** | 외부망 단절 (`airgapped`) | 외부 커넥터·샌드박스 해제 기동 거부(Fail-Closed), 사내 로컬 LLM + 로컬 마크다운 Vault + 단일 모델 계열 명시 검증(`-allow-same-model`) | `nerv` CLI + 로컬 웹 콘솔 |

---

## 1. 시나리오 0 (`S-00`): 제로베이스 시작 — 빈 저장소에서 첫 케이스 종결까지

아직 `.nerv/` 디렉터리도, `nerv.toml`도, 좌석(`Seat`)이나 산출물도 전혀 없는 기존 서비스 Git 저장소(`orders-service`)에 NERV를 처음 설치해 첫 번째 케이스와 릴리즈 성적표를 만들어 내는 과정입니다.

```mermaid
flowchart TD
    Z1["1. 원장·설정 초기화 (nerv init)"] --> Z2["2. 보안 등급·엔드포인트·Vault 설정 (nerv.toml)"]
    Z2 --> Z3["3. 환경·하네스·샌드박스 실측 점검 (nerv doctor)"]
    Z3 --> Z4["4. 도메인 좌석 배치 & 기준 문서 부트스트랩 (seat add / hub publish -bootstrap)"]
    Z4 --> Z5["5. 로컬 웹 콘솔 기동 & 토큰 분리 로그인 (nerv-web)"]
    Z5 --> Z6["6. 콜드 스타트 첫 케이스 조사 · 비준 · 3종 Cell 병합 · 회고 내보내기"]
```

### 단계 1. 바이너리·콘솔 빌드와 원장 초기화 (`Day 0 · 09:00`)
플랫폼 운영자가 NERV 실행 파일과 정적 웹 콘솔 자산을 빌드한 뒤, 대상 서비스 저장소 루트에서 원장을 초기화합니다.

```bash
# NERV 저장소에서 CLI 바이너리와 GWT 웹 콘솔 정적 번들 빌드
make build && make console-build

# 대상 서비스 저장소(예: ../orders-service)로 이동해 원장 초기화
cd ../orders-service
/path/to/nerv/nerv init
```

- **실제 생성 결과**: `.nerv/state` 디렉터리(`0700` 권한) 아래 `ledger/secure/global.jsonl`, `ledger/open/global.jsonl` 빈 원장 구조가 잡히고, 작업 루트에 `0600` 권한의 기본 `nerv.toml`이 생성됩니다([OPERATIONS.md](OPERATIONS.md) §2.1).

### 단계 2. `nerv.toml` 작성과 배포 보안 등급 고정 (`09:10`)
운영자가 조직 환경에 맞춰 `nerv.toml`을 편집합니다. 시크릿 원문은 설정 파일에 적지 않고 환경변수 이름(`auth_env`, `webhook_secret_env`)만 선언합니다.

```toml
deployment_tier = "hybrid-zones"

[endpoints.local-ollama]
zone = "secure"
base_url = "http://127.0.0.1:11434/v1"
fallback_model = "qwen2.5-coder:32b"
approved_for_secure = true

[endpoints.public-cloud]
zone = "open"
base_url = "https://generativelanguage.googleapis.com"
allowed_domains = ["generativelanguage.googleapis.com"]
approved_for_secure = false

[integrations.github]
provider = "github"
repo = "acme/orders-service"
zone = "open"
sync_mode = "envelope_only"
required_workflows = ["ci.yml", "e2e.yml"]
auth_env = "GITHUB_TOKEN"
webhook_secret_env = "GITHUB_WEBHOOK_SECRET"

[vaults.team-notes]
path = "../team-vault"
zone = "secure"
```

설정을 마친 뒤 즉시 `doctor`로 호스트 실행 환경을 점검합니다.

```bash
./nerv doctor
```

- **동작과 안전장치**: `nerv doctor`는 4대 에이전트 하네스(`magi`, `agy`, `claude`, `codex`) 설치 여부와 버전, OS 샌드박스(`sandbox-exec` 또는 `bwrap`) 가용성, `deployment_tier` 규칙 위반 여부를 실측합니다. 최초 서비스 기동 시 `.nerv/state/deployment-tier.json`에 등급이 기록되며, 이후 실수로 `nerv.toml`을 삭제하거나 더 낮은 보안 등급으로 내리면 기동이 거부됩니다.

### 단계 3. 표준 직군 확인과 첫 도메인 좌석(`Seat`) 배치 (`09:20`)
에이전트를 곧바로 케이스에 투입하지 않고, 먼저 내장 9대 직군 프리셋을 확인한 뒤 서비스 도메인에 맞는 좌석을 프로비저닝합니다.

```bash
# 내장 9대 직군 프리셋과 허용 네임스페이스 확인
./nerv archetypes

# 백엔드·QA(secure) 좌석과 마케팅(open) 좌석 배치
./nerv seat add -id orders-api -archetype backend-dev -endpoint local-ollama -delegate claude -ns "services/orders/**"
./nerv seat add -id orders-qa -archetype qa-release -endpoint local-ollama -delegate codex -ns "qa/orders/**"
./nerv seat add -id b2b-marketer -archetype marketer -zone open -endpoint public-cloud -delegate agy -ns "marketing/**"
```

- **차단되는 실수**: 만약 `orders-api`(`secure`)에 `public-cloud`(`approved_for_secure = false`)를 연결하거나 `seat_id`를 직군 이름 그대로(`backend-dev`) 넣으면 각각 `ErrUnapprovedSecureProfile`, 명명 규칙 위반으로 원장 기록 전에 거절됩니다.
- **생성 결과**: 각 좌석의 초기 직무 보관함(`.nerv/state/dossiers/secure/orders-api.json` 등)이 빈 상태로 생성됩니다.

### 단계 4. 초기 아키텍처 기준 문서 부트스트랩 등재 (`09:25`)
제로베이스 상태에서는 공유 산출물 허브가 비어 있습니다. 에이전트가 첫 케이스를 조사할 때 근거로 삼을 초기 서비스 규약을 운영자 부트스트랩(`-bootstrap`)으로 등재합니다.

```bash
./nerv hub publish \
  -uri specs/orders-architecture \
  -title "주문 서비스 도메인 경계 및 DB 접근 규약" \
  -content "모든 주문 상세 조회는 단건 루프 대신 배치 쿼리를 사용하며 외부 결제 키를 로그에 남기지 않는다." \
  -zone secure \
  -bootstrap
```

- **부트스트랩 강제 이유**: 일반 에이전트 산출물은 반드시 `Verify Cell` 검증 관문 영수증이 있어야 정본(`canonical=true`)으로 등재됩니다. 초기 시드 문서만 명시적 `-bootstrap` 플래그(`receipt_id = "operator_bootstrap"`)로 등록할 수 있습니다.

### 단계 5. 웹 운영 콘솔(`nerv-web`) 기동과 관리자 로그인 (`09:30`)
별도 터미널에서 로컬 웹 콘솔 BFF를 띄웁니다.

```bash
/path/to/nerv/nerv-web -addr 127.0.0.1:18180 -static /path/to/nerv/clients/web/ui/build/console
```

1. 서버가 루프백 리스너를 확보한 뒤 `.nerv/state/web-session.token`(관리자용)과 `.nerv/state/web-open.token`(`open` 전용 열람자용) 두 파일을 `0600` 권한으로 발급합니다.
2. 관리자가 브라우저에서 `http://127.0.0.1:18180`을 열고 `web-session.token` 값을 입력해 접속합니다.
3. 좌측 네비게이션 레일(`수신함`, `케이스`, `허브`, `에이전트`, `릴리즈`, `런타임`)과 상단 `실시간 연결` WebSocket(`/api/stream`)이 활성화됩니다. 아까 등록한 3개 좌석은 `에이전트`·`런타임` 화면에, 부트스트랩 문서는 `허브` 화면에 즉시 표시됩니다.

### 단계 6. 콜드 스타트 첫 케이스 개설 · 조사 · 비준 · 병합 (`09:35 ~ 10:05`)
이제 첫 실제 작업인 `CASE-01`을 열어 끝까지 완주합니다.

```bash
# 1) 첫 케이스 개설 (예산 45분 / $2.00)
./nerv case new -id CASE-01 -goal "주문 단건 조회 엔드포인트 입력 검증 누락 수정" -minutes 45 -cost 2.0

# 2) 로컬 Vault에 있던 기존 설계 메모를 참고 문서(reference_only)로 첨부
./nerv doc attach -case CASE-01 -vault team-notes -file adr/001-order-validation.md

# 3) 읽기 전용 격리 셀에서 원인 조사 수행 및 재현 증거 확보
./nerv case investigate \
  -id CASE-01 \
  -seat orders-api \
  -inputs specs/orders-architecture@v1 \
  -question "빈 주문 ID 요청 시 500 응답이 발생하는 경로를 확인하라" \
  -evidence repro_empty_order_id
```

- **콜드 스타트 정직성 (`Stage 0`)**: 제로베이스 첫 실행이므로 축적된 태스크 표본이 5건 미만입니다. 콘솔 케이스 카드에는 허위 완료 예상 시각(몬테카를로 `P50/P85`)이 표시되지 않으며, **잔여 예산 타이머(`45분`)와 관문 통과 수(`0/1`)** 만 정직하게 표시됩니다([ARCHITECTURE.md](ARCHITECTURE.md) §3).
- 이어서 작성된 `pact.json`을 검증·상정하고 콘솔 수신함에서 승인한 뒤 실행합니다:

```bash
# 4) 헌장 정합성 오프라인 검사 및 결정 수신함 상정
./nerv pact check -file pact.json
./nerv pact submit -file pact.json -id dec_ratify_01
```

- 웹 콘솔 좌측 레일 `수신함` 배지가 `1`로 올라갑니다. 관리자가 카드를 검토하고 `(권장)` 승인 버튼을 클릭합니다(또는 CLI에서 `./nerv decide` 실행).

```bash
# 5) 승인된 결정 ID로 헌장 비준 후 3종 격리실(Work -> Verify -> Integration) 실행
./nerv pact ratify -file pact.json -decision dec_ratify_01
./nerv case run -id CASE-01 -branch main

# 6) 종료된 첫 케이스를 Obsidian Vault 회고 노트로 내보내기
./nerv doc export-retro -case CASE-01 -vault team-notes
```

- **첫 완주 결과**: `claude`가 작성한 패치를 다른 모델 계열 검증기(`codex` 등 자동 순환)가 일회용 `Verify Cell`에서 심사하고, `Integration Cell`이 `--no-ff` 병합 후 전체 테스트를 재통과시켜 `main` 브랜치를 전진시킵니다. 동시에 `orders-api`의 `RoleDossier`에 첫 번째 검증 에피소드가 기록되고, `../team-vault/retrospectives/CASE-01.md`에 회고 초안이 생성됩니다. 이후 동일 유형 태스크가 5건 이상 누적되면 그 시점부터 몬테카를로 `P50/P85` 완료 예측(`Stage 2`)이 자동으로 켜집니다.

---

## 2. 시나리오 1 (`S-01`): 온콜 장애 수렴부터 경쟁 실행·후보 SHA CI 검증·배포까지

제로베이스 구축이 끝난 뒤 일상 운영 중 프로덕션 성능 저하 경보가 들어왔을 때의 종단간 흐름입니다.

```mermaid
sequenceDiagram
    participant GH as "GitHub / Alertmanager"
    participant NERV as "NERV (원장 · 격리 실행기)"
    participant Conf as "Confluence / GitHub Actions"
    actor Lead as "개발팀 리드 (웹 콘솔)"

    GH->>NERV: 웹훅 유입 (Issue #142 · p99 480ms 급증)
    NERV->>NERV: external_sourced=true 오염 태깅 · ISS-42 생성
    Lead->>NERV: CASE-11 개설 + Confluence 런북(v12) 고정 첨부
    NERV->>NERV: fan_out=2 경쟁 실행 (runner:go-test@p99_ms:min 실측 비교)
    NERV-->>Lead: 95ms 후보 자동 채택 · deploy_approve 상정 (SHA 7f3a91c)
    Conf-->>NERV: 런북 v13 편집 감지 + SHA 7f3a91c CI 재실행(running) 조회
    NERV-->>Lead: 카드에 "검토한 버전 12 · 현재 버전 13" 및 "CI 재실행 · 진행 중" 표시
    Lead->>NERV: CI passed 전환 확인 → 근거 열람 토큰 발급 → 배포 승인
```

1. **오염 격리 수렴**: GitHub 웹훅(`POST /webhooks/github`) 또는 `./nerv sync pull -connector github`로 들어온 이슈 `#142`는 구역 설정과 무관하게 `external_sourced: true`가 부여되어 `ISS-42`로 등록됩니다. 콘솔 카드 제목 옆에 `↗ GitHub #142` 외부 링크 칩이 함께 표시됩니다.
2. **런북 버전 고정**: `./nerv doc attach -case CASE-11 -decision dec_deploy_REL-01 -confluence wiki -page 983041`로 장애 런북을 연결하면 검토 시점 버전(`12`), `SHA-256`, 본문 발췌문이 케이스 원장(`doc.referenced`)에 박제됩니다.
3. **러너 실측 기반 경쟁 실행 (`fan_out`)**: 성능 개선 태스크에 `fan_out: 2`와 `winner_metric: "runner:go-test@p99_ms:min"`을 지정하면 두 대의원이 각자 격리 워크트리에서 경쟁합니다. 에이전트가 응답 본문에 적은 자기주장 수치는 무시하고 오직 허용목록 러너가 측정한 `p99_ms`(`95ms` 대 `132ms`)만으로 승자를 자동 채택하며, 탈락 브랜치는 즉시 정리됩니다.
4. **승인 직전 변경·재실행 방어**:
   - 승인 전 누군가 Confluence 런북을 고치면 수신함 카드와 케이스 상세 화면에 **`검토한 버전 12 · 현재 버전 13 — 승인 전 원문이 변경되었습니다`** 경고가 즉시 나타납니다. 반면 이미 승인·종결된 과거 케이스의 근거 스냅샷은 사후 문서 편집으로 절대 덮어써지지 않습니다.
   - 릴리스(`REL-2026.12.01`)가 후보 커밋 `7f3a91c`에 묶여 있을 때, 같은 브랜치의 이전 커밋이 통과했더라도 `7f3a91c`에서 필수 워크플로(`ci.yml`, `e2e.yml`) 중 하나가 재실행 중(`in_progress` / `queued`)이면 결정 카드와 릴리스 카드 모두 **`재실행 · 진행 중`** 으로 표시됩니다.
5. **단일 사용 배포 집행**: 모든 워크플로가 `passed`로 바뀌면 관리자가 웹 콘솔에서 `[근거 원문 펼치기]`로 일회용 `evtok_*` 토큰을 활성화해 배포를 승인하고, `./nerv release deploy -id REL-2026.12.01 -sha 7f3a91c`가 원자적 CAS(`AppendGlobalIfSeq`)로 배포 영수증을 소비합니다.

---

## 3. 시나리오 2 (`S-02`): 보안(`secure`) 과금 개편과 비보안(`open`) 마케팅의 혼합 구역 협업

신규 팀 요금제 출시(`CASE-18`)처럼 사내 기밀 코드 수정과 외부 공개용 마케팅 자료 제작이 맞물리는 경우입니다.

1. **사내 원본 작업과 스캐너 1차 검문**: `secure` 좌석 `payments-api`가 내부 과금 사양서(`specs/team-plan-features@v1`)를 발행합니다. 이를 외부 마케터에게 공유하기 위해 `./nerv declass`를 실행할 때 요약문에 AWS 키, 사내 내부 도메인(`.internal`, `.corp`), 절대 파일 경로, 또는 5줄 초과 코드 블록이 남아 있으면 수신함에 올라가기도 전에 스캐너가 종료 코드 `1`(`artifact.declass_rejected`)로 차단합니다.
2. **해시 고정 반출 승인 (`TOCTOU` 차단)**: 스캐너를 통과한 요약문은 수신함에 `declassify` 고위험 안건으로 올라옵니다. 관리자가 담당 좌석 질의창(`참고용 · 승인 근거 아님`)으로 비정형 기밀 포함 여부를 확인한 뒤 승인하면, 서버가 원본과 공개본 양쪽의 `SHA-256` 해시를 재검증하고 `open` 허브에 `specs/team-plan-features.public@v1`을 게시합니다.
3. **열람자(`Viewer`) 세션의 물리적 구역 분리**: 마케터가 `web-open.token`으로 콘솔에 로그인하면 상단 구역 선택기가 `open`으로 잠기고 좌측 네비게이션 레일에서 `수신함` 메뉴가 제거됩니다. WebSocket 스트림(`/api/stream`) 역시 `secure` 이벤트와 `secure` 문서 참조(`doc.*`)를 일절 전송하지 않으므로, 마케터 화면에는 승인된 `.public` 문서와 `open` 좌석 현황만 나타납니다.

---

## 4. 시나리오 3 (`S-03`): 다중 케이스 쿼터 소진 페일오버와 오르막 정체(`AtRisk`) 통제

여러 케이스를 병렬로 돌리는 도중 특정 프로바이더의 쿼터가 바닥나거나 에이전트가 원인을 못 찾고 헤매는 운영 상황입니다.

1. **쿼터 소진 즉시 단락과 3축 전환**: `codex` 실행 중 사용량 한도 초과 응답이 감지되면 코디네이터는 남은 재시도를 즉시 생략하고 `quota_exhausted` 상태와 리셋 시각을 기록합니다. 관리자는 수신함 `delegate_failover` 카드에서 원클릭으로 승인하거나 `./nerv seat switch -id orders-qa -delegate magi`를 실행해 직무 기억(`RoleDossier`) 손실 없이 실행 하네스·엔드포인트·모델 중 필요한 축만 교체합니다.
2. **50% 정체 경보(`at_risk`)와 100% 서킷 브레이커**: 메모리 누수 조사 케이스(`CASE-15`, 예산 40분)가 20분을 넘기도록 재현 증거(`evidence_secured`)를 확보하지 못하면 케이스 상태가 자동으로 `at_risk`로 전환되어 케이스 상황판 상단에 경보가 뜹니다. 40분을 모두 소진하면 코디네이터가 프로세스 그룹 전체(`-pgid`)에 `SIGTERM` → 5초 후 `SIGKILL`을 보내 백그라운드 자식 프로세스까지 회수하고, 관리자가 `+20분 연장`을 선택하면 멈추기 직전 단계(`investigating` 또는 `coordinating`)로 복귀합니다.
3. **유휴 드림 숙성과 승인 피로도 점검**: 작업이 마무리된 뒤 `./nerv seat dream -all`(또는 콘솔 좌석 카드 드림 실행)로 2건 이상의 케이스에서 반복 검증된 교훈만 장기 원칙으로 승격하고, `./nerv usage`로 좌석별 재시도 낭비 토큰과 관리자의 초단기(`3초 미만`) 고무도장 승인 경보(`RubberStampWarning`) 여부를 점검합니다.

---

## 5. 시나리오 4 (`S-04`): 프롬프트 인젝션 격리와 출시 직전 외부 이슈 재오픈 차단

외부 연동이 켜진 환경에서 유입될 수 있는 보안·품질 사고를 차단하는 흐름입니다.

1. **오염 데이터의 정형 추출 격리 (`Extractor Quarantine`)**: 고객 포털 피드백(`nerv feedback add -channel customer_portal ...`)이나 외부 트래커 이슈 본문에 악성 지시문이 섞여 들어오면 `is_tainted == true`로 분류됩니다. 이 입력을 `consult_extract_only` 태스크와 내장 `nerv-check-strict-extract` 러너(소문자 산문·공백·개행·URL 전면 금지, 대문자 열거 토큰 `^[A-Z][A-Z0-9_]{0,31}$`만 통과)를 거치지 않고 `cell_execute` 쓰기 태스크에 직접 연결하면 `nerv pact check` / `submit` 단계에서 `ErrTaintedWriteTask`로 즉시 거절됩니다.
2. **웹훅 처리 실패 후 무손실 재수신**: 외부 공급자가 웹훅을 보냈을 때 NERV는 먼저 `in_flight` 임대를 걸어 동시 중복 요청만 막고, 디스크 원장 기록이 끝났을 때만 `committed`로 확정합니다. 만약 디스크 일시 오류로 원장 쓰기가 실패하면 `in_flight` 임대가 즉시 해제되어 공급자의 다음 재전송에서 이슈가 정상 반영됩니다.
3. **외부 재오픈 이슈의 릴리스 준비 차단**: GitHub에서 종료되어 NERV에서도 `verified`(`externally_verified: true`)가 되었던 `ISS-42`를 출시 직전 QA가 GitHub에서 다시 열면(`reopened`), 웹훅 또는 `./nerv sync pull -connector github` 실행 즉시 상태가 `in_case`로 되돌아갑니다. 동시에 `REL-2026.12.01`의 `CheckReadiness`가 미해결 포함 이슈를 감지해 배포 승인과 `nerv release deploy`를 자동 차단합니다.

---

## 6. 시나리오 5 (`S-05`): 폐쇄망(`airgapped`) 단일 바이너리 오프라인 운용

외부 인터넷과 퍼블릭 클라우드 API가 물리적으로 차단된 사내 폐쇄망에서의 독립 운용 절차입니다.

1. **폐쇄망 등급 선언과 기동 검증**: `nerv.toml` 최상단에 `deployment_tier = "airgapped"`를 선언하고 사내 로컬 추론 서버(`[endpoints.local-ollama]`, `zone = "secure"`, `approved_for_secure = true`)와 사내 파일시스템 볼트(`[vaults.sec-notes]`, `zone = "secure"`)만 등록합니다. 만약 `open` 엔드포인트, 외부 커넥터(`[integrations.*]`), `allowed_domains`, 또는 `NERV_DISABLE_OS_SANDBOX=1` 환경변수가 하나라도 존재하면 `nerv`와 `nerv-web` 모두 기동 즉시 종료 코드 `1`로 멈춥니다.
2. **단일 로컬 모델 계열 환경에서의 명시적 검증**: 폐쇄망 내부에 단일 모델 계열(예: 사내 로컬 Qwen 서버 1종)만 구축되어 있어 작성자와 검증기의 모델 계열 분리가 물리적으로 불가능한 경우, 운영자가 `./nerv case run -id CASE-01 -allow-same-model` 플래그를 명시했을 때만 단일 모델 검증을 허용하며 해당 예외 사실이 관문 영수증에 그대로 남습니다.
3. **외부 통신 없는 문서·회고 순환**: 사내 규격서와 장애 런북은 로컬 Obsidian 호환 마크다운 볼트(`nerv doc attach -vault sec-notes -file runbooks/db-failover.md`)에서 해시 고정 스냅샷으로 끌어오고, 완료된 케이스는 같은 볼트의 `retrospectives/` 아래로 내보내 외부 SaaS 의존 없이 전 생명주기를 닫습니다.

---

## 7. 현재 구현의 조작 경계와 후속 확장 지점

현재 버전(`v0.4` 이후)에서 의도적으로 분리되어 있거나 후속 구현 대상으로 남아 있어 사용자가 터미널 또는 외부 도구와 병행해야 하는 경계는 다음 네 가지입니다.

1. **신규 개설·첨부 명령과 웹 콘솔의 역할 분담**: 웹 콘솔은 실시간 상황 파악, 근거·버전 드리프트 대조, 담당자 참고 질의, 승인·보류·중단 결정, 좌석 드림 실행, 회고 노트 내보내기를 담당합니다. 반면 초기 원장·좌석 세팅(`nerv init`, `nerv seat add`), 신규 케이스·릴리즈 등록(`nerv case new`, `nerv release plan`), 참고 문서 최초 연결(`nerv doc attach`)은 현재 CLI(또는 REST API `POST /api/cases/{caseID}/docs`)로 수행합니다.
2. **배포 승인 이후의 클러스터 실측 고리**: 콘솔의 `deploy_approve`와 릴리스 카드는 **배포 전 후보 SHA의 필수 CI 통과 여부**까지 검증합니다. 배포 승인 이후 실제 Kubernetes 클러스터 반영 상태(Argo CD `Synced` / `Degraded` 및 `synced_revision` 대조)와 카나리 구간 실시간 지표(Prometheus 오류율·지연 시간)는 현재 외부 대시보드에서 확인하며, 읽기 전용 후속 연동 대상입니다.
3. **비용·승인 품질 콘솔 뷰 (`cost-ui`)**: 좌석·하네스별 토큰 사용량, 재시도 낭비량, 고무도장 승인 품질 집계(`UsageProjection`)는 현재 `./nerv usage` CLI와 `GET /api/telemetry/usage` API로 제공되며, 웹 콘솔 전용 화면 모듈은 후속 추가 예정입니다([ARCHITECTURE.md](ARCHITECTURE.md) §8).
4. **웹훅 미수신 구간의 주기 동기화**: 인바운드 웹훅이 열려 있지 않은 `vpc-private` 환경에서는 현재 `./nerv sync pull -connector <name>`을 수동 또는 외부 크론으로 호출해 최신 이슈·PR 상태를 가져옵니다.
