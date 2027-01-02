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

type outputCallbackKey struct{}

// WithOutputCallback attaches a streaming public output callback to ctx so
// managed/isolated delegate paths can forward sanitized output and tool events.
func WithOutputCallback(ctx context.Context, fn func(string)) context.Context {
	if fn == nil {
		return ctx
	}
	return context.WithValue(ctx, outputCallbackKey{}, fn)
}

// OutputCallbackFrom retrieves the streaming output callback from ctx, if any.
func OutputCallbackFrom(ctx context.Context) func(string) {
	fn, _ := ctx.Value(outputCallbackKey{}).(func(string))
	return fn
}
