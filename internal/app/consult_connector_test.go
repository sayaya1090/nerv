package app

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
	"testing"

	"github.com/sayaya1090/nerv/internal/adapter/store/jsonl"
	"github.com/sayaya1090/nerv/internal/core/archetype"
	"github.com/sayaya1090/nerv/internal/core/workspace"
	"github.com/sayaya1090/nerv/internal/core/zone"
	"github.com/sayaya1090/nerv/internal/port"
)

type consultConnector struct {
	fakeGitHubOpsConnector
	provider string
	calls    int
	fail     bool
}

func (f *consultConnector) Provider() string { return f.provider }

func (f *consultConnector) CreateIssue(_ context.Context, r port.GitHubIssueCreateRequest) (port.GitHubIssueResult, error) {
	f.calls++
	if f.fail {
		return port.GitHubIssueResult{}, errors.New("provider denied")
	}
	return port.GitHubIssueResult{Number: 55, URL: "https://example.org/issues/55", State: "open", Title: r.Title}, nil
}

func (f *consultConnector) UpdateIssue(_ context.Context, n int, r port.GitHubIssueUpdateRequest) (port.GitHubIssueResult, error) {
	f.calls++
	return port.GitHubIssueResult{Number: n, URL: "https://example.org/issues/55", State: *r.State}, nil
}

func (f *consultConnector) CommentOnIssue(_ context.Context, n int, body string) (port.GitHubCommentResult, error) {
	f.calls++
	if n != 55 {
		return port.GitHubCommentResult{}, errors.New("wrong issue")
	}
	return port.GitHubCommentResult{ID: 9, Body: body}, nil
}

func (f *consultConnector) MergePullRequest(context.Context, int, port.GitHubPRMergeRequest) (port.GitHubPRMergeResult, error) {
	return port.GitHubPRMergeResult{Message: "pending"}, nil
}

// Script only the model's tool choice. Exercise the real consult prompt,
// scoped dispatcher and change collector without contacting a provider.
type scmConsultDelegate struct {
	blockingCancelTestDelegate
	method, args, prompt string
	result               any
	err                  error
}

func (d *scmConsultDelegate) Consult(ctx context.Context, r port.ConsultRequest) (port.RunOutput, error) {
	d.prompt = r.Prompt
	d.result, d.err = port.CasePeerTools(ctx)(ctx, d.method, json.RawMessage(d.args))
	return port.RunOutput{Text: "checked"}, nil
}

func TestConsultConnectorActions(t *testing.T) {
	for _, provider := range []string{"github", "gitlab"} {
		t.Run(provider, func(t *testing.T) {
			store, err := jsonl.New(t.TempDir())
			if err != nil {
				t.Fatal(err)
			}
			d := &scmConsultDelegate{}
			f := &consultConnector{provider: provider, fakeGitHubOpsConnector: fakeGitHubOpsConnector{name: "test", target: "org/repo", z: zone.Secure, allowPush: true}}
			svc := NewService(store, nil).WithExecutionEngine(nil, nil, map[string]port.DelegateAdapter{"claude": d}).
				WithEndpointAuthAvailability(func(zone.EndpointProfile) bool { return true }).
				WithConnectors(map[string]port.ExternalConnector{"test": f})
			svc.WithWorkspaces(map[string]workspace.Workspace{"nerv": {ID: "nerv", Connectors: []string{"test"}}})
			ep := zone.EndpointProfile{Name: "test", BaseURL: "https://api.example.com", Zone: zone.Secure, ApprovedForSecure: true, Harnesses: []string{"claude"}, Capabilities: []string{"file_edit", "shell_exec", "test_run", "git_ops"}}
			svc.WithEndpoints([]zone.EndpointProfile{ep})
			if err := svc.ProvisionSeat(t.Context(), archetype.Seat{SeatID: "dev", ArchetypeID: archetype.CodeReadWrite, Zone: zone.Secure, Delegate: "claude", EndpointProfile: ep.Name, AllowedNamespaces: []string{"nerv"}}, ep); err != nil {
				t.Fatal(err)
			}
			ctx := WithMCPCallerScope(t.Context(), MCPCallerScope{WorkspaceID: "nerv", Role: "admin"})
			header := FormatTurnPermissionSnapshot(TurnPermissionSnapshot{Mode: "consult"})
			prefix := "nerv_" + provider + "_issue_"
			last := ""
			for i, step := range []struct{ session, question, method, args, state string }{
				{"create", "이슈 올려", "update", `{"action":"create","title":"저장 오류"}`, "open"},
				{"note", "방금 만든 이슈에 댓글 달아", "comment", `{"number":55,"body":"확인했습니다"}`, ""},
				{"close", "이슈 닫아", "update", `{"action":"update","number":55,"state":"closed"}`, "closed"},
				{"reopen", "다시 열어", "update", `{"action":"update","number":55,"state":"open"}`, "open"},
			} {
				d.method, d.args = prefix+step.method, step.args
				q := "[콘솔 맥락]\n워크스페이스: nerv"
				if last != "" {
					q += " | 직전 변경 항목: " + last
				}
				q += "\n" + header + "\n\n[사용자 요청]\n" + step.question
				inq, err := svc.AskSeatFromDock(ctx, zone.Secure, "dev", step.session, q, "")
				if err != nil || d.err != nil || inq.ChangeTarget != "org/repo#55" || f.calls != i+1 {
					t.Fatalf("%s: %v %v target=%s calls=%d", q, err, d.err, inq.ChangeTarget, f.calls)
				}
				last = inq.ChangeTarget
				for _, hint := range []string{"consult(읽기 전용)", "작업트리 쓰기: 불가", prefix + "update", "action=create", q} {
					if !strings.Contains(d.prompt, hint) {
						t.Fatalf("missing hint %q", hint)
					}
				}
				res := d.result.(map[string]any)
				if res["repo"] != f.target {
					t.Fatal(res)
				}
				if step.method == "comment" {
					c := res["comment"].(port.GitHubCommentResult)
					if c.ID != 9 || c.Body != "확인했습니다" || res["number"] != 55 {
						t.Fatal(res)
					}
				} else {
					issue := res["issue"].(port.GitHubIssueResult)
					if issue.Number != 55 || issue.State != step.state || issue.URL != "https://example.org/issues/55" {
						t.Fatal(res)
					}
				}
			}
			d.method = prefix + "update"
			for _, denied := range []struct {
				session, connector, reason string
				calls                      int
			}{
				{"missing", "unknown", "not found", 4},
				{"policy", "test", "allow_outbound_push", 4},
				{"viewer", "test", "viewer", 4},
				{"provider", "test", "provider denied", 5},
			} {
				f.allowPush = denied.session != "policy"
				f.fail = true
				caller := ctx
				if denied.session == "viewer" {
					caller = WithMCPCallerScope(ctx, MCPCallerScope{WorkspaceID: "nerv", Role: "viewer"})
				}
				d.args = `{"action":"create","connector":"` + denied.connector + `","title":"저장 오류"}`
				inq, err := svc.AskSeatFromDock(caller, zone.Secure, "dev", denied.session, header+"\n이슈 올려", "")
				if err != nil || d.err == nil || !strings.Contains(d.err.Error(), denied.reason) || inq.ChangeTarget != "" || f.calls != denied.calls {
					t.Fatalf("%s: %v %v target=%s calls=%d", denied.session, err, d.err, inq.ChangeTarget, f.calls)
				}
			}
		})
	}
}

func TestPendingMergeDoesNotRecordChange(t *testing.T) {
	f := &consultConnector{provider: "gitlab", fakeGitHubOpsConnector: fakeGitHubOpsConnector{name: "test", target: "org/repo", z: zone.Secure, allowPush: true}}
	svc := (&Service{}).
		WithConnectors(map[string]port.ExternalConnector{"test": f})
	var col mcpChangeCollector
	res, handled, err := svc.handleSystemMCP(withMCPChangeCollector(t.Context(), &col), archetype.Seat{Zone: zone.Secure}, "nerv_gitlab_mr_review", json.RawMessage(`{"action":"merge","number":55}`))
	if err != nil || !handled || res.(map[string]any)["merge"].(port.GitHubPRMergeResult).Merged || col.snapshot() != nil {
		t.Fatalf("pending merge: %v %v %v", res, err, col.snapshot())
	}
}

func TestConsultConnectorGuide(t *testing.T) {
	svc := &Service{}
	res, handled, err := svc.handleSystemMCP(t.Context(), archetype.Seat{Zone: zone.Secure}, "nerv_system_guide", json.RawMessage(`{"section":"커넥터 권한"}`))
	if err != nil || !handled {
		t.Fatalf("guide: %v", err)
	}
	guide := res.(map[string]any)["content"].(string)
	for _, hint := range []string{"이슈 올려", "방금 만든 이슈에 댓글 달아", "이슈 닫아", "다시 열어", "초안 요청에는 게시하지", "불명확하면 먼저 확인", "중복 호출하지", "nerv_github_pr_inspect", "nerv_gitlab_mr_inspect", "allow_outbound_push", "state=closed", "state=open", "milestone", "add_labels", "remove_label", "assignees"} {
		if !strings.Contains(guide, hint) {
			t.Errorf("missing guide hint %q", hint)
		}
	}
}
