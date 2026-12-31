package cell

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"os/exec"
	"strings"
)

func (m *MultiRepoProvider) PeerChangeDigest(ctx context.Context, repo, base, edit, head, merge, candidate string) (string, string, error) {
	p, _, err := m.ForRepo(repo)
	if err != nil {
		return "", "", err
	}
	return p.PeerChangeDigest(ctx, repo, base, edit, head, merge, candidate)
}

// Use tree objects, never checkout state or the provider's paginated file list.
// Disabling rename detection includes both the deleted and added sides. Git's
// raw comparison covers modes, symlinks, gitlinks and missing paths too.
func (p *GitWorktreeProvider) PeerChangeDigest(ctx context.Context, repo, base, edit, head, merge, candidate string) (string, string, error) {
	for _, sha := range []string{base, edit, head, merge, candidate} {
		if _, err := hex.DecodeString(sha); err != nil || (len(sha) != 40 && len(sha) != 64) {
			return "", "", fmt.Errorf("invalid peer revision")
		}
	}
	diff := func(a, b string) (string, error) {
		cmd := exec.CommandContext(ctx, "git", "diff-tree", "--no-commit-id", "--no-renames", "--ignore-submodules=none", "-r", "-z", "--name-only", a, b, "--")
		cmd.Dir = p.repoRoot
		out, err := cmd.Output()
		return string(out), err
	}
	raw, err := diff(base, edit)
	if err != nil || raw == "" {
		return "", "", fmt.Errorf("empty or unavailable peer change")
	}
	paths := make(map[string]bool)
	for name := range strings.SplitSeq(strings.TrimSuffix(raw, "\x00"), "\x00") {
		paths[name] = true
	}
	// A matching postimage already present before the claimed merge is
	// insufficient proof, especially for a squashed PR.
	introduced, err := diff(merge+"^1", merge)
	if err != nil {
		return "", "", err
	}
	remaining := len(paths)
	for name := range strings.SplitSeq(introduced, "\x00") {
		if paths[name] {
			remaining--
		}
	}
	if remaining != 0 {
		return "", "", fmt.Errorf("merge did not introduce all peer paths")
	}
	for _, target := range []string{head, merge, candidate} {
		if target == edit {
			continue
		}
		changed, err := diff(edit, target)
		if err != nil {
			return "", "", err
		}
		for name := range strings.SplitSeq(changed, "\x00") {
			if paths[name] {
				return "", "", fmt.Errorf("peer path differs at %s: %q", target, name)
			}
		}
	}
	// If paths changed again but the endpoint comparison passed, record
	// the last intervening change without inferring intent from commit messages.
	args := []string{"--literal-pathspecs", "log", "--full-history", "-1", "--format=%H", merge + ".." + candidate, "--"}
	args = append(args, strings.Split(strings.TrimSuffix(raw, "\x00"), "\x00")...)
	last, err := p.git(ctx, p.repoRoot, args...)
	return fmt.Sprintf("%x", sha256.Sum256([]byte(raw))), last, err
}
