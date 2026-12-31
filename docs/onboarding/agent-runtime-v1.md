# AgentRuntime@1 계약 검토안 · #1440

기준 후보 `bc99ce387a9af9110ce416697aaa4fbd2f663639`의 [DelegateAdapter](../../internal/port/port.go)는 Go 내부 포트다. 아래 JSON은 구현 전 합의할 공개 경계다. [외부 패키지 v1](external-plugin-v1.md)의 read와 command는 런타임 기동 권한을 부여하지 않는다.

## 현재 호출과 이관 대상

| 경계 | 현재 코드 | 분리할 책임 |
|---|---|---|
| 조립 | [BuildDelegates](../../internal/adapter/engine/bootstrap.go)가 기본 목록과 설정을 합쳐 A2A 또는 CLI를 생성 | 호스트가 승인된 제공자와 설치 세대 선택. 기존 Claude·AGY·A2A 경로 유지 |
| 호출 | [CLI](../../internal/adapter/delegate/cli.go)와 [전략표](../../internal/adapter/delegate/harness_strategy.go)가 이름으로 분기 | 호스트가 작업트리·실행 모드·자격증명·샌드박스·승인을 고정. 전담 모듈은 전용 호출과 결과 변환 담당 |
| 발견 | [공급자 탐색](../../internal/adapter/delegate/providers.go)이 모델 목록을 20초 캐시 | 설치 상태·모델은 공급자가 조회. 호스트는 공간·승인 세대별로 캐시하고 회수 시 폐기 |
| 장기 세션 | [바인딩](../../internal/adapter/delegate/cli_session.go), [네이티브 RPC](../../internal/adapter/delegate/resident_native.go), [Magi](../../internal/adapter/delegate/resident_magi.go) | OpenCode ACP와 steering, Codex app-server, Magi daemon의 요청·응답과 세션 ID 해석은 각각 전담 모듈 소유 |
| 화면 | [좌석 조회](../../internal/adapter/web/projection_seats.go)의 runtime_providers | UI/UX는 모델 목록과 런타임 가용성을 별도로 표시. 명시한 공급자가 사라지면 선택값을 유지하고 차단 사유 표시 |

## 언어 중립 메시지 제안

SDK·전용 CLI 없이 UTF-8 JSON으로 구현한다. 제공자는 설치 시 인터페이스 주 버전과 자체 배포 버전, 필수 작업과 선택 기능을 선언한다.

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

## 합의할 적합성 검사

각 런타임 전담자는 NERV 소스 없이 별도 빌드한 배포본과 고유 고정 데이터를 제출한다. OpenCode는 ACP 재개와 조향, Codex는 스레드 재개·사용량과 읽기 전용 옵션, Magi는 질문 응답 상관관계와 작업공간 불일치를 포함한다. 공통 호스트는 버전 불일치, 필수 작업 누락, 선택 기능 거부, 권한 상승, 중단 경쟁, 세대 교체, 중복 이벤트와 공간 간 재개를 검사한다.

Release QA는 [인수표](plugin-acceptance.md)에 최초 전체 미설치, 각 단독 설치, 복수 동시 설치, 장애·비활성, 제거 후 재기동을 별도 행으로 기록한다. 같은 코어에서 한 배포본만 교체하고 나머지 세션과 관리 기능을 확인한다. 독립 호스트 모의 검사와 설치된 실제 런타임 실행을 구별한다. 구현·계약·실행기 변경과 릴리즈에서 필수 검사 누락·0건·취소·건너뜀·실패를 차단한다.
