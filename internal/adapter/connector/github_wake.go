package connector

import (
	"encoding/json"
	"strings"

	"github.com/sayaya1090/nerv/internal/port"
)

// BackMergeWake is called only after verification and replay reservation.
func (*GitHubConnector) BackMergeWake(headers map[string]string, body []byte) (port.BackMergeWake, bool) {
	event := headerValueCaseInsensitive(headers, "X-GitHub-Event")
	var hint port.BackMergeWake
	if event != "workflow_run" && event != "pull_request_review" && event != "pull_request" {
		return hint, false
	}
	type pull struct {
		Number int
		Merged bool
		Head   struct{ SHA, Ref string }
		Base   struct{ Ref string }
	}
	var payload struct {
		Action     string
		Repository struct {
			FullName string `json:"full_name"`
		}
		PR  pull `json:"pull_request"`
		Run struct {
			ID   int64
			Path string
			SHA  string `json:"head_sha"`
			PRs  []pull `json:"pull_requests"`
		} `json:"workflow_run"`
	}
	if json.Unmarshal(body, &payload) != nil || payload.Repository.FullName == "" {
		return hint, false
	}
	hint.Repository = payload.Repository.FullName
	add := func(p pull) {
		hint.Pulls = append(hint.Pulls, port.PullRequestHint{Number: p.Number, Head: p.Head.Ref, Base: p.Base.Ref, Revision: p.Head.SHA})
	}
	if event == "workflow_run" {
		file, ok := strings.CutPrefix(payload.Run.Path, ".github/workflows/")
		if !ok || file == "" || payload.Action != "completed" {
			return hint, false
		}
		hint.Workflow, hint.RunID, hint.Revision = file, payload.Run.ID, payload.Run.SHA
		for _, p := range payload.Run.PRs {
			add(p)
		}
	} else {
		hint.Review = event == "pull_request_review"
		if !hint.Review && payload.Action != "synchronize" && !(payload.Action == "closed" && payload.PR.Merged) {
			return hint, false
		}
		add(payload.PR)
	}
	return hint, true
}
