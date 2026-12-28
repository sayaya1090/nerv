package web

import (
	"bytes"
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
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

// Commit a competing revision after all approval checks and before the
// conditional write. The real JSONL store must reject the stale revision.
type repairRaceStore struct {
	*jsonl.Store
	change *ledger.Event
}

func (s *repairRaceStore) AppendCaseIfSeq(ctx context.Context, id string, seq int64, events ...ledger.Event) ([]int64, error) {
	if s.change != nil && len(events) > 0 && events[0].Type == ledger.DecisionResolved {
		if _, err := s.Store.AppendCaseIfSeq(ctx, id, seq, *s.change); err != nil {
			return nil, err
		}
		s.change = nil
	}
	return s.Store.AppendCaseIfSeq(ctx, id, seq, events...)
}

func TestRepairDecisionQueue(t *testing.T) {
	for _, scenario := range []string{"restart", "owner_changed", "state_changed", "wrong_zone", "wrong_workspace", "wrong_type", "removed_seat", "read_only"} {
		t.Run(scenario, func(t *testing.T) { testRepairQueue(t, scenario) })
	}
}

func testRepairQueue(t *testing.T, scenario string) {
	ctx := t.Context()
	root := t.TempDir()
	disk, err := jsonl.New(root)
	if err != nil {
		t.Fatal(err)
	}
	store := &repairRaceStore{Store: disk}
	ep := zone.EndpointProfile{Name: "local", Zone: zone.Secure, Harnesses: []string{"claude"}, BaseURL: "https://api.example.com", ApprovedForSecure: true, Capabilities: []string{"file_edit", "shell_exec", "test_run", "git_ops"}}
	repo := t.TempDir()
	cells, err := cell.NewMultiRepoProvider(map[string]string{"repo": repo}, "repo", t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	ids := []string{"qa", "ui"}
	newService := func(st port.LedgerStore) *app.Service {
		service := app.NewService(st, nil).WithRepos(map[string]string{"repo": repo}).WithEndpoints([]zone.EndpointProfile{ep}).WithEndpointAuthAvailability(func(zone.EndpointProfile) bool { return true }).WithExecutionEngine(cells, nil, map[string]port.DelegateAdapter{"claude": webWsAssignStubDelegate{}})
		service.WithWorkspaces(map[string]workspace.Workspace{"ws": {ID: "ws", Seats: ids, Repositories: []string{"repo"}}})
		return service
	}
	svc := newService(store)
	for _, id := range ids {
		role := archetype.CodeReadWrite
		if id == "ui" && scenario == "read_only" {
			role = archetype.CodeReadOnly
		}
		if err := svc.ProvisionSeat(ctx, archetype.Seat{SeatID: id, ArchetypeID: role, Zone: zone.Secure, RepoID: "repo", Delegate: "claude", EndpointProfile: ep.Name, AllowedNamespaces: []string{"services/**"}}, ep); err != nil {
			t.Fatal(err)
		}
	}
	c, err := svc.OpenCaseWithOptions(ctx, app.OpenCaseOptions{ID: "CASE-426", WorkspaceID: "ws", Zone: zone.Secure, Goal: "fix console", AssignedSeat: "qa", MaxCostUSD: 2, MaxMinutes: 20})
	if err != nil {
		t.Fatal(err)
	}
	d := caseflow.DecisionItem{DecisionID: "dec_repair", CaseID: c.ID, Zone: c.Zone, Kind: caseflow.KindAgentClarify, BlockingCase: true, RefID: "qa", Headline: "repair", TriedAndEvidence: []string{"test failed"},
		Repair:  &caseflow.RepairAssignment{WorkspaceID: "ws", RepoID: "repo", TargetSeat: "ui", VerifierSeat: "qa", DecisionID: "dec_repair", ExecutionType: "execute"},
		Options: []caseflow.DecisionOption{{OptionID: caseflow.AssignRepair, Label: "irrelevant"}}}
	switch scenario {
	case "wrong_zone":
		d.Zone = zone.Open
	case "wrong_workspace":
		d.Repair.WorkspaceID = "other"
	case "wrong_type":
		d.Repair.ExecutionType = "investigate"
	}
	data, _ := json.Marshal(d)
	if _, err := store.AppendCase(ctx, c.ID, ledger.Event{Type: ledger.DecisionRequested, CaseID: c.ID, Zone: c.Zone, Actor: ledger.Actor{Kind: "seat", ID: "qa"}, Data: data}); err != nil {
		t.Fatal(err)
	}
	s, err := NewServer(svc, store, Config{SessionToken: "admin-test"})
	if err != nil {
		t.Fatal(err)
	}
	defer func() { s.Close() }()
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
	wantSeat, wantState := "qa", caseflow.BlockedOnDecision
	switch scenario {
	case "owner_changed", "state_changed":
		if scenario == "owner_changed" {
			wantSeat = "ui"
		} else {
			wantState = caseflow.Coordinating
		}
		move, _ := json.Marshal(map[string]any{"from": caseflow.BlockedOnDecision, "to": wantState, "assigned_seat": wantSeat})
		store.change = &ledger.Event{Type: ledger.HillMoved, CaseID: c.ID, Zone: c.Zone, Actor: ledger.Actor{Kind: "manager", ID: "other"}, Data: move}
	case "removed_seat":
		svc.WithWorkspaces(map[string]workspace.Workspace{"ws": {ID: "ws", Seats: []string{"qa"}, Repositories: []string{"repo"}}})
	}
	rec := post("admin-test")
	if scenario != "restart" {
		if rec.Code < 400 || store.change != nil {
			t.Fatalf("approval %d %s", rec.Code, rec.Body)
		}
		if scenario == "owner_changed" || scenario == "state_changed" {
			if rec.Code != 409 || !strings.Contains(rec.Body.String(), "새로고침") {
				t.Fatalf("missing recovery: %d %s", rec.Code, rec.Body)
			}
		} else {
			reason := map[string]string{"wrong_zone": "구역", "wrong_workspace": "워크스페이스", "wrong_type": "execute", "removed_seat": "쓰기 권한", "read_only": "쓰기 권한"}[scenario]
			if rec.Code != 400 || !strings.Contains(rec.Body.String(), reason) || !strings.Contains(rec.Body.String(), "하세요") {
				t.Fatalf("missing repair guidance %s", rec.Body)
			}
		}
		fresh, err := svc.LoadCase(ctx, c.ID)
		if err != nil || fresh.Repair != nil || fresh.Decisions[d.DecisionID].Resolved || fresh.AssignedSeat != wantSeat || fresh.State != wantState {
			t.Fatalf("stale approval persisted: %+v %v", fresh, err)
		}
		ids, err := store.ListCases(ctx)
		s.caseExecMu.Lock()
		defer s.caseExecMu.Unlock()
		if err != nil || len(ids) != 1 || ids[0] != c.ID || len(s.caseQueued) != 0 || s.caseRunning[c.ID] != caseIdle {
			t.Fatal("unexpected case or dispatch", ids, err)
		}
		t.Logf("HTTP %d cases=1 queued=0 started=0 %s", rec.Code, rec.Body)
		return
	}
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
	queued := len(s.seatQueues["ui"]) == 1 && len(s.seatQueues["qa"]) == 0 && s.caseRunning[c.ID] == caseIdle
	s.caseExecMu.Unlock()
	if !queued {
		t.Fatal("queued request started or duplicated")
	}
	s.Close()
	reopened, err := jsonl.New(root)
	if err != nil {
		t.Fatal(err)
	}
	svc = newService(reopened)
	next, err := NewServer(svc, reopened, Config{SessionToken: "admin-test"})
	if err != nil {
		t.Fatal(err)
	}
	s = next
	if rec := post("admin-test"); rec.Code != 409 {
		t.Fatalf("replayed approval: %d %s", rec.Code, rec.Body)
	}
	fresh, events, err := svc.LoadCaseWithEvents(ctx, c.ID)
	if err != nil || fresh.Repair == nil || *fresh.Repair != *d.Repair || fresh.AssignedSeat != "ui" || !fresh.Decisions[d.DecisionID].Resolved {
		t.Fatalf("lost assignment %+v %v", fresh, err)
	}
	resolved, started := 0, 0
	for _, ev := range events {
		if ev.Type == ledger.DecisionResolved {
			resolved++
		}
		if ev.Type == ledger.HillMoved && bytes.Contains(ev.Data, []byte(caseflow.CellRunning)) {
			started++
		}
	}
	cases, err := reopened.ListCases(ctx)
	s.caseExecMu.Lock()
	defer s.caseExecMu.Unlock()
	t.Logf("restart cases=%v resolved=%d queued=%d started=%d replay=409", cases, resolved, len(s.caseQueued), started)
	if err != nil || len(cases) != 1 || cases[0] != c.ID || resolved != 1 || started != 0 || len(s.caseQueued) != 0 || s.caseRunning[c.ID] != caseIdle {
		t.Fatal("restart duplicated work", err)
	}
}
