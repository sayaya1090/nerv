package app

import (
	"os"
	"os/exec"
	"path/filepath"
	"testing"

	"github.com/sayaya1090/nerv/internal/adapter/cell"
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
	git("init", "-q", "-b", "main")
	git("-c", "user.name=Test", "-c", "user.email=test@example.org", "-c", "commit.gpgsign=false", "commit", "--allow-empty", "-qm", "base")
	linked := filepath.Join(t.TempDir(), "checkout")
	git("worktree", "add", "--detach", linked)
	sub := filepath.Join(linked, "notes")
	if err := os.Mkdir(sub, 0700); err != nil {
		t.Fatal(err)
	}
	svc := NewService(state, nil).WithRepos(map[string]string{"project": repo})
	cells, err := cell.NewMultiRepoProvider(map[string]string{"project": repo}, "project", t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	svc.WithExecutionEngine(cells, nil, nil)
	plain := t.TempDir()
	unregistered := filepath.Join(t.TempDir(), "unregistered")
	if out, err := exec.Command("git", "clone", "-q", repo, unregistered).CombinedOutput(); err != nil {
		t.Fatalf("clone: %v %s", err, out)
	}
	for _, tc := range []struct{ id, path, repoID, root string }{
		{"linked", sub, "project", linked}, {"unregistered", unregistered, "", unregistered}, {"plain", plain, "", ""}, {"dedicated", "", "", ""},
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
			workSeat, err := svc.caseWorktreeSeat(ctx, got)
			if err != nil {
				t.Fatal(err)
			}
			wc, release, _, err := svc.acquireCaseWorkspace(ctx, c, workSeat, "session", "step", "main")
			if err != nil {
				t.Fatal(err)
			}
			if tc.root != "" {
				if !wc.RepoBacked || wc.Path == dir || (tc.id == "linked" && workSeat.StartDir != "notes") {
					t.Fatalf("case worktree %+v, start dir %q", wc, workSeat.StartDir)
				}
			} else if wc.Path != dir || wc.RepoBacked {
				t.Fatalf("plain folder: %+v", wc)
			}
			group := peerGroup{svc: svc, c: c, owner: workSeat, cell: wc}
			if tc.root != "" {
				if tc.id == "linked" {
					// A seat can name a directory that does not exist at the target revision.
					if _, err := group.tool(ctx, "open_worktree", nil); err == nil {
						t.Fatal("opened missing start directory")
					}
				} else {
					for _, name := range []string{"open_worktree", "open_worktree", "close_worktree", "close_worktree"} {
						if _, err := group.tool(ctx, name, nil); err != nil {
							t.Fatal(err)
						}
					}
					if group.closedTreeHash == "" {
						t.Fatal("close did not seal workspace")
					}
					if _, err := group.tool(ctx, "open_worktree", nil); err != nil || group.closedTreeHash != "" {
						t.Fatal("reopen failed", err)
					}
					if err := os.WriteFile(filepath.Join(wc.Path, "pending.txt"), []byte("draft"), 0600); err != nil {
						t.Fatal(err)
					}
				}
			} else if _, err := group.tool(ctx, "open_worktree", nil); err == nil {
				t.Fatal("opened a non-repository")
			}
			release()
			if tc.id == "unregistered" {
				if _, err := os.Stat(filepath.Join(wc.Path, "pending.txt")); err != nil {
					t.Fatal("lost unfinished work", err)
				}
				if _, err := os.Stat(filepath.Join(tc.path, "pending.txt")); !os.IsNotExist(err) {
					t.Fatal("edited original checkout")
				}
			}
			if tc.id == "linked" {
				if _, err := os.Stat(wc.Path); !os.IsNotExist(err) {
					t.Fatal("clean checkout not released")
				}
			}
			if dir != got.Folder {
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

func TestWorktreeSealHashIgnoresGitIgnoredBuildArtifacts(t *testing.T) {
	ctx := t.Context()
	repo := t.TempDir()
	run := func(args ...string) {
		t.Helper()
		cmd := exec.Command("git", append([]string{"-C", repo}, args...)...)
		if out, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("git %v: %v (%s)", args, err, string(out))
		}
	}
	run("init", "-b", "main")
	run("config", "user.name", "Test")
	run("config", "user.email", "test@local.invalid")
	if err := os.WriteFile(filepath.Join(repo, ".gitignore"), []byte("build/\n.gradle/\n"), 0600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(repo, "app.txt"), []byte("v1\n"), 0600); err != nil {
		t.Fatal(err)
	}
	run("add", ".gitignore", "app.txt")
	run("commit", "-m", "init")

	svc := NewService(nil, nil)
	h1, err := svc.worktreeSealHash(ctx, repo)
	if err != nil {
		t.Fatal(err)
	}
	// Background Gradle daemon log under .gitignore-d build/ must NOT invalidate the seal.
	daemonLog := filepath.Join(repo, "build", "check", "gradle", "daemon.out.log")
	if err := os.MkdirAll(filepath.Dir(daemonLog), 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(daemonLog, []byte("daemon flushed\n"), 0600); err != nil {
		t.Fatal(err)
	}
	h2, err := svc.worktreeSealHash(ctx, repo)
	if err != nil {
		t.Fatal(err)
	}
	if h1 != h2 {
		t.Fatalf("git-ignored build artifact mutated worktreeSealHash: %s != %s", h1, h2)
	}
	// Modifying a tracked file MUST invalidate the seal.
	if err := os.WriteFile(filepath.Join(repo, "app.txt"), []byte("v2\n"), 0600); err != nil {
		t.Fatal(err)
	}
	h3, err := svc.worktreeSealHash(ctx, repo)
	if err != nil {
		t.Fatal(err)
	}
	if h3 == h1 {
		t.Fatal("tracked file edit did not change worktreeSealHash")
	}
}
