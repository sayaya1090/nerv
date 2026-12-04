package web

import (
	"context"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/sayaya1090/nerv/internal/app"
	"github.com/sayaya1090/nerv/internal/core/workspace"
	"github.com/sayaya1090/nerv/internal/core/zone"
)

func TestRuntimeFrameOnlyPushesMatchingRunTails(t *testing.T) {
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
		{RunID: "other-user", workspaceID: "one", sessionID: "other", seatID: "seat"},
		{RunID: "other-workspace", CaseID: "other", workspaceID: "two", seatID: "seat"},
		{RunID: "unassigned-seat", CaseID: "case", workspaceID: "one", seatID: "other"},
		{RunID: "legacy-unscoped", sessionID: session, seatID: "seat"},
	}}
	ticket := streamTicket{workspace: "one", dockSession: session, zone: zone.Secure}
	result := s.workspaceStreamFrame(t.Context(), ticket, frame).(map[string]any)
	tails := result["tails"].([]outputTail)
	if len(tails) != 2 || tails[0].RunID != "approved-case" || tails[1].RunID != "own-chat" {
		t.Fatalf("unexpected tails %+v", tails)
	}
	frame["tails"] = frame["tails"].([]outputTail)[2:]
	if v := s.workspaceStreamFrame(t.Context(), ticket, frame); v != nil {
		t.Fatalf("unauthorized frame %+v", v)
	}
}
