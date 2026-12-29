package app

import (
	"context"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/sayaya1090/nerv/internal/adapter/gitrepo"
	"github.com/sayaya1090/nerv/internal/adapter/store/jsonl"
	"github.com/sayaya1090/nerv/internal/core/delivery"
	"github.com/sayaya1090/nerv/internal/core/zone"
)

func runGitOrFail(t *testing.T, dir string, args ...string) string {
	t.Helper()
	cmd := exec.Command("git", append([]string{"-C", dir}, args...)...)
	out, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("git -C %s %v failed: %v\n%s", dir, args, err, string(out))
	}
	return strings.TrimSpace(string(out))
}

func TestRunReleaseScriptMilestone_RemoteFetchAncestryIsolationAndSourceRepoEnv(t *testing.T) {
	t.Parallel()
	ctx := context.Background()

	// 1. Set up a bare remote and two clones:
	//    - cloneA: configured source checkout in NERV (will stay behind origin/main with uncommitted edits)
	//    - cloneB: simulates remote PR merges advancing origin/main
	tmp := t.TempDir()
	remoteDir := filepath.Join(tmp, "remote.git")
	cloneA := filepath.Join(tmp, "clone-a")
	cloneB := filepath.Join(tmp, "clone-b")

	if err := os.MkdirAll(remoteDir, 0o755); err != nil {
		t.Fatal(err)
	}
	runGitOrFail(t, remoteDir, "init", "--bare", "-b", "main", "-q")

	if out, err := exec.Command("git", "clone", "-q", remoteDir, cloneA).CombinedOutput(); err != nil {
		t.Fatalf("git clone A: %v\n%s", err, out)
	}
	runGitOrFail(t, cloneA, "checkout", "-q", "-B", "main")
	if err := os.MkdirAll(filepath.Join(cloneA, "scripts"), 0o755); err != nil {
		t.Fatal(err)
	}
	scriptBody := `#!/bin/sh
set -e
head_sha=$(git rev-parse HEAD)
echo "HEAD=$head_sha"
echo "NERV_REPO_DIR=$NERV_REPO_DIR"
echo "NERV_SOURCE_REPO_DIR=$NERV_SOURCE_REPO_DIR"
echo "NERV_CANDIDATE_SHA=$NERV_CANDIDATE_SHA"
echo "VERSION_FILE=$(cat version.txt)"
`
	if err := os.WriteFile(filepath.Join(cloneA, "scripts", "verify.sh"), []byte(scriptBody), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(cloneA, "version.txt"), []byte("v1-base"), 0o644); err != nil {
		t.Fatal(err)
	}
	runGitOrFail(t, cloneA, "add", ".")
	runGitOrFail(t, cloneA, "-c", "user.name=test", "-c", "user.email=test@localhost", "commit", "-qm", "base")
	baseSHA := runGitOrFail(t, cloneA, "rev-parse", "HEAD")
	runGitOrFail(t, cloneA, "push", "-q", "-u", "origin", "main")

	if out, err := exec.Command("git", "clone", "-q", remoteDir, cloneB).CombinedOutput(); err != nil {
		t.Fatalf("git clone B: %v\n%s", err, out)
	}

	// Simulate remote PR merge commit (exists only on remote, NOT in cloneA locally!).
	if err := os.WriteFile(filepath.Join(cloneB, "version.txt"), []byte("v2-candidate"), 0o644); err != nil {
		t.Fatal(err)
	}
	runGitOrFail(t, cloneB, "add", "version.txt")
	runGitOrFail(t, cloneB, "-c", "user.name=test", "-c", "user.email=test@localhost", "commit", "-qm", "pr merge candidate")
	candidateSHA := runGitOrFail(t, cloneB, "rev-parse", "HEAD")
	runGitOrFail(t, cloneB, "push", "-q", "origin", "main")

	// Advance origin/main one commit FURTHER beyond candidateSHA!
	if err := os.WriteFile(filepath.Join(cloneB, "version.txt"), []byte("v3-newer-head"), 0o644); err != nil {
		t.Fatal(err)
	}
	runGitOrFail(t, cloneB, "add", "version.txt")
	runGitOrFail(t, cloneB, "-c", "user.name=test", "-c", "user.email=test@localhost", "commit", "-qm", "newer main commit")
	newerSHA := runGitOrFail(t, cloneB, "rev-parse", "HEAD")
	runGitOrFail(t, cloneB, "push", "-q", "origin", "main")

	// Also create a commit on a side branch NOT contained in origin/main.
	runGitOrFail(t, cloneB, "checkout", "-q", "-b", "side-feature", baseSHA)
	if err := os.WriteFile(filepath.Join(cloneB, "side.txt"), []byte("side"), 0o644); err != nil {
		t.Fatal(err)
	}
	runGitOrFail(t, cloneB, "add", "side.txt")
	runGitOrFail(t, cloneB, "-c", "user.name=test", "-c", "user.email=test@localhost", "commit", "-qm", "side branch only")
	sideSHA := runGitOrFail(t, cloneB, "rev-parse", "HEAD")
	runGitOrFail(t, cloneB, "push", "-q", "origin", "side-feature")

	// Leave uncommitted local changes in cloneA (must remain completely untouched!).
	dirtyPath := filepath.Join(cloneA, "dirty.txt")
	if err := os.WriteFile(dirtyPath, []byte("keep-my-uncommitted-work"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(cloneA, "version.txt"), []byte("local-dirty-edit"), 0o644); err != nil {
		t.Fatal(err)
	}

	// Verify candidateSHA is NOT present locally in cloneA before running the milestone.
	if err := exec.Command("git", "-C", cloneA, "rev-parse", "--verify", "--quiet", candidateSHA+"^{commit}").Run(); err == nil {
		t.Fatal("precondition failed: candidateSHA should not exist in cloneA before fetch")
	}

	st, err := jsonl.New(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	svc := NewService(st, nil).WithRepositoryPorts(gitrepo.Local()).WithDeploymentTier("hybrid-zones").WithRepos(map[string]string{"demo": cloneA})
	svc.stateRoot = t.TempDir()

	// Release with an already-passed milestone (must preserve existing evidence) + script milestone pinned to candidateSHA.
	rel := delivery.Release{
		ReleaseID:     "REL-REMOTE-FETCH-1",
		ReleaseBranch: "none",
		TargetRepoID:  "demo",
		Version:       "v2.0.0",
		Title:         "Remote PR Candidate Fetch Test",
		Zone:          zone.Secure,
		FreezeDate:    "2026-12-17",
		ReleaseDate:   "2026-12-17",
		TestSchedule: []delivery.TestMilestone{
			{
				MilestoneID: "existing-qa",
				Title:       "Existing Passed QA",
				Mode:        "manual",
				PlannedDate: "2026-12-17",
				Status:      delivery.MilestonePassed,
				Evidence:    []delivery.TestEvidence{{Name: "qa", Value: "verified-evidence-preserved"}},
			},
			{
				MilestoneID: "verify-script",
				Title:       "Verify Candidate Script",
				Mode:        "script",
				Script:      "scripts/verify.sh",
				PlannedDate: "2026-12-17",
				Status:      delivery.MilestonePending,
			},
		},
		Deployment: delivery.DeploymentPlan{
			Environment:  delivery.EnvStaging,
			Strategy:     delivery.StrategyRolling,
			CandidateSHA: candidateSHA,
			RollbackRef:  baseSHA,
		},
	}
	if _, err := svc.PlanRelease(ctx, rel); err != nil {
		t.Fatalf("PlanRelease: %v", err)
	}

	// The same commit on main is not proof that a dedicated branch exists.
	if _, err := svc.resolveAndVerifyReleaseCandidate(ctx, delivery.Release{ReleaseBranch: "release/missing"}, "", cloneA, candidateSHA); !errors.Is(err, ErrReleaseRemoteFetchFailed) {
		t.Fatalf("missing release branch fell back to main: %v", err)
	}

	// 2. Run script milestone: must auto-fetch origin/main, verify candidateSHA is in origin/main even though
	//    origin/main advanced to newerSHA, check out EXACTLY candidateSHA, and pass NERV_SOURCE_REPO_DIR=cloneA!
	updated, err := svc.RunReleaseScriptMilestone(ctx, rel.ReleaseID, "verify-script", false)
	if err != nil {
		t.Fatalf("RunReleaseScriptMilestone failed on remote-only candidateSHA: %v", err)
	}
	if updated.Deployment.CandidateSHA != candidateSHA || updated.Deployment.CandidateSHA == newerSHA {
		t.Fatalf("candidate SHA must stay pinned to %s, got %s", candidateSHA, updated.Deployment.CandidateSHA)
	}
	if updated.TestSchedule[0].Status != delivery.MilestonePassed || len(updated.TestSchedule[0].Evidence) != 1 || updated.TestSchedule[0].Evidence[0].Value != "verified-evidence-preserved" {
		t.Fatalf("existing milestone & evidence must be preserved: %+v", updated.TestSchedule[0])
	}
	ms := updated.TestSchedule[1]
	if ms.Status != delivery.MilestonePassed || ms.VerifiedSHA != candidateSHA {
		t.Fatalf("expected verify-script passed for %s, got %+v", candidateSHA, ms)
	}
	var outEv string
	for _, ev := range ms.Evidence {
		if ev.Name == "output" {
			outEv = ev.Value
		}
	}
	for _, want := range []string{
		"HEAD=" + candidateSHA,
		"NERV_CANDIDATE_SHA=" + candidateSHA,
		"NERV_SOURCE_REPO_DIR=" + cloneA,
		"VERSION_FILE=v2-candidate",
	} {
		if !strings.Contains(outEv, want) {
			t.Fatalf("expected script output to contain %q, got:\n%s", want, outEv)
		}
	}
	if strings.Contains(outEv, "NERV_REPO_DIR="+cloneA+"\n") {
		t.Fatalf("NERV_REPO_DIR must be an isolated temporary worktree, not source checkout %s:\n%s", cloneA, outEv)
	}

	// Verify cloneA local branch HEAD and uncommitted files were NOT modified!
	if gotHead := runGitOrFail(t, cloneA, "rev-parse", "HEAD"); gotHead != baseSHA {
		t.Fatalf("cloneA local HEAD must remain %s, got %s", baseSHA, gotHead)
	}
	if raw, err := os.ReadFile(dirtyPath); err != nil || string(raw) != "keep-my-uncommitted-work" {
		t.Fatalf("cloneA uncommitted file must be preserved, err=%v raw=%q", err, string(raw))
	}
	if raw, err := os.ReadFile(filepath.Join(cloneA, "version.txt")); err != nil || string(raw) != "local-dirty-edit" {
		t.Fatalf("cloneA modified tracked file must be preserved, err=%v raw=%q", err, string(raw))
	}

	// 3. Candidate SHA not contained in origin/main (side-feature commit, even if fetched locally) -> ErrReleaseCandidateMismatch!
	runGitOrFail(t, cloneA, "fetch", "-q", "origin", "side-feature")
	relSide := rel
	relSide.ReleaseID = "REL-REMOTE-SIDE"
	relSide.Deployment.CandidateSHA = sideSHA
	relSide.TestSchedule = []delivery.TestMilestone{{
		MilestoneID: "verify-script",
		Title:       "Verify Candidate Script",
		Mode:        "script",
		Script:      "scripts/verify.sh",
		PlannedDate: "2026-12-17",
		Status:      delivery.MilestonePending,
	}}
	if _, err := svc.PlanRelease(ctx, relSide); err != nil {
		t.Fatal(err)
	}
	if _, err := svc.RunReleaseScriptMilestone(ctx, relSide.ReleaseID, "verify-script", true); !errors.Is(err, ErrReleaseCandidateMismatch) || errors.Is(err, ErrReleaseRemoteFetchFailed) {
		t.Fatalf("expected ErrReleaseCandidateMismatch for non-main commit %s, got: %v", sideSHA, err)
	}

	// 4. Remote fetch failure (broken origin URL) -> ErrReleaseRemoteFetchFailed (distinct from ErrReleaseCandidateMismatch)!
	runGitOrFail(t, cloneA, "remote", "set-url", "origin", filepath.Join(tmp, "nonexistent-remote.git"))
	if _, err := svc.RunReleaseScriptMilestone(ctx, rel.ReleaseID, "verify-script", true); !errors.Is(err, ErrReleaseRemoteFetchFailed) || errors.Is(err, ErrReleaseCandidateMismatch) {
		t.Fatalf("expected ErrReleaseRemoteFetchFailed when remote fetch fails, got: %v", err)
	}
}
