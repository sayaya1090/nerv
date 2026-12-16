package web

import (
	"github.com/sayaya1090/nerv/internal/core/delivery"

	"context"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/sayaya1090/nerv/internal/adapter/store/jsonl"
	"github.com/sayaya1090/nerv/internal/app"
	"github.com/sayaya1090/nerv/internal/core/workspace"
	"github.com/sayaya1090/nerv/internal/core/zone"
)

func TestRuntimeFrameOnlyPushesMatchingRunTails(t *testing.T) {
	t.Parallel()
	old := []app.ActiveRunInfo{{RunID: "run-1", CaseID: "case-1", RequestPrompt: "original request"}}
	next := append([]app.ActiveRunInfo(nil), old...)
	next[0].LatestOutput = "new output"
	frame := runtimeFrame(zone.Secure, old, next, false)
	tails, ok := frame["tails"].([]outputTail)
	if !ok || len(tails) != 1 || tails[0].RunID != "run-1" || tails[0].LatestOutput != "new output" {
		t.Fatalf("unexpected output frame: %+v", frame)
	}
	if runtimeFrame(zone.Secure, next, next, false) != nil {
		t.Fatal("identical output triggered a frame")
	}
	next[0].RunID = "replacement"
	if frame := runtimeFrame(zone.Secure, old, next, false); frame == nil || frame["tails"] != nil {
		t.Fatalf("run replacement needs a fresh snapshot: %v", frame)
	}
}

func TestWorkspaceRunOutputProjection(t *testing.T) {
	t.Parallel()
	req := httptest.NewRequest("GET", "/", nil)
	member := func(subject string) *http.Request {
		return req.WithContext(context.WithValue(req.Context(), identityKey{}, &loginSession{grant: userGrant{Issuer: "test", Subject: subject}}))
	}
	session := userDockSessionID(member("alice"), "one")
	if session == userDockSessionID(member("alice"), "two") || session == userDockSessionID(member("bob"), "one") || session != userDockSessionID(member("alice"), "one") {
		t.Fatal("workspace conversation must be stable within one workspace and user")
	}
	s := &Server{svc: app.NewService(nil, nil)}
	s.svc.WithWorkspaces(map[string]workspace.Workspace{"one": {ID: "one", Seats: []string{"seat"}}})
	frame := map[string]any{"type": "stream.output", "tails": []outputTail{
		{RunID: "approved-case", CaseID: "case", workspaceID: "one", seatID: "seat"},
		{RunID: "own-chat", workspaceID: "one", sessionID: session, seatID: "seat"},
		{RunID: "shared", workspaceID: "one", sessionID: workspace.SeatSessionID("one", "seat"), seatID: "seat"},
		{RunID: "other-user", workspaceID: "one", sessionID: userDockSessionID(member("bob"), "one"), seatID: "seat"},
		{RunID: "other-workspace", CaseID: "other", workspaceID: "two", seatID: "seat"},
		{RunID: "unassigned-seat", CaseID: "case", workspaceID: "one", seatID: "other"},
		{RunID: "legacy-unscoped", sessionID: session, seatID: "seat"},
	}}
	ticket := streamTicket{workspace: "one", dockSession: session, zone: zone.Secure}
	result := s.workspaceStreamFrame(t.Context(), ticket, frame).(map[string]any)
	tails := result["tails"].([]outputTail)
	if len(tails) != 3 || tails[2].RunID != "shared" || tails[0].RunID != "approved-case" || tails[1].RunID != "own-chat" {
		t.Fatalf("unexpected tails %+v", tails)
	}
	ticket.dockSession = userDockSessionID(member("charlie"), "one")
	peer := s.workspaceStreamFrame(t.Context(), ticket, frame).(map[string]any)["tails"].([]outputTail)
	if len(peer) != 2 || peer[0].RunID != "approved-case" || peer[1].RunID != "shared" {
		t.Fatalf("unexpected second-user visibility: %+v", peer)
	}
	frame["tails"] = frame["tails"].([]outputTail)[3:]
	if v := s.workspaceStreamFrame(t.Context(), ticket, frame); v != nil {
		t.Fatalf("unauthorized frame %+v", v)
	}
}

// CLI workers and the web server can be separate processes sharing the state directory.
func TestSteeringOnlyChangeWakesDockHistory(t *testing.T) {
	t.Parallel()
	store, err := jsonl.New(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	writer := app.NewService(store, nil)
	c, err := writer.OpenCase(t.Context(), "CASE-STEER", "review", zone.Secure, 15, 1)
	if err != nil {
		t.Fatal(err)
	}
	reader := app.NewService(store, nil)
	s, err := NewServer(reader, store, Config{SessionToken: "manager"})
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	events, unsub, err := s.subscribeStream(zone.Secure)
	if err != nil {
		t.Fatal(err)
	}
	defer unsub()
	openBefore := reader.RuntimeHistoryFingerprint(t.Context(), zone.Open)
	if _, err := writer.SteerCase(t.Context(), app.SteerCaseRequest{CaseID: c.ID, Action: "nudge", Directive: "include the test result"}); err != nil {
		t.Fatal(err)
	}
	if openBefore != reader.RuntimeHistoryFingerprint(t.Context(), zone.Open) {
		t.Fatal("secure steering changed open history")
	}
	select {
	case frame := <-events:
		data, ok := frame.(map[string]any)
		if !ok || data["type"] != "stream.output" || data["tails"] != nil {
			t.Fatalf("expected history refresh, got %+v", frame)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("another worker recorded a directive but the dock did not receive a change")
	}
}

func TestStageReceiptKeepsPendingCIWatch(t *testing.T) {
	t.Parallel()
	rel := delivery.Release{State: delivery.ReleaseTesting, Deployment: delivery.DeploymentPlan{CandidateSHA: "a"}, TestSchedule: []delivery.TestMilestone{{StageID: "prod", Workflow: "ci.yml", Status: delivery.MilestonePending}}, TestDispatches: map[string]delivery.TestDispatch{"prod:ci.yml": {CandidateSHA: "a", State: "accepted", RunID: "42"}}}
	if !releaseHasActiveCITests(rel) {
		t.Fatal("CI watcher exited before stage run appeared")
	}
	rel.Deployment.CandidateSHA = "b"
	if releaseHasActiveCITests(rel) {
		t.Fatal("receipt from previous candidate kept watcher alive")
	}
}
