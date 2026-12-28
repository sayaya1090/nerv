# 런타임 공급자 쿼터 API v1

## 조회와 갱신

`GET /api/agents?zone=secure&workspace_id=nerv`는 viewer 이상이 사용할 수 있다. 공급자에게 요청하지 않고 서버 메모리의 관측값을 반환한다. 기존 `state`, `quota`와 실행 전환 정책은 유지한다. 상태 이벤트가 없는 등록 런타임도 표시하며 이때 상태는 빈 문자열, 기존 `quota.remaining_pct`는 -1이다.

`POST /api/agents/quota/refresh?zone=secure&workspace_id=nerv`는 기존 변경 요청의 세션 인증과 Origin 검사를 거친다. 보안구역의 워크스페이스 운영자 이상 또는 노드 범위의 보안 관리자만 사용할 수 있다. `X-Nerv-Workspace`와 쿼리의 워크스페이스를 모두 지정할 경우 값이 같아야 한다. `Content-Type: application/json`으로 다음 본문을 전송한다.

```json
{"runtime_id":"rt_example"}
```

성공 응답 예시에서 `runtime_id`와 `provider_quota`는 목록의 해당 행에도 같은 구조로 포함된다.

```json
{
  "runtime_id": "rt_example",
  "provider_quota": {
    "status": "ok",
    "source": "codex",
    "observed_at": "2026-12-28T00:00:00Z",
    "stale": false,
    "can_refresh": true,
    "retry_at": "2026-12-28T00:00:15Z",
    "windows": [
      {"id":"primary","duration_seconds":18000,"remaining_pct":12.5,"used":null,"limit":null,"unit":null,"reset_at":"2026-12-28T02:00:00Z"},
      {"id":"secondary","duration_seconds":604800,"remaining_pct":0,"used":null,"limit":null,"unit":null,"reset_at":"2026-12-31T00:00:00Z"}
    ]
  }
}
```

같은 구역·워크스페이스·런타임의 최신 요청에 한해 `provider_quota` 전체를 교체한다. `can_refresh`가 거짓이거나 구버전 응답에 ID나 쿼터가 없으면 갱신을 제공하지 않는다. `retry_at` 전에는 재시도하지 않는다. ID는 불투명하며 인증 파일 교체로 변경될 수 있다.

## 상태와 오류

| HTTP 200의 status | 의미 |
|---|---|
| `ok` | 정상 관측, 실제 0% 포함 |
| `unknown` | 미관측 또는 미보고 |
| `unsupported` | 지원되지 않는 바인딩 |
| `auth_expired` | 공급자 인증 필요. NERV 세션 유지 |
| `rate_limited` | 공급자 요청 제한 |
| `error` | 시간 초과 또는 일시 오류 |

실패하면 같은 바인딩의 마지막 성공값과 UTC 관측 시각을 유지하고 `stale=true`로 표시한다. 성공 이력이 없으면 `windows=[]`, `observed_at=null`, `stale=false`다. 관측 후 5분이 지나면 오래된 값으로 표시하고 마지막 조회 후 24시간이 지나면 캐시에서 제외한다. 서버 재시작 시 캐시는 초기화된다. 동시 요청을 병합하고 10초 안에 응답하지 않는 공급자 조회를 취소한다. 정상·미관측은 15초, 조회 실패는 60초 후 재시도할 수 있다.

요청 오류는 `{"error":"invalid runtime_id"}` 형식이다. 400은 입력 오류, 401은 NERV 세션 인증 필요, 403은 권한 또는 갱신 불가, 404는 대상 부재·범위 불일치, 429는 NERV 요청 제한(`Retry-After` 초 단위), 5xx는 서버 오류다. UI는 HTTP 상태로 분기하고 원문 오류는 표시하지 않는다.

## 공급자 데이터

Codex CLI 0.180.0의 `codex app-server generate-ts`에서 확인한 v2 `account/rateLimits/read`를 사용한다. 모델 스레드와 턴은 만들지 않는다. 보안구역의 기본 로컬 Codex 인증만 지원한다. 개방구역, 격리망, 외부 게이트웨이, 원격 하네스, 여러 인증 경로가 섞인 행은 갱신하지 않는다.

`rateLimitsByLimitId.codex`를 우선하고 없으면 `rateLimits`를 읽는다. 두 표현이나 공유 계정의 여러 카드를 합산하지 않는다. `primary`와 `secondary`의 사용률을 100에서 빼고 분 단위 기간을 초로 변환한다. 개별 지출 한도가 있으면 `individual`로 구분하고 무제한이면 한도와 잔여율을 null로 둔다. 공급자가 보고하지 않은 값은 null이다. 초기화 시각이 지났다는 이유로 잔여율을 추정하지 않는다. UI 요약은 최저 잔여율과 해당 창의 초기화 시각을 함께 표시한다. 동률이면 응답 순서를 따른다.
