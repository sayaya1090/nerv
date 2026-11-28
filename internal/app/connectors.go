package app

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"net"
	"net/url"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/sayaya1090/nerv/internal/core/caseflow"
	"github.com/sayaya1090/nerv/internal/core/delivery"
	"github.com/sayaya1090/nerv/internal/core/zone"
	"github.com/sayaya1090/nerv/internal/port"
)

var (
	ErrConnectorNotConfigured     = errors.New("external connector is not configured")
	ErrTierForbidsExternalConnect = errors.New("external connectors are forbidden under airgapped deployment_tier")
	ErrSecurePublicPushBlocked    = errors.New("secure connector push to public external host requires allow_outbound_push = true (and is forbidden under vpc-private)")
	ErrWebhookReplayDetected      = errors.New("duplicate or stale webhook delivery rejected by replay guard")
	ErrWebhookReplayStoreCorrupt  = errors.New("webhook replay store is unreadable or corrupted")
)

type outboundPolicyInspector interface {
	EndpointOrigin() string
	AllowsPublicPush() bool
}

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

// HandleExternalWebhook verifies HMAC-SHA256 webhook authenticity, enforces timestamp freshness & delivery-ID/payload
// replay deduplication, and ingests the resulting Issue / PR Thin Governance Envelopes.
func (s *Service) HandleExternalWebhook(ctx context.Context, name string, headers map[string]string, body []byte) (SyncSummary, error) {
	conn, err := s.resolveConnector(name)
	if err != nil {
		return SyncSummary{}, err
	}
	if tsRaw := webhookHeaderCI(headers, "X-Nerv-Timestamp"); tsRaw != "" {
		tsSec, parseErr := strconv.ParseInt(tsRaw, 10, 64)
		if parseErr != nil {
			return SyncSummary{}, port.ErrInvalidWebhookSignature
		}
		diff := time.Now().Unix() - tsSec
		if diff < -300 || diff > 300 {
			return SyncSummary{}, port.ErrInvalidWebhookSignature
		}
	}
	issues, prs, err := conn.VerifyAndParseWebhook(headers, body)
	if err != nil {
		return SyncSummary{}, err
	}
	if err := validateWebhookEventFreshness(body, time.Now()); err != nil {
		return SyncSummary{}, err
	}
	if err := s.recordAndCheckWebhookReplay(conn.Name(), headers, body); err != nil {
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
	prURLByRef := make(map[string]string, len(extPRs))
	for _, pr := range extPRs {
		if cleanURL := delivery.SanitizeExternalHTTPURL(pr.URL); cleanURL != "" && strings.TrimSpace(pr.ExternalRef) != "" {
			prURLByRef[strings.TrimSpace(pr.ExternalRef)] = cleanURL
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
		safeIssueURL := delivery.SanitizeExternalHTTPURL(ei.URL)
		if prev, exists := byExtRef[extRef]; exists {
			if prev.Zone != connZone {
				return sum, fmt.Errorf("%w: external_ref %s already bound in zone %s", ErrCrossZoneIDCollision, extRef, prev.Zone)
			}
			updated := prev
			updated.Title = ei.Title
			if safeIssueURL != "" {
				updated.ExternalURL = safeIssueURL
			}
			updated.ExternalPRRefs = mergeUniqueStrings(updated.ExternalPRRefs, ei.LinkedPRRefs)
			updated.ExternalPRURLs = mergePRURLMap(updated.ExternalPRURLs, updated.ExternalPRRefs, prURLByRef)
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
		// SECURITY INVARIANT: ALL external connector inputs (even on `secure` connectors) originate outside NERV's
		// verified execution boundary and MUST enter quarantined (`ExternalSourced = true` -> `tainted = true`)!
		if err := s.RecordFeedback(ctx, delivery.Feedback{
			FeedbackID:      fbID,
			Channel:         channel,
			OriginZone:      connZone,
			ExternalSourced: true,
			ExternalRef:     extRef,
			ExternalURL:     safeIssueURL,
			Reporter:        reporter,
			Summary:         fmt.Sprintf("[%s] %s", extRef, ei.Title),
			LinkedIssueID:   issID,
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
		mergedPRs := mergeUniqueStrings(nil, ei.LinkedPRRefs)
		newIss := delivery.Issue{
			IssueID:        issID,
			Title:          ei.Title,
			Kind:           kind,
			Severity:       sev,
			Status:         status,
			Zone:           connZone,
			FeedbackIDs:    []string{fbID},
			ExternalRef:    extRef,
			ExternalURL:    safeIssueURL,
			ExternalPRRefs: mergedPRs,
			ExternalPRURLs: mergePRURLMap(nil, mergedPRs, prURLByRef),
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
			nextPRURLs := mergePRURLMap(iss.ExternalPRURLs, nextPRs, prURLByRef)
			nextStatus := iss.Status
			if pr.State == "merged" && nextStatus != delivery.IssueReleased {
				nextStatus = delivery.IssueVerified
			}
			if !slices.Equal(iss.ExternalPRRefs, nextPRs) || !maps.Equal(iss.ExternalPRURLs, nextPRURLs) || nextStatus != iss.Status {
				prevCount := len(iss.ExternalPRRefs)
				iss.ExternalPRRefs = nextPRs
				iss.ExternalPRURLs = nextPRURLs
				iss.Status = nextStatus
				if err := s.UpdateIssue(ctx, iss); err != nil {
					return sum, err
				}
				allIssues[issID] = iss
				if iss.ExternalRef != "" {
					byExtRef[iss.ExternalRef] = iss
				}
				if len(nextPRs) > prevCount {
					sum.PRsLinked += len(nextPRs) - prevCount
				}
			}
		}

		// If an open/merged PR has no separate Issue yet, track it as its own Thin Governance Envelope Issue!
		if !matchedAny && strings.TrimSpace(pr.Title) != "" {
			safePRURL := delivery.SanitizeExternalHTTPURL(pr.URL)
			if prev, exists := byExtRef[prRef]; exists {
				if prev.Zone != connZone {
					return sum, fmt.Errorf("%w: external PR %s already bound in zone %s", ErrCrossZoneIDCollision, prRef, prev.Zone)
				}
				updated := prev
				updated.Title = pr.Title
				if safePRURL != "" {
					updated.ExternalURL = safePRURL
				}
				updated.ExternalPRRefs = mergeUniqueStrings(updated.ExternalPRRefs, []string{prRef})
				updated.ExternalPRURLs = mergePRURLMap(updated.ExternalPRURLs, updated.ExternalPRRefs, prURLByRef)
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
					FeedbackID:      fbID,
					Channel:         channel,
					OriginZone:      connZone,
					ExternalSourced: true,
					ExternalRef:     prRef,
					ExternalURL:     safePRURL,
					Reporter:        author,
					Summary:         fmt.Sprintf("[PR %s] %s", prRef, pr.Title),
					LinkedIssueID:   issID,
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
					ExternalURL:    safePRURL,
					ExternalPRRefs: []string{prRef},
					ExternalPRURLs: mergePRURLMap(nil, []string{prRef}, prURLByRef),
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
	if err := s.checkOutboundConnectorPolicy(conn); err != nil {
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
	return a.Title == b.Title &&
		a.Status == b.Status &&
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

func (s *Service) checkOutboundConnectorPolicy(conn port.ExternalConnector) error {
	if conn.Zone() != zone.Secure {
		return nil
	}
	// Fail-closed: a secure connector MUST expose a parseable http(s) EndpointOrigin.
	insp, ok := conn.(outboundPolicyInspector)
	if !ok {
		return fmt.Errorf("%w: %s does not expose endpoint origin policy", ErrSecurePublicPushBlocked, conn.Name())
	}
	origin := strings.TrimSpace(insp.EndpointOrigin())
	if origin == "" || origin == "(redacted)" {
		return fmt.Errorf("%w: %s has invalid or unverified endpoint origin", ErrSecurePublicPushBlocked, conn.Name())
	}
	u, err := url.Parse(origin)
	if err != nil || (u.Scheme != "https" && u.Scheme != "http") || u.Hostname() == "" {
		return fmt.Errorf("%w: %s has malformed endpoint origin %q", ErrSecurePublicPushBlocked, conn.Name(), origin)
	}
	if isPrivateOrInternalOrigin(origin) {
		return nil
	}
	if s.deploymentTier == "vpc-private" {
		return fmt.Errorf("%w: %s (%s) under vpc-private tier", ErrSecurePublicPushBlocked, conn.Name(), origin)
	}
	if !insp.AllowsPublicPush() {
		return fmt.Errorf("%w: %s (%s)", ErrSecurePublicPushBlocked, conn.Name(), origin)
	}
	return nil
}

func isPrivateOrInternalOrigin(rawURL string) bool {
	u, err := url.Parse(strings.TrimSpace(rawURL))
	if err != nil || u.Hostname() == "" {
		return false
	}
	host := strings.ToLower(strings.Trim(u.Hostname(), "[]"))
	if host == "localhost" || strings.HasSuffix(host, ".localhost") ||
		strings.HasSuffix(host, ".internal") || strings.HasSuffix(host, ".corp") || strings.HasSuffix(host, ".lan") {
		return true
	}
	if ip := net.ParseIP(host); ip != nil {
		return ip.IsLoopback() || ip.IsPrivate()
	}
	return false
}

func webhookHeaderCI(headers map[string]string, name string) string {
	for k, v := range headers {
		if strings.EqualFold(strings.TrimSpace(k), name) {
			return strings.TrimSpace(v)
		}
	}
	return ""
}

// validateWebhookEventFreshness rejects stale (>24h old) or far-future (>15m) signed webhook events
// whenever the provider payload carries an explicit event timestamp (`event_time`, `timestamp`, or
// `issue`/`pull_request`/`object_attributes` `updated_at`), preventing delayed replay of captured events.
func validateWebhookEventFreshness(body []byte, now time.Time) error {
	if len(body) == 0 {
		return nil
	}
	var probe struct {
		EventTime int64  `json:"event_time"`
		Timestamp string `json:"timestamp"`
		Issue     struct {
			UpdatedAt string `json:"updated_at"`
		} `json:"issue"`
		PullRequest struct {
			UpdatedAt string `json:"updated_at"`
		} `json:"pull_request"`
		ObjectAttributes struct {
			UpdatedAt string `json:"updated_at"`
		} `json:"object_attributes"`
	}
	if err := json.Unmarshal(body, &probe); err != nil {
		return nil
	}
	const maxPast = 24 * time.Hour
	const maxFuture = 15 * time.Minute
	checkTime := func(evTime time.Time) error {
		age := now.Sub(evTime)
		if age > maxPast || age < -maxFuture {
			return ErrWebhookReplayDetected
		}
		return nil
	}
	if probe.EventTime > 0 {
		return checkTime(time.Unix(probe.EventTime, 0))
	}
	for _, cand := range []string{probe.Timestamp, probe.Issue.UpdatedAt, probe.PullRequest.UpdatedAt, probe.ObjectAttributes.UpdatedAt} {
		raw := strings.TrimSpace(cand)
		if raw == "" {
			continue
		}
		for _, layout := range []string{time.RFC3339Nano, time.RFC3339, "2006-01-02 15:04:05 MST"} {
			if parsed, err := time.Parse(layout, raw); err == nil {
				return checkTime(parsed)
			}
		}
	}
	return nil
}

const (
	webhookDeliveryIDRetentionSec = 365 * 24 * 3600 // 1-year retention for explicit delivery UUIDs
	webhookSignatureRetentionSec  = 30 * 24 * 3600  // 30-day retention for signature+body digests
	maxWebhookReplayStoreEntries  = 10000
)

func (s *Service) recordAndCheckWebhookReplay(connectorName string, headers map[string]string, body []byte) error {
	nowUnix := time.Now().Unix()

	type replayKey struct {
		key string
		exp int64
	}
	var keys []replayKey
	for _, hName := range []string{"X-GitHub-Delivery", "X-Gitlab-Event-UUID", "X-Nerv-Delivery"} {
		if id := webhookHeaderCI(headers, hName); id != "" {
			keys = append(keys, replayKey{key: connectorName + ":id:" + id, exp: nowUnix + webhookDeliveryIDRetentionSec})
		}
	}
	sigCombined := webhookHeaderCI(headers, "X-Slack-Signature") + "|" +
		webhookHeaderCI(headers, "X-Slack-Request-Timestamp") + "|" +
		webhookHeaderCI(headers, "X-Hub-Signature-256") + "|" +
		webhookHeaderCI(headers, "X-Nerv-Signature-256") + "|" +
		webhookHeaderCI(headers, "Sentry-Hook-Signature")
	h := sha256.New()
	_, _ = h.Write([]byte(connectorName + "\x00" + sigCombined + "\x00"))
	_, _ = h.Write(body)
	keys = append(keys, replayKey{key: connectorName + ":sig:" + hex.EncodeToString(h.Sum(nil)), exp: nowUnix + webhookSignatureRetentionSec})

	s.evidenceMu.Lock()
	defer s.evidenceMu.Unlock()

	if strings.TrimSpace(s.stateRoot) == "" {
		if s.memWebhookNonces == nil {
			s.memWebhookNonces = make(map[string]int64)
		}
		for k, exp := range s.memWebhookNonces {
			if exp < nowUnix {
				delete(s.memWebhookNonces, k)
			}
		}
		for _, rk := range keys {
			if exp, seen := s.memWebhookNonces[rk.key]; seen && exp >= nowUnix {
				return ErrWebhookReplayDetected
			}
		}
		for _, rk := range keys {
			s.memWebhookNonces[rk.key] = rk.exp
		}
		return nil
	}

	if err := os.MkdirAll(s.stateRoot, 0o700); err != nil {
		return err
	}
	lockPath := filepath.Join(s.stateRoot, "webhook-deliveries.json.lock")
	target := filepath.Join(s.stateRoot, "webhook-deliveries.json")
	return withExclusiveFileLock(lockPath, func() error {
		active := make(map[string]int64)
		raw, rErr := os.ReadFile(target)
		if rErr != nil && !errors.Is(rErr, os.ErrNotExist) {
			return fmt.Errorf("%w: %v", ErrWebhookReplayStoreCorrupt, rErr)
		}
		if rErr == nil && len(strings.TrimSpace(string(raw))) > 0 {
			var onDisk map[string]int64
			if uErr := json.Unmarshal(raw, &onDisk); uErr != nil {
				return fmt.Errorf("%w: %v", ErrWebhookReplayStoreCorrupt, uErr)
			}
			for k, exp := range onDisk {
				if exp >= nowUnix {
					active[k] = exp
				}
			}
		}
		for _, rk := range keys {
			if exp, seen := active[rk.key]; seen && exp >= nowUnix {
				return ErrWebhookReplayDetected
			}
		}
		for _, rk := range keys {
			active[rk.key] = rk.exp
		}
		if len(active) > maxWebhookReplayStoreEntries {
			evictOldestReplayEntries(active, maxWebhookReplayStoreEntries)
		}
		data, err := json.Marshal(active)
		if err != nil {
			return err
		}
		tmp := target + ".tmp"
		if err := os.WriteFile(tmp, data, 0o600); err != nil {
			return err
		}
		return os.Rename(tmp, target)
	})
}

func evictOldestReplayEntries(active map[string]int64, limit int) {
	type kv struct {
		k   string
		exp int64
	}
	all := make([]kv, 0, len(active))
	for k, exp := range active {
		all = append(all, kv{k: k, exp: exp})
	}
	slices.SortFunc(all, func(a, b kv) int {
		if a.exp != b.exp {
			if a.exp < b.exp {
				return -1
			}
			return 1
		}
		return strings.Compare(a.k, b.k)
	})
	for i := 0; i < len(all)-limit; i++ {
		delete(active, all[i].k)
	}
}

// ConnectorProviderOrigins returns sanitized `provider -> origin` mappings visible in readerZone
// so Web BFF responses can build clickable links for enterprise self-hosted trackers.
func (s *Service) ConnectorProviderOrigins(readerZone zone.Zone) map[string]string {
	out := make(map[string]string)
	for _, conn := range s.connectors {
		if readerZone == zone.Open && conn.Zone() != zone.Open {
			continue
		}
		if insp, ok := conn.(outboundPolicyInspector); ok {
			orig := insp.EndpointOrigin()
			if orig != "" && orig != "(redacted)" {
				if _, exists := out[conn.Provider()]; !exists {
					out[conn.Provider()] = orig
				}
			}
		}
	}
	return out
}

// ResolveCaseExternalLinks aggregates deduplicated external tracker/PR links from both Case fields
// and any zone-visible Issues linked to c.ID (`ActiveCaseID == c.ID`).
func (s *Service) ResolveCaseExternalLinks(c *caseflow.Case, issues map[string]delivery.Issue, origins map[string]string, readerZone zone.Zone) []delivery.ExternalLink {
	if c == nil || (readerZone == zone.Open && c.Zone != zone.Open) {
		return nil
	}
	var links []delivery.ExternalLink
	seen := make(map[string]bool)
	appendUniq := func(items []delivery.ExternalLink) {
		for _, it := range items {
			if it.Ref == "" || seen[it.Ref] {
				continue
			}
			seen[it.Ref] = true
			links = append(links, it)
		}
	}
	appendUniq(delivery.ResolveExternalLinks(c.ExternalRef, c.ExternalURL, c.ExternalPRRefs, c.ExternalPRURLs, origins))
	var issIDs []string
	for id, iss := range issues {
		if iss.ActiveCaseID == c.ID && (readerZone != zone.Open || iss.Zone == zone.Open) {
			issIDs = append(issIDs, id)
		}
	}
	slices.Sort(issIDs)
	for _, id := range issIDs {
		iss := issues[id]
		appendUniq(delivery.ResolveExternalLinks(iss.ExternalRef, iss.ExternalURL, iss.ExternalPRRefs, iss.ExternalPRURLs, origins))
	}
	return links
}
