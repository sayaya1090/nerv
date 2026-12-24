package delivery

import (
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"sort"
	"strings"
	"time"
)

// DeployEnvironment strictly enumerates deployment targets so typos like "prod" never bypass production gates!
type DeployEnvironment string

const (
	EnvStaging     DeployEnvironment = "staging"
	EnvProduction  DeployEnvironment = "production"
	EnvPostRelease DeployEnvironment = "post_release"
)

func (e DeployEnvironment) Valid() bool {
	return e == EnvStaging || e == EnvProduction || e == EnvPostRelease
}

// DeployStrategy enumerates supported rollout patterns.
type DeployStrategy string

const (
	StrategyRolling   DeployStrategy = "rolling"
	StrategyCanary    DeployStrategy = "canary"
	StrategyBlueGreen DeployStrategy = "blue_green"
)

// DeploymentPlan defines the target window, rollout strategy, and rollback anchor of a Release.
// Production approval is derived strictly from the resolved DeployDecisionID in the Case/Global ledger,
// never from an unverified boolean field in user input.
type StageRollout struct {
	StageID      string `json:"stage_id"`
	Connector    string `json:"connector"`
	Application  string `json:"application"`
	CandidateSHA string `json:"candidate_sha"`
	RollbackSHA  string `json:"rollback_sha"`
}

type Rollout struct {
	ActorKind       string    `json:"actor_kind,omitempty"`
	ActorID         string    `json:"actor_id,omitempty"`
	ID              string    `json:"id"`
	StageID         string    `json:"stage_id,omitempty"`
	GitOpsConnector string    `json:"gitops_connector,omitempty"`
	GitOpsApp       string    `json:"gitops_app,omitempty"`
	Revision        string    `json:"revision"`
	RequestedAt     time.Time `json:"requested_at"`
	Error           string    `json:"error,omitempty"`
}

// ReleaseCandidateTarget pins a concrete repository commit and optional build artifact
// included in a multi-repo or multi-target release candidate snapshot.
type ReleaseCandidateTarget struct {
	TargetID       string `json:"target_id,omitempty"`
	Repo           string `json:"repo"`
	CommitSHA      string `json:"commit_sha"`
	ArtifactID     string `json:"artifact_id,omitempty"`
	ArtifactURI    string `json:"artifact_uri,omitempty"`
	ArtifactDigest string `json:"artifact_digest,omitempty"`
}

// NormalizeReleaseCandidates trims fields and drops blank entries.
func NormalizeReleaseCandidates(in []ReleaseCandidateTarget) []ReleaseCandidateTarget {
	if len(in) == 0 {
		return nil
	}
	out := make([]ReleaseCandidateTarget, 0, len(in))
	for _, c := range in {
		item := ReleaseCandidateTarget{
			TargetID:       strings.TrimSpace(c.TargetID),
			Repo:           strings.TrimSpace(c.Repo),
			CommitSHA:      strings.TrimSpace(c.CommitSHA),
			ArtifactID:     strings.TrimSpace(c.ArtifactID),
			ArtifactURI:    strings.TrimSpace(c.ArtifactURI),
			ArtifactDigest: strings.TrimSpace(c.ArtifactDigest),
		}
		if item.Repo == "" && item.CommitSHA == "" {
			continue
		}
		out = append(out, item)
	}
	if len(out) == 0 {
		return nil
	}
	return out
}

type DeploymentPlan struct {
	Mode              string                   `json:"mode,omitempty"`
	Rollout           *Rollout                 `json:"rollout,omitempty"`
	Environment       DeployEnvironment        `json:"environment"`
	Strategy          DeployStrategy           `json:"strategy"`
	PlannedWindow     string                   `json:"planned_window"`
	CandidateSHA      string                   `json:"candidate_sha,omitempty"`
	Candidates        []ReleaseCandidateTarget `json:"candidates,omitempty"`
	ArtifactID        string                   `json:"artifact_id,omitempty"`
	ArtifactURI       string                   `json:"artifact_uri,omitempty"`
	ArtifactDigest    string                   `json:"artifact_digest,omitempty"`
	Connector         string                   `json:"connector,omitempty"`
	RequiredWorkflows []string                 `json:"required_workflows,omitempty"`
	GitOpsConnector   string                   `json:"gitops_connector,omitempty"`
	GitOpsApp         string                   `json:"gitops_app,omitempty"`
	CanaryConnector   string                   `json:"canary_connector,omitempty"`
	CanaryWindow      string                   `json:"canary_window,omitempty"`
	DeployedAt        string                   `json:"deployed_at,omitempty"`
	RollbackSHA       string                   `json:"rollback_sha,omitempty"`
	RollbackRef       string                   `json:"rollback_ref"`
	RollbackReason    string                   `json:"rollback_reason,omitempty"`
	RolledBackAt      string                   `json:"rolled_back_at,omitempty"`
	DeployCaseID      string                   `json:"deploy_case_id,omitempty"`
	DeployDecisionID  string                   `json:"deploy_decision_id,omitempty"`
}

// DeploymentReceipt is an immutable audit record persisted on ReleaseDeployed capturing
// exactly what candidate and artifact were deployed to which stage/environment, under which
// approval decision, by whom, and when.
type DeploymentReceipt struct {
	ReceiptID          string            `json:"receipt_id"`
	StageID            string            `json:"stage_id,omitempty"`
	Environment        DeployEnvironment `json:"environment"`
	Version            string            `json:"version"`
	CandidateSHA       string            `json:"candidate_sha,omitempty"`
	ArtifactID         string            `json:"artifact_id,omitempty"`
	ArtifactURI        string            `json:"artifact_uri,omitempty"`
	ArtifactDigest     string            `json:"artifact_digest,omitempty"`
	DeployDecisionID   string            `json:"deploy_decision_id,omitempty"`
	DeployCaseID       string            `json:"deploy_case_id,omitempty"`
	VerifiedMilestones []string          `json:"verified_milestones,omitempty"`
	GitOpsConnector    string            `json:"gitops_connector,omitempty"`
	GitOpsApp          string            `json:"gitops_app,omitempty"`
	RolloutID          string            `json:"rollout_id,omitempty"`
	ActorKind          string            `json:"actor_kind,omitempty"`
	ActorID            string            `json:"actor_id,omitempty"`
	DeployedAt         string            `json:"deployed_at"`
}

// CandidateForRepo resolves the pinned candidate snapshot entry for a repository and/or stage.
func (d DeploymentPlan) CandidateForRepo(repo, stageID string) (ReleaseCandidateTarget, bool) {
	wantRepo := strings.TrimSpace(repo)
	wantStage := strings.TrimSpace(stageID)
	if len(d.Candidates) > 0 {
		if wantRepo != "" && wantStage != "" {
			for _, c := range d.Candidates {
				if strings.EqualFold(strings.TrimSpace(c.Repo), wantRepo) && strings.TrimSpace(c.TargetID) == wantStage {
					return c, true
				}
			}
		}
		if wantRepo != "" {
			for _, c := range d.Candidates {
				if strings.EqualFold(strings.TrimSpace(c.Repo), wantRepo) {
					return c, true
				}
			}
			return ReleaseCandidateTarget{}, false
		}
		if wantStage != "" {
			for _, c := range d.Candidates {
				if strings.TrimSpace(c.TargetID) == wantStage {
					return c, true
				}
			}
		}
		if len(d.Candidates) == 1 {
			return d.Candidates[0], true
		}
		return ReleaseCandidateTarget{}, false
	}
	if sha := strings.TrimSpace(d.CandidateSHA); sha != "" {
		return ReleaseCandidateTarget{CommitSHA: sha}, true
	}
	return ReleaseCandidateTarget{}, false
}

// CandidateBindingHash returns a deterministic fingerprint representing the exact
// release candidate snapshot (all target repos, commit SHAs, and artifact identifiers).
// For legacy single-repo releases without artifact metadata, it returns CandidateSHA directly.
func (d DeploymentPlan) CandidateBindingHash() string {
	candidates := NormalizeReleaseCandidates(d.Candidates)
	if len(candidates) == 0 {
		return strings.TrimSpace(d.CandidateSHA)
	}
	if len(candidates) == 1 &&
		candidates[0].ArtifactID == "" &&
		candidates[0].ArtifactURI == "" &&
		candidates[0].ArtifactDigest == "" &&
		strings.TrimSpace(d.CandidateSHA) != "" &&
		strings.EqualFold(candidates[0].CommitSHA, strings.TrimSpace(d.CandidateSHA)) {
		return strings.TrimSpace(d.CandidateSHA)
	}
	sort.Slice(candidates, func(i, j int) bool {
		ri, rj := strings.ToLower(candidates[i].Repo), strings.ToLower(candidates[j].Repo)
		if ri != rj {
			return ri < rj
		}
		ti, tj := strings.ToLower(candidates[i].TargetID), strings.ToLower(candidates[j].TargetID)
		if ti != tj {
			return ti < tj
		}
		return candidates[i].CommitSHA < candidates[j].CommitSHA
	})
	var b strings.Builder
	for _, c := range candidates {
		fmt.Fprintf(&b, "%s|%s|%s|%s|%s|%s\n",
			strings.ToLower(c.TargetID),
			strings.ToLower(c.Repo),
			strings.ToLower(c.CommitSHA),
			c.ArtifactID,
			c.ArtifactURI,
			strings.ToLower(c.ArtifactDigest),
		)
	}
	sum := sha256.Sum256([]byte(b.String()))
	return "cand:" + hex.EncodeToString(sum[:16])
}
