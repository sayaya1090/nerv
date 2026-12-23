package web

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/sayaya1090/nerv/internal/app"
	"github.com/sayaya1090/nerv/internal/core/caseflow"
	"github.com/sayaya1090/nerv/internal/core/delivery"
	"github.com/sayaya1090/nerv/internal/core/ledger"
	"github.com/sayaya1090/nerv/internal/core/zone"
	"github.com/sayaya1090/nerv/internal/port"
)

func (s *Server) handleReleases(w http.ResponseWriter, r *http.Request) {
	z, ok := s.authorizeZoneParam(w, r)
	if !ok {
		return
	}
	rels, err := s.svc.ListReleases(r.Context(), z)
	if err != nil {
		writeJSONError(w, http.StatusInternalServerError, err.Error())
		return
	}
	issues, _ := s.svc.ListIssues(r.Context(), z)
	feedbacks, _ := s.svc.ListFeedback(r.Context(), z)
	var resolved map[string]delivery.VerifiedDecision
	if z == zone.Secure {
		resolved, _ = s.svc.AllResolvedDecisions(r.Context())
	}

	origins := s.svc.ConnectorProviderOrigins(z)
	seatsByID, _ := s.svc.ListSeats(r.Context(), z)
	releasedCases := make(map[string]bool)
	for _, rel := range rels {
		if rel.State == delivery.ReleaseReleased {
			for _, cid := range rel.IncludedCases {
				releasedCases[cid] = true
			}
		}
	}
	type caseSummary struct {
		CaseID        string                  `json:"case_id"`
		Goal          string                  `json:"goal"`
		State         caseflow.HillState      `json:"state"`
		Zone          zone.Zone               `json:"zone"`
		RepoID        string                  `json:"repo_id,omitempty"`
		Archived      bool                    `json:"archived,omitempty"`
		Released      bool                    `json:"released,omitempty"`
		GatesPassed   int                     `json:"gates_passed"`
		GatesTotal    int                     `json:"gates_total"`
		ExternalLinks []delivery.ExternalLink `json:"external_links,omitempty"`
	}
	visibleCases := make(map[string]bool)
	loadedCases := make(map[string]*caseflow.Case)
	caseLinksByID := make(map[string][]delivery.ExternalLink)
	var caseList []caseSummary
	if caseIDs, cErr := s.store.ListCases(r.Context()); cErr == nil {
		for _, cid := range caseIDs {
			c, lErr := s.svc.LoadCase(r.Context(), cid)
			if lErr != nil || c == nil || c.IsDismissedProposal() || (z == zone.Open && c.Zone != zone.Open) {
				continue
			}
			visibleCases[c.ID] = true
			loadedCases[c.ID] = c
			cLinks := s.svc.ResolveCaseExternalLinks(c, issues, origins, z)
			caseLinksByID[c.ID] = cLinks
			repoID := ""
			if c.AssignedSeat != "" {
				if st, ok := seatsByID[c.AssignedSeat]; ok {
					repoID = strings.TrimSpace(st.RepoID)
					if repoID == "" && strings.TrimSpace(st.Folder) != "" {
						repoID = filepath.Base(strings.TrimSpace(st.Folder))
					}
				}
			}
			arch := s.svc.GetCaseArchive(c.ID, z, c.Zone)
			caseList = append(caseList, caseSummary{
				CaseID:        c.ID,
				Goal:          c.Goal,
				State:         c.State,
				Zone:          c.Zone,
				RepoID:        repoID,
				Archived:      arch.Archived,
				Released:      releasedCases[c.ID],
				GatesPassed:   c.GatesPassed,
				GatesTotal:    c.GatesTotal,
				ExternalLinks: cLinks,
			})
		}
	}

	type releaseView struct {
		Release                 delivery.Release                    `json:"release"`
		Readiness               delivery.ReadinessReport            `json:"readiness"`
		StageReadiness          map[string]delivery.ReadinessReport `json:"stage_readiness,omitempty"`
		DeployApprovalRequested bool                                `json:"deploy_approval_requested,omitempty"`
		DeployApprovalApproved  bool                                `json:"deploy_approval_approved,omitempty"`
		CIReport                *delivery.ReleaseCIReport           `json:"ci_report,omitempty"`
		PRReport                *delivery.ReleasePRReport           `json:"pr_report,omitempty"`
		GitOpsReport            *delivery.ReleaseGitOpsReport       `json:"gitops_report,omitempty"`
		CanaryReport            *delivery.ReleaseCanaryReport       `json:"canary_report,omitempty"`
		PostDeployVerification  *delivery.PostDeployVerification    `json:"post_deploy_verification,omitempty"`
		PublishedDocs           []delivery.PublishedDocReceipt      `json:"published_docs,omitempty"`
		ApprovedWaiveDecisions  map[string]string                   `json:"approved_waive_decisions,omitempty"`
		CanExportVault          bool                                `json:"can_export_vault,omitempty"`
		CanPublishWiki          bool                                `json:"can_publish_wiki,omitempty"`
		Archived                bool                                `json:"archived,omitempty"`
		ArchivedAt              string                              `json:"archived_at,omitempty"`
		ExternalLinks           []delivery.ExternalLink             `json:"external_links,omitempty"`
	}
	pendingDeployDecs := s.pendingDeployDecisionIDs(r.Context(), z)
	pubByRel, _ := s.svc.ListReleasePublishedDocs(r.Context(), z)
	zoneVaults := s.svc.ListVaults(z)
	zoneConns, _ := s.svc.ListConnectors(z)
	hasVaultForRel := func(rz zone.Zone) bool {
		for _, vc := range zoneVaults {
			if zone.CanFlowDirect(rz, vc.Zone) {
				return true
			}
		}
		return false
	}
	hasWikiForRel := func(rz zone.Zone) bool {
		for _, cs := range zoneConns {
			if cs.Provider == "confluence" && zone.CanFlowDirect(rz, cs.Zone) {
				return true
			}
		}
		return false
	}
	relIDs := make([]string, 0, len(rels))
	for id := range rels {
		relIDs = append(relIDs, id)
	}
	slices.Sort(relIDs)

	relArchiveByID := make(map[string]app.ReleaseArchiveMeta, len(relIDs))
	extTargets := make([]releaseExternalTarget, 0, len(relIDs))
	for _, id := range relIDs {
		rel := rels[id]
		relArch := s.svc.GetReleaseArchive(rel.ReleaseID, z, rel.Zone)
		relArchiveByID[id] = relArch
		extTargets = append(extTargets, releaseExternalTarget{
			Release:  rel,
			Archived: relArch.Archived,
		})
	}
	asyncMode := r.URL.Query().Get("async") == "1"
	forceRefresh := r.URL.Query().Get("refresh") == "1"
	extSnapshots, extRefreshing := s.resolveReleaseExternalSnapshots(r.Context(), z, extTargets, loadedCases, asyncMode, forceRefresh)

	out := make([]releaseView, 0, len(relIDs))
	visibleRels := make(map[string]bool, len(relIDs))
	for _, id := range relIDs {
		rel := rels[id]
		visibleRels[id] = true
		var rLinks []delivery.ExternalLink
		seenRef := make(map[string]bool)
		addUniq := func(items []delivery.ExternalLink) {
			for _, it := range items {
				if it.Ref != "" && !seenRef[it.Ref] {
					seenRef[it.Ref] = true
					rLinks = append(rLinks, it)
				}
			}
		}
		for _, iid := range rel.IncludedIssue {
			if iss, ok := issues[iid]; ok && (z != zone.Open || iss.Zone == zone.Open) && iss.Status != delivery.IssueWontFix && iss.Status != "closed" {
				addUniq(delivery.ResolveExternalLinks(iss.ExternalRef, iss.ExternalURL, iss.ExternalPRRefs, iss.ExternalPRURLs, origins))
			}
		}
		for _, cid := range rel.IncludedCases {
			addUniq(caseLinksByID[cid])
		}
		extSnap := extSnapshots[rel.ReleaseID]
		ciRep := extSnap.CIReport
		if ciRep != nil {
			shortSHA := ciRep.CandidateSHA
			if len(shortSHA) > 7 {
				shortSHA = shortSHA[:7]
			}
			for _, chk := range ciRep.Checks {
				if chk.RunURL != "" {
					addUniq([]delivery.ExternalLink{{
						Provider: chk.Provider,
						Kind:     "ci",
						Ref:      fmt.Sprintf("%s:ci:%s@%s", chk.Provider, chk.Workflow, shortSHA),
						Label:    fmt.Sprintf("CI %s (%s)", chk.Workflow, chk.Status),
						URL:      chk.RunURL,
					}})
				}
			}
		}
		if rel.State.CanDeploy() {
			s.reconcileReleaseCIAndPromote(r.Context(), &rel, ciRep, z)
		}
		goRep := extSnap.GitOpsReport
		if goRep != nil && goRep.AppURL != "" {
			addUniq([]delivery.ExternalLink{{
				Provider: "argocd",
				Kind:     "gitops",
				Ref:      "argocd:" + goRep.Application,
				Label:    fmt.Sprintf("Argo CD %s (%s/%s)", goRep.Application, goRep.SyncStatus, goRep.HealthStatus),
				URL:      goRep.AppURL,
			}})
		}
		canRep := extSnap.CanaryReport
		relPubDocs := pubByRel[rel.ReleaseID]
		for _, pd := range relPubDocs {
			if pd.URL != "" {
				addUniq([]delivery.ExternalLink{{
					Provider: pd.Provider,
					Kind:     "doc",
					Ref:      fmt.Sprintf("%s:relnote:%s:%s", pd.Provider, rel.ReleaseID, pd.DocID),
					Label:    fmt.Sprintf("Confluence 릴리즈 노트 #%s", pd.DocID),
					URL:      pd.URL,
				}})
			}
		}
		var approvedWaives map[string]string
		if z == zone.Secure && len(resolved) > 0 {
			for decID, vd := range resolved {
				if vd.Kind == string(caseflow.KindMilestoneWaive) && vd.SelectedOption == "approve_waive" && vd.ConsumedByEntity == "" {
					if msID, ok := strings.CutPrefix(vd.RefID, rel.ReleaseID+":"); ok && msID != "" {
						if approvedWaives == nil {
							approvedWaives = make(map[string]string)
						}
						approvedWaives[msID] = decID
					}
				}
			}
		}
		prRep := extSnap.PRReport
		effectiveIssues := s.svc.EffectiveIssuesForReadiness(r.Context(), rel, issues)
		readiness := rel.CheckReadiness(effectiveIssues, resolved)
		stageReadiness := s.computeStageReadiness(rel, effectiveIssues, resolved)
		if rel.State.CanDeploy() && prRep != nil {
			delivery.ApplyPRReadinessBlockers(&readiness, prRep)
			for stID, stRep := range stageReadiness {
				if rel.StageStates != nil && rel.StageStates[stID] == delivery.ReleaseReleased {
					continue
				}
				delivery.ApplyPRReadinessBlockers(&stRep, prRep)
				stageReadiness[stID] = stRep
			}
		}
		postDeployVer := rel.PostDeploy
		if postDeployVer == nil && (rel.State == delivery.ReleaseReleased || len(rel.StageDeployedSHA) > 0) {
			postDeployVer = delivery.EvaluatePostDeployVerification(rel, "", goRep, canRep)
		}
		relArch := relArchiveByID[id]
		out = append(out, releaseView{
			Release:                 rel,
			Readiness:               readiness,
			StageReadiness:          stageReadiness,
			DeployApprovalRequested: isDeployApprovalRequested(rel, pendingDeployDecs, resolved),
			DeployApprovalApproved:  isDeployApprovalApproved(rel, resolved),
			CIReport:                ciRep,
			PRReport:                prRep,
			GitOpsReport:            goRep,
			CanaryReport:            canRep,
			PostDeployVerification:  postDeployVer,
			PublishedDocs:           relPubDocs,
			ApprovedWaiveDecisions:  approvedWaives,
			CanExportVault:          z == zone.Secure && hasVaultForRel(rel.Zone),
			CanPublishWiki:          z == zone.Secure && hasWikiForRel(rel.Zone),
			Archived:                relArch.Archived,
			ArchivedAt:              relArch.ArchivedAt,
			ExternalLinks:           rLinks,
		})
	}

	type feedbackView struct {
		delivery.Feedback
		Tainted       bool                    `json:"tainted"`
		ExternalLinks []delivery.ExternalLink `json:"external_links,omitempty"`
	}
	fbByID := make(map[string]delivery.Feedback, len(feedbacks))
	fbViews := make([]feedbackView, 0, len(feedbacks))
	for _, fb := range feedbacks {
		fbByID[fb.FeedbackID] = fb
		var linkedPtr *delivery.Issue
		if fb.LinkedIssueID != "" {
			if iss, ok := issues[fb.LinkedIssueID]; ok {
				linkedPtr = &iss
			} else if z == zone.Open {
				fb.LinkedIssueID = ""
			}
		}
		fb.Status = delivery.DeriveFeedbackStatus(fb, linkedPtr)
		if fbArch := s.svc.GetFeedbackArchive(fb.FeedbackID, z, fb.OriginZone); fbArch.Archived {
			fb.Archived = true
			fb.ArchivedAt = fbArch.ArchivedAt
		}
		fbViews = append(fbViews, feedbackView{
			Feedback:      fb,
			Tainted:       fb.IsTainted(),
			ExternalLinks: delivery.ResolveExternalLinks(fb.ExternalRef, fb.ExternalURL, nil, nil, origins),
		})
	}

	type issueView struct {
		delivery.Issue
		Tainted       bool                    `json:"tainted"`
		ExternalLinks []delivery.ExternalLink `json:"external_links,omitempty"`
	}
	issIDs := make([]string, 0, len(issues))
	for id := range issues {
		issIDs = append(issIDs, id)
	}
	slices.Sort(issIDs)
	issViews := make([]issueView, 0, len(issIDs))
	for _, id := range issIDs {
		iss, ok := delivery.ProjectIssueForZone(issues[id], z, visibleCases, visibleRels, nil)
		if !ok {
			continue
		}
		if issArch := s.svc.GetIssueArchive(iss.IssueID, z, iss.Zone); issArch.Archived {
			iss.Archived = true
			iss.ArchivedAt = issArch.ArchivedAt
		}
		issViews = append(issViews, issueView{
			Issue:         iss,
			Tainted:       iss.IsTainted(fbByID),
			ExternalLinks: delivery.ResolveExternalLinks(iss.ExternalRef, iss.ExternalURL, iss.ExternalPRRefs, iss.ExternalPRURLs, origins),
		})
	}

	// Offer a deterministic, repository-bound internal agent and repo HEAD/workflow/project defaults for each release target.
	repoHeads, planners := s.buildRepoReleaseDefaults(r.Context(), z, s.svc.ConfiguredRepoIDs(z), zoneConns, seatsByID)
	todayStr := time.Now().Format("2006-01-02")
	baseRelID := "REL-" + time.Now().Format("2006.01.02")
	nextRelID := baseRelID
	for seq := 2; rels[nextRelID].ReleaseID != ""; seq++ {
		nextRelID = fmt.Sprintf("%s-%d", baseRelID, seq)
	}
	nextVersion := suggestNextReleaseVersion(rels)
	seatIDs := make([]string, 0, len(seatsByID))
	if z == zone.Secure {
		for sid := range seatsByID {
			seatIDs = append(seatIDs, sid)
		}
		slices.Sort(seatIDs)
	}
	projects := s.svc.ListProjects(z)
	writeNoStoreJSON(w, http.StatusOK, map[string]any{
		"zone":                z,
		"releases":            out,
		"issues":              issViews,
		"feedbacks":           fbViews,
		"cases":               caseList,
		"connectors":          zoneConns,
		"projects":            projects,
		"release_targets":     s.releaseTargetDefaults(r.Context(), projects, rels, z),
		"workspaces":          s.svc.Workspaces(),
		"workspace_contexts":  workspaceContexts(s.svc.Workspaces(), z),
		"target_projects":     targetProjectMap(s.svc.Workspaces(), z),
		"seat_ids":            seatIDs,
		"release_planners":    planners,
		"repo_heads":          repoHeads,
		"today":               todayStr,
		"next_release_id":     nextRelID,
		"next_version":        nextVersion,
		"has_connector_ci":    s.svc.HasLatestWorkflowConnectors(z),
		"external_refreshing": extRefreshing,
	})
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

func (s *Server) handleMergeReleasePRs(w http.ResponseWriter, r *http.Request) {
	releaseID := strings.TrimSpace(r.PathValue("releaseID"))
	if releaseID == "" {
		writeJSONError(w, http.StatusBadRequest, "missing releaseID")
		return
	}
	var req struct {
		Repo             string            `json:"repo,omitempty"`
		PRNumber         int               `json:"pr_number,omitempty"`
		MergeMethod      string            `json:"merge_method,omitempty"`
		ExpectedHeadSHA  string            `json:"expected_head_sha,omitempty"`
		ExpectedHeadSHAs map[string]string `json:"expected_head_shas,omitempty"`
	}
	if err := decodeOptionalJSONBody(w, r, &req); err != nil {
		writeJSONDecodeError(w, err)
		return
	}
	actorID := "operator"
	if sess := s.externalSession(r); sess != nil && strings.TrimSpace(sess.grant.Subject) != "" {
		actorID = strings.TrimSpace(sess.grant.Subject)
	}
	res, err := s.svc.MergeReleasePRs(r.Context(), releaseID, app.MergeReleasePRsRequest{
		Repo:             req.Repo,
		PRNumber:         req.PRNumber,
		MergeMethod:      req.MergeMethod,
		ExpectedHeadSHA:  req.ExpectedHeadSHA,
		ExpectedHeadSHAs: req.ExpectedHeadSHAs,
		ActorID:          actorID,
		OnProgress: func(ev app.ReleaseProgressEvent) {
			s.notifyOperationProgress(ev.Zone, ev.WorkspaceID, "merge_release_prs", ev.ReleaseID, ev.Current, ev.Total, ev.Label)
			if ev.Zone == zone.Open {
				s.notifyOperationProgress(zone.Secure, ev.WorkspaceID, "merge_release_prs", ev.ReleaseID, ev.Current, ev.Total, ev.Label)
			}
		},
	})
	if err != nil {
		status := http.StatusBadRequest
		switch {
		case errors.Is(err, app.ErrReleaseFinalized),
			errors.Is(err, app.ErrInvalidReleaseState),
			errors.Is(err, delivery.ErrPRHeadSHAMismatch),
			errors.Is(err, delivery.ErrPROutOfScope):
			status = http.StatusConflict
		case strings.Contains(err.Error(), "not found"):
			status = http.StatusNotFound
		}
		writeJSONError(w, status, err.Error())
		return
	}
	s.invalidateReleaseExternalCache(releaseID)
	if res.TestsChecked && res.TestDispatchError == "" {
		s.watchReleaseTests(res.Release.ReleaseID)
	}
	s.broadcastSSE(zone.Secure)
	s.broadcastSSE(zone.Open)
	writeNoStoreJSON(w, http.StatusOK, res)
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

func (s *Server) handlePlanRelease(w http.ResponseWriter, r *http.Request) {
	var req struct {
		ProjectID         string                            `json:"project_id,omitempty"`
		TargetIDs         []string                          `json:"target_ids,omitempty"`
		StageStrategies   map[string]string                 `json:"stage_strategies,omitempty"`
		TargetRepoID      string                            `json:"target_repo_id,omitempty"`
		ReleaseID         string                            `json:"release_id"`
		Version           string                            `json:"version"`
		Title             string                            `json:"title"`
		Zone              zone.Zone                         `json:"zone,omitempty"`
		FreezeDate        string                            `json:"freeze_date,omitempty"`
		ReleaseDate       string                            `json:"release_date,omitempty"`
		Environment       string                            `json:"environment,omitempty"`
		Strategy          string                            `json:"strategy,omitempty"`
		RollbackRef       string                            `json:"rollback_ref,omitempty"`
		CandidateSHA      string                            `json:"candidate_sha,omitempty"`
		Candidates        []delivery.ReleaseCandidateTarget `json:"candidates,omitempty"`
		Connector         string                            `json:"connector,omitempty"`
		RequiredWorkflows []string                          `json:"required_workflows,omitempty"`
		WorkflowsCSV      string                            `json:"workflows_csv,omitempty"`
		GitOpsConnector   string                            `json:"gitops_connector,omitempty"`
		GitOpsApp         string                            `json:"gitops_app,omitempty"`
		CanaryConnector   string                            `json:"canary_connector,omitempty"`
		CanaryWindow      string                            `json:"canary_window,omitempty"`
		IncludedCases     []string                          `json:"included_cases,omitempty"`
		CasesCSV          string                            `json:"cases_csv,omitempty"`
		IncludedIssues    []string                          `json:"included_issues,omitempty"`
		IssuesCSV         string                            `json:"issues_csv,omitempty"`
		PinnedPRs         []delivery.PinnedReleasePR        `json:"pinned_prs,omitempty"`
		DeployCaseID      string                            `json:"deploy_case_id,omitempty"`
		DeployDecisionID  string                            `json:"deploy_decision_id,omitempty"`
		TestPlanReview    *delivery.TestPlanReview          `json:"test_plan_review,omitempty"`
		TestSchedule      []delivery.TestMilestone          `json:"test_schedule,omitempty"`
		AutoMergePRs      *bool                             `json:"auto_merge_prs,omitempty"`
		MergeMethod       string                            `json:"merge_method,omitempty"`
	}
	if !decodeRequiredJSONBody(w, r, &req) {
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
	artURI, err := s.svc.PlanRelease(r.Context(), rel)
	if err != nil {
		status := http.StatusBadRequest
		if errors.Is(err, app.ErrCrossZoneIDCollision) || errors.Is(err, app.ErrTierForbidsOpenZone) {
			status = http.StatusForbidden
		} else if errors.Is(err, app.ErrReleaseAlreadyExists) {
			status = http.StatusConflict
		}
		writeJSONError(w, status, err.Error())
		return
	}
	autoMergeEnabled := req.AutoMergePRs == nil || *req.AutoMergePRs
	var autoMergeRes *app.AutoMergeReleasePRsResult
	if autoMergeEnabled && len(rel.IncludedCases) > 0 {
		am := s.svc.AutoMergeReleasePRs(r.Context(), rel.ReleaseID, req.MergeMethod, "operator")
		if am.Attempted {
			autoMergeRes = &am
			if am.CandidateSHA != "" {
				rel.Deployment.CandidateSHA = am.CandidateSHA
			}
			if rels, lErr := s.svc.ListReleases(r.Context(), rel.Zone); lErr == nil {
				if fresh, ok := rels[rel.ReleaseID]; ok {
					rel = fresh
				}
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
	resp := map[string]any{
		"test_dispatch_error": dispatchError,
		"planned":             true,
		"release":             rel,
		"artifact_uri":        artURI,
	}
	if autoMergeRes != nil {
		resp["auto_merge_result"] = autoMergeRes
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
	patch := app.ReleasePlanPatch{TestPlanReview: req.TestPlanReview, TestSchedule: req.TestSchedule,
		Version:        req.Version,
		Title:          req.Title,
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

func (s *Server) handleUpdateReleaseMilestone(w http.ResponseWriter, r *http.Request) {
	releaseID := strings.TrimSpace(r.PathValue("releaseID"))
	milestoneID := strings.TrimSpace(r.PathValue("milestoneID"))
	if releaseID == "" || milestoneID == "" {
		writeJSONError(w, http.StatusBadRequest, "missing releaseID or milestoneID")
		return
	}
	var req struct {
		Status          string                          `json:"status"`
		StageID         *string                         `json:"stage_id,omitempty"`
		OwnerSeat       *string                         `json:"owner_seat,omitempty"`
		DueDate         *string                         `json:"due_date,omitempty"`
		Labels          *[]string                       `json:"labels,omitempty"`
		AddComment      string                          `json:"add_comment,omitempty"`
		Attachments     *[]delivery.MilestoneAttachment `json:"attachments,omitempty"`
		Checklist       *[]delivery.ChecklistItem       `json:"checklist,omitempty"`
		Evidence        []delivery.TestEvidence         `json:"evidence,omitempty"`
		ArtifactURI     string                          `json:"artifact_uri,omitempty"`
		WaiveDecisionID string                          `json:"waive_decision_id,omitempty"`
	}
	if !decodeRequiredJSONBody(w, r, &req) {
		return
	}
	var (
		rel delivery.Release
		uri string
		err error
	)
	hasMeta := req.StageID != nil || req.OwnerSeat != nil || req.DueDate != nil || req.Labels != nil || strings.TrimSpace(req.AddComment) != "" || req.Attachments != nil || req.Checklist != nil
	metaPatch := app.MilestoneMetaPatch{
		StageID:     req.StageID,
		OwnerSeat:   req.OwnerSeat,
		DueDate:     req.DueDate,
		Labels:      req.Labels,
		AddComment:  req.AddComment,
		Attachments: req.Attachments,
		Checklist:   req.Checklist,
	}
	if hasMeta && strings.TrimSpace(req.Status) == "" {
		rel, err = s.svc.UpdateReleaseMilestoneMeta(r.Context(), releaseID, milestoneID, metaPatch, s.webActorID(r))
	} else {
		var mp *app.MilestoneMetaPatch
		if hasMeta {
			mp = &metaPatch
		}
		rel, uri, err = s.svc.UpdateReleaseMilestoneWithMeta(
			r.Context(),
			releaseID,
			milestoneID,
			delivery.MilestoneStatus(strings.TrimSpace(req.Status)),
			strings.TrimSpace(req.ArtifactURI),
			strings.TrimSpace(req.WaiveDecisionID),
			s.webActorID(r),
			mp,
			req.Evidence...,
		)
	}
	if err != nil {
		status := http.StatusBadRequest
		switch {
		case errors.Is(err, app.ErrReleaseFinalized):
			status = http.StatusConflict
		case errors.Is(err, app.ErrWaiveApprovalRequired):
			status = http.StatusForbidden
		case strings.Contains(err.Error(), "not found"):
			status = http.StatusNotFound
		}
		writeJSONError(w, status, err.Error())
		return
	}
	reqStatus := delivery.MilestoneStatus(strings.TrimSpace(req.Status))
	if (rel.State == delivery.ReleaseTesting || rel.State.CanDeploy()) && (reqStatus == delivery.MilestonePassed || reqStatus == delivery.MilestoneWaived) {
		prevDecID := rel.Deployment.DeployDecisionID
		if promotedRel, promoted, pErr := s.svc.AutoPromoteNonProdStages(r.Context(), rel.ReleaseID, nil); pErr == nil && (len(promoted) > 0 || promotedRel.Deployment.DeployDecisionID != prevDecID) {
			rel = promotedRel
			if releaseHasActiveCITests(rel) {
				s.watchReleaseTests(rel.ReleaseID)
			}
		}
	} else if reqStatus == delivery.MilestoneFailed {
		_, _ = s.svc.AutoRequestReleaseFailureTriage(r.Context(), rel.ReleaseID, nil)
	}
	s.broadcastSSE(zone.Secure)
	s.broadcastSSE(zone.Open)
	writeNoStoreJSON(w, http.StatusOK, map[string]any{
		"updated":      true,
		"release":      rel,
		"artifact_uri": uri,
	})
}

var validAttachIDRe = regexp.MustCompile(`^att_[0-9a-f]{16}$`)

func (s *Server) releaseAttachmentDir(releaseID, milestoneID string) string {
	base := filepath.Join(os.TempDir(), "nerv-release-attachments")
	if strings.TrimSpace(s.configPath) != "" {
		base = filepath.Join(filepath.Dir(s.configPath), "state", "release-attachments")
	}
	cleanSeg := func(v string) string {
		var b strings.Builder
		for _, r := range strings.TrimSpace(v) {
			if (r >= 'a' && r <= 'z') || (r >= 'A' && r <= 'Z') || (r >= '0' && r <= '9') || r == '-' || r == '_' || r == '.' {
				b.WriteRune(r)
			} else {
				b.WriteByte('_')
			}
		}
		res := strings.Trim(b.String(), ".")
		if res == "" {
			return "item"
		}
		return res
	}
	return filepath.Join(base, cleanSeg(releaseID), cleanSeg(milestoneID))
}

func (s *Server) handleUploadMilestoneAttachment(w http.ResponseWriter, r *http.Request) {
	if r.Header.Get("X-Nerv-Workspace") == "" && s.authenticate(r) != privSecureManager {
		writeJSONError(w, http.StatusForbidden, "manager privilege required to upload attachment")
		return
	}
	releaseID := strings.TrimSpace(r.PathValue("releaseID"))
	milestoneID := strings.TrimSpace(r.PathValue("milestoneID"))
	if releaseID == "" || milestoneID == "" {
		writeJSONError(w, http.StatusBadRequest, "missing releaseID or milestoneID")
		return
	}
	r.Body = http.MaxBytesReader(w, r.Body, 10<<20)
	if err := r.ParseMultipartForm(10 << 20); err != nil {
		writeJSONError(w, http.StatusBadRequest, "file too large or invalid multipart form (max 10MB)")
		return
	}
	file, hdr, err := r.FormFile("file")
	if err != nil {
		writeJSONError(w, http.StatusBadRequest, "missing file field")
		return
	}
	defer file.Close()

	origName := filepath.Base(strings.TrimSpace(hdr.Filename))
	if origName == "" || origName == "." || origName == "/" {
		origName = "attachment.bin"
	}
	safeName := strings.Map(func(r rune) rune {
		if (r >= 'a' && r <= 'z') || (r >= 'A' && r <= 'Z') || (r >= '0' && r <= '9') || r == '.' || r == '-' || r == '_' {
			return r
		}
		return '_'
	}, origName)
	if len(safeName) > 80 {
		safeName = safeName[len(safeName)-80:]
	}
	var rnd [8]byte
	if _, err := rand.Read(rnd[:]); err != nil {
		writeJSONError(w, http.StatusInternalServerError, "failed to allocate file id")
		return
	}
	fileID := "att_" + hex.EncodeToString(rnd[:])
	dir := s.releaseAttachmentDir(releaseID, milestoneID)
	if err := os.MkdirAll(dir, 0o700); err != nil {
		writeJSONError(w, http.StatusInternalServerError, "failed to create attachment directory")
		return
	}
	dstPath := filepath.Join(dir, fileID+"_"+safeName)
	outFile, err := os.OpenFile(dstPath, os.O_CREATE|os.O_WRONLY|os.O_TRUNC, 0o600)
	if err != nil {
		writeJSONError(w, http.StatusInternalServerError, "failed to write attachment")
		return
	}
	if _, err := io.Copy(outFile, file); err != nil {
		outFile.Close()
		_ = os.Remove(dstPath)
		writeJSONError(w, http.StatusInternalServerError, "failed to save attachment")
		return
	}
	_ = outFile.Close()

	// Append to milestone's existing attachments list
	rels, err := s.svc.ListReleases(r.Context(), zone.Secure)
	if err != nil {
		_ = os.Remove(dstPath)
		writeJSONError(w, http.StatusInternalServerError, "failed to load release")
		return
	}
	curRel, ok := rels[releaseID]
	if !ok {
		_ = os.Remove(dstPath)
		writeJSONError(w, http.StatusNotFound, "release not found")
		return
	}
	var existingAtts []delivery.MilestoneAttachment
	for _, m := range curRel.TestSchedule {
		if m.MilestoneID == milestoneID {
			existingAtts = slices.Clone(m.Attachments)
			break
		}
	}
	attURL := fmt.Sprintf("/api/releases/%s/milestones/%s/attachments/%s", url.PathEscape(releaseID), url.PathEscape(milestoneID), fileID)
	newAtt := delivery.MilestoneAttachment{
		ID:      fileID,
		Title:   origName,
		URL:     attURL,
		AddedBy: s.webActorID(r),
		AddedAt: time.Now().UTC().Format(time.RFC3339),
	}
	existingAtts = append(existingAtts, newAtt)
	updatedRel, err := s.svc.UpdateReleaseMilestoneMeta(r.Context(), releaseID, milestoneID, app.MilestoneMetaPatch{
		Attachments: &existingAtts,
	}, s.webActorID(r))
	if err != nil {
		_ = os.Remove(dstPath)
		writeJSONError(w, http.StatusBadRequest, err.Error())
		return
	}
	artURI := ""
	if s.svc.Artifacts() != nil {
		if rawBytes, rErr := os.ReadFile(dstPath); rErr == nil {
			artURI = fmt.Sprintf("releases/%s/%s/%s", releaseID, milestoneID, safeName)
			ext := strings.ToLower(filepath.Ext(origName))
			isTextExt := ext == ".md" || ext == ".markdown" || ext == ".txt" || ext == ".json" || ext == ".yaml" || ext == ".yml" || ext == ".toml" || ext == ".csv" || ext == ".log" || ext == ".html" || ext == ".xml"
			kind := "attachment"
			content := fmt.Sprintf("# %s\n\n- 릴리즈: `%s` (%s)\n- 검증 항목: `%s`\n- 파일 다운로드: [%s](%s)\n", origName, releaseID, updatedRel.Version, milestoneID, origName, attURL)
			if isTextExt && len(rawBytes) <= 256*1024 && utf8.Valid(rawBytes) {
				content = string(rawBytes)
				if ext == ".md" || ext == ".markdown" {
					kind = "markdown_deliverable"
				} else {
					kind = "text_attachment"
				}
			}
			sum := sha256.Sum256(rawBytes)
			_ = s.svc.Artifacts().Publish(r.Context(), port.ArtifactRecord{
				ArtifactURI:       artURI,
				Version:           0,
				SHA256:            hex.EncodeToString(sum[:]),
				Title:             fmt.Sprintf("[%s] %s - %s", updatedRel.Version, milestoneID, origName),
				Kind:              kind,
				Canonical:         true,
				ProducerSeat:      s.webActorID(r),
				ProducerArchetype: "qa-release",
				OriginZone:        updatedRel.Zone,
				DerivedFrom:       []string{},
				Content:           content,
			})
		}
	}
	s.broadcastSSE(zone.Secure)
	s.broadcastSSE(zone.Open)
	resp := map[string]any{
		"uploaded":   true,
		"attachment": newAtt,
		"release":    updatedRel,
	}
	if artURI != "" {
		resp["artifact_uri"] = artURI
	}
	writeNoStoreJSON(w, http.StatusOK, resp)
}

func (s *Server) handleGetMilestoneAttachment(w http.ResponseWriter, r *http.Request) {
	priv := s.authenticate(r)
	if priv == privUnauthenticated && strings.TrimSpace(r.Header.Get("X-Nerv-Workspace")) == "" {
		writeJSONError(w, http.StatusUnauthorized, "authentication required")
		return
	}
	releaseID := strings.TrimSpace(r.PathValue("releaseID"))
	milestoneID := strings.TrimSpace(r.PathValue("milestoneID"))
	fileID := strings.TrimSpace(r.PathValue("fileID"))
	if releaseID == "" || milestoneID == "" || !validAttachIDRe.MatchString(fileID) {
		writeJSONError(w, http.StatusBadRequest, "invalid attachment reference")
		return
	}
	allowedZone := zone.Secure
	if priv == privOpenOnly {
		allowedZone = zone.Open
	}
	rels, err := s.svc.ListReleases(r.Context(), allowedZone)
	if err != nil {
		writeJSONError(w, http.StatusInternalServerError, "failed to verify release access")
		return
	}
	rel, ok := rels[releaseID]
	if !ok {
		writeJSONError(w, http.StatusNotFound, "attachment not found")
		return
	}
	if wsID := strings.TrimSpace(r.Header.Get("X-Nerv-Workspace")); wsID != "" && rel.WorkspaceID != wsID {
		writeJSONError(w, http.StatusNotFound, "attachment not found")
		return
	}
	dir := s.releaseAttachmentDir(releaseID, milestoneID)
	entries, err := os.ReadDir(dir)
	if err != nil {
		writeJSONError(w, http.StatusNotFound, "attachment not found")
		return
	}
	prefix := fileID + "_"
	var foundName string
	for _, e := range entries {
		if !e.IsDir() && strings.HasPrefix(e.Name(), prefix) {
			foundName = e.Name()
			break
		}
	}
	if foundName == "" {
		writeJSONError(w, http.StatusNotFound, "attachment not found")
		return
	}
	origName := strings.TrimPrefix(foundName, prefix)
	ext := strings.ToLower(filepath.Ext(origName))
	w.Header().Set("X-Content-Type-Options", "nosniff")
	w.Header().Set("Cache-Control", "private, max-age=3600")
	switch ext {
	case ".png", ".jpg", ".jpeg", ".gif", ".webp":
		w.Header().Set("Content-Disposition", fmt.Sprintf("inline; filename=%q", origName))
	default:
		w.Header().Set("Content-Disposition", fmt.Sprintf("attachment; filename=%q", origName))
	}
	http.ServeFile(w, r, filepath.Join(dir, foundName))
}

func (s *Server) computeStageReadiness(rel delivery.Release, issues map[string]delivery.Issue, resolved map[string]delivery.VerifiedDecision) map[string]delivery.ReadinessReport {
	stageTargets := rel.TargetIDs
	if len(stageTargets) == 0 && strings.TrimSpace(rel.ProjectID) != "" {
		stageTargets = []string{strings.TrimSpace(rel.ProjectID)}
	}
	if len(stageTargets) == 0 {
		return nil
	}
	out := make(map[string]delivery.ReadinessReport, len(stageTargets))
	for _, stID := range stageTargets {
		stageEnv := rel.Deployment.Environment
		if proj, ok := s.svc.GetProject(stID, rel.Zone); ok && proj.DefaultEnvironment != "" {
			stageEnv = proj.DefaultEnvironment
		}
		out[stID] = rel.CheckStageReadiness(stID, stageEnv, issues, resolved)
	}
	return out
}

func (s *Server) pendingDeployDecisionIDs(ctx context.Context, z zone.Zone) map[string]bool {
	out := make(map[string]bool)
	if z != zone.Secure {
		return out
	}
	cards, err := s.reviewInbox(ctx)
	if err != nil {
		return out
	}
	for _, card := range cards {
		if card.Kind == caseflow.KindDeployApprove && card.DecisionID != "" {
			out[card.DecisionID] = true
		}
	}
	return out
}

func isDeployApprovalApproved(rel delivery.Release, resolved map[string]delivery.VerifiedDecision) bool {
	decID := strings.TrimSpace(rel.Deployment.DeployDecisionID)
	if decID == "" {
		return false
	}
	if vd, ok := resolved[decID]; ok && vd.Kind == string(caseflow.KindDeployApprove) && vd.SelectedOption == "approve_deploy" &&
		vd.ConsumedByEntity == "" &&
		(vd.TargetSHA == "" || strings.EqualFold(strings.TrimSpace(vd.TargetSHA), strings.TrimSpace(rel.Deployment.CandidateSHA))) {
		return true
	}
	return false
}

func isDeployApprovalRequested(rel delivery.Release, pending map[string]bool, resolved map[string]delivery.VerifiedDecision) bool {
	decID := strings.TrimSpace(rel.Deployment.DeployDecisionID)
	if decID == "" {
		return false
	}
	if pending[decID] {
		return true
	}
	return isDeployApprovalApproved(rel, resolved)
}

func (s *Server) handleRequestReleaseDeploy(w http.ResponseWriter, r *http.Request) {
	releaseID := strings.TrimSpace(r.PathValue("releaseID"))
	if releaseID == "" {
		writeJSONError(w, http.StatusBadRequest, "missing releaseID")
		return
	}
	var req struct {
		CaseID       string `json:"case_id"`
		CandidateSHA string `json:"candidate_sha,omitempty"`
		DecisionID   string `json:"decision_id,omitempty"`
	}
	if !decodeRequiredJSONBody(w, r, &req) {
		return
	}
	if ws := r.Header.Get("X-Nerv-Workspace"); ws != "" {
		rels, err := s.svc.ListReleases(r.Context(), zone.Secure)
		rel, exists := rels[releaseID]
		if err != nil || !exists || rel.WorkspaceID != ws || rel.Zone != zone.Secure {
			writeJSONError(w, 404, "release unavailable")
			return
		}
	}
	decID := strings.TrimSpace(req.DecisionID)
	if decID == "" {
		var err error
		decID, err = s.svc.NextDeployDecisionIDForCase(r.Context(), releaseID, "")
		if err != nil {
			writeJSONError(w, 500, "cannot read prior release approvals")
			return
		}
	}
	if err := s.svc.RequestDeployApprovalWithCandidate(r.Context(), "", decID, releaseID, strings.TrimSpace(req.CandidateSHA)); err != nil {
		status := http.StatusBadRequest
		if errors.Is(err, app.ErrReleaseFinalized) || errors.Is(err, delivery.ErrReleaseNotReady) {
			status = http.StatusConflict
		} else if strings.Contains(err.Error(), "does not exist") || strings.Contains(err.Error(), "not found") {
			status = http.StatusNotFound
		}
		writeJSONError(w, status, err.Error())
		return
	}
	s.broadcastSSE(zone.Secure)
	writeNoStoreJSON(w, http.StatusOK, map[string]any{
		"requested":   true,
		"release_id":  releaseID,
		"decision_id": decID,
	})
}

func (s *Server) handleRequestMilestoneWaive(w http.ResponseWriter, r *http.Request) {
	releaseID := strings.TrimSpace(r.PathValue("releaseID"))
	if releaseID == "" {
		writeJSONError(w, http.StatusBadRequest, "missing releaseID")
		return
	}
	var req struct {
		MilestoneID string `json:"milestone_id"`
		CaseID      string `json:"case_id"`
		Reason      string `json:"reason"`
		DecisionID  string `json:"decision_id,omitempty"`
	}
	if !decodeRequiredJSONBody(w, r, &req) {
		return
	}
	msID := strings.TrimSpace(req.MilestoneID)
	if ws := r.Header.Get("X-Nerv-Workspace"); ws != "" {
		rels, err := s.svc.ListReleases(r.Context(), zone.Secure)
		rel, exists := rels[releaseID]
		if err != nil || !exists || rel.WorkspaceID != ws || rel.Zone != zone.Secure {
			writeJSONError(w, 404, "release unavailable")
			return
		}
	}
	reason := strings.TrimSpace(req.Reason)
	if msID == "" || reason == "" {
		writeJSONError(w, http.StatusBadRequest, "milestone_id and reason are required")
		return
	}
	decID := strings.TrimSpace(req.DecisionID)
	if decID == "" {
		decID = fmt.Sprintf("dec_waive_%s_%s", releaseID, msID)
	}
	if err := s.svc.RequestMilestoneWaive(r.Context(), "", decID, releaseID, msID, reason); err != nil {
		status := http.StatusBadRequest
		if errors.Is(err, app.ErrReleaseFinalized) || errors.Is(err, delivery.ErrReleaseNotReady) {
			status = http.StatusConflict
		} else if strings.Contains(err.Error(), "does not exist") || strings.Contains(err.Error(), "not found") {
			status = http.StatusNotFound
		}
		writeJSONError(w, status, err.Error())
		return
	}
	s.broadcastSSE(zone.Secure)
	writeNoStoreJSON(w, http.StatusOK, map[string]any{
		"requested":    true,
		"release_id":   releaseID,
		"milestone_id": msID,
		"decision_id":  decID,
	})
}
