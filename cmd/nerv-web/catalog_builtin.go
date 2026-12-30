//go:build !nerv_minimal

package main

import (
	"errors"
	"github.com/sayaya1090/nerv/internal/adapter/documentapproval"
	"github.com/sayaya1090/nerv/internal/adapter/features"
	"github.com/sayaya1090/nerv/internal/app"
	"github.com/sayaya1090/nerv/internal/core/capability"
	"github.com/sayaya1090/nerv/internal/port"
)

func hostCapabilities() (*capability.Registry, error) {
	return features.Builtins()
}

func hostPackages(svc *app.Service, managed bool, documents string) ([]port.BuiltinPackage, error) {
	if !managed && documents == "" {
		return nil, nil
	}
	if managed && documents != "" {
		return nil, errors.New("conflicting package installation modes")
	}
	p := documentapproval.Package(svc.ListGenericStages)
	p.Managed = managed
	return []port.BuiltinPackage{p}, nil
}
