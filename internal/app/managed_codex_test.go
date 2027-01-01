package app

import (
	"context"
	"encoding/json"
	"errors"
	"testing"
	"time"

	"github.com/sayaya1090/nerv/internal/adapter/declass"
	"github.com/sayaya1090/nerv/internal/adapter/store/jsonl"
	"github.com/sayaya1090/nerv/internal/core/archetype"
	"github.com/sayaya1090/nerv/internal/core/workspace"
	"github.com/sayaya1090/nerv/internal/core/zone"
	"github.com/sayaya1090/nerv/internal/port"
)

type managedFixture struct {
	port.ManagedCodex
	calls int
}

func (m *managedFixture) Research(ctx context.Context, b port.ManagedBinding, ep zone.EndpointProfile, prompt string, check func() error) (port.RunOutput, error) {
	if b.Workspace != "oh-my-codemate" || b.Seat != "harness-researcher" || b.Model != "fixture" || b.Profile != ep.Name || check() != nil {
		return port.RunOutput{}, errors.New("wrong binding")
	}
	if _, err := port.CasePeerTools(ctx)(ctx, "nerv_hub_publish_artifact", json.RawMessage(`{"name":"research/other","content":"denied"}`)); err == nil {
		return port.RunOutput{}, errors.New("unexpected target")
	}
	m.calls++
	args, _ := json.Marshal(map[string]string{"name": trendsURI, "content": "mock research"})
	_, err := port.CasePeerTools(ctx)(ctx, "nerv_hub_publish_artifact", args)
	return port.RunOutput{Text: "published"}, err
}

type managedTestRuntime struct {
	stubRoutineRunDelegate
	available bool
}

func (r *managedTestRuntime) RuntimePlugin() (port.RuntimePlugin, bool) {
	return port.RuntimePlugin{Available: r.available}, true
}

func TestManagedCodexRoutine(t *testing.T) {
	ctx := t.Context()
	st, err := jsonl.New(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	seat := archetype.Seat{SeatID: "harness-researcher", Zone: zone.Open, Delegate: "codex", Model: "fixture", ArchetypeID: archetype.ExternalResearch, AllowedNamespaces: []string{"research/"}, EndpointProfile: "research"}
	ep := zone.EndpointProfile{Name: seat.EndpointProfile, Zone: zone.Open, AuthMode: zone.AuthModeManagedCodex, Harnesses: []string{"codex"}, AllowedDomains: []string{"chatgpt.com"}, FallbackModel: seat.Model, Capabilities: []string{"web_egress"}}
	m := &managedFixture{}
	runtime := &managedTestRuntime{available: true}
	s := NewService(st, declass.New()).WithDeploymentTier("hybrid-zones").WithExecutionEngine(nil, nil, map[string]port.DelegateAdapter{"codex": runtime}).WithEndpoints([]zone.EndpointProfile{ep})
	s.WithManagedCodex(m)
	if err := s.ProvisionSeat(ctx, seat, ep); err != nil {
		t.Fatal(err)
	}
	const ws = "oh-my-codemate"
	s.WithWorkspaces(map[string]workspace.Workspace{ws: {ID: ws, Seats: []string{seat.SeatID}}})
	binding := port.ManagedBinding{Workspace: ws, Seat: seat.SeatID, Profile: ep.Name, Model: seat.Model}
	blocked := ep
	blocked.AllowedDomains = nil
	s.WithEndpoints([]zone.EndpointProfile{blocked})
	if _, err := s.managedProfile(ctx, binding); err == nil || err.Error() != "codex_domain_denied" {
		t.Fatalf("missing model service domain: %v", err)
	}
	s.WithEndpoints([]zone.EndpointProfile{ep})
	runtime.available = false
	if _, err := s.managedProfile(ctx, binding); err == nil || err.Error() != "codex_runtime_unavailable" {
		t.Fatalf("unavailable Codex runtime allowed: %v", err)
	}
	runtime.available = true
	if s.defaultZoneEndpoint(zone.Open) != nil {
		t.Fatal("implicit subscription")
	}
	if _, err := s.managedInquiry(ctx, "other", port.ConsultRequest{Zone: zone.Open, SeatID: seat.SeatID, Endpoint: &ep}); err == nil {
		t.Fatal("cross workspace")
	}
	rt, err := s.UpsertCompanionRoutine(ctx, CompanionRoutine{ID: "ai-oh-my-codemate", WorkspaceID: ws, SeatID: seat.SeatID, Zone: zone.Open, Title: "research", Prompt: "fixture", Schedule: "0 9 * * *", Enabled: true, ArtifactURI: trendsURI})
	if err != nil {
		t.Fatal(err)
	}
	var last string
	for v := 1; v <= 2; v++ {
		if v == 1 {
			rt, err = s.TriggerRoutineNow(ctx, rt.ID)
			if err != nil {
				t.Fatal(err, rt.LastError)
			}
		} else {
			next, err := time.Parse(time.RFC3339, rt.NextRunAt)
			if err != nil {
				t.Fatal(err)
			}
			s.Scheduler().EvaluateDueRoutines(ctx, next.Add(time.Second))
			rt = s.ListCompanionRoutines(zone.Open, ws, seat.SeatID)[0]
		}
		_, rec, err := st.ReadContent(ctx, zone.Open, trendsURI)
		if err != nil || m.calls != v || rt.LastRunID == last || rt.LastStatus != "ok" || rec.Version != v || rec.SourceRoutineRunID != rt.LastRunID {
			t.Fatalf("run %d %+v %v", v, rt, err)
		}
		t.Logf("mock %s@v%d source=%s", trendsURI, v, rt.LastRunID)
		last = rt.LastRunID
	}
}
