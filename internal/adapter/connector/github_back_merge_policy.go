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

func (g *GitHubConnector) CheckBackMergePolicy(ctx context.Context, p delivery.BackMergePolicy) error {
	if err := p.Validate(); err != nil {
		return err
	}
	if p.BackMergeMode == "disabled" {
		return nil
	}
	if !g.prof.AllowOutboundPush || p.Repo != g.prof.Repo || p.Connector != g.Name() || !delivery.ValidBackBranch(p.Base) || !delivery.ValidBackBranch(p.Branch) || p.Branch == p.Base {
		return errors.New("승인된 저장소·브랜치와 커넥터 전송 권한을 확인하세요")
	}
	root := g.prof.APIBaseURL + "/repos/" + p.Repo
	unknown := func(name string) error {
		return fmt.Errorf("%s 확인 불가 · GitHub 연결과 조회 권한을 확인하세요", name)
	}
	get := func(path string, out any) bool {
		next, err := g.doGETPage(ctx, root+path, out)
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
		return errors.New("저장소 merge commit 허용과 커넥터 쓰기 권한을 확인하세요")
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
		return errors.New("기준 브랜치 보호 규칙을 설정하세요")
	}
	var pulls []struct{ Number int }
	// This endpoint also verifies that the connector can read PRs. Pagination
	// is immaterial here because no conclusion depends on the returned list.
	if _, err := g.doGETPage(ctx, root+"/pulls?per_page=1", &pulls); err != nil || pulls == nil {
		return unknown("PR 조회 권한")
	}
	if p.BackMergeMode == "case" {
		return nil
	}
	if branch.Protection.Checks.Contexts == nil {
		return unknown("필수 검사")
	}
	if !slices.Contains(branch.Protection.Checks.Contexts, p.BackMergeCheck) {
		return errors.New("기준 브랜치 보호 규칙에 필수 검사를 등록하세요")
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
			return fmt.Errorf("%s 워크플로 누락 또는 비활성 · 등록 후 활성화하세요", file)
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
				return errors.New("NERV_BACK_MERGE_POLICY JSON 형식을 확인하세요")
			}
			break
		}
	}
	if approved.Prefix == "" {
		return errors.New("NERV_BACK_MERGE_POLICY 및 branch_prefix 설정이 필요합니다")
	}
	if approved.backTarget != (backTarget{p.Repo, p.Base, p.BackMergeWorkflow, p.BackMergeCI, p.BackMergeCheck, p.BackMergeMethod}) || !strings.HasSuffix(approved.Prefix, "/") || !strings.HasPrefix(p.Branch, approved.Prefix) {
		return errors.New("NERV_BACK_MERGE_POLICY와 프로젝트·브랜치 설정을 일치시키세요")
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
	return errors.New("back-merge 환경에 BACK_MERGE_TOKEN 등록이 필요합니다")
}
