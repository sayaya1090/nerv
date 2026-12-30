//go:build nerv_minimal

package main

import (
	"errors"
	"github.com/sayaya1090/nerv/internal/app"
	"github.com/sayaya1090/nerv/internal/port"

	"github.com/sayaya1090/nerv/internal/core/capability"
)

func hostCapabilities() (*capability.Registry, error) {
	return new(capability.Registry), nil
}

func hostPackages(svc *app.Service, managed bool, documents string) ([]port.BuiltinPackage, error) {
	if !managed && documents == "" {
		return nil, nil
	}
	return nil, errors.New("packages unavailable in minimal build")
}
