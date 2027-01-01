# NERV — 아키텍처 명세

[↑ 프로젝트 README](../README.md) | [요구사항 정의서 →](REQUIREMENTS.md) | [인간 중심 UX 설계 →](UX_DESIGN.md) | [핵심 유스케이스 →](USECASES.md) | [데이터/산출물/직군 계약 →](CONTRACTS.md) | [클래스 설계 →](CLASS_DIAGRAM.md) | [런타임/CLI 운영 가이드 →](OPERATIONS.md) | [웹 콘솔 설계 →](WEB_UI.md)

> **아키텍처 정본 명세 (2026-11-29).** 본 문서는 NERV(`nerv`)의 헥사고날 계층 구조, 전역/케이스 원장 분리, 언덕 상태머신, 예측 모델, 모델 엔드포인트 기반 보안 구역(`Zone`) 통제, 3종 `Cell` 병합 절차, 결정 전 실시간 스티어링 및 다중 이슈 거버넌스, 외부 커넥터 통제 봉투, 표준 직군 기반 리플렉션/드림 숙성 모델을 정의합니다. 세부 JSON 스키마는 [CONTRACTS.md](CONTRACTS.md)에 있습니다.

---

## 도메인별 플러그인 분리 · v0.10.111 후보

```text
현재  셸 → 호스트 API → 내장 GitHub·릴리즈·업무·조직 원장
      셸 ← capability.updated ← 호스트 → read / command → 서명된 WASI
      셸 ↔ MessagePort ↔ 격리 iframe   호스트 ← data / writes 제안
현재  소비자 → 공통 서비스 계약 ← 공급자
      발행자 → 호스트 이벤트 라우터 → 승인된 구독자
```

서비스 줄은 코드 의존 방향, 나머지는 메시지 흐름이다. 현재 [내장 패키지](onboarding/package-v1.md)는 Go 포트와 검토한 화면을 함께 빌드한다. [외부 v1](onboarding/external-plugin-v1.md)은 호스트가 승인한 입력만 JSON으로 전달한다. `capability.updated`는 셸의 가용 기능 갱신 신호다. 선택적 [서비스 계약 v1](../sdk/services.md)은 WASI JSON 요청으로 인터페이스를 연결하고 이벤트를 중계한다. 기본 외부 커넥터는 조회만 허용한다.

| 단계 | 현재 소유 | 이관 제안과 코어 책임 |
|---|---|---|
| 1 · #1432 | 패키지 카탈로그와 실행기 | 버전·작업·이벤트 스키마와 권한을 선언하고 호스트가 구현체 연결 |
| 2 · #1433 | `internal/adapter/connector/github*.go` | 이슈 동기화·PR·Actions·Webhook 해석은 공급자로 이동. 호스트는 비밀·서명 검증·자동 PR 정책·쓰기 승인·감사 담당 |
| 3 · #1434, #1435 | [결합도](onboarding/org-coupling.md) WASI와 `examples/ext-org-analysis` 화면 예제 | 결합도 독립 배포 인수 후 분석·시각화 확장. 원장 접근과 조직 변경 승인은 호스트 담당 |
| 4 · 릴리즈·배포 | 내장 실행·상태 추적 | 공급자별 실행과 결과 변환 분리. 후보 고정·배포 승인·복구 판정은 코어 |
| 5 · 에이전트 관리 | 내장 좌석·세션 관리 | 관리 화면과 진단 분리. 구역·세션·권한 부여는 코어 |
| 6 · 업무·문서·비용 | 내장 원장·문서 발행·비용 집계 | 조회·보고와 외부 발행기 분리. 원장 정합성·접근 통제·예산 집행은 코어 |

### 서비스와 이벤트 수명주기

- 소비자는 이슈·PR·CI 공통 작업을 요구하고 공급자 전용 작업은 별도 이름과 권한으로 요청한다. 공간, 계약 주 버전, 활성·연결 상태와 승인으로 후보를 거른다. 필수 `SourceControl@1`이 0개면 설치를 유지하고 해당 실행만 차단한다. 1개면 자동 연결하고 복수면 관리자가 선택한다. 선택 알림 서비스만 빠지면 PR 조회는 계속한다.
- 기능 지도에 제공자·소비자·선택 근거·차단 사유·대체 후보를 표시한다. 순환 의존을 거부한다. 교체·비활성·제거 전에 영향과 대안을 보여 주고 새 권한은 재승인한다. 연결 세대를 바꿔 이전 응답과 구독을 폐기하고 확정 직전 권한을 재검사한다.
- 호스트가 출처와 대상 공간을 결정하고 구독자에게 계약 버전, 주제와 이벤트 ID를 전달한다. 호스트가 발행·구독 양쪽을 검사하고 다른 공간 전파를 막는다. 정책 수명 안에서 발행자·주제·이벤트 ID로 중복 전달을 막고 실패한 소비자를 격리한다. 해제 후 전달을 중단한다. [인수표](onboarding/plugin-acceptance.md)에서 장애와 재전송을 따로 검증한다.

## 0. 용어 정의 (Glossary — 내부 식별자와 표준 표시명 매핑)

웹 콘솔과 문서에서는 운영자가 현재 단계와 버튼 동작을 즉시 파악할 수 있도록 아래 표준 표시명을 사용하며, API/이벤트/원장의 내부 식별자(`case_id`, `pact_id`, `seat_id`, `pact_ratify`, `declassify` 등)는 하위호환을 위해 기존 값을 그대로 유지합니다.

### 운영 범위와 릴리즈 용어

| 한국어 표시명 | 영어 표시명 | 의미와 구현 대응 |
|---|---|---|
| 노드 | Node | 에이전트를 실행하고 로컬 설정과 권한을 관리하는 NERV 인스턴스. 연결된 노드들은 클러스터를 이룬다. |
| 워크스페이스 | Workspace | 사용자별 역할과 팀의 작업 범위. 현재 노드에 등록하며 이름, 참여 저장소, 에이전트를 지정한다. 원격 노드를 연결해도 양쪽 워크스페이스가 자동 통합되지는 않는다. |
| 저장소 | Repository | 소스와 이력이 있는 Git 저장소. 현재 노드 설정에 경로를 등록하고 워크스페이스에 참여시킨다. |
| 커넥터 | Connector | NERV가 외부 서비스와 통신하는 설정. 서비스에 인증하는 구성과 워크스페이스 및 배포 스테이지가 사용할 저장소, CI, GitOps, 문서 공간의 선택을 구분한다. |
| 배포 스테이지 | Deployment stage | 어느 저장소와 브랜치를 어떤 환경과 승인 정책으로 배포하고 검증할지, 그리고 어떤 선행 스테이지(`upstream_targets`)가 완료되어야 승격할지 정하는 재사용 설정. 현재 코드의 `delivery.Project`, 릴리즈의 `project_id` / `target_ids`, `[projects.*]`, `/api/projects`가 이 스테이지를 가리킨다. |
| 릴리즈 저장소 | Release repository | 특정 릴리즈의 후보 커밋을 찾는 저장소. `Release.TargetRepoID`의 JSON 키는 `target_repo_id`이며 배포 스테이지를 선택하면 그 스테이지의 `repo_id`를 따른다. |
| 배포 환경 / 테스트 환경 | Deployment environment / Test environment | 배포 환경은 릴리즈가 적용될 스테이지 정책(운영: 관리자 배포 승인 및 커밋 SHA 고정 필수 / 스테이징: 마일스톤 통과 후 별도 승인 없이 배포)을 결정한다. 테스트 환경은 검증이 수행되는 조건으로, 운영자가 이름과 CI 작업을 지정한다. |
| 릴리즈 / 배포 | Release / Deployment | 릴리즈는 함께 내보낼 변경과 후보 버전을 묶은 기록이다. 배포는 그 후보를 지정한 배포 스테이지에 선행 승격 순서대로 반영하는 일이다. |
| 릴리즈 계획 / 검증 단계 | Release plan / Verification step | 릴리즈 계획은 포함할 변경, 대상 스테이지, 검증 일정을 담는다. 검증 단계는 개별 확인 항목이며, 현재 릴리즈 데이터의 `test_schedule[]`에 해당한다. |

**예시** — 워크스페이스 '커머스팀' 아래에 배포 스테이지 '스테이징'(`staging`)과 '운영'(`prod`, 선행 스테이지 `staging`)을 둔다. 하나의 릴리즈(`v2.4.0`)는 `staging` 배포가 완료된 뒤 `prod`로 순차 승격된다.

### 0.1 이슈에서 산출물까지

| 내부 식별자 | 한국어 표시명 | 영어 표시명 | 사용 기준 및 런타임 역할 |
|---|---|---|---|
| `Issue` | **이슈** | **Issue** | 접수하거나 외부 트래커에서 연결한 문제 또는 요청(Jira 연동 시 공식 명칭인 **업무 항목(Work item)** 안내, 케이스 상세 탭에서는 **연결된 이슈**로 표시) |
| `Case` | **케이스** | **Case** | 해결할 목표 하나를 중심으로 이슈, 실행 계획, 결정 요청, 실측 결과를 관리하는 작업 단위 |
| `Pact` | **실행 계획** | **Execution plan** | 작업, 의존성, 투입 한도, 허용목록 검증 기준(`verify_cmds`)을 담아 승인받는 JSON 계획 |
| `Task` | **작업** | **Task** | 실행 계획에서 담당 에이전트에게 배정하는 개별 단위 업무 |
| `Run` | **실행** | **Run** | 작업을 격리 작업공간에서 실제로 수행한 한 번의 기록(`받은 요청` / `현재 작업` / `최근 출력` 분리 표시) |
| `Artifact` | **산출물** | **Artifact** | 작업에서 만들거나 참조하는 결과물 |
| `Scratch` | **임시 산출물** | **Working artifact** | 해당 케이스 안에서만 쓰는 중간 결과물 |
| `Canonical Artifact` | **정본 산출물** | **Canonical artifact** | 버전을 부여해 후속 작업과 다른 케이스가 참조하는 기준본 |
| `Artifact Hub` | **산출물 저장소** | **Artifact repository** | 공유 산출물과 버전, 파생(`derived_from`) 및 반출 계보를 조회하는 저장소 |

### 0.2 진행 단계, 한도, 검증

| 내부 식별자 | 한국어 표시명 | 영어 표시명 | 사용 기준 및 런타임 역할 |
|---|---|---|---|
| `Hill State` | **진행 단계** | **Phase** | 케이스의 현재 위치 (`원인 및 해법 조사` → `실행 계획 승인 대기` → `실행 및 검증` → `검증 통과`) |
| `Uphill` | **원인 및 해법 조사** | **Investigation** | 재현 근거와 근본 원인을 규명하는 초기 단계 |
| `Crest` | **실행 계획 승인 대기** | **Awaiting plan approval** | 작성된 실행 계획이 사람의 승인을 기다리는 단계 |
| `Downhill` | **실행 및 검증** | **Execution and verification** | 승인된 실행 계획을 격리 작업공간에서 수행하고 검증 관문을 통과하는 단계 |
| `At Risk` | **지연 위험** | **At risk** | 시간 한도 절반 경과 시점까지 재현 근거가 확보되지 않았을 때 현재 단계와 함께 표시하는 경고 배지 |
| `Appetite` | **투입 한도** | **Budget limits** | 케이스 또는 작업에 부여한 한도(상세 화면에서는 **시간 한도**, **비용 한도**, **재시도 한도**로 분리 표시) |
| `Cell` | **격리 작업공간** | **Isolated workspace** | 원본 브랜치 오염을 막는 일회용 `git worktree` 또는 빈 스크래치 디렉터리 |
| `Verify Cell` | **검증 작업공간** | **Verification workspace** | 허용목록 검증 러너와 교차 모델 감사를 독립 실행하는 복제 작업공간 |
| `Integration Cell` | **통합 작업공간** | **Integration workspace** | 모든 작업을 위상 순서대로 병합하고 통합 검증을 수행하는 작업공간 |
| `Gate` | **검증 관문** | **Verification gate** | 허용목록 러너 통과 + 이종 모델 계열 검증 통과로 구성되는 자동 검증 관문(결과는 **검증 통과**, 사람의 결정은 **승인**으로 구분) |
| `gate_receipt` | **검증 통과 기록** | **Verification record** | 검증 관문을 통과했음을 증명하는 원장 영수증 |

### 0.3 담당 에이전트, 런타임, 지식

| 내부 식별자 | 한국어 표시명 | 영어 표시명 | 사용 기준 및 런타임 역할 |
|---|---|---|---|
| `Archetype` | **작업 템플릿** | **Task template** | 작업에 필요한 능력, 구역, 모델 입출력을 선언합니다. 엔드포인트 설정과 설치된 어댑터가 함께 충족하는 조합만 등록 후보가 됩니다. |
| `Seat` | **담당 에이전트** | **Assigned agent** | 역할 템플릿으로부터 생성되어 특정 서비스나 도메인을 전담하며 에이전트 지식을 축적하는 인스턴스 |
| `Delegate` | **에이전트 런타임** | **Agent runtime** | 실제 CLI 실행기(`magi`, `agy`, `claude`, `codex`, `opencode`) |
| `EndpointProfile` | **모델 연결 프로필** | **Model endpoint profile** | `nerv.toml`에 정의된 모델 API 엔드포인트와 보안 구역 허용 정책 |
| `Playbook` | **역할별 검증 규칙** | **Role verification rules** | 역할 템플릿마다 요구되는 기본 검증 규칙 |
| `Role Dossier` | **에이전트 지식** | **Agent knowledge** | 각 담당 에이전트가 케이스 수행을 통해 축적하고 승계하는 도메인 규칙 및 원칙 저장소 |
| `Reflection` | **작업 회고** | **Task reflection** | 케이스 종료 직후 검증된 사실만 기록하는 단기 회고 |
| `Dream` | **지식 정리** | **Knowledge consolidation** | 반복 확인된 회고를 장기 원칙으로 승격하고 토큰 예산 내로 정리하는 작업 |

### 0.4 결정, 보안, 배포 및 콘솔 메뉴 표준

| 내부 식별자 | 한국어 표시명 | 영어 표시명 | 사용 기준 및 버튼 동작 원칙 |
|---|---|---|---|
| `Decision Inbox` | **결정 수신함** | **Decision inbox** | 사람의 승인이 필요한 안건을 모아 처리하는 주 메뉴 |
| `Decision Card` | **결정 요청** | **Decision request** | 개별 승인 안건 카드(`실행 계획 승인`, `반출 승인 요청`, `배포 승인 요청`, `마일스톤 면제` 등) |
| `Evidence` | **판단 근거** | **Evidence** | 고위험 결정 승인 전 열람해야 하는 검증 결과와 해시 고정 요약 |
| `Zone` (`secure` / `open`) | **보안 구역** (`보안 구역` / `개방 구역`) | **Security zone** (`Secure zone` / `Open zone`) | 모델 엔드포인트와 OS 네트워크 격리로 강제되는 데이터 경계 |
| `Declassification request` | **반출 승인 요청** / **개방 구역에 게시** | **Declassification request** / **Publish to open zone** | 스캐너 통과 후 수신함에 올리는 **반출 승인 요청**과 승인 시 실행되는 **개방 구역에 게시**를 구분 표시 |
| `Release` / `Deployment` | **릴리즈** / **배포** | **Release** / **Deployment** | 출시 단위(**릴리즈**, 주 메뉴 `릴리즈 및 배포`)와 실제 환경 반영(**배포 승인 요청** / **배포 실행**)을 구분 표시 |
| `Milestone waiver` | **마일스톤 면제** | **Milestone waiver** | 테스트 마일스톤 예외 승인 요청 |

---

## 1. 시스템 경계, 계층 및 2계층 원장 구조

코어 도메인(`core`)은 외부 의존성이 전혀 없으며, `port`는 순수 인터페이스(`DelegateAdapter`, `LedgerStore`, `ArtifactStore`, `DossierStore`, `CellProvider`, `Declassifier`), `app`은 유스케이스 서비스(`CaseService`, `HubService`, `ProvisionService`, `Integrator`)를 담당합니다.

```mermaid
flowchart TB
    subgraph manager ["관리자 화면 (감독, 결정, 실시간 스티어링, 예측)"]
        WEB["nerv CLI & handbook 기반 GWT 멀티모듈 웹 콘솔 (cmd/nerv-web + clients/web/ui)<br/>shell-ui, inbox-ui, cases-ui, hub-ui, seats-ui, releases-ui, agents-ui, cost-ui, settings-ui"]
    end

    subgraph nerv ["nerv 작전 통제 코디네이터"]
        APP["app 서비스 계층<br/>CaseService, HubService, ProvisionService, Integrator"]
        PORT["port 인터페이스 계층<br/>DelegateAdapter, LedgerStore, ArtifactStore, DossierStore, CellProvider"]
        CORE["core 순수 도메인<br/>Case, HillState, Pact, Archetype, Forecast, ZonePolicy"]
        APP --> PORT --> CORE
    end

    subgraph ledgers ["구역 분리형 2계층 이벤트 원장 (JSONL)"]
        G_SEC[("전역 secure 원장<br/>ledger/secure/global.jsonl<br/>secure Seat, Dossier, Artifact")]
        G_OPEN[("전역 open 원장<br/>ledger/open/global.jsonl<br/>open Seat, Dossier, 공개본 Artifact")]
        C_LED[("케이스별 원장<br/>cases/&lt;caseId&gt;/events.jsonl")]
    end

    subgraph secure_zone ["보안 구역 (Zone: secure — 인가된 사내/엔터프라이즈 엔드포인트만 허용)"]
        SEC_DEL["Delegate 실행기 (magi, codex, claude, agy, opencode)<br/>조건: EndpointProfile.zone == secure & 외부 웹 차단"]
        SEC_CELLS[("보안 Cell / Verify Cell / Integration Cell<br/>인가 엔드포인트 외 OS 이그레스 전면 차단")]
    end

    subgraph open_zone ["비보안 구역 (Zone: open — 퍼블릭 모델 API 및 외부 웹 조사 허용)"]
        OPEN_DEL["Delegate 실행기 (agy, claude, codex, magi, opencode)<br/>조건: 사내 저장소 마운트 원천 불가"]
        OPEN_CELLS[("비보안 빈 작업 Cell<br/>공개 웹/브라우저 조사 수행")]
    end

    WEB <-->|유닉스 소켓, WebSocket| APP
    PORT --> G_SEC & G_OPEN & C_LED
    PORT <--> SEC_DEL
    PORT <-->|투영된 open 태스크 & 반출 승인본만 전달| OPEN_DEL
    SEC_DEL --> SEC_CELLS
    OPEN_DEL --> OPEN_CELLS
```

### 1.1 왜 전역 원장과 케이스 원장을 나누고 구역별로 분리하는가

- **전역 상태 재생 보장**: `Seat` 배치, `Role Dossier` 변경(리플렉션/드림/관리자 수동 삭제 `dossier.pruned`), 공유 산출물 등재(`artifact.published`)는 개별 케이스가 끝난 뒤에도 살아남는 전역 상태입니다. 이를 케이스 원장에만 두면 전역 단조 순서(`stream: "global:secure" | "global:open"`의 `seq`)가 없어 상태를 결정론적으로 재구성할 수 없으므로 **전역 원장**과 **케이스 원장**을 분리합니다.
- **원장 열람의 구역 격리 및 멀티프로세스 안전성**: 전역 원장을 `secure`와 `open` 두 파일로 물리 분리합니다. 모든 원장 쓰기는 OS 파일 배타 잠금(`flock`, `<stream>.lock`)으로 직렬화되어 `nerv` CLI와 `cmd/nerv-web` BFF 데몬이 동시에 안전하게 접근하며, 희소 바이트 오프셋 인덱스(`.idx.json`)와 증분 스트림 테일링(`O(delta)`)으로 장기 운영 시 풀스캔 지연을 막습니다. `open` 구역 프로세스나 열람자는 `ledger/open/global.jsonl`만 읽을 수 있으며, 혼합 케이스의 케이스 원장은 `secure` 등급으로 보관하되 `open` 태스크에는 투영 명세(`ProjectedTaskSpec`)만 내려보냅니다.

### 1.2 관리자 웹 콘솔 프레임워크 (`handbook` 기반 GWT 멀티모듈 + Go BFF)

관리자 웹 콘솔(`clients/web/ui` + `cmd/nerv-web`)은 `handbook` 프로젝트의 마이크로 프론트엔드 아키텍처를 채택합니다(상세 규약은 [WEB_UI.md](WEB_UI.md) 참조):
- **화면 단위 GWT 모듈 분리**: 공용 라이브러리(`nerv-bridge`, `ui-components`) 위에 `shell-ui`, `inbox-ui`(결정 수신함), `cases-ui`(다중 이슈 트리아지/종결, 진행 단계 파이프라인, 케이스 보드, 결정 전 실시간 스티어링/중단 콕핏, 상세 DAG), `hub-ui`(공유 산출물 허브/계보), `seats-ui`(9대 직군, 유휴 좌석 멀티세션 직통 상담, `Role Dossier` 열람/가지치기), `releases-ui`(추적 그래프/릴리즈 관문/배포/롤백), `agents-ui`(에이전트 쿼터/런타임 직통 개입/스쿼드×팀 배정 격자), `cost-ui`(구역별 토큰/재시도 낭비/고무도장 승인 품질), `settings-ui`(언어/테마/실시간 `Doctor` 진단/`nerv.toml` 편집) 9개 진입 모듈을 독립 `<module>.nocache.js`로 컴파일합니다. 화면 모듈끼리는 직접 의존하지 않으며 `window` 전역 브리지(`WindowRenderBridge` 등)로만 협력합니다.
- **기술 스택**: Java 21, `dev.sayaya.gwt`(`2.4.0` / GWT `2.13.1`), `Elemento`(`2.5.14`), `sayaya-ui`(`2.5.0.9`, Material Design 3 Web Components), `sayaya-rx`(`3.0.0`, `BehaviorSubject` 슬라이스 스토어), Playwright E2E 브라우저 검증(`clients/web/ui/test/console.cjs`, `demo/demo-smoke.cjs`).
- **무외부망 단일 바이너리 Go BFF 호스팅**: `cmd/nerv-web`(`make install` 시 `go:embed`로 정적 자산 단일 바이너리 내장, 임의 `cwd` 자산 무신뢰)이 로컬 벤더링된 `sayaya-ui.js`, `rxjs.umd.min.js`(SRI 고정)와 컴파일된 콘솔 자산/파비콘(`favicon.svg`)을 외부 CDN 호출 없이 직접 서빙하며, `shell-ui`가 탭당 단일 실시간 연결을 독점 소유합니다(`/api/stream` WebSocket 통합 이벤트 스트림 + `sayaya-rx` 슬라이스 스토어 — [WEB_UI.md](WEB_UI.md) §3.3).

---

## 2. 관리자 중심 문제 해결 운영 모델

### 2.1 문제 생명주기 상태머신 (비차단 결정 분리 및 히스토리 복귀)

반출 승인이나 추가 직군 배치처럼 **다른 독립 갈래의 조사/구현을 멈출 필요가 없는 결정**은 케이스 전체를 정지시키지 않고 결정 수신함에 병렬 안건으로 등록합니다. 케이스 전체가 멈추는 `BlockedOnDecision` 상태는 **모든 활성 갈래가 결정을 기다리거나 예산을 100% 소진했을 때만** 진입하며, 해결 시 얕은 히스토리 상태(`[H]`)를 통해 직전 세부 단계(`Investigating` 또는 `Coordinating`, `CellRunning` 또는 `Integrating`)로 복귀합니다.

```mermaid
stateDiagram-v2
    [*] --> Triage: 관측 신호 또는 목표 유입
    Triage --> Uphill: Case 채택 (기준선, Appetite, Zone 확정)
    Triage --> Closed: 중복/무가치 신호 기각

    state "오르막 (Uphill — 불확실성 해소)" as Uphill {
        [*] --> Investigating
        state H_Up <<choice>>
        Investigating --> AtRisk: Appetite 50% 경과 & 재현 증거 미확보
        AtRisk --> Investigating: 재현 증거 확보 또는 관리자 힌트 반영
        Investigating --> Coordinating: 복수 Seat 인터페이스 조율 필요 시
        Investigating --> PactDrafted: 단일 Seat 원인/해법 규명 완료
        Coordinating --> PactDrafted: 다중 Seat 산출물/경계 합의 완료
        H_Up --> Investigating: 직전 상태가 단독 조사일 때 복귀
        H_Up --> Coordinating: 직전 상태가 다중 조율일 때 복귀
    }

    Uphill --> BlockedOnDecision: 전 갈래 블로킹(untaint_approve 등) 또는 Appetite 100% 소진(budget_tripped)
    BlockedOnDecision --> H_Up: 오르막 중 결정 완료 (직전 세부 단계로 복귀)
    PactDrafted --> CrestReview: 영향 반경 프리뷰 & 예측 산출 (Phase C 수축 시 contract_retire 승인 검증)
    CrestReview --> Downhill: 관리자 헌장 비준 (pact_ratify 승인 또는 Loop 1 무인 통과)
    CrestReview --> Investigating: 관리자가 범위/제약 수정 지시

    state "내리막 (Downhill — 계약 집행 및 통합)" as Downhill {
        [*] --> CellRunning
        state H_Down <<choice>>
        CellRunning --> GateChecking: 태스크 완료 → Verify Cell에서 러너 + 독립 Verify
        GateChecking --> CellRunning: 결함 발견 (유계 재시도 이내)
        GateChecking --> Integrating: 모든 태스크 Gate 통과 → Integration Cell 병합/재검증
        Integrating --> CellRunning: 병합 충돌 또는 통합 테스트 실패
        H_Down --> CellRunning: 실행 재개 결정 시 복귀
        H_Down --> Integrating: 통합 재개 결정 시 복귀
    }

    Downhill --> BlockedOnDecision: contest / budget_tripped / retries_exhausted / delegate_failover / tainted_merge_approve 대기
    BlockedOnDecision --> H_Down: 내리막 중 결정 완료 (직전 세부 단계로 복귀)
    Uphill --> Closed: 관리자 케이스 중단(abort_case → aborted)
    CrestReview --> Closed: 관리자 케이스 중단(abort_case → aborted)
    Downhill --> Closed: 관리자 케이스 중단(abort_case → aborted)
    BlockedOnDecision --> Closed: 관리자 케이스 중단(abort_case → aborted)
    Integrating --> Closed: Loop 1 목표 지표 미달 시 자동 폐기(discarded — 원본 브랜치 무변경)
    Downhill --> Verified: 통합 재검증 통과 & 브랜치 반영 완료
    Verified --> Closed: 산출물 허브 등재 & 리플렉션 기록 완료
    Closed --> [*]
```

*(비차단 결정 요청 — 예: 백엔드 조사는 계속하면서 마케터 배치(`dec_20261128_001`)나 공개본 반출(`dec_20261128_002`)을 미리 요청하는 경우 — 은 `Uphill` 상태를 유지한 채 `decision.requested`(`blocking_case: false`) 이벤트만 발행하며, 해당 결정을 `depends_on`으로 선언한 후속 태스크만 실행 대기합니다.)*

### 2.2 관리자 화면 구성 (상황판 + 결정 수신함)

모든 결정 카드는 13종 결정 유형(`case_propose`, `pact_ratify`, `declassify`, `provision_seat`, `budget_tripped`, `retries_exhausted`, `contest`, `contract_retire`, `untaint_approve`, `tainted_merge_approve`, `deploy_approve`, `milestone_waive`, `delegate_failover`)별 고유 선택지(`options[]`)와 시스템 제어 동작(케이스 결정: `defer`/`abort_case`, 릴리즈 독립 결정 `deploy_approve`·`milestone_waive`: `defer` 전용, `case_id: ""`로 `secure` 글로벌 원장에 독립 저장)을 분리해 일관된 조작을 제공합니다. 신규 이슈 유입 시 `auto_propose_cases = true`가 켜져 있으면 코디네이터가 `case_propose` 카드를 자동 생성해 운영자가 확인 버튼만 눌러 케이스를 개설할 수 있으며, 2인 검증 불일치로 상정된 `contest` 카드는 고위험(`risk_tier: "high"`)으로 분류되어 현재 산출물 채택(`accept_task_output`) 시 일회용 근거 열람 토큰(`evtok_*`)을 요구하고 단순 재실행(`retry_task`)은 즉시 실행할 수 있습니다.

```
nerv / cases                                     ● 결정 대기 3건, 진행 3건, 정체 경보 1건
══════════════════════════════════════════════════════════════════════════════════════════
[내가 결정해야 할 일 (Decision Inbox) — 3건]                      (공통 동작: [보류] [케이스 중단])
──────────────────────────────────────────────────────────────────────────────────────────
1. [표준 직군 배치, dec_20261128_001] CASE-18, Seat 'b2b-marketer' (프리셋: growth-marketer) 요청
  , 사유: 허브의 외부 조사본 'market/competitor-pricing@v2'와 공개 예정 기능 요약을 결합할 마케터 필요
  , 구성: Zone=open(사내코드 차단) | 하네스=agy(퍼블릭) | 초기 숙련도=초급(완료 0건)
   선택지: [1. 권장: b2b-marketer 배치 승인]  [2. 기존 리서처에게 겸임 지시]

2. [산출물 반출 승인, dec_20261128_002] CASE-18 'specs/team-plan-features@v1'(secure) → '@v1.public'(open)
  , 목적: 반출 승인 후 'b2b-marketer'의 t3_launch_copy_brief(depends_on: decision:dec_20261128_002) 잠금 해제
  , 스캐너: 시크릿/사내 도메인/절대경로/5줄 초과 코드 0건 통과 (원본/공개본 SHA-256 고정)
   선택지: [1. 권장: 공개본 허브 게시 승인]  [2. 직접 마스킹 수정 후 게시]  [3. 반출 거절]

3. [헌장 비준, dec_20261128_003] CASE-11 주문 조회 p99 지연 개선 (기준 480ms → 목표 ≤200ms)
  , 담당 Seat: orders-api (프리셋: backend-dev, 완료 19건)
  , 예측(Stage 2, 최소 관측 표본 14건 ≥ 기준 5건): P50 18분 ~ P85 32분 | 영향 반경: 공개 API 불변, 즉시 git revert 가능
   선택지: [1. 권장: 배치 조회 전환만 실행]  [2. 복합 인덱스 추가 포함 실행]

[진행 중인 케이스 (Active Cases)]
──────────────────────────────────────────────────────────────────────────────────────────
ID       문제 / 개선 목표                 언덕 위치 (Hill)           관문    일정 / 예산 상태       예상/실측 결과
CASE-18  신규 팀 요금제 출시 준비         ▲ 오르막 (다중 조율 중)    —       예산 22% 사용 (35m 남음) 목표: 과금 API + 실험안 3종
CASE-11  주문 조회 p99 480ms 병목 해소    ▲ 정점 (헌장 비준 대기)    0/3     ETA 18m ~ 32m (P50~85) 예측: p99 ≤200ms (API 불변)
CASE-09  인증 토큰 갱신 경합 수정         ▼ 내리막 (통합 검증 중)    2/3     ETA 4m ~ 8m (P50~85)   실측: 에러율 1.2% → 0.0%
CASE-15  레거시 정산 배치 메모리 누수     ⚠ 오르막 정체 (At Risk)    —       예산 68% 소진 (19m 남음) 재현 실패 — 개입 권장
```

### 2.3 예측 단계 판정 우선순위, 몬테카를로 계산 및 관문 수 정의

조건 중첩으로 인한 모호함을 없애기 위해 예측 단계는 **위에서 아래로 첫 번째 일치하는 규칙(엄격한 우선순위)**으로 결정합니다:

1. **1순위 — Stage 1 (`uphill_exploring`)**: 케이스가 아직 `CrestReview`에 진입하기 전(`Triage`, `Investigating`, `AtRisk`, `Coordinating`, `PactDrafted`)인 경우. 표본이 아무리 많아도 헌장 작업 그래프가 심의 확정되지 않았으므로 시간 ETA를 숨기고, 관문 열은 `—`로 표시하며 **재현 증거 확보 여부와 서킷 브레이커 잔여 예산**만 표시합니다.
2. **2순위 — Stage 0 (`cold_start`)**: 헌장이 심의(`CrestReview`) 또는 집행(`Downhill`) 단계에 진입했으나, 미완료 태스크 중 하나라도 `(Seat, TaskClass, Delegate)` 완료 이력 표본이 `N < 5`인 경우. 시간 ETA 대신 **잔여 예산 타이머와 관문 통과 수(`K / gates_total`)**만 표시합니다.
   - **관문 총수(`gates_total`) 정의**: `Pact 내 선언된 태스크 수 + 코디네이터 최종 통합 검증(Integration Gate) 1개`입니다(예: 태스크 2개면 `gates_total = 3`).
   - **표준 `TaskClass` 5종**: `research`(조사/문헌 정리), `spec`(계약/설계/카피 작성), `patch_small`(단일 모듈 코드 수정), `patch_large`(다중 모듈/마이그레이션), `audit`(보안/성능 검증).
3. **3순위 — Stage 2 (`empirical_downhill`)**: `Pact`가 확정되었고 미완료 태스크 전부가 표본 `N ≥ 5`를 충족하는 경우.
   - **계산 방법(몬테카를로 DAG 시뮬레이션)**: 백분위수(`P50`, `P85`)끼리는 단순 덧셈할 수 없으므로, 각 미완료 태스크의 과거 실제 소요 시간 표본(재시도 시간 포함)에서 무작위 복원 추출을 수행해 DAG 최장 경로(Critical Path) 소요 시간을 **1,000회 시뮬레이션**한 뒤, 결과 분포의 50번째/85번째 백분위수를 `P50`, `P85`로 제시합니다.
   - **실측 `P85` 적중률 보정(`ComputeCalibrated`) 자동 강등**: 과거 예측 보정 표본이 5건 이상 쌓였을 때 실제 완료 시간이 `P85` 이내로 들어온 비율이 `65%` 미만으로 무너지면, 부정확한 수치 노출을 멈추고 자동으로 **Stage 0(`cold_start`) 예산 타이머/관문 뷰**로 강등(`calibration_degraded: true`)해 관리자의 신뢰를 보호합니다.

---

## 3. 보안 구역(`Zone`) 위협 모델과 전 경로 정보 흐름 통제

### 3.1 8대 위협 모델과 “선언된 것만 존재하는” `Zone` 격리 원칙

`Zone`이 방어하는 위협은 다음 여덟 가지입니다:
1. **외부 모델 유출**: 인가되지 않은 외부 모델 제공자로의 코드/로그 프롬프트 전송
2. **외부 네트워크 유출**: 임의 웹/외부 API로의 기밀 유출
3. **프롬프트 인젝션**: 외부 비신뢰 웹/피드백 텍스트에 의한 쓰기 에이전트 조종
4. **로컬 서비스 경유 유출**: 호스트 루프백 포트(`127.0.0.1:18180` 웹 콘솔 등)나 호스트 유닉스 소켓(`/var/run/docker.sock`, `SSH_AUTH_SOCK`)을 통한 우회
5. **코디네이터 진입점 표면 누락**: 신규 HTTP 라우트/CLI 명령 추가 시 구역/인증/변이 선언이 빠지는 결함. 컴파일/AST 정적 검증 레지스트리(`Surface Registry`, [surface_registry_test.go](../internal/arch/surface_registry_test.go), [arch_test.go](../internal/arch/arch_test.go))로 차단합니다.
6. **외부 하네스 공급망 변동**: 외부 CLI 업데이트로 새 원격 플래그나 경로가 생기는 위험. 금지 플래그 하드코딩 차단과 구역 탈출 회귀 스위트(`Zone Escape Suite`, [redteam_zone_bypass_test.go](../internal/app/redteam_zone_bypass_test.go))로 상시 검증합니다.
7. **생산 에이전트의 설정/훅 변조를 통한 검증 단계 오염 (`Verify Poisoning`)**: 작업 `Cell` 쓰기 권한을 가진 생산 에이전트가 `.claude/`, `.codex/`, `.gemini/`, `.agents/`, `.vscode/`, `AGENTS.md`, `CLAUDE.md`, `.git/hooks/`, `nerv.toml` 등을 고쳐 직후 실행되는 검증 에이전트의 시스템 지침이나 훅 명령을 가로채는 공격입니다. 커널 샌드박스 쓰기 차단과 `Verify Cell` 진입 전 스냅샷 대조(`ErrProtectedPathTampered`) 두 겹으로 방어합니다.
8. **결정 전 질의(`Ask Before Decide`)를 통한 관리자 판단 유도**: 오염된 입력을 접한 대의원이 자유 산문 질의응답(`/api/decisions/ask`)에서 사실과 다른 안심 문구를 생성해 고위험 승인을 유도하는 경로입니다. 질의는 빈 일회용 스크래치 셀에서만 실행하고, 화면에는 `에이전트 답변, 검증 안 됨` 배지와 경고문을 붙여 고위험 카드에서 기본 접힘 처리하며, 승인 자체는 서버 발급 일회용 근거 열람 토큰(`evidence_token`)으로만 열리게 분리합니다.

따라서 `Zone`은 에이전트 바이너리 이름(`claude`, `codex`, `agy`, `magi`, `opencode`)으로 정하지 않고 **`EndpointProfile` × `선언형 마운트/이그레스 샌드박스`**로 판정합니다:
- **`secure` 구역 기동 조건**: 인가된 사내 로컬 서버/전용 VPC/무보존 게이트웨이에만 연결됩니다. 기본 활성화된 OS 샌드박스(`sandbox-exec` / `bwrap --unshare-net`)가 실행별 격리 `HOME`, `TMPDIR`(`/tmp/nerv-runtime-<uid>`)만 쓰기 허용하고, **호스트 유닉스 소켓 전체를 차단**한 채 코디네이터가 기동한 **256비트 토큰 인증 역프록시** 단일 포트(Linux는 `--unshare-net` 내부 유닉스 소켓 브리지)만 허용합니다.
- **`open` 구역 기동 조건 및 작업 디렉터리 fail-closed 불변식**: 사내 저장소 미마운트에 더해 `CLIDelegate`는 `open` 실행의 `Workdir`이 현재 프로세스 디렉터리(`cwd`), 임의의 `.git` 상위 디렉터리, 또는 `RepoRoot`/`ExtraRepoRoots` 내부에 위치하면 즉시 `ErrOpenWorkdirInsideRepo`로 실행을 거부합니다(`GitWorktreeProvider`도 저장소 내부 `.nerv/cells`가 전달되면 `open` 셀 루트를 자동으로 저장소 외부 런타임 경로로 격리 배치). 또한 **호스트 사용자 홈 디렉터리(`~`)와 `cwd`의 git 최상위 경로를 기본 읽기 거부**하고, 루프백(`localhost:*`), 사설망(`10/8`, `172.16/12`, `192.168/16`), 클라우드 메타데이터(`169.254.0.0/16`) 및 `allowed_domains` 밖의 외부 도메인 이그레스를 차단합니다(`ValidateOpenEgressTarget`). 웹 콘솔(`cmd/nerv-web -unix`)도 `0600` 유닉스 소켓과 구역별 토큰(`secure_token` / `open_token`)으로 격리됩니다.

### 3.2 구역 간 모든 데이터 경로의 단일 불변식

단 하나의 우회로도 생기지 않도록 산출물, `Pact`, `Role Dossier`, 피드백, 원장 전부에 동일한 구역 경계를 적용합니다.

| 데이터 경로 | `secure → open` 하향 통제 (`No Write Down`) | `open → secure` 상향 통제 (인젝션/오염 방어) |
|---|---|---|
| **공유 산출물 허브** | 원본 비노출. 패턴 스캐너 + 관리자 반출 승인을 거친 `@vN.public` 파생본만 `open` 뷰에 등재 | 열람 가능하되 `external_sourced: true` 출처에 의해 **오염 문맥(`tainted`)**으로 판정됨 (아래 3.3 적용) |
| **헌장 (`Pact`) 전달** | 혼합 케이스의 전체 `Pact`(`secure` 경로/`blast_radius` 포함)는 `secure` 원장에만 보관. `open` 대의원에게는 **자기 태스크와 `open` 입력만 남긴 투영 명세(`Projected Task Spec`)**만 전달 | `open` 대의원의 산출물은 미리 선언된 `publish_artifacts` 슬롯에만 등록 가능 |
| **직무 보관함 (`Role Dossier`) & 동료 피드백** | `secure` Seat나 `secure` 케이스에서 작성된 관리자 `correction_note` 및 동료 `handoff.rated.note`에는 `source_zone: "secure"`가 기록되며, 대상이 `open` Seat이면 **정량 등급(`useful` 등)만 전달되고 자유 텍스트 노트는 반출 승인 전까지 적재 차단** | `open` Seat의 Dossier는 `open` 실행에만 주입되므로 `secure` 코드 실행에 섞이지 않음 |
| **실시간 조율 회기** | `secure` Seat와 `open` Seat의 동석 회의 원천 금지 | 반출 승인된 브리프와 검증된 허브 산출물로만 비동기 연결 |

### 3.3 `is_tainted` 판정과 프롬프트 인젝션 격리 (`Extractor Quarantine`)

단순히 “셸 인자에 보간하지 않는다”는 규칙만으로는 외부 웹 문서 안에 숨은 프롬프트 인젝션 문장이 쓰기 권한을 가진 `secure` 코딩 에이전트를 조종하는 것을 막을 수 없습니다.

1. **판정식과 전 입력 경로 전파 규칙**: 산출물과 태스크 출력은 불변 사실인 `origin_zone`(`open`|`secure`), `external_sourced`(`bool`), 오염 해제 영수증 `untainted_via`(`string | null`)를 기록하며, 런타임이 `is_tainted = (external_sourced || has_tainted_input) && untainted_via == null`로 판정합니다. 여기서 `has_tainted_input`은 생성 태스크의 **`derived_from`(정본 계보), `hub_inputs`, `local_inputs` 세 경로 모두**를 따라가며 하나라도 `is_tainted == true`이면 참이 됩니다.
2. **쓰기 태스크 직접 주입 금지와 오염 해제(`untainted_via`)**: 파일 수정/셸 실행 권한이 있는 `secure` 구역 `cell_execute` 태스크는 `is_tainted == true`인 입력을 직접 받을 수 없습니다. 오염을 해제하는 합법적 경로는 두 가지뿐입니다:
   - **`"strict_extract:<gate_receipt_id>"` (자동 정형 추출 격리)**: 도구/쓰기 권한이 전혀 없는 `mode: "consult_extract_only"` 태스크가 자유 산문 필드가 금지된 스키마 러너(`nerv-check-strict-extract`: 숫자/열거형/검증 식별자만 허용)를 통과하면 해당 출력에 `strict_extract` 영수증이 부여되어 `is_tainted = false`가 됩니다.
   - **`"human_approval:<decision_id>"` (관리자 수동 검수)**: 관리자가 원문을 직접 확인하고 결정 수신함에서 `untaint_approve` 안건을 승인한 경우 부여됩니다.
3. **병합 보호**: 만약 예외적으로 오염이 해제되지 않은 입력을 참조한 브랜치가 있다면 자동 병합은 차단되며, 결정 수신함의 `tainted_merge_approve` 수동 diff 승인을 거치지 않는 한 원본 브랜치에 반영할 수 없습니다.

### 3.4 배포 보안 등급 프리셋 (`Deployment Security Tiers`)과 강제 판정

개별 `EndpointProfile` 조합만 열어 두면 운영자가 현재 설정이 사내 감사 기준을 만족하는지 한눈에 판별하기 어렵습니다. `nerv.toml`의 최상위 `deployment_tier` 선언은 문서용 라벨이 아니라 기동 시점과 `nerv doctor`에서 강제하는 보안 불변식이며, 상태 디렉터리(`<stateRoot>/deployment-tier.json`)에 영속 기록되어 이후 설정 파일이 누락되거나 하위 등급으로 완화된 채 기동하려 하면 즉시 거부합니다(`EnforcePersistedDeploymentTier`).

| 배포 등급 (`deployment_tier`) | 허용 구역 | 엔드포인트, 네트워크 필수 조건 | 위반 시 동작 |
|---|---|---|---|
| `airgapped` | `secure` 단독 | 루프백(`127.0.0.1`) 또는 사설망 내부 고정 엔드포인트만 허용. `open` 구역 `Seat`/케이스/이슈, `open` 엔드포인트, 외부 커넥터(`integrations.*`), `allowed_domains`, `DisableOSSandbox`, `NERV_ALLOW_LOOPBACK_CONNECTOR` 선언 전면 금지 | `nerv doctor` 종료 코드 `1` 및 코디네이터 기동/재실행 즉시 거부 |
| `vpc-private` | `secure` 단독 | `approved_for_secure = true`인 전용 VPC/무보존 게이트웨이 + 256비트 토큰 인증 역프록시(`StartEndpointEgressProxy`) 필수. 사내 사설/내부 호스트(`IsPrivateOrInternalURL`) 외 퍼블릭 SaaS 커넥터, `open` 자산, 루프백 커넥터 예외 전면 금지 | 미인증/퍼블릭 엔드포인트 또는 샌드박스 비활성 시 기동 거부 |
| `hybrid-zones` *(기본 차별화 구성)* | `secure` + `open` 결합 | 물리 분리 원장(`ledger/{secure,open}`), `open` 도메인 허용목록 프록시 및 호스트 홈(`~`)/루프백 차단, 반출 스캐너 + 해시 고정 승인(`declassify`), 외부 입력 `Extractor Quarantine`, 웹 토큰 분리(`web-session.token` / `web-open.token`) | 경계 구성요소 누락 시 해당 구역 태스크 실행 차단 |

> **설계 경계(의도적으로 채택하지 않는 방향):** NERV는 "한 화면에서 여러 에이전트를 띄운다"거나 "모든 것을 폐쇄망에 가둔다"를 핵심 가치로 삼지 않습니다. `airgapped`는 지원 등급 중 하나일 뿐이며, NERV의 고유 가치는 `hybrid-zones`에서 **`secure` 사내 코드 작업과 `open` 외부 웹 조사를 한 케이스 안에서 기밀 유출/프롬프트 오염 없이 결합하는 통제 구조**에 있습니다.

---

## 4. `Cell` 검증/통합 병합 절차 및 `verify_cmds` 허용목록

### 4.1 허용목록 기반 검증 러너 (`Runner Allowlist`)

LLM이 작성한 `Pact` 초안에 `sh -c "..."`나 임의 실행 파일 경로를 넣을 수 있으면 비준 클릭 한 번이 임의 명령 실행(RCE)이 됩니다.
- `Pact`의 `verify_cmds`는 원시 `argv` 배열을 직접 받지 않고, 운영자가 `nerv.toml`에 사전 등록한 **`runner_id` + 작업 셀 내부 상대 `cwd` + 허용된 정형 인자**만 지정할 수 있습니다(내장 러너: `nerv-check-*`, `go-test`, `gradle-test`, `cargo-test`, `buf-lint`, `buf-breaking`, `oasdiff-breaking`). 등록되지 않은 러너나 `..` 경로가 포함된 `Pact`는 비준 전 스키마 검사에서 즉시 거절됩니다.

### 4.2 보호 경로 불변 검증, 일회용 `Verify Cell`(고위험 2인 검증 포함) 및 `Integration Cell` 병합 순서

1. **에이전트 설정/훅 보호 경로(`Protected Harness & Hook Paths`) 불변 강제**:
   - 작업 `Cell`(`Execute`)에서도 에이전트 설정/확장/훅 경로(`.claude/`, `.codex/`, `.gemini/`, `.opencode/`, `.agents/`, `.cursor/`, `.vscode/`, `.github/`, `.git` 워크트리 포인터 파일 및 `.git/hooks/`, `.git/config`, `.gitattributes`, `.gitconfig`, `.gitmodules`, 루트 및 하위 디렉터리 내 대소문자 무관 `AGENTS.md`, `CLAUDE.md`, `GEMINI.md`, `opencode.json`, `opencode.jsonc`, `nerv.toml`, `.nerv/`)는 수정하거나 `local_inputs`/`local_outputs` 슬롯으로 선언할 수 없습니다. `allow_protected_paths: true`가 선언된 `Pact`는 Loop 1 무인 자동 비준에서 제외되어 반드시 관리자 명시 비준을 거쳐야 합니다.
   - 1차로 OS 샌드박스(`bwrap --ro-bind` / Seatbelt `deny file-write*`)가 존재하는 보호 경로의 쓰기를 커널에서 차단하고, 2차로 실행 전후 재귀 스냅샷(`snapshotProtectedCellPaths`, 읽기 오류 시 fail-closed)과 `git diff --name-status <BaseSHA>..<HeadSHA>`를 대조합니다. 명시적 관리자 예외 승인 없이 보호 경로가 추가/수정/삭제/심볼릭링크된 경우 러너를 실행하지 않고 즉시 `ErrProtectedPathTampered`로 관문을 실패 처리하며, `fan_out > 1` 경쟁 실행 중에는 다른 후보가 통과했더라도 단 하나의 후보에서 변조가 감지되는 즉시 전체 경쟁을 중단하고 감사 이벤트를 기록합니다.
2. **태스크별 `Verify Cell` 검사 및 고위험 2인 이종 검증(`verify_quorum: 2`)**:
   - 에이전트가 자기 작업 `Cell`(파동 단위 병렬 상한 `MaxParallelCells` 지원)에서 실행을 마치면, 테스트 캐시/임시 파일이 산출물을 오염시키지 않도록 해당 커밋의 **일회용 복제본(`Verify Cell`)**에서 허용목록 러너를 돌립니다.
   - 일반 태스크(`verify_quorum: 1`)는 작성자와 다른 모델 계열의 독립 검증 대의원 1명이 감사하며, 페일오버로 모델 계열이 겹치면 가용한 타 모델 계열 검증기로 자동 재배정합니다.
   - 고위험 태스크(`contract_retire`, `security-auditor` 감사, 반출/오염 해제 인접 태스크 등 `verify_quorum: 2`)는 **서로 다른 모델 계열(또는 독립 하네스/엔드포인트 조합) 검증 대의원 2명**을 각각 독립 `Verify Cell`에서 실행합니다. `2/2 SATISFIED`면 자동 통과하고, `2/2 UNSATISFIED`면 유계 재시도로 넘기며, **`1:1` 판정 불일치(Split Verdict)가 발생하면 자동 재시도로 토큰을 소모하지 않고 양측 인용 근거(`citations[]`)를 묶어 기존 `contest` 결정 카드로 즉시 상정**합니다.
   - 관문을 통과한 태스크는 케이스 원장에 체크포인트(`pact_sha256` + `refs/nerv/checkpoints/*` 커밋 SHA)를 남겨 중단 후 재개 시 중복 실행하지 않습니다.
3. **위상 순서 통합 (`Integration Cell`, 다중 저장소 `Polyrepo` 지원) 및 재검증**: 개별 에이전트는 원본 저장소 브랜치에 직접 병합할 권한이 없습니다. 모든 태스크가 `Gate`를 통과하면 코디네이터의 **`Integrator` 서비스**가 저장소(`repo_id`)별 대상 브랜치 최신 HEAD로부터 별도의 **`Integration Cell` 워크트리**를 생성하고, `Pact` DAG의 위상 정렬 순서대로 각 `Cell`의 검증된 커밋을 병합(`--no-ff`)합니다.
4. **병합 후 전체 재검증 및 다중 저장소 2단계 원자적 전진/롤백 보장**: 두 서비스/모듈 패치가 합쳐진 `Integration Cell` 위에서 모든 태스크의 `verify_cmds`를 **다시 한 번 실행**합니다. 충돌이나 통합 테스트 실패가 나면 원본 브랜치는 1바이트도 바뀌지 않은 채 `Integrating → CellRunning`으로 되돌아갑니다. 다중 저장소(`Polyrepo`) 통합에서는 1단계(`CheckFastForwardForRepo`)로 대상 저장소 전체의 fast-forward 가능 여부와 깨끗한 작업 트리를 먼저 확인한 뒤에만 2단계 브랜치 전진을 수행하고, 중간 저장소 갱신 실패 시 이미 전진한 저장소들을 1단계 기준점 SHA로 보상 복원(`ResetBranchForRepo`)합니다. 사후 장애 시에는 저장소별 통합 머지 커밋(`merge_commits_by_repo`)을 역순으로 `git revert -m 1 <merge_sha>`하여 되돌립니다.

### 4.3 승인 대상 해시 고정, 단일 소비 CAS, 중단 후 재개 설계

1. **승인 대상 고정과 순서 불변식**:
   - `RequestPactRatification`은 요청 당시 `pact_id`(`ref_id`)와 정본 SHA-256(`target_sha256`)을 결정 카드에 함께 기록하며, `RatifyPactWithDecision`은 입력 `Pact`의 ID/해시가 승인 당시 값과 정확히 일치할 때만 `pact.ratified`를 기록합니다(`ErrPactIntegrityMismatch`).
   - `ApproveDeclassification`은 `secure` 원장에 반출 영수증을 남기거나 `open` 허브에 `.public` 파생본을 등재하기 **전에** 케이스의 미결 `declassify` 결정을 먼저 검증/해소해, 잘못된 결정 ID나 재사용 시도로 공개 허브가 오염되는 경로를 원천 차단합니다.
   - 마일스톤 면제(`milestone_waive`)와 운영 배포 승인(`deploy_approve`)은 별도 `DecisionKind`로 분리되며, 한 번 `waived`에 사용된 면제 결정은 해당 마일스톤이 `failed` 등 비면제 상태로 바뀐 뒤에는 영구 폐기(`revoked:`)되어 재사용할 수 없습니다.
2. **원장 시퀀스 CAS(`AppendGlobalIfSeq`)와 산출물 게시 복구**:
   - `DeployRelease`, `RollbackRelease`, `UpdateReleaseMilestone`은 전역 원장 배타 락(`flock`) 임계구역 안에서 기대 시퀀스 번호를 대조하는 `AppendGlobalIfSeq`(`ErrLedgerSeqConflict`)로 단일 소비를 보장합니다. 동시 배포 요청이 경합하더라도 `release.deployed`는 정확히 1건만 기록됩니다.
   - 원장에 `release.deployed` 또는 `release.rolled_back`이 기록된 직후 허브 산출물 쓰기에서 장애가 발생하면, 동일 명령 재호출이 미게시 상태를 감지해 중복 원장 이벤트 없이 성적표 산출물만 멱등 복구합니다.
3. **전 내리막 단계 재개 및 명시적 `repo_id` 검증**:
   - `ExecutePact`는 `crest_review`, `cell_running`뿐 아니라 중단 시점 상태가 `gate_checking`이나 `integrating`인 케이스도 재진입을 허용하며, 이미 관문을 통과한 태스크는 체크포인트(`refs/nerv/checkpoints/<cellID>`)에서 복원합니다.
   - 태스크나 Seat에 `repo_id`가 지정됐는데 실행 엔진이 단일 저장소 `CellProvider`로만 구성된 경우에는 기본 저장소에 조용히 덮어쓰지 않고 즉시 `ErrRepoProviderRequired`로 실패합니다.

---

## 5. 실행 경계 템플릿과 ‘리플렉션 + 드림’ 숙성 모델

### 5.1 실행 경계 3모드와 필수 능력 조합

좌석을 만들 때 운영자는 먼저 OS 샌드박스와 네트워크 격리 경계를 뜻하는 **3가지 실행 경계** 중 하나를 고르고, 이어서 그 좌석이 수행할 작업에 꼭 필요한 추가 능력(`required_capabilities`)을 선택합니다. NERV는 두 조건을 모두 만족하는 엔드포인트, 하네스, 모델 조합만 후보로 제시합니다.

| 실행 경계 | 기본 필수 능력 | 추가 선택 가능 능력 | 구역 |
|---|---|---|---|
| `code-readwrite` | `repo_read`, `cell_write` (내부 저장소 조사 및 격리 작업공간 수정) | `vision_input`, `image_gen` | `secure` |
| `code-readonly` | `repo_read` (내부 저장소 읽기 및 독립 검증 전용, 파일 쓰기 차단) | `vision_input` | `secure` |
| `external-research` | `web_egress` (외부 허용 도메인 탐색, 분석, 대외 소통 초안 작성) | `vision_input`, `external_publish`, `image_gen` | `open` |

엔드포인트가 선언한 모델별 모달리티/능력(`[endpoints.<name>.models."<id>"]`), 설치된 CLI 어댑터의 실제 전달 능력(`codex --image`, `opencode --file` 등), 보안 구역을 함께 대조합니다. 상담 전용 웹 콘솔(`nerv-web`)에서도 실행용 CLI가 설치되어 있으면 `code-readwrite` 좌석 등록 자체는 허용하되, 웹 프로세스의 직접 쓰기 실행(`Execute`/`Verify`) 차단은 그대로 유지합니다. 좌석 등록, 하네스/모델 전환, Pact 태스크 배정 모두 동일한 필수 능력 조건을 검사하며, 과거 직군 ID는 저장된 원장을 재생할 때 계속 해석합니다. [운영 설정](OPERATIONS.md)

### 5.2 리플렉션(단기)과 드림(장기 공고화)의 구체적 예산/강등 규칙

```mermaid
flowchart LR
    CASE["케이스 종료"] --> REFL["1. 리플렉션 (Reflection)<br/>동일 또는 하위 Zone 출처 사실만 필터링해<br/>맥락(applies_when) 달린 에피소드로 임시 적재"]
    REFL --> BUF[("단기 에피소드 버퍼<br/>(최대 16건)")]
    BUF -->|"관리자가 정리 요청"| DREAM["2. 드림 (Dream — 에이전트 지식 정리)<br/>/ ≥2개 케이스 반복 패턴 → 장기 원칙 승격<br/>/ 최신 정본과 모순된 구기억 superseded 은퇴<br/>/ 10케이스 연속 미인용 일반 원칙 → 아카이브 강등<br/>/ 활성 총량 ≤ 4,096 토큰 / 항목당 ≤ 256 토큰 유지"]
    DREAM --> CORE_MEM[("장기 직무 보관함<br/>(Role Dossier)")]
```

- 에이전트의 대화 기억은 하네스가 관리합니다. 업무 기록은 케이스 실행 시 자동 주입하지 않습니다. 에이전트는 같은 구역의 케이스 기록과 자신의 운영 지침을 MCP로 조회할 수 있습니다. 외부 입력에서 유래한 검증 요약은 내부 좌석의 업무 기록에서 제외합니다.
- **실증 효과 기반 즉시 강등 및 승인 품질 측정**: 장기 원칙이 3회 이상 인용(`cited_runs ≥ 3`)됐음에도 첫 시도 관문 통과(`clean_first_pass_runs == 0`)로 이어지지 못하면 10케이스 유예를 기다리지 않고 드림 단계에서 즉시 아카이브로 강등합니다. 또한 결정 카드를 3단계 위험 등급(`low`/`medium`/`high`)으로 분류하고 고위험 카드 초단기 승인(`<3초`), 권장안 수용률, 승인 후 롤백/실패율(`ComputeApprovalQuality`)을 원장에서 자동 측정해 고무도장 승인을 경보합니다.
- **하네스 독립 승계**: `Role Dossier`는 NERV 표준 JSON 원장(`global.jsonl` 투영)이므로 `orders-api` Seat의 실행 대의원을 `codex`에서 `magi`로 바꾸더라도 도메인 지식은 그대로 유지됩니다.

---

## 6. 실측 검증된 5대 네이티브 대의원 어댑터 계약 (`DelegateAdapter`)

설치된 5개 CLI(`magi`, `agy`, `claude`, `codex`, `opencode`)의 실제 플래그 대조 결과를 바탕으로 다섯 메서드(`Probe`, `Consult`, `Execute`, `Verify`, `Interrupt`)와 금지 플래그를 고정합니다.

| 메서드 | 허용 변이 | 목적 | 5대 하네스별 구체적 실행 규격 (금지 플래그 포함) |
|---|---|---|---|
| `Probe(ctx)` | 없음 | 실행 파일/버전/모델/인증/엔드포인트 `Zone` 적합성 확인 | `ValidateSeatBinding` 선검증 후 격리된 일회용 `HOME`/`TMPDIR` 환경에서 버전 응답 확인 (`magi -version` / `--version`, `agy --version`, `claude --version`, `codex --version`, `opencode --version`) |
| `Consult(ctx, req)` | **읽기 전용** | 오르막 조사 및 조율 회기 발언 (`.git` 포함 실행 전후 트리 해시 대조 강제) | **Magi**: `magi -p - -output json -profile safe -permission deny`<br/>**Antigravity**: `cwd` 고정 + `agy --print --mode plan --sandbox` *(`--sandbox`는 터미널 제한이므로 쓰기 차단은 `--mode plan` + OS 읽기 전용 샌드박스가 담당)*<br/>**Claude**: `claude -p --restricted --permission-mode plan --permission-prompts none --strict-mcp-config`<br/>**Codex**: `codex exec --json -C <dir> --sandbox read-only --ephemeral`<br/>**OpenCode**: 동일 샌드박스 내부 단일 예약 포트 `opencode serve` 사이드카 + `opencode run --standalone --archived --agent plan --format json` (`OPENCODE_CONFIG_CONTENT`로 프록시 `proxyToken` / 직접 `open` `"{env:<auth_env>}"` / 무인증 `"nerv-local"` 인증 분리) |
| `Execute(ctx, cell, task)` | **`cell.Path` 한정** | 내리막 격리 `Cell` 구현 및 정형 산출물 생성 | **Magi**: `cell.Path` 내 `magi -daemon -client-owned -profile standard -time-budget <Nm>`<br/>**Antigravity**: `cwd=cell.Path` + `agy --print --mode auto --sandbox --input-format stream-json --output-format stream-json`<br/>**Claude**: `cwd=cell.Path` + `claude -p --permission-mode acceptEdits --permission-prompts none --max-budget-usd <B> --output-format stream-json`<br/>**Codex**: `codex exec --json -C <cell.Path> --sandbox workspace-write --approve-for-me`<br/>**OpenCode**: `cwd=cell.Path` + `opencode run --standalone --archived --agent build --auto --format json` |
| `Verify(ctx, vcell, req)` | **`Verify Cell` 내 러너만** | 허용목록 러너 실행 후 작성자와 **다른 모델 계열**로 독립 감사 | 코디네이터가 `Verify Cell`에서 러너를 먼저 돌린 뒤, 대의원을 읽기 전용 + 스키마 강제 모드(`agy --json-schema`, `claude --json-schema`, `codex --output-schema`, `magi`/`opencode` JSON 스키마 프롬프트 및 `plan` 모드)로 호출해 `SATISFIED`/`UNSATISFIED` 인용 근거 수집 |
| `Interrupt(ctx, runID)` | 프로세스 종료 | 예산 서킷 브레이커, 타임아웃, 관리자 실시간 중단(`SteerCase`) 시 즉시 정지 | **전 하네스 공통 (`Setpgid: true`)**: 독립 프로세스 그룹(`-pgid`) 전체에 `SIGTERM` 전송 → 유예 시간(기본 `5초`) 후 미종료 시 `-pgid` 전체에 `SIGKILL` |

- **전 하네스 공통 금지 플래그**: 영역 탈출 및 무단 원격 실행을 부르는 `--add-dir`, `--dangerously-skip-permissions`, `--dangerously-bypass-approvals-and-sandbox`, `agy --remote-agent`/`--remote-control`, `claude --cloud`/`--remote-control`, `codex --remote`는 어댑터 인자 빌더에서 하드코딩으로 차단합니다.

---

## 7. MSA 지속 자가개선 2-루프와 `Expand-and-Contract` 수축 예외 경로

| 구분 | Loop 1: 단일 서비스 내부 개선 (Kaizen) | Loop 2: 다중 서비스 / 계약 경계 변경 |
|---|---|---|
| **시작 조건** | 구체적 관측 신호(슬로우 쿼리, 메모리 누수, 커버리지 공백, CVE) | 복수 서비스 연관 기능, API/스키마 변경, 상위 정본 변경(`Stale`), 외부 조사 결합 과제 |
| **계약 규칙** | 공개 API/이벤트 스키마 바이트/AST **완전 불변** (`buf-breaking`/`oasdiff-breaking` 위반 0건) | 아래 **Expand-and-Contract 3단계** 강제 |
| **병합 조건** | `Integration Cell` 테스트 통과 + 기준선 대비 목표 지표 실측 개선(미달 시 자동 폐기) | 이종 모델 `Verify` + 통합 스테이징 E2E 통과 후 위상 순서대로 병합 |

### `Expand-and-Contract` 3단계와 수축(Phase C) 승인 규칙
단순히 “파괴적 변경을 영구 금지”하면 구버전 필드를 영원히 지울 수 없는 모순이 생깁니다. 따라서 경계 변경을 세 번의 독립 케이스로 분리합니다:
1. **Phase A — 확장(Expand)**: 생산자 서비스(`architect` + 담당 `backend-dev`)가 새 필드/엔드포인트를 하위호환 방식으로 추가합니다(`buf-breaking` / `oasdiff-breaking` 통과 필수).
2. **Phase B — 이관(Migrate)**: 모든 소비자 서비스 Seat가 새 필드를 사용하도록 전환하고, 구 필드 호출량이 0임을 관측 신호로 확인합니다.
3. **Phase C — 수축(Contract / Retire)**: 유일하게 하위호환 린터 실패가 허용되는 예외 경로입니다. 코어가 ① 선행 이관 케이스(`Phase B`)들의 `Verified` 완료 영수증과 ② 관리자의 명시적 **`contract_retire` 결정 승인** 두 가지가 모두 확인될 때만 구 필드 삭제 `Pact`의 비준을 허가합니다.

### 7.1 정량 지표 한정 경쟁 실행 (`Metric-Driven Fan-Out`)

일반 기능 구현 태스크에 복수 에이전트 경쟁 실행(`fan_out > 1`)을 기본 적용하면 쿼터 소모가 정직하게 N배로 늘어나고, 두 후보가 모두 관문을 통과했을 때 관리자가 원문 코드 diff 두 벌을 직접 읽고 골라야 하므로 [UX_DESIGN.md](UX_DESIGN.md)의 ‘원문 로그/코드를 뒤지지 않는 7초 결정’ 원칙을 훼손합니다.
- **스키마 강제 및 단일 출처 실측 비교**: `pact.Validate`는 `fan_out > 1`이면서 정량 승자 판정 지표(`winner_metric`, 형식 `[<source>[:<selector>]@]<key>[:min|:max]`, 예: `runner:go-test@p99_ms:min`, `local_output:bench.json@throughput_rps:max`)가 비어 있거나 출처가 잘못된 `Pact`를 즉시 거절합니다(`ErrFanOutRequiresMetric`, `ErrInvalidWinnerMetric`). 출처 생략 시에도 러너 실측값이 하나라도 존재하면 러너 출력을 단일 기준 출처로 고정하며 생산자 자유 출력(`runText`)은 절대 신뢰하지 않습니다.
- **경쟁 셀 자동 채택 집행기 (`internal/app/automation.go`)**: 서로 다른 대의원 후보들이 각자 독립 작업 `Cell`에서 패치를 만들고 허용목록 러너와 요구된 검증 정족수(`verify_quorum`, `2`인 경우 `2/2` 통과 필수; `1:1` 판정 불일치 시 지표 보유 우위 후보를 선정해 `contest` 고위험 결정 카드로 상정)를 모두 통과하면, 코디네이터가 단일 출처 `winner_metric` 우위 후보를 자동 채택하고 탈락 후보 브랜치는 폐기합니다. 어느 한 후보라도 보호 경로 변조(`ErrProtectedPathTampered`)를 일으키면 전체 경쟁을 즉시 중단합니다.

### 7.2 외부 이슈/PR/CI/문서 커넥터 경계 (`Thin Governance Envelope` & `Reference-Only Snapshot`)

NERV가 Jira/GitHub Issues/Confluence 같은 범용 트래커나 위키의 편집 기능을 자체 원장으로 중복 구현하면 유지보수 범위가 비대해집니다. 반대로 내부 이슈/릴리즈 원장을 통째로 없애고 외부 SaaS API를 유일한 원천으로 삼으면 **① 폐쇄망(`airgapped`) 단일 바이너리 자기완결성이 깨지고, ② 외부 고객 피드백의 전이 오염(`tainted`) 자동 판정과 일회성 배포 승인 CAS(`AppendGlobalIfSeq`)를 강제할 수 없습니다.**
- **설계 원칙**: 내부 원장의 `Feedback`, `Issue`, `Case`는 본문 편집기나 댓글 스레드를 갖지 않는 **얇은 통제 봉투(`Thin Governance Envelope`: 오염 판정, 연결 `case_id`, 결정 영수증, 마일스톤 관문 상태, `external_ref`, `external_url`, `external_pr_refs[]`, `external_pr_urls[]` 참조 필드)**로만 유지하며, 웹 콘솔(`inbox-ui`, `cases-ui`, `releases-ui`)은 검증된 `https://`/`http://` 외부 자료 링크(`external_links`)를 배지로 표시합니다.
- **11종 외부 커넥터, 읽기 전용 CI/GitOps/카나리 검증, 양방향 문서 발행 및 보안 불변식 (`internal/adapter/connector`, `internal/app/connectors.go`, `internal/app/knowledge_ci.go`)**:
  1. **지원 프로바이더**: `github`(Issues/PR + GitHub Actions 읽기 전용 CI), `gitlab`(Issues/MR `!N` + GitLab CI 읽기 전용 상태), `argocd`(읽기 전용 GitOps 동기화 및 애플리케이션 헬스 대조), `prometheus`(사전 선언 허용목록 PromQL 기반 읽기 전용 카나리 `Before -> After` 관측), `confluence`(런북/ADR 버전 고정 참조 + 완료 보고서 및 릴리즈 노트 발행), `jira`, `linear`, `sentry`, `alertmanager`, `slack`, 일반 서명 `webhook` 11종과 로컬 파일시스템 기반 옵시디언 호환 마크다운 Vault(`[vaults.<name>]`)를 지원합니다.
  2. **후보 커밋(`candidate_sha`) 고정 CI/GitOps 및 카나리 조회**: 릴리즈에 CI 커넥터를 고정(`Deployment.Connector`)할 수 있으며, 다중 CI 저장소 환경에서 커넥터가 지정되지 않으면 임의 선택 대신 `ambiguous`(`CI 커넥터 선택 필요`)를 반환합니다. GitHub Actions와 GitLab CI는 **`(저장소, 필수 워크플로, 후보 SHA)` 3중 일치 실행만** 평가하며 재실행 중이면 `running`으로 표시합니다. 배포 후에는 Argo CD(`Synced`/`OutOfSync`, `RevisionMatch`, `Healthy`/`Degraded`)와 Prometheus 카나리 구간(`[deployed_at, deployed_at + window]`, LLM 임의 PromQL 합성 금지)을 대조합니다.
  3. **승인 당시 문서 버전 불변 보존과 양방향 보고서/릴리즈 노트 발행**: 옵시디언 Vault 첨부와 컨플루언스 런북 연결은 열람 당시 버전(`reviewed_version`)과 SHA-256 해시를 고정하며, 이미 승인된 결정(`resolved == true`)에는 문서를 재첨부할 수 없고(`ErrDecisionAlreadyResolved`) 이후 케이스 차원 첨부는 `post_decision: true`로 분리됩니다. 웹 API는 등록된 Vault 이름만 허용하며 로컬 CLI 임시 경로는 항상 `secure` 구역으로 취급합니다. 종료 케이스 완료 보고서(`nerv doc export-retro`)와 릴리즈 노트(`nerv release publish-doc`)는 대상 Vault/Confluence 구역에 맞춰 비공개 결정을 자동 필터링(`zone.CanFlowDirect`)하고, 사람이 수기 편집한 기존 파일이나 위키 페이지는 덮어쓰지 않고 보존(`PreservedExisting: true`)합니다.
  4. **인바운드 전 구역 오염 강제**: `zone = "open"`뿐 아니라 `zone = "secure"` 커넥터로 수렴된 외부 이슈/웹훅 텍스트도 항상 `external_sourced: true`(`is_tainted == true`)로 기록해, 외부 입력이 `Extractor Quarantine` 없이 `secure` 쓰기 태스크로 유입되는 경로를 차단합니다.
  5. **아웃바운드 반출 통제 및 전 구역 SSRF 차단**: `secure` 커넥터의 외부 공개 호스트 상태 전송(`PushGovernanceStatus`)은 기본 차단되며(`ErrSecurePublicPushBlocked`), `hybrid-zones`에서 운영자가 `allow_outbound_push = true`를 명시한 경우에만 허용됩니다(`vpc-private`, `airgapped`에서는 퍼블릭 호스트 전송 원천 금지). 루프백/링크로컬(`169.254.0.0/16`)/미지정 주소(`0.0.0.0`) SSRF 차단과 HTTPS→HTTP 다운그레이드 리다이렉트 거부는 `open`, `secure` 전 구역 커넥터에 동일 적용됩니다.
  6. **웹훅 2단계 재전송 차단/이슈 재개 동기화/비밀 URL 마스킹**: 서명 검증(`X-Hub-Signature-256`, `X-Slack-Signature` + `X-Slack-Request-Timestamp`, 상수 시간 SHA-256 `X-Gitlab-Token`, `X-Nerv-Signature-256` + `X-Nerv-Timestamp` `±300s`) 후 `<stateRoot>/webhook-deliveries.json`(`flock` 보호)에 `in_flight` 임대를 먼저 잡아 동시 중복 요청을 차단하고, 원장 반영이 성공했을 때만 `committed`로 확정하며 실패 시 임대를 해제해 공급자 재시도가 누락 없이 재개되게 합니다. 또한 외부 종료로 `verified` 처리된 이슈(`externally_verified`)가 다시 열리면 즉시 미해결 상태로 되돌려 릴리즈 준비 관문을 차단합니다. Slack/일반 웹훅의 비밀 토큰이 포함된 URL 경로/쿼리는 `Target()`, HTTP 클라이언트 오류, 웹 응답에서 모두 `RedactedOrigin`으로 마스킹됩니다.
  7. **N:1 다중 이슈 묶음 배정, 교차 구역 비노출 매핑 및 에이전트 댓글 종결 (`internal/app/issue_seat_ops.go`)**: 인입된 여러 유사 이슈를 하나의 신규 케이스로 묶어 발행하거나(`BundleIssuesIntoNewCase`, 구역별 배치 기록 및 부분 실패 시 멱등 재개) 진행 중인 케이스에 배정(`AssignIssuesToCase`)합니다. 이때 `open` 이슈를 `secure` 케이스에 배정하는 교차 구역 연결은 `ledger/open/global.jsonl`에 쓰지 않고 `ledger/secure/cross-zone-issue-cases.json`에만 기록해 `open` 릴리즈 산출물에 비공개 케이스 ID가 새지 않게 합니다. 케이스 없이 처리 가능한 중복/불필요 이슈나 검증이 완료된 이슈는 에이전트가 종결 댓글을 작성해 GitHub 이슈, GitLab 이슈/MR(`state_event=close`)까지 닫을 수 있되, 미지원 커넥터는 댓글 게시 전에 `SupportsIssueClose`로 거절하고 조사 중인 미검증 이슈의 `completed` 종결은 `ErrIssueVerificationRequired`로 차단합니다.
  8. **실시간 에이전트 요청-출력 대조 테일링과 결정 전 스티어링/선점 중단 (`internal/app/steering.go`, `internal/adapter/delegate/cli.go`)**: 코디네이터는 에이전트 실행 등록 시 전달된 요청 요약과 프롬프트(`RequestSummary`, `RequestPrompt` — 주입된 스티어링 지시 및 회상된 보관함 수칙 포함)를 기록하고, `CLIDelegate`는 하위 프로세스 실행 중 표준출력을 실시간 탭(`streamTapWriter`, `stream-json`/`opencode` JSON 이벤트 정규화 및 프록시 토큰 마스킹 포함)해 `ActiveRunInfo.LatestOutput`(`3KB` UTF-8 테일 상한)을 갱신하며, 완료/중단/실패 시 `case-outputs/<zone>/<caseID>.jsonl`에 요청과 최근 출력 쌍(`CaseAgentOutputEntry`, `secure` 케이스 또는 `secure` 좌석/태스크 항목은 `secure`에만 보관)을 남깁니다. 관리자는 `/work/cases`, `/work/cases/<id>`, `/agents`(또는 `nerv case outputs`)에서 에이전트가 받은 요청과 실제 출력을 나란히 읽고 `SteerCase`를 호출해 무중단 방향 교정(`nudge`) 또는 즉시 선점 중단(`interrupt` / `interrupt_and_steer`, `ErrManagerInterrupted` 단락으로 오탐 페일오버 카드 없이 `coordinating` 전환)을 수행합니다.

---

## 8. 수직 슬라이스 구현 현황 및 후속 과제

보안 구역의 근간인 모델 엔드포인트 검증, 원장 분리, 오염 격리, 검증 러너 허용목록을 v0.1 코어 바닥부터 포함해 수직 슬라이스 순으로 구현/검증했습니다.

| 단계 | 수직 슬라이스 범위 | 구현 및 검증 상태 |
|---|---|---|
| **v0.1 — 보안 바닥 & 코어 관통 슬라이스** |, 구역 분리형 2계층 원장(`ledger/{secure,open}/global.jsonl` + 케이스 원장)<br/>/ `EndpointProfile` Zone 검증 + `tainted` 정형 추출 격리(`Extractor Quarantine`) + 반출 게이트<br/>/ `verify_cmds` 허용목록 러너 + `Verify Cell` / `Integration Cell` 병합/재검증기 + 단축 CLI | **구현 완료** (`go test -race ./...`, `redteam_zone_bypass_test.go` 구역 우회 0건 검증) |
| **v0.2 — 9대 표준 직군 & 리플렉션/드림(`Role Dossier`)** |, 4대 네이티브 어댑터(`magi`, `agy`, `claude`, `codex`) 및 모델/프로바이더/하네스 3축 페일오버<br/>/ 9종 표준 직군 배치(`SeatProvisioner`, 네임스페이스 게시 권한 적용)<br/>/ 구역 규칙이 적용된 `Reflection` + `Dream`(4,096 토큰 예산/미인용/무효 원칙 강등) | **구현 완료** (다중 Seat 독립 숙성, 오염 요약 배제, 고무도장 승인 품질 측정 포함) |
| **v0.3 — `handbook` 기반 GWT 멀티모듈 웹 콘솔 & Stage 2 몬테카를로 ETA** | - `clients/web/ui`(`nerv-bridge`, `ui-components`, `shell-ui` 외 화면 모듈 8종: `inbox`, `cases`, `hub`, `seats`, `releases`, `agents`, `cost`, `settings`) + `cmd/nerv-web` Go BFF 단일 WebSocket(`/api/stream`) 서빙 (레거시 `/api/events` SSE 제거)<br/>- 다크/라이트 테마, 한/영 언어팩, 실시간 `Doctor` 진단 및 `nerv.toml` 설정 편집, Playwright E2E(`console.cjs`, `demo-smoke.cjs`) 및 몬테카를로 `P50/P85` ETA | **구현 완료** |
| **v0.4 — MSA 2-루프 자가개선, 경쟁 실행, 11종 외부 거버넌스 및 상시 스케줄러** | - `Stale` 산출물 점검(`nerv hub triage-stale`), Loop 1 자동 채택/폐기 루프, Loop 2 `Expand → Migrate → Contract`(`contract_retire`) 집행기, 상시 백그라운드 스케줄러(`[scheduler]`: `connector_sync`, `idle_dream`, `stale_triage`)<br/>- 정량 지표 경쟁 실행(`fan_out` + `winner_metric`) 및 11종 외부 트래커/CI/GitOps(Argo CD)/카나리(Prometheus)/문서(Confluence/Obsidian 양방향 발행) 연동 | **구현 완료** |
| **v0.5 — OpenCode 5대 런타임, 단일 바이너리 내장 콘솔, 다중 이슈 종결 및 결정 전 실행 제어** | - `opencode` 5번째 에이전트 런타임 통합(`opencode serve` 샌드박스 사이드카 및 프록시/`auth_env` 인증 분리) 및 `make install` 단일 바이너리(`go:embed`) 웹 콘솔 내장 서빙<br/>- 다중 이슈 일괄 케이스 생성/연결(`open → secure` 교차 케이스 ID 비노출 분리 저장), 에이전트 댓글 기반 이슈/GitLab MR 종결, 담당 에이전트에게 질문(멀티세션) 및 결정 전 추가 지시 보내기/실행 중단(`SteerCase`) | **구현 완료** |


---

## 11. 최근 구조 정비 및 아카이브 불변식 (`v0.9.0` 기준)

- **모듈 경계 정비 (`CASE-69`)**: `internal/adapter/config/toml.go`의 대형 파서를 섹션별 메서드(`toml_parse.go`)로 분리하고, `internal/app/delivery.go`의 결정 소비/취소 리플레이를 단일 헬퍼로 통합했으며, `internal/adapter/web/server.go`를 핵심 라우팅/인증(`server.go`)과 도메인별 핸들러(`server_cases.go`, `server_releases.go`, `server_seats.go`, `server_settings.go`)로 분리했습니다.
- **미종결 릴리즈 단독 아카이브 (`CASE-66`)**: `SetReleaseArchived`는 실제 배포·롤백 진행 중인 `deploying`/`rolling_back` 상태만 차단하며, 미종결 릴리즈(`planning`/`testing`/`ready_for_deploy`)를 아카이브할 때는 후속 릴리즈에 포함될 수 있는 연결 케이스·이슈를 보호하기 위해 연쇄 아카이브를 건너뛰고 해당 릴리즈만 단독 아카이브하며 CI 워처·영수증 정산·자동 승격 대상에서 제외합니다. 종결된 릴리즈(`released`/`rolled_back`)는 기존 연쇄 아카이브를 유지합니다.

---

## 12. 자율 수행 체크포인트 불변식·하네스 스트림 정규화 및 릴리즈 캐시 고도화 (`v0.10.19`~`v0.10.23`)

- **자율 수행 비정상 종료 자동 체크포인트 및 무통합 `verified` 차단 가드 (`CASE-166`, `internal/app/case_autonomous.go`, `case_checkpoint.go`)**:
  - `workCell.RepoBacked` 자율 수행에서 시간 예산 초과(`errCaseTimeExhausted`), 중단/종료(`pauseCaseForShutdown`), 실패 에스컬레이션(`escalateAutonomousSolveFailure`)으로 반환하기 직전 `checkpointDirtyWorkCell`이 `context.WithoutCancel` 기반 짧은 타임아웃으로 임시 하네스 파일 정리 → `CommitWorkCell` → `ledger.CellCheckpoint` 기록을 보장합니다(턴 종료 직전 시간 초과 시에도 커밋·체크포인트 누락 차단).
  - 재개 턴이나 완료 판정 시 `pendingCaseCheckpoint`가 미통합 체크포인트 또는 워크트리 커밋 잔존을 감지하면 변경 없음으로 오인한 무통합 `verified` 전환을 원천 차단하고 통합/PR 생성 경로를 강제합니다.
- **Magi 샌드박스 `config.toml` `disabled_tools` 자동 주입 (`CASE-168`, `internal/adapter/delegate/harnesses.go`)**:
  - `PrepareMagiRuntimeWithOptions` → `buildMagiSandboxConfigTOMLWithOptions`가 `.magi-cfg/config.toml`에 `disabled_tools`를 자동 주입해 NERV MCP와 충돌하거나 샌드박스에서 무의미한 내장 툴을 LLM 도구 목록에서 제거합니다.
  - 기본 항상 제외(`todowrite`, `schedule`, `label`, `mermaid`), 읽기 전용 상담(`isReadOnlyConsult`) 추가 제외(`write`, `edit`, `multiedit`, `coding_task`), 보안 구역(`secure`) 추가 제외(`webfetch`, `websearch`)를 적용하며 호스트 `baseTOML`에 기존 `disabled_tools`가 있으면 대소문자 무시 병합으로 중복 키를 방지합니다.
- **5개 하네스(Magi·Claude·Codex·OpenCode·AGY) 공통 스트림 정규화 및 실시간 사용량 (`CASE-170`, `171`, `174`, `175`, `176`, `177`, `179`)**:
  - **컨텍스트 압축 (`CASE-170`)**: 5개 하네스의 압축 시작/완료 이벤트를 `[compaction:start]` / `[compaction:done]`으로 정규화하고 `ActiveRunInfo.Compacting`·`CompactionNote`를 `/api/stream`으로 실시간 전파합니다.
  - **서브에이전트 진행 (`CASE-171`)**: Magi(`spawn`/`spawn_all`), Claude(`Task`/`Agent`), AGY(`invoke_subagent`) 이벤트를 `[subagent:start|done|fail] <role> | <detail>`로 정규화합니다.
  - **추론·도구 실패 통일 (`CASE-174`, `CASE-175`)**: 5개 하네스 추론 이벤트를 `[thinking] ` 접두사로, Magi·Claude·Codex·OpenCode의 도구 오류 및 비정상 종료코드를 `[tool:fail] ` 접두사로 통일하고 웹 타임라인(`View.java`, `40-ui-guide-and-modals.js`)과 동기화합니다.
  - **스텝별 실시간 컨텍스트 사용량 (`CASE-176`)**: `cli.go` 스트리밍 루프에 `liveUsageTracker`를 도입해 Magi·Claude·OpenCode·Codex 스텝 usage를 누적 즉시 `port.ReportLiveUsage`로 보고합니다.
  - **툴콜 파라미터 보존 및 중복 억제 (`CASE-177`, `CASE-179`)**: `formatToolArgsJSON`(2,048B UTF-8 안전 절단, `zone.RedactSecrets` 마스킹)으로 전 하네스 툴콜 파라미터를 `[tool] <name> | <json>`으로 보존하고, 선행 `part.appended(tool-call)`과 중복되는 Magi의 파라미터 없는 `tool.started` 이벤트는 억제합니다.
- **릴리즈 외부 CI/PR 캐시 stale-while-revalidate 유지 (`CASE-178`, `internal/adapter/web/release_cache.go`, `server.go`)**:
  - `invalidateReleaseExternalCache`가 캐시 엔트리를 `delete`/`clear`하는 대신 `FetchedAt = time.Time{}`로 만료 표시해 `GET /api/releases?async=1` 요청 시 빈 스냅샷 대신 직전 캐시를 유지하며 백그라운드 갱신을 수행합니다. `watchReleaseTests`도 최신 `ReleaseCIReport` 확보 시 `updateReleaseExternalCIReport`로 캐시를 인플레이스 갱신해 스테이지 카드 깜빡임을 제거합니다.

---

## 13. 실행 엔진 단일화·스트림 경계·릴리즈 자동 검증 하드 제약 (`v0.10.24`~`v0.10.29` & `CASE-204`)

- **상주·원샷 공통 실시간 사용량 추적 (`CASE-185`, `internal/adapter/delegate/`)**:
  - `cli.go` 원샷 경로와 `resident_native.go` 상주(AGY ACP·Codex JSON-RPC) 경로가 공통 `liveUsageTracker`를 공유해, 스텝별 실시간 컨텍스트·캐시 토큰 사용량이 실행 방식에 관계없이 일관되게 `port.ReportLiveUsage`로 집계·전파됩니다.
- **중단 체크포인트 단일화 및 보호 경로 변조 폐기 불변식 (`CASE-186`, `internal/app/case_checkpoint.go`, `case_autonomous.go`)**:
  - 시간 예산 초과·중단·실패 에스컬레이션 종료 경로를 단일 헬퍼 `finalizeHaltedTurn`으로 통합해 미커밋 변경 체크포인트 보존을 일관되게 보장하되, 보호 경로 변조(`ErrProtectedPathTampered`)가 감지된 경우에는 변경을 체크포인트로 보존하지 않고 즉시 폐기하는 불변식을 강제합니다.
- **수신함 배포 후보 단일 해석 (`CASE-187`, `internal/app/delivery.go`, `internal/adapter/web/`)**:
  - 결정 수신함의 `deploy_approve` 카드 컨텍스트 조립(`decision_contexts`)과 실제 운영 배포 승인/실행 경로가 단일 헬퍼 `resolveInboxDeployCandidate`를 공유해, 화면에 표시된 후보 SHA·스테이지 정보와 실제 배포 대상이 어긋나는 불일치를 원천 차단합니다.
- **Magi `disabled_tools` `go-toml/v2` 구조화 병합 (`CASE-188`, `internal/adapter/delegate/harnesses.go`)**:
  - `.magi-cfg/config.toml`의 `disabled_tools` 주입을 문자열 치환 대신 `github.com/pelletier/go-toml/v2` 파싱·병합·재직렬화로 전환해, 멀티라인 배열·주석·중첩 테이블이 포함된 기존 호스트 설정에서도 구문 손상이나 중복 키 없이 안전하게 병합합니다.
- **상주 스트림 개행 경계 보장 (`CASE-194`, `internal/adapter/delegate/resident_native.go`)**:
  - `newNativeStreamEmitter`가 AGY ACP(`agent_message_chunk`)와 Codex JSON-RPC(`item/agentMessage/delta`) 텍스트 델타 직후 `[tool]`, `[tool:fail]`, `[cmd]`, `[thinking]`, `[subagent:*]`, `[compaction:*]` 등 구조화 마커를 방출할 때 직전 출력이 `\n`으로 끝나지 않았으면 반드시 `\n`을 선행 삽입해 원시 툴콜 JSON이 일반 본문으로 누수되는 현상을 차단합니다(프론트엔드 `parseLiveRunStream`의 방어 분리와 이중 보장).
- **릴리즈 자동 검증(`agent_auto`) 전용 케이스 4대 시스템 하드 제약 (`CASE-204`, `internal/core/delivery/`, `internal/core/caseflow/`, `internal/app/release_agent_verify.go`, `system_mcp.go`)**:
  - `delivery.TestMilestone`(`Mode: "agent_auto"`, `VerificationCaseID`)과 `caseflow.Case`(`VerificationTarget: {ReleaseID, StageID, MilestoneID, CandidateSHA}`)를 도입해 체크리스트 마일스톤을 1급 검증 전용 케이스로 자동 생성·실행(미지정 시 포함 케이스 주 작성 시트와 다른 교차 검증 시트 우선 선택)하며 다음 4대 불변식을 백엔드에서 강제합니다:
    1. **`included_cases` 혼입 차단**: `PlanRelease`/`UpdateReleasePlan`에서 `VerificationTarget != nil` 케이스 포함 시 `ErrVerificationCaseNotReleasable` 거부.
    2. **멱등 생성 & 통과 시 자동 아카이브**: 동일 `(release_id, milestone_id, candidate_sha)`의 활성/통과 검증 케이스 중복 생성을 막고, `UpdateReleaseMilestoneWithMeta`에서 마일스톤이 `passed`로 전이되면 연결 검증 케이스를 자동 아카이브(`failed` 시 활성 유지).
    3. **읽기 전용 `Consult` 강제**: `SolveCaseAutonomously`가 `VerificationTarget != nil` 케이스를 `solveConsultation` 경로로 고정해 쓰기 워크트리·자동 커밋·자동 PR을 차단하고 파일 변조 시 `ErrConsultMutatedTree`로 실패 처리.
    4. **마일스톤 쓰기 스코프 제한**: `MCPCallerScope.VerificationTarget`으로 `nerv_release_update_milestone`(`checklist`/`comment`/`report` 확장 지원) 호출을 바인딩된 `(release_id, milestone_id)`로 한정하고 스코프 외 호출은 `ErrVerificationMilestoneScopeDenied`로 거부.
