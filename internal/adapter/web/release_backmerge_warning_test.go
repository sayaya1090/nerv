package web

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/sayaya1090/nerv/internal/core/caseflow"
	"github.com/sayaya1090/nerv/internal/core/delivery"
)

func runGitForBackMergeTest(t *testing.T, dir string, args ...string) string {
	t.Helper()
	cmd := exec.Command("git", append([]string{"-C", dir}, args...)...)
	cmd.Env = append(os.Environ(),
		"GIT_AUTHOR_NAME=Test",
		"GIT_AUTHOR_EMAIL=test@example.com",
		"GIT_COMMITTER_NAME=Test",
		"GIT_COMMITTER_EMAIL=test@example.com",
	)
	out, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("git %v failed: %v\n%s", args, err, string(out))
	}
	return strings.TrimSpace(string(out))
}

func TestDetectUnmergedBackMergeWarnings_GitAncestryAndBackMergeCase(t *testing.T) {
	t.Parallel()

	// 1. Create a real local git repo where release/v0.10.88 has a commit NOT merged into main.
	repoDir := t.TempDir()
	runGitForBackMergeTest(t, repoDir, "init", "-b", "main")
	if err := os.WriteFile(filepath.Join(repoDir, "README.md"), []byte("init\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	runGitForBackMergeTest(t, repoDir, "add", ".")
	runGitForBackMergeTest(t, repoDir, "commit", "-m", "initial")

	runGitForBackMergeTest(t, repoDir, "checkout", "-b", "release/v0.10.88")
	if err := os.WriteFile(filepath.Join(repoDir, "fix.txt"), []byte("v0.10.88 fix\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	runGitForBackMergeTest(t, repoDir, "add", ".")
	runGitForBackMergeTest(t, repoDir, "commit", "-m", "fix on release/v0.10.88")
	rel88SHA := runGitForBackMergeTest(t, repoDir, "rev-parse", "HEAD")
	runGitForBackMergeTest(t, repoDir, "checkout", "main")

	rels := map[string]delivery.Release{
		"REL-87": {
			ReleaseID:     "REL-87",
			Version:       "v0.10.87",
			TargetRepoID:  "nerv",
			ReleaseBranch: "release/v0.10.87",
			BaseBranch:    "main",
			State:         delivery.ReleaseReleased,
		},
		"REL-88": {
			ReleaseID:     "REL-88",
			Version:       "v0.10.88",
			TargetRepoID:  "nerv",
			ReleaseBranch: "release/v0.10.88",
			BaseBranch:    "main",
			State:         delivery.ReleaseReleased,
			Deployment:    delivery.DeploymentPlan{CandidateSHA: rel88SHA},
		},
	}

	// Unmerged release/v0.10.88 must produce a warning suggesting release/v0.10.88 as base branch.
	warnings := detectUnmergedBackMergeWarnings(rels, nil, func(string) string { return repoDir }, gitBranchIsAncestorOfBase)
	if len(warnings) != 1 {
		t.Fatalf("expected 1 unmerged back-merge warning, got %+v", warnings)
	}
	w := warnings[0]
	if w.ReleaseID != "REL-88" || w.ReleaseBranch != "release/v0.10.88" || w.BaseBranch != "main" || w.SuggestedBase != "release/v0.10.88" {
		t.Fatalf("unexpected warning payload: %+v", w)
	}
	if !strings.Contains(w.Message, "release/v0.10.88") || !strings.Contains(w.Message, "main") {
		t.Fatalf("expected warning message to mention release/v0.10.88 and main, got %q", w.Message)
	}

	// 2. Once release/v0.10.88 is merged into main, the git-ancestry warning disappears.
	runGitForBackMergeTest(t, repoDir, "merge", "--no-ff", "release/v0.10.88", "-m", "back-merge v0.10.88")
	afterMerge := detectUnmergedBackMergeWarnings(rels, nil, func(string) string { return repoDir }, gitBranchIsAncestorOfBase)
	if len(afterMerge) != 0 {
		t.Fatalf("expected 0 warnings after back-merge into main, got %+v", afterMerge)
	}

	// 3. Even without a local git repo, an open back-merge case for release/v0.10.88 triggers the warning with BackMergeCaseID.
	openCases := map[string]*caseflow.Case{
		"CASE-NERV-699": {
			ID:    "CASE-NERV-699",
			Goal:  "nerv(REL-88): back-merge release/v0.10.88 into main",
			State: caseflow.CellRunning,
		},
	}
	caseWarnings := detectUnmergedBackMergeWarnings(rels, openCases, func(string) string { return "" }, nil)
	if len(caseWarnings) != 1 || caseWarnings[0].BackMergeCaseID != "CASE-NERV-699" {
		t.Fatalf("expected warning linked to CASE-NERV-699, got %+v", caseWarnings)
	}
}
