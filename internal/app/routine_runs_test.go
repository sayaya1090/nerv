package app

import (
	"context"
	"encoding/json"
	"path/filepath"
	"strings"
	"testing"

	"github.com/sayaya1090/nerv/internal/adapter/declass"
	"github.com/sayaya1090/nerv/internal/adapter/store/jsonl"
	"github.com/sayaya1090/nerv/internal/core/archetype"
	"github.com/sayaya1090/nerv/internal/core/work"
	"github.com/sayaya1090/nerv/internal/core/zone"
	"github.com/sayaya1090/nerv/internal/port"
)

type stubRoutineRunDelegate struct{}

func (stubRoutineRunDelegate) Name() string        { return "codex" }
func (stubRoutineRunDelegate) ModelFamily() string { return "openai" }
func (stubRoutineRunDelegate) Probe(context.Context) (port.ProbeResult, error) {
	return port.ProbeResult{}, nil
}
func (stubRoutineRunDelegate) Consult(context.Context, port.ConsultRequest) (port.RunOutput, error) {
	return port.RunOutput{}, nil
}
func (stubRoutineRunDelegate) Execute(context.Context, port.ExecuteRequest) (port.RunOutput, error) {
	return port.RunOutput{}, nil
}
func (stubRoutineRunDelegate) Verify(context.Context, port.VerifyRequest) (port.RunOutput, error) {
	return port.RunOutput{}, nil
}
func (stubRoutineRunDelegate) Interrupt(context.Context, string) error { return nil }
func (stubRoutineRunDelegate) TemplateCapabilities() []archetype.Capability {
	return []archetype.Capability{archetype.CapWebEgress, archetype.CapRepoRead, archetype.CapCellWrite}
}

func TestRoutineRuns_RRUNPersistenceSearchAndHubBidirectionalLinks(t *testing.T) {
	t.Parallel()

	tmp := t.TempDir()
	st, err := jsonl.New(filepath.Join(tmp, "ledger"))
	if err != nil {
		t.Fatal(err)
	}
	artStore := st
	svc := NewService(st, declass.New()).
		WithExecutionEngine(nil, nil, map[string]port.DelegateAdapter{"codex": stubRoutineRunDelegate{}})
	svc.artifacts = artStore

	ctx := context.Background()
	secEP := zone.EndpointProfile{Name: "sec-ep", Zone: zone.Secure, BaseURL: "https://internal.example.com", ApprovedForSecure: true, Harnesses: []string{"codex"}, Capabilities: []string{"repo_read", "cell_write"}}
	openEP := zone.EndpointProfile{Name: "open-ep", Zone: zone.Open, BaseURL: "https://api.example.com", Harnesses: []string{"codex"}, Capabilities: []string{"web_egress"}}
	secSeat := archetype.Seat{SeatID: "ops-sec", Zone: zone.Secure, ArchetypeID: archetype.CodeReadWrite, Delegate: "codex", EndpointProfile: "sec-ep", AllowedNamespaces: []string{"reports/"}}
	openSeat := archetype.Seat{SeatID: "ops-open", Zone: zone.Open, ArchetypeID: archetype.ExternalResearch, Delegate: "codex", EndpointProfile: "open-ep", AllowedNamespaces: []string{"research/"}}
	if err := svc.ProvisionSeat(ctx, secSeat, secEP); err != nil {
		t.Fatal(err)
	}
	if err := svc.ProvisionSeat(ctx, openSeat, openEP); err != nil {
		t.Fatal(err)
	}

	rtSec, err := svc.UpsertCompanionRoutine(ctx, CompanionRoutine{
		ID:          "daily-audit",
		SeatID:      secSeat.SeatID,
		WorkspaceID: "ws-nerv",
		Title:       "일일 보안 감사",
		Enabled:     true,
		Schedule:    "24h",
		Prompt:      "감사 보고서 발행",
		ArtifactURI: "reports/daily-audit",
	})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := svc.UpsertCompanionRoutine(ctx, CompanionRoutine{
		ID:          "open-digest",
		SeatID:      openSeat.SeatID,
		WorkspaceID: "ws-nerv",
		Title:       "개방 구역 다이제스트",
		Enabled:     true,
		Schedule:    "24h",
		Prompt:      "공개 문서 요약",
	}); err != nil {
		t.Fatal(err)
	}

	// Executor invokes nerv_hub_publish_artifact inside the routine's execution context.
	svc.Scheduler().SetRoutineExecutor(func(execCtx context.Context, req RoutineExecutionRequest) (RoutineExecutionResult, error) {
		if live, ok := svc.GetRoutineRun(req.Seat.Zone, req.RunID); !ok || live.Status != RoutineStatusRunning || live.Delegate != req.Seat.Delegate || live.Model != req.Seat.Model {
			t.Errorf("missing start snapshot %+v", live)
		}
		if !strings.HasPrefix(req.RunID, "RRUN-") {
			t.Errorf("expected RRUN- prefix in RoutineExecutionRequest.RunID, got %q", req.RunID)
		}
		if req.Routine.ID == "daily-audit" {
			args, _ := json.Marshal(map[string]any{
				"name":    "reports/daily-audit",
				"title":   "일일 감사 리포트",
				"content": "# 감사 결과\n이상 없음",
			})
			res, handled, pubErr := svc.handleSystemMCP(execCtx, req.Seat, "nerv_hub_publish_artifact", args)
			if !handled || pubErr != nil {
				return RoutineExecutionResult{}, pubErr
			}
			m := res.(map[string]any)
			if m["source_routine_id"] != "daily-audit" || m["source_routine_run_id"] != req.RunID {
				t.Errorf("expected MCP response to include source_routine_id/run_id, got %+v", m)
			}
		}
		return RoutineExecutionResult{
			Summary:    "감사 완료 (" + req.RunID + ")",
			TokensUsed: 1234,
			CostUSD:    0.042,
		}, nil
	})

	updated, err := svc.TriggerRoutineNow(ctx, rtSec.ID)
	if err != nil {
		t.Fatalf("TriggerRoutineNow(daily-audit): %v", err)
	}
	if !strings.HasPrefix(updated.LastRunID, "RRUN-") {
		t.Fatalf("expected CompanionRoutine.LastRunID with RRUN- prefix, got %q", updated.LastRunID)
	}
	if updated.LastArtifactURI != "reports/daily-audit" || updated.LastArtifactVersion != 1 {
		t.Fatalf("expected LastArtifactURI=reports/daily-audit@v1, got %s@v%d", updated.LastArtifactURI, updated.LastArtifactVersion)
	}

	// Verify ArtifactRecord carries bidirectional source_routine_id & source_routine_run_id.
	artRec, found, err := artStore.Lookup(ctx, zone.Secure, "reports/daily-audit@v1")
	if err != nil || !found {
		t.Fatalf("Lookup published artifact failed: found=%v err=%v", found, err)
	}
	if artRec.SourceRoutineID != "daily-audit" || artRec.SourceRoutineRunID != updated.LastRunID {
		t.Fatalf("expected artifact backlinks (daily-audit, %s), got (%q, %q)", updated.LastRunID, artRec.SourceRoutineID, artRec.SourceRoutineRunID)
	}

	// Also trigger open-zone routine to verify zone isolation.
	openUpdated, err := svc.TriggerRoutineNow(ctx, "open-digest")
	if err != nil {
		t.Fatalf("TriggerRoutineNow(open-digest): %v", err)
	}

	// Search by RRUN ID in secure zone.
	page := svc.ListRoutineRuns(zone.Secure, RoutineRunQuery{Query: updated.LastRunID})
	if page.Total != 1 || len(page.Runs) != 1 {
		t.Fatalf("expected 1 run matching %s, got total=%d len=%d", updated.LastRunID, page.Total, len(page.Runs))
	}
	run := page.Runs[0]
	if run.Trigger != RoutineTriggerManual || run.TokensUsed != 1234 || len(run.Artifacts) != 1 || run.Artifacts[0].URI != "reports/daily-audit" || run.Artifacts[0].Version != 1 {
		t.Fatalf("unexpected persisted RoutineRunRecord: %+v", run)
	}

	// Open zone MUST only see open-zone routine runs, never secure runs.
	openPage := svc.ListRoutineRuns(zone.Open, RoutineRunQuery{})
	if openPage.Total != 1 || openPage.Runs[0].RunID != openUpdated.LastRunID {
		t.Fatalf("open zone must only see open routine runs, got %+v", openPage)
	}
	if _, ok := svc.GetRoutineRun(zone.Open, updated.LastRunID); ok {
		t.Fatalf("open zone must not access secure routine run %s", updated.LastRunID)
	}

	// Reload a fresh Service against the same store/stateRoot and confirm persistence.
	reloaded := NewService(st, declass.New())
	view := reloaded.WorkView(zone.Secure, "", nil, work.Query{RunID: updated.LastRunID}, "all", true)
	if view.Total != 1 {
		t.Fatal(view)
	}
	row := view.Runs[0]
	if row.Trigger != "manual" || row.WorkType != work.Routine || row.WorkID != rtSec.ID || row.CostUSD != 0.042 || row.TokensUsed != 1234 || len(row.Artifacts) != 1 || row.Delegate != "codex" || row.FinishedAt == "" {
		t.Fatalf("routine snapshot: %+v", row)
	}
	persisted, ok := reloaded.GetRoutineRun(zone.Secure, updated.LastRunID)
	if !ok || persisted.RoutineID != "daily-audit" || len(persisted.Artifacts) != 1 {
		t.Fatalf("expected persisted run after reload, got ok=%v rec=%+v", ok, persisted)
	}

	// Pagination check: limit=1 returns NextCursor="1" and second page returns remaining run.
	p1 := reloaded.ListRoutineRuns(zone.Secure, RoutineRunQuery{Limit: 1})
	if p1.Total != 2 || len(p1.Runs) != 1 || p1.NextCursor != "1" {
		t.Fatalf("unexpected page 1: %+v", p1)
	}
	p2 := reloaded.ListRoutineRuns(zone.Secure, RoutineRunQuery{Limit: 1, Cursor: p1.NextCursor})
	if len(p2.Runs) != 1 || p2.NextCursor != "" || p2.Runs[0].RunID == p1.Runs[0].RunID {
		t.Fatalf("unexpected page 2: %+v", p2)
	}
}
