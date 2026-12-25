package app

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"reflect"
	"testing"

	"github.com/sayaya1090/nerv/internal/adapter/store/jsonl"
	"github.com/sayaya1090/nerv/internal/core/caseflow"
	"github.com/sayaya1090/nerv/internal/core/delivery"
	"github.com/sayaya1090/nerv/internal/core/ledger"
	"github.com/sayaya1090/nerv/internal/core/zone"
)

func TestProjectionCache_CaseIncrementalMatchesFullReplayAndIsolatesMutations(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	dir := t.TempDir()
	st, err := jsonl.New(dir)
	if err != nil {
		t.Fatalf("jsonl.New: %v", err)
	}
	svc := NewService(st, nil).WithDeploymentTier("hybrid-zones")

	// 1) Open case and warm projection cache.
	if _, err := svc.OpenCase(ctx, "CASE-PROJ-1", "초기 목표", zone.Secure, 45, 5.0); err != nil {
		t.Fatalf("OpenCase: %v", err)
	}
	c1, evs1, err := svc.LoadCaseWithEvents(ctx, "CASE-PROJ-1")
	if err != nil {
		t.Fatalf("LoadCaseWithEvents #1: %v", err)
	}
	if c1.State != caseflow.Investigating || len(evs1) < 1 {
		t.Fatalf("unexpected initial case state=%s events=%d", c1.State, len(evs1))
	}

	// Mutate returned copy aggressively — cached state MUST NOT be polluted.
	c1.Goal = "MUTATED_GOAL"
	c1.State = caseflow.Closed
	c1.ExternalPRRefs = append(c1.ExternalPRRefs, "github:evil/repo#999")
	if c1.Decisions == nil {
		c1.Decisions = map[string]caseflow.DecisionItem{}
	}
	c1.Decisions["dec_fake"] = caseflow.DecisionItem{DecisionID: "dec_fake", Headline: "polluted"}
	evs1[0].Stream = "MUTATED_STREAM"

	c1Again, evs1Again, err := svc.LoadCaseWithEvents(ctx, "CASE-PROJ-1")
	if err != nil {
		t.Fatalf("LoadCaseWithEvents #2: %v", err)
	}
	if c1Again.Goal != "초기 목표" || c1Again.State != caseflow.Investigating {
		t.Fatalf("cache was polluted by caller mutation: goal=%q state=%q", c1Again.Goal, c1Again.State)
	}
	if _, polluted := c1Again.Decisions["dec_fake"]; polluted {
		t.Fatalf("cache Decisions map was polluted by caller mutation")
	}
	if evs1Again[0].Stream == "MUTATED_STREAM" {
		t.Fatalf("cache rawEvents slice was polluted by caller mutation")
	}

	// 2) Append incremental events (hill move, PR link, gate evaluation, decision request/resolve).
	hillData, _ := json.Marshal(hillMovedPayload{
		From:         caseflow.Triage,
		To:           caseflow.CellRunning,
		AssignedSeat: "seat-a",
		SpentMinutes: 7,
		SpentCostUSD: 0.42,
	})
	prData, _ := json.Marshal(caseflow.CasePullRequest{
		Connector:  "github-nerv",
		Repo:       "sayaya1090/nerv",
		Number:     756,
		URL:        "https://github.com/sayaya1090/nerv/pull/756",
		HeadBranch: "nerv/case-nerv-756",
		BaseBranch: "release/v0.10.89",
	})
	gateData, _ := json.Marshal(map[string]any{"scope": "task", "task_id": "t1", "passed": true})
	if _, err := st.AppendCase(ctx, "CASE-PROJ-1",
		ledger.Event{Type: ledger.HillMoved, CaseID: "CASE-PROJ-1", Zone: zone.Secure, Data: hillData},
		ledger.Event{Type: ledger.CasePRLinked, CaseID: "CASE-PROJ-1", Zone: zone.Secure, Data: prData},
		ledger.Event{Type: ledger.GateEvaluated, CaseID: "CASE-PROJ-1", Zone: zone.Secure, Data: gateData},
	); err != nil {
		t.Fatalf("AppendCase: %v", err)
	}

	incCase, incEvs, err := svc.LoadCaseWithEvents(ctx, "CASE-PROJ-1")
	if err != nil {
		t.Fatalf("LoadCaseWithEvents incremental: %v", err)
	}

	// Compare against a brand-new Service (cold full replay from seq=0).
	freshStore, err := jsonl.New(dir)
	if err != nil {
		t.Fatalf("jsonl.New fresh: %v", err)
	}
	freshSvc := NewService(freshStore, nil).WithDeploymentTier("hybrid-zones")
	fullCase, fullEvs, err := freshSvc.LoadCaseWithEvents(ctx, "CASE-PROJ-1")
	if err != nil {
		t.Fatalf("fresh LoadCaseWithEvents: %v", err)
	}
	if !reflect.DeepEqual(incCase, fullCase) {
		t.Fatalf("incremental Case differs from full replay:\ninc:  %+v\nfull: %+v", incCase, fullCase)
	}
	if len(incEvs) != len(fullEvs) {
		t.Fatalf("event count mismatch: inc=%d full=%d", len(incEvs), len(fullEvs))
	}

	// 3) Truncate/rewrite case ledger on disk -> cache must detect shrink and rebuild cleanly.
	caseFile := filepath.Join(dir, "cases", "CASE-PROJ-1", "events.jsonl")
	rawBytes, err := os.ReadFile(caseFile)
	if err != nil {
		t.Fatalf("ReadFile: %v", err)
	}
	// Keep only the first JSONL line (case.opened).
	firstNL := 0
	for i, b := range rawBytes {
		if b == '\n' {
			firstNL = i + 1
			break
		}
	}
	if err := os.WriteFile(caseFile, rawBytes[:firstNL], 0o600); err != nil {
		t.Fatalf("WriteFile truncated: %v", err)
	}
	rebuilt, err := svc.LoadCase(ctx, "CASE-PROJ-1")
	if err != nil {
		t.Fatalf("LoadCase after truncation: %v", err)
	}
	if rebuilt.State != caseflow.Triage || len(rebuilt.PullRequests) != 0 {
		t.Fatalf("expected clean rebuild after truncation, got state=%s prs=%d", rebuilt.State, len(rebuilt.PullRequests))
	}
}

func TestProjectionCache_ReleaseIncrementalZoneIsolationAndImmutability(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	dir := t.TempDir()
	st, err := jsonl.New(dir)
	if err != nil {
		t.Fatalf("jsonl.New: %v", err)
	}
	svc := NewService(st, nil).WithDeploymentTier("hybrid-zones")

	plan := func(id, ver string, z zone.Zone) delivery.Release {
		return delivery.Release{
			ReleaseID:     id,
			Version:       ver,
			Title:         "Release " + ver,
			Zone:          z,
			IncludedCases: []string{"CASE-1"},
			TestSchedule: []delivery.TestMilestone{
				{MilestoneID: "qa", Title: "QA", PlannedDate: "2026-12-25", Status: delivery.MilestonePending},
			},
			Deployment: delivery.DeploymentPlan{
				Environment:  delivery.EnvStaging,
				Strategy:     delivery.StrategyRolling,
				CandidateSHA: "1111111111111111111111111111111111111111",
				RollbackRef:  "v0.0.1",
			},
		}
	}
	if _, err := svc.PlanRelease(ctx, plan("REL-OPEN-1", "v0.1.0", zone.Open)); err != nil {
		t.Fatalf("PlanRelease open: %v", err)
	}
	if _, err := svc.PlanRelease(ctx, plan("REL-SEC-1", "v0.2.0", zone.Secure)); err != nil {
		t.Fatalf("PlanRelease secure: %v", err)
	}

	// Warm both open and secure caches.
	openRels, err := svc.ListReleases(ctx, zone.Open)
	if err != nil {
		t.Fatalf("ListReleases(open): %v", err)
	}
	if len(openRels) != 1 || openRels["REL-OPEN-1"].Version != "v0.1.0" {
		t.Fatalf("open zone must see only REL-OPEN-1, got %+v", openRels)
	}
	secRels, err := svc.ListReleases(ctx, zone.Secure)
	if err != nil {
		t.Fatalf("ListReleases(secure): %v", err)
	}
	if len(secRels) != 2 {
		t.Fatalf("secure zone must see 2 releases, got %d", len(secRels))
	}

	// Mutate returned release slices/maps — cache MUST NOT be polluted.
	mut := secRels["REL-SEC-1"]
	mut.IncludedCases[0] = "POLLUTED"
	mut.TestSchedule[0].Status = delivery.MilestoneFailed
	secRels["REL-SEC-1"] = mut

	secRels2, err := svc.ListReleases(ctx, zone.Secure)
	if err != nil {
		t.Fatalf("ListReleases(secure) #2: %v", err)
	}
	if secRels2["REL-SEC-1"].IncludedCases[0] != "CASE-1" || secRels2["REL-SEC-1"].TestSchedule[0].Status != delivery.MilestonePending {
		t.Fatalf("release cache was polluted by caller mutation: %+v", secRels2["REL-SEC-1"])
	}

	// Incremental update: pass milestone on REL-SEC-1 and verify equivalence with fresh full replay.
	if _, _, err := svc.UpdateReleaseMilestone(ctx, "REL-SEC-1", "qa", delivery.MilestonePassed, "", "", "passed"); err != nil {
		t.Fatalf("UpdateReleaseMilestone: %v", err)
	}
	incSec, err := svc.ListReleases(ctx, zone.Secure)
	if err != nil {
		t.Fatalf("ListReleases incremental: %v", err)
	}
	freshStore, err := jsonl.New(dir)
	if err != nil {
		t.Fatalf("jsonl.New fresh: %v", err)
	}
	freshSvc := NewService(freshStore, nil).WithDeploymentTier("hybrid-zones")
	fullSec, err := freshSvc.ListReleases(ctx, zone.Secure)
	if err != nil {
		t.Fatalf("fresh ListReleases: %v", err)
	}
	if !reflect.DeepEqual(incSec, fullSec) {
		t.Fatalf("incremental releases differ from full replay:\ninc:  %+v\nfull: %+v", incSec, fullSec)
	}
	// Open zone still must NEVER see REL-SEC-1.
	openRelsAfter, err := svc.ListReleases(ctx, zone.Open)
	if err != nil {
		t.Fatalf("ListReleases(open) after update: %v", err)
	}
	if _, leaked := openRelsAfter["REL-SEC-1"]; leaked {
		t.Fatalf("secure release leaked into open zone projection cache")
	}
}

func BenchmarkLoadCase(b *testing.B) {
	ctx := context.Background()
	st, err := jsonl.New(b.TempDir())
	if err != nil {
		b.Fatal(err)
	}
	svc := NewService(st, nil).WithDeploymentTier("hybrid-zones")
	if _, err := svc.OpenCase(ctx, "CASE-BENCH-1", "benchmark case", zone.Secure, 60, 10.0); err != nil {
		b.Fatal(err)
	}
	evs := make([]ledger.Event, 0, 200)
	for i := 0; i < 200; i++ {
		d, _ := json.Marshal(map[string]any{"scope": "task", "task_id": fmt.Sprintf("t%d", i%10), "passed": i%2 == 0})
		evs = append(evs, ledger.Event{Type: ledger.GateEvaluated, CaseID: "CASE-BENCH-1", Zone: zone.Secure, Data: d})
	}
	if _, err := st.AppendCase(ctx, "CASE-BENCH-1", evs...); err != nil {
		b.Fatal(err)
	}

	b.Run("IncrementalCached", func(b *testing.B) {
		if _, err := svc.LoadCase(ctx, "CASE-BENCH-1"); err != nil {
			b.Fatal(err)
		}
		b.ResetTimer()
		for i := 0; i < b.N; i++ {
			if _, err := svc.LoadCase(ctx, "CASE-BENCH-1"); err != nil {
				b.Fatal(err)
			}
		}
	})

	b.Run("ColdFullReplay", func(b *testing.B) {
		b.ResetTimer()
		for i := 0; i < b.N; i++ {
			svc.projCache.reset()
			if _, err := svc.LoadCase(ctx, "CASE-BENCH-1"); err != nil {
				b.Fatal(err)
			}
		}
	})
}

func BenchmarkListReleases(b *testing.B) {
	ctx := context.Background()
	st, err := jsonl.New(b.TempDir())
	if err != nil {
		b.Fatal(err)
	}
	svc := NewService(st, nil).WithDeploymentTier("hybrid-zones")
	for i := 0; i < 80; i++ {
		rel := delivery.Release{
			ReleaseID:     fmt.Sprintf("REL-2026.12.25-v0.10.%d", i),
			Version:       fmt.Sprintf("v0.10.%d", i),
			Title:         fmt.Sprintf("NERV v0.10.%d", i),
			Zone:          zone.Secure,
			IncludedCases: []string{fmt.Sprintf("CASE-%d", i)},
			TestSchedule: []delivery.TestMilestone{
				{MilestoneID: "ci", Title: "CI", PlannedDate: "2026-12-25", Status: delivery.MilestonePending},
			},
			Deployment: delivery.DeploymentPlan{
				Environment:  delivery.EnvStaging,
				Strategy:     delivery.StrategyRolling,
				CandidateSHA: "aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa",
				RollbackRef:  "v0.10.0",
			},
		}
		if _, err := svc.PlanRelease(ctx, rel); err != nil {
			b.Fatal(err)
		}
	}

	b.Run("IncrementalCached", func(b *testing.B) {
		if _, err := svc.ListReleases(ctx, zone.Secure); err != nil {
			b.Fatal(err)
		}
		b.ResetTimer()
		for i := 0; i < b.N; i++ {
			if _, err := svc.ListReleases(ctx, zone.Secure); err != nil {
				b.Fatal(err)
			}
		}
	})

	b.Run("ColdFullReplay", func(b *testing.B) {
		b.ResetTimer()
		for i := 0; i < b.N; i++ {
			svc.projCache.reset()
			if _, err := svc.ListReleases(ctx, zone.Secure); err != nil {
				b.Fatal(err)
			}
		}
	})
}
