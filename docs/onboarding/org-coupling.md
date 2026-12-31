# 조직 결합도 외부 분석 계약 v1

## 입력과 책임

secure 워크스페이스의 `ext-org-coupling`은 SDK v1의 서명된 workspace 설치형 읽기 패키지다. 호스트가 원장·저장소·사용자 접근을 판정하고 확인된 변경만 추린다. `workspace.read`와 `org.coupling.read` 두 권한을 명시적으로 승인해야 한다. 기존 read의 payload를 사용하므로 실행기나 파일 접근 권한을 추가하지 않는다.

- 입력 `{"v":1,"domains":[[0,1],[0]]}`은 도메인 ID 오름차순으로 정렬한 케이스 번호 목록이다. 번호는 요청 안에서만 유효하다. 원장 이벤트, 제목, 파일 경로, 저장소명, 좌석, 토큰을 계산기에 보내지 않는다.
- 출력 `{"v":1,"pairs":[{"a":0,"b":1,"cases":[0],"ab":0.5,"ba":1}]}`은 함께 변경된 도메인 쌍과 양방향 비율이다. a < b, cases는 교집합의 오름차순 번호다. 빈 입력의 성공값은 빈 배열이다. 누락·중복·범위 밖·비율 오류·버전 불일치는 분석 실패다.
- 호스트가 식별자를 복원하고 기존 org_coupling_v1 API와 진단에 전달한다. 화면은 SDK read로 aggregation_version, confirmed_case_samples, domains(domain_id, case_count), coupling_pairs(양방향 비율과 건수)를 받는다. 설치·승인·실행 실패 시 403 또는 503으로 중단하며 0으로 대체하지 않는다. 갱신·회수 시 실행을 취소하고 응답 전에 등록과 리비전을 재확인한다.

## 설치와 호환 범위

[SDK](plugin-sdk.md)의 read 봉투에는 기존 workspace ID와 표시명, 버전, 승인 목록이 포함된다. 위 입력은 봉투의 payload에만 해당한다. WASI에 저장소와 원장 접근을 부여하지 않는다. iframe에는 영역 식별자(저장소와 영역명 포함)와 집계만 보낸다. 화면이 해제되면 DOM을 비우고 뒤늦은 응답을 버린다. 별도 장기 구독은 없다.

[실행기 등록 절차](plugin-runtime.md)에 따라 각 dist의 manifest 원본에 Ed25519 분리 서명을 추가한다. 독립적으로 확인한 공개 키·출처·버전·해시와 절대 경로를 호스트 신뢰 목록에 등록한다. 서명 없는 pack 산출물만으로는 설치할 수 없다. 설치, 업데이트, 롤백, 제거는 [기존 미리보기와 영향 확인 절차](external-plugin-v1.md)를 따른다. 롤백용 버전을 보존하고 버전 변경 뒤 공간마다 다시 활성화한다. 브라우저에는 SDK의 ui.iframe 확장이 필요하다.

secure 공간의 GET /api/telemetry/org-coupling 및 POST /api/org-optimization/diagnose는 미등록·권한 회수 시 403으로 종료된다. 잘못된 결과나 실행 한도 초과 시 503으로 중단하고 실행기 장애 후에는 승인 상태를 다시 확인한다. 제안과 좌석 생성 승인, 감사는 호스트가 처리한다. SDK v1 적용 밖인 노드 단위와 open 영역, 직접 서비스 호출은 기존 계산을 유지한다. 공간 분석 실패 시 이 경로로 재시도하지 않는다.

## 검증 분리

- 코어 변경 시 일반 Go 테스트가 권한과 투영·응답 계약을 검사한다. 플러그인의 Go 소스와 단위 검사는 독립 SDK 프로젝트 생성 시에만 컴파일한다. 화면 검사도 콘솔의 기본 테스트 목록 밖에 있다.
- 플러그인 변경 시 아래 plugin 명령을 해당 버전별로 실행한다. 설치된 호환 nerv-plugin 명령이 있으면 CLI 빌드를 생략할 수 있다. Node와 clients/web/ui/test의 npm ci 및 Playwright Chromium 준비가 필요하다.
- PR의 `org-coupling` 작업은 플러그인, SDK, 실행기, 분석·권한 연동 파일, 브라우저 준비 또는 CI 설정 변경 시 두 버전의 plugin 검사와 integration을 실행한다. 일반 코어 변경과 문서 전용 PR에서는 생략한다. 필수 작업이 누락되거나 실패하면 pr-gate가 차단한다.
- CI를 workflow_dispatch로 실행하면 변경 경로와 무관하게 이 작업을 실행한다. 일반 go test에는 coupling_integration 태그가 없다. 아래 명령은 로컬 재현용이다.

```sh
set -eu
out=$(mktemp -d "${TMPDIR:-/tmp}/org-coupling.XXXXXX")
export NERV_PLUGIN_CLI="$out/nerv-plugin"
go build -o "$NERV_PLUGIN_CLI" ./cmd/nerv-plugin
script=examples/ext-org-coupling/verify.sh
for v in 1.0.0 1.1.0; do
  sh "$script" plugin "$out/$v" "$v"
done
sh "$script" integration "$out"
shasum -a 256 "$out/core.test" "$out"/*/dist/artifact.bin
```

Release QA는 호스트 테스트 바이너리와 두 배포본의 해시를 대조한다. 같은 구현을 서로 다른 버전으로 패키징한 호환성 시험이다. 임시 원장과 일회용 서명 키를 쓰며 운영 키는 필요 없다. COUPLING_RELEASES를 out의 절대 경로로 지정하고 internal/adapter/web에서 `"$COUPLING_RELEASES/core.test" -test.run '^TestCouplingLifecycle$' -test.v`로 동일 바이너리를 재검증할 수 있다.

설치 → 교체 → 롤백마다 확정 5건, 공동 변경 1건, 방향별 1/5와 1/1, 스냅샷과 권고·대안·요인을 대조한다. 잘못된 서명, 빈 데이터, 다른 공간, 실행 실패, 회수·제거 뒤 거부와 일반 업무 조회도 확인한다. 화면은 각 번들에서 추출한 frame.html을 모의 메시지 브리지로 열어 한국어·영어와 360·1440px에서 확인한다. 다른 기능의 분리에도 최소 입력, 결과 검증, 공간별 승인, 독립 배포본과 동일 호스트 재검증 순서를 적용한다.
