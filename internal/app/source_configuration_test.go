package app

import (
	"slices"
	"testing"

	"github.com/sayaya1090/nerv/internal/core/delivery"
	"github.com/sayaya1090/nerv/internal/core/workspace"
	"github.com/sayaya1090/nerv/internal/core/zone"
	"github.com/sayaya1090/nerv/internal/port"
)

func TestSourceConfigurationScope(t *testing.T) {
	f := new(fakeBackMergeConnector)
	f.name, f.target = "gh", "owner/repo"
	s := NewService(nil, nil).WithRepos(map[string]string{"repo": "fixture"}).WithConnectors(map[string]port.ExternalConnector{"gh": f})
	ws := workspace.Workspace{ID: "one", Repositories: []string{"repo"}, Connectors: []string{"gh"}}
	s.WithWorkspaces(map[string]workspace.Workspace{"one": ws, "two": {ID: "two", Repositories: ws.Repositories, Connectors: ws.Connectors}})
	p := delivery.Project{WorkspaceID: "one", RepoID: "repo", CIConnector: "gh", Zone: zone.Secure}
	s.WithProjects(map[string]delivery.Project{"a": p, "b": p})
	s.BindPackageExecution(func(zone.Zone, string, port.PackageOperation) bool { return true })
	check := func(id, provider string, allowed bool, want ...string) {
		t.Helper()
		got, ok := s.SourceConfiguration(id, provider)
		if ok != allowed || !slices.Equal(got, want) {
			t.Fatalf("%s %s %v %v", id, provider, ok, got)
		}
	}
	check("one", "github", true, "owner/repo")
	s.WithDeploymentTier("airgapped")
	check("one", "github", false)
	s.WithDeploymentTier("vpc-private")
	check("one", "github", true)
	s.WithDeploymentTier("standard")
	check("two", "github", true)
	check("invalid", "github", false)
	check("one", "other", true)
	f.target = "https://secret@example.org/repo"
	check("one", "github", true)
	f.target = "owner/repo"
	ws.Connectors = nil
	s.WithWorkspaces(map[string]workspace.Workspace{"one": ws})
	check("one", "github", true)
	ws.Connectors = []string{"gh"}
	ws.Repositories = nil
	s.WithWorkspaces(map[string]workspace.Workspace{"one": ws})
	check("one", "github", true)
	s.BindPackageExecution(func(zone.Zone, string, port.PackageOperation) bool { return false })
	check("one", "github", false)
}
