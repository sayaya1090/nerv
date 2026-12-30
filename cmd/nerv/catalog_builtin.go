//go:build !nerv_minimal

package main

import (
	"github.com/sayaya1090/nerv/internal/adapter/features"
	"github.com/sayaya1090/nerv/internal/core/capability"
)

func hostCapabilities() (*capability.Registry, error) {
	return features.Builtins()
}
