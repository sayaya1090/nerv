package app

import (
	"testing"

	"github.com/sayaya1090/nerv/internal/adapter/store/jsonl"
	"github.com/sayaya1090/nerv/internal/core/archetype"
	"github.com/sayaya1090/nerv/internal/core/zone"
)

func TestCaseOutputDelegateSurvivesRoutingChangeAndRestart(t *testing.T) {
	root := t.TempDir()
	open := func() *Service {
		st, err := jsonl.New(root)
		if err != nil {
			t.Fatal(err)
		}
		return NewService(st, nil)
	}
	svc := open()
	ctx := t.Context()
	c, err := svc.OpenCase(ctx, "CASE-909", "routing", zone.Secure, 30, 1)
	if err != nil {
		t.Fatal(err)
	}
	seat := archetype.Seat{SeatID: "operator", Zone: c.Zone, Delegate: "agy", ArchetypeID: archetype.BackendDev, AllowedNamespaces: []string{"services/**"}}
	if err := svc.ProvisionSeat(ctx, seat, zone.EndpointProfile{}); err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct {
		run, start, reported string
		status               OutputStatus
	}{
		{"stop", "agy", "", OutputStatusInterrupted},
		{"before", "agy", "codex", OutputStatusCompleted},
		{"after", "codex", "", OutputStatusFailed},
		{"legacy", "", "", OutputStatusCompleted},
	} {
		if tc.start != "" {
			seats, err := svc.ListSeats(ctx, c.Zone)
			if err != nil || seats["operator"].Delegate != tc.start {
				t.Fatalf("seat before %s: %v, %v", tc.run, seats, err)
			}
		}
		_, finish := svc.registerActiveRun(ctx, ActiveRunInfo{CaseID: c.ID, RunID: tc.run, Zone: c.Zone, SeatID: "operator", Delegate: tc.start, Mode: "execute"})
		if tc.run == "before" {
			if err := svc.SwitchSeatDelegate(ctx, "operator", c.Zone, "codex", "test switch", ""); err != nil {
				t.Fatal(err)
			}
		}
		err := svc.RecordCaseAgentOutput(c.Zone, CaseAgentOutputEntry{CaseID: c.ID, RunID: tc.run, Zone: c.Zone, SeatID: "operator", Delegate: tc.reported, Status: tc.status, Excerpt: "output", Mode: "execute"})
		finish()
		if err != nil {
			t.Fatal(err)
		}
	}
	for _, reader := range []*Service{svc, open()} {
		rows, err := reader.ListCaseAgentOutputs(ctx, c.ID, c.Zone)
		if err != nil {
			t.Fatal(err)
		}
		want := map[string]string{"before": "agy", "stop": "agy", "after": "codex", "legacy": ""}
		for _, row := range rows {
			if expected, ok := want[row.RunID]; !ok || row.Delegate != expected {
				t.Errorf("run %q delegate %q, want %q", row.RunID, row.Delegate, expected)
			}
			delete(want, row.RunID)
		}
		if len(want) > 0 {
			t.Fatalf("missing runs %v", want)
		}
	}
}

func TestRestoreRunDelegatesRequiresUnambiguousEvidence(t *testing.T) {
	row := CaseAgentOutputEntry{CaseID: "C", SeatID: "operator", Zone: zone.Secure, RunID: "r"}
	evidence := row
	evidence.Delegate = "agy"
	conflict := evidence
	conflict.Delegate = "codex"
	for _, tc := range []struct {
		change func(*CaseAgentOutputEntry)
		want   string
	}{
		{func(o *CaseAgentOutputEntry) {}, "agy"},
		{func(o *CaseAgentOutputEntry) { o.Zone = zone.Open }, ""},
		{func(o *CaseAgentOutputEntry) { o.SeatID = "other" }, ""},
		{func(o *CaseAgentOutputEntry) { o.CaseID = "other" }, ""},
		{func(o *CaseAgentOutputEntry) { o.RunID = "other" }, ""},
	} {
		entries := []CaseAgentOutputEntry{row, evidence}
		tc.change(&entries[1])
		restoreRunDelegates(entries)
		if entries[0].Delegate != tc.want {
			t.Errorf("unexpected inference %+v", entries)
		}
	}
	entries := []CaseAgentOutputEntry{evidence, row, conflict, evidence}
	restoreRunDelegates(entries)
	if entries[1].Delegate != "" {
		t.Fatal("conflicting evidence must remain unknown")
	}
}
