package cell

import (
	"context"
	"encoding/hex"
	"fmt"
	"strings"

	"github.com/sayaya1090/nerv/internal/port"
)

// RemoteWorkHead distinguishes an absent branch from a failed lookup. It does
// not update FETCH_HEAD or any local tracking ref.
func (p *GitWorktreeProvider) RemoteWorkHead(ctx context.Context, _ string, branch, token string) (string, error) {
	if !strings.HasPrefix(branch, "nerv/") || validateGitBranchName(branch) != nil {
		return "", fmt.Errorf("invalid work branch")
	}
	auth, secrets, err := p.originAuthArgs(ctx, token)
	if err != nil {
		return "", err
	}
	ref := "refs/heads/" + branch
	out, err := p.git(ctx, p.repoRoot, append(auth, "ls-remote", "--refs", "origin", ref)...)
	if err != nil {
		return "", redactGitErr(err, secrets)
	}
	if out == "" {
		return "", nil
	}
	fields := strings.Fields(out)
	if len(fields) != 2 || fields[1] != ref || !workOID(fields[0]) {
		return "", fmt.Errorf("invalid work branch response")
	}
	return fields[0], nil
}
func workOID(sha string) bool {
	_, err := hex.DecodeString(sha)
	return err == nil && (len(sha) == 40 || len(sha) == 64)
}

// Require both ancestry and an exact server-side lease. An empty expected
// value means create-only, even if a concurrent writer fast-forwards the ref.
func (p *GitWorktreeProvider) PushWorkBranchExpected(ctx context.Context, c port.Cell, branch, token, expected string) error {
	if !c.RepoBacked || !workOID(c.HeadSHA) || !strings.HasPrefix(branch, "nerv/") || validateGitBranchName(branch) != nil {
		return fmt.Errorf("invalid work branch or commit")
	}
	if expected != "" {
		if !workOID(expected) {
			return fmt.Errorf("invalid expected head")
		}
		if ok, err := p.IsAncestor(ctx, c.RepoID, expected, c.HeadSHA); err != nil || !ok {
			return fmt.Errorf("work branch is not a fast-forward")
		}
	}
	auth, secrets, err := p.originAuthArgs(ctx, token)
	if err != nil {
		return err
	}
	ref := "refs/heads/" + branch
	if _, err = p.git(ctx, p.repoRoot, append(auth, "push", "--force-with-lease="+ref+":"+expected, "origin", c.HeadSHA+":"+ref)...); err != nil {
		return redactGitErr(err, secrets)
	}
	p.recordPushedBranch(c.Branch, c.HeadSHA)
	return nil
}
func (m *MultiRepoProvider) RemoteWorkHead(ctx context.Context, repo, branch, token string) (string, error) {
	p, _, err := m.ForRepo(repo)
	if err != nil {
		return "", err
	}
	return p.RemoteWorkHead(ctx, repo, branch, token)
}
func (m *MultiRepoProvider) PushWorkBranchExpected(ctx context.Context, c port.Cell, branch, token, expected string) error {
	p, _, err := m.ForRepo(c.RepoID)
	if err != nil {
		return err
	}
	return p.PushWorkBranchExpected(ctx, c, branch, token, expected)
}
