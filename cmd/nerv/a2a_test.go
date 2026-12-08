package main

import (
	"net/http/httptest"
	"testing"

	"github.com/sayaya1090/nerv/internal/adapter/delegate"
)

func TestCmdA2ACardFetchesBridgeAgentCard(t *testing.T) {
	del := delegate.NewCLIDelegate(delegate.Config{Harness: "agy"})
	srv := httptest.NewServer(delegate.NewA2ABridgeServer(del, "", "cli-secret", "cli test bridge"))
	defer srv.Close()

	t.Setenv("TEST_CLI_A2A_TOKEN", "cli-secret")
	if code := cmdA2ACard([]string{"-url", srv.URL, "-token-env", "TEST_CLI_A2A_TOKEN"}); code != 0 {
		t.Fatalf("expected exit 0 from cmdA2ACard, got %d", code)
	}
	if code := cmdA2ACard([]string{"-url", srv.URL}); code == 0 {
		t.Fatalf("expected non-zero exit when auth token missing")
	}
}
