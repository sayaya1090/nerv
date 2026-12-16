package delegate

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/sayaya1090/nerv/internal/core/zone"
)

func TestMagiLearningSurvivesRestartWithoutHostOrProviderState(t *testing.T) {
	host := t.TempDir()
	t.Setenv("HOME", host)
	t.Setenv("XDG_CONFIG_HOME", filepath.Join(host, ".config"))
	cfg, err := os.UserConfigDir()
	if err != nil {
		t.Fatal(err)
	}
	home := t.TempDir()
	put := func(path, content string) {
		t.Helper()
		if err := os.MkdirAll(filepath.Dir(path), 0700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, []byte(content), 0600); err != nil {
			t.Fatal(err)
		}
	}
	assertAbsent := func(path string) {
		t.Helper()
		if _, err := os.Lstat(path); !os.IsNotExist(err) {
			t.Fatal(path, err)
		}
	}
	pd := filepath.Join(cfg, "magi", "plugin-data")
	put(filepath.Join(pd, routineStore), `{"routine_shapes":{"host":1},"routine_approvals":{"private":true}}`)
	put(filepath.Join(pd, "claudecode.json"), `{"token":"ephemeral"}`)
	stage := func(dir string) {
		t.Helper()
		scrubPluginStores(dir, true)
		if _, _, _, err := PrepareMagiRuntimeWithOptions(dir, zone.Secure, zone.EndpointProfile{}, false, true, "", "", []string{"-p", "-"}, nil); err != nil {
			t.Fatal(err)
		}
	}
	stage(home)
	local := filepath.Join(home, ".magi-cfg", "plugin-data")
	file := filepath.Join(local, routineStore)
	assertAbsent(file)
	if _, err := os.Stat(filepath.Join(local, "claudecode.json")); err != nil {
		t.Fatal(err)
	}
	put(file, `{"routine_shapes":{"local":1},"routine_trace:s":{"calls":[{"tool":"read"}]},"routine_graph_index_v1:abc":{"hits":2},"routine_trace:old":{"calls":[{"args":"secret"}]},"routine_approvals":{"a":1},"routine_learned_write:id":{},"routine_auto":{},"routine_seen":{"read>grep":{"count":2,"script":"secret"}},"routine_candidates":{"t":{"kind":"trace","calls":[]},"bad":{"kind":"trace","script":"secret"}},"api_key":"secret"}`)
	part := filepath.Join(file+".d", strings.Repeat("a", 64)+".json")
	put(part, `{"count":1}`)
	put(filepath.Join(file+".d", "tmp"), "secret")
	put(filepath.Join(local, "other", "data"), "secret")
	put(file+".lock", "")
	scrubEphemeralSessionSecrets(home, true)
	for _, f := range []string{file + ".lock", filepath.Join(file+".d", "tmp"), filepath.Join(local, "other"), filepath.Join(local, "claudecode.json"), filepath.Join(home, ".magi-data", "plugin-data", "claudecode.json")} {
		assertAbsent(f)
	}
	stage(home)
	b, err := os.ReadFile(file)
	var state map[string]json.RawMessage
	if err != nil || json.Unmarshal(b, &state) != nil || len(state) != 5 || strings.Contains(string(b), "secret") || state["routine_candidates"] == nil || state["routine_trace:s"] == nil || state["routine_graph_index_v1:abc"] == nil || string(state["routine_shapes"]) != `{"local":1}` {
		t.Fatal(err, string(b))
	}
	var counts map[string]map[string]int
	if err := json.Unmarshal(state["routine_seen"], &counts); err != nil || counts["read>grep"]["count"] != 2 {
		t.Fatal(err, counts)
	}
	if b, err := os.ReadFile(part); err != nil || string(b) != `{"count":1}` {
		t.Fatal(err, string(b))
	}
	other := t.TempDir()
	stage(other)
	assertAbsent(filepath.Join(other, ".magi-cfg", "plugin-data", routineStore))
	scrubEphemeralSessionSecrets(home, false)
	assertAbsent(local)
}

func TestMagiLearningRejectsLinksAndCorruptData(t *testing.T) {
	t.Parallel()
	home := t.TempDir()
	external := t.TempDir()
	target := filepath.Join(external, "other.json")
	if err := os.WriteFile(target, []byte("outside"), 0600); err != nil {
		t.Fatal(err)
	}
	pd := filepath.Join(home, ".magi-cfg", "plugin-data")
	if err := os.MkdirAll(pd, 0700); err != nil {
		t.Fatal(err)
	}
	file := filepath.Join(pd, routineStore)
	for _, p := range []string{file, file + ".d"} {
		if err := os.Symlink(target, p); err != nil {
			t.Fatal(err)
		}
	}
	scrubPluginStores(home, true)
	if entries, err := os.ReadDir(pd); err != nil || len(entries) != 0 {
		t.Fatal(err, entries)
	}
	if err := os.WriteFile(file, []byte("malformed"), 0600); err != nil {
		t.Fatal(err)
	}
	scrubPluginStores(home, true)
	if _, err := os.Stat(file); !os.IsNotExist(err) {
		t.Fatal(err)
	}
	if b, err := os.ReadFile(target); err != nil || string(b) != "outside" {
		t.Fatal(err)
	}
}
