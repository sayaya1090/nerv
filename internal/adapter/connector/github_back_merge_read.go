package connector

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"strings"

	"github.com/sayaya1090/nerv/internal/core/delivery"
	"github.com/sayaya1090/nerv/internal/port"
)

type backRef struct {
	SHA, Ref string
	Repo     struct {
		FullName string `json:"full_name"`
	}
}
type backPull struct {
	Number                   int
	Head, Base               backRef
	State, Body              string
	Merged, Draft, Mergeable bool
	MergeState               string `json:"mergeable_state"`
	MergeSHA                 string `json:"merge_commit_sha"`
}
type backCI struct {
	Path    string
	ID      int64
	Attempt int    `json:"run_attempt"`
	Head    string `json:"head_sha"`
	Repo    struct {
		FullName string `json:"full_name"`
	} `json:"head_repository"`
	PRs                       []backPull `json:"pull_requests"`
	Event, Status, Conclusion string
}

// InspectBackMerge uses only the connector's read access. The environment
// token and the only merge operation remain inside the trusted workflow.
func (g *GitHubConnector) InspectBackMerge(ctx context.Context, id string, m delivery.BackMergeMilestone) (port.BackMergeObservation, error) {
	o := port.BackMergeObservation{Status: "ci_unknown", PRNumber: m.PRNumber}
	base, workflow := m.BaseBranch, m.CIWorkflow
	if base == "" && workflow == "" && m.Workflow == "" {
		base, workflow = "main", "ci.yml"
	}
	owner, name, ok := strings.Cut(m.Repo, "/")
	if !ok || m.Repo != g.prof.Repo || m.Connector != g.Name() || base == "" || workflow == "" || strings.ContainsAny(workflow, "/?#") || m.PRNumber < 0 || !delivery.ValidCommitRevision(m.Candidate) {
		return o, errors.New("unbound back-merge observation")
	}
	if m.Verification != "" && m.Verification != delivery.BackMergeGitHub && m.Verification != delivery.BackMergeNervCI {
		return o, errors.New("unknown back-merge verification")
	}
	get := g.backMergeReader(ctx)
	stop := func(status string) (port.BackMergeObservation, error) { o.Status = status; return o, nil }
	marker := "NERV back-merge " + id + " " + m.Candidate + " " + m.Intent
	if m.PRNumber == 0 {
		// Creation can succeed even when the runner never receives its response.
		var matches []backPull
		if err := get("/pulls?state=all&per_page=100&base="+url.QueryEscape(base)+"&head="+url.QueryEscape(owner+":"+m.Branch), &matches); err != nil {
			return o, err
		}
		if matches == nil {
			return stop("ci_unknown")
		}
		for _, pr := range matches {
			if pr.Body != marker {
				if pr.State == "open" {
					return stop("binding_error")
				}
				continue
			}
			if m.PRNumber != 0 || pr.Number <= 0 {
				return stop("binding_error")
			}
			m.PRNumber = pr.Number
		}
		if m.PRNumber == 0 {
			return stop("pr_absent")
		}
	}
	var p backPull
	if err := get(fmt.Sprintf("/pulls/%d", m.PRNumber), &p); err != nil {
		return o, err
	}
	if p.Number != m.PRNumber || p.Head.Repo.FullName != m.Repo || p.Base.Repo.FullName != m.Repo || p.Base.Ref != base || p.Head.Ref != m.Branch || p.Body != marker || !delivery.ValidCommitRevision(p.Head.SHA) || !delivery.ValidCommitRevision(p.Base.SHA) {
		return stop("binding_error")
	}
	o.PRNumber = p.Number
	o.HeadSHA, o.BaseSHA = p.Head.SHA, p.Base.SHA
	if p.Merged {
		if !delivery.ValidCommitRevision(p.MergeSHA) {
			return stop("ci_unknown")
		}
		o.MergeSHA = p.MergeSHA
		return stop("merged")
	}
	if p.State != "open" {
		return stop("closed")
	}
	if m.HeadSHA != "" && (m.HeadSHA != o.HeadSHA || m.BaseSHA != o.BaseSHA) {
		return stop("changed")
	}
	if o.HeadSHA != m.Candidate {
		var diff struct {
			Status    string
			Behind    *int    `json:"behind_by"`
			MergeBase backRef `json:"merge_base_commit"`
		}
		if err := get("/compare/"+m.Candidate+"..."+o.HeadSHA, &diff); err != nil {
			return o, err
		}
		if diff.Status != "ahead" || diff.Behind == nil || *diff.Behind != 0 || diff.MergeBase.SHA != m.Candidate {
			return stop("candidate_missing")
		}
	}
	if p.MergeState == "dirty" {
		return stop("conflict")
	}
	if p.MergeState == "behind" {
		return stop("behind")
	}
	if p.Draft {
		return stop("protected")
	}
	status, err := verifyBackMergeRun(get, m, &o)
	if err != nil || status != "ready" {
		o.Status = status
		return o, err
	}
	// Query by PR again after checking CI. Missing reviewDecision differs
	// from GraphQL null (no required review rule).
	const query = `query($owner:String!,$name:String!,$n:Int!){repository(owner:$owner,name:$name){pullRequest(number:$n){headRefOid baseRefOid reviewDecision mergeStateStatus}}}`
	var response struct {
		Errors []json.RawMessage
		Data   struct {
			Repository struct {
				PullRequest struct {
					HeadRefOid, BaseRefOid, MergeStateStatus string
					ReviewDecision                           json.RawMessage
				}
			}
		}
	}
	endpoint := g.prof.APIBaseURL + "/graphql"
	if strings.HasSuffix(g.prof.APIBaseURL, "/api/v3") {
		endpoint = strings.TrimSuffix(g.prof.APIBaseURL, "/v3") + "/graphql"
	}
	if err := g.doMethodResult(ctx, http.MethodPost, endpoint, map[string]any{"query": query, "variables": map[string]any{"owner": owner, "name": name, "n": p.Number}}, &response); err != nil {
		return o, err
	}
	pr := response.Data.Repository.PullRequest
	if len(response.Errors) > 0 || !delivery.ValidCommitRevision(pr.HeadRefOid) || !delivery.ValidCommitRevision(pr.BaseRefOid) {
		return stop("ci_unknown")
	}
	if pr.HeadRefOid != o.HeadSHA || pr.BaseRefOid != o.BaseSHA {
		return stop("changed")
	}
	switch string(pr.ReviewDecision) {
	case `"CHANGES_REQUESTED"`, `"REVIEW_REQUIRED"`:
		return stop("approval")
	case `"APPROVED"`, "null":
	default:
		return stop("ci_unknown")
	}
	if pr.MergeStateStatus == "BEHIND" {
		return stop("behind")
	}
	if pr.MergeStateStatus == "DIRTY" {
		return stop("conflict")
	}
	if p.MergeState == "blocked" || pr.MergeStateStatus == "BLOCKED" {
		return stop("protected")
	}
	if p.MergeState == "unstable" || pr.MergeStateStatus == "UNSTABLE" {
		var checks struct {
			Checks []struct{ Status, Conclusion string } `json:"check_runs"`
		}
		if err := get("/commits/"+o.HeadSHA+"/check-runs?per_page=100", &checks); err != nil {
			return o, err
		}
		running := false
		for _, check := range checks.Checks {
			switch check.Conclusion {
			case "failure", "timed_out", "cancelled", "action_required":
				return stop("ci_failed")
			}
			running = running || check.Status != "completed"
		}
		if running {
			return stop("ci_running")
		}
		return stop("ci_unknown")
	}
	if !p.Mergeable || p.MergeState != "clean" || pr.MergeStateStatus != "CLEAN" {
		return stop("checking")
	}
	return stop("ready")
}

// Incomplete pages cannot prove the last run or unique required job.
func (g *GitHubConnector) backMergeReader(ctx context.Context) func(string, any) error {
	root := g.prof.APIBaseURL + "/repos/" + g.prof.Repo
	return func(path string, out any) error {
		next, err := g.doGETPage(ctx, root+path, out)
		if err == nil && next != "" {
			return errors.New("incomplete back-merge evidence")
		}
		return err
	}
}

func verifyBackMergeRun(get func(string, any) error, m delivery.BackMergeMilestone, o *port.BackMergeObservation) (string, error) {
	strict := m.Verification == delivery.BackMergeNervCI
	if strict {
		if !delivery.ValidBackWorkflow(m.CIWorkflow) || strings.TrimSpace(m.RequiredCheck) == "" {
			return "binding_error", nil
		}
		// Compare immutable revisions, never moving branch names.
		file := ".github/workflows/" + m.CIWorkflow
		var trusted string
		for _, rev := range []string{o.BaseSHA, o.HeadSHA} {
			var blob struct{ Type, Path, SHA string }
			if err := get("/contents/"+file+"?ref="+rev, &blob); err != nil {
				return "ci_unknown", err
			}
			if blob.Type != "file" || blob.Path != file || !delivery.ValidCommitRevision(blob.SHA) {
				return "ci_unknown", nil
			}
			if trusted != "" && blob.SHA != trusted {
				return "binding_error", nil
			}
			trusted = blob.SHA
		}
	}
	latest, status, err := latestBackMergeRun(get, m, o)
	if err != nil || status != "ready" {
		return status, err
	}
	var jobs struct {
		Total *int `json:"total_count"`
		Jobs  []struct {
			Name, Status, Conclusion string
			ID                       int64  `json:"run_id"`
			Attempt                  int    `json:"run_attempt"`
			Head                     string `json:"head_sha"`
		}
	}
	if err := get(fmt.Sprintf("/actions/runs/%d/jobs?filter=latest&per_page=100", latest.ID), &jobs); err != nil {
		return "ci_unknown", err
	}
	if strict && (jobs.Total == nil || *jobs.Total != len(jobs.Jobs)) {
		return "ci_unknown", nil
	}
	gates := 0
	for _, j := range jobs.Jobs {
		if j.Name != m.CheckName() {
			continue
		}
		gates++
		if j.ID != latest.ID || j.Attempt != latest.Attempt || j.Head != o.HeadSHA {
			return "ci_unknown", nil
		}
		if j.Status != "completed" {
			return "ci_running", nil
		}
		if j.Conclusion == "" {
			return "ci_unknown", nil
		}
		if j.Conclusion != "success" {
			return "ci_failed", nil
		}
	}
	if gates != 1 {
		return "ci_unknown", nil
	}

	if strict {
		// A rerun can start while the job list is being fetched.
		current, status, err := latestBackMergeRun(get, m, o)
		if err != nil || status != "ready" {
			return status, err
		}
		if current.ID != latest.ID || current.Attempt != latest.Attempt {
			return "ci_unknown", nil
		}
	}
	return "ready", nil
}

func latestBackMergeRun(get func(string, any) error, m delivery.BackMergeMilestone, o *port.BackMergeObservation) (backCI, string, error) {
	strict := m.Verification == delivery.BackMergeNervCI
	var runs struct {
		Total *int     `json:"total_count"`
		Runs  []backCI `json:"workflow_runs"`
	}
	if err := get("/actions/workflows/"+url.PathEscape(m.CIFile())+"/runs?event=pull_request&head_sha="+o.HeadSHA+"&per_page=100", &runs); err != nil {
		return backCI{}, "ci_unknown", err
	}
	if runs.Runs == nil || strict && (runs.Total == nil || *runs.Total != len(runs.Runs)) {
		return backCI{}, "ci_unknown", nil
	}
	var latest backCI
	var linked backPull
	seen := make(map[int64]bool)
	for _, run := range runs.Runs {
		if run.Head != o.HeadSHA || run.Event != "pull_request" || run.Repo.FullName != m.Repo {
			if strict {
				return backCI{}, "ci_unknown", nil
			}
			continue
		}
		if strict && (run.Path != ".github/workflows/"+m.CIFile() || len(run.PRs) == 0) {
			return backCI{}, "ci_unknown", nil
		}
		for _, pr := range run.PRs {
			if pr.Number != o.PRNumber {
				continue
			}
			if run.ID <= 0 || seen[run.ID] {
				return backCI{}, "ci_unknown", nil
			}
			seen[run.ID] = true
			if run.ID > latest.ID {
				latest, linked = run, pr
			}
		}
	}
	if latest.ID == 0 {
		return backCI{}, "ci_missing", nil
	}
	o.CIURL = fmt.Sprintf("https://github.com/%s/actions/runs/%d", m.Repo, latest.ID)
	if latest.Attempt <= 0 || linked.Head.SHA != o.HeadSHA || linked.Base.Ref != m.Base() || strict && linked.Head.Ref != m.Branch || !delivery.ValidCommitRevision(linked.Base.SHA) {
		return backCI{}, "ci_unknown", nil
	}
	if linked.Base.SHA != o.BaseSHA {
		return backCI{}, "behind", nil
	}
	if latest.Status != "completed" {
		return backCI{}, "ci_running", nil
	}
	if latest.Conclusion == "" {
		return backCI{}, "ci_unknown", nil
	}
	if latest.Conclusion != "success" {
		return backCI{}, "ci_failed", nil
	}
	return latest, "ready", nil
}

// VerifyBackMergeCI checks the exact PR snapshot supplied by the case merger.
// The caller must re-read the PR before issuing a SHA-bound merge.
func (g *GitHubConnector) VerifyBackMergeCI(ctx context.Context, p delivery.BackMergePolicy, pr port.GitHubPRDetail) error {
	if p.BackMergeVerification != delivery.BackMergeNervCI || p.Validate() != nil || p.BackMergeMode == "disabled" ||
		p.Connector != g.Name() || p.Repo != g.prof.Repo || !delivery.ValidBackBranch(p.Base) || !delivery.ValidBackBranch(p.Branch) || p.Base == p.Branch ||
		pr.Number <= 0 || pr.HeadRepo != p.Repo || pr.HeadRef != p.Branch || pr.BaseRef != p.Base || !delivery.ValidCommitRevision(pr.HeadSHA) || !delivery.ValidCommitRevision(pr.BaseSHA) {
		return errors.New("binding_error")
	}
	if pr.State != "open" || pr.Draft || pr.Merged || pr.Mergeable == nil || !*pr.Mergeable || pr.MergeableState != "clean" {
		return errors.New("protected")
	}
	m := delivery.BackMergeMilestone{Verification: p.BackMergeVerification, Repo: p.Repo, Branch: p.Branch, BaseBranch: p.Base, CIWorkflow: p.BackMergeCI, RequiredCheck: p.BackMergeCheck}
	o := port.BackMergeObservation{PRNumber: pr.Number, HeadSHA: pr.HeadSHA, BaseSHA: pr.BaseSHA}
	status, err := verifyBackMergeRun(g.backMergeReader(ctx), m, &o)
	if err != nil {
		return errors.New("ci_unknown")
	}
	if status != "ready" {
		return errors.New(status)
	}
	return nil
}
