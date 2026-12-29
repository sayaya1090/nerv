package cell

import (
	"testing"

	"github.com/sayaya1090/nerv/internal/core/delivery"
	"github.com/sayaya1090/nerv/internal/port"
)

func customRelease() delivery.Release {
	return delivery.Release{TargetRepoID: "widget", ReleaseBranch: "rc/1.2", BaseBranch: "main", Policy: &delivery.ReleasePolicy{ReleaseBranchPrefix: "rc/"}}
}

func TestCustomReleaseRemoteAndPeer(t *testing.T) {
	bare, local, _ := setupBareAndClone(t)
	p, err := NewGitWorktreeProvider(local, t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	r := customRelease()
	ctx := port.WithReleaseBranch(t.Context(), r, "widget")
	for _, v := range [][3]string{{"other", "rc/1.2", "main"}, {"widget", "rc/2", "main"}, {"widget", "rc/1.2", "develop"}, {"widget", "release/v1", "main"}, {"widget", "main", "main"}} {
		if _, e := p.EnsureRemoteReleaseBranch(ctx, v[0], v[1], v[2], ""); e == nil {
			t.Fatal(v)
		}
		if _, _, e := p.PrepareReleaseConflict(ctx, v[0], "case", "task", v[1], v[2], ""); e == nil {
			t.Fatal(v)
		}
	}
	if _, e := p.EnsureRemoteReleaseBranch(t.Context(), "widget", r.ReleaseBranch, "main", ""); e == nil {
		t.Fatal("unapproved namespace")
	}
	sha, e := p.EnsureRemoteReleaseBranch(ctx, "widget", r.ReleaseBranch, "main", "")
	if e != nil || sha != runGitTest(t, bare, "rev-parse", "main") {
		t.Fatal(sha, e)
	}
	got, e := p.EnsureRemoteReleaseBranch(ctx, "widget", r.ReleaseBranch, "main", "")
	if got != sha || e != nil {
		t.Fatal(got, e)
	}
	if e = p.PreparePeerIntegration(ctx, "other", r.ReleaseBranch, sha); e == nil {
		t.Fatal("foreign peer")
	}
	if e = p.PreparePeerIntegration(ctx, "widget", r.ReleaseBranch, "deadbeef"); e == nil {
		t.Fatal("unknown SHA")
	}
	if e = p.PreparePeerIntegration(ctx, "widget", r.ReleaseBranch, sha); e != nil {
		t.Fatal(e)
	}
	if got := runGitTest(t, local, "rev-parse", "refs/heads/"+r.ReleaseBranch); got != sha {
		t.Fatal(got)
	}
	r.ReleaseBranch = ""
	if _, e = p.EnsureRemoteReleaseBranch(port.WithReleaseBranch(ctx, r, "widget"), "widget", "release/v1", "main", ""); e == nil {
		t.Fatal("direct release created ref")
	}
}
