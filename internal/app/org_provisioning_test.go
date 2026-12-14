package app

import (
	"context"
	"errors"
	"slices"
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
