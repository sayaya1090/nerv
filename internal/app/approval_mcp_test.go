package app

import (
	"context"
	"encoding/json"
	"errors"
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
)

func TestApprovalMCPTools_ReleaseDeployWaiveAndDeclassify(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	store, err := jsonl.New(t.TempDir())
	if err != nil {
		t.Fatalf("jsonl.New: %v", err)
	}
	svc := NewService(store, declass.New()).WithDeploymentTier("hybrid-zones")
	if err := svc.ApplyRuntimeConfig(RuntimeConfigBundle{
		Workspaces: map[string]workspace.Workspace{
			"nerv":  {ID: "nerv", Name: "NERV"},
			"other": {ID: "other", Name: "Other"},
		},
		Projects: map[string]delivery.Project{
			"nerv-prod":  {BackMergeSettings: delivery.BackMergeSettings{BackMergeMode: "disabled", PRUsage: "allowed"}, ProjectID: "nerv-prod", Name: "nerv-prod", WorkspaceID: "nerv", Zone: zone.Secure},
			"other-prod": {BackMergeSettings: delivery.BackMergeSettings{BackMergeMode: "disabled", PRUsage: "allowed"}, ProjectID: "other-prod", Name: "other-prod", WorkspaceID: "other", Zone: zone.Secure},
		},
	}); err != nil {
		t.Fatalf("ApplyRuntimeConfig: %v", err)
	}

	cNerv, err := svc.OpenCaseWithOptions(ctx, OpenCaseOptions{
		ID: "CASE-NERV", Goal: "Release approval test", Zone: zone.Secure, WorkspaceID: "nerv", MaxMinutes: 30, MaxCostUSD: 5,
	})
	if err != nil {
		t.Fatalf("OpenCase CASE-NERV: %v", err)
	}
	if _, err := svc.OpenCaseWithOptions(ctx, OpenCaseOptions{
		ID: "CASE-OTHER", Goal: "Other workspace case", Zone: zone.Secure, WorkspaceID: "other", MaxMinutes: 30, MaxCostUSD: 5,
	}); err != nil {
		t.Fatalf("OpenCase CASE-OTHER: %v", err)
	}

	if _, err := svc.PlanRelease(ctx, delivery.Release{
		ReleaseID:     "REL-NERV",
		ProjectID:     "nerv-prod",
		WorkspaceID:   "nerv",
		Zone:          zone.Secure,
		Version:       "v1.0.0",
		IncludedCases: []string{cNerv.ID},
		TestSchedule:  []delivery.TestMilestone{{MilestoneID: "ms-1", Title: "Smoke"}},
		Deployment:    delivery.DeploymentPlan{Environment: "production", Strategy: "rolling", RollbackRef: "v0.9.0", CandidateSHA: "abcdef1234567890"},
	}); err != nil {
		t.Fatalf("PlanRelease REL-NERV: %v", err)
	}
	if _, err := svc.PlanRelease(ctx, delivery.Release{
		ReleaseID:     "REL-OTHER",
		ProjectID:     "other-prod",
		WorkspaceID:   "other",
		Zone:          zone.Secure,
		Version:       "v1.0.0",
		IncludedCases: []string{"CASE-OTHER"},
		TestSchedule:  []delivery.TestMilestone{{MilestoneID: "ms-1", Title: "Smoke"}},
		Deployment:    delivery.DeploymentPlan{Environment: "production", Strategy: "rolling", RollbackRef: "v0.9.0", CandidateSHA: "1234567890abcdef"},
	}); err != nil {
		t.Fatalf("PlanRelease REL-OTHER: %v", err)
	}

	artURI := "specs/security-summary@v1"
	artData, _ := json.Marshal(map[string]any{
		"artifact_uri": "specs/security-summary",
		"version":      1,
		"sha256":       sha256Hex([]byte("# Safe summary")),
		"origin_zone":  zone.Secure,
		"source_case":  cNerv.ID,
	})
	if _, err := store.AppendGlobal(ctx, zone.Secure, ledger.Event{
		Type:   ledger.ArtifactPublished,
		CaseID: cNerv.ID,
		Zone:   zone.Secure,
		Actor:  ledger.Actor{Kind: "seat", ID: "agy"},
		Data:   artData,
	}); err != nil {
		t.Fatalf("AppendGlobal ArtifactPublished: %v", err)
	}

	secSeat := archetype.Seat{SeatID: "agy", Zone: zone.Secure}
	openSeat := archetype.Seat{SeatID: "open-bot", Zone: zone.Open}
	opCtx := WithMCPCallerScope(ctx, MCPCallerScope{WorkspaceID: "nerv", Role: "operator"})
	viewerCtx := WithMCPCallerScope(ctx, MCPCallerScope{WorkspaceID: "nerv", Role: "viewer"})

	// 1. Open zone & viewer & cross-workspace blocked for all 3 system MCP tools.
	for _, tc := range []struct {
		tool string
		args string
		bad  string
	}{
		{"nerv_release_request_deploy", `{"release_id":"REL-NERV"}`, `{"release_id":"REL-OTHER"}`},
		{"nerv_release_request_waive", `{"release_id":"REL-NERV","milestone_id":"ms-1","reason":"covered by e2e"}`, `{"release_id":"REL-OTHER","milestone_id":"ms-1","reason":"cross"}`},
		{"nerv_hub_request_declassify", `{"source_uri":"` + artURI + `","summary":"clean summary","case_id":"CASE-NERV"}`, `{"source_uri":"` + artURI + `","summary":"clean summary","case_id":"CASE-OTHER"}`},
	} {
		if _, handled, err := svc.handleSystemMCP(ctx, openSeat, tc.tool, json.RawMessage(tc.args)); !handled || !errors.Is(err, zone.ErrZoneWriteDownDenied) {
			t.Fatalf("%s open seat: handled=%v err=%v", tc.tool, handled, err)
		}
		if _, handled, err := svc.handleSystemMCP(viewerCtx, secSeat, tc.tool, json.RawMessage(tc.args)); !handled || err == nil {
			t.Fatalf("%s viewer role should be blocked: handled=%v err=%v", tc.tool, handled, err)
		}
		if _, handled, err := svc.handleSystemMCP(opCtx, secSeat, tc.tool, json.RawMessage(tc.bad)); !handled || err == nil {
			t.Fatalf("%s cross-workspace should be blocked: handled=%v err=%v", tc.tool, handled, err)
		}
	}

	// 2. Authorized operator in workspace "nerv" submits all 3 approval cards to inbox.
	var changeCol mcpChangeCollector
	opChangeCtx := withMCPChangeCollector(opCtx, &changeCol)

	resDeploy, handled, err := svc.handleSystemMCP(opChangeCtx, secSeat, "nerv_release_request_deploy", json.RawMessage(`{"release_id":"REL-NERV"}`))
	if !handled || err != nil {
		t.Fatalf("nerv_release_request_deploy: handled=%v err=%v", handled, err)
	}
	depMap := resDeploy.(map[string]any)
	if depMap["requested"] != true || depMap["release_id"] != "REL-NERV" || depMap["inbox_path"] != "/inbox" {
		t.Fatalf("unexpected deploy response: %+v", depMap)
	}

	resWaive, handled, err := svc.handleSystemMCP(opChangeCtx, secSeat, "nerv_release_request_waive", json.RawMessage(`{"release_id":"REL-NERV","milestone_id":"ms-1","reason":"already verified"}`))
	if !handled || err != nil {
		t.Fatalf("nerv_release_request_waive: handled=%v err=%v", handled, err)
	}
	waiveMap := resWaive.(map[string]any)
	if waiveMap["requested"] != true || waiveMap["milestone_id"] != "ms-1" || waiveMap["inbox_path"] != "/inbox" {
		t.Fatalf("unexpected waive response: %+v", waiveMap)
	}

	resDecl, handled, err := svc.handleSystemMCP(opChangeCtx, secSeat, "nerv_hub_request_declassify", json.RawMessage(`{"source_uri":"`+artURI+`","summary":"Sanitized public overview","case_id":"CASE-NERV"}`))
	if !handled || err != nil {
		t.Fatalf("nerv_hub_request_declassify: handled=%v err=%v", handled, err)
	}
	declMap := resDecl.(map[string]any)
	if declMap["requested"] != true || declMap["inbox_path"] != "/inbox" {
		t.Fatalf("unexpected declassify response: %+v", declMap)
	}

	// Verify declassify is persisted on CASE-NERV while release-scoped deploy_approve and milestone_waive
	// are persisted independently on the secure global ledger (CaseID == "").
	reloaded, err := svc.LoadCase(ctx, cNerv.ID)
	if err != nil {
		t.Fatalf("LoadCase: %v", err)
	}
	globalDecs, err := svc.GlobalDecisions(ctx)
	if err != nil {
		t.Fatalf("GlobalDecisions: %v", err)
	}
	var hasDeploy, hasWaive, hasDeclass bool
	for _, d := range globalDecs {
		switch d.Kind {
		case caseflow.KindDeployApprove:
			if d.RefID == "REL-NERV" && d.CaseID == "" {
				hasDeploy = true
			}
		case caseflow.KindMilestoneWaive:
			if d.RefID == "REL-NERV:ms-1" && d.CaseID == "" {
				hasWaive = true
			}
		}
	}
	for _, d := range reloaded.Decisions {
		if d.Kind == caseflow.KindDeclassify {
			hasDeclass = true
		}
	}
	if !hasDeploy || !hasWaive || !hasDeclass {
		t.Fatalf("expected all 3 decision kinds (global deploy=%v waive=%v, case declass=%v)", hasDeploy, hasWaive, hasDeclass)
	}
}

func TestPeerMCP_RequestProtectedPaths_WaitApproveAndReuse(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	store, err := jsonl.New(t.TempDir())
	if err != nil {
		t.Fatalf("jsonl.New: %v", err)
	}
	svc := NewService(store, declass.New()).WithDeploymentTier("hybrid-zones")

	cSec, err := svc.OpenCaseWithOptions(ctx, OpenCaseOptions{
		ID: "CASE-PP", Goal: "Edit CI workflow", Zone: zone.Secure, MaxMinutes: 30, MaxCostUSD: 5,
	})
	if err != nil {
		t.Fatalf("OpenCase CASE-PP: %v", err)
	}
	cOpen, err := svc.OpenCaseWithOptions(ctx, OpenCaseOptions{
		ID: "CASE-OPEN", Goal: "Open case", Zone: zone.Open, MaxMinutes: 30, MaxCostUSD: 5,
	})
	if err != nil {
		t.Fatalf("OpenCase CASE-OPEN: %v", err)
	}

	// 1. Open zone case must be denied.
	gOpen := &peerGroup{svc: svc, c: cOpen, owner: archetype.Seat{SeatID: "open-bot", Zone: zone.Open}, step: "case_solve"}
	if _, err := gOpen.tool(ctx, "request_protected_paths", json.RawMessage(`{"reason":"need ci"}`)); !errors.Is(err, zone.ErrZoneWriteDownDenied) {
		t.Fatalf("expected ErrZoneWriteDownDenied for open zone, got %v", err)
	}

	// 2. Secure case blocks until operator approves in inbox, then returns approved=true.
	gSec := &peerGroup{svc: svc, c: cSec, owner: archetype.Seat{SeatID: "agy", Zone: zone.Secure}, step: "case_solve"}
	resCh := make(chan any, 1)
	errCh := make(chan error, 1)
	go func() {
		res, err := gSec.tool(ctx, "request_protected_paths", json.RawMessage(`{"reason":"add i18n gate","paths":[".github/workflows/ci.yml"]}`))
		if err != nil {
			errCh <- err
			return
		}
		resCh <- res
	}()

	var decID string
	deadline := time.Now().Add(3 * time.Second)
	for time.Now().Before(deadline) {
		cur, lErr := svc.LoadCase(ctx, cSec.ID)
		if lErr == nil {
			for id, d := range cur.Decisions {
				if d.Kind == caseflow.KindProtectedPaths && !d.Resolved {
					decID = id
					break
				}
			}
		}
		if decID != "" {
			break
		}
		time.Sleep(25 * time.Millisecond)
	}
	if decID == "" {
		t.Fatal("timed out waiting for protected_paths decision card in inbox")
	}

	if err := svc.ResolveDecision(ctx, cSec.ID, decID, "approve_protected_paths"); err != nil {
		t.Fatalf("ResolveDecision: %v", err)
	}

	select {
	case err := <-errCh:
		t.Fatalf("request_protected_paths returned error: %v", err)
	case raw := <-resCh:
		m := raw.(map[string]any)
		if m["approved"] != true || m["decision_id"] != decID || m["action"] != "approve_protected_paths" {
			t.Fatalf("unexpected request_protected_paths result: %+v", m)
		}
	case <-time.After(3 * time.Second):
		t.Fatal("timed out waiting for request_protected_paths to unblock after approval")
	}

	// 3. Subsequent call returns immediately with already_allowed=true.
	again, err := gSec.tool(ctx, "request_protected_paths", json.RawMessage(`{"reason":"repeat check"}`))
	if err != nil {
		t.Fatalf("repeat request_protected_paths: %v", err)
	}
	againMap := again.(map[string]any)
	if againMap["approved"] != true || againMap["already_allowed"] != true {
		t.Fatalf("expected already_allowed=true on repeat call, got %+v", againMap)
	}
}
