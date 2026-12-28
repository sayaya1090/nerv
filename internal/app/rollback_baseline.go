package app

import (
	"context"
	"os/exec"
	"strings"
	"time"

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
	// Check an exact tag name before passing it to Git's revision parser.
	// Peel annotated tags to commits, rejecting trees and blobs.
	ctx, cancel := context.WithTimeout(ctx, 2*time.Second)
	defer cancel()
	ref := "refs/tags/" + b.Version
	if exec.CommandContext(ctx, "git", "check-ref-format", ref).Run() != nil {
		b.Reason = "invalid_tag"
		return b.CandidateSHA, b
	}
	raw, err := exec.CommandContext(ctx, "git", "-C", dir, "rev-parse", "--verify", "--quiet", "--end-of-options", ref+"^{commit}").Output()
	commit := strings.TrimSpace(string(raw))
	if err != nil || !delivery.ValidCommitRevision(commit) {
		b.Reason = "tag_missing_or_unresolved"
		return b.CandidateSHA, b
	}
	b.TagCommit = commit
	if !strings.EqualFold(commit, b.CandidateSHA) {
		b.Reason = "tag_mismatch"
		return b.CandidateSHA, b
	}
	b.Reason = "local_tag_verified"
	return b.Version, b
}
