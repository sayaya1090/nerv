package web

import (
	"bytes"
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"testing"

	"github.com/sayaya1090/nerv/internal/adapter/declass"
	"github.com/sayaya1090/nerv/internal/adapter/store/jsonl"
	"github.com/sayaya1090/nerv/internal/app"
	"github.com/sayaya1090/nerv/internal/core/archetype"
	"github.com/sayaya1090/nerv/internal/core/caseflow"
	"github.com/sayaya1090/nerv/internal/core/delivery"
	"github.com/sayaya1090/nerv/internal/core/ledger"
	"github.com/sayaya1090/nerv/internal/core/workspace"
	"github.com/sayaya1090/nerv/internal/core/zone"
	"github.com/sayaya1090/nerv/internal/port"
)

func setupAssignee1592Server(t *testing.T) (*Server, *app.Service, *jsonl.Store, string) {
	t.Helper()
	tmp := t.TempDir()
	ledgerDir := filepath.Join(tmp, "ledger")
	st, err := jsonl.New(ledgerDir)
	if err != nil {
		t.Fatal(err)
	}
	svc := app.NewService(st, declass.New()).
		WithDeploymentTier("hybrid-zones").
		WithExecutionEngine(nil, nil, map[string]port.DelegateAdapter{"codex": stubRoutineWebDelegate{}})
	svc.WithWorkspaces(map[string]workspace.Workspace{
		"ws-a": {ID: "ws-a", Name: "Alpha", Seats: []string{"seat-core", "seat-ui"}},
		"ws-b": {ID: "ws-b", Name: "Beta", Seats: []string{"seat-other"}},
	})
	ctx := context.Background()
	secEP := zone.EndpointProfile{Name: "sec-ep", Zone: zone.Secure, BaseURL: "https://internal.example.com", ApprovedForSecure: true, Harnesses: []string{"codex"}, Capabilities: []string{"repo_read", "cell_write"}}
	openEP := zone.EndpointProfile{Name: "open-ep", Zone: zone.Open, BaseURL: "https://open.example.com", Harnesses: []string{"codex"}, Capabilities: []string{"web_egress"}}
	for _, s := range []archetype.Seat{
		{SeatID: "seat-core", Zone: zone.Secure, ArchetypeID: archetype.CodeReadWrite, Delegate: "codex", EndpointProfile: "sec-ep", AllowedNamespaces: []string{"*"}},
		{SeatID: "seat-ui", Zone: zone.Secure, ArchetypeID: archetype.CodeReadWrite, Delegate: "codex", EndpointProfile: "sec-ep", AllowedNamespaces: []string{"*"}},
		{SeatID: "seat-other", Zone: zone.Secure, ArchetypeID: archetype.CodeReadWrite, Delegate: "codex", EndpointProfile: "sec-ep", AllowedNamespaces: []string{"*"}},
	} {
		if err := svc.ProvisionSeat(ctx, s, secEP); err != nil {
			t.Fatal(err)
		}
	}
	if err := svc.ProvisionSeat(ctx, archetype.Seat{SeatID: "seat-open", Zone: zone.Open, ArchetypeID: archetype.ExternalResearch, Delegate: "codex", EndpointProfile: "open-ep", AllowedNamespaces: []string{"research/"}}, openEP); err != nil {
		t.Fatal(err)
	}
	srv, err := NewServer(svc, st, Config{
		SessionToken: "tok-admin",
		OpenToken:    "tok-open",
		UserFile:     filepath.Join(tmp, "users.json"),
	})
	if err != nil {
		t.Fatal(err)
	}
	return srv, svc, st, ledgerDir
}

func postAssigneeJSON(t *testing.T, srv *Server, caseID string, body map[string]any, headers map[string]string, cookie *http.Cookie) *httptest.ResponseRecorder {
	t.Helper()
	raw, _ := json.Marshal(body)
	req := httptest.NewRequest(http.MethodPost, "http://127.0.0.1/api/cases/"+caseID+"/assignee?zone=secure", bytes.NewReader(raw))
	req.Header.Set("Content-Type", "application/json")
	for k, v := range headers {
		req.Header.Set(k, v)
	}
	if cookie != nil {
		req.AddCookie(cookie)
	}
	rec := httptest.NewRecorder()
	srv.ServeHTTP(rec, req)
	return rec
}

func TestCaseAssignee1592_IdleQueuedRunningCASAndPersistence(t *testing.T) {
	t.Parallel()
	srv, svc, st, ledgerDir := setupAssignee1592Server(t)
	ctx := context.Background()

	// 1. Idle (미시작) case reassignment: updates seat, clears old session, does NOT start/enqueue, preserves release options & persists on reload
	cIdle, err := svc.OpenCaseWithOptions(ctx, app.OpenCaseOptions{
		ID:                "CASE-1592-IDLE",
		WorkspaceID:       "ws-a",
		Goal:              "Idle reassignment test",
		Zone:              zone.Secure,
		AssignedSeat:      "seat-core",
		AssignedSession:   "sess-core-old",
		AutoMergeOnVerify: true,
		MaxMinutes:        30,
		MaxCostUSD:        2,
	})
	if err != nil {
		t.Fatal(err)
	}
	rec := postAssigneeJSON(t, srv, cIdle.ID, map[string]any{
		"seat_id":                "seat-ui",
		"expected_assigned_seat": "seat-core",
	}, map[string]string{"Authorization": "Bearer tok-admin"}, nil)
	if rec.Code != http.StatusOK {
		t.Fatalf("idle reassign expected 200, got %d body=%s", rec.Code, rec.Body.String())
	}
	var resp map[string]any
	_ = json.Unmarshal(rec.Body.Bytes(), &resp)
	if resp["assigned_seat"] != "seat-ui" || resp["assigned_session"] != "" || resp["queued"] != false || resp["active_run_preserved"] != false {
		t.Fatalf("unexpected idle reassign response: %+v", resp)
	}
	srv.caseExecMu.Lock()
	if srv.caseRunning[cIdle.ID] != caseIdle || srv.caseQueued[cIdle.ID] != "" {
		srv.caseExecMu.Unlock()
		t.Fatalf("idle reassignment must not start or enqueue case")
	}
	srv.caseExecMu.Unlock()

	// Reload from fresh Service on same ledger -> must persist AssignedSeat, clear old AssignedSession, keep release options
	st2, err := jsonl.New(ledgerDir)
	if err != nil {
		t.Fatal(err)
	}
	svc2 := app.NewService(st2, declass.New())
	reloaded, err := svc2.LoadCase(ctx, cIdle.ID)
	if err != nil {
		t.Fatal(err)
	}
	if reloaded.AssignedSeat != "seat-ui" || reloaded.AssignedSession != "" || reloaded.State != "investigating" {
		t.Fatalf("reloaded idle case mismatch: %+v", reloaded)
	}

	// 2. CAS conflict: stale expected_assigned_seat="seat-core" -> 409 assignee_conflict
	recCAS := postAssigneeJSON(t, srv, cIdle.ID, map[string]any{
		"seat_id":                "seat-core",
		"expected_assigned_seat": "seat-core",
	}, map[string]string{"Authorization": "Bearer tok-admin"}, nil)
	if recCAS.Code != http.StatusConflict {
		t.Fatalf("stale CAS expected 409, got %d body=%s", recCAS.Code, recCAS.Body.String())
	}

	// 3. Queued (대기 중) case reassignment: atomically moves queue from seat-core -> seat-ui preserving options, no duplicate, failed CAS preserves old queue
	cQueued, err := svc.OpenCaseWithOptions(ctx, app.OpenCaseOptions{
		ID:              "CASE-1592-QUEUED",
		WorkspaceID:     "ws-a",
		Goal:            "Queued reassignment test",
		Zone:            zone.Secure,
		AssignedSeat:    "seat-core",
		AssignedSession: "sess-core-q",
		MaxMinutes:      30,
		MaxCostUSD:      2,
	})
	if err != nil {
		t.Fatal(err)
	}
	// Mark both seat-core and seat-ui busy so queue replacement stays queued without running goroutine
	srv.caseExecMu.Lock()
	srv.seatRunning["seat-core"] = "CASE-OTHER-CORE"
	srv.seatRunning["seat-ui"] = "CASE-OTHER-UI"
	srv.seatQueues["seat-core"] = []*queuedCaseSolve{{
		c:         cQueued,
		seatKey:   "seat-core",
		requestID: "req-orig-1",
		req: app.AutonomousSolveRequest{
			CaseID:       cQueued.ID,
			SeatID:       "seat-core",
			SessionID:    "sess-core-q",
			TargetBranch: "release/v0.10.114",
			Prompt:       "keep this prompt",
			Dispatch:     app.CaseDispatch{Request: "req-orig-1", Seat: "seat-core", Phase: "queued", Position: 1, Source: "manual"},
		},
	}}
	srv.caseQueued[cQueued.ID] = "seat-core"
	srv.caseExecMu.Unlock()

	// Failed CAS must NOT drop existing queue entry!
	recFailQ := postAssigneeJSON(t, srv, cQueued.ID, map[string]any{
		"seat_id":                "seat-ui",
		"expected_assigned_seat": "wrong-seat",
	}, map[string]string{"Authorization": "Bearer tok-admin"}, nil)
	if recFailQ.Code != http.StatusConflict {
		t.Fatalf("queued CAS failure expected 409, got %d", recFailQ.Code)
	}
	srv.caseExecMu.Lock()
	if srv.caseQueued[cQueued.ID] != "seat-core" || len(srv.seatQueues["seat-core"]) != 1 {
		srv.caseExecMu.Unlock()
		t.Fatalf("failed reassignment lost existing queue entry!")
	}
	srv.caseExecMu.Unlock()

	// Valid reassignment moves queue from seat-core -> seat-ui immediately
	recQ := postAssigneeJSON(t, srv, cQueued.ID, map[string]any{
		"seat_id":                "seat-ui",
		"expected_assigned_seat": "seat-core",
	}, map[string]string{"Authorization": "Bearer tok-admin"}, nil)
	if recQ.Code != http.StatusOK {
		t.Fatalf("queued reassign expected 200, got %d body=%s", recQ.Code, recQ.Body.String())
	}
	var respQ map[string]any
	_ = json.Unmarshal(recQ.Body.Bytes(), &respQ)
	if respQ["assigned_seat"] != "seat-ui" || respQ["queued"] != true || respQ["queue_replaced"] != true || respQ["queue_position"] != float64(1) {
		t.Fatalf("unexpected queued reassign response: %+v", respQ)
	}
	srv.caseExecMu.Lock()
	if srv.caseQueued[cQueued.ID] != "seat-ui" || len(srv.seatQueues["seat-core"]) != 0 || len(srv.seatQueues["seat-ui"]) != 1 {
		srv.caseExecMu.Unlock()
		t.Fatalf("queue not atomically replaced: core=%d ui=%d mapped=%q", len(srv.seatQueues["seat-core"]), len(srv.seatQueues["seat-ui"]), srv.caseQueued[cQueued.ID])
	}
	movedItem := srv.seatQueues["seat-ui"][0]
	if movedItem.req.TargetBranch != "release/v0.10.114" || movedItem.req.Prompt != "keep this prompt" || movedItem.req.SessionID != "" {
		srv.caseExecMu.Unlock()
		t.Fatalf("queued item options/session mismatch after move: %+v", movedItem.req)
	}
	srv.caseExecMu.Unlock()

	// Verify GET /api/cases/{id} immediately reflects assigned_seat="seat-ui" AND queue_position=1
	reqGet := httptest.NewRequest(http.MethodGet, "http://127.0.0.1/api/cases/"+cQueued.ID+"?zone=secure", nil)
	reqGet.Header.Set("Authorization", "Bearer tok-admin")
	recGet := httptest.NewRecorder()
	srv.ServeHTTP(recGet, reqGet)
	if recGet.Code != http.StatusOK {
		t.Fatalf("GET case detail failed: %d %s", recGet.Code, recGet.Body.String())
	}
	var detailBody struct {
		Cases []struct {
			CaseID        string `json:"case_id"`
			AssignedSeat  string `json:"assigned_seat"`
			QueuePosition int    `json:"queue_position"`
		} `json:"cases"`
	}
	_ = json.Unmarshal(recGet.Body.Bytes(), &detailBody)
	if len(detailBody.Cases) != 1 || detailBody.Cases[0].AssignedSeat != "seat-ui" || detailBody.Cases[0].QueuePosition != 1 {
		t.Fatalf("GET /api/cases/{id} did not reflect new seat+queue immediately: %+v", detailBody.Cases)
	}

	// Idempotent same-seat re-request preserves queue position
	recIdem := postAssigneeJSON(t, srv, cQueued.ID, map[string]any{
		"seat_id": "seat-ui",
	}, map[string]string{"Authorization": "Bearer tok-admin"}, nil)
	if recIdem.Code != http.StatusOK {
		t.Fatalf("idempotent reassign expected 200, got %d", recIdem.Code)
	}
	var respIdem map[string]any
	_ = json.Unmarshal(recIdem.Body.Bytes(), &respIdem)
	if respIdem["queue_replaced"] != false || respIdem["queue_position"] != float64(1) {
		t.Fatalf("idempotent reassign should preserve queue without replacement: %+v", respIdem)
	}

	// 4. Running (실행 중) case reassignment: preserves active run without interrupting
	cRun, err := svc.OpenCaseWithOptions(ctx, app.OpenCaseOptions{
		ID:           "CASE-1592-RUN",
		WorkspaceID:  "ws-a",
		Goal:         "Running reassignment test",
		Zone:         zone.Secure,
		AssignedSeat: "seat-core",
		MaxMinutes:   30,
		MaxCostUSD:   2,
	})
	if err != nil {
		t.Fatal(err)
	}
	srv.caseExecMu.Lock()
	srv.caseRunning[cRun.ID] = caseAutonomousSolve
	srv.caseExecMu.Unlock()
	recRun := postAssigneeJSON(t, srv, cRun.ID, map[string]any{
		"seat_id": "seat-ui",
	}, map[string]string{"Authorization": "Bearer tok-admin"}, nil)
	if recRun.Code != http.StatusOK {
		t.Fatalf("running reassign expected 200, got %d body=%s", recRun.Code, recRun.Body.String())
	}
	var respRun map[string]any
	_ = json.Unmarshal(recRun.Body.Bytes(), &respRun)
	if respRun["assigned_seat"] != "seat-ui" || respRun["active_run_preserved"] != true {
		t.Fatalf("expected active_run_preserved=true, got %+v", respRun)
	}

	// 5. Finalized case -> 409 case_finalized
	cClosed, err := svc.OpenCaseWithOptions(ctx, app.OpenCaseOptions{
		ID:           "CASE-1592-CLOSED",
		WorkspaceID:  "ws-a",
		Goal:         "Closed case test",
		Zone:         zone.Secure,
		AssignedSeat: "seat-core",
		MaxMinutes:   30,
		MaxCostUSD:   2,
	})
	if err != nil {
		t.Fatal(err)
	}
	_, _ = st.AppendCase(ctx, cClosed.ID, ledger.Event{
		Type:   ledger.HillMoved,
		CaseID: cClosed.ID,
		Zone:   zone.Secure,
		Actor:  ledger.Actor{Kind: "manager", ID: "test"},
		Data:   []byte(`{"from":"investigating","to":"closed","reason":"done"}`),
	})
	recClosed := postAssigneeJSON(t, srv, cClosed.ID, map[string]any{"seat_id": "seat-ui"}, map[string]string{"Authorization": "Bearer tok-admin"}, nil)
	if recClosed.Code != http.StatusConflict {
		t.Fatalf("closed case reassign expected 409, got %d body=%s", recClosed.Code, recClosed.Body.String())
	}

	// 6. Workspace seat boundary: ws-a operator cannot assign seat-other (belongs to ws-b) -> 404
	opA := createWorkspaceTestSession(t, srv, "op-a", "ws-a", "operator")
	recWS := postAssigneeJSON(t, srv, cIdle.ID, map[string]any{"seat_id": "seat-other"}, map[string]string{"X-Nerv-Workspace": "ws-a", "Origin": "http://127.0.0.1"}, opA)
	if recWS.Code != http.StatusNotFound {
		t.Fatalf("cross-workspace seat reassign expected 404, got %d body=%s", recWS.Code, recWS.Body.String())
	}

	// 7. Open-zone case cannot be assigned to secure seat -> 403
	cOpen, err := svc.OpenCaseWithOptions(ctx, app.OpenCaseOptions{
		ID:           "CASE-1592-OPEN",
		Goal:         "Open case test",
		Zone:         zone.Open,
		AssignedSeat: "seat-open",
		MaxMinutes:   30,
		MaxCostUSD:   2,
	})
	if err != nil {
		t.Fatal(err)
	}
	rawOpen, _ := json.Marshal(map[string]any{"seat_id": "seat-ui"})
	reqOpen := httptest.NewRequest(http.MethodPost, "http://127.0.0.1/api/cases/"+cOpen.ID+"/assignee?zone=open", bytes.NewReader(rawOpen))
	reqOpen.Header.Set("Content-Type", "application/json")
	reqOpen.Header.Set("Authorization", "Bearer tok-open")
	recOpen := httptest.NewRecorder()
	srv.ServeHTTP(recOpen, reqOpen)
	if recOpen.Code != http.StatusForbidden && recOpen.Code != http.StatusNotFound {
		t.Fatalf("open case -> secure seat expected 403/404, got %d body=%s", recOpen.Code, recOpen.Body.String())
	}

	// 8. Specialized case (pending release remerge) cannot change assignee -> 409 assignee_conflict
	cRemerge, err := svc.OpenCaseWithOptions(ctx, app.OpenCaseOptions{
		ID:           "CASE-1592-REMERGE",
		WorkspaceID:  "ws-a",
		Goal:         "Pending remerge case",
		Zone:         zone.Secure,
		AssignedSeat: "seat-core",
		MaxMinutes:   30,
		MaxCostUSD:   2,
	})
	if err != nil {
		t.Fatal(err)
	}
	svc.RegisterPendingReleaseRemerge(cRemerge.ID, "REL-1592", "squash", "operator")
	recRep := postAssigneeJSON(t, srv, cRemerge.ID, map[string]any{"seat_id": "seat-ui"}, map[string]string{"Authorization": "Bearer tok-admin"}, nil)
	if recRep.Code != http.StatusConflict {
		t.Fatalf("pending release remerge case reassign expected 409, got %d body=%s", recRep.Code, recRep.Body.String())
	}
}

func TestCaseAssignee1592_PreservesHistoryArtifactsReleaseApprovalCheckpointAndFourProjections(t *testing.T) {
	t.Parallel()
	srv, svc, st, ledgerDir := setupAssignee1592Server(t)
	ctx := context.Background()

	// Plan a release in ws-a so TargetReleaseID + AutoMergeOnVerify are bound.
	const targetReleaseID = "REL-1592-KEEP"
	if _, err := svc.PlanRelease(ctx, delivery.Release{
		ReleaseID:     targetReleaseID,
		Version:       "v0.10.114",
		WorkspaceID:   "ws-a",
		Zone:          zone.Secure,
		ReleaseBranch: "release/v0.10.114",
		Deployment:    delivery.DeploymentPlan{Environment: "staging", RollbackRef: "v0.10.113"},
		TestSchedule:  []delivery.TestMilestone{{MilestoneID: "ms-1", Title: "Smoke", Status: delivery.MilestonePending}},
	}); err != nil {
		t.Fatal(err)
	}
	c, err := svc.OpenCaseWithOptions(ctx, app.OpenCaseOptions{
		ID:                "CASE-1592-PRESERVE",
		WorkspaceID:       "ws-a",
		Goal:              "Preserve history, artifacts, release, approval, checkpoint",
		Zone:              zone.Secure,
		AssignedSeat:      "seat-core",
		AssignedSession:   "sess-core-orig",
		TargetReleaseID:   targetReleaseID,
		AutoMergeOnVerify: true,
		MaxMinutes:        30,
		MaxCostUSD:        2,
	})
	if err != nil {
		t.Fatal(err)
	}

	// Record prior run history, submitted artifact result, resolved approval decision, and cell checkpoint owned by seat-core.
	if err := svc.RecordCaseAgentOutput(zone.Secure, app.CaseAgentOutputEntry{
		CaseID: c.ID, RunID: "run-prev-core", Zone: zone.Secure, TaskID: "case_solve",
		SeatID: "seat-core", SessionID: "sess-core-orig", Mode: "execute",
		Status: app.OutputStatusCompleted, RequestSummary: "initial core run", Excerpt: "core work output",
	}); err != nil {
		t.Fatal(err)
	}
	decData, err := json.Marshal(caseflow.DecisionItem{
		DecisionID:       "dec_1592",
		CaseID:           c.ID,
		Kind:             caseflow.KindPactRatify,
		RiskTier:         caseflow.RiskLow,
		Headline:         "Approve scope",
		BlockingImpact:   "waiting for approval",
		TriedAndEvidence: []string{"initial analysis complete"},
		Options: []caseflow.DecisionOption{
			{OptionID: "approve_pact", Label: "Approve", ExpectedOutcome: "Proceed", Risk: "low"},
			{OptionID: "reject_pact", Label: "Reject", ExpectedOutcome: "Stop", Risk: "low"},
		},
		ApproveOptions: []string{"approve_pact"},
		SystemActions:  []string{"defer", "abort_case"},
		Recommendation: "approve_pact",
	})
	if err != nil {
		t.Fatal(err)
	}
	for _, ev := range []ledger.Event{
		{
			Type: ledger.AssignmentResultSubmitted, CaseID: c.ID, Zone: zone.Secure,
			Actor: ledger.Actor{Kind: "seat", ID: "seat-core"},
			Data:  []byte(`{"result_id":"res-core-1","seat":"seat-core","session":"sess-core-orig","run_id":"run-prev-core","step":"case_solve","report":"core artifact report"}`),
		},
		{
			Type: ledger.DecisionRequested, CaseID: c.ID, Zone: zone.Secure,
			Actor: ledger.Actor{Kind: "coordinator", ID: "nerv"},
			Data:  decData,
		},
		{
			Type: ledger.CellCheckpoint, CaseID: c.ID, Zone: zone.Secure,
			Actor: ledger.Actor{Kind: "coordinator", ID: "nerv"},
			Data:  []byte(`{"step":"case_solve","seat":"seat-core","session":"sess-core-orig","repo":"nerv","branch":"nerv/case-1592","base":"d57cda6b","head":"ckpt123456"}`),
		},
	} {
		if _, err := st.AppendCase(ctx, c.ID, ev); err != nil {
			t.Fatal(err)
		}
	}
	if err := svc.ResolveDecision(ctx, c.ID, "dec_1592", "approve_pact"); err != nil {
		t.Fatal(err)
	}

	// Queue on seat-core (both seats busy so case remains queued and never starts executing).
	srv.caseExecMu.Lock()
	srv.seatRunning["seat-core"] = "CASE-BUSY-CORE"
	srv.seatRunning["seat-ui"] = "CASE-BUSY-UI"
	srv.seatQueues["seat-core"] = []*queuedCaseSolve{{
		c:         c,
		seatKey:   "seat-core",
		requestID: "req-preserve-1",
		req: app.AutonomousSolveRequest{
			CaseID:       c.ID,
			SeatID:       "seat-core",
			SessionID:    "sess-core-orig",
			TargetBranch: "release/v0.10.114",
			Dispatch:     app.CaseDispatch{Request: "req-preserve-1", Seat: "seat-core", Phase: "queued", Position: 1, Source: "manual"},
		},
	}}
	srv.caseQueued[c.ID] = "seat-core"
	srv.caseExecMu.Unlock()

	// Reception failures (404 nonexistent seat & 409 CAS mismatch) MUST NOT lose or duplicate existing queued request.
	for _, tc := range []struct {
		name string
		body map[string]any
		want int
	}{
		{"unknown_seat_404", map[string]any{"seat_id": "seat-nonexistent", "expected_assigned_seat": "seat-core"}, http.StatusNotFound},
		{"cas_conflict_409", map[string]any{"seat_id": "seat-ui", "expected_assigned_seat": "seat-stale"}, http.StatusConflict},
	} {
		recFail := postAssigneeJSON(t, srv, c.ID, tc.body, map[string]string{"Authorization": "Bearer tok-admin"}, nil)
		if recFail.Code != tc.want {
			t.Fatalf("%s: expected %d, got %d body=%s", tc.name, tc.want, recFail.Code, recFail.Body.String())
		}
		srv.caseExecMu.Lock()
		if srv.caseQueued[c.ID] != "seat-core" || len(srv.seatQueues["seat-core"]) != 1 || srv.seatQueues["seat-core"][0].requestID != "req-preserve-1" || len(srv.seatQueues["seat-ui"]) != 0 {
			srv.caseExecMu.Unlock()
			t.Fatalf("%s: existing queued request lost or duplicated", tc.name)
		}
		srv.caseExecMu.Unlock()
	}

	// Valid reassignment: seat-core -> seat-ui (queued -> queued on seat-ui, execution NOT started).
	recOK := postAssigneeJSON(t, srv, c.ID, map[string]any{
		"seat_id":                "seat-ui",
		"expected_assigned_seat": "seat-core",
	}, map[string]string{"Authorization": "Bearer tok-admin"}, nil)
	if recOK.Code != http.StatusOK {
		t.Fatalf("reassign expected 200, got %d body=%s", recOK.Code, recOK.Body.String())
	}

	// Verify ALL 4 HTTP projections before and after reload (and zero duplicate rows/queued requests).
	assertFourProjections := func(targetSrv *Server, phase string, expectQueued bool) {
		t.Helper()
		fetchJSON := func(path string) []byte {
			t.Helper()
			req := httptest.NewRequest(http.MethodGet, "http://127.0.0.1"+path, nil)
			req.Header.Set("Authorization", "Bearer tok-admin")
			req.Header.Set("Cache-Control", "no-cache")
			rec := httptest.NewRecorder()
			targetSrv.ServeHTTP(rec, req)
			if rec.Code != http.StatusOK {
				t.Fatalf("[%s] GET %s expected 200, got %d body=%s", phase, path, rec.Code, rec.Body.String())
			}
			return rec.Body.Bytes()
		}

		// (1) Detail: /api/cases/{id}
		var detailResp struct {
			Cases []struct {
				CaseID            string `json:"case_id"`
				AssignedSeat      string `json:"assigned_seat"`
				AssignedSession   string `json:"assigned_session"`
				QueuePosition     int    `json:"queue_position"`
				TargetReleaseID   string `json:"target_release_id"`
				AutoMergeOnVerify bool   `json:"auto_merge_on_verify"`
				RecentOutputs     []struct {
					SeatID string `json:"seat_id"`
				} `json:"recent_outputs"`
				SubmittedResults []struct {
					Seat string `json:"seat"`
				} `json:"submitted_results"`
			} `json:"cases"`
		}
		_ = json.Unmarshal(fetchJSON("/api/cases/"+c.ID+"?zone=secure"), &detailResp)
		if len(detailResp.Cases) != 1 {
			t.Fatalf("[%s] detail expected 1 case, got %d", phase, len(detailResp.Cases))
		}
		dc := detailResp.Cases[0]
		if dc.AssignedSeat != "seat-ui" || dc.AssignedSession != "" || dc.TargetReleaseID != targetReleaseID || !dc.AutoMergeOnVerify {
			t.Fatalf("[%s] detail projection mismatch: %+v", phase, dc)
		}
		if expectQueued && dc.QueuePosition != 1 {
			t.Fatalf("[%s] detail expected queue_position=1, got %+v", phase, dc)
		}
		if len(dc.RecentOutputs) == 0 || dc.RecentOutputs[0].SeatID != "seat-core" {
			t.Fatalf("[%s] prior run history owner not preserved: %+v", phase, dc.RecentOutputs)
		}
		if len(dc.SubmittedResults) == 0 || dc.SubmittedResults[0].Seat != "seat-core" {
			t.Fatalf("[%s] prior artifact/submitted_result owner not preserved: %+v", phase, dc.SubmittedResults)
		}

		// (2) List: /api/cases & (3) Dashboard: /api/cases?dashboard=1 (also checks zero duplicate rows)
		for _, ep := range []string{"/api/cases?zone=secure", "/api/cases?zone=secure&dashboard=1"} {
			var listResp struct {
				Cases []struct {
					CaseID        string `json:"case_id"`
					AssignedSeat  string `json:"assigned_seat"`
					Queued        bool   `json:"queued"`
					QueuePosition int    `json:"queue_position"`
				} `json:"cases"`
			}
			_ = json.Unmarshal(fetchJSON(ep), &listResp)
			matches := 0
			for _, row := range listResp.Cases {
				if row.CaseID == c.ID {
					matches++
					isDashboard := ep == "/api/cases?zone=secure&dashboard=1"
					if row.AssignedSeat != "seat-ui" {
						t.Fatalf("[%s] %s seat mismatch: %+v", phase, ep, row)
					}
					if expectQueued && (!row.Queued || (!isDashboard && row.QueuePosition != 1)) {
						t.Fatalf("[%s] %s queue mismatch: %+v", phase, ep, row)
					}
				}
			}
			if matches != 1 {
				t.Fatalf("[%s] %s expected exactly 1 row for %s (no duplicates), got %d", phase, ep, c.ID, matches)
			}
		}

		// (4) Seat workloads/queues: /api/agents?zone=secure (verifies zero duplicate queued items)
		var agentsResp struct {
			CompanionWorkloads []struct {
				SeatID       string `json:"seat_id"`
				UpcomingWork []struct {
					ID            string `json:"id"`
					Status        string `json:"status"`
					QueuePosition int    `json:"queue_position"`
				} `json:"upcoming_work"`
			} `json:"companion_workloads"`
		}
		_ = json.Unmarshal(fetchJSON("/api/agents?zone=secure"), &agentsResp)
		var coreCount, uiCount, uiPos1Count int
		for _, w := range agentsResp.CompanionWorkloads {
			for _, q := range w.UpcomingWork {
				if q.ID == c.ID {
					if w.SeatID == "seat-core" {
						coreCount++
					}
					if w.SeatID == "seat-ui" {
						uiCount++
						if q.QueuePosition == 1 {
							uiPos1Count++
						}
					}
				}
			}
		}
		if coreCount != 0 {
			t.Fatalf("[%s] /api/agents seat-core still has %d stale/duplicate upcoming items: %+v", phase, coreCount, agentsResp.CompanionWorkloads)
		}
		if expectQueued && (uiCount != 1 || uiPos1Count != 1) {
			t.Fatalf("[%s] /api/agents seat-ui expected exactly 1 queued item at pos 1, got uiCount=%d uiPos1Count=%d workloads=%+v", phase, uiCount, uiPos1Count, agentsResp.CompanionWorkloads)
		}
	}

	// Before reload: immediately after reassignment acceptance.
	assertFourProjections(srv, "before_reload", true)

	// After client reload (fresh cache-bypass GETs against live server; verify zero duplicate queued requests).
	assertFourProjections(srv, "after_client_reload", true)
	srv.caseExecMu.Lock()
	if len(srv.seatQueues["seat-core"]) != 0 || len(srv.seatQueues["seat-ui"]) != 1 || srv.caseQueued[c.ID] != "seat-ui" {
		srv.caseExecMu.Unlock()
		t.Fatalf("after_client_reload queue state mismatch: core=%d ui=%d mapped=%q", len(srv.seatQueues["seat-core"]), len(srv.seatQueues["seat-ui"]), srv.caseQueued[c.ID])
	}
	srv.caseExecMu.Unlock()

	// After full ledger & server reload: reopen JSONL store + fresh Service + fresh Server and verify all 4 HTTP projections.
	st2, err := jsonl.New(ledgerDir)
	if err != nil {
		t.Fatal(err)
	}
	svc2 := app.NewService(st2, declass.New()).
		WithDeploymentTier("hybrid-zones").
		WithExecutionEngine(nil, nil, map[string]port.DelegateAdapter{"codex": stubRoutineWebDelegate{}})
	svc2.WithWorkspaces(map[string]workspace.Workspace{
		"ws-a": {ID: "ws-a", Name: "Alpha", Seats: []string{"seat-core", "seat-ui"}},
		"ws-b": {ID: "ws-b", Name: "Beta", Seats: []string{"seat-other"}},
	})
	srv2, err := NewServer(svc2, st2, Config{
		SessionToken: "tok-admin",
		OpenToken:    "tok-open",
		UserFile:     filepath.Join(t.TempDir(), "users.json"),
	})
	if err != nil {
		t.Fatal(err)
	}
	defer srv2.Close()
	assertFourProjections(srv2, "after_ledger_reload", false)

	reloaded, evs, err := svc2.LoadCaseWithEvents(ctx, c.ID)
	if err != nil {
		t.Fatal(err)
	}
	if reloaded.AssignedSeat != "seat-ui" || reloaded.AssignedSession != "" || reloaded.TargetReleaseID != targetReleaseID || !reloaded.AutoMergeOnVerify {
		t.Fatalf("reloaded case metadata mismatch: %+v", reloaded)
	}
	dec, ok := reloaded.Decisions["dec_1592"]
	if !ok || !dec.Resolved {
		t.Fatalf("resolved approval decision not preserved: %+v", reloaded.Decisions)
	}
	hasCheckpoint := false
	for _, ev := range evs {
		if ev.Type == ledger.CellCheckpoint && bytes.Contains(ev.Data, []byte(`"head":"ckpt123456"`)) && bytes.Contains(ev.Data, []byte(`"seat":"seat-core"`)) {
			hasCheckpoint = true
			break
		}
	}
	if !hasCheckpoint {
		t.Fatalf("prior CellCheckpoint event not preserved after reassignment")
	}
}
