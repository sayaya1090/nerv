package web

import (
	"encoding/json"
	"fmt"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/sayaya1090/nerv/internal/adapter/store/jsonl"
	"github.com/sayaya1090/nerv/internal/app"
	"github.com/sayaya1090/nerv/internal/core/archetype"
	"github.com/sayaya1090/nerv/internal/core/caseflow"
	"github.com/sayaya1090/nerv/internal/core/delivery"
	"github.com/sayaya1090/nerv/internal/core/ledger"
	"github.com/sayaya1090/nerv/internal/core/zone"
)

func consolePerfServer(t testing.TB) *Server {
	ctx := t.Context()
	check := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
	root := t.TempDir()
	st, err := jsonl.New(root)
	check(err)
	ep := zone.EndpointProfile{Name: "local", Zone: zone.Secure, BaseURL: "http://127.0.0.1:11434/v1", ApprovedForSecure: true}
	svc := app.NewService(st, nil).WithDeploymentTier("hybrid-zones").WithEndpoints([]zone.EndpointProfile{ep})
	dir := filepath.Join(root, "seat-inquiries", "secure")
	check(os.MkdirAll(dir, 0700))
	body := strings.Repeat("x", 2048)
	for i := range 16 {
		id := fmt.Sprintf("seat-%d", i)
		check(svc.ProvisionSeat(ctx, archetype.Seat{SeatID: id, Zone: zone.Secure, ArchetypeID: archetype.BackendDev, Delegate: "codex", EndpointProfile: ep.Name, AllowedNamespaces: []string{"services/**"}}, ep))
		f, err := os.Create(filepath.Join(dir, id+".jsonl"))
		check(err)
		for j := range 8 {
			key := fmt.Sprintf("%s-%d", id, j)
			check(json.NewEncoder(f).Encode(app.SeatInquiry{InquiryID: key, SeatID: id, SessionID: key, Zone: zone.Secure, Question: "verify", Answer: body, Status: "completed"}))
		}
		check(f.Close())
	}
	for i := range 64 {
		id := fmt.Sprintf("CASE-PERF-%d", i)
		_, err := svc.OpenCase(ctx, id, "performance fixture", zone.Secure, 30, 5)
		check(err)
		check(svc.RecordCaseAgentOutput(zone.Secure, app.CaseAgentOutputEntry{RunID: "run-" + id, CaseID: id, TaskID: "case_solve", SeatID: fmt.Sprintf("seat-%d", i%16), Zone: zone.Secure, Status: "completed", Headline: "output", Excerpt: body}))
		_, err = svc.SaveCaseSteps(id, zone.Secure, []app.CaseStep{{StepID: "s1", Title: "example", Status: "done"}})
		check(err)
		if i < 16 {
			data, err := json.Marshal(caseflow.DecisionItem{DecisionID: "dec_" + id, CaseID: id, Kind: caseflow.KindBudgetTripped, BlockingCase: true, Headline: "budget", TriedAndEvidence: []string{"budget exhausted"}, Options: []caseflow.DecisionOption{{OptionID: "extend_budget", Label: "extend"}}})
			check(err)
			_, err = st.AppendCase(ctx, id, ledger.Event{Type: ledger.DecisionRequested, CaseID: id, Zone: zone.Secure, Data: data})
			check(err)
		}
		if i >= 56 {
			_, err = svc.PlanRelease(ctx, delivery.Release{ReleaseID: fmt.Sprintf("REL-PERF-%d", i), Version: fmt.Sprintf("v0.9.%d", i), Title: "Perf Release", Zone: zone.Secure, IncludedCases: []string{id},
				TestSchedule: []delivery.TestMilestone{{MilestoneID: "qa", Title: "QA", PlannedDate: "2026-12-25", Status: delivery.MilestonePassed}},
				Deployment:   delivery.DeploymentPlan{Environment: delivery.EnvStaging, Strategy: delivery.StrategyRolling, CandidateSHA: strings.Repeat("1", 40), RollbackRef: "v0.9.0"}})
			check(err)
		}
	}
	srv, err := NewServer(svc, st, Config{SessionToken: "mgr-tok", OpenToken: "open-tok", StaticRoot: t.TempDir()})
	check(err)
	t.Cleanup(srv.Close)
	return srv
}

// Compare uncompressed HTTP bodies on identical synthetic state.
// Exclude shared chrome (menus and dock), static assets and lazy details.
func TestConsolePerf1348(t *testing.T) {
	srv := consolePerfServer(t)
	check := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
	// A truncated list must not count as a successful reduction.
	expected := map[string]int{"cases": 64, "items": 16, "releases": 8}
	sizes := map[string]int{}
	get := func(path string) int {
		if n, ok := sizes[path]; ok {
			return n
		}
		req := httptest.NewRequest("GET", "http://127.0.0.1:8570/api/"+path, nil)
		req.Header.Set("X-Nerv-Token", "mgr-tok")
		rec := httptest.NewRecorder()
		srv.ServeHTTP(rec, req)
		if rec.Code != 200 || !json.Valid(rec.Body.Bytes()) {
			t.Fatalf("%s: %d %.256s", path, rec.Code, rec.Body.String())
		}
		field, _, _ := strings.Cut(path, "?")
		if field == "inbox" {
			field = "items"
		}
		if want, ok := expected[field]; ok {
			var response map[string]json.RawMessage
			var rows []json.RawMessage
			check(json.Unmarshal(rec.Body.Bytes(), &response))
			check(json.Unmarshal(response[field], &rows))
			if len(rows) != want {
				t.Fatalf("%s: expected %d %s, got %d", path, want, field, len(rows))
			}
		}
		sizes[path] = rec.Body.Len()
		t.Logf("%s %d bytes", path, sizes[path])
		return sizes[path]
	}
	for _, screen := range []struct {
		name  string
		paths []string
	}{
		{"dashboard", []string{"cases?zone=secure&dashboard=1", "agents?zone=secure", "releases?zone=secure&async=1&dashboard=1", "inbox?zone=secure", "routines/runs?zone=secure&range=7d&limit=100"}},
		{"work", []string{"cases?zone=secure", "work?zone=secure&range=all&history=0"}},
		{"inbox", []string{"inbox?zone=secure"}},
		{"releases", []string{"releases?zone=secure&async=1"}},
		{"companions", []string{"seats?zone=secure"}},
		{"agents", []string{"agents?zone=secure"}},
	} {
		var before, after int
		for _, path := range screen.paths {
			full, summary := path, path
			if strings.HasPrefix(path, "cases?") {
				full += "&view=full&include_archived=1"
			}
			if !strings.HasPrefix(path, "work?") && !strings.HasPrefix(path, "routines/") {
				summary += "&view=summary"
			}
			if screen.name == "inbox" || screen.name == "agents" || screen.name == "releases" {
				summary += "&board=1"
			}
			before += get(full)
			after += get(summary)
		}
		t.Logf("/%s: %d -> %d bytes", screen.name, before, after)
		if after >= before {
			t.Errorf("/%s: expected summary to reduce response size", screen.name)
		}
	}
}

// Measure warmed handler time and allocation cost separately from response size.
func BenchmarkConsole1348(b *testing.B) {
	srv := consolePerfServer(b)
	for _, path := range []string{
		"cases?zone=secure&view=full", "cases?zone=secure&view=summary",
		"cases?zone=secure&report_case=CASE-PERF-1", "cases/CASE-PERF-1?zone=secure",
		"seats?zone=secure", "seats?zone=secure&view=summary",
	} {
		b.Run(path, func(b *testing.B) {
			b.ReportAllocs()
			for b.Loop() {
				req := httptest.NewRequest("GET", "http://127.0.0.1:8570/api/"+path, nil)
				req.Header.Set("X-Nerv-Token", "mgr-tok")
				rec := httptest.NewRecorder()
				srv.ServeHTTP(rec, req)
				if rec.Code != 200 {
					b.Fatal(rec.Code)
				}
			}
		})
	}
}
