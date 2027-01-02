package connector

import (
	"context"
	"encoding/base64"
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

func (e *BackMergeCheckError) BackMergeDiagnostic() (string, string, string) {
	return e.Code, e.Field, e.message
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
	unknown := func(name string) *BackMergeCheckError {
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
	selfVerified := p.BackMergeVerification == delivery.BackMergeNervCI
	needPush := p.BackMergeMode == "case" || selfVerified
	var repo struct {
		Private     *bool
		Visibility  string
		FullName    string `json:"full_name"`
		Merge       *bool  `json:"allow_merge_commit"`
		Permissions struct{ Push *bool }
	}
	if !get("", &repo) || repo.FullName != p.Repo || repo.Merge == nil || (needPush && repo.Permissions.Push == nil) || (selfVerified && repo.Private == nil) {
		return unknown("저장소 권한")
	}
	if selfVerified && (!*repo.Private || repo.Visibility != "" && repo.Visibility != "private") {
		return &BackMergeCheckError{"nerv_ci_private_required", "back_merge_verification", "NERV CI는 비공개 저장소 전용입니다. GitHub 브랜치 보호 방식을 선택하세요"}
	}
	if !*repo.Merge || (needPush && !*repo.Permissions.Push) {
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
	// Missing protection data must never opt a project into NERV CI.
	if selfVerified && *branch.Protected {
		return &BackMergeCheckError{"branch_protected", "back_merge_verification", "이미 보호된 기준 브랜치입니다. GitHub 브랜치 보호 방식을 선택하세요"}
	}
	if !selfVerified && !*branch.Protected {
		return &BackMergeCheckError{"branch_unprotected", "default_branch", "기준 브랜치 보호 규칙을 설정하세요"}
	}
	var pulls []struct{ Number int }
	// This endpoint also verifies that the connector can read PRs. Pagination
	// is immaterial here because no conclusion depends on the returned list.
	if _, err := read(ctx, root+"/pulls?per_page=1", &pulls); err != nil || pulls == nil {
		readErr = err
		return unknown("PR 조회 권한")
	}
	if !selfVerified {
		if p.BackMergeMode == "case" {
			return nil
		}
		if branch.Protection.Checks.Contexts == nil {
			return unknown("필수 검사")
		}
		if !slices.Contains(branch.Protection.Checks.Contexts, p.BackMergeCheck) {
			return &BackMergeCheckError{"required_check_missing", "back_merge_check", "기준 브랜치 보호 규칙에 필수 검사를 등록하세요"}
		}
	}
	var list struct {
		Total     *int `json:"total_count"`
		Workflows []struct{ Path, State string }
	}
	if !get("/actions/workflows?per_page=100", &list) || list.Total == nil || len(list.Workflows) != *list.Total {
		return unknown("Actions 워크플로")
	}
	files := []string{p.BackMergeCI}
	if p.BackMergeMode == "actions" {
		files = append(files, p.BackMergeWorkflow)
	}
	for _, file := range files {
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
	if selfVerified {
		var file struct{ Type, Path, Encoding, Content string }
		path := ".github/workflows/" + p.BackMergeCI
		if !get("/contents/"+path+"?ref="+url.QueryEscape(p.Base), &file) || file.Type != "file" || file.Path != path || file.Encoding != "base64" {
			return unknown("기준 브랜치 PR 워크플로")
		}
		content, err := base64.StdEncoding.DecodeString(file.Content)
		if err != nil || len(content) == 0 {
			return unknown("기준 브랜치 PR 워크플로")
		}
		if !hasStaticPRJob(string(content), p.BackMergeCheck) {
			return &BackMergeCheckError{"nerv_ci_check_missing", "back_merge_check", "기준 브랜치 CI 파일에 pull_request 트리거와 고유한 고정 검사 이름(name 또는 작업 ID)을 지정하세요"}
		}
	}
	// The case runner requires active PR CI but no merge environment.
	if p.BackMergeMode == "case" {
		return nil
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
		Prefix       string `json:"branch_prefix"`
		Verification string `json:"verification"`
	}
	var actorList string
	var seenPolicy, seenActors bool
	for _, v := range variables.Variables {
		if v.Name == "NERV_DISPATCH_ACTOR" {
			if seenActors && selfVerified {
				return &BackMergeCheckError{"back_merge_policy_mismatch", "ci_connector", "NERV_DISPATCH_ACTOR 중복 설정을 확인하세요"}
			}
			seenActors = true
			actorList = v.Value
		}
		if v.Name == "NERV_BACK_MERGE_POLICY" {
			if seenPolicy || json.Unmarshal([]byte(v.Value), &approved) != nil {
				return &BackMergeCheckError{"back_merge_policy_mismatch", "back_merge_mode", "NERV_BACK_MERGE_POLICY JSON 형식과 중복 설정을 확인하세요"}
			}
			seenPolicy = true
		}
	}
	if approved.Prefix == "" {
		return &BackMergeCheckError{"back_merge_policy_mismatch", "back_merge_mode", "NERV_BACK_MERGE_POLICY 및 branch_prefix 설정이 필요합니다"}
	}
	if (selfVerified && approved.Verification != delivery.BackMergeNervCI) ||
		(!selfVerified && approved.Verification != "" && approved.Verification != delivery.BackMergeGitHub) {
		return &BackMergeCheckError{"back_merge_policy_mismatch", "back_merge_verification", "NERV_BACK_MERGE_POLICY의 verification과 프로젝트 검증 방식을 일치시키세요"}
	}
	if selfVerified {
		for _, login := range strings.Split(actorList, ",") {
			if !backLogin.MatchString(strings.TrimSpace(login)) {
				return &BackMergeCheckError{"back_merge_policy_mismatch", "ci_connector", "NERV_DISPATCH_ACTOR에 승인된 실행자 로그인을 쉼표로 구분해 등록하세요"}
			}
		}
	}
	if approved.backTarget != (backTarget{p.Repo, p.Base, p.BackMergeWorkflow, p.BackMergeCI, p.BackMergeCheck, p.BackMergeMethod}) || !strings.HasSuffix(approved.Prefix, "/") || !strings.HasPrefix(p.Branch, approved.Prefix) {
		return &BackMergeCheckError{"back_merge_policy_mismatch", "back_merge_mode", "NERV_BACK_MERGE_POLICY와 프로젝트·브랜치 설정을 일치시키세요"}
	}
	var names struct {
		Total   *int `json:"total_count"`
		Secrets []struct{ Name string }
	}
	if !get("/environments/back-merge/secrets?per_page=100", &names) || names.Total == nil || len(names.Secrets) != *names.Total {
		err := unknown("back-merge 환경의 Secret 목록")
		if selfVerified && err.Code != "rate_limited" {
			err.message += ". GitHub 환경을 사용할 수 없으면 case 방식과 NERV CI를 선택하세요"
			if err.Code == "provider_unavailable" {
				err.Code = "back_merge_environment_unavailable"
			}
		}
		return err
	}
	for _, s := range names.Secrets {
		if s.Name == "BACK_MERGE_TOKEN" {
			return nil
		}
	}
	return &BackMergeCheckError{"back_merge_token_missing", "ci_connector", "back-merge 환경에 BACK_MERGE_TOKEN 등록이 필요합니다. 환경을 사용할 수 없으면 case 방식을 선택하세요"}
}

// hasStaticPRJob is a conservative draft check for block-style workflow files.
// Only direct job attributes count, never step names or shell text. The actual
// merge still requires the latest GitHub run and its successful job.
func hasStaticPRJob(workflow, required string) bool {
	scalar := func(v string) string {
		v = strings.TrimSpace(v)
		if len(v) >= 2 && (v[0] == '\'' || v[0] == '"') && v[len(v)-1] == v[0] {
			return v[1 : len(v)-1]
		}
		return v
	}
	var section, job string
	var level, attr, matches int
	var trigger, seenOn, seenJobs, named, dynamic bool
	finish := func() {
		if job != "" && job == required && attr > 0 && !dynamic && !strings.Contains(job, "${{") {
			matches++
		}
		job, attr, named, dynamic = "", 0, false, false
	}
	for _, raw := range strings.Split(workflow, "\n") {
		text := strings.TrimLeft(raw, " ")
		indent := len(raw) - len(text)
		if strings.HasPrefix(text, "#") || strings.TrimSpace(text) == "" {
			continue
		}
		text, _, _ = strings.Cut(text, " #")
		key, value, ok := strings.Cut(text, ":")
		key, value = scalar(key), strings.TrimSpace(value)
		if indent == 0 {
			finish()
			section, level = key, 0
			switch key {
			case "on":
				if seenOn || !ok {
					return false
				}
				seenOn = true
				if value != "" {
					section = "" // An inline event list cannot also have block entries.
				}
				if strings.HasPrefix(value, "[") && strings.HasSuffix(value, "]") {
					for _, event := range strings.Split(value[1:len(value)-1], ",") {
						trigger = trigger || scalar(event) == "pull_request"
					}
				} else if value != "" {
					trigger = scalar(value) == "pull_request"
				}
			case "jobs":
				if seenJobs || !ok || value != "" {
					return false
				}
				seenJobs = true
			}
			continue
		}
		if section != "on" && section != "jobs" {
			continue
		}
		if level == 0 {
			level = indent
		}
		if indent < level {
			return false
		}
		if section == "on" {
			if indent == level && ((ok && key == "pull_request") || (strings.HasPrefix(text, "- ") && scalar(text[2:]) == "pull_request")) {
				trigger = true
			}
			continue
		}
		if indent == level {
			finish()
			if !ok || value != "" || key == "<<" {
				return false
			}
			job = key
			continue
		}
		if attr == 0 {
			attr = indent
		}
		if indent < attr {
			return false
		}
		if indent > attr {
			continue
		}
		if !ok {
			return false
		}
		switch key {
		case "name":
			if named {
				return false
			}
			job, named = scalar(value), true
			if job != "" && strings.ContainsAny(job[:1], "|>*&!{[") {
				dynamic = true
			}
		case "uses", "strategy", "<<":
			dynamic = true
		}
	}
	finish()
	return trigger && matches == 1
}
