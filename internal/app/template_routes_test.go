package app_test

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"

	"github.com/sayaya1090/nerv/internal/adapter/cell"
	"github.com/sayaya1090/nerv/internal/adapter/declass"
	"github.com/sayaya1090/nerv/internal/adapter/delegate"
	"github.com/sayaya1090/nerv/internal/adapter/gitrepo"
	"github.com/sayaya1090/nerv/internal/adapter/runner"
	"github.com/sayaya1090/nerv/internal/adapter/store/jsonl"
	"github.com/sayaya1090/nerv/internal/app"
	"github.com/sayaya1090/nerv/internal/core/archetype"
	"github.com/sayaya1090/nerv/internal/core/caseflow"
	"github.com/sayaya1090/nerv/internal/core/ledger"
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
	t.Parallel()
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

	// P3-1 regression: VisibleEndpointProfiles exposes Harnesses and computed SupportsVision!
	visEPs := svc.VisibleEndpointProfiles(zone.Secure)
	if len(visEPs) != 1 || !slices.Equal(visEPs[0].Harnesses, corpEP.Harnesses) || !visEPs[0].SupportsVision {
		t.Fatalf("P3-1 regression: expected VisibleEndpointProfiles to include Harnesses=%v and SupportsVision=true, got %+v", corpEP.Harnesses, visEPs)
	}

	// P2-1 & P2-3 regressions on gemini_oauth (daily-cloudcode-pa.googleapis.com):
	//   - codex (Responses API) MUST be excluded even if listed in ep.Harnesses!
	//   - opencode (shim-backed on daily-cloudcode-pa.googleapis.com) MUST NOT advertise vision_input!
	gemOAuthEP := zone.EndpointProfile{
		Name:              "google-gemini",
		Zone:              zone.Secure,
		BaseURL:           "https://daily-cloudcode-pa.googleapis.com",
		AuthMode:          zone.AuthModeGeminiOAuth,
		ApprovedForSecure: true,
		FallbackModel:     "gemini-4-carbon-medium",
		Harnesses:         []string{"codex", "opencode"},
		Models: []zone.EndpointModel{
			{Name: "gemini-4-carbon-medium", Modalities: []string{"text", "multimodal"}},
		},
	}
	svc.WithEndpointAuthAvailability(func(zone.EndpointProfile) bool { return true })
	svc.WithEndpoints([]zone.EndpointProfile{corpEP, gemOAuthEP})
	if _, err := svc.SelectTemplateRoute(archetype.CodeReadWrite, zone.Secure, "google-gemini", "codex", ""); err == nil {
		t.Fatal("P2-3 regression: expected codex to be excluded on gemini_oauth endpoint")
	}
	if _, err := svc.SelectTemplateRouteWithCapabilities(
		archetype.CodeReadWrite, zone.Secure, "google-gemini", "opencode", "",
		[]archetype.Capability{archetype.CapVisionInput},
	); err == nil {
		t.Fatal("P2-1 regression: expected shim-backed opencode on daily-cloudcode-pa.googleapis.com to exclude vision_input")
	}

	// [P2-2 & 7c094a0 P2-1] On Linux:
	//   - Antigravity Keychain endpoint (`daily-cloudcode-pa.googleapis.com` + `gemini_oauth`) MUST be excluded/rejected!
	//   - Standard Google Gemini REST OAuth endpoint (`generativelanguage.googleapis.com` + `gemini_oauth`, `~/.gemini/oauth_creds.json`) MUST remain available!
	stdGeminiRestOAuthEP := zone.EndpointProfile{
		Name:              "gemini-rest-oauth",
		Zone:              zone.Secure,
		BaseURL:           "https://generativelanguage.googleapis.com",
		AuthMode:          zone.AuthModeGeminiOAuth,
		ApprovedForSecure: true,
		FallbackModel:     "gemini-2.5-pro",
		Harnesses:         []string{"opencode"},
		Models: []zone.EndpointModel{
			{Name: "gemini-2.5-pro", Modalities: []string{"text", "multimodal"}},
		},
	}
	if app.DefaultEndpointAuthAvailableForGOOS("linux", gemOAuthEP) {
		t.Fatal("P2-2 regression: expected daily-cloudcode-pa.googleapis.com gemini_oauth to be unavailable on linux")
	}
	if !app.DefaultEndpointAuthAvailableForGOOS("linux", stdGeminiRestOAuthEP) {
		t.Fatal("7c094a0 P2-1 regression: standard generativelanguage.googleapis.com gemini_oauth must remain available on linux")
	}
	svc.WithEndpoints([]zone.EndpointProfile{corpEP, gemOAuthEP, stdGeminiRestOAuthEP})
	svc.WithEndpointAuthAvailability(func(ep zone.EndpointProfile) bool {
		return app.DefaultEndpointAuthAvailableForGOOS("linux", ep)
	})
	for _, r := range svc.TemplateRoutes(zone.Secure) {
		if r.Endpoint == "google-gemini" {
			t.Fatalf("P2-2 regression: unavailable Antigravity Keychain gemini_oauth route leaked into TemplateRoutes on linux: %+v", r)
		}
	}
	if _, err := svc.SelectTemplateRoute(archetype.CodeReadWrite, zone.Secure, "gemini-rest-oauth", "opencode", ""); err != nil {
		t.Fatalf("7c094a0 P2-1 regression: expected standard Gemini REST OAuth endpoint to remain selectable on linux, got %v", err)
	}
	if _, err := svc.SelectTemplateRoute(archetype.CodeReadWrite, zone.Secure, "google-gemini", "opencode", ""); err == nil {
		t.Fatal("P2-2 regression: expected SelectTemplateRoute to reject Antigravity Keychain gemini_oauth on linux")
	}
	if err := svc.ProvisionSeat(ctx, archetype.Seat{
		SeatID:            "linux-oauth-seat",
		ArchetypeID:       archetype.CodeReadWrite,
		Zone:              zone.Secure,
		EndpointProfile:   "google-gemini",
		Delegate:          "opencode",
		Model:             "gemini-4-carbon-medium",
		AllowedNamespaces: []string{"services/**"},
	}, gemOAuthEP); err == nil {
		t.Fatal("P2-2 regression: expected ProvisionSeat to reject gemini_oauth when credential provider is unavailable")
	}

	// Bare Anthropic native REST endpoint (https://api.anthropic.com without /v1) MUST exclude magi (-base-url OpenAI wire protocol):
	bareAnthropicEP := zone.EndpointProfile{
		Name:              "anthropic-claude",
		Zone:              zone.Secure,
		BaseURL:           "https://api.anthropic.com",
		ApprovedForSecure: true,
		FallbackModel:     "claude-opus-5-5",
		Harnesses:         []string{"claude", "magi"},
		Models: []zone.EndpointModel{
			{Name: "claude-opus-5-5", Modalities: []string{"text", "multimodal"}},
		},
	}
	svc.WithEndpoints([]zone.EndpointProfile{corpEP, bareAnthropicEP})
	if _, err := svc.SelectTemplateRoute(archetype.CodeReadWrite, zone.Secure, "anthropic-claude", "magi", ""); err == nil {
		t.Fatal("expected magi to be excluded on bare https://api.anthropic.com endpoint")
	}
}

func TestExecutePactEnforcesResolvedDelegateFailoverAndFanOutVisionInputs(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	repoDir, _ := initBillingRepo(t)
	if err := os.MkdirAll(filepath.Join(repoDir, "screens"), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(repoDir, "screens", "broken.png"), []byte("PNG_BYTES"), 0o600); err != nil {
		t.Fatal(err)
	}
	for _, args := range [][]string{{"add", "screens/broken.png"}, {"commit", "-m", "add screen fixture"}} {
		cmd := exec.Command("git", args...)
		cmd.Dir = repoDir
		if out, gErr := cmd.CombinedOutput(); gErr != nil {
			t.Fatalf("git %v: %v (%s)", args, gErr, string(out))
		}
	}

	st, err := jsonl.New(filepath.Join(t.TempDir(), "state"))
	if err != nil {
		t.Fatal(err)
	}
	cells, err := cell.NewGitWorktreeProvider(repoDir, t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	runners := runner.NewAllowlistExecutor(app.DefaultRunnerAllowlist())

	var mu sync.Mutex
	consultImages := map[string][]string{}
	executedDelegates := []string{}

	makeVisionDel := func(name, fam string) *templateTestRuntime {
		return &templateTestRuntime{
			scriptedDelegate: scriptedDelegate{
				name:   name,
				family: fam,
				onConsult: func(req port.ConsultRequest) (string, error) {
					mu.Lock()
					executedDelegates = append(executedDelegates, name)
					consultImages[name] = slices.Clone(req.ImagePaths)
					mu.Unlock()
					return `{"score":95,"checked":true}`, nil
				},
			},
			caps: []archetype.Capability{
				archetype.CapRepoRead,
				archetype.CapCellWrite,
				archetype.CapWebEgress,
				archetype.CapVisionInput,
			},
		}
	}
	claudeUnlisted := &templateTestRuntime{
		scriptedDelegate: scriptedDelegate{
			name:   "claude",
			family: "anthropic-claude",
			onConsult: func(_ port.ConsultRequest) (string, error) {
				mu.Lock()
				executedDelegates = append(executedDelegates, "claude")
				mu.Unlock()
				return `{"unexpected":true}`, nil
			},
		},
		caps: []archetype.Capability{archetype.CapRepoRead, archetype.CapCellWrite, archetype.CapWebEgress},
	}

	svc := app.NewService(st, declass.New()).WithRepositoryPorts(gitrepo.Local()).
		WithExecutionEngine(cells, runners, map[string]port.DelegateAdapter{
			"codex":    makeVisionDel("codex", "openai-gpt"),
			"opencode": makeVisionDel("opencode", "opencode-multi"),
			"claude":   claudeUnlisted,
		})

	visionEP := zone.EndpointProfile{
		Name:              "vision-gw",
		Zone:              zone.Secure,
		BaseURL:           "https://gateway.corp.internal/v1",
		ApprovedForSecure: true,
		FallbackModel:     "gpt-5.4",
		Harnesses:         []string{"codex", "opencode"}, // Note: "claude" is NOT allowed on vision-gw!
		Models: []zone.EndpointModel{
			{Name: "gpt-5.4", Modalities: []string{"text", "multimodal"}},
		},
	}
	svc.WithEndpoints([]zone.EndpointProfile{visionEP})

	if err := svc.ProvisionSeat(ctx, archetype.Seat{
		SeatID:               "vision-reviewer",
		ArchetypeID:          archetype.CodeReadOnly,
		Zone:                 zone.Secure,
		EndpointProfile:      visionEP.Name,
		Delegate:             "codex",
		Model:                "gpt-5.4",
		RequiredCapabilities: []archetype.Capability{archetype.CapVisionInput},
		AllowedNamespaces:    []string{"reviews/**"},
	}, visionEP); err != nil {
		t.Fatalf("ProvisionSeat: %v", err)
	}

	// Part A (P1-2 + P2-1): fan_out = 2 on ModeConsultExtractOnly with ImageInputs:
	//   - selectFanOutProducers MUST exclude "claude" (unlisted on vision-gw & lacks vision_input) even though "claude" is healthy with a distinct ModelFamily!
	//   - runCompetitiveFanOutTask MUST forward ImagePaths=["screens/broken.png"] to BOTH parallel Consult calls!
	if _, err := svc.OpenCase(ctx, "CASE-FANOUT-VIS", "병렬 시각 검토", zone.Secure, 30, 5.0); err != nil {
		t.Fatal(err)
	}
	fanOutPact := pact.Pact{
		SchemaVersion: 1,
		PactID:        "pact_fanout_vis",
		Revision:      1,
		CaseID:        "CASE-FANOUT-VIS",
		Zone:          zone.Secure,
		OutcomeForecast: pact.OutcomeForecast{
			Baseline:      map[string]any{"ui": "unchecked"},
			Target:        map[string]any{"ui": "verified"},
			BlastRadius:   []string{"reviews/"},
			Compatibility: "compatible",
			Rollback:      "git revert",
		},
		Tasks: []pact.Task{{
			TaskID:               "t_vis_fanout",
			TaskClass:            pact.TaskAudit,
			Seat:                 "vision-reviewer",
			Zone:                 zone.Secure,
			Mode:                 pact.ModeConsultExtractOnly,
			Delegate:             "codex",
			FanOut:               2,
			WinnerMetric:         "local_output@score:max",
			DependsOn:            []string{},
			HubInputs:            []string{},
			LocalInputs:          []string{},
			ImageInputs:          []string{"screens/broken.png"},
			RequiredCapabilities: []archetype.Capability{archetype.CapVisionInput},
			NonGoals:             []string{"코드 수정 금지"},
			LocalOutputs:         []string{"scratch/audit.json"},
			PublishArtifacts:     []string{},
			Handoff:              pact.HandoffSpec{AnswerAs: "JSON", SoThat: "시각 검증"},
			Budget:               pact.Budget{MaxMinutes: 5, MaxTokens: 10000},
			VerifyCmds:           []pact.VerifyCmd{{RunnerID: "nerv-check-strict-extract", Cwd: ".", Args: map[string]any{"input": "$slot:local_output[0]"}}},
		}},
	}
	if err := svc.RequestPactRatification(ctx, fanOutPact, "dec_rat_fanout"); err != nil {
		t.Fatal(err)
	}
	if err := svc.ResolveDecision(ctx, "CASE-FANOUT-VIS", "dec_rat_fanout", "approve_pact"); err != nil {
		t.Fatal(err)
	}
	ratSHA, err := svc.RatifyPactWithDecision(ctx, fanOutPact, "manager", "dec_rat_fanout")
	if err != nil {
		t.Fatalf("RatifyPact(fanout): %v", err)
	}
	if _, err := svc.ExecutePact(ctx, fanOutPact, ratSHA, app.ExecuteOptions{DefaultVerifier: "claude"}); err != nil {
		t.Fatalf("ExecutePact(fanout): %v", err)
	}
	mu.Lock()
	if slices.Contains(executedDelegates, "claude") {
		t.Fatalf("P1-2 regression: fan_out selected unlisted/non-vision delegate claude: %v", executedDelegates)
	}
	for _, wantDel := range []string{"codex", "opencode"} {
		if !slices.Equal(consultImages[wantDel], []string{"screens/broken.png"}) {
			t.Fatalf("P2-1 regression: expected parallel Consult on %s to receive ImagePaths=[screens/broken.png], got %v", wantDel, consultImages[wantDel])
		}
	}
	mu.Unlock()

	// Part B (P1-2): Resolved failover decision (`dec_failover_<case>_<task>`) switching to unlisted/incapable "claude"
	// MUST be rejected at runtime before invoking claude!
	if _, err := svc.OpenCase(ctx, "CASE-FAILOVER-GUARD", "장애 전환 하네스 검증", zone.Secure, 30, 5.0); err != nil {
		t.Fatal(err)
	}
	singlePact := fanOutPact
	singlePact.PactID = "pact_failover_guard"
	singlePact.CaseID = "CASE-FAILOVER-GUARD"
	singlePact.Tasks = slices.Clone(fanOutPact.Tasks)
	singlePact.Tasks[0].TaskID = "t_single_vis"
	singlePact.Tasks[0].FanOut = 1
	singlePact.Tasks[0].WinnerMetric = ""
	singlePact.Tasks[0].LocalOutputs = []string{"scratch/audit-single.json"}

	if err := svc.RequestPactRatification(ctx, singlePact, "dec_rat_single"); err != nil {
		t.Fatal(err)
	}
	if err := svc.ResolveDecision(ctx, "CASE-FAILOVER-GUARD", "dec_rat_single", "approve_pact"); err != nil {
		t.Fatal(err)
	}
	ratSingleSHA, err := svc.RatifyPactWithDecision(ctx, singlePact, "manager", "dec_rat_single")
	if err != nil {
		t.Fatalf("RatifyPact(single): %v", err)
	}
	// Record & resolve a failover decision pointing to "failover_claude" (not allowed on vision-gw & lacks vision_input):
	decID := "dec_failover_CASE-FAILOVER-GUARD_t_single_vis"
	decBytes, _ := json.Marshal(caseflow.DecisionItem{
		DecisionID:       decID,
		RefID:            "vision-reviewer",
		CaseID:           "CASE-FAILOVER-GUARD",
		Kind:             caseflow.KindDelegateFailover,
		BlockingCase:     true,
		Headline:         "failover test",
		BlockingImpact:   "태스크 대기",
		TriedAndEvidence: []string{"rate limited"},
		Options: []caseflow.DecisionOption{
			{OptionID: "failover_claude", Label: "claude", ExpectedOutcome: "전환", Risk: "낮음"},
		},
		ApproveOptions: []string{"failover_claude"},
		SystemActions:  []string{"defer", "abort_case"},
		Recommendation: "failover_claude",
	})
	if _, err := st.AppendCase(ctx, "CASE-FAILOVER-GUARD", ledger.Event{
		Type:   ledger.DecisionRequested,
		CaseID: "CASE-FAILOVER-GUARD",
		Zone:   zone.Secure,
		Actor:  ledger.Actor{Kind: "coordinator", ID: "nerv"},
		Data:   decBytes,
	}); err != nil {
		t.Fatal(err)
	}
	// Defense 1: ResolveDecision itself rejects switching to unlisted/non-vision harness "claude":
	if resErr := svc.ResolveDecision(ctx, "CASE-FAILOVER-GUARD", decID, "failover_claude"); resErr == nil || !strings.Contains(resErr.Error(), "claude") {
		t.Fatalf("expected ResolveDecision to reject failover_claude, got %v", resErr)
	}
	// Defense 2: Even if a resolved failover decision already exists in the ledger, ExecutePact re-validates
	// the final resolved delegate against endpoint allowlist + RequiredCapabilities before running!
	if _, err := st.AppendCase(ctx, "CASE-FAILOVER-GUARD",
		ledger.Event{
			Type:   ledger.DecisionResolved,
			CaseID: "CASE-FAILOVER-GUARD",
			Zone:   zone.Secure,
			Actor:  ledger.Actor{Kind: "manager", ID: "manager"},
			Data:   []byte(`{"decision_id":"` + decID + `","action":"failover_claude"}`),
		},
		ledger.Event{
			Type:   ledger.HillMoved,
			CaseID: "CASE-FAILOVER-GUARD",
			Zone:   zone.Secure,
			Actor:  ledger.Actor{Kind: "coordinator", ID: "nerv"},
			Data:   []byte(`{"from":"blocked_on_decision","to":"crest_review","reason":"resumed"}`),
		},
	); err != nil {
		t.Fatal(err)
	}
	if _, execErr := svc.ExecutePact(ctx, singlePact, ratSingleSHA, app.ExecuteOptions{DefaultVerifier: "claude"}); execErr == nil || !strings.Contains(execErr.Error(), "claude") {
		t.Fatalf("P1-2 regression: expected ExecutePact to reject failover to unlisted/non-vision harness claude, got %v", execErr)
	}
}

func TestProfileFreeNativeSeatProvisionAndSwitch(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	st, err := jsonl.New(filepath.Join(t.TempDir(), "state"))
	if err != nil {
		t.Fatal(err)
	}
	svc := app.NewService(st, declass.New())
	svc.WithExecutionEngine(nil, nil, map[string]port.DelegateAdapter{
		"magi": &templateTestRuntime{
			scriptedDelegate: scriptedDelegate{name: "magi", family: "magi-council"},
			caps:             []archetype.Capability{archetype.CapRepoRead, archetype.CapCellWrite, archetype.CapWebEgress},
		},
		"opencode": &templateTestRuntime{
			scriptedDelegate: scriptedDelegate{name: "opencode", family: "opencode-multi"},
			caps:             []archetype.Capability{archetype.CapRepoRead, archetype.CapCellWrite, archetype.CapWebEgress, archetype.CapVisionInput},
		},
	})

	route, err := svc.SelectNativeTemplateRouteWithCapabilities(
		archetype.CodeReadWrite, zone.Secure, "opencode", "",
		[]archetype.Capability{archetype.CapVisionInput},
	)
	if err != nil || route.Delegate != "opencode" || route.Endpoint != "" {
		t.Fatalf("expected profile-free native route for opencode, got route=%+v err=%v", route, err)
	}
	if _, err := svc.SelectNativeTemplateRouteWithCapabilities(
		archetype.CodeReadWrite, zone.Secure, "magi", "",
		[]archetype.Capability{archetype.CapVisionInput},
	); err == nil {
		t.Fatal("expected magi without vision_input capability to be rejected when vision_input is required")
	}

	if err := svc.ProvisionSeat(ctx, archetype.Seat{
		SeatID:            "native-magi",
		ArchetypeID:       archetype.CodeReadWrite,
		Zone:              zone.Secure,
		Delegate:          "magi",
		AllowedNamespaces: []string{"services/**"},
	}, zone.EndpointProfile{}); err != nil {
		t.Fatalf("ProvisionSeat without endpoint_profile failed: %v", err)
	}
	if err := svc.SwitchSeatRouting(ctx, "native-magi", zone.Secure, app.SeatRoutingUpdate{
		NewDelegate:   "opencode",
		ClearEndpoint: true,
		ClearModel:    true,
		Reason:        "switch without endpoint profile",
	}); err != nil {
		t.Fatalf("SwitchSeatRouting with ClearEndpoint failed: %v", err)
	}
	seats, err := svc.ListSeats(ctx, zone.Secure)
	if err != nil {
		t.Fatal(err)
	}
	got := seats["native-magi"]
	if got.Delegate != "opencode" || got.EndpointProfile != "" || got.Model != "" {
		t.Fatalf("expected profile-free switched seat, got %+v", got)
	}
	if err := svc.RetireSeat(ctx, "native-magi", zone.Secure, "cleanup test seat"); err != nil {
		t.Fatalf("RetireSeat failed: %v", err)
	}
	afterRetire, err := svc.ListSeats(ctx, zone.Secure)
	if err != nil {
		t.Fatal(err)
	}
	if _, stillExists := afterRetire["native-magi"]; stillExists {
		t.Fatalf("expected native-magi to be removed after RetireSeat, got %+v", afterRetire)
	}
}
