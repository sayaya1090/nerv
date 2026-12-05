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

func (s *Service) beginRollout(ctx context.Context, snap consistentDeliverySnapshot, r delivery.Release, revision string, state delivery.ReleaseState, actor ledger.Actor) (delivery.Release, error) {
	d := r.Deployment
	p, ok := s.GetProject(r.ProjectID, r.Zone)
	if !ok || p.Zone != r.Zone || p.WorkspaceID != r.WorkspaceID || p.RepoID != r.TargetRepoID || p.DefaultEnvironment != d.Environment || p.DeploymentMode != "sync" || p.GitOpsConnector != d.GitOpsConnector || p.GitOpsApp != d.GitOpsApp || d.GitOpsApp == "" || d.GitOpsConnector == "" {
		return r, errors.New("deployment target or sync configuration changed")
	}
	if !delivery.ValidCommitRevision(revision) {
		return r, errors.New("deployment requires an exact commit SHA")
	}
	conn, _ := s.selectGitOpsProvider(r, r.Zone)
	dispatch, ok := conn.(port.GitOpsDispatcher)
	writer, canWrite := conn.(interface{ AllowsPublicPush() bool })
	if !ok || !canWrite || !writer.AllowsPublicPush() {
		return r, errors.New("deployment requires a write-enabled GitOps connector")
	}
	if err := s.enforceConnectorOutboundReadPolicy(conn, r.Zone); err != nil {
		return r, err
	}
	for _, other := range snap.releases {
		if (other.State == delivery.ReleaseDeploying || other.State == delivery.ReleaseRollingBack) && other.Deployment.GitOpsConnector == d.GitOpsConnector && other.Deployment.GitOpsApp == d.GitOpsApp {
			return r, fmt.Errorf("application has an active rollout in %s", other.ReleaseID)
		}
	}
	if state == delivery.ReleaseDeploying {
		anchor, err := s.rollbackRevision(ctx, r)
		if err != nil {
			return r, err
		}
		r.Deployment.RollbackSHA = anchor
	} else {
		report, err := s.InspectAppGitOps(ctx, r, r.Zone)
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
	r.State = state
	r.Deployment.Rollout = &delivery.Rollout{ID: rand.Text(), ActorID: actor.ID, ActorKind: actor.Kind, Revision: revision, RequestedAt: time.Now().UTC()}
	// Only the caller that reserves this attempt may send it. On restart, inspect
	// the provider receipt before allowing a human to retry an ambiguous send.
	if err := s.saveRollout(ctx, snap, r); err != nil {
		return r, err
	}
	err := dispatch.DispatchGitOpsRevision(ctx, d.GitOpsApp, revision, r.Deployment.Rollout.ID)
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
		return s.deployRelease(ctx, r.ReleaseID, "", op.ID, "")
	case delivery.ReleaseRollingBack:
		return s.rollbackRelease(ctx, r.ReleaseID, r.Deployment.RollbackReason, ledger.Actor{Kind: "coordinator", ID: "release-rollout"}, op.ID)
	}
	return r, nil
}
