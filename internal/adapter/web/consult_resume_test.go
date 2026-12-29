package web_test

import (
	"context"
	"encoding/json"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/sayaya1090/nerv/internal/adapter/declass"
	"github.com/sayaya1090/nerv/internal/adapter/store/jsonl"
	"github.com/sayaya1090/nerv/internal/adapter/web"
	"github.com/sayaya1090/nerv/internal/app"
	"github.com/sayaya1090/nerv/internal/core/archetype"
	"github.com/sayaya1090/nerv/internal/core/caseflow"
	"github.com/sayaya1090/nerv/internal/core/delivery"
	"github.com/sayaya1090/nerv/internal/core/ledger"
	"github.com/sayaya1090/nerv/internal/core/zone"
	"github.com/sayaya1090/nerv/internal/port"
)

type incompleteReview struct{}

func (incompleteReview) Judge(context.Context, string, any) (port.Judgment, error) {
	return port.Judgment{Verdict: "incomplete", Reason: "missing test"}, nil
}
func TestConsultResumeRestartCIAndManual(t *testing.T) {
	ctx := context.Background()
	root := t.TempDir()
	del := newGatedQueueDelegate("codex")
	ep := zone.EndpointProfile{Name: "local", Zone: zone.Secure, ApprovedForSecure: true, Harnesses: []string{"codex"}, BaseURL: "https://gw.local/v1", FallbackModel: "m1"}
	open := func(provision bool) (*app.Service, *web.Server, port.LedgerStore) {
		st, err := jsonl.New(root)
		if err != nil {
			t.Fatal(err)
		}
		svc := app.NewService(st, declass.New()).WithExecutionEngine(noopCellProvider{root: t.TempDir()}, nil, map[string]port.DelegateAdapter{"codex": del}).WithEndpointAuthAvailability(func(zone.EndpointProfile) bool { return true })
		svc.WithEndpoints([]zone.EndpointProfile{ep})
		svc.WithJudges(map[zone.Zone]port.JudgmentProvider{zone.Secure: incompleteReview{}})
		if provision {
			if err := svc.ProvisionSeat(ctx, archetype.Seat{SeatID: "qa", ArchetypeID: archetype.CodeReadOnly, Zone: zone.Secure, EndpointProfile: "local", Delegate: "codex", Model: "m1", AllowedNamespaces: []string{"services/**"}}, ep); err != nil {
				t.Fatal(err)
			}
		}
		srv, err := web.NewServer(svc, st, web.Config{SessionToken: "mgr-tok", OpenToken: "open-tok"})
		if err != nil {
			t.Fatal(err)
		}
		return svc, srv, st
	}
	svc, srv, st := open(true)
	defer func() { srv.Close() }()
	sha := strings.Repeat("a", 40)
	r := delivery.Release{ReleaseID: "REL", Zone: zone.Secure, State: delivery.ReleaseTesting, Deployment: delivery.DeploymentPlan{CandidateSHA: sha}, TestSchedule: []delivery.TestMilestone{{MilestoneID: "build", Workflow: "ci.yml", Status: delivery.MilestoneRunning}}}
	save := func() {
		data, _ := json.Marshal(r)
		if _, err := st.AppendGlobal(ctx, zone.Secure, ledger.Event{Type: ledger.ReleasePlanned, Zone: zone.Secure, Actor: ledger.Actor{Kind: "manager", ID: "test"}, Data: data}); err != nil {
			t.Fatal(err)
		}
	}
	save()
	id := "CASE-Q1"
	_, err := svc.OpenCaseWithOptions(ctx, app.OpenCaseOptions{ID: id, Goal: "review", ExternalRef: "release-failure:REL:build:" + sha[:12], AssignedSeat: "qa", Zone: zone.Secure, MaxMinutes: 30, MaxCostUSD: 2})
	if err != nil {
		t.Fatal(err)
	}
	manual := func() int {
		req := httptest.NewRequest("POST", "http://127.0.0.1:8570/api/cases/"+id+"/solve", strings.NewReader(`{"seat_id":"qa"}`))
		req.Header.Set("Authorization", "Bearer mgr-tok")
		req.Header.Set("Content-Type", "application/json")
		rec := httptest.NewRecorder()
		srv.ServeHTTP(rec, req)
		return rec.Code
	}
	wait := func(state string) {
		for i := 0; i < 300; i++ {
			c, e, err := svc.LoadCaseWithEvents(ctx, id)
			if err != nil {
				t.Fatal(err)
			}
			p := svc.CaseProgress(ctx, c, e)
			if p.State == state {
				return
			}
			if i == 299 {
				t.Fatalf("want %s got %+v state %s", state, p, c.State)
			}
			time.Sleep(10 * time.Millisecond)
		}
	}
	if code := manual(); code >= 300 {
		t.Fatal(code)
	}
	wait("waiting")
	srv.Close()
	svc, srv, st = open(false)
	srv.ResumeConsultations(ctx)
	r.TestSchedule[0].Status = delivery.MilestonePassed
	r.TestSchedule[0].VerifiedSHA = sha
	r.Deployment.CandidateSHA = strings.Repeat("b", 40)
	save()
	wait("blocked")
	srv.ResumeConsultations(ctx)
	r.Deployment.CandidateSHA = sha
	r.TestSchedule[0].VerificationHold = &delivery.VerificationHold{Reason: "operator"}
	save()
	wait("blocked")
	srv.ResumeConsultations(ctx)
	r.TestSchedule[0].VerificationHold = nil
	save()
	wait("ready")
	peer := func(status string) {
		raw, _ := json.Marshal(app.PeerWork{ID: "ui", Status: status, To: "ui", Failed: status == "delivered"})
		if _, err := st.AppendCase(ctx, id, ledger.Event{CaseID: id, Zone: zone.Secure, Actor: ledger.Actor{Kind: "coordinator", ID: "test"}, Type: ledger.PeerWorkUpdated, Data: raw}); err != nil {
			t.Fatal(err)
		}
	}
	peer("running")
	wait("waiting")
	srv.ResumeConsultations(ctx)
	peer("delivered")
	wait("ready")
	gate := make(chan struct{})
	del.mu.Lock()
	if len(del.orderBySeat["qa"]) != 1 {
		t.Fatal("premature resume")
	}
	del.gates[id] = gate
	del.mu.Unlock()
	select {
	case <-del.started:
	case <-time.After(3 * time.Second):
		t.Fatal("initial investigation missing")
	}
	var wg sync.WaitGroup
	for i := 0; i < 6; i++ {
		wg.Add(1)
		go func() { defer wg.Done(); srv.ResumeConsultations(ctx) }()
	}
	wg.Wait()
	select {
	case <-del.started:
	case <-time.After(3 * time.Second):
		t.Fatal("resume not started")
	}
	if code := manual(); code != 409 {
		t.Fatalf("manual overlap: %d", code)
	}
	close(gate)
	wait("decision")
	srv.Close()
	svc, srv, st = open(false)
	srv.ResumeConsultations(ctx)
	c, events, err := svc.LoadCaseWithEvents(ctx, id)
	if err != nil || len(c.Decisions) != 1 || len(c.PullRequests) != 0 {
		t.Fatalf("%+v %v", c, err)
	}
	ids, _ := st.ListCases(ctx)
	if len(ids) != 1 {
		t.Fatal(ids)
	}
	history := app.DispatchHistory(events)
	if len(history) != 6 {
		t.Fatalf("history %+v", history)
	}
	for i, d := range history {
		source, actor := "manual", "manager"
		if i >= 3 {
			source, actor = "consult_resume", "coordinator"
		}
		if d.Source != source || d.Actor != actor || d.Request != history[i/3*3].Request || d.Phase != []string{"accepted", "dispatch", "started"}[i%3] || i > 0 && d.At.Before(history[i-1].At) {
			t.Fatal(d)
		}
		t.Logf("%s %s %s %s %s %s", d.At.Format(time.RFC3339Nano), d.Actor, d.Source, d.Request, d.Phase, d.Run)
	}
	runs := map[string]string{}
	for _, e := range events {
		if e.Type != ledger.CaseDispatch {
			continue
		}
		var d app.CaseDispatch
		if json.Unmarshal(e.Data, &d) != nil || d.Request == "" || e.TS.IsZero() {
			t.Fatal(e)
		}
		if d.Phase == "started" {
			runs[d.Source] = d.Run
		}
	}
	del.mu.Lock()
	defer del.mu.Unlock()
	if len(del.orderBySeat["qa"]) != 2 || runs["manual"] == "" || runs["consult_resume"] == "" || runs["manual"] == runs["consult_resume"] {
		t.Fatalf("runs %v %v", runs, del.orderBySeat)
	}
}

func TestConsultResumeLegacyPreview17(t *testing.T) {
	ctx := context.Background()
	st, err := jsonl.New(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	svc := app.NewService(st, nil)
	r := delivery.Release{ReleaseID: "REL-104", Zone: zone.Secure, State: delivery.ReleaseReleased, TestSchedule: []delivery.TestMilestone{
		{MilestoneID: "soak", Status: delivery.MilestonePassed, VerificationCaseID: "CASE-424"},
		{MilestoneID: "retro", Status: delivery.MilestonePassed, VerificationCaseID: "CASE-425"}}}
	raw, _ := json.Marshal(r)
	actor := ledger.Actor{Kind: "coordinator", ID: "nerv"}
	if _, err := st.AppendGlobal(ctx, zone.Secure, ledger.Event{Type: ledger.ReleasePlanned, Zone: zone.Secure, Actor: actor, Data: raw}); err != nil {
		t.Fatal(err)
	}
	appendFact := func(id string, tp ledger.Type, v any) {
		data, err := json.Marshal(v)
		if err != nil {
			t.Fatal(err)
		}
		if _, err = st.AppendCase(ctx, id, ledger.Event{Type: tp, CaseID: id, Zone: zone.Secure, Actor: actor, Data: data}); err != nil {
			t.Fatal(err)
		}
	}
	create := func(id, parent, mid string, state caseflow.HillState) {
		v := map[string]any{"goal": "investigate", "zone": "secure", "assigned_seat": "qa", "max_minutes": 30, "max_cost_usd": 2, "parent_case": parent}
		if mid != "" {
			v["verification_target"] = caseflow.VerificationTarget{ReleaseID: r.ReleaseID, MilestoneID: mid}
		}
		appendFact(id, ledger.CaseOpened, v)
		appendFact(id, ledger.HillMoved, map[string]any{"from": "triage", "to": state})
	}
	for _, id := range []string{"426", "427", "NERV-1144", "NERV-1145", "NERV-1148", "NERV-1149", "NERV-1150", "NERV-1151", "STALE-BD4C99DA"} {
		create("CASE-"+id, "", "", caseflow.Coordinating)
	}
	for id, mid := range map[string]string{"415": "soak", "416": "retro", "421": "retro"} {
		create("CASE-"+id, "", mid, caseflow.Investigating)
	}
	for key, parent := range map[string]string{"81e90605-r2": "427", "147cb5bd-r2": "NERV-1144", "3171edbc-r2": "NERV-1149", "eadcb86e": "NERV-1150", "7bd6e1b7": "STALE-BD4C99DA"} {
		child := "CASE-peer-" + key
		create(child, "CASE-"+parent, "", caseflow.AtRisk)
		appendFact("CASE-"+parent, ledger.PeerWorkUpdated, app.PeerWork{ID: key, ChildCase: child, Status: "delivered", Failed: true})
	}
	ids, err := st.ListCases(ctx)
	if err != nil || len(ids) != 17 {
		t.Fatal(ids, err)
	}
	counts := map[string]int{}
	for _, id := range ids {
		c, e, err := svc.LoadCaseWithEvents(ctx, id)
		if err != nil {
			t.Fatal(err)
		}
		p := svc.CaseProgress(ctx, c, e)
		if p.History != (p.State != "review") || p.History && p.Target == "" || c.State == caseflow.Verified || len(c.PullRequests) != 0 {
			t.Fatal(c, p)
		}
		if p.State == "superseded" {
			want := "CASE-424"
			if id == "CASE-416" || id == "CASE-421" {
				want = "CASE-425"
			}
			t.Logf("%s -> %s %s", id, p.Target, p.Next)
			if p.Target != want || !strings.Contains(p.Next, "passed") {
				t.Fatal(id, p)
			}
		}
		if p.State == "failed_handoff" {
			parent, pe, err := svc.LoadCaseWithEvents(ctx, p.Target)
			if err != nil || svc.CaseProgress(ctx, parent, pe).Target != id {
				t.Fatal(id, p, err)
			}
		}
		counts[p.State]++
	}
	if counts["review"] != 9 || counts["superseded"] != 3 || counts["failed_handoff"] != 5 {
		t.Fatal(counts)
	}
	if err := svc.VisitConsultResumes(ctx, func(c *caseflow.Case, _ int64) { t.Errorf("unexpected automatic run for %s", c.ID) }); err != nil {
		t.Fatal(err)
	}
	t.Log(counts)
	// Only the operator-selected parent is resumed. Preserve all eight history rows.
	del := newGatedQueueDelegate("codex")
	ep := zone.EndpointProfile{Name: "local", Zone: zone.Secure, ApprovedForSecure: true, Harnesses: []string{"codex"}, BaseURL: "https://gw.local/v1", FallbackModel: "m1"}
	connect := func() *web.Server {
		svc = app.NewService(st, declass.New()).WithExecutionEngine(noopCellProvider{root: t.TempDir()}, nil, map[string]port.DelegateAdapter{"codex": del}).WithEndpointAuthAvailability(func(zone.EndpointProfile) bool { return true })
		svc.WithEndpoints([]zone.EndpointProfile{ep}).WithJudges(map[zone.Zone]port.JudgmentProvider{zone.Secure: incompleteReview{}})
		srv, err := web.NewServer(svc, st, web.Config{SessionToken: "mgr-tok", OpenToken: "open-tok"})
		if err != nil {
			t.Fatal(err)
		}
		return srv
	}
	srv := connect()
	if err := svc.ProvisionSeat(ctx, archetype.Seat{SeatID: "qa", ArchetypeID: archetype.CodeReadOnly, Zone: zone.Secure, EndpointProfile: "local", Delegate: "codex", Model: "m1", AllowedNamespaces: []string{"services/**"}}, ep); err != nil {
		t.Fatal(err)
	}
	request := func(token string) int {
		req := httptest.NewRequest("POST", "http://127.0.0.1:8570/api/cases/CASE-427/solve", strings.NewReader(`{"seat_id":"qa"}`))
		req.Header.Set("Authorization", "Bearer "+token)
		req.Header.Set("Content-Type", "application/json")
		rec := httptest.NewRecorder()
		srv.ServeHTTP(rec, req)
		return rec.Code
	}
	srv.ResumeConsultations(ctx)
	if code := request("open-tok"); code < 400 {
		t.Fatal(code)
	}
	gate := make(chan struct{})
	// Keep the first request active until the duplicate has been rejected.
	del.mu.Lock()
	del.gates["CASE-427"] = gate
	del.mu.Unlock()
	if code := request("mgr-tok"); code >= 300 {
		t.Fatal(code)
	}
	select {
	case <-del.started:
	case <-time.After(3 * time.Second):
		t.Fatal("not started")
	}
	if code := request("mgr-tok"); code != 409 {
		t.Fatal(code)
	}
	close(gate)
	for i := 0; i < 300; i++ {
		c, e, err := svc.LoadCaseWithEvents(ctx, "CASE-427")
		if err != nil {
			t.Fatal(err)
		}
		if svc.CaseProgress(ctx, c, e).State == "ready" {
			break
		}
		if i == 299 {
			t.Fatal("manual result", c.State, svc.CaseProgress(ctx, c, e))
		}
		time.Sleep(10 * time.Millisecond)
	}
	srv.Close()
	srv = connect()
	defer srv.Close()
	for range 3 {
		srv.ResumeConsultations(ctx)
	}
	for i := 0; i < 300; i++ {
		c, e, err := svc.LoadCaseWithEvents(ctx, "CASE-427")
		if err != nil {
			t.Fatal(err)
		}
		if svc.CaseProgress(ctx, c, e).State == "decision" {
			break
		}
		if i == 299 {
			t.Fatal("resume result", c.State, svc.CaseProgress(ctx, c, e))
		}
		time.Sleep(10 * time.Millisecond)
	}
	srv.ResumeConsultations(ctx)
	after, err := st.ListCases(ctx)
	if err != nil || len(after) != 17 {
		t.Fatal(after, err)
	}
	for _, key := range ids {
		c, e, err := svc.LoadCaseWithEvents(ctx, key)
		if err != nil || len(c.PullRequests) != 0 || c.State == caseflow.Verified {
			t.Fatal(key, err)
		}
		h := app.DispatchHistory(e)
		if key == "CASE-427" {
			if len(h) != 6 || h[2].Run == "" || h[5].Run == "" || h[2].Run == h[5].Run || len(c.Decisions) != 1 || !app.CasePeerWork(e)[0].Failed {
				t.Fatal(h)
			}
		} else if len(h) != 0 {
			t.Fatal(key, h)
		}
	}
	del.mu.Lock()
	defer del.mu.Unlock()
	if len(del.orderBySeat["qa"]) != 2 || del.maxBySeat["qa"] != 1 {
		t.Fatal(del.orderBySeat)
	}
	t.Log("cases=17 history=8 manual=1 resume=1 duplicate=0 PR=0 decisions=1")
}
