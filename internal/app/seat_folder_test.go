package app

import (
	"os"
	"os/exec"
	"path/filepath"
	"testing"

	"github.com/sayaya1090/nerv/internal/adapter/store/jsonl"
	"github.com/sayaya1090/nerv/internal/core/archetype"
	"github.com/sayaya1090/nerv/internal/core/zone"
)

func TestSeatFolderBinding(t *testing.T) {
	ctx := t.Context()
	state, err := jsonl.New(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	repo := t.TempDir()
	git := func(args ...string) {
		t.Helper()
		cmd := exec.Command("git", append([]string{"-C", repo}, args...)...)
		if out, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("git %v: %s %v", args, out, err)
		}
	}
	git("init", "-q")
	git("-c", "user.name=Test", "-c", "user.email=test@example.org", "-c", "commit.gpgsign=false", "commit", "--allow-empty", "-qm", "base")
	linked := filepath.Join(t.TempDir(), "checkout")
	git("worktree", "add", "--detach", linked)
	sub := filepath.Join(linked, "notes")
	if err := os.Mkdir(sub, 0700); err != nil {
		t.Fatal(err)
	}
	svc := NewService(state, nil).WithRepos(map[string]string{"project": repo})
	plain := t.TempDir()
	for _, tc := range []struct{ id, path, repoID, root string }{
		{"linked", sub, "project", linked}, {"plain", plain, "", ""}, {"dedicated", "", "", ""},
	} {
		t.Run(tc.id, func(t *testing.T) {
			seat := archetype.Seat{SeatID: tc.id, Zone: zone.Secure, ArchetypeID: archetype.CodeReadOnly, Delegate: "codex", Folder: tc.path, DedicatedFolder: tc.path == "", AllowedNamespaces: []string{"docs/**"}}
			if err := svc.ProvisionSeat(ctx, seat, zone.EndpointProfile{}); err != nil {
				t.Fatal(err)
			}
			seats, err := svc.ListSeats(ctx, zone.Secure)
			if err != nil {
				t.Fatal(err)
			}
			got := seats[tc.id]
			if got.RepoID != tc.repoID || got.RepoRoot != canonicalRepoPath(tc.root) || got.Folder == "" || (tc.path != "" && got.Folder != canonicalRepoPath(tc.path)) {
				t.Fatalf("binding: %+v", got)
			}
			dir, _, release, err := svc.preparePersistentSeatSessionWorkspace(ctx, got, "session", "ask")
			if err != nil {
				t.Fatal(err)
			}
			release()
			c, err := svc.OpenCase(ctx, "CASE-"+tc.id, "folder check", zone.Secure, 10, 1)
			if err != nil {
				t.Fatal(err)
			}
			wc, release, _, err := svc.acquireCaseWorkspace(ctx, c, got, "session", "step", "main")
			if err != nil {
				t.Fatal(err)
			}
			release()
			if dir != got.Folder || wc.Path != dir || wc.RepoBacked {
				t.Fatalf("ask %q, case %+v", dir, wc)
			}
			if _, err := os.Stat(dir); err != nil {
				t.Fatal(err)
			}
		})
	}
	if _, err := svc.InspectSeatFolder(ctx, filepath.Join(plain, "missing")); err == nil {
		t.Fatal("missing path accepted")
	}
}
