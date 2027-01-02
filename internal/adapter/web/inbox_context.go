package web

import (
	"context"
	"strings"

	"github.com/sayaya1090/nerv/internal/app"
	"github.com/sayaya1090/nerv/internal/core/caseflow"
	"github.com/sayaya1090/nerv/internal/core/delivery"
	"github.com/sayaya1090/nerv/internal/core/zone"
)

type inboxDecisionContext struct {
	Progress       *app.CaseProgress         `json:"progress,omitempty"`
	CaseDetails    string                    `json:"case_details,omitempty"`
	Todos          []inboxTodoItem           `json:"todos,omitempty"`
	PullRequests   []inboxPRItem             `json:"pull_requests,omitempty"`
	LatestSummary  string                    `json:"latest_summary,omitempty"`
	ProtectedPaths []string                  `json:"protected_paths,omitempty"`
	Release        *inboxReleaseContextBrief `json:"release,omitempty"`
}

type inboxTodoItem struct {
	Title  string `json:"title"`
	Status string `json:"status"`
}

type inboxPRItem struct {
	Number int    `json:"number,omitempty"`
	Repo   string `json:"repo,omitempty"`
	Title  string `json:"title,omitempty"`
	URL    string `json:"url,omitempty"`
}

type inboxReleaseContextBrief struct {
	ReleaseID        string                       `json:"release_id"`
	Version          string                       `json:"version,omitempty"`
	Title            string                       `json:"title,omitempty"`
	CandidateTargets []caseflow.ApprovalCandidate `json:"candidate_targets,omitempty"`
	CandidateBinding string                       `json:"candidate_binding,omitempty"`
	CandidateSHA     string                       `json:"candidate_sha,omitempty"`
	RollbackRef      string                       `json:"rollback_ref,omitempty"`
	IncludedCases    []inboxReleaseCaseBrief      `json:"included_cases,omitempty"`
	StageSummaries   []inboxReleaseStageSummary   `json:"stage_summaries,omitempty"`
}

type inboxReleaseCaseBrief struct {
	CaseID       string        `json:"case_id"`
	Goal         string        `json:"goal,omitempty"`
	State        string        `json:"state,omitempty"`
	PullRequests []inboxPRItem `json:"pull_requests,omitempty"`
}

type inboxReleaseStageSummary struct {
	StageID string `json:"stage_id"`
	State   string `json:"state,omitempty"`
	Passed  int    `json:"passed"`
	Total   int    `json:"total"`
}

func truncateRunes(s string, maxRunes int) string {
	s = strings.TrimSpace(s)
	if s == "" || maxRunes <= 0 {
		return s
	}
	r := []rune(s)
	if len(r) <= maxRunes {
		return s
	}
	return strings.TrimSpace(string(r[:maxRunes])) + "…"
}

func extractCasePRItems(c *caseflow.Case) []inboxPRItem {
	if c == nil {
		return nil
	}
	out := make([]inboxPRItem, 0, len(c.PullRequests))
	seen := make(map[string]struct{}, len(c.PullRequests))
	for _, pr := range c.PullRequests {
		key := pr.URL
		if key == "" && pr.Number > 0 {
			key = pr.Repo + "#" + strings.TrimSpace(pr.HeadBranch)
		}
		if key != "" {
			if _, dup := seen[key]; dup {
				continue
			}
			seen[key] = struct{}{}
		}
		out = append(out, inboxPRItem{
			Number: pr.Number,
			Repo:   strings.TrimSpace(pr.Repo),
			Title:  strings.TrimSpace(pr.Title),
			URL:    strings.TrimSpace(pr.URL),
		})
	}
	if len(out) == 0 && len(c.ExternalPRRefs) > 0 {
		for _, ref := range c.ExternalPRRefs {
			ref = strings.TrimSpace(ref)
			if ref == "" {
				continue
			}
			u := strings.TrimSpace(c.ExternalPRURLs[ref])
			out = append(out, inboxPRItem{Title: ref, URL: u})
		}
	}
	return out
}

func extractProtectedPathHints(it caseflow.DecisionItem) []string {
	if it.Kind != caseflow.KindProtectedPaths {
		return nil
	}
	candidates := []string{".github/workflows", ".git", ".nerv", "nerv.toml", "AGENTS.md", "CLAUDE.md"}
	combined := strings.Join(append([]string{it.BlockingImpact, it.RefID}, it.TriedAndEvidence...), "\n")
	var found []string
	for _, p := range candidates {
		if strings.Contains(combined, p) {
			found = append(found, p)
		}
	}
	return found
}

func (s *Server) buildInboxDecisionContext(
	ctx context.Context,
	z zone.Zone,
	workspaceID string,
	it caseflow.DecisionItem,
	cObj *caseflow.Case,
	allRels map[string]delivery.Release,
	caseCache map[string]*caseflow.Case,
) (inboxDecisionContext, bool) {
	var dc inboxDecisionContext

	if cObj != nil && (workspaceID == "" || cObj.WorkspaceID == workspaceID) && (z == zone.Secure || cObj.Zone == z) {
		dc.CaseDetails = truncateRunes(cObj.Details, 600)
		dc.PullRequests = extractCasePRItems(cObj)

		steps := s.svc.ListCaseSteps(cObj.ID, z, cObj.Zone)
		for _, st := range steps {
			if len(st.Todos) > 0 {
				for _, td := range st.Todos {
					if title := strings.TrimSpace(td.Title); title != "" {
						dc.Todos = append(dc.Todos, inboxTodoItem{Title: title, Status: string(td.Status)})
					}
					if len(dc.Todos) >= 10 {
						break
					}
				}
			} else if title := strings.TrimSpace(st.Title); title != "" {
				dc.Todos = append(dc.Todos, inboxTodoItem{Title: title, Status: string(st.Status)})
			}
			if len(dc.Todos) >= 10 {
				break
			}
		}

		if outputs, err := s.svc.ListCaseAgentOutputs(ctx, cObj.ID, z); err == nil && len(outputs) > 0 {
			latest := outputs[len(outputs)-1]
			parts := make([]string, 0, 2)
			if h := strings.TrimSpace(latest.Headline); h != "" {
				parts = append(parts, h)
			}
			if ex := strings.TrimSpace(latest.Excerpt); ex != "" && ex != strings.TrimSpace(latest.Headline) {
				parts = append(parts, ex)
			}
			dc.LatestSummary = truncateRunes(strings.Join(parts, " — "), 360)
		}
	}

	dc.ProtectedPaths = extractProtectedPathHints(it)

	if it.Kind == caseflow.KindDeployApprove || it.Kind == caseflow.KindMilestoneWaive || it.Kind == caseflow.KindReleaseFailureTriage {
		relID := strings.TrimSpace(it.RefID)
		if idx := strings.IndexByte(relID, ':'); idx > 0 {
			relID = strings.TrimSpace(relID[:idx])
		}
		if rel, ok := allRels[relID]; ok && (workspaceID == "" || rel.WorkspaceID == workspaceID) && (z == zone.Secure || rel.Zone == z) {
			cand := resolveInboxDeployCandidate(it, rel)
			rb := &inboxReleaseContextBrief{
				ReleaseID:        rel.ReleaseID,
				Version:          strings.TrimSpace(rel.Version),
				Title:            strings.TrimSpace(rel.Title),
				CandidateSHA:     cand.CandidateSHA,
				CandidateBinding: cand.CandidateBinding,
				CandidateTargets: cand.CandidateTargets,
				RollbackRef:      strings.TrimSpace(rel.Deployment.RollbackRef),
			}
			for _, cid := range rel.IncludedCases {
				cid = strings.TrimSpace(cid)
				if cid == "" {
					continue
				}
				inc, cached := caseCache[cid]
				if !cached {
					if loaded, lErr := s.svc.LoadCase(ctx, cid); lErr == nil {
						inc = loaded
					}
					caseCache[cid] = inc
				}
				if inc == nil || (workspaceID != "" && inc.WorkspaceID != workspaceID) || (z == zone.Open && inc.Zone != z) {
					continue
				}
				rb.IncludedCases = append(rb.IncludedCases, inboxReleaseCaseBrief{
					CaseID: cid, Goal: strings.TrimSpace(inc.Goal), State: string(inc.State), PullRequests: extractCasePRItems(inc),
				})
			}
			rb.StageSummaries = buildReleaseStageSummaries(rel)
			dc.Release = rb
		}
	}

	hasAny := dc.CaseDetails != "" || len(dc.Todos) > 0 || len(dc.PullRequests) > 0 ||
		dc.LatestSummary != "" || len(dc.ProtectedPaths) > 0 || dc.Release != nil
	return dc, hasAny
}

func buildReleaseStageSummaries(rel delivery.Release) []inboxReleaseStageSummary {
	type counts struct {
		passed int
		total  int
	}
	byStage := make(map[string]*counts)
	order := make([]string, 0, len(rel.TargetIDs)+2)
	addStage := func(id string) {
		if id == "" {
			return
		}
		if _, exists := byStage[id]; !exists {
			byStage[id] = &counts{}
			order = append(order, id)
		}
	}
	for _, tid := range rel.TargetIDs {
		addStage(strings.TrimSpace(tid))
	}
	defaultStage := strings.TrimSpace(rel.ProjectID)
	if defaultStage == "" {
		defaultStage = "release"
	}
	for _, ms := range rel.TestSchedule {
		sid := strings.TrimSpace(ms.StageID)
		if sid == "" {
			sid = defaultStage
		}
		addStage(sid)
		byStage[sid].total++
		if ms.Status == delivery.MilestonePassed || ms.Status == delivery.MilestoneWaived {
			byStage[sid].passed++
		}
	}
	if len(order) == 0 {
		return nil
	}
	out := make([]inboxReleaseStageSummary, 0, len(order))
	for _, sid := range order {
		c := byStage[sid]
		out = append(out, inboxReleaseStageSummary{
			StageID: sid,
			State:   string(rel.StageStates[sid]),
			Passed:  c.passed,
			Total:   c.total,
		})
	}
	return out
}

// resolvedInboxDeployCandidate unifies deploy candidate resolution for both the
// Inbox decision context brief and the CI report lookup so both always target
// the exact same commit SHA, multi-repo candidate targets, and binding digest.
type resolvedInboxDeployCandidate struct {
	CandidateSHA     string
	CandidateBinding string
	CandidateTargets []caseflow.ApprovalCandidate
	CICommitSHA      string
	CanInspectCI     bool
}

func resolveInboxDeployCandidate(it caseflow.DecisionItem, rel delivery.Release) resolvedInboxDeployCandidate {
	raw := strings.TrimSpace(it.TargetSHA256)
	if raw == "" {
		raw = strings.TrimSpace(rel.Deployment.CandidateSHA)
	}
	res := resolvedInboxDeployCandidate{
		CandidateTargets: append([]caseflow.ApprovalCandidate(nil), it.CandidateTargets...),
	}
	if strings.HasPrefix(raw, "cand:") {
		res.CandidateBinding = raw
		if len(res.CandidateTargets) == 0 {
			res.CandidateTargets = parseLegacyCandidateTargetsFromEvidence(it.TriedAndEvidence)
		}
		if raw == rel.Deployment.CandidateBindingHash() {
			ciSHA := strings.TrimSpace(rel.Deployment.CandidateSHA)
			if ciSHA != "" && !strings.HasPrefix(ciSHA, "cand:") {
				res.CICommitSHA = ciSHA
				res.CanInspectCI = true
			}
		}
		return res
	}
	res.CandidateSHA = raw
	if raw != "" {
		res.CICommitSHA = raw
		res.CanInspectCI = true
	}
	return res
}

func parseLegacyCandidateTargetsFromEvidence(lines []string) []caseflow.ApprovalCandidate {
	var targets []caseflow.ApprovalCandidate
	for _, line := range lines {
		raw, ok := strings.CutPrefix(line, "candidate_target: ")
		if !ok {
			continue
		}
		target, _, _ := strings.Cut(raw, " (artifact=")
		i := strings.LastIndexByte(target, '@')
		if i > 0 && i+1 < len(target) {
			targets = append(targets, caseflow.ApprovalCandidate{
				Repo:      target[:i],
				CommitSHA: target[i+1:],
			})
		}
	}
	return targets
}
