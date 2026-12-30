package app

import (
	"context"
	"encoding/json"

	"github.com/sayaya1090/nerv/internal/core/caseflow"
	"github.com/sayaya1090/nerv/internal/core/delivery"
	"github.com/sayaya1090/nerv/internal/core/ledger"
	"github.com/sayaya1090/nerv/internal/core/zone"
)

// Reference from bd7234e4, retained only for differential tests and benchmarks.
func (s *Service) replayAllDecisions(ctx context.Context) (map[string]delivery.VerifiedDecision, error) {
	resolved, _, err := s.collectCaseResolvedDecisions(ctx)
	if err != nil {
		return nil, err
	}

	// Scan global ledgers to replay global release decisions and mark decisions already consumed
	// by deployed/rolled-back releases or waived milestones.
	// If a milestone that previously consumed a waive decision later transitions away from `waived`
	// (e.g. `waived -> failed`), permanently revoke that waive decision so it can NEVER be reused!
	activeWaiveByTarget := make(map[string]string)
	globalPending := make(map[string]caseflow.DecisionItem)
	for _, z := range []zone.Zone{zone.Open, zone.Secure} {
		evs, err := s.store.ReadGlobal(ctx, zone.Secure, z, 0)
		if err != nil {
			return nil, err
		}
		for _, ev := range evs {
			switch ev.Type {
			case ledger.DecisionRequested, ledger.DecisionResolved:
				if z == zone.Secure {
					applyGlobalDecisionReplay(ev, globalPending, resolved)
				}
			case ledger.ReleaseTestUpdated, ledger.ReleasePlanned, ledger.ReleaseDeployed, ledger.ReleaseRolledBack:
				var r delivery.Release
				if json.Unmarshal(ev.Data, &r) == nil {
					s.applyReleaseDecisionReplay(ev.Type, r, resolved, activeWaiveByTarget)
				}
			}
		}
	}
	return resolved, nil
}
