package web_test

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/sayaya1090/nerv/internal/adapter/store/jsonl"
	"github.com/sayaya1090/nerv/internal/adapter/web"
	"github.com/sayaya1090/nerv/internal/app"
	"github.com/sayaya1090/nerv/internal/core/delivery"
	"github.com/sayaya1090/nerv/internal/core/ledger"
	"github.com/sayaya1090/nerv/internal/core/zone"
)

func TestAgentWaiverHTTP(t *testing.T) {
	for _, status := range []delivery.MilestoneStatus{delivery.MilestoneBlocked, delivery.MilestoneFailed} {
		t.Run(string(status), func(t *testing.T) { testAgentWaiverHTTP(t, status) })
	}
}

func testAgentWaiverHTTP(t *testing.T, initial delivery.MilestoneStatus) {
	ctx := t.Context()
	dir := t.TempDir()
	st, err := jsonl.New(dir)
	if err != nil {
		t.Fatal(err)
	}
	svc := app.NewService(st, nil)
	const id, ms = "REL-WAIVER", "out-of-band-deploy"
	rel := delivery.Release{ReleaseID: id, Version: "v1.0.0", Title: "Waiver test", Zone: zone.Secure, State: delivery.ReleaseTesting,
		Deployment:   delivery.DeploymentPlan{Environment: delivery.EnvProduction, CandidateSHA: strings.Repeat("b", 40)},
		TestSchedule: []delivery.TestMilestone{{MilestoneID: ms, Title: "Independent deployment", Mode: delivery.MilestoneModeAgentAuto, Status: initial}}}
	rel.TestSchedule = append(rel.TestSchedule, delivery.TestMilestone{MilestoneID: "other", Title: "Other", Status: delivery.MilestoneFailed})
	raw, err := json.Marshal(rel)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := st.AppendGlobal(ctx, zone.Secure, ledger.Event{Type: ledger.ReleasePlanned, Zone: zone.Secure, Data: raw}); err != nil {
		t.Fatal(err)
	}
	srv, err := web.NewServer(svc, st, web.Config{SessionToken: "test-manager"})
	if err != nil {
		t.Fatal(err)
	}
	call := func(method, path, body string, want int) *httptest.ResponseRecorder {
		req := httptest.NewRequest(method, "http://127.0.0.1"+path, strings.NewReader(body))
		req.Header.Set("X-Nerv-Token", "test-manager")
		req.Header.Set("Content-Type", "application/json")
		w := httptest.NewRecorder()
		srv.ServeHTTP(w, req)
		if w.Code != want {
			t.Fatalf("%s %s: %d want %d", method, path, w.Code, want)
		}
		if want == 403 && !strings.Contains(w.Body.String(), "approve_waive") {
			t.Fatalf("wrong rejection: %s", w.Body.String())
		}
		return w
	}
	read := func(wantApproval string) delivery.TestMilestone {
		w := call("GET", "/api/releases?zone=secure&async=1", "", 200)
		var data struct {
			Releases []struct {
				Release  delivery.Release  `json:"release"`
				Approved map[string]string `json:"approved_waive_decisions"`
			} `json:"releases"`
		}
		if err := json.Unmarshal(w.Body.Bytes(), &data); err != nil || len(data.Releases) != 1 {
			t.Fatalf("GET: %v %.160s", err, w.Body.String())
		}
		if got := data.Releases[0].Approved[ms]; got != wantApproval {
			t.Fatalf("approved_waive_decisions[%s] = %q, want %q", ms, got, wantApproval)
		}
		return data.Releases[0].Release.TestSchedule[0]
	}
	const path = "/api/releases/" + id + "/milestones/" + ms
	if m := read(""); m.Status != initial {
		t.Fatal("unexpected initial gate")
	}
	call(http.MethodPost, path, `{"status":"waived","waive_decision_id":"dec_missing","add_comment":"reviewed outage"}`, 403)
	requested := call("POST", "/api/releases/"+id+"/request-waive", `{"milestone_id":"out-of-band-deploy","reason":"reviewed"}`, 200)
	var receipt struct {
		Requested bool   `json:"requested"`
		Decision  string `json:"decision_id"`
		Release   string `json:"release_id"`
		Milestone string `json:"milestone_id"`
	}
	if err := json.Unmarshal(requested.Body.Bytes(), &receipt); err != nil || !receipt.Requested || receipt.Decision == "" || receipt.Release != id || receipt.Milestone != ms {
		t.Fatal("invalid waiver request receipt")
	}
	dec := receipt.Decision
	body := `{"status":"waived","waive_decision_id":"` + dec + `","add_comment":"  reviewed outage  "}`
	if m := read(""); m.Status != initial {
		t.Fatal("request closed gate")
	}
	var inbox struct {
		Snapshot string `json:"snapshot_token"`
		Items    []struct {
			Decision string `json:"decision_id"`
			Ref      string `json:"ref_id"`
		} `json:"items"`
	}
	if err := json.Unmarshal(call("GET", "/api/inbox?zone=secure", "", 200).Body.Bytes(), &inbox); err != nil || inbox.Snapshot == "" {
		t.Fatal("missing inbox snapshot")
	}
	if len(inbox.Items) != 1 || inbox.Items[0].Decision != dec || inbox.Items[0].Ref != id+":"+ms {
		t.Fatal("inbox target differs from request")
	}
	var evidence struct {
		Token string `json:"evidence_token"`
	}
	if err := json.Unmarshal(call("POST", "/api/decisions/evidence", `{"decision_id":"`+dec+`"}`, 200).Body.Bytes(), &evidence); err != nil || evidence.Token == "" {
		t.Fatal("missing evidence receipt")
	}
	payload, _ := json.Marshal(map[string]string{"decision_id": dec, "option": "approve_waive", "snapshot_token": inbox.Snapshot, "evidence_token": evidence.Token})
	resolved := call("POST", "/api/decisions/resolve", string(payload), 200)
	var result struct {
		Resolved bool   `json:"resolved"`
		Decision string `json:"decision_id"`
	}
	if err := json.Unmarshal(resolved.Body.Bytes(), &result); err != nil || !result.Resolved || result.Decision != dec {
		t.Fatal("missing resolution receipt")
	}
	if m := read(dec); m.Status != initial || m.WaiveDecisionID != "" {
		t.Fatal("approval alone changed the gate")
	}
	t.Logf("request-waive 200 → inbox target matched → resolve 200 → approved_waive_decisions matched, status=%s", initial)
	call(http.MethodPost, path, strings.Replace(body, dec, "dec_other", 1), 403)
	call(http.MethodPost, "/api/releases/"+id+"/milestones/other", body, 403)
	if m := read(dec); m.Status != initial || len(m.Comments) > 0 {
		t.Fatal("rejected waiver changed gate")
	}
	call(http.MethodPost, path, body, 200)
	call(http.MethodPost, path, body, 409)
	if m := read(""); m.Status != delivery.MilestoneWaived || m.WaiveDecisionID != dec || m.CompletionReason != "reviewed outage" || m.CompletionKind != "waived" || len(m.Comments) != 1 {
		t.Fatal("waiver status, reason, decision or comment count mismatch")
	}
	t.Log("wrong decision/target 403 → apply 200 → duplicate 409 → GET waived, reason matched, comments=1, approval consumed")
}

func TestPublicationScopeHTTP(t *testing.T) {
	ctx := t.Context()
	st, err := jsonl.New(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	svc := app.NewService(st, nil)
	sha := strings.Repeat("b", 40)
	checks := []delivery.ChecklistItem{}
	for _, id := range []string{"chk-1", "chk-2", "chk-3"} {
		checks = append(checks, delivery.ChecklistItem{ID: id, Checked: true, CheckedBy: "qa", CheckedAt: "before"})
	}
	rel := delivery.Release{ReleaseID: "REL-SCOPE", Version: "v1.0.0", Title: "scope", Zone: zone.Secure, State: delivery.ReleaseTesting, Deployment: delivery.DeploymentPlan{Environment: delivery.EnvProduction, CandidateSHA: sha},
		TestSchedule: []delivery.TestMilestone{{MilestoneID: "out-of-band-deploy", Title: "Independent", Mode: delivery.MilestoneModeAgentAuto, Status: delivery.MilestoneBlocked, Checklist: checks}}}
	raw, _ := json.Marshal(rel)
	if _, err = st.AppendGlobal(ctx, zone.Secure, ledger.Event{Type: ledger.ReleasePlanned, Zone: zone.Secure, Data: raw}); err != nil {
		t.Fatal(err)
	}
	srv, err := web.NewServer(svc, st, web.Config{SessionToken: "test-manager"})
	if err != nil {
		t.Fatal(err)
	}
	a := app.PublicationApproval{Kind: "offline_call", Reason: "isolated", CandidateSHA: sha, WorkflowSHA256: strings.Repeat("a", 64), PublishSHA256: strings.Repeat("c", 64)}
	post := func(want int) {
		data, _ := json.Marshal(map[string]any{"publication_scope": a})
		req := httptest.NewRequest("POST", "http://127.0.0.1/api/releases/REL-SCOPE/milestones/out-of-band-deploy", strings.NewReader(string(data)))
		req.Header.Set("X-Nerv-Token", "test-manager")
		req.Header.Set("Content-Type", "application/json")
		w := httptest.NewRecorder()
		srv.ServeHTTP(w, req)
		if w.Code != want {
			t.Fatalf("status %d: %.300s", w.Code, w.Body.String())
		}
	}
	post(200)
	post(400)
	a = app.PublicationApproval{Kind: "pages", CandidateSHA: sha, Reason: "restore"}
	post(200)
	rels, err := svc.ListReleases(ctx, zone.Secure)
	if err != nil {
		t.Fatal(err)
	}
	m := rels[rel.ReleaseID].TestSchedule[0]
	if m.PublicationScope.Kind != "pages" || m.Checklist[0] != checks[0] || m.Checklist[1] != checks[1] || m.Checklist[2].Checked || len(m.Comments) != 2 || !strings.Contains(m.Comments[0].Text, "before") {
		t.Fatalf("lost history: %+v", m)
	}
}

func TestRecoveryPolicyChangeRequiresManagerAndNewVerification(t *testing.T) {
	st, err := jsonl.New(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	svc := app.NewService(st, nil)
	sha := strings.Repeat("a", 40)
	stage := delivery.Project{ProjectID: "orders-live", RepoID: "orders", Zone: zone.Secure, Milestones: []delivery.ProjectMilestoneSpec{{
		MilestoneID: delivery.IndependentDeploymentID, Mode: delivery.MilestoneModeAgentAuto, TestKind: delivery.RecoveryOnly, Checklist: []string{"Restore", "Access"},
	}}}
	old := delivery.TestMilestone{MilestoneID: delivery.IndependentDeploymentID, StageID: stage.ProjectID, Mode: delivery.MilestoneModeAgentAuto, Status: delivery.MilestoneBlocked,
		VerificationCaseID: "CASE-OLD", VerificationHold: &delivery.VerificationHold{Reason: "old"}, DeploymentProof: &delivery.DeploymentProof{CandidateSHA: sha, DrillRunID: "old"},
		Comments: []delivery.MilestoneComment{{ID: "old", Text: "original"}}, Checklist: []delivery.ChecklistItem{{ID: "chk-1", Checked: true}, {ID: "chk-2", Checked: true}, {ID: "chk-3"}}}
	rel := delivery.Release{ReleaseID: "REL-POLICY", Zone: zone.Secure, State: delivery.ReleaseTesting, ProjectID: stage.ProjectID, TargetRepoID: stage.RepoID, TestSchedule: []delivery.TestMilestone{old}, Deployment: delivery.DeploymentPlan{CandidateSHA: sha, DeployDecisionID: "old"}}
	raw, _ := json.Marshal(rel)
	if _, err = st.AppendGlobal(t.Context(), zone.Secure, ledger.Event{Type: ledger.ReleasePlanned, Zone: zone.Secure, Data: raw}); err != nil {
		t.Fatal(err)
	}
	srv, err := web.NewServer(svc, st, web.Config{SessionToken: "manager", OpenToken: "viewer"})
	if err != nil {
		t.Fatal(err)
	}
	defer srv.Close()
	post := func(token, candidate, reason string, want int) {
		t.Helper()
		body, _ := json.Marshal(map[string]any{"publication_scope": app.PublicationApproval{Kind: delivery.RecoveryOnly, Reason: reason, CandidateSHA: candidate}})
		req := httptest.NewRequest("POST", "http://127.0.0.1/api/releases/REL-POLICY/milestones/out-of-band-deploy", strings.NewReader(string(body)))
		req.Header.Set("X-Nerv-Token", token)
		req.Header.Set("Content-Type", "application/json")
		w := httptest.NewRecorder()
		srv.ServeHTTP(w, req)
		if w.Code != want {
			t.Fatalf("status %d: %.300s", w.Code, w.Body.String())
		}
	}
	post("manager", sha, "change", 400)
	svc.WithProjects(map[string]delivery.Project{stage.ProjectID: stage})
	post("viewer", sha, "change", 403)
	post("manager", strings.Repeat("b", 40), "change", 400)
	post("manager", sha, "", 400)
	read := func() delivery.Release {
		r, err := svc.ListReleases(t.Context(), zone.Secure)
		if err != nil {
			t.Fatal(err)
		}
		return r[rel.ReleaseID]
	}
	if r := read(); r.TestSchedule[0].RecoveryOnly || r.TestSchedule[0].VerificationCaseID != "CASE-OLD" || r.Deployment.DeployDecisionID != "old" {
		t.Fatal(r)
	}
	post("manager", sha, "change", 200)
	post("manager", sha, "change", 409)
	r := read()
	m := r.TestSchedule[0]
	if !m.RecoveryOnly || m.Status != delivery.MilestonePending || m.VerificationCaseID != "" || m.VerificationHold != nil || m.DeploymentProof != nil || r.Deployment.DeployDecisionID != "" || len(m.Checklist) != 2 || m.Checklist[0].Checked || m.Checklist[1].Checked || m.Comments[0].Text != "original" || !strings.Contains(m.Comments[len(m.Comments)-1].Text, "change") {
		t.Fatal(m)
	}
}
