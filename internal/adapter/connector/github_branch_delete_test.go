package connector

import (
	"context"
	"net/http"
	"net/http/httptest"
	"sync/atomic"
	"testing"

	"github.com/sayaya1090/nerv/internal/adapter/config"
	"github.com/sayaya1090/nerv/internal/core/zone"
)

func TestGitHubConnectorDeleteBranchOnlyAllowsNervPrefixAndIsIdempotent(t *testing.T) {
	ctx := context.Background()
	var calls atomic.Int32
	var nextStatus atomic.Int32
	nextStatus.Store(http.StatusNoContent)

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		calls.Add(1)
		if r.Method != http.MethodDelete || r.URL.Path != "/repos/acme/nerv/git/refs/heads/nerv/case-48" {
			t.Errorf("unexpected request: %s %s", r.Method, r.URL.Path)
			w.WriteHeader(http.StatusBadRequest)
			return
		}
		w.WriteHeader(int(nextStatus.Load()))
	}))
	defer srv.Close()

	t.Setenv("TEST_GH_DEL_BR_TOKEN", "ghs_test_del")
	conn, err := NewGitHubConnector(config.IntegrationProfile{
		Name:              "gh-nerv",
		Provider:          "github",
		Repo:              "acme/nerv",
		Zone:              zone.Secure,
		APIBaseURL:        srv.URL,
		AuthEnv:           "TEST_GH_DEL_BR_TOKEN",
		AllowOutboundPush: true,
	}, true)
	if err != nil {
		t.Fatal(err)
	}

	// Protected/non-nerv branches must be refused fail-closed without HTTP call
	for _, bad := range []string{"main", "master", "feature/foo", "nerv/../main", ""} {
		if err := conn.DeleteBranch(ctx, bad); err == nil {
			t.Fatalf("expected DeleteBranch(%q) to be refused", bad)
		}
	}
	if calls.Load() != 0 {
		t.Fatalf("expected 0 HTTP calls for refused branches, got %d", calls.Load())
	}

	// 204 No Content -> success
	if err := conn.DeleteBranch(ctx, "nerv/case-48"); err != nil {
		t.Fatalf("DeleteBranch 204 failed: %v", err)
	}
	// 404 Not Found & 422 Unprocessable Entity (already auto-deleted by GitHub) -> idempotent success
	nextStatus.Store(http.StatusNotFound)
	if err := conn.DeleteBranch(ctx, "nerv/case-48"); err != nil {
		t.Fatalf("DeleteBranch 404 should be idempotent, got: %v", err)
	}
	nextStatus.Store(http.StatusUnprocessableEntity)
	if err := conn.DeleteBranch(ctx, "nerv/case-48"); err != nil {
		t.Fatalf("DeleteBranch 422 should be idempotent, got: %v", err)
	}
	if calls.Load() != 3 {
		t.Fatalf("expected 3 DELETE calls, got %d", calls.Load())
	}
}
