package work

import "testing"

func TestPageRuns(t *testing.T) {
	raw := []WorkRun{
		{RunID: "1", CaseID: "C", Status: "running"},
		{RunID: "1", CaseID: "C", Status: "failed", FinishedAt: "2026-01-01T00:00:00Z"},
		{RunID: "2", RoutineID: "R", SeatID: "qa", StartedAt: "2026-01-02T00:00:00Z", Artifacts: []Artifact{{URI: "docs/check"}}},
		{RunID: "3", CaseID: "C", StartedAt: "2026-01-02T00:00:00Z"},
	}
	first := PageRuns(raw, Query{Limit: 1})
	if first.Total != 3 || len(first.Runs) != 1 || first.NextCursor != "2" {
		t.Fatal(first)
	}
	raw = append(raw, WorkRun{RunID: "4", CaseID: "C", StartedAt: "2026-01-03T00:00:00Z"})
	next := PageRuns(raw, Query{Cursor: first.NextCursor})
	if len(next.Runs) != 2 || next.Runs[0].RunID != "3" || next.Runs[1].Status != "failed" {
		t.Fatal(next)
	}
	if got := PageRuns(raw, Query{Status: "running"}); got.Total != 0 {
		t.Fatal(got)
	}
	if got := PageRuns(raw, Query{SeatID: "qa", Kind: Routine, Search: "CHECK"}); got.Total != 1 || got.Runs[0].RunID != "2" {
		t.Fatal(got)
	}
}

func TestWorkRunIdentityCollision(t *testing.T) {
	runs := []WorkRun{{RunID: "same", CaseID: "C"}, {RunID: "same", RoutineID: "R"}, {RunID: "same", CaseID: "D"}}
	if got := PageRuns(runs, Query{RunID: "same"}); got.Total != 0 {
		t.Fatal(got)
	}
	q := Query{Limit: 1}
	for _, want := range []string{"C", "D", "R"} {
		p := PageRuns(runs, q)
		if p.Total != 3 || len(p.Runs) != 1 || p.Runs[0].WorkID != want || p.Runs[0].RunID != "same" {
			t.Fatal(p)
		}
		q.Cursor = p.NextCursor
	}
	if q.Cursor != "" {
		t.Fatal(q)
	}
	if p := PageRuns(runs, Query{RunID: "same", RoutineID: "R"}); p.Total != 1 || p.Runs[0].WorkType != Routine {
		t.Fatal(p)
	}
}

func TestWorkItemCollision(t *testing.T) {
	items := []WorkItem{{Kind: Case, ID: "same"}, {Kind: Routine, ID: "same"}}
	if _, ok := FindItem(items, "", "same"); ok {
		t.Fatal("ambiguous lookup")
	}
	if it, ok := FindItem(items, Routine, "same"); !ok || it.Kind != Routine {
		t.Fatal(it)
	}
	a := PageItems(items, Query{Limit: 1})
	b := PageItems(items, Query{Limit: 1, Cursor: a.NextCursor})
	if a.Total != 2 || b.Total != 2 || len(a.Items) != 1 || len(b.Items) != 1 || a.Items[0].Kind == b.Items[0].Kind {
		t.Fatal(a, b)
	}
}

func TestSeatIdentitySearch(t *testing.T) {
	for _, term := range []string{"design", "seat-01"} {
		q := Query{Search: term, SeatNames: map[string]string{"seat-01": "Design / 팀"}}
		run := WorkRun{SeatID: "seat-01", RunID: "R"}
		if !q.Matches(run) || PageItems([]WorkItem{{ID: "C", SeatID: "seat-01"}}, q).Total != 1 {
			t.Fatal(term)
		}
		q.SeatID = "Design / 팀"
		if q.Matches(run) {
			t.Fatal("label used as ID")
		}
	}
}
