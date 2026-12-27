package cell

import (
	"context"
	"encoding/hex"
	"fmt"
	"regexp"
	"strconv"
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
	touched := map[string]string{}
	changes := strings.Split(later, "\x00")
	for i := 1; i < len(changes); i += 2 {
		touched[changes[i]] = changes[i-1]
	}
	original := strings.Split(source, "\x00")
	for i := 1; i < len(original); i += 2 {
		path := original[i]
		if next, ok := touched[path]; ok {
			if err := p.checkpointEditsDisjoint(ctx, original[i-1], next); err != nil {
				return fmt.Errorf("checkpoint path changed after merge: %q: %w", path, err)
			}
		}
	}
	return nil
}

var checkpointHunk = regexp.MustCompile(`(?m)^@@ -([0-9]+),([0-9]+) \+([0-9]+),([0-9]+) @@`)

// Compare both diffs in the merged blob's coordinates. Keep three lines of
// context on both sides. Missing ranges, binary files and mode changes must
// never be interpreted as disjoint edits.
func (p *GitWorktreeProvider) checkpointEditsDisjoint(ctx context.Context, original, later string) error {
	a, b := strings.Fields(original), strings.Fields(later)
	for _, fields := range [][]string{a, b} {
		if len(fields) != 5 || fields[4] != "M" || fields[0] != ":"+fields[1] ||
			(fields[1] != "100644" && fields[1] != "100755") {
			return fmt.Errorf("not a regular file content edit")
		}
	}
	if a[3] != b[2] {
		return fmt.Errorf("intermediate blob differs")
	}
	type span struct{ start, end int }
	ranges := func(fields []string, side int) ([]span, error) {
		diff, err := p.git(ctx, p.repoRoot, "diff", "--no-ext-diff", "--no-textconv", "--no-color", "-U3", fields[2], fields[3], "--")
		if err != nil {
			return nil, err
		}
		hunks := checkpointHunk.FindAllStringSubmatch(diff, -1)
		if len(hunks) == 0 || len(hunks) != strings.Count(diff, "\n@@ ") {
			return nil, fmt.Errorf("cannot verify text ranges")
		}
		var spans []span
		for _, h := range hunks {
			start, e1 := strconv.Atoi(h[side])
			count, e2 := strconv.Atoi(h[side+1])
			if e1 != nil || e2 != nil || start < 1 || count < 1 || start+count <= start {
				return nil, fmt.Errorf("invalid text range")
			}
			spans = append(spans, span{start, start + count})
		}
		return spans, nil
	}
	merged, err := ranges(a, 3)
	if err != nil {
		return err
	}
	subsequent, err := ranges(b, 1)
	if err != nil {
		return err
	}
	for len(merged) > 0 && len(subsequent) > 0 {
		switch {
		case merged[0].end <= subsequent[0].start:
			merged = merged[1:]
		case subsequent[0].end <= merged[0].start:
			subsequent = subsequent[1:]
		default:
			return fmt.Errorf("overlapping edits")
		}
	}
	return nil
}
