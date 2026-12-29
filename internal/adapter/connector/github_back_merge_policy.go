package connector

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/url"
	"slices"
	"strings"

	"github.com/sayaya1090/nerv/internal/core/delivery"
)

// Repository variables authorize targets independently of dispatch inputs.
type backTarget struct {
	Repo     string `json:"repo"`
	Base     string `json:"base"`
	Workflow string `json:"workflow"`
	CI       string `json:"ci_workflow"`
	Check    string `json:"required_check"`
	Method   string `json:"merge_method"`
}

// BackMergeCheckError categorizes preflight failures without exposing provider responses.
type BackMergeCheckError struct {
	Code    string
	Field   string
	message string
}

func (e *BackMergeCheckError) Error() string { return e.message }

func (g *GitHubConnector) CheckBackMergePolicy(ctx context.Context, p delivery.BackMergePolicy) error {
	return g.checkBackMergePolicy(ctx, p, g.doGETPage)
}

// NewBackMergePreflight shares authenticated GETs across stages in a single
// sequential draft check. A new apply or release always reads fresh evidence.
func (g *GitHubConnector) NewBackMergePreflight(ctx context.Context) func(delivery.BackMergePolicy) error {
	type page struct {
		data json.RawMessage
		next string
		err  error
	}
	pages := map[string]page{}
	read := func(ctx context.Context, url string, out any) (string, error) {
		v, ok := pages[url]
		if !ok {
			v.next, v.err = g.doGETPage(ctx, url, &v.data)
			pages[url] = v
		}
		if v.err != nil {
			return "", v.err
		}
		return v.next, json.Unmarshal(v.data, out)
	}
	return func(p delivery.BackMergePolicy) error { return g.checkBackMergePolicy(ctx, p, read) }
}

func (g *GitHubConnector) checkBackMergePolicy(ctx context.Context, p delivery.BackMergePolicy, read func(context.Context, string, any) (string, error)) error {
	if err := p.Validate(); err != nil {
		return err
	}
	if p.BackMergeMode == "disabled" {
		return nil
	}
	if !g.prof.AllowOutboundPush || p.Repo != g.prof.Repo || p.Connector != g.Name() || !delivery.ValidBackBranch(p.Base) || !delivery.ValidBackBranch(p.Branch) || p.Branch == p.Base {
		return &BackMergeCheckError{"connector_permission", "ci_connector", "승인된 저장소·브랜치와 커넥터 전송 권한을 확인하세요"}
	}
	root := g.prof.APIBaseURL + "/repos/" + p.Repo
	var readErr error
	unknown := func(name string) error {
		code := "provider_unavailable"
		var block *githubRequestBlock
		if errors.As(readErr, &block) {
			if !block.until.IsZero() || block.status == 429 {
				code = "rate_limited"
			} else if block.status == 401 || block.permission {
				code = "connector_permission"
			}
		}
		return &BackMergeCheckError{code, "ci_connector", fmt.Sprintf("%s 확인 불가 · GitHub 연결과 조회 권한을 확인하세요", name)}
	}
	get := func(path string, out any) bool {
		next, err := read(ctx, root+path, out)
		readErr = err
		return err == nil && next == ""
	}
	var repo struct {
		FullName    string `json:"full_name"`
		Merge       *bool  `json:"allow_merge_commit"`
		Permissions struct{ Push *bool }
	}
	if !get("", &repo) || repo.FullName != p.Repo || repo.Merge == nil || (p.BackMergeMode == "case" && repo.Permissions.Push == nil) {
		return unknown("저장소 권한")
	}
	if !*repo.Merge || (p.BackMergeMode == "case" && !*repo.Permissions.Push) {
		return &BackMergeCheckError{"connector_permission", "ci_connector", "저장소 merge commit 허용과 커넥터 쓰기 권한을 확인하세요"}
	}
	var branch struct {
		Name       string
		Protected  *bool
		Protection struct {
			Checks struct{ Contexts []string } `json:"required_status_checks"`
		}
	}
	if !get("/branches/"+url.PathEscape(p.Base), &branch) || branch.Name != p.Base || branch.Protected == nil {
		return unknown("기준 브랜치")
	}
	if !*branch.Protected {
		return &BackMergeCheckError{"branch_unprotected", "default_branch", "기준 브랜치 보호 규칙을 설정하세요"}
	}
	var pulls []struct{ Number int }
	// This endpoint also verifies that the connector can read PRs. Pagination
	// is immaterial here because no conclusion depends on the returned list.
	if _, err := read(ctx, root+"/pulls?per_page=1", &pulls); err != nil || pulls == nil {
		readErr = err
		return unknown("PR 조회 권한")
	}
	if p.BackMergeMode == "case" {
		return nil
	}
	if branch.Protection.Checks.Contexts == nil {
		return unknown("필수 검사")
	}
	if !slices.Contains(branch.Protection.Checks.Contexts, p.BackMergeCheck) {
		return &BackMergeCheckError{"required_check_missing", "back_merge_check", "기준 브랜치 보호 규칙에 필수 검사를 등록하세요"}
	}
	var list struct {
		Total     *int `json:"total_count"`
		Workflows []struct{ Path, State string }
	}
	if !get("/actions/workflows?per_page=100", &list) || list.Total == nil || len(list.Workflows) != *list.Total {
		return unknown("Actions 워크플로")
	}
	for _, file := range []string{p.BackMergeWorkflow, p.BackMergeCI} {
		if !slices.ContainsFunc(list.Workflows, func(w struct{ Path, State string }) bool {
			return w.Path == ".github/workflows/"+file && w.State == "active"
		}) {
			field := "back_merge_workflow"
			if file == p.BackMergeCI {
				field = "back_merge_ci"
			}
			return &BackMergeCheckError{"workflow_unavailable", field, fmt.Sprintf("%s 워크플로 누락 또는 비활성 · 등록 후 활성화하세요", file)}
		}
	}
	var variables struct {
		Total     *int `json:"total_count"`
		Variables []struct{ Name, Value string }
	}
	if !get("/actions/variables?per_page=100", &variables) || variables.Total == nil || len(variables.Variables) != *variables.Total {
		return unknown("NERV_BACK_MERGE_POLICY")
	}
	var approved struct {
		backTarget
		Prefix string `json:"branch_prefix"`
	}
	for _, v := range variables.Variables {
		if v.Name == "NERV_BACK_MERGE_POLICY" {
			if json.Unmarshal([]byte(v.Value), &approved) != nil {
				return &BackMergeCheckError{"back_merge_policy_mismatch", "back_merge_mode", "NERV_BACK_MERGE_POLICY JSON 형식을 확인하세요"}
			}
			break
		}
	}
	if approved.Prefix == "" {
		return &BackMergeCheckError{"back_merge_policy_mismatch", "back_merge_mode", "NERV_BACK_MERGE_POLICY 및 branch_prefix 설정이 필요합니다"}
	}
	if approved.backTarget != (backTarget{p.Repo, p.Base, p.BackMergeWorkflow, p.BackMergeCI, p.BackMergeCheck, p.BackMergeMethod}) || !strings.HasSuffix(approved.Prefix, "/") || !strings.HasPrefix(p.Branch, approved.Prefix) {
		return &BackMergeCheckError{"back_merge_policy_mismatch", "back_merge_mode", "NERV_BACK_MERGE_POLICY와 프로젝트·브랜치 설정을 일치시키세요"}
	}
	var names struct {
		Total   *int `json:"total_count"`
		Secrets []struct{ Name string }
	}
	if !get("/environments/back-merge/secrets?per_page=100", &names) || names.Total == nil || len(names.Secrets) != *names.Total {
		return unknown("back-merge 환경의 Secret 목록")
	}
	for _, s := range names.Secrets {
		if s.Name == "BACK_MERGE_TOKEN" {
			return nil
		}
	}
	return &BackMergeCheckError{"back_merge_token_missing", "ci_connector", "back-merge 환경에 BACK_MERGE_TOKEN 등록이 필요합니다"}
}
