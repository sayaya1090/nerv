package app

import (
	"context"
	"errors"
	"time"

	"github.com/sayaya1090/nerv/internal/port"
)

// executeWorkAttempt executes exactly one attempt. The caller owns its durable
// ID and domain state. Never replay a turn inside the same attempt.
func executeWorkAttempt[T any](ctx context.Context, call func(context.Context) (T, error)) (T, error) {
	if err := ctx.Err(); err != nil {
		var zero T
		return zero, err
	}
	result, err := call(ctx)
	if err == nil {
		err = ctx.Err()
	}
	return result, err
}

func workInterrupted(ctx context.Context, err error) bool {
	return ctx.Err() != nil || errors.Is(err, context.Canceled) || errors.Is(err, context.DeadlineExceeded)
}

// Only retry errors with an explicit transient signal. Never infer retryability
// from an incomplete verdict, a quota warning or an arbitrary report string.
func waitTransientRetry(ctx context.Context, err error, attempt int) bool {
	if attempt >= 1 || workInterrupted(ctx, err) {
		return false
	}
	var temporary interface{ Temporary() bool }
	if !errors.Is(err, port.ErrSeatWorkspaceBusy) && !(errors.As(err, &temporary) && temporary.Temporary()) {
		return false
	}
	timer := time.NewTimer(500 * time.Millisecond)
	defer timer.Stop()
	select {
	case <-ctx.Done():
		return false
	case <-timer.C:
		return ctx.Err() == nil
	}
}
