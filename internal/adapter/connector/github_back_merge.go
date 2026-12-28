package connector

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"strconv"
	"strings"

	"github.com/sayaya1090/nerv/internal/core/delivery"
	"github.com/sayaya1090/nerv/internal/port"
)

func (g *GitHubConnector) DispatchBackMerge(ctx context.Context, id string, m delivery.BackMergeMilestone) (int64, error) {
	policy := m.ActionPolicy()
	if policy.Validate() != nil || policy.Repo != m.Repo || !g.prof.AllowOutboundPush || m.Repo != g.prof.Repo || m.Connector != g.Name() {
		return 0, errors.New("invalid back-merge connector")
	}
	var result struct {
		ID int64 `json:"workflow_run_id"`
	}
	inputs := map[string]string{"release": id, "intent": m.Intent, "attempt": strconv.Itoa(m.Attempt), "candidate": m.Candidate, "branch": m.Branch, "pr": strconv.Itoa(m.PRNumber)}
	inputs["expected_head"], inputs["expected_base"] = "-", "-"
	if m.Status == "merging" {
		if m.PRNumber <= 0 || !delivery.ValidCommitRevision(m.HeadSHA) || !delivery.ValidCommitRevision(m.BaseSHA) {
			return 0, errors.New("unbound merge attempt")
		}
		inputs["expected_head"], inputs["expected_base"] = m.HeadSHA, m.BaseSHA
	}
	err := g.doMethodResult(ctx, http.MethodPost, g.prof.APIBaseURL+"/repos/"+g.prof.Repo+"/actions/workflows/"+policy.Workflow+"/dispatches", map[string]any{"ref": policy.BaseBranch, "inputs": inputs, "return_run_details": true}, &result)
	return result.ID, err
}

type backRun struct {
	Attempt                         int `json:"run_attempt"`
	ID                              int64
	Path, Event, Status, Conclusion string
	Title                           string `json:"display_title"`
	Branch                          string `json:"head_branch"`
	Repository                      struct {
		FullName string `json:"full_name"`
	}
}

func (g *GitHubConnector) ObserveBackMerge(ctx context.Context, m delivery.BackMergeMilestone) (delivery.BackMergeMilestone, error) {
	policy := m.ActionPolicy()
	if policy.Validate() != nil || policy.Repo != m.Repo || m.Repo != g.prof.Repo || m.Connector != g.Name() {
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
		next := root + "workflows/" + policy.Workflow + "/runs?event=workflow_dispatch&branch=" + url.QueryEscape(policy.BaseBranch) + "&per_page=100"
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
	if run.ID <= 0 || m.RunID != 0 && m.RunID != run.ID || run.Title != title || run.Path != ".github/workflows/"+policy.Workflow || run.Branch != policy.BaseBranch || run.Event != "workflow_dispatch" || run.Repository.FullName != m.Repo {
		return m, errors.New("back-merge run not confirmed")
	}
	m.RunID = run.ID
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
		}
	}
	if _, err := g.doGETPage(ctx, fmt.Sprintf("%sruns/%d/jobs?filter=latest", root, run.ID), &jobs); err != nil {
		return m, err
	}
	var line string
	m.JobURL = ""
	for _, j := range jobs.Jobs {
		if run.Attempt <= 0 || j.RunID != run.ID || j.Attempt != run.Attempt {
			return m, errors.New("stale back-merge job")
		}
		if j.Name == "sync" && j.ID > 0 {
			if m.JobURL != "" || j.Conclusion != "success" && run.Conclusion == "success" {
				return m, errors.New("ambiguous or unsuccessful back-merge job")
			}
			m.JobURL = fmt.Sprintf("%s/job/%d", m.RunURL, j.ID)
		}
		if j.Conclusion == "success" && strings.HasPrefix(j.Name, "bm-result ") {
			if line != "" {
				return m, errors.New("duplicate back-merge result")
			}
			line = j.Name
		}
	}
	if run.Conclusion != "success" || line == "" {
		return m, nil
	}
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
