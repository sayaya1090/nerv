package cell

import (
	"bytes"
	"context"
	"encoding/hex"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"

	"github.com/sayaya1090/nerv/internal/core/archetype"
	"github.com/sayaya1090/nerv/internal/port"
)

func (m *MultiRepoProvider) VerifyCheckpointBundle(ctx context.Context, repo string, sources []port.CheckpointRange, head, merge, candidate, tip string) error {
	p, _, err := m.ForRepo(repo)
	if err != nil {
		return err
	}
	return p.VerifyCheckpointBundle(ctx, repo, sources, head, merge, candidate, tip)
}

// Reconstruct both trees. A squash may land on a newer base than the PR.
// Neither the checkout nor the repository's index or object store is modified.
func (p *GitWorktreeProvider) VerifyCheckpointBundle(ctx context.Context, repo string, sources []port.CheckpointRange, head, merge, candidate, tip string) error {
	if len(sources) == 0 {
		return fmt.Errorf("missing sources")
	}
	for _, sha := range []string{head, merge, candidate, tip} {
		if _, err := hex.DecodeString(sha); err != nil || len(sha) != 40 && len(sha) != 64 {
			return fmt.Errorf("invalid proof SHA")
		}
	}
	for _, pair := range [][2]string{{merge, candidate}, {candidate, tip}} {
		if ok, err := p.IsAncestor(ctx, repo, pair[0], pair[1]); err != nil || !ok {
			return fmt.Errorf("merge, candidate and target ancestry not confirmed")
		}
	}
	git := func(args ...string) (string, error) { return p.git(ctx, p.repoRoot, args...) }
	parent, err := git("rev-parse", "--verify", merge+"^1")
	if err != nil {
		return err
	}
	fork, err := git("merge-base", parent, head)
	if err != nil {
		return err
	}
	objects, err := git("rev-parse", "--path-format=absolute", "--git-path", "objects")
	if err != nil {
		return err
	}
	dir, err := os.MkdirTemp("", "nerv-proof-")
	if err != nil {
		return err
	}
	defer os.RemoveAll(dir)
	run := func(input []byte, args ...string) ([]byte, error) {
		cmd := exec.CommandContext(ctx, "git", args...)
		cmd.Dir = p.repoRoot
		cmd.Env = append(os.Environ(), "GIT_INDEX_FILE="+filepath.Join(dir, "index"), "GIT_OBJECT_DIRECTORY="+dir, "GIT_ALTERNATE_OBJECT_DIRECTORIES="+objects, "GIT_NO_REPLACE_OBJECTS=1")
		cmd.Stdin = bytes.NewReader(input)
		return cmd.Output()
	}
	paths, err := run(nil, "diff", "--name-only", "--no-renames", "--ignore-submodules=none", "-z", parent, merge, "--")
	if err != nil || len(paths) == 0 {
		return fmt.Errorf("empty recovery merge")
	}
	mergedPaths := strings.Split(strings.TrimSuffix(string(paths), "\x00"), "\x00")
	included := make(map[string]bool, len(mergedPaths))
	for _, path := range mergedPaths {
		included[path] = true
	}
	var patches [][]byte
	for _, src := range sources {
		for _, sha := range []string{src.Base, src.Head} {
			if _, err := hex.DecodeString(sha); err != nil || len(sha) != len(head) {
				return fmt.Errorf("invalid source SHA")
			}
		}
		if ok, err := p.IsAncestor(ctx, repo, src.Base, src.Head); err != nil || !ok {
			return fmt.Errorf("checkpoint ancestry not confirmed")
		}
		patch, err := run(nil, "diff", "--binary", "--full-index", "--no-renames", "--no-ext-diff", "--no-textconv", "--ignore-submodules=none", src.Base, src.Head, "--")
		if err != nil || len(patch) == 0 {
			return fmt.Errorf("empty or unreadable checkpoint %s", src.Head)
		}
		paths, err := run(nil, "diff", "--name-only", "--no-renames", "--ignore-submodules=none", "-z", src.Base, src.Head, "--")
		if err != nil {
			return err
		}
		for _, path := range strings.Split(string(paths), "\x00") {
			if path == "" {
				continue
			}
			if !included[path] {
				return fmt.Errorf("missing change from %s", src.Head)
			}
			if !src.AllowProtected && slices.ContainsFunc(strings.Split(path, "/"), archetype.IsProtectedConsultPathSegment) {
				return fmt.Errorf("protected path approval required for %s", src.Head)
			}
		}
		patches = append(patches, patch)
	}
	for _, pair := range [][2]string{{fork, head}, {parent, merge}} {
		if _, err := run(nil, "read-tree", pair[0]); err != nil {
			return err
		}
		previous, err := git("rev-parse", pair[0]+"^{tree}")
		if err != nil {
			return err
		}
		for i, patch := range patches {
			if _, err := run(patch, "apply", "--cached", "--3way", "--whitespace=nowarn", "-"); err != nil {
				return fmt.Errorf("cannot replay checkpoint %s", sources[i].Head)
			}
			tree, err := run(nil, "write-tree")
			if err != nil {
				return err
			}
			current := strings.TrimSpace(string(tree))
			if previous == current {
				return fmt.Errorf("checkpoint %s contributes no change", sources[i].Head)
			}
			previous = current
		}
		want, err := git("rev-parse", pair[1]+"^{tree}")
		if err != nil || previous != want {
			return fmt.Errorf("combined tree mismatch at %s", pair[1])
		}
	}
	// Reject subsequent edits to any recovered path, including deletions.
	for _, rev := range []string{candidate, tip} {
		if rev == merge {
			continue
		}
		args := []string{"--literal-pathspecs", "diff", "--quiet", "--ignore-submodules=none", merge, rev, "--"}
		if _, err := run(nil, append(args, mergedPaths...)...); err != nil {
			return fmt.Errorf("recovered paths changed at %s", rev)
		}
	}
	return nil
}

func (m *MultiRepoProvider) VerifyFollowUp(ctx context.Context, repo string, sources []port.CheckpointRange, head, merge, tip string) error {
	p, _, err := m.ForRepo(repo)
	if err != nil {
		return err
	}
	return p.VerifyFollowUp(ctx, repo, sources, head, merge, tip)
}

// Equivalent checkpoints represent the same edit, not a sequence of patches.
// Require a direct merge and exact siblings. Replay the common edit only once.
func (p *GitWorktreeProvider) VerifyFollowUp(ctx context.Context, repo string, sources []port.CheckpointRange, head, merge, tip string) error {
	if len(sources) == 0 || sources[0].Head != head || tip != merge {
		return fmt.Errorf("follow-up must be the current merge")
	}
	if err := p.VerifyCheckpointBundle(ctx, repo, sources[:1], head, merge, merge, tip); err != nil {
		return err
	}
	base := sources[0].Base
	inspect := func(sha string) (string, error) {
		if _, err := hex.DecodeString(sha); err != nil || len(sha) != len(head) {
			return "", fmt.Errorf("invalid follow-up SHA")
		}
		return p.git(ctx, p.repoRoot, "--no-replace-objects", "show", "-s", "--format=%T %P", sha)
	}
	merged, err := inspect(merge)
	if err != nil {
		return err
	}
	tree, parents, ok := strings.Cut(merged, " ")
	if !ok || parents != base+" "+head {
		return fmt.Errorf("unexpected follow-up merge parents")
	}
	for _, src := range sources {
		value, err := inspect(src.Head)
		if err != nil || src.Base != base || src.AllowProtected != sources[0].AllowProtected || value != tree+" "+base {
			return fmt.Errorf("follow-up checkpoint tree or parent mismatch")
		}
	}
	return nil
}
