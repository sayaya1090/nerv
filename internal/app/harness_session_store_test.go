package app

import (
	"context"
	"errors"
	"github.com/sayaya1090/nerv/internal/adapter/sessionstore"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"testing"

	"github.com/sayaya1090/nerv/internal/core/archetype"
	"github.com/sayaya1090/nerv/internal/core/zone"
	"github.com/sayaya1090/nerv/internal/port"
)

// No database, runtime binary or real user session is required.
type memorySessions struct {
	row            port.NativeSession
	reads, imports int
	fail           bool
	home           string
}

func (m *memorySessions) List(context.Context, string) ([]port.NativeSession, error) {
	m.reads++
	return []port.NativeSession{m.row}, nil
}
func (m *memorySessions) Lookup(context.Context, string, string) (port.NativeSession, error) {
	m.reads++
	return m.row, nil
}
func (m *memorySessions) ImportSnapshot(_ context.Context, _ string, home string, _ port.NativeSession) error {
	m.imports++
	if m.fail {
		return errors.New("interrupted")
	}
	m.home = home
	return nil
}

func TestSessionStoreAlternative(t *testing.T) {
	t.Setenv("PATH", t.TempDir())
	repo := canonicalRepoPath(t.TempDir())
	m := &memorySessions{row: port.NativeSession{ID: "s1", Title: "example", WorkspaceURIs: (&url.URL{Scheme: "file", Path: repo}).String()}}
	svc := NewService(nil, nil).WithHomeDir(t.TempDir()).WithRepos(map[string]string{"one": repo, "two": t.TempDir()}).WithSessionStores(map[string]port.SessionCatalog{"agy": m})
	svc.stateRoot = t.TempDir()
	seat := archetype.Seat{SeatID: "worker", Delegate: "agy", Zone: zone.Open, RepoID: "one"}
	ctx := t.Context()
	if ok, _ := svc.StageExistingHarnessSession(ctx, seat, "s1", repo); ok || len(svc.DiscoverHarnessSessions(ctx, seat)) != 0 || m.reads != 0 {
		t.Fatal("open zone accessed host")
	}
	seat.Zone = zone.Secure
	seat.RepoID = "two"
	if ok, _ := svc.StageExistingHarnessSession(ctx, seat, "s1", repo); ok || len(svc.DiscoverHarnessSessions(ctx, seat)) != 0 || m.imports != 0 {
		t.Fatal("foreign repository")
	}
	seat.RepoID = "one"
	if got := svc.DiscoverHarnessSessions(ctx, seat); len(got) != 1 || got[0].SessionID != "s1" {
		t.Fatal("discovery")
	}
	if ok, _ := svc.StageExistingHarnessSession(ctx, seat, "s2", repo); ok || m.imports != 0 {
		t.Fatal("wrong session ID")
	}
	m.fail = true
	if ok, _ := svc.StageExistingHarnessSession(ctx, seat, "s1", repo); ok || svc.hasPersistedNativeConsultSession(seat, "s1") {
		t.Fatal("partial binding")
	}
	m.fail = false
	for range 2 {
		if ok, syncBack := svc.StageExistingHarnessSession(ctx, seat, "s1", repo); !ok || syncBack != nil {
			t.Fatal("resume failed")
		}
	}
	if m.imports != 2 || m.home != svc.resolveSeatSessionHome(seat, "s1") {
		t.Fatal("repeated import or wrong destination")
	}
	if _, err := os.Stat(filepath.Join(m.home, ".nerv-session-binding.json")); err != nil {
		t.Fatal(err)
	}
}

func TestNativeSessionResumeFromSnapshot(t *testing.T) {
	if _, err := exec.LookPath("sqlite3"); err != nil {
		t.Skip("sqlite3 unavailable")
	}
	ctx := t.Context()
	home := t.TempDir()
	root := filepath.Join(home, ".gemini", "antigravity-cli")
	if err := os.MkdirAll(filepath.Join(root, "conversations"), 0700); err != nil {
		t.Fatal(err)
	}
	repo := canonicalRepoPath(t.TempDir())
	uri := (&url.URL{Scheme: "file", Path: repo}).String()
	query := func(path, stmt string) string {
		t.Helper()
		b, e := exec.CommandContext(ctx, "sqlite3", "-init", os.DevNull, path, stmt).Output()
		if e != nil {
			t.Fatal(e)
		}
		return string(b)
	}
	query(filepath.Join(root, "conversation_summaries.db"), "create table conversation_summaries(conversation_id text primary key,title,preview,last_modified_time,workspace_uris,parent_conversation_id,nesting_depth,killed); insert into conversation_summaries values('s1','test','','2026-01-01','"+uri+"','',0,0);")
	src := filepath.Join(root, "conversations", "s1.db")
	query(src, "create table history(id);insert into history values(1);")
	state := t.TempDir()
	newService := func() *Service {
		s := NewService(nil, nil).WithHomeDir(home).WithRepos(map[string]string{"one": repo}).WithSessionStores(sessionstore.Local())
		s.stateRoot = state
		return s
	}
	seat := archetype.Seat{SeatID: "worker", Delegate: "agy", Zone: zone.Secure, RepoID: "one"}
	svc := newService()
	if ok, _ := svc.StageExistingHarnessSession(ctx, seat, "s1", repo); !ok {
		t.Fatal("initial import")
	}
	local := filepath.Join(svc.resolveSeatSessionHome(seat, "s1"), ".gemini", "antigravity-cli", "conversations", "s1.db")
	query(local, "insert into history values(2);")
	if ok, _ := newService().StageExistingHarnessSession(ctx, seat, "s1", repo); !ok {
		t.Fatal("restart")
	}
	if query(src, "select count(*) from history;") != "1\n" || query(local, "select count(*) from history;") != "2\n" {
		t.Fatal("lost continuation or wrote back to source")
	}
}
