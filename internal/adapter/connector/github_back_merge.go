package connector

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"regexp"
	"strconv"
	"strings"

	"github.com/sayaya1090/nerv/internal/core/delivery"
	"github.com/sayaya1090/nerv/internal/port"
)

var backLogin = regexp.MustCompile(`^[a-zA-Z0-9][a-zA-Z0-9-]*(\[bot\])?$`)

// A 404 for a single variable can also mean access denied. Only a complete
// repository list can establish absence. Never propagate variable values.
func (g *GitHubConnector) BackMergeActor(ctx context.Context) (string, string) {
	var viewer struct {
		Data   struct{ Viewer struct{ Login string } }
		Errors []any
	}
	endpoint := g.prof.APIBaseURL + "/graphql"
	if strings.HasSuffix(g.prof.APIBaseURL, "/api/v3") {
		endpoint = strings.TrimSuffix(g.prof.APIBaseURL, "/v3") + "/graphql"
	}
	if err := g.doMethodResult(ctx, http.MethodPost, endpoint, map[string]string{"query": "query { viewer { login } }"}, &viewer); err != nil || len(viewer.Errors) > 0 || !backLogin.MatchString(viewer.Data.Viewer.Login) {
		return "", "actor_unknown"
	}
	login := viewer.Data.Viewer.Login
	for page := 1; page <= maxConnectorSyncPages; page++ {
		var list struct {
			Total     *int `json:"total_count"`
			Variables []struct{ Name, Value string }
		}
		url := fmt.Sprintf("%s/repos/%s/actions/variables?per_page=100&page=%d", g.prof.APIBaseURL, g.prof.Repo, page)
		next, err := g.doGETPage(ctx, url, &list)
		if err != nil || list.Variables == nil || list.Total == nil {
			return login, "actor_unknown"
		}
		for _, v := range list.Variables {
			if v.Name != "NERV_DISPATCH_ACTOR" {
				continue
			}
			if strings.TrimSpace(v.Value) == "" {
				return login, "actor_missing"
			}
			matched := false
			for _, name := range strings.Split(v.Value, ",") {
				name = strings.TrimSpace(name)
				if !backLogin.MatchString(name) {
					return login, "actor_invalid"
				}
				matched = matched || strings.EqualFold(name, login)
			}
			if !matched {
				return login, "actor_mismatch"
			}
			return login, ""
		}
		if next == "" {
			if *list.Total == (page-1)*100+len(list.Variables) {
				return login, "actor_missing"
			}
			break
		}
		if len(list.Variables) != 100 {
			break
		}
	}
	return login, "actor_unknown"
}

func (g *GitHubConnector) DispatchBackMerge(ctx context.Context, id string, m delivery.BackMergeMilestone) (int64, error) {
	if m.Verification != "" && (m.MergeMethod != "merge" || m.Verification != delivery.BackMergeGitHub && m.Verification != delivery.BackMergeNervCI) {
		return 0, errors.New("invalid back-merge verification")
	}
	policy := m.ActionPolicy()
	if policy.Validate() != nil || policy.Repo != m.Repo || m.Updated <= 0 || !backLogin.MatchString(m.DispatchActor) || !m.Pending || m.Attempt < 1 || !g.prof.AllowOutboundPush || m.Repo != g.prof.Repo || m.Connector != g.Name() {
		return 0, errors.New("invalid back-merge connector")
	}
	var result struct {
		ID int64 `json:"workflow_run_id"`
	}
	inputs := map[string]string{"release": id, "intent": m.Intent, "attempt": strconv.Itoa(m.Attempt), "candidate": m.Candidate, "branch": m.Branch, "pr": strconv.Itoa(m.PRNumber)}
	if m.MergeMethod != "" {
		target, err := json.Marshal(struct {
			backTarget
			Verification string `json:"verification,omitempty"`
		}{backTarget{m.Repo, m.Base(), m.Workflow, m.CIWorkflow, m.RequiredCheck, m.MergeMethod}, m.Verification})
		if err != nil {
			return 0, err
		}
		inputs["target"] = string(target)
	}
	inputs["dispatch_actor"], inputs["requested_at"] = m.DispatchActor, strconv.FormatInt(m.Updated, 10)
	inputs["expected_head"], inputs["expected_base"] = "-", "-"
	if m.Status == "merging" {
		if m.PRNumber <= 0 || !delivery.ValidCommitRevision(m.HeadSHA) || !delivery.ValidCommitRevision(m.BaseSHA) {
			return 0, errors.New("unbound merge attempt")
		}
		inputs["expected_head"], inputs["expected_base"] = m.HeadSHA, m.BaseSHA
	}
	err := g.doMethodResult(ctx, http.MethodPost, g.prof.APIBaseURL+"/repos/"+g.prof.Repo+"/actions/workflows/"+m.ActionFile()+"/dispatches", map[string]any{"ref": m.Base(), "inputs": inputs, "return_run_details": true}, &result)
	return result.ID, err
}

type backRun struct {
	Actor                           struct{ Login string }
	TriggeringActor                 struct{ Login string } `json:"triggering_actor"`
	Attempt                         int                    `json:"run_attempt"`
	ID                              int64
	Path, Event, Status, Conclusion string
	Title                           string `json:"display_title"`
	Branch                          string `json:"head_branch"`
	Repository                      struct {
		FullName string `json:"full_name"`
	}
}

func (g *GitHubConnector) ObserveBackMerge(ctx context.Context, m delivery.BackMergeMilestone) (delivery.BackMergeMilestone, error) {
	binding := m.ActionPolicy()
	if binding.Validate() != nil || binding.Repo != m.Repo || m.Repo != g.prof.Repo || m.Connector != g.Name() {
		return m, errors.New("invalid back-merge connector")
	}
	root := g.prof.APIBaseURL + "/repos/" + g.prof.Repo + "/actions/"
	web := "https://github.com/" + g.prof.Repo
	title := fmt.Sprintf("bm-%s-%d", m.Intent, m.Attempt)
	var run backRun
	if m.RunID == 0 {
		var list struct {
			Runs []backRun `json:"workflow_runs"`
		}
		next := root + "workflows/" + m.ActionFile() + "/runs?event=workflow_dispatch&branch=" + url.QueryEscape(m.Base()) + "&per_page=100"
		for page := 0; page < maxConnectorSyncPages && next != ""; page++ {
			list.Runs = nil
			link, err := g.doGETPage(ctx, next, &list)
			if err != nil {
				return m, err
			}
			if list.Runs == nil {
				return m, errors.New("missing workflow run list")
			}
			for _, r := range list.Runs {
				if r.Title == title {
					if run.Title == title {
						return m, errors.New("ambiguous back-merge runs")
					}
					run = r
				}
			}
			if run.Title == title {
				break
			}
			if link == "" {
				return m, port.ErrBackMergeRunAbsent
			}
			next = link
		}
	} else if _, err := g.doGETPage(ctx, root+"runs/"+strconv.FormatInt(m.RunID, 10), &run); err != nil {
		return m, err
	}
	if m.Connector != g.Name() || m.Repo != g.prof.Repo || run.ID <= 0 || m.RunID != 0 && m.RunID != run.ID || run.Title != title || run.Path != ".github/workflows/"+m.ActionFile() || run.Branch != m.Base() || run.Event != "workflow_dispatch" || run.Repository.FullName != m.Repo {
		return m, errors.New("back-merge run not confirmed")
	}
	m.RunID = run.ID
	m.Actor, m.TriggeringActor = run.Actor.Login, run.TriggeringActor.Login
	m.RunURL = fmt.Sprintf("%s/actions/runs/%d", web, run.ID)
	if run.Status != "completed" {
		if m.Status == "merging" {
			return m, nil
		}
		m.Status = "running"
		if run.Status == "queued" || run.Status == "waiting" {
			m.Status = "queued"
		}
		return m, nil
	}
	m.Pending = false
	m.Status = "run_failed"
	var jobs struct {
		Jobs []struct {
			RunID            int64 `json:"run_id"`
			Attempt          int   `json:"run_attempt"`
			ID               int64
			Name, Conclusion string
			Steps            []struct{ Name, Conclusion string }
		}
	}
	if next, err := g.doGETPage(ctx, fmt.Sprintf("%sruns/%d/jobs?filter=latest", root, run.ID), &jobs); err != nil {
		return m, err
	} else if next != "" || len(jobs.Jobs) == 0 {
		return m, errors.New("incomplete back-merge jobs")
	}
	var line, syncResult, policy string
	authorized := false
	m.ReportSkipped = false
	m.JobURL = ""
	for _, j := range jobs.Jobs {
		if run.Attempt <= 0 || j.RunID != run.ID || j.Attempt != run.Attempt {
			return m, errors.New("stale back-merge job")
		}
		if j.Name == "authorize" && j.Conclusion == "success" {
			authorized = true
		}
		if j.Name == "authorize" && j.Conclusion != "success" {
			policy = "actor_unknown"
			for _, step := range j.Steps {
				if step.Conclusion == "failure" {
					switch step.Name {
					case "actor_missing", "actor_mismatch", "actor_invalid", "actor_expired", "actor_denied":
						policy = step.Name
					}
				}
			}
		}
		if j.Name == "sync" && j.ID > 0 {
			syncResult = j.Conclusion
			if m.JobURL != "" {
				return m, errors.New("ambiguous or unsuccessful back-merge job")
			}
			m.JobURL = fmt.Sprintf("%s/job/%d", m.RunURL, j.ID)
		}
		if j.Conclusion == "skipped" && (j.Name == "report" || strings.HasPrefix(j.Name, "bm-result")) {
			m.ReportSkipped = true
		}
		if j.Conclusion == "success" && strings.HasPrefix(j.Name, "bm-result ") {
			if line != "" {
				return m, errors.New("duplicate back-merge result")
			}
			line = j.Name
		}
	}
	switch {
	case run.Attempt != 1:
		m.Status = "actor_denied"
	case !backLogin.MatchString(m.Actor) || !backLogin.MatchString(m.TriggeringActor):
		m.Status = "actor_unknown"
	case !strings.EqualFold(m.Actor, m.TriggeringActor):
		m.Status = "actor_denied"
	case m.DispatchActor != "" && !strings.EqualFold(m.DispatchActor, m.Actor):
		m.Status = "actor_mismatch"
	case policy != "":
		m.Status = policy
	case syncResult == "skipped":
		m.Status = "sync_skipped"
	case syncResult == "success" && m.ReportSkipped:
		m.Status = "report_skipped"
	case syncResult == "success" && m.DispatchActor != "" && !authorized:
		m.Status = "actor_unknown"
	case syncResult == "success" && run.Conclusion == "success" && line != "":
		// The only path that can consume a result.
		return parseBackResult(m, line, web)
	}
	return m, nil
}

func parseBackResult(m delivery.BackMergeMilestone, line, web string) (delivery.BackMergeMilestone, error) {
	f := strings.Fields(line)
	if len(f) != 8 || m.JobURL == "" {
		return m, errors.New("missing action result")
	}
	pr, e := strconv.Atoi(f[2])
	ci, e2 := strconv.ParseInt(f[7], 10, 64)
	if e != nil || e2 != nil || pr < 0 || ci < 0 || m.PRNumber != 0 && pr != m.PRNumber || f[3] != "created" && f[3] != "reuse" {
		return m, errors.New("invalid PR binding")
	}
	for _, v := range f[4:7] {
		if v != "-" && !delivery.ValidCommitRevision(v) {
			return m, errors.New("invalid action SHA")
		}
	}
	// A stale SHA from a previous observation cannot fill in a missing proof.
	if (f[4] == "-") != (f[5] == "-") ||
		f[1] == "ready" && (pr == 0 || f[4] == "-" || ci == 0 || f[6] != "-") ||
		f[1] == "merged" && (pr == 0 || f[4] == "-" || f[6] == "-") ||
		f[1] == "contained" && (pr != 0 || f[6] != "-") {
		return m, errors.New("incomplete back-merge evidence")
	}
	m.Status = f[1]
	m.PRNumber = pr
	if pr > 0 {
		m.PRURL = fmt.Sprintf("%s/pull/%d", web, pr)
		m.Origin = f[3]
	}
	if f[4] != "-" {
		m.HeadSHA, m.BaseSHA = f[4], f[5]
	}
	if f[6] != "-" {
		m.MergeSHA = f[6]
	}
	m.CIURL = ""
	if ci > 0 {
		m.CIURL = fmt.Sprintf("%s/actions/runs/%d", web, ci)
	}
	return m, nil
}
