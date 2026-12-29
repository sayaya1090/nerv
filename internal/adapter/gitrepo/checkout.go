package gitrepo

import (
	"context"
	"errors"
	"fmt"
	"os"
	"strings"

	"github.com/sayaya1090/nerv/internal/port"
)

func (Checkout) OriginBranch(ctx context.Context, d string) (string, error) {
	return query(ctx, d, "symbolic-ref", "--quiet", "--short", "refs/remotes/origin/HEAD")
}

func (Checkout) CurrentBranch(ctx context.Context, d string) (string, error) {
	return query(ctx, d, "symbolic-ref", "--quiet", "--short", "HEAD")
}

func (Checkout) FetchOrigin(ctx context.Context, d, branch string) error {
	if branch == "HEAD" || strings.HasPrefix(branch, "-") || strings.HasPrefix(branch, "refs/") {
		return errors.New("invalid origin branch")
	}
	if err := (Reader{}).ValidRef(ctx, "refs/heads/"+branch); err != nil {
		return err
	}
	// Only update the remote tracking ref. Never move a local branch.
	_, err := query(ctx, d, "fetch", "--no-tags", "origin", "+refs/heads/"+branch+":refs/remotes/origin/"+branch)
	return err
}

type candidate struct{ source, path string }

func (w candidate) Path() string { return w.path }

func (w candidate) Remove(ctx context.Context) error {
	_, err := query(ctx, w.source, "worktree", "remove", "--force", w.path)
	return err
}

func (w candidate) DetachedWrapper() []string {
	return []string{"-c", `source=$1; work=$2; shift 2; "$@"; rc=$?; cd /; unset GIT_DIR GIT_WORK_TREE GIT_COMMON_DIR GIT_INDEX_FILE GIT_OBJECT_DIRECTORY GIT_ALTERNATE_OBJECT_DIRECTORIES; git -C "$source" worktree remove --force "$work"; exit "$rc"`, "nerv-script", w.source, w.path}
}

func (Checkout) CheckoutCandidate(ctx context.Context, d, commit string) (port.CandidateWorktree, error) {
	if !objectID.MatchString(commit) || (len(commit) != 40 && len(commit) != 64) {
		return nil, errors.New("expected full candidate SHA")
	}
	path, err := os.MkdirTemp("", "nerv-release-test-*")
	if err != nil {
		return nil, err
	}
	w := candidate{d, path}
	if _, err = query(ctx, d, "worktree", "add", "--detach", path, commit); err != nil {
		os.RemoveAll(path)
		return nil, err
	}
	head, err := (Reader{}).Head(ctx, path)
	if err != nil || head != commit {
		_ = w.Remove(context.WithoutCancel(ctx))
		if err != nil {
			return nil, err
		}
		return nil, fmt.Errorf("candidate HEAD mismatch: %s", head)
	}
	return w, nil
}
