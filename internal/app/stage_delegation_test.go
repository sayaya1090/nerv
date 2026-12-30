package app

import (
	"encoding/json"
	"errors"
	"slices"
	"testing"

	"github.com/sayaya1090/nerv/internal/core/delivery"
	"github.com/sayaya1090/nerv/internal/core/ledger"
	"github.com/sayaya1090/nerv/internal/core/zone"
	"github.com/sayaya1090/nerv/internal/port"
)

func TestCaseSettingsImpactAndApprovalDrift(t *testing.T) {
	s, g := settingsFixture(t)
	ctx := t.Context()
	call := func(cmd SettingsCommand) (SettingsView, error) {
		return s.ManagerProjectSettings(ctx, g.c.ID, g.c.WorkspaceID, "admin", cmd)
	}
	plan := func(id, ws string) {
		rel := delivery.Release{
			ReleaseID: id, WorkspaceID: ws, ProjectID: "build", Zone: zone.Secure, State: delivery.ReleaseTesting,
			TestSchedule: []delivery.TestMilestone{{MilestoneID: "pinned", Title: "required"}},
		}
		raw, _ := json.Marshal(rel)
		if _, err := s.store.AppendGlobal(ctx, zone.Secure, ledger.Event{Type: ledger.ReleasePlanned, Zone: zone.Secure, Actor: ledger.Actor{Kind: "manager", ID: "test"}, Data: raw}); err != nil {
			t.Fatal(err)
		}
	}
	plan("REL-VISIBLE", g.c.WorkspaceID)
	plan("REL-HIDDEN", "elsewhere")
	v, err := call(SettingsCommand{Action: "get"})
	if err != nil || v.Effective != "next_release" || !slices.Equal(v.Active, []string{"REL-VISIBLE"}) {
		t.Fatal(err, v)
	}
	v, err = call(SettingsCommand{Action: "grant", Revision: v.Revision, Fields: []string{"release_policy"}, Reason: "adjust prefix"})
	if err != nil {
		t.Fatal(err)
	}
	v.Stages[0].Prefix = "future/"
	v, err = call(SettingsCommand{Action: "preview", Revision: v.Revision, Stages: v.Stages, Reason: "future releases"})
	if err != nil {
		t.Fatal(err)
	}
	v, err = call(SettingsCommand{Action: "approve", Revision: v.Revision, Proposal: v.Pending.ID, Reason: "reviewed"})
	if err != nil {
		t.Fatal(err)
	}
	plan("REL-LATER", g.c.WorkspaceID)
	stale, err := call(SettingsCommand{Action: "get"})
	if err != nil || !stale.Pending.Stale {
		t.Fatal(err, stale)
	}
	if _, err = call(SettingsCommand{Action: "apply", Revision: stale.Revision, Proposal: v.Pending.ID, Reason: "stale"}); !errors.Is(err, ErrSettingsStale) {
		t.Fatal(err)
	}
	v, err = call(SettingsCommand{Action: "preview", Revision: stale.Revision, Stages: stale.Pending.After, Reason: "refresh"})
	if err != nil || v.Pending.Approver != "" || v.Pending.ID == stale.Pending.ID {
		t.Fatal(err, v)
	}
	v, err = call(SettingsCommand{Action: "approve", Revision: v.Revision, Proposal: v.Pending.ID, Reason: "reviewed again"})
	if err != nil {
		t.Fatal(err)
	}
	apply := SettingsCommand{Action: "apply", Revision: v.Revision, Proposal: v.Pending.ID, Reason: "confirmed"}
	s.BindPackageExecution(func(zone.Zone, string, port.PackageOperation) bool { return false })
	if _, err = call(apply); !errors.Is(err, ErrSettingsDenied) {
		t.Fatal(err)
	}
	s.BindPackageExecution(func(zone.Zone, string, port.PackageOperation) bool { return true })
	if _, err = call(apply); err != nil {
		t.Fatal(err)
	}
	rels, err := s.ListReleases(ctx, zone.Secure)
	if err != nil || rels["REL-VISIBLE"].Policy != nil || rels["REL-VISIBLE"].TestSchedule[0].MilestoneID != "pinned" {
		t.Fatal(err, rels)
	}
}

func TestCaseSettingsBackMergeAndWorkflow(t *testing.T) {
	s, g := settingsFixture(t)
	p, _ := s.GetProject("build", zone.Secure)
	p.CIConnector = "ci"
	p.BackMergeSettings = delivery.BackMergeSettings{BackMergeMode: "disabled", PRUsage: "allowed", BackMergeMethod: "merge"}
	w, _ := s.Workspace(g.c.WorkspaceID)
	w.Connectors = []string{"ci"}
	s.cfgMu.Lock()
	s.projects["build"] = p
	s.workspaces[w.ID] = w
	s.cfgMu.Unlock()
	call := func(cmd SettingsCommand) (SettingsView, error) {
		return s.ManagerProjectSettings(t.Context(), g.c.ID, w.ID, "admin", cmd)
	}
	v, err := call(SettingsCommand{Action: "get"})
	if err != nil {
		t.Fatal(err)
	}
	v, err = call(SettingsCommand{Action: "grant", Fields: []string{"milestones", "workflows", "back_merge"}, Revision: v.Revision, Reason: "observe CI"})
	if err != nil {
		t.Fatal(err)
	}
	v.Stages[0].Checks = append(v.Stages[0].Checks, StageCheck{ID: "ci", Title: "Test", Mode: "ci_auto", Workflow: "test.yml"})
	v.Stages[0].Back = "case"
	v, err = call(SettingsCommand{Action: "preview", Stages: v.Stages, Revision: v.Revision, Reason: "attach"})
	if err != nil || !v.Pending.Approval {
		t.Fatal(err, v)
	}
	apply := SettingsCommand{Action: "apply", Revision: v.Revision, Proposal: v.Pending.ID, Reason: "apply"}
	if _, err = call(apply); !errors.Is(err, ErrSettingsDenied) {
		t.Fatal(err)
	}
	v, err = call(SettingsCommand{Action: "approve", Revision: v.Revision, Proposal: v.Pending.ID, Reason: "reviewed"})
	if err != nil {
		t.Fatal(err)
	}
	apply.Revision = v.Revision
	if _, err = call(apply); err != nil {
		t.Fatal(err)
	}
	current, _ := s.GetProject("build", zone.Secure)
	if current.BackMergeMode != "case" || current.Milestones[1].Trigger != delivery.TriggerObserve || current.Milestones[0].Script != "ci/unit.sh" {
		t.Fatal(current)
	}
}
