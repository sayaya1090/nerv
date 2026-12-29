package web

import (
	"encoding/json"
	"fmt"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/sayaya1090/nerv/internal/adapter/features"
	"github.com/sayaya1090/nerv/internal/adapter/store/jsonl"
	"github.com/sayaya1090/nerv/internal/app"
	c "github.com/sayaya1090/nerv/internal/core/capability"
	"github.com/sayaya1090/nerv/internal/core/workspace"
	"github.com/sayaya1090/nerv/internal/port"
)

// A compiled test feature adds resources, options and a transition rule
// through registration alone. Its provider disappears when access is revoked.
type samplePolicy struct{}

func (samplePolicy) ValidOptions(options map[string]string) bool {
	return len(options) == 0 || len(options) == 1 && options["format"] == "short"
}

func (samplePolicy) Normalize(v, _ c.Selection, _ bool) (c.Selection, string) {
	if v.Options == nil {
		v.Options = map[string]string{"format": "short"}
	}
	return v, ""
}

func (samplePolicy) Resources(in port.FeatureInventory) port.FeatureResources {
	facts := port.FeatureResources{Instances: map[string][]c.Ref{}}
	for _, repo := range in.Repositories {
		facts.Instances["sample:"+repo] = []c.Ref{{Capability: "sample.source", Version: "1.0.0"}}
	}
	return facts
}

func TestFeaturePolicyRegistration(t *testing.T) {
	reg, err := features.Builtins()
	if err != nil {
		t.Fatal(err)
	}
	d := reg.Catalog(c.Workspace, nil)[0].Wire()
	d.ID, d.StepID = "sample", "sample"
	d.Provides = []c.Ref{{Capability: "sample.view", Version: "1.0.0"}}
	d.Policy = samplePolicy{}
	if err := reg.Register(d); err != nil {
		t.Fatal(err)
	}
	consumer := d.Wire()
	consumer.ID, consumer.StepID = "consumer", "consumer"
	consumer.Requires = []c.Ref{{Capability: "sample.source", Version: "^1.0.0"}}
	consumer.Provides = []c.Ref{{Capability: "sample.consumer", Version: "1.0.0"}}
	if err := reg.Register(consumer); err != nil {
		t.Fatal(err)
	}
	dir := t.TempDir()
	st, err := jsonl.New(dir)
	if err != nil {
		t.Fatal(err)
	}
	svc := app.NewService(st, nil).WithRepos(map[string]string{"r": dir})
	svc.WithCapabilities(reg)
	set := func(ids ...string) {
		svc.WithWorkspaces(map[string]workspace.Workspace{"team": {ID: "team", Repositories: ids}})
	}
	set("r")
	s, err := NewServer(svc, st, Config{Capabilities: reg, SessionToken: "mgr"})
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	call := func(method, revision, format string, status int) CapabilityChange {
		t.Helper()
		path := capabilitiesPath
		if method == "POST" {
			path = capabilityPreviewPath
		}
		body := fmt.Sprintf(`{"contract_version":1,"expected_revision":%q,"changes":{"sample":{"enabled":true,"options":{"format":%q}},"consumer":{"enabled":true,"providers":{"sample.source":"sample:r"}}}}`, revision, format)
		req := httptest.NewRequest(method, "http://localhost"+path+"?zone=secure&workspace_id=team", strings.NewReader(body))
		req.Header.Set("Origin", "http://localhost")
		req.Header.Set("X-Nerv-Token", "mgr")
		req.Header.Set("Content-Type", "application/json")
		w := httptest.NewRecorder()
		s.ServeHTTP(w, req)
		var out CapabilityChange
		if w.Code != status || json.Unmarshal(w.Body.Bytes(), &out) != nil {
			t.Fatalf("%d %s", w.Code, w.Body.String())
		}
		return out
	}
	call("POST", "", "unsafe", 400)
	preview := call("POST", "", "short", 200)
	if !preview.Valid || preview.Applied {
		t.Fatal(preview.Diagnostics)
	}
	set()
	call("PUT", preview.Revision, "short", 409)
	if call("POST", "", "short", 200).Valid {
		t.Fatal("lost resource still usable")
	}
	set("r")
	saved := call("PUT", preview.Revision, "short", 200)
	if !saved.Valid || !saved.Applied {
		t.Fatal(saved.Diagnostics)
	}
	if !reg.Unregister("sample") {
		t.Fatal("missing feature")
	}
	if call("POST", "", "short", 400).Applied {
		t.Fatal("removed policy accepted")
	}
}
