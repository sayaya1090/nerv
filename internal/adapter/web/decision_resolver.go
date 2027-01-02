package web

import (
	"context"
	"errors"
	"strings"

	"github.com/sayaya1090/nerv/internal/core/caseflow"
)

// All kinds share the verified resolution, SSE and snapshot path. The zero
// handler needs no additional checks or side effects (e.g. deploy and waive).
type decisionResolveHandler struct {
	validate     func(*caseflow.DecisionItem, string) error
	dispatch     func(*Server, *caseflow.DecisionItem, string) bool
	afterResolve func(s *Server, ctx context.Context, card *caseflow.DecisionItem, option, targetSeat, targetSess string, resp map[string]any)
}

var decisionResolveHandlers = map[caseflow.DecisionKind]decisionResolveHandler{
	caseflow.KindCaseSplit: {dispatch: func(_ *Server, card *caseflow.DecisionItem, option string) bool {
		return !card.Resolved && (option == "approve_split" || option == "reject_split")
	}},
	caseflow.KindCasePropose:      {dispatch: dispatchOnOption("admit_case")},
	caseflow.KindRetriesExhausted: {dispatch: dispatchOnOption("retry_autonomous")},
	caseflow.KindBudgetTripped: {dispatch: func(_ *Server, card *caseflow.DecisionItem, option string) bool {
		return card.RefID == "autonomous_time" && isBudgetExtendOption(option)
	}},
	caseflow.KindProtectedPaths: {dispatch: func(_ *Server, card *caseflow.DecisionItem, option string) bool {
		return card.IsApprovalOption(option)
	}},
	caseflow.KindAgentClarify:         {dispatch: dispatchClarification},
	caseflow.KindDeclassify:           {validate: validateDeclassify, afterResolve: recordPublication},
	caseflow.KindReleaseFailureTriage: {afterResolve: executeFailureTriage},
}

func dispatchOnOption(want string) func(*Server, *caseflow.DecisionItem, string) bool {
	return func(_ *Server, _ *caseflow.DecisionItem, option string) bool { return option == want }
}

func dispatchClarification(s *Server, card *caseflow.DecisionItem, option string) bool {
	return option == "resume_autonomous" || (strings.HasPrefix(option, "answer_") &&
		card.NativeQuestion != nil && (card.NativeQuestion.NextTurn || !s.svc.HasLiveQuestion(card.DecisionID)))
}

func validateDeclassify(card *caseflow.DecisionItem, option string) error {
	if option == "custom_directive" {
		return errors.New("반출 승인 카드는 수기 지침으로 대체할 수 없습니다.")
	}
	if card.IsApprovalOption(option) && (card.Declassify == nil || card.Declassify.SourceSHA256 == "" || card.Declassify.PublicPayloadSHA256 == "") {
		return errors.New("원본과 개방 구역 게시본의 검토 해시가 필요합니다. 반출 승인을 다시 요청하세요.")
	}
	return nil
}

func recordPublication(_ *Server, _ context.Context, card *caseflow.DecisionItem, option, _, _ string, resp map[string]any) {
	if card.IsApprovalOption(option) {
		resp["published"] = true
		resp["published_uri"] = card.Declassify.TargetPublicURI
	}
}

func executeFailureTriage(s *Server, ctx context.Context, card *caseflow.DecisionItem, option, targetSeat, targetSess string, resp map[string]any) {
	triageRes, triageErr := s.svc.ExecuteReleaseFailureTriageAction(ctx, *card, option)
	if triageRes.ReleaseID != "" {
		resp["release_id"] = triageRes.ReleaseID
	}
	if triageRes.MilestoneID != "" {
		resp["milestone_id"] = triageRes.MilestoneID
	}
	if triageRes.CreatedCaseID != "" {
		resp["created_case_id"] = triageRes.CreatedCaseID
		if triageErr != nil {
			resp["action_error"] = triageErr.Error()
			return
		}
		if seatID, started := s.startAutoInvestigationWithTarget(triageRes.CreatedCaseID, targetSeat, targetSess); seatID != "" {
			resp["assigned_seat"] = seatID
			resp["auto_investigating"] = started
		}
	}
	if triageRes.VerificationCaseID != "" {
		resp["verification_case_id"] = triageRes.VerificationCaseID
	}
	if triageRes.Deduplicated && option == "rerun_milestone" {
		resp["action_error"] = "이미 처리한 재실행 요청입니다. 현재 검증 기록을 확인하세요."
	}
	if triageRes.RerunDispatched {
		resp["rerun_dispatched"] = true
		if triageRes.VerificationCaseID == "" && triageRes.ReleaseID != "" {
			s.watchReleaseTests(triageRes.ReleaseID)
		}
	}
	if triageErr != nil {
		resp["action_error"] = triageErr.Error()
		if option == "rerun_milestone" {
			resp["action_error"] = triageErr.Error() + " · 릴리즈에서 현재 후보와 보류 사유를 확인하고 원인을 해소한 뒤 해당 검증을 다시 실행하세요."
		}
	}
}
