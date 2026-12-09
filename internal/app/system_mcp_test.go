package app

import (
	"context"
	"encoding/json"
	"errors"
	"testing"
	"time"

	"github.com/sayaya1090/nerv/internal/adapter/store/jsonl"
	"github.com/sayaya1090/nerv/internal/core/archetype"
	"github.com/sayaya1090/nerv/internal/core/delivery"
	"github.com/sayaya1090/nerv/internal/core/workspace"
	"github.com/sayaya1090/nerv/internal/core/zone"
	"github.com/sayaya1090/nerv/internal/port"
)

func TestSystemMCPGuideAndOverview(t *testing.T) {
	ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
	defer cancel()
	store, err := jsonl.New(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	s := NewService(store, nil)
	if _, err := s.OpenCase(ctx, "CASE-MCP-1", "결제 릴리즈 차단 원인 점검", zone.Secure, 10, 1); err != nil {
		t.Fatal(err)
	}
	secSeat := archetype.Seat{SeatID: "magi", Zone: zone.Secure}
	openSeat := archetype.Seat{SeatID: "open-scout", Zone: zone.Open}

	guideRes, handled, err := s.handleSystemMCP(ctx, secSeat, "nerv_system_guide", json.RawMessage(`{"topic":"all"}`))
	if !handled || err != nil {
		t.Fatalf("nerv_system_guide failed: handled=%v err=%v", handled, err)
	}
	guideMap := guideRes.(map[string]any)
	if guideMap["guide"] == "" || len(guideMap["available_docs"].([]string)) < 5 {
		t.Fatalf("expected embedded guide and available_docs in system guide: %+v", guideMap)
	}
	docRes, handled, err := s.handleSystemMCP(ctx, secSeat, "nerv_system_guide", json.RawMessage(`{"doc":"AGENT_GUIDE.md"}`))
	if !handled || err != nil || docRes.(map[string]any)["doc"] != "AGENT_GUIDE.md" {
		t.Fatalf("nerv_system_guide doc lookup failed: handled=%v err=%v res=%+v", handled, err, docRes)
	}

	wsRes, handled, err := s.handleSystemMCP(ctx, secSeat, "nerv_workspace_overview", nil)
	if !handled || err != nil {
		t.Fatalf("nerv_workspace_overview failed: handled=%v err=%v", handled, err)
	}
	if wsRes.(map[string]any)["current_seat_id"] != "magi" {
		t.Fatalf("unexpected current_seat_id: %+v", wsRes)
	}

	caseListRes, handled, err := s.handleSystemMCP(ctx, secSeat, "nerv_case_overview", nil)
	if !handled || err != nil {
		t.Fatalf("nerv_case_overview list failed: handled=%v err=%v", handled, err)
	}
	if caseListRes.(map[string]any)["count"].(int) < 1 {
		t.Fatalf("expected at least 1 secure case, got %+v", caseListRes)
	}

	caseDetailRes, handled, err := s.handleSystemMCP(ctx, secSeat, "nerv_case_overview", json.RawMessage(`{"case_id":"CASE-MCP-1"}`))
	if !handled || err != nil {
		t.Fatalf("nerv_case_overview detail failed: handled=%v err=%v", handled, err)
	}
	if caseDetailRes.(map[string]any)["case_id"] != "CASE-MCP-1" {
		t.Fatalf("unexpected case detail: %+v", caseDetailRes)
	}

	// Open-zone seat must not read secure-zone cases.
	if _, _, err := s.handleSystemMCP(ctx, openSeat, "nerv_case_overview", json.RawMessage(`{"case_id":"CASE-MCP-1"}`)); !errors.Is(err, zone.ErrZoneWriteDownDenied) {
		t.Fatalf("expected ErrZoneWriteDownDenied for open seat reading secure case, got %v", err)
	}

	relRes, handled, err := s.handleSystemMCP(ctx, secSeat, "nerv_release_overview", nil)
	if !handled || err != nil {
		t.Fatalf("nerv_release_overview failed: handled=%v err=%v", handled, err)
	}
	if relRes.(map[string]any)["zone"] != string(zone.Secure) {
		t.Fatalf("unexpected release overview zone: %+v", relRes)
	}

	if _, handled, err := s.handleSystemMCP(ctx, openSeat, "nerv_release_update_plan", json.RawMessage(`{"release_id":"REL-1"}`)); !handled || !errors.Is(err, zone.ErrZoneWriteDownDenied) {
		t.Fatalf("expected open-zone release write denial, got handled=%v err=%v", handled, err)
	}

	var streamedSeqs []int
	var streamedCounts []int
	col := uiCommandCollector{
		onAdd: func(seq int, cmds []UICommand) {
			streamedSeqs = append(streamedSeqs, seq)
			streamedCounts = append(streamedCounts, len(cmds))
		},
	}
	guideCtx := withUICommandCollector(ctx, &col)
	uiRes, handled, err := s.handleSystemMCP(guideCtx, secSeat, "nerv_ui_guide", json.RawMessage(`{"commands":[{"type":"navigate","path":"/releases"},{"type":"attention","target_id":"REL-42","style":"spotlight","message":"여기 차단 사유를 확인하세요."}]}`))
	if !handled || err != nil {
		t.Fatalf("nerv_ui_guide failed: handled=%v err=%v", handled, err)
	}
	if uiRes.(map[string]any)["queued"] != 2 || len(col.snapshot()) != 2 {
		t.Fatalf("expected 2 queued ui commands, got res=%+v snap=%+v", uiRes, col.snapshot())
	}
	if len(streamedSeqs) != 1 || streamedSeqs[0] != 1 || streamedCounts[0] != 2 {
		t.Fatalf("expected immediate onAdd callback with seq=1 count=2, got seqs=%v counts=%v", streamedSeqs, streamedCounts)
	}
	if _, _, err := s.handleSystemMCP(guideCtx, secSeat, "nerv_ui_guide", json.RawMessage(`{"commands":[{"type":"navigate","path":"https://evil.example"}]}`)); err == nil {
		t.Fatalf("expected external navigate path to be rejected")
	}

	// fill command: single selector+value and multi-field map
	fillRes, handled, err := s.handleSystemMCP(guideCtx, secSeat, "nerv_ui_guide", json.RawMessage(`{"commands":[{"type":"fill","selector":"#new-case-goal","value":"결제 API 타임아웃 재현 및 수정"},{"type":"fill","fields":{"#new-case-seat":"builder","#new-case-details":"재현 절차와 로그 첨부"}}]}`))
	if !handled || err != nil {
		t.Fatalf("nerv_ui_guide fill failed: handled=%v err=%v", handled, err)
	}
	if fillRes.(map[string]any)["queued"] != 2 {
		t.Fatalf("expected 2 queued fill commands, got %+v", fillRes)
	}
	// sensitive field must be rejected
	// Quoted keys in fields map (e.g. from tool-call serializers) must be normalized cleanly.
	quotedFillRes, handled, err := s.handleSystemMCP(guideCtx, secSeat, "nerv_ui_guide", json.RawMessage(`{"commands":[{"type":"fill","fields":{"\"#new-rel-id\"":"REL-2026.12.07-v0.5.1","'#new-rel-version'":"v0.5.1"}}]}`))
	if !handled || err != nil {
		t.Fatalf("nerv_ui_guide quoted fields failed: handled=%v err=%v", handled, err)
	}
	if cmds, ok := quotedFillRes.(map[string]any)["commands"].([]UICommand); !ok || len(cmds) != 1 || cmds[0].Fields["#new-rel-id"] != "REL-2026.12.07-v0.5.1" || cmds[0].Fields["#new-rel-version"] != "v0.5.1" {
		t.Fatalf("expected normalized selector keys in fill fields, got %+v", quotedFillRes)
	}

	if _, _, err := s.handleSystemMCP(guideCtx, secSeat, "nerv_ui_guide", json.RawMessage(`{"commands":[{"type":"fill","selector":"#oidc-secret","value":"super-secret"}]}`)); err == nil {
		t.Fatalf("expected sensitive fill selector to be rejected")
	}
	if _, _, err := s.handleSystemMCP(guideCtx, secSeat, "nerv_ui_guide", json.RawMessage(`{"commands":[{"type":"fill","fields":{"#user-password":"1234"}}]}`)); err == nil {
		t.Fatalf("expected sensitive fill map entry to be rejected")
	}
	if _, _, err := s.handleSystemMCP(guideCtx, secSeat, "nerv_ui_guide", json.RawMessage(`{"commands":[{"type":"fill"}]}`)); err == nil {
		t.Fatalf("expected empty fill command to be rejected")
	}

	// nerv_runtime_overview: secure seat gets runs, scheduler, usage, vaults, and doctor
	rtSec, handled, err := s.handleSystemMCP(ctx, secSeat, "nerv_runtime_overview", nil)
	if !handled || err != nil {
		t.Fatalf("nerv_runtime_overview (secure) failed: handled=%v err=%v", handled, err)
	}
	rtSecMap := rtSec.(map[string]any)
	for _, key := range []string{"active_runs", "delegates", "scheduler", "usage", "vaults", "doctor"} {
		if _, ok := rtSecMap[key]; !ok {
			t.Fatalf("expected key %q in secure nerv_runtime_overview, got keys=%v", key, rtSecMap)
		}
	}

	// nerv_runtime_overview: open seat gets zone-scoped runtime data but NOT host doctor diagnostics
	rtOpen, handled, err := s.handleSystemMCP(ctx, openSeat, "nerv_runtime_overview", json.RawMessage(`{"section":"all"}`))
	if !handled || err != nil {
		t.Fatalf("nerv_runtime_overview (open) failed: handled=%v err=%v", handled, err)
	}
	rtOpenMap := rtOpen.(map[string]any)
	if _, hasDoctor := rtOpenMap["doctor"]; hasDoctor {
		t.Fatalf("open-zone seat must not receive host doctor diagnostics: %+v", rtOpenMap)
	}
	if _, ok := rtOpenMap["scheduler"]; !ok {
		t.Fatalf("expected scheduler in open nerv_runtime_overview: %+v", rtOpenMap)
	}
}

func TestSystemMCPWorkspaceScopeEnforcement(t *testing.T) {
	ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
	defer cancel()
	store, err := jsonl.New(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	s := NewService(store, nil)
	s.WithWorkspaces(map[string]workspace.Workspace{
		"ws-a": {ID: "ws-a", Name: "Alpha", Seats: []string{"magi"}, Repositories: []string{"repo-a"}},
		"ws-b": {ID: "ws-b", Name: "Beta", Seats: []string{"other"}, Repositories: []string{"repo-b"}},
	})
	if _, err := s.OpenCaseWithOptions(ctx, OpenCaseOptions{ID: "CASE-A", Goal: "Alpha work", Zone: zone.Secure, WorkspaceID: "ws-a", MaxMinutes: 10, MaxCostUSD: 1}); err != nil {
		t.Fatal(err)
	}
	if _, err := s.OpenCaseWithOptions(ctx, OpenCaseOptions{ID: "CASE-B", Goal: "Beta secret", Zone: zone.Secure, WorkspaceID: "ws-b", MaxMinutes: 10, MaxCostUSD: 1}); err != nil {
		t.Fatal(err)
	}
	if _, err := s.PlanRelease(ctx, delivery.Release{
		ReleaseID:   "REL-A",
		ProjectID:   "proj-a",
		WorkspaceID: "ws-a",
		Version:     "v1.0.0",
		Zone:        zone.Secure,
		Deployment:  delivery.DeploymentPlan{Environment: delivery.EnvStaging, RollbackRef: "v0.9.0"},
		TestSchedule: []delivery.TestMilestone{
			{MilestoneID: "m1", Title: "Smoke", Status: delivery.MilestonePending},
		},
	}); err != nil {
		t.Fatal(err)
	}
	if _, err := s.PlanRelease(ctx, delivery.Release{
		ReleaseID:   "REL-B",
		ProjectID:   "proj-b",
		WorkspaceID: "ws-b",
		Version:     "v2.0.0",
		Zone:        zone.Secure,
		Deployment:  delivery.DeploymentPlan{Environment: delivery.EnvStaging, RollbackRef: "v1.9.0"},
		TestSchedule: []delivery.TestMilestone{
			{MilestoneID: "m1", Title: "Smoke", Status: delivery.MilestonePending},
		},
	}); err != nil {
		t.Fatal(err)
	}

	secSeat := archetype.Seat{SeatID: "magi", Zone: zone.Secure}
	wsACtx := WithMCPCallerScope(ctx, MCPCallerScope{WorkspaceID: "ws-a", Role: "operator"})
	wsAViewerCtx := WithMCPCallerScope(ctx, MCPCallerScope{WorkspaceID: "ws-a", Role: "viewer"})

	// Cross-workspace case and release reads must fail.
	if _, _, err := s.handleSystemMCP(wsACtx, secSeat, "nerv_case_overview", json.RawMessage(`{"case_id":"CASE-B"}`)); err == nil {
		t.Fatalf("expected cross-workspace case read to be denied")
	}
	if _, _, err := s.handleSystemMCP(wsACtx, secSeat, "nerv_release_overview", json.RawMessage(`{"release_id":"REL-B"}`)); err == nil {
		t.Fatalf("expected cross-workspace release read to be denied")
	}
	// Cross-workspace release mutation must fail.
	if _, _, err := s.handleSystemMCP(wsACtx, secSeat, "nerv_release_update_plan", json.RawMessage(`{"release_id":"REL-B","title":"hijacked"}`)); err == nil {
		t.Fatalf("expected cross-workspace release update to be denied")
	}
	// Viewer role in same workspace must not mutate releases.
	if _, _, err := s.handleSystemMCP(wsAViewerCtx, secSeat, "nerv_release_update_plan", json.RawMessage(`{"release_id":"REL-A","title":"viewer-edit"}`)); err == nil {
		t.Fatalf("expected viewer release update to be denied")
	}
	// Operator in same workspace can mutate REL-A and records change summary in collector.
	var changeCol mcpChangeCollector
	wsAChangeCtx := withMCPChangeCollector(wsACtx, &changeCol)
	if _, handled, err := s.handleSystemMCP(wsAChangeCtx, secSeat, "nerv_release_update_plan", json.RawMessage(`{"release_id":"REL-A","title":"Alpha updated"}`)); !handled || err != nil {
		t.Fatalf("expected same-workspace operator release update to succeed, got handled=%v err=%v", handled, err)
	}
	rec := changeCol.snapshot()
	if rec == nil || rec.Target != "REL-A" || rec.Summary == "" {
		t.Fatalf("expected recorded MCP change for REL-A, got %+v", rec)
	}

	// Shared seat running cases from ws-a, ws-b, and a non-case direct run:
	// ws-a scoped nerv_runtime_overview must return ONLY CASE-A's active run.
	s.activeRunsMu.Lock()
	s.activeRuns["run-a"] = activeRunEntry{info: ActiveRunInfo{RunID: "run-a", CaseID: "CASE-A", SeatID: "magi", Zone: zone.Secure}}
	s.activeRuns["run-b"] = activeRunEntry{info: ActiveRunInfo{RunID: "run-b", CaseID: "CASE-B", SeatID: "magi", Zone: zone.Secure}}
	s.activeRuns["run-direct"] = activeRunEntry{info: ActiveRunInfo{RunID: "run-direct", CaseID: "", SeatID: "magi", Zone: zone.Secure}}
	s.activeRunsMu.Unlock()
	rtRes, handled, err := s.handleSystemMCP(wsACtx, secSeat, "nerv_runtime_overview", json.RawMessage(`{"section":"runs"}`))
	if !handled || err != nil {
		t.Fatalf("nerv_runtime_overview (ws-a) failed: handled=%v err=%v", handled, err)
	}
	runs, _ := rtRes.(map[string]any)["active_runs"].([]ActiveRunInfo)
	if len(runs) != 1 || runs[0].RunID != "run-a" {
		t.Fatalf("expected only ws-a active run run-a, got %+v", runs)
	}
}

type stubMCPArtifactStore struct {
	recs []port.ArtifactRecord
}

func (st *stubMCPArtifactStore) Publish(_ context.Context, rec port.ArtifactRecord) error {
	st.recs = append(st.recs, rec)
	return nil
}
func (st *stubMCPArtifactStore) ListVisible(_ context.Context, readerZone zone.Zone) ([]port.ArtifactRecord, error) {
	var out []port.ArtifactRecord
	for _, r := range st.recs {
		if readerZone == zone.Open && r.OriginZone != zone.Open {
			continue
		}
		out = append(out, r)
	}
	return out, nil
}
func (st *stubMCPArtifactStore) Lookup(_ context.Context, readerZone zone.Zone, uriWithVersion string) (port.ArtifactRecord, bool, error) {
	return port.ArtifactRecord{}, false, nil
}
func (st *stubMCPArtifactStore) ReadContent(_ context.Context, readerZone zone.Zone, uriWithVersion string) ([]byte, port.ArtifactRecord, error) {
	for _, r := range st.recs {
		if readerZone == zone.Open && r.OriginZone != zone.Open {
			continue
		}
		if uriWithVersion == r.ArtifactURI+"@v1" || uriWithVersion == r.ArtifactURI+"@v2" {
			return []byte(r.Content), r, nil
		}
	}
	return nil, port.ArtifactRecord{}, errors.New("not found")
}

func TestSystemMCPHubOverview(t *testing.T) {
	ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
	defer cancel()
	store, err := jsonl.New(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	artStore := &stubMCPArtifactStore{
		recs: []port.ArtifactRecord{
			{
				ArtifactURI:  "specs/team-plan-features",
				Version:      1,
				Title:        "팀 요금제 명세 v1",
				OriginZone:   zone.Secure,
				WorkspaceID:  "ws-a",
				SourceCaseID: "CASE-A",
				ProducerSeat: "magi",
				Content:      "# v1 명세",
			},
			{
				ArtifactURI:  "specs/team-plan-features",
				Version:      2,
				Title:        "팀 요금제 명세 v2",
				OriginZone:   zone.Secure,
				WorkspaceID:  "ws-a",
				SourceCaseID: "CASE-A",
				ProducerSeat: "magi",
				DerivedFrom:  []string{"specs/team-plan-features@v1"},
				Content:      "# v2 최신 명세",
			},
			{
				ArtifactURI:  "specs/ws-b-only",
				Version:      1,
				Title:        "B팀 전용 문서",
				OriginZone:   zone.Secure,
				WorkspaceID:  "ws-b",
				SourceCaseID: "CASE-B",
				Content:      "# B팀 기밀",
			},
			{
				ArtifactURI:  "market/competitor-pricing",
				Version:      1,
				Title:        "공개 요금제 비교",
				OriginZone:   zone.Open,
				WorkspaceID:  "ws-a",
				ProducerSeat: "open-scout",
				Content:      "| SaaS | Price |",
			},
		},
	}
	s := NewService(store, nil)
	s.WithWorkspaces(map[string]workspace.Workspace{
		"ws-a": {ID: "ws-a", Name: "Alpha", Seats: []string{"magi"}},
		"ws-b": {ID: "ws-b", Name: "Beta", Seats: []string{"magi"}},
	})
	s.artifacts = artStore
	secSeat := archetype.Seat{SeatID: "magi", Zone: zone.Secure}
	openSeat := archetype.Seat{SeatID: "open-scout", Zone: zone.Open}

	// Secure list & query
	listRes, handled, err := s.handleSystemMCP(ctx, secSeat, "nerv_hub_overview", json.RawMessage(`{"query":"요금제"}`))
	if !handled || err != nil {
		t.Fatalf("nerv_hub_overview list failed: handled=%v err=%v", handled, err)
	}
	if cnt, _ := listRes.(map[string]any)["count"].(int); cnt != 3 {
		t.Fatalf("expected 3 matching artifacts, got %+v", listRes)
	}

	// Detail lookup without @v returns latest version (v2) + versions list
	detLatest, handled, err := s.handleSystemMCP(ctx, secSeat, "nerv_hub_overview", json.RawMessage(`{"artifact_uri":"specs/team-plan-features"}`))
	if !handled || err != nil {
		t.Fatalf("nerv_hub_overview detail failed: handled=%v err=%v", handled, err)
	}
	detMap := detLatest.(map[string]any)
	if detMap["version"] != 2 || detMap["content"] != "# v2 최신 명세" {
		t.Fatalf("expected latest v2 content, got %+v", detMap)
	}

	// Open seat cannot read secure artifact
	if _, _, err := s.handleSystemMCP(ctx, openSeat, "nerv_hub_overview", json.RawMessage(`{"artifact_uri":"specs/team-plan-features@v1"}`)); !errors.Is(err, zone.ErrZoneWriteDownDenied) {
		t.Fatalf("expected ErrZoneWriteDownDenied for open seat reading secure artifact, got %v", err)
	}

	// Workspace-scoped caller cannot read ws-b artifact
	wsACtx := WithMCPCallerScope(ctx, MCPCallerScope{WorkspaceID: "ws-a", Role: "operator"})
	if _, _, err := s.handleSystemMCP(wsACtx, secSeat, "nerv_hub_overview", json.RawMessage(`{"artifact_uri":"specs/ws-b-only"}`)); err == nil {
		t.Fatalf("expected cross-workspace artifact read to be denied")
	}
}
