//go:build windows

package app

import "os/exec"

func setDetachedProcAttr(_ *exec.Cmd) {}
