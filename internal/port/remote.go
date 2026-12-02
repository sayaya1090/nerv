package port

import (
	"context"
	"time"

	"github.com/sayaya1090/nerv/internal/core/zone"
)

type RemoteSeat struct{ Node, Seat, Role, Environment, Fingerprint string }
type RemoteRequest struct {
	Fingerprint string    `json:"-"`
	ID          string    `json:"id"`
	Parent      string    `json:"parent"`
	Seat        string    `json:"seat"`
	Project     string    `json:"project"`
	Zone        zone.Zone `json:"zone"`
	Request     string    `json:"request"`
	Expected    string    `json:"expected"`
	Expires     time.Time `json:"expires"`
}

type RemotePeers interface {
	RemoteSeats(zone.Zone, string) []RemoteSeat
	Collect(context.Context, string, RemoteRequest) (string, bool, error)
}
