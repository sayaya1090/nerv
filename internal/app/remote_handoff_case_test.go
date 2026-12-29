package app

import (
	"errors"
	"strings"
	"testing"

	"github.com/sayaya1090/nerv/internal/adapter/gitrepo"
	"github.com/sayaya1090/nerv/internal/adapter/store/jsonl"
	"github.com/sayaya1090/nerv/internal/core/archetype"
	"github.com/sayaya1090/nerv/internal/core/delivery"
	"github.com/sayaya1090/nerv/internal/core/workspace"
	"github.com/sayaya1090/nerv/internal/core/zone"
	"github.com/sayaya1090/nerv/internal/port"
)

func TestConsultPublishedSeatCreatesDedicatedRemoteCaseAndBlocksRelease(t *testing.T) {
	t.Parallel()
	ctx := t.Context()
	store, err := jsonl.New(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	svc := NewService(store, nil).WithRepositoryPorts(gitrepo.Local())
	svc.stateRoot = t.TempDir()
	svc.WithWorkspaces(map[string]workspace.Workspace{
		"ws-staging": {ID: "ws-staging", Name: "Staging", Seats: []string{"staging-agent"}},
	})

	ep := zone.EndpointProfile{Name: "local", Zone: zone.Secure, ApprovedForSecure: true}
	if err := svc.ProvisionSeat(ctx, archetype.Seat{
		SeatID:            "staging-agent",
		ArchetypeID:       archetype.BackendDev,
		Zone:              zone.Secure,
		EndpointProfile:   "local",
		Delegate:          "spy",
		Folder:            t.TempDir(),
		AllowedNamespaces: []string{"services/**"},
	}, ep); err != nil {
		t.Fatal(err)
	}
	spy := &spyConsultDelegate{}
	svc.WithExecutionEngine(&spyCellProvider{dir: t.TempDir()}, nil, map[string]port.DelegateAdapter{"spy": spy})

	var createdCaseID string
	runCtx := port.WithRemoteHandoffContext(ctx, port.RemoteHandoffContext{
		Node:          "node-origin",
		OnCaseCreated: func(caseID string) { createdCaseID = caseID },
	})
	ans, err := svc.ConsultPublishedSeat(runCtx, port.RemoteRequest{
		ID:       "req-case-1",
		Parent:   "CASE-99",
		Seat:     "staging-agent",
		Project:  "ws-staging",
		Zone:     zone.Secure,
		Request:  "스테이징 헬스체크 및 버전 확인",
		Expected: "통과/실패 여부",
	})
	if err != nil {
		t.Fatalf("ConsultPublishedSeat: %v", err)
	}
	if strings.TrimSpace(ans) == "" {
		t.Fatal("expected non-empty consultation output")
	}
	if createdCaseID == "" {
		t.Fatal("expected OnCaseCreated callback to receive created remote case ID")
	}
	if spy.consultCalled == 0 || spy.executeCalled != 0 {
		t.Fatalf("expected strict read-only consult execution (consult=%d execute=%d)", spy.consultCalled, spy.executeCalled)
	}

	c, err := svc.LoadCase(ctx, createdCaseID)
	if err != nil {
		t.Fatalf("LoadCase(%s): %v", createdCaseID, err)
	}
	if c.RemoteHandoff == nil || c.RemoteHandoff.Node != "node-origin" || c.RemoteHandoff.HandoffID != "req-case-1" || c.RemoteHandoff.ParentCase != "CASE-99" || c.RemoteHandoff.Project != "ws-staging" {
		t.Fatalf("unexpected RemoteHandoff metadata: %+v", c.RemoteHandoff)
	}
	if c.WorkspaceID != "ws-staging" {
		t.Fatalf("expected WorkspaceID=ws-staging, got %q", c.WorkspaceID)
	}
	if c.AssignedSeat != "staging-agent" || c.AssignedSession == "" || c.AssignedSession == "default" || !strings.HasPrefix(c.AssignedSession, "remote-") {
		t.Fatalf("expected isolated remote- session, got seat=%q session=%q", c.AssignedSeat, c.AssignedSession)
	}
	// Fallback ConsultPublishedSeat (without cells) must still record CaseAgentOutputEntry on the created case.
	outs, outErr := svc.ListCaseAgentOutputs(ctx, createdCaseID, zone.Secure)
	if outErr != nil || len(outs) == 0 || !strings.Contains(outs[len(outs)-1].Excerpt, strings.TrimSpace(ans)) {
		t.Fatalf("expected ConsultPublishedSeat fallback to record case output on %s, got outs=%+v err=%v", createdCaseID, outs, outErr)
	}

	// Remote handoff cases must never be included in a Release.
	_, err = svc.PlanRelease(ctx, delivery.Release{
		ReleaseID:     "REL-BLOCK-REMOTE",
		WorkspaceID:   "ws-staging",
		Version:       "v1.0.0",
		Title:         "Blocked Release",
		Zone:          zone.Secure,
		IncludedCases: []string{createdCaseID},
		Deployment: delivery.DeploymentPlan{
			Environment:  delivery.EnvStaging,
			Strategy:     delivery.StrategyRolling,
			CandidateSHA: "deadbeef",
			RollbackRef:  "v0.9.9",
		},
	})
	if !errors.Is(err, ErrVerificationCaseNotReleasable) {
		t.Fatalf("expected ErrVerificationCaseNotReleasable for remote handoff case, got %v", err)
	}

	// Active run blocks archiving; idle remote handoff case can be archived cleanly.
	_, finish := svc.registerActiveRun(ctx, ActiveRunInfo{RunID: "live-remote", CaseID: createdCaseID, Zone: zone.Secure})
	if _, err := svc.SetCaseArchived(ctx, createdCaseID, true); err == nil {
		finish()
		t.Fatal("expected active remote handoff case to reject archiving")
	}
	finish()
	if meta, err := svc.SetCaseArchived(ctx, createdCaseID, true); err != nil || !meta.Archived {
		t.Fatalf("expected idle remote handoff case to archive cleanly, got %+v %v", meta, err)
	}
}
