package connector

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/sayaya1090/nerv/internal/adapter/config"
	"github.com/sayaya1090/nerv/internal/core/delivery"
	"github.com/sayaya1090/nerv/internal/core/zone"
)

func TestBackMergePolicyPreflight(t *testing.T) {
	p := delivery.BackMergePolicy{Repo: "example/widget", Connector: "gh", Base: "develop", Branch: "ship/v2", BackMergeSettings: delivery.BackMergeSettings{BackMergeMode: "actions", PRUsage: "allowed", BackMergeWorkflow: "sync.yml", BackMergeCI: "verify.yml", BackMergeCheck: "quality-check", BackMergeMethod: "merge"}}
	replies := map[string]string{
		"/pulls":                           "[]",
		"":                                 `{"full_name":"example/widget","allow_merge_commit":true,"permissions":{"push":true}}`,
		"/branches/develop":                `{"name":"develop","protected":true,"protection":{"required_status_checks":{"contexts":["quality-check"]}}}`,
		"/actions/workflows":               `{"total_count":2,"workflows":[{"path":".github/workflows/sync.yml","state":"active"},{"path":".github/workflows/verify.yml","state":"active"}]}`,
		"/environments/back-merge/secrets": `{"total_count":1,"secrets":[{"name":"BACK_MERGE_TOKEN"}]}`,
	}
	value := `{"repo":"example/widget","base":"develop","branch_prefix":"ship/","workflow":"sync.yml","ci_workflow":"verify.yml","required_check":"quality-check","merge_method":"merge"}`
	vars, _ := json.Marshal(map[string]any{"total_count": 1, "variables": []map[string]string{{"name": "NERV_BACK_MERGE_POLICY", "value": value}}})
	replies["/actions/variables"] = string(vars)
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != "GET" || !strings.HasPrefix(r.URL.Path, "/repos/example/widget") {
			t.Error(r.Method, r.URL.Path)
		}
		data, ok := replies[strings.TrimPrefix(r.URL.Path, "/repos/example/widget")]
		if !ok {
			http.Error(w, "private response", 403)
			return
		}
		w.Write([]byte(data))
	}))
	defer server.Close()
	g, err := NewGitHubConnector(config.IntegrationProfile{Name: "gh", Repo: p.Repo, APIBaseURL: server.URL, Zone: zone.Secure, AllowOutboundPush: true}, true)
	if err != nil {
		t.Fatal(err)
	}
	check := func(want string) {
		t.Helper()
		e := g.CheckBackMergePolicy(t.Context(), p)
		if want == "" && e != nil || want != "" && (e == nil || !strings.Contains(e.Error(), want) || strings.Contains(e.Error(), "private response")) {
			t.Fatal(e, want)
		}
	}
	check("")
	p.Branch = "other/v2"
	check("일치")
	p.Branch = "ship/v2"
	p.Repo = "other/widget"
	check("승인")
	p.Repo = "example/widget"
	replies["/environments/back-merge/secrets"] = `{"total_count":0,"secrets":[]}`
	check("등록")
	delete(replies, "/environments/back-merge/secrets")
	check("확인 불가")
	replies["/actions/workflows"] = `{"total_count":0,"workflows":[]}`
	check("누락")
	p.BackMergeMode = "case"
	check("")
	replies[""] = strings.Replace(replies[""], "push\":true", "push\":false", 1)
	check("쓰기 권한")
}

func TestBackMergeAlternateDispatch(t *testing.T) {
	m := delivery.BackMergeMilestone{Repo: "example/widget", Connector: "gh", BaseBranch: "develop", Branch: "ship/v2", Workflow: "sync.yml", CIWorkflow: "verify.yml", RequiredCheck: "quality-check", MergeMethod: "merge", DispatchActor: "robot", Updated: 123, Pending: true, Attempt: 2, Intent: strings.Repeat("a", 32), Candidate: strings.Repeat("a", 40), PRNumber: 7, HeadSHA: strings.Repeat("b", 40), BaseSHA: strings.Repeat("c", 40), Status: "merging"}
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var req struct {
			Ref    string
			Inputs map[string]string
		}
		var target backTarget
		if r.Method != "POST" || r.URL.Path != "/repos/example/widget/actions/workflows/sync.yml/dispatches" || json.NewDecoder(r.Body).Decode(&req) != nil || json.Unmarshal([]byte(req.Inputs["target"]), &target) != nil {
			t.Error("wrong dispatch")
			return
		}
		if target != (backTarget{m.Repo, m.BaseBranch, m.Workflow, m.CIWorkflow, m.RequiredCheck, m.MergeMethod}) || req.Ref != m.BaseBranch || req.Inputs["branch"] != m.Branch || req.Inputs["expected_head"] != m.HeadSHA || req.Inputs["expected_base"] != m.BaseSHA || req.Inputs["pr"] != "7" || req.Inputs["candidate"] != m.Candidate {
			t.Error(req)
		}
		w.Write([]byte(`{"workflow_run_id":42}`))
	}))
	defer server.Close()
	g, err := NewGitHubConnector(config.IntegrationProfile{Name: "gh", Repo: m.Repo, APIBaseURL: server.URL, Zone: zone.Secure, AllowOutboundPush: true}, true)
	if err != nil {
		t.Fatal(err)
	}
	if id, err := g.DispatchBackMerge(t.Context(), "REL", m); err != nil || id != 42 {
		t.Fatal(id, err)
	}
	m.Repo = "other/widget"
	if _, err := g.DispatchBackMerge(t.Context(), "REL", m); err == nil {
		t.Fatal("accepted different owner")
	}
}
