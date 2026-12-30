package web

import (
	"fmt"
	"net/http"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"github.com/sayaya1090/nerv/internal/app"
	"github.com/sayaya1090/nerv/internal/core/archetype"
	"github.com/sayaya1090/nerv/internal/core/caseflow"
	"github.com/sayaya1090/nerv/internal/core/delivery"
	"github.com/sayaya1090/nerv/internal/core/workspace"
	"github.com/sayaya1090/nerv/internal/core/zone"
)

type releaseCaseSummary struct {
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

type releaseView struct {
	VerificationRuns        map[string]string                   `json:"verification_runs,omitempty"`
	Soak                    *app.SoakEvidence                   `json:"soak,omitempty"`
	BackMerge               *caseflow.BackMergeProgress         `json:"back_merge,omitempty"`
	MergePreview            *mergePreview                       `json:"merge_preview,omitempty"`
	BlockingUpstreams       map[string]string                   `json:"blocking_upstreams,omitempty"`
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
	PredecessorGap          *app.PredecessorReleaseGap          `json:"predecessor_gap,omitempty"`
}

type releaseFeedbackView struct {
	delivery.Feedback
	Tainted       bool                    `json:"tainted"`
	ExternalLinks []delivery.ExternalLink `json:"external_links,omitempty"`
}

type releaseIssueView struct {
	delivery.Issue
	Tainted       bool                    `json:"tainted"`
	ExternalLinks []delivery.ExternalLink `json:"external_links,omitempty"`
}

// serveScopedReleases unifies node-level (`ws == nil`) and workspace-scoped (`ws != nil`)
// `GET /api/releases` responses on a single readiness, external-CI, issue/feedback, and ETag pipeline.
func (s *Server) serveScopedReleases(w http.ResponseWriter, r *http.Request, z zone.Zone, ws *workspace.Workspace, wc *workspaceRequestContext) {
	isWS := ws != nil && wc != nil
	rels, err := s.svc.ListReleases(r.Context(), z)
	if err != nil {
		msg := err.Error()
		if isWS {
			msg = "cannot list workspace releases"
		}
		writeJSONError(w, http.StatusInternalServerError, msg)
		return
	}
	detail := detailResourceID(r, "releases")
	if detail != "" {
		rel, ok := rels[detail]
		if !ok || isWS && rel.WorkspaceID != ws.ID || r.URL.Query().Has("retrospective") {
			writeJSONError(w, http.StatusNotFound, "release not found")
			return
		}
	}
	summary := detail == "" && r.URL.Query().Get("view") == "summary"
	board := summary && r.URL.Query().Get("board") == "1"
	compact := summary && !board
	relIDs := make([]string, 0, len(rels))
	for id, rel := range rels {
		if isWS && rel.WorkspaceID != ws.ID || detail != "" && id != detail {
			continue
		}
		relIDs = append(relIDs, id)
	}
	slices.Sort(relIDs)
	// Return before the regular list path reconciles running scripts or inspects CI.
	if r.URL.Query().Has("retrospective") {
		id := r.URL.Query().Get("retrospective")
		rel, ok := rels[id]
		if !ok || z != zone.Secure || rel.Zone != z || isWS && rel.WorkspaceID != ws.ID {
			writeJSONError(w, http.StatusNotFound, "release not found")
			return
		}
		writeNoStoreJSON(w, http.StatusOK, s.svc.InspectReleaseRetrospective(r.Context(), rel, rels))
		return
	}
	for _, id := range relIDs {
		rel := rels[id]
		if !rel.State.CanUpdateMilestones() {
			continue
		}
		hasRunningScript := false
		for _, m := range rel.TestSchedule {
			if strings.TrimSpace(m.Script) != "" && m.Status == delivery.MilestoneRunning {
				hasRunningScript = true
				break
			}
		}
		if !hasRunningScript {
			continue
		}
		if updated, count, rErr := s.svc.ReconcileReleaseScriptReceipts(r.Context(), id); rErr == nil && count > 0 {
			rels[id] = updated
		}
	}
	issues, issErr := s.svc.ListIssues(r.Context(), z)
	if issErr != nil && isWS {
		writeJSONError(w, http.StatusInternalServerError, "cannot read issues")
		return
	}
	var feedbacks []delivery.Feedback
	if !compact {
		feedbacks, _ = s.svc.ListFeedback(r.Context(), z)
	}
	var resolved map[string]delivery.VerifiedDecision
	if z == zone.Secure {
		var decErr error
		resolved, decErr = s.svc.AllResolvedDecisions(r.Context())
		if decErr != nil && isWS {
			writeJSONError(w, http.StatusInternalServerError, "cannot read decisions")
			return
		}
	}

	origins := s.svc.ConnectorProviderOrigins(z)
	var allSeats map[string]archetype.Seat
	if !compact {
		allSeats, _ = s.svc.ListSeats(r.Context(), z)
	}
	releasedCases := make(map[string]bool)
	for _, rel := range rels {
		if rel.State == delivery.ReleaseReleased {
			for _, cid := range rel.IncludedCases {
				releasedCases[cid] = true
			}
		}
	}

	visibleCases := make(map[string]bool)
	loadedCases := make(map[string]*caseflow.Case)
	caseLinksByID := make(map[string][]delivery.ExternalLink)
	caseList := make([]releaseCaseSummary, 0)
	var caseIDs []string
	var cErr error
	if compact {
		// Only PR evaluation and back-merge progress need case data on the dashboard.
		for _, id := range relIDs {
			rel := rels[id]
			caseIDs = append(caseIDs, rel.IncludedCases...)
			if rel.BackMergeCaseID != "" {
				caseIDs = append(caseIDs, rel.BackMergeCaseID)
			}
		}
		slices.Sort(caseIDs)
		caseIDs = slices.Compact(caseIDs)
	} else {
		caseIDs, cErr = s.store.ListCases(r.Context())
	}
	if cErr != nil && isWS {
		writeJSONError(w, http.StatusInternalServerError, "cannot read workspace cases")
		return
	}
	if cErr == nil {
		issueIndex := indexCaseIssues(issues)
		for _, cid := range caseIDs {
			c, lErr := s.svc.LoadCase(r.Context(), cid)
			if lErr != nil || c == nil || c.IsDismissedProposal() || (z == zone.Open && c.Zone != zone.Open) {
				continue
			}
			if isWS && c.WorkspaceID != ws.ID {
				continue
			}
			visibleCases[c.ID] = true
			loadedCases[c.ID] = c
			if compact || c.BackMerge != nil {
				continue
			}
			cLinks := s.svc.ResolveCaseExternalLinks(c, issueIndex.forCase(c), origins, z)
			caseLinksByID[c.ID] = cLinks
			repoID := ""
			if c.AssignedSeat != "" {
				if st, ok := allSeats[c.AssignedSeat]; ok {
					repoID = strings.TrimSpace(st.RepoID)
					if repoID == "" && strings.TrimSpace(st.Folder) != "" {
						repoID = filepath.Base(strings.TrimSpace(st.Folder))
					}
				}
			}
			arch := s.svc.GetCaseArchive(c.ID, z, c.Zone)
			caseList = append(caseList, releaseCaseSummary{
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

	pendingDeployDecs := s.pendingDeployDecisionIDs(r.Context(), z)
	var pubByRel map[string][]delivery.PublishedDocReceipt
	if !compact {
		pubByRel, _ = s.svc.ListReleasePublishedDocs(r.Context(), z)
	}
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

	existingArtifacts := map[string]bool{}
	if !compact && isWS && s.svc.Artifacts() != nil {
		if list, aErr := s.svc.Artifacts().ListVisible(r.Context(), z); aErr == nil {
			for _, rec := range list {
				existingArtifacts[rec.ArtifactURI] = true
			}
		}
	}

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
		relArch := relArchiveByID[id]
		if rel.State.CanDeploy() {
			// The async refresh worker owns reconciliation. Cached reports
			// are for display only and may already be stale.
			rel.TestSchedule = slices.Clone(rel.TestSchedule)
			if asyncMode && !forceRefresh {
				rel.ProjectCIMilestones(ciRep)
				if releaseHasActiveCITests(rel) {
					s.watchReleaseTests(rel.ReleaseID)
				}
			} else {
				s.reconcileReleaseCIAndPromote(r.Context(), &rel, ciRep, z)
			}
		} else if !compact && isWS && !relArch.Archived && rel.State == delivery.ReleaseReleased && ciRep == nil {
			needsArtifactBackfill := slices.ContainsFunc(rel.TestSchedule, func(m delivery.TestMilestone) bool {
				return m.Workflow != "" && strings.TrimSpace(m.PublishArtifact) != "" &&
					!existingArtifacts["releases/"+rel.ReleaseID+"/"+m.MilestoneID] &&
					s.markArtifactBackfillAttempted(rel.ReleaseID, m.MilestoneID)
			})
			if needsArtifactBackfill {
				ciRep, _ = s.svc.InspectCommitCI(r.Context(), rel, rel.Deployment.CandidateSHA, z)
			}
		}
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
		if !compact && z == zone.Secure && len(resolved) > 0 && !(relArch.Archived && !rel.State.CanDeploy()) {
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
		evaluatedAt := time.Now()
		var readiness delivery.ReadinessReport
		var stageReadiness map[string]delivery.ReadinessReport
		if relArch.Archived && !rel.State.CanDeploy() {
			readiness = rel.CheckReadiness(issues, nil, evaluatedAt)
		} else {
			effectiveIssues := s.svc.EffectiveIssuesForReadiness(r.Context(), rel, issues)
			readiness = rel.CheckReadiness(effectiveIssues, resolved, evaluatedAt)
			stageReadiness = s.computeStageReadiness(rel, effectiveIssues, resolved, evaluatedAt)
		}
		if msg := extSnap.TagBlocker; msg != "" && rel.State.CanDeploy() && z == zone.Secure && extSnap.Fingerprint == releaseExternalFingerprint(rel, relArch.Archived) {
			readiness.Ready = false
			readiness.Blockers = append(readiness.Blockers, msg)
			for id, rep := range stageReadiness {
				p, ok := s.svc.GetProject(id, z)
				if ok && p.DefaultEnvironment == delivery.EnvProduction && rel.StageStates[id] != delivery.ReleaseReleased {
					rep.Ready = false
					rep.Blockers = append(rep.Blockers, msg)
					stageReadiness[id] = rep
				}
			}
		}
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
			postDeployVer = delivery.EvaluatePostDeployVerification(rel, "", goRep, canRep, evaluatedAt)
		}
		predGap := extSnap.PredecessorGap
		var bm *caseflow.BackMergeProgress
		if rel.BackMergeDisabled() {
			bm = &caseflow.BackMergeProgress{Status: "skipped", Reason: rel.BackMergePolicy.Reason}
		} else if bc := loadedCases[rel.BackMergeCaseID]; bc != nil && bc.WorkspaceID == rel.WorkspaceID && bc.Zone == rel.Zone {
			bm = bc.BackMerge
		} else if rel.State == delivery.ReleaseReleased && (rel.EffectiveReleaseBranch() == "" || rel.EffectiveBaseBranch() == rel.EffectiveReleaseBranch()) {
			bm = &caseflow.BackMergeProgress{Status: "skipped", Reason: "전용 릴리즈 브랜치 없음"}
		} else if rel.BackMergeCaseID != "" {
			bm = &caseflow.BackMergeProgress{Status: "pending", Reason: "백머지 케이스 복구 대기"}
		}
		var upstreams map[string]string
		if r.URL.Query().Get("dashboard") == "1" {
			upstreams = make(map[string]string)
			for stage := range rel.StageUpstreams {
				if upstream, blocked := rel.BlockingUpstream(stage); blocked {
					upstreams[stage] = upstream
				}
			}
		}
		// Active board rows render reports and actions inline. Only compact
		// dashboards and archived board entries can defer those to detail.
		if compact || (board && relArch.Archived) {
			rel.BackMergeRuns, rel.TestPlanReview = nil, nil
			row := releaseView{
				Release: rel, Readiness: readiness, StageReadiness: stageReadiness,
				BlockingUpstreams: upstreams, BackMerge: bm,
				Archived: relArch.Archived, ArchivedAt: relArch.ArchivedAt,
				DeployApprovalRequested: isDeployApprovalRequested(rel, pendingDeployDecs, resolved),
				DeployApprovalApproved:  isDeployApprovalApproved(rel, resolved),
			}
			if board {
				row.VerificationRuns = s.svc.VerificationRuns(r.Context(), rel)
				row.ApprovedWaiveDecisions = approvedWaives
				row.ExternalLinks = rLinks
			} else {
				row.Release.TestDispatches = nil
				row.Release.TestSchedule = make([]delivery.TestMilestone, 0, len(rel.TestSchedule))
				for _, m := range rel.TestSchedule {
					row.Release.TestSchedule = append(row.Release.TestSchedule, delivery.TestMilestone{MilestoneID: m.MilestoneID, Title: m.Title, Status: m.Status})
				}
			}
			out = append(out, row)
			continue
		}
		out = append(out, releaseView{
			VerificationRuns:  s.svc.VerificationRuns(r.Context(), rel),
			Soak:              app.ReleaseSoak(z, rel),
			BlockingUpstreams: upstreams,
			BackMerge:         bm, MergePreview: s.releaseMergePreview(rel),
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
			PredecessorGap:          predGap,
		})
	}

	visibleRelMap := make(map[string]delivery.Release, len(relIDs))
	for _, id := range relIDs {
		visibleRelMap[id] = rels[id]
	}
	unmergedWarnings := s.detectUnmergedBackMergeWarningsForScope(z, visibleRelMap, loadedCases)

	if compact {
		writeReleaseJSON(w, r, map[string]any{
			"zone": z, "releases": out, "external_refreshing": extRefreshing, "unmerged_backmerge_warnings": unmergedWarnings,
		})
		return
	}
	fbByID := make(map[string]delivery.Feedback, len(feedbacks))
	for _, fb := range feedbacks {
		fbByID[fb.FeedbackID] = fb
	}

	issIDs := make([]string, 0, len(issues))
	for id := range issues {
		issIDs = append(issIDs, id)
	}
	slices.Sort(issIDs)
	visibleIssues := make(map[string]bool, len(issIDs))
	issViews := make([]releaseIssueView, 0, len(issIDs))
	for _, id := range issIDs {
		issue := issues[id]
		if isWS && !visibleCases[issue.ActiveCaseID] && !s.svc.IssueBelongsToWorkspace(issue, *ws) {
			continue
		}
		proj, ok := delivery.ProjectIssueForZone(issue, z, visibleCases, visibleRels, nil)
		if !ok {
			continue
		}
		if issArch := s.svc.GetIssueArchive(proj.IssueID, z, proj.Zone); issArch.Archived {
			proj.Archived = true
			proj.ArchivedAt = issArch.ArchivedAt
		}
		if board {
			// Traceability uses labels and links, never issue discussion history.
			proj.Body, proj.Comments, proj.ResolutionNote = "", nil, ""
		}
		visibleIssues[proj.IssueID] = true
		issViews = append(issViews, releaseIssueView{
			Issue:         proj,
			Tainted:       proj.IsTainted(fbByID),
			ExternalLinks: delivery.ResolveExternalLinks(proj.ExternalRef, proj.ExternalURL, proj.ExternalPRRefs, proj.ExternalPRURLs, origins),
		})
	}

	fbViews := make([]releaseFeedbackView, 0, len(feedbacks))
	for _, fb := range feedbacks {
		if isWS && (fb.LinkedIssueID == "" || !visibleIssues[fb.LinkedIssueID]) {
			continue
		}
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
		fbViews = append(fbViews, releaseFeedbackView{
			Feedback:      fb,
			Tainted:       fb.IsTainted(),
			ExternalLinks: delivery.ResolveExternalLinks(fb.ExternalRef, fb.ExternalURL, nil, nil, origins),
		})
	}

	now := time.Now()
	repo := strings.TrimSpace(r.URL.Query().Get("repo_id"))
	if repo == "" && isWS && len(ws.Repositories) > 0 {
		repo = ws.Repositories[0]
	}
	baseID := "REL-" + now.Format("2006.01.02")
	next, byRepo := releaseSuggestions(visibleRelMap, repo, baseID)

	var suggestedBase *app.SuggestedBaseBranch
	if !summary && !asyncMode && !extRefreshing && len(out) > 0 {
		firstRel := out[0].Release
		suggestedBase = s.svc.SuggestReleaseBaseBranch(r.Context(), z, firstRel.TargetRepoID, firstRel.Deployment.Connector, firstRel.EffectiveBaseBranch())
	}

	resp := map[string]any{
		"zone":                        z,
		"releases":                    out,
		"issues":                      issViews,
		"feedbacks":                   fbViews,
		"cases":                       caseList,
		"today":                       now.Format("2006-01-02"),
		"next_release_id":             next.ID,
		"next_version":                next.Version,
		"release_suggestions":         byRepo,
		"empty_release_suggestion":    nextReleaseSuggestion(nil, baseID),
		"has_connector_ci":            s.svc.HasLatestWorkflowConnectors(z),
		"external_refreshing":         extRefreshing,
		"suggested_base_branch":       suggestedBase,
		"unmerged_backmerge_warnings": unmergedWarnings,
	}

	verificationSeats := func(scope string, workspaces []workspace.Workspace) []map[string]any {
		var result []map[string]any
		zones := []zone.Zone{z}
		if !isWS && z == zone.Secure {
			zones = append(zones, zone.Open)
		}
		for _, seatZone := range zones {
			eligible, err := s.svc.VerificationSeats(r.Context(), seatZone, scope, allSeats)
			if err != nil {
				continue
			}
			ids := make([]string, 0, len(eligible))
			for id := range eligible {
				ids = append(ids, id)
			}
			slices.Sort(ids)
			for _, id := range ids {
				var memberships []string
				for _, w := range workspaces {
					if slices.Contains(w.Seats, id) {
						memberships = append(memberships, w.ID)
					}
				}
				result = append(result, map[string]any{"seat_id": id, "zone": seatZone, "workspace_ids": memberships})
			}
		}
		return result
	}
	if isWS {
		profiles := slices.DeleteFunc(s.svc.ListProjects(z), func(p delivery.Project) bool { return p.WorkspaceID != ws.ID })
		targets := slices.DeleteFunc(slices.Clone(profiles), func(p delivery.Project) bool { return !slices.Contains(ws.Repositories, p.RepoID) })
		wsConns := s.svc.WorkspaceConnectors(*ws, z)
		wsSeats := map[string]archetype.Seat{}
		wsSeatIDs := make([]string, 0, len(ws.Seats))
		for _, sid := range ws.Seats {
			if st, ok := allSeats[sid]; ok {
				wsSeats[sid] = st
				wsSeatIDs = append(wsSeatIDs, sid)
			}
		}
		slices.Sort(wsSeatIDs)
		repoHeads, planners := s.buildRepoReleaseDefaults(r.Context(), z, ws.Repositories, wsConns, wsSeats)
		for _, p := range profiles {
			if p.DefaultPlannerSeat != "" && p.Zone == z {
				planners[p.RepoID] = p.DefaultPlannerSeat
			}
		}
		wsList := []workspace.Workspace{*ws}
		resp["projects"] = profiles
		resp["connectors"] = wsConns
		if !board {
			resp["workspaces"] = wsList
			resp["workspace_contexts"] = workspaceContexts(wsList, z)
			resp["target_projects"] = targetProjectMap(wsList, z)
			resp["release_targets"] = s.releaseTargetDefaults(r.Context(), targets, rels, z)
			resp["verification_workspace_id"] = ws.ID
			resp["verification_seats"] = verificationSeats(ws.ID, wsList)
		}
		resp["seat_ids"] = wsSeatIDs
		resp["seat_names"] = seatDisplayNames(wsSeats, wsSeatIDs)
		resp["release_planners"] = planners
		resp["repo_heads"] = repoHeads
		resp["can_rollback_workspace_release"] = wc.isAdmin() && wc.isSecure()
		resp["can_manage_workspace_targets"] = wc.isAdmin() && wc.isSecure()
		resp["can_operate_workspace_release"] = wc.canOperate() && wc.isSecure()
		resp["can_plan_workspace_release"] = wc.canOperate() && wc.isSecure() && len(profiles) > 0
		writeReleaseJSON(w, r, resp)
		return
	}

	repoHeads, planners := s.buildRepoReleaseDefaults(r.Context(), z, s.svc.ConfiguredRepoIDs(z), zoneConns, allSeats)
	seatIDs := make([]string, 0, len(allSeats))
	if z == zone.Secure {
		for sid := range allSeats {
			seatIDs = append(seatIDs, sid)
		}
		slices.Sort(seatIDs)
	}
	projects := s.svc.ListProjects(z)
	allWS := s.svc.Workspaces()
	resp["connectors"] = zoneConns
	resp["projects"] = projects
	if !board {
		resp["release_targets"] = s.releaseTargetDefaults(r.Context(), projects, rels, z)
		resp["workspaces"] = allWS
		resp["workspace_contexts"] = workspaceContexts(allWS, z)
		resp["target_projects"] = targetProjectMap(allWS, z)
		resp["verification_seats"] = verificationSeats("", allWS)
	}
	resp["seat_ids"] = seatIDs
	resp["seat_names"] = seatDisplayNames(allSeats, seatIDs)
	resp["release_planners"] = planners
	resp["repo_heads"] = repoHeads
	writeReleaseJSON(w, r, resp)
}
