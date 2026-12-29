package app

import (
	"context"
	"strings"

	"github.com/sayaya1090/nerv/internal/core/delivery"
)

// RollbackBasis is returned with release target defaults for operator review.
type RollbackBasis struct {
	delivery.RollbackBaseline
	TagCommit string `json:"tag_commit,omitempty"`
	Reason    string `json:"reason"`
}

// ResolveRollbackDefault is shared by plan creation and the console. Never
// substitute an older deployment just because its tag is available.
func (s *Service) ResolveRollbackDefault(ctx context.Context, p delivery.Project, releases map[string]delivery.Release) (string, *RollbackBasis) {
	if p.RollbackRefPolicy != "last_deployed_tag" {
		return "", nil
	}
	b := &RollbackBasis{RollbackBaseline: p.LastDeployment(releases)}
	if b.CandidateSHA == "" {
		b.Reason = "no_valid_deployment"
		return "", b
	}
	if p.DeploymentMode == delivery.DeployModeSync {
		b.Reason = "sync_commit"
		return b.CandidateSHA, b
	}
	dir := s.ConfiguredRepoPath(p.Zone, p.RepoID)
	if dir == "" {
		b.Reason = "repository_unavailable"
		return b.CandidateSHA, b
	}
	tag := b.Version
	if policy := releases[b.ReleaseID].Policy; policy != nil && policy.Tag != nil {
		tag = policy.Tag.TagName(b.Version)
	}
	commit, status := s.localTag(ctx, dir, tag)
	if status != "resolved" {
		b.Reason = status
		return b.CandidateSHA, b
	}
	b.TagCommit = commit
	if !strings.EqualFold(commit, b.CandidateSHA) {
		b.Reason = "tag_mismatch"
		return b.CandidateSHA, b
	}
	b.Reason = "local_tag_verified"
	return tag, b
}
