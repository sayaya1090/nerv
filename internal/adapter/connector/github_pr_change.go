package connector

import (
	"encoding/json"
	"strings"
	"time"

	"github.com/sayaya1090/nerv/internal/port"
)

type githubChangeObject struct {
	Number    int
	HeadSHA   string                 `json:"head_sha"`
	Updated   string                 `json:"updated_at"`
	Completed string                 `json:"completed_at"`
	PRs       []struct{ Number int } `json:"pull_requests"`
}

func (g *GitHubConnector) PullRequestChanges(headers map[string]string, body []byte) []port.PullRequestChange {
	var e struct {
		Repository struct {
			FullName string `json:"full_name"`
		}
		PR      githubChangeObject `json:"pull_request"`
		Run     githubChangeObject `json:"workflow_run"`
		Check   githubChangeObject `json:"check_run"`
		Suite   githubChangeObject `json:"check_suite"`
		SHA     string
		Updated string `json:"updated_at"`
	}
	if json.Unmarshal(body, &e) != nil || e.Repository.FullName == "" || !strings.EqualFold(e.Repository.FullName, g.Target()) {
		return nil
	}
	var obj githubChangeObject
	switch strings.ToLower(headerValueCaseInsensitive(headers, "X-GitHub-Event")) {
	case "pull_request":
		if e.PR.Number <= 0 {
			return nil
		}
		at, _ := time.Parse(time.RFC3339Nano, e.PR.Updated)
		return []port.PullRequestChange{{Number: e.PR.Number, ProviderAt: at}}
	case "workflow_run":
		obj = e.Run
	case "check_run":
		obj = e.Check
	case "check_suite":
		obj = e.Suite
	case "status":
		obj.HeadSHA = e.SHA
		obj.Updated = e.Updated
	default:
		return nil
	}
	if obj.Updated == "" {
		obj.Updated = obj.Completed
	}
	at, _ := time.Parse(time.RFC3339Nano, obj.Updated)
	var changes []port.PullRequestChange
	seen := map[int]bool{}
	for _, p := range obj.PRs {
		if p.Number > 0 && !seen[p.Number] {
			seen[p.Number] = true
			changes = append(changes, port.PullRequestChange{CIOnly: true, Number: p.Number, ProviderAt: at})
		}
	}
	if len(changes) == 0 && commitSHARe.MatchString(obj.HeadSHA) {
		changes = append(changes, port.PullRequestChange{CIOnly: true, HeadSHA: obj.HeadSHA, ProviderAt: at})
	}
	return changes
}
