package web

import (
	"bytes"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/sayaya1090/nerv/internal/adapter/cell"
	"github.com/sayaya1090/nerv/internal/adapter/store/jsonl"
	"github.com/sayaya1090/nerv/internal/app"
	"github.com/sayaya1090/nerv/internal/core/archetype"
	"github.com/sayaya1090/nerv/internal/core/caseflow"
	"github.com/sayaya1090/nerv/internal/core/ledger"
	"github.com/sayaya1090/nerv/internal/core/workspace"
	"github.com/sayaya1090/nerv/internal/core/zone"
	"github.com/sayaya1090/nerv/internal/port"
)

func TestRepairDecisionQueue(t *testing.T) {
	ctx := t.Context()
	store, err := jsonl.New(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	ep := zone.EndpointProfile{Name: "local", Zone: zone.Secure, Harnesses: []string{"claude"}, BaseURL: "https://api.example.com", ApprovedForSecure: true, Capabilities: []string{"file_edit", "shell_exec", "test_run", "git_ops"}}
	repo := t.TempDir()
	cells, err := cell.NewMultiRepoProvider(map[string]string{"repo": repo}, "repo", t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	svc := app.NewService(store, nil).WithRepos(map[string]string{"repo": repo}).WithEndpoints([]zone.EndpointProfile{ep}).WithEndpointAuthAvailability(func(zone.EndpointProfile) bool { return true }).WithExecutionEngine(cells, nil, map[string]port.DelegateAdapter{"claude": webWsAssignStubDelegate{}})
	ids := []string{"qa", "ui"}
	for _, id := range ids {
		if err := svc.ProvisionSeat(ctx, archetype.Seat{SeatID: id, ArchetypeID: archetype.CodeReadWrite, Zone: zone.Secure, RepoID: "repo", Delegate: "claude", EndpointProfile: ep.Name, AllowedNamespaces: []string{"services/**"}}, ep); err != nil {
			t.Fatal(err)
		}
	}
	svc.WithWorkspaces(map[string]workspace.Workspace{"ws": {ID: "ws", Seats: ids, Repositories: []string{"repo"}}})
	c, err := svc.OpenCaseWithOptions(ctx, app.OpenCaseOptions{ID: "CASE-426", WorkspaceID: "ws", Zone: zone.Secure, Goal: "fix console", AssignedSeat: "qa", MaxCostUSD: 2, MaxMinutes: 20})
	if err != nil {
		t.Fatal(err)
	}
	d := caseflow.DecisionItem{DecisionID: "dec_repair", CaseID: c.ID, Zone: c.Zone, Kind: caseflow.KindAgentClarify, BlockingCase: true, RefID: "qa", Headline: "repair", TriedAndEvidence: []string{"test failed"},
		Repair:  &caseflow.RepairAssignment{WorkspaceID: "ws", RepoID: "repo", TargetSeat: "ui", VerifierSeat: "qa", DecisionID: "dec_repair", ExecutionType: "execute"},
		Options: []caseflow.DecisionOption{{OptionID: caseflow.AssignRepair, Label: "irrelevant"}}}
	data, _ := json.Marshal(d)
	if _, err := store.AppendCase(ctx, c.ID, ledger.Event{Type: ledger.DecisionRequested, CaseID: c.ID, Zone: c.Zone, Actor: ledger.Actor{Kind: "seat", ID: "qa"}, Data: data}); err != nil {
		t.Fatal(err)
	}
	s, err := NewServer(svc, store, Config{SessionToken: "admin-test"})
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	s.caseExecMu.Lock()
	s.seatRunning["ui"] = "busy"
	s.caseExecMu.Unlock()
	items, err := s.reviewInbox(ctx)
	if err != nil {
		t.Fatal(err)
	}
	body := map[string]string{"case_id": c.ID, "decision_id": d.DecisionID, "option": caseflow.AssignRepair, "snapshot_token": webInboxSnapshot(items)}
	post := func(token string) *httptest.ResponseRecorder {
		b, _ := json.Marshal(body)
		req := httptest.NewRequest(http.MethodPost, "http://127.0.0.1/api/decisions/resolve", bytes.NewReader(b))
		req.Header.Set("Content-Type", "application/json")
		req.Header.Set("X-Nerv-Token", token)
		rec := httptest.NewRecorder()
		s.ServeHTTP(rec, req)
		return rec
	}
	if rec := post("denied"); rec.Code < 400 {
		t.Fatal("unauthorized")
	}
	body["seat_id"] = "qa"
	if rec := post("admin-test"); rec.Code < 400 {
		t.Fatal("override")
	}
	delete(body, "seat_id")
	rec := post("admin-test")
	var result struct {
		Accepted bool   `json:"repair_accepted"`
		Queued   bool   `json:"queued"`
		Seat     string `json:"assigned_seat"`
	}
	if rec.Code != 200 || json.Unmarshal(rec.Body.Bytes(), &result) != nil || !result.Accepted || !result.Queued || result.Seat != "ui" {
		t.Fatalf("%d %s", rec.Code, rec.Body)
	}
	if rec := post("admin-test"); rec.Code != 409 {
		t.Fatalf("duplicate: %d %s", rec.Code, rec.Body)
	}
	s.caseExecMu.Lock()
	defer s.caseExecMu.Unlock()
	if len(s.seatQueues["ui"]) != 1 || len(s.seatQueues["qa"]) != 0 || s.caseRunning[c.ID] != caseIdle {
		t.Fatal("queued request started or duplicated")
	}
}
