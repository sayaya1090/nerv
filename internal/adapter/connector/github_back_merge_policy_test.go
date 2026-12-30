package connector

import (
	"encoding/base64"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"os"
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
		if strings.Contains(r.URL.Path, "/contents/") && r.URL.Query().Get("ref") != "develop" {
			t.Error("wrong base", r.URL)
		}
		if data == "429" {
			http.Error(w, "private response", 429)
			return
		}
		if data == "404" {
			http.Error(w, "private response", 404)
			return
		}
		if data == "403" {
			http.Error(w, `{"message":"Resource not accessible, private response"}`, 403)
			return
		}
		if !ok || data == "unknown" {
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

	// NERV CI requires explicit opt-in and definitive private/unprotected evidence.
	const base = "/branches/develop"
	const workflows = "/actions/workflows"
	const variables = "/actions/variables"
	const env = "/environments/back-merge/secrets"
	const file = "/contents/.github/workflows/verify.yml"
	contents := func(workflow string) string {
		return `{"type":"file","path":".github/workflows/verify.yml","encoding":"base64","content":"` + base64.StdEncoding.EncodeToString([]byte(workflow)) + `"}`
	}
	const repo = `{"full_name":"example/widget","private":true,"allow_merge_commit":true,"permissions":{"push":true}}`
	const active = `{"total_count":2,"workflows":[{"path":".github/workflows/sync.yml","state":"active"},{"path":".github/workflows/verify.yml","state":"active"}]}`
	const protected = `{"name":"develop","protected":true,"protection":{"required_status_checks":{"contexts":[]}}}`
	approved := func(verification, actors string) string {
		v := strings.TrimSuffix(value, "}") + `,"verification":"` + verification + `"}`
		data, err := json.Marshal(map[string]any{"total_count": 2, "variables": []map[string]string{{"name": "NERV_BACK_MERGE_POLICY", "value": v}, {"name": "NERV_DISPATCH_ACTOR", "value": actors}}})
		if err != nil {
			t.Fatal(err)
		}
		return string(data)
	}
	for _, tc := range []struct {
		name, mode, verification, path, body, want string
	}{
		{"actions", "actions", "nerv_ci", "", "", ""},
		{"case without merge workflow or secrets", "case", "nerv_ci", workflows, `{"total_count":1,"workflows":[{"path":".github/workflows/verify.yml","state":"active"}]}`, ""},
		{"default still requires protection", "case", "", "", "", "branch_unprotected"},
		{"explicit github still requires protection", "actions", "github", "", "", "branch_unprotected"},
		{"required checks still enforced", "actions", "github", base, protected, "required_check_missing"},
		{"no downgrade", "case", "nerv_ci", base, protected, "branch_protected"},
		{"public", "case", "nerv_ci", "", strings.Replace(repo, `"private":true`, `"private":false`, 1), "nerv_ci_private_required"},
		{"private unknown", "actions", "nerv_ci", "", strings.Replace(repo, `"private":true,`, "", 1), "provider_unavailable"},
		{"no push", "actions", "nerv_ci", "", strings.Replace(repo, `"push":true`, `"push":false`, 1), "connector_permission"},
		{"unknown protection", "case", "nerv_ci", base, `{"name":"develop"}`, "provider_unavailable"},
		{"denied branch", "actions", "nerv_ci", base, "403", "connector_permission"},
		{"case job typo", "case", "nerv_ci", file, contents("on: pull_request\njobs:\n  quality-chek:\n    runs-on: ubuntu-latest"), "nerv_ci_check_missing"},
		{"actions wrong trigger", "actions", "nerv_ci", file, contents("on: pull_request_target\njobs:\n  quality-check:\n    runs-on: ubuntu-latest"), "nerv_ci_check_missing"},
		{"unreadable base CI", "case", "nerv_ci", file, "404", "provider_unavailable"},
		{"ambiguous branch error", "actions", "nerv_ci", base, "unknown", "provider_unavailable"},
		{"limited", "case", "nerv_ci", base, "429", "rate_limited"},
		{"no PR access", "case", "nerv_ci", "/pulls", "403", "connector_permission"},
		{"disabled CI", "case", "nerv_ci", workflows, strings.ReplaceAll(active, "active", "disabled_manually"), "workflow_unavailable"},
		{"missing CI", "actions", "nerv_ci", workflows, strings.Replace(active, "verify.yml", "other.yml", 1), "workflow_unavailable"},
		{"incomplete CI list", "actions", "nerv_ci", workflows, strings.Replace(active, "2", "3", 1), "provider_unavailable"},
		{"missing opt in", "actions", "nerv_ci", variables, approved("", "robot"), "back_merge_policy_mismatch"},
		{"actor missing", "actions", "nerv_ci", variables, approved("nerv_ci", ""), "back_merge_policy_mismatch"},
		{"actor invalid", "actions", "nerv_ci", variables, approved("nerv_ci", "robot,*"), "back_merge_policy_mismatch"},
		{"environment unavailable", "actions", "nerv_ci", env, "404", "back_merge_environment_unavailable"},
		{"secret missing", "actions", "nerv_ci", env, `{"total_count":0,"secrets":[]}`, "back_merge_token_missing"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			policy := p
			policy.BackMergeMode = tc.mode
			policy.BackMergeVerification = tc.verification
			replies = map[string]string{"": repo, base: `{"name":"develop","protected":false}`, "/pulls": "[]", workflows: active}
			if tc.mode == "case" {
				policy.BackMergeWorkflow = ""
			} else {
				replies[variables] = approved("nerv_ci", "robot, helper")
				replies[env] = `{"total_count":1,"secrets":[{"name":"BACK_MERGE_TOKEN"}]}`
			}
			replies[file] = contents("on: [push, pull_request]\njobs:\n  gate:\n    name: 'quality-check'\n    runs-on: ubuntu-latest")
			if tc.body != "" {
				replies[tc.path] = tc.body
			}
			connector, err := NewGitHubConnector(config.IntegrationProfile{Name: "gh", Repo: policy.Repo, APIBaseURL: server.URL, Zone: zone.Secure, AllowOutboundPush: true}, true)
			if err != nil {
				t.Fatal(err)
			}
			err = connector.CheckBackMergePolicy(t.Context(), policy)
			if tc.want == "" && err == nil {
				return
			}
			var failure *BackMergeCheckError
			if !errors.As(err, &failure) || failure.Code != tc.want || strings.Contains(err.Error(), "private response") {
				t.Fatalf("got %#v, want %q", err, tc.want)
			}
		})
	}
}

func TestBackMergeStaticPRJob(t *testing.T) {
	ci, err := os.ReadFile("../../../.github/workflows/ci.yml")
	if err != nil {
		t.Fatal(err)
	}
	if !hasStaticPRJob(string(ci), "pr-gate") {
		t.Fatal("repository PR gate not recognized")
	}
	for _, body := range []string{
		"  other:\n    steps:\n      - name: pr-gate",
		"  other:\n    steps:\n      - run: |\n          name: pr-gate",
		"  pr-gate:\n    name: other",
		"  pr-gate:\n    name: ${{ matrix.job }}",
		"  pr-gate:\n    strategy:\n      matrix: {}",
		"  pr-gate:\n    uses: ./.github/workflows/child.yml",
		"  gate:\n    name: pr-gate\n  other:\n    name: pr-gate",
	} {
		if hasStaticPRJob("on:\n  pull_request:\njobs:\n"+body, "pr-gate") {
			t.Errorf("accepted %q", body)
		}
	}
}

func TestBackMergeAlternateDispatch(t *testing.T) {
	m := delivery.BackMergeMilestone{Repo: "example/widget", Connector: "gh", BaseBranch: "develop", Branch: "ship/v2", Workflow: "sync.yml", CIWorkflow: "verify.yml", RequiredCheck: "quality-check", MergeMethod: "merge", DispatchActor: "robot", Updated: 123, Pending: true, Attempt: 2, Intent: strings.Repeat("a", 32), Candidate: strings.Repeat("a", 40), PRNumber: 7, HeadSHA: strings.Repeat("b", 40), BaseSHA: strings.Repeat("c", 40), Status: "merging"}
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var req struct {
			Ref    string
			Inputs map[string]string
		}
		var target struct {
			backTarget
			Verification string
		}
		if r.Method != "POST" || r.URL.Path != "/repos/example/widget/actions/workflows/sync.yml/dispatches" || json.NewDecoder(r.Body).Decode(&req) != nil || json.Unmarshal([]byte(req.Inputs["target"]), &target) != nil {
			t.Error("wrong dispatch")
			return
		}
		if target.Verification != m.Verification || target.backTarget != (backTarget{m.Repo, m.BaseBranch, m.Workflow, m.CIWorkflow, m.RequiredCheck, m.MergeMethod}) || req.Ref != m.BaseBranch || req.Inputs["branch"] != m.Branch || req.Inputs["expected_head"] != m.HeadSHA || req.Inputs["expected_base"] != m.BaseSHA || req.Inputs["pr"] != "7" || req.Inputs["candidate"] != m.Candidate {
			t.Error(req)
		}
		w.Write([]byte(`{"workflow_run_id":42}`))
	}))
	defer server.Close()
	g, err := NewGitHubConnector(config.IntegrationProfile{Name: "gh", Repo: m.Repo, APIBaseURL: server.URL, Zone: zone.Secure, AllowOutboundPush: true}, true)
	if err != nil {
		t.Fatal(err)
	}
	for _, verification := range []string{"", delivery.BackMergeGitHub, delivery.BackMergeNervCI} {
		m.Verification = verification
		if id, err := g.DispatchBackMerge(t.Context(), "REL", m); err != nil || id != 42 {
			t.Fatal(id, err)
		}
	}
	m.Repo = "other/widget"
	if _, err := g.DispatchBackMerge(t.Context(), "REL", m); err == nil {
		t.Fatal("accepted different owner")
	}
}
