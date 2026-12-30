//go:build !nerv_minimal

package main

import (
	"flag"

	"github.com/sayaya1090/nerv/internal/adapter/documentapproval"
	"github.com/sayaya1090/nerv/internal/app"
	"github.com/sayaya1090/nerv/internal/port"
)

func init() {
	documentSource = func(flags *flag.FlagSet) packageSource {
		return packageSource{
			build: func(svc *app.Service) port.BuiltinPackage {
				return documentapproval.Package(svc.ListGenericStages)
			},
			legacyWorkspaces: flags.String("document-approval-workspaces", "", "comma-separated secure workspaces approved for the document package (requires separate activation)"),
		}
	}
}
