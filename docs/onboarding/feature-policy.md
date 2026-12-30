# 내장 기능 정책 등록 · #1287

[Capability v1](capability-v1.md)의 서버 선언에 신뢰된 정책을 결합한다. 호스트가 [내장 목록](../../internal/adapter/features/builtin.go)을 조립한다. 패키지 선언에서도 같은 Descriptor를 사용한다. Policy와 ResourceOnly는 JSON에 포함되지 않으며 #1202 요청 필드도 바뀌지 않는다.

## 책임 경계

- [Core](../../internal/core/capability/policy.go)는 저장된 선택과 변경안을 합친 복사본을 정책에 전달한 뒤 권한, 버전, 제공자 수, 충돌과 순환을 검사한다. 기능 ID로 분기하지 않는다. 정책은 상태를 보관하거나 I/O를 수행하지 않는다.
- [App](../../internal/app/feature_inventory.go)은 워크스페이스에 허용된 자원 정보만 수집한다. [ResourcePolicy](../../internal/port/feature_policy.go)가 해당 기능의 현재 선택, 자원별 능력과 고정 대상을 반환한다. 자원 ID는 기능 ID와 콜론으로 시작한다. 다른 기능의 자원은 덮어쓸 수 없다.
- repository는 실제 연결된 저장소만 제공한다. connector는 현재 연결의 CI 조회 및 PR 호스팅 가능 여부를 반영한다. stages는 명시된 범용 단계, 소프트웨어 기본값, 기존 프로젝트 연결, PR·역병합·CI 관문을 담당한다. 개별 구현 사이의 직접 import는 TestHexagonalLayering에서 차단한다.
- 등록소를 사용하는 호스트는 StagePolicy 구현이 정확히 하나일 때만 단계 실행을 허용한다. 등록소를 명시적으로 해제하면 빈 등록소로 처리한다. 기존 등록소 미사용 호스트의 원장 전용 경로는 유지한다. 워크스페이스 또는 프로젝트를 구성한 CLI 배포는 로컬 노드의 내장 정책을 사용한다.

## 판정 순서

1. 서버는 인증·승인으로 걸러진 선언에서만 자원을 조립한다. 미리보기와 저장 모두 같은 옵션 검증과 Resolve를 거친다.
2. 저장할 때 설정 잠금, 서비스 구성 읽기 잠금, 등록소 읽기 잠금 순으로 획득한다. 현재 제공자와 설정 세대로 revision을 다시 계산해 변경된 요청은 409로 거부한다. 저장소의 세대 비교가 실패하면 일부만 저장하지 않는다.
3. 실행 직전 등록소와 설정을 새로 읽고 현재 대상에 맞는 연결로 다시 판정한다. 저장된 선택은 기존 릴리즈의 고정 관문을 약화할 수 없다. 조회용 공개 선언만 복원한 경우 실행 정책이 없으므로 거부한다.
4. [릴리즈 증빙 계약](../../internal/core/releasecontract/publication.go)은 직렬화와 과거 원장 재생에 필요한 기본값을 보존한다. 명시적인 빈 스냅샷에는 과거 게시 대상을 적용하지 않는다. 실제 실행의 관문은 [단계 정책](../../internal/adapter/features/stages/gates.go)에서 판정한다.

[모의 기능 등록 예제](../../internal/adapter/web/feature_policy_test.go)는 공통 코드 수정 없이 옵션, 자원 조회, 소비자 의존성을 추가한다. [실행 회귀](../../internal/app/software_stage_settings_test.go)는 같은 이름의 제공자 교체, 권한 회수, 저장소 선택 불일치와 정책 해제를 검사한다.
