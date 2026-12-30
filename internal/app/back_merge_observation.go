package app

import (
	"context"
	"fmt"
	"time"

	"github.com/sayaya1090/nerv/internal/core/delivery"
	"github.com/sayaya1090/nerv/internal/port"
)

// History is updated in the same CAS as the reservation and receipt. Polling
// cannot replace the final verdict of a completed workflow.
func recordBackRun(r *delivery.Release, m delivery.BackMergeMilestone) {
	if m.Attempt < 1 {
		return
	}
	if m.Attempt > r.BackMerge.Attempt {
		r.BackMergeRuns = append(r.BackMergeRuns, delivery.BackMergeRun{Attempt: m.Attempt, Purpose: m.Purpose, Requested: m.Updated, HeadSHA: m.HeadSHA, BaseSHA: m.BaseSHA})
	}
	if len(r.BackMergeRuns) == 0 {
		return
	}
	run := &r.BackMergeRuns[len(r.BackMergeRuns)-1]
	if run.Attempt != m.Attempt || run.Completed != 0 {
		return
	}
	run.DispatchActor, run.RetryBy = m.DispatchActor, m.RetryBy
	run.Actor, run.TriggeringActor, run.ReportSkipped = m.Actor, m.TriggeringActor, m.ReportSkipped
	run.Result, run.RunURL, run.JobURL = m.Status, m.RunURL, m.JobURL
	if !m.Pending || m.Status == "verifying" {
		if m.Outcome != "" {
			run.Result = m.Outcome
		}
		run.Completed = m.Updated
		if run.Purpose == "prepare" {
			run.HeadSHA, run.BaseSHA = m.HeadSHA, m.BaseSHA
		}
	}
}

func observeBackPR(ctx context.Context, conn port.ExternalConnector, id string, m *delivery.BackMergeMilestone) {
	reader, ok := conn.(port.BackMergeReader)
	m.Status = "ci_unknown"
	m.CIURL = ""
	if !ok {
		return
	}
	ctx, cancel := context.WithTimeout(ctx, 20*time.Second)
	defer cancel()
	o, err := reader.InspectBackMerge(ctx, id, *m)
	if err != nil || ctx.Err() != nil {
		return
	}
	if m.PRNumber == 0 && o.Status == "pr_absent" && o.PRNumber == 0 {
		m.Status = "pr_absent"
		return
	}
	if m.PRNumber != 0 && o.PRNumber != m.PRNumber {
		m.Status = "binding_error"
		return
	}
	if o.Status == "binding_error" {
		m.Status = o.Status
		return
	}
	if o.PRNumber <= 0 || !delivery.ValidCommitRevision(o.HeadSHA) || !delivery.ValidCommitRevision(o.BaseSHA) {
		return
	}
	if m.PRNumber == 0 {
		m.PRNumber = o.PRNumber
		m.Origin = "reuse"
	}
	changed := m.HeadSHA != "" && m.BaseSHA != "" && (m.HeadSHA != o.HeadSHA || m.BaseSHA != o.BaseSHA)
	m.HeadSHA, m.BaseSHA, m.CIURL = o.HeadSHA, o.BaseSHA, o.CIURL
	switch o.Status {
	case "merged":
		if delivery.ValidCommitRevision(o.MergeSHA) {
			m.MergeSHA = o.MergeSHA
			m.Status, m.Pending = "verifying", true
			// A closed event alone is never proof of inclusion on the base.
			proof := *m
			proof.Status = "merged"
			if backConfirmed(ctx, conn, proof) {
				m.Status, m.Pending = "merged", false
			}
		}
	case "ready":
		if changed {
			m.Status = "changed"
			return
		}
		if o.CIURL != "" {
			m.Status = "ready"
		}
	case "checking", "changed", "ci_running", "ci_missing", "ci_failed", "approval", "protected", "behind", "conflict", "candidate_missing", "closed":
		m.Status = o.Status
	}
	m.PRURL = fmt.Sprintf("https://github.com/%s/pull/%d", m.Repo, m.PRNumber)
}
