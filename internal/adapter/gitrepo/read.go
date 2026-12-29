// Package gitrepo implements repository queries outside managed cell lifecycle operations.
package gitrepo

import (
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"

	"github.com/sayaya1090/nerv/internal/port"
)

type Reader struct{}
type History struct{}
type Checkout struct{}

func Local() port.RepositoryPorts {
	return port.RepositoryPorts{Read: Reader{}, History: History{}, Checkout: Checkout{}}
}

var objectID = regexp.MustCompile("^[0-9a-fA-F]{7,64}$")

func command(ctx context.Context, dir string, args ...string) *exec.Cmd {
	cmd := exec.CommandContext(ctx, "git", append([]string{"-C", dir}, args...)...)
	// Do not let inherited repository selectors redirect a query to another checkout.
	for _, v := range os.Environ() {
		key, _, _ := strings.Cut(v, "=")
		switch key {
		case "GIT_DIR", "GIT_WORK_TREE", "GIT_COMMON_DIR", "GIT_INDEX_FILE", "GIT_OBJECT_DIRECTORY", "GIT_ALTERNATE_OBJECT_DIRECTORIES":
			continue
		}
		cmd.Env = append(cmd.Env, v)
	}
	cmd.Env = append(cmd.Env, "LC_ALL=C")
	return cmd
}

func output(ctx context.Context, cmd *exec.Cmd) ([]byte, error) {
	b, err := cmd.Output()
	if err != nil && ctx.Err() != nil {
		return nil, ctx.Err()
	}
	return b, err
}

func query(ctx context.Context, dir string, args ...string) (string, error) {
	if dir == "" {
		return "", port.ErrNotRepository
	}
	b, err := output(ctx, command(ctx, dir, args...))
	return strings.TrimSpace(string(b)), err
}

func (Reader) ValidRef(ctx context.Context, ref string) error {
	if !strings.HasPrefix(ref, "refs/") {
		return errors.New("expected full ref")
	}
	_, err := query(ctx, ".", "check-ref-format", ref)
	return err
}

func (Reader) RemoteRefs(ctx context.Context, d string) (string, error) {
	return query(ctx, d, "for-each-ref", "--format=%(refname)%09%(symref)", "refs/remotes")
}

func (Reader) Remotes(ctx context.Context, d string) (string, error) { return query(ctx, d, "remote") }

func (Reader) LocalBranches(ctx context.Context, d string) (string, error) {
	return query(ctx, d, "for-each-ref", "--format=%(refname:strip=2)", "refs/heads")
}

func (Reader) Head(ctx context.Context, d string) (string, error) {
	return query(ctx, d, "rev-parse", "--verify", "HEAD")
}

func (Reader) GitDir(ctx context.Context, d string) (string, error) {
	return query(ctx, d, "rev-parse", "--absolute-git-dir")
}

func (Reader) Tracked(ctx context.Context, d, path string) (bool, error) {
	out, err := query(ctx, d, "--literal-pathspecs", "ls-files", "-z", "--", path)
	return out != "", err
}

func (r Reader) LocalTip(ctx context.Context, d, branch string) (string, error) {
	ref := "refs/heads/" + branch
	if err := r.ValidRef(ctx, ref); err != nil {
		return "", err
	}
	out, err := query(ctx, d, "for-each-ref", "--format=%(refname)%09%(objectname)", ref)
	if err != nil {
		return "", err
	}
	for _, line := range strings.Split(out, "\n") {
		if name, id, ok := strings.Cut(line, "\t"); ok && name == ref {
			return id, nil
		}
	}
	return "", nil
}

func exitOne(err error) bool {
	var e *exec.ExitError
	return errors.As(err, &e) && e.ExitCode() == 1
}

func (Reader) CheckAncestor(ctx context.Context, d, base, tip string) error {
	if !objectID.MatchString(base) || (!objectID.MatchString(tip) && !strings.HasPrefix(tip, "refs/remotes/origin/")) {
		return errors.New("invalid ancestry revision")
	}
	_, err := query(ctx, d, "merge-base", "--is-ancestor", base, tip)
	if exitOne(err) {
		return port.ErrNotAncestor
	}
	return err
}

func (Reader) Cherry(ctx context.Context, d, base, head, limit string) (string, error) {
	if !objectID.MatchString(base) || !objectID.MatchString(head) || !objectID.MatchString(limit) {
		return "", errors.New("invalid cherry revisions")
	}
	return query(ctx, d, "cherry", base, head, limit)
}

func diff(ctx context.Context, d, base, head, format string) (string, error) {
	if !objectID.MatchString(base) || !objectID.MatchString(head) {
		return "", errors.New("invalid diff revisions")
	}
	return query(ctx, d, "diff", format, base+".."+head, "--")
}

func (Reader) ChangedPaths(ctx context.Context, d, base, head string) (string, error) {
	return diff(ctx, d, base, head, "--name-only")
}

func (Reader) DiffStat(ctx context.Context, d, base, head string) (string, error) {
	return diff(ctx, d, base, head, "--stat")
}

func (Reader) ResolveCommit(ctx context.Context, d, ref string) (string, error) {
	return query(ctx, d, "rev-parse", "--verify", "--end-of-options", ref+"^{commit}")
}

func (Reader) LocalTag(ctx context.Context, d, ref string) (string, error) {
	if d == "" || !strings.HasPrefix(ref, "refs/tags/") {
		return "", port.ErrNotRepository
	}
	cmd := command(ctx, d, "rev-parse", "--verify", "--quiet", "--end-of-options", ref+"^{commit}")
	cmd.Env = append(cmd.Env, "GIT_NO_LAZY_FETCH=1")
	b, err := output(ctx, cmd)
	return strings.TrimSpace(string(b)), err
}

func folder(ctx context.Context, d string, args ...string) (string, error) {
	if d == "" {
		return "", port.ErrNotRepository
	}
	cmd := command(ctx, d, append([]string{"rev-parse"}, args...)...)
	cmd.Env = []string{"LC_ALL=C", "HOME=" + os.Getenv("HOME"), "PATH=" + os.Getenv("PATH")}
	b, err := output(ctx, cmd)
	var e *exec.ExitError
	if errors.As(err, &e) && strings.Contains(string(e.Stderr), "not a git repository") {
		return "", port.ErrNotRepository
	}
	return strings.TrimSuffix(string(b), "\n"), err
}

func (Reader) TopLevel(ctx context.Context, d string) (string, error) {
	return folder(ctx, d, "--show-toplevel")
}

func (Reader) CommonDir(ctx context.Context, d string) (string, error) {
	return folder(ctx, d, "--path-format=absolute", "--git-common-dir")
}

func (Reader) FileAt(ctx context.Context, d, ref, path string) ([]byte, bool, error) {
	if d == "" || ref == "" || strings.HasPrefix(ref, "-") || strings.Contains(ref, ":") || !filepath.IsLocal(path) {
		return nil, false, errors.New("invalid repository file reference")
	}
	b, err := output(ctx, command(ctx, d, "show", ref+":"+path))
	var e *exec.ExitError
	if errors.As(err, &e) {
		stderr := strings.ToLower(string(e.Stderr))
		if strings.Contains(stderr, "does not exist") || strings.Contains(stderr, "exists on disk, but not in") || strings.Contains(stderr, "invalid object name") {
			return nil, false, nil
		}
		return nil, false, fmt.Errorf("git show %s:%s: %w (%s)", ref, path, err, strings.TrimSpace(string(e.Stderr)))
	}
	return b, err == nil, err
}

func (Reader) TreeEntry(ctx context.Context, d, sha, path string) ([]byte, error) {
	if d == "" || !objectID.MatchString(sha) || !filepath.IsLocal(path) {
		return nil, errors.New("invalid tree entry")
	}
	return output(ctx, command(ctx, d, "--literal-pathspecs", "ls-tree", "-z", sha, "--", path))
}

func (Reader) BlobSize(ctx context.Context, d, id string) (int, error) {
	if !objectID.MatchString(id) {
		return 0, errors.New("invalid object ID")
	}
	s, err := query(ctx, d, "cat-file", "-s", id)
	if err != nil {
		return 0, err
	}
	return strconv.Atoi(s)
}

func (Reader) Blob(ctx context.Context, d, id string) ([]byte, error) {
	if d == "" || !objectID.MatchString(id) {
		return nil, errors.New("invalid blob")
	}
	return output(ctx, command(ctx, d, "cat-file", "blob", id))
}

func (History) CommitPaths(ctx context.Context, d, sha string) ([]byte, error) {
	if d == "" || !objectID.MatchString(sha) {
		return nil, errors.New("invalid commit")
	}
	return output(ctx, command(ctx, d, "diff-tree", "--root", "--no-commit-id", "--name-only", "-r", "-m", "--first-parent", sha))
}

func (History) CaseCommits(ctx context.Context, d, id string) ([]byte, error) {
	if d == "" || id == "" {
		return nil, errors.New("missing repository or case")
	}
	return output(ctx, command(ctx, d, "log", "--format=%H", "--fixed-strings", "--grep="+id))
}
