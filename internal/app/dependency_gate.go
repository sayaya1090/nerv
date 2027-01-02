package app

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"time"

	"github.com/sayaya1090/nerv/internal/core/archetype"
	"github.com/sayaya1090/nerv/internal/core/caseflow"
	"github.com/sayaya1090/nerv/internal/core/ledger"
	"github.com/sayaya1090/nerv/internal/core/zone"
	"github.com/sayaya1090/nerv/internal/port"
)

type DependencyNode struct {
	DependencyStatus
	ID        string             `json:"id"`
	Title     string             `json:"title"`
	State     caseflow.HillState `json:"state"`
	Satisfied bool               `json:"satisfied"`
	Reason    string             `json:"reason"`
	InRelease bool               `json:"in_release"`
	PRs       []DependencyPR     `json:"prs"`
}
type DependencyPR struct {
	URL    string `json:"url"`
	Target string `json:"target_branch"`
	Number int    `json:"number"`
	Merged bool   `json:"merged"`
}

func (s *Service) dependencyNode(ctx context.Context, c *caseflow.Case) DependencyNode {
	return s.dependencyFor(ctx, c, nil)
}
func (s *Service) dependencyFor(ctx context.Context, c, source *caseflow.Case) DependencyNode {
	n := DependencyNode{ID: c.ID, Title: c.Goal, State: c.State, PRs: []DependencyPR{}}
	_, ev, err := s.LoadCaseWithEvents(ctx, c.ID)
	switch {
	case err != nil:
		n.Reason = "unavailable"
	case c.Aborted || c.Interrupted || c.State == caseflow.Closed || s.GetCaseArchive(c.ID, c.Zone, c.Zone).Archived:
		n.Reason = "stopped"
	case operatorHold(c, ev) != "" || hasUnresolvedBlockingDecision(c):
		n.Reason = "held"
	case c.State != caseflow.Verified:
		n.Reason = "incomplete"
	}
	prs := s.collectCasePullRequests(c)
	if len(prs) < len(c.PullRequests) || len(prs) == 0 && (len(c.ExternalPRRefs) > 0 || len(c.ExternalPRURLs) > 0) {
		n.Reason = "merge_unknown"
		return n
	}
	if len(prs) == 0 && source != nil {
		n.Reason = "pr_required"
		return n
	}
	if len(prs) == 0 {
		if n.Reason != "" {
			return n
		}
		seats, err := s.caseSeats(ctx, c)
		seat, ok := seats[c.AssignedSeat]
		spec, known := archetype.Lookup(seat.ArchetypeID)
		if err != nil || !ok || seat.Zone != c.Zone || !known || slices.Contains(spec.DefaultToolPresets, archetype.PresetCellWrite) || slices.Contains(seat.ToolPresets, archetype.PresetCellWrite) {
			n.Reason = "pr_required"
		} else {
			n.Satisfied = true
		}
		return n
	}
	r, err := s.caseRelease(ctx, c)
	if err != nil {
		n.Reason = "branch_unknown"
		return n
	}
	r.WorkspaceID = c.WorkspaceID
	r.Zone = c.Zone
	branch := r.EffectiveReleaseBranch()
	if branch == "" && r.ReleaseID != "" {
		branch = r.EffectiveBaseBranch()
	}
	if branch == "" {
		branch = c.TargetBranch
	}
	for _, p := range prs {
		conn, ops, ok := s.resolveGitHubOpsConnector(r, p.Connector, p.Repo)
		if !ok || !s.caseConnectorAllowed(c, conn) {
			n.Reason = "merge_unknown"
			continue
		}
		target := branch
		if target == "" {
			target = p.BaseBranch
		}
		pr := DependencyPR{Number: p.Number, Target: target}
		if origin := githubWebOrigin(conn); origin != "" {
			if conn.Provider() == "gitlab" {
				pr.URL = fmt.Sprintf("%s/%s/-/merge_requests/%d", origin, conn.Target(), p.Number)
			} else {
				pr.URL = fmt.Sprintf("%s/%s/pull/%d", origin, conn.Target(), p.Number)
			}
		}
		get := ops.GetPullRequestDetail
		if reader, ok := ops.(interface {
			GetLivePullRequestSummary(context.Context, int) (port.GitHubPRDetail, error)
		}); ok {
			get = reader.GetLivePullRequestSummary
		}
		live, e := get(ctx, p.Number)
		reason := ""
		switch {
		case e != nil || p.MergeSHA != "" && p.MergeSHA != live.MergeSHA || live.Number != p.Number || target == "" || p.HeadSHA != "" && p.HeadSHA != live.HeadSHA || p.HeadBranch != "" && p.HeadBranch != live.HeadRef:
			reason = "merge_unknown"
		case live.BaseRef != target:
			reason = "branch_mismatch"
		case !live.Merged && live.State == "closed":
			reason = "closed_unmerged"
		case !live.Merged:
			reason = "unmerged"
		default:
			tip, e := releaseTip(ctx, conn, target)
			if e != nil || releaseContains(ctx, conn, tip, live.MergeSHA) != nil {
				reason = "merge_unknown"
			} else {
				pr.Merged = true
				if source != nil && !s.defectIncluded(ctx, source, conn, live.MergeSHA) {
					reason = "fix_not_in_candidate"
				}
			}
		}
		if n.Reason == "" {
			n.Reason = reason
		}
		n.PRs = append(n.PRs, pr)
	}
	n.Satisfied = n.Reason == ""
	return n
}

var ErrDependenciesPending = errors.New("dependencies_pending")

func (s *Service) DependencyRemaining(ctx context.Context, c *caseflow.Case) int {
	remaining, _ := s.DependencySummary(ctx, c)
	return remaining
}

// DependencyListSummary reuses the same graph for all rows of a single
// list response. Execution gates always take a fresh snapshot.
func (s *Service) DependencyListSummary(ctx context.Context) func(*caseflow.Case) (int, DependencyStatus) {
	type scope struct {
		z  zone.Zone
		ws string
	}
	cache := map[scope]dependencyProjection{}
	return func(c *caseflow.Case) (int, DependencyStatus) {
		key := scope{c.Zone, c.WorkspaceID}
		p, ok := cache[key]
		if !ok {
			var err error
			p, err = s.loadDependencyProjection(ctx, c)
			if err != nil {
				return 1, DependencyStatus{Sync: "unknown", Block: "github_unknown"}
			}
			cache[key] = p
		}
		return s.countDependencyBlocks(ctx, c, p)
	}
}

func (s *Service) loadDependencyProjection(ctx context.Context, c *caseflow.Case) (dependencyProjection, error) {
	l, err := s.dependencyLog(ctx, c.Zone)
	if err != nil {
		return dependencyProjection{}, err
	}
	manual, _ := l.scope(c.WorkspaceID)
	return s.projectDependencies(ctx, l, c.Zone, c.WorkspaceID, manual), nil
}

func (s *Service) DependencySummary(ctx context.Context, c *caseflow.Case) (int, DependencyStatus) {
	p, err := s.loadDependencyProjection(ctx, c)
	if err != nil {
		return 1, DependencyStatus{Sync: "unknown", Block: "github_unknown"}
	}
	return s.countDependencyBlocks(ctx, c, p)
}

func (s *Service) countDependencyBlocks(ctx context.Context, c *caseflow.Case, projection dependencyProjection) (int, DependencyStatus) {
	d := projection.all
	status := projection.status[c.ID]
	remaining := status.pending()
	for _, card := range c.Decisions {
		if card.Defect != nil && defectParent(c, card.Defect.Target) && !slices.Contains(d[c.ID], card.Defect.Target) {
			remaining++
		}
	}
	for id := range d.walk(d[c.ID]) {
		var source *caseflow.Case
		if defectParent(c, id) {
			source = c
		}
		remaining += projection.status[id].pending()
		p := s.scopedDependency(ctx, c.Zone, c.WorkspaceID, id)
		if p == nil || p.State != caseflow.Verified || !s.dependencyFor(ctx, p, source).Satisfied {
			remaining++
		}
	}
	return remaining, status
}

func (s *Service) CheckDependencies(ctx context.Context, id string) error {
	c, err := s.LoadCase(ctx, id)
	if err != nil {
		return err
	}
	if s.DependencyRemaining(ctx, c) > 0 {
		return ErrDependenciesPending
	}
	return nil
}

// A wait is consumed only by the dispatch CAS, never by queue placement.
func dependencyWait(events []ledger.Event) int64 {
	for i := len(events) - 1; i >= 0; i-- {
		e := events[i]
		switch e.Type {
		case ledger.CaseDispatch:
			var d CaseDispatch
			if json.Unmarshal(e.Data, &d) != nil {
				return 0
			}
			switch d.Phase {
			case "dependency_wait":
				return e.Seq
			case "accepted", "queued":
				continue
			default:
				return 0
			}
		case ledger.HillMoved, ledger.CaseClosed, ledger.CaseWorkspaceAssigned:
			return 0
		}
	}
	return 0
}

func (s *Service) resumableDependency(ctx context.Context, c *caseflow.Case, events []ledger.Event) bool {
	if pendingPostMerge(events) != nil || !s.safeDefectResume(ctx, c, events) {
		return false
	}
	for _, p := range CasePeerWork(events) {
		if p.ResumePending || p.Status == "queued" || p.Status == "running" || p.Status == "delivering" || p.Status == "remote_pending" {
			return false
		}
	}
	return (c.State == caseflow.Investigating || c.State == caseflow.Coordinating) &&
		!c.Interrupted && !c.Aborted && c.ParentCase == "" && c.VerificationTarget == nil &&
		c.Repair == nil && c.BackMerge == nil && c.RemoteHandoff == nil &&
		operatorHold(c, events) == "" && !hasUnresolvedBlockingDecision(c) &&
		!s.GetCaseArchive(c.ID, c.Zone, c.Zone).Archived && authorizeWork(ctx, c.WorkspaceID, c.ID) == nil
}

func (s *Service) WaitForDependencies(ctx context.Context, c *caseflow.Case) error {
	if s.DependencyRemaining(ctx, c) == 0 {
		return nil
	}
	if err := authorizeWork(ctx, c.WorkspaceID, c.ID); err != nil {
		return err
	}
	fresh, ev, err := s.LoadCaseWithEvents(ctx, c.ID)
	if err != nil {
		return err
	}
	if dependencyWait(ev) == 0 && len(ev) > 0 && s.resumableDependency(ctx, fresh, ev) {
		d := CaseDispatch{Source: "dependencies", Phase: "dependency_wait", Request: fmt.Sprint("wait-", ev[len(ev)-1].Seq), Seat: fresh.AssignedSeat}
		if err := s.appendCaseIfSeq(ctx, c.ID, ev[len(ev)-1].Seq, dispatchEvent(fresh, d)); err != nil {
			return err
		}
	}
	return ErrDependenciesPending
}

func (s *Service) VisitDependencyResumes(ctx context.Context, visit func(*caseflow.Case, int64)) {
	// Include edited cases whose last dependency was just removed.
	ids := map[string]bool{}
	for _, z := range []zone.Zone{zone.Secure, zone.Open} {
		if s.checkZoneAllowedByTier(z) != nil {
			continue
		}
		l, err := s.dependencyLog(ctx, z)
		if err != nil {
			continue
		}
		for _, b := range l.links {
			if b.Case != "" {
				ids[b.Case] = true
			}
		}
		for _, v := range l.changes {
			ids[v.ID] = true
			for _, p := range v.Parents {
				ids[p] = true
			}
		}
	}
	for id := range ids {
		if ctx.Err() != nil {
			return
		}
		c, ev, err := s.LoadCaseWithEvents(ctx, id)
		if err != nil {
			continue
		}
		seq := dependencyWait(ev)
		if seq == 0 || !s.resumableDependency(ctx, c, ev) {
			continue
		}
		check, cancel := context.WithTimeout(ctx, 15*time.Second)
		ready := s.DependencyRemaining(check, c) == 0 && s.CaseRetryBlocker(check, c, ev) == ""
		cancel()
		if ready {
			visit(c, seq)
		}
	}
}

// DefectRecheckDispatch binds an inbox response to the durable wait consumed by ClaimDispatch.
func (s *Service) DefectRecheckDispatch(ctx context.Context, c *caseflow.Case, events []ledger.Event, id string) (int64, string) {
	seq := dependencyWait(events)
	d := defectWait(events, seq)
	if seq == 0 || d.Request != id || !s.resumableDependency(ctx, c, events) || c.AssignedSeat == "" || d.Seat != c.AssignedSeat {
		return 0, "재검증 대기 기록, 다른 차단 결정과 담당자를 확인하세요"
	}
	for _, run := range s.ListActiveRuns(c.Zone) {
		if run.CaseID == c.ID {
			return 0, "기존 실행 종료 대기 중입니다"
		}
	}
	return seq, s.CaseRetryBlocker(ctx, c, events)
}
