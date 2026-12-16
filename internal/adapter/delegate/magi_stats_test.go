package delegate

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/sayaya1090/nerv/internal/core/workspace"
	"github.com/sayaya1090/nerv/internal/core/zone"
)

func TestMagiStatsIsolationAndRotation(t *testing.T) {
	t.Parallel()
	root := t.TempDir()
	m := MagiStats{StateRoot: root}
	since := time.Now().UTC().Truncate(time.Second)
	until := since.Add(time.Hour)
	seats := []string{"a"}
	list := m.ListSpecializedSessionStats
	if _, err := list(t.Context(), zone.Secure, "one", seats, since, until); err == nil {
		t.Fatal("missing directory reported as supported")
	}
	path := func(z zone.Zone, seat, session string) string {
		return filepath.Join(root, "session-homes", string(z), "magi-"+seat, session, ".magi-data", "reader-stats-v1")
	}
	id := workspace.SeatSessionID("one", "a")
	dir := path(zone.Secure, "a", id)
	rotated := path(zone.Secure, "a", id+"-r12ab")
	put := func(d string, n int, at time.Time, fields string) string {
		t.Helper()
		if err := os.MkdirAll(d, 0700); err != nil {
			t.Fatal(err)
		}
		run := fmt.Sprintf("%024x", n)
		body := fmt.Sprintf(`{"version":1,"run":"%s","key":"aaaaaaaaaaaaaaaaaaaaaaaa","topic":"bbbbbbbbbbbbbbbbbbbbbbbb","at":"%s",%s}`, run, at.Format(time.RFC3339), fields)
		name := filepath.Join(d, run+".json")
		if err := os.WriteFile(name, []byte(body), 0600); err != nil {
			t.Fatal(err)
		}
		return name
	}
	const normal = `"tokens":10,"estimated_usd":0.01`
	put(dir, 1, since, normal)
	put(rotated, 1, since, normal)
	put(rotated, 2, since.Add(time.Minute), normal+`,"reused":true,"interrupted":true,"areas":["111111111111111111111111","222222222222222222222222"]`)
	put(dir, 3, until, normal)
	put(dir, 4, since.Add(-time.Second), normal)
	put(dir, 5, since, normal+`,"evidence":["private text"]`)
	put(dir, 6, since, `"tokens":-1`)
	put(dir, 7, since, normal+strings.Repeat(" ", 4096))
	for _, d := range []string{path(zone.Open, "a", id), path(zone.Secure, "b", id), path(zone.Secure, "a", "personal"), path(zone.Secure, "a", id+"-extra"), path(zone.Secure, "a", workspace.SeatSessionID("two", "a"))} {
		file := put(d, 8, since, normal)
		if strings.Contains(d, "personal") {
			if err := os.Symlink(file, filepath.Join(dir, filepath.Base(file))); err != nil {
				t.Fatal(err)
			}
			if err := os.Symlink(filepath.Dir(filepath.Dir(d)), filepath.Dir(filepath.Dir(path(zone.Secure, "a", id+"-r1")))); err != nil {
				t.Fatal(err)
			}
		}
	}
	rows, err := list(t.Context(), zone.Secure, "one", seats, since, until)
	if err != nil || len(rows) != 1 || rows[0].TokensUsed != 20 || rows[0].CostUSD == nil || *rows[0].CostUSD != 0.02 || rows[0].ReuseCount != 1 || rows[0].RunCount != 2 || rows[0].CreationCount != 1 || rows[0].InterruptedCount != 1 || len(rows[0].Areas) != 2 {
		t.Fatal(err, rows)
	}
	later, err := list(t.Context(), zone.Secure, "one", seats, since.Add(time.Second), until)
	if err != nil || len(later) != 1 || later[0].CreationCount != 0 || later[0].RunCount != 1 || later[0].ReuseCount != 1 || later[0].CostUSD == nil || *later[0].CostUSD != 0.01 {
		t.Fatal(err, later)
	}
	put(dir, 9, since, `"reused":true`)
	rows, err = list(t.Context(), zone.Secure, "one", seats, since, until)
	if err != nil || len(rows) != 1 || rows[0].TokensUsed != 0 || rows[0].CostUSD != nil || rows[0].ReuseCount != 2 {
		t.Fatal(err, rows)
	}
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	if _, err := list(ctx, zone.Secure, "one", seats, since, until); err != context.Canceled {
		t.Fatal(err)
	}
}
