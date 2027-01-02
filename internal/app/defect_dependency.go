package app

import (
	"context"
	"encoding/json"
	"errors"
	"slices"

	"github.com/sayaya1090/nerv/internal/core/caseflow"
	"github.com/sayaya1090/nerv/internal/core/ledger"
	"github.com/sayaya1090/nerv/internal/port"
)

// A fix can merge into a different branch. Verify the source release's
// pinned candidate as well as the branch that will supply its worktree.
func (s *Service) defectIncluded(ctx context.Context, c *caseflow.Case, conn port.ExternalConnector, merge string) bool {
	if !s.caseConnectorAllowed(c, conn) {
		return false
	}
	r, err := s.caseRelease(ctx, c)
	if err != nil {
		return false
	}
	branch := r.EffectiveReleaseBranch()
	if r.ReleaseID != "" {
		if r.Deployment.Connector != conn.Name() {
			return false
		}
		if branch == "" {
			branch = r.EffectiveBaseBranch()
		}
	} else {
		seats, e := s.caseSeats(ctx, c)
		if e != nil {
			return false
		}
		branch, e = s.caseBranch(ctx, c, seats[c.AssignedSeat].RepoID, c.TargetBranch)
		if e != nil || branch == "" {
			return false
		}
	}
	tip, err := releaseTip(ctx, conn, branch)
	if err != nil {
		return false
	}
	candidate := tip
	if r.ReleaseID != "" {
		candidate = r.Deployment.CandidateSHA
	}
	return releaseContains(ctx, conn, tip, candidate) == nil && releaseContains(ctx, conn, candidate, merge) == nil
}

func hasExpansion(log []ledger.Event, id string) bool {
	for _, ev := range log {
		var x defectExpansion
		if ev.Type == ledger.CaseScopeExpanded && json.Unmarshal(ev.Data, &x) == nil && x.Decision == id {
			return true
		}
	}
	return false
}
func defectParent(c *caseflow.Case, id string) bool {
	for _, card := range c.Decisions {
		if card.Defect != nil && card.BlockingCase && approvedFinding(card) && card.Defect.Target == id && id != c.ID {
			return true
		}
	}
	return false
}

func (s *Service) defectAuthority(ctx context.Context, c *caseflow.Case) string {
	seats, err := s.caseSeats(ctx, c)
	if err != nil {
		return ""
	}
	seat, ok := seats[c.AssignedSeat]
	if !ok || seat.Zone != c.Zone {
		return ""
	}
	b, _ := json.Marshal([]any{c.Zone, c.WorkspaceID, c.ProjectID, c.AssignedSeat, c.AssignedSession, seat, c.ProtectedPathsAllowed(), c.TargetReleaseID, c.TargetBranch})
	return sha256Hex(b)
}

func (s *Service) defectEdge(ctx context.Context, c *caseflow.Case, target string, preview bool) error {
	l, err := s.dependencyLog(ctx, c.Zone)
	if err != nil {
		return err
	}
	manual, rev := l.scope(c.WorkspaceID)
	if !slices.Contains(manual[c.ID], target) {
		_, err = s.Dependencies(ctx, c.Zone, c.WorkspaceID, c.ID, nil, &DependencyEdit{Preview: preview, Revision: rev, Prerequisites: append(slices.Clone(manual[c.ID]), target)})
		if err != nil {
			return err
		}
	}
	return nil
}

// Save the edge before releasing the blocking decision. A partial write
// keeps the source blocked and retrying the same approval repairs it.
func (s *Service) linkDefect(ctx context.Context, c *caseflow.Case, target, id string, priority bool) (CaseDispatch, error) {
	wait := CaseDispatch{Source: "dependencies", Request: id, Phase: "dependency_wait", Seat: c.AssignedSeat, DefectSource: c.ID, Authority: s.defectAuthority(ctx, c)}
	if err := s.defectEdge(ctx, c, target, false); err != nil {
		return wait, err
	}
	fix, ev, err := s.LoadCaseWithEvents(ctx, target)
	if err != nil {
		return wait, err
	}
	for _, event := range ev {
		if event.Type != ledger.CaseDispatch {
			continue
		}
		var d CaseDispatch
		if json.Unmarshal(event.Data, &d) != nil {
			return wait, errResumeChanged
		}
		if d.Request == id && !priority {
			return wait, errors.New("retry the original priority approval")
		}
		// Never restart a fix that was already scheduled, stopped or run.
		if d.Phase != "dependency_wait" || d.DefectSource != "" {
			return wait, nil
		}
	}
	if priority && fix.State == caseflow.Investigating && !fix.Interrupted && !fix.Aborted && operatorHold(fix, ev) == "" {
		if fix.AssignedSeat == "" {
			return wait, errors.New("수정 건 담당자 배정 후 우선 등록을 다시 승인하세요")
		}
		marker := wait
		marker.Seat = fix.AssignedSeat
		marker.Authority = s.defectAuthority(ctx, fix)
		err = s.appendCaseIfSeq(ctx, target, ev[len(ev)-1].Seq, dispatchEvent(fix, marker))
	}
	return wait, err
}

func defectWait(events []ledger.Event, seq int64) CaseDispatch {
	if seq != 0 {
		for i := len(events) - 1; i >= 0; i-- {
			if events[i].Seq == seq {
				var d CaseDispatch
				json.Unmarshal(events[i].Data, &d)
				return d
			}
		}
	}
	return CaseDispatch{}
}
func (s *Service) DefectPriority(ctx context.Context, c *caseflow.Case, seq int64) bool {
	_, ev, e := s.LoadCaseWithEvents(ctx, c.ID)
	d := defectWait(ev, seq)
	return e == nil && d.DefectSource != "" && d.DefectSource != c.ID
}
func (s *Service) safeDefectResume(ctx context.Context, c *caseflow.Case, events []ledger.Event) bool {
	d := defectWait(events, dependencyWait(events))
	if d.DefectSource == "" {
		return true
	}
	if d.Authority == "" || d.Authority != s.defectAuthority(ctx, c) || s.HasPendingReleaseRemerge(c.ID) {
		return false
	}
	if d.DefectSource != c.ID {
		origin, err := s.LoadCase(ctx, d.DefectSource)
		if err != nil || origin.Zone != c.Zone || origin.WorkspaceID != c.WorkspaceID {
			return false
		}
		card := origin.Decisions[d.Request]
		if !card.Resolved || card.SelectedOption != priorityDefect || card.Defect == nil || card.Defect.Target != c.ID {
			return false
		}
	}
	r, err := s.caseRelease(ctx, c)
	if err != nil {
		return false
	}
	r.Zone, r.WorkspaceID = c.Zone, c.WorkspaceID
	prs := s.collectCasePullRequests(c)
	if len(prs) < len(c.PullRequests) {
		return false
	}
	for _, p := range prs {
		conn, ops, ok := s.resolveGitHubOpsConnector(r, p.Connector, p.Repo)
		if !ok || !s.caseConnectorAllowed(c, conn) {
			return false
		}
		live, e := ops.GetPullRequestDetail(ctx, p.Number)
		if e != nil || live.Number != p.Number || live.Merged || live.State != "open" || live.Mergeable == nil || !*live.Mergeable || live.MergeableState == "dirty" || live.HeadSHA != p.HeadSHA || live.BaseRef != p.BaseBranch {
			return false
		}
	}
	return true
}
