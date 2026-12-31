package cell

import (
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"

	"github.com/sayaya1090/nerv/internal/port"
)

func (p *GitWorktreeProvider) MergeCheckpoint(ctx context.Context, c port.Cell, head string) ([]string, error) {
	p.gitMu.Lock()
	defer p.gitMu.Unlock()
	if !c.RepoBacked || (len(head) != 40 && len(head) != 64) || strings.Trim(head, "0123456789abcdef") != "" {
		return nil, errors.New("invalid checkpoint")
	}
	// Only the coordinator stages and commits the resolved files. Keep both parents.
	_, err := p.git(ctx, c.Path, "-c", "user.name=NERV Coordinator", "-c", "user.email=nerv@local.invalid", "-c", "rerere.enabled=false", "merge", "--no-commit", "--no-ff", "--no-edit", head)
	if err == nil {
		return nil, nil
	}
	var exit *exec.ExitError
	if !errors.As(err, &exit) || exit.ExitCode() != 1 {
		return nil, err
	}
	merge, e := p.git(ctx, c.Path, "rev-parse", "--verify", "MERGE_HEAD")
	if e != nil || merge != head {
		return nil, err
	}
	paths, e := p.git(ctx, c.Path, "diff", "--name-only", "--diff-filter=U", "-z")
	if e != nil || paths == "" {
		return nil, err
	}
	return strings.Split(strings.TrimSuffix(paths, "\x00"), "\x00"), nil
}

// Project add -A into a private index. Include tracked generated assets and
// newly registered tests without staging anything in the agent's worktree.
func (p *GitWorktreeProvider) SubmissionTree(ctx context.Context, c port.Cell) (string, error) {
	p.gitMu.Lock()
	defer p.gitMu.Unlock()
	dir, err := os.MkdirTemp("", "nerv-tree-")
	if err != nil {
		return "", err
	}
	defer os.RemoveAll(dir)
	idx := filepath.Join(dir, "index")
	path, err := p.git(ctx, c.Path, "rev-parse", "--path-format=absolute", "--git-path", "index")
	if err != nil {
		return "", err
	}
	data, err := os.ReadFile(path)
	if err != nil {
		return "", err
	}
	if err = os.WriteFile(idx, data, 0600); err != nil {
		return "", err
	}
	run := func(args ...string) (string, error) {
		cmd := exec.CommandContext(ctx, "git", args...)
		cmd.Dir = c.Path
		cmd.Env = append(cmd.Environ(), "GIT_INDEX_FILE="+idx)
		out, e := cmd.Output()
		if e != nil {
			return "", fmt.Errorf("snapshot %s: %w", args[0], e)
		}
		return strings.TrimSpace(string(out)), nil
	}
	if _, err = run("add", "-A"); err != nil {
		return "", err
	}
	return run("write-tree")
}

func (p *GitWorktreeProvider) CheckSubmission(ctx context.Context, c port.Cell, want string) (string, error) {
	tree, err := p.git(ctx, c.Path, "rev-parse", c.HeadSHA+"^{tree}")
	if err != nil {
		return "", err
	}
	paths, err := p.git(ctx, c.Path, "diff", "--name-status", c.BaseSHA, c.HeadSHA, "--")
	if err != nil {
		return "", err
	}
	if tree != want || want == "" {
		delta, _ := p.git(ctx, c.Path, "diff", "--name-status", want, tree, "--")
		return paths, fmt.Errorf("submission tree mismatch: verified=%s committed=%s diff=%s", want, tree, delta)
	}
	// A turn interrupted during resolution can leave markers in a checkpoint.
	if c.ReleaseCheckout != nil && c.ReleaseCheckout.Checkpoint != "" {
		if _, err = p.git(ctx, c.Path, "-c", "core.whitespace=-blank-at-eol,-blank-at-eof,-space-before-tab", "diff", "--check", c.BaseSHA, c.HeadSHA, "--"); err != nil {
			return paths, fmt.Errorf("resolve merge markers in submission: %w", err)
		}
	}
	return paths, nil
}

func (m *MultiRepoProvider) MergeCheckpoint(ctx context.Context, c port.Cell, head string) ([]string, error) {
	p, _, err := m.ForRepo(c.RepoID)
	if err != nil {
		return nil, err
	}
	return p.MergeCheckpoint(ctx, c, head)
}
func (m *MultiRepoProvider) SubmissionTree(ctx context.Context, c port.Cell) (string, error) {
	p, _, err := m.ForRepo(c.RepoID)
	if err != nil {
		return "", err
	}
	return p.SubmissionTree(ctx, c)
}
func (m *MultiRepoProvider) CheckSubmission(ctx context.Context, c port.Cell, want string) (string, error) {
	p, _, err := m.ForRepo(c.RepoID)
	if err != nil {
		return "", err
	}
	return p.CheckSubmission(ctx, c, want)
}
