package app

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"slices"
	"strings"

	"github.com/sayaya1090/nerv/internal/core/delivery"
	"github.com/sayaya1090/nerv/internal/core/zone"
	"github.com/sayaya1090/nerv/internal/port"
)

var (
	ErrConnectorNotConfigured     = errors.New("external connector is not configured")
	ErrTierForbidsExternalConnect = errors.New("external connectors are forbidden under airgapped deployment_tier")
)

// ConnectorInfo summarizes a registered external connector for CLI and Web BFF inspection.
type ConnectorInfo struct {
	Name     string    `json:"name"`
	Provider string    `json:"provider"`
	Target   string    `json:"target"`
	Zone     zone.Zone `json:"zone"`
}

// SyncSummary reports the outcome of an inbound pull or webhook sync run.
type SyncSummary struct {
	Connector     string    `json:"connector"`
	Zone          zone.Zone `json:"zone"`
	IssuesOpened  int       `json:"issues_opened"`
	IssuesUpdated int       `json:"issues_updated"`
	PRsLinked     int       `json:"prs_linked"`
	SyncedIssueID []string  `json:"synced_issue_ids,omitempty"`
}

// WithConnectors attaches operator-configured ExternalConnectors (`[integrations.*]`) onto Service.
func (s *Service) WithConnectors(conns map[string]port.ExternalConnector) *Service {
	s.connectors = make(map[string]port.ExternalConnector, len(conns))
	for k, v := range conns {
		if v != nil {
			s.connectors[k] = v
		}
	}
	return s
}

// ListConnectors returns registered ExternalConnectors visible to readerZone
// (`open` readers only see `open`-zone connectors).
func (s *Service) ListConnectors(readerZone zone.Zone) ([]ConnectorInfo, error) {
	if !readerZone.Valid() {
		return nil, zone.ErrInvalidZone
	}
	names := make([]string, 0, len(s.connectors))
	for name, c := range s.connectors {
		if readerZone == zone.Open && c.Zone() != zone.Open {
			continue
		}
		names = append(names, name)
	}
	slices.Sort(names)
	out := make([]ConnectorInfo, 0, len(names))
	for _, name := range names {
		c := s.connectors[name]
		out = append(out, ConnectorInfo{
			Name:     c.Name(),
			Provider: c.Provider(),
			Target:   c.Target(),
			Zone:     c.Zone(),
		})
	}
	return out, nil
}

func (s *Service) resolveConnector(name string) (port.ExternalConnector, error) {
	if s.deploymentTier == "airgapped" {
		return nil, ErrTierForbidsExternalConnect
	}
	conn, ok := s.connectors[strings.TrimSpace(name)]
	if !ok {
		return nil, fmt.Errorf("%w: %q", ErrConnectorNotConfigured, name)
	}
	if err := s.checkZoneAllowedByTier(conn.Zone()); err != nil {
		return nil, err
	}
	return conn, nil
}

// PullExternalConnector fetches open Issues and PRs from a registered connector and ingests them
// as Thin Governance Envelopes within the connector's security Zone.
func (s *Service) PullExternalConnector(ctx context.Context, name string) (SyncSummary, error) {
	conn, err := s.resolveConnector(name)
	if err != nil {
		return SyncSummary{}, err
	}
	issues, prs, err := conn.FetchOpenItems(ctx)
	if err != nil {
		return SyncSummary{}, err
	}
	return s.IngestExternalItems(ctx, conn.Name(), conn.Zone(), issues, prs)
}

// HandleExternalWebhook verifies HMAC-SHA256 webhook authenticity via the named connector and ingests
// the resulting Issue / PR Thin Governance Envelopes.
func (s *Service) HandleExternalWebhook(ctx context.Context, name string, headers map[string]string, body []byte) (SyncSummary, error) {
	conn, err := s.resolveConnector(name)
	if err != nil {
		return SyncSummary{}, err
	}
	issues, prs, err := conn.VerifyAndParseWebhook(headers, body)
	if err != nil {
		return SyncSummary{}, err
	}
	return s.IngestExternalItems(ctx, conn.Name(), conn.Zone(), issues, prs)
}

// IngestExternalItems idempotently upserts external Issue and PR envelopes into NERV's global ledger:
//   - Open-zone connector items automatically enter `zone.Open` with `CustomerPortal` feedback (`tainted = true`).
//   - Open-zone items NEVER overwrite or attach onto `secure`-zone Issues (`ErrCrossZoneIDCollision` / zone isolation).
func (s *Service) IngestExternalItems(
	ctx context.Context,
	connectorName string,
	connZone zone.Zone,
	extIssues []port.ExternalIssueEnvelope,
	extPRs []port.ExternalPREnvelope,
) (SyncSummary, error) {
	if s.deploymentTier == "airgapped" {
		return SyncSummary{}, ErrTierForbidsExternalConnect
	}
	if !connZone.Valid() {
		return SyncSummary{}, zone.ErrInvalidZone
	}
	if err := s.checkZoneAllowedByTier(connZone); err != nil {
		return SyncSummary{}, err
	}

	allIssues, err := s.ListIssues(ctx, zone.Secure)
	if err != nil {
		return SyncSummary{}, err
	}
	byExtRef := make(map[string]delivery.Issue)
	for _, iss := range allIssues {
		if strings.TrimSpace(iss.ExternalRef) != "" {
			byExtRef[iss.ExternalRef] = iss
		}
	}

	sum := SyncSummary{
		Connector: connectorName,
		Zone:      connZone,
	}

	for _, ei := range extIssues {
		extRef := strings.TrimSpace(ei.ExternalRef)
		if extRef == "" || strings.TrimSpace(ei.Title) == "" {
			continue
		}
		if prev, exists := byExtRef[extRef]; exists {
			if prev.Zone != connZone {
				return sum, fmt.Errorf("%w: external_ref %s already bound in zone %s", ErrCrossZoneIDCollision, extRef, prev.Zone)
			}
			updated := prev
			updated.Title = ei.Title
			updated.ExternalPRRefs = mergeUniqueStrings(updated.ExternalPRRefs, ei.LinkedPRRefs)
			if ei.State == "closed" && updated.Status != delivery.IssueReleased {
				updated.Status = delivery.IssueVerified
			}
			if !equalIssueEnvelope(prev, updated) {
				if err := s.UpdateIssue(ctx, updated); err != nil {
					return sum, err
				}
				if added := len(updated.ExternalPRRefs) - len(prev.ExternalPRRefs); added > 0 {
					sum.PRsLinked += added
				}
				allIssues[updated.IssueID] = updated
				byExtRef[extRef] = updated
				sum.IssuesUpdated++
				sum.SyncedIssueID = append(sum.SyncedIssueID, updated.IssueID)
			}
			continue
		}

		issID := deterministicExternalIssueID(extRef)
		fbID := "fb_ext_" + shortRefDigest(extRef)
		channel := delivery.ChannelCustomerPortal
		if connZone == zone.Secure {
			if strings.EqualFold(strings.TrimSpace(ei.Kind), "incident") {
				channel = delivery.ChannelCanarySLO
			} else {
				channel = delivery.ChannelQATesting
			}
		}
		reporter := strings.TrimSpace(ei.Reporter)
		if reporter == "" {
			reporter = connectorName
		}
		if err := s.RecordFeedback(ctx, delivery.Feedback{
			FeedbackID:    fbID,
			Channel:       channel,
			OriginZone:    connZone,
			Reporter:      reporter,
			Summary:       fmt.Sprintf("[%s] %s", extRef, ei.Title),
			LinkedIssueID: issID,
		}); err != nil {
			return sum, err
		}

		sev := delivery.Severity(strings.ToLower(strings.TrimSpace(ei.Severity)))
		if !sev.Valid() {
			sev = delivery.SeverityMedium
		}
		kind := strings.TrimSpace(ei.Kind)
		if kind == "" {
			kind = "bug"
		}
		status := delivery.IssueOpen
		if ei.State == "closed" {
			status = delivery.IssueVerified
		}
		newIss := delivery.Issue{
			IssueID:        issID,
			Title:          ei.Title,
			Kind:           kind,
			Severity:       sev,
			Status:         status,
			Zone:           connZone,
			FeedbackIDs:    []string{fbID},
			ExternalRef:    extRef,
			ExternalPRRefs: mergeUniqueStrings(nil, ei.LinkedPRRefs),
		}
		if err := s.OpenIssue(ctx, newIss); err != nil {
			return sum, err
		}
		allIssues[issID] = newIss
		byExtRef[extRef] = newIss
		sum.IssuesOpened++
		sum.PRsLinked += len(newIss.ExternalPRRefs)
		sum.SyncedIssueID = append(sum.SyncedIssueID, issID)
	}

	for _, pr := range extPRs {
		prRef := strings.TrimSpace(pr.ExternalRef)
		if prRef == "" {
			continue
		}
		matchedAny := false
		for issID, iss := range allIssues {
			// Enforce zone boundary: an open PR event must NEVER mutate a secure Issue!
			if iss.Zone != connZone {
				continue
			}
			matches := false
			for _, ref := range pr.LinkedIssueRefs {
				if (iss.ExternalRef != "" && ref == iss.ExternalRef) || ref == iss.IssueID || (iss.ActiveCaseID != "" && ref == iss.ActiveCaseID) {
					matches = true
					break
				}
			}
			if !matches {
				continue
			}
			matchedAny = true
			nextPRs := mergeUniqueStrings(iss.ExternalPRRefs, []string{prRef})
			nextStatus := iss.Status
			if pr.State == "merged" && nextStatus != delivery.IssueReleased {
				nextStatus = delivery.IssueVerified
			}
			if !slices.Equal(iss.ExternalPRRefs, nextPRs) || nextStatus != iss.Status {
				iss.ExternalPRRefs = nextPRs
				iss.Status = nextStatus
				if err := s.UpdateIssue(ctx, iss); err != nil {
					return sum, err
				}
				allIssues[issID] = iss
				if iss.ExternalRef != "" {
					byExtRef[iss.ExternalRef] = iss
				}
				sum.PRsLinked++
			}
		}

		// If an open/merged PR has no separate Issue yet, track it as its own Thin Governance Envelope Issue!
		if !matchedAny && strings.TrimSpace(pr.Title) != "" {
			if prev, exists := byExtRef[prRef]; exists {
				if prev.Zone != connZone {
					return sum, fmt.Errorf("%w: external PR %s already bound in zone %s", ErrCrossZoneIDCollision, prRef, prev.Zone)
				}
				updated := prev
				updated.Title = pr.Title
				updated.ExternalPRRefs = mergeUniqueStrings(updated.ExternalPRRefs, []string{prRef})
				if pr.State == "merged" && updated.Status != delivery.IssueReleased {
					updated.Status = delivery.IssueVerified
				}
				if !equalIssueEnvelope(prev, updated) {
					if err := s.UpdateIssue(ctx, updated); err != nil {
						return sum, err
					}
					allIssues[updated.IssueID] = updated
					byExtRef[prRef] = updated
					sum.PRsLinked++
				}
			} else {
				issID := deterministicExternalIssueID(prRef)
				fbID := "fb_ext_" + shortRefDigest(prRef)
				channel := delivery.ChannelCustomerPortal
				if connZone == zone.Secure {
					channel = delivery.ChannelQATesting
				}
				author := strings.TrimSpace(pr.Author)
				if author == "" {
					author = connectorName
				}
				if err := s.RecordFeedback(ctx, delivery.Feedback{
					FeedbackID:    fbID,
					Channel:       channel,
					OriginZone:    connZone,
					Reporter:      author,
					Summary:       fmt.Sprintf("[PR %s] %s", prRef, pr.Title),
					LinkedIssueID: issID,
				}); err != nil {
					return sum, err
				}
				st := delivery.IssueOpen
				if pr.State == "merged" {
					st = delivery.IssueVerified
				}
				newIss := delivery.Issue{
					IssueID:        issID,
					Title:          pr.Title,
					Kind:           "feature",
					Severity:       delivery.SeverityMedium,
					Status:         st,
					Zone:           connZone,
					FeedbackIDs:    []string{fbID},
					ExternalRef:    prRef,
					ExternalPRRefs: []string{prRef},
				}
				if err := s.OpenIssue(ctx, newIss); err != nil {
					return sum, err
				}
				allIssues[issID] = newIss
				byExtRef[prRef] = newIss
				sum.IssuesOpened++
				sum.PRsLinked++
				sum.SyncedIssueID = append(sum.SyncedIssueID, issID)
			}
		}
	}

	slices.Sort(sum.SyncedIssueID)
	sum.SyncedIssueID = slices.Compact(sum.SyncedIssueID)
	return sum, nil
}

// PushExternalGovernanceStatus pushes strictly zone-checked governance status for an Issue or Case
// back to its linked external system (`external_ref` / `external_pr_refs`), blocking `secure -> open` write-down!
func (s *Service) PushExternalGovernanceStatus(ctx context.Context, connectorName, issueID, caseID string) error {
	conn, err := s.resolveConnector(connectorName)
	if err != nil {
		return err
	}

	if strings.TrimSpace(caseID) != "" {
		c, cErr := s.LoadCase(ctx, strings.TrimSpace(caseID))
		if cErr != nil {
			return cErr
		}
		if !zone.CanFlowDirect(c.Zone, conn.Zone()) {
			return fmt.Errorf("%w: case %s (%s) cannot push status to %s connector %q",
				zone.ErrZoneWriteDownDenied, c.ID, c.Zone, conn.Zone(), conn.Name())
		}
		targetRef := strings.TrimSpace(c.ExternalRef)
		if targetRef == "" {
			issues, _ := s.ListIssues(ctx, c.Zone)
			for _, iss := range issues {
				if iss.ActiveCaseID == c.ID && zone.CanFlowDirect(iss.Zone, conn.Zone()) {
					if iss.ExternalRef != "" {
						targetRef = iss.ExternalRef
						break
					}
					if len(iss.ExternalPRRefs) > 0 {
						targetRef = iss.ExternalPRRefs[0]
						break
					}
				}
			}
		}
		if targetRef == "" {
			return fmt.Errorf("case %q has no external_ref or linked issue external_ref to push", c.ID)
		}
		mergeSHA := s.latestCaseMergeSHA(ctx, c.ID)
		return conn.PushGovernanceStatus(ctx, port.ExternalStatusPush{
			TargetRef:      targetRef,
			EntityKind:     "case",
			EntityID:       c.ID,
			SourceZone:     c.Zone,
			State:          string(c.State),
			Summary:        fmt.Sprintf("케이스 %s 단계: %s", c.ID, c.State),
			GatesPassed:    c.GatesPassed,
			GatesTotal:     c.GatesTotal,
			MergeCommitSHA: mergeSHA,
		})
	}

	if strings.TrimSpace(issueID) == "" {
		return errors.New("either issue_id or case_id is required for external status push")
	}
	issues, err := s.ListIssues(ctx, zone.Secure)
	if err != nil {
		return err
	}
	iss, exists := issues[strings.TrimSpace(issueID)]
	if !exists {
		return fmt.Errorf("issue %q not found", issueID)
	}
	if !zone.CanFlowDirect(iss.Zone, conn.Zone()) {
		return fmt.Errorf("%w: issue %s (%s) cannot push status to %s connector %q",
			zone.ErrZoneWriteDownDenied, iss.IssueID, iss.Zone, conn.Zone(), conn.Name())
	}
	targetRef := strings.TrimSpace(iss.ExternalRef)
	if targetRef == "" && len(iss.ExternalPRRefs) > 0 {
		targetRef = iss.ExternalPRRefs[0]
	}
	if targetRef == "" {
		return fmt.Errorf("issue %q has no external_ref or external_pr_refs", iss.IssueID)
	}
	var gatesPassed, gatesTotal int
	var mergeSHA string
	if iss.ActiveCaseID != "" {
		if c, cErr := s.LoadCase(ctx, iss.ActiveCaseID); cErr == nil && zone.CanFlowDirect(c.Zone, conn.Zone()) {
			gatesPassed = c.GatesPassed
			gatesTotal = c.GatesTotal
			mergeSHA = s.latestCaseMergeSHA(ctx, c.ID)
		}
	}
	return conn.PushGovernanceStatus(ctx, port.ExternalStatusPush{
		TargetRef:      targetRef,
		EntityKind:     "issue",
		EntityID:       iss.IssueID,
		SourceZone:     iss.Zone,
		State:          string(iss.Status),
		Summary:        fmt.Sprintf("이슈 %s 상태: %s", iss.IssueID, iss.Status),
		GatesPassed:    gatesPassed,
		GatesTotal:     gatesTotal,
		MergeCommitSHA: mergeSHA,
	})
}

func (s *Service) latestCaseMergeSHA(ctx context.Context, caseID string) string {
	evs, err := s.store.ReadCase(ctx, caseID, 0)
	if err != nil {
		return ""
	}
	var sha string
	for _, ev := range evs {
		if string(ev.Type) == "case.closed" {
			// Avoid extra import cycle; simple JSON extract via existing service.go encoding/json
			sha = extractJSONStringField(ev.Data, "merge_commit_sha")
		}
	}
	return sha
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
	return slices.Compact(out)
}

func equalIssueEnvelope(a, b delivery.Issue) bool {
	return a.Title == b.Title && a.Status == b.Status && slices.Equal(a.ExternalPRRefs, b.ExternalPRRefs)
}
