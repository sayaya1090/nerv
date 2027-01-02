package web

import (
	"errors"
	"net/http"
	"strings"

	"github.com/sayaya1090/nerv/internal/app"
	"github.com/sayaya1090/nerv/internal/core/workspace"
	"github.com/sayaya1090/nerv/internal/core/zone"
)

func proposalError(w http.ResponseWriter, err error) bool {
	var p *app.ProposalError
	if !errors.As(err, &p) {
		return false
	}
	status := http.StatusConflict
	switch p.Code {
	case "proposal_invalid":
		status = http.StatusBadRequest
	case "proposal_forbidden":
		status = http.StatusForbidden
	}
	writeNoStoreJSON(w, status, p)
	return true
}
func proposalDenied(w http.ResponseWriter) {
	proposalError(w, &app.ProposalError{Code: "proposal_forbidden", Message: "proposal unavailable"})
}

func (s *Server) handleProposalDefaults(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	q := r.URL.Query()
	wsID := strings.TrimSpace(q.Get("workspace_id"))
	header := strings.TrimSpace(r.Header.Get("X-Nerv-Workspace"))
	if header != "" && wsID != "" && header != wsID || q.Get("zone") != "" && q.Get("zone") != "secure" || header == "" && s.authenticate(r) != privSecureManager {
		proposalDenied(w)
		return
	}
	id := q.Get("decision_id")
	if id == "" {
		proposalError(w, &app.ProposalError{Code: "proposal_invalid", Message: "decision_id required", Field: "decision_id"})
		return
	}
	cards, err := s.reviewInbox(ctx)
	if err != nil {
		writeJSONError(w, 500, "cannot load inbox")
		return
	}
	for _, card := range cards {
		if card.DecisionID != id || card.Zone != zone.Secure || !app.IsEditableProposal(card) || !s.workspaceDecisionAllowed(r, card) {
			continue
		}
		c, err := s.svc.LoadCase(ctx, card.CaseID)
		if err != nil {
			break
		}
		draft, err := s.svc.ProposalDraftFor(ctx, c, card, wsID, q.Get("project_id"))
		if err != nil {
			if !proposalError(w, err) {
				proposalDenied(w)
			}
			return
		}
		if cid := q.Get("case_id"); cid != "" && cid != card.CaseID && (card.Defect == nil || cid != card.Defect.Target) {
			found := false
			for _, candidate := range draft.TargetCandidates {
				if candidate.CaseID == cid {
					draft.ProposalValues = candidate.ProposalValues
					draft.SuggestedSeat = candidate.AssignedSeat
					draft.ExpectedSnapshot = candidate.Snapshot
					found = true
					break
				}
			}
			if !found {
				proposalDenied(w)
				return
			}
		}
		wsID = draft.WorkspaceID
		ws, _ := s.svc.Workspace(wsID)
		projects := workspaceProjectList(ws, c.Zone)
		if projects == nil {
			projects = []workspace.Project{}
		}
		if draft.ProjectID == "" && len(projects) == 1 {
			draft.ProjectID = projects[0].ID
		}
		releases := []map[string]any{}
		var eligible []string
		rels, err := s.svc.ListReleases(ctx, c.Zone)
		if err != nil {
			writeJSONError(w, 500, "cannot load releases")
			return
		}
		for _, rid := range s.svc.ActiveReleaseIDsForWorkspace(ctx, c.Zone, wsID) {
			rel, ok := rels[rid]
			if !ok || rel.WorkspaceID != wsID || rel.Zone != c.Zone {
				continue
			}
			eligible = append(eligible, rid)
			releases = append(releases, map[string]any{"release_id": rid, "workspace_id": wsID, "version": rel.Version, "title": rel.Title, "state": rel.State, "target_branch": rel.EffectiveReleaseBranch()})
		}
		// An explicit fill request may suggest a release. Neither the inbox draft
		// nor original acceptance assigns an independent finding to a release.
		if card.Defect != nil && draft.TargetReleaseID == "" && len(eligible) == 1 && draft.TargetInvalidReason == "" {
			suggested := app.ResolveCaseProposalDefaults("", false, eligible, nil)
			draft.TargetReleaseID = suggested.TargetReleaseID
			draft.AutoMergeOnVerify = suggested.AutoMergeOnVerify
		}
		if rel, ok := rels[draft.TargetReleaseID]; ok && rel.WorkspaceID == wsID && rel.Zone == c.Zone && draft.TargetBranch == "" {
			draft.TargetBranch = rel.EffectiveReleaseBranch()
			if draft.TargetBranch == "" {
				draft.TargetBranch = rel.PlannedBranch()
			}
		}
		writeNoStoreJSON(w, 200, map[string]any{
			"proposal_mode": draft.ProposalMode, "workspace_id": wsID, "project_id": draft.ProjectID,
			"active_releases": releases, "workspace_projects": projects,
			"available_seats": s.svc.ProposalSeats(ctx, c.Zone, wsID), "ambiguous_releases": len(releases) > 1,
			"target_release_id": draft.TargetReleaseID, "auto_merge_on_verify": draft.AutoMergeOnVerify,
			"target_branch": draft.TargetBranch, "suggested_seat": draft.SuggestedSeat,
			"expected_snapshot": draft.ExpectedSnapshot, "target_candidates": draft.TargetCandidates,
			"target_invalid_reason": draft.TargetInvalidReason, "target_ambiguous": draft.TargetAmbiguous,
		})
		return
	}
	proposalDenied(w)
}
