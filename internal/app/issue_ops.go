package app

import (
	"context"
	"errors"
	"fmt"
	"github.com/sayaya1090/nerv/internal/core/archetype"
	"github.com/sayaya1090/nerv/internal/core/caseflow"
	"github.com/sayaya1090/nerv/internal/core/delivery"
	"github.com/sayaya1090/nerv/internal/core/zone"
	"github.com/sayaya1090/nerv/internal/port"
	"os"
	"path/filepath"
	"slices"
	"strings"
)

var (
	ErrCaseAlreadyExists         = errors.New("case already exists")
	ErrIssueNotFound             = errors.New("issue not found")
	ErrIssueAlreadyAssigned      = errors.New("issue is already assigned to another case")
	ErrIssueAlreadyFinalized     = errors.New("cannot reassign or close an already released or wontfix issue")
	ErrIssueVerificationRequired = errors.New("cannot close issue as completed until its linked case is verified/closed or external PR verification is recorded")
	ErrOutboundCommentBlocked    = errors.New("outbound issue comment blocked by declassification secret scanner")
	ErrConnectorCannotCloseIssue = errors.New("connector does not support closing external target")
)

type externalIssueCloser interface {
	SupportsIssueClose(targetRef string) bool
}

type CloseIssueRequest struct {
	IssueID      string `json:"issue_id"`
	SeatID       string `json:"seat_id,omitempty"`
	Resolution   string `json:"resolution"` // "not_needed" | "wontfix" | "duplicate" | "completed" | "verified"
	Comment      string `json:"comment,omitempty"`
	PushExternal bool   `json:"push_external,omitempty"`
	Connector    string `json:"connector,omitempty"`
}

// CloseIssueResult reports the updated Issue state, drafted/published comment, and external close status.
type CloseIssueResult struct {
	Issue            delivery.Issue `json:"issue"`
	Comment          string         `json:"comment"`
	CommentSource    string         `json:"comment_source"` // "operator" | "delegate_consult" | "seat_template"
	PushedExternal   bool           `json:"pushed_external"`
	ConnectorUsed    string         `json:"connector_used,omitempty"`
	ExternallyClosed bool           `json:"externally_closed"`
}

func normalizeIssueIDList(raw []string) ([]string, error) {
	seen := make(map[string]bool, len(raw))
	out := make([]string, 0, len(raw))
	for _, id := range raw {
		clean := strings.TrimSpace(id)
		if clean == "" || seen[clean] {
			continue
		}
		seen[clean] = true
		out = append(out, clean)
	}
	if len(out) == 0 {
		return nil, errors.New("at least one issue_id is required")
	}
	return out, nil
}

// AssignIssuesToCase links one or more existing inbound Issues onto an active Case (`N:1` Issue -> Case),
// enforcing zone flow (`secure` Issue -> `open` Case is rejected via `zone.ErrZoneWriteDownDenied`).
func (s *Service) AssignIssuesToCase(ctx context.Context, issueIDs []string, caseID string) ([]delivery.Issue, error) {
	cleanIDs, err := normalizeIssueIDList(issueIDs)
	if err != nil {
		return nil, err
	}
	cleanCaseID := strings.TrimSpace(caseID)
	if cleanCaseID == "" {
		return nil, errors.New("target case_id is required")
	}
	targetCase, err := s.LoadCase(ctx, cleanCaseID)
	if err != nil {
		return nil, err
	}
	if err := s.checkZoneAllowedByTier(targetCase.Zone); err != nil {
		return nil, err
	}
	if targetCase.Aborted || targetCase.State == caseflow.Closed {
		return nil, fmt.Errorf("cannot assign issues onto closed or aborted case %q (state=%s)", targetCase.ID, targetCase.State)
	}

	allIssues, err := s.ListIssues(ctx, zone.Secure)
	if err != nil {
		return nil, err
	}
	allOut := make([]delivery.Issue, 0, len(cleanIDs))
	toUpdate := make([]delivery.Issue, 0, len(cleanIDs))
	for _, id := range cleanIDs {
		iss, exists := allIssues[id]
		if !exists {
			return nil, fmt.Errorf("%w: %q", ErrIssueNotFound, id)
		}
		if iss.Status == delivery.IssueReleased || iss.Status == delivery.IssueWontFix {
			return nil, fmt.Errorf("%w: %s (status=%s)", ErrIssueAlreadyFinalized, iss.IssueID, iss.Status)
		}
		if !zone.CanFlowDirect(iss.Zone, targetCase.Zone) {
			return nil, fmt.Errorf("%w: cannot assign %s issue %s to %s case %s",
				zone.ErrZoneWriteDownDenied, iss.Zone, iss.IssueID, targetCase.Zone, targetCase.ID)
		}
		updated := iss
		updated.ActiveCaseID = targetCase.ID
		if updated.Status == delivery.IssueOpen || updated.Status == delivery.IssueTriaged {
			updated.Status = delivery.IssueInCase
		}
		allOut = append(allOut, updated)
		if iss.ActiveCaseID != targetCase.ID || iss.Status != updated.Status {
			toUpdate = append(toUpdate, updated)
		}
	}

	if len(toUpdate) > 0 {
		if err := s.UpdateIssuesBatch(ctx, toUpdate); err != nil {
			return nil, err
		}
	}
	return allOut, nil
}

// BundleIssuesIntoNewCase opens a new Case and atomically binds multiple selected Issues onto it (`N:1`),
// validating every Issue's existence, status, and Zone compatibility BEFORE creating the Case.
func (s *Service) BundleIssuesIntoNewCase(
	ctx context.Context,
	issueIDs []string,
	caseID string,
	goal string,
	targetZone zone.Zone,
	maxMinutes int,
	maxCostUSD float64,
) (*caseflow.Case, []delivery.Issue, error) {
	return s.BundleIssuesIntoNewCaseWithDetails(ctx, issueIDs, caseID, goal, "", "", targetZone, maxMinutes, maxCostUSD)
}

// BundleIssuesIntoNewCaseWithDetails opens a new Case with optional multi-line `details` and explicit `assignedSeat`
// and atomically binds multiple selected Issues onto it (`N:1`).
func (s *Service) BundleIssuesIntoNewCaseWithDetails(
	ctx context.Context,
	issueIDs []string,
	caseID string,
	goal string,
	details string,
	assignedSeat string,
	targetZone zone.Zone,
	maxMinutes int,
	maxCostUSD float64,
) (*caseflow.Case, []delivery.Issue, error) {
	return s.BundleIssuesIntoNewCaseWithSession(ctx, issueIDs, caseID, goal, details, assignedSeat, "", targetZone, maxMinutes, maxCostUSD)
}

// BundleIssuesIntoNewCaseWithSession opens a new Case with optional multi-line `details`, explicit `assignedSeat`,
// and explicit `assignedSession`, then atomically binds multiple selected Issues onto it (`N:1`).
func (s *Service) BundleIssuesIntoNewCaseWithSession(
	ctx context.Context,
	issueIDs []string,
	caseID string,
	goal string,
	details string,
	assignedSeat string,
	assignedSession string,
	targetZone zone.Zone,
	maxMinutes int,
	maxCostUSD float64,
) (*caseflow.Case, []delivery.Issue, error) {
	cleanIDs, err := normalizeIssueIDList(issueIDs)
	if err != nil {
		return nil, nil, err
	}
	cleanCaseID := strings.TrimSpace(caseID)
	cleanDetails := strings.TrimSpace(details)
	cleanGoal := DeriveCaseGoalFromDetails(goal, cleanDetails)
	if cleanGoal == "" {
		return nil, nil, errors.New("goal (or details) is required to bundle issues")
	}
	if targetZone == "" {
		targetZone = zone.Secure
	}
	if !targetZone.Valid() {
		return nil, nil, zone.ErrInvalidZone
	}
	if err := s.checkZoneAllowedByTier(targetZone); err != nil {
		return nil, nil, err
	}
	if maxMinutes <= 0 {
		maxMinutes = 45
	}
	if maxCostUSD <= 0 {
		maxCostUSD = 2.0
	}
	var existingCase *caseflow.Case
	if cleanCaseID != "" {
		if evs, rErr := s.store.ReadCase(ctx, cleanCaseID, 0); rErr == nil && len(evs) > 0 {
			loaded, lErr := s.LoadCase(ctx, cleanCaseID)
			if lErr != nil || loaded == nil || loaded.Zone != targetZone || loaded.Goal != cleanGoal || loaded.Aborted || loaded.State == caseflow.Closed {
				return nil, nil, fmt.Errorf("%w: %s", ErrCaseAlreadyExists, cleanCaseID)
			}
			existingCase = loaded
		}
	}

	allIssues, err := s.ListIssues(ctx, zone.Secure)
	if err != nil {
		return nil, nil, err
	}
	var primaryExtRef string
	for _, id := range cleanIDs {
		iss, exists := allIssues[id]
		if !exists {
			return nil, nil, fmt.Errorf("%w: %q", ErrIssueNotFound, id)
		}
		if iss.Status == delivery.IssueReleased || iss.Status == delivery.IssueWontFix {
			return nil, nil, fmt.Errorf("%w: %s (status=%s)", ErrIssueAlreadyFinalized, iss.IssueID, iss.Status)
		}
		if !zone.CanFlowDirect(iss.Zone, targetZone) {
			return nil, nil, fmt.Errorf("%w: cannot bundle %s issue %s into %s case %s",
				zone.ErrZoneWriteDownDenied, iss.Zone, iss.IssueID, targetZone, cleanCaseID)
		}
		if primaryExtRef == "" && strings.TrimSpace(iss.ExternalRef) != "" && iss.Zone == targetZone {
			primaryExtRef = strings.TrimSpace(iss.ExternalRef)
		}
	}

	c := existingCase
	if c == nil {
		var resolvedWS string
		wsConsistent := true
		for _, id := range cleanIDs {
			w := s.ResolveIssueWorkspaceID(allIssues[id])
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
		c, err = s.OpenCaseWithOptions(ctx, OpenCaseOptions{
			WorkspaceID:     resolvedWS,
			ID:              cleanCaseID,
			AutoGenerateID:  cleanCaseID == "",
			Goal:            cleanGoal,
			Details:         cleanDetails,
			AssignedSeat:    strings.TrimSpace(assignedSeat),
			AssignedSession: strings.TrimSpace(assignedSession),
			ExternalRef:     primaryExtRef,
			Zone:            targetZone,
			MaxMinutes:      maxMinutes,
			MaxCostUSD:      maxCostUSD,
		})
		if err != nil {
			return nil, nil, err
		}
	}

	allOut := make([]delivery.Issue, 0, len(cleanIDs))
	pendingUpdates := make([]delivery.Issue, 0, len(cleanIDs))
	for _, id := range cleanIDs {
		iss := allIssues[id]
		updated := iss
		updated.ActiveCaseID = c.ID
		if updated.Status == delivery.IssueOpen || updated.Status == delivery.IssueTriaged {
			updated.Status = delivery.IssueInCase
		}
		allOut = append(allOut, updated)
		if iss.ActiveCaseID != c.ID || iss.Status != updated.Status {
			pendingUpdates = append(pendingUpdates, updated)
		}
	}
	if existingCase != nil && len(pendingUpdates) == 0 {
		// Case already exists AND all requested issues were already bound on a completed prior call:
		return nil, nil, fmt.Errorf("%w: %s", ErrCaseAlreadyExists, c.ID)
	}
	if err := s.UpdateIssuesBatch(ctx, pendingUpdates); err != nil {
		return c, nil, err
	}
	return c, allOut, nil
}

func normalizeIssueResolution(raw string) (kind string, targetStatus delivery.IssueStatus, err error) {
	switch strings.ToLower(strings.TrimSpace(raw)) {
	case "not_needed", "wontfix":
		return "not_needed", delivery.IssueWontFix, nil
	case "duplicate":
		return "duplicate", delivery.IssueWontFix, nil
	case "completed", "verified", "fixed":
		return "completed", delivery.IssueVerified, nil
	default:
		return "", "", fmt.Errorf("invalid issue resolution %q (want not_needed, duplicate, or completed)", raw)
	}
}

// CloseIssueWithAgentComment resolves and closes an Issue that either does not need a Case (`not_needed` / `duplicate`)
// or whose work is finished (`completed`), optionally having a provisioned Agent Seat draft the closing comment,
// scanning outbound comments with NERV's secret/path/host scanner, and closing the issue on the external tracker.
func (s *Service) CloseIssueWithAgentComment(ctx context.Context, req CloseIssueRequest) (CloseIssueResult, error) {
	issID := strings.TrimSpace(req.IssueID)
	if issID == "" {
		return CloseIssueResult{}, errors.New("issue_id is required")
	}
	resKind, nextStatus, err := normalizeIssueResolution(req.Resolution)
	if err != nil {
		return CloseIssueResult{}, err
	}

	allIssues, err := s.ListIssues(ctx, zone.Secure)
	if err != nil {
		return CloseIssueResult{}, err
	}
	iss, exists := allIssues[issID]
	if !exists {
		return CloseIssueResult{}, fmt.Errorf("%w: %q", ErrIssueNotFound, issID)
	}
	if err := s.checkZoneAllowedByTier(iss.Zone); err != nil {
		return CloseIssueResult{}, err
	}
	if iss.Status == delivery.IssueReleased {
		return CloseIssueResult{}, fmt.Errorf("%w: %s is already released", ErrIssueAlreadyFinalized, iss.IssueID)
	}

	seatID := strings.TrimSpace(req.SeatID)
	var chosenSeat archetype.Seat
	var hasSeat bool
	if seatID != "" {
		seats, sErr := s.ListSeats(ctx, zone.Secure)
		if sErr != nil {
			return CloseIssueResult{}, sErr
		}
		st, ok := seats[seatID]
		if !ok {
			return CloseIssueResult{}, fmt.Errorf("seat %q is not provisioned", seatID)
		}
		if err := s.checkZoneAllowedByTier(st.Zone); err != nil {
			return CloseIssueResult{}, err
		}
		// Never feed a `secure` Issue's metadata into an `open` Seat!
		if !zone.CanFlowDirect(iss.Zone, st.Zone) {
			return CloseIssueResult{}, fmt.Errorf("%w: cannot use %s seat %q on %s issue %s",
				zone.ErrZoneWriteDownDenied, st.Zone, st.SeatID, iss.Zone, iss.IssueID)
		}
		chosenSeat = st
		hasSeat = true
	}

	var linkedCase *caseflow.Case
	if strings.TrimSpace(iss.ActiveCaseID) != "" {
		if c, cErr := s.LoadCase(ctx, iss.ActiveCaseID); cErr == nil {
			linkedCase = c
		}
	}
	if nextStatus == delivery.IssueVerified {
		caseVerified := linkedCase != nil && !linkedCase.Aborted && (linkedCase.State == caseflow.Verified || linkedCase.State == caseflow.Closed)
		if !caseVerified && !iss.ExternallyVerified {
			return CloseIssueResult{}, fmt.Errorf("%w: issue %s (active_case=%q)", ErrIssueVerificationRequired, iss.IssueID, iss.ActiveCaseID)
		}
	}

	comment := strings.TrimSpace(req.Comment)
	commentSource := "operator"
	if comment == "" {
		comment, commentSource, err = s.draftIssueClosingComment(ctx, iss, linkedCase, hasSeat, chosenSeat, resKind)
		if err != nil {
			return CloseIssueResult{}, err
		}
	}

	var pushedExt, extClosed bool
	var usedConnName string
	if req.PushExternal {
		conn, cErr := s.resolveConnectorForIssueClose(iss, req.Connector)
		if cErr != nil {
			return CloseIssueResult{}, cErr
		}
		if err := s.checkOutboundConnectorPolicy(conn); err != nil {
			return CloseIssueResult{}, err
		}
		if !zone.CanFlowDirect(iss.Zone, conn.Zone()) {
			return CloseIssueResult{}, fmt.Errorf("%w: issue %s (%s) cannot push close comment to %s connector %q",
				zone.ErrZoneWriteDownDenied, iss.IssueID, iss.Zone, conn.Zone(), conn.Name())
		}
		targetRef := strings.TrimSpace(iss.ExternalRef)
		if targetRef == "" && len(iss.ExternalPRRefs) > 0 {
			targetRef = strings.TrimSpace(iss.ExternalPRRefs[0])
		}
		if targetRef == "" {
			return CloseIssueResult{}, fmt.Errorf("issue %q has no external_ref to close on external tracker", iss.IssueID)
		}
		closer, canClose := conn.(externalIssueCloser)
		if !canClose || !closer.SupportsIssueClose(targetRef) {
			return CloseIssueResult{}, fmt.Errorf("%w: connector %q (%s) cannot close target %q",
				ErrConnectorCannotCloseIssue, conn.Name(), conn.Provider(), targetRef)
		}
		// Mandatory outbound secret/path/host scan before posting any comment to an external tracker!
		if s.declass != nil {
			scan := s.declass.Scan(comment)
			if !scan.Passed {
				return CloseIssueResult{}, fmt.Errorf("%w: %s", ErrOutboundCommentBlocked, strings.Join(scan.Findings, "; "))
			}
		}
		var gatesPassed, gatesTotal int
		var mergeSHA string
		if linkedCase != nil && zone.CanFlowDirect(linkedCase.Zone, conn.Zone()) {
			gatesPassed = linkedCase.GatesPassed
			gatesTotal = linkedCase.GatesTotal
			mergeSHA = s.latestCaseMergeSHA(ctx, linkedCase.ID)
		}
		summary := fmt.Sprintf("이슈 %s 종결 (%s)", iss.IssueID, resKind)
		if err := conn.PushGovernanceStatus(ctx, port.ExternalStatusPush{
			TargetRef:      targetRef,
			EntityKind:     "issue",
			EntityID:       iss.IssueID,
			SourceZone:     iss.Zone,
			State:          string(nextStatus),
			Summary:        summary,
			CommentBody:    comment,
			CloseIssue:     true,
			GatesPassed:    gatesPassed,
			GatesTotal:     gatesTotal,
			MergeCommitSHA: mergeSHA,
		}); err != nil {
			return CloseIssueResult{}, err
		}
		pushedExt = true
		extClosed = true
		usedConnName = conn.Name()
	}

	updated := iss
	updated.Status = nextStatus
	updated.ResolutionKind = resKind
	updated.ResolutionNote = comment
	if hasSeat {
		updated.ClosedBySeat = chosenSeat.SeatID
	} else {
		updated.ClosedBySeat = "manager"
	}
	if err := s.UpdateIssue(ctx, updated); err != nil {
		return CloseIssueResult{}, err
	}

	return CloseIssueResult{
		Issue:            updated,
		Comment:          comment,
		CommentSource:    commentSource,
		PushedExternal:   pushedExt,
		ConnectorUsed:    usedConnName,
		ExternallyClosed: extClosed,
	}, nil
}

func (s *Service) draftIssueClosingComment(
	ctx context.Context,
	iss delivery.Issue,
	linkedCase *caseflow.Case,
	hasSeat bool,
	st archetype.Seat,
	resKind string,
) (string, string, error) {
	// Only invoke a live DelegateAdapter when hasSeat && st.Zone == iss.Zone so secure Dossier memory
	// never enters a comment drafted for an open-zone Issue!
	if hasSeat && st.Zone == iss.Zone && len(s.delegates) > 0 {
		if del, ok := s.delegates[st.Delegate]; ok {
			var contextLines []string
			contextLines = append(contextLines, fmt.Sprintf("이슈 ID: %s", iss.IssueID))
			contextLines = append(contextLines, fmt.Sprintf("제목: %s (심각도: %s)", iss.Title, iss.Severity))
			contextLines = append(contextLines, fmt.Sprintf("종결 사유 구분: %s", resKind))
			if linkedCase != nil && zone.CanFlowDirect(linkedCase.Zone, st.Zone) {
				contextLines = append(contextLines, fmt.Sprintf("연결 케이스: %s (단계: %s, 관문: %d/%d)",
					linkedCase.ID, linkedCase.State, linkedCase.GatesPassed, linkedCase.GatesTotal))
			}
			rtRoot := filepath.Join(os.TempDir(), fmt.Sprintf("nerv-runtime-%d", os.Getuid()))
			if os.MkdirAll(rtRoot, 0o700) == nil {
				cellDir, cellErr := os.MkdirTemp(rtRoot, "issue-close-*")
				if cellErr == nil {
					defer os.RemoveAll(cellDir)
					_ = os.WriteFile(filepath.Join(cellDir, "issue_brief.txt"), []byte(strings.Join(contextLines, "\n")), 0o600)
					prompt := fmt.Sprintf(
						"당신은 NERV 전담 에이전트 '%s'입니다. issue_brief.txt의 사실만 바탕으로 이슈 제보자에게 남길 정중하고 간결한 종결 안내 댓글(2~4문장, 비밀정보/내부경로 제외)을 작성하세요.",
						st.SeatID,
					)
					if seatEP, epErr := s.resolveSeatEndpoint(st.Zone, st.EndpointProfile); epErr == nil {
						session, e := s.caseRunSession(ctx, "", linkedCase, st)
						if e != nil {
							return "", "", e
						}
						if err := s.adoptLegacySessionHome(st, session); err != nil {
							return "", "", err
						}
						_, syncBack := s.StageExistingHarnessSession(ctx, st, session, cellDir)
						out, cErr := del.Consult(ctx, port.ConsultRequest{
							SeatID: st.SeatID, SessionID: session, RunID: newRandomInquiryID("close_" + iss.IssueID),
							Workdir:  cellDir,
							Zone:     st.Zone,
							Prompt:   prompt,
							Endpoint: seatEP,
							Model:    st.Model,
						})
						if cErr != nil && errors.Is(cErr, port.ErrConsultMutatedTree) {
							return "", "", fmt.Errorf("%w: %v", port.ErrConsultMutatedTree, cErr)
						}
						if cErr == nil && strings.TrimSpace(out.Text) != "" {
							if syncBack != nil {
								syncBack()
							}
							return strings.TrimSpace(out.Text), "delegate_consult", nil
						}
					}
				}
			}
		}
	}

	actorLabel := "NERV 코디네이터"
	if hasSeat {
		actorLabel = fmt.Sprintf("전담 에이전트 %s (%s)", st.SeatID, st.ArchetypeID)
	}
	switch resKind {
	case "duplicate":
		return fmt.Sprintf("[%s] 검토 결과 동일 원인으로 이미 추적 중인 안건과 중복되어 본 이슈(%s)를 중복 종결합니다.", actorLabel, iss.IssueID), "seat_template", nil
	case "not_needed":
		return fmt.Sprintf("[%s] 검토 결과 별도 코드 변경 케이스 개설 없이 현행 동작/설정 범위에서 안내 가능한 사안으로 확인되어 본 이슈(%s)를 종결합니다.", actorLabel, iss.IssueID), "seat_template", nil
	default:
		if linkedCase != nil && zone.CanFlowDirect(linkedCase.Zone, iss.Zone) {
			return fmt.Sprintf("[%s] 연결 케이스 %s 검증이 완료되어 본 이슈(%s)를 해결 완료로 종결합니다.", actorLabel, linkedCase.ID, iss.IssueID), "seat_template", nil
		}
		return fmt.Sprintf("[%s] 요청하신 사항의 조치 및 검증이 완료되어 본 이슈(%s)를 해결 완료로 종결합니다.", actorLabel, iss.IssueID), "seat_template", nil
	}
}

func (s *Service) resolveConnectorForIssueClose(iss delivery.Issue, explicitName string) (port.ExternalConnector, error) {
	if strings.TrimSpace(explicitName) != "" {
		return s.resolveConnector(explicitName)
	}
	if iss.SourceConnector != "" {
		return s.resolveConnector(iss.SourceConnector)
	}
	if s.DeploymentTier() == "airgapped" {
		return nil, ErrTierForbidsExternalConnect
	}
	extRef := strings.TrimSpace(iss.ExternalRef)
	if extRef == "" && len(iss.ExternalPRRefs) > 0 {
		extRef = strings.TrimSpace(iss.ExternalPRRefs[0])
	}
	provider, rest, hasColon := strings.Cut(extRef, ":")
	provider = strings.ToLower(strings.TrimSpace(provider))
	if !hasColon || provider == "" {
		return nil, fmt.Errorf("%w: cannot infer connector provider from external_ref %q", ErrConnectorNotConfigured, extRef)
	}
	targetHint := rest
	if beforeHash, _, ok := strings.Cut(rest, "#"); ok {
		targetHint = strings.TrimSpace(beforeHash)
	} else if (provider == "jira" || provider == "linear") && strings.Contains(rest, "-") {
		projKey, _, _ := strings.Cut(rest, "-")
		targetHint = strings.TrimSpace(projKey)
	}

	snap := s.connectorsSnapshot()
	names := make([]string, 0, len(snap))
	for name := range snap {
		names = append(names, name)
	}
	slices.Sort(names)

	var sameZoneTargetMatch, flowTargetMatch, sameZoneProviderMatch, flowProviderMatch port.ExternalConnector
	for _, name := range names {
		c := snap[name]
		if c == nil || strings.ToLower(c.Provider()) != provider {
			continue
		}
		if s.checkZoneAllowedByTier(c.Zone()) != nil || !zone.CanFlowDirect(iss.Zone, c.Zone()) {
			continue
		}
		exactTarget := targetHint != "" && strings.EqualFold(strings.TrimSpace(c.Target()), targetHint)
		if c.Zone() == iss.Zone {
			if exactTarget && sameZoneTargetMatch == nil {
				sameZoneTargetMatch = c
			}
			if sameZoneProviderMatch == nil {
				sameZoneProviderMatch = c
			}
		} else {
			if exactTarget && flowTargetMatch == nil {
				flowTargetMatch = c
			}
			if flowProviderMatch == nil {
				flowProviderMatch = c
			}
		}
	}
	for _, cand := range []port.ExternalConnector{sameZoneTargetMatch, flowTargetMatch, sameZoneProviderMatch, flowProviderMatch} {
		if cand != nil {
			return cand, nil
		}
	}
	return nil, fmt.Errorf("%w: no compatible %s connector found for %q", ErrConnectorNotConfigured, provider, extRef)
}
