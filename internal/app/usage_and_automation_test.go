package app_test

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/sayaya1090/nerv/internal/adapter/cell"
	"github.com/sayaya1090/nerv/internal/adapter/declass"
	"github.com/sayaya1090/nerv/internal/adapter/runner"
	"github.com/sayaya1090/nerv/internal/adapter/store/jsonl"
	"github.com/sayaya1090/nerv/internal/app"
	"github.com/sayaya1090/nerv/internal/core/archetype"
	"github.com/sayaya1090/nerv/internal/core/caseflow"
	"github.com/sayaya1090/nerv/internal/core/dossier"
	"github.com/sayaya1090/nerv/internal/core/ledger"
	"github.com/sayaya1090/nerv/internal/core/pact"
	"github.com/sayaya1090/nerv/internal/core/zone"
	"github.com/sayaya1090/nerv/internal/port"
)

type metricMockDelegate struct {
	name       string
	family     string
	tokens     int
	durMS      int64
	metricJSON string
	patchCode  string
	verdict    *port.VerifyVerdict
	mu         sync.Mutex
	execCalls  int
}

func (m *metricMockDelegate) Name() string        { return m.name }
func (m *metricMockDelegate) ModelFamily() string { return m.family }
func (m *metricMockDelegate) Probe(context.Context) (port.ProbeResult, error) {
	return port.ProbeResult{Delegate: m.name, ModelFamily: m.family, Healthy: true}, nil
}
func (m *metricMockDelegate) Consult(_ context.Context, _ port.ConsultRequest) (port.RunOutput, error) {
	return port.RunOutput{Text: m.metricJSON, ModelFamily: m.family, TokensUsed: m.tokens, DurationMS: m.durMS}, nil
}
func (m *metricMockDelegate) Execute(_ context.Context, req port.ExecuteRequest) (port.RunOutput, error) {
	m.mu.Lock()
	m.execCalls++
	m.mu.Unlock()
	if m.patchCode != "" {
		_ = os.WriteFile(filepath.Join(req.CellPath, "bench.go"), []byte(m.patchCode), 0o600)
	}
	if len(req.Task.LocalOutputs) > 0 && m.metricJSON != "" {
		outPath := filepath.Join(req.CellPath, filepath.FromSlash(req.Task.LocalOutputs[0]))
		_ = os.MkdirAll(filepath.Dir(outPath), 0o700)
		_ = os.WriteFile(outPath, []byte(m.metricJSON), 0o600)
	}
	return port.RunOutput{Text: m.metricJSON, ModelFamily: m.family, TokensUsed: m.tokens, DurationMS: m.durMS}, nil
}
func (m *metricMockDelegate) Verify(context.Context, port.VerifyRequest) (port.RunOutput, error) {
	v := m.verdict
	if v == nil {
		v = &port.VerifyVerdict{Passed: true, Summary: "ok", Citations: []string{"https://example.com/ok"}}
	}
	b, _ := json.Marshal(v)
	return port.RunOutput{Text: string(b), ModelFamily: m.family, Verdict: v}, nil
}
func (m *metricMockDelegate) Interrupt(context.Context, string) error { return nil }

func initGitRepoForAppTest(t *testing.T) string {
	t.Helper()
	repo := t.TempDir()
	for _, args := range [][]string{
		{"init", "-b", "main"},
		{"config", "user.name", "Test"},
		{"config", "user.email", "test@local.invalid"},
	} {
		cmd := exec.Command("git", args...)
		cmd.Dir = repo
		if out, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("git %v: %v (%s)", args, err, string(out))
		}
	}
	return repo
}

func gitCommitAll(t *testing.T, repo, msg string) {
	t.Helper()
	for _, args := range [][]string{
		{"add", "-A"},
		{"commit", "-m", msg},
	} {
		cmd := exec.Command("git", args...)
		cmd.Dir = repo
		if out, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("git %v: %v (%s)", args, err, string(out))
		}
	}
}

func TestUsageProjectionZoneIsolationAndApprovalQuality(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	st, err := jsonl.New(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	svc := app.NewService(st, declass.New())
	secEP := zone.EndpointProfile{Name: "local-ollama", Zone: zone.Secure, BaseURL: "http://127.0.0.1:11434/v1", ApprovedForSecure: true}
	openEP := zone.EndpointProfile{Name: "pub", Zone: zone.Open, BaseURL: "https://api.example.invalid", AllowedDomains: []string{"api.example.invalid"}}

	if err := svc.ProvisionSeat(ctx, archetype.Seat{
		SeatID: "orders-api", ArchetypeID: archetype.BackendDev, Zone: zone.Secure,
		EndpointProfile: "local-ollama", Delegate: "codex", AllowedNamespaces: []string{"services/orders/**"},
	}, secEP); err != nil {
		t.Fatal(err)
	}
	if err := svc.ProvisionSeat(ctx, archetype.Seat{
		SeatID: "public-research", ArchetypeID: archetype.MarketResearcher, Zone: zone.Open,
		EndpointProfile: "pub", Delegate: "agy", AllowedNamespaces: []string{"market/**"},
	}, openEP); err != nil {
		t.Fatal(err)
	}

	if _, err := svc.OpenCase(ctx, "CASE-SEC-USAGE", "사내 기밀 개선", zone.Secure, 30, 3.0); err != nil {
		t.Fatal(err)
	}
	if _, err := svc.OpenCase(ctx, "CASE-OPEN-USAGE", "공개 시장 조사", zone.Open, 15, 1.0); err != nil {
		t.Fatal(err)
	}

	// Simulate 1 failed attempt (400 tokens retry waste) + 1 passed attempt (600 tokens) on CASE-SEC-USAGE,
	// plus a fast (<3s) high-risk decision approval triggering RubberStampWarning!
	appendCellAndGate := func(cid string, z zone.Zone, seatID, del, fam string, tokens int, passed bool) {
		cb, _ := json.Marshal(map[string]any{
			"task_id": "t1", "seat": seatID, "delegate": del, "model_family": fam,
			"duration_ms": 1200, "tokens_used": tokens,
		})
		gb, _ := json.Marshal(map[string]any{
			"scope": "task", "task_id": "t1", "passed": passed, "producer_delegate": del,
		})
		if _, aErr := st.AppendCase(ctx, cid,
			ledger.Event{Type: ledger.CellCompleted, CaseID: cid, Zone: z, Actor: ledger.Actor{Kind: "seat", ID: seatID}, Data: cb},
			ledger.Event{Type: ledger.GateEvaluated, CaseID: cid, Zone: z, Actor: ledger.Actor{Kind: "coordinator", ID: "nerv"}, Data: gb},
		); aErr != nil {
			t.Fatal(aErr)
		}
	}
	appendCellAndGate("CASE-SEC-USAGE", zone.Secure, "orders-api", "codex", "openai-gpt", 400, false)
	appendCellAndGate("CASE-SEC-USAGE", zone.Secure, "orders-api", "codex", "openai-gpt", 600, true)
	appendCellAndGate("CASE-OPEN-USAGE", zone.Open, "public-research", "agy", "google-gemini", 250, true)

	decBytes, _ := json.Marshal(caseflow.DecisionItem{
		DecisionID:     "dec_fast_high",
		CaseID:         "CASE-SEC-USAGE",
		Kind:           caseflow.KindPactRatify,
		RiskTier:       caseflow.RiskHigh,
		Headline:       "고위험 헌장",
		BlockingImpact: "대기",
		Options:        []caseflow.DecisionOption{{OptionID: "approve_pact", Label: "승인", ExpectedOutcome: "진행", Risk: "높음"}},
		ApproveOptions: []string{"approve_pact"},
		SystemActions:  []string{"defer", "abort_case"},
		Recommendation: "approve_pact",
	})
	resBytes, _ := json.Marshal(map[string]any{"decision_id": "dec_fast_high", "action": "approve_pact", "source_zone": "secure"})
	t0 := time.Date(2026, 11, 28, 9, 0, 0, 0, time.UTC)
	if _, err := st.AppendCase(ctx, "CASE-SEC-USAGE",
		ledger.Event{Type: ledger.DecisionRequested, CaseID: "CASE-SEC-USAGE", Zone: zone.Secure, TS: t0, Actor: ledger.Actor{Kind: "coordinator", ID: "nerv"}, Data: decBytes},
		ledger.Event{Type: ledger.DecisionResolved, CaseID: "CASE-SEC-USAGE", Zone: zone.Secure, TS: t0.Add(1200 * time.Millisecond), Actor: ledger.Actor{Kind: "manager", ID: "local"}, Data: resBytes},
	); err != nil {
		t.Fatal(err)
	}

	secUsage, err := svc.ComputeUsageProjection(ctx, zone.Secure)
	if err != nil {
		t.Fatal(err)
	}
	if secUsage.TotalTokens != 1250 || secUsage.TotalRetryWasteTokens != 400 {
		t.Fatalf("expected secure total=1250 retry_waste=400, got %+v", secUsage)
	}
	if !secUsage.ApprovalQuality.RubberStampWarning || secUsage.ApprovalQuality.HighRiskFastApprovals != 1 {
		t.Fatalf("expected <3s high-risk approval to trigger RubberStampWarning, got %+v", secUsage.ApprovalQuality)
	}

	// Open-zone projection MUST NEVER leak CASE-SEC-USAGE, orders-api, or codex tokens!
	openUsage, err := svc.ComputeUsageProjection(ctx, zone.Open)
	if err != nil {
		t.Fatal(err)
	}
	if openUsage.TotalTokens != 250 || openUsage.TotalRetryWasteTokens != 0 || len(openUsage.ByCase) != 1 || openUsage.ByCase[0].CaseID != "CASE-OPEN-USAGE" {
		t.Fatalf("expected open usage to see ONLY 250 open tokens, got %+v", openUsage)
	}
	for _, sr := range openUsage.BySeat {
		if sr.SeatID == "orders-api" {
			t.Fatal("open usage projection leaked secure Seat orders-api")
		}
	}
}

func TestFanOutWinnerAdoptionPhaseCRetireStaleTriageAndDream(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	repoDir := initGitRepoForAppTest(t)
	if err := os.WriteFile(filepath.Join(repoDir, "go.mod"), []byte("module example.com/fanout\n\ngo 1.22\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(repoDir, "bench.go"), []byte("package fanout\n\nfunc Latency() int { return 500 }\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(repoDir, "bench_test.go"), []byte("package fanout\n\nimport \"testing\"\n\nfunc TestLatency(t *testing.T) {\n\tif Latency() <= 0 { t.Fatal(\"invalid\") }\n}\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	gitCommitAll(t, repoDir, "seed bench")

	stateDir := t.TempDir()
	st, err := jsonl.New(stateDir)
	if err != nil {
		t.Fatal(err)
	}
	cells, err := cell.NewGitWorktreeProvider(repoDir, t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	runners := runner.NewAllowlistExecutor(app.DefaultRunnerAllowlist())
	svc := app.NewService(st, declass.New())
	secEP := zone.EndpointProfile{Name: "local-ollama", Zone: zone.Secure, BaseURL: "http://127.0.0.1:11434/v1", ApprovedForSecure: true}
	if err := svc.ProvisionSeat(ctx, archetype.Seat{
		SeatID: "orders-api", ArchetypeID: archetype.BackendDev, Zone: zone.Secure,
		EndpointProfile: "local-ollama", Delegate: "codex", AllowedNamespaces: []string{"services/orders/**"},
	}, secEP); err != nil {
		t.Fatal(err)
	}

	// Candidate 1 (`codex`): p99_ms = 185; Candidate 2 (`claude`): p99_ms = 92 (WINNER under `p99_ms:min`)!
	delCodex := &metricMockDelegate{
		name: "codex", family: "openai-gpt", tokens: 300, durMS: 1000,
		metricJSON: `{"p99_ms": 185}`,
		patchCode:  "package fanout\n\nfunc Latency() int { return 185 }\n",
	}
	delClaude := &metricMockDelegate{
		name: "claude", family: "anthropic-claude", tokens: 350, durMS: 1100,
		metricJSON: `{"p99_ms": 92}`,
		patchCode:  "package fanout\n\nfunc Latency() int { return 92 }\n",
	}
	delMagi := &metricMockDelegate{
		name: "magi", family: "magi-council", tokens: 100, durMS: 500,
	}
	svc.WithExecutionEngine(cells, runners, map[string]port.DelegateAdapter{
		"codex":  delCodex,
		"claude": delClaude,
		"magi":   delMagi,
	})

	// 1. Competitive Fan-Out (`fan_out: 2`, `winner_metric: "p99_ms:min"`): adopts `claude` (`return 92`) automatically!
	if _, err := svc.OpenCase(ctx, "CASE-PHASE-B", "배치 조회 이관 및 경쟁 최적화", zone.Secure, 30, 3.0); err != nil {
		t.Fatal(err)
	}
	fanPact := pact.Pact{
		SchemaVersion: 1, PactID: "pact_fanout_b", Revision: 1, CaseID: "CASE-PHASE-B", Zone: zone.Secure,
		OutcomeForecast: pact.OutcomeForecast{
			Compatibility: "backward_compatible", Rollback: "instant_git_revert", BlastRadius: []string{"bench.go"},
		},
		Tasks: []pact.Task{{
			TaskID: "t1_opt", TaskClass: pact.TaskPatchSmall, Seat: "orders-api", Zone: zone.Secure,
			Mode: pact.ModeCellExecute, Delegate: "codex",
			FanOut:       2,
			WinnerMetric: "p99_ms:min",
			NonGoals:     []string{"no API break"},
			LocalOutputs: []string{"scratch/metrics.json"},
			Handoff:      pact.HandoffSpec{AnswerAs: "go patch + metrics", SoThat: "adopt fastest candidate"},
			Budget:       pact.Budget{MaxMinutes: 10, MaxTokens: 10000},
			VerifyCmds:   []pact.VerifyCmd{{RunnerID: "go-test", Cwd: "."}},
		}},
	}
	fanSHA, err := svc.RatifyPact(ctx, fanPact, "auto")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := svc.ExecutePact(ctx, fanPact, fanSHA, app.ExecuteOptions{DefaultVerifier: "magi", TargetBranch: "main"}); err != nil {
		t.Fatalf("ExecutePact fan_out=2 failed: %v", err)
	}
	mergedCode, err := os.ReadFile(filepath.Join(repoDir, "bench.go"))
	if err != nil || string(mergedCode) != "package fanout\n\nfunc Latency() int { return 92 }\n" {
		t.Fatalf("expected winning candidate claude (p99_ms=92) merged onto main, got %q", string(mergedCode))
	}

	// 2. Loop 2 Phase C (`breaking_retire` + `contract_retire`):
	//    - Referencing an unverified Phase B case (`CASE-UNFINISHED`) MUST fail ratification (`ErrPhaseBPrerequisitesUnmet`)!
	//    - Referencing verified `CASE-PHASE-B` + approved `contract_retire` decision succeeds!
	if _, err := svc.OpenCase(ctx, "CASE-UNFINISHED", "미완료 이관 케이스", zone.Secure, 20, 1.0); err != nil {
		t.Fatal(err)
	}
	if _, err := svc.OpenCase(ctx, "CASE-PHASE-C", "구버전 필드 수축(Retire)", zone.Secure, 20, 2.0); err != nil {
		t.Fatal(err)
	}
	retireDecCard, _ := json.Marshal(caseflow.DecisionItem{
		DecisionID:       "dec_retire_01",
		CaseID:           "CASE-PHASE-C",
		Kind:             caseflow.KindContractRetire,
		RiskTier:         caseflow.RiskHigh,
		BlockingCase:     true,
		Headline:         "레거시 필드 삭제 승인",
		BlockingImpact:   "차단",
		TriedAndEvidence: []string{"Phase B CASE-PHASE-B 완료 및 구 필드 호출량 0 확인"},
		Options:          []caseflow.DecisionOption{{OptionID: "approve_retire", Label: "삭제 승인", ExpectedOutcome: "수축", Risk: "높음"}},
		ApproveOptions:   []string{"approve_retire"},
		SystemActions:    []string{"defer", "abort_case"},
		Recommendation:   "approve_retire",
	})
	_, _ = st.AppendCase(ctx, "CASE-PHASE-C", ledger.Event{
		Type: ledger.DecisionRequested, CaseID: "CASE-PHASE-C", Zone: zone.Secure,
		Actor: ledger.Actor{Kind: "coordinator", ID: "nerv"}, Data: retireDecCard,
	})
	if err := svc.ResolveDecision(ctx, "CASE-PHASE-C", "dec_retire_01", "approve_retire"); err != nil {
		t.Fatal(err)
	}

	makePhaseCPact := func(prereqs []string) pact.Pact {
		return pact.Pact{
			SchemaVersion:     1,
			PactID:            "pact_phase_c",
			Revision:          1,
			CaseID:            "CASE-PHASE-C",
			Zone:              zone.Secure,
			PrerequisiteCases: prereqs,
			OutcomeForecast: pact.OutcomeForecast{
				Compatibility: "breaking_retire", Rollback: "instant_git_revert", BlastRadius: []string{"contracts/orders"},
			},
			Decisions: []pact.DecisionNode{{
				DecisionID: "dec_retire_01", Kind: caseflow.KindContractRetire,
				RequiredOption: "approve_retire", ZoneVisibility: zone.Secure,
			}},
			Tasks: []pact.Task{{
				TaskID: "t1_retire", TaskClass: pact.TaskSpec, Seat: "orders-api", Zone: zone.Secure,
				Mode: pact.ModeConsultExtractOnly, Delegate: "codex",
				DependsOn:    []string{"decision:dec_retire_01"},
				NonGoals:     []string{"none"},
				LocalOutputs: []string{"scratch/retire.json"},
				Handoff:      pact.HandoffSpec{AnswerAs: "json", SoThat: "retire field"},
				Budget:       pact.Budget{MaxMinutes: 5, MaxTokens: 5000},
				VerifyCmds:   []pact.VerifyCmd{{RunnerID: "nerv-check-json-schema", Cwd: ".", Args: map[string]any{"input": "$slot:local_output[0]"}}},
			}},
		}
	}

	badPact := makePhaseCPact([]string{"CASE-UNFINISHED"})
	if err := svc.RequestPactRatification(ctx, badPact, "dec_rat_bad"); err != nil {
		t.Fatal(err)
	}
	if err := svc.ResolveDecision(ctx, "CASE-PHASE-C", "dec_rat_bad", "approve_pact"); err != nil {
		t.Fatal(err)
	}
	if _, err := svc.RatifyPactWithDecision(ctx, badPact, "manager", "dec_rat_bad"); !errors.Is(err, app.ErrPhaseBPrerequisitesUnmet) {
		t.Fatalf("expected unverified Phase B prerequisite to fail with ErrPhaseBPrerequisitesUnmet, got %v", err)
	}

	goodPact := makePhaseCPact([]string{"CASE-PHASE-B"})
	if err := svc.RequestPactRatification(ctx, goodPact, "dec_rat_good"); err != nil {
		t.Fatal(err)
	}
	if err := svc.ResolveDecision(ctx, "CASE-PHASE-C", "dec_rat_good", "approve_pact"); err != nil {
		t.Fatal(err)
	}
	if _, err := svc.RatifyPactWithDecision(ctx, goodPact, "manager", "dec_rat_good"); err != nil {
		t.Fatalf("expected Phase C ratification with verified Phase B case to succeed, got %v", err)
	}

	// 3. Stale Artifact Automatic Supersede & Triage:
	//    Publishing `specs/orders-contract@v1` -> `services/orders/impl@v1` (`derived_from: ["specs/orders-contract@v1"]`)
	//    -> Publishing `specs/orders-contract@v2` marks `services/orders/impl@v1` stale AND opens `ISS-STALE-*`!
	if err := st.Publish(ctx, port.ArtifactRecord{
		ArtifactURI: "specs/orders-contract", Version: 1, OriginZone: zone.Secure,
		ProducerSeat: "orders-api", Canonical: true, Content: "# v1",
	}); err != nil {
		t.Fatal(err)
	}
	if err := st.Publish(ctx, port.ArtifactRecord{
		ArtifactURI: "services/orders/impl", Version: 1, OriginZone: zone.Secure,
		ProducerSeat: "orders-api", Canonical: true, DerivedFrom: []string{"specs/orders-contract@v1"}, Content: "# impl v1",
	}); err != nil {
		t.Fatal(err)
	}
	v2Rec := port.ArtifactRecord{
		ArtifactURI: "specs/orders-contract", Version: 2, OriginZone: zone.Secure,
		ProducerSeat: "orders-api", Canonical: true, Content: "# v2",
	}
	if err := st.Publish(ctx, v2Rec); err != nil {
		t.Fatal(err)
	}
	staleIssues, err := svc.PropagateUpstreamArtifactSupersede(ctx, v2Rec)
	if err != nil || len(staleIssues) != 1 || staleIssues[0].Kind != "stale_artifact" {
		t.Fatalf("expected 1 stale_artifact Issue opened automatically, got %+v err=%v", staleIssues, err)
	}

	// 4. Manual / Idle Dream Consolidation (`TriggerDreamConsolidation`) before 5 episodes:
	dos, err := st.LoadDossier(ctx, "orders-api", zone.Secure)
	if err != nil {
		t.Fatal(err)
	}
	// Seed 2 episodes with matching lesson/context (< 5 DreamTriggerEpisodes) and trigger idle Dream manually!
	_ = dos.RecordReflection(dossier.Episode{
		EpisodeID: "ep_m1", CaseID: "CASE-M1", SourceZone: zone.Secure, AppliesWhen: "patch_small", Lesson: "Always chunk IN queries to 500 items",
	}, false)
	_ = dos.RecordReflection(dossier.Episode{
		EpisodeID: "ep_m2", CaseID: "CASE-M2", SourceZone: zone.Secure, AppliesWhen: "patch_small", Lesson: "Always chunk IN queries to 500 items",
	}, false)
	if err := st.SaveDossier(ctx, dos); err != nil {
		t.Fatal(err)
	}
	dreamSums, err := svc.TriggerDreamConsolidation(ctx, "orders-api", zone.Secure, false)
	if err != nil || len(dreamSums) != 1 || dreamSums[0].DreamRevision < 1 || dreamSums[0].ActivePrinciples < 1 {
		t.Fatalf("expected manual idle Dream to promote principle before 5-episode threshold, got %+v err=%v", dreamSums, err)
	}
}

func TestStaleArtifactTriage_OnlyLatestVersionAndDeduplicatesOpenIssue(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	st, err := jsonl.New(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	svc := app.NewService(st, nil)

	// Seed upstream docs/contracts@v1 and 3 historical versions of downstream docs/web-ui (@v1, @v2, @v3)
	// all derived from docs/contracts@v1.
	if err := st.Publish(ctx, port.ArtifactRecord{
		ArtifactURI: "docs/contracts", Version: 1, OriginZone: zone.Secure,
		ProducerSeat: "architect", Canonical: true, Content: "# contracts v1",
	}); err != nil {
		t.Fatal(err)
	}
	for v := 1; v <= 3; v++ {
		if err := st.Publish(ctx, port.ArtifactRecord{
			ArtifactURI: "docs/web-ui", Version: v, OriginZone: zone.Secure,
			ProducerSeat: "frontend", Canonical: true,
			DerivedFrom: []string{"docs/contracts@v1"},
			Content:     "# web-ui",
		}); err != nil {
			t.Fatal(err)
		}
	}

	// Publish docs/contracts@v2 -> must mark ONLY latest docs/web-ui@v3 stale and open ONLY 1 issue.
	v2Contracts := port.ArtifactRecord{
		ArtifactURI: "docs/contracts", Version: 2, OriginZone: zone.Secure,
		ProducerSeat: "architect", Canonical: true, Content: "# contracts v2",
	}
	if err := st.Publish(ctx, v2Contracts); err != nil {
		t.Fatal(err)
	}
	opened, err := svc.PropagateUpstreamArtifactSupersede(ctx, v2Contracts)
	if err != nil {
		t.Fatalf("PropagateUpstreamArtifactSupersede failed: %v", err)
	}
	if len(opened) != 1 {
		t.Fatalf("expected exactly 1 stale_artifact issue for latest version @v3, got %d: %+v", len(opened), opened)
	}
	if !strings.Contains(opened[0].Title, "docs/web-ui@v3") {
		t.Fatalf("expected issue title to reference docs/web-ui@v3, got %q", opened[0].Title)
	}

	visible, err := st.ListVisible(ctx, zone.Secure)
	if err != nil {
		t.Fatal(err)
	}
	for _, rec := range visible {
		if rec.ArtifactURI != "docs/web-ui" {
			continue
		}
		if rec.Version < 3 && rec.Stale {
			t.Fatalf("historical version docs/web-ui@v%d must NOT be marked stale", rec.Version)
		}
		if rec.Version == 3 && !rec.Stale {
			t.Fatalf("latest version docs/web-ui@v3 must be marked stale")
		}
	}

	// Even if a newer version @v4 becomes stale while the @v3 stale_artifact issue is still open,
	// do not spawn a duplicate open stale_artifact issue for the same (zone, artifact_uri).
	if err := st.Publish(ctx, port.ArtifactRecord{
		ArtifactURI: "docs/web-ui", Version: 4, OriginZone: zone.Secure,
		ProducerSeat: "frontend", Canonical: true,
		DerivedFrom: []string{"docs/contracts@v2"},
		Content:     "# web-ui v4",
	}); err != nil {
		t.Fatal(err)
	}
	v3Contracts := port.ArtifactRecord{
		ArtifactURI: "docs/contracts", Version: 3, OriginZone: zone.Secure,
		ProducerSeat: "architect", Canonical: true, Content: "# contracts v3",
	}
	if err := st.Publish(ctx, v3Contracts); err != nil {
		t.Fatal(err)
	}
	dupOpened, err := svc.PropagateUpstreamArtifactSupersede(ctx, v3Contracts)
	if err != nil {
		t.Fatalf("second PropagateUpstreamArtifactSupersede failed: %v", err)
	}
	if len(dupOpened) != 0 {
		t.Fatalf("expected 0 duplicate stale_artifact issues while prior issue is still open, got %+v", dupOpened)
	}
}
