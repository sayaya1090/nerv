package delegate

import (
	"context"
	"crypto/rand"
	"encoding/json"
	"errors"
	"fmt"
	"github.com/sayaya1090/nerv/internal/adapter/peermcp"
	"os"
	"path/filepath"
	"strings"
)

type peerMCP struct {
	server                 peermcp.Server
	command, socket, token string
}

func (p *peerMCP) start(ctx context.Context) (func(), error) {
	bin, err := os.Executable()
	if err != nil {
		return nil, err
	}
	dir, err := os.MkdirTemp(shortUnixSocketBaseDir(), "nh")
	if err != nil {
		return nil, err
	}
	p.command = evalOrAbs(bin)
	p.socket = filepath.Join(evalOrAbs(dir), "p")
	p.token = rand.Text()
	stop, err := p.server.Listen(ctx, p.socket, p.token)
	if err != nil {
		os.RemoveAll(dir)
		return nil, err
	}
	return func() { stop(); os.RemoveAll(dir) }, nil
}
func (p *peerMCP) args() []string { return []string{"peer-mcp", p.socket} }
func (p *peerMCP) acp() any {
	return map[string]any{"name": "nerv", "command": p.command, "args": p.args(), "env": []any{map[string]string{"name": "NERV_PEER_TOKEN", "value": p.token}}}
}
func (p *peerMCP) configure(harness, home string, argv, env []string) ([]string, []string, error) {
	env = append(env, "NERV_PEER_TOKEN="+p.token)
	config := map[string]any{"command": p.command, "args": p.args(), "env": map[string]string{"NERV_PEER_TOKEN": p.token}}
	switch harness {
	case "agy":
		root, err := os.OpenRoot(home)
		if err != nil {
			return nil, nil, err
		}
		defer root.Close()
		if err = root.MkdirAll(".gemini/config", 0700); err != nil {
			return nil, nil, err
		}
		cfg := map[string]any{}
		prior, e := root.ReadFile(".gemini/config/mcp_config.json")
		if e == nil {
			if e = json.Unmarshal(prior, &cfg); e != nil {
				return nil, nil, e
			}
		} else if !errors.Is(e, os.ErrNotExist) {
			return nil, nil, e
		}
		if cfg == nil {
			cfg = map[string]any{}
		}
		servers, _ := cfg["mcpServers"].(map[string]any)
		if servers == nil {
			servers = map[string]any{}
		}
		delete(servers, "nerv_peers")
		servers["nerv"] = config
		cfg["mcpServers"] = servers
		raw, _ := json.Marshal(cfg)
		if err = root.WriteFile(".gemini/config/mcp_config.json", raw, 0600); err != nil {
			return nil, nil, err
		}
	case "claude":
		raw, _ := json.Marshal(map[string]any{"mcpServers": map[string]any{"nerv": config}})
		argv = append(argv, "--mcp-config", string(raw))
	case "codex", "magi":
		path, section := ".codex/config.toml", "mcp_servers"
		if harness == "magi" {
			path, section = ".magi-cfg/config.toml", "mcp"
		}
		root, err := os.OpenRoot(home)
		if err != nil {
			return nil, nil, err
		}
		defer root.Close()
		prior, e := root.ReadFile(path)
		if e != nil && !errors.Is(e, os.ErrNotExist) {
			return nil, nil, e
		}
		const begin = "# NERV managed peer MCP begin"
		const end = "# NERV managed peer MCP end"
		body := string(prior)
		if i := strings.Index(body, "\n"+begin+"\n"); i >= 0 {
			_, tail, ok := strings.Cut(body[i:], "\n"+end+"\n")
			if !ok {
				return nil, nil, errors.New("incomplete managed peer MCP configuration")
			}
			body = body[:i] + tail
		}
		envConfig := fmt.Sprintf("[%s.nerv.env]\nNERV_PEER_TOKEN = %q\n", section, p.token)
		if harness == "magi" {
			envConfig = fmt.Sprintf("env = [%q]\n", "NERV_PEER_TOKEN="+p.token)
		}
		body += fmt.Sprintf("\n%s\n[%s.nerv]\ncommand = %q\nargs = [%q, %q]\n%s%s\n", begin, section, p.command, "peer-mcp", p.socket, envConfig, end)
		if err = root.WriteFile(path, []byte(body), 0600); err != nil {
			return nil, nil, err
		}
	case "opencode":
		entry := map[string]any{"type": "local", "command": append([]string{p.command}, p.args()...), "environment": map[string]string{"NERV_PEER_TOKEN": p.token}}
		injectOpenCodeMCP := func(doc map[string]any) {
			mcpMap, _ := doc["mcp"].(map[string]any)
			if mcpMap == nil {
				mcpMap = map[string]any{}
			}
			servers, _ := mcpMap["servers"].(map[string]any)
			if servers == nil {
				servers = map[string]any{}
			}
			delete(servers, "nerv_peers")
			servers["nerv"] = entry
			mcpMap["servers"] = servers
			doc["mcp"] = mcpMap
		}
		// 1. Update OPENCODE_CONFIG_CONTENT env var (used by opencode inline config)
		cfg := map[string]any{}
		key := "OPENCODE_CONFIG_CONTENT="
		for i, v := range env {
			if strings.HasPrefix(v, key) {
				if err := json.Unmarshal([]byte(strings.TrimPrefix(v, key)), &cfg); err != nil {
					return nil, nil, err
				}
				env = append(env[:i], env[i+1:]...)
				break
			}
		}
		injectOpenCodeMCP(cfg)
		raw, _ := json.Marshal(cfg)
		env = append(env, key+string(raw))
		// 2. Also write .config/opencode/opencode.json inside sandboxHome so opencode v2 serve/run always loads nerv
		if root, err := os.OpenRoot(home); err == nil {
			defer root.Close()
			if err := root.MkdirAll(".config/opencode", 0700); err == nil {
				fileCfg := map[string]any{}
				if prior, e := root.ReadFile(".config/opencode/opencode.json"); e == nil && len(prior) > 0 {
					_ = json.Unmarshal(prior, &fileCfg)
				}
				if fileCfg == nil {
					fileCfg = map[string]any{}
				}
				injectOpenCodeMCP(fileCfg)
				if fileRaw, mErr := json.Marshal(fileCfg); mErr == nil {
					_ = root.WriteFile(".config/opencode/opencode.json", fileRaw, 0600)
				}
			}
		}
	}
	return argv, env, nil
}
