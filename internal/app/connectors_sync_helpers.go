package app

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"maps"
	"slices"
	"strings"

	"github.com/sayaya1090/nerv/internal/core/caseflow"
	"github.com/sayaya1090/nerv/internal/core/delivery"
	"github.com/sayaya1090/nerv/internal/core/zone"
	"github.com/sayaya1090/nerv/internal/port"
)

func isTerminalOrLinkedIssue(iss delivery.Issue) bool {
	if strings.TrimSpace(iss.ActiveCaseID) != "" {
		return true
	}
	switch iss.Status {
	case delivery.IssueClosed, delivery.IssueReleased, delivery.IssueWontFix, delivery.IssueVerified:
		return true
	}
	return false
}

func shouldSkipExistingIssueSync(prev delivery.Issue, incomingState string) bool {
	if strings.TrimSpace(prev.ActiveCaseID) != "" {
		return true
	}
	switch prev.Status {
	case delivery.IssueClosed, delivery.IssueReleased, delivery.IssueWontFix:
		return true
	case delivery.IssueVerified:
		// Preserve security invariant: externally-verified issues explicitly reopened remotely
		// (`state == "open"`) must revert from verified so they cannot slip into a release.
		if !strings.EqualFold(strings.TrimSpace(incomingState), "open") {
			return true
		}
	}
	return false
}

func deterministicExternalIssueID(extRef string) string {
	return "ISS-EXT-" + strings.ToUpper(shortRefDigest(extRef))
}

func shortRefDigest(s string) string {
	sum := sha256.Sum256([]byte(strings.TrimSpace(s)))
	return hex.EncodeToString(sum[:])[:8]
}

func mergeUniqueStrings(base, extra []string) []string {
	if len(base) == 0 && len(extra) == 0 {
		return nil
	}
	out := make([]string, 0, len(base)+len(extra))
	for _, v := range base {
		if clean := strings.TrimSpace(v); clean != "" {
			out = append(out, clean)
		}
	}
	for _, v := range extra {
		if clean := strings.TrimSpace(v); clean != "" {
			out = append(out, clean)
		}
	}
	slices.Sort(out)
	out = slices.Compact(out)
	if len(out) == 0 {
		return nil
	}
	return out
}

func convertIssueComments(in []port.ExternalIssueComment) []delivery.IssueComment {
	if len(in) == 0 {
		return nil
	}
	out := make([]delivery.IssueComment, 0, len(in))
	for _, c := range in {
		body := strings.TrimSpace(c.Body)
		if body == "" {
			continue
		}
		out = append(out, delivery.IssueComment{
			ID:        strings.TrimSpace(c.ID),
			Author:    strings.TrimSpace(c.Author),
			Body:      body,
			CreatedAt: strings.TrimSpace(c.CreatedAt),
			URL:       delivery.SanitizeExternalHTTPURL(c.URL),
		})
	}
	if len(out) == 0 {
		return nil
	}
	return out
}

func mergeIssueComments(prev []delivery.IssueComment, incoming []port.ExternalIssueComment, partial, synced bool) []delivery.IssueComment {
	conv := convertIssueComments(incoming)
	if partial {
		if len(conv) == 0 {
			return prev
		}
		out := slices.Clone(prev)
		for _, c := range conv {
			replaced := false
			for i := range out {
				if (c.ID != "" && out[i].ID == c.ID) ||
					(c.ID == "" && out[i].Author == c.Author && out[i].CreatedAt == c.CreatedAt && out[i].Body == c.Body) {
					out[i] = c
					replaced = true
					break
				}
			}
			if !replaced {
				out = append(out, c)
			}
		}
		if len(out) > 100 {
			out = out[len(out)-100:]
		}
		return out
	}
	if synced {
		return conv
	}
	if len(conv) == 0 {
		return prev
	}
	return conv
}

func equalIssueTags(a, b delivery.IssueTags) bool {
	return a.Handling == b.Handling &&
		slices.Equal(a.Labels, b.Labels) &&
		slices.Equal(a.Features, b.Features) &&
		slices.Equal(a.TargetRepos, b.TargetRepos) &&
		slices.Equal(a.ErrorCodes, b.ErrorCodes) &&
		slices.Equal(a.Attachments, b.Attachments)
}

func equalIssueEnvelope(a, b delivery.Issue) bool {
	return a.SourceConnector == b.SourceConnector && a.SourceRepo == b.SourceRepo && a.SourceCreatedAt == b.SourceCreatedAt && a.ClassificationKey == b.ClassificationKey && equalIssueTags(a.Tags, b.Tags) && a.Title == b.Title &&
		a.Body == b.Body &&
		slices.Equal(a.Comments, b.Comments) &&
		a.Status == b.Status &&
		a.ExternallyVerified == b.ExternallyVerified &&
		a.ExternalURL == b.ExternalURL &&
		slices.Equal(a.ExternalPRRefs, b.ExternalPRRefs) &&
		maps.Equal(a.ExternalPRURLs, b.ExternalPRURLs)
}

func mergePRURLMap(prev map[string]string, prRefs []string, known map[string]string) map[string]string {
	out := make(map[string]string)
	for k, v := range prev {
		if u := delivery.SanitizeExternalHTTPURL(v); u != "" {
			out[k] = u
		}
	}
	for _, ref := range prRefs {
		if u, ok := known[ref]; ok && u != "" {
			out[ref] = u
		}
	}
	if len(out) == 0 {
		return nil
	}
	return out
}

func (s *Service) isCaseClosedOrVerified(ctx context.Context, caseID string) bool {
	clean := strings.TrimSpace(caseID)
	if clean == "" {
		return false
	}
	c, err := s.LoadCase(ctx, clean)
	if err != nil || c == nil || c.Aborted {
		return false
	}
	return c.State == caseflow.Closed || c.State == caseflow.Verified
}

func (s *Service) isPRLinkedCaseArchived(z zone.Zone, activeCaseID string, linkedRefs []string) bool {
	if cid := strings.TrimSpace(activeCaseID); cid != "" {
		if s.GetCaseArchive(cid, z, z).Archived {
			return true
		}
	}
	for _, ref := range linkedRefs {
		clean := strings.TrimSpace(ref)
		if clean != "" && !strings.ContainsAny(clean, ":#/") && s.GetCaseArchive(clean, z, z).Archived {
			return true
		}
	}
	return false
}

type casePRIndex struct {
	loaded bool
	refs   map[string]bool
}

// The index lives for one connector sync. Branch names and case mentions are not ownership evidence.
func (s *Service) isCaseOwnedPR(ctx context.Context, connZone zone.Zone, connectorName string, pr port.ExternalPREnvelope, idx *casePRIndex) bool {
	conn := s.connectorsSnapshot()[connectorName]
	if !idx.loaded && s.store != nil {
		idx.loaded = true
		idx.refs = map[string]bool{}
		ids, _ := s.store.ListCases(ctx)
		for _, cid := range ids {
			c, err := s.LoadCase(ctx, cid)
			if err != nil || c == nil || c.Zone != connZone || conn != nil && !s.caseConnectorAllowed(c, conn) {
				continue
			}
			for _, link := range s.collectCasePullRequests(c) {
				if link.Connector != connectorName || link.Repo == "" {
					continue
				}
				provider := "github"
				if conn != nil {
					if !strings.EqualFold(conn.Target(), link.Repo) {
						continue
					}
					provider = conn.Provider()
				}
				repo := strings.ToLower(link.Repo)
				switch provider {
				case "github":
					idx.refs[fmt.Sprintf("github:%s#%d", repo, link.Number)] = true
				case "gitlab":
					idx.refs[fmt.Sprintf("gitlab:%s!%d", repo, link.Number)] = true
				}
			}
		}
	}
	return idx.refs[strings.ToLower(strings.TrimSpace(pr.ExternalRef))]
}
