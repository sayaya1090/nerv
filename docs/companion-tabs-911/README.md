# 컴패니언 상세 탭 회귀 검증 (#911)

## 재현과 원인

Chromium에서 Suite B의 모의 응답으로 `/companions/operator`를 열고 실시간 활동 → 장기 기억 → 자율 루틴 → 설정 → 비용 순으로 전환했다. 수정 전 기준 커밋은 `b1ded4b0`이다. 화면 상단의 RECONNECTING은 모의 서버에서 실시간 스트림을 제공하지 않아 나타난다.

기존 change 처리기는 URL을 바꾼 뒤 `Seats.render`를 직접 호출했다. `View.panelAt`은 같은 키의 노드만 교체한다. 탭마다 키가 달랐고 `drawSnapshot`의 마지막 단계인 `commitPanels`도 호출되지 않아 비용 탭을 선택한 뒤 다섯 본문이 동시에 남았다. 설정 화면의 두 열을 정의하는 CSS가 상위 뷰 전체에 적용돼 탭 바의 가용 폭까지 줄었다.

수정 후 탭 전환은 공통 라우터를 거친다. 같은 컴패니언의 헤더와 탭을 유지하고 `#seat-hub-body` 내부의 동일한 패널 키에 선택 탭을 입력으로 전달한다. 설정 화면의 두 열은 본문 안에서만 적용한다.

| 화면 | 수정 전 | 수정 후 |
| --- | --- | --- |
| 데스크톱 1440px | [본문 5개, 탭 폭 171·230·162·222·124px](before-1440.png) | [본문 1개, 탭 폭 각 258px](after-1440.png) |
| 모바일 360px | [비용 탭 아래 설정 카드가 남음](before-360.png) | [비용 탭과 일치하는 본문만 표시](after-360.png) |

## PR #928 병합 검증

`main`의 `4016b4d8`을 통합하면서 세 번째 탭을 #921의 업무 탭으로 전환했다. 기존 `?tab=routines` 링크는 업무 탭의 루틴 목록으로 연결된다. 업무 목록을 불러오는 동안에도 다른 네 탭과 같은 본문 키를 사용한다. 수정 후 화면은 병합된 빌드에서 다시 촬영했다.

`work-navigation.cjs`는 배열로 받은 좌석 목록에서 담당자의 업무와 실행 이력을 확인한다. `e2e-uncovered-screens.cjs`는 좌석 ID를 키로 하는 객체 응답에서도 업무 탭이 표시되는지 확인한다. 두 검사 모두 동일한 본문 영역 하나를 유지해야 한다.

## 자동 회귀 검사

`clients/web/ui/test/e2e-uncovered-screens.cjs`의 Suite B에서 360·375·390·430·1440px를 검사한다. 각 너비에서 정순과 역순 터치, 재선택, 키보드 End와 Enter, 뒤로가기와 앞으로가기, 응답 지연 중 연속 전환, 새로고침과 직접 링크를 확인한다. 활성 탭과 본문 일치, 이전 DOM 제거, 탭 높이·정렬·가시성, 페이지 가로 넘침을 검사한다. 설정 편집 중에는 탭 이동과 뒤로가기를 취소한 뒤 입력값을 확인하고, 이동을 승인하면 새 탭으로 전환되는지 확인한다.

## 다른 화면 점검

기존 Playwright 모의 데이터로 각 화면을 두 바퀴 전환하며 `#nerv-view [data-panel-key]` 개수와 고유 키 수를 대조했다. 세 화면 모두 각 전환 후 활성 탭은 하나였으며 동일 탭 재방문 시 패널 수가 증가하지 않았다.

| 화면 | 전환 경로 | 결과 |
| --- | --- | --- |
| 케이스 상세 | 개요 → 실행 → 리소스 | 15개 유지. 선택한 섹션의 표시 여부를 변경한다. |
| 설정 | 핵심 → 자원 → 클러스터 → 접근 제어 | 9개 유지. 카테고리별로 기존 패널을 표시하거나 숨긴다. |
| 릴리즈 | 배포 스테이지 ↔ 보드 | 2개와 6개를 반복한다. 라우터에서 화면을 교체한다. |

## 실행 방법

`clients/web/ui`에서 다음 명령을 실행한다.

```sh
node shell-ui/assemble-assets.mjs --check
node --test test/*.test.*
./gradlew --offline --no-daemon assembleConsole
npm --prefix test run test:e2e
```


UI 단위 테스트 354건, `assembleConsole`, Playwright `test:e2e` 전체, 에셋 동기화 검사와 `git diff --check`가 통과했다. Gradle에 `assembleDemo` 태스크가 없어 `node demo/build-demo.mjs build/console build/demo/nerv /nerv`로 WASM 데모를 생성한 뒤 로컬 서버에서 `demo-smoke.cjs` 통과를 확인했다. 화면은 영문 모의 데이터로 촬영했다.
