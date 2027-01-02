package app

import (
	"context"
	"crypto/rand"
	"encoding/json"
	"errors"
	"fmt"
	"path/filepath"
	"sort"
	"strings"

	"github.com/sayaya1090/nerv/internal/core/caseflow"
	"github.com/sayaya1090/nerv/internal/core/ledger"
	"github.com/sayaya1090/nerv/internal/core/zone"
	"github.com/sayaya1090/nerv/internal/port"
)

const acceptDefect = "approve_defect"
const rejectDefect = "reject_defect"

type defectExpansion struct {
	*ProposalAudit
	Session  string                 `json:"assigned_session,omitempty"`
	Source   string                 `json:"source"`
	Decision string                 `json:"decision_id"`
	Request  caseflow.DefectRequest `json:"request"`
}

func (x defectExpansion) details() string {
	d := x.Request
	return fmt.Sprintf("## 승인된 수정 범위 · %s → %s · %s\n결함 %s · 경로 %s\n완료 기준 %s\n필수 검증 %s\n권한·운영·릴리즈 편입·검증 면제는 별도 승인 대상입니다.", x.Source, d.Target, x.Decision, d.Key, d.Paths, d.Criteria, d.Checks) + x.observations()
}

// Serialize the workspace-wide lookup and registration, including across CLI and web.
func (s *Service) withDefectLock(fn func() error) error {
	s.defectMu.Lock()
	defer s.defectMu.Unlock()
	if s.stateRoot == "" {
		return fn()
	}
	return withExclusiveFileLock(filepath.Join(s.stateRoot, "defects.lock"), fn)
}

func defectReviewScope(c *caseflow.Case) string {
	if c.ApprovedDefects == "" {
		return ""
	}
	return sha256Hex([]byte(c.ApprovedDefects))
}

func defectBudget(c *caseflow.Case) string {
	b, _ := json.Marshal([]any{c.WorkspaceID, c.ProjectID, c.Appetite.MaxMinutes, c.Appetite.MaxCostUSD})
	return sha256Hex(b)
}

func defectSnapshot(c *caseflow.Case) string {
	b, _ := json.Marshal([]any{legacyDefectSnapshot(c), c.Appetite.MaxMinutes, c.Appetite.MaxCostUSD, c.TargetBranch, c.AutoMergeOnVerify, c.ApprovedDefects})
	return sha256Hex(b)
}
func legacyDefectSnapshot(c *caseflow.Case) string {
	b, _ := json.Marshal([]any{c.ID, c.Zone, c.WorkspaceID, c.State, c.AssignedSeat, c.AssignedSession, c.TargetReleaseID, c.Goal, c.Details, c.ProjectID})
	return sha256Hex(b)
}

func (s *Service) defectEligible(c, source *caseflow.Case) bool {
	if c.WorkspaceID != source.WorkspaceID || c.Zone != source.Zone || c.Aborted || c.VerificationTarget != nil || c.RemoteHandoff != nil || s.GetCaseArchive(c.ID, c.Zone, c.Zone).Archived {
		return false
	}
	switch c.State {
	case caseflow.Investigating, caseflow.AtRisk, caseflow.Coordinating, caseflow.CellRunning:
		return true
	}
	return false
}

type defectReport struct {
	Key, Class, Target                         string
	Reproduction, Expected, Actual, Comparison string
	Paths, Reason, Criteria, Checks, Impact    string
	Blocking                                   *bool
}

// Retries are idempotent within a source. Other sources need their own decision.
func duplicateFinding(rows []DashboardRow, c, target *caseflow.Case, f defectReport) *caseflow.DecisionItem {
	var rejected *caseflow.DecisionItem
	for _, row := range rows {
		other := row.Case
		if other.ID != c.ID || other.Zone != c.Zone || other.WorkspaceID != c.WorkspaceID {
			continue
		}
		for _, old := range other.Decisions {
			d := old.Defect
			if d == nil || d.Key != f.Key || d.Workspace != c.WorkspaceID {
				continue
			}
			if d.Class != f.Class || old.BlockingCase != *f.Blocking || d.Actual != "" && (symptom(d.Actual) != symptom(f.Actual) || pathSet(d.Paths) != pathSet(f.Paths) || symptom(d.Checks) != symptom(f.Checks) || symptom(d.Expected) != symptom(f.Expected) || symptom(d.Reproduction) != symptom(f.Reproduction)) {
				continue
			}
			if approvedFinding(old) && d.Target != c.ID {
				finished := false
				for _, r := range rows {
					if r.Case.ID == d.Target && (r.Case.State == caseflow.Verified || r.Case.State == caseflow.Closed) {
						finished = true
					}
				}
				if finished {
					continue
				}
			}
			if !old.Resolved || approvedFinding(old) {
				return &old
			}
			if other.ID == c.ID && d.Class == f.Class && ((d.Create && f.Target == "new" && d.Snapshot == defectBudget(c)) || (target != nil && d.Target == target.ID && d.Snapshot == defectSnapshot(target))) {
				rejected = &old
			}
		}
	}
	return rejected
}

func (f defectReport) evidence(c, target *caseflow.Case, matches []string) []string {
	result := []string{
		"재현 " + f.Reproduction, "기대 " + f.Expected, "실제 " + f.Actual,
		"후보 대조 " + f.Comparison, "영향 경로 " + f.Paths, "선택 근거 " + f.Reason,
		"완료 기준 " + f.Criteria, "검증 " + f.Checks, "일정·권한·릴리즈 " + f.Impact,
		"검색 일치 " + strings.Join(matches, ", "),
		"보호 경로·운영·릴리즈 편입·검증 면제 권한은 부여하지 않습니다.",
	}
	if f.Class == "existing" {
		result = append(result, fmt.Sprintf("원본 %s · %s · 릴리즈 %s", c.ID, c.Goal, c.TargetReleaseID))
		if target != nil {
			result = append(result, fmt.Sprintf("대상 %s · %s · %s · 릴리즈 %s", target.ID, target.Goal, target.State, target.TargetReleaseID))
		}
	}
	return result
}

func (g *peerGroup) reportDefect(ctx context.Context, args json.RawMessage) (any, error) {
	s := g.svc
	var f defectReport
	if len(args) > 16384 || json.Unmarshal(args, &f) != nil || f.Blocking == nil {
		return nil, errors.New("invalid defect report")
	}
	if g.c.Zone == zone.Open && s.declass != nil && !s.declass.Scan(strings.Join([]string{f.Key, f.Reproduction, f.Expected, f.Actual, f.Comparison, f.Paths, f.Reason, f.Criteria, f.Checks, f.Impact}, "\n")).Passed {
		return nil, zone.ErrZoneWriteDownDenied
	}
	for _, v := range []*string{&f.Key, &f.Class, &f.Reproduction, &f.Expected, &f.Actual, &f.Comparison, &f.Paths, &f.Reason, &f.Criteria, &f.Checks, &f.Impact} {
		*v = s.redactObservabilityText(strings.Join(strings.Fields(*v), " "))
		if *v == "" || len(*v) > 2048 {
			return nil, errors.New("supply all observations, comparison and acceptance checks")
		}
	}
	f.Key = strings.ToLower(f.Key)
	if len(f.Key) > 160 || (f.Class != "existing" && f.Class != "unknown" && f.Class != "regression") {
		return nil, errors.New("invalid defect key or class")
	}
	var result map[string]any
	err := s.withDefectLock(func() error {
		c, evs, e := s.LoadCaseWithEvents(ctx, g.c.ID)
		if e != nil {
			return e
		}
		if c.AssignedSeat != g.owner.SeatID || c.Zone != g.owner.Zone || c.WorkspaceID != g.c.WorkspaceID {
			return errors.New("assignment changed")
		}
		rows, _, e := s.Dashboard(ctx)
		if e != nil {
			return e
		}
		var matches []string
		var target *caseflow.Case
		for _, row := range rows {
			other := row.Case
			if other.WorkspaceID != c.WorkspaceID || other.Zone != c.Zone {
				continue
			}
			if other.ID == f.Target {
				target = other
			}
			if strings.Contains(strings.ToLower(other.Goal+" "+other.Details), f.Key) {
				matches = append(matches, other.ID)
			}
		}
		if old := duplicateFinding(rows, c, target, f); old != nil {
			result = map[string]any{"decision_id": old.DecisionID, "source": old.CaseID, "target": old.Defect.Target, "status": "duplicate", "resolution": old.SelectedOption, "blocking": old.BlockingCase}

			return nil
		}
		if !s.defectEligible(c, c) {
			return errors.New("inactive source case")
		}
		issues, e := s.ListIssues(ctx, c.Zone)
		if e != nil {
			return e
		}
		for _, i := range issues {
			if i.WorkspaceID == c.WorkspaceID && i.Zone == c.Zone && strings.Contains(strings.ToLower(i.Title+" "+i.Body), f.Key) {
				matches = append(matches, i.IssueID)
			}
		}
		sort.Strings(matches)
		id := "dec_defect_" + rand.Text()
		d := &caseflow.DefectRequest{Key: f.Key, Class: f.Class, Workspace: c.WorkspaceID, Paths: f.Paths, Checks: f.Checks, Criteria: f.Criteria, Reproduction: f.Reproduction, Expected: f.Expected, Actual: f.Actual, Comparison: f.Comparison, Reason: f.Reason, Impact: f.Impact}
		action := "판단 보류 · 근거 보완"
		if f.Class == "regression" {
			action = "원 작업 회귀 수정"
		}
		if f.Class == "existing" {
			if f.Target == "new" {
				d.Create = true
				d.Target = "CASE-FIX-" + rand.Text()
				d.Snapshot = defectBudget(c)
				action = fmt.Sprintf("신규 수정 케이스 생성 (%d분, 비용 상한 %.2f, 릴리즈 미지정)", c.Appetite.MaxMinutes, c.Appetite.MaxCostUSD)
			} else {
				if target == nil || !s.defectEligible(target, c) {
					return errors.New("target case unavailable")
				}
				d.Target = target.ID
				action = "다른 케이스 범위 추가"
				if target.ID == c.ID {
					action = "현재 케이스 범위 확장"
				}
				d.Snapshot = defectSnapshot(target)
				if target.ID == c.ID && *f.Blocking && c.State == caseflow.AtRisk {
					snapshot := *target
					snapshot.State = caseflow.Investigating
					d.Snapshot = defectSnapshot(&snapshot)
				}
			}
		}
		if f.Class == "existing" {
			if label := s.groupFinding(rows, c, d, *f.Blocking); label != "" {
				action = label
			}
		}
		obs := f.evidence(c, target, matches)
		if d.Group != "" {
			obs = append(obs, d.Group, structureReview)
			if d.RelatedDecision != "" {
				obs = append(obs, "재사용 대상 "+d.Target+" · 최초 보고 "+d.RelatedSource+" · "+d.RelatedDecision)
			}
		}
		for i, line := range obs {
			obs[i] = s.redactObservabilityText(line)
		}
		card := caseflow.DecisionItem{
			DecisionID: id, CaseID: c.ID, Zone: c.Zone, Kind: caseflow.KindAgentClarify,
			RefID: c.AssignedSeat, RiskTier: caseflow.RiskMedium, Defect: d, BlockingCase: *f.Blocking,
			Headline:         fmt.Sprintf("%s · %s → %s · %s", action, c.ID, d.Target, d.Key),
			TriedAndEvidence: obs, BlockingImpact: fmt.Sprintf("원 작업 차단 %t · %s", *f.Blocking, f.Actual),
			SystemActions: []string{"defer"},
		}
		if d.Group != "" {
			card.BlockingImpact = d.Group + " · " + card.BlockingImpact
			if d.RelatedDecision != "" {
				card.BlockingImpact += " · 재사용 대상 " + d.Target
				// The inbox also uses this option for batch approvals. Never opt into priority.
				if d.Snapshot != "" {
					card.Recommendation = acceptDefect
				}
			}
		}
		result = map[string]any{"matches": matches, "blocking": *f.Blocking, "target": d.Target}
		typ := ledger.DecisionRequested
		if f.Class == "regression" || f.Class == "unknown" && !*f.Blocking {
			typ = ledger.DefectObserved
			result["status"] = "collect_evidence"
			if f.Class == "regression" {
				result["status"] = "fix_original_regression"
				result["blocking"] = false
			}
			for _, ev := range evs {
				var old caseflow.DecisionItem
				if ev.Type == typ && json.Unmarshal(ev.Data, &old) == nil && old.Defect != nil && *old.Defect == *d && strings.Join(old.TriedAndEvidence, "\n") == strings.Join(obs, "\n") {
					result["finding_id"] = old.DecisionID
					return nil
				}
			}
			result["finding_id"] = id
		} else {
			if f.Class == "existing" {
				card.Options = append(card.Options, caseflow.DecisionOption{OptionID: acceptDefect, Label: action, ExpectedOutcome: d.Target + " · " + d.Criteria})
				card.ApproveOptions = []string{acceptDefect}
				if *f.Blocking && (d.Create || d.RelatedDecision != "") {
					card.Options = append(card.Options, caseflow.DecisionOption{OptionID: priorityDefect, Label: action + " · 우선 배정", ExpectedOutcome: d.Target + " · 중복 실행 없이 담당 대기열 우선 등록, 릴리즈 편입 별도"})
					card.ApproveOptions = append(card.ApproveOptions, priorityDefect)
				}
				if d.SeparateID != "" {
					card.Options = append(card.Options, caseflow.DecisionOption{OptionID: separateDefect, Label: "별도 결함으로 분리", ExpectedOutcome: fmt.Sprintf("%s 신규 생성 · %d분, 비용 상한 %.2f, 릴리즈 미지정", d.SeparateID, c.Appetite.MaxMinutes, c.Appetite.MaxCostUSD)})
					card.ApproveOptions = append(card.ApproveOptions, separateDefect)
				}
			}
			card.Options = append(card.Options, caseflow.DecisionOption{OptionID: rejectDefect, Label: "범위 추가 반려", ExpectedOutcome: "기존 범위 유지 · 검증 면제 없음"})
			if e := caseflow.ValidateDecision(card); e != nil {
				return e
			}
			result["decision_id"] = id
			result["status"] = "pending"
			result["instruction"] = "Continue original scope only. Preserve separate edits outside submission."
			if *f.Blocking {
				result["instruction"] = "Stop this turn. Await operator review."
			}
		}
		raw, _ := json.Marshal(card)
		return s.appendCaseIfSeq(ctx, c.ID, evs[len(evs)-1].Seq, ledger.Event{CaseID: c.ID, Zone: c.Zone, Type: typ, Actor: ledger.Actor{Kind: "seat", ID: c.AssignedSeat}, Data: raw})
	})
	if err != nil {
		return nil, err
	}
	s.notifyRuntimeChange(g.c.Zone)
	return result, nil
}

// The target ledger is the durable receipt. If writing the Todo or the
// source resolution fails, the same approval resumes from that receipt.
func (s *Service) resolveDefect(ctx context.Context, source, id, option, verification, token string, override *CaseProposalOverride) error {
	override = override.Normalized()
	err := s.withDefectLock(func() error {
		c, evs, e := s.LoadCaseWithEvents(ctx, source)
		if e != nil {
			return e
		}
		card := c.Decisions[id]
		d := card.Defect
		if d == nil || d.Workspace != c.WorkspaceID || card.Zone != c.Zone {
			return errors.New("finding context changed")
		}
		if card.Resolved {
			if card.SelectedOption == option {
				return proposalRetry(evs, id, option, override)
			}
			return alreadyResolved()
		}
		approve := option == acceptDefect || option == priorityDefect || option == separateDefect
		if option != "defer" && option != rejectDefect && (!approve || !hasDecisionOption(card, option)) {
			return errors.New("invalid defect decision")
		}
		if d.SeparateID != "" {
			other := d.SeparateID
			if option == separateDefect {
				other = d.Target
				copy := *d
				copy.Target, copy.Create, copy.Snapshot = d.SeparateID, true, d.SeparateBudget
				d = &copy
			}
			if prior, log, err := s.LoadCaseWithEvents(ctx, other); err == nil {
				if other == card.Defect.SeparateID || hasExpansion(log, id) {
					return errors.New("scope already applied to " + prior.ID)
				}
			}
			if approve && option != separateDefect {
				origin, err := s.LoadCase(ctx, d.RelatedSource)
				if err != nil || origin.Zone != c.Zone || origin.WorkspaceID != c.WorkspaceID {
					return ErrDependencyScope
				}
				first := origin.Decisions[d.RelatedDecision]
				if !approvedFinding(first) || first.Defect == nil || first.Defect.Target != d.Target {
					return errors.New("최초 수정 건 승인 후 연결하거나 별도 분리하세요")
				}
			}
		}
		if option != acceptDefect && override != nil {
			return invalidProposal("proposal_override")
		}
		if err := s.validateProposalEdit(c, override); err != nil {
			return err
		}
		if override != nil && override.WorkspaceID != "" && override.WorkspaceID != c.WorkspaceID {
			return forbiddenProposal()
		}
		// Read the original receipt even when a partial apply changed eligibility.
		if option == acceptDefect && !d.Create && (d.Target == "" || override != nil && override.TargetCaseID != "" && override.TargetCaseID != d.Target) {
			resolved, err := s.defectDestination(ctx, c, card, override)
			if err != nil {
				return err
			}
			d = resolved
		} else if override != nil && override.TargetCaseID != "" && override.TargetCaseID != d.Target {
			return targetRequired(nil)
		}
		x := defectExpansion{Source: source, Decision: id, Request: *d}
		var target *caseflow.Case
		var history []ledger.Event
		applied := false
		if d.Target != "" {
			target, history, e = s.LoadCaseWithEvents(ctx, d.Target)
			if e != nil && !d.Create && (approve || d.SeparateID == "") {
				return targetRequired(s.proposalCandidates(ctx, c, card))
			}
			if target != nil {
				if target.WorkspaceID != c.WorkspaceID || target.Zone != c.Zone {
					return forbiddenProposal()
				}
				for _, ev := range history {
					if ev.Type == ledger.CaseScopeExpanded && ev.Actor.Kind == "manager" {
						var receipt defectExpansion
						if json.Unmarshal(ev.Data, &receipt) == nil && receipt.Source == source && receipt.Decision == id {
							applied = true
							x = receipt
						}
					}
					if d.Create && ev.Type == ledger.CaseOpened {
						var p caseOpenedPayload
						if json.Unmarshal(ev.Data, &p) == nil && p.ProposalAudit != nil && p.Decision == id {
							applied = true
							x.ProposalAudit = p.ProposalAudit
						} else if p.ProposalAudit == nil && target.Details == x.details() {
							applied = true
						}
					}
				}
				if d.Create && !applied {
					return alreadyResolved()
				}
			}
		}
		if applied && x.ProposalAudit != nil {
			if x.RequestHash != proposalHash(override) {
				return alreadyResolved()
			}
			x.Request.Criteria = x.Final.Criteria
			x.Request.Checks = x.Final.Checks
		}
		if card.RefID != c.AssignedSeat && !(applied && d.Target == source) {
			return forbiddenProposal()
		}
		if applied && !approve {
			return errors.New("scope already applied, retry approval to repair the source link")
		}
		if approve {
			if _, publishing := s.casePRPublishing.Load(d.Target); publishing {
				return errors.New("PR publication in progress")
			}
			if c.Aborted || c.State == caseflow.Closed || c.State == caseflow.Verified || s.GetCaseArchive(c.ID, c.Zone, c.Zone).Archived {
				return errors.New("source case unavailable")
			}
			if !applied {
				if d.Create {
					if d.Snapshot != defectBudget(c) || override != nil && override.ExpectedSnapshot != "" && override.ExpectedSnapshot != defectSnapshot(c) {
						expected := d.Snapshot
						if override != nil && override.ExpectedSnapshot != "" {
							expected = override.ExpectedSnapshot
						}
						if override == nil || !override.ConfirmDiff || expected != defectSnapshot(c) {
							return proposalChanged(c, evs, expected)
						}
					}
					target = &caseflow.Case{ID: d.Target, WorkspaceID: c.WorkspaceID, Zone: c.Zone, Goal: "결함 수정 · " + d.Key, ProjectID: c.ProjectID, Appetite: c.Appetite}
				} else {
					proposalTargetState(target, card)
					if !s.defectEligible(target, c) {
						return targetRequired(s.proposalCandidates(ctx, c, card))
					}
					if card.BlockingCase && target.ID != source {
						if err := s.defectEdge(ctx, c, target.ID, true); err != nil {
							return err
						}
					}
					expected := d.Snapshot
					if expected == "" && d.RelatedDecision != "" && override == nil {
						expected = defectSnapshot(target)
					}
					if override != nil && override.ExpectedSnapshot != "" {
						expected = override.ExpectedSnapshot
					}
					if expected != defectSnapshot(target) || expected != d.Snapshot && (override != nil && !override.ConfirmDiff) {
						if expected == defectSnapshot(target) {
							expected = d.Snapshot
						}
						return proposalChanged(target, history, expected)
					}
				}
				if err := s.applyDefectEdit(ctx, &x, target, override); err != nil {
					return err
				}
				v := x.Final
				if d.Create {
					target, e = s.OpenCaseWithOptions(ctx, OpenCaseOptions{ID: d.Target, Zone: c.Zone, WorkspaceID: c.WorkspaceID, ProjectID: v.ProjectID, Goal: v.Goal, Details: v.Details, AssignedSeat: v.AssignedSeat, MaxMinutes: v.MaxMinutes, MaxCostUSD: c.Appetite.MaxCostUSD, TargetBranch: v.TargetBranch, TargetReleaseID: v.TargetReleaseID, AutoMergeOnVerify: v.AutoMergeOnVerify, proposalAudit: x.ProposalAudit})
				} else {
					raw, _ := json.Marshal(x)
					ev := ledger.Event{Type: ledger.CaseScopeExpanded, CaseID: d.Target, Zone: c.Zone, Actor: ledger.Actor{Kind: "manager", ID: x.Approver}, Data: raw}
					seq := history[len(history)-1].Seq
					if target.TargetReleaseID != v.TargetReleaseID || target.AutoMergeOnVerify != v.AutoMergeOnVerify {
						_, e = s.editAssignmentWithScope(ctx, d.Target, v.TargetReleaseID, v.AutoMergeOnVerify, seq, &ev)
					} else {
						e = s.appendCaseIfSeq(ctx, d.Target, seq, ev)
					}
				}
				if errors.Is(e, port.ErrLedgerSeqConflict) && !d.Create {
					latest, stream, err := s.LoadCaseWithEvents(ctx, d.Target)
					if err != nil || latest.Zone != c.Zone || latest.WorkspaceID != c.WorkspaceID {
						return forbiddenProposal()
					}
					proposalTargetState(latest, card)
					return proposalChanged(latest, stream, defectSnapshot(target))
				}
				if e != nil {
					return e
				}
			} else if d.Create && target.TargetReleaseID != "" {
				if e = s.ensureCaseIncludedInRelease(ctx, target.TargetReleaseID, target.ID); e != nil {
					return e
				}
			}
			_, e = s.editCaseSteps(target.ID, target.Zone, func(plan []CaseStep) []CaseStep {
				stepID := "todo_" + id
				for _, st := range plan {
					if st.StepID == stepID {
						return plan
					}
				}
				return append(plan, CaseStep{StepID: stepID, Title: "승인 수정 · " + x.Request.Criteria, Detail: "검증 · " + x.Request.Checks + x.observations(), Status: CaseStepPending})
			})
			if e != nil {
				return e
			}
			if d.Target == source {
				c, evs, e = s.LoadCaseWithEvents(ctx, source)
				if e != nil {
					return e
				}
			}
		}
		if e = c.ResolveDecision(id, option, 0, 0); e != nil {
			return e
		}
		raw, _ := json.Marshal(decisionResolvedPayload{ProposalAudit: x.ProposalAudit, DecisionID: id, Action: option, SourceZone: c.Zone, EvidenceVerification: verification, EvidenceTokenSHA256: token})
		events := []ledger.Event{{Type: ledger.DecisionResolved, CaseID: source, Zone: c.Zone, Actor: ledger.Actor{Kind: "manager", ID: "local"}, Data: raw}}
		if card.BlockingCase && approve && d.Target != source {
			wait, err := s.linkDefect(ctx, c, d.Target, id, option == priorityDefect)
			if err != nil {
				return err
			}
			if c.State == caseflow.CellRunning {
				events = append(events, hillMoveEvent(c, c.State, caseflow.Investigating, 0, c.AssignedSeat, c.AssignedSession, "승인된 장애 수정 후 재검증 대기"))
			}
			events = append(events, dispatchEvent(c, wait))
		} else if card.BlockingCase && option != "defer" && (option == rejectDefect || d.Target != source) {
			// No automatic retry while the external failure still blocks the original.
			hold := caseflow.DecisionItem{DecisionID: "dec_recheck_" + id, CaseID: c.ID, Zone: c.Zone, Kind: caseflow.KindAgentClarify, BlockingCase: true, RefID: c.AssignedSeat, Headline: "차단 사유 해소 확인 · " + d.Key, BlockingImpact: card.BlockingImpact, TriedAndEvidence: card.TriedAndEvidence, Options: []caseflow.DecisionOption{{OptionID: "retry_after_fix", Label: "차단 해소 후 원 작업 재검증", ExpectedOutcome: "검증 면제 없이 재실행"}}, SystemActions: []string{"defer", "abort_case"}}
			raw, _ = json.Marshal(hold)
			events = append(events, ledger.Event{Type: ledger.DecisionRequested, CaseID: c.ID, Zone: c.Zone, Actor: ledger.Actor{Kind: "coordinator", ID: "nerv"}, Data: raw})
		}
		return s.appendCaseIfSeq(ctx, c.ID, evs[len(evs)-1].Seq, events...)
	})
	if err == nil {
		if c, e := s.LoadCase(ctx, source); e == nil {
			s.notifyRuntimeChange(c.Zone)
		}
	}
	return err
}
