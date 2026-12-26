package app

import (
	"fmt"
	"github.com/sayaya1090/nerv/internal/core/workspace"
	"testing"

	"github.com/sayaya1090/nerv/internal/adapter/store/jsonl"
	"github.com/sayaya1090/nerv/internal/core/archetype"
	"github.com/sayaya1090/nerv/internal/core/work"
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
		_, finish := svc.registerActiveRun(ctx, ActiveRunInfo{CaseID: c.ID, RunID: tc.run, Zone: c.Zone, SeatID: "operator", Delegate: tc.start, Model: tc.start, SessionID: "test-session", Mode: "execute"})
		if tc.run == "before" {
			ref := work.Artifact{URI: "docs/result", Version: 1}
			svc.recordWorkArtifact(tc.run, c.ID, "operator", c.Zone, ref)
			svc.recordWorkArtifact(tc.run, c.ID, "operator", c.Zone, ref)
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
		replayed, _, err := reader.LoadCaseWithEvents(ctx, c.ID)
		if err != nil {
			t.Fatal(err)
		}
		visible := []WorkCase{{Case: replayed}}
		view := reader.WorkView(zone.Secure, "", visible, work.Query{}, "all", true)
		if len(view.Runs) != 4 || len(view.Items) != 1 {
			t.Fatal(view)
		}
		for _, r := range view.Runs {
			if r.Model != r.Delegate || r.StartedAt == "" || r.SessionID != "test-session" || r.WorkID != c.ID || r.WorkType != work.Case || r.Trigger != "execute" || (r.RunID == "before" && len(r.Artifacts) != 1) {
				t.Errorf("snapshot %+v", r)
			}
		}
		if got := reader.WorkView(zone.Open, "", visible, work.Query{}, "all", true); len(got.Runs)+len(got.Items) != 0 {
			t.Fatal(got)
		}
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

func TestWorkHistoryBeyondRecentWindow(t *testing.T) {
	st, err := jsonl.New(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	svc := NewService(st, nil)
	c, err := svc.OpenCase(t.Context(), "CASE-916", "audit", zone.Open, 30, 1)
	if err != nil {
		t.Fatal(err)
	}
	for i := 0; i < maxRecentCaseOutputs+3; i++ {
		entry := CaseAgentOutputEntry{CaseID: c.ID, RunID: fmt.Sprintf("run-%02d", i), TaskID: "allowed", SeatID: "qa", Zone: c.Zone, Status: OutputStatusCompleted, Excerpt: "done", Mode: "execute"}
		if i == 2 {
			entry.PreviousRunID = "run-01"
		}
		if i == 1 {
			entry.TaskID = "hidden"
		}
		if err := svc.RecordCaseAgentOutput(c.Zone, entry); err != nil {
			t.Fatal(err)
		}
	}
	source := WorkCase{Case: c, PublicTasks: map[string]bool{"allowed": true}, Active: []ActiveRunInfo{{CaseID: c.ID, RunID: "run-00", TaskID: "allowed", Zone: c.Zone}}}
	view := svc.WorkView(zone.Open, "", []WorkCase{source}, work.Query{}, "all", true)
	for _, r := range view.Runs {
		if r.PreviousRunID == "run-01" {
			t.Fatal("hidden predecessor exposed")
		}
	}
	if view.Total != maxRecentCaseOutputs+2 {
		t.Fatal(view.Total)
	}
	old := svc.WorkView(zone.Open, "", []WorkCase{source}, work.Query{RunID: "run-00"}, "all", true)
	if len(old.Runs) != 1 || old.Runs[0].Status != "completed" {
		t.Fatalf("old run %+v", old)
	}
	svc.WithWorkspaces(map[string]workspace.Workspace{"a": {ID: "a", Seats: []string{"qa"}}})
	sc := svc.Scheduler()
	sc.mu.Lock()
	sc.upsertRoutineRunLocked(RoutineRunRecord{RunID: "RRUN-old", RoutineID: "daily", SeatID: "qa", Zone: zone.Open})
	sc.mu.Unlock()
	for _, tc := range []struct {
		ws   string
		want int
	}{{"a", 1}, {"b", 0}} {
		if got := svc.WorkView(zone.Open, tc.ws, nil, work.Query{RunID: "RRUN-old"}, "all", true); got.Total != tc.want {
			t.Fatalf("legacy %s: %+v", tc.ws, got)
		}
	}
}

func TestWorkLegacyAndEmptyCaseOutput(t *testing.T) {
	st, err := jsonl.New(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	svc := NewService(st, nil)
	c, err := svc.OpenCase(t.Context(), "CASE-918", "test", zone.Secure, 30, 1)
	if err != nil {
		t.Fatal(err)
	}
	for _, o := range []CaseAgentOutputEntry{
		{OutputID: "old-output", Excerpt: "legacy"},
		{RunID: "no-text", Status: OutputStatusCompleted},
	} {
		o.CaseID, o.Zone = c.ID, c.Zone
		if err := svc.RecordCaseAgentOutput(c.Zone, o); err != nil {
			t.Fatal(err)
		}
	}
	reader := NewService(st, nil)
	view := reader.WorkView(c.Zone, "", []WorkCase{{Case: c}}, work.Query{}, "all", true)
	if view.Total != 2 {
		t.Fatal(view)
	}
	for _, r := range view.Runs {
		if r.Delegate != "" || r.Model != "" || r.Attempt != "" || r.StartedAt != "" {
			t.Fatal(r)
		}
		if r.RunID == "no-text" && (r.Status != "incomplete" || r.Error != "empty_response") {
			t.Fatal(r)
		}
		if r.RunID != "no-text" && r.RunID != "old-output" {
			t.Fatal(r)
		}
	}
}

func TestWorkSourceRequiresVisibleEvidence(t *testing.T) {
	st, err := jsonl.New(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	svc := NewService(st, nil)
	c, err := svc.OpenCase(t.Context(), "CASE-920", "legacy", zone.Open, 30, 1)
	if err != nil {
		t.Fatal(err)
	}
	c.WorkspaceID = "a"
	c.SourceRoutineID = "daily"
	sc := svc.Scheduler()
	sc.routines["daily"] = &CompanionRoutine{ID: "daily", SeatID: "now", WorkspaceID: "a", Zone: zone.Open, LastRunID: "latest", LastStatus: RoutineStatusDisabled}
	sc.routineRuns = []RoutineRunRecord{
		{RunID: "latest", RoutineID: "daily", SeatID: "before", WorkspaceID: "a", Zone: zone.Open},
		{RunID: "private", RoutineID: "daily", WorkspaceID: "a", Zone: zone.Secure},
		{RunID: "foreign", RoutineID: "daily", WorkspaceID: "b", Zone: zone.Open},
	}
	for _, id := range []string{"", "private", "foreign", "expired"} {
		c.SourceRoutineRunID = id
		got := svc.WorkView(zone.Open, "a", []WorkCase{{Case: c}}, work.Query{}, "all", true)
		if len(got.Items) != 2 || got.Items[0].SourceRoutineID != "daily" || got.Items[0].SourceRoutineRunID != "" ||
			got.Items[1].Status != "disabled" || got.Items[1].SeatID != "now" || got.Total != 1 || got.Runs[0].SeatID != "before" || len(got.Runs[0].DerivedCaseIDs) != 0 {
			t.Fatal(got)
		}
	}
}
