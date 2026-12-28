# 릴리즈 역병합 Actions 정책

관리자가 대상 스테이지의 `release_policy`에 승인한 GitHub 저장소와 역병합 작업을 함께 등록한다. 같은 계획에서 하나의 스테이지만 `back_merge`를 지정한다. 예시는 다음과 같다.

```json
{
  "repo": "acme/shop",
  "back_merge": {
    "repo": "acme/shop",
    "connector": "github-shop",
    "base_branch": "stable/next",
    "workflow": "reconcile.yaml",
    "ci_workflow": "checks.yml"
  }
}
```

- `repo`는 커넥터의 전체 소유자와 저장소에 일치해야 한다. secure 구역의 배포 커넥터, 워크스페이스 접근, 외부 쓰기 권한을 확인한다.
- 기준 브랜치는 운영자가 신뢰하는 브랜치로 지정한다. 별도 릴리즈 브랜치 `release/*`를 사용하고 두 브랜치를 구분한다. 워크플로는 `.github/workflows/` 아래 서로 다른 YAML 파일 이름으로 지정한다.
- `workflow`는 지정한 기준 브랜치에서 실행한다. 프로젝트 워크플로가 저장소·기준 브랜치·허용 실행 주체를 자체 검사하고 해당 PR의 필수 CI와 승인, 후보 및 두 브랜치 SHA를 재검증해야 한다. `ci_workflow`는 해당 PR의 검사가 끝났을 때 재조회를 시작할 이벤트를 한정한다. 웹훅만으로 통과시키지 않는다.
- 워크플로는 기존 `workflow_dispatch` 입력 `release`, `intent`, `attempt`, `candidate`, `branch`, `pr`, `expected_head`, `expected_base`를 받는다. 실행명은 `bm-{intent}-{attempt}`, 작업명은 `sync` 및 `bm-result {status} {pr} {created|reuse} {head} {base} {merge} {ci_run_id}` 형식이다. 누락된 SHA는 `-`로 표현한다. 병합 완료 시 커넥터가 PR과 후보·병합 커밋의 기준 브랜치 반영을 다시 조회한다.
- 정책을 등록한 뒤 신규 계획의 저장된 `release_policy`를 확인한다. 등록된 작업의 권한이나 커넥터가 사라지면 진행을 보류하며 다른 저장소에서 재시도하지 않는다. 새 계획에서 `back_merge`를 생략하면 전용 Actions를 실행하지 않고 종전의 일반 역병합 절차가 적용될 수 있다.
- 기존 계획의 정책과 이력은 수정하지 않는다. 정책 스냅샷이 없는 과거 계획은 기존 동작을 유지한다. NERV 프로젝트가 같은 작업을 계속 사용할 때는 신규 계획을 만들기 전에 `sayaya1090/nerv`, 실제 승인된 커넥터 이름, `main`, `back-merge.yml`, `ci.yml`을 명시한다. 저장소 전용 워크플로와 스크립트는 각 프로젝트에서 관리한다.
