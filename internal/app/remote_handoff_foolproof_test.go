package app

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/sayaya1090/nerv/internal/adapter/store/jsonl"
	"github.com/sayaya1090/nerv/internal/core/archetype"
	"github.com/sayaya1090/nerv/internal/core/caseflow"
	"github.com/sayaya1090/nerv/internal/core/delivery"
	"github.com/sayaya1090/nerv/internal/core/ledger"
	"github.com/sayaya1090/nerv/internal/core/workspace"
	"github.com/sayaya1090/nerv/internal/core/zone"
	"github.com/sayaya1090/nerv/internal/port"
)

type fakeSubmitRemotePeers struct {
	mu           sync.Mutex
	seatsByScope map[string][]port.RemoteSeat
	submitErr    error
	submitStatus string
	submitResult string
	submitted    []port.RemoteRequest
	collectRes   string
	collectFail  bool
	collectErr   error
	collectCh    chan struct{}
}

func (f *fakeSubmitRemotePeers) RemoteSeats(_ zone.Zone, project string) []port.RemoteSeat {
	f.mu.Lock()
	defer f.mu.Unlock()
	return append([]port.RemoteSeat(nil), f.seatsByScope[project]...)
}

func (f *fakeSubmitRemotePeers) Submit(_ context.Context, _ string, task port.RemoteRequest) (port.RemoteSubmitResult, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.submitted = append(f.submitted, task)
	if f.submitErr != nil {
		return port.RemoteSubmitResult{}, f.submitErr
	}
	status := f.submitStatus
	if status == "" {
		status = "pending"
	}
	return port.RemoteSubmitResult{Status: status, Result: f.submitResult}, nil
}

func (f *fakeSubmitRemotePeers) Collect(ctx context.Context, _ string, _ port.RemoteRequest) (string, bool, error) {
	if f.collectCh != nil {
		select {
		case <-f.collectCh:
		case <-ctx.Done():
			return "", false, ctx.Err()
		}
	}
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.collectRes, f.collectFail, f.collectErr
}

func newTestPeerGroup(t *testing.T, remote port.RemotePeers) (*Service, *peerGroup, *caseflow.Case) {
	t.Helper()
	ctx := t.Context()
	store, err := jsonl.New(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	svc := NewService(store, nil)
	svc.WithWorkspaces(map[string]workspace.Workspace{
		"ws-nerv": {ID: "ws-nerv", Name: "NERV", Seats: []string{"owner"}, Repositories: []string{"nerv"}},
	})
	svc.ConfigureRemotePeers(remote)
	ep := zone.EndpointProfile{Name: "local", Zone: zone.Secure, ApprovedForSecure: true}
	owner := archetype.Seat{SeatID: "owner", ArchetypeID: archetype.BackendDev, Zone: zone.Secure, Delegate: "magi", EndpointProfile: "local", AllowedNamespaces: []string{"services/**"}}
	if err := svc.ProvisionSeat(ctx, owner, ep); err != nil {
		t.Fatal(err)
	}
	c, err := svc.OpenCaseWithOptions(ctx, OpenCaseOptions{
		AutoGenerateID: true,
		WorkspaceID:    "ws-nerv",
		Zone:           zone.Secure,
		Goal:           "staging verify",
		AssignedSeat:   "owner",
		MaxMinutes:     30,
		MaxCostUSD:     2,
	})
	if err != nil {
		t.Fatal(err)
	}
	life, cancel := context.WithTimeout(ctx, 5*time.Minute)
	t.Cleanup(cancel)
	g := &peerGroup{
		svc:     svc,
		c:       c,
		owner:   owner,
		session: "default",
		step:    "uphill_consult",
		runID:   "run-1",
		ctx:     life,
		results: make(chan peerResult, 8),
	}
	return svc, g, c
}

func TestRemoteRequestWorkSyncSubmitFailureBlocksFalseSuccess(t *testing.T) {
	t.Parallel()
	remote := &fakeSubmitRemotePeers{
		seatsByScope: map[string][]port.RemoteSeat{
			"ws-nerv": {{Node: "node-staging", Seat: "staging-qa", Role: "스테이징 배포 및 통합 검증", Environment: "staging", Fingerprint: "fp-1"}},
		},
		submitErr: errors.New("remote node node-staging refused handoff (HTTP 403: unavailable)"),
	}
	svc, g, c := newTestPeerGroup(t, remote)
	ctx := t.Context()

	args, _ := json.Marshal(map[string]any{
		"key":      "staging-check",
		"node":     "node-staging",
		"seat":     "staging-qa",
		"request":  "스테이징 헬스체크 수행",
		"expected": "통과/실패 근거",
	})
	if _, err := g.tool(ctx, "request_work", args); err == nil || !strings.Contains(err.Error(), "403") {
		t.Fatalf("expected immediate 403 error from synchronous Submit, got %v", err)
	}

	events, err := svc.store.ReadCase(ctx, c.ID, 0)
	if err != nil {
		t.Fatal(err)
	}
	if works := CasePeerWork(events); len(works) != 0 {
		t.Fatalf("expected no remote_pending ledger record after failed Submit, got %+v", works)
	}
}

func TestRemoteRequestWorkFoolproofAndRRMatching(t *testing.T) {
	t.Parallel()
	doneCh := make(chan struct{})
	remote := &fakeSubmitRemotePeers{
		seatsByScope: map[string][]port.RemoteSeat{
			"ws-nerv": {
				{Node: "node-staging", Seat: "staging-qa", Role: "스테이징 환경 E2E 검증 및 헬스체크", Environment: "staging", Fingerprint: "fp-1"},
				{Node: "node-sec", Seat: "sec-auditor", Role: "보안 취약점 점검 및 감사", Environment: "security", Fingerprint: "fp-2"},
			},
		},
		collectRes: "staging ok",
		collectCh:  doneCh,
	}
	_, g, _ := newTestPeerGroup(t, remote)
	ctx := t.Context()

	// 1. list_peers includes type and copy-pasteable call_example.
	rawPeers, err := g.tool(ctx, "list_peers", nil)
	if err != nil {
		t.Fatalf("list_peers: %v", err)
	}
	peers := rawPeers.([]map[string]any)
	if len(peers) != 2 {
		t.Fatalf("expected 2 remote peers, got %d", len(peers))
	}
	if peers[0]["type"] != "remote" || peers[0]["call_example"] == nil {
		t.Fatalf("expected type=remote and call_example in list_peers, got %+v", peers[0])
	}

	// 2. Omitted node + vague Korean R&R/env name + Korean/spaced key + omitted expected -> auto-resolved & accepted!
	args, _ := json.Marshal(map[string]any{
		"key":     "스테이징 1차 검증",
		"seat":    "스테이징 에이전트",
		"request": "스테이징 배포 확인해줘",
	})
	res, err := g.tool(ctx, "request_work", args)
	if err != nil {
		t.Fatalf("expected R&R/env auto-resolution to succeed, got %v", err)
	}
	resp, ok := res.(remotePeerWorkResponse)
	if !ok {
		t.Fatalf("expected remotePeerWorkResponse, got %T", res)
	}
	if !resp.Accepted || resp.RemoteStatus != "pending" || resp.Node != "node-staging" || resp.To != "staging-qa" {
		t.Fatalf("unexpected response: %+v", resp)
	}
	if resp.ResolvedFrom == "" || !strings.Contains(resp.NextAction, "턴을 종료") {
		t.Fatalf("expected resolved_from and next_action guidance, got %+v", resp)
	}

	// 3. Unknown ambiguous query -> returns error listing candidate node/seat/env/R&R.
	badArgs, _ := json.Marshal(map[string]any{
		"seat":    "알수없는담당자",
		"request": "작업 요청",
	})
	if _, err := g.tool(ctx, "request_work", badArgs); err == nil || !strings.Contains(err.Error(), "node-staging") || !strings.Contains(err.Error(), "sec-auditor") {
		t.Fatalf("expected candidate list in error, got %v", err)
	}

	close(doneCh)
	g.wg.Wait()
}

func TestRemoteRequestWorkRetryAfterFailureWithSameKey(t *testing.T) {
	t.Parallel()
	remote := &fakeSubmitRemotePeers{
		seatsByScope: map[string][]port.RemoteSeat{
			"ws-nerv": {{Node: "node-staging", Seat: "staging-qa", Role: "스테이징 검증", Environment: "staging", Fingerprint: "fp-1"}},
		},
		collectRes:  "Remote handoff: rejected",
		collectFail: true,
	}
	_, g, _ := newTestPeerGroup(t, remote)
	ctx := t.Context()

	args, _ := json.Marshal(map[string]any{
		"key":      "staging-verify",
		"node":     "node-staging",
		"seat":     "staging-qa",
		"request":  "1차 검증 요청",
		"expected": "결과 보고",
	})
	firstRes, err := g.tool(ctx, "request_work", args)
	if err != nil {
		t.Fatalf("first request_work: %v", err)
	}
	first := firstRes.(remotePeerWorkResponse)
	// Wait for background Collect to record failed result.
	<-g.results
	g.wg.Wait()

	// Now retry with the exact SAME key (even with updated request text).
	remote.mu.Lock()
	remote.collectRes = "staging passed on retry"
	remote.collectFail = false
	remote.mu.Unlock()

	retryArgs, _ := json.Marshal(map[string]any{
		"key":      "staging-verify",
		"node":     "node-staging",
		"seat":     "staging-qa",
		"request":  "2차 재시도 검증 요청",
		"expected": "결과 보고",
	})
	secondRes, err := g.tool(ctx, "request_work", retryArgs)
	if err != nil {
		t.Fatalf("retry request_work after failure should succeed, got %v", err)
	}
	second := secondRes.(remotePeerWorkResponse)
	if second.ID == first.ID || !strings.HasPrefix(second.ID, first.ID+"-r") {
		t.Fatalf("expected fresh retry ID with -r suffix, first=%s second=%s", first.ID, second.ID)
	}
	ret := <-g.results
	g.wg.Wait()
	if ret.work.Failed || ret.work.Result != "staging passed on retry" {
		t.Fatalf("expected retry result to succeed, got %+v", ret.work)
	}
}

func TestReleaseVerificationPromptIncludesRemotePeersAndAllowsFailedRetry(t *testing.T) {
	t.Parallel()
	ctx := t.Context()
	store, err := jsonl.New(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	svc := NewService(store, nil)
	svc.WithWorkspaces(map[string]workspace.Workspace{
		"ws-nerv": {ID: "ws-nerv", Name: "NERV", Seats: []string{"verifier"}, Repositories: []string{"nerv"}},
	})
	svc.ConfigureRemotePeers(&fakeSubmitRemotePeers{
		seatsByScope: map[string][]port.RemoteSeat{
			"ws-nerv": {{Node: "node-staging", Seat: "staging-qa", Role: "스테이징 배포 검증", Environment: "staging", Fingerprint: "fp-1"}},
		},
	})
	ep := zone.EndpointProfile{Name: "local", Zone: zone.Secure, ApprovedForSecure: true}
	if err := svc.ProvisionSeat(ctx, archetype.Seat{SeatID: "verifier", ArchetypeID: archetype.BackendDev, Zone: zone.Secure, EndpointProfile: "local", Delegate: "spy", AllowedNamespaces: []string{"services/**"}}, ep); err != nil {
		t.Fatal(err)
	}
	rel := delivery.Release{
		ReleaseID:   "REL-STG-1",
		WorkspaceID: "ws-nerv",
		Version:     "v1.2.3",
		Title:       "Staging Release",
		Zone:        zone.Secure,
		State:       delivery.ReleaseTesting,
		Deployment: delivery.DeploymentPlan{
			Environment:  delivery.EnvStaging,
			Strategy:     delivery.StrategyRolling,
			CandidateSHA: "deadbeef",
			RollbackRef:  "v1.2.2",
		},
		TestSchedule: []delivery.TestMilestone{{
			MilestoneID: "stg-check",
			StageID:     "staging",
			Title:       "스테이징 통합 검증",
			Mode:        "agent_auto",
			PlannedDate: "2026-12-15",
			Status:      delivery.MilestonePending,
		}},
	}
	prompt := buildReleaseVerificationPromptWithPeers(rel, rel.TestSchedule[0], []port.RemoteSeat{
		{Node: "node-staging", Seat: "staging-qa", Role: "스테이징 배포 검증", Environment: "staging"},
	})
	for _, want := range []string{"node-staging", "staging-qa", "스테이징 배포 검증", "request_work", `"accepted": true`, "턴을 종료"} {
		if !strings.Contains(prompt, want) {
			t.Fatalf("expected verification prompt to contain %q, got:\n%s", want, prompt)
		}
	}

	// Verify failed agent_auto milestone can be retried with force=false (creates a fresh verification case).
	if _, err := svc.PlanRelease(ctx, rel); err != nil {
		t.Fatal(err)
	}
	_, firstVCID, err := svc.RunReleaseAgentVerificationMilestone(ctx, rel.ReleaseID, "stg-check", false)
	if err != nil {
		t.Fatalf("first RunReleaseAgentVerificationMilestone: %v", err)
	}
	if _, _, err := svc.UpdateReleaseMilestone(ctx, rel.ReleaseID, "stg-check", delivery.MilestoneFailed, "verifier", "staging failed", ""); err != nil {
		t.Fatalf("UpdateReleaseMilestone failed: %v", err)
	}
	_, retryVCID, err := svc.RunReleaseAgentVerificationMilestone(ctx, rel.ReleaseID, "stg-check", false)
	if err != nil {
		t.Fatalf("retry RunReleaseAgentVerificationMilestone after failure: %v", err)
	}
	if retryVCID == firstVCID {
		t.Fatalf("expected new verification case ID on failed milestone retry, got same %s", retryVCID)
	}

	// Older replan events left a pending milestone linked to an unarchived case.
	pending, _, err := svc.UpdateReleaseMilestone(ctx, rel.ReleaseID, "stg-check", delivery.MilestonePending, "", "", "")
	if err != nil || pending.TestSchedule[0].VerificationCaseID != retryVCID {
		t.Fatalf("prepare legacy pending link: %v", err)
	}
	stale, err := svc.LoadCase(ctx, retryVCID)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := svc.solveConsultation(ctx, stale, archetype.Seat{SeatID: "verifier", Zone: zone.Secure}, "", ""); !errors.Is(err, ErrVerificationMilestoneScopeDenied) {
		t.Fatalf("stale verification should stop before consultation: %v", err)
	}
	_, freshID, err := svc.RunReleaseAgentVerificationMilestone(ctx, rel.ReleaseID, "stg-check", false)
	if err != nil || freshID == "" || freshID == retryVCID {
		t.Fatalf("expected fresh case after replan, got %q: %v", freshID, err)
	}

	// Verify that an idle verification case with AssignedSeat can be archived, while a running one cannot.
	vc, err := svc.OpenCaseWithOptions(ctx, OpenCaseOptions{
		AutoGenerateID: true,
		WorkspaceID:    "ws-nerv",
		Zone:           zone.Secure,
		Goal:           "staging verify",
		AssignedSeat:   "verifier",
		MaxMinutes:     30,
		MaxCostUSD:     2,
		VerificationTarget: &caseflow.VerificationTarget{
			ReleaseID:    rel.ReleaseID,
			StageID:      "staging",
			MilestoneID:  "stg-check",
			CandidateSHA: "deadbeef",
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	// Move to Coordinating (as solveConsultation does on incomplete report) with AssignedSeat set.
	raw, _ := json.Marshal(hillMovedPayload{From: vc.State, To: caseflow.Coordinating, AssignedSeat: "verifier"})
	if _, err := store.AppendCase(ctx, vc.ID, ledger.Event{Type: ledger.HillMoved, Zone: vc.Zone, CaseID: vc.ID, Data: raw}); err != nil {
		t.Fatal(err)
	}
	_, finish := svc.registerActiveRun(ctx, ActiveRunInfo{RunID: "verify-run", CaseID: vc.ID, Zone: vc.Zone})
	if _, err := svc.SetCaseArchived(ctx, vc.ID, true); err == nil {
		finish()
		t.Fatal("expected active running verification case to reject archiving")
	}
	finish()
	if meta, err := svc.SetCaseArchived(ctx, vc.ID, true); err != nil || !meta.Archived {
		t.Fatalf("expected idle verification case to be archivable, got %+v %v", meta, err)
	}
}
