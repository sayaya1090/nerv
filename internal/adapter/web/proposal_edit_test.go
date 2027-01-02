package web_test

import (
	"bytes"
	"encoding/json"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/sayaya1090/nerv/internal/adapter/declass"
	"github.com/sayaya1090/nerv/internal/adapter/store/jsonl"
	"github.com/sayaya1090/nerv/internal/adapter/web"
	"github.com/sayaya1090/nerv/internal/app"
	"github.com/sayaya1090/nerv/internal/core/caseflow"
	"github.com/sayaya1090/nerv/internal/core/delivery"
	"github.com/sayaya1090/nerv/internal/core/ledger"
	"github.com/sayaya1090/nerv/internal/core/zone"
)

func TestProposalHTTP(t *testing.T) {
	ctx := t.Context()
	store, err := jsonl.New(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	svc := app.NewService(store, declass.New())
	src, decision, err := svc.ProposeCaseForRoutineError(ctx, app.CompanionRoutine{ID: "rt-edit", Title: "edit", Zone: zone.Secure}, "failed", "detail")
	if err != nil {
		t.Fatal(err)
	}
	srv, err := web.NewServer(svc, store, web.Config{SessionToken: "proposal-local", OpenToken: "proposal-open", StaticRoot: t.TempDir()})
	if err != nil {
		t.Fatal(err)
	}
	call := func(path string, data any, status int) map[string]any {
		t.Helper()
		method := "GET"
		var body []byte
		if data != nil {
			method = "POST"
			body, _ = json.Marshal(data)
		}
		req := httptest.NewRequest(method, "http://127.0.0.1:18180"+path, bytes.NewReader(body))
		req.Header.Set("X-Nerv-Token", srv.Token())
		req.Header.Set("Content-Type", "application/json")
		w := httptest.NewRecorder()
		srv.ServeHTTP(w, req)
		var result map[string]any
		if w.Code != status || json.Unmarshal(w.Body.Bytes(), &result) != nil {
			t.Fatalf("%s: %d %s", path, w.Code, w.Body.String())
		}
		return result
	}
	box := call("/api/inbox?zone=secure", nil, 200)
	draft := box["proposal_drafts"].(map[string]any)[decision.DecisionID].(map[string]any)
	defaults := call("/api/inbox/proposal-defaults?zone=secure&decision_id="+decision.DecisionID, nil, 200)
	if draft["proposal_mode"] != "case_propose" || draft["auto_merge_on_verify"] != false || defaults["auto_merge_on_verify"] != false || defaults["target_release_id"] != draft["target_release_id"] {
		t.Fatal(draft, defaults)
	}
	ov := map[string]any{"expected_snapshot": draft["expected_snapshot"], "goal": "edited", "max_minutes": -1, "auto_merge_on_verify": false, "target_release_id": ""}
	req := map[string]any{"decision_id": decision.DecisionID, "case_id": src.ID, "snapshot_token": box["snapshot_token"], "option": "admit_case", "proposal_override": ov}
	const resolve = "/api/decisions/resolve"
	if got := call(resolve, req, 400); got["code"] != "proposal_invalid" || got["field"] != "max_minutes" {
		t.Fatal(got)
	}
	ov["max_minutes"] = 20
	call(resolve, req, 200)
	call("/api/decisions/resolve", req, 200)
	ov["goal"] = "conflicting edit"
	if got := call(resolve, req, 409); got["code"] != "proposal_already_resolved" {
		t.Fatal(got)
	}
	c, err := svc.LoadCase(ctx, src.ID)
	if err != nil || c.Goal != "edited" || c.Appetite.MaxMinutes != 20 || c.AutoMergeOnVerify {
		t.Fatal(c, err)
	}

	target, err := svc.OpenCase(ctx, "CASE-995", "original", zone.Secure, 10, 1)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := svc.PlanRelease(ctx, delivery.Release{ReleaseID: "REL-EDIT", Version: "v0.10.74", Title: "proposal", Zone: zone.Secure, State: delivery.ReleasePlanning, TestSchedule: []delivery.TestMilestone{{MilestoneID: "ms", Title: "Smoke"}}, Deployment: delivery.DeploymentPlan{Environment: "staging", Strategy: "rolling", RollbackRef: "v0.10.73"}}); err != nil {
		t.Fatal(err)
	}
	const id = "dec_defect_http"
	card := caseflow.DecisionItem{DecisionID: id, CaseID: target.ID, Zone: target.Zone, RefID: target.AssignedSeat, Kind: caseflow.KindAgentClarify, Headline: "edit scope", TriedAndEvidence: []string{"reproduced"}, RiskTier: caseflow.RiskMedium,
		Defect:  &caseflow.DefectRequest{Class: "existing", Target: target.ID, Key: "layout", Criteria: "old", Paths: "a", Checks: "initial", Snapshot: "earlier"},
		Options: []caseflow.DecisionOption{{OptionID: "approve_defect", Label: "approve", ExpectedOutcome: "expand"}, {OptionID: "reject_defect", Label: "reject", ExpectedOutcome: "retain"}}, ApproveOptions: []string{"approve_defect"}, SystemActions: []string{"defer"}}
	if err := caseflow.ValidateDecision(card); err != nil {
		t.Fatal(err)
	}
	raw, _ := json.Marshal(card)
	if _, err := store.AppendCase(ctx, target.ID, ledger.Event{CaseID: target.ID, Zone: target.Zone, Type: ledger.DecisionRequested, Data: raw, Actor: ledger.Actor{Kind: "seat", ID: "test"}}); err != nil {
		t.Fatal(err)
	}
	box = call("/api/inbox?zone=secure", nil, 200)
	draft = box["proposal_drafts"].(map[string]any)[id].(map[string]any)
	if draft["proposal_mode"] != "defect_amend" || draft["current_case"] == nil {
		t.Fatal(draft)
	}
	fill := call("/api/inbox/proposal-defaults?zone=secure&decision_id="+id+"&case_id="+target.ID, nil, 200)
	if draft["target_release_id"] != "" || fill["target_release_id"] != "REL-EDIT" || fill["auto_merge_on_verify"] != true || fill["target_branch"] == "" {
		t.Fatal(draft, fill)
	}
	call("/api/inbox/proposal-defaults?zone=secure&decision_id="+id+"&workspace_id=outside", nil, 403)
	ov = map[string]any{"expected_snapshot": draft["expected_snapshot"], "criteria": "new criteria", "workspace_id": "outside"}
	req = map[string]any{"decision_id": id, "case_id": target.ID, "snapshot_token": box["snapshot_token"], "option": "approve_defect", "proposal_override": ov}
	if got := call(resolve, req, 403); got["code"] != "proposal_forbidden" {
		t.Fatal(got)
	}
	delete(ov, "workspace_id")
	got := call(resolve, req, 409)
	if got["code"] != "proposal_target_changed" || got["diffs"] == nil || got["current_case"] == nil {
		t.Fatal(got)
	}
	ov["confirm_diff"] = true
	ov["expected_snapshot"] = got["current_snapshot"]
	call(resolve, req, 200)
	call(resolve, req, 200)
	changed, err := svc.LoadCase(ctx, target.ID)
	if err != nil || changed.TargetReleaseID != "" || changed.AutoMergeOnVerify || strings.Count(changed.Details, "new criteria") != 1 {
		t.Fatal(changed, err)
	}
}
