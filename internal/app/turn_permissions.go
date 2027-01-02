package app

import (
	"context"
	"strings"

	"github.com/sayaya1090/nerv/internal/core/caseflow"
)

// TurnPermissionSnapshot captures the effective permission scope for the current agent turn
// so resident sessions switching across dock consult, plan/investigate, execute, and
// protected-path approval states always see an authoritative 1-line header.
type TurnPermissionSnapshot struct {
	Mode                  string // "consult" | "plan" | "execute"
	CanWriteWorktree      bool
	CaseID                string
	HillState             caseflow.HillState
	PlanMode              bool
	ProtectedPathsAllowed bool
	ProtectedPathsPending bool
}

// FormatTurnPermissionSnapshot formats a concise, single-line effective permission header
// that overrides any stale permission assumptions from earlier turns in a resident session.
func FormatTurnPermissionSnapshot(snap TurnPermissionSnapshot) string {
	var modeLabel string
	switch strings.ToLower(strings.TrimSpace(snap.Mode)) {
	case "execute":
		modeLabel = "execute(실행)"
	case "plan":
		modeLabel = "plan(계획/조사·읽기 전용)"
	default:
		modeLabel = "consult(읽기 전용)"
	}

	writeLabel := "불가"
	if snap.CanWriteWorktree {
		writeLabel = "허용"
	}

	protLabel := "불가"
	if snap.ProtectedPathsAllowed {
		protLabel = "허용"
	} else if snap.ProtectedPathsPending {
		protLabel = "승인 대기"
	}

	parts := []string{
		"모드: " + modeLabel,
		"작업트리 쓰기: " + writeLabel,
		"보호 경로 쓰기: " + protLabel,
		"GitHub·GitLab 쓰기: 작업트리와 별도 판정(secure·역할·범위·allow_outbound_push). consult에서도 대상이 명확한 이슈 생성 요청은 nerv_github_issue_update 또는 nerv_gitlab_issue_update의 action=create 사용",
	}
	if cid := strings.TrimSpace(snap.CaseID); cid != "" {
		if snap.HillState != "" {
			parts = append(parts, "케이스: "+cid+" ("+string(snap.HillState)+")")
		} else {
			parts = append(parts, "케이스: "+cid)
		}
		if snap.PlanMode {
			parts = append(parts, "플랜 모드: 활성")
		}
	}
	return "[현재 권한] " + strings.Join(parts, " | ") + " (이 턴의 최신 기준)"
}

func isCaseInPlanStage(state caseflow.HillState) bool {
	return state == caseflow.Triage || state == caseflow.Investigating
}

// CaseTurnPermissionSnapshot loads the latest case state from the ledger (falling back to fallbackCase)
// and builds the authoritative TurnPermissionSnapshot for the current turn.
func (s *Service) CaseTurnPermissionSnapshot(ctx context.Context, caseID string, fallbackCase *caseflow.Case, mode string, canWrite bool) TurnPermissionSnapshot {
	cur := fallbackCase
	if s != nil && s.store != nil && strings.TrimSpace(caseID) != "" {
		if fresh, err := s.LoadCase(ctx, strings.TrimSpace(caseID)); err == nil && fresh != nil {
			cur = fresh
		}
	}
	snap := TurnPermissionSnapshot{
		Mode:             mode,
		CanWriteWorktree: canWrite,
		CaseID:           strings.TrimSpace(caseID),
	}
	if cur != nil {
		if snap.CaseID == "" {
			snap.CaseID = cur.ID
		}
		snap.HillState = cur.State
		snap.PlanMode = mode == "plan" || isCaseInPlanStage(cur.State)
		snap.ProtectedPathsAllowed = cur.ProtectedPathsAllowed()
		snap.ProtectedPathsPending = cur.HasPendingProtectedPathsRequest()
	} else if mode == "plan" {
		snap.PlanMode = true
	}
	return snap
}

func (s *Service) formatCaseTurnPermissionHeader(ctx context.Context, c *caseflow.Case, mode string, canWrite bool) string {
	caseID := ""
	if c != nil {
		caseID = c.ID
	}
	header := FormatTurnPermissionSnapshot(s.CaseTurnPermissionSnapshot(ctx, caseID, c, mode, canWrite))
	if mode == "execute" || mode == "consult" {
		header += "\n[검증 공간] 기준 비교는 변경 파일만 $NERV_VERIFY_DIR/base 아래에서 준비하고 쓰기용 Go 모듈 캐시는 GOMODCACHE=\"$NERV_VERIFY_GOMODCACHE\"로 지정하세요. 작업트리(dist 포함)에 기준본·캐시를 만들지 마세요. 검증 공간이 없거나 쓸 수 없으면 해당 검사의 중단 사유를 보고하세요."
	}
	return header
}
