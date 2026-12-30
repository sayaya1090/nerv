package web

import (
	"context"
	"errors"
	"fmt"
	"log"
	"net/http"
	"strings"
	"time"

	"github.com/sayaya1090/nerv/internal/app"
	"github.com/sayaya1090/nerv/internal/core/delivery"
	"github.com/sayaya1090/nerv/internal/core/zone"
)

func (s *Server) handleMergePredecessorRelease(w http.ResponseWriter, r *http.Request) {
	if s.authenticate(r) != privSecureManager {
		writeJSONError(w, http.StatusForbidden, "manager privilege required")
		return
	}
	releaseID := strings.TrimSpace(r.PathValue("releaseID"))
	if releaseID == "" {
		writeJSONError(w, http.StatusBadRequest, "missing releaseID")
		return
	}
	var req struct {
		PredecessorReleaseID string `json:"predecessor_release_id,omitempty"`
	}
	if err := decodeOptionalJSONBody(w, r, &req); err != nil {
		writeJSONDecodeError(w, err)
		return
	}
	res, err := s.svc.MergePredecessorReleaseInto(r.Context(), releaseID, strings.TrimSpace(req.PredecessorReleaseID))
	if err != nil {
		status := http.StatusBadRequest
		if strings.Contains(err.Error(), "not found") {
			status = http.StatusNotFound
		}
		writeJSONError(w, status, err.Error())
		return
	}
	s.invalidateReleaseExternalCache(releaseID)
	s.broadcastSSE(zone.Secure)
	s.NotifyZone(zone.Secure)
	writeNoStoreJSON(w, http.StatusOK, res)
}

func (s *Server) makeReleaseProgressNotifier() func(app.ReleaseProgressEvent) {
	return func(ev app.ReleaseProgressEvent) {
		s.notifyOperationProgress(ev.Zone, ev.WorkspaceID, "merge_release_prs", ev.ReleaseID, ev.Current, ev.Total, ev.Label)
		if ev.Zone == zone.Open {
			s.notifyOperationProgress(zone.Secure, ev.WorkspaceID, "merge_release_prs", ev.ReleaseID, ev.Current, ev.Total, ev.Label)
		}
	}
}

func (s *Server) makeReleaseConflictResolver(mergeMethod delivery.PRMergeMethod, actorID string) func(ctx context.Context, releaseID string, pr delivery.ReleasePRStatus) app.ConflictResolvingPR {
	return func(ctx context.Context, releaseID string, pr delivery.ReleasePRStatus) app.ConflictResolvingPR {
		out := app.ConflictResolvingPR{
			CaseID: pr.CaseID,
			Repo:   pr.Repo,
			Number: pr.Number,
			URL:    pr.URL,
		}
		targetReleaseID := strings.TrimSpace(pr.ReleaseID)
		if targetReleaseID == "" {
			targetReleaseID = strings.TrimSpace(releaseID)
		}
		if pr.Kind.IsReleaseBranchPR() {
			res, cLoaded, err := s.svc.ResolveReleaseBranchPRConflict(ctx, targetReleaseID, pr)
			if err != nil {
				out.Status = app.ConflictResolveFailed
				out.Message = err.Error()
				return out
			}
			out.CaseID = res.CaseID
			out.HeadBranch = res.HeadBranch
			out.BaseBranch = res.BaseBranch
			out.ConflictedFiles = res.ConflictedFiles
			out.SeatID = res.SeatID
			remergeKind := app.RemergeKindBackMerge
			if pr.Kind == delivery.ReleasePRKindForwardMerge {
				remergeKind = app.RemergeKindForwardMerge
			}
			pendingSpec := app.PendingReleaseRemerge{
				Kind:        remergeKind,
				ReleaseID:   targetReleaseID,
				Connector:   pr.Connector,
				PRNumber:    pr.Number,
				HeadBranch:  res.HeadBranch,
				BaseBranch:  res.BaseBranch,
				MergeMethod: delivery.PRMergeMethodMerge,
				ActorID:     actorID,
			}
			if res.Status == string(app.ConflictResolveRecheck) {
				out.Status = app.ConflictResolveRecheck
				return out
			}
			if res.Status == string(app.ConflictResolveAutoMerged) {
				retryRes := s.svc.RetryReleaseBranchPRMerge(ctx, pendingSpec)
				s.invalidateReleaseExternalCache(targetReleaseID)
				if retryRes.Merged {
					out.Status = app.ConflictResolveAutoMerged
					out.Message = res.Message
					return out
				}
				out.Status = app.ConflictResolveFailed
				out.Message = retryRes.Error
				if out.Message == "" {
					out.Message = "자동 병합 푸시 후 PR 머지에 실패했습니다"
				}
				return out
			}
			if !s.svc.HasInvestigationEngine() || s.bgCtx == nil || s.bgCtx.Err() != nil {
				out.Status = app.ConflictResolveFailed
				out.Message = "충돌 해소를 위임할 실행 엔진이 비활성 상태입니다"
				return out
			}
			if cLoaded == nil {
				out.Status = app.ConflictResolveFailed
				out.Message = fmt.Sprintf("백머지 충돌 해소 케이스 %q를 준비할 수 없습니다", res.CaseID)
				return out
			}
			s.svc.RegisterPendingReleaseRemergeSpec(cLoaded.ID, pendingSpec)
			solveReq := app.AutonomousSolveRequest{
				CaseID:             cLoaded.ID,
				SeatID:             strings.TrimSpace(res.SeatID),
				TargetBranch:       strings.TrimSpace(res.BaseBranch),
				Prompt:             res.SolvePrompt,
				ConflictHeadBranch: res.HeadBranch,
				ConflictBaseBranch: res.BaseBranch,
			}
			requestID, queued, _, accepted := s.enqueueOrDispatchSolve(cLoaded, solveReq)
			if !accepted {
				out.Status = app.ConflictResolveFailed
				out.Message = "해당 백머지 충돌 해소 케이스에서 이미 에이전트 작업이 실행 중이거나 대기열에 등록되어 있습니다"
				return out
			}
			out.Status = app.ConflictResolveDelegated
			out.RequestID = requestID
			out.Queued = queued
			out.Message = res.Message
			return out
		}
		res, err := s.svc.ResolveIncludedPRConflict(ctx, targetReleaseID, pr)
		if err != nil {
			out.Status = app.ConflictResolveFailed
			out.Message = err.Error()
			return out
		}
		out.HeadBranch = res.HeadBranch
		out.BaseBranch = res.BaseBranch
		out.ConflictedFiles = res.ConflictedFiles
		out.SeatID = res.SeatID
		if res.Status == string(app.ConflictResolveAutoMerged) {
			s.invalidateReleaseExternalCacheForCase(pr.CaseID)
			out.Status = app.ConflictResolveAutoMerged
			out.Message = res.Message
			return out
		}
		if !s.svc.HasInvestigationEngine() || s.bgCtx == nil || s.bgCtx.Err() != nil {
			out.Status = app.ConflictResolveFailed
			out.Message = "충돌 해소를 위임할 실행 엔진이 비활성 상태입니다"
			return out
		}
		cLoaded, lErr := s.svc.LoadCase(ctx, pr.CaseID)
		if lErr != nil || cLoaded == nil {
			out.Status = app.ConflictResolveFailed
			out.Message = fmt.Sprintf("케이스 %q를 찾을 수 없습니다", pr.CaseID)
			return out
		}
		s.svc.RegisterPendingReleaseRemerge(pr.CaseID, targetReleaseID, mergeMethod, actorID)
		solveReq := app.AutonomousSolveRequest{
			CaseID:             pr.CaseID,
			SeatID:             strings.TrimSpace(res.SeatID),
			TargetBranch:       strings.TrimSpace(res.BaseBranch),
			Prompt:             res.SolvePrompt,
			ConflictHeadBranch: res.HeadBranch,
			ConflictBaseBranch: res.BaseBranch,
		}
		requestID, queued, _, accepted := s.enqueueOrDispatchSolve(cLoaded, solveReq)
		if !accepted {
			out.Status = app.ConflictResolveFailed
			out.Message = "해당 케이스에서 이미 에이전트 작업이 실행 중이거나 대기열에 등록되어 있습니다"
			return out
		}
		out.Status = app.ConflictResolveDelegated
		out.RequestID = requestID
		out.Queued = queued
		out.Message = res.Message
		return out
	}
}

func (s *Server) runPostConflictAutoRemerge(ctx context.Context, pending app.PendingReleaseRemerge) {
	if ctx == nil || ctx.Err() != nil || strings.TrimSpace(pending.ReleaseID) == "" {
		return
	}
	switch pending.Kind {
	case app.RemergeKindBackMerge, app.RemergeKindForwardMerge:
		bm := s.svc.RetryReleaseBranchPRMerge(ctx, pending)
		if bm.Merged {
			s.invalidateReleaseExternalCache(pending.ReleaseID)
		}
		s.broadcastSSE(zone.Secure)
		return
	}
	am := s.svc.AutoMergeReleasePRsWithOptions(ctx, pending.ReleaseID, pending.MergeMethod, pending.ActorID, app.AutoMergeOptions{
		OnProgress:        s.makeReleaseProgressNotifier(),
		OnConflictResolve: s.makeReleaseConflictResolver(pending.MergeMethod, pending.ActorID),
	})
	if am.MergedCount > 0 {
		s.invalidateReleaseExternalCache(pending.ReleaseID)
		if len(am.ConflictResolving) == 0 {
			_ = s.svc.StartReleaseTests(ctx, pending.ReleaseID, false)
		}
	}
	s.broadcastSSE(zone.Secure)
}

func (s *Server) handleBackMergeRetry(w http.ResponseWriter, r *http.Request) {
	s.handleBackMergeAction(w, r, false)
}

func (s *Server) handleBackMergeObserve(w http.ResponseWriter, r *http.Request) {
	s.handleBackMergeAction(w, r, true)
}

func (s *Server) handleBackMergeAction(w http.ResponseWriter, r *http.Request, observe bool) {
	if s.authenticate(r) != privSecureManager {
		writeJSONError(w, 403, "manager privilege required")
		return
	}
	var req struct {
		Intent    string `json:"intent"`
		Candidate string `json:"candidate_sha"`
		Attempt   *int   `json:"attempt"`
	}
	if !decodeRequiredJSONBody(w, r, &req) {
		return
	}
	if req.Attempt == nil {
		writeJSONError(w, 400, "missing attempt")
		return
	}
	action := s.svc.RetryBackMerge
	if observe {
		action = s.svc.ObserveBackMerge
	}
	gate, err := action(r.Context(), r.PathValue("releaseID"), r.Header.Get("X-Nerv-Workspace"), req.Intent, req.Candidate, *req.Attempt, s.webActorID(r))
	if errors.Is(err, app.ErrBackMergeCooldown) {
		w.Header().Set("Retry-After", fmt.Sprint(max(1, gate.ObserveAfter-time.Now().Unix())))
		writeJSONError(w, http.StatusTooManyRequests, err.Error())
		return
	}
	if err != nil {
		writeJSONError(w, http.StatusConflict, err.Error())
		return
	}
	s.invalidateReleaseExternalCache(r.PathValue("releaseID"))
	writeNoStoreJSON(w, http.StatusOK, gate)
}

func (s *Server) handleRecoverCheckpoints(w http.ResponseWriter, r *http.Request) {
	if s.authenticate(r) != privSecureManager {
		writeJSONError(w, 403, "manager privilege required")
		return
	}
	var req app.CheckpointBundleRequest
	if !decodeRequiredJSONBody(w, r, &req) {
		return
	}
	id := r.PathValue("releaseID")
	pr, err := s.svc.RecoverCheckpointBundle(r.Context(), id, req)
	s.invalidateReleaseExternalCache(id)
	if err != nil {
		writeJSONError(w, http.StatusConflict, err.Error())
		return
	}
	s.broadcastSSE(zone.Secure)
	writeNoStoreJSON(w, http.StatusOK, pr)
}

func (s *Server) handleMergeReleasePRs(w http.ResponseWriter, r *http.Request) {
	releaseID := strings.TrimSpace(r.PathValue("releaseID"))
	if releaseID == "" {
		writeJSONError(w, http.StatusBadRequest, "missing releaseID")
		return
	}
	var req struct {
		Repo                 string                 `json:"repo,omitempty"`
		PRNumber             int                    `json:"pr_number,omitempty"`
		MergeMethod          delivery.PRMergeMethod `json:"merge_method,omitempty"`
		ExpectedHeadSHA      string                 `json:"expected_head_sha,omitempty"`
		ExpectedHeadSHAs     map[string]string      `json:"expected_head_shas,omitempty"`
		AutoResolveConflicts *bool                  `json:"auto_resolve_conflicts,omitempty"`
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
		Repo:                 req.Repo,
		PRNumber:             req.PRNumber,
		MergeMethod:          req.MergeMethod,
		ExpectedHeadSHA:      req.ExpectedHeadSHA,
		ExpectedHeadSHAs:     req.ExpectedHeadSHAs,
		AutoResolveConflicts: req.AutoResolveConflicts,
		ActorID:              actorID,
		OnProgress:           s.makeReleaseProgressNotifier(),
		OnConflictResolve:    s.makeReleaseConflictResolver(req.MergeMethod, actorID),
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

func (s *Server) watchBackMerges() {
	timer := time.NewTimer(5 * time.Second)
	defer timer.Stop()
	var nextFull time.Time
	for {
		select {
		case <-s.bgCtx.Done():
			return
		case <-timer.C:
			full := !time.Now().Before(nextFull)
			reconcile := s.svc.PollBackMergeActions
			if full {
				reconcile = s.svc.ReconcileBackMerges
				nextFull = time.Now().Add(time.Minute)
			}
			timer.Reset(15 * time.Second)
			ctx, cancel := context.WithTimeout(s.bgCtx, 50*time.Second)
			if err := reconcile(ctx); err != nil && ctx.Err() == nil {
				log.Printf("back-merge reconciliation: %v", err)
			}
			cancel()
		}
	}
}

// Preview refreshes can take longer than an Actions polling interval.
func (s *Server) watchMergePreviews() {
	timer := time.NewTimer(5 * time.Second)
	defer timer.Stop()
	for {
		select {
		case <-s.bgCtx.Done():
			return
		case <-timer.C:
			ctx, cancel := context.WithTimeout(s.bgCtx, 50*time.Second)
			s.refreshMergePreviews(ctx)
			cancel()
			timer.Reset(time.Minute)
		}
	}
}
