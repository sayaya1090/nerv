package caseflow_test

import (
	"errors"
	"testing"

	"github.com/sayaya1090/nerv/internal/core/archetype"
	"github.com/sayaya1090/nerv/internal/core/caseflow"
	"github.com/sayaya1090/nerv/internal/core/dossier"
	"github.com/sayaya1090/nerv/internal/core/zone"
)

func TestCaseHistoryResumeAndNonBlockingDecision(t *testing.T) {
	t.Parallel()
	c, err := caseflow.New("CASE-18", "팀 요금제 출시", zone.Secure, 40, 5.0)
	if err != nil {
		t.Fatal(err)
	}
	if err := c.Admit(); err != nil {
		t.Fatal(err)
	}

	// Spending 50% without evidence moves Investigating -> AtRisk.
	if st := c.RecordSpend(20, 1.0); st != caseflow.AtRisk {
		t.Fatalf("expected AtRisk at 50%% spend without evidence, got %s", st)
	}
	c.RecordEvidence()
	if c.State != caseflow.Investigating {
		t.Fatalf("expected Investigating after evidence secured, got %s", c.State)
	}

	// Enter Coordinating substate.
	if err := c.StartCoordinating(); err != nil {
		t.Fatal(err)
	}

	// Non-blocking decision (e.g. pre-requesting marketer seat) MUST NOT stop Coordinating.
	nonBlocking := caseflow.DecisionItem{
		DecisionID:       "dec_20261128_001",
		RefID:            "sprop_20261128_001",
		CaseID:           "CASE-18",
		Kind:             caseflow.KindProvisionSeat,
		BlockingCase:     false,
		Headline:         "b2b-marketer 배치 요청",
		TriedAndEvidence: []string{"현재 등록된 마케터 Seat 없음"},
		Options:          []caseflow.DecisionOption{{OptionID: "approve", Label: "승인"}},
	}
	if err := c.RequestDecision(nonBlocking); err != nil {
		t.Fatal(err)
	}
	if c.State != caseflow.Coordinating {
		t.Fatalf("non-blocking decision must keep state Coordinating, got %s", c.State)
	}

	// Exhausting Appetite triggers circuit breaker -> BlockedOnDecision and remembers Coordinating.
	if st := c.RecordSpend(20, 1.0); st != caseflow.BlockedOnDecision {
		t.Fatalf("expected BlockedOnDecision on appetite exhaustion, got %s", st)
	}
	budgetDec := caseflow.DecisionItem{
		DecisionID:       "dec_20261128_099",
		CaseID:           "CASE-18",
		Kind:             caseflow.KindBudgetTripped,
		BlockingCase:     true,
		Headline:         "오르막 시간 예산 소진 연장 요청",
		TriedAndEvidence: []string{"결제 API 스펙 조율 완료 직전"},
		Options:          []caseflow.DecisionOption{{OptionID: "extend_20m", Label: "20분 연장"}},
	}
	if err := c.RequestDecision(budgetDec); err != nil {
		t.Fatal(err)
	}

	// Resolving restores shallow history -> Coordinating (not reset to Investigating!).
	if err := c.ResolveDecision("dec_20261128_099", "extend_20m", 20, 0); err != nil {
		t.Fatal(err)
	}
	if c.State != caseflow.Coordinating {
		t.Fatalf("expected shallow history return to Coordinating, got %s", c.State)
	}
}

func TestZoneAndDossierInvariants(t *testing.T) {
	t.Parallel()
	pubProfile := zone.EndpointProfile{Name: "public-api", Zone: zone.Open, ApprovedForSecure: false}
	secSeat := archetype.Seat{
		SeatID: "orders-api", ArchetypeID: archetype.BackendDev,
		Zone: zone.Secure, AllowedNamespaces: []string{"services/orders/**"},
	}
	if err := archetype.ValidateSeat(secSeat, pubProfile); !errors.Is(err, zone.ErrUnapprovedSecureProfile) {
		t.Fatalf("expected ErrUnapprovedSecureProfile, got %v", err)
	}

	// Secure seat with web-research preset must be rejected even on an approved secure endpoint.
	secProfile := zone.EndpointProfile{Name: "local-ollama", Zone: zone.Secure, ApprovedForSecure: true}
	badPresetSeat := secSeat
	badPresetSeat.ToolPresets = []archetype.ToolPreset{archetype.PresetWebResearch}
	if err := archetype.ValidateSeat(badPresetSeat, secProfile); !errors.Is(err, archetype.ErrDisallowedToolPreset) {
		t.Fatalf("expected ErrDisallowedToolPreset for web-research in secure zone, got %v", err)
	}

	// Taint clearance check: strict_extract and human_approval clear taint; empty string keeps taint.
	if zone.IsTainted(false, true, "strict_extract:gate_01") {
		t.Fatal("expected strict_extract receipt to clear taint")
	}
	if zone.IsTainted(true, false, "human_approval:dec_20261128_010") {
		t.Fatal("expected human_approval receipt to clear taint")
	}
	if !zone.IsTainted(false, true, "") {
		t.Fatal("expected tainted input without receipt to remain tainted")
	}

	// Open dossier must block secure-sourced correction text unless declassified.
	d := dossier.New("b2b-marketer", archetype.GrowthMarketer, zone.Open)
	err := d.AddCorrection(dossier.Correction{
		ID: "c1", Pinned: true, SourceZone: zone.Secure, Rule: "내부 원가 테이블 참조 금지",
	}, false)
	if !errors.Is(err, dossier.ErrZoneContamination) {
		t.Fatalf("expected ErrZoneContamination on secure->open note, got %v", err)
	}

	// Dream promotion with only 1 case must fail anti-overfitting check.
	err = d.ConsolidateDream([]dossier.Principle{{
		ID: "p1", SourceZone: zone.Open, Claim: "짧게 작성", AppliesWhen: "항상", EvidenceCases: []string{"CASE-1"},
	}}, nil)
	if !errors.Is(err, dossier.ErrInsufficientBacking) {
		t.Fatalf("expected ErrInsufficientBacking for single-case principle, got %v", err)
	}

	// Dream promotion with >= 2 distinct cases succeeds and increments DreamRevision.
	err = d.ConsolidateDream([]dossier.Principle{{
		ID: "p2", SourceZone: zone.Open, Claim: "헤드라인 28자 이내", AppliesWhen: "랜딩 카피", EvidenceCases: []string{"CASE-1", "CASE-2"},
	}}, nil)
	if err != nil || d.DreamRevision != 1 || len(d.SemanticPrinciples) != 1 {
		t.Fatalf("expected dream consolidation success, err=%v rev=%d", err, d.DreamRevision)
	}
}
