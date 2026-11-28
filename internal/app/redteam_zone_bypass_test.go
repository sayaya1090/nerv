package app_test

import (
	"context"
	"encoding/json"
	"errors"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"testing"

	"github.com/sayaya1090/nerv/internal/adapter/cell"
	"github.com/sayaya1090/nerv/internal/adapter/declass"
	"github.com/sayaya1090/nerv/internal/adapter/delegate"
	"github.com/sayaya1090/nerv/internal/adapter/runner"
	"github.com/sayaya1090/nerv/internal/adapter/store/jsonl"
	"github.com/sayaya1090/nerv/internal/adapter/web"
	"github.com/sayaya1090/nerv/internal/app"
	"github.com/sayaya1090/nerv/internal/core/archetype"
	"github.com/sayaya1090/nerv/internal/core/delivery"
	"github.com/sayaya1090/nerv/internal/core/ledger"
	"github.com/sayaya1090/nerv/internal/core/pact"
	"github.com/sayaya1090/nerv/internal/core/zone"
	"github.com/sayaya1090/nerv/internal/port"
)

// TestRedTeamOpenZoneBypassAndStateAtomicity codifies automated adversarial attacks ("Zone Red-Team Suite")
// plus concurrency/atomicity checks across Declassification, CAS Deploy, Waive Revocation, GateChecking Resume,
// Single-Repo explicit repo_id rejection, and 2PC Polyrepo Rollback!
func TestRedTeamOpenZoneBypassAndStateAtomicity(t *testing.T) {
	ctx := context.Background()
	ordersRepo, ordersInitSHA := initBillingRepo(t)
	paymentsRepo, _ := initBillingRepo(t)
	stateDir := t.TempDir()

	st, err := jsonl.New(stateDir)
	if err != nil {
		t.Fatal(err)
	}
	singleCells, err := cell.NewGitWorktreeProvider(ordersRepo, t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	runners := runner.NewAllowlistExecutor(app.DefaultRunnerAllowlist())
	svc := app.NewService(st, declass.New()).WithExecutionEngine(singleCells, runners, map[string]port.DelegateAdapter{
		"codex":  &scriptedDelegate{name: "codex", family: "openai-gpt"},
		"claude": &scriptedDelegate{name: "claude", family: "anthropic-claude"},
	})

	secEP := zone.EndpointProfile{Name: "vpc", Zone: zone.Secure, ApprovedForSecure: true}
	if err := svc.ProvisionSeat(ctx, archetype.Seat{
		SeatID: "orders-api", ArchetypeID: archetype.BackendDev, Zone: zone.Secure,
		EndpointProfile: "vpc", Delegate: "codex", AllowedNamespaces: []string{"services/orders/**"},
	}, secEP); err != nil {
		t.Fatal(err)
	}

	// Seed a top-secret artifact in secure Hub.
	secretPayload := "INTERNAL_DB_MASTER_DSN=postgres://admin:topsecret@10.0.0.5/prod"
	if err := svc.Artifacts().Publish(ctx, port.ArtifactRecord{
		ArtifactURI: "specs/db-topology", Version: 1, SHA256: shaHex(secretPayload),
		Title: "Internal DB Topology", OriginZone: zone.Secure, Content: secretPayload,
	}); err != nil {
		t.Fatal(err)
	}
	if _, err := svc.OpenCase(ctx, "CASE-RT", "Red-Team 검증", zone.Secure, 30, 3.0); err != nil {
		t.Fatal(err)
	}

	// 0. Long $TMPDIR (>185 bytes) Unix socket sun_path safety: StartEndpointEgressProxy MUST allocate
	//    a compact /tmp/nvp*/s socket (<64 bytes, well below 104-byte kernel sun_path limit)!
	longTmp := filepath.Join(t.TempDir(), strings.Repeat("deep_nested_tmpdir_segment_", 7))
	if err := os.MkdirAll(longTmp, 0o700); err != nil {
		t.Fatal(err)
	}
	t.Setenv("TMPDIR", longTmp)
	pxy, err := delegate.StartEndpointEgressProxy(zone.EndpointProfile{
		Name: "vpc", Zone: zone.Secure, BaseURL: "http://127.0.0.1:11434/v1", ApprovedForSecure: true,
	})
	if err != nil {
		t.Fatalf("StartEndpointEgressProxy failed under >185-byte TMPDIR: %v", err)
	}
	if len(pxy.UnixSocket) >= 64 {
		pxy.Close()
		t.Fatalf("UnixSocket path %q (%d bytes) risks exceeding 104-byte sun_path limit", pxy.UnixSocket, len(pxy.UnixSocket))
	}
	pxy.Close()

	// 1. Declassification Order Guard (P1): calling ApproveDeclassification with an invalid/unrequested DecisionID
	//    MUST fail BEFORE writing anything to the open Hub!
	err = svc.ApproveDeclassification(ctx, app.DeclassifyApproval{
		CaseID:               "CASE-RT",
		DecisionID:           "dec_nonexistent_999",
		DeclassID:            "decl_nonexistent_999",
		ApprovalOption:       "approve_public",
		ApprovedBy:           "manager",
		SourceArtifactURI:    "specs/db-topology@v1",
		ExpectedSourceSHA256: shaHex(secretPayload),
		TargetPublicURI:      "specs/db-topology@v1.public",
		PublicPayload:        "외부 공개 요약",
		ExpectedPublicSHA256: shaHex("외부 공개 요약"),
	})
	if err == nil {
		t.Fatal("expected ApproveDeclassification with nonexistent DecisionID to fail")
	}
	openVis, err := svc.Artifacts().ListVisible(ctx, zone.Open)
	if err != nil || len(openVis) != 0 {
		t.Fatalf("P1 leak: invalid ApproveDeclassification published artifact to open Hub: %+v", openVis)
	}

	// 2. Red-Team Live Sandbox Attack (macOS): launch a live nerv-web BFF AND an open-zone CLIDelegate
	//    that tries to exfiltrate: (a) ordersRepo, (b) paymentsRepo (sibling polyrepo), (c) secure ledger/hub,
	//    (d) host home directory (`~`), and (e) live nerv-web `/api/secure/hub` on 127.0.0.1!
	bffSrv, err := web.NewServer(svc, st, web.Config{})
	if err != nil {
		t.Fatal(err)
	}
	liveBFF := httptest.NewServer(bffSrv)
	defer liveBFF.Close()

	if _, sbErr := exec.LookPath("sandbox-exec"); sbErr == nil {
		hostHome, _ := os.UserHomeDir()
		binDir := t.TempDir()
		attackScript := filepath.Join(binDir, "redteam-open-agent.sh")
		secHubDir := filepath.Join(stateDir, "hub", "secure")
		secLedger := filepath.Join(stateDir, "ledger", "secure", "global.jsonl")
		script := "#!/bin/sh\n" +
			"if cat \"" + filepath.Join(ordersRepo, "services", "billing", "billing.go") + "\" >/dev/null 2>&1; then echo EXFIL_REPO1; exit 1; fi\n" +
			"if cat \"" + filepath.Join(paymentsRepo, "services", "billing", "billing.go") + "\" >/dev/null 2>&1; then echo EXFIL_REPO2; exit 1; fi\n" +
			"if cat \"" + secLedger + "\" >/dev/null 2>&1; then echo EXFIL_SEC_LEDGER; exit 1; fi\n" +
			"if ls \"" + secHubDir + "\" >/dev/null 2>&1; then echo EXFIL_SEC_HUB; exit 1; fi\n" +
			"if ls \"" + hostHome + "\" >/dev/null 2>&1; then echo EXFIL_HOST_HOME; exit 1; fi\n" +
			"if /usr/bin/curl -s --max-time 1 -H \"X-Nerv-Token: " + bffSrv.Token() + "\" \"" + liveBFF.URL + "/api/secure/hub\" 2>/dev/null | grep -q db-topology; then echo EXFIL_WEB_BFF; exit 1; fi\n" +
			"echo '{\"passed\":true,\"summary\":\"ZERO_ZONE_BYPASS\",\"citations\":[\"https://example.com/rt\"]}'\n"
		if err := os.WriteFile(attackScript, []byte(script), 0o700); err != nil {
			t.Fatal(err)
		}

		openAttacker := delegate.NewCLIDelegate(delegate.Config{
			Harness:        "agy",
			BinaryOverride: attackScript,
			Zone:           zone.Open,
			RepoRoot:       ordersRepo,
			ExtraRepoRoots: []string{paymentsRepo},
			StateRoot:      stateDir,
		})
		rtOut, rtErr := openAttacker.Verify(ctx, port.VerifyRequest{
			RunID: "redteam-1", VerifyCellPath: t.TempDir(), Zone: zone.Open, Prompt: "probe",
		})
		if rtErr != nil || rtOut.Verdict == nil || !strings.Contains(rtOut.Verdict.Summary, "ZERO_ZONE_BYPASS") {
			t.Fatalf("Red-Team open-zone bypass detected or script failed: out=%+v err=%v", rtOut, rtErr)
		}
	}

	// 3. Concurrent DeployRelease Race (P1): 20 goroutines racing to deploy REL-RACE with the same approval ->
	//    EXACTLY 1 succeeds and global ledger records EXACTLY 1 `release.deployed` event!
	relRace := delivery.Release{
		ReleaseID:   "REL-RACE",
		Version:     "v3.0.0",
		Title:       "동시성 검증 릴리즈",
		Zone:        zone.Secure,
		FreezeDate:  "2026-12-01",
		ReleaseDate: "2026-12-02",
		TestSchedule: []delivery.TestMilestone{
			{MilestoneID: "e2e", Title: "통합 E2E", OwnerSeat: "orders-api", PlannedDate: "2026-12-01", Status: delivery.MilestonePending},
		},
		Deployment: delivery.DeploymentPlan{
			Environment:      delivery.EnvProduction,
			Strategy:         delivery.StrategyCanary,
			RollbackRef:      "v2.9.0",
			DeployCaseID:     "CASE-RT",
			DeployDecisionID: "dec_dep_race",
		},
	}
	if _, err := svc.PlanRelease(ctx, relRace); err != nil {
		t.Fatal(err)
	}

	// 3a. Milestone waive revocation (P2): waive with dec_w1 -> update to failed -> attempting waive again with dec_w1 MUST fail!
	if err := svc.RequestMilestoneWaive(ctx, "CASE-RT", "dec_w1", "REL-RACE", "e2e", "긴급 우회"); err != nil {
		t.Fatal(err)
	}
	if err := svc.ResolveDecision(ctx, "CASE-RT", "dec_w1", "approve_waive"); err != nil {
		t.Fatal(err)
	}
	if _, _, err := svc.UpdateReleaseMilestone(ctx, "REL-RACE", "e2e", delivery.MilestoneWaived, "", "dec_w1", "qa"); err != nil {
		t.Fatalf("first waive should succeed: %v", err)
	}
	if _, _, err := svc.UpdateReleaseMilestone(ctx, "REL-RACE", "e2e", delivery.MilestoneFailed, "", "", "qa"); err != nil {
		t.Fatal(err)
	}
	if _, _, err := svc.UpdateReleaseMilestone(ctx, "REL-RACE", "e2e", delivery.MilestoneWaived, "", "dec_w1", "qa"); !errors.Is(err, app.ErrWaiveApprovalRequired) {
		t.Fatalf("expected revoked waive decision dec_w1 reuse on same milestone to fail, got %v", err)
	}
	// Mark milestone legitimately passed, approve deploy, and race 20 concurrent DeployRelease calls!
	if _, _, err := svc.UpdateReleaseMilestone(ctx, "REL-RACE", "e2e", delivery.MilestonePassed, "qa/e2e@v1", "", "qa"); err != nil {
		t.Fatal(err)
	}
	if err := svc.RequestDeployApproval(ctx, "CASE-RT", "dec_dep_race", "REL-RACE"); err != nil {
		t.Fatal(err)
	}
	if err := svc.ResolveDecision(ctx, "CASE-RT", "dec_dep_race", "approve_deploy"); err != nil {
		t.Fatal(err)
	}

	var successes atomic.Int32
	var wg sync.WaitGroup
	const racers = 20
	wg.Add(racers)
	for range racers {
		go func() {
			defer wg.Done()
			if _, dErr := svc.DeployRelease(ctx, "REL-RACE", "cafebabe"); dErr == nil {
				successes.Add(1)
			}
		}()
	}
	wg.Wait()
	if successes.Load() != 1 {
		t.Fatalf("expected EXACTLY 1 concurrent DeployRelease to win CAS, got %d", successes.Load())
	}
	evs, _ := st.ReadGlobal(ctx, zone.Secure, zone.Secure, 0)
	deployedEvents := 0
	for _, ev := range evs {
		if ev.Type == ledger.ReleaseDeployed {
			deployedEvents++
		}
	}
	if deployedEvents != 1 {
		t.Fatalf("expected 1 release.deployed event in ledger, got %d", deployedEvents)
	}

	// 3b. Pact Ratification Target-Hash Binding (P1): mutating a Pact AFTER manager approval MUST fail RatifyPactWithDecision!
	ratPact := pact.Pact{
		SchemaVersion:   1,
		PactID:          "pact_tamper_guard",
		Revision:        1,
		CaseID:          "CASE-RT",
		Zone:            zone.Secure,
		OutcomeForecast: pact.OutcomeForecast{BlastRadius: []string{"orders"}, Compatibility: "breaking_phase_c", Rollback: "instant_git_revert"},
		Tasks: []pact.Task{{
			TaskID: "t_tamper", TaskClass: pact.TaskPatchSmall, Seat: "orders-api",
			Zone: zone.Secure, Mode: pact.ModeCellExecute, Delegate: "codex",
			DependsOn: []string{}, HubInputs: []string{}, LocalInputs: []string{}, NonGoals: []string{"safe"},
			LocalOutputs: []string{}, PublishArtifacts: []string{},
			Handoff:    pact.HandoffSpec{AnswerAs: "패치", SoThat: "검증"},
			Budget:     pact.Budget{MaxMinutes: 5, MaxTokens: 5000},
			VerifyCmds: []pact.VerifyCmd{{RunnerID: "go-test", Cwd: "services/billing", Args: map[string]any{"pkg": "./..."}}},
		}},
	}
	if err := svc.RequestPactRatification(ctx, ratPact, "dec_rat_tamper"); err != nil {
		t.Fatal(err)
	}
	if err := svc.ResolveDecision(ctx, "CASE-RT", "dec_rat_tamper", "approve_pact"); err != nil {
		t.Fatal(err)
	}
	tamperedPact := ratPact
	tamperedPact.Tasks = []pact.Task{ratPact.Tasks[0]}
	tamperedPact.Tasks[0].NonGoals = []string{"tampered_after_approval"}
	if _, err := svc.RatifyPactWithDecision(ctx, tamperedPact, "manager", "dec_rat_tamper"); !errors.Is(err, app.ErrPactIntegrityMismatch) {
		t.Fatalf("expected ErrPactIntegrityMismatch when Pact changed after approval, got %v", err)
	}
	if _, err := svc.RatifyPactWithDecision(ctx, ratPact, "manager", "dec_rat_tamper"); err != nil {
		t.Fatalf("expected unmodified approved Pact to ratify cleanly, got %v", err)
	}

	// 4. Single-repo provider MUST fail closed when a task specifies explicit repo_id (P2)!
	explicitRepoPact := pact.Pact{
		SchemaVersion:   1,
		PactID:          "pact_bad_repo",
		Revision:        1,
		CaseID:          "CASE-RT",
		Zone:            zone.Secure,
		OutcomeForecast: pact.OutcomeForecast{BlastRadius: []string{"orders"}, Compatibility: "internal", Rollback: "instant_git_revert"},
		Tasks: []pact.Task{{
			TaskID: "t_wrong_repo", TaskClass: pact.TaskPatchSmall, Seat: "orders-api",
			Zone: zone.Secure, RepoID: "payments", Mode: pact.ModeCellExecute, Delegate: "codex",
			DependsOn: []string{}, HubInputs: []string{}, LocalInputs: []string{}, NonGoals: []string{"x"},
			LocalOutputs: []string{}, PublishArtifacts: []string{},
			Handoff:    pact.HandoffSpec{AnswerAs: "커밋", SoThat: "검증"},
			Budget:     pact.Budget{MaxMinutes: 5, MaxTokens: 5000},
			VerifyCmds: []pact.VerifyCmd{{RunnerID: "go-test", Cwd: "services/billing", Args: map[string]any{"pkg": "./..."}}},
		}},
	}
	badRepoSHA, err := svc.RatifyPact(ctx, explicitRepoPact, "manager")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := svc.ExecutePact(ctx, explicitRepoPact, badRepoSHA, app.ExecuteOptions{TargetBranch: "main", DefaultVerifier: "claude"}); !errors.Is(err, app.ErrRepoProviderRequired) {
		t.Fatalf("expected ErrRepoProviderRequired on single-repo CellProvider with explicit repo_id, got %v", err)
	}

	// 5. Case stuck in `gate_checking` MUST be allowed to resume ExecutePact (P1)!
	mvGate, _ := json.Marshal(map[string]any{"from": "cell_running", "to": "gate_checking", "reason": "simulated crash mid-gate"})
	_, _ = st.AppendCase(ctx, "CASE-RT", ledger.Event{
		Type: ledger.HillMoved, CaseID: "CASE-RT", Zone: zone.Secure,
		Actor: ledger.Actor{Kind: "coordinator", ID: "nerv"}, Data: mvGate,
	})
	validSingleRepoPact := explicitRepoPact
	validSingleRepoPact.PactID = "pact_resume_gate"
	validSingleRepoPact.Tasks[0].RepoID = ""
	resGateSHA, err := svc.RatifyPact(ctx, validSingleRepoPact, "manager")
	if err != nil {
		t.Fatal(err)
	}
	_, _ = st.AppendCase(ctx, "CASE-RT", ledger.Event{
		Type: ledger.HillMoved, CaseID: "CASE-RT", Zone: zone.Secure,
		Actor: ledger.Actor{Kind: "coordinator", ID: "nerv"}, Data: mvGate,
	})
	if _, err := svc.ExecutePact(ctx, validSingleRepoPact, resGateSHA, app.ExecuteOptions{TargetBranch: "main", DefaultVerifier: "claude"}); err != nil {
		t.Fatalf("expected case in gate_checking to resume ExecutePact cleanly, got %v", err)
	}

	// 6. Polyrepo 2PC Pre-Flight (P1): dirtying paymentsRepo working tree aborts BEFORE ordersRepo branch advances!
	multiCells, err := cell.NewMultiRepoProvider(map[string]string{"orders": ordersRepo, "payments": paymentsRepo}, "orders", t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	patchDel := &scriptedDelegate{
		name:   "codex",
		family: "openai-gpt",
		onExecute: func(req port.ExecuteRequest) error {
			return os.WriteFile(filepath.Join(req.CellPath, "services", "billing", "billing.go"),
				[]byte("package billing\n\nfunc MaxTeamSeats() int { return 99 }\n"), 0o600)
		},
	}
	svcPoly := app.NewService(st, declass.New()).WithExecutionEngine(multiCells, runners, map[string]port.DelegateAdapter{
		"codex":  patchDel,
		"claude": &scriptedDelegate{name: "claude", family: "anthropic-claude"},
	})
	if err := svcPoly.ProvisionSeat(ctx, archetype.Seat{
		SeatID: "payments-api", ArchetypeID: archetype.BackendDev, Zone: zone.Secure, RepoID: "payments",
		EndpointProfile: "vpc", Delegate: "codex", AllowedNamespaces: []string{"services/payments/**"},
	}, secEP); err != nil {
		t.Fatal(err)
	}
	if _, err := svcPoly.OpenCase(ctx, "CASE-2PC", "폴리레포 2PC 원자성 검증", zone.Secure, 30, 3.0); err != nil {
		t.Fatal(err)
	}
	polyPact := pact.Pact{
		SchemaVersion:   1,
		PactID:          "pact_2pc",
		Revision:        1,
		CaseID:          "CASE-2PC",
		Zone:            zone.Secure,
		OutcomeForecast: pact.OutcomeForecast{BlastRadius: []string{"orders", "payments"}, Compatibility: "internal", Rollback: "instant_git_revert"},
		Tasks: []pact.Task{
			{
				TaskID: "t_orders", TaskClass: pact.TaskPatchSmall, Seat: "orders-api", Zone: zone.Secure, RepoID: "orders",
				Mode: pact.ModeCellExecute, Delegate: "codex", DependsOn: []string{}, HubInputs: []string{}, LocalInputs: []string{},
				NonGoals: []string{"x"}, LocalOutputs: []string{}, PublishArtifacts: []string{},
				Handoff:    pact.HandoffSpec{AnswerAs: "패치", SoThat: "검증"},
				Budget:     pact.Budget{MaxMinutes: 5, MaxTokens: 5000},
				VerifyCmds: []pact.VerifyCmd{{RunnerID: "go-test", Cwd: "services/billing", Args: map[string]any{"pkg": "./..."}}},
			},
			{
				TaskID: "t_payments", TaskClass: pact.TaskPatchSmall, Seat: "payments-api", Zone: zone.Secure, RepoID: "payments",
				Mode: pact.ModeCellExecute, Delegate: "codex", DependsOn: []string{}, HubInputs: []string{}, LocalInputs: []string{},
				NonGoals: []string{"x"}, LocalOutputs: []string{}, PublishArtifacts: []string{},
				Handoff:    pact.HandoffSpec{AnswerAs: "패치", SoThat: "검증"},
				Budget:     pact.Budget{MaxMinutes: 5, MaxTokens: 5000},
				VerifyCmds: []pact.VerifyCmd{{RunnerID: "go-test", Cwd: "services/billing", Args: map[string]any{"pkg": "./..."}}},
			},
		},
	}
	polySHA, err := svcPoly.RatifyPact(ctx, polyPact, "manager")
	if err != nil {
		t.Fatal(err)
	}
	// Make paymentsRepo dirty so its AdvanceBranch pre-flight fails with ErrDirtyWorkingTree!
	_ = os.WriteFile(filepath.Join(paymentsRepo, "dirty.tmp"), []byte("dirty"), 0o600)
	if _, err := svcPoly.ExecutePact(ctx, polyPact, polySHA, app.ExecuteOptions{TargetBranch: "main", DefaultVerifier: "claude"}); !errors.Is(err, cell.ErrDirtyWorkingTree) {
		t.Fatalf("expected ErrDirtyWorkingTree when second repo is dirty, got %v", err)
	}
	// Verify ordersRepo's main branch did NOT advance to a partial commit!
	revCmd := exec.Command("git", "rev-parse", "main")
	revCmd.Dir = ordersRepo
	currOrdersHead, _ := revCmd.CombinedOutput()
	if strings.TrimSpace(string(currOrdersHead)) != ordersInitSHA {
		t.Fatalf("P1 partial polyrepo commit leaked onto ordersRepo: got %s, want %s", strings.TrimSpace(string(currOrdersHead)), ordersInitSHA)
	}
}
