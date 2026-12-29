# 태그 게시 작업과 릴리즈 노트

관리자는 새 계획을 생성하기 전에 게시 스테이지의 `release_policy`에 저장소와 게시 작업 하나를 등록한다. 다음 예시는 스테이지 `stable`의 일부다. 다른 정책 및 마일스톤은 유지한다.

```json
{
  "release_policy": {
    "repo": "org/catalog",
    "tag": {
      "stage_id": "stable",
      "milestone_id": "publish",
      "workflow": "ship.yaml",
      "version_input": "release",
      "sha_input": "revision",
      "prefix": "rel-"
    }
  },
  "milestones": [{
    "milestone_id": "publish",
    "title": "Publish",
    "mode": "ci_auto",
    "trigger": "dispatch",
    "workflow": "ship.yaml",
    "workflow_inputs": {"release": "{version}", "revision": "{candidate_sha}"}
  }]
}
```

- 게시 워크플로가 입력 버전과 동일한 태그를 사용한다면 `prefix`를 생략한다. 위 예시에서 버전 `2`와 `rel-2`는 모두 태그 `rel-2`로 확인한다. 실제 작업에도 같은 명명 규칙과 태그 충돌 방지 검사를 둔다.
- NERV의 기존 작업을 이전할 때는 `sayaya1090/nerv` 저장소에 `nerv-post-prod`, `release-tag-announce`, `release-tag.yml`, `version`, `sha`, 접두부 `v`를 등록한다. 두 입력은 각각 `{version}`과 `{candidate_sha}`로 설정한다. 다른 입력은 기존 작업 정의를 따른다.
- 새 계획의 정책에 `tag`가 없으면 해당 프로젝트에 태그 게시 선검사가 적용되지 않는다. 태그를 게시하는 프로젝트는 반드시 정책을 먼저 등록한다. 저장된 정책 스냅샷이 없는 과거 계획에는 기존 GitHub 파일명과 입력 규칙을 유지한다.
- 등록된 게시 작업의 입력 불일치, 대상 저장소 불일치, 중복 게시 작업, 원격 조회 불확실성 또는 다른 커밋에 대한 태그가 확인되면 실행을 중단한다. 일반 실행과 강제 재시도 모두 전송 기록 생성 전에 검사한다. 충돌 시 기존 태그와 영수증을 보존하고 새 버전으로 다시 계획한다.

## 릴리즈 노트

노트 생성기는 언어에 관계없이 아래 형식의 한 줄을 본문에 넣는다. `base`는 비교 기준 태그 또는 커밋이며 최초 이력에는 `initial`을 쓴다. `head`는 40자리 또는 64자리 전체 후보 커밋이다.

```text
<!-- release-range:v1 base=prod/1.0 head=0123456789abcdef0123456789abcdef01234567 -->
```

회고 조회는 원격 태그의 역참조 커밋과 노트의 후보를 별도로 표시한다. 메타데이터의 후보가 정확히 일치하면 `notes_status=match`다. 중복·형식 오류·알 수 없는 버전은 `unverified`다. 메타데이터가 없는 기존 한국어 표의 후보는 `head_prefix_match`로 구분한다. 노트 일치만으로 태그 충돌이나 배포 증빙 부족을 해소할 수 없다.
