package app

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strconv"
	"strings"

	"github.com/sayaya1090/nerv/internal/core/caseflow"
	"github.com/sayaya1090/nerv/internal/core/delivery"
	"github.com/sayaya1090/nerv/internal/core/zone"
	"github.com/sayaya1090/nerv/internal/port"
)

type splitIssueReader interface {
	FetchIssueByRef(context.Context, string) (port.ExternalIssueEnvelope, bool, error)
}

func splitOrigin(items map[string]delivery.Issue, c *caseflow.Case) (delivery.Issue, error) {
	var source delivery.Issue
	for _, iss := range items {
		if iss.ActiveCaseID != c.ID || !strings.HasPrefix(iss.ExternalRef, "github:") {
			continue
		}
		if source.IssueID != "" || iss.Zone != c.Zone || iss.WorkspaceID != "" && iss.WorkspaceID != c.WorkspaceID {
			return source, errors.New("ambiguous or invalid source issue")
		}
		source = iss
	}
	return source, nil
}

func (s *Service) syncSplitIssues(ctx context.Context, c *caseflow.Case, x *caseflow.CaseSplit) error {
	items, err := s.ListIssues(ctx, c.Zone)
	if err != nil {
		return err
	}
	src, err := splitOrigin(items, c)
	if err == nil && (x.SourceRef != src.ExternalRef || x.Connector != src.SourceConnector) {
		return ErrSplitChanged
	}
	if err != nil || src.IssueID == "" {
		return err
	}
	ws, ok := s.Workspace(c.WorkspaceID)
	if !ok || c.Zone != zone.Secure || s.DeploymentTier() == "airgapped" || src.SourceConnector == "" || !slices.Contains(ws.Connectors, src.SourceConnector) || !s.permits(c.Zone, c.WorkspaceID, port.ConnectorAccess) {
		return ErrDependencyScope
	}
	seats, err := s.ListSeats(ctx, c.Zone)
	if err != nil {
		return err
	}
	st, ok := seats[c.AssignedSeat]
	if !ok || s.prepareWorkSeat(c.WorkspaceID, c.Zone, st) != nil {
		return ErrDependencyScope
	}
	conn, ops, err := githubSCM.resolveConnector(s, ctx, st, src.SourceConnector, true)
	if err != nil {
		return err
	}
	reader, ok := conn.(splitIssueReader)
	prefix := "github:" + conn.Target() + "#"
	if !ok || conn.Zone() != c.Zone || !strings.HasPrefix(src.ExternalRef, prefix) {
		return ErrDependencyScope
	}
	number, err := strconv.Atoi(strings.TrimPrefix(src.ExternalRef, prefix))
	if err != nil || number < 1 {
		return ErrDependencyScope
	}
	origin, found, err := reader.FetchIssueByRef(ctx, src.ExternalRef)
	if err != nil {
		return err
	}
	if !found || origin.ExternalRef != src.ExternalRef {
		return ErrDependencyScope
	}
	x.Parts[0].IssueURL = delivery.SanitizeExternalHTTPURL(origin.URL)
	marker := "<!-- nerv-split:" + x.DecisionID + " -->"
	summary := []string{marker, "## 승인된 케이스 분할 " + x.DecisionID}
	for i := range x.Parts {
		p := &x.Parts[i]
		if i > 0 {
			tag := "<!-- nerv-split:" + x.DecisionID + ":" + p.CaseID + " -->"
			ref := ""
			for _, issue := range items {
				if issue.SourceConnector != src.SourceConnector || !strings.HasPrefix(issue.ExternalRef, prefix) || issue.Zone != c.Zone {
					continue
				}
				if issue.ActiveCaseID == p.CaseID || p.IssueURL != "" && issue.ExternalURL == p.IssueURL || p.Attempted && strings.Contains(issue.Body, tag) {
					if ref != "" && ref != issue.ExternalRef || issue.ActiveCaseID != "" && issue.ActiveCaseID != p.CaseID || issue.WorkspaceID != "" && issue.WorkspaceID != c.WorkspaceID {
						return ErrDependencyScope
					}
					ref = issue.ExternalRef
				}
			}
			if ref == "" && p.IssueURL != "" {
				return errors.New("follow-up issue must be synchronized first")
			}
			if ref == "" {
				if p.Attempted {
					return errors.New("awaiting issue sync after unconfirmed creation")
				}
				// Persist intent before POST. Even after response loss, never create a
				// second issue. Reconcile the unique marker from the connector's sync.
				p.Attempted = true
				if err = s.writeSplit(ctx, c, x); err != nil {
					return err
				}
				body := tag + "\n" + src.ExternalRef + " · " + p.CaseID + "\n- [ ] " + strings.Join(p.Criteria, "\n- [ ] ")
				created, e := ops.CreateIssue(ctx, port.GitHubIssueCreateRequest{Title: p.Goal, Body: body})
				if e != nil {
					return e
				}
				if created.Number <= 0 {
					return errors.New("unconfirmed issue creation")
				}
				ref = prefix + strconv.Itoa(created.Number)
			}
			if ref == src.ExternalRef {
				return ErrDependencyScope
			}
			issue, found, e := reader.FetchIssueByRef(ctx, ref)
			if e != nil {
				return e
			}
			if !found || issue.ExternalRef != ref || p.Attempted && !strings.Contains(issue.Body, tag) || p.IssueURL != "" && issue.URL != p.IssueURL {
				return ErrDependencyScope
			}
			p.IssueURL = delivery.SanitizeExternalHTTPURL(issue.URL)
			if _, e = s.ingestExternalItems(ctx, conn.Name(), c.Zone, []port.ExternalIssueEnvelope{issue}, nil, false); e != nil {
				return e
			}
			items, e = s.ListIssues(ctx, c.Zone)
			if e != nil {
				return e
			}
			linked := false
			for _, iss := range items {
				if iss.ExternalRef == ref && iss.SourceConnector == conn.Name() && iss.Zone == c.Zone {
					if iss.WorkspaceID != "" && iss.WorkspaceID != c.WorkspaceID || iss.ActiveCaseID != "" && iss.ActiveCaseID != p.CaseID {
						return ErrDependencyScope
					}
					if iss.ActiveCaseID == "" {
						iss.ActiveCaseID = p.CaseID
						iss.WorkspaceID = c.WorkspaceID
						if e = s.UpdateIssue(ctx, iss); e != nil {
							return e
						}
					}
					linked = true
				}
			}
			if !linked {
				return errors.New("issue link pending")
			}
		}
		summary = append(summary, fmt.Sprintf("- %s %s · %s · %s · %s", p.CaseID, p.IssueURL, p.ReleaseID, strings.Join(p.DependsOn, ", "), strings.Join(p.Criteria, " / ")))
	}
	if !strings.Contains(origin.Body, marker) {
		body := origin.Body + "\n\n" + strings.Join(summary, "\n")
		if _, err = ops.UpdateIssue(ctx, number, port.GitHubIssueUpdateRequest{Body: &body}); err != nil {
			return err
		}
	}
	return nil
}

// Do not let scheduled connector sync propose a second case while a lost
// CreateIssue response is being reconciled. A pasted marker alone is insufficient.
func (s *Service) pendingSplitIssue(ctx context.Context, iss delivery.Issue) bool {
	first, _, _ := strings.Cut(iss.Body, "\n")
	tag, ok := strings.CutPrefix(first, "<!-- nerv-split:")
	if !ok || !strings.HasSuffix(tag, " -->") {
		return false
	}
	decision, id, ok := strings.Cut(strings.TrimSuffix(tag, " -->"), ":")
	if !ok || id == "" || !strings.HasPrefix(decision, "dec_split_") {
		return false
	}
	c, e := s.LoadCase(ctx, id)
	if e != nil || c.Zone != iss.Zone || c.Split == nil || c.Split.DecisionID != decision || c.Split.Connector != iss.SourceConnector || c.Split.SyncPending == "" {
		return false
	}
	return true
}
