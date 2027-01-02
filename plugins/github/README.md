# GitHub 설정 조회

독립 모듈에서 `GOWORK=off GOPROXY=off go test -race ./...`, `node --test ui.test.cjs`, `python3 build.py "$out" 1.0.0`을 실행한다. `out`은 빌드 결과를 저장할 디렉터리다. 생성된 매니페스트는 서명 전 상태다. 검증용 호스트는 매 실행마다 임시 키를 생성한다.

호스트는 신뢰하는 키와 패키지 버전을 고정하고 `projection`에 `source.configuration.read:github`를 지정한다. 서명된 권한은 `workspace.read`와 `source.configuration.read` 두 개다. 워크스페이스 설치와 활성화 승인은 별도로 필요하다. 프로젝트의 저장소와 CI 커넥터가 모두 명시적으로 허용된 경우에만 호스트가 `configuration.read` 입력에 저장소 이름을 넣는다.

설정 조회 결과에 저장소가 있어도 `binding_state`는 `missing`이다. 외부 서비스에 연결하지 않으며 토큰, 승인, 감사 기록을 다루지 않는다. 독립 호스트의 네 가지 읽기 요청 검사는 위임할 작업 이름까지만 검증한다. 이슈 동기화, PR, Actions, Webhook 처리는 아직 내장 커넥터가 담당한다.

저장소 루트의 `sh scripts/verify-github-plugin.sh`는 별도 디렉터리에서 코어와 두 버전의 모듈을 빌드한다. 브라우저 검사는 실제 WASI 응답으로 설정과 미연결 상태를 확인하며 연결 및 복수 후보 화면에는 합성 입력을 사용한다.

격리 빌드는 `plugins/github`와 `internal/adapter/connector/github*.go`를 제외한다. 같은 코어 테스트 바이너리로 미설치, 설치, 교체, 롤백, 장애, 비활성화, 제거, 재기동 시 GitHub 커넥터 생성 거부와 로컬 GitLab 브랜치 조회를 확인한다. 마지막 `replay.log`는 일반 빌드에서 내장 커넥터와 모의 서버를 사용한 별도 결과다.

`compile.log`에는 격리 코어의 전체 Go 패키지 컴파일 결과만 기록한다. 최초 설치 전에는 격리된 커넥터 패키지의 전체 테스트를 `-race`로 실행하고 앱의 설정 범위, Webhook 예약, 정확한 커밋의 CI 통과 조건을 검사한다. 결과는 `isolated.log`에 남는다.

GitHub 전용 회귀는 해당 공급자 소스와 함께 `github*_test.go`에 둔다. 페이지네이션과 댓글 동기화는 GitHub와 GitLab을 각각 검사한다. 릴리즈 보고서와 실행 조회는 공통 검사에 각 공급자의 입력을 등록한다. 일반 빌드에서는 커넥터 패키지 전체를 다시 실행하고 `replay.log`에서 두 공급자의 하위 검사와 GitHub 전용 검사의 통과를 확인한다.
