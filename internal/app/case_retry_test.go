package app

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/sayaya1090/nerv/internal/core/archetype"
	"github.com/sayaya1090/nerv/internal/core/caseflow"
	"github.com/sayaya1090/nerv/internal/core/delivery"
	"github.com/sayaya1090/nerv/internal/core/ledger"
	"github.com/sayaya1090/nerv/internal/core/zone"
	"github.com/sayaya1090/nerv/internal/port"
)

func retryReleaseEvent(t *testing.T, s *Service, r delivery.Release) {
	t.Helper()
	data, err := json.Marshal(r)
	if err != nil {
		t.Fatal(err)
	}
	if _, err = s.store.AppendGlobal(t.Context(), r.Zone, ledger.Event{Type: ledger.ReleaseTestUpdated, Zone: r.Zone, Actor: ledger.Actor{Kind: "manager", ID: "local"}, Data: data}); err != nil {
		t.Fatal(err)
	}
}

func blockedSubmission(t *testing.T) (*Service, delivery.Release, *caseflow.Case) {
	t.Helper()
	ctx := t.Context()
	s, r := newStagedRelease(t)
	ep := zone.EndpointProfile{Name: "local", Zone: zone.Secure, ApprovedForSecure: true}
	seat := archetype.Seat{SeatID: "qa", Zone: zone.Secure, Delegate: "spy", ArchetypeID: archetype.BackendDev, EndpointProfile: "local", AllowedNamespaces: []string{"services/**"}}
	if err := s.ProvisionSeat(ctx, seat, ep); err != nil {
		t.Fatal(err)
	}
	r.State = delivery.ReleaseTesting
	m := &r.TestSchedule[1]
	m.Mode, m.Status, m.VerificationCaseID = delivery.MilestoneModeAgentAuto, delivery.MilestoneRunning, "CASE-337"
	target := &caseflow.VerificationTarget{ReleaseID: r.ReleaseID, StageID: m.StageID, MilestoneID: m.MilestoneID, CandidateSHA: r.Deployment.CandidateSHA}
	c, err := s.OpenCaseWithOptions(ctx, OpenCaseOptions{ID: m.VerificationCaseID, Goal: "verify", Zone: r.Zone, AssignedSeat: "qa", MaxMinutes: 30, MaxCostUSD: 3, VerificationTarget: target})
	if err != nil {
		t.Fatal(err)
	}
	retryReleaseEvent(t, s, r)
	args, _ := json.Marshal(map[string]any{"release_id": r.ReleaseID, "milestone_id": m.MilestoneID, "status": "passed", "report": "independent verification", "checklist": []map[string]any{{"id": "c2", "checked": true}}, "evidence_name": "CI", "evidence_value": "run-123"})
	g := peerGroup{svc: s, c: c, owner: seat}
	if _, err := g.tool(ctx, "nerv_release_update_milestone", args); !errors.Is(err, ErrInvalidReleaseState) {
		t.Fatalf("expected staging block: %v", err)
	}
	_, events, err := s.LoadCaseWithEvents(ctx, c.ID)
	if err != nil || pendingVerification(events) == nil {
		t.Fatalf("submission lost: %v", err)
	}
	return s, r, c
}

func TestVerificationHoldAndSaveAfterRestart(t *testing.T) {
	ctx := t.Context()
	s, r, c := blockedSubmission(t)
	d := caseflow.DecisionItem{DecisionID: "dec_hold", CaseID: c.ID, Kind: caseflow.KindAgentClarify, BlockingCase: true, Headline: "retry?", TriedAndEvidence: []string{"staging"}, Options: []caseflow.DecisionOption{{OptionID: "answer_3", Label: "상태 불일치 조사 이슈 등록 후 보류"}}}
	raw, _ := json.Marshal(d)
	if _, err := s.store.AppendCase(ctx, c.ID, ledger.Event{Type: ledger.DecisionRequested, CaseID: c.ID, Zone: c.Zone, Actor: ledger.Actor{Kind: "seat", ID: "qa"}, Data: raw}); err != nil {
		t.Fatal(err)
	}
	if err := s.ResolveDecision(ctx, c.ID, d.DecisionID, "answer_3"); err != nil {
		t.Fatal(err)
	}
	s = NewService(s.store, nil)
	spy := &spyConsultDelegate{}
	s.WithExecutionEngine(&spyCellProvider{dir: t.TempDir()}, nil, map[string]port.DelegateAdapter{"spy": spy})
	req := AutonomousSolveRequest{CaseID: c.ID, SeatID: "qa"}
	for range 2 {
		if _, err := s.SolveCaseAutonomously(ctx, req); !errors.Is(err, errOperatorHold) {
			t.Fatalf("hold lost: %v", err)
		}
	}
	req.OperatorResume = true
	if _, err := s.SolveCaseAutonomously(ctx, req); !errors.Is(err, ErrInvalidReleaseState) {
		t.Fatalf("expected prerequisite recheck: %v", err)
	}
	r.StageStates = map[string]delivery.ReleaseState{"st-stg": delivery.ReleaseReleased}
	r.StageDeployedSHA = map[string]string{"st-stg": r.Deployment.CandidateSHA}
	retryReleaseEvent(t, s, r)
	for range 2 {
		if err := s.RecoverReleaseTests(ctx); err != nil {
			t.Fatal(err)
		}
		if _, _, err := s.RunReleaseAgentVerificationMilestone(ctx, r.ReleaseID, "prod-smoke", false); err != nil {
			t.Fatal(err)
		}
	}
	rels, err := s.ListReleases(ctx, r.Zone)
	if err != nil {
		t.Fatal(err)
	}
	m := rels[r.ReleaseID].TestSchedule[1]
	fresh, err := s.LoadCase(ctx, c.ID)
	if err != nil || fresh.State != caseflow.Verified || len(fresh.Decisions) != 1 || spy.consultCalled != 0 || m.Status != delivery.MilestonePassed || !m.Checklist[0].Checked || len(m.Evidence) != 1 || len(m.Comments) != 1 {
		t.Fatalf("case=%+v milestone=%+v calls=%d err=%v", fresh, m, spy.consultCalled, err)
	}
}

func TestVerificationRequiresFreshScope(t *testing.T) {
	for _, field := range []string{"candidate", "scope", "checklist", "evidence"} {
		t.Run(field, func(t *testing.T) {
			s, r, c := blockedSubmission(t)
			m := &r.TestSchedule[1]
			switch field {
			case "candidate":
				r.Deployment.CandidateSHA = strings.Repeat("b", 40)
			case "scope":
				r.IncludedCases = []string{"CASE-OTHER"}
			case "checklist":
				m.Checklist[0].Label = "new check"
			case "evidence":
				m.Evidence = []delivery.TestEvidence{{Name: "CI", Value: "run-456"}}
			}
			r.StageStates = map[string]delivery.ReleaseState{"st-stg": delivery.ReleaseReleased}
			r.StageDeployedSHA = map[string]string{"st-stg": r.Deployment.CandidateSHA}
			retryReleaseEvent(t, s, r)
			got, id, err := s.RunReleaseAgentVerificationMilestone(t.Context(), r.ReleaseID, m.MilestoneID, false)
			if err != nil || id == "" || id == c.ID || got.TestSchedule[1].Status != delivery.MilestoneRunning {
				t.Fatalf("expected revalidation: id=%s err=%v", id, err)
			}
		})
	}
}

func TestTransientRetryBound(t *testing.T) {
	start := time.Now()
	if waitTransientRetry(t.Context(), ErrInvalidReleaseState, 0) || waitTransientRetry(t.Context(), context.Canceled, 0) || waitTransientRetry(t.Context(), ErrDelegateUnavailable, 0) {
		t.Fatal("permanent error retried")
	}
	if !waitTransientRetry(t.Context(), port.ErrSeatWorkspaceBusy, 0) || time.Since(start) < 500*time.Millisecond || waitTransientRetry(t.Context(), port.ErrSeatWorkspaceBusy, 1) {
		t.Fatal("retry delay/cap violated")
	}
}
