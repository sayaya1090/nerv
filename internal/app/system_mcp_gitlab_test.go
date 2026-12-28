package app

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
	"testing"

	"github.com/sayaya1090/nerv/internal/core/archetype"
	"github.com/sayaya1090/nerv/internal/core/caseflow"
	"github.com/sayaya1090/nerv/internal/core/workspace"
	"github.com/sayaya1090/nerv/internal/core/zone"
	"github.com/sayaya1090/nerv/internal/port"
)

type fakeGitLabOpsConnector struct {
	name      string
	target    string
	z         zone.Zone
	allowPush bool
	commented string
	reviewEv  string
	merged    bool
	prFiles   []port.GitHubPRFile
}

func (f *fakeGitLabOpsConnector) Name() string           { return f.name }
func (f *fakeGitLabOpsConnector) Provider() string       { return "gitlab" }
func (f *fakeGitLabOpsConnector) Target() string         { return f.target }
func (f *fakeGitLabOpsConnector) Zone() zone.Zone        { return f.z }
func (f *fakeGitLabOpsConnector) AllowsPublicPush() bool { return f.allowPush }
func (f *fakeGitLabOpsConnector) FetchOpenItems(_ context.Context) ([]port.ExternalIssueEnvelope, []port.ExternalPREnvelope, error) {
	return nil, nil, nil
}
func (f *fakeGitLabOpsConnector) VerifyAndParseWebhook(_ map[string]string, _ []byte) ([]port.ExternalIssueEnvelope, []port.ExternalPREnvelope, error) {
	return nil, nil, nil
}
func (f *fakeGitLabOpsConnector) PushGovernanceStatus(_ context.Context, _ port.ExternalStatusPush) error {
	return nil
}
func (f *fakeGitLabOpsConnector) CommentOnIssue(_ context.Context, number int, body string) (port.GitHubCommentResult, error) {
	f.commented = body
	return port.GitHubCommentResult{ID: 10, Body: body}, nil
}
func (f *fakeGitLabOpsConnector) CreateIssue(_ context.Context, req port.GitHubIssueCreateRequest) (port.GitHubIssueResult, error) {
	return port.GitHubIssueResult{Number: 21, Title: req.Title, State: "open", Labels: req.Labels, Assignees: req.Assignees}, nil
}
func (f *fakeGitLabOpsConnector) UpdateIssue(_ context.Context, number int, _ port.GitHubIssueUpdateRequest) (port.GitHubIssueResult, error) {
	return port.GitHubIssueResult{Number: number, State: "open"}, nil
}
func (f *fakeGitLabOpsConnector) AddIssueLabels(_ context.Context, _ int, labels []string) ([]string, error) {
	return labels, nil
}
func (f *fakeGitLabOpsConnector) RemoveIssueLabel(_ context.Context, _ int, _ string) error {
	return nil
}
func (f *fakeGitLabOpsConnector) AssignIssue(_ context.Context, number int, assignees []string) (port.GitHubIssueResult, error) {
	return port.GitHubIssueResult{Number: number, Assignees: assignees}, nil
}
func (f *fakeGitLabOpsConnector) UnassignIssue(_ context.Context, number int, _ []string) (port.GitHubIssueResult, error) {
	return port.GitHubIssueResult{Number: number}, nil
}
func (f *fakeGitLabOpsConnector) SetIssuePinned(_ context.Context, _ int, _ bool) (port.GitHubIssueResult, error) {
	return port.GitHubIssueResult{}, errors.New("unsupported")
}
func (f *fakeGitLabOpsConnector) GetPullRequestDetail(_ context.Context, number int) (port.GitHubPRDetail, error) {
	files := make([]port.GitHubPRFile, len(f.prFiles))
	copy(files, f.prFiles)
	return port.GitHubPRDetail{Number: number, Title: "MR Title", State: "open", Files: files}, nil
}
func (f *fakeGitLabOpsConnector) SubmitPRReview(_ context.Context, _ int, req port.GitHubPRReviewRequest) (port.GitHubPRReviewEntry, error) {
	f.reviewEv = req.Event
	return port.GitHubPRReviewEntry{ID: 33, State: req.Event, Body: req.Body}, nil
}
func (f *fakeGitLabOpsConnector) RequestPRReviewers(_ context.Context, _ int, _, _ []string) error {
	return nil
}
func (f *fakeGitLabOpsConnector) UpdatePullRequest(_ context.Context, number int, _ port.GitHubPRUpdateRequest) (port.GitHubPRDetail, error) {
	return port.GitHubPRDetail{Number: number, State: "open"}, nil
}
func (f *fakeGitLabOpsConnector) MergePullRequest(_ context.Context, _ int, _ port.GitHubPRMergeRequest) (port.GitHubPRMergeResult, error) {
	f.merged = true
	return port.GitHubPRMergeResult{Merged: true, SHA: "glmerge123"}, nil
}

func TestSystemMCPGitLabToolsAndSecurityGuards(t *testing.T) {
	t.Parallel()
	glA := &fakeGitLabOpsConnector{
		name:      "gl-nerv",
		target:    "team/nerv",
		z:         zone.Secure,
		allowPush: true,
		prFiles: []port.GitHubPRFile{
			{Filename: "internal/adapter/connector/gitlab_ops.go", Status: "added", Additions: 50, Changes: 50, Patch: "@@ -0,0 +1,2 @@\n+GITLAB_DIFF_SECRET\n"},
		},
	}
	glOther := &fakeGitLabOpsConnector{name: "gl-other", target: "team/other", z: zone.Secure, allowPush: true}
	glRO := &fakeGitLabOpsConnector{name: "gl-ro", target: "team/ro", z: zone.Secure, allowPush: false}
	ghSameWS := &fakeGitHubOpsConnector{name: "gh-nerv", target: "sayaya1090/nerv", z: zone.Secure, allowPush: true}

	svc := &Service{
		connectorState: connectorState{
			connectors: map[string]port.ExternalConnector{
				"gl-nerv":  glA,
				"gl-other": glOther,
				"gl-ro":    glRO,
				"gh-nerv":  ghSameWS,
			},
		},
		workspaces: map[string]workspace.Workspace{
			"nerv": {ID: "nerv", Name: "NERV", Connectors: []string{"gl-nerv", "gh-nerv"}},
			"ro":   {ID: "ro", Name: "RO", Connectors: []string{"gl-ro"}},
		},
	}

	secSeat := archetype.Seat{SeatID: "agy", Zone: zone.Secure}
	openSeat := archetype.Seat{SeatID: "open-bot", Zone: zone.Open}
	wsCtx := WithMCPCallerScope(context.Background(), MCPCallerScope{WorkspaceID: "nerv", Role: "admin"})
	viewerCtx := WithMCPCallerScope(context.Background(), MCPCallerScope{WorkspaceID: "nerv", Role: "viewer"})
	roCtx := WithMCPCallerScope(context.Background(), MCPCallerScope{WorkspaceID: "ro", Role: "admin"})

	// 1. Auto-resolves gl-nerv (ignoring gh-nerv in the same workspace) and posts issue comment.
	if _, handled, err := svc.handleSystemMCP(wsCtx, secSeat, "nerv_gitlab_issue_comment", json.RawMessage(`{"number":12,"body":"확인 완료"}`)); !handled || err != nil {
		t.Fatalf("nerv_gitlab_issue_comment failed: handled=%v err=%v", handled, err)
	}
	if glA.commented != "확인 완료" {
		t.Fatalf("expected comment recorded on gl-nerv, got %q", glA.commented)
	}

	// 2. GitHub MCP tool in the same workspace still auto-resolves gh-nerv without colliding with gl-nerv.
	if _, handled, err := svc.handleSystemMCP(wsCtx, secSeat, "nerv_github_issue_comment", json.RawMessage(`{"number":12,"body":"gh ok"}`)); !handled || err != nil {
		t.Fatalf("nerv_github_issue_comment failed with co-located gitlab connector: handled=%v err=%v", handled, err)
	}
	if ghSameWS.commented != "gh ok" {
		t.Fatalf("expected gh-nerv comment, got %q", ghSameWS.commented)
	}

	// 3. Issue create + MR inspect (default omits patch; include_patch=true returns patch) + MR review & merge.
	if _, handled, err := svc.handleSystemMCP(wsCtx, secSeat, "nerv_gitlab_issue_update", json.RawMessage(`{"action":"create","title":"New GL Issue","labels":["bug"]}`)); !handled || err != nil {
		t.Fatalf("nerv_gitlab_issue_update create failed: handled=%v err=%v", handled, err)
	}
	inspRaw, handled, err := svc.handleSystemMCP(wsCtx, secSeat, "nerv_gitlab_mr_inspect", json.RawMessage(`{"number":12}`))
	if !handled || err != nil {
		t.Fatalf("nerv_gitlab_mr_inspect failed: handled=%v err=%v", handled, err)
	}
	inspJSON, _ := json.Marshal(inspRaw)
	if strings.Contains(string(inspJSON), "GITLAB_DIFF_SECRET") {
		t.Fatalf("default nerv_gitlab_mr_inspect should omit diff patch")
	}
	fullRaw, _, err := svc.handleSystemMCP(wsCtx, secSeat, "nerv_gitlab_mr_inspect", json.RawMessage(`{"number":12,"include_patch":true}`))
	if err != nil {
		t.Fatalf("nerv_gitlab_mr_inspect include_patch failed: %v", err)
	}
	fullJSON, _ := json.Marshal(fullRaw)
	if !strings.Contains(string(fullJSON), "GITLAB_DIFF_SECRET") {
		t.Fatalf("include_patch=true should include diff patch")
	}

	if _, handled, err := svc.handleSystemMCP(wsCtx, secSeat, "nerv_gitlab_mr_review", json.RawMessage(`{"action":"review","number":12,"event":"APPROVE","body":"LGTM"}`)); !handled || err != nil {
		t.Fatalf("nerv_gitlab_mr_review failed: handled=%v err=%v", handled, err)
	}
	if glA.reviewEv != "APPROVE" {
		t.Fatalf("expected review event APPROVE, got %q", glA.reviewEv)
	}
	if _, handled, err := svc.handleSystemMCP(wsCtx, secSeat, "nerv_gitlab_mr_review", json.RawMessage(`{"action":"merge","number":12,"merge_method":"squash"}`)); !handled || err != nil {
		t.Fatalf("nerv_gitlab_mr_review merge failed: handled=%v err=%v", handled, err)
	}
	if !glA.merged {
		t.Fatalf("expected MR merge to execute")
	}

	// 4. Cross-workspace connector access MUST be denied.
	if _, _, err := svc.handleSystemMCP(wsCtx, secSeat, "nerv_gitlab_mr_inspect", json.RawMessage(`{"connector":"gl-other","number":1}`)); err == nil {
		t.Fatalf("expected cross-workspace gitlab connector access to be denied")
	}

	// 5. Viewer role denied write, allowed read-only MR inspect.
	if _, _, err := svc.handleSystemMCP(viewerCtx, secSeat, "nerv_gitlab_issue_comment", json.RawMessage(`{"number":12,"body":"nope"}`)); err == nil {
		t.Fatalf("expected viewer write to be denied")
	}
	if _, _, err := svc.handleSystemMCP(viewerCtx, secSeat, "nerv_gitlab_mr_inspect", json.RawMessage(`{"number":12}`)); err != nil {
		t.Fatalf("expected viewer read-only MR inspect to succeed, got %v", err)
	}

	// 6. Open-zone seat denied write-down to secure connector.
	if _, _, err := svc.handleSystemMCP(wsCtx, openSeat, "nerv_gitlab_issue_comment", json.RawMessage(`{"number":12,"body":"nope"}`)); !errors.Is(err, zone.ErrZoneWriteDownDenied) {
		t.Fatalf("expected ErrZoneWriteDownDenied for open seat, got %v", err)
	}

	// 7. Connector without allow_outbound_push denied writes.
	if _, _, err := svc.handleSystemMCP(roCtx, secSeat, "nerv_gitlab_issue_comment", json.RawMessage(`{"number":12,"body":"nope"}`)); err == nil {
		t.Fatalf("expected allow_outbound_push=false connector to deny write")
	}
}

func TestCollectCasePullRequests_SupportsGitLabMRRefsAndURLs(t *testing.T) {
	t.Parallel()
	c := &caseflow.Case{
		ExternalPRRefs: []string{"gitlab:group/sub/project!14"},
		ExternalPRURLs: map[string]string{
			"gitlab:group/sub/project!14": "https://gitlab.example.com/group/sub/project/-/merge_requests/14",
			"extra-mr":                    "https://gitlab.example.com/team/app/-/merge_requests/99",
		},
	}
	prs := new(Service).collectCasePullRequests(c)
	if len(prs) != 2 {
		t.Fatalf("expected 2 GitLab MRs collected, got %+v", prs)
	}
	if prs[0].Repo != "group/sub/project" || prs[0].Number != 14 {
		t.Fatalf("unexpected first MR: %+v", prs[0])
	}
}
