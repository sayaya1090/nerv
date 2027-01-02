package app

import (
	"context"
	"encoding/json"
	"slices"
	"strings"

	"github.com/sayaya1090/nerv/internal/core/caseflow"
	"github.com/sayaya1090/nerv/internal/core/delivery"
	"github.com/sayaya1090/nerv/internal/core/ledger"
	"github.com/sayaya1090/nerv/internal/core/zone"
)

// ProposalValues is a response/receipt, not a patch. Empty releases and false
// auto-merge are meaningful and must survive a JSON round trip.
type ProposalValues struct {
	Goal              string `json:"goal"`
	Details           string `json:"details"`
	AssignedSeat      string `json:"assigned_seat"`
	MaxMinutes        int    `json:"max_minutes"`
	WorkspaceID       string `json:"workspace_id"`
	ProjectID         string `json:"project_id"`
	TargetBranch      string `json:"target_branch"`
	TargetReleaseID   string `json:"target_release_id"`
	AutoMergeOnVerify bool   `json:"auto_merge_on_verify"`
}
type ProposalCase struct {
	ProposalValues
	CaseID   string `json:"case_id"`
	Snapshot string `json:"snapshot"`
}
type ProposalContent struct {
	ProposalValues
	Paths        string `json:"paths"`
	Criteria     string `json:"criteria"`
	Checks       string `json:"checks"`
	TargetCaseID string `json:"target_case_id"`
}
type ProposalDraft struct {
	ProposalContent
	ProposalMode        string         `json:"proposal_mode"`
	SuggestedSeat       string         `json:"suggested_seat"`
	ExpectedSnapshot    string         `json:"expected_snapshot"`
	CurrentCase         *ProposalCase  `json:"current_case,omitempty"`
	TargetCandidates    []ProposalCase `json:"target_candidates"`
	TargetAmbiguous     bool           `json:"target_ambiguous"`
	TargetInvalidReason string         `json:"target_invalid_reason"`
	CanEditRelease      bool           `json:"can_edit_release"`
	CanEditAutoMerge    bool           `json:"can_edit_auto_merge"`
}
type ProposalDiff struct {
	Field   string `json:"field"`
	Before  any    `json:"before"`
	Current any    `json:"current"`
}
type ProposalError struct {
	Code            string         `json:"code"`
	Message         string         `json:"error"`
	Field           string         `json:"field,omitempty"`
	Diffs           []ProposalDiff `json:"diffs,omitempty"`
	CurrentSnapshot string         `json:"current_snapshot,omitempty"`
	CurrentCase     *ProposalCase  `json:"current_case,omitempty"`
	Candidates      []ProposalCase `json:"target_candidates"`
}

func (e *ProposalError) Error() string { return e.Message }
func invalidProposal(field string) error {
	return &ProposalError{Code: "proposal_invalid", Field: field, Message: "invalid proposal field: " + field}
}
func forbiddenProposal() error {
	return &ProposalError{Code: "proposal_forbidden", Message: "proposal outside authorized scope"}
}
func alreadyResolved() error {
	return &ProposalError{Code: "proposal_already_resolved", Message: "proposal already applied with a different selection"}
}
func targetRequired(candidates []ProposalCase) error {
	return &ProposalError{Code: "proposal_target_required", Message: "select an eligible target", Candidates: append([]ProposalCase{}, candidates...)}
}

func proposalCase(c *caseflow.Case) *ProposalCase {
	return &ProposalCase{ProposalValues{c.Goal, c.Details, c.AssignedSeat, c.Appetite.MaxMinutes, c.WorkspaceID, c.ProjectID, c.TargetBranch, c.TargetReleaseID, c.AutoMergeOnVerify}, c.ID, defectSnapshot(c)}
}
func proposalDiff(a, b ProposalContent) []ProposalDiff {
	fields := func(x ProposalContent) map[string]any {
		raw, _ := json.Marshal(x)
		var values map[string]any
		_ = json.Unmarshal(raw, &values)
		return values
	}
	left, right := fields(a), fields(b)
	diffs := []ProposalDiff{}
	for k, v := range right {
		if v != left[k] {
			diffs = append(diffs, ProposalDiff{k, left[k], v})
		}
	}
	slices.SortFunc(diffs, func(a, b ProposalDiff) int { return strings.Compare(a.Field, b.Field) })
	return diffs
}

// Reconstruct the edit baseline from the authorized target ledger, never
// from client-provided "before" values.
func proposalChanged(c *caseflow.Case, history []ledger.Event, expected string) error {
	now := proposalCase(c)
	e := &ProposalError{Code: "proposal_target_changed", Message: "target changed, review the current values", CurrentCase: now, CurrentSnapshot: now.Snapshot}
	var old *caseflow.Case
	passed := map[string]bool{}
	for _, ev := range history {
		var err error
		old, err = applyCaseLedgerEvent(c.ID, old, passed, ev)
		if err != nil {
			break
		}
		if old == nil || old.WorkspaceID != c.WorkspaceID || old.Zone != c.Zone {
			continue
		}
		if defectSnapshot(old) == expected || legacyDefectSnapshot(old) == expected {
			e.Diffs = proposalDiff(ProposalContent{ProposalValues: proposalCase(old).ProposalValues}, ProposalContent{ProposalValues: now.ProposalValues})
			break
		}
	}
	if len(e.Diffs) == 0 {
		e.Diffs = []ProposalDiff{{"snapshot", expected, now.Snapshot}}
	}
	return e
}

func IsEditableProposal(d caseflow.DecisionItem) bool {
	return !d.Resolved && (d.Kind == caseflow.KindCasePropose || d.Defect != nil && hasDecisionOption(d, acceptDefect))
}

func proposalTargetState(t *caseflow.Case, card caseflow.DecisionItem) {
	if t.ID == card.CaseID && card.BlockingCase && t.State == caseflow.BlockedOnDecision {
		t.State = t.ResumeTarget
	}
}

func (s *Service) proposalCandidates(ctx context.Context, c *caseflow.Case, card caseflow.DecisionItem) []ProposalCase {
	out := []ProposalCase{}
	rows, _, err := s.Dashboard(ctx)
	if err != nil {
		return out
	}
	for _, row := range rows {
		t := row.Case
		if t.Zone != c.Zone || t.WorkspaceID != c.WorkspaceID || !strings.Contains(strings.ToLower(t.Goal+" "+t.Details), strings.ToLower(card.Defect.Key)) {
			continue
		}
		proposalTargetState(t, card)
		if s.defectEligible(t, c) {
			out = append(out, *proposalCase(t))
		}
	}
	slices.SortFunc(out, func(a, b ProposalCase) int { return strings.Compare(a.CaseID, b.CaseID) })
	return out
}

func (s *Service) ProposalDraftFor(ctx context.Context, src *caseflow.Case, card caseflow.DecisionItem, workspace, project string) (*ProposalDraft, error) {
	if src == nil || !IsEditableProposal(card) || src.ID != card.CaseID || src.Zone != card.Zone {
		return nil, forbiddenProposal()
	}
	c := *src
	d := &ProposalDraft{ProposalMode: "case_propose", TargetCandidates: []ProposalCase{}, CanEditRelease: c.Zone == zone.Secure, CanEditAutoMerge: c.Zone == zone.Secure}
	d.TargetCaseID = c.ID
	d.ExpectedSnapshot = defectSnapshot(&c)
	if f := card.Defect; f != nil {
		if f.Workspace != src.WorkspaceID || workspace != "" && workspace != src.WorkspaceID {
			return nil, forbiddenProposal()
		}
		d.Paths, d.Criteria, d.Checks, d.TargetCaseID = f.Paths, f.Criteria, f.Checks, f.Target
		if f.Create {
			d.ProposalMode = "defect_create"
			c = caseflow.Case{ID: f.Target, Goal: "결함 수정 · " + f.Key, WorkspaceID: src.WorkspaceID, ProjectID: src.ProjectID, Zone: src.Zone, Appetite: src.Appetite}
		} else {
			d.ProposalMode = "defect_amend"
			t, err := s.LoadCase(ctx, f.Target)
			if err == nil && t != nil {
				if t.Zone != src.Zone || t.WorkspaceID != src.WorkspaceID {
					return nil, forbiddenProposal()
				}
				proposalTargetState(t, card)
			}
			if err != nil || t == nil || !s.defectEligible(t, src) {
				d.TargetCandidates = s.proposalCandidates(ctx, src, card)
				d.TargetAmbiguous = len(d.TargetCandidates) > 1
				d.TargetInvalidReason = "proposal_target_required"
				d.TargetCaseID = ""
				d.ExpectedSnapshot = ""
				d.WorkspaceID = src.WorkspaceID
				return d, nil
			}
			c = *t
			d.CurrentCase = proposalCase(t)
			d.ExpectedSnapshot = d.CurrentCase.Snapshot
		}
	} else if workspace != "" && workspace != c.WorkspaceID {
		if _, ok := s.Workspace(workspace); !ok || c.ParentCase != "" || c.WorkspaceID != "" {
			return nil, forbiddenProposal()
		}
		c.WorkspaceID = workspace
		c.ProjectID = ""
		c.AssignedSeat = ""
		c.TargetReleaseID = ""
		c.AutoMergeOnVerify = false
		c.TargetBranch = ""
	}
	if project != "" {
		ws, ok := s.Workspace(c.WorkspaceID)
		if !ok || c.Zone != zone.Secure || ws.Projects[project].ID == "" {
			return nil, invalidProposal("project_id")
		}
		c.ProjectID = project
	}
	d.ProposalValues = proposalCase(&c).ProposalValues
	if card.Defect == nil {
		defaults, branch, err := s.proposalDefaults(ctx, &c, nil)
		if err != nil {
			return nil, err
		}
		d.TargetReleaseID, d.AutoMergeOnVerify, d.TargetBranch = defaults.TargetReleaseID, defaults.AutoMergeOnVerify, branch
	}
	d.SuggestedSeat = d.AssignedSeat
	if d.SuggestedSeat == "" && card.CaseProposal != nil && c.WorkspaceID == src.WorkspaceID {
		d.SuggestedSeat = card.CaseProposal.SuggestedSeat
	}
	if d.SuggestedSeat == "" {
		if rec, err := s.recommendCase(ctx, &c, ""); err == nil && rec != nil {
			d.SuggestedSeat = rec.Selected
		}
	}
	if d.AssignedSeat == "" && d.ProposalMode == "case_propose" {
		d.AssignedSeat = d.SuggestedSeat
	}
	return d, nil
}

// Independent findings are not approved splits. Only a persisted parent link on
// the case can change the release default, never a client mode or target ID.
func (s *Service) proposalDefaults(ctx context.Context, c *caseflow.Case, o *CaseProposalOverride) (CaseProposalDefaults, string, error) {
	rel, auto, branch := c.TargetReleaseID, c.AutoMergeOnVerify, c.TargetBranch
	var ids []string
	if c.ParentCase != "" {
		parent, err := s.LoadCase(ctx, c.ParentCase)
		if err != nil || parent.WorkspaceID != c.WorkspaceID || parent.Zone != c.Zone {
			return CaseProposalDefaults{}, "", forbiddenProposal()
		}
		rels, err := s.ListReleases(ctx, parent.Zone)
		if err != nil {
			return CaseProposalDefaults{}, "", err
		}
		owner, err := s.assignmentOwner(parent, rels, "")
		if err != nil || owner.ReleaseID != parent.TargetReleaseID {
			return CaseProposalDefaults{}, "", invalidProposal("target_release_id")
		}
		if rel == "" {
			rel, auto = parent.TargetReleaseID, parent.AutoMergeOnVerify
		}
		if branch == "" {
			branch = parent.TargetBranch
		}
	} else {
		ids = s.ActiveReleaseIDsForWorkspace(ctx, c.Zone, c.WorkspaceID)
	}
	if o != nil && o.TargetBranch != "" {
		branch = o.TargetBranch
	}
	return ResolveCaseProposalDefaults(rel, auto, ids, o), branch, nil
}

func (s *Service) ProposalSeats(ctx context.Context, z zone.Zone, ws string) []string {
	seats, _ := s.caseSeats(ctx, &caseflow.Case{Zone: z, WorkspaceID: ws})
	ids := []string{}
	for id, seat := range seats {
		if seat.Zone == z && !s.IsSeatProvisionIncomplete(ctx, z, id) {
			ids = append(ids, id)
		}
	}
	slices.Sort(ids)
	return ids
}

type proposalActorKey struct{}
type ProposalAudit struct {
	Original    ProposalContent `json:"original"`
	Diff        []ProposalDiff  `json:"diff"`
	Approver    string          `json:"approver"`
	Final       ProposalContent `json:"final_applied"`
	RequestHash string          `json:"request_hash"`
	Decision    string          `json:"proposal_decision_id"`
}

func proposalHash(o *CaseProposalOverride) string {
	n := o.Normalized()
	if n != nil {
		n.ExpectedSnapshot = ""
		n.ConfirmDiff = false
		n = n.Normalized()
	}
	b, _ := json.Marshal(n)
	return sha256Hex(b)
}
func newAudit(ctx context.Context, id string, v ProposalContent, o *CaseProposalOverride) *ProposalAudit {
	actor, _ := ctx.Value(proposalActorKey{}).(string)
	if actor == "" {
		actor = "local"
	}
	return &ProposalAudit{Original: v, Final: v, Approver: actor, Decision: id, RequestHash: proposalHash(o)}
}
func (a *ProposalAudit) finish(c *caseflow.Case) {
	a.Final.ProposalValues = proposalCase(c).ProposalValues
	a.Diff = proposalDiff(a.Original, a.Final)
}

// Validate mutable values before they reach either the audit or the guest.
func (s *Service) validateProposalEdit(c *caseflow.Case, o *CaseProposalOverride) error {
	if o == nil {
		return nil
	}
	if c.Zone == zone.Open {
		raw, _ := json.Marshal(o)
		if o.TargetReleaseID != "" || o.AutoMergeOnVerify || o.ProjectID != "" || s.declass != nil && !s.declass.Scan(string(raw)).Passed {
			return forbiddenProposal()
		}
	}
	if o.MaxMinutes < 0 {
		return invalidProposal("max_minutes")
	}
	if o.TargetBranch != "" && (strings.HasPrefix(o.TargetBranch, "-") || !delivery.ValidBackBranch(o.TargetBranch) || strings.HasPrefix(o.TargetBranch, "refs/") || o.TargetBranch == "HEAD") {
		return invalidProposal("target_branch")
	}
	if len(o.Details) > 65536 {
		return invalidProposal("details")
	}
	if o.ConfirmDiff && o.ExpectedSnapshot == "" {
		return invalidProposal("expected_snapshot")
	}
	return nil
}

func proposalRetry(events []ledger.Event, id, option string, o *CaseProposalOverride) error {
	for _, ev := range events {
		if ev.Type != ledger.DecisionResolved {
			continue
		}
		var p decisionResolvedPayload
		if json.Unmarshal(ev.Data, &p) == nil && p.DecisionID == id && p.Action == option {
			if p.ProposalAudit != nil && p.RequestHash == proposalHash(o) || p.ProposalAudit == nil && o == nil {
				return nil
			}
		}
	}
	return alreadyResolved()
}

// A fixed eligible target cannot be redirected. If it disappeared, require
// explicit confirmation against one current, same-workspace matching case.
func (s *Service) defectDestination(ctx context.Context, c *caseflow.Case, card caseflow.DecisionItem, o *CaseProposalOverride) (*caseflow.DefectRequest, error) {
	d := *card.Defect
	if d.Target != "" {
		target, err := s.LoadCase(ctx, d.Target)
		if err == nil && target != nil {
			if target.WorkspaceID != c.WorkspaceID || target.Zone != c.Zone {
				return nil, forbiddenProposal()
			}
			proposalTargetState(target, card)
			if s.defectEligible(target, c) {
				if o != nil && o.TargetCaseID != "" && o.TargetCaseID != target.ID {
					return nil, targetRequired([]ProposalCase{*proposalCase(target)})
				}
				return &d, nil
			}
		}
	}
	candidates := s.proposalCandidates(ctx, c, card)
	for _, candidate := range candidates {
		if o != nil && candidate.CaseID == o.TargetCaseID {
			if !o.ConfirmDiff || o.ExpectedSnapshot != candidate.Snapshot {
				return nil, &ProposalError{Code: "proposal_target_changed", Message: "confirm selected target", CurrentCase: &candidate, CurrentSnapshot: candidate.Snapshot, Diffs: []ProposalDiff{{"target_case_id", d.Target, candidate.CaseID}}}
			}
			d.Target = candidate.CaseID
			d.Snapshot = candidate.Snapshot
			return &d, nil
		}
	}
	return nil, targetRequired(candidates)
}

func (s *Service) applyDefectEdit(ctx context.Context, x *defectExpansion, c *caseflow.Case, o *CaseProposalOverride) error {
	d := &x.Request
	x.ProposalAudit = newAudit(ctx, x.Decision, ProposalContent{proposalCase(c).ProposalValues, d.Paths, d.Criteria, d.Checks, c.ID}, o)
	if o == nil {
		o = &CaseProposalOverride{}
	}
	next := *c
	if o.Goal != "" {
		next.Goal = o.Goal
	}
	if o.Details != "" && o.Details != c.Details {
		if !d.Create && !strings.HasPrefix(o.Details, c.Details) {
			next.Details = strings.TrimSpace(c.Details + "\n\n" + o.Details)
		} else {
			next.Details = o.Details
		}
	}
	if o.MaxMinutes > 0 {
		next.Appetite.MaxMinutes = o.MaxMinutes
	}
	if o.ProjectID != "" {
		ws, ok := s.Workspace(c.WorkspaceID)
		if !ok || c.Zone != zone.Secure || ws.Projects[o.ProjectID].ID == "" {
			return invalidProposal("project_id")
		}
		next.ProjectID = o.ProjectID
	}
	if o.AssignedSeat != "" {
		seats, err := s.caseSeats(ctx, &next)
		if err != nil {
			return err
		}
		st, ok := seats[o.AssignedSeat]
		if !ok || st.Zone != c.Zone || s.IsSeatProvisionIncomplete(ctx, c.Zone, o.AssignedSeat) {
			return forbiddenProposal()
		}
		if next.AssignedSeat != o.AssignedSeat {
			next.AssignedSeat = o.AssignedSeat
			next.AssignedSession = ""
			next.AssignedSession = s.preferredCaseSession(ctx, &next, st)
		}
	}
	x.Session = next.AssignedSession
	if o.TargetBranch != "" {
		next.TargetBranch = o.TargetBranch
	}
	// An independent defect has no inherited release. Only explicit selection
	// may add it to a release, even if the workspace has just one active plan.
	defaults := ResolveCaseProposalDefaults(c.TargetReleaseID, c.AutoMergeOnVerify, nil, o)
	next.TargetReleaseID, next.AutoMergeOnVerify = defaults.TargetReleaseID, defaults.AutoMergeOnVerify
	if next.TargetReleaseID != "" {
		if !slices.Contains(s.ActiveReleaseIDsForWorkspace(ctx, c.Zone, c.WorkspaceID), next.TargetReleaseID) {
			return forbiddenProposal()
		}
		if err := s.validateTargetReleaseForCase(ctx, next.TargetReleaseID, c.WorkspaceID); err != nil {
			return invalidProposal("target_release_id")
		}
	}
	for field, v := range map[string]string{"paths": o.Paths, "criteria": o.Criteria, "checks": o.Checks} {
		if len(v) > 8192 {
			return invalidProposal(field)
		}
	}
	if o.Paths != "" {
		d.Paths = o.Paths
	}
	if o.Checks != "" {
		d.Checks = o.Checks
	}
	if o.Criteria != "" {
		d.Criteria = o.Criteria
	}
	x.Final.Paths, x.Final.Checks, x.Final.Criteria = d.Paths, d.Checks, d.Criteria
	next.Details = strings.TrimSpace(next.Details + "\n\n" + x.details())
	if len(next.Details) > 65536 {
		return invalidProposal("details")
	}
	x.finish(&next)
	return nil
}

// CheckProposalRetry only reads a durable receipt. Never redispatch a duplicate POST.
func (s *Service) CheckProposalRetry(ctx context.Context, cid, id, option string, o *CaseProposalOverride) error {
	c, evs, err := s.LoadCaseWithEvents(ctx, cid)
	if err != nil {
		return err
	}
	d := c.Decisions[id]
	if !d.Resolved || d.SelectedOption != option {
		return alreadyResolved()
	}
	return proposalRetry(evs, id, option, o)
}
