package app

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
	"testing"
	"time"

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

type observedPR struct {
	*actionFake
	reads int
}

func (f *observedPR) InspectBackMerge(ctx context.Context, id string, m delivery.BackMergeMilestone) (port.BackMergeObservation, error) {
	f.reads++
	o, err := f.actionFake.InspectBackMerge(ctx, id, m)
	if o.Status == "merged" {
		o.MergeSHA = strings.Repeat("c", 40)
	}
	return o, err
}

func observeFixture(t *testing.T, status string, pending bool) (*Service, *observedPR, delivery.Release) {
	t.Helper()
	st, err := jsonl.New(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	f := &observedPR{actionFake: &actionFake{head: strings.Repeat("a", 40)}}
	f.name, f.target, f.allowPush = "gh", backRepo, true
	s := NewService(st, nil).WithDeploymentTier("hybrid-zones").WithConnectors(map[string]port.ExternalConnector{"gh": f})
	r := delivery.Release{Zone: zone.Secure, ReleaseID: "R", TargetRepoID: "nerv", ReleaseBranch: "release/v1", State: delivery.ReleaseBackMerging, Deployment: delivery.DeploymentPlan{Connector: "gh", CandidateSHA: f.head}}
	m := newBackMerge(r)
	m.Status, m.Pending, m.RetryAt = status, pending, time.Now().Unix()+300
	if status != "pending" {
		m.PRNumber, m.Attempt, m.HeadSHA, m.BaseSHA = 1058, 1, f.head, strings.Repeat("b", 40)
	}
	if pending {
		m.RunID = 77
	}
	r.BackMerge = m
	raw, _ := json.Marshal(r)
	if err := s.appendGlobalIfSeq(t.Context(), r.Zone, 0, ledger.Event{Type: ledger.ReleaseDeployed, Zone: r.Zone, Data: raw}); err != nil {
		t.Fatal(err)
	}
	return s, f, r
}

func TestBackMergeManualObservation(t *testing.T) {
	for _, status := range []string{"pending", "waiting", "behind", "ci_running", "running", "ready", "checking"} {
		t.Run(status, func(t *testing.T) {
			ctx := t.Context()
			s, f, r := observeFixture(t, status, status == "running")
			m := r.BackMerge
			f.status = "ready"
			if status == "pending" {
				f.status = "pr_absent"
			}
			if err := s.PollBackMergeActions(ctx); err != nil || f.reads != 0 || f.dispatch != 0 {
				t.Fatal("automatic poll ignored retry_at", err)
			}
			check := func(workspace, actor string, attempt int) (delivery.BackMergeMilestone, error) {
				return s.ObserveBackMerge(ctx, r.ReleaseID, workspace, m.Intent, m.Candidate, attempt, actor)
			}
			if _, err := check("other", "manager", m.Attempt); !errors.Is(err, ErrInvalidReleaseState) {
				t.Fatal("wrong workspace", err)
			}
			if _, err := check("", "", m.Attempt); !errors.Is(err, ErrInvalidReleaseState) {
				t.Fatal("missing actor", err)
			}
			if _, err := check("", "manager", m.Attempt+1); !errors.Is(err, ErrInvalidReleaseState) {
				t.Fatal("stale attempt", err)
			}
			if _, err := s.RetryBackMerge(ctx, r.ReleaseID, "", m.Intent, m.Candidate, m.Attempt, "manager"); !errors.Is(err, ErrInvalidReleaseState) {
				t.Fatal("retry accepted", err)
			}
			got, err := check("", "manager", m.Attempt)
			want := "ready"
			if status == "pending" {
				want = "pending"
			}
			if err != nil || got.Status != want || got.Attempt != m.Attempt || got.PendingRetryBy != "" || got.RetryBy != "" || f.dispatch != 0 || got.ObserveAfter <= time.Now().Unix() {
				t.Fatal(got, err)
			}
			if _, err = check("", "another", m.Attempt); !errors.Is(err, ErrBackMergeCooldown) || f.reads > 1 {
				t.Fatal("cooldown", err, f.reads)
			}
		})
	}
	for _, status := range []string{"run_failed", "actor_denied", "dispatch_absent", "paused", "report_skipped"} {
		s, f, r := observeFixture(t, status, false)
		if _, err := s.ObserveBackMerge(t.Context(), r.ReleaseID, "", r.BackMerge.Intent, f.head, 1, "manager"); !errors.Is(err, ErrInvalidReleaseState) || f.reads+f.dispatch != 0 {
			t.Fatal(status, err)
		}
	}
}

func TestBackMergeObserveCompletedRun(t *testing.T) {
	s, f, r := observeFixture(t, "running", true)
	f.status, f.reflected = "merged", true
	m, err := s.ObserveBackMerge(t.Context(), r.ReleaseID, "", r.BackMerge.Intent, f.head, 1, "manager")
	if err != nil || m.Status != "merged" || readBackMergeRelease(t, s, r).State != delivery.ReleaseReleased || f.dispatch != 0 {
		t.Fatal(m, err)
	}
}

func TestBackMergeShortPollAndWake(t *testing.T) {
	ctx := t.Context()
	s, f, r := observeFixture(t, "behind", false)
	f.status = "ci_running"
	for _, delay := range []int64{15, 30, 60, 60} {
		if err := s.stepBackMerge(ctx, readBackMergeRelease(t, s, r), true); err != nil {
			t.Fatal(err)
		}
		m := readBackMergeRelease(t, s, r).BackMerge
		if d := m.RetryAt - m.Updated; d > delay || d < delay-1 {
			t.Fatal("poll", delay, d)
		}
	}
	f.head = strings.Repeat("d", 40)
	f.status = "ready"
	event := port.BackMergeWake{Repository: backRepo, Workflow: "ci.yml", Revision: f.head,
		Pulls: []port.PullRequestHint{{Number: 1058, Head: "release/v1", Revision: f.head, Base: "main"}}}
	for _, mutate := range []func(*port.BackMergeWake){
		func(h *port.BackMergeWake) { h.Pulls[0].Base = "dev" },
		func(h *port.BackMergeWake) { h.Pulls[0].Number = 1059 },
		func(h *port.BackMergeWake) { h.Pulls[0].Head = "fork" },
		func(h *port.BackMergeWake) { h.Revision = r.BackMerge.HeadSHA },
		func(h *port.BackMergeWake) { h.Workflow = "evil.yml" },
		func(h *port.BackMergeWake) { h.Repository = "other/repo" },
	} {
		bad := event
		bad.Pulls = []port.PullRequestHint{event.Pulls[0]}
		mutate(&bad)
		s.applyBackMergeWake(ctx, "gh", bad)
	}
	if f.reads != 4 {
		t.Fatal("unbound callback", f.reads)
	}
	s.applyBackMergeWake(ctx, "gh", event)
	if m := readBackMergeRelease(t, s, r).BackMerge; m.HeadSHA != f.head || m.Status != "changed" || f.dispatch != 0 {
		t.Fatal("new head not checked", m)
	}
	closed := port.BackMergeWake{Repository: backRepo, Pulls: []port.PullRequestHint{{Number: 1058, Base: "main"}}}
	// A closed but unmerged PR produces no hint.
	if _, err := s.HandleExternalWebhook(ctx, "gh", map[string]string{"X-GitHub-Event": "pull_request"}, []byte(`{"repository":{"full_name":"sayaya1090/nerv"},"action":"closed","pull_request":{"number":1058,"merged":false,"base":{"ref":"main"}}}`)); err != nil {
		t.Fatal(err)
	}
	if f.reads != 5 {
		t.Fatal("closed without merge")
	}
	f.status = "merged"
	s.applyBackMergeWake(ctx, "gh", closed)
	if m := readBackMergeRelease(t, s, r).BackMerge; m.Status != "verifying" || !m.Pending {
		t.Fatal("unconfirmed merge", m)
	}
	f.reflected = true
	s.applyBackMergeWake(ctx, "gh", closed)
	if got := readBackMergeRelease(t, s, r); got.State != delivery.ReleaseReleased || f.dispatch != 0 {
		t.Fatal("not confirmed", got.BackMerge)
	}
}

// Exercise the host's replay lease before waking the existing PR and Actions
// path. Signature verification is covered separately with a real connector.
func TestBackMergeWebhookRedelivery(t *testing.T) {
	s, f, r := observeFixture(t, "ci_running", false)
	f.status = "ready"
	f.wake = port.BackMergeWake{Repository: backRepo, Review: true, Pulls: []port.PullRequestHint{{Number: 1058, Base: "main", Head: "release/v1", Revision: f.head}}}
	body := []byte(`{"repository":{"full_name":"sayaya1090/nerv"},"pull_request":{"number":1058,"base":{"ref":"main"},"head":{"ref":"release/v1","sha":"` + f.head + `"}}}`)
	h := map[string]string{"X-GitHub-Event": "pull_request_review", "X-GitHub-Delivery": "review-1"}
	if _, err := s.HandleExternalWebhook(t.Context(), "gh", h, body); err != nil {
		t.Fatal(err)
	}
	if f.dispatch != 1 || f.reads != 1 {
		t.Fatalf("initial dispatch=%d reads=%d", f.dispatch, f.reads)
	}
	for _, id := range []string{"review-1", "review-2"} {
		h["X-GitHub-Delivery"] = id
		if _, err := s.HandleExternalWebhook(t.Context(), "gh", h, body); !errors.Is(err, ErrWebhookReplayDetected) {
			t.Fatal(err)
		}
	}
	m := readBackMergeRelease(t, s, r).BackMerge
	if f.dispatch != 1 || f.reads != 1 || len(f.createdPRs) != 0 || m.PRNumber != 1058 || !m.Pending {
		t.Fatalf("dispatch=%d reads=%d created=%d state=%+v", f.dispatch, f.reads, len(f.createdPRs), m)
	}
	t.Logf("dispatch=%d reads=%d created=%d PR=%d", f.dispatch, f.reads, len(f.createdPRs), m.PRNumber)
}
