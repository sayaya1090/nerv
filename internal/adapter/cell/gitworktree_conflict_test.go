package cell

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/sayaya1090/nerv/internal/core/zone"
	"github.com/sayaya1090/nerv/internal/port"
)

func runGitTest(t *testing.T, dir string, args ...string) string {
	t.Helper()
	cmd := exec.Command("git", args...)
	cmd.Dir = dir
	out, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("git %s in %s failed: %v\n%s", strings.Join(args, " "), dir, err, string(out))
	}
	return strings.TrimSpace(string(out))
}

func setupBareAndClone(t *testing.T) (bareDir, localDir, peerDir string) {
	t.Helper()
	root := t.TempDir()
	bareDir = filepath.Join(root, "origin.git")
	localDir = filepath.Join(root, "local")
	peerDir = filepath.Join(root, "peer")

	runGitTest(t, root, "init", "--bare", "--initial-branch=main", bareDir)
	runGitTest(t, root, "clone", bareDir, localDir)
	runGitTest(t, localDir, "config", "user.name", "Test User")
	runGitTest(t, localDir, "config", "user.email", "test@local.invalid")
	if err := os.WriteFile(filepath.Join(localDir, "shared.txt"), []byte("line1\nline2\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	runGitTest(t, localDir, "add", "shared.txt")
	runGitTest(t, localDir, "commit", "-m", "initial commit")
	runGitTest(t, localDir, "push", "-u", "origin", "main")

	runGitTest(t, root, "clone", bareDir, peerDir)
	runGitTest(t, peerDir, "config", "user.name", "Peer User")
	runGitTest(t, peerDir, "config", "user.email", "peer@local.invalid")
	return bareDir, localDir, peerDir
}

func TestFetchRemoteBranchAndLatestOriginBranching(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	_, localDir, peerDir := setupBareAndClone(t)

	// Peer pushes a newer commit to origin/main while localDir stays outdated.
	if err := os.WriteFile(filepath.Join(peerDir, "upstream.txt"), []byte("from-pr-61\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	runGitTest(t, peerDir, "add", "upstream.txt")
	runGitTest(t, peerDir, "commit", "-m", "upstream PR merged")
	runGitTest(t, peerDir, "push", "origin", "main")
	expectedRemoteSHA := runGitTest(t, peerDir, "rev-parse", "HEAD")

	prov, err := NewGitWorktreeProvider(localDir, filepath.Join(t.TempDir(), "cells"))
	if err != nil {
		t.Fatalf("NewGitWorktreeProvider: %v", err)
	}

	// FetchRemoteBranch updates origin/main without touching local main branch.
	fetchedSHA, err := prov.FetchRemoteBranch(ctx, "", "main", "")
	if err != nil {
		t.Fatalf("FetchRemoteBranch: %v", err)
	}
	if fetchedSHA != expectedRemoteSHA {
		t.Fatalf("fetchedSHA = %s, want %s", fetchedSHA, expectedRemoteSHA)
	}

	wc, err := prov.CreateWorkCell(ctx, "CASE-77", "case_solve", zone.Secure, fetchedSHA)
	if err != nil {
		t.Fatalf("CreateWorkCell: %v", err)
	}
	defer func() { _ = prov.Cleanup(ctx, wc) }()

	data, err := os.ReadFile(filepath.Join(wc.Path, "upstream.txt"))
	if err != nil {
		t.Fatalf("expected upstream.txt in new worktree branched from fetched origin/main: %v", err)
	}
	if strings.TrimSpace(string(data)) != "from-pr-61" {
		t.Fatalf("unexpected upstream.txt content: %q", string(data))
	}
}

func TestAttemptPRBaseMergeAutoMergesAndPushes(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	bareDir, localDir, peerDir := setupBareAndClone(t)

	// Create PR branch nerv/case-77 modifying feature.txt.
	runGitTest(t, peerDir, "checkout", "-b", "nerv/case-77")
	if err := os.WriteFile(filepath.Join(peerDir, "feature.txt"), []byte("case-77-work\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	runGitTest(t, peerDir, "add", "feature.txt")
	runGitTest(t, peerDir, "commit", "-m", "case 77 feature")
	runGitTest(t, peerDir, "push", "origin", "nerv/case-77")

	// Advance origin/main on a different file (no conflict).
	runGitTest(t, peerDir, "checkout", "main")
	if err := os.WriteFile(filepath.Join(peerDir, "other.txt"), []byte("main-update\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	runGitTest(t, peerDir, "add", "other.txt")
	runGitTest(t, peerDir, "commit", "-m", "main non-conflicting change")
	runGitTest(t, peerDir, "push", "origin", "main")

	prov, err := NewGitWorktreeProvider(localDir, filepath.Join(t.TempDir(), "cells"))
	if err != nil {
		t.Fatalf("NewGitWorktreeProvider: %v", err)
	}

	res, err := prov.AttemptPRBaseMerge(ctx, "", "CASE-77", "nerv/case-77", "main", "")
	if err != nil {
		t.Fatalf("AttemptPRBaseMerge: %v", err)
	}
	if !res.AutoMerged || !res.Pushed {
		t.Fatalf("expected AutoMerged=true & Pushed=true, got %+v", res)
	}
	if len(res.ConflictedFiles) != 0 {
		t.Fatalf("expected no conflicted files, got %v", res.ConflictedFiles)
	}

	remoteTip := runGitTest(t, bareDir, "rev-parse", "refs/heads/nerv/case-77")
	if remoteTip != res.HeadSHA {
		t.Fatalf("bare remote nerv/case-77 = %s, want %s", remoteTip, res.HeadSHA)
	}
	treeFiles := runGitTest(t, bareDir, "ls-tree", "--name-only", remoteTip)
	if !strings.Contains(treeFiles, "feature.txt") || !strings.Contains(treeFiles, "other.txt") {
		t.Fatalf("expected both feature.txt and other.txt in merged tree, got:\n%s", treeFiles)
	}
}

func TestAttemptPRBaseMergeDetectsConflictAndPrepareConflictWorkCell(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	bareDir, localDir, peerDir := setupBareAndClone(t)

	// PR branch modifies shared.txt.
	runGitTest(t, peerDir, "checkout", "-b", "nerv/case-78")
	if err := os.WriteFile(filepath.Join(peerDir, "shared.txt"), []byte("line1\nfrom-case-78\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	runGitTest(t, peerDir, "add", "shared.txt")
	runGitTest(t, peerDir, "commit", "-m", "case 78 edit")
	runGitTest(t, peerDir, "push", "origin", "nerv/case-78")

	// origin/main modifies the exact same line of shared.txt -> real conflict!
	runGitTest(t, peerDir, "checkout", "main")
	if err := os.WriteFile(filepath.Join(peerDir, "shared.txt"), []byte("line1\nfrom-main-pr61\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	runGitTest(t, peerDir, "add", "shared.txt")
	runGitTest(t, peerDir, "commit", "-m", "main conflicting edit")
	runGitTest(t, peerDir, "push", "origin", "main")

	prov, err := NewGitWorktreeProvider(localDir, filepath.Join(t.TempDir(), "cells"))
	if err != nil {
		t.Fatalf("NewGitWorktreeProvider: %v", err)
	}

	res, err := prov.AttemptPRBaseMerge(ctx, "", "CASE-78", "nerv/case-78", "main", "")
	if err != nil {
		t.Fatalf("AttemptPRBaseMerge: %v", err)
	}
	if res.AutoMerged || res.Pushed {
		t.Fatalf("expected AutoMerged=false & Pushed=false on conflict, got %+v", res)
	}
	if !slices.Equal(res.ConflictedFiles, []string{"shared.txt"}) {
		t.Fatalf("ConflictedFiles = %v, want [shared.txt]", res.ConflictedFiles)
	}

	// PrepareConflictWorkCell leaves conflict markers in the worktree for agent resolution.
	wc, conflicted, err := prov.PrepareConflictWorkCell(ctx, "", "CASE-78", "case_solve", "nerv/case-78", "main", "")
	if err != nil {
		t.Fatalf("PrepareConflictWorkCell: %v", err)
	}
	defer func() { _ = prov.Cleanup(ctx, wc) }()

	if !slices.Equal(conflicted, []string{"shared.txt"}) {
		t.Fatalf("PrepareConflictWorkCell conflicted = %v, want [shared.txt]", conflicted)
	}
	raw, err := os.ReadFile(filepath.Join(wc.Path, "shared.txt"))
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(raw), "<<<<<<<") || !strings.Contains(string(raw), ">>>>>>>") {
		t.Fatalf("expected git conflict markers in shared.txt, got:\n%s", string(raw))
	}

	// Simulate agent resolving conflict markers, then coordinator CommitWorkCell + PushWorkBranch.
	if err := os.WriteFile(filepath.Join(wc.Path, "shared.txt"), []byte("line1\nfrom-main-pr61\nfrom-case-78\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	committed, changed, err := prov.CommitWorkCell(ctx, wc, "nerv: resolve merge conflict for CASE-78")
	if err != nil || !changed {
		t.Fatalf("CommitWorkCell failed (changed=%v): %v", changed, err)
	}
	if err := prov.PushWorkBranch(ctx, committed, "nerv/case-78", ""); err != nil {
		t.Fatalf("PushWorkBranch: %v", err)
	}

	// Verify bare remote nerv/case-78 is now a 2-parent merge commit with resolved content.
	parents := strings.Fields(runGitTest(t, bareDir, "rev-list", "--parents", "-n", "1", "refs/heads/nerv/case-78"))
	if len(parents) != 3 { // commit + 2 parents
		t.Fatalf("expected 2-parent merge commit on nerv/case-78, got rev-list: %v", parents)
	}
}

func TestReleaseResolutionUpdatesOnlyReleaseBranch(t *testing.T) {
	t.Run("legacy", func(t *testing.T) { testResolution(t, t.Context(), "", "release/v1") })
	t.Run("custom", func(t *testing.T) {
		r := customRelease()
		testResolution(t, port.WithReleaseBranch(t.Context(), r, "widget"), "widget", r.ReleaseBranch)
	})
}

func testResolution(t *testing.T, ctx context.Context, repo, branch string) {
	_, local, peer := setupBareAndClone(t)
	git := func(args ...string) string { return runGitTest(t, peer, args...) }

	change := func(b string) string {
		if err := os.WriteFile(filepath.Join(peer, "shared.txt"), []byte(b+"\n"), 0644); err != nil {
			t.Fatal(err)
		}
		git("commit", "-am", b)
		git("push", "origin", b)
		return git("rev-parse", "HEAD")
	}
	git("checkout", "-b", branch)
	head := change(branch)
	git("checkout", "main")
	base := change("main")
	p, err := NewGitWorktreeProvider(local, filepath.Join(t.TempDir(), "cells"))
	if err != nil {
		t.Fatal(err)
	}
	wc, files, err := p.PrepareReleaseConflict(ctx, repo, "CASE-BM-1", "solve", branch, "main", "")
	if err != nil || len(files) != 1 {
		t.Fatal(files, err)
	}
	defer p.Cleanup(ctx, wc)
	if err := os.WriteFile(filepath.Join(wc.Path, "shared.txt"), []byte("both\n"), 0644); err != nil {
		t.Fatal(err)
	}
	wc, _, err = p.CommitWorkCell(ctx, wc, "resolve")
	if err != nil {
		t.Fatal(err)
	}
	if err = p.PushReleaseResolution(ctx, wc, "main", branch, head, base, ""); err == nil {
		t.Fatal("main push permitted")
	}
	if err = p.PushReleaseResolution(ctx, wc, branch, "main", head, head, ""); err == nil {
		t.Fatal("stale base permitted")
	}
	if err = p.PushReleaseResolution(ctx, wc, branch, "main", head, base, ""); err != nil {
		t.Fatal(err)
	}
	git("fetch", "origin")
	if git("rev-parse", "origin/main") != base || git("rev-parse", "origin/"+branch) != wc.HeadSHA {
		t.Fatal("wrong remote ref")
	}
}
