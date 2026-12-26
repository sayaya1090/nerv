package app

import (
	"encoding/json"
	"slices"
	"testing"

	"github.com/sayaya1090/nerv/internal/adapter/store/jsonl"
	"github.com/sayaya1090/nerv/internal/core/delivery"
	"github.com/sayaya1090/nerv/internal/core/ledger"
	"github.com/sayaya1090/nerv/internal/core/zone"
)

func TestReleaseTestMilestoneRegistry(t *testing.T) {
	t.Parallel()
	const (
		ci     = delivery.MilestoneModeCIAuto
		script = delivery.MilestoneModeScript
		agent  = delivery.MilestoneModeAgentAuto
		manual = delivery.MilestoneModeManual
	)
	registry := newMilestoneRegistry(delivery.Project{})
	if !slices.Equal(registry.order, []delivery.MilestoneMode{ci, script, agent, manual}) {
		t.Fatalf("phase order: %v", registry.order)
	}
	for _, mode := range registry.order {
		if runner := registry.byMode[mode]; runner == nil || runner.Mode() != mode {
			t.Fatalf("missing runner: %s", mode)
		}
	}
	if registry.byMode[ci] == newMilestoneRegistry(delivery.Project{}).byMode[ci] {
		t.Fatal("CI state shared across starts")
	}
	for _, tc := range []struct {
		milestone delivery.TestMilestone
		want      []delivery.MilestoneMode
	}{
		{delivery.TestMilestone{Mode: ci, Workflow: "check", Trigger: "dispatch"}, []delivery.MilestoneMode{ci}},
		{delivery.TestMilestone{Mode: ci, Workflow: "check", Trigger: "observe"}, nil},
		{delivery.TestMilestone{Mode: script, Script: "test.sh"}, []delivery.MilestoneMode{script}},
		{delivery.TestMilestone{Mode: agent}, []delivery.MilestoneMode{agent}},
		{delivery.TestMilestone{Mode: manual}, []delivery.MilestoneMode{manual}},
		{delivery.TestMilestone{}, []delivery.MilestoneMode{manual}},
		{delivery.TestMilestone{Workflow: "check", Trigger: "dispatch", Script: "test.sh"}, []delivery.MilestoneMode{ci, script}},
		{delivery.TestMilestone{Mode: agent, Script: "test.sh"}, []delivery.MilestoneMode{script}},
		{delivery.TestMilestone{Mode: manual, Workflow: "check", Trigger: "push"}, nil},
	} {
		if got := milestoneModes(tc.milestone); !slices.Equal(got, tc.want) {
			t.Errorf("mode=%s workflow=%q script=%q trigger=%q: got %v, want %v", tc.milestone.Mode, tc.milestone.Workflow, tc.milestone.Script, tc.milestone.Trigger, got, tc.want)
		}
	}
}

func TestReleaseTestManualBatchAndFilters(t *testing.T) {
	t.Parallel()
	ctx := t.Context()
	st, err := jsonl.New(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	svc := NewService(st, nil).WithDeploymentTier("hybrid-zones")
	project := delivery.Project{ProjectID: "stage", RepoID: "repo", Name: "stage", Zone: zone.Secure, DefaultEnvironment: delivery.EnvStaging, DefaultStrategy: delivery.StrategyRolling}
	if _, err := svc.UpsertProject(ctx, project); err != nil {
		t.Fatal(err)
	}
	rel := delivery.Release{ReleaseID: "REL-RUNNERS", State: delivery.ReleaseTesting, Zone: zone.Secure, ProjectID: project.ProjectID, TargetRepoID: project.RepoID,
		TestSchedule: []delivery.TestMilestone{
			{MilestoneID: "first", StageID: "stage", Mode: delivery.MilestoneModeManual, Status: delivery.MilestonePending},
			{MilestoneID: "second", StageID: "stage", Status: delivery.MilestonePending},
			{MilestoneID: "third", StageID: "stage"},
			{MilestoneID: "passed", StageID: "stage", Status: delivery.MilestonePassed},
		}}
	raw, err := json.Marshal(rel)
	if err != nil {
		t.Fatal(err)
	}
	if _, err = st.AppendGlobal(ctx, zone.Secure, ledger.Event{Type: ledger.ReleasePlanned, Zone: zone.Secure, Actor: ledger.Actor{Kind: "manager", ID: "local"}, Data: raw}); err != nil {
		t.Fatal(err)
	}
	check := func(opts ReleaseTestStartOptions, wantEvents int, want ...delivery.MilestoneStatus) {
		t.Helper()
		if err := svc.StartReleaseTestsWithOptions(ctx, rel.ReleaseID, opts); err != nil {
			t.Fatal(err)
		}
		releases, err := svc.ListReleases(ctx, zone.Secure)
		if err != nil {
			t.Fatal(err)
		}
		var got []delivery.MilestoneStatus
		for _, m := range releases[rel.ReleaseID].TestSchedule {
			got = append(got, m.Status)
		}
		if !slices.Equal(got, want) {
			t.Fatalf("opts=%+v statuses=%v, want %v", opts, got, want)
		}
		events, err := st.ReadGlobal(ctx, zone.Secure, zone.Secure, 0)
		if err != nil {
			t.Fatal(err)
		}
		n := 0
		for _, event := range events {
			if event.Type == ledger.ReleaseTestUpdated {
				n++
			}
		}
		if n != wantEvents {
			t.Fatalf("got %d updates, want %d", n, wantEvents)
		}
	}
	const pending, running, passed = delivery.MilestonePending, delivery.MilestoneRunning, delivery.MilestonePassed
	check(ReleaseTestStartOptions{Workflow: "ci.yml", Force: true}, 0, pending, pending, "", passed)
	check(ReleaseTestStartOptions{StageID: "other"}, 0, pending, pending, "", passed)
	check(ReleaseTestStartOptions{StageID: " stage ", MilestoneID: " first "}, 1, running, pending, "", passed)
	check(ReleaseTestStartOptions{Force: true}, 2, running, running, running, passed)
	check(ReleaseTestStartOptions{Retry: true}, 2, running, running, running, passed)
}
