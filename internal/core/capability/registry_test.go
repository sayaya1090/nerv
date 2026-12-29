package capability

import (
	"slices"
	"testing"
)

func example(id, provides string) Descriptor {
	return Descriptor{ID: id, StepID: id, ContractVersion: 1, Version: "1.0.0", Modes: []string{Workspace}, Group: "extensions", LaterPath: "/settings", ExtensionPoints: []string{"onboarding"},
		Provides: []Ref{{provides, "1.0.0"}}, ConfigSchema: Schema{"object"}, I18n: I18n{"test.title", "test.summary", "test.on", "test.off", "test.short", "test.what", "test.define", "test.workflow"}}
}

func TestAlternativeProviders(t *testing.T) {
	var r Registry
	if got := r.Catalog(Workspace, nil); got == nil || len(got) != 0 {
		t.Fatal(got)
	}
	pr := example("example.pr", "pull_request.manage")
	pr.Requires = []Ref{{"repository.git", "^1.0.0"}, {"source_host.pull_request", "^1.0.0"}}
	pr.Optional = []Ref{{"ci.checks", "^1.0.0"}}
	pr.Permissions = []string{"repository.read", "pull_request.write"}
	pr.ConditionalRequires = []Conditional{{"gate", "enabled", []Ref{{"ci.checks", "1.0.0"}}}}
	pr.DependsOn = []string{"repo"}
	for _, d := range []Descriptor{pr, example("example.github", "source_host.pull_request"), example("example.gitlab", "source_host.pull_request")} {
		if err := r.Register(d); err != nil {
			t.Fatal(err)
		}
	}
	pr.Requires[0].Capability = "changed"
	pr.ConditionalRequires[0].Requires[0].Capability = "changed"
	grants := map[string]bool{"repository.read": true}
	if len(r.Catalog(Workspace, grants)) != 2 {
		t.Fatal("partial grant")
	}
	grants["pull_request.write"] = true
	got := r.Catalog(Workspace, grants)
	if len(got) != 3 || got[0].Requires[0].Capability != "repository.git" || got[0].ConditionalRequires[0].Requires[0].Capability != "ci.checks" || got[1].Provides[0] != got[2].Provides[0] {
		t.Fatal(got)
	}
	got[0].DependsOn[0] = "changed"
	if !slices.Equal(r.Catalog(Workspace, grants)[0].DependsOn, []string{"repo"}) {
		t.Fatal("mutable snapshot")
	}
	for _, d := range got {
		if !r.Unregister(d.ID) || r.Unregister(d.ID) {
			t.Fatal(d.ID)
		}
	}
	if len(r.Catalog(Workspace, grants)) != 0 {
		t.Fatal("leak")
	}
}

func TestInvalidRegistration(t *testing.T) {
	var r Registry
	good := example("example.one", "test.cap")
	if err := r.Register(good); err != nil {
		t.Fatal(err)
	}
	if r.Register(good) != ErrDuplicate {
		t.Fatal("duplicate id")
	}
	other := good
	other.ID = "example.two"
	if r.Register(other) != ErrDuplicate {
		t.Fatal("duplicate step")
	}
	other = good
	other.StepID = "example.other"
	other.Version = "2.0.0"
	if r.Register(other) != ErrDuplicate || r.Catalog(Workspace, nil)[0].Version != good.Version {
		t.Fatal("a new version must not overwrite an existing feature ID")
	}
	for name, mutate := range map[string]func(*Descriptor){
		"id":                   func(d *Descriptor) { d.ID = "X/Y" },
		"version":              func(d *Descriptor) { d.Version = "1.0" },
		"provides":             func(d *Descriptor) { d.Provides[0].Version = "^1.0.0" },
		"requires":             func(d *Descriptor) { d.Requires = []Ref{{"a", "latest"}} },
		"optional":             func(d *Descriptor) { d.Optional = []Ref{{"a", "*"}} },
		"conditional":          func(d *Descriptor) { d.ConditionalRequires = []Conditional{{Field: "x"}} },
		"conflicts":            func(d *Descriptor) { d.Conflicts = []Ref{{"", "1.0.0"}} },
		"permissions":          func(d *Descriptor) { d.Permissions = []string{"*"} },
		"mode":                 func(d *Descriptor) { d.Modes = []string{"all"} },
		"schema":               func(d *Descriptor) { d.ConfigSchema.Type = "script" },
		"key":                  func(d *Descriptor) { d.I18n.Title = "" },
		"depends":              func(d *Descriptor) { d.DependsOn = []string{d.ID} },
		"duplicate_dependency": func(d *Descriptor) { d.DependsOn = []string{"repo", "repo"} },
		"duplicate_mode":       func(d *Descriptor) { d.Modes = []string{Initial, Initial} },
		"duplicate_permission": func(d *Descriptor) { d.Permissions = []string{"repo.read", "repo.read"} },
		"conditional_range": func(d *Descriptor) {
			d.ConditionalRequires = []Conditional{{"gate", "enabled", []Ref{{"ci.checks", ">=1.0.0"}}}}
		},
		"prerelease":   func(d *Descriptor) { d.Version = "1.0.0-beta" },
		"leading_zero": func(d *Descriptor) { d.Version = "01.0.0" },
		"path":         func(d *Descriptor) { d.LaterPath = "//other" },
	} {
		t.Run(name, func(t *testing.T) {
			d := example("example.bad", "test.cap")
			mutate(&d)
			if err := r.Register(d); err != ErrInvalid {
				t.Fatal(err)
			}
		})
	}
	good.ContractVersion = 2
	if r.Register(good) != ErrVersion || len(r.Catalog(Workspace, nil)) != 1 {
		t.Fatal("invalid registration changed catalog")
	}
}
