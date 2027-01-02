package app

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"maps"
	"slices"
	"strings"

	"github.com/sayaya1090/nerv/internal/core/archetype"
	"github.com/sayaya1090/nerv/internal/core/caseflow"
	"github.com/sayaya1090/nerv/internal/core/delivery"
	"github.com/sayaya1090/nerv/internal/core/ledger"
	"github.com/sayaya1090/nerv/internal/core/workspace"
	"github.com/sayaya1090/nerv/internal/core/zone"
	"github.com/sayaya1090/nerv/internal/port"
)

// Never persist raw judge stderr, credentials or local paths in inbox evidence.
func proposalJudgeFailureReason(err error) string {
	msg := strings.ToLower(err.Error())
	switch {
	case errors.Is(err, fs.ErrPermission), strings.Contains(msg, "permission denied"), strings.Contains(msg, "operation not permitted"):
		return "판정 실행 권한 부족"
	case strings.Contains(msg, "cannot open session workspace"), strings.Contains(msg, "cannot resume bound"):
		return "판정 세션 준비 실패"
	case errors.Is(err, fs.ErrNotExist), strings.Contains(msg, "no such file or directory"), strings.Contains(msg, "(os error 2)"), strings.Contains(msg, "executable file not found"):
		return "판정 실행 파일 또는 작업 경로를 찾을 수 없음"
	case errors.Is(err, context.DeadlineExceeded):
		return "판정 시간 초과"
	default:
		return "판정 실행 또는 응답 검증 실패"
	}
}

// ProposeCaseForIssues creates a Triage-state Case Proposal (`KindCasePropose`) in the Manager Decision Inbox
// for one or more unlinked Issues so the operator can confirm Case creation with a single click (`admit_case`),
// merge into an active Case (`merge_case:<ID>`), or close as not needed (`close_wontfix`).
func (s *Service) ProposeCaseForIssues(ctx context.Context, issueIDs []string) (*caseflow.Case, *caseflow.DecisionItem, error) {
	return s.ProposeCaseForIssuesInWorkspace(ctx, issueIDs, "")
}

// ProposeCaseForIssuesInWorkspace behaves like ProposeCaseForIssues while honoring an explicit
// operator workspace context (`workspaceID`) when provided and valid.
func (s *Service) ProposeCaseForIssuesInWorkspace(ctx context.Context, issueIDs []string, workspaceID string) (*caseflow.Case, *caseflow.DecisionItem, error) {
	cleanIDs, err := normalizeIssueIDList(issueIDs)
	if err != nil {
		return nil, nil, err
	}
	slices.Sort(cleanIDs)

	s.proposalMu.Lock()
	defer s.proposalMu.Unlock()

	for attempt := 0; attempt < 8; attempt++ {
		allIssues, err := s.ListIssues(ctx, zone.Secure)
		if err != nil {
			return nil, nil, err
		}
		selected := make([]delivery.Issue, 0, len(cleanIDs))
		hasSecureIssue := false
		for _, id := range cleanIDs {
			iss, exists := allIssues[id]
			if !exists {
				return nil, nil, fmt.Errorf("%w: %q", ErrIssueNotFound, id)
			}
			if strings.TrimSpace(iss.ActiveCaseID) != "" {
				return nil, nil, fmt.Errorf("%w: %s is already linked to case %s", ErrIssueAlreadyAssigned, iss.IssueID, iss.ActiveCaseID)
			}
			if !issueEligibleForProposal(iss) || s.pendingSplitIssue(ctx, iss) {
				return nil, nil, fmt.Errorf("%w: %s (status=%s)", ErrIssueAlreadyFinalized, iss.IssueID, iss.Status)
			}
			if iss.Zone == zone.Secure {
				hasSecureIssue = true
			}
			selected = append(selected, iss)
		}

		var resolvedWS string
		if explicitWS := strings.TrimSpace(workspaceID); explicitWS != "" {
			if _, ok := s.Workspace(explicitWS); !ok {
				return nil, nil, errors.New("unknown workspace")
			}
			for _, iss := range selected {
				if owner := strings.TrimSpace(iss.WorkspaceID); owner != "" && owner != explicitWS {
					return nil, nil, zone.ErrZoneReadDenied
				}
			}
			resolvedWS = explicitWS
		}
		if resolvedWS == "" {
			wsConsistent := true
			for _, iss := range selected {
				w := s.ResolveIssueWorkspaceID(iss)
				if w == "" {
					wsConsistent = false
					break
				}
				if resolvedWS == "" {
					resolvedWS = w
				} else if resolvedWS != w {
					wsConsistent = false
					break
				}
			}
			if !wsConsistent {
				resolvedWS = ""
			}
		}

		seats, err := s.ListSeats(ctx, zone.Secure)
		if err != nil {
			return nil, nil, err
		}
		if resolvedWS == "" && s.HasWorkspaces() {
			clear(seats)
		} else if resolvedWS != "" {
			if ws, ok := s.Workspace(resolvedWS); !ok {
				return nil, nil, errors.New("workspace unavailable")
			} else {
				maps.DeleteFunc(seats, func(id string, _ archetype.Seat) bool {
					return !slices.Contains(ws.Seats, id)
				})
			}
		}
		targetZone, _ := chooseProposalZoneAndSeat(selected, hasSecureIssue, seats, s.checkZoneAllowedByTier(zone.Open) == nil)
		if err := s.checkZoneAllowedByTier(targetZone); err != nil {
			return nil, nil, err
		}

		caseIDs, err := s.store.ListCases(ctx)
		if err != nil {
			return nil, nil, err
		}
		existingCaseIDs := make(map[string]bool, len(caseIDs))
		var activeMergeCandidates []*caseflow.Case
		for _, cid := range caseIDs {
			existingCaseIDs[strings.ToUpper(cid)] = true
			c, lErr := s.LoadCase(ctx, cid)
			if lErr != nil || c == nil {
				continue
			}
			// Idempotent return if an unresolved proposal already covers the exact same issue set.
			for _, dec := range c.Decisions {
				if !dec.Resolved && dec.Kind == caseflow.KindCasePropose && dec.CaseProposal != nil {
					prevIDs := slices.Clone(dec.CaseProposal.IssueIDs)
					slices.Sort(prevIDs)
					if slices.Equal(prevIDs, cleanIDs) {
						if !zone.CanFlowDirect(c.Zone, targetZone) || (s.HasWorkspaces() && c.WorkspaceID != resolvedWS) {
							return nil, nil, zone.ErrZoneReadDenied
						}
						decCopy := dec
						return c, &decCopy, nil
					}
				}
			}
			// P1-3: Only offer merge candidates whose Zone is visible to `targetZone` (never leaking secure Case IDs onto open cards!)
			// AND into which all selected issues can flow directly.
			if !c.Aborted && c.State != caseflow.Closed && c.State != caseflow.Verified && c.State != caseflow.Triage &&
				zone.CanFlowDirect(c.Zone, targetZone) &&
				(!s.HasWorkspaces() || c.WorkspaceID == resolvedWS) {
				canMergeAll := true
				for _, iss := range selected {
					if !zone.CanFlowDirect(iss.Zone, c.Zone) {
						canMergeAll = false
						break
					}
				}
				if canMergeAll {
					activeMergeCandidates = append(activeMergeCandidates, c)
				}
			}
		}

		caseID := deriveProposedCaseID(selected, existingCaseIDs)
		primary := selected[0]
		var goal string
		var headline string
		if len(selected) == 1 {
			goal = strings.TrimSpace(primary.Title)
			headline = fmt.Sprintf("케이스 제안: %s (%s)", primary.Title, primary.IssueID)
		} else {
			goal = fmt.Sprintf("%s 외 %d건 통합 대응", strings.TrimSpace(primary.Title), len(selected)-1)
			headline = fmt.Sprintf("케이스 제안: %s 외 %d건 (%s)", primary.Title, len(selected)-1, strings.Join(cleanIDs, ", "))
		}

		var issueTexts []string
		for _, iss := range selected {
			txt := iss.Title + "\n" + iss.Body
			if ct := issueCommentsText(iss.Comments); ct != "" {
				txt += "\n" + ct
			}
			issueTexts = append(issueTexts, txt)
		}
		issueContext := strings.Join(issueTexts, "\n\n")
		audit, err := s.recommendedSeat(ctx, targetZone, issueContext, issueRequirement(selected), extractRepoHintFromIssues(selected), seats)
		if err != nil {
			return nil, nil, err
		}
		maxMinutes, maxCostUSD := defaultAppetiteForSeverity(selected)
		c, err := caseflow.New(caseID, goal, targetZone, maxMinutes, maxCostUSD)
		if err != nil {
			return nil, nil, err
		}
		c.SeatRecommendation = audit
		suggestedSeat := audit.Selected
		c.ExternalRef = strings.TrimSpace(primary.ExternalRef)
		c.ExternalURL = strings.TrimSpace(primary.ExternalURL)
		if resolvedWS != "" {
			c.WorkspaceID = resolvedWS
		}
		if suggestedSeat != "" {
			c.AssignedSeat = suggestedSeat
			c.AssignedSession = s.preferredCaseSession(ctx, c, seats[suggestedSeat])
		}
		var mergedPRs []string
		var mergedPRURLs map[string]string
		for _, iss := range selected {
			mergedPRs = mergeUniqueStrings(mergedPRs, iss.ExternalPRRefs)
			mergedPRURLs = mergePRURLMap(mergedPRURLs, mergedPRs, iss.ExternalPRURLs)
		}
		c.ExternalPRRefs = mergedPRs
		c.ExternalPRURLs = mergedPRURLs

		evidence := []string{fmt.Sprintf("담당자 추천 · 필수 능력 %s · %s · %s", audit.Required, audit.Path, audit.Reason)}
		for _, iss := range selected {
			refSuffix := ""
			if strings.TrimSpace(iss.ExternalRef) != "" {
				refSuffix = " [" + strings.TrimSpace(iss.ExternalRef) + "]"
			}
			evidence = append(evidence, fmt.Sprintf("유입 이슈 %s (%s/%s): %s%s", iss.IssueID, iss.Severity, iss.Kind, iss.Title, refSuffix))
		}
		evidence = append(evidence, fmt.Sprintf("제안 케이스: %s (보안 구역: %s, 시간 한도 %d분, 비용 한도 $%.2f)", caseID, targetZone, maxMinutes, maxCostUSD))
		if suggestedSeat != "" {
			if st, ok := seats[suggestedSeat]; ok {
				evidence = append(evidence, fmt.Sprintf("추천 담당 에이전트: %s (%s / %s)", st.SeatID, st.ArchetypeID, st.Delegate))
			} else {
				evidence = append(evidence, fmt.Sprintf("추천 담당 에이전트: %s", suggestedSeat))
			}
		}

		admitOutcome := fmt.Sprintf("%s 케이스를 개설하고 연결 이슈 %d건 조사를 시작합니다", caseID, len(selected))
		if suggestedSeat != "" {
			admitOutcome = fmt.Sprintf("%s 케이스를 개설해 %s 에이전트(세션 %s)에게 자동 배속하고 연결 이슈 %d건 조사를 시작합니다",
				caseID, suggestedSeat, c.AssignedSession, len(selected))
		}
		if suggestedSeat == "" {
			admitOutcome = "케이스 개설 후 담당자 선택 필요 · " + audit.Reason
		}
		options := []caseflow.DecisionOption{
			{
				OptionID:        "admit_case",
				Label:           "(권장) 제안된 케이스 생성 확인",
				ExpectedOutcome: admitOutcome,
				Risk:            "실제 코드 변경 전 별도 실행 계획 승인 단계를 거칩니다",
			},
		}
		slices.SortFunc(activeMergeCandidates, func(a, b *caseflow.Case) int {
			return strings.Compare(a.ID, b.ID)
		})
		recommendation := "admit_case"
		if j := s.judgeFor(targetZone); j != nil && len(activeMergeCandidates) > 0 {
			candidates := map[string]string{}
			byID := map[string]*caseflow.Case{}
			for _, candidate := range activeMergeCandidates {
				candidates[candidate.ID] = candidate.Goal + "\n" + candidate.Details
				byID[candidate.ID] = candidate
			}
			ranking, err := judgeRanking(ctx, j, "Identify up to two existing cases that address the same issue. Return an empty ids array if none match.", issueContext, candidates, 2)
			activeMergeCandidates = nil
			if err != nil {
				if ctx.Err() != nil {
					return nil, nil, ctx.Err()
				}
				if errors.Is(err, zone.ErrZoneReadDenied) || errors.Is(err, zone.ErrZoneWriteDownDenied) {
					return nil, nil, err
				}
				headline = "[중복 미확인] " + headline
				evidence = append(evidence, "중복 미확인 · "+proposalJudgeFailureReason(err)+". 승인 전에 기존 케이스를 확인하세요.")
				options[0].Label = "중복 검토 후 케이스 생성 확인"
				recommendation = ""
			} else {
				for _, id := range ranking.IDs {
					activeMergeCandidates = append(activeMergeCandidates, byID[id])
				}
				evidence = append(evidence, ranking.Reason)
			}
		}
		if len(activeMergeCandidates) > 2 {
			activeMergeCandidates = activeMergeCandidates[:2]
		}
		for _, ac := range activeMergeCandidates {
			options = append(options, caseflow.DecisionOption{
				OptionID:        "merge_case:" + ac.ID,
				Label:           fmt.Sprintf("기존 케이스(%s)에 연결", ac.ID),
				ExpectedOutcome: fmt.Sprintf("새 케이스를 만들지 않고 %s 케이스에 이슈를 묶습니다", ac.ID),
				Risk:            "기존 케이스의 조사 및 실행 범위가 넓어질 수 있습니다",
			})
		}
		options = append(options, caseflow.DecisionOption{
			OptionID:        "close_wontfix",
			Label:           "케이스 불필요 - 이슈 종결",
			ExpectedOutcome: "케이스 개설 없이 해당 이슈를 불필요(wontfix) 상태로 종결합니다",
			Risk:            "외부 트래커 이슈는 자동으로 닫지 않습니다",
		})

		decID := "dec_propose_" + sanitizeProposalToken(strings.ToLower(caseID))
		dec := caseflow.DecisionItem{
			DecisionID:       decID,
			Zone:             targetZone,
			RefID:            strings.Join(cleanIDs, ","),
			CaseID:           caseID,
			Kind:             caseflow.KindCasePropose,
			RiskTier:         caseflow.RiskLow,
			BlockingCase:     false,
			CaseProposal:     &caseflow.CaseProposalSpec{IssueIDs: cleanIDs, SuggestedSeat: suggestedSeat},
			Headline:         headline,
			BlockingImpact:   "확인 전까지 에이전트가 케이스 조사를 시작하지 않고 대기합니다",
			TriedAndEvidence: evidence,
			Options:          options,
			ApproveOptions:   []string{"admit_case"},
			SystemActions:    []string{"defer", "abort_case"},
			Recommendation:   recommendation,
		}
		if err := c.RequestDecision(dec); err != nil {
			return nil, nil, err
		}

		openData, err := json.Marshal(caseOpenedPayload{
			SeatRecommendation: audit,
			WorkspaceID:        c.WorkspaceID,
			Goal:               c.Goal,
			AssignedSeat:       c.AssignedSeat,
			AssignedSession:    c.AssignedSession,
			ExternalRef:        c.ExternalRef,
			ExternalURL:        c.ExternalURL,
			ExternalPRRefs:     c.ExternalPRRefs,
			ExternalPRURLs:     c.ExternalPRURLs,
			Zone:               c.Zone,
			MaxMinutes:         maxMinutes,
			MaxCostUSD:         maxCostUSD,
		})
		if err != nil {
			return nil, nil, err
		}
		decData, err := json.Marshal(c.Decisions[decID])
		if err != nil {
			return nil, nil, err
		}
		if err := s.commitIssueProposal(ctx, cleanIDs, caseID,
			caseOpenedEvent(c, ledger.Actor{Kind: "coordinator", ID: "nerv"}, openData),
			ledger.Event{Type: ledger.DecisionRequested, CaseID: caseID, Zone: targetZone, Actor: ledger.Actor{Kind: "coordinator", ID: "nerv"}, Data: decData},
		); err != nil {
			if errors.Is(err, port.ErrLedgerSeqConflict) {
				continue
			}
			return nil, nil, err
		}
		savedDec := c.Decisions[decID]
		return c, &savedDec, nil
	}
	return nil, nil, fmt.Errorf("%w: concurrent case proposal allocation exhausted retries", port.ErrLedgerSeqConflict)
}

// Recheck after recommendation/judging, which can overlap a connector sync.
func (s *Service) commitIssueProposal(ctx context.Context, ids []string, caseID string, events ...ledger.Event) error {
	s.issueProposalMu.Lock()
	defer s.issueProposalMu.Unlock()
	issues, err := s.ListIssues(ctx, zone.Secure)
	if err != nil {
		return err
	}
	for _, id := range ids {
		if !issueEligibleForProposal(issues[id]) || s.pendingSplitIssue(ctx, issues[id]) {
			return fmt.Errorf("%w: %s", ErrIssueAlreadyFinalized, id)
		}
	}
	return s.appendCaseIfSeq(ctx, caseID, 0, events...)
}

// issueEligibleForProposal distinguishes an issue with linked PRs from the
// tracking record whose own external identity is a PR.
func issueEligibleForProposal(iss delivery.Issue) bool {
	return strings.TrimSpace(iss.ActiveCaseID) == "" &&
		(iss.Status == delivery.IssueOpen || iss.Status == delivery.IssueTriaged) &&
		!isStandalonePREnvelope(iss)
}

// A routine proposal or a partially completed admission may already own its issue.
func proposalAssignableTo(iss delivery.Issue, target string) bool {
	return issueEligibleForProposal(iss) || (target != "" && iss.ActiveCaseID == target &&
		iss.Status == delivery.IssueInCase && !isStandalonePREnvelope(iss))
}

// ProposeCasesForUnlinkedIssues scans all open/triaged Issues without an ActiveCaseID and generates
// individual Case Proposals (`KindCasePropose`) for any Issue that has not yet had a proposal requested.
func (s *Service) ProposeCasesForUnlinkedIssues(ctx context.Context) ([]string, error) {
	return s.proposeUnlinkedIssues(ctx, zone.Secure, nil)
}

// ProposeWorkspaceIssues applies the same duplicate and eligibility rules as scheduled sync.
func (s *Service) ProposeWorkspaceIssues(ctx context.Context, z zone.Zone, ws workspace.Workspace) ([]string, error) {
	return s.proposeUnlinkedIssues(ctx, z, &ws)
}

func (s *Service) proposeUnlinkedIssues(ctx context.Context, z zone.Zone, ws *workspace.Workspace) ([]string, error) {
	alreadyProposed, err := s.proposedIssueIDSet(ctx)
	if err != nil {
		return nil, err
	}
	allIssues, err := s.ListIssues(ctx, z)
	if err != nil {
		return nil, err
	}
	var workspaceID string
	if ws != nil {
		workspaceID = ws.ID
	}
	ids := make([]string, 0, len(allIssues))
	for id, iss := range allIssues {
		if !issueEligibleForProposal(iss) || s.pendingSplitIssue(ctx, iss) || alreadyProposed[id] || (ws != nil && !s.IssueBelongsToWorkspace(iss, *ws)) {
			continue
		}
		ids = append(ids, id)
	}
	slices.Sort(ids)

	var createdCaseIDs []string
	var firstErr error
	for _, id := range ids {
		c, _, pErr := s.ProposeCaseForIssuesInWorkspace(ctx, []string{id}, workspaceID)
		if pErr != nil {
			if firstErr == nil {
				firstErr = pErr
			}
			continue
		}
		if c != nil {
			createdCaseIDs = append(createdCaseIDs, c.ID)
		}
	}
	return createdCaseIDs, firstErr
}

// Retire only untouched proposal shells. Never abort an accepted, archived,
// or otherwise active case, and never mark the source issue as wontfix.
func (s *Service) invalidateSyncedProposals(ctx context.Context, issues map[string]delivery.Issue, connector string, z zone.Zone) error {
	stale := make(map[string]bool)
	for id, iss := range issues {
		if iss.Zone == z && iss.SourceConnector == connector && iss.ActiveCaseID == "" && !issueEligibleForProposal(iss) {
			stale[id] = true
		}
	}
	if len(stale) == 0 {
		return nil
	}
	ids, err := s.store.ListCases(ctx)
	if err != nil {
		return err
	}
	for _, id := range ids {
		c, err := s.LoadCase(ctx, id)
		if err != nil {
			return err
		}
		if c.State != caseflow.Triage || c.Aborted || len(c.Decisions) != 1 {
			continue
		}
		for _, d := range c.Decisions {
			if d.Resolved || d.Kind != caseflow.KindCasePropose || d.CaseProposal == nil ||
				!slices.ContainsFunc(d.CaseProposal.IssueIDs, func(i string) bool { return stale[i] }) ||
				s.GetCaseArchive(id, zone.Secure, c.Zone).Archived {
				continue
			}
			current, events, err := s.LoadCaseWithEvents(ctx, id)
			if err != nil {
				return err
			}
			latest, ok := current.Decisions[d.DecisionID]
			if len(events) == 0 || current.State != caseflow.Triage || current.Aborted || len(current.Decisions) != 1 || !ok || latest.Resolved {
				continue
			}
			data, err := json.Marshal(decisionResolvedPayload{DecisionID: d.DecisionID, Action: "abort_case", SourceZone: c.Zone, CorrectionNote: "external source no longer eligible for case proposal"})
			if err != nil {
				return err
			}
			if err := s.appendCaseIfSeq(ctx, id, events[len(events)-1].Seq, ledger.Event{
				Type: ledger.DecisionResolved, CaseID: id, Zone: c.Zone,
				Actor: ledger.Actor{Kind: "coordinator", ID: "issue-sync"}, Data: data,
			}); err != nil {
				return err
			}
		}
	}
	return nil
}

func isStandalonePREnvelope(iss delivery.Issue) bool {
	ext := strings.TrimSpace(iss.ExternalRef)
	if ext == "" {
		return false
	}
	return slices.Contains(iss.ExternalPRRefs, ext)
}

func (s *Service) autoProposeIssueIfEligible(ctx context.Context, issueID string) {
	if !s.AutoProposeCasesEnabled() {
		return
	}
	clean := strings.TrimSpace(issueID)
	if clean == "" {
		return
	}
	allIssues, iErr := s.ListIssues(ctx, zone.Secure)
	if iErr != nil {
		return
	}
	iss, ok := allIssues[clean]
	if !ok || !issueEligibleForProposal(iss) {
		return
	}
	alreadyProposed, err := s.proposedIssueIDSet(ctx)
	if err != nil || alreadyProposed[clean] {
		return
	}
	_, _, _ = s.ProposeCaseForIssues(ctx, []string{clean})
}

func (s *Service) proposedIssueIDSet(ctx context.Context) (map[string]bool, error) {
	caseIDs, err := s.store.ListCases(ctx)
	if err != nil {
		return nil, err
	}
	seen := make(map[string]bool)
	for _, cid := range caseIDs {
		c, lErr := s.LoadCase(ctx, cid)
		if lErr != nil || c == nil {
			continue
		}
		for _, dec := range c.Decisions {
			if dec.Kind == caseflow.KindCasePropose && dec.CaseProposal != nil {
				for _, iid := range dec.CaseProposal.IssueIDs {
					seen[strings.TrimSpace(iid)] = true
				}
			}
		}
	}
	return seen, nil
}

// RecommendSeatForCase chooses an eligible seat (and its canonical session) for a case
// strictly within the case's workspace (when scoped) and security zone.
func (s *Service) RecommendSeatForCase(ctx context.Context, c *caseflow.Case) (string, string, error) {
	if c == nil {
		return "", "", nil
	}
	audit, err := s.refreshRecommendation(ctx, c)
	if err != nil {
		return "", "", err
	}
	seatID := audit.Selected
	if seatID == "" {
		return "", "", errors.New(audit.Reason)
	}
	seats, err := s.caseSeats(ctx, c)
	if err != nil {
		return "", "", err
	}
	st, ok := seats[seatID]
	if !ok {
		return "", "", nil
	}
	return seatID, s.preferredCaseSession(ctx, c, st), nil
}

func chooseProposalZoneAndSeat(issues []delivery.Issue, hasSecureIssue bool, seats map[string]archetype.Seat, openAllowed bool) (zone.Zone, string) {
	repoHint := extractRepoHintFromIssues(issues)
	pickBestSeat := func(z zone.Zone) (string, int) {
		bestID := ""
		bestScore := -1
		ids := make([]string, 0, len(seats))
		for id := range seats {
			ids = append(ids, id)
		}
		slices.Sort(ids)
		for _, id := range ids {
			st := seats[id]
			if st.Zone != z {
				continue
			}
			score := 1
			if st.ArchetypeID == archetype.BackendDev || st.ArchetypeID == archetype.FrontendDev || st.ArchetypeID == archetype.SREOps || st.ArchetypeID == archetype.Architect {
				score += 2
			}
			if repoHint != "" {
				if strings.EqualFold(strings.TrimSpace(st.RepoID), repoHint) {
					score += 20
				} else if strings.Contains(strings.ToLower(st.SeatID), repoHint) || strings.Contains(strings.ToLower(st.RepoID), repoHint) {
					score += 10
				}
			}
			if score > bestScore {
				bestScore = score
				bestID = st.SeatID
			}
		}
		return bestID, bestScore
	}

	if hasSecureIssue || !openAllowed {
		seatID, _ := pickBestSeat(zone.Secure)
		return zone.Secure, seatID
	}

	secSeat, secScore := pickBestSeat(zone.Secure)
	openSeat, openScore := pickBestSeat(zone.Open)
	if openSeat != "" && (secSeat == "" || openScore > secScore) {
		return zone.Open, openSeat
	}
	return zone.Secure, secSeat
}

func extractRepoHintFromIssues(issues []delivery.Issue) string {
	for _, iss := range issues {
		ref := strings.TrimSpace(iss.ExternalRef)
		if ref == "" {
			continue
		}
		// e.g. "github:sayaya1090/nerv#42" -> "nerv", "jira:ORD-42" -> "ord"
		_, rest, hasColon := strings.Cut(ref, ":")
		if !hasColon {
			rest = ref
		}
		beforeHash, _, _ := strings.Cut(rest, "#")
		if idx := strings.LastIndex(beforeHash, "/"); idx >= 0 && idx+1 < len(beforeHash) {
			return strings.ToLower(strings.TrimSpace(beforeHash[idx+1:]))
		}
		if idx := strings.Index(beforeHash, "-"); idx > 0 {
			return strings.ToLower(strings.TrimSpace(beforeHash[:idx]))
		}
	}
	return ""
}

func defaultAppetiteForSeverity(issues []delivery.Issue) (int, float64) {
	for _, iss := range issues {
		if iss.Severity == delivery.SeverityCritical {
			return 60, 3.0
		}
	}
	return 45, 2.0
}

func deriveProposedCaseID(issues []delivery.Issue, existingUpper map[string]bool) string {
	base := ""
	if len(issues) > 0 {
		ref := strings.TrimSpace(issues[0].ExternalRef)
		if ref != "" {
			_, rest, hasColon := strings.Cut(ref, ":")
			if !hasColon {
				rest = ref
			}
			beforeHash, afterHash, hasHash := strings.Cut(rest, "#")
			slug := beforeHash
			if idx := strings.LastIndex(beforeHash, "/"); idx >= 0 && idx+1 < len(beforeHash) {
				slug = beforeHash[idx+1:]
			}
			cleanSlug := strings.ToUpper(sanitizeProposalToken(slug))
			if len(cleanSlug) > 12 {
				cleanSlug = strings.Trim(cleanSlug[:12], "-")
			}
			cleanNum := strings.ToUpper(sanitizeProposalToken(afterHash))
			if hasHash && cleanSlug != "" && cleanNum != "" {
				base = fmt.Sprintf("CASE-%s-%s", cleanSlug, cleanNum)
			} else if cleanSlug != "" {
				base = "CASE-" + cleanSlug
			}
		}
		if base == "" {
			cleanIss := strings.ToUpper(sanitizeProposalToken(strings.TrimPrefix(strings.ToUpper(issues[0].IssueID), "ISS-")))
			if len(cleanIss) > 14 {
				cleanIss = strings.Trim(cleanIss[:14], "-")
			}
			if cleanIss != "" {
				base = "CASE-" + cleanIss
			}
		}
	}
	if base == "" {
		base = "CASE-PROPOSAL"
	}
	if !existingUpper[strings.ToUpper(base)] {
		return base
	}
	for seq := 2; seq < 1000; seq++ {
		cand := fmt.Sprintf("%s-%d", base, seq)
		if !existingUpper[strings.ToUpper(cand)] {
			return cand
		}
	}
	return fmt.Sprintf("%s-%s", base, shortRefDigest(base))
}

func sanitizeProposalToken(raw string) string {
	var b strings.Builder
	lastSep := false
	for _, r := range raw {
		switch {
		case (r >= 'a' && r <= 'z') || (r >= 'A' && r <= 'Z') || (r >= '0' && r <= '9'):
			b.WriteRune(r)
			lastSep = false
		default:
			if b.Len() > 0 && !lastSep {
				b.WriteByte('-')
				lastSep = true
			}
		}
	}
	out := strings.Trim(b.String(), "-")
	if out == "" {
		return "item"
	}
	return out
}

func (s *Service) validateCaseProposalIssuesAssignable(ctx context.Context, decItem caseflow.DecisionItem, targetCaseID string, targetZone zone.Zone) ([]string, error) {
	if decItem.Kind != caseflow.KindCasePropose || decItem.CaseProposal == nil {
		return nil, errors.New("not a case_propose decision")
	}
	if err := s.checkZoneAllowedByTier(targetZone); err != nil {
		return nil, err
	}
	allIssues, err := s.ListIssues(ctx, zone.Secure)
	if err != nil {
		return nil, err
	}
	var assignable []string
	for _, rawID := range decItem.CaseProposal.IssueIDs {
		id := strings.TrimSpace(rawID)
		if id == "" {
			continue
		}
		iss, exists := allIssues[id]
		if !exists {
			return nil, fmt.Errorf("%w: %q", ErrIssueNotFound, id)
		}
		if !zone.CanFlowDirect(iss.Zone, targetZone) {
			return nil, fmt.Errorf("%w: cannot assign %s issue %s to %s case %s",
				zone.ErrZoneWriteDownDenied, iss.Zone, iss.IssueID, targetZone, targetCaseID)
		}
		if active := strings.TrimSpace(iss.ActiveCaseID); active != "" && active != targetCaseID {
			return nil, fmt.Errorf("%w: %s is already assigned to case %s", ErrIssueAlreadyAssigned, iss.IssueID, active)
		}
		if !proposalAssignableTo(iss, targetCaseID) {
			return nil, fmt.Errorf("%w: %s (status=%s)", ErrIssueAlreadyFinalized, id, iss.Status)
		}
		assignable = append(assignable, id)
	}
	if len(assignable) == 0 {
		return nil, fmt.Errorf("%w: proposed issues already finalized", ErrIssueAlreadyFinalized)
	}
	return assignable, nil
}

func (s *Service) validateCaseProposalAdmit(ctx context.Context, c *caseflow.Case, decItem caseflow.DecisionItem) ([]string, error) {
	if decItem.CaseProposal != nil && len(decItem.CaseProposal.IssueIDs) == 0 && strings.TrimSpace(decItem.CaseProposal.SourceRoutineID) != "" {
		if err := s.checkZoneAllowedByTier(c.Zone); err != nil {
			return nil, err
		}
		return nil, nil
	}
	return s.validateCaseProposalIssuesAssignable(ctx, decItem, c.ID, c.Zone)
}

func (s *Service) validateCaseProposalMerge(ctx context.Context, decItem caseflow.DecisionItem, targetCaseID string) ([]string, error) {
	cleanTarget := strings.TrimSpace(targetCaseID)
	if cleanTarget == "" {
		return nil, errors.New("missing target case_id in merge_case option")
	}
	targetCase, err := s.LoadCase(ctx, cleanTarget)
	if err != nil {
		return nil, err
	}
	if targetCase.Aborted || targetCase.State == caseflow.Closed {
		return nil, fmt.Errorf("cannot assign issues onto closed or aborted case %q (state=%s)", targetCase.ID, targetCase.State)
	}
	return s.validateCaseProposalIssuesAssignable(ctx, decItem, targetCase.ID, targetCase.Zone)
}

func (s *Service) applyCaseProposalResolution(ctx context.Context, c *caseflow.Case, decItem caseflow.DecisionItem, option string) error {
	if decItem.Kind != caseflow.KindCasePropose || decItem.CaseProposal == nil {
		return errors.New("not a case_propose decision")
	}
	switch {
	case option == "admit_case":
		assignable, err := s.validateCaseProposalAdmit(ctx, c, decItem)
		if err != nil {
			return err
		}
		if len(assignable) == 0 {
			return nil
		}
		_, err = s.AssignIssuesToCase(ctx, assignable, c.ID)
		return err
	case strings.HasPrefix(option, "merge_case:"):
		targetCaseID := strings.TrimSpace(strings.TrimPrefix(option, "merge_case:"))
		assignable, err := s.validateCaseProposalMerge(ctx, decItem, targetCaseID)
		if err != nil {
			return err
		}
		_, err = s.AssignIssuesToCase(ctx, assignable, targetCaseID)
		return err
	case option == "close_wontfix":
		allIssues, err := s.ListIssues(ctx, zone.Secure)
		if err != nil {
			return err
		}
		for _, iid := range decItem.CaseProposal.IssueIDs {
			if iss, exists := allIssues[strings.TrimSpace(iid)]; exists {
				if active := strings.TrimSpace(iss.ActiveCaseID); active != "" && active != c.ID {
					return fmt.Errorf("%w: %s is already assigned to case %s", ErrIssueAlreadyAssigned, iss.IssueID, active)
				}
			}
		}
		for _, iid := range decItem.CaseProposal.IssueIDs {
			if _, err := s.CloseIssueWithAgentComment(ctx, CloseIssueRequest{
				IssueID:      iid,
				Resolution:   "not_needed",
				Comment:      "결정 수신함에서 케이스 불필요로 종결 처리함",
				PushExternal: false,
			}); err != nil && !errors.Is(err, ErrIssueAlreadyFinalized) {
				return err
			}
		}
		return nil
	default:
		return nil
	}
}

// IncompleteCaseProposalRetries returns resolved `KindCasePropose` DecisionItems whose post-approval Issue ledger
// update (`admit_case`, `merge_case:<ID>`, or `close_wontfix`) was interrupted before completing, allowing operators
// to retry the exact same option idempotently from the Web Decision Inbox.
func (s *Service) IncompleteCaseProposalRetries(ctx context.Context) ([]caseflow.DecisionItem, error) {
	caseIDs, err := s.store.ListCases(ctx)
	if err != nil {
		return nil, err
	}
	allIssues, err := s.ListIssues(ctx, zone.Secure)
	if err != nil {
		return nil, err
	}
	var out []caseflow.DecisionItem
	for _, cid := range caseIDs {
		c, lErr := s.LoadCase(ctx, cid)
		if lErr != nil || c == nil {
			continue
		}
		for _, card := range c.Decisions {
			if !card.Resolved || card.Kind != caseflow.KindCasePropose || card.CaseProposal == nil {
				continue
			}
			opt := card.SelectedOption
			incomplete := false
			hasConflict := false
			switch {
			case opt == "admit_case" || strings.HasPrefix(opt, "merge_case:"):
				targetCaseID := c.ID
				if strings.HasPrefix(opt, "merge_case:") {
					targetCaseID = strings.TrimSpace(strings.TrimPrefix(opt, "merge_case:"))
				}
				for _, rawID := range card.CaseProposal.IssueIDs {
					iss, exists := allIssues[strings.TrimSpace(rawID)]
					if !exists || !proposalAssignableTo(iss, targetCaseID) {
						hasConflict = true
						continue
					}
					active := strings.TrimSpace(iss.ActiveCaseID)
					if active == "" {
						incomplete = true
					} else if active != targetCaseID {
						hasConflict = true
					}
				}
			case opt == "close_wontfix":
				for _, rawID := range card.CaseProposal.IssueIDs {
					iss, exists := allIssues[strings.TrimSpace(rawID)]
					if !exists {
						continue
					}
					if strings.TrimSpace(iss.ActiveCaseID) != "" {
						hasConflict = true
					} else if iss.Status != delivery.IssueWontFix && iss.Status != delivery.IssueReleased {
						incomplete = true
					}
				}
			}
			if incomplete && !hasConflict {
				retryCard := card
				retryCard.Options = []caseflow.DecisionOption{{
					OptionID:        opt,
					Label:           "중단된 이슈 연결 재시도 (" + opt + ")",
					ExpectedOutcome: "이전 승인 시 중단된 이슈 상태 반영을 완료합니다",
				}}
				retryCard.SystemActions = nil
				out = append(out, retryCard)
			}
		}
	}
	return out, nil
}

// ProposeCaseForRoutineError creates a pending Triage Case Proposal (`KindCasePropose`) in the
// Manager Decision Inbox when a CompanionRoutine fails or reports an actionable error.
// If an unresolved proposal for the same SourceRoutineID already exists, it deduplicates and
// returns the existing proposal instead of creating a duplicate card.
func (s *Service) ProposeCaseForRoutineError(ctx context.Context, rt CompanionRoutine, errMsg, _ string) (*caseflow.Case, *caseflow.DecisionItem, error) {
	if errMsg == "" {
		errMsg = rt.LastError
	}
	return s.proposeRoutineFailure(ctx, rt, RoutineRunRecord{RunID: rt.LastRunID, Error: errMsg})
}

func (s *Service) proposeRoutineFailure(ctx context.Context, rt CompanionRoutine, run RoutineRunRecord) (*caseflow.Case, *caseflow.DecisionItem, error) {
	routineID := strings.TrimSpace(rt.ID)
	if routineID == "" {
		return nil, nil, errors.New("routine id is required")
	}
	targetZone := rt.Zone
	if targetZone == "" {
		targetZone = zone.Secure
	}
	if err := s.checkZoneAllowedByTier(targetZone); err != nil {
		return nil, nil, err
	}

	// Never export output excerpts or free-form executor errors.
	diag := run.Diagnostic
	if diag == nil {
		diag = diagnoseRoutine(run.Error)
	}
	cleanErr := diag.Error()
	evidenceLine := fmt.Sprintf("실행 %s / 질의 %s / %s %s / 재시도 %d회 / 연속 실패 %d회 / %s", run.RunID, run.InquiryID, run.Delegate, run.Model, diag.RetryCount, rt.ConsecutiveErrors, cleanErr)
	// Deduplicate against any existing unresolved case_propose for the same routine.
	existingCaseIDs, err := s.store.ListCases(ctx)
	if err != nil {
		return nil, nil, err
	}
	for _, cid := range existingCaseIDs {
		c, cErr := s.LoadCase(ctx, cid)
		if cErr != nil || c == nil || c.Zone != targetZone || c.WorkspaceID != strings.TrimSpace(rt.WorkspaceID) || c.IsDismissedProposal() {
			continue
		}
		for _, dec := range c.Decisions {
			if !dec.Resolved && dec.Kind == caseflow.KindCasePropose && dec.CaseProposal != nil &&
				strings.TrimSpace(dec.CaseProposal.SourceRoutineID) == routineID {
				if run.RunID == "" || c.SourceRoutineRunID == run.RunID || dec.CaseProposal.LatestRoutineFailure == evidenceLine {
					return c, &dec, s.syncRoutineIssue(ctx, c)
				}
				current, events, err := s.loadCaseProjected(ctx, cid, true)
				if err != nil {
					return nil, nil, err
				}
				d, ok := current.Decisions[dec.DecisionID]
				if !ok || d.Resolved || d.CaseProposal == nil || len(events) == 0 {
					continue
				}
				spec := *d.CaseProposal
				previous := spec.LatestRoutineFailure
				spec.LatestRoutineFailure = evidenceLine
				d.CaseProposal = &spec
				if previous != "" && len(d.TriedAndEvidence) > 0 && d.TriedAndEvidence[len(d.TriedAndEvidence)-1] == previous {
					d.TriedAndEvidence = d.TriedAndEvidence[:len(d.TriedAndEvidence)-1]
				}
				d.TriedAndEvidence = append(d.TriedAndEvidence, evidenceLine)
				raw, err := json.Marshal(d)
				if err != nil {
					return nil, nil, err
				}
				if err = s.appendCaseIfSeq(ctx, cid, events[len(events)-1].Seq, ledger.Event{CaseID: cid, Zone: targetZone, Actor: ledger.Actor{Kind: "coordinator", ID: "routine"}, Type: ledger.DecisionRequested, Data: raw}); err != nil {
					return nil, nil, err
				}
				updated, err := s.LoadCase(ctx, cid)
				if err == nil {
					err = s.syncRoutineIssue(ctx, updated)
				}
				return updated, &d, err
			}
		}
	}

	shortErr := cleanErr
	if idx := strings.IndexByte(shortErr, '\n'); idx >= 0 {
		shortErr = strings.TrimSpace(shortErr[:idx])
	}
	if runes := []rune(shortErr); len(runes) > 90 {
		shortErr = string(runes[:90]) + "…"
	}
	routineTitle := strings.TrimSpace(rt.Title)
	if routineTitle == "" {
		routineTitle = routineID
	}
	goal := fmt.Sprintf("[루틴 오류] %s — %s", routineTitle, shortErr)

	var details strings.Builder
	fmt.Fprintf(&details, "자율 루틴 실행 중 오류가 발생하여 후속 조치 케이스를 자동 제안합니다.\n\n")
	fmt.Fprintf(&details, "- **원본 루틴**: `%s` (%s)\n", routineID, routineTitle)
	if rt.SeatID != "" {
		fmt.Fprintf(&details, "- **담당 컴패니언**: `%s`\n", rt.SeatID)
	}
	if rt.Schedule != "" {
		fmt.Fprintf(&details, "- **실행 주기**: `%s`\n", rt.Schedule)
	}
	if rt.LastRunAt != "" {
		fmt.Fprintf(&details, "- **발생 시각**: %s\n", rt.LastRunAt)
	}
	if rt.ConsecutiveErrors > 0 {
		fmt.Fprintf(&details, "- **연속 실패 횟수**: %d회\n", rt.ConsecutiveErrors)
	}
	fmt.Fprintf(&details, "\n### 오류 내용\n```\n%s\n```\n", cleanErr)
	fmt.Fprintln(&details, evidenceLine)

	maxMinutes := 60
	maxCostUSD := 2.0
	if rt.MaxCostUSD > 0 {
		maxCostUSD = rt.MaxCostUSD
	}
	wsID := strings.TrimSpace(rt.WorkspaceID)
	suggestedSeat := strings.TrimSpace(rt.SeatID)
	evidence := []string{
		fmt.Sprintf("원본 루틴: %s (%s)", routineTitle, routineID),
		fmt.Sprintf("오류 메시지: %s", shortErr),
		evidenceLine,
	}
	if rt.LastRunAt != "" {
		evidence = append(evidence, fmt.Sprintf("실행 시각: %s", rt.LastRunAt))
	}
	if suggestedSeat != "" {
		evidence = append(evidence, fmt.Sprintf("추천 담당 컴패니언: %s", suggestedSeat))
	}

	options := []caseflow.DecisionOption{
		{
			OptionID:        "admit_case",
			Label:           "(권장) 케이스 개설 및 조사 착수",
			ExpectedOutcome: "루틴 오류 원인을 추적하는 케이스를 개설하고 담당 컴패니언에게 배정합니다",
			Risk:            "낮음 (수정·배포 단계는 별도 검증 및 승인 게이트를 거칩니다)",
		},
		{
			OptionID:        "close_wontfix",
			Label:           "무시 및 제안 닫기",
			ExpectedOutcome: "케이스를 개설하지 않고 이 루틴 오류 제안을 닫습니다",
			Risk:            "반복 오류 원인이 해소되지 않으면 루틴이 자동 일시정지될 수 있습니다",
		},
	}

	existingSet := make(map[string]bool, len(existingCaseIDs))
	for _, id := range existingCaseIDs {
		existingSet[id] = true
	}
	baseToken := strings.ToUpper(sanitizeProposalToken(routineID))
	if baseToken == "" {
		baseToken = "ROUTINE"
	}
	if len(baseToken) > 24 {
		baseToken = baseToken[:24]
	}
	for attempt := 0; attempt < 5; attempt++ {
		if attempt > 0 {
			if refreshed, lErr := s.store.ListCases(ctx); lErr == nil {
				existingSet = make(map[string]bool, len(refreshed))
				for _, id := range refreshed {
					existingSet[id] = true
				}
			}
		}
		caseID := "CASE-RT-" + baseToken
		if existingSet[caseID] {
			for n := 2; n < 1000; n++ {
				cand := fmt.Sprintf("CASE-RT-%s-%d", baseToken, n)
				if !existingSet[cand] {
					caseID = cand
					break
				}
			}
		}
		c, err := caseflow.New(caseID, goal, targetZone, maxMinutes, maxCostUSD)
		if err != nil {
			return nil, nil, err
		}
		c.WorkspaceID = wsID
		c.Details = details.String()
		c.AssignedSeat = suggestedSeat
		c.SourceRoutineID = routineID
		c.SourceRoutineRunID = strings.TrimSpace(rt.LastRunID)
		c.SourceRoutineTitle = routineTitle

		decID := "dec_propose_" + sanitizeProposalToken(strings.ToLower(caseID))
		dec := caseflow.DecisionItem{
			DecisionID:       decID,
			Zone:             targetZone,
			RefID:            "routine:" + routineID,
			CaseID:           caseID,
			Kind:             caseflow.KindCasePropose,
			RiskTier:         caseflow.RiskLow,
			BlockingCase:     false,
			CaseProposal:     &caseflow.CaseProposalSpec{IssueIDs: []string{routineIssueID(c)}, SuggestedSeat: suggestedSeat, SourceRoutineID: routineID, SourceRoutineRunID: c.SourceRoutineRunID, SourceRoutineTitle: routineTitle},
			Headline:         fmt.Sprintf("자율 루틴 오류 후속 케이스 제안 — %s", routineTitle),
			BlockingImpact:   "확인 전까지 에이전트가 오류 조치 케이스를 시작하지 않고 대기합니다",
			TriedAndEvidence: evidence,
			Options:          options,
			ApproveOptions:   []string{"admit_case"},
			SystemActions:    []string{"defer", "abort_case"},
			Recommendation:   "admit_case",
		}
		if err := c.RequestDecision(dec); err != nil {
			return nil, nil, err
		}

		openData, err := json.Marshal(caseOpenedPayload{
			WorkspaceID:        c.WorkspaceID,
			Goal:               c.Goal,
			Details:            c.Details,
			AssignedSeat:       c.AssignedSeat,
			SourceRoutineID:    c.SourceRoutineID,
			SourceRoutineRunID: c.SourceRoutineRunID,
			SourceRoutineTitle: c.SourceRoutineTitle,
			Zone:               c.Zone,
			MaxMinutes:         maxMinutes,
			MaxCostUSD:         maxCostUSD,
		})
		if err != nil {
			return nil, nil, err
		}
		decData, err := json.Marshal(c.Decisions[decID])
		if err != nil {
			return nil, nil, err
		}
		if err := s.appendCaseIfSeq(ctx, caseID, 0,
			caseOpenedEvent(c, ledger.Actor{Kind: "coordinator", ID: "nerv"}, openData),
			ledger.Event{Type: ledger.DecisionRequested, CaseID: caseID, Zone: targetZone, Actor: ledger.Actor{Kind: "coordinator", ID: "nerv"}, Data: decData},
		); err != nil {
			if errors.Is(err, port.ErrLedgerSeqConflict) {
				continue
			}
			return nil, nil, err
		}
		savedDec := c.Decisions[decID]
		return c, &savedDec, s.syncRoutineIssue(ctx, c)
	}
	return nil, nil, errors.New("could not allocate unique case id for routine error proposal")
}

type CaseProposalDefaults struct {
	TargetReleaseID   string
	AutoMergeOnVerify bool
}

// ResolveCaseProposalDefaults computes the effective target release and auto-merge flags for
// a case_propose card using a single domain policy:
//  1. Explicit override target_release_id (including "" to opt out) wins; otherwise preserve
//     existingTargetReleaseID; otherwise pick the earliest active release ID.
//  2. When target_release_id is empty, auto_merge_on_verify is always false.
//  3. Explicit override auto_merge_on_verify (including false to opt out) wins; otherwise
//     default to true when target_release_id was newly assigned (existing was empty), or
//     preserve existingAutoMerge when the case already had a target release.
func ResolveCaseProposalDefaults(
	existingTargetReleaseID string,
	existingAutoMerge bool,
	activeReleaseIDs []string,
	override *CaseProposalOverride,
) CaseProposalDefaults {
	existingRel := strings.TrimSpace(existingTargetReleaseID)
	firstActive := ""
	for _, rid := range activeReleaseIDs {
		if trimmed := strings.TrimSpace(rid); trimmed != "" {
			firstActive = trimmed
			break
		}
	}

	var targetRel string
	if override != nil && override.TargetReleaseIDSet {
		targetRel = strings.TrimSpace(override.TargetReleaseID)
	} else if existingRel != "" {
		targetRel = existingRel
	} else {
		targetRel = firstActive
	}

	if targetRel == "" {
		return CaseProposalDefaults{TargetReleaseID: "", AutoMergeOnVerify: false}
	}

	var autoMerge bool
	if override != nil && override.AutoMergeOnVerifySet {
		autoMerge = override.AutoMergeOnVerify
	} else if existingRel == "" {
		autoMerge = true
	} else {
		autoMerge = existingAutoMerge
	}
	return CaseProposalDefaults{
		TargetReleaseID:   targetRel,
		AutoMergeOnVerify: autoMerge,
	}
}

// ActiveReleaseIDsForWorkspace returns sorted, unarchived, milestone-updatable release IDs
// eligible as default target releases for a secure-zone case in workspaceID.
func (s *Service) ActiveReleaseIDsForWorkspace(ctx context.Context, z zone.Zone, workspaceID string) []string {
	if z != zone.Secure {
		return nil
	}
	allRels, err := s.ListReleases(ctx, z)
	if err != nil || len(allRels) == 0 {
		return nil
	}
	wsID := strings.TrimSpace(workspaceID)
	relIDs := make([]string, 0, len(allRels))
	for rid := range allRels {
		relIDs = append(relIDs, rid)
	}
	slices.Sort(relIDs)
	out := make([]string, 0, len(relIDs))
	for _, rid := range relIDs {
		rel := allRels[rid]
		if !rel.State.CanUpdateMilestones() {
			continue
		}
		if s.GetReleaseArchive(rel.ReleaseID, z, rel.Zone).Archived {
			continue
		}
		if rel.WorkspaceID != wsID || rel.Zone != z {
			continue
		}
		out = append(out, rel.ReleaseID)
	}
	return out
}

// Bind a local issue to the proposal before any automatic issue triage can
// create another case. Never publish a routine failure to an external connector.
func routineIssueID(c *caseflow.Case) string {
	return "ISS-RT-" + strings.ToUpper(sha256Hex([]byte(string(c.Zone) + "|" + c.WorkspaceID + "|" + c.ID))[:16])
}

func (s *Service) syncRoutineIssue(ctx context.Context, c *caseflow.Case) error {
	id := routineIssueID(c)
	issues, err := s.ListIssues(ctx, c.Zone)
	if err != nil {
		return err
	}
	if issue, ok := issues[id]; ok {
		if issue.Zone != c.Zone || issue.WorkspaceID != c.WorkspaceID || issue.ActiveCaseID != c.ID || issue.ExternalRef != "" {
			return errors.New("routine issue binding mismatch")
		}
		if issue.Body == c.Details {
			return nil
		}
		issue.Body = c.Details
		return s.UpdateIssue(ctx, issue)
	}
	// Legacy proposals have no bound issue and may contain old output excerpts.
	for _, d := range c.Decisions {
		if d.CaseProposal != nil && slices.Contains(d.CaseProposal.IssueIDs, id) {
			return s.OpenIssue(ctx, delivery.Issue{IssueID: id, Title: c.Goal, Body: c.Details, Kind: "bug", Severity: delivery.SeverityMedium, Zone: c.Zone, WorkspaceID: c.WorkspaceID, ActiveCaseID: c.ID, Status: delivery.IssueInCase})
		}
	}
	return nil
}
