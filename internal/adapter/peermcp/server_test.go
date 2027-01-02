package peermcp

import (
	"context"
	"encoding/json"
	"fmt"
	"net"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/sayaya1090/nerv/internal/port"
)

func TestAuthenticatedConnectionFollowsActiveTurn(t *testing.T) {
	// Respect the host's private temp root where /tmp is not writable.
	dir, err := os.MkdirTemp("", "nm")
	if err != nil {
		t.Fatal(err)
	}
	defer os.RemoveAll(dir)
	var s Server
	path := filepath.Join(dir, "p")
	stop, err := s.Listen(t.Context(), path, "capability")
	if err != nil {
		t.Fatal(err)
	}
	defer stop()
	conn, err := net.Dial("unix", path)
	if err != nil {
		t.Fatal(err)
	}
	defer conn.Close()
	conn.SetDeadline(time.Now().Add(5 * time.Second))
	fmt.Fprint(conn, "capability")
	enc, dec := json.NewEncoder(conn), json.NewDecoder(conn)
	request := func(method string, id int) map[string]any {
		t.Helper()
		if err := enc.Encode(map[string]any{"jsonrpc": "2.0", "id": id, "method": method, "params": map[string]any{"name": "request_work", "arguments": map[string]string{"key": "abc"}}}); err != nil {
			t.Fatal(err)
		}
		var response struct{ Result map[string]any }
		if err := dec.Decode(&response); err != nil {
			t.Fatal(err)
		}
		return response.Result
	}
	initRes := request("initialize", 1)
	instr, _ := initRes["instructions"].(string)
	toolsRes := request("tools/list", 2)["tools"].([]any)
	if initRes["serverInfo"] == nil || !strings.Contains(instr, "request_work") || !strings.Contains(strings.ToLower(instr), "handoff") || !strings.Contains(instr, "get_assignment") || len(toolsRes) != len(toolsList()) {
		t.Fatalf("missing discovery or handoff instructions: init=%+v tools=%d", initRes, len(toolsRes))
	}
	newTools := map[string]bool{
		"case_project_settings":   false,
		"get_assignment":          false,
		"nerv_propose_case_split": false,
		"report_defect":           false,
		"list_handoffs":           false, "ask_operator": false, "reply_operator": false, "request_protected_paths": false, "submit_result": false,
		"nerv_system_guide": false, "nerv_workspace_overview": false, "nerv_runtime_overview": false,
		"nerv_case_overview": false, "nerv_release_overview": false, "nerv_hub_overview": false,
		"nerv_release_update_plan": false, "nerv_release_update_milestone": false,
		"nerv_release_request_deploy": false, "nerv_release_request_waive": false,
		"nerv_hub_request_declassify": false, "nerv_hub_publish_artifact": false,
		"nerv_ui_guide": false, "nerv_render_diagram": false,
		"nerv_github_issue_comment": false, "nerv_github_issue_update": false,
		"nerv_github_pr_inspect": false, "nerv_github_pr_review": false,
		"nerv_gitlab_issue_comment": false, "nerv_gitlab_issue_update": false,
		"nerv_gitlab_mr_inspect": false, "nerv_gitlab_mr_review": false,
		"nerv_confluence_search": false, "nerv_confluence_read": false,
		"nerv_confluence_publish": false, "nerv_prometheus_query": false,
	}
	foundHandoff := false
	for _, rawTool := range toolsRes {
		tm, _ := rawTool.(map[string]any)
		name, _ := tm["name"].(string)
		if strings.HasSuffix(name, "_worktree") {
			t.Fatalf("removed worktree tool %q must not be exposed", name)
		}
		if _, expected := newTools[name]; expected {
			newTools[name] = true
		}
		if tm["name"] == "request_work" {
			desc, _ := tm["description"].(string)
			foundHandoff = strings.Contains(strings.ToLower(desc), "hand off")
		}
	}
	for name, found := range newTools {
		if !found {
			t.Fatalf("missing tool %s", name)
		}
	}
	if !foundHandoff {
		t.Fatal("request_work description should explain task handoff")
	}
	if request("tools/call", 3)["isError"] != true {
		t.Fatal("idle worker accepted tool")
	}
	unbind := s.Bind(port.WithPeerTools(t.Context(), func(ctx context.Context, name string, args json.RawMessage) (any, error) {
		return map[string]string{"id": "case-a"}, nil
	}))
	if request("tools/call", 4)["isError"] != false {
		t.Fatal("assigned turn rejected")
	}
	unbind()
	if request("tools/call", 5)["isError"] != true {
		t.Fatal("stale turn accepted tool")
	}
	bad, err := net.Dial("unix", path)
	if err != nil {
		t.Fatal(err)
	}
	defer bad.Close()
	bad.SetDeadline(time.Now().Add(time.Second))
	fmt.Fprint(bad, "wrongtoken\n")
	var b [1]byte
	if n, _ := bad.Read(b[:]); n != 0 {
		t.Fatal("unauthenticated client received data")
	}
}

func TestToolsList_IncludesHighRiskApprovalTools(t *testing.T) {
	tools := toolsList()
	if len(tools) != 42 {
		t.Fatalf("expected 42 MCP tools, got %d", len(tools))
	}
	want := map[string]bool{
		"request_protected_paths":     false,
		"nerv_release_request_deploy": false,
		"nerv_release_request_waive":  false,
		"nerv_hub_request_declassify": false,
		"nerv_hub_publish_artifact":   false,
	}
	for _, raw := range tools {
		tm, _ := raw.(map[string]any)
		name, _ := tm["name"].(string)
		if _, ok := want[name]; ok {
			want[name] = true
		}
	}
	for name, seen := range want {
		if !seen {
			t.Fatalf("missing high-risk approval tool %q in toolsList()", name)
		}
	}
}

func TestToolsList_ReadOnlyHintAnnotations(t *testing.T) {
	wantReadOnly := map[string]bool{
		// Pure read-only assignment/session tools
		"get_assignment":    true,
		"list_handoffs":     true,
		"list_todos":        true,
		"case_history":      true,
		"seat_instructions": true,
		"team_roles":        true,
		"list_peers":        true,
		// Pure read-only system/overview/inspect tools
		"nerv_system_guide":       true,
		"nerv_workspace_overview": true,
		"nerv_runtime_overview":   true,
		"nerv_case_overview":      true,
		"nerv_release_overview":   true,
		"nerv_hub_overview":       true,
		"nerv_github_pr_inspect":  true,
		"nerv_gitlab_mr_inspect":  true,
		"nerv_confluence_search":  true,
		"nerv_confluence_read":    true,
		"nerv_prometheus_query":   true,

		// Mutating, approval-requesting, or UI side-effect tools must NOT declare readOnlyHint: true
		"case_project_settings":         false,
		"nerv_propose_case_split":       false,
		"report_defect":                 false,
		"ask_operator":                  false,
		"reply_operator":                false,
		"request_protected_paths":       false,
		"submit_result":                 false,
		"update_todos":                  false,
		"request_work":                  false,
		"nerv_release_update_plan":      false,
		"nerv_release_update_milestone": false,
		"nerv_release_request_deploy":   false,
		"nerv_release_request_waive":    false,
		"nerv_hub_request_declassify":   false,
		"nerv_hub_publish_artifact":     false,
		"nerv_ui_guide":                 false,
		"nerv_render_diagram":           false,
		"nerv_github_issue_comment":     false,
		"nerv_github_issue_update":      false,
		"nerv_github_pr_review":         false,
		"nerv_gitlab_issue_comment":     false,
		"nerv_gitlab_issue_update":      false,
		"nerv_gitlab_mr_review":         false,
		"nerv_confluence_publish":       false,
	}

	raw, err := json.Marshal(map[string]any{"tools": toolsList()})
	if err != nil {
		t.Fatalf("marshal toolsList: %v", err)
	}
	var payload struct {
		Tools []struct {
			Name        string `json:"name"`
			Annotations *struct {
				ReadOnlyHint bool `json:"readOnlyHint"`
			} `json:"annotations"`
		} `json:"tools"`
	}
	if err := json.Unmarshal(raw, &payload); err != nil {
		t.Fatalf("unmarshal toolsList: %v", err)
	}

	seen := make(map[string]bool, len(payload.Tools))
	for _, tool := range payload.Tools {
		seen[tool.Name] = true
		expectRO, known := wantReadOnly[tool.Name]
		if !known {
			t.Fatalf("unclassified MCP tool %q in toolsList(): classify readOnlyHint expectation explicitly", tool.Name)
		}
		gotRO := tool.Annotations != nil && tool.Annotations.ReadOnlyHint
		if gotRO != expectRO {
			t.Errorf("tool %q: annotations.readOnlyHint = %v, want %v", tool.Name, gotRO, expectRO)
		}
	}
	for name := range wantReadOnly {
		if !seen[name] {
			t.Errorf("expected tool %q missing from toolsList()", name)
		}
	}
}

func TestInitializeInstructionsIncludesGlobalProtocol(t *testing.T) {
	c1, c2 := net.Pipe()
	defer c1.Close()
	defer c2.Close()

	var s Server
	go s.serve(c2)

	c1.SetDeadline(time.Now().Add(3 * time.Second))
	enc, dec := json.NewEncoder(c1), json.NewDecoder(c1)
	if err := enc.Encode(map[string]any{
		"jsonrpc": "2.0",
		"id":      1,
		"method":  "initialize",
		"params":  map[string]any{"protocolVersion": "2025-11-25"},
	}); err != nil {
		t.Fatalf("encode initialize: %v", err)
	}
	var resp struct {
		Result struct {
			Instructions string `json:"instructions"`
		} `json:"result"`
	}
	if err := dec.Decode(&resp); err != nil {
		t.Fatalf("decode initialize: %v", err)
	}
	instr := resp.Result.Instructions
	if instr != InitializeInstructions {
		t.Fatalf("initialize instructions mismatch: got %q", instr)
	}
	if lines := strings.Split(strings.TrimSpace(instr), "\n"); len(lines) > 15 {
		t.Fatalf("initialize instructions must stay concise (<= 15 lines for KV cache), got %d lines", len(lines))
	}
	for _, want := range []string{
		"get_assignment",
		"seat_instructions",
		"list_todos",
		"nerv_system_guide",
		"update_todos",
		"submit_result",
		"git push",
		"gh pr create",
		"report_defect",
		"nerv_propose_case_split",
		"ask_operator",
		"request_protected_paths",
		"nerv_release_request_deploy",
		"nerv_release_request_waive",
		"nerv_hub_request_declassify",
		"nerv_hub_publish_artifact",
		"nerv_ui_guide",
		"reply_operator",
		"team_roles",
		"list_peers",
		"request_work",
	} {
		if !strings.Contains(instr, want) {
			t.Errorf("initialize instructions missing required protocol reference %q", want)
		}
	}
	if !strings.Contains(instr, "verification_instructions") {
		t.Error("missing repository validation instructions")
	}
	for _, forbidden := range []string{"open_worktree", "close_worktree", "assembleDemo", "clients/web/ui", "go test"} {
		if strings.Contains(instr, forbidden) {
			t.Errorf("initialize instructions must not reference removed tool %q", forbidden)
		}
	}
	if !strings.Contains(instr, "Do NOT re-call nerv_system_guide or seat_instructions") {
		t.Errorf("initialize instructions must instruct agents not to re-call nerv_system_guide or seat_instructions every turn/case: %q", instr)
	}
}

func TestToolsList_OnDemandNoRepeatDescriptions(t *testing.T) {
	tools := toolsList()
	descs := make(map[string]string, len(tools))
	for _, raw := range tools {
		tm, _ := raw.(map[string]any)
		name, _ := tm["name"].(string)
		desc, _ := tm["description"].(string)
		descs[name] = desc
	}
	for _, name := range []string{"nerv_system_guide", "seat_instructions"} {
		desc := strings.ToLower(descs[name])
		if !strings.Contains(desc, "on-demand only") || !strings.Contains(desc, "do not re-call") {
			t.Errorf("tool %q description must warn against repeated calls within the same session: %q", name, descs[name])
		}
	}
	if strings.Contains(strings.ToLower(descs["nerv_system_guide"]), "single source of truth") {
		t.Errorf("nerv_system_guide description should not over-emphasize 'single source of truth': %q", descs["nerv_system_guide"])
	}
}

func TestToolsListPublicationProof(t *testing.T) {
	for _, raw := range toolsList() {
		tool := raw.(map[string]any)
		if tool["name"] != "nerv_release_update_milestone" {
			continue
		}
		fields := tool["inputSchema"].(map[string]any)["properties"].(map[string]any)
		if ids, ok := fields["prerequisite_ids"].(map[string]any); !ok || ids["type"] != "array" || ids["items"].(map[string]string)["type"] != "string" {
			t.Fatal("missing prerequisite IDs")
		}
		if _, ok := fields["publication_scope"]; ok {
			t.Fatal("QA must not approve its own scope")
		}
		schema := fields["deployment_proof"].(map[string]any)
		if !strings.Contains(tool["description"].(string), "recovery_only") || strings.Join(schema["required"].([]string), ",") != "candidate_sha,drill_run_id,replaced,restarted,restored" {
			t.Fatal("missing independent recovery contract")
		}
		proof := schema["properties"].(map[string]any)
		if proof["pages"] == nil || proof["offline_call"] == nil {
			t.Fatal("missing evidence variant")
		}
		offline := proof["offline_call"].(map[string]any)
		props := offline["properties"].(map[string]any)
		required := offline["required"].([]string)
		if len(props) != len(required) || len(required) != 20 {
			t.Fatalf("incomplete offline schema: %v", required)
		}
		for _, key := range required {
			if props[key] == nil {
				t.Fatalf("missing %s", key)
			}
		}
		return
	}
	t.Fatal("missing milestone tool")
}

func TestConsultConnectorDiscovery(t *testing.T) {
	for _, hint := range []string{"consult limits local edits", "allow_outbound_push", "without posting", "Clarify ambiguous targets", "before retrying", "required approvals"} {
		if !strings.Contains(InitializeInstructions, hint) {
			t.Errorf("missing protocol hint %q", hint)
		}
	}
	descriptions := map[string]string{}
	for _, entry := range toolsList() {
		tool := entry.(map[string]any)
		descriptions[tool["name"].(string)] = tool["description"].(string)
	}
	for name, hints := range map[string][]string{
		"nerv_github_issue_update":  {"action=create", "title", "number", "state=closed/open", "issue.url"},
		"nerv_gitlab_issue_update":  {"action=create", "title", "IID", "state=closed/open", "issue.url"},
		"nerv_github_issue_comment": {"pull request", "number and body", "comment.id"},
		"nerv_gitlab_issue_comment": {"nerv_gitlab_mr_review", "number and body", "comment.id"},
		"nerv_github_pr_review":     {"action=review", "approvals", "merge.merged"},
		"nerv_gitlab_mr_review":     {"COMMENT", "without a blocking verdict", "merge.merged"},
	} {
		for _, hint := range hints {
			if !strings.Contains(descriptions[name], hint) {
				t.Errorf("%s missing %q", name, hint)
			}
		}
	}
}
