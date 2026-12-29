package app

import (
	"context"
	"errors"
	"fmt"
	"maps"
	"regexp"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/sayaya1090/nerv/internal/core/delivery"
	"github.com/sayaya1090/nerv/internal/core/zone"
	"github.com/sayaya1090/nerv/internal/port"
)

const maxVaultMarkdownBytes = 512 << 10 // 512 KiB

var (
	ErrVaultNotConfigured      = errors.New("obsidian markdown vault is not configured")
	ErrVaultPathEscape         = errors.New("markdown document path escapes allowed vault directory or is not a .md file")
	ErrCaseNotClosedForRetro   = errors.New("case must be verified or closed before exporting a report or retrospective note")
	ErrDecisionAlreadyResolved = errors.New("cannot attach or modify reference documents on an already-resolved decision")
	ErrConnectorNotCISupported = errors.New("connector does not support CI workflow inspection")
)

var ciCommitSHARe = regexp.MustCompile(`^[0-9a-fA-F]{7,64}$`)

// WithVaults registers operator-configured Obsidian-compatible local Markdown vaults (`[vaults.<name>]`).
func (s *Service) WithVaults(vaults map[string]VaultConfig) *Service {
	next := make(map[string]VaultConfig, len(vaults))
	for k, v := range vaults {
		if strings.TrimSpace(v.Path) != "" {
			if v.Zone == "" {
				v.Zone = zone.Secure
			}
			next[k] = v
		}
	}
	s.cfgMu.Lock()
	s.vaults = next
	s.cfgMu.Unlock()
	return s
}

// ListVaults returns registered local Markdown vaults visible to readerZone.
func (s *Service) ListVaults(readerZone zone.Zone) []VaultConfig {
	if !readerZone.Valid() {
		return nil
	}
	snap := s.vaultsSnapshot()
	names := make([]string, 0, len(snap))
	for name, v := range snap {
		if readerZone == zone.Open && v.Zone != zone.Open {
			continue
		}
		names = append(names, name)
	}
	slices.Sort(names)
	out := make([]VaultConfig, 0, len(names))
	for _, n := range names {
		out = append(out, snap[n])
	}
	return out
}

// DeploymentTier returns the currently enforced deployment_tier on s (or empty when undeclared).
func (s *Service) DeploymentTier() zone.DeploymentTier {
	s.cfgMu.RLock()
	defer s.cfgMu.RUnlock()
	return zone.NormalizeDeploymentTier(s.deploymentTier)
}

// InspectReleaseCI evaluates read-only CI workflow runs strictly matching `(repo, required_workflow, candidate_sha)`
// for a Release visible to readerZone.
func (s *Service) InspectReleaseCI(ctx context.Context, releaseID string, readerZone zone.Zone) (*delivery.ReleaseCIReport, error) {
	if !readerZone.Valid() {
		return nil, zone.ErrInvalidZone
	}
	rels, err := s.ListReleases(ctx, readerZone)
	if err != nil {
		return nil, err
	}
	rel, ok := rels[strings.TrimSpace(releaseID)]
	if !ok {
		return nil, fmt.Errorf("release %q not found in zone %s", releaseID, readerZone)
	}
	return s.InspectCommitCI(ctx, rel, rel.Deployment.CandidateSHA, readerZone)
}

// InspectCommitCI queries the matching zone-safe CIStatusProvider for `rel` and `commitSHA` (never falling back to branch-latest runs).
// If multiple CI connectors exist and `rel.Deployment.Connector` is unset without a unique repo match, returns `OverallStatus = ambiguous`
// rather than picking an arbitrary repository's CI result.
func (s *Service) InspectCommitCI(ctx context.Context, rel delivery.Release, commitSHA string, readerZone zone.Zone) (*delivery.ReleaseCIReport, error) {
	return s.inspectCommitCI(ctx, rel, commitSHA, readerZone, true)
}

func (s *Service) inspectCommitCI(ctx context.Context, rel delivery.Release, commitSHA string, readerZone zone.Zone, publish bool) (*delivery.ReleaseCIReport, error) {
	if !readerZone.Valid() {
		return nil, zone.ErrInvalidZone
	}
	if readerZone == zone.Open && rel.Zone != zone.Open {
		return nil, zone.ErrZoneReadDenied
	}
	cleanSHA := strings.TrimSpace(commitSHA)
	if cleanSHA == "" {
		return nil, nil
	}
	if s.DeploymentTier() == "airgapped" {
		return nil, nil
	}
	conn, ciProv, ambiguous := s.selectCIConnectorForRelease(ctx, rel, readerZone)
	if ambiguous {
		return &delivery.ReleaseCIReport{
			CandidateSHA:      cleanSHA,
			RequiredWorkflows: slices.Clone(rel.Deployment.RequiredWorkflows),
			OverallStatus:     delivery.CIStatusAmbiguous,
			CheckedAt:         time.Now().UTC().Format(time.RFC3339),
			Error:             "복수 저장소 CI 커넥터가 등록되어 있습니다 - 릴리즈에 CI 커넥터를 고정해 선택하십시오",
		}, nil
	}
	if conn == nil || ciProv == nil {
		if len(rel.Deployment.RequiredWorkflows) == 0 && strings.TrimSpace(rel.Deployment.Connector) == "" {
			return nil, nil
		}
		return &delivery.ReleaseCIReport{
			Connector:         strings.TrimSpace(rel.Deployment.Connector),
			CandidateSHA:      cleanSHA,
			RequiredWorkflows: slices.Clone(rel.Deployment.RequiredWorkflows),
			OverallStatus:     delivery.CIStatusMissing,
			CheckedAt:         time.Now().UTC().Format(time.RFC3339),
			Error:             "일치하는 CI 커넥터를 찾을 수 없거나 구역 권한이 없습니다",
		}, nil
	}

	reqWFs := slices.Clone(rel.Deployment.RequiredWorkflows)
	if len(reqWFs) == 0 {
		reqWFs = slices.Clone(ciProv.RequiredWorkflows())
	}
	for _, m := range rel.TestSchedule {
		if wf := strings.TrimSpace(m.Workflow); wf != "" && !slices.Contains(reqWFs, wf) {
			reqWFs = append(reqWFs, wf)
		}
	}
	if pErr := s.enforceConnectorOutboundReadPolicy(conn, rel.Zone); pErr != nil {
		return &delivery.ReleaseCIReport{
			Connector:         conn.Name(),
			Provider:          conn.Provider(),
			Repo:              conn.Target(),
			CandidateSHA:      cleanSHA,
			RequiredWorkflows: reqWFs,
			OverallStatus:     delivery.CIStatusMissing,
			CheckedAt:         time.Now().UTC().Format(time.RFC3339),
			Error:             pErr.Error(),
		}, nil
	}
	checks, err := ciProv.FetchCommitCIStatus(ctx, cleanSHA, reqWFs)
	rep := &delivery.ReleaseCIReport{
		Connector:         conn.Name(),
		Provider:          conn.Provider(),
		Repo:              conn.Target(),
		CandidateSHA:      cleanSHA,
		RequiredWorkflows: reqWFs,
		Checks:            checks,
		CheckedAt:         time.Now().UTC().Format(time.RFC3339),
	}
	if err != nil {
		rep.OverallStatus = delivery.CIStatusMissing
		rep.Error = err.Error()
		return rep, nil
	}
	if runs, ok := ciProv.(port.ReleaseRunDispatcher); ok {
		for _, m := range rel.TestSchedule {
			receipt, found := rel.TestDispatchFor(m.StageID, m.Workflow)
			if !found || !strings.EqualFold(strings.TrimSpace(receipt.CandidateSHA), cleanSHA) || receipt.RunID == "" || slices.ContainsFunc(checks, func(c delivery.CIWorkflowCheck) bool { return c.Workflow == m.Workflow && c.RunID == receipt.RunID }) {
				continue
			}
			check, fetchErr := runs.FetchReleaseRun(ctx, m.Workflow, cleanSHA, receipt.RunID)
			if fetchErr != nil {
				rep.Error = fetchErr.Error()
				rep.OverallStatus = delivery.CIStatusMissing
				return rep, nil
			}
			replaced := false
			for i := range checks {
				if checks[i].Workflow == m.Workflow && checks[i].RunID == "" && checks[i].Status == delivery.CIStatusMissing {
					checks[i] = check
					replaced = true
					break
				}
			}
			if !replaced {
				checks = append(checks, check)
			}
		}
		rep.Checks = checks
	}
	for i := range checks {
		check := &checks[i]
		if (check.Status == delivery.CIStatusFailed || check.Status == delivery.CIStatusCancelled) && check.RunID != "" {
			if check.FailureSummary == "" && check.FailureLog == "" {
				if logProv, ok := ciProv.(port.CIFailureLogProvider); ok {
					if summary, logExcerpt, fErr := logProv.FetchRunFailureLog(ctx, *check); fErr == nil {
						check.FailureSummary = summary
						check.FailureLog = logExcerpt
					}
				}
			}
			continue
		}
		if check.Status != delivery.CIStatusPassed {
			continue
		}
		if slices.ContainsFunc(rel.TestSchedule, func(m delivery.TestMilestone) bool { return m.Workflow == check.Workflow && len(m.RequiredJobs) > 0 }) {
			if jobs, ok := ciProv.(port.CIJobProvider); ok {
				check.Jobs, err = jobs.FetchReleaseJobs(ctx, *check)
			}
			if err != nil {
				rep.Error = err.Error()
				rep.OverallStatus = delivery.CIStatusMissing
				return rep, nil
			}
			check.ReportEvidence = inspectMilestoneReports(ctx, ciProv, *check, rel.TestSchedule)
		}
		if publish {
			s.publishMilestoneCIArtifacts(ctx, ciProv, rel, *check)
		}
	}
	rep.OverallStatus = aggregateCIStatus(checks)
	return rep, nil
}

func (s *Service) publishMilestoneCIArtifacts(ctx context.Context, ci port.CIStatusProvider, rel delivery.Release, check delivery.CIWorkflowCheck) {
	if s.artifacts == nil || check.Status != delivery.CIStatusPassed || check.RunID == "" {
		return
	}
	prov, ok := ci.(port.CIDeliverableProvider)
	if !ok {
		return
	}
	for _, m := range rel.TestSchedule {
		spec := strings.TrimSpace(m.PublishArtifact)
		if spec == "" || m.Workflow != check.Workflow {
			continue
		}
		if m.StageID != "" && rel.StageBlockedByUpstream(m.StageID) {
			continue
		}
		disp, hasDisp := rel.TestDispatchFor(m.StageID, m.Workflow)
		if hasDisp && disp.CandidateSHA == rel.Deployment.CandidateSHA && disp.RunID != "" && disp.RunID != check.RunID {
			continue
		}
		artURI := "releases/" + rel.ReleaseID + "/" + m.MilestoneID
		receiptID := "ci-artifact:" + check.RunID
		existing, _ := s.artifacts.ListVisible(ctx, rel.Zone)
		alreadyPublished := false
		for _, rec := range existing {
			if rec.ArtifactURI == artURI && rec.GateReceipt.ReceiptID == receiptID {
				alreadyPublished = true
				break
			}
		}
		if alreadyPublished {
			continue
		}
		fname, raw, err := prov.FetchReleaseArtifact(ctx, check, spec)
		if err != nil || len(raw) == 0 {
			continue
		}
		sha := sha256Hex(raw)
		for _, rec := range existing {
			if rec.ArtifactURI == artURI && rec.SHA256 == sha {
				alreadyPublished = true
				break
			}
		}
		if alreadyPublished {
			continue
		}
		title := fmt.Sprintf("[%s] %s (%s)", rel.Version, m.Title, fname)
		if strings.TrimSpace(m.Title) == "" {
			title = fmt.Sprintf("[%s] %s", rel.Version, fname)
		}
		_ = s.artifacts.Publish(ctx, port.ArtifactRecord{
			ArtifactURI:       artURI,
			Version:           0,
			SHA256:            sha,
			Title:             title,
			Kind:              "markdown_deliverable",
			Canonical:         true,
			ProducerSeat:      "ci-" + check.Provider,
			ProducerArchetype: "qa-release",
			WorkspaceID:       rel.WorkspaceID,
			OriginZone:        rel.Zone,
			DerivedFrom:       []string{"releases/" + rel.ReleaseID},
			Content:           string(raw),
			GateReceipt: port.GateReceipt{
				ReceiptID: receiptID,
			},
		})
	}
}

func inspectMilestoneReports(ctx context.Context, ci port.CIStatusProvider, check delivery.CIWorkflowCheck, milestones []delivery.TestMilestone) map[string][]delivery.TestEvidence {
	prov, supported := ci.(port.CIReportProvider)
	type key struct{ platform, job, path string }
	type result struct {
		report delivery.TestRunReport
		err    error
	}
	cache := map[key]result{}
	evidence := map[string][]delivery.TestEvidence{}
	for _, m := range milestones {
		if m.Workflow != check.Workflow || m.Report == "" {
			continue
		}
		for _, platform := range slices.Sorted(maps.Keys(m.RequiredJobs)) {
			job := m.RequiredJobs[platform]
			value := "CI job did not pass"
			if check.Jobs[job] && supported {
				k := key{platform, job, m.Report}
				got, ok := cache[k]
				if !ok {
					got.report, got.err = prov.FetchReleaseReport(ctx, check, platform, job, m.Report)
					cache[k] = got
				}
				err := got.err
				if err == nil {
					err = got.report.Verify(check, job, platform, m.Required)
				}
				value = "passed"
				if err != nil {
					value = err.Error()
				}
			} else if !supported {
				value = "connector does not support test reports"
			}
			evidence[m.MilestoneID] = append(evidence[m.MilestoneID], delivery.TestEvidence{Name: platform + " · " + job, Value: value, URL: check.RunURL})
		}
	}
	return evidence
}

type latestWorkflowStatusProvider interface {
	FetchLatestWorkflowStatus(ctx context.Context) (string, []delivery.CIWorkflowCheck, error)
}

// InspectConnectorCI inspects workflow runs directly on a configured CI connector (`github` / `gitlab`),
// either for an explicit `commitSHA` or for the repository's latest workflow commit when `commitSHA == ""`.
// Non-CI connectors return `ErrConnectorNotCISupported`; query/auth/SHA/policy failures on a CI connector
// are preserved inside `rep.Error` so multi-connector CLI and Web views surface each repository's exact failure.
func (s *Service) InspectConnectorCI(ctx context.Context, connectorName, commitSHA string, readerZone zone.Zone) (*delivery.ReleaseCIReport, error) {
	if !readerZone.Valid() {
		return nil, zone.ErrInvalidZone
	}
	if s.DeploymentTier() == "airgapped" {
		return nil, ErrTierForbidsExternalConnect
	}
	conn, err := s.resolveConnector(strings.TrimSpace(connectorName))
	if err != nil {
		return nil, err
	}
	if readerZone == zone.Open && conn.Zone() != zone.Open {
		return nil, zone.ErrZoneReadDenied
	}
	ciProv, ok := conn.(port.CIStatusProvider)
	if !ok {
		return nil, fmt.Errorf("%w: connector %q (%s)", ErrConnectorNotCISupported, conn.Name(), conn.Provider())
	}
	reqWFs := slices.Clone(ciProv.RequiredWorkflows())
	cleanSHA := strings.TrimSpace(commitSHA)
	rep := &delivery.ReleaseCIReport{
		Connector:         conn.Name(),
		Provider:          conn.Provider(),
		Repo:              conn.Target(),
		CandidateSHA:      cleanSHA,
		RequiredWorkflows: reqWFs,
		CheckedAt:         time.Now().UTC().Format(time.RFC3339),
	}
	if pErr := s.enforceConnectorOutboundReadPolicy(conn, conn.Zone()); pErr != nil {
		rep.OverallStatus = delivery.CIStatusMissing
		rep.Error = pErr.Error()
		return rep, nil
	}
	var checks []delivery.CIWorkflowCheck
	var fetchErr error
	if cleanSHA != "" {
		if !ciCommitSHARe.MatchString(cleanSHA) {
			rep.OverallStatus = delivery.CIStatusMissing
			rep.Error = fmt.Sprintf("invalid commit SHA %q (expected 7..64 hex chars)", commitSHA)
			return rep, nil
		}
		checks, fetchErr = ciProv.FetchCommitCIStatus(ctx, cleanSHA, reqWFs)
	} else if latestProv, okLatest := conn.(latestWorkflowStatusProvider); okLatest {
		cleanSHA, checks, fetchErr = latestProv.FetchLatestWorkflowStatus(ctx)
		rep.CandidateSHA = cleanSHA
	} else {
		rep.OverallStatus = delivery.CIStatusMissing
		rep.Error = fmt.Sprintf("connector %q (%s) requires an explicit -sha commit hash", conn.Name(), conn.Provider())
		return rep, nil
	}
	rep.Checks = checks
	if fetchErr != nil {
		rep.OverallStatus = delivery.CIStatusMissing
		rep.Error = fetchErr.Error()
		return rep, nil
	}
	rep.OverallStatus = aggregateCIStatus(checks)
	return rep, nil
}

// HasLatestWorkflowConnectors reports in O(connectors) memory whether any connector visible to `readerZone`
// supports standalone repository workflow status inspection (`/api/releases/ci`).
func (s *Service) HasLatestWorkflowConnectors(readerZone zone.Zone) bool {
	if !readerZone.Valid() || s.DeploymentTier() == "airgapped" {
		return false
	}
	for _, c := range s.connectorsSnapshot() {
		if readerZone == zone.Open && c.Zone() != zone.Open {
			continue
		}
		if _, ok := c.(latestWorkflowStatusProvider); ok {
			return true
		}
	}
	return false
}

// ListConnectorCIReports collects latest workflow status summaries across all CI connectors visible to `readerZone`
// concurrently with a bounded per-connector timeout so slow external endpoints never compound serially.
func (s *Service) ListConnectorCIReports(ctx context.Context, readerZone zone.Zone, allowed ...string) []delivery.ReleaseCIReport {
	if !readerZone.Valid() || s.DeploymentTier() == "airgapped" {
		return nil
	}
	snap := s.connectorsSnapshot()
	if len(snap) == 0 {
		return nil
	}
	names := make([]string, 0, len(snap))
	for name, c := range snap {
		if allowed != nil && !slices.Contains(allowed, name) {
			continue
		}
		if readerZone == zone.Open && c.Zone() != zone.Open {
			continue
		}
		if _, ok := c.(latestWorkflowStatusProvider); ok {
			names = append(names, name)
		}
	}
	if len(names) == 0 {
		return nil
	}
	slices.Sort(names)
	results := make([]*delivery.ReleaseCIReport, len(names))
	var wg sync.WaitGroup
	for i, name := range names {
		wg.Add(1)
		go func(idx int, connName string) {
			defer wg.Done()
			qCtx, cancel := context.WithTimeout(ctx, 2500*time.Millisecond)
			rep, err := s.InspectConnectorCI(qCtx, connName, "", readerZone)
			cancel()
			if err == nil && rep != nil {
				results[idx] = rep
			}
		}(i, name)
	}
	wg.Wait()
	out := make([]delivery.ReleaseCIReport, 0, len(names))
	for _, rep := range results {
		if rep != nil {
			out = append(out, *rep)
		}
	}
	return out
}

func (s *Service) selectCIConnectorForRelease(ctx context.Context, rel delivery.Release, readerZone zone.Zone) (port.ExternalConnector, port.CIStatusProvider, bool) {
	snap := s.connectorsSnapshot()
	wantName := strings.TrimSpace(rel.Deployment.Connector)
	if wantName != "" {
		c, ok := snap[wantName]
		if !ok {
			return nil, nil, false
		}
		if readerZone == zone.Open && c.Zone() != zone.Open {
			return nil, nil, false
		}
		if c.Zone() != rel.Zone {
			return nil, nil, false
		}
		if ci, ok := c.(port.CIStatusProvider); ok {
			return c, ci, false
		}
		return nil, nil, false
	}

	type cand struct {
		conn port.ExternalConnector
		ci   port.CIStatusProvider
	}
	names := make([]string, 0, len(snap))
	for k := range snap {
		names = append(names, k)
	}
	slices.Sort(names)
	var candidates []cand
	for _, name := range names {
		c := snap[name]
		if readerZone == zone.Open && c.Zone() != zone.Open {
			continue
		}
		if c.Zone() != rel.Zone {
			continue
		}
		if ci, ok := c.(port.CIStatusProvider); ok {
			candidates = append(candidates, cand{conn: c, ci: ci})
		}
	}
	if len(candidates) == 0 {
		return nil, nil, false
	}
	if len(candidates) == 1 {
		return candidates[0].conn, candidates[0].ci, false
	}

	// Multiple CI connectors exist without an explicit `Deployment.Connector`:
	// Check whether linked Issues/Cases unambiguously reference a single `(provider, repo)` target!
	hintTargets := s.extractReleaseRepoHints(ctx, rel, readerZone)
	var repoMatched []cand
	for _, cd := range candidates {
		key := strings.ToLower(cd.conn.Provider() + ":" + strings.TrimSpace(cd.conn.Target()))
		if hintTargets[key] {
			repoMatched = append(repoMatched, cd)
		}
	}
	if len(repoMatched) == 1 {
		return repoMatched[0].conn, repoMatched[0].ci, false
	}
	return nil, nil, true
}

func (s *Service) extractReleaseRepoHints(ctx context.Context, rel delivery.Release, readerZone zone.Zone) map[string]bool {
	hints := make(map[string]bool)
	addExtRef := func(extRef string) {
		prov, rest, ok := strings.Cut(strings.TrimSpace(extRef), ":")
		if !ok {
			return
		}
		prov = strings.ToLower(strings.TrimSpace(prov))
		if prov != "github" && prov != "gitlab" {
			return
		}
		repo := rest
		if idx := strings.IndexAny(rest, "#!"); idx > 0 {
			repo = rest[:idx]
		}
		repo = strings.TrimSpace(repo)
		if repo != "" {
			hints[prov+":"+strings.ToLower(repo)] = true
		}
	}
	if issues, err := s.ListIssues(ctx, readerZone); err == nil {
		for _, iid := range rel.IncludedIssue {
			if iss, ok := issues[iid]; ok {
				addExtRef(iss.ExternalRef)
				for _, pr := range iss.ExternalPRRefs {
					addExtRef(pr)
				}
			}
		}
	}
	for _, cid := range rel.IncludedCases {
		if c, err := s.LoadCase(ctx, cid); err == nil && (readerZone != zone.Open || c.Zone == zone.Open) {
			addExtRef(c.ExternalRef)
			for _, pr := range c.ExternalPRRefs {
				addExtRef(pr)
			}
		}
	}
	return hints
}

func aggregateCIStatus(checks []delivery.CIWorkflowCheck) delivery.CIStatusState {
	if len(checks) == 0 {
		return delivery.CIStatusMissing
	}
	hasRunning := false
	hasMissing := false
	for _, c := range checks {
		switch c.Status {
		case delivery.CIStatusFailed, delivery.CIStatusCancelled:
			return delivery.CIStatusFailed
		case delivery.CIStatusRunning:
			hasRunning = true
		case delivery.CIStatusMissing:
			hasMissing = true
		}
	}
	if hasRunning {
		return delivery.CIStatusRunning
	}
	if hasMissing {
		return delivery.CIStatusMissing
	}
	return delivery.CIStatusPassed
}

// InspectReleaseGitOps queries the matching Argo CD GitOpsStatusProvider for a Release visible to readerZone.
func (s *Service) InspectReleaseGitOps(ctx context.Context, releaseID string, readerZone zone.Zone) (*delivery.ReleaseGitOpsReport, error) {
	if !readerZone.Valid() {
		return nil, zone.ErrInvalidZone
	}
	rels, err := s.ListReleases(ctx, readerZone)
	if err != nil {
		return nil, err
	}
	rel, ok := rels[strings.TrimSpace(releaseID)]
	if !ok {
		return nil, fmt.Errorf("release %q not found in zone %s", releaseID, readerZone)
	}
	return s.InspectAppGitOps(ctx, rel, readerZone)
}

// InspectAppGitOps evaluates read-only Argo CD application sync, revision alignment with candidate_sha, and live health.
func (s *Service) InspectAppGitOps(ctx context.Context, rel delivery.Release, readerZone zone.Zone) (*delivery.ReleaseGitOpsReport, error) {
	if !readerZone.Valid() {
		return nil, zone.ErrInvalidZone
	}
	if readerZone == zone.Open && rel.Zone != zone.Open {
		return nil, zone.ErrZoneReadDenied
	}
	if s.DeploymentTier() == "airgapped" {
		return nil, nil
	}
	conn, gp := s.selectGitOpsProvider(rel, readerZone)
	if conn == nil || gp == nil {
		return nil, nil
	}
	appName := strings.TrimSpace(rel.Deployment.GitOpsApp)
	if appName == "" {
		appName = gp.DefaultApplication()
	}
	if appName == "" {
		return nil, nil
	}
	if pErr := s.enforceConnectorOutboundReadPolicy(conn, rel.Zone); pErr != nil {
		return &delivery.ReleaseGitOpsReport{
			Connector:    gp.Name(),
			Provider:     gp.Provider(),
			Application:  appName,
			CandidateSHA: rel.Deployment.CandidateSHA,
			SyncStatus:   delivery.GitOpsSyncUnknown,
			HealthStatus: delivery.GitOpsHealthUnknown,
			CheckedAt:    time.Now().UTC().Format(time.RFC3339),
			Error:        pErr.Error(),
		}, nil
	}
	rep, err := gp.FetchGitOpsStatus(ctx, appName, rel.Deployment.CandidateSHA)
	if err != nil {
		return &delivery.ReleaseGitOpsReport{
			Connector:    gp.Name(),
			Provider:     gp.Provider(),
			Application:  appName,
			CandidateSHA: rel.Deployment.CandidateSHA,
			SyncStatus:   delivery.GitOpsSyncUnknown,
			HealthStatus: delivery.GitOpsHealthUnknown,
			CheckedAt:    time.Now().UTC().Format(time.RFC3339),
			Error:        err.Error(),
		}, nil
	}
	return &rep, nil
}

func (s *Service) selectGitOpsProvider(rel delivery.Release, readerZone zone.Zone) (port.ExternalConnector, port.GitOpsStatusProvider) {
	snap := s.connectorsSnapshot()
	want := strings.TrimSpace(rel.Deployment.GitOpsConnector)
	if want != "" {
		c, ok := snap[want]
		if !ok || (readerZone == zone.Open && c.Zone() != zone.Open) || c.Zone() != rel.Zone {
			return nil, nil
		}
		if gp, ok := c.(port.GitOpsStatusProvider); ok {
			return c, gp
		}
		return nil, nil
	}
	names := make([]string, 0, len(snap))
	for k := range snap {
		names = append(names, k)
	}
	slices.Sort(names)
	type cand struct {
		conn port.ExternalConnector
		gp   port.GitOpsStatusProvider
	}
	var matches []cand
	for _, n := range names {
		c := snap[n]
		if (readerZone == zone.Open && c.Zone() != zone.Open) || c.Zone() != rel.Zone {
			continue
		}
		if gp, ok := c.(port.GitOpsStatusProvider); ok {
			matches = append(matches, cand{conn: c, gp: gp})
		}
	}
	if len(matches) == 1 {
		return matches[0].conn, matches[0].gp
	}
	return nil, nil
}

// InspectReleaseCanary evaluates operator-allowlisted Prometheus canary metrics for a Release visible to readerZone.
func (s *Service) InspectReleaseCanary(ctx context.Context, releaseID string, readerZone zone.Zone) (*delivery.ReleaseCanaryReport, error) {
	if !readerZone.Valid() {
		return nil, zone.ErrInvalidZone
	}
	rels, err := s.ListReleases(ctx, readerZone)
	if err != nil {
		return nil, err
	}
	rel, ok := rels[strings.TrimSpace(releaseID)]
	if !ok {
		return nil, fmt.Errorf("release %q not found in zone %s", releaseID, readerZone)
	}
	return s.InspectPlanCanary(ctx, rel, readerZone)
}

// InspectPlanCanary queries Prometheus pre-deploy baseline vs post-deploy canary metrics when configured.
func (s *Service) InspectPlanCanary(ctx context.Context, rel delivery.Release, readerZone zone.Zone) (*delivery.ReleaseCanaryReport, error) {
	if !readerZone.Valid() {
		return nil, zone.ErrInvalidZone
	}
	if readerZone == zone.Open && rel.Zone != zone.Open {
		return nil, zone.ErrZoneReadDenied
	}
	if s.DeploymentTier() == "airgapped" {
		return nil, nil
	}
	conn, cp := s.selectCanaryProvider(rel, readerZone)
	if conn == nil || cp == nil {
		return nil, nil
	}
	if strings.TrimSpace(rel.Deployment.DeployedAt) == "" && rel.State != delivery.ReleaseReleased && rel.State != delivery.ReleaseRolledBack {
		return nil, nil
	}
	if pErr := s.enforceConnectorOutboundReadPolicy(conn, rel.Zone); pErr != nil {
		return &delivery.ReleaseCanaryReport{
			Connector:  cp.Name(),
			Provider:   cp.Provider(),
			ReleaseID:  rel.ReleaseID,
			DeployedAt: rel.Deployment.DeployedAt,
			Window:     cp.DefaultWindow(),
			State:      delivery.CanaryUnavailable,
			CheckedAt:  time.Now().UTC().Format(time.RFC3339),
			Error:      pErr.Error(),
		}, nil
	}
	rep, err := cp.FetchCanaryMetrics(ctx, rel.ReleaseID, rel.Deployment.DeployedAt, rel.Deployment.CanaryWindow)
	if err != nil {
		return &delivery.ReleaseCanaryReport{
			Connector:  cp.Name(),
			Provider:   cp.Provider(),
			ReleaseID:  rel.ReleaseID,
			DeployedAt: rel.Deployment.DeployedAt,
			Window:     cp.DefaultWindow(),
			State:      delivery.CanaryUnavailable,
			CheckedAt:  time.Now().UTC().Format(time.RFC3339),
			Error:      err.Error(),
		}, nil
	}
	return &rep, nil
}

func (s *Service) selectCanaryProvider(rel delivery.Release, readerZone zone.Zone) (port.ExternalConnector, port.CanaryMetricsProvider) {
	snap := s.connectorsSnapshot()
	want := strings.TrimSpace(rel.Deployment.CanaryConnector)
	if want != "" {
		c, ok := snap[want]
		if !ok || (readerZone == zone.Open && c.Zone() != zone.Open) || c.Zone() != rel.Zone {
			return nil, nil
		}
		if cp, ok := c.(port.CanaryMetricsProvider); ok {
			return c, cp
		}
		return nil, nil
	}
	names := make([]string, 0, len(snap))
	for k := range snap {
		names = append(names, k)
	}
	slices.Sort(names)
	type cand struct {
		conn port.ExternalConnector
		cp   port.CanaryMetricsProvider
	}
	var matches []cand
	for _, n := range names {
		c := snap[n]
		if (readerZone == zone.Open && c.Zone() != zone.Open) || c.Zone() != rel.Zone {
			continue
		}
		if cp, ok := c.(port.CanaryMetricsProvider); ok {
			matches = append(matches, cand{conn: c, cp: cp})
		}
	}
	if len(matches) == 1 {
		return matches[0].conn, matches[0].cp
	}
	return nil, nil
}
