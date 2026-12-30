//go:build !nerv_minimal

package main

import (
	"flag"

	"github.com/sayaya1090/nerv/internal/adapter/features"
	"github.com/sayaya1090/nerv/internal/app"
	"github.com/sayaya1090/nerv/internal/core/capability"
	"github.com/sayaya1090/nerv/internal/port"
)

func hostCapabilities() (*capability.Registry, error) {
	return features.Builtins()
}

var documentSource func(*flag.FlagSet) packageSource

func hostPackageSources(flags *flag.FlagSet) []packageSource {
	var sources []packageSource
	if documentSource != nil {
		sources = append(sources, documentSource(flags))
	}
	for _, factory := range features.ModuleFactories() {
		sources = append(sources, packageSource{build: func(svc *app.Service) port.BuiltinPackage {
			return factory(svc)
		}})
	}
	return sources
}
