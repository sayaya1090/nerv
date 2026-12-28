package app

import (
	"context"
	"log"
	"time"

	"github.com/sayaya1090/nerv/internal/core/delivery"
	"github.com/sayaya1090/nerv/internal/core/zone"
)

// MonitorReleasePromotions retries after startup and after CI watchers stop.
// Each pass reads the current plan, never a historical deployment receipt.
func (s *Service) MonitorReleasePromotions(ctx context.Context) {
	for ctx.Err() == nil {
		s.recoverReleasePromotions(ctx)
		select {
		case <-ctx.Done():
			return
		case <-time.After(time.Minute):
		}
	}
}

func (s *Service) recoverReleasePromotions(ctx context.Context) {
	rels, err := s.ListReleases(ctx, zone.Secure)
	if err != nil {
		log.Printf("release promotion recovery: list releases: %v", err)
		return
	}
	s.recoverClosedReleaseFixes(ctx, rels)
	for _, r := range rels {
		if ctx.Err() != nil {
			return
		}
		if !r.State.CanDeploy() || r.State == delivery.ReleaseDeployFailed || r.Deployment.CandidateBindingHash() == "" ||
			s.GetReleaseArchive(r.ReleaseID, zone.Secure, r.Zone).Archived || !s.hasPromotionWork(ctx, r) {
			continue
		}
		attempt, cancel := context.WithTimeout(ctx, 2*time.Minute)
		_, stages, err := s.AutoPromoteNonProdStages(attempt, r.ReleaseID, nil)
		cancel()
		if err != nil {
			log.Printf("release %s candidate %s promotion recovery failed, retry next pass: %v", r.ReleaseID, r.Deployment.CandidateSHA, err)
		} else if len(stages) > 0 {
			log.Printf("release %s promotion recovery completed stages %v", r.ReleaseID, stages)
		}
	}
}

// Avoid polling providers for drafts, manual gates and already issued approvals.
// A plan can have a decision ID without the corresponding ledger event if the
// process stopped between the plan update and the decision append.
func (s *Service) hasPromotionWork(ctx context.Context, r delivery.Release) bool {
	stages := r.TargetIDs
	if len(stages) == 0 && r.ProjectID != "" {
		stages = []string{r.ProjectID}
	}
	for _, id := range stages {
		if r.StageStates[id] == delivery.ReleaseReleased || r.StageBlockedByUpstream(id) {
			continue
		}
		project, ok := s.GetProject(id, r.Zone)
		if !ok {
			continue
		}
		eligible := false
		for _, m := range r.TestSchedule {
			if m.StageID != id && !(m.StageID == "" && id == r.ProjectID) {
				continue
			}
			if m.Workflow == "" && m.Status != delivery.MilestonePassed && m.Status != delivery.MilestoneWaived {
				eligible = false
				break
			}
			eligible = true
		}
		if !eligible {
			continue
		}
		env := project.DefaultEnvironment
		if env == "" {
			env = r.Deployment.Environment
		}
		if env == delivery.EnvProduction && r.Deployment.DeployDecisionID != "" {
			decisions, err := s.GlobalDecisions(ctx)
			if err == nil {
				if d, exists := decisions[r.Deployment.DeployDecisionID]; exists && d.RefID == r.ReleaseID && d.TargetSHA256 == r.Deployment.CandidateBindingHash() {
					continue
				}
			}
		}
		return true
	}
	return false
}
