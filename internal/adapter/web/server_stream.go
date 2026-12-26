package web

import (
	"context"
	"encoding/json"
	"github.com/sayaya1090/nerv/internal/core/delivery"
	"github.com/sayaya1090/nerv/internal/core/ledger"
	"github.com/sayaya1090/nerv/internal/core/pact"
	"github.com/sayaya1090/nerv/internal/core/zone"
	"strings"
	"time"
)

func releaseHasActiveCITests(rel delivery.Release) bool {
	if !rel.State.CanDeploy() {
		return false
	}
	cleanSHA := strings.TrimSpace(rel.Deployment.CandidateSHA)
	for _, m := range rel.TestSchedule {
		if strings.TrimSpace(m.Script) != "" && m.Status == delivery.MilestoneRunning {
			return true
		}
		if m.Workflow == "" {
			continue
		}
		if m.Status == delivery.MilestoneRunning {
			return true
		}
		if m.StageID != "" && rel.StageBlockedByUpstream(m.StageID) {
			continue
		}
		if m.Status == delivery.MilestonePending {
			if d, ok := rel.TestDispatchFor(m.StageID, m.Workflow); ok && (d.State == "accepted" || d.State == "sending" || d.State == "observed") && strings.EqualFold(strings.TrimSpace(d.CandidateSHA), cleanSHA) {
				return true
			}
		}
		// Keep watching unblocked observe-mode workflows while pending or failed so manual
		// GitHub Actions re-runs (attempt 2+) are observed automatically without manual refresh.
		if m.Trigger == delivery.TriggerObserve && cleanSHA != "" && (m.Status == delivery.MilestonePending || m.Status == delivery.MilestoneFailed) {
			if d, ok := rel.TestDispatchFor(m.StageID, m.Workflow); !ok || strings.EqualFold(strings.TrimSpace(d.CandidateSHA), cleanSHA) {
				return true
			}
		}
	}
	return false
}

func (s *Server) hasPromotableNonProdStage(rel delivery.Release) bool {
	if !rel.State.CanDeploy() || s.svc == nil {
		return false
	}
	stages := rel.TargetIDs
	if len(stages) == 0 && strings.TrimSpace(rel.ProjectID) != "" {
		stages = []string{strings.TrimSpace(rel.ProjectID)}
	}
	for _, stID := range stages {
		if rel.StageStates != nil && rel.StageStates[stID] == delivery.ReleaseReleased {
			continue
		}
		stageEnv := rel.Deployment.Environment
		if proj, ok := s.svc.GetProject(stID, rel.Zone); ok && proj.DefaultEnvironment != "" {
			stageEnv = proj.DefaultEnvironment
		}
		if stageEnv == delivery.EnvProduction {
			if strings.TrimSpace(rel.Deployment.CandidateSHA) == "" && len(rel.Deployment.Candidates) == 0 {
				continue
			}
		}
		if rel.StageBlockedByUpstream(stID) {
			continue
		}
		allOK := true
		for _, m := range rel.TestSchedule {
			if m.StageID != "" && m.StageID != stID {
				continue
			}
			if m.Status != delivery.MilestonePassed && m.Status != delivery.MilestoneWaived {
				allOK = false
				break
			}
		}
		if allOK {
			return true
		}
	}
	return false
}

func releaseHasFailedMilestone(rel delivery.Release) bool {
	for _, m := range rel.TestSchedule {
		if m.Status == delivery.MilestoneFailed {
			return true
		}
	}
	return false
}

func (s *Server) reconcileFailedReleaseMilestones(ctx context.Context, rel delivery.Release, ciRep *delivery.ReleaseCIReport) int {
	if s == nil || s.svc == nil || !rel.State.CanDeploy() || !releaseHasFailedMilestone(rel) {
		return 0
	}
	created, err := s.svc.AutoRequestReleaseFailureTriage(ctx, rel.ReleaseID, ciRep)
	if err != nil || created <= 0 {
		return 0
	}
	s.broadcastSSE(zone.Secure)
	if rel.Zone == zone.Open {
		s.broadcastSSE(zone.Open)
	}
	return created
}

// reconcileReleaseCIAndPromote projects fresh CI results onto rel, triggers non-prod
// auto-promotion if all stage milestones are now satisfied (unblocking downstream stages),
// idempotently queues release_failure_triage cards when any CI milestone fails,
// and ensures the background CI watcher is running whenever active/re-runnable CI gates exist.
func (s *Server) reconcileReleaseCIAndPromote(ctx context.Context, rel *delivery.Release, ciRep *delivery.ReleaseCIReport, z zone.Zone) {
	if rel == nil || !rel.State.CanDeploy() {
		return
	}
	rel.ProjectCIMilestones(ciRep)
	if ciRep != nil && ciRep.Error == "" {
		s.reconcileFailedReleaseMilestones(ctx, *rel, ciRep)
	}
	if ciRep != nil && ciRep.Error == "" && s.hasPromotableNonProdStage(*rel) {
		prevDecID := rel.Deployment.DeployDecisionID
		if promotedRel, promoted, pErr := s.svc.AutoPromoteNonProdStages(ctx, rel.ReleaseID, ciRep); pErr == nil && (len(promoted) > 0 || promotedRel.Deployment.DeployDecisionID != prevDecID) {
			*rel = promotedRel
			rel.ProjectCIMilestones(ciRep)
			s.updateReleaseExternalCIReport(rel.ReleaseID, ciRep)
			s.notifyReleaseCI(z)
		}
	}
	if releaseHasActiveCITests(*rel) {
		s.watchReleaseTests(rel.ReleaseID)
	}
}

func releaseCIMilestoneSignature(rel delivery.Release) string {
	var b strings.Builder
	for _, m := range rel.TestSchedule {
		if m.Workflow == "" && strings.TrimSpace(m.Script) == "" {
			continue
		}
		b.WriteString(m.MilestoneID)
		b.WriteByte(':')
		b.WriteString(string(m.Status))
		b.WriteByte(':')
		b.WriteString(m.ArtifactURI)
		b.WriteByte(';')
	}
	return b.String()
}

// watchReleaseTests polls GitHub/GitLab CI status in the background while a
// release has dispatched or running CI milestones, pushing SSE updates whenever
// any milestone transitions (e.g. pending -> running -> passed/failed).
func (s *Server) watchReleaseTests(releaseID string) {
	releaseID = strings.TrimSpace(releaseID)
	if releaseID == "" || s.svc == nil || s.bgCtx == nil || s.bgCtx.Err() != nil {
		return
	}
	s.ciWatchMu.Lock()
	if s.ciWatching == nil {
		s.ciWatching = make(map[string]bool)
	}
	if s.ciWatching[releaseID] {
		s.ciWatchMu.Unlock()
		return
	}
	s.ciWatching[releaseID] = true
	s.ciWatchMu.Unlock()

	s.bgWG.Add(1)
	go func() {
		defer s.bgWG.Done()
		defer func() {
			s.ciWatchMu.Lock()
			delete(s.ciWatching, releaseID)
			s.ciWatchMu.Unlock()
		}()

		const initialDelay = 5 * time.Second
		const pollInterval = 30 * time.Second
		const maxWatch = 30 * time.Minute
		deadline := time.Now().Add(maxWatch)
		timer := time.NewTimer(initialDelay)
		defer timer.Stop()

		lastSig := ""
		for {
			select {
			case <-s.bgCtx.Done():
				return
			case <-timer.C:
			}
			if time.Now().After(deadline) {
				return
			}
			pollCtx, cancel := context.WithTimeout(s.bgCtx, 20*time.Second)
			reconciledRel, reconciledCount, _ := s.svc.ReconcileReleaseScriptReceipts(pollCtx, releaseID)
			rels, err := s.svc.ListReleases(pollCtx, zone.Secure)
			if err != nil {
				cancel()
				timer.Reset(pollInterval)
				continue
			}
			rel, ok := rels[releaseID]
			if !ok || s.svc.GetReleaseArchive(rel.ReleaseID, zone.Secure, rel.Zone).Archived {
				cancel()
				return
			}
			if reconciledCount > 0 && reconciledRel.ReleaseID != "" {
				rel = reconciledRel
				s.notifyReleaseCI(zone.Secure)
				if rel.Zone == zone.Open {
					s.notifyReleaseCI(zone.Open)
				}
			}
			if !rel.State.CanDeploy() {
				cancel()
				return
			}
			rep, ciErr := s.svc.InspectCommitCI(pollCtx, rel, rel.Deployment.CandidateSHA, rel.Zone)
			cancel()
			if ciErr != nil || rep == nil {
				if reconciledCount > 0 {
					lastSig = releaseCIMilestoneSignature(rel)
				}
				if !releaseHasActiveCITests(rel) {
					return
				}
				timer.Reset(pollInterval)
				continue
			}
			rel.ProjectCIMilestones(rep)
			promoteCtx, promoteCancel := context.WithTimeout(s.bgCtx, 20*time.Second)
			if rep.Error == "" {
				s.reconcileFailedReleaseMilestones(promoteCtx, rel, rep)
			}
			prevDecID := rel.Deployment.DeployDecisionID
			promotedRel, promoted, pErr := s.svc.AutoPromoteNonProdStages(promoteCtx, rel.ReleaseID, rep)
			promoteCancel()
			if pErr == nil && (len(promoted) > 0 || promotedRel.Deployment.DeployDecisionID != prevDecID) {
				rel = promotedRel
				rel.ProjectCIMilestones(rep)
				lastSig = releaseCIMilestoneSignature(rel)
				s.updateReleaseExternalCIReport(rel.ReleaseID, rep)
				s.notifyReleaseCI(zone.Secure)
				if rel.Zone == zone.Open {
					s.notifyReleaseCI(zone.Open)
				}
			} else {
				sig := releaseCIMilestoneSignature(rel)
				if sig != lastSig {
					lastSig = sig
					s.updateReleaseExternalCIReport(rel.ReleaseID, rep)
					s.notifyReleaseCI(zone.Secure)
					if rel.Zone == zone.Open {
						s.notifyReleaseCI(zone.Open)
					}
				}
			}
			if !releaseHasActiveCITests(rel) {
				return
			}
			timer.Reset(pollInterval)
		}
	}()
}

// pactFromLedgerEvent decodes a pact.drafted / pact.revised payload. A Pact without tasks keeps the previous one.
func pactFromLedgerEvent(ev ledger.Event) (string, *pact.Pact) {
	var pw struct {
		PactID string     `json:"pact_id"`
		Pact   *pact.Pact `json:"pact"`
	}
	if json.Unmarshal(ev.Data, &pw) != nil {
		return "", nil
	}
	pid := pw.PactID
	if pw.Pact == nil || len(pw.Pact.Tasks) == 0 {
		return pid, nil
	}
	if pw.Pact.PactID != "" {
		pid = pw.Pact.PactID
	}
	return pid, pw.Pact
}

// openVisibleTaskIDs is the single task-visibility rule for open viewers, shared by GET /api/cases and /api/stream:
// a task is visible only if projectPactForZone keeps it in the open projection of the latest Pact.
func openVisibleTaskIDs(raw *pact.Pact) map[string]bool {
	out := map[string]bool{}
	if proj := projectPactForZone(raw, zone.Open); proj != nil {
		for _, t := range proj.Tasks {
			out[t.TaskID] = true
		}
	}
	return out
}

// projectPactForZone is the single zone-projection chokepoint whenever a persisted Pact is read for web views:
// in open zone it strips all secure tasks, non-open decisions, blast_radius, and cross-zone task dependencies.
func projectPactForZone(p *pact.Pact, z zone.Zone) *pact.Pact {
	if p == nil {
		return nil
	}
	if z == zone.Secure {
		cp := *p
		return &cp
	}
	out := pact.Pact{
		SchemaVersion: p.SchemaVersion,
		PactID:        p.PactID,
		Revision:      p.Revision,
		CaseID:        p.CaseID,
		Zone:          zone.Open,
	}
	visibleIDs := make(map[string]bool)
	for _, dn := range p.Decisions {
		if dn.ZoneVisibility == zone.Open {
			out.Decisions = append(out.Decisions, dn)
			visibleIDs["decision:"+dn.DecisionID] = true
		}
	}
	for _, t := range p.Tasks {
		if t.Zone == zone.Open {
			visibleIDs[t.TaskID] = true
			visibleIDs["task:"+t.TaskID] = true
		}
	}
	for _, t := range p.Tasks {
		if t.Zone != zone.Open {
			continue
		}
		tCopy := t
		tCopy.DependsOn = nil
		for _, dep := range t.DependsOn {
			if visibleIDs[dep] {
				tCopy.DependsOn = append(tCopy.DependsOn, dep)
			}
		}
		out.Tasks = append(out.Tasks, tCopy)
	}
	return &out
}

// NotifyZone signals a change to the shared WebSocket feed for z.
func (s *Server) NotifyZone(z zone.Zone) {
	s.broadcastSSE(z)
}

func (s *Server) broadcastSSE(z zone.Zone) {
	s.wakeFeed(z, false)
}
