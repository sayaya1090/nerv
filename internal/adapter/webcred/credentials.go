// Package webcred publishes web credentials in a coordinator-owned directory.
// The per-state symlink preserves the operator-facing token file location.
package webcred

import (
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"syscall"
)

// Directory returns a 0700 user-owned credential vault outside global /tmp whenever possible
// ($NERV_WEB_CRED_DIR -> $XDG_RUNTIME_DIR/nerv-web-credentials -> ~/.nerv/run/web-credentials),
// preventing both OS periodic /tmp cleaners from deleting active tokens and local-UID /tmp squat DoS.
func Directory() string {
	if custom := strings.TrimSpace(os.Getenv("NERV_WEB_CRED_DIR")); custom != "" {
		if abs, err := filepath.Abs(custom); err == nil {
			_ = os.MkdirAll(abs, 0o700)
			return abs
		}
	}
	if xdg := strings.TrimSpace(os.Getenv("XDG_RUNTIME_DIR")); filepath.IsAbs(xdg) {
		if info, err := os.Lstat(xdg); err == nil && info.IsDir() && int(info.Sys().(*syscall.Stat_t).Uid) == os.Getuid() {
			dir := filepath.Join(xdg, "nerv-web-credentials")
			_ = os.MkdirAll(dir, 0o700)
			return dir
		}
	}
	if home, err := os.UserHomeDir(); err == nil && strings.TrimSpace(home) != "" {
		dir := filepath.Join(home, ".nerv", "run", "web-credentials")
		_ = os.MkdirAll(dir, 0o700)
		return dir
	}
	return filepath.Join(os.TempDir(), fmt.Sprintf("nerv-web-credentials-%d", os.Getuid()))
}

// Publish atomically writes separate 0600 credential files for manager (`web-session.token`) and
// open-only viewer (`web-open.token`) inside Directory() and updates symlinks under state.
func Publish(state, manager, viewer string) error {
	dir := Directory()
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return err
	}
	_ = os.Chmod(dir, 0o700)
	info, err := os.Lstat(dir)
	if err != nil {
		return err
	}
	if !info.IsDir() || info.Mode().Perm() != 0o700 || int(info.Sys().(*syscall.Stat_t).Uid) != os.Getuid() {
		return fmt.Errorf("unsafe credential directory %s", dir)
	}
	real, err := filepath.EvalSymlinks(state)
	if err != nil {
		return err
	}
	real, err = filepath.Abs(real)
	if err != nil {
		return err
	}
	sum := sha256.Sum256([]byte(real))
	secDest := filepath.Join(dir, fmt.Sprintf("%x.secure.json", sum))
	openDest := filepath.Join(dir, fmt.Sprintf("%x.open.json", sum))

	if err := writeAtomicJSON(dir, secDest, map[string]string{"secure_token": manager}); err != nil {
		return err
	}
	if err := writeAtomicJSON(dir, openDest, map[string]string{"open_token": viewer}); err != nil {
		return err
	}
	if err := atomicSymlink(real, filepath.Join(real, "web-session.token"), secDest); err != nil {
		return err
	}
	return atomicSymlink(real, filepath.Join(real, "web-open.token"), openDest)
}

func writeAtomicJSON(dir, dest string, payload map[string]string) error {
	f, err := os.CreateTemp(dir, "session-")
	if err != nil {
		return err
	}
	defer os.Remove(f.Name())
	if err := f.Chmod(0o600); err != nil {
		_ = f.Close()
		return err
	}
	err = json.NewEncoder(f).Encode(payload)
	closeErr := f.Close()
	if err != nil {
		return err
	}
	if closeErr != nil {
		return closeErr
	}
	return os.Rename(f.Name(), dest)
}

func atomicSymlink(realState, link, dest string) error {
	if current, err := os.Readlink(link); err == nil && current == dest {
		return nil
	}
	temp, err := os.MkdirTemp(realState, ".web-session-")
	if err != nil {
		return err
	}
	defer os.RemoveAll(temp)
	staged := filepath.Join(temp, "token")
	if err := os.Symlink(dest, staged); err != nil {
		return err
	}
	return os.Rename(staged, link)
}
