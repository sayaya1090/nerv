package app

import (
	"testing"

	"github.com/sayaya1090/nerv/internal/adapter/features"
	c "github.com/sayaya1090/nerv/internal/core/capability"
	"github.com/sayaya1090/nerv/internal/core/delivery"
	"github.com/sayaya1090/nerv/internal/core/workspace"
	"github.com/sayaya1090/nerv/internal/core/zone"
	"github.com/sayaya1090/nerv/internal/port"
)

type stageConnection struct{ port.ExternalConnector }

func (stageConnection) Name() string { return "host" }

func (stageConnection) Zone() zone.Zone { return zone.Secure }

func (stageConnection) Target() string { return "org/repo" }

func (stageConnection) Provider() string { return "probe" }

type stageCI struct {
	stageConnection
	port.CIStatusProvider
}
type stageDispatch struct {
	stageCI
	port.ReleaseWorkflowDispatcher
}
type stageHost struct {
	stageConnection
	port.GitHubOperations
}

func (stageHost) AllowsPublicPush() bool { return true }

func TestSoftwareStageGates(t *testing.T) {
	reg, err := features.Builtins()
	if err != nil {
		t.Fatal(err)
	}
	policy, ok := stagePolicy(reg.Catalog(c.Workspace, nil))
	if !ok {
		t.Fatal("missing stage policy")
	}
	ws := workspace.Workspace{ID: "team", Repositories: []string{"repo"}, Connectors: []string{"host"}}
	for _, tt := range []struct {
		name        string
		provider    port.ExternalConnector
		trigger     delivery.MilestoneTrigger
		auto        bool
		back, usage string
		valid       bool
	}{
		{"manual", nil, "", false, "disabled", "allowed", true},
		{"no PR", nil, "", false, "disabled", "forbidden", true},
		{"forbidden back", stageHost{}, "", false, "case", "forbidden", false},
		{"forbidden auto", stageHost{}, "", true, "disabled", "forbidden", false},
		{"no host", stageCI{}, "", true, "disabled", "allowed", false},
		{"PR host", stageHost{}, "", true, "disabled", "allowed", true},
		{"missing back capabilities", stageHost{}, "", false, "case", "allowed", false},
		{"missing CI", stageHost{}, delivery.TriggerObserve, false, "disabled", "allowed", false},
		{"observe", stageCI{}, delivery.TriggerObserve, false, "disabled", "allowed", true},
		{"no dispatch", stageCI{}, delivery.TriggerDispatch, false, "disabled", "allowed", false},
		{"dispatch", stageDispatch{}, delivery.TriggerDispatch, false, "disabled", "allowed", true},
	} {
		t.Run(tt.name, func(t *testing.T) {
			p := delivery.Project{WorkspaceID: "team", RepoID: "repo", Zone: zone.Secure, CIConnector: "host"}
			p.PRUsage, p.BackMergeMode = tt.usage, tt.back
			if tt.back != "disabled" {
				p.BackMergeMethod = "merge"
			}
			if tt.trigger != "" {
				p.Milestones = []delivery.ProjectMilestoneSpec{{Mode: delivery.MilestoneModeCIAuto, Trigger: tt.trigger}}
			}
			if policy.CheckGates(p, ws, tt.provider, tt.auto) != tt.valid {
				t.Fatalf("expected allowed=%v", tt.valid)
			}
		})
	}
}

func TestSoftwareStageSnapshot(t *testing.T) {
	reg, err := features.Builtins()
	if err != nil {
		t.Fatal(err)
	}
	svc := NewService(nil, nil)
	svc.WithCapabilities(reg)
	svc.WithWorkspaces(map[string]workspace.Workspace{"team": {ID: "team", Repositories: []string{"repo"}, Connectors: []string{"host"}}})
	svc.WithRepos(map[string]string{"repo": t.TempDir()})
	svc.WithProjects(map[string]delivery.Project{"p": {ProjectID: "p", WorkspaceID: "team", Zone: zone.Secure, RepoID: "repo"}})
	rel := delivery.Release{ProjectID: "p", WorkspaceID: "team", Zone: zone.Secure, TargetRepoID: "repo", BackMergePolicy: &delivery.BackMergePolicy{Connector: "host", BackMergeSettings: delivery.BackMergeSettings{BackMergeMode: "disabled", PRUsage: "forbidden"}}, TestSchedule: []delivery.TestMilestone{{Mode: delivery.MilestoneModeCIAuto, Trigger: delivery.TriggerObserve}}}
	if svc.checkStageExecution(rel, "p") == nil {
		t.Fatal("manual project replaced pinned CI gate")
	}
	svc.WithConnectors(map[string]port.ExternalConnector{"host": stageCI{}})
	if err := svc.checkStageExecution(rel, "p"); err != nil {
		t.Fatal(err)
	}
	rel.TargetIDs = []string{"p", "missing"}
	if svc.checkPlanStages(rel) == nil {
		t.Fatal("unchecked secondary target")
	}
	rel.TargetIDs = nil
	rel.IncludedCases = []string{"case"}
	rel.AutoMergePRs = true
	if svc.checkStageExecution(rel, "p") == nil {
		t.Fatal("forbidden auto merge accepted")
	}
	rel.AutoMergePRs = false
	svc.WithRepos(nil)
	if svc.checkStageExecution(rel, "p") == nil {
		t.Fatal("removed repository accepted")
	}
	rel.ProjectID = ""
	rel.TargetRepoID = ""
	if svc.checkStageExecution(rel, "") == nil {
		t.Fatal("repository-free software deployment accepted")
	}
}
