# 선택형 온보딩 API v1

기능 ID와 모드별 선택 범위는 [온보딩 확장 계약 초안](onboarding/README.md)에 정리했다. 확장 선언과 사용자 정의 설정은 v1 요청에서 제외한다.

최초 설치는 기존 설정 토큰으로 `POST /api/setup/apply`를 호출한다. 워크스페이스 추가는 노드 관리자가 `POST /api/workspaces/provision`을 호출한다. 둘 다 JSON을 사용한다.

## 요청

```json
{
  "onboarding_version": 1,
  "dry_run": true,
  "workspace": {"workspace_id":"team","name":"Team"},
  "repos": [{"id":"catalog","path":"/srv/catalog"}],
  "integrations": [{
    "name":"github-catalog","provider":"github","zone":"secure",
    "repo":"acme/catalog","auth_env":"GITHUB_TOKEN","sync_mode":"envelope_only",
    "allow_outbound_push":true
  }],
  "stages": [{
    "project_id":"staging","name":"Staging","target_repo_id":"catalog",
    "default_branch":"main","default_environment":"staging","ci_connector":"github-catalog",
    "pr_usage":"allowed","back_merge_mode":"actions","back_merge_method":"merge",
    "back_merge_workflow":"back-merge.yml","back_merge_ci":"ci.yml","back_merge_check":"pr-gate",
    "release_policy":{"release_branch_prefix":"rc/","post_merge_verifier":"ci:verify"},
    "milestones":[{"milestone_id":"verify","mode":"ci_auto","workflow":"ci.yml"}]
  }]
}
```

- 버전을 생략하면 기존 계약을 사용한다. v1은 `dry_run`을 명시해야 한다. 클라이언트는 먼저 `true`로 검사하고 응답의 `onboarding_version`이 1일 때만 같은 초안을 `false`로 저장한다. 버전을 응답하지 않는 구 서버에는 새 정책을 저장하지 않는다.
- 선택하지 않은 모듈은 생략한다. 클러스터 합류 요청에는 스테이지를 추가할 수 없다. 스테이지 ID는 고유해야 하고 선행 단계는 같은 워크스페이스와 저장소에 속해야 한다. 순환 참조를 허용하지 않는다.
- 각 스테이지의 `pr_usage`와 `back_merge_mode`는 명시적으로 선택한다. `forbidden`은 `disabled`만, `allowed`는 `disabled`, `case`, `actions`를 허용한다. 활성 모드는 `back_merge_method=merge`와 CI 커넥터가 필요하다. 워크플로 두 개와 필수 검사명은 actions에서만 사용한다. 비활성 필드는 생략한다.
- `release_policy`와 `milestones`는 [스테이지 정책](RELEASE_PROJECTS.md) 및 [검증 관문](RELEASE_TEST_MILESTONES.md)의 기존 JSON 구조를 따른다. `post_merge_verifier`는 생략하거나 `hub_lineage`, `ci:<milestone_id>`를 지정한다. CI 참조는 같은 단계의 CI 워크플로여야 한다. 태그·게시·관측 정책의 관문과 저장소 연결을 검사한다. 저장해도 기존 릴리즈 스냅샷은 바뀌지 않는다.
- 러너 등록·명령 입력을 지원하지 않는다. `verification_runners` 및 미정의 필드는 400이다. `approved_runner_ids`는 동일 구역·워크스페이스·저장소·스테이지의 운영자 승인 목록과 실행 허용 목록의 교집합이다. 신규 단계는 보통 빈 배열이다.

## 응답

구성 검사 응답은 HTTP 200이다. `valid`는 저장 가능 여부를 뜻한다. `checks`와 선택적인 `workspace_meta`는 유지한다. 외부 준비 상태는 저장과 별개로 판단한다.

```json
{
  "onboarding_version":1,"dry_run":true,"workspace_id":"team","valid":true,
  "checks":[{"id":"stage:staging","ok":true,"detail":"구성 유효"}],
  "readiness":"blocked",
  "stage_results":[{"project_id":"staging","readiness":"blocked","approved_runner_ids":[],
    "diagnostics":[{"code":"required_check_missing","status":"fail","field":"stages[0].back_merge_check","detail":"기준 브랜치 보호 규칙에 필수 검사를 등록하세요"}]}]
}
```

다음은 상태별 응답에서 준비 진단 필드만 발췌한 예시다.

```json
[
  {"readiness":"ready","stage_results":[{"project_id":"staging","readiness":"ready","approved_runner_ids":[],"diagnostics":[{"code":"ok","status":"pass","field":"stages[0].back_merge_mode","detail":"역병합 정책 확인 완료"}]}]},
  {"readiness":"unknown","stage_results":[{"project_id":"staging","readiness":"unknown","approved_runner_ids":[],"diagnostics":[{"code":"rate_limited","status":"unknown","field":"stages[0].ci_connector","detail":"저장소 권한 확인 불가 · GitHub 연결과 조회 권한을 확인하세요"}]}]},
  {"readiness":"not_applicable","stage_results":[]}
]
```

전체 우선순위는 구성 오류 또는 필수 실패 `blocked`, 필수 확인 불가 `unknown`, 확인 성공 `ready`, 대상 없음 `not_applicable` 순이다. 역병합 비활성 단계는 `skipped`로 표시한다. `field` 인덱스는 요청 순서대로 0부터 시작한다.

| 코드 | 의미 |
|---|---|
| missing_field, policy_conflict, scope_mismatch | 입력·참조 오류. 구성 수정 필요 |
| branch_unprotected, required_check_missing, workflow_unavailable | 보호 규칙·필수 검사·활성 워크플로 확인 필요 |
| back_merge_policy_mismatch, back_merge_token_missing | 저장소 정책 또는 환경 시크릿 등록 확인 필요 |
| connector_permission | 설정상 전송 불가 또는 외부 인증·권한 부족. status로 실패와 확인 불가 구분 |
| rate_limited, provider_unavailable, unsupported_provider | 호출 제한·조회 불가·미지원. 누락으로 단정하지 않음 |
| ok, not_applicable | 검사 통과 또는 대상 없음 |

미지 코드는 detail을 표시하고 성공으로 간주하지 않는다. 초안 구성이 유효할 때만 역병합 정책을 GET으로 조회하고 동일 요청의 같은 커넥터에서 응답을 공유한다. 실제 후보와 실행자 확인, 게시 증빙, 승인 및 승격 검사는 릴리즈 시점에 별도로 수행한다.

저장은 인증과 구성 검사를 다시 수행하고 기존 성공 본문에 `onboarding_version`, `readiness`, `stage_results`를 추가한다. 준비 진단만으로 저장을 막지 않는다. 잘못된 요청·지원하지 않는 버전·저장 시 구성 오류는 400, 인증·권한 실패는 401/403, 저장 시 기존 ID 충돌은 409이다. 오류 본문의 `error`는 문자열이다.
