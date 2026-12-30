//go:build nerv_minimal

package main

import (
	"flag"

	"github.com/sayaya1090/nerv/internal/core/capability"
)

func hostCapabilities() (*capability.Registry, error) {
	return new(capability.Registry), nil
}

func hostPackageSources(*flag.FlagSet) []packageSource { return nil }
