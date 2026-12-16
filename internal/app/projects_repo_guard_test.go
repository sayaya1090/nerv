package app

import (
	"context"
	"strings"
	"testing"

	"github.com/sayaya1090/nerv/internal/core/delivery"
	"github.com/sayaya1090/nerv/internal/core/zone"
)

func TestResolveReleaseDefaultsFromProject_RepoGuard(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	svc := &Service{
		projects: map[string]delivery.Project{
			"prod-stage": {
				ProjectID:          "prod-stage",
				Name:               "Production",
				Zone:               zone.Secure,
				RepoID:             "nerv",
				DefaultEnvironment: "production",
				DefaultStrategy:    "rolling",
			},
		},
	}

	t.Run("populates empty target_repo_id from deployment stage", func(t *testing.T) {
		rel := &delivery.Release{
			ReleaseID:    "REL-1",
			Zone:         zone.Secure,
			TargetRepoID: "",
		}
		if err := svc.ResolveReleaseDefaultsFromProject(ctx, "prod-stage", rel, "", ""); err != nil {
			t.Fatalf("expected empty target_repo_id to inherit stage repo_id, got error: %v", err)
		}
		if rel.TargetRepoID != "nerv" {
			t.Fatalf("expected target_repo_id=%q, got %q", "nerv", rel.TargetRepoID)
		}
	})

	t.Run("allows matching repo_id", func(t *testing.T) {
		rel := &delivery.Release{
			ReleaseID:    "REL-2",
			Zone:         zone.Secure,
			TargetRepoID: "nerv",
		}
		if err := svc.ResolveReleaseDefaultsFromProject(ctx, "prod-stage", rel, "", ""); err != nil {
			t.Fatalf("expected matching repo_id to be allowed, got error: %v", err)
		}
	})

	t.Run("rejects mismatched repo_id with concrete repo and target values", func(t *testing.T) {
		rel := &delivery.Release{
			ReleaseID:    "REL-3",
			Zone:         zone.Secure,
			TargetRepoID: "other-repo",
		}
		err := svc.ResolveReleaseDefaultsFromProject(ctx, "prod-stage", rel, "", "")
		if err == nil {
			t.Fatalf("expected repo mismatch error, got nil")
		}
		msg := err.Error()
		for _, want := range []string{"other-repo", "prod-stage", "nerv", "does not match deployment target"} {
			if !strings.Contains(msg, want) {
				t.Fatalf("expected error %q to contain %q", msg, want)
			}
		}
	})
}
