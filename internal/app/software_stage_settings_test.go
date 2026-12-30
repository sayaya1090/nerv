package app

import (
	"context"
	"encoding/json"
	"errors"
	"testing"

	"github.com/sayaya1090/nerv/internal/adapter/features"
	"github.com/sayaya1090/nerv/internal/adapter/store/jsonl"
	c "github.com/sayaya1090/nerv/internal/core/capability"
	"github.com/sayaya1090/nerv/internal/core/delivery"
	"github.com/sayaya1090/nerv/internal/core/ledger"
	"github.com/sayaya1090/nerv/internal/core/workspace"
	"github.com/sayaya1090/nerv/internal/core/zone"
	"github.com/sayaya1090/nerv/internal/port"
)

type stageSettingsStore struct {
	port.LedgerStore
	state port.SettingsSnapshot
}

func (s stageSettingsStore) ReadFeatures(_ context.Context, scope port.FeatureScope) (port.SettingsSnapshot, error) {
	if scope != s.state.Scope {
		return port.SettingsSnapshot{}, port.ErrSettingsUnavailable
	}
	return s.state, nil
}

func (stageSettingsStore) CommitFeatures(context.Context, port.SettingsSnapshot) error {
	panic("deployment must not rewrite settings")
}

func TestSoftwareStageSavedGates(t *testing.T) {
	reg, err := features.Builtins()
	if err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct {
		name, kind, pin string
		revoke, allow   bool
	}{
		{"existing-repo", "software", "", false, true},
		{"pinned-ci", "software", "connector:host", false, true},
		{"revoked-ci", "software", "", true, false},
		{"revoked-pinned-ci", "software", "connector:host", true, false},
		{"stale-pin", "software", "connector:other", false, false},
		{"generic-cannot-deploy", "generic", "", false, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			ctx := t.Context()
			db, err := jsonl.New(t.TempDir())
			if err != nil {
				t.Fatal(err)
			}
			selection := c.Selection{Enabled: true, Options: map[string]string{"stage_kind": tc.kind}}
			if tc.kind == "software" {
				selection.Options["ci_gate"] = "enabled"
			}
			if tc.pin != "" {
				selection.Providers = map[string]string{"ci.checks": tc.pin}
			}
			store := &stageSettingsStore{db, port.SettingsSnapshot{
				Scope:    port.FeatureScope{Node: "node", Zone: zone.Secure, Workspace: "team"},
				Schema:   1,
				Features: map[string]port.FeatureSettings{"stages": {Version: "1.0.0", Selection: selection}},
			}}
			svc := NewService(store, nil).WithRepos(map[string]string{"repo": t.TempDir()})
			svc.WithNodeCapabilities(reg, "node")
			svc.WithProjects(map[string]delivery.Project{"stage": {ProjectID: "stage", WorkspaceID: "team", Zone: zone.Secure, RepoID: "repo", DefaultEnvironment: delivery.EnvStaging}})
			svc.WithConnectors(map[string]port.ExternalConnector{"host": stageCI{}})
			ws := workspace.Workspace{ID: "team", Repositories: []string{"repo"}, Connectors: []string{"host"}}
			svc.WithWorkspaces(map[string]workspace.Workspace{"team": ws})
			rel := delivery.Release{
				ReleaseID: "REL-TEST", ProjectID: "stage", TargetIDs: []string{"stage"},
				WorkspaceID: "team", TargetRepoID: "repo", Version: "v1.0.0", Title: "Test",
				Zone: zone.Secure, State: delivery.ReleaseReadyForDeploy,
				Deployment: delivery.DeploymentPlan{Environment: delivery.EnvStaging, Strategy: delivery.StrategyRolling, RollbackRef: "HEAD~1"},
			}
			data, err := json.Marshal(rel)
			if err != nil {
				t.Fatal(err)
			}
			if _, err := db.AppendGlobal(ctx, zone.Secure, ledger.Event{Type: ledger.ReleasePlanned, Zone: zone.Secure, Actor: ledger.Actor{Kind: "manager", ID: "local"}, Data: data}); err != nil {
				t.Fatal(err)
			}
			if tc.revoke {
				if err := svc.checkPlanStages(rel); err != nil {
					t.Fatal(err)
				}
				ws.Connectors = nil
				svc.WithWorkspaces(map[string]workspace.Workspace{"team": ws})
			}
			_, deployErr := svc.DeployReleaseStage(ctx, rel.ReleaseID, "", "stage")
			releases, err := svc.ListReleases(ctx, zone.Secure)
			if err != nil {
				t.Fatal(err)
			}
			after := releases[rel.ReleaseID]
			t.Logf("saved gate %s, state=%s error=%v", tc.kind, after.State, deployErr)
			if tc.allow {
				if deployErr != nil || after.StageStates["stage"] != delivery.ReleaseReleased {
					t.Fatal("authorized promotion failed")
				}
			} else if !errors.Is(deployErr, ErrCapabilityDenied) || after.State != delivery.ReleaseReadyForDeploy || len(after.StageStates) != 0 {
				t.Fatal("blocked promotion changed release")
			}
		})
	}
}

func TestSoftwareStageSettingsIsolation(t *testing.T) {
	reg, err := features.Builtins()
	if err != nil {
		t.Fatal(err)
	}
	ws := workspace.Workspace{ID: "team", Repositories: []string{"repo"}, Connectors: []string{"host"}}
	scope := port.FeatureScope{Node: "node", Zone: zone.Secure, Workspace: ws.ID}
	store := &stageSettingsStore{state: port.SettingsSnapshot{Scope: scope, Schema: 1, Features: map[string]port.FeatureSettings{}}}
	svc := NewService(store, nil)
	svc.WithNodeCapabilities(reg, "node")
	svc.WithRepos(map[string]string{"repo": t.TempDir()})
	svc.WithWorkspaces(map[string]workspace.Workspace{ws.ID: ws})
	svc.WithConnectors(map[string]port.ExternalConnector{"host": stageCI{}})
	svc.WithProjects(map[string]delivery.Project{"stage": {ProjectID: "stage", Zone: scope.Zone, WorkspaceID: ws.ID, RepoID: "repo"}})
	rel := delivery.Release{ProjectID: "stage", WorkspaceID: ws.ID, Zone: scope.Zone, TargetRepoID: "repo"}
	check := func(allow bool) {
		t.Helper()
		err := svc.checkStageExecution(rel, "stage")
		if allow && err != nil || !allow && !errors.Is(err, ErrCapabilityDenied) {
			t.Fatalf("allow=%v err=%v", allow, err)
		}
	}
	check(true)
	store.state.Scope.Node = "other"
	check(false)
	store.state.Scope = scope
	for _, id := range []string{"repo", "stages"} {
		store.state.Features[id] = port.FeatureSettings{Version: "1.0.0"}
		check(false)
		delete(store.state.Features, id)
	}
	options := map[string]string{"ci_gate": "enabled"}
	store.state.Features["stages"] = port.FeatureSettings{Version: "1.0.0", Selection: c.Selection{Enabled: true, Options: options}}
	check(true)
	store.state.Features["connector"] = port.FeatureSettings{Version: "1.0.0"}
	check(false)
	delete(store.state.Features, "connector")
	options["ci_gate"] = "invalid"
	check(false)
	options["ci_gate"] = "disabled"
	options["pr_automation"] = "enabled"
	check(false)
	// A stale target pin must fail even when no automated gate is selected.
	stored := store.state.Features["stages"]
	stored.Selection.Options = nil
	stored.Selection.Providers = map[string]string{"repository.git": "repo:other"}
	store.state.Features["stages"] = stored
	check(false)
	stored.Selection.Providers["repository.git"] = "repo:repo"
	check(true)
	stored.Selection.Options = map[string]string{"ci_gate": "enabled"}
	stored.Selection.Providers["ci.checks"] = "connector:host"
	store.state.Features["stages"] = stored
	check(true)
	svc.WithConnectors(map[string]port.ExternalConnector{"host": stageHost{}})
	check(false)
	svc.WithConnectors(map[string]port.ExternalConnector{"host": stageCI{}})
	check(true)
	if !reg.Unregister("connector") {
		t.Fatal("missing connector declaration")
	}
	check(false)
	delete(store.state.Features, "stages")
	check(true)
	// A wire-only descriptor cannot provide the missing execution policy.
	for _, d := range reg.Catalog(c.Workspace, nil) {
		if d.ID == "stages" {
			reg.Unregister(d.ID)
			if err := reg.Register(d.Wire()); err != nil {
				t.Fatal(err)
			}
		}
	}
	check(false)
	svc.WithCapabilities(nil)
	check(false)
}
