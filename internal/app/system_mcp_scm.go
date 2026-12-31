package app

import (
	"context"
	"encoding/json"
	"fmt"
	"sort"
	"strings"

	"github.com/sayaya1090/nerv/internal/core/archetype"
	"github.com/sayaya1090/nerv/internal/core/zone"
	"github.com/sayaya1090/nerv/internal/port"
)

// scmProviderSpec binds the shared handlers to the provider at registration
// time. The caller cannot choose a different provider through tool arguments.
// Decode only the supported fields so GitLab ignores GitHub-only arguments
// even when their JSON types would be invalid for GitHub.
type scmProviderSpec struct {
	name                  string
	requestKey            string
	requestPrefix         string
	supportsPin           bool
	supportsStateReason   bool
	supportsTeamReviewers bool
}

var (
	githubSCM = scmProviderSpec{
		name: "GitHub", requestKey: "pr", requestPrefix: "#",
		supportsPin: true, supportsStateReason: true, supportsTeamReviewers: true,
	}
	gitlabSCM = scmProviderSpec{name: "GitLab", requestKey: "mr", requestPrefix: "!"}
)

// resolveConnector applies the same workspace, zone and outbound policy for
// named connectors and automatic selection.
func (spec scmProviderSpec) resolveConnector(s *Service, ctx context.Context, st archetype.Seat, connectorName string, requireWrite bool) (port.ExternalConnector, port.GitHubOperations, error) {
	if requireWrite && st.Zone != zone.Secure {
		return nil, nil, zone.ErrZoneWriteDownDenied
	}
	var allowed map[string]bool
	if wsScope, role, scoped := s.mcpScopedWorkspace(ctx); scoped {
		if requireWrite && role.IsReadOnly() {
			return nil, nil, fmt.Errorf("viewer role cannot modify %s issues or pull/merge requests", spec.name)
		}
		allowed = make(map[string]bool, len(wsScope.Connectors))
		for _, nm := range wsScope.Connectors {
			allowed[strings.TrimSpace(nm)] = true
		}
	}
	snap := s.connectorsSnapshot()
	want := strings.TrimSpace(connectorName)

	check := func(name string, conn port.ExternalConnector) (port.ExternalConnector, port.GitHubOperations, error) {
		if allowed != nil && !allowed[name] {
			return nil, nil, fmt.Errorf("connector %q is not available in this workspace", name)
		}
		if conn.Zone() == zone.Secure && st.Zone != zone.Secure {
			return nil, nil, zone.ErrZoneWriteDownDenied
		}
		if !strings.EqualFold(strings.TrimSpace(conn.Provider()), spec.name) {
			return nil, nil, fmt.Errorf("connector %q (%s) is not a %s connector", name, conn.Provider(), spec.name)
		}
		ops, ok := conn.(port.GitHubOperations)
		if !ok {
			return nil, nil, fmt.Errorf("connector %q (%s) does not support %s operations", name, conn.Provider(), spec.name)
		}
		if requireWrite && !ops.AllowsPublicPush() {
			return nil, nil, fmt.Errorf("connector %q requires allow_outbound_push = true for write operations", name)
		}
		return conn, ops, nil
	}

	if want != "" {
		conn, ok := snap[want]
		if !ok {
			return nil, nil, fmt.Errorf("connector %q not found", want)
		}
		return check(want, conn)
	}

	var candidates []string
	for name, conn := range snap {
		if _, _, err := check(name, conn); err == nil {
			candidates = append(candidates, name)
		}
	}
	sort.Strings(candidates)
	if len(candidates) == 0 {
		return nil, nil, fmt.Errorf("no eligible %s connector found in scope", spec.name)
	}
	if len(candidates) > 1 {
		return nil, nil, fmt.Errorf("multiple %s connectors available (%s); specify connector explicitly", spec.name, strings.Join(candidates, ", "))
	}
	return check(candidates[0], snap[candidates[0]])
}

func (spec scmProviderSpec) mcpSCMIssueComment(s *Service, ctx context.Context, st archetype.Seat, args json.RawMessage) (any, error) {
	var a struct {
		Connector string `json:"connector"`
		Number    int    `json:"number"`
		Body      string `json:"body"`
	}
	if err := json.Unmarshal(args, &a); err != nil {
		return nil, fmt.Errorf("invalid arguments: %w", err)
	}
	conn, ops, err := spec.resolveConnector(s, ctx, st, a.Connector, true)
	if err != nil {
		return nil, err
	}
	res, err := ops.CommentOnIssue(ctx, a.Number, a.Body)
	if err != nil {
		return nil, err
	}
	recordMCPChange(ctx, fmt.Sprintf("%s#%d", conn.Target(), a.Number), fmt.Sprintf("%s #%d 댓글 등록", spec.name, a.Number), "/cases")
	return map[string]any{
		"connector": conn.Name(),
		"repo":      conn.Target(),
		"number":    a.Number,
		"comment":   res,
	}, nil
}

func (spec scmProviderSpec) mcpSCMIssueUpdate(s *Service, ctx context.Context, st archetype.Seat, args json.RawMessage) (any, error) {
	var raw map[string]json.RawMessage
	if err := json.Unmarshal(args, &raw); err != nil {
		return nil, fmt.Errorf("invalid arguments: %w", err)
	}
	type commonArgs = struct {
		Connector string   `json:"connector"`
		Action    string   `json:"action"` // create | update | add_labels | remove_label | assign | unassign | pin | unpin
		Number    int      `json:"number"`
		Title     *string  `json:"title"`
		Body      *string  `json:"body"`
		State     *string  `json:"state"`
		Labels    []string `json:"labels"`
		Label     string   `json:"label"`
		Assignees []string `json:"assignees"`
		Milestone *int     `json:"milestone"`
	}
	var a struct {
		commonArgs
		StateReason *string `json:"state_reason"`
	}
	var dst any = &a.commonArgs
	if spec.supportsStateReason {
		dst = &a
	}
	if err := json.Unmarshal(args, dst); err != nil {
		return nil, fmt.Errorf("invalid arguments: %w", err)
	}
	conn, ops, err := spec.resolveConnector(s, ctx, st, a.Connector, true)
	if err != nil {
		return nil, err
	}
	action := strings.ToLower(strings.TrimSpace(a.Action))
	if action == "" {
		action = "update"
	}
	switch action {
	case "create":
		title := ""
		if a.Title != nil {
			title = *a.Title
		}
		body := ""
		if a.Body != nil {
			body = *a.Body
		}
		res, err := ops.CreateIssue(ctx, port.GitHubIssueCreateRequest{
			Title:     title,
			Body:      body,
			Labels:    a.Labels,
			Assignees: a.Assignees,
			Milestone: a.Milestone,
		})
		if err != nil {
			return nil, err
		}
		recordMCPChange(ctx, fmt.Sprintf("%s#%d", conn.Target(), res.Number), fmt.Sprintf("%s 이슈 #%d 생성", spec.name, res.Number), "/cases")
		return map[string]any{"connector": conn.Name(), "repo": conn.Target(), "action": action, "issue": res}, nil

	case "update":
		_, hasLabels := raw["labels"]
		_, hasAssign := raw["assignees"]
		res, err := ops.UpdateIssue(ctx, a.Number, port.GitHubIssueUpdateRequest{
			Title:       a.Title,
			Body:        a.Body,
			State:       a.State,
			StateReason: a.StateReason,
			Labels:      a.Labels,
			HasLabels:   hasLabels,
			Assignees:   a.Assignees,
			HasAssign:   hasAssign,
			Milestone:   a.Milestone,
		})
		if err != nil {
			return nil, err
		}
		recordMCPChange(ctx, fmt.Sprintf("%s#%d", conn.Target(), a.Number), fmt.Sprintf("%s 이슈 #%d 수정", spec.name, a.Number), "/cases")
		return map[string]any{"connector": conn.Name(), "repo": conn.Target(), "action": action, "issue": res}, nil

	case "add_labels":
		labels := a.Labels
		if len(labels) == 0 && strings.TrimSpace(a.Label) != "" {
			labels = []string{strings.TrimSpace(a.Label)}
		}
		updated, err := ops.AddIssueLabels(ctx, a.Number, labels)
		if err != nil {
			return nil, err
		}
		recordMCPChange(ctx, fmt.Sprintf("%s#%d", conn.Target(), a.Number), fmt.Sprintf("%s #%d 라벨 추가 (%s)", spec.name, a.Number, strings.Join(labels, ", ")), "/cases")
		return map[string]any{"connector": conn.Name(), "repo": conn.Target(), "action": action, "number": a.Number, "labels": updated}, nil

	case "remove_label":
		lbl := strings.TrimSpace(a.Label)
		if lbl == "" && len(a.Labels) > 0 {
			lbl = strings.TrimSpace(a.Labels[0])
		}
		if err := ops.RemoveIssueLabel(ctx, a.Number, lbl); err != nil {
			return nil, err
		}
		recordMCPChange(ctx, fmt.Sprintf("%s#%d", conn.Target(), a.Number), fmt.Sprintf("%s #%d 라벨 제거 (%s)", spec.name, a.Number, lbl), "/cases")
		return map[string]any{"connector": conn.Name(), "repo": conn.Target(), "action": action, "number": a.Number, "removed_label": lbl}, nil

	case "assign":
		res, err := ops.AssignIssue(ctx, a.Number, a.Assignees)
		if err != nil {
			return nil, err
		}
		recordMCPChange(ctx, fmt.Sprintf("%s#%d", conn.Target(), a.Number), fmt.Sprintf("%s #%d 담당자 배정 (%s)", spec.name, a.Number, strings.Join(a.Assignees, ", ")), "/cases")
		return map[string]any{"connector": conn.Name(), "repo": conn.Target(), "action": action, "issue": res}, nil

	case "unassign":
		res, err := ops.UnassignIssue(ctx, a.Number, a.Assignees)
		if err != nil {
			return nil, err
		}
		recordMCPChange(ctx, fmt.Sprintf("%s#%d", conn.Target(), a.Number), fmt.Sprintf("%s #%d 담당자 해제 (%s)", spec.name, a.Number, strings.Join(a.Assignees, ", ")), "/cases")
		return map[string]any{"connector": conn.Name(), "repo": conn.Target(), "action": action, "issue": res}, nil

	case "pin", "unpin":
		if !spec.supportsPin {
			return nil, spec.unsupportedIssueAction(action)
		}
		pinned := action == "pin"
		res, err := ops.SetIssuePinned(ctx, a.Number, pinned)
		if err != nil {
			return nil, err
		}
		verb := "핀 고정"
		if !pinned {
			verb = "핀 해제"
		}
		recordMCPChange(ctx, fmt.Sprintf("%s#%d", conn.Target(), a.Number), fmt.Sprintf("%s #%d %s", spec.name, a.Number, verb), "/cases")
		return map[string]any{"connector": conn.Name(), "repo": conn.Target(), "action": action, "issue": res}, nil

	default:
		return nil, spec.unsupportedIssueAction(action)
	}
}

func (spec scmProviderSpec) unsupportedIssueAction(action string) error {
	if spec.supportsPin {
		return fmt.Errorf("unsupported action %q (expected create, update, add_labels, remove_label, assign, unassign, pin, or unpin)", action)
	}
	return fmt.Errorf("unsupported action %q (expected create, update, add_labels, remove_label, assign, or unassign)", action)
}

func (spec scmProviderSpec) mcpSCMPRInspect(s *Service, ctx context.Context, st archetype.Seat, args json.RawMessage) (any, error) {
	var a struct {
		Connector    string   `json:"connector"`
		Number       int      `json:"number"`
		IncludePatch *bool    `json:"include_patch"`
		Files        []string `json:"files"`
	}
	if err := json.Unmarshal(args, &a); err != nil {
		return nil, fmt.Errorf("invalid arguments: %w", err)
	}
	conn, ops, err := spec.resolveConnector(s, ctx, st, a.Connector, false)
	if err != nil {
		return nil, err
	}
	detail, err := ops.GetPullRequestDetail(ctx, a.Number)
	if err != nil {
		return nil, err
	}

	var filters []string
	for _, f := range a.Files {
		if trimmed := strings.TrimSpace(f); trimmed != "" {
			filters = append(filters, trimmed)
		}
	}
	includePatch := len(filters) > 0
	if a.IncludePatch != nil {
		includePatch = *a.IncludePatch
	}

	totalFiles := len(detail.Files)
	patchesOmitted := false
	if len(detail.Files) > 0 {
		outFiles := make([]port.GitHubPRFile, 0, len(detail.Files))
		for _, f := range detail.Files {
			if len(filters) > 0 && !matchesPRFileFilter(f.Filename, filters) {
				continue
			}
			if !includePatch && f.Patch != "" {
				patchesOmitted = true
				f.Patch = ""
			}
			outFiles = append(outFiles, f)
		}
		detail.Files = outFiles
	}

	res := map[string]any{
		"connector":     conn.Name(),
		"repo":          conn.Target(),
		spec.requestKey: detail,
		"total_files":   totalFiles,
	}
	if patchesOmitted {
		res["patches_omitted"] = true
		res["hint"] = "File patches omitted by default to save context; pass include_patch=true or files=[\"path\"] to fetch diffs."
	}
	return res, nil
}

func matchesPRFileFilter(filename string, filters []string) bool {
	lowerName := strings.ToLower(filename)
	for _, flt := range filters {
		if filename == flt || strings.Contains(lowerName, strings.ToLower(flt)) {
			return true
		}
	}
	return false
}

func (spec scmProviderSpec) mcpSCMPRReview(s *Service, ctx context.Context, st archetype.Seat, args json.RawMessage) (any, error) {
	type commonArgs = struct {
		Connector     string                     `json:"connector"`
		Action        string                     `json:"action"` // review | request_reviewers | update | merge
		Number        int                        `json:"number"`
		Event         string                     `json:"event"` // APPROVE | REQUEST_CHANGES | COMMENT
		Body          string                     `json:"body"`
		CommitID      string                     `json:"commit_id"`
		Comments      []port.GitHubInlineComment `json:"comments"`
		Reviewers     []string                   `json:"reviewers"`
		Title         *string                    `json:"title"`
		PRBody        *string                    `json:"pr_body"`
		State         *string                    `json:"state"`
		Base          *string                    `json:"base"`
		MergeMethod   string                     `json:"merge_method"`
		CommitTitle   string                     `json:"commit_title"`
		CommitMessage string                     `json:"commit_message"`
		SHA           string                     `json:"sha"`
	}
	var a struct {
		commonArgs
		TeamReviewers []string `json:"team_reviewers"`
	}
	var dst any = &a.commonArgs
	if spec.supportsTeamReviewers {
		dst = &a
	}
	if err := json.Unmarshal(args, dst); err != nil {
		return nil, fmt.Errorf("invalid arguments: %w", err)
	}
	conn, ops, err := spec.resolveConnector(s, ctx, st, a.Connector, true)
	if err != nil {
		return nil, err
	}
	action := strings.ToLower(strings.TrimSpace(a.Action))
	if action == "" {
		action = "review"
	}
	record := func(summary string) {
		ref := fmt.Sprintf("%s%d", spec.requestPrefix, a.Number)
		recordMCPChange(ctx, conn.Target()+ref, fmt.Sprintf("%s %s %s %s", spec.name, strings.ToUpper(spec.requestKey), ref, summary), "/cases")
	}
	switch action {
	case "review":
		res, err := ops.SubmitPRReview(ctx, a.Number, port.GitHubPRReviewRequest{
			Event:    a.Event,
			Body:     a.Body,
			CommitID: a.CommitID,
			Comments: a.Comments,
		})
		if err != nil {
			return nil, err
		}
		record(fmt.Sprintf("리뷰 제출 (%s)", res.State))
		return map[string]any{"connector": conn.Name(), "repo": conn.Target(), "action": action, "review": res}, nil

	case "request_reviewers":
		if err := ops.RequestPRReviewers(ctx, a.Number, a.Reviewers, a.TeamReviewers); err != nil {
			return nil, err
		}
		record("리뷰어 요청")
		result := map[string]any{"connector": conn.Name(), "repo": conn.Target(), "action": action, "number": a.Number, "reviewers": a.Reviewers}
		if spec.supportsTeamReviewers {
			result["team_reviewers"] = a.TeamReviewers
		}
		return result, nil

	case "update":
		prBody := a.PRBody
		if prBody == nil && strings.TrimSpace(a.Body) != "" {
			b := a.Body
			prBody = &b
		}
		res, err := ops.UpdatePullRequest(ctx, a.Number, port.GitHubPRUpdateRequest{
			Title: a.Title,
			Body:  prBody,
			State: a.State,
			Base:  a.Base,
		})
		if err != nil {
			return nil, err
		}
		record("수정")
		return map[string]any{"connector": conn.Name(), "repo": conn.Target(), "action": action, spec.requestKey: res}, nil

	case "merge":
		res, err := ops.MergePullRequest(ctx, a.Number, port.GitHubPRMergeRequest{
			MergeMethod:   a.MergeMethod,
			CommitTitle:   a.CommitTitle,
			CommitMessage: a.CommitMessage,
			SHA:           a.SHA,
		})
		if err != nil {
			return nil, err
		}
		if res.Merged {
			record(fmt.Sprintf("병합 (%s)", a.MergeMethod))
		}
		return map[string]any{"connector": conn.Name(), "repo": conn.Target(), "action": action, "merge": res}, nil

	default:
		return nil, fmt.Errorf("unsupported action %q (expected review, request_reviewers, update, or merge)", action)
	}
}
