package app

import (
	"context"
	"errors"
	"fmt"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"strings"

	"github.com/sayaya1090/nerv/internal/core/delivery"
	"github.com/sayaya1090/nerv/internal/core/zone"
	"github.com/sayaya1090/nerv/internal/port"
)

// PullExternalConnector fetches open Issues and PRs from a registered connector and ingests them
// as Thin Governance Envelopes within the connector's security Zone.
func (s *Service) PullExternalConnector(ctx context.Context, name string) (SyncSummary, error) {
	return s.PullWorkspaceConnector(ctx, "", name)
}

func (s *Service) PullWorkspaceConnector(ctx context.Context, wsID, name string) (SyncSummary, error) {
	conn, err := s.resolveConnector(name)
	if err != nil {
		return SyncSummary{}, err
	}
	if wsID != "" {
		ws, ok := s.Workspace(wsID)
		if !ok || !slices.Contains(ws.Connectors, name) {
			return SyncSummary{}, ErrCapabilityDenied
		}
	}
	if !s.permits(conn.Zone(), wsID, port.ConnectorAccess) {
		return SyncSummary{}, ErrCapabilityDenied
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
		// A failed issue listing also prevents the scheduled dependency read.
		return SyncSummary{}, errors.Join(err, s.syncIssueDependencies(ctx, conn, nil, true))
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
	sum, err := s.ingestExternalItems(ctx, conn.Name(), conn.Zone(), issues, prs, wsID == "")
	if err == nil {
		sum.IssuesUpdated += s.ReconcilePendingReleaseClosesForConnector(ctx, conn.Zone(), conn.Name())
	}
	return sum, err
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
	return s.ingestExternalItems(ctx, connectorName, connZone, extIssues, extPRs, true)
}

// Manual workspace sync proposes once, in scope, after all its connectors finish.
func (s *Service) ingestExternalItems(ctx context.Context, connectorName string, connZone zone.Zone, extIssues []port.ExternalIssueEnvelope, extPRs []port.ExternalPREnvelope, propose bool) (SyncSummary, error) {
	if s.DeploymentTier() == "airgapped" {
		return SyncSummary{}, ErrTierForbidsExternalConnect
	}
	if !connZone.Valid() {
		return SyncSummary{}, zone.ErrInvalidZone
	}
	if err := s.checkZoneAllowedByTier(connZone); err != nil {
		return SyncSummary{}, err
	}

	sum, err := s.persistExternalItems(ctx, connectorName, connZone, extIssues, extPRs)
	if err != nil {
		return sum, err
	}
	if conn, ok := s.connectorByName(connectorName); ok && conn.Zone() == connZone {
		if err := s.syncIssueDependencies(ctx, conn, extIssues, false); err != nil {
			return sum, err
		}
	}
	slices.Sort(sum.SyncedIssueID)
	sum.SyncedIssueID = slices.Compact(sum.SyncedIssueID)
	if propose && s.AutoProposeCasesEnabled() {
		sum.CasesProposed, _ = s.ProposeCasesForUnlinkedIssues(ctx)
	}
	return sum, nil
}

// Publish all issue and PR states before allowing proposal creation or acceptance.
// Do not hold this lock during connector I/O or proposal judging.
func (s *Service) persistExternalItems(ctx context.Context, connectorName string, connZone zone.Zone, extIssues []port.ExternalIssueEnvelope, extPRs []port.ExternalPREnvelope) (SyncSummary, error) {
	s.issueProposalMu.Lock()
	defer s.issueProposalMu.Unlock()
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
	openSources := make(map[string]bool)
	var pendingIssueUpdates []delivery.Issue
	for _, ei := range extIssues {
		extRef := strings.TrimSpace(ei.ExternalRef)
		if extRef == "" || strings.TrimSpace(ei.Title) == "" {
			continue
		}
		openSources[extRef] = ei.State == "open"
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
		if err := s.openIssue(ctx, newIss, false); err != nil {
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
			// An explicit open issue state wins over a reference from another PR.
			openIssue := openSources[iss.ExternalRef] && iss.ActiveCaseID == "" && iss.ExternalRef != prRef
			if pr.State == "merged" && !openIssue && nextStatus != delivery.IssueReleased && nextStatus != delivery.IssueClosed && nextStatus != delivery.IssueWontFix {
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

		// Even if the PR now links to a real issue, update its existing
		// standalone tracking record. Only create one for an unmatched PR.
		if (!matchedAny || byExtRef[prRef].IssueID != "") && strings.TrimSpace(pr.Title) != "" {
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
				if err := s.openIssue(ctx, newIss, false); err != nil {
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

	return sum, s.invalidateSyncedProposals(ctx, allIssues, connectorName, connZone)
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
		if !s.permits(conn.Zone(), c.WorkspaceID, port.ConnectorAccess) {
			return ErrCapabilityDenied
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
	if !s.permits(conn.Zone(), iss.WorkspaceID, port.ConnectorAccess) {
		return ErrCapabilityDenied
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
