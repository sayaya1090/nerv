package app

import (
	"context"
	"encoding/json"
	"github.com/sayaya1090/nerv/internal/core/archetype"
	"github.com/sayaya1090/nerv/internal/core/caseflow"
	"github.com/sayaya1090/nerv/internal/core/ledger"
	"github.com/sayaya1090/nerv/internal/port"
	"time"
)

type stepReceipt struct {
	Key, Run, Digest string
	Passed           bool
}

func (r stepReceipt) digest() string {
	r.Digest = ""
	data, _ := json.Marshal(r)
	return sha256Hex(data)
}
func reusableStep(events []ledger.Event, key string, now time.Time) string {
	for i := len(events) - 1; i >= 0; i-- {
		e := events[i]
		switch e.Type {
		case ledger.CaseAssigned, ledger.CaseWorkspaceAssigned, ledger.DecisionResolved, ledger.DecisionRequested, ledger.CaseScopeExpanded:
			return ""
		case ledger.CaseRetryUpdated:
			if e.Actor.Kind != "coordinator" || e.Actor.ID != "step_check" {
				continue
			}
			var r stepReceipt
			if json.Unmarshal(e.Data, &r) != nil || r.Digest != r.digest() {
				return ""
			}
			if r.Key != key {
				continue
			}
			if !r.Passed || r.Run == "" || now.Before(e.TS) || now.Sub(e.TS) >= time.Hour {
				return ""
			}
			return r.Run
		}
	}
	return ""
}

func (s *Service) stepCheckKey(ctx context.Context, c *caseflow.Case, seat archetype.Seat, source, cell port.Cell, step, condition string) string {
	provider, ok := s.runners.(interface{ CheckIdentity(string) string })
	if !ok || !cell.RepoBacked || !isHexCommitSHA(cell.HeadSHA) || !isHexCommitSHA(source.BaseSHA) || c.ID == "" || seat.SeatID == "" || c.AssignedSession == "" || c.VerificationTarget != nil {
		return ""
	}
	identity := provider.CheckIdentity(stepRunner(condition))
	if identity == "" {
		return ""
	}
	tree, err := s.cells.TreeHash(ctx, cell.Path)
	if err != nil || tree == "" {
		return ""
	}
	rel, err := s.caseRelease(ctx, c)
	if err != nil {
		return ""
	}
	plan := assessmentCriteria(s.ListCaseSteps(c.ID, c.Zone, c.Zone))
	data, err := json.Marshal([]any{"step-v1", identity, condition, step, c.ID, c.Zone, c.WorkspaceID, c.ProjectID, c.Goal, c.Details, c.AssignedSeat, c.AssignedSession, c.ParentCase, c.TargetBranch, c.TargetReleaseID, rel.ReleaseID, rel.Policy, rel.Deployment.CandidateSHA, rel.Deployment.Candidates, source.BaseSHA, cell.HeadSHA, cell.RepoID, tree, seat.SeatID, seat.EndpointProfile, seat.ArchetypeID, approvalScope(c), c.ProtectedPathsAllowed(), plan})
	if err != nil {
		return ""
	}
	return sha256Hex(data)
}

func (s *Service) lockProof(ctx context.Context, key string) (func(), error) {
	for {
		done := make(chan struct{})
		active, loaded := s.completionLocks.LoadOrStore(key, done)
		if !loaded {
			return func() { s.completionLocks.Delete(key); close(done) }, nil
		}
		select {
		case <-ctx.Done():
			return nil, ctx.Err()
		case <-active.(chan struct{}):
		}
	}
}
func (s *Service) saveStepReceipt(ctx context.Context, c *caseflow.Case, seq int64, r stepReceipt) error {
	r.Digest = r.digest()
	data, _ := json.Marshal(r)
	return s.appendCaseIfSeq(ctx, c.ID, seq, ledger.Event{Type: ledger.CaseRetryUpdated, CaseID: c.ID, Zone: c.Zone, Actor: ledger.Actor{Kind: "coordinator", ID: "step_check"}, Data: data})
}
