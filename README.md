# NERV

[요구사항 정의서](docs/REQUIREMENTS.md) | [아키텍처 명세](docs/ARCHITECTURE.md) | [인간 중심 UX 설계](docs/UX_DESIGN.md) | [사용자 시나리오](docs/SCENARIOS.md) | [핵심 유스케이스](docs/USECASES.md) | [계약 스키마](docs/CONTRACTS.md) | [클래스 설계](docs/CLASS_DIAGRAM.md) | [운영 가이드](docs/OPERATIONS.md) | [웹 콘솔 설계](docs/WEB_UI.md) | [에이전트 가이드](docs/AGENT_GUIDE.md) | [원격 노드 연결](docs/REMOTE_NODES.md) | [콘솔 접근 제어](docs/CONSOLE_ACCESS.md)

> **상태: 코어 런타임, 단일 바이너리 내장 웹 콘솔(6개 압축 메뉴 IA · 컴패니언 하위 통합 탭 · 노드 전역 관리 분리), 통합 스케줄러(시스템 잡 + 컴패니언 자율 루틴), 릴리즈 생성 시 PR 자동 Merge, 실시간 실행 제어, 다중 스테이지 릴리즈·자가배포 파이프라인, 클러스터 합류·버전 동기화, 거버넌스 PR/GitHub·GitLab·Confluence·Prometheus MCP 및 양방향 문서 발행 구현 완료 (2026-12-23, v0.10.x).** 헥사고날 도메인 코어(`internal/core`), 구역 분리형 2계층 원장, 실물 마크다운/JSON 산출물 저장소(`/hub` 위키), 피드백/다중 이슈 묶음 연결 및 에이전트 댓글 종결/다중 배포 스테이지 순차 승격·`script` 마일스톤 자가배포·릴리즈 생성 시 포함 케이스 PR 자동 Merge(`auto_merge_prs`, 충돌 안전장치 포함)·자동 태그/Release·미종결 릴리즈 단독 아카이브 파이프라인(`core/delivery`, `app`), NERV 관리형 원격 PR/MR 생성(`auto_pr = true`) 및 거버넌스 MCP 도구(`nerv_github_*`, `nerv_gitlab_*`, `nerv_confluence_*`, `nerv_prometheus_query`), 결정 전 추가 지시 보내기 및 실행 중단(`app/steering.go`), 컴패니언(`/companions`)에게 질문(멀티세션 및 우측/모바일 반응형 에이전트 독 통합), 프로비저닝 위자드(`/setup`, `/workspaces/new`, 클러스터 합류 `?mode=join`) 및 mTLS 원격 피어 실시간 상태·버전 프로브/클러스터 업그레이드 동기화, 3종 격리 작업공간(`git worktree`)과 정량 지표 경쟁 실행(`fan_out`), 허용목록 러너, 5대 에이전트 런타임 실행기(`CLIDelegate`: `magi`, `agy`, `claude`, `codex`, `opencode`), 11종 외부 트래커/CI/GitOps/카나리/문서/인시던트 커넥터(`adapter/connector`: GitHub, GitLab(이슈·MR 운영/병합/브랜치 삭제·CI 실패 잡 로그 포함), Confluence, Argo CD, Prometheus, Jira 업무 항목(Work item), Linear, Sentry, Alertmanager, Slack, Webhook)와 옵시디언 호환 마크다운 Vault(양방향 완료 보고서 및 릴리즈 노트 발행 포함), 통합 백그라운드 스케줄러(`[scheduler]` 시스템 잡 + 컴패니언 주기적 자율 루틴 및 `/hub` 산출물 자동 발행), 비용 및 승인 품질 집계(`cost-ui` / `UsageProjection`, 기간·대상 필터), 위계 카테고리 탭 기반 설정·환경 진단 편집기(`settings-ui`), 서브커맨드별 분리 단축 CLI(`cmd/nerv`) 및 단일 바이너리 내장(`make install`) GWT 멀티모듈 웹 콘솔(`cmd/nerv-web` + `clients/web/ui`)이 구현 및 검증되어 있습니다.

**NERV**(`nerv`)는 여러 네이티브 AI 에이전트 런타임(**Magi** `magi`, **Google Antigravity** `agy`, **Claude Code** `claude`, **OpenAI Codex** `codex`, **OpenCode** `opencode` 및 도메인 MCP 에이전트)을 지휘해 소프트웨어와 MSA의 문제를 실제로 해결하고 지속 개선하는 **관리자용 문제 해결 및 운영 통제 런타임**입니다.

에이전트 간 토론은 다중 도메인 조율을 위한 보조 수단일 뿐입니다. NERV의 중심은 **“지금 어떤 케이스(`Case`)를 풀고 있고, 어느 진행 단계에 있으며, 관리자인 내가 무엇을 승인해야 하는가 — 그리고 각 컴패니언(Companion, 백엔드 `Seat`)과 정본 산출물이 보안 구역 경계를 어기지 않으면서 어떻게 축적되어 다음 문제를 더 정확히 푸는가”**에 있습니다.

---

## v0.10.108에서 시작하기

기본 설치에서는 로그인 후 구역과 워크스페이스를 확인하고 **업무 → 케이스**에서 일을 등록한다. 인증, 기본 업무와 원장 복구에 선택 패키지는 필요 없다. 저장소 연결과 배포 스테이지는 [온보딩 선택 항목](docs/onboarding/README.md)에서 별도로 구성한다.

- **문서를 검토하고 승인하려면** secure 관리자가 [내장 문서 승인 예제](docs/onboarding/package-v1.md)를 먼저 설정한다. 메뉴가 보이지 않을 때는 노드 허용과 해당 워크스페이스의 승인을 각각 확인한다.
- **루틴이 멈췄다면** [콘솔 안내](docs/AGENT_GUIDE.md)에서 실행 이력을 찾고 [운영 절차](docs/OPERATIONS.md)로 오류를 분류한다.
- **배포를 앞두고 있다면** [스테이지 점검표](docs/RELEASE_PROJECTS.md)에서 후보·서비스 등록·백업 증빙을 대조한다.

이 안내는 [v0.10.108](https://github.com/sayaya1090/nerv/tree/v0.10.108) 기준이다. 사용자 플러그인 SDK·서명 설치·격리 실행·버전 관리(#1311–#1316)와 케이스 간 선행 그래프·자동 재개(#1317–#1318)는 후속 개발 범위다.

## 도메인별 플러그인 분리 · v0.10.111 후보

```text
현재  셸 → 호스트 API → 내장 GitHub·릴리즈·업무·조직 원장
      셸 ← capability.updated ← 호스트 → read / command → 서명된 WASI
      셸 ↔ MessagePort ↔ 격리 iframe   호스트 ← data / writes 제안
제안  소비자 → 공통 서비스 계약 ← 공급자
      발행자 → 호스트 이벤트 라우터 → 승인된 구독자
```

| 단계 | 현재 | 분리 제안 |
|---|---|---|
| 1 | 외부 패키지 v1과 공간별 승인 | #1432 서비스 선택과 이벤트 계약 |
| 2 | GitHub 내장 | #1433 이슈·PR·Actions·Webhook 독립 배포 |
| 3 | 결합도 외부 예제와 분석 화면 예제 | #1434 결합도 인수, #1435 조직 분석 분리 |
| 4–5 | 릴리즈·배포와 에이전트 관리 내장 | 공급자 작업부터 분리하고 승인·감사는 코어에 유지 |
| 6 | 업무·문서·비용 관리 내장 | 도메인별 조회·보고부터 교체 가능하게 전환 |

[경계와 의존성](docs/ARCHITECTURE.md) · [공개 계약](docs/onboarding/external-plugin-v1.md) · [직접 구현과 SDK](docs/onboarding/protocol-demo.md) · [인수표](docs/onboarding/plugin-acceptance.md)

## 핵심 설계 방향

1. **대화가 아니라 ‘케이스(Case)’가 중심이다 (Toyota A3, Linear Triage)**
   - 관측 신호(장애, 지연, 테스트 실패, CVE)와 기능 요구는 이슈 분류를 거쳐 하나의 **케이스(해결 목표, 기준선 수치, 목표 상태)**로 묶입니다. 단일 도메인 문제는 토론 없이 곧바로 원인 및 해법 조사로 직행하고, 복수 도메인이 얽힐 때만 조율 단계를 거칩니다.
2. **가짜 진행률(%) 대신 ‘진행 단계(Phase)’와 ‘지연 위험(At Risk)’ 배지로 병목을 잡는다**
   - 진행 단계를 **원인 및 해법 조사(`Uphill`) → 실행 계획 승인 대기(`Crest`) → 실행 및 검증(`Downhill`)** 순서로 표시합니다. 시간 한도 절반을 쓰도록 재현 근거를 확보하지 못하면 **`지연 위험(At risk)`** 배지를 함께 띄우고, 투입 한도(`시간 한도` / `비용 한도` / `재시도 한도`)를 소진하면 실행을 중단시킨 뒤 결정 수신함으로 올립니다.
3. **콜드 스타트를 속이지 않는 ‘3단계 예측’과 ‘통합 작업공간 성적표’를 제공한다**
   - **일정 예측**: ① 실행 계획 승인 전에는 **조사 건전성과 잔여 한도**만, ② 실행 계획 승인 후라도 임계 경로 표본이 5건 미만(콜드 스타트)이면 **시간 한도와 검증 관문 수(`K/N`)**만 표시하며, ③ 모든 임계 경로 작업 표본이 5건 이상 쌓였을 때만 **몬테카를로 시뮬레이션 기반 `P50 / P85` 완료 구간**을 표시합니다.
   - **결과 검증과 병합**: 에이전트는 원본 브랜치에 직접 병합하지 못합니다. NERV 통합기가 통합 작업공간(`Integration Cell`)에서 위상 순서대로 병합하고 허용목록 검증 러너를 재실행한 뒤, **기준선 대비 실측 변화량(`Before → After`)**을 제시합니다.
4. **작업에 필요한 능력으로 컴패니언을 구성합니다.**
   - `nerv archetypes`와 웹 콘솔(`/companions`)은 템플릿별로 설치된 하네스, 엔드포인트가 제공하는 모델, 보안 구역, 어댑터의 도구, 입출력 지원을 대조합니다. 컴패니언마다 저장소, 산출물 범위, 행동 지침을 지정할 수 있습니다. [모델과 하네스 설정](docs/OPERATIONS.md#22-nervtoml-배포-보안-등급deployment_tier-및-엔드포인트-프로필-규격)
   - 케이스 직후 **작업 회고(`Reflection`)**가 검증된 에피소드를 기록하고, 유휴 시간 **지식 정리(`Dream`)**가 반복 확인된 교훈을 조건부 원칙(`applies_when`)으로 승격하며 오래된 항목을 토큰 예산(`4,096 토큰`) 내로 정리합니다.
5. **모델 연결 프로필까지 포함하는 보안 구역(`secure`) / 개방 구역(`open`)과 산출물 저장소를 운영한다**
   - 보안 구역(`secure`)은 인가된 사내/로컬/무보존 엔터프라이즈 모델 연결 프로필만 사용할 수 있으며 외부 네트워크가 차단됩니다.
   - 산출물/원장/피드백/에이전트 지식 등 **모든 데이터 경로에 동일하게 보안 구역 규칙이 적용**됩니다: `secure → open` 전달은 오직 **반출 승인 요청(스캐너 + 관리자 승인)**을 거쳐 **개방 구역에 게시**된 파생본(`@vN.public`)으로만 가능하며, `open → secure` 유입 데이터는 **정형 스키마 추출 격리(오염 차단)**를 거쳐야만 쓰기 작업이 소비할 수 있습니다.

---

## 문제 해결과 산출물/전문성 축적 흐름

```mermaid
flowchart LR
    S["관측 신호 / 목표"] --> T["1. Case 생성 & 오르막 조사<br/>역할 부족 시 표준 직군 배치 요청"]
    T --> D{"2. 관리자 결정 수신함<br/>헌장 비준, 직군 배치, 반출 승인"}
    D -->|승인| E["3. 내리막: Cell 격리 실행<br/>Magi, Antigravity, Claude, Codex, OpenCode"]
    E --> G["4. Verify Cell & 통합 재검증<br/>허용목록 러너 + 이종 모델 감사"]
    G --> H[("5. 공유 산출물 허브 등재<br/>정본 자산만 Zone 분리 게시")]
    G --> M[("6. 리플렉션 → 유휴 시 드림<br/>Zone 규칙 준수 하에 Dossier 공고화")]
    H -. "다음 Case 참조" .-> T
    M -. "초급 → 전문가 숙성" .-> E
```

---

## 관리자가 보는 4대 질문과 화면 요소

| 관리자의 질문 | NERV가 답하는 방식 |
|---|---|
| **지금 어디까지 와 있나?** | 케이스별 **언덕 위치**(오르막 탐색 / 정체 경보 / 정점 비준 대기 / 내리막 `K/N` 관문 통과 / 통합 검증) |
| **무엇을 개선해야 하나?** | 병목 지표, 실패 테스트, 상위 정본 변경으로 갱신이 필요한 하위 산출물(`Stale`)을 정렬한 **개선 백로그** |
| **내가 무엇을 결정해야 하나?** | **결정 수신함(Decision Inbox)**: 헌장 비준, **컴패니언 배치**, 케이스 제안(`case_propose` 인라인 편집 지원), 예산 연장/중단, 보안 반출 승인, 배포 승인, 에이전트 3축 페일오버 |
| **언제 끝나고 결과는 어떨까?** | 우선순위가 명확한 **오르막 건전성 → 콜드 스타트 타이머 → 몬테카를로 P50/P85 ETA** + **Before/After 실측 성적표** |

---

## 일부러 하지 않는 것 (Non-Goals)

- **LLM이 임의의 검증 셸 명령어(`verify_cmds`)를 합성하게 두지 않는다.** 헌장의 모든 검증식은 운영자가 등록한 허용목록 검증 러너 ID와 고정 인자 규격만 호출할 수 있습니다.
- **하네스 이름만으로 보안 구역을 믿지 않는다.** `secure` 구역 여부는 실행 바이너리가 아니라 연결된 **모델 엔드포인트 프로필과 OS 네트워크 격리**로 강제합니다.
- **외부 웹/트래커 원문을 쓰기 권한이 있는 보안 에이전트 프롬프트에 직접 넣지 않는다.** 외부 유입 자료(`open` 구역은 물론 `secure` 구역 커넥터로 수렴된 이슈/웹훅 본문 포함)는 모두 `external_sourced: true` 오염 상태로 격리되며, 정형 추출(`strict_extract`) 또는 관리자 검수(`untaint_approve`)를 거쳐 프롬프트 인젝션 경로를 끊습니다.
- **검증 안 된 실패 추측이나 타 보안 구역의 내부 메모를 직무 보관함에 섞지 않는다.**

---

## 설계 및 운영 산출물 안내

- [사용자 요구사항 정의서 (SRS)](docs/REQUIREMENTS.md) — 닫힌 SDLC 고리(`Feedback → Issue → Case → Release`), 도메인 ER 다이어그램, 기능 요구사항(`FR-01`~`08`), 품질 속성 시나리오(`QAS-01`~`04`)
- [에이전트 협업과 업무 분장](docs/AGENT_COLLABORATION.md) — 역할표 갱신, 상주 세션, 하위 케이스 위임과 결과 회신
- [에이전트 구성 진단과 프로비저닝 설계안](docs/ORG_OPTIMIZATION.md) — 결합도 관측, 대안 비교, 수신함 승인과 복구 기준
- [상세 아키텍처 명세](docs/ARCHITECTURE.md) — 계층/원장 분리, 언덕 상태머신, 몬테카를로 예측, 모델 엔드포인트 기반 Zone 통제, 통합 병합 절차, 외부 커넥터 경계, 9대 직군 및 리플렉션/드림 설계
- [인간 중심 인터페이스 & UX 디자인 명세](docs/UX_DESIGN.md) — 7초 판단 4단 카드, 생명주기 추적 리본, 암기 제로 키보드/CLI 단축 조작, 반출 심사 및 배포 잠금 UI, MD3 토큰/테마 체계
- [종단간 사용자 시나리오](docs/SCENARIOS.md) — 제로베이스 도입(`S-00`)부터 온콜 장애 해결/혼합 구역 반출 협업/쿼터 페일오버/인젝션/재오픈 차단/폐쇄망 오프라인 운용(`S-05`)까지의 시간순 실무 흐름
- [핵심 유스케이스 및 검증 추적표](docs/USECASES.md) — `UC-01`~`UC-10` 시퀀스 다이어그램, 실패/복구 흐름 및 자동화 테스트(`Test*`) 1:1 매핑
- [표준 용어집](docs/ARCHITECTURE.md#운영-범위와-릴리즈-용어)와 [배포 스테이지 및 승격 파이프라인 설계](docs/RELEASE_PROJECTS.md)
- [데이터/산출물/직군 계약](docs/CONTRACTS.md) — 전역/케이스 원장 어휘, 오염 해제(`untainted_via`), 결정 카드, 공유 산출물, 피드백/이슈/릴리즈/외부 링크, `Pact`, `UsageProjection` 및 REST/WebSocket 정본 스키마
- [도메인/포트/어댑터 클래스 다이어그램](docs/CLASS_DIAGRAM.md) — 코어 엔티티 및 헥사고날 포트/어댑터 구조도
- [런타임/CLI 운영 및 검증 가이드](docs/OPERATIONS.md) — `.nerv` 물리 레이아웃, `nerv.toml` 설정, `nerv` CLI 전 명령어 레퍼런스, 내장 러너 및 즉시 롤백 절차
- [에이전트 시스템 가이드 및 콘솔 UI 계약](docs/AGENT_GUIDE.md) — 표준 용어집, 6개 압축 콘솔 메뉴 IA(컴패니언 하위 통합 탭 포함), Canonical CSS Selector, 릴리즈·아카이브·MCP 가드레일
- [원격 노드 연결](docs/REMOTE_NODES.md) — mTLS 인증서 지문 피닝 기반 피어 컴패니언 발견, 클러스터 합류(`/workspaces/new?mode=join`), 실시간 상태·버전 동기화 및 `/inbox` 승인·검토 원격 핸드오프
- [콘솔 접근 제어](docs/CONSOLE_ACCESS.md) — 계정·역할(`admin`/`operator`/`member`/`viewer`), OIDC/비밀번호 로그인, 워크스페이스·구역 경계
- [웹 콘솔 아키텍처 명세](docs/WEB_UI.md) — `handbook` 기반 GWT 멀티모듈(`nerv-bridge`, `ui-components`, `shell-ui` 외 화면 모듈 8종: `inbox`, `cases`, `hub`, `seats`, `releases`, `agents`, `cost`, `settings`), Go BFF 단일 WebSocket 통합 이벤트 스트림 + `sayaya-rx`, 다크/라이트 테마, 다국어 및 Playwright 검증 규약

### OS 커널 샌드박스 요구사항

- **macOS**: 내장 `/usr/bin/sandbox-exec`
- **Linux**: `bubblewrap` (`bwrap`) **`>= 0.5.0`** (`--perms` 옵션 필수; Ubuntu 20.04 기본 패키지 `0.4.0`은 미지원이므로 `0.5.0+` 빌드/설치 후 서비스 `PATH` 앞쪽에 배치해야 하며 `nerv doctor`로 사전 확인 가능)

### Optional judgment connector

An integration with provider `llm_judge` selects an OpenAI-compatible Chat Completions API and model for its zone. It evaluates case and step completion, related-case suggestions, Todo plans, and seat recommendations. Configure at most one judge per zone. Omitting it uses native harness events and existing workflow checks without model calls.

```toml
[integrations.review]
provider = "llm_judge"
zone = "secure"
api_base_url = "https://models.corp.internal/v1"
model = "review-model"
auth_env = "NERV_JUDGE_TOKEN"
```

The secure judge connects to a private IP. Agent runtime cards show the latest reported quota window. To supply a measurement, run e.g. `nerv agents report -delegate codex -zone secure -remaining 37 -limit-usd 80 -used-usd 50.4 -reset 15:00`. Case budgets are tracked separately from provider limits.

Imported issues retain their source labels, repository, and original posting time when supplied. The issue triage panel supports tag filters (OR within a group, AND across groups) and newest/oldest ordering. External issues without a source timestamp display their NERV import time. Recognized error codes and attachment links are extracted locally. With a judge configured for the issue's zone, NERV also suggests a request type, related features and eligible target repositories. Set `issue_features = ["Agent chat", "Issue sync"]` on the importing GitHub/GitLab integration to define the project's feature vocabulary, or on the judge integration as a zone default. A manager's request-type override persists across imports.
