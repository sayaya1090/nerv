package app

import (
	"context"
	"encoding/json"
	"os"
	"strings"
	"testing"

	"github.com/sayaya1090/nerv/internal/adapter/declass"
	"github.com/sayaya1090/nerv/internal/adapter/gitrepo"
	"github.com/sayaya1090/nerv/internal/adapter/store/jsonl"
	"github.com/sayaya1090/nerv/internal/core/archetype"
	"github.com/sayaya1090/nerv/internal/core/workspace"
	"github.com/sayaya1090/nerv/internal/core/zone"
	"github.com/sayaya1090/nerv/internal/port"
)

type stubRemoteWorkspacePeers struct {
	byScope   map[string][]port.RemoteSeat
	collected []port.RemoteRequest
}

func (r *stubRemoteWorkspacePeers) RemoteSeats(_ zone.Zone, project string) []port.RemoteSeat {
	return r.byScope[project]
}

func (r *stubRemoteWorkspacePeers) Collect(_ context.Context, _ string, req port.RemoteRequest) (string, bool, error) {
	r.collected = append(r.collected, req)
	return "design review completed for " + req.Project, false, nil
}

type stubConsultDelegate struct{}

func (*stubConsultDelegate) Name() string        { return "codex" }
func (*stubConsultDelegate) ModelFamily() string { return "gpt-5" }
func (*stubConsultDelegate) Probe(context.Context) (port.ProbeResult, error) {
	return port.ProbeResult{Delegate: "codex", Healthy: true}, nil
}
func (*stubConsultDelegate) Consult(_ context.Context, req port.ConsultRequest) (port.RunOutput, error) {
	return port.RunOutput{Text: "consult ok: " + req.SeatID}, nil
}
func (*stubConsultDelegate) Execute(context.Context, port.ExecuteRequest) (port.RunOutput, error) {
	return port.RunOutput{}, nil
}
func (*stubConsultDelegate) Verify(context.Context, port.VerifyRequest) (port.RunOutput, error) {
	return port.RunOutput{}, nil
}
func (*stubConsultDelegate) Interrupt(context.Context, string) error { return nil }

func TestRemoteHandoffWorkspaceScope_NonRepoSeatDiscoveryAndConsultFailClosed(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	st, err := jsonl.New(t.TempDir())
	if err != nil {
		t.Fatalf("jsonl.New: %v", err)
	}
	folderDir := t.TempDir()
	svc := NewService(st, declass.New()).WithRepositoryPorts(gitrepo.Local()).
		WithEndpoints([]zone.EndpointProfile{{Name: "ep-sec", Zone: zone.Secure, ApprovedForSecure: true}}).
		WithEndpointAuthAvailability(func(zone.EndpointProfile) bool { return true })
	svc.WithExecutionEngine(nil, nil, map[string]port.DelegateAdapter{"codex": &stubConsultDelegate{}})
	svc.stateRoot = t.TempDir()
	svc.WithWorkspaces(map[string]workspace.Workspace{
		"ws-design": {ID: "ws-design", Seats: []string{"design-local"}},
		"ws-other":  {ID: "ws-other", Seats: []string{"other-seat"}},
	})

	// Provision a non-repository (local folder only, RepoID == "") seat.
	designSeat := archetype.Seat{
		SeatID:            "design-local",
		ArchetypeID:       archetype.BackendDev,
		Zone:              zone.Secure,
		Delegate:          "codex",
		EndpointProfile:   "ep-sec",
		Folder:            folderDir,
		AllowedNamespaces: []string{"services/**"},
		Responsibility:    "Architecture and design docs",
	}
	if err := svc.ProvisionSeat(ctx, designSeat, zone.EndpointProfile{Name: "ep-sec", Zone: zone.Secure, ApprovedForSecure: true}); err != nil {
		t.Fatalf("ProvisionSeat: %v", err)
	}

	// 1. SeatMatchesRemoteScope allows workspace membership even with empty RepoID, and rejects other workspaces/zones.
	if !svc.SeatMatchesRemoteScope(designSeat, zone.Secure, "ws-design") {
		t.Fatalf("expected SeatMatchesRemoteScope=true for workspace member ws-design")
	}
	if svc.SeatMatchesRemoteScope(designSeat, zone.Secure, "ws-other") {
		t.Fatalf("expected SeatMatchesRemoteScope=false for unrelated workspace ws-other")
	}
	if svc.SeatMatchesRemoteScope(designSeat, zone.Open, "ws-design") {
		t.Fatalf("expected SeatMatchesRemoteScope=false for mismatched zone")
	}

	// 2. Peer discovery (list_peers) and handoff (request_work) work via workspace scope key "ws-design"
	//    while staying isolated from "ws-other".
	remote := &stubRemoteWorkspacePeers{
		byScope: map[string][]port.RemoteSeat{
			"ws-design": {{Node: "node-b", Seat: "remote-architect", Role: "review", Fingerprint: "pin-b"}},
			"ws-other":  {{Node: "node-c", Seat: "secret-seat", Role: "ops", Fingerprint: "pin-c"}},
		},
	}
	svc.ConfigureRemotePeers(remote)

	c, err := svc.OpenCaseWithOptions(ctx, OpenCaseOptions{
		ID:           "CASE-WS-REMOTE",
		Goal:         "Cross-node design review",
		Zone:         zone.Secure,
		WorkspaceID:  "ws-design",
		AssignedSeat: "design-local",
		MaxMinutes:   30,
		MaxCostUSD:   5.0,
	})
	if err != nil {
		t.Fatalf("OpenCaseWithOptions: %v", err)
	}
	g := &peerGroup{
		svc:     svc,
		c:       c,
		owner:   designSeat,
		step:    "case_solve",
		session: "default",
		ctx:     ctx,
		results: make(chan peerResult, 8),
	}

	rawPeers, err := g.tool(ctx, "list_peers", nil)
	if err != nil {
		t.Fatalf("list_peers: %v", err)
	}
	peersJSON, _ := json.Marshal(rawPeers)
	if !strings.Contains(string(peersJSON), "remote-architect") {
		t.Fatalf("expected list_peers to expose ws-design remote peer, got %s", string(peersJSON))
	}
	if strings.Contains(string(peersJSON), "secret-seat") {
		t.Fatalf("expected list_peers to isolate ws-other remote peer, got %s", string(peersJSON))
	}

	reqArgs, _ := json.Marshal(map[string]any{
		"key":      "arch-check",
		"node":     "node-b",
		"seat":     "remote-architect",
		"request":  "Review design doc",
		"expected": "Summary",
	})
	if _, err := g.tool(ctx, "request_work", reqArgs); err != nil {
		t.Fatalf("request_work via workspace scope: %v", err)
	}
	g.wg.Wait()
	if len(remote.collected) != 1 || remote.collected[0].Project != "ws-design" {
		t.Fatalf("expected remote Collect with Project=ws-design, got %+v", remote.collected)
	}

	// 3. ConsultPublishedSeat on the receiving side allows workspace-scoped non-repo seat and fails closed for non-member workspace.
	if err := os.MkdirAll(folderDir, 0o755); err != nil {
		t.Fatal(err)
	}
	ans, err := svc.ConsultPublishedSeat(ctx, port.RemoteRequest{
		ID:       "req-ws-1",
		Seat:     "design-local",
		Project:  "ws-design",
		Zone:     zone.Secure,
		Request:  "Check architecture",
		Expected: "Brief",
	})
	if err != nil || !strings.Contains(ans, "consult ok") {
		t.Fatalf("ConsultPublishedSeat for ws-design member: ans=%q err=%v", ans, err)
	}
	if _, err := svc.ConsultPublishedSeat(ctx, port.RemoteRequest{
		ID:       "req-ws-2",
		Seat:     "design-local",
		Project:  "ws-other",
		Zone:     zone.Secure,
		Request:  "Check architecture",
		Expected: "Brief",
	}); err == nil || !strings.Contains(err.Error(), "remote seat scope changed") {
		t.Fatalf("expected fail-closed remote seat scope changed for ws-other, got %v", err)
	}
}
