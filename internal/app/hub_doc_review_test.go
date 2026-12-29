package app_test

import (
	"context"
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/sayaya1090/nerv/internal/adapter/declass"
	"github.com/sayaya1090/nerv/internal/adapter/gitrepo"
	"github.com/sayaya1090/nerv/internal/adapter/store/jsonl"
	"github.com/sayaya1090/nerv/internal/app"
	"github.com/sayaya1090/nerv/internal/core/zone"
)

func TestSyncRepoDocsToHubLineageReview(t *testing.T) {
	ctx := context.Background()
	root, repo := t.TempDir(), t.TempDir()
	st, err := jsonl.New(root)
	if err != nil {
		t.Fatal(err)
	}
	svc := app.NewService(st, declass.New()).WithRepositoryPorts(gitrepo.Local())
	if err := os.Mkdir(filepath.Join(repo, "docs"), 0700); err != nil {
		t.Fatal(err)
	}
	write := func(name, body string) {
		t.Helper()
		if err := os.WriteFile(filepath.Join(repo, "docs", name), []byte(body), 0600); err != nil {
			t.Fatal(err)
		}
	}
	git := func(args ...string) string {
		t.Helper()
		cmd := exec.Command("git", append([]string{"-C", repo}, args...)...)
		out, err := cmd.CombinedOutput()
		if err != nil {
			t.Fatalf("%v: %v %s", args, err, out)
		}
		return strings.TrimSpace(string(out))
	}
	git("init")
	const owner = "nerv-pr-sync"
	manifest := app.HubDocManifest{Version: 1, Entries: []app.HubDocManifestEntry{
		{Path: "docs/base.md", ArtifactURI: "docs/base"},
		{Path: "docs/child.md", ArtifactURI: "docs/child", DerivedFrom: []string{"docs/base"}},
	}}
	save := func(review *app.HubDocLineageReview) string {
		t.Helper()
		manifest.Entries[1].LineageReview = review
		b, err := json.Marshal(manifest)
		if err != nil {
			t.Fatal(err)
		}
		write("hub-manifest.json", string(b))
		git("add", "docs")
		git("-c", "user.name=test", "-c", "user.email=test@example.org", "commit", "--no-gpg-sign", "--allow-empty", "-m", "fixture")
		return git("rev-parse", "HEAD")
	}
	run := func(ref, seat string, want ...string) {
		t.Helper()
		res, err := svc.SyncRepoDocsToHubAtRef(ctx, zone.Secure, "ws", repo, ref, "CASE-sync", seat, nil)
		if err != nil || !slices.Equal(res.Published, want) {
			t.Fatalf("sync=%+v want=%v err=%v", res, want, err)
		}
	}
	write("base.md", "before")
	write("child.md", "unchanged")
	initial := save(nil)
	run(initial, owner, "docs/base@v1", "docs/child@v1")
	if _, err := svc.SyncRepoDocsToHubAtRef(ctx, zone.Open, "ws", repo, initial, "CASE-open", owner, nil); err != nil {
		t.Fatal(err)
	}
	write("base.md", "after")
	run(save(nil), owner, "docs/base@v2")
	digest := func(s string) string { return fmt.Sprintf("%x", sha256.Sum256([]byte(s))) }
	review := app.HubDocLineageReview{WorkspaceID: "ws", Zone: zone.Secure, Version: 1, SHA256: digest("unchanged"),
		UpstreamSHA256: map[string]string{"docs/base@v2": digest("after")}, CaseID: "CASE-review", ResultSHA256: digest("verified")}
	for _, alter := range []func(*app.HubDocLineageReview){
		func(r *app.HubDocLineageReview) { r.Zone = zone.Open },
		func(r *app.HubDocLineageReview) { r.WorkspaceID = "other" },
		func(r *app.HubDocLineageReview) { r.Version++ },
		func(r *app.HubDocLineageReview) { r.SHA256 = digest("wrong") },
		func(r *app.HubDocLineageReview) { r.ResultSHA256 = "" },
		func(r *app.HubDocLineageReview) {
			r.UpstreamSHA256 = map[string]string{"docs/base@v2": digest("before")}
		},
	} {
		bad := review
		alter(&bad)
		run(save(&bad), owner)
	}
	ref := save(&review)
	run(ref, "nerv-integrate-sync")
	run("", owner)
	ch := make(chan int, 6)
	for range cap(ch) {
		go func() {
			res, err := svc.SyncRepoDocsToHubAtRef(ctx, zone.Secure, "ws", repo, ref, "CASE-sync", owner, []string{"docs/hub-manifest.json"})
			if err != nil {
				t.Error(err)
			}
			ch <- len(res.Published)
		}()
	}
	total := 0
	for range cap(ch) {
		total += <-ch
	}
	if total != 1 {
		t.Fatalf("published %d times", total)
	}
	st, err = jsonl.New(root)
	if err != nil {
		t.Fatal(err)
	}
	svc = app.NewService(st, declass.New()).WithRepositoryPorts(gitrepo.Local())
	run(ref, owner)
	records, err := st.ListVisible(ctx, zone.Secure)
	if err != nil {
		t.Fatal(err)
	}
	seen := 0
	for _, rec := range records {
		if rec.ArtifactURI != "docs/child" {
			continue
		}
		seen++
		if rec.ProducerSeat != owner || rec.SHA256 != review.SHA256 {
			t.Fatal(rec)
		}
		switch rec.Version {
		case 1:
			if rec.Stale != (rec.OriginZone == zone.Secure) || !slices.Equal(rec.DerivedFrom, []string{"docs/base@v1"}) || rec.LineageReviewCommit != "" {
				t.Fatal(rec)
			}
		case 2:
			if rec.OriginZone != zone.Secure || rec.Stale || rec.LineageReviewCommit != ref || !slices.Equal(rec.DerivedFrom, []string{"docs/base@v2"}) {
				t.Fatal(rec)
			}
		default:
			t.Fatal(rec)
		}
	}
	if seen != 3 {
		t.Fatalf("child records=%d", seen)
	}
	write("base.md", "later")
	review.Version = 2
	run(save(&review), owner, "docs/base@v3")
}
