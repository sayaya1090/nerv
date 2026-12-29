package app_test

import (
	"context"
	"os"
	"path/filepath"
	"slices"
	"testing"

	"github.com/sayaya1090/nerv/internal/adapter/declass"
	"github.com/sayaya1090/nerv/internal/adapter/gitrepo"
	"github.com/sayaya1090/nerv/internal/adapter/store/jsonl"
	"github.com/sayaya1090/nerv/internal/app"
	"github.com/sayaya1090/nerv/internal/core/zone"
)

func TestSyncRepoDocsToHub_PublishIdempotentStaleAndFilter(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	st, err := jsonl.New(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	svc := app.NewService(st, declass.New()).WithRepositoryPorts(gitrepo.Local())

	repoDir := t.TempDir()
	docsDir := filepath.Join(repoDir, "docs")
	if err := os.MkdirAll(docsDir, 0o755); err != nil {
		t.Fatal(err)
	}
	manifestJSON := `{
  "version": 1,
  "entries": [
    {"path": "docs/ARCH.md", "artifact_uri": "docs/arch", "title": "Architecture", "derived_from": ["docs/req"]},
    {"path": "docs/REQ.md", "artifact_uri": "docs/req", "title": "Requirements"}
  ]
}`
	if err := os.WriteFile(filepath.Join(docsDir, "hub-manifest.json"), []byte(manifestJSON), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(docsDir, "REQ.md"), []byte("# Requirements v1\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(docsDir, "ARCH.md"), []byte("# Architecture v1\n"), 0o644); err != nil {
		t.Fatal(err)
	}

	// 1. Initial sync publishes both in topological order (docs/req@v1 before docs/arch@v1)
	res1, err := svc.SyncRepoDocsToHub(ctx, zone.Secure, "nerv", repoDir, "CASE-160", "tester", nil)
	if err != nil {
		t.Fatalf("initial sync failed: %v", err)
	}
	if !res1.ManifestFound {
		t.Fatal("expected ManifestFound=true")
	}
	if !slices.Equal(res1.Published, []string{"docs/req@v1", "docs/arch@v1"}) {
		t.Fatalf("unexpected initial published order: %v", res1.Published)
	}
	if len(res1.Skipped) != 0 {
		t.Fatalf("expected 0 skipped on initial sync, got %v", res1.Skipped)
	}

	// Verify docs/arch@v1 resolved derived_from to docs/req@v1
	arts, err := st.ListVisible(ctx, zone.Secure)
	if err != nil {
		t.Fatal(err)
	}
	var archDerived []string
	for _, a := range arts {
		if a.ArtifactURI == "docs/arch" && a.Version == 1 {
			archDerived = a.DerivedFrom
		}
	}
	if !slices.Equal(archDerived, []string{"docs/req@v1"}) {
		t.Fatalf("expected docs/arch@v1 derived_from=[docs/req@v1], got %v", archDerived)
	}

	// 2. Re-running with identical content is idempotent (0 published, 2 skipped)
	res2, err := svc.SyncRepoDocsToHub(ctx, zone.Secure, "nerv", repoDir, "CASE-160", "tester", nil)
	if err != nil {
		t.Fatalf("idempotent sync failed: %v", err)
	}
	if len(res2.Published) != 0 || len(res2.Skipped) != 2 {
		t.Fatalf("expected 0 published and 2 skipped, got published=%v skipped=%v", res2.Published, res2.Skipped)
	}

	// 3. Updating REQ.md publishes docs/req@v2, skips unchanged ARCH.md, and marks docs/arch@v1 stale
	if err := os.WriteFile(filepath.Join(docsDir, "REQ.md"), []byte("# Requirements v2\nUpdated spec.\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	res3, err := svc.SyncRepoDocsToHub(ctx, zone.Secure, "nerv", repoDir, "CASE-160", "tester", []string{"docs/REQ.md"})
	if err != nil {
		t.Fatalf("selective sync failed: %v", err)
	}
	if !slices.Equal(res3.Published, []string{"docs/req@v2"}) {
		t.Fatalf("expected [docs/req@v2] published, got %v", res3.Published)
	}
	artsAfter, err := st.ListVisible(ctx, zone.Secure)
	if err != nil {
		t.Fatal(err)
	}
	archStale := false
	for _, a := range artsAfter {
		if a.ArtifactURI == "docs/arch" && a.Version == 1 {
			archStale = a.Stale
		}
	}
	if !archStale {
		t.Fatal("expected docs/arch@v1 to be marked stale after upstream docs/req@v2 published")
	}

	other, err := svc.SyncRepoDocsToHub(ctx, zone.Secure, "another-workspace", repoDir, "", "tester", nil)
	if err != nil || !slices.Equal(other.Published, []string{"docs/req@v3", "docs/arch@v2"}) || other.StaleMarked != 0 {
		t.Fatalf("second workspace publication: %+v, err=%v", other, err)
	}
	again, err := svc.SyncRepoDocsToHub(ctx, zone.Secure, "nerv", repoDir, "", "tester", nil)
	if err != nil || len(again.Published) != 0 {
		t.Fatalf("original workspace lost its own versions: %+v err=%v", again, err)
	}

	// 4. Repository without docs/hub-manifest.json is a clean no-op
	noManifestDir := t.TempDir()
	res4, err := svc.SyncRepoDocsToHub(ctx, zone.Secure, "nerv", noManifestDir, "", "tester", nil)
	if err != nil {
		t.Fatalf("no-manifest sync should not fail: %v", err)
	}
	if res4.ManifestFound || len(res4.Published) != 0 {
		t.Fatalf("expected no-op for missing manifest, got %+v", res4)
	}
}
