package app

import (
	"context"
	"encoding/json"
	"strings"
	"testing"

	"github.com/sayaya1090/nerv/internal/adapter/store/jsonl"
	"github.com/sayaya1090/nerv/internal/core/delivery"
	"github.com/sayaya1090/nerv/internal/core/ledger"
	"github.com/sayaya1090/nerv/internal/core/zone"
	"github.com/sayaya1090/nerv/internal/port"
)

func (f *actionFake) InspectBackMerge(ctx context.Context, id string, m delivery.BackMergeMilestone) (port.BackMergeObservation, error) {
	status := f.status
	if status == "" {
		status = "ready"
	}
	return port.BackMergeObservation{PRNumber: m.PRNumber, Status: status, HeadSHA: f.head, BaseSHA: strings.Repeat("b", 40), CIURL: "https://github.com/" + m.Repo + "/actions/runs/33"}, f.observeErr
}

type lostBackAction struct {
	actionFake
	requests []delivery.BackMergeMilestone
}

func (f *lostBackAction) DispatchBackMerge(_ context.Context, _ string, m delivery.BackMergeMilestone) (int64, error) {
	f.requests = append(f.requests, m)
	return 0, context.DeadlineExceeded
}

func (f *lostBackAction) ObserveBackMerge(ctx context.Context, m delivery.BackMergeMilestone) (delivery.BackMergeMilestone, error) {
	if m.RunID != 0 || m.Attempt != len(f.requests) || m.Intent != f.requests[0].Intent {
		return m, port.ErrLedgerSeqConflict
	}
	m.RunID = int64(m.Attempt)
	return f.actionFake.ObserveBackMerge(ctx, m)
}

func TestBackMergeLostResponseAndPolling(t *testing.T) {
	ctx := t.Context()
	dir := t.TempDir()
	f := &lostBackAction{}
	f.head = strings.Repeat("a", 40)
	f.name, f.target, f.allowPush = "gh", "sayaya1090/nerv", true
	restart := func() *Service {
		store, err := jsonl.New(dir)
		if err != nil {
			t.Fatal(err)
		}
		return NewService(store, nil).WithDeploymentTier("hybrid-zones").WithConnectors(map[string]port.ExternalConnector{"gh": f})
	}
	r := delivery.Release{Zone: zone.Secure, ReleaseID: "REL-LOST", TargetRepoID: "nerv", ReleaseBranch: "release/v1", State: delivery.ReleaseBackMerging, Deployment: delivery.DeploymentPlan{Connector: "gh", CandidateSHA: f.head}}
	r.BackMerge = newBackMerge(r)
	raw, _ := json.Marshal(r)
	if err := restart().appendGlobalIfSeq(ctx, r.Zone, 0, ledger.Event{Type: ledger.ReleaseDeployed, Zone: r.Zone, Data: raw}); err != nil {
		t.Fatal(err)
	}
	tick := func(status string) delivery.Release {
		t.Helper()
		s := restart()
		rels, err := s.ListReleases(ctx, r.Zone)
		if err != nil {
			t.Fatal(err)
		}
		current := rels[r.ReleaseID]
		current.BackMerge.RetryAt = 0
		if _, err = s.storeBackGate(ctx, readBackMergeRelease(t, s, r), *current.BackMerge, false); err != nil {
			t.Fatal(err)
		}
		f.status = status
		if err = s.ReconcileBackMerges(ctx); err != nil {
			t.Fatal(err)
		}
		return readBackMergeRelease(t, s, r)
	}
	first := tick("")
	if !first.BackMerge.Pending || len(f.requests) != 1 {
		t.Fatal(first.BackMerge)
	}
	f.observeErr = port.ErrBackMergeRunAbsent
	tick("")
	f.observeErr = nil
	tick("ci_missing")
	for _, status := range []string{"ci_running", "ci_running", "approval", "approval", "protected"} {
		if got := tick(status); got.BackMerge.Status != status || len(f.requests) != 1 || got.BackMerge.Failures != 0 {
			t.Fatal(got.BackMerge)
		}
	}
	f.head = strings.Repeat("d", 40)
	if got := tick("ready"); got.BackMerge.Status != "changed" || len(f.requests) != 1 {
		t.Fatal(got.BackMerge)
	}
	next := tick("ready")
	if len(f.requests) != 2 || f.requests[1].HeadSHA != f.head || f.requests[1].PRNumber != 1058 || f.requests[1].BaseSHA != strings.Repeat("b", 40) || !next.BackMerge.Pending {
		t.Fatal(next.BackMerge)
	}
	f.reflected = true
	done := tick("merged")
	if len(f.requests) != 2 || done.State != delivery.ReleaseReleased || len(done.BackMergeRuns) != 2 {
		t.Fatal(done.BackMerge)
	}
}

func readBackMergeRelease(t *testing.T, s *Service, r delivery.Release) delivery.Release {
	t.Helper()
	rels, err := s.ListReleases(t.Context(), r.Zone)
	if err != nil {
		t.Fatal(err)
	}
	return rels[r.ReleaseID]
}

func TestBackMergeFailureRetryIsNotPolling(t *testing.T) {
	ctx := t.Context()
	st, err := jsonl.New(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	f := &actionFake{head: strings.Repeat("a", 40), status: "run_failed"}
	f.name, f.target, f.allowPush = "gh", "sayaya1090/nerv", true
	s := NewService(st, nil).WithDeploymentTier("hybrid-zones").WithConnectors(map[string]port.ExternalConnector{"gh": f})
	r := delivery.Release{Zone: zone.Secure, ReleaseID: "REL-RETRY", TargetRepoID: "nerv", ReleaseBranch: "release/v1", State: delivery.ReleaseBackMerging, Deployment: delivery.DeploymentPlan{Connector: "gh", CandidateSHA: f.head}}
	r.BackMerge = newBackMerge(r)
	raw, _ := json.Marshal(r)
	if err := s.appendGlobalIfSeq(ctx, r.Zone, 0, ledger.Event{Type: ledger.ReleaseDeployed, Zone: r.Zone, Data: raw}); err != nil {
		t.Fatal(err)
	}
	step := func(force bool) delivery.Release {
		if err := s.stepBackMerge(ctx, readBackMergeRelease(t, s, r), force); err != nil {
			t.Fatal(err)
		}
		return readBackMergeRelease(t, s, r)
	}
	step(true)
	failed := step(true)
	if failed.BackMerge.Failures != 1 || failed.BackMergeRuns[0].Result != "run_failed" || failed.BackMergeRuns[0].Completed == 0 {
		t.Fatal(failed.BackMerge)
	}
	f.status = "ready"
	step(false)
	if f.dispatch != 1 {
		t.Fatal("retry before deadline")
	}
	f.status = "approval"
	wait := step(true)
	if wait.BackMerge.Status != "approval" || f.dispatch != 1 || wait.BackMergeRuns[0].Result != "run_failed" {
		t.Fatal(wait.BackMerge)
	}
	f.status = "ready"
	if got := step(true); f.dispatch != 2 || got.BackMerge.Purpose != "merge" {
		t.Fatal(got.BackMerge)
	}
}
