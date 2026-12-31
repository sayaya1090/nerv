package engine_test

import (
	"errors"
	"github.com/sayaya1090/nerv/internal/adapter/delegate"
	"github.com/sayaya1090/nerv/internal/adapter/engine"
	"github.com/sayaya1090/nerv/internal/port"
	"testing"
)

func TestRuntimeRegistration(t *testing.T) {
	opts := engine.Options{ConsultOnly: true, StateDir: t.TempDir(), RuntimeSlots: map[string]func(*delegate.RuntimeSlot){"codex": nil, "opencode": nil, "magi": nil, "example": nil}}
	ds := engine.BuildDelegates(opts, nil, "", nil)
	for k := range opts.RuntimeSlots {
		d := ds[k]
		if _, err := d.Probe(t.Context()); !errors.Is(err, delegate.ErrRuntimeUnavailable) {
			t.Fatal(k, err)
		}
		if _, err := d.Execute(t.Context(), port.ExecuteRequest{}); !errors.Is(err, delegate.ErrConsultOnlySurface) {
			t.Fatal(k, err)
		}
	}
	for _, k := range []string{"agy", "claude"} {
		if ds[k] == nil {
			t.Fatal(k)
		}
	}
}
