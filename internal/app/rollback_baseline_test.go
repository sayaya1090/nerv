package app

import (
	"testing"

	"github.com/sayaya1090/nerv/internal/core/delivery"
)

func TestResolveRollbackBaselineDuringRetro(t *testing.T) {
	s, r := newStagedRelease(t)
	r.ProjectID = "st-stg"
	r.State = delivery.ReleaseTesting
	r.TargetIDs = append(r.TargetIDs, "post")
	r.StageUpstreams["post"] = []string{"st-prod"}
	r.TestSchedule = append(r.TestSchedule, delivery.TestMilestone{StageID: "post", Environment: string(delivery.EnvPostRelease), MilestoneID: "tag"})
	sha := r.Deployment.CandidateSHA
	r.StageStates = map[string]delivery.ReleaseState{"st-stg": delivery.ReleaseReleased, "st-prod": delivery.ReleaseReleased}
	r.StageDeployedSHA = map[string]string{"st-stg": sha, "st-prod": sha}
	r.DeploymentReceipts = []delivery.DeploymentReceipt{{StageID: "st-prod", Environment: delivery.EnvProduction, Version: r.Version, CandidateSHA: sha, DeployDecisionID: "approved", DeployedAt: "2026-12-26T12:36:29Z"}}
	retryReleaseEvent(t, s, r)
	check := func(id, explicit, want string) {
		t.Helper()
		plan := delivery.Release{ReleaseID: id, Deployment: delivery.DeploymentPlan{RollbackRef: explicit}}
		if err := s.ResolveReleaseDefaultsFromProject(t.Context(), r.ProjectID, &plan, "", ""); err != nil {
			t.Fatal(err)
		}
		if got := plan.Deployment.RollbackRef; got != want {
			t.Fatalf("release %s rollback=%q want %q", id, got, want)
		}
	}
	check("next", "", r.Version)
	check(r.ReleaseID, "", "")
	check(r.ReleaseID, r.Deployment.RollbackRef, r.Deployment.RollbackRef)
	s.WithRepos(map[string]string{r.TargetRepoID: t.TempDir()})
	check("next", "", sha)
	delete(r.StageStates, "st-prod")
	retryReleaseEvent(t, s, r)
	check("next", "", "")
}
