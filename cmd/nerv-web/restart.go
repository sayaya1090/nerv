package main

import (
	"os"
	"strings"
)

// resolveReexecExecutable determines the binary path to exec after an in-place upgrade.
// AtomicReplaceBinary renames the running binary to "<path>.prev" and moves the new binary
// into "<path>". On Linux, os.Executable() (/proc/self/exe) after rename resolves to the
// moved ".prev" or " (deleted)" path, so we prefer the original startup executable path
// captured before replacement whenever it exists on disk.
func resolveReexecExecutable(startupExe string, currentExeFn func() (string, error), statFn func(string) (os.FileInfo, error)) (string, error) {
	if statFn == nil {
		statFn = os.Stat
	}
	if currentExeFn == nil {
		currentExeFn = os.Executable
	}
	if clean := strings.TrimSpace(startupExe); clean != "" {
		if _, err := statFn(clean); err == nil {
			return clean, nil
		}
	}
	cur, err := currentExeFn()
	if err != nil {
		return "", err
	}
	cur = strings.TrimSpace(cur)
	if trimmed, ok := strings.CutSuffix(cur, " (deleted)"); ok && trimmed != "" {
		if _, statErr := statFn(trimmed); statErr == nil {
			return trimmed, nil
		}
		cur = trimmed
	}
	if base, ok := strings.CutSuffix(cur, ".prev"); ok && base != "" {
		if _, statErr := statFn(base); statErr == nil {
			return base, nil
		}
	}
	return cur, nil
}
