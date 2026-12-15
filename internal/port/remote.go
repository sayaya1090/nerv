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

// RemoteSubmitResult reports the immediate receipt from the remote node after
// synchronously submitting a handoff request.
type RemoteSubmitResult struct {
	Status string
	Result string
	Failed bool
}

// RemoteSubmitter is an optional extension of RemotePeers that performs synchronous
// initial handoff submission and receipt verification before background result polling.
type RemoteSubmitter interface {
	Submit(ctx context.Context, node string, task RemoteRequest) (RemoteSubmitResult, error)
}

// RemoteHandoffContext carries caller metadata and lifecycle callbacks when a remote node
// executes an approved incoming handoff as a dedicated read-only Case.
type RemoteHandoffContext struct {
	Node          string
	WorkspaceHint string
	OnCaseCreated func(caseID string)
}

type remoteHandoffCtxKey struct{}

func WithRemoteHandoffContext(ctx context.Context, meta RemoteHandoffContext) context.Context {
	return context.WithValue(ctx, remoteHandoffCtxKey{}, meta)
}

func WithRemoteHandoffWorkspaceHint(ctx context.Context, workspaceID string) context.Context {
	cur := RemoteHandoffContextFrom(ctx)
	cur.WorkspaceHint = workspaceID
	return context.WithValue(ctx, remoteHandoffCtxKey{}, cur)
}

func RemoteHandoffContextFrom(ctx context.Context) RemoteHandoffContext {
	if ctx == nil {
		return RemoteHandoffContext{}
	}
	meta, _ := ctx.Value(remoteHandoffCtxKey{}).(RemoteHandoffContext)
	return meta
}
