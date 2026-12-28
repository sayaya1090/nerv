# #1096 사용처 조사와 회귀 검증 대응표

기준은 `release/v0.10.104` 작업트리의 `1c6113dd`다. 변경 전후 비교는 동일한 작업트리와 도구로 수행했다.

## 구현

Go 전체 소스와 테스트에서 이름과 메서드 값 참조를 검색했다. HTTP 경로 등록, MCP 도구의 Handler, CLI 명령 분기, 설정과 권한별 호출자를 대조했다. 아래 비공개 함수는 외부 API, 직렬화 필드, 동적 등록 이름, 복구·마이그레이션 처리기로 사용되지 않는다.

| 제거한 코드 | 계속 실행되는 경로 | 남은 검증 |
|---|---|---|
| app/case_proposal.go의 pickDefaultSeatForCase | 생성·제안·결정에서 pickDefaultSeatForCaseInWorkspace에 실제 workspace ID를 전달한다. 빈 ID도 이 함수가 처리한다. | TestResolveCaseProposalDefaults, TestCaseProposalZoneIsolationConflictRetryAndConcurrency |
| app/knowledge_docs.go의 shouldCheckDocDrift | 문서 조회 시 checkLiveDrift와 shouldCheckDocDriftWithLookup이 결정 조회 함수를 받아 사후 문서, 해결된 결정, 종료 상태를 구분한다. | TestVaultMarkdownAndConfluenceDriftSeparationAndRetroExport |
| app/peer_work_remote.go의 remoteRepositoryAllowed | peer_work.go와 원격 발송·복구에서 remoteScopeKeys로 범위를 열거하거나 저장소 포함 여부를 검사한다. 범위 개수만 검사하는 함수는 호출되지 않는다. | TestRemoteHandoffWorkspaceScope_NonRepoSeatDiscoveryAndConsultFailClosed, TestRemotePeerReturnsOnceToOriginalSession |
| adapter/web/server_seats.go의 buildSquadMatrix, buildSquadMatrixFromLoaded | server_cases.go와 projection_seats.go가 조회한 케이스, 실행 및 워크스페이스를 buildSquadMatrixFromLoadedWithFleet에 직접 전달한다. 이전 전체 원장 재조회와 범위 없는 래퍼를 제거했다. | TestWorkspaceSquadMatrixExcludesNonWorkspaceSeats, TestCompanionWorkloadsAndSquadMatrixRoutines |
| adapter/connector/github_ci.go의 mergeWorkflowNames | FetchCommitCIStatus가 요청 목록, 설정 목록, 해당 SHA에서 발견한 목록 순으로 선택한다. 목록 두 개를 합치는 단계는 없다. | TestCIStatusStrictSHAMatchAndInProgressRerunPriority |
| app/agent_onboarding.go의 formatNERVAgentOnboarding 및 테스트 픽스처 writeSimulatedSessionBinding | MCP는 초기화 안내를 사용한다. 다른 실행기는 nervOnboardingForTurnWithRev가 리비전을 전달한다. 호출되지 않는 가짜 agy 바인딩 작성 함수만 삭제하고 기존 세션 데이터와 복구 로직을 유지했다. | TestNervOnboardingSkippedForMCPHarnesses, TestNervOnboardingFallbackForNonMCPDelegates, TestInitializeInstructionsIncludesGlobalProtocol |

CLI의 release/releases, sync ci/workflows 및 peer-mcp 진입점과 system_mcp_registry.go의 도구 등록은 유지했다. 공개 명령·별칭, 기존 승인, 원장 및 체크포인트 복구는 제거 대상에서 제외했다. CLI 권한 거절, MCP 워크스페이스 격리와 읽기 전용 표시, TestCheckpointBundleRecovery의 재시도 검증도 그대로다.

## UI와 테스트

| 변경 전 | 변경 후 대표 검증 | 보존한 조건 |
|---|---|---|
| #537, #583, #595에서 화면 3개에 같은 바인딩 호출 단언 9개 | case-release-options #537에서 선택기와 스위치 인자까지 화면별 1회씩 검사 | 선택 해제 시 모델과 스위치 초기화 및 비활성화, 상세 저장 조건, #583의 최초 선택과 기본값, #595의 스트림 조합 |
| case-release-options, inbox-proposal-override, inbox-case-proposal-edit가 이전 번역 3개를 필수로 요구 | cases.autoMergeOnVerifyHint, inbox.caseProp.autoMergeHint, inbox.caseProp.editedBadge의 KO/EN 항목과 필수 단언 삭제 | Java·JS 및 동적 키 조합을 조사했다. 현재 #537의 autoMergeRequiresReleaseHint와 #593의 요약 칩을 사용한다. #561과 #593의 이전 문구 재등장 금지 검증은 유지했다. |
| seat-edit-layout #298과 seat-location-mode #297의 같은 Seats 소스 검사 | #297 | 관리 권한, 워크스페이스, 기존 폴더 유무와 숨김 처리. #298의 편집 화면 구성도 유지 |
| settings-shell-material-ui와 subview-url-routing에서 같은 옛 JS 파일 부재 검사 | subview-url-routing #304/#854 | 기존 경로 전환과 Material UI 입력 검증 |
| 24개 파일의 모듈별 전체 번역 키 비교 39곳 | i18n-integrity의 공통 검사 | 10개 모듈의 파일 쌍 존재와 양방향 누락을 검사한다. 새 모듈도 자동 탐색한다. 개별 키 값, 문구, 동적 접미사와 언어별 표현 검사는 유지했다. |

전체 키 비교만 수행하던 org-impact-ui #212와 peer-pairing-ui #218 두 테스트를 공통 검사로 통합했다. 같은 이슈의 기능 테스트는 남겼다. UI 단위 테스트는 변경 전 426개에서 변경 후 424개로 줄었다. 브라우저와 소스 검사, 시점이 다른 낙관적 갱신 검증, 같은 패턴을 다른 파일에 적용하는 검사도 각각 유지했다.

전체 키 비교를 옮긴 파일과 기존 단언 위치 수는 다음과 같다. 파일명에서 `.test.cjs`를 생략했다.

- 1곳씩 — agents-filter-ui, agents-provider-quota, companion-workloads, console-ia-navigation, cost-filter-and-terminology, dock-reconnect-recovery, inbox-case-proposal-edit, magi-session-controls, onboarding, org-impact-ui, release-copy-controls, release-scope-filter, seat-capabilities-edit, seat-edit-layout, seat-location-mode, seat-recent-session-select, settings-full-edit, ux-density-and-chips
- 2곳씩 — cluster-workspace-meta, release-auto-merge, scheduler-routines
- 3곳씩 — peer-pairing-ui, settings-display-prefs
- 9곳씩 — setup-provisioning
