package delivery

import (
	"slices"
	"strings"
	"time"
)

// RollbackBaseline describes one deployment before resolving its version in Git.
type RollbackBaseline struct {
	ReleaseID    string `json:"release_id"`
	ReceiptID    string `json:"receipt_id,omitempty"`
	StageID      string `json:"stage_id,omitempty"`
	Version      string `json:"version"`
	CandidateSHA string `json:"candidate_sha"`
	DeployedAt   string `json:"deployed_at"`
}

func (r Release) currentRollbackStages() bool {
	// Replanning retains receipts. Require current candidate bindings on every
	// deployed stage, and positive evidence that only post-release work remains.
	binding := r.Deployment.CandidateBindingHash()
	pendingPost := false
	for _, stage := range r.TargetIDs {
		if r.StageStates[stage] == ReleaseReleased {
			if r.StageDeployedSHA[stage] != binding || r.StageBlockedByUpstream(stage) {
				return false
			}
			continue
		}
		post := false
		for _, m := range r.TestSchedule {
			if m.StageID != stage || m.Environment == "" {
				continue
			}
			if m.Environment != string(EnvPostRelease) {
				return false
			}
			post = true
		}
		if !post {
			return false
		}
		pendingPost = true
	}
	return pendingPost || r.State == ReleaseReleased || r.State == ReleaseBackMerging
}

// A staging representative follows production in its release. A production
// project only follows its own stage, even under another representative.
func (p Project) rollbackEvidence(r Release) (RollbackBaseline, bool) {
	var none RollbackBaseline
	if r.State != ReleaseBackMerging && r.State != ReleaseReleased && r.State != ReleaseTesting && r.State != ReleaseReadyForDeploy {
		return none, false
	}
	if !ValidCommitRevision(r.Deployment.CandidateSHA) || (r.PostDeploy != nil && (r.PostDeploy.Status == PostDeployDrifted || r.PostDeploy.Status == PostDeployDegraded)) {
		return none, false
	}
	if p.DefaultEnvironment == EnvPostRelease || (len(r.TargetIDs) > 0 && !slices.Contains(r.TargetIDs, r.ProjectID)) {
		return none, false
	}
	representative := r.ProjectID == p.ProjectID
	if !representative {
		if p.DefaultEnvironment != EnvProduction && p.DefaultEnvironment != "" {
			return none, false
		}
		if !slices.Contains(r.TargetIDs, p.ProjectID) {
			return none, false
		}
	}
	basis := RollbackBaseline{ReleaseID: r.ReleaseID, Version: r.Version, CandidateSHA: r.Deployment.CandidateSHA}
	// Pre-receipt releases can only establish their own single-target history.
	single := len(r.TargetIDs) == 0 || len(r.TargetIDs) == 1 && r.TargetIDs[0] == r.ProjectID
	if len(r.DeploymentReceipts) == 0 {
		if !representative || !single || r.State != ReleaseReleased || (r.Deployment.Environment != "" && r.Deployment.Environment != p.DefaultEnvironment) {
			return none, false
		}
		// Legacy data may lack stage metadata, but explicit conflicts still veto it.
		if state, exists := r.StageStates[r.ProjectID]; exists && state != ReleaseReleased {
			return none, false
		}
		if binding, exists := r.StageDeployedSHA[r.ProjectID]; exists && binding != r.Deployment.CandidateBindingHash() {
			return none, false
		}
		basis.DeployedAt = r.Deployment.DeployedAt
		return basis, true
	}
	if !r.currentRollbackStages() {
		return none, false
	}
	rc, ok := p.latestTargetReceipt(r, single)
	if !ok || rc.Version != r.Version || rc.CandidateSHA != r.Deployment.CandidateSHA {
		return none, false
	}
	if approval := strings.TrimSpace(r.Deployment.DeployDecisionID); rc.Environment == EnvProduction && approval != "" && approval != rc.DeployDecisionID {
		return none, false
	}
	if r.StageStates[rc.StageID] != ReleaseReleased || r.StageDeployedSHA[rc.StageID] != r.Deployment.CandidateBindingHash() {
		return none, false
	}
	basis.StageID, basis.ReceiptID, basis.DeployedAt = rc.StageID, rc.ReceiptID, rc.DeployedAt
	return basis, true
}

// Receipts are append-only. Never search behind a conflicting newer receipt
// for the same target, even when it predates a replan.
func (p Project) latestTargetReceipt(r Release, single bool) (DeploymentReceipt, bool) {
	direct := p.DefaultEnvironment == EnvProduction || r.ProjectID != p.ProjectID
	seen := make(map[string]bool)
	for i := len(r.DeploymentReceipts) - 1; i >= 0; i-- {
		rc := r.DeploymentReceipts[i]
		if single && rc.StageID == "" {
			rc.StageID = r.ProjectID
		}
		if direct && rc.StageID != p.ProjectID {
			continue
		}
		if !direct && !single {
			if rc.Environment != EnvProduction {
				seen[rc.StageID] = true
				continue
			}
			if seen[rc.StageID] {
				return rc, false
			}
		}
		if single && rc.StageID != r.ProjectID || !single && !slices.Contains(r.TargetIDs, rc.StageID) {
			return rc, false
		}
		if single && p.DefaultEnvironment == EnvStaging {
			return rc, rc.Environment == EnvStaging
		}
		return rc, rc.Environment == EnvProduction && strings.TrimSpace(rc.DeployDecisionID) != ""
	}
	return DeploymentReceipt{}, false
}

// LastDeployment orders by actual deployment time, not post-release completion.
func (p Project) LastDeployment(releases map[string]Release) RollbackBaseline {
	var latest time.Time
	var chosen RollbackBaseline
	for _, r := range releases {
		if r.Zone != p.Zone || r.WorkspaceID != p.WorkspaceID || r.TargetRepoID != p.RepoID {
			continue
		}
		basis, ok := p.rollbackEvidence(r)
		if !ok {
			continue
		}
		at, err := time.Parse(time.RFC3339Nano, basis.DeployedAt)
		if err == nil && (at.After(latest) || at.Equal(latest) && r.ReleaseID > chosen.ReleaseID) {
			latest, chosen = at, basis
		}
	}
	return chosen
}

// LastDeployedTag selects the most recently deployed release in this target.
func (p Project) LastDeployedTag(releases map[string]Release) string {
	if p.RollbackRefPolicy != "last_deployed_tag" {
		return ""
	}
	chosen := p.LastDeployment(releases)
	if p.DeploymentMode == DeployModeSync && ValidCommitRevision(chosen.CandidateSHA) {
		return chosen.CandidateSHA
	}
	return chosen.Version
}

// LastDeployedCommit uses the same release as the tag when Git lacks the tag.
func (p Project) LastDeployedCommit(releases map[string]Release) string {
	return p.LastDeployment(releases).CandidateSHA
}
