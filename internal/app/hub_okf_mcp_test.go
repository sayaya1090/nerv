package app

import (
	"encoding/json"
	"strings"
	"testing"

	"github.com/sayaya1090/nerv/internal/adapter/declass"
	"github.com/sayaya1090/nerv/internal/adapter/store/jsonl"
	"github.com/sayaya1090/nerv/internal/core/archetype"
	"github.com/sayaya1090/nerv/internal/core/workspace"
	"github.com/sayaya1090/nerv/internal/core/zone"
)

func TestHubOKFMCP(t *testing.T) {
	store, err := jsonl.New(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	s := NewService(store, declass.New())
	s.artifacts = store
	s.WithWorkspaces(map[string]workspace.Workspace{"alpha": {ID: "alpha", Name: "Alpha"}})
	seat := archetype.Seat{SeatID: "magi", Zone: zone.Secure}
	admin := WithMCPCallerScope(t.Context(), MCPCallerScope{WorkspaceID: "alpha", Role: "admin"})
	operator := WithMCPCallerScope(t.Context(), MCPCallerScope{WorkspaceID: "alpha", Role: "operator"})
	pub := json.RawMessage(`{"name":"okf/runbook","content":"---\ntype: incident\nx-nerv: {role: admin, error_code: endpoint_missing}\n---\n# Runbook"}`)
	if _, err := s.mcpHubPublishArtifact(admin, seat, pub); err != nil {
		t.Fatal(err)
	}
	for _, args := range []string{strings.Replace(string(pub), "runbook", "runbook@v1", 1), strings.Replace(string(pub), "Runbook", "password: hidden", 1)} {
		if _, err := s.mcpHubPublishArtifact(admin, seat, json.RawMessage(args)); err == nil {
			t.Fatal("unsafe write")
		}
	}
	if _, err := s.mcpHubPublishArtifact(operator, seat, json.RawMessage(strings.Replace(string(pub), "admin", "viewer", 1))); err == nil {
		t.Fatal("restricted update")
	}
	query := json.RawMessage(`{"query":"endpoint_missing"}`)
	for _, allowed := range []bool{true, false} {
		ctx := operator
		if allowed {
			ctx = admin
		}
		result, err := s.mcpHubOverview(ctx, seat, query)
		if err != nil || (result.(map[string]any)["count"] == 1) != allowed {
			t.Fatalf("search: %v %v", result, err)
		}
		row, err := s.mcpHubOverview(ctx, seat, json.RawMessage(`{"artifact_uri":"okf/runbook@v1"}`))
		if (err == nil) != allowed || allowed && row.(map[string]any)["content"] != "# Runbook" {
			t.Fatalf("read: %v %v", row, err)
		}
	}
}
