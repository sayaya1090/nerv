package jsonl

import (
	"context"
	"errors"
	"os"
	"testing"

	"github.com/sayaya1090/nerv/internal/core/zone"
	"github.com/sayaya1090/nerv/internal/port"
)

func TestFeatureSettingsCAS(t *testing.T) {
	dir := t.TempDir()
	a, err := New(dir)
	if err != nil {
		t.Fatal(err)
	}
	b, err := New(dir)
	if err != nil {
		t.Fatal(err)
	}
	scope := port.FeatureScope{Node: "one", Zone: zone.Secure, Workspace: "team"}
	ctx := t.Context()
	results := make(chan error, 2)
	start := make(chan struct{})
	for i, store := range []*Store{a, b} {
		go func() {
			<-start
			id := []string{"repo", "seats"}[i]
			results <- store.CommitFeatures(ctx, port.SettingsSnapshot{Scope: scope, Schema: 1, Generation: 1, Features: map[string]port.FeatureSettings{id: {Revision: 1, Version: "1.0.0"}}})
		}()
	}
	close(start)
	first, second := <-results, <-results
	if first != nil {
		first, second = second, first
	}
	if first != nil || !errors.Is(second, port.ErrSettingsConflict) {
		t.Fatal(first, second)
	}
	current, err := b.ReadFeatures(ctx, scope)
	if err != nil || len(current.Features) != 1 || current.Generation != 1 {
		t.Fatal(current, err)
	}
	for _, other := range []port.FeatureScope{
		{Node: "two", Zone: zone.Secure, Workspace: "team"},
		{Node: "one", Zone: zone.Open, Workspace: "team"},
		{Node: "one", Zone: zone.Secure, Workspace: "other"},
	} {
		if v, e := a.ReadFeatures(ctx, other); e != nil || len(v.Features) != 0 {
			t.Fatal(other, v, e)
		}
	}
	path := a.featurePath(scope)
	before, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	current.Generation++
	current.Schema = 2
	if a.CommitFeatures(ctx, current) == nil {
		t.Fatal("unknown migration accepted")
	}
	current.Schema = 1
	cancelled, cancel := context.WithCancel(ctx)
	cancel()
	if a.CommitFeatures(cancelled, current) == nil {
		t.Fatal("cancelled save")
	}
	if after, e := os.ReadFile(path); e != nil || string(after) != string(before) {
		t.Fatal("partial replace")
	}
	if err = os.WriteFile(path, []byte("damaged"), 0600); err != nil {
		t.Fatal(err)
	}
	if b.CommitFeatures(ctx, current) == nil {
		t.Fatal("damaged state overwritten")
	}
}
