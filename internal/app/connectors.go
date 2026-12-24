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
	ErrWebhookDeliveryInFlight    = errors.New("webhook delivery is currently in flight")
	ErrWebhookReplayStoreCorrupt  = errors.New("webhook replay store is unreadable or corrupted")
)

type outboundPolicyInspector interface {
	EndpointOrigin() string
	AllowsPublicPush() bool
}

// ConnectorInfo summarizes a registered external connector for CLI and Web BFF inspection.
type ConnectorInfo struct {
	CIStatus    bool      `json:"ci_status,omitempty"`
	CanDispatch bool      `json:"can_dispatch,omitempty"`
	Name        string    `json:"name"`
	Provider    string    `json:"provider"`
	Target      string    `json:"target"`
	WebBaseURL  string    `json:"web_base_url,omitempty"`
	Zone        zone.Zone `json:"zone"`
}

// SyncSummary reports the outcome of an inbound pull or webhook sync run.
type SyncSummary struct {
	Connector     string    `json:"connector"`
	Zone          zone.Zone `json:"zone"`
	IssuesOpened  int       `json:"issues_opened"`
	IssuesUpdated int       `json:"issues_updated"`
	PRsLinked     int       `json:"prs_linked"`
	SyncedIssueID []string  `json:"synced_issue_ids,omitempty"`
	CasesProposed []string  `json:"cases_proposed,omitempty"`
}

// WithConnectors attaches operator-configured ExternalConnectors (`[integrations.*]`) onto Service.
func (s *Service) WithConnectors(conns map[string]port.ExternalConnector) *Service {
	next := make(map[string]port.ExternalConnector, len(conns))
	for k, v := range conns {
		if v != nil {
			next[k] = v
		}
	}
	s.cfgMu.Lock()
	old := s.connectors
	s.connectors = next
	s.cfgMu.Unlock()
	closeRetiredConnectors(old, next)
	return s
}

func closeRetiredConnectors(old, next map[string]port.ExternalConnector) {
	for name, conn := range old {
		if worker, ok := conn.(interface{ CloseWorkers() }); ok && conn != next[name] {
			worker.CloseWorkers()
		}
	}
}

// ListConnectors returns registered ExternalConnectors visible to readerZone
// (`open` readers only see `open`-zone connectors).
func (s *Service) ListConnectors(readerZone zone.Zone) ([]ConnectorInfo, error) {
	if !readerZone.Valid() {
		return nil, zone.ErrInvalidZone
	}
	snap := s.connectorsSnapshot()
	names := make([]string, 0, len(snap))
	for name, c := range snap {
		if readerZone == zone.Open && c.Zone() != zone.Open {
			continue
		}
		names = append(names, name)
	}
	slices.Sort(names)
	out := make([]ConnectorInfo, 0, len(names))
	for _, name := range names {
		c := snap[name]
		_, ci := c.(port.CIStatusProvider)
		_, dispatch := c.(port.ReleaseWorkflowDispatcher)
		webBase := ""
		if ep, ok := c.(interface{ EndpointOrigin() string }); ok {
			orig := strings.TrimRight(strings.TrimSpace(ep.EndpointOrigin()), "/")
			lower := strings.ToLower(orig)
			switch {
			case lower == "https://api.github.com":
				webBase = "https://github.com"
			case strings.HasPrefix(lower, "https://api.") && strings.HasSuffix(lower, ".ghe.com"):
				webBase = "https://" + orig[len("https://api."):]
			case strings.HasPrefix(lower, "https://") || strings.HasPrefix(lower, "http://"):
				webBase = orig
			}
		}
		out = append(out, ConnectorInfo{CIStatus: ci, CanDispatch: dispatch,
			Name:       c.Name(),
			Provider:   c.Provider(),
			Target:     c.Target(),
			WebBaseURL: webBase,
			Zone:       c.Zone(),
		})
	}
	return out, nil
}

func (s *Service) resolveConnector(name string) (port.ExternalConnector, error) {
	if s.DeploymentTier() == "airgapped" {
		return nil, ErrTierForbidsExternalConnect
	}
	conn, ok := s.connectorByName(name)
	if !ok {
		return nil, fmt.Errorf("%w: %q", ErrConnectorNotConfigured, name)
	}
	if err := s.checkZoneAllowedByTier(conn.Zone()); err != nil {
		return nil, err
	}
	return conn, nil
}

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

// SyncingConnectors returns the sorted names of connectors currently executing PullExternalConnector
// that are visible to readerZone (`open` sees only `open` connectors; `secure` sees both).
func (s *Service) SyncingConnectors(readerZone zone.Zone) []string {
	s.syncingMu.Lock()
	defer s.syncingMu.Unlock()
	if len(s.syncingConnectors) == 0 {
		return nil
	}
	out := make([]string, 0, len(s.syncingConnectors))
	for name, z := range s.syncingConnectors {
		if readerZone == zone.Open && z != zone.Open {
			continue
		}
		out = append(out, name)
	}
	slices.Sort(out)
	return out
}

// IsConnectorSyncing reports whether any of the specified connectors (or any connector visible to
// readerZone when names is empty) is currently running PullExternalConnector.
func (s *Service) IsConnectorSyncing(readerZone zone.Zone, names ...string) bool {
	s.syncingMu.Lock()
	defer s.syncingMu.Unlock()
	if len(s.syncingConnectors) == 0 {
		return false
	}
	if len(names) == 0 {
		for _, z := range s.syncingConnectors {
			if readerZone == zone.Open && z != zone.Open {
				continue
			}
			return true
		}
		return false
	}
	for _, name := range names {
		if z, ok := s.syncingConnectors[name]; ok {
			if readerZone == zone.Open && z != zone.Open {
				continue
			}
			return true
		}
	}
	return false
}

func (s *Service) beginConnectorSync(name string, z zone.Zone) (release func(), alreadyRunning bool) {
	s.syncingMu.Lock()
	if s.syncingConnectors == nil {
		s.syncingConnectors = make(map[string]zone.Zone)
	}
	if _, exists := s.syncingConnectors[name]; exists {
		s.syncingMu.Unlock()
		return func() {}, true
	}
	s.syncingConnectors[name] = z
	s.syncingMu.Unlock()
	s.notifyRuntimeChange(z)
	return func() {
		s.syncingMu.Lock()
		delete(s.syncingConnectors, name)
		s.syncingMu.Unlock()
		s.notifyRuntimeChange(z)
	}, false
}

// PullExternalConnector fetches open Issues and PRs from a registered connector and ingests them
// as Thin Governance Envelopes within the connector's security Zone.
func (s *Service) PullExternalConnector(ctx context.Context, name string) (SyncSummary, error) {
	conn, err := s.resolveConnector(name)
	if err != nil {
		return SyncSummary{}, err
	}
	releaseSync, alreadyRunning := s.beginConnectorSync(conn.Name(), conn.Zone())
	if alreadyRunning {
		return SyncSummary{Zone: conn.Zone()}, nil
	}
	defer releaseSync()
	if s.stateRoot != "" {
		if stateful, ok := conn.(interface{ SetSyncStateDir(string) }); ok {
			stateful.SetSyncStateDir(filepath.Join(s.stateRoot, "issue-sync"))
		}
	}

	existingByExtRef := make(map[string]delivery.Issue)
	existing, listErr := s.ListIssues(ctx, conn.Zone())
	if listErr == nil {
		for _, iss := range existing {
			if ref := strings.TrimSpace(iss.ExternalRef); ref != "" {
				existingByExtRef[ref] = iss
			}
		}
	}

	var (
		issues []port.ExternalIssueEnvelope
		prs    []port.ExternalPREnvelope
	)
	if skipFetcher, ok := conn.(interface {
		FetchOpenItemsWithSkip(context.Context, func(extRef, state string) bool) ([]port.ExternalIssueEnvelope, []port.ExternalPREnvelope, error)
	}); ok {
		skipFn := func(extRef, state string) bool {
			prev, exists := existingByExtRef[strings.TrimSpace(extRef)]
			if !exists {
				return false
			}
			return shouldSkipExistingIssueSync(prev, state)
		}
		issues, prs, err = skipFetcher.FetchOpenItemsWithSkip(ctx, skipFn)
	} else {
		issues, prs, err = conn.FetchOpenItems(ctx)
	}
	if err != nil {
		return SyncSummary{}, err
	}

	// Connectors with incremental `state=all&since=...` sync already receive closed/modified issues
	// without periodic per-issue backfill lookups.
	incrementalSync := false
	if inc, ok := conn.(interface{ SupportsIncrementalIssueSync() bool }); ok && inc.SupportsIncrementalIssueSync() {
		incrementalSync = true
	}
	singleFetcher, hasIssueFetcher := conn.(interface {
		FetchIssueByRef(context.Context, string) (port.ExternalIssueEnvelope, bool, error)
	})
	prFetcher, hasPRFetcher := conn.(interface {
		FetchPRByRef(context.Context, string) (port.ExternalPREnvelope, bool, error)
	})
	if !incrementalSync && (hasIssueFetcher || hasPRFetcher) && listErr == nil {
		seen := make(map[string]bool, len(issues)+len(prs))
		for _, ei := range issues {
			seen[strings.TrimSpace(ei.ExternalRef)] = true
		}
		for _, pr := range prs {
			seen[strings.TrimSpace(pr.ExternalRef)] = true
		}
		var refs []string
		for _, iss := range existing {
			if isTerminalOrLinkedIssue(iss) {
				continue
			}
			extRef := strings.TrimSpace(iss.ExternalRef)
			if extRef == "" || seen[extRef] {
				continue
			}
			if iss.SourceConnector != "" && iss.SourceConnector != conn.Name() {
				continue
			}
			refs = append(refs, extRef)
			seen[extRef] = true
		}
		for _, ref := range s.nextIssueBackfill(conn.Name(), refs) {
			if err := ctx.Err(); err != nil {
				return SyncSummary{}, err
			}
			if hasIssueFetcher {
				if env, found, err := singleFetcher.FetchIssueByRef(ctx, ref); err == nil && found {
					issues = append(issues, env)
					continue
				}
			}
			if hasPRFetcher {
				if prEnv, found, err := prFetcher.FetchPRByRef(ctx, ref); err == nil && found {
					prs = append(prs, prEnv)
				}
			}
		}
	}
	return s.IngestExternalItems(ctx, conn.Name(), conn.Zone(), issues, prs)
}

// Rotate the bounded pull window even when a provider returns errors or deletes issues.
// A disk cursor lets independent CLI syncs continue the same rotation.
func (s *Service) nextIssueBackfill(connector string, refs []string) []string {
	const batch = 20
	if len(refs) <= batch {
		return refs
	}
	slices.Sort(refs)
	s.backfillMu.Lock()
	defer s.backfillMu.Unlock()
	if s.backfillAfter == nil {
		s.backfillAfter = make(map[string]string)
	}
	after := s.backfillAfter[connector]
	var dir, path string
	if s.stateRoot != "" {
		dir = filepath.Join(s.stateRoot, "issue-sync")
		path = filepath.Join(dir, shortRefDigest(connector)+".cursor")
		if raw, err := os.ReadFile(path); err == nil {
			after = string(raw)
		}
	}
	start, found := slices.BinarySearch(refs, after)
	if found {
		start++
	}
	selected := make([]string, batch)
	for i := range selected {
		selected[i] = refs[(start+i)%len(refs)]
	}
	last := selected[batch-1]
	s.backfillAfter[connector] = last
	if path != "" && os.MkdirAll(dir, 0700) == nil {
		if f, err := os.CreateTemp(dir, ".cursor-*"); err == nil {
			defer os.Remove(f.Name())
			_, werr := f.WriteString(last)
			if cerr := f.Close(); werr == nil && cerr == nil {
				_ = os.Rename(f.Name(), path)
			}
		}
	}
	return selected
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
	commitReplay, abortReplay, err := s.beginWebhookReplayLease(conn.Name(), headers, body)
	if err != nil {
		return SyncSummary{}, err
	}
	sum, ingestErr := s.IngestExternalItems(ctx, conn.Name(), conn.Zone(), issues, prs)
	if ingestErr != nil {
		abortReplay()
		return SyncSummary{}, ingestErr
	}
	if cErr := commitReplay(); cErr != nil {
		return SyncSummary{}, cErr
	}
	_ = s.ReconcilePendingReleaseClosesForConnector(ctx, conn.Zone(), conn.Name())
	return sum, nil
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
	if s.DeploymentTier() == "airgapped" {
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
		if strings.TrimSpace(iss.ExternalRef) != "" && (iss.SourceConnector == "" || iss.SourceConnector == connectorName) {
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
	var prevCaseSet map[string]bool
	if s.AutoProposeCasesEnabled() {
		if prevIDs, lErr := s.store.ListCases(ctx); lErr == nil {
			prevCaseSet = make(map[string]bool, len(prevIDs))
			for _, cid := range prevIDs {
				prevCaseSet[cid] = true
			}
		}
	}

	var pendingIssueUpdates []delivery.Issue
	var autoProposeUpdatedIDs []string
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
			if shouldSkipExistingIssueSync(prev, ei.State) {
				continue
			}
			updated := prev
			updated.Title = ei.Title
			if strings.TrimSpace(ei.Body) != "" || strings.HasPrefix(extRef, "github:") || strings.HasPrefix(extRef, "gitlab:") {
				updated.Body = strings.TrimSpace(ei.Body)
			}
			if safeIssueURL != "" {
				updated.ExternalURL = safeIssueURL
			}
			updated.Comments = mergeIssueComments(prev.Comments, ei.Comments, ei.CommentsPartial, ei.CommentsSynced)
			updated.ExternalPRRefs = mergeUniqueStrings(updated.ExternalPRRefs, ei.LinkedPRRefs)
			updated.ExternalPRURLs = mergePRURLMap(updated.ExternalPRURLs, updated.ExternalPRRefs, prURLByRef)
			if ei.State == "closed" && updated.Status != delivery.IssueReleased && updated.Status != delivery.IssueWontFix && updated.Status != delivery.IssueClosed {
				if prev.Status != delivery.IssueVerified || !s.isCaseClosedOrVerified(ctx, prev.ActiveCaseID) {
					updated.ExternallyVerified = true
				}
				updated.Status = delivery.IssueVerified
			} else if ei.State == "open" && prev.Status == delivery.IssueVerified && (prev.ExternallyVerified || !s.isCaseClosedOrVerified(ctx, prev.ActiveCaseID)) {
				updated.ExternallyVerified = false
				if strings.TrimSpace(updated.ActiveCaseID) != "" {
					updated.Status = delivery.IssueInCase
				} else {
					updated.Status = delivery.IssueOpen
				}
			}
			s.tagImportedIssue(ctx, &updated, ei, connectorName)
			if !equalIssueEnvelope(prev, updated) {
				pendingIssueUpdates = append(pendingIssueUpdates, updated)
				if added := len(updated.ExternalPRRefs) - len(prev.ExternalPRRefs); added > 0 {
					sum.PRsLinked += added
				}
				allIssues[updated.IssueID] = updated
				byExtRef[extRef] = updated
				sum.IssuesUpdated++
				sum.SyncedIssueID = append(sum.SyncedIssueID, updated.IssueID)
				if s.AutoProposeCasesEnabled() && strings.TrimSpace(updated.ActiveCaseID) == "" && updated.Status == delivery.IssueOpen {
					autoProposeUpdatedIDs = append(autoProposeUpdatedIDs, updated.IssueID)
				}
			}
			continue
		}

		sourceKey := connectorName + "\x00" + extRef
		issID := deterministicExternalIssueID(sourceKey)
		fbID := "fb_ext_" + shortRefDigest(sourceKey)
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
		extVerified := false
		if ei.State == "closed" {
			status = delivery.IssueVerified
			extVerified = true
		}
		mergedPRs := mergeUniqueStrings(nil, ei.LinkedPRRefs)
		newIss := delivery.Issue{
			IssueID:            issID,
			Title:              ei.Title,
			Body:               strings.TrimSpace(ei.Body),
			Comments:           convertIssueComments(ei.Comments),
			Kind:               kind,
			Severity:           sev,
			Status:             status,
			ExternallyVerified: extVerified,
			Zone:               connZone,
			FeedbackIDs:        []string{fbID},
			ExternalRef:        extRef,
			ExternalURL:        safeIssueURL,
			ExternalPRRefs:     mergedPRs,
			ExternalPRURLs:     mergePRURLMap(nil, mergedPRs, prURLByRef),
		}
		s.tagImportedIssue(ctx, &newIss, ei, connectorName)
		if err := s.OpenIssue(ctx, newIss); err != nil {
			return sum, err
		}
		allIssues[issID] = newIss
		byExtRef[extRef] = newIss
		sum.IssuesOpened++
		sum.PRsLinked += len(newIss.ExternalPRRefs)
		sum.SyncedIssueID = append(sum.SyncedIssueID, issID)
	}
	if len(pendingIssueUpdates) > 0 {
		if err := s.UpdateIssuesBatch(ctx, pendingIssueUpdates); err != nil {
			return sum, err
		}
		for _, issID := range autoProposeUpdatedIDs {
			s.autoProposeIssueIfEligible(ctx, issID)
		}
	}

	var casePRs casePRIndex
	var pendingPRUpdates []delivery.Issue
	for _, pr := range extPRs {
		prRef := strings.TrimSpace(pr.ExternalRef)
		if prRef == "" {
			continue
		}
		matchedAny := false
		for issID, iss := range allIssues {
			// Enforce zone boundary: an open PR event must NEVER mutate a secure Issue!
			if iss.Zone != connZone || (iss.SourceConnector != "" && iss.SourceConnector != connectorName) {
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
			nextExtVer := iss.ExternallyVerified
			if pr.State == "merged" && nextStatus != delivery.IssueReleased && nextStatus != delivery.IssueClosed && nextStatus != delivery.IssueWontFix {
				if iss.Status != delivery.IssueVerified || !s.isCaseClosedOrVerified(ctx, iss.ActiveCaseID) {
					nextExtVer = true
				}
				nextStatus = delivery.IssueVerified
			}
			if !slices.Equal(iss.ExternalPRRefs, nextPRs) || !maps.Equal(iss.ExternalPRURLs, nextPRURLs) || nextStatus != iss.Status || nextExtVer != iss.ExternallyVerified {
				prevCount := len(iss.ExternalPRRefs)
				iss.ExternalPRRefs = nextPRs
				iss.ExternalPRURLs = nextPRURLs
				iss.Status = nextStatus
				iss.ExternallyVerified = nextExtVer
				pendingPRUpdates = append(pendingPRUpdates, iss)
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
				setIssueSource(&updated, connectorName)
				if safePRURL != "" {
					updated.ExternalURL = safePRURL
				}
				updated.ExternalPRRefs = mergeUniqueStrings(updated.ExternalPRRefs, []string{prRef})
				updated.ExternalPRURLs = mergePRURLMap(updated.ExternalPRURLs, updated.ExternalPRRefs, prURLByRef)
				if pr.State == "merged" && updated.Status != delivery.IssueReleased && updated.Status != delivery.IssueClosed && updated.Status != delivery.IssueWontFix {
					if prev.Status != delivery.IssueVerified || !s.isCaseClosedOrVerified(ctx, prev.ActiveCaseID) {
						updated.ExternallyVerified = true
					}
					if s.isPRLinkedCaseArchived(connZone, updated.ActiveCaseID, pr.LinkedIssueRefs) {
						updated.Status = delivery.IssueClosed
					} else {
						updated.Status = delivery.IssueVerified
					}
				} else if pr.State == "closed" && updated.Status != delivery.IssueReleased && updated.Status != delivery.IssueClosed && updated.Status != delivery.IssueWontFix {
					updated.Status = delivery.IssueClosed
				} else if pr.State == "open" && (prev.Status == delivery.IssueVerified || prev.Status == delivery.IssueClosed) && (prev.ExternallyVerified || !s.isCaseClosedOrVerified(ctx, prev.ActiveCaseID)) {
					updated.ExternallyVerified = false
					if strings.TrimSpace(updated.ActiveCaseID) != "" {
						updated.Status = delivery.IssueInCase
					} else {
						updated.Status = delivery.IssueOpen
					}
				}
				if !equalIssueEnvelope(prev, updated) {
					pendingPRUpdates = append(pendingPRUpdates, updated)
					allIssues[updated.IssueID] = updated
					byExtRef[prRef] = updated
					sum.PRsLinked++
				}
			} else if !s.isCaseOwnedPR(ctx, connZone, connectorName, pr, &casePRs) {
				sourceKey := connectorName + "\x00" + prRef
				issID := deterministicExternalIssueID(sourceKey)
				fbID := "fb_ext_" + shortRefDigest(sourceKey)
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
				extVer := false
				if pr.State == "merged" {
					if s.isPRLinkedCaseArchived(connZone, "", pr.LinkedIssueRefs) {
						st = delivery.IssueClosed
					} else {
						st = delivery.IssueVerified
					}
					extVer = true
				} else if pr.State == "closed" {
					st = delivery.IssueClosed
				}
				newIss := delivery.Issue{
					IssueID:            issID,
					Title:              pr.Title,
					Kind:               "feature",
					Severity:           delivery.SeverityMedium,
					Status:             st,
					ExternallyVerified: extVer,
					Zone:               connZone,
					FeedbackIDs:        []string{fbID},
					ExternalRef:        prRef,
					ExternalURL:        safePRURL,
					ExternalPRRefs:     []string{prRef},
					ExternalPRURLs:     mergePRURLMap(nil, []string{prRef}, prURLByRef),
				}
				setIssueSource(&newIss, connectorName)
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
	if len(pendingPRUpdates) > 0 {
		if err := s.UpdateIssuesBatch(ctx, pendingPRUpdates); err != nil {
			return sum, err
		}
	}

	slices.Sort(sum.SyncedIssueID)
	sum.SyncedIssueID = slices.Compact(sum.SyncedIssueID)
	if s.AutoProposeCasesEnabled() {
		_, _ = s.ProposeCasesForUnlinkedIssues(ctx)
		if afterIDs, lErr := s.store.ListCases(ctx); lErr == nil {
			for _, cid := range afterIDs {
				if prevCaseSet == nil || !prevCaseSet[cid] {
					sum.CasesProposed = append(sum.CasesProposed, cid)
				}
			}
			slices.Sort(sum.CasesProposed)
		}
	}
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
	if s.DeploymentTier() == "vpc-private" {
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
	webhookInFlightLeaseSec       = 120             // 2-minute lease while ledger ingestion is in progress
	maxWebhookReplayStoreEntries  = 10000
)

type webhookReplayEntry struct {
	State     string `json:"state"` // "in_flight" | "committed"
	Token     string `json:"token,omitempty"`
	ExpiresAt int64  `json:"expires_at"`
}

func parseWebhookReplayStore(raw []byte, nowUnix int64) (map[string]webhookReplayEntry, error) {
	active := make(map[string]webhookReplayEntry)
	if len(strings.TrimSpace(string(raw))) == 0 {
		return active, nil
	}
	var structured map[string]webhookReplayEntry
	if err := json.Unmarshal(raw, &structured); err == nil {
		for k, ent := range structured {
			if ent.State == "" {
				return nil, fmt.Errorf("%w: entry %q missing state", ErrWebhookReplayStoreCorrupt, k)
			}
			if ent.ExpiresAt >= nowUnix {
				active[k] = ent
			}
		}
		return active, nil
	}
	// Backward-compatible upgrade for legacy map[string]int64 stores.
	var legacy map[string]int64
	if err := json.Unmarshal(raw, &legacy); err != nil {
		return nil, fmt.Errorf("%w: %v", ErrWebhookReplayStoreCorrupt, err)
	}
	for k, exp := range legacy {
		if exp >= nowUnix {
			active[k] = webhookReplayEntry{State: "committed", ExpiresAt: exp}
		}
	}
	return active, nil
}

// beginWebhookReplayLease acquires an `in_flight` lease for a webhook delivery before ledger writes.
// Concurrent duplicate deliveries fail with ErrWebhookDeliveryInFlight; already-committed deliveries fail
// with ErrWebhookReplayDetected; failed ledger writes call `abort()` to release the `in_flight` lease so
// provider retries can re-ingest cleanly without losing the event.
func (s *Service) beginWebhookReplayLease(connectorName string, headers map[string]string, body []byte) (func() error, func(), error) {
	return s.beginWebhookReplayLeaseWithExtra(connectorName, headers, body, nil)
}

func (s *Service) beginWebhookReplayLeaseWithExtra(connectorName string, headers map[string]string, body []byte, extraKeys []string) (func() error, func(), error) {
	nowUnix := time.Now().Unix()
	leaseToken := fmt.Sprintf("%x", time.Now().UTC().UnixNano())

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
	for _, ek := range extraKeys {
		if clean := strings.TrimSpace(ek); clean != "" {
			keys = append(keys, replayKey{key: clean, exp: nowUnix + webhookDeliveryIDRetentionSec})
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

	if strings.TrimSpace(s.stateRoot) == "" {
		s.evidenceMu.Lock()
		if s.memWebhookNonces == nil {
			s.memWebhookNonces = make(map[string]webhookReplayEntry)
		}
		for k, ent := range s.memWebhookNonces {
			if ent.ExpiresAt < nowUnix {
				delete(s.memWebhookNonces, k)
			}
		}
		for _, rk := range keys {
			if ent, seen := s.memWebhookNonces[rk.key]; seen && ent.ExpiresAt >= nowUnix {
				s.evidenceMu.Unlock()
				if ent.State == "in_flight" {
					return nil, nil, ErrWebhookDeliveryInFlight
				}
				return nil, nil, ErrWebhookReplayDetected
			}
		}
		for _, rk := range keys {
			s.memWebhookNonces[rk.key] = webhookReplayEntry{
				State:     "in_flight",
				Token:     leaseToken,
				ExpiresAt: nowUnix + webhookInFlightLeaseSec,
			}
		}
		s.evidenceMu.Unlock()

		commit := func() error {
			s.evidenceMu.Lock()
			defer s.evidenceMu.Unlock()
			commitNow := time.Now().Unix()
			for _, rk := range keys {
				s.memWebhookNonces[rk.key] = webhookReplayEntry{
					State:     "committed",
					ExpiresAt: commitNow + (rk.exp - nowUnix),
				}
			}
			return nil
		}
		abort := func() {
			s.evidenceMu.Lock()
			defer s.evidenceMu.Unlock()
			for _, rk := range keys {
				if cur, ok := s.memWebhookNonces[rk.key]; ok && cur.State == "in_flight" && cur.Token == leaseToken {
					delete(s.memWebhookNonces, rk.key)
				}
			}
		}
		return commit, abort, nil
	}

	if err := os.MkdirAll(s.stateRoot, 0o700); err != nil {
		return nil, nil, err
	}
	lockPath := filepath.Join(s.stateRoot, "webhook-deliveries.json.lock")
	target := filepath.Join(s.stateRoot, "webhook-deliveries.json")

	writeStore := func(active map[string]webhookReplayEntry) error {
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
	}

	s.evidenceMu.Lock()
	acquireErr := withExclusiveFileLock(lockPath, func() error {
		raw, rErr := os.ReadFile(target)
		if rErr != nil && !errors.Is(rErr, os.ErrNotExist) {
			return fmt.Errorf("%w: %v", ErrWebhookReplayStoreCorrupt, rErr)
		}
		var active map[string]webhookReplayEntry
		if rErr == nil {
			var pErr error
			active, pErr = parseWebhookReplayStore(raw, nowUnix)
			if pErr != nil {
				return pErr
			}
		} else {
			active = make(map[string]webhookReplayEntry)
		}
		for _, rk := range keys {
			if ent, seen := active[rk.key]; seen && ent.ExpiresAt >= nowUnix {
				if ent.State == "in_flight" {
					return ErrWebhookDeliveryInFlight
				}
				return ErrWebhookReplayDetected
			}
		}
		for _, rk := range keys {
			active[rk.key] = webhookReplayEntry{
				State:     "in_flight",
				Token:     leaseToken,
				ExpiresAt: nowUnix + webhookInFlightLeaseSec,
			}
		}
		return writeStore(active)
	})
	s.evidenceMu.Unlock()
	if acquireErr != nil {
		return nil, nil, acquireErr
	}

	commit := func() error {
		s.evidenceMu.Lock()
		defer s.evidenceMu.Unlock()
		return withExclusiveFileLock(lockPath, func() error {
			commitNow := time.Now().Unix()
			raw, rErr := os.ReadFile(target)
			if rErr != nil && !errors.Is(rErr, os.ErrNotExist) {
				return fmt.Errorf("%w: %v", ErrWebhookReplayStoreCorrupt, rErr)
			}
			active, pErr := parseWebhookReplayStore(raw, commitNow)
			if pErr != nil {
				return pErr
			}
			for _, rk := range keys {
				active[rk.key] = webhookReplayEntry{
					State:     "committed",
					ExpiresAt: commitNow + (rk.exp - nowUnix),
				}
			}
			return writeStore(active)
		})
	}
	abort := func() {
		s.evidenceMu.Lock()
		defer s.evidenceMu.Unlock()
		_ = withExclusiveFileLock(lockPath, func() error {
			abortNow := time.Now().Unix()
			raw, rErr := os.ReadFile(target)
			if rErr != nil {
				return nil
			}
			active, pErr := parseWebhookReplayStore(raw, abortNow)
			if pErr != nil {
				return nil
			}
			changed := false
			for _, rk := range keys {
				if cur, ok := active[rk.key]; ok && cur.State == "in_flight" && cur.Token == leaseToken {
					delete(active, rk.key)
					changed = true
				}
			}
			if !changed {
				return nil
			}
			return writeStore(active)
		})
	}
	return commit, abort, nil
}

func evictOldestReplayEntries(active map[string]webhookReplayEntry, limit int) {
	type kv struct {
		k   string
		exp int64
	}
	all := make([]kv, 0, len(active))
	for k, ent := range active {
		all = append(all, kv{k: k, exp: ent.ExpiresAt})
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
	snap := s.connectorsSnapshot()
	for _, conn := range snap {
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
	for _, d := range c.Decisions {
		if d.CaseProposal != nil {
			for _, id := range d.CaseProposal.IssueIDs {
				if iss, exists := issues[id]; exists && (readerZone != zone.Open || iss.Zone == zone.Open) {
					if !slices.Contains(issIDs, id) {
						issIDs = append(issIDs, id)
					}
				}
			}
		}
	}
	slices.Sort(issIDs)
	for _, id := range issIDs {
		iss := issues[id]
		appendUniq(delivery.ResolveExternalLinks(iss.ExternalRef, iss.ExternalURL, iss.ExternalPRRefs, iss.ExternalPRURLs, origins))
	}
	return links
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
	loaded   bool
	caseIDs  map[string]bool
	branches map[string]bool
	prURLs   map[string]bool
	prRefs   map[string]bool
}

// isCaseOwnedPR reports whether an external PR/MR was opened by or for an existing NERV Case
// (via NERV's `nerv/case-*` auto-PR branch convention, `Case.PullRequests`, or a Case ID reference),
// so NERV does not re-ingest its own Case PRs as new customer Feedback / Issues.
func (s *Service) isCaseOwnedPR(ctx context.Context, connZone zone.Zone, connectorName string, pr port.ExternalPREnvelope, idx *casePRIndex) bool {
	headRef := strings.ToLower(strings.TrimSpace(pr.HeadRef))
	if strings.HasPrefix(headRef, "nerv/case-") {
		return true
	}
	if !idx.loaded {
		idx.loaded = true
		idx.caseIDs = make(map[string]bool)
		idx.branches = make(map[string]bool)
		idx.prURLs = make(map[string]bool)
		idx.prRefs = make(map[string]bool)
		if s.store != nil {
			if caseIDs, err := s.store.ListCases(ctx); err == nil {
				for _, cid := range caseIDs {
					c, err := s.LoadCase(ctx, cid)
					if err != nil || c == nil || c.Zone != connZone {
						continue
					}
					idx.caseIDs[c.ID] = true
					idx.branches[strings.ToLower(casePRBranchName(c.ID))] = true
					for _, cpr := range c.PullRequests {
						if cpr.Connector != "" && cpr.Connector != connectorName {
							continue
						}
						if u := delivery.SanitizeExternalHTTPURL(cpr.URL); u != "" {
							idx.prURLs[u] = true
						}
						if b := strings.ToLower(strings.TrimSpace(cpr.HeadBranch)); b != "" {
							idx.branches[b] = true
						}
						if cpr.Number > 0 && strings.TrimSpace(cpr.Repo) != "" {
							repo := strings.ToLower(strings.TrimSpace(cpr.Repo))
							idx.prRefs[fmt.Sprintf("github:%s#%d", repo, cpr.Number)] = true
							idx.prRefs[fmt.Sprintf("gitlab:%s!%d", repo, cpr.Number)] = true
						}
					}
				}
			}
		}
	}
	if headRef != "" && idx.branches[headRef] {
		return true
	}
	if prRef := strings.ToLower(strings.TrimSpace(pr.ExternalRef)); prRef != "" && idx.prRefs[prRef] {
		return true
	}
	if prURL := delivery.SanitizeExternalHTTPURL(pr.URL); prURL != "" && idx.prURLs[prURL] {
		return true
	}
	for _, ref := range pr.LinkedIssueRefs {
		if idx.caseIDs[strings.TrimSpace(ref)] {
			return true
		}
	}
	return false
}
