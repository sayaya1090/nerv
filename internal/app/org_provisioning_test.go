package app

import (
	"context"
	"encoding/json"
	"errors"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/sayaya1090/nerv/internal/adapter/declass"
	"github.com/sayaya1090/nerv/internal/adapter/store/jsonl"
	"github.com/sayaya1090/nerv/internal/core/archetype"
	"github.com/sayaya1090/nerv/internal/core/ledger"
	"github.com/sayaya1090/nerv/internal/core/workspace"
	"github.com/sayaya1090/nerv/internal/core/zone"
)

func setupOrgProvisionService(t *testing.T, stateDir, repoDir string) (*Service, *jsonl.Store) {
	t.Helper()
	st, err := jsonl.New(stateDir)
	if err != nil {
		t.Fatalf("jsonl.New: %v", err)
	}
	svc := NewService(st, declass.New()).
		WithRepos(map[string]string{"nerv": repoDir}).
		WithEndpoints([]zone.EndpointProfile{{Name: "local", Zone: zone.Secure, ApprovedForSecure: true, Harnesses: []string{"codex"}}}).
		WithEndpointAuthAvailability(func(zone.EndpointProfile) bool { return true })
	svc.stateRoot = stateDir
	svc.WithWorkspaces(map[string]workspace.Workspace{
		"ws-main": {ID: "ws-main", Name: "Main", Repositories: []string{"nerv"}, Seats: []string{"core-dev"}},
	})
	return svc, st
}

func TestOrgProvision_RemoteNodeDeniedAndConfigConflict(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	stateDir := t.TempDir()
	repoDir := t.TempDir()
	svc, _ := setupOrgProvisionService(t, stateDir, repoDir)

	// Provision existing seat & seed TeamRoles
	if err := svc.ProvisionSeat(ctx, archetype.Seat{
		SeatID: "core-dev", ArchetypeID: archetype.BackendDev, Zone: zone.Secure,
		Delegate: "codex", EndpointProfile: "local", RepoID: "nerv", AllowedNamespaces: []string{"services/core/**"}, Responsibility: "Core",
	}, zone.EndpointProfile{Name: "local", Zone: zone.Secure, ApprovedForSecure: true, Harnesses: []string{"codex"}}); err != nil {
		t.Fatalf("seed core-dev: %v", err)
	}
	if err := svc.SaveTeamRoles(ctx, zone.Secure, TeamRoles{Revision: 0, Text: "core-dev | Core"}); err != nil {
		t.Fatalf("seed TeamRoles: %v", err)
	}

	// 1. Remote node direct provisioning MUST be denied
	_, err := svc.ExecuteOrRecoverOrgProvision(ctx, OrgProvisionRequest{
		ProposalID: "orgp_remote", ApprovedVersion: 1, ApprovedHash: "h1",
		Zone: zone.Secure, LocalNodeID: "node-local", TargetNode: "node-remote",
		SeatID: "ide-dev", ArchetypeID: string(archetype.BackendDev), Delegate: "codex",
		EndpointProfile: "local", RepoID: "nerv", Responsibility: "IDE",
	})
	if !errors.Is(err, ErrRemoteNodeProvisionDenied) {
		t.Fatalf("expected ErrRemoteNodeProvisionDenied, got %v", err)
	}

	// 2. External TeamRoles change conflict -> fails without overwriting
	staleRev := int64(0) // current revision is 1 after seed SaveTeamRoles
	_, err = svc.ExecuteOrRecoverOrgProvision(ctx, OrgProvisionRequest{
		ProposalID: "orgp_conflict", ApprovedVersion: 1, ApprovedHash: "h2",
		Zone: zone.Secure, LocalNodeID: "node-local", TargetNode: "node-local",
		SeatID: "ide-dev", ArchetypeID: string(archetype.BackendDev), Delegate: "codex",
		EndpointProfile: "local", RepoID: "nerv", Responsibility: "IDE",
		ExpectedTeamRolesRevision: &staleRev,
	})
	if !errors.Is(err, ErrProvisionConfigConflict) {
		t.Fatalf("expected ErrProvisionConfigConflict, got %v", err)
	}
	rolesAfter, _ := svc.TeamRoles(zone.Secure)
	if rolesAfter.Text != "core-dev | Core" {
		t.Fatalf("TeamRoles was unexpectedly overwritten: %q", rolesAfter.Text)
	}
}

func TestOrgProvision_CrashRecoveryAfterEveryStepAndDoubleApproval(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	steps := []string{
		OrgProvisionStepPreflight,
		OrgProvisionStepReserveRegister,
		OrgProvisionStepAssignRoles,
		OrgProvisionStepInitActivate,
	}

	for _, crashStep := range steps {
		t.Run("crash_after_"+crashStep, func(t *testing.T) {
			stateDir := t.TempDir()
			repoDir := t.TempDir()
			svc1, _ := setupOrgProvisionService(t, stateDir, repoDir)

			ep := zone.EndpointProfile{Name: "local", Zone: zone.Secure, ApprovedForSecure: true, Harnesses: []string{"codex"}}
			if err := svc1.ProvisionSeat(ctx, archetype.Seat{
				SeatID: "core-dev", ArchetypeID: archetype.BackendDev, Zone: zone.Secure,
				Delegate: "codex", EndpointProfile: "local", RepoID: "nerv", AllowedNamespaces: []string{"services/core/**"}, Responsibility: "Core",
			}, ep); err != nil {
				t.Fatalf("seed core-dev: %v", err)
			}
			if err := svc1.SaveTeamRoles(ctx, zone.Secure, TeamRoles{Revision: 0, Text: "core-dev | Core"}); err != nil {
				t.Fatalf("seed TeamRoles: %v", err)
			}

			var notifyCount atomic.Int32
			baseReq := OrgProvisionRequest{
				ProposalID:      "orgp_crash_" + crashStep,
				ApprovedVersion: 1,
				ApprovedHash:    "hash_" + crashStep,
				Zone:            zone.Secure,
				LocalNodeID:     "node-1",
				TargetNode:      "node-1",
				SeatID:          "ide-specialist",
				ArchetypeID:     string(archetype.BackendDev),
				Delegate:        "codex",
				EndpointProfile: "local",
				RepoID:          "nerv",
				Responsibility:  "IDE integration",
				WorkspaceIDs:    []string{"ws-main"},
				UpdatedExistingRoles: []OrgProvisionRoleUpdate{
					{SeatID: "core-dev", Before: "Core", After: "Core (excl. IDE)"},
				},
				Now: time.Date(2026, 12, 14, 12, 0, 0, 0, time.UTC),
				NotifyRoleChange: func(context.Context, zone.Zone, string, string) error {
					notifyCount.Add(1)
					return nil
				},
			}

			// First attempt: simulate process crash right after crashStep
			crashErr := errors.New("simulated process crash after " + crashStep)
			req1 := baseReq
			req1.AfterStepHook = func(step string) error {
				if step == crashStep {
					return crashErr
				}
				return nil
			}
			if _, err := svc1.ExecuteOrRecoverOrgProvision(ctx, req1); !errors.Is(err, crashErr) {
				t.Fatalf("expected simulated crash error after %s, got %v", crashStep, err)
			}

			// Re-open brand new store & service (true process restart!)
			svc2, st2 := setupOrgProvisionService(t, stateDir, repoDir)
			if !svc2.IsSeatProvisionIncomplete(ctx, zone.Secure, "ide-specialist") {
				t.Fatalf("expected seat to be marked incomplete before recovery completes")
			}

			// Concurrent double-approval / recovery calls after restart (past crashed instance's lease)
			recoverReq := baseReq
			recoverReq.Now = baseReq.Now.Add(10 * time.Minute)
			var wg sync.WaitGroup
			errs := make([]error, 2)
			recs := make([]OrgProvisionRecord, 2)
			for i := 0; i < 2; i++ {
				wg.Add(1)
				go func(idx int) {
					defer wg.Done()
					recs[idx], errs[idx] = svc2.ExecuteOrRecoverOrgProvision(ctx, recoverReq)
				}(i)
			}
			wg.Wait()
			for i, err := range errs {
				if err != nil {
					t.Fatalf("recovery call %d failed: %v", i, err)
				}
				if recs[i].State != OrgProvisionStateCompleted {
					t.Fatalf("recovery call %d state = %q, want completed", i, recs[i].State)
				}
			}

			// Verify invariants:
			// 1. Exactly 1 new seat registered (total 2: core-dev + ide-specialist)
			seats, err := svc2.ListSeats(ctx, zone.Secure)
			if err != nil || len(seats) != 2 || seats["ide-specialist"].SeatID != "ide-specialist" {
				t.Fatalf("expected exactly 2 seats including ide-specialist, got %+v err=%v", seats, err)
			}
			// 2. Seat no longer marked incomplete
			if svc2.IsSeatProvisionIncomplete(ctx, zone.Secure, "ide-specialist") {
				t.Fatalf("seat should not be incomplete after completed recovery")
			}
			// 3. Workspace contains ide-specialist once
			ws, _ := svc2.Workspace("ws-main")
			if !slices.Contains(ws.Seats, "ide-specialist") {
				t.Fatalf("ws-main missing ide-specialist: %v", ws.Seats)
			}
			// 4. TeamRoles synced accurately
			roles, _ := svc2.TeamRoles(zone.Secure)
			if len(roles.Duties("ide-specialist")) != 1 || roles.Duties("ide-specialist")[0] != "IDE integration" {
				t.Fatalf("unexpected ide-specialist duties: %v (roster=%q)", roles.Duties("ide-specialist"), roles.Text)
			}
			// 5. Role-change notification fired exactly once across crash + double recovery
			if got := notifyCount.Load(); got != 1 {
				t.Fatalf("notifyCount = %d, want 1", got)
			}
			// 6. Exactly 1 org.provision.completed event in global.jsonl
			evs, _ := st2.ReadGlobal(ctx, zone.Secure, zone.Secure, 0)
			completedEvents := 0
			for _, ev := range evs {
				if ev.Type == ledger.OrgProvisionCompleted {
					completedEvents++
				}
			}
			if completedEvents != 1 {
				t.Fatalf("org.provision.completed count = %d, want 1", completedEvents)
			}
		})
	}
}

func TestOrgProvision_CollisionDoesNotBlockPreExistingHealthySeatAndNonProvisionRejected(t *testing.T) {
	// Real-time 90ms heartbeat lease test; keep sequential to avoid scheduler jitter flakes.
	ctx := context.Background()
	st, err := jsonl.New(t.TempDir())
	if err != nil {
		t.Fatalf("jsonl.New: %v", err)
	}
	svc := NewService(st, declass.New()).
		WithEndpoints([]zone.EndpointProfile{{Name: "local", Zone: zone.Secure, ApprovedForSecure: true}})
	svc.WithWorkspaces(map[string]workspace.Workspace{
		"ws-nerv": {ID: "ws-nerv", Seats: []string{"healthy-seat"}},
	})
	ep := zone.EndpointProfile{Name: "local", Zone: zone.Secure, ApprovedForSecure: true}
	if err := svc.ProvisionSeat(ctx, archetype.Seat{
		SeatID: "healthy-seat", ArchetypeID: archetype.BackendDev, Zone: zone.Secure,
		Delegate: "codex", EndpointProfile: "local", AllowedNamespaces: []string{"services/**"}, Instructions: "pre-existing healthy seat",
	}, ep); err != nil {
		t.Fatalf("ProvisionSeat pre-existing: %v", err)
	}

	// Colliding proposal targeting "healthy-seat" fails preflight with ErrProvisionSeatIDConflict.
	_, err = svc.ExecuteOrRecoverOrgProvision(ctx, OrgProvisionRequest{
		ProposalID:      "orgprop_collide",
		ApprovedVersion: 1,
		ApprovedHash:    "hash_collide",
		Zone:            zone.Secure,
		LocalNodeID:     "node-1",
		TargetNode:      "node-1",
		SeatID:          "healthy-seat",
		ArchetypeID:     string(archetype.BackendDev),
		Delegate:        "codex",
		EndpointProfile: "local",
		WorkspaceIDs:    []string{"ws-nerv"},
	})
	if !errors.Is(err, ErrProvisionSeatIDConflict) {
		t.Fatalf("expected ErrProvisionSeatIDConflict, got %v", err)
	}
	// Pre-existing healthy seat MUST NOT be blocked by the failed colliding proposal!
	if svc.IsSeatProvisionIncomplete(ctx, zone.Secure, "healthy-seat") {
		t.Fatalf("pre-existing healthy-seat must not be blocked by a colliding proposal failure")
	}

	// Non-provision_seat approved proposal MUST be rejected by ExecuteApprovedOrgProposal.
	keepProp, err := svc.CreateOrReviseOrgProposal(ctx, CreateOrgProposalRequest{
		Scope:          OrgProposalScope{NodeID: "node-1", Zone: zone.Secure, WorkspaceID: "ws-nerv"},
		ActionKind:     OrgActionMultiSession,
		Title:          "Use multi-session",
		TargetNode:     "node-1",
		ProposedConfig: OrgSeatChangeConfig{SeatID: "healthy-seat", Zone: zone.Secure, EndpointProfile: "local"},
	})
	if err != nil {
		t.Fatalf("create multi_session proposal: %v", err)
	}
	if _, err := svc.DecideOrgProposal(ctx, DecideOrgProposalRequest{
		Zone: zone.Secure, ProposalID: keepProp.ProposalID, Action: "approve",
		ExpectedVersion: keepProp.Version, ExpectedConfigHash: keepProp.ConfigHash, TargetNode: "node-1", Actor: "admin",
	}); err != nil {
		t.Fatalf("approve multi_session proposal: %v", err)
	}
	if _, err := svc.ExecuteApprovedOrgProposal(ctx, zone.Secure, keepProp.ProposalID, keepProp.Version, "admin", OrgProvisionHooks{}); !errors.Is(err, ErrOrgProposalNotProvisionable) {
		t.Fatalf("expected ErrOrgProposalNotProvisionable for multi_session proposal, got %v", err)
	}

	// Approved provision_seat proposal that never started MUST be recovered by RecoverIncompleteOrgProvisions.
	localHost := localProvisionNodeID("")
	unstartedProp, err := svc.CreateOrReviseOrgProposal(ctx, CreateOrgProposalRequest{
		Scope:      OrgProposalScope{NodeID: localHost, Zone: zone.Secure, WorkspaceID: "ws-nerv"},
		ActionKind: OrgActionProvisionSeat,
		Title:      "Unstarted approved seat",
		TargetNode: localHost,
		ProposedConfig: OrgSeatChangeConfig{
			SeatID: "recovered-unstarted", ArchetypeID: string(archetype.BackendDev), Zone: zone.Secure,
			Delegate: "codex", EndpointProfile: "local", WorkspaceIDs: []string{"ws-nerv"}, Responsibility: "Recovered",
		},
	})
	if err != nil {
		t.Fatalf("create unstarted proposal: %v", err)
	}
	if _, err := svc.DecideOrgProposal(ctx, DecideOrgProposalRequest{
		Zone: zone.Secure, ProposalID: unstartedProp.ProposalID, Action: "approve",
		ExpectedVersion: unstartedProp.Version, ExpectedConfigHash: unstartedProp.ConfigHash, TargetNode: localHost, Actor: "admin",
	}); err != nil {
		t.Fatalf("approve unstarted proposal: %v", err)
	}
	recovered, rErr := svc.RecoverIncompleteOrgProvisions(ctx, OrgProvisionHooks{})
	if rErr != nil {
		t.Fatalf("RecoverIncompleteOrgProvisions: %v", rErr)
	}
	foundRecovered := false
	for _, r := range recovered {
		if r.SeatID == "recovered-unstarted" && r.State == OrgProvisionStateCompleted {
			foundRecovered = true
		}
	}
	if !foundRecovered {
		t.Fatalf("expected unstarted approved proposal to be recovered and completed, got %+v", recovered)
	}

	// Periodic heartbeat lease extension during a long-running step.
	hbProp, err := svc.CreateOrReviseOrgProposal(ctx, CreateOrgProposalRequest{
		Scope:      OrgProposalScope{NodeID: localHost, Zone: zone.Secure, WorkspaceID: "ws-nerv"},
		ActionKind: OrgActionProvisionSeat,
		Title:      "Heartbeat test seat",
		TargetNode: localHost,
		ProposedConfig: OrgSeatChangeConfig{
			SeatID: "hb-seat", ArchetypeID: string(archetype.BackendDev), Zone: zone.Secure,
			Delegate: "codex", EndpointProfile: "local", WorkspaceIDs: []string{"ws-nerv"}, Responsibility: "Heartbeat",
		},
	})
	if err != nil {
		t.Fatalf("create hbProp: %v", err)
	}
	if _, err := svc.DecideOrgProposal(ctx, DecideOrgProposalRequest{
		Zone: zone.Secure, ProposalID: hbProp.ProposalID, Action: "approve",
		ExpectedVersion: hbProp.Version, ExpectedConfigHash: hbProp.ConfigHash, TargetNode: localHost, Actor: "admin",
	}); err != nil {
		t.Fatalf("approve hbProp: %v", err)
	}
	hbRec, err := svc.ExecuteOrRecoverOrgProvision(ctx, OrgProvisionRequest{
		ProposalID: hbProp.ProposalID, ApprovedVersion: hbProp.Version, ApprovedHash: hbProp.ConfigHash,
		Zone: zone.Secure, LocalNodeID: localHost, TargetNode: localHost,
		SeatID: "hb-seat", ArchetypeID: string(archetype.BackendDev), Delegate: "codex", EndpointProfile: "local",
		WorkspaceIDs: []string{"ws-nerv"}, LeaseDuration: 90 * time.Millisecond,
		PersistWorkspaceSeat: func(context.Context, string, string) error {
			time.Sleep(110 * time.Millisecond)
			return nil
		},
	})
	if err != nil || hbRec.State != OrgProvisionStateCompleted {
		t.Fatalf("heartbeat provision failed: %+v err=%v", hbRec, err)
	}
	evs, _ := st.ReadGlobal(ctx, zone.Secure, zone.Secure, 0)
	hbCount := 0
	for _, ev := range evs {
		if ev.Type == ledger.OrgProvisionStepStarted && strings.Contains(string(ev.Data), ":heartbeat") {
			hbCount++
		}
	}
	if hbCount == 0 {
		t.Fatalf("expected at least 1 CAS heartbeat lease extension during slow step, got 0")
	}
}

func TestOrgProvisionLostLeaseCancelsStep(t *testing.T) {
	// Real-time lease cancellation test; keep sequential to avoid scheduler jitter flakes.
	svc, st := setupOrgProvisionService(t, t.TempDir(), t.TempDir())
	ctx := t.Context()
	req := OrgProvisionRequest{Zone: zone.Secure, ProposalID: "lost", ApprovedVersion: 1, SeatID: "lease-seat", ArchetypeID: string(archetype.BackendDev), Delegate: "codex", EndpointProfile: "local", WorkspaceIDs: []string{"ws-main"}, LeaseDuration: 300 * time.Millisecond}
	req.PersistWorkspaceSeat = func(work context.Context, ws, seat string) error {
		rows, err := svc.ListOrgProvisions(ctx, zone.Secure)
		if err != nil || len(rows) != 1 {
			t.Fatal("missing reservation", err)
		}
		next := rows[0]
		next.OwnerInstanceID = "replacement"
		next.LeaseUntil = time.Now().Add(time.Minute)
		raw, _ := json.Marshal(next)
		if _, err := st.AppendGlobal(ctx, zone.Secure, ledger.Event{Type: ledger.OrgProvisionStarted, Zone: zone.Secure, TS: time.Now(), Data: raw}); err != nil {
			t.Fatal(err)
		}
		select {
		case <-work.Done():
			return work.Err()
		case <-time.After(3 * time.Second):
			return errors.New("heartbeat did not stop worker")
		}
	}
	if _, err := svc.ExecuteOrRecoverOrgProvision(ctx, req); !errors.Is(err, ErrProvisionInProgress) {
		t.Fatalf("expected lost lease, got %v", err)
	}
	rows, err := svc.ListOrgProvisions(ctx, zone.Secure)
	if err != nil || len(rows) != 1 || rows[0].OwnerInstanceID != "replacement" || rows[0].State != OrgProvisionStateStarted {
		t.Fatalf("former owner overwrote replacement: %+v %v", rows, err)
	}
}
