package port

import (
	"context"
	"errors"

	"github.com/sayaya1090/nerv/internal/core/delivery"
)

// ErrBackMergeRunAbsent requires a successful lookup for a lost dispatch.
// Transport failures and a known run whose logs are inaccessible are not absence.
var ErrBackMergeRunAbsent = errors.New("back-merge dispatch not found")

// The caller reserves a unique attempt in the ledger before dispatch.
// Observing an attempt must never dispatch or mutate a PR.
type BackMergeActions interface {
	// Returns the authenticated connector login and a safe blocking status, if any.
	BackMergeActor(context.Context) (login, blocked string)
	DispatchBackMerge(context.Context, string, delivery.BackMergeMilestone) (int64, error)
	ObserveBackMerge(context.Context, delivery.BackMergeMilestone) (delivery.BackMergeMilestone, error)
}

// BackMergeCIVerifier verifies the latest PR workflow and required job on an
// exact head/base pair. Callers must recheck that pair before merging.
type BackMergeCIVerifier interface {
	VerifyBackMergeCI(context.Context, delivery.BackMergePolicy, GitHubPRDetail) error
}

// BackMergeReader returns only observed facts, never a replacement intent or execution receipt.
type BackMergeReader interface {
	InspectBackMerge(context.Context, string, delivery.BackMergeMilestone) (BackMergeObservation, error)
}
type BackMergeObservation struct {
	Status, HeadSHA, BaseSHA, MergeSHA, CIURL string
	PRNumber                                  int
}
