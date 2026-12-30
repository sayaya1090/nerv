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
	"github.com/sayaya1090/nerv/internal/adapter/declass"
	"github.com/sayaya1090/nerv/internal/adapter/nodecatalog"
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

func TestWorkspaceRolesAreScopedAndRevocable(t *testing.T) {
	t.Parallel()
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
	} else {
		var list struct {
			Cases []caseflow.Case `json:"cases"`
		}
		if err := json.Unmarshal([]byte(got), &list); err != nil || len(list.Cases) != 1 {
			t.Fatalf("workspace list: %s", got)
		}
		path := "/api/cases/" + list.Cases[0].ID
		if detail := call("GET", path, "alpha", "", 200); !strings.Contains(detail, "alpha-only") {
			t.Fatal("authorized detail missing")
		}
		if call("GET", path, "beta", "", 404) != call("GET", "/api/cases/unknown", "beta", "", 404) {
			t.Fatal("detail discloses hidden case")
		}
		call("GET", path, "private", "", 403)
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
	t.Parallel()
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
	call("beta", "/api/releases/release?zone=secure", "", 404)
	fullRelease := call("alpha", "/api/releases/release?zone=secure&async=1", "", 200)
	if len(fullRelease["releases"].([]any)) != 1 || fullRelease["cases"] == nil {
		t.Fatal("missing release detail")
	}
	summary := call("alpha", "/api/releases?zone=secure&view=summary&async=1", "", 200)
	if len(summary["releases"].([]any)) != 1 || summary["cases"] != nil || summary["repo_heads"] != nil {
		t.Fatal("unexpected release summary")
	}
	board := call("alpha", "/api/releases?zone=secure&view=summary&board=1&async=1", "", 200)
	if board["cases"] == nil || board["repo_heads"] == nil || board["can_operate_workspace_release"] != true {
		t.Fatal("unexpected board scope")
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
	t.Parallel()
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
	t.Parallel()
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
	if err := json.Unmarshal(call("one", "POST", "/api/seats/shared/ask", `{"request_id":"r1","conversation":"workspace","question":"workspace-one","session_id":"client-choice","context":{"page":"Inbox","workspace_id":"two"}}`, 200), &answer); err != nil {
		t.Fatal(err)
	}
	if answer.WorkspaceID != "one" || answer.SessionID == "client-choice" || answer.RequestID != "r1" || !strings.Contains(answer.Question, "워크스페이스: one") {
		t.Fatalf("wrong turn %+v", answer)
	}
	var private app.SeatInquiry
	if err := json.Unmarshal(call("one", "POST", "/api/seats/shared/ask", `{"request_id":"private","conversation":"private","question":"private note","context":{"page":"Inbox"}}`, 200), &private); err != nil || private.SessionID == answer.SessionID || !strings.HasPrefix(private.SessionID, "dock-u-") {
		t.Fatalf("private routing: %+v %v", private, err)
	}
	svc.SetResidentDirectoryState(zone.Secure, "shared", "dock-u-other", "working", "/another-user")
	svc.SetResidentDirectoryState(zone.Secure, "shared", answer.SessionID, "idle", "/shared")
	for _, path := range []string{"/api/cases", "/api/inbox"} {
		var snapshot struct {
			States map[string]app.SeatRuntimeState `json:"seat_runtime_states"`
		}
		if err := json.Unmarshal(call("one", "GET", path, "", 200), &snapshot); err != nil {
			t.Fatal(err)
		}
		state := snapshot.States["shared"]
		if state.Workdir != "/shared" || state.State != "idle" || len(state.Sessions) != 1 || state.Sessions[answer.SessionID] != "idle" {
			t.Fatalf("%s contains incorrect runtime metadata: %+v", path, state)
		}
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
		if ws == "one" && (len(seen) != 5 || seen[private.InquiryID].SessionID != private.SessionID || seen[targeted.Entry.SteerID].SteeringStatus != app.SteeringStatusRegistered || seen[answer.InquiryID].SessionID != seats.Preferred["shared"] ||
			seen[note.Entry.SteerID].Question != "check follow-up" || seen[note.Entry.SteerID].SteeringStatus != app.SteeringStatusRegistered) {
			t.Fatalf("missing origin history %+v", seats)
		}
		if ws == "two" && (len(seen) != 1 || seats.Preferred["shared"] == answer.SessionID) {
			t.Fatalf("unexpected foreign turn %+v", seats)
		}
	}
	// Resume the recorded case session, including an explicitly named workspace thread.
	var created struct {
		ID      string `json:"case_id"`
		Session string `json:"assigned_session"`
	}
	if err := json.Unmarshal(call("one", "POST", "/api/cases", `{"case_id":"CASE-NAMED","goal":"review","assigned_seat":"shared","session_id":"audit"}`, 201), &created); err != nil || created.Session == "" || created.Session == answer.SessionID {
		t.Fatalf("named case: %+v %v", created, err)
	}
	payload := `{"case_id":"CASE-NAMED","conversation":"case","request_id":"follow","question":"what did you find?","context":{"page":"Cases"}}`
	var follow app.SeatInquiry
	if err := json.Unmarshal(call("one", "POST", "/api/seats/shared/ask", payload, 200), &follow); err != nil || follow.SessionID != created.Session {
		t.Fatalf("case follow-up: %+v %v", follow, err)
	}
	call("two", "POST", "/api/seats/shared/ask", payload, 404)
	call("one", "POST", "/api/seats/shared/ask", strings.Replace(payload, `"case_id"`, `"session_id":"wrong","case_id"`, 1), 409)
}

type wsAutoCaseDelegate struct {
	onExec func(port.ExecuteRequest)
}

func (d *wsAutoCaseDelegate) Name() string        { return "codex" }
func (d *wsAutoCaseDelegate) ModelFamily() string { return "openai-gpt" }
func (d *wsAutoCaseDelegate) Probe(context.Context) (port.ProbeResult, error) {
	return port.ProbeResult{Delegate: "codex", Version: "1.0", ModelFamily: "openai-gpt", Healthy: true}, nil
}
func (d *wsAutoCaseDelegate) Consult(context.Context, port.ConsultRequest) (port.RunOutput, error) {
	return port.RunOutput{Text: "ok", ModelFamily: "openai-gpt"}, nil
}
func (d *wsAutoCaseDelegate) Execute(_ context.Context, req port.ExecuteRequest) (port.RunOutput, error) {
	if d.onExec != nil {
		d.onExec(req)
	}
	return port.RunOutput{Text: "done", ModelFamily: "openai-gpt"}, nil
}
func (d *wsAutoCaseDelegate) Verify(context.Context, port.VerifyRequest) (port.RunOutput, error) {
	return port.RunOutput{Text: "ok", ModelFamily: "openai-gpt"}, nil
}
func (d *wsAutoCaseDelegate) Interrupt(context.Context, string) error { return nil }

type wsNoopCellProvider struct{ root string }

func (p *wsNoopCellProvider) CreateWorkCell(_ context.Context, caseID, taskID string, z zone.Zone, _ string) (port.Cell, error) {
	dir := filepath.Join(p.root, caseID+"-"+taskID)
	_ = os.MkdirAll(dir, 0o700)
	return port.Cell{ID: caseID + "-" + taskID, Kind: port.CellWork, Zone: z, Path: dir}, nil
}
func (p *wsNoopCellProvider) CommitWorkCell(_ context.Context, c port.Cell, _ string) (port.Cell, bool, error) {
	return c, false, nil
}
func (p *wsNoopCellProvider) CreateVerifyCell(_ context.Context, c port.Cell) (port.Cell, error) {
	return c, nil
}
func (p *wsNoopCellProvider) CreateIntegrationCell(_ context.Context, _, _ string) (port.Cell, error) {
	return port.Cell{Path: p.root}, nil
}
func (p *wsNoopCellProvider) MergeIntoIntegration(_ context.Context, _ port.Cell, _, _ string) (string, error) {
	return "sha", nil
}
func (p *wsNoopCellProvider) AdvanceBranch(_ context.Context, _, _ string) error { return nil }
func (p *wsNoopCellProvider) TreeHash(_ context.Context, _ string) (string, error) {
	return "hash", nil
}
func (p *wsNoopCellProvider) Cleanup(_ context.Context, _ port.Cell) error { return nil }

func TestWorkspaceCaseCreateAutoInvestigatesInDockSession(t *testing.T) {
	t.Parallel()
	ctx := t.Context()
	st, err := jsonl.New(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	ep := zone.EndpointProfile{Name: "local", Zone: zone.Secure, BaseURL: "http://127.0.0.1:11434/v1", ApprovedForSecure: true}
	dispatched := make(chan port.ExecuteRequest, 1)
	del := &wsAutoCaseDelegate{
		onExec: func(req port.ExecuteRequest) {
			dispatched <- req
		},
	}
	svc := app.NewService(st, declass.New()).
		WithEndpoints([]zone.EndpointProfile{ep}).
		WithExecutionEngine(&wsNoopCellProvider{root: t.TempDir()}, nil, map[string]port.DelegateAdapter{"codex": del})
	if err := svc.ApplyRuntimeConfig(app.RuntimeConfigBundle{
		Workspaces: map[string]workspace.Workspace{
			"nerv": {ID: "nerv", Name: "NERV", Seats: []string{"agy"}},
		},
	}); err != nil {
		t.Fatal(err)
	}
	if err := svc.ProvisionSeat(ctx, archetype.Seat{
		SeatID: "agy", Zone: zone.Secure, ArchetypeID: archetype.BackendDev, Delegate: "codex",
		EndpointProfile: ep.Name, AllowedNamespaces: []string{"services/**"},
	}, ep); err != nil {
		t.Fatal(err)
	}
	srv, err := NewServer(svc, st, Config{SessionToken: "mgr-tok", UserFile: filepath.Join(t.TempDir(), "users.json")})
	if err != nil {
		t.Fatal(err)
	}
	defer srv.Close()
	// Check workspace preferred dock session for this user.
	reqSeats := httptest.NewRequest("GET", "http://127.0.0.1/api/seats?zone=secure", nil)
	reqSeats.Header.Set("X-Nerv-Token", "mgr-tok")
	reqSeats.Header.Set("X-Nerv-Workspace", "nerv")
	wSeats := httptest.NewRecorder()
	srv.ServeHTTP(wSeats, reqSeats)
	if wSeats.Code != http.StatusOK {
		t.Fatalf("GET /api/seats: %d %s", wSeats.Code, wSeats.Body.String())
	}
	var seatsResp struct {
		Preferred map[string]string `json:"preferred_sessions"`
	}
	if err := json.Unmarshal(wSeats.Body.Bytes(), &seatsResp); err != nil {
		t.Fatal(err)
	}
	dockSess := seatsResp.Preferred["agy"]
	if dockSess == "" {
		t.Fatalf("expected non-empty preferred dock session for agy")
	}

	// Open a case inside workspace `nerv` with auto_investigate=true and no explicit assigned_session.
	body := `{"goal":"widen workspace description","details":"make it wider","assigned_seat":"agy","auto_investigate":true}`
	reqCreate := httptest.NewRequest("POST", "http://127.0.0.1/api/cases?zone=secure", strings.NewReader(body))
	reqCreate.Header.Set("X-Nerv-Token", "mgr-tok")
	reqCreate.Header.Set("X-Nerv-Workspace", "nerv")
	reqCreate.Header.Set("Content-Type", "application/json")
	wCreate := httptest.NewRecorder()
	srv.ServeHTTP(wCreate, reqCreate)
	if wCreate.Code != http.StatusCreated {
		t.Fatalf("POST /api/cases: %d %s", wCreate.Code, wCreate.Body.String())
	}
	var created struct {
		ID              string `json:"id"`
		AssignedSeat    string `json:"assigned_seat"`
		AssignedSession string `json:"assigned_session"`
	}
	if err := json.Unmarshal(wCreate.Body.Bytes(), &created); err != nil {
		t.Fatal(err)
	}
	if created.AssignedSession != dockSess {
		t.Fatalf("expected workspace case to share dock session %q, got %q", dockSess, created.AssignedSession)
	}
	select {
	case execReq := <-dispatched:
		if execReq.Task.SessionID != dockSess {
			t.Fatalf("expected auto-dispatched execute turn to run in dock session %q, got %q", dockSess, execReq.Task.SessionID)
		}
	case <-time.After(5 * time.Second):
		t.Fatalf("workspace POST /api/cases with auto_investigate=true never dispatched %s", created.ID)
	}
}

func TestWorkspaceHubIsolation(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	st, err := jsonl.New(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	svc := app.NewService(st, declass.New()).WithDeploymentTier("hybrid-zones")
	if err := svc.ApplyRuntimeConfig(app.RuntimeConfigBundle{
		Workspaces: map[string]workspace.Workspace{
			"alpha": {ID: "alpha", Name: "Alpha", Seats: []string{"seat-a"}},
			"beta":  {ID: "beta", Name: "Beta", Seats: []string{"seat-b"}},
		},
	}); err != nil {
		t.Fatal(err)
	}
	if _, err := svc.OpenCaseWithOptions(ctx, app.OpenCaseOptions{WorkspaceID: "alpha", ID: "CASE-A", Goal: "Alpha case", Zone: zone.Secure, MaxMinutes: 20, MaxCostUSD: 1.0}); err != nil {
		t.Fatal(err)
	}
	if _, err := svc.OpenCaseWithOptions(ctx, app.OpenCaseOptions{WorkspaceID: "beta", ID: "CASE-B", Goal: "Beta case", Zone: zone.Secure, MaxMinutes: 20, MaxCostUSD: 1.0}); err != nil {
		t.Fatal(err)
	}
	if err := svc.Artifacts().Publish(ctx, port.ArtifactRecord{
		ArtifactURI: "specs/alpha-doc", Version: 1, SHA256: strings.Repeat("a", 64), Title: "Alpha Doc",
		Kind: "markdown_deliverable", Canonical: true, ProducerSeat: "seat-a", SourceCaseID: "CASE-A", OriginZone: zone.Secure, Content: "alpha",
	}); err != nil {
		t.Fatal(err)
	}
	if err := svc.Artifacts().Publish(ctx, port.ArtifactRecord{
		ArtifactURI: "specs/beta-doc", Version: 1, SHA256: strings.Repeat("b", 64), Title: "Beta Doc",
		Kind: "markdown_deliverable", Canonical: true, ProducerSeat: "seat-b", SourceCaseID: "CASE-B", OriginZone: zone.Secure, Content: "beta",
	}); err != nil {
		t.Fatal(err)
	}
	srv, err := NewServer(svc, st, Config{SessionToken: "mgr-tok", UserFile: filepath.Join(t.TempDir(), "users.json")})
	if err != nil {
		t.Fatal(err)
	}
	defer srv.Close()

	// Workspace menus include hub.
	reqMenus := httptest.NewRequest("GET", "http://127.0.0.1/api/menus?zone=secure", nil)
	reqMenus.Header.Set("X-Nerv-Token", "mgr-tok")
	reqMenus.Header.Set("X-Nerv-Workspace", "alpha")
	wMenus := httptest.NewRecorder()
	srv.ServeHTTP(wMenus, reqMenus)
	if wMenus.Code != http.StatusOK || !strings.Contains(wMenus.Body.String(), `"id":"hub"`) {
		t.Fatalf("expected hub menu in workspace /api/menus, got %d %s", wMenus.Code, wMenus.Body.String())
	}

	// Workspace secure hub returns only alpha's artifacts and alpha's cases.
	reqHub := httptest.NewRequest("GET", "http://127.0.0.1/api/secure/hub?zone=secure", nil)
	reqHub.Header.Set("X-Nerv-Token", "mgr-tok")
	reqHub.Header.Set("X-Nerv-Workspace", "alpha")
	wHub := httptest.NewRecorder()
	srv.ServeHTTP(wHub, reqHub)
	if wHub.Code != http.StatusOK {
		t.Fatalf("GET /api/secure/hub: %d %s", wHub.Code, wHub.Body.String())
	}
	body := wHub.Body.String()
	if !strings.Contains(body, "specs/alpha-doc") || strings.Contains(body, "specs/beta-doc") {
		t.Fatalf("workspace secure hub leaked or missed artifacts: %s", body)
	}
	if !strings.Contains(body, "CASE-A") || strings.Contains(body, "CASE-B") {
		t.Fatalf("workspace secure hub leaked or missed cases: %s", body)
	}

	// Cross-workspace declassify attempt is forbidden.
	reqDeclass := httptest.NewRequest("POST", "http://127.0.0.1/api/declassify?zone=secure",
		strings.NewReader(`{"case_id":"CASE-A","source_uri":"specs/beta-doc@v1","summary":"leak"}`))
	reqDeclass.Header.Set("X-Nerv-Token", "mgr-tok")
	reqDeclass.Header.Set("X-Nerv-Workspace", "alpha")
	reqDeclass.Header.Set("Content-Type", "application/json")
	wDeclass := httptest.NewRecorder()
	srv.ServeHTTP(wDeclass, reqDeclass)
	if wDeclass.Code != http.StatusForbidden {
		t.Fatalf("expected 403 for cross-workspace declassify, got %d %s", wDeclass.Code, wDeclass.Body.String())
	}
}

func TestWorkspaceInboxAndBadgeIsolation(t *testing.T) {
	t.Parallel()
	ctx := t.Context()
	st, err := jsonl.New(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	svc := app.NewService(st, nil)
	svc.WithWorkspaces(map[string]workspace.Workspace{
		"alpha": {ID: "alpha", Name: "Alpha", Seats: []string{"seat-a"}, Repositories: []string{"repo-a"}},
		"beta":  {ID: "beta", Name: "Beta", Seats: []string{"seat-b"}, Repositories: []string{"repo-b"}},
	})
	s, err := NewServer(svc, st, Config{SessionToken: "node-admin-tok", UserFile: filepath.Join(t.TempDir(), "users.json")})
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()

	// Seed one pending decision in alpha and one in beta.
	caseAlpha, err := svc.OpenCaseWithOptions(ctx, app.OpenCaseOptions{WorkspaceID: "alpha", ID: "CASE-ALPHA", Goal: "alpha goal", MaxMinutes: 10, MaxCostUSD: 1, Zone: zone.Secure})
	if err != nil {
		t.Fatal(err)
	}
	caseBeta, err := svc.OpenCaseWithOptions(ctx, app.OpenCaseOptions{WorkspaceID: "beta", ID: "CASE-BETA", Goal: "beta goal", MaxMinutes: 10, MaxCostUSD: 1, Zone: zone.Secure})
	if err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct {
		caseID, decID, headline string
	}{
		{caseAlpha.ID, "dec_alpha", "Alpha approval"},
		{caseBeta.ID, "dec_beta", "Beta approval"},
	} {
		if _, err := st.AppendCase(ctx, tc.caseID, ledger.Event{
			Type:   ledger.DecisionRequested,
			Zone:   zone.Secure,
			CaseID: tc.caseID,
			Actor:  ledger.Actor{Kind: "seat", ID: "agent"},
			Data:   json.RawMessage(fmt.Sprintf(`{"case_id":%q,"decision_id":%q,"kind":"agent_clarify","headline":%q,"zone":"secure","tried_and_evidence":["checked"],"options":[{"option_id":"ok","label":"OK"}]}`, tc.caseID, tc.decID, tc.headline)),
		}); err != nil {
			t.Fatal(err)
		}
	}

	// Seed one remote handoff for alpha and one for beta.
	handoffDir := t.TempDir()
	for _, h := range []struct {
		id, seat, project string
	}{
		{"h-alpha", "seat-a", "repo-a"},
		{"h-beta", "seat-b", "repo-b"},
	} {
		job := nodecatalog.Handoff{
			Node:          "peer",
			Receipt:       nodecatalog.Receipt{Status: "pending"},
			RemoteRequest: port.RemoteRequest{ID: h.id, Seat: h.seat, Project: h.project, Zone: zone.Secure, Expires: time.Now().Add(time.Hour)},
		}
		raw, err := json.Marshal(job)
		if err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(handoffDir, "peer~"+h.id+".json"), raw, 0600); err != nil {
			t.Fatal(err)
		}
	}
	s.nodeCatalog = &nodecatalog.Catalog{}
	if err := s.nodeCatalog.EnableHandoffs(handoffDir, nil); err != nil {
		t.Fatal(err)
	}

	// Member with admin in alpha, viewer in beta, and managed seats for both.
	g := userGrant{
		Issuer:         localIssuer,
		Subject:        "dual-user",
		Role:           "member",
		Scope:          zone.Secure,
		ManagedSeats:   []string{"seat-a", "seat-b"},
		WorkspaceRoles: map[string]string{"alpha": "admin", "beta": "viewer"},
	}
	if err := s.users.update(g, false); err != nil {
		t.Fatal(err)
	}
	s.users.mu.Lock()
	memberCookie, err := s.users.sessionLocked(ctx, g, time.Now().Add(time.Hour))
	s.users.mu.Unlock()
	if err != nil {
		t.Fatal(err)
	}

	// Node admin user with managed seats for both (to test node-wide mode vs workspace mode).
	adminGrant := userGrant{
		Issuer:       localIssuer,
		Subject:      "node-admin",
		Role:         "admin",
		Scope:        zone.Secure,
		ManagedSeats: []string{"seat-a", "seat-b"},
	}
	if err := s.users.update(adminGrant, false); err != nil {
		t.Fatal(err)
	}
	s.users.mu.Lock()
	adminCookie, err := s.users.sessionLocked(ctx, adminGrant, time.Now().Add(time.Hour))
	s.users.mu.Unlock()
	if err != nil {
		t.Fatal(err)
	}

	getJSON := func(cookie, ws, path string) map[string]any {
		t.Helper()
		req := httptest.NewRequest(http.MethodGet, "https://localhost"+path, nil)
		req.Header.Set("Origin", "https://localhost")
		req.AddCookie(&http.Cookie{Name: "nerv_sso", Value: cookie})
		if ws != "" {
			req.Header.Set("X-Nerv-Workspace", ws)
		}
		w := httptest.NewRecorder()
		s.ServeHTTP(w, req)
		if w.Code != http.StatusOK {
			t.Fatalf("GET %s (ws=%q): %d %s", path, ws, w.Code, w.Body.String())
		}
		var out map[string]any
		if err := json.Unmarshal(w.Body.Bytes(), &out); err != nil {
			t.Fatal(err)
		}
		return out
	}

	findBadge := func(menusResp map[string]any, id string) int {
		t.Helper()
		menus, _ := menusResp["menus"].([]any)
		for _, m := range menus {
			entry, _ := m.(map[string]any)
			if entry["id"] == id {
				return int(entry["badge"].(float64))
			}
		}
		t.Fatalf("menu %q not found in %+v", id, menusResp)
		return -1
	}

	// 1. Workspace alpha (member admin): only alpha decision + alpha handoff (badge = 2).
	alphaInbox := getJSON(memberCookie, "alpha", "/api/inbox?zone=secure")
	summary := getJSON(memberCookie, "alpha", "/api/inbox?zone=secure&view=summary")
	if summary["snapshot_token"] != alphaInbox["snapshot_token"] || summary["inquiries"] != nil || len(summary["items"].([]any)) != 1 || summary["items"].([]any)[0].(map[string]any)["options"] != nil {
		t.Fatal("unexpected inbox summary")
	}
	detail := getJSON(memberCookie, "alpha", "/api/inbox/dec_alpha?zone=secure&case_id=CASE-ALPHA")
	if detail["snapshot_token"] != alphaInbox["snapshot_token"] || len(detail["items"].([]any)) != 1 || detail["items"].([]any)[0].(map[string]any)["options"] == nil {
		t.Fatal("incomplete admin decision detail")
	}
	viewer := getJSON(memberCookie, "beta", "/api/inbox/dec_beta?zone=secure&case_id=CASE-BETA")
	if viewer["items"].([]any)[0].(map[string]any)["options"] != nil {
		t.Fatal("viewer decision detail exposed options")
	}
	for _, path := range []string{"dec_beta?case_id=CASE-BETA", "dec_alpha?case_id=CASE-BETA"} {
		req := httptest.NewRequest("GET", "https://localhost/api/inbox/"+path+"&zone=secure", nil)
		req.AddCookie(&http.Cookie{Name: "nerv_sso", Value: memberCookie})
		req.Header.Set("X-Nerv-Workspace", "alpha")
		w := httptest.NewRecorder()
		s.ServeHTTP(w, req)
		if w.Code != 404 {
			t.Fatalf("decision %s outside scope: %d", path, w.Code)
		}
	}
	for _, path := range []string{"/api/inbox?zone=secure&view=summary", "/api/inbox/dec_alpha?zone=secure&case_id=CASE-ALPHA"} {
		req := httptest.NewRequest("GET", "https://localhost"+path, nil)
		req.AddCookie(&http.Cookie{Name: "nerv_sso", Value: memberCookie})
		req.Header.Set("X-Nerv-Workspace", "alpha")
		w := httptest.NewRecorder()
		s.ServeHTTP(w, req)
		if w.Code != 200 || w.Header().Get("ETag") == "" {
			t.Fatalf("missing ETag for %s", path)
		}
		req.Header.Set("If-None-Match", w.Header().Get("ETag"))
		w = httptest.NewRecorder()
		s.ServeHTTP(w, req)
		if w.Code != 304 {
			t.Fatalf("unchanged %s returned %d", path, w.Code)
		}
	}
	legacy := getJSON(adminCookie, "", "/api/inbox?zone=secure")
	board := getJSON(adminCookie, "", "/api/inbox?zone=secure&view=summary&board=1")
	if _, ok := legacy["seat_sessions"]; !ok {
		t.Fatal("legacy inbox lost session metadata")
	}
	if _, ok := board["seat_sessions"]; ok || board["snapshot_token"] != legacy["snapshot_token"] || len(board["items"].([]any)) != 2 || board["items"].([]any)[0].(map[string]any)["options"] == nil {
		t.Fatal("unexpected inbox board")
	}
	alphaMenus := getJSON(memberCookie, "alpha", "/api/menus?zone=secure")
	if got := findBadge(alphaMenus, "inbox"); got != 2 {
		t.Fatalf("alpha member inbox badge = %d, want 2 (items=%+v remote=%+v)", got, alphaInbox["items"], alphaInbox["remote_requests"])
	}
	alphaItems, _ := alphaInbox["items"].([]any)
	if len(alphaItems) != 1 || alphaItems[0].(map[string]any)["case_id"] != "CASE-ALPHA" {
		t.Fatalf("alpha /api/inbox items = %+v, want only CASE-ALPHA", alphaItems)
	}
	alphaRemote, _ := alphaInbox["remote_requests"].([]any)
	if len(alphaRemote) != 1 || alphaRemote[0].(map[string]any)["id"] != "h-alpha" {
		t.Fatalf("alpha /api/inbox remote_requests = %+v, want only h-alpha", alphaRemote)
	}
	alphaRemoteAPI := getJSON(memberCookie, "alpha", "/api/remote-handoffs?zone=secure")
	alphaRemoteList, _ := alphaRemoteAPI["requests"].([]any)
	if len(alphaRemoteList) != 1 || alphaRemoteList[0].(map[string]any)["id"] != "h-alpha" {
		t.Fatalf("alpha /api/remote-handoffs = %+v, want only h-alpha", alphaRemoteList)
	}

	// 2. Workspace beta (member viewer): only beta decision summary (badge = 1; viewer cannot manage beta handoffs).
	betaMenus := getJSON(memberCookie, "beta", "/api/menus?zone=secure")
	if got := findBadge(betaMenus, "inbox"); got != 1 {
		t.Fatalf("beta viewer inbox badge = %d, want 1 (only CASE-BETA)", got)
	}
	betaInbox := getJSON(memberCookie, "beta", "/api/inbox?zone=secure")
	betaItems, _ := betaInbox["items"].([]any)
	if len(betaItems) != 1 || betaItems[0].(map[string]any)["case_id"] != "CASE-BETA" {
		t.Fatalf("beta /api/inbox items = %+v, want only CASE-BETA summary", betaItems)
	}
	betaRemote, _ := betaInbox["remote_requests"].([]any)
	if len(betaRemote) != 0 {
		t.Fatalf("beta viewer /api/inbox remote_requests = %+v, want empty", betaRemote)
	}

	// 3. Node admin in workspace alpha: still strictly scoped to alpha (badge = 2, only CASE-ALPHA & h-alpha).
	adminAlphaMenus := getJSON(adminCookie, "alpha", "/api/menus?zone=secure")
	if got := findBadge(adminAlphaMenus, "inbox"); got != 2 {
		t.Fatalf("node-admin in alpha inbox badge = %d, want 2", got)
	}
	adminAlphaInbox := getJSON(adminCookie, "alpha", "/api/inbox?zone=secure")
	adminAlphaItems, _ := adminAlphaInbox["items"].([]any)
	if len(adminAlphaItems) != 1 || adminAlphaItems[0].(map[string]any)["case_id"] != "CASE-ALPHA" {
		t.Fatalf("node-admin alpha /api/inbox items = %+v, want only CASE-ALPHA", adminAlphaItems)
	}
	adminAlphaRemote, _ := adminAlphaInbox["remote_requests"].([]any)
	if len(adminAlphaRemote) != 1 || adminAlphaRemote[0].(map[string]any)["id"] != "h-alpha" {
		t.Fatalf("node-admin alpha /api/inbox remote_requests = %+v, want only h-alpha", adminAlphaRemote)
	}

	// 4. Node-wide mode (no X-Nerv-Workspace): sees ALL decisions (2) and ALL handoffs (2) => badge = 4.
	nodeMenus := getJSON(adminCookie, "", "/api/menus?zone=secure")
	if got := findBadge(nodeMenus, "inbox"); got != 4 {
		t.Fatalf("node-wide inbox badge = %d, want 4 (2 decisions + 2 handoffs)", got)
	}
	nodeInbox := getJSON(adminCookie, "", "/api/inbox?zone=secure")
	nodeItems, _ := nodeInbox["items"].([]any)
	if len(nodeItems) != 2 {
		t.Fatalf("node-wide /api/inbox items = %+v, want 2 items", nodeItems)
	}
	nodeRemote, _ := nodeInbox["remote_requests"].([]any)
	if len(nodeRemote) != 2 {
		t.Fatalf("node-wide /api/inbox remote_requests = %+v, want 2 handoffs", nodeRemote)
	}
}

func TestWorkspaceCaseAutoRecommendsSeatAndStartsAutonomousSolve(t *testing.T) {
	t.Parallel()
	ctx := t.Context()
	st, err := jsonl.New(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	ep := zone.EndpointProfile{Name: "local", Zone: zone.Secure, BaseURL: "http://127.0.0.1:11434/v1", ApprovedForSecure: true}
	dispatched := make(chan port.ExecuteRequest, 8)
	del := &wsAutoCaseDelegate{
		onExec: func(req port.ExecuteRequest) {
			dispatched <- req
		},
	}
	svc := app.NewService(st, declass.New()).
		WithEndpoints([]zone.EndpointProfile{ep}).
		WithExecutionEngine(&wsNoopCellProvider{root: t.TempDir()}, nil, map[string]port.DelegateAdapter{"codex": del})
	for _, id := range []string{"agy", "api-agent", "web-agent"} {
		if err := svc.ProvisionSeat(ctx, archetype.Seat{
			SeatID: id, Zone: zone.Secure, ArchetypeID: archetype.BackendDev, Delegate: "codex",
			EndpointProfile: ep.Name, AllowedNamespaces: []string{"services/**"},
		}, ep); err != nil {
			t.Fatal(err)
		}
	}
	if err := svc.SaveTeamRoles(ctx, zone.Secure, app.TeamRoles{Text: "api-agent | api server\nweb-agent | web login layout"}); err != nil {
		t.Fatal(err)
	}
	svc.WithWorkspaces(map[string]workspace.Workspace{
		"nerv":  {ID: "nerv", Name: "NERV", Seats: []string{"agy"}, Repositories: []string{"nerv"}},
		"multi": {ID: "multi", Name: "Multi", Seats: []string{"api-agent", "web-agent"}, Repositories: []string{"api", "web"}},
		"empty": {ID: "empty", Name: "Empty", Seats: nil, Repositories: nil},
	})
	srv, err := NewServer(svc, st, Config{SessionToken: "mgr-tok", UserFile: filepath.Join(t.TempDir(), "users.json")})
	if err != nil {
		t.Fatal(err)
	}
	defer srv.Close()

	postCase := func(ws, body string) struct {
		ID              string `json:"id"`
		AssignedSeat    string `json:"assigned_seat"`
		AssignedSession string `json:"assigned_session"`
	} {
		t.Helper()
		req := httptest.NewRequest(http.MethodPost, "http://127.0.0.1/api/cases?zone=secure", strings.NewReader(body))
		req.Header.Set("X-Nerv-Token", "mgr-tok")
		req.Header.Set("X-Nerv-Workspace", ws)
		req.Header.Set("Content-Type", "application/json")
		w := httptest.NewRecorder()
		srv.ServeHTTP(w, req)
		if w.Code != http.StatusCreated {
			t.Fatalf("POST /api/cases (ws=%s): %d %s", ws, w.Code, w.Body.String())
		}
		var out struct {
			ID              string `json:"id"`
			AssignedSeat    string `json:"assigned_seat"`
			AssignedSession string `json:"assigned_session"`
		}
		if err := json.Unmarshal(w.Body.Bytes(), &out); err != nil {
			t.Fatal(err)
		}
		return out
	}

	// 1. Single-seat workspace with empty assigned_seat ("자동 추천 좌석 배속") -> assigns agy & dispatches.
	unclear := postCase("nerv", `{"goal":"auto assign single seat","assigned_seat":"","auto_investigate":true}`)
	if unclear.AssignedSeat != "" || unclear.AssignedSession != "" {
		t.Fatalf("ambiguous task assigned: %+v", unclear)
	}
	c1 := postCase("nerv", `{"goal":"fix login layout","assigned_seat":"","auto_investigate":true}`)
	wantSess1 := workspace.SeatSessionID("nerv", "agy")
	if c1.AssignedSeat != "agy" || c1.AssignedSession != wantSess1 {
		t.Fatalf("single-seat auto assign: got seat=%q sess=%q, want agy / %q", c1.AssignedSeat, c1.AssignedSession, wantSess1)
	}
	select {
	case execReq := <-dispatched:
		if execReq.Task.Seat != "agy" || execReq.Task.SessionID != wantSess1 {
			t.Fatalf("single-seat dispatch: got seat=%q sess=%q, want agy / %q", execReq.Task.Seat, execReq.Task.SessionID, wantSess1)
		}
	case <-time.After(5 * time.Second):
		t.Fatalf("single-seat auto_investigate case %s never dispatched", c1.ID)
	}

	// 2. Multi-seat workspace with empty assigned_seat and R&R duty match -> picks web-agent within multi.
	c2 := postCase("multi", `{"goal":"fix web login layout","assigned_seat":"","auto_investigate":true}`)
	wantSess2 := workspace.SeatSessionID("multi", "web-agent")
	if c2.AssignedSeat != "web-agent" || c2.AssignedSession != wantSess2 {
		t.Fatalf("multi-seat auto assign: got seat=%q sess=%q, want web-agent / %q", c2.AssignedSeat, c2.AssignedSession, wantSess2)
	}
	select {
	case execReq := <-dispatched:
		if execReq.Task.Seat != "web-agent" || execReq.Task.SessionID != wantSess2 {
			t.Fatalf("multi-seat dispatch: got seat=%q sess=%q, want web-agent / %q", execReq.Task.Seat, execReq.Task.SessionID, wantSess2)
		}
	case <-time.After(5 * time.Second):
		t.Fatalf("multi-seat auto_investigate case %s never dispatched", c2.ID)
	}

	// 3. Workspace with no assigned seats must NOT leak seats from other workspaces.
	c3 := postCase("empty", `{"goal":"no seats here","assigned_seat":"","auto_investigate":true}`)
	if c3.AssignedSeat != "" {
		t.Fatalf("empty workspace leaked seat %q from another workspace", c3.AssignedSeat)
	}
}

func TestWorkspaceDockUIGuideStreamIsolation(t *testing.T) {
	t.Parallel()
	ctx := t.Context()
	st, err := jsonl.New(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	svc := app.NewService(st, nil)
	svc.WithWorkspaces(map[string]workspace.Workspace{
		"alpha": {ID: "alpha", Name: "Alpha", Seats: []string{"seat-a"}},
		"beta":  {ID: "beta", Name: "Beta", Seats: []string{"seat-b"}},
	})
	s, err := NewServer(svc, st, Config{SessionToken: "mgr-tok", UserFile: filepath.Join(t.TempDir(), "users.json")})
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()

	// Subscribe to secure feed and verify notifyDockUIGuide delivers immediately.
	ch, unsub, err := s.subscribeStream(zone.Secure)
	if err != nil {
		t.Fatal(err)
	}
	defer unsub()

	ev := app.UIGuideEvent{
		Zone:        zone.Secure,
		WorkspaceID: "alpha",
		SeatID:      "seat-a",
		SessionID:   workspace.SeatSessionID("alpha", "seat-a"),
		InquiryID:   "inq-1",
		RequestID:   "req-1",
		GuideSeq:    1,
		Commands:    []app.UICommand{{Type: "navigate", Path: "/cases"}},
	}
	s.notifyDockUIGuide(ev)

	var rawFrame any
	select {
	case rawFrame = <-ch:
	case <-time.After(2 * time.Second):
		t.Fatal("timed out waiting for immediate dock.ui_guide frame")
	}

	// Same workspace + seat -> visible.
	alphaTicket := streamTicket{zone: zone.Secure, workspace: "alpha", dockSession: "dock-u-alice"}
	if got := s.workspaceStreamFrame(ctx, alphaTicket, rawFrame); got == nil {
		t.Fatalf("expected alpha ticket to receive alpha dock.ui_guide frame")
	}
	// Different workspace -> blocked.
	betaTicket := streamTicket{zone: zone.Secure, workspace: "beta", dockSession: "dock-u-bob"}
	if got := s.workspaceStreamFrame(ctx, betaTicket, rawFrame); got != nil {
		t.Fatalf("beta ticket leaked alpha dock.ui_guide frame: %+v", got)
	}
	// Private dock session isolation within the same workspace.
	privFrame := map[string]any{
		"type":         "dock.ui_guide",
		"zone":         zone.Secure,
		"workspace_id": "alpha",
		"seat_id":      "seat-a",
		"session_id":   "dock-u-bob",
		"inquiry_id":   "inq-2",
		"request_id":   "req-2",
		"guide_seq":    1,
		"commands":     []app.UICommand{{Type: "navigate", Path: "/settings"}},
	}
	if got := s.workspaceStreamFrame(ctx, alphaTicket, privFrame); got != nil {
		t.Fatalf("alice ticket leaked bob private dock.ui_guide frame: %+v", got)
	}
	bobAlphaTicket := streamTicket{zone: zone.Secure, workspace: "alpha", dockSession: "dock-u-bob"}
	if got := s.workspaceStreamFrame(ctx, bobAlphaTicket, privFrame); got == nil {
		t.Fatalf("expected bob ticket to receive own private dock.ui_guide frame")
	}
}

func TestWorkspaceReleaseCIAndAdvancedCaseRoutes(t *testing.T) {
	t.Parallel()
	ctx := t.Context()
	st, err := jsonl.New(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	svc := app.NewService(st, nil)
	svc.WithWorkspaces(map[string]workspace.Workspace{
		"alpha": {ID: "alpha", Name: "Alpha", Connectors: []string{"gh-alpha"}},
		"beta":  {ID: "beta", Name: "Beta", Connectors: []string{"gh-beta"}},
	})
	s, err := NewServer(svc, st, Config{SessionToken: "mgr-tok", UserFile: filepath.Join(t.TempDir(), "users.json")})
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()

	cAlpha, err := svc.OpenCaseWithOptions(ctx, app.OpenCaseOptions{
		ID: "CASE-ALPHA-1", Goal: "alpha case", Zone: zone.Secure, WorkspaceID: "alpha", MaxMinutes: 10, MaxCostUSD: 1,
	})
	if err != nil {
		t.Fatal(err)
	}
	relAlpha := delivery.Release{
		WorkspaceID:  "alpha",
		Zone:         zone.Secure,
		ReleaseID:    "REL-ALPHA-1",
		Version:      "v1.0.0",
		Title:        "Alpha Release",
		TestSchedule: []delivery.TestMilestone{{MilestoneID: "check", Status: delivery.MilestonePending}},
		Deployment:   delivery.DeploymentPlan{RollbackRef: "v0.9.0", CandidateSHA: "abcdef1234", Environment: delivery.EnvStaging},
	}
	if _, err := svc.PlanRelease(ctx, relAlpha); err != nil {
		t.Fatal(err)
	}

	makeSession := func(sub string, roles map[string]string) string {
		t.Helper()
		g := userGrant{Issuer: localIssuer, Subject: sub, Role: "member", Scope: zone.Secure, WorkspaceRoles: roles}
		if err := s.users.update(g, false); err != nil {
			t.Fatal(err)
		}
		s.users.mu.Lock()
		tok, err := s.users.sessionLocked(ctx, g, time.Now().Add(time.Hour))
		s.users.mu.Unlock()
		if err != nil {
			t.Fatal(err)
		}
		return tok
	}
	opTok := makeSession("ws-operator", map[string]string{"alpha": "operator", "beta": "operator"})
	viewerTok := makeSession("ws-viewer", map[string]string{"alpha": "viewer"})

	doReq := func(tok, ws, method, path, body string) *httptest.ResponseRecorder {
		t.Helper()
		req := httptest.NewRequest(method, "https://localhost"+path, strings.NewReader(body))
		req.Header.Set("Origin", "https://localhost")
		req.Header.Set("X-Nerv-Workspace", ws)
		req.AddCookie(&http.Cookie{Name: "nerv_sso", Value: tok})
		w := httptest.NewRecorder()
		s.ServeHTTP(w, req)
		return w
	}

	// 1. GET /api/releases/ci works for both viewer and operator without 403.
	for _, tc := range []struct {
		name string
		tok  string
	}{
		{"viewer", viewerTok},
		{"operator", opTok},
	} {
		w := doReq(tc.tok, "alpha", http.MethodGet, "/api/releases/ci?zone=secure", "")
		if w.Code != http.StatusOK {
			t.Fatalf("GET /api/releases/ci (%s): want 200, got %d %s", tc.name, w.Code, w.Body.String())
		}
		var body map[string]any
		if err := json.Unmarshal(w.Body.Bytes(), &body); err != nil {
			t.Fatalf("GET /api/releases/ci (%s) invalid JSON: %v", tc.name, err)
		}
		if body["zone"] != "secure" {
			t.Fatalf("GET /api/releases/ci (%s): unexpected body %+v", tc.name, body)
		}
	}

	// 2. POST /api/releases/{releaseID}/docs:
	// viewer -> 403, cross-workspace operator -> 404, owning workspace operator -> reaches handler (not 403/404).
	if w := doReq(viewerTok, "alpha", http.MethodPost, "/api/releases/"+relAlpha.ReleaseID+"/docs", `{}`); w.Code != http.StatusForbidden {
		t.Fatalf("viewer POST /api/releases/{id}/docs: want 403, got %d %s", w.Code, w.Body.String())
	}
	if w := doReq(opTok, "beta", http.MethodPost, "/api/releases/"+relAlpha.ReleaseID+"/docs", `{}`); w.Code != http.StatusNotFound {
		t.Fatalf("cross-workspace POST /api/releases/{id}/docs: want 404, got %d %s", w.Code, w.Body.String())
	}
	if w := doReq(opTok, "alpha", http.MethodPost, "/api/releases/"+relAlpha.ReleaseID+"/docs", `{}`); w.Code == http.StatusForbidden || w.Code == http.StatusNotFound {
		t.Fatalf("alpha operator POST /api/releases/{id}/docs should reach handler, got %d %s", w.Code, w.Body.String())
	}

	// 3. Advanced case mutation endpoints:
	// viewer -> 403, cross-workspace operator -> 404, owning workspace operator -> reaches handler (not 403/404).
	caseEndpoints := []struct {
		suffix string
		body   string
	}{
		{"/docs", `{"provider":"obsidian","vault":"notes","file":"spec.md"}`},
		{"/retro", `{"provider":"obsidian"}`},
		{"/resolve-conflict", `{}`},
		{"/release-options", `{"target_release_id":"","auto_merge_on_verify":true}`},
		{"/pact/submit", `{"pact":{"pact_id":"PACT-1"}}`},
		{"/pact/ratify", `{}`},
	}
	for _, ep := range caseEndpoints {
		path := "/api/cases/" + cAlpha.ID + ep.suffix
		if w := doReq(viewerTok, "alpha", http.MethodPost, path, ep.body); w.Code != http.StatusForbidden {
			t.Fatalf("viewer POST %s: want 403, got %d %s", path, w.Code, w.Body.String())
		}
		if w := doReq(opTok, "beta", http.MethodPost, path, ep.body); w.Code != http.StatusNotFound {
			t.Fatalf("cross-workspace POST %s: want 404, got %d %s", path, w.Code, w.Body.String())
		}
		w := doReq(opTok, "alpha", http.MethodPost, path, ep.body)
		if w.Code == http.StatusForbidden && strings.Contains(w.Body.String(), "action unavailable for this workspace role") {
			t.Fatalf("alpha operator POST %s unexpectedly blocked by workspace role guard: %d %s", path, w.Code, w.Body.String())
		}
		if w.Code == http.StatusNotFound {
			t.Fatalf("alpha operator POST %s unexpectedly returned 404: %s", path, w.Body.String())
		}
	}
}

func TestWorkspaceDecisionSystemActionsAllowed(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	st, err := jsonl.New(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	svc := app.NewService(st, nil)
	svc.WithWorkspaces(map[string]workspace.Workspace{
		"alpha": {ID: "alpha", Name: "Alpha"},
		"beta":  {ID: "beta", Name: "Beta"},
	})
	c, err := svc.OpenCaseWithOptions(ctx, app.OpenCaseOptions{
		WorkspaceID: "alpha",
		ID:          "CASE-ABORT-WS",
		Goal:        "Budget tripped case",
		Zone:        zone.Secure,
		MaxMinutes:  30,
		MaxCostUSD:  1.0,
	})
	if err != nil {
		t.Fatal(err)
	}
	dec := caseflow.DecisionItem{
		DecisionID:       "dec_time_abort_ws",
		CaseID:           c.ID,
		Zone:             zone.Secure,
		RefID:            "autonomous_time",
		Kind:             caseflow.KindBudgetTripped,
		RiskTier:         "low",
		BlockingCase:     true,
		Headline:         "Time budget exhausted",
		BlockingImpact:   "Waiting for manager decision",
		TriedAndEvidence: []string{"Spent 30m / 30m"},
		Options:          []caseflow.DecisionOption{{OptionID: "extend_15m", Label: "Extend 15m"}},
		SystemActions:    []string{"defer", "abort_case"},
	}
	decBytes, err := json.Marshal(dec)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := st.AppendCase(ctx, c.ID, ledger.Event{
		Type:   ledger.DecisionRequested,
		CaseID: c.ID,
		Zone:   zone.Secure,
		Data:   decBytes,
	}); err != nil {
		t.Fatal(err)
	}
	s, err := NewServer(svc, st, Config{SessionToken: "mgr"})
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()

	call := func(ws, method, path, body string, want int) map[string]any {
		t.Helper()
		req := httptest.NewRequest(method, "https://localhost"+path, strings.NewReader(body))
		req.Header.Set("Origin", "https://localhost")
		req.Header.Set("X-Nerv-Token", "mgr")
		req.Header.Set("X-Nerv-Workspace", ws)
		w := httptest.NewRecorder()
		s.ServeHTTP(w, req)
		if w.Code != want {
			t.Fatalf("%s %s %s: want %d, got %d %s", ws, method, path, want, w.Code, w.Body.String())
		}
		var v map[string]any
		if err := json.Unmarshal(w.Body.Bytes(), &v); err != nil {
			t.Fatal(err)
		}
		return v
	}

	inbox := call("alpha", http.MethodGet, "/api/inbox", "", http.StatusOK)
	snap := inbox["snapshot_token"].(string)
	base := fmt.Sprintf(`"case_id":%q,"decision_id":%q,"snapshot_token":%q`, c.ID, dec.DecisionID, snap)

	// Disallowed option stays blocked in workspace mode.
	call("alpha", http.MethodPost, "/api/decisions/resolve", "{"+base+`,"option":"bogus_opt"}`, http.StatusForbidden)
	// Cross-workspace abort stays blocked.
	call("beta", http.MethodPost, "/api/decisions/resolve", "{"+base+`,"option":"abort_case"}`, http.StatusForbidden)
	// System action "defer" is allowed for the owning workspace.
	call("alpha", http.MethodPost, "/api/decisions/resolve", "{"+base+`,"option":"defer"}`, http.StatusOK)
	// System action "abort_case" is allowed and aborts/closes the case.
	inbox = call("alpha", http.MethodGet, "/api/inbox", "", http.StatusOK)
	snap = inbox["snapshot_token"].(string)
	base = fmt.Sprintf(`"case_id":%q,"decision_id":%q,"snapshot_token":%q`, c.ID, dec.DecisionID, snap)
	call("alpha", http.MethodPost, "/api/decisions/resolve", "{"+base+`,"option":"abort_case"}`, http.StatusOK)

	loaded, err := svc.LoadCase(ctx, c.ID)
	if err != nil {
		t.Fatal(err)
	}
	if !loaded.Aborted || loaded.State != caseflow.Closed {
		t.Fatalf("expected case aborted+closed, got aborted=%v state=%s", loaded.Aborted, loaded.State)
	}
}

func TestWorkspaceApprovalBriefUsesPinnedTargetsAndVisibleCases(t *testing.T) {
	t.Parallel()
	store, err := jsonl.New(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	s := Server{svc: app.NewService(store, nil)}
	rel := delivery.Release{ReleaseID: "REL", WorkspaceID: "alpha", Zone: zone.Secure, IncludedCases: []string{"one", "two", "missing"}, Deployment: delivery.DeploymentPlan{CandidateSHA: "new-head"}}
	cases := map[string]*caseflow.Case{"one": {ID: "one", WorkspaceID: "alpha", Zone: zone.Secure}, "two": {ID: "two", WorkspaceID: "beta", Zone: zone.Secure}}
	item := caseflow.DecisionItem{Kind: caseflow.KindDeployApprove, RefID: "REL", TargetSHA256: "cand:old", TriedAndEvidence: []string{"candidate_target: backend@123abc (artifact=test)"}}
	build := func() *inboxReleaseContextBrief {
		dc, _ := s.buildInboxDecisionContext(t.Context(), zone.Secure, "alpha", item, nil, map[string]delivery.Release{"REL": rel}, cases)
		return dc.Release
	}
	for _, structured := range []bool{false, true} {
		want := "123abc"
		if structured {
			want = "456def"
			item.CandidateTargets = []caseflow.ApprovalCandidate{{Repo: "backend", CommitSHA: want}}
		}
		b := build()
		if b == nil || b.CandidateSHA != "" || b.CandidateBinding != "cand:old" || len(b.CandidateTargets) != 1 || b.CandidateTargets[0].CommitSHA != want || len(b.IncludedCases) != 1 || b.IncludedCases[0].CaseID != "one" {
			t.Fatalf("brief=%+v", b)
		}
	}
	rel.WorkspaceID = "beta"
	if b := build(); b != nil {
		t.Fatalf("foreign release visible: %+v", b)
	}
}

func TestWorkspaceSchedulerAndRoutinesAccessControl(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	st, err := jsonl.New(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	svc := app.NewService(st, nil)
	ep := zone.EndpointProfile{Name: "ep-sec", Zone: zone.Secure, BaseURL: "http://127.0.0.1:11434/v1", ApprovedForSecure: true}
	svc.WithEndpoints([]zone.EndpointProfile{ep})
	if err := svc.ProvisionSeat(ctx, archetype.Seat{
		SeatID:            "alpha-seat",
		Zone:              zone.Secure,
		ArchetypeID:       archetype.BackendDev,
		Delegate:          "claude",
		EndpointProfile:   ep.Name,
		AllowedNamespaces: []string{"services/**"},
	}, ep); err != nil {
		t.Fatal(err)
	}
	if err := svc.ProvisionSeat(ctx, archetype.Seat{
		SeatID:            "beta-seat",
		Zone:              zone.Secure,
		ArchetypeID:       archetype.BackendDev,
		Delegate:          "claude",
		EndpointProfile:   ep.Name,
		AllowedNamespaces: []string{"services/**"},
	}, ep); err != nil {
		t.Fatal(err)
	}
	svc.WithWorkspaces(map[string]workspace.Workspace{
		"alpha": {ID: "alpha", Name: "Alpha", Seats: []string{"alpha-seat"}},
		"beta":  {ID: "beta", Name: "Beta", Seats: []string{"beta-seat"}},
	})

	userFile := filepath.Join(t.TempDir(), "users.json")
	srv, err := NewServer(svc, st, Config{
		SessionToken: "node-admin-sched-tok",
		OpenToken:    "open-sched-tok",
		UserFile:     userFile,
	})
	if err != nil {
		t.Fatal(err)
	}
	defer srv.Close()

	makeSession := func(sub string, roles map[string]string) string {
		t.Helper()
		g := userGrant{Issuer: localIssuer, Subject: sub, Role: "member", Scope: zone.Secure, WorkspaceRoles: roles}
		if err := srv.users.update(g, false); err != nil {
			t.Fatal(err)
		}
		srv.users.mu.Lock()
		tok, err := srv.users.sessionLocked(ctx, g, time.Now().Add(time.Hour))
		srv.users.mu.Unlock()
		if err != nil {
			t.Fatal(err)
		}
		return tok
	}

	viewerTok := makeSession("sched-viewer", map[string]string{"alpha": "viewer"})
	alphaOpTok := makeSession("sched-alpha-op", map[string]string{"alpha": "operator"})
	betaOpTok := makeSession("sched-beta-op", map[string]string{"beta": "operator"})

	doReq := func(tok, wsID, method, path, body string) *httptest.ResponseRecorder {
		req := httptest.NewRequest(method, "https://localhost"+path, strings.NewReader(body))
		req.Header.Set("Origin", "https://localhost")
		if wsID != "" {
			req.Header.Set("X-Nerv-Workspace", wsID)
		}
		req.AddCookie(&http.Cookie{Name: "nerv_sso", Value: tok})
		if body != "" {
			req.Header.Set("Content-Type", "application/json")
		}
		w := httptest.NewRecorder()
		srv.ServeHTTP(w, req)
		return w
	}

	// 1. GET /api/scheduler/routines: viewer & operator both allowed (200)
	if w := doReq(viewerTok, "alpha", http.MethodGet, "/api/scheduler/routines?zone=secure", ""); w.Code != http.StatusOK {
		t.Fatalf("viewer GET /api/scheduler/routines: want 200, got %d %s", w.Code, w.Body.String())
	}

	// 2. POST /api/scheduler/run: viewer -> 403, alpha operator -> reaches handler (not 403)
	if w := doReq(viewerTok, "alpha", http.MethodPost, "/api/scheduler/run", `{"job":"unknown-job"}`); w.Code != http.StatusForbidden {
		t.Fatalf("viewer POST /api/scheduler/run: want 403, got %d %s", w.Code, w.Body.String())
	}
	if w := doReq(alphaOpTok, "alpha", http.MethodPost, "/api/scheduler/run", `{"job":"unknown-job"}`); w.Code == http.StatusForbidden {
		t.Fatalf("alpha operator POST /api/scheduler/run should not be 403: got %d %s", w.Code, w.Body.String())
	}

	// 3. POST /api/scheduler/routines: viewer -> 403, foreign seat -> 403, alpha seat -> 201
	createBody := `{"seat_id":"alpha-seat","title":"Daily check","schedule":"24h","prompt":"Check status","enabled":true}`
	if w := doReq(viewerTok, "alpha", http.MethodPost, "/api/scheduler/routines", createBody); w.Code != http.StatusForbidden {
		t.Fatalf("viewer POST /api/scheduler/routines: want 403, got %d %s", w.Code, w.Body.String())
	}
	if w := doReq(alphaOpTok, "alpha", http.MethodPost, "/api/scheduler/routines", `{"seat_id":"beta-seat","title":"Cross WS","schedule":"24h","prompt":"No"}`); w.Code != http.StatusForbidden {
		t.Fatalf("cross-workspace seat POST /api/scheduler/routines: want 403, got %d %s", w.Code, w.Body.String())
	}
	wCreate := doReq(alphaOpTok, "alpha", http.MethodPost, "/api/scheduler/routines", createBody)
	if wCreate.Code != http.StatusCreated {
		t.Fatalf("alpha operator POST /api/scheduler/routines: want 201, got %d %s", wCreate.Code, wCreate.Body.String())
	}
	var created struct {
		Routine app.CompanionRoutine `json:"routine"`
	}
	if err := json.Unmarshal(wCreate.Body.Bytes(), &created); err != nil || created.Routine.ID == "" {
		t.Fatalf("invalid created routine response: %v %s", err, wCreate.Body.String())
	}
	rid := created.Routine.ID
	if created.Routine.WorkspaceID != "alpha" {
		t.Fatalf("expected created routine workspace_id=alpha, got %q", created.Routine.WorkspaceID)
	}

	// 4. PUT /api/scheduler/routines/{id} & POST .../run & DELETE:
	//    viewer -> 403, beta operator -> 404, alpha operator -> 200 (or non-403/404 for run)
	if w := doReq(viewerTok, "alpha", http.MethodPut, "/api/scheduler/routines/"+rid, `{"enabled":false}`); w.Code != http.StatusForbidden {
		t.Fatalf("viewer PUT routine: want 403, got %d %s", w.Code, w.Body.String())
	}
	if w := doReq(betaOpTok, "beta", http.MethodPut, "/api/scheduler/routines/"+rid, `{"enabled":false}`); w.Code != http.StatusNotFound {
		t.Fatalf("cross-workspace PUT routine: want 404, got %d %s", w.Code, w.Body.String())
	}
	if w := doReq(alphaOpTok, "alpha", http.MethodPut, "/api/scheduler/routines/"+rid, `{"enabled":false}`); w.Code != http.StatusOK {
		t.Fatalf("alpha operator PUT routine toggle: want 200, got %d %s", w.Code, w.Body.String())
	}
	if w := doReq(betaOpTok, "beta", http.MethodPost, "/api/scheduler/routines/"+rid+"/run", `{}`); w.Code != http.StatusNotFound {
		t.Fatalf("cross-workspace POST routine run: want 404, got %d %s", w.Code, w.Body.String())
	}
	if w := doReq(alphaOpTok, "alpha", http.MethodPost, "/api/scheduler/routines/"+rid+"/run", `{}`); w.Code == http.StatusForbidden || w.Code == http.StatusNotFound {
		t.Fatalf("alpha operator POST routine run should reach handler, got %d %s", w.Code, w.Body.String())
	}
	if w := doReq(betaOpTok, "beta", http.MethodDelete, "/api/scheduler/routines/"+rid, ""); w.Code != http.StatusNotFound {
		t.Fatalf("cross-workspace DELETE routine: want 404, got %d %s", w.Code, w.Body.String())
	}
	if w := doReq(alphaOpTok, "alpha", http.MethodDelete, "/api/scheduler/routines/"+rid, ""); w.Code != http.StatusOK {
		t.Fatalf("alpha operator DELETE routine: want 200, got %d %s", w.Code, w.Body.String())
	}
}

// TestWorkspaceRouteCoverageAudit enforces that every /api/* route registered in route_registry.go
// is declaratively bound to a WorkspaceHandler (for read/custom scopes), covered by case/release
// mux delegation, or explicitly classified as node-only.
func TestWorkspaceRouteCoverageAudit(t *testing.T) {
	t.Parallel()

	specs := HTTPRouteSpecs()
	apiCount := 0
	for _, spec := range specs {
		if !strings.HasPrefix(spec.Path, "/api/") {
			continue
		}
		apiCount++
		pattern := spec.Pattern()
		if !spec.WorkspaceScope.Valid() {
			t.Errorf("route %q has invalid WorkspaceScope %q", pattern, spec.WorkspaceScope)
			continue
		}
		switch spec.WorkspaceScope {
		case WorkspaceScopeNodeOnly:
			continue
		case WorkspaceScopeCaseMutation:
			if !isWorkspaceCaseMutationPattern(pattern) {
				t.Errorf("route %q declared WorkspaceScopeCaseMutation but isWorkspaceCaseMutationPattern returned false", pattern)
			}
		case WorkspaceScopeReleaseMutation:
			if !isWorkspaceReleaseMutationPattern(pattern) {
				t.Errorf("route %q declared WorkspaceScopeReleaseMutation but isWorkspaceReleaseMutationPattern returned false", pattern)
			}
		case WorkspaceScopeRead, WorkspaceScopeCustom:
			if !spec.MinWorkspaceRole.Valid() {
				t.Errorf("route %q declared WorkspaceScope=%q without valid MinWorkspaceRole (%q)", pattern, spec.WorkspaceScope, spec.MinWorkspaceRole)
			}
			// /api/logout is handled in serveWorkspace before workspace session resolution.
			if pattern == "POST /api/logout" {
				continue
			}
			// All read/custom workspace routes must bind a declarative WorkspaceHandler directly in route_registry.go.
			if spec.WorkspaceHandler == nil {
				t.Errorf("route %q declared WorkspaceScope=%q in route_registry.go without declarative WorkspaceHandler", pattern, spec.WorkspaceScope)
			}
		}
	}
	if apiCount == 0 {
		t.Fatalf("expected /api/* routes in HTTPRouteSpecs()")
	}
}

func TestWorkspaceScopedConfigGetAndSaveIsolation(t *testing.T) {
	t.Parallel()
	ctx := t.Context()
	st, err := jsonl.New(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	cfgPath := filepath.Join(t.TempDir(), "nerv.toml")
	repoDir := t.TempDir()
	ep := zone.EndpointProfile{Name: "local", Zone: zone.Secure, BaseURL: "http://127.0.0.1:11434/v1", ApprovedForSecure: true}
	svc := app.NewService(st, declass.New()).
		WithEndpoints([]zone.EndpointProfile{ep}).
		WithRepos(map[string]string{"repo-a": repoDir, "repo-b": repoDir})
	for _, sid := range []string{"seat-a", "seat-b"} {
		if err := svc.ProvisionSeat(ctx, archetype.Seat{
			SeatID: sid, Zone: zone.Secure, ArchetypeID: archetype.BackendDev, Delegate: "codex",
			EndpointProfile: ep.Name, AllowedNamespaces: []string{"services/**"},
		}, ep); err != nil {
			t.Fatal(err)
		}
	}
	wsMap := map[string]workspace.Workspace{
		"alpha": {ID: "alpha", Name: "Alpha Team", Description: "Initial alpha desc", Repositories: []string{"repo-a"}, Seats: []string{"seat-a"}},
		"beta":  {ID: "beta", Name: "Beta Team", Description: "Initial beta desc", Repositories: []string{"repo-b"}, Seats: []string{"seat-b"}},
	}
	svc.WithWorkspaces(wsMap)
	if err := config.SaveAtomic(cfgPath, &config.Config{
		Repos:      map[string]string{"repo-a": repoDir, "repo-b": repoDir},
		Workspaces: wsMap,
	}); err != nil {
		t.Fatal(err)
	}
	srv, err := NewServer(svc, st, Config{
		SessionToken: "node-admin-tok",
		ConfigPath:   cfgPath,
		UserFile:     filepath.Join(t.TempDir(), "users.json"),
	})
	if err != nil {
		t.Fatal(err)
	}
	defer srv.Close()

	// Create a workspace-scoped admin for alpha and a viewer for alpha.
	createUserCookie := func(subject, role string) *http.Cookie {
		t.Helper()
		g := userGrant{Issuer: localIssuer, Subject: subject, Role: "member", Scope: zone.Secure, WorkspaceRoles: map[string]string{"alpha": role}}
		if err := srv.users.update(g, false); err != nil {
			t.Fatalf("update user %s: %v", subject, err)
		}
		srv.users.mu.Lock()
		tok, err := srv.users.sessionLocked(ctx, g, time.Now().Add(time.Hour))
		srv.users.mu.Unlock()
		if err != nil {
			t.Fatalf("session %s: %v", subject, err)
		}
		return &http.Cookie{Name: "nerv_sso", Value: tok}
	}

	alphaAdminCookie := createUserCookie("alpha-admin", "admin")
	alphaViewerCookie := createUserCookie("alpha-viewer", "viewer")

	do := func(method, path, ws, body string, cookie *http.Cookie) *httptest.ResponseRecorder {
		req := httptest.NewRequest(method, "https://localhost"+path, strings.NewReader(body))
		req.Header.Set("Origin", "https://localhost")
		if ws != "" {
			req.Header.Set("X-Nerv-Workspace", ws)
		}
		if body != "" {
			req.Header.Set("Content-Type", "application/json")
		}
		req.AddCookie(cookie)
		w := httptest.NewRecorder()
		srv.ServeHTTP(w, req)
		return w
	}

	// 1. Workspace admin GET /api/workspace/config returns only alpha + available repos/seats.
	getW := do(http.MethodGet, "/api/workspace/config", "alpha", "", alphaAdminCookie)
	if getW.Code != http.StatusOK {
		t.Fatalf("alpha admin GET /api/workspace/config = %d (%s), want 200", getW.Code, getW.Body.String())
	}
	var cfgResp struct {
		Workspaces        []workspace.Workspace     `json:"workspaces"`
		WorkspaceContexts map[string]map[string]any `json:"workspace_contexts"`
		Repositories      []string                  `json:"repositories"`
		Seats             map[string]any            `json:"seats"`
	}
	if err := json.Unmarshal(getW.Body.Bytes(), &cfgResp); err != nil {
		t.Fatalf("decode config resp: %v", err)
	}
	if len(cfgResp.Workspaces) != 1 || cfgResp.Workspaces[0].ID != "alpha" || cfgResp.Workspaces[0].Name != "Alpha Team" {
		t.Fatalf("unexpected workspaces payload: %+v", cfgResp.Workspaces)
	}
	if cfgResp.WorkspaceContexts["alpha"]["description"] != "Initial alpha desc" {
		t.Fatalf("unexpected workspace_contexts: %+v", cfgResp.WorkspaceContexts)
	}
	if len(cfgResp.Repositories) != 2 || len(cfgResp.Seats) != 2 {
		t.Fatalf("expected 2 repos and 2 seats, got repos=%v seats=%v", cfgResp.Repositories, cfgResp.Seats)
	}

	// 2. Workspace admin PUT /api/workspaces succeeds for own workspace alpha.
	putOwn := do(http.MethodPut, "/api/workspaces", "alpha",
		`{"workspace_id":"alpha","name":"Alpha Renamed","description":"Updated desc","repositories":["repo-a","repo-b"],"seats":["seat-a","seat-b"],"connectors":[]}`,
		alphaAdminCookie)
	if putOwn.Code != http.StatusOK {
		t.Fatalf("alpha admin PUT /api/workspaces (own) = %d (%s), want 200", putOwn.Code, putOwn.Body.String())
	}
	updated, ok := svc.Workspace("alpha")
	if !ok || updated.Name != "Alpha Renamed" || updated.Description != "Updated desc" || len(updated.Seats) != 2 {
		t.Fatalf("expected alpha updated, got %+v", updated)
	}

	// 3. Workspace admin PUT /api/workspaces targeting another workspace (beta) is rejected with 403.
	putOther := do(http.MethodPut, "/api/workspaces", "alpha",
		`{"workspace_id":"beta","name":"Hijacked","description":"nope","repositories":["repo-b"],"seats":["seat-b"]}`,
		alphaAdminCookie)
	if putOther.Code != http.StatusForbidden {
		t.Fatalf("alpha admin PUT /api/workspaces (beta) = %d (%s), want 403", putOther.Code, putOther.Body.String())
	}

	// 4. Workspace viewer is blocked (403) from both GET /api/workspace/config and PUT /api/workspaces.
	if w := do(http.MethodGet, "/api/workspace/config", "alpha", "", alphaViewerCookie); w.Code != http.StatusForbidden {
		t.Fatalf("alpha viewer GET /api/workspace/config = %d, want 403", w.Code)
	}
	if w := do(http.MethodPut, "/api/workspaces", "alpha",
		`{"workspace_id":"alpha","name":"Nope","repositories":["repo-a"],"seats":["seat-a"]}`,
		alphaViewerCookie); w.Code != http.StatusForbidden {
		t.Fatalf("alpha viewer PUT /api/workspaces = %d, want 403", w.Code)
	}

	// 5. CASE-NERV-533: workspace GET /api/settings includes scheduler_status and role-scoped can_manage_workspace_scheduler.
	adminSettingsW := do(http.MethodGet, "/api/settings", "alpha", "", alphaAdminCookie)
	if adminSettingsW.Code != http.StatusOK {
		t.Fatalf("alpha admin GET /api/settings = %d (%s), want 200", adminSettingsW.Code, adminSettingsW.Body.String())
	}
	var adminSettings map[string]any
	if err := json.Unmarshal(adminSettingsW.Body.Bytes(), &adminSettings); err != nil {
		t.Fatalf("decode admin settings: %v", err)
	}
	if _, hasSched := adminSettings["scheduler_status"]; !hasSched {
		t.Fatalf("expected scheduler_status in workspace /api/settings, got %+v", adminSettings)
	}
	if canRun, _ := adminSettings["can_manage_workspace_scheduler"].(bool); !canRun {
		t.Fatalf("expected can_manage_workspace_scheduler=true for alpha admin, got %+v", adminSettings)
	}

	viewerSettingsW := do(http.MethodGet, "/api/settings", "alpha", "", alphaViewerCookie)
	if viewerSettingsW.Code != http.StatusOK {
		t.Fatalf("alpha viewer GET /api/settings = %d (%s), want 200", viewerSettingsW.Code, viewerSettingsW.Body.String())
	}
	var viewerSettings map[string]any
	if err := json.Unmarshal(viewerSettingsW.Body.Bytes(), &viewerSettings); err != nil {
		t.Fatalf("decode viewer settings: %v", err)
	}
	if _, hasSched := viewerSettings["scheduler_status"]; !hasSched {
		t.Fatalf("expected scheduler_status in viewer workspace /api/settings, got %+v", viewerSettings)
	}
	if canRun, _ := viewerSettings["can_manage_workspace_scheduler"].(bool); canRun {
		t.Fatalf("expected can_manage_workspace_scheduler=false for alpha viewer, got %+v", viewerSettings)
	}
}

func TestWorkspaceVerificationSeats(t *testing.T) {
	t.Parallel()
	st, err := jsonl.New(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(t.TempDir(), "nerv.toml")
	ws := workspace.Workspace{ID: "alpha", Name: "Alpha", Seats: []string{"qa", "open-qa", "unconfigured"}, Repositories: []string{"api"}}
	target := delivery.Project{ProjectID: "api-staging", Zone: zone.Secure, WorkspaceID: ws.ID, RepoID: "api"}
	cfg := &config.Config{Repos: map[string]string{"api": t.TempDir()}, Workspaces: map[string]workspace.Workspace{ws.ID: ws}, Projects: map[string]delivery.Project{target.ProjectID: target}}
	if err := config.SaveAtomic(path, cfg); err != nil {
		t.Fatal(err)
	}
	svc := app.NewService(st, nil).WithProjects(cfg.Projects)
	svc.WithWorkspaces(cfg.Workspaces)
	for _, id := range []string{"qa", "open-qa", "outside", "unconfigured"} {
		z := zone.Secure
		if id == "open-qa" {
			z = zone.Open
		}
		seat := archetype.Seat{SeatID: id, Zone: z, Delegate: "codex"}
		if id == "unconfigured" {
			seat.Delegate = ""
		}
		data, _ := json.Marshal(seat)
		if _, err := st.AppendGlobal(t.Context(), z, ledger.Event{Type: ledger.SeatProvisioned, Zone: z, Actor: ledger.Actor{Kind: "manager", ID: "test"}, Data: data}); err != nil {
			t.Fatal(err)
		}
	}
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

	body := `{"project_id":"api-staging","repo_id":"api","name":"Stage","milestones":[{"milestone_id":"verify","mode":"agent_auto","title":"Verify","checklist":["test"],"owner_seat":"qa"}]}`
	for _, id := range []string{"open-qa", "outside", "unconfigured"} {
		request("PUT", "/api/projects/api-staging", strings.Replace(body, `"qa"`, `"`+id+`"`, 1), 400)
	}
	request("PUT", "/api/projects/api-staging", body, 200)
	var res struct {
		Seats    []archetype.Seat   `json:"verification_seats"`
		Projects []delivery.Project `json:"projects"`
	}
	if err := json.Unmarshal([]byte(request("GET", "/api/releases", "", 200)), &res); err != nil {
		t.Fatal(err)
	}
	if len(res.Seats) != 1 || res.Seats[0].SeatID != "qa" || len(res.Projects) != 1 || len(res.Projects[0].Milestones) != 1 || res.Projects[0].Milestones[0].OwnerSeat != "qa" {
		t.Fatal(res)
	}
}
