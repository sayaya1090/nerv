package web

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/sayaya1090/nerv/internal/adapter/store/jsonl"
	"github.com/sayaya1090/nerv/internal/app"
	"github.com/sayaya1090/nerv/internal/core/delivery"
	"github.com/sayaya1090/nerv/internal/core/workspace"
	"github.com/sayaya1090/nerv/internal/core/zone"
)

func TestReleaseIssueValidation(t *testing.T) {
	ctx := t.Context()
	st, err := jsonl.New(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	svc := app.NewService(st, nil).WithDeploymentTier("hybrid-zones")
	svc.WithWorkspaces(map[string]workspace.Workspace{
		"alpha": {ID: "alpha", Name: "Alpha", Repositories: []string{"widget"}},
		"beta":  {ID: "beta", Name: "Beta"},
	})
	svc.WithProjects(map[string]delivery.Project{"build": {ProjectID: "build", Name: "build", WorkspaceID: "alpha", RepoID: "widget", Zone: zone.Secure, DefaultBranch: "main", DefaultEnvironment: delivery.EnvStaging, BackMergeSettings: delivery.BackMergeSettings{PRUsage: "allowed", BackMergeMode: "disabled"}, Milestones: []delivery.ProjectMilestoneSpec{{MilestoneID: "test", Title: "test"}}}})
	s, err := NewServer(svc, st, Config{SessionToken: "test-token", UserFile: filepath.Join(t.TempDir(), "users.json")})
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	session := func(role string) string {
		g := userGrant{Issuer: localIssuer, Subject: "release-" + role, Role: "member", Scope: zone.Secure, WorkspaceRoles: map[string]string{"alpha": role}}
		if err := s.users.update(g, false); err != nil {
			t.Fatal(err)
		}
		s.users.mu.Lock()
		defer s.users.mu.Unlock()
		token, err := s.users.sessionLocked(ctx, g, time.Now().Add(time.Hour))
		if err != nil {
			t.Fatal(err)
		}
		return token
	}
	admin, viewer := session("admin"), session("viewer")
	newCase := func(ws string) string {
		c, err := svc.OpenCaseWithOptions(ctx, app.OpenCaseOptions{WorkspaceID: ws, Goal: "release issue", MaxMinutes: 10, MaxCostUSD: 1, Zone: zone.Secure, AutoGenerateID: true})
		if err != nil {
			t.Fatal(err)
		}
		return c.ID
	}
	linked, foreign := newCase("alpha"), newCase("beta")
	issue := func(id, ws, active string, z zone.Zone) delivery.Issue {
		i := delivery.Issue{IssueID: id, WorkspaceID: ws, ActiveCaseID: active, Zone: z, Title: "private details", Severity: delivery.SeverityMedium, Status: delivery.IssueOpen}
		if err := svc.OpenIssue(ctx, i); err != nil {
			t.Fatal(err)
		}
		return i
	}
	pending := issue("ISS-A", "alpha", "", zone.Secure)
	proposal, decision, err := svc.ProposeCaseForIssuesInWorkspace(ctx, []string{pending.IssueID}, "alpha")
	if err != nil {
		t.Fatal(err)
	}
	proposed := proposal.ID
	issue("ISS-B", "alpha", "", zone.Secure)
	issue("ISS-OK", "alpha", linked, zone.Secure)
	issue("ISS-OTHER", "beta", "", zone.Secure)
	issue("ISS-OPEN", "alpha", "", zone.Open)
	issue("ISS-WRONG", "alpha", foreign, zone.Secure)
	issue("ISS-HIDDEN", "beta", linked, zone.Secure)
	issue("ISS-NOSCOPE", "", "", zone.Secure)
	inferred := issue("ISS-REPO", "", "", zone.Secure)
	inferred.SourceRepo = "example/widget"
	if err := svc.UpdateIssue(ctx, inferred); err != nil {
		t.Fatal(err)
	}
	call := func(token, method, path, body string, want int) string {
		t.Helper()
		r := httptest.NewRequest(method, "https://localhost"+path, strings.NewReader(body))
		r.Header.Set("Origin", "https://localhost")
		r.Header.Set("X-Nerv-Workspace", "alpha")
		r.AddCookie(&http.Cookie{Name: "nerv_sso", Value: token})
		w := httptest.NewRecorder()
		s.ServeHTTP(w, r)
		if w.Code != want {
			t.Fatalf("%s %s: got %d, want %d: %s", method, path, w.Code, want, w.Body.String())
		}
		return w.Body.String()
	}
	const check = "/api/releases/validate-issues"
	const create = "/api/releases"
	const edit = create + "/REL-1341"
	const draft = `{"project_id":"build","issues_csv":"ISS-A, ISS-OK"}`
	plan := `{"release_id":"REL-1341","title":"draft","version":"1","project_id":"build","cases_csv":"` + proposed + `","issues_csv":"ISS-A,ISS-OK","rollback_ref":"v0","auto_merge_prs":false,"test_schedule":[{"milestone_id":"test","title":"test","stage_id":"build"}]}`
	call(viewer, "POST", check, draft, 403)
	call(admin, "POST", check+"?zone=open", draft, 403)
	call(session("operator"), "POST", check, `{"issues_csv":"ISS-OK"}`, 200)
	unlinked := func(body, ids string) {
		t.Helper()
		var got struct {
			Code string
			IDs  []string `json:"issue_ids"`
		}
		if json.Unmarshal([]byte(body), &got) != nil || got.Code != "release_issue_unlinked" || strings.Join(got.IDs, ",") != ids || strings.Contains(body, "private details") {
			t.Fatal(body)
		}
	}
	unlinked(call(admin, "POST", check, `{"included_issues":["ISS-A","ISS-OK","ISS-B","ISS-A"]}`, 400), "ISS-A,ISS-B")
	unlinked(call(admin, "POST", check, `{"issues_csv":"ISS-REPO"}`, 400), "ISS-REPO")
	unavailable := call(admin, "POST", check, `{"issues_csv":"absent"}`, 400)
	if !strings.Contains(unavailable, "release_issue_unavailable") || strings.Contains(unavailable, "absent") {
		t.Fatal(unavailable)
	}
	for _, id := range []string{"ISS-OPEN", "ISS-WRONG", "ISS-OTHER", "ISS-HIDDEN", "ISS-NOSCOPE", "absent"} {
		if got := call(admin, "POST", check, `{"issues_csv":"ISS-A,`+id+`"}`, 400); got != unavailable {
			t.Fatal(got)
		}
		if got := call(admin, "POST", create, strings.Replace(plan, "ISS-OK", id, 1), 400); got != unavailable {
			t.Fatal(got)
		}
	}
	unlinked(call(admin, "POST", create, plan, 400), "ISS-A")
	if rels, err := svc.ListReleases(ctx, zone.Secure); err != nil || len(rels) != 0 {
		t.Fatal(rels, err)
	}
	setLink := func(id string) {
		pending.ActiveCaseID = id
		if err := svc.UpdateIssue(ctx, pending); err != nil {
			t.Fatal(err)
		}
	}
	if err := svc.ResolveDecisionVerified(ctx, proposed, decision.DecisionID, "admit_case", "", "web"); err != nil {
		t.Fatal(err)
	}
	call(admin, "POST", check, draft, 200)
	setLink("")
	unlinked(call(admin, "POST", create, plan, 400), "ISS-A")
	setLink(proposed)
	call(admin, "POST", check, draft, 200)
	call(admin, "POST", create, plan, 201)
	setLink("")
	unlinked(call(admin, "PATCH", edit, `{"title":"changed","issues_csv":"ISS-A"}`, 400), "ISS-A")
	if got := call(admin, "PATCH", edit, `{"issues_csv":"ISS-OTHER"}`, 400); got != unavailable {
		t.Fatal(got)
	}
	if rels, err := svc.ListReleases(ctx, zone.Secure); err != nil || rels["REL-1341"].Title != "draft" {
		t.Fatal(rels, err)
	}
	setLink(proposed)
	call(admin, "PATCH", edit, `{"title":"changed","issues_csv":"ISS-A"}`, 200)
	setLink("")
	call(admin, "PATCH", edit, `{"issues_csv":""}`, 200)
}
