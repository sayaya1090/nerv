package app

import (
	"context"
	"encoding/json"
	"fmt"
	"runtime"
	"time"

	"github.com/sayaya1090/nerv/internal/core/caseflow"
	"github.com/sayaya1090/nerv/internal/core/ledger"
	"github.com/sayaya1090/nerv/internal/port"
)

func completionTodoReason(step string, steps []CaseStep) string {
	// The active step itself is running until the coordinator accepts its result.
	if step != "" && step != "case_solve" && step != "uphill_consult" {
		for _, st := range steps {
			if st.StepID == step {
				return unfinishedTodoReason(st.Todos)
			}
		}
		return ""
	}
	return unfinishedTodoReason(steps)
}

func currentCriteria(plan []CaseStep, check *postMergeCheck) []CaseStep {
	if check == nil {
		return plan
	}
	copyCheck := *check
	copyCheck.Todos = nil
	return copyCheck.beforePR(plan)
}

// Exclusions, assignment and nested criteria are semantic. Display timestamps
// and progress are not. The unfinished-work gate runs before every lookup.
func assessmentCriteria(steps []CaseStep) []CaseStep {
	var out []CaseStep
	for _, st := range steps {
		st.UpdatedAt = ""
		if st.Status != CaseStepSkipped {
			st.Status = ""
		}
		st.Todos = assessmentCriteria(st.Todos)
		out = append(out, st)
	}
	return out
}

func approvalScope(c *caseflow.Case) map[string]caseflow.DecisionItem {
	scope := map[string]caseflow.DecisionItem{}
	for id, d := range c.Decisions {
		if d.Kind != caseflow.KindRetriesExhausted {
			scope[id] = d
		}
	}
	return scope
}

// Hash only confirmed inputs. Never key on speculative workspace state, or
// store raw prompts, credentials or reports in a completion receipt.
func (s *Service) assessmentFingerprint(ctx context.Context, provider port.JudgmentProvider, c *caseflow.Case, request, report string, steps, plan []CaseStep, changed bool, wf completionWorkflowContext) string {
	t, h := wf.turn, wf.history
	if h == nil || len(h.Evidence) == 0 || h.Current.Scope == "" || h.Current.Candidate == "" || h.Current.Revision == "" || t.seat == "" || t.session == "" || t.step == "" {
		return ""
	}
	last := h.Evidence[len(h.Evidence)-1]
	if last.ID == "" || last.Recheck != "" || last.Report == "" {
		return ""
	}
	judge, ok := provider.(interface{ CompletionPolicy() any })
	if !ok {
		return ""
	}
	policy := judge.CompletionPolicy()
	if policy == nil {
		return ""
	}
	r, err := s.worktreeRelease(ctx, c, t.cell.RepoID)
	if err != nil {
		return ""
	}
	if wf.PostMerge != nil {
		p := *wf.PostMerge
		p.Todos = assessmentCriteria(p.Todos)
		wf.PostMerge = &p
	}
	instruction, input := completionInput(c.Goal, request, report, assessmentCriteria(steps), changed, wf)
	raw, err := json.Marshal([]any{"completion-v2", runtime.GOOS, runtime.GOARCH, runtime.Version(), h.Current, last.ID, c.AssignedSeat, c.AssignedSession, instruction, input, assessmentCriteria(plan), c.ID, c.Zone, c.WorkspaceID, c.ProjectID, c.TargetReleaseID, c.TargetBranch, c.VerificationTarget, c.Repair, approvalScope(c), c.ProtectedPathsAllowed(), t.seat, t.session, t.step, t.cell.RepoID, t.cell.BaseSHA, wf.branch, r.ReleaseID, r.TargetRepoID, r.Policy, r.Deployment.Connector, r.Deployment.CandidateSHA, r.Deployment.Candidates, r.State, r.PRForbidden(), fmt.Sprintf("%T", judge), policy})
	if err != nil {
		return ""
	}
	return sha256Hex(raw)
}

func priorComplete(events []ledger.Event, c *caseflow.Case, t completionTurn, key string) (*completionAudit, string) {
	if key == "" {
		return nil, "unconfirmed_inputs"
	}
	var original string
	for i := len(events) - 1; i >= 0; i-- {
		ev := events[i]
		if ev.CaseID != c.ID || ev.Zone != c.Zone {
			continue
		}
		if ev.Type == ledger.CaseWorkspaceAssigned {
			break
		}
		if ev.Type != ledger.CaseRetryUpdated || ev.Actor.Kind != "coordinator" || ev.Actor.ID != "completion" {
			continue
		}
		var u retryUpdate
		if json.Unmarshal(ev.Data, &u) != nil || u.Completion == nil {
			return nil, "invalid_receipt"
		}
		a := u.Completion
		if a.Step != t.step || a.Seat != t.seat || a.Session != t.session {
			continue
		}
		if age := time.Since(ev.TS); age < 0 || age >= time.Hour || a.Digest == "" || a.Digest != a.digest() {
			return nil, "expired_or_invalid_receipt"
		}
		if a.ID == "" || a.Verdict != "complete" || a.WithoutHistory || a.Fingerprint != key {
			return nil, "verdict_or_inputs_changed"
		}
		if a.ReusedFrom != "" {
			if original != "" && a.ReusedFrom != original {
				return nil, "invalid_receipt"
			}
			original = a.ReusedFrom
			continue
		}
		if original != "" && original != a.ID {
			return nil, "invalid_receipt"
		}
		return a, "same_candidate_tree_evidence_criteria_approvals_policy"
	}
	return nil, "no_prior_assessment"
}

func (a completionAudit) digest() string {
	a.Digest = ""
	raw, err := json.Marshal(a)
	if err != nil {
		return ""
	}
	return sha256Hex(raw)
}
