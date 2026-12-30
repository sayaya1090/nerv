//go:build unix

package jsonl

import (
	"os"
	"syscall"
)

func withExclusiveFileLock(lockPath string, fn func() error) error {
	lf, err := os.OpenFile(lockPath, os.O_CREATE|os.O_RDWR, 0o600)
	if err != nil {
		return err
	}
	defer lf.Close()

	if err := syscall.Flock(int(lf.Fd()), syscall.LOCK_EX); err != nil {
		return err
	}
	defer func() {
		_ = syscall.Flock(int(lf.Fd()), syscall.LOCK_UN)
	}()
	return fn()
}

func withFeatureLock(path string, fn func() error) error { return withExclusiveFileLock(path, fn) }
