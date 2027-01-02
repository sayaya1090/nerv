package app

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"syscall"
	"time"

	"github.com/sayaya1090/nerv/internal/core/delivery"
)

func branchKey(repo, branch string) string {
	return strings.ToLower(strings.TrimSpace(repo)) + "\x00" + strings.TrimSpace(branch)
}

// Tests and embedded stores without a state directory are process-local.
var transientBranches sync.Map

// Lock immutable file names, never unlink a lock inode. The kernel releases
// the descriptor on process exit. Multi-repository merges take keys in order.
func (s *Service) lockBranches(ctx context.Context, keys ...string) (func(), error) {
	ctx, cancel := context.WithTimeout(ctx, 30*time.Second)
	defer cancel()
	slices.Sort(keys)
	var held []func()
	unlock := sync.OnceFunc(func() {
		for i := len(held) - 1; i >= 0; i-- {
			held[i]()
		}
	})
	for _, key := range slices.Compact(keys) {
		release, err := s.lockBranch(ctx, key)
		if err != nil {
			unlock()
			return nil, fmt.Errorf("브랜치 잠금 실패 %q: %w", key, err)
		}
		held = append(held, release)
	}
	return unlock, nil
}

func (s *Service) lockBranch(ctx context.Context, key string) (func(), error) {
	if s.stateRoot == "" {
		v, _ := transientBranches.LoadOrStore(key, make(chan struct{}, 1))
		ch := v.(chan struct{})
		select {
		case <-ctx.Done():
			return nil, ctx.Err()
		case ch <- struct{}{}:
			if err := ctx.Err(); err != nil {
				<-ch
				return nil, err
			}
			return func() { <-ch }, nil
		}
	}
	dir := filepath.Join(s.stateRoot, "branch-locks")
	if err := os.MkdirAll(dir, 0700); err != nil {
		return nil, err
	}
	f, err := os.OpenFile(filepath.Join(dir, sha256Hex([]byte(key))+".lock"), os.O_CREATE|os.O_RDWR|syscall.O_NOFOLLOW, 0600)
	if err != nil {
		return nil, err
	}
	tick := time.NewTicker(25 * time.Millisecond)
	defer tick.Stop()
	for ctx.Err() == nil {
		err = syscall.Flock(int(f.Fd()), syscall.LOCK_EX|syscall.LOCK_NB)
		if err == nil {
			return func() { _ = syscall.Flock(int(f.Fd()), syscall.LOCK_UN); _ = f.Close() }, nil
		}
		if !errors.Is(err, syscall.EWOULDBLOCK) && !errors.Is(err, syscall.EINTR) {
			_ = f.Close()
			return nil, err
		}
		select {
		case <-ctx.Done():
		case <-tick.C:
		}
	}
	_ = f.Close()
	return nil, ctx.Err()
}

func (s *Service) candidateKey(ctx context.Context, r delivery.Release) string {
	repo := r.TargetRepoID
	if c := s.connectorsSnapshot()[r.Deployment.Connector]; c != nil {
		repo = c.Target()
	}
	if repo == "" {
		repo = r.ReleaseID
	}
	branch := firstNonEmptyString(r.EffectiveReleaseBranch(), r.BaseBranch)
	if branch == "" {
		branch = s.repoDefaultBranch(ctx, r.TargetRepoID, r.WorkspaceID, r.Zone)
	}
	return branchKey(repo, branch)
}
