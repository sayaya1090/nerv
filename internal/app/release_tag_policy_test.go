package app

import (
	"context"
	"encoding/json"
	"errors"
	"github.com/sayaya1090/nerv/internal/core/delivery"
	"github.com/sayaya1090/nerv/internal/core/zone"
	"github.com/sayaya1090/nerv/internal/port"
	"strings"
	"testing"
)

type policyTagCheck struct {
	port.ExternalConnector
	target, tag, sha string
	err              error
}

func (c *policyTagCheck) Target() string  { return c.target }
func (c *policyTagCheck) Zone() zone.Zone { return zone.Open }
func (c *policyTagCheck) CheckReleaseWorkflow(context.Context, string, string, map[string]string) error {
	return errors.New("legacy filename check called")
}
func (c *policyTagCheck) CheckReleaseTag(_ context.Context, tag, sha string) error {
	c.tag, c.sha = tag, sha
	return c.err
}

func TestPinnedTagPreflight(t *testing.T) {
	sha := strings.Repeat("a", 40)
	ci := &policyTagCheck{target: "org/catalog"}
	p := delivery.TagPolicy{StageID: "stable", MilestoneID: "publish", Workflow: "ship.yaml", VersionInput: "release", SHAInput: "revision", Prefix: "rel-"}
	m := delivery.TestMilestone{MilestoneID: p.MilestoneID, StageID: p.StageID, Workflow: p.Workflow, Trigger: delivery.TriggerDispatch, Mode: delivery.MilestoneModeCIAuto, WorkflowInputs: map[string]string{"revision": "{candidate_sha}", "release": "{version}"}}
	orig := delivery.Release{Version: "2", Zone: zone.Open, Policy: &delivery.ReleasePolicy{Repo: ci.target, Tag: &p}, Deployment: delivery.DeploymentPlan{CandidateSHA: sha}, TestSchedule: []delivery.TestMilestone{m}}
	raw, err := json.Marshal(orig)
	if err != nil {
		t.Fatal(err)
	}
	p.Workflow = "renamed.yaml"
	var r delivery.Release
	if err = json.Unmarshal(raw, &r); err != nil {
		t.Fatal(err)
	}
	s := NewService(nil, nil)
	inputs := map[string]string{"revision": sha, "release": "2"}
	check := func() error { return s.checkReleaseDispatch(t.Context(), ci, &r, &r.TestSchedule[0], inputs) }
	ci.err = errors.New("conflicting tag")
	if !errors.Is(check(), ci.err) || ci.tag != "rel-2" || ci.sha != sha {
		t.Fatal("expected remote conflict on pinned release tag")
	}
	ci.err = nil
	if err = check(); err != nil {
		t.Fatal(err)
	}
	ci.tag = ""
	ci.target = "other/catalog"
	if check() == nil {
		t.Fatal("accepted redirected connector")
	}
	ci.target = "org/catalog"
	inputs["revision"] = strings.Repeat("b", 40)
	if check() == nil {
		t.Fatal("accepted changed candidate")
	}
	inputs["revision"] = sha
	inputs["release"] = "3"
	if check() == nil {
		t.Fatal("accepted changed version")
	}
	inputs["release"] = "2"
	r.TestSchedule[0].WorkflowInputs["revision"] = "other"
	if check() == nil {
		t.Fatal("accepted changed mapping")
	}
	r.TestSchedule[0].WorkflowInputs["revision"] = "{candidate_sha}"
	r.TestSchedule = append(r.TestSchedule, delivery.TestMilestone{MilestoneID: "other", Workflow: ".github/workflows/ship.yaml", Trigger: delivery.TriggerDispatch})
	if check() == nil {
		t.Fatal("accepted alias dispatch")
	}
	r.Policy.Tag = nil
	r.TestSchedule[0].Workflow = "release-tag.yml"
	if err = check(); err != nil || ci.tag != "" {
		t.Fatalf("unrelated workflow: %v tag %s", err, ci.tag)
	}
}
