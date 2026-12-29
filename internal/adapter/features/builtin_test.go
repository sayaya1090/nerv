package features_test

import (
	"encoding/json"
	"os"
	"reflect"
	"slices"
	"testing"

	"github.com/sayaya1090/nerv/internal/adapter/features"
	c "github.com/sayaya1090/nerv/internal/core/capability"
)

func TestCapabilityBuiltinLifecycle(t *testing.T) {
	r, err := features.Builtins()
	if err != nil {
		t.Fatal(err)
	}
	ids := []string{"repo", "seats", "connector", "stages", "endpoint", "vault"}
	original := r.Catalog(c.Initial, nil)
	for _, tc := range []struct {
		mode  string
		count int
	}{{c.Initial, 6}, {c.Workspace, 4}, {c.Join, 2}} {
		t.Run(tc.mode, func(t *testing.T) {
			got := r.Catalog(tc.mode, nil)
			if len(got) != tc.count {
				t.Fatalf("got %d, want %d", len(got), tc.count)
			}
			for i, d := range got {
				if d.ID != ids[i] || d.StepID != ids[i] || d.Order != 10*(i+1) || d.Validate() != nil {
					t.Fatalf("position %d: %+v", i, d)
				}
			}
			t.Logf("%s %v", tc.mode, ids[:tc.count])
		})
	}
	for _, id := range ids {
		if !r.Unregister(id) || r.Unregister(id) {
			t.Fatal(id)
		}
	}
	for _, mode := range []string{c.Initial, c.Workspace, c.Join} {
		if got := r.Catalog(mode, nil); got == nil || len(got) != 0 {
			t.Fatalf("%s: %+v", mode, got)
		}
	}
	for _, d := range original {
		if err := r.Register(d); err != nil {
			t.Fatal(err)
		}
	}
	if !reflect.DeepEqual(original, r.Catalog(c.Initial, nil)) {
		t.Fatal("builtin declarations changed on re-registration")
	}
}

func TestCapabilityProviderExamples(t *testing.T) {
	raw, err := os.ReadFile("../../../docs/onboarding/capability-providers-v1.json")
	if err != nil {
		t.Fatal(err)
	}
	var ds []c.Descriptor
	if err := json.Unmarshal(raw, &ds); err != nil {
		t.Fatal(err)
	}
	if len(ds) != 3 {
		t.Fatal(len(ds))
	}
	r, err := features.Builtins()
	if err != nil {
		t.Fatal(err)
	}
	before := r.Catalog(c.Workspace, nil)
	for i, id := range []string{"example.github", "example.gitlab", "example.pr"} {
		if ds[i].ID != id {
			t.Fatal(ds[i].ID)
		}
		if err := r.Register(ds[i]); err != nil {
			t.Fatal(id, err)
		}
	}
	host := c.Ref{Capability: "source_host.pull_request", Version: "1.0.0"}
	for _, d := range ds[:2] {
		if !slices.Equal(d.Provides, []c.Ref{host}) {
			t.Fatal(d.ID, d.Provides)
		}
	}
	grants := map[string]bool{"repository.read": true}
	if got := r.Catalog(c.Workspace, grants); len(got) != len(before)+2 {
		t.Fatal("partial grant exposed PR", got)
	}
	grants["pull_request.write"] = true
	got := r.Catalog(c.Workspace, grants)
	if len(got) != len(before)+3 {
		t.Fatal("full grant", got)
	}
	pr := got[len(got)-1]
	if pr.ID != "example.pr" || !slices.Equal(pr.DependsOn, []string{"repo"}) ||
		!slices.Equal(pr.Requires, []c.Ref{{Capability: "repository.git", Version: "^1.0.0"}, {Capability: host.Capability, Version: "^1.0.0"}}) ||
		!slices.Equal(pr.Optional, []c.Ref{{Capability: "ci.checks", Version: "^1.0.0"}}) {
		t.Fatal(pr)
	}
	if len(r.Catalog(c.Join, grants)) != 2 {
		t.Fatal("mock providers exposed during cluster join")
	}
	for _, d := range ds {
		if !r.Unregister(d.ID) {
			t.Fatal(d.ID)
		}
	}
	if !reflect.DeepEqual(before, r.Catalog(c.Workspace, grants)) {
		t.Fatal("builtin catalog changed")
	}
}
