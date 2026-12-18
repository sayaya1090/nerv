package app

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/sayaya1090/nerv/internal/core/caseflow"
	"github.com/sayaya1090/nerv/internal/core/delivery"
	"github.com/sayaya1090/nerv/internal/core/ledger"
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
func (s *Service) DeploymentTier() string {
	s.cfgMu.RLock()
	defer s.cfgMu.RUnlock()
	return s.deploymentTier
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
		s.publishMilestoneCIArtifacts(ctx, ciProv, rel, *check)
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

// AttachVaultDoc reads a single Markdown file strictly inside an operator-configured Vault (`[vaults.<name>]`)
// and attaches an immutable, version/SHA-256-pinned `reference_only` DocReference onto `caseID` (and optional unresolved `decisionID`).
// Raw filesystem directory paths are NEVER accepted here (enforcing web API confinement).
func (s *Service) AttachVaultDoc(ctx context.Context, caseID, decisionID, vaultName, relFilePath string) (delivery.DocReference, error) {
	return s.attachVaultDocInternal(ctx, caseID, decisionID, vaultName, relFilePath, false)
}

// AttachVaultDocCLI supports local operator CLI usage (`nerv doc attach`), permitting an explicit local vault directory
// ONLY when zero `[vaults.*]` entries are configured and binding any ad-hoc directory strictly to `zone.Secure` (never `open`).
func (s *Service) AttachVaultDocCLI(ctx context.Context, caseID, decisionID, vaultNameOrDir, relFilePath string) (delivery.DocReference, error) {
	return s.attachVaultDocInternal(ctx, caseID, decisionID, vaultNameOrDir, relFilePath, true)
}

func (s *Service) attachVaultDocInternal(ctx context.Context, caseID, decisionID, vaultNameOrDir, relFilePath string, allowCLIDirectPath bool) (delivery.DocReference, error) {
	c, err := s.LoadCase(ctx, strings.TrimSpace(caseID))
	if err != nil {
		return delivery.DocReference{}, err
	}
	if err := s.checkZoneAllowedByTier(c.Zone); err != nil {
		return delivery.DocReference{}, err
	}
	vc, err := s.resolveVault(vaultNameOrDir, c.Zone, allowCLIDirectPath)
	if err != nil {
		return delivery.DocReference{}, err
	}
	if !zone.CanFlowDirect(vc.Zone, c.Zone) {
		return delivery.DocReference{}, fmt.Errorf("%w: cannot attach %s vault document to %s case %s",
			zone.ErrZoneWriteDownDenied, vc.Zone, c.Zone, c.ID)
	}
	snap, err := readVaultMarkdownSnapshot(vc, relFilePath)
	if err != nil {
		return delivery.DocReference{}, err
	}
	return s.recordDocReference(ctx, c, strings.TrimSpace(decisionID), snap)
}

// AttachConfluenceDoc fetches a read-only Confluence runbook/ADR snapshot and records its pinned integer version
// (`reviewed_version`) and content SHA-256 on `caseID` / unresolved `decisionID` as `reference_only` evidence.
func (s *Service) AttachConfluenceDoc(ctx context.Context, caseID, decisionID, connectorName, pageRef string) (delivery.DocReference, error) {
	c, err := s.LoadCase(ctx, strings.TrimSpace(caseID))
	if err != nil {
		return delivery.DocReference{}, err
	}
	conn, err := s.resolveConnector(connectorName)
	if err != nil {
		return delivery.DocReference{}, err
	}
	kp, ok := conn.(port.KnowledgeDocProvider)
	if !ok {
		return delivery.DocReference{}, fmt.Errorf("connector %q (%s) does not support knowledge document snapshots", conn.Name(), conn.Provider())
	}
	if !zone.CanFlowDirect(kp.Zone(), c.Zone) {
		return delivery.DocReference{}, fmt.Errorf("%w: cannot attach %s confluence page to %s case %s",
			zone.ErrZoneWriteDownDenied, kp.Zone(), c.Zone, c.ID)
	}
	if err := s.enforceConnectorOutboundReadPolicy(conn, c.Zone); err != nil {
		return delivery.DocReference{}, err
	}
	snap, err := kp.FetchDocSnapshot(ctx, pageRef)
	if err != nil {
		return delivery.DocReference{}, err
	}
	return s.recordDocReference(ctx, c, strings.TrimSpace(decisionID), snap)
}

func (s *Service) recordDocReference(ctx context.Context, c *caseflow.Case, decisionID string, snap delivery.DocSnapshot) (delivery.DocReference, error) {
	var targetDec caseflow.DecisionItem
	if decisionID != "" {
		dec, exists := c.Decisions[decisionID]
		if !exists {
			if globalDecs, gErr := s.GlobalDecisions(ctx); gErr == nil {
				dec, exists = globalDecs[decisionID]
			}
		}
		if !exists {
			return delivery.DocReference{}, fmt.Errorf("decision %q not found on case %q", decisionID, c.ID)
		}
		if dec.Resolved {
			return delivery.DocReference{}, fmt.Errorf("%w: %s on case %s", ErrDecisionAlreadyResolved, decisionID, c.ID)
		}
		targetDec = dec
	}

	// Determine whether this document attachment occurs AFTER a decision on `c` has already been resolved
	// (or after an earlier version of the same document was pinned onto a resolved decision) so approval-time
	// evidence is preserved intact and later attachments are marked `PostDecision: true`.
	postDecision := false
	if decisionID == "" {
		for _, d := range c.Decisions {
			if d.Resolved {
				postDecision = true
				break
			}
		}
		if !postDecision {
			if globalDecs, gErr := s.GlobalDecisions(ctx); gErr == nil && len(globalDecs) > 0 {
				if priorRefs, rErr := s.ListCaseDocReferences(ctx, c.ID, zone.Secure, false); rErr == nil {
					for _, pr := range priorRefs {
						if pr.DecisionID != "" {
							if gd, ok := globalDecs[pr.DecisionID]; ok && gd.Resolved {
								postDecision = true
								break
							}
						}
					}
				}
			}
		}
		if c.State == caseflow.Closed || c.State == caseflow.Verified {
			postDecision = true
		}
	}

	// Include version & content digest in RefID so attaching v13 NEVER overwrites an earlier v12 record!
	ref := delivery.DocReference{
		RefID:           "docref_" + shortRefDigest(fmt.Sprintf("%s|%s|%s|%s|%s|%s|%s|%v", c.ID, decisionID, snap.Provider, snap.SourceName, snap.DocID, snap.Version, shortHex(snap.SHA256), postDecision)),
		CaseID:          c.ID,
		DecisionID:      decisionID,
		PostDecision:    postDecision,
		Provider:        snap.Provider,
		SourceName:      snap.SourceName,
		DocID:           snap.DocID,
		Title:           snap.Title,
		OriginZone:      snap.OriginZone,
		Authority:       delivery.DocAuthorityReferenceOnly,
		ExternalSourced: true,
		ReviewedVersion: snap.Version,
		ReviewedSHA256:  snap.SHA256,
		URL:             snap.URL,
		SnapshotExcerpt: snap.SnapshotExcerpt,
		AttachedAt:      time.Now().UTC().Format(time.RFC3339),
	}
	b, err := json.Marshal(ref)
	if err != nil {
		return delivery.DocReference{}, err
	}
	evZone := c.Zone
	if decisionID != "" {
		decZone := targetDec.Zone
		if decZone == "" {
			decZone = zone.Secure
		}
		evZone = decZone
	}
	if _, err := s.store.AppendCase(ctx, c.ID, ledger.Event{
		Type:   ledger.DocReferenced,
		CaseID: c.ID,
		Zone:   evZone,
		Actor:  ledger.Actor{Kind: "manager", ID: "local"},
		Data:   b,
	}); err != nil {
		return delivery.DocReference{}, err
	}
	return ref, nil
}

// ListCaseDocReferences reconstructs pinned DocReferences for `caseID` visible to `readerZone` and checks
// live version/hash drift (`검토한 버전 12 / 현재 버전 13`) for unresolved decisions or active cases
// WITHOUT mutating the originally recorded `ReviewedVersion`, `ReviewedSHA256`, or `SnapshotExcerpt`.
func (s *Service) ListCaseDocReferences(ctx context.Context, caseID string, readerZone zone.Zone, checkLiveDrift bool) ([]delivery.DocReference, error) {
	if !readerZone.Valid() {
		return nil, zone.ErrInvalidZone
	}
	c, evs, err := s.LoadCaseWithEvents(ctx, strings.TrimSpace(caseID))
	if err != nil {
		return nil, err
	}
	return s.CaseDocReferencesFromLoaded(ctx, c, evs, readerZone, checkLiveDrift)
}

// CaseDocReferencesFromLoaded reconstructs pinned DocReferences from an already-loaded Case and event slice
// without re-reading the case ledger.
func (s *Service) CaseDocReferencesFromLoaded(ctx context.Context, c *caseflow.Case, evs []ledger.Event, readerZone zone.Zone, checkLiveDrift bool) ([]delivery.DocReference, error) {
	if !readerZone.Valid() {
		return nil, zone.ErrInvalidZone
	}
	if c == nil {
		return nil, errors.New("case is required")
	}
	if readerZone == zone.Open && c.Zone != zone.Open {
		return nil, zone.ErrZoneReadDenied
	}
	var order []string
	byRef := make(map[string]delivery.DocReference)
	// For an unresolved decision (or active case before approval), if the manager re-attaches a newer version
	// BEFORE resolving that decision, supersede the older unresolved attachment for the same `(DecisionID, Provider, SourceName, DocID)`
	// while NEVER overwriting any attachment belonging to an already-resolved decision!
	unresolvedLatestKey := make(map[string]string)

	var globalDecs map[string]caseflow.DecisionItem
	globalLoaded := false
	lookupDec := func(decID string) (caseflow.DecisionItem, bool) {
		if dec, ok := c.Decisions[decID]; ok {
			return dec, true
		}
		if !globalLoaded {
			globalLoaded = true
			if gd, gErr := s.GlobalDecisions(ctx); gErr == nil {
				globalDecs = gd
			}
		}
		dec, ok := globalDecs[decID]
		return dec, ok
	}

	for _, ev := range evs {
		if ev.Type != ledger.DocReferenced {
			continue
		}
		var ref delivery.DocReference
		if json.Unmarshal(ev.Data, &ref) != nil || ref.RefID == "" {
			continue
		}
		if readerZone == zone.Open && (ref.OriginZone != zone.Open || ev.Zone == zone.Secure) {
			continue
		}
		if readerZone == zone.Open && ref.DecisionID != "" {
			if dec, ok := lookupDec(ref.DecisionID); !ok || dec.Zone != zone.Open {
				continue
			}
		}
		ref.Authority = delivery.DocAuthorityReferenceOnly
		ref.ExternalSourced = true

		// If bound to a decision that is STILL unresolved, supersede earlier pre-approval draft attachments of the same doc on that unresolved decision.
		docKey := fmt.Sprintf("%s|%s|%s|%s|%v", ref.DecisionID, ref.Provider, ref.SourceName, ref.DocID, ref.PostDecision)
		canSupersede := false
		if ref.DecisionID != "" {
			if dec, ok := lookupDec(ref.DecisionID); ok && !dec.Resolved {
				canSupersede = true
			}
		} else if !ref.PostDecision && c.State != caseflow.Closed && c.State != caseflow.Verified {
			hasResolvedDec := false
			for _, d := range c.Decisions {
				if d.Resolved {
					hasResolvedDec = true
					break
				}
			}
			if !hasResolvedDec {
				canSupersede = true
			}
		}
		if canSupersede {
			if prevID, had := unresolvedLatestKey[docKey]; had && prevID != ref.RefID {
				delete(byRef, prevID)
				order = slices.DeleteFunc(order, func(x string) bool { return x == prevID })
			}
			unresolvedLatestKey[docKey] = ref.RefID
		}

		if _, seen := byRef[ref.RefID]; !seen {
			order = append(order, ref.RefID)
		}
		byRef[ref.RefID] = ref
	}
	out := make([]delivery.DocReference, 0, len(order))
	for _, id := range order {
		ref := byRef[id]
		if checkLiveDrift && s.shouldCheckDocDriftWithLookup(c, ref, lookupDec) {
			s.populateLiveDocDrift(ctx, &ref, c.Zone, readerZone)
		}
		out = append(out, ref)
	}
	return out, nil
}

func (s *Service) shouldCheckDocDrift(c *caseflow.Case, ref delivery.DocReference) bool {
	return s.shouldCheckDocDriftWithLookup(c, ref, func(decID string) (caseflow.DecisionItem, bool) {
		dec, ok := c.Decisions[decID]
		return dec, ok
	})
}

func (s *Service) shouldCheckDocDriftWithLookup(c *caseflow.Case, ref delivery.DocReference, lookupDec func(string) (caseflow.DecisionItem, bool)) bool {
	if ref.PostDecision {
		return false
	}
	if ref.DecisionID != "" {
		dec, exists := lookupDec(ref.DecisionID)
		return exists && !dec.Resolved
	}
	return c.State != caseflow.Closed && c.State != caseflow.Verified
}

func (s *Service) populateLiveDocDrift(ctx context.Context, ref *delivery.DocReference, caseZone, readerZone zone.Zone) {
	switch ref.Provider {
	case "obsidian":
		vc, ok, _ := s.vaultByName(ref.SourceName)
		if !ok || (readerZone == zone.Open && vc.Zone != zone.Open) {
			return
		}
		cur, err := readVaultMarkdownSnapshot(vc, ref.DocID)
		if err != nil {
			return
		}
		ref.CurrentVersion = cur.Version
		ref.CurrentSHA256 = cur.SHA256
		if cur.SHA256 != ref.ReviewedSHA256 || cur.Version != ref.ReviewedVersion {
			ref.Drifted = true
			if cur.Version != ref.ReviewedVersion {
				ref.DriftNotice = fmt.Sprintf("검토한 버전 %s / 현재 버전 %s", ref.ReviewedVersion, cur.Version)
			} else {
				ref.DriftNotice = fmt.Sprintf("검토 해시 %s / 현재 해시 %s (문서 편집됨)", shortHex(ref.ReviewedSHA256), shortHex(cur.SHA256))
			}
		}
	case "confluence":
		if s.DeploymentTier() == "airgapped" {
			return
		}
		conn, ok := s.connectorByName(ref.SourceName)
		if !ok || (readerZone == zone.Open && conn.Zone() != zone.Open) {
			return
		}
		if err := s.enforceConnectorOutboundReadPolicy(conn, caseZone); err != nil {
			return
		}
		kp, isKP := conn.(port.KnowledgeDocProvider)
		if !isKP {
			return
		}
		cur, err := kp.FetchDocSnapshot(ctx, ref.DocID)
		if err != nil {
			return
		}
		ref.CurrentVersion = cur.Version
		ref.CurrentSHA256 = cur.SHA256
		if cur.Version != ref.ReviewedVersion || cur.SHA256 != ref.ReviewedSHA256 {
			ref.Drifted = true
			ref.DriftNotice = fmt.Sprintf("검토한 버전 %s / 현재 버전 %s", ref.ReviewedVersion, cur.Version)
		}
	}
}

// ExportCaseRetrospective exports a verified or closed Case as an Obsidian-compatible Markdown note
// strictly into an operator-registered Vault (`[vaults.<name>]`), preserving any human edits to an existing note.
func (s *Service) ExportCaseRetrospective(ctx context.Context, caseID, vaultName string) (delivery.RetroExportReceipt, error) {
	return s.exportCaseRetrospectiveInternal(ctx, caseID, vaultName, false)
}

// ExportCaseRetrospectiveCLI supports local CLI usage (`nerv doc export-retro`), allowing an explicit directory path
// ONLY when zero `[vaults.*]` entries are configured (bound strictly to `zone.Secure`).
func (s *Service) ExportCaseRetrospectiveCLI(ctx context.Context, caseID, vaultNameOrDir string) (delivery.RetroExportReceipt, error) {
	return s.exportCaseRetrospectiveInternal(ctx, caseID, vaultNameOrDir, true)
}

func (s *Service) exportCaseRetrospectiveInternal(ctx context.Context, caseID, vaultNameOrDir string, allowCLIDirectPath bool) (delivery.RetroExportReceipt, error) {
	c, err := s.LoadCase(ctx, strings.TrimSpace(caseID))
	if err != nil {
		return delivery.RetroExportReceipt{}, err
	}
	if err := s.checkZoneAllowedByTier(c.Zone); err != nil {
		return delivery.RetroExportReceipt{}, err
	}
	if c.State != caseflow.Closed && c.State != caseflow.Verified {
		return delivery.RetroExportReceipt{}, fmt.Errorf("%w: case %s is in state %s", ErrCaseNotClosedForRetro, c.ID, c.State)
	}
	vc, err := s.resolveVault(vaultNameOrDir, c.Zone, allowCLIDirectPath)
	if err != nil {
		return delivery.RetroExportReceipt{}, err
	}
	if !zone.CanFlowDirect(c.Zone, vc.Zone) {
		return delivery.RetroExportReceipt{}, fmt.Errorf("%w: %s case %s cannot export retrospective to %s vault %q",
			zone.ErrZoneWriteDownDenied, c.Zone, c.ID, vc.Zone, vc.Name)
	}
	vaultRoot, err := evalExistingVaultDir(vc.Path)
	if err != nil {
		return delivery.RetroExportReceipt{}, err
	}

	// Filter references and decisions strictly by the TARGET vault's security zone (`vc.Zone`)!
	refs, _ := s.ListCaseDocReferences(ctx, c.ID, vc.Zone, false)
	nowStr := time.Now().UTC().Format(time.RFC3339)
	md := renderObsidianRetrospectiveMarkdown(c, refs, nowStr, vc.Zone)
	if vc.Zone == zone.Open && s.declass != nil {
		if scan := s.declass.Scan(md); !scan.Passed {
			return delivery.RetroExportReceipt{}, fmt.Errorf("outbound scanner blocked open-vault retrospective: %s", strings.Join(scan.Findings, "; "))
		}
	}

	prevSHA := s.lastCaseVaultRetroSHA(ctx, c.ID, vc.Name)
	relPath, outPath, digest, preserved, err := writeVaultMarkdownPreservingEdits(vaultRoot, "retrospectives", sanitizeVaultFilename(c.ID), md, prevSHA)
	if err != nil {
		return delivery.RetroExportReceipt{}, err
	}

	receipt := delivery.RetroExportReceipt{
		CaseID:            c.ID,
		Provider:          "obsidian",
		Vault:             vc.Name,
		DocID:             relPath,
		Title:             fmt.Sprintf("%s 회고 보고서 - %s", c.ID, c.Goal),
		RelPath:           relPath,
		AbsPath:           outPath,
		SHA256:            digest,
		Zone:              vc.Zone,
		Authority:         delivery.DocAuthorityRetrospectiveDraft,
		PreservedExisting: preserved,
		ExportedAt:        nowStr,
	}
	evData := receipt
	evData.AbsPath = ""
	b, _ := json.Marshal(evData)
	if _, err := s.store.AppendCase(ctx, c.ID, ledger.Event{
		Type:   ledger.RetroExported,
		CaseID: c.ID,
		Zone:   vc.Zone,
		Actor:  ledger.Actor{Kind: "manager", ID: "local"},
		Data:   b,
	}); err != nil {
		return delivery.RetroExportReceipt{}, err
	}
	return receipt, nil
}

// PublishCaseReportToConfluence publishes a closed/verified Case report as a Confluence wiki page,
// enforcing zone write-down rules, outbound public push policy, scanner checks, and human-edit preservation.
func (s *Service) PublishCaseReportToConfluence(ctx context.Context, caseID, connectorName string) (delivery.RetroExportReceipt, error) {
	if s.DeploymentTier() == "airgapped" {
		return delivery.RetroExportReceipt{}, fmt.Errorf("%w: confluence publishing is forbidden under airgapped deployment_tier", ErrTierForbidsExternalConnect)
	}
	c, err := s.LoadCase(ctx, strings.TrimSpace(caseID))
	if err != nil {
		return delivery.RetroExportReceipt{}, err
	}
	if err := s.checkZoneAllowedByTier(c.Zone); err != nil {
		return delivery.RetroExportReceipt{}, err
	}
	if c.State != caseflow.Closed && c.State != caseflow.Verified {
		return delivery.RetroExportReceipt{}, fmt.Errorf("%w: case %s is in state %s", ErrCaseNotClosedForRetro, c.ID, c.State)
	}
	pub, err := s.resolveDocPublisher(connectorName, c.Zone)
	if err != nil {
		return delivery.RetroExportReceipt{}, err
	}
	if !zone.CanFlowDirect(c.Zone, pub.Zone()) {
		return delivery.RetroExportReceipt{}, fmt.Errorf("%w: %s case %s cannot publish report to %s confluence connector %q",
			zone.ErrZoneWriteDownDenied, c.Zone, c.ID, pub.Zone(), pub.Name())
	}
	if err := s.enforcePublisherOutboundPolicy(pub, c.Zone); err != nil {
		return delivery.RetroExportReceipt{}, err
	}

	refs, _ := s.ListCaseDocReferences(ctx, c.ID, pub.Zone(), false)
	nowStr := time.Now().UTC().Format(time.RFC3339)
	md := renderObsidianRetrospectiveMarkdown(c, refs, nowStr, pub.Zone())
	if pub.Zone() == zone.Open && s.declass != nil {
		if scan := s.declass.Scan(md); !scan.Passed {
			return delivery.RetroExportReceipt{}, fmt.Errorf("outbound scanner blocked open confluence report: %s", strings.Join(scan.Findings, "; "))
		}
	}

	prevDocID, prevVer := s.lastCaseConfluenceReport(ctx, c.ID, pub.Name())
	title := fmt.Sprintf("[%s] 케이스 결과 및 회고 보고서 - %s", c.ID, c.Goal)
	pubRec, err := pub.PublishDocPage(ctx, port.DocPublishRequest{
		EntityKind:      "case",
		EntityID:        c.ID,
		Title:           title,
		MarkdownBody:    md,
		Authority:       delivery.DocAuthorityRetrospectiveDraft,
		SourceZone:      c.Zone,
		PreviousDocID:   prevDocID,
		PreviousVersion: prevVer,
	})
	if err != nil {
		return delivery.RetroExportReceipt{}, err
	}
	receipt := delivery.RetroExportReceipt{
		CaseID:            c.ID,
		Provider:          "confluence",
		Connector:         pub.Name(),
		DocID:             pubRec.DocID,
		Title:             pubRec.Title,
		Version:           pubRec.Version,
		URL:               pubRec.URL,
		SHA256:            pubRec.SHA256,
		Zone:              pub.Zone(),
		Authority:         delivery.DocAuthorityRetrospectiveDraft,
		PreservedExisting: pubRec.PreservedExisting,
		ExportedAt:        pubRec.PublishedAt,
	}
	b, _ := json.Marshal(receipt)
	if _, err := s.store.AppendCase(ctx, c.ID, ledger.Event{
		Type:   ledger.RetroExported,
		CaseID: c.ID,
		Zone:   pub.Zone(),
		Actor:  ledger.Actor{Kind: "manager", ID: "local"},
		Data:   b,
	}); err != nil {
		return delivery.RetroExportReceipt{}, err
	}
	return receipt, nil
}

// ListCasePublishedDocs returns all Obsidian Vault and Confluence report publications recorded on `caseID` visible to `readerZone`.
func (s *Service) ListCasePublishedDocs(ctx context.Context, caseID string, readerZone zone.Zone) ([]delivery.PublishedDocReceipt, error) {
	if !readerZone.Valid() {
		return nil, zone.ErrInvalidZone
	}
	c, evs, err := s.LoadCaseWithEvents(ctx, strings.TrimSpace(caseID))
	if err != nil {
		return nil, err
	}
	return s.CasePublishedDocsFromLoaded(c, evs, readerZone)
}

// CasePublishedDocsFromLoaded extracts published report receipts from an already-loaded Case and event slice
// without re-reading the case ledger.
func (s *Service) CasePublishedDocsFromLoaded(c *caseflow.Case, evs []ledger.Event, readerZone zone.Zone) ([]delivery.PublishedDocReceipt, error) {
	if !readerZone.Valid() {
		return nil, zone.ErrInvalidZone
	}
	if c == nil {
		return nil, errors.New("case is required")
	}
	if readerZone == zone.Open && c.Zone != zone.Open {
		return nil, zone.ErrZoneReadDenied
	}
	var out []delivery.PublishedDocReceipt
	for _, ev := range evs {
		if ev.Type != ledger.RetroExported {
			continue
		}
		var rec delivery.RetroExportReceipt
		if json.Unmarshal(ev.Data, &rec) != nil {
			continue
		}
		rZone := rec.Zone
		if rZone == "" {
			rZone = ev.Zone
		}
		if readerZone == zone.Open && (rZone != zone.Open || ev.Zone == zone.Secure) {
			continue
		}
		prov := rec.Provider
		if prov == "" {
			prov = "obsidian"
		}
		src := rec.Vault
		if prov == "confluence" {
			src = rec.Connector
		}
		out = append(out, delivery.PublishedDocReceipt{
			EntityKind:        "case",
			EntityID:          c.ID,
			Provider:          prov,
			SourceName:        src,
			DocID:             firstNonEmptyStr(rec.DocID, rec.RelPath),
			Title:             firstNonEmptyStr(rec.Title, c.ID+" 회고 노트"),
			Version:           rec.Version,
			URL:               rec.URL,
			RelPath:           rec.RelPath,
			SHA256:            rec.SHA256,
			Zone:              rZone,
			Authority:         delivery.DocAuthorityRetrospectiveDraft,
			PreservedExisting: rec.PreservedExisting,
			PublishedAt:       rec.ExportedAt,
		})
	}
	return out, nil
}

// PublishReleaseNotes publishes human-readable Release Notes (`<vault>/releases/<REL-ID>.md` in Obsidian Vault
// or a Confluence page) for `releaseID`, recording `release.doc_published` in the Global ledger.
func (s *Service) PublishReleaseNotes(ctx context.Context, releaseID, provider, targetName string, allowCLIDirectPath bool) (delivery.PublishedDocReceipt, error) {
	rels, err := s.ListReleases(ctx, zone.Secure)
	if err != nil {
		return delivery.PublishedDocReceipt{}, err
	}
	rel, ok := rels[strings.TrimSpace(releaseID)]
	if !ok {
		return delivery.PublishedDocReceipt{}, fmt.Errorf("release %q not found", releaseID)
	}
	if err := s.checkZoneAllowedByTier(rel.Zone); err != nil {
		return delivery.PublishedDocReceipt{}, err
	}
	prov := strings.ToLower(strings.TrimSpace(provider))
	if prov == "" {
		prov = "obsidian"
	}

	switch prov {
	case "obsidian", "markdown":
		vc, err := s.resolveVault(targetName, rel.Zone, allowCLIDirectPath)
		if err != nil {
			return delivery.PublishedDocReceipt{}, err
		}
		if !zone.CanFlowDirect(rel.Zone, vc.Zone) {
			return delivery.PublishedDocReceipt{}, fmt.Errorf("%w: %s release %s cannot publish release notes to %s vault %q",
				zone.ErrZoneWriteDownDenied, rel.Zone, rel.ReleaseID, vc.Zone, vc.Name)
		}
		vaultRoot, err := evalExistingVaultDir(vc.Path)
		if err != nil {
			return delivery.PublishedDocReceipt{}, err
		}
		md, err := s.renderZoneSafeReleaseNotesMarkdown(ctx, rel, vc.Zone)
		if err != nil {
			return delivery.PublishedDocReceipt{}, err
		}
		if vc.Zone == zone.Open && s.declass != nil {
			if scan := s.declass.Scan(md); !scan.Passed {
				return delivery.PublishedDocReceipt{}, fmt.Errorf("outbound scanner blocked open-vault release notes: %s", strings.Join(scan.Findings, "; "))
			}
		}
		prevSHA := s.lastReleaseVaultDocSHA(ctx, rel.ReleaseID, vc.Name)
		relPath, _, digest, preserved, err := writeVaultMarkdownPreservingEdits(vaultRoot, "releases", sanitizeVaultFilename(rel.ReleaseID), md, prevSHA)
		if err != nil {
			return delivery.PublishedDocReceipt{}, err
		}
		rec := delivery.PublishedDocReceipt{
			EntityKind:        "release",
			EntityID:          rel.ReleaseID,
			Provider:          "obsidian",
			SourceName:        vc.Name,
			DocID:             relPath,
			Title:             fmt.Sprintf("%s (%s) 릴리즈 노트", rel.Version, rel.Title),
			RelPath:           relPath,
			SHA256:            digest,
			Zone:              vc.Zone,
			Authority:         delivery.DocAuthorityReleaseNotesDraft,
			PreservedExisting: preserved,
			PublishedAt:       time.Now().UTC().Format(time.RFC3339),
		}
		b, _ := json.Marshal(rec)
		if _, err := s.store.AppendGlobal(ctx, vc.Zone, ledger.Event{
			Type:  ledger.ReleaseDocPublished,
			Zone:  vc.Zone,
			Actor: ledger.Actor{Kind: "manager", ID: "local"},
			Data:  b,
		}); err != nil {
			return delivery.PublishedDocReceipt{}, err
		}
		return rec, nil

	case "confluence":
		if s.DeploymentTier() == "airgapped" {
			return delivery.PublishedDocReceipt{}, fmt.Errorf("%w: confluence publishing is forbidden under airgapped deployment_tier", ErrTierForbidsExternalConnect)
		}
		pub, err := s.resolveDocPublisher(targetName, rel.Zone)
		if err != nil {
			return delivery.PublishedDocReceipt{}, err
		}
		if !zone.CanFlowDirect(rel.Zone, pub.Zone()) {
			return delivery.PublishedDocReceipt{}, fmt.Errorf("%w: %s release %s cannot publish release notes to %s confluence connector %q",
				zone.ErrZoneWriteDownDenied, rel.Zone, rel.ReleaseID, pub.Zone(), pub.Name())
		}
		if err := s.enforcePublisherOutboundPolicy(pub, rel.Zone); err != nil {
			return delivery.PublishedDocReceipt{}, err
		}
		md, err := s.renderZoneSafeReleaseNotesMarkdown(ctx, rel, pub.Zone())
		if err != nil {
			return delivery.PublishedDocReceipt{}, err
		}
		if pub.Zone() == zone.Open && s.declass != nil {
			if scan := s.declass.Scan(md); !scan.Passed {
				return delivery.PublishedDocReceipt{}, fmt.Errorf("outbound scanner blocked open confluence release notes: %s", strings.Join(scan.Findings, "; "))
			}
		}
		prevID, prevVer := s.lastReleaseConfluenceDoc(ctx, rel.ReleaseID, pub.Name())
		title := fmt.Sprintf("[%s] %s 릴리즈 노트 - %s", rel.ReleaseID, rel.Version, rel.Title)
		rec, err := pub.PublishDocPage(ctx, port.DocPublishRequest{
			EntityKind:      "release",
			EntityID:        rel.ReleaseID,
			Title:           title,
			MarkdownBody:    md,
			Authority:       delivery.DocAuthorityReleaseNotesDraft,
			SourceZone:      rel.Zone,
			PreviousDocID:   prevID,
			PreviousVersion: prevVer,
		})
		if err != nil {
			return delivery.PublishedDocReceipt{}, err
		}
		b, _ := json.Marshal(rec)
		if _, err := s.store.AppendGlobal(ctx, pub.Zone(), ledger.Event{
			Type:  ledger.ReleaseDocPublished,
			Zone:  pub.Zone(),
			Actor: ledger.Actor{Kind: "manager", ID: "local"},
			Data:  b,
		}); err != nil {
			return delivery.PublishedDocReceipt{}, err
		}
		return rec, nil

	default:
		return delivery.PublishedDocReceipt{}, fmt.Errorf("unsupported document provider %q (want obsidian or confluence)", provider)
	}
}

// ListReleasePublishedDocs reconstructs all Obsidian/Confluence release-note publications visible to readerZone, keyed by release_id.
func (s *Service) ListReleasePublishedDocs(ctx context.Context, readerZone zone.Zone) (map[string][]delivery.PublishedDocReceipt, error) {
	if !readerZone.Valid() {
		return nil, zone.ErrInvalidZone
	}
	zones := []zone.Zone{zone.Open}
	if readerZone == zone.Secure {
		zones = []zone.Zone{zone.Open, zone.Secure}
	}
	out := make(map[string][]delivery.PublishedDocReceipt)
	for _, z := range zones {
		evs, err := s.store.ReadGlobal(ctx, readerZone, z, 0)
		if err != nil {
			return nil, err
		}
		for _, ev := range evs {
			if ev.Type != ledger.ReleaseDocPublished {
				continue
			}
			var rec delivery.PublishedDocReceipt
			if json.Unmarshal(ev.Data, &rec) != nil || strings.TrimSpace(rec.EntityID) == "" {
				continue
			}
			if readerZone == zone.Open && rec.Zone != zone.Open {
				continue
			}
			out[rec.EntityID] = append(out[rec.EntityID], rec)
		}
	}
	return out, nil
}

func (s *Service) renderZoneSafeReleaseNotesMarkdown(ctx context.Context, rel delivery.Release, targetZone zone.Zone) (string, error) {
	issues, err := s.ListIssues(ctx, targetZone)
	if err != nil {
		return "", err
	}
	var resolved map[string]delivery.VerifiedDecision
	if targetZone == zone.Secure {
		resolved, _ = s.AllResolvedDecisions(ctx)
	}
	var b strings.Builder
	b.WriteString("---\n")
	fmt.Fprintf(&b, "release_id: %q\n", rel.ReleaseID)
	fmt.Fprintf(&b, "version: %q\n", rel.Version)
	fmt.Fprintf(&b, "zone: %q\n", targetZone)
	fmt.Fprintf(&b, "authority: %q\n", delivery.DocAuthorityReleaseNotesDraft)
	b.WriteString("approved_knowledge: false\n")
	fmt.Fprintf(&b, "tags:\n  - nerv/release-notes\n  - zone/%s\n", targetZone)
	b.WriteString("---\n\n")
	b.WriteString(delivery.RenderReleaseMarkdown(rel, issues, resolved))
	if len(rel.IncludedCases) > 0 {
		var caseLinks []string
		for _, cid := range rel.IncludedCases {
			if c, cErr := s.LoadCase(ctx, cid); cErr == nil && (targetZone == zone.Secure || c.Zone == zone.Open) {
				caseLinks = append(caseLinks, fmt.Sprintf("- [[retrospectives/%s|%s]] - %s (`%s`)", sanitizeVaultFilename(c.ID), c.ID, c.Goal, c.State))
			}
		}
		if len(caseLinks) > 0 {
			b.WriteString("\n## 4. 해결 케이스 연결\n\n")
			b.WriteString(strings.Join(caseLinks, "\n") + "\n")
		}
	}
	return b.String(), nil
}

func (s *Service) resolveDocPublisher(connectorName string, defaultZone zone.Zone) (port.KnowledgeDocPublisher, error) {
	clean := strings.TrimSpace(connectorName)
	if clean != "" {
		conn, err := s.resolveConnector(clean)
		if err != nil {
			return nil, err
		}
		pub, ok := conn.(port.KnowledgeDocPublisher)
		if !ok {
			return nil, fmt.Errorf("connector %q (%s) does not support outbound document publishing", conn.Name(), conn.Provider())
		}
		return pub, nil
	}
	snap := s.connectorsSnapshot()
	names := make([]string, 0, len(snap))
	for k := range snap {
		names = append(names, k)
	}
	slices.Sort(names)
	for _, exactZone := range []bool{true, false} {
		for _, n := range names {
			c := snap[n]
			if exactZone && c.Zone() != defaultZone {
				continue
			}
			if !zone.CanFlowDirect(defaultZone, c.Zone()) {
				continue
			}
			if pub, ok := c.(port.KnowledgeDocPublisher); ok {
				return pub, nil
			}
		}
	}
	return nil, fmt.Errorf("%w: no confluence document publisher configured", ErrConnectorNotConfigured)
}

func (s *Service) enforceConnectorOutboundReadPolicy(conn port.ExternalConnector, entityZone zone.Zone) error {
	if s.DeploymentTier() == "airgapped" {
		return ErrTierForbidsExternalConnect
	}
	if err := s.checkZoneAllowedByTier(conn.Zone()); err != nil {
		return err
	}
	if entityZone != zone.Secure && conn.Zone() != zone.Secure {
		return nil
	}
	return s.checkOutboundConnectorPolicy(conn)
}

func (s *Service) enforcePublisherOutboundPolicy(pub port.KnowledgeDocPublisher, sourceZone zone.Zone) error {
	if sourceZone != zone.Secure && pub.Zone() != zone.Secure {
		return nil
	}
	origin := pub.EndpointOrigin()
	if isPrivateOrInternalOrigin(origin) {
		return nil
	}
	tier := s.DeploymentTier()
	if tier == "vpc-private" || tier == "airgapped" {
		return fmt.Errorf("%w: %s deployment_tier forbids pushing secure documents to public host %s",
			ErrSecurePublicPushBlocked, tier, origin)
	}
	if !pub.AllowsPublicPush() {
		return fmt.Errorf("%w: set allow_outbound_push = true on [integrations.%s] to publish secure documents to %s",
			ErrSecurePublicPushBlocked, pub.Name(), origin)
	}
	return nil
}

func (s *Service) resolveVault(nameOrDir string, defaultZone zone.Zone, allowCLIDirectPath bool) (VaultConfig, error) {
	clean := strings.TrimSpace(nameOrDir)
	if clean == "" {
		for _, v := range s.ListVaults(zone.Secure) {
			if v.Zone == defaultZone {
				if err := s.checkZoneAllowedByTier(v.Zone); err != nil {
					return VaultConfig{}, err
				}
				return v, nil
			}
		}
		// If defaultZone is secure and an open vault is unavailable, only match compatible flow:
		for _, v := range s.ListVaults(zone.Secure) {
			if zone.CanFlowDirect(defaultZone, v.Zone) && zone.CanFlowDirect(v.Zone, defaultZone) {
				if err := s.checkZoneAllowedByTier(v.Zone); err != nil {
					return VaultConfig{}, err
				}
				return v, nil
			}
		}
		return VaultConfig{}, ErrVaultNotConfigured
	}
	v, ok, totalVaults := s.vaultByName(clean)
	if ok {
		if err := s.checkZoneAllowedByTier(v.Zone); err != nil {
			return VaultConfig{}, err
		}
		return v, nil
	}
	// Web API (`allowCLIDirectPath == false`) NEVER accepts raw filesystem directories!
	// Even on local CLI (`allowCLIDirectPath == true`), raw directory paths are permitted ONLY when zero named vaults
	// are configured, and are ALWAYS treated as `zone.Secure` so an `open` Case can never read/expose arbitrary host files!
	if !allowCLIDirectPath || totalVaults > 0 {
		return VaultConfig{}, fmt.Errorf("%w: %q", ErrVaultNotConfigured, clean)
	}
	if err := s.checkZoneAllowedByTier(zone.Secure); err != nil {
		return VaultConfig{}, err
	}
	return VaultConfig{Name: "local", Path: clean, Zone: zone.Secure}, nil
}

func writeVaultMarkdownPreservingEdits(vaultRoot, subDir, baseName, md, prevExportedSHA string) (relPath, absPath, digest string, preserved bool, err error) {
	targetDir := filepath.Join(vaultRoot, subDir)
	if err := os.MkdirAll(targetDir, 0o700); err != nil {
		return "", "", "", false, err
	}
	realDir, err := filepath.EvalSymlinks(targetDir)
	if err != nil || !isPathWithinBase(vaultRoot, realDir) {
		return "", "", "", false, fmt.Errorf("%w: %s directory escapes vault root", ErrVaultPathEscape, subDir)
	}
	fileName := baseName + ".md"
	outPath := filepath.Join(realDir, fileName)

	sum := sha256.Sum256([]byte(md))
	digest = hex.EncodeToString(sum[:])

	if lstat, lErr := os.Lstat(outPath); lErr == nil {
		if lstat.Mode()&os.ModeSymlink != 0 || lstat.IsDir() {
			return "", "", "", false, fmt.Errorf("%w: refusing to overwrite symlink or directory %s", ErrVaultPathEscape, fileName)
		}
		if existingRaw, rErr := os.ReadFile(outPath); rErr == nil {
			exSum := sha256.Sum256(existingRaw)
			exHex := hex.EncodeToString(exSum[:])
			if exHex != digest && (prevExportedSHA == "" || exHex != prevExportedSHA) {
				// Human modified the file (or pre-existing file not written by NERV): preserve it untouched!
				preserved = true
				stamp := time.Now().UTC().Format("20060102-150405")
				for seq := 1; seq <= 99; seq++ {
					candName := fmt.Sprintf("%s.draft-%s.md", baseName, stamp)
					if seq > 1 {
						candName = fmt.Sprintf("%s.draft-%s-%d.md", baseName, stamp, seq)
					}
					candPath := filepath.Join(realDir, candName)
					if _, cErr := os.Lstat(candPath); os.IsNotExist(cErr) {
						fileName = candName
						outPath = candPath
						break
					}
				}
			}
		}
	}

	tmpPath := outPath + ".tmp"
	if err := os.WriteFile(tmpPath, []byte(md), 0o600); err != nil {
		return "", "", "", false, err
	}
	if err := os.Rename(tmpPath, outPath); err != nil {
		_ = os.Remove(tmpPath)
		return "", "", "", false, err
	}
	return filepath.ToSlash(filepath.Join(subDir, fileName)), outPath, digest, preserved, nil
}

func (s *Service) lastCaseVaultRetroSHA(ctx context.Context, caseID, vaultName string) string {
	evs, err := s.store.ReadCase(ctx, caseID, 0)
	if err != nil {
		return ""
	}
	lastSHA := ""
	baseRel := filepath.ToSlash(filepath.Join("retrospectives", sanitizeVaultFilename(caseID)+".md"))
	for _, ev := range evs {
		if ev.Type != ledger.RetroExported {
			continue
		}
		var rec delivery.RetroExportReceipt
		if json.Unmarshal(ev.Data, &rec) == nil && (rec.Provider == "" || rec.Provider == "obsidian") && rec.Vault == vaultName && rec.RelPath == baseRel {
			lastSHA = rec.SHA256
		}
	}
	return lastSHA
}

func (s *Service) lastCaseConfluenceReport(ctx context.Context, caseID, connName string) (docID, version string) {
	evs, err := s.store.ReadCase(ctx, caseID, 0)
	if err != nil {
		return "", ""
	}
	for _, ev := range evs {
		if ev.Type != ledger.RetroExported {
			continue
		}
		var rec delivery.RetroExportReceipt
		if json.Unmarshal(ev.Data, &rec) == nil && rec.Provider == "confluence" && rec.Connector == connName && rec.DocID != "" {
			docID = rec.DocID
			version = rec.Version
		}
	}
	return docID, version
}

func (s *Service) lastReleaseVaultDocSHA(ctx context.Context, releaseID, vaultName string) string {
	baseRel := filepath.ToSlash(filepath.Join("releases", sanitizeVaultFilename(releaseID)+".md"))
	lastSHA := ""
	for _, z := range []zone.Zone{zone.Open, zone.Secure} {
		evs, err := s.store.ReadGlobal(ctx, zone.Secure, z, 0)
		if err != nil {
			continue
		}
		for _, ev := range evs {
			if ev.Type != ledger.ReleaseDocPublished {
				continue
			}
			var rec delivery.PublishedDocReceipt
			if json.Unmarshal(ev.Data, &rec) == nil && rec.EntityID == releaseID && rec.Provider == "obsidian" && rec.SourceName == vaultName && rec.RelPath == baseRel {
				lastSHA = rec.SHA256
			}
		}
	}
	return lastSHA
}

func (s *Service) lastReleaseConfluenceDoc(ctx context.Context, releaseID, connName string) (docID, version string) {
	for _, z := range []zone.Zone{zone.Open, zone.Secure} {
		evs, err := s.store.ReadGlobal(ctx, zone.Secure, z, 0)
		if err != nil {
			continue
		}
		for _, ev := range evs {
			if ev.Type != ledger.ReleaseDocPublished {
				continue
			}
			var rec delivery.PublishedDocReceipt
			if json.Unmarshal(ev.Data, &rec) == nil && rec.EntityID == releaseID && rec.Provider == "confluence" && rec.SourceName == connName && rec.DocID != "" {
				docID = rec.DocID
				version = rec.Version
			}
		}
	}
	return docID, version
}

func evalExistingVaultDir(rawVaultPath string) (string, error) {
	absVault, err := filepath.Abs(strings.TrimSpace(rawVaultPath))
	if err != nil {
		return "", err
	}
	realVault, err := filepath.EvalSymlinks(absVault)
	if err != nil {
		return "", fmt.Errorf("vault root %q is not accessible: %w", rawVaultPath, err)
	}
	info, err := os.Stat(realVault)
	if err != nil || !info.IsDir() {
		return "", fmt.Errorf("vault root %q is not a directory", rawVaultPath)
	}
	return realVault, nil
}

func readVaultMarkdownSnapshot(vc VaultConfig, relFile string) (delivery.DocSnapshot, error) {
	vaultRoot, err := evalExistingVaultDir(vc.Path)
	if err != nil {
		return delivery.DocSnapshot{}, err
	}
	cleanRel := filepath.Clean(strings.TrimSpace(relFile))
	if cleanRel == "." || cleanRel == "" || filepath.IsAbs(cleanRel) || strings.HasPrefix(cleanRel, "..") {
		return delivery.DocSnapshot{}, fmt.Errorf("%w: %q", ErrVaultPathEscape, relFile)
	}
	if !strings.EqualFold(filepath.Ext(cleanRel), ".md") {
		return delivery.DocSnapshot{}, fmt.Errorf("%w: %q (only .md files allowed)", ErrVaultPathEscape, relFile)
	}
	candidate := filepath.Join(vaultRoot, cleanRel)
	realFile, err := filepath.EvalSymlinks(candidate)
	if err != nil {
		return delivery.DocSnapshot{}, fmt.Errorf("%w: %v", ErrVaultPathEscape, err)
	}
	if !isPathWithinBase(vaultRoot, realFile) {
		return delivery.DocSnapshot{}, fmt.Errorf("%w: %q resolves outside vault root", ErrVaultPathEscape, relFile)
	}
	st, err := os.Stat(realFile)
	if err != nil || !st.Mode().IsRegular() {
		return delivery.DocSnapshot{}, fmt.Errorf("%w: %q is not a regular file", ErrVaultPathEscape, relFile)
	}
	if st.Size() > maxVaultMarkdownBytes {
		return delivery.DocSnapshot{}, fmt.Errorf("vault markdown %q exceeds %d bytes limit", relFile, maxVaultMarkdownBytes)
	}
	raw, err := os.ReadFile(realFile)
	if err != nil {
		return delivery.DocSnapshot{}, err
	}
	sum := sha256.Sum256(raw)
	digest := hex.EncodeToString(sum[:])
	normRel := filepath.ToSlash(cleanRel)
	title, version, excerpt := parseObsidianMarkdownMeta(string(raw), strings.TrimSuffix(filepath.Base(normRel), filepath.Ext(normRel)), digest)
	return delivery.DocSnapshot{
		Provider:        "obsidian",
		SourceName:      vc.Name,
		DocID:           normRel,
		Title:           title,
		OriginZone:      vc.Zone,
		Version:         version,
		SHA256:          digest,
		SnapshotExcerpt: excerpt,
	}, nil
}

func isPathWithinBase(baseReal, targetReal string) bool {
	rel, err := filepath.Rel(baseReal, targetReal)
	if err != nil {
		return false
	}
	return rel != ".." && !strings.HasPrefix(rel, ".."+string(filepath.Separator))
}

func parseObsidianMarkdownMeta(content, fallbackTitle, shaHex string) (title, version, excerpt string) {
	title = fallbackTitle
	version = "sha:" + shortHex(shaHex)
	body := content
	trimmed := strings.TrimLeft(content, "\ufeff\r\n ")
	if strings.HasPrefix(trimmed, "---\n") || strings.HasPrefix(trimmed, "---\r\n") {
		lines := strings.Split(trimmed, "\n")
		endIdx := -1
		for i := 1; i < len(lines); i++ {
			if strings.TrimSpace(lines[i]) == "---" {
				endIdx = i
				break
			}
			k, v, ok := strings.Cut(lines[i], ":")
			if !ok {
				continue
			}
			key := strings.ToLower(strings.TrimSpace(k))
			val := strings.Trim(strings.TrimSpace(v), `"'`)
			if val == "" {
				continue
			}
			switch key {
			case "title":
				title = val
			case "version", "rev", "revision":
				version = val
			}
		}
		if endIdx > 0 && endIdx+1 < len(lines) {
			body = strings.Join(lines[endIdx+1:], "\n")
		}
	}
	var excerptLines []string
	for _, rawLine := range strings.Split(body, "\n") {
		ln := strings.TrimSpace(rawLine)
		if ln == "" {
			continue
		}
		if strings.HasPrefix(ln, "# ") && title == fallbackTitle {
			title = strings.TrimSpace(strings.TrimPrefix(ln, "# "))
			continue
		}
		excerptLines = append(excerptLines, ln)
	}
	collapsed := strings.Join(strings.Fields(strings.Join(excerptLines, " ")), " ")
	runes := []rune(collapsed)
	if len(runes) > 500 {
		excerpt = string(runes[:500]) + "…"
	} else {
		excerpt = collapsed
	}
	return title, version, excerpt
}

func renderObsidianRetrospectiveMarkdown(c *caseflow.Case, refs []delivery.DocReference, exportedAt string, targetZone zone.Zone) string {
	var b strings.Builder
	b.WriteString("---\n")
	fmt.Fprintf(&b, "case_id: %q\n", c.ID)
	fmt.Fprintf(&b, "zone: %q\n", targetZone)
	fmt.Fprintf(&b, "state: %q\n", c.State)
	fmt.Fprintf(&b, "authority: %q\n", delivery.DocAuthorityRetrospectiveDraft)
	b.WriteString("approved_knowledge: false\n")
	fmt.Fprintf(&b, "exported_at: %q\n", exportedAt)
	fmt.Fprintf(&b, "tags:\n  - nerv/retrospective\n  - zone/%s\n", targetZone)
	b.WriteString("---\n\n")

	fmt.Fprintf(&b, "# %s 회고 노트 - %s\n\n", c.ID, c.Goal)
	b.WriteString("> [!NOTE] 미승인 회고 초안 (`retrospective_draft`)\n")
	b.WriteString("> 이 문서는 NERV 종료 케이스에서 발행한 결과 및 회고 보고서입니다. 편집하더라도 이미 기록된 결정 원장이나 직무 보관함(`Role Dossier`)의 공식 지침으로 자동 반영되지 않습니다.\n\n")

	b.WriteString("## 1. 케이스 실행 요약\n\n")
	fmt.Fprintf(&b, "- **케이스 ID**: `%s` | **보안 구역**: `%s`\n", c.ID, c.Zone)
	fmt.Fprintf(&b, "- **최종 상태**: `%s` | **검증 관문**: `%d / %d`\n", c.State, c.GatesPassed, c.GatesTotal)
	fmt.Fprintf(&b, "- **소요 예산**: `%d / %d분`\n", c.Appetite.SpentMinutes, c.Appetite.MaxMinutes)
	if c.ExternalRef != "" {
		fmt.Fprintf(&b, "- **외부 티켓**: `%s`\n", c.ExternalRef)
	}
	b.WriteString("\n")

	var approvalRefs, postRefs []delivery.DocReference
	for _, r := range refs {
		if !zone.CanFlowDirect(r.OriginZone, targetZone) {
			continue
		}
		if r.DecisionID != "" {
			if dec, ok := c.Decisions[r.DecisionID]; ok {
				decZ := dec.Zone
				if decZ == "" {
					decZ = zone.Secure
				}
				if !zone.CanFlowDirect(decZ, targetZone) {
					continue
				}
			} else if targetZone == zone.Open {
				continue
			}
		}
		if r.PostDecision {
			postRefs = append(postRefs, r)
		} else {
			approvalRefs = append(approvalRefs, r)
		}
	}

	b.WriteString("## 2. 결정 당시 참조 문서 스냅샷 (버전 및 해시 고정)\n\n")
	if len(approvalRefs) == 0 {
		b.WriteString("- 첨부된 외부 런북 또는 마크다운 참조 문서가 없습니다.\n\n")
	} else {
		for _, r := range approvalRefs {
			b.WriteString(formatDocRefMarkdownLine(r) + "\n")
		}
		b.WriteString("\n")
	}
	if len(postRefs) > 0 {
		b.WriteString("### 2.1 승인 이후 후속 첨부 문서\n\n")
		for _, r := range postRefs {
			b.WriteString(formatDocRefMarkdownLine(r) + "\n")
		}
		b.WriteString("\n")
	}

	b.WriteString("## 3. 관리자 결정 기록\n\n")
	var visibleDecIDs []string
	for id, d := range c.Decisions {
		decZ := d.Zone
		if decZ == "" {
			decZ = zone.Secure
		}
		if !zone.CanFlowDirect(decZ, targetZone) {
			continue
		}
		visibleDecIDs = append(visibleDecIDs, id)
	}
	slices.Sort(visibleDecIDs)
	if len(visibleDecIDs) == 0 {
		b.WriteString("- 공개 범위에 해당하는 관리자 결정이 없습니다.\n\n")
	} else {
		for _, id := range visibleDecIDs {
			d := c.Decisions[id]
			choice := "미결"
			if d.Resolved {
				choice = d.SelectedOption
			}
			fmt.Fprintf(&b, "- `%s` (`%s`): %s -> **%s**\n", d.DecisionID, d.Kind, d.Headline, choice)
		}
		b.WriteString("\n")
	}

	b.WriteString("## 4. 회고 및 후속 연결 (사람 작성란)\n\n")
	b.WriteString("- **잘 작동한 검증 및 설계**: \n")
	b.WriteString("- **개선할 런북 및 지침 후보**: \n")
	b.WriteString("- **연결 노트**: \n")
	return b.String()
}

func formatDocRefMarkdownLine(r delivery.DocReference) string {
	wikiLink := fmt.Sprintf("[[%s|%s]]", strings.TrimSuffix(r.DocID, ".md"), r.Title)
	if r.Provider != "obsidian" {
		wikiLink = r.Title
		if r.URL != "" {
			wikiLink = fmt.Sprintf("[%s](%s)", r.Title, r.URL)
		}
	}
	decTag := "케이스 공통"
	if r.DecisionID != "" {
		decTag = "결정 `" + r.DecisionID + "`"
	} else if r.PostDecision {
		decTag = "승인 후 후속 기록"
	}
	return fmt.Sprintf("- %s (`%s:%s`, %s) - 고정 버전 `%s` | SHA-256 `%s`",
		wikiLink, r.Provider, r.DocID, decTag, r.ReviewedVersion, shortHex(r.ReviewedSHA256))
}

func sanitizeVaultFilename(raw string) string {
	var b strings.Builder
	for _, r := range strings.TrimSpace(raw) {
		if (r >= 'a' && r <= 'z') || (r >= 'A' && r <= 'Z') || (r >= '0' && r <= '9') || r == '-' || r == '_' || r == '.' {
			b.WriteRune(r)
		} else {
			b.WriteRune('_')
		}
	}
	res := strings.Trim(b.String(), ".")
	if res == "" {
		return "CASE"
	}
	return res
}

func shortHex(h string) string {
	s := strings.TrimSpace(h)
	if len(s) > 8 {
		return s[:8]
	}
	return s
}

func firstNonEmptyStr(vals ...string) string {
	for _, v := range vals {
		if strings.TrimSpace(v) != "" {
			return strings.TrimSpace(v)
		}
	}
	return ""
}
