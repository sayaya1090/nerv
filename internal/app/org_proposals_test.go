package app

import (
	"context"
	"encoding/json"
	"errors"
	"testing"
	"time"

	"github.com/sayaya1090/nerv/internal/adapter/declass"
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
	return j.resp, j.err
}

func TestOrgProposals_LifecycleGuardsAndJudgeOptionality(t *testing.T) {
	ctx := context.Background()
	st, err := jsonl.New(t.TempDir())
	if err != nil {
		t.Fatalf("jsonl.New: %v", err)
	}
	svc := NewService(st, declass.New()).
		WithRepos(map[string]string{"nerv": t.TempDir()}).
		WithEndpoints([]zone.EndpointProfile{{Name: "local", Zone: zone.Secure, ApprovedForSecure: true}})

	baseTS := time.Date(2026, 12, 14, 10, 0, 0, 0, time.UTC)
	seatRaw, _ := json.Marshal(archetype.Seat{
		SeatID: "core-dev", ArchetypeID: archetype.CodeReadWrite, Zone: zone.Secure,
		RepoID: "nerv", EndpointProfile: "local", Delegate: "codex", Responsibility: "Core backend",
	})
	if _, err := st.AppendGlobal(ctx, zone.Secure, ledger.Event{Type: ledger.SeatProvisioned, Zone: zone.Secure, TS: baseTS, Data: seatRaw}); err != nil {
		t.Fatalf("append seat: %v", err)
	}

	// 1. Diagnose WITHOUT Judge & with insufficient samples -> succeeds, records counter-evidence, mutates zero seats
	diagNoJudge, err := svc.DiagnoseOrgOptimization(ctx, OrgDiagnosisRequest{
		NodeID: "node-1", Zone: zone.Secure, MinSamples: 5, Now: baseTS,
	})
	if err != nil {
		t.Fatalf("DiagnoseOrgOptimization(no judge): %v", err)
	}
	if diagNoJudge.JudgeUsed || len(diagNoJudge.Alternatives) != 3 || len(diagNoJudge.CounterEvidence) == 0 {
		t.Fatalf("unexpected no-judge diagnosis: %+v", diagNoJudge)
	}

	// 2. Diagnose WITH failing Judge -> degrades gracefully
	svc.WithJudges(map[zone.Zone]port.JudgmentProvider{
		zone.Secure: &stubOrgJudge{err: errors.New("judge offline")},
	})
	diagFailJudge, err := svc.DiagnoseOrgOptimization(ctx, OrgDiagnosisRequest{
		NodeID: "node-1", Zone: zone.Secure, Now: baseTS,
	})
	if err != nil || diagFailJudge.JudgeUsed || diagFailJudge.JudgeWarning == "" {
		t.Fatalf("expected graceful fallback on failing judge: res=%+v err=%v", diagFailJudge, err)
	}

	// 3. Diagnose WITH working Judge -> enriches draft
	svc.WithJudges(map[zone.Zone]port.JudgmentProvider{
		zone.Secure: &stubOrgJudge{resp: port.Judgment{
			Verdict: "provision_seat",
			Reason:  "IDE integration has isolated scope",
			IDs:     []string{"ide-integration"},
		}},
	})
	diagWithJudge, err := svc.DiagnoseOrgOptimization(ctx, OrgDiagnosisRequest{
		NodeID: "node-1", Zone: zone.Secure, Now: baseTS,
	})
	if err != nil || !diagWithJudge.JudgeUsed || diagWithJudge.DraftProposal == nil {
		t.Fatalf("expected judge-enriched diagnosis: res=%+v err=%v", diagWithJudge, err)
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

	svc := NewService(st, declass.New()).
		WithRepos(map[string]string{"nerv": repoDir}).
		WithRepoModuleBoundaries(map[string][]string{"nerv": {"ide/integration", "internal/app"}}).
		WithOrgOptimizationPolicy(OrgOptimizationPolicy{WindowDays: 30, MinSamples: 3, DeferCooldownDays: 10}).
		WithEndpoints([]zone.EndpointProfile{{Name: "local", Zone: zone.Secure, ApprovedForSecure: true}})

	baseTS := time.Date(2026, 12, 14, 10, 0, 0, 0, time.UTC)
	seatRaw, _ := json.Marshal(archetype.Seat{
		SeatID: "core-dev", ArchetypeID: archetype.CodeReadWrite, Zone: zone.Secure,
		RepoID: "nerv", EndpointProfile: "local", Delegate: "codex", Responsibility: "Core",
	})
	_, _ = st.AppendGlobal(ctx, zone.Secure, ledger.Event{Type: ledger.SeatProvisioned, Zone: zone.Secure, TS: baseTS, Data: seatRaw})

	addCase := func(cid, sha string, off time.Duration) {
		openRaw, _ := json.Marshal(map[string]any{"case_id": cid, "goal": cid, "zone": "secure", "assigned_seat": "core-dev", "max_minutes": 30, "max_cost_usd": 5.0})
		_, _ = st.AppendCase(ctx, cid, ledger.Event{Type: ledger.CaseOpened, Zone: zone.Secure, CaseID: cid, TS: baseTS.Add(off), Data: openRaw})
		closeRaw, _ := json.Marshal(map[string]any{"to": "verified", "merge_commit_sha": sha})
		_, _ = st.AppendCase(ctx, cid, ledger.Event{Type: ledger.HillMoved, Zone: zone.Secure, CaseID: cid, TS: baseTS.Add(off + time.Minute), Data: closeRaw})
	}
	addCase("CASE-IDE-1", shaIDE1, 0)
	addCase("CASE-IDE-2", shaIDE2, 2*time.Minute)
	addCase("CASE-IDE-3", shaIDE3, 3*time.Minute)
	addCase("CASE-CORE-1", shaCore1, 4*time.Minute)

	res, err := svc.DiagnoseOrgOptimization(ctx, OrgDiagnosisRequest{NodeID: "node-1", Zone: zone.Secure, Now: baseTS.Add(time.Hour)})
	if err != nil {
		t.Fatalf("DiagnoseOrgOptimization: %v", err)
	}
	if res.Coupling == nil || res.Coupling.ConfirmedCaseSamples != 4 {
		t.Fatalf("expected integrated ComputeOrgCoupling snapshot with 4 samples, got %+v", res.Coupling)
	}
	if res.RecommendedAction != OrgActionProvisionSeat {
		t.Fatalf("RecommendedAction = %q, want %q for isolated ide/integration domain", res.RecommendedAction, OrgActionProvisionSeat)
	}
	if res.DraftProposal == nil || res.DraftProposal.ProposedConfig.SeatID != "ide-integration" || res.DraftProposal.ProposedConfig.StartDir != "ide/integration" {
		t.Fatalf("expected domain-derived seat_id=ide-integration start_dir=ide/integration, got %+v", res.DraftProposal)
	}

	// Verify Judge multi_session verdict is preserved as OrgActionMultiSession (NOT collapsed to keep)
	svc.WithJudges(map[zone.Zone]port.JudgmentProvider{
		zone.Secure: &stubOrgJudge{resp: port.Judgment{Verdict: "multi_session", Reason: "Use parallel sessions"}},
	})
	resMS, err := svc.DiagnoseOrgOptimization(ctx, OrgDiagnosisRequest{NodeID: "node-1", Zone: zone.Secure, Now: baseTS.Add(time.Hour)})
	if err != nil || resMS.RecommendedAction != OrgActionMultiSession {
		t.Fatalf("expected RecommendedAction=%q, got %q (err=%v)", OrgActionMultiSession, resMS.RecommendedAction, err)
	}
}
