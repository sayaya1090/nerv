package app

import (
	"context"
	"crypto/rand"
	"encoding/json"
	"errors"
	"fmt"
	"os/exec"
	"strings"
	"time"

	"github.com/sayaya1090/nerv/internal/core/delivery"
	"github.com/sayaya1090/nerv/internal/core/ledger"
	"github.com/sayaya1090/nerv/internal/port"
)

func (s *Service) rollbackRevision(ctx context.Context, r delivery.Release) (string, error) {
	if delivery.ValidCommitRevision(r.Deployment.RollbackSHA) {
		return r.Deployment.RollbackSHA, nil
	}
	ref := r.Deployment.RollbackRef
	if delivery.ValidCommitRevision(ref) {
		return ref, nil
	}
	dir := s.ConfiguredRepoPath(r.Zone, r.TargetRepoID)
	if dir != "" {
		raw, err := exec.CommandContext(ctx, "git", "-C", dir, "rev-parse", "--verify", "--end-of-options", ref+"^{commit}").Output()
		if revision := strings.TrimSpace(string(raw)); err == nil && delivery.ValidCommitRevision(revision) {
			return revision, nil
		}
	}
	return "", fmt.Errorf("cannot resolve rollback reference %q to a commit in the release repository", ref)
}

func (s *Service) saveRollout(ctx context.Context, snap consistentDeliverySnapshot, rel delivery.Release) error {
	data, err := json.Marshal(rel)
	if err != nil {
		return err
	}
	return s.appendGlobalIfSeq(ctx, rel.Zone, snap.seqByZone[rel.Zone], ledger.Event{Type: ledger.ReleaseTestUpdated, Zone: rel.Zone, Actor: ledger.Actor{Kind: "coordinator", ID: "release-rollout"}, Data: data})
}

func (s *Service) beginRollout(ctx context.Context, snap consistentDeliverySnapshot, r delivery.Release, stageID, revision string, state delivery.ReleaseState, actor ledger.Actor, production bool) (delivery.Release, error) {
	d := r.Deployment
	stageID = strings.TrimSpace(stageID)
	projID := stageID
	if projID == "" {
		projID = r.ProjectID
	}
	p, ok := s.GetProject(projID, r.Zone)
	gitopsConn := d.GitOpsConnector
	gitopsApp := d.GitOpsApp
	if state == delivery.ReleaseRollingBack && len(r.StageRollouts) > 0 {
		target := r.StageRollouts[len(r.StageRollouts)-1]
		gitopsConn, gitopsApp = target.Connector, target.Application
		d.CandidateSHA = target.CandidateSHA
		if gitopsConn == "" || gitopsApp == "" {
			return r, errors.New("missing recorded GitOps target")
		}
	} else if stageID != "" && stageID != r.ProjectID {
		if !ok || p.Zone != r.Zone || p.WorkspaceID != r.WorkspaceID || p.RepoID != r.TargetRepoID || p.DeploymentMode != delivery.DeployModeSync || p.GitOpsConnector == "" || p.GitOpsApp == "" {
			return r, errors.New("stage deployment target or sync configuration changed")
		}
		gitopsConn = p.GitOpsConnector
		gitopsApp = p.GitOpsApp
	} else {
		if !ok || p.Zone != r.Zone || p.WorkspaceID != r.WorkspaceID || p.RepoID != r.TargetRepoID || p.DefaultEnvironment != d.Environment || p.DeploymentMode != delivery.DeployModeSync || p.GitOpsConnector != d.GitOpsConnector || p.GitOpsApp != d.GitOpsApp || d.GitOpsApp == "" || d.GitOpsConnector == "" {
			return r, errors.New("deployment target or sync configuration changed")
		}
	}
	if !delivery.ValidCommitRevision(revision) {
		return r, errors.New("deployment requires an exact commit SHA")
	}
	probe := r
	probe.Deployment.GitOpsConnector = gitopsConn
	probe.Deployment.GitOpsApp = gitopsApp
	conn, _ := s.selectGitOpsProvider(probe, r.Zone)
	dispatch, ok := conn.(port.GitOpsDispatcher)
	writer, canWrite := conn.(interface{ AllowsPublicPush() bool })
	if !ok || !canWrite || !writer.AllowsPublicPush() {
		return r, errors.New("deployment requires a write-enabled GitOps connector")
	}
	if err := s.enforceConnectorOutboundReadPolicy(conn, r.Zone); err != nil {
		return r, err
	}
	for _, other := range snap.releases {
		if other.ReleaseID == r.ReleaseID && r.State == delivery.ReleaseRollingBack {
			continue
		}
		if other.State != delivery.ReleaseDeploying && other.State != delivery.ReleaseRollingBack {
			continue
		}
		otherConn := other.Deployment.GitOpsConnector
		otherApp := other.Deployment.GitOpsApp
		if other.Deployment.Rollout != nil {
			if other.Deployment.Rollout.GitOpsConnector != "" {
				otherConn = other.Deployment.Rollout.GitOpsConnector
			}
			if other.Deployment.Rollout.GitOpsApp != "" {
				otherApp = other.Deployment.Rollout.GitOpsApp
			}
		}
		if otherConn == gitopsConn && otherApp == gitopsApp {
			return r, fmt.Errorf("application has an active rollout in %s", other.ReleaseID)
		}
	}
	if state == delivery.ReleaseDeploying {
		var anchor string
		var err error
		if len(r.TargetIDs) > 1 {
			report, readErr := s.InspectAppGitOps(ctx, probe, r.Zone)
			if readErr != nil {
				return r, readErr
			}
			if report == nil || report.Error != "" || !delivery.ValidCommitRevision(report.SyncedRevision) || report.OperationPhase == "Running" || report.OperationPhase == "Terminating" {
				return r, errors.New("cannot establish stage rollback revision")
			}
			anchor = report.SyncedRevision
		} else {
			anchor, err = s.rollbackRevision(ctx, probe)
		}
		if err != nil {
			return r, err
		}
		r.Deployment.RollbackSHA = anchor
	} else {
		report, err := s.InspectAppGitOps(ctx, probe, r.Zone)
		if err != nil {
			return r, err
		}
		if report == nil || report.Error != "" || report.OperationPhase == "Running" || report.OperationPhase == "Terminating" {
			return r, errors.New("cannot confirm the current application revision before rollback")
		}
		onCandidate := strings.EqualFold(report.SyncedRevision, d.CandidateSHA)
		retryOwnRollback := r.State == delivery.ReleaseRollbackFailed && d.Rollout != nil && report.OperationID == d.Rollout.ID && strings.EqualFold(report.SyncedRevision, revision)
		if !onCandidate && !retryOwnRollback {
			return r, errors.New("application revision changed since this release; rollback was not dispatched")
		}
	}
	if production && state == delivery.ReleaseDeploying {
		if err := s.checkProductionTag(ctx, &r); err != nil {
			return r, fmt.Errorf("%w: %w", delivery.ErrReleaseNotReady, err)
		}
	}
	r.State = state
	r.Deployment.Rollout = &delivery.Rollout{
		ID:              rand.Text(),
		StageID:         stageID,
		GitOpsConnector: gitopsConn,
		GitOpsApp:       gitopsApp,
		ActorID:         actor.ID,
		ActorKind:       actor.Kind,
		Revision:        revision,
		RequestedAt:     time.Now().UTC(),
	}
	// Only the caller that reserves this attempt may send it. On restart, inspect
	// the provider receipt before allowing a human to retry an ambiguous send.
	if err := s.saveRollout(ctx, snap, r); err != nil {
		return r, err
	}
	err := dispatch.DispatchGitOpsRevision(ctx, gitopsApp, revision, r.Deployment.Rollout.ID)
	s.notifyRuntimeChange(r.Zone)
	if err != nil {
		return r, fmt.Errorf("deployment request unconfirmed; tracking provider status: %w", err)
	}
	return r, nil
}

func (s *Service) rolloutComplete(ctx context.Context, snap consistentDeliverySnapshot, r *delivery.Release) (bool, error) {
	op := r.Deployment.Rollout
	if op == nil {
		return false, errors.New("missing rollout receipt")
	}
	probe := *r
	probe.Deployment.CandidateSHA = op.Revision
	if op.GitOpsConnector != "" {
		probe.Deployment.GitOpsConnector = op.GitOpsConnector
	}
	if op.GitOpsApp != "" {
		probe.Deployment.GitOpsApp = op.GitOpsApp
	}
	report, err := s.InspectAppGitOps(ctx, probe, r.Zone)
	if err != nil {
		return false, err
	}
	failure := ""
	if report != nil && report.Error == "" && report.OperationID == op.ID {
		switch report.OperationPhase {
		case "Failed", "Error":
			failure = "GitOps operation " + report.OperationPhase
		case "Succeeded":
			if report.SyncStatus == delivery.GitOpsSynced && strings.EqualFold(report.SyncedRevision, op.Revision) && report.HealthStatus == delivery.GitOpsHealthy {
				return true, nil
			}
			if report.HealthStatus == delivery.GitOpsDegraded {
				failure = "application health is degraded"
			}
		}
	}
	if failure == "" && time.Since(op.RequestedAt) > 30*time.Minute {
		failure = "deployment confirmation timed out; inspect the application before retrying"
	}
	if failure == "" {
		return false, nil
	}
	if r.State == delivery.ReleaseRollingBack {
		r.State = delivery.ReleaseRollbackFailed
	} else {
		r.State = delivery.ReleaseDeployFailed
	}
	op.Error = failure
	if err := s.saveRollout(ctx, snap, *r); err != nil {
		return false, err
	}
	s.notifyRuntimeChange(r.Zone)
	return false, errors.New(failure)
}

// ObserveReleaseRollout follows only an already-reserved operation, including
// after a restart. A stale scheduler snapshot cannot start a second operation.
func (s *Service) ObserveReleaseRollout(ctx context.Context, r delivery.Release) (delivery.Release, error) {
	op := r.Deployment.Rollout
	if op == nil {
		return r, nil
	}
	switch r.State {
	case delivery.ReleaseDeploying:
		updated, err := s.deployRelease(ctx, r.ReleaseID, "", op.ID, op.StageID)
		if err == nil && updated.State == delivery.ReleaseReadyForDeploy {
			err = s.StartReleaseTests(ctx, updated.ReleaseID, false)
		}
		return updated, err
	case delivery.ReleaseRollingBack:
		return s.rollbackRelease(ctx, r.ReleaseID, r.Deployment.RollbackReason, ledger.Actor{Kind: "coordinator", ID: "release-rollout"}, op.ID)
	}
	return r, nil
}
