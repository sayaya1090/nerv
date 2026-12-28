package app

import (
	"encoding/json"
	"os/exec"
	"strings"
	"testing"

	"github.com/sayaya1090/nerv/internal/core/archetype"
	"github.com/sayaya1090/nerv/internal/core/delivery"
	"github.com/sayaya1090/nerv/internal/core/zone"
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
	check("next", "", sha) // No configured Git repository to verify the tag.
	check(r.ReleaseID, "", "")
	check(r.ReleaseID, r.Deployment.RollbackRef, r.Deployment.RollbackRef)
	s.WithRepos(map[string]string{r.TargetRepoID: t.TempDir()})
	check("next", "", sha)
	delete(r.StageStates, "st-prod")
	retryReleaseEvent(t, s, r)
	check("next", "", "")
}

func TestRollbackBaselineStageAndRepresentative(t *testing.T) {
	s, r := newStagedRelease(t)
	repo := t.TempDir()
	git := func(args ...string) string {
		t.Helper()
		cmd := exec.Command("git", append([]string{"-C", repo, "-c", "user.name=Test", "-c", "user.email=test@example.invalid", "-c", "commit.gpgsign=false", "-c", "tag.gpgsign=false"}, args...)...)
		out, err := cmd.CombinedOutput()
		if err != nil {
			t.Fatalf("git %v: %v %s", args, err, out)
		}
		return strings.TrimSpace(string(out))
	}
	git("init", "-q")
	git("commit", "--allow-empty", "-qm", "old")
	oldSHA := git("rev-parse", "HEAD")
	git("commit", "--allow-empty", "-qm", "current")
	sha := git("rev-parse", "HEAD")
	s.WithRepos(map[string]string{r.TargetRepoID: repo})
	old := r
	old.ReleaseID, old.Version, old.State = "old", "v0.2.0", delivery.ReleaseReleased
	old.TargetIDs = nil
	old.Deployment.CandidateSHA, old.Deployment.DeployedAt = oldSHA, "2026-12-05T00:00:00Z"
	retryReleaseEvent(t, s, old)

	r.ProjectID, r.State, r.Version = "st-stg", delivery.ReleaseTesting, "v0.10.101"
	r.TargetIDs = append(r.TargetIDs, "post")
	r.StageUpstreams["post"] = []string{"st-prod"}
	r.TestSchedule = append(r.TestSchedule,
		delivery.TestMilestone{StageID: "post", Environment: string(delivery.EnvPostRelease), MilestoneID: "tag", Status: delivery.MilestonePassed},
		delivery.TestMilestone{StageID: "post", MilestoneID: "retro", Status: delivery.MilestoneRunning},
	)
	r.Deployment.DeployDecisionID = "approved"
	r.Deployment.CandidateSHA = sha
	r.StageStates = map[string]delivery.ReleaseState{"st-stg": delivery.ReleaseReleased, "st-prod": delivery.ReleaseReleased}
	r.StageDeployedSHA = map[string]string{"st-stg": sha, "st-prod": sha}
	r.DeploymentReceipts = []delivery.DeploymentReceipt{
		{ReceiptID: "receipt-4", StageID: "st-stg", Environment: delivery.EnvStaging, Version: r.Version, CandidateSHA: sha, DeployedAt: "2026-12-28T00:01:16Z"},
		{ReceiptID: "receipt-5", StageID: "st-prod", Environment: delivery.EnvProduction, Version: r.Version, CandidateSHA: sha, DeployDecisionID: "approved", DeployedAt: "2026-12-28T00:19:09Z"}}
	retryReleaseEvent(t, s, r)

	check := func(want, reason, tagCommit string) {
		t.Helper()
		before, err := s.ListReleases(t.Context(), zone.Secure)
		if err != nil {
			t.Fatal(err)
		}
		args, _ := json.Marshal(map[string]any{"release_id": r.ReleaseID, "retrospective": true})
		other := WithMCPCallerScope(t.Context(), MCPCallerScope{WorkspaceID: "unrelated", Role: zone.RoleViewer})
		if _, err := s.mcpReleaseOverview(other, archetype.Seat{Zone: zone.Secure}, args); err == nil {
			t.Fatal("unrelated workspace read")
		}
		v, err := s.mcpReleaseOverview(t.Context(), archetype.Seat{Zone: zone.Secure}, args)
		if err != nil {
			t.Fatal(err)
		}
		view := v.(ReleaseRetrospective)
		if len(view.Next) != 1 || view.Next[0].StageID != "st-prod" || view.Next[0].Ref != want || view.Next[0].Basis.ReceiptID != "receipt-5" || view.Next[0].Basis.Reason != reason || view.LocalCommit != tagCommit || view.PlannedRef != r.Deployment.RollbackRef || view.CheckedAt.IsZero() || view.LocalAt.IsZero() {
			t.Fatalf("retro %+v", view)
		}
		after, err := s.ListReleases(t.Context(), zone.Secure)
		a, _ := json.Marshal(before)
		b, _ := json.Marshal(after)
		if err != nil || string(a) != string(b) {
			t.Fatal("retrospective mutated history")
		}
		if _, err = s.mcpReleaseOverview(t.Context(), archetype.Seat{Zone: zone.Open}, args); err == nil {
			t.Fatal("open access")
		}
		for _, id := range []string{"st-stg", "st-prod"} {
			plan := delivery.Release{ReleaseID: "next"}
			if err := s.ResolveReleaseDefaultsFromProject(t.Context(), id, &plan, "", ""); err != nil {
				t.Fatal(err)
			}
			if plan.Deployment.RollbackRef != want {
				t.Fatalf("%s %s got %q want %q", id, reason, plan.Deployment.RollbackRef, want)
			}
			p, _ := s.GetProject(id, r.Zone)
			ref, b := s.ResolveRollbackDefault(t.Context(), p, map[string]delivery.Release{"old": old, r.ReleaseID: r})
			if ref != want || b == nil || b.ReceiptID != "receipt-5" || b.Reason != reason || b.TagCommit != tagCommit {
				t.Fatalf("%s %q %+v", id, ref, b)
			}
		}
	}
	check(sha, "tag_missing_or_unresolved", "")
	git("tag", "-a", r.Version, "-m", "release")
	check(r.Version, "local_tag_verified", sha)
	git("tag", "-f", r.Version, oldSHA)
	check(sha, "tag_mismatch", oldSHA)
	git("tag", "-f", r.Version, sha)
	check(r.Version, "local_tag_verified", sha)
	// Completing post-release tasks must not change the selected receipt.
	r.State = delivery.ReleaseReleased
	r.StageStates["post"] = delivery.ReleaseReleased
	r.StageDeployedSHA["post"] = sha
	r.Deployment.DeployedAt = "2026-12-28T01:00:00Z"
	r.DeploymentReceipts = append(r.DeploymentReceipts, delivery.DeploymentReceipt{
		ReceiptID: "receipt-6", StageID: "post", Environment: delivery.EnvPostRelease,
		Version: r.Version, CandidateSHA: sha, DeployedAt: r.Deployment.DeployedAt,
	})
	retryReleaseEvent(t, s, r)
	check(r.Version, "local_tag_verified", sha)
	// Switching the representative must still exclude the plan itself.
	// With no explicit reference only the older production release qualifies.
	for _, tc := range []struct{ ref, want string }{
		{"", oldSHA},
		{"custom", "custom"},
	} {
		plan := delivery.Release{ReleaseID: r.ReleaseID, ProjectID: "st-stg", Deployment: delivery.DeploymentPlan{RollbackRef: tc.ref}}
		if err := s.ResolveReleaseDefaultsFromProject(t.Context(), "st-prod", &plan, "", ""); err != nil {
			t.Fatal(err)
		}
		if plan.ProjectID != "st-prod" || plan.Deployment.RollbackRef != tc.want {
			t.Fatalf("project=%q rollback=%q want %q", plan.ProjectID, plan.Deployment.RollbackRef, tc.want)
		}
	}
}
