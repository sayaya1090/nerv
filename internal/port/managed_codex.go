package port

import (
	"context"

	"github.com/sayaya1090/nerv/internal/core/zone"
)

// ManagedBinding contains no login material. Zone is fixed by the coordinator.
type ManagedBinding struct {
	Workspace string `json:"workspace_id"`
	Seat      string `json:"seat_id"`
	Profile   string `json:"profile"`
	Model     string `json:"model"`
}
type ManagedStatus struct {
	Status string `json:"status"`
	URL    string `json:"verification_url,omitempty"`
	Code   string `json:"user_code,omitempty"`
}
type ManagedCodex interface {
	Control(context.Context, ManagedBinding, string, zone.EndpointProfile) (ManagedStatus, error)
	Research(context.Context, ManagedBinding, zone.EndpointProfile, string, func() error) (RunOutput, error)
}
