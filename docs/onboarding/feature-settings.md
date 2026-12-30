# 기능 설정 저장 v1 · #1261

## 콘솔 계약

1. 기존 워크스페이스의 `GET /api/capabilities?zone=secure&workspace_id=team&mode=workspace`에서 현재 revision을 읽는다. viewer 이상은 조회할 수 있다. 개인 권한을 추가로 요구하는 기능은 승인과 관리자 자격이 모두 있어야 보인다.
2. 관리자는 [미리보기](dependency-resolution.md) 후 동일한 변경안을 `PUT /api/capabilities?zone=secure&workspace_id=team`에 보낸다. Origin과 현재 멤버십을 검사한다. 초기 설치와 온보딩 v1에는 이 요청을 섞지 않는다.

```json
{
  "contract_version": 1,
  "expected_revision": "GET에서 받은 revision",
  "changes": {
    "stages": {
      "enabled": true,
      "providers": {"repository.git": "repo:a"},
      "options": {"ci_gate":"disabled"}
    }
  }
}
```

3. valid와 applied가 모두 true일 때만 저장이 완료됐다. 응답에는 새로운 revision과 기능별 settings_revision, current_providers, options가 포함될 수 있다. 의존성 오류는 200과 applied=false를 반환한다. 400은 본문 오류, 401·403은 인증·권한 오류, 409 revision_conflict는 변경 충돌, 409 migration_required는 버전 불일치, 503은 저장소 오류다. 충돌 시 다시 읽고 사용자 선택을 재확인한다.
4. 커밋 후 WebSocket의 `capability.updated`는 일치하는 secure 워크스페이스 구독에만 전달한다. 알림은 갱신 힌트이며 누락될 수 있다. 저장 응답과 재조회가 기준이다. 다른 사용자의 revision을 자신의 쓰기 요청에 복사하지 않는다.

## 격리와 보존

- 호스트가 로컬 노드 ID(독립 설치는 local), 구역, 워크스페이스를 결정한다. #1245의 범위 키 원칙을 따라 기능 ID와 제공자 조합별 옵션을 분리한다. 기능 버전과 설정 수정 번호를 보관하고 제공자 조합마다 별도 수정 번호를 증가시킨다. 제공자 변경 시 옵션을 생략하면 해당 조합에서 마지막으로 저장한 값을 복구한다. 새 조합은 빈 설정으로 시작한다.
- #1258 등록은 권한을 부여하지 않는다. 호스트의 SetFeatureApproval은 같은 노드·secure 워크스페이스·등록 세대의 선언에 대해 workspace.read와 case.read만 승인할 수 있다. HTTP에서 권한을 받지 않는다. 승인 철회, 비활성화, 등록 해제·재등록, 재기동 후에는 재승인이 필요하다. 승인과 세션은 설정 파일에 저장하지 않는다. 이미 저장된 선택은 재승인 후 다시 조회할 수 있다.
- 설정은 허용된 열거형과 범위 내 제공자 ID만 받는다. 비밀, 명령, SQL, 경로, 내부 포트를 전달할 필드는 없다. 오류와 알림에 원문 요청을 싣지 않는다. 기존 프로젝트와 저장소 설정은 그대로 두고 명시적으로 끈 stages 또는 repo의 워크스페이스 스테이지 변경과 신규 배포를 차단한다.
- JSONL 어댑터의 노드 상태 디렉터리에 범위별 독립 JSON 스냅샷을 둔다. 전역 원장과 SQLite에 복제하지 않는다. 한 스냅샷 안에서 변경 대상만 교체한다. 파일 잠금 안에서 세대를 다시 비교하고 같은 디렉터리의 0600 임시 파일을 동기화한 후 원자적으로 교체한다. Unix 외 환경에서 쓰기가 비정상 종료되어 배타 잠금 파일이 남으면 소유 프로세스 종료를 확인하기 전까지 저장을 차단한다.
- 스키마 손상 시 파일을 덮어쓰지 않는다. 기능 버전이 다르면 해당 항목을 blocked로 표시하고 그 항목이 포함된 변경안 전체를 거부한다. 일치하는 이전 선언을 복구하면 보존된 설정이 다시 보인다. v1에서는 자동 변환을 지원하지 않는다. 등록되지 않은 기능의 레코드는 다른 기능 저장 시 보존한다.
