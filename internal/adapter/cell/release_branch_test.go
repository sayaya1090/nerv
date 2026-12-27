package cell

import "testing"

func TestReleaseBranchRequiresRemoteBase(t *testing.T) {
	bare, local, _ := setupBareAndClone(t)
	p, err := NewGitWorktreeProvider(local, t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	runGitTest(t, local, "branch", "only-local")
	if _, err := p.EnsureRemoteReleaseBranch(t.Context(), "", "release/missing", "only-local", ""); err == nil {
		t.Fatal("created release from unverified local branch")
	}
	if refs := runGitTest(t, bare, "branch", "--list", "release/missing"); refs != "" {
		t.Fatal(refs)
	}
	sha, err := p.EnsureRemoteReleaseBranch(t.Context(), "", "release/ok", "main", "")
	if err != nil || sha != runGitTest(t, bare, "rev-parse", "main") {
		t.Fatal(sha, err)
	}
	if got, err := p.EnsureRemoteReleaseBranch(t.Context(), "", "release/ok", "only-local", ""); err != nil || got != sha {
		t.Fatal(got, err)
	}
}
