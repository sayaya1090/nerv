package app

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"github.com/sayaya1090/nerv/internal/core/ledger"
	"time"

	"github.com/sayaya1090/nerv/internal/core/delivery"
	"github.com/sayaya1090/nerv/internal/port"
)

// StartReleaseTests dispatches only operator-configured workflows. Environment
// targets and stress-test limits belong to the reviewed CI workflow.
func (s *Service) StartReleaseTests(ctx context.Context, id string, retry bool) error {
	s.releaseMu.Lock()
	defer s.releaseMu.Unlock()
	snap, err := s.loadConsistentDeliverySnapshot(ctx)
	if err != nil {
		return err
	}
	r, ok := snap.releases[id]
	seq := snap.seqByZone[r.Zone]
	if !ok {
		return errors.New("release not found")
	}
	if !r.State.CanDeploy() {
		return ErrReleaseFinalized
	}
	p, ok := s.GetProject(r.ProjectID, r.Zone)
	if !ok || p.Zone != r.Zone || p.WorkspaceID != r.WorkspaceID || p.RepoID != r.TargetRepoID {
		return errors.New("deployment target unavailable")
	}
	var report *delivery.ReleaseCIReport
	dispatched := map[string]bool{}
	for _, m := range r.TestSchedule {
		if m.Workflow == "" || m.Trigger != "dispatch" || dispatched[m.Workflow] {
			continue
		}
		if p.CIConnector == "" || p.CIConnector != r.Deployment.Connector {
			return errors.New("target CI connector mismatch")
		}
		if report == nil {
			report, err = s.InspectCommitCI(ctx, r, r.Deployment.CandidateSHA, r.Zone)
			if err != nil {
				return err
			}
			if report == nil || report.Error != "" || report.Connector != p.CIConnector {
				return errors.New("candidate CI unavailable for dispatch")
			}
		}
		needed := false
		previousRun := ""
		for _, check := range report.Checks {
			if check.Workflow != m.Workflow || check.CommitSHA != r.Deployment.CandidateSHA {
				continue
			}
			previousRun = check.RunID
			needed = check.Status == delivery.CIStatusMissing || retry && (check.Status == delivery.CIStatusFailed || check.Status == delivery.CIStatusCancelled)
			if retry && check.Status == delivery.CIStatusPassed {
				for _, job := range m.RequiredJobs {
					if !check.Jobs[job] {
						needed = true
					}
				}
			}
			break
		}
		if !needed {
			continue
		}
		conn, _, _ := s.selectCIConnectorForRelease(ctx, r, r.Zone)
		dispatch, ok := conn.(port.ReleaseWorkflowDispatcher)
		if !ok {
			return fmt.Errorf("connector %s does not support workflow dispatch", p.CIConnector)
		}
		branch := p.DefaultBranch
		if branch == "" {
			branch = s.ResolveDefaultBranchForRepo(p.RepoID)
		}
		last := r.TestDispatches[m.Workflow]
		if last.CandidateSHA == r.Deployment.CandidateSHA && last.PreviousRun == previousRun && (!retry || time.Since(last.RequestedAt) < time.Minute) {
			continue
		}
		if r.TestDispatches == nil {
			r.TestDispatches = map[string]delivery.TestDispatch{}
		}
		r.TestDispatches[m.Workflow] = delivery.TestDispatch{CandidateSHA: r.Deployment.CandidateSHA, PreviousRun: previousRun, RequestedAt: time.Now().UTC()}
		raw, err := json.Marshal(r)
		if err != nil {
			return err
		}
		if err = s.appendGlobalIfSeq(ctx, r.Zone, seq, ledger.Event{Type: ledger.ReleaseTestUpdated, Zone: r.Zone, Actor: ledger.Actor{Kind: "coordinator", ID: "release-tests"}, Data: raw}); err != nil {
			return err
		}
		seq++
		if err := dispatch.DispatchReleaseWorkflow(ctx, m.Workflow, branch, r.Deployment.CandidateSHA); err != nil {
			return err
		}
		dispatched[m.Workflow] = true
	}
	return nil
}
