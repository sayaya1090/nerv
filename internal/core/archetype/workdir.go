package archetype

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
)

// ResolveStartDir resolves a seat's repository-relative working directory within this checkout.
func ResolveStartDir(root, relative string) (string, error) {
	relative = strings.TrimSpace(relative)
	if relative == "" || relative == "." {
		return root, nil
	}
	if root == "" || !filepath.IsLocal(relative) || strings.Contains(relative, "\\") || strings.ContainsRune(relative, 0) {
		return "", errors.New("start_dir must be relative to the repository")
	}
	for _, part := range strings.Split(relative, "/") {
		if part == ".." {
			return "", errors.New("start_dir cannot contain ..")
		}
	}
	base, err := filepath.EvalSymlinks(root)
	if err != nil {
		return "", err
	}
	dir, err := filepath.EvalSymlinks(filepath.Join(base, relative))
	if err != nil {
		return "", fmt.Errorf("start_dir %q: %w", relative, err)
	}
	rel, err := filepath.Rel(base, dir)
	if err != nil || !filepath.IsLocal(rel) {
		return "", errors.New("start_dir resolves outside workspace")
	}
	info, err := os.Stat(dir)
	if err != nil {
		return "", err
	}
	if !info.IsDir() {
		return "", errors.New("start_dir must be a directory")
	}
	return dir, nil
}
