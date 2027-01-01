package app

import (
	"context"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"github.com/sayaya1090/nerv/internal/adapter/delegate"
	"github.com/sayaya1090/nerv/internal/core/workspace"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/sayaya1090/nerv/internal/adapter/declass"
	"github.com/sayaya1090/nerv/internal/adapter/gitrepo"
	"github.com/sayaya1090/nerv/internal/adapter/store/jsonl"
	"github.com/sayaya1090/nerv/internal/core/archetype"
	"github.com/sayaya1090/nerv/internal/core/ledger"
	"github.com/sayaya1090/nerv/internal/core/zone"
	"github.com/sayaya1090/nerv/internal/port"
)

type stubOrgJudge struct {
	resp port.Judgment
	err  error
}

func (j *stubOrgJudge) Judge(context.Context, string, any) (port.Judgment, error) {
	panic("organization analysis must not call a host judge")
}

func TestOrgProposals_LifecycleGuardsAndJudgeOptionality(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	st, err := jsonl.New(t.TempDir())
	if err != nil {
		t.Fatalf("jsonl.New: %v", err)
	}
	svc := NewService(st, declass.New()).WithRepositoryPorts(gitrepo.Local()).
		WithRepos(map[string]string{"nerv": t.TempDir()}).
		WithEndpoints([]zone.EndpointProfile{{Name: "local", Zone: zone.Secure, ApprovedForSecure: true}})

	svc.WithWorkspaces(map[string]workspace.Workspace{"team": {ID: "team", Repositories: []string{"nerv"}, Seats: []string{"core-dev"}}})
	baseTS := time.Date(2026, 12, 14, 10, 0, 0, 0, time.UTC)
	seatRaw, _ := json.Marshal(archetype.Seat{
		SeatID: "core-dev", ArchetypeID: archetype.CodeReadWrite, Zone: zone.Secure,
		RepoID: "nerv", EndpointProfile: "local", Delegate: "codex", Responsibility: "Core backend",
	})
	if _, err := st.AppendGlobal(ctx, zone.Secure, ledger.Event{Type: ledger.SeatProvisioned, Zone: zone.Secure, TS: baseTS, Data: seatRaw}); err != nil {
		t.Fatalf("append seat: %v", err)
	}

	// 1. Diagnose WITHOUT Judge & with insufficient samples -> succeeds, records counter-evidence, mutates zero seats
	diagNoJudge, err := svc.DiagnoseOrgOptimization(ctx, OrgDiagnosisRequest{Analysis: analysisFixture(t, "empty"), Analyze: emptyPairFixture, WorkspaceID: "team",
		NodeID: "node-1", Zone: zone.Secure, MinSamples: 5, Now: baseTS,
	})
	if err != nil {
		t.Fatalf("DiagnoseOrgOptimization(no judge): %v", err)
	}
	if diagNoJudge.JudgeUsed || len(diagNoJudge.Alternatives) != 3 || len(diagNoJudge.CounterEvidence) == 0 {
		t.Fatalf("unexpected no-judge diagnosis: %+v", diagNoJudge)
	}

	// 2. An offline judge has no role in provider execution.
	svc.WithJudges(map[zone.Zone]port.JudgmentProvider{
		zone.Secure: &stubOrgJudge{err: errors.New("judge offline")},
	})
	diagFailJudge, err := svc.DiagnoseOrgOptimization(ctx, OrgDiagnosisRequest{Analysis: analysisFixture(t, "offline"), Analyze: emptyPairFixture, WorkspaceID: "team",
		NodeID: "node-1", Zone: zone.Secure, Now: baseTS,
	})
	if err != nil || diagFailJudge.JudgeUsed || diagFailJudge.JudgeWarning != "" || diagFailJudge.RecommendedAction != OrgActionKeep {
		t.Fatalf("expected unchanged plugin result: res=%+v err=%v", diagFailJudge, err)
	}

	// 3. Even a configured judge cannot override the signed diagnosis.
	svc.WithJudges(map[zone.Zone]port.JudgmentProvider{
		zone.Secure: &stubOrgJudge{resp: port.Judgment{
			Verdict: "provision_seat",
			Reason:  "IDE integration has isolated scope",
			IDs:     []string{"ide-integration"},
		}},
	})
	diagWithJudge, err := svc.DiagnoseOrgOptimization(ctx, OrgDiagnosisRequest{Analysis: analysisFixture(t, "judge"), Analyze: emptyPairFixture, WorkspaceID: "team",
		NodeID: "node-1", Zone: zone.Secure, Now: baseTS,
	})
	if err != nil || diagWithJudge.JudgeUsed || diagWithJudge.DraftProposal == nil || diagWithJudge.RecommendedAction != OrgActionKeep {
		t.Fatalf("judge must not replace provider verdict: res=%+v err=%v", diagWithJudge, err)
	}
	// Verify drafting did NOT mutate seats
	seatsAfterDiag, _ := svc.ListSeats(ctx, zone.Secure)
	if len(seatsAfterDiag) != 1 {
		t.Fatalf("diagnosis must not mutate seats; got %d", len(seatsAfterDiag))
	}

	// 4. Create proposal with invalid endpoint -> needs_edit, approval blocked
	badProp, err := svc.CreateOrReviseOrgProposal(ctx, CreateOrgProposalRequest{
		Scope:      OrgProposalScope{NodeID: "node-1", Zone: zone.Secure},
		SnapshotID: "snap_1",
		ActionKind: OrgActionProvisionSeat,
		Title:      "Invalid endpoint proposal",
		ProposedConfig: OrgSeatChangeConfig{
			SeatID: "ide-integration", Zone: zone.Secure, RepoID: "nerv", EndpointProfile: "nonexistent",
		},
		Now: baseTS,
	})
	if err != nil {
		t.Fatalf("CreateOrReviseOrgProposal(invalid): %v", err)
	}
	if badProp.State != OrgProposalStateNeedsEdit || len(badProp.ValidationIssues) == 0 {
		t.Fatalf("expected needs_edit state, got %+v", badProp)
	}
	if _, err := svc.DecideOrgProposal(ctx, DecideOrgProposalRequest{
		Zone: zone.Secure, ProposalID: badProp.ProposalID, Action: "approve",
		ExpectedVersion: badProp.Version, ExpectedConfigHash: badProp.ConfigHash, TargetNode: "node-1",
	}); !errors.Is(err, ErrOrgProposalNotApprovable) {
		t.Fatalf("expected ErrOrgProposalNotApprovable for needs_edit, got %v", err)
	}

	// 5. Revise same (scope, target, action) with valid config -> single open proposal, version increments to 2
	v2, err := svc.CreateOrReviseOrgProposal(ctx, CreateOrgProposalRequest{
		Scope:      OrgProposalScope{NodeID: "node-1", Zone: zone.Secure},
		SnapshotID: "snap_2",
		ActionKind: OrgActionProvisionSeat,
		Title:      "IDE Integration",
		ProposedConfig: OrgSeatChangeConfig{
			SeatID: "ide-integration", ArchetypeID: string(archetype.CodeReadWrite), Zone: zone.Secure, RepoID: "nerv", EndpointProfile: "local",
		},
		Now: baseTS.Add(time.Minute),
	})
	if err != nil {
		t.Fatalf("revise proposal: %v", err)
	}
	if v2.ProposalID != badProp.ProposalID || v2.Version != 2 || v2.State != OrgProposalStateOpen {
		t.Fatalf("expected single revised v2 open proposal, got %+v", v2)
	}

	// 6. Stale approval (using v1 version/hash) MUST fail with ErrStaleProposalApproval
	if _, err := svc.DecideOrgProposal(ctx, DecideOrgProposalRequest{
		Zone: zone.Secure, ProposalID: v2.ProposalID, Action: "approve",
		ExpectedVersion: 1, ExpectedConfigHash: badProp.ConfigHash, TargetNode: "node-1",
	}); !errors.Is(err, ErrStaleProposalApproval) {
		t.Fatalf("expected ErrStaleProposalApproval, got %v", err)
	}

	// 7. Defer -> cooldown blocks re-proposing until defer_until
	deferred, err := svc.DecideOrgProposal(ctx, DecideOrgProposalRequest{
		Zone: zone.Secure, ProposalID: v2.ProposalID, Action: "defer", CooldownDays: 14, Now: baseTS.Add(2 * time.Minute),
	})
	if err != nil || deferred.State != OrgProposalStateDeferred || deferred.DeferUntil == nil {
		t.Fatalf("defer failed: %+v err=%v", deferred, err)
	}
	if _, err := svc.CreateOrReviseOrgProposal(ctx, CreateOrgProposalRequest{
		Scope:          OrgProposalScope{NodeID: "node-1", Zone: zone.Secure},
		SnapshotID:     "snap_3",
		ActionKind:     OrgActionProvisionSeat,
		ProposedConfig: v2.ProposedConfig,
		Now:            baseTS.Add(24 * time.Hour),
	}); !errors.Is(err, ErrOrgProposalCooldownActive) {
		t.Fatalf("expected ErrOrgProposalCooldownActive, got %v", err)
	}

	// 8. Force reopen -> v3 open -> valid bound approval succeeds
	v3, err := svc.CreateOrReviseOrgProposal(ctx, CreateOrgProposalRequest{
		Scope:          OrgProposalScope{NodeID: "node-1", Zone: zone.Secure},
		SnapshotID:     "snap_3",
		ActionKind:     OrgActionProvisionSeat,
		ProposedConfig: v2.ProposedConfig,
		ForceReopen:    true,
		Now:            baseTS.Add(48 * time.Hour),
	})
	if err != nil || v3.Version != 3 {
		t.Fatalf("force reopen failed: %+v err=%v", v3, err)
	}
	approved, err := svc.DecideOrgProposal(ctx, DecideOrgProposalRequest{
		Zone: zone.Secure, ProposalID: v3.ProposalID, Action: "approve", Actor: "alice@example.com",
		ExpectedVersion: v3.Version, ExpectedConfigHash: v3.ConfigHash, TargetNode: "node-1",
		Now: baseTS.Add(49 * time.Hour),
	})
	if err != nil || approved.State != OrgProposalStateApproved || approved.Approval == nil || approved.Approval.ApprovedVersion != 3 || approved.Approval.ApprovedBy != "alice@example.com" {
		t.Fatalf("bound approval failed: %+v err=%v", approved, err)
	}

	// 9. Terminal state guard: cannot defer/reject an already-approved proposal
	if _, err := svc.DecideOrgProposal(ctx, DecideOrgProposalRequest{
		Zone: zone.Secure, ProposalID: v3.ProposalID, Action: "reject", ExpectedVersion: v3.Version,
	}); !errors.Is(err, ErrOrgProposalNotApprovable) {
		t.Fatalf("expected ErrOrgProposalNotApprovable when rejecting approved proposal, got %v", err)
	}

	// 10. Workspace scope isolation: ws-b cannot revise or decide ws-a's proposal
	wsProp, err := svc.CreateOrReviseOrgProposal(ctx, CreateOrgProposalRequest{
		Scope:               OrgProposalScope{NodeID: "node-1", Zone: zone.Secure, WorkspaceID: "ws-a"},
		ExpectedWorkspaceID: "ws-a",
		SnapshotID:          "snap_ws",
		ActionKind:          OrgActionProvisionSeat,
		ProposedConfig:      OrgSeatChangeConfig{SeatID: "ws-a-seat", Zone: zone.Secure, RepoID: "nerv", EndpointProfile: "local"},
		Now:                 baseTS.Add(50 * time.Hour),
	})
	if err != nil {
		t.Fatalf("create ws-a proposal: %v", err)
	}
	if _, err := svc.CreateOrReviseOrgProposal(ctx, CreateOrgProposalRequest{
		ProposalID:          wsProp.ProposalID,
		ExpectedWorkspaceID: "ws-b",
		Scope:               OrgProposalScope{NodeID: "node-1", Zone: zone.Secure, WorkspaceID: "ws-b"},
		ActionKind:          OrgActionProvisionSeat,
		ProposedConfig:      wsProp.ProposedConfig,
	}); !errors.Is(err, ErrOrgProposalScopeDenied) {
		t.Fatalf("expected ErrOrgProposalScopeDenied on cross-workspace revise, got %v", err)
	}
	if _, err := svc.DecideOrgProposal(ctx, DecideOrgProposalRequest{
		Zone: zone.Secure, ProposalID: wsProp.ProposalID, ExpectedWorkspaceID: "ws-b", Action: "defer", ExpectedVersion: wsProp.Version,
	}); !errors.Is(err, ErrOrgProposalScopeDenied) {
		t.Fatalf("expected ErrOrgProposalScopeDenied on cross-workspace defer, got %v", err)
	}
	// Stale version on defer MUST fail
	if _, err := svc.DecideOrgProposal(ctx, DecideOrgProposalRequest{
		Zone: zone.Secure, ProposalID: wsProp.ProposalID, ExpectedWorkspaceID: "ws-a", Action: "defer", ExpectedVersion: 99,
	}); !errors.Is(err, ErrStaleProposalApproval) {
		t.Fatalf("expected ErrStaleProposalApproval on stale defer version, got %v", err)
	}
}

func TestDiagnoseOrgOptimization_CouplingDrivenSplitVsMultiSession(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	st, err := jsonl.New(t.TempDir())
	if err != nil {
		t.Fatalf("jsonl.New: %v", err)
	}
	repoDir := initTestGitRepoForOrgCoupling(t)
	shaIDE1 := commitFilesInRepo(t, repoDir, "ide 1", map[string]string{"ide/integration/a.go": "package ide\n"})
	shaIDE2 := commitFilesInRepo(t, repoDir, "ide 2", map[string]string{"ide/integration/b.go": "package ide\n"})
	shaIDE3 := commitFilesInRepo(t, repoDir, "ide 3", map[string]string{"ide/integration/c.go": "package ide\n"})
	shaCore1 := commitFilesInRepo(t, repoDir, "core 1", map[string]string{"internal/app/x.go": "package app\n"})

	svc := NewService(st, declass.New()).WithRepositoryPorts(gitrepo.Local()).
		WithRepos(map[string]string{"nerv": repoDir}).
		WithRepoModuleBoundaries(map[string][]string{"nerv": {"ide/integration", "internal/app"}}).
		WithOrgOptimizationPolicy(OrgOptimizationPolicy{WindowDays: 30, MinSamples: 3, DeferCooldownDays: 10}).
		WithEndpoints([]zone.EndpointProfile{{Name: "local", Zone: zone.Secure, ApprovedForSecure: true}})

	svc.WithWorkspaces(map[string]workspace.Workspace{"team": {ID: "team", Repositories: []string{"nerv"}, Seats: []string{"core-dev"}}})
	baseTS := time.Date(2026, 12, 14, 10, 0, 0, 0, time.UTC)
	seatRaw, _ := json.Marshal(archetype.Seat{
		SeatID: "core-dev", ArchetypeID: archetype.CodeReadWrite, Zone: zone.Secure,
		RepoID: "nerv", EndpointProfile: "local", Delegate: "codex", Responsibility: "Core",
	})
	_, _ = st.AppendGlobal(ctx, zone.Secure, ledger.Event{Type: ledger.SeatProvisioned, Zone: zone.Secure, TS: baseTS, Data: seatRaw})

	addCase := func(cid, sha string, off time.Duration) {
		openRaw, _ := json.Marshal(map[string]any{"case_id": cid, "workspace_id": "team", "goal": cid, "zone": "secure", "assigned_seat": "core-dev", "max_minutes": 30, "max_cost_usd": 5.0})
		_, _ = st.AppendCase(ctx, cid, ledger.Event{Type: ledger.CaseOpened, Zone: zone.Secure, CaseID: cid, TS: baseTS.Add(off), Data: openRaw})
		closeRaw, _ := json.Marshal(map[string]any{"to": "verified", "merge_commit_sha": sha})
		_, _ = st.AppendCase(ctx, cid, ledger.Event{Type: ledger.HillMoved, Zone: zone.Secure, CaseID: cid, TS: baseTS.Add(off + time.Minute), Data: closeRaw})
	}
	addCase("CASE-IDE-1", shaIDE1, 0)
	addCase("CASE-IDE-2", shaIDE2, 2*time.Minute)
	addCase("CASE-CORE-1", shaCore1, 4*time.Minute)

	// 1. Per-domain min_samples guard: only 2 cases in ide/integration (< min_samples=3) MUST stay keep.
	resUnder, err := svc.DiagnoseOrgOptimization(ctx, OrgDiagnosisRequest{Analysis: analysisFixture(t, "under"), Analyze: emptyPairFixture, WorkspaceID: "team", NodeID: "node-1", Zone: zone.Secure, Now: baseTS.Add(time.Hour)})
	if err != nil {
		t.Fatalf("DiagnoseOrgOptimization (under domain min_samples): %v", err)
	}
	if resUnder.RecommendedAction != OrgActionKeep {
		t.Fatalf("expected %q when target domain has < min_samples, got %q", OrgActionKeep, resUnder.RecommendedAction)
	}

	// 2. Add 3rd isolated ide/integration case WITHOUT contention: low coupling alone MUST NOT trigger seat creation.
	addCase("CASE-IDE-3", shaIDE3, 6*time.Minute)
	resNoLoad, err := svc.DiagnoseOrgOptimization(ctx, OrgDiagnosisRequest{Analysis: analysisFixture(t, "idle"), Analyze: emptyPairFixture, WorkspaceID: "team", NodeID: "node-1", Zone: zone.Secure, Now: baseTS.Add(time.Hour)})
	if err != nil {
		t.Fatalf("DiagnoseOrgOptimization (no contention): %v", err)
	}
	if resNoLoad.RecommendedAction != OrgActionKeep {
		t.Fatalf("expected %q when isolated domain has no contention/wait/retry, got %q", OrgActionKeep, resNoLoad.RecommendedAction)
	}

	// 3. Add contention (retried task on core-dev): isolated domain with >= min_samples + contention recommends provision_seat.
	attempt1, _ := json.Marshal(map[string]any{"seat_id": "core-dev", "run_id": "run-ide-3-a", "task_id": "task-ide-3", "status": "failed"})
	attempt2, _ := json.Marshal(map[string]any{"seat_id": "core-dev", "run_id": "run-ide-3-b", "task_id": "task-ide-3", "status": "completed"})
	_, _ = st.AppendCase(ctx, "CASE-IDE-3", ledger.Event{Type: ledger.CellCompleted, Zone: zone.Secure, CaseID: "CASE-IDE-3", TS: baseTS.Add(6*time.Minute + 15*time.Second), Data: attempt1})
	_, _ = st.AppendCase(ctx, "CASE-IDE-3", ledger.Event{Type: ledger.CellCompleted, Zone: zone.Secure, CaseID: "CASE-IDE-3", TS: baseTS.Add(6*time.Minute + 30*time.Second), Data: attempt2})

	res, err := svc.DiagnoseOrgOptimization(ctx, OrgDiagnosisRequest{Analysis: analysisFixture(t, "split"), Analyze: emptyPairFixture, WorkspaceID: "team", NodeID: "node-1", Zone: zone.Secure, Now: baseTS.Add(time.Hour)})
	if err != nil {
		t.Fatalf("DiagnoseOrgOptimization: %v", err)
	}
	if res.Coupling == nil || res.Coupling.ConfirmedCaseSamples != 4 {
		t.Fatalf("expected integrated ComputeOrgCoupling snapshot with 4 samples, got %+v", res.Coupling)
	}
	if res.RecommendedAction != OrgActionProvisionSeat {
		t.Fatalf("RecommendedAction = %q, want %q for isolated ide/integration domain with contention", res.RecommendedAction, OrgActionProvisionSeat)
	}
	if len(res.DecisionFactors) == 0 {
		t.Fatalf("expected non-empty transparent DecisionFactors in diagnosis result")
	}
	if res.DraftProposal == nil || res.DraftProposal.ProposedConfig.SeatID != "ide-integration" || res.DraftProposal.ProposedConfig.StartDir != "ide/integration" {
		t.Fatalf("expected domain-derived seat_id=ide-integration start_dir=ide/integration, got %+v", res.DraftProposal)
	}

	areaID := func(path string) string {
		data, _ := json.Marshal([]string{canonicalRepoPath(repoDir), path})
		return fmt.Sprintf("%x", sha256.Sum256(data))[:24]
	}
	// 4. Area-scoped MAGI specialized session stats:
	//    High reuse in an UNRELATED area (clients/web) MUST NOT suppress splitting ide/integration.
	state := t.TempDir()
	dir := filepath.Join(state, "session-homes", "secure", "magi-core-dev", workspace.SeatSessionID("team", "core-dev"), ".magi-data", "reader-stats-v1")
	if err := os.MkdirAll(dir, 0700); err != nil {
		t.Fatal(err)
	}
	writeRun := func(n int, area string) {
		run := fmt.Sprintf("%024x", n)
		raw, _ := json.Marshal(map[string]any{"version": 1, "key": "aaaaaaaaaaaaaaaaaaaaaaaa", "topic": "bbbbbbbbbbbbbbbbbbbbbbbb", "run": run, "at": baseTS, "reused": n > 0, "areas": []string{areaID(area)}})
		if err := os.WriteFile(filepath.Join(dir, run+".json"), raw, 0600); err != nil {
			t.Fatal(err)
		}
	}
	svc.WithSpecializedSessionStatsProvider(delegate.MagiStats{StateRoot: state})
	writeRun(0, "ide/integration")
	for n := 1; n <= 9; n++ {
		writeRun(n, "clients/web")
	}
	resUnrelatedMagi, err := svc.DiagnoseOrgOptimization(ctx, OrgDiagnosisRequest{Analysis: analysisFixture(t, "unrelated"), Analyze: emptyPairFixture, WorkspaceID: "team", NodeID: "node-1", Zone: zone.Secure, Now: baseTS.Add(time.Hour)})
	if err != nil || resUnrelatedMagi.RecommendedAction != OrgActionProvisionSeat {
		t.Fatalf("unrelated clients/web MAGI reuse must not suppress ide/integration split: got %q err=%v", resUnrelatedMagi.RecommendedAction, err)
	}

	//    High reuse in ide/integration ITSELF weighs multi_session and records magi_area_reuse factor.
	for n := 10; n <= 18; n++ {
		writeRun(n, "ide/integration")
	}
	resSameAreaMagi, err := svc.DiagnoseOrgOptimization(ctx, OrgDiagnosisRequest{Analysis: analysisFixture(t, "reuse"), Analyze: emptyPairFixture, WorkspaceID: "team", NodeID: "node-1", Zone: zone.Secure, Now: baseTS.Add(time.Hour)})
	if err != nil || resSameAreaMagi.RecommendedAction != OrgActionMultiSession {
		t.Fatalf("same-area ide/integration MAGI reuse should favor multi_session: got %q err=%v", resSameAreaMagi.RecommendedAction, err)
	}
	hasMagiFactor := false
	for _, f := range resSameAreaMagi.DecisionFactors {
		if f.Metric == "magi_area_reuse" {
			hasMagiFactor = true
		}
	}
	if !hasMagiFactor {
		t.Fatalf("expected magi_area_reuse in DecisionFactors, got %+v", resSameAreaMagi.DecisionFactors)
	}

	// 5. Explicit 0-day defer_cooldown_days policy MUST leave DeferUntil nil (never coerced to 14 days).
	svc.WithOrgOptimizationPolicy(OrgOptimizationPolicy{WindowDays: 30, MinSamples: 3, DeferCooldownDays: 0, DeferCooldownSet: true})
	zeroProp, err := svc.CreateOrReviseOrgProposal(ctx, CreateOrgProposalRequest{
		Scope:          OrgProposalScope{NodeID: "node-1", Zone: zone.Secure},
		ActionKind:     OrgActionProvisionSeat,
		ProposedConfig: OrgSeatChangeConfig{SeatID: "zero-cooldown-seat", Zone: zone.Secure, EndpointProfile: "local"},
		Now:            baseTS.Add(2 * time.Hour),
	})
	if err != nil {
		t.Fatalf("create zeroProp: %v", err)
	}
	deferredZero, err := svc.DecideOrgProposal(ctx, DecideOrgProposalRequest{
		Zone: zone.Secure, ProposalID: zeroProp.ProposalID, Action: "defer", ExpectedVersion: zeroProp.Version, Now: baseTS.Add(2*time.Hour + time.Minute),
	})
	if err != nil {
		t.Fatalf("defer with 0-day policy: %v", err)
	}
	if deferredZero.DeferUntil != nil {
		t.Fatalf("expected DeferUntil=nil when defer_cooldown_days=0, got %v", deferredZero.DeferUntil)
	}

	// Verify provider multi_session verdict is preserved as OrgActionMultiSession (NOT collapsed to keep)
	svc.WithJudges(map[zone.Zone]port.JudgmentProvider{
		zone.Secure: &stubOrgJudge{resp: port.Judgment{Verdict: "keep", Reason: "Must be ignored"}},
	})
	resMS, err := svc.DiagnoseOrgOptimization(ctx, OrgDiagnosisRequest{Analysis: analysisFixture(t, "parallel"), Analyze: emptyPairFixture, WorkspaceID: "team", NodeID: "node-1", Zone: zone.Secure, Now: baseTS.Add(time.Hour)})
	if err != nil || resMS.RecommendedAction != OrgActionMultiSession {
		t.Fatalf("expected RecommendedAction=%q, got %q (err=%v)", OrgActionMultiSession, resMS.RecommendedAction, err)
	}
}
