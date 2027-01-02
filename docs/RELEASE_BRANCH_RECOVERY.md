# 전용 릴리즈 브랜치와 기존 PR 이관

전용 브랜치가 있는 릴리즈에서는 케이스의 대상 릴리즈와 활성 계획의 포함 케이스를 함께 조회한다. 사후 편입도 다음 실행부터 적용된다. 서로 다른 활성 계획에 중복 편입한 경우 담당자가 계획을 정리한 뒤 재시도한다. 이 과정에서 기존 PR의 base와 과거 이벤트는 자동 변경하지 않는다. 전용 브랜치를 쓰지 않는 계획은 생성 시 release_branch에 `none`을 지정한다. 빈 값은 자동 생성 모드다.

## 프로젝트별 브랜치 설정

관리자는 프로젝트의 기존 `release_policy`에 `"release_branch_prefix": "rc/"`를 추가할 수 있다. 이 설정을 적용하면 `rc/1.2`를 지정할 수 있고 버전 `1.2`의 자동 생성 결과도 `rc/1.2`다. 생략하면 기존 `release/`를 사용한다. 여러 스테이지에서 서로 다른 접두어를 지정하면 계획을 생성할 수 없다. Actions 역병합을 사용하는 경우 원격 `NERV_BACK_MERGE_POLICY`의 `branch_prefix`도 확인한다.

접두어는 슬래시로 끝나야 하며 `refs/`와 케이스 작업용 `nerv/`는 예약되어 있다. 기준 브랜치와 같은 이름은 사용할 수 없다. 직접 배포는 `direct`를 지정하고 역병합을 비활성화한다. 이때 전용 브랜치를 만들지 않는다.

계획에 저장한 정책은 프로젝트 설정이 바뀌어도 유지된다. 과거 사용자 지정 브랜치는 프로젝트 역병합 기록과 저장소·브랜치·기준 브랜치가 일치할 때만 그대로 사용한다. 같은 접두어의 다른 브랜치까지 자동 승인하지 않는다.

## 배포 전 확인

1. 릴리즈 상세의 차단 사유에서 `branch_mismatch`와 전파 필요 항목을 확인한다. 자동 병합과 충돌 재시도를 보류한다. 각 PR의 저장소, base, head, HEAD SHA, 병합 SHA와 기존 승인·CI 결과를 기록한다.
2. 예를 들어 v0.10.97이라면 최신 원격 추적 참조를 가진 별도 검토용 복제본에서 아래 조회를 실행한다. PR 번호와 브랜치를 실제 값으로 바꾼다.

```sh
git merge-base origin/main origin/release/v0.10.97
git log --left-right --oneline origin/release/v0.10.97...origin/main
git log --oneline origin/main..origin/nerv/case-349
git log --oneline origin/release/v0.10.97..origin/nerv/case-349
git diff --stat origin/release/v0.10.97...origin/nerv/case-349
```

3. 열린 PR의 두 커밋 범위와 파일 목록이 의도한 변경만 포함하는 경우에 한해 리뷰 후 base를 전환한다. 다른 변경이 섞이면 전용 브랜치에서 별도 작업 브랜치를 만들고 검토한 변경만 순서대로 이식해 대체 PR을 만든다. 원래 PR과 이관 근거를 기록한다. 기존 PR이 게이트에 남으면 기존 케이스를 대체 케이스로 교체하고 포함 목록과 고정 PR을 함께 재검토한다. 공유 브랜치를 강제로 재작성하지 않는다.
4. 이미 main에 병합된 건은 `git merge-base --is-ancestor <병합SHA> origin/release/v0.10.97`의 종료 코드 0으로 포함을 확인한다. 미포함이면 원 병합 커밋까지의 범위를 검토한 뒤 전용 브랜치 대상 전파 PR로 병합한다. 원 SHA를 유지하려면 merge commit 방식이 필요하다. squash나 cherry-pick으로 SHA가 달라지면 기존 PR의 포함 증거가 되지 않는다. 필요한 변경만 이식한 경우 3단계의 대체 케이스 절차를 사용한다.
5. 전용 브랜치의 HEAD를 다시 조회하고 모든 포함 PR의 병합 SHA가 후보의 조상인지 확인한다. 변경된 HEAD를 재고정하고 후보별 CI·검증·배포 승인을 다시 진행한다. 검증한 후보가 바뀌거나 조회가 실패하면 배포를 중단한다. 배포 완료 후 전용 브랜치에서 기본 브랜치로 진행하는 백머지는 별도 절차다.

## 복구

잘못 이관한 PR은 병합 전에 닫고 기록해 둔 포함 목록과 고정 정보를 복원한다. 병합 후에는 전용 브랜치에 되돌리기 PR을 제출하고 새 후보를 재검증한다. 배포가 이미 시작된 경우 기존 릴리즈 롤백 절차로 마지막 검증된 버전을 복구한다.

## 프로젝트별 역병합 정책

릴리즈의 대표 프로젝트(`project_id` 또는 첫 번째 배포 대상)에 다음 값을 저장한다. 새 프로젝트 계획은 명시적인 방식과 PR 사용 정책이 모두 필요하다. 여러 단계가 있는 릴리즈에서는 대표 프로젝트의 정책을 한 번만 적용한다. 기준 브랜치는 해당 프로젝트에 등록한다. 상위 단계에서 상속하는 경우 동일 저장소의 기준 브랜치가 하나로 확인돼야 한다.

| 역병합 방식 | 프로젝트 PR 사용 | 배포 완료 시 동작 |
| --- | --- | --- |
| 사용 안 함 (`disabled`) | 허용 또는 금지 | 모든 단계가 끝나면 종료한다. 역병합 점검, PR, 케이스, Actions 요청이 없다. |
| 케이스 기반 (`case`) | 허용 (`allowed`) | 지정한 기준 브랜치 대상으로 케이스와 PR을 연결한다. 커넥터에 PR 생성과 병합 권한이 필요하다. |
| GitHub Actions (`actions`) | 허용 (`allowed`) | 전용 환경에서 PR 준비와 병합을 수행한다. 대기 중에는 커넥터가 CI와 리뷰를 조회한다. |

`pr_usage = "forbidden"`은 두 PR 기반 방식 및 고정 PR과 충돌한다. PR을 사용하지 않는 프로젝트에는 `disabled`를 지정한다. 커넥터의 `auto_pr`는 케이스 PR 자동 생성, 케이스별 `auto_merge_on_verify`는 검증 후 병합, 계획의 `auto_merge_prs`는 등록 시 포함 PR 병합을 제어한다. 세 값으로 역병합을 추론하지 않는다. 수동 PR과 자동 역병합을 조합할 때는 승인된 릴리즈 브랜치를 미리 준비한다.

### 비공개 저장소에서 NERV 자체 CI 사용

프로젝트 관리자가 `back_merge_verification`을 생략하거나 `github`로 설정하면 기존 GitHub 보호 규칙이 필요하다. 기준 브랜치가 보호되지 않은 비공개 저장소에서만 `nerv_ci`를 명시할 수 있다. 조회 실패나 권한 부족 시 자동으로 전환하지 않는다. 환경 시크릿을 사용할 수 없는 GitHub Free 비공개 저장소에서는 다음처럼 케이스 방식을 선택한다.

```toml
pr_usage = "allowed"
back_merge_mode = "case"
back_merge_verification = "nerv_ci"
back_merge_method = "merge"
back_merge_ci = "ci.yml"
back_merge_check = "pr-gate"
```

- 실행 워크플로 필드(`back_merge_workflow`)는 비운다. secure 커넥터에 해당 저장소의 PR·콘텐츠 읽기와 쓰기, Actions 조회 권한이 필요하다. 저장소에서 merge commit 및 Actions 실행을 허용한다. PR 이벤트를 발생시킬 수 있는 자격 증명을 사용한다.
- 기준 브랜치의 활성 CI 파일에 `pull_request` 트리거와 고유한 정적 작업 이름(생략 시 작업 ID)이 있어야 한다. 사전 점검은 일반 블록 형식을 지원한다. 동적 이름이나 매트릭스, 재사용 워크플로를 직접 필수 작업으로 지정하지 말고 결과를 확인하는 고정 작업을 둔다.
- Actions 방식은 실행 워크플로 파일명과 아래 환경·시크릿·실행자 설정도 필요하다. 기준 브랜치에 이 검증 방식을 지원하는 스크립트를 설치하고 저장소 변수 `NERV_BACK_MERGE_POLICY`에 `"verification":"nerv_ci"`를 추가한다. 환경이나 토큰 이름 목록을 조회할 수 없으면 권한을 확인하거나 프로젝트에서 케이스 방식을 선택하고 새 계획을 만든다.
- 두 방식 모두 같은 PR의 최신 head와 base, 기준과 동일한 CI 파일, 최신 PR 실행 및 해당 시도의 필수 작업 성공을 확인한다. CI 파일 자체가 다르면 먼저 별도 검토를 거쳐 기준 브랜치와 일치시킨다. 기준 브랜치가 전진하면 PR을 최신화하고 새 CI 결과를 확인한다. 조회 실패, 결과 누락, 충돌 시 병합하지 않는다.
- **통제 범위**는 NERV의 자동 역병합이다. 외부 직접 push·강제 push·수동 병합은 차단할 수 없다. GitHub 병합 API는 head SHA만 조건으로 받으므로 최종 조회와 병합 사이의 base 변경을 원자적으로 차단할 수 없다. 기준 브랜치 쓰기 권한을 제한하고 병행 변경을 피한다.

### GitHub 브랜치 보호 설정 예시

`example/widget`에 연결된 프로젝트의 TOML 항목에 아래 값을 넣고 계획의 릴리즈 브랜치를 `ship/v2`로 지정한다. 케이스 방식도 후보 이력을 보존하는 `merge`만 지원한다. 워크플로 두 개와 검사 이름은 Actions 방식에서 사용한다.

```toml
default_branch = "develop"
pr_usage = "allowed"
back_merge_mode = "actions"
back_merge_method = "merge"
back_merge_workflow = "sync.yml"
back_merge_ci = "verify.yml"
back_merge_check = "quality-check"
```

관리자는 보호된 기준 브랜치에 역병합 워크플로와 스크립트를 설치하고 CI 워크플로의 PR 검사 이름을 브랜치 보호 규칙에 등록한다. 실행 워크플로는 GitHub 기본 브랜치에도 등록돼 있어야 한다. 저장소 Actions 변수 `NERV_BACK_MERGE_POLICY`에는 다음 JSON을 등록한다. 환경 배포 허용 브랜치 역시 `develop`으로 제한한다. 환경 변수로 저장소 정책을 재정의하지 않는다.

```json
{"repo":"example/widget","base":"develop","branch_prefix":"ship/","workflow":"sync.yml","ci_workflow":"verify.yml","required_check":"quality-check","merge_method":"merge"}
```

계획 등록 전에 저장소·커넥터·브랜치·보호 규칙과 방식별 설정을 점검한다. Actions에는 워크플로 및 변수 조회, PR 읽기, 환경 Secret 이름 목록 조회, 실행 요청 권한이 필요하다. 환경 Secret 값은 조회하지 않는다. 목록에 항목이 없으면 등록하고, 확인 불가이면 접근 권한과 응답 누락 또는 페이지 제한을 확인한다. 필수 검사가 브랜치 API에 표시되지 않는 규칙 구성도 확인 불가로 차단한다. 읽기 검사만으로 실제 쓰기 권한이나 PAT 유효성을 증명할 수 없다. 실행 실패 시 기존 관문의 원인을 해결하고 같은 방식으로 재시도한다.

계획 상세와 MCP 릴리즈 조회의 `back_merge_policy`에서 선택값과 판정 근거(`reason`)를 확인한다. 변경된 프로젝트 설정은 다음 계획부터 적용한다. 기존 원장의 케이스, PR, 실행 이력은 변환하지 않는다. 구형 요청에 `target`이 없으면 아래 NERV 정책과 일치할 때만 허용한다. 새 워크플로를 반영하기 전에 저장소 변수를 먼저 준비한다. 다른 저장소에서 사후 검증기를 사용할 때도 승인된 JSON을 `NERV_BACK_MERGE_POLICY` 환경 변수로 제공한다.

### 기존 NERV 구성의 이전 예시

```json
{"repo":"sayaya1090/nerv","base":"main","branch_prefix":"release/","workflow":"back-merge.yml","ci_workflow":"ci.yml","required_check":"pr-gate","merge_method":"merge"}
```

## 운영 후 역병합 관문

`sayaya1090/nerv`의 전용 `release/*` → `main` 릴리즈는 마지막 단계 배포 영수증을 기록하고 `back_merging`으로 전환한다. `back_merge_milestone`은 검증 일정이 끝난 뒤의 독립 관문이다. 운영 배포는 유지되며 대상 PR의 병합과 main의 후보·병합 커밋 포함 여부를 확인한 다음에만 `released`가 된다. 이미 후보가 main에 포함된 경우에는 별도 PR 없이 포함 여부를 다시 확인한다. 현재 진행 중인 실행은 롤백 시 GitHub에서도 중단 여부를 확인한다.

### 최초 적용 전 설정

- 신뢰된 기본 브랜치 main에 `.github/workflows/back-merge.yml`, `scripts/back-merge.cjs`, `scripts/back-merge.test.cjs`가 먼저 있어야 한다. 최초 도입 시 세 파일을 보호 규칙에 따라 별도 검토한 PR로 main에 먼저 반영하고, 릴리즈 브랜치에도 최신 main을 반영한 뒤 후보를 검증한다. 새 관문이 이미 생성된 경우 워크플로가 없으면 unavailable로 남는다. main에 워크플로와 권한을 준비한 뒤 같은 관문의 재조회를 기다린다. 이전 실행기로 자동 전환하지 않는다. 이전 원장에 `back_merge_case_id`만 있는 릴리즈는 원래 실행기와 동일한 케이스·PR로 마무리한다. 진행 중인 #1058 등에 새 워크플로를 직접 실행하거나 원장을 바꾸지 않는다. 새 관문이 있는 릴리즈에서는 기존 병합 경로를 호출해도 병합하지 않는다.
- NERV 보안구역의 해당 워크스페이스 GitHub 커넥터에 Actions 실행·조회, PR·저장소 읽기 및 기존 외부 전송 정책이 필요하다. 저장소 Actions 변수 `NERV_DISPATCH_ACTOR`에는 커넥터 전용 GitHub 로그인 한 개 또는 쉼표로 구분한 목록을 등록한다. 예시는 `release-bot,backup-bot[bot]`이다. 대소문자와 항목 양끝 공백은 무시한다. 빈 항목과 와일드카드는 허용하지 않는다. GitHub 실행자 정보만으로는 전용 계정으로 직접 보낸 요청과 커넥터가 보낸 요청을 구분할 수 없다. 자격 증명을 공유하지 않고 사람 계정은 목록에서 제외한다. 별도의 조직·환경 변수로 같은 이름을 재정의하지 않는다.
- 커넥터에서 GitHub GraphQL `viewer.login`과 저장소 Actions Variables 목록을 읽을 수 있어야 한다. 목록은 판정에만 사용한다. 변수 값은 원장에 남기지 않는다. Variables 읽기 권한을 사전에 확인한다. 커넥터에 병합 권한을 추가하지 않는다. 먼저 기본 브랜치에 `authorize` 작업과 새 입력 `dispatch_actor`, `requested_at`을 포함한 워크플로 및 스크립트를 함께 적용한다. 전환 중 기존 대기 요청은 먼저 종료한다. 새 서버는 원장에 저장된 요청 시각(Unix 초)을 보낸다. 15분이 지나거나 시계가 60초 넘게 앞선 요청은 거부한다. 환경 승인 대기가 길어져도 쓰기 전 다시 확인한다.
- GitHub 환경 `back-merge`의 배포 허용 브랜치를 main으로 제한한다. 환경 전용 `BACK_MERGE_TOKEN`은 이 저장소에만 적용하는 별도 fine-grained PAT를 사용한다. Contents 및 Pull requests 쓰기, Actions와 Checks 읽기가 필요하다. 워크플로 파일을 포함하는 병합은 GitHub의 Workflows 권한 정책도 확인한다. 관리자·보호 규칙 우회 권한을 부여하지 않는다. 기본 GITHUB_TOKEN으로 PR을 만들면 후속 PR 이벤트가 억제되므로 대체하지 않는다.
- main 보호 규칙에서 GitHub Actions의 `pr-gate`, 최신 base 반영 및 필요한 독립 QA 리뷰를 필수로 유지한다. GitHub Merge API는 head SHA만 조건부로 받을 수 있으므로 base 경합 방지를 위해 최신화 규칙이 필요하다. merge commit을 허용해야 한다. 권한 있는 작업은 main의 실행 SHA에서 스크립트만 체크아웃한다. CI에는 쓰기 권한을 추가하지 않으며 태그는 release-tag.yml이 담당한다.
- 기존 서명 웹훅에 workflow_run, pull_request_review, pull_request를 연결한다. 워크플로 완료·리뷰·새 커밋·PR 병합 완료(`closed` 및 `merged=true`)는 재조회 신호로만 사용한다. CI 실행과 이벤트에 포함된 PR의 head SHA가 서로 일치하면 저장된 SHA가 이전 값이어도 같은 PR을 다시 조회한다. 인증된 이벤트의 저장소와 PR 또는 실행 ID가 맞아야 한다. 러너는 대기하지 않는다. NERV는 15초마다 재조회 시각이 지난 실행을 확인한다. PR 준비 후에는 GitHub 커넥터로 PR과 후보 포함 관계, 최신 CI 실행 및 작업, GraphQL 리뷰와 보호 상태를 읽는다. 일반 대기와 실행 중에는 15초, 30초, 최대 60초로 조회 간격을 늘린다. 실행 실패·요청 미발견의 자동 재시도는 5분, 예외 케이스 재확인은 15분을 유지한다. 이벤트가 오면 다시 조회한다. CI 및 리뷰 대기 중에는 Actions를 요청하지 않는다. 장기 대기(30분)는 화면에 경고한다. 실행 응답이 유실되면 원장의 intent와 시도 번호로 main 실행을 다시 찾는다. 완료 결과를 원장에 기록한 후에는 Actions 이력이 만료돼도 PR과 main을 직접 재조회한다.

### 진단 및 독립 확인

실행 응답이 끊기면 NERV는 같은 intent와 시도 번호를 가진 실행을 목록의 다음 페이지까지 검색한다. 실행 ID가 없고 목록 조회가 끝까지 성공해도 해당 실행이 없을 때만 반복 실패 후 다시 요청한다. 이미 실행 ID가 있으면 API 장애 중에도 그 ID를 유지한다. 이때는 실행 링크에서 작업 상태와 커넥터의 조회 권한을 확인한다. GitHub의 기존 실행 재실행은 같은 계정이어도 차단한다. 새 실행은 GitHub `run_attempt=1`이어야 하며 NERV 시도 번호는 별도로 증가한다. 이전 작업의 결과는 새 실행의 근거로 사용하지 않는다.

### 실행자 정책과 관리자 재시도

- `actor_missing`은 저장소 변수 누락 또는 빈 값, `actor_invalid`는 잘못된 목록, `actor_mismatch`는 로그인 불일치다. `actor_unknown`은 신원·변수 조회 또는 사전 검사 결과를 확인하지 못한 상태다. 권한 오류나 불완전한 조회 결과로 변수를 새로 만들지 않는다.
- `actor_denied`는 GitHub 직접 재실행 등 허용되지 않은 요청이며 `actor_expired`는 요청 만료다. `sync_skipped`는 실행 조건 미충족이며 계정 불일치로 단정하지 않는다. `run_failed`는 실행 실패로 작업 로그에서 원인을 확인한다. 예를 들어 `back-merge environment token required`는 실행자 오류를 입증하지 않는다. 선행 실패로 report가 건너뛰어졌으면 그 사실을 사유에 덧붙인다. sync 성공 후 report만 누락된 경우는 `report_skipped`로 중단한다.
- 웹훅이 늦으면 보안 구역 관리자(워크스페이스에서는 해당 관리자)가 릴리즈 상세 역병합 패널에서 **지금 상태 확인**을 누른다. `POST /api/releases/{releaseID}/back-merge/observe`에 아래 재시도와 같은 세 필드를 보낸다. 새 워크플로를 실행하지 않고 GitHub를 재조회한다. `observe_after`는 다음 수동 확인 가능 시각(Unix 초)이다. 8초 내 반복 요청은 HTTP 429의 `Retry-After` 초만큼 기다린다. HTTP 409이면 최신 릴리즈 상태와 예외 케이스 보류 여부를 확인한다.
- 실행 실패·요청 미발견·실행자 차단·스킵 상태에서 실행이 끝났다면 **역병합 재시도**로 새 시도를 요청할 수 있다. 실행자 정책 오류 및 스킵은 자동 재요청과 웹훅 재요청을 중지한다. 설정을 확인한 뒤 보안 구역 관리자(워크스페이스 사용 시 해당 워크스페이스 관리자)가 인증된 세션에서 같은 범위의 `GET /api/releases`로 최신 `release.back_merge_milestone`을 조회한다. `POST /api/releases/{releaseID}/back-merge/retry`에 그 관문의 `intent`, `candidate_sha`, `attempt` 세 필드를 그대로 보낸다. 최초 사전 검사에서 차단됐으면 시도 번호는 0이다. 본문에 계정이나 토큰을 넣지 않는다. 이전 요청 또는 실행 중인 관문은 409로 거절한다.
- 응답의 상태와 새 시도 번호, 실행 ID를 확인한다. HTTP 200만으로 실행이나 병합을 확정하지 않는다. 새 시도 전에 기존 PR과 필수 검사·리뷰를 다시 읽는다. `back_merge_runs`에서 각 시도의 인증된 커넥터(`dispatch_actor`), GitHub 실행자(`actor`, `triggering_actor`), NERV 관리자 식별자(`retry_by`)를 구분한다. 재시도 요청이 CI 또는 리뷰를 기다리는 동안에는 관문의 `pending_retry_by`에 관리자를 기록하고 새 실행 예약 시 `retry_by`로 옮긴다. 자동 실행에는 관리자 식별자가 없다.

### 실행 결과 확인

1. 릴리즈 상세의 운영 배포 후 역병합 영역에서 PR, 실행, 작업 및 CI 링크를 확인한다. Actions 성공은 한 차례 실행이 끝났다는 뜻이다. 실행 이력에서 PR 준비 및 병합 요청의 시각과 결과를 확인한다. 시도 번호는 실패 횟수를 의미하지 않는다. 실행 실패는 5분 후 재시도하며, 생성 응답이 유실되면 기존 PR 본문의 릴리즈·후보·intent 표식을 대조한다. NERV가 검사와 승인 충족을 확인하면 PR 번호와 head/base SHA를 원장에 예약하고 병합 작업에서 조건을 다시 검증한다. 정상 흐름은 PR 준비 1회와 병합 1회로 끝난다. 완료 여부는 main 반영을 검증한 관문 상태로 판단한다.
2. 최초 적용 시 QA는 자동 생성된 PR의 Checks에서 `ci.yml`의 pull_request 실행이 실제 발생했고 현재 PR 번호와 head·base SHA에 연결된 최신 실행의 pr-gate가 같은 실행 ID·시도 번호·head SHA로 성공했는지 대조한다. main만 바뀌어 기존 CI의 base가 다르면 behind로 표시한다. 같은 PR에 main을 반영하고 새 검사를 기다린다. 이전 SHA, 일반 PR, 다른 워크플로의 성공은 근거로 쓸 수 없다. 실행이 없으면 `ci_missing`, 진행 중이면 `ci_running`, 실패면 `ci_failed`, 판정할 자료가 없으면 `ci_unknown`이다. unstable만으로 실패를 단정하지 않는다. 승인 부족은 `approval`, 그 밖의 보호 조건은 `protected`로 남는다.
3. 검사 실패는 같은 PR에서 수정·재실행하고 승인 대기는 독립 리뷰어가 검토한다. 충돌·후보 유실·연결 오류·닫힌 PR 또는 4회 연속 자동 복구 실패 시 기존 예외 케이스를 재사용한다. 충돌 수정은 해당 저장소 및 워크스페이스에 쓰기 가능한 좌석만 실행한다. 담당자가 없으면 쓰기 권한을 갖춘 좌석을 확보한다. 해소 커밋을 같은 브랜치에 반영하고 QA가 새 SHA를 확인한다. 예외 시에도 15분 후 재조회한다.
4. 외부 변경 없이 검증하려면 `node --test scripts/back-merge.test.cjs`, `actionlint .github/workflows/back-merge.yml` 및 `go test ./internal/app ./internal/adapter/connector -run BackMerge`를 사용한다. 로컬 모의 응답으로는 실제 토큰 권한, GitHub 이벤트 전달 및 보호 규칙 적용을 입증할 수 없다.

### 최초 자동 생성 PR의 실환경 증거 대조

Release QA는 첫 백머지에서 PR을 만든 실행 ID와 병합한 실행 ID를 각각 보관한다. 자동 생성 직후 대기 작업이 종료됐는지, 재시도 시 동일 PR을 유지했는지 실행 이력에서 확인한다. 병합 후 신뢰된 검증본에서 다음 명령을 실행한다. `GITHUB_TOKEN`은 Contents·Actions·Pull requests 읽기 전용으로 환경에 주입한다. 병합용 자격증명은 사용하지 않는다.

```sh
node scripts/verify-back-merge.cjs "$RELEASE_ID" "$CANDIDATE_SHA" "$RELEASE_BRANCH" \
  "$PR_NUMBER" "$CREATE_RUN_ID" "$MERGE_RUN_ID" "$QA_LOGIN"
```

검증기는 GitHub에 GET만 요청한다. 릴리즈 표식, 생성·병합 실행의 작업 시각, 최신 시도의 PR CI와 pr-gate, 지정한 독립 리뷰어의 해당 head 승인, 병합 커밋의 두 부모, 배포 후보와 main의 이력을 대조한다. 결과 JSON의 실행·작업·승인 ID와 SHA, UTC 시각을 같은 릴리즈의 증거로 남긴다. 실제 브랜치 보호 설정과 디스패치 계정은 별도로 대조한다. 실행 이력이 만료됐거나 리뷰가 100개 이상이거나 완료 후 재실행되어 증거가 바뀌면 미확인으로 두고 원본 기록을 대조한다. 검증기는 마일스톤을 변경하지 않는다. 모의 회귀 검사는 `node --test scripts/*back-merge.test.cjs`로 실행한다.

## 완료 케이스의 통합 복구 PR 연결

일반 완료는 자동 PR을 시도하고 미통합 체크포인트를 검사한다. 저지 보류 뒤 수신함에서 `complete_without_changes`를 선택하면 자동 PR 단계를 거치지 않고 완료될 수 있다. 두 경로 모두 릴리즈 PR 보고서의 `scope_blockers`에서 완료 경로, 대상 브랜치, 남은 체크포인트와 자동 PR 기록을 확인한다. 기록이 없으면 과거 실행 여부는 미확인이다. secure 케이스 상세의 `pending_checkpoints`와 자동 PR 출력을 함께 확인한다.

기존 PR과 원격 브랜치를 먼저 조회한다. 미병합이면 기존 브랜치에서 누락 변경을 복구하고 필수 검사와 승인을 진행한다. 같은 릴리즈에 포함된 복구 케이스의 자동 PR이 병합된 뒤 secure 관리자 권한으로 아래 요청을 보낸다. 원본은 실제 적용 순서로 나열한다. CASE-407의 예시다.

```http
POST /api/releases/REL-2026.12.28-v0.10.103/recover-checkpoints
Content-Type: application/json

{
  "recovery_case_id": "CASE-407",
  "source_case_ids": ["CASE-NERV-1054", "CASE-NERV-1059", "CASE-NERV-1060"],
  "pr_number": 1089,
  "merge_sha": "bef557935fac67ff309d84d3b71a04582328140b"
}
```

- 현재 계획 또는 동일 릴리즈의 과거 계획에 포함된 원본마다 미통합 `case_solve` 범위 하나가 필요하다. 보호 경로는 해당 원본과 복구 케이스 양쪽의 승인을 검사한다.
- 저장소에 원본, PR head, 병합, 후보와 대상 브랜치 끝 커밋 객체가 필요하다. 원본별 패치를 임시 인덱스에 재적용해 PR 및 병합 트리 전체를 대조한다. 추가 변경, 충돌, 일부 누락, 복구 파일의 후속 변경으로 검증이 실패하면 해당 범위와 후보를 재검토한다. 포함 범위를 삭제하거나 면제하지 않는다.
- 이 요청은 PR을 생성하거나 병합하지 않는다. 저장 도중 중단되면 같은 본문으로 재시도한다. 원본별 `pull_requests[].checkpoint_recovery`와 릴리즈 PR 보고서 및 readiness의 `checkpoint_recoveries`에서 원본 범위, PR 번호와 병합 SHA를 대조한다. 원본 연결이 빠지면 차단 사유가 남는다.

### 같은 케이스의 후속 PR과 중복 체크포인트 정정

기존 병합 PR 하나가 연결된 완료 케이스에만 사용한다. secure 관리자가 먼저 아래와 같이 미리보기를 요청한다. `source_case_ids`는 생략한다. `checkpoint_heads`에는 `case_solve`를 먼저 쓰고 남은 피어 체크포인트를 원장 순서대로 모두 적는다.

```http
POST /api/releases/REL-2026.12.30-v0.10.108/recover-checkpoints
Content-Type: application/json

{
  "recovery_case_id": "CASE-454",
  "pr_number": 1328,
  "merge_sha": "85284a046e409659b8e9111cad404501771a89a9",
  "follow_up": {
    "previous_pr_number": 1325,
    "checkpoint_heads": [
      "a1ef922676fea455682dc2bb5d51ecc038402857",
      "345af0836611f8d954309f80ab6b0f16c89a93ae"
    ],
    "dry_run": true
  }
}
```

- 기존 PR과 후속 PR이 같은 저장소·릴리즈 브랜치에 병합됐고 후속 브랜치가 기존 케이스 브랜치 이름과 하이픈으로 시작해야 한다. 후속 PR의 병합 SHA, 현재 후보와 원격 브랜치 끝이 모두 일치해야 한다.
- 모든 체크포인트의 유일한 부모는 기존 PR의 병합 커밋이어야 한다. 후속 PR의 head는 주 체크포인트이며, 병합 커밋의 부모는 기존 병합 커밋과 주 체크포인트 순이어야 한다. 모든 변경 트리와 보호 경로 승인을 검증한다. 누락·불일치 시 적용을 중단한다.
- 미리보기 응답의 `checkpoint_recovery.sources`와 원본을 대조한 후 승인된 관리자가 `dry_run`만 `false`로 바꿔 다시 요청한다. 기존 PR 이력을 보존하고 후속 PR 연결과 체크포인트 정리를 한 번의 조건부 기록으로 처리한다. 동일한 요청을 반복해도 기록을 중복 생성하지 않는다.
- 케이스의 두 PR, 빈 `pending_checkpoints`, 릴리즈의 후보·포함 목록 유지, 해당 차단 해소 및 나머지 검증 상태를 재조회한다. 이 절차는 배포하거나 검증을 면제하지 않는다.

## 부모 PR 번호가 없는 과거 피어 편집

secure 관리자는 원장에 남아 있는 원본 체크포인트와 현재 후보를 먼저 대조한다.
`POST /api/cases/{caseID}/peer-transfer`는 수신함에 승인 요청만 기록한다.
기존 PR을 만들거나 변경하지 않고 원본 편집과 실패 이력도 유지한다.

| 요청 필드 | 근거 |
| --- | --- |
| `peer_id`, `base_sha`, `edit_sha` | 원본 피어 요청과 체크포인트의 기준 및 편집 커밋 |
| `release_id`, `candidate_sha`, `pr_number` | 현재 릴리즈의 고정 후보, 대상 케이스에 연결된 병합 PR |
| `source_issue`, `target_issue`, `target_case` | 분리 전후 이슈의 원장 ID와 인수 케이스 ID |
| `split_decision_id`, `target_scope` | 승인된 분리 결정 ID와 인수 범위 전체를 기술한 문장 |
| `mode`, `replacement_paths` | 아래 구분과 원본 경로에서 인수 경로로의 대응 객체 |

- `identical`은 검증 완료된 별도 케이스의 PR이 원본 변경 전체를 그대로 도입한 경우다. 경로 대응은 생략한다.
- `replacement`는 별도 케이스가 대체 구현한 경우다. 모든 원본 변경 경로를 PR이 도입해 후보에 유지된 서로 다른 파일에 대응시킨다.
- `same_parent`는 경로가 변경된 동일 부모의 PR에만 사용한다. 이슈 ID 둘은 같아야 하며 대상은 원래 부모다. 분리 결정 ID는 생략한다. 원본 편집이 PR 헤드와 병합 커밋 모두의 조상이어야 하고 대체 구현과 같은 전체 경로 대응이 필요하다.

수신함에서 원본 요청과 인수 범위, 경로, PR과 후보를 열람하고 일회용 증빙으로 명시적으로 승인한다.
원래 요청 담당자가 기존 세션에서 부모를 재개하면 격리된 현재 후보에서 독립 검증이 수행된다.
검증 실패, 부분 이관, 후보 이동 또는 검증 중 원장 변경 시 완료를 중단한다.
새 후보에서는 증빙을 다시 대조하고 승인받는다. 승인 자체로 검증이나 릴리즈 보관을 대신할 수 없다.
