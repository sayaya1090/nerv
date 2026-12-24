package app_test

import (
	"context"
	"errors"
	"strings"
	"testing"

	"github.com/sayaya1090/nerv/internal/adapter/declass"
	"github.com/sayaya1090/nerv/internal/adapter/store/jsonl"
	"github.com/sayaya1090/nerv/internal/app"
	"github.com/sayaya1090/nerv/internal/core/archetype"
	"github.com/sayaya1090/nerv/internal/core/caseflow"
	"github.com/sayaya1090/nerv/internal/core/zone"
)

func TestCompanionRoutineErrorAutoProposesCaseAndDeduplicates(t *testing.T) {
	ctx := context.Background()
	st, err := jsonl.New(t.TempDir())
	if err != nil {
		t.Fatalf("jsonl.New: %v", err)
	}
	svc := app.NewService(st, declass.New())
	if err := svc.ProvisionSeat(ctx, archetype.Seat{
		SeatID:            "orders-api",
		ArchetypeID:       archetype.BackendDev,
		Delegate:          "codex",
		Zone:              zone.Secure,
		EndpointProfile:   "local",
		AllowedNamespaces: []string{"services/orders/**"},
	}, zone.EndpointProfile{Name: "local", Zone: zone.Secure, ApprovedForSecure: true}); err != nil {
		t.Fatalf("ProvisionSeat: %v", err)
	}

	svc.Scheduler().SetRoutineExecutor(func(ctx context.Context, req app.RoutineExecutionRequest) (app.RoutineExecutionResult, error) {
		return app.RoutineExecutionResult{Summary: "p99 latency spike 1400ms on /orders"}, errors.New("p99 latency threshold exceeded")
	})

	// 1. Default propose_case_on_error (true): failed routine creates 1 pending case_propose in inbox
	rt1, err := svc.UpsertCompanionRoutine(ctx, app.CompanionRoutine{
		ID:       "rt-orders-p99",
		SeatID:   "orders-api",
		Zone:     zone.Secure,
		Title:    "일일 주문 p99 점검",
		Enabled:  true,
		Schedule: "24h",
		Prompt:   "주문 조회 p99 지연을 점검합니다.",
	})
	if err != nil {
		t.Fatalf("UpsertCompanionRoutine: %v", err)
	}
	if !rt1.ShouldProposeCaseOnError() {
		t.Fatalf("expected default ProposeCaseOnError to be true")
	}

	if _, runErr := svc.TriggerRoutineNow(ctx, rt1.ID); runErr == nil {
		t.Fatalf("expected routine execution to fail")
	}

	countPendingForRoutine := func(routineID string) (int, *caseflow.Case, *caseflow.DecisionItem) {
		ids, lErr := st.ListCases(ctx)
		if lErr != nil {
			t.Fatalf("ListCases: %v", lErr)
		}
		var count int
		var lastCase *caseflow.Case
		var lastDec *caseflow.DecisionItem
		for _, cid := range ids {
			c, cErr := svc.LoadCase(ctx, cid)
			if cErr != nil || c == nil || c.IsDismissedProposal() {
				continue
			}
			for _, d := range c.Decisions {
				if !d.Resolved && d.Kind == caseflow.KindCasePropose && d.CaseProposal != nil && d.CaseProposal.SourceRoutineID == routineID {
					count++
					lastCase = c
					dc := d
					lastDec = &dc
				}
			}
		}
		return count, lastCase, lastDec
	}

	cnt, propCase, propDec := countPendingForRoutine(rt1.ID)
	if cnt != 1 || propCase == nil || propDec == nil {
		t.Fatalf("expected 1 pending case_propose for %s, got %d", rt1.ID, cnt)
	}
	if propCase.SourceRoutineID != rt1.ID || propCase.SourceRoutineTitle != rt1.Title {
		t.Fatalf("unexpected source routine metadata: id=%q title=%q", propCase.SourceRoutineID, propCase.SourceRoutineTitle)
	}
	if propCase.AssignedSeat != "orders-api" {
		t.Fatalf("unexpected case routing: seat=%q", propCase.AssignedSeat)
	}
	if !strings.Contains(propCase.Details, "p99 latency threshold exceeded") {
		t.Fatalf("expected error message in proposed case details, got: %s", propCase.Details)
	}

	// 2. Second consecutive failure deduplicates (still 1 pending case_propose)
	if _, runErr := svc.TriggerRoutineNow(ctx, rt1.ID); runErr == nil {
		t.Fatalf("expected second routine execution to fail")
	}
	cnt2, _, _ := countPendingForRoutine(rt1.ID)
	if cnt2 != 1 {
		t.Fatalf("expected deduplicated 1 pending case_propose after 2nd failure, got %d", cnt2)
	}

	// 3. Routine with propose_case_on_error: false does NOT create any proposal
	disabled := false
	rt2, err := svc.UpsertCompanionRoutine(ctx, app.CompanionRoutine{
		ID:                 "rt-no-propose",
		SeatID:             "orders-api",
		Zone:               zone.Secure,
		Title:              "자동 제안 비활성 루틴",
		Enabled:            true,
		Schedule:           "24h",
		Prompt:             "실패해도 제안을 생성하지 않습니다.",
		ProposeCaseOnError: &disabled,
	})
	if err != nil {
		t.Fatalf("UpsertCompanionRoutine(rt2): %v", err)
	}
	if _, runErr := svc.TriggerRoutineNow(ctx, rt2.ID); runErr == nil {
		t.Fatalf("expected rt2 execution to fail")
	}
	cntDisabled, _, _ := countPendingForRoutine(rt2.ID)
	if cntDisabled != 0 {
		t.Fatalf("expected 0 proposals when propose_case_on_error=false, got %d", cntDisabled)
	}

	// 4. Approving the routine-sourced proposal (admit_case) succeeds and preserves source routine metadata
	if err := svc.ResolveDecisionVerified(ctx, propCase.ID, propDec.DecisionID, "admit_case", "", "web:mgr"); err != nil {
		t.Fatalf("ResolveDecisionVerified(admit_case): %v", err)
	}
	admitted, err := svc.LoadCase(ctx, propCase.ID)
	if err != nil {
		t.Fatalf("LoadCase(%s): %v", propCase.ID, err)
	}
	if !admitted.Decisions[propDec.DecisionID].Resolved || admitted.Decisions[propDec.DecisionID].SelectedOption != "admit_case" {
		t.Fatalf("expected proposal decision to be resolved as admit_case, got %+v", admitted.Decisions[propDec.DecisionID])
	}
	if admitted.SourceRoutineID != rt1.ID {
		t.Fatalf("expected admitted case to preserve SourceRoutineID=%q, got %q", rt1.ID, admitted.SourceRoutineID)
	}
}
