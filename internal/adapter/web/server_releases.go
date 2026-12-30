package web

import (
	"errors"
	"fmt"
	"net/http"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/sayaya1090/nerv/internal/app"
	"github.com/sayaya1090/nerv/internal/core/delivery"
	"github.com/sayaya1090/nerv/internal/core/ledger"
	"github.com/sayaya1090/nerv/internal/core/zone"
)

func (s *Server) handleReleases(w http.ResponseWriter, r *http.Request) {
	z, ok := s.authorizeZoneParam(w, r)
	if !ok {
		return
	}
	s.serveScopedReleases(w, r, z, nil, nil)
}

type releaseSuggestion struct {
	ID      string `json:"next_release_id"`
	Version string `json:"next_version"`
}

func nextReleaseSuggestion(rels map[string]delivery.Release, base string) releaseSuggestion {
	id := base
	for seq := 2; rels[id].ReleaseID != ""; seq++ {
		id = fmt.Sprintf("%s-%d", base, seq)
	}
	return releaseSuggestion{ID: id, Version: suggestNextReleaseVersion(rels)}
}

// Group only releases visible to this request. Stage changes can reuse the
// response without fetching the full release list again.
func releaseSuggestions(visible map[string]delivery.Release, repo, base string) (releaseSuggestion, map[string]releaseSuggestion) {
	groups := make(map[string]map[string]delivery.Release)
	for id, rel := range visible {
		key := strings.TrimSpace(rel.TargetRepoID)
		if key == "" {
			continue
		}
		if groups[key] == nil {
			groups[key] = make(map[string]delivery.Release)
		}
		groups[key][id] = rel
	}
	byRepo := make(map[string]releaseSuggestion, len(groups))
	for key, group := range groups {
		byRepo[key] = nextReleaseSuggestion(group, base)
	}
	if repo == "" {
		return nextReleaseSuggestion(visible, base), byRepo
	}
	if next, ok := byRepo[repo]; ok {
		return next, byRepo
	}
	return nextReleaseSuggestion(nil, base), byRepo
}

func suggestNextReleaseVersion(rels map[string]delivery.Release) string {
	bestMaj, bestMin, bestPat := 0, 1, -1
	for _, rel := range rels {
		v := strings.TrimPrefix(strings.TrimSpace(rel.Version), "v")
		parts := strings.Split(v, ".")
		if len(parts) < 3 {
			continue
		}
		maj, e1 := strconv.Atoi(parts[0])
		min, e2 := strconv.Atoi(parts[1])
		patStr := strings.SplitN(parts[2], "-", 2)[0]
		pat, e3 := strconv.Atoi(patStr)
		if e1 != nil || e2 != nil || e3 != nil {
			continue
		}
		if bestPat < 0 || maj > bestMaj || (maj == bestMaj && min > bestMin) || (maj == bestMaj && min == bestMin && pat > bestPat) {
			bestMaj, bestMin, bestPat = maj, min, pat
		}
	}
	if bestPat < 0 {
		return "v0.1.0"
	}
	return fmt.Sprintf("v%d.%d.%d", bestMaj, bestMin, bestPat+1)
}

func (s *Server) handleReleasesCI(w http.ResponseWriter, r *http.Request) {
	z, ok := s.authorizeZoneParam(w, r)
	if !ok {
		return
	}
	writeNoStoreJSON(w, http.StatusOK, map[string]any{
		"zone":         z,
		"connector_ci": s.svc.ListConnectorCIReports(r.Context(), z),
	})
}

func (s *Server) handleDeployRelease(w http.ResponseWriter, r *http.Request) {
	releaseID := strings.TrimSpace(r.PathValue("releaseID"))
	if releaseID == "" {
		writeJSONError(w, http.StatusBadRequest, "missing releaseID")
		return
	}
	var req struct {
		CandidateSHA string `json:"candidate_sha,omitempty"`
		StageID      string `json:"stage_id,omitempty"`
	}
	if err := decodeOptionalJSONBody(w, r, &req); err != nil {
		writeJSONDecodeError(w, err)
		return
	}
	stageID := strings.TrimSpace(req.StageID)
	if stageID == "" {
		stageID = strings.TrimSpace(r.URL.Query().Get("stage"))
	}
	rel, err := s.svc.DeployReleaseStageByActor(r.Context(), releaseID, strings.TrimSpace(req.CandidateSHA), stageID, ledger.Actor{Kind: "manager", ID: s.webActorID(r)})
	if err != nil {
		status := http.StatusBadRequest
		switch {
		case errors.Is(err, app.ErrReleaseFinalized),
			errors.Is(err, app.ErrInvalidReleaseState),
			errors.Is(err, app.ErrPredecessorReleaseNotIncluded),
			errors.Is(err, delivery.ErrDeployDecisionReused),
			errors.Is(err, delivery.ErrStaleRollout),
			errors.Is(err, delivery.ErrPostDeployUnhealthy):
			status = http.StatusConflict
		case strings.Contains(err.Error(), "not found"):
			status = http.StatusNotFound
		}
		writeJSONError(w, status, err.Error())
		return
	}
	s.invalidateReleaseExternalCache(releaseID)
	if rel.State == delivery.ReleaseDeploying {
		s.NotifyZone(rel.Zone)
		writeNoStoreJSON(w, http.StatusAccepted, map[string]any{"released": false, "release": rel})
		return
	}
	if rel.State != delivery.ReleaseReleased {
		if rel.State.CanDeploy() {
			prevDecID := rel.Deployment.DeployDecisionID
			if promotedRel, promoted, pErr := s.svc.AutoPromoteNonProdStages(r.Context(), rel.ReleaseID, nil); pErr == nil && (len(promoted) > 0 || promotedRel.Deployment.DeployDecisionID != prevDecID) {
				rel = promotedRel
			}
		}
		if rel.State != delivery.ReleaseReleased {
			if rel.State == delivery.ReleaseReadyForDeploy || releaseHasActiveCITests(rel) {
				s.watchReleaseTests(rel.ReleaseID)
			}
			s.broadcastSSE(zone.Secure)
			if rel.Zone == zone.Open {
				s.broadcastSSE(zone.Open)
			}
			s.NotifyZone(rel.Zone)
			writeNoStoreJSON(w, http.StatusOK, map[string]any{"released": false, "release": rel})
			return
		}
	}
	s.broadcastSSE(zone.Secure)
	s.broadcastSSE(zone.Open)
	writeNoStoreJSON(w, http.StatusOK, map[string]any{"released": true, "release": rel})
}

func (s *Server) handleRollbackRelease(w http.ResponseWriter, r *http.Request) {
	releaseID := strings.TrimSpace(r.PathValue("releaseID"))
	if releaseID == "" {
		writeJSONError(w, http.StatusBadRequest, "missing releaseID")
		return
	}
	var req struct {
		Reason string `json:"reason,omitempty"`
	}
	if err := decodeOptionalJSONBody(w, r, &req); err != nil {
		writeJSONDecodeError(w, err)
		return
	}
	reason := strings.TrimSpace(req.Reason)
	if reason == "" {
		reason = "operator rollback via web console"
	}
	rel, err := s.svc.RollbackReleaseByActor(r.Context(), releaseID, reason, ledger.Actor{Kind: "manager", ID: s.webActorID(r)})
	if err != nil {
		status := http.StatusBadRequest
		switch {
		case errors.Is(err, app.ErrReleaseFinalized),
			errors.Is(err, app.ErrInvalidReleaseState),
			errors.Is(err, delivery.ErrPostDeployUnhealthy):
			status = http.StatusConflict
		case strings.Contains(err.Error(), "not found"):
			status = http.StatusNotFound
		}
		writeJSONError(w, status, err.Error())
		return
	}
	s.broadcastSSE(zone.Secure)
	s.broadcastSSE(zone.Open)
	if rel.State == delivery.ReleaseRollingBack {
		writeNoStoreJSON(w, http.StatusAccepted, map[string]any{"rolled_back": false, "release": rel})
		return
	}
	writeNoStoreJSON(w, http.StatusOK, map[string]any{"rolled_back": true, "release": rel})
}

func (s *Server) handlePublishReleaseDocs(w http.ResponseWriter, r *http.Request) {
	releaseID := strings.TrimSpace(r.PathValue("releaseID"))
	if releaseID == "" {
		writeJSONError(w, http.StatusBadRequest, "missing releaseID")
		return
	}
	var req struct {
		Provider  string `json:"provider,omitempty"` // "obsidian" | "confluence"
		Vault     string `json:"vault,omitempty"`
		Connector string `json:"connector,omitempty"`
	}
	if err := decodeOptionalJSONBody(w, r, &req); err != nil {
		writeJSONDecodeError(w, err)
		return
	}
	target := strings.TrimSpace(req.Vault)
	if strings.EqualFold(strings.TrimSpace(req.Provider), "confluence") {
		target = strings.TrimSpace(req.Connector)
	}
	rec, err := s.svc.PublishReleaseNotes(r.Context(), releaseID, req.Provider, target, false)
	if err != nil {
		writeJSONError(w, http.StatusBadRequest, err.Error())
		return
	}
	s.broadcastSSE(zone.Secure)
	s.broadcastSSE(zone.Open)
	writeNoStoreJSON(w, http.StatusOK, map[string]any{"published_doc": rec})
}

func (s *Server) handleArchiveRelease(w http.ResponseWriter, r *http.Request) {
	releaseID := strings.TrimSpace(r.PathValue("releaseID"))
	if releaseID == "" {
		writeJSONError(w, http.StatusBadRequest, "missing releaseID")
		return
	}
	var req struct {
		Archived *bool `json:"archived"`
	}
	if !decodeRequiredJSONBody(w, r, &req) {
		return
	}
	target := true
	if req.Archived != nil {
		target = *req.Archived
	}
	meta, err := s.svc.SetReleaseArchived(r.Context(), releaseID, target)
	if err != nil {
		status := http.StatusBadRequest
		if strings.Contains(err.Error(), "not found") {
			status = http.StatusNotFound
		}
		writeJSONError(w, status, err.Error())
		return
	}
	s.broadcastSSE(zone.Secure)
	s.broadcastSSE(zone.Open)
	writeNoStoreJSON(w, http.StatusOK, meta)
}

func writeReleaseIssueError(w http.ResponseWriter, err error) bool {
	var unlinked *app.UnlinkedReleaseIssues
	switch {
	case errors.As(err, &unlinked):
		writeNoStoreJSON(w, 400, map[string]any{"error": unlinked.Error(), "code": "release_issue_unlinked", "issue_ids": unlinked.IDs})
	case errors.Is(err, app.ErrReleaseIssueUnavailable):
		writeNoStoreJSON(w, 400, map[string]any{"error": app.ErrReleaseIssueUnavailable.Error(), "code": "release_issue_unavailable"})
	default:
		return false
	}
	return true
}

func (s *Server) handleValidateReleaseIssues(w http.ResponseWriter, r *http.Request) {
	var req struct {
		ProjectID string    `json:"project_id"`
		Zone      zone.Zone `json:"zone"`
		CSV       string    `json:"issues_csv"`
		IDs       []string  `json:"included_issues"`
	}
	if !decodeRequiredJSONBody(w, r, &req) {
		return
	}
	ws := r.Header.Get("X-Nerv-Workspace")
	if req.Zone == "" {
		req.Zone = zone.Secure
	}
	if !req.Zone.Valid() || ws != "" && req.Zone != zone.Secure {
		writeReleaseIssueError(w, app.ErrReleaseIssueUnavailable)
		return
	}
	if id := strings.TrimSpace(req.ProjectID); id != "" {
		project, ok := s.svc.GetProject(id, req.Zone)
		if !ok || project.Zone != req.Zone || ws != "" && project.WorkspaceID != ws {
			writeReleaseIssueError(w, app.ErrReleaseIssueUnavailable)
			return
		}
		ws = project.WorkspaceID
	}
	if len(req.IDs) == 0 {
		req.IDs = splitTrimCSV(req.CSV)
	}
	if err := s.svc.CheckReleaseIssues(r.Context(), ws, req.Zone, req.IDs); err != nil {
		if !writeReleaseIssueError(w, err) {
			writeJSONError(w, 500, "release issue validation failed")
		}
		return
	}
	writeNoStoreJSON(w, 200, map[string]bool{"valid": true})
}

func (s *Server) handlePlanRelease(w http.ResponseWriter, r *http.Request) {
	var req struct {
		StageKind            string                            `json:"stage_kind"`
		ProjectID            string                            `json:"project_id,omitempty"`
		TargetIDs            []string                          `json:"target_ids,omitempty"`
		StageStrategies      map[string]string                 `json:"stage_strategies,omitempty"`
		TargetRepoID         string                            `json:"target_repo_id,omitempty"`
		ReleaseBranch        string                            `json:"release_branch,omitempty"`
		BaseBranch           string                            `json:"base_branch,omitempty"`
		ReleaseID            string                            `json:"release_id"`
		Version              string                            `json:"version"`
		Title                string                            `json:"title"`
		Zone                 zone.Zone                         `json:"zone,omitempty"`
		FreezeDate           string                            `json:"freeze_date,omitempty"`
		ReleaseDate          string                            `json:"release_date,omitempty"`
		Environment          string                            `json:"environment,omitempty"`
		Strategy             string                            `json:"strategy,omitempty"`
		RollbackRef          string                            `json:"rollback_ref,omitempty"`
		CandidateSHA         string                            `json:"candidate_sha,omitempty"`
		Candidates           []delivery.ReleaseCandidateTarget `json:"candidates,omitempty"`
		Connector            string                            `json:"connector,omitempty"`
		RequiredWorkflows    []string                          `json:"required_workflows,omitempty"`
		WorkflowsCSV         string                            `json:"workflows_csv,omitempty"`
		GitOpsConnector      string                            `json:"gitops_connector,omitempty"`
		GitOpsApp            string                            `json:"gitops_app,omitempty"`
		CanaryConnector      string                            `json:"canary_connector,omitempty"`
		CanaryWindow         string                            `json:"canary_window,omitempty"`
		IncludedCases        []string                          `json:"included_cases,omitempty"`
		CasesCSV             string                            `json:"cases_csv,omitempty"`
		IncludedIssues       []string                          `json:"included_issues,omitempty"`
		IssuesCSV            string                            `json:"issues_csv,omitempty"`
		PinnedPRs            []delivery.PinnedReleasePR        `json:"pinned_prs,omitempty"`
		DeployCaseID         string                            `json:"deploy_case_id,omitempty"`
		DeployDecisionID     string                            `json:"deploy_decision_id,omitempty"`
		TestPlanReview       *delivery.TestPlanReview          `json:"test_plan_review,omitempty"`
		TestSchedule         []delivery.TestMilestone          `json:"test_schedule,omitempty"`
		AutoMergePRs         *bool                             `json:"auto_merge_prs,omitempty"`
		AutoResolveConflicts *bool                             `json:"auto_resolve_conflicts,omitempty"`
		MergeMethod          delivery.PRMergeMethod            `json:"merge_method,omitempty"`
	}
	if !decodeRequiredJSONBody(w, r, &req) {
		return
	}
	if req.StageKind != "" && req.StageKind != "software" {
		writeJSONError(w, 400, "software stage required")
		return
	}
	relID := strings.TrimSpace(req.ReleaseID)
	ver := strings.TrimSpace(req.Version)
	title := strings.TrimSpace(req.Title)
	if relID == "" || ver == "" || title == "" {
		writeJSONError(w, http.StatusBadRequest, "release_id, version, and title are required")
		return
	}
	relZone := req.Zone
	if relZone == "" {
		relZone = zone.Secure
	}
	targetRepo := strings.TrimSpace(req.TargetRepoID)
	if targetRepo != "" && !slices.Contains(s.svc.ConfiguredRepoIDs(relZone), targetRepo) {
		writeJSONError(w, http.StatusBadRequest, "unknown release target repository")
		return
	}
	relDate := strings.TrimSpace(req.ReleaseDate)
	if relDate == "" {
		relDate = time.Now().UTC().Add(48 * time.Hour).Format("2006-01-02")
	}
	freezeDate := strings.TrimSpace(req.FreezeDate)
	if freezeDate == "" {
		freezeDate = relDate
	}
	rollback := strings.TrimSpace(req.RollbackRef)
	if rollback == "" && strings.TrimSpace(req.ProjectID) == "" {
		rollback = "HEAD~1"
	}
	envName := delivery.DeployEnvironment(strings.TrimSpace(req.Environment))
	if envName == "" {
		envName = delivery.EnvProduction
	}
	strat := delivery.DeployStrategy(strings.TrimSpace(req.Strategy))
	if strat == "" && strings.TrimSpace(req.ProjectID) == "" {
		strat = delivery.StrategyRolling
	}
	wfs := slices.Clone(req.RequiredWorkflows)
	if len(wfs) == 0 && strings.TrimSpace(req.WorkflowsCSV) != "" {
		wfs = splitTrimCSV(req.WorkflowsCSV)
	}
	incCases := slices.Clone(req.IncludedCases)
	if len(incCases) == 0 && strings.TrimSpace(req.CasesCSV) != "" {
		incCases = splitTrimCSV(req.CasesCSV)
	}
	incIssues := slices.Clone(req.IncludedIssues)
	if len(incIssues) == 0 && strings.TrimSpace(req.IssuesCSV) != "" {
		incIssues = splitTrimCSV(req.IssuesCSV)
	}
	depCase := strings.TrimSpace(req.DeployCaseID)
	depDec := strings.TrimSpace(req.DeployDecisionID)
	if depCase != "" && depDec == "" {
		depDec = "dec_deploy_" + relID
	}
	schedule := req.TestSchedule
	for i := range schedule {
		if schedule[i].PlannedDate == "" {
			schedule[i].PlannedDate = relDate
		}
	}
	projID := strings.TrimSpace(req.ProjectID)
	var cleanTargets []string
	seenT := map[string]bool{}
	for _, t := range req.TargetIDs {
		t = strings.TrimSpace(t)
		if t != "" && !seenT[t] {
			seenT[t] = true
			cleanTargets = append(cleanTargets, t)
		}
	}
	if projID == "" && len(cleanTargets) > 0 {
		projID = cleanTargets[0]
	} else if projID != "" && !seenT[projID] {
		cleanTargets = append([]string{projID}, cleanTargets...)
	}
	var stageStrats map[string]delivery.DeployStrategy
	if len(req.StageStrategies) > 0 {
		stageStrats = make(map[string]delivery.DeployStrategy, len(req.StageStrategies))
		for k, v := range req.StageStrategies {
			k = strings.TrimSpace(k)
			v = strings.TrimSpace(v)
			if k != "" && v != "" {
				stageStrats[k] = delivery.DeployStrategy(v)
			}
		}
	}
	rel := delivery.Release{
		ReleaseID:       relID,
		ProjectID:       projID,
		TargetIDs:       cleanTargets,
		StageStrategies: stageStrats,
		TargetRepoID:    targetRepo,
		ReleaseBranch:   strings.TrimSpace(req.ReleaseBranch),
		BaseBranch:      strings.TrimSpace(req.BaseBranch),
		Version:         ver,
		Title:           title,
		Zone:            relZone,
		FreezeDate:      freezeDate,
		ReleaseDate:     relDate,
		IncludedCases:   incCases,
		IncludedIssue:   incIssues,
		PinnedPRs:       delivery.NormalizePinnedReleasePRs(req.PinnedPRs),
		TestSchedule:    schedule, TestPlanReview: req.TestPlanReview,
		Deployment: delivery.DeploymentPlan{
			Environment:       delivery.DeployEnvironment(strings.TrimSpace(req.Environment)),
			Strategy:          delivery.DeployStrategy(strings.TrimSpace(req.Strategy)),
			PlannedWindow:     relDate,
			CandidateSHA:      strings.TrimSpace(req.CandidateSHA),
			Candidates:        delivery.NormalizeReleaseCandidates(req.Candidates),
			Connector:         strings.TrimSpace(req.Connector),
			RequiredWorkflows: wfs,
			GitOpsConnector:   strings.TrimSpace(req.GitOpsConnector),
			GitOpsApp:         strings.TrimSpace(req.GitOpsApp),
			CanaryConnector:   strings.TrimSpace(req.CanaryConnector),
			CanaryWindow:      strings.TrimSpace(req.CanaryWindow),
			RollbackRef:       strings.TrimSpace(req.RollbackRef),
			DeployCaseID:      depCase,
			DeployDecisionID:  depDec,
		},
	}
	for i, m := range rel.TestSchedule {
		if m.Workflow != "" || m.Trigger != "" || m.VerifiedSHA != "" || m.WaiveDecisionID != "" || m.Status != "" && m.Status != delivery.MilestonePending {
			writeJSONError(w, 400, "new test steps must be pending; use verify_with for an automatic test")
			return
		}
		rel.TestSchedule[i].Status = delivery.MilestonePending
	}
	if id := r.Header.Get("X-Nerv-Workspace"); id != "" {
		p, ok := s.svc.GetProject(rel.ProjectID, zone.Secure)
		if !ok || p.WorkspaceID != id || p.Zone != zone.Secure || rel.Zone != zone.Secure {
			writeJSONError(w, 403, "release must reference a deployment target and cases in this workspace")
			return
		}
		rel.WorkspaceID = id
		rel.Deployment.Connector = p.CIConnector
		rel.Deployment.GitOpsConnector = p.GitOpsConnector
		rel.Deployment.GitOpsApp = p.GitOpsApp
		rel.Deployment.CanaryConnector = p.CanaryConnector
	}
	if rel.ProjectID != "" {
		if pErr := s.svc.ResolveReleaseDefaultsFromProject(r.Context(), rel.ProjectID, &rel, freezeDate, relDate); pErr != nil {
			writeJSONError(w, http.StatusBadRequest, pErr.Error())
			return
		}
	}
	if rel.Deployment.Environment == "" {
		rel.Deployment.Environment = envName
	}
	if rel.Deployment.Strategy == "" {
		rel.Deployment.Strategy = strat
	}
	if rel.Deployment.RollbackRef == "" {
		rel.Deployment.RollbackRef = rollback
	}
	rel.AutoMergePRs = req.AutoMergePRs == nil || *req.AutoMergePRs
	artURI, err := s.svc.PlanReleaseWithLinkedIssues(r.Context(), rel)
	if err != nil {
		if writeReleaseIssueError(w, err) {
			return
		}
		status := http.StatusBadRequest
		if errors.Is(err, app.ErrCrossZoneIDCollision) || errors.Is(err, app.ErrTierForbidsOpenZone) {
			status = http.StatusForbidden
		} else if errors.Is(err, app.ErrReleaseAlreadyExists) {
			status = http.StatusConflict
		}
		writeJSONError(w, status, err.Error())
		return
	}
	if plans, e := s.svc.ListReleases(r.Context(), rel.Zone); e == nil {
		if plan, ok := plans[rel.ReleaseID]; ok {
			rel = plan
		}
	}
	autoMergeEnabled := rel.AutoMergePRs && !rel.PRForbidden()
	var autoMergeRes *app.AutoMergeReleasePRsResult
	if autoMergeEnabled && len(rel.IncludedCases) > 0 {
		actorID := "operator"
		if sess := s.externalSession(r); sess != nil && strings.TrimSpace(sess.grant.Subject) != "" {
			actorID = strings.TrimSpace(sess.grant.Subject)
		}
		am := s.svc.AutoMergeReleasePRsWithOptions(r.Context(), rel.ReleaseID, req.MergeMethod, actorID, app.AutoMergeOptions{
			AutoResolveConflicts: req.AutoResolveConflicts,
			OnProgress:           s.makeReleaseProgressNotifier(),
			OnConflictResolve:    s.makeReleaseConflictResolver(req.MergeMethod, actorID),
		})
		if am.Attempted {
			autoMergeRes = &am
			if am.CandidateSHA != "" {
				rel.Deployment.CandidateSHA = am.CandidateSHA
			}
		}
	}
	s.broadcastSSE(zone.Secure)
	if relZone == zone.Open {
		s.broadcastSSE(zone.Open)
	}
	dispatchError := ""
	if rel.ProjectID != "" {
		if err := s.svc.StartReleaseTests(r.Context(), rel.ReleaseID, false); err != nil {
			dispatchError = err.Error()
		} else {
			s.watchReleaseTests(rel.ReleaseID)
		}
	}
	// Return the policy pinned by PlanRelease, not the caller's draft.
	if autoMergeRes != nil || rel.ProjectID != "" || len(rel.TargetIDs) > 0 {
		if rels, err := s.svc.ListReleases(r.Context(), rel.Zone); err == nil {
			if saved, found := rels[rel.ReleaseID]; found {
				rel = saved
			}
		}
	}
	resp := map[string]any{
		"test_dispatch_error": dispatchError,
		"planned":             true,
		"release":             rel,
		"artifact_uri":        artURI,
	}
	if autoMergeRes != nil {
		resp["auto_merge_result"] = autoMergeRes
	}
	if bmWarnings := s.planReleaseBackMergeWarnings(r.Context(), rel); len(bmWarnings) > 0 {
		resp["unmerged_backmerge_warnings"] = bmWarnings
		msgs := make([]string, 0, len(bmWarnings))
		for _, w := range bmWarnings {
			msgs = append(msgs, w.Message)
		}
		resp["warnings"] = msgs
	}
	writeNoStoreJSON(w, http.StatusCreated, resp)
}

func (s *Server) handleUpdateReleasePlan(w http.ResponseWriter, r *http.Request) {
	if r.Header.Get("X-Nerv-Workspace") == "" && s.authenticate(r) != privSecureManager {
		writeJSONError(w, http.StatusForbidden, "manager privilege required to update release plan")
		return
	}
	releaseID := strings.TrimSpace(r.PathValue("releaseID"))
	if releaseID == "" {
		writeJSONError(w, http.StatusBadRequest, "missing releaseID")
		return
	}
	var req struct {
		TestPlanReview    *delivery.TestPlanReview          `json:"test_plan_review,omitempty"`
		TestSchedule      []delivery.TestMilestone          `json:"test_schedule,omitempty"`
		Version           *string                           `json:"version,omitempty"`
		Title             *string                           `json:"title,omitempty"`
		ReleaseBranch     *string                           `json:"release_branch,omitempty"`
		BaseBranch        *string                           `json:"base_branch,omitempty"`
		FreezeDate        *string                           `json:"freeze_date,omitempty"`
		ReleaseDate       *string                           `json:"release_date,omitempty"`
		CandidateSHA      *string                           `json:"candidate_sha,omitempty"`
		Candidates        []delivery.ReleaseCandidateTarget `json:"candidates,omitempty"`
		RollbackRef       *string                           `json:"rollback_ref,omitempty"`
		Connector         *string                           `json:"connector,omitempty"`
		RequiredWorkflows []string                          `json:"required_workflows,omitempty"`
		WorkflowsCSV      *string                           `json:"workflows_csv,omitempty"`
		IncludedCases     []string                          `json:"included_cases,omitempty"`
		CasesCSV          *string                           `json:"cases_csv,omitempty"`
		IncludedIssues    []string                          `json:"included_issues,omitempty"`
		IssuesCSV         *string                           `json:"issues_csv,omitempty"`
		PinnedPRs         []delivery.PinnedReleasePR        `json:"pinned_prs,omitempty"`
		DeployCaseID      *string                           `json:"deploy_case_id,omitempty"`
		ResetFromStage    string                            `json:"reset_from_stage,omitempty"`
		ResetReason       string                            `json:"reset_reason,omitempty"`
	}
	if !decodeRequiredJSONBody(w, r, &req) {
		return
	}
	if r.Header.Get("X-Nerv-Workspace") != "" {
		req.Connector = nil // Workspace plans inherit the configured target connection.
	}
	patch := app.ReleasePlanPatch{RequireLinkedIssues: true, TestPlanReview: req.TestPlanReview, TestSchedule: req.TestSchedule,
		Version:        req.Version,
		Title:          req.Title,
		ReleaseBranch:  req.ReleaseBranch,
		BaseBranch:     req.BaseBranch,
		FreezeDate:     req.FreezeDate,
		ReleaseDate:    req.ReleaseDate,
		CandidateSHA:   req.CandidateSHA,
		RollbackRef:    req.RollbackRef,
		Connector:      req.Connector,
		DeployCaseID:   req.DeployCaseID,
		ResetFromStage: req.ResetFromStage,
		ResetReason:    req.ResetReason,
	}
	if req.Candidates != nil {
		patch.HasCandidates = true
		patch.Candidates = req.Candidates
	}
	if req.WorkflowsCSV != nil {
		patch.HasWorkflows = true
		patch.RequiredWorkflows = splitTrimCSV(*req.WorkflowsCSV)
	} else if req.RequiredWorkflows != nil {
		patch.HasWorkflows = true
		patch.RequiredWorkflows = req.RequiredWorkflows
	}
	if req.CasesCSV != nil {
		patch.HasCases = true
		patch.IncludedCases = splitTrimCSV(*req.CasesCSV)
	} else if req.IncludedCases != nil {
		patch.HasCases = true
		patch.IncludedCases = req.IncludedCases
	}
	if req.IssuesCSV != nil {
		patch.HasIssues = true
		patch.IncludedIssues = splitTrimCSV(*req.IssuesCSV)
	} else if req.IncludedIssues != nil {
		patch.HasIssues = true
		patch.IncludedIssues = req.IncludedIssues
	}
	if req.PinnedPRs != nil {
		patch.HasPinnedPRs = true
		patch.PinnedPRs = req.PinnedPRs
	}
	updated, err := s.svc.UpdateReleasePlan(r.Context(), releaseID, patch)
	if err != nil {
		if writeReleaseIssueError(w, err) {
			return
		}
		status := http.StatusBadRequest
		switch {
		case errors.Is(err, app.ErrReleaseFinalized):
			status = http.StatusConflict
		case strings.Contains(err.Error(), "not found"):
			status = http.StatusNotFound
		}
		writeJSONError(w, status, err.Error())
		return
	}
	s.invalidateReleaseExternalCache(releaseID)
	s.broadcastSSE(zone.Secure)
	if updated.Zone == zone.Open {
		s.broadcastSSE(zone.Open)
	}
	dispatchError := ""
	if strings.TrimSpace(updated.Deployment.CandidateSHA) != "" && (updated.ProjectID != "" || len(updated.TargetIDs) > 0) {
		if err := s.svc.StartReleaseTests(r.Context(), updated.ReleaseID, false); err != nil {
			dispatchError = err.Error()
		} else {
			s.watchReleaseTests(updated.ReleaseID)
		}
	}
	writeNoStoreJSON(w, http.StatusOK, map[string]any{"release": updated, "test_dispatch_error": dispatchError})
}
