package port

import (
	"context"
	"encoding/json"

	"github.com/sayaya1090/nerv/internal/core/capability"
)

// PackageScopes keeps installation independent of execution and ownership.
// A node-only binding never receives a workspace selector.
type PackageScopes struct {
	Installation string `json:"installation"`
	Execution    string `json:"execution"`
	Settings     string `json:"settings"`
	Data         string `json:"data"`
}

// BuiltinPackage binds trusted compiled code, never paths to load from a client.
// Read receives only the authenticated scope. It must be read-only.
type BuiltinPackage struct {
	Provider      string // bound by the host, never taken from request parameters
	Managed       bool   // explicit lifecycle management, independent of legacy host grants
	Feature       capability.Descriptor
	CommandPath   string
	Route         string
	Scopes        PackageScopes
	DataVersion   int
	FallbackTitle string
	BundleVersion string
	BundleJS      string
	Read          func(context.Context, FeatureScope) (json.RawMessage, error)
}
