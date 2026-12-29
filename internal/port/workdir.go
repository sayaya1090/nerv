package port

import (
	"errors"
	"fmt"
	"path/filepath"

	"github.com/sayaya1090/nerv/internal/core/archetype"
)

type WorkdirFS interface {
	Canonical(path string) (string, error)
	IsDir(path string) (bool, error)
}

// ResolveStartDir inspects the actual checkout on each call, including at launch.
func ResolveStartDir(fs WorkdirFS, root, relative string) (string, error) {
	relative, err := archetype.NormalizeStartDir(root, relative)
	if err != nil {
		return "", err
	}
	if relative == "" {
		return root, nil
	}
	if fs == nil {
		return "", errors.New("start_dir filesystem unavailable")
	}
	base, err := fs.Canonical(root)
	if err != nil {
		return "", err
	}
	dir, err := fs.Canonical(filepath.Join(base, relative))
	if err != nil {
		return "", fmt.Errorf("start_dir %q: %w", relative, err)
	}
	if err := archetype.ValidateStartDirBoundary(base, dir); err != nil {
		return "", err
	}
	isDir, err := fs.IsDir(dir)
	if err != nil {
		return "", err
	}
	if !isDir {
		return "", errors.New("start_dir must be a directory")
	}
	return dir, nil
}
