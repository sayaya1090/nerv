package port

import (
	"context"
	"errors"

	"github.com/sayaya1090/nerv/internal/core/capability"
	"github.com/sayaya1090/nerv/internal/core/zone"
)

type FeatureScope struct {
	Node      string    `json:"node"`
	Zone      zone.Zone `json:"zone"`
	Workspace string    `json:"workspace"`
}

type ProviderSettings struct {
	Revision uint64            `json:"revision"`
	Options  map[string]string `json:"options,omitempty"`
}

// The active provider set selects an independent configuration profile.
// Approval and user credentials never enter this record.
type FeatureSettings struct {
	CommandPath string                      `json:"command_path,omitempty"`
	DataVersion int                         `json:"data_version,omitempty"`
	Version     string                      `json:"version"`
	Revision    uint64                      `json:"revision"`
	Selection   capability.Selection        `json:"selection"`
	Profiles    map[string]ProviderSettings `json:"profiles"`
}

type SettingsSnapshot struct {
	Schema        int                        `json:"schema"`
	Scope         FeatureScope               `json:"scope"`
	PluginData    []byte                     `json:"plugin_data,omitempty"`
	PackagePolicy []byte                     `json:"package_policy,omitempty"`
	Generation    uint64                     `json:"generation"`
	Features      map[string]FeatureSettings `json:"features"`
}

var ErrSettingsConflict = errors.New("settings revision changed")
var ErrSettingsUnavailable = errors.New("settings unavailable")

type FeatureSettingsStore interface {
	ReadFeatures(context.Context, FeatureScope) (SettingsSnapshot, error)
	CommitFeatures(context.Context, SettingsSnapshot) error
}
