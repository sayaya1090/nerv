//go:build !windows

package main

import (
	"fmt"
	"os"
	"syscall"
)

var (
	execSelfFunc                = syscall.Exec
	exitAfterRestartFailureFunc = os.Exit
)

// reexecSelf replaces the current process image in-place (preserving PID) with the newly
// swapped binary. Because PID is preserved, systemd (including Restart=no / Restart=on-failure),
// launchd (even without KeepAlive), containers (PID 1), and standalone shells all keep the
// service alive without treating the upgrade restart as a clean exit(0) shutdown.
func reexecSelf(startupExe string) error {
	exe, err := resolveReexecExecutable(startupExe, os.Executable, os.Stat)
	if err != nil {
		return err
	}
	fmt.Fprintf(os.Stderr, "nerv-web: re-executing updated binary in-place (%s)\n", exe)
	return execSelfFunc(exe, os.Args, os.Environ())
}

// restartUpdatedBinary performs an in-place exec on Unix. If exec fails, it exits with a
// non-zero status code so service supervisors configured with Restart=on-failure can recover.
func restartUpdatedBinary(startupExe string) {
	if err := reexecSelf(startupExe); err != nil {
		fmt.Fprintf(os.Stderr, "nerv-web: in-place re-exec failed: %v\n", err)
		exitAfterRestartFailureFunc(1)
	}
}
