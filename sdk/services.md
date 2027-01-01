# 외부 서비스 계약 v1

[기본 봉투와 서명](../docs/onboarding/external-plugin-v1.md), [등록·격리](../docs/onboarding/plugin-runtime.md), [설치와 롤백](../docs/onboarding/plugin-management.md)을 유지한다. 언어, 라이선스, 저장소와 배포 주기를 제한하지 않는다. SDK와 CLI 사용은 선택 사항이다. SDK 없이 만들 때도 v1 호환 표식인 `sdk_version`에는 `1.0.0`을 쓴다. 호스트는 플러그인 소스를 빌드하거나 비밀값을 전달하지 않는다.

## 선언과 주입

서명할 manifest.json의 선택 필드 `services`에 [공급자 예제](testdata/services/fixtures.json) 또는 아래 소비자 객체를 넣는다. 설치 범위는 workspace, 권한은 workspace.read 하나, 확장은 api.read와 선택적인 ui.iframe이다. api.command와 결합도 전용 데이터 투영은 이 계약에서 허용하지 않는다.

```json
{
  "version": 1,
  "transport": "wasi-json",
  "requires": [
    {"name":"SourceControl","min":1,"max":1,"operations":["pr.read"]},
    {"name":"Notification","min":1,"max":2,"operations":["delivery.read"],"optional":true}
  ],
  "publish":["pr.changed"]
}
```

* version과 transport는 필수다. provides, requires, publish, subscribe 중 적어도 하나를 선언한다. 인터페이스 이름은 대문자로 시작하는 ASCII 영숫자 1~63자, 작업·주제는 소문자로 시작하는 소문자·숫자·점 1~63자다. 같은 이름을 중복 선언할 수 없다. 제공 버전 major와 요구 범위 min, max는 양 끝을 포함한 1~65535 정수다. operations는 비어 있을 수 없다. optional 생략 시 필수다.
* 공급자가 요구 작업을 모두 제공하고 두 패키지 모두 현재 서명본·저장소·공간에 대해 승인돼야 한다. 필수 의존성을 먼저 해석하고 순환을 만드는 후보를 제외한다. 한 후보면 자동 선택하고 여럿이면 호스트의 select가 필요하다. 유효한 선택이 없으면 ambiguous다. 필수 조건이 빠지면 설치만 유지하고 실행을 막는다. 선택 조건은 해당 호출만 차단한다.
* secure 관리자 GET `/api/package-management?zone=secure&workspace_id=one`과 동일한 `X-Nerv-Workspace: one`을 사용한다. 설치 전 preview의 services를 확인한다. 설치 후 packages[].service_maps[]에는 schema_version, repository, 정책 revision, services, state, impact가 있다. state.active와 reason_code, bindings의 요구 범위·작업·provider_id 및 alternatives의 provider_id, display_name, version, major, approved, reason_code를 읽는다. impact는 제거로 변경될 consumer_id, optional, affected_operations와 가능한 replacement를 제공한다. capability.updated를 받으면 관리 응답과 전체 revision을 다시 조회한다. UI는 reason_code의 missing, ambiguous, cycle, unsupported, denied를 번역하고 번역이 없으면 reason_message를 표시한다. 상태·바인딩·대체 후보에 같은 규칙을 적용한다.
* [호스트 신뢰 목록](../docs/onboarding/plugin-runtime.md)의 개별 배포 항목에만 아래와 같은 services 배열을 추가한다. 예시는 공급자 쪽이다. 소비자 쪽은 같은 workspace, repository, operations를 지정하고 필요하면 `"select":{"SourceControl":"ext-sdk"}`와 `"publish":["pr.changed"]`를 지정한다. 소비자가 커넥터를 선택할 수 없다. 같은 공간·저장소·패키지에는 한 버전만 연결한다. 변경 시 이전 정책과 진행 중 응답을 무효화한다. 버전 변경, 롤백, 재기동 시 승인과 해시를 재확인한다.

```json
[{"workspace":"one","repository":"repo","connector":"origin","target":"team/repo",
  "workflow":"ci.yml","operations":["SourceControl/pr.read"],"subscribe":["pr.changed"]}]
```

## 조직 결합도와의 경계

기존 조직 결합도 플러그인은 `workspace.read`와 `org.coupling.read`만 사용한다. 특정 공급자나 SourceControl을 요구하지 않는다. 호스트가 정렬한 도메인별 사례 참조를 정수 순번으로 변환한 `{"v":1,"domains":[[0,1],[0]]}` 형식을 유지한다. 실제 저장소와 사례 식별자는 호스트에 남는다. 유효한 분석에서만 빈 쌍 목록을 허용한다. 누락된 필수 참조나 잘못된 결과는 분석 실패로 처리하며, 권한 거부는 403, 분석 불가는 503으로 구분한다.

공간·저장소별 정책 교체 시 이전 작업의 지연 응답을 폐기하고 다음 호출부터 현재 선언과 승인으로 구독자를 다시 구성한다. 클라이언트는 capability.updated 수신 시 이전 바인딩의 캐시를 버린다. 선택 기능 호출의 409 missing은 필수 기능을 비활성화하지 않는다.

## 호출과 이벤트

동일한 관리자 인증과 공간 헤더로 POST `/api/packages/ext-consumer/command?zone=secure&workspace_id=one`을 호출한다. UTF-8 JSON 한 건, 최대 8192바이트다.

```json
{"repository":"repo","interface":"SourceControl","operation":"pr.read","number":7}
```

호스트는 양쪽 권한을 검사한 다음 WASI read 봉투의 payload에 `{"schema_version":1,"interface":"SourceControl","major":1,"operation":"pr.read","number":7}`을 전달한다. 소비자는 data.accepted=true로 수락하고 공급자는 data.delegate에 같은 작업명을 반환한다. 호스트가 대상과 권한을 재검사하고 커넥터로 호출한다. 읽기 결과는 payload.result에 넣어 소비자의 수락을 다시 확인한다. HTTP 성공 예시는 `{"schema_version":1,"data":{"number":7,"state":"open"}}`이다. 원본 응답, 토큰, 댓글 본문은 게스트에 전달하지 않는다. 로그에는 주체·공간·대상·작업·결과를 기록한다.

| SourceControl@1 | 기본 서버 지원 범위 |
|---|---|
| repository.read | number 생략 또는 0, 연결과 대상 일치 확인 |
| issue.read | 양의 이슈 번호, 열린 이슈 목록에서 정확히 일치하는 건 |
| pr.read | 양의 PR 번호, 상태만 반환 |
| ci.read | PR 번호, 헤드 SHA와 지정한 워크플로의 단일 검사 상태 |
| issue.comment | 양의 번호와 comment 필수. 기본 서버는 거절한다. 별도 신뢰 어댑터가 외부 쓰기 허용과 호스트의 해당 요청 승인을 모두 확인해야 한다. 승인 대기는 403 approval_required와 decision_id로 알린다. |

기본 서버는 workspace의 커넥터·저장소 목록, secure 영역, 반출 정책, Git 원격 대상과 실행 권한을 확인한다. 공급자별 확장은 별도 인터페이스로 선언한다. 호스트가 Supports로 수락한 `.read` 작업만 공통 번호·상태 형식으로 확장할 수 있다. 원시 URL, 임의 메서드, 공급자 전용 쓰기는 지원하지 않는다. 400 invalid_request, 403 denied, 409 의존성 사유, 422 unsupported, 503 consumer_failed 또는 provider_failed를 구분한다. 미설치·비활성·회수 뒤 read와 command는 HTTP 403, schema_version=1, reason_code=denied와 기존 오류 문구 package unavailable을 반환한다. 상세 사유는 관리자 지도에서 조회한다. 승인이나 결과가 불명확한 쓰기를 자동 재시도하지 않는다.

이벤트는 같은 경로에 `{"repository":"repo","topic":"pr.changed","event_id":"pr-7-1"}`을 보낸다. 식별자는 영숫자·점·밑줄·하이픈 1~128자이며 비밀값을 넣지 않는다. 발행자와 구독자 각각 선언과 호스트 허가가 필요하다. 구독자의 read payload는 schema_version, topic, event_id만 포함한다. data.accepted=true로 수신을 확인한다. 반환값의 delivered, failed, duplicate를 확인한다. 공간·저장소 정책별로 발행자·주제·ID를 호출 전에 기록한다. 4096건이 차면 새 ID에 429 event_capacity를 반환한다. 정책 교체 또는 재기동을 넘는 영속 중복 방지는 제공하지 않는다. 구독자는 호출 시점에 다시 찾으므로 비활성화·제거 즉시 제외된다. 구독자의 실행 실패로 해당 승인이 회수되더라도 나머지 구독자는 계속 검사한다. 발행자와 수신자의 실제 연결, 배포본, 정책, 승인 세대가 유효할 때만 전달한다. 발행자 권한이 사라졌거나 연결이 바뀌면 이전 발행 응답을 폐기한다.

## 실행 경계와 재현

현재 실행 어댑터는 WASI Preview 1 표준 입출력 JSON 및 위 이벤트다. ui는 none 또는 iframe, storage는 none이 기본이다. iframe에는 ui.iframe과 격리 프레임이 필요하다. 프레임 내부 구현은 자유다. 게스트 파일·네트워크·환경·저장소 접근은 기본 거부한다. 별도 프로세스·컨테이너·원격 API, REST·gRPC·WebSocket, 호스트 렌더러·디자인 시스템, 자체 DB·파일·외부·호스트 저장소를 요청하는 다른 프로필은 현재 활성화할 수 없다. 지원하지 않는 transport, ui, storage는 unsupported로 표시한다. 원격 서비스의 보관·삭제를 호스트가 보장할 수 없으므로 별도 어댑터와 데이터 범위 승인 전에는 전송하지 않는다.

`standalone.py`, `fixtures.json`, `host.cjs` 세 파일만 빈 디렉터리로 복사하면 NERV 소스, Go, SDK, 전용 CLI 없이 Python 3, Node.js 24, unzip으로 배포본과 독립 실행을 확인할 수 있다.

```sh
# 복사한 디렉터리에서 실행
python3 standalone.py direct ext-direct
node host.cjs direct
```

[Go SDK 처리기](testdata/services/provider.go.tmpl)도 동일한 pr.read 입력과 출력을 검사한다. 독립 호스트는 신뢰된 예제의 해시와 응답을 검사한다. 서명 검증은 NERV 통합 검사에서 임시 Ed25519 키로 수행한다. 저장소 루트에서 `sh sdk/verify-services.sh "$(mktemp -d)/services"`를 실행한다. 일반 코어 PR과 분리된 기존 플러그인 통합 검사에서 동일하게 실행한다. 최초 미설치 빌드, 선언·그래프·커넥터, 독립 호스트, 설치·장애·회수·제거·재기동 로그와 hashes를 보관한다. core.test가 같은 NewServer를 기동하며 실제 외부 전송은 모의 커넥터로 대체한다.

최초 미설치 단계에서는 빈 상태 디렉터리에서 nerv-web을 기동해 /healthz 응답 200을 확인한다. 배포본 6개 각각의 서명과 권한 회수, 공간 격리, 승인, 오류 비공개, 응답 재검사, 구독 장애 격리 검사의 성공 기록이 하나라도 빠지면 검증을 중단한다.
