//go:build !nerv_minimal

package main

import (
	"flag"

	"github.com/sayaya1090/nerv/internal/adapter/documentapproval"
	"github.com/sayaya1090/nerv/internal/adapter/features"
	"github.com/sayaya1090/nerv/internal/app"
	"github.com/sayaya1090/nerv/internal/core/capability"
	"github.com/sayaya1090/nerv/internal/port"
)

func hostCapabilities() (*capability.Registry, error) {
	return features.Builtins()
}

func hostPackageSources(flags *flag.FlagSet) []packageSource {
	sources := []packageSource{{
		build: func(svc *app.Service) port.BuiltinPackage {
			return documentapproval.Package(svc.ListGenericStages)
		},
		legacyWorkspaces: flags.String("document-approval-workspaces", "", "comma-separated secure workspaces approved for the document package (requires separate activation)"),
	}}
	for _, factory := range features.ModuleFactories() {
		sources = append(sources, packageSource{build: func(svc *app.Service) port.BuiltinPackage {
			return factory(svc)
		}})
	}
	return sources
}
