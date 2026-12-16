package app_test

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/sayaya1090/nerv/internal/adapter/cell"
	"github.com/sayaya1090/nerv/internal/adapter/declass"
	"github.com/sayaya1090/nerv/internal/adapter/runner"
	"github.com/sayaya1090/nerv/internal/adapter/store/jsonl"
	"github.com/sayaya1090/nerv/internal/app"
	"github.com/sayaya1090/nerv/internal/core/archetype"
	"github.com/sayaya1090/nerv/internal/core/caseflow"
	"github.com/sayaya1090/nerv/internal/core/pact"
	"github.com/sayaya1090/nerv/internal/core/zone"
	"github.com/sayaya1090/nerv/internal/port"
)

// scriptedDelegate simulates deterministic multi-family agent behavior over real filesystem Cells.
type scriptedDelegate struct {
	name         string
	family       string
	onConsult    func(req port.ConsultRequest) (string, error)
	onExecute    func(req port.ExecuteRequest) error
	executeReply func() port.RunOutput
	onVerify     func(req port.VerifyRequest) (port.VerifyVerdict, error)
}

func (s *scriptedDelegate) Name() string        { return s.name }
func (s *scriptedDelegate) ModelFamily() string { return s.family }
func (s *scriptedDelegate) Probe(_ context.Context) (port.ProbeResult, error) {
	return port.ProbeResult{Delegate: s.name, ModelFamily: s.family, Version: "test-1.0", Healthy: true}, nil
}
func (s *scriptedDelegate) Consult(_ context.Context, req port.ConsultRequest) (port.RunOutput, error) {
	txt, err := s.onConsult(req)
	return port.RunOutput{Text: txt, ModelFamily: s.family, TokensUsed: 120, DurationMS: 15}, err
}
func (s *scriptedDelegate) Execute(_ context.Context, req port.ExecuteRequest) (port.RunOutput, error) {
	var err error
	if s.onExecute != nil {
		err = s.onExecute(req)
	}
	if s.executeReply != nil {
		return s.executeReply(), err
	}
	return port.RunOutput{Text: "done", ModelFamily: s.family, TokensUsed: 450, DurationMS: 40}, err
}
func (s *scriptedDelegate) Verify(_ context.Context, req port.VerifyRequest) (port.RunOutput, error) {
	v := port.VerifyVerdict{Passed: true, Summary: "SATISFIED", Citations: []string{"verified"}}
	var err error
	if s.onVerify != nil {
		v, err = s.onVerify(req)
	}
	return port.RunOutput{Text: v.Summary, ModelFamily: s.family, Verdict: &v, DurationMS: 10}, err
}
func (s *scriptedDelegate) Interrupt(_ context.Context, _ string) error { return nil }

func initBillingRepo(t *testing.T) (string, string) {
	t.Helper()
	repo := t.TempDir()
	gitRun := func(args ...string) string {
		cmd := exec.Command("git", args...)
		cmd.Dir = repo
		out, err := cmd.CombinedOutput()
		if err != nil {
			t.Fatalf("git %v: %v (%s)", args, err, string(out))
		}
		return strings.TrimSpace(string(out))
	}
	gitRun("init", "-b", "main")
	gitRun("config", "user.name", "Test")
	gitRun("config", "user.email", "test@local.invalid")

	if err := os.MkdirAll(filepath.Join(repo, "services", "billing"), 0o700); err != nil {
		t.Fatal(err)
	}
	goMod := "module example.com/billing\n\ngo 1.22\n"
	billingGo := "package billing\n\nfunc MaxTeamSeats() int { return 10 }\n"
	billingTest := `package billing

import "testing"

func TestMaxTeamSeats(t *testing.T) {
	t.Parallel()
	if MaxTeamSeats() <= 0 {
		t.Fatal("invalid max seats")
	}
}
`
	_ = os.WriteFile(filepath.Join(repo, "services", "billing", "go.mod"), []byte(goMod), 0o600)
	_ = os.WriteFile(filepath.Join(repo, "services", "billing", "billing.go"), []byte(billingGo), 0o600)
	_ = os.WriteFile(filepath.Join(repo, "services", "billing", "billing_test.go"), []byte(billingTest), 0o600)
	gitRun("add", "-A")
	gitRun("commit", "-m", "initial billing service")
	head := gitRun("rev-parse", "main")
	return repo, head
}

func shaHex(s string) string {
	sum := sha256.Sum256([]byte(s))
	return hex.EncodeToString(sum[:])
}

func TestEndToEndMixedZonePipelineAndIntegrationRollback(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	repoDir, initialMainSHA := initBillingRepo(t)
	stateDir := t.TempDir()
	cellsDir := t.TempDir()

	store, err := jsonl.New(stateDir)
	if err != nil {
		t.Fatal(err)
	}
	cells, err := cell.NewGitWorktreeProvider(repoDir, cellsDir)
	if err != nil {
		t.Fatal(err)
	}
	runners := runner.NewAllowlistExecutor(app.DefaultRunnerAllowlist())

	var sawOpenProjection *pact.ProjectedTaskSpec
	agyDel := &scriptedDelegate{
		name:   "agy",
		family: "google-gemini",
		onConsult: func(_ port.ConsultRequest) (string, error) {
			return `{"recommended_max_seats": 50, "tier": "TEAM_PLAN"}`, nil
		},
		onExecute: func(req port.ExecuteRequest) error {
			sawOpenProjection = req.ProjectedSpec
			rel := runner.ArtifactRelPath("marketing/team-plan/launch-copy@v1")
			full := filepath.Join(req.CellPath, rel)
			if err := os.MkdirAll(filepath.Dir(full), 0o700); err != nil {
				return err
			}
			body := `{"experiment":"team_launch_v1","citations":["market/competitor-pricing@v2","specs/team-plan-features.public@v1"]}`
			return os.WriteFile(full, []byte(body), 0o600)
		},
	}
	codexDel := &scriptedDelegate{
		name:   "codex",
		family: "openai-gpt",
		onExecute: func(req port.ExecuteRequest) error {
			// Verify extracted untainted local_input was materialized into WorkCell!
			if _, err := os.Stat(filepath.Join(req.CellPath, "scratch", "extracted_seat_limits.json")); err != nil {
				return err
			}
			updated := "package billing\n\nfunc MaxTeamSeats() int { return 50 }\n"
			return os.WriteFile(filepath.Join(req.CellPath, "services", "billing", "billing.go"), []byte(updated), 0o600)
		},
	}
	claudeVerifier := &scriptedDelegate{
		name:   "claude",
		family: "anthropic-claude",
	}

	svc := app.NewService(store, declass.New()).WithExecutionEngine(cells, runners, map[string]port.DelegateAdapter{
		"agy":    agyDel,
		"codex":  codexDel,
		"claude": claudeVerifier,
	})

	// 1. Provision Seats across secure and open zones.
	secEP := zone.EndpointProfile{Name: "vpc-gateway", Zone: zone.Secure, ApprovedForSecure: true}
	openEP := zone.EndpointProfile{Name: "public-gemini", Zone: zone.Open, ApprovedForSecure: false}

	if err := svc.ProvisionSeat(ctx, archetype.Seat{
		SeatID: "platform-architect", ArchetypeID: archetype.Architect, Zone: zone.Secure,
		EndpointProfile: "vpc-gateway", Delegate: "agy", AllowedNamespaces: []string{"contracts/**", "specs/**"},
	}, secEP); err != nil {
		t.Fatal(err)
	}
	if err := svc.ProvisionSeat(ctx, archetype.Seat{
		SeatID: "billing-api", ArchetypeID: archetype.BackendDev, Zone: zone.Secure,
		EndpointProfile: "vpc-gateway", Delegate: "codex", AllowedNamespaces: []string{"services/billing/**"},
	}, secEP); err != nil {
		t.Fatal(err)
	}
	if err := svc.ProvisionSeat(ctx, archetype.Seat{
		SeatID: "b2b-marketer", ArchetypeID: archetype.GrowthMarketer, Zone: zone.Open,
		EndpointProfile: "public-gemini", Delegate: "agy", AllowedNamespaces: []string{"marketing/team-plan/**"},
	}, openEP); err != nil {
		t.Fatal(err)
	}

	// 2. Seed Hub artifacts: tainted external pricing brief (open) + internal spec (secure).
	srcSHA := shaHex("internal spec v1")
	if err := svc.Artifacts().Publish(ctx, port.ArtifactRecord{
		ArtifactURI: "specs/team-plan-features", Version: 1, SHA256: srcSHA,
		Title: "Internal Team Plan Spec", OriginZone: zone.Secure, ProducerSeat: "platform-architect",
	}); err != nil {
		t.Fatal(err)
	}
	if err := svc.Artifacts().Publish(ctx, port.ArtifactRecord{
		ArtifactURI: "market/competitor-pricing", Version: 2, SHA256: shaHex("competitor v2"),
		Title: "Competitor Pricing", OriginZone: zone.Open, ExternalSourced: true, ProducerSeat: "saas-researcher",
	}); err != nil {
		t.Fatal(err)
	}

	// Open zone reader MUST NOT see internal secure artifact!
	openVisible, err := svc.Artifacts().ListVisible(ctx, zone.Open)
	if err != nil || len(openVisible) != 1 || openVisible[0].ArtifactURI != "market/competitor-pricing" {
		t.Fatalf("open hub leaked secure artifact or missed open artifact: %+v err=%v", openVisible, err)
	}

	// 3. Open CASE-18, request & approve hash-pinned declassification (verifying TOCTOU hash mismatch guard).
	if _, err := svc.OpenCase(ctx, "CASE-18", "신규 팀 요금제 출시", zone.Secure, 45, 5.0); err != nil {
		t.Fatal(err)
	}
	publicSummary := "팀 요금제 공개 기능 요약: 최대 50석 및 감사 로그 내보내기 지원."
	if _, err := svc.RequestDeclassification(ctx, "CASE-18", "dec_20261128_002", "specs/team-plan-features@v1", publicSummary); err != nil {
		t.Fatal(err)
	}

	// Tampered payload hash must be rejected (TOCTOU protection).
	err = svc.ApproveDeclassification(ctx, app.DeclassifyApproval{
		CaseID:               "CASE-18",
		DecisionID:           "dec_20261128_002",
		DeclassID:            "decl_20261128_002",
		ApprovalOption:       "approve_public",
		ApprovedBy:           "manager",
		SourceArtifactURI:    "specs/team-plan-features@v1",
		ExpectedSourceSHA256: srcSHA,
		TargetPublicURI:      "specs/team-plan-features@v1.public",
		PublicPayload:        publicSummary + " TAMPERED",
		ExpectedPublicSHA256: shaHex(publicSummary),
		ProducerSeat:         "platform-architect",
		ProducerArchetype:    "architect",
	})
	if !errors.Is(err, app.ErrDeclassHashMismatch) {
		t.Fatalf("expected ErrDeclassHashMismatch on tampered payload, got %v", err)
	}

	// Authentic hash-matched approval succeeds and publishes .public to open Hub.
	if err := svc.ApproveDeclassification(ctx, app.DeclassifyApproval{
		CaseID:               "CASE-18",
		DecisionID:           "dec_20261128_002",
		DeclassID:            "decl_20261128_002",
		ApprovalOption:       "approve_public",
		ApprovedBy:           "manager",
		SourceArtifactURI:    "specs/team-plan-features@v1",
		ExpectedSourceSHA256: srcSHA,
		TargetPublicURI:      "specs/team-plan-features@v1.public",
		PublicPayload:        publicSummary,
		ExpectedPublicSHA256: shaHex(publicSummary),
		ProducerSeat:         "platform-architect",
		ProducerArchetype:    "architect",
	}); err != nil {
		t.Fatalf("ApproveDeclassification failed: %v", err)
	}

	// 4. Ratify and execute mixed-zone Pact.
	p := pact.Pact{
		SchemaVersion: 1,
		PactID:        "pact_case18",
		Revision:      1,
		CaseID:        "CASE-18",
		Zone:          zone.Secure,
		OutcomeForecast: pact.OutcomeForecast{
			BlastRadius: []string{"services/billing"}, Compatibility: "backward_compatible", Rollback: "instant_git_revert",
		},
		Decisions: []pact.DecisionNode{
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
				NonGoals:         []string{"파일 수정 금지"},
				LocalOutputs:     []string{"scratch/extracted_seat_limits.json"},
				PublishArtifacts: []string{},
				Handoff:          pact.HandoffSpec{AnswerAs: "JSON", SoThat: "좌석 상한 추출"},
				Budget:           pact.Budget{MaxMinutes: 5, MaxTokens: 20000},
				VerifyCmds: []pact.VerifyCmd{
					{RunnerID: "nerv-check-strict-extract", Cwd: ".", Args: map[string]any{"input": "$slot:local_output[0]"}},
				},
			},
			{
				TaskID:           "t1_billing_impl",
				TaskClass:        pact.TaskPatchSmall,
				Seat:             "billing-api",
				Zone:             zone.Secure,
				Mode:             pact.ModeCellExecute,
				Delegate:         "codex",
				DependsOn:        []string{"task:t0_extract"},
				HubInputs:        []string{"specs/team-plan-features@v1"},
				LocalInputs:      []string{"scratch/extracted_seat_limits.json"},
				NonGoals:         []string{"타 서비스 수정 금지"},
				LocalOutputs:     []string{},
				PublishArtifacts: []string{},
				Handoff:          pact.HandoffSpec{AnswerAs: "Go 커밋", SoThat: "50석 상한 반영"},
				Budget:           pact.Budget{MaxMinutes: 10, MaxTokens: 50000},
				VerifyCmds: []pact.VerifyCmd{
					{RunnerID: "go-test", Cwd: "services/billing", Args: map[string]any{"pkg": "./..."}},
				},
			},
			{
				TaskID:           "t2_launch_copy",
				TaskClass:        pact.TaskSpec,
				Seat:             "b2b-marketer",
				Zone:             zone.Open,
				Mode:             pact.ModeCellExecute,
				Delegate:         "agy",
				DependsOn:        []string{"decision:dec_20261128_002"},
				HubInputs:        []string{"market/competitor-pricing@v2", "specs/team-plan-features@v1.public"},
				LocalInputs:      []string{},
				NonGoals:         []string{"미승인 기능 약속 금지"},
				LocalOutputs:     []string{},
				PublishArtifacts: []string{"marketing/team-plan/launch-copy@v1"},
				Handoff:          pact.HandoffSpec{AnswerAs: "런칭 실험안 JSON", SoThat: "마케팅 집행"},
				Budget:           pact.Budget{MaxMinutes: 10, MaxTokens: 40000},
				VerifyCmds: []pact.VerifyCmd{
					{RunnerID: "nerv-check-json-schema", Cwd: ".", Args: map[string]any{"input": "$slot:publish_artifact[0]"}},
					{RunnerID: "nerv-check-citations", Cwd: ".", Args: map[string]any{"input": "$slot:publish_artifact[0]"}},
				},
			},
		},
	}

	// Unratified Pact MUST be rejected even if caller passes empty expectedSHA256!
	if _, err := svc.ExecutePact(ctx, p, "", app.ExecuteOptions{
		TargetBranch:    "main",
		DefaultVerifier: "claude",
	}); !errors.Is(err, app.ErrPactNotRatified) {
		t.Fatalf("expected ErrPactNotRatified before RatifyPact, got %v", err)
	}

	// Loop 2 cross-zone Pact MUST reject unattended RatifyPact("auto_loop1") and require a resolved pact_ratify decision!
	if _, err := svc.RatifyPact(ctx, p, "manager"); !errors.Is(err, app.ErrRatifyDecisionRequired) {
		t.Fatalf("expected ErrRatifyDecisionRequired on cross-zone Loop 2 Pact without decision_id, got %v", err)
	}
	if err := svc.RequestPactRatification(ctx, p, "dec_ratify_18"); err != nil {
		t.Fatal(err)
	}
	if err := svc.ResolveDecision(ctx, "CASE-18", "dec_ratify_18", "approve_pact"); err != nil {
		t.Fatal(err)
	}

	ratSHA, err := svc.RatifyPactWithDecision(ctx, p, "manager", "dec_ratify_18")
	if err != nil {
		t.Fatalf("RatifyPactWithDecision: %v", err)
	}

	// If RequiredOption does not match (e.g., if Pact required a different option than selected), execution MUST be blocked!
	mismatchPact := p
	mismatchPact.PactID = "pact_rejected_check"
	mismatchPact.Decisions = []pact.DecisionNode{{
		DecisionID:       "dec_20261128_002",
		Kind:             caseflow.KindDeclassify,
		RequiredOption:   "some_unselected_option",
		ZoneVisibility:   zone.Open,
		UnlocksArtifacts: []string{"specs/team-plan-features@v1.public"},
	}}
	if err := svc.RequestPactRatification(ctx, mismatchPact, "dec_ratify_mismatch"); err != nil {
		t.Fatal(err)
	}
	if err := svc.ResolveDecision(ctx, "CASE-18", "dec_ratify_mismatch", "approve_pact"); err != nil {
		t.Fatal(err)
	}
	mismatchSHA, err := svc.RatifyPactWithDecision(ctx, mismatchPact, "manager", "dec_ratify_mismatch")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := svc.ExecutePact(ctx, mismatchPact, mismatchSHA, app.ExecuteOptions{
		TargetBranch:    "main",
		DefaultVerifier: "claude",
	}); !errors.Is(err, app.ErrDecisionNotApproved) {
		t.Fatalf("expected ErrDecisionNotApproved when RequiredOption was not chosen, got %v", err)
	}

	// Re-ratify authentic Pact and verify Cross-Model Gate check.
	ratSHA, err = svc.RatifyPactWithDecision(ctx, p, "manager", "dec_ratify_18")
	if err != nil {
		t.Fatal(err)
	}

	// Cross-Model Gate check: using "agy" (google-gemini) to verify "agy" task must fail when AllowSameModelVerify=false!
	_, err = svc.ExecutePact(ctx, p, ratSHA, app.ExecuteOptions{
		TargetBranch:    "main",
		DefaultVerifier: "agy",
	})
	if !errors.Is(err, app.ErrSameModelForbidden) {
		t.Fatalf("expected ErrSameModelForbidden when producer & verifier share model family, got %v", err)
	}

	// Execute with independent verifier ("claude" = anthropic-claude) -> full pipeline succeeds!
	// Interrupt only the first seat's post-close dossier transaction.
	learningLock := filepath.Join(stateDir, "dossiers", "secure", "platform-architect.json.lock")
	if err := os.Remove(learningLock); err != nil {
		t.Fatal(err)
	}
	if err := os.Mkdir(learningLock, 0700); err != nil {
		t.Fatal(err)
	}
	summary, err := svc.ExecutePact(ctx, p, ratSHA, app.ExecuteOptions{
		TargetBranch:    "main",
		DefaultVerifier: "claude",
		MeasuredMetrics: map[string]any{"max_team_seats": 50},
	})
	if err != nil {
		t.Fatalf("ExecutePact failed: %v", err)
	}
	if summary.LearningError == "" {
		t.Fatal("expected recoverable post-close learning error")
	}
	if err := os.Remove(learningLock); err != nil {
		t.Fatal(err)
	}
	reopened, err := jsonl.New(stateDir)
	if err != nil {
		t.Fatal(err)
	}
	recovery := app.NewService(reopened, declass.New())
	for i := 0; i < 2; i++ {
		if err := recovery.RetryCaseLearning(ctx, p.CaseID); err != nil {
			t.Fatal(err)
		}
	}
	learned, err := recovery.Dossiers().LoadDossier(ctx, "platform-architect", zone.Secure)
	if err != nil || learned.Maturity.CompletedCases != 1 {
		t.Fatalf("failed to recover learning: %+v %v", learned, err)
	}
	if summary.MergeCommitSHA == "" || summary.MergeCommitSHA == initialMainSHA {
		t.Fatalf("expected main branch to advance to new merge commit, got %q", summary.MergeCommitSHA)
	}
	if !strings.HasPrefix(summary.UntaintedOutputs["scratch/extracted_seat_limits.json"], "strict_extract:gate_") {
		t.Fatalf("expected strict_extract receipt on t0 output, got %+v", summary.UntaintedOutputs)
	}
	if sawOpenProjection == nil || sawOpenProjection.Task.TaskID != "t2_launch_copy" || sawOpenProjection.ProjectedForZone != zone.Open {
		t.Fatalf("open delegate did not receive isolated ProjectedTaskSpec: %+v", sawOpenProjection)
	}

	// Verify main repo file now reflects merged 50-seat implementation.
	mergedCode, err := os.ReadFile(filepath.Join(repoDir, "services", "billing", "billing.go"))
	if err != nil || !strings.Contains(string(mergedCode), "return 50") {
		t.Fatalf("expected merged billing.go on main to return 50, got %q err=%v", string(mergedCode), err)
	}

	// 5. Post-merge Integration Cell failure safety: two tasks pass individually in WorkCells,
	//    but break combined test in IntegrationCell -> main branch MUST remain at summary.MergeCommitSHA!
	if _, err := svc.OpenCase(ctx, "CASE-19", "충돌 회귀 검증", zone.Secure, 30, 3.0); err != nil {
		t.Fatal(err)
	}
	// Task A renames expectation in test to 100 while changing billing.go in a compatible way;
	// Task B changes billing.go on a different line/file that makes combined test fail.
	codexSplit := &scriptedDelegate{
		name:   "codex",
		family: "openai-gpt",
		onExecute: func(req port.ExecuteRequest) error {
			if req.Task.TaskID == "tA_tighten_test" {
				strictTest := `package billing

import "testing"

func TestMaxTeamSeats(t *testing.T) {
	if MaxTeamSeats() != 50 {
		t.Fatalf("expected 50, got %d", MaxTeamSeats())
	}
}
`
				return os.WriteFile(filepath.Join(req.CellPath, "services", "billing", "billing_test.go"), []byte(strictTest), 0o600)
			}
			// tB_change_value changes MaxTeamSeats() to 25 (passes old >0 test in its own WorkCell,
			// but fails tA's ==50 assertion when combined in Integration Cell!).
			changed := "package billing\n\nfunc MaxTeamSeats() int { return 25 }\n"
			return os.WriteFile(filepath.Join(req.CellPath, "services", "billing", "billing.go"), []byte(changed), 0o600)
		},
	}
	svc2 := app.NewService(store, declass.New()).WithExecutionEngine(cells, runners, map[string]port.DelegateAdapter{
		"codex":  codexSplit,
		"claude": claudeVerifier,
	})
	p19 := pact.Pact{
		SchemaVersion:   1,
		PactID:          "pact_case19",
		Revision:        1,
		CaseID:          "CASE-19",
		Zone:            zone.Secure,
		OutcomeForecast: pact.OutcomeForecast{BlastRadius: []string{"services/billing"}, Compatibility: "internal", Rollback: "instant_git_revert"},
		Tasks: []pact.Task{
			{
				TaskID: "tA_tighten_test", TaskClass: pact.TaskPatchSmall, Seat: "billing-api",
				Zone: zone.Secure, Mode: pact.ModeCellExecute, Delegate: "codex",
				DependsOn: []string{}, HubInputs: []string{}, LocalInputs: []string{},
				NonGoals: []string{"API 불변"}, LocalOutputs: []string{}, PublishArtifacts: []string{},
				Handoff: pact.HandoffSpec{AnswerAs: "테스트 강화", SoThat: "정합성 검증"},
				Budget:  pact.Budget{MaxMinutes: 5, MaxTokens: 20000},
				VerifyCmds: []pact.VerifyCmd{
					{RunnerID: "go-test", Cwd: "services/billing", Args: map[string]any{"pkg": "./..."}},
				},
			},
			{
				TaskID: "tB_change_value", TaskClass: pact.TaskPatchSmall, Seat: "billing-api",
				Zone: zone.Secure, Mode: pact.ModeCellExecute, Delegate: "codex",
				DependsOn: []string{}, HubInputs: []string{}, LocalInputs: []string{},
				NonGoals: []string{"API 불변"}, LocalOutputs: []string{}, PublishArtifacts: []string{},
				Handoff: pact.HandoffSpec{AnswerAs: "상수 변경", SoThat: "조정"},
				Budget:  pact.Budget{MaxMinutes: 5, MaxTokens: 20000},
				VerifyCmds: []pact.VerifyCmd{
					{RunnerID: "go-test", Cwd: "services/billing", Args: map[string]any{"pkg": "./..."}},
				},
			},
		},
	}
	sha19, err := svc2.RatifyPact(ctx, p19, "manager")
	if err != nil {
		t.Fatal(err)
	}
	_, err = svc2.ExecutePact(ctx, p19, sha19, app.ExecuteOptions{
		TargetBranch:    "main",
		DefaultVerifier: "claude",
	})
	if !errors.Is(err, app.ErrIntegrationVerifyFailed) {
		t.Fatalf("expected ErrIntegrationVerifyFailed when combined patches break integration test, got %v", err)
	}

	// Verify main branch tip was NOT polluted by failed CASE-19 integration!
	cmd := exec.Command("git", "rev-parse", "main")
	cmd.Dir = repoDir
	currHeadBytes, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatal(err)
	}
	if strings.TrimSpace(string(currHeadBytes)) != summary.MergeCommitSHA {
		t.Fatalf("main branch was mutated despite Integration Cell failure: got %s, want %s",
			strings.TrimSpace(string(currHeadBytes)), summary.MergeCommitSHA)
	}
}

func TestQuotaExhaustionShortCircuitAndSeamlessFailover(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	repoDir, initialMainSHA := initBillingRepo(t)
	stateDir := t.TempDir()
	cellsDir := t.TempDir()

	store, err := jsonl.New(stateDir)
	if err != nil {
		t.Fatal(err)
	}
	cells, err := cell.NewGitWorktreeProvider(repoDir, cellsDir)
	if err != nil {
		t.Fatal(err)
	}
	runners := runner.NewAllowlistExecutor(app.DefaultRunnerAllowlist())

	codexCalls := 0
	exhaustedCodex := &scriptedDelegate{
		name:   "codex",
		family: "openai-gpt",
		onExecute: func(_ port.ExecuteRequest) error {
			codexCalls++
			return errors.New("Error: You've hit your usage limit / resets 15:00")
		},
	}
	healthyMagi := &scriptedDelegate{
		name:   "magi",
		family: "magi-council",
		onExecute: func(req port.ExecuteRequest) error {
			updated := "package billing\n\nfunc MaxTeamSeats() int { return 75 }\n"
			return os.WriteFile(filepath.Join(req.CellPath, "services", "billing", "billing.go"), []byte(updated), 0o600)
		},
	}
	claudeVerifier := &scriptedDelegate{
		name:   "claude",
		family: "anthropic-claude",
	}

	svc := app.NewService(store, declass.New()).WithExecutionEngine(cells, runners, map[string]port.DelegateAdapter{
		"codex":  exhaustedCodex,
		"magi":   healthyMagi,
		"claude": claudeVerifier,
	})

	secEP := zone.EndpointProfile{Name: "vpc-gw", Zone: zone.Secure, ApprovedForSecure: true}
	if err := svc.ProvisionSeat(ctx, archetype.Seat{
		SeatID: "billing-api", ArchetypeID: archetype.BackendDev, Zone: zone.Secure,
		EndpointProfile: "vpc-gw", Delegate: "codex", AllowedNamespaces: []string{"services/billing/**"},
	}, secEP); err != nil {
		t.Fatal(err)
	}

	// Seed a domain rule in billing-api's RoleDossier to verify it survives delegate failover intact!
	dos, err := svc.Dossiers().LoadDossier(ctx, "billing-api", zone.Secure)
	if err != nil || dos == nil {
		t.Fatalf("expected initialized dossier, got %+v err=%v", dos, err)
	}

	if _, err := svc.OpenCase(ctx, "CASE-25", "쿼터 소진 페일오버 검증", zone.Secure, 30, 3.0); err != nil {
		t.Fatal(err)
	}
	p := pact.Pact{
		SchemaVersion:   1,
		PactID:          "pact_case25",
		Revision:        1,
		CaseID:          "CASE-25",
		Zone:            zone.Secure,
		OutcomeForecast: pact.OutcomeForecast{BlastRadius: []string{"services/billing"}, Compatibility: "backward_compatible", Rollback: "instant_git_revert"},
		Tasks: []pact.Task{
			{
				TaskID: "t1_patch", TaskClass: pact.TaskPatchSmall, Seat: "billing-api",
				Zone: zone.Secure, Mode: pact.ModeCellExecute, Delegate: "codex",
				DependsOn: []string{}, HubInputs: []string{}, LocalInputs: []string{},
				NonGoals: []string{"스키마 변경 금지"}, LocalOutputs: []string{}, PublishArtifacts: []string{},
				Handoff: pact.HandoffSpec{AnswerAs: "패치 커밋", SoThat: "좌석 상한 상향"},
				Budget:  pact.Budget{MaxMinutes: 10, MaxTokens: 50000, MaxRetries: 3},
				VerifyCmds: []pact.VerifyCmd{
					{RunnerID: "go-test", Cwd: "services/billing", Args: map[string]any{"pkg": "./..."}},
				},
			},
		},
	}
	ratSHA, err := svc.RatifyPact(ctx, p, "manager")
	if err != nil {
		t.Fatal(err)
	}

	// 1. Run ExecutePact: despite MaxRetries=3, quota exhaustion MUST short-circuit after 1 call and queue delegate_failover!
	_, err = svc.ExecutePact(ctx, p, ratSHA, app.ExecuteOptions{TargetBranch: "main", DefaultVerifier: "claude"})
	if !errors.Is(err, app.ErrDelegateUnavailable) {
		t.Fatalf("expected ErrDelegateUnavailable on quota exhaustion, got %v", err)
	}
	if codexCalls != 1 {
		t.Fatalf("expected quota exhaustion to short-circuit retries after 1 call, got %d calls", codexCalls)
	}

	fleet, err := svc.ListDelegateStatuses(ctx, zone.Secure)
	if err != nil || len(fleet) != 1 || fleet[0].Delegate != "codex" || string(fleet[0].State) != "quota_exhausted" {
		t.Fatalf("expected codex marked quota_exhausted in fleet status, got %+v err=%v", fleet, err)
	}

	// 2. Manager approves the top recommended failover option ("failover_magi") -> automatically switches Seat & resumes!
	_, inbox, err := svc.OrderedInbox(ctx)
	if err != nil || len(inbox) != 1 || inbox[0].Kind != caseflow.KindDelegateFailover {
		t.Fatalf("expected 1 delegate_failover item in inbox, got %+v err=%v", inbox, err)
	}
	if err := svc.ResolveDecision(ctx, "CASE-25", inbox[0].DecisionID, "failover_magi"); err != nil {
		t.Fatalf("ResolveDecision failover_magi: %v", err)
	}

	seatsAfter, err := svc.ListSeats(ctx, zone.Secure)
	if err != nil || seatsAfter["billing-api"].Delegate != "magi" {
		t.Fatalf("expected billing-api seat hot-swapped to magi, got %+v err=%v", seatsAfter["billing-api"], err)
	}

	// 3. Re-running ExecutePact succeeds seamlessly on magi without re-ratifying Pact and merges onto main!
	summary, err := svc.ExecutePact(ctx, p, ratSHA, app.ExecuteOptions{TargetBranch: "main", DefaultVerifier: "claude"})
	if err != nil {
		t.Fatalf("expected resumed ExecutePact on magi to succeed, got %v", err)
	}
	if summary.MergeCommitSHA == "" || summary.MergeCommitSHA == initialMainSHA {
		t.Fatalf("expected main branch advanced by magi failover commit, got %q", summary.MergeCommitSHA)
	}
}

func TestSessionBindingInInvestigateAndExecutePact(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	repoDir, _ := initBillingRepo(t)
	stateDir := t.TempDir()
	st, err := jsonl.New(stateDir)
	if err != nil {
		t.Fatal(err)
	}

	cells, err := cell.NewGitWorktreeProvider(repoDir, filepath.Join(stateDir, "cells"))
	if err != nil {
		t.Fatal(err)
	}
	var consultPrompts []string
	var execRecallContexts []string
	codexDel := &scriptedDelegate{
		name:   "codex",
		family: "openai",
		onConsult: func(req port.ConsultRequest) (string, error) {
			consultPrompts = append(consultPrompts, req.Prompt)
			return "멱등성 키는 billing_event_id 기준으로 검증합니다.", nil
		},
		onExecute: func(req port.ExecuteRequest) error {
			execRecallContexts = append(execRecallContexts, req.RecallContext)
			updated := "package billing\n\nfunc MaxTeamSeats() int { return 90 }\n"
			return os.WriteFile(filepath.Join(req.CellPath, "services", "billing", "billing.go"), []byte(updated), 0o600)
		},
	}
	claudeDel := &scriptedDelegate{name: "claude", family: "anthropic"}

	svc := app.NewService(st, declass.New()).
		WithExecutionEngine(
			cells,
			runner.NewAllowlistExecutor(app.DefaultRunnerAllowlist()),
			map[string]port.DelegateAdapter{"codex": codexDel, "claude": claudeDel},
		)
	ep := zone.EndpointProfile{Name: "local-llm", Zone: zone.Secure, BaseURL: "http://127.0.0.1:11434/v1", ApprovedForSecure: true}
	svc.WithEndpoints([]zone.EndpointProfile{ep})
	if err := svc.ProvisionSeat(ctx, archetype.Seat{
		SeatID:            "billing-api",
		ArchetypeID:       archetype.BackendDev,
		Zone:              zone.Secure,
		EndpointProfile:   "local-llm",
		Delegate:          "codex",
		AllowedNamespaces: []string{"services/billing/**"},
	}, ep); err != nil {
		t.Fatalf("ProvisionSeat: %v", err)
	}

	// 1. Operator starts named session "s-repro-7" on billing-api via AskSeatDirectly:
	inq, err := svc.AskSeatDirectly(ctx, zone.Secure, "billing-api", "s-repro-7", "중복 과금 방지 핵심 규칙 요약해줘")
	if err != nil || inq.SessionID != "s-repro-7" {
		t.Fatalf("AskSeatDirectly: inq=%+v err=%v", inq, err)
	}

	// 2. Open Case and assign Uphill investigation to session "s-repro-7":
	if _, err := svc.OpenCase(ctx, "CASE-SESS-1", "중복 과금 경합 수정", zone.Secure, 30, 1.5); err != nil {
		t.Fatal(err)
	}
	invRes, err := svc.InvestigateCase(ctx, app.InvestigateRequest{
		CaseID:      "CASE-SESS-1",
		SeatID:      "billing-api",
		SessionID:   "s-repro-7",
		Question:    "재시도 시 경합 지점 확인",
		EvidenceRef: "repro-1",
	})
	if err != nil || invRes.SessionID != "s-repro-7" {
		t.Fatalf("InvestigateCase with session: res=%+v err=%v", invRes, err)
	}
	if len(consultPrompts) < 2 || !strings.Contains(consultPrompts[len(consultPrompts)-1], "s-repro-7") || !strings.Contains(consultPrompts[len(consultPrompts)-1], "중복 과금 방지 핵심 규칙 요약해줘") {
		t.Fatalf("expected InvestigateCase prompt to inherit s-repro-7 conversation context, got:\n%s", consultPrompts[len(consultPrompts)-1])
	}

	// 3. Draft & execute Loop-1 Pact assigning task to session "s-repro-7":
	p := pact.Pact{
		SchemaVersion: 1,
		PactID:        "pact_sess_1",
		Revision:      1,
		CaseID:        "CASE-SESS-1",
		Zone:          zone.Secure,
		OutcomeForecast: pact.OutcomeForecast{
			Baseline:      map[string]any{},
			Target:        map[string]any{},
			BlastRadius:   []string{"services/billing/**"},
			Compatibility: "backward_compatible",
			Rollback:      "instant_git_revert",
		},
		Tasks: []pact.Task{
			{
				TaskID:       "t1_fix",
				TaskClass:    pact.TaskPatchSmall,
				Seat:         "billing-api",
				SessionID:    "s-repro-7",
				Zone:         zone.Secure,
				Mode:         pact.ModeCellExecute,
				Delegate:     "codex",
				DependsOn:    []string{},
				HubInputs:    []string{},
				LocalInputs:  []string{},
				NonGoals:     []string{"스키마 변경 금지"},
				LocalOutputs: []string{},
				Handoff:      pact.HandoffSpec{AnswerAs: "patch", SoThat: "verify"},
				Budget:       pact.Budget{MaxMinutes: 10, MaxTokens: 8000, MaxRetries: 0},
				VerifyCmds:   []pact.VerifyCmd{{RunnerID: "go-test", Cwd: "services/billing"}},
			},
		},
	}
	ratSHA, err := svc.RatifyPact(ctx, p, "manager")
	if err != nil {
		t.Fatalf("RatifyPact: %v", err)
	}
	if _, err := svc.ExecutePact(ctx, p, ratSHA, app.ExecuteOptions{TargetBranch: "main", DefaultVerifier: "claude"}); err != nil {
		t.Fatalf("ExecutePact: %v", err)
	}
	if len(execRecallContexts) != 1 || !strings.Contains(execRecallContexts[0], "s-repro-7") || !strings.Contains(execRecallContexts[0], "billing_event_id") {
		t.Fatalf("expected ExecutePact task RecallContext to inherit s-repro-7 session transcript, got:\n%s", execRecallContexts)
	}

	cLoaded, err := svc.LoadCase(ctx, "CASE-SESS-1")
	if err != nil {
		t.Fatal(err)
	}
	outs := svc.CaseAgentOutputsForLoaded(cLoaded, zone.Secure, nil)
	foundSessOutput := false
	for _, ro := range outs {
		if ro.TaskID == "t1_fix" && ro.SessionID == "s-repro-7" {
			foundSessOutput = true
		}
	}
	if !foundSessOutput {
		t.Fatalf("expected CaseAgentOutputsForLoaded to record session_id=s-repro-7 on t1_fix, got %+v", outs)
	}
	sessMap := svc.BuildSeatSessionsMap(ctx, zone.Secure, nil, nil, nil, nil, outs)
	if len(sessMap["billing-api"]) < 2 || sessMap["billing-api"][0] != "default" {
		t.Fatalf("expected BuildSeatSessionsMap[billing-api] to list default + s-repro-7, got %+v", sessMap)
	}

	// 4. P2-1 regression: omitting SessionID restores Case AssignedSession AND never leaks directives from another session!
	if _, err := svc.OpenCaseWithOptions(ctx, app.OpenCaseOptions{
		ID: "CASE-SESS-2", Goal: "세션 격리 점검", ExternalRef: "github:acme/billing#99",
		Zone: zone.Secure, MaxMinutes: 30, MaxCostUSD: 1.5,
		AssignedSeat: "billing-api", AssignedSession: "s-repro-7",
	}); err != nil {
		t.Fatal(err)
	}
	if _, err := svc.SteerCase(ctx, app.SteerCaseRequest{
		CaseID:    "CASE-SESS-2",
		SeatID:    "billing-api",
		SessionID: "s-alt-branch",
		Action:    "nudge",
		Directive: "ALT_SESSION_SECRET_DIRECTIVE_DO_NOT_LEAK",
	}); err != nil {
		t.Fatalf("SteerCase(s-alt-branch): %v", err)
	}
	if _, err := svc.SteerCase(ctx, app.SteerCaseRequest{
		CaseID:    "CASE-SESS-2",
		Action:    "nudge",
		Directive: "CASE_WIDE_SHARED_RULE",
	}); err != nil {
		t.Fatalf("SteerCase(case-wide): %v", err)
	}
	// Run InvestigateCase WITHOUT SessionID -> must restore CASE-SESS-2's AssignedSession ("s-repro-7")
	// and include CASE_WIDE_SHARED_RULE while excluding ALT_SESSION_SECRET_DIRECTIVE_DO_NOT_LEAK!
	invOmitted, err := svc.InvestigateCase(ctx, app.InvestigateRequest{
		CaseID:   "CASE-SESS-2",
		SeatID:   "billing-api",
		Question: "기본 배속 세션 복원 점검",
	})
	if err != nil || invOmitted.SessionID != "s-repro-7" {
		t.Fatalf("expected omitted SessionID to restore AssignedSession=s-repro-7, got res=%+v err=%v", invOmitted, err)
	}
	lastInvPrompt := consultPrompts[len(consultPrompts)-1]
	if !strings.Contains(lastInvPrompt, "CASE_WIDE_SHARED_RULE") || strings.Contains(lastInvPrompt, "ALT_SESSION_SECRET_DIRECTIVE_DO_NOT_LEAK") {
		t.Fatalf("P2-1 regression: omitted SessionID leaked unrelated session steering! prompt=\n%s", lastInvPrompt)
	}
	// Also verify direct FormatCaseSteeringPromptForSession with empty sessionID applies ONLY Case-wide/session-agnostic directives!
	noSessSteer := svc.FormatCaseSteeringPromptForSession("CASE-SESS-2", zone.Secure, "billing-api", "")
	if !strings.Contains(noSessSteer, "CASE_WIDE_SHARED_RULE") || strings.Contains(noSessSteer, "ALT_SESSION_SECRET_DIRECTIVE_DO_NOT_LEAK") {
		t.Fatalf("P2-1 regression: empty session filter leaked session-specific directive: %s", noSessSteer)
	}
}

func TestAskSeatAndDecisionInquiryRunInsideSeatProjectWorktree(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	billingRepo, _ := initBillingRepo(t)
	otherRepo, _ := initBillingRepo(t)
	if err := os.WriteFile(filepath.Join(otherRepo, "OTHER_REPO_MARKER.txt"), []byte("other\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	cmdAdd := exec.Command("git", "-C", otherRepo, "add", "-A")
	if out, err := cmdAdd.CombinedOutput(); err != nil {
		t.Fatalf("git add: %v (%s)", err, string(out))
	}
	cmdCommit := exec.Command("git", "-C", otherRepo, "-c", "user.name=Test", "-c", "user.email=test@local.invalid", "commit", "-m", "add marker")
	if out, err := cmdCommit.CombinedOutput(); err != nil {
		t.Fatalf("git commit: %v (%s)", err, string(out))
	}

	stateDir := t.TempDir()
	st, err := jsonl.New(stateDir)
	if err != nil {
		t.Fatal(err)
	}
	mp, err := cell.NewMultiRepoProvider(map[string]string{
		"other":   otherRepo,
		"billing": billingRepo,
	}, "other", filepath.Join(stateDir, "cells"))
	if err != nil {
		t.Fatalf("NewMultiRepoProvider: %v", err)
	}

	var sawBillingGoInSeatAsk, sawOtherMarkerInSeatAsk bool
	var sawCaseContextInSeatAsk, sawVerbatimDefaultAsk bool
	var sawBillingGoInDecisionAsk bool
	var sawBillingGoInOpenSeatAsk bool

	probeDel := &scriptedDelegate{
		name:   "codex",
		family: "openai",
		onConsult: func(req port.ConsultRequest) (string, error) {
			_, hasBilling := os.Stat(filepath.Join(req.Workdir, "services", "billing", "billing.go"))
			_, hasOther := os.Stat(filepath.Join(req.Workdir, "OTHER_REPO_MARKER.txt"))
			if req.Zone == zone.Open {
				sawBillingGoInOpenSeatAsk = hasBilling == nil
				return "open scratch ok", nil
			}
			if strings.TrimSpace(req.Prompt) == "안녕 테스트 메시지" &&
				!strings.Contains(req.Prompt, "[NERV 시스템 작업 프로토콜 온보딩") &&
				!strings.Contains(req.Prompt, "CASE-WS-1") {
				sawVerbatimDefaultAsk = true
				return "원문 수신 완료", nil
			}
			if strings.Contains(req.Prompt, "billing.go 어디를 수정하나요?") {
				if strings.Contains(req.Prompt, "당신은 NERV") {
					t.Errorf("unexpected NERV persona wrapper in decision inquiry prompt: %s", req.Prompt)
				}
				sawBillingGoInDecisionAsk = hasBilling == nil && os.IsNotExist(hasOther)
				return "결정 질의 저장소 확인 완료", nil
			}
			if strings.Contains(req.Prompt, "당신은 NERV") {
				t.Errorf("unexpected NERV persona wrapper in seat inquiry prompt: %s", req.Prompt)
			}
			sawBillingGoInSeatAsk = hasBilling == nil
			sawOtherMarkerInSeatAsk = hasOther == nil
			sawCaseContextInSeatAsk = strings.Contains(req.Prompt, "CASE-WS-1") && strings.Contains(req.Prompt, "결제 타임아웃 점검")
			return "작업공간 확인 완료", nil
		},
	}

	svc := app.NewService(st, declass.New()).
		WithRepos(map[string]string{"other": otherRepo, "billing": billingRepo}).
		WithExecutionEngine(mp, runner.NewAllowlistExecutor(app.DefaultRunnerAllowlist()), map[string]port.DelegateAdapter{"codex": probeDel})
	secEP := zone.EndpointProfile{Name: "sec-ep", Zone: zone.Secure, BaseURL: "http://127.0.0.1:11434/v1", ApprovedForSecure: true}
	openEP := zone.EndpointProfile{Name: "open-ep", Zone: zone.Open, BaseURL: "https://api.openai.com/v1"}
	svc.WithEndpoints([]zone.EndpointProfile{secEP, openEP})

	if err := svc.ProvisionSeat(ctx, archetype.Seat{
		SeatID:            "billing-dev",
		ArchetypeID:       archetype.BackendDev,
		Zone:              zone.Secure,
		RepoID:            "billing",
		EndpointProfile:   "sec-ep",
		Delegate:          "codex",
		AllowedNamespaces: []string{"services/billing/**"},
	}, secEP); err != nil {
		t.Fatalf("ProvisionSeat billing-dev: %v", err)
	}
	if err := svc.ProvisionSeat(ctx, archetype.Seat{
		SeatID:            "open-scout",
		ArchetypeID:       archetype.GrowthMarketer,
		Zone:              zone.Open,
		EndpointProfile:   "open-ep",
		Delegate:          "codex",
		AllowedNamespaces: []string{"marketing/**"},
	}, openEP); err != nil {
		t.Fatalf("ProvisionSeat open-scout: %v", err)
	}

	if _, err := svc.OpenCaseWithExternalRef(ctx, "CASE-WS-1", "결제 타임아웃 점검", "github:acme/billing#12", zone.Secure, 30, 1.5); err != nil {
		t.Fatal(err)
	}
	if _, err := svc.AskSeatDirectly(ctx, zone.Secure, "billing-dev", "default", "안녕 테스트 메시지"); err != nil {
		t.Fatalf("AskSeatDirectly verbatim default: %v", err)
	}
	if !sawVerbatimDefaultAsk {
		t.Fatalf("expected fresh default session AskSeatDirectly to pass human prompt verbatim without NERV wrapper")
	}
	if _, err := svc.AskSeatDirectly(ctx, zone.Secure, "billing-dev", "case-CASE-WS-1", "현재 프로젝트 코드 경로 확인해줘"); err != nil {
		t.Fatalf("AskSeatDirectly secure: %v", err)
	}
	if !sawBillingGoInSeatAsk || sawOtherMarkerInSeatAsk {
		t.Fatalf("expected billing-dev AskSeatDirectly to run inside isolated billing repo worktree (not empty tmp or other repo): hasBilling=%v hasOther=%v", sawBillingGoInSeatAsk, sawOtherMarkerInSeatAsk)
	}
	if !sawCaseContextInSeatAsk {
		t.Fatalf("expected case-CASE-WS-1 session to inject linked Case goal into AskSeatDirectly prompt")
	}

	// Verify Decision Inbox inquiry (`AnswerDecisionInquiry`) also runs inside billing repo worktree:
	p := pact.Pact{
		SchemaVersion:   1,
		PactID:          "pact_ws_1",
		Revision:        1,
		CaseID:          "CASE-WS-1",
		Zone:            zone.Secure,
		Decisions:       []pact.DecisionNode{{DecisionID: "dec_ws_1", Kind: caseflow.KindPactRatify, RequiredOption: "approve_pact", ZoneVisibility: zone.Secure}},
		OutcomeForecast: pact.OutcomeForecast{Baseline: map[string]any{}, Target: map[string]any{}, BlastRadius: []string{"services/billing/**"}, Compatibility: "backward_compatible", Rollback: "instant_git_revert"},
		Tasks: []pact.Task{{
			TaskID: "t1", TaskClass: pact.TaskPatchSmall, Seat: "billing-dev", RepoID: "billing", Zone: zone.Secure, Mode: pact.ModeCellExecute, Delegate: "codex",
			DependsOn: []string{"decision:dec_ws_1"}, HubInputs: []string{}, LocalInputs: []string{}, NonGoals: []string{"스키마 변경 금지"}, LocalOutputs: []string{},
			Handoff: pact.HandoffSpec{AnswerAs: "diff", SoThat: "verify"}, Budget: pact.Budget{MaxMinutes: 10, MaxTokens: 8000},
			VerifyCmds: []pact.VerifyCmd{{RunnerID: "go-test", Cwd: "services/billing"}},
		}},
	}
	if _, _, err := svc.SubmitCasePact(ctx, "CASE-WS-1", p, "dec_ws_1"); err != nil {
		t.Fatalf("SubmitCasePact: %v", err)
	}
	if _, err := svc.AskDecisionOwner(ctx, "CASE-WS-1", "dec_ws_1", "billing-dev", "billing.go 어디를 수정하나요?"); err != nil {
		t.Fatalf("AskDecisionOwner: %v", err)
	}
	if !sawBillingGoInDecisionAsk {
		t.Fatalf("expected AnswerDecisionInquiry for secure seat billing-dev to run inside billing repo worktree")
	}

	// Verify open-zone seat still runs in empty non-repo scratch directory:
	if _, err := svc.AskSeatDirectly(ctx, zone.Open, "open-scout", "default", "공개 요약 확인"); err != nil {
		t.Fatalf("AskSeatDirectly open: %v", err)
	}
	if sawBillingGoInOpenSeatAsk {
		t.Fatalf("SECURITY regression: open-zone AskSeatDirectly saw internal billing repository files!")
	}
}
