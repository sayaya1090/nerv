package delegate

import (
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
)

// Use the existing writable sandbox mount. Resident workers are bound to a workdir.
func verificationEnv(tmp, work string, cacheEnv []string) ([]string, error) {
	tmp = evalOrAbs(tmp)
	if work != "" {
		rel, err := filepath.Rel(evalOrAbs(work), tmp)
		if err != nil || filepath.IsLocal(rel) {
			return nil, errors.New("verification space must be outside the worktree")
		}
	}
	dir := filepath.Join(tmp, "verify")
	mod := filepath.Join(dir, "mod")
	for _, p := range []string{dir, filepath.Join(dir, "base"), mod} {
		if err := os.Mkdir(p, 0700); err != nil {
			return nil, err
		}
	}
	env := []string{"NERV_VERIFY_DIR=" + dir, "NERV_VERIFY_GOMODCACHE=" + mod}
	// Preserve the secure zone's read-only offline cache when available.
	for _, kv := range cacheEnv {
		if strings.HasPrefix(kv, "GOMODCACHE=") {
			return env, nil
		}
	}
	return append(env, "GOMODCACHE="+mod), nil
}

// Go extracts modules into read-only directories. Retry with owner permissions
// on directories only. WalkDir skips links and Root confines chmod to this run.
func removeWorkerTemp(tmp string) error {
	if err := os.RemoveAll(tmp); err == nil {
		return nil
	}
	root, err := os.OpenRoot(tmp)
	if err != nil {
		return err
	}
	defer root.Close()
	err = fs.WalkDir(root.FS(), ".", func(name string, entry fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if entry.IsDir() {
			return root.Chmod(name, 0700)
		}
		return nil
	})
	if err != nil {
		return err
	}
	return os.RemoveAll(tmp)
}
