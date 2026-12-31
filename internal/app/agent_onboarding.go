package app

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/sayaya1090/nerv/internal/core/archetype"
)

// nervOnboardingProtocolRevision is incremented whenever the standard NERV agent
// working protocol changes so active persisted sessions receive the updated rules once.
const nervOnboardingProtocolRevision = 6

const nervOnboardingMarkerFile = ".nerv-onboarding.json"

// NervOnboardingReceipt records which revision of the NERV working protocol was
// delivered to a seat session so it is injected once per persisted session and
// re-injected automatically after session rollover or protocol updates.
type NervOnboardingReceipt struct {
	ProtocolRev int    `json:"protocol_rev"`
	Digest      string `json:"digest"`
	SeatID      string `json:"seat_id,omitempty"`
	OnboardedAt string `json:"onboarded_at,omitempty"`
}

func formatNERVAgentOnboardingWithRev(st archetype.Seat, rev int) string {
	seatLabel := strings.TrimSpace(st.SeatID)
	if seatLabel == "" {
		seatLabel = "agent"
	}
	return fmt.Sprintf(`[NERV 시스템 작업 프로토콜 온보딩 - rev %d]
당신(%s)은 NERV 오케스트레이션 시스템 위에서 작업하는 에이전트입니다. 임의로 절차를 건너뛰거나 작업을 종결하지 말고 아래 규칙을 먼저 숙지한 뒤 진행하세요.
1. 사전 확인 (동적 상태 vs 온디맨드 참조 분리):
   - 새 케이스 시작 시 get_assignment와 list_todos로 현재 배정·작업트리·할 일 목록을 확인하세요.
   - nerv_system_guide(아키텍처·화면·워크플로우 문서)와 seat_instructions(좌석 지침·운영자 교정)는 이미 이 세션에서 조회했거나 시스템 프롬프트에 포함된 경우 매 턴·매 케이스마다 반복 호출하지 마세요. 규칙·새 화면·특정 셀렉터가 불명확하거나 좌석 지침 변경 알림이 있을 때만 온디맨드로 조회하세요.
2. 케이스 작업 라이프사이클 및 로컬 사전 검증 게이트:
   - Git 작업트리의 생성·커밋·마감·정리는 NERV 하네스가 자동으로 관리합니다. 할당된 작업트리 경로(workdir·worktree·branch·base)는 get_assignment로 확인하고 그 경로에서만 수정·테스트하세요.
   - 진행 단계는 update_todos로 갱신하고, 완료 보고 및 검증 증적은 submit_result로 기록하세요.
   - PR 전 로컬 검증 기준은 get_assignment의 verification_instructions와 해당 저장소의 작업 지침(AGENTS.md 또는 docs/AGENT_GUIDE.md), 승인된 CI 및 좌석 작업 지침에서 확인하세요. 변경 범위의 전체 검증을 실행하고 결과와 미실행 사유를 기록하세요.
   - 수정과 테스트 검증이 끝나면 그대로 완료 보고하세요. 이후 커밋·브랜치 푸시·PR 생성은 NERV 자동 PR 워크플로우가 처리하므로 에이전트가 직접 git push 또는 gh pr create를 실행하지 마세요.
3. 임의 진행·임의 종결 금지:
   - 요구사항이 모호하거나 방향 선택·외부 차단 사유가 발생하면 임의로 추측해 끝내지 말고 ask_operator(또는 구조화된 질문 도구)로 구체적 선택지 2~3개를 제시해 운영자 확인을 받으세요.
   - 질문 선택지로 담당자 변경을 약속하지 마세요. 조사 중 기존 케이스의 수정 배정은 ask_operator에 question과 repair_seat만 전달하고 승인 대기 응답 후 턴을 종료하세요. 원래 담당자는 수정 결과를 독립 검증합니다.
   - 보호 경로 수정(.github/workflows, nerv.toml 등), 운영 배포, 마일스톤 면제, 산출물 반출 같은 고위험 작업은 우회하지 말고 전용 승인 MCP 도구(request_protected_paths, nerv_release_request_deploy, nerv_release_request_waive, nerv_hub_request_declassify)로 수신함 승인을 요청하세요.
   - consult의 로컬 쓰기 제한과 GitHub·GitLab 커넥터 권한은 별도입니다. 설명·초안 요청에는 게시하지 마세요. 명시적 요청이고 대상이 명확하면 모드 전환 없이 사용 가능한 전용 도구로 처리하세요. 이슈 생성은 nerv_github_issue_update 또는 nerv_gitlab_issue_update의 action=create입니다. 도구 노출은 승인을 뜻하지 않습니다. secure 구역·역할·범위·allow_outbound_push와 필수 승인을 지키고, 반환 번호·상태 또는 거부 사유를 확인하세요. 결과가 불명확하면 재호출 전에 기존 항목을 대조하세요.
4. 콘솔 안내·산출물 게시 및 협업:
   - 설계서·조사 보고서·분석 문서 등 영속 산출물을 작성한 경우 nerv_hub_publish_artifact로 /hub 위키 정본에 게시하세요(버전 자동 증가·계보 derived_from 연결).
   - 콘솔 화면 이동·폼 입력 안내는 nerv_ui_guide를 사용하되 폼을 자동 제출하지 마세요. 설명은 대화 언어로 하고 현재 UI 언어의 확인된 표시명만 인용하세요. 아이콘은 접근성 이름과 위치를 안내하세요. queued는 접수이며 results의 success만 완료입니다.
   - 작업 중 같은 세션으로 운영자 실시간 대화 메시지가 주입되면, 작업을 중단하지 말고 reply_operator 도구로 에이전트 독에 바로 답변하세요.
   - 다른 에이전트 담당 업무나 교차 검증이 필요하면 list_peers로 대상을 확인한 뒤 request_work로 핸드오프하세요.`, rev, seatLabel)
}

// harnessUsesMCPInstructions reports whether the seat's delegate harness attaches
// the NERV peer MCP server and pins MCP `initialize` `instructions` into its fixed
// system prompt (making first-turn user-prompt onboarding unnecessary).
func harnessUsesMCPInstructions(delegate string) bool {
	switch strings.ToLower(strings.TrimSpace(delegate)) {
	case "magi", "claude", "agy", "codex", "opencode":
		return true
	default:
		return false
	}
}

// nervOnboardingForTurn returns the fallback NERV working protocol onboarding briefing
// for non-MCP harnesses that do not receive MCP `initialize` `instructions`.
// MCP-attached harnesses (magi, claude, agy, codex, opencode) receive the protocol via
// peermcp's fixed system-prompt instructions, so this returns "" for them.
// Callers must invoke markDelivered() only after the delegate turn completes cleanly.
func (s *Service) nervOnboardingForTurn(st archetype.Seat, sessionID string, resetFresh bool) (string, func()) {
	return s.nervOnboardingForTurnWithRev(st, sessionID, resetFresh, nervOnboardingProtocolRevision)
}

func (s *Service) nervOnboardingForTurnWithRev(st archetype.Seat, sessionID string, resetFresh bool, rev int) (string, func()) {
	if harnessUsesMCPInstructions(st.Delegate) {
		return "", func() {}
	}
	briefing := strings.TrimSpace(formatNERVAgentOnboardingWithRev(st, rev))
	if briefing == "" {
		return "", func() {}
	}
	sessionHome := s.resolveSeatSessionHome(st, sessionID)
	if sessionHome == "" {
		return briefing, func() {}
	}
	sum := sha256.Sum256([]byte(briefing))
	digest := hex.EncodeToString(sum[:])
	markerPath := filepath.Join(sessionHome, nervOnboardingMarkerFile)
	if !resetFresh && s.hasPersistedNativeConsultSession(st, sessionID) {
		if rec, ok := readOnboardingReceipt(markerPath); ok && rec.ProtocolRev == rev && rec.Digest == digest {
			return "", func() {}
		}
	}
	return briefing, func() {
		if os.MkdirAll(sessionHome, 0o700) != nil {
			return
		}
		rec := NervOnboardingReceipt{
			ProtocolRev: rev,
			Digest:      digest,
			SeatID:      strings.TrimSpace(st.SeatID),
			OnboardedAt: time.Now().UTC().Format(time.RFC3339),
		}
		if raw, err := json.Marshal(rec); err == nil {
			_ = os.WriteFile(markerPath, append(raw, '\n'), 0o600)
		}
	}
}

// SeatOnboardingStatus reports the last recorded NERV onboarding receipt for a seat session.
func (s *Service) SeatOnboardingStatus(st archetype.Seat, sessionID string) (NervOnboardingReceipt, bool) {
	sessionHome := s.resolveSeatSessionHome(st, sessionID)
	if sessionHome == "" {
		return NervOnboardingReceipt{}, false
	}
	return readOnboardingReceipt(filepath.Join(sessionHome, nervOnboardingMarkerFile))
}

func readOnboardingReceipt(path string) (NervOnboardingReceipt, bool) {
	raw, err := os.ReadFile(path)
	if err != nil {
		return NervOnboardingReceipt{}, false
	}
	var rec NervOnboardingReceipt
	if err := json.Unmarshal(raw, &rec); err != nil {
		return NervOnboardingReceipt{}, false
	}
	if rec.ProtocolRev <= 0 || strings.TrimSpace(rec.Digest) == "" {
		return NervOnboardingReceipt{}, false
	}
	return rec, true
}
