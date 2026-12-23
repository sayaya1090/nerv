package app

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
	"testing"

	"github.com/sayaya1090/nerv/internal/core/archetype"
	"github.com/sayaya1090/nerv/internal/core/workspace"
	"github.com/sayaya1090/nerv/internal/core/zone"
	"github.com/sayaya1090/nerv/internal/port"
)

type fakeGitHubOpsConnector struct {
	name      string
	target    string
	z         zone.Zone
	allowPush bool
	commented string
	pinned    *bool
	reviewEv  string
	prFiles   []port.GitHubPRFile
}

func (f *fakeGitHubOpsConnector) Name() string           { return f.name }
func (f *fakeGitHubOpsConnector) Provider() string       { return "github" }
func (f *fakeGitHubOpsConnector) Target() string         { return f.target }
func (f *fakeGitHubOpsConnector) Zone() zone.Zone        { return f.z }
func (f *fakeGitHubOpsConnector) AllowsPublicPush() bool { return f.allowPush }
func (f *fakeGitHubOpsConnector) FetchOpenItems(_ context.Context) ([]port.ExternalIssueEnvelope, []port.ExternalPREnvelope, error) {
	return nil, nil, nil
}
func (f *fakeGitHubOpsConnector) VerifyAndParseWebhook(_ map[string]string, _ []byte) ([]port.ExternalIssueEnvelope, []port.ExternalPREnvelope, error) {
	return nil, nil, nil
}
func (f *fakeGitHubOpsConnector) PushGovernanceStatus(_ context.Context, _ port.ExternalStatusPush) error {
	return nil
}
func (f *fakeGitHubOpsConnector) CommentOnIssue(_ context.Context, number int, body string) (port.GitHubCommentResult, error) {
	f.commented = body
	return port.GitHubCommentResult{ID: 1, URL: "https://github.com/" + f.target + "/issues/1#comment", Body: body}, nil
}
func (f *fakeGitHubOpsConnector) CreateIssue(_ context.Context, req port.GitHubIssueCreateRequest) (port.GitHubIssueResult, error) {
	return port.GitHubIssueResult{Number: 55, Title: req.Title, State: "open", Labels: req.Labels, Assignees: req.Assignees}, nil
}
func (f *fakeGitHubOpsConnector) UpdateIssue(_ context.Context, number int, _ port.GitHubIssueUpdateRequest) (port.GitHubIssueResult, error) {
	return port.GitHubIssueResult{Number: number, State: "open"}, nil
}
func (f *fakeGitHubOpsConnector) AddIssueLabels(_ context.Context, _ int, labels []string) ([]string, error) {
	return labels, nil
}
func (f *fakeGitHubOpsConnector) RemoveIssueLabel(_ context.Context, _ int, _ string) error {
	return nil
}
func (f *fakeGitHubOpsConnector) AssignIssue(_ context.Context, number int, assignees []string) (port.GitHubIssueResult, error) {
	return port.GitHubIssueResult{Number: number, Assignees: assignees}, nil
}
func (f *fakeGitHubOpsConnector) UnassignIssue(_ context.Context, number int, _ []string) (port.GitHubIssueResult, error) {
	return port.GitHubIssueResult{Number: number}, nil
}
func (f *fakeGitHubOpsConnector) SetIssuePinned(_ context.Context, number int, pinned bool) (port.GitHubIssueResult, error) {
	p := pinned
	f.pinned = &p
	return port.GitHubIssueResult{Number: number, Pinned: &p}, nil
}
func (f *fakeGitHubOpsConnector) GetPullRequestDetail(_ context.Context, number int) (port.GitHubPRDetail, error) {
	files := make([]port.GitHubPRFile, len(f.prFiles))
	copy(files, f.prFiles)
	return port.GitHubPRDetail{Number: number, Title: "PR Title", State: "open", Files: files}, nil
}
func (f *fakeGitHubOpsConnector) SubmitPRReview(_ context.Context, _ int, req port.GitHubPRReviewRequest) (port.GitHubPRReviewEntry, error) {
	f.reviewEv = req.Event
	return port.GitHubPRReviewEntry{ID: 9, State: req.Event, Body: req.Body}, nil
}
func (f *fakeGitHubOpsConnector) RequestPRReviewers(_ context.Context, _ int, _, _ []string) error {
	return nil
}
func (f *fakeGitHubOpsConnector) UpdatePullRequest(_ context.Context, number int, _ port.GitHubPRUpdateRequest) (port.GitHubPRDetail, error) {
	return port.GitHubPRDetail{Number: number, State: "open"}, nil
}
func (f *fakeGitHubOpsConnector) MergePullRequest(_ context.Context, _ int, _ port.GitHubPRMergeRequest) (port.GitHubPRMergeResult, error) {
	return port.GitHubPRMergeResult{Merged: true, SHA: "abc"}, nil
}

func TestSystemMCPGitHubToolsAndSecurityGuards(t *testing.T) {
	t.Parallel()
	ghA := &fakeGitHubOpsConnector{name: "gh-nerv", target: "sayaya1090/nerv", z: zone.Secure, allowPush: true}
	ghB := &fakeGitHubOpsConnector{name: "gh-other", target: "sayaya1090/other", z: zone.Secure, allowPush: true}
	svc := &Service{
		connectorState: connectorState{
			connectors: map[string]port.ExternalConnector{
				"gh-nerv":  ghA,
				"gh-other": ghB,
			},
		},
		workspaces: map[string]workspace.Workspace{
			"nerv": {ID: "nerv", Name: "NERV", Connectors: []string{"gh-nerv"}},
		},
	}

	secSeat := archetype.Seat{SeatID: "agy", Zone: zone.Secure}
	openSeat := archetype.Seat{SeatID: "open-bot", Zone: zone.Open}
	wsCtx := WithMCPCallerScope(context.Background(), MCPCallerScope{WorkspaceID: "nerv", Role: "admin"})
	viewerCtx := WithMCPCallerScope(context.Background(), MCPCallerScope{WorkspaceID: "nerv", Role: "viewer"})

	// 1. Comment on issue (auto-resolves gh-nerv inside workspace "nerv").
	if _, handled, err := svc.handleSystemMCP(wsCtx, secSeat, "nerv_github_issue_comment", json.RawMessage(`{"number":12,"body":"확인 완료"}`)); !handled || err != nil {
		t.Fatalf("nerv_github_issue_comment failed: handled=%v err=%v", handled, err)
	}
	if ghA.commented != "확인 완료" {
		t.Fatalf("expected comment recorded on gh-nerv, got %q", ghA.commented)
	}

	// 2. Pin issue + PR inspect + PR review.
	if _, handled, err := svc.handleSystemMCP(wsCtx, secSeat, "nerv_github_issue_update", json.RawMessage(`{"action":"pin","number":12}`)); !handled || err != nil {
		t.Fatalf("nerv_github_issue_update pin failed: handled=%v err=%v", handled, err)
	}
	if ghA.pinned == nil || !*ghA.pinned {
		t.Fatalf("expected issue to be pinned")
	}
	if _, handled, err := svc.handleSystemMCP(wsCtx, secSeat, "nerv_github_pr_inspect", json.RawMessage(`{"number":12}`)); !handled || err != nil {
		t.Fatalf("nerv_github_pr_inspect failed: handled=%v err=%v", handled, err)
	}
	if _, handled, err := svc.handleSystemMCP(wsCtx, secSeat, "nerv_github_pr_review", json.RawMessage(`{"action":"review","number":12,"event":"APPROVE","body":"LGTM"}`)); !handled || err != nil {
		t.Fatalf("nerv_github_pr_review failed: handled=%v err=%v", handled, err)
	}
	if ghA.reviewEv != "APPROVE" {
		t.Fatalf("expected review event APPROVE, got %q", ghA.reviewEv)
	}

	// 3. Cross-workspace connector access MUST be denied.
	if _, _, err := svc.handleSystemMCP(wsCtx, secSeat, "nerv_github_pr_inspect", json.RawMessage(`{"connector":"gh-other","number":1}`)); err == nil {
		t.Fatalf("expected cross-workspace connector access to be denied")
	}

	// 4. Viewer role MUST be denied write operations, allowed read-only PR inspect.
	if _, _, err := svc.handleSystemMCP(viewerCtx, secSeat, "nerv_github_issue_comment", json.RawMessage(`{"number":12,"body":"nope"}`)); err == nil {
		t.Fatalf("expected viewer write to be denied")
	}
	if _, _, err := svc.handleSystemMCP(viewerCtx, secSeat, "nerv_github_pr_inspect", json.RawMessage(`{"number":12}`)); err != nil {
		t.Fatalf("expected viewer read-only PR inspect to succeed, got %v", err)
	}

	// 5. Open-zone seat MUST be denied write-down to secure connector.
	if _, _, err := svc.handleSystemMCP(wsCtx, openSeat, "nerv_github_issue_comment", json.RawMessage(`{"number":12,"body":"nope"}`)); !errors.Is(err, zone.ErrZoneWriteDownDenied) {
		t.Fatalf("expected ErrZoneWriteDownDenied for open seat, got %v", err)
	}
}

func TestSystemMCPGitHubPRInspect_DefaultOmitsPatchAndOptInReturnsDiff(t *testing.T) {
	t.Parallel()
	patchA := "@@ -1,3 +1,5 @@\n+DIFF_BODY_FOR_FILE_A\n"
	patchB := "@@ -10,2 +10,4 @@\n+DIFF_BODY_FOR_FILE_B\n"
	gh := &fakeGitHubOpsConnector{
		name:      "gh-nerv",
		target:    "sayaya1090/nerv",
		z:         zone.Secure,
		allowPush: true,
		prFiles: []port.GitHubPRFile{
			{Filename: "internal/app/system_mcp_github.go", Status: "modified", Additions: 20, Deletions: 5, Changes: 25, Patch: patchA},
			{Filename: "internal/adapter/peermcp/server.go", Status: "modified", Additions: 4, Deletions: 2, Changes: 6, Patch: patchB},
		},
	}
	svc := &Service{
		connectorState: connectorState{
			connectors: map[string]port.ExternalConnector{"gh-nerv": gh},
		},
		workspaces: map[string]workspace.Workspace{
			"nerv": {ID: "nerv", Name: "NERV", Connectors: []string{"gh-nerv"}},
		},
	}
	secSeat := archetype.Seat{SeatID: "magi", Zone: zone.Secure}
	wsCtx := WithMCPCallerScope(context.Background(), MCPCallerScope{WorkspaceID: "nerv", Role: "viewer"})

	// 1. Default call omits patch bodies while keeping file metadata.
	defRaw, handled, err := svc.handleSystemMCP(wsCtx, secSeat, "nerv_github_pr_inspect", json.RawMessage(`{"number":42}`))
	if !handled || err != nil {
		t.Fatalf("default nerv_github_pr_inspect failed: handled=%v err=%v", handled, err)
	}
	defMap := defRaw.(map[string]any)
	if defMap["patches_omitted"] != true || defMap["total_files"] != 2 {
		t.Fatalf("expected patches_omitted=true and total_files=2, got %+v", defMap)
	}
	defPR := defMap["pr"].(port.GitHubPRDetail)
	if len(defPR.Files) != 2 || defPR.Files[0].Additions != 20 || defPR.Files[0].Patch != "" || defPR.Files[1].Patch != "" {
		t.Fatalf("expected metadata without patch in default call, got %+v", defPR.Files)
	}
	defJSON, _ := json.Marshal(defMap)
	if strings.Contains(string(defJSON), "DIFF_BODY_FOR_FILE_") {
		t.Fatalf("default nerv_github_pr_inspect leaked patch body into JSON")
	}

	// 2. include_patch=true returns full patches for all files.
	fullRaw, handled, err := svc.handleSystemMCP(wsCtx, secSeat, "nerv_github_pr_inspect", json.RawMessage(`{"number":42,"include_patch":true}`))
	if !handled || err != nil {
		t.Fatalf("include_patch=true failed: handled=%v err=%v", handled, err)
	}
	fullMap := fullRaw.(map[string]any)
	if _, omitted := fullMap["patches_omitted"]; omitted {
		t.Fatalf("expected patches_omitted to be absent when include_patch=true")
	}
	fullPR := fullMap["pr"].(port.GitHubPRDetail)
	if len(fullPR.Files) != 2 || fullPR.Files[0].Patch != patchA || fullPR.Files[1].Patch != patchB {
		t.Fatalf("expected full patches when include_patch=true, got %+v", fullPR.Files)
	}

	// 3. files filter narrows changed files and includes patch by default.
	fltRaw, handled, err := svc.handleSystemMCP(wsCtx, secSeat, "nerv_github_pr_inspect", json.RawMessage(`{"number":42,"files":["system_mcp_github.go"]}`))
	if !handled || err != nil {
		t.Fatalf("files filter call failed: handled=%v err=%v", handled, err)
	}
	fltMap := fltRaw.(map[string]any)
	fltPR := fltMap["pr"].(port.GitHubPRDetail)
	if fltMap["total_files"] != 2 || len(fltPR.Files) != 1 || fltPR.Files[0].Filename != "internal/app/system_mcp_github.go" || fltPR.Files[0].Patch != patchA {
		t.Fatalf("expected only system_mcp_github.go with patch, got %+v", fltPR.Files)
	}

	// 4. files filter + include_patch=false narrows files without patch.
	fltNoPatchRaw, handled, err := svc.handleSystemMCP(wsCtx, secSeat, "nerv_github_pr_inspect", json.RawMessage(`{"number":42,"files":["server.go"],"include_patch":false}`))
	if !handled || err != nil {
		t.Fatalf("files filter + include_patch=false failed: handled=%v err=%v", handled, err)
	}
	fltNoPatchMap := fltNoPatchRaw.(map[string]any)
	fltNoPatchPR := fltNoPatchMap["pr"].(port.GitHubPRDetail)
	if fltNoPatchMap["patches_omitted"] != true || len(fltNoPatchPR.Files) != 1 || fltNoPatchPR.Files[0].Patch != "" {
		t.Fatalf("expected server.go metadata without patch, got %+v", fltNoPatchMap)
	}
}
