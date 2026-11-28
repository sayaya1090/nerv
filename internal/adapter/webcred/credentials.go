// Package webcred publishes web credentials in a coordinator-owned directory.
// The per-state symlink preserves the operator-facing token file location.
package webcred

import (
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"syscall"
)

func Directory() string {
	return filepath.Join("/tmp", fmt.Sprintf("nerv-web-credentials-%d", os.Getuid()))
}

func Publish(state, manager, viewer string) error {
	dir := Directory()
	if err := os.Mkdir(dir, 0700); err != nil && !os.IsExist(err) {
		return err
	}
	info, err := os.Lstat(dir)
	if err != nil {
		return err
	}
	if !info.IsDir() || info.Mode().Perm() != 0700 || int(info.Sys().(*syscall.Stat_t).Uid) != os.Getuid() {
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
	dest := filepath.Join(dir, fmt.Sprintf("%x.json", sha256.Sum256([]byte(real))))
	f, err := os.CreateTemp(dir, "session-")
	if err != nil {
		return err
	}
	defer os.Remove(f.Name())
	err = json.NewEncoder(f).Encode(map[string]string{"secure_token": manager, "open_token": viewer})
	closeErr := f.Close()
	if err != nil {
		return err
	}
	if closeErr != nil {
		return closeErr
	}
	if err = os.Rename(f.Name(), dest); err != nil {
		return err
	}
	link := filepath.Join(real, "web-session.token")
	if current, err := os.Readlink(link); err == nil && current == dest {
		return nil
	}
	temp, err := os.MkdirTemp(real, ".web-session-")
	if err != nil {
		return err
	}
	defer os.RemoveAll(temp)
	staged := filepath.Join(temp, "token")
	if err = os.Symlink(dest, staged); err != nil {
		return err
	}
	return os.Rename(staged, link)
}
