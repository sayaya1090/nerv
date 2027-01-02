package app

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"strings"
	"time"

	"github.com/sayaya1090/nerv/internal/core/caseflow"
	"github.com/sayaya1090/nerv/internal/core/delivery"
	"github.com/sayaya1090/nerv/internal/core/ledger"
	"github.com/sayaya1090/nerv/internal/core/zone"
	"github.com/sayaya1090/nerv/internal/port"
)

type assignmentChange struct {
	c      *caseflow.Case
	seq    int64
	target string
	auto   bool
	scope  *ledger.Event
}

type releaseAssignmentStore interface {
	AppendCaseAtReleaseSeq(context.Context, string, int64, int64, ledger.Event) error
}

func (s *Service) writeAssignment(ctx context.Context, globalSeq int64, a assignmentChange) error {
	c := a.c
	if a.scope == nil && c.TargetReleaseID == a.target && c.AutoMergeOnVerify == a.auto {
		return nil
	}
	b, err := json.Marshal(caseReleaseOptionsUpdatedPayload{TargetReleaseID: a.target, AutoMergeOnVerify: a.auto})
	if err != nil {
		return err
	}
	ev := ledger.Event{Type: ledger.CaseReleaseOptionsUpdated, CaseID: c.ID, Zone: c.Zone, Actor: ledger.Actor{Kind: "manager", ID: "local"}, Data: b}
	if a.scope != nil {
		ev = *a.scope
	}
	if store, ok := s.store.(releaseAssignmentStore); ok {
		return store.AppendCaseAtReleaseSeq(ctx, c.ID, a.seq, globalSeq, ev)
	}
	return s.appendCaseIfSeq(ctx, c.ID, a.seq, ev)
}

func (s *Service) assignmentScope(c *caseflow.Case, r delivery.Release) error {
	if c.Zone != r.Zone || c.WorkspaceID != r.WorkspaceID || c.VerificationTarget != nil || c.RemoteHandoff != nil || c.BackMerge != nil {
		return fmt.Errorf("case %s outside release scope", c.ID)
	}
	// A multi-repository case can have unrelated PRs. The merge guard
	// still checks every selected PR against the release repository.
	if r.TargetRepoID != "" && len(c.PullRequests) > 0 {
		allowed := s.releaseAllowedPRRepos(r)
		if !slices.ContainsFunc(c.PullRequests, func(pr caseflow.CasePullRequest) bool {
			if len(allowed) > 0 {
				return allowed[strings.ToLower(pr.Repo)]
			}
			return port.RepoMatchesTarget(r.TargetRepoID, pr.Repo)
		}) {
			return fmt.Errorf("case %s release repository mismatch", c.ID)
		}
	}
	return r.CheckBranchBinding(r.TargetRepoID)
}

func (s *Service) assignmentOwner(c *caseflow.Case, rels map[string]delivery.Release, replacing string) (delivery.Release, error) {
	var owner delivery.Release
	for _, r := range rels {
		if r.ReleaseID == replacing || !r.State.CanDeploy() || !slices.Contains(r.IncludedCases, c.ID) {
			continue
		}
		if err := s.assignmentScope(c, r); err != nil {
			return owner, err
		}
		if owner.ReleaseID != "" {
			return owner, assignmentConflict(c.ID, owner.ReleaseID, r.ReleaseID)
		}
		owner = r
	}
	return owner, nil
}

func assignmentConflict(id, a, b string) error {
	return fmt.Errorf("case %s has conflicting release assignments: %s, %s", id, a, b)
}

// A missing membership alone is not proof of a transfer. Only a recorded
// removal after the last explicit case setting permits replacing that target.
type membershipKey struct{ release, id string }
type membershipHistory struct {
	removed map[membershipKey]time.Time
	added   map[membershipKey]time.Time
}

func (s *Service) membershipHistory(ctx context.Context, z zone.Zone, seq int64) (membershipHistory, error) {
	h := membershipHistory{map[membershipKey]time.Time{}, map[membershipKey]time.Time{}}
	evs, err := s.store.ReadGlobal(ctx, z, z, 0)
	if err != nil {
		return h, err
	}
	if len(evs) > 0 && evs[len(evs)-1].Seq != seq {
		return h, port.ErrLedgerSeqConflict
	}
	prev := map[string][]string{}
	for _, ev := range evs {
		switch ev.Type {
		case ledger.ReleasePlanned, ledger.ReleaseTestUpdated, ledger.ReleaseDeployed, ledger.ReleaseRolledBack:
			var r delivery.Release
			if err := json.Unmarshal(ev.Data, &r); err != nil {
				return h, err
			}
			for _, id := range prev[r.ReleaseID] {
				if !slices.Contains(r.IncludedCases, id) {
					h.removed[membershipKey{r.ReleaseID, id}] = ev.TS
				}
			}
			for _, id := range r.IncludedCases {
				if !slices.Contains(prev[r.ReleaseID], id) {
					h.added[membershipKey{r.ReleaseID, id}] = ev.TS
				}
			}
			prev[r.ReleaseID] = r.IncludedCases
		}
	}
	return h, nil
}

func assignmentEvent(ev ledger.Event) (string, bool) {
	switch ev.Type {
	case ledger.CaseScopeExpanded:
		var x defectExpansion
		if json.Unmarshal(ev.Data, &x) == nil && x.ProposalAudit != nil && x.Original.TargetReleaseID != x.Final.TargetReleaseID {
			return x.Final.TargetReleaseID, true
		}
	case ledger.CaseOpened, ledger.CaseReleaseOptionsUpdated:
		var p caseReleaseOptionsUpdatedPayload
		if json.Unmarshal(ev.Data, &p) == nil {
			return strings.TrimSpace(p.TargetReleaseID), true
		}
	case ledger.DecisionResolved:
		var d decisionResolvedPayload
		if json.Unmarshal(ev.Data, &d) == nil {
			if o := d.ProposalOverride; d.Action == "admit_case" && o != nil && (o.TargetReleaseIDSet || o.TargetReleaseID != "") {
				return strings.TrimSpace(o.TargetReleaseID), true
			}
		}
	}
	return "", false
}

func lastAssignment(evs []ledger.Event) time.Time {
	for i := len(evs) - 1; i >= 0; i-- {
		if _, ok := assignmentEvent(evs[i]); ok {
			return evs[i].TS
		}
	}
	return time.Time{}
}

// A release change invalidates prior auto-merge evidence, even if the old PR
// has since been retargeted. Require both fresh verification and a matching link.
func (s *Service) checkTransferredPR(ctx context.Context, release string, pr delivery.ReleasePRStatus) error {
	c, evs, err := s.LoadCaseWithEvents(ctx, pr.CaseID)
	if err != nil {
		return err
	}
	if c.TargetReleaseID != "" && c.TargetReleaseID != release {
		return assignmentConflict(c.ID, c.TargetReleaseID, release)
	}
	var prior, candidate string
	var moved, verified, linked bool
	for _, ev := range evs {
		if id, ok := assignmentEvent(ev); ok && id != "" {
			if prior != "" && prior != id {
				moved, verified, linked = true, false, false
			}
			prior = id
		}
		switch ev.Type {
		case ledger.HillMoved:
			var step hillMovedPayload
			if linked && json.Unmarshal(ev.Data, &step) == nil {
				verified = step.To == caseflow.Verified || verified && step.To == caseflow.Closed
			}
		case ledger.CasePRLinked:
			var link postMergeLink
			if json.Unmarshal(ev.Data, &link) == nil && link.Number == pr.Number && strings.EqualFold(link.Repo, pr.Repo) {
				moved = moved || link.Resynced
				// A new head or a resync cannot inherit an earlier verification.
				verified = false
				candidate = link.CandidateSHA
				linked = moved && link.Connector == pr.Connector && link.HeadBranch != "" && link.HeadBranch == pr.HeadBranch && link.BaseBranch == pr.BaseBranch && link.HeadSHA != "" && link.HeadSHA == pr.HeadSHA
			}
		}
	}
	if !moved {
		return nil
	}
	if c.Aborted || c.TargetReleaseID != release || !(verified && linked) || !isHexCommitSHA(candidate) {
		return fmt.Errorf("case %s moved to %s: PR #%d requires fresh verification and matching head", c.ID, release, pr.Number)
	}
	snap, err := s.loadReleaseGlobalSnapshot(ctx)
	if err != nil {
		return err
	}
	r, err := s.assignmentOwner(c, snap.releases, "")
	if err != nil {
		return err
	}
	if r.ReleaseID != release || r.EffectiveReleaseBranch() != pr.BaseBranch || r.Deployment.CandidateSHA != candidate {
		return errors.New("transferred PR requires current candidate verification")
	}
	conn, _, ok := s.resolveGitHubOpsConnector(r, pr.Connector, pr.Repo)
	if !ok || !s.caseConnectorAllowed(c, conn) {
		return delivery.ErrPROutOfScope
	}
	link := caseflow.CasePullRequest{Repo: pr.Repo, Number: pr.Number, HeadBranch: pr.HeadBranch, BaseBranch: pr.BaseBranch, HeadSHA: pr.HeadSHA}
	if err := confirmPRRefs(ctx, conn, link, candidate); err != nil {
		return err
	}
	// A verification or assignment can be superseded during the live reads.
	_, latest, err := s.LoadCaseWithEvents(ctx, c.ID)
	if err != nil {
		return err
	}
	if len(latest) != len(evs) {
		return port.ErrLedgerSeqConflict
	}
	current, err := s.loadReleaseGlobalSnapshot(ctx)
	if err != nil {
		return err
	}
	if current.seqByZone[c.Zone] != snap.seqByZone[c.Zone] {
		return port.ErrLedgerSeqConflict
	}
	return nil
}

func (h membershipHistory) canReplace(c *caseflow.Case, evs []ledger.Event, old, next delivery.Release) bool {
	last := lastAssignment(evs)
	return old.ReleaseID != "" && old.Zone == c.Zone && old.WorkspaceID == next.WorkspaceID && old.TargetRepoID == next.TargetRepoID && !slices.Contains(old.IncludedCases, c.ID) && !last.IsZero() && h.removed[membershipKey{old.ReleaseID, c.ID}].After(last)
}

// Clearing the target during exclusion must not erase its repository scope.
func previousAssignmentInScope(evs []ledger.Event, rels map[string]delivery.Release, next delivery.Release) bool {
	for i := len(evs) - 1; i >= 0; i-- {
		if id, ok := assignmentEvent(evs[i]); ok && id != "" {
			old, found := rels[id]
			return found && old.Zone == next.Zone && old.WorkspaceID == next.WorkspaceID && old.TargetRepoID == next.TargetRepoID
		}
	}
	return true
}

// Prepare before committing the global plan. Case appends use the observed
// sequence, never a refreshed sequence that could overwrite a manager edit.
func (s *Service) prepareAssignments(ctx context.Context, snap consistentDeliverySnapshot, r delivery.Release) ([]assignmentChange, error) {
	if !r.State.CanDeploy() {
		return nil, nil
	}
	before := snap.releases[r.ReleaseID]
	ids := append(slices.Clone(before.IncludedCases), r.IncludedCases...)
	slices.Sort(ids)
	var changes []assignmentChange
	var history membershipHistory
	for _, id := range slices.Compact(ids) {
		if id == "" || id != strings.TrimSpace(id) {
			return nil, errors.New("invalid included case ID")
		}
		c, evs, err := s.LoadCaseWithEvents(ctx, id)
		if err != nil {
			// Unscoped automation can include external case identifiers.
			if r.WorkspaceID == "" {
				raw, readErr := s.store.ReadCase(ctx, id, 0)
				if readErr == nil && len(raw) == 0 {
					continue
				}
			}
			return nil, err
		}
		included := slices.Contains(r.IncludedCases, id)
		if !included && c.TargetReleaseID != r.ReleaseID {
			continue
		}
		if err := s.assignmentScope(c, r); err != nil {
			return nil, err
		}
		other, err := s.assignmentOwner(c, snap.releases, r.ReleaseID)
		if err != nil {
			return nil, err
		}
		target := r.ReleaseID
		switch {
		case !included:
			if other.ReleaseID != "" && (r.WorkspaceID != other.WorkspaceID || r.TargetRepoID != other.TargetRepoID) {
				return nil, errors.New("release transfer scope mismatch")
			}
			target = other.ReleaseID
		case other.ReleaseID != "":
			return nil, assignmentConflict(id, other.ReleaseID, r.ReleaseID)
		case c.TargetReleaseID == target:
			continue
		case c.TargetReleaseID == "" && !previousAssignmentInScope(evs, snap.releases, r):
			return nil, errors.New("release transfer scope mismatch")
		case c.TargetReleaseID != "" || slices.Contains(before.IncludedCases, id):
			if history.removed == nil {
				history, err = s.membershipHistory(ctx, r.Zone, snap.seqByZone[r.Zone])
				if err != nil {
					return nil, err
				}
			}
			if c.TargetReleaseID == "" {
				if !history.added[membershipKey{r.ReleaseID, id}].After(lastAssignment(evs)) {
					return nil, errors.New("case edited after release inclusion")
				}
			} else if !history.canReplace(c, evs, snap.releases[c.TargetReleaseID], r) {
				return nil, assignmentConflict(id, c.TargetReleaseID, target)
			}
		}
		changes = append(changes, assignmentChange{c, evs[len(evs)-1].Seq, target, c.AutoMergeOnVerify, nil})
	}
	return changes, nil
}

func (s *Service) commitAssignments(ctx context.Context, z zone.Zone, seq int64, changes []assignmentChange) error {
	if len(changes) == 0 {
		return nil
	}
	check := func() error {
		tail, err := s.store.ReadGlobal(ctx, z, z, seq)
		if err != nil {
			return err
		}
		if len(tail) > 0 {
			return port.ErrLedgerSeqConflict
		}
		return nil
	}
	if err := check(); err != nil {
		return err
	}
	for _, a := range changes {
		if err := s.writeAssignment(ctx, seq, a); err != nil {
			return fmt.Errorf("release assignment %s: %w; preview with nerv release assignments", a.c.ID, err)
		}
	}
	return check()
}

func (s *Service) editCaseAssignment(ctx context.Context, id, target string, auto bool) (*caseflow.Case, error) {
	return s.editAssignmentWithScope(ctx, id, target, auto, 0, nil)
}

func (s *Service) editAssignmentWithScope(ctx context.Context, id, target string, auto bool, expected int64, scope *ledger.Event) (*caseflow.Case, error) {
	s.releaseMu.Lock()
	defer s.releaseMu.Unlock()
	c, evs, err := s.LoadCaseWithEvents(ctx, id)
	if err != nil {
		return nil, err
	}
	snap, err := s.loadReleaseGlobalSnapshot(ctx)
	if err != nil {
		return nil, err
	}
	owner, err := s.assignmentOwner(c, snap.releases, "")
	if err != nil {
		return nil, err
	}
	if scope != nil && evs[len(evs)-1].Seq != expected {
		return nil, port.ErrLedgerSeqConflict
	}
	change := assignmentChange{c, evs[len(evs)-1].Seq, target, auto, scope}
	patch := ReleasePlanPatch{assignment: &change, assignmentSeq: snap.seqByZone[c.Zone]}
	if target != "" {
		if err := s.validateTargetReleaseForCase(ctx, target, c.WorkspaceID); err != nil {
			return nil, err
		}
		r := snap.releases[target]
		if err := s.assignmentScope(c, r); err != nil {
			return nil, err
		}
		if owner.ReleaseID != "" && owner.ReleaseID != target {
			return nil, assignmentConflict(id, owner.ReleaseID, target)
		}
		if c.TargetReleaseID == "" && !previousAssignmentInScope(evs, snap.releases, r) {
			return nil, errors.New("release transfer scope mismatch")
		}
		if c.TargetReleaseID != "" && c.TargetReleaseID != target {
			h, err := s.membershipHistory(ctx, c.Zone, patch.assignmentSeq)
			if err != nil {
				return nil, err
			}
			if !h.canReplace(c, evs, snap.releases[c.TargetReleaseID], r) {
				return nil, assignmentConflict(id, c.TargetReleaseID, target)
			}
		}
		patch.addCaseID = id
	} else if owner.ReleaseID != "" {
		if c.TargetReleaseID != "" && c.TargetReleaseID != owner.ReleaseID {
			return nil, assignmentConflict(id, c.TargetReleaseID, owner.ReleaseID)
		}
		patch.HasCases = true
		patch.IncludedCases = slices.DeleteFunc(slices.Clone(owner.IncludedCases), func(v string) bool { return v == id })
	}
	if owner.ReleaseID != target {
		rid := target
		if rid == "" {
			rid = owner.ReleaseID
		}
		if _, err := s.updateReleasePlanLocked(ctx, rid, patch); err != nil {
			return nil, err
		}
	} else if err := s.commitAssignments(ctx, c.Zone, patch.assignmentSeq, []assignmentChange{change}); err != nil {
		return nil, err
	}
	return s.LoadCase(ctx, id)
}
