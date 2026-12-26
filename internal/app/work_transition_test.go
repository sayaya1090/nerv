package app

import (
	"os"
	"path/filepath"
	"reflect"
	"testing"

	"github.com/sayaya1090/nerv/internal/adapter/store/jsonl"
	"github.com/sayaya1090/nerv/internal/core/work"
	"github.com/sayaya1090/nerv/internal/core/zone"
)

// The literal records deliberately omit fields introduced with WorkRun.
func TestWorkTransitionReplay(t *testing.T) {
	root := t.TempDir()
	ctx := t.Context()
	open := func() *Service {
		st, err := jsonl.New(root)
		if err != nil {
			t.Fatal(err)
		}
		return NewService(st, nil)
	}
	svc := open()
	c, err := svc.OpenCase(ctx, "CASE-922", "transition", zone.Secure, 30, 1)
	if err != nil {
		t.Fatal(err)
	}
	sc := svc.Scheduler()
	put := func(path, body string) {
		if err := os.MkdirAll(filepath.Dir(path), 0700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, []byte(body), 0600); err != nil {
			t.Fatal(err)
		}
	}
	output := svc.caseOutputFilePath(c.Zone, c.ID)
	put(output, `{"output_id":"legacy","case_id":"CASE-922","seat_id":"qa","zone":"secure","created_at":"2026-01-01T00:00:00Z","status":"completed","excerpt":"done"}
`)
	put(sc.routinesPath(), `[{"id":"daily","seat_id":"qa","zone":"secure","enabled":true,"last_status":"ok","title":"daily"}]`)
	put(sc.routineRunsPath(), `[{"run_id":"RRUN-old","routine_id":"daily","routine_title":"daily","seat_id":"qa","zone":"secure","started_at":"2026-01-02T00:00:00Z","status":"backoff","cost_usd":0.4,"artifacts":[{"uri":"reports/a","version":1,"title":"Daily Audit"}]}]`)
	svc = open()
	sc = svc.Scheduler()
	docs := []work.Artifact{{URI: "reports/b", Version: 2, Title: "New Audit"}}
	if err := svc.RecordCaseAgentOutput(c.Zone, CaseAgentOutputEntry{RunID: "solve-2", CaseID: c.ID, SeatID: "qa", Zone: c.Zone, Delegate: "codex", Status: OutputStatusInterrupted, Excerpt: "stopped", CostUSD: 0.2, TokensUsed: 8, Artifacts: docs}); err != nil {
		t.Fatal(err)
	}
	sc.upsertRoutineRunLocked(RoutineRunRecord{RunID: "RRUN-new", RoutineID: "daily", SeatID: "qa", Zone: c.Zone, Status: RoutineStatusOK, StartedAt: "2026-01-03T00:00:00Z", Delegate: "codex", TokensUsed: 9, CostUSD: 0.3, Artifacts: docs})
	saved := map[string]string{}
	for _, p := range []string{output, sc.routinesPath(), sc.routineRunsPath()} {
		b, err := os.ReadFile(p)
		if err != nil {
			t.Fatal(err)
		}
		saved[p] = string(b)
	}
	var before []work.WorkRun
	for pass := 0; pass < 2; pass++ {
		if pass > 0 {
			svc = open()
		}
		loaded, err := svc.LoadCase(ctx, c.ID)
		if err != nil {
			t.Fatal(err)
		}
		cases := []WorkCase{{Case: loaded}}
		outputs, err := svc.ListCaseAgentOutputs(ctx, c.ID, c.Zone)
		if err != nil {
			t.Fatal(err)
		}
		old := svc.ListRoutineRuns(c.Zone, RoutineRunQuery{})
		view := svc.WorkView(c.Zone, "", cases, work.Query{}, "all", true)
		if len(view.Items) != 1+len(svc.ListCompanionRoutines(c.Zone, "", "")) || view.Total != 4 || len(outputs) != 2 || old.Total != 2 {
			t.Fatal(view)
		}
		check := func(id, status, delegate string, cost float64, tokens int, refs []work.Artifact) {
			t.Helper()
			got := svc.WorkView(c.Zone, "", cases, work.Query{RunID: id}, "all", true)
			if got.Total != 1 {
				t.Fatal(id, got)
			}
			r := got.Runs[0]
			if r.Status != status || r.Delegate != delegate || r.CostUSD != cost || r.TokensUsed != tokens || !reflect.DeepEqual(r.Artifacts, refs) {
				t.Fatal(r)
			}
		}
		for _, o := range outputs {
			check(firstNonEmptyStr(o.RunID, o.OutputID), string(o.Status), o.Delegate, o.CostUSD, o.TokensUsed, o.Artifacts)
		}
		for _, r := range old.Runs {
			check(r.RunID, string(r.Status), r.Delegate, r.CostUSD, r.TokensUsed, r.Artifacts)
		}
		for _, status := range []string{"error", "failed", "BACKOFF", "all"} {
			legacy := svc.ListRoutineRuns(c.Zone, RoutineRunQuery{Status: status, Query: "daily AUDIT"})
			page := svc.WorkView(c.Zone, "", cases, work.Query{Kind: work.Routine, Status: status, Search: "daily AUDIT"}, "all", true)
			if legacy.Total != 1 || page.Total != legacy.Total || page.Runs[0].RunID != legacy.Runs[0].RunID {
				t.Fatal(status, page, legacy)
			}
		}
		if pass > 0 && !reflect.DeepEqual(before, view.Runs) {
			t.Fatalf("restart changed history: %v vs %v", before, view.Runs)
		}
		before = view.Runs
	}
	for p, want := range saved {
		if b, err := os.ReadFile(p); err != nil || string(b) != want {
			t.Fatalf("read modified %s: %v", p, err)
		}
	}
}
