package port

import (
	"context"

	"github.com/sayaya1090/nerv/internal/core/ledger"
	"github.com/sayaya1090/nerv/internal/core/zone"
)

// LedgerCursor is scoped to one store and stream. A zero generation requests a
// full snapshot. A changed generation returns all events, never just the tail.
type LedgerCursor struct {
	Generation uint64
	Seq        int64
}

// DeltaLedger validates continuity as well as the previous stream identity.
// Implementations must reject incomplete records and non-contiguous sequences.
type DeltaLedger interface {
	ReadCaseDelta(context.Context, string, LedgerCursor) ([]ledger.Event, LedgerCursor, error)
	ReadGlobalDelta(context.Context, zone.Zone, zone.Zone, LedgerCursor) ([]ledger.Event, LedgerCursor, error)
}
