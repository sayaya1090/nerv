package web

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"sort"
	"testing"
	"time"

	"github.com/sayaya1090/nerv/internal/adapter/store/jsonl"
	"github.com/sayaya1090/nerv/internal/app"
	"github.com/sayaya1090/nerv/internal/core/archetype"
	"github.com/sayaya1090/nerv/internal/core/caseflow"
	"github.com/sayaya1090/nerv/internal/core/ledger"
	"github.com/sayaya1090/nerv/internal/core/zone"
)

// Opt-in characterization of the legacy projection, not a requirement to
// preserve its cross-seat duplicate. Never opens a configured state directory.
func TestWorkloadReadModelTrial(t *testing.T) {
	if os.Getenv("NERV_WORKLOAD_TRIAL") != "1" {
		t.Skip("opt-in SQLite comparison, see docs/workloads")
	}
	ctx, cancel := context.WithTimeout(context.Background(), time.Minute)
	defer cancel()
	root := t.TempDir()
	store, err := jsonl.New(root)
	if err != nil {
		t.Fatal(err)
	}
	svc := app.NewService(store, nil)
	seats := map[string]archetype.Seat{}
	for _, id := range []string{"qa", "ui"} {
		seat := archetype.Seat{SeatID: id, Zone: zone.Secure, ArchetypeID: archetype.BackendDev, Delegate: "codex", EndpointProfile: "local", AllowedNamespaces: []string{"services/**"}}
		if err := svc.ProvisionSeat(ctx, seat, zone.EndpointProfile{Name: "local", Zone: zone.Secure, ApprovedForSecure: true}); err != nil {
			t.Fatal(err)
		}
		seats[id] = seat
	}
	// Stay below the presentation cap of 20 items per seat and bucket.
	var ids []string
	var runs []app.ActiveRunInfo
	for i := 0; i < 12; i++ {
		id := fmt.Sprintf("CASE-TRIAL-%02d", i)
		ids = append(ids, id)
		c, err := svc.OpenCaseWithOptions(ctx, app.OpenCaseOptions{ID: id, Goal: "trial", Zone: zone.Secure, AssignedSeat: "qa", MaxMinutes: 30, MaxCostUSD: 1})
		if err != nil {
			t.Fatal(err)
		}
		owner, state := "ui", caseflow.CellRunning
		switch i % 3 {
		case 0:
			runs = append(runs, app.ActiveRunInfo{RunID: "active-" + id, CaseID: id, SeatID: owner, Zone: zone.Secure})
		case 1:
			state = caseflow.Coordinating
		case 2:
			owner, state = "qa", caseflow.Verified
		}
		if i%3 != 1 {
			err = svc.RecordCaseAgentOutput(zone.Secure, app.CaseAgentOutputEntry{OutputID: "out-" + id, RunID: "prior-" + id, CaseID: id, SeatID: "qa", Zone: zone.Secure, Mode: "execute", Status: "completed", Headline: "trial output", CreatedAt: time.Now().UTC().Format(time.RFC3339Nano)})
			if err != nil {
				t.Fatal(err)
			}
		}
		data, err := json.Marshal(map[string]any{"from": c.State, "to": state, "assigned_seat": owner})
		if err != nil {
			t.Fatal(err)
		}
		if _, err = store.AppendCase(ctx, id, ledger.Event{Type: ledger.HillMoved, Zone: c.Zone, CaseID: id, Data: data}); err != nil {
			t.Fatal(err)
		}
	}
	start := time.Now()
	reopened, err := jsonl.New(root)
	if err != nil {
		t.Fatal(err)
	}
	reader := app.NewService(reopened, nil)
	server := &Server{svc: reader}
	var cases []*caseflow.Case
	for _, id := range ids {
		c, err := reader.LoadCase(ctx, id)
		if err != nil {
			t.Fatal(err)
		}
		cases = append(cases, c)
	}
	cold := time.Since(start)
	var events [][]string
	var legacy [][]string
	var samples []time.Duration
	for i := 0; i <= 31; i++ {
		start = time.Now()
		rows := server.buildCompanionWorkloads(zone.Secure, seats, nil, cases, runs, nil, nil)
		elapsed := time.Since(start)
		if i != 0 {
			samples = append(samples, elapsed)
			continue
		}
		t.Logf("JSONL reopen + LoadCase + aggregation: %s", cold+elapsed)
		for _, row := range rows {
			for bucket, items := range map[string][]companionWorkloadItem{"running": row.CurrentWork, "queued": row.UpcomingWork, "done": row.RecentWork} {
				for _, item := range items {
					legacy = append(legacy, []string{item.ID, row.SeatID, bucket})
				}
			}
		}
	}
	sort.Slice(samples, func(i, j int) bool { return samples[i] < samples[j] })
	var size int64
	if err := filepath.Walk(root, func(_ string, info os.FileInfo, err error) error {
		if err == nil && info.Mode().IsRegular() {
			size += info.Size()
		}
		return err
	}); err != nil {
		t.Fatal(err)
	}
	t.Logf("legacy rows=%d min=%s p50=%s p95=%s state bytes=%d", len(legacy), samples[0], samples[15], samples[29], size)
	// Normalize only non-sensitive fields from the synthetic fixture.
	for _, c := range cases {
		events = append(events, []string{c.ID, "assign", "qa", "queued"})
		for _, out := range reader.CaseAgentOutputsForLoaded(c, zone.Secure, runs) {
			events = append(events, []string{c.ID, "finish", out.SeatID, out.RunID})
		}
		state := "queued"
		if c.State == caseflow.Verified {
			state = "done"
		}
		events = append(events, []string{c.ID, "assign", c.AssignedSeat, state})
	}
	for _, run := range runs {
		events = append(events, []string{run.CaseID, "start", run.SeatID, run.RunID})
	}
	input, err := json.Marshal(map[string]any{"legacy": legacy, "events": events})
	if err != nil {
		t.Fatal(err)
	}
	cmd := exec.CommandContext(ctx, "python3", "-I", "testdata/workloads/trial.py")
	cmd.Stdin = bytes.NewReader(input)
	out, err := cmd.CombinedOutput()
	t.Logf("%s", out)
	if err != nil {
		t.Fatal(err)
	}
}
