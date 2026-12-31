// Package sdk contains the standalone developer project inputs.
package sdk

import "embed"

//go:embed plugin/host.go plugin/ui.js plugin/test-host.cjs example/*
var Files embed.FS
