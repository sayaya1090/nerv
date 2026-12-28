package web

import (
	"strings"
	"testing"

	"github.com/sayaya1090/nerv/internal/app"
	"github.com/sayaya1090/nerv/internal/core/delivery"
	"github.com/sayaya1090/nerv/internal/core/zone"
)

func TestRollbackBaselineTargetDefaults(t *testing.T) {
	s := &Server{svc: app.NewService(nil, nil)}
	p := delivery.Project{Zone: zone.Secure, ProjectID: "prod", RepoID: "repo", DefaultEnvironment: delivery.EnvProduction, RollbackRefPolicy: "last_deployed_tag"}
	sha := strings.Repeat("a", 40)
	r := delivery.Release{ReleaseID: "r", ProjectID: "staging", Zone: p.Zone, TargetRepoID: p.RepoID, Version: "v1", State: delivery.ReleaseReleased,
		TargetIDs: []string{"staging", "prod"}, Deployment: delivery.DeploymentPlan{CandidateSHA: sha},
		StageStates:        map[string]delivery.ReleaseState{"staging": delivery.ReleaseReleased, "prod": delivery.ReleaseReleased},
		StageDeployedSHA:   map[string]string{"staging": sha, "prod": sha},
		DeploymentReceipts: []delivery.DeploymentReceipt{{StageID: "prod", ReceiptID: "receipt", Environment: delivery.EnvProduction, Version: "v1", DeployDecisionID: "approved", CandidateSHA: sha, DeployedAt: "2026-12-28T00:19:09Z"}}}
	defaults := func() releaseTargetDefaults {
		return s.releaseTargetDefaults(t.Context(), []delivery.Project{p}, map[string]delivery.Release{"r": r}, p.Zone)[p.ProjectID]
	}
	d := defaults()
	if d.RollbackRef != sha || d.RollbackBasis == nil || d.RollbackBasis.ReceiptID != "receipt" || d.RollbackBasis.Reason != "repository_unavailable" {
		t.Fatalf("%+v", d)
	}
	p.RollbackRefPolicy = "manual"
	if d := defaults(); d.RollbackRef != "" || d.RollbackBasis != nil {
		t.Fatalf("manual default %+v", d)
	}
}
