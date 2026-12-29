package workdir

import (
	"os"
	"path/filepath"
)

type Local struct{}

func (Local) Canonical(path string) (string, error) { return filepath.EvalSymlinks(path) }
func (Local) IsDir(path string) (bool, error) {
	info, err := os.Stat(path)
	if err != nil {
		return false, err
	}
	return info.IsDir(), nil
}
