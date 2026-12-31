# 조직 결합도 플러그인

## 소유권과 일정

| 경로 | 담당과 인수 범위 |
|---|---|
| main.go.tmpl, main_test.go.tmpl | 조직 분석 담당. #1423·#1425 계산기, 빈 입력·비대칭·정렬·오류·밀집 한도 5건 |
| ui.js, ui.test.cjs, browser.cjs | UI/UX가 구현과 화면 회귀 담당. 조직 분석 담당이 한국어·영어 문구와 테스트를 함께 패키징 |
| wasi-host.cjs, build.sh, verify.sh, ci.sh, signature.cjs, VERSION, package*.json, 이 문서와 CHANGELOG.md | 조직 분석 담당. 공개 SDK v1, 독립 빌드·배포·버전 관리 |
| ../../docs/onboarding/org-coupling.md | 조직 분석 담당이 입력·출력과 설치 안내 관리 |
| ../../internal/adapter/web/org_coupling_integration_test.go, ../../scripts/verify-org-coupling.sh, ../../scripts/testdata/org-coupling | 호스트 계약은 코어 시스템과 합의. Release QA가 고정본 교체·격리 교차 검증 |

이슈는 같은 저장소에서 제목에 [ext-org-coupling]과 목표 버전을 표시한다. #1434에서 1.0.0과 1.1.0 호환 기준을 인수한다. 다음 패치 일정은 계산·화면 회귀와 서명 검증 완료 후 Release QA 확인 시점으로 정한다. 운영 배포일은 별도 승인 후 확정한다. 코어 마일스톤과 독립적으로 VERSION과 변경 이력을 갱신한다. 이미 배포한 버전은 덮어쓰지 않는다.

## 단독 빌드와 시험

Go 1.26.4, Node 24, npm, unzip, SDK v1 호환 nerv-plugin CLI를 준비한다. 이 디렉터리만 복사해 실행한다. CLI가 PATH에 없으면 NERV_PLUGIN_CLI에 설치된 실행 파일의 절대 경로를 지정한다.

```sh
out=$(mktemp -d)
sh ci.sh "$out"
```

화면 단위 검사만 실행할 때는 `ui.js`와 `ui.test.cjs`가 있는 디렉터리에서 `node --test ui.test.cjs`를 실행한다. 테스트는 현재 디렉터리에서 `ui.js`를 읽는다. 패키징한 화면과 계산을 함께 확인하려면 같은 위치에서 `node browser.cjs "$out/1.1.0"`을 실행한다.

잠긴 Playwright 버전으로 실제 번들의 WASI와 iframe을 독립 검증한다. 두 버전은 같은 계산 소스에서 생성한 호환성 시험용이다. 별도 후보 하나는 의존성 준비 후 `sh verify.sh plugin "$out/candidate"`로 VERSION을 사용해 검사한다. 결과는 각 프로젝트의 dist/manifest.json 및 dist/artifact.bin이다. 시험용 일회성 서명은 보관하지 않는다.

## 배포와 복구

1. 공개 계약 v1의 `{"v":1,"domains":[[0,1],[0]]}`은 공동 변경 1건, 방향 비율 0.5와 1을 반환한다. 빈 집합은 빈 배열, 결측·오류·권한 회수는 분석 불가다. 원장과 실제 경로는 전달하지 않는다.
2. 배포자는 빌드 전에 승인된 COUPLING_SOURCE와 COUPLING_KEY_ID를 함께 지정한다. 생성한 manifest.json 원본 바이트에 Ed25519 서명한 64바이트 manifest.sig를 dist에 추가한다. 기본 local/development 및 저장소의 회귀 검사 키는 운영 신뢰 대상에서 제외한다. 승인된 공개 키 PEM과 버전을 별도로 확보한다.
3. `nerv-plugin inspect "$dist"`와 `node signature.cjs check "$dist" "$version" "$public_pem"`을 실행한다. 검증 후 세 파일을 버전별 불변 경로에 보관한다. 승인된 manifest SHA-256과 배포본 해시를 대조한다.
4. [실행기](../../docs/onboarding/plugin-runtime.md)의 신뢰 목록에 ID, 버전, 출처, 키 ID, 공개 키, manifest 해시, 절대 경로 및 projection org.coupling.read를 등록한다. workspace.read와 org.coupling.read를 승인하고 대상 공간만 설치·활성화한다. 변경 전 영향 미리보기와 확인을 거친다.
5. 이전 배포본을 유지하고 업데이트 후 다시 활성화한다. 장애 시 이전 버전으로 롤백하고 다시 승인한다. 비활성화·제거 뒤 신뢰 항목 해제까지 확인한다. 코어·다른 플러그인은 변경하지 않는다. 회수 후 이전 결과와 지연 응답을 노출하지 않는다.

## 호스트 검증

저장소 루트에서 `sh scripts/verify-org-coupling.sh "$PWD/dist-qa"`를 실행한다. 새 출력 경로를 사용한다. 호스트는 고정된 서명과 번들만 읽고 임시 저장소에서 동작한다. SHA256SUMS와 lifecycle.log를 보관한다. 호스트의 회귀 기준 갱신은 독립 배포와 별개로 검토한다. 고정본 변경 시 공개 키와 버전, 서명된 manifest, 압축 번들, 해시, 변경 이유를 함께 검토한다.
