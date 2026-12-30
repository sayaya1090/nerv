package web

import (
	"github.com/sayaya1090/nerv/internal/core/caseflow"
	"github.com/sayaya1090/nerv/internal/core/delivery"
)

// Request-local lookup for external links. Proposals can reference issues
// without an active case. Add them only from the caller's visible decisions.
type caseIssueIndex struct {
	issues map[string]delivery.Issue
	byCase map[string]map[string]delivery.Issue
}

func indexCaseIssues(zoneIssues map[string]delivery.Issue) caseIssueIndex {
	issuesByCase := make(map[string]map[string]delivery.Issue)
	for id, issue := range zoneIssues {
		if issue.ActiveCaseID == "" {
			continue
		}
		if issuesByCase[issue.ActiveCaseID] == nil {
			issuesByCase[issue.ActiveCaseID] = make(map[string]delivery.Issue)
		}
		issuesByCase[issue.ActiveCaseID][id] = issue
	}

	return caseIssueIndex{issues: zoneIssues, byCase: issuesByCase}
}

func (idx caseIssueIndex) forCase(c *caseflow.Case) map[string]delivery.Issue {
	linked := idx.byCase[c.ID]
	for _, decision := range c.Decisions {
		if decision.CaseProposal == nil {
			continue
		}
		for _, id := range decision.CaseProposal.IssueIDs {
			if issue, ok := idx.issues[id]; ok {
				if linked == nil {
					linked = make(map[string]delivery.Issue)
				}
				linked[id] = issue
				idx.byCase[c.ID] = linked
			}
		}
	}

	return linked
}
