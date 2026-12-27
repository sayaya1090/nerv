package cell

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

func TestVerifyCheckpointMerge(t *testing.T) {
	dir := initTestGitRepo(t)
	run := func(args ...string) string {
		t.Helper()
		b, err := exec.Command("git", append([]string{"-C", dir, "-c", "user.name=Test", "-c", "user.email=test@localhost", "-c", "commit.gpgsign=false"}, args...)...).CombinedOutput()
		if err != nil {
			t.Fatalf("%v: %s", args, b)
		}
		return strings.TrimSpace(string(b))
	}
	commit := func(name, body string) string {
		if err := os.WriteFile(filepath.Join(dir, name), []byte(body), 0600); err != nil {
			t.Fatal(err)
		}
		run("add", name)
		run("commit", "-m", name)
		return run("rev-parse", "HEAD")
	}
	base := run("rev-parse", "HEAD")
	first := commit("a", "first")
	head := commit("b", "binary\x00file")
	run("checkout", "-b", "release", base)
	target := commit("other", "unrelated")
	run("checkout", "-b", "pr")
	partial := commit("a", "first")
	pr := commit("b", "binary\x00file")
	run("checkout", "release")
	run("merge", "--squash", "pr")
	run("commit", "-m", "squash")
	squash := run("rev-parse", "HEAD")
	tip := commit("other", "later")
	reverted := commit("a", "first ")
	run("checkout", "-b", "normal", target)
	run("merge", "--no-ff", "pr", "-m", "merge")
	normal := run("rev-parse", "HEAD")
	m, err := NewMultiRepoProvider(map[string]string{"repo": dir}, "repo", t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct {
		name, source, pr, merge, tip string
		want                         bool
	}{
		{"squash", head, pr, squash, tip, true}, {"normal", head, pr, normal, normal, true},
		{"partial", head, partial, squash, tip, false}, {"extra", first, pr, squash, tip, false},
		{"not contained", head, pr, squash, normal, false}, {"edited", head, pr, squash, reverted, false},
		{"wrong merge", head, pr, partial, pr, false}, {"invalid", head, pr, "HEAD", tip, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			err := m.VerifyCheckpointMerge(context.Background(), "repo", base, tc.source, tc.pr, tc.merge, tc.tip)
			if (err == nil) != tc.want {
				t.Fatalf("want verified=%v err=%v", tc.want, err)
			}
		})
	}
}
