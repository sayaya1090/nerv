package cell

import (
	"context"
	"encoding/hex"
	"fmt"
	"os/exec"
	"strings"
)

// VerifyPeerReplacement checks the complete source inventory and that every
// named replacement was introduced by this merge and survives at the tip.
// Functional equivalence still requires explicit acceptance and isolated QA.
func (m *MultiRepoProvider) VerifyPeerReplacement(ctx context.Context, repo, base, edit, head, merge, candidate string, paths map[string]string) error {
	p, _, err := m.ForRepo(repo)
	if err != nil {
		return err
	}
	return p.VerifyPeerReplacement(ctx, repo, base, edit, head, merge, candidate, paths)
}

func (p *GitWorktreeProvider) VerifyPeerReplacement(ctx context.Context, repo, base, edit, head, merge, candidate string, paths map[string]string) error {
	for _, v := range []string{base, edit, head, merge, candidate} {
		if _, err := hex.DecodeString(v); err != nil || len(v) != 40 && len(v) != 64 {
			return fmt.Errorf("invalid transfer revision")
		}
	}
	diff := func(a, b string) (map[string]bool, error) {
		cmd := exec.CommandContext(ctx, "git", "diff-tree", "--no-commit-id", "--no-renames", "--ignore-submodules=none", "-r", "-z", "--name-only", a, b, "--")
		cmd.Dir = p.repoRoot
		raw, err := cmd.Output()
		if err != nil {
			return nil, err
		}
		names := map[string]bool{}
		for name := range strings.SplitSeq(string(raw), "\x00") {
			if name != "" {
				names[name] = true
			}
		}
		return names, nil
	}
	original, err := diff(base, edit)
	if err != nil || len(original) == 0 || len(original) != len(paths) {
		return fmt.Errorf("incomplete transfer")
	}
	introduced, err := diff(merge+"^1", merge)
	if err != nil {
		return err
	}
	// A deleted entry is also a diff, but cannot serve as the new
	// implementation. Require a distinct surviving destination per source.
	seen := make(map[string]bool)
	for src, dst := range paths {
		if !original[src] || !introduced[dst] || seen[dst] {
			return fmt.Errorf("unrelated transfer path")
		}
		seen[dst] = true
		cmd := exec.CommandContext(ctx, "git", "cat-file", "-t", merge+":"+dst)
		cmd.Dir = p.repoRoot
		if kind, err := cmd.Output(); err != nil || strings.TrimSpace(string(kind)) != "blob" {
			return fmt.Errorf("missing replacement file")
		}
	}
	for _, other := range []string{head, candidate} {
		changed, err := diff(merge, other)
		if err != nil {
			return err
		}
		for _, dst := range paths {
			if changed[dst] {
				return fmt.Errorf("replacement path changed")
			}
		}
	}
	return nil
}
