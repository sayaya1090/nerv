package app

import (
	"context"
	"path/filepath"
	"strings"
	"testing"

	"github.com/sayaya1090/nerv/internal/adapter/store/jsonl"
	"github.com/sayaya1090/nerv/internal/core/caseflow"
	"github.com/sayaya1090/nerv/internal/core/zone"
)

func TestParseExtendMinutesOption_AndBounds(t *testing.T) {
	t.Parallel()
	valid := map[string]int{
		"extend_15m":   15,
		"extend_30m":   30,
		"extend_60m":   60,
		"extend_180m":  180,
		"extend_360m":  360,
		"extend_1440m": 1440,
	}
	for opt, want := range valid {
		got, ok := ParseExtendMinutesOption(opt)
		if !ok || got != want {
			t.Fatalf("ParseExtendMinutesOption(%q) = (%d, %v), want (%d, true)", opt, got, ok, want)
		}
	}
	invalid := []string{"", "extend_0m", "extend_1441m", "extend_-10m", "extend_abc", "defer", "abort_case"}
	for _, opt := range invalid {
		if got, ok := ParseExtendMinutesOption(opt); ok || got != 0 {
			t.Fatalf("ParseExtendMinutesOption(%q) = (%d, %v), want (0, false)", opt, got, ok)
		}
	}
}

func TestPauseForCaseTime_MultiOptionsAndBackwardCompatExtend15m(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	store, err := jsonl.New(filepath.Join(t.TempDir(), "state"))
	if err != nil {
		t.Fatal(err)
	}
	svc := NewService(store, nil)

	// 1. Multi-option pauseForCaseTime exposes 30m/60m/180m/360m and resolves extend_180m cleanly.
	c1, err := svc.OpenCaseWithOptions(ctx, OpenCaseOptions{
		ID:         "CASE-BUD-1",
		Goal:       "Long benchmark",
		Zone:       zone.Secure,
		MaxMinutes: 45,
		MaxCostUSD: 2.0,
	})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := svc.pauseForCaseTime(ctx, c1, "builder", "default", 45); err != nil {
		t.Fatalf("pauseForCaseTime: %v", err)
	}
	loaded, err := svc.LoadCase(ctx, c1.ID)
	if err != nil {
		t.Fatal(err)
	}
	var decID string
	for id, d := range loaded.Decisions {
		if d.Kind == caseflow.KindBudgetTripped {
			decID = id
			if d.Recommendation != "extend_60m" {
				t.Fatalf("expected recommendation extend_60m, got %q", d.Recommendation)
			}
			if len(d.Options) != 4 {
				t.Fatalf("expected 4 extension options (30m/60m/180m/360m), got %d", len(d.Options))
			}
		}
	}
	if decID == "" {
		t.Fatal("expected budget tripped decision")
	}
	if err := svc.ResolveDecision(ctx, c1.ID, decID, "extend_180m"); err != nil {
		t.Fatalf("ResolveDecision(extend_180m): %v", err)
	}
	after, err := svc.LoadCase(ctx, c1.ID)
	if err != nil {
		t.Fatal(err)
	}
	if after.Appetite.MaxMinutes != 45+180 {
		t.Fatalf("MaxMinutes after extend_180m = %d, want %d", after.Appetite.MaxMinutes, 45+180)
	}

	// 2. Legacy extend_15m resolution remains backward-compatible.
	c2, err := svc.OpenCaseWithOptions(ctx, OpenCaseOptions{
		ID:         "CASE-BUD-2",
		Goal:       "Legacy extend_15m compat",
		Zone:       zone.Secure,
		MaxMinutes: 45,
		MaxCostUSD: 2.0,
	})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := svc.pauseForCaseTime(ctx, c2, "builder", "default", 45); err != nil {
		t.Fatal(err)
	}
	loaded2, _ := svc.LoadCase(ctx, c2.ID)
	var decID2 string
	for id, d := range loaded2.Decisions {
		if d.Kind == caseflow.KindBudgetTripped {
			decID2 = id
		}
	}
	if err := svc.ResolveDecision(ctx, c2.ID, decID2, "extend_15m"); err != nil {
		t.Fatalf("ResolveDecision(extend_15m) compat failed: %v", err)
	}
	after2, _ := svc.LoadCase(ctx, c2.ID)
	if after2.Appetite.MaxMinutes != 60 {
		t.Fatalf("MaxMinutes after extend_15m = %d, want 60", after2.Appetite.MaxMinutes)
	}
}

func TestExtendCaseBudget_PersistsAndValidatesBounds(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	store, err := jsonl.New(filepath.Join(t.TempDir(), "state"))
	if err != nil {
		t.Fatal(err)
	}
	svc := NewService(store, nil)

	c, err := svc.OpenCaseWithOptions(ctx, OpenCaseOptions{
		ID:         "CASE-EXT-1",
		Goal:       "Proactive benchmark extension",
		Zone:       zone.Secure,
		MaxMinutes: 45,
		MaxCostUSD: 2.0,
	})
	if err != nil {
		t.Fatal(err)
	}

	// Bounds check.
	if _, err := svc.ExtendCaseBudget(ctx, c.ID, 0); err == nil {
		t.Fatal("expected error for addMinutes=0")
	}
	if _, err := svc.ExtendCaseBudget(ctx, c.ID, MaxBudgetExtendMinutes+1); err == nil {
		t.Fatal("expected error for addMinutes > MaxBudgetExtendMinutes")
	}

	// Proactive +360m extension persists across LoadCase replay.
	updated, err := svc.ExtendCaseBudget(ctx, c.ID, 360)
	if err != nil {
		t.Fatalf("ExtendCaseBudget(360): %v", err)
	}
	if updated.Appetite.MaxMinutes != 405 {
		t.Fatalf("returned MaxMinutes = %d, want 405", updated.Appetite.MaxMinutes)
	}
	reloaded, err := svc.LoadCase(ctx, c.ID)
	if err != nil {
		t.Fatal(err)
	}
	if reloaded.Appetite.MaxMinutes != 405 {
		t.Fatalf("reloaded MaxMinutes = %d, want 405", reloaded.Appetite.MaxMinutes)
	}
	if strings.TrimSpace(string(reloaded.State)) != string(c.State) {
		t.Fatalf("proactive extension must preserve state %q, got %q", c.State, reloaded.State)
	}
}
