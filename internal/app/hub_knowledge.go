package app

import (
	"context"
	"slices"
	"strconv"
	"strings"

	"github.com/sayaya1090/nerv/internal/core/caseflow"
	"github.com/sayaya1090/nerv/internal/core/delivery"
	"github.com/sayaya1090/nerv/internal/core/zone"
	"github.com/sayaya1090/nerv/internal/port"
)

// ProjectHubKnowledge takes only caller-visible records. No result or index
// survives a request, including on membership changes and candidate advances.
func (s *Service) ProjectHubKnowledge(ctx context.Context, records []port.ArtifactRecord, z zone.Zone, ws string, role zone.CallerRole, tainted map[string]bool) KnowledgeView {
	v := KnowledgeView{Items: []*KnowledgeItem{}, byURI: map[string]*KnowledgeItem{}}
	concepts := map[string]concept{}
	visible := map[string]port.ArtifactRecord{}
	cases := map[string]*caseflow.Case{}
	lookup := func(id string) *caseflow.Case {
		if id == "" || strings.ContainsAny(id, "/\\") || id == "." || id == ".." {
			return nil
		}
		if c, loaded := cases[id]; loaded {
			return c
		}
		c, err := s.LoadCase(ctx, id)
		if err != nil || c == nil || c.Zone != z || c.IsDismissedProposal() || ws != "" && c.WorkspaceID != ws {
			c = nil
		}
		cases[id] = c
		return c
	}
	secrets := s.collectRuntimeSecretLiterals()
	for _, r := range records {
		key := hubKey(r)
		if strings.HasPrefix(r.ArtifactURI, "okf/") {
			if r.OriginZone != z || ws != "" && r.WorkspaceID != ws || tainted[key] {
				continue
			}
			c, ok := s.readConcept(ctx, r, role, secrets)
			if !ok {
				continue
			}
			if r.SourceCaseID != "" {
				if src := lookup(r.SourceCaseID); src == nil || src.WorkspaceID != r.WorkspaceID {
					continue
				}
			}
			concepts[key] = c
			r.Content = c.body
		}
		if safeKnowledge(r.ArtifactURI+"\n"+r.Title, secrets) && !tainted[key] {
			if _, exists := visible[key]; !exists || r.OriginZone == z {
				visible[key] = r
			}
			if prev, exists := visible[r.ArtifactURI]; !exists || prev.OriginZone != z && r.OriginZone == z || prev.OriginZone == r.OriginZone && prev.Version < r.Version {
				visible[r.ArtifactURI] = r
			}
		}
		v.Records = append(v.Records, r)
	}
	// Preserve the original reference, resolving unversioned links to a visible version. A missing target and
	// a target outside the read scope produce the same empty edge.
	for i, r := range v.Records {
		var refs []string
		for _, id := range r.DerivedFrom {
			target, ok := visible[id]
			if !ok || hubKey(target) == hubKey(r) {
				continue
			}
			_, isConcept := concepts[hubKey(r)]
			if isConcept && (target.OriginZone != z || target.WorkspaceID != r.WorkspaceID) {
				continue
			}
			if ws == "" && target.WorkspaceID != r.WorkspaceID {
				continue
			}
			refs = append(refs, id)
		}
		v.Records[i].DerivedFrom = refs
		if c, ok := concepts[hubKey(r)]; ok {
			v.Records[i].Content = filterInlineHubLinks(c.body, visible, r)
		}
	}
	if len(concepts) == 0 {
		return v
	}
	releases, _ := s.ListReleases(ctx, z)
	issues, _ := s.ListIssues(ctx, z)
	latest := map[string]*KnowledgeItem{}
	for _, r := range v.Records {
		key := hubKey(r)
		c, ok := concepts[key]
		if !ok {
			continue
		}
		f := c.Fields
		item := &KnowledgeItem{URI: key, Title: r.Title, Type: c.Type, Status: "current", Fields: map[string]string{}, Links: []KnowledgeLink{}, Cases: []string{}, Issues: []KnowledgeIssue{}}
		if item.Title == "" {
			item.Title = r.ArtifactURI
		}
		for _, k := range exposedFields {
			if f[k] != "" {
				item.Fields[k] = filterInlineHubLinks(f[k], visible, r)
			}
		}
		id := f["case_id"]
		if id == "" {
			id = r.SourceCaseID
		}
		source := lookup(id)
		decisionValid := f["decision_id"] == ""
		if source != nil && source.WorkspaceID == r.WorkspaceID {
			item.Cases = append(item.Cases, id)
			item.Fields["case_state"] = string(source.State)
			if item.Type == "handoff" {
				steps, _ := s.CaseStepPlan(id, z, z)
				if len(steps) > 0 {
					count := 0
					for _, step := range steps {
						if !step.Status.IsTerminal() {
							count++
						}
					}
					item.Fields["remaining_steps"] = strconv.Itoa(count)
				}
			}
			if d, ok := source.Decisions[f["decision_id"]]; ok && d.Kind != caseflow.KindDeclassify && (d.Zone == "" || d.Zone == z) {
				item.Fields["decision_state"] = "pending"
				if d.Resolved {
					item.Fields["decision_state"] = "resolved"
					decisionValid = d.IsApprovalOption(d.SelectedOption)
				}
			}
		} else {
			source = nil
		}
		if item.Type == "decision" && !decisionValid || source == nil && (item.Type == "handoff" || item.Type == "case") {
			item.Status = "unverified"
		}
		if item.Type == "incident" {
			item.Status = "hypothesis"
			if source != nil && r.SourceCaseID == id && !source.Aborted && (source.State == caseflow.Verified || source.State == caseflow.Closed) && f["verification"] != "" && f["solution"] != "" {
				item.Status = "confirmed"
			}
		}
		if item.Type == "issue" || item.Type == "incident" {
			if issue, ok := issues[f["issue_id"]]; ok && !issue.Archived && issue.Zone == z && issue.WorkspaceID == r.WorkspaceID && safeKnowledge(issue.Title+"\n"+issue.IssueID, secrets) {
				entry := KnowledgeIssue{ID: issue.IssueID, Title: issue.Title}
				if issue.Status == delivery.IssueClosed && len(issue.ExternalPRRefs) > 0 && safeKnowledge(issue.ExternalPRRefs[0], secrets) {
					entry.PR = issue.ExternalPRRefs[0]
					if link := issue.ExternalPRURLs[entry.PR]; githubPR.MatchString(link) && safeKnowledge(link, secrets) {
						entry.PRURL = link
					}
				}
				item.Issues = append(item.Issues, entry)
				item.Fields["issue_state"] = string(issue.Status)
			} else if item.Type == "issue" {
				item.Status = "unverified"
			}
		}
		releaseDoc := item.Type == "qa" || item.Type == "release" || item.Type == "retro"
		if releaseDoc || f["release_id"] != "" {
			rel, ok := releases[f["release_id"]]
			if ok && rel.Zone == z && rel.WorkspaceID == r.WorkspaceID {
				item.ReleaseID = rel.ReleaseID
				item.Fields["release_state"] = string(rel.State)
				item.Candidate = f["candidate_sha"]
				if item.Type == "release" && item.Candidate == "" {
					item.Candidate = rel.Deployment.CandidateSHA
				}
				if item.Type == "release" {
					item.Cases = []string{}
					for _, cid := range rel.IncludedCases {
						if cc := lookup(cid); cc != nil && cc.WorkspaceID == rel.WorkspaceID && !slices.Contains(item.Cases, cid) {
							item.Cases = append(item.Cases, cid)
						}
					}
				}
				if releaseDoc {
					item.Status = knowledgeReleaseStatus(item, rel)
				}
			} else if releaseDoc {
				item.Status = "unverified"
			}
		}
		if r.Stale {
			item.Status = "stale"
		}
		if prev := latest[r.WorkspaceID+"\x00"+r.ArtifactURI]; prev == nil || visible[prev.URI].Version < r.Version {
			latest[r.WorkspaceID+"\x00"+r.ArtifactURI] = item
		}
		v.byURI[key] = item
		v.Items = append(v.Items, item)
	}
	for _, item := range v.Items {
		r := visible[item.URI]
		if last := latest[r.WorkspaceID+"\x00"+r.ArtifactURI]; last != item {
			item.Status = "historical"
			v.connect(item, last, "version", "version")
		}
		for _, ref := range r.DerivedFrom {
			target, ok := visible[ref]
			if !ok || target.OriginZone != z || target.WorkspaceID != r.WorkspaceID || hubKey(target) == item.URI {
				continue
			}
			ref = hubKey(target)
			if other := v.byURI[ref]; other != nil {
				v.connect(item, other, "derived_from", "used_by")
			} else {
				addKnowledgeLink(item, KnowledgeLink{"source", ref, target.Title})
			}
		}
	}
	// Resolve replacement chains independently of input order.
	for _, item := range v.Items {
		r := visible[item.URI]
		if item.Type == "decision" && (item.Status == "current" || item.Status == "superseded") {
			ref := concepts[item.URI].Fields["supersedes"]
			if old := v.byURI[ref]; old != nil && old != item && old.Type == "decision" && visible[ref].WorkspaceID == r.WorkspaceID && r.PublishedAt.After(visible[ref].PublishedAt) {
				old.Status = "superseded"
				v.connect(item, old, "supersedes", "superseded_by")
			}
		}
	}
	// Join only within the same candidate and workspace. Explicit lineage
	// above can still lead readers to historical evidence.
	byCase := map[string][]*KnowledgeItem{}
	byRelease := map[string][]*KnowledgeItem{}
	for _, item := range v.Items {
		if item.Type == "case" {
			for _, id := range item.Cases {
				byCase[id] = append(byCase[id], item)
			}
		}
		if item.ReleaseID != "" {
			byRelease[item.ReleaseID] = append(byRelease[item.ReleaseID], item)
		}
	}
	for _, item := range v.Items {
		if item.Type == "case" {
			continue
		}
		for _, cid := range item.Cases {
			for _, other := range byCase[cid] {
				v.connect(item, other, "case", item.Type)
			}
		}
		if item.Type == "release" || item.Type == "qa" {
			for _, other := range byRelease[item.ReleaseID] {
				if item.Candidate != "" && item.Candidate == other.Candidate && (other.Type == "retro" || item.Type == "release" && other.Type == "qa") {
					v.connect(item, other, other.Type, item.Type)
				}
			}
		}
	}
	slices.SortFunc(v.Items, func(a, b *KnowledgeItem) int { return strings.Compare(a.URI, b.URI) })
	return v
}

func (v KnowledgeView) connect(a, b *KnowledgeItem, forward, reverse string) {
	addKnowledgeLink(a, KnowledgeLink{forward, b.URI, b.Title})
	addKnowledgeLink(b, KnowledgeLink{reverse, a.URI, a.Title})
}

func knowledgeReleaseStatus(item *KnowledgeItem, rel delivery.Release) string {
	if item.Candidate == "" || rel.Deployment.CandidateSHA == "" {
		return "unverified"
	}
	if item.Candidate != rel.Deployment.CandidateSHA {
		return "historical"
	}
	if item.Type != "qa" {
		return "current"
	}
	for _, m := range rel.TestSchedule {
		if m.MilestoneID != item.Fields["milestone"] || m.Status != delivery.MilestonePassed || m.ArtifactURI != item.URI || m.VerifiedSHA != item.Candidate {
			continue
		}
		if ok, _ := rel.MilestoneVerificationMatchesCandidate(m); ok {
			return "confirmed"
		}
	}
	return "unverified"
}
