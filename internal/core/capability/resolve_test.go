package capability

import (
	"slices"
	"testing"
)

func TestCapabilityVersions(t *testing.T) {
	for _, tt := range []struct {
		got, want string
		ok        bool
	}{
		{"1.0.0", "1.0.0", true}, {"1.0.1", "1.0.0", false}, {"1.10.0", "^1.2.3", true}, {"1.1.9", "^1.2.0", false}, {"2.0.0", "^1.1.1", false}, {"0.2.4", "^0.2.3", true}, {"0.3.0", "^0.2.3", false}, {"0.0.4", "^0.0.3", false}, {"alpha", "^1.0.0", false},
	} {
		if Compatible(tt.got, tt.want) != tt.ok {
			t.Error(tt)
		}
	}
}

func TestCapabilityResolution(t *testing.T) {
	const ability = "source_host.pull_request"
	need := Ref{ability, "^1.0.0"}
	host := example("example.github", ability)
	other := example("example.gitlab", ability)
	consumer := example("example.pr", "pull_request.manage")
	consumer.Requires = []Ref{need}
	on := Selection{Enabled: true}
	for _, tt := range []struct {
		name, code string
		edit       func(*Snapshot, *Descriptor, *Selection)
	}{
		{"missing", "missing_capability", func(s *Snapshot, _ *Descriptor, _ *Selection) { s.Features = nil }},
		{"disabled", "disabled", func(s *Snapshot, _ *Descriptor, _ *Selection) { delete(s.Current, host.ID) }},
		{"one", "", func(*Snapshot, *Descriptor, *Selection) {}},
		{"many", "provider_required", func(s *Snapshot, _ *Descriptor, _ *Selection) {
			s.Features = append(s.Features, other)
			s.Current[other.ID] = on
		}},
		{"pin", "", func(s *Snapshot, _ *Descriptor, v *Selection) {
			s.Features = append(s.Features, other)
			s.Current[other.ID] = on
			v.Providers = map[string]string{ability: other.ID}
		}},
		{"stale", "invalid_provider", func(_ *Snapshot, _ *Descriptor, v *Selection) { v.Providers = map[string]string{ability: other.ID} }},
		{"resource", "", func(s *Snapshot, _ *Descriptor, _ *Selection) {
			delete(s.Current, host.ID)
			s.Resources = map[string][]Ref{"existing": host.Provides}
		}},
		{"version", "incompatible_version", func(s *Snapshot, _ *Descriptor, _ *Selection) { s.Features[0].Provides = []Ref{{ability, "2.0.0"}} }},
		{"revoked", "missing_permission", func(s *Snapshot, _ *Descriptor, _ *Selection) { s.Features[0].Permissions = []string{"write"} }},
		{"conflict", "conflict", func(_ *Snapshot, d *Descriptor, _ *Selection) { d.Requires = nil; d.Conflicts = []Ref{need} }},
		{"optional", "", func(_ *Snapshot, d *Descriptor, _ *Selection) { d.Optional = []Ref{{"ci.checks", "1.0.0"}} }},
		{"conditional-off", "", func(_ *Snapshot, d *Descriptor, _ *Selection) {
			d.ConditionalRequires = []Conditional{{"gate", "on", []Ref{{"ci.checks", "1.0.0"}}}}
		}},
		{"conditional-on", "missing_capability", func(_ *Snapshot, d *Descriptor, v *Selection) {
			d.ConditionalRequires = []Conditional{{"gate", "on", []Ref{{"ci.checks", "1.0.0"}}}}
			v.Options = map[string]string{"gate": "on"}
		}},
		{"unknown-id", "unregistered", func(_ *Snapshot, d *Descriptor, _ *Selection) { d.DependsOn = []string{"missing"} }},
		{"cycle", "cycle", func(s *Snapshot, d *Descriptor, _ *Selection) { s.Features[0].DependsOn = []string{d.ID} }},
	} {
		t.Run(tt.name, func(t *testing.T) {
			s := Snapshot{Features: []Descriptor{host}, Current: map[string]Selection{host.ID: on}}
			d, v := consumer, on
			tt.edit(&s, &d, &v)
			s.Features = append(s.Features, d)
			r := Resolve(s, map[string]Selection{d.ID: v})
			if r.Valid() != (tt.code == "") || tt.code != "" && !slices.ContainsFunc(r.Issues, func(i Issue) bool { return i.Code == tt.code && len(i.Path) > 0 }) {
				t.Fatal(r)
			}
			if tt.name == "optional" && (len(r.Issues) != 1 || !r.Issues[0].Warning) {
				t.Fatal(r)
			}
			if tt.name == "many" && len(r.Issues[0].Candidates) != 2 {
				t.Fatal(r)
			}
			if tt.name == "conditional-on" && r.Issues[0].Field != "gate" {
				t.Fatal(r)
			}
			if tt.name == "cycle" && !slices.Equal(r.Issues[0].Path, []string{host.ID, d.ID, host.ID}) {
				t.Fatal(r)
			}
			if s.Current[d.ID].Enabled {
				t.Fatal("preview mutated source")
			}
		})
	}
}

func TestCapabilityDisableImpact(t *testing.T) {
	a, b, d := example("a", "one"), example("b", "two"), example("d", "three")
	b.DependsOn = []string{"a"}
	d.DependsOn = []string{"b"}
	s := Snapshot{Features: []Descriptor{a, b, d}, Current: map[string]Selection{"a": {Enabled: true}, "b": {Enabled: true}, "d": {Enabled: true}}}
	r := Resolve(s, map[string]Selection{"a": {}})
	if r.Valid() || !r.Next["d"].Enabled || !r.Next["b"].Enabled || !s.Current["a"].Enabled || !slices.Equal(r.Affected, []string{"a", "b", "d"}) || !slices.Equal(r.Issues[1].Path, []string{"d", "b", "a"}) {
		t.Fatal(r)
	}
	if !Resolve(s, map[string]Selection{"a": {}, "b": {}, "d": {}}).Valid() {
		t.Fatal("explicit disable rejected")
	}
}

func TestCapabilityKeepSavedChoice(t *testing.T) {
	d := example("consumer", "two")
	d.ConditionalRequires = []Conditional{{"gate", "on", []Ref{{"one", "1.0.0"}}}}
	s := Snapshot{Features: []Descriptor{d}, Resources: map[string][]Ref{"available": {{"one", "1.0.0"}}}, Current: map[string]Selection{d.ID: {Enabled: true, Options: map[string]string{"gate": "on"}, Providers: map[string]string{"one": "removed"}}}}
	r := Resolve(s, map[string]Selection{d.ID: {Enabled: true}})
	if r.Valid() || r.Issues[0].Code != "invalid_provider" {
		t.Fatal(r)
	}
	if !Resolve(s, map[string]Selection{d.ID: {Enabled: true, Providers: map[string]string{}}}).Valid() {
		t.Fatal("explicit unpin rejected")
	}
}
