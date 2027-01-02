package caseflow

import (
	"maps"
	"slices"
)

type SplitCheck struct {
	Completion       string `json:"completion,omitempty"`
	Phase            string `json:"phase,omitempty"`
	VerificationKind string `json:"verification_kind,omitempty"`
}

type SplitPart struct {
	CaseID    string   `json:"case_id"`
	Goal      string   `json:"goal"`
	Seat      string   `json:"seat"`
	ReleaseID string   `json:"release_id"`
	Criteria  []string `json:"criteria"`
	DependsOn []string `json:"depends_on"`
	Reuse     string   `json:"reuse"`
	IssueURL  string   `json:"issue_url"`
	PRURLs    []string `json:"pr_urls,omitempty"`
	Completed bool     `json:"completed"`
	Attempted bool     `json:"attempted,omitempty"`
	Create    bool     `json:"create,omitempty"`
}

type CaseSplit struct {
	PlanVersion     string                `json:"plan_version"`
	Checks          map[string]SplitCheck `json:"checks,omitempty"`
	SourceRef       string                `json:"source_ref,omitempty"`
	Connector       string                `json:"connector,omitempty"`
	Workspace       string                `json:"workspace,omitempty"`
	Project         string                `json:"project,omitempty"`
	Reason          string                `json:"reason"`
	Version         string                `json:"version"`
	ApprovedVersion string                `json:"approved_version,omitempty"`
	Original        []string              `json:"original"`
	Parts           []SplitPart           `json:"parts"`
	DecisionID      string                `json:"decision_id,omitempty"`
	Approver        string                `json:"approver,omitempty"`
	ApprovedAt      string                `json:"approved_at,omitempty"`
	SyncPending     string                `json:"sync_pending,omitempty"`
	Remaining       []string              `json:"remaining,omitempty"`
	Recheck         []string              `json:"recheck,omitempty"`
}

func (x *CaseSplit) Clone() *CaseSplit {
	if x == nil {
		return nil
	}
	y := *x
	y.Checks = maps.Clone(x.Checks)
	y.Original = slices.Clone(x.Original)
	y.Remaining = slices.Clone(x.Remaining)
	y.Recheck = slices.Clone(x.Recheck)
	y.Parts = slices.Clone(x.Parts)
	for i, p := range y.Parts {
		y.Parts[i].Criteria = slices.Clone(p.Criteria)
		y.Parts[i].DependsOn = slices.Clone(p.DependsOn)
		y.Parts[i].PRURLs = slices.Clone(p.PRURLs)
	}
	return &y
}
func (c *Case) SplitPart() *SplitPart {
	if c.Split != nil {
		for i, p := range c.Split.Parts {
			if p.CaseID == c.ID {
				return &c.Split.Parts[i]
			}
		}
	}
	return nil
}
