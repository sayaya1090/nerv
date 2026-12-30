package app

import (
	"context"
	"encoding/json"
	"errors"
	"slices"
	"strings"
	"sync"
	"testing"

	"github.com/sayaya1090/nerv/internal/core/caseflow"
	"github.com/sayaya1090/nerv/internal/core/delivery"
	"github.com/sayaya1090/nerv/internal/core/ledger"
	"github.com/sayaya1090/nerv/internal/core/workspace"
	"github.com/sayaya1090/nerv/internal/core/zone"
	"github.com/sayaya1090/nerv/internal/port"
)

func settingsFixture(t *testing.T) (*Service, *peerGroup) {
	t.Helper()
	ctx := t.Context()
	s, g, _ := newTestPeerGroup(t, nil)
	w, _ := s.Workspace("ws-nerv")
	w.Projects = map[string]workspace.Project{"alpha": {ID: "alpha", Repositories: []string{"nerv"}, Targets: []string{"build", "test"}}}
	s.WithWorkspaces(map[string]workspace.Workspace{w.ID: w})
	targets := map[string]delivery.Project{}
	for _, id := range w.Projects["alpha"].Targets {
		targets[id] = delivery.Project{WorkspaceID: w.ID, ProjectID: id, Zone: zone.Secure, RepoID: "nerv", MilestoneSource: delivery.MilestoneSourceProjectConfig, Milestones: []delivery.ProjectMilestoneSpec{{MilestoneID: "required", Title: "unit", Mode: delivery.MilestoneModeScript, Script: "ci/unit.sh"}}}
	}
	s.WithProjects(targets)
	s.BindPackageExecution(func(zone.Zone, string, port.PackageOperation) bool { return true })
	s.BindProjectSettings(&sync.Mutex{}, func(_, _ SettingsCatalog, record func() error) error { return record() })
	c, err := s.OpenCaseWithOptions(ctx, OpenCaseOptions{ID: "CASE-1336", Zone: zone.Secure, WorkspaceID: w.ID, ProjectID: "alpha", AssignedSeat: "owner", AssignedSession: "main", Goal: "review", MaxMinutes: 30, MaxCostUSD: 1})
	if err != nil {
		t.Fatal(err)
	}
	if _, err = s.store.AppendCase(ctx, c.ID, hillMoveEvent(c, c.State, caseflow.CellRunning, 0, "owner", "main", "run")); err != nil {
		t.Fatal(err)
	}
	g.c, g.session = c, "main"
	return s, g
}

func TestCaseSettingsLifecycle(t *testing.T) {
	s, g := settingsFixture(t)
	ctx := t.Context()
	var v SettingsView
	grantFields := settingsFields
	call := func(manager bool, action string, stages []StageSetting, id string, want error) {
		t.Helper()
		cmd := SettingsCommand{Action: action, Revision: v.Revision, Stages: stages, Reason: "update API_KEY=privateMarker", Proposal: id}
		if action == "grant" {
			cmd.Fields = grantFields
		}
		var out SettingsView
		var err error
		if manager {
			out, err = s.ManagerProjectSettings(ctx, g.c.ID, g.c.WorkspaceID, "admin", cmd)
		} else {
			raw, _ := json.Marshal(cmd)
			var res any
			res, err = g.tool(ctx, "case_project_settings", raw)
			if err == nil {
				out = res.(SettingsView)
			}
		}
		if !errors.Is(err, want) {
			t.Fatalf("%s got %v want %v", action, err, want)
		}
		if err == nil {
			v = out
		}
	}
	call(false, "get", nil, "", nil)
	if len(v.Fields) != 0 {
		t.Fatal(v)
	}
	call(false, "grant", nil, "", ErrSettingsDenied)
	call(false, "preview", v.Stages, "", ErrSettingsDenied)
	call(true, "grant", nil, "", nil)
	changed := slices.Clone(v.Stages)
	changed[1].Prefix = "candidate/"
	changed[1].Upstream = []string{"build"}
	call(false, "validate", changed, "", nil)
	call(false, "preview", changed, "", nil)
	id := v.Pending.ID
	call(false, "apply", nil, id, ErrSettingsDenied)
	call(false, "approve", nil, id, ErrSettingsDenied)
	call(true, "reject", nil, id, nil)
	call(false, "apply", nil, id, ErrSettingsStale)
	call(false, "preview", changed, "", nil)
	id = v.Pending.ID
	call(true, "approve", nil, id, nil)
	call(false, "apply", nil, id, nil)
	call(false, "apply", nil, id, ErrSettingsStale)
	p, _ := s.GetProject("test", zone.Secure)
	if p.Policy == nil || p.Policy.ReleaseBranchPrefix != "candidate/" || len(p.UpstreamTargets) != 1 {
		t.Fatal(p)
	}
	// A past apply cannot lend its release-policy permission to a restore.
	grantFields = []string{"dependencies"}
	call(true, "grant", nil, "", nil)
	call(false, "restore", nil, id, ErrSettingsDenied)
	call(false, "get", nil, "", nil)
	if v.Pending != nil || v.Stages[1].Prefix != "candidate/" || !slices.Equal(v.Stages[1].Upstream, []string{"build"}) {
		t.Fatal("denied restore changed settings or left a proposal")
	}
	grantFields = []string{"dependencies", "release_policy"}
	call(true, "grant", nil, "", nil)
	call(false, "restore", nil, id, nil)
	restored := v.Pending.ID
	call(false, "apply", nil, restored, ErrSettingsDenied)
	call(true, "approve", nil, restored, nil)
	// Regranting even the same fields must invalidate the approved restore.
	call(true, "revoke", nil, "", nil)
	call(true, "grant", nil, "", nil)
	call(false, "apply", nil, restored, ErrSettingsStale)
	call(false, "restore", nil, id, nil)
	if v.Pending.ID == restored || v.Pending.Approver != "" || !v.Pending.Approval {
		t.Fatal("restore reused approval across grants")
	}
	restored = v.Pending.ID
	call(false, "apply", nil, restored, ErrSettingsDenied)
	call(true, "approve", nil, restored, nil)
	call(false, "apply", nil, restored, nil)
	p, _ = s.GetProject("test", zone.Secure)
	if p.Policy != nil || len(p.UpstreamTargets) != 0 {
		t.Fatal(p)
	}
	call(false, "get", nil, "", nil)
	raw, _ := json.Marshal(v.History)
	if strings.Contains(string(raw), "privateMarker") || !strings.Contains(string(raw), `"approver":"admin"`) || !strings.Contains(string(raw), `"actor":"owner"`) {
		t.Fatal(string(raw))
	}
	call(false, "preview", changed, "", nil)
	id = v.Pending.ID
	call(true, "revoke", nil, "", nil)
	call(false, "apply", nil, id, ErrSettingsDenied)
	call(true, "grant", nil, "", nil)
	g.c.ProjectID = "beta"
	call(false, "get", nil, "", ErrSettingsDenied)
	g.c.ProjectID = "alpha"
	g.c.ParentCase = "CASE-OTHER"
	call(false, "get", nil, "", ErrSettingsDenied)
	g.c.ParentCase = ""
	if _, err := s.store.AppendCase(ctx, g.c.ID, hillMoveEvent(g.c, caseflow.CellRunning, caseflow.Verified, 0, "owner", "main", "done")); err != nil {
		t.Fatal(err)
	}
	call(false, "get", nil, "", ErrSettingsDenied)
	call(true, "grant", nil, "", ErrSettingsDenied)
}

func TestCaseSettingsValidation(t *testing.T) {
	s, g := settingsFixture(t)
	ctx := t.Context()
	manager := func(cmd SettingsCommand) (SettingsView, error) {
		return s.ManagerProjectSettings(ctx, g.c.ID, g.c.WorkspaceID, "admin", cmd)
	}
	v, err := manager(SettingsCommand{Action: "get"})
	if err != nil {
		t.Fatal(err)
	}
	grant := SettingsCommand{Action: "grant", Fields: settingsFields, Reason: "test", Revision: v.Revision}
	v, err = manager(grant)
	if err != nil {
		t.Fatal(err)
	}
	if _, err = manager(grant); !errors.Is(err, ErrSettingsStale) {
		t.Fatal(err)
	}
	for _, mutate := range []func([]StageSetting){
		func(a []StageSetting) { a[0].Upstream = []string{"test"}; a[1].Upstream = []string{"build"} },
		func(a []StageSetting) { a[0].Upstream = []string{"missing"} },
		func(a []StageSetting) { a[0].Checks = []StageCheck{} },
		func(a []StageSetting) { a[0].Checks = []StageCheck{{ID: "required", Title: "unit", Mode: "manual"}} },
		func(a []StageSetting) {
			a[0].Checks = append(a[0].Checks, StageCheck{ID: "ops", Title: "deploy", Mode: "script", Script: "deploy.sh"})
		},
		func(a []StageSetting) { a[0].Repo = "other" },
	} {
		st := slices.Clone(v.Stages)
		mutate(st)
		if _, err = manager(SettingsCommand{Action: "preview", Stages: st, Revision: v.Revision, Reason: "test"}); err == nil {
			t.Fatal(st)
		}
	}
	for _, raw := range []string{`{"action":"preview","token":"secret"}`, `{"action":"preview","stages":[{"milestones":[{"trigger":"dispatch"}]}]}`, `{"action":"apply","approver":"admin"}`} {
		if _, err := DecodeSettingsCommand(strings.NewReader(raw)); err == nil {
			t.Fatal("unknown field")
		}
	}
	st := slices.Clone(v.Stages)
	st[0], st[1] = st[1], st[0]
	st = append(st, StageSetting{ID: "review", Name: "Review", Repo: "nerv", Upstream: []string{"build"}, Checks: []StageCheck{{ID: "check", Title: "check", Mode: "manual"}}})
	v, err = manager(SettingsCommand{Action: "preview", Stages: st, Revision: v.Revision, Reason: "add"})
	if err != nil {
		t.Fatal(err)
	}
	apply := SettingsCommand{Action: "apply", Revision: v.Revision, Proposal: v.Pending.ID, Reason: "apply"}
	s.BindProjectSettings(&sync.Mutex{}, func(_, _ SettingsCatalog, record func() error) error { return ErrSettingsSave })
	if _, err = manager(apply); !errors.Is(err, ErrSettingsSave) {
		t.Fatal(err)
	}
	if _, ok := s.GetProject("review", zone.Secure); ok {
		t.Fatal("partial update")
	}
	p, _ := s.GetProject("build", zone.Secure)
	p.Name = "drift"
	if _, err = s.UpsertProject(ctx, p); err != nil {
		t.Fatal(err)
	}
	if _, err = manager(apply); !errors.Is(err, ErrSettingsStale) {
		t.Fatal(err)
	}
}

func TestCaseSettingsConcurrentApply(t *testing.T) {
	s, g := settingsFixture(t)
	ctx := t.Context()
	call := func(cmd SettingsCommand) (SettingsView, error) {
		return s.ManagerProjectSettings(ctx, g.c.ID, g.c.WorkspaceID, "admin", cmd)
	}
	state, err := call(SettingsCommand{Action: "get"})
	if err != nil {
		t.Fatal(err)
	}
	state, err = call(SettingsCommand{Action: "grant", Fields: []string{"order"}, Revision: state.Revision, Reason: "order"})
	if err != nil {
		t.Fatal(err)
	}
	slices.Reverse(state.Stages)
	state, err = call(SettingsCommand{Action: "preview", Stages: state.Stages, Revision: state.Revision, Reason: "reverse"})
	if err != nil {
		t.Fatal(err)
	}
	start := make(chan struct{})
	results := make(chan error, 2)
	for range 2 {
		go func() {
			<-start
			_, e := call(SettingsCommand{Action: "apply", Revision: state.Revision, Proposal: state.Pending.ID, Reason: "confirmed"})
			results <- e
		}()
	}
	close(start)
	a, b := <-results, <-results
	if a == nil {
		a, b = b, a
	}
	if !errors.Is(a, ErrSettingsStale) || b != nil {
		t.Fatal(a, b)
	}
	current, err := call(SettingsCommand{Action: "get"})
	if err != nil || current.Stages[0].ID != "test" || len(current.History) != 3 {
		t.Fatal(err, current)
	}
}

// Pause the first caller before it acquires the shared settings lock. The
// operator can then revoke a grant while apply is waiting to enter.
type delayedSettingsLock struct {
	sync.Mutex
	waiting chan struct{}
	resume  chan struct{}
}

func (l *delayedSettingsLock) Lock() {
	select {
	case <-l.waiting:
	default:
		close(l.waiting)
		<-l.resume
	}
	l.Mutex.Lock()
}

func TestCaseSettingsWaitingApply(t *testing.T) {
	for _, action := range []string{"revoke", "cancel_request", "abort_case"} {
		t.Run(action, func(t *testing.T) {
			s, g := settingsFixture(t)
			ctx := t.Context()
			call := func(cmd SettingsCommand) SettingsView {
				t.Helper()
				v, err := s.ManagerProjectSettings(ctx, g.c.ID, g.c.WorkspaceID, "admin", cmd)
				if err != nil {
					t.Fatal(err)
				}
				return v
			}
			v := call(SettingsCommand{Action: "get"})
			v = call(SettingsCommand{Action: "grant", Fields: []string{"order"}, Revision: v.Revision, Reason: "order"})
			slices.Reverse(v.Stages)
			v = call(SettingsCommand{Action: "preview", Stages: v.Stages, Revision: v.Revision, Reason: "reverse"})
			lock := &delayedSettingsLock{waiting: make(chan struct{}), resume: make(chan struct{})}
			s.BindProjectSettings(lock, func(_, _ SettingsCatalog, record func() error) error { return record() })
			request, cancel := context.WithCancel(ctx)
			defer cancel()
			done := make(chan error, 1)
			go func() {
				raw, _ := json.Marshal(SettingsCommand{Action: "apply", Revision: v.Revision, Proposal: v.Pending.ID, Reason: "apply"})
				_, err := g.tool(request, "case_project_settings", raw)
				done <- err
			}()
			select {
			case err := <-done:
				t.Fatalf("apply returned before lock: %v", err)
			case <-lock.waiting:
			}
			want := ErrSettingsDenied
			switch action {
			case "revoke":
				call(SettingsCommand{Action: "revoke", Revision: v.Revision, Reason: "revoked"})
				want = ErrSettingsStale
			case "cancel_request":
				cancel()
			case "abort_case":
				// Abort the case in the ledger without cancelling the MCP request.
				// The waiting apply must reload the case after acquiring the lock.
				_, err := s.store.AppendCase(ctx, g.c.ID, ledger.Event{
					Type: ledger.CaseClosed, CaseID: g.c.ID, Zone: g.c.Zone,
					Data: json.RawMessage(`{"resolution":"aborted"}`),
				})
				if err != nil {
					close(lock.resume)
					t.Fatal(err)
				}
			}
			close(lock.resume)
			if err := <-done; !errors.Is(err, want) {
				t.Fatal(err)
			}
			if action == "abort_case" {
				if _, err := g.tool(ctx, "case_project_settings", json.RawMessage(`{"action":"get"}`)); !errors.Is(err, ErrSettingsDenied) {
					t.Fatal("aborted case retained MCP access", err)
				}
				if _, err := s.ManagerProjectSettings(ctx, g.c.ID, g.c.WorkspaceID, "admin", SettingsCommand{Action: "get"}); !errors.Is(err, ErrSettingsDenied) {
					t.Fatal("aborted case retained manager access", err)
				}
				w, _ := s.Workspace(g.c.WorkspaceID)
				if !slices.Equal(w.Projects[g.c.ProjectID].Targets, []string{"build", "test"}) {
					t.Fatal("aborted case modified stage order")
				}
				return
			}
			current := call(SettingsCommand{Action: "get"})
			if current.Stages[0].ID != "build" || action == "revoke" && (len(current.Fields) > 0 || current.Pending != nil) {
				t.Fatal(current)
			}
		})
	}
}

func TestCaseSettingsStageAuthorization(t *testing.T) {
	s, g := settingsFixture(t)
	call := func(cmd SettingsCommand) (SettingsView, error) {
		return s.ManagerProjectSettings(t.Context(), g.c.ID, g.c.WorkspaceID, "admin", cmd)
	}
	current, err := call(SettingsCommand{Action: "get"})
	if err != nil {
		t.Fatal(err)
	}
	v, err := call(SettingsCommand{Action: "grant", Fields: []string{"milestones"}, Revision: current.Revision, Reason: "verify"})
	if err != nil {
		t.Fatal(err)
	}
	st := slices.Clone(v.Stages)
	st[0].Checks = append(st[0].Checks, StageCheck{ID: "extra", Title: "extra", Mode: "script", Script: "ci/unit.sh"})
	preview := SettingsCommand{Action: "preview", Revision: v.Revision, Reason: "test", Stages: st}
	if _, err = call(preview); !errors.Is(err, ErrSettingsDenied) {
		t.Fatal(err)
	}
	v, err = call(SettingsCommand{Action: "grant", Fields: []string{"milestones", "scripts"}, Revision: v.Revision, Reason: "approved checks only"})
	if err != nil {
		t.Fatal(err)
	}
	preview.Revision = v.Revision
	v, err = call(preview)
	if err != nil || !v.Pending.Approval {
		t.Fatal(err, v)
	}
	if _, err = call(SettingsCommand{Action: "apply", Revision: v.Revision, Reason: "apply", Proposal: v.Pending.ID}); !errors.Is(err, ErrSettingsDenied) {
		t.Fatal(err)
	}
}
