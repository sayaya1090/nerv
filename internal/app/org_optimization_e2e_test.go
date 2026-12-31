package app

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"testing"
	"time"

	"github.com/sayaya1090/nerv/internal/adapter/gitrepo"
	"github.com/sayaya1090/nerv/internal/adapter/store/jsonl"
	"github.com/sayaya1090/nerv/internal/adapter/workdir"
	"github.com/sayaya1090/nerv/internal/core/archetype"
	"github.com/sayaya1090/nerv/internal/core/ledger"
	"github.com/sayaya1090/nerv/internal/core/workspace"
	"github.com/sayaya1090/nerv/internal/core/zone"
)

func initE2EGitRepo(t *testing.T) string {
	t.Helper()
	dir := t.TempDir()
	run := func(args ...string) {
		t.Helper()
		cmd := exec.Command("git", args...)
		cmd.Dir = dir
		if out, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("git %v: %v (%s)", args, err, string(out))
		}
	}
	run("init", "-b", "main")
	run("config", "user.email", "test@nerv.local")
	run("config", "user.name", "NERV Test")
	if err := os.WriteFile(filepath.Join(dir, "README.md"), []byte("# nerv\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	run("add", ".")
	run("commit", "-m", "init")
	return dir
}

func commitE2EFiles(t *testing.T, repoDir, msg string, files map[string]string) string {
	t.Helper()
	for rel, body := range files {
		full := filepath.Join(repoDir, rel)
		if err := os.MkdirAll(filepath.Dir(full), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(full, []byte(body), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	run := func(args ...string) string {
		t.Helper()
		cmd := exec.Command("git", args...)
		cmd.Dir = repoDir
		out, err := cmd.CombinedOutput()
		if err != nil {
			t.Fatalf("git %v: %v (%s)", args, err, string(out))
		}
		return string(out)
	}
	run("add", ".")
	run("commit", "-m", msg)
	sha := run("rev-parse", "HEAD")
	return sha[:len(sha)-1]
}

func appendE2ECase(t *testing.T, store *jsonl.Store, cid, wsID, repoID, seatID, mergeSHA, areaKey string, openedAt time.Time, waitMS float64, tokens int, costUSD float64, reworked bool) {
	t.Helper()
	ctx := context.Background()
	openData, _ := json.Marshal(map[string]any{
		"case_id":       cid,
		"goal":          "e2e " + cid,
		"zone":          zone.Secure,
		"max_minutes":   60,
		"max_cost_usd":  500.0,
		"assigned_seat": seatID,
		"repo_id":       repoID,
		"area_key":      areaKey,
		"workspace_id":  wsID,
	})
	if _, err := store.AppendCase(ctx, cid, ledger.Event{
		Type: ledger.CaseOpened, Zone: zone.Secure, TS: openedAt,
		Actor: ledger.Actor{Kind: "manager", ID: "op"}, Data: openData,
	}); err != nil {
		t.Fatalf("open %s: %v", cid, err)
	}
	cellData, _ := json.Marshal(map[string]any{
		"run_id":           "run-" + cid,
		"task_id":          "task-1",
		"seat_id":          seatID,
		"delegate":         "magi",
		"model_family":     "gemini-2.5",
		"tokens_used":      tokens,
		"cost_usd":         costUSD,
		"duration_ms":      int64(1500),
		"exec_wait_ms":     waitMS,
		"merge_commit_sha": mergeSHA,
		"repo_id":          repoID,
	})
	if _, err := store.AppendCase(ctx, cid, ledger.Event{
		Type: ledger.CellCompleted, Zone: zone.Secure, TS: openedAt.Add(time.Minute),
		Actor: ledger.Actor{Kind: "seat", ID: seatID}, Data: cellData,
	}); err != nil {
		t.Fatalf("cell %s: %v", cid, err)
	}
	if reworked {
		gateData, _ := json.Marshal(map[string]any{"passed": false, "runner": "go-test"})
		_, _ = store.AppendCase(ctx, cid, ledger.Event{
			Type: ledger.GateEvaluated, Zone: zone.Secure, TS: openedAt.Add(2 * time.Minute),
			Actor: ledger.Actor{Kind: "coordinator", ID: "coord"}, Data: gateData,
		})
	}
	_, _ = store.AppendCase(ctx, cid, ledger.Event{
		Type: ledger.HillMoved, Zone: zone.Secure, TS: openedAt.Add(2*time.Minute + 30*time.Second),
		Actor: ledger.Actor{Kind: "coordinator", ID: "coord"}, Data: json.RawMessage(`{"to":"verified"}`),
	})
	closeData, _ := json.Marshal(map[string]any{
		"resolution":       "verified",
		"repo_id":          repoID,
		"merge_commit_sha": mergeSHA,
	})
	_, _ = store.AppendCase(ctx, cid, ledger.Event{
		Type: ledger.CaseClosed, Zone: zone.Secure, TS: openedAt.Add(3 * time.Minute),
		Actor: ledger.Actor{Kind: "coordinator", ID: "coord"}, Data: closeData,
	})
}

func TestOrgOptimizationEndToEnd_ObserveDiagnoseApproveCrashRecoverAndSameAreaImpact(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	stateRoot := t.TempDir()
	store, err := jsonl.New(stateRoot)
	if err != nil {
		t.Fatalf("jsonl.New: %v", err)
	}
	repoDir := initE2EGitRepo(t)
	localNode := localProvisionNodeID("")

	newSvc := func(instanceID string) *Service {
		s := NewService(store, nil).WithRepositoryPorts(gitrepo.Local()).WithWorkdirFS(workdir.Local{})
		s.instanceID = instanceID
		s.stateRoot = stateRoot
		s.WithRepos(map[string]string{"nerv": repoDir})
		s.WithRepoModuleBoundaries(map[string][]string{"nerv": {"clients/web", "internal/backend"}})
		s.WithWorkspaces(map[string]workspace.Workspace{
			"ws-nerv": {ID: "ws-nerv", Repositories: []string{"nerv"}, Seats: []string{"seat-core"}},
		})
		s.WithEndpoints([]zone.EndpointProfile{
			{Name: "ep-secure", Zone: zone.Secure, ApprovedForSecure: true},
		})
		return s
	}

	svc1 := newSvc("inst-1")
	if err := svc1.ProvisionSeat(ctx, archetype.Seat{
		SeatID:            "seat-core",
		ArchetypeID:       archetype.BackendDev,
		Zone:              zone.Secure,
		Delegate:          "magi",
		EndpointProfile:   "ep-secure",
		Model:             "gemini-2.5",
		RepoID:            "nerv",
		AllowedNamespaces: []string{"services/core/**"},
		Responsibility:    "Full-stack core and web",
	}, zone.EndpointProfile{Name: "ep-secure", Zone: zone.Secure, ApprovedForSecure: true}); err != nil {
		t.Fatalf("ProvisionSeat seat-core: %v", err)
	}

	baseTS := time.Date(2026, 12, 1, 0, 0, 0, 0, time.UTC)

	// Before provisioning: 3 frontend cases ($100 each) + 2 backend cases ($100 each) all on seat-core.
	for i := 1; i <= 3; i++ {
		sha := commitE2EFiles(t, repoDir, "fe before", map[string]string{
			"clients/web/app.js": "// fe before " + string(rune('0'+i)),
		})
		appendE2ECase(t, store, "CASE-FE-B"+string(rune('0'+i)), "ws-nerv", "nerv", "seat-core", sha, "clients/web",
			baseTS.Add(-time.Duration(10-i)*24*time.Hour), 10000, 5000, 100.0, i <= 2)
	}
	for i := 1; i <= 2; i++ {
		sha := commitE2EFiles(t, repoDir, "be before", map[string]string{
			"internal/backend/api.go": "// be before " + string(rune('0'+i)),
		})
		appendE2ECase(t, store, "CASE-BE-B"+string(rune('0'+i)), "ws-nerv", "nerv", "seat-core", sha, "internal/backend",
			baseTS.Add(-time.Duration(6-i)*24*time.Hour), 8000, 4000, 100.0, false)
	}

	// Stage 1 -> 2: Diagnose org optimization (per-domain min_samples=3 -> clients/web qualifies, internal/backend has 2).
	diag, err := svc1.DiagnoseOrgOptimization(ctx, OrgDiagnosisRequest{Analysis: analysisFixture(t, "draft"), Analyze: emptyPairFixture,
		NodeID:      localNode,
		Zone:        zone.Secure,
		WorkspaceID: "ws-nerv",
		RepoIDs:     []string{"nerv"},
		WindowDays:  30,
		MinSamples:  3,
		Now:         baseTS,
	})
	if err != nil {
		t.Fatalf("DiagnoseOrgOptimization: %v", err)
	}
	if diag.RecommendedAction != OrgActionProvisionSeat {
		t.Fatalf("expected provision_seat for isolated recurring clients/web domain, got %q (summary=%s)", diag.RecommendedAction, diag.Summary)
	}
	if diag.DraftProposal == nil || diag.DraftProposal.ProposedConfig.AreaKey != "clients/web" {
		t.Fatalf("expected draft proposal with area_key=clients/web, got %+v", diag.DraftProposal)
	}
	newSeatID := diag.DraftProposal.ProposedConfig.SeatID

	// Submit proposal and approve it in global.jsonl.
	prop, err := svc1.CreateOrReviseOrgProposal(ctx, CreateOrgProposalRequest{
		ExpectedWorkspaceID: "ws-nerv",
		Scope:               diag.DraftProposal.Scope,
		SnapshotID:          diag.DraftProposal.SnapshotID,
		ActionKind:          diag.DraftProposal.ActionKind,
		Title:               diag.DraftProposal.Title,
		Rationale:           diag.DraftProposal.Rationale,
		Alternatives:        diag.DraftProposal.Alternatives,
		CounterEvidence:     diag.DraftProposal.CounterEvidence,
		EvidenceCaseRefs:    diag.DraftProposal.EvidenceCaseRefs,
		ProposedConfig:      diag.DraftProposal.ProposedConfig,
		TargetNode:          localNode,
		CreatedBy:           "admin-1",
		Now:                 baseTS,
	})
	if err != nil {
		t.Fatalf("CreateOrReviseOrgProposal: %v", err)
	}
	approved, err := svc1.DecideOrgProposal(ctx, DecideOrgProposalRequest{
		Zone:                zone.Secure,
		ProposalID:          prop.ProposalID,
		ExpectedWorkspaceID: "ws-nerv",
		Action:              "approve",
		ExpectedVersion:     prop.Version,
		ExpectedConfigHash:  prop.ConfigHash,
		TargetNode:          localNode,
		Actor:               "admin-1",
		Now:                 baseTS,
	})
	if err != nil {
		t.Fatalf("DecideOrgProposal approve: %v", err)
	}

	// Stage 3a: Execute approved proposal directly from ledger, crashing right after reserve_register.
	crashErr := errors.New("simulated process crash after reserve_register")
	_, err = svc1.ExecuteApprovedOrgProposal(ctx, zone.Secure, approved.ProposalID, approved.Approval.ApprovedVersion, "admin-1", OrgProvisionHooks{
		Now: baseTS,
		AfterStepHook: func(step string) error {
			if step == OrgProvisionStepReserveRegister {
				return crashErr
			}
			return nil
		},
	})
	if !errors.Is(err, crashErr) {
		t.Fatalf("expected simulated crash error, got %v", err)
	}

	// P1-2: Incomplete seat MUST be blocked from case assignment, direct conversation, and auto-assignment!
	if !svc1.IsSeatProvisionIncomplete(ctx, zone.Secure, newSeatID) {
		t.Fatalf("expected %s to be marked incomplete after crash", newSeatID)
	}
	if _, err := svc1.OpenCaseWithOptions(ctx, OpenCaseOptions{
		ID: "CASE-BLOCKED-1", Goal: "should block", Zone: zone.Secure,
		AssignedSeat: newSeatID, MaxMinutes: 30, MaxCostUSD: 10,
	}); !errors.Is(err, ErrSeatProvisionIncomplete) {
		t.Fatalf("expected ErrSeatProvisionIncomplete on OpenCaseWithOptions, got %v", err)
	}
	if _, err := svc1.AskSeatDirectly(ctx, zone.Secure, newSeatID, "default", "hello"); !errors.Is(err, ErrSeatProvisionIncomplete) {
		t.Fatalf("expected ErrSeatProvisionIncomplete on AskSeatDirectly, got %v", err)
	}

	// P1-4: Cross-process lease blocks a second live instance while lease is active.
	svc2 := newSvc("inst-2")
	_, err = svc2.ExecuteApprovedOrgProposal(ctx, zone.Secure, approved.ProposalID, approved.Approval.ApprovedVersion, "admin-2", OrgProvisionHooks{
		Now: baseTS.Add(time.Minute), // within 5m lease
	})
	if !errors.Is(err, ErrProvisionInProgress) {
		t.Fatalf("expected ErrProvisionInProgress from second live instance during active lease, got %v", err)
	}

	// Stage 3b: Simulate server restart after lease expiry -> RecoverIncompleteOrgProvisions resumes from ledger snapshot!
	var persistedWorkspaces []string
	notifyCount := 0
	restartTS := baseTS.Add(10 * time.Minute)
	svcRestarted := newSvc("inst-restarted")
	recovered, err := svcRestarted.RecoverIncompleteOrgProvisions(ctx, OrgProvisionHooks{
		Now: restartTS,
		PersistWorkspaceSeat: func(_ context.Context, wsID, seatID string) error {
			persistedWorkspaces = append(persistedWorkspaces, wsID+":"+seatID)
			return nil
		},
		NotifyRoleChange: func(_ context.Context, _ zone.Zone, _ string, _ string) error {
			notifyCount++
			return nil
		},
	})
	if err != nil {
		t.Fatalf("RecoverIncompleteOrgProvisions: %v", err)
	}
	if len(recovered) != 1 || recovered[0].State != OrgProvisionStateCompleted {
		t.Fatalf("expected 1 completed recovered provision, got %+v", recovered)
	}
	if recovered[0].RepoID != "nerv" || recovered[0].AreaKey != "clients/web" {
		t.Fatalf("expected completed provision to carry repo_id=nerv area_key=clients/web, got repo=%q area=%q", recovered[0].RepoID, recovered[0].AreaKey)
	}
	if !slices.Contains(persistedWorkspaces, "ws-nerv:"+newSeatID) {
		t.Fatalf("expected workspace seat persistence callback to run, got %v", persistedWorkspaces)
	}
	if notifyCount != 1 {
		t.Fatalf("expected exactly 1 role-change notification, got %d", notifyCount)
	}
	if svcRestarted.IsSeatProvisionIncomplete(ctx, zone.Secure, newSeatID) {
		t.Fatalf("expected %s to be active after recovery completion", newSeatID)
	}

	// Stage 4 (P1-5): After provisioning, frontend cost HALVES ($100 -> $50),
	// while unrelated backend cost TRIPLES ($100 -> $300).
	// EvaluateOrgImpact MUST filter strictly to clients/web so backend spikes do not pollute frontend impact!
	for i := 1; i <= 3; i++ {
		sha := commitE2EFiles(t, repoDir, "fe after", map[string]string{
			"clients/web/app.js": "// fe after " + string(rune('0'+i)),
		})
		appendE2ECase(t, store, "CASE-FE-A"+string(rune('0'+i)), "ws-nerv", "nerv", newSeatID, sha, "clients/web",
			restartTS.Add(time.Duration(i*2)*24*time.Hour), 4000, 2500, 50.0, false)
	}
	for i := 1; i <= 3; i++ {
		sha := commitE2EFiles(t, repoDir, "be after spike", map[string]string{
			"internal/backend/api.go": "// be after spike " + string(rune('0'+i)),
		})
		appendE2ECase(t, store, "CASE-BE-A"+string(rune('0'+i)), "ws-nerv", "nerv", "seat-core", sha, "internal/backend",
			restartTS.Add(time.Duration(i*2)*24*time.Hour), 25000, 15000, 300.0, true)
	}

	impact, err := svcRestarted.EvaluateOrgImpact(ctx, OrgImpactRequest{Analysis: analysisFixture(t, "cost"),
		Zone:        zone.Secure,
		WorkspaceID: "ws-nerv",
		ProvisionID: recovered[0].ProvisionID,
		WindowDays:  30,
		Now:         restartTS.Add(15 * 24 * time.Hour),
	})
	if err != nil {
		t.Fatalf("EvaluateOrgImpact: %v", err)
	}
	if impact.Before == nil || impact.After == nil || impact.Before.CostPerCompletedUSD == nil || impact.After.CostPerCompletedUSD == nil {
		t.Fatalf("expected before/after cost metrics, got %+v", impact)
	}
	if *impact.Before.CostPerCompletedUSD != 100.0 || *impact.After.CostPerCompletedUSD != 50.0 {
		t.Fatalf("expected strictly clients/web cost $100 -> $50 (excluding $300 backend cases), got $%.2f -> $%.2f (before_refs=%v after_refs=%v)",
			*impact.Before.CostPerCompletedUSD, *impact.After.CostPerCompletedUSD, impact.Before.CaseRefs, impact.After.CaseRefs)
	}
	if impact.Verdict != "improved" || impact.Recommendation != "keep_current" {
		t.Fatalf("expected improved/keep_current for clients/web, got %s/%s", impact.Verdict, impact.Recommendation)
	}
}
