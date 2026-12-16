package cell

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"syscall"

	"github.com/sayaya1090/nerv/internal/core/zone"
	"github.com/sayaya1090/nerv/internal/port"
)

// AcquireSessionCell pins one worktree per repository and seat. The preferred session
// supplies the original on-disk path when upgrading existing deployments.
// Hold the lease through commit/integration so a parallel turn cannot mix edits.
func (p *GitWorktreeProvider) AcquireSessionCell(ctx context.Context, repo, seat, session, base string, forCase bool) (port.Cell, func(), error) {
	return p.AcquireSeatWorkspace(ctx, repo, seat, base, forCase, func() string { return session })
}

func (p *GitWorktreeProvider) AcquireSeatWorkspace(ctx context.Context, repo, seat, base string, forCase bool, preferred func() string) (port.Cell, func(), error) {
	parent := filepath.Join(p.cellsRoot, "secure", "sessions")
	if err := os.MkdirAll(parent, 0700); err != nil {
		return port.Cell{}, nil, err
	}
	binding := filepath.Join(parent, fmt.Sprintf("seat-%x", sha256.Sum256([]byte(repo+"\x00"+seat))))
	// Publish the legacy checkout's basename atomically. Once pinned, a new
	// conversation needs no session discovery to find the existing workspace.
	id, err := os.Readlink(binding)
	if os.IsNotExist(err) {
		candidate := fmt.Sprintf("session-%x", sha256.Sum256([]byte(repo+"\x00"+seat+"\x00"+preferred())))
		if e := os.Symlink(candidate, binding); e != nil && !os.IsExist(e) {
			return port.Cell{}, nil, e
		}
		id, err = os.Readlink(binding)
	}
	if err != nil {
		return port.Cell{}, nil, err
	}
	hash, err := hex.DecodeString(strings.TrimPrefix(id, "session-"))
	if err != nil || len(hash) != sha256.Size || !strings.HasPrefix(id, "session-") {
		return port.Cell{}, nil, fmt.Errorf("invalid seat workspace binding")
	}
	dir := filepath.Join(parent, id)
	lock, err := os.OpenFile(dir+".lock", os.O_CREATE|os.O_RDWR, 0600)
	if err != nil {
		return port.Cell{}, nil, err
	}
	if err = syscall.Flock(int(lock.Fd()), syscall.LOCK_EX|syscall.LOCK_NB); err != nil {
		lock.Close()
		if errors.Is(err, syscall.EWOULDBLOCK) {
			return port.Cell{}, nil, fmt.Errorf("%w: %w", port.ErrSeatWorkspaceBusy, err)
		}
		return port.Cell{}, nil, err
	}
	var releaseOnce sync.Once
	release := func() {
		releaseOnce.Do(func() {
			// Explicitly unlock before closing so a sibling goroutine's concurrent fork/exec
			// cannot keep the kernel flock alive across lock.Close() before O_CLOEXEC runs.
			_ = syscall.Flock(int(lock.Fd()), syscall.LOCK_UN)
			_ = lock.Close()
		})
	}
	failed := func(err error) (port.Cell, func(), error) { release(); return port.Cell{}, nil, err }
	if base == "" {
		base = "HEAD"
	}
	sha, err := p.git(ctx, p.repoRoot, "rev-parse", "--verify", "--end-of-options", base+"^{commit}")
	if err != nil {
		return failed(err)
	}
	if _, err = os.Lstat(dir); os.IsNotExist(err) {
		p.gitMu.Lock()
		_, err = p.git(ctx, p.repoRoot, "worktree", "add", "--detach", dir, sha)
		p.gitMu.Unlock()
		if err != nil {
			return failed(err)
		}
	} else if err != nil {
		return failed(err)
	}
	// Only adopt worktrees registered by the assigned repository.
	list, err := p.git(ctx, p.repoRoot, "worktree", "list", "--porcelain")
	if err != nil {
		return failed(err)
	}
	canonical, err := filepath.EvalSymlinks(dir)
	if err != nil {
		return failed(err)
	}
	if !strings.Contains("\n"+list+"\n", "\nworktree "+canonical+"\n") {
		return failed(fmt.Errorf("unregistered session worktree %s", dir))
	}
	if forCase {
		status, err := p.git(ctx, canonical, "status", "--porcelain")
		if err != nil {
			return failed(err)
		}
		if status != "" {
			return failed(fmt.Errorf("session worktree has pending changes; commit or resolve them before assigning a case"))
		}
		if _, err = p.git(ctx, canonical, "merge", "--ff-only", sha); err != nil {
			return failed(err)
		}
	}
	head, err := p.git(ctx, canonical, "rev-parse", "HEAD")
	if err != nil {
		return failed(err)
	}
	if forCase && head != sha {
		return failed(fmt.Errorf("session worktree contains commits outside target %s", base))
	}
	return port.Cell{ID: id, Kind: port.CellWork, RepoID: repo, Zone: zone.Secure, Path: canonical, BaseSHA: head, HeadSHA: head, RepoBacked: true}, release, nil
}

func (p *GitWorktreeProvider) RepositoryRoot(_ string) string { return p.repoRoot }
func (m *MultiRepoProvider) RepositoryRoot(id string) string {
	p, _, err := m.ForRepo(id)
	if err != nil {
		return ""
	}
	return p.repoRoot
}

func (m *MultiRepoProvider) AcquireSeatWorkspace(ctx context.Context, repo, seat, base string, forCase bool, preferred func() string) (port.Cell, func(), error) {
	p, id, err := m.ForRepo(repo)
	if err != nil {
		return port.Cell{}, nil, err
	}
	return p.AcquireSeatWorkspace(ctx, id, seat, base, forCase, preferred)
}
func (m *MultiRepoProvider) AcquireSessionCell(ctx context.Context, repo, seat, session, base string, forCase bool) (port.Cell, func(), error) {
	p, id, err := m.ForRepo(repo)
	if err != nil {
		return port.Cell{}, nil, err
	}
	return p.AcquireSessionCell(ctx, id, seat, session, base, forCase)
}
