package app_test

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/sayaya1090/nerv/internal/adapter/cell"
	"github.com/sayaya1090/nerv/internal/adapter/declass"
	"github.com/sayaya1090/nerv/internal/adapter/gitrepo"
	"github.com/sayaya1090/nerv/internal/adapter/store/jsonl"
	"github.com/sayaya1090/nerv/internal/app"
	"github.com/sayaya1090/nerv/internal/core/archetype"
	"github.com/sayaya1090/nerv/internal/core/caseflow"
	"github.com/sayaya1090/nerv/internal/core/pact"
	"github.com/sayaya1090/nerv/internal/core/zone"
	"github.com/sayaya1090/nerv/internal/port"
)

type steerRecordingDelegate struct {
	name       string
	family     string
	mu         sync.Mutex
	execFn     func(context.Context, port.ExecuteRequest) (port.RunOutput, error)
	consultFn  func(context.Context, port.ConsultRequest) (port.RunOutput, error)
	verifyFn   func(context.Context, port.VerifyRequest) (port.RunOutput, error)
	execCalls  []port.ExecuteRequest
	steerCalls []struct{ runID, directive string }
	steerFn    func(context.Context, string, string) error
}

func (d *steerRecordingDelegate) Name() string {
	if d.name != "" {
		return d.name
	}
	return "codex"
}
func (d *steerRecordingDelegate) ModelFamily() string {
	if d.family != "" {
		return d.family
	}
	return "openai-gpt"
}
func (d *steerRecordingDelegate) Probe(context.Context) (port.ProbeResult, error) {
	return port.ProbeResult{Delegate: d.Name(), Version: "1.0", ModelFamily: "openai-gpt", Healthy: true}, nil
}
func (d *steerRecordingDelegate) Consult(ctx context.Context, req port.ConsultRequest) (port.RunOutput, error) {
	if d.consultFn != nil {
		return d.consultFn(ctx, req)
	}
	return port.RunOutput{Text: "ok", ModelFamily: "openai-gpt"}, nil
}
func (d *steerRecordingDelegate) Execute(ctx context.Context, req port.ExecuteRequest) (port.RunOutput, error) {
	d.mu.Lock()
	d.execCalls = append(d.execCalls, req)
	d.mu.Unlock()
	if d.execFn != nil {
		return d.execFn(ctx, req)
	}
	return port.RunOutput{Text: "done", ModelFamily: "openai-gpt"}, nil
}
func (d *steerRecordingDelegate) Verify(ctx context.Context, req port.VerifyRequest) (port.RunOutput, error) {
	if d.verifyFn != nil {
		return d.verifyFn(ctx, req)
	}
	return port.RunOutput{
		Text:        "verified",
		ModelFamily: "openai-gpt",
		Verdict:     &port.VerifyVerdict{Passed: true, Summary: "ok"},
	}, nil
}
func (d *steerRecordingDelegate) Interrupt(context.Context, string) error { return nil }

// steerInFlightDelegate wraps steerRecordingDelegate and implements port.InFlightSteerer.
type steerInFlightDelegate struct {
	*steerRecordingDelegate
}

func (d *steerInFlightDelegate) SteerInFlight(ctx context.Context, runID, directive string) error {
	d.mu.Lock()
	d.steerCalls = append(d.steerCalls, struct{ runID, directive string }{runID: runID, directive: directive})
	d.mu.Unlock()
	if d.steerFn != nil {
		return d.steerFn(ctx, runID, directive)
	}
	return nil
}

func TestNudgeConsumedInLastTodoStepSameSessionAndWorkspace(t *testing.T) {
	t.Parallel()
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()

	repo, _ := initBillingRepo(t)
	store, err := jsonl.New(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	cells, err := cell.NewMultiRepoProvider(map[string]string{"billing": repo}, "billing", t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	ep := zone.EndpointProfile{Name: "local", Zone: zone.Secure, BaseURL: "http://127.0.0.1:11434/v1", ApprovedForSecure: true}
	del := &steerRecordingDelegate{name: "magi"}
	svc := app.NewService(store, declass.New()).WithRepositoryPorts(gitrepo.Local()).WithHomeDir(t.TempDir()).
		WithRepos(map[string]string{"billing": repo}).
		WithEndpoints([]zone.EndpointProfile{ep}).
		WithEndpointAuthAvailability(func(zone.EndpointProfile) bool { return true }).
		WithExecutionEngine(cells, nil, map[string]port.DelegateAdapter{"magi": del})

	if err := svc.ProvisionSeat(ctx, archetype.Seat{
		SeatID: "dev", Zone: zone.Secure, ArchetypeID: archetype.BackendDev, Delegate: "magi",
		EndpointProfile: ep.Name, RepoID: "billing", AllowedNamespaces: []string{"services/**"},
	}, ep); err != nil {
		t.Fatal(err)
	}
	c, err := svc.OpenCase(ctx, "CASE-TODO-LAST-NUDGE", "two step feature", zone.Secure, 30, 2)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := svc.SaveCaseSteps(c.ID, zone.Secure, []app.CaseStep{
		{StepID: "step-1", Title: "first step", AssignedSeat: "dev", AssignedSession: "sess-todo-1", Status: "pending"},
		{StepID: "step-2", Title: "final step", AssignedSeat: "dev", AssignedSession: "sess-todo-1", Status: "pending"},
	}); err != nil {
		t.Fatal(err)
	}

	var step2Turns []port.ExecuteRequest
	var nudgeRes app.SteerCaseResult
	del.execFn = func(_ context.Context, req port.ExecuteRequest) (port.RunOutput, error) {
		if req.Task.TaskID == "step-2" {
			step2Turns = append(step2Turns, req)
			if len(step2Turns) == 1 {
				var sErr error
				nudgeRes, sErr = svc.SteerCase(ctx, app.SteerCaseRequest{
					CaseID: c.ID, SeatID: "dev", SessionID: req.Task.SessionID,
					Action: "nudge", Directive: "add edge-case guard before finishing",
				})
				if sErr != nil {
					return port.RunOutput{}, sErr
				}
			}
		}
		if err := os.WriteFile(filepath.Join(req.CellPath, "services", req.Task.TaskID+".txt"), []byte(fmt.Sprintf("turn-%d", len(step2Turns))), 0o600); err != nil {
			return port.RunOutput{}, err
		}
		return port.RunOutput{Text: "completed " + req.Task.TaskID, ModelFamily: "openai-gpt"}, nil
	}

	res, err := svc.SolveCaseAutonomously(ctx, app.AutonomousSolveRequest{CaseID: c.ID, SeatID: "dev", SessionID: "sess-todo-1"})
	if err != nil {
		t.Fatalf("SolveCaseAutonomously: %v", err)
	}
	if res.ResultingHillState != caseflow.Verified {
		t.Fatalf("expected Verified, got %s", res.ResultingHillState)
	}
	if nudgeRes.DeliveryStatus != app.SteeringStatusRegistered || nudgeRes.DeliveryMode != app.SteeringModeNextTurn {
		t.Fatalf("expected initial nudge status registered/next_turn, got %+v", nudgeRes)
	}
	if len(step2Turns) != 2 {
		t.Fatalf("expected final step to run 2 turns (initial + nudge follow-up), got %d", len(step2Turns))
	}
	if step2Turns[0].Task.SessionID != step2Turns[1].Task.SessionID || step2Turns[0].CellPath != step2Turns[1].CellPath {
		t.Fatalf("nudge follow-up changed session or workspace: turn0=(%s,%s) turn1=(%s,%s)",
			step2Turns[0].Task.SessionID, step2Turns[0].CellPath, step2Turns[1].Task.SessionID, step2Turns[1].CellPath)
	}
	if !strings.Contains(step2Turns[1].DirectPrompt, "add edge-case guard before finishing") {
		t.Fatalf("follow-up prompt missing nudge directive: %s", step2Turns[1].DirectPrompt)
	}
	entries, err := svc.ListCaseSteering(ctx, c.ID, zone.Secure)
	if err != nil || len(entries) != 1 {
		t.Fatalf("expected 1 deduplicated steering entry, got %+v err=%v", entries, err)
	}
	if entries[0].DeliveryStatus != app.SteeringStatusApplied || entries[0].AppliedRunID == "" || entries[0].AppliedRunID != entries[0].DeliveredRunID {
		t.Fatalf("expected steering entry to be applied on follow-up run, got %+v", entries[0])
	}
}

func TestNudgeConsumedInPactSameSessionAndWorkspace(t *testing.T) {
	t.Parallel()
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()

	repo, _ := initBillingRepo(t)
	store, err := jsonl.New(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	cells, err := cell.NewMultiRepoProvider(map[string]string{"billing": repo}, "billing", t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	ep := zone.EndpointProfile{Name: "local", Zone: zone.Secure, BaseURL: "http://127.0.0.1:11434/v1", ApprovedForSecure: true}
	prod := &steerRecordingDelegate{name: "codex", family: "openai-gpt"}
	ver := &steerRecordingDelegate{name: "claude", family: "anthropic-claude"}
	svc := app.NewService(store, declass.New()).WithHomeDir(t.TempDir()).
		WithRepos(map[string]string{"billing": repo}).
		WithEndpoints([]zone.EndpointProfile{ep}).
		WithEndpointAuthAvailability(func(zone.EndpointProfile) bool { return true }).
		WithExecutionEngine(cells, &noopPassRunner{}, map[string]port.DelegateAdapter{"codex": prod, "claude": ver})

	if err := svc.ProvisionSeat(ctx, archetype.Seat{
		SeatID: "dev", Zone: zone.Secure, ArchetypeID: archetype.BackendDev, Delegate: "codex",
		EndpointProfile: ep.Name, RepoID: "billing", AllowedNamespaces: []string{"services/**"},
	}, ep); err != nil {
		t.Fatal(err)
	}
	c, err := svc.OpenCase(ctx, "CASE-PACT-NUDGE", "pact nudge delivery", zone.Secure, 30, 2)
	if err != nil {
		t.Fatal(err)
	}

	p := pact.Pact{
		SchemaVersion: 1,
		PactID:        "PACT-NUDGE-1",
		Revision:      1,
		CaseID:        c.ID,
		Zone:          zone.Secure,
		OutcomeForecast: pact.OutcomeForecast{
			Baseline:      map[string]any{},
			Target:        map[string]any{},
			BlastRadius:   []string{"services/**"},
			Compatibility: "backward_compatible",
			Rollback:      "instant_git_revert",
		},
		Tasks: []pact.Task{{
			TaskID:       "T1",
			TaskClass:    pact.TaskPatchSmall,
			Seat:         "dev",
			SessionID:    "sess-pact-1",
			Zone:         zone.Secure,
			Mode:         pact.ModeCellExecute,
			Delegate:     "codex",
			DependsOn:    []string{},
			HubInputs:    []string{},
			LocalInputs:  []string{},
			NonGoals:     []string{"no schema changes"},
			LocalOutputs: []string{},
			Handoff:      pact.HandoffSpec{AnswerAs: "patch", SoThat: "tests pass"},
			Budget:       pact.Budget{MaxMinutes: 15, MaxTokens: 50000, MaxRetries: 0},
			VerifyCmds:   []pact.VerifyCmd{{RunnerID: "go-test", Cwd: "services/billing"}},
		}},
	}
	ratSHA, err := svc.RatifyPact(ctx, p, "manager")
	if err != nil {
		t.Fatal(err)
	}

	var pactTurns []port.ExecuteRequest
	prod.execFn = func(_ context.Context, req port.ExecuteRequest) (port.RunOutput, error) {
		pactTurns = append(pactTurns, req)
		if len(pactTurns) == 1 {
			if _, err := svc.SteerCase(ctx, app.SteerCaseRequest{
				CaseID: c.ID, SeatID: "dev", SessionID: req.Task.SessionID,
				Action: "nudge", Directive: "keep legacy API response key",
			}); err != nil {
				return port.RunOutput{}, err
			}
		}
		if err := os.WriteFile(filepath.Join(req.CellPath, "services", "pact_nudge.txt"), []byte(fmt.Sprintf("turn-%d", len(pactTurns))), 0o600); err != nil {
			return port.RunOutput{}, err
		}
		return port.RunOutput{Text: "pact done", ModelFamily: "openai-gpt"}, nil
	}

	if _, err := svc.ExecutePact(ctx, p, ratSHA, app.ExecuteOptions{TargetBranch: "main", DefaultVerifier: "claude"}); err != nil {
		t.Fatalf("ExecutePact: %v", err)
	}
	if len(pactTurns) != 2 {
		t.Fatalf("expected Pact task to run 2 turns (initial + nudge), got %d", len(pactTurns))
	}
	if pactTurns[0].CellPath != pactTurns[1].CellPath || pactTurns[0].Task.SessionID != pactTurns[1].Task.SessionID {
		t.Fatalf("Pact follow-up changed cell or session: %+v vs %+v", pactTurns[0], pactTurns[1])
	}
	if !strings.Contains(pactTurns[1].RecallContext, "keep legacy API response key") {
		t.Fatalf("Pact follow-up RecallContext missing directive: %s", pactTurns[1].RecallContext)
	}
	entries, err := svc.ListCaseSteering(ctx, c.ID, zone.Secure)
	if err != nil || len(entries) != 1 || entries[0].DeliveryStatus != app.SteeringStatusApplied {
		t.Fatalf("expected 1 applied Pact steering entry, got %+v err=%v", entries, err)
	}
}

func TestNudgeConsumedInPeerWorkWithoutInterruptingParallelPeer(t *testing.T) {
	t.Parallel()
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()

	repo, _ := initBillingRepo(t)
	store, err := jsonl.New(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	cells, err := cell.NewMultiRepoProvider(map[string]string{"billing": repo}, "billing", t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	ep := zone.EndpointProfile{Name: "local", Zone: zone.Secure, BaseURL: "http://127.0.0.1:11434/v1", ApprovedForSecure: true}
	del := &steerRecordingDelegate{name: "magi"}
	svc := app.NewService(store, declass.New()).WithRepositoryPorts(gitrepo.Local()).WithHomeDir(t.TempDir()).
		WithRepos(map[string]string{"billing": repo}).
		WithEndpoints([]zone.EndpointProfile{ep}).
		WithEndpointAuthAvailability(func(zone.EndpointProfile) bool { return true }).
		WithExecutionEngine(cells, nil, map[string]port.DelegateAdapter{"magi": del})

	for _, id := range []string{"owner", "peer-a", "peer-b"} {
		if err := svc.ProvisionSeat(ctx, archetype.Seat{
			SeatID: id, Zone: zone.Secure, ArchetypeID: archetype.BackendDev, Delegate: "magi",
			EndpointProfile: ep.Name, RepoID: "billing", AllowedNamespaces: []string{"services/**"},
		}, ep); err != nil {
			t.Fatal(err)
		}
		if id != "owner" {
			svc.SetResidentSession(zone.Secure, id, "resident-"+id, true)
		}
	}

	c, err := svc.OpenCase(ctx, "CASE-PEER-NUDGE", "parallel peer nudge", zone.Secure, 30, 2)
	if err != nil {
		t.Fatal(err)
	}

	var mu sync.Mutex
	peerATurns := []port.ExecuteRequest{}
	peerBTurns := []port.ExecuteRequest{}
	peerReady := make(chan string, 2)
	releasePeers := make(chan struct{})
	ownerCalls := 0

	del.execFn = func(runCtx context.Context, req port.ExecuteRequest) (port.RunOutput, error) {
		switch req.Task.Seat {
		case "peer-a":
			mu.Lock()
			peerATurns = append(peerATurns, req)
			n := len(peerATurns)
			mu.Unlock()
			if n == 1 {
				peerReady <- "peer-a"
				select {
				case <-releasePeers:
				case <-runCtx.Done():
					return port.RunOutput{}, runCtx.Err()
				}
			}
			_ = os.WriteFile(filepath.Join(req.CellPath, "services", "peer-a.txt"), []byte(fmt.Sprintf("turn-%d", n)), 0o600)
			return port.RunOutput{Text: fmt.Sprintf("peer-a turn %d done", n), ModelFamily: "openai-gpt"}, nil
		case "peer-b":
			mu.Lock()
			peerBTurns = append(peerBTurns, req)
			mu.Unlock()
			peerReady <- "peer-b"
			select {
			case <-releasePeers:
			case <-runCtx.Done():
				return port.RunOutput{}, runCtx.Err()
			}
			_ = os.WriteFile(filepath.Join(req.CellPath, "services", "peer-b.txt"), []byte("peer-b ok"), 0o600)
			return port.RunOutput{Text: "peer-b done", ModelFamily: "openai-gpt"}, nil
		default:
			ownerCalls++
			if ownerCalls == 1 {
				tool := port.CasePeerTools(runCtx)
				for _, seat := range []string{"peer-a", "peer-b"} {
					args, _ := json.Marshal(map[string]string{"key": seat, "seat": seat, "request": "work " + seat, "expected": "result"})
					if _, err := tool(runCtx, "request_work", args); err != nil {
						return port.RunOutput{}, err
					}
				}
				for range 2 {
					<-peerReady
				}
				// Nudge only peer-a while both peer-a and peer-b are running in parallel.
				if _, err := svc.SteerCase(ctx, app.SteerCaseRequest{
					CaseID: c.ID, SeatID: "peer-a", SessionID: "resident-peer-a",
					Action: "nudge", Directive: "include retry metrics for peer-a",
				}); err != nil {
					return port.RunOutput{}, err
				}
				close(releasePeers)
				return port.RunOutput{Text: "waiting for peers", ModelFamily: "openai-gpt"}, nil
			}
			return port.RunOutput{Text: "owner complete", ModelFamily: "openai-gpt"}, nil
		}
	}

	res, err := svc.SolveCaseAutonomously(ctx, app.AutonomousSolveRequest{CaseID: c.ID, SeatID: "owner", SessionID: "owner-sess"})
	if err != nil {
		t.Fatalf("SolveCaseAutonomously: %v", err)
	}
	if res.ResultingHillState != caseflow.Verified {
		t.Fatalf("expected Verified, got %s", res.ResultingHillState)
	}
	if len(peerBTurns) != 1 {
		t.Fatalf("parallel peer-b must not be interrupted or re-run; got %d turns", len(peerBTurns))
	}
	if len(peerATurns) != 2 {
		t.Fatalf("expected peer-a to run 2 turns (initial + nudge), got %d", len(peerATurns))
	}
	if peerATurns[0].Task.SessionID != peerATurns[1].Task.SessionID || peerATurns[0].CellPath != peerATurns[1].CellPath {
		t.Fatalf("peer-a follow-up changed session or cell")
	}
	if !strings.Contains(peerATurns[1].DirectPrompt, "include retry metrics for peer-a") {
		t.Fatalf("peer-a follow-up missing nudge directive: %s", peerATurns[1].DirectPrompt)
	}
	entries, err := svc.ListCaseSteering(ctx, c.ID, zone.Secure)
	if err != nil || len(entries) != 1 || entries[0].DeliveryStatus != app.SteeringStatusApplied {
		t.Fatalf("expected applied steering entry for peer-a, got %+v err=%v", entries, err)
	}
}

func TestNudgeInFlightDeliveryAndNoDuplicateFollowUp(t *testing.T) {
	t.Parallel()
	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()

	store, err := jsonl.New(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	ep := zone.EndpointProfile{Name: "local", Zone: zone.Secure, BaseURL: "http://127.0.0.1:11434/v1", ApprovedForSecure: true}
	rec := &steerRecordingDelegate{name: "codex"}
	del := &steerInFlightDelegate{steerRecordingDelegate: rec}
	svc := app.NewService(store, declass.New()).WithHomeDir(t.TempDir()).
		WithEndpoints([]zone.EndpointProfile{ep}).
		WithEndpointAuthAvailability(func(zone.EndpointProfile) bool { return true }).
		WithExecutionEngine(&noopSteerCellProvider{root: t.TempDir()}, nil, map[string]port.DelegateAdapter{"codex": del})

	if err := svc.ProvisionSeat(ctx, archetype.Seat{
		SeatID: "dev", Zone: zone.Secure, ArchetypeID: archetype.BackendDev, Delegate: "codex",
		EndpointProfile: ep.Name, AllowedNamespaces: []string{"services/**"},
	}, ep); err != nil {
		t.Fatal(err)
	}
	c, err := svc.OpenCase(ctx, "CASE-INFLIGHT-NUDGE", "in-flight steer test", zone.Secure, 30, 2)
	if err != nil {
		t.Fatal(err)
	}

	var steerRes app.SteerCaseResult
	rec.execFn = func(_ context.Context, req port.ExecuteRequest) (port.RunOutput, error) {
		var sErr error
		steerRes, sErr = svc.SteerCase(ctx, app.SteerCaseRequest{
			CaseID: c.ID, SeatID: "dev", SessionID: req.Task.SessionID,
			Action: "nudge", Directive: "switch to streaming parser",
		})
		if sErr != nil {
			return port.RunOutput{}, sErr
		}
		return port.RunOutput{Text: "done with streaming parser", ModelFamily: "openai-gpt"}, nil
	}

	res, err := svc.SolveCaseAutonomously(ctx, app.AutonomousSolveRequest{CaseID: c.ID, SeatID: "dev", SessionID: "sess-if-1"})
	if err != nil || res.ResultingHillState != caseflow.Verified {
		t.Fatalf("solve: %+v err=%v", res, err)
	}
	if steerRes.DeliveryStatus != app.SteeringStatusDelivered || steerRes.DeliveryMode != app.SteeringModeInFlight || steerRes.Entry.AckSource != "in_flight_steer" {
		t.Fatalf("expected in-flight delivery result, got %+v", steerRes)
	}
	if len(rec.execCalls) != 1 {
		t.Fatalf("in-flight delivered nudge must not trigger duplicate follow-up turn; got %d turns", len(rec.execCalls))
	}
	if len(rec.steerCalls) != 1 || rec.steerCalls[0].runID != rec.execCalls[0].RunID || rec.steerCalls[0].directive != "switch to streaming parser" {
		t.Fatalf("unexpected SteerInFlight calls: %+v", rec.steerCalls)
	}
	entries, err := svc.ListCaseSteering(ctx, c.ID, zone.Secure)
	if err != nil || len(entries) != 1 || entries[0].DeliveryStatus != app.SteeringStatusApplied || entries[0].AppliedRunID != rec.execCalls[0].RunID {
		t.Fatalf("expected in-flight entry to transition to applied on turn completion, got %+v err=%v", entries, err)
	}
}

func TestInvestigationConsumesDockInstructionBeforeReturning(t *testing.T) {
	t.Parallel()
	st, err := jsonl.New(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	ep := zone.EndpointProfile{Name: "local", Zone: zone.Secure, BaseURL: "http://localhost/v1", ApprovedForSecure: true}
	agent := &steerRecordingDelegate{name: "codex"}
	svc := app.NewService(st, declass.New()).WithEndpoints([]zone.EndpointProfile{ep}).
		WithExecutionEngine(&noopSteerCellProvider{root: t.TempDir()}, nil, map[string]port.DelegateAdapter{"codex": agent})
	seat := archetype.Seat{SeatID: "dev", Zone: zone.Secure, ArchetypeID: archetype.BackendDev, Delegate: "codex", EndpointProfile: ep.Name, AllowedNamespaces: []string{"services/**"}}
	if err := svc.ProvisionSeat(t.Context(), seat, ep); err != nil {
		t.Fatal(err)
	}
	c, err := svc.OpenCase(t.Context(), "CASE-REVIEW", "inspect", zone.Secure, 30, 2)
	if err != nil {
		t.Fatal(err)
	}
	var turns []port.ConsultRequest
	agent.consultFn = func(ctx context.Context, req port.ConsultRequest) (port.RunOutput, error) {
		turns = append(turns, req)
		if len(turns) == 1 {
			_, err := svc.SteerCase(ctx, app.SteerCaseRequest{RequireActiveRun: true, CaseID: c.ID, SeatID: seat.SeatID, SessionID: req.SessionID, RunID: req.RunID, Action: "nudge", Directive: "include the failure logs"})
			return port.RunOutput{Text: "initial findings"}, err
		}
		return port.RunOutput{Text: "findings with failure logs"}, nil
	}
	res, err := svc.InvestigateCase(t.Context(), app.InvestigateRequest{CaseID: c.ID, SeatID: seat.SeatID, SessionID: "review", Question: "check the rollout"})
	if err != nil || res.Findings != "findings with failure logs" || len(turns) != 2 {
		t.Fatalf("investigation returned before including the instruction: %+v, turns=%d, err=%v", res, len(turns), err)
	}
	if turns[1].SessionID != turns[0].SessionID || turns[1].Workdir != turns[0].Workdir || !strings.Contains(turns[1].Prompt, "include the failure logs") {
		t.Fatalf("wrong session or follow-up: %+v", turns[1])
	}
	entries, err := svc.ListCaseSteering(t.Context(), c.ID, c.Zone)
	if err != nil || len(entries) != 1 || entries[0].DeliveryStatus != app.SteeringStatusApplied || entries[0].RunID != turns[0].RunID || entries[0].AppliedRunID != res.RunID {
		t.Fatalf("wrong delivery receipt: %+v, err=%v", entries, err)
	}
}

func TestNudgeRaceBetweenCompletionAndArrival(t *testing.T) {
	t.Parallel()
	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()

	store, err := jsonl.New(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	ep := zone.EndpointProfile{Name: "local", Zone: zone.Secure, BaseURL: "http://127.0.0.1:11434/v1", ApprovedForSecure: true}
	rec := &steerRecordingDelegate{name: "codex"}
	// Simulate turn finishing right as in-flight steer arrives -> SteerInFlight returns ErrInFlightSteerRejected.
	rec.steerFn = func(context.Context, string, string) error {
		return port.ErrInFlightSteerRejected
	}
	del := &steerInFlightDelegate{steerRecordingDelegate: rec}
	svc := app.NewService(store, declass.New()).WithHomeDir(t.TempDir()).
		WithEndpoints([]zone.EndpointProfile{ep}).
		WithEndpointAuthAvailability(func(zone.EndpointProfile) bool { return true }).
		WithExecutionEngine(&noopSteerCellProvider{root: t.TempDir()}, nil, map[string]port.DelegateAdapter{"codex": del})

	if err := svc.ProvisionSeat(ctx, archetype.Seat{
		SeatID: "dev", Zone: zone.Secure, ArchetypeID: archetype.BackendDev, Delegate: "codex",
		EndpointProfile: ep.Name, AllowedNamespaces: []string{"services/**"},
	}, ep); err != nil {
		t.Fatal(err)
	}
	c, err := svc.OpenCase(ctx, "CASE-RACE-NUDGE", "race between completion and nudge", zone.Secure, 30, 2)
	if err != nil {
		t.Fatal(err)
	}

	var steerRes app.SteerCaseResult
	rec.execFn = func(_ context.Context, req port.ExecuteRequest) (port.RunOutput, error) {
		if len(rec.execCalls) == 1 {
			var sErr error
			steerRes, sErr = svc.SteerCase(ctx, app.SteerCaseRequest{
				CaseID: c.ID, SeatID: "dev", SessionID: req.Task.SessionID,
				Action: "nudge", Directive: "re-check null pointer",
			})
			if sErr != nil {
				return port.RunOutput{}, sErr
			}
		}
		return port.RunOutput{Text: "ok", ModelFamily: "openai-gpt"}, nil
	}

	res, err := svc.SolveCaseAutonomously(ctx, app.AutonomousSolveRequest{CaseID: c.ID, SeatID: "dev", SessionID: "sess-race-1"})
	if err != nil || res.ResultingHillState != caseflow.Verified {
		t.Fatalf("solve: %+v err=%v", res, err)
	}
	if steerRes.DeliveryStatus != app.SteeringStatusRegistered || steerRes.DeliveryMode != app.SteeringModeNextTurn {
		t.Fatalf("rejected in-flight steer must fall back to registered/next_turn, got %+v", steerRes)
	}
	if len(rec.execCalls) != 2 {
		t.Fatalf("expected follow-up turn after rejected in-flight steer, got %d turns", len(rec.execCalls))
	}
	if !strings.Contains(rec.execCalls[1].DirectPrompt, "re-check null pointer") {
		t.Fatalf("follow-up turn missing fallback directive: %s", rec.execCalls[1].DirectPrompt)
	}
	entries, err := svc.ListCaseSteering(ctx, c.ID, zone.Secure)
	if err != nil || len(entries) != 1 || entries[0].DeliveryStatus != app.SteeringStatusApplied {
		t.Fatalf("expected applied entry after fallback turn, got %+v err=%v", entries, err)
	}

	// Once finalized (Verified), a late nudge must be rejected cleanly with ErrCaseFinalized.
	if _, err := svc.SteerCase(ctx, app.SteerCaseRequest{CaseID: c.ID, Action: "nudge", Directive: "too late"}); !errors.Is(err, app.ErrCaseFinalized) {
		t.Fatalf("expected ErrCaseFinalized after case Verified, got %v", err)
	}

	// The run can also disappear while the harness is answering the steering RPC.
	// In that case the dock must keep the draft and receive a conflict, not a receipt.
	late, err := svc.OpenCase(ctx, "CASE-DOCK-LATE", "finish during a steering RPC", zone.Secure, 30, 2)
	if err != nil {
		t.Fatal(err)
	}
	started := make(chan string, 1)
	rpcStarted := make(chan struct{})
	solveDone := make(chan struct{})
	rec.execFn = func(_ context.Context, req port.ExecuteRequest) (port.RunOutput, error) {
		started <- req.RunID
		select {
		case <-rpcStarted:
			return port.RunOutput{Text: "finished"}, nil
		case <-ctx.Done():
			return port.RunOutput{}, ctx.Err()
		}
	}
	rec.steerFn = func(context.Context, string, string) error {
		close(rpcStarted)
		select {
		case <-solveDone:
			return port.ErrInFlightSteerRejected
		case <-ctx.Done():
			return ctx.Err()
		}
	}
	var solveErr error
	go func() {
		defer close(solveDone)
		_, solveErr = svc.SolveCaseAutonomously(ctx, app.AutonomousSolveRequest{CaseID: late.ID, SeatID: "dev", SessionID: "late-session"})
	}()
	var runID string
	select {
	case runID = <-started:
	case <-solveDone:
		t.Fatalf("case exited before starting: %v", solveErr)
	case <-ctx.Done():
		t.Fatal(ctx.Err())
	}
	_, err = svc.SteerCase(ctx, app.SteerCaseRequest{RequireActiveRun: true, CaseID: late.ID, SeatID: "dev", SessionID: "late-session", RunID: runID, Action: "nudge", Directive: "arrives too late"})
	<-solveDone
	if !errors.Is(err, app.ErrSteeringRunEnded) || solveErr != nil {
		t.Fatalf("late steering error=%v, solve error=%v", err, solveErr)
	}
	if entries, err := svc.ListCaseSteering(ctx, late.ID, zone.Secure); err != nil || len(entries) != 0 {
		t.Fatalf("acknowledged an undeliverable instruction: %+v, %v", entries, err)
	}
}

func TestNudgePersistsAcrossRestartAndNoLoss(t *testing.T) {
	t.Parallel()
	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()

	stateDir := t.TempDir()
	cellRoot := t.TempDir()
	ep := zone.EndpointProfile{Name: "local", Zone: zone.Secure, BaseURL: "http://127.0.0.1:11434/v1", ApprovedForSecure: true}

	// Instance 1: register nudge and simulate a turn that crashed before completing.
	st1, err := jsonl.New(stateDir)
	if err != nil {
		t.Fatal(err)
	}
	del1 := &steerRecordingDelegate{
		name: "codex",
		execFn: func(context.Context, port.ExecuteRequest) (port.RunOutput, error) {
			return port.RunOutput{}, errors.New("simulated process crash")
		},
	}
	svc1 := app.NewService(st1, declass.New()).
		WithEndpoints([]zone.EndpointProfile{ep}).
		WithEndpointAuthAvailability(func(zone.EndpointProfile) bool { return true }).
		WithExecutionEngine(&noopSteerCellProvider{root: cellRoot}, nil, map[string]port.DelegateAdapter{"codex": del1})
	if err := svc1.ProvisionSeat(ctx, archetype.Seat{
		SeatID: "dev", Zone: zone.Secure, ArchetypeID: archetype.BackendDev, Delegate: "codex",
		EndpointProfile: ep.Name, AllowedNamespaces: []string{"services/**"},
	}, ep); err != nil {
		t.Fatal(err)
	}
	c, err := svc1.OpenCase(ctx, "CASE-RESTART-NUDGE", "survive restart", zone.Secure, 30, 2)
	if err != nil {
		t.Fatal(err)
	}
	regRes, err := svc1.SteerCase(ctx, app.SteerCaseRequest{
		CaseID: c.ID, SeatID: "dev", SessionID: "sess-restart-1",
		Action: "nudge", Directive: "must survive restart",
	})
	if err != nil || regRes.DeliveryStatus != app.SteeringStatusRegistered {
		t.Fatalf("register nudge: %+v err=%v", regRes, err)
	}
	// Trigger a failed turn on instance 1 (claims -> delivered, then fails so never applied).
	_, _ = svc1.SolveCaseAutonomously(ctx, app.AutonomousSolveRequest{CaseID: c.ID, SeatID: "dev", SessionID: "sess-restart-1"})

	// Instance 2: brand new Service on same stateDir (simulating process restart).
	st2, err := jsonl.New(stateDir)
	if err != nil {
		t.Fatal(err)
	}
	del2 := &steerRecordingDelegate{name: "codex"}
	svc2 := app.NewService(st2, declass.New()).
		WithEndpoints([]zone.EndpointProfile{ep}).
		WithEndpointAuthAvailability(func(zone.EndpointProfile) bool { return true }).
		WithExecutionEngine(&noopSteerCellProvider{root: cellRoot}, nil, map[string]port.DelegateAdapter{"codex": del2})
	if err := svc2.ProvisionSeat(ctx, archetype.Seat{
		SeatID: "dev", Zone: zone.Secure, ArchetypeID: archetype.BackendDev, Delegate: "codex",
		EndpointProfile: ep.Name, AllowedNamespaces: []string{"services/**"},
	}, ep); err != nil {
		t.Fatal(err)
	}

	beforeRestart, err := svc2.ListCaseSteering(ctx, c.ID, zone.Secure)
	if err != nil || len(beforeRestart) != 1 || beforeRestart[0].DeliveryStatus == app.SteeringStatusApplied {
		t.Fatalf("expected persisted unapplied steering entry after restart, got %+v err=%v", beforeRestart, err)
	}

	res2, err := svc2.SolveCaseAutonomously(ctx, app.AutonomousSolveRequest{CaseID: c.ID, SeatID: "dev", SessionID: "sess-restart-1"})
	if err != nil || res2.ResultingHillState != caseflow.Verified {
		t.Fatalf("solve after restart: %+v err=%v", res2, err)
	}
	if len(del2.execCalls) != 1 || !strings.Contains(del2.execCalls[0].DirectPrompt, "must survive restart") {
		t.Fatalf("persisted nudge was lost after restart! calls=%+v", del2.execCalls)
	}
	afterApply, err := svc2.ListCaseSteering(ctx, c.ID, zone.Secure)
	if err != nil || len(afterApply) != 1 || afterApply[0].DeliveryStatus != app.SteeringStatusApplied {
		t.Fatalf("expected applied entry after resumed turn, got %+v err=%v", afterApply, err)
	}
}

func TestNudgeRunIDDisambiguatesParallelRunsOnSameSeatAndSession(t *testing.T) {
	t.Parallel()
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()

	repo, _ := initBillingRepo(t)
	store, err := jsonl.New(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	cells, err := cell.NewMultiRepoProvider(map[string]string{"billing": repo}, "billing", t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	ep := zone.EndpointProfile{Name: "local", Zone: zone.Secure, BaseURL: "http://127.0.0.1:11434/v1", ApprovedForSecure: true}
	prod1 := &steerRecordingDelegate{name: "codex", family: "openai-gpt"}
	prod2 := &steerRecordingDelegate{name: "agy", family: "google-gemini"}
	ver := &steerRecordingDelegate{name: "claude", family: "anthropic-claude"}
	svc := app.NewService(store, declass.New()).WithHomeDir(t.TempDir()).
		WithRepos(map[string]string{"billing": repo}).
		WithEndpoints([]zone.EndpointProfile{ep}).
		WithEndpointAuthAvailability(func(zone.EndpointProfile) bool { return true }).
		WithExecutionEngine(cells, &noopPassRunner{}, map[string]port.DelegateAdapter{"codex": prod1, "agy": prod2, "claude": ver})

	if err := svc.ProvisionSeat(ctx, archetype.Seat{
		SeatID: "dev", Zone: zone.Secure, ArchetypeID: archetype.BackendDev, Delegate: "codex",
		EndpointProfile: ep.Name, RepoID: "billing", AllowedNamespaces: []string{"services/**"},
	}, ep); err != nil {
		t.Fatal(err)
	}
	c, err := svc.OpenCase(ctx, "CASE-PAR-RUNID", "fan out run_id disambiguation", zone.Secure, 30, 2)
	if err != nil {
		t.Fatal(err)
	}

	p := pact.Pact{
		SchemaVersion: 1,
		PactID:        "PACT-PAR-RUNID",
		Revision:      1,
		CaseID:        c.ID,
		Zone:          zone.Secure,
		OutcomeForecast: pact.OutcomeForecast{
			Baseline:      map[string]any{},
			Target:        map[string]any{},
			BlastRadius:   []string{"services/**"},
			Compatibility: "backward_compatible",
			Rollback:      "instant_git_revert",
		},
		Tasks: []pact.Task{{
			TaskID:       "T1",
			TaskClass:    pact.TaskPatchSmall,
			Seat:         "dev",
			SessionID:    "sess-par-1",
			Zone:         zone.Secure,
			Mode:         pact.ModeCellExecute,
			Delegate:     "codex",
			FanOut:       2,
			WinnerMetric: "latency_ms",
			DependsOn:    []string{},
			HubInputs:    []string{},
			LocalInputs:  []string{},
			NonGoals:     []string{"no schema changes"},
			LocalOutputs: []string{},
			Handoff:      pact.HandoffSpec{AnswerAs: "patch", SoThat: "tests pass"},
			Budget:       pact.Budget{MaxMinutes: 15, MaxTokens: 50000, MaxRetries: 0},
			VerifyCmds:   []pact.VerifyCmd{{RunnerID: "go-test", Cwd: "services/billing"}},
		}},
	}
	ratSHA, err := svc.RatifyPact(ctx, p, "manager")
	if err != nil {
		t.Fatal(err)
	}

	fan1Ready := make(chan string, 1)
	fan2Ready := make(chan string, 1)
	releaseFan2 := make(chan struct{})
	releaseFan1 := make(chan struct{})
	var closeFan1Once, closeFan2Once sync.Once
	closeFan1 := func() { closeFan1Once.Do(func() { close(releaseFan1) }) }
	closeFan2 := func() { closeFan2Once.Do(func() { close(releaseFan2) }) }
	defer closeFan1()
	defer closeFan2()
	var mu sync.Mutex
	var fan1Turns, fan2Turns []port.ExecuteRequest

	prod1.execFn = func(runCtx context.Context, req port.ExecuteRequest) (port.RunOutput, error) {
		mu.Lock()
		fan1Turns = append(fan1Turns, req)
		n := len(fan1Turns)
		mu.Unlock()
		if n == 1 {
			fan1Ready <- req.RunID
			select {
			case <-releaseFan1:
			case <-runCtx.Done():
				return port.RunOutput{}, runCtx.Err()
			}
		}
		_ = os.WriteFile(filepath.Join(req.CellPath, "services", "fan1.txt"), []byte(fmt.Sprintf("turn-%d", n)), 0o600)
		return port.RunOutput{Text: fmt.Sprintf("fan1 turn %d", n), ModelFamily: "openai-gpt"}, nil
	}
	prod2.execFn = func(runCtx context.Context, req port.ExecuteRequest) (port.RunOutput, error) {
		mu.Lock()
		fan2Turns = append(fan2Turns, req)
		n := len(fan2Turns)
		mu.Unlock()
		if n == 1 {
			fan2Ready <- req.RunID
			select {
			case <-releaseFan2:
			case <-runCtx.Done():
				return port.RunOutput{}, runCtx.Err()
			}
		}
		_ = os.WriteFile(filepath.Join(req.CellPath, "services", "fan2.txt"), []byte(fmt.Sprintf("turn-%d", n)), 0o600)
		return port.RunOutput{Text: fmt.Sprintf("fan2 turn %d", n), ModelFamily: "google-gemini"}, nil
	}

	var steerRes app.SteerCaseResult
	var steerErr error
	var fan1RunID string
	donePact := make(chan error, 1)
	go func() {
		_, err := svc.ExecutePact(ctx, p, ratSHA, app.ExecuteOptions{TargetBranch: "main", DefaultVerifier: "claude"})
		donePact <- err
	}()

	waitReady := func(name string, ch <-chan string) string {
		t.Helper()
		select {
		case id := <-ch:
			return id
		case err := <-donePact:
			t.Fatalf("ExecutePact exited before %s became ready: %v", name, err)
		case <-ctx.Done():
			t.Fatalf("timed out waiting for %s ready: %v", name, ctx.Err())
		}
		return ""
	}
	fan1RunID = waitReady("fan1", fan1Ready)
	_ = waitReady("fan2", fan2Ready)
	// Both fan1 and fan2 are running concurrently on the exact same (case_id, seat_id, session_id).
	steerRes, steerErr = svc.SteerCase(ctx, app.SteerCaseRequest{
		CaseID: c.ID, RunID: fan1RunID, SeatID: "dev", SessionID: "sess-par-1",
		Action: "nudge", Directive: "only for fan1 candidate",
	})
	// Let fan2 finish FIRST to prove fan2 does NOT steal fan1's run_id-targeted nudge.
	closeFan2()
	time.Sleep(60 * time.Millisecond)
	closeFan1()

	if err := <-donePact; err != nil {
		t.Fatalf("ExecutePact: %v", err)
	}
	if steerErr != nil {
		t.Fatalf("SteerCase: %v", steerErr)
	}
	if steerRes.RunID != fan1RunID || steerRes.TargetRunState != app.TargetRunStateRunning || steerRes.DeliveryStatus != app.SteeringStatusRegistered {
		t.Fatalf("unexpected steerRes: %+v", steerRes)
	}
	if len(fan2Turns) != 1 {
		t.Fatalf("sibling parallel fan2 must NOT steal fan1's run_id nudge; got %d turns", len(fan2Turns))
	}
	if strings.Contains(fan2Turns[0].RecallContext, "only for fan1 candidate") {
		t.Fatalf("sibling fan2 unexpectedly received fan1 directive")
	}
	if len(fan1Turns) != 2 || !strings.Contains(fan1Turns[1].RecallContext, "only for fan1 candidate") {
		t.Fatalf("expected fan1 to consume its targeted nudge on turn 2; got %d turns: %+v", len(fan1Turns), fan1Turns)
	}
	entries, err := svc.ListCaseSteering(ctx, c.ID, zone.Secure)
	if err != nil || len(entries) != 1 || entries[0].DeliveryStatus != app.SteeringStatusApplied || entries[0].RunID != fan1RunID || entries[0].AppliedRunID != fan1Turns[1].RunID {
		t.Fatalf("expected applied entry linked to fan1 follow-up run, got %+v err=%v", entries, err)
	}
}

func TestNudgeWithCompletedRunIDTracksOutcomeAndRecoversOnNextTurn(t *testing.T) {
	t.Parallel()
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()

	repo, _ := initBillingRepo(t)
	store, err := jsonl.New(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	cells, err := cell.NewMultiRepoProvider(map[string]string{"billing": repo}, "billing", t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	ep := zone.EndpointProfile{Name: "local", Zone: zone.Secure, BaseURL: "http://127.0.0.1:11434/v1", ApprovedForSecure: true}
	del := &steerRecordingDelegate{name: "magi"}
	svc := app.NewService(store, declass.New()).WithRepositoryPorts(gitrepo.Local()).WithHomeDir(t.TempDir()).
		WithRepos(map[string]string{"billing": repo}).
		WithEndpoints([]zone.EndpointProfile{ep}).
		WithEndpointAuthAvailability(func(zone.EndpointProfile) bool { return true }).
		WithExecutionEngine(cells, nil, map[string]port.DelegateAdapter{"magi": del})

	if err := svc.ProvisionSeat(ctx, archetype.Seat{
		SeatID: "dev", Zone: zone.Secure, ArchetypeID: archetype.BackendDev, Delegate: "magi",
		EndpointProfile: ep.Name, RepoID: "billing", AllowedNamespaces: []string{"services/**"},
	}, ep); err != nil {
		t.Fatal(err)
	}
	c, err := svc.OpenCase(ctx, "CASE-COMP-RUNID", "completed run_id tracking", zone.Secure, 30, 2)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := svc.SaveCaseSteps(c.ID, zone.Secure, []app.CaseStep{
		{StepID: "step-1", Title: "first step", AssignedSeat: "dev", AssignedSession: "sess-comp-1", Status: "pending"},
		{StepID: "step-2", Title: "second step", AssignedSeat: "dev", AssignedSession: "sess-comp-1", Status: "pending"},
	}); err != nil {
		t.Fatal(err)
	}

	var step1RunID string
	var lateSteerRes app.SteerCaseResult
	var step2Turns []port.ExecuteRequest
	del.execFn = func(_ context.Context, req port.ExecuteRequest) (port.RunOutput, error) {
		if req.Task.TaskID == "step-1" {
			step1RunID = req.RunID
		}
		if req.Task.TaskID == "step-2" {
			step2Turns = append(step2Turns, req)
			if len(step2Turns) == 1 {
				// Simulate a nudge arriving targeting step-1's already-completed run_id!
				var sErr error
				lateSteerRes, sErr = svc.SteerCase(ctx, app.SteerCaseRequest{
					CaseID: c.ID, RunID: step1RunID, SeatID: "dev", SessionID: req.Task.SessionID,
					Action: "nudge", Directive: "late nudge targeting finished step-1",
				})
				if sErr != nil {
					return port.RunOutput{}, sErr
				}
			}
		}
		_ = os.WriteFile(filepath.Join(req.CellPath, "services", req.Task.TaskID+".txt"), []byte("ok"), 0o600)
		return port.RunOutput{Text: "done " + req.Task.TaskID, ModelFamily: "openai-gpt"}, nil
	}

	res, err := svc.SolveCaseAutonomously(ctx, app.AutonomousSolveRequest{CaseID: c.ID, SeatID: "dev", SessionID: "sess-comp-1"})
	if err != nil || res.ResultingHillState != caseflow.Verified {
		t.Fatalf("solve: %+v err=%v", res, err)
	}
	if lateSteerRes.RunID != step1RunID || lateSteerRes.TargetRunState != app.TargetRunStateCompleted || lateSteerRes.DeliveryStatus != app.SteeringStatusRegistered {
		t.Fatalf("expected TargetRunState=completed and DeliveryStatus=registered for late nudge, got %+v", lateSteerRes)
	}
	if len(step2Turns) != 2 || !strings.Contains(step2Turns[1].DirectPrompt, "late nudge targeting finished step-1") {
		t.Fatalf("expected step-2 follow-up to recover late nudge, got %d turns", len(step2Turns))
	}
	entries, err := svc.ListCaseSteering(ctx, c.ID, zone.Secure)
	if err != nil || len(entries) != 1 || entries[0].DeliveryStatus != app.SteeringStatusApplied || entries[0].AppliedRunID != step2Turns[1].RunID {
		t.Fatalf("expected late nudge to transition to applied on step-2 follow-up, got %+v err=%v", entries, err)
	}
}

func TestNudgeBatchLimitLeavesOverflowRegisteredUntilNextTurn(t *testing.T) {
	t.Parallel()
	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()

	store, err := jsonl.New(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	ep := zone.EndpointProfile{Name: "local", Zone: zone.Secure, BaseURL: "http://127.0.0.1:11434/v1", ApprovedForSecure: true}
	del := &steerRecordingDelegate{name: "codex"}
	svc := app.NewService(store, declass.New()).WithHomeDir(t.TempDir()).
		WithEndpoints([]zone.EndpointProfile{ep}).
		WithEndpointAuthAvailability(func(zone.EndpointProfile) bool { return true }).
		WithExecutionEngine(&noopSteerCellProvider{root: t.TempDir()}, nil, map[string]port.DelegateAdapter{"codex": del})

	if err := svc.ProvisionSeat(ctx, archetype.Seat{
		SeatID: "dev", Zone: zone.Secure, ArchetypeID: archetype.BackendDev, Delegate: "codex",
		EndpointProfile: ep.Name, AllowedNamespaces: []string{"services/**"},
	}, ep); err != nil {
		t.Fatal(err)
	}
	c, err := svc.OpenCase(ctx, "CASE-NUDGE-OVERFLOW", "overflow batch test", zone.Secure, 30, 2)
	if err != nil {
		t.Fatal(err)
	}

	// Register 10 directives before the run starts (more than the 8-per-turn prompt cap).
	for i := 1; i <= 10; i++ {
		if _, err := svc.SteerCase(ctx, app.SteerCaseRequest{
			CaseID: c.ID, SeatID: "dev", SessionID: "sess-ovf-1",
			Action: "nudge", Directive: fmt.Sprintf("DIRECTIVE_ITEM_%02d", i),
		}); err != nil {
			t.Fatalf("SteerCase %d: %v", i, err)
		}
	}

	var midTurnSnapshot []app.CaseSteeringEntry
	var turnPrompts []string
	del.execFn = func(_ context.Context, req port.ExecuteRequest) (port.RunOutput, error) {
		turnPrompts = append(turnPrompts, req.DirectPrompt)
		if len(turnPrompts) == 1 {
			// Inspect persisted status during turn 1: ONLY directives 1..8 must be delivered;
			// directives 9..10 must still be registered (pending)!
			midTurnSnapshot, _ = svc.ListCaseSteering(ctx, c.ID, zone.Secure)
		}
		return port.RunOutput{Text: fmt.Sprintf("turn %d ok", len(turnPrompts)), ModelFamily: "openai-gpt"}, nil
	}

	res, err := svc.SolveCaseAutonomously(ctx, app.AutonomousSolveRequest{CaseID: c.ID, SeatID: "dev", SessionID: "sess-ovf-1"})
	if err != nil || res.ResultingHillState != caseflow.Verified {
		t.Fatalf("solve: %+v err=%v", res, err)
	}
	if len(turnPrompts) != 2 {
		t.Fatalf("expected 2 turns (8 directives + 2 overflow directives), got %d", len(turnPrompts))
	}
	if len(midTurnSnapshot) != 10 {
		t.Fatalf("expected 10 steering entries in snapshot, got %d", len(midTurnSnapshot))
	}
	for i := 0; i < 8; i++ {
		want := fmt.Sprintf("DIRECTIVE_ITEM_%02d", i+1)
		if !strings.Contains(turnPrompts[0], want) {
			t.Fatalf("turn 1 prompt missing %s", want)
		}
		if midTurnSnapshot[i].DeliveryStatus != app.SteeringStatusDelivered {
			t.Fatalf("directive %d should be delivered during turn 1, got %+v", i+1, midTurnSnapshot[i])
		}
	}
	for i := 8; i < 10; i++ {
		want := fmt.Sprintf("DIRECTIVE_ITEM_%02d", i+1)
		if strings.Contains(turnPrompts[0], want) {
			t.Fatalf("turn 1 prompt should NOT include overflow %s", want)
		}
		if midTurnSnapshot[i].DeliveryStatus != app.SteeringStatusRegistered {
			t.Fatalf("overflow directive %d MUST remain registered during turn 1, got %+v", i+1, midTurnSnapshot[i])
		}
		if !strings.Contains(turnPrompts[1], want) {
			t.Fatalf("turn 2 prompt missing overflow %s", want)
		}
	}

	finalEntries, err := svc.ListCaseSteering(ctx, c.ID, zone.Secure)
	if err != nil || len(finalEntries) != 10 {
		t.Fatalf("expected 10 final steering entries, got %+v err=%v", finalEntries, err)
	}
	for i, e := range finalEntries {
		if e.DeliveryStatus != app.SteeringStatusApplied || e.AppliedRunID == "" {
			t.Fatalf("directive %d not applied after 2 turns: %+v", i+1, e)
		}
	}
	if finalEntries[0].AppliedRunID == finalEntries[8].AppliedRunID {
		t.Fatalf("expected turn 1 and turn 2 to record distinct AppliedRunIDs: %s vs %s", finalEntries[0].AppliedRunID, finalEntries[8].AppliedRunID)
	}
}

func TestNudgeSteerDuringOpenLiveNativeQuestionFallsBackToNextTurn(t *testing.T) {
	t.Parallel()
	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()

	store, err := jsonl.New(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	ep := zone.EndpointProfile{Name: "local", Zone: zone.Secure, BaseURL: "http://127.0.0.1:11434/v1", ApprovedForSecure: true}
	rec := &steerRecordingDelegate{name: "opencode"}
	del := &steerInFlightDelegate{steerRecordingDelegate: rec}
	svc := app.NewService(store, declass.New()).WithHomeDir(t.TempDir()).
		WithEndpoints([]zone.EndpointProfile{ep}).
		WithEndpointAuthAvailability(func(zone.EndpointProfile) bool { return true }).
		WithExecutionEngine(&noopSteerCellProvider{root: t.TempDir()}, nil, map[string]port.DelegateAdapter{"opencode": del})

	if err := svc.ProvisionSeat(ctx, archetype.Seat{
		SeatID: "dev", Zone: zone.Secure, ArchetypeID: archetype.BackendDev, Delegate: "opencode",
		EndpointProfile: ep.Name, AllowedNamespaces: []string{"services/**"},
	}, ep); err != nil {
		t.Fatal(err)
	}
	c, err := svc.OpenCase(ctx, "CASE-LIVEQ-STEER", "live question blocks in-flight steer", zone.Secure, 30, 2)
	if err != nil {
		t.Fatal(err)
	}

	var steerRes app.SteerCaseResult
	var receivedAnswer string
	rec.execFn = func(runCtx context.Context, req port.ExecuteRequest) (port.RunOutput, error) {
		if len(rec.execCalls) == 1 {
			if req.OnQuestion == nil {
				return port.RunOutput{}, errors.New("expected OnQuestion handler")
			}
			ansCh := make(chan string, 1)
			withdraw, qErr := req.OnQuestion("call-live-1", "Which mode should I use?", []string{"Option A", "Option B"}, func(_ context.Context, answer string) error {
				ansCh <- answer
				return nil
			})
			if qErr != nil {
				return port.RunOutput{}, qErr
			}
			defer withdraw()

			// Nudge arriving while ask_operator live question is open must NOT call SteerInFlight;
			// it must safely register for the next turn boundary.
			var sErr error
			steerRes, sErr = svc.SteerCase(runCtx, app.SteerCaseRequest{
				CaseID: c.ID, SeatID: "dev", SessionID: req.Task.SessionID, RunID: req.RunID,
				Action: "nudge", Directive: "also verify edge cases",
			})
			if sErr != nil {
				return port.RunOutput{}, sErr
			}

			loaded, lErr := svc.LoadCase(runCtx, c.ID)
			if lErr != nil {
				return port.RunOutput{}, lErr
			}
			var decID string
			for id, d := range loaded.Decisions {
				if d.NativeQuestion != nil && !d.Resolved {
					decID = id
					break
				}
			}
			if decID == "" {
				return port.RunOutput{}, errors.New("expected open native question decision")
			}
			if err := svc.AnswerNativeQuestion(runCtx, c.ID, decID, "Option A"); err != nil {
				return port.RunOutput{}, err
			}
			select {
			case receivedAnswer = <-ansCh:
			case <-runCtx.Done():
				return port.RunOutput{}, runCtx.Err()
			}
			return port.RunOutput{Text: "turn 1 done with " + receivedAnswer, ModelFamily: "opencode-multi"}, nil
		}
		return port.RunOutput{Text: "turn 2 consumed queued steering", ModelFamily: "opencode-multi"}, nil
	}

	res, err := svc.SolveCaseAutonomously(ctx, app.AutonomousSolveRequest{CaseID: c.ID, SeatID: "dev", SessionID: "sess-liveq-1"})
	if err != nil || res.ResultingHillState != caseflow.Verified {
		t.Fatalf("solve: %+v err=%v", res, err)
	}
	if receivedAnswer != "Option A" {
		t.Fatalf("expected live question answer 'Option A', got %q", receivedAnswer)
	}
	if len(rec.steerCalls) != 0 {
		t.Fatalf("expected 0 SteerInFlight calls while live question open, got %+v", rec.steerCalls)
	}
	if steerRes.DeliveryStatus != app.SteeringStatusRegistered || steerRes.DeliveryMode != app.SteeringModeNextTurn {
		t.Fatalf("expected next_turn fallback during open live question, got %+v", steerRes)
	}
	if len(rec.execCalls) != 2 {
		t.Fatalf("expected 2 turns (turn 1 with answer + turn 2 consuming queued nudge), got %d", len(rec.execCalls))
	}
	if !strings.Contains(rec.execCalls[1].DirectPrompt, "also verify edge cases") {
		t.Fatalf("turn 2 prompt missing queued steering directive: %s", rec.execCalls[1].DirectPrompt)
	}
	entries, err := svc.ListCaseSteering(ctx, c.ID, zone.Secure)
	if err != nil || len(entries) != 1 || entries[0].DeliveryStatus != app.SteeringStatusApplied {
		t.Fatalf("expected queued steering entry to be applied after turn 2, got %+v err=%v", entries, err)
	}
}

type noopSteerCellProvider struct{ root string }

func (p *noopSteerCellProvider) CreateWorkCell(_ context.Context, caseID, taskID string, z zone.Zone, _ string) (port.Cell, error) {
	dir := filepath.Join(p.root, caseID+"-"+taskID)
	_ = os.MkdirAll(dir, 0o700)
	return port.Cell{ID: caseID + "-" + taskID, Kind: port.CellWork, Zone: z, Path: dir, RepoBacked: false}, nil
}
func (p *noopSteerCellProvider) CommitWorkCell(_ context.Context, c port.Cell, _ string) (port.Cell, bool, error) {
	return c, false, nil
}
func (p *noopSteerCellProvider) CreateVerifyCell(_ context.Context, c port.Cell) (port.Cell, error) {
	return c, nil
}
func (p *noopSteerCellProvider) CreateIntegrationCell(_ context.Context, _, _ string) (port.Cell, error) {
	return port.Cell{Path: p.root}, nil
}
func (p *noopSteerCellProvider) MergeIntoIntegration(_ context.Context, _ port.Cell, _, _ string) (string, error) {
	return "sha", nil
}
func (p *noopSteerCellProvider) AdvanceBranch(_ context.Context, _, _ string) error { return nil }
func (p *noopSteerCellProvider) TreeHash(_ context.Context, _ string) (string, error) {
	return "hash", nil
}
func (p *noopSteerCellProvider) Cleanup(_ context.Context, _ port.Cell) error { return nil }

type noopPassRunner struct{}

func (r *noopPassRunner) RunTaskChecks(_ context.Context, _ string, t pact.Task) ([]port.RunnerResult, error) {
	out := make([]port.RunnerResult, 0, len(t.VerifyCmds))
	for _, vc := range t.VerifyCmds {
		out = append(out, port.RunnerResult{RunnerID: vc.RunnerID, Passed: true, Output: "latency_ms=12\n"})
	}
	return out, nil
}
