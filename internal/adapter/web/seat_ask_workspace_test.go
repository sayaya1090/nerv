package web

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/sayaya1090/nerv/internal/adapter/declass"
	"github.com/sayaya1090/nerv/internal/adapter/store/jsonl"
	"github.com/sayaya1090/nerv/internal/app"
	"github.com/sayaya1090/nerv/internal/core/archetype"
	"github.com/sayaya1090/nerv/internal/core/delivery"
	"github.com/sayaya1090/nerv/internal/core/ledger"
	"github.com/sayaya1090/nerv/internal/core/workspace"
	"github.com/sayaya1090/nerv/internal/core/zone"
	"github.com/sayaya1090/nerv/internal/port"
)

type workspaceAskSpy struct {
	wsAutoCaseDelegate
	calls []port.ConsultRequest
}

func (d *workspaceAskSpy) Consult(_ context.Context, req port.ConsultRequest) (port.RunOutput, error) {
	d.calls = append(d.calls, req)
	return port.RunOutput{Text: "received"}, nil
}

func TestWorkspaceSeatAskAuthorization(t *testing.T) {
	store, err := jsonl.New(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	for _, seat := range []archetype.Seat{
		{SeatID: "research", Zone: zone.Open},
		{SeatID: "outside", Zone: zone.Open},
		{SeatID: "planner", Zone: zone.Secure, RepoID: "api"},
		{SeatID: "other", Zone: zone.Secure, RepoID: "api"},
	} {
		seat.Delegate = "codex"
		raw, err := json.Marshal(seat)
		if err != nil {
			t.Fatal(err)
		}
		if _, err = store.AppendGlobal(t.Context(), seat.Zone, ledger.Event{Type: ledger.SeatProvisioned, Zone: seat.Zone, Actor: ledger.Actor{Kind: "manager", ID: "test"}, Data: raw}); err != nil {
			t.Fatal(err)
		}
	}
	spy := &workspaceAskSpy{}
	svc := app.NewService(store, declass.New()).WithDeploymentTier("hybrid-zones").WithExecutionEngine(nil, nil, map[string]port.DelegateAdapter{"codex": spy})
	svc.WithWorkspaces(map[string]workspace.Workspace{
		"one": {ID: "one", Seats: []string{"research", "planner", "other"}, Repositories: []string{"api", "web"}},
		"two": {ID: "two", Seats: []string{"outside"}},
	})
	svc.WithProjects(map[string]delivery.Project{
		"p":               {WorkspaceID: "one", Zone: zone.Secure, RepoID: "api", DefaultPlannerSeat: "planner"},
		"wrong-repo":      {WorkspaceID: "one", Zone: zone.Secure, RepoID: "web", DefaultPlannerSeat: "other"},
		"wrong-workspace": {WorkspaceID: "two", Zone: zone.Secure, RepoID: "api", DefaultPlannerSeat: "other"},
	})
	s, err := NewServer(svc, store, Config{UserFile: filepath.Join(t.TempDir(), "users.json")})
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	login := func(z zone.Zone, role string) string {
		g := userGrant{Issuer: localIssuer, Subject: string(z) + role, Role: "member", Scope: z, WorkspaceRoles: map[string]string{"one": role}}
		if err := s.users.update(g, false); err != nil {
			t.Fatal(err)
		}
		s.users.mu.Lock()
		defer s.users.mu.Unlock()
		token, err := s.users.sessionLocked(t.Context(), g, time.Now().Add(time.Hour))
		if err != nil {
			t.Fatal(err)
		}
		return token
	}
	if _, err := svc.OpenCaseWithOptions(t.Context(), app.OpenCaseOptions{ID: "CASE-FOREIGN", WorkspaceID: "two", Zone: zone.Secure, Goal: "private", MaxMinutes: 10, MaxCostUSD: 1}); err != nil {
		t.Fatal(err)
	}
	open, secure, viewer := login(zone.Open, "operator"), login(zone.Secure, "operator"), login(zone.Open, "viewer")
	const chat = `{"question":"hello","context":{"page":"Inbox"}}`
	const plan = `{"question":"plan"}`
	const stale = `{"question":"hello","conversation":"workspace","context":{"zone":"open","page":"PRIVATE","path":"/work/cases/PRIVATE","focused_id":"PRIVATE","focused_kind":"case","last_change_target":"PRIVATE","workspace_id":"two"}}`
	for _, tc := range []struct {
		name, token, ws, seat, query, body string
		code                               int
		want                               string
	}{
		{"open", open, "one", "research", "", stale, 200, "open"},
		{"open private", open, "one", "research", "?zone=open", chat, 200, "open"},
		{"secure", secure, "one", "other", "", chat, 200, "secure"},
		{"foreign focus", secure, "one", "other", "", `{"question":"hello","context":{"page":"Inbox","focused_kind":"case","focused_id":"CASE-FOREIGN"}}`, 200, "secure"},
		{"switch to open", secure, "one", "research", "?zone=open", stale, 200, "open"},
		{"planner", secure, "one", "planner", "", plan, 200, "secure"},
		{"wrong planner", secure, "one", "other", "", plan, 403, "designated"},
		{"open planning", open, "one", "research", "", plan, 403, "designated"},
		{"viewer", viewer, "one", "research", "", chat, 403, "role"},
		{"anonymous", "", "one", "research", "", chat, 401, ""},
		{"foreign workspace", open, "two", "outside", "", chat, 403, "no access"},
		{"foreign seat", open, "one", "outside", "", chat, 403, "companion unavailable in this workspace"},
		{"unknown seat", open, "one", "missing", "", chat, 403, "companion unavailable in this workspace"},
		{"secure to open", secure, "one", "research", "", chat, 403, "this zone"},
		{"open to secure", open, "one", "planner", "", chat, 403, "this zone"},
		{"forged zone", open, "one", "planner", "?zone=secure", chat, 403, "secure zone"},
		{"secure context", open, "one", "research", "", `{"question":"hello","context":{"zone":"secure"}}`, 403, "mismatch"},
		{"secure case", open, "one", "research", "", `{"question":"hello","context":{},"conversation":"case","case_id":"PRIVATE"}`, 403, "case conversation"},
		{"secret", open, "one", "research", "", `{"question":"read /Users/sayaya/secret.go and sk-live-secret1234567890abcdef","context":{}}`, 403, "scanner"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			req := httptest.NewRequest(http.MethodPost, "https://localhost/api/seats/"+tc.seat+"/ask"+tc.query, strings.NewReader(tc.body))
			req.Header.Set("Origin", "https://localhost")
			req.Header.Set("X-Nerv-Workspace", tc.ws)
			req.AddCookie(&http.Cookie{Name: "nerv_sso", Value: tc.token})
			w := httptest.NewRecorder()
			n := len(spy.calls)
			s.ServeHTTP(w, req)
			if w.Code != tc.code || !strings.Contains(w.Body.String(), tc.want) {
				t.Fatalf("status %d: %s", w.Code, w.Body)
			}
			if tc.code != 200 {
				if len(spy.calls) != n {
					t.Fatal("denied request reached delegate")
				}
				return
			}
			var result app.SeatInquiry
			if err := json.Unmarshal(w.Body.Bytes(), &result); err != nil || result.WorkspaceID != "one" || result.Zone != zone.Zone(tc.want) || result.Answer != "received" || len(spy.calls) != n+1 {
				t.Fatalf("unexpected inquiry %+v (%v)", result, err)
			}
			call := spy.calls[n]
			if call.Zone != result.Zone || call.SeatID != tc.seat || !strings.Contains(call.Prompt, "hello") && tc.body != plan {
				t.Fatalf("wrong call %+v", call)
			}
			if strings.Contains(result.Question, "케이스: CASE-FOREIGN") {
				t.Fatal("foreign case permissions exposed")
			}
			if result.Zone == zone.Open && (result.Question != "hello" || strings.Contains(call.Prompt, "PRIVATE")) {
				t.Fatal("open prompt exposed console metadata")
			}
		})
	}
}
