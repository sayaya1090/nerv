package app

import (
	"context"
	"path/filepath"
	"strings"
	"sync"
	"testing"

	"github.com/sayaya1090/nerv/internal/adapter/cell"
	"github.com/sayaya1090/nerv/internal/adapter/gitrepo"
	"github.com/sayaya1090/nerv/internal/adapter/store/jsonl"
	"github.com/sayaya1090/nerv/internal/core/archetype"
	"github.com/sayaya1090/nerv/internal/core/workspace"
	"github.com/sayaya1090/nerv/internal/core/zone"
	"github.com/sayaya1090/nerv/internal/port"
)

func TestSolveCaseAutonomously_RolloverOversizedContextSession(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	root := t.TempDir()
	repo := initTempGitRepo(t, root)
	st, err := jsonl.New(filepath.Join(root, "state"))
	if err != nil {
		t.Fatal(err)
	}
	cp, err := cell.NewMultiRepoProvider(map[string]string{"nerv": repo}, "nerv", filepath.Join(root, "cells"))
	if err != nil {
		t.Fatal(err)
	}

	var mu sync.Mutex
	nextLastIn := 30000

	del := &worktreeCloseAndTodoDelegate{
		onExecute: func(_ context.Context, _ port.ExecuteRequest) (port.RunOutput, error) {
			mu.Lock()
			lastIn := nextLastIn
			mu.Unlock()
			return port.RunOutput{
				Text:       "작업 완료",
				TokensUsed: lastIn + 500,
				CacheUsage: &port.CacheUsage{
					InputTokens:     lastIn * 2,
					ReadTokens:      lastIn,
					OutputTokens:    500,
					LastInputTokens: lastIn,
				},
			}, nil
		},
	}

	ep := zone.EndpointProfile{
		Name:              "local",
		Zone:              zone.Secure,
		ApprovedForSecure: true,
		Harnesses:         []string{"magi"},
		BaseURL:           "https://gw.local/v1",
		FallbackModel:     "m-100k",
		Models:            []zone.EndpointModel{{Name: "m-100k", ContextTokens: 100000}},
	}
	svc := NewService(st, nil).WithRepositoryPorts(gitrepo.Local()).
		WithExecutionEngine(cp, nil, map[string]port.DelegateAdapter{"magi": del}).
		WithEndpointAuthAvailability(func(zone.EndpointProfile) bool { return true })
	svc.WithEndpoints([]zone.EndpointProfile{ep})
	svc.WithJudges(map[zone.Zone]port.JudgmentProvider{zone.Secure: &judgeContextSpy{}})
	svc.WithWorkspaces(map[string]workspace.Workspace{
		"nerv": {ID: "nerv", Name: "NERV", Repositories: []string{"nerv"}, Seats: []string{"MAGI"}},
	})

	if err := svc.ProvisionSeat(ctx, archetype.Seat{
		SeatID: "MAGI", ArchetypeID: archetype.CodeReadWrite, Zone: zone.Secure, RepoID: "nerv",
		EndpointProfile: "local", Delegate: "magi", Model: "m-100k", AllowedNamespaces: []string{"services/**"},
	}, ep); err != nil {
		t.Fatal(err)
	}

	primarySess := workspace.SeatSessionID("nerv", "MAGI")

	// 1. First case runs with 30k context (< 70% of 100k = 70k).
	if _, err := svc.OpenCaseWithOptions(ctx, OpenCaseOptions{
		ID: "CASE-R1", Goal: "1차 작업", Zone: zone.Secure, WorkspaceID: "nerv", AssignedSeat: "MAGI", MaxMinutes: 30, MaxCostUSD: 2.0,
	}); err != nil {
		t.Fatal(err)
	}
	res1, err := svc.SolveCaseAutonomously(ctx, AutonomousSolveRequest{CaseID: "CASE-R1", SeatID: "MAGI"})
	if err != nil {
		t.Fatalf("CASE-R1 solve: %v", err)
	}

	// 2. Second case starts while primary session is 30k (< 70k) -> should REUSE primarySess, then leave it at 85k (>= 70k)!
	mu.Lock()
	nextLastIn = 85000
	mu.Unlock()
	if _, err := svc.OpenCaseWithOptions(ctx, OpenCaseOptions{
		ID: "CASE-R2", Goal: "2차 작업", Zone: zone.Secure, WorkspaceID: "nerv", AssignedSeat: "MAGI", MaxMinutes: 30, MaxCostUSD: 2.0,
	}); err != nil {
		t.Fatal(err)
	}
	res2, err := svc.SolveCaseAutonomously(ctx, AutonomousSolveRequest{CaseID: "CASE-R2", SeatID: "MAGI"})
	if err != nil {
		t.Fatalf("CASE-R2 solve: %v", err)
	}

	// 3. Third (brand-new) case starts while primary session is 85k (>= 70k) -> MUST roll over to a fresh workspace-prefixed session!
	if _, err := svc.OpenCaseWithOptions(ctx, OpenCaseOptions{
		ID: "CASE-R3", Goal: "3차 작업", Zone: zone.Secure, WorkspaceID: "nerv", AssignedSeat: "MAGI", MaxMinutes: 30, MaxCostUSD: 2.0,
	}); err != nil {
		t.Fatal(err)
	}
	res3, err := svc.SolveCaseAutonomously(ctx, AutonomousSolveRequest{CaseID: "CASE-R3", SeatID: "MAGI"})
	if err != nil {
		t.Fatalf("CASE-R3 solve: %v", err)
	}

	// 4. Follow-up re-run on CASE-R3 (which already has an output at 85k) MUST NOT roll over mid-case.
	res3Follow, err := svc.SolveCaseAutonomously(ctx, AutonomousSolveRequest{CaseID: "CASE-R3", SeatID: "MAGI", Prompt: "추가 확인"})
	if err != nil {
		t.Fatalf("CASE-R3 follow-up solve: %v", err)
	}

	if res1.SessionID != primarySess || res2.SessionID != primarySess {
		t.Fatalf("expected R1 and R2 to use primary session %q, got %q and %q", primarySess, res1.SessionID, res2.SessionID)
	}
	if res3.SessionID == primarySess || !strings.HasPrefix(res3.SessionID, primarySess+"-r") {
		t.Fatalf("expected R3 to roll over to fresh %s-r* session, got %q", primarySess, res3.SessionID)
	}
	if res3Follow.SessionID != res3.SessionID {
		t.Fatalf("expected R3 follow-up to stay on rolled session %q, got %q", res3.SessionID, res3Follow.SessionID)
	}
}
