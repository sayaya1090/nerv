package web

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

func TestReleaseCommitsPreferRemote_PrefersOriginOverStaleLocalMain(t *testing.T) {
	runGit := func(dir string, args ...string) string {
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

	dir := t.TempDir()
	runGit(dir, "init", "-b", "main")
	if err := os.WriteFile(filepath.Join(dir, "a.txt"), []byte("v1\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	runGit(dir, "add", "a.txt")
	runGit(dir, "commit", "-m", "v1")
	localSHA := runGit(dir, "rev-parse", "HEAD")

	// Without origin/main, falls back to local refs/heads/main
	commits := releaseCommitsPreferRemote(context.Background(), dir, "main")
	if len(commits) == 0 || commits[0].SHA != localSHA {
		t.Fatalf("expected fallback to local main %s, got %+v", localSHA, commits)
	}

	// Simulate newer remote commit at refs/remotes/origin/main while local main stays stale
	runGit(dir, "checkout", "--detach")
	if err := os.WriteFile(filepath.Join(dir, "a.txt"), []byte("v2\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	runGit(dir, "add", "a.txt")
	runGit(dir, "commit", "-m", "v2 remote")
	remoteSHA := runGit(dir, "rev-parse", "HEAD")
	runGit(dir, "update-ref", "refs/remotes/origin/main", remoteSHA)
	runGit(dir, "checkout", "main")

	commits = releaseCommitsPreferRemote(context.Background(), dir, "main")
	if len(commits) == 0 || commits[0].SHA != remoteSHA {
		t.Fatalf("expected origin/main %s over stale local main %s, got %+v", remoteSHA, localSHA, commits)
	}
}
