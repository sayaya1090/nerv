# #1011 핸드오프 정리

이 명령이 포함된 저장소 루트에서 Go로 실행한다. 서버 재배포 없이 기존 JSONL 원장에 적용할 수 있다.
운영 NERV와 같은 계정에서 실행하고, 서버의 `-state` 설정 또는 `NERV_DATA_DIR`에 해당하는 실제 상태 디렉터리를 지정한다.
경로 아래에 `cases/`, `ledger/secure/`, `active-runs/`가 있어야 한다.

## 1. 미리보기

```sh
umask 077
export NERV_DATA_DIR="$HOME/.nerv/magi-nerv/state"  # 설치 경로에 맞게 확인
go run ./scripts/cleanup-peer-orphans > peer-preview.json
cat peer-preview.json
```

기본 범위는 nerv 워크스페이스의 secure 구역이다. 지정된 자식 5건은 항상 출력한다.
추가 대상은 `additional: review only`로 표시한다. 상태 디렉터리와 ID가 맞는지 확인한다.

## 2. 적용

같은 상태 디렉터리에 쓰는 서버와 워커를 정상 종료하고 상태 디렉터리를 백업한다.
`--offline`은 운영자가 종료를 확인했다는 표시다. 명령에서 서버를 중지하지 않는다.
서버에 캐시된 보관 상태와 쓰기 경합을 피하기 위해 검증까지 중지 상태를 유지한다.

```sh
go run ./scripts/cleanup-peer-orphans --offline --apply > peer-result.json
cat peer-result.json
```

추가 대상도 검토 후 적용할 경우에만 `--include-additional`을 붙인다.
실패·취소가 확인된 at_risk 항목은 discarded 사유로 닫고 보관한다.
기존 verified 및 closed 항목은 상태를 유지한다. 실행 기록, 미결 결정, 재개 대기,
미전달·불확실한 결과 또는 부모와 불일치하는 증거가 있으면 해당 건을 보류한다.
이 경우 부모와 자식의 실행·전달 이력을 대조하고 대기 사유를 해소한 후 다시 실행한다.
실행 중인 작업을 강제 취소하거나 결과를 재전송하지 않는다.

## 3. 재확인

```sh
go run ./scripts/cleanup-peer-orphans > peer-after.json
cat peer-after.json
```

`Changed`는 해당 실행에서 새로 보관한 수다. `BeforeEligible`과 `AfterEligible`은 정리 가능한 건수다.
`AfterEligible`, `Held`, `Errors`가 모두 0인지 확인하고 서버와 워커를 다시 시작한다.
적용 시 남은 대상이나 보류, 오류가 있으면 종료 코드가 0이 아니다. 건별 처리이므로 앞서 성공한 건은 유지된다.
이미 보관된 항목은 재실행해도 변경하지 않는다. JSON 보고서는 상태 디렉터리 외부에 안전하게 보관한다.
