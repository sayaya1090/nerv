# 릴리즈 후보별 CI/E2E 마일스톤 검증

## 스테이지 정책 이전

신규 계획 생성 전에 secure 관리자가 `GET /api/projects`로 기존 스테이지 전체를 확인한다. 기존 마일스톤과 다른 속성을 유지한 채 `PUT /api/projects/{projectID}` 본문에 아래와 같은 `release_policy` 객체를 추가한다. 설정 파일에는 `[projects.<id>]`의 `release_policy`에 JSON 문자열로 저장된다. 편집 시 필드를 생략하면 이전 값을 유지한다. 명시적으로 비활성화할 때는 해당 설정을 제외한 전체 정책 객체를 저장한다. 저장 후 재조회하고 신규 계획의 `nerv_release_overview`에서 `release.release_policy`와 후보 SHA를 대조한다.

```json
{
  "release_policy": {
    "repo": "acme/shop",
    "publication": {
      "target": "acme/site", "branch": "www", "ssh_host": "github.com",
      "workflow": "Docs", "labels": ["linux", "team"],
      "publish_step": "Deploy site", "commit_format": "Ship {repo} {sha} to {branch}"
    }
  }
}
```

### 프로젝트별 게시와 관측

다음은 사내 Actions 호스트에서 일반 Git 브랜치에 게시하는 서비스의 `release_policy` 예시다. 같은 스테이지에 독립 배포 항목과 배포·관측 스크립트, 관측 검토 항목을 등록한다.

```json
{
  "repo": "acme/orders",
  "publication": {
    "method": "git_push", "verifier": "actions_commit",
    "evidence_host": "git.example.org", "ssh_host": "ssh.example.org",
    "target": "acme/release", "branch": "stable",
    "workflow": "publish.yml", "publish_step": "Push",
    "labels": ["orders"], "commit_format": "publish {sha}",
    "guidance": "배포 미러의 stable 커밋과 게시 작업을 대조하세요."
  },
  "self_deploy_id": "deploy", "soak_id": "watch",
  "observation_source": "script:metrics"
}
```

- 독립 배포의 `test_kind`는 `git_push`로 설정한다. 지원하는 실제 게시 방식은 `pages`와 `git_push`다. 기존 기록의 기본값은 `pages`, `actions_commit`, `github.com`이다. `git_push`는 검증기와 증빙 호스트를 명시해야 한다. `evidence_host`는 포트·경로가 없는 호스트명이며 SSH 전송용 `ssh_host`와 별개다.
- 두 방식 모두 기존 전송 필드 `deployment_proof.pages`와 `demo_commit`을 사용한다. 검증자는 승인 호스트의 Actions job 및 게시 커밋 원본을 확인한다. 서버는 제출한 HTTPS URL, 저장소, 워크플로, 단계, 레이블, 후보 SHA, 훈련 ID와 중단 구간의 시각 순서를 대조한다. 외부 원본을 자동 조회하지 않는다. `recovery_only`는 복구 검증만 포함하며, `offline_call`은 격리 호출만 확인한다.
- 예시의 `deploy`와 `metrics`는 같은 스테이지의 등록된 script 항목이다. 현재 후보 배포가 통과한 후 읽기 전용 `metrics`를 포그라운드로 실행한다. 스크립트는 대상 서비스에서 실제 실행 SHA와 통계를 읽고 아래 형식의 JSON 한 건만 출력한다. 관측값과 원문에 인증정보를 넣지 않는다.
- `{"sha":"0123456789abcdef0123456789abcdef01234567","from":"2026-12-29T01:00:01Z","to":"2026-12-29T01:04:59Z","samples":8,"errors":0}`
- 검증기는 배포가 완료된 시각부터 관측 스크립트가 완료된 시각까지의 표본만 사용한다. 표본 0개, 관측원 누락, SHA 불일치는 미확인이다. 기존 마일스톤 판정과 별개로 참고용 통계만 제공한다. NERV 자체 계측은 `repo=sayaya1090/nerv`, `observation_source=nerv-process`로 지정한다. 외부 서비스에 NERV 프로세스 관측값을 대입하지 않는다.

### 기존 게시 계약

- 게시 증빙 대상은 `out-of-band-deploy`를 정의한 스테이지에 지정한다. `pages`는 `deployment_proof.pages.branch`와 원본 job 레이블, 단계, 커밋을 대조한다. `{sha}`는 전체 소스 SHA, `{sha7}`은 앞 7자리다. `offline_call`에는 별도 관리자 승인이 필요하며 SSH 대상은 `git@github.com:acme/site.git`, 명령은 `git-receive-pack 'acme/site.git'`이다. 게시 정책이 없으면 신규 계획의 게시 검증은 보류한다. 복구 전용 검증에는 이 설정이 필요 없다.
- NERV의 기존 게시 계약을 유지하려면 `repo=sayaya1090/nerv`, `target=sayaya1090/nerv-demo`, `branch=gh-pages`, `ssh_host=github.com`, `workflow=console-demo-pages`, 레이블 `self-hosted`와 `nerv-local`, 단계 `Publish to sayaya1090/nerv-demo (gh-pages)`, 커밋 형식 `Deploy console demo from {repo}@{sha7}`을 지정한다. 아래 스크립트와 파일명은 NERV 예시다. 다른 프로젝트는 고정된 대상에 맞는 훈련 도구를 사용한다.
- 자체 배포가 필요한 스테이지에 `{"self_deploy_id":"boot","soak_id":"watch"}`를 정책으로 지정한다. `boot`는 등록된 script 작업이며 같은 스테이지의 agent_auto 검증은 해당 후보로 통과한 뒤 시작한다. `watch`는 agent_auto 관측 항목이다. 실제 ID를 사용하며 두 역할을 모두 쓸 때는 같은 스테이지에 둔다. NERV에서는 각각 `post-prod-self-deploy`, `post-prod-soak`을 등록한다. 누락된 역할은 자동 추정하지 않는다. 관측은 참고용이며 인증 스모크는 관측 항목에만 후보 전체 SHA와 실행 ID를 연결한다.
- [역병합](BACK_MERGE_POLICY.md)과 [태그 게시 및 노트](RELEASE_TAG_POLICY.md)도 **신규 계획 생성 전** 등록한다. 각 역할은 선택한 스테이지 전체에서 한 번만 지정한다. 저장소, 역할, 입력 또는 승인된 기준 브랜치가 충돌하면 계획을 수정한 후 다시 생성한다. 이미 생성된 계획에는 설정 변경이 소급되지 않는다. 스냅샷이 없는 과거 계획은 당시의 고정 규칙을 유지한다. 정책을 바꿔야 하면 기존 이력을 보존하고 새 계획으로 재검증한다.

## 독립 배포 검증의 증빙 계약

`nerv_release_overview`에서 현재 후보와 `test_schedule`의 검증 케이스, 담당자, 체크리스트 ID를 확인한다. 접근 제한이나 기록 누락 시 해당 검증 케이스에서 `nerv_release_update_milestone`을 호출한다. 반드시 저장된 계획의 정책을 따른다. 체크리스트 개수로 정책을 추정하지 않는다.

### 독립 배포 정책 설정과 누락 복구

1. 관리자는 대상 스테이지의 `agent_auto` 항목에서 ID `out-of-band-deploy`를 확인한다. `독립 배포 증빙 정책`에서 복구 전용 정책을 선택하고 첫 항목에 교체·재기동·복원, 둘째 항목에 복구 경로 접근을 지정한다. 폼 자동 입력 시 `#proj-milestones` 배열에 다른 마일스톤을 유지하고 해당 항목에 `"test_kind":"recovery_only"`를 명시한다.
2. 저장 요청과 응답, `GET /api/projects` 및 `nerv_release_overview`의 `deployment_targets`에서 해당 ID의 `test_kind`를 대조한다. 기존 항목의 정책을 생략한 편집은 기존 값을 유지한다. 저장된 정책 자체가 누락된 경우 게시 증빙을 계속 요구한다. 프로젝트명, 번역 문구, 항목 수에 따라 정책을 변경하지 않는다.
3. 설정을 다시 읽은 뒤 신규 계획의 `test_schedule`에서 해당 스테이지의 `test_kind`, `recovery_only: true`, `chk-1`과 `chk-2`를 확인한다. 기존 계획 및 승인·면제 이력은 스테이지 저장으로 바뀌지 않는다.

진행 중인 계획을 명시적으로 전환할 때는 먼저 같은 저장소와 스테이지에 위 정책을 등록한다. secure 관리자가 미배포 단계의 면제되지 않은 `pending` 또는 `blocked` 항목에 한해 `POST /api/releases/{id}/milestones/out-of-band-deploy`로 다음 본문을 보낸다. 후보 SHA와 사유는 실제 값으로 교체한다.

```json
{"publication_scope":{"kind":"recovery_only","candidate_sha":"0123456789abcdef0123456789abcdef01234567","reason":"별도 데모 CI 유지 및 독립 복구 검증 분리"}}
```

관리자·시각·이전 정책·후보·사유가 기록됐는지 확인한다. 기존 검증 연결, 체크 결과, 게시 승인 및 배포 결정의 적용이 해제된다. 계획을 다시 조회하고 새 검증에서 두 항목의 근거를 제출한다. 완료·면제된 항목에 이 절차를 적용하지 않는다.

### 복구 전용 계획의 검증

서버가 신규 계획에 `recovery_only: true`를 기록한 `out-of-band-deploy`는 두 항목을 모두 확인한다. Release QA는 동일 후보의 격리 교체·재기동·백업 복원 원본(chk-1)과 운영 복구 명령 및 백업 경로 접근 근거(chk-2)를 대조한다. 통과 보고의 `comment`에 훈련과 복구 경로 접근 원본의 위치를 남긴다. 누락 시 `blocked`와 필요한 근거를 제출한다. 아래 예시의 SHA와 원본 위치는 실측값으로 바꾼다.

```json
{
  "release_id": "REL-example",
  "milestone_id": "out-of-band-deploy",
  "status": "passed",
  "checklist": [{"id":"chk-1","checked":true},{"id":"chk-2","checked":true}],
  "deployment_proof": {
    "candidate_sha":"0123456789abcdef0123456789abcdef01234567",
    "drill_run_id":"example-01",
    "replaced":true, "restarted":true, "restored":true
  },
  "comment":"example-01/drill.jsonl 및 example-01/backup-access.log 대조"
}
```

후보 변경 시 훈련을 다시 검증한다. `nerv-staging/demo-deploy` CI 실패는 계속 승격을 차단한다. CI 성공으로 중단 중 게시 호출을 입증할 수 없으며 이 호출은 미검증으로 남는다. 이 계획에는 게시 승인이나 게시 증빙을 요청하지 않는다.

### 기존 계획 및 게시 필수 정책

기존 계획과 게시를 명시한 템플릿에는 게시 검증을 유지한다. 아래는 세 항목 중 두 번째만 확인한 예다.

```json
{
  "release_id": "REL-example",
  "milestone_id": "out-of-band-deploy",
  "status": "blocked",
  "checklist": [
    {"id":"chk-1","checked":false},
    {"id":"chk-2","checked":true},
    {"id":"chk-3","checked":false}
  ],
  "block_reason": "Actions 원본을 열 수 없음",
  "needed_evidence": "중단 구간의 Actions job 및 nerv-demo 커밋 원본과 격리 훈련 로그"
}
```

반환된 상태와 `verification_hold`의 `missing`, `reason`, `needed`, `owner`, `resume`을 확인한다. 보류 중에는 운영 승격이 차단된다. 강제 재실행도 기존 케이스를 유지한다. 릴리즈 카드의 검증 케이스에서 원본을 전달받으면 같은 후보인지 확인한 후 새 근거를 `comment` 또는 `deployment_proof`에 담아 `running`으로 재개하거나 최종 판정을 제출한다. 확인된 결함은 `failed`와 함께 `defect_ref`에 실패 로그 위치와 재현 근거를 기록한다. 독립 배포에서 이 근거가 없는 실패는 보류로 기록된다. 면제는 수신함의 해당 항목 면제 승인이 필요하며 운영 배포 승인도 별도로 필요하다.

### 게시 증빙 유형 선택

게시 검증이 필요한 계획의 기본값은 실제 게시(`pages`)다. 기존 기록이나 코멘트, 수동 체크만으로 유형이 바뀌지 않는다. 실행 중이면 QA가 먼저 미확인 항목과 사유를 남겨 보류한다. 보안구역 관리자는 대기 또는 보류 중인 마일스톤 상세의 **게시 증빙 유형 변경**에서 현재 후보와 변경 사유를 확인하고 유형을 전환한다. 승인자·시각·후보·해시·사유와 이전 chk-3 결과는 이력에 남는다. chk-1·2와 기존 검증 케이스는 유지하고 chk-3만 다시 확인한다. 후보 또는 해당 검증 계획을 초기화하면 다시 실제 게시 기준을 적용한다.

`nerv_release_overview`에서 `test_schedule[].publication_scope`, `readiness.publication_kind` 및 `publication_unverified`를 확인한다. QA는 승인 유형을 변경할 수 없다. 두 유형 모두 현재 후보의 교체·재시작·복원과 전체 체크가 필요하다. 서버는 제출값을 대조하므로 관리자가 해시를 독립 확인하고 QA가 원본 로그와 러너 분리를 확인해야 한다.

#### 격리 호출 전용 (`offline_call`)

1. 관리자는 신뢰된 후보에서 `git show "$SHA:.github/workflows/console-demo-pages.yml" | shasum -a 256`으로 파일 해시를 계산한다. 해당 파일의 Publish 단계 `run: |` 블록을 YAML 문자열로 해석한 바이트(공통 들여쓰기 제거, 마지막 LF 포함)의 SHA-256도 확인한다. 원래 대상과 브랜치를 검토하고 두 값을 소문자 64자리로 등록한다.
2. 승인된 격리 서버와 별도 러너에서만 검증한다. 외부 통신·호스트 마운트·인증정보 없이 전용 PID 공간에서 후보의 게시 단계 원문을 실행한다. Git의 SSH 전송을 로컬 대역에서 포착한다. 운영 서버 중단과 외부 게시를 수행하지 않는다.
3. `deployment_proof`의 공통 필드와 `inputs` 세 해시를 제출한다. 이 유형에서 `inputs.workflow_sha256`은 위 파일 해시다. `pages`와 `reuse_basis`는 생략하고 `offline_call`에 다음을 넣는다.

| 필드 | 확인할 원본 |
|---|---|
| `source_sha`, `drill_run_id`, `publish_run_sha256` | 동일 후보와 훈련 ID, 승인한 게시 단계 해시 |
| `runner`, `server`, `basis` | 서로 다른 실행 환경 식별자, 분리·중단·호출·복원 기록 위치와 확인 근거 |
| `network_none`, `private_pid`, `no_host_mounts`, `no_credentials`, `uninterrupted` | 모두 true인 경우만 인정 |
| `destination`, `branch`, `ssh_command` | `git@github.com:sayaya1090/nerv-demo.git`, `gh-pages`, `git-receive-pack 'sayaya1090/nerv-demo.git'` |
| `down_samples`, `push_at`, `ssh_at`, `restored_at` | RFC3339 UTC. 중단 확인 시각 배열은 최대 1초 간격으로 증가해야 한다. 첫 확인 < push ≤ SSH < 마지막 확인 < 복원 순서다. |
| `backup_sha256`, `restored_sha256` | 백업과 복원 파일의 동일한 SHA-256 |

GitHub 접속·인증·쓰기 권한·원격 게시·Pages 서비스는 미검증이다. `pages_evidence_matched`를 변경하거나 이 근거를 실제 게시 또는 다른 후보에 사용하지 않는다.

### Pages 정책의 후보별 교체와 게시 기록

모든 항목을 확인한 뒤 `passed`와 체크리스트, 원본 위치를 담은 `comment`, 다음 형식의 `deployment_proof`를 제출한다. 아래 예시는 필드 형식만 보여준다. 검증자는 [운영 절차](OPERATIONS.md)의 격리 훈련 로그와 GitHub 원본을 직접 대조한다. 서버는 제출된 관측값을 검증하며 GitHub 조회나 러너 측정을 대신하지 않는다.

```json
{
  "candidate_sha":"aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa",
  "drill_run_id":"drill-example",
  "replaced":true, "restarted":true, "restored":true,
  "pages":{
    "source_sha":"aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa",
    "drill_run_id":"drill-example",
    "run_id":"123", "job_id":"456",
    "job_url":"https://github.com/sayaya1090/nerv/actions/runs/123/job/456",
    "workflow":"console-demo-pages", "runner":"example-runner",
    "labels":["self-hosted","nerv-local"], "conclusion":"success",
    "publish_step":"Publish to sayaya1090/nerv-demo (gh-pages)",
    "publish_conclusion":"success",
    "demo_commit":"bbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbb",
    "commit_url":"https://github.com/sayaya1090/nerv-demo/commit/bbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbb",
    "commit_message":"Deploy console demo from sayaya1090/nerv@aaaaaaa",
    "outage_start":"2026-01-01T00:00:00Z",
    "job_start":"2026-01-01T00:01:00Z",
    "publish_start":"2026-01-01T00:02:00Z",
    "commit_time":"2026-01-01T00:02:30Z",
    "publish_end":"2026-01-01T00:03:00Z",
    "job_end":"2026-01-01T00:04:00Z",
    "outage_end":"2026-01-01T00:05:00Z",
    "basis":"격리 훈련의 pages_evidence_matched와 완료된 job 및 게시 커밋 원본 대조"
  }
}
```

- 같은 훈련의 `start`, `swapped_while_down`, `healthy`, `backup_restored`, `local_drill_passed`를 확인한다. 게시 증거가 없으면 `pages`를 생략하고 보류한다. 로컬 데모와 중단 구간 밖의 성공은 게시 통과 근거로 사용할 수 없다. 중단 시작과 종료는 서비스 중단과 마지막 중단 확인 시각을 사용한다.
- 위 예시처럼 입력 측정값이 없으면 해당 후보에서만 사용한다. 재사용하려면 원본 제출 시 `deployment_proof.inputs`와 `pages.inputs`에 동일한 `script_sha256`, `workflow_sha256`, `runner_sha256`을 넣는다. 각 값은 소문자 64자리 SHA-256이다. 스크립트와 호출 의존 파일, 워크플로와 참조 액션의 고정 리비전, 러너 식별·레이블·OS·도구 버전·네트워크 및 게시 권한 구성을 각각 정렬된 JSON으로 정규화하고 UTF-8로 해시한다. 측정 목록과 방법을 원본 근거에 남기고 비밀값은 제외한다.
- 후보 변경 후 **교체 훈련은 다시 수행**한다. 기존 게시 기록이 남아 있고 새로 측정한 세 값이 모두 같으면 새 훈련 ID와 현재 `inputs`, 비교 근거 `reuse_basis`를 제출하고 `pages`는 생략한다. 서버가 보존한 원본 SHA, 실행 ID, 근거가 연결됐는지 확인한다. 입력이 바뀌거나 동일성을 확인할 수 없으면 새 게시 증거를 확보한다.

## CI와 E2E 검증 구성

아래 CASE-18 설계안의 설정 단위는 **배포 대상**이다. 테스트는 대상에 연결한 CI에서 실행한다. 콘솔에는 CI 작업과 선택한 필수 테스트 ID의 보고서 판정 근거가 표시된다. 아래 Linux·macOS 시나리오 중 플랫폼별 독립 재실행은 설계 예시다. 현재 콘솔의 재실행 단위는 설정한 워크플로다. [현재 설정 절차](#콘솔에서-배포-대상에-테스트-연결하기)

설계안에서 NERV는 후보를 지정할 때 **실행돼야 할 테스트와 플랫폼**을 확정하고, CI가 남긴 **실제 실행 증거**와 대조한다. 필수 조합 전체가 현재 후보에서 통과해야 마일스톤을 자동 완료한다.

## 배포 대상 설정과 PR 검토

다음은 제안하는 배포 대상 설정 예시다. 워크플로는 프로젝트가 이미 쓰는 파일을 가리킨다. 테스트 명령, 의존성 설치, 러너 이미지, JUnit 또는 Playwright 보고서 생성법은 워크플로에서 관리한다.

```toml
version = 1
repository = "example/console"
connector = "github-console"

[milestones.staging_e2e]
workflow = ".github/workflows/release-e2e.yml"
trigger = "observe"
report = "e2e-results.json"

[milestones.staging_e2e.platforms]
linux = "e2e-linux"
macos = "e2e-macos"

[[milestones.staging_e2e.required]]
test_id = "steering.nudge-followup"
platforms = ["linux", "macos"]
requirement = "CASE-15"
pr = 128
```

PR #128에서는 “실행 중 받은 지시가 같은 작업 폴더의 후속 턴에 전달된 뒤 케이스가 완료된다”를 인수 조건으로 적고, 이를 검사하는 테스트에 안정적인 ID인 `steering.nudge-followup`을 붙인다. 리뷰어는 이 단언이 요구사항을 검증하는지, 필요한 플랫폼이 선언됐는지 확인한다. PR 검사에서는 변경된 요구사항에 테스트 ID가 있고, 그 ID가 CI의 테스트 수집 목록에 있는지 검사한다. 수집 목록은 릴리즈 통과 증거로 쓰지 않는다. 신규 기능의 요구사항 자체를 누락한 경우는 PR 검토에서 잡아야 한다.

후보를 지정하면 NERV가 해당 커밋의 설정을 읽어 릴리즈 ID, 마일스톤 ID, 저장소, 전체 후보 SHA, 워크플로, 플랫폼별 CI 작업, 필수 조합과 출처 PR을 하나의 불변 스냅샷으로 저장한다. 위 설정의 필수 조합은 정확히 두 개다. 빈 목록, 미정의 플랫폼, 동일 조합의 상충 선언은 설정 오류로 표시하고 자동 통과를 막는다. 이후 PR 수정은 이미 만든 스냅샷을 바꾸지 않는다. 후보가 교체되면 새 스냅샷을 만들고 이전 결과는 이력에 보존한다.

## CI 결과 계약

`observe`는 기존 CI의 후보 태그 실행을 조회하거나 완료 이벤트를 수신하는 모드다. 같은 후보를 위해 NERV가 워크플로를 중복 시작하지 않는다. 커넥터가 실행 요청을 지원하는 프로젝트는 명시적으로 요청 모드를 선택할 수 있다. 플랫폼별 작업이 종료되면 어댑터가 테스트 러너의 실제 보고서를 다음 형식으로 정규화한다.

```json
{
  "version": 1,
  "repository": "example/console",
  "candidate_sha": "0123456789abcdef0123456789abcdef01234567",
  "workflow": ".github/workflows/release-e2e.yml",
  "run_id": "8042",
  "job_id": "e2e-linux",
  "platform": "linux",
  "attempt": 1,
  "job_status": "passed",
  "report_complete": true,
  "tests": [
    {"id": "steering.nudge-followup", "outcome": "passed"}
  ],
  "artifact": "runs/8042/attempts/1/e2e-linux/e2e-results.json"
}
```

커넥터는 인증된 CI 실행 메타데이터에서 저장소·워크플로·체크아웃 SHA·작업·시도를 확인하고 그 실행에 귀속된 아티팩트를 읽는다. 모든 값이 후보 스냅샷과 대응해야 증거로 채택한다. 플랫폼은 설정의 CI 작업 매핑으로 확인한다. 브랜치의 최신 성공, PR 임시 병합 SHA의 결과, 보고서 본문에만 적힌 SHA는 후보의 결과로 승격하지 않는다. 접근 권한과 증거 링크는 기존 릴리즈의 구역을 따른다.

## 판정과 화면

| 현재 후보의 플랫폼별 관측 | 플랫폼 상태 | 화면에 표시할 근거 |
|---|---|---|
| 실행이나 최종 보고서가 아직 도착하지 않음 | 대기 | 러너 배정 대기 또는 보고서 수집 대기 |
| 해당 작업이 시작됨 | 실행 중 | 실행 ID와 시도 번호 |
| 작업 성공, 최종 보고서 정상, 모든 필수 ID가 각각 통과 | 통과 | 테스트별 결과와 증거 링크 |
| 작업 실패·취소 또는 필수 테스트 실패 | 실패 | 실패한 작업 또는 테스트 ID |
| 최종 보고서에 필수 ID가 없음 | 실패 | 누락된 ID와 출처 PR |
| 필수 ID가 있으나 결과가 `skipped` | 실패 | 건너뛴 ID와 러너가 제공한 사유 |
| 수집 종료 후에도 보고서 없음·손상·불완전 또는 동일 ID 결과가 모순됨 | 실패 | 증거 오류와 해당 시도 |

작업 종료와 보고서 업로드 사이에는 수집 대기를 허용한다. 커넥터의 수집 재시도 기한이 끝나면 증거 오류로 확정한다. 분할 작업을 쓰는 CI는 설정된 모든 조각의 종료를 확인한 뒤 최종 보고서를 발행한다.

마일스톤 상태는 현재 스냅샷에서 다시 계산한다. 실패가 하나라도 있으면 `failed`, 필수 플랫폼 전체가 통과하면 `passed`, 하나라도 실행 중이거나 일부만 통과했으면 `running`, 모두 대기이면 `pending`이다. 예컨대 일부 통과인 칸반에는 **1/2 통과 · macOS 결과 대기**를 표시한다. 운영자가 승인한 면제는 기존 `waived`로 따로 기록하며 테스트 통과 수에는 넣지 않는다.

## Linux·macOS 인수 시나리오

아래 A는 JSON 예시의 전체 SHA, B는 이후 지정한 다른 커밋이다. 양쪽 플랫폼 모두 PR #128의 테스트가 필수다.

| 순서 | 수신 이벤트 또는 요청 | Linux | macOS | 현재 마일스톤 |
|---|---|---|---|---|
| 1 | 후보 A 지정 | 대기 | 대기 | 대기 · 0/2 |
| 2 | A의 Linux 보고서 수신 | 통과 | 대기 | 진행 중 · 1/2, macOS 결과 대기 |
| 3 | 다른 SHA의 macOS 성공 보고서 도착 | 통과 | 대기 | 진행 중 · 1/2 |
| 4 | A의 macOS 시도 1에서 필수 ID가 skipped | 통과 | 실패 | 실패 · 1/2, 건너뛴 ID 표시 |
| 5 | A의 macOS만 재실행, 시도 2 시작 | 통과 | 실행 중 | 진행 중 · 1/2 |
| 6 | A의 macOS 시도 2에서 필수 ID 통과 | 통과 | 통과 | 완료 · 2/2 |
| 7 | macOS 시도 1 결과가 뒤늦게 재전송됨 | 통과 | 통과 | 완료 · 2/2 |
| 8 | 후보 B 지정 | 대기 | 대기 | 대기 · 0/2 |

재실행 요청은 현재 스냅샷의 실패 플랫폼만 선택할 수 있다. 서버는 후보 SHA와 현재 시도를 다시 확인하고 해당 플랫폼의 다음 시도를 한 번만 예약한다. 같은 요청의 재전송은 같은 예약을 돌려준다. 커넥터는 플랫폼 입력을 받는 기존 워크플로나 실패한 CI 작업의 재실행 기능에 연결한다. 플랫폼 단위 실행을 지원하지 않는 프로젝트에는 해당 기능을 비활성화하고 사유를 표시한다. 결과는 플랫폼별로 예약된 실행 ID·시도와 연결하며, 새 시도가 시작된 뒤 도착한 과거 이벤트는 이력에만 남긴다.

## 기존 NERV와의 접점

프로젝트 단위의 저장소·커넥터·배포 전략·마일스톤 정책 바인딩과 설정 출처(`project_config` / `.nerv/release-milestones.toml` 폴백)는 선행 설계 문서 [자동 릴리즈를 위한 프로젝트 관리 설계](RELEASE_PROJECTS.md)에서 다룬다.

현재 CI 조회는 저장소·워크플로·후보 SHA가 일치하는 실행을 선택하고, 보고서를 설정한 플랫폼에서는 해당 실행의 아티팩트를 검증한다. 기존 수동 마일스톤은 프로젝트가 자동 검증을 설정할 때까지 종전대로 동작한다. [CI 조회](../internal/app/knowledge_ci.go)

자동 마일스톤은 증거와 판정 근거를 원장에 남긴다. 마일스톤 갱신 시 기존 낙관적 동시성 검사를 사용해 현재 후보·활성 시도·릴리즈 상태를 다시 확인하고, 변경이 있으면 최신 스냅샷에서 재계산한다. 배포 준비도에도 현재 후보의 판정만 사용한다. 자동 마일스톤의 수동 통과 입력은 차단하고, 기존 면제 승인 흐름은 유지한다. [마일스톤 갱신과 배포 승인](../internal/app/delivery.go)

## 콘솔에서 배포 대상에 테스트 연결하기

워크스페이스의 배포 대상을 편집해 마일스톤을 추가한다. 테스트 이름과 종류, 환경 이름, 워크플로, 환경별 작업 이름은 운영자가 정한다. 실행 명령, 입력 데이터, 대상 주소, 성능 기준은 연결한 CI 정의에서 관리한다. 서로 다른 환경에는 각각의 실행 결과를 식별할 수 있는 워크플로나 작업 이름을 연결한다.

릴리즈 계획 제안은 선택한 케이스·이슈, 기준 리비전, 후보 SHA, 배포 대상의 마일스톤을 계획 담당 에이전트에게 전달한다. 운영자는 초안의 단계를 편집하고 자동 검증 항목 ID를 연결할 수 있다. 연결이 없는 단계는 수동 검토 항목이다. 노드 콘솔의 설정에서 사용자별 워크스페이스 역할을 정할 수 있다.

- `observe`는 기존 CI가 실행한 결과를 가져온다. `dispatch`는 배포 대상의 브랜치가 후보 SHA를 가리키는지 확인한 뒤(브랜치가 이미 앞선 경우 불변 태그 `nerv-candidate-<sha[:12]>`를 생성해 정확한 선행 후보 커밋으로 고정) GitHub Actions 워크플로나 GitLab 파이프라인 실행을 요청한다. 실행 요청에는 쓰기가 허용된 커넥터가 필요하다.
- GitHub에서는 워크플로 파일을 지정한다. GitLab에서 파이프라인 생성 및 작업별 검증을 사용하려면 워크플로에 `pipeline`을 지정한다. 플랫폼 매핑의 키는 운영자가 정한 이름이고 값은 CI에 표시되는 정확한 작업 이름이다.
- 배포 직전에 현재 후보의 실행 결과를 다시 조회한다. 필수 작업 누락, 건너뜀, 취소 또는 실패는 자동 통과를 막는다. 테스트 코드 내부의 단언과 성능 임계값은 해당 CI 작업의 종료 결과로 반영해야 한다.
- 다른 실행기를 추가할 때는 `port.CIStatusProvider`, 작업별 증거를 제공하는 `port.CIJobProvider`, 실행 요청을 지원하는 `port.ReleaseWorkflowDispatcher` 계약을 사용한다. 테스트 종류에 따라 NERV 코드를 분기할 필요가 없다.

### 테스트 보고서 연결

배포 대상에서 플랫폼 이름과 CI 작업 이름을 연결한 뒤 보고서 경로와 필수 테스트 ID를 입력한다. 저장소 정책 파일에서는 위 `report`, `platforms`, `required` 예시를 사용할 수 있다. CI는 위 JSON 형식으로 각 작업의 결과를 기록한다. 필수 ID를 생략하면 보고서에 있는 모든 테스트가 통과해야 한다.

- GitHub Actions는 `<플랫폼>-<GITHUB_RUN_ATTEMPT>` 이름의 아티팩트 안에 설정한 경로로 JSON을 업로드한다. 예를 들어 `linux-2` 안에 `e2e-results.json`을 넣는다. JSON의 `run_id`는 문자열로 쓴 `GITHUB_RUN_ID`, `attempt`는 숫자로 쓴 `GITHUB_RUN_ATTEMPT`다.
- GitLab은 플랫폼에 매핑된 작업의 `artifacts.paths`에 JSON을 넣는다. `workflow`는 설정한 파이프라인 이름, `run_id`는 문자열로 쓴 `CI_PIPELINE_ID`, `attempt`는 재시도마다 달라지는 숫자 `CI_JOB_ID`다.
- 보고서가 없거나 잘못됐으면 해당 플랫폼에 이유를 표시하고 배포를 막는다. 콘솔을 갱신하거나 배포를 다시 요청하면 현재 실행의 증거를 다시 읽는다. 셀프호스팅 CI에서는 아티팩트를 설정한 API 호스트로 제공한다.

### 산출물 허브 자동 수집 (`publish_artifact` 및 첨부 파일)

- **CI 산출물 Pull 수집**: 마일스톤에 `publish_artifact`(`artifact_name`, `artifact_path`, `artifact_uri`, `title`)를 설정하면 CI 통과 시 NERV가 커넥터의 `FetchReleaseArtifact`로 결과 파일(예: 릴리즈 노트 `release-notes.md`)을 가져와 산출물 허브(`/hub`)에 멱등 게시한다.
- **수동 업로드 첨부 연동**: 검증 관문 상세 모달에서 파일을 첨부 업로드하면 해당 파일도 산출물 허브(`/hub`, `releases/<release_id>/<milestone_id>/<file>`)에 함께 등록되어 마크다운/Mermaid 뷰어로 바로 열람할 수 있다.
- **스테이지 지정**: 다중 스테이지 릴리즈에서는 릴리즈 제안 및 관문 상세 모달에서 각 마일스톤의 대상 `stage_id`를 지정하거나 변경할 수 있다.

테스트를 통과한 후 실제 환경에 반영하려면 배포 대상에서 `sync`를 선택하고 쓰기가 허용된 Argo CD 앱을 연결한다. 운영 환경의 배포 요청을 보내는 순간 해당 승인이 소비된다. 실패 후 재시도하려면 새 승인 카드를 상정한다. [배포 대상 및 롤백 운영 절차](RELEASE_PROJECTS.md)

워크스페이스에서 배포 대상을 선택하면 콘솔은 그 대상에 설정된 저장소와 로컬 브랜치에서 후보 커밋을 제안한다. 다른 브랜치가 체크아웃되어 있어도 대상 브랜치를 사용한다. 해당 브랜치가 로컬에 없으면 후보 SHA를 직접 입력할 수 있다.

롤백 정책이 `last_deployed_tag`이면 같은 워크스페이스/배포 대상/저장소에서 가장 최근에 배포를 완료한 릴리즈의 버전을 기준으로 사용한다. 자동 배포에서는 이전에 배포한 정확한 커밋을 우선 사용한다. 첫 배포이거나 롤백 정책이 `manual`이면 사용할 태그나 커밋을 입력한다. CLI에서도 배포 대상을 지정하면 동일한 정책을 적용한다.

운영 배포를 마치고 후처리만 남은 경우, 회고 단계에서도 다음 릴리즈의 롤백 기본값을 확인할 수 있다. 전체 상태가 `testing` 또는 `ready_for_deploy`이면 현재 후보와 일치하는 완료 단계 및 승인된 운영 배포 영수증을 확인하고, 미완료 단계마다 `post_release` 환경이 명시된 관문이 있는지 검사한다. 이때 비교 시각은 운영 영수증의 배포 시각이다. 계획 재설정으로 운영 단계가 무효화되면 과거 영수증만으로는 선택하지 않는다. 현재 계획을 다시 저장할 때 자기 자신을 롤백 기본값으로 사용하지 않는다. 이 조회는 배포 완료 처리나 Git 태그 생성을 수행하지 않는다.

### 워크플로 입력 변수, 체크리스트, 파일 첨부, 부분 재검증

- **CI 파라미터 (`workflow_inputs`)**: `dispatch` 모드의 CI 검증 관문에 `workflow_inputs`를 지정하면 릴리즈 트리거 시 `{version}`, `{release_id}`, `{stage_id}`, `{candidate_sha}`, `{branch}`, `{last_deployed_tag}` 등 18종 내장 변수가 자동 치환되어 GitHub Actions / GitLab CI 입력으로 전달된다.
- **검증 카드 협업 기능 (수동/자동 공통)**: 각 검증 관문 카드는 라벨(`labels`), 마감일(`due_date`), 담당자(`owner_seat`), 인터랙티브 체크리스트(`checklist`), 댓글(`comments`), 외부 링크 및 인증 파일 첨부(`POST /api/releases/{releaseID}/milestones/{milestoneID}/attachments`, `GET .../attachments/{fileID}`)를 지원한다. 수동 관문에서 첫 체크리스트 항목을 체크하면 상태가 `pending`에서 `running`으로 자동 전환된다.
- **부분 재검증 및 워크플로 단위 재실행**: 배포 스크립트나 워크플로 수정처럼 선행 스테이지와 무관한 변경은 전체 릴리즈 계획을 초기화하지 않고 `POST /api/releases/{releaseID}/tests` (`stage_id`, `workflow`, `force`)로 개별 워크플로만 재실행하거나, 릴리즈 편집 시 `reset_from_stage`를 지정해 선택한 스테이지부터만 재검증할 수 있다.

### 에이전트 자동 검증 (`agent_auto`) 체크 마일스톤 (`CASE-204`, `CASE-206`)

- **실행 흐름**: `mode = "agent_auto"` 마일스톤은 스테이지가 활성화(`testing` 진입 또는 선행 스테이지 통과)될 때 `StartReleaseTestsWithOptions`가 담당 시트(`owner_seat`, 미지정 시 포함 케이스 주 작성 시트와 다른 교차 검증 시트 우선 선택)로 읽기 전용 검증 전용 케이스(`case.verification_target`, 마일스톤 `verification_case_id`)를 멱등 생성·연결해 실행한다.
- **MCP 체크리스트 갱신**: 검증 에이전트는 읽기 전용(`Consult`) 환경에서 릴리즈 버전·후보 SHA·포함 케이스·체크리스트 항목을 점검한 뒤 `nerv_release_update_milestone`에 `checklist: [{"id": "<item_id>", "checked": true|false}]`, `comment`/`report`, 최종 `status`(`passed`/`failed`)를 기록한다. 마일스톤이 `passed`로 전이되면 연결된 검증 케이스는 자동 아카이브되며(`failed` 시 원인 분석용으로 활성 유지), 검증 케이스는 `included_cases` 혼입(`ErrVerificationCaseNotReleasable`), 쓰기 워크트리/자동 PR, 스코프 외 마일스톤 수정(`ErrVerificationMilestoneScopeDenied`)이 시스템 차원에서 차단된다.
- **콘솔 양방향 연동**: `/releases/stages` 편집 화면에서 `agent_auto` 모드와 체크리스트 템플릿을 설정하고, `/releases` 마일스톤 카드·상세 모달의 `검증 케이스` 링크(`.ms-verify-case-link`)와 `/work/cases` 검증 케이스의 `릴리즈 검증` 배지·`/releases` 바로가기 배너(`.case-verify-banner`)로 실시간 실행 로그와 릴리즈 보드를 한 번에 오간다. `/releases/new` 포함 케이스 선택기에서는 검증 전용 케이스가 자동 제외된다.

### 배포 영수증이 있는데 선행 스테이지가 차단되는 경우

전체 계획을 다시 저장하면 후보 SHA가 같아도 현재 단계별 배포 상태와 배포 SHA가 초기화된다. 배포 영수증은 이전 실행 이력으로 남는다. 이벤트를 재생할 때는 마지막 릴리즈 스냅샷을 적용하므로 이전 영수증으로 완료 상태를 복원하지 않는다.

1. 릴리즈에서 후보와 포함 케이스를 확인하고, 차단 메시지에 표시된 선행 스테이지의 테스트와 배포를 현재 계획으로 진행한다.
2. 선행 스테이지가 `released`로 기록되고 현재 후보와 일치하는지 확인한다. CI 통과만으로는 배포가 완료되지 않는다.
3. 후속 `agent_auto` 마일스톤에 새로 연결된 검증 케이스를 확인한다. 자동 실행되지 않았다면 릴리즈에서 해당 마일스톤을 다시 실행한다. 초기화된 검증 케이스의 보고서는 새 계획에 저장할 수 없다.

후보와 선행 단계에 영향이 없는 변경은 계획 변경 시 `reset_from_stage`로 재검증 시작 단계를 지정할 수 있다. 이미 초기화된 선행 단계는 이 옵션으로 복구할 수 없다.

## 릴리즈 태그 충돌 대응

관리자가 [태그 게시 정책](RELEASE_TAG_POLICY.md)에 지정한 작업의 실행을 요청하면 전송 기록을 만들기 전에 고정된 입력 매핑과 접두부에 해당하는 원격 태그를 커밋까지 역참조한다. 일반 실행과 강제 재실행 모두 동일하다. 미사용 버전으로 확인되거나 태그가 현재 후보와 일치할 때만 실행을 요청한다. 조회 실패나 권한 부족은 태그 부재로 간주하지 않는다. 조회 직후 다른 실행이 태그를 생성할 수 있으므로 워크플로 자체의 충돌 검사도 유지한다.

충돌 시 아래 회고 조회로 후보와 `remote.commit_sha`, 릴리즈 노트의 비교 범위, 실제 배포 영수증을 대조한다. 수신함에서 직접 확인을 선택해도 마일스톤은 통과하지 않는다. 이미 게시된 버전의 태그와 영수증을 보존하고 변경분은 미사용 버전으로 별도 계획해 다시 검증한다. 버전이 같으면 수정 PR을 병합해 후보만 바꿔도 충돌이 계속된다.

## 회고에서 다음 운영 Rollback 기준 확인

보안구역의 릴리즈 상세에서 **태그와 다음 운영 Rollback 기준 조회**를 누르거나 `nerv_release_overview`에 `{"release_id":"REL-example","retrospective":true}`를 전달한다. 웹 조회는 `GET /api/releases?zone=secure&retrospective=REL-example`을 사용한다. 계획 생성, 변경, 배포 또는 태그 갱신 없이 요청 시점의 결과만 반환한다.

- `planned_rollback_ref`는 기존 계획의 값이다. `next_production[]`은 해당 릴리즈의 운영 단계별 다음 계획 기본값이다. 같은 저장소·구역·워크스페이스에서 실제 계획과 같은 선택 함수를 사용한다. `rollback_basis`에서 영수증과 후보, 배포 시각, 선택 이유를 확인한다. 이전 형식의 단일 대상 이력에는 영수증이 없을 수 있다. 로컬 태그가 없거나 다른 커밋이면 후보 SHA를 사용한다. 원격 결과는 기본값에 영향을 주지 않는다.
- `local_checked_at`은 로컬 Git 조회 완료 시각, `checked_at`은 전체 조회 완료 시각이며 둘 다 UTC다. `remote.object_sha`는 GitHub Git ref가 가리킨 객체, `commit_sha`는 주석 태그를 최대 8단계 역참조한 커밋이다. 경량 태그는 두 값이 같다. `mismatch`는 회고 후보와의 불일치다.
- 기존 구역·워크스페이스·외부 접속 정책이 허용하는 GitHub 커넥터를 사용한다. GitHub 저장소 권한은 Contents 읽기만 필요하다. `permission_denied`는 인증 또는 권한 문제, `missing`은 참조 목록 조회로 확인한 부재, `missing_or_hidden`은 404로 부재와 비공개를 구별할 수 없는 경우다. 커넥터가 없거나 여러 개로 모호하면 조회하지 않는다.
- `remote.notes_compare_base`와 `notes_head`는 GitHub Release 본문의 `release-range:v1` 표시에서 비교 기준과 전체 후보 SHA를 읽는다. 표시가 없는 과거 노트의 비교 범위 표에서는 SHA 접두부만 확인한다. 표시가 중복되거나 잘못된 경우 미확인으로 남긴다.

### 자체 배포 재시작 후 멈춘 동료 검증 복구

1. 릴리즈의 현재 후보 전체 SHA, 스테이지, 검증 마일스톤과 원래 검증 케이스를 대조한다. 같은 스테이지의 자체 배포가 재시작 점검을 마치고 현재 후보로 통과해야 검증을 시작하거나 재개한다. 같은 스테이지에 안정화 검증이 지정돼 있으면 `post-release-retro`는 해당 검증이 현재 후보로 통과할 때까지 기다린다.
2. 기존 정체 건도 수정 버전 기동 시점과 이후 매분 복구 대상이다. 부모와 자식 케이스에서 담당 세션·위임 ID·결과·보류를 확인한다. 화면의 활성 실행 0건은 종료 증거가 아니다. 다른 노드가 소유하거나 원격 응답 대기 중이면 원격 담당자에게 실행 상태를 확인한다. 조회 오류는 서버의 `verification recovery` 또는 `release test recovery` 로그에서 확인하고 원장과 실행 기록의 읽기 가능 여부를 복구한 뒤 다음 주기를 확인한다.
3. 중단이 확인된 로컬 읽기 전용 verify 위임은 원래 ID와 세션에서 이어진다. 반환 결과는 재실행 없이 전달하며, 제출 근거만 남은 경우 완료 미확인으로 전달한다. 담당자가 근거와 미완료 체크리스트를 검토하고 기존 절차로 결과를 제출해야 한다. 전달 확인 전 재시작하면 같은 위임 ID가 다시 제시될 수 있으므로 이전 세션 기록과 중복 합산하지 않는다.
4. 후보 불일치, 구현 작업, 문서 발행 기록 또는 완료 출력 후 회신 누락으로 자동 재개가 불가능하면 소유자가 없는 로컬 위임은 `uncertain`, 회신 없는 실행 중 자식은 `at_risk`로 남는다. 서버 로그에서 `verification recovery`와 위임 ID로 사유를 확인한다. 결정 수신함의 **기존 검증 세션 재개**는 부모 세션에서 기존 이슈·문서 버전·PR과 회신을 대조할 때 선택한다. 같은 키로 불확실한 위임을 반복할 수 없다. **운영자 인수**는 자동 실행을 보류한다. 두 선택 모두 검증 판정을 대신하지 않는다.
5. 그 밖에 결정 수신함에 **검증 재개 확인**이 생기면 사유와 원래 케이스에서 자식 실행 종료, 외부 변경 여부, 후보 및 권한을 대조한다. 안전이 확인된 경우에만 **기존 검증 재개**를 선택한다. 후보가 바뀌었다면 현재 계획에서 새 후보를 검증한다. 실행 여부가 불확실하면 보류하고 먼저 담당자와 확인한다. 원장·실행 파일을 직접 고치거나 관문을 면제하지 않는다.

## 플러그인 자체 UI 가이드 계약 (`ui.guide` v1) Release QA 체크리스트

플러그인 UI 가이드 계약(`CASE-NERV-1441`)이 포함된 후보를 검증할 때 Release QA는 아래 항목을 독립 확인합니다.

- [ ] **미설치·가이드 미제공 기준선**: 외부 플러그인 미설치 또는 `ui.guide` 미선언 상태에서 기존 코어 `nerv_system_guide` / `nerv_ui_guide` 및 타 플러그인이 정상 동작하며 `plugin_guides`에 미승인 항목이 노출되지 않는다.
- [ ] **설치·승인 후 동적 발견 및 KO/EN 실행**: 서명된 `guide.json`이 포함된 플러그인을 설치·승인하면 `nerv_system_guide`에서 해당 워크스페이스·버전의 액션과 튜토리얼이 동적으로 발견되고, `nerv_ui_guide`로 한국어·영어 다단계 안내 및 비민감 필드 채우기가 실행된다.
- [ ] **명령별·필드별 실패 구분 및 안전 경계**: 대상 누락(`missing`), 사용자 편집 필드 덮어쓰기 방지(`dirty`), 민감 필드 차단(`forbidden`), 시간 초과(`timeout`), 잘못된 인스턴스/버전(`mismatch`) 및 지연 응답이 절대 `success`로 처리되지 않으며 자동 저장·제출이 수행되지 않는다.
- [ ] **버전 교체·롤백·해제·워크스페이스 격리**: 동일 호스트에서 `1.0.0 ↔ 2.0.0` 교체·롤백 시 활성 버전의 가이드만 노출되고, 비활성화·제거·권한 회수 시 등록·구독·진행 중 안내와 이전 버전 접근이 즉시 정리되며, 워크스페이스 A와 B 간 발견·실행이 완전히 격리된다.
- [ ] **테스트 분리 및 독립 테스트 호스트**: 플러그인 자체 테스트(`sdk/example/ui.test.cjs` + `sdk/plugin/test-host.cjs`, `plugin-ui-guide-browser.cjs`)와 호스트 계약 테스트(`internal/app/plugin_guide_test.go`, `clients/web/ui/test/plugin-ui-guide-host.test.cjs`)가 분리 실행·통과한다.

## 선행 검증 대기와 재판정

현재 후보에 연결된 일반 `agent_auto` 검증에서 자체 확인을 끝내고 다른 마일스톤만 기다릴 때는 기존 검증 케이스에서 다음처럼 기록한다. 실제 릴리즈와 마일스톤 ID를 사용하고 체크리스트와 실행 근거를 보존한다.

```json
{"release_id":"REL-EXAMPLE","milestone_id":"post-release-retro","status":"blocked","prerequisite_ids":["post-prod-soak"]}
```

- 필요한 선행 ID를 모두 지정한다. 같은 릴리즈에서 각 항목이 현 후보로 통과해야 한다. 면제와 과거 후보의 통과는 인정하지 않는다. 마지막 통과 시점과 서버 시작·주기 대조 시 기존 세션에서 읽기 전용 재판정을 시도한다.
- 재판정 중에도 최종 결과를 제출할 때까지 관문은 차단된다. 선행 실행과 후보를 대조하고 `evidence_name`과 `evidence_value`로 실행 근거를 첨부해 명시적으로 판정한다. 완료한 점검은 반복하지 않는다.
- 권한, 승인, 원본 증빙 등 다른 조건도 필요하면 `block_reason`과 `needed_evidence`를 함께 기록한다. 미확인 체크 항목이나 별도 보류가 있으면 자동 재판정하지 않는다. 이전 자유 서술 보류는 자동 변환하지 않는다. 담당자가 남은 조건을 확인하고 기존 케이스에서 증빙을 보완한다. 후보나 검증 범위가 바뀌면 새 범위에서 다시 검증한다.
- 마일스톤의 잔여 건수는 제출 당시 기록이다. 케이스에서는 같은 담당자의 확인 기록과 유일하게 일치하는 보고용 항목을 정산한다. 실행기 증명이 필요하거나 별도 담당자에게 배정된 항목은 미완료 상태로 두고 케이스 판정 기록에서 필요한 근거를 확인한다.
