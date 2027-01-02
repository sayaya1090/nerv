package connector

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"maps"
	"net/http"
	"net/url"
	"os"
	"path"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/sayaya1090/nerv/internal/core/delivery"
	"github.com/sayaya1090/nerv/internal/port"
)

type ghWorkflowRun struct {
	ID         int64  `json:"id"`
	Name       string `json:"name"`
	Path       string `json:"path"` // e.g. ".github/workflows/ci.yml"
	HeadSHA    string `json:"head_sha"`
	Status     string `json:"status"`     // "queued" | "in_progress" | "completed" | "waiting" | "pending" | "requested"
	Conclusion string `json:"conclusion"` // "success" | "failure" | "cancelled" | "timed_out" | ...
	RunAttempt int    `json:"run_attempt"`
	HTMLURL    string `json:"html_url"`
	CreatedAt  string `json:"created_at"`
	UpdatedAt  string `json:"updated_at"`
	Repository struct {
		FullName string `json:"full_name"`
	} `json:"repository"`
}

// FetchLatestWorkflowStatus inspects the most recent GitHub Actions workflow runs on `g.prof.Repo`
// for standalone repository workflow monitoring (`nerv sync ci` and `/releases` repository workflow cards).
// Release readiness gates continue to use `FetchCommitCIStatus` bound strictly to an explicit `candidate_sha`.
func (g *GitHubConnector) FetchLatestWorkflowStatus(ctx context.Context) (string, []delivery.CIWorkflowCheck, error) {
	if authEnv := strings.TrimSpace(g.prof.AuthEnv); authEnv != "" && strings.TrimSpace(os.Getenv(authEnv)) == "" {
		return "", nil, fmt.Errorf("missing credential env %s for connector %q", authEnv, g.prof.Name)
	}
	runsURL := fmt.Sprintf("%s/repos/%s/actions/runs?per_page=25", g.prof.APIBaseURL, g.prof.Repo)
	var resp struct {
		WorkflowRuns []ghWorkflowRun `json:"workflow_runs"`
	}
	if _, err := g.doGETPage(ctx, runsURL, &resp); err != nil {
		return "", nil, err
	}
	var latestSHA string
	for _, r := range resp.WorkflowRuns {
		if r.Repository.FullName != "" && !strings.EqualFold(strings.TrimSpace(r.Repository.FullName), g.prof.Repo) {
			continue
		}
		if sha := strings.TrimSpace(r.HeadSHA); commitSHARe.MatchString(sha) {
			latestSHA = sha
			break
		}
	}
	if latestSHA == "" {
		wfs := slices.Clone(g.prof.RequiredWorkflows)
		checks := make([]delivery.CIWorkflowCheck, 0, len(wfs))
		for _, wf := range wfs {
			checks = append(checks, delivery.CIWorkflowCheck{
				Provider: "github",
				Repo:     g.prof.Repo,
				Workflow: wf,
				Status:   delivery.CIStatusMissing,
			})
		}
		return "", checks, nil
	}
	checks, err := g.FetchCommitCIStatus(ctx, latestSHA, g.prof.RequiredWorkflows)
	return latestSHA, checks, err
}

// FetchCommitCIStatus queries GitHub Actions workflow runs strictly bound to `(g.prof.Repo, workflow, commitSHA)`.
// INVARIANTS:
//  1. Never accepts branch-latest runs: every returned run must match `g.prof.Repo` AND exact `head_sha == commitSHA`.
//  2. Re-runs / active runs are never masked by an older `success`: if ANY matching run for `(repo, workflow, sha)` is
//     still queued/in_progress/waiting/pending, its status is reported as `running`.
func (g *GitHubConnector) FetchCommitCIStatus(ctx context.Context, commitSHA string, requiredWorkflows []string) ([]delivery.CIWorkflowCheck, error) {
	return g.fetchCommitCI(ctx, commitSHA, requiredWorkflows, false)
}

// An event must not join a read started before the provider transition.
func (g *GitHubConnector) FetchLiveCommitCIStatus(ctx context.Context, sha string) ([]delivery.CIWorkflowCheck, error) {
	return g.fetchCommitCI(ctx, sha, nil, true)
}
func (g *GitHubConnector) fetchCommitCI(ctx context.Context, commitSHA string, requiredWorkflows []string, live bool) ([]delivery.CIWorkflowCheck, error) {
	cleanSHA := strings.TrimSpace(commitSHA)
	if !commitSHARe.MatchString(cleanSHA) {
		return nil, fmt.Errorf("%w: invalid commit_sha %q", ErrInvalidExternalTarget, commitSHA)
	}
	workflows := slices.Clone(requiredWorkflows)
	if len(workflows) == 0 {
		workflows = slices.Clone(g.prof.RequiredWorkflows)
	}
	const perPage = 100
	baseURL := fmt.Sprintf("%s/repos/%s/actions/runs?head_sha=%s&per_page=%d",
		g.prof.APIBaseURL, g.prof.Repo, url.QueryEscape(cleanSHA), perPage)

	var allRuns []ghWorkflowRun
	seenID := make(map[int64]bool)
	nextURL := baseURL + "&page=1"
	for page := 1; page <= maxConnectorSyncPages && nextURL != ""; page++ {
		var resp struct {
			WorkflowRuns []ghWorkflowRun `json:"workflow_runs"`
		}
		var linkNext string
		var err error
		if live {
			req, e := http.NewRequestWithContext(ctx, http.MethodGet, nextURL, nil)
			if e != nil {
				return nil, e
			}
			g.applyHeaders(req)
			linkNext, _, err = g.readPage(req, githubReadKey(req), &resp)
		} else {
			linkNext, err = g.sharedPage(ctx, nextURL, &resp, false)
		}
		if err != nil {
			return nil, err
		}
		added := 0
		for _, r := range resp.WorkflowRuns {
			if r.ID <= 0 || seenID[r.ID] {
				continue
			}
			seenID[r.ID] = true
			// Hard SHA & repository guard: discard any run whose head_sha or repository does not match!
			if !strings.EqualFold(strings.TrimSpace(r.HeadSHA), cleanSHA) {
				continue
			}
			if r.Repository.FullName != "" && !strings.EqualFold(strings.TrimSpace(r.Repository.FullName), g.prof.Repo) {
				continue
			}
			allRuns = append(allRuns, r)
			added++
		}
		if linkNext != "" && added > 0 {
			nextURL = linkNext
			continue
		}
		if len(resp.WorkflowRuns) < perPage || added == 0 {
			break
		}
		nextURL = fmt.Sprintf("%s&page=%d", baseURL, page+1)
	}

	if len(workflows) == 0 {
		// Discover distinct workflows executed on this exact SHA if none were explicitly listed.
		for _, r := range allRuns {
			wf := ghCanonicalWorkflowName(r)
			if wf != "" && !slices.Contains(workflows, wf) {
				workflows = append(workflows, wf)
			}
		}
	}

	return g.workflowChecks(cleanSHA, workflows, allRuns), nil
}

func (g *GitHubConnector) workflowChecks(cleanSHA string, workflows []string, allRuns []ghWorkflowRun) []delivery.CIWorkflowCheck {
	checks := make([]delivery.CIWorkflowCheck, 0, len(workflows))
	for _, wf := range workflows {
		var activeRun *ghWorkflowRun
		var latestCompleted *ghWorkflowRun
		for i := range allRuns {
			r := allRuns[i]
			if !ghRunMatchesWorkflow(r, wf) {
				continue
			}
			if ghRunIsInProgress(r.Status) {
				if activeRun == nil || ghRunNewer(r, *activeRun) {
					rCopy := r
					activeRun = &rCopy
				}
				continue
			}
			if latestCompleted == nil || ghRunNewer(r, *latestCompleted) {
				rCopy := r
				latestCompleted = &rCopy
			}
		}
		chk := delivery.CIWorkflowCheck{
			Provider:  "github",
			Repo:      g.prof.Repo,
			Workflow:  wf,
			CommitSHA: cleanSHA,
			Status:    delivery.CIStatusMissing,
		}
		switch {
		case activeRun != nil:
			chk.Status = delivery.CIStatusRunning
			chk.Conclusion = strings.ToLower(strings.TrimSpace(activeRun.Status))
			chk.RunID = strconv.FormatInt(activeRun.ID, 10)
			chk.Attempt = activeRun.RunAttempt
			chk.CompletedAt = firstNonEmpty(activeRun.UpdatedAt, activeRun.CreatedAt)
			chk.RunURL = delivery.SanitizeExternalHTTPURL(activeRun.HTMLURL)
		case latestCompleted != nil:
			concl := strings.ToLower(strings.TrimSpace(latestCompleted.Conclusion))
			chk.Conclusion = concl
			chk.RunID = strconv.FormatInt(latestCompleted.ID, 10)
			chk.Attempt = latestCompleted.RunAttempt
			chk.CompletedAt = firstNonEmpty(latestCompleted.UpdatedAt, latestCompleted.CreatedAt)
			chk.RunURL = delivery.SanitizeExternalHTTPURL(latestCompleted.HTMLURL)
			switch concl {
			case "success":
				chk.Status = delivery.CIStatusPassed
			case "cancelled", "skipped":
				chk.Status = delivery.CIStatusCancelled
			default:
				chk.Status = delivery.CIStatusFailed
			}
		}
		checks = append(checks, chk)
	}
	return checks
}

func ghCanonicalWorkflowName(r ghWorkflowRun) string {
	if clean := strings.TrimSpace(r.Name); clean != "" {
		return clean
	}
	if p := strings.TrimSpace(r.Path); p != "" {
		return path.Base(p)
	}
	return ""
}

func ghRunMatchesWorkflow(r ghWorkflowRun, target string) bool {
	want := strings.TrimSpace(target)
	if want == "" {
		return false
	}
	if strings.EqualFold(strings.TrimSpace(r.Name), want) {
		return true
	}
	p := strings.TrimSpace(r.Path)
	if p != "" && (strings.EqualFold(p, want) || strings.EqualFold(path.Base(p), want)) {
		return true
	}
	return false
}

func ghRunIsInProgress(status string) bool {
	switch strings.ToLower(strings.TrimSpace(status)) {
	case "completed":
		return false
	case "in_progress", "queued", "waiting", "pending", "requested":
		return true
	default:
		return strings.TrimSpace(status) != ""
	}
}

func ghRunNewer(a, b ghWorkflowRun) bool {
	if a.ID != b.ID {
		return a.ID > b.ID
	}
	if a.RunAttempt != b.RunAttempt {
		return a.RunAttempt > b.RunAttempt
	}
	return a.UpdatedAt > b.UpdatedAt
}

// FetchReleaseJobs reads the latest attempt for an exact workflow run. A skipped
// matrix job is not evidence that its platform was tested.
func (g *GitHubConnector) FetchReleaseJobs(ctx context.Context, check delivery.CIWorkflowCheck) (map[string]bool, error) {
	id, err := strconv.ParseInt(check.RunID, 10, 64)
	if err != nil || id <= 0 {
		return nil, errors.New("invalid workflow run ID")
	}
	runPath := fmt.Sprintf("%s/repos/%s/actions/runs/%d", g.prof.APIBaseURL, g.prof.Repo, id)
	if check.Attempt > 0 {
		runPath += fmt.Sprintf("/attempts/%d", check.Attempt)
	}
	jobs := map[string]bool{}
	for page := 1; page <= maxConnectorSyncPages; page++ {
		var data struct {
			Jobs []struct{ Name, Conclusion string } `json:"jobs"`
		}
		endpoint := fmt.Sprintf("%s/jobs?per_page=100&page=%d", runPath, page)
		if _, err := g.doGETPage(ctx, endpoint, &data); err != nil {
			return nil, err
		}
		for _, job := range data.Jobs {
			passed := job.Conclusion == "success"
			if prev, found := jobs[job.Name]; found {
				passed = prev && passed
			}
			jobs[job.Name] = passed
		}
		if len(data.Jobs) < 100 {
			return jobs, nil
		}
	}
	return nil, errors.New("workflow job list is incomplete")
}

// DispatchReleaseWorkflow uses the configured branch only when it still points
// to the candidate. A branch moving after dispatch cannot satisfy the SHA gate.
func (g *GitHubConnector) DispatchReleaseWorkflow(ctx context.Context, workflow, branch, sha string, inputs map[string]string) error {
	_, err := g.dispatchRelease(ctx, workflow, branch, sha, inputs, false)
	return err
}
func (g *GitHubConnector) FetchReleaseRun(ctx context.Context, workflow, sha, runID string) (delivery.CIWorkflowCheck, error) {
	id, err := strconv.ParseInt(runID, 10, 64)
	if err != nil || id <= 0 {
		return delivery.CIWorkflowCheck{}, fmt.Errorf("invalid run ID")
	}
	var run ghWorkflowRun
	_, err = g.doGETPage(ctx, fmt.Sprintf("%s/repos/%s/actions/runs/%d", g.prof.APIBaseURL, g.prof.Repo, id), &run)
	if err != nil {
		return delivery.CIWorkflowCheck{}, err
	}
	if run.ID != id || !strings.EqualFold(run.HeadSHA, sha) || !strings.EqualFold(run.Repository.FullName, g.prof.Repo) || !ghRunMatchesWorkflow(run, workflow) {
		return delivery.CIWorkflowCheck{}, fmt.Errorf("unexpected workflow run identity")
	}
	return g.workflowChecks(sha, []string{workflow}, []ghWorkflowRun{run})[0], nil
}

func (g *GitHubConnector) DispatchReleaseRun(ctx context.Context, workflow, branch, sha string, inputs map[string]string) (string, error) {
	return g.dispatchRelease(ctx, workflow, branch, sha, inputs, true)
}

func (g *GitHubConnector) ensureCandidateTag(ctx context.Context, sha string) (string, error) {
	cleanSHA := strings.TrimSpace(sha)
	if !delivery.ValidCommitRevision(cleanSHA) {
		return "", errors.New("workflow ref no longer matches candidate SHA")
	}
	tag := "nerv-candidate-" + strings.ToLower(cleanSHA[:12])
	var existing struct {
		Object struct {
			SHA string `json:"sha"`
		} `json:"object"`
	}
	if _, err := g.doGETPage(ctx, fmt.Sprintf("%s/repos/%s/git/ref/tags/%s", g.prof.APIBaseURL, g.prof.Repo, url.PathEscape(tag)), &existing); err == nil && existing.Object.SHA != "" {
		if !strings.EqualFold(existing.Object.SHA, cleanSHA) {
			return "", fmt.Errorf("candidate tag %s points to unexpected SHA", tag)
		}
		return tag, nil
	}
	if err := g.doPOST(ctx, fmt.Sprintf("%s/repos/%s/git/refs", g.prof.APIBaseURL, g.prof.Repo), map[string]string{
		"ref": "refs/tags/" + tag,
		"sha": cleanSHA,
	}); err != nil {
		return "", fmt.Errorf("pin candidate tag %s: %w", tag, err)
	}
	return tag, nil
}

func (g *GitHubConnector) dispatchRelease(ctx context.Context, workflow, branch, sha string, inputs map[string]string, details bool) (string, error) {
	if !g.prof.AllowOutboundPush {
		return "", errors.New("release workflow dispatch requires allow_outbound_push")
	}
	file := strings.TrimPrefix(workflow, ".github/workflows/")
	if file == "" || path.Base(file) != file || !(strings.HasSuffix(file, ".yml") || strings.HasSuffix(file, ".yaml")) {
		return "", errors.New("dispatch requires a workflow file name")
	}
	if strings.TrimSpace(sha) == "" {
		return "", errors.New("workflow ref no longer matches candidate SHA")
	}
	ref := branch
	var commit struct{ SHA string }
	if _, err := g.doGETPage(ctx, fmt.Sprintf("%s/repos/%s/commits/%s", g.prof.APIBaseURL, g.prof.Repo, url.PathEscape(branch)), &commit); err != nil || !strings.EqualFold(commit.SHA, sha) {
		// When the moving branch head has advanced past the release candidate SHA
		// (e.g. while promoting from staging to production), pin and dispatch an
		// immutable candidate tag pointing strictly to the inherited candidate SHA.
		tag, tagErr := g.ensureCandidateTag(ctx, sha)
		if tagErr != nil {
			if err != nil {
				return "", err
			}
			return "", tagErr
		}
		ref = tag
	}
	body := map[string]any{"ref": ref}
	if len(inputs) > 0 {
		body["inputs"] = inputs
	}
	endpoint := fmt.Sprintf("%s/repos/%s/actions/workflows/%s/dispatches", g.prof.APIBaseURL, g.prof.Repo, url.PathEscape(file))
	if !details {
		return "", g.doPOST(ctx, endpoint, body)
	}
	body["return_run_details"] = true
	var result struct {
		ID int64 `json:"workflow_run_id"`
	}
	if err := g.doMethodResult(ctx, http.MethodPost, endpoint, body, &result); err != nil {
		return "", err
	}
	if result.ID <= 0 {
		return "", errors.New("dispatch response missing run ID")
	}
	return strconv.FormatInt(result.ID, 10), nil
}

// Creation and recovery must agree on a single, complete PR response.
func decodePRConfirmation(r io.Reader, dst any) error {
	raw, err := io.ReadAll(io.LimitReader(r, maxConnectorResponseBytes+1))
	if err != nil || len(raw) > maxConnectorResponseBytes || json.Unmarshal(raw, dst) != nil {
		return errors.New("GitHub PR 응답 확인 불가")
	}
	return nil
}

// CreatePullRequest opens a GitHub Pull Request for a NERV-managed work branch, or reuses an
// existing open PR for the same (head, base) pair idempotently.
func (g *GitHubConnector) CreatePullRequest(ctx context.Context, req port.CreatePRRequest) (port.CreatedPR, error) {
	if !g.prof.AllowOutboundPush {
		return port.CreatedPR{}, errors.New("pull request creation requires allow_outbound_push")
	}
	head := strings.TrimSpace(req.HeadBranch)
	base := strings.TrimSpace(req.BaseBranch)
	title := strings.TrimSpace(req.Title)
	if head == "" || base == "" || title == "" {
		return port.CreatedPR{}, errors.New("head_branch, base_branch, and title are required")
	}
	payload := map[string]any{
		"title": title,
		"head":  head,
		"base":  base,
		"body":  req.Body,
		"draft": req.Draft,
	}
	b, err := json.Marshal(payload)
	if err != nil {
		return port.CreatedPR{}, err
	}
	fullURL := fmt.Sprintf("%s/repos/%s/pulls", g.prof.APIBaseURL, g.prof.Repo)
	httpReq, err := http.NewRequestWithContext(ctx, http.MethodPost, fullURL, bytes.NewReader(b))
	if err != nil {
		return port.CreatedPR{}, err
	}
	g.applyHeaders(httpReq)
	httpReq.Header.Set("Content-Type", "application/json")
	// Check the exact branch pair before every attempt, including after a
	// restart where a previous POST may have reached GitHub without a reply.
	owner, _, _ := strings.Cut(g.prof.Repo, "/")
	lookupURL := fmt.Sprintf("%s?state=open&head=%s&base=%s&per_page=5", fullURL, url.QueryEscape(owner+":"+head), url.QueryEscape(base))
	matches := func(pr ghPull) bool {
		return pr.Number > 0 && strings.TrimSpace(pr.HTMLURL) != "" && !pr.Merged && pr.State == "open" &&
			pr.Head.Ref == head && pr.Base.Ref == base &&
			strings.EqualFold(pr.Head.Repo.FullName, g.prof.Repo) && strings.EqualFold(pr.Base.Repo.FullName, g.prof.Repo)
	}
	lookup := func() (port.CreatedPR, error) {
		// Only a complete, fresh empty list permits a write. Do not reuse a
		// cached page or follow pagination for an exact branch pair.
		check, err := http.NewRequestWithContext(ctx, http.MethodGet, lookupURL, nil)
		if err != nil {
			return port.CreatedPR{}, err
		}
		g.applyHeaders(check)
		resp, err := g.doAPI(check)
		if err != nil {
			return port.CreatedPR{}, fmt.Errorf("기존 PR 확인 실패: %w", err)
		}
		defer resp.Body.Close()
		if resp.StatusCode != http.StatusOK || len(resp.Header.Values("Link")) != 0 {
			return port.CreatedPR{}, fmt.Errorf("기존 PR 목록 확인 불가: HTTP %d", resp.StatusCode)
		}
		var existing []ghPull
		if decodePRConfirmation(resp.Body, &existing) != nil || existing == nil {
			return port.CreatedPR{}, errors.New("기존 PR 목록 확인 불가")
		}
		if len(existing) == 0 {
			return port.CreatedPR{}, nil
		}
		pr := existing[0]
		if len(existing) != 1 || !matches(pr) {
			return port.CreatedPR{}, errors.New("기존 PR 저장소·브랜치·상태 불일치")
		}
		return port.CreatedPR{Number: pr.Number, URL: pr.HTMLURL, HeadRef: head, BaseRef: base, Reused: true}, nil
	}
	// Serialize the lookup and creation for a branch pair on this connector.
	// A concurrent caller must verify visibility using its own credentials.
	// An empty result during propagation must never cause a second POST.
	pair := [2]string{head, base}
	g.cacheMu.Lock()
	if pending := g.prCreates[pair]; pending != nil {
		g.cacheMu.Unlock()
		select {
		case <-ctx.Done():
			return port.CreatedPR{}, ctx.Err()
		case <-pending:
			pr, err := lookup()
			if err == nil && !pr.Reused {
				err = errors.New("동시 생성 요청 후 기존 PR을 확인할 수 없습니다")
			}
			return pr, err
		}
	}
	if g.prCreates == nil {
		g.prCreates = make(map[[2]string]chan struct{})
	}
	done := make(chan struct{})
	g.prCreates[pair] = done
	until := g.prRecheckUntil[pair]
	g.cacheMu.Unlock()
	recheckOnly := g.now().Before(until)
	var mayHaveCreated bool
	defer func() {
		now := g.now()
		g.cacheMu.Lock()
		if mayHaveCreated {
			// A later delivery may see an empty list even after a successful
			// POST. Retain only the pair and deadline, never credentials or PR data.
			if g.prRecheckUntil == nil {
				g.prRecheckUntil = make(map[[2]string]time.Time)
			}
			maps.DeleteFunc(g.prRecheckUntil, func(_ [2]string, expiry time.Time) bool {
				return !now.Before(expiry)
			})
			g.prRecheckUntil[pair] = now.Add(time.Minute)
		}
		delete(g.prCreates, pair)
		close(done)
		g.cacheMu.Unlock()
	}()
	if pr, err := lookup(); err != nil || pr.Reused {
		return pr, err
	}
	if recheckOnly {
		return port.CreatedPR{}, fmt.Errorf("기존 PR 미확인 · %s까지 동일 브랜치 재조회만 허용", until.UTC().Format(time.RFC3339Nano))
	}
	recoverPR := func(cause error) (port.CreatedPR, error) {
		if pr, e := lookup(); e != nil {
			return port.CreatedPR{}, errors.Join(cause, e)
		} else if pr.Reused {
			return pr, nil
		}
		return port.CreatedPR{}, fmt.Errorf("기존 PR 미확인 · 동일 브랜치 확인 후 재시도: %w", cause)
	}
	resp, err := g.doAPI(httpReq)
	if err != nil {
		_, blocked := err.(*githubRequestBlock)
		mayHaveCreated = !blocked
		if blocked || ctx.Err() != nil {
			return port.CreatedPR{}, err
		}
		return recoverPR(err)
	}
	defer resp.Body.Close()
	if resp.StatusCode >= 200 && resp.StatusCode < 300 {
		mayHaveCreated = true
		var created ghPull
		if (resp.StatusCode != http.StatusCreated && resp.StatusCode != http.StatusOK) || decodePRConfirmation(resp.Body, &created) != nil || !matches(created) {
			return recoverPR(errors.New("GitHub PR 생성 응답 확인 불가"))
		}
		return port.CreatedPR{Number: created.Number, URL: created.HTMLURL, HeadRef: head, BaseRef: base}, nil
	}
	if resp.StatusCode == http.StatusUnprocessableEntity || resp.StatusCode == http.StatusRequestTimeout || resp.StatusCode >= 500 {
		mayHaveCreated = true
		return recoverPR(fmt.Errorf("github API POST failed: HTTP %d", resp.StatusCode))
	}
	return port.CreatedPR{}, fmt.Errorf("github API POST %s failed: HTTP %d", RedactedOrigin(fullURL), resp.StatusCode)
}
