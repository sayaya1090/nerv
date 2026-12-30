//go:build darwin

package jsonl

import (
	"os"
	"syscall"
)

// A rewrite can preserve the size, inode and even restore the old mtime.
func sameChangeTime(a, b os.FileInfo) bool {
	x, ok := a.Sys().(*syscall.Stat_t)
	y, valid := b.Sys().(*syscall.Stat_t)
	return ok && valid && x.Ctimespec == y.Ctimespec
}
