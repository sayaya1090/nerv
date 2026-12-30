package web

import (
	"github.com/sayaya1090/nerv/internal/app"
	"github.com/sayaya1090/nerv/internal/core/caseflow"
	"github.com/sayaya1090/nerv/internal/core/ledger"
	"github.com/sayaya1090/nerv/internal/core/zone"
)

type outputStatus struct {
	CaseID       string           `json:"case_id"`
	RunID        string           `json:"run_id"`
	Zone         zone.Zone        `json:"zone"`
	Status       app.OutputStatus `json:"status"`
	CreatedAt    string           `json:"created_at"`
	Headline     string           `json:"headline,omitempty"`
	RuntimeError string           `json:"runtime_error,omitempty"`
}

// Dashboard decisions come from the scoped inbox. Keep timing and failure
// signals, without case forms, approval details or workspace-wide issues.
type dashboardRow struct {
	ID                 string                       `json:"case_id"`
	Goal               string                       `json:"goal"`
	State              caseflow.HillState           `json:"state"`
	Zone               zone.Zone                    `json:"zone"`
	WorkspaceID        string                       `json:"workspace_id,omitempty"`
	AssignedSeat       string                       `json:"assigned_seat,omitempty"`
	Aborted            bool                         `json:"aborted,omitempty"`
	Archived           bool                         `json:"archived,omitempty"`
	Queued             bool                         `json:"queued,omitempty"`
	Progress           app.CaseProgress             `json:"progress"`
	Dashboard          *app.CaseDashboard           `json:"dashboard,omitempty"`
	VerificationTarget *caseflow.VerificationTarget `json:"verification_target,omitempty"`
	ActiveRuns         []app.ActiveRunInfo          `json:"active_runs,omitempty"`
	OutputStatuses     []outputStatus               `json:"output_statuses,omitempty"`
}

// Retain the latest completion and subsequent failures for streak calculations.
// The full output, request and report stay on the detail endpoint.
func (s *Server) dashboardOutputStatuses(c *caseflow.Case, z zone.Zone, evs []ledger.Event, ownActiveRuns []app.ActiveRunInfo) []outputStatus {
	var statuses []outputStatus
	var tasks map[string]bool
	if z == zone.Open {
		for _, ev := range evs {
			if ev.Type == ledger.PactDrafted || ev.Type == ledger.PactRevised {
				if _, p := pactFromLedgerEvent(ev); p != nil {
					tasks = openVisibleTaskIDs(p)
				}
			}
		}
	}
	for _, out := range s.svc.CaseAgentOutputsForLoaded(c, z, ownActiveRuns) {
		if out.Zone != z || (tasks != nil && out.TaskID != "" && !tasks[out.TaskID] && out.Mode != "peer") {
			continue
		}
		item := outputStatus{CaseID: c.ID, RunID: out.RunID, Zone: out.Zone, Status: out.Status, CreatedAt: out.CreatedAt}
		switch out.Status {
		case app.OutputStatusFailed, app.OutputStatusInterrupted, app.OutputStatusIncomplete:
			item.Headline, item.RuntimeError = out.Headline, out.RuntimeError
		default:
			statuses = nil
		}
		statuses = append(statuses, item)
	}

	return statuses
}
