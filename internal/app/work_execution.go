package app

import (
	"context"
	"errors"
	"slices"
	"time"

	"github.com/sayaya1090/nerv/internal/core/archetype"
	"github.com/sayaya1090/nerv/internal/core/workspace"
	"github.com/sayaya1090/nerv/internal/core/zone"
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

// Internal scheduler calls have no caller scope. An authenticated scope must
// match the stored owner before a decision or an execution record is changed.
func authorizeWork(ctx context.Context, ws, caseID string) error {
	if scope, ok := mcpCallerScopeFrom(ctx); ok {
		if !scope.Role.CanOperate() || (scope.WorkspaceID != "" && scope.WorkspaceID != ws) ||
			(scope.Role != zone.RoleNodeAdmin && scope.WorkspaceID == "" && ws != "") ||
			(scope.CaseID != "" && scope.CaseID != caseID) {
			return zone.ErrZoneReadDenied
		}
	}
	return nil
}

// Recheck the persisted binding at dispatch. No workspace catalog means
// standalone mode, where legacy workspace labels are still accepted.
func (s *Service) prepareWorkSeat(ws string, z zone.Zone, seat archetype.Seat) error {
	if !z.Valid() || seat.Zone != z {
		return zone.ErrZoneWriteDownDenied
	}
	if err := s.checkZoneAllowedByTier(z); err != nil {
		return err
	}
	if ws != "" && s.HasWorkspaces() {
		w, ok := s.Workspace(ws)
		if !ok || !slices.Contains(w.Seats, seat.SeatID) {
			return zone.ErrZoneReadDenied
		}
	}
	return nil
}

func (s *Service) workSession(ctx context.Context, ws string, seat archetype.Seat) string {
	if ws != "" {
		return workspace.SeatSessionID(ws, seat.SeatID)
	}
	return s.PreferredSeatSessionForSeat(ctx, seat)
}

// Bind active history to the exact seat and session used by the adapter.
func (s *Service) registerWorkTurn(ctx context.Context, st archetype.Seat, session string, info ActiveRunInfo) (context.Context, func()) {
	info.SeatID, info.SessionID = st.SeatID, session
	info.Delegate, info.Model = st.Delegate, st.Model
	info.Zone = st.Zone
	return s.registerActiveRun(ctx, info)
}
