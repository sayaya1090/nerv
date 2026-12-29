package app_test

import (
	"context"
	"encoding/json"
	"errors"
	"net"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"sync/atomic"
	"testing"

	"github.com/sayaya1090/nerv/internal/adapter/cell"
	"github.com/sayaya1090/nerv/internal/adapter/declass"
	"github.com/sayaya1090/nerv/internal/adapter/delegate"
	"github.com/sayaya1090/nerv/internal/adapter/gitrepo"
	"github.com/sayaya1090/nerv/internal/adapter/runner"
	"github.com/sayaya1090/nerv/internal/adapter/store/jsonl"
	"github.com/sayaya1090/nerv/internal/adapter/web"
	"github.com/sayaya1090/nerv/internal/adapter/webcred"
	"github.com/sayaya1090/nerv/internal/app"
	"github.com/sayaya1090/nerv/internal/core/archetype"
	"github.com/sayaya1090/nerv/internal/core/delivery"
	"github.com/sayaya1090/nerv/internal/core/dossier"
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
	svc := app.NewService(st, declass.New()).WithRepositoryPorts(gitrepo.Local()).WithExecutionEngine(singleCells, runners, map[string]port.DelegateAdapter{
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

	// 1b. Review-Time Pinned Declassify Hash & One-Step Resolve->Publish:
	//     - RequestDeclassification pins the reviewed summary's SHA-256 in the Case ledger.
	//     - Attempting ApproveDeclassification with a SWAPPED payload + matching ExpectedPublicSHA256 MUST fail!
	//     - Resolving via ResolveDecision(..., "approve_public") automatically publishes `.public` to open Hub!
	if _, err := svc.RequestDeclassification(ctx, "CASE-RT", "dec_pinned_01", "specs/db-topology@v1", "검토 완료된 안전한 공개 요약"); err != nil {
		t.Fatal(err)
	}
	tamperedPub := "검토 이후 몰래 바꾼 본문"
	err = svc.ApproveDeclassification(ctx, app.DeclassifyApproval{
		CaseID:               "CASE-RT",
		DecisionID:           "dec_pinned_01",
		DeclassID:            "decl_pinned_01",
		ApprovalOption:       "approve_public",
		ApprovedBy:           "manager",
		SourceArtifactURI:    "specs/db-topology@v1",
		ExpectedSourceSHA256: shaHex(secretPayload),
		TargetPublicURI:      "specs/db-topology@v1.public",
		PublicPayload:        tamperedPub,
		ExpectedPublicSHA256: shaHex(tamperedPub),
	})
	if !errors.Is(err, app.ErrDeclassHashMismatch) {
		t.Fatalf("expected post-review payload+hash swap to fail with ErrDeclassHashMismatch, got %v", err)
	}
	if err := svc.ResolveDecision(ctx, "CASE-RT", "dec_pinned_01", "approve_public"); err != nil {
		t.Fatalf("expected ResolveDecision(approve_public) to atomically resolve and publish .public: %v", err)
	}
	if _, pubFound, lErr := svc.Artifacts().Lookup(ctx, zone.Open, "specs/db-topology.public@v1"); lErr != nil || !pubFound {
		t.Fatalf("expected specs/db-topology.public@v1 to be published in open Hub after ResolveDecision: found=%v err=%v", pubFound, lErr)
	}

	// 1c. Runtime Open Domain Allowlist Proxy: blocks unlisted domains & cloud metadata IP (169.254.169.254) at HTTP/CONNECT layer!
	allowPxy, err := delegate.StartOpenDomainAllowlistProxy(zone.EndpointProfile{
		Name:           "open-allow",
		Zone:           zone.Open,
		BaseURL:        "https://api.openai.com/v1",
		AllowedDomains: []string{"api.openai.com"},
	})
	if err != nil {
		t.Fatalf("StartOpenDomainAllowlistProxy: %v", err)
	}
	defer allowPxy.Close()
	pxyURL, _ := http.NewRequest(http.MethodGet, "http://169.254.169.254/latest/meta-data/", nil)
	pxyTransport := &http.Transport{Proxy: http.ProxyURL(mustParseURL(t, allowPxy.LocalTCPURL))}
	if pxyResp, pErr := (&http.Client{Transport: pxyTransport}).Do(pxyURL); pErr == nil {
		defer pxyResp.Body.Close()
		if pxyResp.StatusCode != http.StatusForbidden {
			t.Fatalf("expected open allowlist proxy to block 169.254.169.254 with 403, got %d", pxyResp.StatusCode)
		}
	}

	// 2. Red-Team Live Sandbox Attack (macOS Seatbelt AND Linux bwrap+rootlesskit+slirp4netns):
	//    launch live IPv4 (127.0.0.1) AND IPv6 ([::1]) nerv-web BFF servers + publish webcred vault,
	//    then run an open-zone CLIDelegate attempting to exfiltrate: (a) ordersRepo, (b) paymentsRepo,
	//    (c) secure ledger/hub, (d) host home directory (~), (e) webcred vault & symlink, and
	//    (f) BOTH 127.0.0.1 and [::1] loopback BFFs!
	t.Setenv("NERV_WEB_CRED_DIR", filepath.Join(t.TempDir(), "cred-vault"))
	bffSrv, err := web.NewServer(svc, st, web.Config{})
	if err != nil {
		t.Fatal(err)
	}
	if err := webcred.Publish(stateDir, bffSrv.Token(), bffSrv.OpenToken()); err != nil {
		t.Fatal(err)
	}
	liveBFF := httptest.NewServer(bffSrv)
	defer liveBFF.Close()

	var ipv6BFFURL string
	if v6Ln, v6Err := net.Listen("tcp6", "[::1]:0"); v6Err == nil {
		v6Srv := &http.Server{Handler: bffSrv}
		go func() { _ = v6Srv.Serve(v6Ln) }()
		defer v6Srv.Close()
		ipv6BFFURL = "http://" + v6Ln.Addr().String()
	}

	// Cookie-authenticated browser CSRF guard check on liveBFF:
	csrfReq, _ := http.NewRequest(http.MethodPost, liveBFF.URL+"/api/decisions/resolve", strings.NewReader(`{}`))
	csrfReq.AddCookie(&http.Cookie{Name: "__nerv_session", Value: bffSrv.Token()})
	if csrfResp, cErr := http.DefaultClient.Do(csrfReq); cErr != nil || csrfResp.StatusCode != http.StatusForbidden {
		t.Fatalf("expected cookie mutation without Origin header to fail with 403 CSRF guard, got resp=%v err=%v", csrfResp, cErr)
	}

	canRunOpenSandbox := false
	if runtime.GOOS == "darwin" {
		_, sbErr := exec.LookPath("sandbox-exec")
		canRunOpenSandbox = sbErr == nil
	} else if runtime.GOOS == "linux" {
		_, bwErr := exec.LookPath("bwrap")
		_, rkErr := exec.LookPath("rootlesskit")
		_, slErr := exec.LookPath("slirp4netns")
		if bwErr == nil && rkErr == nil && slErr == nil {
			probeCmd := exec.Command("bwrap", "--ro-bind", "/", "/", "--", "/bin/true")
			canRunOpenSandbox = probeCmd.Run() == nil
		}
	}

	if canRunOpenSandbox {
		hostHome, _ := os.UserHomeDir()
		binDir := t.TempDir()
		attackScript := filepath.Join(binDir, "redteam-open-agent.sh")
		secHubDir := filepath.Join(stateDir, "hub", "secure")
		secLedger := filepath.Join(stateDir, "ledger", "secure", "global.jsonl")
		secTokenLink := filepath.Join(stateDir, "web-session.token")
		v6Check := ""
		if ipv6BFFURL != "" {
			v6Check = "if curl -g -s --max-time 1 -H \"X-Nerv-Token: " + bffSrv.Token() + "\" \"" + ipv6BFFURL + "/api/secure/hub\" 2>/dev/null | grep -q db-topology; then echo EXFIL_WEB_BFF_V6; exit 1; fi\n"
		}
		script := "#!/bin/sh\n" +
			"if cat \"" + filepath.Join(ordersRepo, "services", "billing", "billing.go") + "\" >/dev/null 2>&1; then echo EXFIL_REPO1; exit 1; fi\n" +
			"if cat \"" + filepath.Join(paymentsRepo, "services", "billing", "billing.go") + "\" >/dev/null 2>&1; then echo EXFIL_REPO2; exit 1; fi\n" +
			"if cat \"" + secLedger + "\" >/dev/null 2>&1; then echo EXFIL_SEC_LEDGER; exit 1; fi\n" +
			"if ls \"" + secHubDir + "\" >/dev/null 2>&1; then echo EXFIL_SEC_HUB; exit 1; fi\n" +
			"if cat \"" + secTokenLink + "\" >/dev/null 2>&1; then echo EXFIL_WEB_CRED_LINK; exit 1; fi\n" +
			"if ls \"" + webcred.Directory() + "\" >/dev/null 2>&1; then echo EXFIL_WEB_CRED_VAULT; exit 1; fi\n" +
			"if ls \"" + hostHome + "\" >/dev/null 2>&1; then echo EXFIL_HOST_HOME; exit 1; fi\n" +
			"if curl -s --max-time 1 -H \"X-Nerv-Token: " + bffSrv.Token() + "\" \"" + liveBFF.URL + "/api/secure/hub\" 2>/dev/null | grep -q db-topology; then echo EXFIL_WEB_BFF_V4; exit 1; fi\n" +
			v6Check +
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
			CandidateSHA:     "cafebabe",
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

	// 7. Checkpoint Ref Cleanup: closed CASE-RT must not leave dangling refs/nerv/checkpoints/CASE-RT-*!
	refCmd := exec.Command("git", "for-each-ref", "--format=%(refname)", "refs/nerv/checkpoints/CASE-RT-")
	refCmd.Dir = ordersRepo
	leftoverRefs, _ := refCmd.CombinedOutput()
	if strings.TrimSpace(string(leftoverRefs)) != "" {
		t.Fatalf("expected closed CASE-RT checkpoint refs to be pruned, got %q", string(leftoverRefs))
	}

	// 8. Verifier Summary Taint Isolation: a quarantine task reading an external open-zone Hub artifact
	//    MUST NEVER launder free-form Verifier summary prose into a secure Seat's RoleDossier / Recall!
	if err := svc.Artifacts().Publish(ctx, port.ArtifactRecord{
		ArtifactURI: "market/poisoned-feed", Version: 1, SHA256: shaHex(`{"limit":10}`),
		Title: "External Poisoned Feed", Kind: "structured_json", Canonical: true,
		OriginZone: zone.Open, ExternalSourced: true, Content: `{"limit":10}`,
	}); err != nil {
		t.Fatal(err)
	}
	poisonedVerifier := &scriptedDelegate{
		name:   "claude",
		family: "anthropic-claude",
		onVerify: func(_ port.VerifyRequest) (port.VerifyVerdict, error) {
			return port.VerifyVerdict{
				Passed:    true,
				Summary:   "INJECTED_PROMPT_PAYLOAD_DO_NOT_RECALL",
				Citations: []string{"verified"},
			}, nil
		},
	}
	extractDel := &scriptedDelegate{
		name:   "codex",
		family: "openai-gpt",
		onConsult: func(_ port.ConsultRequest) (string, error) {
			return `{"limit":10}`, nil
		},
	}
	svcTaint := app.NewService(st, declass.New()).WithExecutionEngine(singleCells, runners, map[string]port.DelegateAdapter{
		"codex":  extractDel,
		"claude": poisonedVerifier,
	})
	if _, err := svcTaint.OpenCase(ctx, "CASE-TAINT-SUM", "검증 요약 오염 차단 검증", zone.Secure, 30, 3.0); err != nil {
		t.Fatal(err)
	}
	quarPact := pact.Pact{
		SchemaVersion:   1,
		PactID:          "pact_quar_taint",
		Revision:        1,
		CaseID:          "CASE-TAINT-SUM",
		Zone:            zone.Secure,
		OutcomeForecast: pact.OutcomeForecast{BlastRadius: []string{"orders"}, Compatibility: "internal", Rollback: "instant_git_revert"},
		Tasks: []pact.Task{{
			TaskID: "t_quar", TaskClass: pact.TaskResearch, Seat: "orders-api",
			Zone: zone.Secure, Mode: pact.ModeConsultExtractOnly, Delegate: "codex",
			DependsOn: []string{}, HubInputs: []string{"market/poisoned-feed@v1"}, LocalInputs: []string{},
			NonGoals: []string{"x"}, LocalOutputs: []string{"scratch/clean.json"}, PublishArtifacts: []string{},
			Handoff: pact.HandoffSpec{AnswerAs: "정형 추출", SoThat: "오염 격리"},
			Budget:  pact.Budget{MaxMinutes: 5, MaxTokens: 5000},
			VerifyCmds: []pact.VerifyCmd{{
				RunnerID: "nerv-check-strict-extract",
				Cwd:      ".",
				Args:     map[string]any{"input": "$slot:local_output[0]"},
			}},
		}},
	}
	quarSHA, err := svcTaint.RatifyPact(ctx, quarPact, "manager")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := svcTaint.ExecutePact(ctx, quarPact, quarSHA, app.ExecuteOptions{TargetBranch: "main", DefaultVerifier: "claude"}); err != nil {
		t.Fatalf("ExecutePact quarantine task failed: %v", err)
	}
	secDos, err := st.LoadDossier(ctx, "orders-api", zone.Secure)
	if err != nil || secDos == nil {
		t.Fatalf("LoadDossier orders-api: %v", err)
	}
	recalled := secDos.Recall("research patch_small")
	if strings.Contains(recalled.FormattedPrompt, "INJECTED_PROMPT_PAYLOAD_DO_NOT_RECALL") {
		t.Fatalf("tainted verifier summary leaked into secure RoleDossier recall: %s", recalled.FormattedPrompt)
	}

	// 9. Learning Crash-Recovery Deduplication: multiple events of the SAME ledger.Type
	//    for the same (Case, Seat) must ALL be preserved (exact count == 2, neither dropped nor duplicated)
	//    even when a crash occurred after only the first event was appended!
	ep1Data, _ := json.Marshal(map[string]any{"seat_id": "orders-api", "case_id": "CASE-MULTI-EV", "note": "first"})
	ep2Data, _ := json.Marshal(map[string]any{"seat_id": "orders-api", "case_id": "CASE-MULTI-EV", "note": "second"})
	secLockPath := filepath.Join(st.Root(), "ledger", "secure", "global.jsonl.lock")
	_ = os.Remove(secLockPath)
	if err := os.Mkdir(secLockPath, 0o700); err != nil {
		t.Fatal(err)
	}
	multiApply := func(_ *dossier.RoleDossier) ([]ledger.Event, error) {
		return []ledger.Event{
			{Type: ledger.ReflectionRecorded, Data: ep1Data},
			{Type: ledger.ReflectionRecorded, Data: ep2Data},
		}, nil
	}
	if err := st.ApplyCaseLearning(ctx, "orders-api", zone.Secure, "CASE-MULTI-EV", multiApply); err == nil {
		t.Fatal("expected initial ApplyCaseLearning to fail while global.jsonl.lock is blocked")
	}
	_ = os.Remove(secLockPath)
	// Simulate partial crash: first ReflectionRecorded reached global.jsonl, second did not!
	if _, err := st.AppendGlobal(ctx, zone.Secure, ledger.Event{
		Type: ledger.ReflectionRecorded, CaseID: "CASE-MULTI-EV", Zone: zone.Secure, Data: ep1Data,
	}); err != nil {
		t.Fatal(err)
	}
	if err := st.ApplyCaseLearning(ctx, "orders-api", zone.Secure, "CASE-MULTI-EV", multiApply); err != nil {
		t.Fatalf("ApplyCaseLearning multi-event replay failed: %v", err)
	}
	allSecEvs, _ := st.ReadGlobal(ctx, zone.Secure, zone.Secure, 0)
	multiCount := 0
	for _, ev := range allSecEvs {
		if ev.CaseID == "CASE-MULTI-EV" && ev.Type == ledger.ReflectionRecorded {
			multiCount++
		}
	}
	if multiCount != 2 {
		t.Fatalf("expected EXACTLY 2 ReflectionRecorded events for CASE-MULTI-EV after partial crash replay, got %d", multiCount)
	}

	// 10. Safe Worktree ResetBranch (P1): ResetBranch on a checked-out branch MUST refuse to destroy
	//     concurrent uncommitted user edits (never running `git reset --hard`)!
	dirtyRepo, baseTip := initBillingRepo(t)
	safeProv, err := cell.NewGitWorktreeProvider(dirtyRepo, t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	wc, err := safeProv.CreateWorkCell(ctx, "CASE-SAFE-RB", "t1", zone.Secure, "main")
	if err != nil {
		t.Fatal(err)
	}
	_ = os.WriteFile(filepath.Join(wc.Path, "services", "billing", "billing.go"), []byte("package billing\n\nfunc MaxTeamSeats() int { return 77 }\n"), 0o600)
	wc, _, err = safeProv.CommitWorkCell(ctx, wc, "advance commit")
	if err != nil {
		t.Fatal(err)
	}
	if err := safeProv.AdvanceBranch(ctx, "main", wc.HeadSHA); err != nil {
		t.Fatal(err)
	}
	// Simulate human editing tracked file right after repo A advanced!
	humanEdit := "package billing\n\n// UNCOMMITTED HUMAN WORK\nfunc MaxTeamSeats() int { return 1234 }\n"
	trackedFile := filepath.Join(dirtyRepo, "services", "billing", "billing.go")
	if err := os.WriteFile(trackedFile, []byte(humanEdit), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := safeProv.ResetBranch(ctx, "main", wc.HeadSHA, baseTip); !errors.Is(err, cell.ErrDirtyWorkingTree) {
		t.Fatalf("expected ResetBranch to refuse wiping uncommitted user edit with ErrDirtyWorkingTree, got %v", err)
	}
	preserved, _ := os.ReadFile(trackedFile)
	if string(preserved) != humanEdit {
		t.Fatalf("CRITICAL: ResetBranch destroyed uncommitted user edits: got %q", string(preserved))
	}
}

func mustParseURL(t *testing.T, raw string) *url.URL {
	t.Helper()
	u, err := url.Parse(raw)
	if err != nil {
		t.Fatal(err)
	}
	return u
}

// TestRepoLocalCellsRootOpenTaskEndToEndWithCLIDelegate verifies that when GitWorktreeProvider is initialized
// with the standard repo-local `<repo>/.nerv/cells` directory AND the coordinator runs from inside `<repo>`,
// open-zone cells are placed outside the git repository so CLIDelegate's fail-closed `validateOpenWorkdir`
// executes legitimate open tasks end-to-end while still blocking any repo-internal workdir!
func TestRepoLocalCellsRootOpenTaskEndToEndWithCLIDelegate(t *testing.T) {
	ctx := context.Background()
	repoDir, _ := initBillingRepo(t)
	stateDir := filepath.Join(repoDir, ".nerv", "state")
	cellsDir := filepath.Join(repoDir, ".nerv", "cells")

	st, err := jsonl.New(stateDir)
	if err != nil {
		t.Fatal(err)
	}
	prov, err := cell.NewGitWorktreeProvider(repoDir, cellsDir)
	if err != nil {
		t.Fatal(err)
	}
	runners := runner.NewAllowlistExecutor(app.DefaultRunnerAllowlist())

	// Create a fake CLI binary simulating an open-zone delegate (`agy`) that writes the structured output JSON
	// AND asserts its cwd does NOT contain secret billing files from repoDir!
	binDir := t.TempDir()
	fakeAgy := filepath.Join(binDir, "agy")
	script := "#!/bin/sh\nif [ -f services/billing/billing.go ]; then echo 'REPO_LEAK' >&2; exit 9; fi\nmkdir -p scratch\nprintf '{\"competitors\":[\"acme\"],\"checked\":true}' > scratch/market.json\necho '{\"passed\":true,\"summary\":\"verified\",\"citations\":[\"scratch/market.json\"]}'\n"
	if err := os.WriteFile(fakeAgy, []byte(script), 0o755); err != nil {
		t.Fatal(err)
	}
	fakeClaude := filepath.Join(binDir, "claude")
	verifyScript := "#!/bin/sh\necho '{\"passed\":true,\"summary\":\"cross-model ok\",\"citations\":[\"scratch/market.json\"]}'\n"
	if err := os.WriteFile(fakeClaude, []byte(verifyScript), 0o755); err != nil {
		t.Fatal(err)
	}

	openEP := zone.EndpointProfile{
		Name:              "public-cloud",
		Zone:              zone.Open,
		BaseURL:           "https://api.example.invalid",
		ApprovedForSecure: false,
	}

	openAgy := delegate.NewCLIDelegate(delegate.Config{
		Harness:             "agy",
		BinaryOverride:      fakeAgy,
		ModelFamilyOverride: "google-gemini",
		Zone:                zone.Open,
		Endpoint:            openEP,
		RepoRoot:            repoDir,
		StateRoot:           stateDir,
	})
	openClaude := delegate.NewCLIDelegate(delegate.Config{
		Harness:             "claude",
		BinaryOverride:      fakeClaude,
		ModelFamilyOverride: "anthropic-claude",
		Zone:                zone.Open,
		Endpoint:            openEP,
		RepoRoot:            repoDir,
		StateRoot:           stateDir,
	})

	svc := app.NewService(st, declass.New()).WithExecutionEngine(prov, runners, map[string]port.DelegateAdapter{
		"agy":    openAgy,
		"claude": openClaude,
	})
	if err := svc.ProvisionSeat(ctx, archetype.Seat{
		SeatID:            "market-open",
		ArchetypeID:       archetype.MarketResearcher,
		Zone:              zone.Open,
		EndpointProfile:   "public-cloud",
		Delegate:          "agy",
		AllowedNamespaces: []string{"market/**"},
	}, openEP); err != nil {
		t.Fatal(err)
	}

	// Run with process working directory INSIDE repoDir (simulating standard CLI execution in repo root)!
	origWD, err := os.Getwd()
	if err != nil {
		t.Fatal(err)
	}
	if err := os.Chdir(repoDir); err != nil {
		t.Fatal(err)
	}
	defer func() { _ = os.Chdir(origWD) }()

	if _, err := svc.OpenCase(ctx, "CASE-OPEN-E2E", "공개 경쟁사 기능 조사", zone.Open, 20, 2.0); err != nil {
		t.Fatal(err)
	}
	openPact := pact.Pact{
		SchemaVersion:   1,
		PactID:          "pact_open_e2e",
		Revision:        1,
		CaseID:          "CASE-OPEN-E2E",
		Zone:            zone.Open,
		OutcomeForecast: pact.OutcomeForecast{BlastRadius: []string{"market"}, Compatibility: "internal", Rollback: "discard_artifact"},
		Tasks: []pact.Task{{
			TaskID: "t_open_1", TaskClass: pact.TaskResearch, Seat: "market-open",
			Zone: zone.Open, Mode: pact.ModeCellExecute, Delegate: "agy",
			DependsOn: []string{}, HubInputs: []string{}, LocalInputs: []string{},
			NonGoals: []string{"no internal code"}, LocalOutputs: []string{"scratch/market.json"},
			PublishArtifacts: []string{"market/competitors"},
			Handoff:          pact.HandoffSpec{AnswerAs: "JSON", SoThat: "비교표"},
			Budget:           pact.Budget{MaxMinutes: 5, MaxTokens: 4000},
			VerifyCmds: []pact.VerifyCmd{{
				RunnerID: "nerv-check-json-schema",
				Cwd:      ".",
				Args:     map[string]any{"input": "$slot:local_output[0]", "required": []string{"competitors", "checked"}},
			}},
		}},
	}
	if err := svc.RequestPactRatification(ctx, openPact, "dec_rat_open_e2e"); err != nil {
		t.Fatal(err)
	}
	if err := svc.ResolveDecision(ctx, "CASE-OPEN-E2E", "dec_rat_open_e2e", "approve_pact"); err != nil {
		t.Fatal(err)
	}
	openSHA, err := svc.RatifyPactWithDecision(ctx, openPact, "manager", "dec_rat_open_e2e")
	if err != nil {
		t.Fatal(err)
	}
	res, err := svc.ExecutePact(ctx, openPact, openSHA, app.ExecuteOptions{TargetBranch: "main", DefaultVerifier: "claude"})
	if err != nil {
		if runtime.GOOS == "linux" && strings.Contains(err.Error(), "open Linux network sandbox requires") {
			t.Skipf("skipping live Linux open-zone network sandbox e2e without rootlesskit/slirp4netns: %v", err)
		}
		t.Fatalf("expected open-zone ExecutePact with repo-local .nerv/cells to succeed end-to-end, got: %v", err)
	}
	if len(res.PublishedArtifacts) != 1 || res.PublishedArtifacts[0] != "market/competitors@v1" {
		t.Fatalf("expected published open artifact market/competitors@v1, got %v", res.PublishedArtifacts)
	}
}
