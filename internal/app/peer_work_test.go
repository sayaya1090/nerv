package app_test

import (
	"context"
	"encoding/json"
	"fmt"
	"github.com/sayaya1090/nerv/internal/adapter/cell"
	"github.com/sayaya1090/nerv/internal/adapter/declass"
	"github.com/sayaya1090/nerv/internal/adapter/store/jsonl"
	"github.com/sayaya1090/nerv/internal/app"
	"github.com/sayaya1090/nerv/internal/core/archetype"
	"github.com/sayaya1090/nerv/internal/core/caseflow"
	"github.com/sayaya1090/nerv/internal/core/zone"
	"github.com/sayaya1090/nerv/internal/port"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

type peerTestDelegate struct {
	multiSeatStepFakeDelegate
	run func(context.Context, port.ExecuteRequest) (port.RunOutput, error)
}

func (d *peerTestDelegate) Execute(ctx context.Context, req port.ExecuteRequest) (port.RunOutput, error) {
	return d.run(ctx, req)
}

func TestParallelPeerWorkReturnsToOriginalSession(t *testing.T) {
	t.Parallel()
	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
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
	svc := app.NewService(store, declass.New()).WithHomeDir(t.TempDir()).WithRepos(map[string]string{"billing": repo}).WithEndpointAuthAvailability(func(zone.EndpointProfile) bool { return true })
	peerReady := make(chan string, 2)
	release := make(chan struct{})
	received := map[string]int{}
	calls := 0
	adapter := &peerTestDelegate{multiSeatStepFakeDelegate: multiSeatStepFakeDelegate{delegate: "magi"}}
	adapter.run = func(ctx context.Context, r port.ExecuteRequest) (port.RunOutput, error) {
		if r.Task.Seat != "owner" {
			if r.Task.Seat == "peer-b" {
				args := json.RawMessage(`{"key":"send-result","seat":"owner","request":"report back","expected":"ack"}`)
				if _, err := port.CasePeerTools(ctx)(ctx, "request_work", args); err == nil || !strings.Contains(err.Error(), "final answer") {
					return port.RunOutput{}, fmt.Errorf("reply opened another handoff: %v", err)
				}
			}
			if r.Task.Seat == "peer-b" && (!strings.Contains(r.DirectPrompt, "당신의 에이전트 ID: peer-b") || !strings.Contains(r.DirectPrompt, "- peer-b (본인) | release review")) {
				return port.RunOutput{}, fmt.Errorf("missing self-identified role update for peer-b")
			}
			if r.Task.Seat == "peer-c" && (!strings.Contains(r.DirectPrompt, "당신의 에이전트 ID: peer-c") || !strings.Contains(r.DirectPrompt, "- peer-b | release review")) {
				return port.RunOutput{}, fmt.Errorf("missing team role roster for peer-c")
			}
			if r.Task.SessionID != "resident-"+r.Task.Seat {
				return port.RunOutput{}, fmt.Errorf("wrong session %s", r.Task.SessionID)
			}
			if r.OnOutput != nil {
				r.OnOutput(`{"todos":[{"content":"Verification","status":"completed"}]}`)
			}
			peerReady <- r.Task.Seat
			select {
			case <-release:
			case <-ctx.Done():
				return port.RunOutput{}, ctx.Err()
			}
			if err := os.WriteFile(filepath.Join(r.CellPath, "services", r.Task.Seat+".txt"), []byte("checked"), 0600); err != nil {
				return port.RunOutput{}, err
			}
			return port.RunOutput{Text: "verified " + r.Task.Seat}, nil
		}
		if r.Task.SessionID != "owner-session" {
			return port.RunOutput{}, fmt.Errorf("wrong owner session")
		}
		calls++
		if calls == 1 {
			tool := port.CasePeerTools(ctx)
			if tool == nil {
				return port.RunOutput{}, fmt.Errorf("owner lacks peer tools")
			}
			peers, err := tool(ctx, "list_peers", nil)
			if err != nil || len(peers.([]map[string]any)) != 2 {
				return port.RunOutput{}, fmt.Errorf("roster: %v %v", peers, err)
			}
			for _, seat := range []string{"peer-b", "peer-c", "peer-b"} {
				args, _ := json.Marshal(map[string]string{"key": seat, "seat": seat, "request": "검증", "expected": "검증 결과"})
				if _, err := tool(ctx, "request_work", args); err != nil {
					return port.RunOutput{}, err
				}
			}
			for range 2 {
				select {
				case <-peerReady:
				case <-ctx.Done():
					return port.RunOutput{}, ctx.Err()
				}
			}
			close(release)
		} else {
			var p app.PeerWork
			_, raw, _ := strings.Cut(r.DirectPrompt, "\n")
			if err := json.Unmarshal([]byte(raw), &p); err != nil {
				return port.RunOutput{}, err
			}
			if p.Failed || p.SHA == "" {
				return port.RunOutput{}, fmt.Errorf("peer failed: %+v", p)
			}
			received[p.To]++
		}
		return port.RunOutput{Text: "검증 보고서"}, nil
	}
	svc.WithExecutionEngine(cells, &stepTestRunner{}, map[string]port.DelegateAdapter{"magi": adapter})
	ep := zone.EndpointProfile{Name: "corp", Zone: zone.Secure, Harnesses: []string{"magi"}, BaseURL: "http://127.0.0.1:8080/v1", FallbackModel: "m1", ApprovedForSecure: true}
	svc.WithEndpoints([]zone.EndpointProfile{ep})
	for _, id := range []string{"owner", "peer-b", "peer-c"} {
		if err := svc.ProvisionSeat(ctx, archetype.Seat{SeatID: id, ArchetypeID: archetype.CodeReadWrite, Zone: zone.Secure, RepoID: "billing", Delegate: "magi", EndpointProfile: "corp", Model: "m1", AllowedNamespaces: []string{"services/**"}}, ep); err != nil {
			t.Fatal(err)
		}
		svc.SetResidentSession(zone.Secure, id, "resident-"+id, true)
	}
	if err := svc.SaveTeamRoles(ctx, zone.Secure, app.TeamRoles{Text: "peer-b | release review"}); err != nil {
		t.Fatal(err)
	}
	if err := svc.SaveTeamRoles(ctx, zone.Secure, app.TeamRoles{}); err != app.ErrRoleConflict {
		t.Fatalf("stale role save: %v", err)
	}
	c, err := svc.OpenCaseWithOptions(ctx, app.OpenCaseOptions{ID: "CASE-PEER", Goal: "협업 검증", AssignedSeat: "owner", AssignedSession: "owner-session", Zone: zone.Secure, MaxMinutes: 5, MaxCostUSD: 1})
	if err != nil {
		t.Fatal(err)
	}
	out, err := svc.SolveCaseAutonomously(ctx, app.AutonomousSolveRequest{CaseID: c.ID})
	if err != nil || out.ResultingHillState != caseflow.Verified || calls != 3 || received["peer-b"] != 1 || received["peer-c"] != 1 {
		t.Fatalf("result=%+v replies=%v calls=%d err=%v", out, received, calls, err)
	}
	evs, err := store.ReadCase(ctx, c.ID, 0)
	if err != nil {
		t.Fatal(err)
	}
	jobs := app.CasePeerWork(evs)
	if len(jobs) != 2 {
		t.Fatalf("jobs: %+v", jobs)
	}
	ids, err := store.ListCases(ctx)
	if err != nil || len(ids) != 3 {
		t.Fatalf("unexpected cases %v: %v", ids, err)
	}
	for _, j := range jobs {
		child, err := svc.LoadCase(ctx, j.ChildCase)
		if err != nil || child.HandoffResult == nil || child.HandoffResult.Text != j.Result || child.ParentCase != c.ID || child.State != caseflow.Verified || child.AssignedSeat != j.To {
			t.Fatalf("child=%+v err=%v", child, err)
		}
		steps := svc.ListCaseSteps(j.ChildCase, zone.Secure, zone.Secure)
		if len(steps) != 1 || steps[0].Status != "done" {
			t.Fatalf("missing child native plan: %+v", steps)
		}
		if j.Status != "delivered" {
			t.Fatalf("job %+v", j)
		}
	}
}

type remoteReport struct{ calls int }

func (*remoteReport) RemoteSeats(z zone.Zone, project string) []port.RemoteSeat {
	if z != zone.Secure || project != "billing" {
		return nil
	}
	return []port.RemoteSeat{{Node: "test-lab", Seat: "owner", Role: "verify", Fingerprint: "test-cert"}}
}
func (r *remoteReport) Collect(ctx context.Context, node string, t port.RemoteRequest) (string, bool, error) {
	if node != "test-lab" || t.Project != "billing" || t.Zone != zone.Secure || t.Parent != "CASE-REMOTE" || t.Seat != "owner" || t.Expires.IsZero() {
		return "", false, fmt.Errorf("unexpected destination %+v", t)
	}
	r.calls++
	return "approved report", false, nil
}
func TestRemotePeerReturnsOnceToOriginalSession(t *testing.T) {
	t.Parallel()
	repo, _ := initBillingRepo(t)
	store, err := jsonl.New(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	cells, err := cell.NewMultiRepoProvider(map[string]string{"billing": repo}, "billing", t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	svc := app.NewService(store, declass.New()).WithHomeDir(t.TempDir()).WithRepos(map[string]string{"billing": repo}).WithEndpointAuthAvailability(func(zone.EndpointProfile) bool { return true })
	remote := &remoteReport{}
	svc.ConfigureRemotePeers(remote)
	calls := 0
	adapter := &peerTestDelegate{multiSeatStepFakeDelegate: multiSeatStepFakeDelegate{delegate: "magi"}}
	adapter.run = func(ctx context.Context, r port.ExecuteRequest) (port.RunOutput, error) {
		if r.Task.SessionID != "owner-session" {
			return port.RunOutput{}, fmt.Errorf("wrong session %q", r.Task.SessionID)
		}
		calls++
		if calls == 1 {
			tool := port.CasePeerTools(ctx)
			peers, e := tool(ctx, "list_peers", nil)
			if e != nil || len(peers.([]map[string]any)) != 1 {
				return port.RunOutput{}, fmt.Errorf("remote discovery %v %v", peers, e)
			}
			for range 2 {
				_, e = tool(ctx, "request_work", json.RawMessage(`{"key":"verify","node":"test-lab","seat":"owner","request":"check","expected":"report"}`))
				if e != nil {
					return port.RunOutput{}, e
				}
			}
		} else if !strings.Contains(r.DirectPrompt, "approved report") {
			return port.RunOutput{}, fmt.Errorf("missing remote result")
		}
		return port.RunOutput{Text: "verification report complete"}, nil
	}
	svc.WithExecutionEngine(cells, &stepTestRunner{}, map[string]port.DelegateAdapter{"magi": adapter})
	ep := zone.EndpointProfile{Name: "corp", Zone: zone.Secure, Harnesses: []string{"magi"}, BaseURL: "http://127.0.0.1:8080/v1", FallbackModel: "m1", ApprovedForSecure: true}
	svc.WithEndpoints([]zone.EndpointProfile{ep})
	ctx := t.Context()
	if err := svc.ProvisionSeat(ctx, archetype.Seat{SeatID: "owner", ArchetypeID: archetype.CodeReadWrite, Zone: zone.Secure, RepoID: "billing", Delegate: "magi", EndpointProfile: "corp", Model: "m1", AllowedNamespaces: []string{"services/**"}}, ep); err != nil {
		t.Fatal(err)
	}
	c, err := svc.OpenCaseWithOptions(ctx, app.OpenCaseOptions{ID: "CASE-REMOTE", Goal: "test remote", AssignedSeat: "owner", AssignedSession: "owner-session", Zone: zone.Secure, MaxMinutes: 3, MaxCostUSD: 1})
	if err != nil {
		t.Fatal(err)
	}
	if _, err = svc.SolveCaseAutonomously(ctx, app.AutonomousSolveRequest{CaseID: c.ID}); err != nil {
		t.Fatal(err)
	}
	evs, err := store.ReadCase(ctx, c.ID, 0)
	if err != nil {
		t.Fatal(err)
	}
	jobs := app.CasePeerWork(evs)
	if len(jobs) != 1 || jobs[0].Node != "test-lab" || jobs[0].Status != "delivered" || jobs[0].ChildCase != "" || remote.calls != 1 || calls != 2 {
		t.Fatalf("handoff %+v calls %d/%d", jobs, remote.calls, calls)
	}
}
