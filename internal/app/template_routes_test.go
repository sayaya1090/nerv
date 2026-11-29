package app_test

import (
	"context"
	"errors"
	"path/filepath"
	"testing"

	"github.com/sayaya1090/nerv/internal/adapter/declass"
	"github.com/sayaya1090/nerv/internal/adapter/delegate"
	"github.com/sayaya1090/nerv/internal/adapter/store/jsonl"
	"github.com/sayaya1090/nerv/internal/app"
	"github.com/sayaya1090/nerv/internal/core/archetype"
	"github.com/sayaya1090/nerv/internal/core/pact"
	"github.com/sayaya1090/nerv/internal/core/zone"
	"github.com/sayaya1090/nerv/internal/port"
)

type templateTestRuntime struct {
	scriptedDelegate
	caps []archetype.Capability
}

func (r *templateTestRuntime) TemplateCapabilities() []archetype.Capability { return r.caps }

func TestTemplateRoutesMultiModelVisionConsultOnlyAndLifecycleEnforcement(t *testing.T) {
	ctx := context.Background()
	st, err := jsonl.New(filepath.Join(t.TempDir(), "state"))
	if err != nil {
		t.Fatal(err)
	}
	svc := app.NewService(st, declass.New())

	// Completion Criterion 1: wrap delegates in NewConsultOnlyDelegate (default nerv-web mode without -enable-execution).
	codexVision := delegate.NewConsultOnlyDelegate(&templateTestRuntime{
		scriptedDelegate: scriptedDelegate{name: "codex", family: "openai-gpt"},
		caps: []archetype.Capability{
			archetype.CapRepoRead,
			archetype.CapCellWrite,
			archetype.CapWebEgress,
			archetype.CapVisionInput,
		},
	})
	opencodeVision := delegate.NewConsultOnlyDelegate(&templateTestRuntime{
		scriptedDelegate: scriptedDelegate{name: "opencode", family: "opencode-multi"},
		caps: []archetype.Capability{
			archetype.CapRepoRead,
			archetype.CapCellWrite,
			archetype.CapWebEgress,
			archetype.CapVisionInput,
		},
	})
	claudeTextOnlyAdapter := delegate.NewConsultOnlyDelegate(&templateTestRuntime{
		scriptedDelegate: scriptedDelegate{name: "claude", family: "anthropic-claude"},
		caps: []archetype.Capability{
			archetype.CapRepoRead,
			archetype.CapCellWrite,
			archetype.CapWebEgress,
		},
	})

	// Consult-only surface MUST still reject Execute/Verify fail-closed!
	if _, execErr := codexVision.Execute(ctx, port.ExecuteRequest{}); !errors.Is(execErr, delegate.ErrConsultOnlySurface) {
		t.Fatalf("expected consult-only wrapper to block Execute with ErrConsultOnlySurface, got %v", execErr)
	}

	svc.WithExecutionEngine(nil, nil, map[string]port.DelegateAdapter{
		"codex":    codexVision,
		"opencode": opencodeVision,
		"claude":   claudeTextOnlyAdapter,
	})

	// Completion Criterion 2: single endpoint declaring both a text-only model and a multimodal model.
	corpEP := zone.EndpointProfile{
		Name:              "corp-gateway",
		Zone:              zone.Secure,
		BaseURL:           "https://gateway.corp.internal/v1",
		ApprovedForSecure: true,
		FallbackModel:     "gpt-5.4",
		Harnesses:         []string{"codex", "opencode", "claude", "missing"},
		Models: []zone.EndpointModel{
			{Name: "qwen3-coder:30b", Modalities: []string{"text"}},
			{Name: "gpt-5.4", Modalities: []string{"text", "multimodal"}},
		},
	}
	svc.WithEndpoints([]zone.EndpointProfile{corpEP})

	// Secure routes are hidden from Open readers.
	if got := svc.TemplateRoutes(zone.Open); len(got) != 0 {
		t.Fatalf("secure routes leaked to open reader: %+v", got)
	}

	// Default route selection on code-readwrite prefers FallbackModel ("gpt-5.4") AND succeeds in consult-only mode!
	defRoute, err := svc.SelectTemplateRoute(archetype.CodeReadWrite, zone.Secure, "corp-gateway", "", "")
	if err != nil {
		t.Fatalf("expected code-readwrite route to be selectable in consult-only mode, got %v", err)
	}
	if defRoute.Model != "gpt-5.4" {
		t.Fatalf("expected fallback_model gpt-5.4 to be preferred by default, got %+v", defRoute)
	}

	// Undeclared model on endpoint is rejected.
	if _, err := svc.SelectTemplateRoute(archetype.CodeReadWrite, zone.Secure, "corp-gateway", "codex", "other-model"); err == nil {
		t.Fatal("undeclared model was selectable")
	}

	// When vision_input is required on corp-gateway:
	// - qwen3-coder:30b (text model) MUST be excluded even with codex,
	// - claude on gpt-5.4 (adapter lacks vision_input delivery) MUST be excluded,
	// - ONLY (codex, gpt-5.4) and (opencode, gpt-5.4) remain!
	if _, err := svc.SelectTemplateRouteWithCapabilities(
		archetype.CodeReadWrite, zone.Secure, "corp-gateway", "codex", "qwen3-coder:30b",
		[]archetype.Capability{archetype.CapVisionInput},
	); err == nil {
		t.Fatal("expected text-only model qwen3-coder:30b to be filtered out when vision_input is required")
	}
	if _, err := svc.SelectTemplateRouteWithCapabilities(
		archetype.CodeReadWrite, zone.Secure, "corp-gateway", "claude", "gpt-5.4",
		[]archetype.Capability{archetype.CapVisionInput},
	); err == nil {
		t.Fatal("expected claude (no CLI image delivery) to be filtered out when vision_input is required")
	}
	visRoute, err := svc.SelectTemplateRouteWithCapabilities(
		archetype.CodeReadWrite, zone.Secure, "corp-gateway", "codex", "",
		[]archetype.Capability{archetype.CapVisionInput},
	)
	if err != nil || visRoute.Model != "gpt-5.4" || visRoute.Delegate != "codex" {
		t.Fatalf("expected (codex, gpt-5.4) for vision_input, got route=%+v err=%v", visRoute, err)
	}

	// Completion Criterion 3a: Provision both a vision-required seat and a text-only seat in consult-only mode!
	if err := svc.ProvisionSeat(ctx, archetype.Seat{
		SeatID:               "ui-vision-dev",
		ArchetypeID:          archetype.CodeReadWrite,
		Zone:                 zone.Secure,
		EndpointProfile:      corpEP.Name,
		Delegate:             visRoute.Delegate,
		Model:                visRoute.Model,
		RequiredCapabilities: []archetype.Capability{archetype.CapVisionInput},
		AllowedNamespaces:    []string{"ui/**"},
	}, corpEP); err != nil {
		t.Fatalf("expected ProvisionSeat for code-readwrite + vision_input to succeed in consult-only mode, got %v", err)
	}
	if err := svc.ProvisionSeat(ctx, archetype.Seat{
		SeatID:            "backend-text-dev",
		ArchetypeID:       archetype.CodeReadWrite,
		Zone:              zone.Secure,
		EndpointProfile:   corpEP.Name,
		Delegate:          "codex",
		Model:             "qwen3-coder:30b",
		AllowedNamespaces: []string{"services/**"},
	}, corpEP); err != nil {
		t.Fatalf("expected ProvisionSeat for text seat to succeed, got %v", err)
	}

	// Completion Criterion 3b: SwitchSeatRouting enforces the seat's RequiredCapabilities on harness & model switches!
	if swErr := svc.SwitchSeatRouting(ctx, "ui-vision-dev", zone.Secure, app.SeatRoutingUpdate{
		NewDelegate: "claude",
		Reason:      "try non-vision adapter",
	}); swErr == nil {
		t.Fatal("expected SwitchSeatRouting to reject switching vision-required seat to claude")
	}
	if swErr := svc.SwitchSeatRouting(ctx, "ui-vision-dev", zone.Secure, app.SeatRoutingUpdate{
		NewModel: "qwen3-coder:30b",
		Reason:   "try text-only model",
	}); swErr == nil {
		t.Fatal("expected SwitchSeatRouting to reject switching vision-required seat to text-only model")
	}
	if swErr := svc.SwitchSeatRouting(ctx, "ui-vision-dev", zone.Secure, app.SeatRoutingUpdate{
		NewDelegate: "opencode",
		Reason:      "switch to another vision-capable adapter",
	}); swErr != nil {
		t.Fatalf("expected SwitchSeatRouting to opencode (vision-capable) to succeed, got %v", swErr)
	}

	// Completion Criterion 3c: Task assignment (ProposeCasePact / pact.Validate) enforces the exact same required capabilities!
	if _, err := svc.OpenCase(ctx, "CASE-VIS-1", "UI 레이아웃 깨짐 수정", zone.Secure, 60, 10.0); err != nil {
		t.Fatal(err)
	}
	makeVisionPact := func(seatID, delOverride string) pact.Pact {
		return pact.Pact{
			SchemaVersion: 1,
			PactID:        "pact_vis_" + seatID + "_" + delOverride,
			Revision:      1,
			CaseID:        "CASE-VIS-1",
			Zone:          zone.Secure,
			OutcomeForecast: pact.OutcomeForecast{
				Baseline:      map[string]any{"ui": "broken"},
				Target:        map[string]any{"ui": "fixed"},
				BlastRadius:   []string{"ui/"},
				Compatibility: "compatible",
				Rollback:      "git revert",
			},
			Tasks: []pact.Task{{
				TaskID:               "t_fix_ui",
				TaskClass:            pact.TaskPatchSmall,
				Seat:                 seatID,
				Zone:                 zone.Secure,
				Mode:                 pact.ModeCellExecute,
				Delegate:             delOverride,
				DependsOn:            []string{},
				HubInputs:            []string{},
				LocalInputs:          []string{},
				ImageInputs:          []string{"screens/broken.png"},
				RequiredCapabilities: []archetype.Capability{archetype.CapVisionInput},
				NonGoals:             []string{"API 스키마 변경 금지"},
				LocalOutputs:         []string{},
				PublishArtifacts:     []string{"ui/layout@v1"},
				Handoff:              pact.HandoffSpec{AnswerAs: "patch", SoThat: "레이아웃 복구"},
				Budget:               pact.Budget{MaxMinutes: 5, MaxTokens: 20000},
				VerifyCmds:           []pact.VerifyCmd{{RunnerID: "go-test", Cwd: "."}},
			}},
		}
	}

	// Assigning vision task to text-only seat MUST fail!
	if _, _, pErr := svc.SubmitCasePact(ctx, "CASE-VIS-1", makeVisionPact("backend-text-dev", "codex"), "dec_vis_bad_seat"); pErr == nil {
		t.Fatal("expected SubmitCasePact to reject vision task assigned to seat without vision_input capability")
	}
	// Assigning vision task to vision seat BUT overriding task.Delegate = "claude" MUST fail!
	if _, _, pErr := svc.SubmitCasePact(ctx, "CASE-VIS-1", makeVisionPact("ui-vision-dev", "claude"), "dec_vis_bad_del"); pErr == nil {
		t.Fatal("expected SubmitCasePact to reject vision task when task.Delegate lacks vision_input")
	}
	// Assigning vision task to vision seat with vision-capable delegate ("opencode") MUST succeed!
	if _, _, pErr := svc.SubmitCasePact(ctx, "CASE-VIS-1", makeVisionPact("ui-vision-dev", "opencode"), "dec_vis_ok"); pErr != nil {
		t.Fatalf("expected SubmitCasePact on ui-vision-dev + opencode to succeed, got %v", pErr)
	}
}
