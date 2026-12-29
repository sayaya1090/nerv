package sessionstore

import (
	"bufio"
	"bytes"
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func sql(t *testing.T, path, stmt string) string {
	t.Helper()
	b, err := exec.CommandContext(t.Context(), "sqlite3", "-init", os.DevNull, path, stmt).CombinedOutput()
	if err != nil {
		t.Fatalf("fixture error %v", err)
	}
	return strings.TrimSpace(string(b))
}

func fixture(t *testing.T) (root, home, db string) {
	t.Helper()
	if _, err := exec.LookPath("sqlite3"); err != nil {
		t.Skip("sqlite3 unavailable")
	}
	root = filepath.Join(t.TempDir(), "private's #source ?")
	home = filepath.Join(t.TempDir(), "private's continuation")
	if err := os.MkdirAll(filepath.Join(root, "conversations"), 0700); err != nil {
		t.Fatal(err)
	}
	db = filepath.Join(root, "conversations", "s1.db")
	sql(t, db, "CREATE TABLE messages(body);INSERT INTO messages VALUES ('synthetic-secret');")
	sql(t, filepath.Join(root, summaryFile), summarySchema+
		"INSERT INTO conversation_summaries(conversation_id,title,last_modified_time,last_user_input_time,workspace_uris,raw_summary) VALUES ('s1','synthetic-secret','2026','2026','file:///repo',X'0102'),('other','other','2026','2026','file:///other',NULL);")
	return
}

func contents(t *testing.T, path string) []byte {
	t.Helper()
	b, e := os.ReadFile(path)
	if e != nil {
		t.Fatal(e)
	}
	return b
}

func TestSnapshotRetryAndResume(t *testing.T) {
	root, home, db := fixture(t)
	ctx := t.Context()
	store := Conversations{}
	src := filepath.Join(root, summaryFile)
	before, summary := contents(t, db), contents(t, src)
	row, err := store.Lookup(ctx, root, "s1")
	if err != nil {
		t.Fatal(err)
	}
	local := filepath.Join(home, ".gemini", "antigravity-cli")
	copied := filepath.Join(local, "conversations", "s1.db")
	// Fail the summary transaction after snapshotting by simulating a scope change.
	wrong := row
	wrong.WorkspaceURIs = "file:///other"
	if err = store.ImportSnapshot(ctx, root, home, wrong); err == nil {
		t.Fatal("scope change accepted")
	}
	if _, e := os.Stat(copied); !os.IsNotExist(e) {
		t.Fatal("partial continuation")
	}
	if err = store.ImportSnapshot(ctx, root, home, row); err != nil {
		t.Fatal(err)
	}
	if info, e := os.Stat(copied); e != nil || info.Mode().Perm() != 0600 {
		t.Fatal("snapshot permissions")
	}
	if sql(t, copied, "SELECT body FROM messages;") != "synthetic-secret" {
		t.Fatal("snapshot differs")
	}
	sql(t, copied, "INSERT INTO messages VALUES('new');")
	if err = store.ImportSnapshot(ctx, root, home, row); err != nil {
		t.Fatal(err)
	}
	if sql(t, copied, "SELECT count(*) FROM messages;") != "2" {
		t.Fatal("overwrote resumed session")
	}
	if sql(t, filepath.Join(local, summaryFile), "SELECT count(*),conversation_id,hex(raw_summary) FROM conversation_summaries;") != "1|s1|0102" {
		t.Fatal("duplicate, foreign or incomplete summary")
	}
	if !bytes.Equal(before, contents(t, db)) || !bytes.Equal(summary, contents(t, src)) {
		t.Fatal("source modified")
	}
}

func TestSessionErrors(t *testing.T) {
	ctx := t.Context()
	store := Conversations{}
	empty := t.TempDir()
	if _, err := store.List(ctx, empty); !errors.Is(err, errMissing) {
		t.Fatal(err)
	}
	if _, err := os.Stat(filepath.Join(empty, summaryFile)); !os.IsNotExist(err) {
		t.Fatal("created source")
	}
	root, home, db := fixture(t)
	row, e := store.Lookup(ctx, root, "s1")
	if e != nil {
		t.Fatal(e)
	}
	cancelled, cancel := context.WithCancel(ctx)
	cancel()
	if e = store.ImportSnapshot(cancelled, root, home, row); !errors.Is(e, context.Canceled) {
		t.Fatal(e)
	}
	t.Run("missing-cli", func(t *testing.T) {
		t.Setenv("PATH", t.TempDir())
		if err := store.ImportSnapshot(ctx, root, home, row); !errors.Is(err, errUnavailable) {
			t.Fatal(err)
		}
	})
	if err := os.WriteFile(db, []byte(strings.Repeat("synthetic-secret", 100)), 0600); err != nil {
		t.Fatal(err)
	}
	before := contents(t, db)
	err := store.ImportSnapshot(ctx, root, home, row)
	if !errors.Is(err, errCorrupt) || strings.Contains(err.Error(), "synthetic") || strings.Contains(err.Error(), "private") || !bytes.Equal(before, contents(t, db)) {
		t.Fatal("unsafe corruption handling")
	}
	if _, e = os.Stat(filepath.Join(home, ".gemini", "antigravity-cli", "conversations", "s1.db")); !os.IsNotExist(e) {
		t.Fatal("invalid backup published")
	}
}

func TestSessionLocked(t *testing.T) {
	root, home, db := fixture(t)
	ctx, cancel := context.WithTimeout(t.Context(), 10*time.Second)
	defer cancel()
	store := Conversations{}
	row, e := store.Lookup(ctx, root, "s1")
	if e != nil {
		t.Fatal(e)
	}
	cmd := exec.CommandContext(ctx, "sqlite3", "-init", os.DevNull, db)
	stdin, err := cmd.StdinPipe()
	if err != nil {
		t.Fatal(err)
	}
	stdout, err := cmd.StdoutPipe()
	if err != nil {
		t.Fatal(err)
	}
	if e := cmd.Start(); e != nil {
		t.Fatal(e)
	}
	defer func() {
		if cmd.ProcessState == nil {
			stdin.Close()
			cmd.Wait()
		}
	}()
	fmt.Fprintln(stdin, "BEGIN EXCLUSIVE;\n.print locked")
	if line, _ := bufio.NewReader(stdout).ReadString('\n'); strings.TrimSpace(line) != "locked" {
		t.Fatal("lock fixture")
	}
	short, stop := context.WithTimeout(ctx, 150*time.Millisecond)
	defer stop()
	if err := store.ImportSnapshot(short, root, home, row); !errors.Is(err, context.DeadlineExceeded) {
		t.Fatal(err)
	}
	if err := store.ImportSnapshot(ctx, root, home, row); !errors.Is(err, errBusy) {
		t.Fatal(err)
	}
	stdin.Close()
	if err := cmd.Wait(); err != nil {
		t.Fatal(err)
	}
	if err := store.ImportSnapshot(ctx, root, home, row); err != nil {
		t.Fatal(err)
	}
}

func TestLegacySnapshotAndSourceAlias(t *testing.T) {
	root, home, db := fixture(t)
	store := Conversations{}
	row, e := store.Lookup(t.Context(), root, "s1")
	if e != nil {
		t.Fatal(e)
	}
	local := filepath.Join(home, ".gemini", "antigravity-cli")
	if err := os.MkdirAll(local, 0700); err != nil {
		t.Fatal(err)
	}
	alias := filepath.Join(local, summaryFile)
	src := filepath.Join(root, summaryFile)
	if err := os.Link(src, alias); err != nil {
		t.Fatal(err)
	}
	before := contents(t, src)
	if err := store.ImportSnapshot(t.Context(), root, home, row); err == nil || !bytes.Equal(before, contents(t, src)) {
		t.Fatal("source alias accepted")
	}
	if err := os.Remove(alias); err != nil {
		t.Fatal(err)
	}
	if err := os.Remove(db); err != nil {
		t.Fatal(err)
	}
	legacy := filepath.Join(root, "conversations", "s1.pb")
	if err := os.WriteFile(legacy, []byte("legacy"), 0600); err != nil {
		t.Fatal(err)
	}
	if err := store.ImportSnapshot(t.Context(), root, home, row); err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(contents(t, legacy), contents(t, filepath.Join(local, "conversations", "s1.pb"))) {
		t.Fatal("legacy import")
	}
}
