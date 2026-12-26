package app

import (
	"encoding/json"
	"time"

	"github.com/sayaya1090/nerv/internal/core/caseflow"
	"github.com/sayaya1090/nerv/internal/core/ledger"
)

// CaseDashboard contains only timing and retry metadata for an already scoped case.
// Pending submissions can contain private reports and must not be serialized here.
type CaseDashboard struct {
	Held      bool              `json:"held,omitempty"`
	Checked   int               `json:"checked,omitempty"`
	Attempts  int               `json:"attempts,omitempty"`
	FirstAt   string            `json:"first_at,omitempty"`
	LastAt    string            `json:"last_at,omitempty"`
	Requested map[string]string `json:"requested,omitempty"`
}

func ProjectCaseDashboard(c *caseflow.Case, events []ledger.Event) *CaseDashboard {
	d := &CaseDashboard{Held: operatorHold(c, events) != ""}
	pending := pendingVerification(events)
	if pending != nil && c.VerificationTarget != nil && c.State != caseflow.Verified && c.State != caseflow.Closed {
		d.Checked = len(pending.Checklist)
	}
	for _, ev := range events {
		if ev.Zone != c.Zone || ev.TS.IsZero() {
			continue
		}
		at := ev.TS.UTC().Format(time.RFC3339Nano)
		switch ev.Type {
		case ledger.DecisionRequested:
			var item caseflow.DecisionItem
			if json.Unmarshal(ev.Data, &item) == nil {
				if decision, ok := c.Decisions[item.DecisionID]; ok && !decision.Resolved {
					if d.Requested == nil {
						d.Requested = map[string]string{}
					}
					d.Requested[item.DecisionID] = at
				}
			}
		case ledger.CaseRetryUpdated:
			if d.Checked == 0 {
				continue
			}
			var u retryUpdate
			if json.Unmarshal(ev.Data, &u) == nil && u.Pending != nil && u.Pending.Scope == pending.Scope && u.Pending.Reason == pending.Reason {
				if d.Attempts == 0 {
					d.FirstAt = at
				}
				d.Attempts++
				d.LastAt = at
			}
		case ledger.DecisionResolved:
			if d.Held {
				d.LastAt = at
			}
		}
	}
	if d.LastAt == "" && len(events) > 0 {
		d.LastAt = events[len(events)-1].TS.UTC().Format(time.RFC3339Nano)
	}
	return d
}
