package web

import (
	"context"
	"os/exec"
	"strings"
	"time"

	"github.com/sayaya1090/nerv/internal/app"
	"github.com/sayaya1090/nerv/internal/core/delivery"
	"github.com/sayaya1090/nerv/internal/core/zone"
)

type repoCommitSummary struct {
	SHA      string `json:"sha"`
	ShortSHA string `json:"short_sha"`
	Subject  string `json:"subject"`
}

func releaseCommits(ctx context.Context, dir, ref string) []repoCommitSummary {
	raw, err := exec.CommandContext(ctx, "git", "-C", dir, "log", "-n", "8", "--format=%H%x09%h%x09%s", ref, "--").Output()
	if err != nil {
		return nil
	}
	var commits []repoCommitSummary
	for _, line := range strings.Split(strings.TrimSuffix(string(raw), "\n"), "\n") {
		f := strings.SplitN(line, "\t", 3)
		if len(f) == 3 {
			commits = append(commits, repoCommitSummary{SHA: f[0], ShortSHA: f[1], Subject: f[2]})
		}
	}
	return commits
}

// releaseCommitsPreferRemote prefers the remote-tracking branch (refs/remotes/origin/<branch>)
// so stale local checkouts do not seed new releases with outdated candidate SHAs.
func releaseCommitsPreferRemote(ctx context.Context, dir, branch string) []repoCommitSummary {
	br := strings.TrimSpace(branch)
	if br != "" {
		if commits := releaseCommits(ctx, dir, "refs/remotes/origin/"+br); len(commits) > 0 {
			return commits
		}
		if commits := releaseCommits(ctx, dir, "refs/heads/"+br); len(commits) > 0 {
			return commits
		}
	}
	return releaseCommits(ctx, dir, "HEAD")
}

type releaseTargetDefaults struct {
	HeadSHA       string              `json:"head_sha,omitempty"`
	Branch        string              `json:"branch,omitempty"`
	Commits       []repoCommitSummary `json:"commits,omitempty"`
	RollbackBasis *app.RollbackBasis  `json:"rollback_basis,omitempty"`
	RollbackRef   string              `json:"rollback_ref,omitempty"`
}

func (s *Server) releaseTargetDefaults(ctx context.Context, projects []delivery.Project, releases map[string]delivery.Release, z zone.Zone) map[string]releaseTargetDefaults {
	out := map[string]releaseTargetDefaults{}
	if z != zone.Secure {
		return out
	}
	type source struct{ path, branch string }
	history := map[source][]repoCommitSummary{}
	for _, p := range projects {
		if p.Zone != z {
			continue
		}
		branch := p.DefaultBranch
		if branch == "" {
			branch = s.svc.ResolveDefaultBranchForRepo(p.RepoID)
		}
		rb, basis := s.svc.ResolveRollbackDefault(ctx, p, releases)
		d := releaseTargetDefaults{Branch: branch, RollbackRef: rb, RollbackBasis: basis}
		dir := s.svc.ConfiguredRepoPath(z, p.RepoID)
		if dir != "" && branch != "" {
			key := source{dir, branch}
			commits, ok := history[key]
			if !ok {
				readCtx, cancel := context.WithTimeout(ctx, 2*time.Second)
				commits = releaseCommitsPreferRemote(readCtx, dir, branch)
				cancel()
				history[key] = commits
			}
			d.Commits = commits
			if len(commits) > 0 {
				d.HeadSHA = commits[0].SHA
			}
		}
		out[p.ProjectID] = d
	}
	return out
}
