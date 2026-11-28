package app_test

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
	"testing"

	"github.com/sayaya1090/nerv/internal/adapter/declass"
	"github.com/sayaya1090/nerv/internal/adapter/store/jsonl"
	"github.com/sayaya1090/nerv/internal/app"
	"github.com/sayaya1090/nerv/internal/core/archetype"
	"github.com/sayaya1090/nerv/internal/core/caseflow"
	"github.com/sayaya1090/nerv/internal/core/delivery"
	"github.com/sayaya1090/nerv/internal/core/ledger"
	"github.com/sayaya1090/nerv/internal/core/pact"
	"github.com/sayaya1090/nerv/internal/core/zone"
)

func TestStrictRatifyAllowlistReleaseSingleUseAndFailoverErrorAtomicity(t *testing.T) {
	ctx := context.Background()
	st, err := jsonl.New(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	svc := app.NewService(st, declass.New())

	secEP := zone.EndpointProfile{Name: "vpc", Zone: zone.Secure, ApprovedForSecure: true}
	openEP := zone.EndpointProfile{Name: "pub", Zone: zone.Open, ApprovedForSecure: false}
	if err := svc.ProvisionSeat(ctx, archetype.Seat{
		SeatID: "mkt-seat", ArchetypeID: archetype.GrowthMarketer, Zone: zone.Open,
		EndpointProfile: "pub", Delegate: "agy", AllowedNamespaces: []string{"marketing/**"},
	}, openEP); err != nil {
		t.Fatal(err)
	}
	if err := svc.ProvisionSeat(ctx, archetype.Seat{
		SeatID: "orders-api", ArchetypeID: archetype.BackendDev, Zone: zone.Secure,
		EndpointProfile: "vpc", Delegate: "codex", AllowedNamespaces: []string{"services/orders/**"},
	}, secEP); err != nil {
		t.Fatal(err)
	}

	if _, err := svc.OpenCase(ctx, "CASE-70", "거버넌스 회귀 검증", zone.Secure, 30, 3.0); err != nil {
		t.Fatal(err)
	}

	// 1. pact_ratify allow-list: resolving with "request_changes" (non-reject, non-abort) MUST NOT allow ratification!
	customRatify := caseflow.DecisionItem{
		DecisionID:       "dec_rat_70",
		CaseID:           "CASE-70",
		Kind:             caseflow.KindPactRatify,
		BlockingCase:     true,
		Headline:         "헌장 비준 심사",
		BlockingImpact:   "대기",
		TriedAndEvidence: []string{"rev 1"},
		Options: []caseflow.DecisionOption{
			{OptionID: "approve_pact", Label: "승인", ExpectedOutcome: "집행", Risk: "낮음"},
			{OptionID: "request_changes", Label: "범위 축소 재작성 지시", ExpectedOutcome: "수정", Risk: "지연"},
		},
		ApproveOptions: []string{"approve_pact"},
		SystemActions:  []string{"defer", "abort_case"},
		Recommendation: "approve_pact",
	}
	b, _ := json.Marshal(customRatify)
	if _, err := st.AppendCase(ctx, "CASE-70", ledger.Event{
		Type: ledger.DecisionRequested, CaseID: "CASE-70", Zone: zone.Secure,
		Actor: ledger.Actor{Kind: "coordinator", ID: "nerv"}, Data: b,
	}); err != nil {
		t.Fatal(err)
	}
	if err := svc.ResolveDecision(ctx, "CASE-70", "dec_rat_70", "request_changes"); err != nil {
		t.Fatal(err)
	}
	loop2Pact := pact.Pact{
		SchemaVersion:   1,
		PactID:          "pact_70",
		Revision:        1,
		CaseID:          "CASE-70",
		Zone:            zone.Secure,
		OutcomeForecast: pact.OutcomeForecast{BlastRadius: []string{"marketing"}, Compatibility: "internal", Rollback: "instant_git_revert"},
		Tasks: []pact.Task{{
			TaskID: "t1", TaskClass: pact.TaskSpec, Seat: "mkt-seat", Zone: zone.Open, Mode: pact.ModeCellExecute, Delegate: "agy",
			DependsOn: []string{}, HubInputs: []string{}, LocalInputs: []string{}, NonGoals: []string{"없음"},
			LocalOutputs: []string{}, PublishArtifacts: []string{"marketing/plan@v1"},
			Handoff:    pact.HandoffSpec{AnswerAs: "JSON", SoThat: "검증"},
			Budget:     pact.Budget{MaxMinutes: 5, MaxTokens: 5000},
			VerifyCmds: []pact.VerifyCmd{{RunnerID: "nerv-check-json-schema", Cwd: ".", Args: map[string]any{"input": "$slot:publish_artifact[0]"}}},
		}},
	}
	if _, err := svc.RatifyPactWithDecision(ctx, loop2Pact, "manager", "dec_rat_70"); !errors.Is(err, app.ErrRatifyDecisionRequired) {
		t.Fatalf("expected request_changes option to be rejected by strict ApproveOptions allow-list, got %v", err)
	}

	// 2. Release single-use consumption & state machine guards:
	//    - Cannot rollback before deploy!
	//    - After REL-70 deploys using dec_dep_70, neither REL-71 nor a rolled-back REL-70 can reuse dec_dep_70!
	if err := svc.RequestDeployApproval(ctx, "CASE-70", "dec_dep_70", "REL-70"); err != nil {
		t.Fatal(err)
	}
	if err := svc.ResolveDecision(ctx, "CASE-70", "dec_dep_70", "approve_deploy"); err != nil {
		t.Fatal(err)
	}

	rel70 := delivery.Release{
		ReleaseID:   "REL-70",
		Version:     "v2.0.0",
		Title:       "출시 70",
		Zone:        zone.Secure,
		FreezeDate:  "2026-12-01",
		ReleaseDate: "2026-12-02",
		TestSchedule: []delivery.TestMilestone{
			{MilestoneID: "unit", Title: "단위 테스트", OwnerSeat: "orders-api", PlannedDate: "2026-12-01", Status: delivery.MilestonePassed},
		},
		Deployment: delivery.DeploymentPlan{
			Environment:      delivery.EnvProduction,
			Strategy:         delivery.StrategyCanary,
			RollbackRef:      "v1.9.0",
			DeployCaseID:     "CASE-70",
			DeployDecisionID: "dec_dep_70",
		},
	}
	firstURI, err := svc.PlanRelease(ctx, rel70)
	if err != nil || !strings.HasSuffix(firstURI, "@v1") {
		t.Fatalf("expected PlanRelease to return @v1, got %q err=%v", firstURI, err)
	}
	if _, err := svc.RollbackRelease(ctx, "REL-70", "premature"); !errors.Is(err, app.ErrInvalidReleaseState) {
		t.Fatalf("expected RollbackRelease before deploy to fail with ErrInvalidReleaseState, got %v", err)
	}

	if _, err := svc.DeployRelease(ctx, "REL-70", "deadbeef"); err != nil {
		t.Fatalf("DeployRelease REL-70 failed: %v", err)
	}
	// Re-deploying already released REL-70 must fail!
	if _, err := svc.DeployRelease(ctx, "REL-70", "deadbeef"); !errors.Is(err, app.ErrReleaseFinalized) {
		t.Fatalf("expected re-deploying released REL-70 to fail with ErrReleaseFinalized, got %v", err)
	}
	// Another release REL-71 trying to hijack dec_dep_70 MUST be blocked!
	rel71 := rel70
	rel71.ReleaseID = "REL-71"
	rel71.Version = "v2.0.1"
	if _, err := svc.PlanRelease(ctx, rel71); err != nil {
		t.Fatal(err)
	}
	if _, err := svc.DeployRelease(ctx, "REL-71", "beadfeed"); !errors.Is(err, delivery.ErrReleaseNotReady) {
		t.Fatalf("expected REL-71 hijacking REL-70's deploy_decision_id to be blocked, got %v", err)
	}
	// Rollback REL-70 succeeds once, then re-deploying rolled-back REL-70 fails!
	if _, err := svc.RollbackRelease(ctx, "REL-70", "canary error spike"); err != nil {
		t.Fatalf("RollbackRelease REL-70: %v", err)
	}
	if _, err := svc.DeployRelease(ctx, "REL-70", "deadbeef"); !errors.Is(err, app.ErrReleaseFinalized) {
		t.Fatalf("expected rolled_back REL-70 re-deploy to fail with ErrReleaseFinalized, got %v", err)
	}

	// 3. Failover atomicity: switch_endpoint to an unconfigured profile MUST fail and keep decision pending in Inbox!
	failoverDec := caseflow.DecisionItem{
		DecisionID:       "dec_fail_70",
		RefID:            "orders-api",
		CaseID:           "CASE-70",
		Kind:             caseflow.KindDelegateFailover,
		BlockingCase:     true,
		Headline:         "엔드포인트 전환",
		BlockingImpact:   "대기",
		TriedAndEvidence: []string{"503"},
		Options: []caseflow.DecisionOption{
			{OptionID: "switch_endpoint:missing-gw", Label: "미등록 엔드포인트", ExpectedOutcome: "전환", Risk: "낮음"},
		},
		SystemActions:  []string{"defer", "abort_case"},
		Recommendation: "switch_endpoint:missing-gw",
	}
	fbBytes, _ := json.Marshal(failoverDec)
	_, _ = st.AppendCase(ctx, "CASE-70", ledger.Event{
		Type: ledger.DecisionRequested, CaseID: "CASE-70", Zone: zone.Secure,
		Actor: ledger.Actor{Kind: "coordinator", ID: "nerv"}, Data: fbBytes,
	})
	if err := svc.ResolveDecision(ctx, "CASE-70", "dec_fail_70", "switch_endpoint:missing-gw"); err == nil {
		t.Fatal("expected ResolveDecision with unconfigured endpoint to return error")
	}
	_, inbox, _ := svc.OrderedInbox(ctx)
	if len(inbox) != 1 || inbox[0].DecisionID != "dec_fail_70" {
		t.Fatalf("expected failed switch_endpoint decision to remain unresolved in Inbox, got %+v", inbox)
	}
}
