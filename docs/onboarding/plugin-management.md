# 서명된 외부 패키지 관리 API v1 · #1314

[개발 SDK](plugin-sdk.md)가 생성한 서버와 화면은 [실행기](plugin-runtime.md)의 로컬 신뢰 목록에서 읽는다. 관리 요청은 등록한 ID와 작업명만 선택할 수 있다. 외부 URL이나 파일 경로, 공개 키를 HTTP로 받지 않는다.

## 배포본 준비

- 한 ID에 여러 버전을 제공하려면 신뢰 목록에 버전별 항목을 추가한다. 이전 버전과 새 버전의 디렉터리는 분리한다. **사용 중인 버전과 복원 대상 버전의 신뢰 항목을 유지한다.** 항목 삭제는 신뢰 철회로 처리하며 해당 버전 실행 권한을 취소한다.
- 출처와 설치 위치가 일치해야 한다. 같은 ID·버전의 중복 등록을 거부한다. 숫자 세 부분으로 비교해 가장 높은 버전을 설치·업데이트 대상으로 선택한다. 일반 업데이트로 버전을 내릴 수 없다.
- 계약 1, SDK 1.0.0, WASI와 허용한 확장·권한만 지원한다. 임의 의존성이나 별도 호스트 버전 범위를 선언하면 엄격한 매니페스트 검사에서 거부한다. 출처, 원본 매니페스트 서명, 배포본 해시, 서버·화면의 ID와 버전, 모듈 진입점을 등록 전에 검사한다. 관리 시 검증된 메모리 사본의 서명과 구성 파일 해시를 다시 대조한다.

## 조회와 확정

노드 관리자는 `GET /api/package-management?zone=secure`를 사용한다. 공간 관리자는 같은 경로에 `workspace_id`를 추가하고 동일한 공간으로 인증한다. open 접근은 거부한다. 노드의 allow와 설치가 완료돼도 공간별 enable이 필요하다. deny는 모든 공간의 실행 승인을 회수한다.

1. 조회 결과의 revision과 packages[].actions를 사용한다. version은 제공되는 최신 버전, installed_version은 실제 설치 버전이다. 설치된 항목의 requested_permissions는 enable로 승인할 권한이다. 업데이트 대상 권한은 미리보기에서 확인한다.
2. 같은 URL에 다음 JSON을 POST한다. install, update, rollback, remove는 모두 미리보기 확인값이 필요하다.

```json
{"id":"ext-audit","action":"update","expected_revision":"<revision>","preview":true}
```

3. target_version, source, signature_status, artifact_sha256, requested_permissions, permission_diff.added/removed, impact와 migration_required를 검토한다. valid가 참이고 blocked가 거짓일 때만 preview를 false로 바꾸고 받은 confirmation을 추가한다. 확인값은 5분간 유효하며 인증 주체, 범위, 작업, 등록 상태, 대상 해시, 권한, 영향과 데이터 상태에 묶인다. 저장 성공 시 revision이 바뀌어 재사용할 수 없다.
4. 새 버전은 합성 입력으로 격리 read 검사를 통과해야 한다. 업데이트·롤백은 실행 승인을 회수한다. 활성화하려면 변경된 목록을 확인하고 새 revision으로 enable한다. 이전 버전으로 돌아가도 기존 승인을 복구하지 않는다.

## 데이터와 오류 처리

동일한 데이터 스키마의 업데이트는 새 위치로 데이터를 복사한 뒤 정책 저장 한 번으로 버전과 데이터 위치를 전환한다. 실패하면 기존 데이터와 설정을 유지한다. 게시되지 않은 복사본은 자동 삭제하지 않는다. 검증된 스키마 변환기가 없는 변경은 migration_required로 차단한다.

rollback은 직전 버전 하나만 지원한다. restores_snapshot이 참이면 **업데이트 이후 기록은 복원된 버전에서 보이지 않는다.** 이전 버전의 신뢰 해시와 스냅샷의 범위·세대·내용을 대조한다. 불일치하면 복원하지 않는다. 제거는 데이터를 보존하고 복원 대상과 승인을 지운다. 재설치 후 새 승인이 필요하다.

- 401/403은 인증·권한·범위를 확인한다. 409는 상태 변경, 영향 재확인 또는 이관 차단이므로 다시 조회한다.
- 등록 단계에서 거부된 배포본은 선택 목록에 들어가지 않는다. 관리 단계에서 서명이나 무결성 재검증에 실패하면 422를 반환한다. 격리 기동 또는 복원 검사 실패는 503과 activation_failed 또는 rollback_failed를 반환한다.
- 정책에 패키지별 최근 128건의 성공 이력을 보존한다. 시각, 인증 주체 식별값, 공간, 작업, 전후 버전, 결과를 기록한다. 사용자 계정은 해시 식별값을 쓰고 공통 관리자 인증은 secure-manager로 기록한다. 준비 단계 실패는 서버 로그로 남긴다. 본문, 토큰, 확인값과 플러그인 데이터는 감사 대상에서 제외한다.

검증은 `go test -race -count=1 ./internal/adapter/web ./cmd/nerv-web -run '^TestExternal'`로 실행한다. Playwright와 Chromium이 있으면 NERV_PLUGIN_BROWSER=1로 관리 화면과 격리 화면도 검사한다.
