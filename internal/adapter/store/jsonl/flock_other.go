//go:build !unix

package jsonl

import (
	"os"

	"github.com/sayaya1090/nerv/internal/port"
)

func withExclusiveFileLock(_ string, fn func() error) error {
	return fn()
}

// Do not fall back to an unlocked settings rewrite. A stale lock after an
// interrupted writer must be inspected before it can be removed.
func withFeatureLock(path string, fn func() error) error {
	f, err := os.OpenFile(path+".exclusive", os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0600)
	if os.IsExist(err) {
		return port.ErrSettingsConflict
	}
	if err != nil {
		return err
	}
	defer os.Remove(f.Name())
	defer f.Close()
	return fn()
}
