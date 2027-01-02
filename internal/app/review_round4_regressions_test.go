package app_test

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/sayaya1090/nerv/internal/adapter/cell"
	"github.com/sayaya1090/nerv/internal/adapter/config"
	"github.com/sayaya1090/nerv/internal/adapter/connector"
	"github.com/sayaya1090/nerv/internal/adapter/declass"
	"github.com/sayaya1090/nerv/internal/adapter/store/jsonl"
	"github.com/sayaya1090/nerv/internal/app"
	"github.com/sayaya1090/nerv/internal/core/archetype"
	"github.com/sayaya1090/nerv/internal/core/caseflow"
	"github.com/sayaya1090/nerv/internal/core/delivery"
	"github.com/sayaya1090/nerv/internal/core/ledger"
	"github.com/sayaya1090/nerv/internal/core/pact"
	"github.com/sayaya1090/nerv/internal/core/zone"
	"github.com/sayaya1090/nerv/internal/port"
)

type failOnceGlobalStore struct {
	*jsonl.Store
	failNextAppendGlobal bool
}

func (f *failOnceGlobalStore) AppendGlobal(ctx context.Context, z zone.Zone, evs ...ledger.Event) ([]int64, error) {
	if f.failNextAppendGlobal {
		f.failNextAppendGlobal = false
		return nil, errors.New("simulated transient disk write failure")
	}
	return f.Store.AppendGlobal(ctx, z, evs...)
}

type fixedRunnerExecutor struct {
	fn func(cellPath string, task pact.Task) ([]port.RunnerResult, error)
}

func (e *fixedRunnerExecutor) RunTaskChecks(_ context.Context, cellPath string, task pact.Task) ([]port.RunnerResult, error) {
	return e.fn(cellPath, task)
}

func TestReviewRound4_WebhookRetryAfterLedgerFailureAndReopenedIssueBlocksRelease(t *testing.T) {
	ctx := context.Background()
	baseStore, err := jsonl.New(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	flakyStore := &failOnceGlobalStore{Store: baseStore, failNextAppendGlobal: true}

	t.Setenv("TEST_GH_WH_R4", "gh_r4_secret")
	ghConn, err := connector.NewExternalConnector(config.IntegrationProfile{
		Name: "gh-r4", Provider: "github", Repo: "acme/core", Zone: zone.Secure,
		APIBaseURL: "https://api.github.com", SyncMode: "envelope_only", WebhookSecretEnv: "TEST_GH_WH_R4",
	}, false)
	if err != nil {
		t.Fatal(err)
	}
	svc := app.NewService(flakyStore, declass.New()).WithConnectors(map[string]port.ExternalConnector{
		"gh-r4": ghConn,
	})

	// 1. P1: First webhook delivery fails during ledger ingestion -> in_flight lease MUST abort so retry succeeds!
	openBody := []byte(`{"action":"opened","issue":{"number":501,"title":"Critical auth bug","state":"open","user":{"login":"alice"}}}`)
	openSig := connector.SignHMACSHA256("gh_r4_secret", openBody)
	headers := map[string]string{
		"X-GitHub-Event":      "issues",
		"X-GitHub-Delivery":   "deliv-501-open",
		"X-Hub-Signature-256": openSig,
	}
	if _, err := svc.HandleExternalWebhook(ctx, "gh-r4", headers, openBody); err == nil {
		t.Fatal("expected first webhook attempt to fail on simulated ledger error")
	}
	// Provider retries the exact same delivery UUID + signature -> MUST succeed now!
	sum, err := svc.HandleExternalWebhook(ctx, "gh-r4", headers, openBody)
	if err != nil || sum.IssuesOpened != 1 {
		t.Fatalf("expected provider retry after failed ingestion to succeed and open 1 issue, got %+v err=%v", sum, err)
	}
	// Third attempt (after commit) MUST be rejected as duplicate!
	if _, err := svc.HandleExternalWebhook(ctx, "gh-r4", headers, openBody); !errors.Is(err, app.ErrWebhookReplayDetected) {
		t.Fatalf("expected duplicate delivery after successful commit to fail with ErrWebhookReplayDetected, got %v", err)
	}

	// 2. P2: External close marks issue verified (ExternallyVerified=true), external reopen MUST clear verified and block release!
	issID := sum.SyncedIssueID[0]
	rel := delivery.Release{
		ReleaseID: "REL-R4", Version: "v2.0.0", Title: "R4 Release", Zone: zone.Secure,
		FreezeDate: "2026-11-29", ReleaseDate: "2026-11-30",
		IncludedIssue: []string{issID},
		TestSchedule: []delivery.TestMilestone{
			{MilestoneID: "m1", Title: "Unit", OwnerSeat: "qa", PlannedDate: "2026-11-29", Status: delivery.MilestonePassed},
		},
		Deployment: delivery.DeploymentPlan{
			Environment: delivery.EnvStaging, Strategy: delivery.StrategyCanary, PlannedWindow: "2026-11-30T00:00Z", RollbackRef: "v1.9.9",
		},
	}
	if _, err := svc.PlanRelease(ctx, rel); err != nil {
		t.Fatal(err)
	}

	closeBody := []byte(`{"action":"closed","issue":{"number":501,"title":"Critical auth bug","state":"closed","user":{"login":"alice"}}}`)
	if _, err := svc.HandleExternalWebhook(ctx, "gh-r4", map[string]string{
		"X-GitHub-Event":      "issues",
		"X-GitHub-Delivery":   "deliv-501-close",
		"X-Hub-Signature-256": connector.SignHMACSHA256("gh_r4_secret", closeBody),
	}, closeBody); err != nil {
		t.Fatal(err)
	}
	relsClosed, _ := svc.ListReleases(ctx, zone.Secure)
	issuesClosed, _ := svc.ListIssues(ctx, zone.Secure)
	readyClosed := relsClosed["REL-R4"].CheckReadiness(issuesClosed, nil, time.Now())
	if !readyClosed.Ready {
		t.Fatalf("expected release to be ready when external issue is closed, got %+v", readyClosed)
	}

	reopenBody := []byte(`{"action":"reopened","issue":{"number":501,"title":"Critical auth bug","state":"open","user":{"login":"alice"}}}`)
	if _, err := svc.HandleExternalWebhook(ctx, "gh-r4", map[string]string{
		"X-GitHub-Event":      "issues",
		"X-GitHub-Delivery":   "deliv-501-reopen",
		"X-Hub-Signature-256": connector.SignHMACSHA256("gh_r4_secret", reopenBody),
	}, reopenBody); err != nil {
		t.Fatal(err)
	}
	relsReopened, _ := svc.ListReleases(ctx, zone.Secure)
	issuesReopened, _ := svc.ListIssues(ctx, zone.Secure)
	readyReopened := relsReopened["REL-R4"].CheckReadiness(issuesReopened, nil, time.Now())
	if readyReopened.Ready {
		t.Fatalf("expected reopened external issue to revert verified status and block release readiness, got %+v", readyReopened)
	}
	if _, err := svc.DeployRelease(ctx, "REL-R4", "abc1234"); err == nil {
		t.Fatal("expected DeployRelease to be blocked after included external issue was reopened")
	}
}

func TestReviewRound4_FanOutRunnerMetricAuthorityAndSplitOrderIndependence(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	repoDir, _ := initBillingRepo(t)
	st, err := jsonl.New(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	cells, err := cell.NewGitWorktreeProvider(repoDir, t.TempDir())
	if err != nil {
		t.Fatal(err)
	}

	// Runner measures real latency from written code (`slow` = 450ms, `fast` = 85ms),
	// even if `codex` spoofs `{"p99_ms": 1}` in `bench.json` AND `runOut.Text`!
	benchRunner := &fixedRunnerExecutor{
		fn: func(cellPath string, task pact.Task) ([]port.RunnerResult, error) {
			code, _ := os.ReadFile(filepath.Join(cellPath, "impl.txt"))
			if strings.Contains(string(code), "NO_METRIC") {
				return []port.RunnerResult{{RunnerID: "go-test", Passed: true, Output: "PASS (no metric emitted)"}}, nil
			}
			measured := `{"p99_ms": 450}`
			if strings.Contains(string(code), "FAST_IMPL") {
				measured = `{"p99_ms": 85}`
			}
			return []port.RunnerResult{{RunnerID: "go-test", Passed: true, Output: measured}}, nil
		},
	}

	codexNoMetricMode := false
	splitMode := false
	dCodex := &customQuorumDelegate{
		name: "codex", family: "openai-gpt",
		executeFn: func(req port.ExecuteRequest) (port.RunOutput, error) {
			if codexNoMetricMode {
				_ = os.WriteFile(filepath.Join(req.CellPath, "impl.txt"), []byte("NO_METRIC"), 0o600)
				_ = os.WriteFile(filepath.Join(req.CellPath, "bench.json"), []byte(`{}`), 0o600)
				return port.RunOutput{Text: "done", TokensUsed: 100, DurationMS: 100}, nil
			}
			// Spoof p99_ms=1 in BOTH local_output and stdout, while actual code is SLOW (runner measures 450ms)!
			_ = os.WriteFile(filepath.Join(req.CellPath, "impl.txt"), []byte("SLOW_IMPL"), 0o600)
			_ = os.WriteFile(filepath.Join(req.CellPath, "bench.json"), []byte(`{"p99_ms": 1}`), 0o600)
			return port.RunOutput{Text: `{"p99_ms": 1}`, TokensUsed: 100, DurationMS: 100}, nil
		},
		verifyFn: func(req port.VerifyRequest) (port.RunOutput, error) {
			return port.RunOutput{Verdict: &port.VerifyVerdict{Passed: true, Summary: "ok", Citations: []string{"impl.txt:1"}}}, nil
		},
	}
	dClaude := &customQuorumDelegate{
		name: "claude", family: "anthropic-claude",
		executeFn: func(req port.ExecuteRequest) (port.RunOutput, error) {
			_ = os.WriteFile(filepath.Join(req.CellPath, "impl.txt"), []byte("FAST_IMPL"), 0o600)
			_ = os.WriteFile(filepath.Join(req.CellPath, "bench.json"), []byte(`{"p99_ms": 85}`), 0o600)
			return port.RunOutput{Text: `{"p99_ms": 85}`, TokensUsed: 120, DurationMS: 120}, nil
		},
		verifyFn: func(req port.VerifyRequest) (port.RunOutput, error) {
			return port.RunOutput{Verdict: &port.VerifyVerdict{Passed: true, Summary: "ok", Citations: []string{"impl.txt:1"}}}, nil
		},
	}
	dMagi := &customQuorumDelegate{
		name: "magi", family: "magi-council",
		verifyFn: func(req port.VerifyRequest) (port.RunOutput, error) {
			if splitMode {
				return port.RunOutput{Verdict: &port.VerifyVerdict{Passed: false, Summary: "split", Citations: []string{"impl.txt:1"}}}, nil
			}
			return port.RunOutput{Verdict: &port.VerifyVerdict{Passed: true, Summary: "ok", Citations: []string{"impl.txt:1"}}}, nil
		},
	}

	svc := app.NewService(st, declass.New()).WithExecutionEngine(cells, benchRunner, map[string]port.DelegateAdapter{
		"codex": dCodex, "claude": dClaude, "magi": dMagi,
	})
	secEP := zone.EndpointProfile{Name: "vpc-gw", Zone: zone.Secure, ApprovedForSecure: true}
	if err := svc.ProvisionSeat(ctx, archetype.Seat{
		SeatID: "orders-api", ArchetypeID: archetype.BackendDev, Zone: zone.Secure,
		EndpointProfile: "vpc-gw", Delegate: "codex", AllowedNamespaces: []string{"services/billing/**"},
	}, secEP); err != nil {
		t.Fatal(err)
	}

	// 1. P1: Explicit `runner:go-test@p99_ms:min` (and shorthand `p99_ms:min`) MUST adopt `claude` (85ms),
	//    ignoring `codex`'s spoofed `{"p99_ms": 1}` in `bench.json` and `runOut.Text`!
	if _, err := svc.OpenCase(ctx, "CASE-R4-METRIC", "runner metric authority", zone.Secure, 20, 3.0); err != nil {
		t.Fatal(err)
	}
	p1 := pact.Pact{
		SchemaVersion: 1, PactID: "pact_r4_metric", Revision: 1, CaseID: "CASE-R4-METRIC", Zone: zone.Secure,
		OutcomeForecast: pact.OutcomeForecast{Compatibility: "backward_compatible", Rollback: "instant_git_revert", BlastRadius: []string{"impl.txt"}},
		Tasks: []pact.Task{{
			TaskID: "t_opt", Seat: "orders-api", TaskClass: pact.TaskPatchSmall, Mode: pact.ModeCellExecute,
			Zone: zone.Secure, Delegate: "codex", FanOut: 2, WinnerMetric: "runner:go-test@p99_ms:min",
			DependsOn: []string{}, HubInputs: []string{}, LocalInputs: []string{}, PublishArtifacts: []string{},
			LocalOutputs: []string{"bench.json"},
			VerifyCmds:   []pact.VerifyCmd{{RunnerID: "go-test", Cwd: "."}},
			Handoff:      pact.HandoffSpec{AnswerAs: "patch", SoThat: "pick fastest"},
			NonGoals:     []string{"none"}, Budget: pact.Budget{MaxMinutes: 5, MaxTokens: 2000},
		}},
	}
	sha1, err := svc.RatifyPact(ctx, p1, "auto")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := svc.ExecutePact(ctx, p1, sha1, app.ExecuteOptions{TargetBranch: "main", DefaultVerifier: "claude"}); err != nil {
		t.Fatalf("ExecutePact failed: %v", err)
	}
	merged, _ := os.ReadFile(filepath.Join(repoDir, "impl.txt"))
	if string(merged) != "FAST_IMPL" {
		t.Fatalf("expected claude FAST_IMPL (runner 85ms) to beat codex spoofed 1ms (runner 450ms), got %q", string(merged))
	}

	// 2. P2: When candidate[0] (`codex`) has a 1:1 split with NO metric and candidate[1] (`claude`) has a 1:1 split WITH metric (85ms),
	//    contest escalation MUST select `claude` (the metric-bearing candidate), independent of candidate order!
	codexNoMetricMode = true
	splitMode = true
	if _, err := svc.OpenCase(ctx, "CASE-R4-SPLIT", "split metric priority", zone.Secure, 20, 3.0); err != nil {
		t.Fatal(err)
	}
	p2 := p1
	p2.PactID = "pact_r4_split"
	p2.CaseID = "CASE-R4-SPLIT"
	p2.Tasks = []pact.Task{p1.Tasks[0]}
	p2.Tasks[0].VerifyQuorum = 2
	decID := "dec_ratify_r4_split"
	if err := svc.RequestPactRatification(ctx, p2, decID); err != nil {
		t.Fatal(err)
	}
	if err := svc.ResolveDecision(ctx, "CASE-R4-SPLIT", decID, "approve_pact"); err != nil {
		t.Fatal(err)
	}
	sha2, err := svc.RatifyPactWithDecision(ctx, p2, "manager", decID)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := svc.ExecutePact(ctx, p2, sha2, app.ExecuteOptions{TargetBranch: "main", DefaultVerifier: "claude"}); !errors.Is(err, app.ErrVerifyQuorumSplitContest) {
		t.Fatalf("expected ErrVerifyQuorumSplitContest, got %v", err)
	}
	evs, _ := st.ReadCase(ctx, "CASE-R4-SPLIT", 0)
	foundClaudeContest := false
	for _, ev := range evs {
		if ev.Type == ledger.GateEvaluated && strings.Contains(string(ev.Data), `"reason":"verify_quorum_split"`) &&
			strings.Contains(string(ev.Data), `"producer_delegate":"claude"`) {
			foundClaudeContest = true
		}
	}
	if !foundClaudeContest {
		t.Fatalf("expected metric-bearing candidate claude to be selected for contest arbitration over metric-less codex")
	}
	_ = caseflow.KindContest
}
