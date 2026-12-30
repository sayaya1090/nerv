package app

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"testing"
	"time"

	"github.com/sayaya1090/nerv/internal/core/archetype"
	"github.com/sayaya1090/nerv/internal/core/zone"
)

// Resolving a target in a case without a dock collector cannot confirm display.
func TestGuideBackmergeWithoutDock(t *testing.T) {
	s := new(Service)
	raw := json.RawMessage(`{"commands":[{"type":"highlight","action_id":"release.backmerge","target_id":"REL-42"}]}`)
	res, handled, err := s.handleSystemMCP(t.Context(), archetype.Seat{Zone: zone.Secure}, "nerv_ui_guide", raw)
	if err != nil || !handled {
		t.Fatalf("MCP handler: %v", err)
	}
	result := res.(map[string]any)
	cmds := result["commands"].([]UICommand)
	replies := result["results"].([]GuideResult)
	if result["queued"] != 0 || len(cmds) != 1 || len(replies) != 1 ||
		cmds[0].Path != "/releases/REL-42" || cmds[0].CommandID == "" ||
		replies[0].CommandID != cmds[0].CommandID || replies[0].Status != "not_queued" {
		t.Fatalf("unexpected guide result: %v", result)
	}
}

// Run after assembleConsole and demo/build-demo.mjs build/console build/nerv /nerv.
// The static demo replaces the provider and socket transport. The real MCP
// handler and the rendered console must agree on both command IDs and targets.
func TestGuideMCPBrowser(t *testing.T) {
	if os.Getenv("NERV_GUIDE_BROWSER") != "1" {
		t.Skip("set NERV_GUIDE_BROWSER=1 with demo and Playwright installed")
	}
	ui := filepath.Join("..", "..", "clients", "web", "ui")
	demo := filepath.Join(ui, "build", "nerv")
	if _, err := os.Stat(filepath.Join(demo, "index.html")); err != nil {
		t.Fatal(err)
	}
	server := httptest.NewServer(http.StripPrefix("/nerv/", http.FileServer(http.Dir(demo))))
	defer server.Close()
	for _, locale := range []string{"ko", "en"} {
		t.Run(locale, func(t *testing.T) {
			ctx, cancel := context.WithTimeout(t.Context(), 45*time.Second)
			defer cancel()
			s := new(Service)
			col := &uiCommandCollector{live: true, onAdd: func(_ int, cmds []UICommand) {
				data, err := json.Marshal(cmds)
				if err != nil {
					t.Fatal(err)
				}
				cmd := exec.CommandContext(ctx, "node", filepath.Join(ui, "test", "guide-mcp-browser.cjs"), server.URL+"/nerv/", locale, string(data))
				cmd.Stderr = os.Stderr
				out, err := cmd.Output()
				if err != nil {
					t.Fatal(err)
				}
				var replies []GuideResult
				if err = json.Unmarshal(out, &replies); err != nil {
					t.Fatal(err)
				}
				if len(replies) != len(cmds) {
					t.Fatal("incomplete browser response")
				}
				for _, reply := range replies {
					s.AcknowledgeGuide(reply)
				}
			}}
			raw := json.RawMessage(`{"commands":[{"type":"highlight","action_id":"settings.packages"},{"type":"highlight","action_id":"release.backmerge","target_id":"REL-2026.12.30-v0.10.108"}]}`)
			res, handled, err := s.handleSystemMCP(withUICommandCollector(ctx, col), archetype.Seat{Zone: zone.Secure}, "nerv_ui_guide", raw)
			if err != nil || !handled {
				t.Fatalf("MCP handler: %v", err)
			}
			result := res.(map[string]any)
			data, _ := json.Marshal(result)
			t.Logf("nerv_ui_guide %s", data)
			commands := result["commands"].([]UICommand)
			replies := result["results"].([]GuideResult)
			if result["queued"] != 2 || len(commands) != 2 || len(replies) != 2 {
				t.Fatal("missing guide command")
			}
			for i, reply := range replies {
				if reply.Status != "success" || reply.CommandID == "" || reply.CommandID != commands[i].CommandID {
					t.Fatal("missing or mismatched acknowledgement")
				}
			}
		})
	}
}
