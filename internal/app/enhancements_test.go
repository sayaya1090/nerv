package app_test

import (
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/sayaya1090/nerv/internal/adapter/cell"
	"github.com/sayaya1090/nerv/internal/adapter/declass"
	"github.com/sayaya1090/nerv/internal/adapter/runner"
	"github.com/sayaya1090/nerv/internal/adapter/store/jsonl"
	"github.com/sayaya1090/nerv/internal/app"
	"github.com/sayaya1090/nerv/internal/core/archetype"
	"github.com/sayaya1090/nerv/internal/core/caseflow"
	"github.com/sayaya1090/nerv/internal/core/dossier"
	"github.com/sayaya1090/nerv/internal/core/pact"
	"github.com/sayaya1090/nerv/internal/core/zone"
	"github.com/sayaya1090/nerv/internal/port"
)

func TestCheckpointResumeParallelWavesAndVerifierAutoRotation(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	ordersRepo, _ := initBillingRepo(t)
	paymentsRepo, _ := initBillingRepo(t)
	stateDir := t.TempDir()
	cellsDir := t.TempDir()

	store, err := jsonl.New(stateDir)
	if err != nil {
		t.Fatal(err)
	}
	multiCells, err := cell.NewMultiRepoProvider(map[string]string{
		"orders":   ordersRepo,
		"payments": paymentsRepo,
	}, "orders", cellsDir)
	if err != nil {
		t.Fatal(err)
	}
	// Exercise the generated billing modules in both verification and integration
	// cells without requiring a nested OS sandbox for this checkpoint test.
	runners := &fixedRunnerExecutor{fn: func(dir string, task pact.Task) ([]port.RunnerResult, error) {
		if len(task.VerifyCmds) != 1 {
			return nil, fmt.Errorf("%s: expected one billing check", task.TaskID)
		}
		check := task.VerifyCmds[0]
		if check.RunnerID != "go-test" || check.Cwd != "services/billing" || check.Args["pkg"] != "./..." || len(check.Args) != 1 {
			return nil, fmt.Errorf("unexpected billing check: %+v", check)
		}
		cmd := exec.CommandContext(ctx, "go", "test", "-count=1", "./...")
		cmd.Dir = filepath.Join(dir, check.Cwd)
		cmd.Env = append(cmd.Environ(), "GOWORK=off", "GOPROXY=off", "GOFLAGS=-buildvcs=false")
		out, err := cmd.CombinedOutput()
		if err != nil {
			t.Errorf("%s billing check: %v\n%s", task.TaskID, err, out)
			return nil, err
		}
		return []port.RunnerResult{{RunnerID: check.RunnerID, Cwd: check.Cwd, Passed: true, Output: string(out)}}, nil
	}}

	var t1Runs atomic.Int32
	var t2Runs atomic.Int32

	codexDel := &scriptedDelegate{
		name:   "codex",
		family: "openai-gpt",
		onExecute: func(req port.ExecuteRequest) error {
			if req.Task.TaskID == "t1_orders" {
				t1Runs.Add(1)
				return os.WriteFile(filepath.Join(req.CellPath, "services", "billing", "billing.go"),
					[]byte("package billing\n\nfunc MaxTeamSeats() int { return 60 }\n"), 0o600)
			}
			// t2_payments fails with quota exhaustion on first run!
			if t2Runs.Add(1) == 1 {
				return errors.New("You've hit your usage limit / resets 16:00")
			}
			return nil
		},
	}
	// Failover target is "claude" (anthropic-claude) — same family as DefaultVerifier ("claude")!
	// Coordinator MUST auto-rotate verifier for t2_payments to "agy" (google-gemini)!
	claudeDel := &scriptedDelegate{
		name:   "claude",
		family: "anthropic-claude",
		onExecute: func(req port.ExecuteRequest) error {
			return os.WriteFile(filepath.Join(req.CellPath, "services", "billing", "billing.go"),
				[]byte("package billing\n\nfunc MaxTeamSeats() int { return 80 }\n"), 0o600)
		},
	}
	agyDel := &scriptedDelegate{
		name:   "agy",
		family: "google-gemini",
	}

	svc := app.NewService(store, declass.New()).WithExecutionEngine(multiCells, runners, map[string]port.DelegateAdapter{
		"codex":  codexDel,
		"claude": claudeDel,
		"agy":    agyDel,
	})

	secEP := zone.EndpointProfile{Name: "vpc", Zone: zone.Secure, ApprovedForSecure: true}
	if err := svc.ProvisionSeat(ctx, archetype.Seat{
		SeatID: "orders-api", ArchetypeID: archetype.BackendDev, Zone: zone.Secure, RepoID: "orders",
		EndpointProfile: "vpc", Delegate: "codex", AllowedNamespaces: []string{"services/orders/**"},
	}, secEP); err != nil {
		t.Fatal(err)
	}
	if err := svc.ProvisionSeat(ctx, archetype.Seat{
		SeatID: "payments-api", ArchetypeID: archetype.BackendDev, Zone: zone.Secure, RepoID: "payments",
		EndpointProfile: "vpc", Delegate: "codex", AllowedNamespaces: []string{"services/payments/**"},
	}, secEP); err != nil {
		t.Fatal(err)
	}

	if _, err := svc.OpenCase(ctx, "CASE-40", "Polyrepo 체크포인트 복구 및 검증기 자동 교차 검증", zone.Secure, 45, 5.0); err != nil {
		t.Fatal(err)
	}
	p := pact.Pact{
		SchemaVersion:   1,
		PactID:          "pact_case40",
		Revision:        1,
		CaseID:          "CASE-40",
		Zone:            zone.Secure,
		OutcomeForecast: pact.OutcomeForecast{BlastRadius: []string{"orders", "payments"}, Compatibility: "backward_compatible", Rollback: "instant_git_revert"},
		Tasks: []pact.Task{
			{
				TaskID: "t1_orders", TaskClass: pact.TaskPatchSmall, Seat: "orders-api",
				Zone: zone.Secure, RepoID: "orders", Mode: pact.ModeCellExecute, Delegate: "codex",
				DependsOn: []string{}, HubInputs: []string{}, LocalInputs: []string{},
				NonGoals: []string{"API 불변"}, LocalOutputs: []string{}, PublishArtifacts: []string{},
				Handoff: pact.HandoffSpec{AnswerAs: "orders 커밋", SoThat: "한도 반영"},
				Budget:  pact.Budget{MaxMinutes: 10, MaxTokens: 30000},
				VerifyCmds: []pact.VerifyCmd{
					{RunnerID: "go-test", Cwd: "services/billing", Args: map[string]any{"pkg": "./..."}},
				},
			},
			{
				TaskID: "t2_payments", TaskClass: pact.TaskPatchSmall, Seat: "payments-api",
				Zone: zone.Secure, RepoID: "payments", Mode: pact.ModeCellExecute, Delegate: "codex",
				DependsOn: []string{"task:t1_orders"}, HubInputs: []string{}, LocalInputs: []string{},
				NonGoals: []string{"API 불변"}, LocalOutputs: []string{}, PublishArtifacts: []string{},
				Handoff: pact.HandoffSpec{AnswerAs: "payments 커밋", SoThat: "결제 연동"},
				Budget:  pact.Budget{MaxMinutes: 10, MaxTokens: 30000},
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

	// 1st run: t1_orders passes & checkpoints; t2_payments hits quota exhaustion -> ErrDelegateUnavailable.
	_, err = svc.ExecutePact(ctx, p, ratSHA, app.ExecuteOptions{
		TargetBranch:     "main",
		DefaultVerifier:  "claude",
		MaxParallelCells: 2,
	})
	if !errors.Is(err, app.ErrDelegateUnavailable) {
		t.Fatalf("expected ErrDelegateUnavailable on t2 quota exhaustion, got %v", err)
	}
	if t1Runs.Load() != 1 {
		t.Fatalf("expected t1_orders to have run once, got %d", t1Runs.Load())
	}
	if t2Runs.Load() != 1 {
		t.Fatalf("expected one t2_payments quota failure, got %d attempts", t2Runs.Load())
	}

	// Run aggressive `git gc --prune=now` on ordersRepo between runs to prove `refs/nerv/checkpoints/*`
	// keeps t1_orders's HeadSHA reachable even after WorkCell cleanup and garbage collection!
	gcCmd := exec.Command("git", "gc", "--prune=now")
	gcCmd.Dir = ordersRepo
	if out, gcErr := gcCmd.CombinedOutput(); gcErr != nil {
		t.Fatalf("git gc --prune=now failed: %v (%s)", gcErr, string(out))
	}

	// Failover payments-api onto "claude" (which collides with DefaultVerifier="claude"!).
	_, inbox, _ := svc.OrderedInbox(ctx)
	if len(inbox) != 1 {
		t.Fatalf("expected 1 failover decision, got %+v", inbox)
	}
	if err := svc.ResolveDecision(ctx, "CASE-40", inbox[0].DecisionID, "failover_claude"); err != nil {
		t.Fatal(err)
	}

	// 2nd run: t1_orders MUST be skipped via checkpoint (t1Runs stays 1!), t2_payments runs on "claude"
	// with verifier auto-rotated to "agy", and BOTH repositories ("orders" & "payments") advance cleanly!
	summary, err := svc.ExecutePact(ctx, p, ratSHA, app.ExecuteOptions{
		TargetBranch:     "main",
		DefaultVerifier:  "claude",
		MaxParallelCells: 2,
	})
	if err != nil {
		t.Fatalf("resumed ExecutePact failed: %v", err)
	}
	if t1Runs.Load() != 1 {
		t.Fatalf("checkpoint resume failed: t1_orders re-executed (%d runs, want 1)", t1Runs.Load())
	}
	if len(summary.ResumedTasks) != 1 || summary.ResumedTasks[0] != "t1_orders" {
		t.Fatalf("expected ResumedTasks=[t1_orders], got %+v", summary.ResumedTasks)
	}
	if summary.VerifierRotations["t2_payments"] != "agy" {
		t.Fatalf("expected t2_payments verifier auto-rotated to cross-model 'agy', got %+v", summary.VerifierRotations)
	}
	if summary.MergeCommitsByRepo["orders"] == "" || summary.MergeCommitsByRepo["payments"] == "" {
		t.Fatalf("expected both polyrepo branches advanced, got %+v", summary.MergeCommitsByRepo)
	}
}

func TestCaseRecordsStayOutOfHarnessMemory(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	repoDir, _ := initBillingRepo(t)
	store, err := jsonl.New(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	cells, err := cell.NewGitWorktreeProvider(repoDir, t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	runners := runner.NewAllowlistExecutor(app.DefaultRunnerAllowlist())

	var lastConsultPrompt string
	codexDel := &scriptedDelegate{
		name:   "codex",
		family: "openai-gpt",
		onConsult: func(req port.ConsultRequest) (string, error) {
			lastConsultPrompt = req.Prompt
			return "root cause identified in billing seat check", nil
		},
		onExecute: func(req port.ExecuteRequest) error {
			return os.WriteFile(filepath.Join(req.CellPath, "services", "billing", "billing.go"),
				[]byte(fmt.Sprintf("package billing\n\nfunc MaxTeamSeats() int { return %d }\n", 50+len(req.RunID))), 0o600)
		},
	}
	claudeVerifier := &scriptedDelegate{name: "claude", family: "anthropic-claude"}

	svc := app.NewService(store, declass.New()).WithExecutionEngine(cells, runners, map[string]port.DelegateAdapter{
		"codex":  codexDel,
		"claude": claudeVerifier,
	})
	secEP := zone.EndpointProfile{Name: "vpc", Zone: zone.Secure, ApprovedForSecure: true}
	if err := svc.ProvisionSeat(ctx, archetype.Seat{
		SeatID: "billing-api", ArchetypeID: archetype.BackendDev, Zone: zone.Secure,
		EndpointProfile: "vpc", Delegate: "codex", AllowedNamespaces: []string{"services/billing/**"},
	}, secEP); err != nil {
		t.Fatal(err)
	}

	// Seed a pinned operator correction that should stay in the operator record.
	dos, err := svc.Dossiers().LoadDossier(ctx, "billing-api", zone.Secure)
	if err != nil {
		t.Fatal(err)
	}
	if err := dos.AddCorrection(dossier.Correction{
		ID: "corr_1", Pinned: true, SourceZone: zone.Secure, FromDecision: "dec_1", Rule: "결제 금액 연산에는 float64 사용 금지",
	}, false); err != nil {
		t.Fatal(err)
	}
	if err := svc.Dossiers().SaveDossier(ctx, dos); err != nil {
		t.Fatal(err)
	}

	if _, err := svc.OpenCase(ctx, "CASE-50", "결제 정밀도 조사", zone.Secure, 2, 1.0); err != nil {
		t.Fatal(err)
	}
	invRes, err := svc.InvestigateCase(ctx, app.InvestigateRequest{
		CaseID:   "CASE-50",
		SeatID:   "billing-api",
		Question: "좌석 단가 반올림 원인 확인",
	})
	if err != nil {
		t.Fatalf("InvestigateCase: %v", err)
	}
	if invRes.RecalledTokens != 0 || strings.Contains(lastConsultPrompt, "float64") || invRes.ResultingHillState != caseflow.AtRisk {
		t.Fatalf("expected no dossier injection and 50%% budget spend without evidence to trigger AtRisk, got %+v", invRes)
	}
	if lastConsultPrompt == "" {
		t.Fatal("expected Consult prompt to be captured")
	}

	// Complete 5 verified cases on billing-api -> post-case Reflection accumulates 5 episodes without automatic promotion.
	for i := 1; i <= 5; i++ {
		cid := fmt.Sprintf("CASE-6%d", i)
		if _, err := svc.OpenCase(ctx, cid, "반복 패치 숙성 검증", zone.Secure, 30, 3.0); err != nil {
			t.Fatal(err)
		}
		p := pact.Pact{
			SchemaVersion:   1,
			PactID:          "pact_" + cid,
			Revision:        1,
			CaseID:          cid,
			Zone:            zone.Secure,
			OutcomeForecast: pact.OutcomeForecast{BlastRadius: []string{"services/billing"}, Compatibility: "internal", Rollback: "instant_git_revert"},
			Tasks: []pact.Task{{
				TaskID: "t1", TaskClass: pact.TaskPatchSmall, Seat: "billing-api",
				Zone: zone.Secure, Mode: pact.ModeCellExecute, Delegate: "codex",
				DependsOn: []string{}, HubInputs: []string{}, LocalInputs: []string{},
				NonGoals: []string{"스키마 불변"}, LocalOutputs: []string{}, PublishArtifacts: []string{},
				Handoff:    pact.HandoffSpec{AnswerAs: "단위 테스트 포함 패치", SoThat: "안정성 확보"},
				Budget:     pact.Budget{MaxMinutes: 5, MaxTokens: 10000},
				VerifyCmds: []pact.VerifyCmd{{RunnerID: "go-test", Cwd: "services/billing", Args: map[string]any{"pkg": "./..."}}},
			}},
		}
		sha, err := svc.RatifyPact(ctx, p, "manager")
		if err != nil {
			t.Fatal(err)
		}
		if _, err := svc.ExecutePact(ctx, p, sha, app.ExecuteOptions{TargetBranch: "main", DefaultVerifier: "claude"}); err != nil {
			t.Fatalf("case %s ExecutePact: %v", cid, err)
		}
	}

	matured, err := svc.Dossiers().LoadDossier(ctx, "billing-api", zone.Secure)
	if err != nil {
		t.Fatal(err)
	}
	if matured.Maturity.CompletedCases != 5 || matured.DreamRevision != 0 || len(matured.SemanticPrinciples) != 0 || len(matured.EpisodicBuffer) != 5 {
		t.Fatalf("expected 5 completed cases to retain records without promoting principles, got %+v", matured)
	}
}
