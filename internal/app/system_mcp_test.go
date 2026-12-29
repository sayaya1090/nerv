package app

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/sayaya1090/nerv/internal/adapter/declass"
	"github.com/sayaya1090/nerv/internal/adapter/store/jsonl"
	"github.com/sayaya1090/nerv/internal/core/archetype"
	"github.com/sayaya1090/nerv/internal/core/caseflow"
	"github.com/sayaya1090/nerv/internal/core/delivery"
	"github.com/sayaya1090/nerv/internal/core/ledger"
	"github.com/sayaya1090/nerv/internal/core/workspace"
	"github.com/sayaya1090/nerv/internal/core/zone"
	"github.com/sayaya1090/nerv/internal/port"
)

func TestSystemMCPGuideAndOverview(t *testing.T) {
	t.Parallel()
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

	// Verify the built-in document, including the default guide returned without a doc selector.
	for _, body := range []string{guideMap["guide"].(string), docRes.(map[string]any)["content"].(string)} {
		for _, want := range []string{
			"/work/cases?create=1", "/work/routines/<ROUTINE-ID>", "/work/runs/<RUN-ID>",
			"/companions/<SEAT-ID>?tab=work", "/releases/stages/<STAGE-ID>",
			`[data-ms-field="owner_seat"]`, "#new-case-goal", "#submit-new-case",
		} {
			if !strings.Contains(body, want) {
				t.Errorf("embedded console guide missing %q", want)
			}
		}
	}
	var scenario uiCommandCollector
	_, handled, err = s.handleSystemMCP(withUICommandCollector(ctx, &scenario), secSeat, "nerv_ui_guide", json.RawMessage(`{"commands":[
		{"type":"navigate","path":"/work/cases?create=1"},
		{"type":"fill","selector":"#new-case-goal","value":"가이드 검증"},
		{"type":"attention","selector":"#submit-new-case","message":"검토 후 등록하세요."}
	]}`))
	if cmds := scenario.snapshot(); !handled || err != nil || len(cmds) != 3 || cmds[0].Path != "/work/cases?create=1" || cmds[1].Selector != "#new-case-goal" || cmds[2].Selector != "#submit-new-case" {
		t.Fatalf("unexpected guide commands: %+v (%v)", cmds, err)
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
	if b, _ := json.Marshal(quotedFillRes); strings.Contains(string(b), "v0.5.1") {
		t.Fatal("fill payload leaked")
	}
	if cmds := col.snapshot()[4:]; len(cmds) != 1 || cmds[0].Fields["#new-rel-id"] != "REL-2026.12.07-v0.5.1" || cmds[0].Fields["#new-rel-version"] != "v0.5.1" {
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
	t.Parallel()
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
	s.WithProjects(map[string]delivery.Project{"proj-a": {WorkspaceID: "ws-a", Zone: zone.Secure, BackMergeSettings: delivery.BackMergeSettings{BackMergeMode: "disabled", PRUsage: "allowed"}}, "proj-b": {WorkspaceID: "ws-b", Zone: zone.Secure, BackMergeSettings: delivery.BackMergeSettings{BackMergeMode: "disabled", PRUsage: "allowed"}}})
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
	t.Parallel()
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

func TestSystemMCPHubPublishArtifact(t *testing.T) {
	t.Parallel()
	ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
	defer cancel()
	store, err := jsonl.New(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	s := NewService(store, declass.New())
	s.artifacts = store
	s.WithWorkspaces(map[string]workspace.Workspace{
		"ws-a": {ID: "ws-a", Name: "Alpha", Seats: []string{"magi", "open-scout"}},
		"ws-b": {ID: "ws-b", Name: "Beta", Seats: []string{"magi"}},
	})
	if _, err := s.OpenCaseWithOptions(ctx, OpenCaseOptions{
		ID: "CASE-A1", Goal: "Alpha 설계", Zone: zone.Secure, WorkspaceID: "ws-a", MaxMinutes: 10, MaxCostUSD: 1,
	}); err != nil {
		t.Fatal(err)
	}
	if _, err := s.OpenCaseWithOptions(ctx, OpenCaseOptions{
		ID: "CASE-B1", Goal: "Beta 설계", Zone: zone.Secure, WorkspaceID: "ws-b", MaxMinutes: 10, MaxCostUSD: 1,
	}); err != nil {
		t.Fatal(err)
	}

	secSeat := archetype.Seat{SeatID: "magi", ArchetypeID: "architect", Zone: zone.Secure}
	openSeat := archetype.Seat{SeatID: "open-scout", ArchetypeID: "researcher", Zone: zone.Open}
	wsACtx := WithMCPCallerScope(ctx, MCPCallerScope{WorkspaceID: "ws-a", Role: "operator"})

	// 1. Secure publish v1 + readback via nerv_hub_overview
	pub1, handled, err := s.handleSystemMCP(wsACtx, secSeat, "nerv_hub_publish_artifact", json.RawMessage(`{
		"name": "specs/api-design",
		"title": "API 설계서 초안",
		"case_id": "CASE-A1",
		"content": "# API Design v1\n\n- endpoint: /api/v1/items"
	}`))
	if !handled || err != nil {
		t.Fatalf("publish v1 failed: handled=%v err=%v", handled, err)
	}
	m1 := pub1.(map[string]any)
	if m1["artifact_uri"] != "specs/api-design@v1" || m1["version"] != 1 || m1["zone"] != "secure" || m1["hub_path"] != "/hub" {
		t.Fatalf("unexpected v1 publish result: %+v", m1)
	}
	if sha, _ := m1["sha256"].(string); len(sha) != 64 {
		t.Fatalf("expected 64-char sha256, got %q", sha)
	}

	// 2. Auto-version increment (@v2) + derived_from lineage metadata
	pub2, handled, err := s.handleSystemMCP(wsACtx, secSeat, "nerv_hub_publish_artifact", json.RawMessage(`{
		"name": "specs/api-design",
		"title": "API 설계서 개정판",
		"case_id": "CASE-A1",
		"derived_from": ["specs/api-design@v1"],
		"content": "# API Design v2\n\n- endpoint: /api/v2/items"
	}`))
	if !handled || err != nil {
		t.Fatalf("publish v2 failed: handled=%v err=%v", handled, err)
	}
	m2 := pub2.(map[string]any)
	if m2["artifact_uri"] != "specs/api-design@v2" || m2["version"] != 2 {
		t.Fatalf("expected auto-incremented @v2, got %+v", m2)
	}

	// Verify nerv_hub_overview returns latest v2 with content, versions [1,2], and derived_from
	det, handled, err := s.handleSystemMCP(wsACtx, secSeat, "nerv_hub_overview", json.RawMessage(`{"artifact_uri":"specs/api-design"}`))
	if !handled || err != nil {
		t.Fatalf("nerv_hub_overview after publish failed: handled=%v err=%v", handled, err)
	}
	detMap := det.(map[string]any)
	if detMap["version"] != 2 || !strings.Contains(detMap["content"].(string), "API Design v2") {
		t.Fatalf("expected v2 content from nerv_hub_overview, got %+v", detMap)
	}
	if vers, _ := detMap["versions"].([]int); !slices.Equal(vers, []int{1, 2}) {
		t.Fatalf("expected versions [1 2], got %+v", detMap["versions"])
	}
	if derived, _ := detMap["derived_from"].([]string); !slices.Equal(derived, []string{"specs/api-design@v1"}) {
		t.Fatalf("expected derived_from [specs/api-design@v1], got %+v", detMap["derived_from"])
	}

	// 3. Open zone publish blocked when content contains secrets
	if _, _, err := s.handleSystemMCP(ctx, openSeat, "nerv_hub_publish_artifact", json.RawMessage(`{
		"name": "reports/leak-test",
		"content": "leaked token ghp_123456789012345678901234567890123456"
	}`)); !errors.Is(err, zone.ErrZoneWriteDownDenied) {
		t.Fatalf("expected ErrZoneWriteDownDenied for open-zone secret content, got %v", err)
	}

	// Clean open zone publish succeeds
	pubOpen, _, err := s.handleSystemMCP(ctx, openSeat, "nerv_hub_publish_artifact", json.RawMessage(`{
		"name": "reports/public-summary",
		"title": "공개 요약",
		"content": "# Public Summary\n\nSafe markdown content."
	}`))
	if err != nil {
		t.Fatalf("expected clean open-zone publish to succeed, got %v", err)
	}
	if pubOpen.(map[string]any)["zone"] != "open" || pubOpen.(map[string]any)["artifact_uri"] != "reports/public-summary@v1" {
		t.Fatalf("unexpected open publish result: %+v", pubOpen)
	}

	// 4. Open seat cannot link a secure-zone case
	if _, _, err := s.handleSystemMCP(ctx, openSeat, "nerv_hub_publish_artifact", json.RawMessage(`{
		"name": "reports/cross-zone",
		"case_id": "CASE-A1",
		"content": "clean text"
	}`)); !errors.Is(err, zone.ErrZoneWriteDownDenied) {
		t.Fatalf("expected ErrZoneWriteDownDenied for open seat linking secure case, got %v", err)
	}

	// 5. Cross-workspace case_id link is denied
	if _, _, err := s.handleSystemMCP(wsACtx, secSeat, "nerv_hub_publish_artifact", json.RawMessage(`{
		"name": "specs/cross-ws",
		"case_id": "CASE-B1",
		"content": "# cross workspace attempt"
	}`)); err == nil || !strings.Contains(err.Error(), "unavailable in workspace") {
		t.Fatalf("expected cross-workspace case_id to be denied, got %v", err)
	}

	// 6. Viewer role cannot publish
	viewerCtx := WithMCPCallerScope(ctx, MCPCallerScope{WorkspaceID: "ws-a", Role: "viewer"})
	if _, _, err := s.handleSystemMCP(viewerCtx, secSeat, "nerv_hub_publish_artifact", json.RawMessage(`{
		"name": "specs/viewer-denied",
		"content": "# denied"
	}`)); err == nil {
		t.Fatalf("expected viewer role publish to be denied")
	}
}

func TestSystemMCPCaseOverview_LightweightOutputsAndPendingDecisionsFilter(t *testing.T) {
	t.Parallel()
	ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
	defer cancel()
	store, err := jsonl.New(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	s := NewService(store, nil)
	if _, err := s.OpenCase(ctx, "CASE-SLIM-1", "경량 응답 및 미결 결정 필터 검증", zone.Secure, 10, 1); err != nil {
		t.Fatal(err)
	}

	// Add 1 resolved decision and 1 pending (unresolved) decision.
	actor := ledger.Actor{Kind: "coordinator", ID: "nerv"}
	for _, dec := range []caseflow.DecisionItem{
		{
			DecisionID:       "dec_resolved",
			CaseID:           "CASE-SLIM-1",
			Zone:             zone.Secure,
			Kind:             caseflow.KindAgentClarify,
			RiskTier:         caseflow.RiskLow,
			BlockingCase:     true,
			Headline:         "Already resolved decision",
			TriedAndEvidence: []string{"checked logs"},
			Options: []caseflow.DecisionOption{
				{OptionID: "opt-1", Label: "Approve", ExpectedOutcome: "Proceed"},
				{OptionID: "opt-2", Label: "Reject", ExpectedOutcome: "Stop"},
			},
			SystemActions:  []string{"defer", "abort_case"},
			Recommendation: "opt-1",
		},
		{
			DecisionID:       "dec_pending",
			CaseID:           "CASE-SLIM-1",
			Zone:             zone.Secure,
			Kind:             caseflow.KindAgentClarify,
			RiskTier:         caseflow.RiskLow,
			BlockingCase:     true,
			Headline:         "Still waiting decision",
			TriedAndEvidence: []string{"checked logs"},
			Options: []caseflow.DecisionOption{
				{OptionID: "opt-1", Label: "Approve", ExpectedOutcome: "Proceed"},
				{OptionID: "opt-2", Label: "Reject", ExpectedOutcome: "Stop"},
			},
			SystemActions:  []string{"defer", "abort_case"},
			Recommendation: "opt-1",
		},
	} {
		raw, _ := json.Marshal(dec)
		if _, err := store.AppendCase(ctx, "CASE-SLIM-1", ledger.Event{
			Type:   ledger.DecisionRequested,
			CaseID: "CASE-SLIM-1",
			Zone:   zone.Secure,
			Actor:  actor,
			Data:   raw,
		}); err != nil {
			t.Fatal(err)
		}
	}
	if err := s.ResolveDecision(ctx, "CASE-SLIM-1", "dec_resolved", "opt-1"); err != nil {
		t.Fatalf("ResolveDecision failed: %v", err)
	}

	// Record 7 large outputs on CASE-SLIM-1.
	largeMarker := "LARGE_EXCERPT_BODY_SHOULD_NOT_APPEAR_BY_DEFAULT"
	for i := 1; i <= 7; i++ {
		if err := s.RecordCaseAgentOutput(zone.Secure, CaseAgentOutputEntry{
			OutputID:      fmt.Sprintf("out-%d", i),
			RunID:         fmt.Sprintf("run-%d", i),
			CaseID:        "CASE-SLIM-1",
			SeatID:        "magi",
			Delegate:      "codex",
			Zone:          zone.Secure,
			Mode:          "execute",
			Status:        "completed",
			RequestPrompt: strings.Repeat("P", 1024),
			Headline:      fmt.Sprintf("Turn %d completed", i),
			Excerpt:       largeMarker + strings.Repeat("X", 2048),
			CreatedAt:     time.Now().UTC().Format(time.RFC3339),
		}); err != nil {
			t.Fatal(err)
		}
	}

	secSeat := archetype.Seat{SeatID: "magi", Zone: zone.Secure}

	// 1. Default single-case detail: pending_decisions has ONLY DEC-PENDING; recent_outputs is omitted.
	detailRaw, handled, err := s.handleSystemMCP(ctx, secSeat, "nerv_case_overview", json.RawMessage(`{"case_id":"CASE-SLIM-1"}`))
	if !handled || err != nil {
		t.Fatalf("nerv_case_overview default detail failed: handled=%v err=%v", handled, err)
	}
	detailMap := detailRaw.(map[string]any)
	pending, _ := detailMap["pending_decisions"].([]caseflow.DecisionItem)
	if len(pending) != 1 || pending[0].DecisionID != "dec_pending" {
		t.Fatalf("expected only dec_pending in pending_decisions, got %+v", pending)
	}
	if detailMap["resolved_decision_count"] != 1 {
		t.Fatalf("expected resolved_decision_count=1, got %+v", detailMap["resolved_decision_count"])
	}
	if _, hasResolved := detailMap["resolved_decisions"]; hasResolved {
		t.Fatalf("expected resolved_decisions to be omitted by default")
	}
	if _, hasFullOutputs := detailMap["recent_outputs"]; hasFullOutputs {
		t.Fatalf("expected recent_outputs to be omitted by default")
	}
	if detailMap["recent_output_count"] != 7 {
		t.Fatalf("expected recent_output_count=7, got %+v", detailMap["recent_output_count"])
	}
	summaries, _ := detailMap["recent_output_summaries"].([]caseOutputSummary)
	if len(summaries) != 5 || summaries[0].OutputID != "out-3" || summaries[4].OutputID != "out-7" {
		t.Fatalf("expected last 5 compact output summaries (out-3..out-7), got %+v", summaries)
	}
	encodedDefault, _ := json.Marshal(detailMap)
	if strings.Contains(string(encodedDefault), largeMarker) {
		t.Fatalf("default nerv_case_overview response leaked full output excerpt")
	}

	// 2. List mode: pending_decisions on case summary also filters out resolved decisions.
	listRaw, handled, err := s.handleSystemMCP(ctx, secSeat, "nerv_case_overview", nil)
	if !handled || err != nil {
		t.Fatalf("nerv_case_overview list failed: handled=%v err=%v", handled, err)
	}
	listJSON, _ := json.Marshal(listRaw)
	if strings.Contains(string(listJSON), "dec_resolved") || !strings.Contains(string(listJSON), "dec_pending") {
		t.Fatalf("expected list pending_decisions to contain only dec_pending, got %s", string(listJSON))
	}

	// 3. Explicit opt-in: include_outputs=true & include_resolved_decisions=true return full details.
	fullRaw, handled, err := s.handleSystemMCP(ctx, secSeat, "nerv_case_overview", json.RawMessage(`{"case_id":"CASE-SLIM-1","include_outputs":true,"include_resolved_decisions":true}`))
	if !handled || err != nil {
		t.Fatalf("nerv_case_overview full opt-in failed: handled=%v err=%v", handled, err)
	}
	fullMap := fullRaw.(map[string]any)
	fullOutputs, _ := fullMap["recent_outputs"].([]CaseAgentOutputEntry)
	if len(fullOutputs) != 7 {
		t.Fatalf("expected 7 full recent_outputs when include_outputs=true, got %d", len(fullOutputs))
	}
	if _, hasSummaries := fullMap["recent_output_summaries"]; hasSummaries {
		t.Fatalf("expected recent_output_summaries to be omitted when include_outputs=true")
	}
	resolved, _ := fullMap["resolved_decisions"].([]caseflow.DecisionItem)
	if len(resolved) != 1 || resolved[0].DecisionID != "dec_resolved" {
		t.Fatalf("expected dec_resolved in resolved_decisions when include_resolved_decisions=true, got %+v", resolved)
	}
	encodedFull, _ := json.Marshal(fullMap)
	if !strings.Contains(string(encodedFull), largeMarker) {
		t.Fatalf("expected full excerpt in response when include_outputs=true")
	}
}

func TestSystemMCPGuide_TOCAndSectionSlicing(t *testing.T) {
	t.Parallel()
	ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
	defer cancel()
	store, err := jsonl.New(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	s := NewService(store, nil)
	secSeat := archetype.Seat{SeatID: "magi", Zone: zone.Secure}

	// 1. toc_only=true returns headings metadata without document body.
	tocRes, handled, err := s.handleSystemMCP(ctx, secSeat, "nerv_system_guide", json.RawMessage(`{"doc":"AGENT_GUIDE.md","toc_only":true}`))
	if !handled || err != nil {
		t.Fatalf("toc_only lookup failed: handled=%v err=%v", handled, err)
	}
	tocMap := tocRes.(map[string]any)
	if _, hasContent := tocMap["content"]; hasContent {
		t.Fatalf("expected toc_only response to omit content")
	}
	toc, _ := tocMap["toc"].([]docHeading)
	if len(toc) < 3 {
		t.Fatalf("expected multiple headings in AGENT_GUIDE.md toc, got %d", len(toc))
	}
	totalBytes, _ := tocMap["total_bytes"].(int)
	if totalBytes <= 0 || tocMap["total_lines"].(int) <= 0 {
		t.Fatalf("expected positive total_bytes/total_lines, got %+v", tocMap)
	}

	// Pick a level-2+ heading to test targeted section slicing.
	var targetHeading docHeading
	for _, h := range toc {
		if h.Level >= 2 {
			targetHeading = h
			break
		}
	}
	if targetHeading.Title == "" {
		targetHeading = toc[len(toc)-1]
	}

	// 2. section query extracts only matching section(s) — much smaller than full doc.
	secArgs, _ := json.Marshal(map[string]any{"doc": "AGENT_GUIDE.md", "section": targetHeading.Title})
	secRes, handled, err := s.handleSystemMCP(ctx, secSeat, "nerv_system_guide", secArgs)
	if !handled || err != nil {
		t.Fatalf("section lookup failed: handled=%v err=%v", handled, err)
	}
	secMap := secRes.(map[string]any)
	secContent, _ := secMap["content"].(string)
	matched, _ := secMap["matched_sections"].([]docHeading)
	if len(matched) == 0 || !strings.Contains(secContent, targetHeading.Title) {
		t.Fatalf("expected matched section %q in content, got matched=%+v", targetHeading.Title, matched)
	}
	if len(secContent) >= totalBytes {
		t.Fatalf("expected sliced section (%d bytes) to be smaller than full doc (%d bytes)", len(secContent), totalBytes)
	}

	// 3. Unmatched section returns empty content plus fallback toc & hint.
	missRes, handled, err := s.handleSystemMCP(ctx, secSeat, "nerv_system_guide", json.RawMessage(`{"doc":"AGENT_GUIDE.md","section":"__nonexistent_heading_xyz__"}`))
	if !handled || err != nil {
		t.Fatalf("unmatched section lookup failed: handled=%v err=%v", handled, err)
	}
	missMap := missRes.(map[string]any)
	if missMap["content"].(string) != "" || len(missMap["toc"].([]docHeading)) == 0 || missMap["hint"] == "" {
		t.Fatalf("expected empty content + fallback toc/hint on section miss, got %+v", missMap)
	}

	// 4. Line range slicing (defaults to AGENT_GUIDE.md when doc omitted).
	lineRes, handled, err := s.handleSystemMCP(ctx, secSeat, "nerv_system_guide", json.RawMessage(`{"start_line":1,"end_line":10}`))
	if !handled || err != nil {
		t.Fatalf("line slice lookup failed: handled=%v err=%v", handled, err)
	}
	lineMap := lineRes.(map[string]any)
	if lineMap["doc"] != "AGENT_GUIDE.md" || lineMap["start_line"] != 1 || lineMap["end_line"] != 10 {
		t.Fatalf("unexpected line slice metadata: %+v", lineMap)
	}
	if gotLines := strings.Split(lineMap["content"].(string), "\n"); len(gotLines) != 10 {
		t.Fatalf("expected 10 lines from start_line=1..end_line=10, got %d", len(gotLines))
	}

	// 5. Backward-compatible {"doc": "..."} still returns content plus toc & hint for long docs.
	fullRes, handled, err := s.handleSystemMCP(ctx, secSeat, "nerv_system_guide", json.RawMessage(`{"doc":"AGENT_GUIDE.md"}`))
	if !handled || err != nil {
		t.Fatalf("full doc lookup failed: handled=%v err=%v", handled, err)
	}
	fullMap := fullRes.(map[string]any)
	if fullMap["content"].(string) == "" || len(fullMap["toc"].([]docHeading)) == 0 {
		t.Fatalf("expected content and toc in full doc response")
	}
	if totalBytes > 8192 && fullMap["hint"] == nil {
		t.Fatalf("expected hint for long document (>8KB)")
	}

	// 6. parseMarkdownTOC ignores '#' comments inside fenced code blocks.
	sample := "# Title\n\n```bash\n# not a heading\n## also not a heading\n```\n\n## Real Section\nbody\n"
	parsed, _ := parseMarkdownTOC(sample)
	if len(parsed) != 2 || parsed[0].Title != "Title" || parsed[1].Title != "Real Section" {
		t.Fatalf("expected fenced code comments to be ignored by parseMarkdownTOC, got %+v", parsed)
	}
}
