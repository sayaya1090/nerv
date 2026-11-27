package pact_test

import (
	"errors"
	"testing"

	"github.com/sayaya1090/nerv/internal/core/archetype"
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
		"oasdiff-breaking":          true,
		"go-test":                   true,
	}
}

func validSamplePact() pact.Pact {
	return pact.Pact{
		SchemaVersion: 1,
		PactID:        "pact_1",
		Revision:      1,
		CaseID:        "CASE-18",
		Zone:          zone.Secure,
		Tasks: []pact.Task{
			{
				TaskID:    "t0_extract",
				TaskClass: pact.TaskResearch,
				Seat:      "platform-architect",
				Zone:      zone.Secure,
				Mode:      pact.ModeConsultExtractOnly,
				Delegate:  "agy",
				HubInputs: []string{"market/competitor-pricing@v2"},
				NonGoals:  []string{"코드 수정 금지"},
				Handoff:   pact.HandoffSpec{AnswerAs: "JSON", SoThat: "한도 추출"},
				Budget:    pact.Budget{MaxMinutes: 5, MaxTokens: 40000},
				VerifyCmds: []pact.VerifyCmd{
					{RunnerID: "nerv-check-strict-extract", Cwd: "."},
				},
			},
			{
				TaskID:           "t1_spec",
				TaskClass:        pact.TaskSpec,
				Seat:             "platform-architect",
				Zone:             zone.Secure,
				Delegate:         "claude",
				DependsOn:        []string{"task:t0_extract"},
				NonGoals:         []string{"기존 필드 삭제 금지"},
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
				Delegate:         "agy",
				DependsOn:        []string{"decision:dec_declass_12"},
				NonGoals:         []string{"할인율 확정 금지"},
				PublishArtifacts: []string{"marketing/team-plan/copy@v1"},
				Handoff:          pact.HandoffSpec{AnswerAs: "JSON", SoThat: "랜딩 반영"},
				Budget:           pact.Budget{MaxMinutes: 10, MaxTokens: 80000},
				VerifyCmds: []pact.VerifyCmd{
					{RunnerID: "nerv-check-json-schema", Cwd: "."},
				},
			},
		},
	}
}

func TestValidatePactAndSecurityGuards(t *testing.T) {
	tainted := map[string]bool{"market/competitor-pricing@v2": true}

	order, err := pact.Validate(validSamplePact(), sampleRunners(), sampleSeats(), tainted)
	if err != nil {
		t.Fatalf("expected valid pact, got %v", err)
	}
	if len(order) != 3 || order[0] != "t0_extract" {
		t.Fatalf("unexpected topological order: %v", order)
	}

	// 1. Tainted input into mutating secure task must be rejected.
	badTaint := validSamplePact()
	badTaint.Tasks[1].HubInputs = []string{"market/competitor-pricing@v2"}
	if _, err := pact.Validate(badTaint, sampleRunners(), sampleSeats(), tainted); !errors.Is(err, pact.ErrTaintedWriteTask) {
		t.Fatalf("expected ErrTaintedWriteTask, got %v", err)
	}

	// 2. Disallowed runner must be rejected.
	badRunner := validSamplePact()
	badRunner.Tasks[0].VerifyCmds = []pact.VerifyCmd{{RunnerID: "sh-c-arbitrary", Cwd: "."}}
	if _, err := pact.Validate(badRunner, sampleRunners(), sampleSeats(), tainted); !errors.Is(err, pact.ErrDisallowedRunner) {
		t.Fatalf("expected ErrDisallowedRunner, got %v", err)
	}

	// 3. Path traversal in cwd must be rejected.
	badCwd := validSamplePact()
	badCwd.Tasks[0].VerifyCmds = []pact.VerifyCmd{{RunnerID: "nerv-check-strict-extract", Cwd: "../outside"}}
	if _, err := pact.Validate(badCwd, sampleRunners(), sampleSeats(), tainted); !errors.Is(err, pact.ErrUnsafeVerifyCwd) {
		t.Fatalf("expected ErrUnsafeVerifyCwd, got %v", err)
	}

	// 4. Publishing to unowned namespace must be rejected.
	badNS := validSamplePact()
	badNS.Tasks[2].PublishArtifacts = []string{"contracts/stolen@v1"}
	if _, err := pact.Validate(badNS, sampleRunners(), sampleSeats(), tainted); !errors.Is(err, pact.ErrArtifactNamespaceDenied) {
		t.Fatalf("expected ErrArtifactNamespaceDenied, got %v", err)
	}

	// 5. Projection for open seat strips secure tasks and forecast details.
	proj, err := pact.ProjectForOpenTask(validSamplePact(), "t2_mkt")
	if err != nil {
		t.Fatalf("unexpected projection error: %v", err)
	}
	if proj.Task.TaskID != "t2_mkt" || proj.Task.Zone != zone.Open {
		t.Fatalf("unexpected projected task: %+v", proj)
	}
}
