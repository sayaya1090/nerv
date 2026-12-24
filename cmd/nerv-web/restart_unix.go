//go:build !windows

package main

import (
	"os"
	"syscall"
)

// isManagedByServiceSupervisor reports whether nerv-web is running under launchd or systemd,
// where exiting cleanly lets the service manager immediately respawn the replaced binary.
func isManagedByServiceSupervisor() bool {
	if os.Getenv("INVOCATION_ID") != "" || os.Getenv("NOTIFY_SOCKET") != "" {
		return true
	}
	if os.Getenv("XPC_SERVICE_NAME") != "" && os.Getenv("XPC_SERVICE_NAME") != "0" {
		return true
	}
	return os.Getppid() == 1
}

// reexecSelf replaces the current standalone process image with the newly swapped binary.
func reexecSelf() error {
	exe, err := os.Executable()
	if err != nil {
		return err
	}
	return syscall.Exec(exe, os.Args, os.Environ())
}
