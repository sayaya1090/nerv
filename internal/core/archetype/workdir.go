package archetype

import (
	"errors"
	"path/filepath"
	"strings"
)

// NormalizeStartDir validates a seat's repository-relative working directory within this checkout.
func NormalizeStartDir(root, relative string) (string, error) {
	relative = strings.TrimSpace(relative)
	if relative == "" || relative == "." {
		return "", nil
	}
	if root == "" || !filepath.IsLocal(relative) || strings.Contains(relative, "\\") || strings.ContainsRune(relative, 0) {
		return "", errors.New("start_dir must be relative to the repository")
	}
	for _, part := range strings.Split(relative, "/") {
		if part == ".." {
			return "", errors.New("start_dir cannot contain ..")
		}
	}
	return filepath.Clean(relative), nil
}

// ValidateStartDirBoundary compares canonical paths after symlink resolution.
func ValidateStartDirBoundary(base, dir string) error {
	rel, err := filepath.Rel(base, dir)
	if err != nil || !filepath.IsLocal(rel) {
		return errors.New("start_dir resolves outside workspace")
	}
	return nil
}
