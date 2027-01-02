package app

import (
	"encoding/json"
	"errors"
	"os"
	"slices"
	"strings"
	"testing"

	"github.com/sayaya1090/nerv/internal/core/caseflow"
	"github.com/sayaya1090/nerv/internal/core/delivery"
	"github.com/sayaya1090/nerv/internal/core/ledger"
	"github.com/sayaya1090/nerv/internal/core/workspace"
	"github.com/sayaya1090/nerv/internal/core/zone"
)

func wantProposalError(t *testing.T, err error, code string) *ProposalError {
	t.Helper()
	var p *ProposalError
	if !errors.As(err, &p) || p.Code != code {
		t.Fatalf("want %s got %v", code, err)
	}
	return p
}
func TestProposalDefectEdit(t *testing.T) {
	for _, create := range []bool{false, true} {
		route := "amend"
		if create {
			route = "create"
		}
		t.Run(route, func(t *testing.T) {
			s, g, c := newTestPeerGroup(t, nil)
			ctx := t.Context()
			ws, _ := s.Workspace(c.WorkspaceID)
			ws.Projects = map[string]workspace.Project{"frontend": {ID: "frontend", Name: "Frontend"}}
			s.WithWorkspaces(map[string]workspace.Workspace{ws.ID: ws})
			target := c.ID
			if create {
				target = "new"
			}
			id := sendFinding(t, g, bannerFinding(target, false))["decision_id"].(string)
			src, _ := s.LoadCase(ctx, c.ID)
			draft, err := s.ProposalDraftFor(ctx, src, src.Decisions[id], "", "")
			if err != nil || draft.ProposalMode != "defect_"+route || (draft.CurrentCase == nil) != create {
				t.Fatal(draft, err)
			}
			resolve := func(o *CaseProposalOverride) error {
				return s.ResolveDecisionVerifiedWithOverride(ctx, c.ID, id, acceptDefect, "", "test-manager", o)
			}
			wantProposalError(t, resolve(&CaseProposalOverride{WorkspaceID: "other"}), "proposal_forbidden")
			wantProposalError(t, resolve(&CaseProposalOverride{TargetCaseID: "CASE-OTHER"}), "proposal_target_required")
			wantProposalError(t, resolve(&CaseProposalOverride{TargetBranch: "../bad"}), "proposal_invalid")
			o := &CaseProposalOverride{ExpectedSnapshot: draft.ExpectedSnapshot, Goal: "approved goal", Details: "additional work", Paths: "src/file", Criteria: "layout", Checks: "size guard", AssignedSeat: "owner", TargetBranch: "release/test", ProjectID: "frontend", MaxMinutes: 41, AutoMergeOnVerifySet: true, TargetReleaseIDSet: true}
			if err := resolve(o); err != nil {
				t.Fatal(err)
			}
			if err := resolve(o); err != nil {
				t.Fatal(err)
			}
			o.Criteria = "different"
			wantProposalError(t, resolve(o), "proposal_already_resolved")
			dst, events, err := s.LoadCaseWithEvents(ctx, draft.TargetCaseID)
			if err != nil || dst.Goal != "approved goal" || dst.AssignedSeat != "owner" || dst.Appetite.MaxMinutes != 41 || dst.ProjectID != "frontend" || dst.TargetBranch != "release/test" || dst.TargetReleaseID != "" || dst.AutoMergeOnVerify || strings.Count(dst.Details, id) != 1 || !strings.Contains(dst.Details, "additional work") || !strings.Contains(dst.Details, "src/file") || dst.ProtectedPathsAllowed() {
				t.Fatal(dst, err)
			}
			steps := s.ListCaseSteps(dst.ID, c.Zone, c.Zone)
			if len(steps) != 1 || !strings.Contains(steps[0].Title, "layout") || !strings.Contains(steps[0].Detail, "size guard") {
				t.Fatal(steps)
			}
			_, srcEvents, _ := s.LoadCaseWithEvents(ctx, c.ID)
			for _, stream := range [][]ledger.Event{events, srcEvents} {
				found := false
				for _, event := range stream {
					var a ProposalAudit
					if json.Unmarshal(event.Data, &a) == nil && a.Decision == id {
						if a.Approver != "test-manager" || a.Original.Criteria == a.Final.Criteria || len(a.Diff) == 0 || a.Final.Goal != dst.Goal || a.Final.Checks != "size guard" {
							t.Fatal(a)
						}
						found = true
					}
				}
				if !found {
					t.Fatal("missing receipt")
				}
			}
		})
	}
}
func TestProposalConflict(t *testing.T) {
	s, g, c := newTestPeerGroup(t, nil)
	ctx := t.Context()
	id := sendFinding(t, g, bannerFinding(c.ID, false))["decision_id"].(string)
	o := &CaseProposalOverride{ExpectedSnapshot: defectSnapshot(c), Checks: "confirm"}
	resolve := func() error {
		return s.ResolveDecisionVerifiedWithOverride(ctx, c.ID, id, acceptDefect, "", "manager", o)
	}
	for _, key := range []string{"one", "two"} {
		f := bannerFinding(c.ID, false)
		f.Key = key
		other := sendFinding(t, g, f)["decision_id"].(string)
		if err := s.ResolveDecision(ctx, c.ID, other, acceptDefect); err != nil {
			t.Fatal(err)
		}
		p := wantProposalError(t, resolve(), "proposal_target_changed")
		if !slices.ContainsFunc(p.Diffs, func(d ProposalDiff) bool { return d.Field == "details" && d.Before != d.Current }) {
			t.Fatal(p.Diffs)
		}
		o.ExpectedSnapshot = p.CurrentSnapshot
		o.ConfirmDiff = false
		wantProposalError(t, resolve(), "proposal_target_changed")
		o.ConfirmDiff = true
	}
	if err := resolve(); err != nil {
		t.Fatal(err)
	}
	dst, _ := s.LoadCase(ctx, c.ID)
	if strings.Count(dst.Details, "승인된 수정 범위") != 3 {
		t.Fatal(dst.Details)
	}
}
func TestProposalReleaseScope(t *testing.T) {
	s, g, c := newTestPeerGroup(t, nil)
	ctx := t.Context()
	const rid = "REL-EDIT"
	_, err := s.PlanRelease(ctx, delivery.Release{ReleaseID: rid, Version: "v0.10.74", Title: "proposal", WorkspaceID: c.WorkspaceID, Zone: zone.Secure, State: delivery.ReleasePlanning, TestSchedule: []delivery.TestMilestone{{MilestoneID: "ms", Title: "Smoke"}}, Deployment: delivery.DeploymentPlan{Environment: "staging", Strategy: "rolling", RollbackRef: "v0.10.73"}})
	if err != nil {
		t.Fatal(err)
	}
	if err := s.OpenIssue(ctx, delivery.Issue{IssueID: "ISS-EDIT-DEFAULT", Title: "proposal", Body: "body", Zone: c.Zone, WorkspaceID: c.WorkspaceID, Kind: "feature", Severity: delivery.SeverityMedium, Status: delivery.IssueTriaged}); err != nil {
		t.Fatal(err)
	}
	issue, dec, err := s.ProposeCaseForIssuesInWorkspace(ctx, []string{"ISS-EDIT-DEFAULT"}, c.WorkspaceID)
	if err != nil {
		t.Fatal(err)
	}
	draftIssue, err := s.ProposalDraftFor(ctx, issue, *dec, c.WorkspaceID, "")
	if err != nil || draftIssue.TargetReleaseID != rid || !draftIssue.AutoMergeOnVerify {
		t.Fatal(draftIssue, err)
	}
	if err := s.ResolveDecisionVerifiedWithOverride(ctx, issue.ID, dec.DecisionID, "admit_case", "", "manager", &CaseProposalOverride{TargetReleaseIDSet: true, AutoMergeOnVerifySet: true}); err != nil {
		t.Fatal(err)
	}
	admitted, err := s.LoadCase(ctx, issue.ID)
	if err != nil || admitted.TargetReleaseID != "" || admitted.AutoMergeOnVerify {
		t.Fatal(admitted, err)
	}
	child := *c
	child.ParentCase = c.ID
	ordinary, _, err := s.proposalDefaults(ctx, c, nil)
	if err != nil || ordinary.TargetReleaseID != rid || !ordinary.AutoMergeOnVerify {
		t.Fatal(ordinary, err)
	}
	split, _, err := s.proposalDefaults(ctx, &child, nil)
	if err != nil || split.TargetReleaseID != "" {
		t.Fatal(split, err)
	}
	id := sendFinding(t, g, bannerFinding("new", false))["decision_id"].(string)
	src, _ := s.LoadCase(ctx, c.ID)
	draft, err := s.ProposalDraftFor(ctx, src, src.Decisions[id], "", "")
	if err != nil || draft.TargetReleaseID != "" || draft.AutoMergeOnVerify {
		t.Fatal(draft, err)
	}
	if err = s.ResolveDecision(ctx, c.ID, id, acceptDefect); err != nil {
		t.Fatal(err)
	}
	independent, _ := s.LoadCase(ctx, draft.TargetCaseID)
	if independent.TargetReleaseID != "" {
		t.Fatal("unrelated defect included")
	}
	for i, rel := range []string{rid, ""} {
		f := bannerFinding(c.ID, false)
		f.Key = "scope" + rel
		id = sendFinding(t, g, f)["decision_id"].(string)
		if err = s.ResolveDecisionVerifiedWithOverride(ctx, c.ID, id, acceptDefect, "", "manager", &CaseProposalOverride{TargetReleaseID: rel, TargetReleaseIDSet: true, AutoMergeOnVerifySet: true, TargetBranch: "release/example"}); err != nil {
			t.Fatal(err)
		}
		dst, _ := s.LoadCase(ctx, c.ID)
		rels, _ := s.ListReleases(ctx, c.Zone)
		if dst.TargetReleaseID != rel || dst.AutoMergeOnVerify || slices.Contains(rels[rid].IncludedCases, c.ID) != (i == 0) {
			t.Fatal(dst.TargetReleaseID, rels[rid].IncludedCases)
		}
		if i == 0 {
			split, branch, err := s.proposalDefaults(ctx, &child, nil)
			if err != nil || split.TargetReleaseID != rid || split.AutoMergeOnVerify || branch != "release/example" {
				t.Fatal(split, branch, err)
			}
		}
	}
}
func TestProposalCandidates(t *testing.T) {
	s, _, c := newTestPeerGroup(t, nil)
	ctx := t.Context()
	card := caseflow.DecisionItem{CaseID: c.ID, Defect: &caseflow.DefectRequest{Key: "similar"}}
	_, err := s.defectDestination(ctx, c, card, nil)
	if len(wantProposalError(t, err, "proposal_target_required").Candidates) != 0 {
		t.Fatal("unexpected targets")
	}
	for _, id := range []string{"CASE-701", "CASE-702"} {
		if _, err = s.OpenCaseWithOptions(ctx, OpenCaseOptions{ID: id, Goal: "similar", WorkspaceID: c.WorkspaceID, AssignedSeat: c.AssignedSeat, Zone: c.Zone, MaxMinutes: 20, MaxCostUSD: 1}); err != nil {
			t.Fatal(err)
		}
	}
	_, err = s.defectDestination(ctx, c, card, nil)
	candidates := wantProposalError(t, err, "proposal_target_required").Candidates
	if len(candidates) != 2 {
		t.Fatal(candidates)
	}
	_, err = s.defectDestination(ctx, c, card, &CaseProposalOverride{TargetCaseID: candidates[0].CaseID, ExpectedSnapshot: candidates[0].Snapshot, ConfirmDiff: true})
	if err != nil {
		t.Fatal(err)
	}
}

func TestProposalEditedRetryAfterRestart(t *testing.T) {
	s, g, c := newTestPeerGroup(t, nil)
	ctx := t.Context()
	result := sendFinding(t, g, bannerFinding("new", false))
	id, target := result["decision_id"].(string), result["target"].(string)
	path := s.caseStepsFilePath(c.Zone, target)
	if err := os.MkdirAll(path, 0700); err != nil {
		t.Fatal(err)
	}
	patch := &CaseProposalOverride{Checks: "restart verification", Criteria: "durable scope", Paths: "internal/demo.go", AssignedSeat: "owner"}
	if err := s.ResolveDecisionVerifiedWithOverride(ctx, c.ID, id, acceptDefect, "", "original-manager", patch); err == nil {
		t.Fatal("ignored task failure")
	}
	if err := os.Remove(path); err != nil {
		t.Fatal(err)
	}
	resumed := NewService(s.store, nil)
	wantProposalError(t, resumed.ResolveDecision(ctx, c.ID, id, acceptDefect), "proposal_already_resolved")
	if err := resumed.ResolveDecisionVerifiedWithOverride(ctx, c.ID, id, acceptDefect, "", "second-manager", patch); err != nil {
		t.Fatal(err)
	}
	dst, err := resumed.LoadCase(ctx, target)
	if err != nil || strings.Count(dst.Details, id) != 1 {
		t.Fatal(dst, err)
	}
	steps := resumed.ListCaseSteps(target, c.Zone, c.Zone)
	if len(steps) != 1 || !strings.Contains(steps[0].Detail, patch.Checks) {
		t.Fatal(steps)
	}
	src, evs, err := resumed.LoadCaseWithEvents(ctx, c.ID)
	if err != nil || src.Decisions[id].Defect.Checks != patch.Checks {
		t.Fatal(err)
	}
	var receipt decisionResolvedPayload
	if json.Unmarshal(evs[len(evs)-1].Data, &receipt) != nil || receipt.ProposalAudit == nil || receipt.Approver != "original-manager" {
		t.Fatal("lost original approval")
	}
}
