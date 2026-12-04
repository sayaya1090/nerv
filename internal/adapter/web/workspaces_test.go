package web

import (
	"context"
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/sayaya1090/nerv/internal/adapter/config"
	"github.com/sayaya1090/nerv/internal/adapter/store/jsonl"
	"github.com/sayaya1090/nerv/internal/app"
	"github.com/sayaya1090/nerv/internal/core/delivery"
	"github.com/sayaya1090/nerv/internal/core/ledger"
	"github.com/sayaya1090/nerv/internal/core/workspace"
	"github.com/sayaya1090/nerv/internal/core/zone"
)

func TestWorkspaceRolesAreScopedAndRevocable(t *testing.T) {
	store, err := jsonl.New(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	svc := app.NewService(store, nil)
	err = svc.ApplyRuntimeConfig(app.RuntimeConfigBundle{Workspaces: map[string]workspace.Workspace{"alpha": {ID: "alpha", Name: "Alpha"}, "beta": {ID: "beta", Name: "Beta"}, "private": {ID: "private", Name: "Private"}}})
	if err != nil {
		t.Fatal(err)
	}
	s, err := NewServer(svc, store, Config{UserFile: filepath.Join(t.TempDir(), "users.json")})
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	g := userGrant{Issuer: localIssuer, Subject: "member", Role: "member", Scope: zone.Open, WorkspaceRoles: map[string]string{"alpha": "admin", "beta": "viewer"}}
	if !g.valid() {
		t.Fatal("invalid test grant")
	}
	if err := s.users.update(g, false); err != nil {
		t.Fatal(err)
	}
	s.users.mu.Lock()
	token, err := s.users.sessionLocked(context.Background(), g, time.Now().Add(time.Hour))
	s.users.mu.Unlock()
	if err != nil {
		t.Fatal(err)
	}
	call := func(method, path, id, body string, want int) string {
		t.Helper()
		r := httptest.NewRequest(method, "https://localhost"+path, strings.NewReader(body))
		r.Header.Set("Origin", "https://localhost")
		r.Header.Set("X-Nerv-Workspace", id)
		r.AddCookie(&http.Cookie{Name: "nerv_sso", Value: token})
		w := httptest.NewRecorder()
		s.ServeHTTP(w, r)
		if w.Code != want {
			t.Fatalf("%s %s %s: %d %s", method, path, id, w.Code, w.Body.String())
		}
		return w.Body.String()
	}
	if menus := call("GET", "/api/menus", "", "", 200); strings.Contains(menus, "Private") {
		t.Fatal("inaccessible workspace in menu")
	}
	call("POST", "/api/cases", "alpha", `{"goal":"alpha-only"}`, 201)
	call("POST", "/api/cases", "beta", `{"goal":"wrong"}`, 403)
	call("POST", "/api/cases/CASE-01/steer", "beta", `{"action":"nudge","directive":"check"}`, 403)
	call("GET", "/api/cases", "private", "", 403)
	call("GET", "/api/cases?zone=secure", "alpha", "", 403)
	call("GET", "/api/users", "alpha", "", 403)
	if got := call("GET", "/api/cases", "beta", "", 200); strings.Contains(got, "alpha-only") {
		t.Fatal("case leaked")
	}
	if got := call("GET", "/api/cases", "alpha", "", 200); !strings.Contains(got, "alpha-only") {
		t.Fatal("missing authorized case")
	}
	call("PUT", "/api/workspace/membership", "beta", `{"issuer":"urn:nerv:local","subject":"member","role":"admin"}`, 403)
	var ticket struct{ Ticket string }
	if err := json.Unmarshal([]byte(call("POST", "/api/stream/ticket", "alpha", "", 200)), &ticket); err != nil {
		t.Fatal(err)
	}
	call("PUT", "/api/workspace/membership", "alpha", `{"issuer":"urn:nerv:local","subject":"member","role":"viewer"}`, 200)
	call("GET", "/api/menus", "", "", 401)
	if _, ok := s.stream.consume(ticket.Ticket); ok {
		t.Fatal("ticket survived revocation")
	}
	loaded, err := loadNodeUsers(nil, s.users.path)
	if err != nil {
		t.Fatal(err)
	}
	if roles := loaded.grants[0].WorkspaceRoles; roles["alpha"] != "viewer" || roles["beta"] != "viewer" {
		t.Fatal(roles)
	}
}

func TestWorkspaceReleaseApprovalLifecycle(t *testing.T) {
	ctx := t.Context()
	st, err := jsonl.New(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	svc := app.NewService(st, nil)
	svc.WithWorkspaces(map[string]workspace.Workspace{"alpha": {ID: "alpha", Name: "Alpha"}, "beta": {ID: "beta", Name: "Beta"}})
	s, err := NewServer(svc, st, Config{SessionToken: "test-token", UserFile: filepath.Join(t.TempDir(), "users.json")})
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	c, err := svc.OpenCaseWithOptions(ctx, app.OpenCaseOptions{WorkspaceID: "alpha", Goal: "approve release", MaxMinutes: 10, MaxCostUSD: 1, Zone: zone.Secure, AutoGenerateID: true})
	if err != nil {
		t.Fatal(err)
	}
	r := delivery.Release{WorkspaceID: "alpha", Zone: zone.Secure, ReleaseID: "release", Version: "1", TestSchedule: []delivery.TestMilestone{{MilestoneID: "check", Status: delivery.MilestonePending}}, Deployment: delivery.DeploymentPlan{RollbackRef: "base", CandidateSHA: "abcdef1234", Environment: delivery.EnvProduction}}
	if _, err := svc.PlanRelease(ctx, r); err != nil {
		t.Fatal(err)
	}
	g := userGrant{Issuer: localIssuer, Subject: "release-admin", Role: "member", Scope: zone.Secure, WorkspaceRoles: map[string]string{"alpha": "admin", "beta": "admin"}}
	if err := s.users.update(g, false); err != nil {
		t.Fatal(err)
	}
	s.users.mu.Lock()
	token, err := s.users.sessionLocked(ctx, g, time.Now().Add(time.Hour))
	s.users.mu.Unlock()
	if err != nil {
		t.Fatal(err)
	}
	call := func(ws, path, body string, status int) map[string]any {
		t.Helper()
		method := "POST"
		if body == "" {
			method = "GET"
		}
		req := httptest.NewRequest(method, "https://localhost"+path, strings.NewReader(body))
		req.Header.Set("Origin", "https://localhost")
		req.AddCookie(&http.Cookie{Name: "nerv_sso", Value: token})
		req.Header.Set("X-Nerv-Workspace", ws)
		w := httptest.NewRecorder()
		s.ServeHTTP(w, req)
		if w.Code != status {
			t.Fatalf("%s %s: %d %s", ws, path, w.Code, w.Body.String())
		}
		var v map[string]any
		if err := json.Unmarshal(w.Body.Bytes(), &v); err != nil {
			t.Fatal(err)
		}
		return v
	}
	call("beta", "/api/releases/release/milestones/check", `{"status":"passed"}`, 404)
	call("alpha", "/api/releases/release/milestones/check", `{"status":"pending","evidence":[{"name":"probe","value":"3","unit":"ms"}]}`, 200)
	call("alpha", "/api/releases/release/milestones/check", `{"status":"passed"}`, 200)
	call("alpha", "/api/releases/release/request-deploy", `{"case_id":"`+c.ID+`"}`, 200)
	inbox := call("alpha", "/api/inbox", "", 200)
	ids := `"case_id":"` + c.ID + `","decision_id":"dec_deploy_release"`
	call("beta", "/api/decisions/evidence", "{"+ids+"}", 403)
	ev := call("alpha", "/api/decisions/evidence", "{"+ids+"}", 200)
	body := "{" + ids + `,"snapshot_token":"` + inbox["snapshot_token"].(string) + `","evidence_token":"` + ev["evidence_token"].(string) + `","option":"approve_deploy"}`
	call("beta", "/api/decisions/resolve", body, 403)
	call("alpha", "/api/decisions/resolve", body, 200)
	call("alpha", "/api/releases/release/deploy", "{}", 200)
}

func TestWorkspaceProjectManagement(t *testing.T) {
	st, err := jsonl.New(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(t.TempDir(), "nerv.toml")
	ws := workspace.Workspace{ID: "alpha", Name: "Alpha", Repositories: []string{"api"}}
	target := delivery.Project{ProjectID: "api-staging", Zone: zone.Secure, WorkspaceID: ws.ID, RepoID: "api"}
	cfg := &config.Config{Repos: map[string]string{"api": t.TempDir()}, Workspaces: map[string]workspace.Workspace{ws.ID: ws}, Projects: map[string]delivery.Project{target.ProjectID: target}}
	if err := config.SaveAtomic(path, cfg); err != nil {
		t.Fatal(err)
	}
	svc := app.NewService(st, nil).WithProjects(cfg.Projects)
	svc.WithWorkspaces(cfg.Workspaces)
	s, err := NewServer(svc, st, Config{ConfigPath: path, SessionToken: "mgr"})
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	request := func(method, url, body string, want int) string {
		t.Helper()
		r := httptest.NewRequest(method, "https://localhost"+url, strings.NewReader(body))
		r.Header.Set("X-Nerv-Token", "mgr")
		r.Header.Set("X-Nerv-Workspace", ws.ID)
		r.Header.Set("Origin", "https://localhost")
		w := httptest.NewRecorder()
		s.ServeHTTP(w, r)
		if w.Code != want {
			t.Fatalf("%s %s: %d %s", method, url, w.Code, w.Body)
		}
		return w.Body.String()
	}
	url := "/api/workspace/projects"
	request("POST", url, `{"project_id":"shop","name":"Shop","description":"Orders"}`, 200)
	request("POST", url, `{"project_id":"shop","name":"Other"}`, 409)
	request("PUT", url, `{"project_id":"shop","name":"Shop","repositories":["outside"]}`, 400)
	request("PUT", url, `{"project_id":"shop","name":"Shop","repositories":["api"],"deployment_targets":["api-staging"]}`, 200)
	loaded, err := config.Load(path)
	if err != nil || len(loaded.Workspaces[ws.ID].Projects["shop"].Targets) != 1 {
		t.Fatalf("round trip %v", err)
	}
	if !strings.Contains(request("GET", url, "", 200), "api-staging") {
		t.Fatal("missing project target")
	}
	request("POST", "/api/cases", `{"goal":"test","project_id":"missing"}`, 400)
	request("POST", "/api/cases", `{"goal":"test","project_id":"shop"}`, 201)
	if !strings.Contains(request("GET", "/api/cases", "", 200), `"project_id":"shop"`) {
		t.Fatal("missing project association")
	}
	request("DELETE", url, `{"project_id":"shop"}`, 409)
}

func TestWorkspaceDockBindsQuestionToItsOrigin(t *testing.T) {
	store, err := jsonl.New(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	_, err = store.AppendGlobal(t.Context(), zone.Secure, ledger.Event{
		Type: ledger.SeatProvisioned, Zone: zone.Secure, Actor: ledger.Actor{Kind: "manager", ID: "test"},
		Data: json.RawMessage(`{"seat_id":"shared","archetype_id":"code-readwrite","zone":"secure","delegate":"codex"}`),
	})
	if err != nil {
		t.Fatal(err)
	}
	svc := app.NewService(store, nil)
	svc.WithWorkspaces(map[string]workspace.Workspace{"one": {ID: "one", Seats: []string{"shared"}}, "two": {ID: "two", Seats: []string{"shared"}}})
	s, err := NewServer(svc, store, Config{SessionToken: "test-admin"})
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	call := func(ws, method, path, body string, want int) []byte {
		t.Helper()
		r := httptest.NewRequest(method, "https://localhost"+path, strings.NewReader(body))
		r.Header.Set("Origin", "https://localhost")
		r.Header.Set("X-Nerv-Token", "test-admin")
		r.Header.Set("X-Nerv-Workspace", ws)
		w := httptest.NewRecorder()
		s.ServeHTTP(w, r)
		if w.Code != want {
			t.Fatalf("%s %s: %s", method, path, w.Body.String())
		}
		return w.Body.Bytes()
	}
	var answer app.SeatInquiry
	if err := json.Unmarshal(call("one", "POST", "/api/seats/shared/ask", `{"request_id":"r1","question":"private-one","session_id":"client-choice","context":{"page":"Inbox","workspace_id":"two"}}`, 200), &answer); err != nil {
		t.Fatal(err)
	}
	if answer.WorkspaceID != "one" || answer.SessionID == "client-choice" || answer.RequestID != "r1" || !strings.Contains(answer.Question, "워크스페이스: one") {
		t.Fatalf("wrong turn %+v", answer)
	}
	const sharedSession = "native-case-session"
	for _, ws := range []string{"one", "two"} {
		id := "CASE-" + ws
		if _, err := svc.OpenCaseWithOptions(t.Context(), app.OpenCaseOptions{ID: id, WorkspaceID: ws, Goal: "review", Zone: zone.Secure, MaxMinutes: 10, MaxCostUSD: 1}); err != nil {
			t.Fatal(err)
		}
		if err := svc.RecordCaseAgentOutput(zone.Secure, app.CaseAgentOutputEntry{
			CaseID: id, RunID: "run-" + ws, Zone: zone.Secure, SeatID: "shared", SessionID: sharedSession,
			Mode: "execute", Status: "completed", Excerpt: "result-" + ws,
		}); err != nil {
			t.Fatal(err)
		}
	}
	const stale = `{"action":"nudge","run_id":"run-one","seat_id":"shared","session_id":"native-case-session","directive":"stale"}`
	call("two", "POST", "/api/cases/CASE-one/steer", stale, 404)
	call("one", "POST", "/api/cases/CASE-one/steer", stale, 409)
	// Parallel tasks can share a case, seat and native session. Record the selected run.
	dir := filepath.Join(store.Root(), "active-runs")
	if err := os.MkdirAll(dir, 0700); err != nil {
		t.Fatal(err)
	}
	runPath := func(id string) string {
		hash := sha256.Sum256([]byte(id))
		return filepath.Join(dir, fmt.Sprintf("%x.json", hash[:12]))
	}
	for _, runID := range []string{"run-one", "sibling"} {
		raw, err := json.Marshal(app.ActiveRunInfo{RunID: runID, CaseID: "CASE-one", SeatID: "shared", SessionID: sharedSession, Zone: zone.Secure, Mode: "execute", WorkspaceID: "one"})
		if err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(runPath(runID), raw, 0600); err != nil {
			t.Fatal(err)
		}
	}
	var targeted app.SteerCaseResult
	if err := json.Unmarshal(call("one", "POST", "/api/cases/CASE-one/steer", stale, 200), &targeted); err != nil {
		t.Fatal(err)
	}
	if targeted.Entry.RunID != "run-one" || targeted.Entry.DeliveryStatus != app.SteeringStatusRegistered {
		t.Fatalf("lost selected run: %+v", targeted.Entry)
	}
	for _, runID := range []string{"run-one", "sibling"} {
		if err := os.Remove(runPath(runID)); err != nil {
			t.Fatal(err)
		}
	}
	var note app.SteerCaseResult
	if err := json.Unmarshal(call("one", "POST", "/api/cases/CASE-one/steer", `{"action":"nudge","seat_id":"shared","session_id":"native-case-session","directive":"check follow-up"}`, 200), &note); err != nil {
		t.Fatal(err)
	}
	for _, ws := range []string{"one", "two"} {
		var seats struct {
			Preferred map[string]string            `json:"preferred_sessions"`
			Inquiries map[string][]app.SeatInquiry `json:"inquiries"`
		}
		if err := json.Unmarshal(call(ws, "GET", "/api/seats?zone=secure", "", 200), &seats); err != nil {
			t.Fatal(err)
		}
		seen := map[string]app.SeatInquiry{}
		for _, turn := range seats.Inquiries["shared"] {
			if turn.WorkspaceID != ws {
				t.Fatalf("foreign turn %+v in %s", turn, ws)
			}
			seen[turn.InquiryID] = turn
		}
		if turn := seen["case_run-"+ws]; turn.Answer != "result-"+ws || turn.SessionID != sharedSession || turn.OutputID == "" {
			t.Fatalf("missing case turn in %s: %+v", ws, seen)
		}
		if ws == "one" && (len(seen) != 4 || seen[targeted.Entry.SteerID].SteeringStatus != app.SteeringStatusRegistered || seen[answer.InquiryID].SessionID != seats.Preferred["shared"] ||
			seen[note.Entry.SteerID].Question != "check follow-up" || seen[note.Entry.SteerID].SteeringStatus != app.SteeringStatusRegistered) {
			t.Fatalf("missing origin history %+v", seats)
		}
		if ws == "two" && (len(seen) != 1 || seats.Preferred["shared"] == answer.SessionID) {
			t.Fatalf("unexpected foreign turn %+v", seats)
		}
	}
}
