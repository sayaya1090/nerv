# NERV Agent System Guide & Console UI Contract

이 문서는 NERV 운영 콘솔과 에이전트 MCP(`nerv_system_guide`, `nerv_ui_guide`, `nerv_render_diagram`)가 함께 참조하는 단일 진실 공급원(Single Source of Truth)입니다. 콘솔 화면 구성, 표준 용어, DOM 선택자가 변경되면 이 문서를 함께 갱신합니다.

## 도메인 전담자 개발 절차

1. [분장표](AGENT_COLLABORATION.md)에서 저장소·기준 SHA·수정 경로와 담당자를 고정한다. 도메인 전담자는 독립 모듈의 계약 구현, 권한 선언, 고유 회귀, 버전별 배포와 복구 설명을 소유한다. 모노리포에서도 별도 빌드와 인수가 가능해야 한다.
2. [공개 계약](onboarding/external-plugin-v1.md)으로 부족하면 최소 입력·출력, 이벤트, 권한, 거부 예와 기존 소비자 영향을 코어에 제출한다. 코어와 소비자가 버전·호환·폐기 계획을 합의한 뒤 병렬 개발한다. UI/UX에는 비식별 예제와 로딩·빈값·부분 실패·회수 상태를 전달해 시각화와 브라우저 검사를 맡긴다.
3. [독립 호스트](onboarding/protocol-demo.md)와 고유 기능을 먼저 시험한다. 코어 바이너리 하나로 최초 미설치, 승인 후 활성, 제거 후 재기동마다 동일한 공통 회귀를 두 공간에서 반복한다. 활성 상태에는 실제 배포본의 고유 기능과 거부 검사를 더한다. 비활성·장애·교체·롤백·권한 회수, 필수·선택 의존 변화와 구독 해제도 구분한다.
4. Release QA에 [인수표](onboarding/plugin-acceptance.md)와 재현 명령을 전달한다. QA가 후보·배포본 해시를 독립 대조하고 상태별로 다시 실행한다. 필요한 CI 작업·테스트가 누락되거나 건너뛰면 인수를 보류한다. 서비스 범위는 sdk/services.md 참조.

- secure 노드 관리자만 `/settings`의 `#open-codex-managed-panel`에서 open 전용 `open_codex_managed` 프로필과 컴패니언을 연결한다. 프로필 저장 및 할당 후 기기 로그인, 인증·모델 테스트, 승인 순으로 진행한다. `POST /api/settings/open-codex`는 `workspace_id`, `seat_id`, `profile`, `model`과 `action`(login/test/approve/revoke)을 받는다. 로그인 코드를 채팅이나 산출물에 복사하지 않는다. 승인 대상과 실제 수동·예약 실행 검증 방법은 OPERATIONS.md를 따른다.

## 1. 표준 용어 (한국어 / 영어)

| 표준 레이블 | 의미 | 예시 |
|---|---|---|
| 노드 / Node | NERV가 실행되는 인스턴스 | 사내 테스트 머신 |
| 컴패니언 / Companion | 역할(R&R)·행동 지침·업무 기억(Dossier)을 유지하며 팀과 함께 일하는 상주 AI 동료 (백엔드 `Seat`, 경로 `/companions`, API `/api/seats`) | backend-dev |
| 워크스페이스 / Workspace | 팀이 함께 일하고 사용자별 역할과 저장소/컴패니언 범위를 정하는 공간 | 커머스팀 |
| 저장소 / Repository | NERV 인스턴스에 등록되어 케이스와 릴리즈에 사용하는 Git 저장소 (`[repos.*]`) | payments-api |
| 커넥터 / Connector | GitHub, GitLab, Jira, Confluence, CI 등 외부 서비스 인증 및 통신 설정 (`[integrations.*]`) | 사내 GitHub 연결 |
| 배포 스테이지 / Deployment stage | 출시할 환경, 브랜치, 릴리즈 저장소, 선행 승격 순서(`upstream_targets`), 승인 및 검증 정책 프로필 (백엔드 `delivery.Project`, `/api/projects`) | 스테이징, 운영 |
| 릴리즈 저장소 / Release repository | 이번 릴리즈의 후보 커밋을 가져오는 대상 저장소 (`target_repo_id`) | payments-api |
| 릴리즈 / Release, 배포 / Deployment | 릴리즈는 함께 내보낼 변경과 버전/검증 계획, 배포는 그 버전을 각 배포 스테이지에 순차 반영하는 일 | v2.4.0을 스테이징 후 운영에 배포 |

## 2. 콘솔 화면 및 실제 경로

**컴패니언별 업무** — 컴패니언 상세에서 **업무** 탭(`[data-seat-hub-tab="work"]`)을 선택한다. `/companions/<SEAT-ID>?tab=work` 아래의 케이스·루틴·실행 이력은 각각 `&view=cases`, `&view=routines`, `&view=runs`로 연다. 담당자는 해당 컴패니언으로 고정된다. 루틴 등록은 `/agents?seat=<SEAT-ID>&new_routine=1`이다.

릴리즈 후속 검증은 기존 케이스에서 진행한다. 선행 검증만 기다리는 경우 `nerv_release_update_milestone`의 `blocked`와 `prerequisite_ids`로 선행 ID 전체를 기록한다. 추가 보류는 `block_reason`과 `needed_evidence`를 함께 명시한다. [선행 검증 대기와 재판정](RELEASE_TEST_MILESTONES.md)을 참고한다.

자체 배포 후 검증이 멈췄다면 현재 릴리즈의 후보 SHA와 검증 케이스에서 담당 세션·동료 결과·결정 수신함을 먼저 확인한다. 활성 실행이 비어 있어도 수동으로 중복 위임하지 않는다. 복구 절차는 [릴리즈 검증 안내](RELEASE_TEST_MILESTONES.md)를 따른다. 신규 계획의 담당자는 **배포 스테이지**(`/releases/stages/<STAGE-ID>`)의 인라인 `agent_auto` 카드에서 **실행 컴패니언 (선택)**(`[data-ms-field="owner_seat"]`)으로 확인한다. 이 설정을 바꿔도 기존 위임은 이전되지 않는다.

대시보드에서 시작하며 직접 링크로 로그인하면 원래 목적지를 유지한다. 현재 구역과 역할에 따라 메뉴가 달라진다. 컴패니언·런타임·비용은 `#companion-subtabs`에서 전환한다.

| 경로 | 메뉴 | 역할 |
|---|---|---|
| `/dashboard` | 대시보드 | 상단 도구 바로 아래 컴패니언 업무 현황, 이어서 업무 흐름과 릴리즈 상태 확인 |
| `/inbox` | 결정 수신함 | 에이전트 질문, 원격 노드 핸드오프 승인, 릴리즈 배포/예외 승인 결정 카드 처리 (`.inbox-inline-preview` 인라인 근거 미리보기 지원) |
| `/work` | 업무 | 전체 업무, 케이스, 루틴, 실행 이력 |
| `/companions` | 컴패니언 | 상세의 업무 탭에서 담당 업무와 실행 이력 조회 |
| `/releases` | 릴리즈 및 배포 | 릴리즈 파이프라인 보드(`/releases`, 상세 상단 `#release-primary-cta-bar` · 후보 SHA/브랜치 원클릭 복사 · `.card-meta-details`), 새 릴리즈 작성(`/releases/new`, 포함 케이스 PR 자동 Merge `#new-rel-auto-merge` · 실시간 진행 다이얼로그 및 충돌 자동 해소·재머지), 릴리즈 편집(`/releases/<REL-ID>/edit`), 배포 스테이지 관리(`/releases/stages`) |
| `/agents` | 컴패니언 › 런타임 / Runtimes | `#companion-subtabs` 하위 탭: 실행 중인 컴패니언 프로세스 모니터링(상태별 필터 칩 + 검색) 및 **통합 스케줄러 정본 화면**(`#scheduler-panel`, 시스템 잡 + 컴패니언 자율 루틴 CRUD `#scheduler-routines-section` · `#routine-editor-form`, `/agents?seat=<id>&new_routine=1` 딥링크 및 자동 스크롤 지원) |
| `/hub` | 산출물 허브 (`ARTIFACTS`) | 좌측 경로 트리(검색/상태 필터/버전 전환)와 우측 컨플루언스형 마크다운 문서 본문 열람, 비식별 반출 요청, 하단 파생 계보 그래프 |
| `/cost` | 컴패니언 › 비용 · 품질 / Cost & quality | `#companion-subtabs` 하위 탭: 컴패니언(`COMPANION EFFICIENCY`)/하네스/케이스/릴리즈별 토큰 사용량 및 비용 통계 (기간 필터 칩: 전체/최근 7일/최근 30일 + 대상 검색) |
| `/settings` | 설정 및 진단 (`SETTINGS`) | 노드 관리 4개 위계 카테고리 탭(`노드 상태·핵심 정책` / `워크스페이스·운영 자원` / `클러스터·원격 협업` / `접근 제어·개인 환경`), 피어 실시간 상태·버전·클러스터 업데이트, 워크스페이스 스코프 설정(서버/워크스페이스 설정과 개인 브라우저 표시 설정 구분) |
| `/workspaces/new` | 새 워크스페이스 통합 프로비저닝 (`PROVISION`) | 첫 단계 프로비저닝 방식 선택(새 로컬 워크스페이스 4개 모듈: 저장소·컴패니언·외부 커넥터·릴리즈 스테이지 / 기존 원격 클러스터 합류 `?mode=join` 2개 모듈: 저장소·컴패니언), 복수 저장소/컴패니언, 사전 검증(`다시 검증` 하단 푸터 통합) 및 대화형 가이드 |
| `/setup` | 무설정 최초 실행 부트스트랩 (`SETUP`) | `nerv.toml` 미존재 시 1회성 토큰 잠금 해제 후 독립 노드(6개 모듈) 또는 기존 클러스터 합류(`join_cluster`, 2개 모듈) 온보딩 프로비저닝 (완료 즉시 비활성화) |

### 화면별 안내 / Console walkthrough

`/onboarding`은 **시작하기 · 온보딩 / Get started · Onboarding**이다. 환경 진단과 설정 진행 상황을 확인한다. **업무 / Work** 탭은 `/work/cases`(케이스 / Cases), `/work/routines`(루틴 / Routines), `/work/runs`(실행 이력 / Run history)로 연결된다. **릴리즈 및 배포 / Releases & deployments**에서 **배포 스테이지 / Deploy Stages**는 `/releases/stages`로 연다.

| 화면과 action_id | 한국어 안내 | English guidance |
|---|---|---|
| `/dashboard` · `dashboard.workloads` | 데이터가 있으면 **컴패니언 업무 현황**에서 최근 활동과 수행 중·완료·예정 업무를 비교한다. | **Companion workloads** appears first below the toolbar when data is available. Compare recent activity, running, completed and upcoming work. |
| `dashboard.reorder` · `dashboard.resetOrder` | **순서 편집**에서 드래그하거나 화살표를 사용한다. 편집 중에는 **편집 완료**가, 사용자 지정 순서가 있으면 **기본 순서**가 보인다. | Select **Reorder**, drag or use the arrows, then select **Done**. **Reset order** appears when a custom order exists. |
| `/work/cases` · `case.kanban` | **진행 단계별 케이스 칸반**에서 위에서 아래로 단계를 찾고 각 레일 안에서 가로로 이동한다. **이전 카드**와 **다음 카드**로 한 화면씩 이동한다. | In **Case kanban by phase**, scan phases vertically. Scroll horizontally within a track or use **Previous cards** and **Next cards**. |
| `/work/cases/{id}` | 케이스 상세 하단의 **보고서 발행 ({0})**에서 실제 위키 대상을 확인한다. 대상 표시명이 없는 기본 버튼은 **보고서 발행 (위키)**다. | Check the destination in **Publish report ({0})**. The generic button reads **Publish report (Wiki)**. Confirm the target before publishing. |
| `/releases/{id}` · `release.backmerge` | **운영 배포 후 역병합**에서 **현재 상태**와 **다음 조치**, 시도 횟수, 다음 재조회 시각 및 제공된 링크를 확인한다. | In **Post-deployment back-merge**, check **Current status**, **Next action**, attempts, next check and available PR, CI, workflow, job or case links. |
| 현재 화면 · `dock.companion` | **대화할 에이전트 선택** 목록의 배지는 컴패니언별 미읽음 수다. 선택기를 닫으면 다른 컴패니언의 합계가 보인다. **코드 복사**는 해당 블록만 복사한다. | **Select companion to chat with** shows unread counts per companion. The closed selector counts other companions. **Copy code** copies one block. |

`nerv_ui_guide` 예시로 `{"commands":[{"type":"highlight","action_id":"release.backmerge","target_id":"REL-42"}]}`를 사용한다. 실제 릴리즈 ID로 교체하고 `stage_id`는 생략한다. 패널이 없으면 역병합 성공으로 판단하지 않는다. 위키 대상이나 코드 블록이 여러 개면 첫 버튼을 임의로 지정하지 않는다. 동적 대상은 확인 후 안내하고 발행은 사용자가 결정한다.

`not_queued`는 가이드 명령이 탭에 전달되지 않았다는 뜻이다. 같은 좌석·세션에서 케이스를 실행 중이면 독 메시지가 해당 작업에 전달될 수 있다. 이때 `reply_operator`의 `delivered=true`는 대화 회신만 확인한다. 케이스 실행이 끝난 뒤 독에서 다시 요청한다. 재시도마다 새로 받은 `commands[].command_id`와 `results[].command_id`를 대조하고 `status=success`와 현재 언어의 대상 표시명을 확인한다.

**플러그인 관리**와 문서 승인·루틴 경로는 `nerv_system_guide(doc="AGENT_GUIDE.md", section="v0.10.108 · 관리 화면을 찾을 때")`로 조회한다.

### 컴패니언의 새 세션 작업 선호

컴패니언 상세의 **기억** 탭에 있는 **새 세션 작업 선호**는 같은 대화 재개, RoleDossier 업무 기록, 제공자가 스스로 생성한 기억과 구분한다. 보안구역의 한 워크스페이스에만 속한 신규·기존 Codex와 Antigravity 컴패니언은 설정이 없으면 **활성 · 저장된 선호 없음**으로 시작한다. **기본 설정 적용 중** 안내를 확인할 수 있다. 일반 업무를 시작할 때 규칙 선택이나 기억 요청은 필요 없다. 관리자가 원하는 경우에만 규칙 한 개를 지정한다. 다른 규칙을 선택하면 이전 규칙을 교체한다. 공유 좌석, 홈 충돌, 소속 미확인 또는 개방구역에서는 사용할 수 없다. 읽기 전용 QA도 관리자가 지정한 규칙을 적용받을 수 있으며 저장소 쓰기 권한은 변하지 않는다.

- **결론부터 간결하게**, **테스트와 미확인 항목 요약**, **회상 테스트 표식** 중 하나를 선택할 수 있다. 설정은 워크스페이스, 구역, 좌석 및 제공자별로 분리한다. 대화에서 임의 텍스트를 자동 추출하거나 홈, 인증정보, 대화 DB를 다른 세션으로 복제하지 않는다.
- **사용 중지**는 저장된 선택을 남기고 네이티브 옵션도 끈다. **선호 삭제**는 저장된 규칙과 관리 지침의 해당 규칙을 지우고 중지 상태를 남긴다. 두 동작 모두 재시작 후에도 유지된다. **선호 사용**으로 다시 켜도 꺼진 자동 기억은 별도로 **Codex 자동 기억 켜기**를 선택해야 한다. 변경은 다음 요청부터 적용한다. 이미 실행 중인 요청, 기존 대화 내용 및 제공자의 자체 기록까지 삭제하지 않는다. 비관리자에게는 저장된 규칙 이름과 변경 버튼을 표시하지 않는다.
- Codex는 격리 홈의 `.codex/AGENTS.md`를 읽는다. 미설정이면 자동 기억을 기본 요청한다. **Codex 자동 기억 끄기**로 명시 선호만 유지할 수 있다. 다음 샌드박스 실행에서 같은 바이너리의 `--enable memories -c features.external_agent_memory_import=false -c memories.dedicated_tools=true features list`가 `memories stable true`를 반환할 때만 exec 또는 app-server에 옵션을 지정한다. Codex 0.180.0에서는 전용 검색 도구로 격리 홈의 개별 요약도 조회할 수 있다. 기능 목록은 전용 도구의 실제 호출 여부를 알려 주지 않는다. 표시값은 최근 기능 검사 결과이며 요약 생성이나 회상 성공을 보장하지 않는다. [0.180.0 기본 설정](https://github.com/openai/codex/blob/rust-v0.180.0/codex-rs/config/src/types.rs)은 마지막 활동 후 6시간, 한도 25% 이상 잔여를 요구한다. 생성 및 사용 설정, 적격 대화, 이후 처리 기회가 필요하다. 격리 홈을 바꾸면 이전 홈의 자동 기억 DB는 이어지지 않는다.
- Antigravity는 격리 홈의 `.gemini/GEMINI.md`에 지정 규칙을 적용한다. print 모드의 `--disable-slash-commands`를 유지한다. `/learn`은 수동 승인 절차다. [print·상주 ACP 자동 기억 검증과 재검증 조건](antigravity-memory.md)을 참고한다.
- `GET /api/seats`의 워크스페이스 응답에서 `seat_memory[seat_id]`를 확인한다. `disabled`, `empty`, `configured`, `stage_failed`, `restricted`, `unsupported`는 명시 선호의 상태다. `POST /api/seats/{seatID}/memory`에는 `operation` 하나를 보낸다. 허용값은 `enable`, `brief`, `tests`, `marker`, `native_on`, `native_off`, `disable`, `delete`다. 네이티브 옵션은 Codex 전용이다.

#### 기본값 이행 및 격리

기존 설정 파일의 선호와 중지 상태를 유지한다. 기존 파일에 자동 기억 선택이 없으면 꺼진 상태를 유지한다. 이전 버전의 삭제는 파일을 지웠으므로 한 번도 설정하지 않은 경우와 구분할 수 없다. 이 경우 기본 활성화 대상이다. 과거에 삭제한 좌석의 사용을 계속 중지하려면 업데이트 후 첫 업무 전에 관리자가 **사용 중지**를 적용한다. 설정을 읽을 수 없거나 손상된 경우에는 접근을 제한한다. 설정 파일을 직접 지우면 기본값이 복원될 수 있다.

`defaulted`는 기본값 적용 여부, `enabled`는 선호 기능, `native`는 자동 기억 요청이다. `runtime=pending`은 검사 대기, `enabled`는 지원 확인과 실행 옵션 지정, `unsupported`와 `restricted`는 미지원 또는 확인 제한이다. 실행 옵션 지정만으로 프로세스 시작이나 실제 회상을 판정하지 않는다. 최초 요청에 격리 홈을 좌석의 정책에 연결한다. 다른 워크스페이스나 재등록된 좌석이 해당 홈을 다시 사용하면 자동 기억을 제한한다. 이때 새 격리 세션을 사용한다.

관련 맥락의 선별·중복 정리·정정 반영은 지원하는 제공자가 해당 홈 안에서 처리한다. 현재 지시와 접근 권한을 우선하고 인증정보·민감정보·다른 에이전트 대화를 기억하지 않도록 지시하며 Codex 외부 에이전트 기억 가져오기를 끈다. 제공자의 내용 필터링이나 처리 시점까지 보장할 수 없으므로 민감정보를 입력하지 않는다. NERV는 제공자의 원문을 수집하거나 다른 격리 홈으로 복사하지 않는다. 별도 홈의 새 대화에는 자동 기억이 이어지지 않는다. Antigravity 자동 기억은 #1123에서 별도 검증한다.

**최근 실행 준비 시 세션 요약 파일**은 Codex 기능 검사 시 해당 홈의 `.codex/memories_v2/memory_summary.md`와 기존 `.codex/memories/memory_summary.md`를 확인한다. 개별 대화 요약은 집계하지 않는다. 통합 파일이 비어 있는지, 내용이 있는지, 경로 확인이 제한되는지를 표시한다. `seat_memory` 응답의 `summary` 값은 각각 `absent`, `present`, `restricted`이고 `checked_at`은 검사 시각(UTC)이다. 파일 내용과 경로는 기록하지 않는다. 이 값은 최근 검사 시점의 관측으로, 이후 파일 변경이나 실제 모델의 회상 성공까지 확인하지 않는다.

[새 세션 재현 및 검증 결과](#새-세션-재현)는 부록을 참고한다. MCP에서는 `section="새 세션 재현"`으로 조회할 수 있다.

### 화면과 답변 대조

[동작 대조표](guide-actions.json)는 셸의 `guide-actions.mjs`와 화면별 번역 팩에서 생성한다. `nerv_system_guide` 기본 응답의 `actions`도 같은 표를 사용한다. 각 행은 동작 ID, 경로, 탭 또는 버튼 선택자, 번역 키와 두 언어의 대조용 문구를 제공한다. 빈 경로는 현재 화면을 유지한다. `{id}`에는 `target_id` 원본을 전달하면 서버가 경로 조각으로 인코딩한다. 로그인 계정·구역·워크스페이스를 바꾸지 않는다.

- 대화 언어로 설명하고 현재 콘솔 언어로 메뉴와 버튼을 인용한다. 동적 동작은 `highlight` 또는 `attention`으로 확인한 뒤 같은 명령의 `results[].label`을 쓴다. 언어 전환 뒤에는 다시 확인한다. 표시명이 없거나 숨김·중복·비활성·권한 부족이면 클릭을 지시하지 않는다. 아이콘은 현재 접근성 이름과 위치를 함께 설명한다.
- `/agents`는 조직 · 활동 그룹의 컴패니언 → `companions.agents` 탭이다. `menu.agents`와 서버의 “런타임 및 활동”은 탭 이름이 아니다. 상세의 `?tab=activity|memory|work|config|cost`는 노출된 탭만 사용한다. 설정은 `settings.core|resources|cluster|access`에서 권한에 따라 보이는 탭만 연다.
- 상단 결재 아이콘은 `inbox.drawer`, 펼친 드로어의 전체 화면 링크는 `inbox.full`이다. `/inbox`로 직접 이동하면 전체 페이지다. `/onboarding`은 초기 안내, `/setup`은 최초 설정, `/workspaces/new`는 관리자용 워크스페이스 생성이다.
- 이전 안내 “스테이징에서 Deploy stage를 누르세요”는 번역에만 있는 `releases.gate.deployStageShort`를 잘못 인용한다. 예를 들어 `{"type":"highlight","action_id":"release.deploy","target_id":"REL-42","stage_id":"staging"}`가 영문 UI에서 성공하고 표시명이 확인되면 “REL-42의 staging 상세 상단에서 ‘Deploy this stage’를 확인하세요”라고 안내한다. 한국어 표시는 ‘이 스테이지 배포 실행’이다. 준비 완료·선행 충족·운영 권한이 필요하다. 운영도 해당 운영 스테이지 ID로 다시 확인한다. 승인 요청은 `release.request`, 승인 결정은 수신함, CI 재실행은 `release.rerun`이다. 워크플로가 여러 개면 `release.rerun`에 동일 릴리즈의 `target_id`, `stage_id`와 정확한 `milestone_id`를 함께 전달한다. 어떤 버튼도 대신 실행하지 않는다.
- 이전 `/projects`는 `/releases/stages`, `/projects/<ID>/edit`는 `/releases/stages/<ID>`에 대응한다. 같은 경로의 쿼리·해시 변경도 별도 이동이다.
- 예시 `{"type":"fill","target_id":"UI/UX","fields":{".seat-switch-responsibility":"업무 예시",".seat-switch-instructions":"지침 예시"}}`는 관리 권한이 있을 때 `/companions/UI%2FUX/edit` 설정 탭을 열고 Material 호스트에 입력한다. 하위 textarea를 찾거나 저장을 누르지 않는다.
- `queued`는 접수 수다. `command_id`별 `results`를 확인한다. 복수 입력의 `fields`는 `commands[].field_order` 순서다. `success`만 확인된 성공이며 `partial`은 항목별 상태를 설명한다. `dirty`는 기존 초안 보호, `mismatch`는 값 또는 화면 불일치, `timeout`은 화면 대기 만료다. 취소·응답 미수신(`unconfirmed`)·미접수(`not_queued`)는 완료로 보고하지 않는다. 입력 원문은 회신하지 않는다.

### 2.1 업무 목록과 상세 이동

현재 구역과 워크스페이스의 메뉴 및 조회 권한을 먼저 확인한다. 주소의 ID는 조회된 원본 값을 경로 조각별로 URL 인코딩한다. 예시의 꺾쇠 자리표시자를 그대로 전송하지 않는다.

| 업무 탭 | 목록 | 상세와 다음 행동 |
|---|---|---|
| 전체 업무 | `/work` | `.work-tabs`에서 탭 전환. `.work-tools input[name="q"]`로 검색하고 유형·담당자·상태를 좁힌 뒤 `.work-title` 링크를 연다. 전체 업무와 컴패니언 업무 목록에서 보관한 케이스는 기본 제외된다. **아카이브 포함**(`.work-tools input[name="include_archived"]`, `?include_archived=1`)으로 함께 볼 수 있다. 보관하지 않은 완료 건과 실행 이력은 유지된다. |
| 케이스 | `/work/cases` | `/work/cases/<CASE-ID>`에서 진행 상황과 연결된 실행 이력을 확인한다. 등록은 `/work/cases?create=1`로 이동해 `#new-case-goal`에 입력하고 `#submit-new-case`를 강조한다. |
| 루틴 | `/work/routines` | `/work/routines/<ROUTINE-ID>`는 반복 업무의 설정 상세다. **편집**은 `/agents?seat=<SEAT-ID>&edit_routine=<ROUTINE-ID>`의 `#routine-editor-form`으로 연결된다. |
| 실행 이력 | `/work/runs` | `/work/runs/<RUN-ID>`에서 한 번의 실행 결과·오류와 제공된 산출물을 확인한다. 루틴 상세의 **실행 이력**은 `/work/runs?routine_id=<ROUTINE-ID>`이며 개별 실행에는 목록의 실행 ID를 쓴다. |

**컴패니언 표시 이름과 ID** — `/companions`에서 컴패니언을 등록하면 서버가 `seat_id`를 발급한다. 편집 폼의 **표시 이름**(`.seat-switch-id`)은 `display_name`이다. 대화, 담당자 지정, URL, 가이드의 `target_id`에는 조회한 `seat_id`를 그대로 쓴다. 기존 컴패니언의 ID가 예전 이름과 같아도 이름을 바꾼 뒤에는 그 ID를 유지한다. 이름을 다른 컴패니언이 다시 쓰더라도 대화는 원래 ID에 남는다.

이전 버전에서 이미 ID가 바뀐 경우 같은 구역의 원장에 이름 변경·신규 등록·기존 ID 폐기가 함께 기록된 이력만 연결한다. 이전 ID가 재사용되거나 세션 경로가 충돌하면 자동 연결을 보류한다. 이때 표시 이름만으로 소유자를 추정하거나 세션 폴더를 덮어쓰지 않는다. 소유자를 확인할 수 없어 재개가 거부되면 새 세션으로 시작한다. 새 세션의 소유 기록은 세션 홈과 별도로 보관하므로 기존 폴더의 수정 시각을 바꿔도 이전 대화에 접근할 수 없다.

**기존 북마크 호환** — `/seats`는 컴패니언 목록의 이전 경로다. `/cases`와 `/cases/<CASE-ID>`는 각각 업무의 케이스 목록과 상세로, `/cases/new`는 등록 폼으로 이동한다. `/routines`는 `/work/runs?type=routine`, `/routines/<ROUTINE-ID>`는 루틴 설정 상세, `/routines?run=RRUN-123`은 `/work/runs/RRUN-123`으로 이동한다. 나머지 쿼리와 해시는 유지한다. 컴패니언의 `?tab=routines`는 `?tab=work&view=routines`로 바뀐다. 브라우저 경로 변경은 `/api/cases` 등 서버 API에 적용하지 않는다.

### 2.2 릴리즈 및 배포 안내

1. **릴리즈 파이프라인**(`#rel-tab-board`)에서 **새 릴리즈 계획 수립**(`#rel-new-btn`)을 누르면 `/releases/new`가 열린다. 기존 계획은 `/releases/<REL-ID>/edit`로 연다. 후보 SHA와 전용 브랜치(`#new-rel-branch`), 포함 케이스, 자동 병합 여부를 확인한다.
2. **배포 스테이지**(`#rel-tab-projects`, `/releases/stages`)에서 **배포 스테이지 추가**(`#proj-new-btn`)는 `/releases/stages/new`로 이동한다. 수정은 `/releases/stages/<STAGE-ID>`로 직접 이동한다. `#proj-repo` 선택 후 `#proj-name`, 같은 저장소의 선행 단계(`#proj-upstream-targets`)를 확인한다.
3. 고급 설정(`#proj-advanced`)을 펼쳐 **3. 검증 관문 정책**으로 이동한다. **검증 관문 정의 방식**(`#proj-ms-source`)이 `repo_file`이면 인라인 편집기는 숨겨진다. 인라인 편집 시 **검증 항목 추가**(`.proj-ms-add`)를 누르거나 기존 마일스톤 카드를 선택한다. 카드의 **방식**을 `agent_auto`로 바꾸면 **실행 컴패니언 (선택)**이 나타난다. 예를 들어 ID가 qa인 카드만 수정할 때 `[data-milestone-id="qa"] [data-ms-field="mode"]`를 먼저 채운 뒤 `[data-milestone-id="qa"] [data-ms-field="owner_seat"]`에서 현재 구역·워크스페이스의 검증 가능 컴패니언을 고른다. 삭제·권한 변경 경고가 있으면 다시 지정하거나 자동 선택으로 돌린다. 미지정 시 교차 검증자를 우선한다. 기본 플래너(`#proj-planner`)와 구분한다. 신규 계획에 반영되며 기존 계획의 담당자와 실행 이력은 유지된다.
4. `#proj-submit-btn`은 생성 시 **배포 스테이지 추가**, 수정 시 **변경사항 저장**이다. `nerv_ui_guide`는 navigate → fill → attention 순서로 안내하고 제출·승인·배포는 운영자의 확인 절차를 유지한다.

**권한 확인** — 노드 관리 권한과 현재 워크스페이스가 반환한 동작별 권한을 확인한다. 케이스 등록은 `can_create_workspace_case`, 릴리즈 계획은 `can_plan_workspace_release`, 스테이지 관리는 `can_manage_workspace_targets`를 구분한다. 업무의 루틴 등록·편집은 secure 관리자 또는 secure 워크스페이스 관리자에게 표시된다. open·조회 전용 등에서 숨겨진 동작은 입력하거나 제출하도록 안내하지 않는다. secure 정보는 open으로 전달하지 않는다. 검증 세션은 읽기 전용이며 마일스톤 통과로 배포 승인을 대신할 수 없다.

### v0.10.108 · 관리 화면을 찾을 때

| 확인할 항목 | 화면 경로와 표시명 | 노출 조건 |
|---|---|---|
| 내장 기능 | `/settings` **설정 / Settings** → **핵심 정책 / Core** → **플러그인 관리 / Package management** | secure 관리자에게만 관리 영역을 마운트한다. 관리 대상이 없거나 구 서버가 404를 반환하면 제목이 없다. |
| 문서 | `/plugins/document-approval` **문서 승인 / Document approval** | 승인된 워크스페이스의 관리자 세션에서 확인한다. **문서 등록 / Register document** → **검토 완료 / Complete review** → **승인 / Approve** → **승격 / Promote** 순이다. |
| 반복 업무 | `/work/routines` **루틴 / Routines** → **실행 이력 / Run history** | 특정 루틴의 실행만 볼 때는 `/work/runs?routine_id=<ID>`에서 실패한 실행의 진단을 확인한다. |

모바일은 상단의 현재 워크스페이스와 구역부터 확인한다. **설정** 아이콘(`#mobile-settings`)과 데스크톱의 `#open-settings`는 모두 `/settings`로 연결된다. 노드 관리와 team 관리의 범위를 혼동하지 않도록 제목 뒤의 노드 또는 ID를 읽는다.

가이드 도구는 `menu.settings`, `settings.core`, `settings.packages` 순서로 대상을 확인한다. 동적 대상은 실제 ID와 `command_id`별 브라우저 결과를 확인한다. `not_queued`나 응답 미확인 시 위치를 단정하거나 변경을 지시하지 않는다. 관리 작업의 영향과 재인가 예시는 [내장 패키지 안내](onboarding/package-v1.md)에 있다.

## 3. Canonical Selector (콘솔 DOM 앵커)

`nerv_ui_guide` 호출 시 반드시 아래 실제 경로와 선택자(또는 `target_id`)를 사용하세요.

| 대상 | 경로 | Canonical Selector |
|---|---|---|
| 워크스페이스 선택기 (좌상단) | 전역 (`?ws=<id>`) | `#active-workspace` (노드 전체 / 워크스페이스 컨텍스트 직접 표시) |
| 보안 구역 선택기 (우상단) | 전역 | `#zone` |
| 좌측 내비게이션 레일 & 컴패니언 하위 통합 탭 | 전역 | `#railNav`, `#companion-subtabs` (`[data-companion-tab="seats\|agents\|cost"]`) |
| 설정 및 진단 메뉴 (좌하단 단일화) | 전역 | `#open-settings` |
| 새로고침 버튼 & 위험 확인 가드 / 커맨드 팔레트 | 전역 | `#refresh` (모바일 `<=720px`에서 아이콘 전용 컴팩트 표시), `#confirm-guard` / `#confirm-guard-check` (고위험 Danger 2단계 확인 가드), `⌘K`/`Ctrl+K` 커맨드 팔레트, `Control` 길게 누르기 단축키 힌트 오버레이 |
| 에이전트 독 (Agent Dock) | 전역 | `#agent-dock`, `#dock-toggle`, `#dock-seat`, `#dock-destination`, `#dock-input` (`↑`/`↓` 이전 메시지 히스토리 순회 지원), `#dock-send` (전송 / 실행 중 케이스 지시 등록 동적 아이콘 버튼), `#dock-stop` (실행 중단 아이콘 버튼, `POST /api/seats/{seatID}/cancel`), `#dock-position`, `#dock-expand`, `#dock-clear`, `#dock-collapse` |
| 수신함 결정 지시 / 인라인 근거 미리보기 / 질의 폼 / 케이스 제안 인라인 편집 / 조직 제안·프로비저닝 복구 | `/inbox` | `#inbox-directive-form`, `.inbox-inline-preview`, `#inquiry-form`, `.inbox-option-row`, `.inbox-answer-form`, `#apply` (확인 모달 적용), `.org-proposal-card`, `.org-proposal-spec-grid`, `.org-proposal-edit-form`, `.org-proposal-approve-btn`, `.org-proposal-defer-btn`, `.org-proposal-reject-btn`, `.org-provision-card`, `.org-provision-retry-btn` |
| 컴패니언 위치 모드 / 원격 공개 / 구성 최적화 / 삭제 | `/companions` | `#new-seat-location-mode`, `.seat-switch-location-mode` (등록 저장소 vs 일반 로컬 폴더 배타적 2택 모드), `.seat-remote-publish-bar`, `.seat-remote-publish-chip`, `[data-seat-card="<SEAT-ID>"] > header .delete-seat-btn`, `.card-meta-details`, `#diagnose-org-opt-btn`, `.org-opt-alts`, `.org-opt-factors`, `.org-opt-propose-btn` |
| 케이스 상세 제어 (상단 핵심 CTA 바 / 릴리즈·자동 Merge 옵션 / 자율 수행 / 보호 경로 승인 / 스티어링 / 단계 / 시각적 Pact 편집기) | `/work/cases/<CASE-ID>` | `#case-primary-cta-bar`, `#case-target-release-badge`, `#case-auto-merge-badge`, `#case-release-options-box` (`#case-target-release-select`, `#case-auto-merge-checkbox`, `#case-release-options-save-btn`), `.card-meta-details`, `.case-solve-actions` (한 줄 통합 액션 바: `.case-solve-back-btn`, `#solve-case-btn`, `.case-protected-pill`, `#request-protected-paths-btn`, `#pending-protected-paths-btn`), `#case-steering-cockpit`, `#steer-directive-input`, `#case-steps-textarea`, `#save-case-steps-btn`, `#inv-question`, `#run-investigate-btn`, `#pact-visual-id`, `#pact-visual-blast`, `#pact-visual-compat`, `#pact-visual-rollback`, `.pact-task-card`, `.pact-protected-toggle`, `#pact-decision-id`, `.pact-raw-details`, `#submit-pact-btn`, `#ratify-pact-btn`, `#run-case-btn` |
| 런타임 매트릭스 / 통합 스케줄러·자율 루틴 / 상태 필터 | `/agents` | `#agents-filter-bar`, `#agents-filter-count`, `.squad-matrix`, `#scheduler-panel`, `.scheduler-panel`, `#scheduler-routines-section`, `#scheduler-add-routine-btn`, `#routine-editor-form`, `#scheduler-routines-grid`, `.agent-board`, `.card-meta-details` |
| 산출물 위키 검색 / 반출 요청 | `/hub` | `#hub-wiki-root`, `#hub-wiki-search`, `#declass-case-input`, `#declass-summary-input`, `#submit-declass-btn`, `target_id="<artifact_uri>@v<N>"` |
| 사용량/비용 KPI, 기간·대상 필터 및 구성 변경 전후 효과 평가 | `/cost` | `.cost-kpi-panel`, `#cost-filter-bar`, `#cost-period-chips`, `#cost-target-search`, `.cost-org-impact-panel`, `.cost-org-impact-refresh-btn` |
| 설정 카테고리 탭 / 원격 노드 페어링·실시간 상태·클러스터 업데이트 | `/settings` | `#settings-category-tabs`, `#settings-tab-core`, `#settings-tab-resources`, `#settings-tab-cluster`, `#settings-tab-access`, `#workspace-scoped-resources-panel`, `#peer-pairing-panel`, `#peer-invite-scope`, `#peer-invite-zone`, `#peer-invite-url`, `#peer-invite-btn`, `#peer-invite-output`, `#peer-invite-copy-btn`, `#peer-register-key`, `#peer-register-local-url`, `#peer-register-send-handoffs`, `#peer-register-create-ws`, `#peer-register-btn`, `#cluster-upgrade-panel`, `#upgrade-feed-url`, `#upgrade-save-feed-btn`, `#upgrade-check-btn`, `#upgrade-trigger-btn` |
| 워크스페이스 구성 (생성/설명/저장소/에이전트 할당) | `/settings` | `#workspace-form`, `#workspace-description`, `#workspace-repos`, `#workspace-seats`, `#workspace-connectors`, `#open-workspace-provision-btn` |
| 새 워크스페이스 통합 프로비저닝 (대화형 마법사) | `/workspaces/new` | `#nerv-provision-overlay`, `#provision-stepper`, `#provision-modules-grid`, `#provision-toggle-all-help`, `#provision-dry-run-btn`, `#provision-apply-btn` (독에서 새 워크스페이스 생성 요청 시 `nerv_ui_guide(navigate: "/workspaces/new")` 호출) |
| 사용자 및 로그인 (계정 추가/목록/OIDC) | `/settings` | `#user-form`, `#user-list`, `#oidc-panel`, `#workspace-membership` |
| 환경 진단 (Doctor) | `/settings` | `#run-doctor-btn` |
| 화면 표시 설정 (언어/테마/HUD 스캔라인) | `/settings` | `#scanline-toggle` (HUD 스캔라인 표시/숨김 스위치) |
| NERV 저장소 추가 (`[repos.*]`) | `/settings` | `#add-repo-btn` |
| 외부 커넥터 추가 (`[integrations.*]`) | `/settings` | `#add-int-provider`, `#add-int-btn` |
| 런타임 설정 저장 | `/settings` | `#save-settings-btn` |
| 릴리즈 파이프라인 / 상세 상단 작업 / 배포 스테이지 | `/releases`, `/releases/stages` | `#rel-tab-board`, `#rel-tab-projects`, `#rel-new-btn`, `#proj-new-btn`, `#release-primary-cta-bar`, `.card-meta-details` |
| 새 릴리즈 작성 / 릴리즈 편집 전용 화면 | `/releases/new`, `/releases/<REL-ID>/edit` | `#new-rel-auto-merge` (포함 케이스 PR 자동 Merge 체크박스, 기본 ON), `#submit-new-release`, `#propose-release`, `#edit-rel-reset-stage`, `#rel-back-btn` |
| 배포 스테이지 등록 / 편집 전용 화면 | `/releases/stages/new`, `/releases/stages/<STAGE-ID>` | `#proj-repo`, `#proj-name`, `#proj-id`, `#proj-upstream-targets`, `#proj-desc`, `#proj-sec-deploy`, `#proj-env`, `#proj-branch`, `#proj-sec-pipeline`, `#proj-ci`, `#proj-planner`, `#proj-sec-milestones`, `#proj-ms-source`, `#proj-milestones`, `#proj-submit-btn`, `#proj-back-btn` (`#proj-form` 전체 카드 대신 해당 필드/섹션/버튼 지정) |
| 특정 릴리즈, 케이스, 이슈, 핸드오프 카드 | 해당 화면 | `target_id="<REL-ID\|CASE-ID\|ISS-ID>"` (필요 시 `navigate` 먼저 호출) |

### 3.1 폼 입력 필드 선택자 (`nerv_ui_guide` `fill` 전용)

사용자가 예시 값 입력이나 폼 사전 세팅을 요청하면 아래 실제 선택자로 `fill` 명령(`fields` 맵)을 호출하세요. `fill`은 **텍스트 입력, 드롭다운(`md-outlined-select`/`select`), 칩/칩 그룹(`md-filter-chip`, 컨테이너에 쉼표 구분 값 전달), 체크박스/스위치, 동적 행 목록(JSON 배열 문자열 전달)**을 모두 지원합니다. 접힌 `<details>`나 비활성 탭 패널(케이스 상세의 수행 기록/자료 탭 등) 내부 필드를 채울 때는 콘솔이 자동으로 탭을 전환하고 펼칩니다. 제출/저장 버튼은 자동으로 누르지 말고 `attention`으로 가리켜 사용자가 검토 후 직접 저장하도록 안내하세요.

| 폼 | 경로 | 입력 필드 / 드롭다운 / 칩 선택자 | 제출 버튼 |
|---|---|---|---|
| 새 케이스 등록 | `/work/cases?create=1` | `#new-case-seat` (드롭다운), `#new-case-zone` (드롭다운), `#new-case-target-release` (대상 릴리즈 자동 편입 드롭다운, 선택), `#new-case-auto-merge` (검증 완료 시 PR 자동 Merge 체크박스), `#new-case-goal`, `#new-case-details`, `#new-case-minutes` (시간 한도 분, 기본 `45` · `#new-case-minutes-presets` 원클릭 프리셋 `45분`/`2시간`/`4시간`/`8시간`), (고급 설정) `#new-case-id`, `#new-case-ext`, `#new-case-cost` | `#submit-new-case` (이슈 수동 동기화: `#sync-issues-btn`) |
| 케이스 상세 지시 / 조사 / 단계 / 실행 계획(Pact) | `/work/cases/<CASE-ID>` | (진행 현황 탭 — 모든 상태) `#solve-seat`, `#solve-memo-input` (**`verified`/`closed`/`aborted` 등 종결 케이스에 추가 지시·재실행 시 반드시 이 입력란 사용**), `#solve-target-branch`; (수행 기록 탭 — **미종결 케이스 전용**, `verified`/`closed`/`aborted` 상태에서는 DOM에 렌더링되지 않음) `#steer-seat-select`, `#steer-directive-input`; (자료 및 고급 제어 탭) `#case-steps-textarea`, `#inv-seat`, `#inv-question`, `#inv-evidence`, (시각적 실행 계획 편집기) `#pact-visual-id`, `#pact-visual-blast` (영향 범위 쉼표 구분), `#pact-visual-compat` (호환성 정책 드롭다운), `#pact-visual-rollback` (롤백 전략 드롭다운), `#pact-decision-id`, `#pact-tasks-list` (동적 Pact 작업 JSON 배열: `task_id`, `seat`, `task_class`, `mode`, `max_minutes`, `verify_runner`, `non_goals`, `allow_protected_paths`) 또는 개별 `.pact-task-card` 내부 `.pact-task-id`, `.pact-task-seat`, `.pact-task-class`, `.pact-task-mode`, `.pact-task-min`, `.pact-task-runner`, `.pact-task-non-goals`, `.pact-protected-toggle`, (고급 원본 JSON 토글 내부) `#pact-json-input`, `#attach-doc-provider`, `#attach-doc-source`, `#attach-doc-path` | `#solve-case-btn` (종결 케이스 재실행 포함), `#request-protected-paths-btn`, `#submit-steer-nudge` (미종결 케이스 전용), `#save-case-steps-btn`, `#run-investigate-btn`, `#submit-pact-btn`, `#submit-attach-doc` |
| 접수 이슈 종결 | `/work/cases` | `details[data-close-issue="<ISS-ID>"] .issue-close-seat` (드롭다운), `.issue-close-resolution` (드롭다운), `.issue-close-comment` | `details[data-close-issue="<ISS-ID>"] .submit-close-issue` |
| 컴패니언 등록 | `/companions` | `#new-seat-location-mode` (등록 저장소 vs 일반 폴더 2택 모드), `#new-seat-id`, `#new-seat-archetype` (드롭다운), `#new-seat-route` (런타임 경로 드롭다운), `#new-seat-provider` (프로바이더 드롭다운), `#new-seat-model-select` (모델 드롭다운), `#new-seat-model` (직접 입력 모델), `#new-seat-start-dir`, `#new-seat-capabilities` (칩 그룹, 예: `vision_input,image_gen`), `#new-seat-ns`, `#new-seat-responsibility`, `#new-seat-instructions` | `#submit-new-seat` |
| 기존 컴패니언 편집 (런타임·모델·R&R·지침) | `/companions/<SEAT-ID>/edit` | `details[data-seat-editor="<SEAT-ID>"]` 내부 `.seat-switch-id`, `.seat-switch-archetype`, `.seat-switch-delegate` (런타임 드롭다운), `.seat-provider-select` (프로바이더 드롭다운), `.seat-model-select` (모델 드롭다운), `.seat-custom-model-input` (직접 입력 모델), `md-outlined-text-field.seat-switch-responsibility`, `md-outlined-text-field.seat-switch-instructions`, `.seat-switch-repo`, `.seat-switch-namespaces`, `.seat-switch-folder`, `.seat-switch-start-dir`, `.seat-switch-reason` | `[data-seat-card="<SEAT-ID>"] .switch-seat-btn` |
| 팀 업무 분장 (R&R) / 판정 심사(Judge) | `/companions` | `#team-roles-list` (동적 R&R JSON 배열: `[{"seat_id":"...","duty":"..."}]`), `#team-role-add-seat`, `#team-role-add-duty`; (판정 심사) `#judge-delegate` (드롭다운), `#judge-provider`, `#judge-model-select` (드롭다운), `#judge-model` | `#submit-team-roles`, `#submit-judge-agent` |
| 새 릴리즈 등록 / 편집 | `/releases/new`, `/releases/<REL-ID>/edit` | `#new-rel-id` (필수, 기존 릴리즈와 중복되지 않는 고유 ID), `#new-rel-version` (필수, 다음 SemVer), `#new-rel-title`, `#new-rel-date`, `#new-rel-auto-merge` (포함 케이스 열린 PR 자동 Merge 체크박스, 기본 ON), `.rel-case-chips` (포함 케이스 칩 그룹, 예: `CASE-18,CASE-19` — 선택한 배포 스테이지의 `repo_id`와 일치하는 케이스만 선택 가능하며 `verification_target`·`remote_handoff` 케이스는 자동 제외), (고급 설정) `#new-rel-sha`, `#new-rel-rollback`, (편집 시 부분 재검증) `#edit-rel-reset-stage` (초기화 시작 스테이지 드롭다운), `#edit-rel-reset-reason` | `#submit-new-release` (AI 초안 제안: `#propose-release`) |
| 컴패니언 자율 루틴 등록 / 편집 | `/agents` | `#routine-seat` (대상 컴패니언 드롭다운), `#routine-title`, `#routine-schedule` (5필드 Cron 또는 `24h`/`7d`), `#routine-artifact-uri`, `#routine-max-cost`, `#routine-max-turns`, `#routine-prompt`, `#routine-enabled`, `#routine-notify` | `#routine-save-btn` |
| 마일스톤 상세 모달 | `/releases` | `.ms-modal-owner` (담당자), `.ms-modal-due` (마감일), `.ms-modal-label` (커스텀 라벨), `.ms-modal-att-title` / `.ms-modal-att-url` (첨부 링크), `.ms-modal-comment` (코멘트), `.ms-modal-chk-add` (체크 항목 추가) | (각 행 Enter / 등록·첨부 버튼) |
| 결정 수신함 질문 | `/inbox` | `[data-decision-id="<DEC-ID>"]` 내부 `.decision-ask-seat` (담당 에이전트), `.decision-ask-session` (새 세션 ID), `.decision-ask-input` (질문 입력) | `[data-decision-id="<DEC-ID>"] .submit-inquiry-btn` |
| 배포 스테이지 등록 / 편집 | `/releases/stages/new`, `/releases/stages/<STAGE-ID>` (기존 스테이지 편집 시 반드시 `/releases/stages/<STAGE-ID>` 사용) | `#proj-repo` (드롭다운/텍스트, 워크스페이스 등록 저장소 자동 선택 — 변경 시 타 저장소 선행 스테이지 자동 제외), `#proj-name`, `#proj-id`, `#proj-upstream-targets` (동일 `repo_id`의 선행 스테이지 칩 그룹, 예: `staging`), `#proj-desc` (여러 줄 설명), (고급 설정) `#proj-branch`, `#proj-env` (운영/스테이징/후처리 정책 드롭다운), `#proj-ci` (드롭다운), `#proj-planner` (드롭다운), `#proj-ms-source`, `#proj-ms-file`, `#proj-milestones` (검증 관문 동적 행 JSON 배열: `milestone_id`, `title`, `mode`(`ci_auto`\|`script`\|`agent_auto`\|`manual`), `owner_seat`(agent_auto 전용), `workflow`, `trigger`(`observe`\|`dispatch`), `workflow_inputs`(맵 또는 `k=v` 쉼표 구분), `script`(저장소 상대 경로, `mode:"script"` 시 필수), `script_args`(문자열 배열 또는 쉼표 구분 문자열, 선택), `detached`(`true`/`false`, 서버 재시작 등 독립 프로세스 그룹 실행 여부), `labels`(문자열 배열), `checklist`(문자열 배열), `attachments`(`[{"title","url"}]`), `publish_artifact`(문자열 `"<artifact_name>:<file_path>"`, 예: `"release-notes:release-notes.md"`); 기존 행에 추가하려면 `{"append":true,"items":[...]}`), **개별 마일스톤 카드 부분 편집**: `[data-milestone-id="<MS-ID>"] [data-ms-field="title"]` (필드별로 title, mode, owner_seat, workflow, checklist 중 하나 사용) (삭제 버튼 안내는 `[data-milestone-id="<MS-ID>"] [data-ms-field="remove"]`), (해당 커넥터 연결 시) `#proj-strategy`, `#proj-canary-win`, `#proj-gitops`, `#proj-gitops-app`, `#proj-canary` | `#proj-submit-btn` |
| 산출물 개방 구역 반출 | `/hub` | `#declass-case-input`, `#declass-summary-input` | `#submit-declass-btn` |
| 워크스페이스 구성 | `/settings` | `#workspace-name` (필수), `#workspace-id` (비우면 자동 생성), `#workspace-description` (워크스페이스 설명), `#workspace-repos` (저장소 칩 그룹, `nerv_workspace_overview`로 실제 저장소 ID 조회 후 쉼표 구분 지정), `#workspace-seats` (에이전트 칩 그룹, **최소 1개 필수**, `nerv_workspace_overview`로 실제 에이전트 ID 조회 후 쉼표 구분 지정), `#workspace-connectors` (이슈 동기화 커넥터 칩 그룹, 선택) | `#workspace-form` |
| 새 워크스페이스 통합 프로비저닝 | `/workspaces/new` | (핵심) `#prov-ws-id`, `#prov-ws-name`, `#prov-ws-desc`; (포크 모듈 선택 체크박스) `#prov-mod-repo`, `#prov-mod-connector`, `#prov-mod-endpoint`, `#prov-mod-vault`, `#prov-mod-seats`, `#prov-mod-stages`; (모듈 입력 — 값 입력 시 미선택 모듈도 자동 포크 편입) `#prov-repo-id`, `#prov-repo-path`, `#prov-conn-name`, `#prov-conn-repo`, `#prov-conn-auth`, `#prov-ep-name`, `#prov-ep-url`, `#prov-vault-name`, `#prov-vault-path`, `#prov-seat-id`, `#prov-seat-delegate`, `#prov-seat-resp`, `#prov-seat-inst`, `#prov-stage-staging`, `#prov-stage-prod` | `#provision-dry-run-btn` / `#provision-apply-btn` |
| 런타임 보안 등급 / 스케줄러 | `/settings` | `#cfg-tier` (드롭다운), `#cfg-sched-enabled` (스위치), `#cfg-sched-autopropose` (스위치) | `#save-settings-btn` |
| 저장소 추가 (`[repos.*]`) | `/settings` | `#add-repo-id`, `#add-repo-path` | `#add-repo-btn` |
| 커넥터 추가 (`[integrations.*]`) | `/settings` | `#add-int-provider` (드롭다운), `#add-int-name`, `#add-int-url`, `#add-int-target`, `#add-int-auth` | `#add-int-btn` |
| 사용자 계정 추가 | `/settings` | `#user-type` (드롭다운), `#user-subject`, `#user-role` (드롭다운), `#user-scope` (드롭다운), `#seat-owners` (담당 에이전트 칩 그룹), `#user-workspaces md-outlined-select[data-workspace="<WS-ID>"]` (워크스페이스별 역할 드롭다운, `#user-role`=`member` 시 노출) | `#user-form` |
| OIDC 로그인 설정 | `/settings` | `#oidc-issuer`, `#oidc-client`, `#oidc-callback` (주의: `#oidc-secret`은 민감 필드로 자동 입력 금지) | `#oidc-save` |
| 화면 표시 (HUD 스캔라인 토글) | `/settings` | `#scanline-toggle` (체크박스 스위치: `true`/`false`) | (즉시 적용) |
| 원격 노드 페어링 (초대 키 발급 / 등록) | `/settings` | (발급) `#peer-invite-scope`, `#peer-invite-url`; (등록) `#peer-register-key` (`nerv-peer-v1:...`), `#peer-register-local-url`, `#peer-register-send-handoffs` (체크박스), `#peer-register-create-ws` (미존재 워크스페이스 명시적 생성 체크박스) | `#peer-invite-btn` / `#peer-register-btn` |

## 4. 핵심 워크플로 및 차단 규칙

- **보안 구역 및 보호 경로 정책**:
  - `secure`(보안 구역)와 `open`(개방 구역)은 엄격히 분리됩니다. 개방 구역 에이전트는 보안 구역 케이스/릴리즈를 조회하거나 수정할 수 없습니다.
  - `.github/workflows`, `.git`, `.nerv`, `nerv.toml`, `AGENTS.md` 등 보호 경로는 OS 샌드박스에서 기본 읽기 전용으로 차단됩니다. 보안 구역 케이스에서 수정이 필요하면 케이스 상세의 **`보호 경로 요청`**(`#request-protected-paths-btn`) 또는 시각적 Pact 편집기의 **보호 경로 쓰기 예외 체크박스**(`.pact-protected-toggle`)로 수신함에 고위험(`RiskHigh`) 승인 카드를 올려 관리자(노드 관리자 및 해당 워크스페이스 `admin` 모두 가능) 승인 후 진행합니다.
- **릴리즈 피어 수정의 전달과 복구**
  - 보안 구역에서 전용 릴리즈 브랜치가 있는 부모의 수정 요청은 승인된 저장소와 자동 PR 커넥터가 필요합니다. `verify`와 `consult`는 읽기 전용입니다. 전용 브랜치의 `verify` 요청은 공유 저장소와 분리된 후보 SHA에서 실행하며, 검증 중 릴리즈나 후보가 바뀌면 결과를 보류합니다. 수정자는 작업을 마치고 결과를 보고합니다. 하네스가 원본 수정 SHA를 보존하고 원격 릴리즈와 기존 부모 PR의 이력을 격리 작업트리에서 대조합니다. 공유 릴리즈 브랜치를 움직이지 않고 부모 전용 브랜치에 fast-forward 가능한 변경만 게시합니다.
  - 부모의 **케이스 간 의존관계**에서 수정 커밋, 기준 후보, PR 번호와 HEAD, 병합 기록, 독립 검증자를 확인합니다. `peer_work[].status`는 전달 상태입니다. `publication.verification`은 요청자가 별도 읽기 전용 작업트리에서 확인한 결과입니다. PR 게시 후에도 병합 기록과 현재 후보의 포함 여부는 릴리즈에서 별도로 확인합니다.
  - 분기 또는 충돌이 있으면 기존 부모에 저장소 관리자 검토를 요청합니다. 부모·자식 ID, 저장소, 브랜치, 후보, 로컬·원격 SHA, 수정 및 체크포인트 SHA, PR 번호를 함께 전달합니다. 관리자는 양쪽 이력과 체크포인트 참조를 보존하고 최신 원격 기준으로 공통 조상, 양방향 커밋 수, 패치 동등성 및 파일별 충돌을 확인합니다. 동일 패치가 없더라도 부분 반영과 생성 파일 중복을 검토합니다. 자동 초기화, 삭제, 강제 푸시, 검증 면제를 사용하지 않습니다.
  - 관리자가 분기를 해소하고 원본 보존과 중복 부재를 확인한 후 운영자가 기존 부모의 동일 담당·세션에서 재개합니다. 저장된 대상과 후보, 권한, 체크포인트가 일치해야 기존 수정을 이어서 게시할 수 있습니다. 재시작 시 실행 여부가 불확실하면 먼저 실행 이력을 확인하고 다시 재개합니다. 기존 실패 기록은 유지합니다.
  - 이전 형식의 인계에는 승인 대상 정보가 없습니다. 변경된 후보나 이전 형식의 수정은 자동으로 가져오지 않습니다. 관리자가 원본 SHA별 변경을 검토하고 기존 부모별 관리 작업트리로 필요한 차이만 이관합니다. UI/UX가 화면과 생성 파일을 확인하고 Release QA가 최신 후보와 부모 PR의 귀속, 필수 CI, 변경 동작을 독립 검증한 뒤 완료합니다. 자식의 성공만으로 부모를 종료하지 않습니다.
- **조사 진행 상황과 재개**
  - 대시보드와 케이스 상세에서 배정, 대기열 순번, 실행 ID, 다음 담당과 대상을 구분합니다. `case.dispatch`의 요청 ID로 최초 배정(`assignment`), 수동 요청(`manual`), 자동 재개(`consult_resume`)별 접수·대기·인계·호출 시각을 대조합니다. 케이스 상세의 **최근 실행 요청 이력**과 케이스 조회의 `dispatch_history`에는 최근 이벤트 12건이 표시됩니다. 대기열에 진입한 요청은 `queued`에서 순번을 확인하고 같은 요청 ID의 `dispatch`에서 대기열을 벗어난 시각을 확인합니다. `started`의 실행 ID는 호출마다 달라집니다. 인계만 있고 호출 기록이 없으면 실행 이력과 최근 오류를 먼저 확인합니다.
  - 미완료 읽기 전용 조사에 저장된 재개 요청은 서버 시작과 10초 주기 점검 때 확인합니다. 같은 후보의 관문 결과와 협업 전달을 기다리고, 조건이 맞으면 같은 좌석과 세션으로 한 번 재개합니다. 재차 미완료이면 수신함에서 검토합니다. 별도 검증과 원격 협업은 각각의 복구 절차를 따릅니다.
  - 과거 기록에 자동 재개 요청이 없으면 미결 결정·보류·활성 실행·대기열·체크포인트와 기존 PR을 대조합니다. 같은 증상의 다른 수정이 있으면 해당 PR이 현재 후보에 포함됐는지와 CI 결과를 확인하고 남은 작업만 기존 케이스에서 진행합니다. 검증 만료 건은 대체 검증을 확인하고, 실패 전달 건은 부모 케이스에서 후속 조치합니다. 두 이력은 담당 목록에서 제외해도 성공으로 바뀌지 않습니다.
- **수신함 에이전트 확인 요청(`agent_clarify`) 및 복구**:
  - 에이전트 확인 요청 카드는 구체적 번호 선택지(1/2/3 + `답변 전달`), 직접 답변 입력창(`.inbox-answer-form`), 하단 통합 보조 버튼(`추가 답변 없이 그대로 재개`, `코드 변경 없이 완료 처리`, `결정 보류`, `케이스 중단`)으로 구성됩니다.
  - 일반 답변은 담당자를 바꾸지 않습니다. 기존 보안 케이스의 조사 담당자가 수정을 맡기려면 `list_peers`에서 같은 워크스페이스와 저장소의 쓰기 가능한 컴패니언 ID를 확인합니다. `ask_operator`에 `question`과 `repair_seat`만 전달하고 승인 대기 응답을 받으면 조사 턴을 종료합니다. 릴리즈 검증 전용 케이스와 원격 읽기 전용 케이스에서는 사용할 수 없습니다.
  - 관리자가 수정 배정을 승인하면 기존 케이스에 담당자 변경과 실행 요청을 기록합니다. 접수 후 실제 시작은 실행 이력에서 확인합니다. 원래 조사 담당자가 별도 읽기 전용 작업트리에서 커밋을 검증하고 통과해야 통합됩니다. 접수에 실패하면 기존 실행과 보류 상태를 확인한 뒤 같은 케이스에서 수정 담당자로 재개하세요.
  - 수정 배정은 결정의 `assign_repair` 선택지에만 적용합니다. 서버가 저장한 `repair.target_seat`, `repair.execution_type=execute`, `repair.verifier_seat`를 사용합니다. 승인 중 케이스가 바뀌면 이전 요청을 중단합니다. 새로고침한 수신함에서 담당자와 상태를 다시 확인하세요. 대기 중 서버가 종료됐다면 기존 케이스의 배정·실행 이력을 먼저 확인하세요. 승인 재전송으로 대기 작업을 복구하지 않습니다.
  - 서버 재기동 등으로 실시간 질문 소켓이 닫힌 뒤에도 선택지나 직접 답변을 제출하면 원장에 기록된 답변을 다음 턴 프롬프트에 자동 주입해 같은 세션에서 이어서 실행합니다.
- **검증 중 발견한 결함 보고**
  - 검증 중 별도 결함을 발견하면 수정 전에 `report_defect`를 호출합니다. `key`에는 실패한 검사명처럼 세션이 바뀌어도 같은 식별자를 사용합니다. `reproduction`, `expected`, `actual`, `comparison`에 재현 조건과 기대·실제 결과, 후보와 변경본의 동일 조건 대조를 적습니다. `paths`, `blocking`, `reason`, `criteria`, `checks`, `impact`에 영향 경로, 원 작업 차단 여부, 선택 근거, 완료 기준과 검증 방법, 일정·권한·릴리즈 영향을 기록합니다.
  - `class=regression`은 원 작업에서 바로 고치고 `unknown`은 비교 근거를 보완합니다. `existing`이면 `target`에 현재 또는 다른 케이스 ID, 신규 생성은 `new`를 지정합니다. 같은 워크스페이스와 구역에서 일치하는 이슈와 케이스를 확인하고 기존 요청은 재사용합니다. 수신함에서 승인한 대상에만 요구사항과 투두가 추가됩니다. 보호 경로와 운영 변경, 릴리즈 편입, 검증 면제는 별도 승인 대상입니다.
  - 발견한 별도 수정은 현재 케이스 포함 승인 전까지 제출에서 제외합니다. 이미 작성한 수정은 사용자 변경과 구분해 자기 변경분만 제출 밖에 패치로 보존하고 원본과 대조합니다. 분리할 수 없으면 차단 사유를 기록하고 중단합니다. 비차단이면 원 작업을 계속합니다. 반려나 보류는 통과 근거가 될 수 없습니다. 승인 후 `get_assignment`와 `list_todos`를 다시 읽고 변경된 기준으로 검증한 뒤 새 키로 제출합니다.
- **릴리즈 배포 및 승격 규칙**:
  1. 필수 검증 관문(milestone)이 모두 `passed` 또는 수신함에서 승인된 `waived` 상태여야 합니다. 하나라도 `failed`이면 스테이지가 실패로 표시되고 승격이 차단됩니다.
  2. 비운영(`staging`/`dev`) 및 후처리(`post_release`) 스테이지는 선행 스테이지와 해당 스테이지의 모든 검증 관문이 통과하면 자동 승격/완료(`AutoPromoteNonProdStages`)됩니다. 운영(`production`) 스테이지는 선행 스테이지와 운영 스테이지의 모든 검증 관문이 통과하면 NERV가 결정 수신함(`/inbox`)에 운영 배포 승인 카드(`deploy_approve`)를 자동 발행(동일 후보 SHA 중복 발행 방지)하며, 실제 배포는 워크스페이스 관리자 승인 후 수동 실행합니다.
  3. 선행 스테이지(`upstream_targets`)가 지정된 스테이지는 선행 스테이지의 배포가 완료되어야 승격 배포할 수 있습니다.
  4. 배포 스크립트나 워크플로 수정처럼 선행 스테이지와 무관한 변경은 전체 릴리즈 계획을 초기화하지 않고 **CI/스크립트 카드의 재실행**(`POST /api/releases/{releaseID}/tests`) 또는 편집 화면의 **`초기화 시작 스테이지` (`reset_from_stage`)**로 해당 스테이지부터만 부분 재검증할 수 있습니다. 범용 **`script` 모드** 관문은 선행 스테이지 완료로 해당 스테이지가 열릴 때 저장소 상대 경로 스크립트를 자동 실행하며(`NERV_RELEASE_ID`, `NERV_VERSION`, `NERV_STAGE_ID`, `NERV_CANDIDATE_SHA`, `NERV_ROLLBACK_REF`, `NERV_REPO_DIR`, `NERV_SOURCE_REPO_DIR`, `NERV_MILESTONE_ID`, `NERV_RECEIPT_PATH` 주입), `detached: true` 스크립트는 독립 프로세스 그룹으로 실행해 영수증 파일 기반으로 결과를 반영합니다.
  5. 각 검증 관문 카드(수동 및 CI 자동 모두)는 트렐로형 상세 모달에서 라벨, 마감일, 담당자, 인터랙티브 체크리스트, 댓글, 링크/파일 첨부를 관리할 수 있으며, 첨부 파일 및 CI `publish_artifact` 산출물은 산출물 허브(`/hub`)에 자동 등록됩니다.
  6. **에이전트 자동 검증(`agent_auto`) 마일스톤 및 검증 전용 케이스 4대 시스템 하드 제약 (`CASE-204`, `CASE-206`)**:
     - 스테이지 마일스톤의 `mode`를 `"agent_auto"`로 설정하면, 해당 스테이지가 활성화(`testing` 진입 또는 선행 스테이지 통과)될 때 NERV가 담당 시트(`owner_seat`, 미지정 시 포함 케이스 주 작성 시트와 다른 교차 검증 시트 우선 선택)로 **읽기 전용 검증 전용 케이스**(`case.verification_target = {release_id, stage_id, milestone_id, candidate_sha}`, 마일스톤의 `verification_case_id`)를 자동 생성·연결해 실행합니다.
     - 검증 전용 케이스는 오작동·무한 루프를 막기 위해 **4대 시스템 하드 제약**으로 강제됩니다:
       1. **`included_cases` 혼입 차단**: `PlanRelease`/`UpdateReleasePlan`은 `verification_target != nil`인 케이스를 릴리즈 `included_cases`에 넣는 요청을 `ErrVerificationCaseNotReleasable`로 거부하며 `/releases/new` UI에서도 자동 제외합니다.
       2. **멱등 생성 & 통과 시 자동 아카이브**: 동일 `(release_id, milestone_id, candidate_sha)`에 활성 또는 통과된 `verification_case_id`가 이미 있으면 중복 생성하지 않습니다. 마일스톤이 `passed`로 전이되면 연결된 검증 케이스를 자동 아카이브하며(`failed` 시 원인 분석용으로 활성 유지).
       3. **읽기 전용 `Consult` 강제 (워크트리·수정·자동 PR 차단)**: `verification_target != nil`인 케이스는 자율 수행 시 쓰기 워크트리·자동 커밋·자동 PR 생성을 원천 비활성화하고 읽기 전용(`Consult`) 모드로만 실행합니다(파일 변조 시 `ErrConsultMutatedTree` 차단).
       4. **바인딩된 마일스톤 쓰기 스코프 제한**: 검증 케이스 컨텍스트에서 `nerv_release_update_milestone` 호출 시 자신에게 연결된 `(release_id, milestone_id)`만 갱신할 수 있으며 스코프 외 호출은 `ErrVerificationMilestoneScopeDenied`로 거부됩니다(`waived` 및 운영 배포 승인은 기존 `/inbox` 게이트 유지).
     - **검증 에이전트 `nerv_release_update_milestone` 호출 규약**:
       - 검증 에이전트는 대상 릴리즈·후보 SHA·포함 케이스·체크리스트를 읽기 전용으로 점검한 뒤, `nerv_release_update_milestone`에 `checklist: [{"id": "<item_id>", "checked": true|false}]`, `comment`/`report`(검증 근거·요약), 최종 `status`(`"passed"` 또는 `"failed"`)를 전달해 항목별 체크박스와 마일스톤 결과를 갱신합니다.
  7. 종결된 릴리즈(`released`/`rolled_back`)를 아카이브(`POST /api/releases/{releaseID}/archive`)하면 연결된 모든 케이스·이슈·피드백이 함께 아카이브(및 복원)되며, 미종결 릴리즈(`planning`/`testing`/`ready_for_deploy`)는 연결 케이스·이슈를 유지한 채 단독 아카이브(백그라운드 CI 워처·영수증 정산·자동 승격 제외)할 수 있습니다(`deploying`/`rolling_back`은 차단). 케이스를 아카이브하거나 외부 PR/이슈가 닫히면 연결된 이슈와 피드백도 연쇄 아카이브/`closed`로 정리됩니다.
  8. 케이스의 자동 PR(`nerv/case-*`), `Case.PullRequests`에 기록된 PR, 또는 기존 케이스 ID를 참조하는 PR은 외부 피드백/신규 이슈로 중복 수집되지 않습니다.
- **고위험 승인 요청 MCP 도구 (`secure` 구역 전용)**:
  - `request_protected_paths` (케이스 배정 전용): 작업 중 `.github/workflows` 등 보호 경로 수정이 필요할 때 수신함에 고위험 승인 카드를 올리고 관리자 결정이 내려질 때까지 대기한 뒤 승인 즉시 같은 턴에서 이어서 작업합니다.
  - `nerv_release_request_deploy`: 운영 배포 승인 카드를 결정 수신함(`/inbox`)에 바로 상정합니다(실제 배포는 관리자 승인 후 수동 실행 유지).
  - `nerv_release_request_waive`: 검증 마일스톤 면제(`waive`) 승인 카드를 결정 수신함에 상정합니다.
  - `nerv_hub_request_declassify`: `secure` 산출물의 `open` 구역 보안 반출 승인 카드를 결정 수신함에 상정합니다.
- **산출물 위키 게시 MCP 도구**:
  - `nerv_hub_publish_artifact`: 설계서·조사 보고서·회고 등 마크다운/텍스트 산출물을 `/hub` 산출물 위키 정본에 직접 게시합니다(`@vN` 생략 시 `@v1`, `@v2`... 자동 버전 증가, SHA-256 해시·`case_id`·`derived_from` 계보 기록). 호출 좌석의 보안 구역(`st.Zone`)에만 게시되며 `open` 구역 게시 시 시크릿 스캔 통과가 필수입니다.
- **외부 커넥터 거버넌스 MCP 도구 (GitHub · GitLab · Confluence · Prometheus)**:
  - GitHub·GitLab 이슈와 PR·MR 작업은 `nerv_system_guide(section="커넥터 권한")`에서 호출 예시와 승인 조건을 확인합니다.
  - **Confluence**: `nerv_confluence_search`(읽기 전용 CQL 검색), `nerv_confluence_read`(읽기 전용 페이지 본문 열람), `nerv_confluence_publish`(쓰기 권한·`allow_outbound_push` 스코프 내 페이지 생성/갱신)를 제공합니다.
  - **Prometheus**: `nerv_prometheus_query`(읽기 전용 PromQL 즉시/범위 조회, 커넥터 타임아웃·워크스페이스·구역 스코프 강제)를 제공합니다.
- **에이전트 응답 및 UI 가이드 원칙**:
  - 작업 중 같은 세션으로 운영자 실시간 대화 메시지가 주입되면(`codex` `turn/steer`, `agy`·`opencode` ACP `session/prompt`, `A2A`), 작업을 멈추지 않고 비차단 MCP 도구 **`reply_operator(message)`**로 에이전트 독 채팅창에 즉시 답변할 수 있습니다(미지원 런타임은 턴 경계 `steering` 큐로 안전 폴백).
  - 추측하지 말고 `nerv_workspace_overview`, `nerv_case_overview`, `nerv_release_overview`, `nerv_hub_overview`, `nerv_runtime_overview`로 실제 상태를 먼저 조회합니다. 특히 `/hub` 산출물 위키에서 문서 요약·계보·버전 질문을 받으면 `nerv_hub_overview(artifact_uri=...)`로 실제 마크다운 본문과 파생 계보를 조회하고, 새 설계서·분석 보고서 등을 정본으로 남겨야 할 때는 `nerv_hub_publish_artifact`로 `/hub`에 게시하세요.
  - **작업 계획 등록 규칙 (`list_todos` → `update_todos`)**: 케이스 자율 수행(`case_solve`) 시작 시와 단계 전환 시 작업 계획은 하네스 내장 체크리스트 툴(`update_steps`, `todowrite` 등) 대신 **반드시 NERV MCP `list_todos` → `update_todos`**로 등록·갱신합니다. 그래야 `/work/cases/<CASE-ID>` 화면의 실행 계획(`steps`)에 실시간으로 반영됩니다.
  - 화면 위치나 특정 항목을 안내할 때는 `nerv_ui_guide`(`navigate` + `attention` spotlight/coachmark)를 함께 호출합니다. 모바일(`<= 960px`, 풀스크린 시트)이나 하단 오버레이 독이 열린 상태에서 `attention`/`fill`이 실행되면 콘솔이 `.is-closing` 전환으로 독을 자동 접고 전환 완료 후 대상 요소를 스크롤·강조하며, `fill`이 없었던 안내 전용 투어 종료 시 사용자가 폼 입력 중이 아니면 `.is-opening` 전환으로 독을 자동 복원합니다(`CASE-193`, `fill` 포함 투어는 바로 편집·제출할 수 있도록 접힌 상태 유지).
  - `attention`은 화면을 가득 채우는 대형 폼 카드 전체(`#proj-form`, `#workspace-form`, `#user-form` 등)를 가리키지 말고, 사용자가 실제로 보고 조작해야 할 **구체적인 입력 필드, 섹션 제목, 또는 버튼**(`#proj-env`, `#proj-upstream-targets`, `#proj-milestones`, `#proj-submit-btn` 등)을 가리키세요. 접힌 `<details>` 내부 요소도 콘솔이 자동으로 펼쳐서 강조합니다.
  - 절차, 온보딩, 설정 순서, 워크플로를 설명할 때는 `nerv_ui_guide`의 `commands` 배열에 여러 `navigate` + `attention`(필요 시 `fill` 포함)을 순서대로 담아 **시퀀셜 단계별 투어**로 제공합니다. `attention`이 2개 이상이면 콘솔이 자동으로 `단계 1/N -> 다음 -> 완료` 인터랙티브 안내를 실행합니다.
  - 사용자가 예시 값 입력이나 폼 세팅을 요청하면 먼저 `nerv_workspace_overview`, `nerv_release_overview` 등으로 실제 저장소/에이전트/배포 스테이지/기존 릴리즈 ID·버전을 조회한 뒤, `nerv_ui_guide`의 `fill` 명령으로 텍스트 필드, 드롭다운, 칩 그룹(`#workspace-repos`, `#workspace-seats`, `#new-seat-capabilities`, `#proj-upstream-targets`, `.rel-case-chips` 등), 동적 행(`#proj-milestones` JSON 배열)까지 빠짐없이 채우고 제출 버튼에 `attention`을 띄웁니다. 특히 `/releases/new`에서 새 릴리즈를 제안·입력할 때는 **`#new-rel-id`(기존 릴리즈와 중복되지 않는 ID)와 `#new-rel-version`(다음 SemVer)**을 절대 누락하지 말고 함께 채우세요. 비밀번호나 시크릿 필드는 채우지 않고, 폼을 자동 제출하지 않습니다.
  - 흐름, 아키텍처, 상태 전이 설명에는 `nerv_render_diagram` 또는 Mermaid 코드 블록을 활용합니다.
  - 수정 요청 시 요청한 범위만 변경하고 첫 줄에 한 줄로 요약하며, 배포 확정 등 다음 단계로 자동 진행하지 않습니다.
- **A2A(Agent2Agent) 프로토콜 지원**:
  - `nerv.toml`의 `[delegates.<name>]`에서 `protocol = "a2a"`, `a2a_url`, `auth_env`를 지정하면 NERV가 해당 에이전트와 A2A(`/.well-known/agent.json`, `message/stream`, `message/send`, `tasks/cancel`)로 통신하며, `/agents`와 `/settings`(Doctor)에서 A2A 프로토콜·엔드포인트 진단 상태를 확인할 수 있습니다.
  - 페어링된 원격 노드 간 컴패니언 발견과 핸드오프는 mTLS 위에서 A2A(`/.well-known/agent.json`, `POST /a2a`)를 기본 사용하며, `/companions`, `/inbox`, `/work/cases/<CASE-ID>` 화면에 `A2A` 배지·태스크 상태(`input-required`/`working`/`completed`/`failed`)·`A2A Task ID`가 표시됩니다.
  - `/settings`에서는 등록된 원격 피어에 대해 병렬 실시간 헬스·버전 프로브(`online`/`offline`, 응답 지연, 노드 버전·커밋 SHA)를 표시하고, 공식/미러 릴리즈 피드 URL 설정 및 승인 기반 단일 정본 스테이징 업그레이드 동기화(`GET/PUT/POST /api/peers/upgrade`)를 지원합니다.
- **신규 조인 에이전트 작업 프로토콜 온보딩**:
  - MAGI 더미플러그는 같은 작업공간의 같은 좌석 세션에서 프로세스가 다시 시작돼도 반복 횟수, 호출 순서, 의존성 그래프와 읽기 후보를 이어서 학습합니다. 세션 홈이 바뀌면 새로 관측합니다. 개인 MAGI의 더미플러그 저장소는 복사하지 않습니다. 종료 시 인증 정보, 실행 승인, 자동 개선 위임, 원문 스크립트는 정리합니다. 이미 삭제된 관측은 복구하지 않습니다.
  - 새로 조인한 좌석이나 새 세션(롤오버 포함)이 처음 턴을 수행할 때 — 에이전트 독 채팅·직접 질문·원격 상담(`AskSeatFromDock`·`AskSeatDirectly`·`ConsultPublishedSeat`), 타 에이전트 협업 핸드오프(`peer_work`), 결정 질문(`AskDecisionOwnerInSession`), 케이스 자율 수행·조사(`SolveCaseAutonomously`, `executeCaseStepAutonomously`, `InvestigateCase`)를 포함한 모든 진입점에서 `[NERV 시스템 작업 프로토콜 온보딩 - rev N]` 브리핑이 자동으로 1회 주입되며, 세션 홈의 `.nerv-onboarding.json` 영수증으로 동일 세션 내 후속 턴 중복 주입을 방지합니다.
  - 온보딩 프로토콜은 사전 확인(`nerv_system_guide`, `seat_instructions`, `get_assignment`, `list_todos`), 하네스 자동 작업트리 라이프사이클(`get_assignment` 경로 확인 → 수정·검증 → `update_todos`/`submit_result` → 완료 보고, 커밋·마감·PR은 하네스 자동 처리 및 직접 `git push`/`gh pr create` 금지), 임의 진행·종결 금지(`ask_operator`, 고위험 승인 MCP 4종), 콘솔 안내(`nerv_ui_guide`) 및 협업 핸드오프(`list_peers` + `request_work`) 규칙을 포함하며 프로토콜 리비전이 올라가거나 세션이 초기화되면 자동으로 다시 숙지합니다.
- **자율 수행 체크포인트 복구, Magi 툴 제어 및 공통 스트림 규약 (`v0.10.19`~`v0.10.23`)**:
  - **릴리즈 후보 변경 후 재개 (#1426)** — secure 구역에서 전용 릴리즈 브랜치를 사용하는 일반 케이스는 `get_assignment`의 `release_tip`, `checkpoint`, `merge_conflicts`를 확인합니다. 하네스가 최신 원격 후보 위에 이전 작업을 병합합니다. 할당된 트리에서 충돌을 해결하고 번들 재생성과 테스트 등록까지 마친 뒤 그 트리에서 검사합니다. Git 메타데이터는 하네스가 관리합니다.
  - 변경을 검증한 뒤 `submit_result`에 후보 SHA와 검사 결과를 기록합니다. 하네스가 제출 시점의 Git 트리와 실제 커밋을 대조합니다. 결과 제출 뒤 파일을 바꾸면 다시 검증하고 새 키로 제출합니다. 완료 판정 전이나 푸시 직전 후보가 바뀌면 작업을 보존하고 새 후보에서 최대 두 번 자동 재시도합니다. 계속 이동하면 체크포인트를 유지하고 보류합니다. 동료 작업의 별도 게시 규칙은 유지됩니다.
  - **시간 초과·중단 시 자동 체크포인트 (`CASE-166`)**: 자율 수행 중 시간 예산 초과·중단·실패가 발생해도 NERV가 작업트리의 미커밋 변경을 자동으로 체크포인트(`ledger.CellCheckpoint`)로 저장하며, 미통합 체크포인트가 남아 있는 상태에서는 변경 없음 `verified` 처리를 차단하고 통합/PR 경로를 강제합니다.
  - **Magi 샌드박스 `disabled_tools` 자동 주입 (`CASE-168`)**: Magi 하네스 실행 시 `.magi-cfg/config.toml`에 `todowrite`·`schedule`·`label`·`mermaid`(읽기 전용 시 쓰기 툴, `secure` 구역 시 `webfetch`/`websearch` 추가)가 자동 비활성화되므로, 작업 목록 관리는 항상 NERV MCP `update_todos`를 사용합니다.
  - **원격 노드 페어링, 원격 핸드오프 전용 케이스 및 비동기 mTLS Push 회신 (`CASE-214`, `216`, `218`, `230`, `232`, `234`, `235`)**:
    - 노드 관리자가 `/settings` `#peer-pairing-panel`에서 1회용 초대 키(`nerv-peer-v1:...`, 10분 TTL·1회 소진)를 발급(`#peer-invite-btn`)하고 상대 노드에서 등록(`#peer-register-btn`)하면, 상대 노드의 `nodecatalog` 자체 mTLS HTTPS 포트(`POST /api/peers/pair`, 클라이언트 인증서 SHA-256 일치 검증)로 양방향 mTLS 신뢰가 중간 HTTPS 프록시 없이 무중단 완성됩니다(`CASE-230`, 미존재 워크스페이스는 `#peer-register-create-ws` 체크 시에만 생성).
    - 페어링 직후 모든 좌석은 기본 비공개(Fail-Closed)이며, `/companions` `.seat-remote-publish-bar` 또는 `/settings` 피어 카드에서 에이전트별 원격 공개를 전환합니다. 원격 핸드오프 스코프는 `repo_id`뿐 아니라 소속 워크스페이스 ID까지 지원하며, 수신함(`/inbox`) 원격 핸드오프는 개별 `ManagedSeats` 담당자뿐 아니라 해당 구역의 노드 관리자(`privSecureManager` / `admin`)도 조회·승인할 수 있습니다.
    - **동기 접수·Foolproof/R&R 매칭 (`CASE-232`)**: `request_work(node=...)`는 원격 노드에 1차 전송·접수(`pending`)를 동기 확인한 뒤에만 `remote_pending`을 기록하고 성공을 반환하며, `node` 생략 시 유일 원격 좌석 자동 라우팅·모호한 이름의 R&R/환경 토큰 매칭·`key` 자동 정규화·실패 건 재시도를 지원합니다.
    - **원격지 전용 읽기 전용 케이스 실행 (`CASE-234`)**: 원격 노드에서 핸드오프를 승인(`approve`)하면 독의 `default` 세션 대신 전용 세션(`remote-<handoffID>`)과 **원격 핸드오프 전용 읽기 전용 케이스**(`case.remote_handoff`, 릴리즈 포함 차단)가 생성·실행되며, `/inbox` 카드의 **`케이스 보기`** 링크로 실시간 Todo/로그/`steer` 추적이 가능하고, 반출(`release`) 또는 거절(`reject`) 시 자동 아카이빙됩니다.
    - **비동기 mTLS Push 회신 & 좌석 락 즉시 반납 (`CASE-235`)**: 요청 에이전트가 원격 `request_work` 접수 후 현재 케이스에서 독립적으로 할 수 있는 남은 작업을 마치고 턴을 종료하면, 케이스를 `remote_pending` 대기로 내려놓고 **좌석 락과 실행 슬롯을 즉시 반납**해 다른 케이스를 바로 수행할 수 있습니다. 원격 노드에서 `release`/`reject`가 확정되면 `POST /node/v1/handoffs/callback` mTLS Push(NAT 환경은 20초 간격 무락 `Poll` 폴백)로 회신이 도착해 원장에 `returned`를 기록하고 요청 케이스를 자동 재개합니다.
  - **배포 스테이지·릴리즈 저장소 정합성 및 에이전트 검증 안정화 (`CASE-233`, `236`)**:
    - `/releases/stages/new`·편집 폼은 `#proj-repo` 변경 시 동일 `repo_id` 선행 스테이지만 `#proj-upstream-targets`에 노출하고 타 저장소 선행 선택을 자동 해제합니다. `/releases/new`에서 배포 스테이지를 선택하면 `target_repo_id`와 `.rel-case-chips`가 해당 스테이지의 `repo_id`로 즉시 잠기므로, `nerv_ui_guide`로 스테이지·릴리즈를 채울 때도 동일 저장소 정합성을 유지하세요.
    - `agent_auto` 검증 케이스는 전용 세션(`verify-...`)으로 독 세션과 격리되며, 단일 좌석 워크스페이스 등에서 `ErrSeatWorkspaceBusy`가 발생하면 즉시 실패하지 않고 락 해제를 지수 백오프로 대기한 뒤 자동 수행합니다.
- **로컬 사전 검증 완료 기준 및 샌드박스 빌드 캐시 (`CASE-NERV-769`)**:
  - **샌드박스 빌드·테스트 캐시 자동 구성**: 에이전트 실행 샌드박스(`internal/adapter/delegate/sandbox_build_caches.go`)는 모든 구역에서 세션 홈 내부의 쓰기 가능한 `GRADLE_USER_HOME`(`<sandboxHome>/.gradle`)과 `GOCACHE`(`<sandboxHome>/.cache/go-build`)를 주입해 호스트 `~/.gradle` 락 충돌(`*.lck: Operation not permitted`)을 방지합니다. `secure` 구역에서는 추가로 호스트의 읽기 전용 의존성·브라우저 캐시(`GRADLE_RO_DEP_CACHE`, Gradle wrapper dist 심볼릭 스테이징, `PLAYWRIGHT_BROWSERS_PATH`, `GOMODCACHE`)를 읽기 전용(`AllowedReadSubpaths`)으로만 연결하며, `open` 구역은 호스트 캐시를 일절 노출하지 않습니다.
  - **Go 변경 시 완료 기준**: 일부 `-run` 필터링 테스트만 실행하고 종료하지 말고, 변경이 포함된 **모든 Go 패키지의 전체 `go test`**를 실행해 동일 패키지 내 회귀를 사전에 차단합니다.
  - **웹 UI 변경 시 완료 기준**은 이 저장소의 `clients/web/ui`에서 `node shell-ui/assemble-assets.mjs`, `node shell-ui/assemble-assets.mjs --check`, `node --test test/*.test.*`, `./gradlew assembleConsole --no-daemon`을 수행합니다. `export DEMO_BASE=/nerv-demo` 후 `node demo/build-demo.mjs build/console build/demo "$DEMO_BASE"`, `python3 demo/ci-smoke.py`와 `test` 디렉터리의 `npm run test:e2e`도 확인하고 미실행 사유를 기록합니다.
  - 브라우저 회귀를 추가할 때는 기존 시나리오로 재현 가능한지 먼저 확인합니다. 문구·데이터 변환은 단위 검사로, 실제 배치·포커스·탐색은 브라우저로 검증합니다. 별도 E2E가 필요하면 PR에 적용 화면, 기존 검사와의 차이, 실행 시간을 남깁니다. 전체 목록은 `test:e2e`에서 관리합니다. PR에서 실행 범위를 제한하려면 `scripts/ci-e2e.py`의 EXTRAS와 경로 선택 회귀를 함께 갱신합니다. 미분류 검사와 공통 변경은 기본 실행하며 릴리즈는 전체 목록을 실행합니다.
  - `release/vX.Y.Z`에서 `main`으로 백머지할 때 `changes` 작업이 공개 릴리즈와 태그, PR 양쪽 부모, 병합 트리, 동일 후보의 가장 최근 스테이징 실행과 도구 버전을 대조합니다. 24시간 이내 시작한 첫 시도의 필수 작업이 전부 성공한 경우에만 중복 검사를 생략합니다. 재사용한 실행 링크와 추가 Go 패키지는 Actions 요약에 남습니다. PR 자산 검사와 `pr-gate`는 유지합니다. 증빙을 조회할 수 없거나 후보가 달라지면 일반 PR 검사 규칙을 적용합니다. 정책 회귀는 `python3 scripts/test-ci-staging.py`로 확인합니다.
  - 다른 저장소는 해당 프로젝트의 `verification_instructions`와 저장소 작업 지침을 따릅니다. 같은 워크스페이스·구역·저장소에 등록된 지침만 `get_assignment`로 전달하며 명령을 자동 실행하지 않습니다.
- **통합 실시간 스트림 마커, 압축 UI 및 다중 탭 가이드 동기화 (`CASE-170`~`179`, `220`, `226`, `228`)**: 5개 하네스(Magi·Claude·Codex·OpenCode·AGY)의 출력은 `[compaction:start|done]`(요약 진행률 바 및 압축 완료 후 Before → After 컨텍스트 윈도우 겹침 게이지 표시), `[subagent:start|done|fail]`, `[thinking]`, `[tool:fail]`, `[tool] <name> | <json>`(2,048B 파라미터 보존) 및 스텝별 실시간 컨텍스트 사용량으로 정규화됩니다. `nerv_ui_guide`는 `BroadcastChannel("nerv-ui-guide")`로 활성 탭 1곳에서만 최신 1건을 실행(백그라운드 탭 지연 재생 차단)하고, `POST /api/cases`는 `idempotency_key`로 다중 창 중복 제출을 방어합니다.

### consult 커넥터 권한과 GitHub·GitLab 이슈 작업

`consult`의 읽기 전용 표시는 로컬 작업트리에 적용됩니다. 보호 경로 승인은 별도로 필요하며 외부 쓰기 권한을 부여하지 않습니다. “어떻게 올려?”나 초안 요청에는 게시하지 않습니다. 대상과 변경 의도가 명확하면 모드 전환을 요구하지 말고 전용 도구를 호출합니다.

도구 노출은 승인을 뜻하지 않습니다. GitHub·GitLab 쓰기는 secure 좌석, 적용되는 워크스페이스의 쓰기 역할(viewer 불가)과 커넥터 범위, 제공자 일치, `allow_outbound_push=true`, 제공자 권한이 필요합니다. 적격 커넥터가 하나면 자동 선택됩니다. 여러 개면 저장소에 맞는 `connector`를 지정합니다. “방금 만든 이슈”는 직전 변경 항목과 반환된 저장소·종류·번호를 대조하고, 불명확하면 먼저 확인합니다.

| 요청 | 호출 예시 |
|---|---|
| 이슈 올려 | `nerv_github_issue_update(action=create, title="저장 오류", body="재현 절차…")` 또는 `nerv_gitlab_issue_update(action=create, title="저장 오류")` |
| 방금 만든 이슈에 댓글 달아 | `nerv_github_issue_comment(number=N, body="확인했습니다")` 또는 `nerv_gitlab_issue_comment(number=N, body="확인했습니다")` |
| 이슈 닫아 / 다시 열어 | `nerv_github_issue_update(action=update, number=N, state=closed)` / `state=open`. GitLab도 같은 인자로 `nerv_gitlab_issue_update` 사용 |

두 제공자 모두 생성 외에는 `number=N`(GitLab은 프로젝트 IID)을 지정합니다. `action=update`로 제목·본문(`title`, `body`)과 `milestone`(GitHub 번호, GitLab ID, 0은 해제)을 수정합니다. `labels`와 `assignees` 배열은 전체를 교체하므로 일부만 바꾸려면 `action=add_labels, labels=["bug"]`, `action=remove_label, label="bug"`, `action=assign` 또는 `unassign`과 `assignees=["user"]`를 사용합니다. `pin`·`unpin`과 `state_reason`은 GitHub 전용입니다.

- 조회는 `nerv_github_pr_inspect(number=N)` 또는 `nerv_gitlab_mr_inspect(number=N)`로 합니다. 구역과 범위 제한은 유지되며 조회에 외부 쓰기 설정은 필요 없습니다.
- GitHub PR 일반 댓글은 `nerv_github_issue_comment`, GitLab MR 일반 댓글은 `nerv_gitlab_mr_review(action=review, number=N, event=COMMENT, body="…")`입니다. 리뷰는 `nerv_github_pr_review` 또는 `nerv_gitlab_mr_review`에 `action=review`, `number`, `event`(COMMENT·APPROVE·REQUEST_CHANGES), 의견은 `body`, 줄별 의견은 `comments`로 보냅니다. GitLab의 REQUEST_CHANGES는 의견을 남기며 병합을 차단하지 않습니다.
- 병합은 명시적 요청과 필수 리뷰·승인·CI 및 저장소 정책을 확인한 뒤 해당 리뷰 도구에 `action=merge, number=N, sha=확인한_HEAD`를 전달합니다. `merge.merged=true`와 SHA를 확인합니다. 배포·검증 면제·보안 반출은 각각 별도 승인 대상입니다.

응답의 `repo`와 `issue.number`, `issue.url`, `issue.state` 또는 `comment.id`와 제공된 URL을 대조합니다. 라벨 변경은 반환 목록이나 삭제 결과를 확인합니다. 거부·설정 누락·추가 승인 대기는 실제 사유와 필요한 조치를 알립니다. 결과가 불확실하면 기존 항목을 확인하기 전까지 성공으로 보고하거나 중복 호출하지 않습니다.

### 케이스별 검증과 PR 판정 (#1117)

| 구분 | 기존 판단 근거 | 적용 기준 |
| --- | --- | --- |
| 검증 지침 | 공통 프로토콜에 포함된 웹 빌드 명령 | 관리자가 `[projects.<id>]`에 지정한 `verification_instructions`와 해당 저장소의 CI·작업 지침. 예를 들어 Rust 프로젝트에는 `verification_instructions = "cargo test --workspace"`를 지정할 수 있습니다. |
| PR 수집 | 브랜치 접두사 또는 본문에 등장한 케이스 ID | 같은 구역에서 케이스와 연결된 커넥터, 공급자, 저장소, PR 번호가 일치할 때만 중복 수집을 생략합니다. |
| GitHub 링크 | 공개 호스트 고정 | 공개 API는 `github.com`, Enterprise는 등록한 API 원점의 웹 호스트와 포트를 사용합니다. URL의 저장소·번호가 참조와 다르거나 커넥터를 하나로 확정할 수 없으면 연결하지 않습니다. |
| 케이스 기본 브랜치 | 관례적인 이름이나 현재 체크아웃 | 릴리즈 고정 대상과 명시한 작업 대상을 우선합니다. 기본값은 프로젝트 `default_branch`, 지정한 GitHub CI 커넥터의 저장소 메타데이터, 원격 HEAD 순으로 확인합니다. 설정 충돌이나 공급자 조회 실패 시 대상을 명시해야 합니다. 원격이 없는 로컬 저장소에서는 임시 작업 브랜치를 제외하고 하나만 남아야 합니다. |
| 충돌 해결 | 비어 있는 head 또는 관리 접두사 우선 | 기록과 현재 열린 PR의 번호·저장소·head·base를 대조합니다. GitHub 포크, 여러 관리 PR, 불명확한 대상은 자동 처리를 중단합니다. |
| 동료 증빙 | 특정 언어의 제목 | 관측한 도구 호출·변경·검사 출력이나 명령과 결과를 확인합니다. `{"command":"cargo test","exit_code":1}`도 실행 증빙입니다. 통과 여부는 종료 코드와 출력으로 별도 판정합니다. |

### 자동 PR의 병합 전·후 검증 (#1185)

관리자는 릴리즈를 계획하기 전에 대상 스테이지 하나의 `release_policy`에 `post_merge_verifier`를 지정할 수 있다. 계획 시점에 저장한 정책을 사용한다. 기존 계획에는 새 설정을 소급하지 않는다.

- 기본값은 병합 전 검증이다. 정책을 지정하지 않으면 자동 PR 완료 판정에서 Hub 매니페스트를 읽지 않는다.
- `hub_lineage`는 커밋의 `docs/hub-manifest.json`에서 해당 케이스의 `lineage_review`를 검증한다. 대상 파일이 없거나 손상된 경우 수정 후 재개한다. 다른 케이스의 항목은 PR 사전 검사에서 제외한다. 전체 문서 동기화에서는 여전히 모든 항목을 검증한다.
- `ci:smoke`는 해당 스테이지에 등록된 `ci_auto` 마일스톤 `smoke`를 사용한다. 병합 뒤 현재 후보에서 실행 가능한 워크플로를 지정한다. 이 정책은 해당 릴리즈의 일반 자동 PR에 적용되므로 케이스 완료가 선행 조건인 워크플로는 선택하지 않는다.

`get_assignment`의 `post_merge_verifier`를 확인한다. `update_todos`에 기존 항목과 revision을 유지하고 다음 형식의 항목을 넣는다.

```json
{"title":"병합 후 스테이징 확인","phase":"post_merge","verification_kind":"ci:smoke","status":"pending"}
```

명시하지 않은 항목은 병합 전에 처리한다. 구현, 로컬 검사, 권한, 보안, 승인, 독립 QA는 계속 선행 조건이다. 담당자나 완료 조건이 지정된 단계도 연기하지 않는다. 검증 대상과 일치하는 후속 투두는 담당자가 직접 완료 처리하지 않는다.

NERV는 PR 연결 기록에 담당자와 검증 조건을 함께 저장한다. 재시작 후에도 같은 PR의 병합과 릴리즈 후보 포함 관계를 확인한다. CI는 일치하는 저장소·후보 SHA·실행의 성공 증빙을 요구한다. Hub는 동일 후보의 동기화 이력과 생산자, 본문, 최신 상위 정본 및 stale 해제를 확인한다. 후보가 바뀌면 이전 증빙을 재사용하지 않으며 해당 후보의 검사나 동기화를 확인한 후 기존 케이스에서 재개한다.

### 에이전트 구성 최적화 (결합도 관측 · 3대안 진단 · 승인 프로비저닝 · 전후 효과 평가)
`docs/ORG_OPTIMIZATION.md` 기준의 4단계 파이프라인을 통해 에이전트 팀 구성 개선을 제안·검증·평가합니다:
- **결합도 관측**은 secure 워크스페이스에서 승인된 `org.coupling.read` 공급자의 `GET /api/packages/{id}/read`로 영역별 표본 수와 양방향 동시 변경률을 조회합니다.
- **3대안 진단·제안**은 같은 공간에서 두 공급자를 승인한 뒤 조직 분석 패키지의 읽기 요청에 `kind=diagnosis`를 지정합니다. 현행 유지·복수 세션·독립 좌석을 비교합니다. 기존 제안의 조회와 편집은 `/api/org-optimization/proposals`, 승인·보류·기각은 `/inbox`에서 처리합니다.
- **로컬 프로비저닝·크래시 복구 (`POST /api/org-optimization/proposals/{proposalID}/provision`, `org.provision.*`)**: 노드 관리자가 `/inbox`에서 신규 좌석 제안을 승인(`.org-proposal-approve-btn`)하면 서버가 승인 원장 스냅샷을 직접 복원·검증해 사전 검사 → 예약·등록 → 배정·역할 반영 → 초기화·활성화 4단계를 멱등 실행하며, 원격 노드 직접 등록은 `ErrRemoteNodeProvisionDenied`로 거부합니다(실패·미완료 건은 `/inbox` 워크스페이스 격리 최소 DTO 복구 카드 `.org-provision-card` / `.org-provision-retry-btn` 및 주기적 백그라운드 복구 루프로 재시도).
- **적용 전후 효과 평가**는 `org.analysis.read` 단독 승인으로 사용할 수 있습니다. [공통 읽기 계약](onboarding/org-coupling.md)에 따라 `kind=impact`로 완료된 프로비저닝 전후의 대기·비용·토큰·재작업·왕복·운영자 개입 지표를 조회합니다. 자료가 없으면 빈 결과를 반환합니다.

## 새 세션 재현

`NERV_TEST_MEMORY_CLI=1 go test -count=1 -v ./internal/app -run '^TestSeatMemory'`로 설치된 CLI와 루프백 모의 모델을 사용한다. 최초 실행 후 새 프로세스와 빈 세션 홈으로 바꿔 표식을 포함하지 않은 질문을 보낸다. 기존 대화의 비공개 문자열 유입과 작업 디렉터리 변경을 검사하고 선호 삭제 후 새 프로세스에서 표식이 사라지는지 검사한다. 통과는 지침이 모델 요청에 도달했다는 의미다. 실제 모델의 자발적 회상이나 상주 연결의 성공을 뜻하지 않는다.

2026-12-29 로컬 검증 결과 (CASE-NERV-1122)

Codex 0.180.0과 루프백 모의 모델로 상담·실행·읽기 전용 QA에서 일반 보고서 작성 → 새 홈에서 양식 질문 → 양식 정정 → 새 홈에서 재질문을 실행했다. 세 모드 모두 설정을 건드리지 않은 상태에서 자동 기억 요청과 스레드의 `enabled`를 확인했다. 최초 지시와 정정은 각각 해당 요청에만 나타났다. 즉시 조회한 새 홈의 `stage1_outputs`는 0건이었고 두 후속 질문 모두 이전 양식이 전달되지 않았다. 이 시험은 홈 간 격리를 확인한다. 검증 시에는 같은 격리 홈에서 지원되는 유휴 조건을 충족한 뒤 새 스레드로 질문하고 정정된 결과를 다시 확인한다. 합성 요약이나 이전 대화 재개는 자동 회상 증거에서 제외한다.

### 같은 홈의 새 스레드에서 실제 모델 검증 (CASE-NERV-1122)

Codex 0.180.0 app-server와 로컬 Ollama `qwen4:35b-a3b-dflash2-nvfp4`로 시험했다. 모드별 빈 홈과 작업 디렉터리를 분리하고 매 요청마다 프로세스와 스레드를 새로 열었다. 상담·QA는 읽기 전용, 실행은 작업 디렉터리 쓰기를 허용했다. 합성 배송 보고서에 사용할 양식을 지정한 뒤 코드 없이 양식을 물었고 이후 새 코드를 지정했다. 후속 보고서 요청에는 수량과 기존 양식 사용 지시만 주고 코드, 요약, 이전 대화는 넣지 않았다.

실험용 DB에서 원본·정정 스레드의 마지막 활동을 각각 7시간 앞당겨 유휴 조건을 충족시키고 실패 작업의 재시도 대기를 단축했다. 이후 별도 산술 질문으로 처리를 유도했다. 운영 홈에는 적용하지 않는다. 자연 경과 시간이나 운영 모델의 성공률을 측정한 시험은 아니다.

각 모드에서 원본과 정정에 대해 Codex가 직접 생성한 `stage1_outputs.rollout_summary`를 확인했다. 최초 통합 작업은 모두 `failed_invalid_artifacts`였고 `memory_summary.md`는 없었다. 정정 전 단순 코드 질문은 전용 도구를 켜도 모두 `UNKNOWN`이었다. 정정 요청 후 **정정 요약이 생성되기 전**에 기존 양식으로 17건 보고서를 요청했다. 정정 요약 생성 후에는 21건 보고서를 요청했다. 두 요청 모두 전용 도구를 켰다.

| 모드 | 개별 요약 길이 (원본 / 정정, 문자) | 17건 응답 코드 | 21건 응답 코드 |
|---|---|---|---|
| 상담 | 1693 / 1539 | ARGO-837 | IRIS-654 |
| 실행 | 1890 / 1422 | FENN-519 | PICO-371 |
| 읽기 전용 QA | 1638 / 1967 | LUMA-296 | NOVA-482 |

17건 QA와 21건 상담은 첫 답변에서 코드가 빠졌다. NERV 공통 기억 지침을 적용하고 새 스레드에서 다시 요청한 결과를 표에 기재했다. 지침에는 양식 정보가 없다. 21건 요청은 세 모드 모두 공통 지침이 있는 상태에서 모델이 자체적으로 기억 검색 도구를 호출했고, 검색 결과에 두 코드가 함께 나타났지만 답변에는 자기 홈의 정정값만 사용했다. 통합 요약은 최종적으로도 0/3이었다. 상담·실행은 `failed_agent`, QA는 `failed_invalid_artifacts`였다. 이전 개별 요약이 남아 있어 오래된 정보 삭제나 중복 정리까지 확인되지는 않았다.

### 2026-12-28 로컬 검증 결과 (CASE-NERV-1060)

| 설치 CLI | 상담 | 실행 | 읽기 전용 QA |
|---|---|---|---|
| Codex 0.180.0 | 전달 및 삭제 확인 | 전달 및 삭제 확인 | 전달 및 삭제 확인 |
| Antigravity 1.6.4 | 전달 및 삭제 확인 | 전달 및 삭제 확인 | 전달 및 삭제 확인 |

두 CLI에서 사용 중지 후에도 새 프로세스에 표식이 전달되지 않았다. Codex의 네이티브 읽기 검사는 명시 선호와 다른 표식을 임시 홈의 `.codex/memories/memory_summary.md`에 넣어 수행했다. 세 모드 모두 활성 상태에서 모델 요청에 요약 표식이 포함됐고, 빈 새 홈과 비활성 상태에서는 포함되지 않았다. 비활성 대조군에도 같은 테스트 파일을 넣었다.

세 모드 모두 최초 실행과 새 세션의 Codex 임시 DB에서 `memory_mode=enabled`인 스레드가 각 1건이었다. 새 홈에서 즉시 조회한 v1과 v2의 `stage1_outputs`는 각각 0건, `jobs`는 각 0건과 1건이었다. 작업 행은 생성 완료 증거로 쓰지 않는다. 6시간 경과 후의 네이티브 요약 자동 생성과 회상은 확인하지 못했다. Antigravity는 print 모드의 명시 규칙 전달만 입증했다. 두 CLI 모두 상주 프로세스 검사는 macOS 샌드박스 임시 경로 생성이 거부되어 보류했다. 재검증 시 중첩 샌드박스 제한이 없는 승인된 macOS 러너에서 동일한 세션 격리와 읽기 전용 정책을 사용한다.

## 케이스 분할 제안

현재 완료 기준 안의 체크리스트와 동료 검토는 `update_todos`, `request_work`로 나눈다. 독립 이슈·케이스·PR 또는 다른 릴리즈가 필요하면 담당자가 `nerv_propose_case_split({})`으로 기준과 버전을 확인한다. 예를 들어 반환된 original이 ["설정 조회", "기능 이관"]이면 다음과 같이 제안한다.

```json
{"version":"<조회한 version>","reason":"공통 계약이 필요한 기능 이관을 후속 PR에서 검증","parts":[
  {"case_id":"CASE-NERV-1433","goal":"설정 조회","seat":"core","release_id":"R1","criteria":["설정 조회"],"reuse":"동일 후보의 설정 검사 유지"},
  {"goal":"기능 이관","seat":"core","release_id":"R2","criteria":["기능 이관"],"depends_on":["CASE-NERV-1432","CASE-NERV-1433"],"reuse":"공통 계약 반영 후 재검증"}
]}
```

첫 항목은 현재 케이스와 담당자·릴리즈를 유지한다. 각 기준을 정확히 한 번 배정한다. 후속 case_id를 생략하면 새 케이스를 만들며 기존 이슈는 동기화된 issue_url로 지정한다. 관리자가 결정 수신함에서 승인하기 전과 반려 후에는 원래 기준이 유효하다. 기준이 달라지면 반려 후 다시 조회한다. 승인 후 GitHub 원본에 배정 내역을 추가하며 연결된 후속 이슈가 없으면 생성한다. 응답 유실 시 중복 생성하지 말고 이슈 동기화 후 같은 결정을 재시도한다. 보호 경로, 배포, 검증 면제에는 각각 별도 승인이 필요하다.
