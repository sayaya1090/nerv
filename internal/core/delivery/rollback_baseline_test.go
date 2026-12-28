package delivery

import (
	"strings"
	"testing"

	"github.com/sayaya1090/nerv/internal/core/zone"
)

func TestRollbackBaselineDuringPostRelease(t *testing.T) {
	p := Project{ProjectID: "staging", WorkspaceID: "nerv", Zone: zone.Secure, RepoID: "repo", RollbackRefPolicy: "last_deployed_tag"}
	old := Release{ReleaseID: "old", ProjectID: p.ProjectID, WorkspaceID: p.WorkspaceID, Zone: p.Zone, TargetRepoID: p.RepoID,
		Version: "v0.10.95", State: ReleaseReleased, Deployment: DeploymentPlan{CandidateSHA: strings.Repeat("a", 40), DeployedAt: "2026-12-26T11:00:00Z"}}
	sha := strings.Repeat("b", 40)
	for _, tc := range []struct {
		name    string
		change  func(*Release)
		current bool
	}{
		{"retro pending", func(r *Release) {}, true},
		{"ready", func(r *Release) { r.State = ReleaseReadyForDeploy }, true},
		{"finalized", func(r *Release) { r.State = ReleaseReleased; r.Deployment.DeployedAt = "2026-12-26T13:00:00Z" }, true},
		{"replanned with old receipts", func(r *Release) { delete(r.StageStates, "prod") }, false},
		{"candidate changed", func(r *Release) { r.Deployment.CandidateSHA = strings.Repeat("c", 40) }, false},
		{"missing binding", func(r *Release) { r.StageDeployedSHA = nil }, false},
		{"stale staging", func(r *Release) { r.StageDeployedSHA["staging"] = old.Deployment.CandidateSHA }, false},
		{"staging only", func(r *Release) { r.DeploymentReceipts[0].Environment = EnvStaging }, false},
		{"unapproved", func(r *Release) { r.DeploymentReceipts[0].DeployDecisionID = "" }, false},
		{"old version", func(r *Release) { r.DeploymentReceipts[0].Version = old.Version }, false},
		{"invalid time", func(r *Release) { r.DeploymentReceipts[0].DeployedAt = "invalid" }, false},
		{"older production", func(r *Release) { r.DeploymentReceipts[0].DeployedAt = "2026-12-26T10:00:00Z" }, false},
		{"other workspace", func(r *Release) { r.WorkspaceID = "other" }, false},
		{"another deployment pending", func(r *Release) { r.TargetIDs = append(r.TargetIDs, "prod2") }, false},
		{"rolled back", func(r *Release) { r.State = ReleaseRolledBack }, false},
		{"unhealthy", func(r *Release) { r.PostDeploy = &PostDeployVerification{Status: PostDeployDegraded} }, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			r := old
			r.ReleaseID, r.Version, r.State = "new", "v0.10.96", ReleaseTesting
			r.Deployment = DeploymentPlan{CandidateSHA: sha, RollbackRef: old.Version}
			r.TargetIDs = []string{"staging", "prod", "post"}
			r.StageUpstreams = map[string][]string{"prod": {"staging"}, "post": {"prod"}}
			r.StageStates = map[string]ReleaseState{"staging": ReleaseReleased, "prod": ReleaseReleased}
			r.StageDeployedSHA = map[string]string{"staging": sha, "prod": sha}
			r.DeploymentReceipts = []DeploymentReceipt{{StageID: "prod", Version: r.Version, Environment: EnvProduction, CandidateSHA: sha, DeployDecisionID: "approved", DeployedAt: "2026-12-26T12:36:29Z"}}
			r.TestSchedule = []TestMilestone{{StageID: "post", Environment: string(EnvPostRelease)}, {StageID: "post", MilestoneID: "post-release-retro", Status: MilestoneRunning}}
			tc.change(&r)
			rels := map[string]Release{"old": old, "new": r}
			want := old
			if tc.current {
				want = r
			}
			if got := p.LastDeployedTag(rels); got != want.Version {
				t.Fatalf("tag=%q want %q", got, want.Version)
			}
			if got := p.LastDeployedCommit(rels); got != want.Deployment.CandidateSHA {
				t.Fatalf("commit=%q", got)
			}
			syncProject := p
			syncProject.DeploymentMode = "sync"
			if got := syncProject.LastDeployedTag(rels); got != want.Deployment.CandidateSHA {
				t.Fatalf("sync=%q", got)
			}
		})
	}
}

func TestRollbackBaselineProductionScope(t *testing.T) {
	p := Project{ProjectID: "prod", WorkspaceID: "nerv", RepoID: "repo", Zone: zone.Secure, DefaultEnvironment: EnvProduction, RollbackRefPolicy: "last_deployed_tag"}
	sha := strings.Repeat("a", 40)
	for _, tc := range []struct {
		name   string
		change func(*Release)
		valid  bool
	}{
		{"current", func(*Release) {}, true},
		{"other repository", func(r *Release) { r.TargetRepoID = "other" }, false},
		{"other workspace", func(r *Release) { r.WorkspaceID = "other" }, false},
		{"other zone", func(r *Release) { r.Zone = zone.Open }, false},
		{"different stage", func(r *Release) { r.DeploymentReceipts[0].StageID = "other-prod" }, false},
		{"staging", func(r *Release) { r.DeploymentReceipts[0].Environment = EnvStaging }, false},
		{"replanned", func(r *Release) { delete(r.StageStates, "prod") }, false},
		{"superseded", func(r *Release) {
			rc := r.DeploymentReceipts[0]
			rc.CandidateSHA = strings.Repeat("b", 40)
			r.DeploymentReceipts = append(r.DeploymentReceipts, rc)
		}, false},
		{"unapproved", func(r *Release) { r.DeploymentReceipts[0].DeployDecisionID = "" }, false},
		{"approval replaced", func(r *Release) { r.Deployment.DeployDecisionID = "other-approval" }, false},
		{"representative missing from plan", func(r *Release) { r.TargetIDs = []string{"prod"} }, false},
		{"old binding", func(r *Release) { r.StageDeployedSHA["prod"] = strings.Repeat("b", 40) }, false},
		{"rollback", func(r *Release) { r.State = ReleaseRolledBack }, false},
		{"drifted", func(r *Release) { r.PostDeploy = &PostDeployVerification{Status: PostDeployDrifted} }, false},
		{"degraded", func(r *Release) { r.PostDeploy = &PostDeployVerification{Status: PostDeployDegraded} }, false},
		{"no receipt", func(r *Release) { r.DeploymentReceipts = nil }, false},
		{"different version", func(r *Release) { r.DeploymentReceipts[0].Version = "v0" }, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			r := Release{ReleaseID: "release", ProjectID: "staging", WorkspaceID: p.WorkspaceID, TargetRepoID: p.RepoID, Zone: p.Zone, Version: "v1", State: ReleaseReleased,
				Deployment: DeploymentPlan{CandidateSHA: sha, DeployedAt: "2026-12-29T00:00:00Z"},
				TargetIDs:  []string{"staging", "prod"}, StageStates: map[string]ReleaseState{"staging": ReleaseReleased, "prod": ReleaseReleased}, StageDeployedSHA: map[string]string{"staging": sha, "prod": sha},
				DeploymentReceipts: []DeploymentReceipt{{StageID: "prod", ReceiptID: "current", Version: "v1", Environment: EnvProduction, DeployDecisionID: "approved", CandidateSHA: sha, DeployedAt: "2026-12-28T00:19:09Z"}}}
			tc.change(&r)
			b := p.LastDeployment(map[string]Release{r.ReleaseID: r})
			if (b.ReleaseID != "") != tc.valid || tc.valid && b.DeployedAt != r.DeploymentReceipts[0].DeployedAt {
				t.Fatalf("unexpected baseline %+v", b)
			}
		})
	}
}

func TestRollbackBaselineRejectsConflictingEvidence(t *testing.T) {
	sha := strings.Repeat("a", 40)
	p := Project{ProjectID: "staging", DefaultEnvironment: EnvStaging}
	r := Release{ProjectID: p.ProjectID, ReleaseID: "multi", Version: "v1", State: ReleaseReleased, TargetIDs: []string{"staging", "prod"},
		Deployment: DeploymentPlan{CandidateSHA: sha}, StageStates: map[string]ReleaseState{"staging": ReleaseReleased, "prod": ReleaseReleased},
		StageDeployedSHA: map[string]string{"staging": sha, "prod": sha}}
	prod := DeploymentReceipt{StageID: "prod", Environment: EnvProduction, Version: "v1", CandidateSHA: sha, DeployDecisionID: "ok", DeployedAt: "2026-12-28T00:19:09Z"}
	later := prod
	later.Environment = EnvStaging
	r.DeploymentReceipts = []DeploymentReceipt{prod, later}
	if _, ok := p.rollbackEvidence(r); ok {
		t.Error("stale production receipt reused after same stage changed environment")
	}
	later.StageID = "staging"
	r.DeploymentReceipts[1] = later
	if _, ok := p.rollbackEvidence(r); !ok {
		t.Error("independent staging receipt hid production")
	}
	p.DefaultEnvironment = EnvPostRelease
	if _, ok := p.rollbackEvidence(r); ok {
		t.Error("post-release project inherited production")
	}
	p.DefaultEnvironment = EnvStaging
	r.TargetIDs = nil
	r.DeploymentReceipts = nil
	r.Deployment.DeployedAt = prod.DeployedAt
	r.StageStates["staging"] = ReleaseRolledBack
	if _, ok := p.rollbackEvidence(r); ok {
		t.Error("legacy fallback accepted rolled back stage")
	}
}
