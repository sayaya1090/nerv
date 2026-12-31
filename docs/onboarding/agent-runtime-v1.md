# AgentRuntime@1 CLI 프로필과 호스트 계약 · #1440

기준 후보 `83efec2bf65c45f31f893069adb6978e51b8b067`의 [DelegateAdapter](../../internal/port/port.go)는 Go 내부 포트다. 코어 담당이 세 연동부의 공개 계약과 프로필을 관리한다. 1차 구현은 서명된 옵션·세션 프로필과 호스트 선택 경로에 한정한다. [외부 패키지 v1](external-plugin-v1.md)의 read와 command는 런타임 기동 권한을 부여하지 않는다.

## 설치와 전환

1. 각 발행자는 UTF-8 `runtime.json` 원본 바이트에 Ed25519 서명을 생성한다. 서명은 64바이트 바이너리 `runtime.sig`다. 최대 64 KiB의 프로필에 실행 파일, 환경, 정책을 포함할 수 없다. 바이너리 경로와 권한은 호스트가 정한다.
2. 승인 담당자는 배포본과 별도로 얻은 공개키와 SHA-256을 대조한다. 전용 상태 디렉터리의 `runtime-packages/<소문자 SHA-256 hex>/`에 두 일반 파일을 둔다. 호스트의 `[delegates.codex]` 같은 설정에서 `protocol = "agentruntime@1"`과 `runtime_pin = "ext-codex:1.0.0:<공개키 hex>:<SHA-256 hex>"`를 지정한다. 예시는 자리표시자를 포함한다. 버전, 이름, 해시, 서명이 다르거나 패키지가 없으면 해당 슬롯은 비어 있다. 프로토콜을 유지한 채 pin만 비우면 다음 조립 시 해당 실행이 차단된다. 둘 다 지우면 기존 CLI 구성으로 해석하므로 회수 용도로 쓰지 않는다.
3. [엔진](../../internal/adapter/engine/bootstrap.go)은 조립 시 설정을 읽는다. 실시간 파일 감시는 하지 않는다. 내장 호스트는 `Options.RuntimeSlots`에 이름별 등록 함수를 제공해 설정 로드보다 우선할 수 있다. `Install`은 검증 실패 시 기존 슬롯을 보존한다. 회수는 별도로 `Remove`를 호출한다. 유효한 교체와 회수는 새 호출을 막고 실행을 취소해 종료를 기다린다. 기존 작업 이력과 실행 예약은 유지한다. 롤백은 이전 원본과 서명 및 승인 pin으로 다시 설치한다.
4. 한 상태 디렉터리를 여러 워크스페이스가 공유하지 않는다. 호스트는 `runtime-bindings`에 실행 ID와 구역·좌석·세션의 해시를 기록한다. 같은 실행 ID를 자동 재시도하지 않는다. 세션은 배포본과 발행자가 같은 경우만 재개한다. 예약 파일은 자동 만료되지 않는다. 결과가 불명확하면 작업 셀과 원장을 먼저 대조한다.
5. `/api/seats`의 `runtime_plugins`는 관리 대상으로 지정한 이름별로 `available`, `features`, 선택적 `version`을 반환한다. 가용성은 승인된 설치와 실행 파일 탐색 결과다. 실제 응답 여부는 별도 probe가 확인한다. 기존 `runtime_providers`에는 관리 대상의 내장 모델을 섞지 않는다.

## 검사와 한계

`sh scripts/verify-agent-runtime.sh`는 공개 SDK만 복사한 독립 Go 모듈의 빌드와 서명·세션·이벤트 검사를 먼저 수행하고 호스트의 모의 CLI, 구성 선택, 교체, 회수, 상태 API를 검사한다. 각 필수 테스트가 한 번씩 통과해야 한다. 서명키는 검사 중 생성하고 저장하지 않는다.

프로필은 명령행 인자와 네이티브 세션 ID 해석을 제공한다. 프로세스는 기존 호스트의 단발 실행 경로를 쓴다. 아래 JSON 요청·이벤트 검증기는 공개 SDK에서 별도로 검사하며 네이티브 CLI의 모든 스트림을 이 형식으로 전환하지는 않았다. 현재 선택 기능은 resume이다. 장기 실행·사용량·오류·모델 탐색과 고유 회귀의 완전 이관은 OpenCode #1489, Codex #1490, Magi #1491에서 진행한다. 전체 화면·실동작·동시 설치와 통합 릴리즈 CI는 #1492에서 검증한다.

[CI 워크플로](../../.github/workflows/ci.yml)의 `agent-runtime`은 프로필·SDK·실행기·설정·상태 API·검사 스크립트·Go 의존성·워크플로 변경 PR과 수동 릴리즈 검사에서 실행한다. PR은 `pr-gate`, 릴리즈는 `go-test`에서 필수 작업의 성공을 확인한다. 모의 선택 순서는 전체 미선택, Magi·OpenCode·Codex 단독, 전체, Magi 제외, 전체 해제다. 이 순서가 빠지거나 바뀌어도 검사가 실패한다.

## 현재 호출과 이관 대상

| 경계 | 현재 코드 | 분리할 책임 |
|---|---|---|
| 조립 | [BuildDelegates](../../internal/adapter/engine/bootstrap.go)가 기본 목록과 설정을 합쳐 A2A 또는 CLI를 생성 | 호스트가 승인된 제공자와 설치 세대 선택. 기존 Claude·AGY·A2A 경로 유지 |
| 호출 | [CLI](../../internal/adapter/delegate/cli.go)와 [전략표](../../internal/adapter/delegate/harness_strategy.go)가 이름으로 분기 | 호스트가 작업트리·실행 모드·자격증명·샌드박스·승인을 고정. 전담 모듈은 전용 호출과 결과 변환 담당 |
| 발견 | [공급자 탐색](../../internal/adapter/delegate/providers.go)이 모델 목록을 20초 캐시 | 설치 상태·모델은 공급자가 조회. 호스트는 공간·승인 세대별로 캐시하고 회수 시 폐기 |
| 장기 세션 | [바인딩](../../internal/adapter/delegate/cli_session.go), [네이티브 RPC](../../internal/adapter/delegate/resident_native.go), [Magi](../../internal/adapter/delegate/resident_magi.go) | OpenCode ACP와 steering, Codex app-server, Magi daemon의 요청·응답과 세션 ID 해석은 각각 전담 모듈 소유 |
| 화면 | [좌석 조회](../../internal/adapter/web/projection_seats.go)의 runtime_providers | UI/UX는 모델 목록과 런타임 가용성을 별도로 표시. 명시한 공급자가 사라지면 선택값을 유지하고 차단 사유 표시 |

## 언어 중립 메시지

SDK·전용 CLI 없이 UTF-8 JSON으로 구현한다. 아래는 선언부 예시다. 전체 파일은 [프로필 디렉터리](../../sdk/agentruntime/bundled)를 참조한다. 제공자는 설치 시 인터페이스 주 버전과 자체 배포 버전, 필수 작업과 선택 기능을 선언한다.

```json
{"interface":"AgentRuntime@1","id":"ext-example","version":"1.0.0","runtime":"example","operations":["probe","consult","execute","verify","interrupt"],"features":["resume"]}
```

호스트가 발급한 불투명 호출 식별자로 이벤트를 연결한다. 예를 들어 상담 요청과 응답은 다음 순서로 교환한다.

```json
{"interface":"AgentRuntime@1","run_id":"r1","operation":"consult","model":"example-small","prompt":"Summarize"}
```

```json
{"run_id":"r1","seq":1,"type":"output","text":"Ready"}
```

```json
{"run_id":"r1","seq":2,"type":"completed","usage":{"input_tokens":3,"output_tokens":1}}
```

- probe는 설치 여부·버전·상태·모델 목록을 반환한다. consult는 읽기 범위, execute는 승인된 작업 셀, verify는 폐기 가능한 검증 셀에 한정한다. interrupt는 동일 범위의 활성 호출만 중단한다. resume, questions, tools는 광고와 승인 모두 필요하다.
- 호스트가 발행자·서명·배포본 해시를 검증하고 구역·공간·좌석·세션·공급자·버전·승인 세대를 결합한다. 미충족 시 해당 동작만 차단한다. 복수 후보는 명시한 설정으로만 선택한다. 세션이나 명시적 선택을 다른 제공자로 대체하지 않는다.
- 임의 셸, 경로, 환경 변수, 정책 변경을 받지 않는다. 비밀은 호스트가 보관한다. 입력과 응답에 원장 객체나 권한 상승 필드를 넣지 않는다. 실행 직전과 결과 반영 전에 승인과 세대를 확인한다. 미등록 필드·잘못된 호출 ID·역순·중복 종료·종료 후 이벤트는 거부한다.
- 교체 전 새 호출을 막고 진행 중인 호출을 종료하거나 명시적으로 중단한다. 회수·장애·제거는 자식과 구독을 정리하고 늦은 출력을 폐기한다. 실행 결과가 불명확하면 원장과 작업 셀을 보존하고 자동 재실행을 금지한다. 롤백은 이전 배포본을 다시 검증하고 새 승인을 받는다.

## 후속 통합 검사

각 런타임 전담자는 NERV 소스 없이 별도 빌드한 배포본과 고유 고정 데이터를 제출한다. OpenCode는 ACP 재개와 조향, Codex는 스레드 재개·사용량과 읽기 전용 옵션, Magi는 질문 응답 상관관계와 작업공간 불일치를 포함한다. 공통 호스트는 버전 불일치, 필수 작업 누락, 선택 기능 거부, 권한 상승, 중단 경쟁, 세대 교체, 중복 이벤트와 공간 간 재개를 검사한다.

Release QA는 [인수표](plugin-acceptance.md)에 최초 전체 미설치, 각 단독 설치, 복수 동시 설치, 장애·비활성, 제거 후 재기동을 별도 행으로 기록한다. 같은 코어에서 한 배포본만 교체하고 나머지 세션과 관리 기능을 확인한다. 독립 호스트 모의 검사와 설치된 실제 런타임 실행을 구별한다. 구현·계약·실행기 변경과 릴리즈에서 필수 검사 누락·0건·취소·건너뜀·실패를 차단한다.
