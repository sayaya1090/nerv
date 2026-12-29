package app

import (
	"context"
	"errors"
	"sync"
	"testing"

	"github.com/sayaya1090/nerv/internal/adapter/features"
	"github.com/sayaya1090/nerv/internal/adapter/store/jsonl"
	c "github.com/sayaya1090/nerv/internal/core/capability"
	"github.com/sayaya1090/nerv/internal/core/delivery"
	"github.com/sayaya1090/nerv/internal/core/workspace"
	"github.com/sayaya1090/nerv/internal/core/zone"
)

type capabilityMemory struct {
	mu sync.Mutex
	s  c.Snapshot
}

func (m *capabilityMemory) Update(ctx context.Context, fn func(c.Snapshot) (map[string]c.Selection, error)) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	next, err := fn(m.s)
	if err != nil {
		return err
	}
	m.s.Current = next
	m.s.Revision += "+"
	return nil
}
func TestCapabilityApply(t *testing.T) {
	r, err := features.Builtins()
	if err != nil {
		t.Fatal(err)
	}
	m := &capabilityMemory{s: c.Snapshot{Revision: "1", Features: r.Catalog(c.Workspace, nil)}}
	if !errors.Is(ApplyCapabilities(t.Context(), m, "1", map[string]c.Selection{"repo": {Enabled: true}, "stages": {Enabled: true}}), ErrCapabilityDenied) || len(m.s.Current) != 0 {
		t.Fatal("declaration substituted for repository")
	}
	change := map[string]c.Selection{"repo": {Enabled: true}, "seats": {Enabled: true}}
	if !c.Resolve(m.s, change).Valid() {
		t.Fatal("preview")
	}
	m.s.Features[1].Permissions = []string{"seat.write"}
	if !errors.Is(ApplyCapabilities(t.Context(), m, "1", change), ErrCapabilityDenied) || len(m.s.Current) != 0 {
		t.Fatal("partial save after revocation")
	}
	m.s.Grants = map[string]bool{"seat.write": true}
	results := make(chan error, 2)
	for range 2 {
		go func() { results <- ApplyCapabilities(t.Context(), m, "1", change) }()
	}
	first, second := <-results, <-results
	if first != nil || !errors.Is(second, ErrCapabilityConflict) {
		if second != nil || !errors.Is(first, ErrCapabilityConflict) {
			t.Fatal(first, second)
		}
	}
	if len(m.s.Current) != 2 {
		t.Fatal(m.s)
	}
}

func TestCapabilityStageExecution(t *testing.T) {
	r, err := features.Builtins()
	if err != nil {
		t.Fatal(err)
	}
	st, err := jsonl.New(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	svc := NewService(st, nil).WithRepos(map[string]string{"r": t.TempDir()})
	svc.WithCapabilities(r)
	svc.WithWorkspaces(map[string]workspace.Workspace{"team": {ID: "team", Repositories: []string{"r"}}})
	p := delivery.Project{ProjectID: "stage", Name: "Test", WorkspaceID: "team", RepoID: "r", Zone: zone.Secure, DefaultBranch: "main", DefaultEnvironment: delivery.EnvStaging}
	if _, err := svc.UpsertProject(t.Context(), p); err != nil {
		t.Fatal(err)
	}
	rel := delivery.Release{ProjectID: "stage", WorkspaceID: "team", TargetRepoID: "r", Zone: zone.Secure}
	if err := svc.checkStageExecution(rel, "stage"); err != nil {
		t.Fatal(err)
	}
	svc.WithWorkspaces(map[string]workspace.Workspace{"team": {ID: "team"}})
	if !errors.Is(svc.checkStageExecution(rel, ""), ErrCapabilityDenied) {
		t.Fatal("revoked workspace")
	}
	svc.WithWorkspaces(map[string]workspace.Workspace{"team": {ID: "team", Repositories: []string{"r"}}})
	r.Unregister("stages")
	if !errors.Is(svc.checkStageExecution(rel, "stage"), ErrCapabilityDenied) {
		t.Fatal("unregistered stage")
	}
	p.Name = "new"
	if _, err := svc.UpsertProject(t.Context(), p); !errors.Is(err, ErrCapabilityDenied) {
		t.Fatal(err)
	}
	if saved, _ := svc.GetProject("stage", zone.Secure); saved.Name != "Test" {
		t.Fatal("partial update")
	}
}
