package app

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"github.com/sayaya1090/nerv/internal/core/caseflow"
	"github.com/sayaya1090/nerv/internal/core/forecast"
	"github.com/sayaya1090/nerv/internal/core/ledger"
	"github.com/sayaya1090/nerv/internal/core/pact"
	"github.com/sayaya1090/nerv/internal/core/workspace"
	"github.com/sayaya1090/nerv/internal/core/zone"
	"github.com/sayaya1090/nerv/internal/port"
	"slices"
	"strings"
)

type caseOpenedPayload struct {
	ProjectID          string                       `json:"project_id,omitempty"`
	WorkspaceID        string                       `json:"workspace_id,omitempty"`
	VerificationTarget *caseflow.VerificationTarget `json:"verification_target,omitempty"`
	RemoteHandoff      *caseflow.RemoteHandoffRef   `json:"remote_handoff,omitempty"`
	ParentCase         string                       `json:"parent_case,omitempty"`
	Goal               string                       `json:"goal"`
	Details            string                       `json:"details,omitempty"`
	AssignedSeat       string                       `json:"assigned_seat,omitempty"`
	AssignedSession    string                       `json:"assigned_session,omitempty"`
	TargetReleaseID    string                       `json:"target_release_id,omitempty"`
	AutoMergeOnVerify  bool                         `json:"auto_merge_on_verify,omitempty"`
	SourceRoutineID    string                       `json:"source_routine_id,omitempty"`
	SourceRoutineTitle string                       `json:"source_routine_title,omitempty"`
	ExternalRef        string                       `json:"external_ref,omitempty"`
	ExternalURL        string                       `json:"external_url,omitempty"`
	ExternalPRRefs     []string                     `json:"external_pr_refs,omitempty"`
	ExternalPRURLs     map[string]string            `json:"external_pr_urls,omitempty"`
	Zone               zone.Zone                    `json:"zone"`
	MaxMinutes         int                          `json:"max_minutes"`
	MaxCostUSD         float64                      `json:"max_cost_usd"`
}

type hillMovedPayload struct {
	HandoffResult   *caseflow.HandoffResult `json:"handoff_result,omitempty"`
	Interrupted     bool                    `json:"interrupted,omitempty"`
	From            caseflow.HillState      `json:"from"`
	To              caseflow.HillState      `json:"to"`
	AssignedSeat    string                  `json:"assigned_seat,omitempty"`
	AssignedSession string                  `json:"assigned_session,omitempty"`
	ResumeTarget    caseflow.HillState      `json:"resume_target,omitempty"`
	SpentMinutes    int                     `json:"spent_minutes,omitempty"`
	SpentCostUSD    float64                 `json:"spent_cost_usd,omitempty"`
	ExtendMinutes   int                     `json:"extend_minutes,omitempty"`
	Reason          string                  `json:"reason,omitempty"`
}

// MaxBudgetExtendMinutes caps a single manual or decision-driven time budget extension (24 hours).
const MaxBudgetExtendMinutes = 1440

// ParseExtendMinutesOption parses budget extension options of the form "extend_<N>m"
// (e.g., "extend_15m", "extend_30m", "extend_60m", "extend_180m", "extend_360m").
func ParseExtendMinutesOption(option string) (int, bool) {
	if !strings.HasPrefix(option, "extend_") || !strings.HasSuffix(option, "m") {
		return 0, false
	}
	numStr := strings.TrimSuffix(strings.TrimPrefix(option, "extend_"), "m")
	if numStr == "" {
		return 0, false
	}
	minutes := 0
	for _, ch := range numStr {
		if ch < '0' || ch > '9' {
			return 0, false
		}
		minutes = minutes*10 + int(ch-'0')
		if minutes > MaxBudgetExtendMinutes {
			return 0, false
		}
	}
	if minutes <= 0 {
		return 0, false
	}
	return minutes, true
}

func budgetExtensionDecisionOptions() []caseflow.DecisionOption {
	return []caseflow.DecisionOption{
		{OptionID: "extend_30m", Label: "시간 예산 30분 연장 후 재개", ExpectedOutcome: "30분 추가 후 작업을 이어갑니다", Risk: "추가 실행 시간 사용"},
		{OptionID: "extend_60m", Label: "(권장) 시간 예산 1시간(60분) 연장 후 재개", ExpectedOutcome: "1시간 추가 후 작업을 이어갑니다", Risk: "추가 실행 시간 사용"},
		{OptionID: "extend_180m", Label: "시간 예산 3시간(180분) 연장 후 재개", ExpectedOutcome: "장시간 벤치마크·검증 작업을 이어갑니다", Risk: "장시간 실행 자원 사용"},
		{OptionID: "extend_360m", Label: "시간 예산 6시간(360분) 연장 후 재개", ExpectedOutcome: "대규모 장시간 작업을 이어갑니다", Risk: "장시간 실행 자원 사용"},
	}
}

func budgetExtensionApproveOptions() []string {
	return []string{"extend_30m", "extend_60m", "extend_180m", "extend_360m"}
}

// ExtendCaseBudget proactively increases a non-terminal Case's MaxMinutes time budget
// and persists the extension to the case ledger.
func (s *Service) ExtendCaseBudget(ctx context.Context, caseID string, addMinutes int) (*caseflow.Case, error) {
	cid := strings.TrimSpace(caseID)
	if cid == "" {
		return nil, errors.New("case_id is required")
	}
	if addMinutes <= 0 || addMinutes > MaxBudgetExtendMinutes {
		return nil, fmt.Errorf("extend_minutes must be between 1 and %d", MaxBudgetExtendMinutes)
	}
	c, evs, err := s.LoadCaseWithEvents(ctx, cid)
	if err != nil {
		return nil, err
	}
	if c.Aborted || c.State == caseflow.Verified || c.State == caseflow.Closed {
		return nil, fmt.Errorf("cannot extend budget of finished case %s (%s)", cid, c.State)
	}
	payload, _ := json.Marshal(hillMovedPayload{
		From:          c.State,
		To:            c.State,
		ExtendMinutes: addMinutes,
		Reason:        fmt.Sprintf("시간 예산 +%d분 사전 연장", addMinutes),
	})
	var expectedSeq int64
	if len(evs) > 0 {
		expectedSeq = evs[len(evs)-1].Seq
	}
	if err := s.appendCaseIfSeq(ctx, cid, expectedSeq, ledger.Event{
		Type:   ledger.HillMoved,
		CaseID: cid,
		Zone:   c.Zone,
		Actor:  ledger.Actor{Kind: "operator", ID: "console"},
		Data:   payload,
	}); err != nil {
		return nil, err
	}
	c.Appetite.MaxMinutes += addMinutes
	return c, nil
}

// CaseProposalOverride carries optional operator edits applied right before admitting a `case_propose` card.
type CaseProposalOverride struct {
	Goal                 string `json:"goal,omitempty"`
	Details              string `json:"details,omitempty"`
	AssignedSeat         string `json:"assigned_seat,omitempty"`
	MaxMinutes           int    `json:"max_minutes,omitempty"`
	WorkspaceID          string `json:"workspace_id,omitempty"`
	TargetBranch         string `json:"target_branch,omitempty"`
	TargetReleaseID      string `json:"target_release_id,omitempty"`
	AutoMergeOnVerify    bool   `json:"auto_merge_on_verify,omitempty"`
	ProjectID            string `json:"project_id,omitempty"`
	TargetReleaseIDSet   bool   `json:"target_release_id_set,omitempty"`
	AutoMergeOnVerifySet bool   `json:"auto_merge_on_verify_set,omitempty"`
}

// UnmarshalJSON tracks explicit presence of target_release_id (including "") and
// auto_merge_on_verify (including false) so operator opt-outs override defaults cleanly.
func (o *CaseProposalOverride) UnmarshalJSON(data []byte) error {
	type alias CaseProposalOverride
	var dec alias
	if err := json.Unmarshal(data, &dec); err != nil {
		return err
	}
	var raw map[string]json.RawMessage
	if err := json.Unmarshal(data, &raw); err == nil {
		if _, ok := raw["target_release_id"]; ok {
			dec.TargetReleaseIDSet = true
		}
		if _, ok := raw["auto_merge_on_verify"]; ok {
			dec.AutoMergeOnVerifySet = true
		}
	}
	*o = CaseProposalOverride(dec)
	return nil
}

// Normalized returns a trimmed copy or nil if no override fields are set.
func (o *CaseProposalOverride) Normalized() *CaseProposalOverride {
	if o == nil {
		return nil
	}
	n := &CaseProposalOverride{
		Goal:                 strings.TrimSpace(o.Goal),
		Details:              strings.TrimSpace(o.Details),
		AssignedSeat:         strings.TrimSpace(o.AssignedSeat),
		MaxMinutes:           o.MaxMinutes,
		WorkspaceID:          strings.TrimSpace(o.WorkspaceID),
		TargetBranch:         strings.TrimSpace(o.TargetBranch),
		TargetReleaseID:      strings.TrimSpace(o.TargetReleaseID),
		AutoMergeOnVerify:    o.AutoMergeOnVerify,
		ProjectID:            strings.TrimSpace(o.ProjectID),
		TargetReleaseIDSet:   o.TargetReleaseIDSet || strings.TrimSpace(o.TargetReleaseID) != "",
		AutoMergeOnVerifySet: o.AutoMergeOnVerifySet || o.AutoMergeOnVerify,
	}
	if n.Goal == "" && n.Details == "" && n.AssignedSeat == "" && n.MaxMinutes == 0 &&
		n.WorkspaceID == "" && n.TargetBranch == "" && n.TargetReleaseID == "" &&
		!n.AutoMergeOnVerify && n.ProjectID == "" && !n.TargetReleaseIDSet && !n.AutoMergeOnVerifySet {
		return nil
	}
	return n
}

type decisionResolvedPayload struct {
	DecisionID           string                `json:"decision_id"`
	Action               string                `json:"action"`
	ExtendMinutes        int                   `json:"extend_minutes,omitempty"`
	ExtendCostUSD        float64               `json:"extend_cost_usd,omitempty"`
	CorrectionNote       string                `json:"correction_note,omitempty"`
	SourceZone           zone.Zone             `json:"source_zone"`
	EvidenceVerification string                `json:"evidence_verification,omitempty"`
	EvidenceTokenSHA256  string                `json:"evidence_token_sha256,omitempty"`
	ProposalOverride     *CaseProposalOverride `json:"proposal_override,omitempty"`
}

type caseWorkspaceAssignedPayload struct {
	WorkspaceID     string `json:"workspace_id"`
	PrevWorkspaceID string `json:"prev_workspace_id,omitempty"`
	AssignedSession string `json:"assigned_session,omitempty"`
}

type caseReleaseOptionsUpdatedPayload struct {
	TargetReleaseID   string `json:"target_release_id"`
	AutoMergeOnVerify bool   `json:"auto_merge_on_verify"`
}

// OpenCaseOptions configures direct Case creation with optional multi-line Markdown details and explicit Seat/Session binding.
type OpenCaseOptions struct {
	ProjectID          string
	WorkspaceID        string
	VerificationTarget *caseflow.VerificationTarget
	RemoteHandoff      *caseflow.RemoteHandoffRef
	ID                 string
	AutoGenerateID     bool
	Goal               string
	Details            string
	AssignedSeat       string
	AssignedSession    string
	TargetReleaseID    string
	AutoMergeOnVerify  bool
	ExternalRef        string
	Zone               zone.Zone
	MaxMinutes         int
	MaxCostUSD         float64
}

func (s *Service) nextSequentialCaseID(ctx context.Context) (string, error) {
	existing, err := s.store.ListCases(ctx)
	if err != nil {
		return "", err
	}
	upperSet := make(map[string]bool, len(existing))
	maxNum := 0
	for _, cid := range existing {
		up := strings.ToUpper(strings.TrimSpace(cid))
		upperSet[up] = true
		if rest, ok := strings.CutPrefix(up, "CASE-"); ok && len(rest) > 0 && len(rest) <= 6 {
			n := 0
			allDigits := true
			for _, ch := range rest {
				if ch < '0' || ch > '9' {
					allDigits = false
					break
				}
				n = n*10 + int(ch-'0')
			}
			if allDigits && n > maxNum {
				maxNum = n
			}
		}
	}
	for next := maxNum + 1; ; next++ {
		cand := fmt.Sprintf("CASE-%02d", next)
		if next >= 100 {
			cand = fmt.Sprintf("CASE-%d", next)
		}
		if !upperSet[strings.ToUpper(cand)] {
			return cand, nil
		}
	}
}

// DeriveCaseGoalFromDetails extracts a crisp single-line Case title from multi-line Markdown `details` when `goal` is omitted.
func DeriveCaseGoalFromDetails(goal, details string) string {
	if cleanGoal := compactOneLineTitle(goal, 200); cleanGoal != "" {
		return cleanGoal
	}
	for _, rawLine := range strings.Split(strings.ReplaceAll(details, "\r\n", "\n"), "\n") {
		line := strings.TrimSpace(rawLine)
		line = strings.TrimLeft(line, "#*-+> ")
		line = strings.TrimSpace(line)
		if line != "" {
			return compactOneLineTitle(line, 120)
		}
	}
	return ""
}

// OpenCase creates a new Case, admits it to Uphill Investigating, and records facts to the case ledger.
func (s *Service) OpenCase(ctx context.Context, id, goal string, z zone.Zone, maxMinutes int, maxCostUSD float64) (*caseflow.Case, error) {
	return s.OpenCaseWithOptions(ctx, OpenCaseOptions{
		ID: id, Goal: goal, Zone: z, MaxMinutes: maxMinutes, MaxCostUSD: maxCostUSD,
	})
}

// OpenCaseWithExternalRef creates a new Case with an optional external tracker reference (e.g. "github:org/repo#42").
func (s *Service) OpenCaseWithExternalRef(ctx context.Context, id, goal, externalRef string, z zone.Zone, maxMinutes int, maxCostUSD float64) (*caseflow.Case, error) {
	return s.OpenCaseWithOptions(ctx, OpenCaseOptions{
		ID: id, Goal: goal, ExternalRef: externalRef, Zone: z, MaxMinutes: maxMinutes, MaxCostUSD: maxCostUSD,
	})
}

// OpenCaseWithOptions creates a new Case with optional multi-line Markdown `Details` and explicit `AssignedSeat` / `AssignedSession`.
func (s *Service) OpenCaseWithOptions(ctx context.Context, opts OpenCaseOptions) (*caseflow.Case, error) {
	z := opts.Zone
	if err := s.checkZoneAllowedByTier(z); err != nil {
		return nil, err
	}
	if assigned := strings.TrimSpace(opts.AssignedSeat); assigned != "" && s.IsSeatProvisionIncomplete(ctx, z, assigned) {
		return nil, fmt.Errorf("%w: %s", ErrSeatProvisionIncomplete, assigned)
	}
	cleanDetails := strings.TrimSpace(strings.ReplaceAll(opts.Details, "\r\n", "\n"))
	if len(cleanDetails) > 65536 {
		var db strings.Builder
		appendBoundedUTF8Chunk(&db, cleanDetails, "", 65536)
		cleanDetails = strings.TrimSpace(db.String())
	}
	cleanGoal := DeriveCaseGoalFromDetails(opts.Goal, cleanDetails)
	targetRelID := strings.TrimSpace(opts.TargetReleaseID)
	if targetRelID != "" {
		if err := s.validateTargetReleaseForCase(ctx, targetRelID, strings.TrimSpace(opts.WorkspaceID)); err != nil {
			return nil, err
		}
	}
	s.proposalMu.Lock()
	proposalUnlocked := false
	defer func() {
		if !proposalUnlocked {
			s.proposalMu.Unlock()
		}
	}()

	id := strings.TrimSpace(opts.ID)
	if id == "" && opts.AutoGenerateID {
		genID, gErr := s.nextSequentialCaseID(ctx)
		if gErr != nil {
			return nil, gErr
		}
		id = genID
	}
	c, err := caseflow.New(id, cleanGoal, z, opts.MaxMinutes, opts.MaxCostUSD)
	if err != nil {
		return nil, err
	}
	c.ProjectID = strings.TrimSpace(opts.ProjectID)
	if c.ProjectID != "" {
		ws, ok := s.Workspace(opts.WorkspaceID)
		if !ok || ws.Projects[c.ProjectID].ID == "" || z != zone.Secure {
			return nil, errors.New("project unavailable in workspace or zone")
		}
	}
	c.WorkspaceID = opts.WorkspaceID
	if c.WorkspaceID != "" {
		ws, ok := s.Workspace(c.WorkspaceID)
		if !ok {
			return nil, errors.New("unknown workspace")
		}
		if id := strings.TrimSpace(opts.AssignedSeat); id != "" && !slices.Contains(ws.Seats, id) {
			return nil, errors.New("seat outside workspace")
		}
	}
	c.Details = cleanDetails
	c.TargetReleaseID = targetRelID
	c.AutoMergeOnVerify = targetRelID != "" && opts.AutoMergeOnVerify
	c.ExternalRef = strings.TrimSpace(opts.ExternalRef)
	if opts.VerificationTarget != nil {
		vt := *opts.VerificationTarget
		vt.ReleaseID = strings.TrimSpace(vt.ReleaseID)
		vt.StageID = strings.TrimSpace(vt.StageID)
		vt.MilestoneID = strings.TrimSpace(vt.MilestoneID)
		vt.CandidateSHA = strings.TrimSpace(vt.CandidateSHA)
		if vt.ReleaseID != "" && vt.MilestoneID != "" {
			c.VerificationTarget = &vt
		}
	}
	if opts.RemoteHandoff != nil {
		rh := *opts.RemoteHandoff
		rh.Node = strings.TrimSpace(rh.Node)
		rh.HandoffID = strings.TrimSpace(rh.HandoffID)
		rh.ParentCase = strings.TrimSpace(rh.ParentCase)
		rh.Project = strings.TrimSpace(rh.Project)
		if rh.HandoffID != "" {
			c.RemoteHandoff = &rh
		}
	}

	explicitSeat := strings.TrimSpace(opts.AssignedSeat)
	explicitSess, sessErr := normalizeOptionalSessionID(opts.AssignedSession)
	if sessErr != nil {
		return nil, sessErr
	}
	if explicitSeat != "" {
		seats, lErr := s.ListSeats(ctx, zone.Secure)
		if lErr != nil {
			return nil, lErr
		}
		st, exists := seats[explicitSeat]
		if !exists {
			return nil, fmt.Errorf("seat %q is not provisioned", explicitSeat)
		}
		if st.Zone != z {
			return nil, fmt.Errorf("cannot assign %s seat %q onto %s case %q", st.Zone, st.SeatID, z, id)
		}
		c.AssignedSeat = st.SeatID
		if explicitSess != "" {
			c.AssignedSession = explicitSess
		} else {
			c.AssignedSession = s.preferredCaseSession(ctx, c, st)
		}
	} else {
		if autoSeat, judgeErr := s.pickDefaultSeatForCaseInWorkspace(ctx, c.WorkspaceID, z, c.ExternalRef, cleanGoal+" "+cleanDetails); judgeErr != nil {
			return nil, judgeErr
		} else if autoSeat != "" {
			c.AssignedSeat = autoSeat
			if explicitSess != "" {
				c.AssignedSession = explicitSess
			} else {
				seats, e := s.ListSeats(ctx, z)
				if e != nil {
					return nil, e
				}
				c.AssignedSession = s.preferredCaseSession(ctx, c, seats[autoSeat])
			}
		}
	}
	openData, err := json.Marshal(caseOpenedPayload{
		WorkspaceID: c.WorkspaceID, ProjectID: c.ProjectID,
		VerificationTarget: c.VerificationTarget,
		RemoteHandoff:      c.RemoteHandoff,
		Goal:               cleanGoal,
		Details:            c.Details,
		AssignedSeat:       c.AssignedSeat,
		AssignedSession:    c.AssignedSession,
		TargetReleaseID:    c.TargetReleaseID,
		AutoMergeOnVerify:  c.AutoMergeOnVerify,
		ExternalRef:        c.ExternalRef,
		Zone:               z,
		MaxMinutes:         opts.MaxMinutes,
		MaxCostUSD:         opts.MaxCostUSD,
	})
	if err != nil {
		return nil, err
	}
	moveData, err := json.Marshal(hillMovedPayload{
		From: caseflow.Triage, To: caseflow.Investigating,
		AssignedSeat: c.AssignedSeat, AssignedSession: c.AssignedSession,
		Reason: "admitted from CLI",
	})
	if err != nil {
		return nil, err
	}
	if err := s.appendCaseIfSeq(ctx, id, 0,
		ledger.Event{Type: ledger.CaseOpened, CaseID: id, Zone: z, Actor: ledger.Actor{Kind: "manager", ID: "local"}, Data: openData},
		ledger.Event{Type: ledger.HillMoved, CaseID: id, Zone: z, Actor: ledger.Actor{Kind: "coordinator", ID: "nerv"}, Data: moveData},
	); err != nil {
		return nil, err
	}
	_ = c.Admit()
	if initSteps := ExtractAgentTodoSteps(c.Details); len(initSteps) > 0 {
		_, _ = s.SaveCaseSteps(c.ID, c.Zone, initSteps)
	}
	s.proposalMu.Unlock()
	proposalUnlocked = true
	if c.TargetReleaseID != "" {
		_ = s.ensureCaseIncludedInRelease(ctx, c.TargetReleaseID, c.ID)
	}
	return c, nil
}

func (s *Service) validateTargetReleaseForCase(ctx context.Context, releaseID, workspaceID string) error {
	releaseID = strings.TrimSpace(releaseID)
	if releaseID == "" {
		return nil
	}
	rels, err := s.ListReleases(ctx, zone.Secure)
	if err != nil {
		return err
	}
	rel, ok := rels[releaseID]
	if !ok {
		return fmt.Errorf("target release %q not found", releaseID)
	}
	if !rel.State.CanUpdateMilestones() {
		return fmt.Errorf("%w: target release %s is already %s", ErrReleaseFinalized, releaseID, rel.State)
	}
	wsID := strings.TrimSpace(workspaceID)
	relWS := strings.TrimSpace(rel.WorkspaceID)
	if wsID != "" && relWS != "" && relWS != wsID {
		return fmt.Errorf("target release %q belongs to workspace %q, not %q", releaseID, relWS, wsID)
	}
	return nil
}

func (s *Service) ensureCaseIncludedInRelease(ctx context.Context, releaseID, caseID string) error {
	releaseID = strings.TrimSpace(releaseID)
	caseID = strings.TrimSpace(caseID)
	if releaseID == "" || caseID == "" {
		return nil
	}
	rels, err := s.ListReleases(ctx, zone.Secure)
	if err != nil {
		return err
	}
	rel, ok := rels[releaseID]
	if !ok || !rel.State.CanUpdateMilestones() {
		return nil
	}
	if slices.Contains(rel.IncludedCases, caseID) {
		return nil
	}
	updated := append(slices.Clone(rel.IncludedCases), caseID)
	_, err = s.UpdateReleasePlan(ctx, releaseID, ReleasePlanPatch{
		IncludedCases: updated,
		HasCases:      true,
	})
	return err
}

// UpdateCaseReleaseOptions updates a Case's target_release_id and auto_merge_on_verify options.
// When target_release_id points to an unfinalized release, the case is automatically added to that release's included_cases.
func (s *Service) UpdateCaseReleaseOptions(ctx context.Context, caseID, targetReleaseID string, autoMergeOnVerify bool) (*caseflow.Case, error) {
	caseID = strings.TrimSpace(caseID)
	targetReleaseID = strings.TrimSpace(targetReleaseID)
	if targetReleaseID == "" {
		autoMergeOnVerify = false
	}
	if caseID == "" {
		return nil, errors.New("case_id is required")
	}

	var updatedCase *caseflow.Case
	err := func() error {
		s.proposalMu.Lock()
		defer s.proposalMu.Unlock()

		for attempt := 0; attempt < 5; attempt++ {
			c, evs, err := s.LoadCaseWithEvents(ctx, caseID)
			if err != nil {
				return err
			}
			if targetReleaseID != "" {
				if err := s.validateTargetReleaseForCase(ctx, targetReleaseID, c.WorkspaceID); err != nil {
					return err
				}
			}
			if c.TargetReleaseID == targetReleaseID && c.AutoMergeOnVerify == autoMergeOnVerify {
				updatedCase = c
				return nil
			}
			payload, err := json.Marshal(caseReleaseOptionsUpdatedPayload{
				TargetReleaseID:   targetReleaseID,
				AutoMergeOnVerify: autoMergeOnVerify,
			})
			if err != nil {
				return err
			}
			var lastSeq int64
			if len(evs) > 0 {
				lastSeq = evs[len(evs)-1].Seq
			}
			err = s.appendCaseIfSeq(ctx, caseID, lastSeq, ledger.Event{
				Type:   ledger.CaseReleaseOptionsUpdated,
				CaseID: caseID,
				Zone:   c.Zone,
				Actor:  ledger.Actor{Kind: "manager", ID: "local"},
				Data:   payload,
			})
			if errors.Is(err, port.ErrLedgerSeqConflict) {
				continue
			}
			if err != nil {
				return err
			}
			c.TargetReleaseID = targetReleaseID
			c.AutoMergeOnVerify = autoMergeOnVerify
			updatedCase = c
			return nil
		}
		return fmt.Errorf("conflict updating release options on case %q", caseID)
	}()
	if err != nil {
		return nil, err
	}
	if updatedCase != nil && updatedCase.TargetReleaseID != "" {
		_ = s.ensureCaseIncludedInRelease(ctx, updatedCase.TargetReleaseID, updatedCase.ID)
	}
	return updatedCase, nil
}

// AssignCaseWorkspace binds an unassigned (workspace_id == "") case to a registered workspace.
// Overwriting an existing different workspace assignment is rejected to preserve workspace isolation.
func (s *Service) AssignCaseWorkspace(ctx context.Context, caseID, workspaceID string) (*caseflow.Case, error) {
	caseID = strings.TrimSpace(caseID)
	workspaceID = strings.TrimSpace(workspaceID)
	if caseID == "" {
		return nil, errors.New("case_id is required")
	}
	if workspaceID == "" {
		return nil, errors.New("workspace_id is required")
	}
	ws, ok := s.Workspace(workspaceID)
	if !ok {
		return nil, fmt.Errorf("unknown workspace %q", workspaceID)
	}

	s.proposalMu.Lock()
	defer s.proposalMu.Unlock()

	for attempt := 0; attempt < 5; attempt++ {
		c, evs, err := s.LoadCaseWithEvents(ctx, caseID)
		if err != nil {
			return nil, err
		}
		if c.WorkspaceID != "" {
			if c.WorkspaceID == workspaceID {
				return c, nil
			}
			return nil, fmt.Errorf("case %q is already assigned to workspace %q", caseID, c.WorkspaceID)
		}
		var newSession string
		if seatID := strings.TrimSpace(c.AssignedSeat); seatID != "" {
			if !slices.Contains(ws.Seats, seatID) {
				return nil, fmt.Errorf("assigned seat %q is outside workspace %q", seatID, workspaceID)
			}
			if seats, sErr := s.ListSeats(ctx, zone.Secure); sErr == nil {
				if st, exists := seats[seatID]; exists && st.Zone != c.Zone {
					return nil, fmt.Errorf("assigned seat %q zone %s is incompatible with case zone %s", seatID, st.Zone, c.Zone)
				}
			}
			primary := workspace.SeatSessionID(workspaceID, seatID)
			curSess := strings.TrimSpace(c.AssignedSession)
			if curSess == "" || (curSess != primary && !strings.HasPrefix(curSess, primary+"-")) {
				newSession = primary
			}
		}
		payload, err := json.Marshal(caseWorkspaceAssignedPayload{
			WorkspaceID:     workspaceID,
			PrevWorkspaceID: c.WorkspaceID,
			AssignedSession: newSession,
		})
		if err != nil {
			return nil, err
		}
		var lastSeq int64
		if len(evs) > 0 {
			lastSeq = evs[len(evs)-1].Seq
		}
		err = s.appendCaseIfSeq(ctx, caseID, lastSeq, ledger.Event{
			Type:   ledger.CaseWorkspaceAssigned,
			CaseID: caseID,
			Zone:   c.Zone,
			Actor:  ledger.Actor{Kind: "manager", ID: "local"},
			Data:   payload,
		})
		if errors.Is(err, port.ErrLedgerSeqConflict) {
			continue
		}
		if err != nil {
			return nil, err
		}
		c.WorkspaceID = workspaceID
		if newSession != "" {
			c.AssignedSession = newSession
		}
		return c, nil
	}
	return nil, fmt.Errorf("conflict assigning workspace %q to case %q", workspaceID, caseID)
}

func extractJSONStringField(raw []byte, key string) string {
	var m map[string]any
	if json.Unmarshal(raw, &m) != nil {
		return ""
	}
	if s, ok := m[key].(string); ok {
		return strings.TrimSpace(s)
	}
	return ""
}

// RequestDeclassification runs the deterministic scanner first; if clean, queues a DecisionItem
// (decision_id = "dec_*", ref_id = "decl_*") in the Manager Decision Inbox; if dirty, records
// artifact.declass_rejected to the secure global ledger.
func (s *Service) RequestDeclassification(ctx context.Context, caseID, decisionID, sourceURI, summary string) (port.ScanReceipt, error) {
	if err := s.checkZoneAllowedByTier(zone.Open); err != nil {
		return port.ScanReceipt{}, err
	}
	if !strings.HasPrefix(decisionID, "dec_") {
		decisionID = "dec_" + decisionID
	}
	declassID := "decl_" + strings.TrimPrefix(decisionID, "dec_")
	receipt := s.declass.Scan(summary)
	if !receipt.Passed {
		rejData, _ := json.Marshal(map[string]any{
			"declass_id":  declassID,
			"decision_id": decisionID,
			"source_uri":  sourceURI,
			"stage":       "scanner",
			"reasons":     receipt.Findings,
		})
		_, err := s.store.AppendGlobal(ctx, zone.Secure, ledger.Event{
			Type: ledger.ArtifactDeclassRejected, CaseID: caseID, Zone: zone.Secure,
			Actor: ledger.Actor{Kind: "coordinator", ID: "nerv"}, Data: rejData,
		})
		return receipt, err
	}

	c, err := s.LoadCase(ctx, caseID)
	if err != nil {
		return receipt, err
	}
	if c.Zone != zone.Secure {
		return receipt, fmt.Errorf("declassification review requires a secure case")
	}
	pubHash := sha256Hex([]byte(summary))
	targetPubURI := sourceURI
	if !strings.HasSuffix(targetPubURI, ".public") {
		targetPubURI += ".public"
	}
	var srcSHA, prodSeat, prodArch string
	if s.artifacts != nil {
		srcRec, found, lErr := s.artifacts.Lookup(ctx, zone.Secure, sourceURI)
		if lErr != nil {
			return receipt, lErr
		}
		if !found || strings.TrimSpace(srcRec.SHA256) == "" {
			return receipt, fmt.Errorf("source artifact %q with pinned sha256 not found in secure hub", sourceURI)
		}
		srcSHA = srcRec.SHA256
		prodSeat = srcRec.ProducerSeat
		prodArch = srcRec.ProducerArchetype
	}

	dec := caseflow.DecisionItem{
		DecisionID:   decisionID,
		RefID:        declassID,
		TargetSHA256: pubHash,
		Declassify: &caseflow.DeclassifySpec{
			DeclassID:           declassID,
			SourceURI:           sourceURI,
			SourceSHA256:        srcSHA,
			TargetPublicURI:     targetPubURI,
			PublicPayload:       summary,
			PublicPayloadSHA256: pubHash,
			ProducerSeat:        prodSeat,
			ProducerArchetype:   prodArch,
		},
		CaseID:         caseID,
		Kind:           caseflow.KindDeclassify,
		RiskTier:       caseflow.DefaultRiskTier(caseflow.KindDeclassify),
		BlockingCase:   false,
		Headline:       fmt.Sprintf("산출물 %s 비식별 요약본(.public) 반출 승인 요청", sourceURI),
		BlockingImpact: "반출 승인 전까지 개방 구역 후속 작업 대기",
		TriedAndEvidence: []string{
			fmt.Sprintf("자동 스캐너 규칙 %d개 통과: %s", len(receipt.CheckedRules), strings.Join(receipt.CheckedRules, ", ")),
			fmt.Sprintf("public_payload_sha256: %s", pubHash),
		},
		Options: []caseflow.DecisionOption{
			{OptionID: "approve_public", Label: "(권장) 개방 구역에 게시 승인", ExpectedOutcome: "개방 구역 산출물 저장소에 .public 파생본 게시", Risk: "문맥상 비정형 기밀 유무 최종 확인 필요"},
			{OptionID: "reject_declass", Label: "반출 거절", ExpectedOutcome: "외부 공유 차단", Risk: "개방 구역 작업 수행 불가"},
		},
		ApproveOptions: []string{"approve_public"},
		SystemActions:  []string{"defer", "abort_case"},
		Recommendation: "approve_public",
	}
	b, err := json.Marshal(dec)
	if err != nil {
		return receipt, err
	}
	_, err = s.store.AppendCase(ctx, caseID, ledger.Event{
		Type: ledger.DecisionRequested, CaseID: caseID, Zone: zone.Secure,
		Actor: ledger.Actor{Kind: "coordinator", ID: "nerv"}, Data: b,
	})
	return receipt, err
}

// GlobalDecisions replays release-scoped decisions (such as deploy_approve and milestone_waive)
// stored on the secure global ledger independently of any Case stream.

func (s *Service) LoadCase(ctx context.Context, caseID string) (*caseflow.Case, error) {
	c, _, err := s.LoadCaseWithEvents(ctx, caseID)
	return c, err
}

// LoadCaseWithEvents reads `caseID`'s JSONL stream ONCE and returns both the replayed `*caseflow.Case`
// and the raw event slice so BFF/service callers never re-read the same ledger file multiple times per request.
func (s *Service) LoadCaseWithEvents(ctx context.Context, caseID string) (*caseflow.Case, []ledger.Event, error) {
	evs, err := s.store.ReadCase(ctx, caseID, 0)
	if err != nil {
		return nil, nil, err
	}
	if len(evs) == 0 {
		return nil, nil, fmt.Errorf("case %q not found", caseID)
	}
	var c *caseflow.Case
	passedTasks := make(map[string]bool)
	for _, ev := range evs {
		switch ev.Type {
		case ledger.CaseOpened:
			var p caseOpenedPayload
			if err := json.Unmarshal(ev.Data, &p); err != nil {
				return nil, nil, err
			}
			c, err = caseflow.New(caseID, p.Goal, p.Zone, p.MaxMinutes, p.MaxCostUSD)
			if err != nil {
				return nil, nil, err
			}
			c.WorkspaceID = p.WorkspaceID
			c.ProjectID = p.ProjectID
			c.VerificationTarget = p.VerificationTarget
			c.RemoteHandoff = p.RemoteHandoff
			c.ParentCase = p.ParentCase
			c.Details = p.Details
			c.AssignedSeat = p.AssignedSeat
			c.AssignedSession = p.AssignedSession
			c.TargetReleaseID = strings.TrimSpace(p.TargetReleaseID)
			c.AutoMergeOnVerify = p.AutoMergeOnVerify
			c.SourceRoutineID = strings.TrimSpace(p.SourceRoutineID)
			c.SourceRoutineTitle = strings.TrimSpace(p.SourceRoutineTitle)
			c.ExternalRef = p.ExternalRef
			c.ExternalURL = p.ExternalURL
			c.ExternalPRRefs = slices.Clone(p.ExternalPRRefs)
			if len(p.ExternalPRURLs) > 0 {
				c.ExternalPRURLs = make(map[string]string, len(p.ExternalPRURLs))
				for k, v := range p.ExternalPRURLs {
					c.ExternalPRURLs[k] = v
				}
			}
		case ledger.HillMoved:
			if c == nil {
				continue
			}
			var p hillMovedPayload
			if err := json.Unmarshal(ev.Data, &p); err != nil {
				return nil, nil, err
			}
			if p.HandoffResult != nil {
				c.HandoffResult = p.HandoffResult
			}
			c.State = p.To
			c.Interrupted = p.To == caseflow.Coordinating && (p.Interrupted || ev.Actor == (ledger.Actor{Kind: "manager", ID: "steer"}) || p.Reason == stalledRunRecoveryReason)
			if p.To != caseflow.Closed {
				c.Aborted = false
			}
			if p.AssignedSeat != "" {
				c.AssignedSeat = p.AssignedSeat
			}
			if p.AssignedSession != "" {
				c.AssignedSession = p.AssignedSession
			}
			if p.ResumeTarget != "" {
				c.ResumeTarget = p.ResumeTarget
			}
			if p.SpentMinutes > 0 {
				c.Appetite.SpentMinutes += p.SpentMinutes
			}
			if p.SpentCostUSD > 0 {
				c.Appetite.SpentCostUSD += p.SpentCostUSD
			}
			if p.ExtendMinutes > 0 {
				c.Appetite.MaxMinutes += p.ExtendMinutes
			}
		case ledger.EvidenceRecorded:
			if c != nil {
				c.RecordEvidence()
			}
		case ledger.PactDrafted, ledger.PactRevised:
			if c == nil {
				continue
			}
			var p struct {
				Pact pact.Pact `json:"pact"`
			}
			if json.Unmarshal(ev.Data, &p) == nil && len(p.Pact.Tasks) > 0 {
				c.GatesTotal = len(p.Pact.Tasks)
			}
		case ledger.CellCompleted:
			if c == nil {
				continue
			}
			var p struct {
				CostUSD    float64 `json:"cost_usd"`
				DurationMS int64   `json:"duration_ms"`
			}
			if json.Unmarshal(ev.Data, &p) == nil {
				if p.CostUSD > 0 {
					c.Appetite.SpentCostUSD += p.CostUSD
				}
				if p.DurationMS > 0 {
					c.Appetite.SpentMinutes += int((p.DurationMS + 59999) / 60000)
				}
			}
		case ledger.GateEvaluated:
			if c == nil {
				continue
			}
			var p struct {
				TaskID string `json:"task_id"`
				Passed bool   `json:"passed"`
			}
			if json.Unmarshal(ev.Data, &p) == nil && strings.TrimSpace(p.TaskID) != "" {
				if p.Passed {
					passedTasks[strings.TrimSpace(p.TaskID)] = true
				} else {
					delete(passedTasks, strings.TrimSpace(p.TaskID))
				}
				c.GatesPassed = len(passedTasks)
			}
		case ledger.CaseClosed:
			if c == nil {
				continue
			}
			var p struct {
				Resolution string `json:"resolution"`
			}
			if json.Unmarshal(ev.Data, &p) == nil && p.Resolution == "aborted" {
				c.Aborted = true
			}
		case ledger.CasePRLinked:
			if c == nil {
				continue
			}
			var pr caseflow.CasePullRequest
			if json.Unmarshal(ev.Data, &pr) == nil && pr.Number > 0 {
				updated := false
				for i := range c.PullRequests {
					previous := c.PullRequests[i]
					sameRepo := pr.Repo != "" && strings.EqualFold(previous.Repo, pr.Repo)
					sameConnector := (previous.Repo == "" || pr.Repo == "") && pr.Connector != "" && previous.Connector == pr.Connector
					if previous.Number == pr.Number && (sameRepo || sameConnector) {
						merged := pr
						if merged.Connector == "" {
							merged.Connector = previous.Connector
						}
						if merged.Repo == "" {
							merged.Repo = previous.Repo
						}
						if merged.URL == "" {
							merged.URL = previous.URL
						}
						if merged.HeadBranch == "" {
							merged.HeadBranch = previous.HeadBranch
						}
						if merged.BaseBranch == "" {
							merged.BaseBranch = previous.BaseBranch
						}
						if merged.HeadSHA == "" {
							merged.HeadSHA = previous.HeadSHA
						}
						if merged.MergeSHA == "" {
							merged.MergeSHA = previous.MergeSHA
						}
						if merged.Title == "" {
							merged.Title = previous.Title
						}
						c.PullRequests[i] = merged
						updated = true
						break
					}
				}
				if !updated {
					c.PullRequests = append(c.PullRequests, pr)
				}
				if repo := strings.TrimSpace(pr.Repo); repo != "" {
					ref := fmt.Sprintf("github:%s#%d", repo, pr.Number)
					if !slices.Contains(c.ExternalPRRefs, ref) {
						c.ExternalPRRefs = append(c.ExternalPRRefs, ref)
					}
					if strings.TrimSpace(pr.URL) != "" {
						if c.ExternalPRURLs == nil {
							c.ExternalPRURLs = make(map[string]string)
						}
						c.ExternalPRURLs[ref] = strings.TrimSpace(pr.URL)
					}
				}
			}
		case ledger.DecisionRequested:
			if c == nil {
				continue
			}
			var d caseflow.DecisionItem
			if err := json.Unmarshal(ev.Data, &d); err != nil {
				return nil, nil, err
			}
			if d.Zone == "" {
				d.Zone = ev.Zone
			}
			if d.Kind == caseflow.KindCasePropose && d.CaseProposal != nil && strings.TrimSpace(d.CaseProposal.SuggestedSeat) != "" {
				if c.AssignedSeat == "" {
					c.AssignedSeat = strings.TrimSpace(d.CaseProposal.SuggestedSeat)
				}
				if c.AssignedSession == "" {
					c.AssignedSession = defaultCaseSessionID(caseID)
				}
			}
			_ = c.RequestDecision(d)
		case ledger.DecisionResolved:
			if c == nil {
				continue
			}
			var p decisionResolvedPayload
			if err := json.Unmarshal(ev.Data, &p); err != nil {
				return nil, nil, err
			}
			if p.Action == "admit_case" && p.ProposalOverride != nil {
				if g := strings.TrimSpace(p.ProposalOverride.Goal); g != "" {
					c.Goal = g
				}
				if d := strings.TrimSpace(p.ProposalOverride.Details); d != "" {
					c.Details = d
				}
				if ws := strings.TrimSpace(p.ProposalOverride.WorkspaceID); ws != "" {
					c.WorkspaceID = ws
				}
				if st := strings.TrimSpace(p.ProposalOverride.AssignedSeat); st != "" {
					c.AssignedSeat = st
				}
				if p.ProposalOverride.MaxMinutes > 0 {
					c.Appetite.MaxMinutes = p.ProposalOverride.MaxMinutes
				}
				if br := strings.TrimSpace(p.ProposalOverride.TargetBranch); br != "" {
					c.TargetBranch = br
				}
				if p.ProposalOverride.TargetReleaseIDSet {
					c.TargetReleaseID = strings.TrimSpace(p.ProposalOverride.TargetReleaseID)
				} else if rel := strings.TrimSpace(p.ProposalOverride.TargetReleaseID); rel != "" {
					c.TargetReleaseID = rel
				}
				if p.ProposalOverride.AutoMergeOnVerifySet {
					c.AutoMergeOnVerify = p.ProposalOverride.AutoMergeOnVerify
				} else if p.ProposalOverride.AutoMergeOnVerify {
					c.AutoMergeOnVerify = true
				}
				if c.TargetReleaseID == "" {
					c.AutoMergeOnVerify = false
				}
				if proj := strings.TrimSpace(p.ProposalOverride.ProjectID); proj != "" {
					c.ProjectID = proj
				}
			}
			_ = c.ResolveDecision(p.DecisionID, p.Action, p.ExtendMinutes, p.ExtendCostUSD)
		case ledger.CaseWorkspaceAssigned:
			if c == nil {
				continue
			}
			var p caseWorkspaceAssignedPayload
			if err := json.Unmarshal(ev.Data, &p); err != nil {
				return nil, nil, err
			}
			if wsID := strings.TrimSpace(p.WorkspaceID); wsID != "" {
				c.WorkspaceID = wsID
			}
			if sess := strings.TrimSpace(p.AssignedSession); sess != "" {
				c.AssignedSession = sess
			}
		case ledger.CaseReleaseOptionsUpdated:
			if c == nil {
				continue
			}
			var p caseReleaseOptionsUpdatedPayload
			if err := json.Unmarshal(ev.Data, &p); err != nil {
				return nil, nil, err
			}
			c.TargetReleaseID = strings.TrimSpace(p.TargetReleaseID)
			c.AutoMergeOnVerify = p.AutoMergeOnVerify
		}
	}
	if c == nil {
		return nil, nil, fmt.Errorf("case %q not found or missing case.opened event", caseID)
	}
	return c, evs, nil
}

// DashboardRow pairs a reconstructed Case with its computed ForecastView.
type DashboardRow struct {
	Case     *caseflow.Case
	Forecast forecast.View
}

// Dashboard reconstructs all Cases and pending Decision Inbox items from the ledger.
func (s *Service) Dashboard(ctx context.Context) ([]DashboardRow, []caseflow.DecisionItem, error) {
	ids, err := s.store.ListCases(ctx)
	if err != nil {
		return nil, nil, err
	}
	rows := make([]DashboardRow, 0, len(ids))
	var inbox []caseflow.DecisionItem
	for _, id := range ids {
		c, err := s.LoadCase(ctx, id)
		if err != nil {
			return nil, nil, err
		}
		if c.IsDismissedProposal() {
			continue
		}
		fv := forecast.Compute(c, nil, nil, nil, nil, 1)
		rows = append(rows, DashboardRow{Case: c, Forecast: fv})
		for _, d := range c.Decisions {
			if !d.Resolved {
				inbox = append(inbox, d)
			}
		}
	}
	if globalDecs, gErr := s.GlobalDecisions(ctx); gErr == nil {
		for _, d := range globalDecs {
			if !d.Resolved {
				inbox = append(inbox, d)
			}
		}
	}
	return rows, inbox, nil
}
