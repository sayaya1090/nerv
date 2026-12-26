# 모바일 버튼 점검 · #906

Chromium에서 한국어 데모 관리자 데이터와 운영 콘솔 번들을 사용했다. 아래 화면은 360 × 812 CSS px이며, 변경 전은 `63d52473`의 CSS, 변경 후는 같은 빌드에 모바일 스타일을 적용한 결과다. 각 행의 수치는 360px에서 측정했다. 375·390·430px에서도 같은 경로를 검사했다.

| 화면과 재현 절차 | 관찰 및 변경 | 전 | 후 |
|---|---|---|---|
| `/cases` 상단 바와 새 케이스 버튼 확인 | 구역 전환 36px, 도움말 36px, 새로고침 40px 높이를 44px로 통일 | [전](cases-before.png) | [후](cases-after.png) |
| `/cases/CASE-11` 실행 영역까지 이동 | 수행 맡기기와 보호 경로 요청 높이 40 → 44px | [전](detail-before.png) | [후](detail-after.png) |
| 같은 화면에서 하단 대화 아이콘 탭 | 선택 해제 13 × 15px, 전송 36 × 36px, 접기 34 × 30px를 44 × 44px로 확대 | [전](dock-before.png) | [후](dock-after.png) |
| 독을 접고 상단 결재 큐 열기 | 닫기 34 → 44px. 첫 선택지의 생략된 문구가 64px 높이의 두 줄로 표시됨 | [전](drawer-before.png) | [후](drawer-after.png) |
| `/inbox` 저위험 선택 전후 비교 | 승인·보류가 각각 83·75px 너비에서 잘림. 전체 선택을 윗줄로 옮겨 두 버튼에 각각 약 149px 확보 | [전](inbox-before.png) | [후](inbox-after.png) |
| `/inbox` 개방 구역 게시 승인 선택 후 취소 | 확인 모달 버튼 높이 40 → 44px. 실제 승인은 실행하지 않음 | [전](modal-before.png) | [후](modal-after.png) |
| `/releases` v1.8.0 배포 요청으로 이동 | 운영 배포 승인 요청 높이 40 → 44px. 계획 수정·아카이브와 구분 유지 | [전](release-before.png) | [후](release-after.png) |
| `/companions` 첫 카드 하단으로 이동 | 편집·업무 기록 정리·재부팅 높이 40 → 44px | [전](companions-before.png) | [후](companions-after.png) |
| `/settings` 진단 실행 확인 | 진단 버튼 높이 40 → 44px. 테스트에서 로딩 중 비활성 상태도 모의 | [전](settings-before.png) | [후](settings-after.png) |

## 재검증

`clients/web/ui`에서 Playwright와 Chromium이 설치된 상태로 실행한다.

```sh
./gradlew assembleConsole --no-daemon
node test/mobile-actions.cjs
```

`npm --prefix test run test:e2e`에도 포함된다. 테스트는 주요 버튼의 화면 내 위치와 간격, 가운데 지점의 가림 여부, MD3 터치 영역과 내부 라벨 넘침, 페이지 가로 스크롤을 확인한다. 배포·재부팅처럼 상태를 바꾸는 버튼은 Playwright의 시험 탭으로 접근 가능 여부만 검사한다. 데스크톱은 1440px에서 새로고침 높이와 도움말에서 새로고침으로의 Tab 이동을 확인한다.
