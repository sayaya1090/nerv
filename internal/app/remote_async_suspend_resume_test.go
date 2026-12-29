package app

import (
	"context"
	"encoding/json"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/sayaya1090/nerv/internal/adapter/gitrepo"
	"github.com/sayaya1090/nerv/internal/adapter/store/jsonl"
	"github.com/sayaya1090/nerv/internal/core/archetype"
	"github.com/sayaya1090/nerv/internal/core/caseflow"
	"github.com/sayaya1090/nerv/internal/core/workspace"
	"github.com/sayaya1090/nerv/internal/core/zone"
	"github.com/sayaya1090/nerv/internal/port"
)

type fakeAsyncRemotePeers struct {
	mu           sync.Mutex
	seatsByScope map[string][]port.RemoteSeat
	submitted    []port.RemoteRequest
	pollReplies  map[string]port.RemoteReply
}

func (f *fakeAsyncRemotePeers) RemoteSeats(_ zone.Zone, project string) []port.RemoteSeat {
	f.mu.Lock()
	defer f.mu.Unlock()
	return append([]port.RemoteSeat(nil), f.seatsByScope[project]...)
}

func (f *fakeAsyncRemotePeers) Submit(_ context.Context, _ string, task port.RemoteRequest) (port.RemoteSubmitResult, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.submitted = append(f.submitted, task)
	return port.RemoteSubmitResult{Status: "pending"}, nil
}

func (f *fakeAsyncRemotePeers) Poll(_ context.Context, _ string, task port.RemoteRequest) (port.RemoteReply, bool, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if rep, ok := f.pollReplies[task.ID]; ok {
		return rep, true, nil
	}
	return port.RemoteReply{}, false, nil
}

func (f *fakeAsyncRemotePeers) Collect(_ context.Context, _ string, _ port.RemoteRequest) (string, bool, error) {
	panic("blocking Collect must not be called in async Submit+Poll mode")
}

type asyncRemoteTestDelegate struct {
	mu          sync.Mutex
	consultFunc func(ctx context.Context, req port.ConsultRequest) (port.RunOutput, error)
}

func (d *asyncRemoteTestDelegate) Probe(context.Context) (port.ProbeResult, error) {
	return port.ProbeResult{Delegate: "async-spy", Healthy: true}, nil
}

func (d *asyncRemoteTestDelegate) Consult(ctx context.Context, req port.ConsultRequest) (port.RunOutput, error) {
	return d.consultFunc(ctx, req)
}

func (d *asyncRemoteTestDelegate) Execute(context.Context, port.ExecuteRequest) (port.RunOutput, error) {
	return port.RunOutput{}, nil
}

func (d *asyncRemoteTestDelegate) Verify(context.Context, port.VerifyRequest) (port.RunOutput, error) {
	return port.RunOutput{}, nil
}

func (d *asyncRemoteTestDelegate) Interrupt(context.Context, string) error { return nil }
func (d *asyncRemoteTestDelegate) ModelFamily() string                     { return "test" }
func (d *asyncRemoteTestDelegate) Name() string                            { return "async-spy" }

func TestRemoteHandoffReleasesSeatLockForOtherCasesAndAutoResumesOnReply(t *testing.T) {
	t.Parallel()
	ctx := t.Context()
	store, err := jsonl.New(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	svc := NewService(store, nil).WithRepositoryPorts(gitrepo.Local())
	svc.stateRoot = t.TempDir()
	svc.WithWorkspaces(map[string]workspace.Workspace{
		"ws-nerv": {ID: "ws-nerv", Name: "NERV", Seats: []string{"owner"}},
	})
	remote := &fakeAsyncRemotePeers{
		seatsByScope: map[string][]port.RemoteSeat{
			"ws-nerv": {{Node: "node-staging", Seat: "staging-qa", Role: "스테이징 검증", Environment: "staging", Fingerprint: "fp-stg"}},
		},
		pollReplies: map[string]port.RemoteReply{},
	}
	svc.ConfigureRemotePeers(remote)

	ep := zone.EndpointProfile{Name: "local", Zone: zone.Secure, ApprovedForSecure: true}
	if err := svc.ProvisionSeat(ctx, archetype.Seat{
		SeatID:            "owner",
		ArchetypeID:       archetype.BackendDev,
		Zone:              zone.Secure,
		EndpointProfile:   "local",
		Delegate:          "async-spy",
		Folder:            t.TempDir(),
		AllowedNamespaces: []string{"services/**"},
	}, ep); err != nil {
		t.Fatal(err)
	}

	var mu sync.Mutex
	var case1Turns int
	var case1Delivered bool
	var case2Completed bool
	var c2ID string
	del := &asyncRemoteTestDelegate{
		consultFunc: func(callCtx context.Context, req port.ConsultRequest) (port.RunOutput, error) {
			mu.Lock()
			isCase2 := c2ID != "" && strings.HasPrefix(req.RunID, c2ID+"-")
			mu.Unlock()
			if isCase2 {
				mu.Lock()
				case2Completed = true
				mu.Unlock()
				return port.RunOutput{Text: "case 2 finished while case 1 awaited remote"}, nil
			}
			if strings.Contains(req.Prompt, "staging all green") {
				mu.Lock()
				case1Delivered = true
				mu.Unlock()
				return port.RunOutput{Text: "final verification report with staging all green"}, nil
			}
			mu.Lock()
			case1Turns++
			turn := case1Turns
			mu.Unlock()
			if turn == 1 {
				tool := port.CasePeerTools(callCtx)
				args, _ := json.Marshal(map[string]any{
					"key":      "stg-check",
					"node":     "node-staging",
					"seat":     "staging-qa",
					"request":  "verify staging",
					"expected": "pass/fail",
				})
				if _, err := tool(callCtx, "request_work", args); err != nil {
					return port.RunOutput{}, err
				}
				// Agent continues doing independent work in Case 1 before ending its turn.
				return port.RunOutput{Text: "local checks complete; waiting for remote staging reply"}, nil
			}
			return port.RunOutput{Text: "unexpected prompt: " + req.Prompt}, nil
		},
	}
	svc.WithExecutionEngine(&spyCellProvider{dir: t.TempDir()}, nil, map[string]port.DelegateAdapter{"async-spy": del})

	c1, err := svc.OpenCaseWithOptions(ctx, OpenCaseOptions{
		AutoGenerateID: true,
		WorkspaceID:    "ws-nerv",
		Zone:           zone.Secure,
		Goal:           "CASE-1-REMOTE",
		AssignedSeat:   "owner",
		MaxMinutes:     30,
		MaxCostUSD:     2,
		VerificationTarget: &caseflow.VerificationTarget{
			ReleaseID:   "REL-1",
			MilestoneID: "ms-stg",
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	c2, err := svc.OpenCaseWithOptions(ctx, OpenCaseOptions{
		AutoGenerateID: true,
		WorkspaceID:    "ws-nerv",
		Zone:           zone.Secure,
		Goal:           "CASE-2-OTHER",
		AssignedSeat:   "owner",
		MaxMinutes:     30,
		MaxCostUSD:     2,
		VerificationTarget: &caseflow.VerificationTarget{
			ReleaseID:   "REL-2",
			MilestoneID: "ms-other",
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	mu.Lock()
	c2ID = c2.ID
	mu.Unlock()

	// 1. Run Case 1: submits remote handoff, finishes local work, and immediately suspends (releasing seat lock!).
	res1, err := svc.SolveCaseAutonomously(ctx, AutonomousSolveRequest{CaseID: c1.ID, SeatID: "owner"})
	if err != nil {
		t.Fatalf("SolveCaseAutonomously(c1): %v", err)
	}
	if res1.ResultingHillState == caseflow.Verified {
		t.Fatalf("expected Case 1 to remain awaiting remote reply, not Verified yet")
	}
	remote.mu.Lock()
	if len(remote.submitted) != 1 {
		remote.mu.Unlock()
		t.Fatalf("expected 1 submitted remote handoff, got %d", len(remote.submitted))
	}
	subTask := remote.submitted[0]
	remote.mu.Unlock()

	// 2. While Case 1 is waiting for remote reply, the EXACT SAME seat runs Case 2 immediately without blocking!
	if _, err := svc.SolveCaseAutonomously(ctx, AutonomousSolveRequest{CaseID: c2.ID, SeatID: "owner"}); err != nil {
		t.Fatalf("expected Case 2 on same seat to run freely while Case 1 awaits remote reply, got %v", err)
	}
	if !case2Completed {
		t.Fatal("expected Case 2 to complete while Case 1 awaited remote reply")
	}

	// 3. Deliver remote reply via HandleRemoteHandoffReply (and verify duplicate callback is idempotent).
	resumedCh := make(chan string, 2)
	svc.SetRemoteResumeCallback(func(caseID, seatID, sessionID string) {
		resumedCh <- caseID
		go func() {
			_, _ = svc.SolveCaseAutonomously(ctx, AutonomousSolveRequest{CaseID: caseID, SeatID: seatID, SessionID: sessionID})
		}()
	})
	reply := port.RemoteReply{
		Node:    "node-staging",
		ID:      subTask.ID,
		Parent:  c1.ID,
		Seat:    "staging-qa",
		Project: "ws-nerv",
		Zone:    zone.Secure,
		Status:  "returned",
		Result:  "staging all green",
	}
	applied, err := svc.HandleRemoteHandoffReply(ctx, reply)
	if err != nil || !applied {
		t.Fatalf("HandleRemoteHandoffReply: applied=%v err=%v", applied, err)
	}
	// Duplicate callback must be an idempotent no-op.
	if dupApplied, err := svc.HandleRemoteHandoffReply(ctx, reply); err != nil || dupApplied {
		t.Fatalf("expected duplicate reply to be idempotent no-op, got applied=%v err=%v", dupApplied, err)
	}

	select {
	case gotID := <-resumedCh:
		if gotID != c1.ID {
			t.Fatalf("expected resume for %s, got %s", c1.ID, gotID)
		}
	case <-time.After(3 * time.Second):
		t.Fatal("timed out waiting for automatic case resume callback")
	}

	// Wait briefly for the resumed Case 1 goroutine to finish and reach Verified.
	deadline := time.Now().Add(5 * time.Second)
	for time.Now().Before(deadline) {
		loaded, err := svc.LoadCase(ctx, c1.ID)
		if err == nil && loaded.State == caseflow.Verified {
			break
		}
		time.Sleep(25 * time.Millisecond)
	}
	loaded, err := svc.LoadCase(ctx, c1.ID)
	mu.Lock()
	delivered := case1Delivered
	mu.Unlock()
	if err != nil || loaded.State != caseflow.Verified || !delivered {
		t.Fatalf("expected Case 1 to auto-resume, receive remote reply, and reach Verified; state=%v delivered=%v err=%v", loaded.State, delivered, err)
	}
}

func TestPollPendingRemoteHandoffsFallbackResumesCase(t *testing.T) {
	t.Parallel()
	ctx := t.Context()
	store, err := jsonl.New(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	svc := NewService(store, nil).WithRepositoryPorts(gitrepo.Local())
	svc.stateRoot = t.TempDir()
	svc.WithWorkspaces(map[string]workspace.Workspace{
		"ws-nerv": {ID: "ws-nerv", Name: "NERV", Seats: []string{"owner"}},
	})
	remote := &fakeAsyncRemotePeers{
		seatsByScope: map[string][]port.RemoteSeat{
			"ws-nerv": {{Node: "node-staging", Seat: "staging-qa", Role: "스테이징 검증", Environment: "staging", Fingerprint: "fp-stg"}},
		},
		pollReplies: map[string]port.RemoteReply{},
	}
	svc.ConfigureRemotePeers(remote)

	ep := zone.EndpointProfile{Name: "local", Zone: zone.Secure, ApprovedForSecure: true}
	if err := svc.ProvisionSeat(ctx, archetype.Seat{
		SeatID:            "owner",
		ArchetypeID:       archetype.BackendDev,
		Zone:              zone.Secure,
		EndpointProfile:   "local",
		Delegate:          "async-spy",
		Folder:            t.TempDir(),
		AllowedNamespaces: []string{"services/**"},
	}, ep); err != nil {
		t.Fatal(err)
	}
	del := &asyncRemoteTestDelegate{
		consultFunc: func(callCtx context.Context, req port.ConsultRequest) (port.RunOutput, error) {
			tool := port.CasePeerTools(callCtx)
			args, _ := json.Marshal(map[string]any{
				"key":      "poll-check",
				"node":     "node-staging",
				"seat":     "staging-qa",
				"request":  "verify via poll fallback",
				"expected": "ok",
			})
			if _, err := tool(callCtx, "request_work", args); err != nil {
				return port.RunOutput{}, err
			}
			return port.RunOutput{Text: "submitted and waiting"}, nil
		},
	}
	svc.WithExecutionEngine(&spyCellProvider{dir: t.TempDir()}, nil, map[string]port.DelegateAdapter{"async-spy": del})

	c, err := svc.OpenCaseWithOptions(ctx, OpenCaseOptions{
		AutoGenerateID: true,
		WorkspaceID:    "ws-nerv",
		Zone:           zone.Secure,
		Goal:           "CASE-POLL-FALLBACK",
		AssignedSeat:   "owner",
		MaxMinutes:     30,
		MaxCostUSD:     2,
		VerificationTarget: &caseflow.VerificationTarget{
			ReleaseID:   "REL-POLL",
			MilestoneID: "ms-poll",
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := svc.SolveCaseAutonomously(ctx, AutonomousSolveRequest{CaseID: c.ID, SeatID: "owner"}); err != nil {
		t.Fatal(err)
	}
	subTask := remote.submitted[0]

	// While remote is still pending, PollPendingRemoteHandoffs returns 0.
	if n := svc.PollPendingRemoteHandoffs(ctx); n != 0 {
		t.Fatalf("expected 0 resumed while remote still pending, got %d", n)
	}

	// Remote finishes (Push couldn't reach us): Poll fallback picks it up and triggers resume.
	resumedID := ""
	svc.SetRemoteResumeCallback(func(caseID, _, _ string) { resumedID = caseID })
	remote.mu.Lock()
	remote.pollReplies[subTask.ID] = port.RemoteReply{
		Node:    "node-staging",
		ID:      subTask.ID,
		Parent:  c.ID,
		Seat:    "staging-qa",
		Project: "ws-nerv",
		Zone:    zone.Secure,
		Status:  "returned",
		Result:  "polled green",
	}
	remote.mu.Unlock()

	if n := svc.PollPendingRemoteHandoffs(ctx); n != 1 || resumedID != c.ID {
		t.Fatalf("expected PollPendingRemoteHandoffs to resume %s (n=1), got n=%d resumedID=%q", c.ID, n, resumedID)
	}
}

func TestAsyncRemoteHandoffDeadlineLeavesClockSkewMargin(t *testing.T) {
	t.Parallel()
	ctx := t.Context()
	store, err := jsonl.New(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	svc := NewService(store, nil).WithRepositoryPorts(gitrepo.Local())
	svc.stateRoot = t.TempDir()
	svc.WithWorkspaces(map[string]workspace.Workspace{
		"ws-nerv": {ID: "ws-nerv", Name: "NERV", Seats: []string{"owner"}},
	})
	remote := &fakeAsyncRemotePeers{
		seatsByScope: map[string][]port.RemoteSeat{
			"ws-nerv": {{Node: "node-staging", Seat: "staging-qa", Role: "QA", Environment: "staging", Fingerprint: "fp-stg"}},
		},
		pollReplies: map[string]port.RemoteReply{},
	}
	svc.ConfigureRemotePeers(remote)

	ep := zone.EndpointProfile{Name: "local", Zone: zone.Secure, ApprovedForSecure: true}
	if err := svc.ProvisionSeat(ctx, archetype.Seat{
		SeatID:            "owner",
		ArchetypeID:       archetype.BackendDev,
		Zone:              zone.Secure,
		EndpointProfile:   "local",
		Delegate:          "async-spy",
		Folder:            t.TempDir(),
		AllowedNamespaces: []string{"services/**"},
	}, ep); err != nil {
		t.Fatal(err)
	}
	del := &asyncRemoteTestDelegate{
		consultFunc: func(callCtx context.Context, req port.ConsultRequest) (port.RunOutput, error) {
			tool := port.CasePeerTools(callCtx)
			args, _ := json.Marshal(map[string]any{
				"key":      "ttl-check",
				"node":     "node-staging",
				"seat":     "staging-qa",
				"request":  "verify ttl margin",
				"expected": "ok",
			})
			if _, err := tool(callCtx, "request_work", args); err != nil {
				return port.RunOutput{}, err
			}
			return port.RunOutput{Text: "submitted"}, nil
		},
	}
	svc.WithExecutionEngine(&spyCellProvider{dir: t.TempDir()}, nil, map[string]port.DelegateAdapter{"async-spy": del})

	c, err := svc.OpenCaseWithOptions(ctx, OpenCaseOptions{
		AutoGenerateID: true,
		WorkspaceID:    "ws-nerv",
		Zone:           zone.Secure,
		Goal:           "CASE-TTL-MARGIN",
		AssignedSeat:   "owner",
		MaxMinutes:     30,
		MaxCostUSD:     2,
		VerificationTarget: &caseflow.VerificationTarget{
			ReleaseID:   "REL-TTL",
			MilestoneID: "ms-ttl",
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	before := time.Now()
	if _, err := svc.SolveCaseAutonomously(ctx, AutonomousSolveRequest{CaseID: c.ID, SeatID: "owner"}); err != nil {
		t.Fatal(err)
	}
	after := time.Now()

	remote.mu.Lock()
	submitted := append([]port.RemoteRequest(nil), remote.submitted...)
	remote.mu.Unlock()
	if len(submitted) != 1 {
		t.Fatalf("expected 1 submitted remote request, got %d", len(submitted))
	}
	exp := submitted[0].Expires
	if exp.After(after.Add(23*time.Hour)) || exp.Before(before.Add(22*time.Hour+55*time.Minute)) {
		t.Fatalf("expected async remote handoff Expires around +23h (<= 23h for clock-skew margin), got %v (now=%v)", exp, after)
	}
}
