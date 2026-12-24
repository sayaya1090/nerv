//go:build windows

package main

// isManagedByServiceSupervisor reports true on Windows so graceful exit delegates restart
// to the Windows service manager / supervisor.
func isManagedByServiceSupervisor() bool {
	return true
}

func reexecSelf() error {
	return nil
}
