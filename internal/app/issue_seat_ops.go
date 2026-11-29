package app

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"time"

	"github.com/sayaya1090/nerv/internal/core/archetype"
	"github.com/sayaya1090/nerv/internal/core/caseflow"
	"github.com/sayaya1090/nerv/internal/core/delivery"
	"github.com/sayaya1090/nerv/internal/core/zone"
	"github.com/sayaya1090/nerv/internal/port"
)

var (
	ErrCaseAlreadyExists         = errors.New("case already exists")
	ErrIssueNotFound             = errors.New("issue not found")
	ErrIssueAlreadyFinalized     = errors.New("cannot reassign or close an already released or wontfix issue")
	ErrIssueVerificationRequired = errors.New("cannot close issue as completed until its linked case is verified/closed or external PR verification is recorded")
	ErrOutboundCommentBlocked    = errors.New("outbound issue comment blocked by declassification secret scanner")
	ErrConnectorCannotCloseIssue = errors.New("connector does not support closing external target")
)

type externalIssueCloser interface {
	SupportsIssueClose(targetRef string) bool
}

var validSessionIDPattern = regexp.MustCompile(`^[A-Za-z0-9._-]{1,64}$`)

// SeatInquiry records a direct free-form consultation turn between an operator and a provisioned Seat.
type SeatInquiry struct {
	InquiryID string    `json:"inquiry_id"`
	SeatID    string    `json:"seat_id"`
	SessionID string    `json:"session_id"`
	Zone      zone.Zone `json:"zone"`
	Delegate  string    `json:"delegate"`
	Question  string    `json:"question"`
	Answer    string    `json:"answer"`
	Source    string    `json:"source"` // "delegate_consult" | "dossier_brief" | "security_alert"
	Error     string    `json:"error,omitempty"`
	AskedAt   string    `json:"asked_at"`
}

// CloseIssueRequest specifies how an Issue should be resolved/closed (with an optional Agent-drafted or
// operator-supplied comment and optional external tracker comment+close sync).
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
		toUpdate = append(toUpdate, updated)
	}

	if err := s.UpdateIssuesBatch(ctx, toUpdate); err != nil {
		return nil, err
	}
	return toUpdate, nil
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
	cleanIDs, err := normalizeIssueIDList(issueIDs)
	if err != nil {
		return nil, nil, err
	}
	cleanCaseID := strings.TrimSpace(caseID)
	cleanGoal := strings.TrimSpace(goal)
	if cleanCaseID == "" || cleanGoal == "" {
		return nil, nil, errors.New("case_id and goal are required to bundle issues")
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
	if evs, rErr := s.store.ReadCase(ctx, cleanCaseID, 0); rErr == nil && len(evs) > 0 {
		loaded, lErr := s.LoadCase(ctx, cleanCaseID)
		if lErr != nil || loaded == nil || loaded.Zone != targetZone || loaded.Goal != cleanGoal || loaded.Aborted || loaded.State == caseflow.Closed {
			return nil, nil, fmt.Errorf("%w: %s", ErrCaseAlreadyExists, cleanCaseID)
		}
		existingCase = loaded
	}

	allIssues, err := s.ListIssues(ctx, zone.Secure)
	if err != nil {
		return nil, nil, err
	}
	allOut := make([]delivery.Issue, 0, len(cleanIDs))
	pendingUpdates := make([]delivery.Issue, 0, len(cleanIDs))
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
		updated := iss
		updated.ActiveCaseID = cleanCaseID
		if updated.Status == delivery.IssueOpen || updated.Status == delivery.IssueTriaged {
			updated.Status = delivery.IssueInCase
		}
		allOut = append(allOut, updated)
		if iss.ActiveCaseID != cleanCaseID || iss.Status != updated.Status {
			pendingUpdates = append(pendingUpdates, updated)
		}
	}

	c := existingCase
	if c == nil {
		c, err = s.OpenCaseWithExternalRef(ctx, cleanCaseID, cleanGoal, primaryExtRef, targetZone, maxMinutes, maxCostUSD)
		if err != nil {
			return nil, nil, err
		}
	} else if len(pendingUpdates) == 0 {
		// Case already exists AND all requested issues were already bound on a completed prior call:
		return nil, nil, fmt.Errorf("%w: %s", ErrCaseAlreadyExists, cleanCaseID)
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
			if s.dossiers != nil {
				if dos, dErr := s.dossiers.LoadDossier(ctx, st.SeatID, st.Zone); dErr == nil && dos != nil {
					rb := dos.Recall(iss.Title + " " + resKind)
					if strings.TrimSpace(rb.FormattedPrompt) != "" {
						contextLines = append(contextLines, rb.FormattedPrompt)
					}
				}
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
						out, cErr := del.Consult(ctx, port.ConsultRequest{
							RunID:    newRandomInquiryID("close_" + iss.IssueID),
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

func normalizeSeatSessionID(raw string) (string, error) {
	clean := strings.TrimSpace(raw)
	if clean == "" {
		return "default", nil
	}
	if !validSessionIDPattern.MatchString(clean) {
		return "", fmt.Errorf("invalid session_id %q (allowed: A-Z, a-z, 0-9, '.', '_', '-', max 64 chars)", raw)
	}
	return clean, nil
}

func normalizeOptionalSessionID(raw string) (string, error) {
	clean := strings.TrimSpace(raw)
	if clean == "" {
		return "", nil
	}
	if !validSessionIDPattern.MatchString(clean) {
		return "", fmt.Errorf("invalid session_id %q (allowed: A-Z, a-z, 0-9, '.', '_', '-', max 64 chars)", raw)
	}
	return clean, nil
}

// prepareSeatConsultWorkspace provisions an isolated read-only workspace for `st`:
//   - For `secure` Seats when a CellProvider is configured: checks out a disposable Git worktree of the Seat's
//     assigned project repository (`st.RepoID`), so the agent sees the real project files at `.` without touching
//     the host working copy.
//   - For `open` Seats (or when no Git repository/CellProvider is wired): creates an empty non-repository scratch dir.
func (s *Service) prepareSeatConsultWorkspace(ctx context.Context, st archetype.Seat, purpose, runID string) (string, string, func(), error) {
	cellProv := s.cells
	if cellProv == nil {
		cellProv = s.consultCells
	}
	if st.Zone == zone.Secure && cellProv != nil {
		var wc port.Cell
		var cErr error
		if rcp, ok := cellProv.(port.RepoCellProvider); ok && strings.TrimSpace(st.RepoID) != "" {
			wc, cErr = rcp.CreateWorkCellForRepo(ctx, st.RepoID, purpose, runID, zone.Secure, "")
		} else {
			wc, cErr = cellProv.CreateWorkCell(ctx, purpose, runID, zone.Secure, "")
		}
		if cErr == nil && strings.TrimSpace(wc.Path) != "" {
			repoLabel := strings.TrimSpace(st.RepoID)
			if repoLabel == "" {
				repoLabel = strings.TrimSpace(wc.RepoID)
			}
			if repoLabel == "" {
				repoLabel = "default"
			}
			return wc.Path, repoLabel, func() { _ = cellProv.Cleanup(context.Background(), wc) }, nil
		}
	}
	rtRoot := filepath.Join(os.TempDir(), fmt.Sprintf("nerv-runtime-%d", os.Getuid()))
	if err := os.MkdirAll(rtRoot, 0o700); err != nil {
		return "", "", nil, err
	}
	dir, err := os.MkdirTemp(rtRoot, purpose+"-*")
	if err != nil {
		return "", "", nil, err
	}
	return dir, "", func() { _ = os.RemoveAll(dir) }, nil
}

func (s *Service) buildLinkedCaseContextForSession(ctx context.Context, st archetype.Seat, sessID string) string {
	cleanSess := strings.TrimSpace(sessID)
	if cleanSess == "" || cleanSess == "default" {
		return ""
	}
	var targetCase *caseflow.Case
	if candID, ok := strings.CutPrefix(cleanSess, "case-"); ok && strings.TrimSpace(candID) != "" {
		if c, err := s.LoadCase(ctx, strings.TrimSpace(candID)); err == nil && c != nil {
			targetCase = c
		}
	}
	if targetCase == nil {
		if cids, err := s.store.ListCases(ctx); err == nil {
			for _, cid := range cids {
				if c, lErr := s.LoadCase(ctx, cid); lErr == nil && c != nil && c.AssignedSession == cleanSess {
					targetCase = c
					break
				}
			}
		}
	}
	if targetCase == nil || !zone.CanFlowDirect(targetCase.Zone, st.Zone) {
		return ""
	}
	var lines []string
	lines = append(lines, fmt.Sprintf("--- 연결된 케이스 [%s] ---", targetCase.ID))
	lines = append(lines, fmt.Sprintf("목표: %s (현재 단계: %s)", targetCase.Goal, targetCase.State))
	if strings.TrimSpace(targetCase.ExternalRef) != "" {
		lines = append(lines, "외부 트래커 참조: "+strings.TrimSpace(targetCase.ExternalRef))
	}
	if allIssues, iErr := s.ListIssues(ctx, st.Zone); iErr == nil {
		var issLines []string
		for _, iss := range allIssues {
			if iss.ActiveCaseID == targetCase.ID && zone.CanFlowDirect(iss.Zone, st.Zone) {
				line := fmt.Sprintf("  - %s (%s/%s): %s", iss.IssueID, iss.Severity, iss.Kind, iss.Title)
				if strings.TrimSpace(iss.ExternalRef) != "" {
					line += " [" + strings.TrimSpace(iss.ExternalRef) + "]"
				}
				issLines = append(issLines, line)
			}
		}
		slices.Sort(issLines)
		if len(issLines) > 0 {
			lines = append(lines, "연결된 이슈:")
			lines = append(lines, issLines...)
		}
	}
	if steer := s.FormatCaseSteeringPromptForSession(targetCase.ID, st.Zone, st.SeatID, cleanSess); steer != "" {
		lines = append(lines, steer)
	}
	return strings.Join(lines, "\n")
}

// BuildSeatSessionContext formats recent conversation turns for `(seatZone, seatID, sessionID)` so Uphill investigations
// and Downhill Pact tasks assigned to a specific session inherit that session's prior Q&A context within the same Zone.
func (s *Service) BuildSeatSessionContext(seatZone zone.Zone, seatID, sessionID string) string {
	cleanSeat := strings.TrimSpace(seatID)
	cleanSess := strings.TrimSpace(sessionID)
	if !seatZone.Valid() || cleanSeat == "" || cleanSess == "" {
		return ""
	}
	priorTurns := s.readSeatInquiriesForSeat(seatZone, cleanSeat)
	var sessionTurns []SeatInquiry
	for _, turn := range priorTurns {
		if turn.SessionID == cleanSess {
			sessionTurns = append(sessionTurns, turn)
		}
	}
	if len(sessionTurns) == 0 {
		return ""
	}
	if len(sessionTurns) > 6 {
		sessionTurns = sessionTurns[len(sessionTurns)-6:]
	}
	var lines []string
	for _, pt := range sessionTurns {
		lines = append(lines, "Q: "+strings.TrimSpace(pt.Question))
		lines = append(lines, "A: "+strings.TrimSpace(pt.Answer))
	}
	joined := trimUTF8Tail(strings.Join(lines, "\n"), 2048)
	return fmt.Sprintf("[좌석 세션 대화 맥락 - 세션: %s]\n%s", cleanSess, joined)
}

// BuildSeatSessionsMap aggregates known session IDs per visible Seat in `readerZone` (`"default"` always first, followed
// by sorted session IDs from direct inquiries and preloaded Case runs/steering/outputs) with ZERO extra Case ledger reads.
func (s *Service) BuildSeatSessionsMap(
	ctx context.Context,
	readerZone zone.Zone,
	seats map[string]archetype.Seat,
	inquiries map[string][]SeatInquiry,
	activeRuns []ActiveRunInfo,
	steeringNotes []CaseSteeringEntry,
	recentOutputs []CaseAgentOutputEntry,
) map[string][]string {
	out := make(map[string][]string)
	if !readerZone.Valid() {
		return out
	}
	if seats == nil {
		seats, _ = s.ListSeats(ctx, readerZone)
	}
	if inquiries == nil {
		inquiries, _ = s.ListSeatInquiries(ctx, readerZone)
	}
	seenBySeat := make(map[string]map[string]bool, len(seats))
	addSess := func(seatID, sessID string) {
		sid := strings.TrimSpace(seatID)
		st, ok := seats[sid]
		if !ok || (readerZone == zone.Open && st.Zone != zone.Open) {
			return
		}
		if seenBySeat[sid] == nil {
			seenBySeat[sid] = map[string]bool{"default": true}
		}
		clean := strings.TrimSpace(sessID)
		if clean != "" && validSessionIDPattern.MatchString(clean) {
			seenBySeat[sid][clean] = true
		}
	}
	for sid, st := range seats {
		if readerZone == zone.Open && st.Zone != zone.Open {
			continue
		}
		seenBySeat[sid] = map[string]bool{"default": true}
	}
	for sid, list := range inquiries {
		for _, inq := range list {
			addSess(sid, inq.SessionID)
		}
	}
	for _, ar := range activeRuns {
		addSess(ar.SeatID, ar.SessionID)
	}
	for _, stNote := range steeringNotes {
		addSess(stNote.SeatID, stNote.SessionID)
	}
	for _, ro := range recentOutputs {
		addSess(ro.SeatID, ro.SessionID)
	}
	for sid, set := range seenBySeat {
		var extras []string
		for k := range set {
			if k != "default" {
				extras = append(extras, k)
			}
		}
		slices.Sort(extras)
		list := make([]string, 0, 1+len(extras))
		list = append(list, "default")
		list = append(list, extras...)
		out[sid] = list
	}
	return out
}

// AskSeatDirectly sends a free-form operator question directly to any provisioned Agent Seat (`seatID`),
// supporting independent multi-session threads (`sessionID`) on the same Seat without requiring an active Case
// or Decision card. Transcripts are isolated by `(seat.Zone, seat.SeatID)`.
func (s *Service) AskSeatDirectly(ctx context.Context, readerZone zone.Zone, seatID, sessionID, question string) (SeatInquiry, error) {
	if !readerZone.Valid() {
		return SeatInquiry{}, zone.ErrInvalidZone
	}
	cleanSeatID := strings.TrimSpace(seatID)
	q := strings.TrimSpace(question)
	if cleanSeatID == "" || q == "" {
		return SeatInquiry{}, errors.New("seat_id and question are required")
	}
	sessID, err := normalizeSeatSessionID(sessionID)
	if err != nil {
		return SeatInquiry{}, err
	}

	seats, err := s.ListSeats(ctx, readerZone)
	if err != nil {
		return SeatInquiry{}, err
	}
	st, exists := seats[cleanSeatID]
	if !exists || (readerZone == zone.Open && st.Zone != zone.Open) {
		return SeatInquiry{}, fmt.Errorf("seat %q is not provisioned", cleanSeatID)
	}
	if err := s.checkZoneAllowedByTier(st.Zone); err != nil {
		return SeatInquiry{}, err
	}
	if st.Zone == zone.Open && s.declass != nil {
		if scan := s.declass.Scan(q); !scan.Passed {
			return SeatInquiry{}, fmt.Errorf("%w: outbound question to open seat %q blocked by declassification scanner (%s)",
				zone.ErrZoneWriteDownDenied, st.SeatID, strings.Join(scan.Findings, "; "))
		}
	}

	priorTurns := s.readSeatInquiriesForSeat(st.Zone, st.SeatID)
	var sessionTurns []SeatInquiry
	for _, turn := range priorTurns {
		if turn.SessionID == sessID {
			sessionTurns = append(sessionTurns, turn)
		}
	}
	if len(sessionTurns) > 6 {
		sessionTurns = sessionTurns[len(sessionTurns)-6:]
	}

	var contextLines []string
	if strings.TrimSpace(st.RepoID) != "" {
		contextLines = append(contextLines, fmt.Sprintf("좌석 ID: %s (역할: %s, 구역: %s, 런타임: %s, 담당 프로젝트 저장소: %s)",
			st.SeatID, st.ArchetypeID, st.Zone, st.Delegate, st.RepoID))
	} else {
		contextLines = append(contextLines, fmt.Sprintf("좌석 ID: %s (역할: %s, 구역: %s, 런타임: %s)",
			st.SeatID, st.ArchetypeID, st.Zone, st.Delegate))
	}
	if len(st.AllowedNamespaces) > 0 {
		contextLines = append(contextLines, "산출물 허브 논리 범위(파일시스템 하위폴더가 아닌 허브 URI 접두사): "+strings.Join(st.AllowedNamespaces, ", "))
	}
	if caseCtx := s.buildLinkedCaseContextForSession(ctx, st, sessID); caseCtx != "" {
		contextLines = append(contextLines, caseCtx)
	}
	var recalledCount int
	if s.dossiers != nil {
		if dos, dErr := s.dossiers.LoadDossier(ctx, st.SeatID, st.Zone); dErr == nil && dos != nil {
			rb := dos.Recall(q)
			recalledCount = len(rb.CitedPrincipleIDs)
			if strings.TrimSpace(rb.FormattedPrompt) != "" {
				contextLines = append(contextLines, rb.FormattedPrompt)
			}
		}
	}
	if len(sessionTurns) > 0 {
		contextLines = append(contextLines, fmt.Sprintf("--- 세션 [%s] 이전 대화 맥락 ---", sessID))
		for _, pt := range sessionTurns {
			contextLines = append(contextLines, "Q: "+pt.Question)
			contextLines = append(contextLines, "A: "+pt.Answer)
		}
	}

	inqID := newRandomInquiryID("seat_" + st.SeatID)
	var answer, consultErrStr string
	source := "dossier_brief"
	recordedDelegate := "coordinator"

	if len(s.delegates) > 0 {
		if del, hasDel := s.delegates[st.Delegate]; hasDel {
			askDir, repoLabel, cleanupDir, dErr := s.prepareSeatConsultWorkspace(ctx, st, "seat-ask", inqID)
			if dErr == nil {
				defer cleanupDir()
				briefText := strings.Join(contextLines, "\n")
				var prompt string
				if repoLabel != "" {
					prompt = fmt.Sprintf(
						"당신은 NERV 담당 에이전트 '%s' (세션 '%s')입니다. 현재 작업 디렉터리(.)는 담당 프로젝트 저장소(%s)의 격리 워크트리 루트입니다. 질문에 답하기 위해 필요한 코드, 설정, 문서를 현재 작업공간(.)에서 직접 읽기 전용으로 탐색해 확인하고 명확하게 답하세요(파일 생성/수정 금지).\n\n[컨텍스트 요약]\n%s\n\n[질문]\n%s",
						st.SeatID, sessID, repoLabel, briefText, q,
					)
				} else {
					_ = os.WriteFile(filepath.Join(askDir, "brief.txt"), []byte(briefText), 0o600)
					prompt = fmt.Sprintf(
						"당신은 NERV 담당 에이전트 '%s' (세션 '%s')입니다. 아래 컨텍스트 요약을 바탕으로 관리자의 질문에 명확하고 간결하게 답하세요.\n\n[컨텍스트 요약]\n%s\n\n[질문]\n%s",
						st.SeatID, sessID, briefText, q,
					)
				}
				seatEP, epErr := s.resolveSeatEndpoint(st.Zone, st.EndpointProfile)
				var out port.RunOutput
				var cErr error
				if epErr != nil {
					cErr = epErr
				} else {
					out, cErr = del.Consult(ctx, port.ConsultRequest{
						RunID:    inqID,
						Workdir:  askDir,
						Zone:     st.Zone,
						Prompt:   prompt,
						Endpoint: seatEP,
						Model:    st.Model,
					})
				}
				if cErr != nil {
					consultErrStr = cErr.Error()
					if errors.Is(cErr, port.ErrConsultMutatedTree) {
						alertInq := SeatInquiry{
							InquiryID: inqID,
							SeatID:    st.SeatID,
							SessionID: sessID,
							Zone:      st.Zone,
							Delegate:  st.Delegate,
							Question:  q,
							Answer:    "보안 경보: 읽기 전용 좌석 질의 중 작업 디렉터리 변조가 감지되어 응답을 폐기했습니다.",
							Source:    "security_alert",
							Error:     consultErrStr,
							AskedAt:   time.Now().Format(time.RFC3339),
						}
						_ = s.appendSeatInquiryRecord(alertInq)
						return SeatInquiry{}, fmt.Errorf("%w: %v", port.ErrConsultMutatedTree, cErr)
					}
				} else if strings.TrimSpace(out.Text) != "" {
					answer = strings.TrimSpace(out.Text)
					source = "delegate_consult"
					recordedDelegate = st.Delegate
				}
			}
		}
	}

	if answer == "" {
		var b strings.Builder
		if consultErrStr != "" {
			fmt.Fprintf(&b, "[에이전트 런타임 호출 실패 - 에이전트 지식 요약으로 대체] %s (%s / %s, 세션 %s)\n",
				st.SeatID, st.ArchetypeID, st.Delegate, sessID)
		} else {
			fmt.Fprintf(&b, "[에이전트 지식 요약 - 에이전트 런타임 미연결] %s (%s / %s, 세션 %s)\n",
				st.SeatID, st.ArchetypeID, st.Delegate, sessID)
		}
		if len(st.AllowedNamespaces) > 0 {
			fmt.Fprintf(&b, "- 담당 범위: %s\n", strings.Join(st.AllowedNamespaces, ", "))
		}
		fmt.Fprintf(&b, "- 참조된 에이전트 지식 항목: %d개 / 현재 세션 누적 대화: %d턴\n", recalledCount, len(sessionTurns))
		if consultErrStr != "" {
			fmt.Fprintf(&b, "- 에이전트 런타임(%s) 호출 중 오류가 발생해 저장된 에이전트 지식 요약만 표시합니다.", st.Delegate)
		} else {
			fmt.Fprintf(&b, "- 실시간 응답을 받으려면 실행 엔진이 연결된 웹 서버 또는 `nerv seat ask`를 사용하세요.")
		}
		answer = b.String()
	}

	inq := SeatInquiry{
		InquiryID: inqID,
		SeatID:    st.SeatID,
		SessionID: sessID,
		Zone:      st.Zone,
		Delegate:  recordedDelegate,
		Question:  q,
		Answer:    answer,
		Source:    source,
		Error:     consultErrStr,
		AskedAt:   time.Now().Format(time.RFC3339),
	}
	if err := s.appendSeatInquiryRecord(inq); err != nil {
		return SeatInquiry{}, err
	}
	return inq, nil
}

// ListSeatInquiries returns direct consultation transcripts keyed by SeatID for all Seats visible to readerZone.
func (s *Service) ListSeatInquiries(ctx context.Context, readerZone zone.Zone) (map[string][]SeatInquiry, error) {
	if !readerZone.Valid() {
		return nil, zone.ErrInvalidZone
	}
	seats, err := s.ListSeats(ctx, readerZone)
	if err != nil {
		return nil, err
	}
	out := make(map[string][]SeatInquiry)
	for seatID, st := range seats {
		if readerZone == zone.Open && st.Zone != zone.Open {
			continue
		}
		turns := s.readSeatInquiriesForSeat(st.Zone, seatID)
		if len(turns) > 0 {
			out[seatID] = turns
		}
	}
	return out, nil
}

func sanitizeSeatFilename(seatID string) string {
	base := filepath.Base(strings.TrimSpace(seatID))
	base = strings.ReplaceAll(base, "..", "_")
	if base == "" || base == "." || base == string(filepath.Separator) {
		return "unknown_seat"
	}
	return base
}

func (s *Service) seatInquiryFilePath(z zone.Zone, seatID string) string {
	return filepath.Join(s.stateRoot, "seat-inquiries", string(z), sanitizeSeatFilename(seatID)+".jsonl")
}

func (s *Service) appendSeatInquiryRecord(inq SeatInquiry) error {
	inq.Question = s.redactObservabilityText(inq.Question)
	inq.Answer = s.redactObservabilityText(inq.Answer)
	inq.Error = s.redactObservabilityText(inq.Error)

	s.inquiryMu.Lock()
	defer s.inquiryMu.Unlock()

	memKey := string(inq.Zone) + "/" + inq.SeatID
	if s.stateRoot == "" {
		s.memSeatInquiries[memKey] = append(s.memSeatInquiries[memKey], inq)
		return nil
	}
	p := s.seatInquiryFilePath(inq.Zone, inq.SeatID)
	if err := os.MkdirAll(filepath.Dir(p), 0o700); err != nil {
		return err
	}
	line, err := json.Marshal(inq)
	if err != nil {
		return err
	}
	f, err := os.OpenFile(p, os.O_CREATE|os.O_WRONLY|os.O_APPEND, 0o600)
	if err != nil {
		return err
	}
	defer f.Close()
	if _, err := f.Write(append(line, '\n')); err != nil {
		return err
	}
	return f.Sync()
}

func (s *Service) readSeatInquiriesForSeat(z zone.Zone, seatID string) []SeatInquiry {
	s.inquiryMu.Lock()
	defer s.inquiryMu.Unlock()

	memKey := string(z) + "/" + seatID
	if s.stateRoot == "" {
		return slices.Clone(s.memSeatInquiries[memKey])
	}
	p := s.seatInquiryFilePath(z, seatID)
	f, err := os.Open(p)
	if err != nil {
		return nil
	}
	defer f.Close()

	var out []SeatInquiry
	sc := bufio.NewScanner(f)
	sc.Buffer(make([]byte, 0, 64*1024), 1024*1024)
	for sc.Scan() {
		line := strings.TrimSpace(sc.Text())
		if line == "" {
			continue
		}
		var item SeatInquiry
		if json.Unmarshal([]byte(line), &item) == nil && item.SeatID != "" {
			out = append(out, item)
		}
	}
	return out
}
