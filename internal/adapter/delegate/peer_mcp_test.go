package delegate

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestHarnessMCPServerNameMigration(t *testing.T) {
	t.Parallel()
	p := peerMCP{command: "/bin/nerv", socket: "/tmp/example", token: "test"}
	if p.acp().(map[string]any)["name"] != "nerv" {
		t.Fatal("wrong ACP server name")
	}
	for _, h := range []string{"agy", "claude", "codex", "magi", "opencode"} {
		t.Run(h, func(t *testing.T) {
			home := t.TempDir()
			for _, dir := range []string{".codex", ".magi-cfg", ".gemini/config", ".config/opencode"} {
				if err := os.MkdirAll(filepath.Join(home, dir), 0700); err != nil {
					t.Fatal(err)
				}
			}
			paths := map[string]string{"agy": ".gemini/config/mcp_config.json", "opencode": ".config/opencode/opencode.json", "codex": ".codex/config.toml", "magi": ".magi-cfg/config.toml"}
			path := filepath.Join(home, paths[h])
			seed := ""
			switch h {
			case "agy":
				seed = `{"mcpServers":{"nerv_peers":{},"other":{}}}`
			case "opencode":
				seed = `{"mcp":{"servers":{"nerv_peers":{},"other":{}}}}`
			case "codex", "magi":
				seed = "# other\n# NERV managed peer MCP begin\n[mcp.nerv_peers]\n# NERV managed peer MCP end\n"
			}
			if seed != "" {
				if err := os.WriteFile(path, []byte(seed), 0600); err != nil {
					t.Fatal(err)
				}
			}
			args, _, err := p.configure(h, home, nil, nil)
			if err != nil {
				t.Fatal(err)
			}
			if h == "claude" {
				var cfg struct {
					Servers map[string]any `json:"mcpServers"`
				}
				if len(args) != 2 || json.Unmarshal([]byte(args[1]), &cfg) != nil || cfg.Servers["nerv"] == nil {
					t.Fatalf("wrong configuration: %v", args)
				}
				return
			}
			got, err := os.ReadFile(path)
			if err != nil {
				t.Fatal(err)
			}
			body := string(got)
			if strings.Contains(body, "nerv_peers") || !strings.Contains(body, "other") || !(strings.Contains(body, ".nerv]") || strings.Contains(body, `"nerv":`)) {
				t.Fatalf("migration failed: %s", got)
			}
		})
	}
}
