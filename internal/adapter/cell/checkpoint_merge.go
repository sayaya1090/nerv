package cell

import (
	"context"
	"encoding/hex"
	"fmt"
	"strings"
)

func (m *MultiRepoProvider) VerifyCheckpointMerge(ctx context.Context, repo, base, head, pr, merge, tip string) error {
	p, _, err := m.ForRepo(repo)
	if err != nil {
		return err
	}
	return p.VerifyCheckpointMerge(ctx, repo, base, head, pr, merge, tip)
}

// VerifyCheckpointMerge compares whole tree deltas including preimages, modes,
// deletions and binary blobs. A patch ID alone can ignore whitespace changes.
func (p *GitWorktreeProvider) VerifyCheckpointMerge(ctx context.Context, repo, base, head, pr, merge, tip string) error {
	for _, sha := range []string{base, head, pr, merge, tip} {
		if _, err := hex.DecodeString(sha); err != nil || (len(sha) != 40 && len(sha) != 64) {
			return fmt.Errorf("invalid checkpoint proof SHA")
		}
	}
	for _, pair := range [][2]string{{base, head}, {merge, tip}} {
		ok, err := p.IsAncestor(ctx, repo, pair[0], pair[1])
		if err != nil {
			return err
		}
		if !ok {
			return fmt.Errorf("%s not included in %s", pair[0], pair[1])
		}
	}
	git := func(args ...string) (string, error) { return p.git(ctx, p.repoRoot, args...) }
	parent, err := git("rev-parse", "--verify", merge+"^1")
	if err != nil {
		return err
	}
	fork, err := git("merge-base", parent, pr)
	if err != nil {
		return err
	}
	delta := func(a, b string) (string, error) {
		return git("diff", "--raw", "--no-abbrev", "--no-renames", "--ignore-submodules=none", "-z", a, b, "--")
	}
	source, err := delta(base, head)
	if err != nil {
		return err
	}
	if source == "" {
		return fmt.Errorf("empty checkpoint")
	}
	for _, pair := range [][2]string{{fork, pr}, {parent, merge}} {
		actual, err := delta(pair[0], pair[1])
		if err != nil {
			return err
		}
		if actual != source {
			return fmt.Errorf("checkpoint and %s tree changes differ", pair[1])
		}
	}
	if merge == tip {
		return nil
	}
	// Raw -z without rename detection alternates metadata and unquoted paths.
	later, err := delta(merge, tip)
	if err != nil {
		return err
	}
	touched := map[string]bool{}
	for i, path := range strings.Split(later, "\x00") {
		if i%2 == 1 {
			touched[path] = true
		}
	}
	for i, path := range strings.Split(source, "\x00") {
		if i%2 == 1 && touched[path] {
			return fmt.Errorf("checkpoint path changed after merge: %q", path)
		}
	}
	return nil
}
