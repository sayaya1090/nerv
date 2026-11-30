package cell

import (
	"context"
	"crypto/sha256"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"syscall"

	"github.com/sayaya1090/nerv/internal/core/zone"
	"github.com/sayaya1090/nerv/internal/port"
)

// AcquireSessionCell keeps one detached worktree per seat and conversation.
// Hold the lease through commit/integration so a parallel turn cannot mix edits.
func (p *GitWorktreeProvider) AcquireSessionCell(ctx context.Context, repo, seat, session, base string, forCase bool) (port.Cell, func(), error) {
	id := fmt.Sprintf("session-%x", sha256.Sum256([]byte(repo+"\x00"+seat+"\x00"+session)))
	dir := filepath.Join(p.cellsRoot, "secure", "sessions", id)
	if err := os.MkdirAll(filepath.Dir(dir), 0700); err != nil {
		return port.Cell{}, nil, err
	}
	lock, err := os.OpenFile(dir+".lock", os.O_CREATE|os.O_RDWR, 0600)
	if err != nil {
		return port.Cell{}, nil, err
	}
	if err = syscall.Flock(int(lock.Fd()), syscall.LOCK_EX|syscall.LOCK_NB); err != nil {
		lock.Close()
		return port.Cell{}, nil, fmt.Errorf("session workspace is busy: %w", err)
	}
	release := func() { lock.Close() }
	failed := func(err error) (port.Cell, func(), error) { release(); return port.Cell{}, nil, err }
	if base == "" {
		base = "HEAD"
	}
	sha, err := p.git(ctx, p.repoRoot, "rev-parse", "--verify", "--end-of-options", base+"^{commit}")
	if err != nil {
		return failed(err)
	}
	if _, err = os.Lstat(dir); os.IsNotExist(err) {
		if _, err = p.git(ctx, p.repoRoot, "worktree", "add", "--detach", dir, sha); err != nil {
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

func (m *MultiRepoProvider) AcquireSessionCell(ctx context.Context, repo, seat, session, base string, forCase bool) (port.Cell, func(), error) {
	p, id, err := m.ForRepo(repo)
	if err != nil {
		return port.Cell{}, nil, err
	}
	return p.AcquireSessionCell(ctx, id, seat, session, base, forCase)
}
