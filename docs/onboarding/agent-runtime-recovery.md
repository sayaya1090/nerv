# 에이전트 런타임 플러그인 독립 배포·교체·제거·롤백 및 장애 복구 가이드

- 대상 플러그인: `opencode` (`#1489`), `codex` (`#1490`), `magi` (`#1491`)
- 상위 추적 및 연계: `#1440`, `#1492`(최종 격리 검증 및 이관), `#1495`(UI·복구 검증), `#1436`(콘솔 회귀 검증)
- 계약 기준 문서: `docs/onboarding/agent-runtime-v1.md`, `docs/onboarding/plugin-acceptance.md`

> [!IMPORTANT]
> 운영 환경의 실제 플러그인 배포·교체·제거·재기동은 별도 운영자 승인 대상입니다. 아래 절차는 격리 작업트리 및 임시 스테이징 환경에서 선행 검증한 뒤 승인된 변경 창구에서 실행합니다.

## 1. 상태 API 및 UI 계약 (`/api/seats`)

호스트는 `/api/seats` 응답의 `runtime_plugins` 맵으로 세 관리형 런타임(`opencode`, `codex`, `magi`)의 상태를 노출합니다.

```json
{
  "runtime_plugins": {
    "opencode": { "available": true, "version": "1.2.0", "features": ["resume"] },
    "codex": { "available": false, "version": "1.1.0", "features": ["resume"], "status": "error", "error": "codex binary not found" },
    "magi": { "available": false, "version": "", "features": [], "status": "revoked" }
  }
}
```

- **설치 여부 vs 실제 가용성 구분**:
  - **미설치 (`not_installed`)**: `available: false` 및 `version: ""` (또는 명시적 `installed: false`).
  - **설치됨 · 사용 불가/장애 (`unavailable` / `error` / `disabled`)**: 플러그인 패키지는 설치되어 `version`이 보고되지만 바이너리·헬스체크 오류 등으로 `available: false`.
  - **권한 회수 (`revoked`)**: 플러그인 실행 권한이 회수되어 실행이 차단된 상태.
  - **설치됨 · 사용 가능 (`ready`)**: `installed: true` 및 `available: true`.
- **기존 설정 호환**:
  - 구버전 호스트가 `runtime_plugins` 필드를 내려주지 않으면 콘솔은 런타임 플러그인 상태 패널을 숨기고 기존 `runtime_providers` 동작을 그대로 유지합니다.
  - 기존 컴패니언 또는 판정 에이전트가 미설치·회수·장애 상태의 런타임을 참조하고 있더라도, 편집·판정 화면은 기존 `delegate` 및 `model` 값을 초기화하지 않고 보존하며 차단 사유를 함께 안내합니다.

## 2. 독립 설치·교체·제거·롤백 절차

각 런타임 플러그인은 단일 아카이브(플러그인 슬롯) 단위로 독립 설치·교체·제거할 수 있으며, 다른 런타임 플러그인이나 코어 기능을 중단시키지 않습니다.

### 2.1 독립 설치 (Install)
1. 대상 플러그인(`opencode`, `codex`, `magi`)의 서명/SHA-256 매니페스트와 계약 버전(`agent-runtime-v1`)을 확인합니다.
2. 대상 플러그인 패키지를 플러그인 디렉터리에 배치(또는 설치 API 호출)합니다.
3. `/api/seats`에서 해당 런타임의 `runtime_plugins.<name>.version`과 `available: true`, `features` 반영을 확인합니다.
4. 다른 두 런타임의 설치 상태 및 기존 컴패니언 설정이 변경되지 않았음을 확인합니다.

### 2.2 무중단 교체·업그레이드 (Swap / Upgrade)
1. 새 버전 패키지의 아티팩트 해시와 하위 호환성(`agent-runtime-v1`)을 확인합니다.
2. 진행 중인 실행 턴이 있다면 완료 또는 안전 중단 지점을 확인한 뒤, 새 버전 패키지로 교체 설치합니다.
3. `/api/seats`에서 `version`이 새 버전으로 갱신되고 `available: true`가 유지되는지 확인합니다.
4. 기존 컴패니언의 `delegate`, `model`, 작업 기록, 세션 상태가 유지되는지 확인합니다.

### 2.3 독립 제거·권한 회수 (Remove / Revoke)
1. 대상 플러그인만 제거하거나 권한을 회수합니다.
2. `/api/seats`에서 해당 런타임이 `available: false` (제거 시 `version: ""`, 회수 시 `status: "revoked"`)로 전환됨을 확인합니다.
3. 콘솔(`/companions`)에서 해당 런타임을 사용하는 컴패니언 카드·편집 폼·판정 폼이 **기존 `delegate`/`model` 설정을 보존한 채** 차단 사유를 표시하고, 다른 런타임 컴패니언은 정상 동작함을 확인합니다.

### 2.4 롤백 (Rollback)
1. 직전 정상 버전 아카이브와 SHA-256 체크섬을 준비합니다.
2. 문제가 발생한 플러그인 버전만 제거하고 직전 정상 버전 패키지를 다시 설치합니다.
3. 호스트가 이전 버전 `version`과 `available: true`를 보고하는지 확인하고, 필요 시 호스트를 안전 재기동한 뒤 상태·작업 보존을 검증합니다.

## 3. 장애 복구 및 격리 재기동 검증 절차

### 3.1 장애 유형별 복구
- **설치됨 · 바이너리/실행 불가 (`installed=true, available=false`)**: 호스트 PATH·바이너리 권한·환경변수를 점검하고 헬스체크를 재수행합니다. 복구 전까지 기존 컴패니언 설정은 보존됩니다.
- **권한 회수 (`status=revoked`)**: 보안 정책 및 승인 상태를 확인한 뒤 권한을 재부여하거나 컴패니언을 다른 가용 런타임으로 명시적으로 전환합니다.
- **교체 후 회귀/크래시**: 즉시 2.4 롤백 절차로 직전 정상 버전으로 되돌리고 격리 재기동 점검을 수행합니다.

### 3.2 격리 환경 검증 명령 (상태·작업 보존 포함)
아래 명령은 운영 인스턴스를 건드리지 않고 격리 환경에서 SDK 계약, 3개 플러그인 조합 설치·교체·제거(`mask=0,1,2,4,7,6,0`), 호스트 `/api/seats` 반영, 재기동 후 상태·작업 보존을 검증합니다.

```bash
# 1) 런타임 SDK + 호스트 독립 설치·교체·제거·재기동 계약 검증
sh scripts/verify-agent-runtime.sh

# 2) 콘솔 UI 자산 조립 무결성 및 단위·브라우저 회귀 검증
cd clients/web/ui
node shell-ui/assemble-assets.mjs --check
./gradlew assembleConsole --no-daemon --build-cache --console=plain
cd test
node --test runtime-plugins-ui.test.cjs seats-ui-static-guards.test.cjs
node runtime-plugins-browser.cjs
```

검증 결과는 `#1492` 및 `#1495` 증빙으로 연결하며, 운영 반영은 별도 승인 절차를 따릅니다.
