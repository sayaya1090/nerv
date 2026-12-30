//go:build !linux && !darwin

package jsonl

import (
	"os"
)

// A rewrite can preserve the size, inode and even restore the old mtime.
func sameChangeTime(a, b os.FileInfo) bool {
	// No portable ctime. Verify the prefix instead.
	return false
}
