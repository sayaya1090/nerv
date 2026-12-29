package app

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"slices"
	"strings"
	"time"

	"github.com/sayaya1090/nerv/internal/core/caseflow"
	"github.com/sayaya1090/nerv/internal/core/delivery"
	"github.com/sayaya1090/nerv/internal/core/ledger"
	"github.com/sayaya1090/nerv/internal/core/zone"
	"github.com/sayaya1090/nerv/internal/port"
)

// EffectiveIssuesForReadiness returns an issue map where any included issue still marked
// open/triaged/in_case whose linked ActiveCaseID is already Verified/Closed (and included in the release)
// is treated as IssueVerified so historical or race-window stale issue statuses never block deployment.
func (s *Service) EffectiveIssuesForReadiness(ctx context.Context, rel delivery.Release, issues map[string]delivery.Issue) map[string]delivery.Issue {
	if len(rel.IncludedIssue) == 0 || len(issues) == 0 {
		return issues
	}
	var cloned map[string]delivery.Issue
	for _, issID := range rel.IncludedIssue {
		iss, ok := issues[issID]
		if !ok {
			continue
		}
		if iss.Status != delivery.IssueInCase && iss.Status != delivery.IssueTriaged && iss.Status != delivery.IssueOpen {
			continue
		}
		cid := strings.TrimSpace(iss.ActiveCaseID)
		if cid == "" || !slices.Contains(rel.IncludedCases, cid) {
			continue
		}
		if !s.isCaseClosedOrVerified(ctx, cid) {
			continue
		}
		if cloned == nil {
			cloned = make(map[string]delivery.Issue, len(issues))
			for k, v := range issues {
				cloned[k] = v
			}
		}
		iss.Status = delivery.IssueVerified
		cloned[issID] = iss
	}
	if cloned != nil {
		return cloned
	}
	return issues
}

// ListReleases reconstructs all Releases visible to readerZone, protecting secure entries from open overwrites.
func (s *Service) ListReleases(ctx context.Context, readerZone zone.Zone) (map[string]delivery.Release, error) {
	zones := []zone.Zone{zone.Open}
	if readerZone == zone.Secure {
		zones = []zone.Zone{zone.Open, zone.Secure}
	}
	rels := make(map[string]delivery.Release)
	for _, z := range zones {
		zRels, err := s.syncZoneReleaseCache(ctx, readerZone, z)
		if err != nil {
			return nil, err
		}
		for id, r := range zRels {
			if prev, exists := rels[id]; exists && prev.Zone == zone.Secure && z == zone.Open {
				continue
			}
			rels[id] = r
		}
	}
	return rels, nil
}

// releaseConsumedDeployDecision reports whether a ReleaseDeployed event actually deployed a
// production stage that requires consuming the single-use DeployDecisionID. Non-production stages
// (dev, staging, post_release) never require or consume a production deploy approval.
func releaseConsumedDeployDecision(r delivery.Release) bool {
	decID := strings.TrimSpace(r.Deployment.DeployDecisionID)
	if decID == "" {
		return false
	}
	if len(r.DeploymentReceipts) > 0 {
		for _, rc := range r.DeploymentReceipts {
			env := rc.Environment
			if env == "" {
				env = r.Deployment.Environment
			}
			if env == delivery.EnvProduction {
				rcDec := strings.TrimSpace(rc.DeployDecisionID)
				if rcDec == "" || rcDec == decID {
					return true
				}
			}
		}
		return false
	}
	return r.Deployment.Environment == delivery.EnvProduction || r.Deployment.Environment == ""
}

// Consume a production approval when its external side effect is reserved. A failed
// or unconfirmed send still consumed the authorization for that attempt.
func (s *Service) consumeRolloutApproval(resolved map[string]delivery.VerifiedDecision, r delivery.Release) {
	id := r.Deployment.DeployDecisionID
	if r.State != delivery.ReleaseDeploying || r.Deployment.Rollout == nil || id == "" {
		return
	}
	env := r.Deployment.Environment
	if stID := strings.TrimSpace(r.Deployment.Rollout.StageID); stID != "" {
		if proj, ok := s.GetProject(stID, r.Zone); ok && proj.DefaultEnvironment != "" {
			env = proj.DefaultEnvironment
		}
	}
	if env != "" && env != delivery.EnvProduction {
		return
	}
	if decision, ok := resolved[id]; ok && decision.RefID == r.ReleaseID {
		decision.ConsumedByEntity = r.ReleaseID
		resolved[id] = decision
	}
}

// NextDeployDecisionID returns the first unused approval ID for this release.
func (s *Service) NextDeployDecisionID(ctx context.Context, releaseID string) (string, error) {
	resolved, err := s.AllResolvedDecisions(ctx)
	if err != nil {
		return "", err
	}
	base := "dec_deploy_" + releaseID
	id := base
	for n := 2; ; n++ {
		if _, used := resolved[id]; !used {
			break
		}
		id = fmt.Sprintf("%s_%d", base, n)
	}
	return id, nil
}

// NextDeployDecisionIDForCase picks a fresh deploy approval decision ID for (releaseID, caseID)
// using only the global release snapshot and the target case ledger, avoiding a full-case scan.
func (s *Service) NextDeployDecisionIDForCase(ctx context.Context, releaseID, caseID string) (string, error) {
	snap, err := s.loadReleaseGlobalSnapshot(ctx)
	if err != nil {
		return "", err
	}
	used := make(map[string]bool, len(snap.consumedDeploy)+len(snap.globalDecs)+4)
	for id := range snap.consumedDeploy {
		used[id] = true
	}
	for did, dec := range snap.globalDecs {
		if dec.Resolved {
			used[did] = true
		}
	}
	if rel, ok := snap.releases[releaseID]; ok && rel.Deployment.DeployDecisionID != "" {
		if prevCaseID := strings.TrimSpace(rel.Deployment.DeployCaseID); prevCaseID != "" && prevCaseID != strings.TrimSpace(caseID) {
			if prevCase, cErr := s.LoadCase(ctx, prevCaseID); cErr == nil && prevCase != nil {
				for did, dec := range prevCase.Decisions {
					if dec.Resolved {
						used[did] = true
					}
				}
			}
		}
	}
	if cleanCase := strings.TrimSpace(caseID); cleanCase != "" {
		if c, cErr := s.LoadCase(ctx, cleanCase); cErr == nil && c != nil {
			for did, dec := range c.Decisions {
				if dec.Resolved {
					used[did] = true
				}
			}
		}
	}
	base := "dec_deploy_" + releaseID
	id := base
	for n := 2; ; n++ {
		if !used[id] {
			break
		}
		id = fmt.Sprintf("%s_%d", base, n)
	}
	return id, nil
}

// collectCaseResolvedDecisions loads all resolved case decisions alongside the set of open-zone case IDs.
func (s *Service) collectCaseResolvedDecisions(ctx context.Context) (map[string]delivery.VerifiedDecision, map[string]bool, error) {
	ids, err := s.store.ListCases(ctx)
	if err != nil {
		return nil, nil, err
	}
	resolved := make(map[string]delivery.VerifiedDecision)
	openCaseIDs := make(map[string]bool)
	for _, cid := range ids {
		c, err := s.LoadCase(ctx, cid)
		if err != nil {
			return nil, nil, err
		}
		if c.Zone == zone.Open {
			openCaseIDs[c.ID] = true
		}
		for decID, d := range c.Decisions {
			if d.Resolved && d.SelectedOption != "" {
				resolved[decID] = delivery.VerifiedDecision{
					DecisionID:     decID,
					CaseID:         cid,
					Kind:           string(d.Kind),
					RefID:          d.RefID,
					TargetSHA:      strings.TrimSpace(d.TargetSHA256),
					SelectedOption: d.SelectedOption,
				}
			}
		}
	}
	return resolved, openCaseIDs, nil
}

// applyReleaseDecisionReplay updates single-use consumption/revocation state on resolved decisions
// for a single global release ledger event. Shared by AllResolvedDecisions and loadConsistentDeliverySnapshot.
func (s *Service) applyReleaseDecisionReplay(evType ledger.Type, r delivery.Release, resolved map[string]delivery.VerifiedDecision, activeWaiveByTarget map[string]string) {
	switch evType {
	case ledger.ReleasePlanned, ledger.ReleaseTestUpdated:
		s.consumeRolloutApproval(resolved, r)
		for _, ms := range r.TestSchedule {
			targetKey := r.ReleaseID + ":" + ms.MilestoneID
			if ms.Status == delivery.MilestoneWaived && ms.WaiveDecisionID != "" {
				if prevDec, hadPrev := activeWaiveByTarget[targetKey]; hadPrev && prevDec != ms.WaiveDecisionID {
					if pvd, ok := resolved[prevDec]; ok {
						pvd.ConsumedByEntity = "revoked:" + targetKey
						resolved[prevDec] = pvd
					}
				}
				if vd, ok := resolved[ms.WaiveDecisionID]; ok && !strings.HasPrefix(vd.ConsumedByEntity, "revoked:") {
					if vd.ConsumedByEntity == "" {
						vd.ConsumedByEntity = targetKey
						resolved[ms.WaiveDecisionID] = vd
					}
				}
				activeWaiveByTarget[targetKey] = ms.WaiveDecisionID
			} else if prevDec, hadPrev := activeWaiveByTarget[targetKey]; hadPrev {
				if pvd, ok := resolved[prevDec]; ok {
					pvd.ConsumedByEntity = "revoked:" + targetKey
					resolved[prevDec] = pvd
				}
				delete(activeWaiveByTarget, targetKey)
			}
		}
	case ledger.ReleaseDeployed:
		if releaseConsumedDeployDecision(r) {
			if vd, ok := resolved[r.Deployment.DeployDecisionID]; ok {
				vd.ConsumedByEntity = r.ReleaseID
				resolved[r.Deployment.DeployDecisionID] = vd
			}
		}
	case ledger.ReleaseRolledBack:
		if r.Deployment.DeployDecisionID != "" {
			if vd, ok := resolved[r.Deployment.DeployDecisionID]; ok {
				vd.ConsumedByEntity = "rolled_back:" + r.ReleaseID
				resolved[r.Deployment.DeployDecisionID] = vd
			}
		}
	}
}

func applyGlobalDecisionReplay(ev ledger.Event, pending map[string]caseflow.DecisionItem, resolved map[string]delivery.VerifiedDecision) {
	switch ev.Type {
	case ledger.DecisionRequested:
		var d caseflow.DecisionItem
		if json.Unmarshal(ev.Data, &d) == nil && d.DecisionID != "" {
			if d.Zone == "" {
				d.Zone = ev.Zone
			}
			pending[d.DecisionID] = d
		}
	case ledger.DecisionResolved:
		var p decisionResolvedPayload
		if json.Unmarshal(ev.Data, &p) == nil && p.DecisionID != "" {
			if d, ok := pending[p.DecisionID]; ok {
				d.Resolved = true
				d.SelectedOption = p.Action
				pending[p.DecisionID] = d
				resolved[p.DecisionID] = delivery.VerifiedDecision{
					DecisionID:     d.DecisionID,
					Kind:           string(d.Kind),
					RefID:          d.RefID,
					CaseID:         d.CaseID,
					TargetSHA:      d.TargetSHA256,
					SelectedOption: p.Action,
				}
			}
		}
	}
}

// AllResolvedDecisions collects target-bound VerifiedDecisions (including Kind, RefID, CaseID,
// SelectedOption, and single-use consumption tracking across global release events) so an approval
// can NEVER be replayed across Releases, Milestones, or wrong DecisionKinds!
func (s *Service) AllResolvedDecisions(ctx context.Context) (map[string]delivery.VerifiedDecision, error) {
	resolved, _, err := s.collectCaseResolvedDecisions(ctx)
	if err != nil {
		return nil, err
	}

	// Scan global ledgers to replay global release decisions and mark decisions already consumed
	// by deployed/rolled-back releases or waived milestones.
	// If a milestone that previously consumed a waive decision later transitions away from `waived`
	// (e.g. `waived -> failed`), permanently revoke that waive decision so it can NEVER be reused!
	activeWaiveByTarget := make(map[string]string)
	globalPending := make(map[string]caseflow.DecisionItem)
	for _, z := range []zone.Zone{zone.Open, zone.Secure} {
		evs, err := s.store.ReadGlobal(ctx, zone.Secure, z, 0)
		if err != nil {
			return nil, err
		}
		for _, ev := range evs {
			switch ev.Type {
			case ledger.DecisionRequested, ledger.DecisionResolved:
				if z == zone.Secure {
					applyGlobalDecisionReplay(ev, globalPending, resolved)
				}
			case ledger.ReleaseTestUpdated, ledger.ReleasePlanned, ledger.ReleaseDeployed, ledger.ReleaseRolledBack:
				var r delivery.Release
				if json.Unmarshal(ev.Data, &r) == nil {
					s.applyReleaseDecisionReplay(ev.Type, r, resolved, activeWaiveByTarget)
				}
			}
		}
	}
	return resolved, nil
}

// OrderedInbox returns pending DecisionItems sorted deterministically alongside a 6-hex snapshot token
// so CLI positional commands (`nerv decide 1 1 -snap <token>`) never hit a shifted card!
func (s *Service) OrderedInbox(ctx context.Context) ([]DashboardRow, []caseflow.DecisionItem, error) {
	rows, inbox, err := s.Dashboard(ctx)
	if err != nil {
		return nil, nil, err
	}
	slices.SortFunc(inbox, func(a, b caseflow.DecisionItem) int {
		if a.CaseID != b.CaseID {
			return strings.Compare(a.CaseID, b.CaseID)
		}
		return strings.Compare(a.DecisionID, b.DecisionID)
	})
	return rows, inbox, nil
}

// InboxSnapshotToken computes a short 6-character SHA-256 fingerprint of the current ordered inbox.
func InboxSnapshotToken(inbox []caseflow.DecisionItem) string {
	h := sha256.New()
	for _, d := range inbox {
		fmt.Fprintf(h, "%s:%s:%s\n", d.CaseID, d.DecisionID, d.Kind)
	}
	return hex.EncodeToString(h.Sum(nil))[:6]
}

func (s *Service) publishReleaseDeliverable(ctx context.Context, rel delivery.Release) (string, error) {
	if s.artifacts == nil {
		return "", nil
	}
	issues, err := s.ListIssues(ctx, rel.Zone)
	if err != nil {
		return "", err
	}
	resolved, err := s.AllResolvedDecisions(ctx)
	if err != nil {
		return "", err
	}
	md := delivery.RenderReleaseMarkdown(rel, issues, resolved, time.Now())
	uri := "releases/" + rel.ReleaseID

	// Compute monotonic version = max(existing) + 1 by letting Store.Publish assign Version when 0,
	// and reading back the assigned latest version!
	rec := port.ArtifactRecord{
		ArtifactURI:       uri,
		Version:           0, // auto-incremented by Store.Publish!
		SHA256:            sha256Hex([]byte(md)),
		Title:             fmt.Sprintf("%s (%s) 릴리즈 및 테스트/배포 계획서", rel.Version, rel.Title),
		Kind:              "markdown_deliverable",
		Canonical:         true,
		ProducerSeat:      "release-coordinator",
		ProducerArchetype: "qa-release",
		WorkspaceID:       rel.WorkspaceID,
		OriginZone:        rel.Zone,
		DerivedFrom:       []string{},
		Content:           md,
	}
	if err := s.artifacts.Publish(ctx, rec); err != nil {
		return "", err
	}
	latest, found, err := s.artifacts.Lookup(ctx, rel.Zone, uri)
	if err != nil {
		return "", err
	}
	if !found {
		return "", fmt.Errorf("published deliverable %q not found in hub after publish", uri)
	}
	return fmt.Sprintf("%s@v%d", uri, latest.Version), nil
}

type consistentDeliverySnapshot struct {
	rerunClaims    map[string]bool
	seqByZone      map[zone.Zone]int64
	releases       map[string]delivery.Release
	allIssues      map[string]delivery.Issue
	openIssue      map[string]delivery.Issue
	resolved       map[string]delivery.VerifiedDecision
	consumedDeploy map[string]bool
	globalDecs     map[string]caseflow.DecisionItem
}

func (s *Service) isRolloutApprovalConsumed(r delivery.Release) bool {
	if r.State != delivery.ReleaseDeploying || r.Deployment.Rollout == nil || r.Deployment.DeployDecisionID == "" {
		return false
	}
	env := r.Deployment.Environment
	if stID := strings.TrimSpace(r.Deployment.Rollout.StageID); stID != "" {
		if proj, ok := s.GetProject(stID, r.Zone); ok && proj.DefaultEnvironment != "" {
			env = proj.DefaultEnvironment
		}
	}
	return env == "" || env == delivery.EnvProduction
}

// loadReleaseGlobalSnapshot reads only the global Open/Secure ledger streams to derive
// release state, expected CAS sequence numbers, and consumed deploy decision IDs without
// scanning every case ledger file on disk.
func (s *Service) loadReleaseGlobalSnapshot(ctx context.Context) (consistentDeliverySnapshot, error) {
	snap := consistentDeliverySnapshot{
		seqByZone:      make(map[zone.Zone]int64, 2),
		releases:       make(map[string]delivery.Release),
		consumedDeploy: make(map[string]bool),
		globalDecs:     make(map[string]caseflow.DecisionItem),
		rerunClaims:    make(map[string]bool),
		resolved:       make(map[string]delivery.VerifiedDecision),
	}
	for _, z := range []zone.Zone{zone.Open, zone.Secure} {
		evs, err := s.store.ReadGlobal(ctx, zone.Secure, z, 0)
		if err != nil {
			return snap, err
		}
		if len(evs) > 0 {
			snap.seqByZone[z] = evs[len(evs)-1].Seq
		}
		for _, ev := range evs {
			switch ev.Type {
			case ledger.ReleaseRerunClaimed:
				if z == zone.Secure {
					var claim rerunClaim
					if err := json.Unmarshal(ev.Data, &claim); err != nil {
						return snap, err
					}
					snap.rerunClaims[claim.DecisionID] = true
				}
			case ledger.DecisionRequested, ledger.DecisionResolved:
				if z == zone.Secure {
					applyGlobalDecisionReplay(ev, snap.globalDecs, snap.resolved)
				}
			case ledger.ReleasePlanned, ledger.ReleaseTestUpdated, ledger.ReleaseDeployed, ledger.ReleaseRolledBack:
				var r delivery.Release
				if err := json.Unmarshal(ev.Data, &r); err != nil {
					return snap, err
				}
				if !(snap.releases[r.ReleaseID].Zone == zone.Secure && z == zone.Open) {
					snap.releases[r.ReleaseID] = r
				}
				switch ev.Type {
				case ledger.ReleasePlanned, ledger.ReleaseTestUpdated:
					if s.isRolloutApprovalConsumed(r) {
						snap.consumedDeploy[r.Deployment.DeployDecisionID] = true
					}
				case ledger.ReleaseDeployed:
					if releaseConsumedDeployDecision(r) {
						snap.consumedDeploy[r.Deployment.DeployDecisionID] = true
					}
				}
			}
		}
	}
	return snap, nil
}

func (cs consistentDeliverySnapshot) issuesForZone(z zone.Zone) map[string]delivery.Issue {
	if z == zone.Open {
		return cs.openIssue
	}
	return cs.allIssues
}

// loadConsistentDeliverySnapshot reads each global ledger stream ONCE and derives expectedSeq,
// releases, issues, and single-use decision consumption from the EXACT SAME event slice,
// eliminating cross-process TOCTOU windows between state checks and AppendGlobalIfSeq!
func (s *Service) loadConsistentDeliverySnapshot(ctx context.Context) (consistentDeliverySnapshot, error) {
	snap := consistentDeliverySnapshot{
		seqByZone: make(map[zone.Zone]int64, 2),
		releases:  make(map[string]delivery.Release),
		allIssues: make(map[string]delivery.Issue),
		openIssue: make(map[string]delivery.Issue),
		resolved:  make(map[string]delivery.VerifiedDecision),
	}
	resolved, openCaseIDs, err := s.collectCaseResolvedDecisions(ctx)
	if err != nil {
		return snap, err
	}
	snap.resolved = resolved

	rawAllIssues := make(map[string]delivery.Issue)
	rawOpenIssues := make(map[string]delivery.Issue)
	openReleaseIDs := make(map[string]bool)
	activeWaiveByTarget := make(map[string]string)
	globalPending := make(map[string]caseflow.DecisionItem)
	for _, z := range []zone.Zone{zone.Open, zone.Secure} {
		evs, err := s.store.ReadGlobal(ctx, zone.Secure, z, 0)
		if err != nil {
			return snap, err
		}
		if len(evs) > 0 {
			snap.seqByZone[z] = evs[len(evs)-1].Seq
		}
		for _, ev := range evs {
			switch ev.Type {
			case ledger.DecisionRequested, ledger.DecisionResolved:
				if z == zone.Secure {
					applyGlobalDecisionReplay(ev, globalPending, snap.resolved)
				}
			case ledger.IssueHandlingSet:
				var change issueHandlingChange
				if err := json.Unmarshal(ev.Data, &change); err != nil {
					return snap, err
				}
				if iss, ok := rawAllIssues[change.IssueID]; ok && iss.Zone == z {
					iss.HandlingOverride = change.Handling
					rawAllIssues[iss.IssueID] = iss
					if z == zone.Open {
						rawOpenIssues[iss.IssueID] = iss
					}
				}
			case ledger.IssueOpened, ledger.IssueUpdated:
				var iss delivery.Issue
				if err := json.Unmarshal(ev.Data, &iss); err != nil {
					return snap, err
				}
				iss.HandlingOverride = rawAllIssues[iss.IssueID].HandlingOverride
				if z == zone.Open {
					rawOpenIssues[iss.IssueID] = iss
				}
				if prev, exists := rawAllIssues[iss.IssueID]; exists && prev.Zone == zone.Secure && z == zone.Open {
					continue
				}
				rawAllIssues[iss.IssueID] = iss

			case ledger.ReleasePlanned, ledger.ReleaseTestUpdated, ledger.ReleaseDeployed, ledger.ReleaseRolledBack:
				var r delivery.Release
				if err := json.Unmarshal(ev.Data, &r); err != nil {
					return snap, err
				}
				if !(snap.releases[r.ReleaseID].Zone == zone.Secure && z == zone.Open) {
					snap.releases[r.ReleaseID] = r
				}
				if z == zone.Open && r.Zone == zone.Open && r.ReleaseID != "" {
					openReleaseIDs[r.ReleaseID] = true
				}
				s.applyReleaseDecisionReplay(ev.Type, r, snap.resolved, activeWaiveByTarget)
			}
		}
	}
	for rid, rel := range snap.releases {
		if rel.Zone != zone.Open {
			delete(openReleaseIDs, rid)
		}
	}
	secBindings, err := s.readSecureCrossZoneIssueBindings()
	if err != nil {
		return snap, err
	}
	snap.openIssue = delivery.ProjectIssuesForZone(rawOpenIssues, zone.Open, openCaseIDs, openReleaseIDs, nil)
	snap.allIssues = delivery.ProjectIssuesForZone(rawAllIssues, zone.Secure, nil, nil, secBindings)
	return snap, nil
}

func (s *Service) appendGlobalIfSeq(ctx context.Context, z zone.Zone, expectedLastSeq int64, evs ...ledger.Event) error {
	if casStore, ok := s.store.(port.ConditionalLedgerStore); ok {
		_, err := casStore.AppendGlobalIfSeq(ctx, z, expectedLastSeq, evs...)
		return err
	}
	_, err := s.store.AppendGlobal(ctx, z, evs...)
	return err
}

func (s *Service) hasMatchingReleaseDeliverable(ctx context.Context, rel delivery.Release) bool {
	if s.artifacts == nil {
		return true
	}
	contentBytes, _, err := s.artifacts.ReadContent(ctx, rel.Zone, "releases/"+rel.ReleaseID)
	if err != nil || len(contentBytes) == 0 {
		return false
	}
	txt := string(contentBytes)
	if !strings.Contains(txt, "`"+string(rel.State)+"`") {
		return false
	}
	if rel.State == delivery.ReleaseRolledBack && rel.Deployment.RollbackReason != "" {
		return strings.Contains(txt, rel.Deployment.RollbackReason)
	}
	return true
}
