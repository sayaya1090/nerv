package web

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"

	"github.com/sayaya1090/nerv/internal/adapter/declass"
	"github.com/sayaya1090/nerv/internal/adapter/store/jsonl"
	"github.com/sayaya1090/nerv/internal/app"
	"github.com/sayaya1090/nerv/internal/core/caseflow"
	"github.com/sayaya1090/nerv/internal/core/delivery"
	"github.com/sayaya1090/nerv/internal/core/ledger"
	"github.com/sayaya1090/nerv/internal/core/zone"
	"github.com/sayaya1090/nerv/internal/port"
)

type webAutoMergePRConnector struct {
	name      string
	target    string
	mergeSHA  string
	prs       map[int]port.GitHubPRDetail
	mergeHits int
}

func (f *webAutoMergePRConnector) Name() string   { return f.name }
func (f *webAutoMergePRConnector) Provider() string { return "github" }
func (f *webAutoMergePRConnector) Target() string { return f.target }
func (f *webAutoMergePRConnector) Zone() zone.Zone { return zone.Secure }
func (f *webAutoMergePRConnector) FetchOpenItems(_ context.Context) ([]port.ExternalIssueEnvelope, []port.ExternalPREnvelope, error) {
	return nil, nil, nil
}
func (f *webAutoMergePRConnector) VerifyAndParseWebhook(_ map[string]string, _ []byte) ([]port.ExternalIssueEnvelope, []port.ExternalPREnvelope, error) {
	return nil, nil, nil
}
func (f *webAutoMergePRConnector) PushGovernanceStatus(_ context.Context, _ port.ExternalStatusPush) error {
	return nil
}
func (f *webAutoMergePRConnector) AllowsPublicPush() bool { return true }
func (f *webAutoMergePRConnector) EndpointOrigin() string { return "https://api.github.com" }
func (f *webAutoMergePRConnector) CommentOnIssue(_ context.Context, _ int, _ string) (port.GitHubCommentResult, error) {
	return port.GitHubCommentResult{}, nil
}
func (f *webAutoMergePRConnector) CreateIssue(_ context.Context, _ port.GitHubIssueCreateRequest) (port.GitHubIssueResult, error) {
	return port.GitHubIssueResult{}, nil
}
func (f *webAutoMergePRConnector) UpdateIssue(_ context.Context, _ int, _ port.GitHubIssueUpdateRequest) (port.GitHubIssueResult, error) {
	return port.GitHubIssueResult{}, nil
}
func (f *webAutoMergePRConnector) AddIssueLabels(_ context.Context, _ int, labels []string) ([]string, error) {
	return labels, nil
}
func (f *webAutoMergePRConnector) RemoveIssueLabel(_ context.Context, _ int, _ string) error {
	return nil
}
func (f *webAutoMergePRConnector) AssignIssue(_ context.Context, _ int, _ []string) (port.GitHubIssueResult, error) {
	return port.GitHubIssueResult{}, nil
}
func (f *webAutoMergePRConnector) UnassignIssue(_ context.Context, _ int, _ []string) (port.GitHubIssueResult, error) {
	return port.GitHubIssueResult{}, nil
}
func (f *webAutoMergePRConnector) SetIssuePinned(_ context.Context, _ int, _ bool) (port.GitHubIssueResult, error) {
	return port.GitHubIssueResult{}, nil
}
func (f *webAutoMergePRConnector) GetPullRequestDetail(_ context.Context, number int) (port.GitHubPRDetail, error) {
	pr, ok := f.prs[number]
	if !ok {
		return port.GitHubPRDetail{}, errors.New("not found")
	}
	return pr, nil
}
func (f *webAutoMergePRConnector) SubmitPRReview(_ context.Context, _ int, _ port.GitHubPRReviewRequest) (port.GitHubPRReviewEntry, error) {
	return port.GitHubPRReviewEntry{}, nil
}
func (f *webAutoMergePRConnector) RequestPRReviewers(_ context.Context, _ int, _, _ []string) error {
	return nil
}
func (f *webAutoMergePRConnector) UpdatePullRequest(_ context.Context, number int, _ port.GitHubPRUpdateRequest) (port.GitHubPRDetail, error) {
	return f.prs[number], nil
}
func (f *webAutoMergePRConnector) MergePullRequest(_ context.Context, number int, _ port.GitHubPRMergeRequest) (port.GitHubPRMergeResult, error) {
	pr, ok := f.prs[number]
	if !ok {
		return port.GitHubPRMergeResult{}, errors.New("not found")
	}
	f.mergeHits++
	pr.Merged = true
	pr.State = "closed"
	pr.MergeSHA = f.mergeSHA
	f.prs[number] = pr
	return port.GitHubPRMergeResult{Merged: true, SHA: f.mergeSHA}, nil
}
func (f *webAutoMergePRConnector) DeleteBranch(_ context.Context, _ string) error { return nil }
func (f *webAutoMergePRConnector) QueryWorkflowChecks(_ context.Context, _ string, _ []string) ([]delivery.CIWorkflowCheck, error) {
	return nil, nil
}
func (f *webAutoMergePRConnector) TriggerWorkflowDispatch(_ context.Context, _, _ string, _ map[string]string) error {
	return nil
}
func (f *webAutoMergePRConnector) BranchHead(_ context.Context, _ string) (string, error) {
	return f.mergeSHA, nil
}

func TestHandlePlanRelease_AutoMergePRsOption(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	st, err := jsonl.New(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	okTrue := true
	gh := &webAutoMergePRConnector{
		name:     "github-nerv",
		target:   "sayaya1090/nerv",
		mergeSHA: "abcdef0123456789abcdef0123456789abcdef01",
		prs: map[int]port.GitHubPRDetail{
			201: {
				Number:    201,
				State:     "open",
				Mergeable: &okTrue,
				HeadRef:   "nerv/case-201",
				BaseRef:   "main",
				HeadSHA:   "1111222233334444555566667777888899990000",
				URL:       "https://github.com/sayaya1090/nerv/pull/201",
			},
			202: {
				Number:    202,
				State:     "open",
				Mergeable: &okTrue,
				HeadRef:   "nerv/case-202",
				BaseRef:   "main",
				HeadSHA:   "2222333344445555666677778888999900001111",
				URL:       "https://github.com/sayaya1090/nerv/pull/202",
			},
		},
	}
	svc := app.NewService(st, declass.New()).WithConnectors(map[string]port.ExternalConnector{
		"github-nerv": gh,
	})
	for _, item := range []struct {
		cid string
		num int
	}{{"CASE-201", 201}, {"CASE-202", 202}} {
		if _, err := svc.OpenCase(ctx, item.cid, "case "+item.cid, zone.Secure, 30, 5); err != nil {
			t.Fatal(err)
		}
		b, _ := json.Marshal(caseflow.CasePullRequest{
			Connector: "github-nerv",
			Repo:      "sayaya1090/nerv",
			Number:    item.num,
			URL:       gh.prs[item.num].URL,
		})
		if _, err := st.AppendCase(ctx, item.cid, ledger.Event{
			Type:   ledger.CasePRLinked,
			CaseID: item.cid,
			Zone:   zone.Secure,
			Data:   b,
		}); err != nil {
			t.Fatal(err)
		}
	}

	srv, err := NewServer(svc, st, Config{SessionToken: "mgr-tok", UserFile: filepath.Join(t.TempDir(), "users.json")})
	if err != nil {
		t.Fatal(err)
	}
	defer srv.Close()

	post := func(body string) *httptest.ResponseRecorder {
		req := httptest.NewRequest(http.MethodPost, "http://127.0.0.1/api/releases", strings.NewReader(body))
		req.Header.Set("X-Nerv-Token", "mgr-tok")
		req.Header.Set("Content-Type", "application/json")
		w := httptest.NewRecorder()
		srv.ServeHTTP(w, req)
		return w
	}

	// 1. Explicit auto_merge_prs: false MUST NOT merge PR #201.
	wOff := post(`{
		"release_id":"REL-NO-MERGE",
		"version":"v0.10.68",
		"title":"No auto merge",
		"connector":"github-nerv",
		"included_cases":["CASE-201"],
		"test_schedule":[{"milestone_id":"ci-build","title":"CI Build","status":"pending"}],
		"auto_merge_prs":false
	}`)
	if wOff.Code != http.StatusCreated {
		t.Fatalf("auto_merge_prs=false status=%d body=%s", wOff.Code, wOff.Body.String())
	}
	if gh.mergeHits != 0 {
		t.Fatalf("expected 0 merge hits when auto_merge_prs=false, got %d", gh.mergeHits)
	}

	// 2. Default (omitted auto_merge_prs) MUST auto-merge PR #202 and update candidate_sha (explicit direct-main mode).
	wOn := post(`{
		"release_id":"REL-AUTO-MERGE",
		"version":"v0.10.69",
		"title":"Default auto merge",
		"release_branch":"none",
		"connector":"github-nerv",
		"included_cases":["CASE-202"],
		"test_schedule":[{"milestone_id":"ci-build","title":"CI Build","status":"pending"}]
	}`)
	if wOn.Code != http.StatusCreated {
		t.Fatalf("default auto_merge status=%d body=%s", wOn.Code, wOn.Body.String())
	}
	var resp struct {
		Release         delivery.Release              `json:"release"`
		AutoMergeResult *app.AutoMergeReleasePRsResult `json:"auto_merge_result"`
	}
	if err := json.Unmarshal(wOn.Body.Bytes(), &resp); err != nil {
		t.Fatal(err)
	}
	if gh.mergeHits != 1 || resp.AutoMergeResult == nil || resp.AutoMergeResult.MergedCount != 1 {
		t.Fatalf("expected PR #202 auto-merged, hits=%d resp=%+v", gh.mergeHits, resp.AutoMergeResult)
	}
	if resp.Release.Deployment.CandidateSHA != gh.mergeSHA {
		t.Fatalf("expected release candidate_sha=%s, got %s", gh.mergeSHA, resp.Release.Deployment.CandidateSHA)
	}
}
