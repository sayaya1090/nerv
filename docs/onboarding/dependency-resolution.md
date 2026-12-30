# 기능 의존성과 변경 영향 판정 · #1259

[Capability v1](capability-v1.md)의 선언과 범위별 자원을 분리한다. 호스트가 승인한 범위에서만 자원과 권한을 공급한다. Core의 `capability.Resolve`는 입력을 복사해 명시한 변경만 덮어쓴다. App의 `ResolveCapabilities`는 공통 해석기로 위임하고 [등록된 기능 정책](feature-policy.md)이 기능별 옵션과 전이 조건을 검사한다. Git 등록 기능을 켜는 것만으로 저장소 접근이 생기지 않는다.

## 읽기 전용 미리보기

기존 secure 워크스페이스 관리자는 `POST /api/capabilities/preview?zone=secure&workspace_id=team`을 호출한다. 설치 시에는 기존 설치 토큰 또는 노드 관리자 인증으로 `POST /api/setup/capabilities/preview?mode=initial`을 사용한다. 워크스페이스 추가와 클러스터 합류는 GET과 동일한 mode를 사용한다. POST의 Origin 검사와 JSON 본문 제한(64 KiB)을 유지한다.

```json
{
  "contract_version": 1,
  "changes": {
    "stages": {
      "enabled": true,
      "options": {"ci_gate": "enabled"},
      "providers": {"repository.git": "repo:a"}
    }
  }
}
```

- 항목마다 enabled를 명시한다. options와 providers는 생략하면 저장된 값을 유지하고, 전달하면 해당 맵을 교체한다. 기존 프로젝트의 대상은 별도 설정으로 유지한다. 권한·자원 목록은 요청에서 받지 않는다.
- GET의 revision을 expected_revision으로 보내면 변경된 범위·카탈로그·자원·선택에 대해 409 revision_conflict로 거부한다. 재조회 후 변경안을 다시 검토한다. 미리보기 자체는 잠금을 획득해 두지 않는다.
- 정상 판정 응답은 HTTP 200이며 applied는 항상 false다. valid가 false이면 적용할 수 없다. affected는 변경 및 영향 대상 ID의 정렬 목록이다. features의 desired_state는 요청 또는 기존 선택, effective_state는 판정 결과다. 미판정은 unknown이다.
- 예를 들어 CI 연결이 없다면 diagnostics에 `{"feature_id":"stages","field":"ci_gate","capability":"ci.checks","code":"missing_capability","severity":"error","path":["stages","ci.checks"],"message":"Configure a compatible provider.","action_path":"/settings"}`가 포함된다. 기존 연결을 구성하거나 해당 조건을 명시적으로 끈 뒤 다시 확인한다.
- 기존 워크스페이스에서는 등록된 저장소와 워크스페이스 소속의 교집합만 사용한다. CI 자원은 같은 구역·워크스페이스의 CIStatus 연결로 한정한다. 이는 설정상 가용성 판정이다. 원격 인증·상태 검사는 기존 readiness 절차가 담당한다. 설치용 미리보기에는 신규 자원이 없다. 신규 저장소를 포함한 전체 계획은 기존 #1202 v1 dry_run에서 검사한다. v1 요청에는 확장 필드를 넣지 않는다.

## 판정과 재검증

|조건|처리|
|---|---|
|필수 또는 일치하는 조건부 요구|정확한 버전 또는 ^ 범위를 검사한다. 누락은 missing_capability, 범위 밖은 incompatible_version이다.|
|선택 요구 부족|warning을 표시하고 기본 동작을 유지한다.|
|기능 누락·비활성·권한 회수|unregistered, disabled, missing_permission으로 거부한다. 권한 필터가 숨긴 선언은 미등록과 구분해 노출하지 않는다.|
|호환 후보 1개·여러 개|하나면 판정에만 사용한다. 여러 개면 기존 유효 선택을 유지하거나 provider_required와 candidates를 반환한다. 사라진 선택은 invalid_provider로 거부한다.|
|기존 프로젝트 여러 개|새 기본 제공자를 지정해도 각 프로젝트의 기존 대상 저장소를 모두 검사한다. 저장소를 명시적으로 끄면 기존 의존 스테이지가 blocked가 된다. 자동 해제하지 않는다.|
|충돌·순환|conflict 또는 cycle을 반환한다. 필수 의존 경로를 따라 영향을 전파한다. 순환 경로에는 시작 ID를 끝에 다시 포함한다.|

stages의 기본값은 stage_kind=software다. [범용 단계](generic-stages.md)는 별도 계약으로 명시한다. pr_automation=enabled는 source_host.pull_request와 pull_request.manage, ci_gate=enabled는 ci.checks를 추가로 요구한다. 예시 PR 제공자는 내장 등록 대상이 아니므로 별도 제공자가 없으면 자동화가 차단된다.

온보딩 v1은 settingsMu 안에서 준비 검사 후 설치 토큰 또는 관리자 권한, 대상 저장소와 등록소, 설정 파일 변경 여부를 저장 직전에 다시 확인한다. 파일 비교는 외부 프로세스와의 원자적 잠금을 보장하지 않는다. 프로젝트 수정은 cfgMu 안에서 검증하고 신규 배포는 실행 전 대상과 워크스페이스 접근을 재확인한다. 기존 실행 관측은 유지한다.

일반 설정 적용용 `ApplyCapabilities`는 인증된 범위에 묶인 CapabilityStore.Update 트랜잭션 안에서 필수 revision과 최신 권한·자원으로 재판정한다. 오류나 취소 시 전체 변경을 폐기하고 성공 시에만 전체 선택과 새 revision을 함께 게시해야 한다. 메모리 저장소로 동시 변경 및 권한 회수를 검사한다. 영속 저장 어댑터와 저장 API, 변경 알림은 [기능 설정 저장 v1](feature-settings.md)을 따른다.
