package web

import (
	"os/exec"
	"strings"
	"testing"

	"github.com/sayaya1090/nerv/internal/app"
	"github.com/sayaya1090/nerv/internal/core/caseflow"
	"github.com/sayaya1090/nerv/internal/core/delivery"
	"github.com/sayaya1090/nerv/internal/core/zone"
)

func TestReleaseTargetsOnSharedRepository(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	git := func(args ...string) string {
		t.Helper()
		out, err := exec.Command("git", append([]string{"-C", dir, "-c", "user.name=Test", "-c", "user.email=test@localhost", "-c", "commit.gpgsign=false"}, args...)...).CombinedOutput()
		if err != nil {
			t.Fatalf("git %v: %s", args, out)
		}
		return strings.TrimSpace(string(out))
	}
	git("init", "-b", "stable")
	git("commit", "--allow-empty", "-m", "stable candidate")
	stable := git("rev-parse", "HEAD")
	git("switch", "-c", "preview")
	git("commit", "--allow-empty", "-m", "preview candidate")
	preview := git("rev-parse", "HEAD")
	s := Server{svc: app.NewService(nil, nil).WithRepos(map[string]string{"shared": dir})}
	p := delivery.Project{ProjectID: "stable", DefaultBranch: "stable", RepoID: "shared", Zone: zone.Secure, WorkspaceID: "team", RollbackRefPolicy: "last_deployed_tag"}
	q := p
	q.ProjectID, q.DefaultBranch = "preview", "preview"
	r := delivery.Release{ReleaseID: "one", ProjectID: p.ProjectID, WorkspaceID: p.WorkspaceID, TargetRepoID: p.RepoID, Zone: p.Zone, Version: "v9", State: delivery.ReleaseReleased, Deployment: delivery.DeploymentPlan{DeployedAt: "2026-12-01T10:00:00Z"}}
	newer := r
	newer.ReleaseID, newer.Version, newer.Deployment.DeployedAt = "two", "v10", "2026-12-02T10:00:00Z"
	other := newer
	other.ProjectID, other.Version, other.Deployment.DeployedAt = "preview", "v99", "2026-12-03T10:00:00Z"
	rels := map[string]delivery.Release{"one": r, "two": newer, "three": other}
	got := s.releaseTargetDefaults(t.Context(), []delivery.Project{p, q}, rels, zone.Secure)
	if got["stable"].HeadSHA != stable || got["stable"].RollbackRef != "v10" || got["preview"].HeadSHA != preview || got["preview"].RollbackRef != "v99" {
		t.Fatalf("mixed targets: %+v", got)
	}
	p.DefaultBranch = "missing"
	if result := s.releaseTargetDefaults(t.Context(), []delivery.Project{p}, rels, zone.Secure); result[p.ProjectID].HeadSHA != "" {
		t.Fatal("missing branch silently fell back to checkout")
	}
	if result := s.releaseTargetDefaults(t.Context(), []delivery.Project{p, q}, rels, zone.Open); len(result) != 0 {
		t.Fatal("repository history visible in open zone")
	}
}

func TestIsDeployApprovalRequested_FalseWhenDecisionConsumed(t *testing.T) {
	t.Parallel()
	const sha = "181bbcedca41ca89e21a1dfdc0a6fec9c7dec93d"
	rel := delivery.Release{
		ReleaseID: "REL-DEADLOCK-1",
		Deployment: delivery.DeploymentPlan{
			CandidateSHA:     sha,
			DeployDecisionID: "dec_deploy_REL-DEADLOCK-1",
		},
	}
	unconsumed := map[string]delivery.VerifiedDecision{
		"dec_deploy_REL-DEADLOCK-1": {
			DecisionID:     "dec_deploy_REL-DEADLOCK-1",
			Kind:           string(caseflow.KindDeployApprove),
			SelectedOption: "approve_deploy",
			TargetSHA:      sha,
		},
	}
	if !isDeployApprovalRequested(rel, nil, unconsumed) {
		t.Fatal("expected true for unconsumed matching deploy approval")
	}
	consumed := map[string]delivery.VerifiedDecision{
		"dec_deploy_REL-DEADLOCK-1": {
			DecisionID:       "dec_deploy_REL-DEADLOCK-1",
			Kind:             string(caseflow.KindDeployApprove),
			SelectedOption:   "approve_deploy",
			TargetSHA:        sha,
			ConsumedByEntity: "REL-DEADLOCK-1",
		},
	}
	if isDeployApprovalRequested(rel, nil, consumed) {
		t.Fatal("expected false when deploy approval decision was already consumed (prevents UI deadlock)")
	}
}
