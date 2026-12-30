package delegate

import (
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/sayaya1090/nerv/internal/core/zone"
	"github.com/sayaya1090/nerv/internal/port"
)

func TestCodexOpenFreshHome(t *testing.T) {
	home := t.TempDir()
	peer := peerMCP{command: "/bin/nerv", socket: "fixture", token: "test"}
	for range 2 {
		if _, _, err := PrepareCodexRuntime(home, "", zone.Open, true, "", "", "", nil, nil); err != nil {
			t.Fatal(err)
		}
		if _, _, err := peer.configure("codex", home, nil, nil); err != nil {
			t.Fatal(err)
		}
	}
	b, err := os.ReadFile(filepath.Join(home, ".codex/config.toml"))
	if err != nil || strings.Count(string(b), "[mcp_servers.nerv]") != 1 || strings.Contains(string(b), "base_url") {
		t.Fatal("missing or duplicate MCP config")
	}
	if _, err := os.Stat(filepath.Join(home, ".codex/auth.json")); !os.IsNotExist(err) {
		t.Fatal("unexpected credentials")
	}
	t.Setenv("NERV_TEST_EMPTY_KEY", "")
	for _, tc := range []struct {
		ep   zone.EndpointProfile
		want string
	}{
		{zone.EndpointProfile{}, "codex_endpoint_missing"},
		{zone.EndpointProfile{AuthMode: zone.AuthModeCodexOAuth}, "codex_auth_unsupported"},
		{zone.EndpointProfile{BaseURL: "https://api.openai.com/v1"}, "codex_auth_missing"},
		{zone.EndpointProfile{BaseURL: "invalid"}, "codex_endpoint_invalid"},
		{zone.EndpointProfile{AllowedDomains: []string{"example.invalid"}}, "codex_endpoint_invalid"},
		{zone.EndpointProfile{BaseURL: "https://example.invalid", AuthEnv: "NERV_TEST_EMPTY_KEY"}, "codex_auth_missing"},
		{zone.EndpointProfile{BaseURL: "http://localhost:1234/v1"}, ""},
	} {
		err := checkOpenCodexEndpoint(tc.ep)
		if (err == nil) != (tc.want == "") || err != nil && !strings.Contains(err.Error(), tc.want) {
			t.Errorf("expected %q: %v", tc.want, err)
		}
	}
}

func TestCodexOpenPreflight(t *testing.T) {
	dir := t.TempDir()
	bin := filepath.Join(dir, "codex")
	if err := os.WriteFile(bin, []byte("#!/bin/sh\nexit 99\n"), 0700); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", dir)
	d := NewCLIDelegate(Config{Harness: "codex", Zone: zone.Open, StateRoot: t.TempDir()})
	_, err := d.Consult(t.Context(), port.ConsultRequest{RunID: "test", SeatID: "seat", SessionID: "fresh", Zone: zone.Open, Workdir: t.TempDir(), Prompt: "hello"})
	if err == nil || !strings.Contains(err.Error(), "codex_endpoint_missing") {
		t.Fatalf("expected preflight failure: %v", err)
	}
}

func TestCodexOpenExplicitAuth(t *testing.T) {
	home := t.TempDir()
	const key = "NERV_TEST_OPEN_KEY"
	t.Setenv(key, "fixture-value")
	ep := zone.EndpointProfile{Zone: zone.Open, BaseURL: "https://example.invalid/v1", AuthEnv: key}
	if err := checkOpenCodexEndpoint(ep); err != nil {
		t.Fatal(err)
	}
	_, env, err := PrepareCodexRuntime(home, t.TempDir(), zone.Open, true, ep.BaseURL, "", key, nil, nil)
	if err != nil || !slices.Contains(env, "NERV_CODEX_API_KEY=fixture-value") {
		t.Fatal("explicit credential not supplied to provider")
	}
	b, err := os.ReadFile(filepath.Join(home, ".codex/config.toml"))
	if err != nil || strings.Contains(string(b), "fixture-value") || !strings.Contains(string(b), "responses") {
		t.Fatal("invalid provider configuration")
	}
}
