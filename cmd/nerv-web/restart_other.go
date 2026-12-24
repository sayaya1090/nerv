//go:build windows

package main

import (
	"fmt"
	"os"
)

var exitAfterRestartFailureFunc = os.Exit

// restartUpdatedBinary exits with a non-zero temporary-failure code (75) on Windows where
// POSIX in-place exec is unavailable, so service managers configured with on-failure recovery
// respawn the updated binary rather than treating exit 0 as an intentional stop.
func restartUpdatedBinary(_ string) {
	fmt.Fprintln(os.Stderr, "nerv-web: exiting with status 75 so service supervisor restarts updated binary")
	exitAfterRestartFailureFunc(75)
}
