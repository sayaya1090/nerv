package pact_test

import (
	"errors"
	"testing"

	"github.com/sayaya1090/nerv/internal/core/archetype"
	"github.com/sayaya1090/nerv/internal/core/caseflow"
	"github.com/sayaya1090/nerv/internal/core/pact"
	"github.com/sayaya1090/nerv/internal/core/zone"
)

func sampleSeats() map[string]archetype.Seat {
	return map[string]archetype.Seat{
		"platform-architect": {
			SeatID: "platform-architect", ArchetypeID: archetype.Architect,
			Zone: zone.Secure, AllowedNamespaces: []string{"contracts/**"},
		},
		"billing-api": {
			SeatID: "billing-api", ArchetypeID: archetype.BackendDev,
			Zone: zone.Secure, AllowedNamespaces: []string{"services/billing/**"},
		},
		"b2b-marketer": {
			SeatID: "b2b-marketer", ArchetypeID: archetype.GrowthMarketer,
			Zone: zone.Open, AllowedNamespaces: []string{"marketing/team-plan/**"},
		},
	}
}

func sampleRunners() map[string]bool {
	return map[string]bool{
		"nerv-check-strict-extract": true,
		"nerv-check-json-schema":    true,
		"nerv-check-citations":      true,
		"oasdiff-breaking":          true,
		"go-test":                   true,
	}
}

func validSamplePact() pact.Pact {
	unlockSeat := "b2b-marketer"
	return pact.Pact{
		SchemaVersion: 1,
		PactID:        "pact_20261128_team_plan_launch",
		Revision:      1,
		CaseID:        "CASE-18",
		Zone:          zone.Secure,
		Decisions: []pact.DecisionNode{
			{
				DecisionID:       "dec_20261128_001",
				Kind:             caseflow.KindProvisionSeat,
				RefID:            "sprop_20261128_001",
				RequiredOption:   "approve_seat",
				ZoneVisibility:   zone.Open,
				UnlocksSeat:      &unlockSeat,
				UnlocksArtifacts: []string{},
			},
			{
				DecisionID:       "dec_20261128_002",
				Kind:             caseflow.KindDeclassify,
				RefID:            "decl_20261128_002",
				RequiredOption:   "approve_public",
				ZoneVisibility:   zone.Open,
				UnlocksArtifacts: []string{"specs/team-plan-features@v1.public"},
			},
		},
		Tasks: []pact.Task{
			{
				TaskID:           "t0_extract",
				TaskClass:        pact.TaskResearch,
				Seat:             "platform-architect",
				Zone:             zone.Secure,
				Mode:             pact.ModeConsultExtractOnly,
				Delegate:         "agy",
				DependsOn:        []string{},
				HubInputs:        []string{"market/competitor-pricing@v2"},
				LocalInputs:      []string{},
				NonGoals:         []string{"코드 수정 금지"},
				LocalOutputs:     []string{"scratch/extracted_seat_limits.json"},
				PublishArtifacts: []string{},
				Handoff:          pact.HandoffSpec{AnswerAs: "JSON", SoThat: "한도 추출"},
				Budget:           pact.Budget{MaxMinutes: 5, MaxTokens: 40000},
				VerifyCmds: []pact.VerifyCmd{
					{
						RunnerID: "nerv-check-strict-extract",
						Cwd:      ".",
						Args:     map[string]any{"input": "$slot:local_output[0]"},
					},
				},
			},
			{
				TaskID:           "t1_spec",
				TaskClass:        pact.TaskSpec,
				Seat:             "platform-architect",
				Zone:             zone.Secure,
				Mode:             pact.ModeCellExecute,
				Delegate:         "claude",
				DependsOn:        []string{"task:t0_extract"},
				HubInputs:        []string{"specs/team-plan-features@v1"},
				LocalInputs:      []string{"scratch/extracted_seat_limits.json"},
				NonGoals:         []string{"기존 필드 삭제 금지"},
				LocalOutputs:     []string{},
				PublishArtifacts: []string{"contracts/billing@v1"},
				Handoff:          pact.HandoffSpec{AnswerAs: "OpenAPI", SoThat: "구현 기준"},
				Budget:           pact.Budget{MaxMinutes: 10, MaxTokens: 80000},
				VerifyCmds: []pact.VerifyCmd{
					{RunnerID: "oasdiff-breaking", Cwd: "contracts"},
				},
			},
			{
				TaskID:           "t2_mkt",
				TaskClass:        pact.TaskSpec,
				Seat:             "b2b-marketer",
				Zone:             zone.Open,
				Mode:             pact.ModeCellExecute,
				Delegate:         "agy",
				DependsOn:        []string{"decision:dec_20261128_001", "decision:dec_20261128_002"},
				HubInputs:        []string{"market/competitor-pricing@v2", "specs/team-plan-features@v1.public"},
				LocalInputs:      []string{},
				NonGoals:         []string{"할인율 확정 금지"},
				LocalOutputs:     []string{},
				PublishArtifacts: []string{"marketing/team-plan/copy@v1"},
				Handoff:          pact.HandoffSpec{AnswerAs: "JSON", SoThat: "랜딩 반영"},
				Budget:           pact.Budget{MaxMinutes: 10, MaxTokens: 80000},
				VerifyCmds: []pact.VerifyCmd{
					{
						RunnerID: "nerv-check-json-schema",
						Cwd:      ".",
						Args:     map[string]any{"input": "$slot:publish_artifact[0]"},
					},
					{
						RunnerID: "nerv-check-citations",
						Cwd:      ".",
						Args:     map[string]any{"input": "$slot:publish_artifact[0]"},
					},
				},
			},
		},
	}
}

func TestValidatePactAndSecurityGuards(t *testing.T) {
	t.Parallel()
	tainted := map[string]bool{"market/competitor-pricing@v2": true}

	// 0. strict_extract on t0 clears taint on scratch/extracted_seat_limits.json so t1_spec succeeds!
	order, err := pact.Validate(validSamplePact(), sampleRunners(), sampleSeats(), tainted)
	if err != nil {
		t.Fatalf("expected valid pact with strict_extract clearance, got %v", err)
	}
	if len(order) != 3 || order[0] != "t0_extract" {
		t.Fatalf("unexpected topological order: %v", order)
	}

	// 1. Direct tainted hub_input into cell_execute secure task must be rejected.
	badTaint := validSamplePact()
	badTaint.Tasks[1].HubInputs = []string{"market/competitor-pricing@v2"}
	if _, err := pact.Validate(badTaint, sampleRunners(), sampleSeats(), tainted); !errors.Is(err, pact.ErrTaintedWriteTask) {
		t.Fatalf("expected ErrTaintedWriteTask on direct hub_input, got %v", err)
	}

	// 2. Transitive taint via local_inputs when t0 lacks nerv-check-strict-extract MUST ALSO be rejected!
	badExtract := validSamplePact()
	badExtract.Tasks[0].VerifyCmds = []pact.VerifyCmd{{RunnerID: "nerv-check-json-schema", Cwd: "."}}
	if _, err := pact.Validate(badExtract, sampleRunners(), sampleSeats(), tainted); !errors.Is(err, pact.ErrTaintedWriteTask) {
		t.Fatalf("expected transitive ErrTaintedWriteTask when strict-extract runner is missing, got %v", err)
	}

	// 3. Undeclared decision node in depends_on must be rejected.
	badDec := validSamplePact()
	badDec.Tasks[2].DependsOn = []string{"decision:dec_missing_999"}
	if _, err := pact.Validate(badDec, sampleRunners(), sampleSeats(), tainted); !errors.Is(err, pact.ErrUndeclaredDecision) {
		t.Fatalf("expected ErrUndeclaredDecision, got %v", err)
	}

	// 4. Out-of-bounds $slot reference must be rejected.
	badSlot := validSamplePact()
	badSlot.Tasks[2].VerifyCmds = []pact.VerifyCmd{
		{RunnerID: "nerv-check-citations", Cwd: ".", Args: map[string]any{"input": "$slot:publish_artifact[3]"}},
	}
	if _, err := pact.Validate(badSlot, sampleRunners(), sampleSeats(), tainted); !errors.Is(err, pact.ErrInvalidSlotRef) {
		t.Fatalf("expected ErrInvalidSlotRef, got %v", err)
	}

	// 5. Disallowed runner and unsafe cwd must be rejected.
	badRunner := validSamplePact()
	badRunner.Tasks[0].VerifyCmds = []pact.VerifyCmd{{RunnerID: "sh-c-arbitrary", Cwd: "."}}
	if _, err := pact.Validate(badRunner, sampleRunners(), sampleSeats(), tainted); !errors.Is(err, pact.ErrDisallowedRunner) {
		t.Fatalf("expected ErrDisallowedRunner, got %v", err)
	}
	badCwd := validSamplePact()
	badCwd.Tasks[0].VerifyCmds = []pact.VerifyCmd{{RunnerID: "nerv-check-strict-extract", Cwd: "../outside"}}
	if _, err := pact.Validate(badCwd, sampleRunners(), sampleSeats(), tainted); !errors.Is(err, pact.ErrUnsafeVerifyCwd) {
		t.Fatalf("expected ErrUnsafeVerifyCwd, got %v", err)
	}

	// 6. Publishing to unowned namespace must be rejected.
	badNS := validSamplePact()
	badNS.Tasks[2].PublishArtifacts = []string{"contracts/stolen@v1"}
	if _, err := pact.Validate(badNS, sampleRunners(), sampleSeats(), tainted); !errors.Is(err, pact.ErrArtifactNamespaceDenied) {
		t.Fatalf("expected ErrArtifactNamespaceDenied, got %v", err)
	}

	// 7. Projection for open seat pins pact_sha256, keeps open decision nodes, and strips secure tasks.
	proj, err := pact.ProjectForOpenTask(validSamplePact(), "t2_mkt")
	if err != nil {
		t.Fatalf("unexpected projection error: %v", err)
	}
	if proj.Task.TaskID != "t2_mkt" || proj.ProjectedForZone != zone.Open || len(proj.PactSHA256) != 64 || len(proj.Decisions) != 2 {
		t.Fatalf("unexpected projected task spec: %+v", proj)
	}

	// 8. Multi-hop transitive taint closure (A -> B -> C) propagates unless cleared by valid untainted_via.
	taintSet := zone.ComputeTaintedSet([]zone.TaintNode{
		{Key: "market/raw@v1", ExternalSourced: true},
		{Key: "specs/mid@v1", Inputs: []string{"market/raw@v1"}},
		{Key: "specs/leaf@v1", Inputs: []string{"specs/mid@v1"}},
		{Key: "specs/clean@v1", Inputs: []string{"specs/mid@v1"}, UntaintedVia: "strict_extract:gate_99"},
	})
	if !taintSet["specs/leaf@v1"] {
		t.Fatal("expected 2-hop descendant specs/leaf@v1 to inherit taint")
	}
	if taintSet["specs/clean@v1"] {
		t.Fatal("expected strict_extract receipt to stop multi-hop taint on specs/clean@v1")
	}
}
