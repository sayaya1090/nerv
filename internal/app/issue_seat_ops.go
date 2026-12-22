package app

import (
	"bufio"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/sayaya1090/nerv/internal/core/archetype"
	"github.com/sayaya1090/nerv/internal/core/caseflow"
	"github.com/sayaya1090/nerv/internal/core/delivery"
	"github.com/sayaya1090/nerv/internal/core/pact"
	"github.com/sayaya1090/nerv/internal/core/workspace"
	"github.com/sayaya1090/nerv/internal/core/zone"
	"github.com/sayaya1090/nerv/internal/port"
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

var validSessionIDPattern = regexp.MustCompile(`^[A-Za-z0-9._-]{1,64}$`)

// InquiryStreamBlock preserves chronological interleaving of thinking, tool calls,
// and intermediate/final text blocks emitted during an agent turn.
type InquiryStreamBlock struct {
	Kind  string   `json:"kind"` // "thinking" | "tool" | "text"
	Text  string   `json:"text,omitempty"`
	Lines []string `json:"lines,omitempty"`
}

// SeatInquiry records a direct free-form consultation turn between an operator and a provisioned Seat.
type SeatInquiry struct {
	OutputID      string               `json:"output_id,omitempty"`
	WorkspaceID   string               `json:"workspace_id,omitempty"`
	RequestID     string               `json:"request_id,omitempty"`
	CaseID        string               `json:"case_id,omitempty"`
	RunID         string               `json:"run_id,omitempty"`
	Status        string               `json:"status,omitempty"`
	CacheUsage    *port.CacheUsage     `json:"cache_usage,omitempty"`
	InquiryID     string               `json:"inquiry_id"`
	SeatID        string               `json:"seat_id"`
	SessionID     string               `json:"session_id"`
	Zone          zone.Zone            `json:"zone"`
	Delegate      string               `json:"delegate"`
	Question      string               `json:"question"`
	Answer        string               `json:"answer"`
	ToolCalls     []string             `json:"tool_calls,omitempty"`
	Thinking      string               `json:"thinking,omitempty"`
	StreamBlocks  []InquiryStreamBlock `json:"stream_blocks,omitempty"`
	UICommands    []UICommand          `json:"ui_commands,omitempty"`
	ChangeTarget  string               `json:"change_target,omitempty"`
	ChangeSummary string               `json:"change_summary,omitempty"`
	ChangePath    string               `json:"change_path,omitempty"`
	Source        string               `json:"source"` // delegate_consult, runtime_unavailable, security_alert, or a historical source
	Error         string               `json:"error,omitempty"`
	AskedAt       string               `json:"asked_at"`

	SteeringStatus string `json:"steering_status,omitempty"`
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

// An explicit choice or the case's binding takes precedence over the seat's usual session.
func (s *Service) caseRunSession(ctx context.Context, explicit string, c *caseflow.Case, seat archetype.Seat) (string, error) {
	raw := strings.TrimSpace(explicit)
	if raw == "" && c != nil && c.AssignedSeat == seat.SeatID {
		raw = strings.TrimSpace(c.AssignedSession)
	}
	if raw == "" {
		raw = s.preferredCaseSession(ctx, c, seat)
	}
	return normalizeSeatSessionID(raw)
}

func (s *Service) preferredCaseSession(ctx context.Context, c *caseflow.Case, st archetype.Seat) string {
	if c != nil && c.WorkspaceID != "" {
		return workspace.SeatSessionID(c.WorkspaceID, st.SeatID)
	}
	return s.PreferredSeatSessionForSeat(ctx, st)
}

func (s *Service) consultSessionLock(key string) *sync.Mutex {
	s.consultLocksMu.Lock()
	defer s.consultLocksMu.Unlock()
	if s.consultLocks == nil {
		s.consultLocks = make(map[string]*sync.Mutex)
	}
	mu, ok := s.consultLocks[key]
	if !ok {
		mu = &sync.Mutex{}
		s.consultLocks[key] = mu
	}
	return mu
}

func (s *Service) hasPersistedNativeConsultSession(st archetype.Seat, sessionID string) bool {
	del := strings.ToLower(strings.TrimSpace(st.Delegate))
	switch del {
	case "agy", "magi", "claude", "codex", "opencode":
	default:
		return false
	}
	sessionHome := s.resolveSeatSessionHome(st, sessionID)
	if sessionHome == "" {
		return false
	}
	raw, err := os.ReadFile(filepath.Join(sessionHome, ".nerv-session-binding.json"))
	if err != nil {
		return false
	}
	var b struct {
		Harness         string `json:"harness"`
		NativeSessionID string `json:"native_session_id"`
	}
	return json.Unmarshal(raw, &b) == nil && b.Harness == del && strings.TrimSpace(b.NativeSessionID) != ""
}

const nervManagedInstructionsHeader = "<!-- nerv-seat-instructions -->\n"

// sessionHomeInstructionsPath returns the isolated session-home global instructions file path
// for harnesses that natively load persistent system-level instructions from HOME (outside the
// git worktree, so protected-path invariants are never violated and compaction never drops them).
func sessionHomeInstructionsPath(sessionHome, delegateName string) (string, bool) {
	if strings.TrimSpace(sessionHome) == "" {
		return "", false
	}
	switch strings.ToLower(strings.TrimSpace(delegateName)) {
	case "claude":
		return filepath.Join(sessionHome, ".claude", "CLAUDE.md"), true
	case "agy":
		return filepath.Join(sessionHome, ".gemini", "GEMINI.md"), true
	case "codex":
		return filepath.Join(sessionHome, ".codex", "AGENTS.md"), true
	case "opencode":
		return filepath.Join(sessionHome, ".config", "opencode", "AGENTS.md"), true
	default:
		return "", false
	}
}

// stageSeatSessionHomeInstructions writes (or clears) seat.Instructions into the isolated
// sessionHome instructions file for supported harnesses. Returns true when handled natively via
// sessionHome so callers can omit duplicate user-prompt injection.
func (s *Service) stageSeatSessionHomeInstructions(st archetype.Seat, sessionID string) (string, bool) {
	sessionHome := s.resolveSeatSessionHome(st, sessionID)
	targetPath, supported := sessionHomeInstructionsPath(sessionHome, st.Delegate)
	if !supported {
		return "", false
	}
	inst := strings.TrimSpace(st.Instructions)
	if inst == "" {
		if existing, err := os.ReadFile(targetPath); err == nil && strings.HasPrefix(string(existing), nervManagedInstructionsHeader) {
			_ = os.Remove(targetPath)
		}
		return targetPath, true
	}
	desired := nervManagedInstructionsHeader + inst + "\n"
	if existing, err := os.ReadFile(targetPath); err == nil && string(existing) == desired {
		return targetPath, true
	}
	if err := os.MkdirAll(filepath.Dir(targetPath), 0o700); err != nil {
		return "", false
	}
	tmp, err := os.CreateTemp(filepath.Dir(targetPath), ".nerv-inst-*")
	if err != nil {
		return "", false
	}
	tmpPath := tmp.Name()
	if _, err := tmp.WriteString(desired); err != nil {
		_ = tmp.Close()
		_ = os.Remove(tmpPath)
		return "", false
	}
	if err := tmp.Chmod(0o600); err != nil {
		_ = tmp.Close()
		_ = os.Remove(tmpPath)
		return "", false
	}
	if err := tmp.Close(); err != nil {
		_ = os.Remove(tmpPath)
		return "", false
	}
	if err := os.Rename(tmpPath, targetPath); err != nil {
		_ = os.Remove(tmpPath)
		return "", false
	}
	return targetPath, true
}

// InvalidateSeatInstructionsMarker removes the per-session instructions delivery digest marker
// so fallback harnesses re-inject seat.Instructions once on the next turn after context compaction.
func (s *Service) InvalidateSeatInstructionsMarker(z zone.Zone, seatID, delegateName, sessionID string) bool {
	if !z.Valid() || strings.TrimSpace(seatID) == "" || strings.TrimSpace(delegateName) == "" || strings.TrimSpace(sessionID) == "" {
		return false
	}
	sessionHome := s.resolveSeatSessionHome(archetype.Seat{
		SeatID:   seatID,
		Zone:     z,
		Delegate: delegateName,
	}, sessionID)
	if sessionHome == "" {
		return false
	}
	markerPath := filepath.Join(sessionHome, ".nerv-instructions.sha256")
	if err := os.Remove(markerPath); err == nil {
		return true
	}
	return false
}

// seatInstructionsForTurn delivers seat.Instructions into the isolated sessionHome global
// instructions file for supported harnesses (immune to context compaction, no duplicate user
// prompt injection), or falls back to once-per-persisted-session user-prompt injection tracked
// by `.nerv-instructions.sha256` (which is invalidated automatically on compaction completion).
// Callers must invoke markDelivered() after the delegate turn completes cleanly.
func (s *Service) seatInstructionsForTurn(st archetype.Seat, sessionID string, resetFresh bool) (string, func()) {
	if _, staged := s.stageSeatSessionHomeInstructions(st, sessionID); staged {
		return "", func() {}
	}
	inst := strings.TrimSpace(st.Instructions)
	if inst == "" {
		return "", func() {}
	}
	sessionHome := s.resolveSeatSessionHome(st, sessionID)
	if sessionHome == "" {
		return inst, func() {}
	}
	sum := sha256.Sum256([]byte(inst))
	digest := hex.EncodeToString(sum[:])
	markerPath := filepath.Join(sessionHome, ".nerv-instructions.sha256")
	if !resetFresh && s.hasPersistedNativeConsultSession(st, sessionID) {
		if raw, err := os.ReadFile(markerPath); err == nil && strings.TrimSpace(string(raw)) == digest {
			return "", func() {}
		}
	}
	return inst, func() {
		if os.MkdirAll(sessionHome, 0o700) == nil {
			_ = os.WriteFile(markerPath, []byte(digest+"\n"), 0o600)
		}
	}
}

// preparePersistentSeatSessionWorkspace binds read-only `secure` Seat Consult turns directly to the Seat's
// canonical repository root (`repoRoot`) under NERV's outer OS kernel read-only Seatbelt/bwrap confinement,
// serializing turns per `(zone, seat, session)`. Running directly in `repoRoot` keeps `Working directory:` in
// the system prompt and encoded project session directories (`.magi-data/projects/<enc>`, `.claude/projects/<enc>`)
// byte-for-byte identical to existing terminal CLI sessions so Question #1 hits the LLM Prefix KV Cache immediately.
func (s *Service) preparePersistentSeatSessionWorkspace(ctx context.Context, st archetype.Seat, sessionID, runID string) (string, string, func(), error) {
	if provider := s.workspaceProvider(st); provider != nil || st.Folder != "" {
		cell, release, err := s.acquireSeatCell(ctx, provider, st, "", false)
		return cell.Path, firstNonEmptyStr(st.RepoID, "default"), release, err
	}
	if st.Zone == zone.Secure {
		if repoRoot := s.seatRepoRootPath(st); repoRoot != "" {
			if stInfo, sErr := os.Stat(repoRoot); sErr == nil && stInfo != nil && stInfo.IsDir() {
				safeSeat := sanitizeSeatFilename(st.SeatID)
				safeSess := sanitizeSeatFilename(sessionID)
				lockKey := string(st.Zone) + "\x00" + safeSeat + "\x00" + safeSess
				mu := s.consultSessionLock(lockKey)
				mu.Lock()
				unlocked := false
				unlockOnce := func() {
					if !unlocked {
						unlocked = true
						mu.Unlock()
					}
				}
				repoLabel := strings.TrimSpace(st.RepoID)
				if repoLabel == "" {
					repoLabel = "default"
				}
				return repoRoot, repoLabel, unlockOnce, nil
			}
		}
	}
	return s.prepareSeatConsultWorkspace(ctx, st, "seat-ask", runID)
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
		if c, err := s.LoadCase(ctx, strings.TrimSpace(candID)); err == nil && c != nil && c.AssignedSeat == st.SeatID {
			targetCase = c
		}
	}
	if targetCase == nil {
		if cids, err := s.store.ListCases(ctx); err == nil {
			for _, cid := range cids {
				if c, lErr := s.LoadCase(ctx, cid); lErr == nil && c != nil && c.AssignedSeat == st.SeatID && c.AssignedSession == cleanSess && c.Zone == st.Zone {
					// A shared session alone cannot identify the intended case.
					if targetCase != nil {
						return ""
					}
					targetCase = c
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

func isSubstantiveSessionTurn(turn SeatInquiry) bool {
	if turn.Source == "security_alert" || turn.Source == "cancelled" || turn.Status == "cancelled" || turn.Source == "interrupted" || turn.Status == "interrupted" {
		return false
	}
	if (turn.Source == "runtime_unavailable" || turn.Source == "dossier_brief" || turn.Source == "context_brief") && turn.Delegate == "coordinator" {
		return false
	}
	return strings.TrimSpace(turn.Question) != "" && strings.TrimSpace(turn.Answer) != ""
}

// BuildSeatSessionContext formats recent conversation turns for `(seatZone, seatID, sessionID)` so Uphill investigations
// and Downhill Pact tasks assigned to a specific session inherit that session's prior Q&A context within the same Zone.
func (s *Service) BuildSeatSessionContext(seatZone zone.Zone, seatID, sessionID string) string {
	cleanSeat := strings.TrimSpace(seatID)
	cleanSess := strings.TrimSpace(sessionID)
	if !seatZone.Valid() || cleanSeat == "" || cleanSess == "" {
		return ""
	}
	var sessionTurns []SeatInquiry
	if seatZone == zone.Secure && cleanSess != "default" {
		if seats, sErr := s.ListSeats(context.Background(), zone.Secure); sErr == nil {
			if st, ok := seats[cleanSeat]; ok && st.Zone == zone.Secure {
				sessionTurns = append(sessionTurns, s.LoadHarnessSessionTurns(st, cleanSess, 6)...)
			}
		}
	}
	priorTurns := s.readSeatInquiriesForSeat(seatZone, cleanSeat)
	for _, turn := range priorTurns {
		if turn.SessionID == cleanSess && isSubstantiveSessionTurn(turn) {
			sessionTurns = append(sessionTurns, turn)
		}
	}
	for _, ro := range s.readAllZoneCaseOutputs(seatZone) {
		if ro.SeatID == cleanSeat && ro.SessionID == cleanSess && ro.Status == "completed" && strings.TrimSpace(ro.Excerpt) != "" {
			sessionTurns = append(sessionTurns, SeatInquiry{
				SeatID:    cleanSeat,
				SessionID: cleanSess,
				Zone:      seatZone,
				Question:  strings.TrimSpace(ro.RequestSummary),
				Answer:    strings.TrimSpace(ro.Excerpt),
				Source:    "case_output",
				AskedAt:   ro.CreatedAt,
			})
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

func extractCenteredSnippet(haystack, needle string, maxRunes int) string {
	collapsed := strings.Join(strings.Fields(strings.TrimSpace(haystack)), " ")
	if collapsed == "" {
		return ""
	}
	lowerHay := strings.ToLower(collapsed)
	lowerNeedle := strings.ToLower(strings.TrimSpace(needle))
	idx := -1
	if lowerNeedle != "" {
		for _, tok := range strings.Fields(lowerNeedle) {
			if pos := strings.Index(lowerHay, tok); pos >= 0 {
				idx = pos
				break
			}
		}
	}
	runes := []rune(collapsed)
	if len(runes) <= maxRunes {
		return collapsed
	}
	if idx < 0 {
		return string(runes[:maxRunes]) + "..."
	}
	runeIdx := len([]rune(collapsed[:min(idx, len(collapsed))]))
	start := max(0, runeIdx-maxRunes/3)
	if start+maxRunes > len(runes) {
		start = max(0, len(runes)-maxRunes)
	}
	end := min(len(runes), start+maxRunes)
	prefix := ""
	suffix := ""
	if start > 0 {
		prefix = "..."
	}
	if end < len(runes) {
		suffix = "..."
	}
	return prefix + string(runes[start:end]) + suffix
}

// Keep an established default thread. For seats using named sessions, prefer existing activity.
func PreferredSeatSessions(meta map[string][]SeatSessionSummary) map[string]string {
	out := make(map[string]string, len(meta))
	for sid, list := range meta {
		bestID := "default"
		bestTS := ""
		for _, item := range list {
			if strings.TrimSpace(item.SessionID) == "" {
				continue
			}
			if item.SessionID == "default" && item.UpdatedAt != "" {
				bestID = "default"
				bestTS = item.UpdatedAt
				break
			}
			if item.UpdatedAt != "" && item.UpdatedAt > bestTS {
				bestTS = item.UpdatedAt
				bestID = item.SessionID
			}
		}
		if bestTS == "" {
			for _, item := range list {
				if item.SessionID != "" && item.SessionID != "default" {
					bestID = item.SessionID
					break
				}
			}
		}
		out[sid] = bestID
	}
	return out
}

// PreferredSessions uses a running session first, including a worker whose first
// turn has not yet produced a transcript. Within that set use the usual ordering.
func (s *Service) PreferredSessions(z zone.Zone, meta map[string][]SeatSessionSummary) map[string]string {
	selected := PreferredSeatSessions(meta)
	for seat, ids := range s.ResidentSessions(z) {
		items, visible := meta[seat]
		if !visible || slices.Contains(ids, selected[seat]) {
			continue
		}
		selected[seat] = ids[0]
		for _, item := range items {
			if slices.Contains(ids, item.SessionID) {
				selected[seat] = item.SessionID
				break
			}
		}
	}
	return selected
}

// PreferredSeatSessionForSeat selects a reusable session inside the seat’s zone.
func (s *Service) PreferredSeatSessionForSeat(ctx context.Context, st archetype.Seat) string {
	seatMap := map[string]archetype.Seat{st.SeatID: st}
	_, meta := s.BuildSeatSessionsAndMeta(ctx, st.Zone, seatMap, nil, nil, nil, nil)
	if pref := s.PreferredSessions(st.Zone, meta)[st.SeatID]; pref != "" {
		return pref
	}
	return "default"
}

// SearchSeatSessions searches across ALL sessions belonging to `seatID` within `readerZone`, matching `query`
// against session IDs, titles, NERV inquiry turns, case outputs, AND native CLI `/resume` session transcripts.
func (s *Service) SearchSeatSessions(ctx context.Context, readerZone zone.Zone, seatID, query string) ([]SeatSessionSummary, error) {
	if !readerZone.Valid() {
		return nil, zone.ErrInvalidZone
	}
	cleanSeat := strings.TrimSpace(seatID)
	if cleanSeat == "" {
		return nil, errors.New("seat_id is required")
	}
	seats, err := s.ListSeats(ctx, readerZone)
	if err != nil {
		return nil, err
	}
	st, ok := seats[cleanSeat]
	if !ok || (readerZone == zone.Open && st.Zone != zone.Open) {
		return nil, fmt.Errorf("seat %q is not provisioned", cleanSeat)
	}
	seatOnly := map[string]archetype.Seat{cleanSeat: st}
	_, metaMap := s.BuildSeatSessionsAndMeta(ctx, readerZone, seatOnly, nil, s.ListActiveRuns(readerZone), nil, nil)
	candidates := metaMap[cleanSeat]

	qTrim := strings.TrimSpace(query)
	if qTrim == "" {
		sorted := slices.Clone(candidates)
		slices.SortFunc(sorted, func(a, b SeatSessionSummary) int {
			if a.UpdatedAt != b.UpdatedAt {
				return strings.Compare(b.UpdatedAt, a.UpdatedAt)
			}
			if a.SessionID == "default" {
				return 1
			}
			if b.SessionID == "default" {
				return -1
			}
			return strings.Compare(a.SessionID, b.SessionID)
		})
		if len(sorted) > 50 {
			sorted = sorted[:50]
		}
		return sorted, nil
	}

	tokens := strings.Fields(strings.ToLower(qTrim))
	matchesAllTokens := func(blobLower string) bool {
		for _, tok := range tokens {
			if !strings.Contains(blobLower, tok) {
				return false
			}
		}
		return true
	}

	inquiries := s.readSeatInquiriesForSeat(st.Zone, st.SeatID)
	inquiriesBySess := make(map[string][]SeatInquiry)
	for _, inq := range inquiries {
		sid := strings.TrimSpace(inq.SessionID)
		if sid == "" {
			sid = "default"
		}
		inquiriesBySess[sid] = append(inquiriesBySess[sid], inq)
	}
	outputsBySess := make(map[string][]CaseAgentOutputEntry)
	for _, ro := range s.readAllZoneCaseOutputs(st.Zone) {
		if ro.SeatID == st.SeatID && strings.TrimSpace(ro.SessionID) != "" {
			outputsBySess[strings.TrimSpace(ro.SessionID)] = append(outputsBySess[strings.TrimSpace(ro.SessionID)], ro)
		}
	}

	type scoredMatch struct {
		rank int
		item SeatSessionSummary
	}
	var matched []scoredMatch
	harnessTranscriptScans := 0

	for _, cand := range candidates {
		idLower := strings.ToLower(cand.SessionID)
		titleLower := strings.ToLower(cand.Title)
		prevLower := strings.ToLower(cand.Preview)

		if matchesAllTokens(idLower) {
			cp := cand
			if cp.MatchSnippet == "" && cp.Preview != "" {
				cp.MatchSnippet = cp.Preview
			}
			rank := 1
			if idLower == strings.ToLower(qTrim) || strings.HasPrefix(idLower, strings.ToLower(qTrim)) {
				rank = 0
			}
			matched = append(matched, scoredMatch{rank: rank, item: cp})
			continue
		}
		if matchesAllTokens(idLower + " " + titleLower + " " + prevLower) {
			cp := cand
			srcText := cand.Title
			if !matchesAllTokens(titleLower) && cand.Preview != "" {
				srcText = cand.Preview
			}
			cp.MatchSnippet = extractCenteredSnippet(srcText, qTrim, 96)
			matched = append(matched, scoredMatch{rank: 2, item: cp})
			continue
		}

		var turnTexts []string
		for _, inq := range inquiriesBySess[cand.SessionID] {
			turnTexts = append(turnTexts, inq.Question, inq.Answer)
		}
		for _, ro := range outputsBySess[cand.SessionID] {
			turnTexts = append(turnTexts, ro.RequestSummary, ro.Excerpt)
		}
		if readerZone == zone.Secure && st.Zone == zone.Secure && cand.SessionID != "default" && harnessTranscriptScans < 40 {
			harnessTranscriptScans++
			for _, ht := range s.LoadHarnessSessionTurns(st, cand.SessionID, 40) {
				turnTexts = append(turnTexts, ht.Question, ht.Answer)
			}
		}
		if len(turnTexts) == 0 {
			continue
		}
		fullBlob := strings.Join(turnTexts, "\n")
		if matchesAllTokens(strings.ToLower(fullBlob)) {
			cp := cand
			bestLine := fullBlob
			for _, piece := range turnTexts {
				if strings.TrimSpace(piece) != "" && strings.Contains(strings.ToLower(piece), tokens[0]) {
					bestLine = piece
				}
			}
			cp.MatchSnippet = extractCenteredSnippet(bestLine, qTrim, 96)
			matched = append(matched, scoredMatch{rank: 3, item: cp})
		}
	}

	slices.SortFunc(matched, func(a, b scoredMatch) int {
		if a.rank != b.rank {
			return a.rank - b.rank
		}
		if a.item.UpdatedAt != b.item.UpdatedAt {
			return strings.Compare(b.item.UpdatedAt, a.item.UpdatedAt)
		}
		return strings.Compare(a.item.SessionID, b.item.SessionID)
	})
	out := make([]SeatSessionSummary, 0, min(len(matched), 30))
	for i := 0; i < len(matched) && i < 30; i++ {
		out = append(out, matched[i].item)
	}
	return out, nil
}

// BuildSeatSessionsMap aggregates known session IDs per visible Seat in `readerZone` (`"default"` always first, followed
// by newest `/resume` harness sessions + NERV sessions) with ZERO extra Case ledger reads.
func (s *Service) BuildSeatSessionsMap(
	ctx context.Context,
	readerZone zone.Zone,
	seats map[string]archetype.Seat,
	inquiries map[string][]SeatInquiry,
	activeRuns []ActiveRunInfo,
	steeringNotes []CaseSteeringEntry,
	recentOutputs []CaseAgentOutputEntry,
) map[string][]string {
	sessIDs, _ := s.BuildSeatSessionsAndMeta(ctx, readerZone, seats, inquiries, activeRuns, steeringNotes, recentOutputs)
	return sessIDs
}

// BuildSeatSessionsAndMeta aggregates both ordered session IDs (`"default"` first, then `/resume` harness sessions
// newest-first, then NERV sessions) and rich `SeatSessionSummary` metadata per Seat with ZERO extra Case ledger reads.
func (s *Service) BuildSeatSessionsAndMeta(
	ctx context.Context,
	readerZone zone.Zone,
	seats map[string]archetype.Seat,
	inquiries map[string][]SeatInquiry,
	activeRuns []ActiveRunInfo,
	steeringNotes []CaseSteeringEntry,
	recentOutputs []CaseAgentOutputEntry,
) (map[string][]string, map[string][]SeatSessionSummary) {
	outIDs := make(map[string][]string)
	outMeta := make(map[string][]SeatSessionSummary)
	if !readerZone.Valid() {
		return outIDs, outMeta
	}
	if seats == nil {
		seats, _ = s.ListSeats(ctx, readerZone)
	}
	if inquiries == nil {
		inquiries = s.ListSeatInquiriesFast(readerZone, seats)
	}
	if recentOutputs == nil {
		recentOutputs = append(recentOutputs, s.readAllZoneCaseOutputs(zone.Open)...)
		if readerZone == zone.Secure {
			recentOutputs = append(recentOutputs, s.readAllZoneCaseOutputs(zone.Secure)...)
		}
	}
	nervSeenBySeat := make(map[string]map[string]SeatSessionSummary, len(seats))
	defaultMetaBySeat := make(map[string]SeatSessionSummary, len(seats))
	addNervSess := func(seatID, sessID, title, preview, ts string) {
		sid := strings.TrimSpace(seatID)
		st, ok := seats[sid]
		if !ok || (readerZone == zone.Open && st.Zone != zone.Open) {
			return
		}
		clean := strings.TrimSpace(sessID)
		if clean == "" || clean == "default" {
			defCur := defaultMetaBySeat[sid]
			defCur.SessionID = "default"
			defCur.Source = "nerv"
			if strings.TrimSpace(title) != "" {
				defCur.Title = compactOneLineTitle(title, 72)
			}
			if strings.TrimSpace(preview) != "" {
				defCur.Preview = compactOneLineTitle(preview, 180)
			}
			if strings.TrimSpace(ts) > defCur.UpdatedAt {
				defCur.UpdatedAt = strings.TrimSpace(ts)
			}
			defaultMetaBySeat[sid] = defCur
			return
		}
		if !validSessionIDPattern.MatchString(clean) {
			return
		}
		if nervSeenBySeat[sid] == nil {
			nervSeenBySeat[sid] = make(map[string]SeatSessionSummary)
		}
		cur := nervSeenBySeat[sid][clean]
		cur.SessionID = clean
		cur.Source = "nerv"
		if cur.Title == "" && strings.TrimSpace(title) != "" {
			cur.Title = compactOneLineTitle(title, 72)
		}
		if strings.TrimSpace(preview) != "" {
			cur.Preview = compactOneLineTitle(preview, 180)
		}
		if strings.TrimSpace(ts) > cur.UpdatedAt {
			cur.UpdatedAt = strings.TrimSpace(ts)
		}
		nervSeenBySeat[sid][clean] = cur
	}

	for sid, st := range seats {
		if readerZone == zone.Open && st.Zone != zone.Open {
			continue
		}
		nervSeenBySeat[sid] = make(map[string]SeatSessionSummary)
	}
	for sid, list := range inquiries {
		for _, inq := range list {
			addNervSess(sid, inq.SessionID, inq.Question, inq.Question+" "+inq.Answer, inq.AskedAt)
		}
	}
	for _, ar := range activeRuns {
		addNervSess(ar.SeatID, ar.SessionID, ar.RequestSummary, ar.RequestSummary+" "+ar.LatestOutput, ar.StartedAt)
	}
	for _, stNote := range steeringNotes {
		addNervSess(stNote.SeatID, stNote.SessionID, stNote.Directive, stNote.Directive+" "+stNote.AgentAck, stNote.CreatedAt)
	}
	for _, ro := range recentOutputs {
		addNervSess(ro.SeatID, ro.SessionID, ro.RequestSummary, ro.RequestSummary+" "+ro.Excerpt, ro.CreatedAt)
	}

	for sid, nervMap := range nervSeenBySeat {
		st := seats[sid]
		var harnessList []SeatSessionSummary
		if readerZone == zone.Secure && st.Zone == zone.Secure {
			harnessList = s.DiscoverHarnessSessions(ctx, st)
		}
		defSummary := SeatSessionSummary{
			SessionID: "default",
			Title:     "기본 세션",
			Source:    "nerv",
		}
		if dm, hasDef := defaultMetaBySeat[sid]; hasDef {
			if dm.Title != "" {
				defSummary.Title = "기본 세션 - " + dm.Title
			}
			defSummary.Preview = dm.Preview
			defSummary.UpdatedAt = dm.UpdatedAt
		}
		combined := make([]SeatSessionSummary, 0, 1+len(harnessList)+len(nervMap))
		combined = append(combined, defSummary)
		seen := map[string]bool{"default": true}

		var mergedRest []SeatSessionSummary
		for _, hs := range harnessList {
			if seen[hs.SessionID] {
				continue
			}
			if nm, hasNerv := nervMap[hs.SessionID]; hasNerv {
				if hs.Title == "" && nm.Title != "" {
					hs.Title = nm.Title
				}
				if nm.Preview != "" {
					hs.Preview = nm.Preview
				}
				if nm.UpdatedAt > hs.UpdatedAt {
					hs.UpdatedAt = nm.UpdatedAt
				}
			}
			seen[hs.SessionID] = true
			mergedRest = append(mergedRest, hs)
		}
		var nervOnly []SeatSessionSummary
		for k, nm := range nervMap {
			if !seen[k] {
				seen[k] = true
				nervOnly = append(nervOnly, nm)
			}
		}
		mergedRest = append(nervOnly, mergedRest...)
		slices.SortFunc(mergedRest, func(a, b SeatSessionSummary) int {
			if a.UpdatedAt != b.UpdatedAt {
				return strings.Compare(b.UpdatedAt, a.UpdatedAt)
			}
			return strings.Compare(a.SessionID, b.SessionID)
		})
		combined = append(combined, mergedRest...)

		ids := make([]string, 0, len(combined))
		for _, item := range combined {
			ids = append(ids, item.SessionID)
		}
		outIDs[sid] = ids
		outMeta[sid] = combined
	}
	return outIDs, outMeta
}

// ListSeatInquiriesFast reads stored SeatInquiry transcripts for an already-loaded `seats` map without re-reading ledgers.
func (s *Service) ListSeatInquiriesFast(readerZone zone.Zone, seats map[string]archetype.Seat) map[string][]SeatInquiry {
	out := make(map[string][]SeatInquiry, len(seats))
	for sid, st := range seats {
		if readerZone == zone.Open && st.Zone != zone.Open {
			continue
		}
		if list := s.readSeatInquiriesForSeat(st.Zone, st.SeatID); len(list) > 0 {
			out[sid] = list
		}
	}
	return out
}

// AskSeatDirectly sends a free-form operator question directly to any provisioned Agent Seat (`seatID`),
// supporting independent multi-session threads (`sessionID`) on the same Seat without requiring an active Case
// or Decision card. Transcripts are isolated by `(seat.Zone, seat.SeatID)`.
func (s *Service) AskSeatDirectly(ctx context.Context, readerZone zone.Zone, seatID, sessionID, question string) (SeatInquiry, error) {
	return s.askSeat(ctx, readerZone, seatID, sessionID, question, "", "")
}

// SeatMatchesRemoteScope reports whether `st` is authorized to serve remote handoffs for `(z, scopeKey)`.
// It accepts either a legacy exact repository match (`st.RepoID == scopeKey`) or a configured workspace scope
// that explicitly contains `st.SeatID` (supporting non-repository/local-folder seats and multi-repo workspaces).
func (s *Service) SeatMatchesRemoteScope(st archetype.Seat, z zone.Zone, scopeKey string) bool {
	cleanScope := strings.TrimSpace(scopeKey)
	if cleanScope == "" || st.Zone != z {
		return false
	}
	if st.RepoID != "" && st.RepoID == cleanScope {
		return true
	}
	if ws, ok := s.Workspace(cleanScope); ok && slices.Contains(ws.Seats, st.SeatID) {
		return true
	}
	return false
}

// ConsultPublishedSeat checks the exact approved route against the seat used by this turn.
// ResolveHandoffWorkspaceID returns the workspace ID owning a remote handoff's local case
// (falling back to seat/project scope matching before the local case is created).
func (s *Service) ResolveHandoffWorkspaceID(ctx context.Context, _ zone.Zone, seatID, project, caseID string) string {
	if cid := strings.TrimSpace(caseID); cid != "" {
		if c, err := s.LoadCase(ctx, cid); err == nil && c != nil && strings.TrimSpace(c.WorkspaceID) != "" {
			return strings.TrimSpace(c.WorkspaceID)
		}
	}
	if sid := strings.TrimSpace(seatID); sid != "" {
		return s.resolveRemoteHandoffWorkspace(archetype.Seat{SeatID: sid}, project, "")
	}
	return ""
}

func (s *Service) resolveRemoteHandoffWorkspace(st archetype.Seat, project, workspaceHint string) string {
	cleanProj := strings.TrimSpace(project)
	if cleanProj != "" {
		if ws, ok := s.Workspace(cleanProj); ok && slices.Contains(ws.Seats, st.SeatID) {
			return ws.ID
		}
		var repoMatch string
		matches := 0
		for _, ws := range s.Workspaces() {
			if slices.Contains(ws.Seats, st.SeatID) && slices.Contains(ws.Repositories, cleanProj) {
				repoMatch = ws.ID
				matches++
			}
		}
		if matches == 1 {
			return repoMatch
		}
	}
	if hint := strings.TrimSpace(workspaceHint); hint != "" {
		if ws, ok := s.Workspace(hint); ok && slices.Contains(ws.Seats, st.SeatID) {
			return ws.ID
		}
	}
	return ""
}

func (s *Service) ConsultPublishedSeat(ctx context.Context, task port.RemoteRequest) (string, error) {
	if strings.TrimSpace(task.Project) == "" {
		return "", errors.New("missing remote project")
	}
	if !task.Zone.Valid() {
		return "", zone.ErrInvalidZone
	}
	seats, err := s.ListSeats(ctx, task.Zone)
	if err != nil {
		return "", err
	}
	cleanSeatID := strings.TrimSpace(task.Seat)
	st, exists := seats[cleanSeatID]
	if !exists || (task.Zone == zone.Open && st.Zone != zone.Open) {
		return "", fmt.Errorf("seat %q is not provisioned", cleanSeatID)
	}
	if s.IsSeatProvisionIncomplete(ctx, st.Zone, cleanSeatID) {
		return "", fmt.Errorf("%w: %s", ErrSeatProvisionIncomplete, cleanSeatID)
	}
	if !s.SeatMatchesRemoteScope(st, task.Zone, task.Project) {
		return "", errors.New("remote seat scope changed")
	}
	if task.Zone == zone.Open && s.declass != nil {
		if scan := s.declass.Scan(task.Request + "\n\n" + task.Expected); !scan.Passed {
			return "", fmt.Errorf("%w: remote request to open seat %q blocked by declassification scanner (%s)",
				zone.ErrZoneWriteDownDenied, st.SeatID, strings.Join(scan.Findings, "; "))
		}
	}

	meta := port.RemoteHandoffContextFrom(ctx)
	wsID := s.resolveRemoteHandoffWorkspace(st, task.Project, meta.WorkspaceHint)
	sessID := normalizePeerWorkKey("remote-"+task.ID, meta.Node, st.SeatID, task.Project)

	goalSnippet := strings.Join(strings.Fields(strings.TrimSpace(task.Request)), " ")
	if len([]rune(goalSnippet)) > 64 {
		goalSnippet = string([]rune(goalSnippet)[:64]) + "…"
	}
	originLabel := strings.TrimSpace(meta.Node)
	if originLabel == "" {
		originLabel = strings.TrimSpace(task.Project)
	}
	goal := fmt.Sprintf("[원격 요청] %s (%s)", goalSnippet, originLabel)

	var details strings.Builder
	details.WriteString("## 원격 노드 협업 요청 (읽기 전용)\n")
	if meta.Node != "" {
		fmt.Fprintf(&details, "- 요청 노드: `%s`\n", meta.Node)
	}
	if task.Parent != "" {
		fmt.Fprintf(&details, "- 원격 상위 케이스: `%s`\n", task.Parent)
	}
	fmt.Fprintf(&details, "- 핸드오프 ID: `%s`\n", task.ID)
	fmt.Fprintf(&details, "- 공유 스코프: `%s`\n", task.Project)
	details.WriteString("\n### 요청 내용\n")
	details.WriteString(strings.TrimSpace(task.Request))
	if exp := strings.TrimSpace(task.Expected); exp != "" {
		details.WriteString("\n\n### 기대 결과\n")
		details.WriteString(exp)
	}
	details.WriteString("\n\n### 수행 규약\n")
	details.WriteString("- 본 케이스는 원격 노드에서 승인된 **읽기 전용 협업 케이스**입니다. 저장소 파일을 수정하거나 커밋/PR을 만들지 마세요.\n")
	details.WriteString("- 최종 답변에 요청자가 검토·반출할 수 있도록 근거와 결과를 명확히 정리해 주세요.\n")

	vc, err := s.OpenCaseWithOptions(ctx, OpenCaseOptions{
		AutoGenerateID:  true,
		WorkspaceID:     wsID,
		Zone:            task.Zone,
		Goal:            goal,
		Details:         details.String(),
		AssignedSeat:    st.SeatID,
		AssignedSession: sessID,
		MaxMinutes:      30,
		MaxCostUSD:      3.0,
		RemoteHandoff: &caseflow.RemoteHandoffRef{
			Node:       meta.Node,
			HandoffID:  task.ID,
			ParentCase: task.Parent,
			Project:    task.Project,
		},
	})
	if err != nil {
		return "", err
	}
	if meta.OnCaseCreated != nil {
		meta.OnCaseCreated(vc.ID)
	}

	if s.cells != nil && len(s.delegates) > 0 {
		res, sErr := s.SolveCaseAutonomously(ctx, AutonomousSolveRequest{
			CaseID:    vc.ID,
			SeatID:    st.SeatID,
			SessionID: sessID,
		})
		if sErr != nil {
			return "", sErr
		}
		out := strings.TrimSpace(res.Output)
		if out == "" {
			return "", errors.New("remote agent consultation returned empty output")
		}
		return out, nil
	}

	// Fallback when no cell provider is configured (e.g., lightweight unit tests or non-repo nodes).
	fallbackRunID := fmt.Sprintf("%s-remote-%x", vc.ID, time.Now().UTC().UnixNano())
	fallbackPrompt := task.Request + "\n\n" + task.Expected
	fallbackCtx, finishFallback := s.registerActiveRun(ctx, ActiveRunInfo{
		WorkspaceID:    wsID,
		RunID:          fallbackRunID,
		CaseID:         vc.ID,
		TaskID:         "uphill_consult",
		SeatID:         st.SeatID,
		SessionID:      sessID,
		Delegate:       st.Delegate,
		Zone:           effectiveVisibilityZone(vc.Zone, st.Zone),
		Mode:           "investigate",
		RequestSummary: task.Request,
		RequestPrompt:  fallbackPrompt,
	})
	answer, err := s.askSeat(fallbackCtx, task.Zone, task.Seat, sessID, fallbackPrompt, task.Project, "")
	outStatus := "completed"
	outText := strings.TrimSpace(answer.Answer)
	if err != nil {
		outStatus = "failed"
		if outText == "" {
			outText = err.Error()
		}
	} else if answer.Source != "delegate_consult" || answer.Error != "" {
		outStatus = "failed"
		if outText == "" {
			outText = firstNonEmptyStr(answer.Error, "remote agent consultation failed")
		}
	}
	_ = s.RecordCaseAgentOutput(vc.Zone, CaseAgentOutputEntry{
		RunID:          fallbackRunID,
		CaseID:         vc.ID,
		TaskID:         "uphill_consult",
		SeatID:         st.SeatID,
		SessionID:      sessID,
		Delegate:       firstNonEmptyStr(answer.Delegate, st.Delegate),
		Zone:           st.Zone,
		Mode:           "investigate",
		Status:         outStatus,
		RequestSummary: task.Request,
		RequestPrompt:  fallbackPrompt,
		Excerpt:        outText,
		CacheUsage:     answer.CacheUsage,
	})
	finishFallback()
	if err != nil {
		return "", err
	}
	if answer.Source != "delegate_consult" || answer.Error != "" {
		return "", errors.New("remote agent consultation failed")
	}
	return answer.Answer, nil
}

// AskSeatFromDock correlates a browser's pending message with live output and its final inquiry.
func (s *Service) AskSeatFromDock(ctx context.Context, readerZone zone.Zone, seatID, sessionID, question, requestID string) (SeatInquiry, error) {
	return s.askSeat(ctx, readerZone, seatID, sessionID, question, "", requestID)
}

func (s *Service) askSeat(ctx context.Context, readerZone zone.Zone, seatID, sessionID, question, project, requestID string) (SeatInquiry, error) {
	if !readerZone.Valid() {
		return SeatInquiry{}, zone.ErrInvalidZone
	}
	cleanSeatID := strings.TrimSpace(seatID)
	q := strings.TrimSpace(question)
	if cleanSeatID == "" || q == "" {
		return SeatInquiry{}, errors.New("seat_id and question are required")
	}
	explicitSessProvided := strings.TrimSpace(sessionID) != ""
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
	if s.IsSeatProvisionIncomplete(ctx, st.Zone, cleanSeatID) {
		return SeatInquiry{}, fmt.Errorf("%w: %s", ErrSeatProvisionIncomplete, cleanSeatID)
	}
	if project != "" && !s.SeatMatchesRemoteScope(st, readerZone, project) {
		return SeatInquiry{}, errors.New("remote seat scope changed")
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

	// When an active case run is currently executing on this same seat/session, route browser
	// Agent Dock messages via SteerInFlight (falling back to turn-boundary steering nudge)
	// instead of blocking on ErrSeatWorkspaceBusy until the case turn ends.
	if requestID != "" {
		if active, ok := s.findActiveCaseRunForSession(st.Zone, st.SeatID, sessID); ok {
			scope, _ := mcpCallerScopeFrom(ctx)
			targetSess := strings.TrimSpace(active.SessionID)
			if targetSess == "" {
				targetSess = sessID
			}
			inFlightDirective := "[운영자 실시간 대화 - reply_operator 도구로 현재 작업을 중단하지 않고 바로 답변할 수 있습니다]\n" + q
			if runID, sendErr := s.tryInFlightSteer(ctx, active.CaseID, active.RunID, st.SeatID, targetSess, inFlightDirective); sendErr == nil || errors.Is(sendErr, port.ErrInFlightSteerUnconfirmed) {
				inq := SeatInquiry{
					WorkspaceID: scope.WorkspaceID,
					RequestID:   requestID,
					RunID:       runID,
					InquiryID:   newRandomInquiryID("chat_" + st.SeatID),
					SeatID:      st.SeatID,
					SessionID:   targetSess,
					Zone:        st.Zone,
					Delegate:    st.Delegate,
					Question:    q,
					Answer:      "실행 중인 세션에 메시지를 전달했습니다. 에이전트가 작업을 이어가며 reply_operator로 바로 답변합니다.",
					Source:      "in_flight_chat",
					Status:      "completed",
					AskedAt:     time.Now().Format(time.RFC3339),
				}
				if sendErr != nil {
					inq.Status = "unconfirmed"
					inq.Answer = "하네스에 전송했으며 수신 확인이 지연되고 있습니다."
				}
				_ = s.appendSeatInquiryRecord(inq)
				s.notifyRuntimeChange(st.Zone)
				return inq, nil
			}
			if _, steerErr := s.SteerCase(ctx, SteerCaseRequest{
				queueOnly: true,
				CaseID:    active.CaseID,
				SeatID:    st.SeatID,
				SessionID: targetSess,
				RunID:     active.RunID,
				Action:    "nudge",
				Directive: inFlightDirective,
			}); steerErr == nil {
				inq := SeatInquiry{
					WorkspaceID: scope.WorkspaceID,
					RequestID:   requestID,
					RunID:       active.RunID,
					InquiryID:   newRandomInquiryID("chat_" + st.SeatID),
					SeatID:      st.SeatID,
					SessionID:   targetSess,
					Zone:        st.Zone,
					Delegate:    st.Delegate,
					Question:    q,
					Answer:      "현재 실행 중인 턴 완료 후 다음 턴에 바로 반영됩니다.",
					Source:      "steering_queued",
					Status:      "completed",
					AskedAt:     time.Now().Format(time.RFC3339),
				}
				_ = s.appendSeatInquiryRecord(inq)
				s.notifyRuntimeChange(st.Zone)
				return inq, nil
			}
		}
	}

	// A seat can share one writable checkout across its private conversations.
	// Wait before reading history or acquiring that checkout, keeping the authenticated
	// session and prompt of each request. Case nudges use a separate execution path.
	if requestID != "" {
		slot, _ := s.dockTurns.LoadOrStore(st.SeatID, make(chan struct{}, 1))
		turn := slot.(chan struct{})
		select {
		case turn <- struct{}{}:
			defer func() { <-turn }()
		case <-ctx.Done():
			return SeatInquiry{}, ctx.Err()
		}
		if err := ctx.Err(); err != nil {
			return SeatInquiry{}, err
		}
	}

	if !explicitSessProvided {
		sessID = s.PreferredSeatSessionForSeat(ctx, st)
	}

	loadTurns := sync.OnceValue(func() []SeatInquiry {
		var sessionTurns []SeatInquiry
		if st.Zone == zone.Secure && sessID != "default" {
			sessionTurns = append(sessionTurns, s.LoadHarnessSessionTurns(st, sessID, 6)...)
		}
		priorTurns := s.readSeatInquiriesForSeat(st.Zone, st.SeatID)
		for _, turn := range priorTurns {
			if turn.SessionID == sessID && isSubstantiveSessionTurn(turn) {
				sessionTurns = append(sessionTurns, turn)
			}
		}
		if len(sessionTurns) > 6 {
			sessionTurns = sessionTurns[len(sessionTurns)-6:]
		}

		return sessionTurns
	})
	var contextSections []string
	onboardingForTurn, markOnboardingDelivered := s.nervOnboardingForTurn(st, sessID, false)
	if onboardingForTurn != "" {
		contextSections = append(contextSections, onboardingForTurn)
	}
	instForTurn, markInstDelivered := s.seatInstructionsForTurn(st, sessID, false)
	if instForTurn != "" {
		contextSections = append(contextSections, instForTurn)
	}
	if caseCtx := s.buildLinkedCaseContextForSession(ctx, st, sessID); caseCtx != "" {
		contextSections = append(contextSections, caseCtx)
	}
	hasNativeBinding := s.hasPersistedNativeConsultSession(st, sessID)
	var fallbackTurnBlock string
	if !hasNativeBinding {
		var turnLines []string
		for _, pt := range loadTurns() {
			turnLines = append(turnLines, "Q: "+pt.Question)
			turnLines = append(turnLines, "A: "+pt.Answer)
		}
		if len(turnLines) > 0 {
			fallbackTurnBlock = trimUTF8Tail(strings.Join(turnLines, "\n"), 12*1024)
		}
	}

	scope, _ := mcpCallerScopeFrom(ctx)
	inqID := newRandomInquiryID("seat_" + st.SeatID)
	var cacheUsage *port.CacheUsage
	var answer, consultErrStr string
	var toolCalls []string
	var thinkingText string
	var timelineLines []string
	var uiCommands []UICommand
	var mcpChange *mcpChangeRecord
	var inquiryStatus string
	var cancelled bool
	var interrupted bool
	source := "runtime_unavailable"
	recordedDelegate := "coordinator"

	if len(s.delegates) > 0 {
		if del, hasDel := s.delegates[st.Delegate]; hasDel {
			provider := s.writableSessionProvider(st)
			askDir, repoLabel, cleanupDir, dErr := s.preparePersistentSeatSessionWorkspace(ctx, st, sessID, inqID)
			// A case or another NERV process may own this checkout. An explicit
			// private message waits for its lease without disturbing the case.
			for delay := 100 * time.Millisecond; requestID != "" && errors.Is(dErr, port.ErrSeatWorkspaceBusy); delay = min(delay*2, time.Second) {
				select {
				case <-ctx.Done():
					return SeatInquiry{}, ctx.Err()
				case <-time.After(delay):
					askDir, repoLabel, cleanupDir, dErr = s.preparePersistentSeatSessionWorkspace(ctx, st, sessID, inqID)
				}
			}
			if dErr != nil {
				consultErrStr = dErr.Error()
			} else {
				defer cleanupDir()
				stagedHostSess, syncBackHostSess := s.StageExistingHarnessSession(ctx, st, sessID, askDir)
				appendingExistingSession := stagedHostSess || hasNativeBinding || s.hasPersistedNativeConsultSession(st, sessID)
				turnSections := slices.Clone(contextSections)
				if !appendingExistingSession && fallbackTurnBlock != "" {
					turnSections = append(turnSections, fallbackTurnBlock)
				}
				prompt := q
				if len(turnSections) > 0 {
					prompt = strings.Join(turnSections, "\n\n") + "\n\n" + q
				}
				seatEP, epErr := s.resolveSeatEndpoint(st.Zone, st.EndpointProfile)
				var out port.RunOutput
				var cErr error
				if epErr != nil {
					cErr = epErr
				} else {
					req := port.ConsultRequest{
						StartDir:                    st.StartDir,
						RunID:                       inqID,
						SeatID:                      st.SeatID,
						SessionID:                   sessID,
						Workdir:                     askDir,
						Zone:                        st.Zone,
						Prompt:                      prompt,
						Endpoint:                    seatEP,
						Model:                       st.Model,
						ConsultWritableRelPaths:     slices.Clone(st.ConsultWritablePaths),
						SkipTreeHashWhenOSSandboxed: repoLabel != "",
					}
					uiCmdCollector := uiCommandCollector{
						onAdd: func(seq int, cmds []UICommand) {
							s.emitUIGuide(UIGuideEvent{
								Zone:        st.Zone,
								WorkspaceID: scope.WorkspaceID,
								SeatID:      st.SeatID,
								SessionID:   sessID,
								InquiryID:   inqID,
								RequestID:   requestID,
								GuideSeq:    seq,
								Commands:    cmds,
							})
						},
					}
					var changeCol mcpChangeCollector
					var toolMu sync.Mutex
					var toolBuf strings.Builder
					var capturedTools []string
					var capturedThinking []string
					var capturedTimeline []string
					secrets := s.collectRuntimeSecretLiterals()
					runCtx, finishRun := s.registerActiveRun(ctx, ActiveRunInfo{
						WorkspaceID: scope.WorkspaceID, RequestID: requestID,
						RunID:          inqID,
						SeatID:         st.SeatID,
						SessionID:      sessID,
						Delegate:       st.Delegate,
						Zone:           st.Zone,
						Mode:           "consult",
						RequestSummary: compactOneLineTitle(q, 140),
						Question:       s.redactObservabilityText(q),
					})
					defer finishRun()
					recordToolLine := func(line string) {
						redacted := zone.RedactSecrets(line, secrets...)
						toolMu.Lock()
						if len(capturedTools) < 64 {
							capturedTools = append(capturedTools, redacted)
						}
						if len(capturedTimeline) < 600 {
							capturedTimeline = append(capturedTimeline, redacted)
						}
						toolMu.Unlock()
						s.UpdateActiveRunOutput(inqID, redacted+"\n")
					}
					ctx = withUICommandCollector(runCtx, &uiCmdCollector)
					ctx = withMCPChangeCollector(ctx, &changeCol)
					ctx = port.WithPeerTools(ctx, func(ctx context.Context, method string, args json.RawMessage) (any, error) {
						res, handled, err := s.handleSystemMCP(ctx, st, method, args)
						if handled {
							argPreview := strings.TrimSpace(string(args))
							if len(argPreview) > 160 {
								argPreview = argPreview[:159] + "…"
							}
							if err != nil {
								recordToolLine(fmt.Sprintf("[tool:fail] %s %s => %s", method, argPreview, err.Error()))
							} else {
								resPreview := ""
								if rb, mErr := json.Marshal(res); mErr == nil && len(rb) > 0 {
									resPreview = strings.TrimSpace(string(rb))
									if len(resPreview) > 180 {
										resPreview = resPreview[:179] + "…"
									}
								}
								if resPreview != "" {
									recordToolLine(fmt.Sprintf("[tool] %s %s => %s", method, argPreview, resPreview))
								} else {
									recordToolLine(fmt.Sprintf("[tool] %s %s", method, argPreview))
								}
							}
							return res, err
						}
						if method == "seat_instructions" {
							recordToolLine("[tool] seat_instructions")
							return s.seatInstructions(ctx, st)
						}
						if method == "case_history" {
							recordToolLine("[tool] case_history")
							if wsScope, _, scoped := s.mcpScopedWorkspace(ctx); scoped {
								return s.workspaceCaseHistory(ctx, st, args, wsScope.ID)
							}
							return s.caseHistory(ctx, st, args)
						}
						if method == "team_roles" {
							recordToolLine("[tool] team_roles")
							if _, _, scoped := s.mcpScopedWorkspace(ctx); scoped {
								return TeamRoles{}, nil
							}
							return s.TeamRoles(st.Zone)
						}
						if method == "list_peers" || method == "request_work" {
							return nil, errors.New("peer assignments require a case: 원격/동료 작업 위임(list_peers/request_work)은 케이스 실행 컨텍스트에서만 가능합니다. 해당 케이스 화면에서 실행·재개하거나 케이스 지시(steer)를 통해 요청해 주세요.")
						}
						return nil, errors.New("peer assignments require a case")
					})
					captureOutput := func(chunk string) {
						if chunk == "" {
							return
						}
						s.UpdateActiveRunOutput(inqID, zone.RedactSecrets(chunk, secrets...))
						toolMu.Lock()
						defer toolMu.Unlock()
						toolBuf.WriteString(chunk)
						for {
							cur := toolBuf.String()
							nl := strings.IndexByte(cur, '\n')
							if nl < 0 {
								break
							}
							rawLine := cur[:nl]
							line := strings.TrimSpace(rawLine)
							toolBuf.Reset()
							toolBuf.WriteString(cur[nl+1:])
							redactedRaw := zone.RedactSecrets(strings.TrimRight(rawLine, "\r"), secrets...)
							if len(capturedTimeline) < 600 {
								capturedTimeline = append(capturedTimeline, redactedRaw)
							}
							if len(capturedTools) < 64 && (strings.HasPrefix(line, "[tool] ") || strings.HasPrefix(line, "[cmd] ") || strings.HasPrefix(line, "[tool:fail] ")) {
								capturedTools = append(capturedTools, zone.RedactSecrets(line, secrets...))
							} else if strings.HasPrefix(line, "[thinking] ") && len(capturedThinking) < 120 {
								capturedThinking = append(capturedThinking, zone.RedactSecrets(strings.TrimPrefix(line, "[thinking] "), secrets...))
							}
						}
					}
					req.OnOutput = captureOutput
					out, cErr = s.roleTurn(ctx, st, sessID, prompt, func(ctx context.Context, prompt string) (port.RunOutput, error) {
						req.Prompt = prompt
						if provider != nil {
							return del.Execute(ctx, port.ExecuteRequest{StartDir: st.StartDir, ResidentSession: true, RunID: inqID, CellPath: askDir, Zone: st.Zone, DirectPrompt: prompt, Task: pact.Task{Seat: st.SeatID, SessionID: sessID, Zone: st.Zone}, Endpoint: seatEP, Model: st.Model, OnOutput: captureOutput})
						} else {
							return del.Consult(ctx, req)
						}
					})
					if errors.Is(cErr, context.Canceled) || errors.Is(runCtx.Err(), context.Canceled) {
						if s.isRunUserCancelled(inqID) {
							cancelled = true
						} else {
							interrupted = true
						}
					}
					toolMu.Lock()
					if tail := strings.TrimSpace(toolBuf.String()); tail != "" {
						redactedTail := zone.RedactSecrets(tail, secrets...)
						if len(capturedTimeline) < 600 {
							capturedTimeline = append(capturedTimeline, redactedTail)
						}
						if len(capturedTools) < 64 && (strings.HasPrefix(tail, "[tool] ") || strings.HasPrefix(tail, "[cmd] ") || strings.HasPrefix(tail, "[tool:fail] ")) {
							capturedTools = append(capturedTools, redactedTail)
						}
					}
					toolCalls = append([]string(nil), capturedTools...)
					timelineLines = append([]string(nil), capturedTimeline...)
					if len(capturedThinking) > 0 {
						thinkingText = strings.Join(capturedThinking, "\n")
					}
					uiCommands = uiCmdCollector.snapshot()
					mcpChange = changeCol.snapshot()
					toolMu.Unlock()
				}
				if cancelled {
					inquiryStatus = "cancelled"
					source = "cancelled"
					recordedDelegate = st.Delegate
					consultErrStr = ""
					if partial := strings.TrimSpace(out.Text); partial != "" {
						answer = partial + "\n\n(사용자에 의해 실행이 중단되었습니다.)"
					} else {
						answer = "사용자에 의해 실행이 중단되었습니다."
					}
				} else if interrupted {
					inquiryStatus = "interrupted"
					source = "interrupted"
					recordedDelegate = st.Delegate
					consultErrStr = ""
					if partial := strings.TrimSpace(out.Text); partial != "" {
						answer = partial + "\n\n(서버 재시작 또는 연결 끊김으로 응답이 중단되었습니다. 다시 요청해 주세요.)"
					} else {
						answer = "서버 재시작 또는 연결 끊김으로 응답이 중단되었습니다. 다시 요청해 주세요."
					}
				} else if cErr != nil {
					consultErrStr = cErr.Error()
					if errors.Is(cErr, port.ErrConsultMutatedTree) {
						alertInq := SeatInquiry{
							WorkspaceID: scope.WorkspaceID, RequestID: requestID, RunID: inqID,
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
					if syncBackHostSess != nil {
						syncBackHostSess()
					}
					markOnboardingDelivered()
					markInstDelivered()
					cacheUsage = out.CacheUsage
					answer = strings.TrimSpace(out.Text)
					source = "delegate_consult"
					recordedDelegate = st.Delegate
				} else {
					consultErrStr = fmt.Sprintf("%s returned an empty response", st.Delegate)
				}
			}
		}
	}

	if answer == "" {
		source, recordedDelegate = "runtime_unavailable", "coordinator"
		if consultErrStr == "" {
			answer = "에이전트 응답 없음. 런타임 연결 또는 실행 결과를 확인하세요."
		} else {
			answer = "에이전트 응답 없음."
		}
	}

	streamBlocks := buildInquiryStreamBlocks(timelineLines, answer)
	inq := SeatInquiry{
		WorkspaceID: scope.WorkspaceID, RequestID: requestID, RunID: inqID,
		Status:       inquiryStatus,
		CacheUsage:   cacheUsage,
		InquiryID:    inqID,
		SeatID:       st.SeatID,
		SessionID:    sessID,
		Zone:         st.Zone,
		Delegate:     recordedDelegate,
		Question:     q,
		Answer:       answer,
		ToolCalls:    toolCalls,
		Thinking:     thinkingText,
		StreamBlocks: streamBlocks,
		UICommands:   uiCommands,
		Source:       source,
		Error:        consultErrStr,
		AskedAt:      time.Now().Format(time.RFC3339),
	}
	if mcpChange != nil {
		inq.ChangeTarget = mcpChange.Target
		inq.ChangeSummary = mcpChange.Summary
		inq.ChangePath = mcpChange.Path
	}
	if err := s.appendSeatInquiryRecord(inq); err != nil {
		return SeatInquiry{}, err
	}
	return inq, nil
}

// CancelSeatRunRequest identifies active direct/dock consultation run(s) on a Seat to interrupt.
type CancelSeatRunRequest struct {
	SeatID                string
	RunID                 string
	RequestID             string
	SessionID             string
	WorkspaceID           string
	AllowedPrivateSession string
}

// CancelSeatRunResult reports which direct/dock runs were interrupted on a Seat.
type CancelSeatRunResult struct {
	SeatID           string   `json:"seat_id"`
	CancelledRunIDs  []string `json:"cancelled_run_ids"`
	InterruptedCount int      `json:"interrupted_count"`
}

// CancelSeatRun interrupts active non-case consultation run(s) on a Seat, respecting zone, workspace,
// and per-user private dock session boundaries, and waits briefly for cleanup confirmation.
func (s *Service) CancelSeatRun(ctx context.Context, readerZone zone.Zone, req CancelSeatRunRequest) (CancelSeatRunResult, error) {
	if !readerZone.Valid() {
		return CancelSeatRunResult{}, zone.ErrInvalidZone
	}
	cleanSeatID := strings.TrimSpace(req.SeatID)
	if cleanSeatID == "" {
		return CancelSeatRunResult{}, errors.New("seat_id is required")
	}
	seats, err := s.ListSeats(ctx, readerZone)
	if err != nil {
		return CancelSeatRunResult{}, err
	}
	st, exists := seats[cleanSeatID]
	if !exists || (readerZone == zone.Open && st.Zone != zone.Open) {
		return CancelSeatRunResult{}, fmt.Errorf("seat %q is not provisioned", cleanSeatID)
	}
	if err := s.checkZoneAllowedByTier(st.Zone); err != nil {
		return CancelSeatRunResult{}, err
	}

	targetRunID := strings.TrimSpace(req.RunID)
	targetReqID := strings.TrimSpace(req.RequestID)
	targetSessID := strings.TrimSpace(req.SessionID)
	wsID := strings.TrimSpace(req.WorkspaceID)
	allowedPrivate := strings.TrimSpace(req.AllowedPrivateSession)

	matches := func(info ActiveRunInfo) bool {
		if info.SeatID != st.SeatID || info.CaseID != "" || info.Zone != st.Zone {
			return false
		}
		if wsID != "" && info.WorkspaceID != wsID {
			return false
		}
		if strings.HasPrefix(info.SessionID, "dock-u-") && allowedPrivate != "" && info.SessionID != allowedPrivate {
			return false
		}
		if targetRunID != "" {
			return info.RunID == targetRunID
		}
		if targetReqID != "" {
			return info.RequestID == targetReqID
		}
		if targetSessID != "" {
			return info.SessionID == targetSessID
		}
		return true
	}

	var toStopLocal []activeRunEntry
	cancelledSet := make(map[string]struct{})
	var cancelledIDs []string

	s.activeRunsMu.Lock()
	for runKey, ent := range s.activeRuns {
		if matches(ent.info) {
			ent.userCancelled = true
			s.activeRuns[runKey] = ent
			toStopLocal = append(toStopLocal, ent)
			if _, seen := cancelledSet[ent.info.RunID]; !seen {
				cancelledSet[ent.info.RunID] = struct{}{}
				cancelledIDs = append(cancelledIDs, ent.info.RunID)
			}
		}
	}
	s.activeRunsMu.Unlock()

	var directInterruptErr error
	var confirmLocalIDs []string
	for _, ent := range toStopLocal {
		confirmLocalIDs = append(confirmLocalIDs, ent.info.RunID)
		ent.cancel()
		if len(s.delegates) > 0 && ent.info.Delegate != "" && ent.info.Delegate != "coordinator" {
			if del, ok := s.delegates[ent.info.Delegate]; ok && del != nil {
				intCtx, intCancel := context.WithTimeout(ctx, delegateInterruptCallTimeout)
				iErr := del.Interrupt(intCtx, ent.info.RunID)
				intCancel()
				if iErr != nil && !strings.Contains(strings.ToLower(iErr.Error()), "not found") {
					directInterruptErr = iErr
				}
			}
		}
	}

	var confirmFiles []string
	for _, rec := range s.readCrossProcessActiveRuns() {
		if rec.OwnerID == s.instanceID || !matches(rec.ActiveRunInfo) {
			continue
		}
		_, runFile, cancelFile := s.activeRunPaths(rec.RunID)
		if cancelFile == "" {
			continue
		}
		if err := os.WriteFile(cancelFile, []byte("interrupt\n"), 0o600); err != nil {
			return CancelSeatRunResult{}, fmt.Errorf("signal active run %s: %w", rec.RunID, err)
		}
		if _, seen := cancelledSet[rec.RunID]; !seen {
			cancelledSet[rec.RunID] = struct{}{}
			cancelledIDs = append(cancelledIDs, rec.RunID)
		}
		if runFile != "" {
			confirmFiles = append(confirmFiles, runFile)
		}
	}

	if len(confirmLocalIDs) > 0 || len(confirmFiles) > 0 {
		deadline := time.Now().Add(5 * time.Second)
		for {
			allCleared := true
			if len(confirmLocalIDs) > 0 {
				s.activeRunsMu.Lock()
				for _, lid := range confirmLocalIDs {
					if _, still := s.activeRuns[lid]; still {
						allCleared = false
						break
					}
				}
				s.activeRunsMu.Unlock()
			}
			if allCleared {
				for _, rf := range confirmFiles {
					if _, statErr := os.Stat(rf); !errors.Is(statErr, os.ErrNotExist) {
						allCleared = false
						break
					}
				}
			}
			if allCleared {
				break
			}
			if time.Now().After(deadline) {
				if directInterruptErr != nil {
					return CancelSeatRunResult{}, fmt.Errorf("%w: seat %s still has running consultation (%v)", ErrInterruptUnconfirmed, st.SeatID, directInterruptErr)
				}
				return CancelSeatRunResult{}, fmt.Errorf("%w: seat %s still has running consultation", ErrInterruptUnconfirmed, st.SeatID)
			}
			select {
			case <-ctx.Done():
				return CancelSeatRunResult{}, ctx.Err()
			case <-time.After(20 * time.Millisecond):
			}
		}
	}

	slices.Sort(cancelledIDs)
	return CancelSeatRunResult{
		SeatID:           st.SeatID,
		CancelledRunIDs:  cancelledIDs,
		InterruptedCount: len(cancelledIDs),
	}, nil
}

// RestartSeatRequest identifies a Seat whose resident worker process(es) should be restarted
// without deleting conversation transcripts, memory/dossier, seat instructions, or role knowledge.
type RestartSeatRequest struct {
	SeatID string    `json:"seat_id"`
	Zone   zone.Zone `json:"zone,omitempty"`
}

// RestartSeatResult reports the outcome of restarting a Seat's resident worker process(es).
type RestartSeatResult struct {
	Restarted      bool      `json:"restarted"`
	SeatID         string    `json:"seat_id"`
	Zone           zone.Zone `json:"zone"`
	Delegate       string    `json:"delegate"`
	CancelledRuns  []string  `json:"cancelled_runs,omitempty"`
	StoppedWorkers int       `json:"stopped_workers"`
}

// RestartSeat cancels any active runs on the target Seat, terminates its resident worker process(es)
// bound to the seat's session home so the next turn starts a fresh worker, and clears cached
// short-lived OAuth tokens so fresh host credentials are re-staged immediately on the next turn.
// Conversation history, dossier memory, instructions, and role knowledge are preserved.
func (s *Service) RestartSeat(ctx context.Context, readerZone zone.Zone, req RestartSeatRequest) (RestartSeatResult, error) {
	if !readerZone.Valid() {
		return RestartSeatResult{}, zone.ErrInvalidZone
	}
	cleanSeatID := strings.TrimSpace(req.SeatID)
	if cleanSeatID == "" {
		return RestartSeatResult{}, errors.New("seat_id is required")
	}
	lookupZone := readerZone
	if req.Zone != "" {
		if !req.Zone.Valid() {
			return RestartSeatResult{}, zone.ErrInvalidZone
		}
		if readerZone == zone.Open && req.Zone == zone.Secure {
			return RestartSeatResult{}, zone.ErrZoneWriteDownDenied
		}
		lookupZone = req.Zone
	}
	seats, err := s.ListSeats(ctx, lookupZone)
	if err != nil {
		return RestartSeatResult{}, err
	}
	st, exists := seats[cleanSeatID]
	if !exists || (readerZone == zone.Open && st.Zone != zone.Open) {
		return RestartSeatResult{}, fmt.Errorf("seat %q is not provisioned", cleanSeatID)
	}
	if err := s.checkZoneAllowedByTier(st.Zone); err != nil {
		return RestartSeatResult{}, err
	}

	// 1. Cancel any active runs (consultations, cases, peer handoffs) currently executing on this seat.
	var toStopLocal []activeRunEntry
	cancelledSet := make(map[string]struct{})
	var cancelledIDs []string

	s.activeRunsMu.Lock()
	for runKey, ent := range s.activeRuns {
		if ent.info.SeatID == st.SeatID && ent.info.Zone == st.Zone {
			ent.userCancelled = true
			s.activeRuns[runKey] = ent
			toStopLocal = append(toStopLocal, ent)
			if _, seen := cancelledSet[ent.info.RunID]; !seen {
				cancelledSet[ent.info.RunID] = struct{}{}
				cancelledIDs = append(cancelledIDs, ent.info.RunID)
			}
		}
	}
	s.activeRunsMu.Unlock()

	var confirmLocalIDs []string
	for _, ent := range toStopLocal {
		confirmLocalIDs = append(confirmLocalIDs, ent.info.RunID)
		ent.cancel()
		if len(s.delegates) > 0 && ent.info.Delegate != "" && ent.info.Delegate != "coordinator" {
			if del, ok := s.delegates[ent.info.Delegate]; ok && del != nil {
				intCtx, intCancel := context.WithTimeout(ctx, delegateInterruptCallTimeout)
				_ = del.Interrupt(intCtx, ent.info.RunID)
				intCancel()
			}
		}
	}

	var confirmFiles []string
	for _, rec := range s.readCrossProcessActiveRuns() {
		if rec.OwnerID == s.instanceID || rec.SeatID != st.SeatID || rec.Zone != st.Zone {
			continue
		}
		_, runFile, cancelFile := s.activeRunPaths(rec.RunID)
		if cancelFile == "" {
			continue
		}
		if err := os.WriteFile(cancelFile, []byte("interrupt\n"), 0o600); err == nil {
			if _, seen := cancelledSet[rec.RunID]; !seen {
				cancelledSet[rec.RunID] = struct{}{}
				cancelledIDs = append(cancelledIDs, rec.RunID)
			}
			if runFile != "" {
				confirmFiles = append(confirmFiles, runFile)
			}
		}
	}

	if len(confirmLocalIDs) > 0 || len(confirmFiles) > 0 {
		deadline := time.Now().Add(3 * time.Second)
		for {
			allCleared := true
			s.activeRunsMu.Lock()
			for _, id := range confirmLocalIDs {
				if _, still := s.activeRuns[id]; still {
					allCleared = false
					break
				}
			}
			s.activeRunsMu.Unlock()
			if allCleared {
				for _, rf := range confirmFiles {
					if _, statErr := os.Stat(rf); statErr == nil {
						allCleared = false
						break
					}
				}
			}
			if allCleared || time.Now().After(deadline) {
				break
			}
			select {
			case <-ctx.Done():
				return RestartSeatResult{}, ctx.Err()
			case <-time.After(20 * time.Millisecond):
			}
		}
	}

	// 2. Stop resident worker process(es) bound to this seat's session home directory,
	// and clear cached short-lived OAuth credentials so the next turn re-stages fresh tokens.
	seatHomeDir := s.resolveSeatSessionHomeDir(st)
	stoppedWorkers := 0
	seenDelegates := make(map[port.DelegateAdapter]bool, len(s.delegates))
	for name, d := range s.delegates {
		if d == nil || seenDelegates[d] {
			continue
		}
		seenDelegates[d] = true
		if seatHomeDir != "" {
			if closer, ok := d.(interface{ CloseWorkersForHome(string) int }); ok {
				stoppedWorkers += closer.CloseWorkersForHome(seatHomeDir)
			}
		}
		if strings.EqualFold(name, st.Delegate) {
			if resetter, ok := d.(interface{ ResetOAuthCache() }); ok {
				resetter.ResetOAuthCache()
			}
		}
	}

	slices.Sort(cancelledIDs)
	return RestartSeatResult{
		Restarted:      true,
		SeatID:         st.SeatID,
		Zone:           st.Zone,
		Delegate:       st.Delegate,
		CancelledRuns:  cancelledIDs,
		StoppedWorkers: stoppedWorkers,
	}, nil
}

// ListSeatInquiries returns direct consultation transcripts keyed by SeatID for all Seats visible to readerZone.
func (s *Service) ListSeatInquiries(ctx context.Context, readerZone zone.Zone) (map[string][]SeatInquiry, error) {
	if !readerZone.Valid() {
		return nil, zone.ErrInvalidZone
	}
	return s.SeatInquiriesForRuns(ctx, readerZone, s.ListActiveRuns(readerZone))
}

// SeatInquiriesForRuns projects history against the same live snapshot returned to the dock.
func (s *Service) SeatInquiriesForRuns(ctx context.Context, readerZone zone.Zone, active []ActiveRunInfo) (map[string][]SeatInquiry, error) {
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
	// Case work is projected from the same run and output records used by the case view.
	ids, err := s.store.ListCases(ctx)
	if err != nil {
		return nil, err
	}
	appendCaseTurn := func(t SeatInquiry) {
		if _, ok := seats[t.SeatID]; !ok {
			return
		}
		if t.SessionID == "" {
			t.SessionID = "default"
		}
		t.Source = "case_work"
		out[t.SeatID] = append(out[t.SeatID], t)
	}
	for _, id := range ids {
		c, events, e := s.LoadCaseWithEvents(ctx, id)
		if e != nil {
			return nil, e
		}
		if zone.CanFlowDirect(c.Zone, readerZone) {
			for _, p := range CasePeerWork(events) {
				source := p.To
				if p.Node != "" {
					source = p.Node + "/" + p.To
				} else {
					inq := SeatInquiry{
						WorkspaceID: c.WorkspaceID,
						CaseID:      firstNonEmptyStr(p.ChildCase, id),
						InquiryID:   p.ID,
						RunID:       p.ID,
						AskedAt:     p.UpdatedAt,
						Zone:        c.Zone,
						SeatID:      p.To,
						SessionID:   p.ToSession,
						Question:    p.Request + "\n" + p.Expected,
						Answer:      p.Result,
						Status:      p.Status,
					}
					if p.Status == "running" {
						if ar, ok := activePeerRunFor(active, p.ID); ok {
							inq.RunID = ar.RunID
							inq.Delegate = firstNonEmptyStr(ar.Delegate, inq.Delegate)
							inq.CacheUsage = ar.CacheUsage
							live := firstNonEmptyStr(ar.LatestOutput, ar.OutputHeadline)
							if note := strings.TrimSpace(ar.CompactionNote); note != "" {
								if live != "" {
									live += "\n" + note
								} else {
									live = note
								}
							}
							if live != "" {
								inq.Answer = live
							}
							if inq.AskedAt == "" {
								inq.AskedAt = ar.StartedAt
							}
						}
					}
					appendCaseTurn(inq)
				}
				if p.Status == "delivering" || p.Status == "delivered" {
					appendCaseTurn(SeatInquiry{WorkspaceID: c.WorkspaceID, CaseID: id, InquiryID: p.ID + "-reply", RunID: p.ID + "-reply", AskedAt: p.UpdatedAt, Zone: c.Zone, SeatID: p.From, SessionID: p.FromSession, Question: source + " → " + p.From, Answer: p.Result, Status: p.Status})
				}
			}
		}
		for _, note := range s.CaseSteeringForLoaded(c, readerZone) {
			if note.Action == "nudge" && note.SeatID != "" && note.SessionID != "" && zone.CanFlowDirect(note.Zone, readerZone) {
				appendCaseTurn(SeatInquiry{WorkspaceID: c.WorkspaceID, CaseID: id, InquiryID: note.SteerID,
					Zone: note.Zone, SeatID: note.SeatID, SessionID: note.SessionID, AskedAt: note.CreatedAt,
					Question: note.Directive, SteeringStatus: firstNonEmptyStr(note.DeliveryStatus, SteeringStatusRegistered)})
			}
		}
		for _, r := range s.CaseAgentOutputsForLoaded(c, readerZone, active) {
			appendCaseTurn(SeatInquiry{WorkspaceID: c.WorkspaceID, OutputID: r.OutputID, CacheUsage: r.CacheUsage, CaseID: c.ID, RunID: r.RunID, Status: r.Status, InquiryID: "case_" + firstNonEmptyStr(r.RunID, r.OutputID), Zone: r.Zone, SeatID: r.SeatID, SessionID: r.SessionID, Delegate: r.Delegate, AskedAt: r.CreatedAt, Question: firstNonEmptyStr(r.RequestSummary, r.RequestPrompt), Answer: firstNonEmptyStr(r.Excerpt, r.Headline)})
		}
	}
	for _, r := range active {
		if r.Mode == "peer" || r.CaseID == "" {
			continue
		} // Projected from the handoff ledger above.
		appendCaseTurn(SeatInquiry{WorkspaceID: r.WorkspaceID, CaseID: r.CaseID, RunID: r.RunID, Status: "running", InquiryID: "case_" + r.RunID, Zone: r.Zone, SeatID: r.SeatID, SessionID: r.SessionID, Delegate: r.Delegate, AskedAt: r.StartedAt, Question: firstNonEmptyStr(r.RequestSummary, r.RequestPrompt), Answer: firstNonEmptyStr(r.LatestOutput, r.OutputHeadline)})
	}
	for _, turns := range out {
		slices.SortStableFunc(turns, func(a, b SeatInquiry) int {
			ta, _ := time.Parse(time.RFC3339Nano, a.AskedAt)
			tb, _ := time.Parse(time.RFC3339Nano, b.AskedAt)
			return ta.Compare(tb)
		})
	}
	return out, nil
}

func activePeerRunFor(active []ActiveRunInfo, peerID string) (ActiveRunInfo, bool) {
	var best ActiveRunInfo
	found := false
	prefix := peerID + "-n"
	for _, r := range active {
		if r.Mode != "peer" {
			continue
		}
		if r.RunID != peerID && r.TaskID != peerID && !strings.HasPrefix(r.RunID, prefix) {
			continue
		}
		if !found || r.StartedAt >= best.StartedAt {
			best = r
			found = true
		}
	}
	return best, found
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

	var err error
	func() {
		s.inquiryMu.Lock()
		defer s.inquiryMu.Unlock()

		memKey := string(inq.Zone) + "/" + inq.SeatID
		if s.stateRoot == "" {
			s.memSeatInquiries[memKey] = append(s.memSeatInquiries[memKey], inq)
			return
		}
		p := s.seatInquiryFilePath(inq.Zone, inq.SeatID)
		if err = os.MkdirAll(filepath.Dir(p), 0o700); err != nil {
			return
		}
		var line []byte
		line, err = json.Marshal(inq)
		if err != nil {
			return
		}
		var f *os.File
		f, err = os.OpenFile(p, os.O_CREATE|os.O_WRONLY|os.O_APPEND, 0o600)
		if err != nil {
			return
		}
		defer f.Close()
		if _, err = f.Write(append(line, '\n')); err != nil {
			return
		}
		err = f.Sync()
	}()
	if err != nil {
		return err
	}
	s.notifyRuntimeChange(inq.Zone)
	return nil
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

func buildInquiryStreamBlocks(timeline []string, finalAnswer string) []InquiryStreamBlock {
	if len(timeline) == 0 {
		return nil
	}
	var blocks []InquiryStreamBlock
	curKind := ""
	var curBuf []string
	flush := func() {
		if curKind == "" || len(curBuf) == 0 {
			curKind = ""
			curBuf = nil
			return
		}
		switch curKind {
		case "tool":
			blocks = append(blocks, InquiryStreamBlock{Kind: "tool", Lines: slices.Clone(curBuf)})
		case "thinking":
			if joined := strings.TrimSpace(strings.Join(curBuf, "\n")); joined != "" {
				blocks = append(blocks, InquiryStreamBlock{Kind: "thinking", Text: joined})
			}
		case "text":
			if joined := strings.TrimSpace(strings.Join(curBuf, "\n")); joined != "" {
				blocks = append(blocks, InquiryStreamBlock{Kind: "text", Text: joined})
			}
		}
		curKind = ""
		curBuf = nil
	}
	for _, rawLine := range timeline {
		trimmed := strings.TrimSpace(rawLine)
		switch {
		case strings.HasPrefix(trimmed, "[tool] "), strings.HasPrefix(trimmed, "[tool:fail] "), strings.HasPrefix(trimmed, "[cmd] "):
			if curKind != "tool" {
				flush()
				curKind = "tool"
			}
			if len(curBuf) == 0 || curBuf[len(curBuf)-1] != trimmed {
				curBuf = append(curBuf, trimmed)
			}
		case strings.HasPrefix(trimmed, "[thinking] "):
			tLine := strings.TrimPrefix(trimmed, "[thinking] ")
			if curKind != "thinking" {
				flush()
				curKind = "thinking"
			}
			curBuf = append(curBuf, tLine)
		default:
			if trimmed == "" && curKind != "text" {
				continue
			}
			if curKind != "text" {
				flush()
				curKind = "text"
			}
			curBuf = append(curBuf, rawLine)
		}
	}
	flush()

	hasTool := false
	hasText := false
	lastTextIdx := -1
	for i, b := range blocks {
		if b.Kind == "tool" {
			hasTool = true
		} else if b.Kind == "text" {
			hasText = true
			lastTextIdx = i
		}
	}
	// Only persist stream_blocks when tools and text are interleaved (or multiple blocks exist),
	// keeping simple text-only inquiries compact.
	if !hasTool {
		return nil
	}
	cleanAnswer := strings.TrimSpace(finalAnswer)
	if cleanAnswer != "" {
		if !hasText {
			blocks = append(blocks, InquiryStreamBlock{Kind: "text", Text: cleanAnswer})
		} else if lastTextIdx >= 0 {
			lastTxt := strings.TrimSpace(blocks[lastTextIdx].Text)
			// If the final answer wasn't streamed at the end (e.g. only intermediate text before last tool),
			// append it as the final text block.
			if lastTextIdx < len(blocks)-1 && !strings.HasSuffix(lastTxt, cleanAnswer) && !strings.Contains(cleanAnswer, lastTxt) {
				blocks = append(blocks, InquiryStreamBlock{Kind: "text", Text: cleanAnswer})
			}
		}
	}
	return blocks
}
