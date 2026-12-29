package port

import (
	"context"
	"strings"

	"github.com/sayaya1090/nerv/internal/core/delivery"
)

type branchBindingKey struct{}
type branchBinding struct {
	repo, head, base string
	valid            bool
}

// WithReleaseBranch binds one operation to the ledger snapshot. Even an
// invalid or direct plan shadows the fallback for legacy unscoped callers.
func WithReleaseBranch(ctx context.Context, r delivery.Release, repo string) context.Context {
	return context.WithValue(ctx, branchBindingKey{}, branchBinding{repo, r.ReleaseBranch, r.EffectiveBaseBranch(), r.ReleaseBranch != "" && r.CheckBranchBinding(repo) == nil})
}

func ReleaseBranchAllowed(ctx context.Context, repo, head, base string) bool {
	if b, ok := ctx.Value(branchBindingKey{}).(branchBinding); ok {
		return b.valid && b.repo == repo && b.head == head && b.base == base
	}
	return strings.HasPrefix(head, "release/") && delivery.ValidReleasePair(head, base)
}

func PeerBranchAllowed(ctx context.Context, repo, head string) bool {
	base := "main"
	if b, ok := ctx.Value(branchBindingKey{}).(branchBinding); ok {
		base = b.base
	}
	return ReleaseBranchAllowed(ctx, repo, head, base)
}
