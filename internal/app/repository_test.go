package app

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/sayaya1090/nerv/internal/core/delivery"
	"github.com/sayaya1090/nerv/internal/port"
)

type checkoutProbe struct {
	port.RepositoryReader
	head string
}

func (p *checkoutProbe) Head(context.Context, string) (string, error)          { return p.head, nil }
func (p *checkoutProbe) GitDir(_ context.Context, path string) (string, error) { return path, nil }
func (p *checkoutProbe) Tracked(context.Context, string, string) (bool, error) {
	return false, context.Canceled
}
func (p *checkoutProbe) Remotes(context.Context, string) (string, error) { return "origin", nil }
func (p *checkoutProbe) ResolveCommit(context.Context, string, string) (string, error) {
	return p.head, nil
}
func (p *checkoutProbe) CheckAncestor(_ context.Context, _ string, base, tip string) error {
	if base != p.head || tip != "refs/remotes/origin/rc/1.2" {
		return port.ErrNotAncestor
	}
	return nil
}

type fetchProbe struct {
	port.ReleaseCheckout
	fetched []string
}

func (p *fetchProbe) FetchOrigin(_ context.Context, dir, branch string) error {
	p.fetched = append(p.fetched, dir+":"+branch)
	return nil
}

func TestPeerReadWithoutOptionalRepositoryOperations(t *testing.T) {
	ctx := t.Context()
	sha := strings.Repeat("a", 40)
	repo := &checkoutProbe{head: sha}
	s := NewService(nil, nil).WithRepositoryPorts(port.RepositoryPorts{Read: repo})
	cell := port.Cell{Path: t.TempDir(), RepoID: "repo", RepoBacked: true, HeadSHA: sha}
	r := delivery.Release{TargetRepoID: "repo", ReleaseBranch: "release/v1"}
	if err := s.checkPeerCheckout(ctx, cell, r, sha, sha); err != nil {
		t.Fatal(err)
	}
	repo.head = strings.Repeat("b", 40)
	if err := s.checkPeerCheckout(ctx, cell, r, sha, sha); err == nil {
		t.Fatal("accepted changed HEAD")
	}
	repo.head = sha
	cell.RepoID = "other"
	if err := s.checkPeerCheckout(ctx, cell, r, sha, sha); err == nil {
		t.Fatal("accepted foreign checkout")
	}
	if _, err := s.resolveAndVerifyReleaseCandidate(ctx, r, "", cell.Path, sha); !errors.Is(err, port.ErrRepositoryUnavailable) {
		t.Fatal(err)
	}
	path := filepath.Join(cell.Path, "SESSION_SUMMARY.md")
	if err := os.WriteFile(path, []byte("keep"), 0600); err != nil {
		t.Fatal(err)
	}
	s.cleanEphemeralHarnessBookkeeping(ctx, cell.Path)
	if _, err := os.Stat(path); err != nil {
		t.Fatal("failed index lookup discarded file", err)
	}
}

func TestScriptRepositoryBinding(t *testing.T) {
	ctx := t.Context()
	sha := strings.Repeat("a", 40)
	repo := &checkoutProbe{head: sha}
	fetch := &fetchProbe{}
	s := NewService(nil, nil).WithRepositoryPorts(port.RepositoryPorts{Read: repo, Checkout: fetch})
	r := delivery.Release{TargetRepoID: "catalog", BaseBranch: "main", Policy: &delivery.ReleasePolicy{ReleaseBranchPrefix: "rc/"}}
	for _, bad := range []string{"main", "refs/heads/rc/1.2", "rc/../x", "release/other"} {
		r.ReleaseBranch = bad
		if _, e := s.resolveAndVerifyReleaseCandidate(ctx, r, "", "/catalog", sha); e == nil || len(fetch.fetched) != 0 {
			t.Fatal(bad, e, fetch.fetched)
		}
	}
	r.ReleaseBranch = "rc/1.2"
	if got, e := s.resolveAndVerifyReleaseCandidate(ctx, r, "", "/catalog", sha); e != nil || got != sha || len(fetch.fetched) != 1 || fetch.fetched[0] != "/catalog:rc/1.2" {
		t.Fatal(got, e, fetch.fetched)
	}
	repo.head = strings.Repeat("b", 40)
	if _, e := s.resolveAndVerifyReleaseCandidate(ctx, r, "", "/catalog", sha); !errors.Is(e, ErrReleaseCandidateMismatch) {
		t.Fatal(e)
	}
}
