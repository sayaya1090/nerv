package port

import (
	"context"
	"encoding/json"
)

// PeerTools is bound by NERV to the case, seat and session of a single active turn.
type PeerTools func(context.Context, string, json.RawMessage) (any, error)
type peerToolsKey struct{}

func WithPeerTools(ctx context.Context, tools PeerTools) context.Context {
	return context.WithValue(ctx, peerToolsKey{}, tools)
}
func CasePeerTools(ctx context.Context) PeerTools {
	fn, _ := ctx.Value(peerToolsKey{}).(PeerTools)
	return fn
}
