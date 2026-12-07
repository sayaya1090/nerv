package cell

import (
	"bytes"
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"sync/atomic"

	"github.com/sayaya1090/nerv/internal/core/zone"
	"github.com/sayaya1090/nerv/internal/port"
)

var _ port.CellProvider = (*GitWorktreeProvider)(nil)

var (
	ErrMergeConflict     = errors.New("git merge conflict in integration cell")
	ErrBranchFastForward = errors.New("target branch moved concurrently; refusing non-fast-forward advance")
	ErrDirtyWorkingTree  = errors.New("refusing to advance checked-out target branch while working tree has uncommitted changes")
	ErrSymlinkEscape     = errors.New("symbolic link inside cell snapshot is forbidden to prevent cell escape")
	ErrNotRepoBackedCell = errors.New("operation requires a secure git-backed cell")
)

// GitWorktreeProvider implements port.CellProvider using git worktrees for secure tasks
// and empty isolated scratch directories (zero repository mount, always located outside any git repository)
// for open-zone tasks.
type GitWorktreeProvider struct {
	repoRoot         string
	cellsRoot        string
	openCellsRoot    string
	seq              atomic.Uint64
	pushedMu         sync.Mutex
	pushedBranchSHAs map[string]string
}

// NewGitWorktreeProvider creates a provider rooted at repoRoot storing ephemeral secure cells under cellsRoot.
// If cellsRoot lies inside repoRoot or any git repository (such as the default `<repo>/.nerv/cells`),
// open-zone scratch and verify cells are automatically placed in an isolated user-owned runtime directory
// outside all git repositories so fail-closed open sandbox checks (`validateOpenWorkdir`) never collide
// with repository paths.
func NewGitWorktreeProvider(repoRoot, cellsRoot string) (*GitWorktreeProvider, error) {
	absRepo, err := evalExistingPath(repoRoot)
	if err != nil {
		return nil, err
	}
	absCells, err := evalExistingPath(cellsRoot)
	if err != nil {
		return nil, err
	}
	if err := os.MkdirAll(absCells, 0o700); err != nil {
		return nil, err
	}
	openRoot, err := resolveIsolatedOpenCellsRoot(absRepo, absCells)
	if err != nil {
		return nil, err
	}
	if err := os.MkdirAll(openRoot, 0o700); err != nil {
		return nil, err
	}
	return &GitWorktreeProvider{
		repoRoot:      absRepo,
		cellsRoot:     absCells,
		openCellsRoot: openRoot,
	}, nil
}

// OpenCellsRoot returns the physical root directory where open-zone work and verify cells are created.
func (p *GitWorktreeProvider) OpenCellsRoot() string {
	return p.openCellsRoot
}

func resolveIsolatedOpenCellsRoot(absRepo, absCells string) (string, error) {
	candidate := filepath.Join(absCells, "open")
	if !isPathInsideRepoOrGit(candidate, absRepo) {
		return candidate, nil
	}
	tmpBase, err := evalExistingPath(os.TempDir())
	if err != nil {
		return "", err
	}
	sum := sha256.Sum256([]byte(absCells))
	extRoot := filepath.Join(tmpBase, fmt.Sprintf("nerv-open-cells-%d", os.Getuid()), hex.EncodeToString(sum[:6]))
	if isPathInsideRepoOrGit(extRoot, absRepo) {
		return "", fmt.Errorf("cannot allocate open cells outside git repository (temp dir %q is inside a git repo)", tmpBase)
	}
	return extRoot, nil
}

func isPathInsideRepoOrGit(targetPath, absRepo string) bool {
	cleanTarget := filepath.Clean(targetPath)
	cleanRepo := filepath.Clean(absRepo)
	if cleanRepo != "" && (cleanTarget == cleanRepo || strings.HasPrefix(cleanTarget, cleanRepo+string(filepath.Separator))) {
		return true
	}
	cur := cleanTarget
	for {
		if _, err := os.Lstat(filepath.Join(cur, ".git")); err == nil {
			return true
		}
		parent := filepath.Dir(cur)
		if parent == cur {
			return false
		}
		cur = parent
	}
}

func evalExistingPath(p string) (string, error) {
	abs, err := filepath.Abs(p)
	if err != nil {
		return "", err
	}
	// Resolve symlinks on the longest existing ancestor (e.g., /var -> /private/var on macOS).
	cur := abs
	var tail []string
	for {
		if resolved, rErr := filepath.EvalSymlinks(cur); rErr == nil {
			for i := len(tail) - 1; i >= 0; i-- {
				resolved = filepath.Join(resolved, tail[i])
			}
			return filepath.Clean(resolved), nil
		}
		parent := filepath.Dir(cur)
		if parent == cur {
			return filepath.Clean(abs), nil
		}
		tail = append(tail, filepath.Base(cur))
		cur = parent
	}
}

// CreateWorkCell creates either an empty non-repository scratch cell (zone == open)
// or an isolated git worktree checked out from baseRef (zone == secure).
func (p *GitWorktreeProvider) CreateWorkCell(ctx context.Context, caseID, taskID string, z zone.Zone, baseRef string) (port.Cell, error) {
	if !z.Valid() {
		return port.Cell{}, zone.ErrInvalidZone
	}
	n := p.seq.Add(1)
	cellID := fmt.Sprintf("%s-%s-%d", sanitizeToken(caseID), sanitizeToken(taskID), n)

	// SECURITY INVARIANT (ARCHITECTURE.md §3.1): open-zone cells NEVER mount or worktree the internal repository,
	// and ALWAYS reside under p.openCellsRoot outside any git repository.
	if z == zone.Open {
		dir := filepath.Join(p.openCellsRoot, cellID)
		if err := os.MkdirAll(dir, 0o700); err != nil {
			return port.Cell{}, err
		}
		return port.Cell{
			ID:         cellID,
			Kind:       port.CellWork,
			Zone:       zone.Open,
			Path:       dir,
			RepoBacked: false,
		}, nil
	}

	if strings.TrimSpace(baseRef) == "" {
		baseRef = "HEAD"
	}
	baseSHA, err := p.git(ctx, p.repoRoot, "rev-parse", "--verify", baseRef)
	if err != nil {
		return port.Cell{}, fmt.Errorf("resolve baseRef %q: %w", baseRef, err)
	}
	// A crashed assignment may leave a checkout behind across provider restarts.
	cellID += "-" + rand.Text()
	dir := filepath.Join(p.cellsRoot, "secure", "work", cellID)
	if err := os.MkdirAll(filepath.Dir(dir), 0o700); err != nil {
		return port.Cell{}, err
	}
	branch := fmt.Sprintf("nerv/work/%s", cellID)
	if _, err := p.git(ctx, p.repoRoot, "worktree", "add", "-b", branch, dir, baseSHA); err != nil {
		return port.Cell{}, fmt.Errorf("create work cell worktree: %w", err)
	}
	return port.Cell{
		ID:         cellID,
		Kind:       port.CellWork,
		Zone:       zone.Secure,
		Path:       dir,
		Branch:     branch,
		BaseSHA:    baseSHA,
		HeadSHA:    baseSHA,
		RepoBacked: true,
	}, nil
}

// CommitWorkCell stages and commits any changes inside a secure Work Cell so Verify Cell and Integration Cell
// operate on an immutable git commit SHA. If no files changed, returns changed=false and HeadSHA=BaseSHA.
func (p *GitWorktreeProvider) CommitWorkCell(ctx context.Context, c port.Cell, message string) (port.Cell, bool, error) {
	if !c.RepoBacked {
		return c, false, nil
	}
	status, err := p.git(ctx, c.Path, "status", "--porcelain")
	if err != nil {
		return c, false, err
	}
	if strings.TrimSpace(status) == "" {
		head, err := p.git(ctx, c.Path, "rev-parse", "HEAD")
		if err != nil {
			return c, false, err
		}
		c.HeadSHA = head
		return c, head != c.BaseSHA, nil
	}
	if _, err := p.git(ctx, c.Path, "add", "-A"); err != nil {
		return c, false, err
	}
	if strings.TrimSpace(message) == "" {
		message = "nerv: work cell snapshot " + c.ID
	}
	if _, err := p.git(ctx, c.Path, "-c", "user.name=NERV Coordinator", "-c", "user.email=nerv@local.invalid", "commit", "-m", message); err != nil {
		return c, false, err
	}
	head, err := p.git(ctx, c.Path, "rev-parse", "HEAD")
	if err != nil {
		return c, false, err
	}
	// Pin a durable checkpoint ref (`refs/nerv/checkpoints/<cellID>`) that is never deleted by Cleanup
	// so commitSHA survives `git gc --prune=now` if a later task fails and ExecutePact resumes!
	if _, err := p.git(ctx, p.repoRoot, "update-ref", "refs/nerv/checkpoints/"+c.ID, head); err != nil {
		return c, false, fmt.Errorf("pin checkpoint ref: %w", err)
	}
	c.HeadSHA = head
	return c, true, nil
}

// CreateVerifyCell creates a disposable clone/worktree of source so verification runners cannot
// pollute the source Work Cell with caches, temporary build files, or test side effects.
func (p *GitWorktreeProvider) CreateVerifyCell(ctx context.Context, source port.Cell) (port.Cell, error) {
	n := p.seq.Add(1)
	verifyID := fmt.Sprintf("verify-%s-%d", source.ID, n)

	if !source.RepoBacked {
		dst := filepath.Join(p.openCellsRoot, verifyID)
		if err := copyDirSnapshot(source.Path, dst); err != nil {
			return port.Cell{}, err
		}
		return port.Cell{
			ID:         verifyID,
			Kind:       port.CellVerify,
			Zone:       source.Zone,
			Path:       dst,
			RepoBacked: false,
		}, nil
	}

	commitSHA := source.HeadSHA
	if commitSHA == "" {
		var err error
		commitSHA, err = p.git(ctx, source.Path, "rev-parse", "HEAD")
		if err != nil {
			return port.Cell{}, err
		}
	}
	dst := filepath.Join(p.cellsRoot, "secure", "verify", verifyID)
	if err := os.MkdirAll(filepath.Dir(dst), 0o700); err != nil {
		return port.Cell{}, err
	}
	if _, err := p.git(ctx, p.repoRoot, "worktree", "add", "--detach", dst, commitSHA); err != nil {
		return port.Cell{}, fmt.Errorf("create verify cell worktree: %w", err)
	}
	// Also copy untracked scratch local_outputs (e.g., consult_extract_only outputs under scratch/) if present.
	scratchSrc := filepath.Join(source.Path, "scratch")
	if info, err := os.Stat(scratchSrc); err == nil && info.IsDir() {
		if err := copyDirSnapshot(scratchSrc, filepath.Join(dst, "scratch")); err != nil {
			return port.Cell{}, err
		}
	}
	return port.Cell{
		ID:         verifyID,
		Kind:       port.CellVerify,
		Zone:       source.Zone,
		Path:       dst,
		BaseSHA:    source.BaseSHA,
		HeadSHA:    commitSHA,
		RepoBacked: true,
	}, nil
}

// CreateIntegrationCell creates a detached worktree at targetBranch HEAD where validated commits
// are merged in topological order and re-verified before touching targetBranch.
func (p *GitWorktreeProvider) CreateIntegrationCell(ctx context.Context, caseID, targetBranch string) (port.Cell, error) {
	if strings.TrimSpace(targetBranch) == "" {
		targetBranch = "main"
	}
	baseSHA, err := p.git(ctx, p.repoRoot, "rev-parse", "--verify", "refs/heads/"+targetBranch)
	if err != nil {
		return port.Cell{}, fmt.Errorf("resolve target branch %q: %w", targetBranch, err)
	}
	n := p.seq.Add(1)
	integID := fmt.Sprintf("integ-%s-%d", sanitizeToken(caseID), n)
	dst := filepath.Join(p.cellsRoot, "secure", "integration", integID)
	if err := os.MkdirAll(filepath.Dir(dst), 0o700); err != nil {
		return port.Cell{}, err
	}
	if _, err := p.git(ctx, p.repoRoot, "worktree", "add", "--detach", dst, baseSHA); err != nil {
		return port.Cell{}, fmt.Errorf("create integration cell: %w", err)
	}
	return port.Cell{
		ID:         integID,
		Kind:       port.CellIntegration,
		Zone:       zone.Secure,
		Path:       dst,
		Branch:     targetBranch,
		BaseSHA:    baseSHA,
		HeadSHA:    baseSHA,
		RepoBacked: true,
	}, nil
}

// MergeIntoIntegration merges commitSHA into integ using --no-ff so the entire case integration
// or each task step remains cleanly revertible via `git revert -m 1 <sha>`.
func (p *GitWorktreeProvider) MergeIntoIntegration(ctx context.Context, integ port.Cell, commitSHA, message string) (string, error) {
	if !integ.RepoBacked {
		return "", ErrNotRepoBackedCell
	}
	if strings.TrimSpace(message) == "" {
		message = "nerv: integrate " + commitSHA
	}
	_, err := p.git(ctx, integ.Path,
		"-c", "user.name=NERV Integrator",
		"-c", "user.email=nerv@local.invalid",
		"merge", "--no-ff", "-m", message, commitSHA,
	)
	if err != nil {
		_, _ = p.git(ctx, integ.Path, "merge", "--abort")
		return "", fmt.Errorf("%w: %v", ErrMergeConflict, err)
	}
	return p.git(ctx, integ.Path, "rev-parse", "HEAD")
}

// CheckFastForward verifies without modifying any refs that commitSHA is a fast-forward descendant
// of refs/heads/<targetBranch> and (when checked out) that repoRoot has a clean working tree,
// returning the current branch tip SHA for 2-phase Polyrepo coordination.
func (p *GitWorktreeProvider) CheckFastForward(ctx context.Context, targetBranch, commitSHA string) (string, error) {
	ref := "refs/heads/" + targetBranch
	currSHA, err := p.git(ctx, p.repoRoot, "rev-parse", "--verify", ref)
	if err != nil {
		return "", err
	}
	if _, err := p.git(ctx, p.repoRoot, "merge-base", "--is-ancestor", currSHA, commitSHA); err != nil {
		return "", fmt.Errorf("%w: %s is not ancestor of %s", ErrBranchFastForward, currSHA, commitSHA)
	}
	checkedOut, _ := p.git(ctx, p.repoRoot, "symbolic-ref", "-q", "HEAD")
	if checkedOut == ref {
		status, err := p.git(ctx, p.repoRoot, "status", "--porcelain")
		if err != nil {
			return "", err
		}
		if strings.TrimSpace(status) != "" {
			return "", ErrDirtyWorkingTree
		}
	}
	return currSHA, nil
}

// ResetBranch atomically rewinds refs/heads/<targetBranch> from expectedCurrentSHA back to restoreSHA
// as a compensating rollback when a later repository fails in a Polyrepo integration.
// When targetBranch is checked out, ResetBranch verifies a clean working tree and uses `reset --keep`
// (NEVER `reset --hard`) so concurrent uncommitted user edits can never be destroyed!
func (p *GitWorktreeProvider) ResetBranch(ctx context.Context, targetBranch, expectedCurrentSHA, restoreSHA string) error {
	ref := "refs/heads/" + targetBranch
	checkedOut, _ := p.git(ctx, p.repoRoot, "symbolic-ref", "-q", "HEAD")
	if checkedOut == ref {
		currSHA, err := p.git(ctx, p.repoRoot, "rev-parse", "--verify", ref)
		if err != nil {
			return err
		}
		if expectedCurrentSHA != "" && currSHA != expectedCurrentSHA {
			return fmt.Errorf("%w: branch %s moved to %s before rollback", ErrBranchFastForward, targetBranch, currSHA)
		}
		status, err := p.git(ctx, p.repoRoot, "status", "--porcelain")
		if err != nil {
			return err
		}
		if strings.TrimSpace(status) != "" {
			return fmt.Errorf("%w: refusing rollback on checked-out branch %s with uncommitted edits", ErrDirtyWorkingTree, targetBranch)
		}
		_, err = p.git(ctx, p.repoRoot, "reset", "--keep", restoreSHA)
		return err
	}
	_, err := p.git(ctx, p.repoRoot, "update-ref", ref, restoreSHA, expectedCurrentSHA)
	return err
}

// AdvanceBranch atomically advances refs/heads/<targetBranch> to commitSHA ONLY if commitSHA is a
// descendant of the current branch tip (preserving compare-and-swap fast-forward safety).
func (p *GitWorktreeProvider) AdvanceBranch(ctx context.Context, targetBranch, commitSHA string) error {
	currSHA, err := p.CheckFastForward(ctx, targetBranch, commitSHA)
	if err != nil {
		return err
	}
	ref := "refs/heads/" + targetBranch
	checkedOut, _ := p.git(ctx, p.repoRoot, "symbolic-ref", "-q", "HEAD")
	if checkedOut == ref {
		_, err = p.git(ctx, p.repoRoot, "merge", "--ff-only", commitSHA)
		return err
	}
	_, err = p.git(ctx, p.repoRoot, "update-ref", ref, commitSHA, currSHA)
	return err
}

// TreeHash computes a deterministic SHA-256 digest over all regular files and symlinks in dir
// (excluding .git metadata) to enforce read-only Consult integrity (ARCHITECTURE.md §6).
func (p *GitWorktreeProvider) TreeHash(_ context.Context, dir string) (string, error) {
	var rels []string
	err := filepath.WalkDir(dir, func(path string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if d.Name() == ".git" {
			if d.IsDir() {
				return filepath.SkipDir
			}
			return nil
		}
		if d.IsDir() {
			return nil
		}
		rel, err := filepath.Rel(dir, path)
		if err != nil {
			return err
		}
		rels = append(rels, filepath.ToSlash(rel))
		return nil
	})
	if err != nil {
		return "", err
	}
	sort.Strings(rels)

	h := sha256.New()
	for _, rel := range rels {
		full := filepath.Join(dir, filepath.FromSlash(rel))
		info, err := os.Lstat(full)
		if err != nil {
			return "", err
		}
		fmt.Fprintf(h, "file:%s:mode:%o\n", rel, info.Mode()&fs.ModePerm)
		if info.Mode()&os.ModeSymlink != 0 {
			target, err := os.Readlink(full)
			if err != nil {
				return "", err
			}
			fmt.Fprintf(h, "symlink:%s\n", target)
			continue
		}
		f, err := os.Open(full)
		if err != nil {
			return "", err
		}
		if _, err := io.Copy(h, f); err != nil {
			f.Close()
			return "", err
		}
		f.Close()
		h.Write([]byte{'\n'})
	}
	return hex.EncodeToString(h.Sum(nil)), nil
}

// PruneCaseCheckpoints deletes temporary `refs/nerv/checkpoints/<caseID>-*` refs once a Case closes
// so completed cases never accumulate unbounded git refs over long-lived repository history.
func (p *GitWorktreeProvider) PruneCaseCheckpoints(ctx context.Context, caseID string) error {
	prefix := "refs/nerv/checkpoints/" + sanitizeToken(caseID) + "-"
	out, err := p.git(ctx, p.repoRoot, "for-each-ref", "--format=%(refname)", prefix)
	if err != nil || strings.TrimSpace(out) == "" {
		return err
	}
	for _, ref := range strings.Split(out, "\n") {
		r := strings.TrimSpace(ref)
		if strings.HasPrefix(r, prefix) {
			_, _ = p.git(ctx, p.repoRoot, "update-ref", "-d", r)
		}
	}
	return nil
}

// ReleaseCaseWorktree removes completed/pushed case worktrees cleanly (even when
// untracked build artifacts remain) while keeping uncommitted tracked edits and
// unintegrated, unpushed local commits recoverable.
func (p *GitWorktreeProvider) ReleaseCaseWorktree(ctx context.Context, c port.Cell) error {
	if !c.RepoBacked || c.Kind != port.CellWork || !strings.HasPrefix(c.Branch, "nerv/work/") {
		return errors.New("not a case worktree")
	}
	branchHead, _ := p.git(ctx, p.repoRoot, "rev-parse", "--verify", "refs/heads/"+c.Branch)
	branchHead = strings.TrimSpace(branchHead)

	// Refuse to destroy a worktree that still has uncommitted tracked/staged edits
	// unless its branch HEAD was already pushed to a remote PR branch.
	pushed := p.isBranchHeadPushed(c.Branch, branchHead)
	if !pushed && c.Path != "" {
		if trackedDirty, err := p.git(ctx, c.Path, "status", "--porcelain", "--untracked-files=no"); err == nil && strings.TrimSpace(trackedDirty) != "" {
			return fmt.Errorf("worktree %s has uncommitted tracked changes; keeping recoverable", c.Path)
		}
	}

	// Use --force so untracked build outputs (e.g. Gradle build/, GWT artifacts) never
	// leave orphaned worktree directories behind.
	if c.Path != "" {
		if _, err := p.git(ctx, p.repoRoot, "worktree", "remove", "--force", c.Path); err != nil {
			_ = os.RemoveAll(c.Path)
		}
	}
	_, _ = p.git(ctx, p.repoRoot, "worktree", "prune")

	// Drop the temporary nerv/work/* branch when its commits are already safely preserved
	// (pushed to remote PR, merged into HEAD, or unchanged from BaseSHA). Otherwise keep
	// the unintegrated checkpoint branch recoverable for the operator.
	if branchHead == "" {
		return nil
	}
	mergedIntoHead := false
	if _, err := p.git(ctx, p.repoRoot, "merge-base", "--is-ancestor", branchHead, "HEAD"); err == nil {
		mergedIntoHead = true
	}
	noNewCommits := strings.TrimSpace(c.BaseSHA) != "" && branchHead == strings.TrimSpace(c.BaseSHA)
	if pushed || mergedIntoHead || noNewCommits {
		p.clearPushedBranch(c.Branch)
		_, err := p.git(ctx, p.repoRoot, "branch", "-D", c.Branch)
		return err
	}
	return nil
}

func (p *GitWorktreeProvider) recordPushedBranch(branch, sha string) {
	if strings.TrimSpace(branch) == "" || strings.TrimSpace(sha) == "" {
		return
	}
	p.pushedMu.Lock()
	defer p.pushedMu.Unlock()
	if p.pushedBranchSHAs == nil {
		p.pushedBranchSHAs = make(map[string]string)
	}
	p.pushedBranchSHAs[branch] = strings.TrimSpace(sha)
}

func (p *GitWorktreeProvider) isBranchHeadPushed(branch, sha string) bool {
	if strings.TrimSpace(branch) == "" || strings.TrimSpace(sha) == "" {
		return false
	}
	p.pushedMu.Lock()
	defer p.pushedMu.Unlock()
	return p.pushedBranchSHAs != nil && p.pushedBranchSHAs[branch] == strings.TrimSpace(sha)
}

func (p *GitWorktreeProvider) clearPushedBranch(branch string) {
	p.pushedMu.Lock()
	defer p.pushedMu.Unlock()
	delete(p.pushedBranchSHAs, branch)
}

// PruneCaseWorkBranches prunes stale git worktree metadata and removes any leftover
// non-checked-out `nerv/work/<caseID>-*` branches for a completed or archived case.
func (p *GitWorktreeProvider) PruneCaseWorkBranches(ctx context.Context, caseID string) error {
	_, _ = p.git(ctx, p.repoRoot, "worktree", "prune")
	cleanID := sanitizeToken(caseID)
	if cleanID == "" {
		return nil
	}
	out, err := p.git(ctx, p.repoRoot, "for-each-ref", "--format=%(refname:short)", "refs/heads/nerv/work/")
	if err != nil || strings.TrimSpace(out) == "" {
		return err
	}
	for _, line := range strings.Split(out, "\n") {
		br := strings.TrimSpace(line)
		if strings.HasPrefix(br, "nerv/work/"+cleanID+"-") {
			_, _ = p.git(ctx, p.repoRoot, "branch", "-D", br)
		}
	}
	return nil
}

// RemoteRepoSlug parses `git remote get-url origin` into a normalized `owner/repo` (or `group/project`) slug.
func (p *GitWorktreeProvider) RemoteRepoSlug(ctx context.Context, _ string) (string, error) {
	raw, err := p.git(ctx, p.repoRoot, "remote", "get-url", "origin")
	if err != nil {
		return "", err
	}
	return normalizeGitRemoteSlug(raw), nil
}

func normalizeGitRemoteSlug(raw string) string {
	s := strings.TrimSpace(raw)
	if s == "" {
		return ""
	}
	// SCP-style SSH URL: git@github.com:owner/repo.git
	if !strings.Contains(s, "://") {
		if idx := strings.Index(s, ":"); idx > 0 {
			s = s[idx+1:]
		}
	} else if u, err := url.Parse(s); err == nil {
		s = u.Path
	}
	s = strings.TrimPrefix(s, "/")
	s = strings.TrimSuffix(s, "/")
	s = strings.TrimSuffix(s, ".git")
	return strings.TrimSpace(s)
}

// PushWorkBranch pushes a committed Work Cell SHA to `origin/refs/heads/<remoteBranch>` outside
// the agent sandbox. When pushing over HTTPS with a connector token, credentials are passed via
// an ephemeral `http.extraHeader` (never written to `.git/config`) and scrubbed from errors.
func (p *GitWorktreeProvider) PushWorkBranch(ctx context.Context, c port.Cell, remoteBranch, token string) error {
	if !c.RepoBacked || strings.TrimSpace(c.HeadSHA) == "" {
		return ErrNotRepoBackedCell
	}
	remoteBranch = strings.TrimSpace(remoteBranch)
	if remoteBranch == "" || !strings.HasPrefix(remoteBranch, "nerv/") || strings.ContainsAny(remoteBranch, " \t\n\r~^:?*[\\") || strings.Contains(remoteBranch, "..") {
		return fmt.Errorf("refusing to push invalid or non-nerv remote branch %q", remoteBranch)
	}
	remoteURL, err := p.git(ctx, p.repoRoot, "remote", "get-url", "origin")
	if err != nil {
		return fmt.Errorf("resolve origin remote: %w", err)
	}
	args := []string{}
	tok := strings.TrimSpace(token)
	var extraSecrets []string
	if tok != "" && (strings.HasPrefix(strings.ToLower(remoteURL), "https://") || strings.HasPrefix(strings.ToLower(remoteURL), "http://")) {
		b64 := base64.StdEncoding.EncodeToString([]byte("x-access-token:" + tok))
		args = append(args, "-c", "http.extraHeader=AUTHORIZATION: basic "+b64)
		extraSecrets = append(extraSecrets, tok, b64)
	}
	args = append(args, "push", "--force", "origin", c.HeadSHA+":refs/heads/"+remoteBranch)
	if _, err := p.git(ctx, p.repoRoot, args...); err != nil {
		msg := err.Error()
		if len(extraSecrets) > 0 {
			msg = zone.RedactSecrets(msg, extraSecrets...)
		}
		return errors.New(msg)
	}
	p.recordPushedBranch(c.Branch, c.HeadSHA)
	return nil
}

// Cleanup removes an ephemeral cell worktree (and temporary work branch if applicable) or scratch directory.
func (p *GitWorktreeProvider) Cleanup(ctx context.Context, c port.Cell) error {
	if c.Path == "" {
		return nil
	}
	if c.RepoBacked {
		_, _ = p.git(ctx, p.repoRoot, "worktree", "remove", "--force", c.Path)
		_, _ = p.git(ctx, p.repoRoot, "worktree", "prune")
		if c.Kind == port.CellWork && strings.HasPrefix(c.Branch, "nerv/work/") {
			_, _ = p.git(ctx, p.repoRoot, "branch", "-D", c.Branch)
		}
	}
	return os.RemoveAll(c.Path)
}

func (p *GitWorktreeProvider) git(ctx context.Context, dir string, args ...string) (string, error) {
	cmd := exec.CommandContext(ctx, "git", args...)
	cmd.Dir = dir
	var out, stderr bytes.Buffer
	cmd.Stdout = &out
	cmd.Stderr = &stderr
	if err := cmd.Run(); err != nil {
		return "", fmt.Errorf("git %s: %w (%s)", strings.Join(args, " "), err, strings.TrimSpace(stderr.String()))
	}
	return strings.TrimSpace(out.String()), nil
}

func copyDirSnapshot(src, dst string) error {
	if err := os.MkdirAll(dst, 0o700); err != nil {
		return err
	}
	return filepath.WalkDir(src, func(path string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		rel, err := filepath.Rel(src, path)
		if err != nil || rel == "." {
			return err
		}
		info, err := os.Lstat(path)
		if err != nil {
			return err
		}
		// SECURITY INVARIANT: never follow symlinks during cell/scratch snapshotting so an agent
		// cannot plant a symlink pointing outside the Cell (e.g. /etc or host ~/.ssh) to exfiltrate files.
		if info.Mode()&os.ModeSymlink != 0 {
			return fmt.Errorf("%w: %s", ErrSymlinkEscape, rel)
		}
		target := filepath.Join(dst, rel)
		if d.IsDir() {
			return os.MkdirAll(target, 0o700)
		}
		in, err := os.Open(path)
		if err != nil {
			return err
		}
		defer in.Close()
		out, err := os.OpenFile(target, os.O_CREATE|os.O_WRONLY|os.O_TRUNC, 0o600)
		if err != nil {
			return err
		}
		if _, err := io.Copy(out, in); err != nil {
			out.Close()
			return err
		}
		return out.Close()
	})
}

func sanitizeToken(s string) string {
	var b strings.Builder
	for _, r := range s {
		if (r >= 'a' && r <= 'z') || (r >= 'A' && r <= 'Z') || (r >= '0' && r <= '9') || r == '-' || r == '_' {
			b.WriteRune(r)
		} else {
			b.WriteByte('_')
		}
	}
	return b.String()
}
